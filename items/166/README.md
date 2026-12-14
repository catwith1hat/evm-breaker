---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [160, 164]
eips: [EIP-1559, EIP-7928]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 166: EIP-7928 coinbase zero-reward inclusion in BAL

## Summary

**2026-12-13 re-audit verdict: Spec clarified/flipped — all 6 clients now align (`impact: none`, `status: source-code-reviewed`).**

Between the initial May 2026 audit and the EIP-7928 `Last Call` specification (`vendor/EIPs/EIPS/eip-7928.md`, `last-call-deadline: 2026-11-01`), EIP-7928 explicitly resolved the ambiguity around zero-priority-fee transactions and coinbase BAL inclusion.

**Updated normative EIP-7928 specification** (`vendor/EIPs/EIPS/eip-7928.md:242, 261`):

> **Balance (`balance_changes`):** A zero priority fee MUST NOT trigger a balance change in the block access list. Transaction fee accounting still accesses the fee recipient when the priority fee is zero, so the fee recipient MUST be included in every block containing at least one transaction, with a `balance_changes` entry only at indices where its balance changed. A block without transactions MUST NOT, by itself, cause the fee recipient to be included.

> **COINBASE / Fee Recipient:** The COINBASE address follows the same inclusion rules as any other account. It is included when accessed (e.g., during transaction fee accounting) and excluded when not accessed (e.g., empty blocks with no relevant withdrawals).

**Historical May 2026 context:** In May 2026, an earlier draft of EIP-7928 §"Edge Cases" stated:

> A zero-value block reward MUST NOT trigger a balance change in the block access list and MUST NOT, by itself, cause the recipient address to be included. The recipient MUST still be included if it is accessed for other reasons (e.g., transaction fee accounting).

The May 2026 audit read that wording as forbidding coinbase inclusion on a zero-priority-fee user transaction, flagging `splits: [geth, besu, reth]` (`impact: mainnet-glamsterdam`) while treating `erigon` as spec-aligned, `ethrex` as partially aligned via a `gas_price != 0` heuristic, and `nethermind` as unclear.

**2026-12-13 re-audit on the updated spec and pins:** The updated EIP-7928 text explicitly confirms the opposite rule for user transactions: **every block containing at least one user transaction MUST include the coinbase in `AccountChanges`** (even when `priority_fee == 0` or `gas_price == 0`), with **no `balance_changes` entry** at zero-tip indices, while **empty blocks / system calls MUST NOT include coinbase** unless accessed for another reason (e.g., withdrawals). Source review across all six clients on the 2026-12-13 pins — including `reth`'s migration from `revm` to `alloy-rs/evm2` v1.0.0, `erigon`'s explicit `MarkAddressAccess(coinbase, false)` in `Prepare`, `ethrex`'s replacement of the `gas_price != 0` heuristic with `!is_system_call`, and a full source read of `nethermind` — confirms **6-of-6 alignment** with the canonical EIP-7928 specification.

## Question

For a block whose execution does not access the coinbase address in any other way (no value-transfer to coinbase via tx; no `BALANCE`/`CALL`/etc. targeting coinbase; no withdrawal to coinbase):

1. On an **empty block** (0 user transactions, with pre/post system contract calls and no withdrawals to coinbase), does each client omit coinbase from the BAL?
2. On a block with a **single user transaction with `priority_fee_per_gas = 0`** (`max_fee_per_gas = base_fee`, `max_priority_fee_per_gas = 0`), does each client include coinbase in `AccountChanges` with an **empty** `balance_changes` list?
3. On a **zero-base-fee, zero-gas-price user transaction** (`gas_price = 0`, `base_fee = 0`, possible on custom chains / fixtures), does each client still distinguish it from a system call and include coinbase in `AccountChanges` with empty `balance_changes`?
4. On a **mixed block** (one zero-priority-fee tx + one positive-priority-fee tx), does each client include coinbase once in `AccountChanges` with a `balance_changes` entry **only** at the paid tx index?
5. When `coinbase == SYSTEM_ADDRESS` (`0xfffffffffffffffffffffffffffffffffffffffe`) on a block with a zero-priority-fee user tx, does each client keep coinbase in the BAL (since system-call `SYSTEM_ADDRESS` filtering applies only to system calls)?

## Hypotheses

- **H1 (Historical May 2026 — superseded by Oct/Nov 2026 EIP-7928 clarification).** Under the earlier draft interpretation, coinbase was expected to be *excluded* on zero-priority-fee user transactions, creating a split between `{geth, besu, revm/reth}` and `{erigon, ethrex}`.
- **H2 (2026-12-13 — Current EIP-7928 Last Call rule).** Per `vendor/EIPs/EIPS/eip-7928.md:242, 261`, every client MUST:
  - **Exclude** coinbase on empty blocks (and system contract calls) unless otherwise accessed (e.g., withdrawal).
  - **Include** coinbase in `AccountChanges` (with empty `balance_changes`) on every block with at least one user transaction, even when `priority_fee == 0` or `gas_price == 0`.
  - Emit a `balance_changes` entry **only** at `block_access_index` values where coinbase's post-tx balance differs from its pre-tx balance.
- **H3 (Residual divergence risk checked in 2026-12-13 re-audit).** Could any client still diverge on edge cases:
  - `erigon` skipping coinbase on `tipAmount == 0` (especially in its parallel `ApplyMessageNoFeeBurnOrTip` / `calcFees` path)?
  - `ethrex` failing on `gas_price == 0` user transactions due to its May 2026 `!gas_price.is_zero()` heuristic?
  - `nethermind` (unreviewed in May 2026) omitting absent coinbase when `fees == 0`, or touching coinbase on empty blocks / system calls?
  - `geth`, `besu`, or `evm2` leaking coinbase into empty-block BALs via block-reward finalization or system calls?

## Findings

### geth

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit flagged geth as spec-violating under the pre-clarification reading because `core/state_transition.go:719-727` had an explicit `st.state.GetBalance(st.evm.Context.Coinbase)` with a `TODO` comment.)*

On `v1.17.11-40-gd8087aba2`, the explicit `GetBalance` + `TODO` comment has been removed; coinbase is touched unconditionally during user-transaction fee settlement via `AddBalance`:

`vendor/go-ethereum/core/state_transition.go:792-810`:

```go
	// Pay the effective transaction fee to the specific coinbase
	effectiveTip := msg.GasPrice
	if rules.IsLondon {
		baseFee, overflow := uint256.FromBig(st.evm.Context.BaseFee)
		if overflow {
			return nil, fmt.Errorf("invalid baseFee: %v", st.evm.Context.BaseFee)
		}
		effectiveTip = new(uint256.Int).Sub(msg.GasPrice, baseFee)
	}
	if st.evm.Config.NoBaseFee && msg.GasFeeCap.Sign() == 0 && msg.GasTipCap.Sign() == 0 {
		// Zero the tip when NoBaseFee is set and the fee fields are 0. This avoids
		// a negative effectiveTip when simulating calls, while the coinbase is
		// still accessed like in a real block.
		effectiveTip = new(uint256.Int)
	}
	fee := new(uint256.Int).SetUint64(gasUsed)
	fee.Mul(fee, effectiveTip)
	st.state.AddBalance(st.evm.Context.Coinbase, fee, tracing.BalanceIncreaseRewardTransactionFee)
```

Tracing `AddBalance` when `fee == 0`:

- `vendor/go-ethereum/core/state/statedb.go:460-466` calls `s.getOrNewStateObject(addr)` → `s.getStateObject(addr)` (`statedb.go:656-660`), which unconditionally records `s.stateAccessList.AccountRead(addr)` whenever `s.stateAccessList != nil` (i.e., Amsterdam+). This holds for both `priority_fee == 0` and `gas_price == 0`, regardless of whether coinbase exists or equals `SYSTEM_ADDRESS`.
- `vendor/go-ethereum/core/state/state_object.go:485-495`: `stateObject.AddBalance` checks `if amount.IsZero()`: it touches an empty object for EIP-161 clearing and returns without calling `SetBalance`, so no balance mutation is recorded.
- `vendor/go-ethereum/core/state/statedb.go:877-906`: `recordAccessListChanges` only calls `s.stateAccessList.BalanceChange(s.blockAccessIndex, addr, balance)` when `state.balanceSet && balance.Cmp(state.balance) != 0`, so zero-tip and round-trip balance changes emit no `balance_changes` entry.
- **Empty blocks & system calls:** `PreExecution` (`core/state_processor.go:174-195`), `ProcessBeaconBlockRoot` (`state_processor.go:399-431`), `ProcessParentBlockHash` (`state_processor.go:435-467`), and `PostExecution` (`state_processor.go:200-270`) invoke `evm.Call` / `AddBalance(w.Address, ...)` directly without calling `stateTransition.execute()`. `Beacon.Finalize` (`vendor/go-ethereum/consensus/beacon/consensus.go:343-347`) is a no-op on PoS headers (`if !beacon.IsPoSHeader(header)`). Directly pinned by unit test `TestBALEmptyBlockExcludesCoinbase` (`vendor/go-ethereum/core/eip7928_test.go:371-380`).

### besu

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit flagged besu as spec-violating under the pre-clarification reading at `MainnetTransactionProcessor.java:567-572`, and mistakenly noted empty-block inclusion in the May 2026 table.)*

On `main-rel-v26.12.0-1-g2e4ba6ee8a`, transaction fee crediting was factored into `TopLevelTransactionSupport.creditCoinbase`, invoked unconditionally at the end of every user transaction (`MainnetTransactionProcessor.java:635-641`):

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/TopLevelTransactionSupport.java:175-188`:

```java
  static void creditCoinbase(
      final WorldUpdater worldUpdater,
      final Address miningBeneficiary,
      final Wei coinbaseWeiDelta,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    final MutableAccount coinbase = worldUpdater.getOrCreate(miningBeneficiary);
    if (accessLocationTracker.isPresent()) {
      accessLocationTracker.get().addTouchedAccount(miningBeneficiary);
    }

    if (!coinbaseWeiDelta.isZero()) {
      coinbase.incrementBalance(coinbaseWeiDelta);
    }
  }
```

- **Zero-priority-fee & zero-gas-price user txs:** `creditCoinbase` runs unconditionally (even after revert/halt), adding `miningBeneficiary` to `accessLocationTracker` (`touchedAccounts`) while skipping `incrementBalance` when `coinbaseWeiDelta.isZero()`. After `worldState.clearAccountsThatAreEmpty()` (`MainnetTransactionProcessor.java:669-671`), `AccessLocationTracker.createPartialBlockAccessView` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/block/access/list/AccessLocationTracker.java:121-185`) emits an `AccountChanges` entry for `miningBeneficiary` and sets `withPostBalance` only when `newBalance` differs from pre-tx balance (`!newBalance.equals(wrappedAccount.getBalance())` / `!newBalance.isZero()`).
- **Empty blocks & system calls:** Since Paris (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetProtocolSpecs.java:688`), Besu wires `BlockRewardProcessor.NO_REWARDS` (`NoBlockRewardProcessor.java:32-45`), whose `rewardBeneficiaries` is a pure no-op returning `true` without touching `worldState` or `tracker` (and `MainnetBlockRewardProcessor.java:54-59` now asserts `!blockReward.isZero()` so zero block rewards can never touch coinbase). System contract calls run through `SystemCallProcessor` (`SystemCallProcessor.java:155-209`), which invokes the message processor directly and never calls `creditCoinbase`. Empty blocks therefore exclude coinbase.

### erigon

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit believed erigon skipped coinbase access when `tipAmount == 0` in `txn_executor.go:712-727` and considered that aligned with the older spec reading.)*

On `v3.8.3-1605-gdc2e58c41e`, Erigon explicitly records coinbase as a non-revertable BAL access in `TransactionState.Prepare()` for every user transaction (Shanghai+), covering both serial and parallel execution:

`vendor/erigon/execution/state/transaction_state.go:2491-2496`:

```go
	// EIP-7928 records the EIP-3651 coinbase access even without a priority fee.
	// The coinbase is the block's fee recipient, a real (non-revertable) access,
	// so the system address is kept in the BAL when it is itself the coinbase.
	if rules.IsShanghai {
		ts.MarkAddressAccess(coinbase, false)
	}
```

- **Serial execution path:** `TxnExecutor.Execute` calls `st.state.Prepare(...)` (`vendor/erigon/execution/protocol/txn_executor.go:528`; mirrored for frame txs at `frame_transaction.go:106`), then `st.payCoinbase(st.txnGasUsed)` (`txn_executor.go:660, 851-864`). When `tipAmount == 0`, `st.state.AddBalance` (`transaction_state.go:1046-1051`) delegates to `TouchAccount(addr)` (`transaction_state.go:1078-1117`), performing EIP-161 empty-account cleanup without modifying a non-empty balance.
- **Parallel execution path:** Workers invoke `ApplyMessageNoFeeBurnOrTip` (`vendor/erigon/execution/exec/txtask.go:548-554`, setting `noFeeBurnAndTip = true`), which still runs `st.state.Prepare(...)` before execution so `result.TxIn.access` carries `coinbase` (`revertable: false`, surviving frame reverts). During finalization, `execResult.calcFees` (`vendor/erigon/execution/stagedsync/exec3_parallel.go:1941-2256`, specifically `emitCoinbase` at line 2094) skips emitting a `BalancePath` write when `FeeTipped == 0` (unless `cbOverride` or EIP-161 empty removal applies), while `result.TxIn.access` guarantees coinbase appears in the BAL.
- **BAL assembly & `ZeroAddress` / `SYSTEM_ADDRESS`:** `BlockAccessListBuilder.Add` (`vendor/erigon/execution/state/versionedio.go:2839-2844`) calls `ensureAccountState(ac, addr)` for every non-nil address in `rs.access` (in `execution/types/accounts/key_types.go:32-33, 65-66`, `ZeroAddress` is interned and distinct from `NilAddress`, so `0x00…00` is not dropped), and `applyWriteBalance` (`versionedio.go:3111-3140`) suppresses zero-delta and pre-block-equal balance writes. The `coinbase == SYSTEM_ADDRESS` case is explicitly unit-tested by `TestPrepareRecordsSystemCoinbaseInBlockAccessList` (`vendor/erigon/execution/state/versionedio_test.go:163-167`).
- **Empty blocks & system calls:** `sysCallContract` (`vendor/erigon/execution/protocol/block_exec.go:273-323`) calls `evm.Call` directly without `Prepare`, and `Merge.CalculateRewards` (`vendor/erigon/execution/protocol/rules/merge/merge.go:148-155`) returns `[]rules.Reward{}` on PoS headers, so empty blocks exclude coinbase.

### evm2

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit reviewed `vendor/revm/crates/handler/src/post_execution.rs:160-186` and flagged revm/reth as spec-violating under the pre-clarification reading because `load_account_mut(block.beneficiary()).incr_balance(0)` added coinbase to `EvmState` and emitted an empty `BalWrites` entry via item #164's mechanism.)*

Reth has replaced `revm` with `alloy-rs/evm2` (`v1.0.0`). In `evm2`, gas settlement for all Ethereum transaction types runs `default_settle_gas` (`vendor/evm2/crates/evm2/src/evm/handler.rs:57`):

`vendor/evm2/crates/evm2/src/ethereum/mod.rs:800-824`:

```rust
pub fn default_settle_gas<'a, T: EvmTypes>(
    host: &mut Evm<'a, T>,
    settlement: GasSettlement<T>,
) -> HandlerResult<TxResult<T>> {
    let caller = settlement.caller;
    let gas_price = settlement.gas_price;
    let gas_limit = settlement.gas_limit;
    let result = finalize_gas(host, settlement)?;
    if host.feature(EvmFeatures::FEE_CHARGE) {
        let gas_used = result.tx_gas_used();
        let gas_remaining = gas_limit.saturating_sub(gas_used);
        let caller_refund = U256::from(gas_remaining) * gas_price;
        host.state.account(&caller)?.add_balance(caller_refund);
        // The base fee is burned from London on, independent of `BASE_FEE_CHECK`.
        let beneficiary_gas_price = if host.spec_id().enables(SpecId::LONDON) {
            gas_price.saturating_sub(host.block.basefee)
        } else {
            gas_price
        };
        let beneficiary = host.block.beneficiary;
        let beneficiary_reward = U256::from(gas_used) * beneficiary_gas_price;
        host.state.account(&beneficiary)?.add_balance(beneficiary_reward);
    }
    Ok(result)
}
```

- **Zero-priority-fee & zero-gas-price user txs:** `host.state.account(&beneficiary)?` loads `beneficiary` into the transaction overlay (`self.accounts`). `AccountHandle::add_balance` (`vendor/evm2/crates/evm2/src/evm/state/account.rs:571-578`) checks `if delta.is_zero()` and calls `self.touch()` without altering balance (participating in EIP-161 dead-account cleanup in `State::finalize_transaction`, `crates/evm2/src/evm/state/mod.rs:960-977`). On commit into `BalContext` (`crates/evm2/src/evm/bal/bal_context.rs:172-187`), `AccountChanges::visit` (`crates/evm2/src/evm/state/stream.rs:96-106`) routes unchanged accounts to `BalWriter::account_read` (`crates/evm2/src/evm/bal/list.rs:149-156`, calling `self.bal.accounts.entry(address).or_default()`) and changed accounts (e.g., EIP-161 deletion of an existing empty account) to `BalWriter::account` → `AccountInfoBal::update` (`crates/evm2/src/evm/bal/account.rs:220-236`) → `BalChanges::update_with_key` (`crates/evm2/src/evm/bal/changes.rs:268`), which skips recording a `BalanceChange` whenever `original.balance == present.balance`. Coinbase therefore appears in the BAL with no `balance_changes` entry.
- **Empty blocks & system calls:** `Evm::system_call` / `execute_system_call` (`vendor/evm2/crates/evm2/src/evm/system.rs:124-200`, unit-tested at `269-308`) explicitly bypasses fee charging and beneficiary touch. In block post-execution (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:335-348` → `execution.rs:541-627`), `base_block_reward` returns `None` whenever `is_paris_active_at_block`, so `post_block_balance_state_changes` never inserts `block_beneficiary` into `balance_increments`. Empty blocks exclude coinbase.

### ethrex

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit noted `hooks/default_hook.rs:341-367` used an imprecise `!vm.env.gas_price.is_zero()` heuristic to separate user transactions from system calls, which would misclassify a user tx with `gas_price == 0` on a zero-base-fee chain.)*

On `v33.0.0-149-g7d85e3fe8`, ethrex replaced the `gas_price != 0` heuristic with an explicit `!vm.env.is_system_call` check in `pay_coinbase`:

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:507-554`:

```rust
pub fn pay_coinbase(vm: &mut VM<'_>, gas_to_pay: u64) -> Result<(), VMError> {
    let priority_fee_per_gas = if vm.validate_base_fee {
        vm.env
            .gas_price
            .checked_sub(vm.env.base_fee_per_gas)
            .ok_or(InternalError::Underflow)?
    } else {
        vm.env.gas_price.saturating_sub(vm.env.base_fee_per_gas)
    };

    let coinbase_fee = checked_mul_small(U256::from(gas_to_pay), priority_fee_per_gas)
        .ok_or(InternalError::Overflow)?;

    // Per EIP-7928: Coinbase must appear in BAL when there's a user transaction,
    // even if the priority fee is zero. The spec reads the coinbase for every user
    // transaction, including one with gas price zero on a zero-base-fee chain; only
    // system contract calls leave it untouched.
    if !vm.env.is_system_call
        && let Some(recorder) = vm.db.bal_recorder.as_mut()
    {
        recorder.record_touched_address(vm.env.coinbase);
    }

    // The fee is a credit whatever the coinbase holds, so it is not a read of the transaction
    // (see `GeneralizedDatabase::tx_reads`).
    let paused = std::mem::replace(&mut vm.db.reads_paused, true);
    let result = pay_coinbase_fee(vm, coinbase_fee);
    vm.db.reads_paused = paused;
    result
}

fn pay_coinbase_fee(vm: &mut VM<'_>, coinbase_fee: U256) -> Result<(), VMError> {
    // Only pay coinbase if there's actually a fee to pay.
    if !coinbase_fee.is_zero() {
        vm.increase_account_balance(vm.env.coinbase, coinbase_fee)?;
    } else if !vm.env.is_system_call {
        vm.db.get_account(vm.env.coinbase)?;
    }

    Ok(())
}
```

- **Zero-priority-fee & zero-gas-price user txs:** `DefaultHook::finalize_execution` invokes `pay_coinbase` on both the Amsterdam CREATE-collision path (`default_hook.rs:361`) and the standard/revert/halt/prep-OOG path (`default_hook.rs:390`); EIP-8141 frame transactions mirror the exact same logic in `vendor/ethrex/crates/vm/levm/src/vm.rs:3729-3752`, and prewarmed-tx replay is disabled under Amsterdam (`vendor/ethrex/crates/vm/backends/levm/mod.rs:12660-12666`). Because `!vm.env.is_system_call` is true for every user transaction (even `gas_price == 0`), `recorder.record_touched_address(vm.env.coinbase)` fires unconditionally while `increase_account_balance` is skipped when `coinbase_fee.is_zero()`, emitting coinbase in `AccountChanges` with no `balance_changes`. During user transactions `in_system_call` is false, so `BlockAccessListRecorder::record_touched_address` (`vendor/ethrex/crates/common/types/block_access_list.rs:1138-1143`) also preserves `coinbase == SYSTEM_ADDRESS`.
- **Empty blocks & system calls:** `generic_system_contract_levm` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19580, 19622-19641`) sets `is_system_call: true` and wraps execution in `enter_system_call()` / `exit_system_call()`. `DefaultHook::finalize_execution` (`default_hook.rs:322-325`) short-circuits before `pay_coinbase`, so system calls and empty blocks exclude coinbase.

### nethermind

**Confirmed spec-aligned (2026-12-13).** *(Historical May 2026 audit marked nethermind as unclear pending a read of `IRewardCalculator` and the transaction fee pipeline.)*

On `2.4.0-preview-g73e998f1ba`, full inspection of `TransactionProcessor`, `TracedAccessWorldState`, `BlockAccessListAtIndex`, `SystemTransactionProcessor`, and `MergeRewardCalculator` confirms complete alignment:

`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:1991-2003`:

```csharp
        protected virtual void PayFees(Transaction tx, BlockHeader header, IReleaseSpec spec, ITxTracer tracer, in TransactionSubstate substate, ulong spentGas, in UInt256 premiumPerGas, in UInt256 effectiveGasPrice, in UInt256 blobBaseFee, int statusCode)
        {
            UInt256 fees = premiumPerGas * spentGas;

            // Without EIP-8037 the destroy list is already finalized, so a destroyed beneficiary of a successful tx is paid
            // only when EIP-8246 keeps a destroyed account's balance.
            // EIP-8037 defers finalization past PayFees, so it always pays and the fee is burned with the balance unless
            // EIP-8246 keeps it.
            if (statusCode == StatusCode.Failure || !substate.DestroyListContains(header.GasBeneficiary) || spec.IsEip8037Enabled || spec.IsEip8246Enabled)
            {
                WorldState.AddToBalanceAndCreateIfNotEmpty(header.GasBeneficiary!, fees, spec);
            }
```

`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/WorldStateExtensions.cs:39-45`:

```csharp
    public static void AddToBalanceAndCreateIfNotEmpty(this IWorldState worldState, Address address, in UInt256 balanceChange, IReleaseSpec spec)
    {
        if (!balanceChange.IsZero || !spec.IsEip158Enabled)
            worldState.AddToBalanceAndCreateIfNotExists(address, in balanceChange, spec, out _);
        else if (worldState.AccountExists(address))
            worldState.AddToBalance(address, in balanceChange, spec);
    }
```

- **Zero-priority-fee & zero-gas-price user txs:** `UpdateHeaderGasUsedAndPayFees` (`TransactionProcessor.cs:753-791`) calls `PayFees` on both the general EVM path (`line 537`) and the `ExecuteSimpleTransfer` fast path (`line 681`); frame transactions perform the analogous call at `TransactionProcessorBase.FrameTx.cs:582`. When `fees == 0` under EIP-158/Amsterdam, `AddToBalanceAndCreateIfNotEmpty` calls `worldState.AccountExists(header.GasBeneficiary!)`. In `TracedAccessWorldState.AccountExists` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/TracedAccessWorldState.cs:426-432`), `AddAccountRead(address)` runs unconditionally before checking existence, invoking `_generatingBlockAccessList.AddAccountRead(address)` → `GetOrAddAccountChanges(address)` (`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessListAtIndex.cs:205-208`). Thus coinbase is always inserted into the BAL even if absent from state. If coinbase exists, `AddToBalance(address, 0, spec)` calls `TracedAccessWorldState.AddToBalance` (`TracedAccessWorldState.cs:46-59`) → `BlockAccessListAtIndex.AddBalanceChange(address, oldBalance, oldBalance)` (`BlockAccessListAtIndex.cs:115-124`), which explicitly retains the empty account entry and returns early when `before == after` without adding a `BalanceChange` (and suppresses round-trips via `preTxBalance != after` at line 137). During user transactions `_systemAccountReadSuppressionDepth == 0` (`TracedAccessWorldState.cs:349-358`), so `coinbase == SYSTEM_ADDRESS` is also preserved.
- **Empty blocks & system calls:** System transactions route to `SystemTransactionProcessor` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/SystemTransactionProcessor.cs:88`), which overrides `PayFees` as an empty no-op `{ }`. Block finalization (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:309, 559-588`) invokes `rewardCalculator.CalculateRewards(block)`, which post-merge is decorated by `MergeRewardCalculator` (`vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/MergeRewardCalculator.cs:11-27`) and delegates to `NoBlockRewards.Instance` (`[]`) whenever `_poSSwitcher.IsPostMerge(block.Header)`. Empty blocks therefore exclude coinbase.

## Cross-reference table

| Block / tx scenario | EIP-7928 Last Call spec (`eip-7928.md:242, 261`) | geth | besu | erigon | evm2 (reth) | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Empty block (system calls only, no withdrawals to coinbase) | Excluded (no entry) | Excluded (`Beacon.Finalize` no-op; `TestBALEmptyBlockExcludesCoinbase`) | Excluded (`NO_REWARDS`; `SystemCallProcessor` skips `creditCoinbase`) | Excluded (`Merge.CalculateRewards` empty; `sysCallContract` skips `Prepare`) | Excluded (`base_block_reward` `None`; `system_call` skips fee accounting) | Excluded (`is_system_call: true` skips `pay_coinbase`) | Excluded (`MergeRewardCalculator` → `NoBlockRewards`; `SystemTransactionProcessor.PayFees` no-op) |
| Single user tx, `priority_fee = 0`, `gas_price = base_fee > 0` | Included in `AccountChanges`; empty `balance_changes` | Included, empty `balance_changes` (`AddBalance(cb, 0)` → `AccountRead`) | Included, empty `balance_changes` (`creditCoinbase` → `addTouchedAccount`) | Included, empty `balance_changes` (`Prepare` → `MarkAddressAccess(cb, false)`) | Included, empty `balance_changes` (`default_settle_gas` → `account_read`) | Included, empty `balance_changes` (`pay_coinbase` → `record_touched_address`) | Included, empty `balance_changes` (`PayFees` → `AccountExists` → `AddAccountRead`) |
| Single user tx, `gas_price = 0`, `base_fee = 0` | Included in `AccountChanges`; empty `balance_changes` | Included, empty `balance_changes` | Included, empty `balance_changes` | Included, empty `balance_changes` | Included, empty `balance_changes` | Included, empty `balance_changes` (`!is_system_call` fixed old heuristic) | Included, empty `balance_changes` |
| Single user tx, `priority_fee > 0` | Included with `balance_changes` at index 1 | Included with `balance_changes` | Included with `balance_changes` | Included with `balance_changes` | Included with `balance_changes` | Included with `balance_changes` | Included with `balance_changes` |
| Mixed: tx 1 (`priority_fee = 0`) + tx 2 (`priority_fee > 0`) | Included once; `balance_changes` at index 2 only | Index 2 only (`balance.Cmp != 0`) | Index 2 only (`!newBalance.equals`) | Index 2 only (`applyWriteBalance` skips no-op) | Index 2 only (`BalChanges::update_with_key`) | Index 2 only (`increase_account_balance` skipped for 0) | Index 2 only (`AddBalanceChange` returns on `before == after`) |
| User tx with `priority_fee = 0` and `coinbase == SYSTEM_ADDRESS` | Included (`SYSTEM_ADDRESS` experienced state access) | Included (no user-tx `SYSTEM_ADDRESS` filter) | Included (no user-tx `SYSTEM_ADDRESS` filter) | Included (`MarkAddressAccess(cb, false)`; unit-tested) | Included (no user-tx `SYSTEM_ADDRESS` filter) | Included (`in_system_call == false`) | Included (`_systemAccountReadSuppressionDepth == 0`) |

## Empirical tests

### Canonical F-vectors (updated to EIP-7928 Last Call spec)

- **F1 — Empty block.**
  - **Pre-state:** Post-merge Amsterdam block with pre/post system contracts deployed (or absent); coinbase `0x00…c0` not targeted by any withdrawal.
  - **Trigger:** Block with 0 transactions and no withdrawals to `0x00…c0`.
  - **Per-client expected outcome:** All 6 clients omit `0x00…c0` from the BAL (only accessed pre/post system contracts and withdrawal recipients appear; if none, BAL is empty with hash `0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`).
  - **Divergence claim:** None expected on 2026-12-13 pins (pending 6-client runtime differential confirmation).

- **F2 — Single user tx with `priority_fee_per_gas = 0` (`max_fee_per_gas = base_fee > 0`).**
  - **Pre-state:** Sender `S` funded with 100 ETH; recipient `R = 0x00…ff` empty; coinbase `C = 0x00…01` absent from state (and variant F2b where `C` exists with balance 1 ETH).
  - **Trigger:** EIP-1559 tx from `S` to `R`, `value = 0`, `gas = 21000`, `max_fee_per_gas = base_fee = 7`, `max_priority_fee_per_gas = 0`.
  - **Per-client expected outcome:** Per EIP-7928 Last Call (`eip-7928.md:242`), all 6 clients include `C` in `AccountChanges` with empty `balance_changes`, `nonce_changes`, `code_changes`, `storage_changes`, `storage_reads`.
  - **Divergence claim:** None expected on 2026-12-13 pins (spec flipped from May 2026 interpretation; all 6 clients align).

- **F2c — Single user tx with `gas_price = 0` on a zero-base-fee block.**
  - **Pre-state:** Same as F2, with `header.base_fee_per_gas = 0`.
  - **Trigger:** Legacy or EIP-1559 tx with `gas_price = 0` (`max_fee_per_gas = 0`, `max_priority_fee_per_gas = 0`).
  - **Per-client expected outcome:** All 6 clients include `C` in `AccountChanges` with empty `balance_changes` (verifies ethrex's fix replacing `!gas_price.is_zero()` with `!is_system_call`).
  - **Divergence claim:** None expected on 2026-12-13 pins.

- **F3 — Single user tx with `priority_fee > 0`.**
  - **Pre-state:** Same as F2.
  - **Trigger:** EIP-1559 tx with `max_priority_fee_per_gas = 1`, `max_fee_per_gas = base_fee + 1`, `gas = 21000`.
  - **Per-client expected outcome:** All 6 clients include `C` in `AccountChanges` with `balance_changes = [[1, pre_balance + 21000]]`.
  - **Divergence claim:** None expected (positive control).

- **F4 — Mixed block: zero-tip tx followed by paid tx.**
  - **Pre-state:** Same as F2.
  - **Trigger:** Tx 1 with `max_priority_fee_per_gas = 0`; Tx 2 with `max_priority_fee_per_gas = 1`.
  - **Per-client expected outcome:** All 6 clients include `C` once in `AccountChanges` with `balance_changes = [[2, pre_balance + gas_used_2]]` (no entry at index 1).
  - **Divergence claim:** None expected on 2026-12-13 pins.

- **F5 — Direct value transfer to coinbase with `priority_fee = 0`, and `coinbase == SYSTEM_ADDRESS` with `priority_fee = 0`.**
  - **Pre-state:** Sender `S` funded; `C = 0x00…01` (F5a) or `C = 0xfffffffffffffffffffffffffffffffffffffffe` (F5b).
  - **Trigger:** F5a: `to = C`, `value = 1000`, `priority_fee = 0`. F5b: `to = 0x00…ff`, `value = 0`, `priority_fee = 0`, `header.coinbase = SYSTEM_ADDRESS`.
  - **Per-client expected outcome:** F5a: all 6 clients include `C` with `balance_changes = [[1, pre_balance + 1000]]`. F5b: all 6 clients include `SYSTEM_ADDRESS` in `AccountChanges` with empty `balance_changes`.
  - **Divergence claim:** None expected on 2026-12-13 pins.

### 2026-12-13 re-audit probe check

Updated `items/166/probe/check_coinbase_in_bal.go` to the `go-ethereum` (`v1.17.11-40-gd8087aba2`) BAL API and EIP-7928 Last Call assertions (`eip-7928.md:242, 261`), testing `priority_fee = 0` (C1), `gas_price = 0 / base_fee = 0` (C2), `priority_fee = 1` (C3), and empty block `PreExecution + PostExecution` (C4):

```
$ cd vendor/go-ethereum && go run ../../items/166/probe/check_coinbase_in_bal.go
  PASS  C1: sender in BAL
  PASS  C1: coinbase in BAL on priority_fee=0 (EIP-7928 Last Call)
  PASS  C1: coinbase has 0 balanceChanges
  PASS  C1: coinbase has 0 nonce/code/storage entries
  PASS  C2: coinbase in BAL on gas_price=0 / base_fee=0
  PASS  C2: coinbase has 0 balanceChanges on gas_price=0
  PASS  C3: coinbase in BAL on priority_fee=1
  PASS  C3: coinbase has 1 balanceChange at index 1
  PASS  C4: empty block excludes coinbase from BAL

Done. Checks: 9  Failures: 0
```

Full 6-client differential execution on the 2026-12-13 pins has not yet been run, so this item remains at `status: source-code-reviewed`.

### Historical empirical anchor (2026-05-09)

*(Preserved verbatim from the May 2026 audit against bal-devnet-6 geth `73944e329` under the pre-clarification EIP-7928 interpretation.)*

`items/166/probe/check_coinbase_in_bal.go` drove geth's `core.ApplyTransactionWithEVM` end-to-end with two transactions and inspected the resulting BAL for the coinbase address (`0x0000…0001`):

```
$ cd vendor/go-ethereum && go run ../../items/166/probe/check_coinbase_in_bal.go

=== C1: priority_fee_per_gas = 0 ===
[
    { "address": "0x0000000000000000000000000000000000000001"  },
    { "address": "0x00000000000000000000000000000000000000ff" },
    { "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
      "balanceChanges": [{"txIndex": "0x1", "balance": "99999999999999853000"}],
      "nonceChanges":   [{"txIndex": "0x1", "nonce":   "0x1"}] }
]

=== C2: priority_fee_per_gas = 1 ===
[
    { "address": "0x0000000000000000000000000000000000000001",
      "balanceChanges": [{"txIndex": "0x1", "balance": "21000"}] },
    { "address": "0x00000000000000000000000000000000000000ff" },
    { "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
      "balanceChanges": [{"txIndex": "0x1", "balance": "99999999999999832000"}],
      "nonceChanges":   [{"txIndex": "0x1", "nonce":   "0x1"}] }
]

  PASS  C1: sender ... in BAL (always; baseline)
  PASS  C1: coinbase 0x...01 in BAL on zero-priority-fee — empirically witnesses item #166 spec violation
  PASS  C2: coinbase 0x...01 in BAL with priority_fee > 0 (legitimate; spec-required)

Done. Checks: 3  Failures: 0
```

Under the current EIP-7928 Last Call specification (`eip-7928.md:242`), that exact C1 output (coinbase present in BAL with no `balanceChanges` entry) is now the **canonical expected output** rather than a spec violation.

## Conclusion

**2026-12-13 re-audit (`status: source-code-reviewed`, `impact: none`):**

The May 2026 divergence (`splits: [geth, besu, reth]`, `impact: mainnet-glamsterdam`) was based on the earlier, ambiguous EIP-7928 wording that treated coinbase inclusion on a zero-priority-fee transaction as a spec violation. The EIP-7928 Last Call specification (`vendor/EIPs/EIPS/eip-7928.md:242, 261`, deadline `2026-11-01`) explicitly clarified the rule in the opposite direction:

1. **Every block with at least one user transaction** MUST include the coinbase in `AccountChanges`, even when `priority_fee == 0` (or `gas_price == 0`), while omitting any `balance_changes` entry at zero-tip indices.
2. **A block without transactions** (and pre/post system contract calls) MUST NOT, by itself, include the coinbase.

Direct source audit across all six clients on the 2026-12-13 pins shows **6-of-6 alignment** with the clarified specification:

- **geth**: unconditionally calls `st.state.AddBalance(coinbase, fee, ...)` (`core/state_transition.go:809`) → `AccountRead(coinbase)` without `BalanceChange` on zero fee; excludes coinbase on empty blocks / system calls (`TestBALEmptyBlockExcludesCoinbase`).
- **besu**: unconditionally calls `TopLevelTransactionSupport.creditCoinbase` (`TopLevelTransactionSupport.java:175-188`) → `addTouchedAccount` without `incrementBalance` on zero fee; uses `BlockRewardProcessor.NO_REWARDS` post-Paris and excludes coinbase on empty blocks / system calls.
- **erigon**: explicitly calls `ts.MarkAddressAccess(coinbase, false)` in `TransactionState.Prepare()` (`execution/state/transaction_state.go:2491-2496`) across both serial and parallel execution paths while suppressing zero-delta `BalanceChange` writes; excludes coinbase on empty blocks / system calls (`sysCallContract` skips `Prepare`; `Merge.CalculateRewards` returns empty on PoS).
- **evm2 (reth)**: `default_settle_gas` (`crates/evm2/src/ethereum/mod.rs:800-824`) unconditionally loads and touches `beneficiary` → `BalWriter::account_read` with no `BalanceChange` on zero reward; `Evm::system_call` and post-Paris `base_block_reward == None` exclude coinbase on empty blocks.
- **ethrex**: replaced its May 2026 `!gas_price.is_zero()` heuristic with `!vm.env.is_system_call` in `pay_coinbase` (`crates/vm/levm/src/hooks/default_hook.rs:507-554`, mirrored for frame txs in `vm.rs:3729-3752`), recording coinbase for all user transactions (even `gas_price == 0`) while skipping system calls and empty blocks.
- **nethermind**: previously unclear in May 2026, now confirmed aligned — `PayFees` (`TransactionProcessor.cs:1991-2002`) calls `AddToBalanceAndCreateIfNotEmpty`, which records `AddAccountRead` via `TracedAccessWorldState.AccountExists` even when absent and `fees == 0`, while `BlockAccessListAtIndex.AddBalanceChange` drops zero-delta balance entries; `SystemTransactionProcessor.PayFees` is a no-op and `MergeRewardCalculator` uses `NoBlockRewards` post-merge.

Next step to advance from `source-code-reviewed` to `final`: run the updated F1–F5 differential test vectors across all six 2026-12-13 client binaries to confirm runtime equivalence.
