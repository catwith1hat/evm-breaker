# Item #81 — SELFDESTRUCT created-in-tx journal replay across nested reverts (EIP-6780) at Prague

Audit date: **2026-04-21**. Cross-client consensus audit of the
`created_in_tx` set / flag used by EIP-6780's SELFDESTRUCT gate across
six Ethereum execution clients at Prague: go-ethereum, erigon, besu,
nethermind, ethrex (LEVM), reth/revm. This is speculative-item S2.1
from the 2026-04-21 WORKLOG speculation list.

## Scope & opcodes

| Opcode       | Byte | Stack (pre) → (post)         | EIP     |
|--------------|------|------------------------------|---------|
| SELFDESTRUCT | 0xFF | `[beneficiary] → []`         | EIP-6780 (Cancun+) |
| CREATE       | 0xF0 | `[v, off, len] → [addr]`     |         |
| CREATE2      | 0xF5 | `[v, off, len, salt] → [addr]` | EIP-1014 |

Spec language (EIP-6780):

> SELFDESTRUCT is only allowed if the contract was created within the
> same transaction. If the contract was created in the same
> transaction, it is treated as if the contract had been destroyed
> (storage cleared, code cleared, balance transferred).

The practical requirement: each client maintains a "created this
transaction" set (`createdContracts`); SELFDESTRUCT checks membership
of the self-destructing address in that set, performs full destruction
only on hit. The set is populated when a CREATE/CREATE2 frame is
entered (or equivalent). Critically, the set must participate in the
journal: if a CREATE frame reverts (or any ancestor frame reverts
while the creation is still journal-live), the entry MUST be undone.
Otherwise a later SELFDESTRUCT can observe the ghost membership and
trigger an inappropriate full-delete.

## Hypothesis (five divergence surfaces)

1. **Journal coverage.** Is the created-in-tx set snapshotted on frame
   entry and restored on frame revert? Expected YES for all clients.
2. **Granularity of the flag.** Some clients distinguish "created
   globally in the tx" from "currently live in the journal-frame tree"
   (revm's `CreatedLocal`/`Created` pair). Cross-wiring between the
   two (consulting global for 6780 while the local has been undone,
   or vice versa) would fork.
3. **End-of-tx cleanup.** The flag must be reset between transactions.
   A per-block residue bug would fork when two txs in the same block
   CREATE at deterministic addresses (CREATE2 with reused salts).
4. **Interaction with EIP-6780 final-delete pass.** Destruction of
   `created_in_tx` contracts happens at end-of-tx (Finalise / tx
   epilogue). If the epilogue consults the set *after* reverts that
   partially trimmed the destroy-list, the two sources of truth must
   agree.
5. **Collision-check side effects during CREATE2 that immediately
   fails.** If `wasCreated(A)` is called before the EIP-684 / EIP-7610
   collision check and the collision check then bails, does the set
   retain a ghost entry?

## Per-client audit

### revm / reth — JOURNALED (dual-flag design)

`crates/context/src/journal/inner.rs::create_account_checkpoint` at
lines 511–573 calls `account.mark_created_locally()` (line 535) and
pushes a `JournalEntry::AccountCreated` (line 538). The corresponding
revert handler in
`crates/context/interface/src/journaled_state/entry.rs:379-390` always
clears `CreatedLocal` and conditionally clears `Created` (if
`is_created_globally`), and resets the nonce to zero.

SELFDESTRUCT gate at `crates/context/src/journal/inner.rs:628-717`:
line 664 reads `if acc.is_created_locally() || !is_cancun_enabled`,
i.e. 6780 consults the LOCAL flag — which matches journal semantics.

`crates/state/src/lib.rs:133-216` shows the full bit-field:
`mark_created`, `unmark_created`, `mark_created_locally`,
`unmark_created_locally`, `mark_local_and_global`, `is_created_locally`,
`is_created`.

**Verdict: correct journal replay.**

### go-ethereum — JOURNALED (single `newContract` flag)

`core/state/statedb.go::CreateContract` at lines 641-647 guards a
single flag transition: `if !obj.newContract { obj.newContract = true;
append(journal, createContractChange{...}) }`. The corresponding
revert at `core/state/journal.go:307-309` is
`obj.newContract = false`.

SELFDESTRUCT gate at `statedb.go::SelfDestruct6780` (lines 512-521)
checks `stateObject.newContract` and delegates to `SelfDestruct`.
`Finalise` at lines 728-766 removes selfDestructed stateObjects at
end-of-tx.

**Verdict: correct journal replay.**

### erigon — JOURNALED (dual-flag, reset semantics handled)

`execution/state/intra_block_state.go::createObject` (lines 1661-1688)
sets `newobj.newlyCreated = true` (line 1678) and journals
`createObjectChange` (if no prior object) or `resetObjectChange` (if
replacing an existing zero-nonce empty account).
`CreateAccount` at 1700-1848 additionally sets
`newObj.createdContract = true` (line 1828) when the `contractCreation`
arg is true.

`Selfdestruct` at 1384-1416 sets `selfdestructed=true` and
`createdContract = false` (line 1408), journaling
`selfdestructChange`. `IsNewContract` at 1421-1438 checks
`stateObject.newlyCreated` (NOT `createdContract`) + a 7702 delegation
check. `HasSelfdestructed` at 883-900 returns false if
`s.createdContract` is true.

Revert handlers:
- `createObjectChange.revert` (197-204) deletes the stateObject
  entirely.
- `resetObjectChange.revert` (210-216) restores the previous state.
- `selfdestructChange.revert` (222-269) restores `obj.selfdestructed`
  and the balance.

End-of-tx clears `newlyCreated = false` at line 1979.

`opSelfdestruct6780` at `vm/instructions.go:1328-1370` calls
`ibs.IsNewContract(self)` — full-delete or balance-only accordingly.

**Verdict: correct journal replay.** (`newlyCreated` and
`createdContract` coexist; `IsNewContract` deliberately picks
`newlyCreated` which is the journal-aware flag.)

### besu — JOURNALED (per-tx `UndoSet<Address>` with per-frame mark)

`MessageFrame.addCreate(address)` at lines 1004-1006 calls
`txValues.creates().add(address)`. `wasCreatedInTransaction` at
1035-1037 calls `txValues.creates().contains(address)`.

The creates set is shared across frames via the per-tx `TxValues`
(injected at frame construction, `MessageFrame:274`), but each frame
captures its own `undoMark` at line 294:
`this.undoMark = txValues.transientStorage().mark()`. The mark is a
UndoSet high-watermark shared across all tracked sets (creates,
selfDestructs, warmedUpAddresses, etc.).

`MessageFrame.rollback` at 1407-1410 calls
`txValues.undoChanges(undoMark)`. `TxValues.undoChanges(mark)` at
131-140 rolls back every UndoSet (warmedUpAddresses,
warmedUpStorage, transientStorage, creates, selfDestructs, gasRefunds,
stateGasUsed, stateGasReservoir) to the mark.

`AbstractCreateOperation.complete` at 231-253 calls
`frame.addCreates(childFrame.getCreates())` on successful child
completion — effectively a no-op because the UndoSet is already
shared via txValues; it's belt-and-suspenders.

**Verdict: correct journal replay via UndoSet high-watermark.**

### nethermind — NOT JOURNALED (plain `HashSet`, safe by invariant)

**This is the notable deviation.** `StackAccessTracker.cs` at line
108 declares `CreateList` as:

```csharp
public HashSet<AddressAsKey> CreateList { get; } =
    new(AddressAsKey.EqualityComparer);
```

— a plain `HashSet`. By contrast, sister sets `AccessedAddresses`,
`AccessedStorageCells`, `DestroyList`, `LargeContractList` are
`JournalSet` with explicit `TakeSnapshot()`/`Restore(int)` plumbing.
`CreateList` is NOT snapshotted at `TakeSnapshot` (lines 68-75) and
NOT restored at `Restore` (lines 77-84).

Populated at `VmState.cs:121-124`:

```csharp
if (executionType.IsAnyCreate())
{
    _accessTracker.WasCreated(env.ExecutingAccount);
}
```

— i.e. on CREATE/CREATE2 frame entry, the new-contract address is
added. Read at `Instructions/EvmInstructions.ControlFlow.cs:229`:

```csharp
bool createInSameTx =
    vmState.AccessTracker.CreateList.Contains(executingAccount);
```

— EIP-6780's gate. On frame dispose with `_canRestore=true`
(VmState.cs:187-191) only the JournalSets are restored; `CreateList`
keeps its entries.

Tx-boundary safety: `TransactionProcessor.cs:215` wraps the tracker
in `using StackAccessTracker accessTracker = new()`. The struct's
`Dispose` (StackAccessTracker.cs:86-91) calls
`TrackingState.ResetAndReturn(state)` which invokes `Clear()`
(lines 111-119 clear `CreateList` alongside the other sets). So
`CreateList` is fresh per tx.

**Invariant analysis.** Within a tx, can a reverted CREATE produce an
observable state-root difference via the ghost CreateList entry?

For A to enter `CreateList`, a CREATE/CREATE2 frame for A must be
entered — which requires A to pass the EIP-684 / EIP-7610 collision
check (otherwise the CREATE frame is never constructed). Therefore:

1. If A had pre-existing non-empty code, nonce, or storage → CREATE2
   at A collides → `WasCreated(A)` never fires.
2. If CREATE succeeded and was committed → A is legitimately in the
   set.
3. If CREATE was reverted at any level → A's state is rolled back at
   the state-journal level (separately from CreateList); A is empty
   again. For a later SELFDESTRUCT from A's code to execute, A must
   first have runnable code. Either (a) another CREATE at A succeeds
   in the same tx (legitimate re-entry → set membership is correct)
   or (b) A has pre-existing code (blocked by 1). No case remains
   where the ghost entry causes an observable divergence.

So nethermind's design relies on an unstated cross-system invariant —
collision check + state journal together prevent any runnable A whose
`CreateList` membership is stale. All other clients defensively
journal the set anyway. Nethermind's design is currently safe but
fragile: any future EIP that permits code to appear at an address
without passing the collision check, or any code path that seeds
`CreateList` without a successful CREATE frame, would silently cause
divergence.

**Verdict: not-journaled, but currently safe by invariant. Flag for
continued watch; it is a latent fragility, not a present bug.**

### ethrex / LEVM — JOURNALED (push_backup / revert_backup chain)

`crates/vm/levm/src/vm.rs:70-87` defines `Substate` containing
`created_accounts: FxHashSet<Address>` alongside `selfdestruct_set`,
`accessed_addresses`, `accessed_storage_slots`, `transient_storage`,
`logs`, `refunded_gas`.

`push_backup` (109-113) moves `self` into a boxed `parent`, creating
a clean child scope. `commit_backup` (118-136) merges the child into
the parent (including `created_accounts.extend(...)`).
`revert_backup` (141-145) discards the child by replacing `self`
with the parent — dropping all child-level mutations including
`created_accounts`.

`is_account_created` (334-341) walks the parent chain, so SELFDESTRUCT
sees an address as created if any journal-ancestor committed its
creation.

SELFDESTRUCT at `crates/vm/levm/src/opcode_handlers/system.rs:601`:
`if vm.substate.is_account_created(&to) { ... vm.substate
.add_selfdestruct(to); }` — correct.

**Verdict: correct journal replay via backup chain.**

## Cross-client summary

| Client      | Data structure                              | Journal? | Replay mechanism                                   |
|-------------|---------------------------------------------|----------|---------------------------------------------------|
| revm/reth   | per-account `CreatedLocal`/`Created` bits   | YES      | `JournalEntry::AccountCreated` revert handler     |
| go-ethereum | per-account `newContract` bool              | YES      | `createContractChange.revert`                     |
| erigon      | per-object `newlyCreated`+`createdContract` | YES      | `createObjectChange` / `resetObjectChange` / `selfdestructChange` reverts |
| besu        | per-tx `UndoSet<Address>` on `TxValues`     | YES      | `MessageFrame.rollback` → `txValues.undoChanges(undoMark)` |
| nethermind  | per-tx `HashSet<AddressAsKey>`              | NO       | — (safe by invariant, not by design)              |
| ethrex LEVM | per-scope `FxHashSet` inside `Substate`     | YES      | `revert_backup` discards child substate           |

Five of six clients explicitly journal. Nethermind does not; its
correctness is a transitive consequence of the EIP-684/EIP-7610
collision check and the separate state journal. The cross-client
behaviour converges on the same observable state root, but only
nethermind derives the invariant structurally; the others enforce it
directly.

## Fuzzing vectors (design-only; not yet executed)

The goal is a sequence that (hypothetically) adds A to
`created_in_tx`, reverts the addition, then exercises the check on A.
If such a sequence existed and nethermind diverged, that would close
the hypothesis. The following vectors systematically exercise the
design space:

### J1 — Baseline sanity
- **J1.1**: CREATE2 at A (fresh address) with init code `PUSH1 0 DUP1
  REVERT` (deploy fails in init). Then external CALL to A (should
  no-op, no code). Then CREATE2 again at same A with different init
  that deploys SELFDESTRUCT to beneficiary B. CALL the new A.
  Expected: full-delete at end of tx (correct for all clients).
- **J1.2**: CREATE2 at A with init that deploys SELFDESTRUCT code.
  CALL A to SELFDESTRUCT. Top-level frame succeeds. Expected:
  A fully deleted.

### J2 — Nested reverts with successful creation then outer revert
- **J2.1**: C → X (depth 1). X CREATE2 at A (depth 2, init succeeds).
  X CALL to A (depth 2'). A SELFDESTRUCTs. X continues, then X
  REVERTs. Expected: A is not destroyed (X's revert rolls back
  creation). All clients agree.
- **J2.2**: Same as J2.1 but X RETURNs success, then C REVERTs.
  Expected: same — no destruction — but via outer scope revert.

### J3 — Nested reverts with creation-reverted but CreateList-ghosted
- **J3.1**: EOA → C (depth 0). C CREATE2 at A (depth 1, init
  deploys). C REVERTs entire top-level. No persistent state. Control
  trivially exits tx. Hypothetically no downstream observable. (A
  ghost in nethermind CreateList is cleared at tx boundary via
  `using` block.)
- **J3.2**: EOA → C (depth 0). C → X (depth 1). X CREATE2 at A
  (depth 2, init succeeds). X REVERTs. Then C CREATE2 at A (salt+code
  chosen to yield same A). Because A was rolled back during X's
  revert, the second CREATE2 succeeds. CALL A; A SELFDESTRUCTs.
  Expected: A fully deleted (correct — the second creation IS in
  this tx). All six clients must agree; this IS where nethermind's
  idempotent `HashSet.Add` happens to be correct by coincidence.

### J4 — Aiming at potential nethermind ghost
- **J4.1**: EOA → C. C → X. X CREATE2 at A (init REVERTs — so A is
  added to nethermind's CreateList, then the CREATE frame's revert
  would normally undo it, but nethermind doesn't). X continues, X
  does CALL to A. A has no code (revert rolled back deployment).
  CALL is no-op. No SELFDESTRUCT reached. Divergence impossible by
  invariant 1 above.
- **J4.2**: Same setup but X tries to EXTDELEGATECALL to A (EOF,
  out of scope at Prague) or uses EIP-7702 delegation pointing from
  an EOA D to address A. But 7702 delegation is set up
  pre-transaction via authorization list, and the EOA D's code is
  `0xef0100 ‖ A`, not A's code. Calling D runs the code at A if any;
  A has no code (rolled back). Still no SELFDESTRUCT.

### J5 — Collision-check side-effect probe (nethermind sequencing)
- **J5.1**: Pre-deploy pre-existing contract at A with non-empty
  code. Tx: EOA → C. C CREATE2 at A (expected: collision failure).
  Verify that nethermind does NOT add A to CreateList on the failed
  path (i.e., `WasCreated` is gated behind the collision check). If
  ordering were inverted, a subsequent scenario where the
  pre-existing A SELFDESTRUCTs from its own code would trigger
  full-delete erroneously. Priority check.
- **J5.2**: Exercise EIP-7610 variant: A has empty code but non-empty
  storage root. CREATE2 at A (collides per EIP-7610 at Prague).
  Ensure no CreateList ghost. Same priority as J5.1.

### J6 — Cross-tx isolation
- **J6.1**: Block with two txs. Tx1: CREATE2 at A; A SELFDESTRUCTs;
  tx1 succeeds → A is fully deleted. Tx2: CREATE2 at A again (same
  salt, same init). Does the nethermind CreateList leak tx1's entry
  into tx2? Per TransactionProcessor.cs:215 (`using` block) and
  `TrackingState.ResetAndReturn`, no leak should occur. Priority
  regression-check vector.

### Priority vectors

- **J5.1** — verifies the collision-check-before-WasCreated ordering
  that makes nethermind's non-journaled design safe.
- **J5.2** — EIP-7610 variant of J5.1 (Prague).
- **J3.2** — double-CREATE2 at same address across an intermediate
  revert; sanity that all clients agree despite different set
  mechanics.
- **J6.1** — tx-boundary cleanup in nethermind.

## Status

**no-divergence-found-but-structural-deviation-flagged** — audited
2026-04-21. Five of six clients journal `created_in_tx` with full
revert replay. Nethermind does not; its correctness depends on an
unstated invariant (collision check + state journal together). No
concrete divergence vector identified at Prague; invariant currently
holds. Filed as a watch-list item for future EIPs that alter code-at-
address semantics.

## Cross-references

- Item #32 (erigon `Selfdestruct` vs. `Selfdestruct6780` at Cancun)
- Item #33 / #34 (besu 6780 path audit)
- Item #62 (EIP-7610 storage-root collision at CREATE/CREATE2,
  Prague) — the collision check that, combined with the state
  journal, secures nethermind's otherwise-unjournaled `CreateList`
