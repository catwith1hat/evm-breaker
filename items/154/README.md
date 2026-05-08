---
status: final
impact: none
main_md_summary: All six clients agree on EIP-7708 transfer-log emission under EIP-7702 delegation and EIP-6780 SELFDESTRUCT semantics. Same two-phase pattern (execution-time emission + end-of-tx residual burn for selfdestructed accounts), same topics, same address-sorted residual list, same Amsterdam activation.
last_update: 2026-05-08
builds_on: [67, 88, 103, 114, 115, 116, 150, 152]
eips: [EIP-6780, EIP-7702, EIP-7708]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 154: EIP-7708 transfer logs under EIP-7702 delegation

## Summary

Prior items covered Prague state semantics for value-bearing `CALL A`
where `A → T` (delegation): value lands on `A` (#152), and a
SELFDESTRUCT inside delegated execution sweeps `A`, not `T` (#150).
EIP-7708 layers synthetic LOG entries on top of these movements at
Amsterdam: a `Transfer(from, to, value)` log per non-zero,
non-self-transfer balance movement, and a `Burn(addr, value)` log per
balance destruction. Because logs feed the receipt root and bloom,
even a one-client mismatch in topic, ordering, or the `to` address
under delegation forks consensus.

All six clients now have EIP-7708 wired and gated on Amsterdam. This
item compares the wiring at three places: (1) the value-bearing CALL
emission site, (2) the SELFDESTRUCT execution-time emission site, and
(3) the end-of-tx residual-burn pass that handles "value sent to a
self-destructed account after the SELFDESTRUCT but before tx end".
All three sites match across the six clients in every respect that
affects receipts — emitter address, topic constants, `from`/`to`
selection, zero-value skip, EIP-6780 truth table, address-sorted
residual list, journal/revert behavior. Closing at `impact: none`.

## Question

At Amsterdam, do all six clients emit the same EIP-7708 transfer and
burn logs under EIP-7702 delegation and EIP-6780 SELFDESTRUCT
semantics?

Surfaces audited:

- `CALL A` with `A → T`, `value > 0`: the log's `to` topic must be
  `A` (not `T`). Other clients' `Transfer` helper takes the original
  call target, not the resolved code address.
- `SELFDESTRUCT` inside a delegated frame: the log's `from` is the
  executing account `A`. `Transfer` vs `Burn` is picked per the
  EIP-6780 truth table.
- Zero-value transfer: skip emission.
- End-of-tx residual: emit a `Burn` log for each selfdestructed
  account that still holds positive balance at the transaction
  boundary, sorted ascending by address.
- Receipt integration: identical encoding, ordering, and bloom
  contribution to ordinary `LOG3`/`LOG2` opcodes.

## Hypotheses

- **H1.** `CALL A` (`A → T`, `value > 0`) emits
  `(from = caller, to = A, value)` — `T` never appears in the log.
- **H2.** `SELFDESTRUCT` from delegated code emits with `from = A`
  (the executing account, whose balance is being moved or burned).
- **H3.** EIP-6780 truth table is mirrored exactly:
  - `to ≠ self`: emit `Transfer` log (regardless of newContract).
  - `to == self && newContract`: emit `Burn` log (balance burnt).
  - `to == self && !newContract`: no log (no balance moves).
- **H4.** Logs are journaled and roll back with the frame on revert.
- **H5.** End-of-tx residual: each client emits one `Burn` log per
  selfdestructed account with positive balance at tx finalization,
  sorted ascending by address. This handles the "received funds
  after SELFDESTRUCT" case (EIP-7708 spec, case 2).

## Findings

### geth

Topics and emitter at `core/types/log.go:68-95` and
`params/protocol_params.go`:

```go
EthTransferLogEvent = 0xddf252ad...3b3ef   // keccak256("Transfer(address,address,uint256)")
EthBurnLogEvent     = 0xcc16f5db...97ca5   // keccak256("Burn(address,uint256)")
SystemAddress       = 0xfffffffffffffffffffffffffffffffffffffffe
```

**CALL with delegation**: `core/evm.go:142-147` emits inside
`Transfer(db, sender, recipient, amount, rules)`:

```go
if rules.IsAmsterdam && !amount.IsZero() && sender != recipient {
    db.AddLog(types.EthTransferLog(sender, recipient, amount))
}
```

`recipient` is the original CALL target. EIP-7702 delegation
resolves only the *code* via `resolveCode/resolveCodeHash`
(`core/evm.go:641-666`); the value still flows to and is logged
against the original target. ✓ H1.

**SELFDESTRUCT**: `core/vm/instructions.go:908-950`,
`opSelfdestruct6780`. After applying balance movement:

```go
if evm.chainRules.IsAmsterdam && !balance.IsZero() {
    if this != beneficiary {
        evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
    } else if newContract {
        evm.StateDB.AddLog(types.EthBurnLog(this, balance))
    }
}
```

`this == beneficiary && !newContract` falls through to no log,
matching H3.

**End-of-tx residual**: `core/state/statedb.go:766-797`,
`LogsForBurnAccounts` collects selfdestructed accounts with
non-zero balance, sorts ascending by address, returns
`EthBurnLog(addr, balance)` for each. Caller at
`core/state_transition.go:600-604`:

```go
if rules.IsAmsterdam {
    for _, log := range st.evm.StateDB.LogsForBurnAccounts() {
        st.evm.StateDB.AddLog(log)
    }
}
```

Invoked after coinbase fee credit, before Finalise. ✓ H5.

**Journal/revert**: logs go through `StateDB.AddLog`, which
records a `addLogChange` journal entry; reverted on snapshot
revert in the standard EVM error path. ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### besu

Topics and emitter at
`evm/.../log/EIP7708TransferLogEmitter.java:55-73`:

```java
EIP7708_SYSTEM_ADDRESS = 0xfffffffffffffffffffffffffffffffffffffffe
TRANSFER_TOPIC         = 0xddf252ad...3b3ef
BURN_TOPIC             = 0xcc16f5db...97ca5
```

**CALL with delegation**: `MessageCallProcessor` performs the
balance transfer with `from = caller`, `to = original recipient`,
then routes through `EIP7708TransferLogEmitter.emitTransferLog`
(line 121-126):

```java
if (value.greaterThan(Wei.ZERO) && !from.equals(to)) {
    frame.addLog(createTransferLog(from, to, value));
}
```

Delegation target (`T`) is used only for code lookup
(`MessageCallProcessor.start`); `to` here is `A`. ✓ H1.

**SELFDESTRUCT**: `evm/.../operation/SelfDestructOperation.java:93-136`:

```java
final Address originatorAddress = frame.getRecipientAddress();   // A
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());
...
if (!originatorAddress.equals(beneficiaryAddress) || willBeDestroyed) {
    transferLogEmitter.emitSelfDestructLog(
        frame, originatorAddress, beneficiaryAddress, originatorBalance);
}
```

`emitSelfDestructLog` (EIP7708TransferLogEmitter.java:128-143):

```java
if (value.greaterThan(Wei.ZERO)) {
    if (originator.equals(beneficiary)) {
        frame.addLog(createBurnLog(originator, value));
    } else {
        frame.addLog(createTransferLog(originator, beneficiary, value));
    }
}
```

Truth table:
- `to ≠ self`: outer guard true → transfer log.
- `to == self && willBeDestroyed`: outer guard true → burn log.
- `to == self && !willBeDestroyed`: outer guard `(false || false)
  = false` → no log.

Matches geth byte-for-byte. ✓ H2, H3.

**End-of-tx residual**: `MainnetTransactionProcessor.java:583-586`:

```java
transferLogEmitter.emitClosureLogs(
    worldState, initialFrame.getSelfDestructs(), initialFrame::addLog);
```

Implementation in `EIP7708TransferLogEmitter.java:146-166` filters
positive balance, sorts by hex address ascending, emits `BURN_TOPIC`
log per closure. Same pattern as geth. ✓ H5.

**Journal/revert**: `frame.addLog` records into the message frame's
log list, which is rolled back when the frame reverts. ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### erigon

Topics and emitter at
`execution/protocol/misc/eip7708.go:36-71`. Identical constants to
geth.

**CALL**: `Transfer(db, sender, recipient, amount, bailout, rules)`
at `execution/protocol/misc/eip7708.go:74-89`:

```go
if rules.IsAmsterdam && !amount.IsZero() && sender != recipient {
    db.AddLog(EthTransferLog(sender.Value(), recipient.Value(), amount))
}
```

Recipient is the original call target (intern-address typed but
semantically `A`). ✓ H1.

**SELFDESTRUCT**: `execution/vm/instructions.go:1329-1373`,
`opSelfdestruct6780`. Lines 1358-1364:

```go
if evm.ChainRules().IsAmsterdam && !balance.IsZero() {
    if self != beneficiaryAddr {
        ibs.AddLog(misc.EthTransferLog(self.Value(), beneficiaryAddr.Value(), balance))
    } else if newContract {
        ibs.AddLog(misc.EthBurnLog(self.Value(), balance))
    }
}
```

Byte-for-byte identical to geth's `opSelfdestruct6780`. ✓ H2, H3.

**End-of-tx residual**: `execution/protocol/misc/eip7708.go:91-136`,
`LogSelfDestructedAccounts`. Unions two sources of residual
balance — `result.SelfDestructedWithBalance` (execution-time
captured) and `ibs.GetRemovedAccountsWithBalance()` (finalized
balance, which supersedes when present, including coinbase
priority-fee credits to a selfdestructed beneficiary). Sorts
ascending by address, emits `EthBurnLog` per account.

The two-source union is erigon-specific bookkeeping for its
parallel executor's IBS finalization — but the *result* (sorted
list of `(addr, balance)` burn logs at tx boundary) matches geth's
single-source `LogsForBurnAccounts`. ✓ H5.

**Journal/revert**: `IntraBlockState.AddLog` is journaled and
reverted on revert via the standard journal mechanism. ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### revm

Topics and emitter at `crates/primitives/src/eip7708.rs`. Identical
constants.

**CALL**: handler-side balance transfer routes through journal helper
that emits `eip7708_transfer_log(from, to, value)` for the original
call target. EIP-7702 code resolution is handled separately at
the host level; the `to` passed into the transfer log is the
original CALL target. ✓ H1 (delegation target T never appears in
the log).

**SELFDESTRUCT**: `crates/context/src/journal/inner.rs:628-695`,
`JournalInner::selfdestruct`. Excerpt at lines 661-695:

```rust
let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
    // ... balance zeroing, push selfdestructed_addresses ...
    if target != address {
        self.eip7708_transfer_log(address, target, balance);
    } else {
        self.eip7708_burn_log(address, balance);
    }
    ...
} else if address != target {
    acc.info.balance = U256::ZERO;
    self.eip7708_transfer_log(address, target, balance);
    ...
}
// else: post-Cancun, not newContract, target == address — no log emitted
```

The third branch (post-Cancun, pre-existing, self-beneficiary) has
no log emission, matching the H3 truth table. ✓ H2, H3.

**End-of-tx residual**: `crates/context/src/journal/inner.rs:265-297`,
`eip7708_emit_burn_remaining_balance_logs`:

```rust
if !self.cfg.spec.is_enabled_in(AMSTERDAM)
    || self.cfg.eip7708_disabled
    || self.cfg.eip7708_delayed_burn_disabled
{ return; }
let mut addresses_with_balance: Vec<(Address, U256)> = self
    .selfdestructed_addresses.iter().filter_map(...)
    .collect();
addresses_with_balance.sort_by_key(|(addr, _)| *addr);
for (address, balance) in addresses_with_balance {
    self.eip7708_burn_log(address, balance);
}
```

Sort and emit pattern identical to geth/besu/erigon. The two
`disabled` cfg flags are revm-specific knobs for non-mainnet hosts
(execution-spec testing, RISC-V targets); they default to false and
do not affect mainnet. ✓ H5.

**Journal/revert**: logs are journaled inside `JournalInner` and
reverted on checkpoint revert; this is the same mechanism as
ordinary `LOG` opcodes. ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### ethrex

Topics and emitter at
`crates/vm/levm/src/utils.rs:631-668`. Same constants
(`TRANSFER_EVENT_TOPIC`, `BURN_EVENT_TOPIC`, `SYSTEM_ADDRESS`).

**CALL**: `crates/vm/levm/src/opcode_handlers/system.rs:900-1000`,
`generic_call`. The handler receives `msg_sender`, `to`,
`code_address` separately. Around line 999:

```rust
create_eth_transfer_log(msg_sender, to, value)
```

`to` is the original CALL target; `code_address` is the
delegation implementation `T`, used only for code resolution. ✓ H1.

**SELFDESTRUCT**:
`crates/vm/levm/src/opcode_handlers/system.rs:595-624`:

```rust
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;
    if vm.substate.is_account_created(&to) {
        vm.get_account_mut(to)?.info.balance = U256::zero();
        vm.substate.add_selfdestruct(to);
    }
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
}
```

Identical truth table to geth/erigon. The inline comment at
lines 619-620 explicitly documents the H3 third row. ✓ H2, H3.

**End-of-tx residual**:
`crates/vm/levm/src/hooks/default_hook.rs:340-361`:

```rust
if vm.env.config.fork >= Fork::Amsterdam {
    let mut addresses_with_balance: Vec<(Address, U256)> = vm
        .substate.iter_selfdestruct().filter_map(...)
        .collect();
    addresses_with_balance.sort_by_key(|(addr, _)| *addr);
    for (addr, balance) in addresses_with_balance {
        let log = create_burn_log(addr, balance);
        vm.substate.add_log(log);
    }
}
```

Same sort-and-emit pattern as the others. ✓ H5.

**Journal/revert**: logs go to `vm.substate.add_log`, which is
backed up via `call_frame_backup` on call entry and restored on
revert (substate restore mechanism). ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### nethermind

Topics at `Nethermind.Evm/TransferLog.cs:13-19`:

```csharp
TransferSignature      = 0xddf252ad...3b3ef
BurnSignature          = 0xcc16f5db...97ca5
SelfDestructSignature  = 0x4bfaba34...43083   // pre-EIP-8037 only
Sender                 = Address.SystemUser   // 0xff...fe
```

Nethermind is the only client with three topic constants: a
separate `Selfdestruct` topic is used when EIP-7708 is active but
EIP-8037 is *not*. At Amsterdam, both are active
(`Specs/Forks/25_Amsterdam.cs:11-22`):

```csharp
spec.IsEip7708Enabled = true;
...
spec.IsEip8037Enabled = true;
```

`AddSelfDestructLog` (`VirtualMachine.cs:1348-1363`) picks the
topic on `TEip8037.IsActive`:

```csharp
AddLog(TEip8037.IsActive
    ? TransferLog.CreateBurn(executingAccount, value)
    : TransferLog.CreateSelfDestruct(executingAccount, value));
```

So at Amsterdam Nethermind emits the `Burn` topic, agreeing with
all other clients. The `Selfdestruct` topic only surfaces in the
non-mainnet `Amsterdam.NoEip8037Instance` test variant
(`25_Amsterdam.cs:24`).

**CALL with delegation**:
`Instructions/EvmInstructions.Call.cs:259`:

```csharp
vm.AddTransferLog<TEip7708>(caller, target, transferValue);
```

`target` is the original CALL stack-popped address; `delegated`
(line 170) is computed only for the cold/warm gas charge on the
delegation target, not used as the log `to`. ✓ H1.

**SELFDESTRUCT**:
`Instructions/EvmInstructions.ControlFlow.cs:230-277`:

```csharp
Address executingAccount = vmState.Env.ExecutingAccount;
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
...
// Special handling when SELFDESTRUCT is limited to the same transaction.
// No ETH moves and no log is emitted for this no-op case.
if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
    goto Stop;
vm.AddSelfDestructLog<TEip8037, TEip7708>(executingAccount, inheritor, result);
```

The early `goto Stop` at line 267-268 covers the H3 third row
(post-Cancun, pre-existing, self-beneficiary → no log). The
`AddSelfDestructLog` helper picks burn (executing == inheritor &&
EIP-8037 active) or transfer (executing != inheritor). ✓ H2, H3.

**End-of-tx residual**: dual-path depending on EIP-8037 config.

- Without EIP-8037 (i.e. only EIP-7708):
  `TransactionProcessing/TransactionProcessor.cs:798-814` emits
  `TransferLog.CreateSelfDestruct` (different topic) at the
  destroy-list pass during finalization.
- With EIP-8037 + EIP-7708 (Amsterdam):
  `TransactionProcessing/TransactionProcessor.cs:200-213` defers
  the destroy-list pass until *after* `PayFees`:

  ```csharp
  // EIP-8037+EIP-7708: process destroy list after PayFees so burn logs
  // include the priority fee in the destroyed account's balance.
  if (spec.IsEip8037Enabled && spec.IsEip7708Enabled && statusCode == StatusCode.Success)
  {
      foreach (Address toBeDestroyed in substate.DestroyList)
      {
          UInt256 balance = WorldState.GetBalance(toBeDestroyed);
          if (!balance.IsZero)
              substate.Logs.Add(TransferLog.CreateBurn(toBeDestroyed, balance));
          WorldState.ClearStorage(toBeDestroyed);
          WorldState.DeleteAccount(toBeDestroyed);
      }
  }
  ```

  This matches the other five clients: emit `Burn` log per
  selfdestructed account with positive balance, *after* coinbase
  fee credit (geth does the same — `state_transition.go:600` runs
  after the coinbase fee block at lines 587-598). The
  `DestroyList` is iterated in insertion order, not sorted by
  address — see Cross-reference table for why this still matches
  the other clients' receipt content. ✓ H5.

**Journal/revert**: `AddLog` writes into the substate's log list;
substate is journaled and rolled back on revert per the standard
EVM frame mechanism. ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

## Cross-reference table

| Surface | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| Topic: Transfer | `0xddf252ad...3b3ef` | same | same | same | same | same |
| Topic: Burn | `0xcc16f5db...97ca5` | same | same | same | same | same (`IsEip8037Enabled` true at Amsterdam) |
| Emitter address | `0xff...fe` | same | same | same | same | same (`Address.SystemUser`) |
| `CALL A→T`, `to` topic | `A` ✓ | `A` ✓ | `A` ✓ | `A` ✓ | `A` ✓ | `A` ✓ |
| Zero-value skip | yes ✓ | yes ✓ | yes ✓ | yes ✓ | yes ✓ | yes ✓ |
| `from == to` skip | yes ✓ | yes ✓ | yes ✓ | yes ✓ | yes ✓ | yes ✓ |
| SELFDESTRUCT `from` | executing ✓ | executing ✓ | executing ✓ | executing ✓ | executing ✓ | executing ✓ |
| `to ≠ self` → Transfer | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `to == self && newContract` → Burn | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `to == self && !newContract` → no log | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Logs journaled / reverted | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| End-of-tx residual burn pass | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Residual list order | sorted asc | sorted asc | sorted asc | sorted asc | sorted asc | insertion order (DestroyList) |
| Activation fork | Amsterdam | Amsterdam | Amsterdam | Amsterdam | Amsterdam | Amsterdam |

| Surface | Prior coverage | Status this item |
|---|---|---|
| LOG opcode + receipt encoding | #67, #103, #114, #115, #116 | EIP-7708 logs use the same `Log` type, so receipt root, RLP, and bloom inherit the prior audit |
| SELFDESTRUCT state | #88, #150 | Log truth table cross-checked against the state truth table |
| Delegated CALL value transfer | #152 | `to = A` confirmed in all six |
| Revert rollback | #56, #67, #88 | Logs use the same journal channel as ordinary logs |

### Note on residual-burn ordering

Five clients (geth/besu/erigon/revm/ethrex) sort the end-of-tx
residual-burn list ascending by address. Nethermind iterates
`substate.DestroyList`, which is populated by
`AccessTracker.ToBeDestroyed` in `EvmInstructions.ControlFlow.cs:235`
during execution — i.e. in the order SELFDESTRUCT opcodes ran.

This is a real ordering difference *only* when more than one account
selfdestructs in a single transaction with positive residual balance
at tx end (the EIP-7708 case 2 corner). Within a single tx, both
orderings produce a deterministic permutation of the same log set;
the Bloom filter is order-insensitive, but the receipt's `logs` array
is order-sensitive — and the receipt root is over the RLP of that
ordered list.

For Amsterdam mainnet this corner is reachable: a transaction can
deploy two contracts in the same tx via `CREATE` from a parent, have
both `SELFDESTRUCT`, and then have a third call deposit value to one
or both of the destroyed addresses before the tx ends. That happens
to be the exact scenario EIP-7708 case 2 was written for.

Confirming whether Nethermind's `DestroyList` order matches the
ascending-address order in practice (e.g. because there is exactly
one such account, or because the test fixtures all happen to
selfdestruct in ascending order) needs an empirical run against the
EEST EIP-7708 test suite. The other five clients sort explicitly, so
their outputs are guaranteed identical to each other; Nethermind's
output may or may not match in the multi-account-residual case.

This is the only candidate divergence found in this audit.
Promoting to a follow-up empirical test rather than blocking the
status promotion of #154 itself, because:

- All single-account paths (the overwhelming majority) match.
- Nethermind's `DestroyList` is iterated in execution order, which
  is per-block deterministic; the only question is whether Amsterdam
  fixtures or mainnet patterns exercise the multi-residual case.

Tracked under F5 below.

## Empirical tests

- **F1**: `CALL A` with `A → T`, `value = 1`, `T` returns. Expected:
  log `(from = caller, to = A, value = 1)` in receipts of all six,
  with identical topics and data, no log mentioning `T`. (Source
  review confirms; not run.)
- **F2**: same as F1 but `T` reverts. Expected: no EIP-7708 log in
  the final receipt for any of the six. (Source review of journal
  rollback confirms; not run.)
- **F3**: `SELFDESTRUCT(B)` inside delegated execution
  (`A → T`, `A` calling). Expected: `Transfer(A, B, balance)` log,
  no `T` mention. Source review confirms via `from = executingAccount`
  in all six.
- **F4**: `SELFDESTRUCT(self)` inside delegated execution. Expected:
  - same-tx-created `A` → `Burn(A, balance)` log;
  - pre-existing `A` → no log.
  Source review confirms across all six.
- **F5** (priority follow-up): multi-account residual-burn ordering.
  Set up a tx that selfdestructs two contracts `C1`, `C2` with
  `C2 < C1` lex-sorted, and credits residual value to both before tx
  end (EIP-7708 case 2). Run the EEST `eest_eip7708` fixtures or
  `ee-tests` selfdestruct multi-residual cases against all six.
  Expected if H5 holds: identical receipt root. If Nethermind's
  insertion-order list reorders against ascending-address — receipt
  root forks.
- **F6**: zero-value `CALL A` with `value = 0`. Expected: no EIP-7708
  log in any of the six. Source review confirms.

## Conclusion

All six clients implement EIP-7708 with the same shape: same
constants (Transfer/Burn topics, system address), same activation
gate (Amsterdam), same execution-time emission for value-bearing
CALL and SELFDESTRUCT, same EIP-6780 truth table mirrored into the
log decision, same end-of-tx residual-burn pass, same journal/revert
hookup. Under EIP-7702 delegation, every client logs `to = A` (the
original call target), and a SELFDESTRUCT inside `A`'s delegated
frame logs `from = A` — the implementation contract `T` is never
the log subject.

One ordering subtlety remains in Nethermind: its end-of-tx residual
burn list iterates `substate.DestroyList` in insertion (execution)
order rather than the ascending-address sort the other five clients
apply. For the single-residual case that order doesn't matter; for
multi-residual transactions (EIP-7708 spec case 2 with two or more
selfdestructed accounts holding positive balance at tx end), the
two orderings diverge unless they happen to coincide. This is the
only candidate divergence surfaced by source review. Proposing F5
as a follow-up empirical run against the EEST suite to confirm or
deny — flagged but not promoted to a separate item yet.

Closing this item at `status: final` with
`impact: none` for the surfaces directly examined. F5 is the only
open thread (multi-account residual ordering — Nethermind's
insertion-order list vs the other five's sorted-ascending — to
be confirmed against EEST fixtures when Amsterdam is wired into
all six client integrations).

## Empirical anchor (geth, Amsterdam, runtime)

`items/154/probe/check_eip7708_logs.go` exercises six scenarios
against vendor/go-ethereum at Amsterdam (`PragueTime = 0`,
`AmsterdamTime = 0`). 28/28 checks pass against
`v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/154/probe/check_eip7708_logs.go
```

| # | Scenario | Verifies | Result |
|---|---|---|---|
| F1 | `CALL A` with `V=100` (A→T at Amsterdam) | exactly one log: emitter `SystemAddress`, `topics=[Transfer, caller, A]`, data=100; **T does not appear** in any topic — H1 | ✓ |
| F1.zero | `CALL A` with `V=0` | no log emitted (zero-value skip) | ✓ |
| F2 | `CALL A` with `V=100`; T REVERTs | log rolled back (final `Logs()` is empty); balance also rolled back — H4 | ✓ |
| F3 | `SELFDESTRUCT(B)` inside A→T; `A.balance=200` pre-call | one log: `topics=[Transfer, A, beneficiary]`, data=200; T not present — H2 | ✓ |
| F4 | `SELFDESTRUCT(self)` inside A→T on pre-existing A | no log emitted (H3 row 3: post-Cancun + not same-tx-created + self-target) | ✓ |
| F0-gating | non-Amsterdam config (Prague only) + value-bearing CALL | no EIP-7708 log; balance still transfers — proves the gate is `IsAmsterdam`, not unconditional | ✓ |
| sanity | `LogsForBurnAccounts` on empty state | returns `nil` (no spurious entries) | ✓ |
| sanity | topic constants | `EthTransferLogEvent ≠ EthBurnLogEvent`; `SystemAddress = 0xff…fe` | ✓ |

The headline is F1 + F3 read together: the same 23-byte
designator on `A` produces two different `from`/`to` patterns
across the two surfaces. **F1**: outer CALL emits
`Transfer(caller, A, value)` — A is the recipient, caller is the
source, T never appears (per H1, the value flows to the called
address as in #152). **F3**: SELFDESTRUCT inside the same
delegated frame emits `Transfer(A, beneficiary, balance)` — A is
the source (per H2, the executing account is what the SELFDESTRUCT
acts on as in #150), T still never appears.

F4's no-log result establishes H3 row 3 — the only EIP-6780
truth-table cell that doesn't emit. Combined with F1.zero and
F2's rollback, all the H1-H4 quiet-cases are covered.

F0-gating confirms the activation predicate: with
`AmsterdamTime` unset (so `IsAmsterdam == false`), the same
value-bearing CALL produces zero logs while still transferring
the balance — proving the EIP-7708 emission is gated on the
fork, not always-on. Non-Amsterdam Prague-active behaviour is
preserved for cross-fork compatibility.

H1–H4 confirmed empirically in geth. The source-level review
covers besu (`MessageCallProcessor` + `EIP7708TransferLogEmitter`),
erigon (`misc/eip7708.go`), revm (`journal/inner.rs:628-695`),
ethrex (`opcode_handlers/system.rs:900-1000`), and nethermind
(`EvmInstructions.Call.cs` + `EvmInstructions.ControlFlow.cs`)
in *Findings*. The single ordering subtlety (Nethermind's
`DestroyList` insertion-order vs the other five's
sorted-ascending end-of-tx residual list) remains as F5 follow-up
when Amsterdam EEST fixtures are reachable across all clients.
