---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [3, 7, 22, 30, 87]
eips: [EIP-198, EIP-2565, EIP-7823, EIP-7883]
splits: [erigon, nethermind, besu, geth, reth]
# main_md_summary: All four H2-2026 prime-inversion fast paths (ethrex safegcd/CIOS, erigon gnark/big.Int, nethermind divstep, evm2 inv_mod) and Osaka EIP-7823/7883 bounds are sound; pre-Osaka custom-chain gas saturation splits 4-vs-2 at exp_len=2^32 (erigon, nethermind u32 cap), wraps Long.MAX_VALUE*3 in besu at exp_len=2^60, and splits 3-way at exp_len=2^64+1 (geth truncates to 0x03, reth returns 0x00, others OOG).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 201: MODEXP precompile (0x05) — custom prime-inversion shortcuts, Montgomery routing, and Osaka gas saturation

## Summary

Cross-client consensus audit of the H2-2026 MODEXP (`0x05`) rewrites across all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) at the 2026-12-13 pins, covering (1) the four independent Fermat prime-inversion shortcuts (`base^(p - 2) mod p`) plus fixed-width Montgomery / `evmone` / `uint256` routing and absent-modulus short-circuits, and (2) EIP-7823 / EIP-7883 Osaka gas saturation and gas-before-allocation / size-limit check ordering:

1. **Four prime-inversion shortcuts & fast-path routing (`none` — all sound):**
   - `ethrex` (7-prime Bernstein-Yang `safegcd.rs` + CIOS Montgomery `pow<4|8|16>` in `modexp_montgomery.rs` + Osaka absent-modulus short-circuit in `precompiles.rs`), `erigon` (7-prime `gnark-crypto` `Element.Inverse(x.SetBytes(b))` for BN254 Fr/Fp & BLS12-381 Fr + `math/big.ModInverse` for secp256k1/P-256 P/N + `uint256.ExpMod` + `evmone.ModExp`), `nethermind` (6-prime 371-line variable-time 62-divstep `PrimeFieldInverse.cs` + GMP pre-reduction), and `evm2` (6-prime `U256::inv_mod` + universal absent-modulus short-circuit) all produce bit-identical outputs to canonical `geth` (`patched_big`) across all 7 curve primes, `base ∈ {∅, 0, 1, p-1, p, p+1, 2p, 2^256-1}`, 40-byte / 1024-byte bases (including multiples `k*p`), leading-zero 40-byte moduli/exponents, `mod_len = 0`, and truncated calldata (`3,675` differential vectors, `0` mismatches).
2. **Osaka EIP-7823 / EIP-7883 gas saturation & check ordering (`none` on consensus; tracer-only ordering difference):**
   - For every valid Osaka input (`base_len, exp_len, mod_len <= 1024`), maximum gas is `2 * 128^2 * (16 * 992 + 255) = 528,449,536` (30 bits), eliminating overflow risk on all six clients. Besu's `OsakaGasCalculator.java:103-107` fixes `clampedAdd(maxLength, 7L) / 8L` and `clampedMultiply(words, 2L)`.
   - On `len > 1024`, `geth`, `besu`, `erigon`, `evm2` (commit `55c72ebb`), and `nethermind` charge EIP-7883 gas **before** checking EIP-7823 `<= 1024`, whereas `ethrex` (`precompiles.rs:1088-1098`) rejects `> 1024` **before** charging gas. Both halt and burn **100% of forwarded gas** (empty returndata, CALL returns `0`), so the ordering difference is tracer/error-label only (`ModExp*TooLarge` vs `OutOfGas`). Likewise, Nethermind's `uint32` clamp on Osaka `(0, exp_len >= 2^32, 0)` (`1,099,511,619,328` vs `1,099,511,619,584` / `u64::MAX`) is masked by EIP-7823 halting and burning all gas.
3. **Pre-Osaka (Prague EIP-2565) gas-before-allocation & saturation splits (`custom-chain`, `splits: [erigon, nethermind, besu, geth, reth]`):**
   - **`F1` (`exp_len = 2^32`, `11.45B` gas, 4-vs-2 split: `erigon`, `nethermind`):** On Berlin–Prague chains with `gasLimit >= 11.45B`, `(base_len=1, exp_len=2^32, mod_len=0)` costs `11,453,246,037` gas under EIP-2565 (`geth`, `besu`, `evm2`, `ethrex` succeed), whereas `erigon` (`contracts.go:550,558-565`) and `nethermind` (`ModExpPrecompile.cs:220-322`) clamp lengths to `uint32` and saturate to `u64::MAX` (OOG).
   - **`F2` (`exp_len = 2^60`, `3.07e18` gas, `besu` wrap):** `BerlinGasCalculator.java:261` computes `Long.MAX_VALUE / multiplicationComplexity * 3 / 8` without clamping; for `multiplicationComplexity == 1` (`1 <= max_len <= 8`), `Long.MAX_VALUE * 3` wraps mod `2^64` to `Long.MAX_VALUE - 2`, clamping `maxExponentLength` 3× too low (`2^60 - 1`) and prematurely saturating to `Long.MAX_VALUE`.
   - **`F3` (`exp_len = 2^64 + 1`, `6.15e18 < Long.MAX_VALUE` gas, 3-way split: `geth`, `reth` vs others):** Both `geth` (`contracts.go:509-515,567-571`) and `evm2` (`modexp.rs:176,318`) saturate `iteration_count` to `u64::MAX` **before** dividing by `3` (`mult_complexity == 1`), charging `u64::MAX / 3 = 6,148,914,691,236,517,205` instead of `u64::MAX` (and `u64::MAX / 20` on Byzantium). Given `gas = 7e18` and body `0x020305`, live `geth` truncates `expLenBig.Uint64() == 1` and returns **`0x03`** (`2^3 mod 5`), `evm2` short-circuits absent modulus to **`0x00`**, and `besu`/`erigon`/`ethrex`/`nethermind` halt with **OOG**.

## Question

At the 2026-12-13 pins, do any of the four new MODEXP prime-inversion shortcuts (`ethrex` safegcd/Montgomery, `erigon` gnark/`math/big`/`evmone`, `nethermind` divstep `PrimeFieldInverse`, `evm2` `U256::inv_mod`), absent-modulus short-circuits, or EIP-7823/EIP-7883 gas-saturation and gas-before-allocation paths cause a cross-client consensus divergence on Prague, Osaka, or custom chains?

## Hypotheses

- **H1 (Prime-inversion edge cases across the four fast paths):** Non-32-byte bases (`len(base) > 32` in `erigon`'s `gnark-crypto` `Element.SetBytes`), `base == 0` / `base == k*p` zero-inverses, leading-zero `modLen > 32` output padding, or `PrimeFieldInverse.cs` / `safegcd.rs` 62-divstep `d`/`e` sign-correction and normalization overflows produce wrong residues for one of the 7 curve primes. *(Refuted — all four prime-inversion paths and Ethrex's CIOS Montgomery path match canonical `geth` across all 7 primes and 3,675 edge/power-of-two vectors.)*
- **H2 (Absent-modulus short-circuit soundness):** Skipping right-zero-padding when `calldata` ends at or before the modulus (`evm2` `modexp.rs:243-245`, `ethrex` `precompiles.rs:1211-1213`) mishandles `mod_len == 0`, partial modulus bytes, or custom `Crypto` providers. *(Refuted — both run strictly after gas deduction and EIP-7823 checks and emit exact `mod_len` zero bytes.)*
- **H3 (Osaka EIP-7883 gas saturation & EIP-7823 ordering):** Unclamped `maxLength + 7` / `2 * words^2` multiplication in Osaka gas calculators or checking EIP-7823 `> 1024` before vs after gas (`ethrex` vs the other five clients) splits consensus gas or return status on Osaka. *(Refuted for consensus — Besu fixed `OsakaGasCalculator`, all valid Osaka calls stay `<= 528.4M` gas, and every `len > 1024` call burns 100% of forwarded gas on all six clients; `ethrex`'s check-first order affects tracers only.)*
- **H4 (Pre-Osaka EIP-2565 gas-before-allocation & saturation boundaries):** Clamping length headers to `uint32` (`erigon`, `nethermind`), wrapping `Long.MAX_VALUE * 3` (`besu`), or saturating `iteration_count` to `u64::MAX` before dividing by `3` (`geth`, `evm2`) diverges on pre-Osaka custom chains with high gas limits. *(Confirmed — `F1`, `F2`, and `F3`.)*

## Findings

### geth

- **Arithmetic & routing (`vendor/go-ethereum/core/vm/contracts.go:649-691`):** No prime-inversion or Montgomery shortcut; uses `patched_big` (`github.com/ethereum/go-bigmodexpfix/src/math/big`) for all non-trivial calls after checking `c.eip7823 && (inputLenOverflow || max(baseLen, expLen, modLen) > 1024)` (`:666`), `baseLen == 0 && modLen == 0` -> `[]byte{}` (`:670`), `mod.BitLen() == 0` -> `LeftPadBytes([]byte{}, int(modLen))` (`:681`), and `base.BitLen() == 1` -> `base.Mod(base, mod)` (`:684`).
- **Gas-before-run & Osaka saturation (`contracts.go:268-300, 470-647`):** `RunPrecompiledContract` (`:269-273`) charges `p.RequiredGas(input)` before calling `p.Run(input)`. Any non-`ErrExecutionReverted` error (`ErrOutOfGas` or EIP-7823 error) triggers `gas.ExitHalt()` (`core/vm/gascosts.go:255-263`), burning 100% of frame execution gas. `berlinMultComplexity` (`:470-484`) and `osakaMultComplexity` (`:490-501`) use `bits.Add64` / `bits.Mul64` with `math.MaxUint64` saturation.
- **Pre-Osaka saturation & truncation defect (`F3` splitter, `contracts.go:505-573, 654-657`):**
  ```go
  // vendor/go-ethereum/core/vm/contracts.go:564-572
  iterationCount := modexpIterationCount(expLen, expHead, multiplier)

  // Calculate gas: (multComplexity * iterationCount) / divisor
  carry, gas := bits.Mul64(iterationCount, multComplexity)
  gas /= divisor
  if carry != 0 {
      return math.MaxUint64
  }
  return max(gas, minGas)
  ```
  When `expLen >= 2^61 + 32` (including `>= 2^64`, capped at `math.MaxUint64` at `:615`), `modexpIterationCount` returns `math.MaxUint64` without signaling overflow. For `multComplexity == 1` (`1 <= max(baseLen, modLen) <= 8`), `bits.Mul64(math.MaxUint64, 1)` produces `carry == 0` and divides by `3` (`6,148,914,691,236,517,205 < Long.MAX_VALUE` on Berlin–Prague; `math.MaxUint64 / 20 = 922,337,203,685,477,580` on Byzantium). If a pre-Osaka call pays that gas, `Run` (`:655`) silently truncates `expLen = expLenBig.Uint64()` (explicitly noted in `NormalizeInput` at `:709-715`) — for `exp_len = 2^64 + 1` with body `0x020305`, `geth` computes `2^3 mod 5 = 0x03`.

### besu

- **Arithmetic & routing (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/BigIntegerModularExponentiationPrecompiledContract.java:104-171, 244-308`):** No prime-inversion shortcut; uses Java `BigInteger.modPow` (`computeDefault`) or optional JNA `LibArithmetic.modexp_precompiled` (`computeNative`, C source unvendored). Unlike item #87's earlier pin, `length_of_MODULUS == 0` now returns `PrecompileContractResult.success(Bytes.EMPTY)` at `:122-124` **before** `computeNative`, closing the item #87 JNI empty-modulus surface. `declaredInput` (`:244-252`) trims trailing bytes past `96 + base + exp + mod`. Note `extractLastByte` (`:254-262`) returns the last present byte rather than `0` on a truncated base, affecting only the native-vs-Java heuristic at `:133`, not output correctness.
- **Osaka EIP-7823 / EIP-7883 (`OsakaGasCalculator.java:92-137`, `MainnetPrecompiledContracts.java:202-204`, `MessageCallProcessor.java:197-223`):** `MessageCallProcessor.executePrecompile` charges `gasRequirement` before `computePrecompile` checks `> upperBound` (`1024L` on Osaka, `Long.MAX_VALUE` pre-Osaka); both `INSUFFICIENT_GAS` and `PRECOMPILE_ERROR` set `EXCEPTIONAL_HALT`, burning 100% of frame gas. `OsakaGasCalculator.modExpGasCost` (`:103-107`) uses `clampedAdd(maxLength, 7L) / 8L`, `clampedMultiply(words, words)`, and `clampedMultiply(words, 2L)` — exact at `2^34 - 8` (`9,223,372,028,264,841,218L`) and saturating cleanly to `Long.MAX_VALUE` from `2^34 - 7` through `Long.MAX_VALUE` (pinned in `OsakaGasCalculatorTest.java:50-85`).
- **Pre-Osaka `BerlinGasCalculator` wraps (`F2` splitter, `BerlinGasCalculator.java:254-265`):**
  ```java
  // vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/gascalculator/BerlinGasCalculator.java:254-265
  long multiplicationComplexity = (Math.max(modulusLength, baseLength) + 7L) / 8L;
  multiplicationComplexity =
      Words.clampedMultiply(multiplicationComplexity, multiplicationComplexity);

  if (multiplicationComplexity == 0) {
    return 200;
  } else if (multiplicationComplexity > 0) {
    long maxExponentLength = Long.MAX_VALUE / multiplicationComplexity * 3 / 8;
    if (exponentLength > maxExponentLength) {
      return Long.MAX_VALUE;
    }
  }
  ```
  Line 254 omits `clampedAdd`, wrapping `maxLength ∈ [Long.MAX_VALUE - 6, Long.MAX_VALUE]` negative (`-1152921504606846976L`), which is accidentally rescued by `Words.clampedMultiply(neg, neg)` returning `Long.MAX_VALUE`. However, line 261 overflows signed `long` when `multiplicationComplexity == 1` (`1 <= max_len <= 8`): `Long.MAX_VALUE * 3` wraps mod `2^64` to `Long.MAX_VALUE - 2` (`0x7fff_ffff_ffff_fffdL`), dividing by `8` to `2^60 - 1` instead of `3 * 2^60 - 1`. At `exp_len = 2^60` (`F2`), Besu saturates to `Long.MAX_VALUE` (`9.22e18`) instead of the exact EIP-2565 cost `3,074,457,345,618,258,517`.

### erigon

- **7-prime inversion shortcut & multi-backend routing (`vendor/erigon/execution/vm/contracts.go:615-744`):**
  ```go
  // vendor/erigon/execution/vm/contracts.go:617-625
  var modExpInversions = []modExpInversion{
      newModExpInversion(bn254fr.Modulus(), func(b []byte) [32]byte { var x bn254fr.Element; return x.Inverse(x.SetBytes(b)).Bytes() }),
      newModExpInversion(bn254fp.Modulus(), func(b []byte) [32]byte { var x bn254fp.Element; return x.Inverse(x.SetBytes(b)).Bytes() }),
      newModExpInversion(fr.Modulus(), func(b []byte) [32]byte { var x fr.Element; return x.Inverse(x.SetBytes(b)).Bytes() }),
      bigModExpInversion(crypto.S256().Params().P),
      bigModExpInversion(crypto.S256().Params().N),
      bigModExpInversion(elliptic.P256().Params().P),
      bigModExpInversion(elliptic.P256().Params().N),
  }
  ```
  - `modExpInverse` (`:648-663`) requires `len(mod) >= 32 && len(exp) >= 32`, checks trailing 32 bytes against `(p, p - 2)`, and verifies `mod[:len(mod)-32]` and `exp[:len(exp)-32]` are all-zero via `bitutil.TestBytes`.
  - **`len(base) > 32` & `base == k*p` in `gnark-crypto`:** Inspected directly in `gnark-crypto` (`ecc/{bn254/fr,bn254/fp,bls12-381/fr}/element.go:890-957,1235-1386`): `Element.SetBytes(b)` takes a fast path only when `len(b) == 32 && b < q`, and for all other lengths (`0`, `1..31`, `33..1024+`) or `b >= q` reduces `big.Int.SetBytes(b) mod q` via `SetBigInt`. On `x == 0` (`base == 0` or `k*p`), `Element.Inverse` runs 0 iterations (`i&1 == 1 || !a.IsZero()` is immediately false), skips `inverseExp` (`!u.IsZero()` is false), and returns `[32]byte{0}`. Likewise `bigModExpInversion` (`:637-644`) uses `math/big.Int.ModInverse`, leaving `[32]byte{0}` when `nil`.
  - **`modLen > 32` left-padding & other routes:** `result := make([]byte, modLen)` (`:711`) is zero-filled and `copy(result[modLen-32:], out[:])` (`:738`) preserves leading zeros. The `smallExp && baseLen <= 32 && modLen <= 32` route (`:727-734`) calls `b.ExpMod(&b, &e, &m).WriteToSlice(result)`, which writes the low `modLen` bytes in big-endian (exact since result `< mod < 2^(8*modLen)`). Fallback uses `math/big.Exp` (`:719-726`) or `evmone.ModExp` (`:740`). `precompile_cache.go:197-215` normalizes keys after `RequiredGas` and skips `modLen == 0`.
- **Gas-before-run & pre-Osaka `uint32` clamp (`F1` splitter, `contracts.go:291-310, 523-607, 678-698`):** `RunPrecompiledContract` charges `RequiredGas` before `Run`, and `evm.handleFrameRevert` (`execution/vm/evm.go:219-246`) sets `gasRemaining.Execution = 0` on any non-`ErrExecutionReverted` error. However, `RequiredGas` (`:550-565`) caps all three lengths at `lenLimit := uint64(math.MaxUint32)` and returns `math.MaxUint64` whenever `expLen > 2^32 - 1` and `(c.osaka || baseLen > 0 || modLen > 0)`. On Osaka this is masked by EIP-7823, but on Berlin–Prague (`F1`, `exp_len = 2^32`, `base_len = 1`, `mod_len = 0`) Erigon returns `math.MaxUint64` instead of `11,453,246,037`.

### evm2

*(Covers `vendor/evm2` and `vendor/reth`, mapped to consensus client `reth` in `splits:`.)*

- **6-prime Fermat shortcut & absent-modulus short-circuit (`vendor/evm2/crates/evm2/src/precompiles/modexp.rs:14-49, 237-258`):**
  - `PRIMES` (`:14-25`) covers 6 primes (BN254 Fr/Fp, secp256k1 P/N, secp256r1 P/N; BLS12-381 Fr takes `modexp_big`). `fermat_inverse` (`:37-49`) gates strictly on `base.len() <= 32 && exponent.len() <= 32 && modulus.len() == 32`, checks `PRIMES.contains(&p)` and `exponent == p - 2`, and computes `U256::from_be_slice(base).inv_mod(p).unwrap_or_default().to_be_bytes_vec()` (handles `base >= p`, `base == 0`, and `base == k*p` -> 32 zero bytes; any `base.len() > 32` or leading-zero `modLen > 32` returns `None` and falls back to GMP/`aurora_engine_modexp`).
  - `run_inner` (`:243-245`) skips `right_pad_vec` when `input.len() <= base_len.saturating_add(exp_len)` (after header slicing at `:214`, gas spending at `:226`, and EIP-7823 checks at `:229-235`), returning `vec![0; mod_len]`. Sound across all forks, including `mod_len == 0` -> empty bytes.
- **Gas-before-EIP-7823 & pre-Osaka saturation defect (`F3` splitter, `modexp.rs:171-235, 307-347`):**
  - Charges `min_price` (`:191`) and `gas_cost - min_price` (`:226`) **before** the Osaka EIP-7823 `> 1024` check (`:229-235`, commit `55c72ebb`), verified by `oversized_lengths_are_charged_before_they_are_rejected` (`:685-707`). Both `InstrStop::PrecompileOOG` and `InstrStop::PrecompileError` (`evm/mod.rs:1893-1896`) satisfy `stop.is_halt()`, so `GasTracker::settle_gas` (`interpreter/gas.rs:449-457`) zeroes remaining gas on both. `reth`'s `PrecompileCache` (`vendor/reth/crates/evm/evm/src/precompile_cache.rs:249-310`) keys on full un-normalized input + `spec_id`.
  - Multiplication complexity uses exact `U256` (`:322-347`), **but** `calculate_iteration_count` (`:171-180`) computes `multiplier.saturating_mul(exp_length - 32)` in `u64`. On Berlin–Prague with `mult_complexity == 1` and `exp_len >= 2^61 + 32` (including `2^64 + 1` in `F3`), `gas_calc` (`:317-318`) divides `U256::from(u64::MAX)` by `3` -> `6,148,914,691,236,517,205` (instead of `u64::MAX`), passes the gas check at `gas = 7e18`, and returns `[0x00]` via line 243's absent-modulus short-circuit!

### ethrex

- **7-prime `safegcd` + CIOS Montgomery + Osaka absent-modulus (`vendor/ethrex/crates/common/crypto/safegcd.rs:1-253`, `modexp_montgomery.rs:14-382`, `vendor/ethrex/crates/vm/levm/src/precompiles.rs:1173-1259`):**
  - `modexp_montgomery::modexp` (`:14-33`) strips leading zeros from all three operands while preserving original `modulus.len()` for output width.
  - `known_prime_inverse` (`:94-125`) matches 7 primes (`KNOWN_PRIMES`, including BLS12-381 Fr), requires stripped `modulus.len() == 32`, `exp.len() <= 32`, `base.len() <= 32` (so significant `> 32B` bases fall back to Malachite `modexp_arbitrary_precision`), subtracts `m` until `value < m` (at most 5 iterations since every prime `> 2^253`), returns zero for `value == [0; 4]`, runs `safegcd::Modulus::inverse`, and left-zero-pads into `vec![0u8; out_len]`.
  - `safegcd.rs` implements variable-time 62-divstep (`divsteps_62` with 6-bit cancellation on `eta < 0` and 4-bit on `eta >= 0`, `|u|+|v| <= 2^62`, `update_de` keeping `d, e ∈ (-2m, m)` via `sd = d[4] >> 63`, dynamic `len` shrinking sign-extending `-1 << 62` into `f[len-2]`). Worst-case `normalize` + `propagate` (`r = [M62, M62, M62, M62, -1]`, `sign = -1`, `secp256k1 P`/`P-256 P`) hits exact `i64::MIN` (`-2^63`) without signed overflow (`(-2^63) >> 62 == -2`).
  - CIOS Montgomery `pow<4|8|16>` (`:133-292`) gates on odd moduli in `(20..=32, 8..)`, `(56..=64, 32..)`, `(120..=128, 192..)` with `base.len() <= 8*N`; `r_mod_m` and `double_mod` squarings compute exact `R^2 mod m`; `to_montgomery` satisfies `a * r2 < R * m`, preserving `T_N < 2m` and single-subtraction reduction in `mul`.
  - Osaka absent-modulus short-circuit (`precompiles.rs:1211-1213`): `if fork >= Fork::Osaka && crypto.is_native_keccak256() && calldata.len() <= exponent_limit { return Ok(Bytes::from(vec![0u8; modulus_size])); }` runs strictly after gas deduction and `<= 1024` bounds, while bypassing on custom `Crypto` providers.
- **Gas-before-allocation & Osaka size-check-before-gas (`precompiles.rs:1059-1210`, `gas_cost.rs:1131-1212`, `execution_handlers.rs:13-43`):**
  - Pre-Osaka `modexp_parse_header` (`:1080-1146`) short-circuits `base == 0 && mod == 0` -> `200` gas, parses lengths to `usize`, reads only the 32-byte exponent head, and charges gas with checked `u64` arithmetic (`checked_add`, `checked_pow`, `checked_mul` -> `OutOfGas` on overflow) **before** allocating operands (`get_slice_or_default` also uses `try_reserve_exact` -> `OutOfGas`). Ethrex is the **only** client free of pre-Osaka gas-saturation defects across `F1`, `F2`, and `F3`.
  - On Osaka, `modexp_parse_header` (`:1088-1098`) checks `base_size / exponent_size / modulus_size > 1024` **before** computing/charging gas (tested at `precompiles.rs:2337-2345`). However, `handle_precompile_result` (`execution_handlers.rs:35-40`) sets `gas_used = gas_limit` on ANY `PrecompileError` (and `vm.rs:4274-4280` zeroes `gas_remaining` on top-level Amsterdam halts), burning 100% of forwarded gas just like OOG. No consensus split.

### nethermind

- **6-prime `PrimeFieldInverse.cs` (`vendor/nethermind/src/Nethermind/Nethermind.Evm.Precompiles/PrimeFieldInverse.cs:1-371`, `std/ModExpPrecompile.cs:37-103`):**
  - `std/ModExpPrecompile.cs:37-45` gates `PrimeFieldInverse.TryInvert` strictly on `modulusLength == 32 && expLength == 32 && baseLength <= 32` (6 primes: BN254 Fr/Fp, secp256k1 P/N, secp256r1 P/N; BLS12-381 Fr, `base > 32B`, and leading-zero `modLen > 32` fall back to GMP `mpz_mod` + `mpz_powm`).
  - `TryInvert` (`:232-272`) reduces `UInt256 x` by `while (x >= _modulus) x -= _modulus` (at most 5 subtractions), returns 32 zero bytes when `x.IsZero`, and runs up to `MaxBatches = 12` batches of 62 divsteps (falling back to GMP if `batches == 12`).
  - `DivSteps` (`:166-207`) uses unified 6-bit cancellation `w = f * g * (f * f - 2) & (-1L >>> (64 - limit))` (`f^2(f^2 - 2) = (f^2 - 1)^2 - 1 ≡ -1 (mod 64)` for all odd `f`), preserving `|u|+|v| <= 2^62`, `|q|+|r| <= 2^62`, and `det = 2^62`.
  - `UpdateDe` (`:318-370`) sign-correction (`sd = d.V4 >> 63; se = e.V4 >> 63; md = (t.U & sd) + (t.V & se)`) provably keeps `d, e ∈ (-2p, p)` and `md, me ∈ [-2^63 + 1, 2^62]`. Final normalization (`:263-268`: `if (d.V4 < 0) d.Add(_value); if (f.V4 < 0) d.Negate(); if (d.V4 < 0) d.Add(_value);`) maps every reachable `(d ∈ (-2p, p) \ {-p, 0}, f ∈ {±1})` to the unique canonical inverse in `(0, p)` (`d ∈ {-p, 0}` is impossible because `d·x ≡ ±1 (mod p)`).
  - GMP path (`std/ModExpPrecompile.cs:83-92`) pre-reduces `baseInt mod modulusInt` and short-circuits `baseInt <= 1 && expInt != 0` cleanly. `zkevm/ModExpPrecompile.cs:50-56` handles `0^0 = 1` for `mod > 1`.
- **Gas-before-run & `uint32` length-clamp defect (`F1` splitter, `ModExpPrecompile.cs:105-353`, `VirtualMachine.cs:1796-1804`, `EvmInstructions.Call.std.cs:46-71`):**
  - Both full-frame (`VirtualMachine.cs:1796`) and inline (`EvmInstructions.Call.std.cs:46`) precompile paths call `TryConsumePrecompileGas` before `Run`, burning all frame execution gas on both OOG and `ExceedsMaxInputSize` (`VirtualMachine.cs:1516`, `Call.std.cs:66`). `CachedPrecompile` (`PrecompileCachedCodeInfoRepository.cs:127-140`) runs after gas is charged, so `NormalizeInput` (`ModExpPrecompile.cs:78-90`) collapsing `(0, expLen, 0)` to header-only does not distort Osaka gas.
  - However, `GetInputLengths` / `GetInputLengthsMayOverflow` (`:220-322`) clamps lengths to `uint32`: when `baseLen != 0 || modLen != 0` and any length `>= 2^32`, it returns `(uint.MaxValue, uint.MaxValue, uint.MaxValue)`, saturating `DataGasCost` to `ulong.MaxValue` on `F1` (`(1, 2^32, 0)` Prague, exact cost `11,453,246,037`). When `baseLen == 0 && modLen == 0 && expLen >= 2^32`, it returns `(0, uint.MaxValue, 0)`, yielding `1,099,511,619,328` on Osaka (masked by EIP-7823) and `200` on Prague (exact).

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` (`reth`) | `ethrex` | `nethermind` | Consensus split? |
|---|---|---|---|---|---|---|---|
| Prime-inversion shortcut (`exp == p - 2`) | None (`patched_big`) | None (`BigInteger` / JNA native) | 7 primes (`gnark` 3 + `math/big` 4); handles `len(base)>32` & `modLen>32` | 6 primes (`U256::inv_mod`, `<=32B` gate) | 7 primes (`safegcd.rs` + CIOS `pow<4\|8\|16>`, strips leading 0s) | 6 primes (`PrimeFieldInverse.cs` 62-divstep, `<=32B` gate, 12-batch fallback) | **No** |
| Absent-modulus / `mod_len == 0` short-circuit | `base==0 && mod==0` + `mod.BitLen()==0` | `modLen==0` before native; `mod==0` in Java | `modLen==0` + `mod<=1` | `base==0 && mod==0` + `input.len() <= base+exp` (all forks) | `base==0 && mod==0` (pre-Osaka) + `calldata.len() <= exp_limit` (Osaka native) | `base==0 && mod==0` + `mpz_sgn==0` | **No** |
| Osaka `len > 1024` check vs gas ordering | Gas first -> OOG/7823; burns 100% | Gas first -> OOG/7823; burns 100% | Gas first -> OOG/7823; burns 100% | Gas first (`55c72ebb`) -> OOG/7823; burns 100% | **7823 first** (`precompiles.rs:1088`); burns 100% | Gas first -> OOG/7823; burns 100% | **No** *(tracer-only)* |
| Osaka EIP-7883 gas saturation (`maxLen >= 2^34-7` / `(0,2^32,0)`) | Exact to `u64::MAX` | Fixed `clampedAdd`/`clampedMul` (`Long.MAX_VALUE`) | `u32` clamp -> `u64::MAX` | Exact `U256` -> `u64::MAX` | Checked `u64` (7823 first) | `u32` clamp (`1.099e12` on `(0,2^32,0)`) | **No** *(masked by EIP-7823)* |
| Prague `F1` `(1, 2^32, 0)` (`11.45B` gas) | `11,453,246,037` (OK) | `11,453,246,037` (OK) | **`u64::MAX` (OOG)** | `11,453,246,037` (OK) | `11,453,246,037` (OK) | **`u64::MAX` (OOG)** | **Yes (`custom-chain`: `erigon`, `nethermind`)** |
| Prague `F2` `(1, 2^60, 0)` (`3.07e18` gas) | `3,074,457,345,618,258,517` | **`Long.MAX_VALUE` (`*3` wrap)** | **`u64::MAX` (OOG)** | `3,074,457,345,618,258,517` | `3,074,457,345,618,258,517` | **`u64::MAX` (OOG)** | **Yes (`custom-chain`: `besu`, `erigon`, `nethermind`)** |
| Prague `F3` `(1, 2^64+1, 1)` + `020305` (`gas=7e18`) | **`6.15e18`, returns `0x03`** (`Uint64()` trunc!) | `Long.MAX_VALUE` (OOG) | `u64::MAX` (OOG) | **`6.15e18`, returns `0x00`** (`u64::MAX/3` + short-circuit) | `ParsingInputError` / `OutOfGas` (OOG) | `u64::MAX` (OOG) | **Yes (`custom-chain`: 3-way `geth`, `reth`)** |

## Empirical tests

### Probe execution

Probe: [check_modexp_fastpaths.go](probe/check_modexp_fastpaths.go)

Command: `cd vendor/go-ethereum && go run ../../items/201/probe/check_modexp_fastpaths.go`

```text
[PASS] Check 1: All 7 curve primes verified (3675 vectors, 0 mismatches)
       - geth Osaka reference == Erigon gnark/math.big (incl. 40B/1024B base, k*p, 40B padded mod)
       - Nethermind PrimeFieldInverse 6-prime max batches observed: 9 / 12
       - Ethrex safegcd 7-prime max batches observed: 9; normalize worst-case limb lands on MinInt64 (-9223372036854775808, exact)
       - Canonical BN254_Fr inv(7): 0x06e9c21069503b73...
       - Canonical modLen=0 & absent-modulus outputs/gas: EXACT (absent_mod_48 gas=17928, 48 zero bytes)
[PASS] Check 2: Osaka EIP-7823 & EIP-7883 ordering/saturation verified
       - Exact cap (1024,1,1024): gas=32768, output=1024 zero bytes (accepted)
       - Over cap  (1025,1,1):    required_gas=33282; at gas=1000 -> err="out of gas", exit_rem=0 (burns 100%)
                                  at gas=100000 -> err="one or more of base/exponent/modulus length exceeded 1024 bytes", exit_rem=0 (burns 100%)
       - Besu OsakaGasCalculator: maxLen=2^34-8 -> 9223372028264841218; maxLen=2^34-7 & Long.MAX_VALUE -> Long.MAX_VALUE (saturated)
       - Osaka (0,2^32,0) gas: geth/besu/evm2=1099511619584, nethermind=1099511619328 (u32 clamp), erigon=MaxUint64 — masked by EIP-7823 halt
[PASS] Check 3: Pre-Osaka (Prague EIP-2565) custom-chain saturation splits reproduced
       - Control (0,2^64,0): geth=200 gas, out=0x (all 6 agree)
       - F1 (1,2^32,0):      geth/besu/evm2/ethrex=11453246037 gas vs erigon/nethermind=MaxUint64 (u32 clamp)
       - F2 (1,2^60,0):      geth/evm2/ethrex=3074457345618258517 gas vs besu=Long.MAX_VALUE (Long.MAX_VALUE*3 wrap) vs erigon/nethermind=MaxUint64
       - F3 (1,2^64+1,1) + 020305:
           geth: gas=6148914691236517205 (< Long.MAX_VALUE), Run()=0x03 (expLen.Uint64()==1 truncation!)
           evm2: gas=6148914691236517205 (< Long.MAX_VALUE), output=0x00 (absent-modulus short-circuit)
           besu/erigon/ethrex/nethermind: OOG (Long.MAX_VALUE / MaxUint64 / checked_mul overflow)

ALL CHECKS PASSED
```

### Fuzzing vectors

#### F1 — Pre-Osaka `exp_len = 2^32` premature `uint32` saturation (`erigon`, `nethermind` split)

- **Pre-state (Prague custom chain, `blockGasLimit = 12_000_000_000`):**
  - EOA `A`: `balance = 1000 ETH`, `nonce = 0`.
  - Caller contract `C`: executes `STATICCALL(gas=11_500_000_000, addr=0x05, calldata=96-byte header)` and stores the call status (`0` or `1`) in `storage[0]`.
- **Trigger:**
  - Single tx `A -> C` (`gasLimit = 11_600_000_000`), passing 96-byte MODEXP input:
    `0000000000000000000000000000000000000000000000000000000000000001` (`base_len = 1`) ||
    `0000000000000000000000000000000000000000000000000000000100000000` (`exp_len = 2^32`) ||
    `0000000000000000000000000000000000000000000000000000000000000000` (`mod_len = 0`).
- **Per-client expected outcome:**
  - `geth`, `besu`, `reth` (`evm2`), `ethrex`: charge exact EIP-2565 cost `11,453,246,037` gas, return empty bytes, push `1` (`C.storage[0] = 1`), refund `46,753,963` gas. *(Note: `geth` allocates a 4 GiB zero buffer in `getData`; `besu`/`evm2`/`ethrex` do not allocate.)*
  - `erigon`, `nethermind`: clamp `exp_len > uint32::MAX` to `u64::MAX`, halt with `OutOfGas`, push `0` (`C.storage[0] = 0`), burn all `11,500,000,000` forwarded gas.
- **Divergence claim:** `stateRoot` (`C.storage[0]` and sender/coinbase balances) and `receiptsRoot` (`gasUsed`) split 4-vs-2 (`erigon`, `nethermind`).

#### F2 — Pre-Osaka `exp_len = 2^60` `BerlinGasCalculator` signed `Long.MAX_VALUE * 3` wrap (`besu` split)

- **Pre-state (Prague custom chain / simulation, `blockGasLimit = 3_100_000_000_000_000_000`):**
  - EOA `A` (`balance = 10^10 ETH`, `gasPrice = 1 wei`), Caller `C` storing `STATICCALL(gas=3_080_000_000_000_000_000, 0x05, input)` status in `storage[0]`.
- **Trigger:**
  - 96-byte MODEXP input: `base_len = 1`, `exp_len = 0x1000000000000000` (`2^60`), `mod_len = 0`.
- **Per-client expected outcome:**
  - `geth`, `reth` (`evm2`), `ethrex`: compute exact EIP-2565 cost `3,074,457,345,618,258,517` gas (`evm2`/`ethrex` return empty bytes without allocating; `C.storage[0] = 1`).
  - `besu`: `Long.MAX_VALUE / 1 * 3 / 8` wraps to `2^60 - 1 < exp_len` -> returns `Long.MAX_VALUE` -> OOG (`C.storage[0] = 0`, burns all forwarded gas).
  - `erigon`, `nethermind`: `uint32` clamp -> `u64::MAX` -> OOG (`C.storage[0] = 0`).
- **Divergence claim:** `stateRoot` and `receiptsRoot` diverge (3-vs-3 split at `F2`; `besu` diverges from EIP-2565 due to signed 64-bit wrap).

#### F3 — Pre-Osaka `exp_len = 2^64 + 1` uncapped `u64::MAX / 3` + `geth` `Uint64()` truncation (3-way split)

- **Pre-state (Prague custom chain / simulation, `blockGasLimit = 7_000_000_000_000_000_000 < Long.MAX_VALUE`):**
  - EOA `A` (`balance = 10^10 ETH`, `gasPrice = 1 wei`), Caller `C` executing `STATICCALL(gas=6_500_000_000_000_000_000, 0x05, input)` and storing `(ok, first_return_byte)` in `storage[0..1]`.
- **Trigger:**
  - 99-byte MODEXP input:
    `00...0001` (`base_len = 1`) ||
    `00...00010000000000000001` (`exp_len = 2^64 + 1`) ||
    `00...0001` (`mod_len = 1`) ||
    `020305` (3 operand bytes).
- **Per-client expected outcome:**
  - `geth`: charges `math.MaxUint64 / 3 = 6,148,914,691,236,517,205` gas, truncates `expLenBig.Uint64() == 1` in `Run`, computes `2^3 mod 5`, returns **`0x03`** (`C.storage[0]=1, C.storage[1]=0x03`).
  - `reth` (`evm2`): charges `u64::MAX / 3 = 6,148,914,691,236,517,205` gas, hits absent-modulus short-circuit (`3 <= 1.saturating_add(usize::MAX)`), returns **`0x00`** (`C.storage[0]=1, C.storage[1]=0x00`).
  - `besu`, `erigon`, `ethrex`, `nethermind`: halt with **OOG** (`C.storage[0]=0`, burn all `6.5e18` gas).
- **Divergence claim:** Three-way split on `stateRoot` (`C.storage[0..1]`, balances) and `receiptsRoot` (`gasUsed`): `geth` (`0x03`) vs `reth` (`0x00`) vs `besu`/`erigon`/`ethrex`/`nethermind` (OOG).

#### F4 — 7-prime inversion fast-path & leading-zero / `>32B` base regression vector (Osaka)

- **Pre-state (Osaka fork):** EOA `A` (`balance = 10 ETH`), Harness contract `H` invoking `STATICCALL(0x05)` across all 7 curve primes (`BN254 Fr/Fp`, `BLS12-381 Fr`, `secp256k1 P/N`, `secp256r1 P/N`) with `exp = p - 2` and bases `{∅, 0, 1, 7, p-1, p, 2p, 2^256-1, 40B nonzero, 40B (2^63+3)*p, 1024B 0xa7}`, plus 40-byte leading-zero-padded `(exp, mod)`, `mod_len = 0`, and absent modulus (`base=32, exp=32, mod=48`, 40 body bytes), hashing all outputs and gas deltas into `H.storage[0]`.
- **Trigger:** Single Osaka tx `A -> H` (`gasLimit = 5_000_000`).
- **Per-client expected outcome:** All six clients compute identical output bytes and EIP-7883 gas costs (e.g. `BN254_Fr` `inv(7) = 0x06e9c21069503b73...`, `absent_mod_48` gas `= 17,928` with 48 zero bytes), storing the same digest in `H.storage[0]`.
- **Divergence claim:** None (regression vector confirming cross-client parity across all four prime-inversion shortcuts, CIOS Montgomery, `evmone`, and absent-modulus short-circuits).

#### F5 — Osaka EIP-7823 `len = 1024` vs `len = 1025` gas-vs-size ordering regression vector

- **Pre-state (Osaka fork):** EOA `A` (`balance = 10 ETH`), Harness `H` making three `STATICCALL(0x05)` calls and recording `(ok, gas_consumed, returndatasize)` for each: (1) `(1024, 1, 1024)` with `gas = 50,000`, (2) `(1025, 1, 1)` with `gas = 1,000` (`< 33,282`), (3) `(1025, 1, 1)` with `gas = 100,000` (`> 33,282`).
- **Trigger:** Single Osaka tx `A -> H` (`gasLimit = 500,000`).
- **Per-client expected outcome:** All six clients produce identical consensus state: Call 1 succeeds (`gas_consumed = 32,768`, `returndatasize = 1024` zero bytes); Call 2 fails (`ok = 0`, `gas_consumed = 1,000`, `returndatasize = 0`); Call 3 fails (`ok = 0`, `gas_consumed = 100,000`, `returndatasize = 0`). *(Only tracer error strings differ on Call 2: `ModExpBaseTooLarge` in `ethrex` vs `OutOfGas` in the other five.)*
- **Divergence claim:** None on consensus (`stateRoot` / `receiptsRoot` identical across all six clients).

## Conclusion

- **All four H2-2026 prime-inversion shortcuts (`ethrex` 7-prime `safegcd.rs` + CIOS Montgomery `modexp_montgomery.rs`, `erigon` 7-prime `gnark-crypto`/`math/big` + `uint256.ExpMod` + `evmone`, `nethermind` 6-prime variable-time 62-divstep `PrimeFieldInverse.cs`, and `evm2` 6-prime `U256::inv_mod`) and both absent-modulus short-circuits (`evm2`, `ethrex`) are consensus-sound** — verified by direct source review of all six trees and `3,675` differential vectors against live `geth` and `gnark-crypto`.
- **Osaka (EIP-7823 + EIP-7883) has zero consensus splits:** Besu fixed `OsakaGasCalculator` overflow clamping, every valid `<= 1024`-byte call fits well within 30-bit gas (`<= 528,449,536`), and every `> 1024`-byte call burns 100% of forwarded gas on all six clients (`ethrex`'s size-before-gas order and `nethermind`'s `(0, 2^32, 0)` `uint32` clamp are masked by the EIP-7823 halt).
- **Pre-Osaka (Prague EIP-2565) custom-chain gas-saturation splits exist across five clients (`F1`–`F3`):** `erigon` and `nethermind` prematurely saturate at `exp_len >= 2^32` (`11.45B` gas, `F1`); `besu` wraps `Long.MAX_VALUE * 3` at `exp_len >= 2^60` (`3.07e18` gas, `F2`); and `geth` + `reth` (`evm2`) undercharge `u64::MAX / 3` (`6.15e18 < Long.MAX_VALUE`) at `exp_len = 2^64 + 1` (`F3`), where live `geth` additionally truncates `expLenBig.Uint64() == 1` to return `0x03` while `evm2` returns `0x00` and the other four OOG. None of `F1`–`F3` is reachable on canonical mainnet (far above the 60M block gas limit, and eliminated on Osaka by EIP-7823). Verdict: `status: source-code-reviewed`, `impact: custom-chain`, `splits: [erigon, nethermind, besu, geth, reth]`.
