---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
splits: []
# main_md_summary: EIP-7928 mandates only "actual writes" go in storage_changes; no-op writes (post=pre) and reverted-then-rewritten slots go in storage_reads. Six clients implement net-zero filtering with five different mechanisms; multi-way divergence likely on intra-tx-revert and SSTORE-back-to-original cases.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 173: EIP-7928 net-zero filtering: storage no-op writes, reverted writes, balance unchanged

## Summary

EIP-7928 §"Recording Semantics by Change Type" carries three
related normative rules:

> **Storage:**
> - **Writes include:**
>   - Any value change (post‑value ≠ pre‑value).
>   - **Zeroing** a slot (pre‑value exists, post‑value is zero).
> - **Reads include:**
>   - Slots accessed via `SLOAD` that are not written.
>   - Slots written with unchanged values (i.e., `SSTORE` where
>     post-value equals pre-value, also known as "no-op writes").
>
> Note: Implementations MUST check the pre-transaction value to
> correctly distinguish between actual writes and no-op writes.

> **Balance:**
> If an account's balance changes during a transaction, but its
> post-transaction balance is equal to its pre-transaction
> balance, then the change MUST NOT be recorded in
> `balance_changes`. The sender and recipient address MUST be
> included in `AccountChanges`.

So three cases produce **post-tx-equals-pre-tx** state:

  1. SSTORE x → pre=x (no-op write).
  2. SSTORE x → y inside a frame that REVERTs (write was
     reverted; effective post=pre).
  3. Multiple txs in same block: tx 1 writes 5; tx 2 writes back
     to original. (BAL semantic: tx 1 has slot in
     `storage_changes` with `(1, 5)`; tx 2 has it in
     `storage_changes` with `(2, original)` — both per-index.
     The slot is NOT in `storage_reads` because `storage_changes`
     is non-empty for it. **Spec is silent on this case** —
     verification needed.)

For balance:

  4. Tx that drains and refills sender: `pre = 100, intermediate
     = 0, post = 100`. Balance unchanged → no `balance_changes`
     entry but address still in BAL.

Each client implements net-zero filtering with a different
mechanism, surfaced from item #160's mapping:

| Client | Mechanism | File:Line |
|---|---|---|
| geth | dirty-tracking via `state_object.go` and SELFDESTRUCT-only-if-pre>0 | `state/state_object.go:261-348`, `statedb.go:885-889` |
| besu | "balance change only if `new ≠ original`" at recorder | `AccessLocationTracker.java:131-132` |
| erigon | aggressive net-zero filter at builder | `versionedio.go:1351-1383, 1327-1336` |
| nethermind | per-index dedup via `TryPop*` | `BlockAccessList.cs:207` |
| ethrex | net-zero filter at tx-end | `block_access_list.rs:793-906` |
| revm/reth | `BalWrites.update()` prunes redundant writes when value reverts to previous | `revm/state/src/bal/writes.rs:95-136` |

Five mechanisms, six clients (revm/reth shares the post-hoc
state-delta architecture). Likely multi-way divergence on edge
cases.

## Question

For each of the four cases above:

  1. **No-op SSTORE**: `SSTORE 5; SSTORE 5` (slot pre = 5).
     Is the slot in `storage_changes` or `storage_reads`?
  2. **Reverted SSTORE inside CALL**: `CALL` to a contract that
     does `SSTORE 7` then `REVERT`. Slot pre = 5, post = 5.
     Is the slot in `storage_changes`, `storage_reads`, or
     absent?
  3. **Cross-tx round-trip**: tx 1 writes 7 to slot, tx 2 writes
     5 back. Slot pre-block = 5, post-block = 5. Per-tx-index
     entries: `(1, 7)`, `(2, 5)`. Both in `storage_changes`?
  4. **Balance round-trip**: tx that calls a contract that
     forwards all received value back to sender. Pre = 100,
     intermediate = 0 (sent), then 100 (received back), post =
     100. Is sender's balance in `balance_changes`?

## Hypotheses

- **H1.** No-op SSTORE: spec says `storage_reads`. All clients
  except besu likely correct (besu's `AccessLocationTracker`
  records every SSTORE event and may emit a no-op write into
  storage_changes).
- **H2.** Reverted SSTORE: the writes are journaled then rolled
  back at REVERT. revm/reth's post-hoc model captures the
  rolled-back state correctly. Per-opcode recorders need
  explicit revert handling (besu has journal/restore in
  `BlockAccessList.java:353-411`; ethrex has
  `tx_checkpoint`/`tx_restore`). Possible divergence: the slot
  may end up in `storage_changes` (tx-end value happens to
  equal pre but the recorder didn't know to demote) or in
  `storage_reads` (correct).
- **H3.** Cross-tx round-trip: spec ambiguous. Reading the
  `storage_changes` example in the EIP (lines 437–516) — both
  `(1, 7)` and `(2, 5)` would be in storage_changes (per-tx
  indices). The slot is not in `storage_reads`. **All clients
  likely agree** on this case.
- **H4.** Balance round-trip: spec says balance unchanged →
  no `balance_changes` entry. Net-zero filters in erigon and
  ethrex catch this; besu's recorder catches it via
  "new != original" check; geth's per-account finalise
  captures it via `txPreBalance` comparison. nethermind's
  per-index dedup might or might not catch the round-trip.
  revm/reth's post-hoc state-delta only sees the net delta,
  so naturally aligns.

## Findings

### Spec

EIP-7928 §"Storage" (lines 200–214) and §"Balance" (lines
216–238).

### geth

`vendor/go-ethereum/core/state/state_object.go:280-323`
finalise — captures pre-tx storage value, compares with post-tx
to distinguish writes from no-op writes. `statedb.go:885-889`
SELFDESTRUCT zero-balance only if pre>0.

For balance round-trip: per-tx finalise compares `txPreBalance`
to current balance; same-value → no entry. Spec-aligned.

### besu

`vendor/besu/.../AccessLocationTracker.java:131-132` — balance
recording only if `newBalance != originalBalance`. Same-value
no-op → no balance entry. Spec-aligned for case 4.

For storage no-op (case 1): the recorder emits a write entry on
SSTORE; whether the dedup at `BlockAccessList.java:331` removes
it later depends on the slot's value vs. pre-tx value. Looks
spec-aligned but verification needed.

### erigon

`vendor/erigon/execution/state/versionedio.go:1327-1336` —
intra-tx net-zero storage writes converted to reads.
`versionedio.go:1351-1383` — net-zero balance filter on
new-empty-account / reverted-CALL-with-value cases.

The net-zero balance filter may be **too aggressive** —
the agent's mapping noted: "Skips 'touching' accounts with zero
balance if pre-block balance was zero". Per spec, an account
with zero pre-balance touched by a value=0 transfer should be
in BAL with empty changes. If erigon skips it entirely,
divergence vs. spec.

Storage no-op via REVERT (case 2): version-map records the write
and the snapshot-revert. The builder's net-zero filter
(`versionedio.go:1327-1336`) catches it.

### revm

`vendor/revm/crates/state/src/bal/writes.rs:95-136`
`BalWrites.update()` "prunes redundant writes when value reverts
to previous; dedup happens implicitly via update semantics".

For case 1: SSTORE x → pre=x. The journal-diff mechanism sees
the slot's value as unchanged → no `EvmState` entry → no BAL
write. But spec says it should be in `storage_reads`. **revm
likely omits the slot entirely** — same divergence axis as
item #164.

For case 2: REVERT rolls back the write in the journal → no
`EvmState` entry → no BAL write. Same as case 1.

For case 4: balance round-trip via the journal sees net delta
= 0 → no `EvmState` entry. **Likely sender absent from BAL** —
generalisation of item #164.

### ethrex

`vendor/ethrex/crates/common/types/block_access_list.rs:793-906`
— net-zero filter at tx-end:

  * If post-tx value equals pre-tx value → write removed,
    converted to read.
  * If post-tx code equals pre-tx code → code change removed.

Spec-aligned. Explicit per-tx filter run before BAL emission.

For balance: similar tx-end filter; if post = pre, no
`balance_changes` entry. Spec-aligned.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:207`
— `TryPopBalanceChange(currentIndex, out prior)` removes
prior change at same index before adding new. Per-index dedup,
not net-zero filter.

For case 3 (cross-tx round-trip): different indices, no dedup
fires, both entries kept. Spec-aligned.

For case 1 (no-op SSTORE within same tx): `TryPopStorageChange`
at same index removes the prior write. Final write recorded.
But this **emits a storage_change entry**, not a storage_read.
**Possibly non-spec.**

## Cross-reference table

| Case | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| No-op SSTORE → reads | storage_reads | likely ✓ | ? | ✓ | likely **storage_changes** | ✓ | likely absent |
| Reverted SSTORE → reads | storage_reads | likely ✓ | ✓ (revert journal) | ✓ | likely ✓ | ✓ | likely absent |
| Cross-tx round-trip | both storage_changes | ✓ | ✓ | ✓ | ✓ | ✓ | depends |
| Balance round-trip | no entry | ✓ | ✓ | ✓ | likely ✓ | ✓ | absent (likely correct by accident) |

## Empirical tests

  * **F1 — No-op SSTORE.** Pre-state: `slot 0 = 5`. Tx executes
    `PUSH1 5; PUSH1 0; SSTORE`. Expected canonical: slot 0 in
    `storage_reads` for the contract. revm: likely absent.
    nethermind: likely in `storage_changes`. **Multi-way 3-vs-3
    candidate.**
  * **F2 — SSTORE inside REVERT.** Pre-state: `slot 0 = 5`. Tx
    calls a contract whose code is
    `PUSH1 7; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT`.
    Expected canonical: slot 0 in `storage_reads`. revm: likely
    absent.
  * **F3 — Cross-tx round-trip.** Pre-state: `slot 0 = 5`. Tx 1
    writes 7. Tx 2 writes 5 back. Expected canonical: both
    entries in `storage_changes`.
  * **F4 — Balance round-trip.** Tx calls a contract that
    forwards `value` back. Sender pre = post = 100. Expected
    canonical: sender in BAL with empty `balance_changes`.
    revm: sender likely in BAL via gas-fee balance change (so
    not pure round-trip). Refine by setting `priority_fee = 0`
    and `base_fee = 0` (custom chain).

F1 is the clearest test of the no-op-SSTORE rule. F2 tests
REVERT handling. Both produce different BALs across the
implementations.

## Mainnet reachability

Glamsterdam not yet activated. Once active, the no-op SSTORE
case (case 1) and reverted-write case (case 2) fire on
common contract patterns: reentrancy guards toggling 1→1,
failed function calls leaving SSTOREs in REVERTed frames,
ETC-style error-handling that conditionally writes-then-rolls-
back. Multi-way BAL hash divergence likely on most non-trivial
blocks. Day-1 mainnet risk: high.

## Conclusion

This item is the most complex BAL audit surface because the
spec carries multiple normative subcases (3 storage + 1 balance),
each with subtle pre-state vs. post-state semantics, and six
clients have five different mechanisms.

The cleanest reproducer is F1 (no-op SSTORE). It should be the
first concrete BAL fixture written; if all 6 clients disagree,
the EIP-7928 spec authors and client teams need to coordinate
on the precise semantics of the no-op-write demotion rule.
