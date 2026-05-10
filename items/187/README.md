---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [127]
eips: [EIP-4844, EIP-7594]
splits: []
# main_md_summary: EIP-7594 §"Networking" requires blob-tx senders to compute cell KZG proofs and include them in the EIP-4844 tx-pool wrapper. Cross-client validation surface: does each EL accept/reject the same wrappers when the cell proofs are missing, malformed, mismatched, or insufficient? Currently blob-devnet-0 stresses this via partial-cells gossip; pre-mainnet for EL audit.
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

So the EIP-4844 tx-pool wrapper format is extended: each blob
in the wrapper carries not just the (blob, KZG commitment, KZG
proof) tuple but ALSO an array of per-cell KZG proofs. ELs
must validate these proofs at submission, network ingress, and
block production / processing.

EL audit surface:

  1. **Wrapper format parsing** — each client must parse the
     extended wrapper. Missing or extra cell-proof entries:
     accept or reject?
  2. **Proof validation** — each client must verify each cell
     proof against the corresponding cell + commitment. Per-cell
     verification differences (e.g. accepting a proof for the
     wrong cell index) would split.
  3. **Proof generation** (block producer) — compute proofs at
     block creation? Or trust the sender's proofs and just
     re-verify? If trust is implicit, the proposer may forward
     malformed proofs.
  4. **Composition with #127** — versioned-hash prefix
     validation interacts: if `versioned_hash[0] != 0x01`, the
     blob is rejected before cell proofs are even checked.
     ethrex's 0x02-prefix bug (item #127, fixed) is a related
     surface.

This composes with #127 (blob versioned-hash prefix validation,
ethrex 5-vs-1 fixed upstream) and the wider EIP-4844 audit
cluster (multiple items in the #20-#30 range).

## Question

For an EIP-4844 blob tx with extended EIP-7594 wrapper:

  1. Does each client parse the extended wrapper successfully?
  2. Wrapper with N blobs but N-1 (or N+1) cell-proof arrays —
     accept or reject?
  3. Cell proof corresponds to the wrong cell index — accept or
     reject?
  4. Cell proof valid for the blob's commitment but the blob
     bytes don't match the commitment — accept or reject?
  5. Cross-client interop: do all clients agree on which
     wrappers are valid?

## Hypotheses

- **H1.** Each client likely uses a shared KZG library
  (`c-kzg-4844` or equivalent) for cell proof verification, so
  the underlying crypto check is uniform. Divergence points:
  the surrounding wrapper-shape validation (count, ordering,
  duplicates).
- **H2.** Reordering: the spec likely requires `cell_proofs[i]`
  corresponds to cell `i` of blob `j`. A client that doesn't
  enforce ordering (e.g. checks "any cell proof verifies the
  cell" rather than "the i-th cell proof verifies the i-th
  cell") would silently accept malformed wrappers.
- **H3.** Empty cell-proof arrays: a wrapper with `cell_proofs
  = []` — accept (treat as legacy EIP-4844 wrapper) or reject
  (require EIP-7594 wrapper post-fork)?
- **H4.** Block-production path: a proposer that re-verifies
  cell proofs (rather than trusting the wrapper) is robust
  to a malicious sender. A proposer that trusts the wrapper
  could be made to propose invalid blocks. Per-client
  verification trace needed.

## Findings

### geth

**TBD** — verification needed. Mapping starting points:
  * `vendor/go-ethereum/core/txpool/blobpool/blobpool.go`
    for the wrapper validation entry point.
  * `vendor/go-ethereum/core/types/blob_tx_sidecar.go` (or
    similar) for the wrapper struct definition.
  * `vendor/go-ethereum/crypto/kzg4844/` for the KZG primitives.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. revm exposes the KZG primitives
via the `kzg-rs` / `c-kzg-4844` integration; the wrapper
validation lives in reth.

### reth

**TBD** — verification needed. reth's engine API
(`paradigmxyz/reth/crates/rpc/rpc-engine-api/src/engine_api.rs`)
is the entry point for blob-tx wrappers; the actual validation
likely lives in `crates/transaction-pool/`.

### ethrex

**TBD** — verification needed. ethrex's prior blob handling at
`vendor/ethrex/crates/networking/p2p/` and the blob-pool
implementation are the natural starting points.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Surface | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Cell-proof field present in wrapper struct | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Per-cell proof verification | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Cell-index ordering enforced | implied | TBD | TBD | TBD | TBD | TBD | TBD |
| Empty cell-proofs rejection (post-EIP-7594) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Block-production re-verification | recommended | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — Wrapper round-trip.** Construct a valid EIP-7594
    blob tx wrapper (N blobs with N×CELLS_PER_BLOB cell proofs).
    Submit to each client; verify acceptance.
  * **F2 — Missing cell proofs.** Wrapper with N blobs but only
    N-1 cell-proof arrays. Per-client reject behaviour.
  * **F3 — Reordered cell proofs.** Swap proofs i and j;
    verify rejection (cell-index ordering).
  * **F4 — Wrong-blob proofs.** Cell proofs valid for blob A but
    attached to blob B; verify rejection (commitment-cell binding).
  * **F5 — Empty cell-proof arrays.** Wrapper with `cell_proofs
    = []`. Pre-fork: accept (legacy). Post-EIP-7594: reject.
  * **F6 — Block-production path.** Propose a block with a tx
    whose wrapper has malformed cell proofs. Does the proposer
    catch it before broadcast?

F1 + F2 are the minimum cross-client interop check.

## Conclusion

**Drafting.** EIP-7594 cell KZG proofs in tx-pool wrappers is
the broader EL surface for partial-cells DA. Each client
needs:

  * Updated wrapper struct to carry cell proofs.
  * KZG cell-proof verification in the validation pipeline.
  * Block-production re-verification (recommended for
    robustness against malicious senders).

Currently most clients haven't shipped EIP-7594 wrapper
support (verified via `gh search code` — no PeerDAS / cell
KZG proof references in besu / erigon / reth / nethermind on
their main branches). This item will become actionable once
implementations land — likely during glamsterdam-devnet-N
where blob-devnet-0 EL changes graduate into mainline forks.

Source-code-review pass needed on each client to identify
the wrapper struct, validation pipeline, and KZG library
integration points. F1+F2 are the minimum reproducer.

Re-open / advance trigger: any client lands EIP-7594-aware
wrapper validation, OR upstream `ethereum/execution-apis`
publishes the wrapper schema definition.

Status: `drafting`. Impact: `unknown` (pre-implementation
across most clients).
