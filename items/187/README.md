---
status: source-code-reviewed
impact: contained
last_update: 2026-12-14
builds_on: [127]
eips: [EIP-4844, EIP-7594]
splits: [geth, besu, erigon]
# main_md_summary: EIP-7594 §"Networking" requires blob-tx senders to compute cell KZG proofs and include them in the EIP-4844 tx-pool wrapper. All 6 clients verify cell proofs and reject V0 wrappers from P2P peers post-Osaka. At JSON-RPC submission under default configs, the split shifted from 5-vs-1 (erigon only, May 2026) to 3-vs-3 (2026-12-13): geth, besu, and erigon silently auto-upgrade V0→V1 server-side, while reth, ethrex, and nethermind hard-reject V0 by default (reth/nethermind offer opt-in flags). Consensus-preserving (contained): canonical V1 wrappers propagate.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 187: EIP-7594 cell KZG proofs in EIP-4844 tx-pool wrapper

## Summary

EIP-7594 §"Networking" (`vendor/EIPs/EIPS/eip-7594.md:38-64`):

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

The EIP-4844 tx-pool wrapper format is extended to
`rlp([tx_payload_body, wrapper_version, blobs, commitments, cell_proofs])`
with `wrapper_version = 1` and `CELLS_PER_EXT_BLOB = 128` cell
proofs per blob. ELs must parse the extended wrapper, enforce
exact length/versioned-hash invariants, verify each cell proof
against the extended blob cells and commitment, and reject
legacy V0 wrappers post-Osaka.

**Historical May 2026 vs. 2026-12-13 re-verification:** In May
2026, this item recorded a 5-vs-1 split (`splits: [erigon]`)
because `erigon` auto-upgraded V0→V1 wrappers server-side at
JSON-RPC submission while the other five clients were classified
as hard-cutting off V0 post-Osaka. Re-auditing all six clients
on the **2026-12-13** pins shows the split has shifted to
**3-vs-3** (`splits: [geth, besu, erigon]`): `geth` now also
auto-upgrades V0→V1 at JSON-RPC (`SendRawTransaction` /
`SendRawTransactionSync`), `besu`'s `OsakaTransactionPoolPreProcessor`
likewise upgrades locally submitted (`isLocal`) V0 wrappers
to V1 before validation (already present in May 2026 but
misclassified as a hard cutoff), and `erigon` retains its
JSON-RPC V0→V1 conversion. Meanwhile `reth`, `ethrex`, and
`nethermind` hard-reject V0 at JSON-RPC submission under default
configurations (though `reth` and `nethermind` expose opt-in
flags). On P2P gossip (`PooledTransactions`), all six clients
reject V0 wrappers post-Osaka. Consensus remains preserved
(`impact: contained`).

## Question

For an EIP-4844 blob tx with extended EIP-7594 wrapper:

  1. Does each client parse the extended wrapper?
  2. Wrapper with N blobs but N-1 (or N+1) cell-proof arrays —
     accept or reject?
  3. Cell proof corresponds to the wrong cell index — accept
     or reject?
  4. Cell proof valid for the blob's commitment but the blob
     bytes don't match the commitment — accept or reject?
  5. V0 wrappers post-fork: hard reject, or accept-and-upgrade
     (at JSON-RPC vs. P2P)?

## Hypotheses

- **H1.** Each client uses `c-kzg-4844` (or `go-eth-kzg` /
  `c-kzg` Rust binding) for `verify_cell_kzg_proof_batch` —
  cryptographic verification uniform.
- **H2.** Wrapper-shape divergence (count, ordering, duplicates)
  is the most likely surface.
- **H3.** Empty cell-proof arrays / V0 wrappers post-fork: some
  clients hard-reject, some accept-and-upgrade at JSON-RPC or
  local submission.
- **H4.** Block-production re-verification: a proposer that
  trusts the wrapper could be made to propose invalid blocks.

## Findings

### geth

**Confirmed spec-text DEVIATION at JSON-RPC (2026-12-13):
auto-upgrades V0→V1 server-side; hard V1 enforcement in txpool/P2P.**
*(Shifted from May 2026, when geth was classified as a hard cutoff.)*

  * Wrapper struct: `vendor/go-ethereum/core/types/tx_blob.go:71-76`
    `BlobTxSidecar` with `Version byte` (`BlobSidecarVersion0 = 0`,
    `BlobSidecarVersion1 = 1` at lines 38, 43).
  * Helpers: `CellProofsAt(idx)` at `tx_blob.go:100-112` slices
    `[idx*CellProofsPerBlob : (idx+1)*CellProofsPerBlob]`. `ToV1()`
    at lines 115-132 computes cell proofs from `sc.Blobs` in-process
    and sets `sc.Version = BlobSidecarVersion1`.
  * Verify & pool validation: `vendor/go-ethereum/core/txpool/validation.go:140`
    dispatches blob txs to `validateBlobSidecar()` (`validation.go:153-182`),
    which enforces `sidecar.Version == types.BlobSidecarVersion1`
    (lines 175-177) and `len(sidecar.Proofs) == len(sidecar.Commitments)*kzg4844.CellProofsPerBlob`
    (lines 178-180). `BlobPool.Add()` (`vendor/go-ethereum/core/txpool/blobpool/blobpool.go:2102-2119`)
    then converts to cell custody (`cQueue.convert`) and runs
    `txpool.ValidateCells()` (`validation.go:184-221`), calling
    `kzg4844.VerifyCells()` (`crypto/kzg4844/kzg4844.go:242`) ->
    `VerifyCellKZGProofBatch`. `BlobPool.reinject()` (`blobpool.go:1571-1574`)
    drops reorged V0 transactions post-Osaka.
  * **JSON-RPC auto-upgrade (DEVIATION).**
    `vendor/go-ethereum/internal/ethapi/api.go:1770-1780` (`SendRawTransaction`)
    and `1793-1803` (`SendRawTransactionSync`):

    ```go
    // Convert legacy blob transaction proofs.
    // TODO: remove in go-ethereum v1.17.x
    if sc := tx.BlobTxSidecar(); sc != nil {
        exp := api.currentBlobSidecarVersion()
        if sc.Version == types.BlobSidecarVersion0 && exp == types.BlobSidecarVersion1 {
            if err := sc.ToV1(); err != nil {
                return common.Hash{}, fmt.Errorf("blob sidecar conversion failed: %v", err)
            }
            tx = tx.WithBlobTxSidecar(sc)
        }
    }
    ```

    Post-Osaka (`api.currentBlobSidecarVersion()` returns
    `BlobSidecarVersion1` at lines 1754-1760), geth silently upgrades
    V0 JSON-RPC submissions to V1 before `SubmitTransaction`, while
    P2P submissions without JSON-RPC conversion are hard-rejected by
    `validateBlobSidecar` (`validation.go:175`).

### besu

**Confirmed spec-text DEVIATION at local/JSON-RPC submission
(2026-12-13): auto-upgrades V0→V1 server-side; hard V1 enforcement
for remote P2P.** *(Corrects May 2026 misclassification of
`OsakaTransactionPoolPreProcessor` as a hard cutoff.)*

  * Wrapper struct:
    `vendor/besu/datatypes/src/main/java/org/hyperledger/besu/datatypes/BlobsWithCommitments.java:20-65`
    and `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/kzg/BlobsWithCommitments.java:37-81`
    discriminated by `BlobType` (`BlobType.java:21-25`:
    `KZG_PROOF(0)` vs `KZG_CELL_PROOFS(1)`).
  * Verify:
    `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/kzg/CKZG4844Helper.java:241-275`
    `verify4844Kzg()` dispatches on `BlobType`; the `KZG_CELL_PROOFS`
    branch calls `CKZG4844JNI.verifyCellKzgProofBatch(...)` (lines
    258-262).
  * Pool & P2P validation:
    `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlobsValidator.java:166-235`
    rejects unsupported `BlobType` at line 179 (`!acceptedBlobVersions.contains(...)`),
    checks blob/commitment/hash counts (lines 189-203) and versioned
    hashes (lines 207-217), and calls `verify4844Kzg()` (line 229).
    `MainnetProtocolSpecs.java:1033` sets `acceptedBlobVersions` to
    `Set.of(BlobType.KZG_CELL_PROOFS)` from Osaka onward (inherited
    by BPO1, BPO2, Amsterdam).
  * **Local/JSON-RPC auto-upgrade (DEVIATION).**
    `MainnetProtocolSpecs.java:1035` attaches
    `new OsakaTransactionPoolPreProcessor()`. In
    `TransactionPool.addTransaction()` (`TransactionPool.java:285-288`),
    `preProcessor.prepareTransaction(baseTransaction, isLocal)` runs
    before `validateTransaction()`. In
    `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/transactionpool/OsakaTransactionPoolPreProcessor.java:48-75`:
    when `isLocal` is `true` (via `EthSendRawTransaction` ->
    `addTransactionViaApi` at `TransactionPool.java:171-175`) and
    `bwc.getBlobType() == BlobType.KZG_PROOF`, it calls
    `CKZG4844Helper::convertToVersion1` (line 68), which verifies the
    V0 proof and computes 128 cell proofs per blob before validation
    and P2P broadcast. Remote P2P txs (`addRemoteTransactions`,
    `isLocal = false` at `TransactionPool.java:208`) skip conversion
    and are rejected by `MainnetBlobsValidator`.

### erigon

**Confirmed spec-text DEVIATION at JSON-RPC submission (2026-12-13):
auto-upgrades V0→V1 server-side; hard V1 enforcement in txpool/P2P.**
*(Unchanged from May 2026.)*

  * Wrapper struct: `vendor/erigon/execution/types/blob_tx_wrapper.go:53-59`
    `BlobTxWrapper` with `WrapperVersion byte`.
  * Verify: `vendor/erigon/common/crypto/kzg/go_eth_kzg.go:25-79`
    `VerifyCellProofBatch` / `VerifyCellProofBatchWithCells`
    computes extension cells and calls
    `gokzgCtx.VerifyCellKZGProofBatch(commitsExt, cellIndices, cells, cellProofs)`
    at line 75.
  * Pool & P2P validation:
    `vendor/erigon/txnprovider/txpool/pool_txn_parser.go:333-343`
    parses optional `wrapper_version` (`0x01` sets `proofsPerBlob = 128`;
    omitted sets `1`; any other byte is rejected at line 339).
    `vendor/erigon/txnprovider/txpool/pool.go:1573-1625`
    `validateBlobSidecar()` enforces
    `len(proofs) == len(blobs)*int(params.CellsPerExtBlob)` when
    `p.isOsaka()` (lines 1588-1591), checks versioned hashes
    (lines 1599-1603), and calls `libkzg.VerifyCellProofBatchWithCells`
    (line 1606). Thus P2P V0 wrappers post-Osaka are rejected.
  * **JSON-RPC auto-upgrade (DEVIATION).**
    `vendor/erigon/rpc/jsonrpc/send_transaction.go:63-74`
    (`SendRawTransaction`, also called by `SendRawTransactionSync` at
    lines 91-98):

    ```go
    if wrapper, ok := txn.(*types.BlobTxWrapper); ok && wrapper.WrapperVersion == 0 && cc.IsOsaka(uint64(time.Now().Unix())) {
        converted, err := wrapper.ConvertToV1()
        if err != nil {
            return common.Hash{}, fmt.Errorf("blob sidecar v0→v1 conversion failed: %w", err)
        }
        txBytes = converted
    }
    ```

    The TODO comment at lines 64-66 still notes this is temporary
    for pre-PeerDAS tooling. Because `ConvertToV1()` re-encodes
    with `WrapperVersion = 1` and canonical cell proofs before
    `api.txPool.Add`, the pooled and gossiped V1 wrapper matches
    spec-compliant submissions.

### evm2

**Confirmed spec-aligned with hard V0/V1 cutoff by default (2026-12-13).**
*(In 2026-12-13 pins, `reth` uses `alloy-rs/evm2` v1.0.0 instead of `revm`.)*

  * **evm2 scope:** `vendor/evm2` does not host the transaction pool,
    RLP wrapper decoding, or EIP-7594 cell-proof verification;
    `vendor/evm2/crates/evm2/src/ethereum/eip4844.rs:54` only validates
    `tx.blob_versioned_hashes` against `max_blobs_per_tx` during EVM
    execution, and `vendor/evm2/crates/evm2/src/precompiles/kzg_point_evaluation/mod.rs:27-107`
    implements the `0x0a` point-evaluation precompile (`c-kzg` /
    `blst` / `arkworks`).
  * **reth wrapper & verify:**
    `vendor/reth/crates/transaction-pool/src/blobstore/mem.rs:6-9`
    uses `alloy_eips::eip4844::{BlobAndProofV1, BlobAndProofV2, BlobCellsAndProofsV1}`
    and `alloy_eips::eip7594::{BlobTransactionSidecarEip7594, BlobTransactionSidecarVariant}`.
    The type-level variant separates legacy `Eip4844` (V0) from
    `Eip7594` (V1).
  * **reth validation & fork-gate:**
    `vendor/reth/crates/transaction-pool/src/validate/eth.rs:835-859`
    checks `if self.eip7594 && self.fork_tracker.is_osaka_activated()`
    and rejects `sidecar.is_eip4844()` with
    `Eip4844PoolTransactionError::UnexpectedEip4844SidecarAfterOsaka`
    (lines 839-843). Valid V1 sidecars are verified via
    `cells.validate(hashes, self.kzg_settings.get())` (line 872) or
    `transaction.validate_blob(&sidecar, self.kzg_settings.get())`
    (line 893). Engine API `vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs:1154,1199`
    checks `is_osaka_active_at_timestamp(current_timestamp)` to reject
    `get_blobs_v1` post-Osaka and serve `get_blobs_v2` (V2/EIP-7594).
  * **JSON-RPC default:**
    `vendor/reth/crates/rpc/rpc/src/eth/helpers/transaction.rs:39-86`
    provides an **opt-in** V0→V1 converter gated on
    `self.inner.force_blob_sidecar_upcasting()` (`--rpc.force-blob-sidecar-upcasting`),
    which defaults to `false` (`vendor/reth/crates/rpc/rpc-eth-types/src/settings.rs:72`,
    `vendor/reth/crates/node/core/src/args/rpc_server.rs:1205`).
    Under default configuration, `reth` hard-rejects V0 wrappers
    post-Osaka on both JSON-RPC and P2P.

### ethrex

**Confirmed spec-aligned with hard V0/V1 cutoff (2026-12-13).**
*(Unchanged from May 2026.)*

  * Wrapper struct: `vendor/ethrex/crates/common/types/blobs_bundle.rs:32-41`
    `BlobsBundle` with `version: u8` (`0` = 1 proof/blob, `1` = 128
    cell proofs/blob).
  * Verify: `vendor/ethrex/crates/common/crypto/kzg.rs:82-121`
    `verify_cell_kzg_proof_batch()` computes cells via `compute_cells`
    (lines 97-100), expands commitments to `CELLS_PER_EXT_BLOB`
    (lines 104-109), generates indices `0..128` per blob (lines
    110-112), and calls `c_kzg::KzgSettings::verify_cell_kzg_proof_batch`
    (lines 102-119).
  * Validation & fork-gate: `blobs_bundle.rs:156-163` `validate()`
    runs `validate_cheap()` + `verify_kzg_proofs()`. At
    `blobs_bundle.rs:231-238`:

    ```rust
    let version_ok = if fork >= Fork::Osaka {
        self.version == 1
    } else {
        self.version <= 1
    };
    if !version_ok {
        return Err(BlobsBundleError::InvalidBlobVersionForFork);
    }
    ```

    `eth_sendRawTransaction` (`vendor/ethrex/crates/networking/rpc/eth/transaction.rs:1401-1408`)
    forwards directly to `add_local_blob_transaction_to_pool`
    (`vendor/ethrex/crates/blockchain/blockchain.rs:8449-8518`)
    without any V0→V1 conversion — hard-rejecting V0 on both JSON-RPC
    and P2P post-Osaka.

### nethermind

**Confirmed spec-aligned with hard V0/V1 cutoff by default (2026-12-13).**
*(Updated paths since May 2026; optional hidden translator defaults to `false`.)*

  * Wrapper struct & RLP decode:
    `vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/ShardBlobNetworkWrapperRlp.cs:21-49`
    decodes `[wrapper_version?, blobs, commitments, proofs]` into
    `ShardBlobNetworkWrapper` (`ProofVersion.V0` / `ProofVersion.V1`),
    rejecting `version > LatestVersion` (`ProofVersion.V1`) at lines
    45-48 (`RlpReaderException`).
  * Verify:
    `vendor/nethermind/src/Nethermind/Nethermind.Crypto/BlobProofsManagerV1.cs:71-187`
    checks lengths in `ValidateLengths()` (lines 71-127) and
    verifies cell proofs in `ValidateProofs()` via
    `Ckzg.VerifyCellKzgProofBatch(flatCommitments, indices, cells, wrapper.Proofs, cellCount, setup)`
    at line 173 (or chunked parallel batches at lines 181-186).
  * Pool & RPC validation:
    `vendor/nethermind/src/Nethermind/Nethermind.TxPool/MempoolBlobTxValidator.cs:17-36`
    (`IsWellFormed` / `IsProofVersionValid`, invoked by
    `MalformedTxFilter.cs:70`) rejects `wrapper.Version != releaseSpec.BlobProofVersion`
    with `TxErrorMessages.InvalidProofVersion`. `EthRpcModule.cs:481-496`
    decodes raw txs and submits straight to the pool.
  * **Opt-in translator (disabled by default):**
    `vendor/nethermind/src/Nethermind/Nethermind.TxPool/TxPool.cs:1896-1904`
    invokes `BlobProofsTranslator.TryTranslateToCurrentProofVersion`
    (`BlobProofsTranslator.cs:20-41`) only when
    `_txPoolConfig.ProofsTranslationEnabled` is `true`. In
    `ITxPoolConfig.cs:108-111` and `TxPoolConfig.cs:42`,
    `ProofsTranslationEnabled` defaults to `false` (enabled only by
    `HivePlugin.cs:48` or explicit config). Under default config,
    nethermind hard-rejects V0 post-Osaka on both JSON-RPC and P2P.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | reth / evm2 | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Wrapper struct supports cell proofs | required | ✓ `Version` byte | ✓ `BlobType` enum | ✓ `WrapperVersion` | ✓ `Variant` enum | ✓ `version: u8` | ✓ `ProofVersion` |
| Cell-proof verify (`c-kzg` / `go-eth-kzg`) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Per-cell-index ordering enforced | required | ✓ `CellProofsAt()` | ✓ `getCellIndexes()` | ✓ sequential | ✓ implicit | ✓ sequential | ✓ sequential |
| P2P V0 reject post-Osaka | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| JSON-RPC V0 reject post-Osaka (default) | required (sender MUST include) | **✗ auto-upgrade** | **✗ auto-upgrade** | **✗ auto-upgrade** | ✓ (opt-in flag off) | ✓ | ✓ (opt-in flag off) |
| V1 wrapper propagated to peers | required | ✓ | ✓ | ✓ (post-conversion) | ✓ | ✓ | ✓ |
| Block-validation / CL Engine V1-only post-Osaka | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

  * **F1 — Wrapper round-trip.** Construct a valid EIP-7594
    blob tx wrapper (N blobs with N×128 cell proofs). Submit
    to each client; verify acceptance.
  * **F2 — Missing cell proofs.** Wrapper with N blobs but
    N-1 cell-proof arrays (or fewer than `128 * N` proofs). All
    six reject (count check).
  * **F3 — Reordered cell proofs.** Swap proofs `i` and `j`;
    verify rejection (cell-index ordering).
  * **F4 — Wrong-blob proofs.** Cell proofs valid for blob A
    but attached to blob B; verify rejection.
  * **F5 — V0 wrapper post-Osaka.** Submit a V0 wrapper via
    JSON-RPC (`eth_sendRawTransaction`) post-Osaka under default
    client configurations. **Three clients (`reth`, `ethrex`,
    `nethermind`) reject; three clients (`geth`, `besu`, `erigon`)
    accept and auto-upgrade to V1.** On P2P (`PooledTransactions`),
    all six clients reject V0 post-Osaka.
  * **F6 — Block-production re-verification.** Propose a block
    with a tx whose wrapper has malformed cell proofs. Verify
    that pool admission / CL `engine_getBlobs` rejects before
    broadcast.

### Static probe anchor (2026-12-14)

`items/187/probe/check_cell_proofs_wrapper.py` was updated for the
2026-12-13 client pins to verify wrapper structs, cell-proof
verification call sites, P2P/txpool fork-gates, and JSON-RPC
V0→V1 auto-upgrade vs. hard-reject sites across all six clients.

```
$ python3 items/187/probe/check_cell_proofs_wrapper.py

=== Wrapper struct (must support cell proofs) ===

  PASS  geth            BlobTxSidecar with Version byte field (V0/V1)
        tx_blob.go:71:  type BlobTxSidecar struct {

  PASS  besu            BlobsWithCommitments + BlobType discriminator
        BlobsWithCommitments.java:20:  public interface BlobsWithCommitments {

  PASS  erigon          BlobTxWrapper.WrapperVersion field
        blob_tx_wrapper.go:55:  WrapperVersion byte

  PASS  reth            BlobTransactionSidecarEip7594 / BlobAndProofV2 (alloy)
        mem.rs:7:  eip4844::{BlobAndProofV1, BlobAndProofV2, BlobCellsAndProofsV1},

  PASS  ethrex          BlobsBundle with version u8 field
        blobs_bundle.rs:32:  pub struct BlobsBundle {

  PASS  nethermind      ShardBlobNetworkWrapper.ProofVersion enum
        ShardBlobNetworkWrapperRlp.cs:21:  internal static class ShardBlobNetworkWrapperRlp

=== Cell-proof verification call site ===

  PASS  geth            kzg4844.VerifyCells (txpool/validation.go)
        validation.go:184:  func ValidateCells(sidecar *types.BlobTxCellSidecar) error {

  PASS  besu            CKZG4844JNI.verifyCellKzgProofBatch
        CKZG4844Helper.java:25:  import ethereum.ckzg4844.CKZG4844JNI;

  PASS  erigon          go-eth-kzg VerifyCellKZGProofBatch
        go_eth_kzg.go:24:  // VerifyCellProofBatch verifies the cellproofs in batch, corresponding to a set of blobs

  PASS  reth            alloy BlobTransactionSidecarVariant validate_blob + c-kzg
        eth.rs:872:  if let Err(err) = cells.validate(hashes, self.kzg_settings.get()) {

  PASS  ethrex          c_kzg::KzgSettings::verify_cell_kzg_proof_batch
        kzg.rs:82:  pub fn verify_cell_kzg_proof_batch(

  PASS  nethermind      Ckzg.VerifyCellKzgProofBatch
        BlobProofsManagerV1.cs:173:  return Ckzg.VerifyCellKzgProofBatch(flatCommitments, indices, cells, wrapper.Proofs, cellCount, setup);

=== P2P / txpool fork-gate (all 6 reject V0 from peers post-Osaka) ===

  PASS  geth            validateBlobSidecar / ValidateCells enforces BlobSidecarVersion1
        validation.go:175:  if sidecar.Version != types.BlobSidecarVersion1 {

  PASS  besu            MainnetBlobsValidator acceptedBlobVersions (KZG_CELL_PROOFS post-Osaka)
        MainnetBlobsValidator.java:179:  if (!acceptedBlobVersions.contains(blobsWithCommitments.getBlobType())) {

  PASS  erigon          TxPool.validateBlobSidecar enforces CellsPerExtBlob proofs post-Osaka
        pool.go:1589:  if len(proofs) != len(blobs)*int(params.CellsPerExtBlob) { // cell_proofs contains exactly CELLS_PER_EXT_BLOB * len(blobs) cell proofs

  PASS  reth            EthTransactionValidator rejects V0 post-Osaka (UnexpectedEip4844SidecarAfterOsaka)
        eth.rs:842:  Eip4844PoolTransactionError::UnexpectedEip4844SidecarAfterOsaka,

  PASS  ethrex          blobs_bundle.rs validate_cheap (hard cutoff: self.version == 1)
        blobs_bundle.rs:231:  let version_ok = if fork >= Fork::Osaka {

  PASS  nethermind      MempoolBlobTxValidator.IsProofVersionValid (V1 post-Osaka)
        MempoolBlobTxValidator.cs:36:  wrapper is not null && wrapper.Version != releaseSpec.BlobProofVersion ? TxErrorMessages.InvalidProofVersion : ValidationResult.Success;

=== JSON-RPC V0→V1 policy (3 auto-upgrade vs 3 hard-reject default) ===

  PASS  geth            JSON-RPC auto-upgrade V0→V1 (DEVIATION — SendRawTransaction/Sync)
        api.go:1775:  if err := sc.ToV1(); err != nil {

  PASS  besu            Local-submission auto-upgrade V0→V1 (DEVIATION — isLocal pre-processor)
        OsakaTransactionPoolPreProcessor.java:68:  .map(CKZG4844Helper::convertToVersion1)

  PASS  erigon          JSON-RPC auto-upgrade V0→V1 (DEVIATION — SendRawTransaction/Sync)
        send_transaction.go:68:  if wrapper, ok := txn.(*types.BlobTxWrapper); ok && wrapper.WrapperVersion == 0 && cc.IsOsaka(uint64(time.Now().Unix())) {

  PASS  reth            Opt-in upcasting defaults to false (hard-reject default)
        settings.rs:72:  force_blob_sidecar_upcasting: false,

  PASS  ethrex          Direct pass-through to validate_cheap (hard-reject V0)
        transaction.rs:1404:  .add_local_blob_transaction_to_pool(

  PASS  nethermind      ProofsTranslationEnabled defaults to false (hard-reject default)
        TxPoolConfig.cs:42:  public bool ProofsTranslationEnabled { get; set; } = false;

Done. Checks: 24  Failures: 0
```

## Conclusion

**Source-level re-verified 2026-12-14 (2026-12-13 pins). Split
shifted from 5-vs-1 (`[erigon]`) in May 2026 to 3-vs-3
(`splits: [geth, besu, erigon]`) on the EIP-7594 §"Networking"
sender cell-proof requirement; consensus remains preserved.**

  * **reth / ethrex / nethermind** — hard-cutoff V0 wrappers
    post-Osaka under default configurations on both JSON-RPC and
    P2P (`UnexpectedEip4844SidecarAfterOsaka`,
    `InvalidBlobVersionForFork`, `InvalidProofVersion`). Both
    `reth` (`--rpc.force-blob-sidecar-upcasting`) and `nethermind`
    (`TxPool.ProofsTranslationEnabled`) retain opt-in flags that
    default to `false`.
  * **geth / besu / erigon** — soft cutoff on local/JSON-RPC
    submission: V0 wrappers submitted post-Osaka are silently
    auto-upgraded to V1 server-side (`internal/ethapi/api.go:1774,1797`
    in `geth`, `OsakaTransactionPoolPreProcessor.java:48-75` in
    `besu`, and `rpc/jsonrpc/send_transaction.go:68-74` in `erigon`)
    before pool insertion and P2P broadcast. All three still
    hard-reject V0 wrappers received over P2P from peers.

The deviation remains `impact: contained`: the spec-text sender
obligation is relaxed at the RPC submission boundary, but the
resulting V1 wrapper admitted to the pool and broadcast to peers
is canonical, preserving consensus across all six clients. The
cryptographic verification surface (cell-proof verification via
`c-kzg-4844` / `go-eth-kzg` `VerifyCellKZGProofBatch`) is uniform
across all six clients.
