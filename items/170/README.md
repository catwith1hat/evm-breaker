---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [59, 86, 90, 160, 164]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7928, EIP-8037, EIP-8282]
splits: [reth]
# main_md_summary: EIP-7928 mandates post-execution system-contract (EIP-7002 / EIP-7251, plus EIP-8282 in Amsterdam) dequeue reads of slots 4+ in `storage_reads`. Legacy `revm v106` omitted them via item #164 (`update_reads()` never invoked by `commit()`); fixed upstream after `reth` migrated to `alloy-rs/evm2 v1.0.0` (`AccountChanges::visit` -> `BalWriter::storage_read`). The May 2026 `nethermind` split was retracted on re-audit: `CountChargeableStorageReads` / `IsFreeStorageReadAccount` (now refactored into `SystemContracts` / `BalReadStoragePlan._chargeableReads` / `PostExecutionReadAllowance`) exempts predeploys only from the mid-block early-rejection spurious-read gas budget per EIP-7928 §Security Considerations, not from BAL emission or structural validation. All 6 clients now align at source level across EIP-7002, EIP-7251, and EIP-8282.
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 170: EIP-7928 system-contract storage reads (EIP-7002 / EIP-7251 / EIP-8282) inclusion

## Summary

EIP-7928 §"Edge Cases (Normative)" (`vendor/EIPs/EIPS/eip-7928.md:271, 276-277`) specifies exact recording rules for post-execution system-contract dequeue calls at `block_access_index = len(transactions) + 1`:

> - **EIP-7002 (withdrawals):** Storage slots **0–3** (4 slots) are recorded after the dequeuing call under the standard storage read/write rules. The dequeue also reads up to 3 × `MAX_WITHDRAWAL_REQUESTS_PER_BLOCK` queue data slots (from slot 4 onward), which appear as `storage_reads`.
> - **EIP-7251 (consolidations):** Storage slots **0–3** (4 slots) are recorded after the dequeuing call under the standard storage read/write rules. The dequeue also reads up to 4 × `MAX_CONSOLIDATION_REQUESTS_PER_BLOCK` queue data slots (from slot 4 onward), which appear as `storage_reads`.

By 2026-12-13, Amsterdam (Glamsterdam) also includes **EIP-8282** (`vendor/EIPs/EIPS/eip-8282.md:39-47, 65-102`), which adds two post-execution request-queue predeploys derived from the identical EIP-7002/EIP-7251 queue template (slots 0–3 for `stored_excess`, `count`, `queue_head`, `queue_tail`; slots 4+ for queued records):

- `BUILDER_DEPOSIT_CONTRACT_ADDRESS` (`0x0000bFF46984e3725691FA540a8C7589300D8282`, request type `0x03`, up to `MAX_DEPOSIT_REQUESTS_PER_BLOCK = 64` × 6 slots/record).
- `BUILDER_EXIT_CONTRACT_ADDRESS` (`0x000064D678505ad48F8cCb093BC65613800E8282`, request type `0x04`, up to `MAX_EXIT_REQUESTS_PER_BLOCK = 16` × 3 slots/record).

Additionally, EIP-8037 (`vendor/EIPs/EIPS/eip-8037.md:288-300`) funds each system call with a `30_000_000` execution gas budget plus a `state_gas_reservoir` of `STATE_BYTES_PER_STORAGE_SET × CPSB × SYSTEM_MAX_SSTORES_PER_CALL` (`16` new slots), and EIP-7928 §"Security Considerations / Spurious Storage Reads" (`eip-7928.md:579-581`) explicitly notes that system-call storage reads are not paid for by block gas and must not trigger false-positive early rejection:

> Clients SHOULD additionally consider mechanisms to detect infeasible `storage_reads` during execution and reject the block before it completes. Any such mechanism MUST NOT reject a valid block; in particular, the storage reads performed by system calls are not paid for by block gas and cannot be bounded by it.

**Historical May 2026 audit (`2026-05-09` / `2026-05-10`, bal-devnet-6 pins):**
The May 2026 audit reported a 4-vs-2 split (`splits: [nethermind, reth]`, `mainnet-glamsterdam`):

1. **`reth` / legacy `revm v106-84-gab63aab0` — CONFIRMED SPLIT (broader item #164 bug):** `BalState::commit()` never called `update_reads()` (`vendor/revm/crates/state/src/bal/account.rs:353`), so `storage_reads` was empty for every account, dropping EIP-7002 / EIP-7251 slot-4+ dequeue reads on every active block.
2. **`nethermind 1.14.1-4180-g2b8b649217` — FLAGGED ON `IsFreeStorageReadAccount`:** The audit quoted `CountChargeableStorageReads` / `IsFreeStorageReadAccount` (`BlockAccessList.cs:624-629`) and interpreted the hardcoded EIP-7002 / EIP-7251 predeploy exemption as suppressing slot-4+ `storage_reads` from nethermind's emitted BAL.

**2026-12-13 re-audit (`remediated: true`, `splits: [reth]`, 6-of-6 source-code-aligned):**
Direct source inspection across all six clients on the 2026-12-13 pins closes both halves and expands verification to EIP-8282:

1. **`reth` / `evm2` (`reth v2.12.1-116-g633973fb04`, `alloy-rs/evm2 v1.0.0`) — REMEDIATED UPSTREAM:** `reth` replaced `revm` with `evm2`. Post-execution system calls (`post_execution_system_call_state_changes` at `block/ethereum/execution.rs:381-448`, covering EIP-7002, EIP-7251, and EIP-8282) execute at `bal_index = n + 1` and commit through `commit_detached_transaction` -> `State::commit_transaction` -> `CacheDB::commit` -> `BalContext::commit` -> `AccountChanges::visit` (`evm/state/stream.rs:74-107`). Every unchanged loaded slot is streamed to `BalWriter::storage_read` (`evm/bal/list.rs:159-167`) and emitted in sorted `storage_reads` by `Bal::to_alloy_bal` / `StorageBal::into_vecs`.
2. **`nethermind` (`2.4.0-preview-g73e998f1ba`) — SPEC-ALIGNED (May 2026 finding retracted as false positive + refactored upstream):** `BlockAccessList.cs` and `IsFreeStorageReadAccount` / `CountChargeableStorageReads` were removed during the BAL refactor into `GeneratedBlockAccessList`, `ReadOnlyBlockAccessList`, `BalReadStoragePlan`, and `BlockAccessListManager.Validation.cs`. Full-pipeline inspection confirms nethermind **unconditionally records, RLP-encodes, and structurally validates** all `storage_reads` (slots 4+) on EIP-7002, EIP-7251, and EIP-8282 (`TracedAccessWorldState.cs:97-146`, `AccountChangesDecoder.cs:246-249`, `BlockAccessListManager.Validation.cs:478-516, 549-573`, `BalReadStoragePlan.cs:233-255`). The refactored predeploy exemption (`SystemContracts` at `BlockAccessListManager.Validation.cs:385-412`, `_chargeableReads` at `BalReadStoragePlan.cs:65-70`, and `PostExecutionReadAllowance` at `:425-440`) applies **strictly** to the mid-block early-rejection spurious-read gas-budget heuristic (`ThrowIfStorageReadBudgetExceeded`, `:448-455`) mandated as a non-false-rejecting DoS guard by EIP-7928 §Security Considerations (`eip-7928.md:579-581`). Retrospectively, May 2026's `CountChargeableStorageReads` was already this same chargeable-read counter rather than BAL emission suppression.
3. **`geth`, `besu`, `erigon`, `ethrex` — ALL SPEC-ALIGNED:** All four execute EIP-7002, EIP-7251, and EIP-8282 at `block_access_index = n + 1` through standard EVM storage-read hooks and emit all slots 0–3 (`storage_changes` or `storage_reads` per net diff) and slots 4+ (`storage_reads` unless written earlier in the block) without any predeploy exemption.

Updated live Go probe `probe/check_system_contract_reads.go` passes 48/48 checks against `go-ethereum v1.17.11-40-gd8087aba2` across all four post-execution request predeploys (EIP-7002, EIP-7251, EIP-8282 Builder Deposit, EIP-8282 Builder Exit). `status` is set to `source-code-reviewed` pending 6-client runtime differential execution on the 2026-12-13 pins.

## Question

For an Amsterdam (Glamsterdam) block where a post-execution request system call — EIP-7002 (withdrawals), EIP-7251 (consolidations), or EIP-8282 (builder deposits / builder exits) — dequeues one or more requests:

1. Does each client's BAL include the predeploy contract address (while keeping `SYSTEM_ADDRESS` absent unless accessed as state)?
2. Does each client's BAL record queue-control slots 0–3 in `storage_changes` (at `block_access_index = n + 1` when mutated, or in `storage_reads` when unchanged under standard storage rules)?
3. Does each client's BAL include queue-data slots `4..(4 + k×N − 1)` (where `k = 3` for EIP-7002 / EIP-8282 exit, `k = 4` for EIP-7251, `k = 6` for EIP-8282 deposit) in `storage_reads` (unless written at an earlier tx index in the same block, in which case they appear only in `storage_changes`)?
4. Does `nethermind` still have `IsFreeStorageReadAccount`, and does its predeploy exemption suppress BAL emission/validation or apply only to the mid-block early-rejection read-budget heuristic?
5. Does `evm2`/`reth` now emit post-execution system-contract `storage_reads` (including EIP-8282) during block execution?

## Hypotheses

- **H1 (geth, besu, erigon, ethrex — CONFIRMED 2026-05-09 & 2026-12-13).** All four flow post-execution system calls (EIP-7002, EIP-7251, and EIP-8282 in Amsterdam) through standard EVM `SLOAD`/`SSTORE` recording hooks at `block_access_index = n + 1` and emit all slot-4+ reads in `storage_reads`.
- **H2 (nethermind BAL suppression — RETRACTED / REFUTED 2026-12-13).** May 2026 hypothesized that `IsFreeStorageReadAccount` (`BlockAccessList.cs:624-629`) suppressed slot-4+ `storage_reads` from nethermind's emitted BAL. On 2026-12-13, `IsFreeStorageReadAccount` is gone; its refactored successor (`SystemContracts` / `BalReadStoragePlan._chargeableReads` / `PostExecutionReadAllowance`) exempts the four request predeploys **only** from the mid-block early-rejection spurious-read gas-budget heuristic (`ThrowIfStorageReadBudgetExceeded`), while recording, RLP encoding, and end-of-block structural validation enforce exact `storage_reads` inclusion on all four predeploys.
- **H3 (mainnet frequency — SUPERSEDED BY REMEDIATION 2026-12-13).** Before `reth`'s migration to `evm2`, the divergence fired on every block dequeuing ≥1 EIP-7002 or EIP-7251 request (routine mainnet validator traffic since Pectra). With all 6 clients aligned at source level on 2026-12-13, no split remains.
- **H4 (empty queues — CONFIRMED 2026-05-09 & 2026-12-13).** When a queue is empty, the dequeue call exits without reading slots 4+ (only reading/updating control slots 0–3 under standard net-change rules); all 6 clients agree.
- **H5 (revm/reth omission — CONFIRMED 2026-05-09; REMEDIATED 2026-12-13 via `evm2`).** Legacy `revm v106` omitted all post-exec system-contract `storage_reads` via item #164's missing `update_reads()` call. In `alloy-rs/evm2 v1.0.0`, `execute_system_call` commits via `commit_detached_transaction` -> `State::commit_transaction` -> `BalContext::commit` -> `AccountChanges::visit` -> `BalWriter::storage_read`, emitting all slot-4+ reads across EIP-7002, EIP-7251, and EIP-8282.

## Findings

### geth

**Spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (source-verified and live-probed on `v1.17.11-40-gd8087aba2`).**

In `v1.17.11-40`, geth consolidated BAL construction directly into `StateDB` (replacing the May 2026 `accesses`/`mutations` return-value API) and added EIP-8282 under `rules.IsAmsterdam`:

- `vendor/go-ethereum/core/state_processor.go:141-145, 200-253`: `Process` calls `PostExecution(..., uint32(len(block.Transactions())+1))`, which runs `ProcessWithdrawals`, then under `rules.IsPrague` runs `ProcessWithdrawalQueue` (`0x01`, `params.WithdrawalQueueAddress`, `:471-473`) and `ProcessConsolidationQueue` (`0x02`, `params.ConsolidationQueueAddress`, `:477-479`), and under `rules.IsAmsterdam` runs `ProcessBuilderDepositQueue` (`0x03`, `params.BuilderDepositAddress`, `:483-485`) and `ProcessBuilderExitQueue` (`0x04`, `params.BuilderExitAddress`, `:489-491`).
- `vendor/go-ethereum/core/state_processor.go:506-552`: `processRequestsSystemCall` checks `GetCodeSize(addr) == 0` (rejecting empty code), sets the EIP-8037 system-call gas budget (`systemCallGasBudget`, `:383-395`), calls `evm.StateDB.Prepare(...)` (initializing `s.stateAccessList` when `rules.IsAmsterdam`, `core/state/statedb.go:1601-1603`), sets `SetTxContext(common.Hash{}, 0, blockAccessIndex)`, invokes `evm.Call(params.SystemAddress, addr, ...)`, finalises `bal := evm.StateDB.Finalise(evm.GetRules())`, and merges via `blockAccessList.Merge(bal)` (`:540-542`).
- `vendor/go-ethereum/core/state/state_object.go:184-188`: every `SLOAD` (and `SSTORE` pre-read) flows through `GetCommittedState(key)`, which unconditionally calls `s.db.stateAccessList.StorageRead(s.address, key)`.
- `vendor/go-ethereum/core/state/state_object.go:254-284` and `vendor/go-ethereum/core/types/bal/bal.go:88-110, 158-195`: `stateObject.finalise()` emits `StorageWrite` for net-mutated slots (deleting them from `StorageReads`), and `ConstructionBlockAccessList.Merge` unions reads while dropping any slot written at any index in the block. No predeploy exemption exists.

Verified live via updated `probe/check_system_contract_reads.go` (48/48 PASS across EIP-7002, EIP-7251, EIP-8282 Builder Deposit, and EIP-8282 Builder Exit).

### besu

**Spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (EVM v1 and EVM v2, `main-rel-v26.12.0-1-g2e4ba6ee8a`).**

- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:392-429`: creates `postExecutionAccessLocationTracker` via `BlockAccessListBuilder.createPostExecutionAccessLocationTracker(transactions.size())` (`BlockAccessList.java:200-203`, setting `blockAccessIndex = transactions.size() + 1` with `sharedIndex = true`), runs withdrawals, and passes that tracker to `requestProcessor.get().process(requestProcessingContext, postExecutionAccessLocationTracker)`.
- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/requests/MainnetRequestsProcessor.java:31-70` and `RequestContractAddresses.java:25-37`: `amsterdamRequestsProcessors` registers `SystemCallRequestProcessor` for `WITHDRAWAL` (EIP-7002), `CONSOLIDATION` (EIP-7251), `BUILDER_DEPOSIT` (EIP-8282, `0x0000BFF46984E3725691FA540A8C7589300D8282`), and `BUILDER_EXIT` (EIP-8282, `0x000064D678505AD48F8CCB093BC65613800E8282`), executed in `RequestType` natural order by `RequestProcessorCoordinator.process` (`RequestProcessorCoordinator.java:44-50`).
- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:146-198, 268-271`: attaches `accessLocationTracker` to the `MessageFrame` (`builder.eip7928AccessList(...)`), executes the system contract through `mainnetTransactionProcessor.getMessageProcessor(...)` with the EIP-8037 reservoir (`:255, 316-320`), and merges via `applyAccessLocationTracker` (`:191, 200-209`).
- `SLoadOperation.java:54-66` / `SLoadOperationV2.java:58-77` -> `getStorageValue` (`AbstractOperation.java:173-180` / `AbstractOperationV2.java:215-221`) unconditionally call `accessList.get().addSlotAccessForAccount(account.getAddress(), slotKey)`.
- `AccessLocationTracker.java:126-135, 214-267` (`sharedIndex = true` path) diffs each `touchedSlot` against `indexStart`: unchanged or read-only slots call `accountBuilder.addStorageRead(slotKeyObj)` (`:257, 262`), net-changed slots call `addStorageChange(...)` (`:264`). `BlockAccessList.java:416-434` ensures `slotReads` and `slotWrites` stay disjoint with no predeploy exemption.

### erigon

**Spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (`v3.8.3-1605-gdc2e58c41e`).**

- `vendor/erigon/execution/protocol/rules/merge/merge.go:237-270`: `Merge.Finalize` calls `misc.DequeueWithdrawalRequests7002` (`eip7002.go:30-48`), `misc.DequeueConsolidationRequests7251` (`eip7251.go:30-48`), and under `config.IsAmsterdam(header.Time)` calls `misc.DequeueBuilderDepositRequests` and `misc.DequeueBuilderExitRequests` (`eip8282.go:46-85`).
- Both validation (`vendor/erigon/execution/stagedsync/exec3_parallel.go:3455-3510`) and block assembly (`vendor/erigon/execution/exec/block_assembler.go:368-400`) run `Finalize` on a `TransactionState` (`ts`) positioned at `TxIndex = len(txs)`, whose `Version.blockAccessIndex()` (`execution/state/versionmap.go:2721-2723`) yields `uint32(TxIndex + 1) = n + 1`, with `ts.StartAccessRecording()` enabled.
- Each `syscall` invokes `protocol.SysCallContract` -> `sysCallContract` (`execution/protocol/block_exec.go:248-323`), which executes `evm.Call` on `ts` with the EIP-8037 `StateGasSystemMaxSstores` reservoir (`:302-306`).
- Inside EVM execution, `opSload` and `opSstore` flow through `TransactionState.GetState` -> `readStateForSet` (`execution/state/read_paths.go:1439-1477`), recording every read slot into `s.reads.SetStorage(addr, key, ...)` (`:1460, 1469`) with `internal = false`.
- `be.blockIO.RecordReads(finalVersion, ts.Reads())` (`exec3_parallel.go:3500`) / `ba.recordPhase` (`block_assembler.go:387`) feed `VersionedIO.AsBlockAccessList()` -> `BlockAccessListBuilder.Add` (`execution/state/versionedio.go:2687-2845`), which registers every read slot via `ensureAccountState(ac, addr).updateReadStorage(key, tr.Val)` (`:2708`) and every written slot via `applyWriteStorage` (`:2816`) with no predeploy exemption.

### evm2

**Remediated upstream; spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (`reth v2.12.1-116-g633973fb04`, `alloy-rs/evm2 v1.0.0`).**

*Historical May 2026 finding (`revm v106-84-gab63aab0`, `reth v2.1.0-105-g8ebfaff13`):*
Legacy `revm` omitted **all** `SLOAD`-only `storage_reads` from the BAL — including EIP-7002 and EIP-7251 slot-4+ dequeue reads — because `update_reads()` at `vendor/revm/crates/state/src/bal/account.rs:353` was never invoked by `BalState::commit()` (item #164's broader bug).

*2026-12-13 re-audit (`alloy-rs/evm2 v1.0.0`):*
`reth` replaced `revm` with `evm2`, which streams both writes and loaded-but-unchanged reads on every commit:

- `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:311-369, 389-394, 588-599`: `EthBlockExecutor::finish_with_block_access_list` calls `apply_post_execution_changes(0)`, which sets `bal_index = receipts.len() + 1` (`n + 1`), applies withdrawals, and calls `post_execution_system_call_state_changes`.
- `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:381-448`: `post_execution_system_call_state_changes` executes `WITHDRAWAL_REQUEST_ADDRESS` (EIP-7002, `:393-404`), `CONSOLIDATION_REQUEST_ADDRESS` (EIP-7251, `:406-417`), and under `SpecId::AMSTERDAM`, `BUILDER_DEPOSIT_REQUEST_ADDRESS` (`:420-431`) and `BUILDER_EXIT_REQUEST_ADDRESS` (`:433-444`), all via `execute_system_call` (`:450-480`).
- `vendor/evm2/crates/evm2/src/evm/system.rs:124-200` and `ethereum/mod.rs:586-650`: `evm.system_call` prewarms the system contract, funds the EIP-8037 `SYSTEM_MAX_SSTORES_PER_CALL` reservoir (`:164-171`), and loads only the target contract (`to`) without loading `SYSTEM_ADDRESS` into the transaction overlay. During execution, `Evm::sload` (`evm/mod.rs:2158-2181`) and `Evm::sstore` (`:2183-2215`) insert every accessed slot into `account.storage.slots`.
- `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:217-231, 478-479`: `execute_system_call` detaches `PendingState` and calls `commit_detached_transaction` -> `State::commit_transaction` (`evm/state/mod.rs:1048-1056`) -> `CacheDB::commit` (`evm/db/cache.rs:158-161`) -> `BalContext::commit` (`evm/bal/bal_context.rs:182-187`) -> `AccountChanges::visit` (`evm/state/stream.rs:74-107`):
  - Net-changed slots (slots 0–3 written to new values) invoke `BalWriter::storage` (`evm/bal/list.rs:135-146`), appending `(bal_index = n + 1, current)`.
  - Loaded-but-unchanged slots (slots 4+ read by `SLOAD`, or no-op `SSTORE` on slots 0–3) invoke `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), inserting `self.bal.accounts.entry(address).or_default().storage.storage.entry(key).or_default()`.
- `vendor/evm2/crates/evm2/src/evm/bal/list.rs:45-81, 178-196` and `evm/bal/account.rs:344-361`: `Bal::to_alloy_bal` and `StorageBal::into_vecs` map empty `BalChanges` entries into sorted `storage_reads` and non-empty entries into sorted `storage_changes` (preserving slots written in an earlier tx exclusively in `storage_changes`). `vendor/reth/crates/ethereum/evm/src/executor.rs:151-229` wraps `evm2::block::ethereum::EthBlockExecutor` directly with no filtering or predeploy exemption.

*(Out-of-scope note for items #59/#86/#90: `evm2`'s `execute_system_call` at `execution.rs:458-460` and test `request_contract_without_code_produces_no_requests` at `block/ethereum/tests.rs:221-231` treat a missing/empty-code request contract as a no-op rather than invalidating the block; on canonical chains where all four predeploys hold bytecode prior to activation, this path is never reached and does not affect BAL storage-read recording.)*

### ethrex

**Spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (`v33.0.0-149-g7d85e3fe8`).**

- `vendor/ethrex/crates/vm/backends/levm/mod.rs:12139-12167` (sequential) and `:13033-13082` (pipeline): both paths set `post_tx_index = transactions.len() + 1` via `db.set_bal_index(post_tx_index)`, process withdrawals, and execute `extract_all_requests_levm` / `extract_system_requests_levm` (`:19657-19698`), invoking `read_withdrawal_requests` (EIP-7002, `:19347-19376`), `dequeue_consolidation_requests` (EIP-7251, `:19378-19407`), and for `fork >= Fork::Amsterdam`, `read_builder_deposit_requests` (`:19409-19438`) and `dequeue_builder_exit_requests` (`:19440-19469`).
- `vendor/ethrex/crates/vm/backends/levm/mod.rs:19543-19644`: `generic_system_contract_levm` enforces non-empty bytecode for all Prague/Amsterdam request predeploys (`:19604-19613`), calls `recorder.enter_system_call()` (`:19622-19624`), runs `VM::execute()`, and calls `recorder.exit_system_call()` (`:19639-19641`).
- `vendor/ethrex/crates/common/types/block_access_list.rs:1073-1080, 1138-1172`: `in_system_call` filters **only** `SYSTEM_ADDRESS` from `record_touched_address` / `extend_touched_addresses` / `record_balance_change`. `record_storage_read(address, slot)` (`:1160-1172`) has no system-call or predeploy filter.
- Both interpreter `OpSLoadHandler` / `OpSStoreHandler` (`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:303, 447`, `db/gen_db.rs:2694, 2732`) and TCO dispatch (`crates/vm/levm/src/tco_dispatch.rs:4090, 4318`) unconditionally call `recorder.record_storage_read(...)` after pre-state gas checks pass.
- `BlockAccessListRecorder::build` (`block_access_list.rs:1345-1393`) emits all non-promoted `storage_reads` in sorted slot order for every touched account, including all four request predeploys.

### nethermind

**Spec-aligned across EIP-7002, EIP-7251, and EIP-8282 (`2.4.0-preview-g73e998f1ba`); May 2026 split retracted as false positive and helper refactored upstream.**

*Historical May 2026 record (`1.14.1-4180-g2b8b649217`):*
Item #170 previously quoted `BlockAccessList.cs:624-629`:

```csharp
internal static int CountChargeableStorageReads(AccountChanges accountChanges) =>
    IsFreeStorageReadAccount(accountChanges.Address) ? 0 : accountChanges.StorageReads.Count;

internal static bool IsFreeStorageReadAccount(Address address) =>
    address == Eip7002Constants.WithdrawalRequestPredeployAddress ||
    address == Eip7251Constants.ConsolidationRequestPredeployAddress;
```

and concluded that `IsFreeStorageReadAccount` suppressed EIP-7002 / EIP-7251 slot-4+ `storage_reads` from nethermind's emitted BAL.

*2026-12-13 re-audit (`2.4.0-preview-g73e998f1ba`):*
`BlockAccessList.cs` and `IsFreeStorageReadAccount` / `CountChargeableStorageReads` have been removed and refactored into separate BAL data, encoding, coverage, and validation types. Direct tracing of the full pipeline confirms **zero suppression** of system-contract `storage_reads` in BAL generation, RLP encoding, or end-of-block validation:

1. **System-call execution at `block_access_index = n + 1`:** `BlockProcessor.FinalizeBlock` (`Nethermind.Consensus/Processing/BlockProcessor.cs:316`) invokes `BlockAccessListManager.ProcessExecutionRequests` (`BlockAccessListManager.SystemContracts.cs:85-91`), which pulls `GetPostExecution()` (clamped to `block.Transactions.Length + 1`, `BlockAccessListManager.TxProcessorPool.cs:47, 139, 318-319`) and runs `ExecutionRequestsProcessor.ProcessExecutionRequests` (`Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:148-192, 296-322`) over EIP-7002, EIP-7251, and (under Amsterdam, `Nethermind.Specs/Forks/25_Amsterdam.cs:27`, `spec.IsEip8282Enabled = true`) EIP-8282 `BuilderDepositRequestPredeployAddress` and `BuilderExitRequestPredeployAddress` on `postExecution.WorldState` (`TracedAccessWorldState`).
2. **Unconditional `storage_reads` recording:** `InstructionSLoad` (`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:911`) and `InstructionSStoreMetered` (`:611`) call `vm.WorldState.Get` -> `TracedAccessWorldState.Get` (`Nethermind.Evm/State/TracedAccessWorldState.cs:97-146`). In sequential/block-production mode, `GetStorageSlow` unconditionally calls `accountChanges.AddStorageReadUnchecked(in storageCell.Index)` (`:143`); in parallel verify-only mode, `BalReadCoverage.TryMark` (`Nethermind.Core/BlockAccessLists/BalReadCoverage.cs:57-82`) sets the block-coverage bit in `_bits[word]` (`:78`) for every declared read regardless of `Plan.IsChargeable`, while `BlockAccessListBasedWorldState.Get` (`Nethermind.State/BlockAccessListBasedWorldState.cs:145-185`) rejects any undeclared read with `MissingStorage`.
3. **Unconditional RLP encoding & exact end-of-block validation:** `GeneratedAccountChanges.Merge` (`GeneratedAccountChanges.cs:234-240`) merges all non-written `StorageReads`, and `AccountChangesDecoder.EncodePrepared` (`Nethermind.Serialization.Rlp/Eip7928/AccountChangesDecoder.cs:246-249`) encodes `item.GetSortedStorageReads()` for every account with no predeploy filter. On validation, `ValidateGeneratedStructuralEquivalence` (`BlockAccessListManager.Validation.cs:478-516`), `BlockAccessListValidationIndex.FindStructuralMismatch` (`:253-349`), and `BalReadStoragePlan.TryFindUncovered` (`BalReadStoragePlan.cs:233-255`, checking `_bits`, not `_chargeableReads`) all enforce exact `storage_reads` set equality on EIP-7002, EIP-7251, and EIP-8282.
4. **Actual role of the refactored predeploy exemption (early-rejection gas budget only):** The successor to `IsFreeStorageReadAccount` / `CountChargeableStorageReads` lives in:
   - `BlockAccessListManager.Validation.cs:385-412` (`SystemContracts` containing EIP-7002, EIP-7251, EIP-8282 BuilderDeposit, and EIP-8282 BuilderExit; `IsSystemContract`; `SystemContractStorageReads`),
   - `BalReadStoragePlan.cs:59-71` (`_chargeableReads` clears the chargeable bit for those four predeploys, used solely to gate `ChargeableReadCount++` at `BalReadCoverage.cs:79`),
   - `BlockAccessListManager.Validation.cs:425-455` (`PostExecutionReadAllowance` adding `SystemCallBaseGasLimit / ColdSLoad` for any non-canonical request contract bytecode, feeding `ThrowIfStorageReadBudgetExceeded`: `_gasRemaining < (surplusReads - _postExecutionReadAllowance) * Eip7928Constants.ItemCost`).
   This heuristic checks mid-block whether remaining block gas can plausibly pay for undeclared-so-far `storage_reads`, directly implementing EIP-7928 §"Security Considerations / Spurious Storage Reads" (`eip-7928.md:579-581`: *"Any such mechanism MUST NOT reject a valid block; in particular, the storage reads performed by system calls are not paid for by block gas and cannot be bounded by it"*), verified by unit tests in `Nethermind.Blockchain.Test/BlockProcessorTests.cs:3199-3250`. Because `CountChargeableStorageReads` in May 2026 already returned only an integer chargeable-read count rather than filtering `StorageReads`, the May 2026 `nethermind` split was a false positive.

## Cross-reference table

| Aspect (post-exec `block_access_index = n + 1`) | Spec (EIP-7928 / 8282) | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| EIP-7002 predeploy in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7002 slots 0–3 in `storage_changes` (if mutated) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7002 slots 4+ in `storage_reads` | required | ✓ | ✓ | ✓ | ✓ *(was ✗ in revm v106 via #164)* | ✓ | ✓ *(May 2026 ✗ retracted; budget-only)* |
| EIP-7251 predeploy & slots 0–3 / 4+ | required | ✓ | ✓ | ✓ | ✓ *(was ✗ in revm v106 via #164)* | ✓ | ✓ *(May 2026 ✗ retracted; budget-only)* |
| EIP-8282 Builder Deposit (`0x03`) slots 0–3 / 4+ (Amsterdam) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-8282 Builder Exit (`0x04`) slots 0–3 / 4+ (Amsterdam) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `SYSTEM_ADDRESS` absent from BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Predeploy exemption in BAL emission/validation | forbidden | none | none | none | none | none | none *(early-rejection read budget only)* |

## Empirical tests

### Fuzzing vectors (differential execution queue)

- **F1 — Empty queues (control).**
  - *Pre-state:* Amsterdam genesis with canonical EIP-7002, EIP-7251, and EIP-8282 predeploys; `queue_head == queue_tail == 0` on all four contracts.
  - *Trigger:* Empty block (`n = 0` txs) executing post-execution system calls at `block_access_index = 1`.
  - *Expected 6-client outcome:* No slot-4+ reads in any client; slots 0–3 recorded per standard read/write diff rules; all 6 clients produce identical `block_access_list_hash`.
- **F2 — One EIP-7002 withdrawal request dequeued (minimum reproducer).**
  - *Pre-state:* Amsterdam state with 1 queued EIP-7002 request (`slot 2 = 0`, `slot 3 = 1`, queue data at slots `4, 5, 6` populated in an earlier block).
  - *Trigger:* Next block (`n = 0` txs) dequeuing the request at `block_access_index = 1`.
  - *Expected 6-client outcome (2026-12-13):* All 6 clients include `0x00000961ef480eb55e80d19ad83579a64c007002` with control-slot writes at `block_access_index = 1` and `storage_reads = [0x4, 0x5, 0x6]` (plus any unchanged control slots). Historical `revm v106` emitted `storage_reads = []`, causing a `block_access_list_hash` mismatch.
- **F3 — Maximum EIP-7002 dequeue (`MAX_WITHDRAWAL_REQUESTS_PER_BLOCK = 16`).**
  - *Pre-state:* 16 queued EIP-7002 requests occupying 48 queue data slots (`4..51`) written in a prior block, with `block.gasUsed = 0`.
  - *Trigger:* Empty block (`n = 0`) dequeuing all 16 requests.
  - *Expected 6-client outcome:* All 6 clients emit all 48 slots in `storage_reads`, and `nethermind`'s mid-block early-rejection budget check (`ThrowIfStorageReadBudgetExceeded`) does **not** reject the block despite `gasUsed = 0` because `SystemContractStorageReads` / `_chargeableReads` exempts EIP-7002 reads from block-gas charging while `ValidateStructuralEquivalence` / `TryFindUncovered` still verifies all 48 reads.
- **F4 — One EIP-7251 consolidation request dequeued.**
  - *Pre-state:* 1 queued EIP-7251 request occupying 4 queue data slots (`4..7`) written in a prior block.
  - *Trigger:* Block dequeuing the request at `block_access_index = n + 1`.
  - *Expected 6-client outcome:* All 6 clients emit `0x0000bbddc7ce488642fb579f8b00f3a590007251` with slots `4..7` in `storage_reads`.
- **F5 — Mixed EIP-7002 + EIP-7251 + EIP-8282 (Builder Deposit & Builder Exit) in one Amsterdam block.**
  - *Pre-state:* At least 1 pre-queued request in each of EIP-7002 (`3` slots), EIP-7251 (`4` slots), EIP-8282 Builder Deposit (`6` slots), and EIP-8282 Builder Exit (`3` slots).
  - *Trigger:* Amsterdam block dequeuing all four queues at `block_access_index = n + 1`.
  - *Expected 6-client outcome:* All 6 clients emit all four predeploy addresses with their respective slot-4+ `storage_reads` and slot-0..3 diffs, zero `SYSTEM_ADDRESS` entries, and identical `block_access_list_hash`.
- **F6 — Same-block enqueue + dequeue (read-vs-write promotion check).**
  - *Pre-state:* Empty EIP-7002 queue.
  - *Trigger:* Tx 1 submits a withdrawal request (writing queue slots `4..6` at `block_access_index = 1`); post-execution at `block_access_index = 2` dequeues and `SLOAD`s slots `4..6`.
  - *Expected 6-client outcome:* All 6 clients keep slots `4..6` exclusively in `storage_changes` (at index 1) and omit them from `storage_reads` per EIP-7928 uniqueness (`eip-7928.md:192, 406`).

### Live geth probe (2026-12-13)

`items/170/probe/check_system_contract_reads.go` originally failed to compile against `go-ethereum v1.17.11-40-gd8087aba2` because `StateDB.Finalise`/`Commit` now take `params.Rules`, `bal.StateAccessList`/`bal.StateMutations` were removed in favor of `StateDB`-integrated `bal.ConstructionBlockAccessList`, and `core.ProcessWithdrawalQueue` / `ProcessConsolidationQueue` now take `(*[][]byte, params.Rules, *vm.EVM, uint32, *bal.ConstructionBlockAccessList) error`.

The probe was updated to the `v1.17.11-40` API and extended with C3 (`ProcessBuilderDepositQueue`, EIP-8282) and C4 (`ProcessBuilderExitQueue`, EIP-8282). Synthetic bytecode at each predeploy `SSTORE`s slots `0..3` to `1..4` and `SLOAD`s pre-seeded slots `4..6`:

| Case | System call | Geth `v1.17.11-40` observed |
|---|---|---|
| C1 | `core.ProcessWithdrawalQueue` (EIP-7002) | `0x00000961ef480eb55e80d19ad83579a64c007002` in BAL; `SYSTEM_ADDRESS` absent; slots `0..3` in `storageChanges` at `blockAccessIndex=0x1`; slots `4..6` in `storageReads`; `Validate()` ok |
| C2 | `core.ProcessConsolidationQueue` (EIP-7251) | `0x0000bbddc7ce488642fb579f8b00f3a590007251` — same shape |
| C3 | `core.ProcessBuilderDepositQueue` (EIP-8282) | `0x0000bff46984e3725691fa540a8c7589300d8282` — same shape |
| C4 | `core.ProcessBuilderExitQueue` (EIP-8282) | `0x000064d678505ad48f8ccb093bc65613800e8282` — same shape |

Run (2026-12-13):

```text
$ cd vendor/go-ethereum && go run ../../items/170/probe/check_system_contract_reads.go
Setup:
  C1 ProcessWithdrawalQueue (EIP-7002) = 0x00000961Ef480Eb55e80D19ad83579A64c007002
  C2 ProcessConsolidationQueue (EIP-7251) = 0x0000BBdDc7CE488642fb579F8B00f3a590007251
  C3 ProcessBuilderDepositQueue (EIP-8282) = 0x0000bFF46984e3725691FA540a8C7589300D8282
  C4 ProcessBuilderExitQueue (EIP-8282) = 0x000064D678505ad48F8cCb093BC65613800E8282

=== C1: ProcessWithdrawalQueue (EIP-7002) ===
    PASS  ProcessWithdrawalQueue (EIP-7002) predeploy in BAL
    PASS  SYSTEM_ADDRESS absent from BAL
    PASS  BAL passes canonical validation
    PASS  storageChanges has 4 slots (0-3)
    PASS  storageChanges[0] = 1 at blockAccessIndex=1
    PASS  storageChanges[1] = 2 at blockAccessIndex=1
    PASS  storageChanges[2] = 3 at blockAccessIndex=1
    PASS  storageChanges[3] = 4 at blockAccessIndex=1
    PASS  storageReads has 3 slots (4-6)
    PASS  storageReads contains slot 4
    PASS  storageReads contains slot 5
    PASS  storageReads contains slot 6
...
=== C2: ProcessConsolidationQueue (EIP-7251) ===   (12/12 PASS)
=== C3: ProcessBuilderDepositQueue (EIP-8282) ===  (12/12 PASS)
=== C4: ProcessBuilderExitQueue (EIP-8282) ===     (12/12 PASS)

Done. Checks: 48  Failures: 0
```

### Historical empirical anchor (2026-05-09)

On `go-ethereum v1.17.2-116-g73944e329` (bal-devnet-6), the original `probe/check_system_contract_reads.go` ran C1 (`ProcessWithdrawalQueue`) and C2 (`ProcessConsolidationQueue`) and passed 16/16 checks, confirming geth's spec-aligned emission while legacy `revm v106-84-gab63aab0` omitted all `storage_reads`.

*Note on 2026-12-13 execution status:* Only the single-client geth Go probe was executed live here; `besu`, `erigon`, `evm2`/`reth`, `ethrex`, and `nethermind` alignment on the 2026-12-13 pins is established by direct source inspection, so `status` remains `source-code-reviewed` until full 6-client runtime differential execution runs on the 2026-12-13 pins.

## Mainnet reachability

Before remediation (on legacy `revm v106` / `reth v2.1.0`), Glamsterdam activation would have caused a `block_access_list_hash` split on **every block** where at least one validator withdrawal request (EIP-7002) or consolidation request (EIP-7251) — and in Amsterdam, builder deposit or exit request (EIP-8282) — was dequeued from a prior block's queue, because `revm` emitted `storage_reads = []` for every account (item #164). Validator withdrawal and consolidation requests are routine mainnet traffic since Pectra activation.

Following `reth`'s migration to `alloy-rs/evm2 v1.0.0` (verified on the 2026-12-13 pins) and retraction of the May 2026 `nethermind` false positive, all six clients align at source level and the mainnet-glamsterdam split is closed (`remediated: true`).

## Conclusion

**Remediated upstream (`remediated: true`, `splits: [reth]`, verified by 6-client source review on 2026-12-13).**

- **Original May 2026 finding (`splits: [nethermind, reth]`, `mainnet-glamsterdam`):**
  1. `reth` / legacy `revm v106` genuinely split 1-vs-5 on every block dequeuing EIP-7002/7251 requests because `BalState::commit()` never called `update_reads()` (`bal/account.rs:353`, item #164).
  2. `nethermind` was flagged for `IsFreeStorageReadAccount` / `CountChargeableStorageReads` (`BlockAccessList.cs:624-629`).
- **2026-12-13 re-audit resolution:**
  1. **`reth` / `evm2` fixed upstream:** `reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`), where `post_execution_system_call_state_changes` (EIP-7002, EIP-7251, and EIP-8282) commits through `commit_detached_transaction` -> `State::commit_transaction` -> `CacheDB::commit` -> `BalContext::commit` -> `AccountChanges::visit` -> `BalWriter::storage_read`, emitting all slot-4+ reads in sorted `storage_reads`.
  2. **`nethermind` split retracted + refactored:** `IsFreeStorageReadAccount` was removed during nethermind's BAL refactor; full-pipeline tracing of `TracedAccessWorldState`, `GeneratedAccountChanges`, `AccountChangesDecoder`, `BalReadStoragePlan`, `BalReadCoverage`, `BlockAccessListValidationIndex`, and `BlockAccessListManager.Validation.cs` proves nethermind records, RLP-encodes, and structurally validates every EIP-7002, EIP-7251, and EIP-8282 `storage_reads` entry. The refactored predeploy exemption (`SystemContracts` / `_chargeableReads` / `PostExecutionReadAllowance`) applies strictly to the mid-block early-rejection spurious-read gas-budget heuristic per EIP-7928 §Security Considerations (`eip-7928.md:579-581`), as `CountChargeableStorageReads` already did in May 2026.
  3. **All 6 clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`)** now agree at source level across EIP-7002, EIP-7251, and EIP-8282, and the updated geth probe passes 48/48 checks across C1–C4.
