---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [160, 164, 170]
eips: [EIP-2935, EIP-4788, EIP-7928]
splits: [reth]
# main_md_summary: EIP-7928 BAL recording for pre-execution system contracts (EIP-2935 history storage, EIP-4788 beacon root) at block_access_index=0. Legacy revm omitted storage_reads via item #164's missing update_reads() call (1-vs-5; fixed upstream after reth migrated to alloy-rs/evm2 v1.0.0, where pre_execution_system_call_state_changes commits through BalContext at index 0 and streams unchanged reads via BalWriter::storage_read).
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 176: EIP-7928 BAL recording for EIP-2935 and EIP-4788 pre-exec system calls (remediated via evm2)

## Summary

EIP-7928 (`vendor/EIPs/EIPS/eip-7928.md:108, 196-203, 270, 274-275`) mandates that pre-execution system contract calls land in the Block-Level Access List (BAL) with `block_access_index = 0`, that accessed system contract addresses appear in `AccountChanges`, and that `SYSTEM_ADDRESS` (`0xfffffffffffffffffffffffffffffffffffffffe`) is excluded unless it experiences state access itself. Symmetric to item #170 (post-execution EIP-7002/EIP-7251 at index `n + 1`), this item audits the two pre-execution system contracts invoked at the start of every Glamsterdam block:

- **EIP-4788 (`BEACON_ROOTS_ADDRESS = 0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`)**: writes `header.timestamp` to slot `timestamp % 8191` and `parent_beacon_block_root` to slot `(timestamp % 8191) + 8191` (`vendor/EIPs/EIPS/eip-4788.md:95-100, 193-206`). EIP-7928 §Edge Cases (`eip-7928.md:275`): *"Record system contract storage diffs of the **two** updated storage slots in the ring buffer."*
- **EIP-2935 (`HISTORY_STORAGE_ADDRESS = 0x0000F90827F1C53a10cb7A02335B175320002935`)**: writes `block.parent_hash` to slot `(block.number - 1) % 8191` (`vendor/EIPs/EIPS/eip-2935.md:66-69, 116-125`; note the May 2026 summary loosely wrote `block_number % HISTORY_SERVE_WINDOW`). EIP-7928 §Edge Cases (`eip-7928.md:274`): *"Record system contract storage diffs of the **single** updated storage slot in the ring buffer."*

Both produce `storage_changes` at `block_access_index = 0`, and produce `storage_reads` whenever a slot is read without net change (via no-op `SSTORE` where `pre == post`, reverted `SSTORE`, non-canonical predeploy bytecode executing `SLOAD`, or user-transaction `get()` calls against the ring buffer).

**Historical May 2026 audit (`2026-05-10`, bal-devnet-6 pins, `revm v106-84-gab63aab0`):**
Source review across all six clients (plus a live geth probe passing 18/18 checks) confirmed a **5-vs-1 split (`splits: [reth]`)**:

- `geth`, `besu`, `erigon`, `ethrex`, and `nethermind` were spec-aligned (`nethermind`'s `IsFreeStorageReadAccount` predicate at `BlockAccessList.cs:624-629` matched only EIP-7002/EIP-7251, not EIP-2935/EIP-4788).
- `reth`/`revm` omitted all `storage_reads` via the broader item #164 root cause (`update_reads()` at `vendor/revm/crates/state/src/bal/account.rs:353` was never invoked by `BalState::commit()`), while still emitting `storage_changes`.

**2026-12-13 re-audit (`remediated: true`, 6-of-6 source-code-aligned):**
`reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`). In `evm2`:

- `EthBlockExecutor::enable_block_access_list_builder` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:451-454`) resets `bal_index` to `BlockAccessIndex::PRE_EXECUTION` (`0`).
- `pre_execution_system_call_state_changes` (`block/ethereum/execution.rs:261-308`) executes both `BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS` via `execute_system_call` -> `evm.system_call` -> `commit_detached_transaction` -> `State::commit_transaction` -> `CacheDB::commit` -> `BalContext::commit`.
- `AccountChanges::visit` (`evm/state/stream.rs:74-107`) streams changed slots to `BalWriter::storage` (`index = 0`), unchanged loaded slots (`SLOAD`, no-op `SSTORE`, reverted `SSTORE`) to `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), and unchanged accounts to `BalWriter::account_read`, while `State::transfer` (`evm/state/mod.rs:759-762`) short-circuits zero-value transfers so `SYSTEM_ADDRESS` is never loaded.

Direct source inspection of all five other clients on the 2026-12-13 pins confirms 6-of-6 alignment across every pre-exec surface (predeploy inclusion even when empty/no-code, `storage_changes` at `block_access_index = 0`, `storage_reads` for `SLOAD` / no-op `SSTORE` / reverted `SSTORE`, and `SYSTEM_ADDRESS` exclusion). Notably, both `erigon` and `nethermind` also upgraded their EIP-2935 paths since May 2026 from direct storage writes to full EVM system calls under Amsterdam, eliminating any synthetic-bytecode asymmetry. The historical `splits: [reth]` divergence is **remediated upstream** (`remediated: true`); `status` is set to `source-code-reviewed` pending 6-client differential execution on the 2026-12-13 pins.

## Question

For a Glamsterdam (Amsterdam) block whose pre-execution phase invokes EIP-4788 (beacon root write) and EIP-2935 (history storage write):

1. Are the EIP-4788 and EIP-2935 predeploy addresses present in the BAL (including when absent / empty-code), and is `SYSTEM_ADDRESS` (`0xfffffffffffffffffffffffffffffffffffffffe`) excluded?
2. Are the written slot(s) recorded in `storage_changes` with `block_access_index = 0` (2 slots for EIP-4788, 1 slot for EIP-2935)?
3. Are any `SLOAD`'d, no-op `SSTORE`'d, or reverted `SSTORE`'d slots recorded in `storage_reads`?
4. Does `nethermind`'s system-contract read-accounting predicate suppress `storage_reads` on EIP-2935 / EIP-4788 (or on BAL generation in general)?
5. Does `reth` / `evm2` now record `storage_reads` at `block_access_index = 0` for pre-exec system calls (closing the historical #164 / #176 `revm` bug)?

## Hypotheses

- **H1 (geth, besu, erigon, ethrex — CONFIRMED 2026-05-10 & 2026-12-13).** Pre-exec system calls flow through standard EVM execution and BAL recording hooks; predeploy addresses, `storage_changes` at `block_access_index = 0`, and `storage_reads` all land per EIP-7928 while `SYSTEM_ADDRESS` is excluded.
- **H2 (nethermind — CONFIRMED 2026-05-10 & 2026-12-13).** Nethermind records both pre-exec system calls at index `0` with full `storage_reads`; its refactored system-contract exemption (`BalReadStoragePlan` / `IsSystemContract`) applies only to post-exec DoS gas-budget accounting and never suppresses generated BAL `storage_reads`.
- **H3 (reth / evm2 — CONFIRMED 2026-05-10; REMEDIATED 2026-12-13).** Legacy `revm`'s #164 bug (`update_reads()` never invoked by `BalState::commit()`) silently dropped `storage_reads` on EIP-2935 and EIP-4788 while keeping `storage_changes`. Remediated in `alloy-rs/evm2 v1.0.0`, where `pre_execution_system_call_state_changes` commits through `BalContext` at `BlockAccessIndex::PRE_EXECUTION` (`0`) and `AccountChanges::visit` -> `BalWriter::storage_read` populates `storage_reads`.

## Findings

### geth

**Spec-aligned (2026-05-10 & 2026-12-13).**

In `v1.17.11-40-gd8087aba2`, geth consolidated BAL recording directly into `StateDB` and refactored `PreExecution` to accept and merge `*bal.ConstructionBlockAccessList`:

- `vendor/go-ethereum/core/state_processor.go:119, 174-195`: `StateProcessor.Process` (as well as parallel execution at `core/state_processor_parallel.go:229` and payload building at `miner/worker.go:363`) merges `PreExecution(...)`, which calls `ProcessBeaconBlockRoot` (`:188`) and `ProcessParentBlockHash` (`:192`).
- `vendor/go-ethereum/core/state_processor.go:399-431` (`ProcessBeaconBlockRoot`) and `:435-467` (`ProcessParentBlockHash`):
  - `systemCallGasBudget(evm)` (`:383-395`) allocates 30M execution gas plus the EIP-8037 state-gas budget (`SystemMaxSStoresPerCall * CostPerStateByte * StorageCreationSize`).
  - `evm.StateDB.Prepare(evm.GetRules(), common.Address{}, common.Address{}, nil, nil, nil)` (`:417, 453`) initializes `s.stateAccessList` for Amsterdam without touching `params.SystemAddress`.
  - `evm.StateDB.SetTxContext(common.Hash{}, 0, 0)` (`:418, 454`) pins `blockAccessIndex = 0`.
  - `evm.Call(msg.From, *msg.To, msg.Data, gasBudget, common.U2560)` (`:423, 459`): inside `core/vm/evm.go:288-308`, `syscall := isSystemCall(caller)` bypasses `CanTransfer` and `Transfer` so `SYSTEM_ADDRESS` is never read, while `evm.StateDB.Exist(addr)` (`:296`) -> `getStateObject(addr)` (`core/state/statedb.go:656-660`) calls `stateAccessList.AccountRead(addr)` even when the predeploy has no code.
  - Standard `opSload` / `opSstore` hooks (`core/state/state_object.go:184-188, 254-284`) record `StorageRead` (surviving reverts and no-op writes) and `StorageWrite` at index `0`; `evm.StateDB.Finalise(evm.GetRules())` returns the step BAL, which `blockAccessList.Merge(accessList)` (`:427-430, 463-466`) folds into the block BAL.

Verified live on `v1.17.11-40-gd8087aba2` via `probe/check_pre_exec_bal.go` (32/32 checks PASS across C1–C5).

### besu

**Spec-aligned (2026-05-10 & 2026-12-13).**

- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:207-238`: creates a single pre-execution tracker via `BlockAccessListBuilder.createPreExecutionAccessLocationTracker()` (`BlockAccessList.java:196-198`: `new AccessLocationTracker(0, true)`, setting `blockAccessIndex = 0` and `sharedIndex = true`), then invokes `protocolSpec.getPreExecutionProcessor().process(blockProcessingContext, preExecutionAccessLocationTracker)`.
- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/blockhash/PraguePreExecutionProcessor.java:55-66`: calls `super.process(...)` (`CancunPreExecutionProcessor.java:33-52`, running `SystemCallProcessor.processUnchecked` on `BEACON_ROOTS_ADDRESS`), then runs `SystemCallProcessor.processUnchecked` on `HISTORY_STORAGE_ADDRESS` with `parentHash`.
- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:123-209, 211-277`:
  - `execute()` calls `accessLocationTracker.get().addTouchedAccount(callAddress)` (`:155-157`) before checking `maybeContract == null || maybeContract.getCode().isEmpty()` (`:160-163`), and invokes `applyAccessLocationTracker(...)` -> `builder.apply(tracker, systemCallUpdater)` (`:161, 191, 200-209`) on both empty-code and executed paths.
  - `createMessageFrame()` attaches `eip7928AccessList(maybeAccessLocationTracker.get())` (`:268-271`) and never touches `SYSTEM_ADDRESS` in `worldUpdater` or `accessLocationTracker`. Both EVM v1 (`SLoadOperation` / `SStoreOperation`) and EVM v2 (`SLoadOperationV2` / `SStoreOperationV2`) record `addSlotAccessForAccount`.
  - Because `sharedIndex = true`, `AccessLocationTracker.addChangesSinceIndexStart` (`AccessLocationTracker.java:126-135, 214-280`) snapshots pre-index-0 originals in `indexStartAccounts`; when EIP-2935 re-applies the shared tracker after EIP-4788 committed to `worldState`, `BlockAccessListBuilder.apply` (`BlockAccessList.java:224-260`) cleanly retains EIP-4788's index-0 `storage_changes` and `storage_reads` alongside EIP-2935's.

### erigon

**Spec-aligned (2026-05-10 & 2026-12-13; EIP-2935 upgraded from direct `SetState` to EVM `syscall`).**

- `vendor/erigon/execution/protocol/rules/merge/merge.go:473-486`: `Merge.Initialize()` invokes:
  - `misc.ApplyBeaconRootEip4788` (`execution/protocol/misc/eip4788.go:27-42`) -> `syscall(params.BeaconRootsAddress, parentBeaconBlockRoot[:])`.
  - `syscall(params.HistoryStorageAddress, header.ParentHash[:], state, header, false)` (gated on `config.IsPrague(header.Time) && header.Number.Sign() != 0`), replacing the May 2026 direct `state.SetState()` path (`eip2935.go`).
- Callers execute `Initialize` at `TxIndex = -1`: `vendor/erigon/execution/exec/txtask.go:489-521` (using `protocol.SysCallContractWithEVM`) and `vendor/erigon/execution/exec/block_assembler.go:153-168` (`BlockAssembler.Initialize` -> `protocol.InitializeBlockExecution` -> `protocol.SysCallContract`).
- `vendor/erigon/execution/protocol/block_exec.go:273-323`: `sysCallContract` invokes `evm.Call` with `params.SystemAddress`, zero value, 30M execution gas, and `params.StateGasSystemMaxSstores` state-gas reservoir under Amsterdam.
- `vendor/erigon/execution/vm/evm.go:333, 356, 394-399`:
  - `ResolveCode(addr, true)` -> `readCode` (`execution/state/read_paths.go:679-702, 1218-1223`) always sets `r.outcome = outcomeStorageRead` (`r.recordVR = true`) and records `s.reads.SetCode(addr, ...)`, so `BEACON_ROOTS_ADDRESS` / `HISTORY_STORAGE_ADDRESS` enter the BAL even if absent or empty-code.
  - `syscall && value.IsZero()` skips `Transfer` (and skips `TouchAccount(caller)` outside AuRa), keeping `SYSTEM_ADDRESS` out of `rs` and the BAL.
- `vendor/erigon/execution/state/versionedio.go:2687-2845` (`BlockAccessListBuilder.Add` starting at `next = -1`): folds `rs.storage` via `updateReadStorage`, `rs.code` via `ensureAccountState`, and `writes.Storages()` via `applyWriteStorage(key, w.Val, w.Version.blockAccessIndex())`, where `Version{TxIndex: -1}.blockAccessIndex()` (`execution/state/versionmap.go:2721-2723`) returns `uint32(-1 + 1) = 0`.

### evm2

**Historical May 2026 audit (legacy `revm v106-84-gab63aab0` — CONFIRMED 5-vs-1 SPLIT):**
Pre-execution system calls ran through `SystemCallEvm` (`vendor/revm/crates/handler/src/system_call.rs:80-127`). `BalState::commit()` recorded `storage_changes` from `EvmState` mutations, but `update_reads()` (`vendor/revm/crates/state/src/bal/account.rs:353`) was **never invoked** by `commit()` (item #164 root cause), leaving `storage_reads = []` for every account — including `BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS`.

**2026-12-13 re-audit (`alloy-rs/evm2 v1.0.0` + `reth v2.12.1-116-g633973fb04` — REMEDIATED):**
`reth` migrated from `revm` to `alloy-rs/evm2 v1.0.0`, which executes both pre-execution system calls at `block_access_index = 0` and streams both writes and reads into `BalWriter`:

1. **Pre-execution index `0` setup:**
   - `EthBlockExecutor::enable_block_access_list_builder` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:451-454`) enables `bal_builder` and calls `self.evm.state_mut().reset_bal_index()`, setting `bal_index = BlockAccessIndex::PRE_EXECUTION` (`0`, `vendor/evm2/crates/evm2/src/evm/bal/bal_context.rs:147-149`).
   - `reth` invokes `enable_block_access_list_builder()` before `apply_pre_execution_changes()` across all execution paths: sequential execution (`vendor/reth/crates/evm/evm/src/execute.rs:1130-1139`), parallel BAL execution (`crates/engine/tree/src/tree/payload_processor/bal/execute.rs:158-159`), payload validation (`crates/engine/tree/src/tree/payload_validator.rs:1114-1116, 1343`), and payload building (`crates/ethereum/payload/src/lib.rs:220-237`).
2. **Pre-execution system call dispatch:**
   - `EthBlockExecutor::apply_pre_execution_changes` (`block/ethereum/mod.rs:460-488`) calls `pre_execution_system_call_state_changes` (`block/ethereum/execution.rs:261-308`):
     - If `spec_id.enables(SpecId::CANCUN)` and `block_number != 0`: calls `execute_system_call(..., BEACON_ROOTS_ADDRESS, parent_beacon_block_root.0.into())` (`:285-292`).
     - If `spec_id.enables(SpecId::PRAGUE)` and `block_number != 0`: calls `execute_system_call(..., HISTORY_STORAGE_ADDRESS, system_calls.parent_hash.0.into())` (`:296-305`).
   - `execute_system_call` (`block/ethereum/execution.rs:450-480`) executes `evm.system_call(SystemTx::new(address, data))`, permits reverts/halts for `BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS` (`:460-461`), detaches the `PendingState`, and commits via `commit_detached_transaction` (`execution.rs:217-231`) -> `evm.state_mut().set_pending_state(pending_state); evm.state_mut().commit_transaction()`.
3. **Target inclusion and `SYSTEM_ADDRESS` exclusion:**
   - `Evm::execute_system_call` (`evm/system.rs:150-200`) prewarms `system_contract_address`, configures `SYSTEM_ADDRESS` as `origin` with zero gas price and EIP-8037 state-gas reservoir (`SYSTEM_MAX_SSTORES_PER_CALL = 16`), calls `prepare_initial_frame` (`ethereum/mod.rs:586-592`), and runs `execute_initial_frame` -> `execute_call_message` (`evm/mod.rs:1850-1875`).
   - `prepare_initial_frame` unconditionally loads `host.state.account(&to)?`, so both predeploy addresses enter `self.accounts` (and the BAL) even when code is empty.
   - `State::transfer` (`evm/state/mod.rs:758-762`) short-circuits `value.is_zero()` by touching only `to`, so `SYSTEM_ADDRESS` is never loaded and never enters the BAL unless explicitly accessed by bytecode.
4. **`storage_changes` (idx `0`) and `storage_reads` streaming:**
   - `State::commit_transaction` (`evm/state/mod.rs:1048-1056`) -> `CacheDB::commit` (`evm/db/cache.rs:158-161`) -> `BalContext::commit` (`evm/bal/bal_context.rs:182-187`) -> `AccountChanges::visit` (`evm/state/stream.rs:74-107`) iterates every loaded account and storage slot:
     - Modified slots (`slot.is_changed(storage.wiped)`) invoke `BalWriter::storage` (`evm/bal/list.rs:135-146`) -> `BalChanges::update(index=0, original, current)`.
     - Unchanged loaded slots (`SLOAD`, no-op `SSTORE`, or reverted `SSTORE` preserved across `State::rollback`) invoke `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), inserting an empty `BalChanges` entry.
     - Unchanged accounts invoke `BalWriter::account_read` (`evm/bal/list.rs:149-156`).
   - `Bal::to_alloy_bal` (`evm/bal/list.rs:45-81`) and `StorageBal::into_vecs` (`evm/bal/account.rs:344-361`) emit empty `BalChanges` keys into sorted `storage_reads` and non-empty entries into sorted `storage_changes` at `block_access_index = 0`.

### ethrex

**Spec-aligned (2026-05-10 & 2026-12-13).**

- Block execution (`vendor/ethrex/crates/vm/backends/levm/mod.rs:11970-11976, 12515-12531`) and payload building (`crates/blockchain/payload.rs:791-793, 2551, 2710, 2808-2813`) enable BAL recording and call `set_bal_index(0)` before invoking `LEVM::prepare_block` (`levm/mod.rs:19509-19540`) / `Evm::apply_system_calls` (`crates/vm/backends/mod.rs:341-371`).
- `beacon_root_contract_call` (`levm/mod.rs:19258-19284`) and `process_block_hash_history` (`levm/mod.rs:19286-19308`) invoke `generic_system_contract_levm` (`levm/mod.rs:19543-19644`), which sets `env.is_system_call = true` and wraps VM execution in `recorder.enter_system_call()` / `recorder.exit_system_call()`.
- `PRAGUE_SYSTEM_CONTRACTS` and `AMSTERDAM_REQUEST_PREDEPLOYS` (`crates/vm/system_contracts.rs:91-102`) contain only EIP-7002/7251/8282 request contracts (so empty code at EIP-4788/EIP-2935 does not invalidate the block).
- `default_hook.rs:39-55` skips the sender path for `is_system_call` and calls `set_bytecode_and_code_address` (`default_hook.rs:988-992`), which calls `recorder.record_touched_address(to)` before code lookup (preserving absent/empty predeploys in the BAL). `BlockAccessListRecorder` (`crates/common/types/block_access_list.rs:1073-1080, 1138-1143, 1240, 1276`) filters `SYSTEM_ADDRESS` while `in_system_call` is true.
- All `SLOAD` / `SSTORE` opcodes flow through the standard canonical (`stack_memory_storage_flow.rs:283-325, 367-387, 446-448`) and TCO (`tco_dispatch.rs:4089-4090, 4317-4334`) recording hooks at index `0`, with parallel validation (`levm/mod.rs:13607-13619`) accounting for `prepare_block` accesses and reads (excluding `SYSTEM_ADDRESS`).

### nethermind

**Spec-aligned (2026-05-10 & 2026-12-13; EIP-2935 upgraded from direct `worldState.Set` to EVM `SystemCall` under Amsterdam).**

- `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:254-255` calls `_systemContractHandler.StoreBeaconRoot` and `_systemContractHandler.ApplyBlockhashStateChanges`, routing through `BlockAccessListManager.SystemContracts.cs:24-55` onto `_txProcessorWithWorldStateManager.GetPreExecution()` (`BlockAccessListManager.TxProcessorPool.cs:46`: `Get(0u)` -> `block_access_index = 0`):
  - `StoreBeaconRoot` (`:24-30`) invokes `BeaconBlockRootHandler.StoreBeaconRoot` (`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:63-82`), which checks `stateProvider.AccountExists(eip4788ContractAddress)` (`:36` -> `TracedAccessWorldState.AccountExists` at `TracedAccessWorldState.cs:426-432`, calling `AddAccountRead` even if absent) and executes a `SystemCall` to `BeaconRootsAddress` from `Address.SystemUser`.
  - `ApplyBlockhashStateChanges` (`:32-55`) calls `blockhashStore.TryGetHistoryContract` (`Nethermind.Blockchain/Blocks/BlockhashStore.cs:37-47` -> `TracedAccessWorldState.IsContract` at `TracedAccessWorldState.cs:434-440`, calling `AddAccountRead` even if absent) and, under `spec.IsEip8037Enabled` (Amsterdam+), executes an EVM `SystemCall` transaction to `historyContract` (`Eip2935Constants.BlockHashHistoryAddress`) via `preExecution.TxProcessor.Execute(...)`, matching the other five clients even for non-canonical bytecode.
- `SystemTransactionProcessor.cs:140` activates `WorldState.BeginSystemAccountReadSuppression()`, keeping `Address.SystemUser` reads and zero-value debits out of the BAL (`TracedAccessWorldState.cs:304-307, 351-379`).
- All `SLOAD` / `SSTORE` reads and writes flow through `TracedAccessWorldState` -> `AccountChangesAtIndex` -> `GeneratedBlockAccessList` at index `0` (also covered by upstream test `Eip2935_system_call_bal_respects_eip8037_state_gas` at `Nethermind.Evm.Test/Eip7928Tests.cs:1516-1555`).
- The legacy May 2026 `IsFreeStorageReadAccount` predicate (`BlockAccessList.cs:624-629`) was refactored into `BalReadStoragePlan._chargeableReads` (`Nethermind.Core/BlockAccessLists/BalReadStoragePlan.cs:61-71`) and `BlockAccessListManager.IsSystemContract` (`BlockAccessListManager.Validation.cs:385-401`). It still lists only post-exec request contracts (EIP-7002/7251/8282) and applies solely to early spurious-read DoS gas-budget accounting (`ThrowIfStorageReadBudgetExceeded`, `:448-455`) — never suppressing BAL `storage_reads` generation or structural validation (`ValidateGeneratedStructuralEquivalence`, `:478-516`).

## Cross-reference table

| Aspect | spec | geth | besu | erigon | evm2 / reth (2026-12-13) | ethrex | nethermind | legacy revm (2026-05-10) |
|---|---|---|---|---|---|---|---|---|
| EIP-4788 execution path (Amsterdam) | EVM system call | `ProcessBeaconBlockRoot` (`evm.Call`) | `SystemCallProcessor.processUnchecked` | `ApplyBeaconRootEip4788` (`syscall`) | `execute_system_call` (`evm.system_call`) | `beacon_root_contract_call` (`generic_system_contract_levm`) | `BeaconBlockRootHandler` (`SystemCall`) | `SystemCallEvm` |
| EIP-2935 execution path (Amsterdam) | EVM system call | `ProcessParentBlockHash` (`evm.Call`) | `SystemCallProcessor.processUnchecked` | `syscall(HistoryStorageAddress)` | `execute_system_call` (`evm.system_call`) | `process_block_hash_history` (`generic_system_contract_levm`) | `BlockAccessListManager` (`SystemCall`) | `SystemCallEvm` |
| EIP-4788 / EIP-2935 predeploys in BAL (incl. empty-code) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `SYSTEM_ADDRESS` excluded unless accessed | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-4788 written slots in `storage_changes` (idx `0`) | required (2 slots) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-2935 written slot in `storage_changes` (idx `0`) | required (1 slot) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-4788 reads (`SLOAD` / no-op `SSTORE` / revert) in `storage_reads` | required | ✓ | ✓ | ✓ | **✓ (`BalWriter::storage_read`)** | ✓ | ✓ | **✗ (#164)** |
| EIP-2935 reads (`SLOAD` / no-op `SSTORE` / revert) in `storage_reads` | required | ✓ | ✓ | ✓ | **✓ (`BalWriter::storage_read`)** | ✓ | ✓ | **✗ (#164)** |

## Empirical tests

### Candidate fuzzing vectors (F1–F4)

- **F1 — Pre-exec phase witness (canonical bytecodes).**
  - *Pre-state:* Amsterdam genesis with canonical EIP-4788 (`0x000F...ac02`) and EIP-2935 (`0x0000...2935`) runtime bytecodes deployed (nonce 1, empty storage).
  - *Trigger:* block `N = 42` (`timestamp = 1700000000`, non-zero `parent_beacon_block_root` and `parent_hash`, 0 transactions).
  - *Expected 6-client outcome (2026-12-13):* all 6 clients emit `0x0000...2935` with `storage_changes = [(41, [[0, parent_hash]])]`, `storage_reads = []`, and `0x000F...ac02` with `storage_changes = [(ts%8191, [[0, ts]]), (ts%8191+8191, [[0, beacon_root]])]`, `storage_reads = []`; `SYSTEM_ADDRESS` absent. `block_access_list_hash` agrees 6-of-6.
- **F2 — Pre-exec `storage_reads` witness (no-op `SSTORE` / synthetic `SLOAD`).**
  - *Pre-state:* (a) canonical EIP-2935 predeploy with slot `(N - 1) % 8191` pre-seeded equal to `parent_hash` (no-op `SSTORE`), or (b) synthetic predeploy bytecode at `0x000F...ac02` / `0x0000...2935` that `SSTORE`s slots `0..3` and `SLOAD`s slots `4..6`.
  - *Trigger:* block `N = 1` invoking pre-execution system calls.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients emit the unchanged/read slots in `storage_reads` (slot `0` for F2a; slots `4, 5, 6` for F2b) and written slots at `block_access_index = 0`. Historical `revm v106` emitted `storage_reads = []` (5-vs-1 `block_access_list_hash` split).
- **F3 — Absent / no-code predeploy witness.**
  - *Pre-state:* Amsterdam genesis where `0x000F...ac02` and `0x0000...2935` are absent (no account / empty code).
  - *Trigger:* block `N = 1` with `parent_beacon_block_root` set.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients accept the block and include both predeploy addresses in the BAL with empty change/read lists; `SYSTEM_ADDRESS` absent.
- **F4 — Multi-client cross-check.**
  - Run F1, F2, and F3 across all six clients on the 2026-12-13 pins and compare `block_access_list_hash` (expected: 6-of-6 agreement).

### Live geth probe (2026-12-13)

`items/176/probe/check_pre_exec_bal.go` was incompatible with `go-ethereum v1.17.11-40-gd8087aba2` because `StateDB.Finalise` / `Commit` now take `params.Rules`, `bal.StateAccessList` / `bal.StateMutations` / `AddBlockInitMutations` / `AddAccesses` / `JSONString` were removed, and `core.ProcessBeaconBlockRoot` / `core.ProcessParentBlockHash` now merge directly into a passed `*bal.ConstructionBlockAccessList`. The probe was updated to the `v1.17.11-40` API and extended with C3 (canonical bytecodes via `core.PreExecution`), C4 (absent/no-code predeploys), and C5 (no-op `SSTORE` demotion to `storageReads`):

| Case | System call / setup | Geth `v1.17.11-40` observed |
|---|---|---|
| C1 | `core.ProcessBeaconBlockRoot` (synthetic SSTORE 0–3, SLOAD 4–6) | `0x000f...ac02` in BAL; `SYSTEM_ADDRESS` absent; slots `0..3` in `storageChanges` at `blockAccessIndex: "0x0"`; slots `4..6` in `storageReads` |
| C2 | `core.ProcessParentBlockHash` (synthetic SSTORE 0–3, SLOAD 4–6) | `0x0000...2935` in BAL; `SYSTEM_ADDRESS` absent; slots `0..3` in `storageChanges` at `blockAccessIndex: "0x0"`; slots `4..6` in `storageReads` |
| C3 (= F1) | `core.PreExecution` (canonical EIP-4788 + EIP-2935 bytecodes, block 42) | `SYSTEM_ADDRESS` absent; EIP-4788 has 2 writes (`0x1bb8`, `0x3bb7`) at idx `0`; EIP-2935 has 1 write (`0x29`) at idx `0`; both `storageReads: []` |
| C4 (= F3) | `core.PreExecution` (both predeploys absent) | `SYSTEM_ADDRESS` absent; both `0x0000...2935` and `0x000f...ac02` present in BAL with empty `storageChanges` and `storageReads` |
| C5 (= F2a) | `core.ProcessParentBlockHash` (canonical bytecode, slot 0 pre-seeded with `parentHash`) | `0x0000...2935` in BAL; `storageChanges: []`; `storageReads: ["0x0"]` |

Run (2026-12-13):

```text
$ cd vendor/go-ethereum && go run ../../items/176/probe/check_pre_exec_bal.go
Setup:
  EIP-4788 (beacon roots) = 0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02
  EIP-2935 (history)      = 0x0000F90827F1C53a10cb7A02335B175320002935
  SYSTEM_ADDRESS          = 0xffffFFFfFFffffffffffffffFfFFFfffFFFfFFfE

=== C1: ProcessBeaconBlockRoot (EIP-4788) ===
    PASS  EIP-4788 predeploy in BAL
    PASS  SYSTEM_ADDRESS absent from BAL
    PASS  storageChanges contains slot 0..3 at blockAccessIndex 0
    PASS  storageReads contains slot 4..6

=== C2: ProcessParentBlockHash (EIP-2935) ===
    PASS  EIP-2935 predeploy in BAL
    PASS  SYSTEM_ADDRESS absent from BAL
    PASS  storageChanges contains slot 0..3 at blockAccessIndex 0
    PASS  storageReads contains slot 4..6

=== C3: PreExecution with canonical EIP-4788 & EIP-2935 bytecodes ===
    PASS  SYSTEM_ADDRESS absent from BAL
    PASS  EIP-4788 predeploy in BAL with 2 storageChanges
    PASS  EIP-4788 writes timestamp slot at blockAccessIndex 0
    PASS  EIP-4788 writes root slot at blockAccessIndex 0
    PASS  EIP-4788 has 0 storageReads on fresh write
    PASS  EIP-2935 predeploy in BAL with 1 storageChange
    PASS  EIP-2935 writes (number-1)%8191 slot at blockAccessIndex 0
    PASS  EIP-2935 has 0 storageReads on fresh write

=== C4: PreExecution with absent/no-code predeploys ===
    PASS  SYSTEM_ADDRESS absent from BAL
    PASS  absent EIP-4788 predeploy still in BAL with empty lists
    PASS  absent EIP-2935 predeploy still in BAL with empty lists

=== C5: ProcessParentBlockHash no-op SSTORE (same parentHash) ===
    PASS  EIP-2935 predeploy in BAL
    PASS  no-op SSTORE has 0 storageChanges
    PASS  no-op SSTORE demoted to storageReads (slot 0)

Done. Checks: 32  Failures: 0
```

### Historical empirical anchor (2026-05-10)

On `go-ethereum v1.17.2-116-g73944e329` (bal-devnet-6), the original `probe/check_pre_exec_bal.go` ran C1 and C2 and passed 18/18 checks, witnessing geth's spec-aligned pre-exec BAL recording (`txIndex: 0` via `AddBlockInitMutations`) while legacy `revm v106-84-gab63aab0` dropped all `storage_reads` via its uncalled `update_reads()` helper (#164).

*Note on 2026-12-13 execution status:* Only the single-client geth Go probe was executed live here; `evm2`/`reth`, `besu`, `erigon`, `ethrex`, and `nethermind` alignment on the 2026-12-13 pins is established by direct source inspection, so `status` remains `source-code-reviewed` until 6-client differential execution runs on the 2026-12-13 pins.

## Mainnet reachability

Before remediation (on legacy `revm v106` / `reth v2.1.0`), Glamsterdam activation would have caused a `block_access_list_hash` split whenever any `storage_reads` entry occurred on EIP-2935 or EIP-4788 (pre-exec no-op `SSTORE`, non-canonical predeploy `SLOAD`, or any user transaction reading the EIP-2935/EIP-4788 ring buffers via `get()`, which composes with item #164's general `SLOAD` omission and item #170's post-exec EIP-7002/7251 reads).

Following `reth`'s migration to `alloy-rs/evm2 v1.0.0` (verified on the 2026-12-13 pins), pre-execution system calls commit at `BlockAccessIndex::PRE_EXECUTION` (`0`) through `BalContext::commit` -> `AccountChanges::visit` -> `BalWriter::storage_read`, closing the `reth` split (`remediated: true`).

## Conclusion

**Remediated upstream (`remediated: true`, verified by 6-client source review on 2026-12-13).**

- **Original May 2026 finding (`splits: [reth]`, `mainnet-glamsterdam`):** `geth`, `besu`, `erigon`, `ethrex`, and `nethermind` were spec-aligned on EIP-2935 / EIP-4788 pre-exec BAL recording at `block_access_index = 0`, while legacy `reth`/`revm` (`v106`) dropped all `storage_reads` because `update_reads()` (`vendor/revm/crates/state/src/bal/account.rs:353`) was never invoked by `BalState::commit()` (downstream instance of #164).
- **2026-12-13 re-audit closure:** `reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`). In `evm2`, `pre_execution_system_call_state_changes` (`block/ethereum/execution.rs:261-308`) executes both `BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS` via `execute_system_call` -> `evm.system_call` -> `commit_detached_transaction` at `bal_index = BlockAccessIndex::PRE_EXECUTION` (`0`), streaming writes via `BalWriter::storage`, unchanged/reverted/SLOAD slots via `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), and touch-only accounts via `BalWriter::account_read` while excluding `SYSTEM_ADDRESS`. All five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) remain spec-aligned (with `erigon` and `nethermind` additionally upgrading EIP-2935 to full EVM system calls under Amsterdam), and the updated geth probe passes 32/32 checks across C1–C5.
