---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [160]
eips: [EIP-4895, EIP-7002, EIP-7251, EIP-7928, EIP-8282]
splits: [reth]
# main_md_summary: Legacy reth omitted the post-exec BAL index bump before apply_post_execution_changes() (execute.rs:618) and in eth_blockAccessList (bal.rs:58), assigning index n (or 0 when n=0) instead of n+1 to post-exec entries (1-vs-5); remediated upstream on 2026-12-13 pins via migration to alloy-rs/evm2 v1.0.0 where EthBlockExecutor::apply_post_execution_changes() sets block_access_index = n+1 for withdrawals and EIP-7002/7251/8282 across all execution and RPC paths (all 6 clients aligned).
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 171: EIP-7928 post-execution BAL index bump (remediated via evm2)

## Summary

**Remediated upstream (re-audited 2026-12-13).** All six execution clients
now assign `block_access_index = len(transactions) + 1` consistently to the
entire post-execution phase — EIP-4895 withdrawals and EIP-7002 / EIP-7251 /
EIP-8282 post-execution system contract calls — including the `n = 0`
empty-block edge case (`0 + 1 = 1`), across block validation, block/payload
building, and RPC BAL generation.

### Normative specification

EIP-7928 §"BlockAccessIndex Assignment" (`vendor/EIPs/EIPS/eip-7928.md:196–203`)
remains unchanged from May 2026 through Last Call:

> `BlockAccessIndex` values MUST be assigned as follows:
>
> - `0` for **pre-execution** system contract calls.
> - `1 ... n` for transactions (in block order).
> - `n + 1` for **post-execution** system contract calls.

EIP-7928 §"Edge Cases (Normative)" (`eip-7928.md:270–271`) and §"State
Transition Function" (`eip-7928.md:352–358`) pin this for both withdrawals
and post-execution system calls:

> - **Pre-execution system contract calls:** All state changes MUST use
>   `block_access_index = 0`.
> - **Post-execution system contract calls:** All state changes MUST use
>   `block_access_index = len(transactions) + 1`.

```python
# Withdrawals and post-execution (block_access_index = len(txs) + 1)
post_index = len(block.transactions) + 1
with collect_state_accesses() as post_accesses:
    for withdrawal in block.withdrawals:
        apply_withdrawal(withdrawal)
    execute_system_contracts_post(block)
track_state_changes(post_accesses, accesses, post_index)
```

Between May and December 2026, **EIP-8282** (*Builder Execution Requests*,
`vendor/EIPs/EIPS/eip-8282.md:39–43, 89–101`, Last Call) added two more
Amsterdam post-execution system contracts — `BUILDER_DEPOSIT_CONTRACT_ADDRESS`
(`0x0000bFF46984e3725691FA540a8C7589300D8282`, request type `0x03`) and
`BUILDER_EXIT_CONTRACT_ADDRESS` (`0x000064D678505ad48F8cCb093BC65613800E8282`,
request type `0x04`) — called by `SYSTEM_ADDRESS` at the end of every
Amsterdam block alongside EIP-7002 and EIP-7251. All four post-execution
request system calls and EIP-4895 withdrawals share `block_access_index = n + 1`.

### Historical May 2026 finding vs 2026-12-13 remediation

- **May 2026 pin (`splits: [reth]`, `mainnet-glamsterdam`):**
  - `geth` (`bal.go:176–177`, `state_processor.go:149`), `besu`
    (`BlockAccessListBuilder.java:169`), `erigon` (`versionmap.go:502–503`),
    `nethermind` (`BlockAccessListManager.cs:783`), and `ethrex`
    (`backends/levm/mod.rs:342`) all explicitly assigned `n + 1` to the
    post-execution phase.
  - `reth` (`v2.1.0-105-g8ebfaff13` / `revm v106-84-gab63aab0`) lacked a
    `bump_bal_index()` call before `apply_post_execution_changes()` in both
    `vendor/reth/crates/evm/evm/src/execute.rs:618` and the
    `eth_blockAccessList` RPC helper at
    `vendor/reth/crates/rpc/rpc-eth-api/src/helpers/bal.rs:58`, causing
    post-exec EIP-7002 / EIP-7251 entries to be tagged with index `n` (or `0`
    when `n = 0`) instead of `n + 1` — a guaranteed 1-vs-5 consensus split on
    every Glamsterdam block with non-empty post-exec state mutations.
- **2026-12-13 re-audit (`remediated: true`, 6-of-6 source-code-aligned):**
  - **reth** (`v2.12.1-116-g633973fb04`) migrated from `revm` to
    `alloy-rs/evm2` (`v1.0.0`). Manual `bump_bal_index()` loops in `reth`'s
    block executor and RPC helper were removed. `evm2`'s
    `EthBlockExecutor::apply_post_execution_changes()`
    (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:315`) now sets
    `bal_index = self.receipts.len() as u64 + 1 + self.bal_index_offset`
    (= `n + 1`, including `n = 0` → `1`) **before** applying EIP-4895
    withdrawals (`post_block_balance_state_changes`) and running EIP-7002 /
    EIP-7251 / EIP-8282 system calls
    (`post_execution_system_call_state_changes`). Every `reth` execution,
    payload-building, parallel BAL validation, and `eth_blockAccessList` RPC
    path delegates directly to `finish_with_block_access_list()` /
    `finish_with_prepared_block_access_list()`.
  - **geth**, **besu**, **erigon**, **ethrex**, and **nethermind** all
    refactored their BAL pipelines between May and December 2026 (adding
    parallel BAL validation and EIP-8282 builder request system calls), and
    direct source review confirms all five continue to assign
    `block_access_index = n + 1` to withdrawals and EIP-7002 / EIP-7251 /
    EIP-8282 across sequential, parallel, block-building, and RPC paths.
  - Because only the updated geth Go probe (27/27 PASS across C1–C3, covering
    EIP-4788, EIP-2935, user txs, EIP-4895, EIP-7002, EIP-7251, and EIP-8282)
    was executed live on the 2026-12-13 pins, `status` is set to
    `source-code-reviewed` pending 6-client runtime differential execution.

## Question

For an Amsterdam (Glamsterdam) block with `n` user transactions (including
`n = 0`) and post-execution operations (EIP-4895 withdrawals and EIP-7002 /
EIP-7251 / EIP-8282 system contract calls):

1. Does `evm2`/`reth`'s BAL builder set `block_access_index = n + 1` before
   recording post-execution withdrawals and system contract reads/writes
   across block validation (serial and parallel), payload building, and the
   `eth_blockAccessList` RPC helper?
2. When `n = 0`, does post-execution receive `block_access_index = 1` rather
   than colliding with pre-execution at `0`?
3. Do all six clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`,
   `nethermind`) agree on `block_access_index = n + 1` for withdrawals and
   all four post-execution request system contracts (EIP-7002, EIP-7251, and
   both EIP-8282 builder contracts), without duplicating or dropping entries
   when multiple post-execution steps touch the same address?

## Hypotheses

- **H1 (other 5 clients — CONFIRMED 2026-05-09 & 2026-12-13).** `geth`,
  `besu`, `erigon`, `nethermind`, and `ethrex` all assign index `n + 1` to
  post-execution withdrawals and EIP-7002 / EIP-7251 / EIP-8282 system calls
  across validation, building, and RPC paths.
- **H2 (`reth`/`revm` missing post-exec bump — CONFIRMED 2026-05-09; REMEDIATED 2026-12-13).**
  On May 2026 pins, `reth` had no `bump_bal_index()` before
  `apply_post_execution_changes()` in `execute.rs:618` or `bal.rs:58`, tagging
  post-exec entries with `n` (or `0` when `n = 0`). Remediated in
  `evm2 v1.0.0` + `reth v2.12.1`: `EthBlockExecutor::apply_post_execution_changes()`
  unconditionally calls `self.set_transaction_block_access_index()`
  (`receipts.len() + 1 = n + 1`) before withdrawals and post-exec system calls.
- **H3 (consensus visibility — CONFIRMED 2026-05-09; CLOSED 2026-12-13).**
  The May 2026 index mismatch caused a consensus-visible `block_access_list_hash`
  split on every Glamsterdam block with post-execution state changes; with all
  6 clients now assigning `n + 1`, the split is closed at the source level.
- **H4 (alternative builder path in `reth` — REFUTED 2026-05-09; SUPERSEDED 2026-12-13).**
  In May 2026, `BlockAssembler` did not fix the missing bump. In December 2026,
  all `reth` paths (`BasicBlockExecutor`, `BasicBlockBuilder`,
  `payload_validator`, parallel `bal::execute_block`, and `helpers/bal.rs`)
  converge on `evm2`'s `EthBlockExecutor::finish_with_block_access_list()`.
- **H5 (commit-time index tagging — CONFIRMED 2026-05-09 & STILL MECHANISM IN `evm2` 2026-12-13).**
  Both legacy `revm` and `evm2` tag committed changes with the `BalContext`'s
  current `bal_index` at commit time; in `evm2`, `set_transaction_block_access_index()`
  guarantees `bal_index == n + 1` throughout `post_block_balance_state_changes`
  and `post_execution_system_call_state_changes`.

## Findings

### Spec

- `vendor/EIPs/EIPS/eip-7928.md:55, 196–203` (§"BlockAccessIndex Assignment"):
  `0` for pre-execution, `1 ... n` for user transactions, `n + 1` for
  post-execution.
- `vendor/EIPs/EIPS/eip-7928.md:193, 270–277` (§"Ordering, Uniqueness and
  Determinism" & §"Edge Cases (Normative)"): post-execution system contract
  calls MUST use `block_access_index = len(transactions) + 1`, and each
  `block_access_index` MUST appear at most once per change list.
- `vendor/EIPs/EIPS/eip-7928.md:352–358, 415, 440`: reference STF uses
  `post_index = len(block.transactions) + 1` jointly for EIP-4895 withdrawals
  and post-execution system contract calls; BAL indices MUST never exceed
  `len(transactions) + 1`.
- `vendor/EIPs/EIPS/eip-8282.md:39–43, 89–101`: adds end-of-block system
  calls to `BUILDER_DEPOSIT_CONTRACT_ADDRESS` (`0x...0D8282`) and
  `BUILDER_EXIT_CONTRACT_ADDRESS` (`0x...0E8282`) from `SYSTEM_ADDRESS`.

### geth

**Spec-aligned (2026-12-13 pin `v1.17.11-40-gd8087aba2`).**

Geth replaced its May 2026 `AddBlockInitMutations` / `AddTransactionMutations`
/ `AddBlockFinalizeMutations` API with `StateDB`-integrated BAL tracking keyed
by an explicit `blockAccessIndex` passed via `SetTxContext`, merged per step
via `ConstructionBlockAccessList.Merge` (`vendor/go-ethereum/core/types/bal/bal.go:158–195`):

- **Sequential block processing** (`vendor/go-ethereum/core/state_processor.go:119–145`):
  - Pre-execution (`PreExecution`, `:174–195`): `ProcessBeaconBlockRoot` (`:418`)
    and `ProcessParentBlockHash` (`:454`) call
    `evm.StateDB.SetTxContext(common.Hash{}, 0, 0)` → index `0`.
  - User transactions (`:122–140`): `statedb.SetTxContext(tx.Hash(), i, uint32(i+1))`
    → indices `1..n`.
  - Post-execution (`:141–145`): calls
    `PostExecution(..., uint32(len(block.Transactions())+1))` → index `n + 1`
    (for `n = 0`, index `1`). Inside `PostExecution` (`:200–253`):
    - `ProcessWithdrawals` (`:211, 256–270`) calls
      `evm.StateDB.SetTxContext(common.Hash{}, 0, blockAccessIndex)` at `:259`
      and merges `Finalise(rules)` into `blockAccessList`.
    - `ProcessWithdrawalQueue` (EIP-7002, `:221, 471–473`),
      `ProcessConsolidationQueue` (EIP-7251, `:225, 477–479`),
      `ProcessBuilderDepositQueue` (EIP-8282, `:232, 483–485`), and
      `ProcessBuilderExitQueue` (EIP-8282, `:235, 489–491`) all delegate to
      `processRequestsSystemCall` (`:506–552`), which sets
      `evm.StateDB.SetTxContext(common.Hash{}, 0, blockAccessIndex)` at `:527`
      and merges via `blockAccessList.Merge(bal)` at `:541`.
  - `StateDB.recordAccessListChanges` (`core/state/statedb.go:877–906`) and
    `stateObject.finalise` (`core/state/state_object.go:281–283`) stamp all
    mutations with `s.blockAccessIndex`.
- **Parallel BAL validation** (`vendor/go-ethereum/core/state_processor_parallel.go:164, 302, 313, 318, 476`):
  sets `postIndex = uint32(len(txs) + 1)` and invokes
  `PostExecution(..., postIndex)`.
- **Block / payload building** (`vendor/go-ethereum/miner/worker.go:186, 227, 235, 574`):
  increments `work.tcount` per committed tx and calls
  `core.PostExecution(..., uint32(work.tcount+1))`.

Verified live on `v1.17.11-40-gd8087aba2` via `probe/check_post_exec_index.go`
(27/27 checks PASS across C1–C3).

### besu

**Spec-aligned (2026-12-13 pin `main-rel-v26.12.0-1-g2e4ba6ee8a`).**

`BlockAccessList.BlockAccessListBuilder`
(`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/block/access/list/BlockAccessList.java:196–208`)
defines explicit factory methods for all three phases:

```java
public static AccessLocationTracker createPreExecutionAccessLocationTracker() {
  return new AccessLocationTracker(0, true);
}

public static AccessLocationTracker createPostExecutionAccessLocationTracker(
    final int numberOfTransactions) {
  return new AccessLocationTracker((long) numberOfTransactions + 1L, true);
}

public static AccessLocationTracker createTransactionAccessLocationTracker(
    final int transactionLocation) {
  return new AccessLocationTracker((long) transactionLocation + 1L, false);
}
```

- **Block validation** (`AbstractBlockProcessor.java:209, 392–480`),
  **block creation** (`AbstractBlockCreator.java:278, 317–366`), and
  **block simulation** (`BlockSimulator.java:315, 364–425`) all construct a
  single `postExecutionAccessLocationTracker` with `transactions.size()`
  (yielding index `n + 1`, including `n = 0` → `1`) and pass it to:
  1. `WithdrawalsProcessor.processWithdrawals(...)` (`WithdrawalsProcessor.java:28–48`),
  2. `RequestProcessorCoordinator.process(...)` (`RequestProcessorCoordinator.java:44–50`)
     → `SystemCallRequestProcessor.process(...)` (`:50–61`) →
     `SystemCallProcessor.process(...)` (`SystemCallProcessor.java:146–209`)
     covering EIP-7002, EIP-7251, and under Amsterdam (`MainnetProtocolSpecs.java:1193–1225`)
     EIP-8282 builder deposit and builder exit contracts,
  3. `BlockRewardProcessor.rewardBeneficiaries(...)`, followed by a final
     `applyAccessLocationTracker(...)`.
- Because `sharedIndex = true`, `AccessLocationTracker.addChangesSinceIndexStart`
  (`AccessLocationTracker.java:126–135, 214–280`) and
  `BlockAccessListBuilder.apply` (`BlockAccessList.java:230–232, 440–448`)
  capture pre-post-exec state in `indexStartAccounts` and replace any earlier
  `n + 1` entry via `removeChangesAt(txIndex)`, preventing duplicate `n + 1`
  entries if a withdrawal recipient is also modified by a system call.
- `eth_getBlockAccessList` (`EthGetBlockAccessList.java:29–31`) serves the
  stored BAL directly from `blockchainQueries`.

### erigon

**Spec-aligned (2026-12-13 pin `v3.8.3-1605-gdc2e58c41e`).**

Erigon computes `blockAccessIndex` directly from the phase's `Version.TxIndex`
at `vendor/erigon/execution/state/versionmap.go:2721–2723`:

```go
func (v Version) blockAccessIndex() uint32 {
    return uint32(v.TxIndex + 1)
}
```

`BlockAccessListBuilder` (`vendor/erigon/execution/state/versionedio.go:2656–2845`)
starts at `next = -1` (pre-exec → `0`), folds user txs `0..n-1` (→ `1..n`),
and folds block-end finalize at `TxIndex = n` (→ `n + 1`, including `n = 0` →
`TxIndex = 0` → `blockAccessIndex = 1`):

- **Parallel/canonical execution** (`vendor/erigon/execution/stagedsync/exec3_parallel.go:3440–3510`):
  `finalTask` is the block-end task with `TxIndex == len(Txs)`
  (`execution/exec/txtask.go:411–412`). `exec3_parallel.go:3453` constructs
  `ts := state.NewWithBlockState(reader, be.blockState).WithTxContext(finalVersion.BlockNum, finalVersion.TxIndex)`
  and passes `ts` to `engine.Finalize(...)` (`:3479–3482`).
- **Post-execution operations** (`vendor/erigon/execution/protocol/rules/merge/merge.go:157–280`):
  `Merge.Finalize` executes EIP-4895 withdrawals (`:184–197`), EIP-7002
  (`DequeueWithdrawalRequests7002`, `:237`), EIP-7251
  (`DequeueConsolidationRequests7251`, `:244`), and under Amsterdam EIP-8282
  (`DequeueBuilderDepositRequests`, `:254`; `DequeueBuilderExitRequests`, `:263`)
  all on that same `TransactionState` at `TxIndex = n`.
- **Block building** (`vendor/erigon/execution/exec/block_assembler.go:371–399`):
  acquires finalize state with `state.AcquireExec(..., len(ba.Txns))` and
  derives `ba.BlockAccessList = ba.balIO.AsBlockAccessList()`.
- **History BAL rederivation / RPC regeneration**
  (`vendor/erigon/execution/bal/rederive.go:115, 126, 138–149`, invoked by
  `rpc/jsonrpc/eth_block.go:519` via `balRegenerator`): runs `runPhase(-1)`
  for init, `runPhase(i)` for each tx, and `AcquireExec(..., len(txns))` for
  `FinalizeBlockExecutionWithHash`.

### evm2

**Historical May 2026 audit (legacy `revm v106-84-gab63aab0` + `reth v2.1.0-105-g8ebfaff13` — CONFIRMED 1-vs-5 SPLIT):**

In May 2026, `vendor/reth/crates/evm/evm/src/execute.rs:600–618` manually
bumped the BAL index inside `BasicBlockExecutor`:

```rust
// Line 600: Bal::new() → block_access_index = 0 (PRE_EXECUTION)
// Line 605: apply_pre_execution_changes() runs at index 0
// Line 608: bump_bal_index() → block_access_index = 1
// Lines 611-616:
for tx in block.transactions_recovered() {
    executor.execute_transaction(tx)?;       // runs at current index
    if has_bal {
        executor.evm_mut().db_mut().bump_bal_index();
    }
}
// Line 618:
let result = executor.apply_post_execution_changes()?;
// Missing bump before apply_post_execution_changes().
```

The identical pattern was duplicated in the RPC helper at
`vendor/reth/crates/rpc/rpc-eth-api/src/helpers/bal.rs:48–59`, so both block
execution and `eth_blockAccessList` attributed post-exec EIP-7002 / EIP-7251
entries to the wrong `block_access_index` instead of `n + 1`.

**2026-12-13 re-audit (`alloy-rs/evm2 v1.0.0` + `reth v2.12.1-116-g633973fb04` — REMEDIATED):**

`reth` replaced `revm` with `alloy-rs/evm2 v1.0.0`, eliminating all manual
`bump_bal_index()` loops from `reth` and moving authoritative index
assignment inside `evm2::block::ethereum::EthBlockExecutor`:

1. **Authoritative index assignment in `evm2`**
   (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs`):
   - `enable_block_access_list_builder()` (`:451–454`): enables `bal_builder`
     and calls `self.evm.state_mut().reset_bal_index()`, setting
     `bal_index = BlockAccessIndex::PRE_EXECUTION` (`0`,
     `evm/bal/bal_context.rs:147–149`).
   - `apply_pre_execution_changes()` (`:460–488`): runs EIP-4788 and EIP-2935
     (`execution.rs:261–308`) via `execute_system_call()` (`:450–480`) →
     `commit_detached_transaction()` (`:217–231`) → `CacheDB::commit`
     (`evm/db/cache.rs:158–161`) → `BalContext::commit` at `bal_index = 0`.
   - User transactions (`execute_transaction_with_commit_condition` `:524–549`,
     `execute_transaction_without_commit` `:551–565`, `commit_transaction`
     `:567–582`): before executing/committing, each calls
     `self.set_transaction_block_access_index()` (`:388–394`):
     ```rust
     #[inline]
     fn set_transaction_block_access_index(&mut self) {
         if self.block_access_list_builder_enabled() {
             let index = self.receipts.len() as u64 + 1 + self.bal_index_offset;
             self.set_block_access_index(BlockAccessIndex::new(index));
         }
     }
     ```
     Since `record_receipt` (`:396–415`) appends to `self.receipts` only on
     commit, committed tx `i` (0-indexed) executes and commits at `i + 1`
     (`1..n`), leaving `self.receipts.len() == n`.
   - **Post-execution** (`finish_with_block_access_list` `:588–599` →
     `apply_post_execution_changes(0)` `:311–369`):
     - **Line 315**: unconditionally invokes
       `self.set_transaction_block_access_index()` **at the start of
       post-execution**, setting `bal_index = n + 1` (for `n = 0`:
       `0 + 1 + 0 = 1`, cleanly distinct from pre-execution index `0`).
     - **Lines 337–348** (`post_block_balance_state_changes` at
       `execution.rs:541–577` → `apply_balance_increments` at `:581–611`):
       aggregates per-address EIP-4895 withdrawals and commits each changed
       account via `evm.overlay_db_mut().account(change)` (`:498`, or
       `account_read` at `:604` for zero-value/unchanged withdrawals) →
       `CacheDB` `StateChangeSink` (`evm/db/cache.rs:302–321`) → `BalContext`
       `StateChangeSink` (`evm/bal/bal_context.rs:344–360`) at
       `bal_index = n + 1`.
     - **Lines 350–357** (`post_execution_system_call_state_changes` at
       `execution.rs:381–448`): with `bal_index` still at `n + 1`, executes
       EIP-7002 (`WITHDRAWAL_REQUEST_ADDRESS`, `:393–400`), EIP-7251
       (`CONSOLIDATION_REQUEST_ADDRESS`, `:406–413`), and under
       `SpecId::AMSTERDAM`, EIP-8282 builder deposits
       (`BUILDER_DEPOSIT_REQUEST_ADDRESS`, `:420–427`) and builder exits
       (`BUILDER_EXIT_REQUEST_ADDRESS`, `:433–440`) via `execute_system_call`
       → `commit_detached_transaction`, recording all reads and writes at
       `bal_index = n + 1`.
     - `State::set_bal_index` (`evm/state/mod.rs:367–369`) and
       `State::overlay_db_mut` (`:295–297`) operate on the identical
       `self.inner.database.bal_context`, and `BalChanges::update_with_key`
       (`evm/bal/changes.rs:258–302`) coalesces same-index (`n + 1`) updates
       without duplicating index `n + 1` or erasing earlier `n + 1` changes.
2. **All `reth` callers now converge on `evm2`'s `finish_with_block_access_list()`**
   (adapted through `reth_evm_ethereum::EthBlockExecutor` at
   `vendor/reth/crates/ethereum/evm/src/executor.rs:216–229`):
   - Serial block executor: `vendor/reth/crates/evm/evm/src/execute.rs:1130–1144`
   - Payload / block builder: `vendor/reth/crates/evm/evm/src/execute.rs:885`
     and `vendor/reth/crates/ethereum/payload/src/lib.rs:220–222, 461–470`
   - Engine payload validator (serial path):
     `vendor/reth/crates/engine/tree/src/tree/payload_validator.rs:1114–1130`
   - Engine payload validator (parallel BAL path):
     `vendor/reth/crates/engine/tree/src/tree/payload_processor/bal/execute.rs:158–197`
     (workers execute speculatively with `bal_builder = None` so
     `set_transaction_block_access_index` does not clobber worker read indices;
     the canonical executor runs pre-exec at `0`, commits worker outputs at
     `1..n`, and calls `finish_with_block_access_list()` at `n + 1`)
   - RPC `eth_blockAccessList` / `eth_blockAccessListRaw`:
     `vendor/reth/crates/rpc/rpc-eth-api/src/helpers/bal.rs:61–71` (the
     previously broken manual loop is gone; it now calls
     `executor.finish_with_prepared_block_access_list()`)
   - RPC `eth_simulateV1`: `vendor/reth/crates/rpc/rpc-eth-api/src/helpers/call.rs:245–247`
   - EEST runner: `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:565, 708`

### ethrex

**Spec-aligned (2026-12-13 pin `v33.0.0-149-g7d85e3fe8`).**

Every execution, validation, payload-building, and simulation path explicitly
sets `bal_index = len(transactions) + 1` before withdrawals and request
system calls:

- **Sequential block execution** (`vendor/ethrex/crates/vm/backends/levm/mod.rs:11970–12167`):
  `db.set_bal_index(0)` (`:11973`) for pre-exec, `u32::try_from(tx_idx + 1)`
  (`:12031–12032`) per tx, and
  `db.set_bal_index(u32::try_from(block.body.transactions.len() + 1).unwrap_or(u32::MAX))`
  (`:12139–12142`) before `Self::process_withdrawals` (`:12155`) and
  `extract_all_requests_levm` (`:12162` → `extract_system_requests_levm` at
  `:19657–19698`, which calls EIP-7002 `:19673`, EIP-7251 `:19677`, and under
  `Fork::Amsterdam` EIP-8282 builder deposit `:19682` and builder exit `:19686`).
- **Parallel BAL validation** (`levm/mod.rs:12271, 12362–12397, 13712–13713`):
  `PRE_BLOCK_BAL_INDEX` (`0`), per-tx `tx_idx + 1`, and
  `withdrawal_bal_idx = n.saturating_add(1)` (`:12362–12366`) for both
  `process_withdrawals` (`:12374`) and `extract_all_requests_levm` (`:12379`).
- **Pipelined execution** (`levm/mod.rs:12518, 12646–12647, 13033–13059`):
  same `0` / `tx_idx + 1` / `len + 1` assignment before `process_withdrawals`
  and `extract_system_requests_levm`.
- **Payload building & t8n** (`vendor/ethrex/crates/blockchain/payload.rs:793, 2643–2667, 2746–2757, 3149`)
  and **simulation** (`vendor/ethrex/crates/blockchain/simulate.rs:804, 832, 938`):
  all set `0`, `tx_index`, and `transactions.len() + 1` before withdrawals
  and request extraction.

### nethermind

**Spec-aligned (2026-12-13 pin `2.4.0-preview-g73e998f1ba`).**

Nethermind refactored BAL lifecycle management into `BlockAccessListManager`
with separate parallel and sequential tx-processor pools:

- **Parallel validation**
  (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockAccessListManager.TxProcessorPool.cs:46–47, 139–141, 173–202, 318–319, 510–523`):
  `Setup` sets `_lastBalIndex = block.Transactions.Length + 1` (`:139–141`).
  `GetPreExecution()` calls `Get(0u)` → index `0`; worker txs rent `1..n`;
  `GetPostExecution()` calls `Get(uint.MaxValue)` →
  `ClampBalIndex(uint.MaxValue) = _lastBalIndex = n + 1` (`:318–319`,
  including `n = 0` → `1`). Re-entrant `Get` returns `_inUse[n + 1]`
  (`:181–182`), so withdrawals and all request system calls share one
  `TracedAccessWorldState` slice at index `n + 1`.
- **Sequential validation**
  (`BlockProcessor.ParallelBlockValidationTransactionsExecutor.cs:81–121` +
  `SequentialTxProcessorWithWorldStateManager` at `TxProcessorPool.cs:424–454`):
  `Setup` initializes index `0` (`:428`); `balManager.NextTransaction()` runs
  unconditionally at `:81` (merging pre-exec `0` and incrementing to `1`) and
  at `:112` after each tx (`i + 1 → i + 2`), leaving the active slice at
  `n + 1` (including `n = 0` → `1`) when `FinalizeBlock` runs.
- **Block production**
  (`BlockProcessor.BlockProductionTransactionsExecutor.cs:77, 344, 381, 402–409, 422`
  + `BlockProcessor.std.cs:29–46`): runs `balManager.NextTransaction()` before
  the tx loop (`0 → 1`), advances once per included tx (`NextTransaction`,
  `AdvanceMergedProductionSlice`, `ApplyProductionSlice`, or
  `RetainProductionSlice(advance: true)`), and rolls back without advancing on
  skipped/failed txs, leaving index at `n + 1`.
- **Post-execution operations** (`BlockProcessor.cs:310–316`,
  `BlockAccessListManager.SystemContracts.cs:72–91`,
  `ExecutionRequestsProcessor.cs:148–186`): `ProcessWithdrawals` (`:72–83`)
  and `ProcessExecutionRequests` (`:85–91`, executing EIP-7002 `:158–163`,
  EIP-7251 `:165–170`, and Amsterdam EIP-8282 builder deposits & exits
  `:173–182`) both execute on `GetPostExecution()`, then
  `PrepareBlockAccessList` (`BlockAccessListManager.StateChanges.cs:41–48`)
  merges `uint.MaxValue` and validates row
  `postExecutionIndex = (uint)(block.Transactions.Length + 1)`.
- `eth_getBlockAccessList` (`Nethermind.JsonRpc/Modules/Eth/EthRpcModule.cs:1525`)
  serves stored BALs from `blockchainBridge`.

## Cross-reference table

| Phase / Surface | Spec (EIP-7928 + EIP-8282) | geth | besu | erigon | evm2 / reth (2026-12-13) | ethrex | nethermind | *Legacy revm/reth (May 2026)* |
|---|---|---|---|---|---|---|---|---|
| Pre-exec calls (EIP-4788, EIP-2935) | index `0` | ✓ | ✓ | ✓ | ✓ (`reset_bal_index`) | ✓ | ✓ | *✓* |
| User tx `i` (0-indexed) | index `i + 1` (`1..n`) | ✓ | ✓ | ✓ | ✓ (`receipts.len() + 1`) | ✓ | ✓ | *✓* |
| Post-exec EIP-4895 withdrawals | index `n + 1` | ✓ | ✓ | ✓ | ✓ (`apply_post_execution_changes`) | ✓ | ✓ | *✗ (`n` / `0`)* |
| Post-exec EIP-7002 / EIP-7251 | index `n + 1` | ✓ | ✓ | ✓ | ✓ (`apply_post_execution_changes`) | ✓ | ✓ | *✗ (`n` / `0`)* |
| Post-exec EIP-8282 (deposit & exit) | index `n + 1` | ✓ | ✓ | ✓ | ✓ (`SpecId::AMSTERDAM`) | ✓ | ✓ | *N/A (pre-EIP-8282)* |
| Empty block (`n = 0`) post-exec | index `1` (≠ `0`) | ✓ | ✓ | ✓ | ✓ (`0 + 1 = 1`) | ✓ | ✓ | *✗ (`0`, collides w/ pre-exec)* |
| Block / payload building | index `n + 1` | ✓ | ✓ | ✓ | ✓ (`BasicBlockBuilder`) | ✓ | ✓ | *✗* |
| RPC `eth_blockAccessList` | index `n + 1` | stored | stored | ✓ (`rederive`) | ✓ (`helpers/bal.rs`) | stored | stored | *✗ (`bal.rs:58`)* |

## Empirical tests

### Candidate fuzzing vectors (F1–F4)

- **F1 — Block with 1 user tx + post-exec EIP-4895 withdrawal + EIP-7002/7251/8282.**
  - *Pre-state:* Amsterdam genesis with canonical EIP-4788, EIP-2935,
    EIP-7002, EIP-7251, and EIP-8282 predeploys, one queued EIP-7002
    withdrawal request (or non-zero slot mutation), and funded sender `S`.
  - *Trigger:* block containing `n = 1` user tx (`S` → `R`, 100 wei) and 1
    EIP-4895 withdrawal (`W`, 100 Gwei).
  - *Expected 6-client outcome (2026-12-13):* all 6 clients emit pre-exec at
    index `0`, tx 0 at index `1`, and withdrawal `W` plus EIP-7002/7251/8282
    mutations at `block_access_index = 2` (`= 1 + 1`), producing identical
    `block_access_list_hash`. (Historical `reth v2.1.0` emitted post-exec at
    index `1`.)
- **F2 — Block with 0 user txs + post-exec withdrawal & EIP-7002/7251/8282 (minimum reproducer).**
  - *Pre-state:* same Amsterdam genesis with queued request / active system
    contracts.
  - *Trigger:* empty-tx block (`n = 0`) with 1 EIP-4895 withdrawal and
    post-exec system calls.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients emit pre-exec at
    index `0` and all post-exec entries at `block_access_index = 1`
    (`= 0 + 1`, distinct from pre-exec). (Historical `reth v2.1.0` left index
    at `0`, colliding with pre-exec.)
- **F3 — Block with pre-exec system calls only (empty queues, no withdrawals).**
  - *Pre-state:* Amsterdam genesis with empty queues.
  - *Trigger:* block with `n = 0`, no withdrawals, empty dequeue queues
    (read-only metadata checks on slots `0..3`).
  - *Expected 6-client outcome:* all 6 clients record pre-exec writes at `0`
    and post-exec system contracts as read-only (`storage_reads` only, no
    write index mismatch).
- **F4 — Sweep `n ∈ {0, 1, 2, 5, 16}` with withdrawals + EIP-7002/7251/8282 + shared-address overlap.**
  - *Pre-state:* Amsterdam genesis where one EIP-4895 withdrawal targets
    `WITHDRAWAL_REQUEST_ADDRESS` (`0x...007002`) alongside queued requests.
  - *Trigger:* blocks with `n ∈ {0, 1, 2, 5, 16}` user txs.
  - *Expected 6-client outcome (2026-12-13):* all 6 clients emit every
    post-exec balance and storage change at `block_access_index = n + 1`,
    with at most one entry at `n + 1` per change list on the overlapping
    system contract address.

### Live geth probe (2026-12-13)

The original May 2026 `items/171/probe/check_post_exec_index.go` failed to
compile on `go-ethereum v1.17.11-40-gd8087aba2` because geth removed
`bal.StateMutations`, `bal.AccountMutations`,
`ConstructionBlockAccessList.AddBlockInitMutations` /
`AddTransactionMutations` / `AddBlockFinalizeMutations`, and
`BlockAccessList.JSONString()`.

`probe/check_post_exec_index.go` was updated to drive geth's real execution
pipeline (`core.PreExecution`, `core.ApplyTransactionWithEVM`, and
`core.PostExecution`, plus `enc.Validate(gasLimit, n)`) on Amsterdam rules,
with stub `SSTORE` contracts deployed at all six Amsterdam system contract
addresses (EIP-4788, EIP-2935, EIP-7002, EIP-7251, EIP-8282 deposit & exit)
plus an EIP-4895 withdrawal:

| Case | Setup | Geth `v1.17.11-40` observed |
|---|---|---|
| C1 (F1) | `n = 1` user tx + pre-exec + withdrawal + EIP-7002/7251/8282 | pre=`0`, tx0=`1`, withdrawal & all 4 post-exec contracts=`2` (`= 1+1`) |
| C2 (F2) | `n = 0` user txs + pre-exec + withdrawal + EIP-7002/7251/8282 | pre=`0`, withdrawal & all 4 post-exec contracts=`1` (`= 0+1`, ≠ `0`) |
| C3 (F4) | `n = 5` user txs + pre-exec + withdrawal + EIP-7002/7251/8282 | pre=`0`, txs=`1..5`, withdrawal & all 4 post-exec contracts=`6` (`= 5+1`) |

Run (2026-12-13):

```text
$ cd vendor/go-ethereum && GOCACHE=/tmp/gocache go run \
    ../../items/171/probe/check_post_exec_index.go

=== C1: n=1 user tx + pre-exec + post-exec (F1) ===
    PASS  EIP-4788 beacon roots slot 0 written at index 0 (got [0])
    PASS  EIP-2935 history storage slot 0 written at index 0 (got [0])
    PASS  tx 0 recipient balanceChange at index 1 (got [1])
    PASS  EIP-4895 withdrawal balanceChange at index 2 (= n+1) (got [2])
    PASS  EIP-7002 withdrawal queue slot 0 written at index 2 (= n+1) (got [2])
    PASS  EIP-7251 consolidation queue slot 0 written at index 2 (= n+1) (got [2])
    PASS  EIP-8282 builder deposit queue slot 0 written at index 2 (= n+1) (got [2])
    PASS  EIP-8282 builder exit queue slot 0 written at index 2 (= n+1) (got [2])

=== C2: n=0 user txs + pre-exec + post-exec (F2 minimum reproducer) ===
    PASS  EIP-4788 beacon roots slot 0 written at index 0 (got [0])
    PASS  EIP-2935 history storage slot 0 written at index 0 (got [0])
    PASS  EIP-4895 withdrawal balanceChange at index 1 (= n+1) (got [1])
    PASS  EIP-7002 withdrawal queue slot 0 written at index 1 (= n+1) (got [1])
    PASS  EIP-7251 consolidation queue slot 0 written at index 1 (= n+1) (got [1])
    PASS  EIP-8282 builder deposit queue slot 0 written at index 1 (= n+1) (got [1])
    PASS  EIP-8282 builder exit queue slot 0 written at index 1 (= n+1) (got [1])

=== C3: n=5 user txs + pre-exec + post-exec (F4 sweep) ===
    PASS  EIP-4788 beacon roots slot 0 written at index 0 (got [0])
    PASS  EIP-2935 history storage slot 0 written at index 0 (got [0])
    PASS  tx 0 recipient balanceChange at index 1 (got [1])
    PASS  tx 1 recipient balanceChange at index 2 (got [2])
    PASS  tx 2 recipient balanceChange at index 3 (got [3])
    PASS  tx 3 recipient balanceChange at index 4 (got [4])
    PASS  tx 4 recipient balanceChange at index 5 (got [5])
    PASS  EIP-4895 withdrawal balanceChange at index 6 (= n+1) (got [6])
    PASS  EIP-7002 withdrawal queue slot 0 written at index 6 (= n+1) (got [6])
    PASS  EIP-7251 consolidation queue slot 0 written at index 6 (= n+1) (got [6])
    PASS  EIP-8282 builder deposit queue slot 0 written at index 6 (= n+1) (got [6])
    PASS  EIP-8282 builder exit queue slot 0 written at index 6 (= n+1) (got [6])

Done. Checks: 27  Failures: 0
```

### Historical empirical anchor (2026-05-09)

On `go-ethereum v1.17.2-116-g73944e329` (bal-devnet-6), the original
`probe/check_post_exec_index.go` drove `bal.ConstructionBlockAccessList`
(`AddBlockInitMutations`, `AddTransactionMutations`,
`AddBlockFinalizeMutations`) directly on C1 (`n = 1`), C2 (`n = 0`), and C3
(`n = 5`) and passed 11/11 checks, witnessing geth's spec-aligned `n + 1`
assignment while legacy `reth v2.1.0` omitted `bump_bal_index()` at
`execute.rs:618` and `bal.rs:58`.

*Note on 2026-12-13 execution status:* Only the single-client geth Go probe
was executed live here; `evm2`/`reth`, `besu`, `erigon`, `ethrex`, and
`nethermind` alignment on the 2026-12-13 pins is established by direct source
inspection, so `status` remains `source-code-reviewed` until 6-client runtime
differential execution of F1–F4 runs on the 2026-12-13 pins.

## Mainnet reachability

Before remediation (on May 2026 `reth v2.1.0` / `revm v106`), Glamsterdam
activation would have triggered a 1-vs-5 `block_access_list_hash` chain split
on **every mainnet block** containing any EIP-4895 consensus withdrawal (every
canonical post-Shanghai block carries up to 16 withdrawals) or any non-empty
EIP-7002 / EIP-7251 dequeue mutation — an unavoidable day-1 `mainnet-glamsterdam`
consensus failure.

Following `reth`'s migration to `alloy-rs/evm2 v1.0.0` (verified on the
2026-12-13 pins), `EthBlockExecutor::apply_post_execution_changes()` sets
`block_access_index = n + 1` across every execution, payload-building, and
RPC path, closing the split ahead of Glamsterdam activation (`remediated: true`).

## Conclusion

**Remediated upstream (`remediated: true`, `status: source-code-reviewed` on 2026-12-13 pins).**

- **Original May 2026 finding (`splits: [reth]`, `mainnet-glamsterdam`):**
  Legacy `reth` (`v2.1.0-105-g8ebfaff13`) omitted `bump_bal_index()` before
  `apply_post_execution_changes()` at `execute.rs:618` and at the
  `eth_blockAccessList` RPC helper `bal.rs:58`, tagging post-exec entries
  with `n` (or `0` when `n = 0`) instead of `n + 1` (1-vs-5 split).
- **2026-12-13 re-audit closure:**
  - **reth / evm2 (`reth v2.12.1-116-g633973fb04`, `evm2 v1.0.0`)**: Replaced
    `revm` with `alloy-rs/evm2`. `EthBlockExecutor::apply_post_execution_changes()`
    (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:315`) now sets
    `block_access_index = self.receipts.len() + 1 = n + 1` before executing
    EIP-4895 withdrawals (`execution.rs:541–611`) and EIP-7002 / EIP-7251 /
    EIP-8282 system contract calls (`execution.rs:381–448`). All `reth`
    execution, payload-building, parallel BAL validation, and
    `eth_blockAccessList` RPC paths delegate to `finish_with_block_access_list()`
    / `finish_with_prepared_block_access_list()`, eliminating both May 2026
    bug sites.
  - **All five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`)**
    are verified spec-aligned on `block_access_index = n + 1` for withdrawals
    and all four post-execution request system contracts (EIP-7002, EIP-7251,
    EIP-8282 deposit & exit), including `n = 0` → `1`, across validation,
    building, and RPC paths.
  - **Empirical status:** The updated geth probe passes 27/27 checks across
    C1–C3 (covering EIP-4788, EIP-2935, user txs, EIP-4895 withdrawals, and
    EIP-7002 / EIP-7251 / EIP-8282). Full 6-client differential execution of
    F1–F4 on the 2026-12-13 pins remains to advance `status` from
    `source-code-reviewed` to `fuzzed` / `final`.
