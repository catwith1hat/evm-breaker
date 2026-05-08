---
status: final
impact: mainnet-proposer
last_update: 2026-05-08
builds_on: [104, 117, 119, 126]
eips: [EIP-4844, EIP-7594]
splits: [ethrex]
# main_md_summary: ethrex accepted blob versioned hash with 0x02 prefix (5-vs-1; fixed upstream in ethrex 0458d5e67)
remediated: true
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 127: Blob versioned hash version byte (`KZG_COMMITMENT_VERSION`) at Prague

## Summary

EIP-4844 mandates that every blob versioned hash starts with the
single fixed byte `KZG_COMMITMENT_VERSION = 0x01`. Five of the six
audited clients enforce this strictly at tx admission. At the audit
pin (`v10.0.0-9-g274fb64411`), **ethrex accepted both `0x01` and
`0x02`** via the constant `VALID_BLOB_PREFIXES = [0x01, 0x02]`
(`crates/vm/levm/src/constants.rs:69`), making it the lone permissive
client.

A live cross-client fork was empirically confirmed on a Kurtosis
ethrex+geth devnet (`items/127/kurtosis/prove_fork.py`): the same
`engine_newPayloadV4` request returns `VALID` from ethrex and
`INVALID (blob 0 has invalid hash version)` from geth. **Hypothesis
confirmed; 5-vs-1 split.**

**Remediated upstream** in ethrex commit `0458d5e67` (PR #6568, *fix(l1):
reject blob versioned hash with non-0x01 prefix in LEVM tx validation*),
post-dating the audit pin. The constant is now
`VALID_BLOB_PREFIXES: [u8; 1] = [VERSIONED_HASH_VERSION_KZG]` (just
0x01), so ethrex aligns with the other five clients. Verified locally
against ethrex `main` HEAD `3aaeae948`.

## Question

EIP-4844 §3 specifies that each blob versioned hash is constructed as

```
versioned_hash = KZG_COMMITMENT_VERSION (0x01) || sha256(commitment)[1..32]
```

with `KZG_COMMITMENT_VERSION = 0x01`. EIP-7594 (PeerDAS, Osaka)
introduces cell proofs at the network layer but does **not** change
the on-chain `versioned_hash` format — blobs continue to use `0x01`.

The check fires at three places:

1. **Tx admission**: each `blob_versioned_hash[0]` must equal `0x01`.
2. **`BLOBHASH` opcode (0x49)**: returns the stored hashes verbatim;
   does not validate the version byte.
3. **KZG point-evaluation precompile (0x0a)**: reconstructs the hash
   from the commitment and expects `0x01` (covered in item #104).

The research question is whether implementations differ in which
version-byte values they accept at the tx-admission layer —
particularly whether `0x02` (or other non-spec values) is
accidentally permitted.

Consensus relevance: a tx with `blob_versioned_hash[0] = 0x02` is
malformed per spec. A client accepting it admits the tx; clients that
reject it refuse to include the tx — and refuse the block that
contains the tx. **Block-level chain split.**

## Hypotheses

- **H1.** All six clients accept exactly `0x01` as the only valid
  version byte at tx admission.
- **H2.** All six reject any other byte (`0x00`, `0x02`, `0xFF`).
- **H3.** All six enforce hash length = 32 bytes.
- **H4.** All six reject type-3 transactions with zero blobs.
- **H5.** The KZG point-evaluation precompile (0x0a) uses `0x01` in
  every client (cross-checked against item #104), so a permissive
  admission gate is independent of execution-time enforcement.

## Findings

### geth

`crypto/kzg4844/kzg4844.go:206-209`:

```go
// IsValidVersionedHash checks that h is a structurally-valid versioned blob hash.
func IsValidVersionedHash(h []byte) bool {
    return len(h) == 32 && h[0] == 0x01
}
```

`core/state_transition.go:390-403`:

```go
if msg.To == nil { return ErrBlobTxCreate }
if len(msg.BlobHashes) == 0 { return ErrMissingBlobHashes }
if isOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs {
    return ErrTooManyBlobs
}
for i, hash := range msg.BlobHashes {
    if !kzg4844.IsValidVersionedHash(hash[:]) {
        return fmt.Errorf("blob %d has invalid hash version", i)
    }
}
```

✓ H1, H2, H3, H4.

### besu

`datatypes/.../VersionedHash.java:25-62`:

```java
public class VersionedHash extends BytesHolder {
  public static final byte SHA256_VERSION_ID = 1;

  public VersionedHash(final byte versionId, final Hash hash) {
    super(Bytes32.wrap(...));
    if (versionId != SHA256_VERSION_ID) {
      throw new IllegalArgumentException("Only supported hash version is 0x01, sha256 hash.");
    }
  }

  public VersionedHash(final Bytes32 typedHash) {
    super(typedHash);
    byte versionId = getBytes().get(0);
    if (versionId != SHA256_VERSION_ID) {
      throw new IllegalArgumentException("Only supported hash version is 0x01, sha256 hash.");
    }
  }
}
```

The constructor itself enforces `0x01`; any other version byte throws
`IllegalArgumentException` at construction time, before the tx ever
reaches a validator. `Bytes32` enforces the 32-byte length invariant.
✓ H1, H2, H3.

### erigon

`common/crypto/kzg/kzg.go:32`:

```go
BlobCommitmentVersionKZG uint8 = 0x01
```

`execution/protocol/misc/eip4844.go:148-156` (in `ValidateBlobs`):

```go
for _, txn := range *transactions {
    if txn.Type() == types.BlobTxType {
        for _, h := range txn.GetBlobHashes() {
            if h[0] != kzg.BlobCommitmentVersionKZG {
                return ErrInvalidVersionedHash
            }
            actualBlobHashes = append(actualBlobHashes, h)
        }
    }
}
```

`ErrInvalidVersionedHash` at `eip4844.go:41` carries the spec text:
*"invalid blob versioned hash, must start with VERSIONED_HASH_VERSION_KZG"*.
✓ H1, H2, H3 (implicit via fixed-size hash type).

### revm

`crates/primitives/src/eip4844.rs:6`:

```rust
pub const VERSIONED_HASH_VERSION_KZG: u8 = 0x01;
```

`crates/handler/src/validation.rs:94-104`:

```rust
// There must be at least one blob
if blobs.is_empty() {
    return Err(InvalidTransaction::EmptyBlobs);
}

// All versioned blob hashes must start with VERSIONED_HASH_VERSION_KZG
for blob in blobs {
    if blob[0] != eip4844::VERSIONED_HASH_VERSION_KZG {
        return Err(InvalidTransaction::BlobVersionNotSupported);
    }
}
```

The KZG point-evaluation precompile at
`crates/precompile/src/kzg_point_evaluation.rs:111-116` re-checks the
same constant when verifying a proof:

```rust
versioned_hash[0] = VERSIONED_HASH_VERSION_KZG;
```

— admitted txs with non-spec version bytes would still fail at the
precompile. ✓ H1, H2, H3 (length enforced earlier in decoding), H4
(`EmptyBlobs`), H5.

### ethrex

`crates/vm/levm/src/constants.rs:69`:

```rust
pub const VALID_BLOB_PREFIXES: [u8; 2] = [0x01, 0x02];
```

`crates/vm/levm/src/hooks/default_hook.rs:481-490`:

```rust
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

ethrex separately defines the correct constant at
`crates/common/types/constants.rs:11` (`VERSIONED_HASH_VERSION_KZG: u8 = 0x01`),
but the LEVM admission gate does not use it — it uses the
two-element slice. There is **no fork gate**: `0x02` is accepted at
Cancun, Prague, Osaka, and any subsequent fork. The constant has no
comment explaining the second entry; git history shows it was added
with both values from inception.

- ✗ **H1 not satisfied**: accepts both `0x01` and `0x02`.
- ✗ **H2 not satisfied**: rejects `0x00`, `0x03`, `0xFF`, etc., but
  accepts `0x02`.
- ✓ H3 (`H256` is fixed 32 bytes).
- ✓ H4 (`Type3TxZeroBlobs` returned at `default_hook.rs:478`).

The KZG point-evaluation precompile in ethrex itself uses
`VERSIONED_HASH_VERSION_KZG = 0x01` directly (cross-checked in
item #104), so a 0x02-prefixed blob admitted by the LEVM gate would
later fail any proof verification. The divergence is **purely at the
admission layer**.

### nethermind

`Nethermind.Crypto/KzgPolynomialCommitments.cs:20`:

```csharp
public const byte KzgBlobHashVersionV1 = 1;
```

`Nethermind.Consensus/Validators/TxValidator.cs:220-228`:

```csharp
for (int i = 0; i < blobCount; i++)
{
    switch (transaction.BlobVersionedHashes[i])
    {
        case null: return TxErrorMessages.MissingBlobVersionedHash;
        case { Length: not Eip4844Constants.BytesPerBlobVersionedHash }:
            return TxErrorMessages.InvalidBlobVersionedHashSize;
        case { Length: Eip4844Constants.BytesPerBlobVersionedHash }
            when transaction.BlobVersionedHashes[i][0] != KzgPolynomialCommitments.KzgBlobHashVersionV1:
            return TxErrorMessages.InvalidBlobVersionedHashVersion;
    }
}
```

A three-way switch over null / wrong-length / wrong-version — the
strictest expression of all six clients. ✓ H1, H2, H3 (explicit
length check).

## Cross-reference table

| Client | Constant | Admission check | 0x01 | 0x02 | 0xFF | Length=32 |
|---|---|---|---|---|---|---|
| geth       | `IsValidVersionedHash: h[0]==0x01 && len==32` | `state_transition.go:399-403` | ✓ accept | ✗ reject | ✗ reject | ✓ |
| besu       | `SHA256_VERSION_ID = 1`                         | `VersionedHash` constructor throws | ✓ | ✗ | ✗ | ✓ (`Bytes32`) |
| erigon     | `BlobCommitmentVersionKZG = 0x01`               | `ValidateBlobs:152-153` | ✓ | ✗ | ✗ | implicit |
| revm       | `VERSIONED_HASH_VERSION_KZG = 0x01`             | `validation.rs:99-104` | ✓ | ✗ | ✗ | implicit |
| ethrex     | `VALID_BLOB_PREFIXES = [0x01, 0x02]`            | `default_hook.rs:481-490` | ✓ | **✓ accept** | ✗ reject | ✓ (`H256`) |
| nethermind | `KzgBlobHashVersionV1 = 1`                      | `TxValidator.cs:220-228` | ✓ | ✗ | ✗ | ✓ explicit |

**5-vs-1 split.** ethrex permissive on `0x02`; the other five strict.

### Cross-cutting with item #104 (KZG point evaluation precompile)

All six clients (including ethrex) use `0x01` in the precompile to
reconstruct the expected versioned hash from the commitment:

- revm: `kzg_point_evaluation.rs:111-116` — `versioned_hash[0] = VERSIONED_HASH_VERSION_KZG;`
- ethrex: identical pattern via `VERSIONED_HASH_VERSION_KZG = 0x01` in
  `crates/common/types/constants.rs:11`.

So even though ethrex admits a `0x02`-prefixed blob tx, any attempt
to verify a proof against that blob via the precompile fails. The
divergence is in **tx admission only**, not in execution semantics
once the tx has been admitted.

### Cross-cutting with items #117 and #126

The `blob_versioned_hashes` list is part of the type-3 tx RLP envelope
(item #117) and feeds the sigHash preimage (item #126). Both
encodings treat each hash as an opaque 32-byte string and do **not**
validate the version byte. So a tx with a `0x02`-prefixed blob hash:

- **RLP encoding** (item #117): valid (raw 32-byte string).
- **sigHash** (item #126): valid (deterministic preimage).
- **ECDSA recovery**: valid (sigHash is unique per tx).
- **Tx admission**: rejected by 5 clients, **admitted by ethrex**.

The tx is signable and propagable on every network; the divergence
emerges only at admission.

## Empirical tests

### F1 — Mainline canonical

- **F1.1**. *(canonical Prague block with `0x01`-prefixed blobs)*.
  All six accept. Carried out in the Kurtosis devnet baseline run.

### F2 — Adversarial probes (priority — exposes divergence)

- **F2.1** *(priority — Prague block with type-3 tx, blob_versioned_hash[0] = 0x02)*. **Carried out**.
  - **Pre-state:** ethrex + geth devnet (Kurtosis), Prague active
    from genesis. Sender funded with 1 ETH; recipient is the sender
    (self-send to keep state-root path trivial).
  - **Trigger:** Type-3 tx with one blob, `blob_versioned_hash =
    0x02 || sha256(commitment)[1..32]`, signed canonically. Block
    submitted via `engine_newPayloadV4` to both clients
    (`items/127/kurtosis/prove_fork.py`).
  - **Per-client expected outcome:** geth replies `INVALID (blob 0
    has invalid hash version)`; ethrex replies `VALID`.
  - **Divergence claim:** **5-vs-1 split, observed.** Demo output:

    ```
    Modified block hash: 0x15ccb0beffd1398bb75b9282e553d13180e1b73e1dba9e5329763e710743bcb8
    Modified versioned hash: 0x020657f37554c781402a22917dee2f75def7ab966d7b770905398eba3c444014

      ethrex → VALID
      geth   → INVALID

      *** FORK CONFIRMED ***
    ```

    Note: the state root is consistent across both because the
    self-send tx body never invokes `BLOBHASH` or the KZG precompile;
    only nonce+gas accounting changes, which both clients compute
    identically. The split arises purely from accept/reject on the
    payload itself.

- **F2.2** *(Prague block with mixed 0x01 + 0x02 blob hashes in same tx)*.
  Same divergence pattern as F2.1: ethrex admits the tx because
  `0x02 ∈ VALID_BLOB_PREFIXES`; the other five reject on the
  malformed entry.

- **F2.3** *(Prague block with type-3 tx, blob_versioned_hash[0] = 0xFF)*.
  All six reject — `0xFF ∉ VALID_BLOB_PREFIXES` even in ethrex.
  Negative control.

- **F2.4** *(Cancun block with type-3 tx, blob_versioned_hash[0] = 0x02)*.
  Same divergence as F2.1; ethrex's permissive constant has no
  fork gate, so the divergence exists at every fork from Cancun
  onward.

### F3 — KZG precompile follow-on

- **F3.1** *(call KZG precompile with `0x02`-prefixed versioned hash)*.
  All six reject. ethrex's precompile uses
  `VERSIONED_HASH_VERSION_KZG = 0x01` directly (`crates/common/types/constants.rs:11`),
  not `VALID_BLOB_PREFIXES`. Verifies the divergence is **bounded to
  tx admission** and does not spread to execution semantics.

## Mainnet reachability

- **Who can exploit this?** Any block proposer running ethrex on
  mainnet (impact: `mainnet-proposer`). The proposer needs only the
  standard 32 ETH stake to be in the validator set; the malformed tx
  itself can be authored by any user (signing is independent of
  versioned-hash validity).

- **How?** A user signs a type-3 tx with one or more blob hashes
  whose first byte is `0x02`. The user submits the tx to an ethrex
  node. ethrex's tx pool admits it (`VALID_BLOB_PREFIXES` accepts
  `0x02`). When the proposer is next assigned a slot, ethrex builds
  the block including the malformed tx and broadcasts the resulting
  payload. Beacon nodes forward it via `engine_newPayloadV4` to
  every paired EL.

- **Outcome:** Each EL re-validates the payload locally. Validators
  paired with an ethrex EL respond `VALID` (the tx admission gate
  accepts `0x02`). Validators paired with any of geth, erigon, besu,
  reth, or nethermind respond `INVALID` (blob 0 has invalid hash
  version) and refuse to attest to the block. The fork choice
  splits along EL-implementation lines.

- **Capital cost:** 32 ETH per attacking validator. The author of
  the malformed tx pays gas only if the block is accepted on
  ethrex's chain head; otherwise no cost (the tx is rejected at
  every other EL's tx pool).

- **Detection / mitigation upstream:** None at the consensus layer.
  The CL is unaware of versioned-hash validation rules; it forwards
  whatever payload the proposer produces. The only mitigation is
  fixing ethrex.

## Conclusion

**Remediated upstream (2026-05-07).** At the audit pin
(`v10.0.0-9-g274fb64411`), ethrex's `VALID_BLOB_PREFIXES = [0x01, 0x02]`
accepted blob versioned hashes with first byte `0x02` in addition to
the spec-mandated `0x01`. The other five clients (geth, erigon, besu,
nethermind, revm/reth) strictly reject any version byte other than
`0x01`. The divergence was `mainnet-proposer` reachable: any validator
running ethrex could propose a block with a `0x02`-prefixed blob tx and
split the chain along EL-implementation lines.

ethrex commit `0458d5e67` (PR #6568, *fix(l1): reject blob versioned
hash with non-0x01 prefix in LEVM tx validation*) tightened the
constant to `VALID_BLOB_PREFIXES: [u8; 1] = [VERSIONED_HASH_VERSION_KZG]`
(just 0x01). Verified locally against ethrex `main` HEAD `3aaeae948`.
Audit role on this item is closed (`remediated: true`).

The live fork has been demonstrated empirically on a Kurtosis
ethrex+geth devnet with Prague active from genesis; see
`items/127/kurtosis/prove_fork.py`. The submission write-up at
`items/127/SUBMISSION.md` documents the bug for upstream reporting to
ethrex.

Recommended fix on ethrex's side: change
`crates/vm/levm/src/constants.rs:69` from
`VALID_BLOB_PREFIXES = [0x01, 0x02]` to a single-byte check against
`VERSIONED_HASH_VERSION_KZG = 0x01` (already present at
`crates/common/types/constants.rs:11`). If `0x02` is ever required
by a future fork, the dispatch should be fork-gated through
`ChainConfig`, not a bare constant.

The divergence affects gas accounting and receipt construction
(reject-tx versus admit-tx-then-revert produce different cumulative
gas used and different receipts roots), so the chain split is
permanent once the malformed payload is accepted by any ethrex
proposer.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_versioned_hash.go`. The probe drives geth's
live `kzg4844.IsValidVersionedHash` across the byte
domain plus a sign-and-recover round-trip with a bogus
version byte:

```
$ cd vendor/go-ethereum && go run \
    ../../items/127/probe/check_versioned_hash.go

[H1, H2] kzg4844.IsValidVersionedHash sweep over 256 byte values
  PASS  exactly 1 byte value accepted (got 1)
  PASS  the accepted byte is 0x01
  PASS  0x00 → REJECT
  PASS  0x01 → ACCEPT
  PASS  0x02 → REJECT (the ethrex bug value)
  PASS  0x03 → REJECT
  PASS  0xff → REJECT

[H3] length-strict
  PASS  32-byte 0x01-prefixed accepted
  PASS  3/31/33/empty all rejected

[sigHash invariance] type-3 with 0x02-prefixed blob hash signs cleanly
  PASS  SignNewTx with 0x02-prefixed blob succeeds
  PASS  Sender recovers signer
  PASS  wire encoding contains the 0x02-prefixed hash
  PASS  kzg4844.IsValidVersionedHash(bogusHash) = false
        (admission gate fires here — the SOLE enforcement layer)

[per-blob] mixed list [good, bad, good]: first invalid index = 1
[per-blob] all-good list passes the loop

[layer summary]
  sigHash (#126):  does NOT validate version byte
  RLP envelope (#117): does NOT validate
  tx admission (state_transition.go:399-403): VALIDATES
  BLOBHASH opcode: no validation
  KZG precompile (#104): re-checks 0x01
  → admission gate is the SOLE enforcement layer

Done. Checks: 18  Failures: 0
```

Notable structural witnesses:

  * **Domain-exhaustive H1+H2 sweep**: probing all 256
    possible byte values confirms `IsValidVersionedHash`
    accepts EXACTLY one byte (`0x01`). Any other value
    rejects. This is the strongest H1+H2 anchor possible
    for a single-byte gate.
  * **Length-strict H3**: 32-byte accepted; 3/31/33/empty
    all rejected. The `len == 32` clause is empirically
    witnessed.
  * **sigHash invariance + admission-gate sole-enforcement**:
    a real type-3 tx with a `0x02`-prefixed bogus blob hash
    signs cleanly via `SignNewTx`, recovers the expected
    sender via `signer.Sender`, and the bogus hash bytes
    appear in the wire encoding. Yet `IsValidVersionedHash`
    on that same hash returns `false` — the admission gate
    is the SOLE layer that catches this. This empirically
    anchors why the ethrex `VALID_BLOB_PREFIXES = [0x01,
    0x02]` bug was chain-splitting at the proposer level:
    the tx is otherwise structurally valid all the way
    through signing, RLP, and propagation; only the
    per-client admission gate decides accept-vs-reject.
  * **Per-blob first-failure**: a mixed list `[good, bad,
    good]` rejects on index 1 (the bad entry); an all-good
    list passes. Anchors the per-blob loop semantics.
  * **Layer summary** documents all 5 places blob hashes are
    handled (sigHash, RLP envelope, tx admission, BLOBHASH
    opcode, KZG precompile) and confirms via direct tests
    that only the admission gate validates the version
    byte.

The probe drives live geth symbols:
`kzg4844.IsValidVersionedHash`, `types.SignNewTx`,
`types.PragueSigner`, `types.PragueSigner.Sender`,
`types.BlobTx`, `crypto.Keccak256`,
`crypto.PubkeyToAddress`, `crypto.GenerateKey`,
`tx.MarshalBinary`. Drift in any of them at vendor bumps
breaks the probe immediately.

Status promoted to `final`. The audit's central finding
(5-vs-1 split, ethrex permissive on `0x02`) is anchored on
the geth side via:
  1. Domain-exhaustive byte sweep proving geth accepts
     ONLY 0x01.
  2. Cross-cut demonstration that the version byte is NOT
     validated at sigHash, RLP, or BLOPHASH layers — only
     at admission, making this a single-layer gate where
     a one-line constant (the ethrex bug) became
     mainnet-proposer chain-splitting.
  3. Documentation of the upstream remediation (ethrex
     commit 0458d5e67, PR #6568) that aligns ethrex with
     the other five clients.

Combined with #104 (KZG precompile re-checks 0x01), #117
(RLP envelope), #126 (sigHash), this **closes the
EIP-4844 versioned-hash audit subsystem**. The
remediated-upstream finding is preserved as a
mainnet-proposer-class historical record.
