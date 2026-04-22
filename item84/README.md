# Item #84 — EIP-1153 transient storage nested-revert replay (S3.1)

**Status:** no-divergence-found-pending-fuzzing — audited 2026-04-22.

## Question

EIP-1153 defines transient storage: a `(address, slot) → value` map that lives for the duration of a transaction and is **reverted together with its frame** (so writes by a reverted sub-call become invisible to subsequent siblings at the same depth). The write-and-revert behaviour must be consistent with SSTORE's revert semantics — any divergence produces a deep consensus fork visible only in TLOAD return values, never in storage roots.

The probe from WORKLOG.md:711 is:

```
parent() {
    CALL(X) → { TSTORE(k, 1); REVERT; }
    CALL(X) → { TLOAD(k); }        // must return 0
}
```

If any client retains the `k → 1` write after the first sub-call reverts, its second sub-call observes `1` instead of `0` — a semantic divergence between that client and the rest of the network.

Each client uses a *structurally distinct* mechanism to implement revert semantics:

- **revm** — journal with `JournalEntry::TransientStorageChange { address, key, had_value }`; single global `TransientStorage` map; revert replays entries in reverse.
- **go-ethereum** — journal with `transientStorageChange{account, key, prevalue}`; single global `transientStorage` map; revert replays entries.
- **erigon** — journal with `transientStorageChange{account, key, prevalue}`; single global `transientStorage` map (`map[Address]Storage` instead of flat `map[{Address,Key}]` but functionally identical); revert replays entries.
- **besu** — `UndoTable<Address, Bytes32, Bytes32>` — every `put` appends an `UndoEntry(row, col, oldValue)` to a log. Each `MessageFrame` captures `undoMark = transientStorage.mark()` at construction. `frame.rollback()` calls `undoChanges(undoMark)` which walks the undo log in reverse, `put`-ting or `remove`-ing keys back to their pre-mark state.
- **nethermind** — `TransientStorageProvider : PartialStorageProviderBase` shares the exact same change-list + per-cell index stack mechanism as `PersistentStorageProvider`. Snapshot = position in a `List<Change> _changes`; Restore = unwind changes past that position, pop each entry off the per-cell `_intraBlockCache` stack.
- **ethrex LEVM** — `Substate` with `parent: Option<Box<Self>>`. `push_backup()` replaces current with empty and stashes prior as parent. `commit_backup()` merges current into parent via `self.transient_storage.extend(delta.transient_storage)`. `revert_backup()` discards current and adopts parent as self. Reads fall back through the parent chain via `get_transient` recursion.

Five separate architectures — journal/replay (3 clients), undo-log (1), position-based unwind (1), parent-chain stack (1). Any structural defect on the cross-frame boundary would fork.

## Hypotheses

- H1: Every client's TSTORE goes through a journaled/undo-tracked write — no "direct" writes that bypass revert.
- H2: Every client's CALL entry captures a snapshot / mark / checkpoint that covers transient storage, and the snapshot is wired up to a REVERT/exceptional-halt handler that performs the restore.
- H3: Every client's snapshot/restore covers the complete set of transient keys, not just "recent" or "per-account" subsets. A client that snapshotted only account-level changes and missed key-level changes would fork on the parent-nested-write case (parent writes k=1, child writes k=2, child reverts → k should be 1).
- H4: Every client's TLOAD reads the *current* map — correctly observing post-revert state after any prior sibling reverts.
- H5: Cross-frame successful-child case: child writes TSTORE(k, v); child commits; parent TLOADs k — must see `v`. Writes by successful children must survive.
- H6: Cross-frame reverted-child case: child writes TSTORE(k, v); child REVERTs; parent TLOADs k — must see prior value (0 if no prior write). Writes by reverted children must vanish.
- H7: Cross-frame reverted-parent case: parent writes TSTORE(k, v1); parent calls child; child writes TSTORE(k, v2); child *commits*; parent reverts — must see pre-parent value, i.e. k goes back to its pre-parent-frame value (not v1, not v2). Parent-revert must also undo committed-but-nested child's writes.
- H8: TSTORE(k, 0) — explicit zero write — still takes a snapshot so that revert restores the prior value. A client that optimized zero-writes by "not bothering to journal" would fork on probe `TSTORE(k, 5); CALL(→ TSTORE(k, 0); REVERT); TLOAD(k) == ?` where the answer must be 5.

## Findings

All six clients satisfy H1–H8 by source inspection. No divergence found.

### revm

**Data structure.** `JournalInner.transient_storage: TransientStorage = HashMap<(Address, StorageKey), StorageValue>` — one global map on the journal (`revm/crates/context/src/journal/inner.rs:65`). Created once at journal init, cleared between transactions (`:154`, `:188`, `:246`).

**TSTORE** (`inner.rs:1046-1073`):
```rust
pub fn tstore(&mut self, address: Address, key: StorageKey, new: StorageValue) {
    let had_value = if new.is_zero() {
        self.transient_storage.remove(&(address, key))
    } else {
        let previous_value = self.transient_storage.insert((address, key), new).unwrap_or_default();
        if previous_value != new { Some(previous_value) } else { None }
    };
    if let Some(had_value) = had_value {
        self.journal.push(ENTRY::transient_storage_changed(address, key, had_value));
    }
}
```

Three notable traits:
- H8 satisfied: even zero-writes that displace a non-zero prior value DO journal (`remove` returns `Some(prev)` when there was a prior, which triggers the journal push).
- Redundant write optimization (prev == new) skips the journal push — safe because revert-to-equal-value is idempotent.
- New value == prev (value unchanged) doesn't journal.

**TLOAD** (`inner.rs:1032-1037`): direct map read; `unwrap_or_default()` returns zero if absent. Never journals.

**Revert path** (`inner.rs:593-613`):
```rust
pub fn checkpoint_revert(&mut self, checkpoint: JournalCheckpoint) {
    let transient_storage = &mut self.transient_storage;
    ...
    if checkpoint.journal_i < self.journal.len() {
        self.journal.drain(checkpoint.journal_i..).rev().for_each(|entry| {
            entry.revert(state, Some(transient_storage), is_spurious_dragon_enabled);
        });
    }
}
```

And `JournalEntry::TransientStorageChange.revert` (`entry.rs:413-429`):
```rust
JournalEntry::TransientStorageChange { address, key, had_value } => {
    let Some(transient_storage) = transient_storage else { return; };
    let tkey = (address, key);
    if had_value.is_zero() {
        transient_storage.remove(&tkey);
    } else {
        transient_storage.insert(tkey, had_value);
    }
}
```

Symmetric write/revert handling — zero `had_value` restores "key absent" by removing; non-zero `had_value` restores the prior value.

**Opcode plumbing** (`interpreter/src/instructions/host.rs:292-312`): `tstore` calls `context.host.tstore(target_address, index, value)`; `tload` calls `context.host.tload(target_address, *index)`. Both key on `target_address()` (the executing-account; confirmed correct under 7702 in item #83).

### go-ethereum

**Data structure.** `StateDB.transientStorage: transientStorage = map[transientStorageKey]common.Hash` (`core/state/transient_storage.go:34`, `statedb.go:134`) — single map on StateDB. Reset in `finalise` (`statedb.go:1432`) and cloned deeply for copy (`statedb.go:707`).

**Set semantics** (`transient_storage.go:42-49`):
```go
func (t transientStorage) Set(addr common.Address, key, value common.Hash) {
    tsKey := transientStorageKey{addr: addr, key: key}
    if value == (common.Hash{}) { delete(t, tsKey) }
    else { t[tsKey] = value }
}
```

Zero-set is treated as delete (canonical-form optimization).

**TSTORE path** (`statedb.go:543-553`):
```go
func (s *StateDB) SetTransientState(addr common.Address, key, value common.Hash) {
    prev := s.GetTransientState(addr, key)
    if prev == value { return }
    s.journal.transientStateChange(addr, key, prev)
    s.setTransientState(addr, key, value)
}
```

`prev == value` guard (H1 satisfied; idempotent writes skip journal). Otherwise journals the change.

**Revert path** (`journal.go:416-418`):
```go
func (ch transientStorageChange) revert(s *StateDB) {
    s.setTransientState(ch.account, ch.key, ch.prevalue)
}
```

Calls `setTransientState` (lowercase) which bypasses journaling (`statedb.go:557-559`) and writes directly via `transientStorage.Set`. If `prevalue == 0`, `Set` deletes; if non-zero, `Set` writes. H8 satisfied implicitly because the journaled `prev` is exactly what's restored.

**Snapshot/revert** (journal slice length + replay in reverse, shared with SSTORE; framework at `journal.go` and `statedb.go::Snapshot/RevertToSnapshot`).

**Opcode plumbing** (`core/vm/eips.go:204-220`): `opTload` reads `evm.StateDB.GetTransientState(scope.Contract.Address(), hash)`; `opTstore` writes `evm.StateDB.SetTransientState(scope.Contract.Address(), loc.Bytes32(), val.Bytes32())`. Both key on `scope.Contract.Address()` (confirmed executing-account under 7702 in item #83).

### erigon v3.0.0-beta1-3506

**Data structure.** `IntraBlockState.transientStorage: transientStorage = map[accounts.Address]Storage` (`execution/state/intra_block_state.go:176`, `transient_storage.go:28`) — nested map with per-address Storage sub-maps. Reset in `Reset` (`intra_block_state.go:367`) and `Finalise` (`:2230`).

**Set semantics** (`transient_storage.go:36-51`):
```go
func (t transientStorage) Set(addr accounts.Address, key accounts.StorageKey, value uint256.Int) {
    slots, ok := t[addr]
    if value.IsZero() {
        if !ok { return }
        slots[key] = value
        return
    }
    if !ok { slots = make(Storage); t[addr] = slots }
    slots[key] = value
}
```

**Minor semantic difference from geth**: erigon does NOT delete zero-valued entries — it writes zero into the slot map. This is observationally equivalent at the TLOAD level because `Get` returns `uint256.Int{}` (zero) for both absent and zero-valued entries, but it's a memory-retention difference, not a consensus one. Flagged here because readers who notice the asymmetry shouldn't chase it as a bug.

**TSTORE path** (`intra_block_state.go:1440-1456`): matches geth exactly — `prev == value` short-circuit, `journal.append(transientStorageChange{...})`, then `setTransientState` (lowercase, bypasses journaling).

**Revert path** (`journal.go:502-505`): `s.setTransientState(ch.account, ch.key, ch.prevalue)` — same as geth.

**Opcode plumbing** (`execution/vm/instructions.go`): uses `scope.Contract.Address()` for executing-account identity (from item #83 audit).

### besu

**Data structure.** `TxValues.transientStorage: UndoTable<Address, Bytes32, Bytes32>` (`evm/src/main/java/org/hyperledger/besu/evm/frame/TxValues.java:72`). Single Guava Table wrapped in Besu's in-tree `UndoTable` that records every mutation in a linear `undoLog`.

**`UndoTable.put`** (`collections/undo/UndoTable.java:139-143`):
```java
public V put(final R rowKey, final C columnKey, final V value) {
    V oldV = delegate.put(rowKey, columnKey, value);
    undoLog.add(new UndoEntry<>(rowKey, columnKey, oldV));
    return oldV;
}
```

Every write appends an undo entry, unconditionally — no `if oldV == value` guard. This means idempotent writes still add entries. Harmless under revert (replay just re-puts the same value), but increases undo-log length compared to geth/revm/erigon.

**`UndoTable.undo`** (`UndoTable.java:76-88`):
```java
public void undo(final long mark) {
    int pos = undoLog.size() - 1;
    while (pos >= 0 && undoLog.get(pos).level > mark) {
        final var entry = undoLog.get(pos);
        undoLog.remove(pos);
        if (entry.value() == null) { delegate.remove(entry.row(), entry.column()); }
        else { delegate.put(entry.row(), entry.column(), entry.value()); }
        pos--;
    }
}
```

Walks entries with `level > mark` in reverse. If the stored `oldV` was `null` (absent key), remove; otherwise, restore the prior value. H8 is satisfied: zero writes that displaced non-null still journal and the undo re-puts the non-null prior value.

**Frame entry**: each `MessageFrame` captures `undoMark = txValues.transientStorage().mark()` at construction (`MessageFrame.java:294`).

**Revert path**: `AbstractMessageProcessor.clearAccumulatedStateBesidesGasAndOutput` calls `frame.rollback()` at line 134, which calls `txValues.undoChanges(undoMark)` (`MessageFrame.java:1408-1410`), which in turn calls `transientStorage.undo(mark)` (`TxValues.java:134`). `clearAccumulatedStateBesidesGasAndOutput` is invoked from `handleStateGasSpill`, which is invoked from `exceptionalHalt` and `revert` (`:195`, `:207`) — both REVERT opcode and exceptional halts roll back.

**Successful completion**: `completedSuccess` (`:217-221`) commits `WorldUpdater` but does NOT call `frame.rollback()`. Successful children's undo entries remain in the log and will be rolled back only if the parent later reverts (parent's earlier `undoMark` covers them). H5 and H7 both satisfied.

**Opcode plumbing** (`operation/TStoreOperation.java:49`, `TLoadOperation.java:46`): `frame.setTransientStorageValue(frame.getRecipientAddress(), key, value)` / `frame.getTransientStorageValue(frame.getRecipientAddress(), slot)`. Keys on `getRecipientAddress()` (executing-account; confirmed under 7702 in item #83).

### nethermind

**Data structure.** `TransientStorageProvider : PartialStorageProviderBase` (`Nethermind.State/TransientStorageProvider.cs:14`) shares the base class's `_changes: List<Change>` + `_intraBlockCache: Dictionary<StorageCell, StackList<int>>` mechanism with `PersistentStorageProvider` (for regular SSTORE). The ONLY override is `GetCurrentValue` (returns zero if no cached value rather than hitting disk).

**Snapshot** (`PartialStorageProviderBase.cs:59-69`):
```csharp
public int TakeSnapshot(bool newTransactionStart)
{
    int position = _changes.Count - 1;
    if (newTransactionStart && position != Resettable.EmptyPosition)
        _transactionChangesSnapshots.Push(position);
    return position;
}
```

Snapshot = current position in `_changes`.

**Restore** (`PartialStorageProviderBase.cs:76-142`): walks `_changes` from current position back to `snapshot`, popping the per-cell index stack in `_intraBlockCache` for each undone change, and truncating `_changes`. Post-restore the next `GetCurrentValue` returns the pre-change value because the index stack now points at the prior write (or is empty → zero).

**TSTORE/TLOAD plumbing** (`Evm/Instructions/EvmInstructions.Storage.cs:85-116`, `:35-61`): use `vm.VmState.Env.ExecutingAccount` as the storage-cell address (consistent with item #83).

**Snapshot composition**. `WorldState.TakeSnapshot` (`WorldState.cs:345-350`) takes three snapshots simultaneously: persistent storage, transient storage, state. `WorldState.Restore` (`:355-360`) restores all three:
```csharp
public void Restore(Snapshot snapshot)
{
    _persistentStorageProvider.Restore(snapshot.StorageSnapshot.PersistentStorageSnapshot);
    _transientStorageProvider.Restore(snapshot.StorageSnapshot.TransientStorageSnapshot);
    _stateProvider.Restore(snapshot.StateSnapshot);
}
```

`Snapshot.cs:31-36` defines the composite struct. CALL-entry and REVERT pathways (EvmInstructions.Call.cs, verified in item #81) use `state.TakeSnapshot()` / `state.Restore(snapshot)` — same mechanism as SSTORE, no divergent code path.

### ethrex LEVM

**Data structure.** `Substate` is a *linked list* of per-frame substates, each holding its own `transient_storage: TransientStorage` (`crates/vm/levm/src/vm.rs:70-87`):
```rust
pub struct Substate {
    parent: Option<Box<Self>>,
    ...
    transient_storage: TransientStorage,  // FxHashMap<(Address, U256), U256>
    logs: Vec<Log>,
}
```

**`push_backup`** (`vm.rs:109-113`): stashes current state as parent, starts fresh.
**`commit_backup`** (`vm.rs:118-136`): merges current into parent via `self.transient_storage.extend(delta.transient_storage)`. Child's writes flow up to parent.
**`revert_backup`** (`vm.rs:141-145`): discards current, adopts parent as self. Child's writes vanish.

**`set_transient`** (`vm.rs:357-359`):
```rust
pub fn set_transient(&mut self, to: &Address, key: &U256, value: U256) {
    self.transient_storage.insert((*to, *key), value);
}
```

Writes ONLY into the current (top-of-stack) substate's local map — never touches parent. So the per-frame isolation is automatic by construction. Zero-writes *do* insert a zero entry (rather than removing) — observationally equivalent because `get_transient` returns zero for absent keys too.

**`get_transient`** (`vm.rs:344-354`):
```rust
pub fn get_transient(&self, to: &Address, key: &U256) -> U256 {
    self.transient_storage.get(&(*to, *key)).copied().unwrap_or_else(|| {
        self.parent.as_ref().map(|parent| parent.get_transient(to, key)).unwrap_or_default()
    })
}
```

Recursively walks the parent chain on miss — reads see any value written in the current frame OR any ancestor. H5/H6/H7 all satisfied by construction: reverted frames have their substate discarded (reads fall through to parent); committed frames have their map merged into parent via `extend`.

**Frame lifecycle** (`opcode_handlers/system.rs:1042-1067`):
```rust
self.substate.push_backup();
...
pub fn handle_state_backup(&mut self, ctx_result: &ContextResult) -> Result<(), VMError> {
    if ctx_result.is_success() {
        self.substate.commit_backup();
    } else {
        self.substate.revert_backup();
        self.restore_cache_state()?;
    }
    ...
}
```

`push_backup` at every CALL entry (lines 826, 1042 — CREATE and CALL family both hit it); `commit_backup` on success, `revert_backup` on failure.

**Opcode plumbing** (`opcode_handlers/stack_memory_storage_flow.rs:186-221`): TLOAD uses `vm.substate.get_transient(&vm.current_call_frame.to, &key)`; TSTORE uses `vm.substate.set_transient(&vm.current_call_frame.to, &key, value)`. Keys on `current_call_frame.to` (executing-account; confirmed under 7702 in item #83).

### Cross-client cross-reference

| behaviour | revm | geth | erigon | besu | nethermind | ethrex LEVM |
|-----------|------|------|--------|------|------------|-------------|
| mechanism | journal replay | journal replay | journal replay | undo log | position-unwind | parent-chain stack |
| backing map | single flat HashMap | single flat map | nested addr→(key→val) map | Guava Table (undo-tracked) | change-list + per-cell idx stack | per-frame local map, parent chain |
| mark/snapshot | `JournalCheckpoint { journal_i }` | journal slice length | journal slice length | `undoMark = transientStorage.mark()` | `_changes.Count - 1` | implicit (`push_backup`) |
| TSTORE skip if unchanged? | yes (L1060) | yes (L548) | yes (L1445) | no (always journals) | — (provider-level dedupe elsewhere) | no (always writes) |
| zero-TSTORE stores vs deletes? | deletes (L1051) | deletes (L44) | stores zero (L42) | stores zero (UndoTable) | stores zero | stores zero |
| restore hook | `entry.revert(state, Some(tstorage), ...)` | `transientStorageChange.revert` | `transientStorageChange.revert` | `transientStorage.undo(mark)` | `TransientStorageProvider.Restore` | `revert_backup` pops parent |
| called on REVERT? | yes (`checkpoint_revert`) | yes (`RevertToSnapshot`) | yes (`RevertToSnapshot`) | yes (`frame.rollback()` from `handleStateGasSpill`) | yes (`WorldState.Restore` from CALL handler) | yes (`handle_state_backup`) |
| called on exceptional halt? | yes | yes | yes | yes | yes | yes |

All six clients: yes / yes / yes on the three bottom rows. The storage-vs-deletes variation on zero-writes is observationally invisible (TLOAD returns zero regardless) and does not constitute divergence.

## Fuzzing vectors

Mainline positive controls (should ALL pass — client that diverges has a deep revert-replay bug):

- **T1.1 — sibling-revert replay (the canonical probe).** Parent: `CALL(X, →{ TSTORE(5, 0x42); REVERT; })`; then `CALL(X, →{ TLOAD(5); MSTORE; RETURN; })`. Expected: returned word = 0. Target `X` must be a fixed contract so both sub-calls share the same executing-account namespace.
- **T1.2 — self-sibling: parent IS X.** Parent writes TSTORE then CALLs itself → child TSTOREs & REVERTs → parent TLOADs. Same slot must read 0 (child's revert rolls back only the child's write, not the parent's).
- **T2.1 — parent-write survives reverted child.** Parent: `TSTORE(5, 0x11); CALL(self, →{ TSTORE(5, 0x22); REVERT; }); TLOAD(5);` — expected `0x11`. Tests that child's revert undoes *only child's* write, not parent's prior write.
- **T3.1 — successful child's writes reach parent (H5).** Parent: `CALL(self, →{ TSTORE(5, 0x77); STOP; }); TLOAD(5);` — expected `0x77`.
- **T3.2 — parent reverts cascade even committed children (H7).** Outer: `CALL(self, →{ TSTORE(5, 0x33); CALL(self, →{ TSTORE(5, 0x44); STOP; }); REVERT; }); TLOAD(5);` — expected `0`. The inner child committed, but the middle frame reverted, so both inner's `0x44` and middle's `0x33` must vanish.
- **T4.1 — zero-write displaces prior (H8).** Parent: `TSTORE(5, 0x55); CALL(self, →{ TSTORE(5, 0); REVERT; }); TLOAD(5);` — expected `0x55`. A client that treats TSTORE(k, 0) as a no-op (because value is zero) would fork: it would not journal, and the revert wouldn't restore the prior `0x55` (which would already be overwritten if the zero-write actually happened without journaling; *but* it was journaled, so the zero was temporarily in effect, and revert restores `0x55`).
- **T4.2 — zero-overwriting-zero (idempotent).** Parent: `TSTORE(5, 0); TLOAD(5);` — expected 0. Trivial but catches off-by-one snapshot bugs.
- **T5.1 — cross-contract namespace isolation.** Parent calls child A (different address); child A: `TSTORE(5, 0x99); STOP`. Parent: `TLOAD(5);` — expected `0`. Child's TSTORE is namespaced to `A`, not to parent. A client that failed the item #83 separation (executing-account vs bytecode-source) would also fail this, but the detection mode is TLOAD-level and different from item #83's LOG-level mode.

Priority adversarial vectors (higher chance of catching a real bug):

- **T6.1 (priority) — deep nested stack: A→B→A→B→A where each layer writes-and-reverts a different slot.**
  - Layer 0 (parent): TSTORE(1, 0x01); CALL → layer 1 (→ TSTORE(2, 0x02); CALL → layer 2 (→ TSTORE(3, 0x03); CALL → layer 3 (→ TSTORE(4, 0x04); CALL → layer 4 (→ TSTORE(5, 0x05); REVERT); REVERT); REVERT); STOP; ); TLOAD all of 1..5.
  - Expected: TLOAD(1)=0x01, TLOAD(2)=0, TLOAD(3)=0, TLOAD(4)=0, TLOAD(5)=0.
  - Each revert at depth d must undo exactly depth d's writes and the writes of any committed descendants at depth > d, without leaking to depth < d.
  - Probes besu's `UndoTable` mark nesting, nethermind's `_intraBlockCache` stack integrity, and ethrex's parent-chain unwinding.
- **T6.2 (priority) — interleaved write / call / revert pattern.**
  - Parent: TSTORE(1, 0xAA); CALL(→{ TSTORE(2, 0xBB); STOP; }); TSTORE(1, 0xCC); CALL(→{ TSTORE(2, 0xDD); REVERT; }); TLOAD(1); TLOAD(2).
  - Expected: TLOAD(1)=0xCC, TLOAD(2)=0xBB. Exercises that the journal/undo mechanism correctly handles interleaved commits and reverts in the same parent frame.
- **T6.3 — TSTORE inside a STATICCALL frame.** Per EIP-1153 §semantics, TSTORE in static context must abort (`WRITEPROTECTION` or equivalent). But under 7702: `STATICCALL(A)` where `A` has a delegation designator to `B` — the static flag must propagate into B's execution. Probe: `STATICCALL(A, →{ TSTORE(5, 0x77); })` — expected TSTORE reverts with ILLEGAL_STATE_CHANGE and leaves transient storage unchanged. This overlaps with S3.2 (separate item) but is worth including here to sanity-check the propagation.
- **T6.4 — SELFDESTRUCT interaction.** Parent (created-in-tx) writes TSTORE(5, 0xDEAD); SELFDESTRUCT; second call → TLOAD(5). EIP-6780 says the account is deleted; transient storage is transaction-scoped and survives the selfdestruct. Expected: TLOAD(5) = 0xDEAD. Tests that transient storage is NOT tied to account existence.
- **T6.5 — gas exhaustion during TSTORE write.** Parent: TSTORE(5, 0x66); `CALL(self, gas_limit=INSUFFICIENT, →{ TSTORE(5, 0x77); /* runs out of gas */ }); TLOAD(5);` — expected `0x66`. Same as T4.1 but triggered by OOG rather than explicit REVERT. Exceptional-halt path must invoke the same rollback.

## Negative controls (should fail catastrophically — guaranteed divergence if any client has a bug)

- **N1 — "missed journaling on zero-write"**: a client that treated `TSTORE(k, 0)` as a no-op when prev == 0 (correct) but ALSO skipped journaling when prev != 0 (incorrect) would fail T4.1. Detection: T4.1's returned word is `0` instead of `0x55` — observable in a single tx receipt comparison.
- **N2 — "forgot to wire transient to snapshot"**: a client where `TakeSnapshot()` did NOT capture transient storage would return `0x42` in T1.1 (child's TSTORE persisted). Detection: T1.1's returned word is `0x42` instead of `0`.
- **N3 — "per-account journal bucket"**: a client that journaled per-account but missed per-key granularity would produce wrong values for T6.2 (interleaved writes in same account but different keys).

## Notes on the SSTORE↔TSTORE mechanism sharing

Two of the six clients (nethermind explicitly via `PartialStorageProviderBase`, revm implicitly via shared `JournalEntry` enum) use *the exact same* snapshot/restore machinery for both SSTORE and TSTORE. This is a refactoring-safety property: a bug in revert semantics would affect both, making it visible in SSTORE consensus tests, which are far more extensively tested than TSTORE.

The other four clients (geth, erigon, besu, ethrex LEVM) use *closely parallel* mechanisms with shared top-level plumbing (same journal/undo framework, different entry kinds). Bugs specific to transient-only code paths could slip through SSTORE test suites.

## Why fuzzing here is worth it

The audit surface is narrow — five primary divergence modes, all identified — and the source consistency is high. But transient storage is only two forks old (Cancun, 2024) and EIP-1153 semantics at frame boundaries were never a source of real-world stress. The probe T1.1 is cheap (two sub-calls, ~30 bytes of bytecode per frame), produces a scalar output, and trivially differs in the negative case. T6.1 at depth 5 is only slightly more expensive and catches a strictly larger class of bugs.

No code changes warranted by this audit.
