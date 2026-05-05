---
status: final
impact: none
last_update: 2026-05-05
builds_on: [40]
eips: [EIP-6780]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 39: EIP-6780 same-tx SELFDESTRUCT on a prefunded future contract address

## Summary

EIP-6780 (Cancun) deletes a contract via `SELFDESTRUCT` only if it was
**created in the same transaction**; otherwise the opcode degenerates to a
balance transfer. This item probes the corner case where the future contract
address has been prefunded (balance only — no code, no nonce, no storage)
*before* the deploying transaction. The audit verifies that, in every client,
(a) the prefunded address is still treated as legitimately "new" by the
CREATE collision check, (b) the prefunded balance is preserved into the
CREATE frame, and (c) the same-tx-created flag is set on the resulting
account so a `SELFDESTRUCT` inside the initcode actually deletes the
contract. All six clients agree across the current Fusaka source trees.
Osaka inherits Cancun's `opSelfdestruct6780` unchanged (only EIP-7939 added
to the instruction table); EIP-7708 transfer/burn logs are Amsterdam-gated
and therefore inactive at the Osaka fork target.

## Question

Given a prefunded future contract address `A` (balance > 0; nonce = 0; code
empty; storage empty), what does each client do for the deploy-and-suicide
sequence:

  1. Tx 1 sends ETH to `A` — `A` exists with balance only.
  2. Tx 2 deploys initcode at `A` that immediately runs `SELFDESTRUCT(beneficiary)`.

Is `A` deleted? Is the prefunded balance burned, transferred, or lost? What
happens on a self-beneficiary variant (`beneficiary = A`)?

## Hypotheses

- **H1.** All clients treat balance-only state as **not** a CREATE collision
  (only nonce, code, or storage trigger collision); the deploy proceeds.
- **H2.** The prefunded balance survives CREATE setup and is visible to the
  initcode via `BALANCE`/`SELFBALANCE`.
- **H3.** The CREATE frame sets the "created-in-same-tx" marker on `A`
  unconditionally (irrespective of prior balance).
- **H4.** A `SELFDESTRUCT` inside the initcode triggers the EIP-6780
  same-tx-create branch: account marked for end-of-tx removal; balance
  zeroed at source; transferred to beneficiary or burned (self-beneficiary).
- **H5.** If the CREATE frame *reverts*, the journal/undo machinery rolls
  back the "created-in-same-tx" marker so a later same-tx CREATE2 at the
  same address starts fresh and a SELFDESTRUCT in *that* second initcode
  still works.
- **H6.** Osaka (Fusaka EL) does not modify the SELFDESTRUCT opcode handler
  or the CREATE collision rule.

## Findings

### geth

`core/vm/evm.go:537–548` (`create`):

```go
// core/vm/evm.go:537–548
// Create a new account on the state only if the object was not present.
// It might be possible the contract code is deployed to a pre-existent
// account with non-zero balance.
snapshot := evm.StateDB.Snapshot()
if !evm.StateDB.Exist(address) {
    evm.StateDB.CreateAccount(address)
}
// CreateContract means that regardless of whether the account previously existed
// in the state trie or not, it _now_ becomes created as a _contract_ account.
// This is performed _prior_ to executing the initcode,  since the initcode
// acts inside that account.
evm.StateDB.CreateContract(address)
```

The CREATE collision check at `:528–535` rejects only nonzero nonce, non-empty
code, or EIP-7610-rejected storage — balance is not a collision criterion
(H1 ✓). When `Exist(address)` is true (prefunded), `CreateAccount` is
skipped, which preserves the balance (H2 ✓). `CreateContract` runs
**unconditionally**, flipping the `newContract` flag on the existing object
(H3 ✓):

```go
// core/state/statedb.go:658–669
func (s *StateDB) CreateContract(addr common.Address) {
    obj := s.getStateObject(addr)
    if !obj.newContract {
        obj.newContract = true
        s.journal.createContract(addr)
    }
}
```

`opSelfdestruct6780` (`core/vm/instructions.go:908–950`):

```go
// core/vm/instructions.go:908–950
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
    if newContract {
        if this != beneficiary {
            evm.StateDB.AddBalance(beneficiary, balance, ...)
        }
        evm.StateDB.SubBalance(this, balance, ...)
        evm.StateDB.SelfDestruct(this)
    }
    if !newContract && this != beneficiary {
        evm.StateDB.SubBalance(this, balance, ...)
        evm.StateDB.AddBalance(beneficiary, balance, ...)
    }
    if evm.chainRules.IsAmsterdam && !balance.IsZero() {
        if this != beneficiary {
            evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
        } else if newContract {
            evm.StateDB.AddLog(types.EthBurnLog(this, balance))
        }
    }
    ...
}
```

For prefunded same-tx CREATE+SELFDESTRUCT: `IsNewContract == true`,
`balance == prefunded + value`, beneficiary either external (transfer +
delete) or self (zero + delete; balance burned). H4 ✓. `IsAmsterdam` is
false at Osaka, so no transfer/burn log is emitted in Fusaka.

Revert: `journal.createContract` records `createContractChange{account}`;
`createContractChange.revert` flips `newContract = false` on the rolled-back
object (`core/state/journal.go:308–310`). H5 ✓.

Osaka instruction set (`core/vm/jump_table.go:103–107`) inherits Prague +
EIP-7939 only; `enable6780` was applied at Cancun (`:121`) and remains the
final SELFDESTRUCT handler. H6 ✓.

### besu

CREATE entry point — `evm/src/main/java/org/hyperledger/besu/evm/processor/ContractCreationProcessor.java:121–155`:

```java
// ContractCreationProcessor.java:121–155
private static boolean accountExists(final Account account) {
  // The account exists if it has sent a transaction
  // or already has its code initialized.
  return account.getNonce() != 0 || !account.getCode().isEmpty() || !account.isStorageEmpty();
}

@Override
public void start(final MessageFrame frame, final OperationTracer operationTracer) {
  ...
  Address contractAddress = frame.getContractAddress();
  final MutableAccount contract = frame.getWorldUpdater().getOrCreate(contractAddress);
  frame.getEip7928AccessList().ifPresent(t -> t.addTouchedAccount(contractAddress));
  if (accountExists(contract)) {
    frame.setExceptionalHaltReason(Optional.of(ExceptionalHaltReason.ILLEGAL_STATE_CHANGE));
    frame.setState(MessageFrame.State.EXCEPTIONAL_HALT);
    ...
  } else {
    frame.addCreate(contractAddress);
    contract.incrementBalance(frame.getValue());
    ...
  }
}
```

`accountExists` checks nonce / code / storage but *not* balance — a
prefunded address passes (H1 ✓). `getOrCreate` returns the existing
mutable account (preserving the prefunded balance), then
`incrementBalance(value)` adds the CREATE value on top (H2 ✓).
`frame.addCreate(contractAddress)` registers the address into the tx-scoped
`creates: UndoSet<Address>` (`evm/src/main/java/org/hyperledger/besu/evm/frame/TxValues.java:76`)
(H3 ✓).

`SelfDestructOperation` (`evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:122–144`):

```java
// SelfDestructOperation.java:122–144
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Do the "sweep," all modes send all originator balance to the beneficiary account.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);

if (!originatorAddress.equals(beneficiaryAddress) || willBeDestroyed) {
  transferLogEmitter.emitSelfDestructLog(
      frame, originatorAddress, beneficiaryAddress, originatorBalance);
}

if (willBeDestroyed) {
  frame.addSelfDestruct(originatorAccount.getAddress());
  originatorAccount.setBalance(Wei.ZERO);
}
```

`willBeDestroyed` resolves to true when the same-tx-create flag is set on
the originator. The unconditional `decrementBalance` + `incrementBalance` at
`:128–129` performs the sweep; for self-beneficiary, the same account is
both decremented and incremented (net zero), then the `setBalance(ZERO)` at
`:143` zeroes it out — burning the funds. H4 ✓.

Revert: `MessageFrame.rollback()` invokes `txValues.undoChanges(undoMark)`
which pops the `creates` undo log (`TxValues.java:140`):

```java
// TxValues.java:131–145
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

H5 ✓. Osaka does not change the SELFDESTRUCT operation registration or the
contract creation processor. H6 ✓. (`SelfDestructOperation` is registered
via `MainnetEvms` for both PRAGUE and OSAKA evm builders; the Amsterdam
transfer-log emitter is wired in at the same point but is non-emitting on
pre-Amsterdam forks.)

### erigon

`execution/vm/evm.go:582–589` (CREATE entry):

```go
// execution/vm/evm.go:582–589
snapshot := evm.intraBlockState.PushSnapshot()
defer evm.intraBlockState.PopSnapshot(snapshot)

evm.intraBlockState.CreateAccount(address, true)
if evm.chainRules.IsSpuriousDragon {
    evm.intraBlockState.SetNonce(address, 1)
}
if err := evm.Context.Transfer(evm.intraBlockState, caller, address, value, bailout, evm.chainRules); err != nil {
    return nil, accounts.NilAddress, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
}
```

`CreateAccount(addr, true)` always invokes `createObject` — collision
detection is implicit in the upstream `evm.create()` (which mirrors geth's
nonce/code-hash check, balance-only is not a collision, H1 ✓). The
`createObject` path preserves balance from the previous object
(`execution/state/intra_block_state.go:1822–1826`):

```go
// execution/state/intra_block_state.go:1822–1826
newObj := sdb.createObject(addr, previous)
if previous != nil && !previous.selfdestructed {
    newObj.data.Balance.Set(&previous.data.Balance)
}
newObj.data.PrevIncarnation = prevInc
```

The `newlyCreated` flag is set inside `createObject`
(`intra_block_state.go:1679`) and a `createObjectChange` journal entry is
appended at `:1675` for revert (H3, H5 ✓).

`IsNewContract` includes an EIP-7702 guard
(`intra_block_state.go:1421–1438`):

```go
// execution/state/intra_block_state.go:1421–1438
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

Erigon is the only client with the explicit `!delegated` clause here.
Rationale: an account that bears a 7702 delegation designator should never
be treated as "newly created" for SELFDESTRUCT purposes, because 7702
designators land on EOAs whose `newlyCreated` is false anyway. In the
prefunded-CREATE+SELFDESTRUCT scenario the account does not carry a 7702
designator, so the predicate degenerates to `newlyCreated`. The clause is
load-bearing only in pathological "CREATE then 7702-designate then
SELFDESTRUCT in the same tx" sequences (item #38 cross-reference).

`opSelfdestruct6780` (`execution/vm/instructions.go:1329–1373`) mirrors
geth's logic with the same EIP-7708 `IsAmsterdam` gating, plus a
self-beneficiary `SubBalance`/`AddBalance` skip arithmetically equivalent to
geth's structure. H4, H6 ✓.

### revm

`crates/context/src/journal/inner.rs:511–573` (`create_account_checkpoint`):

```rust
// crates/context/src/journal/inner.rs:525–573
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

Self::touch_account(last_journal, target_address, target_acc);

if balance.is_zero() {
    return Ok(checkpoint);
}

let Some(new_balance) = target_acc.info.balance.checked_add(balance) else {
    self.checkpoint_revert(checkpoint);
    return Err(TransferError::OverflowPayment);
};
target_acc.info.balance = new_balance;
...
```

Collision check (H1 ✓) checks code_hash and nonce only — balance is
ignored. `mark_created_locally` flips the `CreatedLocal` status flag (H3 ✓)
and the `account_created` journal entry captures the prior `is_created_globally`
state for revert (H5 ✓). The CREATE-time balance is **added** to the
existing balance (`checked_add` at `:556`), preserving the prefunded portion
(H2 ✓).

`selfdestruct` (`crates/context/src/journal/inner.rs:628–717`):

```rust
// crates/context/src/journal/inner.rs:663–702
let is_cancun_enabled = spec.is_enabled_in(CANCUN);

// EIP-6780 (Cancun hard-fork): selfdestruct only if contract is created in the same tx
let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
    if destroyed_status == SelfdestructionRevertStatus::GloballySelfdestroyed
        && !self.cfg.eip7708_delayed_burn_disabled
    {
        self.selfdestructed_addresses.push(address);
    }

    acc.mark_selfdestructed_locally();
    acc.info.balance = U256::ZERO;
    if target != address {
        self.eip7708_transfer_log(address, target, balance);
    } else {
        self.eip7708_burn_log(address, balance);
    }
    Some(ENTRY::account_destroyed(address, target, destroyed_status, balance))
} else if address != target {
    acc.info.balance = U256::ZERO;
    self.eip7708_transfer_log(address, target, balance);
    Some(ENTRY::balance_transfer(address, target, balance))
} else {
    // No-op: post-Cancun selfdestruct-to-self on a not-locally-created account.
    None
};
```

H4 ✓: same-tx-created branch zeroes balance and marks for removal; not-newly-
created selfdestruct-to-self is a no-op (preserves balance), matching geth's
`!newContract && this != beneficiary` exclusion. Osaka inherits Cancun
behaviour; revm gates EIP-7708 logs on `eip7708_delayed_burn_disabled` /
`is_enabled_in(AMSTERDAM)` upstream — not active at Osaka. H6 ✓.

Revert: `account_created` entry's revert clears `CreatedLocal` status
(`crates/state/src/lib.rs` `unmark_created_locally`, invoked from the
journal entry's `revert` method). H5 ✓.

### ethrex

`crates/vm/levm/src/account.rs:113–115`:

```rust
// crates/vm/levm/src/account.rs:113–115
pub fn create_would_collide(&self) -> bool {
    self.has_code() || self.has_nonce() || self.has_storage
}
```

Balance is not a collision criterion (H1 ✓).

CREATE in `crates/vm/levm/src/opcode_handlers/system.rs:776–827`:

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:776–827
let new_account = self.get_account_mut(new_address)?;
if new_account.create_would_collide() {
    ...
    self.current_call_frame.stack.push(FAIL)?;
    ...
    return Ok(OpcodeResult::Continue);
}
...
// Changes that revert in case the Create fails.
self.increment_account_nonce(new_address)?; // 0 -> 1
self.transfer(deployer, new_address, value)?;

self.substate.push_backup();
self.substate.add_created_account(new_address); // Mostly for SELFDESTRUCT during initcode.
```

`get_account_mut` returns the existing account (preserving the prefunded
balance), `transfer` adds the CREATE value (H2 ✓),
`substate.add_created_account` records the address in
`Substate.created_accounts: FxHashSet<Address>` (`crates/vm/levm/src/vm.rs:80`)
(H3 ✓).

SELFDESTRUCT (`crates/vm/levm/src/opcode_handlers/system.rs:596–635`):

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:596–635
// [EIP-6780] - SELFDESTRUCT only in same transaction from CANCUN
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;

    if vm.substate.is_account_created(&to) {
        // If target is the same as the contract calling, Ether will be burnt.
        vm.get_account_mut(to)?.info.balance = U256::zero();
        ...
        vm.substate.add_selfdestruct(to);
    }

    if vm.env.config.fork >= Fork::Amsterdam && !balance.is_zero() {
        if to != beneficiary {
            let log = create_eth_transfer_log(to, beneficiary, balance);
            vm.substate.add_log(log);
        } else if vm.substate.is_account_created(&to) {
            let log = create_burn_log(to, balance);
            vm.substate.add_log(log);
        }
    }
}
```

`vm.transfer(to, beneficiary, balance)` runs unconditionally — for
self-beneficiary, this transfers `to → to` (a no-op), then the
`is_account_created` branch zeros the balance (burning it). For external
beneficiary, transfer moves the balance, the zero is a no-op (already
moved), then mark-for-removal. H4 ✓. EIP-7708 logs are Amsterdam-gated
(inactive at Osaka).

Revert: `substate.push_backup()` is called at `:826` *before*
`add_created_account`; `revert_backup()` (`crates/vm/levm/src/vm.rs:141–145`)
discards the child substate, dropping the `created_accounts` insertion:

```rust
// crates/vm/levm/src/vm.rs:141–145
pub fn revert_backup(&mut self) {
    if let Some(parent) = self.parent.as_mut() {
        *self = mem::take(parent);
    }
}
```

`commit_backup` (`:118–136`) instead extends the parent's `created_accounts`
into the child. H5 ✓. Ethrex selfdestruct dispatch is in
`opcode_handlers/system.rs`; no Osaka-specific change to this file.
H6 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/StackAccessTracker.cs:54–104`:

```csharp
// StackAccessTracker.cs:54–104
public readonly void ToBeDestroyed(Address address) => _trackingState.DestroyList.Add(address);
public readonly void WasCreated(Address address) => _trackingState.CreateList.Add(address);

public void TakeSnapshot()
{
    _addressesSnapshots = _trackingState.AccessedAddresses.TakeSnapshot();
    _storageKeysSnapshots = _trackingState.AccessedStorageCells.TakeSnapshot();
    _destroyListSnapshots = _trackingState.DestroyList.TakeSnapshot();
    _logsSnapshots = _trackingState.Logs.TakeSnapshot();
}

public readonly void Restore()
{
    _trackingState.AccessedAddresses.Restore(_addressesSnapshots);
    _trackingState.AccessedStorageCells.Restore(_storageKeysSnapshots);
    _trackingState.DestroyList.Restore(_destroyListSnapshots);
    _trackingState.Logs.Restore(_logsSnapshots);
}
...
public JournalSet<Address> AccessedAddresses { get; } = new(...);
public JournalSet<StorageCell> AccessedStorageCells { get; } = new(...);
public JournalCollection<LogEntry> Logs { get; } = new();
public JournalSet<Address> DestroyList { get; } = new(...);
public HashSet<AddressAsKey> CreateList { get; } = new(...);
```

Note: `CreateList` is a plain `HashSet`, **not** a `JournalSet`. It is
neither captured in `TakeSnapshot` nor rolled back in `Restore`. This is the
single significant structural difference vs the other five clients.

`VmState<TGasPolicy>.cs:120–127` sets the marker on CREATE entry:

```csharp
// VmState.cs:120–127
_env = env;
_snapshot = snapshot;
_accessTracker = stateForAccessLists;
if (executionType.IsAnyCreate())
{
    _accessTracker.WasCreated(env.ExecutingAccount);
}
_accessTracker.TakeSnapshot();
```

`InstructionSelfDestruct` (`Instructions/EvmInstructions.ControlFlow.cs:198–284`):

```csharp
// EvmInstructions.ControlFlow.cs:230–273
Address executingAccount = vmState.Env.ExecutingAccount;
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
// Mark the executing account for destruction if allowed.
if (!selfdestructOnlyOnSameTx || createInSameTx)
    vmState.AccessTracker.ToBeDestroyed(executingAccount);
...
if (!inheritorAccountExists)
{
    state.CreateAccount(inheritor, result);
}
else if (!inheritor.Equals(executingAccount))
{
    state.AddToBalance(inheritor, result, spec);
}

if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
    goto Stop;

vm.AddSelfDestructLog<TEip8037, TEip7708>(executingAccount, inheritor, result);

state.SubtractFromBalance(executingAccount, result, spec);
```

`state.CreateAccount` for the inheritor preserves any prefunded balance via
the `WorldState` snapshot/restore machinery (collision check is at the
WorldState layer, also nonce/code-only). H1, H2, H4 ✓ (`createInSameTx`
gates `ToBeDestroyed`; the explicit `goto Stop` skips both the SubtractFromBalance
and the EIP-7708 log when the post-Cancun selfdestruct-to-self-on-old-account
branch fires).

Re. H5: although `CreateList` is not journaled, the safety argument is
unchanged from the original audit: a reverted CREATE rolls back the target
account's code/nonce/storage at the `WorldState` layer, so even though the
spurious entry remains in `CreateList`, the address has no callable bytecode
for a later transaction to enter — no SELFDESTRUCT can fire from within the
reverted contract. The only path that can re-introduce the address is a
*second* CREATE / CREATE2 in the same tx, which legitimately sets
`createInSameTx = true` again (idempotent on the HashSet).
**Cross-tx cleanup**: `Clear()` at `:98–105` empties `CreateList` between
transactions (called from the VmState pool return path). H5 ✓.

Osaka does not change SELFDESTRUCT registration; `SelfdestructOnlyOnSameTransaction`
remains a Cancun+ spec property. H6 ✓.

## Cross-reference table

| Client | H1 prefunded ≠ collision | H2 balance preserved | H3 same-tx flag set | H4 EIP-6780 destroy + sweep | H5 revert rollback | H6 Osaka unchanged |
|---|---|---|---|---|---|---|
| geth | ✓ `Exist` skipped only `CreateAccount`, not `CreateContract` | ✓ no balance reset | ✓ `CreateContract` always sets `newContract` + journal | ✓ `opSelfdestruct6780` branches on `IsNewContract` | ✓ `createContractChange.revert` flips back | ✓ |
| besu | ✓ `accountExists` checks nonce/code/storage only | ✓ `getOrCreate` returns existing acct, `incrementBalance` adds | ✓ `frame.addCreate` into `creates: UndoSet` | ✓ `willBeDestroyed = wasCreatedInTransaction`, sweep + zero | ✓ `txValues.undoChanges(mark)` pops `creates.undo(mark)` | ✓ |
| erigon | ✓ via geth-like predicate | ✓ `createObject` carries `previous.Balance` | ✓ `createObject` sets `newlyCreated` + journal | ✓ `opSelfdestruct6780` + `IsNewContract` (with 7702 guard) | ✓ `createObjectChange` journal entry | ✓ |
| revm | ✓ collision check on code_hash+nonce only | ✓ `checked_add` to existing balance | ✓ `mark_created_locally` + `account_created` journal | ✓ `is_created_locally` branch in `selfdestruct` | ✓ `account_created.revert` clears `CreatedLocal` | ✓ |
| ethrex | ✓ `create_would_collide` excludes balance | ✓ `transfer` adds onto existing balance | ✓ `add_created_account` after `push_backup` | ✓ `is_account_created` branch + `add_selfdestruct` | ✓ `revert_backup` discards child substate | ✓ |
| nethermind | ✓ WorldState collision excludes balance | ✓ WorldState preserves balance | ✓ `WasCreated(executingAccount)` on CREATE entry | ✓ `createInSameTx` gates `ToBeDestroyed` | △ `CreateList` is plain HashSet (analyzed safe — no callable bytecode after revert; reset between txs) | ✓ |

## Empirical tests

State-test fixtures already exist in EELS for the prefunded CREATE +
SELFDESTRUCT case:

  * `prague/eip6780_selfdestruct/test_selfdestruct.py::test_selfdestruct_pre_existing`
    family — covers external beneficiary, self-beneficiary, and CREATE2
    variants with prior balance.
  * Reth carries `test_selfdestruct_same_tx_preexisting_account_post_dencun`
    as a regression in `crates/revm/src/test_utils.rs`.
  * Besu's item #40 (sister item) ships explicit unit coverage for both
    external- and self-beneficiary variants.

Suggested differential vectors (from the original audit's follow-up list,
still applicable):

  1. **Nethermind non-journaled `CreateList` under CREATE2-collide-then-CREATE2 same tx.**
     Sequence: `CREATE2(salt=S)` → initcode reverts (target stays in
     `CreateList` spuriously) → second `CREATE2(salt=S)` collides on the
     reverted code? On all six clients the second CREATE2 should detect the
     collision (because the first was reverted, the slot is empty again);
     verify nethermind's WorldState `CreateAccount` collision check agrees
     with the four others on whether the account is "fresh".
  2. **Erigon CREATE → 7702-apply → SELFDESTRUCT in one tx.** A 7702
     authorization for a contract address (unusual but spec-permissive)
     applied immediately after CREATE flips the `IsNewContract` predicate
     to `false` via the `_, delegated := types.ParseDelegation(code);
     return !delegated, nil` clause. Verify other clients still treat the
     account as same-tx-created (which would diverge from erigon).

Both vectors are queued in the differential fuzzer seed set. Neither is
mainnet-reachable under realistic transaction shapes.

## Conclusion

No divergence. The three core sub-invariants — (i) balance-only state is
not a CREATE collision, (ii) prefunded balance survives CREATE setup, and
(iii) the same-tx-create marker plus EIP-6780 sweep delete the contract and
zero/transfer the balance — hold in all six clients. Five of six (geth,
besu, erigon, revm, ethrex) implement the marker with full journal/undo
semantics; nethermind uses a non-journaled `HashSet` whose safety relies on
WorldState reverting code/nonce/storage of the failed CREATE. Osaka adds no
EIP that changes SELFDESTRUCT or the CREATE collision rule; EIP-7708
transfer/burn logs are Amsterdam-gated and inactive at the current Fusaka
EL target. Two follow-up fuzzing vectors (nethermind CREATE2-collision
re-creation, erigon 7702+CREATE+SELFDESTRUCT) remain in the differential
queue. No further audit action.
