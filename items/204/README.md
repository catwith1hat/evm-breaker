---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [32, 54, 69, 74, 77, 182]
eips: [EIP-152, EIP-196, EIP-197, EIP-198, EIP-2537, EIP-2565, EIP-4844, EIP-7823, EIP-7883, EIP-7951, EIP-8024]
splits: [erigon]
# main_md_summary: Erigon's default-on precompile cache serves hits on a keyless 128-bit maphash (key, check) without raw-key equality check (synthetic-state split); all six clients' SIMD JUMPDEST/noPushBefore analyzers (including EIP-8024) and custom EXP/u256_div fast paths converge.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 204: Precompile result caches, SIMD JUMPDEST / noPushBefore analysis, and custom EXP / u256_div fast paths

## Summary

Audit of three H2-2026 EVM hot-path optimization surfaces across all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`):

1. **Precompile result caches — 5-of-6 vs 1-of-6 soundness split (`splits: [erigon]`, `impact: synthetic-state`)**: Five clients (`geth`, `besu`, `reth`/`evm2`, `ethrex`, `nethermind`) retain and byte-compare the exact raw or normalized input key on every cache hit. **Only `erigon`** (`vendor/erigon/execution/vm/precompile_cache.go:42-57,100-103`, default-on via `PRECOMPILE_CACHE=true`) discards input bytes and accepts cache hits solely on a **128-bit non-cryptographic `hash/maphash` tag `(key, check)`** computed from two per-process random seeds (`maphash.MakeSeed()`), without raw-key equality verification. Any pair of distinct normalized inputs for the same `(forkTier, address)` colliding on `(key, check)` silently returns the first call's cached output with no upstream guard, diverging `stateRoot`/`receiptsRoot`. Because remote collision crafting without seed disclosure requires `~2^128` targeted work (`~2^-97` birthday bound across the 8 MiB cache), this classifies as **`synthetic-state`**. All other precompile-cache invariants — fork partitioning (including Prague vs Osaka EIP-7823 `MODEXP`), OOG gas settlement on warm hits, error non-caching (or spec-scoped deterministic error caching in Nethermind/Besu), input normalization, and output slice immutability — hold across all six clients.
2. **SIMD `JUMPDEST` analyzers & `noPushBefore` skip-analysis — 6-of-6 convergent**: Per `vendor/EIPs/EIPS/eip-8024.md:75`, "`JUMPDEST` analysis is unchanged. In particular, if `code[i]` is at an instruction boundary and is one of these opcodes, and `code[i + 1]` is `0x5b` (`JUMPDEST`), then `code[i + 1]` is a valid jump target." Every client — including Erigon's `noPushBefore` hashless-initcode fast path (`execution/vm/contract.go:68-98`) and SSSE3/SSE4.1/AVX2/AVX-512/NEON/SWAR analyzers across `erigon`, `ethrex`, `evm2`, `besu`, and `nethermind` — masks strictly `PUSH1..PUSH32` (`0x60..0x7f`), treats `DUPN`/`SWAPN`/`EXCHANGE` (`0xe6..0xe8`) as 1-byte opcodes during jumpdest scanning, and handles `PUSH32` chunk straddling and 33-byte trailing padding identically.
3. **Custom `EXP` & `u256_div` fast paths — 6-of-6 convergent**: Erigon's `expOdd` 62-squaring cubic binomial expansion and `expEven`/`log2Exact`, Ethrex's Knuth Algorithm D `u256_div::udivrem` (`u2 == d1 && u1 == d0` shortcut) and closed-form `wrapping_pow`, Nethermind's zkEVM 7-term binomial `WordPower.Exp` and `WordDivision.DivRem`, and Besu's `UInt256` power-of-two `div` fast path and `ExpOperationV2` are mathematically equivalent to canonical 256-bit arithmetic (`mod 2^256` / truncating division).

## Question

Do the 2026-12-13 precompile result caches, vectorized `JUMPDEST` / lazy `noPushBefore` analyzers (including EIP-8024 `DUPN`/`SWAPN`/`EXCHANGE` interaction), or custom `EXP` / `DIV` / `SDIV` arithmetic fast paths introduce any cross-client execution divergence?

## Hypotheses

- **H1 (Precompile cache keyless collision)**: A client omitting raw-key comparison on a precompile cache hit can return a mismatched output on a hash collision with no upstream guard.
- **H2 (Precompile cache fork / gas / mutation leaks)**: Sharing a precompile cache across fork transitions (e.g., Prague vs Osaka EIP-7823 `MODEXP` 1024-byte cap or EIP-7883 pricing), mishandling OOG gas burn on a warm hit, caching stateful/custom `GasParams` results, or aliasing returned output slices could diverge post-state.
- **H3 (SIMD `JUMPDEST` carry / `noPushBefore` / EIP-8024)**: A SIMD carry bug across 32-byte or 64-byte push-free chunks, stale reused initcode bitmap bits, or treating EIP-8024 `0xe6..0xe8` as masking a following `0x5b` (or failing to mask `0x60 0x5b`) would diverge `JUMP`/`JUMPI` validity.
- **H4 (Custom `EXP` / `u256_div` edge cases)**: Overflow, modular-inverse, or trial-quotient edge cases in Erigon's `expOdd`/`expEven`/`log2Exact`, Ethrex's Knuth Alg D `u256_div`, or Nethermind's `WordPower.Exp` could produce a wrong 256-bit stack word.

## Findings

### geth

- **Precompile cache (`vendor/go-ethereum/core/vm/precompile_cache.go`, `contracts.go`, `evm.go`)**:
  - `PrecompileCache` (`precompile_cache.go:41-63,77-184`) partitions per-scope `lru.SizeConstrainedCache[string, []byte]` by `precompileCacheScope{set *PrecompiledContracts, addr common.Address}` (1 MiB per scope, max input 8,192 B, max output 1,024 B, **`minCacheablePrecompileGas = 25000`**). Exact Go `string` keys prevent false-positive collisions; both `load` and `store` deep-copy via `common.CopyBytes`:
    ```go
    // vendor/go-ethereum/core/vm/precompile_cache.go:149-153,182
    if output, ok := results.Get(string(key)); ok {
        ...
        return common.CopyBytes(output), true
    }
    results.Add(string(key), common.CopyBytes(output))
    ```
  - `activePrecompiledContracts(rules)` (`contracts.go:215-234`) returns distinct static map pointers for every fork (`Homestead`..`Osaka`; `Bogota`/`Amsterdam` share `&PrecompiledContractsOsaka` because their precompile set/semantics are unchanged). `RunPrecompiledContract` (`:268-300`) deducts `RequiredGas` (returning `ErrOutOfGas` before lookup) and executes Amsterdam's `stateDB.Touch(address)` (`:279-281`) unconditionally on hit and miss; errors are never cached (`err == nil` at `:292`). Because of the 25k-gas floor, low-gas `Cacheable()` precompiles (`ECRECOVER` 3k, `BN254_ADD` 150, `BN254_MUL` 6k, `P256VERIFY` 6.9k, `BLS12_G1ADD`/`G2ADD`/`MAP_*`) never store entries.
  - `NormalizeInput` implementations are sound: `normalizeZeroPadded` (`precompile_cache.go:249-258`) for `ecrecover` (128 B, `contracts.go:349-351`), `bn256Add*` (128 B, `:790,814`), and `bn256ScalarMul*` (96 B, `:855,879`); `bigModExp.NormalizeInput` (`:700-728`) retains the 96 B header when `baseLen == 0 && modLen == 0` (preserving `expLen` for EIP-7823 validation), rejects non-`uint64` lengths from caching, and trims unread bytes past `96 + baseLen + expLen + modLen`. `EVM.SetPrecompiles` (`evm.go:213-217`) clears `evm.precompileCache = nil` so custom RPC overrides never serve stale hits.
- **`JUMPDEST` & EIP-8024 (`analysis_legacy.go`, `jumpdests.go`, `contract.go`)**:
  - Scalar `codeBitmapInternal` (`analysis_legacy.go:64-118`) skips immediate bytes only when `int8(op) < int8(PUSH1)` is false (`:79`), so `0x80..0xff` (including EIP-8024 `0xe6..0xe8`) are negative `int8` and treated as 1-byte opcodes. `layeredJumpDests` (`jumpdests.go:58-88`) isolates per-tx lookups over shared caches.
- **`EXP` & `DIV` (`instructions.go:47-75`)**:
  - Delegates `DIV`, `SDIV`, `MOD`, `SMOD`, and `EXP` directly to `holiman/uint256` without custom fast paths.

### besu

- **Precompile cache (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/`)**:
  - Default-off (`AbstractPrecompiledContract.java:62-71`, toggled via `--Xprecompile-result-caching-enabled` in `BesuCommand.java:1140-1146`), backed by 16 MB weight-bounded Caffeine caches (`CACHE_MAX_WEIGHT_BYTES = 16_000_000L`).
  - Hardened from a historical 32-bit `Arrays.hashCode` collision bug (guarded by `BLAKE2BFPrecompileContractCacheCollisionTest.java`) to full semantic-prefix `Bytes` keys plus explicit `res.cachedInput().equals(...)` on every hit:
    ```java
    // vendor/besu/.../precompile/AbstractPrecompiledContract.java:111-114
    public static Bytes getCacheKey(final Bytes input, final int prefixLen) {
      final int len = Math.min(prefixLen, input.size());
      return input.slice(0, len).copy();
    }
    ```
  - Per-class static caches cover `ECREC` (128 B, `ECRECPrecompiledContract.java:46-47,94-131`), `AltBN128Add` (128 B, `:42-43,67-105`), `AltBN128Mul` (96 B), `AltBN128Pairing` (`:49-52,107-140`), `BLAKE2BF` (213 B, `:41-42,87-118`), `KZGPointEval` (192 B, `:53-54,235-315`), `P256Verify` (160 B, `:93-94,135-168`), and `AbstractBLS12PrecompiledContract` (`:44,87-91,120-191`, passing `Integer.MAX_VALUE / PARAMETER_LENGTH * PARAMETER_LENGTH` for variable-length MSM/Pairing without overflow). `BigIntegerModularExponentiationPrecompiledContract` is **not cached**. Gas is priced outside `computePrecompile` in `gasRequirement`; cached precompiles have fork-invariant pure outputs. Caching invalid results in `AbstractBLS12` (`:178-190`) omits `messageFrame.setRevertReason` on cache hits, which only feeds trace output (`StreamingOperationTracer.java:221`, `TraceFrame.java:760`), not consensus state.
- **`JUMPDEST` & EIP-8024 (`Code.java`, `JumpDestOnlyCodeCache.java`, `Eip8024Decoder.java`)**:
  - `Code.calculateJumpDestBitMask` (`Code.java:274-372`) processes 64-byte chunks with hybrid SWAR (`walkPushes` when `bitCount(pushes) <= 12`, branchless `walkChunk` otherwise). `chunkPushes` identifies exact `0x60..0x7f` via `~bytes & (bytes << 1) & (bytes << 2) & 0x80..`, and the two-step shift `(((1L << dataLength) - 1) << position) << 1` (`:315`) avoids Java's mod-64 shift hazard at `position == 63`. `OPCODE_INFO` marks only `0x60..0x7f` (`PushOperation.java:26-29`), keeping EIP-8024 opcodes 1-byte (`Eip8024Decoder.java:18-23`). `JumpDestOnlyCodeCache.java:72-77` prevents empty-code cache poisoning under non-empty hashes.
- **`EXP` & `DIV` (`ExpOperation.java`, `ExpOperationV2.java`, `UInt256.java`)**:
  - `ExpOperation.java:52-79` uses `BigInteger.modPow(powBI, 2^256)`; `ExpOperationV2.java:54-108` uses MSB-first 4-limb `UInt256` square-and-multiply. `UInt256.div` (`UInt256.java:669-712`) applies an exact power-of-two right-shift fast path across all 4 limbs before limb-width `divReduce`; `signedDiv` computes `abs().div().neg()` with `-2^255 / -1 == -2^255` handled cleanly.

### erigon

- **Precompile cache — KEYLESS 128-BIT HASH SPLIT (`vendor/erigon/execution/vm/precompile_cache.go`, `contracts.go`)**:
  - **Divergence (`splits: [erigon]`, `impact: synthetic-state`)**: Enabled by default (`precompileCacheEnabled = dbg.EnvBool("PRECOMPILE_CACHE", true)`, `precompile_cache.go:42`), backed by a process-global 8 MiB `otter` `ByteLRU` (`:46-48`, `execution/cache/byte_lru.go:117-153`). Entries store only `precompileResult{domain [21]byte, check uint64, output []byte}` (`:53-57`) — **raw and normalized inputs are discarded**:
    ```go
    // vendor/erigon/execution/vm/precompile_cache.go:100-103
    key, check := maphash.Bytes(precompileSeed, in)^c.domainHash, maphash.Bytes(precompileCheckSeed, in)
    if r, ok := precompileResults.Get(key); ok && r.domain == c.domain && r.check == check {
        return bytes.Clone(r.output), nil
    }
    ```
    If two distinct normalized inputs `in1 != in2` for the same `(forkTier, address)` collide on both 64-bit `hash/maphash` digests (`key` and `check`), Erigon silently returns `bytes.Clone(r.output)` from `in1` instead of executing `in2`, with no upstream check to catch the state-root mismatch. Because `precompileSeed` and `precompileCheckSeed` are independent random per-process 64-bit seeds (`maphash.MakeSeed()`, `:44`), an unprivileged remote attacker without seed disclosure faces `~2^128` targeted work (`~2^-97` birthday bound at cache capacity), making this `synthetic-state` rather than mainnet-exploitable.
  - All other cache mechanics are sound: `init()` (`contracts.go:257-279`) wraps all 8 `forkTier` sets (`forkHomestead`..`forkBogota`) with distinct `domain[0] = byte(tier)`, isolating Byzantium/Istanbul/Berlin/Prague/Osaka/Bogota `ModExp` and `BN254`. Bogota's `ecrecoverAccountCode` uses `cachedStatefulPrecompile` (`precompile_cache.go:66-82`) so `RunPrecompiledContract` (`contracts.go:291-310`) charges gas before lookup and always runs `stateful.RunState` on hit and miss. Key normalizers (`zeroPaddedKey` `:173-185`, `bn254AddKey` `:189-192`, `modExpKey` `:197-215`) preserve exact output equivalence; errors (`err != nil`), outputs `> 1024 B`, inputs `> 64 KiB`, and calls with `gas < len(in)` are not cached; cheap calls (`gas < 1000`) require a second miss via `admit()` (`:111-121`); outputs are cloned with `bytes.Clone`.
- **`JUMPDEST`, `noPushBefore`, & EIP-8024 (`contract.go`, `analysis_amd64.{go,s}`, `analysis_arm64.{go,s}`)**:
  - `Contract.validJumpdest` (`contract.go:68-98`) skips full bitmap construction for up to `maxJumpsWithoutAnalysis = 8` jumps in hashless `CREATE` initcode (`c.CodeHash.IsZero()`) when `noPushBefore` confirms no preceding 32-byte window byte is `PUSH1..PUSH32` (`opcodes.go:32-34`):
    ```go
    // vendor/erigon/execution/vm/contract.go:91-98
    func noPushBefore(code []byte, pos uint64) bool {
        for _, b := range code[max(pos, 32)-32 : pos] {
            if OpCode(b).IsPushWithImmediateArgs() {
                return false
            }
        }
        return true
    }
    ```
    Because `PUSH32` masks at most 32 subsequent bytes and EIP-8024 opcodes do not mask immediates, `noPushBefore` is sound: `e6 5b` validates as `JUMPDEST`, while `e6 60 5b` sees `0x60` and falls back to full analysis (invalid).
  - `analysis_amd64.s` (SSSE3+SSE4.1, 32-byte chunks, 8-byte blocks, 3 `PSHUFB` rounds, `PCMPGTB` against `0x5f` matching only `0x60..0x7f`) handles the push-free chunk shortcut (`pushfree:` `:165-172`) with `SHLQ $32, $-1` when incoming carry `e = 32` (`PUSH32` at byte 31 of the prior chunk), clearing all 32 bits and resetting carry `R8 = 0x80`. `analysis_arm64.s` (NEON `VTBL`/`VTBX`) uses identical signed `> 0x5f` classification.
- **`EXP` & `DIV` (`instructions.go:78-102,142-237`)**:
  - `opDiv` (`:78-102`) accelerates exact powers of two via `log2Exact` (Go operator precedence binds `&` tighter than `|`; `y == 0` returns `ok = false` and falls through to `y.Div`).
  - `opExp` (`:142-237`) dispatches closed forms (`e=0`, `b=0`, `e=1`, `b=1`, `b=2`, `b=2^256-1`), a native `uint64` loop when `BitLen(b)*e <= 64`, `expEven` (`:192-211`), and **`expOdd`** (`:215-237`) for odd `b` with `e >= 2^64`. After 62 squarings, Euler/LTE guarantees `p = b^(2^62) = 1 + u` with `2^64 | u`, so `p^h mod 2^256 = 1 + h*u + C(h,2)*u^2 + C(h,3)*u^3` terminates exactly at degree 3 (`u^4 == 0 mod 2^256`). In `:228-231`, `c2 = (h*(h-1) mod 2^256) >> 1` is exact `mod 2^255` (exceeding the required `mod 2^128`), and `c3 = ((h*(h-1)*(h-2) mod 2^256) >> 1)[0] * 0xaaaaaaaaaaaaaaab` computes `C(h,3) mod 2^64` via `3^-1 mod 2^64`. Verified algebraically and differentially.

### evm2

- **Precompile cache (`vendor/reth/crates/evm/evm/src/precompile_cache.rs`, `vendor/reth/crates/ethereum/evm/src/factory.rs`, `vendor/evm2/crates/evm2/src/evm/mod.rs`)**:
  - `CachedPrecompileProvider` (`precompile_cache.rs:79-146,255-347`) wraps `evm2::Precompiles` with per-address `fixed_cache::Cache<Bytes, CacheEntry<S>>` (`small <= 128 B` at 32,768 slots; `large <= 2,048 B` at 1,024 slots; exact `Bytes` key equality), checking `entry.spec == spec` (`:124`) on every hit.
  - **OOG settlement on cache hit**: On hit (`:267-286`), `gas.spend(entry.regular_gas_used).map_err(PrecompileError::from)` calls `GasTracker::spend` (`vendor/evm2/crates/evm2/src/interpreter/gas.rs:323-332`):
    ```rust
    // vendor/reth/crates/evm/evm/src/precompile_cache.rs:267-271
    if cacheable_input &&
        let Some(entry) = cache.get(evm.message_input(message), self.spec_id.clone())
    {
        return Some(match gas.spend(entry.regular_gas_used).map_err(PrecompileError::from) {
    ```
    When `regular_gas_used > remaining`, `GasTracker::spend` returns `Err(InstrStop::OutOfGas)`; `execute_call_precompile` (`vendor/evm2/crates/evm2/src/evm/mod.rs:1879-1917`) maps this to `InstrStop::PrecompileOOG`, and `execute_message_impl` (`:1558`) invokes `result.gas.settle_gas(result.stop)` (`gas.rs:450-457`), burning all remaining frame gas identically to an uncached OOG precompile call.
  - Errors are never cached (`:336-342`); `GasSnapshot` (`:290-334`) rejects caching whenever `reservoir`, `state_gas_spent`, or `refunded` changed or `after.spent < before.spent`; inputs are copied before execution (`:289`); `move_precompiles` (`:211-243`) detaches into a fresh `PrecompileCacheMap`.
  - **Custom `GasParams` check**: All built-in `evm2 v1.0.0` precompiles (`vendor/evm2/crates/evm2/src/precompiles/*.rs`) compute gas strictly from `SpecId` (none read `evm.version().gas_params`). `RethEvmFactory` enables `PrecompileCachePolicy::All` (`factory.rs:419-421`), while custom factories default to `Disabled` (`precompile_cache.rs:90-91`), and `reconfigure_evm` (`:308-325`) swaps precompiles on spec changes. (Latent design invariant: if a future custom precompile read mutable `gas_params` under a reused `SpecId` with caching enabled, `CacheEntry` keyed only by `SpecId` would serve stale gas.)
- **`JUMPDEST` & EIP-8024 (`vendor/evm2/crates/evm2/src/bytecode/analysis.rs`, `analysis/x86.rs`, `analysis/aarch64.rs`)**:
  - Vectorized backends (`Sse41`, `Sse41x4`, `Avx2`, `Avx512Vbmi`, `Avx512Vbmix2`, `Neon`, `Neonx4`) and scalar `uncarried` classify pushes via signed `> 0x5f` (`0x80..0xff` are negative, so EIP-8024 opcodes are 1-byte; explicitly documented at `analysis.rs:15-17`). `pad_legacy` appends 33 zero bytes (tested for trailing `DUPN`/`SWAPN`/`EXCHANGE` at `analysis.rs:415-429`).
- **`EXP` & `DIV` (`vendor/evm2/crates/evm2/src/interpreter/instructions/arithmetic.rs:20-55`)**:
  - Delegates directly to `ruint::Uint<256, 4>` (`checked_div`, `checked_rem`, `add_mod`, `mul_mod`, `wrapping_pow`) and `i256_div`/`i256_mod`.

### ethrex

- **Precompile cache (`vendor/ethrex/crates/vm/levm/src/precompiles.rs:400-831`)**:
  - Per-block 16-shard `PrecompileCache` (`FxHashMap<(Address, Fork), SeededHashMap<Bytes, (Bytes, u64)>>`, 128 MiB cap, max input 4,096 B, no eviction, recycled per block via `clear_for_recycle`). Stores and compares full `Bytes` keys; copies input/output with `Bytes::copy_from_slice` (`:616-617`); caches only `Ok(output)`; skips `IDENTITY`, `< 512 B` `SHA256`/`RIPEMD160`, `EXECUTE` (`0x15`), and non-native `Crypto` providers (`:659-663,771-790`). Cache hits charge the cached `gas_cost` via `increase_precompile_consumed_gas` (`:792,823-831`), returning `ExceptionalHalt::OutOfGas` when insufficient.
- **`JUMPDEST` & EIP-8024 (`vendor/ethrex/crates/common/types/account.rs:40-715`, `tco_dispatch.rs:151-159`)**:
  - 64-byte branch-free `by_block::jumpdests` runs four 16-byte SSSE3 `PSHUFB` / NEON `vqtbl1q_u8` groups with 4 pointer-doubling rounds and `byte & 0xE0 == 0x60` (matching only `0x60..0x7f`; EIP-8024 opcodes `0xe6..0xe8` have `0xE6 & 0xE0 == 0xE0 != 0x60`). Bytecode is padded with `BYTECODE_PADDING = 33` `STOP` bytes. `zeroed_bitmap_in` (`account.rs:100-116`) zeroes the entire reused bitmap (`bits.fill(0)`), preventing stale high bits from a longer prior initcode from leaking into `is_valid_jumpdest` (`:278-282`) or TCO `is_valid_jumpdest_cached!`.
- **`EXP` & `u256_div` (`vendor/ethrex/crates/common/crypto/u256_div.rs:1-295`, `opcode_handlers/arithmetic.rs:69-173,300-364`)**:
  - `u256_div::udivrem<N>` (`N=4,5,8`) implements Knuth Algorithm D with x86-64 inline `div` (`div_2by1`), `div_3by2`, and a `u2 == d1 && u1 == d0` shortcut:
    ```rust
    // vendor/ethrex/crates/common/crypto/u256_div.rs:206-212
    if u2 == d1 && u1 == d0 {
        submul(&mut un[j..j + n], &dn[..n], u64::MAX);
        set_digit(&mut quotient, j, u64::MAX);
        continue;
    }
    ```
    Because the divisor is normalized (`d1 >= 2^63`) and `U >= (2^64-1)D` follows from `u2*B^2 + u1*B >= (B-1)(d1*B + d0 + 1)`, the exact quotient digit is always `2^64 - 1` and `submul` clears the top word without underflow. Wired into `DIV`/`SDIV`/`MOD`/`SMOD`/`ADDMOD`/`MULMOD` (`arithmetic.rs`, `tco_dispatch.rs:993-1042,1236`, `basic_block.rs:942-948`).
  - `arithmetic.rs:300-364` provides a 10-product `wrapping_mul` and closed-form `wrapping_pow` (`e=0`, `b<=1||e=1`, `b=MAX`, even `b` with `tz*e >= 256` -> 0, power-of-2 shift `1 << (tz*e)`), falling back to MSB-first square-and-multiply.

### nethermind

- **Precompile cache (`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/PrecompileCaches.cs`, `PrecompileCachedCodeInfoRepository.cs:116-149`, `VirtualMachine.cs:1540-1541,1882-1907`)**:
  - Two-tier cache: per-block address-partitioned `ConcurrentDictionary<Key, Result<byte[]>>` backed by a shared cross-block `ClockCache` for `<= 2,048 B` entries. `PrecompileCaches.Key` persists owned copies via `WithCopiedData()` (`:298`) and compares fork spec, address, and exact input bytes:
    ```csharp
    // vendor/nethermind/src/Nethermind/Nethermind.Evm/State/PrecompileCaches.cs:300-301
    public bool Equals(Key other) =>
        Hash == other.Hash && ReferenceEquals(Spec, other.Spec) && Address == other.Address && Data.Span.SequenceEqual(other.Data.Span);
    ```
  - `NormalizeInput` overrides (`ModExpPrecompile.cs:78-90`, `ModExpPrecompilePreEip2565.cs:30-45`, `Blake2FPrecompile.cs:28-33`, `ECRecover`, `BN254Add`, `BN254Mul`, `SecP256r1`, `Kzg`, `Bls12381*`) preserve distinct error and output classes; `CachedPrecompile.Run` (`PrecompileCaches.cs:143-144`) skips caching `Errors.InvalidInputLength` while caching other deterministic spec-scoped errors; `IdentityPrecompile` disables caching (`SupportsCaching => false`). `ECRecoverPrecompile.cs:24-57` adds a `[ThreadStatic]` 1-entry cache with `SequenceEqual`. For stateful EIP-8151, `VirtualMachine.cs:1540-1541,1882-1907` detects `IsEip8151EcRecover` via `precompile.Name` (forwarded by `CachedPrecompile`) and applies `TryRestrictEcRecoverOutput` strictly after `precompile.Run`.
- **`JUMPDEST` & EIP-8024 (`JumpDestinationAnalyzer.cs`, `.std.cs`, `.zkevm.cs`)**:
  - Dispatches AVX-512 VBMI (`Vector512` with `MarkPush1Run`/`Push1DataLanes`/`Push1CarryOut`, `:178-188,340-384`), AVX2 (`Vector256`, `:404-497`), SSSE3 (`:505-600`), NEON (`AdvSimd`, `:606-718`), 64-bit SWAR (`.std.cs`), and zkEVM lazy 32-byte backward reaching-PUSH look-back (`.zkevm.cs`). All `JumpDestinationBitmap` builders mask strictly `0x60..0x7f`; EIP-7979's separate `JumpAndCallDestinationBitmap` (`:53-111`) skips valid EIP-8024 immediates only for `CALLDEST` while preserving every `JUMPDEST` bit.
- **`EXP` & `DIV` (`EvmInstructions.Math2Param.cs:250-338,397-450`, `WordPower.zkevm.cs`, `WordDivision.zkevm.cs`)**:
  - Host execution (`EvmInstructions.Arith256.std.cs`) delegates to `Nethermind.Int256.UInt256`/`Int256`. The zkEVM guest (`WordPower.zkevm.cs:44-245`) squares odd bases until `(uint)sq[0] == 1` (`sq = 1 + x*2^32`, `<= 30` squarings by LTE), then evaluates `1 + sum_{k=0}^{terms-1} falling(count, k+1) * x^{k+1} * SeriesFactors[k]` where `SeriesFactors[k] = 2^(32(k+1)) / (k+1)! mod 2^256` (`k = 0..6`, all 7 constants verified exact mod `2^256`, and `terms = 255 / low` handles `sq == 1` -> `low = 256` -> `terms = 0`). `WordDivision.zkevm.cs:22-314` implements 32-bit Knuth Algorithm D alongside verified division hints (`TryHinted`).

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` (`reth`) | `ethrex` | `nethermind` | Consensus risk |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| Precompile cache key equality | Exact `string` | Exact `Bytes` | **Keyless 128b `maphash` (`key, check`)** | Exact `Bytes` (`fixed_cache`) | Exact `Bytes` (`SeededHashMap`) | Exact `SequenceEqual` | **`synthetic-state` (`erigon` split)** |
| Precompile cache default & scope | Opt-in; `(*Precompiles, addr)`; `>= 25k` gas | Default-off; per-class; no ModExp | Default-on (`8 MiB`); `(forkTier, addr)` | Default-on in `RethEvmFactory`; `(addr, spec_id)` | Per-block (`128 MiB`); `(addr, fork)` | 2-tier (block + `ClockCache`); `(Spec, addr)` | Sound (fork-isolated) |
| Warm-hit OOG & error caching | Gas before lookup; no error cache | Gas before compute; deterministic err cache | Gas before lookup; no error cache | `gas.spend` -> `PrecompileOOG` -> burn all; no err cache | `checked_sub` -> OOG; no err cache | Gas before lookup; skips `InvalidInputLength` | Convergent |
| SIMD `JUMPDEST` / `noPushBefore` | Scalar `int8 < PUSH1` | 64B hybrid SWAR | `noPushBefore` (<=8 initcode jumps) + SSE4.1/NEON | SSE4.1/AVX2/AVX-512/NEON + 33B pad | 64B SSSE3/NEON + 33B pad + full zeroed bitmap | AVX-512/AVX2/SSSE3/NEON/SWAR/zkEVM | Convergent |
| EIP-8024 `0xe6..0xe8` + `0x5b` / `0x60 0x5b` | Unchanged (spec) | Unchanged (spec) | Unchanged (spec) | Unchanged (spec) | Unchanged (spec) | Unchanged (`JUMPDEST`); separate `CALLDEST` | Convergent |
| Custom `EXP` / `DIV` fast paths | `holiman/uint256` | `UInt256` pow2 `div`, `ExpOperationV2` | `log2Exact`, `expEven`, `expOdd` (deg-3 binomial) | `ruint` `Word` | Knuth Alg D `u256_div`, closed-form `EXP` | Host `Int256`; zkEVM `WordPower` (deg-7) & `WordDivision` | Convergent |

## Empirical tests

### F-vectors

#### F1: Erigon keyless 128-bit `maphash` precompile cache collision (`splits: [erigon]`)

- **Pre-state**: Standard Prague/Osaka genesis with funded EOA `S` (`balance = 10 ETH`, `nonce = 0`) and contract `C` deployed with code invoking `STATICCALL(gas, 0x05, ...)` (or `0x01`/`0x08`) twice on calldata payloads `A` and `B`, storing `keccak256(outA || outB)` into slot `0`. Under a synthetic test harness exposing or controlling Erigon's process seeds `(precompileSeed, precompileCheckSeed)`, select two distinct normalized inputs `inA != inB` (`len <= 64 KiB`, `gas >= 1000`, `len(outA) <= 1024`) for the same `(forkTier, address)` such that `maphash.Bytes(precompileSeed, inA) == maphash.Bytes(precompileSeed, inB)` and `maphash.Bytes(precompileCheckSeed, inA) == maphash.Bytes(precompileCheckSeed, inB)`, while `precompile.Run(inA) != precompile.Run(inB)`.
- **Trigger**: Single tx from `S` to `C` passing `(inA, inB)` with `gasLimit = 5_000_000`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `reth` (`evm2`), `ethrex`, `nethermind`: Call 1 executes `inA` (`outA`); Call 2 misses cache because `inB != inA`, executes `inB` (`outB != outA`), and writes `keccak256(outA || outB)` to slot `0`.
  - `erigon` (`PRECOMPILE_CACHE=true`, default): Call 1 caches `precompileResult{domain, check, outA}` under `key`; Call 2 computes the identical `(key, domain, check)`, hits cache without comparing `inB` to `inA`, returns `outA`, and writes `keccak256(outA || outA)` to slot `0`.
- **Divergence claim**: `stateRoot` (storage slot `0` of `C`) diverges between `erigon` and the other five clients; if `C` logs or branches on `outB`, `receiptsRoot` and `gasUsed` also diverge.

#### F2: Cross-fork `MODEXP` (`baseLen = 1025`), warm-cache OOG gas burn, and `NormalizeInput` immutability

- **Pre-state**: Chain spanning Prague -> Osaka fork boundary (block `N` Prague, block `N+1` Osaka) with shared precompile cache instance across blocks; funded EOA `S`; contract `C` calling `MODEXP(0x05)` with `inOver1024` (`baseLen = 1025, expLen = 32, modLen = 1, base = 1, exp = 2^255 + 2, mod = 7`, Prague gas `1,414,485 >= 25,000`), `MODEXP(0x05)` with 480 B input plus 128 B `0xff` suffix, and `BN254_PAIRING(0x08)` with 192 zero bytes (gas `79,000`) at `gas = 100,000` followed by `gas = 78,999`.
- **Trigger**: Block `N` tx executes `inOver1024` (warming cache); Block `N+1` tx executes `inOver1024`, suffixed `MODEXP`, and the two `BN254_PAIRING` subcalls.
- **Per-client expected outcome**: All six clients return `0x01` in Block `N`, fail EIP-7823 (`success = 0`, burning subcall gas) in Block `N+1`, return identical 128 B output for canonical and suffixed `MODEXP`, and burn all `78,999` gas on the second `BN254_PAIRING` call (`success = 0`).
- **Divergence claim**: None expected (6-of-6 convergence check for H2).

#### F3: `PUSH32` straddling a 32-byte push-free chunk of `0x5b` in deployed code and `CREATE` initcode

- **Pre-state**: Funded EOA `S`; contract `C(target)` with 71-byte code: `60 <target> 56` (`PUSH1 target, JUMP`), `28 x 0x00`, `7f` (`PUSH32` at offset 31), `32 x 0x5b` (offsets 32..63 — an entirely push-free 32-byte SIMD chunk), `5b` (`JUMPDEST` at offset 64), `60 11 60 00 55 00`. Same bytecode also sent as hashless `CREATE` initcode to exercise Erigon's `noPushBefore`.
- **Trigger**: Execute `C(32)`, `C(47)`, `C(63)`, and `C(64)` as both deployed calls and `CREATE` transactions.
- **Per-client expected outcome**: All six clients halt with `InvalidJump` for `target in {32, 47, 63}` and succeed (storing `0x11` in slot `0`) for `target = 64`, in both deployed and initcode execution.
- **Divergence claim**: None expected (6-of-6 convergence check for H3 SIMD carry and `noPushBefore`).

#### F4: EIP-8024 `DUPN`/`SWAPN`/`EXCHANGE` followed by `0x5b` and `0x60 0x5b` (Amsterdam)

- **Pre-state**: Amsterdam-enabled genesis with funded EOA `S` and contracts for each `op in {0xe6, 0xe7, 0xe8}`:
  - `C_jump`: `60 04 56 <op> 5b 60 aa 60 00 55 00` (plus a 32-`STOP`-padded variant targeting offset 36 to trigger Erigon's `noPushBefore` fast path).
  - `C_fall`: `60 01 <op> 5b 60 01 60 00 55 00` (fallthrough into disallowed immediate `0x5b = 91`).
  - `C_mask`: `60 05 56 e6 60 5b 60 bb 60 00 55 00` (`0x60` must still act as `PUSH1` masking `0x5b`).
- **Trigger**: Call `C_jump`, `C_fall`, and `C_mask` with `gasLimit = 200_000`.
- **Per-client expected outcome**: All six clients succeed on `C_jump` (slot `0 = 0xaa` / `0xab`), halt with `InvalidOpcode` on `C_fall` (slot `0 = 0`), and halt with `InvalidJump` on `C_mask` (slot `0 = 0`).
- **Divergence claim**: None expected (6-of-6 convergence check for H3 / EIP-8024).

#### F5: Custom `EXP` (`expOdd` / `WordPower` / `expEven`) and Knuth `u256_div` boundary suite

- **Pre-state**: Funded EOA `S`; contract executing `EXP`, `DIV`, `SDIV`, `MOD`, `SMOD`, `ADDMOD`, and `MULMOD` on: `EXP(3, 2^64)` (`erigon` `expOdd` `h = 4`), `EXP(3, 2^256-1)`, `EXP(2^32+1, 2^256-1)` (`nethermind` `squares = 0`), `EXP(2^255-1, 2^255+3)` (`nethermind` `terms = 0`), `EXP(6, 255)` / `EXP(6, 256)` (`expEven`), `DIV(2^256-1, 2^k)` for `k in {0, 1, 63, 64, 127, 128, 191, 192, 255}`, `SDIV(-2^255, -1)`, and `DIV`/`MOD` on Knuth `u2 == d1 && u1 == d0` pairs (`0x8000000000001234ffffffffffffffff00..00 / 0x00..008000000000001234ffffffffffffffffffffffffffffffff`).
- **Trigger**: Single tx hashing all results into slot `0`.
- **Per-client expected outcome**: All six clients produce identical 256-bit outputs matching arbitrary-precision `mod 2^256` / truncating division, storing the same digest in slot `0`.
- **Divergence claim**: None expected (6-of-6 convergence check for H4).

### Verification probe output

Executed `items/204/probe/check_caches_jumpdest_arith.go` against `vendor/go-ethereum` (`cd vendor/go-ethereum && go run ../../items/204/probe/check_caches_jumpdest_arith.go`), exiting `0`:

```text
=== Section 1: Precompile result cache checks (geth vm.PrecompileCache) ===
  [PASS] P1: MODEXP cross-fork isolation: Prague(baseLen=1025,gas=1414485)->0x01, Osaka->err(one or more of base/exponent/modulus length exceeded 1024 bytes); Prague(0,1025,0)->empty, Osaka->err(one or more of base/exponent/modulus length exceeded 1024 bytes)
  [PASS] P2: MODEXP NormalizeInput suffix collapse & CopyBytes isolation (gas=916992, len=480->608, out[124:128]=f87a06c0)
  [PASS] P3: BN254_PAIRING warm OOG (gas=78999<79000)->ErrOutOfGas; invalid point->err(point is not on curve); BN254_ADD(150g<25k floor)->(1,2)
  [PASS] P4: EVM.SetPrecompiles detaches warm cache cleanly; StaticCall(0x08)->0x42 (not stale 0x01)
=== Section 2: PUSH32-straddling JUMPDEST & EIP-8024 DUPN/SWAPN/EXCHANGE checks ===
  [PASS] J1: PUSH32@31 straddling push-free chunk [32..63]: targets {32,47,63}->ErrInvalidJump, target 64->slot0=0x11 (deployed & CREATE initcode; noPushBefore matches)
  [PASS] J2: EIP-8024 {DUPN,SWAPN,EXCHANGE}+0x5b: JUMP to 0x5b succeeds (Amsterdam & Osaka & noPushBefore fast path); fallthrough halts InvalidOpCode
  [PASS] J3: EIP-8024 DUPN+PUSH1+0x5b -> ErrInvalidJump (0x60 masks 0x5b; noPushBefore=false)
=== Section 3: EXP / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD boundary checks ===
  [PASS] A1: 17 EXP boundary vectors verified across live geth EVM, math/big, erigon expOdd, and nethermind WordPower.Exp
  [PASS] A2: pow2 DIV limbs (9 shifts), SDIV(-2^255,-1)=-2^255, SMOD, Knuth u2==d1&&u1==d0 pairs (3), and 257b/512b ADDMOD/MULMOD all match math/big
ALL CHECKS PASSED
```

## Conclusion

Source-code review across all six execution clients confirms one **`synthetic-state`** consensus soundness split (**`splits: [erigon]`**): Erigon's default-on `precompile_cache.go` accepts cache hits from a keyless 128-bit `hash/maphash` tag `(key, check)` without retaining or comparing the normalized input bytes, whereas `geth`, `besu`, `reth` (`evm2`), `ethrex`, and `nethermind` all verify exact byte equality on every hit. Although random per-process seeds prevent practical remote collision attacks (`~2^128` targeted work), storing and comparing the normalized key (or gating entries to a collision-verified key) would eliminate the theoretical consensus hazard and match the other five clients. All SIMD `JUMPDEST` / `noPushBefore` analyzers (including EIP-8024 `DUPN`/`SWAPN`/`EXCHANGE` rules) and all custom `EXP` / `u256_div` arithmetic fast paths are source-text equivalent and verified against canonical references; full 6-client differential fuzzing of `F1`–`F5` remains to advance this item from `source-code-reviewed` to `fuzzed`.
