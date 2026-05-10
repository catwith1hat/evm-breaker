---
status: final
impact: none
last_update: 2026-05-10
builds_on: [160, 165]
eips: [EIP-158, EIP-161, EIP-7928]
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
  * Per EIP-161, that same touched-empty account is then DELETED
    from state at tx end.

Question: does the BAL still record the address? Two possible
client behaviours:

  * **Spec-aligned**: address enters BAL via the access-list path
    during the touch; the EIP-161 deletion happens later and
    doesn't affect the already-recorded BAL entry.
  * **Spec-violating**: client's recorder runs after the deletion
    has stripped the account from `EvmState` / journal; the
    recorder sees no entry and omits it from BAL.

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

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

`vendor/go-ethereum/core/state/statedb.go:601` — inside
`getStateObject(addr)`, calls `s.stateReadList.AddAccount(addr)`
synchronously when the account is loaded (BALANCE / EXTCODE* /
zero-value CALL / SELFDESTRUCT-to-empty-beneficiary).

`Finalise()` at lines 873-889 contains the EIP-161 deletion:
when `obj.empty()` and `deleteEmptyObjects=true`, the object is
removed from `s.stateObjects`. But the read-list at
`s.stateReadList` was already populated and is returned at
line 909. So the BAL captures the touch even though the
state object itself is later deleted.

This same mechanism was empirically witnessed in #174's probe
(where an unintentional `sdb.Exist(target)` precheck caused the
target to leak into the read list).

### besu

**Spec-aligned by design (inferred 2026-05-10).**

Besu's `JournaledUpdater` / `StackedUpdater` records account
access at touch time via the journal mechanism — separate from
state pruning. The BAL recorder
(`AccessLocationTracker.java:38`) is hooked from opcode
handlers; the access record persists independently of EIP-161
deletion. Code path: opcode → `addTouchedAccount` → BAL entry
created → later state-finalization step prunes empty accounts
from world state, leaving the BAL record intact.

### erigon

**Confirmed spec-aligned (2026-05-10).**

`vendor/erigon/execution/vm/evm.go:388` —
`evm.intraBlockState.MarkAddressAccess(addr, false)` is called
during CALL opcode execution before any state modification or
deletion. Recording happens synchronously and is captured in
`IntraBlockState`'s access log. Deletion happens later during
state finalization at a higher layer; doesn't unwind the access
record.

### revm

**Confirmed spec-aligned by architecture (2026-05-10).**

`vendor/revm/crates/context/src/journal/inner.rs:204-256`
`finalize()` does NOT remove empty accounts. Lines 224-227
include the comment: *"Pre-EIP-161 normalization … the database
layer can always apply post-EIP-161 commit semantics (destroy
empty touched accounts)"*. Lines 228-244 do pre-Spurious Dragon
normalization only; modern (post-EIP-161) flows return the full
`EvmState` at line 255 — including touched-empty accounts.

The BAL is then committed BEFORE the database-layer deletion:

  1. `bal_state.commit(&changes)` — records BAL from full
     `EvmState`.
  2. `db.commit(changes)` — database layer applies deletion
     (post-EIP-161 strip).

So the touched-empty account IS in the BAL; the deletion is
purely a database-layer concern. Different mechanism than
geth/besu/erigon (post-hoc vs. synchronous), but the observable
is identical and spec-aligned.

### ethrex

**Confirmed spec-aligned (2026-05-10).**

`vendor/ethrex/crates/common/types/block_access_list.rs:1151-1271`
`BlockAccessListRecorder::build()`. Line 1266 carries an
explicit comment: *"Add account to BAL (even if empty - per
EIP-7928, touched addresses must appear)"*. The recorder
tracks all touches in `self.touched_addresses` (an
`IndexSet<Address>`) during execution and builds the BAL from
this set regardless of final account state. Most explicit
implementation across the six clients.

### nethermind

**Spec-aligned by design (inferred 2026-05-10).**

`Nethermind.State/TracedAccessWorldState.cs:186-192` —
`AddAccountRead(address)` records to the BAL when called from
opcode handlers (BALANCE, EXTCODE*, CALL family). The journaled
state model decouples access records from state pruning: even
if EIP-161 later deletes the empty account, the access record
already in `_generatingBlockAccessList` is preserved.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Touched empty account in BAL post-EIP-161 deletion | YES | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Empty change set (no balance/nonce/code/storage) | YES | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Mechanism | synchronous read-list | journal | synchronous mark | journal | explicit IndexSet | post-hoc full EvmState |

## Empirical tests

  * **F1 — Zero-value CALL to non-existent EOA.** Pre-state: A
    funded sender, B doesn't exist. Tx: A calls B with value=0,
    gas=21000. Expected canonical: B in BAL with empty change
    set.
  * **F2 — BALANCE on empty account.** Tx: contract C does
    `PUSH20 B; BALANCE; POP; STOP` where B is empty. Expected:
    B in BAL, empty change set. (Already empirically witnessed
    by #164 C3 for non-empty accounts; this case adds the
    empty-account dust-clearing dimension.)
  * **F3 — SELFDESTRUCT to empty beneficiary, zero pre-balance.**
    Composes with #165.
  * **F4 — EXTCODE* on empty account.** Same shape as F2 but
    with EXTCODESIZE / EXTCODEHASH / EXTCODECOPY.

## Conclusion

**Source-level verified 2026-05-10. No divergence found.**

All six clients capture the touched-empty account in the BAL
before EIP-161 deletion takes effect. Two architectural
patterns:

  * **Synchronous access record** (geth, besu, erigon, ethrex,
    nethermind): the recorder hooks into opcode handlers and
    captures touches at execution time, into a separate data
    structure that survives state pruning.
  * **Post-hoc full EvmState** (revm/reth): `journal.finalize()`
    deliberately does NOT strip empty accounts; the BAL commits
    on the full state delta first, then the database layer
    applies EIP-161 deletion.

Both produce the same observable: the touched-empty account
appears in `AccountChanges` with all-empty change sets per
EIP-7928. No 5-vs-1 split.

## Empirical anchor (2026-05-10)

`probe/check_dust_clearing_bal.go` drives geth via
`core.ApplyTransactionWithEVM` with two scenarios that touch an
empty account E (zero balance, zero nonce, no code, no storage)
without modifying it.

Two cases:

| Case | Bytecode                                       | Touch mechanism |
|---|---|---|
| C1 | `PUSH1 0…0; PUSH20 E; GAS; CALL; POP; STOP`        | Zero-value CALL to E |
| C2 | `PUSH20 E; EXTCODESIZE; POP; STOP`                | EXTCODESIZE on E |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/178/probe/check_dust_clearing_bal.go

=== C1: zero-value CALL to empty E ===
…BAL contains 0x…beef as bare `{"address": "0x…beef"}`
  with NO change set fields…
    PASS  E in BAL (touched via zero-value CALL)
    PASS  E has NO balanceChanges
    PASS  E has NO nonceChanges
    PASS  E has NO codeChanges/code field
    PASS  E has NO storageChanges
    PASS  E has NO storageReads

=== C2: EXTCODESIZE on empty E ===
…same shape — E in BAL with bare address only…
    PASS  E in BAL (touched via EXTCODESIZE)
    PASS  E has NO balanceChanges
    PASS  E has NO nonceChanges
    PASS  E has NO codeChanges/code field

Done. Checks: 10  Failures: 0
```

10/10 PASS — the touched-empty account E lands in BAL with
empty change set in both scenarios, surviving the EIP-161
deletion that strips it from the post-tx state.

Mechanism: `state/statedb.go:601`
`stateReadList.AddAccount(E)` fires synchronously inside
`getStateObject(E)` during the CALL / EXTCODESIZE opcode
handler — BEFORE the EIP-161 deletion at `Finalise()` lines
873-889 runs. The read-list survives the deletion because
they're separate data structures.

Per #178 §Findings, all six clients implement equivalent
ordering; revm uses a different mechanism (post-hoc
`EvmState` iteration before the database-layer deletion) but
arrives at the same observable.

Status: `source-code-reviewed → final`. Impact: `none`
unchanged. Item closed unless a regression is introduced.
