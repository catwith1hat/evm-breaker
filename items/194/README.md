---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [58, 59, 86, 90, 107, 168, 174, 176, 192]
eips: [EIP-1153, EIP-2935, EIP-4788, EIP-4895, EIP-7002, EIP-7251, EIP-7702, EIP-7928, EIP-8037, EIP-8038, EIP-8282]
splits: [geth, erigon, reth, ethrex, nethermind]
# main_md_summary: System-call isolation splits across four crafted-state surfaces: nethermind parallel-BAL transient-storage leak, geth/erigon/ethrex/reth delegated-syscall warming and Amsterdam target-access gas, and ethrex zero BLOBBASEFEE/BASEFEE and SYSTEM_ADDRESS BAL suppression
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 194: System-call isolation — EIP-1153 transient storage, coinbase==system-contract, call ordering, and delegated system contracts

## Summary

We audited all six Ethereum execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) across six system-call isolation surfaces spanning EIP-4788, EIP-2935, EIP-4895, EIP-7002, EIP-7251, and EIP-8282 under Prague/Osaka and Glamsterdam (Amsterdam: EIP-7928, EIP-8037, EIP-8038). Two surfaces show complete 6-of-6 convergence — `feeRecipient (coinbase) == system_contract` (Surface 2, mainnet-proposer reachable) and pre-block/post-block ordering across both block validation and payload building (Surface 3) — as well as non-fatal pre-execution revert BAL read retention (Surface 6a). Four surfaces exhibit concrete, source-confirmed divergences (`splits: [geth, erigon, reth, ethrex, nethermind]`; only `besu` aligns across all six):

1. **Surface 1 (`nethermind`, default parallel BAL mode):** `BlockAccessListBasedWorldState.Commit` is an empty no-op that does not reset `_transientStorageProvider`, and `ParallelTxProcessorWithWorldStateManager.Get` returns the cached `_inUse[idx]` without re-running `Setup()`, leaking EIP-1153 transient storage from EIP-4788 into EIP-2935 (BAL index `0`) and across EIP-7002 → EIP-7251 → EIP-8282 (BAL index `N+1`).
2. **Surface 4 (`geth`, `erigon`, `ethrex`, `reth`/`evm2`, plus pre-Amsterdam `nethermind`):** Under Amsterdam, an EIP-7702 delegated system contract (`0xef0100<target>`) splits four ways: `besu` and `nethermind` warm `<target>` and charge EIP-8038/EIP-2780 account-access gas (`3,000` cold / `100` warm, with `coinbase` prewarmed); `evm2`/`reth` charges `3,000` cold even when `<target> == coinbase` or a precompile because `execute_system_call` only prewarms `system_contract_address`; `ethrex` warms `<target>` but returns early before the Amsterdam access charge; `geth` and `erigon` neither warm `<target>` nor charge access gas (and `erigon` also never clears `ts.accessList` between consecutive system calls).
3. **Surface 5 (`ethrex`):** `generic_system_contract_levm` hardcodes `base_fee_per_gas: U256::zero()` and leaves `base_blob_fee_per_gas` defaulted to `0`, so `BLOBBASEFEE` and `BASEFEE` inside system calls return `0` instead of the block header's real values.
4. **Surface 6b (`ethrex`):** `generic_system_contract_levm` wraps the entire `VM::execute()` inside `recorder.enter_system_call()` / `exit_system_call()`, dropping `SYSTEM_ADDRESS` from the BAL even when system bytecode explicitly executes `BALANCE(CALLER)`.

Because canonical deployed system contracts do not use `TSTORE`/`TLOAD`, `BLOBBASEFEE`, `BALANCE(CALLER)`, or `0xef0100` delegations, all confirmed divergences require crafted system-contract state (`impact: synthetic-state`). A live Go verification probe against `vendor/go-ethereum` (`items/194/probe/check_syscall_isolation.go`) passes 30/30 assertions, empirically confirming geth's Surface 4 divergence (`entryGas=29,999,998`, `BALANCE(target)=3000`, `BALANCE(coinbase)=3000`, `BALANCE(0x0)=100`) and geth's alignment on Surfaces 1, 2, 3, 5, and 6.

## Question

When an execution client runs protocol system calls (pre-block EIP-4788 and EIP-2935 at BAL index `0`; post-block EIP-4895 withdrawals followed by EIP-7002, EIP-7251, and EIP-8282 builder deposit/exit at BAL index `N+1`), do all six clients isolate execution state identically across:

1. **EIP-1153 transient storage clearing** before every system call: (a) 4788 → 2935, (b) pre-exec → tx 0, (c) last user tx → 7002, (d) 7002 → 7251 → 8282 deposit → 8282 exit?
2. **`feeRecipient (coinbase) == system_contract`** without snapshotting/restoring coinbase or clobbering storage/balance updates?
3. **Pre-block and post-block ordering** (4788 before 2935; 4895 withdrawals before 7002 → 7251 → 8282 deposit → 8282 exit) across both block validation and payload building?
4. **EIP-7702 delegated system contracts**: delegation resolution, target warming, and Amsterdam target-access gas (`3,000` cold / `100` warm under EIP-8038 + EIP-2780)?
5. **`COINBASE` and `BLOBBASEFEE` opcodes** inside system calls returning the block's real beneficiary and blob base fee?
6. **Non-fatal pre-exec (4788/2935) BAL read retention on revert** and **explicit `BALANCE(SYSTEM_ADDRESS)` inside system bytecode** entering the BAL per EIP-7928?

Normative references in `vendor/EIPs/EIPS/`: `eip-1153.md` ("Transient storage is private to the contract that owns it ... discarded after every transaction"), `eip-4788.md` / `eip-2935.md` (system call from `SYSTEM_ADDRESS` with `30_000_000` gas), `eip-8282.md` (request ordering `0x00`..`0x04` after withdrawals), and `eip-7928.md` ("`SYSTEM_ADDRESS` MUST NOT be included unless it experiences state access itself", and "All accessed addresses and storage slots MUST be recorded even when calls revert").

## Hypotheses

- **H1 (Transient-storage leakage across shared-index system calls):** Clients that reuse a per-BAL-index world state or transaction state across 4788→2935 (index `0`) or 7002→7251→8282 (index `N+1`) may omit transient-storage reset between calls that share an index.
- **H2 (Coinbase clobbering when `coinbase == system_contract`):** Any client that snapshots/restores `coinbase` or mishandles multi-index BAL merging when `header.coinbase` equals a system contract address will lose either fee credits or system-contract mutations on mainnet blocks proposed by a consenting proposer.
- **H3 (Pre/post-block ordering drift between validation and payload building):** Payload builders often duplicate block-assembly hooks and may invert 4788/2935 or run 4895 withdrawals after EIP-7002/7251/8282.
- **H4 (Delegated system-contract warming & Amsterdam target-access charge):** System-call fast paths that bypass normal top-level transaction dispatch (`stateTransition`, `HandleRuntimeCall`, `prepare_execution`) may follow `0xef0100<target>` bytecode resolution while omitting target warming, `coinbase` prewarming, or the Amsterdam `3,000`/`100` target-access gas deduction.
- **H5 (Zeroed block-environment fees in system-call constructors):** Custom `Environment`/`BlockContext` builders for system calls that zero gas price may accidentally zero `BLOBBASEFEE` or `BASEFEE` (or `COINBASE`).
- **H6 (Over-broad `SYSTEM_ADDRESS` BAL filtering or revert-read loss):** Clients suppressing `SYSTEM_ADDRESS` via a coarse flag spanning bytecode execution will wrongly strip explicit `BALANCE(CALLER)` reads from the BAL, and clients rolling back BAL state too aggressively on 4788/2935 revert will drop reads.

## Findings

### geth

- **S1 (Transient storage) — Pass:** Every system call (`ProcessBeaconBlockRoot`, `core/state_processor.go:417`; `ProcessParentBlockHash`, `:453`; `ProcessWithdrawals`, `:258`; `processRequestsSystemCall`, `:526`) calls `evm.StateDB.Prepare(...)`, which executes `s.transientStorage = newTransientStorage()` (`core/state/statedb.go:1599`). User transactions also call `Prepare`, isolating all four boundaries (a)–(d).
- **S2 (`coinbase == system_contract`) — Pass:** Neither `PreExecution` nor `PostExecution` snapshots or restores coinbase. `bal.Merge` (`core/types/bal/bal.go:158-195`) merges per-index `StorageWrites` and `BalanceChanges` independently.
- **S3 (Ordering) — Pass:** `PreExecution` (`core/state_processor.go:187-193`) runs EIP-4788 then EIP-2935. `PostExecution` (`:209-238`) runs `ProcessWithdrawals` (4895), then `ParseDepositLogs` (6110), `ProcessWithdrawalQueue` (7002), `ProcessConsolidationQueue` (7251), `ProcessBuilderDepositQueue` (8282 deposit), and `ProcessBuilderExitQueue` (8282 exit). Shared by `Process`, `processParallel` (`core/state_processor_parallel.go:229,313`), and payload building (`miner/worker.go:227,363`). (Only the test-only `core/chain_makers.go:382-409` helper carries a TODO reversing 2935/4788 around test callbacks.)
- **S4 (Delegated system contract) — DIVERGES:** System calls invoke `evm.Call` directly (`core/state_processor.go:423,459,529`), bypassing `stateTransition` and `chargeCallRecipientEIP2780` (`core/state_transition.go:1039-1053`). Inside `evm.Call` (`core/vm/evm.go:314`), `evm.resolveCode(addr)` (`:712-722`) parses the `0xef0100<target>` designator and calls `evm.StateDB.GetCode(target)` (recording `target` in the BAL), **but never calls `AddAddressToAccessList(target)` and never charges the Amsterdam EIP-8038/2780 target-access cost (`3,000` cold / `100` warm)**. In addition, `Prepare` receives `common.Address{}, common.Address{}` (`state_processor.go:417,453,526`), warming `0x00..00` instead of real `header.Coinbase`:

```go
// vendor/go-ethereum/core/state_processor.go:526-529
evm.StateDB.Prepare(evm.GetRules(), common.Address{}, common.Address{}, nil, nil, nil)
evm.StateDB.SetTxContext(common.Hash{}, 0, blockAccessIndex)
evm.StateDB.AddAddressToAccessList(addr)
ret, _, err := evm.Call(msg.From, *msg.To, msg.Data, gasBudget, common.U2560)
```
- **S5 (`COINBASE` / `BLOBBASEFEE`) — Pass:** `NewEVMBlockContext` (`core/evm.go:42-85`) populates real `Coinbase`, `BaseFee`, and `BlobBaseFee` (`eip4844.CalcBlobFee`) for both block validation and `miner/worker.go:382`.
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — Pass:** `getStateObject` (`core/state/statedb.go:658-660`) and `GetCommittedState` (`core/state/state_object.go:186-188`) write reads directly to non-journaled `stateAccessList`; `RevertToSnapshot` (`core/vm/evm.go:330`) drops writes while retaining reads, and `ProcessBeaconBlockRoot`/`ProcessParentBlockHash` (`state_processor.go:427-430,463-466`) ignore `err` and merge the BAL. `evm.Call` skips `CanTransfer`/`Transfer` when `isSystemCall(caller)` (`core/vm/evm.go:288-308`), so `SYSTEM_ADDRESS` is absent unless bytecode executes `opBalance(CALLER)` (`core/vm/instructions.go:253`), which calls `GetBalance` → `getStateObject` → `AccountRead`.

### besu

- **S1 (Transient storage) — Pass:** Every `SystemCallProcessor.createMessageFrame` (`ethereum/core/.../systemcall/SystemCallProcessor.java:220-269`) builds a fresh root `MessageFrame` (`evm/.../frame/MessageFrame.java:2288-2303`) backed by a fresh `TxContext.forTransaction` with an empty `TransientStorage`.
- **S2 (`coinbase == system_contract`) — Pass:** No coinbase snapshot/restore exists. `AccessLocationTracker` (`sharedIndex=true`, `AccessLocationTracker.java:46-50,214-280`) captures `indexStartAccounts` once per shared BAL index and preserves concurrent fee credits and system-contract mutations.
- **S3 (Ordering) — Pass:** `PraguePreExecutionProcessor.java:58-64` delegates to `super.process` (EIP-4788 in `CancunPreExecutionProcessor.java:33-52`) before EIP-2935. Both `AbstractBlockProcessor.java:398-437` and `AbstractBlockCreator.java:323-355` run `WithdrawalsProcessor` before `RequestProcessorCoordinator`, whose `ImmutableSortedMap.naturalOrder()` iterates `RequestType.java:18-28` (`DEPOSIT`, `WITHDRAWAL`, `CONSOLIDATION`, `BUILDER_DEPOSIT`, `BUILDER_EXIT`).
- **S4 (Delegated system contract) — Spec-aligned (Pass):** `SystemCallProcessor.java:226-228,256-259,274-275,286-314` resolves delegation via `CodeDelegationHelper.getTarget` (recording `target` in BAL at `CodeDelegationHelper.java:116`), prewarms `miningBeneficiary` on Amsterdam (`:264-266`) plus `contract` (`MessageFrame.java:2290`), warms `target` (`frame.warmUpAddress(target) || gasCalculator.isPrecompile(target)` at `:307`), and on Amsterdam (`gasCalculator.stateGasCostCalculator().isActive()`) deducts `getWarmStorageReadCost()` (`100`) or `getColdAccountAccessCost()` (`3,000`, `AmsterdamGasCalculatorTest.java:106`) via `frame.decrementRemainingGas` (`:308-313`):

```java
// vendor/besu/.../systemcall/SystemCallProcessor.java:305-314
private static void accessDelegationTarget(
    final MessageFrame frame, final Address target, final GasCalculator gasCalculator) {
  final boolean wasWarm = frame.warmUpAddress(target) || gasCalculator.isPrecompile(target);
  if (gasCalculator.stateGasCostCalculator().isActive()) {
    frame.decrementRemainingGas(
        wasWarm
            ? gasCalculator.getWarmStorageReadCost()
            : gasCalculator.getColdAccountAccessCost());
  }
}
```
- **S5 (`COINBASE` / `BLOBBASEFEE`) — Pass:** Both `AbstractBlockProcessor.java:189,215-234` and `AbstractBlockCreator.java:280-293` pass real `miningBeneficiary` and `blobGasPrice` into `BlockProcessingContext` → `SystemCallProcessor.java:237,242`.
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — Pass:** `SystemCallProcessor.java:173-197` executes inside child `systemCallUpdater.updater()`; on revert `systemCallUpdater.commit()` is skipped while `applyAccessLocationTracker` (`:191`) runs unconditionally. `SYSTEM_ADDRESS` is never added internally, while bytecode `BALANCE(CALLER)` calls `BalanceOperation.java:64` → `AbstractOperation.getAccount` (`:100-106`) → `addTouchedAccount`.

### erigon

- **S1 (Transient storage) — Pass:** `sysCallContract` (`execution/protocol/block_exec.go:309-313`) explicitly calls `ts.ClearTransientStorage()` (or `defer ts.IsolateTransientStorage()()` for `constCall`), isolating 4788→2935 and 7002→7251→8282; `ts.Prepare` (`execution/state/transaction_state.go:2487`) clears before user txs.
- **S2 (`coinbase == system_contract`) — Pass:** No coinbase snapshot/restore; versioned `WriteSet` records `BalancePath` and `StoragePath` independently across `-1`, `0..N-1`, and `N`.
- **S3 (Ordering) — Pass:** `Merge.Initialize` (`execution/protocol/rules/merge/merge.go:473-486`) runs 4788 then 2935. `Merge.Finalize` (`:184-270`) runs 4895 withdrawals before 6110, 7002, 7251, 8282 deposit, and 8282 exit. Shared across `ExecuteBlockEphemerally`, `exec3_parallel.go`, `txtask.go`, and payload builder `builder/exec.go`.
- **S4 (Delegated system contract) — DIVERGES:** `sysCallContract` (`block_exec.go:273-323`) calls `evm.Call` directly, bypassing `HandleRuntimeCall` (`execution/protocol/runtime_gas.go:61-103`). `evm.call` (`execution/vm/evm.go:333`) invokes `ResolveCode(addr, evm.chainRules.IsPrague)` (`transaction_state.go:951-964`), which follows delegation and reads `ts.getCode(delegation)` (recording `delegation` in `ts.reads.code` for BAL), **but never warms `delegation` (or `contract` or `coinbase`) and never charges Amsterdam target-access gas (`3,000`/`100`)**. Moreover, `sysCallContract` never resets `ts.accessList`, so warm addresses/slots from EIP-4788 leak into EIP-2935 (and across 7002→7251→8282) on the shared `TransactionState`.
- **S5 (`COINBASE` / `BLOBBASEFEE`) — Pass:** `SysCallContractWithEVM` (`block_exec.go:269`) builds `NewEVMBlockContext` (`execution/protocol/evm.go:40-101`) with real `Coinbase` and `BlobBaseFee`.
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — Pass:** On revert, `evm.handleFrameRevert` (`execution/vm/evm.go:419-421`) reverts journal writes while `ts.reads` retains all `code`/`storage`/`balance` reads folded by `BlockAccessListBuilder.Add` (`execution/state/versionedio.go:2694-2771`). `evm.call` (`evm.go:394-405`) skips `Transfer` (and non-AuRa `TouchAccount`) for zero-value system calls, keeping `SYSTEM_ADDRESS` out of BAL unless bytecode executes `BALANCE(CALLER)` → `readBalance` → `rs.balance`. *(Minor note: `InitializeBlockExecutionWithHash`, `block_exec.go:400-410`, does not call `ts.StartAccessRecording()`, unlike `FinalizeBlockExecutionWithHash:381`, so `MarkAddressAccess` is a no-op during pre-exec, though `rs.code`/`rs.storage`/`rs.balance` still populate BAL for existing contracts.)*

### evm2

- **S1 (Transient storage) — Pass:** Every `evm.system_call` (`crates/evm2/src/evm/system.rs:124-143`) returns an `ExecutedTx` whose resolution paths (`detach`, `commit`, `discard`, `Drop`, `crates/evm2/src/evm/tx.rs:223-249,350-370`) invoke `self.evm.state.clear_transaction_state()` (`crates/evm2/src/evm/state/mod.rs:564-580`), clearing `transient_storage`, `prewarm_set`, `journal`, and `logs`.
- **S2 (`coinbase == system_contract`) — Pass:** No coinbase snapshot/restore; `BlockState` and `CacheDB` accumulate balance and storage deltas independently.
- **S3 (Ordering) — Pass:** `pre_execution_system_call_state_changes` (`crates/evm2/src/block/ethereum/execution.rs:272-305`) runs 4788 then 2935. `apply_post_execution_changes` (`crates/evm2/src/block/ethereum/mod.rs:323-358`) parses 6110 logs, applies `post_block_balance_state_changes` (4895 withdrawals), then runs `post_execution_system_call_state_changes` (`execution.rs:381-448`: 7002 → 7251 → 8282 deposit → 8282 exit). Shared by reth validation and payload building (`vendor/reth/crates/ethereum/payload/src/lib.rs:237`).
- **S4 (Delegated system contract) — Partial DIVERGENCE (`coinbase`/precompile target):** `execute_system_call` (`evm/system.rs:150-180`) routes through `prepare_initial_frame` (`crates/evm2/src/ethereum/mod.rs:603-633`), which follows EIP-7702 delegation, warms and BAL-loads the target, and under `EvmFeatures::EIP2780` (Amsterdam) charges `WARM_STORAGE_READ_COST` (`100`) + `cold_account_additional_cost` (`2,900`, `version/gas_params.rs:606` → `3,000` total) — matching `besu` and `nethermind` for a cold non-coinbase target. **However**, `execute_system_call` (`evm/system.rs:152`) only calls `self.state.prewarm(&system_contract_address)` and **omits `prewarm(&host.block.beneficiary)` and `warm_precompiles`** (unlike normal txs at `ethereum/mod.rs:474`). Consequently, if a delegated system contract delegates to `coinbase` (or a precompile) under Amsterdam, `evm2` charges **`3,000` cold** instead of **`100` warm** (and `BALANCE(COINBASE)` inside any Amsterdam system call pays `3,000` instead of `100`):

```rust
// vendor/evm2/crates/evm2/src/evm/system.rs:150-152
pub fn execute_system_call(&mut self, tx: SystemTx) -> HandlerResult<TxResult<T>> {
    let SystemTx { caller, system_contract_address, data, gas_limit, .. } = tx;
    self.state.prewarm(&system_contract_address);
```
- **S5 (`COINBASE` / `BLOBBASEFEE`) — Pass:** `vendor/reth/crates/ethereum/evm/src/lib.rs:412-453` (`evm_env` and `next_evm_env`) populate real `beneficiary` and `blob_basefee` via `block_env_with_blob_params`.
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — Pass:** `State::rollback` (`evm/state/mod.rs:891-933`) restores `present` and `slot.value.current` without removing loaded accounts/slots; `execute_system_call` (`block/ethereum/execution.rs:460-479`) accepts reverts for `BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS`, detaches `PendingState`, and streams unchanged loaded entries via `sink.account_read` / `sink.storage_read` (`evm/state/stream.rs:93,105`) into `BalContext`. `State::transfer` (`evm/state/mod.rs:758-762`) short-circuits on `value.is_zero()` without touching `from` (`SYSTEM_ADDRESS`), while explicit `BALANCE(CALLER)` loads `SYSTEM_ADDRESS` into `self.accounts` and emits `account_read`.

### ethrex

- **S1 (Transient storage) — Pass:** Each `generic_system_contract_levm` (`crates/vm/backends/levm/mod.rs:19626-19635`) calls `VM::new` with `pooled_substate = None` (`crates/vm/levm/src/vm.rs:1730`), constructing a fresh `Substate::initialize` (`:1976,6303`) with empty `transient_storage`. Pooled user-tx `Substate::reset_for_reuse` (`:6420-6458`) also invokes `clear_for_pool` (`:6363`), clearing `transient_storage` and `transient_journal`.
- **S2 (`coinbase == system_contract`) — Pass:** The prior coinbase backup/restore around system calls has been removed from `generic_system_contract_levm` (`backends/levm/mod.rs:19543-19644`).
- **S3 (Ordering) — Pass:** `prepare_block` (`backends/levm/mod.rs:19531-19539`) and `apply_system_calls` (`backends/mod.rs:352-369`) run 4788 then 2935. `execute_block` (`:12154-12164`), `execute_block_pipeline` (`:12373-12382`), and payload building (`payload.rs:2756-2757`) run `process_withdrawals` (4895) before `extract_all_requests_levm` (`:19673-19689`: 7002 → 7251 → 8282 deposit → 8282 exit).
- **S4 (Delegated system contract) — DIVERGES:** `DefaultHook::prepare_execution` (`crates/vm/levm/src/hooks/default_hook.rs:39-55`) returns early when `vm.env.is_system_call == true` after `set_bytecode_and_code_address(vm)?`, **completely skipping the Amsterdam delegation target-access gas charge (`:223-279`)**. Inside `set_bytecode_and_code_address` (`:994-1010`), `eip7702_get_code_opt` (`crates/vm/levm/src/utils.rs:762-788`) follows the delegation, warms `auth_address` (`:773`), and records it in BAL (`default_hook.rs:1004-1009`), **but `_eip7702_gas_consumed` is discarded (`:994`)**. Thus `ethrex` warms `<target>` (unlike `geth`/`erigon`) yet grants the full `30,000,000` gas budget without the `3,000`/`100` deduction (unlike `besu`/`evm2`/`nethermind`).
- **S5 (`COINBASE` / `BLOBBASEFEE`) — DIVERGES:** `generic_system_contract_levm` (`backends/levm/mod.rs:19554-19583`) passes real `coinbase: block_header.coinbase`, **but hardcodes `base_fee_per_gas: U256::zero()` (`:19571`, guarded by `debug_assert!` at `:19590-19593`) and omits `base_blob_fee_per_gas` (and `slot_number`), leaving them at `..Default::default()` = `0`**. `VM::new_with_root_stack` (`vm.rs:1955-2065`) moves `env` unmodified, and both `OpBlobBaseFeeHandler` (`opcode_handlers/block.rs:241-254`) and `tco_dispatch.rs:1999-2013` push `vm.env.base_blob_fee_per_gas` verbatim — returning `0` instead of the block's real blob base fee (`>= 1` wei on Cancun+; likewise `BASEFEE` returns `0`):

```rust
// vendor/ethrex/crates/vm/backends/levm/mod.rs:19568-19583
coinbase: block_header.coinbase,
timestamp: block_header.timestamp,
prev_randao: Some(block_header.prev_randao),
base_fee_per_gas: U256::zero(),
gas_price: U256::zero(),
block_excess_blob_gas: block_header.excess_blob_gas,
block_blob_gas_used: block_header.blob_gas_used,
block_gas_limit: block_header.gas_limit,
is_system_call: true,
config,
..Default::default() // base_blob_fee_per_gas = U256::zero()
```
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — DIVERGES on S6b:** For S6a, `beacon_root_contract_call`/`process_block_hash_history` (`backends/levm/mod.rs:19258-19308`) ignore EVM reverts and `BlockAccessListRecorder::restore` (`crates/common/types/block_access_list.rs:1506-1560`) drops writes while promoting reverted fresh storage writes back to `storage_reads` (`:1543-1546`) and keeping `touched_addresses`. **For S6b, however**, `generic_system_contract_levm` (`backends/levm/mod.rs:19621-19641`) wraps the entire `VM::new(...).execute()` between `recorder.enter_system_call()` and `recorder.exit_system_call()`. While `self.in_system_call == true`, `BlockAccessListRecorder` (`block_access_list.rs:1138-1156,1237-1242,1274-1278`) unconditionally drops `SYSTEM_ADDRESS` from `record_touched_address`, `extend_touched_addresses`, `record_balance_change`, and `record_nonce_change`, and the parallel BAL validator (`backends/levm/mod.rs:12418-12424`) skips `if canon.address == SYSTEM_ADDRESS { continue; }`. Explicit `BALANCE(CALLER)` inside system bytecode is therefore omitted from ethrex's BAL, diverging from EIP-7928 and all five other clients:

```rust
// vendor/ethrex/crates/common/types/block_access_list.rs:1138-1143
pub fn record_touched_address(&mut self, address: Address) {
    if address == SYSTEM_ADDRESS && self.in_system_call {
        return;
    }
    self.insert_touched(address);
}
```

### nethermind

- **S1 (Transient storage) — DIVERGES (default parallel BAL mode):** In sequential mode, `WorldState.Commit` (`Nethermind.State/WorldState.cs:504`) calls `_transientStorageProvider.Commit(tracer)` (`PartialStorageProviderBase.cs:203` → `ResetJournal`), clearing transient storage. **In parallel BAL mode — enabled by default (`BlocksConfig.cs:93`: `ParallelExecution = true`) for Amsterdam block validation (`BlockAccessListManager.cs:139-146`) — `BlockAccessListBasedWorldState` owns its own `_transientStorageProvider` (`BlockAccessListBasedWorldState.cs:50`), whose `Commit(...)` override (`:484`) is an empty no-op `{ }`!** System-call entry points (`BeaconBlockRootHandler.cs:80`, `BlockAccessListManager.SystemContracts.cs:54`, `ExecutionRequestsProcessor.cs:306`) pass `ExecutionOptions.Commit` (OR'd with `SkipValidationAndCommit` in `SystemTransactionProcessor.cs:64-66`), so `FinalizeTransaction` (`TransactionProcessor.cs:822-829`) calls `WorldState.Commit(...)` and **skips** `WorldState.ResetTransient()`. Because `ParallelTxProcessorWithWorldStateManager.Get` (`BlockAccessListManager.TxProcessorPool.cs:179-182`) returns cached `_inUse[idx]` without calling `Setup()` (the only caller of `_transientStorageProvider.Reset()`, `BlockAccessListBasedWorldState.cs:74`), EIP-1153 transient storage written in EIP-4788 **leaks into EIP-2935** (BAL index `0`), and writes in EIP-7002 **leak into EIP-7251 → EIP-8282 deposit → EIP-8282 exit** (BAL index `N+1`). Boundaries (b) and (c) cross BAL indices, invoke `Setup()`, and remain isolated:

```csharp
// vendor/nethermind/src/Nethermind/Nethermind.State/BlockAccessListBasedWorldState.cs:484
public override void Commit(IReleaseSpec releaseSpec, IWorldStateTracer tracer, bool isGenesis = false, bool commitRoots = true) { }
```
- **S2 (`coinbase == system_contract`) — Pass:** No coinbase snapshot/restore; `SystemTransactionProcessor.PayFees` (`SystemTransactionProcessor.cs:111-116`) is a no-op and state commits preserve both coinbase fee credits and system-contract mutations.
- **S3 (Ordering) — Pass:** `BlockProcessor.cs:254-255` runs 4788 then 2935; `BlockProcessor.cs:310-316` runs 4895 withdrawals, commits state, then invokes `ExecutionRequestsProcessor.cs:156-182` (6110 → 7002 → 7251 → 8282 deposit → 8282 exit) for both validation and block production.
- **S4 (Delegated system contract) — Pass on Amsterdam (pre-Amsterdam EIP-2935 bypass):** `SystemTransactionProcessor` inherits `BuildExecutionEnvironment` (`TransactionProcessor.cs:1474,1485-1524`), which warms `coinbase`, `recipient`, and `sender` (`WarmUpTxAccesses`, `:737-750`), resolves `delegationAddress`, records `WorldState.AddAccountRead(delegationAddress)`, warms it, and on Amsterdam (`spec.IsEip8037Enabled`) charges `TGasPolicy.TryConsumeAccountAccessGas` (`3,000` cold / `100` warm). *(Pre-Amsterdam caveat: EIP-2935 still bypasses EVM via `BlockhashStore.ApplyBlockhashStateChanges` at `BlockAccessListManager.SystemContracts.cs:38-42` / `BlockhashStore.cs:20-26`, ignoring delegation on Prague/Osaka; Amsterdam switches EIP-2935 to EVM `SystemCall` at `:46-54`. Also `WarmUpTxAccesses` warms `SYSTEM_ADDRESS`, unlike `besu`.)*
- **S5 (`COINBASE` / `BLOBBASEFEE`) — Pass:** `BlockExecutionContext.cs:49-53,63-68` populates real `Coinbase` and `BlobBaseFee`, wired into `TxProcessorWithWorldState.Setup` (`BlockAccessListManager.TxProcessorPool.cs:523`) and read directly by `InstructionBlobBaseFee` (`EvmInstructions.Environment.cs:451-462`) and `InstructionCoinbase`.
- **S6 (Revert BAL reads & `BALANCE(SYSTEM_ADDRESS)`) — Pass:** `TracedAccessWorldState.Restore` (`:409-415`) → `BlockAccessListAtIndex.Restore` (`:306-369`) reverts writes and converts reverted storage mutations into `AddStorageRead(slot)` (`:362`). `SystemTransactionProcessor` (`:39-40,123-140`) wraps only `ValidateSender`/`RecoverSenderIfNeeded` inside `using BeginSystemAccountReadSuppression(tx)` (disposed before EVM execution), so bytecode `BALANCE(CALLER)` records `Address.SystemUser` in the BAL.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 (reth) | ethrex | nethermind |
|---|---|---|---|---|---|---|
| **S1: EIP-1153 transient clearing** (a: 4788→2935, b: pre→tx0, c: txN→7002, d: 7002→7251→8282) | Clears all via `StateDB.Prepare` | Clears all (fresh root `MessageFrame`) | Clears all (`ClearTransientStorage`) | Clears all (`clear_transaction_state`) | Clears all (fresh `VM::new` `Substate`) | **LEAKS (a) & (d)** in default parallel BAL mode (`Commit` is no-op) |
| **S2: `coinbase == system_contract`** | Clean | Clean | Clean | Clean | Clean | Clean |
| **S3: Ordering** (4788→2935; 4895→7002→7251→8282, exec & builder) | Spec order | Spec order | Spec order | Spec order | Spec order | Spec order |
| **S4: 7702 delegated syscall** (Amsterdam: follow / warm target / charge 3000 or 100) | Follow only (**cold target, 0 gas**; `coinbase` cold) | **Follow + warm + charge** (`coinbase` warm) | Follow only (**cold target, 0 gas**; `accessList` leaks) | Follow + warm + charge (**`coinbase`/precompile cold**) | Follow + warm (**0 gas**) | **Follow + warm + charge** (Amsterdam; pre-Ams 2935 bypass) |
| **S5: `COINBASE` & `BLOBBASEFEE` in syscall** | Real / Real | Real / Real | Real / Real | Real / Real | Real / **`0`** (also `BASEFEE=0`) | Real / Real |
| **S6a: Reverted 4788/2935 retains BAL reads** | Drops writes, keeps reads | Drops writes, keeps reads | Drops writes, keeps reads | Drops writes, keeps reads | Drops writes, keeps reads | Drops writes, keeps reads |
| **S6b: `BALANCE(SYSTEM_ADDRESS)` in bytecode** | Included in BAL | Included in BAL | Included in BAL | Included in BAL | **SUPPRESSED from BAL** | Included in BAL |

## Empirical tests

### Live probe on `vendor/go-ethereum`

We implemented and ran [`items/194/probe/check_syscall_isolation.go`](probe/check_syscall_isolation.go) directly against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`) under Amsterdam fork rules (`cd vendor/go-ethereum && go run ../../items/194/probe/check_syscall_isolation.go`). All five other clients (`besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) were verified directly from source at the 2026-12-13 pins; full 6-client runtime differential execution remains queued for the fuzzing loop.

Exact probe output (`30 checks, 0 failures`, exit code `0`):

```text
=== Surface 1: EIP-1153 transient storage isolation ===
  PASS  S1a: EIP-4788 executed (slot0=1)
  PASS  S1a: EIP-4788->EIP-2935 transient isolated (H.TLOAD==0) (slot0=1 (1 => TLOAD==0))
  PASS  S1c: user tx succeeded (err=<nil> resErr=<nil>)
  PASS  S1cd: PostExecution succeeded (err=<nil> reqCount=2)
  PASS  S1c: last-tx->EIP-7002 local TLOAD==0 (local_tload=0x0)
  PASS  S1c: last-tx->EIP-7002 helper H TLOAD==0 (H_tload=0x0)
  PASS  S1d: EIP-7002->EIP-7251 helper H TLOAD==0 (BAL index N+1) (H_tload=0x0)
=== Surface 2: coinbase == HistoryStorageAddress ===
  PASS  S2: user tx to EOA succeeded (gasUsed=21000 err=<nil>)
  PASS  S2: PostExecution succeeded (err=<nil>)
  PASS  S2: EIP-2935 parentHash storage persisted (slot1=0xcc34038d8d373193)
  PASS  S2: EIP-2935 saw pre-tx balance 1000 (slot2=1000)
  PASS  S2: coinbase balance = initial + tip + withdrawal (got=210005000001000 expected=210005000001000)
  PASS  S2: merged BAL retains index-0 storage write + index-1/2 balance changes (slot1@0=true bal@1=true bal@2=true)
=== Surface 3: Pre-block & post-block ordering ===
  PASS  S3a: pre-block order 4788 (0x01) -> 2935 (0x02) (seq=0x0102)
  PASS  S3b: PostExecution succeeded (err=<nil> reqCount=1)
  PASS  S3b: EIP-4895 withdrawal credited BEFORE EIP-7002 (7002 SELFBALANCE=7000000000)
  PASS  S3b: post-block order 7002->7251->8282_dep->8282_exit (seq=0x010211223344)
=== Surface 4: EIP-7702 delegated system contract (Amsterdam) ===
  PASS  S4: delegated EIP-7002 call succeeded (err=<nil> len=129)
  PASS  S4: delegation target recorded in BAL (targetInBal=true)
  PASS  S4 [DIVERGENCE CONFIRMED]: geth entry GAS omits 3000 cold target charge (29,999,998 vs spec 29,996,998) (entryGas=29999998)
  PASS  S4 [DIVERGENCE CONFIRMED]: geth leaves delegation target COLD (BALANCE cost=3000 vs spec 100) (BALANCE(target)=3000)
  PASS  S4 [DIVERGENCE CONFIRMED]: geth leaves real COINBASE COLD (3000) while warming 0x00..00 (100) (BALANCE(coinbase)=3000 BALANCE(0x0)=100)
=== Surface 5: COINBASE, BLOBBASEFEE, BASEFEE inside system call ===
  PASS  S5: system call returned 96 bytes (err=<nil>)
  PASS  S5: COINBASE matches header.Coinbase (got=0x000000000000000000000000000000000000C01B)
  PASS  S5: BLOBBASEFEE matches CalcBlobFee (> 1 wei; ethrex returns 0) (got=147 expected=147)
  PASS  S5: BASEFEE matches header.BaseFee (ethrex returns 0) (got=12345678900 expected=12345678900)
=== Surface 6: 4788/2935 revert BAL reads & BALANCE(SYSTEM_ADDRESS) ===
  PASS  S6a: reverted EIP-4788 dropped storage write (slot99=0x0000000000000000000000000000000000000000000000000000000000000000)
  PASS  S6a: reverted EIP-4788 retained BAL reads (0x42, 0x99) and dropped BAL writes (read42=true read99=true writesEmpty=true)
  PASS  S6b: normal system call excludes SYSTEM_ADDRESS from BAL (err=<nil> sysInBal=false)
  PASS  S6b: explicit BALANCE(CALLER) includes SYSTEM_ADDRESS in BAL (ethrex suppresses it) (err=<nil> sysInBal=true)

SUMMARY: 30 checks, 0 failures
```

### Fuzzing vectors

#### F1: EIP-1153 transient storage leak across same-BAL-index system calls (`nethermind` parallel BAL vs 5)
- **Pre-state:** Amsterdam fork active. Deploy shared helper `H = 0x...011153` with bytecode `36600f5760005c60005260206000f35b60003560005d00` (`CALLDATASIZE==0 ? RETURN(TLOAD(0)) : TSTORE(0, CALLDATALOAD(0))`). Deploy `BeaconRootsAddress` (`0x000F...ac02`) calling `H` with `0x00..cafe` (`TSTORE(0, 0xcafe)`). Deploy `HistoryStorageAddress` (`0x0000...2935`) calling `H` with empty calldata and writing `SSTORE(0, ret + 1)`. Likewise deploy `WithdrawalQueueAddress` (`0x0000...7002`) calling `H` with `0x00..dead` and `ConsolidationQueueAddress` (`0x0000...7251`) calling `H` with empty calldata and returning the 32-byte word.
- **Trigger:** Amsterdam block `N >= 1` with `parent_beacon_block_root != 0`, valid suggested BAL built by a compliant client, validated with Nethermind's default `ParallelExecution = true`.
- **Per-client expected outcome:** `geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex` (and Nethermind sequential): `HistoryStorageAddress[0] == 1` (`H.TLOAD(0) == 0`) and EIP-7251 request payload == `0x00..00`. `nethermind` (default parallel BAL): `BlockAccessListBasedWorldState` retains `(H, 0) = 0xcafe` across index `0` and `(H, 0) = 0xdead` across index `N+1`, yielding `HistoryStorageAddress[0] == 0xcaff` and EIP-7251 request payload == `0x00..dead`.
- **Divergence claim:** `state_root`, `requests_hash`, and `block_access_list_hash` diverge (1-vs-5; Nethermind parallel validation rejects a valid canonical block).

#### F2: EIP-7702 delegated system contract — Amsterdam cold target-access gas & warming (`geth`, `erigon`, `ethrex` vs `besu`, `reth`, `nethermind`)
- **Pre-state:** Amsterdam fork active (`COLD_ACCOUNT_ACCESS_COST = 3,000`). Set `WithdrawalQueueAddress` (`0x0000...7002`) code to 23-byte delegation `0xef0100 || T` where `T = 0x...007702` (distinct from `coinbase`). Deploy `T` with bytecode returning `[entry_GAS, cost(BALANCE(T))]` (64 bytes, as in `check_syscall_isolation.go`).
- **Trigger:** Any Amsterdam block `N >= 1` with `header.coinbase != T`.
- **Per-client expected outcome:** `besu`, `evm2`/`reth`, `nethermind`: return `[29,996,998, 100]` (`3,000` cold access charged before PC=0; `T` warm). `ethrex`: returns `[29,999,998, 100]` (`0` charged; `T` warm). `geth`, `erigon`: return `[29,999,998, 3,000]` (`0` charged; `T` cold).
- **Divergence claim:** `requests_hash` diverges in a 3-way split (`{besu, reth, nethermind}` vs `{ethrex}` vs `{geth, erigon}`).

#### F3: EIP-7702 delegated system contract to `coinbase` — Amsterdam coinbase prewarming (`reth`/`evm2`, `geth`, `erigon`, `ethrex` vs `besu`, `nethermind`)
- **Pre-state:** Identical to `F2`, except `T == header.coinbase` (`0x...00c01b`) and `T` returns `[entry_GAS, cost(BALANCE(COINBASE))]`.
- **Trigger:** Amsterdam block `N >= 1` with `header.coinbase == T`.
- **Per-client expected outcome:** `besu`, `nethermind`: `coinbase` prewarmed → `100` warm delegation access charged → return `[29,999,898, 100]`. `evm2`/`reth`: omits `prewarm(&beneficiary)` in `execute_system_call` → `3,000` cold charged → returns `[29,996,998, 100]`. `ethrex`: `0` charged, `coinbase` warm → `[29,999,998, 100]`. `geth`, `erigon`: `0` charged, `coinbase` cold → `[29,999,998, 3,000]`.
- **Divergence claim:** `requests_hash` diverges in a 4-way split (`{besu, nethermind}` vs `{reth}` vs `{ethrex}` vs `{geth, erigon}`).

#### F4: `BLOBBASEFEE` and `BASEFEE` inside a system call (`ethrex` vs 5)
- **Pre-state:** Cancun/Prague/Amsterdam fork active. Deploy `WithdrawalQueueAddress` (`0x0000...7002`) with bytecode `416000524a6020524860405260606000f3` (`MSTORE(0, COINBASE); MSTORE(32, BLOBBASEFEE); MSTORE(64, BASEFEE); RETURN(0, 96)`).
- **Trigger:** Block with `header.coinbase = 0x...c01b`, `header.base_fee_per_gas = 12_345_678_900`, `header.excess_blob_gas = 25_000_000` (`CalcBlobFee == 147` wei).
- **Per-client expected outcome:** `geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`: return `[0x...c01b, 147, 12345678900]`. `ethrex`: returns `[0x...c01b, 0, 0]`.
- **Divergence claim:** `requests_hash` diverges (1-vs-5; `ethrex` splits from all five peers).

#### F5: Explicit `BALANCE(SYSTEM_ADDRESS)` inside system bytecode (`ethrex` vs 5)
- **Pre-state:** Amsterdam fork active (EIP-7928 BAL enabled). Deploy `WithdrawalQueueAddress` (`0x0000...7002`) with bytecode `33315000` (`CALLER; BALANCE; POP; STOP`).
- **Trigger:** Amsterdam block `N >= 1`.
- **Per-client expected outcome:** `geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`: include `SYSTEM_ADDRESS` (`0xffff...fffe`) as a read-only account entry in the BAL. `ethrex`: `in_system_call == true` suppresses `record_touched_address(SYSTEM_ADDRESS)` throughout `vm.execute()`, omitting `SYSTEM_ADDRESS` from the BAL.
- **Divergence claim:** `block_access_list_hash` diverges (1-vs-5; `ethrex` splits from all five peers and rejects valid blocks whose BAL includes `SYSTEM_ADDRESS`).

#### F6: Control vector — `coinbase == HistoryStorageAddress`, ordering, and reverted 4788 BAL reads (6-of-6 expected convergence)
- **Pre-state:** Amsterdam fork active. Set `header.coinbase = HistoryStorageAddress` (`0x0000...2935`), pre-funded with `1,000` wei; deploy reverting bytecode at `BeaconRootsAddress` (`6042545061123460995560006000fd`: `SLOAD(0x42); SSTORE(0x99, 0x1234); REVERT(0,0)`); include a user tx paying `10 gwei` tip and a `5 gwei` EIP-4895 withdrawal to `HistoryStorageAddress`.
- **Trigger:** Amsterdam block `N >= 1`.
- **Per-client expected outcome:** All six clients drop `BeaconRootsAddress[0x99]` write while retaining BAL reads `{0x42, 0x99}`, persist `HistoryStorageAddress` storage write + `1000 + tip + 5 gwei` balance, and execute 4788 → 2935 → txs → 4895 → 7002 → 7251 → 8282 deposit → 8282 exit in identical order.
- **Divergence claim:** None expected (regression control for Surfaces 2, 3, and 6a).

## Conclusion

Across the six audited system-call isolation surfaces at the `2026-12-13` client pins, the mainnet-proposer-reachable surface (`coinbase == system_contract`, Surface 2) and block-phase ordering (Surface 3) are fully aligned across all six clients, as is non-fatal 4788/2935 revert BAL read retention (Surface 6a). However, four crafted-state consensus divergences remain live (`impact: synthetic-state`, `splits: [geth, erigon, reth, ethrex, nethermind]`):

- **Nethermind** leaks EIP-1153 transient storage across consecutive same-BAL-index system calls (4788→2935 at index `0` and 7002→7251→8282 at index `N+1`) under its default parallel BAL validator (`BlockAccessListBasedWorldState.Commit` is an empty no-op).
- **geth**, **erigon**, **ethrex**, and **reth (`evm2`)** diverge on EIP-7702 delegated system contracts and Amsterdam prewarming (`geth`/`erigon` skip both target warming and the `3,000`/`100` access charge, with `erigon` also leaking `ts.accessList` across system calls; `ethrex` warms the target but skips the gas charge; `evm2` omits `beneficiary` and precompile prewarming in `execute_system_call`).
- **ethrex** additionally returns `0` for `BLOBBASEFEE` and `BASEFEE` inside system calls and unconditionally strips explicit `BALANCE(SYSTEM_ADDRESS)` reads from the BAL while `in_system_call` is active.

Only `besu` currently satisfies all six surfaces. Fixing these requires: (1) resetting `_transientStorageProvider` inside Nethermind's `BlockAccessListBasedWorldState.Commit`, (2) aligning delegated system-contract warming, `coinbase` prewarming, and Amsterdam target-access charging across `geth`, `erigon`, `ethrex`, and `evm2`, (3) populating `base_blob_fee_per_gas` and `base_fee_per_gas` in ethrex's `generic_system_contract_levm`, and (4) scoping ethrex's `SYSTEM_ADDRESS` BAL suppression strictly to processor-internal sender handling rather than the full `vm.execute()` call.
