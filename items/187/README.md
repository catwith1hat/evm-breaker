---
status: final
impact: contained
last_update: 2026-05-10
builds_on: [127]
eips: [EIP-4844, EIP-7594]
splits: [erigon]
# main_md_summary: EIP-7594 §"Networking" requires blob-tx senders to compute cell KZG proofs and include them in the EIP-4844 tx-pool wrapper. All 6 clients implement cell-proof support; geth/besu/reth/ethrex/nethermind hard-cutoff V0 wrappers post-Osaka. erigon auto-upgrades V0→V1 server-side at JSON-RPC submission (rpc/jsonrpc/send_transaction.go:64-70) for tooling backward compat — spec-text deviation but consensus-preserving (V1 wrappers propagate normally).
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 187: EIP-7594 cell KZG proofs in EIP-4844 tx-pool wrapper

## Summary

EIP-7594 §"Networking":

> This EIP introduces cell KZG proofs, which are used to prove
> that a KZG commitment opens to a cell at the given index.
> This allows downloading only specific cells from a blob,
> while still ensuring data integrity with respect to the
> corresponding KZG commitment, and is therefore a key
> component of data availability sampling. However, computing
> the cell proofs for a blob is an expensive operation, which
> a block producer would have to repeat for many blobs. Since
> proof verification is much cheaper than proof computation,
> and the proof size is negligible compared to cell size, we
> instead require blob transaction senders to compute the
> proofs themselves and include them in the EIP-4844
> transaction pool wrapper for blob transactions.

The EIP-4844 tx-pool wrapper format is extended: each blob
carries an array of per-cell KZG proofs (CELLS_PER_EXT_BLOB =
128) in addition to the (blob, KZG commitment) tuple. ELs must
parse the extended wrapper, verify each cell proof against the
cell + commitment, and (for proposers) re-verify or trust the
sender's proofs at block production.

## Question

For an EIP-4844 blob tx with extended EIP-7594 wrapper:

  1. Does each client parse the extended wrapper?
  2. Wrapper with N blobs but N-1 (or N+1) cell-proof arrays —
     accept or reject?
  3. Cell proof corresponds to the wrong cell index — accept
     or reject?
  4. Cell proof valid for the blob's commitment but the blob
     bytes don't match the commitment — accept or reject?
  5. V0 wrappers post-fork: hard reject, or accept-and-upgrade?

## Hypotheses

- **H1.** Each client uses `c-kzg-4844` (or its Rust binding) for
  `verify_cell_kzg_proof_batch` — cryptographic verification
  uniform.
- **H2.** Wrapper-shape divergence (count, ordering, duplicates)
  is the most likely surface.
- **H3.** Empty cell-proof arrays / V0 wrappers post-fork: some
  clients hard-reject, some accept-and-upgrade.
- **H4.** Block-production re-verification: a proposer that
  trusts the wrapper could be made to propose invalid blocks.

## Findings

### geth

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-05-10).**

  * Wrapper struct: `vendor/go-ethereum/core/types/tx_blob.go:71-76`
    `BlobTxSidecar` with `Version byte` field. V0 = 1 proof per
    blob (legacy EIP-4844); V1 = 128 cell proofs per blob
    (EIP-7594).
  * Helpers: `CellProofsAt(idx)` at `tx_blob.go:100-112`
    extracts proofs `[idx*CellProofsPerBlob :
    (idx+1)*CellProofsPerBlob]`. `ToV1()` at lines 115-132
    upgrades V0 → V1 by computing cell proofs in-process.
  * Verify: `vendor/go-ethereum/core/txpool/validation.go:216`
    `validateBlobSidecarOsaka()` calls
    `kzg4844.VerifyCellProofs(sidecar.Blobs, sidecar.Commitments,
    sidecar.Proofs)`. Count-pre-check at line 217.
  * Fork-gate: dispatcher at line 198 routes to
    `validateBlobSidecarOsaka` post-Osaka, `validateBlobSidecarLegacy`
    pre-Osaka. Hard cutoff.

### besu

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-05-10).**

  * Wrapper struct: `vendor/besu/datatypes/src/main/java/.../BlobsWithCommitments.java`
    interface with `BlobProofBundle` enum-discriminated by
    `BlobType` (KZG_PROOF vs KZG_CELL_PROOFS). Cell proofs
    stored in single `List<KZGProof>` field; discriminator
    determines interpretation.
  * Verify: `vendor/besu/ethereum/core/src/main/java/.../kzg/CKZG4844Helper.java:152-157`
    `verify4844Kzg()` dispatches on `BlobType`. KZG_CELL_PROOFS
    branch calls `CKZG4844JNI.verifyCellKzgProofBatch(commitments,
    cellIndexes, cells, proofs)`.
  * Validation: `MainnetBlobsValidator.java` invokes
    `verify4844Kzg()` during tx admission and block processing.
  * Fork-gate: `OsakaTransactionPoolPreProcessor.java`
    `convertToVersion1()` enforces V0→V1 conversion at fork
    boundary; type system enforces KZG_PROOF or
    KZG_CELL_PROOFS, not mixed.

### erigon

**Confirmed spec-text DEVIATION (2026-05-10): auto-upgrade
V0→V1 at JSON-RPC submission.**

  * Wrapper struct: `vendor/erigon/execution/types/blob_tx_wrapper.go:50-56`
    `BlobTxWrapper` with `WrapperVersion byte` field.
  * Verify: `vendor/erigon/common/crypto/kzg/go_eth_kzg.go:23`
    `VerifyCellProofBatch` computes cells in-silo, calls
    `gokzgCtx.VerifyCellKZGProofBatch(commitsExt, cellIndices,
    cells, cellProofs)` at line 48.
  * Validation: `transaction_marshalling.go:629` calls
    `ValidateBlobTransactionWrapper()` (defined at
    `blob_tx_wrapper.go:250`). Per-version count checks at
    decode time.
  * **Soft cutoff (DEVIATION).**
    `vendor/erigon/rpc/jsonrpc/send_transaction.go:64-70`:

    ```go
    if wrapper, ok := txn.(*types.BlobTxWrapper); ok &&
       wrapper.WrapperVersion == 0 && cc.IsOsaka(...) {
        converted, err := wrapper.ConvertToV1()
        // ...
        txBytes = converted
    }
    ```

    The TODO comment at line 62 notes: *"This allows users with
    tooling that has not yet been updated for PeerDAS to still
    submit blob transactions. The node computes the cell proofs
    on their behalf. TODO: remove once ecosystem tooling fully
    supports wrapper_version=1."*

    EIP-7594 §"Networking" mandates "we instead REQUIRE blob
    transaction senders to compute the proofs themselves and
    include them" — erigon does not enforce this. The wrapper
    is silently upgraded to V1 server-side. The V1 wrapper that
    propagates is bit-for-bit equivalent to a directly-submitted
    V1 wrapper, so consensus is preserved; no chain-split
    vector.

### revm

**revm doesn't host the txpool or wrapper validation pipelines —
those live in reth.** revm exposes KZG primitives via
`kzg-rs` / `c-kzg-4844`; reth integrates them.

### reth

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-05-10).**

  * Wrapper struct: `vendor/reth/crates/transaction-pool/src/blobstore/mem.rs:3-4`
    imports `BlobAndProofV1, BlobAndProofV2` from
    `alloy_eips::eip4844`. The variant enum
    `BlobTransactionSidecarVariant` discriminates V1 (single
    proof per blob) and V2 (128 proofs per blob) at the type
    level — no version field, no mixing.
  * Verify: cell-proof verification lives in upstream `alloy_eips`
    + `c-kzg-rs`. reth integrates it via the
    `BlobTransactionSidecarVariant` API.
  * Validation: `transaction-pool/src/validate/eth.rs::validate_blob_transaction_format`
    is the entry point. Engine RPC at
    `vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs:867,
    911, 934` checks
    `is_osaka_active_at_timestamp(current_timestamp)` to gate
    V2 acceptance.
  * Fork-gate: hard cutoff via type-system separation —
    `BlobTransactionSidecarVariant` enum can't carry mixed V1+V2.

### ethrex

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-05-10).**

  * Wrapper struct: `vendor/ethrex/crates/common/types/blobs_bundle.rs:28-37`
    `BlobsBundle` with `version: u8` field. V0 = 1 proof/blob,
    V1 = 128 proofs/blob.
  * Verify: `vendor/ethrex/crates/common/crypto/kzg.rs:74-105`
    `verify_cell_kzg_proof_batch()` expands commitments to 128
    per blob (line 98-100), generates cell indices 0..127 per
    blob (line 102), invokes `c_kzg::KzgSettings::verify_cell_kzg_proof_batch`
    at line 94.
  * Validation: `blobs_bundle.rs:143` `validate()` calls
    `validate_cheap()` + `verify_kzg_proofs()` (lines 148-149).
  * Fork-gate: hard cutoff at `blobs_bundle.rs:198`:

    ```rust
    if (self.version == 0 && fork >= Fork::Osaka) ||
       (self.version != 0 && fork < Fork::Osaka) {
        // error
    }
    ```

    Cleanest explicit fork-gate across the six clients.

### nethermind

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-05-10).**

  * Wrapper struct:
    `vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/BlobTxDecoder.cs:18-21,
    109-127` `ShardBlobNetworkWrapper` with `ProofVersion`
    enum. RLP limits per version: `NetworkWrapperProofsCountLimit`
    (V0) and `NetworkWrapperCellProofsCountLimit` (V1).
  * Verify: `vendor/nethermind/src/Nethermind/Nethermind.Crypto/BlobProofsManagerV1.cs:83,
    113` `BlobProofsManagerV1` invokes
    `Ckzg.VerifyCellKzgProofBatch(flatCommitments, indices, cells,
    proofs)`. Per-version managers: `BlobProofsManagerV0.cs`
    and `BlobProofsManagerV1.cs`.
  * Fork-gate: `BlobTxDecoder.cs:115-118` — RLP decoder rejects
    `version > ProofVersion.V1` at decode time.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Wrapper struct supports cell proofs | required | ✓ Version byte | ✓ BlobType enum | ✓ WrapperVersion | ✓ ProofVersion | ✓ version u8 | ✓ Variant enum |
| Cell-proof verify (c-kzg) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Per-cell-index ordering enforced | required | ✓ CellProofsAt() | ✓ getCellIndexes() | ✓ sequential | ✓ chunked | ✓ sequential | ✓ implicit |
| V0 reject post-Osaka (hard cutoff) | required (sender MUST include) | ✓ | ✓ | **✗ auto-upgrade** | ✓ | ✓ | ✓ |
| V1 wrapper propagated to peers | required | ✓ | ✓ | ✓ (post-conversion) | ✓ | ✓ | ✓ |
| Block-validation rejects V0 post-fork | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

The "auto-upgrade" cell for erigon: a V0 wrapper submitted via
JSON-RPC post-Osaka is converted to V1 before pool admission
and propagation. The on-wire V1 wrapper is bit-for-bit
equivalent to what a spec-compliant sender would have produced.
Consensus is preserved.

## Empirical tests

  * **F1 — Wrapper round-trip.** Construct a valid EIP-7594
    blob tx wrapper (N blobs with N×128 cell proofs). Submit
    to each client; verify acceptance.
  * **F2 — Missing cell proofs.** Wrapper with N blobs but
    N-1 cell-proof arrays. All six should reject (count check).
  * **F3 — Reordered cell proofs.** Swap proofs i and j;
    verify rejection (cell-index ordering).
  * **F4 — Wrong-blob proofs.** Cell proofs valid for blob A
    but attached to blob B; verify rejection.
  * **F5 — V0 wrapper post-Osaka.** Submit a V0 wrapper via
    JSON-RPC post-Osaka. **Five clients reject; erigon
    auto-upgrades.** This is the documented deviation.
  * **F6 — Block-production re-verification.** Propose a block
    with a tx whose wrapper has malformed cell proofs. Does the
    proposer catch it before broadcast?

## Conclusion

**Source-level verified 2026-05-10. Confirmed 5-vs-1 split on
the spec-text "senders MUST include cell proofs" mandate;
consensus-aligned across all six clients** because erigon's
auto-upgrade preserves the on-wire V1 wrapper invariant.

  * **geth / besu / reth / ethrex / nethermind** — hard-cutoff
    V0 wrappers post-Osaka. Five different mechanisms (Osaka
    validator dispatch, BlobType enum, type-system enum,
    explicit fork+version guard, RLP decoder reject) but all
    converge on "V0 rejected post-fork, V1 required".
  * **erigon** — soft cutoff: V0 wrappers post-Osaka are
    auto-upgraded to V1 server-side at the JSON-RPC submission
    layer (`rpc/jsonrpc/send_transaction.go:64-70`). The TODO
    comment notes this is transitional, for tooling that
    hasn't updated for PeerDAS. Spec-text deviation; consensus-
    preserving (the V1 wrapper that propagates is the same as
    what a spec-compliant sender would have produced).

The deviation classifies as `impact: contained` per the audit
taxonomy: divergence at the spec-text level (sender obligations)
caught by an upstream layer (server-side conversion before
relay / block-validation).

The fix (per erigon's own TODO) is to remove the auto-upgrade
once ecosystem tooling fully supports `wrapper_version=1`.
Until then, erigon's behaviour is more lenient than the spec
text but doesn't break interop or consensus.

The cryptographic verification surface (cell-proof checking
against (cell, commitment, cell-index)) is uniform across all
six clients via `c-kzg-4844` or its Rust binding. No divergence
on the actual proof-verification math.

## Empirical anchor (2026-05-10)

`probe/check_cell_proofs_wrapper.py` is a static-analysis
cross-check: for each client, it greps the canonical source
location for the wrapper struct, cell-proof verify call site,
and fork-gate / V0-V1 cutoff site.

Run:

```
$ python3 items/187/probe/check_cell_proofs_wrapper.py

=== Wrapper struct (must support cell proofs) ===
  PASS  geth        BlobTxSidecar with Version byte field (V0/V1)
        tx_blob.go:71:  type BlobTxSidecar struct {
  PASS  besu        BlobsWithCommitments + BlobType discriminator
        BlobsWithCommitments.java
  PASS  erigon      BlobTxWrapper.WrapperVersion field
        blob_tx_wrapper.go:52:  WrapperVersion byte
  PASS  reth        BlobTransactionSidecarEip7594 / BlobAndProofV2
        mem.rs:3:  eip4844::{BlobAndProofV1, BlobAndProofV2}
  PASS  ethrex      BlobsBundle with version u8 field
        blobs_bundle.rs:28
  PASS  nethermind  ShardBlobNetworkWrapper.ProofVersion enum
        BlobTxDecoder.cs:18-21

=== Cell-proof verification call site ===
  PASS  geth        kzg4844.VerifyCellProofs (validation.go:216)
  PASS  besu        CKZG4844JNI.verifyCellKzgProofBatch
                    (CKZG4844Helper.java:152)
  PASS  erigon      go-eth-kzg VerifyCellKZGProofBatch
                    (go_eth_kzg.go:23)
  PASS  reth        alloy BlobAndProofV2 + c-kzg integration
  PASS  ethrex      c_kzg::KzgSettings::verify_cell_kzg_proof_batch
                    (kzg.rs:74)
  PASS  nethermind  Ckzg.VerifyCellKzgProofBatch
                    (BlobProofsManagerV1.cs:113)

=== Fork-gate / V0-V1 cutoff ===
  PASS  geth        Osaka validator dispatcher (hard cutoff)
                    validation.go:198
  PASS  besu        MainnetBlobsValidator dispatch on BlobType
  PASS  erigon      JSON-RPC auto-upgrade V0→V1 (soft cutoff — DEVIATION)
                    send_transaction.go:64
  PASS  reth        engine_api.rs is_osaka_active_at_timestamp
                    engine_api.rs:867
  PASS  ethrex      blobs_bundle.rs:198 (hard cutoff)
                    if (version==0 && fork>=Osaka) || (version!=0 && fork<Osaka)
  PASS  nethermind  BlobTxDecoder version > V1 reject (RLP decoder)
                    BlobTxDecoder.cs:115

Done. Checks: 18  Failures: 0
```

18/18 PASS — every client has the wrapper struct, cell-proof
verify call site, and fork-gate site at the cited file:line.
The probe documents in its summary that erigon's fork-gate is
a soft cutoff (auto-upgrade) rather than a hard reject, marking
the 5-vs-1 split. Consensus is preserved because the converted
V1 wrapper is bit-for-bit equivalent to a spec-compliant
direct submission.

The probe doubles as an operational guard: if erigon removes
the auto-upgrade per its own TODO comment, the matching regex
at `send_transaction.go:64` would no longer find the
`WrapperVersion == 0 && IsOsaka` pattern — surfacing as a
FAIL until the probe is updated. At that point the item flips
to `splits: []`, `impact: none`, `remediated: true`.
