---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [60, 62, 63, 70]
eips: [EIP-161, EIP-1559, EIP-4895, EIP-6780]
splits: [besu, ethrex, reth]
# main_md_summary: Multi-way U256 balance overflow split: geth/erigon/nethermind wrap mod 2^256, reth/evm2 saturates on CALL/SELFDESTRUCT/withdrawals (wraps on CREATE/fees), besu throws ArithmeticException, ethrex errors (and panics on withdrawals)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 188: U256 balance addition overflow on CALL, CREATE/CREATE2, SELFDESTRUCT, and withdrawals

## Summary

Every Ethereum account balance is stored as a 256-bit unsigned integer (`[0, 2^256 - 1]`), yet no EVM specification explicitly mandates wrapping, saturating, or erroring semantics when `recipient.balance + value >= 2^256`. In particular, EIP-4895 (`vendor/EIPs/EIPS/eip-4895.md:135`) states normatively for beacon-chain push withdrawals: *"This balance change is unconditional and **MUST** not fail."*

A direct source audit across all six execution clients at the 2026-12-13 pins reveals a **multi-way consensus split** across all six balance-crediting surfaces (`CALL`, `CREATE`/`CREATE2`, `SELFDESTRUCT`, EIP-4895 withdrawals, EIP-1559 coinbase priority fee, and sender gas refund):

- **`geth`, `erigon`, `nethermind` (3-client wrapping majority)**: silently wrap `(balance + delta) mod 2^256` on every surface. When an exact wrap hits `0` on a nonce-0, codeless account, EIP-161 deletes the account at finalization.
- **`reth` / `evm2` (internally inconsistent — splits 3-vs-1-vs-2 / 4-way)**: uses **`saturating_add`** (clamping at `2^256 - 1`) in `State::transfer` (`CALL`, `SELFDESTRUCT`) and `apply_balance_increments` (withdrawals), but uses **`wrapping_add`** in `State::create_account` (`CREATE`/`CREATE2`) and `AccountHandle::add_balance` (coinbase fee, sender gas refund).
- **`besu`**: every credit calls `MutableAccount.incrementBalance` → Tuweni `Wei.addExact`, throwing an uncaught `ArithmeticException` that turns into `TransactionInvalidReason.INTERNAL_ERROR` (or aborts `WithdrawalsProcessor`), **rejecting the entire block** on all six surfaces.
- **`ethrex`**: `GeneralizedDatabase::increase_account_balance` uses `checked_add(...).ok_or(InternalError::Overflow)` and propagates `VMError::Internal` out of tx/block execution (**rejecting the block**) on `CALL`, `CREATE`/`CREATE2`, `SELFDESTRUCT`, coinbase fee, and sender refund — while `LEVM::process_withdrawals` executes `account.info.balance += increment.into()` on `ethereum_types::U256`, which **panics the node process** even in release builds.

Conversely, all six clients **agree** at Prague/Osaka on self-transfer (`CALL` with `from == to`), self-beneficiary `SELFDESTRUCT` (EIP-6780), and self-`CREATE` (`caller == created_address`, where caller's nonce increment triggers collision before transfer).

Because Ethereum mainnet's total ETH supply (~1.2 × 10^26 wei ≈ 2^86.6 wei) is ~50 orders of magnitude below `2^256`, this divergence is classified as **`synthetic-state`** (reachable only from a crafted pre-state or custom-chain genesis allocation near `2^256 - 1`).

## Question

Given a synthetic pre-state where a recipient account holds balance `B` near `U256::MAX = 2^256 - 1` and a transaction or block credits `V > 0` such that `B + V >= 2^256`:

1. How does each of the six clients handle `U256` overflow across all six balance-credit surfaces: (a) `CALL` / top-level transfer, (b) `CREATE`/`CREATE2` onto a pre-funded target, (c) `SELFDESTRUCT` (`0xFF`, EIP-6780), (d) EIP-4895 withdrawals, (e) EIP-1559 coinbase priority fee, and (f) sender leftover-gas refund (when `sender` is credited to `U256::MAX` mid-tx)?
2. Does wrapping to exact `0` (`B = 2^256 - 1, V = 1`) cascade into EIP-161 empty-account deletion?
3. Do self-transfer (`from == to`), self-beneficiary `SELFDESTRUCT`, or self-`CREATE` (`caller == created_address`) trigger spurious overflow in any client?

## Hypotheses

- **H1 (CALL / SELFDESTRUCT / withdrawals 3-way and 4-way split).** `geth`, `erigon`, and `nethermind` wrap mod `2^256`; `evm2` (`reth`) saturates at `2^256 - 1`; `besu` throws `ArithmeticException` rejecting the block; `ethrex` returns `InternalError::Overflow` rejecting the block on EVM transfers and panics on withdrawals.
- **H2 (CREATE / coinbase fee / gas refund 4-vs-2 split).** `evm2` (`reth`) uses `wrapping_add` in `create_account` and `add_balance`, joining `geth`/`erigon`/`nethermind` (4 wrapping) against `besu` and `ethrex` (2 rejecting).
- **H3 (EIP-161 deletion cascade).** For `B = 2^256 - 1, V = 1` on a nonce-0 codeless account, wrapping clients delete the recipient via EIP-161, while saturating `evm2` preserves the account at `2^256 - 1`.
- **H4 (Self-targeting edge cases).** At Prague/Osaka, all six clients subtract-before-add or short-circuit on `from == to` (`CALL`), skip or subtract-before-add on `self == beneficiary` (`SELFDESTRUCT`), and bump creator nonce before collision checks (`CREATE`), yielding 6-of-6 agreement with no overflow.

## Findings

### geth

Every balance credit routes through `StateDB.AddBalance` (`vendor/go-ethereum/core/state/statedb.go:460-466`) → `stateObject.AddBalance` (`vendor/go-ethereum/core/state/state_object.go:485-495`):

```go
return s.SetBalance(new(uint256.Int).Add(s.Balance(), amount)) // state_object.go:494
```

`holiman/uint256`'s `(*Int).Add` computes `(x + y) mod 2^256` silently without carry detection:

- **CALL & top-level transfer**: `EVM.Call` (`core/vm/evm.go:307`) calls `core.Transfer` (`core/evm.go:143-145`), executing `SubBalance(sender, amount)` then `AddBalance(recipient, amount)`. Distinct accounts wrap mod `2^256`; self-transfer (`sender == recipient`) subtracts first and adds back (no-op, no overflow).
- **CREATE / CREATE2**: `EVM.Create` / `Create2` (`core/vm/evm.go:695-708`) delegate to `evm.create` (`core/vm/evm.go:570-649`). Line `586` increments `caller`'s nonce before the collision check (`lines 598-607`), preventing self-create transfer; for a distinct pre-funded target (`nonce == 0`, empty code), line `624` invokes `evm.Context.Transfer`, wrapping mod `2^256`.
- **SELFDESTRUCT**: `opSelfdestruct6780` (`core/vm/instructions.go:932-968`) guards `this != beneficiary` at lines `945` and `960` before calling `AddBalance(beneficiary, balance)` (wrapping mod `2^256`); self-beneficiary never calls `AddBalance`.
- **Withdrawals**: `ProcessWithdrawals` (`core/state_processor.go:256-270`) converts `w.Amount * params.GWei` and calls `evm.StateDB.AddBalance` (line `264`) — wraps mod `2^256`.
- **Coinbase fee & gas refund**: `stateTransition.execute` (`core/state_transition.go:809`) and `settleGas` (`core/state_transition.go:1127`) call `st.state.AddBalance` — both wrap mod `2^256`.
- **EIP-161 cascade**: When `AddBalance` wraps a touched nonce-0 codeless account to `0`, `StateDB.Finalise` deletes it.

### besu

Every balance credit across EVM execution and block processing calls `MutableAccount.incrementBalance`, which has a single default implementation (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/account/MutableAccount.java:51-55`) and zero overrides across the codebase:

```java
default Wei incrementBalance(final Wei value) {
  final Wei current = getBalance();
  setBalance(current.addExact(value));
  return current;
}
```

`Wei` extends Apache Tuweni's `BaseUInt256Value<Wei>` (`datatypes/.../Wei.java:26`, `tuweni-units` 2.8.0), whose `addExact` throws `java.lang.ArithmeticException` on 256-bit overflow:

- **CALL & top-level transfer**: `MessageCallProcessor.transferValue` (`evm/.../MessageCallProcessor.java:163-174`) skips `recipient == sender` (safe self-transfer) and calls `recipientAccount.incrementBalance(frame.getValue())` at line `174` for distinct accounts.
- **CREATE / CREATE2**: `ContractCreationProcessor.start` (`evm/.../ContractCreationProcessor.java:134-162`) decrements sender, checks `accountExists(contract)` (`nonce != 0 || hasCode()`, line `143`), then calls `contract.incrementBalance(frame.getValue())` at line `162`. Its `catch` block (line `172`) only catches `ModificationNotAllowedException`.
- **SELFDESTRUCT**: `SelfDestructOperation.java:129-130` (and `SelfDestructOperationV2.java:106-107`) executes `originatorAccount.decrementBalance(originatorBalance)` before `beneficiaryAccount.incrementBalance(originatorBalance)`. When `originator == beneficiary`, both resolve to the same `MutableAccount` (`0 + balance`, no overflow); for a distinct beneficiary with overflow, `addExact` throws `ArithmeticException`.
- **Coinbase fee & gas refund**: `MainnetTransactionProcessor.java:581` (`sender.incrementBalance(refundedWei)`) and `TopLevelTransactionSupport.java:186` (`coinbase.incrementBalance(coinbaseWeiDelta)`) throw `ArithmeticException`.
- **Transaction/block rejection**: None of the EVM frame loops catch `ArithmeticException`; it unwinds to `MainnetTransactionProcessor.java:729-764` (`catch (final RuntimeException re)`), returning `TransactionProcessingResult.invalid(TransactionInvalidReason.INTERNAL_ERROR, ...)`, which causes `AbstractBlockProcessor.java:289-308` to **reject the block**.
- **Withdrawals**: `WithdrawalsProcessor.java:36` calls `account.incrementBalance(withdrawal.getAmount().getAsWei())`; `ArithmeticException` is caught at `AbstractBlockProcessor.java:409-413`, resetting world state and **rejecting the block** (violating EIP-4895's *"MUST not fail"*).

### erigon

All balance additions go through `TransactionState.AddBalance` (`vendor/erigon/execution/state/transaction_state.go:1046-1074`):

```go
update := u256.Add(prev, amount) // transaction_state.go:1071
```

`u256.Add` (`vendor/erigon/common/u256/big.go:54-61`) explicitly discards the final carry bit (`z[3], _ = bits.Add64(x[3], y[3], carry)`), wrapping silently mod `2^256`:

- **CALL & top-level transfer**: `EVM.call` (`execution/vm/evm.go:402`) invokes `misc.Transfer` (`execution/protocol/misc/eip7708.go:53-68`), running `SubBalance` before `AddBalance` — wraps mod `2^256` for `sender != recipient`, exact no-op for `sender == recipient`.
- **CREATE / CREATE2**: `EVM.createWithPreparation` (`execution/vm/evm.go:757-793`) bumps caller nonce before `hasCreateCollision` (line `765`), then calls `evm.Context.Transfer` (line `791`) — wraps mod `2^256`.
- **SELFDESTRUCT**: `opSelfdestruct6780` (`execution/vm/instructions.go:1514-1557`) computes `toOtherAccount := self != beneficiaryAddr` (line `1528`), subtracts from `self`, and only calls `ts.AddBalance(beneficiaryAddr, balance, ...)` when `toOtherAccount` (line `1537`) — wraps mod `2^256`; safe on self-beneficiary.
- **Withdrawals**: `Merge.Finalize` (`execution/protocol/rules/merge/merge.go:190-195`) multiplies `w.Amount * common.GWei` and calls `state.AddBalance` (line `192`) — wraps mod `2^256`.
- **Coinbase fee & gas refund**: `TxnExecutor.payCoinbaseAmount` (`execution/protocol/txn_executor.go:863`) and `refundGas` (`txn_executor.go:892`) call `st.state.AddBalance` — both wrap mod `2^256`.

### evm2

`reth`'s `EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:3-4,173-229`) delegates transaction and block execution directly to `evm2::block::ethereum::EthBlockExecutor`. Remarkably, **`evm2` itself splits internally between `saturating_add` and `wrapping_add`** across its balance-credit primitives:

- **CALL & top-level transfer (`saturating_add`)**: `Evm::execute_call_message` (`vendor/evm2/crates/evm2/src/evm/mod.rs:1851`) calls `State::transfer` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:758-789`). For `from == to` (lines `764-771`), it checks `balance >= value` and touches without arithmetic. For `from != to` (line `784`):
  ```rust
  let new_to_balance = to_account.balance().saturating_add(*value); // state/mod.rs:784
  ```
  The recipient clamps at `U256::MAX` (`2^256 - 1`), never wrapping and never triggering EIP-161 deletion.
- **SELFDESTRUCT (`saturating_add`)**: `Evm::selfdestruct` (`evm/mod.rs:2252-2294`) checks `if contract != target` (line `2271`) and calls `self.state.transfer(contract, target, &balance)?` (line `2272`), hitting the same `saturating_add` at `state/mod.rs:784`. Self-beneficiary skips `transfer` (safe).
- **Withdrawals (`saturating_add`)**: `post_block_balance_state_changes` (`block/ethereum/execution.rs:541-611`) accumulates `withdrawal.amount_wei()` per address and calls `apply_balance_increments`, which executes (line `599`):
  ```rust
  current.balance = current.balance.saturating_add(increment); // block/ethereum/execution.rs:599
  ```
  Furthermore, lines `602-606` skip committing a state change when `original == current` (recording only an `account_read` for BAL when saturating an already-`U256::MAX` account).
- **CREATE / CREATE2 (`wrapping_add`)**: `Evm::prepare_create_message` (`evm/mod.rs:1710`) / `validate_sender_and_bump_nonce` (`ethereum/mod.rs:466`) bump caller nonce before `State::create_account` (`evm/state/mod.rs:793-837`). After collision check (line `803`) and caller deduction (lines `809-818`), line `822` uses **`wrapping_add`**:
  ```rust
  let balance = target.balance().wrapping_add(*value); // state/mod.rs:822
  ```
- **Coinbase fee & gas refund (`wrapping_add`)**: `default_settle_gas` (`ethereum/mod.rs:812,821`) calls `AccountHandle::add_balance` (`evm/state/account.rs:571-578`), which executes:
  ```rust
  let balance = self.balance().wrapping_add(delta); // state/account.rs:576
  ```

Thus `reth` (`evm2`) diverges from the `geth`/`erigon`/`nethermind` wrapping group on `CALL`, `SELFDESTRUCT`, and withdrawals, while agreeing with them on `CREATE`/`CREATE2`, coinbase fees, and gas refunds.

### ethrex

`ethrex` exhibits **two distinct failure modes** on balance overflow — returning a fatal `VMError::Internal` (rejecting the block) on all EVM/tx paths, and **panicking the process** on withdrawals:

- **EVM / tx balance credits (`checked_add` → `InternalError::Overflow` → block rejected)**: `GeneralizedDatabase::increase_account_balance` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2455-2484`) checks overflow:
  ```rust
  account.info.balance = account.info.balance
      .checked_add(increase)
      .ok_or(InternalError::Overflow)?; // gen_db.rs:2469-2473
  ```
  `VMError::should_propagate` (`crates/vm/levm/src/errors.rs:45-47`) returns `true` for all `VMError::Internal(_)`. `handle_opcode_error` (`execution_handlers.rs:106-109`, invoked from `vm.rs:5147,5222` and `tco_dispatch.rs:5101`) immediately returns `Err(error)` instead of converting it to a frame revert, causing `VM::execute` (`vm.rs:2726-2733`) to roll back the tx and return `Err(VMError::Internal(Overflow))`, which `LEVM::execute_block` (`crates/vm/backends/levm/mod.rs:12042-12056`) propagates via `?` to **reject the block**. This governs:
  - **CALL & top-level transfer**: `default_hook::transfer_value` (`hooks/default_hook.rs:956`), `VM::transfer` (`gen_db.rs:2518-2530`, called from `opcode_handlers/system.rs:1779,1946,1972`). Because `transfer` calls `decrease_account_balance` before `increase_account_balance` (and `deduct_caller` precedes `transfer_value`), self-transfer does not overflow.
  - **CREATE / CREATE2**: `handle_create_transaction` (`execution_handlers.rs:195`) and `generic_create` (`opcode_handlers/system.rs:1381-1437`, which bumps deployer nonce before `create_would_collide`, then calls `self.transfer`).
  - **SELFDESTRUCT**: `OpSelfDestructHandler` (`opcode_handlers/system.rs:1123-1130`) uses `vm.transfer(to, beneficiary, balance)?` at Cancun+, so `to != beneficiary` returns `InternalError::Overflow`, while `to == beneficiary` subtracts before adding (no overflow at Prague/Osaka; note that the pre-Cancun branch at line `1155` calls `increase_account_balance` before zeroing `to`, so pre-Cancun self-destruct with `balance >= 2^255` would also error).
  - **Coinbase fee & gas refund**: `hooks/default_hook.rs:477` (`refund_sender`) and `hooks/default_hook.rs:541` (`pay_coinbase_fee`) call `vm.increase_account_balance(...)`.
- **Withdrawals (process panic)**: `LEVM::process_withdrawals` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19221-19255`) bypasses `increase_account_balance` and writes directly (line `19245`):
  ```rust
  account.info.balance += increment.into(); // backends/levm/mod.rs:19245
  ```
  `ethrex_common::U256` re-exports `ethereum_types::U256` (`crates/common/common.rs:5`, `ethereum-types` 0.15.1 / `uint` 0.10.0), whose `Add`/`AddAssign` unconditionally panics (`panic!("arithmetic operation overflow")`) on overflow even in `--release` builds — violating EIP-4895 (*"MUST not fail"*) and crashing the client rather than returning a typed `EvmError`.

### nethermind

All balance additions route through `StateProvider.SetNewBalance` (`vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:283-347`) or `GuestWorldState.SetNewBalance` (`Nethermind.State/GuestWorldState.cs:463-493`):

```csharp
UInt256 newBalance = isSubtracting ? account.Balance - balanceChange : account.Balance + balanceChange; // StateProvider.cs:331
```

Nethermind uses `Nethermind.Numerics.Int256` 1.15.0 (`Directory.Packages.props:83`) with `<CheckForOverflowUnderflow>` unset (default unchecked); `UInt256`'s `operator +` wraps silently mod `2^256` (corroborated directly by `GuestDispatchDifferentialTests.cs:94-114`, where `UInt256.MaxValue + (increment + 2) * iterations` models EVM wrapping `ADD`, and by Nethermind's explicit `UInt256.AddOverflow(...)` calls wherever overflow must be detected, e.g., `TransactionProcessor.cs:1311,1322,1339`).

- **CALL & top-level transfer**: EOA fast paths (`EvmInstructions.Call.cs:322-331`, `TransactionProcessor.cs:600-618`) skip `caller == target`; full call frames subtract first (`EvmInstructions.Call.cs:735`) then credit in `InitializeFrameCore` (`VirtualMachine.ExecutionHandlers.cs:82`). Distinct accounts wrap mod `2^256`; self-transfer is a safe no-op.
- **CREATE / CREATE2**: `EvmInstructions.Create.cs:360` subtracts from creator (after bumping creator nonce and checking collision), and `InitializeFrameCore` (`VirtualMachine.ExecutionHandlers.cs:82`) credits the target — wraps mod `2^256`.
- **SELFDESTRUCT**: `EvmInstructions.ControlFlow.cs:538-556` guards `else if (!inheritor.Equals(executingAccount))` before `state.AddToBalance(inheritor, result, spec)` (line `544`) — wraps mod `2^256` for distinct beneficiaries; skips self-beneficiary.
- **Withdrawals**: `WithdrawalProcessor.ProcessWithdrawals` (`Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:42`) calls `_stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address, withdrawal.AmountInWei, spec)` — wraps mod `2^256`.
- **Coinbase fee & gas refund**: `TransactionProcessor.PayFees` (`TransactionProcessor.cs:2001`) and `PayRefund` (`TransactionProcessor.cs:2173`) call `WorldState.AddToBalance*` — both wrap mod `2^256`.

## Cross-reference table

| Surface (`B + V >= 2^256`, Prague/Osaka) | `geth` | `erigon` | `nethermind` | `evm2` (`reth`) | `besu` | `ethrex` | Split |
|---|---|---|---|---|---|---|---|
| **S1. `CALL` / tx value transfer (`from != to`)** | Wrap mod `2^256` (`state_object.go:494`) | Wrap mod `2^256` (`transaction_state.go:1071`) | Wrap mod `2^256` (`StateProvider.cs:331`) | **Saturate `2^256-1`** (`state/mod.rs:784`) | **Reject block** (`ArithmeticException`, `MutableAccount.java:53`) | **Reject block** (`InternalError::Overflow`, `gen_db.rs:2473`) | **3-vs-1-vs-2** |
| **S2. `CREATE` / `CREATE2` onto pre-funded target** | Wrap mod `2^256` (`evm.go:624`) | Wrap mod `2^256` (`evm.go:791`) | Wrap mod `2^256` (`ExecutionHandlers.cs:82`) | Wrap mod `2^256` (`state/mod.rs:822`) | **Reject block** (`ContractCreationProcessor.java:162`) | **Reject block** (`system.rs:1437`, `execution_handlers.rs:195`) | **4-vs-2** |
| **S3. `SELFDESTRUCT` (`self != beneficiary`, EIP-6780)** | Wrap mod `2^256` (`instructions.go:946,962`) | Wrap mod `2^256` (`instructions.go:1537`) | Wrap mod `2^256` (`ControlFlow.cs:544`) | **Saturate `2^256-1`** (`evm/mod.rs:2272` → `state/mod.rs:784`) | **Reject block** (`SelfDestructOperation.java:130`) | **Reject block** (`system.rs:1129`) | **3-vs-1-vs-2** |
| **S4. EIP-4895 Withdrawals** | Wrap mod `2^256` (`state_processor.go:264`) | Wrap mod `2^256` (`merge.go:192`) | Wrap mod `2^256` (`WithdrawalProcessor.cs:42`) | **Saturate `2^256-1`** (`execution.rs:599`) | **Reject block** (`WithdrawalsProcessor.java:36`) | **Process panic** (`backends/levm/mod.rs:19245`, `U256 +=`) | **3-vs-1-vs-1-vs-1 (4-way)** |
| **S5. EIP-1559 Coinbase priority fee** | Wrap mod `2^256` (`state_transition.go:809`) | Wrap mod `2^256` (`txn_executor.go:863`) | Wrap mod `2^256` (`TransactionProcessor.cs:2001`) | Wrap mod `2^256` (`ethereum/mod.rs:821` → `account.rs:576`) | **Reject block** (`TopLevelTransactionSupport.java:186`) | **Reject block** (`default_hook.rs:541`) | **4-vs-2** |
| **S6. Sender gas refund (credited to `2^256-1` mid-tx)** | Wrap mod `2^256` (`state_transition.go:1127`) | Wrap mod `2^256` (`txn_executor.go:892`) | Wrap mod `2^256` (`TransactionProcessor.cs:2173`) | Wrap mod `2^256` (`ethereum/mod.rs:812` → `account.rs:576`) | **Reject block** (`MainnetTransactionProcessor.java:581`) | **Reject block** (`default_hook.rs:477`) | **4-vs-2** |
| **S7. Self-transfer (`CALL`), self-`SELFDESTRUCT` (EIP-6780), self-`CREATE`** | No overflow (agree) | No overflow (agree) | No overflow (agree) | No overflow (agree) | No overflow (agree) | No overflow at Prague/Osaka (agree) | **6-of-6 agree** |

## Empirical tests

### Live probe (`geth`)

Verification probe: [check_balance_overflow.go](probe/check_balance_overflow.go) (executed live against `vendor/go-ethereum` at `v1.17.11-40-gd8087aba2` under Prague/Osaka rules; the other five clients are source-code-verified pending multi-client differential execution):

```text
$ cd vendor/go-ethereum && go run ../../items/188/probe/check_balance_overflow.go
Item #188 geth balance-overflow probe (Prague/Osaka)
  sender    = 0x65D08a056c17Ae13370565B04cF77D2AfA1cB9FA
  recipient = 0x000000000000000000000000000000000000bEEF

=== C1a: CALL transfer onto 2^256 - 1 recipient (value = 5) ===
  PASS  tx succeeded without error
  PASS  recipient.balance wrapped mod 2^256 to 4
  PASS  recipient exists after wrap to 4
  info: recipient.balance = 4 (exists=true)

=== C1b: CALL transfer wrap-to-zero + EIP-161 deletion (value = 1) ===
  PASS  tx succeeded without error
  PASS  recipient.balance wrapped mod 2^256 to 0
  PASS  recipient deleted by EIP-161 on Finalise (exists == false)
  info: recipient.balance = 0 (exists=false)

=== C2a: CREATE onto pre-funded 2^256 - 1 target (value = 7) ===
  PASS  tx succeeded without error
  PASS  created.balance wrapped mod 2^256 to 6
  PASS  created.nonce == 1 (contract created)
  info: created=0xb73B9a5CBeCD63D4f260A13314Ec4e059cA7F5f0 balance=6 nonce=1 exists=true

=== C2b: CREATE wrap-to-zero (value = 1) — survives EIP-161 via nonce=1 ===
  PASS  tx succeeded without error
  PASS  created.balance wrapped mod 2^256 to 0
  PASS  created exists with nonce == 1
  info: created=0xb73B9a5CBeCD63D4f260A13314Ec4e059cA7F5f0 balance=0 nonce=1 exists=true

=== C3a: SELFDESTRUCT (EIP-6780) onto 2^256 - 1 beneficiary (bal = 10) ===
  PASS  tx succeeded without error
  PASS  beneficiary.balance wrapped mod 2^256 to 9
  PASS  contract.balance swept to 0 (and contract preserved under EIP-6780)
  info: beneficiary.balance=9 contract.balance=0 contract.exists=true

=== C3b: SELFDESTRUCT wrap-to-zero + EIP-161 deletion (bal = 1) ===
  PASS  tx succeeded without error
  PASS  beneficiary.balance wrapped mod 2^256 to 0
  PASS  beneficiary deleted by EIP-161 (exists == false)
  info: beneficiary.balance=0 exists=false

=== C4: EIP-4895 Withdrawal onto 2^256 - 1 recipient (1 Gwei) ===
  PASS  withdrawal wrapped recipient.balance mod 2^256 to 999999999
  info: recipient.balance = 999999999 (expected 999999999)

=== C5a: Coinbase priority fee overflow (tip=1, gasUsed=21000) ===
  PASS  tx succeeded without error
  PASS  coinbase.balance wrapped mod 2^256 to 20999
  info: coinbase.balance = 20999 (gasUsed=21000)

=== C5b: Sender gas refund overflow (sender reaches 2^256-1 mid-tx) ===
  PASS  tx succeeded without error
  PASS  sender.balance wrapped mod 2^256 to 591975
  info: gasUsed=26003 refundWei=591976 sender.balance=591975

=== C6: Self-transfer (CALL self, value=2^256-1) & SELFDESTRUCT(self) ===
  PASS  self-CALL (value=2^256-1) succeeded without overflow
  PASS  self-SELFDESTRUCT (EIP-6780, bal=2^256-1) succeeded without overflow
  info: selfCaller.balance == 2^256-1: true, selfDestruct.balance == 2^256-1: true

Done. Checks: 25  Failures: 0
```

### Fuzzing vectors

All vectors assume Prague/Osaka rules, `baseFee = 7`, `chainId = 1`, `coinbase = 0x...c01b`, and `sender` (`0x65D08a056c17Ae13370565B04cF77D2AfA1cB9FA`, `nonce = 0`).

#### F1: `CALL` value transfer overflow + EIP-161 wrap-to-zero cascade

- **Pre-state**: `sender` has `balance = 10^18`, `nonce = 0`; `recipient = 0x...beef` has `balance = 2^256 - 1`, `nonce = 0`, `code = 0x`.
- **Trigger**: Type-2 tx from `sender` to `recipient`, `gasLimit = 21000`, `maxFeePerGas = 8`, `maxPriorityFeePerGas = 1`, `value = 1` (variant F1a: `value = 5`).
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`: tx succeeds; `recipient.balance` wraps to `0` and EIP-161 deletes `recipient` (F1a: `recipient.balance = 4`, account exists).
  - `reth` (`evm2`): tx succeeds; `recipient.balance` saturates at `2^256 - 1`, account survives (same for F1a).
  - `besu`: `ArithmeticException` in `MutableAccount.incrementBalance` → tx `INTERNAL_ERROR` → block rejected.
  - `ethrex`: `InternalError::Overflow` in `increase_account_balance` → tx/block rejected.
- **Divergence claim**: **3-way state-root / block-validity split** (wrapping + EIP-161 deletion vs saturating at `2^256 - 1` vs block rejection).

#### F2: `CREATE` onto pre-funded `U256::MAX` target

- **Pre-state**: `sender` has `balance = 10^18`; `factory = 0x...fac1` has `balance = 100`, `nonce = 1`, `code = 0x600060006007f05000` (`PUSH1 0; PUSH1 0; PUSH1 7; CREATE; POP; STOP`); `created = CreateAddress(factory, 1) = 0xb73B9a5CBeCD63D4f260A13314Ec4e059cA7F5f0` has `balance = 2^256 - 1`, `nonce = 0`, `code = 0x`.
- **Trigger**: Type-2 tx from `sender` to `factory`, `gasLimit = 200000`, `value = 0`, `maxFeePerGas = 8`, `maxPriorityFeePerGas = 1`.
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`, **`reth` (`evm2`)**: tx succeeds; `created` exists with `nonce = 1`, `balance = 6` (4-of-6 wrap mod `2^256`, because `evm2::State::create_account` uses `wrapping_add`).
  - `besu`, `ethrex`: block rejected (`ArithmeticException` / `InternalError::Overflow`).
- **Divergence claim**: **4-vs-2 block-validity split**, also exposing `evm2`'s internal asymmetry (`wrapping_add` in `create_account` vs `saturating_add` in `transfer`).

#### F3: `SELFDESTRUCT` (EIP-6780) onto `U256::MAX` beneficiary

- **Pre-state**: `sender` has `balance = 10^18`; `sd = 0x...5d01` has `balance = 10`, `nonce = 1`, `code = 0x73000000000000000000000000000000000000beef ff` (`PUSH20 0x...beef; SELFDESTRUCT`); `recipient = 0x...beef` has `balance = 2^256 - 1`, `nonce = 0`, `code = 0x`.
- **Trigger**: Type-2 tx from `sender` to `sd`, `gasLimit = 100000`, `value = 0`, `maxFeePerGas = 8`, `maxPriorityFeePerGas = 1`.
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`: tx succeeds; `sd.balance = 0`, `recipient.balance = 9` (for `sd.balance = 1`, `recipient` wraps to `0` and is deleted by EIP-161).
  - `reth` (`evm2`): tx succeeds; `sd.balance = 0`, `recipient.balance = 2^256 - 1` (saturated via `state.transfer`).
  - `besu`, `ethrex`: block rejected (`ArithmeticException` / `InternalError::Overflow`).
- **Divergence claim**: **3-way state-root / block-validity split** (wrapping vs saturating vs block rejection).

#### F4: EIP-4895 withdrawal onto `U256::MAX` recipient

- **Pre-state**: `recipient = 0x...beef` has `balance = 2^256 - 1`, `nonce = 0`, `code = 0x`.
- **Trigger**: Post-Shanghai block containing 0 transactions and 1 withdrawal `[index=0, validator=0, address=0x...beef, amount=1]` (`1 Gwei = 10^9 wei`).
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`: block valid; `recipient.balance = 999_999_999`.
  - `reth` (`evm2`): block valid; `recipient.balance = 2^256 - 1` (saturated; state update elided since `original == current`).
  - `besu`: `WithdrawalsProcessor` throws `ArithmeticException` → caught by `AbstractBlockProcessor` → block rejected.
  - `ethrex`: `account.info.balance += increment.into()` **panics** the thread/process in release builds (`ethereum_types::U256`).
- **Divergence claim**: **4-way split** across state root (`999_999_999` vs `2^256 - 1`), block rejection (`besu`), and client crash (`ethrex`).

#### F5: Coinbase priority fee overflow

- **Pre-state**: `sender` has `balance = 10^18`; `coinbase = 0x...c01b` has `balance = 2^256 - 1`, `nonce = 0`, `code = 0x`.
- **Trigger**: Type-2 tx from `sender` to `0x...beef`, `gasLimit = 21000`, `value = 0`, `maxFeePerGas = 8`, `maxPriorityFeePerGas = 1` (`effectiveTip = 1`, `fee = 21000` wei).
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`, `reth` (`evm2`): tx succeeds; `coinbase.balance = 20999` (`evm2` calls `AccountHandle::add_balance` → `wrapping_add`).
  - `besu`, `ethrex`: block rejected (`ArithmeticException` / `InternalError::Overflow`).
- **Divergence claim**: **4-vs-2 block-validity split**.

#### F6: Sender gas refund overflow (mid-tx credit to `U256::MAX`)

- **Pre-state**: `sender` has `balance = 800_000`, `nonce = 0`; `sd = 0x...5d01` has `balance = 2^256 - 1`, `nonce = 1`, `code = PUSH20 <sender>; SELFDESTRUCT`.
- **Trigger**: Type-2 tx from `sender` to `sd`, `gasLimit = 100000`, `value = 0`, `maxFeePerGas = 8`, `maxPriorityFeePerGas = 1`. Upfront deduction leaves `sender.balance = 0`; `SELFDESTRUCT` credits `sender` to `2^256 - 1`; leftover gas `(100000 - 26003) * 8 = 591_976` wei is refunded to `sender`.
- **Per-client expected outcome**:
  - `geth`, `erigon`, `nethermind`, `reth` (`evm2`): tx succeeds; `sender.balance = 591_975`.
  - `besu`, `ethrex`: block rejected (`ArithmeticException` / `InternalError::Overflow`).
- **Divergence claim**: **4-vs-2 block-validity split**.

## Conclusion

Source-code review across all six execution clients confirms a **multi-way `U256` balance-addition overflow divergence** (`impact: synthetic-state`, `splits: [besu, ethrex, reth]`):

1. `geth`, `erigon`, and `nethermind` consistently wrap balance additions mod `2^256` across all six credit surfaces (verified live on `geth` via `check_balance_overflow.go`, 25/25 checks passing, including EIP-161 wrap-to-zero deletion).
2. `reth` (`evm2`) splits internally: saturating at `2^256 - 1` on `CALL`, `SELFDESTRUCT`, and withdrawals, while wrapping mod `2^256` on `CREATE`/`CREATE2`, coinbase priority fees, and sender gas refunds.
3. `besu` rejects the transaction/block via uncaught `ArithmeticException` (`Wei.addExact`) on every surface.
4. `ethrex` rejects the block via `InternalError::Overflow` on EVM/transaction credits and **panics** in `process_withdrawals` via `ethereum_types::U256::add_assign`.

No mainnet split is reachable because total ETH supply (~2^86.6 wei) cannot approach `2^256` without a synthetic genesis or crafted state, though both `besu` and `ethrex` violate EIP-4895's *"MUST not fail"* requirement on withdrawal credits, and `evm2`'s own `saturating_add` vs `wrapping_add` inconsistency is an internal bug worth normalizing. Status remains `source-code-reviewed` until vectors `F1`–`F6` are executed differentially across all six client binaries.
