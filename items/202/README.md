---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [21, 104]
eips: [EIP-4844]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 202: KZG point evaluation precompile (0x0a) — custom blst/fixed-G2 rewrites replacing c-kzg

## Summary

Cross-client source audit of the EIP-4844 KZG point evaluation precompile (`0x0a`) at the 2026-12-13 pins, focusing on three brand-new H2-2026 custom `blst` / fixed-G2 pairing rewrites replacing `c-kzg` in **Nethermind**, **`evm2`**, and **ethrex**, verified against **geth**, **besu**, and **erigon**:

- **No divergence found (`impact: none`) across all 10 audited surfaces.** Every client and every custom backend enforces identical EIP-4844 rules: 192-byte exact length, `50,000` fixed gas, `versioned_hash == 0x01 || sha256(commitment)[1..32]` checked prior to KZG verification, canonical big-endian scalars (`z < r`, `y < r`), Zcash/IETF 48-byte compressed G1 point decoding with strict infinity (`0xc0 || 0^47` only) and prime-order subgroup checks on both `commitment` and `proof`, mathematically equivalent pairing equations, and the constant 64-byte output `U256(4096) || U256(BLS_MODULUS)`.
- **Backend activation map:**
  - **Nethermind** activates its custom fixed-G2 `blst` rewrite (`KzgPolynomialCommitments.std.cs`) **by default on mainnet** after verifying `[τ]G1` against the loaded ceremony (falling back to `c-kzg` only for custom ceremonies).
  - **`evm2`** activates its custom fixed-G2 `blst` rewrite (24 KB `blst_p1s_mult_wbits` `[y]G1` table + 68-step shared Miller loop) in standalone `evm2` default builds, whereas shipping **`reth`** enables both `blst` and `c-kzg` (`crates/ethereum/node/Cargo.toml:27-28`), so `cfg_select!` still routes `reth` to `c-kzg` v2.1.8 (`arkworks.rs` is the no-`blst`/no-`c-kzg` fallback).
  - **ethrex** activates its custom direct-`blst` verifier (`bls_blst.rs:663-829`) in `ethrex-crypto` default builds, `levm-runner`, and `stateless-validator` (`not(feature = "c-kzg"), feature = "blst"`), while the shipping `cmd/ethrex` binary still enables `c-kzg` v2.1.8 by default (`cmd/ethrex/Cargo.toml:84`).
  - **geth** defaults to `go-eth-kzg` v1.5.0 (`--crypto.kzg=gokzg`, opt-in `ckzg`), **erigon** uses `go-eth-kzg` v1.5.0, and **besu** uses `jc-kzg-4844` (`c-kzg` v2.1.8 JNI) with background trusted-setup loading.
- A Go verification probe (`items/202/probe/check_kzg_rewrites.go`) cross-checked all hardcoded ceremony constants, `evm2`'s 68-step Miller-loop squaring mask and 8×32-bit chunking, and 41 edge-case vectors against `geth`'s `0x0a` precompile, `go-eth-kzg`, and both algebraic models (`41/41 PASS`, `0` mismatches). Cross-client differential fuzzing against compiled binaries remains queued (`status: source-code-reviewed`).

## Question

At the 2026-12-13 pins, do the three H2-2026 custom KZG point evaluation implementations replacing `c-kzg` — Nethermind's fixed-G2 `blst` pairing (`KzgPolynomialCommitments.std.cs`), `evm2`'s shared-Miller-loop + 24 KB fixed-base `blst` / `arkworks` backends (`kzg_point_evaluation/{blst.rs,arkworks.rs}`), and ethrex's direct `blst` verifier (`bls_blst.rs:663-829`) — diverge from `c-kzg`, `go-eth-kzg`, or each other on compressed point-at-infinity encodings, `C == [y]G1` degeneracies, intermediate `C - [y]G1 + [z]proof == O` cancellations, scalar modulus boundaries, off-subgroup points, or precompile framing/versioned-hash validation?

## Hypotheses

- **H1 (Compressed point-at-infinity & flag encodings):** One custom decoder (`blst_p1_uncompress`, Nethermind `P1Affine.TryDecode`, `evm2` `arkworks::deserialize_compressed`, or `gnark-crypto` `G1Affine.SetBytes`) accepts a malformed infinity encoding (`0xe0 0^47` with sort flag, `0xc0 0^46 01` or `0xd0 0^47` with non-zero payload), an uncompressed prefix (`0x00`, `0x40`), an invalid mask (`0x20`, `0x60`), `x >= p`, or the order-3 torsion point `0x80 0^47` (`(0, 2)`). *(Refuted by source audit.)*
- **H2 (`C == [y]G1` degeneracy & subgroup ordering):** When `P = C - [y]G1 == O`, an explicit infinity short-circuit (ethrex `p_inf`/`pi_inf`/`q_inf`, Nethermind `zkevm`, or fixed-G2 skip logic) skips the subgroup check on `proof`, mishandles valid constant polynomials (`proof == O`), or mishandles non-infinity `proof` (valid or off-subgroup). *(Refuted by source audit.)*
- **H3 (Intermediate `C - [y]G1 + [z]proof == O` in fixed-G2 equation):** When `C = [y]G1 - [z]proof` with `proof != O`, Nethermind or `evm2` feeds affine `(0, 0)` into `blst_miller_loop_lines` / line evaluation without skipping infinity, corrupting the pairing verdict. *(Refuted by source audit.)*
- **H4 (Scalar boundaries, fixed-base chunking, & shared Miller loop):** `z, y ∈ {0, r - 1, r, r + 1, 2^256 - 1}` or maximal 32-bit chunks break ethrex's `SCALAR_BITS = 255` / `is_zero` branches, `evm2`'s 8×32-bit `blst_p1s_mult_wbits` table or 68-step squaring schedule `{0, 1, 4, 8, 18, 51}`, or Nethermind's `IsCanonicalFieldElement` / `ToLittleEndian` stackalloc reuse. *(Refuted by source audit.)*
- **H5 (Precompile framing, versioned-hash ordering, gas, & backend feature gating):** Clients differ on 192-byte length check, `0x01 || sha256(commitment)[1..32]` ordering, gas burn on failure (`50,000` gas, full frame burn on halt), hardcoded `[τ]G2` ceremony constants, or fork activation (`>= Cancun`). *(Refuted by source audit.)*

## Findings

### geth

- **Precompile framing & fork activation:** Registered at `0x0a` for Cancun, Prague, and Osaka (`vendor/go-ethereum/core/vm/contracts.go:121,136,160`). Fixed gas `params.BlobTxPointEvaluationPrecompileGas = 50_000` (`contracts.go:1550-1552`); `Cacheable() == true` with `NormalizeInput` passing through only 192-byte inputs (`contracts.go:1606-1611`).
- **Input & versioned-hash validation (`contracts.go:1567-1600`):** Rejects `len(input) != 192`, slices `versionedHash[0:32]`, `point[32:64]`, `claim[64:96]`, `commitment[96:144]`, `proof[144:192]`, verifies `kZGToVersionedHash(commitment) == versionedHash` (`sha256` with `h[0] = 0x01`, `contracts.go:1614-1619`) BEFORE calling `kzg4844.VerifyProof`, and returns the 64-byte constant `0x00..1000 || BLS_MODULUS`.
- **Backend selection:** Defaults to pure-Go **`go-eth-kzg` v1.5.0** over `gnark-crypto` v0.18.1 (`vendor/go-ethereum/cmd/utils/flags.go:563-568,2137-2142`: `--crypto.kzg` defaults to `"gokzg"`), with opt-in `--crypto.kzg=ckzg` (`vendor/go-ethereum/crypto/kzg4844/kzg4844_ckzg_cgo.go:94-105`, `c-kzg-4844` v2.1.8).
- **Cryptographic checks (`go-eth-kzg@v1.5.0/verify.go:12-43`, `serialization.go:108-159`, `gnark-crypto@v0.18.1/ecc/bls12-381/marshal.go:895-993`):**
  - `DeserializeScalar` calls `fr.Element.SetBytesCanonical`, rejecting `y >= r` and `z >= r`.
  - `DeserializeKZGCommitment` / `DeserializeKZGProof` call `G1Affine.SetBytes(48B)`: `isMaskInvalid` rejects `0x20`/`0x60`/`0xe0`; uncompressed flags (`0x00`/`0x40`) fail `len < 96` (`io.ErrShortBuffer`); `mCompressedInfinity` (`0xc0`) checks `isZeroed(buf[0]&0x1f, buf[1:48])`; finite compressed points enforce `x < p`, curve square root, and `p.IsInSubGroup()`.
  - `kzg.Verify` (`internal/kzg/kzg_verify.go:35-100`) evaluates `e(C - [y]G1, -G2) * e(proof, [τ]G2 - [z]G2) == 1`; `gnark-crypto`'s `MillerLoop` (`pairing.go:114-120`) filters pairs with either point at infinity, returning `1` when both pairs are filtered.

### besu

- **Precompile framing & fork activation:** Registered at `Address.KZG_POINT_EVAL` (`0x0a`) from Cancun onward (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/MainnetPrecompiledContracts.java:139-168`). Fixed gas `50_000` (`KZGPointEvalPrecompiledContract.java:217-220`).
- **Input, versioned-hash, & caching (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/KZGPointEvalPrecompiledContract.java:224-316`):**
  - Rejects `input.size() != 192` with `PRECOMPILE_ERROR` halt.
  - Optional `kzgCache` (`enableResultCaching`, default `false`, line 58) verifies full `res.cachedInput().equals(input)` before returning cached hits.
  - Explicitly checks `versionedHash.get(0) != 0x01`, then `sha256(commitment)` with `hash[0] = 0x01` against `versionedHash` (`lines 270-280`) before invoking native KZG.
  - Background trusted-setup loading (`awaitTrustedSetup()`, line 282) runs *outside* the `try/catch (RuntimeException)` block so setup load failure is never silently conflated with an invalid proof.
- **Backend (`jc-kzg-4844` v2.1.8 -> `c-kzg-4844` / `blst`):** Calls `CKZG4844JNI.verifyKzgProof(commitment, z, y, proof)` (`lines 284-286`). Any `C_KZG_BADARGS` (non-canonical scalar `>= r`, malformed/uncompressed/non-zero-infinity G1 bytes, off-curve, off-subgroup) throws `RuntimeException`, caught at lines 304-315 and mapped to `PRECOMPILE_ERROR` halt. Return bytes constructed from `CKZG4844JNI.FIELD_ELEMENTS_PER_BLOB` (`4096`) and `CKZG4844JNI.BLS_MODULUS` (`lines 67-72`).

### erigon

- **Precompile framing & fork activation:** Registered at `0x0a` for Cancun, Prague, Osaka, and Bogota (`vendor/erigon/execution/vm/contracts.go:197,210,230,241`). Fixed gas `params.PointEvaluationGas = 50_000` (`contracts.go:1472-1474`); delegates directly to `libkzg.PointEvaluationPrecompile(input)` (`contracts.go:1476-1478`).
- **Implementation (`vendor/erigon/common/crypto/kzg/kzg.go:60-149`):**
  - Enforces `len(input) == 192` (`lines 116-118`), checks `KZGToVersionedHash(dataKZG) == versionedHash` (`lines 130-134`, `BlobCommitmentVersionKZG = 0x01`), then calls `cryptoCtx.VerifyKZGProof(dataKZG, x, y, quotientKZG)` (`line 141`), returning `precompileReturnValue` initialized from `goethkzg.ScalarsPerBlob` and `goethkzg.BlsModulus` (`lines 60-63`).
- **Backend:** Pure-Go **`go-eth-kzg` v1.5.0** over `gnark-crypto` v0.22.0 (`vendor/erigon/go.mod`). Shares the exact `VerifyKZGProof`, `DeserializeScalar`, `G1Affine.SetBytes`, and `PairingCheck` logic audited under `geth`.

### evm2

*(Covers both `vendor/evm2` and `vendor/reth`.)*

- **Precompile framing & dispatch (`vendor/evm2/crates/evm2/src/precompiles/kzg_point_evaluation/mod.rs:16-108`):** Registered at `0x0a` (`table.rs:504`). Spends `GAS_COST = 50_000` (`line 36`), rejects `input.len() != 192` (`lines 39-41`), checks `kzg_to_versioned_hash_with_crypto(..., commitment) == versioned_hash` (`lines 44-49`), calls `crypto().verify_kzg_proof(z, y, commitment, proof)?` (`line 56`), and returns `RETURN_VALUE` (`lines 22-25`).
- **Feature-flag dispatch in `reth` vs standalone `evm2`:**
  ```rust
  // vendor/evm2/crates/evm2/src/precompiles/kzg_point_evaluation/mod.rs:88-107
  core::cfg_select! {
      feature = "c-kzg" => { /* c-kzg v2.1.8 ethereum_kzg_settings(8) */ }
      feature = "blst" => blst::verify_kzg_proof(commitment, z, y, proof),
      _ => arkworks::verify_kzg_proof(commitment, z, y, proof),
  }
  ```
  - Standalone `evm2` (`vendor/evm2/crates/evm2/Cargo.toml:113-125`) enables `"blst"` by default *without* `"c-kzg"`, activating `blst::verify_kzg_proof`.
  - Shipping **`reth`** (`vendor/reth/crates/ethereum/node/Cargo.toml:27-28`) enables `features = ["std", "blst", "c-kzg", "p256-aws-lc-rs"]` on `reth-evm` / `reth-evm-ethereum`, so `cfg_select!` picks the first matching branch (`c-kzg` v2.1.8), while `blst` serves EIP-2537 and custom `reth-evm` builds without `c-kzg`.
- **Custom `blst` fixed-G2 backend (`vendor/evm2/crates/evm2/src/precompiles/kzg_point_evaluation/blst.rs:17-253`):**
  - **Input validation (`lines 43-59, 218-253`):** `parse_g1_compressed` runs `blst_p1_uncompress` (rejecting uncompressed/invalid masks, `0xe0 0^47`, `0xc0..01`, `x >= p`, off-curve, and `(0, ±2)`), `blst_p1_affine_on_curve`, and `blst_p1_affine_in_g1` (accepts `(0, 0)` infinity, rejects all off-subgroup points) on both `commitment` and `proof`. `read_scalar_canonical` runs `blst_scalar_from_bendian` + `blst_scalar_fr_check` (`< r`) on `z` and `y`.
  - **Fixed-base 24 KB `[y]G1` table & `lhs` (`lines 21-30, 70-135`):** Splits 256-bit little-endian `y` into `G1_CHUNKS = 8` chunks of `G1_CHUNK_BITS = 32` bits with `G1_WBITS = 6` (`G1_TABLE_LEN = 256` affine points = 24 KB of `[2^(32i)]G1`). Computes `lhs = C - [y]G1 + [z]proof` via `blst_p1s_mult_wbits`, `blst_p1_cneg`, `blst_p1_add_or_double_affine`, `blst_p1_mult(..., 256)`, `blst_p1_add_or_double`, and `blst_p1_to_affine`. Handles `y = 0`, `z = 0`, `proof = O`, maximal `0xffffffff` chunks, and `lhs == O` cancellation without error.
  - **Shared 68-step Miller loop (`lines 144-215`):** Precomputes 68 `blst_fp6` lines for `-G2` and canonical `[τ]G2` (`bls12_381_const.rs:190-192`). Explicitly skips infinity G1 points (`if blst_p1_affine_is_inf(p) { return None; }`, lines 149-151) so `(0, 0)` never enters line evaluation; shares `blst_fp12_sqr` across non-skipped pairs on every step except `!matches!(i, 0 | 1 | 4 | 8 | 18 | 51)` (verified exact for BLS12-381 `|x| = 0xd201000000010000`), then runs `blst_fp12_conjugate`, `blst_final_exp`, and `blst_fp12_is_one`.
    ```rust
    // vendor/evm2/crates/evm2/src/precompiles/kzg_point_evaluation/blst.rs:146-171
    let terms = pairs.map(|(p, lines)| unsafe {
        if blst_p1_affine_is_inf(p) { return None; }
        ...
    });
    let mut f = unsafe { *blst_fp12_one() };
    for i in 0..68 {
        if !matches!(i, 0 | 1 | 4 | 8 | 18 | 51) {
            unsafe { blst_fp12_sqr(f_ptr, f_ptr) };
        }
        for (x, y, lines) in terms.iter().flatten() { ... }
    }
    ```
- **Custom `arkworks` fallback (`arkworks.rs:16-80`):** Uses `ark-bls12-381` v0.6.0 `G1Affine::deserialize_compressed` (Zcash flags + `Validate::Yes` on-curve & subgroup check), `Fr::from_be_bytes_mod_order` with 32-byte big-endian round-trip check (`lines 69-80`), and `Bls12_381::multi_pairing([lhs, proof_point], [-G2, [τ]G2]).0.is_one()`.

### ethrex

- **Precompile framing & gas (`vendor/ethrex/crates/vm/levm/src/precompiles.rs:1499-1575`):** Registered at `0x0a` for `fork >= Fork::Cancun` (`precompiles.rs:260,287-290`). Checks `calldata.len() != 192` (`line 1521`) before `increase_precompile_consumed_gas(50_000, gas_remaining)?` (`line 1527`), but any `Err(PrecompileError::...)` sets `gas_used: gas_limit` in `handle_precompile_result` (`execution_handlers.rs:35-38`), burning full frame gas identically to the other five clients. Verifies `kzg_commitment_to_versioned_hash(&commitment, crypto) == H256::from(versioned_hash)` (`line 1563`) before `crypto.verify_kzg_proof`, returning `POINT_EVALUATION_OUTPUT_BYTES` (`lines 1505-1512`).
- **Feature-flag dispatch (`vendor/ethrex/crates/common/crypto/provider.rs:482-536`):**
  - `cmd/ethrex/Cargo.toml:84` enables `c-kzg` by default (v2.1.8), taking the `#[cfg(feature = "c-kzg")]` arm (`provider.rs:482-506`).
  - `ethrex-crypto` default features (`crates/common/crypto/Cargo.toml:44`), `levm-runner` (`crates/vm/levm/runner/Cargo.toml:13`), and `stateless-validator` (`crates/guest-program/stateless-validator/Cargo.toml:59`) enable `blst` without `c-kzg`, taking `crate::bls_blst::verify_kzg_proof` (`provider.rs:508-517`).
- **Custom direct-`blst` backend (`vendor/ethrex/crates/common/crypto/bls_blst.rs:665-829`):**
  - **Scalars & G1 validation (`lines 720-753`):** Checks `*z >= BLS_SCALAR_MODULUS_BE || *y >= BLS_SCALAR_MODULUS_BE` AND `blst_scalar_fr_check` on both scalars, then calls `blst_p1_uncompress` and `blst_p1_affine_in_g1` on both `commitment` and `proof` unconditionally before any pairing or infinity shortcut.
  - **Point arithmetic & explicit infinity short-circuit (`lines 755-828`):** Uses `SCALAR_BITS = 255` (exact since `r < 2^255`, bit 255 always zero) with `is_zero(y)` / `is_zero(z)` fast paths to form `P = C - [y]G1` and `Q = [τ]₂ - [z]G2` (using canonical `KZG_G2_TAU_COMPRESSED`, `lines 672-676`).
    ```rust
    // vendor/ethrex/crates/common/crypto/bls_blst.rs:797-809
    let p_inf = blst_p1_affine_is_inf(&p_aff);
    let pi_inf = blst_p1_affine_is_inf(&pi_aff);
    let q_inf = blst_p2_affine_is_inf(&q_aff);
    if p_inf {
        return if pi_inf || q_inf { Ok(()) } else { Err(CryptoError::VerificationFailed) };
    }
    if pi_inf || q_inf {
        return Err(CryptoError::VerificationFailed);
    }
    ```
    All 8 boolean triples of `(p_inf, pi_inf, q_inf)` match non-degeneracy of `e(P, -G2) * e(pi, Q) == 1` on prime-order subgroups `G1 × G2` (`-G2 != O`). Finite pairs pass `(g2_ptrs, g1_ptrs)` in `blst`'s `(Q, P)` order to `blst_miller_loop_n(..., 2)` -> `blst_final_exp` -> `blst_fp12_is_one`.
  - **ZisK zkVM guest backend (`crates/guest-program-v2/crates/crypto/src/kzg.rs:66-127`):** Independently implements fixed-G2 `e(C - [y]G1 + [z]π, -G2) * e(π, [τ]G2) == 1` with strict Zcash flags, `in_g1`, `scalar < R`, and `if left == INFINITY || pi == INFINITY { return left == pi; }`.

### nethermind

- **Precompile framing (`vendor/nethermind/src/Nethermind/Nethermind.Evm.Precompiles/KzgPointEvaluationPrecompile.cs:15-60`, `std/KzgPointEvaluationPrecompile.cs:13-83`):** Registered at `0x0a` (`Extensions.cs:25`). Fixed gas `50_000`, `DataGasCost = 0`, `NormalizeInput` maps non-192 inputs to empty (`line 30-31`). Rejects `inputData.Length != 192`, verifies `TryComputeCommitmentHashV1(commitment, hash) && hash.SequenceEqual(versionedHash)` (`line 53`), then invokes `KzgPolynomialCommitments.VerifyProof`, returning 64-byte `_successResult` (`line 22`). On failure, `DescribeFailedVerification` matches geth's error diagnostic ordering without altering EVM consensus behavior.
- **Custom fixed-G2 `blst` rewrite — LIVE BY DEFAULT ON MAINNET (`vendor/nethermind/src/Nethermind/Nethermind.Crypto/KzgPolynomialCommitments.std.cs:43-154`):**
  - **Ceremony binding (`lines 43-73`):** `LoadPointEvaluationLines` checks `Ckzg.VerifyKzgProof(tauG1_mainnet, 0, 0, G1, setup)`. On mainnet this succeeds, precomputing 68×6×6 `long` Miller-loop lines (`blst_precompute_lines`) for `[τ]G2` and `+G2` (`_tauG2Lines`, `_g2GeneratorLines`). Alternate ceremonies leave `_tauG2Lines = null` and fall back to `Ckzg.VerifyKzgProof` (`lines 90-100`).
  - **Validation & `lhs` construction (`lines 81-124`):** Enforces exact commitment/proof length (48B), `IsCanonicalFieldElement` (`SequenceCompareTo(BlsModulusBigEndian) < 0`, `lines 130-131`) on `z` and `y`, and `TryDecode` + `InGroup()` (via `Nethermind.Crypto.Bls` v0.3.17.15 wrapping `blst`) on both `commitmentPoint` and `proofPoint`. Under `[SkipLocalsInit]`, every stackalloc buffer is fully initialized before use (`lhsBuffer.Clear()`, `ToLittleEndian` writes all 32 bytes sequentially for `z` then `y`, `G1.Generator`, `blst_p1_to_affine` writes `(0, 0)` on Jacobian infinity).
    ```csharp
    // vendor/nethermind/src/Nethermind/Nethermind.Crypto/KzgPolynomialCommitments.std.cs:116-124,145-153
    G1 lhs = new G1(lhsBuffer).Add(proofPoint).Mult(ToLittleEndian(z, scalar));
    lhs.Add(G1.Generator(stackalloc long[G1.Sz]).Mult(ToLittleEndian(y, scalar)).Neg()).Add(commitmentPoint);
    Span<long> affine = stackalloc long[G1Affine.Sz];
    G1ToAffine(affine, lhs.Point);
    return GT.FinalVerify(
        MillerLoop(_g2GeneratorLines!, new G1Affine(affine), stackalloc long[GT.Sz]),
        MillerLoop(_tauG2Lines, proofPoint, stackalloc long[GT.Sz]));
    ```
  - **Infinity-safe fixed-G2 pairing (`lines 145-153`):** `MillerLoop` returns `GT.One(buffer)` whenever `point.IsInf()` before calling `blst_miller_loop_lines`. `GT.FinalVerify(ml1, ml2)` checks `final_exp(ml1) == final_exp(ml2)`, equivalent to `e(C - [y]G1 + [z]proof, G2) == e(proof, [τ]G2)`. When `lhs == O` and `proof == O`, returns `FinalVerify(1, 1) == true`; when `lhs == O` and `proof != O` (cancelling commitment `C = [y]G1 - [z]proof`), `FinalVerify(1, e(proof, [τ]G2)) == false`.
  - **zkEVM guest fast path (`KzgPolynomialCommitments.zkevm.cs:33-44`):** Short-circuits `C == 0xc0||0^47 && proof == 0xc0||0^47` to `y == 0 && z < BLS_MODULUS`; matches spec identically.

## Cross-reference table

| Client | Default backend (`0x0a`) | H1 (Inf & flag encodings) | H2 (`C == [y]G1` & subgroup) | H3 (Fixed-G2 `lhs == O`) | H4 (Scalars `0, r-1, r` & Miller/MSM) | H5 (192B, VH, 50k gas, `[τ]G2`) |
| --- | --- | --- | --- | --- | --- | --- |
| **geth** | `go-eth-kzg` v1.5.0 (`gnark` v0.18.1); opt-in `c-kzg` | Strict Zcash via `G1Affine.SetBytes` (rejects `0xe0`, `0xc0..01`, `0x00`, `0x40`, `0x80 0^47`) | Subgroup check before `PairingCheck`; filters inf pairs | N/A (std eq); rejects `C=[y]G1-[z]π` via `e(π,[τ]G2)!=1` | `fr.SetBytesCanonical` (`< r`); `gnark` `MillerLoop` | 192B, VH `0x01` pre-check, 50k gas, mainnet JSON |
| **besu** | `jc-kzg-4844` (`c-kzg` v2.1.8 JNI) | Strict Zcash via `blst_p1_uncompress` | `validate_kzg_g1` subgroup check on both before pairing | N/A (std eq); rejects cancelling `C` | `blst_scalar_fr_check` (`< r`); `c-kzg` pairing | 192B, explicit `vh[0]==0x01` + SHA-256, 50k gas, `awaitTrustedSetup` |
| **erigon** | `go-eth-kzg` v1.5.0 (`gnark` v0.22.0) | Same as geth (`G1Affine.SetBytes`) | Same as geth (`IsInSubGroup` before `PairingCheck`) | N/A (std eq); rejects cancelling `C` | Same as geth (`fr.SetBytesCanonical`) | 192B, VH `0x01` pre-check, 50k gas, embedded JSON |
| **evm2** | `reth`: `c-kzg` v2.1.8; standalone `evm2`: custom `blst` (fallback `arkworks`) | `blst_p1_uncompress` + `on_curve` + `in_g1`; `ark` `deserialize_compressed` | Both points parsed & subgroup-checked before `p1_lhs` | `multi_pairing_is_one` skips `blst_p1_affine_is_inf` -> `false` | `blst_scalar_fr_check`; 8×32-bit `wbits` table; 68-line `{0,1,4,8,18,51}` | 192B, VH `0x01` pre-check, 50k gas, hardcoded `[τ]G2` match |
| **ethrex** | `cmd/ethrex`: `c-kzg` v2.1.8; `ethrex-crypto`/runner: custom `bls_blst.rs` | `blst_p1_uncompress` + `in_g1` (rejects `0xe0`, `0xc0..01`, `0x00`, `0x80 0^47`) | Both points subgroup-checked at lines 737-753 before `p_inf` | Std eq (`P, Q`) + exact 8-case `(p_inf, pi_inf, q_inf)` | `*s >= R` + `fr_check`; `SCALAR_BITS=255`; `blst_miller_loop_n` | 192B (full gas burn on err), VH `0x01` pre-check, 50k gas, hardcoded `[τ]G2` |
| **nethermind** | **Custom fixed-G2 `blst`** (`std.cs`); `c-kzg` fallback for custom ceremonies | `P1Affine.TryDecode` (48B compressed only) + `InGroup()` | Both points decoded & `InGroup()` checked before `lhs` | `MillerLoop` returns `GT.One` on `IsInf()`; `FinalVerify` -> `false` | `SequenceCompareTo(R) < 0`; `ToLittleEndian`; `[SkipLocalsInit]` safe | 192B, VH `0x01` pre-check, 50k gas, `[τ]G1`-bound `[τ]G2` lines |

## Empirical tests

### Verification probe (`items/202/probe/check_kzg_rewrites.go`)

Executed from `vendor/go-ethereum`:

```text
$ cd vendor/go-ethereum && go run ../../items/202/probe/check_kzg_rewrites.go
CHECK trusted_setup constants: [tau]G1 (48B) & [tau]G2 (96B) MATCH byte-for-byte
CHECK evm2 Miller-loop schedule: 68 lines, non-squaring indices={0,1,4,8,18,51} MATCH
CHECK evm2 G1 8x32-bit fixed-base chunking: 5 boundary scalars MATCH
PASS G1.01 valid_compressed_inf_zero_poly       want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G1.02 inf_sort_flag_0xe0_commitment        want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.03 inf_sort_flag_0xe0_proof             want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.04 inf_nonzero_tail_0xc0..01_commitment want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.05 inf_nonzero_tail_0xc0..01_proof      want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.06 inf_nonzero_lowbits_0xd0_commitment  want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.07 uncompressed_flag_0x00_commitment    want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.08 uncompressed_inf_0x40_commitment     want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.09 invalid_flag_0x20_commitment         want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.10 invalid_flag_0x60_commitment         want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.11 x_eq_fp_modulus_commitment           want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.12 off_curve_x1_commitment              want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.13 torsion_x0_0x80_00..00_commitment    want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.14 torsion_x0_0x80_00..00_proof         want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.15 off_subgroup_x4_commitment           want=false precompile=false fixedG2=false ethrexModel=false
PASS G1.16 off_subgroup_x4_proof_with_P_inf     want=false precompile=false fixedG2=false ethrexModel=false
PASS G2.01 zero_poly_at_r_minus_1               want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G2.02 const_poly_5_inf_proof               want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G2.03 const_poly_r_minus_1_inf_proof       want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G2.04 const_poly_wrong_y_inf_proof         want=false precompile=false fixedG2=false ethrexModel=false
PASS G2.05 C_eq_yG1_noninf_proof_z0             want=false precompile=false fixedG2=false ethrexModel=false
PASS G2.06 C_eq_yG1_noninf_proof_z3             want=false precompile=false fixedG2=false ethrexModel=false
PASS G2.07 inf_C_zero_y_generator_proof         want=false precompile=false fixedG2=false ethrexModel=false
PASS G3.01 cancel_lhs_O_C_inf_z1_y1_pi_G1       want=false precompile=false fixedG2=false ethrexModel=false
PASS G3.02 cancel_lhs_O_noninf_C_z42_y99_pi_7G1 want=false precompile=false fixedG2=false ethrexModel=false
PASS G3.03 cancel_lhs_O_C_inf_z_rm1_y_rm1_pi_G1 want=false precompile=false fixedG2=false ethrexModel=false
PASS G4.01 poly_X_at_z0_y0                      want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G4.02 poly_X_at_z_rm1_y_rm1                want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G4.03 poly_X_plus_1_at_z_rm1_y0            want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G4.04 evm2_maximal_chunk_y_valid           want=true  precompile=true  fixedG2=true  ethrexModel=true 
PASS G4.05 z_eq_r_inf_poly                      want=false precompile=false fixedG2=false ethrexModel=false
PASS G4.06 y_eq_r_inf_poly                      want=false precompile=false fixedG2=false ethrexModel=false
PASS G4.07 z_eq_r_plus_1_inf_poly               want=false precompile=false fixedG2=false ethrexModel=false
PASS G4.08 y_all_ff_inf_poly                    want=false precompile=false fixedG2=false ethrexModel=false
PASS G5.01 input_len_0                          want=false precompile=false
PASS G5.02 input_len_191                        want=false precompile=false
PASS G5.03 input_len_193                        want=false precompile=false
PASS G5.04 versioned_hash_prefix_0x00           want=false precompile=false
PASS G5.05 versioned_hash_prefix_0x02           want=false precompile=false
PASS G5.06 versioned_hash_digest_bitflip        want=false precompile=false
PASS G5.07 valid_baseline_192B                  want=true  precompile=true 

SUMMARY: 41/41 vectors passed across geth precompile 0x0a, go-eth-kzg, fixed-G2 model (Nethermind/evm2), and ethrex blst model (0 mismatches)
```

### Queued differential fuzzing vectors (F1–F6)

Common **Pre-state** for `F1`–`F6`: Prague or Osaka block; funded EOA `S` (`balance = 10 ETH`, `nonce = 0`); helper contract `H` at `0x1000` executing `STATICCALL(gas=100_000, addr=0x0a, args=calldata, ret=0..64)` and storing `(success, returndatasize, keccak256(returndata))` into storage slots `0..2`.

- **`F1` — Malformed infinity encodings (`0xe0 0^47`, `0xc0 0^46 01`, uncompressed `0x00 0^46 01`):**
  - **Pre-state:** Common pre-state above.
  - **Trigger:** Three txs calling `H` with 192B `vh(C) || 0^32 || 0^32 || C || 0xc0||0^47` for:
    (a) `C = 0xe0||0^47`, `vh = 0x01d7b0f53eb74c51dffb427e2ead7fad7ea36e113aec7e9267c1502223c6a5c7`;
    (b) `C = 0xc0||0^46||0x01`, `vh = 0x01cd96302cdd1f4303e5bffe63bdd98efd9de8509b7116f9a3e330e11ef65d62`;
    (c) `C = 0x00||0^46||0x01`, `vh = 0x01f77354f38f799c3e3d853dec927db2d921a6d80cc206b01b9d0cf485324fce`.
    Also test `C = 0xc0||0^47` (`vh = 0x010657f37554c781402a22917dee2f75def7ab966d7b770905398eba3c444014`) with `proof = 0xe0||0^47` (covers `arkworks` `0xe0 0^47` directly).
  - **Per-client expected outcome:** All 6 clients (including `evm2` `blst`/`arkworks`, `ethrex` `bls_blst`, `nethermind` `std.cs`) halt precompile `0x0a`, burn all `100,000` forwarded gas, return `success = 0`, `returndatasize = 0`.
  - **Divergence claim:** None expected; confirms zero permissive infinity/uncompressed acceptance across all decoders.

- **`F2` — `C == [y]G1` with infinity, valid non-infinity, and off-subgroup `proof`:**
  - **Pre-state:** Common pre-state above.
  - **Trigger:** Three txs with `C = [5]G1 = 0xb0e7791fb972fe014159aa33a98622da3cdc98ff707965e536d8636b5fcc5ac7a91a8c46e59a00dca575af0f18fb13dc`, `vh = 0x01cdcb18824446fa3041b29d7d3b5abc4152b417cb6814d7fd1852fa2511a64e`, `z = 3`, `y = 5`:
    (a) `proof = 0xc0||0^47` (valid constant polynomial);
    (b) `proof = G1 = 0x97f1d3a73197d7942695638c4fa9ac0fc3688c4f9774b905a14e3a3f171bac586c55e83ff97a1aeffb3af00adb22c6bb`;
    (c) `proof = 0x80||0^46||0x04` (on-curve off-subgroup) and `proof = 0x80||0^47` (order-3 torsion `(0, 2)`).
  - **Per-client expected outcome:** All 6 clients return `success = 1` (gas `50,000`, 64B constant output) for (a), and halt (`success = 0`, burn `100,000` gas) for (b) and (c).
  - **Divergence claim:** None expected; validates `p_inf` short-circuits and unconditional subgroup enforcement.

- **`F3` — Intermediate `lhs = C - [y]G1 + [z]proof == O` (Fixed-G2 cancellation):**
  - **Pre-state:** Common pre-state above.
  - **Trigger:** Tx calling `H` with `C = 0xc0||0^47`, `vh = 0x010657f37554c781402a22917dee2f75def7ab966d7b770905398eba3c444014`, `z = 1`, `y = 1`, `proof = G1` (`0x97f1...c6bb`), plus variant `z = r - 1`, `y = r - 1`, `proof = G1`. Here `C - [y]G1 + [z]proof == O` while `proof != O`.
  - **Per-client expected outcome:** All 6 clients halt (`success = 0`, burn `100,000` gas); Nethermind `MillerLoop` and `evm2` `multi_pairing_is_one` skip `lhs = O` and reject via `e(G1, [τ]G2) != 1`.
  - **Divergence claim:** None expected; rules out `blst_miller_loop_lines` `(0, 0)` corruption in fixed-G2 rewrites.

- **`F4` — Algebraic openings at `z = 0, y = 0` and `z = r - 1, y = r - 1` (`p(X) = X`):**
  - **Pre-state:** Common pre-state above.
  - **Trigger:** Two txs with `C = [τ]G1 = 0xad3eb50121139aa34db1d545093ac9374ab7bca2c0f3bf28e27c8dcd8fc7cb42d25926fc0c97b336e9f0fb35e5a04c81`, `vh = 0x014fa3bb4018340ca2fa8eb239e23af6ba465f6d5bc31db78988445da078db76`, `proof = G1`:
    (a) `z = 0^32`, `y = 0^32`;
    (b) `z = 0x73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000000` (`r - 1`), `y = r - 1`.
  - **Per-client expected outcome:** All 6 clients return `success = 1`, exact 64B EIP-4844 return value, gas `50,000`.
  - **Divergence claim:** None expected; exercises `is_zero` fast paths, `SCALAR_BITS = 255`, `blst_p1s_mult_wbits`, and `[τ]G2` setup agreement.

- **`F5` — Non-canonical scalars `z == r` and `y == r` on zero polynomial + maximal-chunk `y`:**
  - **Pre-state:** Common pre-state above.
  - **Trigger:** (a) `C = proof = 0xc0||0^47`, `vh = 0x010657f3...4014` with `(z = r, y = 0)` and `(z = 0, y = r)`; (b) `evm2` maximal-chunk valid opening (`C = 0xaf9fa6ab...5597`, `vh = 0x01a95ba883707aec6ab6d9bbca75edabf74ddee87385762888f21531a8b102d3`, `z = 0x4dd73391...3864`, `y = 0x73eda752ffffffff...ffffffff`, `proof = 0xaeef75c8...7a6b`).
  - **Per-client expected outcome:** All 6 clients halt on (a) (`success = 0`, burn `100,000` gas) and succeed on (b) (`success = 1`, gas `50,000`, 64B return value).
  - **Divergence claim:** None expected; confirms strict `< r` enforcement and 32-bit chunk boundary soundness.

- **`F6` — Versioned-hash prefix `0x02` and non-192 length with insufficient gas (`< 50,000`):**
  - **Pre-state:** Common pre-state above, plus call with `gas = 10_000`.
  - **Trigger:** (a) Valid `F4(a)` 192B payload with `input[0]` mutated `0x01 -> 0x02`; (b) 191B truncated payload with `gas = 10_000` vs `gas = 100_000`.
  - **Per-client expected outcome:** All 6 clients halt (`success = 0`), burning the entire forwarded gas (`10,000` or `100,000`, leaving `0` gas remaining in the child frame).
  - **Divergence claim:** None expected; confirms uniform gas-burn semantics regardless of length-vs-gas check order (ethrex `precompiles.rs:1521-1527` vs other clients).

## Conclusion

Source-code review across all six execution clients at the 2026-12-13 pins finds **no consensus divergence (`impact: none`)** introduced by the three H2-2026 custom `blst` / fixed-G2 KZG rewrites in Nethermind, `evm2`, and ethrex. All three rewrites preserve strict Zcash compressed G1 validation, canonical `< r` scalar checks, unconditional prime-order subgroup validation, infinity-safe pairing evaluation (both for `C == [y]G1` and for fixed-G2 `C - [y]G1 + [z]proof == O` cancellations), and byte-identical mainnet `[τ]G2` ceremony constants.

**Next step:** Execute queued vectors `F1`–`F6` differentially across live builds of all six clients — explicitly including non-default feature configurations (`evm2` with `blst` only and `arkworks` only; `ethrex` without `c-kzg` so `bls_blst.rs` runs live) alongside Nethermind's default mainnet fixed-G2 path — to advance status from `source-code-reviewed` to `fuzzed` / `final`.
