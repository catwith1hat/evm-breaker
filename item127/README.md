# Item #127 — Blob versioned hash version byte (`KZG_COMMITMENT_VERSION`) at Prague

**Status:** **dormant-divergence-on-malformed-tx; 5-vs-1 strictness split** — audited 2026-05-02. **Hypothesis confirmed.**

**Builds on:** items #117 (transaction trie RLP), #119 / #126
(sigHash). **Prague-active.** **Direct tx admission impact.**

## Question

Per EIP-4844, each blob versioned hash is constructed as:

```
versioned_hash = KZG_COMMITMENT_VERSION (0x01) || sha256(commitment)[1..32]
```

Where `KZG_COMMITMENT_VERSION = 0x01`. The first byte must be exactly
`0x01`. EIP-7594 (PeerDAS, Osaka) introduces cell proofs but does NOT
change the on-chain `versioned_hash` format — still 0x01.

The check fires:
1. At tx admission: each `blob_versioned_hash[0]` must equal 0x01.
2. At BLOBHASH opcode execution: surfaces the stored hashes as-is.
3. At KZG point evaluation precompile (0x0a): reconstructs hash from
   commitment, expects 0x01.

The S27 hypothesis: *Implementations may differ in which version
byte values are accepted — particularly whether 0x02 (or other future
values) is accidentally permitted.*

**Consensus relevance**: a tx with `blob_versioned_hash[0] = 0x02` is
malformed per spec. A client accepting it would execute the tx and
compute a different state root than strict clients.

## Hypotheses

- **H1.** All six accept exactly `0x01` as the only valid version byte.
- **H2.** All six reject 0x00, 0x02, 0xFF as version bytes.
- **H3.** All six enforce hash length = 32 bytes.
- **H4.** All six enforce that type-3 tx has at least 1 blob.

## Findings

H1 satisfied by 5 of 6 clients. **H2 partially satisfied (5/6
strict).** H3, H4 satisfied uniformly.

**Hypothesis CONFIRMED for ethrex**: ethrex's `VALID_BLOB_PREFIXES =
[0x01, 0x02]` accepts both 0x01 AND 0x02 — divergent from spec.

### geth (`crypto/kzg4844/kzg4844.go:188-191` +
`core/state_transition.go:398-402`)

```go
// IsValidVersionedHash checks that h is a structurally-valid versioned blob hash.
func IsValidVersionedHash(h []byte) bool {
    return len(h) == 32 && h[0] == 0x01
}

// state_transition.go:
for i, hash := range msg.BlobHashes {
    if !kzg4844.IsValidVersionedHash(hash[:]) {
        return fmt.Errorf("blob %d has invalid hash version", i)
    }
}
```

- ✓ H1 (only 0x01).
- ✓ H2 (rejects 0x02 and any other).
- ✓ H3 (length = 32).
- ✓ H4: line 392-394 `if len(msg.BlobHashes) == 0 { return ErrMissingBlobHashes }`.

### erigon (`execution/protocol/misc/eip4844.go:152` +
`common/crypto/kzg/kzg.go:32`)

```go
// kzg.go:
BlobCommitmentVersionKZG uint8 = 0x01

// eip4844.go ValidateBlobs:
for _, h := range txn.GetBlobHashes() {
    if h[0] != kzg.BlobCommitmentVersionKZG {
        return ErrInvalidVersionedHash
    }
    actualBlobHashes = append(actualBlobHashes, h)
}
```

- ✓ H1 (only 0x01).
- ✓ H2 (rejects all other).
- ✓ H3 (implicit via fixed-size hash type).

### besu (`datatypes/.../VersionedHash.java:25-62`)

```java
public class VersionedHash extends BytesHolder {
    public static final byte SHA256_VERSION_ID = 1;

    public VersionedHash(final Bytes32 typedHash) {
        super(typedHash);
        byte versionId = getBytes().get(0);
        if (versionId != SHA256_VERSION_ID) {
            throw new IllegalArgumentException("Only supported hash version is 0x01, sha256 hash.");
        }
    }
}
```

- ✓ H1 (only 0x01 = SHA256_VERSION_ID).
- ✓ H2 (any other throws on construction).
- ✓ H3 (Bytes32 = exactly 32 bytes).

### nethermind (`Nethermind.Crypto/KzgPolynomialCommitments.cs:20` +
`Nethermind.Consensus/Validators/TxValidator.cs:226`)

```csharp
// KzgPolynomialCommitments.cs:
public const byte KzgBlobHashVersionV1 = 1;

// TxValidator.cs:226:
case { Length: Eip4844Constants.BytesPerBlobVersionedHash } when transaction.BlobVersionedHashes[i][0] != KzgPolynomialCommitments.KzgBlobHashVersionV1:
    return TxErrorMessages.InvalidBlobVersionedHashVersion;
```

- ✓ H1 (only 0x01).
- ✓ H2 (rejects all other).
- ✓ H3 (length check).

### ethrex (`crates/vm/levm/src/constants.rs:69` +
`crates/vm/levm/src/hooks/default_hook.rs:481-490`)

```rust
// constants.rs:
pub const VALID_BLOB_PREFIXES: [u8; 2] = [0x01, 0x02];

// default_hook.rs:
// (13) TYPE_3_TX_INVALID_BLOB_VERSIONED_HASH
for blob_hash in blob_hashes {
    let blob_hash = blob_hash.as_bytes();
    if blob_hash
        .first()
        .is_some_and(|first_byte| !VALID_BLOB_PREFIXES.contains(first_byte))
    {
        return Err(TxValidationError::Type3TxInvalidBlobVersionedHash.into());
    }
}
```

- ✗ **H1 NOT satisfied**: accepts 0x01 AND 0x02.
- ✗ **H2 NOT satisfied**: rejects 0x00, 0x03, 0xFF, etc., but
  ACCEPTS 0x02.
- ✓ H3 (32-byte fixed hash type).

The constant `VALID_BLOB_PREFIXES = [0x01, 0x02]` has no comment
explaining the 0x02 entry. Git history shows the constant was added
with both values from inception.

There is **no fork gate**: 0x02 is accepted at Cancun, Prague,
Osaka, and any future fork. This is a divergence from spec at all
forks.

**Possible justifications** (none documented):
- Pre-emptive support for a future EIP introducing version 0x02.
  But EIP-7594 (PeerDAS, Osaka) does NOT change the on-chain
  versioned_hash format — only network-layer cell proofs.
- L2 extension: ethrex has L2-specific tx types (FeeToken,
  PrivilegedL2). But `VALID_BLOB_PREFIXES` is in the EVM crate
  (levm), not L2-specific.
- Test infrastructure: tests might inject 0x02 hashes. But the
  constant is in production code, not test code.

### revm/reth (`crates/handler/src/validation.rs:99-104` +
`crates/primitives/src/eip4844.rs:6`)

```rust
pub const VERSIONED_HASH_VERSION_KZG: u8 = 0x01;

// validation.rs:
// All versioned blob hashes must start with VERSIONED_HASH_VERSION_KZG
for blob in blobs {
    if blob[0] != eip4844::VERSIONED_HASH_VERSION_KZG {
        return Err(InvalidTransaction::BlobVersionNotSupported);
    }
}
```

- ✓ H1 (only 0x01).
- ✓ H2 (rejects all other).

## Cross-reference table

| Client | Constant | Check | 0x01 | 0x02 | 0xFF |
|---|---|---|---|---|---|
| revm/reth | `VERSIONED_HASH_VERSION_KZG = 0x01` | `blob[0] != 0x01 → reject` | ✓ accept | ✗ reject | ✗ reject |
| geth | `IsValidVersionedHash: h[0] == 0x01` | `!IsValid → reject` | ✓ | ✗ | ✗ |
| erigon | `BlobCommitmentVersionKZG = 0x01` | `h[0] != Version → reject` | ✓ | ✗ | ✗ |
| besu | `SHA256_VERSION_ID = 1` | `versionId != 1 → throw` | ✓ | ✗ | ✗ |
| nethermind | `KzgBlobHashVersionV1 = 1` | `[0] != 1 → reject` | ✓ | ✗ | ✗ |
| ethrex | `VALID_BLOB_PREFIXES = [0x01, 0x02]` | `[0] not in {0x01, 0x02} → reject` | ✓ | **✓ accept** | ✗ reject |

**5-vs-1 split**: ethrex permissive on 0x02; all five others strict.

## Reachability and impact

In production via the canonical CL → EL flow:
- CLs always produce `0x01`-prefixed versioned hashes (using the
  c-kzg-4844 library which hardcodes the version).
- → No divergence on canonical mainnet flow.

**Active scenario (any user with 32 ETH as a validator):**

An adversary who controls a validator can submit a block with a
type-3 tx whose `blob_versioned_hash[0] = 0x02`. The approach:

1. Build a type-3 tx with the malformed versioned hash and re-sign it
   with the sender's private key (so ecrecover returns the correct
   sender address).
2. Submit the block via `engine_newPayloadV4` to ethrex and geth.
3. ethrex: `VALID_BLOB_PREFIXES = [0x01, 0x02]` → tx admitted → block
   accepted.
4. geth: `blob 0 has invalid hash version` → block rejected.

**Kurtosis live demo** (item127-fork enclave, ethrex + geth devnet):

```
Modified block hash: 0x15ccb0beffd1398bb75b9282e553d13180e1b73e1dba9e5329763e710743bcb8
Modified versioned hash: 0x020657f37554c781402a22917dee2f75def7ab966d7b770905398eba3c444014

  ethrex → VALID
  geth   → INVALID

  *** FORK CONFIRMED ***
```

See `item127/kurtosis/prove_fork.py` for the full demonstration.

**The stateRoot is consistent** because for a simple self-send blob tx, the
execution result (nonce increment, gas deduction) does not depend on the
versioned hash value — only the BLOBHASH opcode accesses these hashes, and
our tx does not invoke it. So the stateRoot computed by ethrex for the
0x01-version equals the stateRoot it would compute for the 0x02-version.

**Synthetic / adversarial scenarios** (reachability Active for proposers with 32 ETH):

1. **Prague block with type-3 tx whose blob_versioned_hash[0] = 0x02**:
   - Strict (geth, erigon, besu, nethermind, reth): reject the tx →
     reject the block (since the tx is not executable).
   - Permissive (ethrex): accept the tx, attempt to execute it.
     The KZG point evaluation precompile (0x0a) would later fail to
     reconstruct a valid commitment, causing the tx to revert. But
     the tx itself is admitted.
   - **5-vs-1 split**. The tx execution would have different gas
     consumption (revert vs not-admitted) → different cumulative gas
     used → different receipts root → different state root.

2. **BLOBHASH opcode with index >= len(blob_versioned_hashes)**:
   per spec, returns 0. All six implement this. Not affected by this
   audit.

3. **Mixed blob versions in same tx**: e.g., two blobs with 0x01
   and one with 0x02.
   - Strict clients: reject on the 0x02 blob.
   - ethrex: accept all three; tx executes normally.

## Cross-cutting with #117 / #126

The blob_versioned_hash list is part of the type-3 tx RLP envelope
(per #117) and sigHash (per #126). The encoding/sigHash treat each
hash as an opaque 32-byte string — they don't validate the version
byte. The validation happens at tx admission (state transition) per
this audit.

So a tx with 0x02-prefixed blob hash:
- **RLP encoding** (#117): valid (raw 32-byte string).
- **sigHash** (#126): valid (same RLP encoding feeds the keccak).
- **ECDSA recovery**: valid (sigHash is unique per tx).
- **Tx admission**: REJECTED by 5 clients, ACCEPTED by ethrex.

This means the tx can be successfully signed and broadcast on any
network; the divergence emerges at the validation step.

## Cross-cutting with KZG point evaluation precompile (0x0a)

The KZG point evaluation precompile takes a versioned hash as input.
All six clients including ethrex check `versioned_hash[0] == 0x01`
in the precompile (per item #104 audit and revm `kzg_point_evaluation.rs:111`).

So even if ethrex admits a 0x02-prefixed blob tx, attempts to
verify proofs against that blob via the point evaluation precompile
would fail.

The divergence is in tx admission ONLY, not in execution semantics.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block with 0x01-prefixed blobs).** All
  six accept.

### T2 — Adversarial probes (priority — exposes divergence)

- **T2.1 (priority — Prague block with type-3 tx, blob_versioned_hash[0] = 0x02).**
  - **5 clients (revm/reth, geth, erigon, besu, nethermind)**:
    reject the tx → reject the block.
  - **ethrex**: accept the tx, execute it (likely reverts at KZG
    precompile but tx is admitted with full gas charge).
  - **5-vs-1 split.** Reachability D.

- **T2.2 (Prague block with mixed 0x01 + 0x02 blob hashes in same
  tx).** Same divergence pattern as T2.1.

- **T2.3 (Prague block with type-3 tx, blob_versioned_hash[0] =
  0xFF).** All six reject (ethrex's `VALID_BLOB_PREFIXES` doesn't
  include 0xFF). Negative control.

- **T2.4 (Cancun block with type-3 tx, blob_versioned_hash[0] =
  0x02).** Same as T2.1 but at Cancun (out of Prague scope but
  same divergence class).

### T3 — KZG precompile follow-on

- **T3.1 (priority — call KZG precompile with 0x02-prefixed
  versioned hash).** All six reject (ethrex's precompile uses
  `VERSIONED_HASH_VERSION_KZG = 0x01` directly, not VALID_BLOB_PREFIXES).
  Verifies the divergence is at tx admission only.

## Adjacent consensus-critical paths flagged

1. **EIP-7594 (PeerDAS, Osaka) cell proofs** — introduces new
   network-layer format but does NOT change on-chain
   `versioned_hash`. Worth verifying ethrex's 0x02 acceptance is
   removed at Osaka activation OR that EIP-7594 explicitly mandates
   0x01 still.

2. **Type-3 tx without blob hashes** — per spec, type-3 must have
   ≥1 blob. Verified across all six (geth `ErrMissingBlobHashes`,
   etc.). Not part of this divergence.

3. **`BLOBHASH` opcode (0x49)** — surfaces hashes from the
   `blob_versioned_hashes` list. Doesn't validate version byte.
   Not affected by this divergence.

## Priority fuzz targets

1. **T2.1 (Prague block with 0x02 blob hash)** — exposes the 5-vs-1
   split. Reachability D.

2. **T3.1 (KZG precompile with 0x02 hash)** — verifies divergence
   bounds (admission only, not precompile semantics).

3. **T2.4 (Cancun block with 0x02 hash)** — verifies the divergence
   exists at all forks where ethrex's `VALID_BLOB_PREFIXES` is
   reachable.

## Conclusion

**Active divergence found.** ethrex's `VALID_BLOB_PREFIXES = [0x01,
0x02]` accepts blob_versioned_hash with first byte 0x02 in addition
to the spec-mandated 0x01. The other five clients (revm/reth, geth,
erigon, besu, nethermind) strictly reject any version byte other
than 0x01.

The divergence is **Active** — a validator with 32 ETH can propose a
block containing a type-3 tx with a 0x02-prefixed versioned hash.
ethrex accepts the block; all other clients reject it → chain split.

The live fork was demonstrated on a Kurtosis devnet (ethrex + geth,
Prague from genesis). See `item127/kurtosis/prove_fork.py`. Result:
ethrex returns `VALID`, geth returns `INVALID (blob 0 has invalid
hash version)` for the same engine_newPayloadV4 call.

**The divergence is at the tx admission layer ONLY**. The KZG point
evaluation precompile across all six (including ethrex) rejects
non-0x01 versioned hashes, so the blob's actual usage post-admission
also fails. The divergence affects gas accounting and receipt
construction (revert vs not-admitted produce different receipts).

**Recommendation**: ethrex should restrict `VALID_BLOB_PREFIXES` to
`[0x01]` to match the canonical strict behavior. If 0x02 is intended
for a future fork, the constant should be made fork-aware via the
ChainConfig fork dispatch pattern.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap at Prague** — proposer-side.
2. **secp256k1 curve-arithmetic edge cases**.
3. **Block size limit at Osaka** (out of Prague scope).
4. **Legacy tx sigHash with EIP-155**.
5. **EIP-7594 cell proofs at Osaka** (post-Prague).

## Recommendations (out of scope)

1. **ethrex defensive update**: change `VALID_BLOB_PREFIXES = [0x01,
   0x02]` to `VALID_BLOB_PREFIXES = [0x01]` OR add a fork-gate that
   only accepts 0x02 at the future fork (if any) that introduces it.
   Currently no spec mandates 0x02.

2. **EF state-test coverage**: add T2.1 (0x02 blob hash) as a
   negative regression test. The current test suite likely doesn't
   cover this case since canonical flow produces 0x01 only.

3. **Spec clarification (EIP-4844)**: the spec is already explicit
   that `KZG_COMMITMENT_VERSION = 0x01` and all blob hashes use this
   version. No clarification needed.

4. **Cross-client invalid-prefix fuzzer**: deploy T2.1, T2.2, T2.3
   as ongoing regression tests to catch any future client adding
   permissive version bytes.
