---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [127, 137]
eips: [EIP-4844, EIP-7594]
splits: []
# main_md_summary: EIP-7594 §"Specification" mandates a 6-blob-per-tx limit. Clients MUST enforce at three checkpoints — tx submission, network ingress, block processing. geth has `BlobTxMaxBlobs = 6` at params/protocol_params.go:185; nethermind has `MaxBlobsPerTx` per spec. Cross-client enforcement consistency unverified — three checkpoints × six clients = 18 enforcement sites.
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

EIP-7594 §"Specification" mandates:

> Additionally, a limit of 6 blobs per transaction is introduced.
> Clients MUST enforce this limit when validating blob transactions
> at submission time, when received from the network, and during
> block production and processing.

This is the only EL-side change explicitly in the EIP-7594 spec
(the rest is CL/networking). Three enforcement checkpoints:

  1. **Submission** — when a tx enters the local mempool via JSON-RPC
     `eth_sendRawTransaction` or `txpool_*` admin endpoints.
  2. **Network ingress** — when a tx is received via devp2p
     (`Transactions`, `PooledTransactions`, `NewPooledTransactionHashes`).
  3. **Block production / processing** — when assembling a payload
     (proposer side) and when validating a payload received via
     `engine_newPayload*` (everyone else).

Each of the six clients has three potential enforcement sites; a
client that misses one becomes a network-level interop surface
(accepts via mempool but rejects via newPayload, or vice versa).

The limit is implemented in geth at
`vendor/go-ethereum/params/protocol_params.go:185`
(`BlobTxMaxBlobs = 6`) and exposed via `MaxBlobCount: maxBlobsPerTx`
in the BlobPool config. Nethermind has `MaxBlobsPerTx` exposed
through its `IReleaseSpec`. Per-client enforcement-site mapping
is the audit deliverable.

This composes with item #127 (ethrex's 0x02-prefix-blob versioned
hash bug, already final) and #137 (intrinsic gas / EIP-2930
access-list interaction).

## Question

For a blob tx with `blob_versioned_hashes.length > 6`:

  1. Does each client reject at JSON-RPC submission?
  2. Does each client reject at devp2p ingress?
  3. Does each client reject at block-production / block-validation?
  4. Are the rejection error codes consistent (interop)?
  5. What about `length == 6` and `length == 7` — boundary
     cases?

## Hypotheses

- **H1.** All six clients enforce the limit at the txpool (both
  submission and network ingress) — the existing EIP-4844 max-blob
  validation likely covers this with a single constant change
  from `MaxBlobsPerBlock` (= 6 today on Cancun, 9 on Pectra) to
  the new EIP-7594 per-tx limit.
- **H2.** Block-validation enforcement may be inherited from
  EIP-4844's per-block check rather than a per-tx check; some
  clients may NOT have the per-tx check on the block path,
  making block validation accept what the mempool would reject.
- **H3.** Boundary divergence: at length=6 (the limit), all six
  accept. At length=7, all reject. Off-by-one bugs (length=6
  rejects somewhere, or length=7 accepts somewhere) are the
  most likely divergence vector.
- **H4.** The constant naming differs across clients
  (`BlobTxMaxBlobs`, `MaxBlobsPerTx`, `MAX_BLOBS_PER_TX`,
  `kMaxBlobsPerTx`) — verify each client uses 6, not 9 (the
  per-block Pectra limit) or some other value.

## Findings

### geth

**TBD** — verification needed. Mapping starting points:
  * `vendor/go-ethereum/params/protocol_params.go:185`
    `BlobTxMaxBlobs = 6` constant.
  * `vendor/go-ethereum/core/txpool/blobpool/blobpool.go:1241`
    `MaxBlobCount: maxBlobsPerTx` in pool config.
  * `vendor/go-ethereum/core/txpool/validation.go` (or similar)
    for tx-level blob count check.
  * Block-level: `vendor/go-ethereum/core/block_validator.go` or
    `state_transition.go` for the per-block check.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. revm itself doesn't host
mempool / txpool code; the blob-tx limit is enforced in
reth's transaction pool.

### reth

**TBD** — verification needed. Mapping:
`vendor/reth/crates/transaction-pool/` for the validation
pipeline; wrapper validation likely in `validate.rs`.

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — verification needed. Mapping:
  * `vendor/nethermind/src/Nethermind/Nethermind.TxPool.Test/TxPoolTests.Blobs.cs:1146`
    confirms `provider.GetSpec(_blockTree.Head!.Header).MaxBlobsPerTx`
    is exposed via `IReleaseSpec`.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Constant value = 6 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Submission rejection (length > 6) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Network-ingress rejection | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Block-validation rejection | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Boundary: length = 6 accepted | required | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — Submission boundary.** `eth_sendRawTransaction` with a
    blob tx whose `blob_versioned_hashes` has length 6 (accept)
    and length 7 (reject). Per-client error code comparison.
  * **F2 — Network ingress boundary.** Same shapes but submitted
    via `Transactions` over devp2p; verify each client rejects
    length=7 before relaying.
  * **F3 — Block validation.** Construct a block containing a
    blob tx with length=7; submit via `engine_newPayloadV4`.
    All six clients must reject. If any accepts, that's a
    consensus split.
  * **F4 — Constant value sanity.** Static-analysis probe (Python,
    same pattern as #175) that asserts each client's
    blob-per-tx constant is exactly 6. Off-by-one would surface
    here.

F4 is the cheapest first pass.

## Conclusion

**Drafting.** Per-client mapping needed. The constant likely
matches across clients (it's spec-mandated as 6); the open
question is enforcement-checkpoint coverage at all three sites.

A client that enforces only at submission but not at block
validation would accept a 7-blob tx in a block from a malicious
proposer — a real consensus risk. A client that enforces at
block-validation but not at submission would let local senders
craft txs that fail at relay — a relay-interop risk but not
consensus.

Source-code-review pass needed. F4 is the minimum reproducer.
