---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [6, 20, 34]
eips: [EIP-196, EIP-197, EIP-1108]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 203: BN254 precompiles (0x06/0x07/0x08) — custom G2 psi-endomorphism subgroup checks, affine AddG1, GLV, and ADX assembly

## Summary

No cross-client consensus divergence was found across all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) on the BN254 (`alt_bn128`) precompiles (`0x06 ECADD`, `0x07 ECMUL`, `0x08 ECPAIRING`; EIP-196, EIP-197, EIP-1108) across the four independent H2-2026 performance rewrites:

1. **Custom Dai-Lin-Zhao-Zhou G2 subgroup checks (`ethrex`, `nethermind`, `evm2/mcl.rs`, matching `gnark-crypto` in `geth`/`erigon`):** All three rewrites test `[x0 + 1]P + psi([x0]P) + psi^2([x0]P) == psi^3([2x0]P)` (`x0 = 4965661367192848881`) using identical verified `PSI_X = (9+u)^((p-1)/3)` and `PSI_Y = (9+u)^((p-1)/2)` constants, plain double-and-add (or signed NAF) scalar multiplication (never subgroup-assuming GLV), and Jacobian/projective conjugation `psi(X, Y, Z) = (conj(X)*PSI_X, conj(Y)*PSI_Y, conj(Z))`. Algebraically, `r | deg(phi)` and `gcd(deg(phi), 2p - r) = 1`, so the kernel meets the twist `E'(Fp2)` solely in `G2`, rejecting all cofactor torsion points (including prime factors `10069` and `5864401`). Both `nethermind` and `evm2/mcl.rs` call `mclBn_verifyOrderG2(0)` with no other MCL consumers in either codebase. Neither `E(Fp)` nor `E'(Fp2)` admits rational points with `x = 0` or `y = 0` (`2, 3 ∤ r` and `2, 3 ∤ 2p - r`).
2. **Hand-rolled affine `AddG1` (`erigon` `gnark_bn254.go`, `ethrex` `bn254.rs`):** `erigon`'s `AddG1` routes `a.X == b.X || a.IsInfinity() || b.IsInfinity()` to `gnark-crypto`'s `G1Affine.Add`, safely handling `O + O`, `O + P`, `P + O`, `P + (-P)`, and `P + P`; `G1Affine.IsInfinity()` checks `X == 0 && Y == 0`, and `(0, sqrt(3))` does not exist on `E(Fp)` (`Legendre(3, p) = -1`). `ethrex`'s `add_affine`/`double_affine` with variable-time 62-bit Bernstein-Yang `safegcd::inverse` handles all special cases identically.
3. **`ECPAIRING` 1-pair short-circuit & caching (`ethrex`, `nethermind`, `evm2/mcl.rs`):** `ethrex` decodes and validates every pair (including G2 subgroup checks on pairs with `G1 == O`) before skipping infinities and matching `points.len() == 1 => Ok(false)` (sound by bilinearity and non-degeneracy on prime-order `G1, G2`). `nethermind`'s lock-free seqlock `G2Cache` and `PairCache` store only fully validated entries, verify full 128/192-byte keys with `SequenceEqual`, and validate every pair across 32-pair stack chunks before returning.
4. **`ECMUL` Babai GLV + width-5 wNAF & x86-64 ADX/BMI2 assembly tower (`ethrex`):** `glv_split` keeps `|k1|, |k2| < 2^127 < 2^128` across all boundary scalars (`0, 1, 2^16-1, 2^16, 2^127, 2^128-1, 2^128, r-1, r, r+1, 2^256-1`), pins `GLV_BETA` matching `lambda`, and fits wNAF within `MAX_WNAF_DIGITS = 130` (max 129 for `u128::MAX`). Verbatim instruction-level checks on `fields.rs` confirm `x86::add`, `x86::sub`, `x86::mul`, and fused `x86::sum_of_products` (`< 1.38p < 2p` before final `cmovnc`) reduce bit-identically to modular arithmetic across all limb boundaries.

## Question

At the 2026-12-13 client pins, do any of the four H2-2026 BN254 (`0x06`/`0x07`/`0x08`) rewrites — `ethrex`'s ADX/BMI2 `Fq` tower, `safegcd` affine `ECADD`, Babai GLV + width-5 wNAF `ECMUL`, Dai-Lin-Zhao-Zhou G2 check, and 1-pair `ECPAIRING` short-circuit; `nethermind`'s custom `IsInG2` (`mclBn_verifyOrderG2(0)`) and seqlock G2/Miller-loop caches; `evm2`/`reth`'s `mcl.rs` Jacobian Frobenius `psi` check and direct `Fp` I/O; or `erigon`'s hand-rolled affine `AddG1` — diverge from EIP-196 / EIP-197 / EIP-1108 or from `geth` and `besu`?

## Hypotheses

- **H1 (G2 psi-endomorphism subgroup check soundness & `mclBn_verifyOrderG2(0)` side effects):** Custom Dai-Lin-Zhao-Zhou checks in `ethrex`, `nethermind`, and `evm2/mcl.rs` might accept twist cofactor torsion points (orders `10069`, `5864401`, or shifted `G2 + T`), mishandle `P == O` or `y == 0`, misapply Jacobian `psi` conjugation, or leave another MCL caller unvalidated after disabling global `mclBn_verifyOrderG2(0)`. *(Refuted — exact kernel `G2`, valid Jacobian `psi`, and no other MCL consumers.)*
- **H2 (Affine `AddG1` edge cases):** `erigon`'s hand-rolled affine `AddG1` or `ethrex`'s `add_affine`/`safegcd::inverse` might mishandle `(0, sqrt(3))` (if `IsInfinity()` checked `X == 0` alone), `P + (-P)`, `P + P`, `O + P`, `P + O`, or pointer aliasing. *(Refuted — `(0, sqrt(3))` does not exist on `E(Fp)`, `IsInfinity()` checks `X == 0 && Y == 0`, all special cases are guarded, and `sum` is a non-aliasing return value.)*
- **H3 (`ECPAIRING` 1-pair short-circuit, cache poisoning, & validation ordering):** `ethrex`'s `points.len() == 1 => Ok(false)` or `nethermind`'s `G2Cache`/`PairCache` and 32-pair chunk loop might skip validation of a trailing invalid/off-subgroup pair paired with infinity, or serve a stale/colliding cache entry. *(Refuted — all pairs are validated before short-circuiting or returning, and Nethermind's seqlock caches verify full 128/192-byte keys only after full validation.)*
- **H4 (`ECMUL` GLV boundary scalars & `ethrex` ADX asm limb-boundary reduction):** `ethrex`'s Babai GLV decomposition, width-5 wNAF (`MAX_WNAF_DIGITS = 130`), or branch-free x86-64 ADX/BMI2 CIOS `mul` / `sum_of_products` might overflow a limb or skip a final `-p` subtraction at `0, p-1, 2p-1` or scalars `0, 1, r-1, r, r+1, 2^128, u256::MAX`. *(Refuted — all bounds hold with headroom and verbatim asm verification yields zero mismatches.)*

## Findings

Per EIP-196 (`vendor/EIPs/EIPS/eip-196.md:42-62`), `ECADD (0x06)` and `ECMUL (0x07)` operate on `Y^2 = X^3 + 3` over `Fp` (`p = 21888242871839275222246405745257275088696311157297823662689037894645226208583`), encode infinity as `(0, 0)`, right-pad short inputs with zeros, ignore surplus bytes, reject any coordinate `>= p` or off-curve point, and accept any 32-byte scalar in `[0, 2^256 - 1]`. Per EIP-197 (`vendor/EIPs/EIPS/eip-197.md:40-59`), `ECPAIRING (0x08)` requires input length to be a multiple of 192 bytes (empty input returns `1`), encodes `a*i + b ∈ Fp2` as `(a, b)`, and mandates validating every G1 and G2 input — including the order-`r` G2 subgroup check (`r = 21888242871839275222246405745257275088548364400416034343698204186575808495617`) — before returning `1` or `0`. EIP-1108 (`vendor/EIPs/EIPS/eip-1108.md:53-57`) sets Istanbul+ gas costs to `150` (`ECADD`), `6000` (`ECMUL`), and `45000 + 34000 * k` (`ECPAIRING`).

### geth

- **Dispatch & backend:** `vendor/go-ethereum/core/vm/contracts.go:732-971` routes `0x06`/`0x07`/`0x08` through `crypto/bn256`, which selects `gnark-crypto v0.18.1` on `amd64 || arm64` (`vendor/go-ethereum/crypto/bn256/bn256_fast.go:5-26`, `go.mod:17`) and `crypto/bn256/google` on other architectures (`bn256_slow.go:5-24`).
- **G1/G2 decoding & subgroup check:** `gnark/g1.go:42-68` and `gnark/g2.go:30-63` check all-zero infinity via `!bitutil.TestBytes`, enforce `< p` via `SetBytesCanonical`, and verify `IsOnCurve()` and `IsInSubGroup()`. Inside `gnark-crypto@v0.18.1/ecc/bn254/g2.go:201-218`, `G2Affine.IsInSubGroup()` implements the exact Dai-Lin-Zhao-Zhou check `[x0 + 1]P + psi([x0]P) + psi^2([x0]P) == psi^3([2x0]P)`; the non-amd64/arm64 fallback (`google/twist.go:83-87`) multiplies by `Order` (`r`).
- **`ECADD`, `ECMUL`, `ECPAIRING` & caching:** `runBn256Add` (`contracts.go:756-768`) and `runBn256ScalarMul` (`:825-833`) zero-pad via `getData` and delegate to `gnark`'s `G1Affine.Add` and `ScalarMultiplication` (GLV). `runBn256Pairing` (`:896-923`) rejects `len(input)%192 > 0`, validates every `(G1, G2)` pair in order, and calls `gnark.PairingCheck` (`gnark/pairing.go:32-40`), which returns `true` for empty input. `NormalizeInput` (`contracts.go:790-792,855-857,945-947`) strips trailing zeros past 128/96 bytes for Add/Mul and requires `%192 == 0` for Pairing.

### besu

- **Native vs fallback dispatch:** `AbstractAltBnPrecompiledContract.java:38-57,110-127` uses `LibGnarkEIP196` (ConsenSys `gnark-crypto` JNI shim, fixed post-CVE-2025-30147, item #34) when available (`useNative = LibGnarkEIP196.ENABLED`), falling back to pure Java (`computeDefault`). Native calls slice to `Math.min(inputLen + 1, input.size())` (`:94,114`, `129` for Add, `97` for Mul, multiple-of-192 cap for Pairing).
- **Precompile semantics & Java fallback:**
  - `AltBN128AddPrecompiledContract.java:108-128`: right-pads via `extractParameter` (`Arrays.copyOfRange`), checks `Fq.isValid()` (`< p`, `Fq.java:90-92`) and `isOnCurve()`, then adds in `AbstractFieldPoint.add` (`AbstractFieldPoint.java:78-98`).
  - `AltBN128MulPrecompiledContract.java:71-74`: short-circuits `input.size() >= 64 && input[0..64] == 0^64` to `0^64` (sound since EIP-196 accepts all 32-byte scalars); `computeDefault` (`:120-139`) checks `isOnCurve()` and `n <= MAX_N` (`2^256 - 1`).
  - `AltBN128PairingPrecompiledContract.java:98-104,146-184`: returns `TRUE` on empty input, halts on `size % 192 != 0`, and in `computeDefault` validates every `p1.isOnCurve()` and `p2.isOnCurve() && p2.isInGroup()` (`AltBn128Fq2Point.java:107-109`: `multiply(CURVE_ORDER).isInfinity()`; for `p2 == O`, `Fq.inverse(0) == 0` at `Fq.java:125-127` and `AbstractFqp.inverse` at `AbstractFqp.java:206-233` keep `O.doub() == O`).
  - Opt-in Caffeine result caching (`AbstractPrecompiledContract.java:62,111-114`, default `false`) keys on the full semantic prefix bytes (`getCacheKey`) and verifies `cachedInput.equals(...)`.

### erigon

- **Backend & hand-rolled affine `AddG1`:** Uses `gnark-crypto v0.22.0` (`vendor/erigon/go.mod:30`). `vendor/erigon/common/crypto/bn254/gnark_bn254.go:61-73` replaces `G1Affine.Add`'s Jacobian path for distinct non-infinity inputs:
  ```go
  // vendor/erigon/common/crypto/bn254/gnark_bn254.go:61-73
  func AddG1(a, b *bn254.G1Affine) (sum bn254.G1Affine) {
      if a.X.Equal(&b.X) || a.IsInfinity() || b.IsInfinity() {
          sum.Add(a, b)
          return sum
      }
      var slope, dx fp.Element
      dx.Sub(&b.X, &a.X)
      slope.Sub(&b.Y, &a.Y)
      slope.Mul(&slope, dx.Inverse(&dx))
      sum.X.Square(&slope).Sub(&sum.X, &a.X).Sub(&sum.X, &b.X)
      sum.Y.Sub(&a.X, &sum.X).Mul(&sum.Y, &slope).Sub(&sum.Y, &a.Y)
      return sum
  }
  ```
- **Edge-case audit:**
  - `a.IsInfinity() || b.IsInfinity()` handles `O + P`, `P + O`, and `O + O`; `a.X.Equal(&b.X)` catches both `P + P` (doubling) and `P + (-P)` (returning infinity `(0, 0)`), delegating all five cases to `gnark`'s `G1Affine.Add`.
  - `(0, sqrt(3))` does not exist over `Fp` (`3^((p-1)/2) ≡ p - 1 ≠ 1`), and `gnark-crypto`'s `G1Affine.IsInfinity()` checks `p.X.IsZero() && p.Y.IsZero()` (never `X == 0` alone).
  - For distinct non-infinity points, `dx = b.X - a.X != 0`, `dx.Inverse(&dx)` is well-defined, and the named return `sum` cannot alias `a` or `b`.
- **Decoding, `ECMUL`, & `ECPAIRING`:** `UnmarshalCurvePointG1` (`gnark_bn254.go:28-57`) and `UnmarshalCurvePointG2` (`:86-122`) return `nil` on all-zero buffers without clearing `point`, which is safe because every caller in `vendor/erigon/execution/vm/contracts.go:753,759,805,876,882` passes a freshly zero-initialized `bn254.G1Affine{}` / `G2Affine{}`. Non-zero points check `SetBytesCanonical` (`< p`) and `IsInSubGroup()` (curve + Dai-Lin-Zhao-Zhou on G2). `runBn254ScalarMul` (`contracts.go:804-814`) and `runBn254Pairing` (`:863-900`) validate every pair before `bn254.PairingCheck(as, bs)`.

### evm2

*(Covers both `vendor/evm2` and `vendor/reth`, mapped to consensus client `reth`.)*

- **Backend selection (`reth` default vs `--features bn254-mcl`):** `vendor/evm2/crates/evm2/src/precompiles/bn254/mod.rs:20-30` dispatches `bn254-mcl` -> `mcl::MclOps`, `bn` -> `substrate::SubstrateOps`, default -> `arkworks::ArkworksOps`. Standalone `evm2` enables `bn254-mcl` in its crate `default` features (`vendor/evm2/crates/evm2/Cargo.toml:113-125`), whereas `reth` imports `evm2` with `default-features = false` (`vendor/reth/Cargo.toml:452`) and keeps `bn254-mcl` **opt-in** (`vendor/reth/bin/reth/Cargo.toml:114-141`, noting an MCL exit-time JIT destructor crash risk on other threads). Thus default `reth` runs `ArkworksOps`, while `reth --features bn254-mcl` (and default `evm2`) runs `MclOps`.
- **`mcl.rs` direct `Fp` I/O & G2 Jacobian Frobenius `psi` check:**
  - `MclOps::init()` (`vendor/evm2/crates/evm2/src/precompiles/bn254/mcl.rs:34-47`) initializes `CurveType::SNARK`, disables MCL's 254-bit G2 order check via `mclBn_verifyOrderG2(0)` (`:42`), and asserts `mclBn_getCurveType() == CurveType::SNARK`. No other crate in `evm2` or `reth` uses MCL.
  - `read_fp` (`mcl.rs:161-174`) rejects `*input >= FQ_MODULUS` before reversing to little-endian and calling `fp.set_little_endian`; `read_fp2` (`:187-197`) decodes `[imag, real]` into `d[1], d[0]`; `encode_fp` (`:177-184`) calls `mclBnFp_serialize` and reverses to big-endian; `read_scalar` (`:114-121`) uses `set_little_endian_mod`.
  - `read_g2` (`mcl.rs:90-111`) maps `(0, 0)` to `G2::zero()`, sets `z = (1, 0)`, checks `p.is_valid()` (twist equation), and runs `g2_in_subgroup(&p)` (`:209-269`):
    ```rust
    // vendor/evm2/crates/evm2/src/precompiles/bn254/mcl.rs:239-268
    let psi = |a: &G2| {
        let mut r = G2::zero();
        r.x = &conj(&a.x) * psi_x;
        r.y = &conj(&a.y) * psi_y;
        r.z = conj(&a.z);
        r
    };
    let mut xp = p.clone();
    for i in (0..BN_X.ilog2()).rev() {
        let mut doubled = G2::zero();
        G2::dbl(&mut doubled, &xp);
        xp = doubled;
        if (BN_X >> i) & 1 == 1 { xp += p; }
    }
    let psi_xp = psi(&xp);
    let psi2_xp = psi(&psi_xp);
    let mut rhs = G2::zero();
    G2::dbl(&mut rhs, &psi(&psi2_xp));
    let mut lhs = psi2_xp;
    lhs += &psi_xp; lhs += &xp; lhs += p;
    lhs == rhs
    ```
    Because `conj` is a field automorphism, `conj(z)^k = conj(z^k)` preserves Jacobian/projective equivalence and maps `z == 0` to `0`. Plain double-and-add over `i = 61..=0` (`BN_X.ilog2() == 62`) avoids `G2::mul`'s subgroup-assuming GLV.
- **Precompile wrappers & parity:** `run_add` (`mod.rs:231-241`), `run_mul` (`:244-254`), and `run_pair` (`:257-279`) right-pad to 128/96 bytes, enforce `len % 192 == 0`, and in `pairing_check_with` (`:95-116`) validate every `(G1, G2)` pair before skipping infinities and invoking `mclBn_millerLoopVec` + `final_exp` (`mcl.rs:146-157`), `Bn254::multi_pairing` (`arkworks.rs:60-62`), or `bn::pairing_batch` (`substrate.rs:54-57`).

### ethrex

- **Default activation & precompile framing:** `NativeCrypto` (`vendor/ethrex/crates/common/crypto/native.rs:48-58`) unconditionally dispatches BN254 `ECADD`/`ECMUL`/`ECPAIRING` to `crate::bn254`. `vendor/ethrex/crates/vm/levm/src/precompiles.rs:1282-1334,1413-1449` pads Add/Mul via `fill_with_zeros` to 128/96 bytes, enforces `calldata.len().is_multiple_of(192)` on Pairing, charges Istanbul gas (`gas_cost.rs:387-391,1230-1239`: `150`, `6000`, `45000 + 34000*k`), and validates all coordinates `< ALT_BN128_PRIME` before invoking `crypto`.
- **x86-64 BMI2/ADX branch-free `Fq` assembly tower (`bn254/fields.rs:28-532`):**
  - Runtime feature gate `adx_supported()` (`fields.rs:523-532`) checks `bmi2 && adx`, otherwise running `ADX = false` through `ark-bn254`.
  - `x86::add` (`:43-80`) adds `< 2p < 2^255` (no 5th carry word) and reduces via `sub/sbb` + `cmovnc`. `x86::sub` (`:84-122`) masks `p` by the borrow (`sbb mask, mask`), also backing `Neg` (`:622`: `sub([0;4], self.0)`, keeping `-0 == 0`). `Fe::halve` (`:568-584`) adds `p` iff odd (`x + p < 2^255`) and shifts right by 1.
  - `x86::mul` (`:131-285`) runs 4-round CIOS with `MODULUS_AND_INV[4] = 0x87d2_0782_e486_6389 = -p^-1 mod 2^64`, using `xor {z:e},{z:e}` to clear `CF`/`OF` before each `mulx`/`adcx`/`adox` chain, and finishes with `sub/sbb` + `cmovc`.
  - `x86::sum_of_products` (`:296-520`, backing `Fe2::mul` at `:748-763`) fuses `(a0*b0 + a1*b1)/2^256 mod p`: per-row intermediate sum is `< (2*(p-1) + p) * 2^64 < 0.568 * 2^320` (no top-limb overflow), and final unreduced result is `< (2p^2 / 2^256) + p < 1.38p < 2p`, so one `sub/sbb` + `cmovnc` yields exact `[0, p - 1]`. All 358 verbatim asm instructions across `add`/`sub`/`mul`/`sum_of_products` were emulated and matched exact modular arithmetic with zero mismatches.
- **Dai-Lin-Zhao-Zhou G2 subgroup check (`bn254.rs:174-385`):** Uses identical `SEED`, `PSI_X`, `PSI_Y`, a verified 63-digit `SEED_NAF` (`seed_naf()` at `:342-368`), and `G2Jacobian<ADX>` (`dbl-2009-l`, `madd-2007-bl`, `add-2007-bl`, Jacobian `psi`, and `same_point` checking `is_identity()` first).
- **Affine `ECADD` (`bn254.rs:388-417`) & `safegcd::inverse` (`:768-1026`):** Handles `None` (infinity), `x1 == x2 && (y1 != y2 || y1.is_zero())` -> `None`, `P + P` -> `double_affine`, and general `add_affine` using variable-time 62-bit batched divsteps (`safegcd::inverse`: `i` stays in `1..=62` avoiding shift overflow, `f[len-1]` carries the exact sign of `f`, and `normalize` maps `(-2p, p)` to `(0, p)`).
- **Babai GLV + width-5 wNAF `ECMUL` (`bn254.rs:93-114,537-765`):** `decode_g1` runs before `k.is_zero()` (so invalid point with scalar `0` errors). Scalars `<= 16` bits run `mul_double_and_add`; `> 16` bits run `mul_glv`:
  ```rust
  // vendor/ethrex/crates/common/crypto/bn254.rs:608-616
  fn glv_split(k: &[u64; 4]) -> Option<((bool, u128), (bool, u128))> {
      let c1 = mul_high_256(k, &GLV_G1)?;
      let c2 = mul_high_256(k, &GLV_G2)?;
      let k1 = sub_256(&sub_256(k, &mul_128(c1, GLV_N11)), &mul_128(c2, GLV_N12));
      let k2 = sub_256(&mul_128(c1, GLV_N12), &mul_128(c2, GLV_N22));
      Some((signed_128(&k1)?, signed_128(&k2)?))
  }
  ```
  `GLV_BETA` is pinned to match `lambda = GLV_N11 * GLV_N12^-1 mod r` on `G1`; `|k1|, |k2| < 2^127 < 2^128` for all `k < r` (with `mul_double_and_add` fallback on `None`); width-5 `wnaf` (`:681-717`) handles carry into bit 128 in `MAX_WNAF_DIGITS = 130` (max 129 digits for `u128::MAX`); `odd_multiples` (`:721-765`) batch-inverts `[P, 3P, ..., 15P]` via Montgomery's trick.
- **`ECPAIRING` 1-pair short-circuit & streaming Miller loop (`bn254.rs:122-145`, `pairing.rs:1-302`):** `pairing_check` validates every pair in `pairs` (`decode_g1` + `decode_g2`, including `g2_in_subgroup`) **before** skipping infinities and matching `points.len() == 0 => Ok(true)`, `1 => Ok(false)`, `_ => pairing::pairing_is_one(&points)`. `pairing.rs` pairs sparse lines (`mul_034_by_034` + `mul_by_01234`), computes `cyclotomic_exp_by_seed` via an exact 62-square / 17-mul addition chain (`== SEED`), and runs Fuentes-Castañeda `final_exponentiation` (cofactor coprime to `r`).

### nethermind

- **Precompile framing & MCL initialization:** `BN254AddPrecompile.cs:25-63` (`150` gas, clamps/pads to 128 bytes; `RunPaddedInput` lacks `[SkipLocalsInit]`, so `stackalloc` zero-initializes padding), `BN254MulPrecompile.cs:25-63` (`6000` gas, clamps/pads to 96 bytes), and `BN254PairingCheckPrecompile.cs:21-29` / `std/BN254PairingCheckPrecompile.cs:17-24` (`45000 + 34000*k` gas, enforces `% 192 == 0`). `BN254` static constructor (`BN254.cs:29-42`) initializes `MCL_BN_SNARK1`, disables MCL's implicit 254-bit order check via `mclBn_verifyOrderG2(0)` (`:35`; no other Nethermind component calls MCL), and loads `PsiCoefficients[0..2]` matching `PSI_X`/`PSI_Y`.
- **Custom `IsInG2` (`BN254.cs:320-372,388-422`):**
  ```csharp
  // vendor/nethermind/src/Nethermind/Nethermind.Evm.Precompiles/BN254.cs:388-409
  internal static bool IsInG2(in mclBnG2 point)
  {
      mclBnG2 xQ = point;
      for (int bit = BitOperations.Log2(Seed) - 1; bit >= 0; bit--)
      {
          mclBnG2_dbl(ref xQ, xQ);
          if ((Seed >> bit & 1) != 0)
              mclBnG2_add(ref xQ, xQ, point);
      }
      Unsafe.SkipInit(out mclBnG2 left);
      mclBnG2_add(ref left, xQ, point);
      mclBnG2 psi = xQ;
      Psi(ref psi); mclBnG2_add(ref left, left, psi);
      Psi(ref psi); mclBnG2_add(ref left, left, psi);
      Psi(ref psi); mclBnG2_dbl(ref psi, psi);
      return mclBnG2_isEqual(left, psi) == 1;
  }
  ```
  `DeserializeG2` (`:320-372`) maps 128 zero bytes to infinity, checks `G2Cache`, deserializes `x_im, x_re, y_im, y_re` via `mclBnFp_deserialize` (`< p`), sets `z = (1, 0)`, checks `mclBnG2_isValid(point) == 1` (twist equation), and runs `IsInG2(point)`. `Psi` (`:415-422`) negates `d1` of `x, y, z` and multiplies `x, y` by `PsiCoefficients[0..1]`.
- **Seqlock `G2Cache` & `PairCache` (`BN254.std.cs:15-156`) & chunked pairing (`BN254.cs:126-276`):**
  - `G2Cache` (4,096 slots) and `PairCache` (1,024 slots, gated by approximate 4,096-entry `PairSeen` / `PairScore` admission filter) reside in 64-byte-aligned `NativeMemory` with 8-byte-aligned `Version` words. Writers acquire the odd write bit via `Interlocked.CompareExchange`, write payload + full 128/192-byte key, and release via `Volatile.Write(..., version + 2)` (32-bit wrap to `0` degrades cleanly to a cache miss). Readers read `Version`, copy payload + `SequenceEqual` full key, execute `Interlocked.MemoryBarrier()`, and re-check `Version`.
  - Only **fully validated** non-infinity G2 points (`DeserializeG2` line 370) and non-infinity `(G1, G2)` pairs (`CheckPairingSingle` line 177, `CheckPairingVector` line 236) are ever stored. Both `CheckPairingSingle` (`:152-184`) and `CheckPairingVector` (`:186-276`, chunking stack buffers at `MaxStackPairCount = 32`) validate every pair across all chunks before skipping infinities or finalizing `mclBn_finalExp`. `BN254.Mul` (`:101-123`) uses `mclBnFr_setBigEndianMod` for full `[0, 2^256 - 1]` scalar reduction.

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` (`reth`) | `ethrex` | `nethermind` | Consensus split? |
|---|---|---|---|---|---|---|---|
| Default BN254 backend | `gnark-crypto v0.18.1` (`amd64`/`arm64`), `google` fallback | `LibGnarkEIP196` native (`gnark`), pure Java fallback | `gnark-crypto v0.22.0` + affine `AddG1` | `arkworks` (default `reth`); `mcl` (`--features bn254-mcl`, default `evm2`); `substrate` (`bn`) | Custom `bn254` (`ark-bn254` + x86-64 ADX/BMI2 asm tower) | `Nethermind.MclBindings` (`MCL_BN_SNARK1`) | **No** |
| G2 subgroup check (`0x08`) | Dai-Lin-Zhao-Zhou (`gnark`); `Order*P` (`google`) | Dai-Lin-Zhao-Zhou (native); `r*P == O` (Java) | Dai-Lin-Zhao-Zhou (`gnark`) | `arkworks`; Dai-Lin-Zhao-Zhou w/ Jacobian `psi` (`mcl.rs`, `verifyOrderG2(0)`) | Dai-Lin-Zhao-Zhou w/ `SEED_NAF` & Jacobian `psi` | Dai-Lin-Zhao-Zhou w/ double-and-add & `Psi` (`verifyOrderG2(0)`) | **No** |
| Twist torsion (`10069`, `5864401`) & `P == O` | Rejects torsion (incl. w/ `G1=O`); accepts `O` | Rejects torsion; accepts `O` | Rejects torsion; accepts `O` | Rejects torsion; accepts `O` (all 3 backends) | Rejects torsion; accepts `O` | Rejects torsion; accepts `O` | **No** |
| `ECADD (0x06)` affine / special cases | `gnark` `G1Affine.Add` | Native `gnark` / Java `AbstractFieldPoint.add` | Hand-rolled affine `AddG1`; falls back on `a.X==b.X \|\| IsInfinity` | `mcl`/`arkworks`/`substrate` G1 add | `add_affine`/`double_affine` + `safegcd::inverse` | `mclBnG1_add` + `normalize` | **No** |
| `ECMUL (0x07)` GLV & boundary scalars | `gnark` `mulGLV` (`[0, 2^256-1]`) | Native `gnark` / Java (`O` fast path) | `gnark` `ScalarMultiplication` | `set_little_endian_mod` / `from_be_bytes_mod_order` | `<=16b` dbl-and-add; `>16b` Babai GLV + w5 wNAF | `mclBnFr_setBigEndianMod` + `mclBnG1_mul` | **No** |
| `ECPAIRING (0x08)` 1-pair & validation order | Validates all pairs before `PairingCheck` | Validates all pairs before pairing | Validates all pairs before `PairingCheck` | Validates all pairs in `pairing_check_with` before `millerLoopVec` | Validates all pairs before `1 => Ok(false)` short-circuit | Validates all pairs across 32-pair chunks + seqlock caches | **No** |
| Istanbul+ gas (`0x06`/`0x07`/`0x08`) | `150` / `6000` / `45000+34000k` | `150` / `6000` / `45000+34000k` | `150` / `6000` / `45000+34000k` | `150` / `6000` / `45000+34000k` | `150` / `6000` / `45000+34000k` | `150` / `6000` / `45000+34000k` | **No** |

## Empirical tests

### Probe execution

Probe: [check_bn254_rewrites.go](probe/check_bn254_rewrites.go)

Command: `cd vendor/go-ethereum && go run ../../items/203/probe/check_bn254_rewrites.go`

```text
[PASS] Check 1: G2 Dai-Lin-Zhao-Zhou psi-endomorphism subgroup check soundness verified
       - deg(phi) mod r == 0, gcd(deg(phi), 2p-r) == 1, PSI_X/PSI_Y exact
       - No x=0 or y=0 points on G1 or G2 (2 and 3 do not divide r or 2p-r)
       - T_10069   = 04f5995708eea7e98f4b5ce140fc826bf41f231a868966cc30f18195e6d9e7f21e31ae3d374bfc9d2e09d7f4f1d01cc5e159f9ae0c25e87c56377c82f1ff85fa11ef67cae66e96ffeb30e5c802d97faad4cfbe887b6d8b1556111225d77d042606bbfd671c8ac0290acaabc62142c214eb7449997672b5881c811d53c7ad116f
       - T_5864401 = 06a1098bb10ab63e961fe60e9474ddb0b252e0d1dc5e26833ed5c41036cd30721c93163687d2ebaca3240787d09ab1a558686cc99bee0aaf59e137a12b6e89102b699300383506abe9db8b2c7669762ccbe43248c51b2e6c5ce8243e822342ed091da4fc23849c03b9b4a923541103c4b00389c8365488205c92f498b16b4989
[PASS] Check 2: Affine AddG1 (Erigon/Ethrex formula) matches geth 0x06 on 36/36 pairs + padding/bounds
       - (0, sqrt(3)) non-existent on E(Fp); IsInfinity((0,1))=false, IsInfinity((0,0))=true
       - Verified O+O, O+P, P+O, P+(-P)=O, P+P, P+Q, and x=p-1 boundary point
[PASS] Check 3: ECPAIRING 1-pair short-circuit, chunk boundaries (k=2,32,33,34), and validation ordering verified
[PASS] Check 4: ECMUL GLV boundary scalars (18 vectors), width-5 wNAF (maxLen=129<=130), & ADX CIOS (484 pairs, final-sub=29) verified

ALL CHECKS PASSED
```

*(Supplementary static checks parsed all 358 verbatim x86-64 asm instructions from `vendor/ethrex/crates/common/crypto/bn254/fields.rs` — `add=16, sub=17, mul=131, sum_of_products=194` — and verified bit-exact equivalence across 144 edge-value pairs and 1,000 random quads, alongside `safegcd::inverse` across 1,021 inputs, `cyclotomic_exp_by_seed == x0`, and `final_exponentiation` hard-part exponent cofactor coprimality.)*

### Fuzzing vectors

#### F1 — G2 cofactor torsion (`10069`, `5864401`) & shifted `G2 + T` subgroup check (`0x08`)

- **Pre-state (Prague/Osaka):** EOA `A` (`balance = 1 ETH`, `nonce = 0`); harness contract `H` calling `STATICCALL(gas, 0x08, ptr, len, out, 32)` and storing `(success, returndata)` to storage.
- **Trigger:** Transactions calling `H` with `0x08` calldata of length `192` bytes:
  - **F1a (order-10069 torsion with `G1 = G1_gen`):** `G1_gen` (`0x00..01 || 0x00..02`, 64 B) `|| T_10069` (`0x04f5995708eea7e98f4b5ce140fc826bf41f231a868966cc30f18195e6d9e7f21e31ae3d374bfc9d2e09d7f4f1d01cc5e159f9ae0c25e87c56377c82f1ff85fa11ef67cae66e96ffeb30e5c802d97faad4cfbe887b6d8b1556111225d77d042606bbfd671c8ac0290acaabc62142c214eb7449997672b5881c811d53c7ad116f`, 128 B).
  - **F1b (order-5864401 torsion with `G1 = O`):** `0x00^64 || T_5864401` (`0x06a1098bb10ab63e961fe60e9474ddb0b252e0d1dc5e26833ed5c41036cd30721c93163687d2ebaca3240787d09ab1a558686cc99bee0aaf59e137a12b6e89102b699300383506abe9db8b2c7669762ccbe43248c51b2e6c5ce8243e822342ed091da4fc23849c03b9b4a923541103c4b00389c8365488205c92f498b16b4989`, 128 B).
  - **F1c (`G2 = O` control):** `G1_gen || 0x00^128`.
- **Per-client expected outcome:** All six clients (`geth`, `besu`, `erigon`, `reth` default & `--features bn254-mcl`, `ethrex`, `nethermind`) fail `F1a` and `F1b` (`success = 0`, all supplied subcall gas consumed) and succeed on `F1c` (`success = 1`, `returndata = 0x00..01`, `79,000` gas).
- **Divergence claim:** None (regression vector covering all three custom Dai-Lin-Zhao-Zhou G2 checks and `mclBn_verifyOrderG2(0)`).

#### F2 — `ECPAIRING (0x08)` 1-pair short-circuit, 32-pair chunk boundary, & trailing-invalid-pair ordering

- **Pre-state (Prague/Osaka):** Same harness `H` executing `STATICCALL` to `0x08` (invoked twice sequentially to warm Nethermind's `G2Cache` and `PairCache`).
- **Trigger:**
  - **F2a (1 valid non-infinity pair + trailing invalid G2 with `G1 = O`, 384 B):** `(G1_gen || G2_gen) || (0x00^64 || T_10069)`.
  - **F2b (1 valid non-infinity pair flanked by valid infinities, 576 B):** `(0x00^64 || G2_gen) || (G1_gen || G2_gen) || (G1_gen || 0x00^128)`.
  - **F2c (33 pairs crossing Nethermind's `MaxStackPairCount = 32` boundary, 6,336 B):** `16 * [(G1_gen, G2_gen), (-G1_gen, G2_gen)] || (0x00^64 || T_5864401)`.
- **Per-client expected outcome:** All six clients reject `F2a` and `F2c` (`success = 0`, consume all supplied subcall gas) and succeed on `F2b` (`success = 1`, `returndata = 0x00^32`, `147,000` gas).
- **Divergence claim:** None (confirms `ethrex` 1-pair short-circuit never bypasses trailing validation and `nethermind` `PairCache` / multi-chunk accumulation never masks chunk-2 errors).

#### F3 — `ECADD (0x06)` affine edge cases & coordinate boundaries

- **Pre-state (Prague/Osaka):** Harness `H` calling `STATICCALL` to `0x06`.
- **Trigger:**
  - **F3a (`P + (-P)` cancellation):** `G1_gen || (0x00..01, p - 2 = 0x30644e72e131a029b85045b68181585d97816a916871ca8d3c208c16d87cfd45)`.
  - **F3b (`P + P` doubling on `x = p - 1` boundary point):** `(p - 1, sqrt(2)) || (p - 1, sqrt(2))` where `p - 1 = 0x30644e72e131a029b85045b68181585d97816a916871ca8d3c208c16d87cfd46`, `sqrt(2) = 0x279d7bc4e184e3a57f5fa684690c6df6b484a7f1daa1de608d266a2a4be6593f`.
  - **F3c (distinct affine addition `G1_gen + (p - 1, sqrt(2))`):** exercises Erigon's `AddG1` fast path and Ethrex's `add_affine`/`safegcd::inverse`.
  - **F3d (non-canonical `x = p`):** `p || 0x00^96` (32-byte `p` followed by zeros).
- **Per-client expected outcome:** All six clients return `0x00^64` on `F3a`, identical 64-byte doubled/summed affine coordinates (`150` gas) on `F3b` and `F3c`, and halt (`success = 0`, all gas consumed) on `F3d`.
- **Divergence claim:** None (confirms Erigon `AddG1` and Ethrex `add_affine`/`safegcd` parity).

#### F4 — `ECMUL (0x07)` GLV boundary scalars & `ethrex` `SMALL_SCALAR_BITS` / wNAF cutoffs

- **Pre-state (Prague/Osaka):** Harness `H` calling `STATICCALL` to `0x07`.
- **Trigger:** Calls to `0x07` with `G1_gen` (64 B) concatenated with 32-byte big-endian scalars `s ∈ {0, 1, 2^16 - 1, 2^16, 2^127, 2^128 - 1, 2^128, r - 1, r, r + 1, p - 1, p, 2^256 - 1}`, plus `(0x00^64 || 0xff^32)` and `(invalid_G1=(1,3) || 0x00^32)`.
- **Per-client expected outcome:** All six clients return `0x00^64` for `s ∈ {0, r}` and `(O, 2^256 - 1)`, `G1_gen` for `s ∈ {1, r + 1}`, `-G1_gen` for `s = r - 1`, identical affine multiples across all remaining scalars (`6,000` gas each), and halt (`success = 0`, all gas consumed) on `((1, 3), 0)`.
- **Divergence claim:** None (confirms `ethrex` Babai GLV + width-5 wNAF and `mclBnFr_setBigEndianMod` parity across all scalar boundaries).

## Conclusion

- **No cross-client consensus divergence** was found across any of the four H2-2026 BN254 (`0x06`/`0x07`/`0x08`) rewrites (`ethrex` ADX/BMI2 tower + `safegcd` + GLV/wNAF + Dai-Lin-Zhao-Zhou G2 + 1-pair short-circuit; `nethermind` `IsInG2` + seqlock G2/Miller-loop caches; `evm2`/`reth` opt-in `mcl.rs` Jacobian `psi` + direct `Fp` I/O; `erigon` affine `AddG1`) when compared against `geth`, `besu`, and EIP-196/197/1108.
- Both algebraic proofs (`gcd(deg(phi), 2p - r) = 1`, absence of `x = 0` and `y = 0` rational points, `< 1.38p < 2p` fused `sum_of_products` bound) and empirical verification against `go-ethereum`'s Prague precompiles confirm sound cross-client equivalence.
- Verdict: `status: source-code-reviewed`, `impact: none`.
