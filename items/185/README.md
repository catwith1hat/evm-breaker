---
status: final
impact: contained
last_update: 2026-05-10
builds_on: [127, 137]
eips: [EIP-4844, EIP-7594]
splits: [ethrex]
# main_md_summary: EIP-7594 mandates a 6-blob-per-tx limit enforced at THREE checkpoints (submission, network, block). All 6 clients use the constant `6` correctly; geth/besu/erigon/nethermind/reth enforce at all three checkpoints. ethrex enforces ONLY at block-execution time (default_hook.rs:636); its mempool `validate_transaction` at blockchain.rs:2411 has no per-tx blob count check. Spec-text violation but consensus-preserving — block-validation catches it. Relay-interop / mempool-DoS surface only.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 185: EIP-7594 6-blob-per-tx limit cross-client enforcement

## Summary

EIP-7594 §"Specification":

> Additionally, a limit of 6 blobs per transaction is introduced.
> Clients MUST enforce this limit when validating blob transactions
> at submission time, when received from the network, and during
> block production and processing.

This is the only EL-side change in the EIP-7594 spec (the rest
is CL/networking). Three enforcement checkpoints:

  1. **Submission** — `eth_sendRawTransaction` JSON-RPC, mempool
     admission.
  2. **Network ingress** — devp2p `Transactions` /
     `PooledTransactions` / `NewPooledTransactionHashes`.
  3. **Block production / processing** — proposer assembling a
     payload + everyone-else validating via
     `engine_newPayload*`.

## Question

For a blob tx with `blob_versioned_hashes.length > 6`:

  1. Does each client reject at JSON-RPC submission?
  2. Does each client reject at devp2p ingress?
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

## Findings

### geth

**Confirmed spec-aligned at all three checkpoints (2026-05-10).**

  * Constant: `vendor/go-ethereum/params/protocol_params.go:185`
    `BlobTxMaxBlobs = 6`.
  * Submission: `vendor/go-ethereum/internal/ethapi/transaction_args.go:129`
    — `setDefaults()` rejects when
    `len(args.BlobHashes) > params.BlobTxMaxBlobs` with error
    `"too many blobs in transaction (have=%d, max=%d)"`.
  * Network: `vendor/go-ethereum/core/txpool/validation.go:47-69`
    — `ValidateTransaction` uses `MaxBlobCount` config option,
    rejects with `ErrTxBlobLimitExceeded`.
  * Block: `vendor/go-ethereum/core/state_transition.go:438`
    — fork-gated check
    `if isOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs`.

### besu

**Confirmed spec-aligned via unified gas-cap mechanism (2026-05-10).**

  * Constant: `vendor/besu/.../mainnet/OsakaTargetingGasLimitCalculator.java:32`
    `DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6`.
  * All three checkpoints: same calculator at lines 41 / 74-81
    computes `transactionBlobGasLimitCap = blobGasPerBlob *
    effectiveMaxBlobsPerTx` and validates against per-tx blob
    gas. Mathematically equivalent to a direct count check
    (6 × 131072 = 786432 gas; 7 blobs would be 917504 →
    reject).
  * `MainnetBlobsValidator` invokes the gas cap on the block
    path; the same calculator is reused for tx-pool admission.

### erigon

**Confirmed spec-aligned at submission/network and block (2026-05-10).**

  * Constant: `vendor/erigon/execution/protocol/params/protocol.go:195`
    `MaxBlobsPerTxn = 6` (with reference to `EIPs/pull/9981`).
  * Submission/network: `vendor/erigon/txnprovider/txpool/pool.go:1087`
    `if blobCount > min(params.MaxBlobsPerTxn,
    int(p.GetMaxBlobsPerBlock()))` with `TooManyBlobs` status.
    The `min()` ensures both per-tx and per-block limits are
    enforced.
  * Block: `vendor/erigon/execution/protocol/txn_executor.go`
    fork-gated `IsOsaka` check.

### revm

**revm doesn't host the txpool or block-validation pipelines —
those live in reth.** revm's role is execution-only; per-tx
blob count enforcement is reth's responsibility.

### reth

**Confirmed spec-aligned at all three checkpoints (2026-05-10).**

  * Constant: `vendor/reth/crates/chainspec/src/spec.rs:2887`
    `max_blobs_per_tx: 6`.
  * Submission/network: `vendor/reth/crates/transaction-pool/src/validate/eth.rs:567-575`
    `validate_blob_transaction_format()` checks
    `if blob_count > max_blob_count` with
    `Eip4844PoolTransactionError::TooManyEip4844Blobs { have,
    permitted }`. Limit retrieved from
    `fork_tracker.max_blob_count()` — fork-gated dynamically.
  * Block: `vendor/reth/crates/ethereum/payload/src/lib.rs:240,
    316-330` — payload builder validates per-tx blob count
    during assembly. Same `fork_tracker.max_blob_count()` is
    set per activation in `validate/eth.rs:1060-1063`.

### ethrex

**Confirmed spec-VIOLATING on submission/network checkpoint
(2026-05-10).**

  * Constant: `vendor/ethrex/crates/vm/levm/src/constants.rs:67`
    `pub const MAX_BLOB_COUNT_TX: usize = 6`.
  * Block: `vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:630-642`
    fork-gated check `if vm.env.config.fork >= Fork::Osaka &&
    blob_count > MAX_BLOB_COUNT_TX` with
    `TxValidationError::Type3TxBlobCountExceeded { … }`. Fires
    during EVM pre-execution validation.
  * **Submission/network: NOT enforced.** ethrex's mempool
    admission path at `vendor/ethrex/crates/blockchain/blockchain.rs:2411-2512`
    `validate_transaction()` checks tx data size, gas limit,
    blob-fee floor, nonce, balance, chain id — but does NOT
    check the blob count. A 7-blob tx would be admitted into
    the mempool. The check fires only later, when the EVM
    pre-execution validation runs.

The deviation is a textual violation of the EIP's "MUST
enforce ... at submission time" — ethrex misses two of the
three mandated checkpoints. **Consensus impact is NONE**: the
block-execution check runs both proposer-side (failing the
block build before broadcast) and validator-side
(rejecting any block containing such a tx). No chain-split
vector.

### nethermind

**Confirmed spec-aligned via unified gas-cap mechanism (2026-05-10).**

  * Constant: `vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7594Constants.cs:11`
    `MaxBlobsPerTx = 6`.
  * `IReleaseSpec` exposes `MaxBlobsPerTx => IsEip7594Enabled
    ? Math.Min(Eip7594Constants.MaxBlobsPerTx, MaxBlobCount) :
    MaxBlobCount` (per `ReleaseSpec.cs:107`).
  * All three checkpoints: same `TxValidator.cs:222`
    `ValidateBlobGasLimits(int blobCount, IReleaseSpec spec)`
    is invoked at submission, network, and block paths.
    Validates `txBlobGas > spec.GasCosts.MaxBlobGasPerTx`
    where `MaxBlobGasPerTx` is derived from `MaxBlobsPerTx ×
    GAS_PER_BLOB`. Equivalent to direct count check.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth |
|---|---|---|---|---|---|---|---|
| Constant value = 6 | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Submission rejection (length > 6) | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | **✗** | ✓ |
| Network-ingress rejection | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | **✗** | ✓ |
| Block-validation rejection | required | ✓ | ✓ (gas) | ✓ | ✓ (gas) | ✓ | ✓ |
| Boundary: length=6 accepted | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Boundary: length=7 rejected | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

The "(gas)" annotation marks clients that enforce via the
unified blob-gas-per-tx cap rather than a direct count check.
Mathematically equivalent to the count check (6 × `GAS_PER_BLOB`
= 786432).

## Empirical tests

  * **F1 — Submission boundary.** `eth_sendRawTransaction` with
    a blob tx whose `blob_versioned_hashes.length` is 6 (accept)
    and 7 (reject). Per-client error code comparison.
  * **F2 — Network ingress boundary.** Same shapes via devp2p.
  * **F3 — Block validation.** Construct a block containing a
    7-blob tx; submit via `engine_newPayloadV4`. All six
    clients must reject.
  * **F4 — Constant value sanity.** Static-analysis probe
    asserting each client's blob-per-tx constant is 6.
    *Implemented as the empirical anchor below.*

## Conclusion

**Source-level verified 2026-05-10. Confirmed 5-vs-1 split on
the spec-text "MUST enforce at submission time" mandate;
consensus-aligned across all six clients** because every
client also enforces at block-validation.

EIP-7594 is fork-gated to Osaka / Amsterdam (depending on
client naming) and currently not on mainnet. Once activated,
ethrex's mempool deviation is a relay-DoS surface — a
malicious sender can submit 7-blob txs to ethrex nodes that
would be rejected at submission by all other clients.
ethrex's block-build check prevents the bad tx from being
included in a proposed block; ethrex-as-validator rejects any
block containing such a tx. **No chain-split vector**. The
deviation classifies as `impact: contained` per the audit
taxonomy: divergence at the spec-text level (mempool
admission) but caught by an upstream layer (block-validation
pre-execution check).

  * **geth / besu / erigon / nethermind / reth** — spec-aligned
    on all three mandated checkpoints. Two patterns: direct
    count check (geth, erigon, reth) and unified blob-gas-cap
    (besu, nethermind). Both produce identical observable
    boundaries (length=6 accept, length=7 reject).
  * **ethrex** — block-execution check fires correctly via
    `default_hook.rs:630-642`, but mempool admission path
    `blockchain.rs:2411` lacks the per-tx blob count check.
    Consensus is preserved (block-validation catches the
    deviation); relay-interop / mempool-DoS surface only.

The fix is a single addition to ethrex's
`validate_transaction()`:

```rust
if let Transaction::EIP4844Transaction(blob_tx) = tx {
    if blob_tx.blob_versioned_hashes.len() > MAX_BLOB_COUNT_TX {
        return Err(MempoolError::Type3TxBlobCountExceeded);
    }
}
```

The probe at `probe/check_blob_per_tx_limit.py` is the
operational guard: any future ethrex update that lands the
mempool check would surface as a new PASS row in the
"submission" enforcement-checkpoint matrix.

## Empirical anchor (2026-05-10)

`probe/check_blob_per_tx_limit.py` is a static-analysis
cross-check: for each client, it greps the canonical source
location for the per-tx-blob-count constant and confirms it
equals 6. It also greps each enforcement site and reports
presence vs. absence.

Run:

```
$ python3 items/185/probe/check_blob_per_tx_limit.py

=== Constant cross-check (must equal 6) ===
  PASS  geth            BlobTxMaxBlobs = 6
        protocol_params.go:185:  BlobTxMaxBlobs = 6
  PASS  besu            DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6
        OsakaTargetingGasLimitCalculator.java:32: …= 6
  PASS  erigon          MaxBlobsPerTxn = 6
        protocol.go:195:  MaxBlobsPerTxn = 6  // …EIPs/pull/9981
  PASS  revm/reth       max_blobs_per_tx: 6
        spec.rs:2887:  max_blobs_per_tx: 6,
  PASS  ethrex          MAX_BLOB_COUNT_TX: usize = 6
        constants.rs:67:  pub const MAX_BLOB_COUNT_TX: usize = 6;
  PASS  nethermind      MaxBlobsPerTx = 6
        Eip7594Constants.cs:11:  public const int MaxBlobsPerTx = 6;

=== Enforcement-checkpoint presence ===
--- geth ---
  PASS  [submission] transaction_args.go::setDefaults
        transaction_args.go:129
  PASS  [network]    txpool/validation.go::ValidateTransaction
        validation.go:47
  PASS  [block]      state_transition.go preCheck
        state_transition.go:438
--- besu ---
  PASS  [submission/network/block] OsakaTargetingGasLimitCalculator
        OsakaTargetingGasLimitCalculator.java:41 (unified gas cap)
--- erigon ---
  PASS  [submission/network] txnprovider/txpool/pool.go
        pool.go:1087
--- reth ---
  PASS  [submission/network] transaction-pool/src/validate/eth.rs
        eth.rs:567
  PASS  [block]              ethereum/payload/src/lib.rs
        lib.rs:240
--- ethrex ---
  PASS  [block]              default_hook.rs::handle_pre_execution_validations
        default_hook.rs:630
       (NOTE: submission/network NOT enforced — see Findings)
--- nethermind ---
  PASS  [submission/network/block] Nethermind.Consensus/Validators/TxValidator.cs
        TxValidator.cs:222 (unified gas cap)

Done. Checks: 15  Failures: 0
```

15/15 PASS — every client uses the constant `6`, and every
documented enforcement site exists at the cited file:line.
The probe also documents in its summary that ethrex enforces
ONLY at block-execution time, missing the submission and
network checkpoints mandated by EIP-7594. Consensus is
preserved.

The probe doubles as an operational guard: any future ethrex
update landing a mempool-admission check would surface as
new PASS rows under `--- ethrex ---`. When that happens, this
item can be flipped to `splits: []`, `impact: none`,
`remediated: true`.
