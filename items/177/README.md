---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [160, 164]
eips: [EIP-2929, EIP-2930, EIP-7928]
splits: []
# main_md_summary: EIP-7928 BAL must record execution accesses, not EIP-2929/2930 prewarmed-but-untouched access list entries. A type-1/2 tx with `accessList = [(A, [k1, k2])]` whose execution never accesses A or k1 — does the BAL include them? Spec says no; per-client behaviour unverified. Spawned from #160's adjacent-surface review.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 177: EIP-7928 prewarmed-but-not-accessed access list entries in BAL

## Summary

EIP-2929 introduced cold/warm access pricing; EIP-2930 (type-1)
and EIP-1559+ (type-2) txs let the sender prewarm specific
addresses and storage slots via the `accessList` field. The
warming happens at tx start, so a prewarmed entry is "warm" even
if execution never actually accesses it.

EIP-7928 §"Recording Semantics" records *execution accesses*:

> Reads include … slots accessed via SLOAD that are not written.

Crucially, this is not "slots in the EIP-2929 access list" — it's
slots that the executing bytecode actually reads. So a prewarmed
entry that's never touched should **NOT** appear in the BAL.

But the per-client recording mechanism is the question:

  * Clients with **per-opcode hooks** (geth, besu, erigon,
    nethermind, ethrex) likely record only on actual SLOAD /
    BALANCE / EXTCODE* execution. Prewarmed entries flow into the
    EIP-2929 access list directly without a recorder hook —
    spec-aligned.
  * Clients with **post-hoc state-delta capture** (reth/revm) —
    item #164 confirmed they iterate the journal's `EvmState`.
    Prewarmed entries DO enter the journal at tx start (via
    `journal.warm_account()` or similar); if the recorder
    iterates everything in `EvmState`, prewarmed-but-untouched
    addresses might leak into the BAL.

This is the **inverse** of item #164: there reth UNDER-records
(misses pure SLOAD reads); here it might OVER-record (includes
prewarmed-but-untouched entries).

A spec-violating client would either:
  * Include the prewarmed entry as an `AccountChanges` row with
    empty change set (false positive — extra row); or
  * Include the prewarmed slot in `storage_reads` (false positive
    — extra read entry).

## Question

For a type-1 or type-2 tx with `accessList = [(A, [k1])]` whose
execution never reads/writes A or k1:

  1. Does each client's BAL include A?
  2. Does each client's BAL include k1 in `storage_reads`?
  3. If yes for either, is the divergence visible in the BAL hash?
  4. Inverse case: a non-prewarmed address B that execution
     accesses — does it land in BAL the same way as if it were
     prewarmed?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, nethermind: prewarmed-but-
  untouched entries are NOT in BAL. Per-opcode hooks fire only on
  actual access. Spec-aligned.
- **H2.** revm/reth: prewarmed entries enter `EvmState` at tx
  start via `warm_account_with_storage`. The post-hoc recorder
  iterates `EvmState` and emits all entries — possibly including
  the prewarmed-but-untouched ones. **Possible 5-vs-1 split:
  reth over-records.**
- **H3.** Alternatively, revm may distinguish "prewarmed via
  access list" from "actually accessed during execution" via a
  separate flag, in which case the recorder filters and is
  spec-aligned.
- **H4.** EIP-2930 is rare on mainnet (type-1 txs are
  uncommon), but the same prewarm path is exercised by every
  type-2 tx with a non-empty `accessList`. So the divergence
  fires whenever a tx has any unused entries — common because
  senders often over-include for safety.

## Findings

### geth

**TBD** — verification needed. Mapping: prewarming via
`AddAddressToAccessList` / `AddSlotToAccessList` modifies
`s.accessList` (the EIP-2929 list) but NOT `s.stateReadList`
(the BAL list) — see `vendor/go-ethereum/core/state/statedb.go:1509-1530`.
So prewarmed entries should NOT enter the BAL access list.
Spec-aligned. Verification: empirical witness via Go probe.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. Mapping: prewarmed entries flow
through `journal.warm_account_with_storage` which adds to
`EvmState`. Recorder iterates `EvmState` in `commit()`. Whether
there's a "warm-only-no-access" filter is the open question.

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Surface | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Prewarmed addr untouched → in BAL? | NO | TBD (likely NO) | TBD | TBD | TBD | TBD | TBD (possibly YES) |
| Prewarmed slot untouched → in storage_reads? | NO | TBD (likely NO) | TBD | TBD | TBD | TBD | TBD |
| Non-prewarmed accessed addr → in BAL? | YES | ✓ (per #164 C3) | likely ✓ | likely ✓ | likely ✓ | likely ✓ | ✓ (per #164 C3) |

## Empirical tests

  * **F1 — Type-2 tx with unused access list entry.** Tx
    `accessList = [(A, [0x42])]`; A is an EOA with no
    interaction; execution is `PUSH1 0; PUSH1 0; RETURN` (no
    SLOAD/BALANCE/EXTCODE*). Expected canonical: A NOT in BAL,
    slot `0x42` NOT in any `storage_reads` for A.
  * **F2 — Type-2 tx with mixed access list.** `accessList =
    [(A, [k1, k2])]`; execution actually reads A.k1 (warm
    hit), never reads A.k2. Expected canonical: A in BAL,
    k1 in `storage_reads`, k2 NOT in `storage_reads`.
  * **F3 — Type-1 tx (EIP-2930) variant of F1.** Same shape,
    different tx-type encoding.
  * **F4 — Negative control: non-prewarmed accessed addr.**
    Tx accesses B (not in `accessList`); cold access. Expected:
    B in BAL — same as #164 C3.

F1 is the minimum reproducer.

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients on the per-opcode-hook side; potential
5-vs-1 split if reth/revm's `EvmState` iteration includes
prewarmed-but-untouched entries.

Source-code-review pass needed; the question is whether the
EIP-2929 access list and the BAL recorder share a journal in
revm/reth.
