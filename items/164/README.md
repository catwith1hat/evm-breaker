---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [160]
eips: [EIP-2929, EIP-7928]
splits: [reth]
# main_md_summary: Legacy revm's post-hoc BAL commit never called `update_reads()`, omitting all SLOAD-only `storage_reads` on every block (1-vs-5; fixed upstream after reth migrated to alloy-rs/evm2 v1.0.0, where `AccountChanges::visit` -> `BalWriter::storage_read` records all loaded-but-unchanged storage slots)
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 164: EIP-7928 BAL recording model — legacy revm omitted SLOAD-only storage reads (remediated via evm2)

## Summary

EIP-7928 §"Scope and Inclusion" (`vendor/EIPs/EIPS/eip-7928.md:93-114`) mandates that the Block-Level Access List (BAL) include accessed addresses **even when no state change occurs** (`BALANCE` / `EXTCODE*` / `CALL*` targets, sender, recipient, precompiles, withdrawal recipients, system contracts, etc.). EIP-7928 §"Recording Semantics by Change Type / Storage" (`eip-7928.md:206-218, 269`) further mandates that `storage_reads` include:

- Slots accessed via `SLOAD` that are not written (after pre-state gas validation passes).
- Slots written with unchanged values (no-op `SSTORE` where post-value equals pre-value, and reverted `SSTORE` / exceptional-halt accesses).

**Historical May 2026 audit (`2026-05-09` / `2026-05-10`, bal-devnet-6 pins, `revm v106-84-gab63aab0`):**
Source-level audit split the question into two surfaces:

1. **Account-level access (`BALANCE` / `EXTCODE*` / `CALL*` targets, etc.) — REFUTED**: legacy `revm` already recorded accessed-but-unchanged accounts because `load_account_info_skip_cold_load()` (`crates/handler/src/host.rs:26`) populated `EvmState`, `finalize()` (`crates/journal/inner.rs:204`) returned unmodified `Loaded` entries, and `BalState::commit()` (`crates/database/interface/src/bal.rs:198-212`) emitted empty `BalWrites` that converted into `AccountChanges{address, [], [], [], [], []}`.
2. **Storage-level reads (`SLOAD` without `SSTORE`) — CONFIRMED 1-vs-5 SPLIT (`splits: [reth]`)**: in legacy `revm`, `update_reads()` existed at `crates/state/src/bal/account.rs:353` but was **never invoked by `BalState::commit()`**. Storage reads could only enter via the external input parser `try_from_alloy()` (`bal/account.rs:99-101`). Every BAL produced by `revm`/`reth` had `storage_reads = []` for every account, causing a guaranteed day-1 `block_access_list_hash` split on every Glamsterdam block performing any pure `SLOAD` (including EIP-7002/7251 system contract reads in item #170 and reverted-write reads in item #173).

**2026-12-13 re-audit (`remediated: true`, 6-of-6 source-code-aligned):**
Between May and December 2026, `reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`), which redesigned transaction state commits around the `StateChangeSource` / `StateChangeSink` streaming model. In `evm2`:

- Every `SLOAD` (`interpreter/instructions/host.rs:15-32` -> `Evm::sload` at `evm/mod.rs:2158-2181`) and `SSTORE` (`host.rs:50-105` -> `Evm::sstore` at `evm/mod.rs:2183-2215`) inserts accessed slots into `account.storage.slots` after pre-state cold-access gas validation (`StorageHandle::into_slot_inner` at `evm/state/storage.rs:197-235`).
- `State::rollback` (`evm/state/mod.rs:891-933`) reverts `current` values and warmth without evicting loaded accounts or storage slots from the transaction overlay, preserving read-only and reverted-write accesses.
- On commit (`State::commit_transaction` -> `CacheDB::commit` -> `BalContext::commit` -> `AccountChanges::visit` at `evm/state/stream.rs:74-107`), every loaded-but-unchanged slot is emitted via `sink.storage_read(...)` -> `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), which populates `account.storage.storage.entry(key).or_default()`.
- `Bal::to_alloy_bal` (`evm/bal/list.rs:45-81`) and `StorageBal::into_vecs` (`evm/bal/account.rs:344-361`) map empty `BalChanges` to sorted `storage_reads` and non-empty `BalChanges` to sorted `storage_changes`. System calls (`block/ethereum/execution.rs:450-480`) commit through the identical path.

Direct source inspection of all five other clients on the 2026-12-13 pins (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) confirms all six now agree on both account-level touch-only inclusion and storage-level `storage_reads` (pure `SLOAD`, no-op `SSTORE`, reverted `SSTORE`, pre-state OOG exclusion, and system contract reads). The historical `splits: [reth]` divergence is **remediated upstream** (`remediated: true`); `status` is set to `source-code-reviewed` pending 6-client runtime differential execution on the 2026-12-13 pins.

## Question

For every Glamsterdam (Amsterdam) block where any account performs an `SLOAD` (or no-op / reverted `SSTORE`) on a slot that is not net-written in the same block:

1. Is the slot present in `storage_reads` for that account (and absent from `storage_reads` if written at any index in the block, or if pre-state gas validation failed)?
2. Does `evm2`/`reth`'s commit flow now populate `storage_reads` on its own during execution (rather than only via external BAL import)?
3. Do all six clients agree on accessed-but-unchanged accounts (`BALANCE` / `EXTCODE*` / `CALL*` targets) and on `storage_reads` across normal transactions and system contract calls?
4. Do no-op `SSTORE` (`0 -> 0`) and reverted `SSTORE` (`0 -> 1; REVERT`) paths surface the touched slot in `storage_reads` across all six clients?

## Hypotheses

- **H1 (other 5 clients — CONFIRMED 2026-05-09 & 2026-12-13).** `geth`, `besu`, `erigon`, `nethermind`, and `ethrex` all populate `storage_reads` from storage-read recording hooks (after pre-state gas checks) and exclude slots with recorded writes.
- **H2 (account-level — REFUTED 2026-05-09; STILL ALIGNED 2026-12-13).** Legacy `revm` omitted accessed-but-unchanged accounts. Refuted in May 2026 via empty `BalWrites`; in `evm2` `v1.0.0`, `AccountChanges::visit` -> `BalWriter::account_read` continues to record accessed-but-unchanged accounts with empty change lists.
- **H3 (storage-level — CONFIRMED 2026-05-09; REMEDIATED 2026-12-13).** Legacy `revm`'s `BalState::commit()` never called `update_reads()`, dropping all `SLOAD`-only slots. Remediated in `evm2` `v1.0.0`: `AccountChanges::visit` streams every unchanged loaded slot through `BalWriter::storage_read`, populating `storage_reads` on `to_alloy_bal()` / `From<AccountBal>`.
- **H4 (minimum reproducer F1 — CLOSED 2026-12-13).** Calling a contract executing `PUSH1 0; SLOAD; POP; STOP` must yield contract address + slot `0` in `storage_reads` across all 6 clients (verified live on `geth`, source-verified on all 6 including `evm2`/`reth`).
- **H5 (system contract reads F4 / #170 — RETH SIDE CLOSED 2026-12-13).** In legacy `revm`, EIP-7002/EIP-7251 dequeue `SLOAD`s on slots 4+ were silently dropped by the same missing `update_reads()` call. In `evm2`, `execute_system_call` commits via `commit_detached_transaction` -> `State::commit_transaction` -> `BalContext::commit`, recording system-contract `SLOAD`s in `storage_reads`.

## Findings

### geth

**Spec-aligned (account reads + storage reads + no-op/reverted `SSTORE`).**
In `v1.17.11-40-gd8087aba2`, geth consolidated BAL construction directly into `StateDB` (replacing the May 2026 `v1.17.2` split between `accesses`/`mutations` return values and `AddAccesses`/`AddTransactionMutations`):

- `vendor/go-ethereum/core/state/statedb.go:1601-1603`: `StateDB.Prepare` initializes `s.stateAccessList = bal.NewConstructionBlockAccessList()` when `rules.IsAmsterdam`.
- `vendor/go-ethereum/core/state/statedb.go:656-660`: `getStateObject(addr)` calls `s.stateAccessList.AccountRead(addr)` on every account read (whether or not the account exists), covering `BALANCE`, `EXTCODE*`, `CALL*`, sender, recipient, and precompiles after pre-state gas checks pass.
- `vendor/go-ethereum/core/state/state_object.go:184-188`: `GetCommittedState(key)` calls `s.db.stateAccessList.StorageRead(s.address, key)` on every storage lookup:
  - `opSload` (`core/vm/instructions.go:491-497`) runs after dynamic gas (`operations_acl.go`) and invokes `StateDB.GetState` -> `stateObject.getState` -> `GetCommittedState`. Pre-state OOG halts in gas calculation before `opSload`, so unpaid cold slots are excluded.
  - `opSstore` (`core/vm/instructions.go:499-506`) calls `SetState` -> `getState` -> `GetCommittedState`, recording the slot as a read even for no-op `SSTORE` (`prev == value`) or reverted `SSTORE` (since `stateAccessList` is not rolled back by journal reverts).
- `vendor/go-ethereum/core/state/state_object.go:254-284`: `stateObject.finalise()` emits `StorageWrite` only for slots remaining in `dirtyStorage` (post-value != pre-tx value). `ConstructionBlockAccessList.StorageWrite` (`core/types/bal/bal.go:100-110`) removes the slot from `StorageReads`, and `StorageRead` (`bal.go:88-96`) skips any slot already in `StorageWrites`.
- `vendor/go-ethereum/core/state/statedb.go:909-976`: `finaliseAmsterdam` records balance/nonce/code diffs via `recordAccessListChanges` (`:877-906`) and returns `s.stateAccessList`.
- `vendor/go-ethereum/core/state_processor.go:275-321, 506-542`: `ApplyTransactionWithEVM` and `processRequestsSystemCall` (EIP-7002/7251/8282) finalise and merge per-step BALs into the block BAL via `ConstructionBlockAccessList.Merge` (`core/types/bal/bal.go:158-195`).

Verified live on `v1.17.11-40-gd8087aba2` via `probe/check_sload_storage_reads.go` (29/29 checks PASS across C1–C5).

### besu

**Spec-aligned (account reads + storage reads + no-op/reverted `SSTORE`, across both EVM v1 and EVM v2).**

- `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/operation/AbstractOperation.java:100-180` and `.../v2/operation/AbstractOperationV2.java:142-222`:
  - `getAccount`, `getMutableAccount`, `getOrCreateAccount`, and `getSenderAccount` invoke `accessList.get().addTouchedAccount(...)`, recording accessed-but-unchanged accounts (`BALANCE`, `EXTCODE*`, `CALL*`, etc.).
  - `getStorageValue` (`AbstractOperation.java:173-180`, `AbstractOperationV2.java:215-221`) invokes `accessList.get().addSlotAccessForAccount(account.getAddress(), slotKey)`.
- `SLoadOperation.java:54-66` and `SLoadOperationV2.java:58-77`: check `frame.getRemainingGas() < cost` **before** calling `getStorageValue(...)`, so pre-state OOG excludes the slot while successful `SLOAD` records it.
- `SStoreOperation.java:73-163` and `SStoreOperationV2.java:65-149`: enforce EIP-2200 stipend sentry and EIP-8038 `accessCost` before evaluating `currentValueSupplier` (`getStorageValue`), and also record `addSlotAccessForAccount(address, key)` after writing.
- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/block/access/list/AccessLocationTracker.java:63-71, 100-267`: `createPartialBlockAccessView` iterates every `touchedAccounts` entry and every `touchedSlot`:
  - Deleted accounts, unupdated accounts, slots absent from `updatedStorage`, and no-op/reverted writes (`originalValue.equals(updatedValue)`) call `accountBuilder.addStorageRead(slotKeyObj)`.
  - Net-changed slots call `accountBuilder.addStorageChange(...)`.
- `BlockAccessList.java:416-434`: `BlockAccessListBuilder.AccountBuilder.addStorageWrite` removes `slot` from `slotReads`, and `addStorageRead` ignores any slot present in `slotWrites`. Pre-execution and post-execution system calls pass dedicated `AccessLocationTracker` instances (`BlockSimulator.java:313-421`, `MainnetBlockProcessor`).

### erigon

**Spec-aligned (account reads + storage reads + no-op/reverted `SSTORE`).**
In `v3.8.3-1605-gdc2e58c41e`, `IntraBlockState` has been refactored into `TransactionState` (`execution/state/transaction_state.go`) with incremental `BlockAccessListBuilder` assembly:

- `vendor/erigon/execution/state/transaction_state.go:162, 2540-2552`: `MarkAddressAccess(addr, revertable)` records account accesses in `ts.reads.access` (invoked by `BALANCE`, `EXTCODE*`, `CALL*`, `SELFDESTRUCT`, precompiles, coinbase at `execution/vm/instructions.go:496, 651, 681, 738`, `evm.go:347, 459, 525, 581, 677`, `gas_table.go:601, 623, 818, 832`, `operations_acl.go:343`, `contracts.go:394`).
- `vendor/erigon/execution/vm/instructions.go:881-917`: `opSload` calls `TransactionState.GetState` (`transaction_state.go:983-991`) -> `readState` -> `readStateForSet` (`execution/state/read_paths.go:1430-1477`), which records the read slot into `s.reads.SetStorage(addr, key, ...)` (`read_paths.go:1460, 1469`) after dynamic gas succeeds. `opSstore` -> `SetState` likewise reads through `readStateForSet`.
- `vendor/erigon/execution/state/versionedio.go:2656-2845`: `AsBlockAccessList()` -> `BlockAccessListBuilder.Add`:
  - Iterates `rs.storage` (`:2700-2710`) and calls `account.updateReadStorage(key, tr.Val)` (`:3151-3159`), appending `key` to `account.storageReads` if `!account.hasStorageWrite(key)`.
  - Iterates `writes.Storages()` (`:2810-2818`) calling `applyWriteStorage` -> `addStorageUpdate` (`:3203-3235`), which drops `slot` from `account.storageReads` via `removeStorageRead` (`:3240-3266`) and filters net-zero writes.
  - Iterates `rs.access` (`:2839-2844`) and calls `ensureAccountState(ac, addr)` so touch-only accounts are emitted with empty change lists.
  - `account.finalize()` (`:2976-2985`) copies `account.storageReads` into `changes.StorageReads`.

### evm2

**Historical May 2026 audit (legacy `revm v106-84-gab63aab0` — CONFIRMED 1-vs-5 SPLIT):**
- Account-level surface was spec-aligned: `load_account_info_skip_cold_load()` (`vendor/revm/crates/handler/src/host.rs:26`) added touched accounts to `EvmState`, `finalize()` (`crates/journal/inner.rs:204`) returned unmodified `Loaded` entries, and `BalState::commit()` (`crates/database/interface/src/bal.rs:198-212`) emitted empty `BalWrites` -> `AccountChanges{address, [], [], [], [], []}`.
- Storage-level surface was **broken**: `update_reads()` existed at `vendor/revm/crates/state/src/bal/account.rs:353` but was **never invoked** during `commit()`; its sole call site was `try_from_alloy()` (`bal/account.rs:99-101`). Consequently, every `revm`-generated BAL had `storage_reads = []` for every account.

**2026-12-13 re-audit (`alloy-rs/evm2 v1.0.0` + `reth v2.12.1-116-g633973fb04` — REMEDIATED):**
`reth` migrated from `revm` to `alloy-rs/evm2 v1.0.0`, which replaces the old `BalState::commit()` diff loop with a `StateChangeSource` / `StateChangeSink` streaming pipeline that explicitly reports both writes and loaded-but-unchanged reads:

1. **Opcode & host loading with pre-state gas gating:**
   - `SLOAD` (`vendor/evm2/crates/evm2/src/interpreter/instructions/host.rs:15-32`): computes `skip_cold_load = EIP2929 && cx.gas.remaining() < additional_cold_cost`, then calls `Evm::sload` (`evm/mod.rs:2158-2181`) -> `self.state.storage(address)?.into_slot_with_skip_and_warm(*key, skip_cold_load)`.
   - `SSTORE` (`host.rs:50-105`): checks EIP-2200 stipend (`gas.remaining() <= CallStipend`), spends `SstoreStatic`, computes `skip_cold_load = EIP2929 && gas.remaining() < ColdStorageCost`, then calls `Evm::sstore` (`evm/mod.rs:2183-2215`) -> `into_slot_with_skip_and_warm`.
   - `BALANCE` / `EXTCODE*` / `CALL*` (`interpreter/instructions/env.rs:10-27, 53-55, 114-143`, `system.rs:91, 107`) call `Evm::load_account` (`evm/mod.rs:2121-2152`) -> `self.state.account_with_skip(address, skip_cold_load)`.
   - `StorageHandle::into_slot_inner` (`evm/state/storage.rs:197-235`): when `skip_cold_load && !is_warm`, returns `Err(LoadError::ColdLoadSkipped)` **before** inserting into `storage.slots` (pre-state OOG excluded per EIP-7928). Otherwise inserts `StorageSlot::loaded(value, is_warm)` (`original == current == value`) into `account.storage.slots`.
2. **Rollback & selfdestruct preservation:**
   - `State::rollback` (`evm/state/mod.rs:891-933`): reverts `slot.value.set_current(previous)` and `StorageWarmed`, but **never evicts** loaded accounts or slots from the transaction overlay (`State::loaded_accounts` doc at `evm/state/mod.rs:424-425`). Reverted `SSTORE`s (`0 -> 1; REVERT`), no-op `SSTORE`s (`0 -> 0`), and same-tx `0 -> x -> 0` writes all remain in `account.storage.slots` with `original == current`.
   - `StorageHandle::wipe` (`evm/state/storage.rs:247-250`, invoked for same-tx `SELFDESTRUCT` in `finalize_transaction` at `evm/state/mod.rs:980-1000`): sets `storage.wiped = true` and zeros `current`, so `slot.is_changed(true)` (`!current.is_zero()`) is `false`, surfacing destroyed-account storage keys as `storage_reads` per EIP-7928.
3. **Commit-time streaming into `BalWriter`:**
   - `State::commit_transaction` (`evm/state/mod.rs:1048-1056`) -> `CacheDB::commit` (`evm/db/cache.rs:158-161`) -> `BalContext::commit` (`evm/bal/bal_context.rs:182-187`) -> `TxStateChanges::visit` (`evm/state/pending.rs:181-186`) -> `AccountChanges::visit` (`evm/state/stream.rs:74-107`):
     ```rust
     // vendor/evm2/crates/evm2/src/evm/state/stream.rs:83-106
     for (&key, slot) in &storage.slots {
         let value = &slot.value;
         if slot.is_changed(storage.wiped) {
             sink.storage(StorageChange {
                 address, key, original: value.original, current: value.current,
             })?;
         } else {
             sink.storage_read(address, key, value.original)?;
         }
     }
     if self.is_info_changed() {
         sink.account(AccountChangeRef { ... })
     } else {
         sink.account_read(address, self.current)
     }
     ```
   - `BalWriter` (`vendor/evm2/crates/evm2/src/evm/bal/list.rs:120-168`):
     - `storage_read` (`:159-167`) executes `self.bal.accounts.entry(address).or_default().storage.storage.entry(key).or_default()`, inserting an empty `BalChanges` for pure reads while preserving any prior index's writes for `key`.
     - `account_read` (`:149-156`) executes `self.bal.accounts.entry(address).or_default()`, recording touch-only accounts with empty change lists.
     - `storage` (`:135-146`) updates `BalChanges` at `self.index` (and `BalChanges::update_with_key` at `evm/bal/changes.rs:258-302` pops reverted same-index writes, leaving `is_empty() == true` so same-index net-zero writes demote to reads without removing earlier indices' writes).
   - `Bal::to_alloy_bal` (`evm/bal/list.rs:45-81`) and `From<AccountBal> for AlloyAccountChanges` via `StorageBal::into_vecs` (`evm/bal/account.rs:98-133, 344-361`) split `account.storage.storage` cleanly: `changes.is_empty()` -> sorted `storage_reads`; non-empty -> sorted `storage_changes`. (Note: `StorageBal::update_reads` remains as a helper at `evm/bal/account.rs:327-331`, but execution no longer needs it because `BalWriter::storage_read` populates reads directly.)
4. **System calls & `reth` wiring:**
   - Pre- and post-execution system calls (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:450-480`: EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-8282) run `evm.system_call(...)` and commit via `commit_detached_transaction` (`execution.rs:217-231`) -> `evm.state_mut().commit_transaction()`, so EIP-7002/EIP-7251 dequeue `SLOAD`s on slots 4+ are now recorded in `storage_reads`.
   - `reth` enables the `evm2` BAL builder across block validation (`vendor/reth/crates/evm/evm/src/execute.rs:1130-1144`, `crates/ethereum/evm/src/executor.rs:165-171, 216-229`), payload building (`crates/ethereum/payload/src/lib.rs:221`, `crates/evm/evm/src/execute.rs:885-891`), and parallel BAL execution (`crates/engine/tree/src/tree/payload_processor/bal/execute.rs:158, 184, 197`), and checks `block_access_list_hash` in `crates/ethereum/consensus/src/validation.rs:142-156`.
   - Corroborating upstream unit tests in `vendor/evm2`: `commit_builds_bal_from_pending_overlay` (`evm/bal/list.rs:485-518`), `commit_selfdestruct_uses_finalized_post_state` (`:521-546`), `commit_records_wiped_slot_zeroing_as_read` (`:549-575`), and `same_index_commits_that_restore_a_slot_record_a_read` (`evm/mod.rs:4258-4270`).

### ethrex

**Spec-aligned (account reads + storage reads + no-op/reverted `SSTORE`, across both canonical and TCO dispatch).**

- Account-level touches: `vendor/ethrex/crates/vm/levm/src/opcode_handlers/environment.rs:74-76, 298-300, 399-401` (`BALANCE`, `EXTCODESIZE`, `EXTCODECOPY`, `EXTCODEHASH`) call `recorder.record_touched_address(address)` after pre-state gas validation passes.
- Storage reads (canonical path):
  - `OpSloadHandler` (`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:283-325`): charges cold/warm `SLOAD` gas first, then calls `vm.record_storage_slot_to_bal(address, storage_slot_key)` (`crates/vm/levm/src/db/gen_db.rs:2692-2696` -> `recorder.record_storage_read(address, key)`).
  - `OpSStoreHandler` (`stack_memory_storage_flow.rs:367-387, 446-448`): enforces the Amsterdam `max(access_cost, SSTORE_STIPEND + 1)` pre-state gas gate before calling `recorder.record_storage_read(to, storage_slot_key)`.
- Storage reads (TCO fast path):
  - `sload_warm_lookup` (`crates/vm/levm/src/tco_dispatch.rs:4034-4105`): checks `gas_rem < cost` (`:4073`) before calling `recorder.record_storage_read(to, slot_u256)` (`:4090`) and populating `tco_cache` (`:4101`).
  - `sstore` fast path (`tco_dispatch.rs:4318-4334`) likewise records `record_storage_read` and `record_storage_write`.
- Finalization (`crates/common/types/block_access_list.rs:1345-1391`): `BlockAccessListRecorder::build()` runs `filter_net_zero_storage()`, emits every address in `touched_addresses` (sorted), and populates `storage_reads` with every read slot absent from `reads_promoted_to_writes` and `storage_writes`.

### nethermind

**Spec-aligned (account reads + storage reads + no-op/reverted `SSTORE`).**

- `vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:876-927`: `InstructionSLoad` deducts base + warm/cold storage access gas (`:888, 901-905`) before calling `vm.WorldState.Get(in storageCell, out value)` (`:911`).
- `vendor/nethermind/src/Nethermind/Nethermind.Evm/State/TracedAccessWorldState.cs:97-146, 203-295, 349-355`:
  - `Get(in StorageCell, out UInt256)` -> `GetStorageSlow` (`:116-146`) calls `GeneratingBlockAccessList.RecordReadAndGet(storageCell.Address)` and `accountChanges.AddStorageReadUnchecked(in storageCell.Index)` (or `AddStorageRead` on the parallel path).
  - `GetBalance`, `GetNonce`, `GetCodeHash`, `GetCode`, `AccountExists`, `IsContract`, `IsDeadAccount`, `TryGetAccount` all record `AddAccountRead` / `RecordReadAndGetChanges` (suppressing `Address.SystemUser` per EIP-7928).
- `vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/AccountChangesAtIndex.cs:65-80, 169-268`: `RecordStorageWrite` demotes net-zero writes (`slot.PreTx == after`) into `_storageReads` (`:256-265`), and `StorageReads` strips any slot with an active write at that index (`:76-80`).
- `vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessListAtIndex.cs:306-369`: `Restore(int snapshot)` turns reverted first-write `SSTORE`s into reads (`accountChanges.AddStorageRead(slot)` at `:362`).
- `vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/GeneratedAccountChanges.cs:206-241`: `Merge` unions all per-index `StorageReads` while excluding any slot in `_storageChanges`. (Note: the EIP-7002/7251/8282 check in `BalReadStoragePlan.cs:65-70` only exempts system-contract reads from `_chargeableReads` spurious-read DoS gas accounting per EIP-7928 §Security Considerations; it does not omit them from the generated BAL.)

## Cross-reference table

| Aspect | geth | besu | erigon | evm2 / reth (2026-12-13) | ethrex | nethermind | legacy revm (2026-05-09) |
|---|---|---|---|---|---|---|---|
| `BALANCE` target → `AccountChanges` | recorded | recorded | recorded | recorded (`BalWriter::account_read`) | recorded | recorded | recorded (empty `BalWrites`) |
| `EXTCODESIZE` / `EXTCODEHASH` / `EXTCODECOPY` target | recorded | recorded | recorded | recorded | recorded | recorded | recorded |
| `STATICCALL` / zero-value `CALL` target (no mutation) | recorded | recorded | recorded | recorded | recorded | recorded | recorded |
| **Pure `SLOAD` slot in `storage_reads`** | recorded | recorded | recorded | **recorded (`BalWriter::storage_read`)** | recorded | recorded | **NOT recorded (`update_reads` never called)** |
| No-op `SSTORE` (`0 -> 0`) → `storage_reads` | recorded | recorded | recorded | recorded | recorded | recorded | **NOT recorded** |
| Reverted `SSTORE` (`0 -> 1; REVERT`) → `storage_reads` | recorded | recorded | recorded | recorded (overlay survives `rollback`) | recorded | recorded | **NOT recorded** |
| Pre-state OOG `SLOAD` excluded from `storage_reads` | excluded | excluded | excluded | excluded (`ColdLoadSkipped`) | excluded | excluded | n/a (all reads dropped) |
| System-contract `SLOAD` (EIP-7002/7251) | recorded | recorded | recorded | recorded (`execute_system_call` -> `commit_transaction`) | recorded | recorded | **NOT recorded** |
| Recording mechanism | `StateDB.stateAccessList` (`getStateObject` / `GetCommittedState`) | `AccessLocationTracker` (`AbstractOperation*`) | `TransactionState` read/write sets + `BlockAccessListBuilder` | `TxStateChanges::visit` -> `BalWriter` (`StateChangeSink`) | `BlockAccessListRecorder` (canonical + TCO) | `TracedAccessWorldState` decorator | post-hoc `EvmState` diff (account-only) |

## Empirical tests

### Candidate fuzzing vectors (F1–F5)

- **F1 — Minimal pure `SLOAD` probe.**
  - *Pre-state:* funded sender `A`, contract `C` with bytecode `PUSH1 0x00; SLOAD; POP; STOP` (`6000545000`), empty storage.
  - *Trigger:* tx from `A` calling `C` (`value = 0`, sufficient gas).
  - *Expected 6-client outcome (2026-12-13):* all 6 clients produce `C` in BAL with `storage_reads = [0x0]`, `storage_changes = []` (canonical `block_access_list_hash` agrees 6-of-6). Historical `revm v106` produced `storage_reads = []` (1-vs-5 hash split).
- **F2 — No-op `SSTORE` (`0 -> 0`).**
  - *Pre-state:* funded sender `A`, contract `C` with bytecode `PUSH1 0x00; PUSH1 0x00; SSTORE; STOP` (`600060005500`), slot `0` initially `0`.
  - *Trigger:* tx from `A` calling `C`.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients demote the no-op write and record slot `0` in `storage_reads = [0x0]`, `storage_changes = []`. Historical `revm v106` dropped slot `0` completely.
- **F3 — Multi-slot `SLOAD` probe.**
  - *Pre-state:* funded sender `A`, contract `C` reading `N` slots via `SLOAD` (3 slots in the Go probe; 100 slots in full fuzzing).
  - *Trigger:* tx from `A` calling `C`.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients record all `N` slots sorted ascending in `storage_reads`. Historical `revm v106` produced `storage_reads = []`.
- **F4 — System contract storage reads (composes with item #170).**
  - *Pre-state:* Amsterdam genesis with canonical EIP-7002 (`0x...007002`) / EIP-7251 (`0x...007251`) predeploys and one queued withdrawal request.
  - *Trigger:* block post-execution system call dequeuing the request (reads queue slots `4..6` via `SLOAD`).
  - *Expected 6-client outcome (2026-12-13):* all 6 clients include slots `4..6` in `storage_reads` for `0x...007002`. Historical `revm v106` produced `storage_reads = []`.
- **F5 — Account-level inclusion negative control.**
  - *Pre-state:* funded sender `A`, contract `C` with bytecode `PUSH20 B; BALANCE; POP; STOP`, existing account `B` with no storage.
  - *Trigger:* tx from `A` calling `C`.
  - *Expected 6-client outcome (2026-12-13 & 2026-05-09):* all 6 clients include `B` in BAL with empty `storage_reads`, `storage_changes`, `balance_changes`, `nonce_changes`, `code_changes`.

### Live geth probe (2026-12-13)

`items/164/probe/check_sload_storage_reads.go` was initially incompatible with `go-ethereum v1.17.11-40-gd8087aba2` because `StateDB.Finalise` / `Commit` now take `params.Rules`, `SetTxContext` takes `blockAccessIndex`, `ApplyTransactionWithEVM` returns `(*types.Receipt, *bal.ConstructionBlockAccessList, error)` directly, and `BlockAccessList.JSONString()` was removed. The probe was updated to the `v1.17.11-40` API and extended with C4 (F2 no-op `SSTORE`) and C5 (reverted `SSTORE`):

| Case | Setup | Geth `v1.17.11-40` observed |
|---|---|---|
| C1 (= F1) | `PUSH1 0; SLOAD; POP; STOP` | tx succeeded; `C` in BAL, `storageReads=["0x0"]`, `storageChanges=[]` |
| C2 (= F3-shrunk) | `SLOAD` slots `0, 1, 2` | tx succeeded; `C` in BAL, `storageReads=["0x0","0x1","0x2"]`, `storageChanges=[]` |
| C3 (= F5) | `PUSH20 B; BALANCE; POP; STOP` | tx succeeded; `B` in BAL with all 5 change/read lists empty |
| C4 (= F2) | `PUSH1 0; PUSH1 0; SSTORE; STOP` | tx succeeded; `C` in BAL, `storageReads=["0x0"]`, `storageChanges=[]` |
| C5 (Q4 revert) | `PUSH1 1; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT` | tx reverted; `C` in BAL, `storageReads=["0x0"]`, `storageChanges=[]` |

Run (2026-12-13):

```text
$ cd vendor/go-ethereum && go run ../../items/164/probe/check_sload_storage_reads.go
...
=== C1: SLOAD slot 0 (minimum reproducer, F1) ===
    PASS  tx succeeded
    PASS  C in BAL
    PASS  C has 1 storageRead
    PASS  C storageReads contains slot 0
    PASS  C has NO storageChanges
=== C2: SLOAD slots 0, 1, 2 (multi-slot, F3) ===
    PASS  tx succeeded
    PASS  C in BAL
    PASS  C has 3 storageReads
    PASS  C storageReads contains slot 0
    PASS  C storageReads contains slot 1
    PASS  C storageReads contains slot 2
    PASS  C has NO storageChanges
=== C3: BALANCE on account B (account-level inclusion control, F5) ===
    PASS  tx succeeded
    PASS  B in BAL (account-level inclusion required)
    PASS  B has NO storageReads
    PASS  B has NO storageChanges
    PASS  B has NO balanceChanges
    PASS  B has NO nonceChanges
    PASS  B has NO codeChanges
=== C4: No-op SSTORE 0->0 on slot 0 (F2) ===
    PASS  tx succeeded
    PASS  C in BAL
    PASS  C has 1 storageRead (demoted no-op SSTORE)
    PASS  C storageReads contains slot 0
    PASS  C has NO storageChanges
=== C5: SSTORE 0->1 then REVERT on slot 0 (Question #4) ===
    PASS  tx reverted
    PASS  C in BAL
    PASS  C has 1 storageRead (reverted SSTORE preserved as read)
    PASS  C storageReads contains slot 0
    PASS  C has NO storageChanges

Done. Checks: 29  Failures: 0
```

### Historical empirical anchor (2026-05-09)

On `go-ethereum v1.17.2-116-g73944e329` (bal-devnet-6), the original `probe/check_sload_storage_reads.go` ran C1, C2, and C3 and passed 16/16 checks, witnessing geth's spec-aligned recording while legacy `revm v106-84-gab63aab0` lacked any `update_reads()` call in `BalState::commit()`.

*Note on 2026-12-13 execution status:* Only the single-client geth Go probe was executed live here; `evm2`/`reth`, `besu`, `erigon`, `ethrex`, and `nethermind` alignment on the 2026-12-13 pins is established by direct source inspection (plus `evm2`'s in-tree unit tests), so `status` remains `source-code-reviewed` until 6-client differential execution runs on the 2026-12-13 pins.

## Mainnet reachability

Before remediation (on legacy `revm v106` / `reth v2.1.0`), Glamsterdam activation would have caused a guaranteed day-1 `block_access_list_hash` split on **every block** containing any pure `SLOAD` (an `SLOAD` whose slot is not net-written in the same block), any no-op `SSTORE`, or any reverted `SSTORE`, because `revm` emitted `storage_reads = []` for every account. Pure `SLOAD`s occur in virtually every contract call on mainnet.

Following `reth`'s migration to `alloy-rs/evm2 v1.0.0` (verified on the 2026-12-13 pins), `evm2` records all loaded-but-unchanged storage slots in `storage_reads` via `BalWriter::storage_read`, closing the mainnet-glamsterdam split (`remediated: true`).

## Conclusion

**Remediated upstream (`remediated: true`, verified by 6-client source review on 2026-12-13).**

- **Original May 2026 finding (`splits: [reth]`, `mainnet-glamsterdam`):**
  1. Account-level inclusion (`BALANCE` / `EXTCODE*` / `CALL*` targets) was already spec-aligned in legacy `revm` via empty `BalWrites`.
  2. Storage-level reads (`SLOAD` without `SSTORE`, no-op `SSTORE`, reverted `SSTORE`, EIP-7002/7251 dequeue reads) were broken 1-vs-5 in legacy `revm`: `update_reads()` (`vendor/revm/crates/state/src/bal/account.rs:353`) was never invoked by `BalState::commit()` (`database/interface/src/bal.rs:198-212`), leaving `storage_reads = []` on every account.
- **2026-12-13 re-audit closure:** `reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`). In `evm2`, `Evm::sload` and `Evm::sstore` populate `account.storage.slots` after pre-state cold-access gas validation, `State::rollback` preserves loaded slots in the transaction overlay, and `State::commit_transaction` -> `CacheDB::commit` -> `BalContext::commit` -> `AccountChanges::visit` streams every loaded-but-unchanged slot to `BalWriter::storage_read` (`evm/bal/list.rs:159-167`), which `Bal::to_alloy_bal` / `StorageBal::into_vecs` emits in sorted `storage_reads`. System calls flow through the same commit path, closing the `reth` side of the #164 / #170 / #176 cluster. All five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) remain spec-aligned on the 2026-12-13 pins, and the updated geth probe passes 29/29 checks across C1–C5.
