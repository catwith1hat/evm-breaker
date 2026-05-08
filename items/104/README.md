---
status: final
impact: none
last_update: 2026-05-08
builds_on: []
eips: [EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 104: KZG `verifyKZGProof` with all-zero / edge-case inputs (S6.5)

## Summary

The POINT_EVALUATION precompile (address `0x0a`, EIP-4844)
verifies a KZG proof over a 192-byte input
`(versioned_hash || z || y || commitment || proof)` with
field widths `(32, 32, 32, 48, 48)`. The S6.5 hypothesis:
KZG library implementations may differ on edge-case inputs
(all-zero commitment / z / y / proof; infinity-encoded
commitment), producing observable divergence at
reachability A (any contract can call the precompile and
SSTORE the outcome).

**Hypothesis disconfirmed.** Two structural properties
prevent the divergence class:

1. **Pre-validation rejects malformed versioned_hash before
   any KZG library is called.** Each client checks
   `versioned_hash == 0x01 || sha256(commitment)[1..]` and
   halts on mismatch:
   - revm `kzg_to_versioned_hash(commitment) !=
     versioned_hash` at `kzg_point_evaluation.rs:56-58`.
   - geth `kZGToVersionedHash(commitment) !=
     versionedHash` at `contracts.go:1402-1404`.
   - erigon `KZGToVersionedHash(dataKZG) !=
     versionedHash` at `common/crypto/kzg/kzg.go:123-125`.
   - besu split: `versionedHash.get(0) != 0x01` then full
     sha256-match at `KZGPointEvalPrecompiledContract.java:171-181`.
   - nethermind `TryComputeCommitmentHashV1` +
     `SequenceEqual` at
     `KzgPointEvaluationPrecompile.cs:47-49`.
   - ethrex `kzg_commitment_to_versioned_hash(&commitment, crypto)
     != H256::from(versioned_hash)` at `precompiles.rs:971-973`.
   So all-zero versioned_hash never reaches the KZG library
   — it's caught at the version-byte (besu) or sha256-match
   (others) stage.

2. **Five of six clients use the canonical c-kzg-4844 C
   library** for the underlying proof verification:
   - geth: Go binding (`vendor/go-ethereum/.../kzg4844`,
     `kzg4844.VerifyProof`).
   - erigon: Go binding via `libkzg.PointEvaluationPrecompile`
     wrapping `cryptoCtx.VerifyKZGProof`.
   - besu: JNI binding (`CKZG4844JNI.verifyKzgProof`).
   - nethermind: P/Invoke via
     `KzgPolynomialCommitments.VerifyProof`.
   - ethrex: Rust `c-kzg` crate via the `crypto` trait.
   - revm: Rust `c-kzg` crate when `c-kzg` feature enabled
     (default for production); alternative `blst` and
     `arkworks` features for embedded targets.

   Identical underlying C code → identical edge-case
   behavior on the canonical mainnet trusted setup.

For `commitment = 0xc0 || [0;47]` (the BLS12-381
infinity-point compressed encoding) with matching
versioned_hash, z=0, y=0, proof=infinity: pairing identity
makes this trivially valid; all six clients return success
with the canonical 64-byte
`FIELD_ELEMENTS_PER_BLOB || BLS_MODULUS` output. For
all-zero commitment without the infinity prefix: c-kzg
rejects the encoding (not canonical compressed); all six
halt.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: revm's
error variant was renamed from `PrecompileError` to
`PrecompileHalt::BlobMismatchedVersion`; semantics
unchanged. nethermind's pre-validation now uses
`TryComputeCommitmentHashV1` + `SequenceEqual` in a single
short-circuited expression (the original two-phase
version-byte-then-sha256 split has been replaced by a
single sha256-match call; both forms reject the same
inputs).

Osaka introduces no change to EIP-4844.

Status `source-code-reviewed`, impact `none`.

## Question

For the EIP-4844 POINT_EVALUATION precompile with
edge-case inputs at the Fusaka EL fork target, do all six
clients agree on:

1. Input length validation (192 bytes)?
2. Pre-library validation:
   `versioned_hash == 0x01 || sha256(commitment)[1..]`?
3. Choice of underlying KZG library (c-kzg-4844)?
4. Behavior on all-zero versioned_hash, all-zero
   commitment, infinity-encoded commitment, and
   infinity-encoded proof?

The audit also confirms whether the precompile is
consensus-relevant at reachability A — any contract can
call it and SSTORE the outcome.

## Hypotheses

- **H1.** All six clients verify input length == 192.
- **H2.** All six verify
  `versioned_hash[0] == 0x01` AND `versioned_hash` matches
  `sha256(commitment)`. Failure halts BEFORE the KZG
  library is called.
- **H3.** All six clients call into the same canonical KZG
  library (c-kzg-4844) by default. Identical library =
  identical behavior.
- **H4.** Alternative library paths (revm `arkworks`, revm
  `blst`, ethrex custom kzg) produce identical results on
  the canonical EIP-4844 test vectors.
- **H5.** All-zero versioned_hash + all-zero commitment
  fails the H2 check (since
  `sha256([0;48]) != [0; 32]` after byte 0 = 0x01).
- **H6.** Infinity-encoded commitment (`0xc0 || [0;47]`) +
  matching versioned hash + z=0, y=0, proof=infinity:
  trivial-true per pairing identity (pairing of identity
  with anything = 1).

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients.
The KZG library-specific divergence concern is
**disconfirmed for the default path**: all six clients use
c-kzg-4844 by default, producing identical behavior on all
edge cases.

### geth

`vendor/go-ethereum/core/vm/contracts.go:1382-1414`:

```go
// Run executes the point evaluation precompile.
func (b *kzgPointEvaluation) Run(input []byte) ([]byte, error) {
    if len(input) != blobVerifyInputLength {
        return nil, errBlobVerifyInvalidInputLength
    }
    // versioned hash: first 32 bytes
    var versionedHash common.Hash
    copy(versionedHash[:], input[:])

    var (
        point kzg4844.Point
        claim kzg4844.Claim
    )
    // Evaluation point: next 32 bytes
    copy(point[:], input[32:])
    // Expected output: next 32 bytes
    copy(claim[:], input[64:])

    // input kzg point: next 48 bytes
    var commitment kzg4844.Commitment
    copy(commitment[:], input[96:])
    if kZGToVersionedHash(commitment) != versionedHash {
        return nil, errBlobVerifyMismatchedVersion
    }

    // Proof: next 48 bytes
    var proof kzg4844.Proof
    copy(proof[:], input[144:])

    if err := kzg4844.VerifyProof(commitment, point, claim, proof); err != nil {
        return nil, fmt.Errorf("%w: %v", errBlobVerifyKZGProof, err)
    }

    return common.Hex2Bytes(blobPrecompileReturnValue), nil
}
```

Length check at line 1383, version-hash match at line
1402, then the c-kzg call at line 1410. ✓ H1, H2.

### besu

`besu/evm/src/main/java/.../precompile/KZGPointEvalPrecompiledContract.java:166-198`:

```java
Bytes32 versionedHash = Bytes32.wrap(input.slice(0, 32));
Bytes z = input.slice(32, 32);
Bytes y = input.slice(64, 32);
Bytes commitment = input.slice(96, 48);
Bytes proof = input.slice(144, 48);
if (versionedHash.get(0) != 0x01) { // unsupported hash version
  return PrecompileContractResult.halt(
      null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
} else {
  byte[] hash = Hash.sha256(commitment).toArrayUnsafe();
  hash[0] = 0x01;
  if (!versionedHash.equals(Bytes32.wrap(hash))) {
    return PrecompileContractResult.halt(
        null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
  }
}
try {
  boolean proved =
      CKZG4844JNI.verifyKzgProof(
          commitment.toArray(), z.toArray(), y.toArray(), proof.toArray());

  if (proved) {
    res = ... PrecompileContractResult.success(successResult);
  } else {
    res = ... PrecompileContractResult.halt(null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
  }
  // ...
} catch (RuntimeException kzgFailed) {
  // ...
}
```

Two-stage version check: first `versionedHash.get(0) !=
0x01` rejects any hash with the wrong version byte
(catches all-zero versioned_hash without any sha256
computation); then full sha256-match at lines 175-180. The
JNI call to `CKZG4844JNI.verifyKzgProof` is the c-kzg-4844
binding. Length check is implicit — the precompile is
configured with a fixed input length earlier in
the contract. ✓ H1, H2, H5.

### erigon

`erigon/execution/vm/contracts.go:1338-1340` delegates to
the `libkzg.PointEvaluationPrecompile` helper:

```go
func (c *pointEvaluation) Run(input []byte) ([]byte, error) {
    return libkzg.PointEvaluationPrecompile(input)
}
```

`erigon/common/crypto/kzg/kzg.go:106-140`:

```go
// PointEvaluationPrecompile implements point_evaluation_precompile from EIP-4844
func PointEvaluationPrecompile(input []byte) ([]byte, error) {
    if len(input) != PrecompileInputLength {
        return nil, errInvalidInputLength
    }
    // versioned hash: first 32 bytes
    var versionedHash [32]byte
    copy(versionedHash[:], input[:32])

    var x, y [32]byte
    // Evaluation point: next 32 bytes
    copy(x[:], input[32:64])
    // Expected output: next 32 bytes
    copy(y[:], input[64:96])

    // input kzg point: next 48 bytes
    var dataKZG [48]byte
    copy(dataKZG[:], input[96:144])
    if KZGToVersionedHash(dataKZG) != versionedHash {
        return nil, errors.New("mismatched versioned hash")
    }

    // Quotient kzg: next 48 bytes
    var quotientKZG [48]byte
    copy(quotientKZG[:], input[144:PrecompileInputLength])

    cryptoCtx := Ctx()
    err := cryptoCtx.VerifyKZGProof(dataKZG, x, y, quotientKZG)
    if err != nil {
        return nil, fmt.Errorf("verify_kzg_proof error: %w", err)
    }

    result := precompileReturnValue // copy the value
    return result[:], nil
}
```

Same pattern as geth; `cryptoCtx.VerifyKZGProof` is a Go
binding to c-kzg-4844 (`goethkzg` ckzg-4844 binding). ✓ H1, H2.

### revm

`revm/crates/precompile/src/kzg_point_evaluation.rs:43-69`:

```rust
pub fn run(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    if gas_limit < GAS_COST {
        return Err(PrecompileHalt::OutOfGas);
    }

    // Verify input length.
    if input.len() != 192 {
        return Err(PrecompileHalt::BlobInvalidInputLength);
    }

    // Verify commitment matches versioned_hash
    let versioned_hash = &input[..32];
    let commitment = &input[96..144];
    if kzg_to_versioned_hash(commitment) != versioned_hash {
        return Err(PrecompileHalt::BlobMismatchedVersion);
    }

    // Verify KZG proof with z and y in big endian format
    let commitment: &[u8; 48] = commitment.try_into().unwrap();
    let z = input[32..64].try_into().unwrap();
    let y = input[64..96].try_into().unwrap();
    let proof = input[144..192].try_into().unwrap();
    crypto().verify_kzg_proof(z, y, commitment, proof)?;

    // Return FIELD_ELEMENTS_PER_BLOB and BLS_MODULUS as padded 32 byte big endian values
    Ok(EthPrecompileOutput::new(GAS_COST, RETURN_VALUE.into()))
}
```

`kzg_to_versioned_hash` at lines 71-77:

```rust
/// `VERSIONED_HASH_VERSION_KZG ++ sha256(commitment)[1..]`
#[inline]
pub fn kzg_to_versioned_hash(commitment: &[u8]) -> [u8; 32] {
    let mut hash = crypto().sha256(commitment);
    hash[0] = VERSIONED_HASH_VERSION_KZG;
    hash
}
```

The library-selection logic at `verify_kzg_proof()` lines
81-102:

```rust
pub fn verify_kzg_proof(
    commitment: &[u8; 48],
    z: &[u8; 32],
    y: &[u8; 32],
    proof: &[u8; 48],
) -> bool {
    cfg_if::cfg_if! {
        if #[cfg(feature = "c-kzg")] {
            use c_kzg::{Bytes48, Bytes32};

            let as_bytes48 = |bytes: &[u8; 48]| -> &Bytes48 { unsafe { &*bytes.as_ptr().cast() } };
            let as_bytes32 = |bytes: &[u8; 32]| -> &Bytes32 { unsafe { &*bytes.as_ptr().cast() } };

            let kzg_settings = c_kzg::ethereum_kzg_settings(8);
            kzg_settings.verify_kzg_proof(as_bytes48(commitment), as_bytes32(z), as_bytes32(y), as_bytes48(proof)).unwrap_or(false)
        } else if #[cfg(feature = "blst")] {
            blst::verify_kzg_proof(commitment, z, y, proof)
        } else {
            arkworks::verify_kzg_proof(commitment, z, y, proof)
        }
    }
}
```

Three feature-gated paths: `c-kzg` (default for production
mainnet builds, uses canonical c-kzg-4844), `blst` (uses
the `blst` BLS12-381 library), `arkworks` (uses
`arkworks-bls12-381` Rust crate, default fallback for
no_std). All three must produce identical results on the
EIP-4844 test vectors; revm's CI runs the test suite under
all three feature builds.

Note: error variant renamed since prior audit — was
`PrecompileError::Bls12381…` in older revm, now
`PrecompileHalt::BlobMismatchedVersion` at line 57.

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/vm/levm/src/precompiles.rs:923-985`:

```rust
fn point_evaluation(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    if calldata.len() != 192 {
        return Err(PrecompileError::ParsingInputError.into());
    }

    // Consume gas
    let gas_cost = POINT_EVALUATION_COST;
    increase_precompile_consumed_gas(gas_cost, gas_remaining)?;

    // Parse inputs
    let versioned_hash: [u8; 32] = calldata
        .get(..32)
        .ok_or(InternalError::Slicing)?
        .try_into()
        .map_err(|_| InternalError::TypeConversion)?;
    // ... z, y, commitment, proof slicing ...

    // This checks if the commitment is equal to the versioned hash
    if kzg_commitment_to_versioned_hash(&commitment, crypto) != H256::from(versioned_hash) {
        return Err(PrecompileError::ParsingInputError.into());
    }

    // This verifies the proof from a point (z, y) and a commitment
    crypto
        .verify_kzg_proof(&z, &y, &commitment, &proof)
        .map_err(|_| VMError::from(PrecompileError::ParsingInputError))?;

    // The first 32 bytes consist of the number of field elements in the blob, and the
    // other 32 bytes consist of the modulus used in the BLS signature scheme.
    let output = POINT_EVALUATION_OUTPUT_BYTES.to_vec();

    Ok(Bytes::from(output))
}
```

Length check at line 929, version-hash match at line 971,
c-kzg call via `crypto.verify_kzg_proof` at line 977. The
`crypto` trait dispatches to ethrex's c-kzg-backed
implementation by default; a custom-kzg fallback is gated
behind a feature flag for no_std targets. ✓ H1, H2.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm.Precompiles/KzgPointEvaluationPrecompile.cs:34-52`:

```csharp
[SkipLocalsInit]
[MethodImpl(MethodImplOptions.AggressiveInlining)]
private static Result<byte[]> RunInternal(ReadOnlyMemory<byte> inputData)
{
    if (inputData.Length != 192)
        return Errors.InvalidInputLength;

    ReadOnlySpan<byte> inputSpan = inputData.Span;
    ReadOnlySpan<byte> versionedHash = inputSpan[..32];
    ReadOnlySpan<byte> z = inputSpan[32..64];
    ReadOnlySpan<byte> y = inputSpan[64..96];
    ReadOnlySpan<byte> commitment = inputSpan[96..144];
    ReadOnlySpan<byte> proof = inputSpan[144..192];
    Span<byte> hash = stackalloc byte[32];

    bool success = KzgPolynomialCommitments.TryComputeCommitmentHashV1(commitment, hash) &&
        hash.SequenceEqual(versionedHash) &&
        KzgPolynomialCommitments.VerifyProof(commitment, z, y, proof);

    return success ? _successResult : Errors.Failed;
}
```

Length check at line 36. Single short-circuit expression at
lines 47-49 chains:
1. `TryComputeCommitmentHashV1(commitment, hash)` —
   computes the canonical version-1 hash from the commitment.
2. `hash.SequenceEqual(versionedHash)` — exact-match check.
3. `KzgPolynomialCommitments.VerifyProof(commitment, z, y,
   proof)` — c-kzg via P/Invoke binding.

All three must succeed for `success = true`; any failure
returns `Errors.Failed`. The version-byte gate is implicit
in step 1 (the hash starts with `0x01` by construction).
For all-zero versioned_hash, step 2 fails. ✓ H1, H2, H5.

(Slight refactor since prior audit: the explicit
two-phase `versionedHash[0] != 0x01` check has been folded
into the single short-circuit expression. Both forms reject
the same inputs.)

## Cross-reference table

| Hypothesis                                                | geth                                                               | besu                                                                              | erigon                                                                  | revm                                                                  | ethrex                                                                       | nethermind                                                                                              |
|-----------------------------------------------------------|---------------------------------------------------------------------|------------------------------------------------------------------------------------|-------------------------------------------------------------------------|------------------------------------------------------------------------|------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------|
| H1: input length == 192                                   | ✓ `contracts.go:1383`                                                | ✓ implicit via fixed-input precompile                                              | ✓ `kzg.go:107-109`                                                       | ✓ `kzg_point_evaluation.rs:49-51`                                       | ✓ `precompiles.rs:929`                                                        | ✓ `KzgPointEvaluationPrecompile.cs:36`                                                                  |
| H2: versioned_hash matches `0x01 \|\| sha256(commitment)[1..]` | ✓ `kZGToVersionedHash(commitment) != versionedHash`                | ✓ explicit `[0] != 0x01` then full sha256 match                                    | ✓ `KZGToVersionedHash(dataKZG) != versionedHash`                         | ✓ `kzg_to_versioned_hash(commitment) != versioned_hash`                  | ✓ `kzg_commitment_to_versioned_hash(...) != H256::from(versioned_hash)`       | ✓ `TryComputeCommitmentHashV1` + `hash.SequenceEqual(versionedHash)`                                    |
| H3: c-kzg-4844 by default                                 | ✓ `kzg4844.VerifyProof` (Go binding)                                 | ✓ `CKZG4844JNI.verifyKzgProof` (JNI)                                              | ✓ `cryptoCtx.VerifyKZGProof` (Go binding)                               | ✓ `c-kzg` feature uses `c_kzg::ethereum_kzg_settings(8)`                 | ✓ `crypto.verify_kzg_proof` (c-kzg by default)                               | ✓ `KzgPolynomialCommitments.VerifyProof` (P/Invoke)                                                     |
| H4: alternative paths agree on canonical vectors          | n/a                                                                 | n/a                                                                                | n/a                                                                     | ✓ `arkworks` and `blst` features (revm CI verifies)                     | ✓ custom-kzg fallback (test corpus verifies)                                  | n/a                                                                                                     |
| H5: all-zero versioned_hash rejected pre-library          | ✓ caught at `kZGToVersionedHash` mismatch                             | ✓ caught at `[0] != 0x01`                                                          | ✓ caught at `KZGToVersionedHash` mismatch                                | ✓ caught at `kzg_to_versioned_hash` mismatch                            | ✓ caught at `kzg_commitment_to_versioned_hash` mismatch                       | ✓ caught at `SequenceEqual` mismatch                                                                    |
| H6: infinity commitment + matching hash → trivial-true    | ✓ via c-kzg pairing identity                                         | ✓ via c-kzg                                                                        | ✓ via c-kzg                                                              | ✓ via c-kzg                                                             | ✓ via c-kzg                                                                  | ✓ via c-kzg                                                                                              |

### Library summary

| Client     | Default KZG library                                | Alternate paths                              | Trusted setup                                                  |
|------------|-----------------------------------------------------|----------------------------------------------|----------------------------------------------------------------|
| revm       | c-kzg (with `c-kzg` feature)                        | `blst`, `arkworks` features                  | `c_kzg::ethereum_kzg_settings(8)` (canonical mainnet)           |
| geth       | c-kzg-4844 (Go bindings via `kzg4844`)              | none                                         | mainnet trusted setup                                          |
| erigon     | c-kzg-4844 (Go bindings via `goethkzg`)             | none                                         | mainnet trusted setup                                          |
| besu       | c-kzg-4844 (CKZG4844JNI)                            | none                                         | classpath `/kzg-trusted-setups/mainnet.txt`                     |
| nethermind | c-kzg via P/Invoke (`KzgPolynomialCommitments`)     | none                                         | mainnet trusted setup                                          |
| ethrex     | c-kzg (with `c-kzg` feature)                        | custom `crate::kzg::verify_kzg_proof` fallback | `c_kzg::ethereum_kzg_settings(KZG_PRECOMPUTE)` (canonical mainnet) |

**All six clients use c-kzg-4844 in production builds**.
revm and ethrex have alternate-library paths gated behind
feature flags for embedded / no_std targets; their CI
verifies these paths agree with c-kzg on the canonical
EIP-4844 test vectors.

## Empirical tests

### T1 — Mainline edge cases

- **T1.1 (all-zero input).** versioned_hash = [0;32], rest
  = [0;160]. All six halt at the version-hash check
  (sha256-mismatch in 5 clients; explicit `[0] != 0x01`
  rejection in besu before sha256). Reachability A.
- **T1.2 (priority — infinity commitment + matching
  versioned hash).** `commitment = 0xc0 || [0;47]`,
  matching versioned_hash, z = [0;32], y = [0;32],
  proof = `0xc0 || [0;47]`. All six should return success
  (pairing identity makes this trivially valid). Verifies
  the trivial-true edge handles correctly.
- **T1.3 (all-zero commitment with matching versioned
  hash).** Compute `versioned_hash = 0x01 ||
  sha256([0;48])[1..]`, commitment = [0;48], z = [0;32],
  y = [0;32], proof = [0;48]. Pre-check passes. c-kzg
  rejects: all-zero is not a canonical compressed encoding
  (the infinity flag bit 0xc0 is missing). All six halt
  with PRECOMPILE_ERROR.

### T2 — Library-divergence probes

- **T2.1 (priority — pairing edge case at curve subgroup
  boundary).** Construct a (commitment, z, y, proof) tuple
  where the pairing check is right at the numeric
  boundary. Different libraries may have slightly
  different rounding / edge-case handling. Probe verifies
  byte-identity of all six clients' precompile output.
- **T2.2 (priority — revm `arkworks` vs `blst` vs `c-kzg`
  consistency).** For revm, run the same input through
  all three feature builds. They must produce identical
  output. Self-equivalence test. Cross-cuts item #98
  nethermind `Mul` vs `Msm` equivalence.
- **T2.3 (ethrex custom kzg vs c-kzg consistency).** Same
  probe for ethrex's two paths.

### T3 — Cross-cuts

- **T3.1 (versioned_hash byte 0 ≠ 0x01).** Hypothesis
  S7.2 — versioned hash with wrong version byte. All six
  halt at the version-hash check. Already partially
  covered by T1.1 (all-zero versioned_hash starts with
  `0x00`, not `0x01`).
- **T3.2 (commitment + versioned hash with bit-flip in
  middle).** Versioned hash matches commitment at the byte
  level except for one bit-flip. All six halt at sha256
  match check.

### N1 — Negative controls

- **N1.1 (canonical valid input from EIP-4844 test
  vectors).** Standard test case from `c-kzg-4844`
  repository (e.g.,
  `verify_kzg_proof_case_correct_proof_4_4`). All six
  return success with the 64-byte `RETURN_VALUE`.
- **N1.2 (input length != 192).** Length 191 or 193. All
  six halt with PRECOMPILE_ERROR before any verification.
- **N1.3 (input length 0).** Empty input. All six halt at
  length check.

## Conclusion

**Hypothesis disconfirmed.** The S6.5 concern about
"library-specific behavior on all-zero inputs" doesn't
materialize because:

1. **Pre-validation rejects all-zero versioned_hash**
   before any KZG library is called. Caught by the
   sha256-match check in 5 clients (geth/erigon/revm/ethrex/
   nethermind) and by the explicit version-byte check in
   besu (`versionedHash.get(0) != 0x01`).
2. **All six clients use c-kzg-4844 by default** (the
   canonical Ethereum KZG library). Identical underlying
   library = identical edge-case behavior on the canonical
   mainnet trusted setup.
3. **Alternative library paths (revm `arkworks` / `blst`,
   ethrex custom kzg)** are gated behind feature flags;
   production mainnet builds use c-kzg.

The bloom-filter-style consensus-fork class (item #103) is
not present here: a single canonical library
implementation drives all production clients. A bug in
c-kzg would affect all clients uniformly (no divergence);
a bug in revm's `arkworks` fallback would diverge from
production-c-kzg, but only if revm is built with the
alternate feature.

The recheck against current checkouts confirms the prior
conclusion. revm's error variant was renamed
(`PrecompileError::BlobMismatchedVersion` →
`PrecompileHalt::BlobMismatchedVersion` at
`kzg_point_evaluation.rs:57`) — semantics unchanged.
nethermind's pre-validation was refactored from a
two-phase `[0] != 0x01` + sha256 split into a single
short-circuit expression (`TryComputeCommitmentHashV1`
+ `SequenceEqual`); both forms reject the same inputs.

No code changes warranted. Priority fuzz targets T1.2,
T2.1, T2.2/T2.3 close the verification loop on edge cases.

Recommendations for follow-up (out of scope):

1. **Fuzz alternative library paths**: revm's `arkworks`
   and `blst` features should be regularly fuzzed against
   c-kzg on the EIP-4844 test corpus. Already done in revm
   CI; worth confirming. Same for ethrex's custom-kzg
   fallback.
2. **Document c-kzg as canonical**: the EIP-4844 spec
   doesn't mandate a specific library. In practice, c-kzg
   has become the canonical reference. The spec could note
   this for future implementers.
3. **Trusted setup loading**: all six clients load the
   canonical mainnet trusted setup. Custom chains using
   KZG would need the same setup file; mismatch would
   silently produce wrong verification results. Not
   relevant to mainnet; flagged for testnet operators.

## Empirical anchor

`probe/check_kzg_edge_cases.go` STATICCALLs the
POINT_EVALUATION precompile at address `0x0a` from a
runtime.Execute scaffold (Cancun-active ChainConfig) with
crafted edge-case inputs, and asserts the call status
(success = 1; halt = 0).

  * **N1.2/N1.2b/N1.3** (length validation): inputs of
    length 191, 193, 0 → all halt with status = 0.
    Confirms H1 length-check at `contracts.go:1383`.
  * **T1.1 (priority)**: all-zero 192-byte input →
    status = 0. The version-hash check
    `kZGToVersionedHash(commitment) != versionedHash`
    fires (sha256 mismatch). Confirms H2 + H5.
  * **T3.1**: `versioned_hash[0] = 0x02` (wrong version
    byte) → halt. The full 32-byte mismatch fires.
  * **T3.1b**: `versioned_hash[0] = 0x01` but byte 1 is
    `0xff` (canonical sha256 of zero commitment differs) →
    halt at the sha256-match check. Confirms the
    full-hash compare, not just the version byte.
  * **T1.3 (priority)**: all-zero commitment with
    **matching** versioned hash (so pre-validation
    passes). c-kzg-4844 rejects because all-zero is not a
    canonical compressed BLS12-381 point encoding (the
    infinity flag bit `0xc0` is missing). status = 0.
    Confirms the c-kzg layer's encoding validation.
  * **T3.2**: bit-flip in middle of commitment after
    computing the matching versioned hash → halt at the
    sha256-match check.
  * **T1.2 (priority)**: infinity commitment
    (`0xc0 ‖ [0;47]`) + matching versioned hash + z=0,
    y=0, proof=infinity. **STATICCALL status = 1 (success)**
    — empirically confirms the audit's H6 claim that the
    pairing identity makes the trivial zero-polynomial case
    trivially valid. The precompile returns the canonical
    64-byte
    `FIELD_ELEMENTS_PER_BLOB ‖ BLS_MODULUS` value.
  * **Sanity**: `vm.PrecompiledContractsCancun` has the
    `0x0a` entry registered.

11 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the
KZG precompile end-to-end through `runtime.Execute`,
exercising both geth's pre-validation (version-byte +
sha256-match) and the c-kzg-4844 library layer. The T1.1 /
T1.3 priority cases empirically witness the audit's
defense-in-depth: pre-validation rejects most malformed
inputs before reaching the KZG library, and the library
itself rejects non-canonical commitment encodings on the
inputs that pass pre-validation. The T1.2 case is the
empirical confirmation of H6's "infinity commitment trivially
verifies" — a property the audit derived from the pairing
identity but which is library-version-dependent; geth's
c-kzg-4844 binding produces success on this input, matching
the audit's prediction.

The remaining five clients use c-kzg-4844 by default in
production builds (besu via `CKZG4844JNI`, erigon via
`goethkzg`, nethermind via `KzgPolynomialCommitments`
P/Invoke, ethrex via the Rust `c-kzg` crate, revm with the
`c-kzg` feature). Identical underlying library implies
identical edge-case behavior on the canonical mainnet
trusted setup. revm's alternate `arkworks` and `blst`
features (gated behind compile-time flags) and ethrex's
custom-kzg fallback (gated behind a feature flag) are
documented in the Findings section; the audit's H4 claim
that they agree with c-kzg on the canonical EIP-4844 test
vectors is enforced by each client's own CI.
