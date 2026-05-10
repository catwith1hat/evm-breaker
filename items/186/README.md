---
status: final
impact: none
last_update: 2026-05-10
builds_on: [108, 121, 122]
eips: [EIP-4844, EIP-7594]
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

Currently this lives only on Marius's experimental fork:

  * `MariusVanDerWijden/go-ethereum:has-blobs` commit
    `3eb92f8b7ced8479c9ac0abe64464692074bbad7` adds
    `func (api *ConsensusAPI) HasBlobs(hashes []common.Hash) ([]bool, error)`
    at `eth/catalyst/api.go`, plus the underlying
    `BlobPool.AvailableBlobs` return-type change at
    `core/txpool/blobpool/blobpool.go:1532-1545` (`int → []bool`).

A DRAFT upstream PR exists:

  * `ethereum/go-ethereum#34859` (DRAFT, by MariusVanDerWijden,
    opened 2026-04-30, title "core/catalyst: engine_hasBlobs",
    +2379/-207). Not merged.

No other audited client (besu, erigon, reth, revm, ethrex,
nethermind) carries any `engine_hasBlobs` / `HasBlobs` /
`hasBlobs` reference on its bal-devnet-6 vendor pin —
empirically verified by the negative-existence probe below.

There is no `ethereum/execution-apis` spec PR for
`engine_hasBlobs` as of 2026-05-10. The method is
experimental, not standardised.

## Question

Once upstream spec text lands and other clients implement:

  1. What's the canonical `engine_hasBlobs` signature?
     Per-hash `[]bool`, or a more elaborate response (e.g.
     `[]Optional<Cell>` for partial-cells)?
  2. What error codes are returned for empty / oversized
     requests?
  3. Is there a max batch size (analogous to `getBlobsV2`'s 128)?
  4. Cross-client behaviour: when the EL has the blob in the
     mempool but the CL hasn't seen it yet — is "available"
     true or false?
  5. EIP-4844 + EIP-7594 partial-cells composition: does
     `available = true` mean "have all cells" or "have any
     cells"? Spec interpretation needed.

## Hypotheses

- **H1.** The method will be standardised in a follow-up
  `ethereum/execution-apis` PR. Marius's fork (and #34859) is
  the reference implementation.
- **H2.** When standardised, all six clients implement using a
  similar pattern (per-hash bool array). Naming may diverge
  (`engine_hasBlobs` vs. `engine_blobAvailability`); the
  JSON-RPC method name is the most likely divergence vector.
- **H3.** Edge case: how each client handles a request with 0
  hashes, > 128 hashes, duplicate hashes, or invalid versioned-
  hash bytes. Likely 4-vs-2 splits possible.
- **H4.** Composition with `engine_getBlobsV2`: the existing
  `getBlobs` already returns `(blob, proof)` pairs.
  `hasBlobs` could be re-derivable as `getBlobs` with
  per-element null checking. Why both? Performance:
  `hasBlobs` only checks presence, no proof transfer. Some
  clients may optimise differently (e.g. cache invalidation,
  per-hash mutex granularity).

## Findings

### geth

**No `engine_hasBlobs` on the audited bal-devnet-6 vendor
pin (2026-05-10).** Upstream `ethereum/go-ethereum` master
also lacks it; the only implementation is on
`MariusVanDerWijden/go-ethereum:has-blobs` (commit
3eb92f8b7ced8479c9ac0abe64464692074bbad7):

  * `core/txpool/blobpool/blobpool.go:1532-1545`
    `AvailableBlobs(vhashes)` returns `[]bool` (per-hash)
    instead of `int` (count). Caller-incompatible signature
    change.
  * `eth/catalyst/api.go:660-664` adds
    `func (api *ConsensusAPI) HasBlobs(hashes []common.Hash) ([]bool, error)`
    as an exported engine API method.
  * `eth/catalyst/api.go:613` updates the existing `getBlobs`
    caller to use `len(api.eth.BlobTxPool().AvailableBlobs(hashes))`
    to preserve the previous count semantics.

DRAFT upstream PR `ethereum/go-ethereum#34859` (by
MariusVanDerWijden, opened 2026-04-30, +2379/-207). Not
merged. Reviewer: `raulk` (commented). The PR's wider scope
appears to bundle several blob-pool refactors with the
`engine_hasBlobs` method itself (large diff size).

### besu

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `hyperledger/besu` upstream main per
`gh search code`, and none on the bal-devnet-6 vendor pin per
the probe below.

### erigon

**Not implemented as of 2026-05-10.** No `engine_hasBlobs` /
`HasBlobs` reference in `erigontech/erigon` upstream main.

### revm

**Not implemented as of 2026-05-10.** revm doesn't host
engine-API code (that lives in reth). The reth side's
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

| Aspect | spec | geth (has-blobs fork) | geth (upstream master) | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|---|
| `engine_hasBlobs` method exists | not specified | ✓ (exper.) | ✗ | ✗ | ✗ | ✗ | ✗ | ✗ |
| `AvailableBlobs` returns `[]bool` (per-hash) | not specified | ✓ (exper.) | ✗ (`int` count) | n/a | n/a | n/a | n/a | n/a |
| Upstream PR | n/a | n/a | DRAFT #34859 | none | none | none | none | none |

The "not specified" rows reflect the pre-spec state; once
`ethereum/execution-apis` lands a PR, the cells fill with
concrete observations.

## Empirical tests

Once an upstream spec PR lands and at least 2 clients
implement:

  * **F1 — Method signature cross-check.** Static-analysis
    probe verifying the JSON-RPC method name and result shape
    across each client's engine API definition (same pattern
    as #175).
  * **F2 — Boundary cases.** 0-hash request, > 128-hash
    request, duplicate hashes, invalid hashes. Per-client
    behaviour comparison.
  * **F3 — Available-hash semantics.** A blob present in
    mempool but never broadcast vs. a blob received via
    gossip vs. a blob in the just-finalized block — does
    `hasBlobs` return true for all three? Per-client.
  * **F4 — Partial-cells interaction.** Once partial-cells DA
    spec lands, what does `available = true` mean (any cells
    vs. all cells vs. enough cells)?

These can't run today because only one client (and an
experimental fork at that) implements the method.

## Conclusion

**Source-level audit closed conditional on no audited-client
implementations existing as of 2026-05-10.**

`engine_hasBlobs` is experimental:

  * **Marius's fork** (`MariusVanDerWijden/go-ethereum:has-blobs`
    commit 3eb92f8b) — the reference implementation, used by
    blob-devnet-0.
  * **Upstream geth PR #34859** — DRAFT, +2379/-207, not
    merged.
  * **No execution-apis spec PR.**
  * **No other-client implementation.**

Until either the upstream geth PR merges OR another client
implements OR a spec PR lands, **no cross-client divergence
is possible** — every audited client is on the same
"no-engine_hasBlobs" baseline.

**Re-open trigger.** The probe at
`probe/check_no_engine_hasblobs.py` is the operational guard:
running it against an updated vendor pin will detect any new
implementation and exit non-zero, signalling that the
cross-client audit must re-run with concrete source mappings.
The most likely first trigger: a vendor refresh that picks up
the merge of `ethereum/go-ethereum#34859`.

When the audit re-runs, the cross-cuts are item #175 (Engine
API integration probe pattern, `engine_newPayloadV5` /
`engine_getPayloadV6`) and items #108 / #121 / #122 (engine
API extension audits more broadly) — their existing
infrastructure will slot the new method in.

Status: `drafting → final` (conditional). Impact: `none`
because no implementations exist yet to diverge.

## Empirical anchor (2026-05-10)

`probe/check_no_engine_hasblobs.py` is the negative-existence
witness — it scans each audited client's source tree for any
`engine_hasBlobs` / `hasBlobs` / `HasBlobs` /
`engine_blobAvailability` / `blobAvailability` reference in
source-code contexts (excluding test fixtures, generated data,
and CHANGELOG / RELEASE-NOTES files).

Run:

```
$ python3 items/186/probe/check_no_engine_hasblobs.py

Setup:
  scanning 7 clients for any engine_hasBlobs / hasBlobs
  reference in source code
  patterns: ['engine_hasBlobs', '\\bhasBlobs\\b', '\\bHasBlobs\\b',
             'engine_blobAvailability', '\\bblobAvailability\\b']

=== geth (vendor/go-ethereum) ===
  PASS  no engine_hasBlobs references
=== besu (vendor/besu) ===
  PASS  no engine_hasBlobs references
=== erigon (vendor/erigon) ===
  PASS  no engine_hasBlobs references
=== reth (vendor/reth) ===
  PASS  no engine_hasBlobs references
=== revm (vendor/revm) ===
  PASS  no engine_hasBlobs references
=== ethrex (vendor/ethrex) ===
  PASS  no engine_hasBlobs references
=== nethermind (vendor/nethermind) ===
  PASS  no engine_hasBlobs references

Summary:
  total hits across all audited vendor pins: 0

Witnesses the precondition for closing #186: no audited
client carries an engine_hasBlobs implementation on its
bal-devnet-6 vendor pin. Known implementations exist only
on Marius's experimental fork (`MariusVanDerWijden/
go-ethereum:has-blobs` commit 3eb92f8b) and as a DRAFT
upstream PR (ethereum/go-ethereum#34859, opened
2026-04-30 by MariusVanDerWijden). No execution-apis
spec PR exists. Until at least one upstream client
merges an implementation OR a spec PR lands, no
cross-client divergence is possible.
```

7/7 PASS — every audited client tree (six EL clients + the
revm crate, scanned independently) is free of any
`engine_hasBlobs` identifier. The probe doubles as the
operational re-open trigger: any future vendor refresh that
surfaces a non-zero hit invalidates the closing of this item
and signals that the cross-client audit must re-run with
concrete source mappings.

The probe is the entire empirical anchor for #186 — there's
no executable behaviour to witness across clients because the
method is implemented only on a non-vendored experimental
fork. Once the upstream PR merges or another client lands an
implementation, the empirical work moves to the F1-F4 fixtures
listed above.
