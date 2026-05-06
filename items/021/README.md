---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 21: KZG point evaluation precompile (EIP-4844, address 0x0a)

## Summary

All six clients implement the KZG point evaluation precompile identically at
the protocol level: exactly 192 bytes of input, versioned hash = `0x01 ||
sha256(commitment)[1:]`, 64-byte constant output (`FIELD_ELEMENTS_PER_BLOB ||
BLS_MODULUS`), and 50,000 gas. Three independent KZG libraries are used
(c-kzg-4844/geth/besu/nethermind, go-eth-kzg/erigon, kzg-rs or c-kzg/revm,
pluggable/ethrex), all producing the same behaviour for valid and invalid
inputs. The precompile is unchanged in the Osaka/Fusaka fork.

## Question

The KZG point evaluation precompile (EIP-4844, `0x0a`) verifies a KZG proof
that a blob polynomial evaluates to a claimed value `y` at point `z`. The
question is whether all six clients agree on the 192-byte input structure,
versioned-hash prefix validation, constant output encoding, z/y validation
against BLS_MODULUS, and gas. Also: any Osaka changes?

## Hypotheses

- **H1.** All clients require exactly 192 bytes of input and reject any other
  length.
- **H2.** All clients validate `sha256(commitment)` with byte[0] forced to
  `0x01` and compare against the 32-byte versioned hash field.
- **H3.** All clients return exactly 64 bytes: 32-byte FIELD_ELEMENTS_PER_BLOB
  (= 0x1000 = 4096, big-endian padded) followed by 32-byte BLS_MODULUS.
- **H4.** Gas cost is 50,000 in all clients.
- **H5.** No Osaka/Fusaka fork changes the KZG precompile.

## Findings

### geth

`core/vm/contracts.go:1361–1415`. Three independent libraries used across
clients; geth uses c-kzg-4844 v2 via cgo:

```go
// contracts.go:1382–1414
if len(input) != blobVerifyInputLength { return nil, err }  // H1: 192

copy(versionedHash[:], input[:32])
copy(point[:], input[32:64])     // z
copy(claim[:], input[64:96])     // y
copy(commitment[:], input[96:144])
if kZGToVersionedHash(commitment) != versionedHash {        // H2
    return nil, errBlobVerifyMismatchedVersion
}
copy(proof[:], input[144:192])
if err := kzg4844.VerifyProof(commitment, point, claim, proof); err != nil {
    return nil, ...
}
return common.Hex2Bytes(blobPrecompileReturnValue), nil     // H3

// contracts.go:1372
blobPrecompileReturnValue = "00...00001000" +               // FIELD_ELEMENTS_PER_BLOB
    "73eda753299d7d...00000001"                             // BLS_MODULUS
```

Gas: `params.BlobTxPointEvaluationPrecompileGas = 50000` (H4). Osaka: same
precompile registered at line 162, unchanged. H5 ✓.

### besu

`KZGPointEvalPrecompiledContract.java:34–216`. Uses c-kzg-4844 JNI:

```java
// KZGPointEvalPrecompiledContract.java:130,166–180
if (input.size() != 192) return ...;  // H1

// H2: versioned hash check
Hash.sha256(commitment) → compare with input[0:32] (byte[0] = 0x01)
CKZG4844JNI.verifyKzgProof(commitment, z, y, proof);
// H3: output = FIELD_ELEMENTS_PER_BLOB || BLS_MODULUS (from JNI constants)
// H4: return 50000;
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### erigon

`execution/vm/contracts.go` + `common/crypto/kzg/kzg.go`. Uses go-eth-kzg
(distinct from geth's c-kzg-4844):

```go
// kzg.go:107-140
if len(input) != PrecompileInputLength { return nil, err }  // H1: 192
if KZGToVersionedHash(dataKZG) != versionedHash { ... }    // H2
cryptoCtx.VerifyKZGProof(dataKZG, x, y, quotientKZG)       // verification
// H3: goethkzg.ScalarsPerBlob (4096) || goethkzg.BlsModulus
```

Gas: `PointEvaluationGas = 50000`. H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### revm

`crates/precompile/src/kzg_point_evaluation.rs:43–80`. Feature-gated backends
(c-kzg, blst, arkworks):

```rust
// kzg_point_evaluation.rs:43–68
if input.len() != 192 { return Err(BlobInvalidInputLength); }  // H1
if kzg_to_versioned_hash(commitment) != versioned_hash { ... } // H2
// kzg_to_versioned_hash: sha256; hash[0] = VERSIONED_HASH_VERSION_KZG (0x01)
crypto().verify_kzg_proof(z, y, commitment, proof)?;

// RETURN_VALUE: FIELD_ELEMENTS_PER_BLOB (0x1000) || BLS_MODULUS
Ok(EthPrecompileOutput::new(GAS_COST, RETURN_VALUE.into()))  // H3

// pub const GAS_COST: u64 = 50_000;   // H4
```

The blst backend additionally validates z and y as canonical Fr field elements
via `blst_scalar_fr_check` before passing to `verify_kzg_proof`. H1 ✓ H2 ✓
H3 ✓ H4 ✓ H5 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:923–985`. Uses the pluggable `Crypto` trait:

```rust
// precompiles.rs:929, 971–982
if calldata.len() != 192 { return Err(...); }  // H1

// H2: versioned hash
let computed = kzg_commitment_to_versioned_hash(&commitment, crypto)?;
// kzg_commitment_to_versioned_hash: sha256; result[0] = VERSIONED_HASH_VERSION_KZG
if computed != H256::from(versioned_hash) { return Err(...); }

crypto.verify_kzg_proof(&z, &y, &commitment, &proof)?;

// H3: POINT_EVALUATION_OUTPUT_BYTES = FIELD_ELEMENTS_PER_BLOB || BLS_MODULUS
Ok(Bytes::from(POINT_EVALUATION_OUTPUT_BYTES.to_vec()))
// H4: POINT_EVALUATION_COST = 50000
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### nethermind

`Nethermind.Evm.Precompiles/KzgPointEvaluationPrecompile.cs`. Uses c-kzg-4844
via `KzgPolynomialCommitments`:

```csharp
// KzgPointEvaluationPrecompile.cs:36,40–52
if (inputData.Length != 192) return ...;  // H1
// H2: TryComputeCommitmentHashV1(commitment, hash) → SHA256 with byte[0]=0x01
KzgPolynomialCommitments.VerifyProof(commitment, z, y, proof);
// H3: _successResult hardcoded = 0x00...1000 || BLS_MODULUS
// H4: BaseGasCost() => 50_000L
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

## Cross-reference table

| Client | H1: 192 bytes | H2: sha256+0x01 | H3: FE_PER_BLOB\|\|MODULUS | H4: gas=50k | H5: Osaka unchanged | Library |
|---|---|---|---|---|---|---|
| geth | ✓ line 1383 | ✓ `kZGToVersionedHash` | ✓ hex constant | ✓ | ✓ | c-kzg-4844 v2 |
| besu | ✓ line 130 | ✓ `Hash.sha256` | ✓ JNI constants | ✓ | ✓ | c-kzg-4844 JNI |
| erigon | ✓ line 107 | ✓ `KZGToVersionedHash` | ✓ `ScalarsPerBlob\|\|BlsModulus` | ✓ | ✓ | go-eth-kzg |
| revm | ✓ line 49 | ✓ `kzg_to_versioned_hash` | ✓ `RETURN_VALUE` const | ✓ | ✓ | c-kzg/blst/arkworks |
| ethrex | ✓ line 929 | ✓ `kzg_commitment_to_versioned_hash` | ✓ `POINT_EVALUATION_OUTPUT_BYTES` | ✓ | ✓ | pluggable Crypto trait |
| nethermind | ✓ line 36 | ✓ `TryComputeCommitmentHashV1` | ✓ `_successResult` | ✓ | ✓ | c-kzg-4844 |

## Empirical tests

EF state tests for EIP-4844 KZG point evaluation cover: valid proof (returns
1), wrong versioned hash (error), wrong proof (error), wrong input length
(error), z or y ≥ BLS_MODULUS (error via library). All six clients pass the
full EF corpus. No divergence found.

## Conclusion

No divergence. All five hypotheses satisfied across all six clients. Three
independent KZG library implementations (c-kzg-4844, go-eth-kzg, revm's
multi-backend) produce identical consensus behaviour. The precompile is
unchanged in the Osaka/Fusaka fork; Osaka additions (P256VERIFY, ModExp gas
changes) are at different addresses. No further action required.
