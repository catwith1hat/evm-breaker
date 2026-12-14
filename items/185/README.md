---
status: source-code-reviewed
impact: contained
last_update: 2026-12-14
builds_on: [127, 137]
eips: [EIP-4844, EIP-7594]
splits: [ethrex]
# main_md_summary: EIP-7594 mandates a 6-blob-per-tx limit enforced at THREE checkpoints (submission, network, block). All 6 clients use constant `6`; geth/besu/erigon/nethermind/reth enforce at all three checkpoints. On the 2026-12-13 pin, ethrex partially remediated its May 2026 omission by adding `blob_count > MAX_BLOB_COUNT` to `BlobsBundle::validate_cheap` (full-blob RPC and eth/68-71), but `BlobsBundle::validate_elided` (used by eth/72 `PooledTransactions72` and elided RPC wrappers) still checks only `max_blobs_per_block(fork)` (`9` in Osaka), and `validate_transaction_stateless` still omits a per-tx blob count check. Spec violation on elided ingress/submission; consensus preserved (`default_hook.rs` enforces at block execution).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 185: EIP-7594 6-blob-per-tx limit cross-client enforcement

## Summary

EIP-7594 §"Specification" (`vendor/EIPs/EIPS/eip-7594.md:32`):

> Additionally, a limit of 6 blobs per transaction is introduced.
> Clients MUST enforce this limit when validating blob transactions
> at submission time, when received from the network, and during
> block production and processing.

This is the core EL-side transaction-count rule in EIP-7594 (alongside the cell-proof wrapper in §"Networking"). Three enforcement checkpoints:

  1. **Submission** — `eth_sendRawTransaction` JSON-RPC, mempool
     admission.
  2. **Network ingress** — devp2p `Transactions` /
     `PooledTransactions` / `NewPooledTransactionHashes` (both
     eth/68–71 full bundles and eth/72 elided bundles).
  3. **Block production / processing** — proposer assembling a
     payload + everyone-else validating via
     `engine_newPayload*`.

**Historical May 2026 finding vs. 2026-12-13 re-audit:**
In May 2026 (`status: final`, `impact: contained`, `splits: [ethrex]`), `ethrex` enforced the 6-blob-per-tx cap ONLY during EVM pre-execution (`default_hook.rs`) and omitted it from mempool admission entirely. On the **2026-12-13** pins (`reth` now backed by `evm2` v1.0.0), `ethrex` partially remediated this gap by adding `if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT` (`6`) to `BlobsBundle::validate_cheap` (`blobs_bundle.rs:213`), which covers full-blob RPC and eth/68–71 `PooledTransactions`. However, `BlobsBundle::validate_elided` (`blobs_bundle.rs:258-284`, invoked by `eth/72` `PooledTransactions72` and elided RPC wrappers) still checks only `max_blobs_per_block(fork)` (`9` in Osaka), and `validate_transaction_stateless` (`blockchain.rs:9325-9564`) still has no per-tx blob count check. Thus `ethrex` remains the sole splitter (`splits: [ethrex]`, `impact: contained`).

## Question

For a blob tx with `blob_versioned_hashes.length > 6`:

  1. Does each client reject at JSON-RPC submission (both full and elided wrappers)?
  2. Does each client reject at devp2p ingress (both eth/68–71 full and eth/72 elided `PooledTransactions`)?
  3. Does each client reject at block-production / validation?
  4. Are the rejection error codes consistent (interop)?
  5. Boundary: at length=6 accept, at length=7 reject?

## Hypotheses

- **H1.** All six clients use the constant `6`.
- **H2.** Block-validation enforcement may be inherited from
  EIP-4844's per-block check rather than a dedicated per-tx
  check; some clients may NOT have the per-tx check on the
  block path.
- **H3.** Boundary divergence: at length=6 (the limit), all
  accept. Off-by-one bugs (length=6 rejects somewhere, or
  length=7 accepts somewhere) are the most likely vector.
- **H4.** Some clients may enforce via a unified gas-cap
  mechanism (blob-gas-per-tx limit) rather than a direct count
  check — mathematically equivalent (6 × 131072 = 786432 gas)
  but easier to miss in source review.
- **H5 (2026-12-14).** Partial remediation on the full-bundle
  admission path may leave `eth/72` elided-bundle ingress or
  stateless txpool validation unenforced at the 6-blob cap while
  falling back to the Osaka per-block limit (`9`).

## Findings

### geth

**Confirmed spec-aligned at all three checkpoints (May 2026; re-verified 2026-12-14).**

  * Constant: `vendor/go-ethereum/params/protocol_params.go:208`
    `BlobTxMaxBlobs = 6` (was line 185 in May 2026).
  * Submission (`eth_sendTransaction` / `eth_sendRawTransaction`):
    `vendor/go-ethereum/internal/ethapi/transaction_args.go:129-131`
    — `setDefaults()` rejects when
    `args.BlobHashes != nil && len(args.BlobHashes) > params.BlobTxMaxBlobs`
    with `"too many blobs in transaction (have=%d, max=%d)"`.
    Signed raw transactions (`eth_sendRawTransaction`) enter
    `blobpool`, which runs `txpool.ValidateTransaction`.
  * Network / txpool: `vendor/go-ethereum/core/txpool/validation.go:48,172-174`
    — `ValidateTransaction` calls `validateBlobSidecar()`, which
    checks `if len(hashes) > opts.MaxBlobCount` and rejects with
    `ErrTxBlobLimitExceeded` (`blobpool.go:77,1682` sets
    `MaxBlobCount: params.BlobTxMaxBlobs`). Additionally,
    `vendor/go-ethereum/eth/handler_eth.go:105` bounds eth/72
    cell counts using `params.BlobTxMaxBlobs*kzg4844.CellsPerBlob`.
  * Block: `vendor/go-ethereum/core/state_transition.go:648-650`
    (was line 438 in May 2026) — fork-gated check
    `if rules.IsOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs`
    returning `ErrTooManyBlobs`.

### besu

**Confirmed spec-aligned via unified gas-cap mechanism (May 2026; re-verified 2026-12-14).**

  * Constant: `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/OsakaTargetingGasLimitCalculator.java:40`
    `private static final int PROTOCOL_MAX_BLOBS_PER_TRANSACTION = 6;`
    (renamed from `DEFAULT_MAX_BLOBS_PER_TRANSACTION` in May 2026).
    Lines 81–94 clamp `protocolMaxBlobsPerTx = Math.min(PROTOCOL_MAX_BLOBS_PER_TRANSACTION, maxBlobsPerBlock)`
    and set `transactionBlobGasLimitCap = blobGasPerBlob * protocolMaxBlobsPerTx`
    (6 × 131072 = 786432 gas; 7 blobs = 917504 → reject), clamping any
    higher `--max-blobs-per-transaction` builder option back down.
  * Submission & network: `MainnetTransactionValidator.java:125-137`
    delegates to `MainnetBlobsValidator.validateBlobTransaction()`
    (`MainnetBlobsValidator.java:127-132`), which rejects when
    `blobGasCost > gasLimitCalculator.transactionBlobGasLimitCap()`
    with `TransactionInvalidReason.TOTAL_BLOB_GAS_TOO_HIGH`.
  * Block: `EngineNewPayloadV3.java:188-214` enforces
    `transactionBlobGasUsed > transactionBlobGasLimitCap` directly on
    engine payload validation (`RpcErrorType.INVALID_BLOB_COUNT`),
    `MainnetBlobsValidator` runs in block validation, and
    `BlobSizeTransactionSelector.java:72` + `TransactionPool.java:723`
    enforce `blockBuilderTransactionBlobGasLimit()` (<= protocol cap).

### erigon

**Confirmed spec-aligned at submission/network and block (May 2026; re-verified 2026-12-14).**

  * Constant: `vendor/erigon/execution/protocol/params/protocol.go:204`
    `MaxBlobsPerTxn = 6` (was line 195 in May 2026).
  * Submission/network: `vendor/erigon/txnprovider/txpool/pool.go:1533-1535`
    (was line 1087 in May 2026) in `validateBlobTxn`:
    `if blobCount > min(params.MaxBlobsPerTxn, int(p.GetMaxBlobsPerBlock()))`
    returns `txpoolcfg.TooManyBlobs`. Both `eth_sendRawTransaction`
    and devp2p txpool ingress pass through `TxPool`. Also
    `vendor/erigon/rpc/jsonrpc/eth_fill_transaction.go:102,200`
    checks `n > params.MaxBlobsPerTxn`.
  * Block: `vendor/erigon/execution/protocol/txn_executor.go:268-270`
    fork-gated check `if rules.IsOsaka && len(st.msg.BlobHashes()) > params.MaxBlobsPerTxn`
    returning `ErrTooManyBlobs`.

### evm2

**Confirmed spec-aligned across `evm2` execution and `reth` submission/network/block pipelines (2026-12-14; replaces legacy `revm` + `reth` findings).**

In the May 2026 audit, `reth` used `bluealloy/revm`; on the 2026-12-13 pin, `reth` executes via `alloy-rs/evm2` v1.0.0. Both `evm2` and `reth` enforce the 6-blob-per-tx limit:

  * **EVM (`vendor/evm2`):**
    * `vendor/evm2/crates/evm2/src/version/mod.rs:137-145`:
      `base_max_blobs_per_tx(spec_id)` sets `max_blobs_per_tx` to
      `MAX_BLOBS_PER_BLOCK_DENCUN` (`6`) for Osaka+ (and Cancun),
      while Prague (non-Osaka) uses `9`.
    * `vendor/evm2/crates/evm2/src/ethereum/eip4844.rs:54,159-170`:
      `validate_blobs(&tx.blob_versioned_hashes, req.host.version().max_blobs_per_tx)?`
      rejects `blobs.len() > max_blobs` with
      `HandlerError::TooManyBlobs { have, max }`.
    * `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:123`:
      block execution surfaces `HandlerError::TooManyBlobs` as a
      block validation error.
  * **Client pipelines (`vendor/reth`):**
    * Constant / chainspec: `vendor/reth/crates/chainspec/src/spec.rs:2983,2991,3000`
      and `alloy_eips::eip7594::MAX_BLOBS_PER_TX_FUSAKA` (`6`);
      `vendor/reth/crates/ethereum/evm/src/lib.rs:321-324` propagates
      `blob_params.max_blobs_per_tx` into `evm2`'s `Version::max_blobs_per_tx`.
    * Submission/network (`txpool`): `vendor/reth/crates/transaction-pool/src/validate/eth.rs:630-639`
      checks `if blob_count > max_blob_count` (where
      `fork_tracker.max_blob_count()` is initialized at lines
      1177–1180 and updated on head updates at lines 978–984 from
      `blob_params.max_blobs_per_tx`), rejecting with
      `Eip4844PoolTransactionError::TooManyEip4844Blobs { have, permitted }`.
    * Network (`eth/72` unverified blob store):
      `vendor/reth/crates/net/network/src/transactions/blob/unverified.rs:101`
      explicitly rejects `hashes.len() > MAX_BLOBS_PER_TX_FUSAKA as usize`
      before storing unverified EIP-7594 blob bodies.
    * Block production & validation: `vendor/reth/crates/ethereum/payload/src/lib.rs:252-259,321-343,376`
      tracks `block_blob_count + tx_blob_count > max_blob_count` and
      executes each tx through `builder.execute_transaction(tx)`
      (`evm2`), enforcing `version.max_blobs_per_tx` (`6`).

### ethrex

**Confirmed STILL spec-VIOLATING on elided network-ingress / submission (2026-12-14; partial remediation since May 2026).**

  * Constants:
    * `vendor/ethrex/crates/vm/levm/src/constants.rs:78`:
      `pub const MAX_BLOB_COUNT_TX: usize = 6;` (was line 67 in May 2026).
    * `vendor/ethrex/crates/common/types/constants.rs:35`:
      `pub const MAX_BLOB_COUNT: usize = 6;` (`MAX_BLOB_COUNT_ELECTRA = 9` at line 37).
  * Block execution / validation (spec-aligned):
    * `vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:805-811`
      (was lines 630–642 in May 2026): fork-gated check
      `if vm.env.config.fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT_TX`
      returning `TxValidationError::Type3TxBlobCountExceeded`. Fires
      during both block building and `engine_newPayload*` validation.
  * **Submission / network full-bundle path (NOW REMEDIATED on 2026-12-13 pin):**
    * In May 2026, neither `BlobsBundle::validate_cheap` nor
      `validate_transaction` checked the per-tx 6-blob limit.
    * On the 2026-12-13 pin, `BlobsBundle::validate_cheap`
      (`vendor/ethrex/crates/common/types/blobs_bundle.rs:211-215`)
      now enforces:
      ```rust
      // EIP-7594: a single transaction may carry at most MAX_BLOB_COUNT (6) blobs,
      // independent of the higher per-block limit.
      if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT {
          return Err(BlobsBundleError::MaxBlobsExceeded);
      }
      ```
      `add_blob_transaction_to_pool_inner` (`blockchain.rs:8503`)
      and eth/68–71 `PooledTransactions::validate_requested`
      (`networking/p2p/rlpx/eth/transactions.rs:499`) call
      `validate_cheap`, so standard full-blob `eth_sendRawTransaction`
      and eth/68–71 P2P txs with >6 blobs are now rejected in Osaka+.
  * **Residual active violation — elided-bundle ingress / submission (NOT enforced):**
    1. `add_blob_transaction_to_pool_inner`
       (`vendor/ethrex/crates/blockchain/blockchain.rs:8499-8501`)
       dispatches to `blobs_bundle.validate_elided(transaction, fork)?`
       whenever `blobs_bundle.blobs.is_empty() && !blobs_bundle.commitments.is_empty()`.
    2. `BlobsBundle::validate_elided`
       (`vendor/ethrex/crates/common/types/blobs_bundle.rs:258-284`)
       checks ONLY `if blob_count > max_blobs_per_block(fork)` at line
       270, where `max_blobs_per_block(Fork::Osaka)` (`blobs_bundle.rs:371-376`)
       returns `MAX_BLOB_COUNT_ELECTRA` (**`9`**, NOT `6`). It omits
       the `if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT` guard
       that was added to `validate_cheap`.
    3. On **eth/72** (`PooledTransactions72`,
       `vendor/ethrex/crates/networking/p2p/rlpx/eth/eth72/transactions.rs:373-414,440-442`),
       `validate_requested` does not call `validate_cheap` or
       `validate_elided`, and `handle()` calls
       `add_blob_transaction_to_pool`, routing directly into
       `validate_elided`.
    4. Even on **`eth_sendRawTransaction`**,
       `WrappedEIP4844Transaction::decode_unfinished`
       (`vendor/ethrex/crates/common/types/transaction.rs:492-525`)
       accepts an elided wrapper (`wrapper_version = Some(1)`,
       `blobs = []`, 7–9 `commitments` and `128 * N` `proofs`), and
       `SendRawTransactionRequest::handle_typed`
       (`networking/rpc/eth/transaction.rs:1401-1408`) passes it to
       `add_local_blob_transaction_to_pool`, hitting `validate_elided`
       and bypassing `validate_cheap`.
    5. `validate_transaction_stateless`
       (`vendor/ethrex/crates/blockchain/blockchain.rs:9325-9564`)
       still has no `blob_versioned_hashes.len() > MAX_BLOB_COUNT_TX`
       check, and `mempool.add_blob_transaction` (`mempool.rs:1041-1205`)
       does not check blob count either.

Thus, a 7-, 8-, or 9-blob elided transaction (Osaka+, valid sender balance/nonce/gas, matching commitments & versioned hashes, `wrapper_version = 1`, `blobs = []`) is admitted into `ethrex`'s mempool over eth/72 `PooledTransactions72` (and via elided RPC wrapper) while all five peer clients reject >6 blobs at both RPC submission and network ingress. **Consensus impact remains NONE**: `Cells::decode` (`cells.rs:35,263`) bounds cell vectors to `MAX_BLOB_COUNT * CELLS_PER_EXT_BLOB`, and `default_hook.rs:805-811` rejects >6 blobs during both block production and `engine_newPayload*` validation.

### nethermind

**Confirmed spec-aligned via unified gas-cap mechanism (May 2026; re-verified 2026-12-14).**

  * Constant: `vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7594Constants.cs:11`
    `public const int MaxBlobsPerTx = 6;`.
  * `ReleaseSpec.cs:115` (was line 107 in May 2026) exposes
    `MaxBlobsPerTx => IsEip7594Enabled ? Math.Min(Eip7594Constants.MaxBlobsPerTx, MaxBlobCount) : MaxBlobCount`,
    and `SpecGasCosts.cs:105` computes `MaxBlobGasPerTx = spec.MaxBlobsPerTx * Eip4844Constants.GasPerBlob`.
  * All three checkpoints: `BlobFieldsTxValidator.ValidateBlobGasLimits(int txBlobCount, IReleaseSpec spec)`
    (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs:475-494`,
    plus `MaxBlobCountBlobTxValidator` at lines 497–513 and
    `FrameTxFieldsTxValidator` at line 276) checks `txBlobGas > maxBlobGasPerTx`,
    and is invoked across RPC (`BlobTransactionForRpc.cs:88,157`),
    txpool/network, and block validation. Additionally,
    `Eth72ProtocolHandler.GetMaxCellsPerTransaction`
    (`Eth72ProtocolHandler.cs:1680-1690`) bounds eth/72 cells to
    `MaxBlobsPerTx * BlobCellMask.CellCount`.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth (`evm2`) |
|---|---|---|---|---|---|---|---|
| Constant value = 6 | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Submission rejection (full wrapper, length > 6) | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | ✓ | ✓ |
| Submission rejection (elided wrapper, length 7–9) | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | **✗** | ✓ |
| Network-ingress rejection (eth/68–71 full) | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | ✓ | ✓ |
| Network-ingress rejection (eth/72 elided, length 7–9) | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | **✗** | ✓ |
| Block-validation rejection | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | ✓ | ✓ |
| Boundary: length=6 accepted | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Boundary: length=7 rejected (block) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

The "(gas)" annotation marks clients that enforce via the unified blob-gas-per-tx cap rather than a direct count check. Mathematically equivalent to the count check (6 × `GAS_PER_BLOB` = 786432).

## Empirical tests

  * **F1 — Submission boundary (full wrapper).**
    * **Pre-state:** Osaka-active chain; funded EOA `sender` (balance ≥ 10 ETH, nonce = 0).
    * **Trigger:** `eth_sendRawTransaction` with signed Type-3 tx (`wrapper_version = 1`, non-empty `blobs`) carrying 6 blobs (F1a) vs. 7 blobs (F1b) with valid commitments, cell proofs, and versioned hashes.
    * **Per-client expected outcome:** All 6 clients accept 6 blobs (F1a) and reject 7 blobs (F1b) at RPC submission (including `ethrex` via `BlobsBundle::validate_cheap` on the 2026-12-13 pin).
    * **Divergence claim:** None on F1; validates baseline boundary and error-code interop.

  * **F2 — Network ingress / submission (eth/72 elided wrapper, 7 blobs).**
    * **Pre-state:** Osaka-active chain; funded EOA `sender` (balance ≥ 10 ETH, nonce = 0); peers connected via `eth/72`.
    * **Trigger:** Deliver a `PooledTransactions72` message (or crafted `eth_sendRawTransaction` raw bytes `0x03 || rlp([tx, 0x01, [], commitments[7], cell_proofs[7*128]])`) containing 7 valid `blob_versioned_hashes`, 7 commitments, 896 cell proofs, and `blobs = []`.
    * **Per-client expected outcome:** `geth`, `besu`, `erigon`, `nethermind`, and `reth` reject at network ingress / RPC (`blobs.len() != hashes.len()` or `hashes.len() > 6`). `ethrex` accepts into its mempool (`validate_elided` permits up to `max_blobs_per_block(Fork::Osaka) = 9`, and `validate_transaction_stateless` does not check `blob_versioned_hashes.len()`).
    * **Divergence claim:** Mempool / network-ingress divergence only (`ethrex` admits a 7–9 blob tx over eth/72 while 5 peers reject). State/receipts/requests/withdrawals roots do NOT diverge because block production and `engine_newPayload` reject it in F3.

  * **F3 — Block validation (7-blob tx in block body).**
    * **Pre-state:** Osaka-active chain; funded EOA `sender` (balance ≥ 10 ETH, nonce = 0).
    * **Trigger:** Construct a block payload containing a signed Type-3 tx with 7 valid `blob_versioned_hashes` and submit via `engine_newPayloadV4`.
    * **Per-client expected outcome:** All 6 clients reject the payload (`INVALID`): `geth` (`state_transition.go:648`), `besu` (`EngineNewPayloadV3.java:210`), `erigon` (`txn_executor.go:268`), `reth`/`evm2` (`eip4844.rs:54`), `ethrex` (`default_hook.rs:805`), `nethermind` (`TxValidator.cs:493`).
    * **Divergence claim:** None — consensus roots remain identical across all 6 clients.

  * **F4 — Constant and enforcement-site static-analysis probe.**
    Implemented in `items/185/probe/check_blob_per_tx_limit.py`.

### Empirical anchor (2026-12-14)

`items/185/probe/check_blob_per_tx_limit.py` cross-checks each client's canonical constant (`6`), verifies enforcement-site presence across the 2026-12-13 pins, and explicitly inspects `ethrex`'s `BlobsBundle::validate_elided` for the missing `MAX_BLOB_COUNT` (`6`) guard.

Run:

```
$ python3 items/185/probe/check_blob_per_tx_limit.py

=== Constant cross-check (must equal 6) ===

  PASS  geth            BlobTxMaxBlobs = 6
        protocol_params.go:208:  BlobTxMaxBlobs                     = 6

  PASS  besu            PROTOCOL_MAX_BLOBS_PER_TRANSACTION = 6
        OsakaTargetingGasLimitCalculator.java:40:  private static final int PROTOCOL_MAX_BLOBS_PER_TRANSACTION = 6;

  PASS  erigon          MaxBlobsPerTxn = 6
        protocol.go:204:  MaxBlobsPerTxn                 = 6                                              // https://github.com/ethereum/EIPs/pull/9981

  PASS  evm2/reth       max_blobs_per_tx: 6
        spec.rs:2983:  max_blobs_per_tx: 6,

  PASS  ethrex          MAX_BLOB_COUNT_TX: usize = 6
        constants.rs:78:  pub const MAX_BLOB_COUNT_TX: usize = 6;

  PASS  nethermind      MaxBlobsPerTx = 6
        Eip7594Constants.cs:11:  public const int MaxBlobsPerTx = 6;

=== Enforcement-checkpoint presence ===

--- geth ---
  PASS  [submission               ]  transaction_args.go::setDefaults
        transaction_args.go:129:  if args.BlobHashes != nil && len(args.BlobHashes) > params.BlobTxMaxBlobs {
  PASS  [network                  ]  txpool/validation.go::ValidateTransaction
        validation.go:48:  MaxBlobCount int      // Maximum number of blobs allowed per transaction
  PASS  [block                    ]  state_transition.go preCheck
        state_transition.go:648:  if rules.IsOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs {

--- besu ---
  PASS  [submission/network/block ]  OsakaTargetingGasLimitCalculator (unified gas cap)
        OsakaTargetingGasLimitCalculator.java:46:  private final long transactionBlobGasLimitCap;

--- erigon ---
  PASS  [submission/network       ]  txnprovider/txpool/pool.go
        pool.go:1533:  if blobCount > min(params.MaxBlobsPerTxn, int(p.GetMaxBlobsPerBlock())) {
  PASS  [block                    ]  execution/protocol/txn_executor.go
        txn_executor.go:268:  if rules.IsOsaka && len(st.msg.BlobHashes()) > params.MaxBlobsPerTxn {

--- evm2/reth ---
  PASS  [submission/network       ]  transaction-pool/src/validate/eth.rs
        eth.rs:630:  let max_blob_count = self.fork_tracker.max_blob_count();
  PASS  [network (blob store)     ]  net/network/src/transactions/blob/unverified.rs
        unverified.rs:13:  MAX_BLOBS_PER_TX_FUSAKA,
  PASS  [block (evm2)             ]  evm2/src/ethereum/eip4844.rs::validate_blobs
        eip4844.rs:54:  validate_blobs(&tx.blob_versioned_hashes, req.host.version().max_blobs_per_tx)?;

--- ethrex ---
  PASS  [submission/network (full)]  blobs_bundle.rs::validate_cheap
        blobs_bundle.rs:213:  if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT {
  PASS  [block                    ]  default_hook.rs::handle_pre_execution_validations
        default_hook.rs:799:  return Err(TxValidationError::Type3TxBlobCountExceeded {
  GAP   [network (eth/72 elided)   ]  blobs_bundle.rs::validate_elided
        Only checks max_blobs_per_block(fork) (9 in Osaka), missing MAX_BLOB_COUNT (6)

--- nethermind ---
  PASS  [submission/network/block ]  Nethermind.Consensus/Validators/TxValidator.cs
        TxValidator.cs:276:  ValidationResult blobGasLimitResult = BlobFieldsTxValidator.ValidateBlobGasLimits(blobVersionedHashes.Length, releaseSpec);

Done. Checks: 19  Failures: 0
```

## Conclusion

**Source-level re-verified 2026-12-14 on the 2026-12-13 pins. Confirmed 5-vs-1 split (`splits: [ethrex]`, `impact: contained`) remains active despite partial upstream remediation in `ethrex`.**

EIP-7594 is live on mainnet from Fusaka / Osaka activation (2025-12-03). All six clients enforce the 6-blob-per-tx cap during block production and `engine_newPayload` validation, so **consensus is preserved across all six clients** (no chain-split vector).

  * **geth / besu / erigon / nethermind / reth (`evm2`)** — spec-aligned
    on all three mandated checkpoints (submission, network ingress including
    eth/72, and block execution).
  * **ethrex** — partially remediated since May 2026: `BlobsBundle::validate_cheap`
    (`blobs_bundle.rs:213`) now rejects `> MAX_BLOB_COUNT` (`6`) in Osaka+ for
    full-blob RPC submissions and eth/68–71 `PooledTransactions`. However,
    `BlobsBundle::validate_elided` (`blobs_bundle.rs:258-284`, used by eth/72
    `PooledTransactions72` and elided RPC wrappers) still enforces only
    `max_blobs_per_block(fork)` (`9` in Osaka), and
    `validate_transaction_stateless` (`blockchain.rs:9325-9564`) still omits a
    per-tx blob count check. Thus an eth/72 peer (or elided RPC payload) can
    still admit a 7–9 blob tx into `ethrex`'s mempool, leaving a
    relay-interop / mempool-slot DoS surface caught only later at block-build or
    `newPayload` execution (`default_hook.rs:805-811`).

The remaining fix in `ethrex` is adding the Osaka `MAX_BLOB_COUNT` check to `BlobsBundle::validate_elided()` (`blobs_bundle.rs:270`) and/or `validate_transaction_stateless()` (`blockchain.rs:9325`):

```rust
if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT {
    return Err(BlobsBundleError::MaxBlobsExceeded);
}
```
