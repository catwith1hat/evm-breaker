---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [56, 63, 65, 114, 157, 158, 159, 161, 192]
eips: [EIP-8037, EIP-7778, EIP-7623, EIP-7976, EIP-7981, EIP-2780]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 206: EIP-8037 cross-frame state-gas spill repayment, exceptional-halt credit burning, CALLCODE refund target, and calldata-floor base anchor

## Summary

Five post-devnet-6 EIP-8037 (Glamsterdam / Amsterdam) state-gas and calldata-floor surfaces were audited across all six production Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) against the canonical 2026-12-13 EIP texts (`vendor/EIPs/EIPS/eip-8037.md`, `eip-2780.md`, `eip-7778.md`, `eip-7623.md`, `eip-7976.md`, `eip-7981.md`):

1. **Cross-frame sibling spill repayment (`EIPs#12265`, v8.1.4) & negative child state-gas rollback:** When Child A spills state gas into `gas_left` and sibling Child B later clears storage (refilling into `state_gas_reservoir`), B's success merge moves `d = min(state_gas_reservoir, state_gas_from_gas_left)` back into the parent's `gas_left` without altering `evm_state_gas_used` or EIP-7778 block execution gas. If Child B instead reverts or halts after refilling an ancestor-allocated slot (`net_state_gas < 0`), rollback restores `state_gas_reservoir = state_gas_baseline` and adds `|net_state_gas|` back to `evm_state_gas_used`.
2. **Exceptional-halt burning of mid-execution state-gas credits (`nethermind#12964`) & failing precompile calls with value (`revm#3820`, `ethrex#7810`):** On exceptional halt (nested or top-level), any mid-execution `SSTORE` (`0 -> x -> 0`) or failed-call refill that returned spilled state gas into `gas_left` is burned when `gas_left` is zeroed — never preserved in the reservoir via a `max(entry, current)` clamp. Value-bearing `CALL`s (nested or top-level) to an empty precompile that fail (OOG or invalid input) refill `183,600` (`120 × 1,530`) LIFO, with any spilled portion burned on top-level halt.
3. **Failed `CALLCODE` new-account state-gas refund target (`besu#11107`):** Only value-bearing `CALL` to an EIP-161-empty target charges and refunds `NEW_ACCOUNT` state gas (`183,600`); `CALLCODE` executes in caller context (`recipient == self`), never charges `NEW_ACCOUNT`, and never issues a failure refund against its code-source target.
4. **`SSTORE` inline refill ordering (`geth#36089`):** Execution gas checks (`gas_left > 2,300` stipend sentry, cold/warm slot access, net-metered cost) execute strictly before applying any inline `0 -> x -> 0` state-gas refill (`97,920 = 64 × 1,530`).
5. **Calldata floor base anchor & EIP-7778/8037 settlement (`EIPs#11908`):** Under EIP-2780 + EIP-7976 + EIP-7981, `floorDataGas` anchors on the transaction's decomposed regular base (`12,000` self-transfer, `15,000` zero-value call, `21,000` value call, `24,000` create — excluding initcode words and per-auth execution) plus `64 × (len(data) + 20 × addrs + 32 × keys)`. Block execution gas settles as `max(tx_gas_used_before_refund - tx_state_gas, floorDataGas)` (pre-refund under EIP-7778; state gas cannot discount the floor), while receipt gas settles as `max(tx_gas_used_before_refund - refund, floorDataGas)`.

**Result (`impact: none`):** Direct source review confirms all six production clients have integrated all five fixes and match the canonical specifications at source level. A 66-check live Go probe (`items/206/probe/check_eip8037_spill_floor.go`) against `vendor/go-ethereum` verified all five surfaces end-to-end with 0 failures.

## Question

At the 2026-12-13 Amsterdam pins, do all six production clients agree with the canonical EIPs and with one another on:

1. **Sibling spill repayment & negative-delta rollback (`eip-8037.md:168-211`):** Normative success merge:
   > `d = min(state_gas_reservoir, state_gas_from_gas_left); gas_left += d; state_gas_reservoir -= d; state_gas_from_gas_left -= d` (*"Note: this undoes no state creation, so `evm_state_gas_used` is unchanged. It only moves gas between the two pools."*)
   Normative revert/halt rollback (`eip-8037.md:170-178`):
   > `net_state_gas = state_gas_baseline - state_gas_reservoir + state_gas_from_gas_left; evm_state_gas_used -= net_state_gas; gas_left += state_gas_from_gas_left; state_gas_from_gas_left = 0; state_gas_reservoir = state_gas_baseline` (*"`net_state_gas` is negative for a frame that refilled more than it charged, so `evm_state_gas_used` increases"*).
2. **Halt burning of mid-execution refills & precompile-with-value failure (`eip-8037.md:146, 209`; `eip-2780.md:94-96`):**
   > *"When a child frame halts exceptionally, the same restore is applied, but the child's `gas_left` is consumed (set to zero) rather than returned, so the credited `state_gas_from_gas_left` is consumed with it."*
   > *"If the operation is unsuccessful before entering the call frame ... or if the child frame reverts or halts exceptionally, the charged state-gas is refilled in LIFO order and `evm_state_gas_used` decreases by the same amount."*
3. **`CALLCODE` new-account refund target (`eip-8037.md:135, 146`):** Does any client inspect the code-source address instead of the balance-recipient (`self`) on `CALLCODE` failure, triggering a spurious `+183,600` refund?
4. **`SSTORE` refill ordering (`eip-8037.md:129, 219-221`):** *"State-gas accounting for `SSTORE` is performed at the end of the opcode execution. For `SSTORE`, the `GAS_CALL_STIPEND` pre-state check applies to `gas_left` only."* Does any client mutate state gas before execution-gas deduction succeeds?
5. **Calldata floor base anchor & EIP-7778/8037 settlement (`eip-2780.md:143`; `eip-8037.md:228-232, 275-280`):**
   > *"With this EIP active, that base term is replaced by the transaction's decomposed base — `TX_BASE_COST` plus the applicable recipient and value primitives (`COLD_ACCOUNT_ACCESS` and `TX_VALUE_COST` for a value transfer to a different account, or `CREATE_ACCESS` for contract creation). Per-authorization charges and initcode word charges are excluded from this base."*
   > `tx_execution_gas = max(tx_gas_used_before_refund - tx_state_gas, calldata_floor_gas_cost)`

## Hypotheses

- **H1 (Missing sibling spill repayment or EIP-7778 distortion):** At least one client omits `d = min(reservoir, spill)` on child success (leaving `GAS` low by `97,920` in the parent), applies it on revert/halt, distorts `block_execution_gas_used` when moving `d` across pools, or mishandles `UsedStateGas < 0` on a reverting/halting child.
- **H2 (Halt credit preservation or precompile-value leak):** At least one client retains mid-execution `SSTORE` spill refills on exceptional halt (e.g., clamping reservoir with `max(entry, current)`), fails to refund `183,600` when a nested or top-level value call to an empty precompile fails, or forgets to burn the spilled portion on a top-level precompile halt.
- **H3 (`CALLCODE` refund target confusion):** At least one client checks `codeAddress` rather than `recipientAddress` on `CALLCODE` failure, spuriously crediting `183,600` state gas when calling code at an empty address with non-zero value.
- **H4 (Premature `SSTORE` refill):** At least one client applies the `97,920` `0 -> x -> 0` state-gas refill before checking the `2,300` sentry or deducting dynamic execution gas, leaking state gas on OOG.
- **H5 (Floor base anchor or settlement mismatch):** At least one client anchors Amsterdam `floorDataGas` on flat `12,000` or legacy `21,000` instead of EIP-2780's decomposed `{12k, 15k, 21k, 24k}`, includes initcode/auth costs, omits EIP-7981 access-list bytes, or applies the floor after subtracting `tx_state_gas` from post-refund gas instead of pre-refund gas.

## Findings

### geth

**Spec-aligned across all five surfaces.**

- **Surface 1 (Sibling spill repayment & negative rollback):** `GasBudget.Absorb` (`vendor/go-ethereum/core/vm/gascosts.go:270-290`) merges `child.UsedStateGas` (signed `int64`) and `child.Spilled`, then repays `d := min(g.StateGas, g.Spilled)` from `g.StateGas` to `g.ExecutionGas` and decrements `g.Spilled -= d` without changing `g.UsedStateGas` or `g.ExecutionGas + g.StateGas` (billing-neutral under EIP-7778). Because `StateGas == 0 || Spilled == 0` holds before child entry and reverted/halted children return `child.Spilled == 0` and `child.StateGas == R_entry`, `d` is strictly `0` on failure. `ExitRevert` (`:209-224`) and `ExitHalt` (`:232-247`) compute `reservoir := int64(g.StateGas) + g.UsedStateGas - int64(g.Spilled)`, restoring exact `R_entry` even when `UsedStateGas < 0`, and zero `UsedStateGas` and `Spilled`.
- **Surface 2 (Halt credit burn & precompile-with-value):** `ExitHalt` (`core/vm/gascosts.go:240-246`) sets `ExecutionGas: 0` after restoring `reservoir`, burning both mid-execution `SSTORE` spill credits and restored `Spilled`. Top-level `executeCreate` (`core/state_transition.go:886-900`) and `executeCall` (`:943-957`) call `st.gasRemaining.RefundState(params.AccountCreationSize * CostPerStateByte)` on `vmerr != nil`, followed by `st.gasRemaining.DrainExecution()` whenever `vmerr != vm.ErrExecutionReverted`. For nested `CALL`s to empty precompiles with value, `evm.Call` (`core/vm/evm.go:294-333`) reverts the snapshot on precompile failure and `opCall` (`core/vm/instructions.go:775-777`) refunds `183,600` LIFO when `err != nil && !value.IsZero() && evm.StateDB.Empty(toAddr)`.
- **Surface 3 (`CALLCODE` refund target):** `gasCallCode8038` (`core/vm/operations_acl.go:356`) routes through `gasCallCodeIntrinsic8038` (`core/vm/gas_table.go:481-501`) with zero state gas, and `opCallCode` (`core/vm/instructions.go:782-816`) never calls `refundState`.
- **Surface 4 (`SSTORE` ordering):** `gasSStore8037And8038` (`core/vm/gas_table.go:733-740`) returns `GasCosts{ExecutionGas: access, StateGasRefill: stateRefill}` passively without mutating `contract.Gas`; `chargeDynamicGas` (`core/vm/interpreter.go:309-323`) checks and charges `ExecutionGas` before invoking `contract.Gas.RefundState(dynamicCost.StateGasRefill)` (`geth#36089` resolved).
- **Surface 5 (Floor anchor & settlement):** `FloorDataGas` (`core/state_transition.go:200-259`) sets `floorBase = intrinsicBaseGasEIP2780(from, to, value)` (`:166-197`, yielding `12,000` self / `15,000` zero-value call / `21,000` value call / `24,000` create, excluding initcode words and authorizations) plus `16 × 4 × (len(data) + 20 × addrs + 32 × keys)`. `settleGas` (`:1067-1113`) computes `gasUsedBeforeRefund := st.msg.GasLimit - (ExecutionGas + StateGas)`, `txExecutionGas := max(gasUsedBeforeRefund - txStateGas, floorDataGas)`, and `gasUsed = max(gasUsedBeforeRefund - refund, floorDataGas)`, charging `ChargeGasAmsterdam` (`core/gaspool.go:92-104`).

### besu

**Spec-aligned across all five surfaces (both EVM v1 and v2 pipelines verified).**

- **Surface 1 (Sibling spill repayment & negative rollback):** `MessageFrame.settleStateGasOnChildSuccess()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/frame/MessageFrame.java:1340-1349`) computes `d = Math.min(reservoir, stateGasSpilled)`, transfers `d` from `txContext.stateGasReservoir()` into `gasRemaining`, and decrements `stateGasSpilled` without changing `stateGasUsed`. Both v1 and v2 call/create completion hooks invoke it strictly on `State.COMPLETED_SUCCESS` (`AbstractCallOperation.java:361-363`, `AbstractCallOperationV2.java:349-351`, `AbstractCreateOperation.java:273-275`, `AbstractCreateOperationV2.java:244-246`). Because `stateGasUsed` and `stateGasReservoir` are `UndoScalar<Long>` fields on `TxContext` (`TxContext.java:60-61, 166-175`), `frame.rollback()` on child revert or halt restores exact frame-entry values regardless of negative child deltas.
- **Surface 2 (Halt credit burn & precompile-with-value):** `AbstractMessageProcessor.exceptionalHalt` (`AbstractMessageProcessor.java:165-181`) invokes `handleStateGasOnFrameFailure` (rolling back `UndoScalar`s and restoring `stateGasSpilled` to `gasRemaining`) and immediately calls `frame.clearGasRemaining()`, burning both mid-execution `SSTORE` refills and restored spill. Top-level `MainnetTransactionProcessor.refundRolledBackStateGas` (`MainnetTransactionProcessor.java:552-562, 840-852`) deducts `burnedSpill = burnsAllGas ? charge.spilled() : 0` before crediting the reservoir. Failing precompile calls (`MessageCallProcessor.java:116-124, 197-223`) revert the world updater and enter the `else` failure branch of `AbstractCallOperation.complete` (`:365`) / `AbstractCallOperationV2` (`:353`), invoking `refundCallNewAccountStateGas`.
- **Surface 3 (`CALLCODE` refund target):** `besu#11107` is fixed across both v1 (`AbstractCallOperation.java:200, 246, 280, 365`) and v2 (`AbstractCallOperationV2.java:245, 275, 353`): all new-account charge and refund checks inspect `recipientAddress` / `childFrame.getRecipientAddress()`, which `CallCodeOperation.java:74` and `CallCodeOperationV2.java:75` bind to `frame.getRecipientAddress()` (self, never empty while executing), not `getContractAddress()`.
- **Surface 4 (`SSTORE` ordering):** `SStoreOperation.java:115-151` and `SStoreOperationV2.java:113-136` check `remainingGas < cost` and deduct execution gas strictly before calling `frame.refillStateGasReservoir(storageSetStateGas)`.
- **Surface 5 (Floor anchor & settlement):** `AmsterdamGasCalculator.transactionFloorCost` (`AmsterdamGasCalculator.java:184-197, 247-263`) computes `TX_BASE (12,000) + baseRecipientExecutionGas(tx)` (`0` self / `3,000` zero-value call / `9,000` value call / `12,000` create, excluding EIP-3860 initcode and auths) plus `64 × (calldataBytes + accessListBytes)`. `TransactionGasAccounting.calculate` (`TransactionGasAccounting.java:90-105`), wired via `BlockGasAccountingStrategy.AMSTERDAM` (`BlockGasAccountingStrategy.java:95-126`), settles `consumedGas = txGasLimit - remainingGas - stateGasReservoir` and `flooredExecutionGas = Math.max(consumedGas - stateGas, floorCost)`, while `AmsterdamGasCalculator.calculateGasRefund` (`:413-435`) enforces the post-refund user floor.

### erigon

**Spec-aligned across all five surfaces.**

- **Surface 1 (Sibling spill repayment & negative rollback):** `CallContext.mergeChildStateGas` (`vendor/erigon/execution/vm/interpreter.go:319-338`) merges `childSpill`, computes `misplaced := min(ctx.stateGas, ctx.stateGasSpill)`, and calls `refillStateGas` to transfer `misplaced` into `ctx.gas` while decrementing `ctx.stateGasSpill`. It runs strictly on `err == nil` across all five call/create opcodes (`execution/vm/instructions.go:1197, 1276, 1328, 1363, 1408`). Frame exit (`interpreter.go:642-643`) tracks signed `gasUsed.State = int64(gas.State) - int64(callContext.Gas().State) + int64(callContext.stateGasSpill)`. On revert or halt, `handleFrameRevert` (`execution/vm/evm.go:219-235`) unconditionally restores `gasRemaining.State = entryStateReservoir`, returns `gasUsed.StateSpill` to `gasRemaining.Execution`, and zeroes `gasUsed.State` and `gasUsed.StateSpill`.
- **Surface 2 (Halt credit burn & precompile-with-value):** `handleFrameRevert` (`execution/vm/evm.go:236-245`) immediately sets `gasRemaining.Execution = 0` when `err != ErrExecutionReverted`, burning mid-execution `SSTORE` credits and restored spill. Top-level `RefillTopLevelGas` (`execution/protocol/runtime_gas.go:122-134`) refills top-level state gas and re-consumes the spilled execution portion on non-revert halts. Failing precompile calls with value (`execution/vm/evm.go:408-421`, `instructions.go:1274-1279`, `gas_table.go:598-613`) track `scope.newAccountCharged` and refill `StateGasNewAccount` on any `err != nil`.
- **Surface 3 (`CALLCODE` refund target):** `statefulGasCallCode` (`execution/vm/gas_table.go:658-660`) charges no state gas, and `opCallCode` (`execution/vm/instructions.go:1326-1329`) never refills `StateGasNewAccount`.
- **Surface 4 (`SSTORE` ordering):** `makeGasSStoreFunc` (`execution/vm/operations_acl.go:173-179`) encodes `0 -> x -> 0` refills as a negative `MdGasCost.State`; both the interpreter loop (`execution/vm/interpreter.go:759-765`) and generated dispatch (`execution/vm/vm_run_gen.go:978-984`) check and deduct `dynamicCost.Execution` strictly before calling `applyStateGas`.
- **Surface 5 (Floor anchor & settlement):** `CalcIntrinsicGas` (`execution/protocol/mdgas/intrinsic_gas.go:113-132, 230-298`), invoked with `IsEIP2780: rules.IsAmsterdam` (`execution/protocol/txn_executor.go:916-918`), snapshots `result.FloorGasCost = result.ExecutionGas` (`12k`/`15k`/`21k`/`24k`) before adding calldata, initcode words, access-list entry costs, or authorizations, then adds `16 × 4 × (dataLen + 20 × accessListLen + 32 × storageKeysLen)`. Settlement (`txn_executor.go:594-636`) sets `blockExecutionGasUsed = max(combined.Execution, FloorGasCost)`, `blockStateGasUsed = combined.StateClamped()`, and `txnGasUsed = max(txnGasUsedB4Refunds - refund, FloorGasCost)`.

### evm2

**Spec-aligned across all five surfaces (`vendor/reth` pins `evm2 = "1.0.0"` and delegates intrinsic/floor validation directly to `evm2::ethereum::intrinsic_and_floor_gas` at `vendor/reth/crates/evm/evm/src/lib.rs:100`).**

- **Surface 1 (Sibling spill repayment & negative rollback):** `Gas::merge_child_gas` (`vendor/evm2/crates/evm2/src/interpreter/gas.rs:471-481`) merges signed `child.state_gas_spent` (`i64`) and `child.state_gas_spilled` on `stop.is_success()`, then calls `absorb_returned_reservoir` (`:241-247`), which moves `min(reservoir, self.state_gas_spilled)` into `remaining` and decrements `state_gas_spilled`. On revert or halt, `settle_gas` (`:449-457`, called from `evm/mod.rs:1558`) runs `rollback_state_gas` (`:392-400`), computing `self.reservoir = self.reservoir.saturating_add_signed(self.state_gas_spent).saturating_sub(self.state_gas_spilled)` (restoring exact entry reservoir even when `state_gas_spent < 0`) and zeroing `state_gas_spent` and `state_gas_spilled`.
- **Surface 2 (Halt credit burn & precompile-with-value):** `settle_gas` (`interpreter/gas.rs:454-456`) sets `remaining = 0` when `stop.is_halt()`, burning mid-execution `SSTORE` refills and restored spill. Top-level `settle_initial_frame_gas` (`ethereum/mod.rs:736-750`) refills top-level `charged_state_gas` and calls `tx_gas.spend_all()` on halt. Precompile calls (`evm/mod.rs:1860-1917`, `interpreter/instructions/system.rs:125-130, 162-164`) roll back state on precompile failure, settle child gas, and invoke `gas.refill_reservoir(new_account_state_gas)` in `merge_call_gas` (`revm#3820` resolved).
- **Surface 3 (`CALLCODE` refund target):** `call_common` (`interpreter/instructions/system.rs:212, 371`) sets `create_empty_account = (kind == MessageKind::Call)`, leaving `new_account_state_gas == 0` for `CALLCODE`, `DELEGATECALL`, and `STATICCALL`.
- **Surface 4 (`SSTORE` ordering):** `sstore` (`interpreter/instructions/host.rs:69, 86, 92, 97-98`) charges `SstoreStatic` and `sstore_dynamic_gas` with `?` early-return strictly before invoking `gas.refill_reservoir(refill)`.
- **Surface 5 (Floor anchor & settlement):** `intrinsic_and_floor_gas` (`ethereum/mod.rs:897-972`) computes `eip2780_base_to_value_gas` (`12k`/`15k`/`21k`/`24k`, excluding initcode and auths) and passes it as `floor_base` to `tx_floor_cost_with_base` (`version/gas_params.rs:493-507`), adding `16 × 4 × (len + 20 × accounts + 32 × keys)`. Settlement (`evm/tx.rs:116-142`, `block/ethereum/mod.rs:402-407, 604-615`) computes `tx_gas_used() = max(total_gas_spent - refunded, floor_gas)` and `execution_gas_spent() = max(total_gas_spent - state_gas_spent, floor_gas)`.

### ethrex

**Spec-aligned across all five surfaces.**

- **Surface 1 (Sibling spill repayment & negative rollback):** `VM::repay_state_gas_spill` (`vendor/ethrex/crates/vm/levm/src/vm.rs:2241-2271`) moves `repayment = state_gas_reservoir.min(frame_state_gas_spilled)` into `gas_remaining` and decrements both `frame_state_gas_spilled` and the cumulative `self.state_gas_spill`, keeping block regular gas (`raw_consumed - intrinsic_state - initial_reservoir - state_gas_spill`) billing-neutral. It is invoked on child success in `opcode_handlers/system.rs:1900, 2103, 2175` after merging `child_frame_state_gas_spilled`. On child revert or halt, `refill_frame_state_gas` (`vm.rs:2294-2345`) computes signed `frame_used = state_gas_used - entry` (handling `< 0`), restores `gas_remaining += spilled`, adjusts `state_gas_reservoir` by `frame_used - spilled`, resets `state_gas_used = entry`, and decrements `self.state_gas_spill`.
- **Surface 2 (Halt credit burn & precompile-with-value):** `handle_opcode_result` (`execution_handlers.rs:59-66`) and `handle_opcode_error` (`:115-125`) run `refill_frame_state_gas` and then zero `gas_remaining = 0` on non-revert halts, burning mid-execution `SSTORE` refills and restored spill (while `self.state_gas_spill` was already decremented so burned spill counts as regular gas). Nested precompile calls (`opcode_handlers/system.rs:1654-1659, 1802-1805, 1840-1842, 2112`) call `refund_new_account_state_gas(charged)` without overwriting `gas_remaining` (`ethrex#7810` resolved); top-level precompile halt (`vm.rs:4274-4282`) refunds `top_frame_new_account_charged` and then writes `0` back to `current_call_frame.gas_remaining`. EIP-7702 auth lock-in (`utils.rs:1103-1106`) re-seeds `state_gas_used_at_entry` and zeroes `frame_state_gas_spilled`.
- **Surface 3 (`CALLCODE` refund target):** `OpCallCodeHandler` (`opcode_handlers/system.rs:618`) passes `new_account_charged = false` into `generic_call_inner`, preventing any new-account charge or refund.
- **Surface 4 (`SSTORE` ordering):** Both fast and slow `SSTORE` handlers (`opcode_handlers/stack_memory_storage_flow.rs:456-463, 615-617, 649-656, 722-724`) call `increase_consumed_gas(...)?` strictly before `vm.credit_state_gas_refund(...)`; the TCO fast-path (`tco_dispatch.rs:4409`) bails cold to the canonical handler whenever `fork >= Fork::Amsterdam`.
- **Surface 5 (Floor anchor & settlement):** Both `get_min_gas_used` (`utils.rs:1375-1408`) and `calculate_min_gas_used` (`:1604-1632`) anchor on `tx_base_cost(12,000) + gas_cost::recipient_regular_gas(...)` (`gas_cost.rs:318-343`: `0` self / `3,000` zero-val call / `9,000` val call / `12,000` create) plus `16 × 4 × (calldata + 20 × addrs + 32 × keys)`. `refund_sender` (`hooks/default_hook.rs:427-460`) computes `ctx_result.gas_used = regular_gas.max(floor) + state_gas` and `ctx_result.gas_spent = gas_spent`, and the block loop (`backends/levm/mod.rs:12065-12076`) extracts `tx_regular_gas = report.gas_used.saturating_sub(report.state_gas_used)` (= `regular_gas.max(floor)`).

### nethermind

**Spec-aligned across all five surfaces.**

- **Surface 1 (Sibling spill repayment & negative rollback):** `EthereumGasPolicy.RepayStateGasSpill` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:198-209`) moves `repayment = Math.Min(gas.StateReservoir, GetUnrefundedStateGasSpill(in gas))` from `StateReservoir` into `Value` and records `StateGasSpillRefunded += repayment`, invoked strictly on child success (`VirtualMachine.cs:614`). When a child refills an ancestor-allocated slot (`CreditStateGasRefund`, `VirtualMachine.cs:1318-1344`), excess credits beyond frame-local `StateGasUsed` are tracked in `vmState.StateGasRefundAdvanced`. On child success, `IncorporateChildStateGasRefunds` (`:582, 611, 1347-1363`) applies `DiscardStateGas` upward against the parent; on child revert (`:621-622`), child halt (`:1291-1292`), or failed CREATE code deposit (`:1101-1108`), `RemoveAdvancedStateGasRefund` (`:1366-1373`, `EthereumGasPolicy.cs:617-631`) revokes the advanced credit so the invariant `R + U - (Sp - SpR) - A == R_entry` restores exact `R_entry` without inflating the parent reservoir or losing parent state-gas usage.
- **Surface 2 (Halt credit burn & precompile-with-value):** `RestoreChildStateGasOnHalt` (`EthereumGasPolicy.cs:226-232`) restores only `StateReservoir + StateGasUsed - childNetSpill` to the parent reservoir while discarding `childGas.Value` (burning both mid-execution `SSTORE` spill refills and restored spill, closing `nethermind#12964`). Top-level halts route through `CompleteEip8037Halt` (`TransactionProcessing/TransactionProcessor.cs:1792-1825`), which snaps state gas back to `(postIntrinsicStateReservoir, postHaltIntrinsicStateGas)` via `ResetForHalt` (`EthereumGasPolicy.cs:642-650`) and calls `ClearExecutionGas` (`:98-103`) to burn all execution gas including refilled spill. Failing nested precompile calls with value (`VirtualMachine.cs:1497-1517, 1842-1850`; `RunFrames:627-632`, `UnwindHaltedChild:1275-1278`, and guest `VirtualMachine.zkevm.cs:228-229, 248-249, 454-456`) refund `NewAccountState` (`183,600`) LIFO; top-level empty-precompile failures (`TransactionProcessor.cs:491-499, 1693, 2066-2069`) revert `NewAccountState` against `postIntrinsicStateReservoir` captured before the charge and burn any spilled portion.
- **Surface 3 (`CALLCODE` refund target):** `InstructionCall` (`Instructions/EvmInstructions.Call.cs:167-169, 221, 381-389`) sets `target = env.ExecutingAccount` for `CALLCODE`/`DELEGATECALL` and evaluates `ChargesNewAccount(state, target, hasValueTransfer)`, so `newAccountCharged` is always `false` for `CALLCODE`.
- **Surface 4 (`SSTORE` ordering):** `InstructionSStoreMetered` (`Instructions/EvmInstructions.Storage.cs:578, 599, 703, 763`) enforces the `> 2,300` sentry, deducts cold/warm storage access gas, and deducts net-metered execution gas strictly before calling `vm.CreditStateGasRefund<TEip8037>(ref gas, stateGasCost)`.
- **Surface 5 (Floor anchor & settlement):** `EthereumGasPolicy.CalculateIntrinsicGasWithoutMemo` (`EthereumGasPolicy.cs:812-841, 875-910`) sets `floorBase = baseCost (12,000) + createCost (12,000 or 0) + eip2780ExtraGas (0 self / 3,000 zero-val call / 9,000 val call)` and `IntrinsicGasCalculator.CalculateFloorCost` (`IntrinsicGasCalculator.cs:54-75, 160-167`) adds `16 × 4 × (dataLen + 20 × addrs + 32 × keys)` (in Amsterdam `IsEip8131Enabled` is `false`, `25_Amsterdam.cs:11-33`). `CalculateBlockGas` (`TransactionProcessor.cs:2155-2168`) and `RefundOnTopLevelHalt` (`:1899-1915`) compute `Eip8037BlockGasInclusionCheck.CalculateBlockExecutionGas(preRefundGas, blockStateGas, floorGas) = Math.Max(preRefundGas.SaturatingSub(blockStateGas), floorGas)` (`Eip8037BlockGasInclusionCheck.cs:56-57`), while user `spentGasAfterFloor = Math.Max(operationGas, floorGasLong)` (`TransactionProcessor.cs:2082`).

## Cross-reference table

| Surface | Spec rule (`vendor/EIPs/EIPS/`) | geth | besu | erigon | evm2 (`reth`) | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| **1a. Sibling spill repayment (`EIPs#12265`)** | `d = min(reservoir, spill)` to `gas_left` on child success; `evm_state_gas_used` & EIP-7778 regular gas unchanged (`eip-8037.md:192-205`) | `GasBudget.Absorb` (`gascosts.go:286-289`) | `settleStateGasOnChildSuccess` (`MessageFrame.java:1340-1349`) | `mergeChildStateGas` (`interpreter.go:319-338`) | `absorb_returned_reservoir` (`gas.rs:241-247, 480`) | `repay_state_gas_spill` (`vm.rs:2241-2271`) | `RepayStateGasSpill` (`EthereumGasPolicy.cs:198-209`) |
| **1b. Negative child delta rollback** | `net < 0` restores `R_entry` and increases `evm_state_gas_used` (`eip-8037.md:170-178`) | Signed `UsedStateGas` (`gascosts.go:210, 233`) | `UndoScalar` rollback (`TxContext.java:60-61`) | `handleFrameRevert` (`evm.go:228-231`) | `rollback_state_gas` (`gas.rs:392-400`) | `refill_frame_state_gas` (`vm.rs:2302-2337`) | `RemoveAdvancedStateGasRefund` + `RestoreChildStateGas*` (`VirtualMachine.cs:621-622, 1291-1292`) |
| **2a. Halt burns mid-exec credits (`nethermind#12964`)** | Rollback then `gas_left = 0`; spilled credits burned (`eip-8037.md:209-211`) | `ExitHalt` (`gascosts.go:240-246`), `DrainExecution` (`state_transition.go:898, 955`) | `exceptionalHalt` (`AbstractMessageProcessor.java:165-181`), `refundRolledBackStateGas` (`MainnetTransactionProcessor.java:552-562`) | `handleFrameRevert` (`evm.go:236-245`), `RefillTopLevelGas` (`runtime_gas.go:122-134`) | `settle_gas` (`gas.rs:454-456`), `settle_initial_frame_gas` (`ethereum/mod.rs:736-750`) | `handle_opcode_error` (`execution_handlers.rs:115-125`), `vm.rs:4274-4282` | `RestoreChildStateGasOnHalt` (`EthereumGasPolicy.cs:226-232`), `CompleteEip8037Halt` (`TransactionProcessor.cs:1792-1825`) |
| **2b. Failed value call to empty precompile (`revm#3820`, `ethrex#7810`)** | Refill `183,600` LIFO; burn spilled part on top-level halt (`eip-8037.md:146`; `eip-2780.md:96`) | `opCall` (`instructions.go:775-777`), `executeCall` (`state_transition.go:943-957`) | `AbstractCallOperation` (`:365`) / `V2` (`:353`), `MainnetTransactionProcessor.java:552-562` | `opCall` (`instructions.go:1274-1279`), `RefillTopLevelGas` (`runtime_gas.go:122-134`) | `merge_call_gas` (`system.rs:125-130, 162-164`), `ethereum/mod.rs:736-750` | `refund_new_account_state_gas` (`system.rs:1654-1842, 2112`), `vm.rs:4274-4282` | `ExecutePrecompile` (`VirtualMachine.cs:1497-1517`), `RunFrames:627-632`, `UnwindHaltedChild:1275-1278`, `TransactionProcessor.cs:491-499` |
| **3. Failed `CALLCODE` refund target (`besu#11107`)** | Inspect recipient (`self`), never code target (`eip-8037.md:135, 146`) | `opCallCode` (`instructions.go:782-816`), no refund | `getRecipientAddress()` (`AbstractCallOperation.java:365`, `V2:353`) | `opCallCode` (`instructions.go:1326-1329`), no refund | `kind == MessageKind::Call` (`system.rs:212, 371`) | `new_account_charged = false` (`system.rs:618`) | `target = ExecutingAccount` (`EvmInstructions.Call.cs:167-169, 221`) |
| **4. `SSTORE` refill ordering (`geth#36089`)** | Exec gas charged before `97,920` refill (`eip-8037.md:129, 219-221`) | `chargeDynamicGas` (`interpreter.go:309-323`) | `SStoreOperation.java:115-151`, `V2:113-136` | `interpreter.go:759-765`, `vm_run_gen.go:978-984` | `instructions/host.rs:69, 86, 92, 97-98` | `stack_memory_storage_flow.rs:456-463, 649-656` (TCO bails Amsterdam+ `:4409`) | `EvmInstructions.Storage.cs:578, 599, 703, 763` |
| **5a. Calldata floor base anchor (`EIPs#11908`)** | `{12k, 15k, 21k, 24k}` + `64 × (data + 20a + 32k)` (`eip-2780.md:143`) | `FloorDataGas` (`state_transition.go:166-259`) | `AmsterdamGasCalculator.java:184-197, 247-263` | `CalcIntrinsicGas` (`intrinsic_gas.go:113-132, 230-298`) | `intrinsic_and_floor_gas` (`ethereum/mod.rs:897-972`) | `get_min_gas_used` (`utils.rs:1375-1408, 1604-1632`) | `EthereumGasPolicy.cs:819-829, 875-910`, `IntrinsicGasCalculator.cs:160-167` |
| **5b. Block exec gas settlement** | `max(gas_before_refund - tx_state, floor)` (`eip-8037.md:275-280`) | `settleGas` (`state_transition.go:1081-1087`) | `TransactionGasAccounting.java:90-105` | `txn_executor.go:597` | `evm/tx.rs:134-142` | `default_hook.rs:443-458`, `mod.rs:12069-12076` | `Eip8037BlockGasInclusionCheck.cs:56-57`, `TransactionProcessor.cs:1912, 2165` |

## Empirical tests

### Executable F-vectors (for cross-client differential fuzzing)

#### F1: Cross-frame sibling spill repayment & EIP-7778 block gas neutrality (`EIPs#12265`)
- **Pre-state:** Amsterdam fork (`CPSB = 1,530`). Sender `S` (`balance = 100 ETH`), Parent `P`, Target `T` (`6000...` dispatch on `CALLDATASIZE`: `0 -> SSTORE(0,1); STOP`, `1 -> SSTORE(0,0); STOP`, `2 -> SSTORE(0,0); REVERT(0,0)`, `3 -> SSTORE(0,0); INVALID`; concrete bytecode `368015601b578060011460235780600214602b57506000600055fe5b506001600055005b506000600055005b50600060005560006000fd`). `P` calls `T(len=0, gas=200000)`, records `GAS -> mem[0]`, calls `T(len=1, gas=200000)`, records `GAS -> mem[32]`, and returns `mem[0..64]`.
- **Trigger:** Tx `from=S, to=P, value=0, gas=500,000` (`R0 = 0`, all state gas spills).
- **Per-client expected outcome:** All 6 clients succeed with `gasAfterA = 371,925`, `gasAfterB = 469,559` (`+97,634`), `block_state_gas = 0`, `block_execution_gas = 30,456` (pre-refund), `receipt.gas_used = 24,365` (after `6,091` capped refund), and `T.storage[0] = 0`.
- **Divergence claim:** Any client omitting sibling spill repayment yields `gasAfterB < gasAfterA` (wrong return data / observable `GAS` split); any client mis-accounting cumulative spill distorts `header.gas_used` by `97,920`.

#### F2: Reverting / halting sibling after negative child state-gas delta (`UsedStateGas < 0`)
- **Pre-state:** Same `S`, `P`, `T` as F1. Variant (a): `gas=500,000`, `P` invokes `T(len=0)` (spills `97,920`) then `T(len=2)` (clears slot 0, `UsedStateGas = -97,920`, then `REVERT`). Variant (b): `gas = 16,777,216 + 200,000` (`R0 = 200,000`), `P` invokes `T(len=0)` (reservoir drops to `102,080`) then `T(len=3, gas=50000)` (reservoir rises to `200,000`, then `INVALID`).
- **Trigger:** Tx `from=S, to=P, value=0`.
- **Per-client expected outcome:** All 6 clients preserve `T.storage[0] = 1` and `block_state_gas = 97,920`. In (a), `gasAfterB = 371,613 < gasAfterA = 371,925` (no spill repaid). In (b), child B's `50,000` gas burns (`block_execution_gas = 80,289`), `R_entry = 102,080` returns unspent (not `200,000`), and `receipt.gas_used = 178,209`.
- **Divergence claim:** Any client clamping signed `UsedStateGas` at `0` or failing to restore `R_entry` leaves `block_state_gas == 0` or over-refunds `97,920` reservoir gas, splitting state/receipt/header roots.

#### F3: Exceptional-halt burning of mid-execution `SSTORE` spill refill (`nethermind#12964`)
- **Pre-state:** Contract `C` with bytecode `60016000556000600055fe` (`SSTORE(0,1); SSTORE(0,0); INVALID`). Variant (a): Parent `P` calls `C` with `gas=200,000`, `tx.gas=500,000` (`R0 = 0`). Variant (b): Direct top-level call to `C` with `tx.gas = 16,777,216 + 50,000` (`R0 = 50,000`, so `SSTORE(0,1)` spills `47,920`).
- **Trigger:** Tx `from=S, to=P` (a) or `to=C` (b), `value=0`.
- **Per-client expected outcome:** All 6 clients report `block_state_gas = 0`. In (a), full `200,000` child gas burns (`gBefore - gAfter = 203,032`, `receipt.gas_used = block_execution_gas = 218,058`). In (b), all `16,777,216` execution gas (including refilled `47,920`) burns and only `R0 = 50,000` returns (`receipt.gas_used = block_execution_gas = 16,777,216`).
- **Divergence claim:** Preserving mid-execution refills across halt undercharges by `97,920` (a) or `47,920` (b), diverging receipt `cumulative_gas_used`, sender balance, and `header.gas_used`.

#### F4: Failing value-bearing `CALL` vs `CALLCODE` to empty precompile `0x09` (`revm#3820`, `ethrex#7810`, `besu#11107`)
- **Pre-state:** Precompile `0x09` (Blake2f) is EIP-161 empty (`balance=0, nonce=0, code=""`). Variant (a): Parent `P` (`balance = 100 ETH`) executes `CALL(50000, 0x09, 1, 0, 1, 0, 0)` (1-byte invalid input). Variant (b): Top-level tx `to=0x09, value=1, data=0x00, gas=16,777,216 + 100,000` (`R0 = 100,000`). Variant (c): `P` executes `SSTORE(0,1)` (spills `97,920`) then `CALLCODE(50000, 0x09, 1, 0, 1, 0, 0)`.
- **Trigger:** Tx `from=S` with `gas=500,000` for (a)/(c) and `16,877,216` for (b).
- **Per-client expected outcome:** All 6 clients leave `0x09` empty. In (a), `CALL` returns `0`, `183,600` refunds LIFO to `P`'s `gas_left` (`delta = 61,432`), `block_state_gas = 0`. In (b), tx halts with `block_state_gas = 0`, `receipt.gas_used = block_execution_gas = 16,777,216` (`83,600` spilled burned, `R0 = 100,000` returned). In (c), `CALLCODE` returns `0` with no state-gas refund (`block_state_gas = 97,920`, `delta = 61,432`).
- **Divergence claim:** Omitting precompile-with-value refund leaves `block_state_gas = 183,600` in (a)/(b); inspecting `codeAddress` on `CALLCODE` spuriously credits `+183,600` in (c).

#### F5: `SSTORE` refill ordering at exact `2,300` stipend sentry (`geth#36089`)
- **Pre-state:** Parent `P` executes `SSTORE(0,1)` (spills `97,920`), then `DELEGATECALL(2306, C, 0, 0, 0, 0)` where `C` is `600060005500` (`PUSH1 0; PUSH1 0; SSTORE; STOP`), entering `SSTORE(0,0)` with `gas_left == 2,300`.
- **Trigger:** Tx `from=S, to=P, value=0, gas=500,000`.
- **Per-client expected outcome:** All 6 clients halt `C` with OOG (`DELEGATECALL` pushes `0`), keep `P.storage[0] = 1`, and report `block_state_gas = 97,920` (no `97,920` refill leaked).
- **Divergence claim:** Applying `0 -> 1 -> 0` state refill before execution-gas checks corrupts `block_state_gas` and `gas_left`.

#### F6: Amsterdam calldata floor base anchor & EIP-7778/8037 settlement (`EIPs#11908`)
- **Pre-state:** Sender `S` (`100 ETH`), contract `T` (`600160005500`: `SSTORE(0,1); STOP`).
- **Trigger:**
  - (a) Self-transfer `from=S, to=S, value=1, data=0x00*100, gas=18,400`.
  - (b) Zero-value call `from=S, to=T, value=0, data=0x00*500, gas=500,000` (`floor = 15,000 + 32,000 = 47,000`).
  - (c) Create `from=S, to=nil, value=0, data=0x00*100` at `gas=30,399` and `gas=300,000` (`floor = 24,000 + 6,400 = 30,400`).
- **Per-client expected outcome:** All 6 clients accept (a) at `18,400` (`receipt = block_exec = 18,400`); settle (b) with `block_state = 97,920`, `block_exec = 47,000` (state gas does not discount floor), `receipt.gas_used = 127,026`, `header.gas_used = 97,920`; reject (c) at `30,399` (`ErrFloorDataGas`) and settle (c) at `300,000` with `block_state = 183,600`, `block_exec = 30,400`, `receipt.gas_used = 208,008`.
- **Divergence claim:** Anchoring on flat `12,000` accepts (c) at `30,399` and drops `block_exec` to `24,408`; anchoring on legacy `21,000` rejects (a) at `18,400` and mis-prices (b)/(c); flooring total gas instead of execution gas drops (b)'s `block_exec` from `47,000` to `29,106`.

### Verification probe run (`vendor/go-ethereum`)

Probe: [`items/206/probe/check_eip8037_spill_floor.go`](probe/check_eip8037_spill_floor.go), executed via:

```text
cd vendor/go-ethereum && go run ../../items/206/probe/check_eip8037_spill_floor.go
```

Observed output (`exit 0`):

```text
=== Surface 1: Cross-frame sibling spill repayment (EIPs#12265) & negative child UsedStateGas ===
  PASS  1A tx succeeded (err=<nil> vmerr=<nil>)
  PASS  1A sibling B repays parent spilled gas_left (gasAfterB > gasAfterA) (gasAfterA=371925 gasAfterB=469559 delta=+97634)
  PASS  1A net block state gas is 0 (got=0 want=0)
  PASS  1A EIP-7778 neutrality (user UsedGas = blockExec - cappedRefund) (got=24365 want=24365)
  PASS  1A blockExec < 50,000 (97,920 state gas did NOT leak into blockExec) (blockExec=30456 userUsedGas=24365 refund=6091)
  PASS  1A storage slot 0 cleared (slot0=0x0000000000000000000000000000000000000000000000000000000000000000)
  PASS  1B tx succeeded (err=<nil> vmerr=<nil>)
  PASS  1B child B reverted (status=0) (got=0 want=0)
  PASS  1B reverted child B did NOT repay parent gas_left (gasAfterB < gasAfterA) (gasAfterA=371925 gasAfterB=371613)
  PASS  1B block state gas remains 97,920 (negative child delta rolled back) (got=97920 want=97920)
  PASS  1B storage slot 0 stays 1 (slot0=0x0000000000000000000000000000000000000000000000000000000000000001)
  PASS  1C tx succeeded (err=<nil> vmerr=<nil>)
  PASS  1C child B halted (status=0) (got=0 want=0)
  PASS  1C block state gas remains 97,920 (halted child restored R_entry=102,080) (got=97920 want=97920)
  PASS  1C user UsedGas == blockExec + 97,920 (got=178209 want=178209)
  PASS  1C child B's 50,000 gas burned in blockExec (blockExec=80289)

=== Surface 2: Exceptional-halt credit burn (nethermind#12964) & failing precompile with value ===
  PASS  2A tx succeeded (err=<nil> vmerr=<nil>)
  PASS  2A child halted (status=0) (got=0 want=0)
  PASS  2A block state gas is 0 (got=0 want=0)
  PASS  2A full 200,000 child gas burned (refilled 97,920 credit NOT returned to parent) (gBefore=484998 gAfter=281966 delta=203032)
  PASS  2A user UsedGas == blockExec (no reservoir credit leaked) (got=218058 want=218058)
  PASS  2B top-level tx halted (err=<nil> vmerr=invalid opcode: INVALID)
  PASS  2B block state gas is 0 (got=0 want=0)
  PASS  2B user UsedGas == MaxTxGas (spilled 47,920 burned, only R0=50,000 returned) (got=16777216 want=16777216)
  PASS  2B blockExec == MaxTxGas (got=16777216 want=16777216)
  PASS  2C tx succeeded (err=<nil> vmerr=<nil>)
  PASS  2C precompile call failed (status=0) (got=0 want=0)
  PASS  2C block state gas is 0 (183,600 NEW_ACCOUNT refunded) (got=0 want=0)
  PASS  2C blake2f 0x09 remains empty (empty=true)
  PASS  2C spilled 183,600 NEW_ACCOUNT refunded LIFO to parent gas_left (gBefore=484998 gAfter=423566 delta=61432)
  PASS  2D top-level precompile tx halted (err=<nil> vmerr=invalid input length)
  PASS  2D block state gas is 0 (183,600 refunded) (got=0 want=0)
  PASS  2D blake2f 0x09 remains empty (empty=true)
  PASS  2D user UsedGas == MaxTxGas (spilled 83,600 burned by DrainExecution, only R0=100,000 returned) (got=16777216 want=16777216)
  PASS  2D blockExec == MaxTxGas (got=16777216 want=16777216)

=== Surface 3: Failed CALLCODE with value to empty target (besu#11107) ===
  PASS  3 tx succeeded (err=<nil> vmerr=<nil>)
  PASS  3 CALLCODE failed (status=0) (got=0 want=0)
  PASS  3 block state gas remains 97,920 (no spurious -183,600 CALLCODE refund) (got=97920 want=97920)
  PASS  3 parent gas_left decreased by ~61,400 (not inflated by +183,600) (gBefore=374972 gAfter=313540 delta=61432)

=== Surface 4: SSTORE inline refill ordering (geth#36089) ===
  PASS  4A tx succeeded (err=<nil> vmerr=<nil>)
  PASS  4A child SSTORE at gas_left==2300 halted OOG (status=0) (got=0 want=0)
  PASS  4A block state gas remains 97,920 (no leaked refill) (got=97920 want=97920)
  PASS  4A slot 0 remains 1 (slot0=0x0000000000000000000000000000000000000000000000000000000000000001)
  PASS  4B GasBudget.Charge fails when ExecutionGas(50) < cost(100) (ok=false)
  PASS  4B StateGas remains 0 after failed charge (got=0 want=0)
  PASS  4B UsedStateGas remains 97,920 after failed charge (usedStateGas=97920)

=== Surface 5: Calldata floor base anchor & EIP-7778/8037 settlement (EIPs#11908) ===
  PASS  5A self-transfer value=0 (base=12,000) (got=18400 want=18400)
  PASS  5A self-transfer value=1 (base=12,000) (got=18400 want=18400)
  PASS  5A zero-value call (base=15,000) (got=21400 want=21400)
  PASS  5A value call (base=21,000) (got=27400 want=27400)
  PASS  5A CREATE value=0 (base=24,000, excl initcode) (got=30400 want=30400)
  PASS  5A CREATE value=1 (base=24,000, no value surcharge) (got=30400 want=30400)
  PASS  5A zero-val call + EIP-7981 access list (1 addr, 2 keys) (got=26776 want=26776)
  PASS  5B tx succeeded (err=<nil> vmerr=<nil>)
  PASS  5B blockState == 97,920 (got=97920 want=97920)
  PASS  5B blockExec == 47,000 (floor binds execution dim despite 127,026 total) (got=47000 want=47000)
  PASS  5B user UsedGas == 127,026 (29,106 exec + 97,920 state > 47,000 floor) (got=127026 want=127026)
  PASS  5B header block_gas_used == max(47,000, 97,920) == 97,920 (got=97920 want=97920)
  PASS  5C self-transfer accepted at gasLimit=18,400 (< 21,000) (err=<nil> vmerr=<nil>)
  PASS  5C user UsedGas == 18,400 (got=18400 want=18400)
  PASS  5C blockExec == 18,400 (got=18400 want=18400)
  PASS  5D CREATE rejected at gasLimit=30,399 with ErrFloorDataGas (err=insufficient gas for floor data gas cost: have 30399, want 30400)
  PASS  5D CREATE succeeded at gasLimit=300,000 (err=<nil> vmerr=<nil>)
  PASS  5D CREATE blockState == 183,600 (NEW_ACCOUNT) (got=183600 want=183600)
  PASS  5D CREATE blockExec == 30,400 (24k base + 6.4k floor > 24,408 intrinsic) (got=30400 want=30400)
  PASS  5D CREATE user UsedGas == 208,008 (got=208008 want=208008)

SUMMARY: 66 checks, 0 failures
```

## Conclusion

All six production Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) are **source-code-aligned (`impact: none`)** at the 2026-12-13 Amsterdam pins across all five audited post-devnet-6 EIP-8037 surfaces:

1. Cross-frame sibling spill repayment (`EIPs#12265`) and negative-delta child rollback preserve exact `R_entry`, `GAS`, `evm_state_gas_used`, and EIP-7778 block execution gas neutrality in all six clients.
2. Exceptional halts burn mid-execution `SSTORE` spill refills (`nethermind#12964`), and failing nested or top-level value calls to empty precompiles refill `183,600` LIFO while burning any spilled portion on top-level halt (`revm#3820`, `ethrex#7810`).
3. Failed `CALLCODE` operations inspect the caller/self recipient and never issue spurious `NEW_ACCOUNT` state-gas refunds (`besu#11107`).
4. `SSTORE` enforces execution-gas charges before any inline `97,920` state-gas refill (`geth#36089`).
5. Amsterdam `floorDataGas` is uniformly anchored on EIP-2780's decomposed `{12,000, 15,000, 21,000, 24,000}` base plus EIP-7976/7981 `64 gas/byte`, and binds block execution gas pre-refund via `max(tx_gas_used_before_refund - tx_state_gas, floorDataGas)` (`EIPs#11908`).

Full six-client differential execution of F1–F6 remains queued for the decoupled fuzzing pipeline to advance this item from `source-code-reviewed` to `fuzzed`.
