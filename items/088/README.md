---
status: final
impact: none
last_update: 2026-05-08
builds_on: [81, 82, 83]
eips: [EIP-3529, EIP-6780, EIP-7708, EIP-8037]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 88: SELFDESTRUCT with `beneficiary == self` under EIP-6780 at Prague/Osaka

## Summary

Six-client audit of `SELFDESTRUCT(address(this))` (the
`beneficiary == self` case) under EIP-6780 (Cancun+) at the
Prague/Osaka (Fusaka EL) target. EIP-6780 split SELFDESTRUCT
into two semantic regimes based on whether the executing
contract was created in the current transaction (item #81 audits
the `created_in_tx` predicate plumbing). When `beneficiary == self`,
the two regimes produce observationally distinct outcomes:

| Pre-state                                | `beneficiary == self` outcome                                       |
|------------------------------------------|---------------------------------------------------------------------|
| Same-tx-created (`created_in_tx = true`) | Balance burned (set to zero), account marked for deletion           |
| Non-same-tx (`created_in_tx = false`)    | **No-op** — balance preserved, account NOT marked for deletion      |

Five distinct conditional structures encode the spec — all
converge on identical observable state for both cases:

| Client      | Structure                                                                                                                                              |
|-------------|--------------------------------------------------------------------------------------------------------------------------------------------------------|
| revm/reth   | `if address != target { transfer }` + three-arm conditional `is_created_locally \|\| !cancun ⇒ burn; address != target ⇒ zero; else ⇒ no-op`           |
| geth        | `if newContract { if this != beneficiary { Add }; Sub; SelfDestruct }` + `if !newContract && this != beneficiary { Sub; Add }`                          |
| erigon      | `if newContract { Sub; if this != beneficiary { Add }; Selfdestruct } else if self != beneficiaryAddr { Sub; Add }` (same as geth, Sub/Add order swapped) |
| besu        | unconditional `decrementBalance(self) + incrementBalance(beneficiary)` (sweep) + conditional `if willBeDestroyed { setBalance(ZERO); addSelfDestruct }` |
| nethermind  | explicit early-out `if selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount) goto Stop` + skip-self `AddToBalance` when `inheritor == executing` |
| ethrex      | unconditional `vm.transfer(to, beneficiary, balance)` (decrement-then-increment with zero-balance short-circuit) + conditional `if is_account_created(to) { balance = 0; add_selfdestruct(to) }` |

Status `source-code-reviewed`, impact `none`. Osaka introduces
no change to EIP-6780 semantics. EIP-7708 burn-vs-transfer log
emission (Amsterdam+) is gated on `balance != 0` and the
appropriate same-tx-vs-non-same-tx predicate in all six.

## Question

For `SELFDESTRUCT(address(this))` under EIP-6780 at the Fusaka
EL fork target, do all six clients agree on:

  1. Same-tx-created + self-target: balance burned (set to 0),
     account marked for deletion at end of tx?
  2. Non-same-tx + self-target: no-op (balance preserved,
     account NOT marked for deletion)?
  3. The `created_in_tx` predicate is consulted from the same
     journaled / undo-tracked source as item #81?
  4. Revert from a child frame correctly restores both balance
     and selfdestruct status when the SELFDESTRUCT(self) was
     in the reverted frame?
  5. Gas: SELFDESTRUCT charges identical gas in both regimes;
     beneficiary self-target is always warm (no cold-access
     surcharge)?
  6. Refund: post-EIP-3529, no refund for SELFDESTRUCT
     regardless of regime; pre-3529, 24,000 gas refund applied
     uniformly?
  7. EIP-7708 (Amsterdam+) log emission: same-tx + self with
     balance > 0 emits an `EthBurnLog`; non-same-tx + self with
     balance > 0 emits NO log; non-self target with balance > 0
     emits an `EthTransferLog`?
  8. Zero-balance same-tx + self: account still marked for
     deletion; no log emission?
  9. Static-context check: SELFDESTRUCT in STATICCALL frame
     reverts uniformly (`WriteProtection` /
     `OpcodeNotAllowedInStaticContext` / `ILLEGAL_STATE_CHANGE` /
     `StaticCallViolation`)?
  10. Osaka introduces no change?

## Hypotheses

- **H1.** All six clients identify "created in current tx" via
  a journal/substate flag that survives nested-frame commits
  and reverts correctly. Item #81 covers the journal-replay
  audit; this item builds on it.
- **H2.** Same-tx + self: source balance set to zero AND
  account marked for deletion. Final balance is zero.
- **H3.** Non-same-tx + self: source balance unchanged AND
  account NOT marked for deletion. Final balance equals
  initial balance.
- **H4.** Revert from a child frame containing the
  SELFDESTRUCT(self) restores the original balance and
  un-marks for deletion.
- **H5.** Gas charge identical in both regimes;
  self-beneficiary is always warm.
- **H6.** EIP-3529 refund (24,000 gas) applies pre-London;
  post-London (including Cancun/Prague/Osaka) refund is 0.
- **H7.** EIP-7708 logs (Amsterdam+) emit
  `EthBurnLog` for self-target + same-tx + non-zero balance;
  no log for self-target + non-same-tx; `EthTransferLog` for
  non-self target.
- **H8.** Zero-balance same-tx + self still marks for
  deletion; no log emission.
- **H9.** Static-context check fires uniformly.
- **H10.** Osaka introduces no change.

## Findings

### geth

geth's `opSelfdestruct6780` lives at
`core/vm/instructions.go:908-950`:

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
    if evm.chainRules.IsAmsterdam && !balance.IsZero() {
        if this != beneficiary {
            evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
        } else if newContract {
            evm.StateDB.AddLog(types.EthBurnLog(this, balance))
        }
    }
    // ... tracer hooks ...
    return nil, errStopToken
}
```

Two cases for `this == beneficiary`:

- **same-tx + self** (`newContract = true, this == beneficiary`):
  - First `if newContract` enters.
    - `if this != beneficiary` is false → skip `AddBalance`.
    - `SubBalance(this, balance)` → balance becomes zero (BURN).
    - `SelfDestruct(this)` → mark for deletion.
  - Second `if !newContract && this != beneficiary`:
    `newContract = true` → false → skip.
  - EIP-7708 (Amsterdam): `this == beneficiary && newContract` →
    emit `EthBurnLog`.
- **non-same-tx + self** (`newContract = false, this == beneficiary`):
  - First if false → skip.
  - Second if: `!newContract = true && this != beneficiary = false` →
    false → skip.
  - **No state change.** EIP-7708 (Amsterdam): both
    `this != beneficiary` and `newContract` are false → no log.

`IsNewContract` is the journaled `newContract` bool on
`stateObject` (item #81 audited the journal-replay path).

### besu

besu's `SelfDestructOperation.execute` at
`evm/.../operation/SelfDestructOperation.java:120-150`:

```java
// We passed preliminary checks, get mutable accounts.
final MutableAccount beneficiaryAccount = getOrCreateAccount(beneficiaryAddress, frame);

// Determine if the account will actually be destroyed (pre-Cancun or same-tx-create)
// or if only a SENDALL will be executed
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Do the "sweep," all modes send all originator balance to the beneficiary account.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);

// EIP-7708: if the contract will actually be destroyed and it is not a self transfer emit
// Burn log
if (!originatorAddress.equals(beneficiaryAddress) || willBeDestroyed) {
    transferLogEmitter.emitSelfDestructLog(
        frame, originatorAddress, beneficiaryAddress, originatorBalance);
}

// If we are actually destroying the originator (pre-Cancun or same-tx-create) we need to
// explicitly zero out the account balance (destroying ether/value if the originator is the
// beneficiary) as well as tag it for later self-destruct cleanup.
if (willBeDestroyed) {
    frame.addSelfDestruct(originatorAccount.getAddress());
    originatorAccount.setBalance(Wei.ZERO);
}

// Add refund in message frame.
frame.addRefund(beneficiaryAddress, originatorBalance);
```

besu unconditionally does the "sweep" (decrement + increment)
regardless of beneficiary identity, then conditionally zeros
the originator if it will be destroyed.

For **same-tx + self** (`willBeDestroyed = true,
originator == beneficiary`):
- `decrementBalance(originator, balance)` → originator.balance = 0.
- `incrementBalance(beneficiary, balance)` (same account) →
  originator.balance = balance (back to original).
- Log emitted via `transferLogEmitter.emitSelfDestructLog`
  because `willBeDestroyed = true`.
- `setBalance(Wei.ZERO)` → balance = 0. **BURN.**
- `addSelfDestruct(originator)`.

For **non-same-tx + self** (`willBeDestroyed = false,
originator == beneficiary`):
- decrement → 0, increment → balance (net unchanged).
- Log emission: `!equals = false || willBeDestroyed = false`
  → false, NO log.
- `if (willBeDestroyed)`: false → skip zero and addSelfDestruct.
- **Final state: balance unchanged.**

Algebraically correct, with the sweep canceling out when
`originator == beneficiary`. Three balance mutations vs geth's
one — observationally identical.

The besu `MutableAccount` invariant ensures repeated
`getOrCreateAccount(addr, frame)` /
`getMutableAccount(addr, frame)` calls within a single frame
return the *same* `MutableAccount` instance for the same
address. So the unconditional sweep hits the same underlying
state.

`willBeDestroyed = !eip6780Semantics || frame.wasCreatedInTransaction(originatorAddress)`
— at Cancun+, `eip6780Semantics = true`, so the predicate is
purely whether the contract was created-in-tx (item #81's
`UndoSet<Address> creates`).

### erigon

erigon's `opSelfdestruct6780` at
`execution/vm/instructions.go:1329-1373`:

```go
func opSelfdestruct6780(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    if evm.readOnly {
        return pc, nil, ErrWriteProtection
    }
    beneficiaryAddr := scope.peekAddress()
    scope.Stack.pop()
    self := scope.Contract.Address()
    ibs := evm.IntraBlockState()
    balance, err := ibs.GetBalance(self)
    if err != nil {
        return pc, nil, err
    }
    newContract, err := ibs.IsNewContract(self)
    if err != nil {
        return pc, nil, err
    }
    if newContract { // Contract is new and will actually be deleted.
        ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
        if self != beneficiaryAddr {
            ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
        }
        _, err = ibs.Selfdestruct(self)
        if err != nil {
            return pc, nil, err
        }
    } else if self != beneficiaryAddr { // Contract already exists, only do transfer if beneficiary is not self.
        ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
        ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
    }
    if evm.ChainRules().IsAmsterdam && !balance.IsZero() { // EIP-7708
        if self != beneficiaryAddr {
            ibs.AddLog(misc.EthTransferLog(self.Value(), beneficiaryAddr.Value(), balance))
        } else if newContract {
            ibs.AddLog(misc.EthBurnLog(self.Value(), balance))
        }
    }
    // ... tracer hooks ...
    return pc, nil, errStopToken
}
```

Structurally equivalent to geth, with two differences:

1. Sub/Add ordering swapped in the `newContract` branch (Sub
   first, then conditional Add). The other branch is identical.
2. erigon's `IsNewContract` returns false for delegated
   accounts (item #81) — adds an explicit EIP-7702
   delegation guard that the other clients achieve
   structurally.

Same-tx + self → `SubBalance(self)` → 0; skip `AddBalance`
(self == beneficiary); `Selfdestruct(self)` → mark. ✓

Non-same-tx + self → first if false; `else if self !=
beneficiaryAddr` false → no-op. ✓

### revm

revm's `selfdestruct` at
`crates/context/src/journal/inner.rs:628-717`:

```rust
pub fn selfdestruct<DB: Database>(
    &mut self,
    db: &mut DB,
    address: Address,
    target: Address,
    skip_cold_load: bool,
) -> Result<StateLoad<SelfDestructResult>, JournalLoadError<DB::Error>> {
    let spec = self.cfg.spec;
    let account_load = self.load_account_optional(db, target, false, skip_cold_load)?;
    let is_cold = account_load.is_cold;
    let is_empty = account_load.state_clear_aware_is_empty(spec);

    if address != target {
        // Both accounts are loaded before this point, `address` as we execute its contract.
        // and `target` at the beginning of the function.
        let acc_balance = self.state.get(&address).unwrap().info.balance;

        let target_account = self.state.get_mut(&target).unwrap();
        Self::touch_account(&mut self.journal, target, target_account);
        target_account.info.balance += acc_balance;
    }

    let acc = self.state.get_mut(&address).unwrap();
    let balance = acc.info.balance;

    let destroyed_status = if !acc.is_selfdestructed() {
        SelfdestructionRevertStatus::GloballySelfdestroyed
    } else if !acc.is_selfdestructed_locally() {
        SelfdestructionRevertStatus::LocallySelfdestroyed
    } else {
        SelfdestructionRevertStatus::RepeatedSelfdestruction
    };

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

        // EIP-7708: emit appropriate log for selfdestruct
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
        // State is not changed:
        // * if we are after Cancun upgrade and
        // * Selfdestruct account that is created in the same transaction and
        // * Specify the target is same as selfdestructed account. The balance stays unchanged.
        None
    };
    // ...
}
```

The `if address != target` guard at line 640 skips the
beneficiary balance increment when self-targeting. The
post-decision is a three-arm conditional:

- **Same-tx + self** (`is_created_locally() = true,
  address == target`):
  - Top guard at line 640 false → skip transfer.
  - First arm at line 664 fires (`is_created_locally() = true`).
  - `mark_selfdestructed_locally()`.
  - `acc.info.balance = U256::ZERO` → BURN.
  - `eip7708_burn_log(address, balance)` (since
    `target == address`).
  - Push `account_destroyed` journal entry.
- **Non-same-tx + self** (`!is_created_locally()` at Cancun+,
  `address == target`):
  - Top guard false → skip.
  - First arm false (`is_cancun_enabled = true` AND
    `is_created_locally = false`).
  - Second arm: `address != target` false → skip.
  - Else arm: `journal_entry = None`. **State unchanged.**

reth wires this revm via the standard reuse pattern; no
overrides.

Revert: `account_destroyed` journal entry stores `balance` and
is rolled back via the standard `JournalEntry` undo logic
(restores `balance` and unmarks `selfdestructed`). ✓ H4.

### ethrex

ethrex's `OpSelfDestructHandler` at
`crates/vm/levm/src/opcode_handlers/system.rs:517-635`:

```rust
pub struct OpSelfDestructHandler;
impl OpcodeHandler for OpSelfDestructHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        if vm.current_call_frame.is_static {
            return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
        }

        let beneficiary = word_to_address(vm.current_call_frame.stack.pop1()?);
        let to = vm.current_call_frame.to;

        // ... gas charging (Amsterdam two-phase or pre-Amsterdam single-phase) ...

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

            // EIP-7708: Emit appropriate log for ETH movement
            if vm.env.config.fork >= Fork::Amsterdam && !balance.is_zero() {
                if to != beneficiary {
                    let log = create_eth_transfer_log(to, beneficiary, balance);
                    vm.substate.add_log(log);
                } else if vm.substate.is_account_created(&to) {
                    // Selfdestruct-to-self: only emit log when created in same tx (burns ETH)
                    // Pre-existing contracts selfdestructing to self emit NO log
                    let log = create_burn_log(to, balance);
                    vm.substate.add_log(log);
                }
            }
        } else {
            vm.increase_account_balance(beneficiary, balance)?;
            vm.get_account_mut(to)?.info.balance = U256::zero();
            // ... BAL recording ...
            vm.substate.add_selfdestruct(to);
        }
        // ...
    }
}
```

`vm.transfer` is unconditional but short-circuits on
`balance == 0`:

```rust
pub fn transfer(&mut self, from, to, value) -> Result<(), InternalError> {
    if value != U256::zero() {
        self.decrease_account_balance(from, value)?;
        self.increase_account_balance(to, value)?;
    }
    Ok(())
}
```

For **same-tx + self** at Cancun (`to == beneficiary,
is_account_created(to) = true, balance > 0`):
- `transfer(to, to, balance)` → `decrement(to, balance)` →
  balance = 0; `increment(to, balance)` → balance = balance.
  Net: unchanged.
- `is_account_created(to) == true` → `balance = 0`. **BURN.**
- `add_selfdestruct(to)`.
- (Amsterdam) `to == beneficiary && is_account_created(to)` →
  emit `create_burn_log`.

For **non-same-tx + self** at Cancun (`to == beneficiary,
!is_account_created(to)`):
- `transfer(to, to, balance)` → net unchanged.
- `is_account_created(to) == false` → skip zero and
  `add_selfdestruct`.
- (Amsterdam) `to == beneficiary && !is_account_created(to)` →
  **no log**.

For **same-tx + self + balance == 0** (H8):
- `transfer(_, _, 0)` early-returns (no balance touch).
- Then `balance = 0` (no-op).
- `add_selfdestruct(to)` still fires. ✓

Journal: ethrex's parent-chain `Substate` (item #81) handles
both `selfdestruct_set` and the underlying balance journal.
Revert discards the substate; balance changes are reverted
via the underlying state journal.

### nethermind

nethermind's `InstructionSelfDestruct` at
`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:198-284`:

```csharp
private static EvmExceptionType InstructionSelfDestruct<TGasPolicy, TEip8037, TEip7708>(
    VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
{
    Metrics.IncrementSelfDestructs();

    VmState<TGasPolicy> vmState = vm.VmState;
    IReleaseSpec spec = vm.Spec;
    IWorldState state = vm.WorldState;

    // SELFDESTRUCT is forbidden during static calls.
    if (vmState.IsStatic)
        goto StaticCallViolation;

    // ... gas checks ...

    Address inheritor = stack.PopAddress();
    if (inheritor is null) goto StackUnderflow;

    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, spec, in vmState.AccessTracker, vm.TxTracer.IsTracingAccess, inheritor, false))
        goto OutOfGas;

    Address executingAccount = vmState.Env.ExecutingAccount;
    bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
    bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
    // Mark the executing account for destruction if allowed.
    if (!selfdestructOnlyOnSameTx || createInSameTx)
        vmState.AccessTracker.ToBeDestroyed(executingAccount);

    UInt256 result = state.GetBalance(executingAccount);
    // ... tracer + new-account gas check ...

    // Create or update the inheritor account with the transferred balance.
    if (!inheritorAccountExists)
    {
        state.CreateAccount(inheritor, result);
    }
    else if (!inheritor.Equals(executingAccount))
    {
        state.AddToBalance(inheritor, result, spec);
    }

    // Special handling when SELFDESTRUCT is limited to the same transaction.
    // No ETH moves and no log is emitted for this no-op case.
    if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
        goto Stop;

    vm.AddSelfDestructLog<TEip8037, TEip7708>(executingAccount, inheritor, result);

    // Subtract the balance from the executing account.
    state.SubtractFromBalance(executingAccount, result, spec);

    // ...
Stop:
    return EvmExceptionType.Stop;
    // ...
}
```

Three explicit conditional axes:

1. `if (!selfdestructOnlyOnSameTx || createInSameTx) ToBeDestroyed`
   at line 234: destroy only if pre-Cancun OR same-tx.
2. `if !inheritor.Equals(executingAccount) AddToBalance`
   at line 260: skip-self for `AddToBalance`.
3. **Explicit early-out** at line 267:
   `if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount)) goto Stop`
   — specifically for "non-same-tx + self".

For **same-tx + self** (`selfdestructOnlyOnSameTx = true,
createInSameTx = true, inheritor = executing`):
- `ToBeDestroyed` (createInSameTx = true).
- `inheritor.Equals(executing)` → skip `AddToBalance`.
- Early-out check: `true && false && true` → false (because
  `!createInSameTx` is false). Don't goto Stop.
- `AddSelfDestructLog`.
- `SubtractFromBalance(executing, balance)` → 0. **BURN.** ✓

For **non-same-tx + self** at Cancun (`createInSameTx = false,
inheritor = executing`):
- `ToBeDestroyed` skipped.
- `AddToBalance` skipped (inheritor == executing).
- Early-out check: `true && true && true` → **goto Stop**.
  `SubtractFromBalance` NOT called.
- **State unchanged.** ✓

nethermind is the only client with an *explicit* early-out for
the non-same-tx + self case. The other five reach no-op via
cascading conditional skips.

Recall (item #81) that nethermind's `CreateList` is a plain
`HashSet`, NOT a `JournalSet`. `createInSameTx` is the
membership predicate. The non-journaled design is currently
safe by the EIP-684 / EIP-7610 collision-check invariant.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                                | geth                                  | besu                                                              | erigon                                | revm/reth                                                         | ethrex                                                       | nethermind                                                          |
|-----------------------------------------------------------|---------------------------------------|--------------------------------------------------------------------|---------------------------------------|-------------------------------------------------------------------|---------------------------------------------------------------|---------------------------------------------------------------------|
| H1: created-in-tx flag                                    | `IsNewContract` (item #81)            | `frame.wasCreatedInTransaction` (item #81 `UndoSet`)              | `IsNewContract` (newlyCreated + 7702 guard) | `acc.is_created_locally()` (item #81 `JournalEntry::AccountCreated`) | `vm.substate.is_account_created` (item #81 parent-chain)     | `CreateList.Contains` (item #81 plain HashSet, invariant-safe)      |
| H2: same-tx + self → burn                                 | `SubBalance` w/o Add (line 924)       | `setBalance(Wei.ZERO)` after sweep (line 143)                      | `SubBalance` then conditional Add (line 1346) | first arm: `acc.info.balance = U256::ZERO` (line 674)             | `vm.get_account_mut(to)?.info.balance = U256::zero()` (603)   | `SubtractFromBalance(executing)` (line 273)                          |
| H3: non-same-tx + self → no-op                            | both ifs skip                         | sweep cancels (decrement + increment), no `setBalance(ZERO)` arm  | both ifs skip                         | else arm `journal_entry = None` (line 696)                        | `transfer` net unchanged + skip `balance = 0`                 | `goto Stop` early-out (line 267)                                    |
| H4: revert restores balance + un-marks                    | `statedb.journal` replay              | `frame.rollback()` + `WorldUpdater` revert                         | `IBS.journal` replay                  | `account_destroyed` journal entry undo                            | parent-chain `revert_backup` discards substate                | `WorldState.Restore` + `_changes` unwind                             |
| H5: gas (cold-self always warm)                           | self warmed by execution context      | same                                                              | same                                  | same                                                              | same                                                          | same                                                                  |
| H6: refund (post-3529 = 0)                                | n/a (post-London path)                | `frame.addRefund` runs but post-3529 calculator returns 0          | n/a                                   | n/a                                                               | n/a                                                           | n/a                                                                  |
| H7: EIP-7708 burn-vs-transfer log                         | `IsAmsterdam && !balance.IsZero` + dispatch | `transferLogEmitter.emitSelfDestructLog` gated on `!self || willBeDestroyed` | same as geth                          | `eip7708_burn_log` for self, `eip7708_transfer_log` for non-self  | `create_burn_log` / `create_eth_transfer_log` (line 615-622)  | `vm.AddSelfDestructLog<TEip8037, TEip7708>` (line 270)                |
| H8: zero-balance same-tx + self → still destroy           | `SelfDestruct(this)` runs regardless of balance | `setBalance(Wei.ZERO)` + `addSelfDestruct` runs regardless | same                                  | `mark_selfdestructed_locally` runs                                | `add_selfdestruct(to)` runs regardless                        | `ToBeDestroyed(executingAccount)` runs regardless                    |
| H9: static-context check                                  | `if evm.readOnly { ErrWriteProtection }` (line 909) | covered by frame's `isStatic` upstream                       | `if evm.readOnly { ErrWriteProtection }` (line 1330) | covered by interpreter check                                | `is_static` early-return → `OpcodeNotAllowedInStaticContext`  | `if (vmState.IsStatic) goto StaticCallViolation` (line 211)         |
| H10: Osaka delta                                          | none                                  | none                                                              | none                                  | none                                                              | none                                                          | none                                                                  |

## Empirical tests

### Test T1.1: canonical same-tx + self + non-zero balance

Tx: contract C is deployed via CREATE/CREATE2 with constructor
input `value = V > 0`. The constructor immediately executes
`SELFDESTRUCT(address(this))`.

Expected (all six clients):
- C is marked for deletion at end of tx.
- C's balance V is burned (not transferred to any other
  address).
- Total ETH supply decreases by V.
- (Amsterdam+) Receipt contains an `EthBurnLog(C, V)` event.
- (Pre-Amsterdam) No log emitted.

Post-tx state at C is "empty/deleted".

### Test T1.2: canonical non-same-tx + self

Pre-state: contract C deployed in a previous block, holding
balance B > 0.

Tx: a function on C calls `SELFDESTRUCT(address(this))`.

Expected (all six clients):
- C still exists with balance B (no change).
- C is NOT marked for deletion.
- No log emission.

This is the canonical "no-op" case introduced by EIP-6780.

### Test T1.3: zero-balance same-tx + self (H8)

Tx: constructor of newly-created C with `value = 0` calls
`SELFDESTRUCT(self)`.

Expected: C marked for deletion at end of tx; balance is 0
(always was). No log emission (zero-value, gated on
`!balance.is_zero()` in all six).

### Test T1.4: revert restores balance after same-tx + self

Tx: contract A creates contract C (CREATE2), C selfdestructs
to self with balance V (success), then A reverts via REVERT.

Expected: REVERT in A's frame undoes C's deletion AND restores
C's balance to V. Post-tx: state unchanged (no C exists,
balance V never moved).

This exercises the journal undo path: revm's
`account_destroyed` entry, geth's `selfDestructChange.revert`,
ethrex's `revert_backup` discarding the substate, etc.

### Test T2.1 (priority): CREATE → SELFDESTRUCT(self) → CREATE same address

Tx, all in one frame:
1. Deploy at salt S, contract A. A immediately executes
   `SELFDESTRUCT(address(this))`.
2. Outer code attempts to deploy at salt S again with
   different bytecode → contract A'.
3. A' executes `SELFDESTRUCT(address(this))`.

Expected (per item #81 cross-check): the `created_in_tx` flag
must re-establish for each CREATE2. Both A and A' are
same-tx-created → both burn balance + delete. Final state at
salt-S address is "deleted".

### Test T2.2 (priority): SELFDESTRUCT(self) inside DELEGATECALL

Pre-state: A is same-tx-created. B is a deployed contract
(non-same-tx) with code that does
`SELFDESTRUCT(address(this))`.

Tx: A calls B via DELEGATECALL. Inside B's code (executing in
A's context), `SELFDESTRUCT(address(this))` resolves to A
(per item #83 — the executing account is A under
DELEGATECALL).

Expected: A is destroyed (same-tx-created), balance burned.

This verifies that `address(this)` resolution is correct in
all six clients' SELFDESTRUCT handlers — geth/erigon
`scope.Contract.Address()`, besu `originatorAccount.getAddress()`,
nethermind `vmState.Env.ExecutingAccount`, revm
`interpreter.input.target_address()`, ethrex
`vm.current_call_frame.to`. Item #83 audited identity
preservation across all of these.

### Test T2.3 (priority): SELFDESTRUCT(self) inside EIP-7702-delegated EOA code

Pre-state: EOA E has a 7702 delegation designator pointing to
contract T (T's runtime code includes `SELFDESTRUCT(address(this))`).

Tx (signed by E): an internal call into E executes T's code
under E's context. `SELFDESTRUCT(address(this))` resolves to E
(per item #83).

E is an EOA (not same-tx-created — 7702 authorization does NOT
register the authority in `created_in_tx`; auth is processed
before transaction execution begins).

Expected: **non-same-tx + self → NO-OP**. E's balance
preserved, E's delegation designator remains, no deletion.

erigon's `IsNewContract` has an explicit `ParseDelegation`
guard returning false for delegated accounts (item #81); the
other five clients arrive at the same outcome structurally
(7702 auth-tuple processing doesn't go through
`CreateContract` / `addCreate` / `mark_created_locally` /
`add_account_created` / `WasCreated`).

### Test T2.4: constructor + child frame SELFDESTRUCT + revert

Constructor of contract C: CALL into a child contract D, which
executes `SELFDESTRUCT(address_of_C)` and then REVERTs.

Expected: REVERT in D's frame undoes the SELFDESTRUCT
registration. C is NOT destroyed, C's balance unchanged.

The journal entry for `account_destroyed` (revm),
`selfDestructChange` (geth), `selfdestructChange` (erigon),
`addSelfDestruct` (besu via `frame.rollback`),
`add_selfdestruct` (ethrex via `revert_backup`), or
`ToBeDestroyed` (nethermind via `JournalSet.Restore`) must be
reverted on parent frame revert.

### Test T3.3: EIP-7708 burn-log emission

Amsterdam-active clients: same-tx + self with balance B > 0
emits an `EthBurnLog` (revm `eip7708_burn_log`, geth
`types.EthBurnLog`, erigon `misc.EthBurnLog`, ethrex
`create_burn_log`, besu `transferLogEmitter.emitSelfDestructLog`,
nethermind `AddSelfDestructLog`). Non-same-tx + self emits
NO log. Non-self target with balance > 0 emits an
`EthTransferLog`.

All six must emit identical bytes for the burn case (matching
the EIP-7708 log topic / data layout) and skip emission for
the no-op case.

### Test N1: SELFDESTRUCT(other_account) — non-self target

Counter-control. Standard transfer-and-destroy semantics:
balance → beneficiary; if same-tx, contract deleted.

Expected (all six): balance correctly transferred; deletion
gated on same-tx.

### Test N4: STATICCALL → SELFDESTRUCT

SELFDESTRUCT must fail with `WriteProtection` /
`OpcodeNotAllowedInStaticContext` /
`ILLEGAL_STATE_CHANGE` / `StaticCallViolation` in static
context.

Expected (all six): static check fires before any balance
manipulation. geth `evm.readOnly` (line 909), erigon same
(line 1330), nethermind `vmState.IsStatic` (line 211),
ethrex `vm.current_call_frame.is_static` (line 521), besu
upstream frame check, revm interpreter check.

## Conclusion

No semantic divergence identified across `SELFDESTRUCT(self)`
under EIP-6780 at the Prague/Osaka (Fusaka EL) target across
all six audited clients. Five distinct conditional structures
encode the spec — geth/erigon "skip-self-Add + conditional-Sub
+ conditional-delete", revm "skip-self-transfer +
conditional-zero-and-journal", besu "always-decrement +
always-increment + conditional-zero", nethermind "explicit
early-out for non-same-tx + self", ethrex
"transfer-then-conditional-zero" — all produce identical
observable state for both regimes:

- **Same-tx + self**: balance burned, account marked for
  deletion, EIP-7708 `EthBurnLog` emitted (Amsterdam+) when
  balance > 0.
- **Non-same-tx + self**: no-op (balance preserved, no
  deletion mark, no log).

EIP-7708 (Amsterdam+) log emission is correctly gated on
`balance != 0` and the appropriate same-tx-vs-non-same-tx
predicate in all six clients. EIP-3529 refund post-London is 0
across all six. Static-context check fires uniformly with
`WriteProtection` / `OpcodeNotAllowedInStaticContext` /
`StaticCallViolation` errors before any balance manipulation.

Revert correctly restores both balance and selfdestruct status
in all six. The journal-replay machinery audited in item #81
(revm `JournalEntry::AccountCreated` / `account_destroyed`,
geth `createContractChange` / `selfDestructChange`, erigon
`createObjectChange` / `selfdestructChange`, besu
`UndoSet<Address>` rollback, ethrex parent-chain
`revert_backup`, nethermind plain HashSet — safe by
EIP-684/EIP-7610 collision-check invariant) handles the
SELFDESTRUCT(self) revert path correctly.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change.

The audit's value is in confirming spec edge-case behaviour
across five heterogeneous implementations — each chose a
different conditional pattern, none chose incorrectly, and no
shared-code helper hides a common bug. Priority fuzzing
probes:

- **`T2.1`** (CREATE → SELFDESTRUCT(self) → CREATE same address)
  — interaction with item #81's same-tx-created flag journal
  replay.
- **`T2.2`** (SELFDESTRUCT(self) inside DELEGATECALL) —
  verifies `address(this)` resolution per item #83.
- **`T2.3`** (SELFDESTRUCT(self) inside 7702-delegated EOA
  code) — verifies the delegator is NOT marked
  same-tx-created. erigon's explicit `ParseDelegation` guard
  closes this; the other five rely on the structural fact
  that 7702 auth doesn't go through CREATE.
- **`T2.4`** (constructor + child frame SELFDESTRUCT + revert)
  — exercises journal undo of `account_destroyed` /
  `selfdestructChange` entries.
- **`T3.3`** (EIP-7708 burn-log emission) — verifies log bytes
  identity across the six log builders.

## Empirical anchor

`probe/check_selfdestruct_self.go` distinguishes the two
EIP-6780 regimes by pre-deploying a victim V whose runtime is
`SELFDESTRUCT(self)` (or `ADDRESS SELFDESTRUCT` for the 7702
case), toggling the `created_in_tx` predicate via
`StateDB.CreateContract(V)`, and then querying the post-call
`StateDB.HasSelfDestructed`, `GetBalance`, `GetCode`, and
`Logs()`.

  * **T1.2 (priority)**: non-same-tx + `SELFDESTRUCT(self)` →
    no-op. V's runtime is `PUSH20 V SELFDESTRUCT`, balance = 9,
    NOT flagged created-in-tx. Empirical:
    `HasSelfDestructed(V) = false`, `V.balance = 9`
    (preserved), V.code unchanged. Confirms the canonical
    EIP-6780 "self-target on non-same-tx-created contract is a
    no-op" semantic.
  * **T1.1 (priority)**: same-tx + `SELFDESTRUCT(self)` +
    balance > 0 → BURN. Same V, balance = 13, flagged
    created-in-tx via `StateDB.CreateContract(V)`. Empirical:
    `HasSelfDestructed(V) = true`, `V.balance = 0` (burned, NOT
    transferred to anyone). The 13 wei are removed from total
    ETH supply.
  * **T1.3 (priority, H8)**: zero-balance same-tx + self →
    still destroyed. Same V flagged, balance = 0. Empirical:
    `HasSelfDestructed(V) = true`, `V.balance = 0`,
    `len(post.Logs()) = 0` (no EIP-7708 log emission for
    zero-balance burn — gated on `!balance.IsZero()` in geth's
    `opSelfdestruct6780`).
  * **T2.3 (priority)**: 7702-delegated A; B's runtime is
    `ADDRESS SELFDESTRUCT`. Scaffold CALLs A. Inside B's code,
    `ADDRESS` returns A (per item #83 — DELEGATECALL-via-7702
    preserves identity), and `SELFDESTRUCT` acts on A. A is NOT
    flagged created-in-tx (auth ≠ CREATE), so the non-same-tx +
    self regime fires. Empirical: `HasSelfDestructed(A) =
    false`, `A.balance = 17` (preserved), A.code unchanged
    (still 23-byte designator), B unaffected
    (`HasSelfDestructed(B) = false`, B.code preserved).
  * **T2.3b**: counterfactual — flag the 7702-delegated A as
    created-in-tx via `CreateContract(A)`. The handler now
    burns A's balance per EIP-6780. Confirms that the only
    distinguishing axis is the `IsNewContract(A)` predicate;
    the SELFDESTRUCT semantics flow uniformly from there.
  * **N1 control**: `SELFDESTRUCT(other)` + non-same-tx →
    balance TRANSFERRED to `other`, V not destroyed.
    `V.balance = 0`, `OTHER.balance = 31`,
    `HasSelfDestructed(V) = false`. Distinguishes "self vs
    non-self target" from "same-tx vs non-same-tx".
  * **N1b control**: `SELFDESTRUCT(other)` + same-tx → balance
    TRANSFERRED to `other`, V destroyed. `V.balance = 0`,
    `OTHER.balance = 41`, `HasSelfDestructed(V) = true`.

27 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end through `runtime.Execute`,
exercising geth's `opSelfdestruct6780` handler at
`core/vm/instructions.go:908-950`. The T1.1/T1.2 priority
contrast empirically witnesses the EIP-6780 split: same V,
same bytecode, same balance flow — the only difference is
whether `StateDB.CreateContract(V)` was called (which sets the
journaled `newContract` bit). The post-state diverges by:
`HasSelfDestructed = true/false`, `balance = 0/9`. T2.3
extends this to the 7702 × EIP-6780 corner: a 7702-delegated
authority's `SELFDESTRUCT(self)` behaviour follows the
non-same-tx semantic because authorization doesn't go through
CREATE — confirming erigon's explicit `ParseDelegation` guard
in `IsNewContract` is the defensive equivalent of what the
other five clients achieve structurally. The remaining five
clients implement the conditional shape via different patterns
(revm three-arm match, besu unconditional sweep + conditional
zero, nethermind explicit `goto Stop`, ethrex transfer +
conditional zero) but each routes the decision through an
`is_new_contract`-equivalent predicate; the geth-only run
validates the audit's H1/H2/H3/H8 cluster.
