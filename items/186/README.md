---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [108, 121, 122]
eips: [EIP-4844, EIP-7594]
splits: []
# main_md_summary: blob-devnet-0 introduces a new EL engine API method `engine_hasBlobs(hashes) -> []bool` that returns per-hash availability (replacing the existing `int` count from `AvailableBlobs`). Currently only on Marius's `MariusVanDerWijden/go-ethereum:has-blobs` fork (commit 3eb92f8b). No upstream spec, no other client implementation. Pre-spec tracking: cross-client audit not actionable until at least 2 clients implement OR upstream spec text lands.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 186: engine_hasBlobs — partial-blob availability EL API

## Summary

blob-devnet-0 (PeerDAS / partial-cells testnet) drives a new
EL engine API method that returns per-hash blob availability:

```
engine_hasBlobs(hashes []common.Hash) -> []bool
```

This replaces the existing internal API contract of
`BlobPool.AvailableBlobs(hashes)`, which previously returned a
single `int` count of available blobs. The new shape lets the
CL ask the EL "for each of these specific blobs, do you have
it?" rather than just "how many of these do you have?" — a
necessary precondition for partial-cells DA where the CL needs
to know which specific blobs are missing to drive sampling.

Currently this is **only on Marius's experimental fork**:

  * `MariusVanDerWijden/go-ethereum:has-blobs` commit
    `3eb92f8b7ced8479c9ac0abe64464692074bbad7` adds
    `func (api *ConsensusAPI) HasBlobs(hashes []common.Hash) ([]bool, error)`
    at `eth/catalyst/api.go`, plus the underlying
    `BlobPool.AvailableBlobs` return-type change at
    `core/txpool/blobpool/blobpool.go:1532-1545` (`int → []bool`).

No other client (besu, erigon, reth, revm, ethrex, nethermind)
has any `engine_hasBlobs` or `HasBlobs` reference in their
source trees as of 2026-05-10 — confirmed via `gh search code`
across each upstream main branch.

There is also no upstream spec PR for `engine_hasBlobs` in
`ethereum/execution-apis` as of 2026-05-10. The method is
experimental, not standardised.

## Question

Once upstream spec text lands and other clients implement:

  1. What's the canonical `engine_hasBlobs` signature? Per-hash
     `[]bool`, or a more elaborate response (e.g. `[]Optional<Cell>`
     for partial-cells)?
  2. What error codes are returned for empty/oversized requests?
  3. Is there a max batch size (analogous to `getBlobsV2`'s 128)?
  4. Cross-client behaviour: when the EL has the blob in the
     mempool but the CL hasn't seen it yet — is "available"
     true or false?
  5. EIP-4844 + EIP-7594 partial-cells composition: does
     `available = true` mean "have all cells" or "have any cells"?
     Spec interpretation needed.

## Hypotheses

- **H1.** The method will be standardised in a follow-up
  `ethereum/execution-apis` PR. Marius's fork is the
  reference implementation.
- **H2.** When standardised, all six clients implement using a
  similar pattern (per-hash bool array). Naming may diverge
  (`engine_hasBlobs` vs. `engine_blobAvailability` vs. similar);
  the JSON-RPC method name is the most likely divergence.
- **H3.** Edge case: how each client handles a request with 0
  hashes, > 128 hashes, duplicate hashes, or invalid versioned-
  hash bytes. Likely 4-vs-2 splits possible.
- **H4.** Composition with `engine_getBlobsV2`: the existing
  `getBlobs` method already returns `(blob, proof)` pairs.
  `hasBlobs` could be re-derivable as `getBlobs` with
  per-element null checking. Why both? Performance: `hasBlobs`
  only checks presence, no proof transfer. Some clients may
  optimise differently.

## Findings

### geth

**Marius's `has-blobs` fork only as of 2026-05-10.** Upstream
`ethereum/go-ethereum` does not have `engine_hasBlobs`. The
fork's implementation:

  * `core/txpool/blobpool/blobpool.go:1532-1545`
    `AvailableBlobs(vhashes)` returns `[]bool` (per-hash) instead
    of `int` (count). Caller-incompatible signature change.
  * `eth/catalyst/api.go:660-664` adds
    `func (api *ConsensusAPI) HasBlobs(hashes []common.Hash) ([]bool, error)`
    as an exported engine API method.
  * `eth/catalyst/api.go:613` updates the existing `getBlobs`
    caller to use `len(api.eth.BlobTxPool().AvailableBlobs(hashes))`
    to preserve the previous count semantics.

### besu

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `hyperledger/besu` upstream main per
`gh search code`.

### erigon

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `erigontech/erigon` upstream main.

### revm

**Not implemented as of 2026-05-10.** revm doesn't host
engine-API code (that lives in reth); reth's
`paradigmxyz/reth` upstream main has no `engine_hasBlobs` /
`HasBlobs` reference per `gh search code`.

### ethrex

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `lambdaclass/ethrex`.

### nethermind

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `NethermindEth/nethermind` upstream
main per `gh search code`.

## Cross-reference table

| Aspect | spec | geth (has-blobs fork) | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| `engine_hasBlobs` method exists | not yet specified | ✓ (exper.) | ✗ | ✗ | ✗ | ✗ | ✗ |
| `AvailableBlobs` returns `[]bool` (per-hash) | not yet specified | ✓ (exper.) | ✗ | ✗ | ✗ | ✗ | ✗ |

The "not yet specified" rows reflect the pre-spec state;
once `ethereum/execution-apis` lands a PR, the cells fill
with concrete observations.

## Empirical tests

Once an upstream spec PR lands and at least 2 clients
implement:

  * **F1 — Method signature cross-check.** Static-analysis
    probe verifying the JSON-RPC method name and result shape
    across each client's engine API definition.
  * **F2 — Boundary cases.** 0-hash request, > 128-hash request,
    duplicate hashes, invalid hashes. Per-client behaviour
    comparison.
  * **F3 — Available-hash semantics.** A blob present in mempool
    but never broadcast vs. a blob received via gossip vs. a
    blob in the just-finalized block — does `hasBlobs` return
    true for all three? Per-client.
  * **F4 — Partial-cells interaction.** Once partial-cells DA
    spec lands, what does `available = true` mean (any cells
    vs. all cells vs. enough cells)?

These can't run today because only one client (and an
experimental fork at that) implements the method.

## Conclusion

**Drafting — pre-spec, pre-implementation.** The method is
experimental, currently only in Marius's `has-blobs` fork. No
upstream spec PR. No other-client implementation.

This item is the **tracking handle** for `engine_hasBlobs`:

  * If upstream `ethereum/execution-apis` adds a spec PR, this
    item moves to source-code-review against the spec.
  * If other clients implement (independent of spec), this
    item moves to cross-client divergence audit.
  * If the experiment is abandoned (the partial-cells DA
    approach changes shape), this item closes as `final` /
    `impact: none`.

Re-open / advance trigger: any upstream PR mentioning
`engine_hasBlobs` or `engine_blobAvailability`, OR any
non-Marius implementation surfaces.

Status remains `drafting`; impact `unknown`.
