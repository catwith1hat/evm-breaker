---
status: final
impact: none
last_update: 2026-05-08
builds_on: [81, 83]
eips: [EIP-1153]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 84: EIP-1153 transient storage nested-revert replay at Prague/Osaka

## Summary

Six-client audit of EIP-1153 transient storage (TLOAD `0x5C` /
TSTORE `0x5D`) under nested-revert conditions at the
Prague/Osaka (Fusaka EL) target. EIP-1153 defines transient
storage as a `(address, slot) → value` map that lives for the
duration of a transaction and reverts together with its frame:
writes by a sub-call that REVERTs (or halts exceptionally) must
become invisible to subsequent siblings at the same depth. The
canonical probe is:

```
parent() {
    CALL(X) → { TSTORE(k, 1); REVERT; }
    CALL(X) → { TLOAD(k); }        // must return 0
}
```

A client that retains the `k → 1` write past the first
sub-call's revert observes 1 instead of 0 in the second
sub-call — a deep consensus fork visible only in TLOAD return
values, never in storage roots.

Each client uses a structurally distinct revert-replay
mechanism. All five mechanisms produce identical observable
behaviour:

| Client      | Mechanism                                                                                         | Storage layout                                              |
|-------------|---------------------------------------------------------------------------------------------------|-------------------------------------------------------------|
| revm/reth   | `JournalEntry::TransientStorageChange { address, key, had_value }` replayed in reverse on revert  | flat `HashMap<(Address, StorageKey), StorageValue>`         |
| geth        | `transientStorageChange{account, key, prevalue}` journal entry; revert calls `setTransientState`  | flat `map[transientStorageKey]common.Hash`                  |
| erigon      | `transientStorageChange{account, key, prevalue}` journal entry; revert calls `setTransientState`  | nested `map[Address]Storage`                                |
| besu        | `UndoTable<Address, Bytes32, Bytes32>` with per-mutation undo log; per-frame `undoMark`           | Guava Table wrapped in besu's in-tree `UndoTable`           |
| nethermind  | `TransientStorageProvider : PartialStorageProviderBase` shares change-list + per-cell index stack with `PersistentStorageProvider` | `List<Change>` + `Dictionary<StorageCell, StackList<int>>` |
| ethrex      | `Substate` parent-chain stack — `push_backup`/`commit_backup`/`revert_backup`                     | per-frame `transient_storage: TransientStorage`             |

Status `source-code-reviewed`, impact `none`. Osaka introduces
no change to EIP-1153 semantics.

Two of the six clients use the *exact same* snapshot/restore
machinery for both SSTORE and TSTORE (nethermind explicitly via
`PartialStorageProviderBase`, revm implicitly via shared
`JournalEntry` enum) — a refactoring-safety property that makes
TSTORE bugs visible in SSTORE consensus tests. The other four
use closely parallel mechanisms.

## Question

For EIP-1153 transient storage at the Fusaka EL fork target, do
all six clients agree on:

  1. TSTORE writes go through a journaled / undo-tracked path
     — no "direct" writes that bypass the revert mechanism?
  2. CALL/CALLCODE/DELEGATECALL/STATICCALL frame entry captures
     a snapshot/mark/checkpoint that covers transient storage?
  3. REVERT and exceptional-halt paths invoke the same restore?
  4. Snapshot/restore covers full key-level granularity (not
     just per-account)?
  5. TLOAD reads the *current* (post-revert) map — observing
     revert state correctly?
  6. Cross-frame successful-child writes survive into the
     parent (H5)?
  7. Cross-frame reverted-child writes vanish in the parent
     (H6)?
  8. Cross-frame reverted-parent rollback also undoes
     committed-but-nested child writes (H7)?
  9. TSTORE(k, 0) — explicit zero-write — still takes a
     snapshot so revert restores the prior value (H8)?
  10. TSTORE keys on `executing_account` (per item #83 — for
      7702-delegated authorities, the storage namespace is the
      authority `A`, not the delegation target `B`)?
  11. Osaka introduces no change?

## Hypotheses

- **H1.** Every client's TSTORE goes through a journaled /
  undo-tracked write — no bypass.
- **H2.** Every client's CALL entry captures a snapshot / mark
  / checkpoint that covers transient storage; the snapshot is
  wired up to the REVERT / exceptional-halt restore handler.
- **H3.** Snapshot/restore covers the complete set of transient
  keys with key-level granularity. A per-account-only mechanism
  would fork on T6.2 (interleaved keys in the same account).
- **H4.** TLOAD reads the current map, observing post-revert
  state correctly.
- **H5.** Cross-frame successful-child case: child writes
  survive into the parent.
- **H6.** Cross-frame reverted-child case: child writes vanish
  on revert.
- **H7.** Cross-frame reverted-parent case: parent's revert
  undoes committed-but-nested child's writes too. The journal
  / undo-mark / parent chain captures the entire frame's
  descendant writes.
- **H8.** TSTORE(k, 0) — explicit zero-write — still takes a
  snapshot so revert restores the prior value.
- **H9.** TSTORE keys on `executing_account` (item #83).
- **H10.** Osaka introduces no change to EIP-1153 semantics.

## Findings

### geth

geth's transient storage is a flat map on `StateDB`, journaled
via `transientStorageChange`:

```go
// core/state/transient_storage.go:42-49 (the underlying map's Set)
func (t transientStorage) Set(addr common.Address, key, value common.Hash) {
    tsKey := transientStorageKey{addr: addr, key: key}
    if value == (common.Hash{}) {
        delete(t, tsKey)
    } else {
        t[tsKey] = value
    }
}

// core/state/statedb.go:543-559 (StateDB SetTransientState wrapper)
// SetTransientState sets transient storage for a given account. It
// adds the change to the journal so that it can be rolled back
// to its previous value if there is a revert.
func (s *StateDB) SetTransientState(addr common.Address, key, value common.Hash) {
    prev := s.GetTransientState(addr, key)
    if prev == value {
        return
    }
    s.journal.transientStateChange(addr, key, prev)
    s.setTransientState(addr, key, value)
}

// setTransientState is a lower level setter for transient storage. It
// is called during a revert to prevent modifications to the journal.
func (s *StateDB) setTransientState(addr common.Address, key, value common.Hash) {
    s.transientStorage.Set(addr, key, value)
}
```

Two notable properties:

1. `prev == value` short-circuit (line 548-550): idempotent
   writes don't journal — safe because revert-to-equal-value is
   a no-op anyway.
2. `journal.transientStateChange(addr, key, prev)` is called
   before `setTransientState` — the journal records the
   pre-write value, so revert restores it.

Revert handler at `core/state/journal.go:416-418`:

```go
func (ch transientStorageChange) revert(s *StateDB) {
    s.setTransientState(ch.account, ch.key, ch.prevalue)
}
```

Calls the lowercase `setTransientState` to bypass journaling —
preventing infinite recursion on revert. If `prevalue` is zero,
the inner `transientStorage.Set` deletes the key; if non-zero,
it writes. **H8 is satisfied:** the journaled `prev` is exactly
what's restored, regardless of whether the new value was zero
or not.

Opcode plumbing at `core/vm/eips.go:200-218`:

```go
// opTload implements TLOAD opcode
func opTload(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    loc := scope.Stack.peek()
    hash := common.Hash(loc.Bytes32())
    val := evm.StateDB.GetTransientState(scope.Contract.Address(), hash)
    loc.SetBytes(val.Bytes())
    return nil, nil
}

// opTstore implements TSTORE opcode
func opTstore(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    loc := scope.Stack.pop()
    val := scope.Stack.pop()
    evm.StateDB.SetTransientState(scope.Contract.Address(), loc.Bytes32(), val.Bytes32())
    return nil, nil
}
```

Both opcodes key on `scope.Contract.Address()` — the executing
account (item #83 confirms this is `A` for 7702-delegated
calls, not `B`). TSTORE has the static-context guard
`evm.readOnly`. Snapshot/revert is shared with SSTORE through
the StateDB framework.

### besu

besu's transient storage uses an `UndoTable` — a Guava Table
wrapper that records every mutation in a linear undo log. The
storage lives on per-tx `TxValues`:

```java
// TxValues.java (per-tx-shared transient storage)
record TxValues(
    UndoSet<Address> warmedUpAddresses,
    UndoMap<Address, StorageSlotKey, UInt256> warmedUpStorage,
    // ...
    UndoTable<Address, Bytes32, Bytes32> transientStorage,
    // ...
)
```

Each `MessageFrame` captures `undoMark = txValues.transientStorage().mark()`
at construction (`MessageFrame.java:294`, also covering all
other UndoSets/UndoMaps in TxValues). Rollback calls
`txValues.undoChanges(undoMark)` which walks `transientStorage.undo(mark)`.

TSTORE handler at
`evm/.../operation/TStoreOperation.java:35-52`:

```java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    final UInt256 key = UInt256.fromBytes(frame.popStackItem());
    final UInt256 value = UInt256.fromBytes(frame.popStackItem());

    final long cost = gasCalculator().getTransientStoreOperationGasCost();

    final long remainingGas = frame.getRemainingGas();
    if (frame.isStatic()) {
        return new OperationResult(remainingGas, ExceptionalHaltReason.ILLEGAL_STATE_CHANGE);
    } else if (remainingGas < cost) {
        return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
    } else {
        frame.setTransientStorageValue(frame.getRecipientAddress(), key, value);
        return new OperationResult(cost, null);
    }
}
```

Calls `frame.setTransientStorageValue(...)` which in turn calls
`txValues.transientStorage().put(addr, key, value)`. The
`UndoTable.put` implementation:

```java
// collections/undo/UndoTable.java:139-143
public V put(final R rowKey, final C columnKey, final V value) {
    V oldV = delegate.put(rowKey, columnKey, value);
    undoLog.add(new UndoEntry<>(rowKey, columnKey, oldV));
    return oldV;
}
```

Every write **unconditionally** appends an undo entry — no
`if oldV == value` guard. Idempotent writes still add entries
(harmless under revert; just bloats the log).

`UndoTable.undo(mark)`:

```java
// UndoTable.java:76-88
public void undo(final long mark) {
    int pos = undoLog.size() - 1;
    while (pos >= 0 && undoLog.get(pos).level > mark) {
        final var entry = undoLog.get(pos);
        undoLog.remove(pos);
        if (entry.value() == null) {
            delegate.remove(entry.row(), entry.column());
        } else {
            delegate.put(entry.row(), entry.column(), entry.value());
        }
        pos--;
    }
}
```

Walks entries with `level > mark` in reverse. Stored `oldV ==
null` (key was absent) → remove; non-null → restore prior
value. **H8 is satisfied:** zero writes that displaced a
non-null prior still journal, and the undo re-puts the
non-null prior.

Frame lifecycle: `frame.rollback()` is called from
`AbstractMessageProcessor.handleStateGasSpill`, which is
invoked from `exceptionalHalt` and `revert`. Successful
completion does NOT call rollback — committed children's undo
entries remain in the log and roll back only if the parent
later reverts (parent's earlier `undoMark` covers them). H5
and H7 both satisfied.

TSTORE keys on `frame.getRecipientAddress()` (the executing
account, item #83).

### erigon

erigon's transient storage is a nested map and the journal/revert
plumbing mirrors geth's:

```go
// execution/state/transient_storage.go:27-51
type transientStorage map[accounts.Address]Storage

func (t transientStorage) Set(addr accounts.Address, key accounts.StorageKey, value uint256.Int) {
    slots, ok := t[addr]
    if value.IsZero() {
        if !ok {
            return
        }
        slots[key] = value
        return
    }
    if !ok {
        slots = make(Storage)
        t[addr] = slots
    }
    slots[key] = value
}
```

**Minor semantic difference from geth:** erigon does NOT delete
the slot map entry on zero-write; it writes zero into the
existing slot map. This is observationally equivalent at the
TLOAD level (`Get` returns `uint256.Int{}` for both absent and
zero-valued entries) but is a memory-retention difference, not
a consensus one.

```go
// execution/state/intra_block_state.go:1444-1456 (SetTransientState)
func (sdb *IntraBlockState) SetTransientState(addr accounts.Address, key accounts.StorageKey, value uint256.Int) {
    prev := sdb.GetTransientState(addr, key)
    if prev == value {
        return
    }
    sdb.journal.append(transientStorageChange{
        account:  addr,
        key:      key,
        prevalue: prev,
    })
    sdb.setTransientState(addr, key, value)
}
```

Same `prev == value` short-circuit and same journal-append
pattern as geth. Revert handler at
`execution/state/journal.go:502-505`:

```go
func (ch transientStorageChange) revert(s *IntraBlockState) error {
    s.setTransientState(ch.account, ch.key, ch.prevalue)
    return nil
}
```

Same as geth's. Snapshot/revert shares the journal slice
length + replay-in-reverse mechanism with SSTORE.

Opcode plumbing at `execution/vm/instructions.go` keys on
`scope.Contract.Address()` (item #83).

### revm

revm uses a flat global `TransientStorage = HashMap<(Address,
StorageKey), StorageValue>` on the journal:

```rust
// crates/context/src/journal/inner.rs:1027-1072
/// Read transient storage tied to the account.
///
/// EIP-1153: Transient storage opcodes
#[inline]
pub fn tload(&mut self, address: Address, key: StorageKey) -> StorageValue {
    self.transient_storage
        .get(&(address, key))
        .copied()
        .unwrap_or_default()
}

/// Store transient storage tied to the account.
///
/// If values is different add entry to the journal
/// so that old state can be reverted if that action is needed.
///
/// EIP-1153: Transient storage opcodes
#[inline]
pub fn tstore(&mut self, address: Address, key: StorageKey, new: StorageValue) {
    let had_value = if new.is_zero() {
        // if new values is zero, remove entry from transient storage.
        // if previous values was some insert it inside journal.
        // If it is none nothing should be inserted.
        self.transient_storage.remove(&(address, key))
    } else {
        // insert values
        let previous_value = self
            .transient_storage
            .insert((address, key), new)
            .unwrap_or_default();

        // check if previous value is same
        if previous_value != new {
            // if it is different, insert previous values inside journal.
            Some(previous_value)
        } else {
            None
        }
    };

    if let Some(had_value) = had_value {
        // insert in journal only if value was changed.
        self.journal
            .push(ENTRY::transient_storage_changed(address, key, had_value));
    }
}
```

Three properties:

1. **H8 satisfied:** zero-writes that displace a non-zero prior
   still journal — the `remove` returns `Some(prev)` when there
   was a prior value, which triggers the `if let Some(had_value)`
   journal push.
2. Idempotent writes (prev == new) skip journal — same
   optimization as geth/erigon.
3. Zero-write removes the key from the map, mirroring geth's
   `delete` (but unlike erigon's "store zero in slot map").

Revert handler at
`crates/context/interface/src/journaled_state/entry.rs:413-429`:

```rust
JournalEntry::TransientStorageChange {
    address,
    key,
    had_value,
} => {
    let Some(transient_storage) = transient_storage else {
        return;
    };
    let tkey = (address, key);
    if had_value.is_zero() {
        // if previous value is zero, remove it
        transient_storage.remove(&tkey);
    } else {
        // if not zero, reinsert old value to transient storage.
        transient_storage.insert(tkey, had_value);
    }
}
```

Symmetric write/revert. Zero `had_value` restores "key absent"
via remove; non-zero `had_value` restores the prior value via
insert.

Opcode plumbing at
`crates/interpreter/src/instructions/host.rs` calls
`context.host.tstore(target_address, index, value)` and
`context.host.tload(target_address, *index)` — both key on
`target_address()` (item #83).

reth wires this revm via standard reuse pattern; no overrides.

### ethrex

ethrex uses a parent-chain `Substate` stack with per-frame
local maps:

```rust
// crates/vm/levm/src/vm.rs:69-87
pub struct Substate {
    parent: Option<Box<Self>>,
    selfdestruct_set: FxHashSet<Address>,
    accessed_addresses: FxHashSet<Address>,
    accessed_storage_slots: FxHashMap<Address, FxHashSet<H256>>,
    created_accounts: FxHashSet<Address>,
    pub refunded_gas: u64,
    transient_storage: TransientStorage,
    logs: Vec<Log>,
}
```

`push_backup`/`commit_backup`/`revert_backup` lifecycle is
covered in item #81 (the same machinery is used for
`created_accounts` per EIP-6780). For transient storage:

```rust
// vm.rs:343-359
/// Return the data associated with a transient storage entry, or zero if not present.
pub fn get_transient(&self, to: &Address, key: &U256) -> U256 {
    self.transient_storage
        .get(&(*to, *key))
        .copied()
        .unwrap_or_else(|| {
            self.parent
                .as_ref()
                .map(|parent| parent.get_transient(to, key))
                .unwrap_or_default()
        })
}

/// Return the data associated with a transient storage entry, or zero if not present.
pub fn set_transient(&mut self, to: &Address, key: &U256, value: U256) {
    self.transient_storage.insert((*to, *key), value);
}
```

Two structural observations:

1. **`set_transient` writes ONLY into the current
   (top-of-stack) substate's local map.** It never touches the
   parent. Per-frame isolation is automatic — the moment a
   parent calls a child, `push_backup` clones the substate
   pointer, and any child writes land in the child's local map.
2. **`get_transient` recursively walks the parent chain on
   miss.** Reads see any value written in the current frame OR
   in any ancestor. H5/H6/H7 all satisfied:
   - **Successful child:** `commit_backup` calls
     `self.transient_storage.extend(delta.transient_storage)` —
     child's writes flow up.
   - **Reverted child:** `revert_backup` discards the current
     substate; child's writes vanish; reads from then on fall
     through to the parent.
   - **Reverted parent:** the parent's substate is itself a
     child of *its* parent; when the parent reverts, the
     parent's substate (including any committed grandchild
     writes that flowed up) is discarded as a unit.

`TSTORE` semantics: zero-writes *do* insert a zero entry rather
than removing — observationally equivalent because
`get_transient` returns zero for absent keys too.

Opcode plumbing at
`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs`:
TLOAD uses `vm.substate.get_transient(&vm.current_call_frame.to, &key)`;
TSTORE uses `vm.substate.set_transient(&vm.current_call_frame.to, &key, value)`.
Both key on `current_call_frame.to` (item #83).

### nethermind

nethermind's `TransientStorageProvider` shares its entire
revert mechanism with `PersistentStorageProvider` via a common
base class:

```csharp
// Nethermind.State/TransientStorageProvider.cs
internal sealed class TransientStorageProvider(ILogManager? logManager) : PartialStorageProviderBase(logManager)
{
    /// <summary>
    /// Get the storage value at the specified storage cell
    /// </summary>
    /// <param name="storageCell">Storage location</param>
    /// <returns>Value at cell</returns>
    protected override ReadOnlySpan<byte> GetCurrentValue(in StorageCell storageCell) =>
        TryGetCachedValue(storageCell, out byte[]? bytes) ? bytes! : StorageTree.ZeroBytes;
}
```

The ONLY override is `GetCurrentValue` — and it differs from
the persistent provider only in returning `ZeroBytes` instead
of hitting disk on cache miss. Snapshot/restore, change-list
management, and per-cell index stack are all inherited from
`PartialStorageProviderBase`.

`PartialStorageProviderBase.TakeSnapshot`:

```csharp
public int TakeSnapshot(bool newTransactionStart)
{
    int position = _changes.Count - 1;
    if (newTransactionStart && position != Resettable.EmptyPosition)
        _transactionChangesSnapshots.Push(position);
    return position;
}
```

Snapshot = current position in `_changes`. `Restore(snapshot)`
walks `_changes` from current position back to `snapshot`,
popping the per-cell `_intraBlockCache` index stack for each
undone change and truncating `_changes`. Post-restore
`GetCurrentValue` returns the pre-change value (because the
per-cell index stack now points at the prior write, or is
empty → `ZeroBytes`).

Composite snapshot: `WorldState.TakeSnapshot` takes three
snapshots simultaneously (persistent, transient, state);
`WorldState.Restore` restores all three:

```csharp
public void Restore(Snapshot snapshot)
{
    _persistentStorageProvider.Restore(snapshot.StorageSnapshot.PersistentStorageSnapshot);
    _transientStorageProvider.Restore(snapshot.StorageSnapshot.TransientStorageSnapshot);
    _stateProvider.Restore(snapshot.StateSnapshot);
}
```

CALL-entry and REVERT pathways
(`Nethermind.Evm/Instructions/EvmInstructions.Call.cs`) use
`state.TakeSnapshot()` / `state.Restore(snapshot)` — same
mechanism as SSTORE.

Opcode handlers at
`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:36-71`
(TLOAD) and `:86-`(TSTORE):

```csharp
[SkipLocalsInit]
public static EvmExceptionType InstructionTLoad<TGasPolicy, TTracingInst>(...)
{
    Metrics.TloadOpcode++;
    TGasPolicy.Consume(ref gas, GasCostOf.TLoad);

    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;

    StorageCell storageCell = new(vm.VmState.Env.ExecutingAccount, in result);
    ReadOnlySpan<byte> value = vm.WorldState.GetTransientState(in storageCell);

    EvmExceptionType pushResult = stack.PushBytes<TTracingInst>(value);
    // ...
}

[SkipLocalsInit]
public static EvmExceptionType InstructionTStore<TGasPolicy>(...)
{
    Metrics.TstoreOpcode++;

    VmState<TGasPolicy> vmState = vm.VmState;

    // Disallow storage modification during static calls.
    if (vmState.IsStatic) goto StaticCallViolation;

    TGasPolicy.Consume(ref gas, GasCostOf.TStore);

    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;

    StorageCell storageCell = new(vmState.Env.ExecutingAccount, in result);
    Span<byte> bytes = stack.PopWord256();

    vm.WorldState.SetTransientState(in storageCell, !bytes.IsZero() ? bytes.ToArray() : BytesZero32);
    // ...
}
```

Both key on `vm.VmState.Env.ExecutingAccount` (item #83).
TSTORE has the static-context guard. Notable: storage cells
constructed for both opcodes use `Env.ExecutingAccount` (NOT
`Env.CodeSource`) — so 7702 delegation correctly namespaces
TSLoad/TStore on the authority `A`, not the target `B`.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                | geth                                             | besu                                            | erigon                                          | revm                                                  | ethrex                                            | nethermind                                                            |
|-------------------------------------------|--------------------------------------------------|-------------------------------------------------|--------------------------------------------------|--------------------------------------------------------|----------------------------------------------------|-----------------------------------------------------------------------|
| H1: TSTORE journaled                      | `journal.transientStateChange(addr, key, prev)`  | `UndoTable.put` always appends `UndoEntry`     | same as geth                                    | `journal.push(transient_storage_changed(...))`         | per-frame substate is itself the journal           | `_changes.Add(...)` + `_intraBlockCache` stack push                   |
| H2: snapshot/mark covers transient        | journal slice length (shared with SSTORE)        | `undoMark` covers all UndoTables in TxValues   | same                                            | `JournalCheckpoint { journal_i }` (shared with SSTORE) | `push_backup` covers entire substate               | `Snapshot.TransientStorageSnapshot` (shared with SSTORE in `WorldState.Restore`) |
| H3: revert on REVERT opcode               | `RevertToSnapshot` replays journal              | `frame.rollback()` from `handleStateGasSpill` | same as geth                                    | `checkpoint_revert` replays journal                    | `revert_backup` discards substate                  | `WorldState.Restore(snapshot)` walks change list back                 |
| H3: revert on exceptional halt            | yes                                              | yes                                              | yes                                             | yes                                                    | yes                                                | yes                                                                   |
| H4: TLOAD reads current map               | `transientStorage.Get(addr, key)`               | `txValues.transientStorage().get(addr, key)`   | same as geth                                    | `transient_storage.get(&(addr, key))`                  | `get_transient` walks parent chain                 | `TryGetCachedValue(storageCell)`                                      |
| H5: successful child writes survive       | parent journal contains child entries            | child's undo entries remain in log              | same as geth                                    | parent journal contains child entries                  | `commit_backup` extends parent's transient_storage | parent's `_changes` includes child's writes                            |
| H6: reverted child writes vanish          | journal-replay restores prev                     | `undo(mark)` restores prev                       | same as geth                                    | journal-replay restores prev                            | `revert_backup` discards substate                  | `Restore(snapshot)` walks back                                          |
| H7: reverted parent undoes nested         | journal-replay covers all descendants            | `undoMark` is hierarchical                       | same as geth                                    | journal-replay covers all descendants                   | parent-chain stack covers all descendants          | `_changes` covers all descendants                                      |
| H8: TSTORE(k, 0) journals prior           | yes (via prev != value guard)                    | yes (UndoTable always logs)                      | yes                                              | yes (`remove` returns Some(prev) → journal push)        | yes (writes zero, prior captured by `push_backup`) | yes                                                                   |
| H9: keys on `executing_account`           | `scope.Contract.Address()`                       | `frame.getRecipientAddress()`                    | same as geth                                    | `target_address()`                                     | `current_call_frame.to`                            | `Env.ExecutingAccount`                                                 |
| H10: Osaka delta                          | none                                             | none                                              | none                                            | none                                                   | none                                               | none                                                                   |

## Empirical tests

### Test T1.1 (priority): canonical sibling-revert replay

Pre-state: contract `X` has runtime code:

```
PUSH1 0x42
PUSH1 0x05
TSTORE
PUSH1 0
PUSH1 0
REVERT
```

(Writes `0x42` to slot 5, then REVERTs.)

Contract `Y` has runtime code:

```
PUSH1 0x05
TLOAD
PUSH1 0
MSTORE
PUSH1 32
PUSH1 0
RETURN
```

(Reads slot 5 and returns it.)

Tx: parent contract `P` does
`CALL(X, 0, 0, 0, 0, 0); CALL(Y, 0, 0, 0, 0, 32); RETURNDATACOPY; RETURN`.

Expected (all six clients): returned word = `0`. Y's TLOAD on
slot 5 of Y's executing-account namespace returns 0 because:
- X's TSTORE wrote slot 5 in X's namespace.
- X's REVERT rolled back the TSTORE.
- Y's TLOAD reads from Y's namespace anyway (different
  account), so even if X's revert had failed, the namespace
  separation would mask it.

To make the probe sharper, use a SINGLE contract for both
calls and have the parent invoke it twice:

```solidity
function probe() external {
    address X = ...;  // a contract with code: TSTORE(5, 1); REVERT;
    address Y = ...;  // same contract with code: TLOAD(5); RETURN;
    // ... parent calls X first, then Y, both from the same parent address
}
```

Or, simpler: parent contract calls itself twice. The first
self-call (with input flag `revert=true`) does
`TSTORE(5, 1); REVERT`. The second self-call (with input flag
`revert=false`) does `TLOAD(5)`. Both calls execute the same
parent contract code, so the executing-account namespace is the
same (`parent`). The first call's revert must vanish.

### Test T1.2: parent IS X (self-sibling)

Same as T1.1 but the parent IS the contract being self-called.
Parent: `CALL(self, ... → TSTORE(5, 1); REVERT;); TLOAD(5)`.

Expected: TLOAD returns 0.

### Test T2.1: parent-write survives reverted child

Parent contract: `TSTORE(5, 0x11); CALL(self, ... → TSTORE(5, 0x22); REVERT;); TLOAD(5);`.

Expected: TLOAD returns `0x11`. Child's revert undoes the
child's `0x22` write but NOT the parent's earlier `0x11`
write.

### Test T3.1 (H5): successful child's writes reach parent

Parent contract: `CALL(self, ... → TSTORE(5, 0x77); STOP;); TLOAD(5);`.

Expected: TLOAD returns `0x77`. Child committed; child's
write flows up to the parent.

### Test T3.2 (priority, H7): parent revert cascades through committed children

Outer contract:
```
CALL(self, callType=A, ...)
TLOAD(5)
... (parent reverts via REVERT or runs out of gas)
```

Where callType=A means: `CALL(self, callType=B, ...); REVERT`.

Where callType=B means: `TSTORE(5, 0x44); STOP`.

So: outer calls self (frame A); A calls self (frame B);
B writes `TSTORE(5, 0x44)` and STOPs (commits); A reverts.
Then outer would TLOAD slot 5.

Expected (in a wrapper test that calls outer and checks the
returndata): TLOAD returns `0`. B's `0x44` write was committed
to A's substate; A's revert rolls back A's substate (including
B's committed write); outer's TLOAD sees the pre-A state (`0`).

### Test T4.1 (priority, H8): zero-write displaces prior

Parent: `TSTORE(5, 0x55); CALL(self, ... → TSTORE(5, 0); REVERT;); TLOAD(5);`.

Expected: TLOAD returns `0x55`. The child's TSTORE(5, 0)
displaced 0x55 (temporarily); the child's REVERT must restore
the prior `0x55`.

A client that treated TSTORE(k, 0) as "no-op when prev == 0"
would still pass T4.1 because prev = 0x55 ≠ 0. But a client
that *failed to journal* zero-writes would fail T4.1 — the
revert wouldn't have anything to restore.

### Test T5.1: cross-contract namespace isolation

Parent calls a different contract `A` (different address); `A`
does `TSTORE(5, 0x99); STOP`. Parent then `TLOAD(5)`.

Expected: parent's TLOAD returns 0. `A`'s TSTORE wrote slot 5
of `A`'s namespace; parent's TLOAD reads slot 5 of *parent*'s
namespace.

### Test T6.1 (priority): deep nested stack with per-layer writes-and-reverts

5-deep call chain where each layer writes a different slot,
all but layer 0 revert:

- Layer 0: `TSTORE(1, 0x01); CALL(layer 1); STOP`.
- Layer 1: `TSTORE(2, 0x02); CALL(layer 2); REVERT`.
- Layer 2: `TSTORE(3, 0x03); CALL(layer 3); REVERT`.
- Layer 3: `TSTORE(4, 0x04); CALL(layer 4); REVERT`.
- Layer 4: `TSTORE(5, 0x05); REVERT`.

Then layer 0 reads each of slots 1..5.

Expected: TLOAD(1) = 0x01, TLOAD(2..5) = 0.

Each revert at depth d undoes exactly depth d's writes plus any
committed descendants. Layer 0's `0x01` write at slot 1 stays.

This probes besu's `UndoTable` mark nesting, nethermind's
`_intraBlockCache` stack integrity, ethrex's parent-chain
unwinding, and revm's journal `JournalCheckpoint` discipline.

### Test T6.2 (priority): interleaved write/call/revert

Parent:
```
TSTORE(1, 0xAA);
CALL(self, ... → TSTORE(2, 0xBB); STOP;);
TSTORE(1, 0xCC);
CALL(self, ... → TSTORE(2, 0xDD); REVERT;);
TLOAD(1);   // expected 0xCC
TLOAD(2);   // expected 0xBB
```

Exercises that the journal/undo mechanism correctly handles
interleaved commits and reverts in the same parent frame.

### Test T6.5: gas exhaustion during TSTORE write

Parent: `TSTORE(5, 0x66); CALL(self, gas_limit=insufficient, ... → TSTORE(5, 0x77); ... runs out of gas); TLOAD(5);`.

Expected: TLOAD returns `0x66`. The exceptional-halt path
(out-of-gas) must invoke the same rollback as the explicit
REVERT path.

### Test T7: TSTORE in 7702-delegated context (item #83 cross-check)

Pre-state: A delegated to B (7702). B's code:
`PUSH1 0x99; PUSH1 0x05; TSTORE; STOP`.

Tx: external EOA calls `A`.

Expected: `transient_storage[A, 5] = 0x99`. NOT
`transient_storage[B, 5]`. The TSTORE keys on the executing
account, which is `A` (per item #83), even though the bytecode
came from `B`.

A subsequent TLOAD from B's code would read `transient_storage[A, 5]`
(also keyed on A) and return `0x99`.

## Conclusion

No semantic divergence identified across EIP-1153 transient
storage at the Prague/Osaka (Fusaka EL) target across all six
audited clients. Every client journals/undo-tracks TSTORE
writes, captures a snapshot/mark covering transient storage on
CALL entry, and invokes the snapshot restore on REVERT and
exceptional-halt paths. Five structurally distinct mechanisms
all produce identical observable behaviour:

- **revm/reth and geth**: classical journal-entry-replay,
  shared with SSTORE.
- **erigon**: journal-entry-replay with a nested
  `map[Address]Storage` (zero-writes don't delete entries —
  observationally equivalent at TLOAD level).
- **besu**: per-mutation undo log on a Guava `UndoTable`, with
  per-frame `undoMark` covering all UndoSets/UndoMaps in
  `TxValues`. Idempotent writes always journal (no
  short-circuit) — harmless under revert, slightly larger log.
- **nethermind**: `TransientStorageProvider` shares the *exact*
  change-list + per-cell index stack mechanism with
  `PersistentStorageProvider` via `PartialStorageProviderBase`.
  TSTORE bugs would be visible in SSTORE consensus tests.
- **ethrex**: parent-chain `Substate` stack with per-frame
  local maps. `revert_backup` discards the current substate;
  `commit_backup` extends parent's map; reads recursively walk
  parent chain on miss. Same machinery used for `created_accounts`
  per EIP-6780 (item #81).

All six key TSTORE / TLOAD on the executing account (item #83
property) — for 7702-delegated authorities, the storage
namespace is the authority `A`, not the delegation target `B`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change.

Two of the six clients use the *exact same* snapshot/restore
machinery for both SSTORE and TSTORE (nethermind explicitly via
`PartialStorageProviderBase`, revm implicitly via shared
`JournalEntry` enum). This is a refactoring-safety property: a
bug in revert semantics would affect both, making it visible
in SSTORE consensus tests, which are extensively tested. The
other four clients (geth, erigon, besu, ethrex) use closely
parallel mechanisms with shared top-level plumbing, where bugs
specific to transient-only code paths could in principle slip
through SSTORE test suites.

Priority fuzzing probes: `T1.1`/`T1.2` (canonical
sibling-revert replay); `T2.1` (parent-write survives reverted
child); `T3.2` (parent revert cascades through committed
children — H7); `T4.1` (zero-write displaces prior — H8);
`T6.1` (deep nested stack with per-layer writes-and-reverts);
`T6.2` (interleaved write/call/revert); `T7` (TSTORE in
7702-delegated context — item #83 cross-check).

## Empirical anchor

`probe/check_transient.go` deploys a small set of "victim"
contracts at non-precompile addresses (`0x101+`; `0x01..0x11`
are reserved for Prague/Osaka precompiles) and uses
DELEGATECALL into each victim so their TSTORE writes land in
the SCAFFOLD's transient-storage namespace. The scaffold then
TLOADs the slot and RETURNs the value for assertion. Each
victim is one of: `TSTORE(slot, value); REVERT`,
`TSTORE(slot, value); STOP`, or `TSTORE(slot, value); INVALID`.

  * **T1.1 (priority)**: DELEGATECALL X (`TSTORE(5, 1); REVERT`);
    TLOAD(5). Returns 0 — child's TSTORE rolled back by REVERT.
    Anchors the canonical sibling-revert-replay invariant.
  * **T2.1**: parent TSTORE(5, 0x11); DELEGATECALL X
    (`TSTORE(5, 0x22); REVERT`); TLOAD(5). Returns 0x11 —
    parent's earlier write survives the child's revert.
  * **T3.1 (H5)**: DELEGATECALL Z (`TSTORE(5, 0x77); STOP`);
    TLOAD(5). Returns 0x77 — successful child's commit flows
    up to the parent.
  * **T4.1 (priority, H8)**: parent TSTORE(5, 0x55);
    DELEGATECALL W (`TSTORE(5, 0); REVERT`); TLOAD(5). Returns
    0x55 — confirms that an explicit zero-write is journaled
    (would otherwise be a "no-op when prev == 0" bug; here
    prev = 0x55 ≠ 0, so the zero-write must capture and the
    revert restores 0x55).
  * **T6.2 (priority)**: interleaved write/call/revert.
    `TSTORE(1, 0xAA); DELEGATECALL Z2; TSTORE(1, 0xCC);
    DELEGATECALL X3 (revert); TLOAD(1); TLOAD(2)`. Z2 commits
    `TSTORE(2, 0xBB)`; X3 attempts `TSTORE(2, 0xDD)` then
    reverts. Result: slot 1 = 0xCC, slot 2 = 0xBB. Z2's commit
    survived; X3's revert undid 0xDD only.
  * **T6.5**: INVALID-halt in child rolls back TSTORE.
    parent TSTORE(5, 0x66); DELEGATECALL W2 (`TSTORE(5, 0xEE);
    INVALID`); TLOAD(5). Returns 0x66 — confirms that
    exceptional halt (INVALID, full gas burn) invokes the same
    rollback as REVERT.
  * **T5.1**: CALL (not DELEGATECALL) Z3
    (`TSTORE(5, 0x99); STOP`); TLOAD(5) in scaffold. Returns 0
    — Z3's TSTORE landed in Z3's own namespace. Cross-check
    that namespace separation works.
  * **T7 (priority)**: 7702 cross-check. A delegated to B; B's
    code is `TSTORE(5, 0x99); STOP`. Scaffold CALLs A. After:
    `state.GetTransientState(A, 5) = 0x99`,
    `state.GetTransientState(B, 5) = 0`. The TSTORE keys on
    the executing account (A) per item #83, NOT the bytecode
    source (B).
  * **E0 control**: same-frame round-trip TSTORE(5, 0xab);
    TLOAD(5) returns 0xAB.

13 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the
live EVM dispatch loop end-to-end through `runtime.Execute`,
exercising geth's `transientStorageChange` journal entry on
both REVERT and INVALID-halt paths. The T1.1 / T4.1 / T6.2
priority cases would each surface a regression in the
journal-replay machinery as a different observed value (a
client that retained X's `0x22` write past the revert would
return `0x22` from T2.1's TLOAD; a client that didn't journal
zero-writes would return `0` from T4.1's TLOAD). The T7
case directly exercises the EIP-7702 × EIP-1153 invariant
that TSTORE keys on `executing_account = A`, not
`code_source = B`. The remaining five clients implement the
revert mechanism via different data structures (revm's
`JournalEntry::TransientStorageChange`, besu's `UndoTable`
with per-frame `undoMark`, ethrex's `Substate` parent-chain
stack, nethermind's `PartialStorageProviderBase` shared with
SSTORE, erigon's geth-derived journal); the geth-only run
validates the structural invariant and the source-only audit
covers the remaining five.
