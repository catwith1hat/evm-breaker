---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [160, 165]
eips: [EIP-158, EIP-161, EIP-7928]
splits: []
# main_md_summary: EIP-7928 BAL must include touched empty accounts even when EIP-161 dust-clearing schedules them for deletion. A SUICIDE/SELFDESTRUCT or zero-value CALL to an empty account marks it dirty; if it remains empty at finalisation, EIP-161 deletes it. Question: does each client's BAL still include the address as an AccountChanges entry? Empirical not run for the dust-clearing path. Spawned from #160's adjacent-surface review.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 178: EIP-7928 dust-clearing (EIP-161) interaction with BAL inclusion

## Summary

EIP-161 dust-clearing: an account that's "touched" during
execution but ends the tx still empty (zero balance, zero nonce,
no code, no storage) is **deleted** at tx end (`deleteEmptyObjects
= true` in geth's `Finalise`).

This composes awkwardly with EIP-7928's recording requirements:

  * Per spec, an account that's accessed (even with no state
    change) MUST appear in `AccountChanges`.
  * Per EIP-161, that same touched-empty account is then
    DELETED from state at tx end.

Question: does the BAL still record the address? Two possible
client behaviours:

  * **Spec-aligned**: address enters BAL via the access-list
    path during the touch; the EIP-161 deletion happens later
    and doesn't affect the already-recorded BAL entry.
  * **Spec-violating**: client's recorder runs after
    `Finalise(deleteEmptyObjects=true)` removes the account
    from `EvmState` / journal; the recorder sees no entry and
    omits it from BAL.

This is similar in shape to item #165 (SELFDESTRUCT-in-tx) but
the trigger is different: EIP-161 fires on touched-but-empty
accounts that were NEVER explicitly destroyed. Common surfaces:

  * Zero-value CALL to a non-existent address (EIP-161 makes
    this no-op-then-delete instead of create-then-delete).
  * SELFDESTRUCT to an empty beneficiary (the beneficiary is
    touched, gets the destructed balance, but if balance was
    zero and it was empty before, EIP-161 deletes it).
  * BALANCE / EXTCODE* on an empty address that's then
    deleted.

## Question

For a tx that touches an empty account `E` (zero balance, zero
nonce, no code, no storage) without modifying it, then EIP-161
deletes `E` at tx end:

  1. Is `E` present in the BAL `AccountChanges`?
  2. Are the touch-mode empty change lists (`balance_changes =
     []`, `nonce_changes = []`, `code_changes = []`,
     `storage_reads = []`, `storage_changes = []`) all empty?
  3. Does the answer differ across the six clients?
  4. Does the answer compose with item #165 (SELFDESTRUCT to
     empty beneficiary)?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, nethermind: address enters
  BAL via the access-list / read-list path at touch time. EIP-161
  deletion at tx end doesn't unwind the BAL entry. Spec-aligned.
- **H2.** revm/reth: post-hoc state-delta capture. If
  `Finalise(deleteEmptyObjects)` removes the account from the
  journal AND the recorder iterates the journal AFTER deletion,
  the address would be omitted from BAL. **Possible 5-vs-1 split.**
- **H3.** geth's `stateReadList.AddAccount(addr)` at line 601 is
  called inside `getStateObject(addr)`, BEFORE deletion; so the
  read-list is populated regardless of EIP-161's later deletion.
  This same mechanism witnessed in #174 (where `sdb.Exist(target)`
  added target to BAL) supports H1 for geth.
- **H4.** SELFDESTRUCT to empty beneficiary composes with #165:
  the beneficiary is touched (balance receive), then if EIP-161
  deletes it, the BAL entry should still exist with empty change
  set (since pre-tx balance = 0 → no balance entry per #165
  rule 4).

## Findings

### geth

**TBD** — verification needed. Mapping: `getStateObject(addr)`
at `vendor/go-ethereum/core/state/statedb.go:601` calls
`stateReadList.AddAccount(addr)` synchronously. EIP-161
deletion happens inside `Finalise` at line 873-882
(`obj.empty()` branch with `deleteEmptyObjects=true`), which
runs AFTER the read-list is populated. Spec-aligned by
construction. Empirical witness needed.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. Open question: order of
journal-finalize vs BAL-commit. `journal.finalize()` returns
`EvmState`; if dust accounts are stripped before `BalState::commit()`
iterates, they'd be omitted.

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Touched empty account, EIP-161 deleted, in BAL? | YES | likely ✓ | TBD | TBD | TBD | TBD | TBD |
| Empty change set (no balance/nonce/code/storage)? | YES | likely ✓ | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — Zero-value CALL to non-existent EOA.** Pre-state: A
    funded sender, B doesn't exist. Tx: A calls B with
    value=0, gas=21000. EIP-161: B is touched, never created,
    no state. Expected canonical: B in BAL with empty change
    set.
  * **F2 — BALANCE on empty account.** Tx: contract C does
    `PUSH20 B; BALANCE; POP; STOP` where B is empty. B is
    touched via the BALANCE opcode but not modified. Expected
    canonical: B in BAL, empty change set.
  * **F3 — SELFDESTRUCT to empty beneficiary, zero pre-balance.**
    Pre-state: contract D self-destructs to empty E with
    D.balance = 0 (so no value transfer happens). E is touched
    but receives nothing. Expected canonical: E in BAL with
    empty change set; D handling per #165.
  * **F4 — EXTCODE* on empty account.** Same shape as F2
    but with `EXTCODESIZE`, `EXTCODEHASH`, `EXTCODECOPY`.

F1 is the minimum reproducer. F4 is the negative control
(EXTCODE* witness from #164 C3 confirmed account-level
inclusion works for non-empty addresses; need same witness
for empty + dust-clearing path).

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients (the access-list / read-list path
populates BAL synchronously at touch time, before EIP-161
deletion). But empirically unverified for the dust-clearing
case specifically.

Source-code-review pass needed on each client to confirm the
ordering of `Finalise(deleteEmptyObjects)` vs the BAL recorder.
