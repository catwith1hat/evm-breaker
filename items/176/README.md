---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [160, 170]
eips: [EIP-2935, EIP-4788, EIP-7928]
splits: []
# main_md_summary: EIP-7928 BAL recording for the two pre-execution system contracts (EIP-2935 history storage, EIP-4788 beacon root). Same machinery as item #170 but at block_access_index=0 and with different predeploy addresses; nethermind's IsFreeStorageReadAccount predicate at BlockAccessList.cs:624-629 hardcodes EIP-7002/7251 only — open question whether EIP-2935/4788 reads land correctly. Spawned from #160's adjacent-surface review.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 176: EIP-7928 BAL recording for EIP-2935 and EIP-4788 pre-exec system calls

## Summary

EIP-7928 mandates that pre-execution system contract calls land in
the BAL with `block_access_index = 0`. Item #170 (final) catalogued
the post-exec dequeue path for EIP-7002 (withdrawals) and EIP-7251
(consolidations); this item is the symmetrical pre-exec audit for
EIP-2935 (history storage ring buffer) and EIP-4788 (beacon block
root oracle).

Both are predeploy contracts that the EL invokes at the **start**
of every Glamsterdam block:

  * **EIP-2935** writes the parent block hash to slot
    `block_number % HISTORY_SERVE_WINDOW` of the
    `HISTORY_STORAGE_ADDRESS` predeploy.
  * **EIP-4788** writes the previous block's beacon-root to slot
    `timestamp % HISTORY_BUFFER_LENGTH` of the
    `BEACON_ROOTS_ADDRESS` predeploy.

Both produce **storage_changes** (the slot they write) and may
produce **storage_reads** (the eviction slot they overwrite, plus
any internal SLOADs).

The audit yield concentrates on whether the per-client suppression
or omission paths flagged for #170 also fire here:

  * **nethermind** — `BlockAccessList.cs:624-629`
    `IsFreeStorageReadAccount` hardcodes
    `Eip7002Constants.WithdrawalRequestPredeployAddress` and
    `Eip7251Constants.ConsolidationRequestPredeployAddress` only.
    EIP-2935 / EIP-4788 predeploys are NOT in the predicate, so
    their slot-4+ reads (if any) should NOT be suppressed. But the
    audit didn't separately verify this surface.
  * **reth/revm** — item #164's broader
    `update_reads()`-never-called bug applies uniformly. So any
    SLOAD inside the pre-exec EIP-2935 / EIP-4788 calls would be
    silently dropped from the BAL. Same observable as #170 reads
    but at a different phase.
  * **geth, besu, erigon, ethrex** — likely spec-aligned via the
    standard recorder; verification needed.

This item is the natural symmetric pair of #170: pre-exec instead
of post-exec, EIP-2935/4788 instead of EIP-7002/7251.

## Question

For a Glamsterdam block whose pre-execution phase invokes EIP-2935
(history storage write) and EIP-4788 (beacon root write):

  1. Are the EIP-2935 and EIP-4788 predeploy addresses present
     in the BAL?
  2. Are the written slot(s) in `storage_changes` with
     `block_access_index = 0`?
  3. Are any SLOAD'd slots in `storage_reads`?
  4. Does nethermind's `IsFreeStorageReadAccount` predicate
     suppress reads on these predeploys (the predicate hardcodes
     EIP-7002/7251 — these two should NOT match)?
  5. Does reth/revm's `update_reads()`-never-called bug
     manifest here (same root cause as #164/#170)?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex spec-aligned: pre-exec
  system calls flow through the standard recorder; storage
  changes and reads land in the BAL with `block_access_index =
  0`.
- **H2.** nethermind spec-aligned because `IsFreeStorageReadAccount`
  doesn't list these predeploys. Storage reads land normally.
- **H3.** reth/revm: same #164 deviation applies — storage reads
  silently dropped. Storage writes still recorded via the
  state-delta mechanism. So 5-vs-1 split: reth missing
  `storage_reads` for these two predeploys on every block.
- **H4.** EIP-4788 may have a deterministic SLOAD pattern (the
  ring buffer's eviction slot) that produces reproducible
  `storage_reads` content; EIP-2935 is similar. The exact slot
  pattern depends on `block_number` / `timestamp`.

## Findings

### geth

**TBD** — verification needed. Mapping: pre-exec hooks at
`vendor/go-ethereum/core/state_processor.go:97-101` invoke
`ProcessBeaconBlockRoot` and `ProcessParentBlockHash` (or
similar); the resulting `(accesses, mutations)` are folded
into `AddBlockInitMutations` (index 0). Same machinery as
the EIP-7002 / EIP-7251 post-exec path verified in #170 but
at index 0.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — likely deviates per item #164 (SLOAD reads omitted).

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — likely spec-aligned; `IsFreeStorageReadAccount`
predicate at `BlockAccessList.cs:624-629` hardcodes
EIP-7002/7251 only.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| EIP-2935 predeploy in BAL | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EIP-2935 written slot in storage_changes (index 0) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EIP-2935 reads in storage_reads | required | TBD | TBD | TBD | TBD | TBD | likely ✗ (#164) |
| EIP-4788 predeploy in BAL | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EIP-4788 written slot in storage_changes (index 0) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EIP-4788 reads in storage_reads | required | TBD | TBD | TBD | TBD | TBD | likely ✗ (#164) |

## Empirical tests

  * **F1 — Empty pre-exec phase witness.** Block with no special
    state. Verify EIP-2935 + EIP-4788 predeploys both appear in
    BAL with `block_access_index = 0` and the expected slot
    writes.
  * **F2 — Eviction-slot read witness.** Block whose
    `block_number % HISTORY_SERVE_WINDOW` collides with a
    previously-written slot. EIP-2935 should overwrite that
    slot; if the contract reads the old value first (per the
    Solidity bytecode), expect that slot in `storage_reads`.
  * **F3 — Multi-client cross-check.** Run F1 against bal-devnet-6
    on all six clients; compute `block_access_list_hash` per
    client. Expected: 5 agree, reth diverges (per H3).
  * **F4 — Pre-exec vs post-exec phase isolation.** Verify the
    pre-exec entries are tagged with `block_access_index = 0`,
    distinct from the post-exec EIP-7002/7251 entries at
    `block_access_index = n+1`. Composes with #171.

## Conclusion

**Drafting.** Symmetric audit to #170 for the pre-exec system
contracts. Likely outcome: 5-vs-1 split via the same
item-#164 root cause for reth/revm; nethermind likely
spec-aligned because its predicate hardcodes only the two
post-exec predeploys.

Source-code-review pass needed on each client to confirm.
