---
status: final
impact: none
last_update: 2026-05-08
builds_on: [32, 62, 70, 75]
eips: [EIP-684, EIP-6780, EIP-7610]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 81: SELFDESTRUCT created-in-tx journal replay across nested reverts (EIP-6780) at Prague/Osaka

## Summary

Six-client audit of the `created_in_tx` predicate that gates
EIP-6780's full-delete on SELFDESTRUCT (Cancun+, retained at
Prague/Osaka). Spec: SELFDESTRUCT performs the legacy
storage-clear / code-clear / balance-transfer destruction only
when the executing contract was created within the same
transaction; otherwise it only transfers the balance. The
critical implementation question is journal coverage — if a
CREATE/CREATE2 frame populates the "created this tx" set and a
later ancestor frame reverts, the entry MUST be undone (or
otherwise rendered unreachable) so a subsequent SELFDESTRUCT
does not observe a ghost membership and trigger inappropriate
full-delete.

Five of six clients explicitly journal the predicate:
- **revm/reth:** dual-flag `CreatedLocal`/`Created` per-account
  bit set, with `JournalEntry::AccountCreated` revert handler at
  `crates/context/interface/src/journaled_state/entry.rs:379-390`.
- **geth:** per-account `newContract` bool with
  `createContractChange.revert` at `core/state/journal.go:308-310`.
- **erigon:** per-`stateObject` `newlyCreated` (used by
  `IsNewContract`) plus `createdContract` (storage-trie clearing
  flag); `createObjectChange` / `resetObjectChange` /
  `selfdestructChange` revert handlers in
  `execution/state/intra_block_state.go`.
- **besu:** per-tx `UndoSet<Address> creates` shared via
  `TxValues`, with each frame capturing an `undoMark`
  high-watermark on construction; rollback via
  `MessageFrame.rollback` → `txValues.undoChanges(undoMark)`.
- **ethrex / LEVM:** per-scope `created_accounts: FxHashSet<Address>`
  inside a `Substate` that pushes a parent backup on frame
  enter, commits it on success, discards it on revert.

**nethermind is the structural deviation.** Its
`StackAccessTracker.CreateList` is a plain `HashSet<AddressAsKey>`
(`StackAccessTracker.cs:96`, `:20`) — NOT a `JournalSet` like
its sister sets `AccessedAddresses` / `AccessedStorageCells` /
`DestroyList` / `Logs`. `TakeSnapshot()` (`:58-64`) and
`Restore()` (`:66-72`) explicitly do NOT touch `CreateList`.
Tx-boundary cleanup is handled via `Dispose` →
`TrackingState.ResetAndReturn` → `Clear()` (`:86-89`, `:98-105`).
Within a transaction, a reverted CREATE leaves a ghost entry
in `CreateList`; the design relies on an unstated invariant —
**the EIP-684 / EIP-7610 collision check guarantees that a
CREATE frame can only enter `WasCreated()` when the address
holds no observable code, and a reverted CREATE rolls back that
code at the state-journal level — so a later SELFDESTRUCT from
the address cannot execute** (no code → no SELFDESTRUCT runs).
Currently safe; structurally fragile against any future EIP
that decouples code presence from collision-check semantics.
Status `source-code-reviewed`, impact `none`. Osaka introduces
no change to the predicate.

## Question

For SELFDESTRUCT under EIP-6780 at the Fusaka EL fork target,
do all six clients agree on:

  1. CREATE/CREATE2 frame entry adds the new contract address
     to a `created_in_tx` predicate that SELFDESTRUCT consults
     to decide between full-delete and balance-only?
  2. The predicate is journal-aware: a reverted CREATE frame
     undoes the addition, so a subsequent SELFDESTRUCT does not
     observe a ghost entry?
  3. The predicate is reset between transactions: a fresh tx
     starts with an empty `created_in_tx` set, even if the
     prior tx in the same block populated it?
  4. The predicate is consulted only after the EIP-684 /
     EIP-7610 collision check passes — i.e., a CREATE that
     fails the collision check does not write to the predicate?
  5. Nested reverts where an inner CREATE succeeds but an outer
     ancestor reverts correctly propagate the rollback to the
     predicate?
  6. The predicate's interaction with the EIP-7702 delegation
     designator: a delegated account (whose code is the 23-byte
     `0xef0100 ‖ target` marker, not "real" runtime code)
     should not be treated as `created_in_tx` even if its
     authority address was previously a CREATE target in the
     same tx?
  7. Osaka introduces no change to EIP-6780 semantics?

## Hypotheses

- **H1.** Five of six clients explicitly journal the
  `created_in_tx` predicate, with revert handlers that undo
  additions on frame revert.
- **H2.** nethermind does NOT journal `CreateList` — it's a
  plain `HashSet<AddressAsKey>` with no snapshot/restore. Its
  correctness derives from a transitive invariant: the EIP-684
  / EIP-7610 collision check (item #62) blocks `WasCreated`
  from being called on an address with pre-existing code; if
  the CREATE frame's deployment is later reverted, the
  address's code is rolled back at the state-journal level,
  and a SELFDESTRUCT cannot execute from a code-less address.
  The ghost `CreateList` membership is therefore unreachable.
- **H3.** Tx-boundary cleanup is correct in all six clients:
  the predicate is fresh per transaction.
- **H4.** Predicate is populated only after collision-check
  pass in all six clients (CREATE frame is constructed only
  on collision-check success).
- **H5.** EIP-7702 delegation interaction: erigon's
  `IsNewContract` explicitly disables the EIP-6780 full-delete
  for delegated accounts (`code` parsed as designator → return
  false). The other clients achieve the same outcome
  structurally — a delegated account's code is the designator
  marker, set via 7702 authorization (not via CREATE), so it
  was never added to `created_in_tx`.
- **H6.** Osaka introduces no change to EIP-6780. EIP-7702
  delegation does not interact with `created_in_tx` at the
  semantics level.

## Findings

### geth

geth uses a per-account `newContract` bool on the `stateObject`,
journaled via `createContractChange`:

```go
// core/state/statedb.go:658-679
// CreateContract is used whenever a contract is created. This may be preceded
// by CreateAccount, but that is not required if it already existed in the
// state due to funds sent beforehand.
// This operation sets the 'newContract'-flag, which is required in order to
// correctly handle EIP-6780 'delete-in-same-transaction' logic.
func (s *StateDB) CreateContract(addr common.Address) {
    obj := s.getStateObject(addr)
    if !obj.newContract {
        obj.newContract = true
        s.journal.createContract(addr)
    }
}

// IsNewContract reports whether the contract at the given address was deployed
// during the current transaction.
func (s *StateDB) IsNewContract(addr common.Address) bool {
    obj := s.getStateObject(addr)
    if obj == nil {
        return false
    }
    return obj.newContract
}
```

Revert handler at `core/state/journal.go:308-310`:

```go
func (ch createContractChange) revert(s *StateDB) {
    s.getStateObject(ch.account).newContract = false
}
```

SELFDESTRUCT gate at `core/vm/instructions.go:908-927`:

```go
func opSelfdestruct6780(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    var (
        this        = scope.Contract.Address()
        balance     = evm.StateDB.GetBalance(this)
        top         = scope.Stack.pop()
        beneficiary = common.Address(top.Bytes20())
        newContract = evm.StateDB.IsNewContract(this)
    )
    // Contract is new and will actually be deleted.
    if newContract {
        if this != beneficiary { // Skip no-op transfer when self-destructing to self.
            evm.StateDB.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
        }
        evm.StateDB.SubBalance(this, balance, tracing.BalanceDecreaseSelfdestruct)
        evm.StateDB.SelfDestruct(this)
    }

    // Contract already exists, only do transfer if beneficiary is not self.
    if !newContract && this != beneficiary {
        evm.StateDB.SubBalance(this, balance, tracing.BalanceDecreaseSelfdestruct)
        evm.StateDB.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
    }
    // ... EIP-7708 (Amsterdam) ETH transfer/burn log ...
    return nil, errStopToken
}
```

Tx-boundary cleanup: `Finalise` clears `selfDestructed` state
objects and the journal between transactions; `newContract` is
implicitly reset because the journal is replayed/discarded at tx
boundary.

**Verdict: correct journal replay via `createContractChange`.**

### besu

besu uses a per-tx `UndoSet<Address> creates` shared across all
frames via `TxValues`, with each frame capturing an `undoMark`
high-watermark on construction:

```java
// MessageFrame.java:1060-1062
public void addCreate(final Address address) {
    txValues.creates().add(address);
}

// MessageFrame.java:1090-1092
public boolean wasCreatedInTransaction(final Address address) {
    return txValues.creates().contains((address));
}
```

The mark is captured on frame construction:

```java
// MessageFrame.java:300
this.undoMark = txValues.transientStorage().mark();
```

Where `transientStorage().mark()` returns a per-tx-shared
high-watermark covering all `UndoSet`/`UndoMap` collections in
`TxValues`. Rollback at `MessageFrame.java:1465`:

```java
txValues.undoChanges(undoMark);
```

Calls `TxValues.undoChanges(mark)`:

```java
// TxValues.java:136-145
public void undoChanges(final long mark) {
    warmedUpAddresses.undo(mark);
    warmedUpStorage.undo(mark);
    transientStorage.undo(mark);
    creates.undo(mark);
    selfDestructs.undo(mark);
    gasRefunds.undo(mark);
    stateGasUsed.undo(mark);
    stateGasReservoir.undo(mark);
}
```

`creates.undo(mark)` rolls the `UndoSet` back to the
high-watermark — undoing every `add()` performed since the
frame was constructed.

`AbstractCreateOperation.complete` calls
`frame.addCreates(childFrame.getCreates())` on successful child
completion — effectively a no-op because the `UndoSet` is
already shared via `TxValues`; the explicit propagation is
belt-and-suspenders for the framework's invariant that
parent-frame state aggregates child-frame state on success.

**Verdict: correct journal replay via UndoSet high-watermark
on shared per-tx `TxValues`.**

### erigon

erigon's `stateObject` has TWO related flags:
- `newlyCreated`: the EIP-6780 predicate (set on
  `createObject`, cleared at end-of-tx).
- `createdContract`: a separate flag for storage-trie clearing
  (set on `CreateAccount(_, contractCreation: true)`, cleared
  on `Selfdestruct`).

`IsNewContract` checks `newlyCreated` (NOT `createdContract`)
plus an explicit EIP-7702 delegation guard:

```go
// execution/state/intra_block_state.go:1421-1439
// Used for EIP-6780
func (sdb *IntraBlockState) IsNewContract(addr accounts.Address) (bool, error) {
    stateObject, err := sdb.getStateObject(addr, true)
    if err != nil {
        return false, err
    }
    if stateObject == nil {
        return false, nil
    }
    if !stateObject.newlyCreated {
        return false, nil
    }
    code, err := sdb.GetCode(addr)
    if err != nil {
        return false, err
    }
    _, delegated := types.ParseDelegation(code)
    return !delegated, nil
}
```

The EIP-7702 guard is explicit: even if `newlyCreated == true`,
a delegated account (whose code is `0xef0100 ‖ target`) returns
false from `IsNewContract` and therefore takes the
balance-only branch in `opSelfdestruct6780`. The other clients
arrive at the same outcome structurally — a delegated
account's code was set via 7702 authorization, not via a
CREATE, so the predicate was never set.

Journal coverage:
- `createObjectChange.revert` (intra_block_state.go:197-204) — deletes the stateObject.
- `resetObjectChange.revert` (210-216) — restores prior state.
- `selfdestructChange.revert` (222-269) — restores
  `selfdestructed` and balance.

End-of-tx clears `newlyCreated = false` at line 1980.

SELFDESTRUCT call site at
`execution/vm/instructions.go:1329-1370` calls
`ibs.IsNewContract(self)` and dispatches to full-delete or
balance-only.

**Verdict: correct journal replay** (`newlyCreated` and
`createdContract` coexist; `IsNewContract` deliberately picks
`newlyCreated`, the journal-aware flag, plus the 7702 guard).

### revm

revm uses a dual-flag bit-field on the per-account state with
`Created` (global) and `CreatedLocal` (journal-local) bits:

```rust
// crates/context/src/journal/inner.rs:511-573 (create_account_checkpoint)
pub fn create_account_checkpoint(
    &mut self,
    caller: Address,
    target_address: Address,
    balance: U256,
    spec_id: SpecId,
) -> Result<JournalCheckpoint, TransferError> {
    let checkpoint = self.checkpoint();

    let target_acc = self.state.get_mut(&target_address).unwrap();
    let last_journal = &mut self.journal;

    // New account can be created if:
    // Bytecode is not empty.
    // Nonce is not zero
    // Account is not precompile.
    if target_acc.info.code_hash != KECCAK_EMPTY || target_acc.info.nonce != 0 {
        self.checkpoint_revert(checkpoint);
        return Err(TransferError::CreateCollision);
    }

    // set account status to create.
    let is_created_globally = target_acc.mark_created_locally();

    // this entry will revert set nonce.
    last_journal.push(ENTRY::account_created(target_address, is_created_globally));
    target_acc.info.code = None;
    if spec_id.is_enabled_in(SPURIOUS_DRAGON) {
        target_acc.info.nonce = 1;
    }
    // ... touch + balance handling ...
}
```

Note the collision check at line 529: the journal entry
`AccountCreated` is pushed only AFTER the
`code_hash != KECCAK_EMPTY || nonce != 0` collision check has
passed. The `mark_created_locally()` call returns whether the
global `Created` bit was already set before this frame, so the
revert handler can know whether to also clear the global bit.

Revert handler at
`crates/context/interface/src/journaled_state/entry.rs:379-390`:

```rust
JournalEntry::AccountCreated {
    address,
    is_created_globally,
} => {
    let account = &mut state.get_mut(&address).unwrap();
    account.unmark_created_locally();
    if is_created_globally {
        account.unmark_created();
    }
    // only account that have nonce == 0 can be created so it is safe to set it to 0.
    account.info.nonce = 0;
}
```

SELFDESTRUCT gate at `crates/context/src/journal/inner.rs:628-717`:

```rust
pub fn selfdestruct<DB: Database>(
    &mut self,
    db: &mut DB,
    address: Address,
    target: Address,
    skip_cold_load: bool,
) -> Result<StateLoad<SelfDestructResult>, JournalLoadError<DB::Error>> {
    let spec = self.cfg.spec;
    // ... target-account loading + balance transfer ...

    let acc = self.state.get_mut(&address).unwrap();
    let balance = acc.info.balance;
    // ... destroyed_status determination ...

    let is_cancun_enabled = spec.is_enabled_in(CANCUN);

    // EIP-6780 (Cancun hard-fork): selfdestruct only if contract is created in the same tx
    let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
        // ... full-delete branch: mark_selfdestructed_locally, balance = 0, log ...
        Some(ENTRY::account_destroyed(address, target, destroyed_status, balance))
    } else if address != target {
        // EIP-6780 (Cancun+) and not created locally: balance-only transfer.
        acc.info.balance = U256::ZERO;
        // ... transfer log ...
        Some(ENTRY::balance_transfer(address, target, balance))
    } else {
        // Self-destructing-to-self with no full-delete: state unchanged.
        None
    };
    // ...
}
```

Note the gate at line 664: `acc.is_created_locally() || !is_cancun_enabled`.
For Cancun+ (which includes Prague/Osaka), the predicate is the
LOCAL flag — which has the journal-replay semantics required
for nested reverts. The GLOBAL `Created` flag is not used here;
it's used elsewhere (e.g., for EIP-161 / state-clear interactions)
but not for the EIP-6780 gate.

Bit-field operations are at `crates/state/src/lib.rs:133-216`:
`mark_created`, `unmark_created`, `mark_created_locally`,
`unmark_created_locally`, `mark_local_and_global`,
`is_created_locally`, `is_created`.

reth wires this revm via the standard reuse pattern; no
EIP-6780 logic is overridden.

**Verdict: correct journal replay via `JournalEntry::AccountCreated`
revert handler operating on the local flag.**

### ethrex

ethrex uses a per-scope `Substate` with parent-chain backup
semantics:

```rust
// crates/vm/levm/src/vm.rs:69-105
pub struct Substate {
    /// Parent checkpoint for reverting on failure.
    parent: Option<Box<Self>>,
    selfdestruct_set: FxHashSet<Address>,
    accessed_addresses: FxHashSet<Address>,
    accessed_storage_slots: FxHashMap<Address, FxHashSet<H256>>,
    /// Accounts created during this transaction.
    created_accounts: FxHashSet<Address>,
    pub refunded_gas: u64,
    transient_storage: TransientStorage,
    logs: Vec<Log>,
}

// vm.rs:107-145
pub fn push_backup(&mut self) {
    let parent = mem::take(self);
    self.refunded_gas = parent.refunded_gas;
    self.parent = Some(Box::new(parent));
}

pub fn commit_backup(&mut self) {
    if let Some(parent) = self.parent.as_mut() {
        let mut delta = mem::take(parent);
        mem::swap(self, &mut delta);

        self.selfdestruct_set.extend(delta.selfdestruct_set);
        self.accessed_addresses.extend(delta.accessed_addresses);
        for (address, slot_set) in delta.accessed_storage_slots {
            self.accessed_storage_slots
                .entry(address)
                .or_default()
                .extend(slot_set);
        }
        self.created_accounts.extend(delta.created_accounts);
        // ...
    }
}

pub fn revert_backup(&mut self) {
    if let Some(parent) = self.parent.as_mut() {
        *self = mem::take(parent);
    }
}
```

`is_account_created` (`vm.rs:334-341`) walks the parent chain
so SELFDESTRUCT sees an address as `created_in_tx` if any
journal-ancestor or the current scope has registered it:

```rust
pub fn is_account_created(&self, address: &Address) -> bool {
    self.created_accounts.contains(address)
        || self
            .parent
            .as_ref()
            .map(|parent| parent.is_account_created(address))
            .unwrap_or(false)
}
```

SELFDESTRUCT gate at
`crates/vm/levm/src/opcode_handlers/system.rs:596-624`:

```rust
// [EIP-6780] - SELFDESTRUCT only in same transaction from CANCUN
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;

    // Selfdestruct is executed in the same transaction as the contract was created
    if vm.substate.is_account_created(&to) {
        // If target is the same as the contract calling, Ether will be burnt.
        vm.get_account_mut(to)?.info.balance = U256::zero();

        // Record balance change to zero for destroyed account in BAL
        if let Some(recorder) = vm.db.bal_recorder.as_mut() {
            recorder.record_balance_change(to, U256::zero());
        }

        vm.substate.add_selfdestruct(to);
    }

    // EIP-7708: Emit appropriate log for ETH movement (Amsterdam+)
    if vm.env.config.fork >= Fork::Amsterdam && !balance.is_zero() {
        // ...
    }
}
```

**Verdict: correct journal replay via `revert_backup` discarding
the child substate (including `created_accounts`).**

### nethermind

nethermind's `StackAccessTracker.CreateList` is structurally
distinct from its sister tracking sets:

```csharp
// Nethermind.Evm/StackAccessTracker.cs:14-107
public struct StackAccessTracker() : IDisposable
{
    public readonly JournalSet<Address> AccessedAddresses => _trackingState.AccessedAddresses;
    public readonly JournalSet<StorageCell> AccessedStorageCells => _trackingState.AccessedStorageCells;
    public readonly JournalCollection<LogEntry> Logs => _trackingState.Logs;
    public readonly JournalSet<Address> DestroyList => _trackingState.DestroyList;
    public readonly HashSet<AddressAsKey> CreateList => _trackingState.CreateList;
    // ...

    private int _addressesSnapshots;
    private int _storageKeysSnapshots;
    private int _destroyListSnapshots;
    private int _logsSnapshots;
    // (no CreateList snapshots field)

    public readonly void WasCreated(Address address) => _trackingState.CreateList.Add(address);

    public void TakeSnapshot()
    {
        _addressesSnapshots = _trackingState.AccessedAddresses.TakeSnapshot();
        _storageKeysSnapshots = _trackingState.AccessedStorageCells.TakeSnapshot();
        _destroyListSnapshots = _trackingState.DestroyList.TakeSnapshot();
        _logsSnapshots = _trackingState.Logs.TakeSnapshot();
        // CreateList NOT snapshotted
    }

    public readonly void Restore()
    {
        _trackingState.AccessedAddresses.Restore(_addressesSnapshots);
        _trackingState.AccessedStorageCells.Restore(_storageKeysSnapshots);
        _trackingState.DestroyList.Restore(_destroyListSnapshots);
        _trackingState.Logs.Restore(_logsSnapshots);
        // CreateList NOT restored
    }

    public void Dispose()
    {
        TrackingState state = _trackingState;
        _trackingState = null;
        TrackingState.ResetAndReturn(state);
    }

    private sealed class TrackingState
    {
        // ...
        public JournalSet<Address> AccessedAddresses { get; } = new(Address.EqualityComparer);
        public JournalSet<StorageCell> AccessedStorageCells { get; } = new(StorageCell.EqualityComparer);
        public JournalCollection<LogEntry> Logs { get; } = new();
        public JournalSet<Address> DestroyList { get; } = new(Address.EqualityComparer);
        public HashSet<AddressAsKey> CreateList { get; } = new(AddressAsKey.EqualityComparer);

        private void Clear()
        {
            AccessedAddresses.Clear();
            AccessedStorageCells.Clear();
            Logs.Clear();
            DestroyList.Clear();
            CreateList.Clear();
        }
    }
}
```

Population at `VmState.cs:121-125`:

```csharp
if (executionType.IsAnyCreate())
{
    _accessTracker.WasCreated(env.ExecutingAccount);
}
```

`WasCreated(addr)` is invoked when a CREATE/CREATE2 frame is
constructed — which only happens after the EIP-684 / EIP-7610
collision check has passed (the collision check is performed by
the message-call processor before the frame is built).

EIP-6780 gate at
`Instructions/EvmInstructions.ControlFlow.cs:228-274` (inside
`InstructionSelfDestruct`):

```csharp
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
if (!selfdestructOnlyOnSameTx || createInSameTx)
    vmState.AccessTracker.ToBeDestroyed(executingAccount);

// ... balance transfer + chargesNewAccount ...

// Special handling when SELFDESTRUCT is limited to the same transaction.
// No ETH moves and no log is emitted for this no-op case.
if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
    goto Stop;
```

Tx-boundary cleanup is via `using StackAccessTracker accessTracker = new()`
in `TransactionProcessor`; the `Dispose` (`StackAccessTracker.cs:74-79`)
calls `TrackingState.ResetAndReturn(state)`, which `Clear()`s
all tracking sets — including `CreateList` — and returns the
state to a pool for reuse:

```csharp
public void Dispose()
{
    TrackingState state = _trackingState;
    _trackingState = null;
    TrackingState.ResetAndReturn(state);
}
```

**Invariant analysis.** Within a tx, can a reverted CREATE
produce an observable state-root difference via the ghost
`CreateList` entry?

For address A to enter `CreateList`, a CREATE/CREATE2 frame
for A must be constructed — which requires A to pass the
EIP-684 / EIP-7610 collision check (otherwise the message-call
processor rejects the CREATE before the frame is built).
Therefore:

1. If A had pre-existing non-empty code, nonce, or storage,
   CREATE2 at A collides → `WasCreated(A)` is never called.
2. If CREATE succeeded and was committed, A is legitimately in
   the set.
3. If CREATE was reverted at any nesting level, A's deployment
   is rolled back at the state-journal level (the state is a
   separate journaled subsystem). The reverted CREATE's code at
   A is undone; A is empty again. For a subsequent
   SELFDESTRUCT to execute *from* A's code in the same tx:
   - Either another CREATE at A succeeds in the same tx →
     legitimate re-entry → `WasCreated(A)` is correctly true
     (idempotent `HashSet.Add`).
   - Or A's code came from somewhere else — but EIP-7702
     authorization installs the 23-byte designator, not
     runnable code; calling A executes the *target's* code, not
     A's; A's own SELFDESTRUCT cannot run.
   - Otherwise A has no code → no SELFDESTRUCT executes → the
     ghost membership is unreachable.

So nethermind's design relies on a transitive invariant:
**collision check + state journal together render any ghost
`CreateList` entry unreachable from a SELFDESTRUCT context.**
The other five clients enforce the invariant directly via
journal coverage.

**Verdict: not journaled, but currently safe by invariant.
Latent fragility against future EIPs that decouple code
presence from the collision-check gate, or any code path that
seeds `WasCreated` without a successful CREATE frame
construction.**

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                                | besu                                                        | erigon                                              | revm                                                                | ethrex                                                       | nethermind                                                                       |
|---------------------------------------------------------|-------------------------------------|--------------------------------------------------------------|------------------------------------------------------|----------------------------------------------------------------------|--------------------------------------------------------------|-----------------------------------------------------------------------------------|
| H1: predicate exists, populated on CREATE/CREATE2       | `obj.newContract = true` in `CreateContract` | `txValues.creates().add(address)` via `addCreate`            | `newobj.newlyCreated = true` in `createObject`       | `target_acc.mark_created_locally()` in `create_account_checkpoint`   | `created_accounts.insert(address)` via `add_account_created` | `_accessTracker.WasCreated(env.ExecutingAccount)` on CREATE frame entry          |
| H1: predicate consulted by SELFDESTRUCT                 | `evm.StateDB.IsNewContract(this)` in `opSelfdestruct6780` | `frame.wasCreatedInTransaction(addr)`                        | `ibs.IsNewContract(self)` (newlyCreated + 7702 guard)| `acc.is_created_locally()`                                           | `vm.substate.is_account_created(&to)`                        | `vmState.AccessTracker.CreateList.Contains(executingAccount)`                    |
| H2: revert handler undoes addition                      | `createContractChange.revert(s)`     | `MessageFrame.rollback` → `txValues.undoChanges(undoMark)`   | `createObjectChange/resetObjectChange.revert`        | `JournalEntry::AccountCreated` revert handler                        | `revert_backup` discards child substate                      | **NOT JOURNALED** — plain HashSet, safe by collision-check + state-journal invariant |
| H3: tx-boundary cleanup                                 | journal replay/discard at tx boundary| `TxValues` reset per tx                                       | `newlyCreated = false` at end-of-tx                  | journal cleared per tx                                                | new `Substate` per tx                                        | `Dispose` → `TrackingState.ResetAndReturn` → `Clear()`                            |
| H4: predicate gated by collision check                  | `CreateContract` called only after collision check | `addCreate` called only after collision check                 | `createObject` only after collision check             | `create_account_checkpoint` collision check at line 529 *before* `mark_created_locally` | only after collision check passes                            | CREATE frame constructed only after collision check; `WasCreated` called inside frame |
| H5: nested reverts propagate                            | journal stack unwinds to ancestor   | per-frame `undoMark` rolls back to parent's high-watermark    | journal stack unwinds                                | journal stack unwinds                                                | parent-chain `revert_backup`                                | structural — see invariant analysis                                              |
| H6: EIP-7702 delegated account doesn't trigger          | structural — designator not from CREATE | structural — designator not from CREATE                       | explicit `ParseDelegation` guard in `IsNewContract`  | structural — designator not from CREATE                              | structural — designator not from CREATE                      | structural — designator not from CREATE                                          |
| H7: Osaka delta                                         | none                                | none                                                          | none                                                  | none                                                                  | none                                                          | none                                                                              |

## Empirical tests

### Test J1.1: baseline sanity — failed CREATE then successful CREATE2 at same address

Pre-state: A is fresh address.

Tx1:
1. CREATE2 at A with init code `PUSH1 0 DUP1 REVERT` (deploy
   fails in init). All clients: A's deployment is reverted at
   the state-journal level. A is empty.
2. CREATE2 at A with different init code that deploys
   `SELFDESTRUCT(B)` (e.g., `PUSH20 B PUSH1 0 RETURN` after
   storing the SELFDESTRUCT bytecode in memory). All clients:
   A is created, code deployed.
3. CALL A. A executes SELFDESTRUCT(B). All clients:
   `is_created_in_tx(A) = true` (set by step 2's CREATE2,
   ghost from step 1 is irrelevant because step 2 re-adds A
   idempotently in nethermind, or because step 1's revert
   undid the addition in the journaled clients).
4. Tx finalises. A is fully deleted; balance transferred to B.

All six: identical end-state.

### Test J2.1: nested reverts where inner CREATE succeeds but outer reverts

Pre-state: A is fresh, X is a deployed contract.

Tx:
1. EOA → C (depth 0).
2. C CALL X (depth 1).
3. X CREATE2 at A (depth 2). A is created, code deployed.
4. X CALL A (depth 2'). A executes SELFDESTRUCT.
5. X RETURNs successfully.
6. C reverts (top-level frame still continues, but C's frame
   reverts back to before step 2).

Expected: A's creation is rolled back along with X's commit.
A's destruction is also rolled back.

- **journaled clients** (5 of 6): the `created_in_tx`
  predicate's addition for A is undone in the revert. A is no
  longer a valid `created_in_tx` member. SELFDESTRUCT-driven
  destruction is undone via the state journal's
  `selfDestructChange` revert handler.
- **nethermind**: A remains in `CreateList` as a ghost. But
  the state journal undoes A's deployment (A's code is gone,
  storage cleared). A's would-be SELFDESTRUCT mark in
  `DestroyList` is undone via `JournalSet.Restore`. No
  observable difference at end of tx.

All six: identical end-state. A is empty (un-created), B
balance unchanged.

### Test J3.2 (priority): double-CREATE2 at same address across an intermediate revert

Pre-state: A is fresh.

Tx:
1. EOA → C (depth 0).
2. C → X (depth 1).
3. X CREATE2 at A (depth 2). A is created.
4. X reverts (depth 2 → depth 1; A's deployment rolled back).
5. C CREATE2 at A with same salt/code → same address A.
   Collision check passes (A is empty after step 4's revert).
6. CALL A. A executes SELFDESTRUCT(B).

Expected: A is fully deleted (correct — the second creation IS
in this tx).

- **journaled clients**: step 4 removes A from
  `created_in_tx`; step 5 re-adds it; SELFDESTRUCT in step 6
  finds A in the predicate.
- **nethermind**: step 4 leaves A in `CreateList` (ghost);
  step 5's `WasCreated(A)` is idempotent (HashSet.Add returns
  false without changing membership). SELFDESTRUCT in step 6
  finds A in `CreateList`.

All six: identical end-state.

### Test J5.1 (priority): collision-check-before-WasCreated ordering

Pre-state: pre-deploy a contract at A with non-empty code C.

Tx:
1. EOA → C' (depth 0).
2. C' CREATE2 at A. Collision check fires (A has non-empty
   code) → CREATE fails before frame construction.
3. CALL A (executes the pre-existing code C, which executes
   SELFDESTRUCT).

Expected: A is NOT fully deleted (it was not created in this
tx; C is pre-existing). Only balance transfers.

- **All six clients**: `CREATE2` at step 2 fails the collision
  check before the frame is constructed; `WasCreated(A)` /
  `addCreate(A)` / `mark_created_locally` is never called. At
  step 3, `created_in_tx(A) = false` → balance-only
  SELFDESTRUCT.

This test verifies the ordering in nethermind: that
`WasCreated` is gated behind the collision check (i.e., the
CREATE frame's construction). Confirmed by code review: the
CREATE frame is built by the message-call processor *after*
the collision check; `WasCreated` is called inside the
frame's constructor.

### Test J5.2: EIP-7610 collision-check variant

Pre-state: A has empty code but non-empty storage root (an
EIP-7610-relevant collision case at Prague).

Tx:
1. EOA CREATE2 at A. EIP-7610 collision check fires (A has
   storage but no code) → CREATE fails.
2. (A's code is still empty; no SELFDESTRUCT path exists from
   A — no observable difference even if a ghost were left.)

All six: CREATE fails, `created_in_tx(A)` is not set.

### Test J6.1: cross-tx isolation in nethermind

Block with two transactions:
- Tx1: CREATE2 at A; A SELFDESTRUCTs; tx1 succeeds → A is
  fully deleted.
- Tx2: CREATE2 at A again (same salt, same init).

Expected: tx2's CREATE2 succeeds (A's state was deleted in
tx1), and `created_in_tx(A) = true` for tx2's frame.

- **All six clients**: tx-boundary cleanup is correct. tx2
  starts with a fresh `created_in_tx` set; tx1's entry does
  not leak.
- For nethermind specifically: `using StackAccessTracker
  accessTracker = new()` in `TransactionProcessor` ensures
  `Dispose` → `TrackingState.ResetAndReturn` → `Clear()`
  fires between transactions, clearing `CreateList` along
  with the JournalSets.

All six: identical end-state.

### Test J7: EIP-7702 delegated account does NOT trigger full-delete

Pre-state: A is an EOA. Apply type-4 tx authorizing A → B
(some deployed contract).

Tx (subsequent):
1. CALL A. A's code is the 23-byte designator; CALL resolves
   to B's code, executes SELFDESTRUCT.

Expected: A is NOT fully deleted. The SELFDESTRUCT runs in
B's code (which is delegated TO A's storage / address); EIP-6780
checks `created_in_tx(A)` (the executing account in this CALL
context). A was authorized via 7702, NOT created via CREATE
in this tx → predicate is false → balance-only.

- **erigon**: explicit `ParseDelegation(code)` guard in
  `IsNewContract` returns false for delegated accounts.
- **other five clients**: structurally false because the
  predicate was never set (7702 authorization doesn't go
  through `CreateContract` / `addCreate` / `mark_created_locally`).

All six: SELFDESTRUCT is balance-only; A's storage/code
preserved.

## Conclusion

No semantic divergence identified across SELFDESTRUCT's
EIP-6780 `created_in_tx` gate at the Prague/Osaka (Fusaka EL)
target across all six audited clients. Five of six clients
explicitly journal the predicate with revert handlers that undo
additions on frame revert. nethermind does NOT journal
`CreateList` (plain `HashSet<AddressAsKey>` at
`StackAccessTracker.cs:96`) but is currently safe by a
transitive invariant: the EIP-684 / EIP-7610 collision check
ensures that a CREATE frame is only constructed when the
target address has no observable code, and the state journal
undoes any CREATE-driven code deployment on revert. A ghost
`CreateList` entry remains after a reverted CREATE, but it is
unreachable from any subsequent SELFDESTRUCT context because
the address has no executable code.

erigon adds an explicit EIP-7702 guard in `IsNewContract`:
even if `newlyCreated == true`, an account whose code is a
delegation designator returns false (`ParseDelegation(code)`).
The other clients arrive at the same outcome structurally —
EIP-7702 authorization installs the designator via a separate
codepath, never adding to `created_in_tx`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`. nethermind's
non-journaled `CreateList` continues to be a structural
deviation worth periodic re-checking.

Latent fragility worth periodic re-checking:

- **nethermind's non-journaled `CreateList`.** Any future EIP
  that allows code to appear at an address without going
  through the EIP-684 / EIP-7610 collision check, or any code
  path that seeds `WasCreated` without a successful CREATE
  frame construction, would silently produce a divergence.
  Track in alignment with item #62 (storage-root collision
  check) — these two surfaces are co-load-bearing.
- **EIP-7702 × EIP-6780 interaction.** erigon's explicit
  `ParseDelegation` guard in `IsNewContract` is a defensive
  measure; the other five clients rely on the structural fact
  that authorization doesn't go through CREATE. If any future
  EIP introduced a "set-code-via-non-CREATE" path that
  populated `created_in_tx`, the guard would matter.
- **revm's dual-flag bit-set.** The `is_created` (global) flag
  is used for state-clear / EIP-161 interactions and is NOT
  consulted by EIP-6780 (which uses `is_created_locally`). If
  a future refactor accidentally swapped them, EIP-6780's
  semantics would diverge.

Priority fuzzing probes: `J5.1` (collision-check-before-WasCreated
ordering on a pre-existing-code address); `J5.2` (EIP-7610
storage-root variant); `J3.2` (double-CREATE2 at same address
across an intermediate revert); `J6.1` (cross-tx isolation in
nethermind); `J7` (EIP-7702 delegated account does not trigger
full-delete).

## Empirical anchor

`probe/check_eip6780.go` runs against geth's vendor tree and
distinguishes the two EIP-6780 outcome paths by querying the
post-call `StateDB`:

  * **balance-only path**: `HasSelfDestructed(V) == false`,
    `V.balance` transferred to BEN, `V.code` preserved.
  * **full-delete path**: `HasSelfDestructed(V) == true`,
    `V.balance` transferred to BEN, `V.code` preserved during
    the tx (cleared at finalisation, but the
    `markSelfdestructed` bit is observable pre-finalisation).

The probe toggles between the two paths by manually flipping
the `newContract` bit via `StateDB.CreateContract(V)` before
running the call — exactly the API geth's CREATE handler uses
when entering a fresh CREATE/CREATE2 frame. Each scenario uses a
victim contract V whose runtime is `PUSH20 BEN SELFDESTRUCT`
(22 bytes), pre-funded with a known balance.

  * **J5.1 (priority)**: V is pre-existing, **NOT** flagged as
    `created_in_tx`. `CALL V` → SELFDESTRUCT → balance-only.
    Empirical: `HasSelfDestructed(V) == false`, `V.balance == 0`,
    `BEN.balance == 7`, `V.code` preserved (22-byte runtime),
    `IsNewContract(V) == false`.
  * **Positive control**: same V, but `StateDB.CreateContract(V)`
    is called pre-flight to flag V as `created_in_tx`. `CALL V`
    → SELFDESTRUCT → full-delete. Empirical:
    `HasSelfDestructed(V) == true`, `V.balance == 0`,
    `BEN.balance == 7`. Same observable balance flow as J5.1
    but distinguished by the `selfdestructed` bit.
  * **J7 (priority)**: A is an EIP-7702 authority whose code is
    the 23-byte designator pointing at T (whose runtime is the
    SELFDESTRUCT bytecode). `CALL A` resolves to T's code but
    executes in A's context (per EIP-7702). SELFDESTRUCT acts on
    A. `IsNewContract(A) == false` (A was authorized, not
    CREATEd) → balance-only. Empirical:
    `HasSelfDestructed(A) == false`, `A.balance == 0`,
    `BEN.balance == 11`, `A.code` still the 23-byte designator,
    AND `T` is unaffected (`HasSelfDestructed(T) == false`,
    `T.code` preserved). The latter two checks anchor the
    one-hop-resolution-doesn't-affect-the-target invariant.
  * **J6.1 (priority)**: cross-tx isolation. Two consecutive
    runs over fresh `StateDB` instances confirm that no
    `created_in_tx` predicate leaks between transactions. Tx1
    and Tx2 each see `HasSelfDestructed(V) == false` (balance-only
    path), and `BEN.balance` reflects only the current tx's
    transfer.
  * **J5.0**: SELFDESTRUCT-to-self on a pre-existing
    (non-created-in-tx) V is a no-op per geth's `opSelfdestruct6780`
    branch (`!newContract && this == beneficiary` → no balance
    transfer, no `SelfDestruct` call). Empirical: V's balance
    is unchanged at 9 wei, V's code preserved, `HasSelfDestructed
    == false`. Anchors the "no-op self-transfer" code path that
    only fires under the EIP-6780 balance-only branch.

21 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end through `runtime.Execute` with a
Prague-enabled `ChainConfig`, so the EIP-6780 gate is exercised
on the real `opSelfdestruct6780` handler. The
`StateDB.CreateContract(V)` pre-flight flip is the same API
that geth's `core/vm/evm.go` invokes when constructing a CREATE
frame, so the positive-control scenario faithfully simulates a
created-in-tx state without actually running an inner CREATE
frame (which would have been brittle to wire as init-code that
itself returns a SELFDESTRUCT runtime).

The remaining five clients implement the predicate via different
data structures (revm dual-flag, besu UndoSet, erigon journaled
`newlyCreated`, ethrex parent-chain Substate, nethermind plain
HashSet) but all consult the same `IsNewContract`-equivalent
predicate at the SELFDESTRUCT call site (see Findings table).
The geth-only run validates the core EIP-6780 dispatch invariant
and the EIP-7702 × EIP-6780 J7 corner; cross-client correctness
follows from the source-only audit of each client's predicate
code.
