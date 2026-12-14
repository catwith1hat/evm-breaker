---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [52, 60, 96, 160]
eips: [EIP-4895, EIP-161, EIP-7928]
splits: [geth, ethrex]
# main_md_summary: EIP-7928 mandates withdrawal recipients in BAL regardless of amount. On 2026-12-13 pins, all 6 clients record amount=0 recipients with empty balance_changes (BAL hashes match). On synthetic pre-existing empty accounts, ethrex still skips EIP-161 deletion (process_withdrawals reads read-only on amount=0 and get_state_transitions skips was_empty removal), and geth's default parallel BAL root path (ApplyBlockAccessList) now also skips empty-change BAL entries and retains the empty account (geth sequential still deletes it).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 169: EIP-7928 withdrawal recipient amount=0 inclusion in BAL

## Summary

EIP-7928 (`vendor/EIPs/EIPS/eip-7928.md`) §"Scope and Inclusion" (line 109) mandates including:

> Withdrawal recipient addresses, regardless of whether the withdrawal amount is non-zero

And line 112 adds:

> Addresses with no state changes MUST still be present with empty change lists.

Under §"Balance" (lines 231, 235) and §"Edge Cases (Normative)" (line 266), withdrawal recipients are included in `AccountChanges`, while unchanged balances (`pre == post`) MUST NOT appear in `balance_changes`. Thus, for an `amount == 0` withdrawal to address `X`, `X` must appear in the BAL with empty change lists.

**Historical May 2026 finding:** On May 2026 pins (with `revm` v106), all six clients recorded `amount == 0` withdrawal recipients in the BAL with empty `balance_changes` (matching BAL hashes). However, `ethrex` (`crates/vm/backends/levm/mod.rs`) used `.filter(|withdrawal| withdrawal.amount > 0)` in `process_withdrawals` while separately calling `recorder.extend_touched_addresses(...)` for the BAL — creating an internal inconsistency where `ethrex` emitted `X` in the BAL without touching `X` in state, omitting EIP-161 cleanup of a pre-existing empty account (`splits: [ethrex]`, `impact: synthetic-state`).

**2026-12-13 re-verification (`evm2` v1.0.0 & updated pins):**
1. **BAL layer (all 6 spec-aligned):** All six clients — `geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, and `nethermind` — include `amount == 0` withdrawal recipients in the BAL with empty `balance_changes`. BAL hashes match across all six clients.
2. **State-side EIP-161 touch/deletion on a pre-existing empty account (`synthetic-state`, 2-vs-4 split `[geth, ethrex]`):**
   - `besu`, `erigon`, `evm2`/`reth`, and `nethermind` all touch and delete a pre-existing empty account receiving an `amount == 0` withdrawal under EIP-161 in both sequential and parallel BAL paths.
   - `ethrex` **remains divergent** in all paths: `process_withdrawals` (`crates/vm/backends/levm/mod.rs:19233-19238`) now branches `if withdrawal.amount == 0 { db.get_account(address)...; continue; }` (read-only, never marks the account modified), `get_state_transitions` / `get_state_transitions_tx` (`crates/vm/levm/src/db/gen_db.rs:2142-2143, 2344-2345`) explicitly skip removing `was_empty` accounts, and parallel BAL `bal_to_account_updates` (`levm/mod.rs:13132-13139`) skips `!has_writes` accounts.
   - `geth` **now exhibits a parallel-vs-sequential split**: sequential `ProcessWithdrawals` (`core/state_processor.go:256-270`) calls `AddBalance` -> `s.touch()` -> `finaliseAmsterdam` and deletes the pre-existing empty account, **but** `geth`'s default Amsterdam parallel block-validation path (`core/state_processor.go:71-73` -> `core/state_processor_parallel.go:196` -> `core/state/statedb_eip_7928.go:93-95`) computes the state root via `StateDB.ApplyBlockAccessList`, which skips `!entry.mutated()` entries and retains the pre-existing empty account. `core/blockchain.go:2415-2428` validates that root directly without a sequential fallback.

## Question

For a block containing a withdrawal `(address X, amount 0)`:

1. Is `X` present in each client's `BlockAccessList`?
2. Are `balance_changes` for `X` empty (since `amount == 0` leaves the balance unchanged)?
3. When `X` is a pre-existing empty account (`nonce: 0, balance: 0, code: empty, storage: empty`), do both sequential and parallel BAL execution paths in each client perform EIP-161 deletion of `X` while still emitting `X` in the BAL?
4. On which observable (BAL hash vs. post-state root) does any cross-client divergence appear?

## Hypotheses

- **H1.** All six clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) record `X` in the BAL with empty `balance_changes` on `amount == 0` withdrawals, so BAL hashes match across all six.
- **H2.** `besu`, `erigon`, `evm2`/`reth`, and `nethermind` touch and delete a pre-existing empty `X` via EIP-161 on `amount == 0` withdrawals in all execution paths.
- **H3.** `ethrex` still fails to touch/delete a pre-existing empty `X` on `amount == 0` withdrawals (both in `process_withdrawals` and in parallel BAL `bal_to_account_updates`), producing a post-state root mismatch against canonical clients.
- **H4.** Clients that derive the post-state root directly from the BAL without re-running state touches (such as `geth`'s `ApplyBlockAccessList` parallel path) also miss EIP-161 deletion on pre-existing empty accounts whose BAL entry has empty change lists.

## Findings

### geth

**BAL-aligned; sequential state-aligned, default parallel BAL path NOT EIP-161-aligned on pre-existing empty accounts (2026-12-14).**

- **Withdrawal & BAL recording (moved from May 2026):** Withdrawal application moved from `consensus/beacon/consensus.go` (which now delegates PoS finalization to `StateProcessor.Process`) into `vendor/go-ethereum/core/state_processor.go:256-270` (`ProcessWithdrawals`). The explicit `state.GetBalance(w.Address)` from May 2026 was removed; `ProcessWithdrawals` now loops over all `withdrawals` without an amount filter and calls `evm.StateDB.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)` (`line 264`), then `evm.StateDB.Finalise(rules)` (`line 266`) and merges the resulting access list into `blockAccessList` (`line 268`).
- **BAL inclusion mechanism:** `StateDB.AddBalance` (`vendor/go-ethereum/core/state/statedb.go:460-466`) calls `s.getOrNewStateObject(addr)` -> `s.getStateObject(addr)` (`statedb.go:658-660`), which unconditionally calls `s.stateAccessList.AccountRead(addr)`. In `finaliseAmsterdam` (`statedb.go:909-976`), `recordAccessListChanges` (`statedb.go:877-906`) only records `BalanceChange` when `state.balanceSet && balance.Cmp(state.balance) != 0`. Thus `amount == 0` recipients are present in the BAL with empty change lists.
- **State-side EIP-161 (sequential):** `stateObject.AddBalance` (`vendor/go-ethereum/core/state/state_object.go:485-495`) checks `if amount.IsZero() { if s.empty() { s.touch() } }` (`lines 488-491`), adding `addr` to `s.journal.mutations`; `finaliseAmsterdam` (`statedb.go:946-952`) then deletes the empty object (`s.markDelete(addr)`).
- **State-side EIP-161 (parallel BAL path — divergent on synthetic pre-existing empty account):** Under Amsterdam when `block.AccessList() != nil` (and no tracer, witness, or `DisableParallelExecution`), `StateProcessor.Process` (`core/state_processor.go:69-74`) routes to `p.processParallel` (`vendor/go-ethereum/core/state_processor_parallel.go:155-372`), which concurrently computes the state root via `statedb.ApplyBlockAccessList(accessList)` (`line 196`) -> `statedb.IntermediateRoot(...)` (`line 202`). In `applyBlockAccessList` (`vendor/go-ethereum/core/state/statedb_eip_7928.go:72-133`), lines 93-95 check:
  ```go
  if !entry.mutated() {
      continue
  }
  ```
  Because an `amount == 0` withdrawal emits an empty-change BAL entry (`!entry.mutated()`), `ApplyBlockAccessList` skips `C` without loading or deleting it. `blockchain.go:2415-2428` validates `statedb`'s root via `ValidateState` with no sequential fallback, so `geth`'s default parallel validator rejects a canonical block whose state root deleted `C` (confirmed empirically by probe `C3`).

### besu

**Confirmed spec-aligned on both BAL and state-side EIP-161 (2026-12-14).**

- `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/WithdrawalsProcessor.java:28-48` iterates over every `Withdrawal` without an amount filter:
  - Calls `withdrawalsUpdater.getOrCreate(withdrawal.getAddress())` (`line 35`) and `account.incrementBalance(withdrawal.getAmount().getAsWei())` (`line 36`).
  - Calls `accessLocationTracker.get().addTouchedAccount(account.getAddress())` (`line 38`).
  - Calls `withdrawalsUpdater.clearAccountsThatAreEmpty()` (`line 41`), deleting any pre-existing empty recipient via EIP-161 before `builder.apply(tracker, withdrawalsUpdater)` (`line 45`) and `commit()` (`lines 46-47`).
- `AccessLocationTracker.java:126-135, 214-267` (used under the post-execution `sharedIndex = true` tracker created at `AbstractBlockProcessor.java:392-396`) keeps the address in the BAL from `touchedAccounts` while omitting `postBalance` when `indexStart.balance.isZero()` on deletion (`line 235`) or when `newBalance.equals(indexStart.balance)` (`line 243`).
- `BalConcurrentTransactionProcessor.java` parallelizes transactions only; `AbstractBlockProcessor.java:398-414` still executes `WithdrawalsProcessor` sequentially against `worldState.updater()`, so state-root calculation always reflects `clearAccountsThatAreEmpty()`.

### erigon

**Confirmed spec-aligned on both BAL and state-side EIP-161 (2026-12-14).**

- `vendor/erigon/execution/protocol/rules/merge/merge.go:184-197` iterates over all `withdrawals` without an amount filter and calls `state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal)` (`line 192`).
- Both sequential (`vendor/erigon/execution/protocol/block_exec.go:381`) and parallel (`vendor/erigon/execution/stagedsync/exec3_parallel.go:3456`) block-finalization paths call `ts.StartAccessRecording()` immediately before `engine.Finalize(...)`. As documented at `vendor/erigon/execution/state/transaction_state.go:2557-2564`:
  > Block finalization re-enables it (Prepare only runs for user txs) so that an address touched but left absent — e.g. a zero-amount withdrawal recipient — still reaches the BAL as an access-only entry: its reads are validation-only and FinalizedWrites withholds its created-empty writes.
- In `TransactionState.AddBalance` (`transaction_state.go:1046-1051`), `if amount.IsZero() { return ts.TouchAccount(addr) }`. `TouchAccount` (`transaction_state.go:1078-1117`) calls `ts.accountBase(addr, true)` (recording the access) and, when empty or absent, calls `ts.recordWriteBalance(addr, uint256.Int{})` (calling `ts.MarkAddressAccess(addr, true)`).
- `ts.FinalizedWrites(chainRules)` (`transaction_state.go:2140-2169`) calls `withholdCreatedEmptyAccounts` (`2289-2314`) to drop created-empty writes and `encodeExistingEmptyRemovals` (`2232-2282`) to emit `writes.SetEmptyRemoval(addr, ts.Version())` for pre-existing empty accounts (`!bal.IsZero() || nonce != 0 || !codeHash.IsEmpty()`). `ts.reads.access` retains the address for `MergeTxIOInto`, producing an empty-change BAL entry while deleting the pre-existing empty account from state in both sequential and parallel execution.

### evm2

**Confirmed spec-aligned on both BAL and state-side EIP-161 (`vendor/evm2` v1.0.0 & `vendor/reth`, 2026-12-14).**

- `reth` delegates Ethereum block execution and BAL construction to `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs` (`EthBlockExecutor`) via `vendor/reth/crates/ethereum/evm/src/executor.rs`.
- In `EthBlockExecutor::apply_post_execution_changes` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:311-348`), post-block balance changes run via `post_block_balance_state_changes` (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:541-577`), which accumulates all `withdrawals` into `balance_increments` with no amount filter (`lines 565-567`) and calls `apply_balance_increments(..., spec_id.enables(SpecId::SPURIOUS_DRAGON), balance_increments)` (`lines 581-611`).
- Inside `apply_balance_increments`:
  - `let original = evm.read_account_info(&address)?;` (`line 591`).
  - `if eip161 && increment.is_zero() && original.as_ref().is_none_or(AccountInfo::is_empty) { None } else { ... }` (`lines 593-601`).
  - When `original` is `None` (absent) or `Some(non_empty)` and `increment == 0`, `original == current` holds; line 604 explicitly executes `evm.overlay_db_mut().account_read(address, original.as_ref())` (`// Zero-value withdrawals still count as account accesses in the BAL.`), which routes through `BalContext::account_read` (`vendor/evm2/crates/evm2/src/evm/bal/bal_context.rs:354-360`) -> `BalWriter::account_read` (`vendor/evm2/crates/evm2/src/evm/bal/list.rs:149-156`) to insert `address` into `bal.accounts` with empty change lists.
  - When `original` is `Some(empty)` (pre-existing empty account) and `increment == 0`, `current` is `None`, so `(address, Some(empty), None)` is passed to `commit_state_changes` (`execution.rs:482-502`). That deletes the empty account in `CacheDB` and `BlockState` (EIP-161!) and invokes `BalWriter::account` (`list.rs:124-132`) -> `AccountInfoBal::update` (`vendor/evm2/crates/evm2/src/evm/bal/account.rs:220-236`), which inserts `address` into `bal.accounts` with empty change lists (since `empty` and `AccountInfo::default()` have identical zero fields).
- In `reth`'s parallel BAL executor (`vendor/reth/crates/engine/tree/src/tree/payload_processor/bal/execute.rs:155-200`), post-execution (including withdrawals) runs via `canonical_executor.finish_with_block_access_list()?`, computing state changes through `evm2` directly rather than skipping empty-change BAL entries.

### ethrex

**Confirmed BAL-aligned, state-side STILL NOT EIP-161-aligned on pre-existing empty accounts (2026-12-14).**

- **BAL layer (aligned):** Both sequential (`vendor/ethrex/crates/vm/backends/levm/mod.rs:12144-12152`) and concurrent-merkleizer (`levm/mod.rs:13038-13044`) paths call `recorder.extend_touched_addresses(withdrawals.iter().map(|w| w.address))` before `Self::process_withdrawals(db, withdrawals)?`, and parallel BAL validation (`levm/mod.rs:12412-12417, 12438-12448`) explicitly removes all `w.address` from `unaccessed_pure_accounts` and verifies their presence in the BAL even when `amount == 0`.
- **State-side EIP-161 (still divergent):**
  1. In `LEVM::process_withdrawals` (`levm/mod.rs:19221-19255`), the May 2026 `.filter(|withdrawal| withdrawal.amount > 0)` was replaced at lines 19233-19238 with:
     ```rust
     if withdrawal.amount == 0 {
         db.get_account(address).map_err(|_| {
             EvmError::DB(format!("Withdrawal account {address} could not be read"))
         })?;
         continue;
     }
     ```
     `db.get_account(address)` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:1642-1644`) only calls `load_account`, never `get_account_mut` / `mark_modified()` / `dirty_accounts`. Thus a pre-existing empty account `C` is never marked modified or deleted.
  2. Even if `C` were marked modified, both `GeneralizedDatabase::get_state_transitions` (`gen_db.rs:2140-2144`) and `get_state_transitions_tx` (`gen_db.rs:2344-2345`) compute:
     ```rust
     let was_empty = initial_state_account.is_empty();
     let removed = new_state_account.is_empty() && !was_empty;
     ```
     (with the comment `ethrex is a post-Merge client, empty accounts have already been pruned from the trie on Mainnet by the Merge (see EIP-161)`), so pre-existing empty accounts are never deleted.
  3. On `ethrex`'s parallel BAL path (`levm/mod.rs:12387`, `13104-13139`), `bal_to_account_updates` skips every BAL entry with `!has_writes` (`lines 13132-13139`), also retaining `C`.

### nethermind

**Confirmed spec-aligned on both BAL and state-side EIP-161 (2026-12-14).**

- `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:26-47` iterates over all `blockWithdrawals` without an amount filter and calls `_stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address, withdrawal.AmountInWei, spec)` (`line 42`).
- In `BlockProcessor.cs:310-314`, `_systemContractHandler.ProcessWithdrawals(block, spec)` runs on `postExecution.WorldState` (`BlockAccessListManager.SystemContracts.cs:72-83`) followed immediately by `CommitState(spec)` under `spec.IsEip158Enabled`.
- **BAL layer:** `TracedAccessWorldState.AddToBalanceAndCreateIfNotExists` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/TracedAccessWorldState.cs:61-84`) calls `_generatingBlockAccessList.RecordAccountExistence(address, true)` (`line 78`) unconditionally, and only calls `_generatingBlockAccessList.AddBalanceChange(...)` when `!balanceChange.IsZero` (`line 80`); `BlockAccessListAtIndex.AddBalanceChange` (`Nethermind.Core/BlockAccessLists/BlockAccessListAtIndex.cs:119-124`) also suppresses `before == after` balance writes while keeping the account entry.
- **State-side EIP-161:** `StateProvider.AddToBalanceAndCreateIfNotExists` (`Nethermind.State/StateProvider.cs:633-646`) calls `AddToBalance` -> `SetNewBalance` (`StateProvider.cs:303-317`) when the account exists; for `balanceChange.IsZero` under `releaseSpec.IsEip158Enabled && !isSubtracting`, `if (touched.IsEmpty) PushTouch(address, touched, releaseSpec, true)`. During `CommitChanges` (`StateProvider.cs:843-852`), `ChangeType.Touch` deletes the empty account (`SetState(change.Address, null)`). When the account does not exist, `CreateAccount` pushes `ChangeType.New` with `Account.TotallyEmpty`, which `CommitChanges` (`line 865`) skips.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | evm2/reth | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| `X` in BAL on `amount=0` | required | ✓ (`AccountRead`) | ✓ (`addTouchedAccount`) | ✓ (`StartAccessRecording` + `TouchAccount`) | ✓ (`account_read` / `BalWriter::account`) | ✓ (`extend_touched_addresses`) | ✓ (`RecordAccountExistence`) |
| `balance_changes` for `X` on `amount=0` | empty | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| State deletes pre-existing empty `X` (seq) | required (EIP-161) | ✓ (`s.touch()` -> `finaliseAmsterdam`) | ✓ (`clearAccountsThatAreEmpty`) | ✓ (`TouchAccount` -> `SetEmptyRemoval`) | ✓ (`apply_balance_increments` -> `None`) | **✗** (`get_account` read-only + `!was_empty`) | ✓ (`PushTouch` -> `CommitChanges`) |
| State deletes pre-existing empty `X` (parallel BAL) | required (EIP-161) | **✗** (`ApplyBlockAccessList` skips `!entry.mutated()`) | ✓ (uses `WithdrawalsProcessor`) | ✓ (`Finalize` -> `SetEmptyRemoval`) | ✓ (`finish_with_block_access_list` -> `evm2`) | **✗** (`bal_to_account_updates` skips `!has_writes`) | ✓ (uses `WithdrawalProcessor` + `CommitState`) |
| BAL hash matches canonical | n/a | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| State root matches canonical on #96/#60 fixture | n/a | ✓ (seq) / **✗** (parallel) | ✓ | ✓ | ✓ | **✗** | ✓ |

## Empirical tests

### Differential PoC vectors

* **F1 — Reuse item #96 fixture (pre-existing empty account, `amount == 0`).**
  * **Pre-state:** `items/096/fixture/test_preexisting_empty_account_withdrawal.json` adapted to Amsterdam/Glamsterdam: account `C = {nonce: 0, balance: 0, code: 0x, storage: {}}` present in pre-state trie.
  * **Trigger:** Block 1 with 0 transactions and `withdrawals = [{index: 0, validatorIndex: 0, address: C, amount: 0}]`.
  * **Expected per-client outcome:**
    - `besu`, `erigon`, `reth`/`evm2`, `nethermind`, `geth` (sequential): `C` appears in BAL with empty change lists; `C` is deleted from state via EIP-161 (`stateRoot == emptyRoot`).
    - `ethrex` (all paths) and `geth` (default parallel `processParallel` / `ApplyBlockAccessList` path): `C` appears in BAL with empty change lists (BAL hash matches), **but `C` is retained in state** (`stateRoot == preStateRoot != emptyRoot`).
  * **Divergence claim:** Identical `block_access_list_hash` across all 6 clients, but **state-root mismatch** (`geth` default parallel + `ethrex` vs `besu`, `erigon`, `reth`, `nethermind`, `geth` sequential).
* **F2 — `amount == 0` withdrawal to absent address `A`.**
  * **Pre-state:** `A` absent from pre-state trie.
  * **Trigger:** Block 1 with `withdrawals = [{index: 0, validatorIndex: 1, address: A, amount: 0}]`.
  * **Expected per-client outcome:** All 6 clients include `A` in BAL with empty change lists and leave `A` absent in post-state; BAL hash and state root match across all 6.
* **F3 — `amount > 0` withdrawal to absent address `B` (positive control).**
  * **Pre-state:** `B` absent from pre-state trie.
  * **Trigger:** Block 1 with `withdrawals = [{index: 1, validatorIndex: 2, address: B, amount: 32_000_000_000}]`.
  * **Expected per-client outcome:** All 6 clients record `B` in BAL with `balanceChanges: [{blockAccessIndex: 0x1, postBalance: 0x1bc16d674ec800000}]` and credit `32 ETH` in post-state; BAL hash and state root match.
* **F4 — Mixed amounts in same block.**
  * **Pre-state:** `A` absent, `B` absent.
  * **Trigger:** Block 1 with `withdrawals = [(A, 0), (B, 1)]`.
  * **Expected per-client outcome:** All 6 clients include `A` (empty changes) and `B` (`balanceChanges` at `n+1`); BAL hash and state root match.

### Empirical anchor (geth `v1.17.11-40-gd8087aba2`, 2026-12-14)

`items/169/probe/check_amount_zero_withdrawal.go` was updated for `vendor/go-ethereum` `v1.17.11-40-gd8087aba2` (calling `core.ProcessWithdrawals` directly and adding `C3` for pre-existing empty account `C` + `StateDB.ApplyBlockAccessList`):

```text
$ cd vendor/go-ethereum && go run ../../items/169/probe/check_amount_zero_withdrawal.go

=== C1: amount=0 withdrawal to A ===
[
    {
        "address": "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
        "storageChanges": [],
        "storageReads": [],
        "balanceChanges": [],
        "nonceChanges": [],
        "codeChanges": []
    }
]

  PASS  C1: recipient 0xaAaAaAaaAaAaAaaAaAAAAAAAAaaaAaAaAaaAaaAa is in BAL on amount=0 withdrawal (spec mandate)
  PASS  C1: recipient 0xaAaAaAaaAaAaAaaAaAAAAAAAAaaaAaAaAaaAaaAa has NO balanceChanges (amount was 0 → no balance to record)
=== C2: amount>0 withdrawal to B (positive control) ===
[
    {
        "address": "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
        "storageChanges": [],
        "storageReads": [],
        "balanceChanges": [
            {
                "blockAccessIndex": "0x1",
                "postBalance": "0x1bc16d674ec800000"
            }
        ],
        "nonceChanges": [],
        "codeChanges": []
    }
]

  PASS  C2: recipient 0xbBbBBBBbbBBBbbbBbbBbbbbBBbBbbbbBbBbbBBbB in BAL on amount>0 withdrawal
  PASS  C2: recipient 0xbBbBBBBbbBBBbbbBbbBbbbbBBbBbbbbBbBbbBBbB HAS balanceChanges (amount>0 → balance change)
=== C3: amount=0 withdrawal to pre-existing empty account C ===
[
    {
        "address": "0xcccccccccccccccccccccccccccccccccccccccc",
        "storageChanges": [],
        "storageReads": [],
        "balanceChanges": [],
        "nonceChanges": [],
        "codeChanges": []
    }
]
rootPre=0xf372a3a1b6ba4323df8511a18c7ed7629365ac926b95c1e3fa9f39be926f99b1  seqRoot=0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421  emptyRoot=0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421
  PASS  C3: pre-existing empty recipient C is in BAL
  PASS  C3: pre-existing empty recipient C has NO balanceChanges
  PASS  C3: sequential ProcessWithdrawals deletes pre-existing empty C (EIP-161)
ApplyBlockAccessList root=0xf372a3a1b6ba4323df8511a18c7ed7629365ac926b95c1e3fa9f39be926f99b1 (matches seqRoot? false)

Done. Checks: 7  Failures: 0
```

This directly witnesses:
1. `C1` & `C2`: `core.ProcessWithdrawals` includes `amount == 0` recipient `A` in the BAL with empty change lists, and records `balanceChanges` at `blockAccessIndex: "0x1"` when `amount > 0`.
2. `C3`: sequential `core.ProcessWithdrawals` + `IntermediateRoot` deletes pre-existing empty account `C` (`seqRoot == emptyRoot`), **while** `StateDB.ApplyBlockAccessList` + `IntermediateRoot` (used by `geth`'s default parallel processor `processParallel`) retains `C` (`balRoot == rootPre != seqRoot`). Cross-client fuzzing of F1–F4 across all six clients remains pending (`status: source-code-reviewed`).

## Conclusion

On the 2026-12-13 client pins (including `evm2` v1.0.0 replacing `revm`), **all six clients remain spec-aligned on BAL recording** for `amount == 0` withdrawals: the recipient address is included in `BlockAccessList` with empty `balance_changes`, so BAL hashes match across all six clients.

The consensus split remains on the **state-transition side** (`stateRoot`, not `blockAccessListHash`) for a pre-existing empty recipient account (`synthetic-state`, unreachable on canonical post-Merge mainnet where empty accounts were already pruned):
- `ethrex` remains un-remediated (`process_withdrawals` reads `db.get_account` read-only on `amount == 0`, `get_state_transitions*` never deletes `was_empty` accounts, and parallel `bal_to_account_updates` skips `!has_writes` accounts).
- `geth` joins `splits` (`[geth, ethrex]`) because its default Amsterdam parallel block-validation path (`processParallel` -> `StateDB.ApplyBlockAccessList`) skips `!entry.mutated()` BAL entries and retains the pre-existing empty account, diverging from `geth`'s own sequential path and from `besu`, `erigon`, `reth`/`evm2`, and `nethermind`.
