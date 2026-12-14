---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [52, 88, 95]
eips: [EIP-161, EIP-4895]
splits: [ethrex]
# main_md_summary: ethrex skips mutable touch on zero-amount withdrawal (and guards EIP-161 deletion with !was_empty); pre-existing empty account not deleted
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 96: Withdrawal to CREATE2'd address in same block (S8.6)

## Summary

EIP-4895 (`vendor/EIPs/EIPS/eip-4895.md`) credits validator-controlled balances to beacon-withdrawal addresses after all user-level transactions commit:

> "The `withdrawals` in an execution payload are processed **after** any user-level transactions are applied. For each `withdrawal` in the list of `execution_payload.withdrawals`, the implementation increases the balance of the `address` specified by the `amount` given. ... This balance change is unconditional and **MUST** not fail."

The S8.6 surface composes EIP-4895 with EIP-161 (empty-account clearing) and CREATE2 same-block address collision:

- Tx 1 `CREATE2`s contract `C` with code, balance `B`, nonce `1`.
- Block `N`'s withdrawals list credits address `C` with amount `W` gwei.
- Per spec: `C` receives `W * 1e9` wei after all txs commit, yielding `C.balance = B + W*1e9`.

**Mainline non-zero withdrawal is convergent.** Across all six clients on both the May 2026 pins and the 2026-12-13 pins (including `reth`'s migration from `revm` to `alloy-rs/evm2` v1.0.0), withdrawals execute post-tx, convert gwei to wei (`W * 1_000_000_000`) without overflow, auto-create absent recipients, and accumulate balances on `CREATE2`-deployed contracts.

**Zero-amount withdrawal to pre-existing empty account still diverges (5-vs-1, `splits: [ethrex]`).**

- **May 2026 finding (confirmed by fixture `items/096/fixture/test_preexisting_empty_account_withdrawal.json`):** `geth`, `erigon`, `besu`, `nethermind`, and `revme` all passed — touching the pre-existing empty account `A = {nonce:0, balance:0, code:0x}` via `AddBalance(A, 0)`-style paths so EIP-161/EIP-158 cleanup deletes `A` from the state trie at commit. `ethrex` failed with `StateRootMismatch` because `LEVM::process_withdrawals` (`crates/vm/backends/levm/mod.rs:2109`) used `.filter(|withdrawal| withdrawal.amount > 0)`, skipping `A` entirely so `A` remained in the trie.
- **2026-12-13 re-verification:** The divergence remains **active** in `ethrex`'s `LEVM` backend (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19221-19255`). While `ethrex` replaced `.filter(|withdrawal| withdrawal.amount > 0)` with an explicit `if withdrawal.amount == 0` branch that calls `db.get_account(address)?` (for stateless witness proof inclusion) and `continue`s, it still skips `db.get_account_mut(address)`. `db.get_account` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:1642-1644`) loads the account read-only (`mark_dirty = false`), so `get_state_transitions` (`gen_db.rs:2035-2038`) and `get_state_transitions_tx` (`gen_db.rs:2192-2197`) skip it as unmodified. Furthermore, even if `get_account_mut` were called, both `get_state_transitions` (`gen_db.rs:2142-2143`) and `get_state_transitions_tx` (`gen_db.rs:2344-2345`) still guard EIP-161 deletion with `let removed = new_state_account.is_empty() && !was_empty;` (the same defect class as item #52), and the BAL-derived update path `bal_to_account_updates` (`levm/mod.rs:13137-13139`) skips read-only accounts.
- All other five clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`) delete pre-existing empty accounts on zero-amount withdrawals on the 2026-12-13 pins. Notably, `evm2` (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:593-608`) explicitly deletes pre-existing empty accounts on zero balance increments when `eip161` is active, and `reth` carries a dedicated regression test `zero_withdrawals_apply_eip161_state_clearing` (`vendor/reth/crates/ethereum/evm/src/execution.rs:310-356`).

**Reachability:** Pre-existing empty accounts cannot exist on mainnet under EIP-161 (active since Spurious Dragon). They can only arise on custom chains without EIP-161 or in synthetic state-test fixtures with crafted pre-state. Hence `impact: synthetic-state`.

## Question

For the EIP-4895 withdrawal-to-CREATE2'd-address and zero-amount-withdrawal composition under Prague/Osaka/Amsterdam rules, do all six clients agree on:

1. Order: withdrawals applied AFTER all txs commit, so CREATE2 contracts are visible?
2. gwei -> wei conversion: `amount_gwei * 1_000_000_000` with no overflow at `u256` / `u128` / `BigInt` boundaries?
3. CREATE2 contract receives credit: `final_balance = pre_withdrawal_balance + W*1e9`?
4. Fresh-address auto-creation: withdrawal to non-existent address creates an account with `(balance = W, nonce = 0, code = empty)`?
5. EIP-161 not applied to `W > 0` withdrawal-created accounts (since `balance > 0` -> not empty)?
6. Zero-amount withdrawal handling: does each client touch the destination account (suppressing persistence if fresh-absent, and triggering EIP-161 deletion if pre-existing-empty)?
7. Atomicity: no interleaving between tx execution and withdrawal application?

## Hypotheses

- **H1 (order).** All six clients process withdrawals AFTER all transactions of the block have been committed.
- **H2 (gwei -> wei conversion).** All six convert `amount_gwei * 1_000_000_000` correctly with no overflow.
- **H3 (CREATE2'd receives credit).** Withdrawal to a CREATE2'd address correctly accumulates balance.
- **H4 (fresh-address auto-creation).** Withdrawal to a non-existent address creates a new account with `(balance = W, nonce = 0, code = empty)`.
- **H5 (EIP-161 not applied to W>0 created accounts).** For `W > 0`, the new account has `balance > 0` and is not empty.
- **H6 (zero-amount withdrawal handling).** Each client either touches the destination account (triggering EIP-161 deletion on pre-existing empty accounts) or skips mutation/deletion.
- **H7 (atomicity).** The CREATE2 contract's state is fully committed before withdrawal application.

## Findings

H1, H2, H3, H4, H5, and H7 are satisfied across all six clients on the 2026-12-13 pins. **H6 exposes a persistent 5-vs-1 divergence on the pre-existing empty account case (`splits: [ethrex]`).**

### geth

In the May 2026 pin, `geth` applied withdrawals in `vendor/go-ethereum/consensus/beacon/consensus.go:344-358` (`Beacon.Finalize`). On the 2026-12-13 pin (`v1.17.11-40-gd8087aba2`), withdrawal processing was moved into `vendor/go-ethereum/core/state_processor.go`:

- `StateProcessor.Process` (`vendor/go-ethereum/core/state_processor.go:122-145`) executes and commits every transaction in `block.Transactions()`, then calls `PostExecution(...)` (`state_processor.go:200-253`). ✓ H1, H7.
- `PostExecution` calls `ProcessWithdrawals(withdrawals, evm, blockAccessIndex, blockAccessList)` when `rules.IsShanghai` (`state_processor.go:210-212`), before Prague/Amsterdam/Bogota request system calls.
- `ProcessWithdrawals` (`state_processor.go:256-270`) runs `evm.StateDB.Prepare(...)`, loops `for _, w := range withdrawals`, converts `amount := new(uint256.Int).SetUint64(w.Amount); amount = amount.Mul(amount, uint256.NewInt(params.GWei))` ✓ H2, calls `evm.StateDB.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)`, and then calls `evm.StateDB.Finalise(rules)` (`state_processor.go:266`).
- `StateDB.AddBalance` (`vendor/go-ethereum/core/state/statedb.go:460-466`) calls `s.getOrNewStateObject(addr)` (creating the account if absent ✓ H4) and `stateObject.AddBalance(amount)` (`vendor/go-ethereum/core/state/state_object.go:485-495`):
  ```go
  if amount.IsZero() {
      if s.empty() {
          s.touch()
      }
      return *(s.Balance())
  }
  return s.SetBalance(new(uint256.Int).Add(s.Balance(), amount))
  ```
- For `W = 0` on either a fresh or pre-existing empty account, `s.empty()` (`state_object.go:90-92`) is true, so `s.touch()` (`state_object.go:124-126`) adds `s.address` to `s.journal.mutations`. Then `StateDB.Finalise(rules)` (`statedb.go:831-875`, or `finaliseAmsterdam` at `statedb.go:909-960`) sees `rules.IsEIP158 && obj.empty()`, removes `obj` from `s.stateObjects`, and calls `s.markDelete(addr)`. Thus fresh-address zero withdrawals leave no account and pre-existing empty accounts are deleted from the trie. ✓ H6.

### besu

On the 2026-12-13 pin (`main-rel-v26.12.0-1-g2e4ba6ee8a`), `besu` preserves the same withdrawal pipeline:

- `AbstractBlockProcessor` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:398-414`) invokes `maybeWithdrawalsProcessor.get().processWithdrawals(...)` after the transaction loop and before EIP-7685 `requestProcessor`. ✓ H1, H7.
- `WithdrawalsProcessor.processWithdrawals` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/WithdrawalsProcessor.java:28-48`) creates a nested `withdrawalsUpdater = blockUpdater.updater()`, iterates `withdrawals`, calls `withdrawalsUpdater.getOrCreate(withdrawal.getAddress())` ✓ H4, increments balance by `withdrawal.getAmount().getAsWei()` (`GWei`, `Withdrawal.java:39`) ✓ H2, H3, records BAL access if present, and calls `withdrawalsUpdater.clearAccountsThatAreEmpty()` at line 41 before committing `withdrawalsUpdater` and `blockUpdater`.
- `WorldUpdater.clearAccountsThatAreEmpty()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:150-153`) filters `getTouchedAccounts()` by `Account::isEmpty` and calls `deleteAccount(a.getAddress())`. Both fresh-address and pre-existing empty accounts touched by a `W = 0` withdrawal are deleted. ✓ H6.

### erigon

On the 2026-12-13 pin (`v3.8.3-1605-gdc2e58c41e`), `erigon` processes withdrawals in `vendor/erigon/execution/protocol/rules/merge/merge.go:184-197` (inside `Merge.Finalize`), after transaction execution and before Prague/Amsterdam request system calls:

- For non-AuRa chains (`merge.go:190-195`):
  ```go
  for _, w := range withdrawals {
      amountInWei := new(uint256.Int).Mul(uint256.NewInt(uint64(w.Amount)), uint256.NewInt(common.GWei))
      if err := state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal); err != nil {
          return nil, fmt.Errorf("crediting withdrawal %d to %x: %w", w.Index, w.Address, err)
      }
  }
  ```
  ✓ H1, H2, H3, H7.
- `IntraBlockState` was refactored to `TransactionState` (`vendor/erigon/execution/state/transaction_state.go:1046-1117`). When `amount.IsZero()`, `AddBalance` calls `ts.TouchAccount(addr)` (`transaction_state.go:1049-1051`). `TouchAccount` (`transaction_state.go:1078-1117`) checks `emptyFromFields` for existing accounts or calls `ts.create(addr, false)` for absent accounts ✓ H4, then writes `uint256.Int{}` and appends `ts.journal.touchAccount(addr, !had, prev)`.
- At finalization, `TransactionState.FinalizedWrites(chainRules)` (`transaction_state.go:2140-2169`) calls `withholdCreatedEmptyAccounts` (`transaction_state.go:2289-2314`) for absent-created empties and `encodeExistingEmptyRemovals` (`transaction_state.go:2232-2282`) for pre-existing empties where `EIP161EmptyRemoval` (`transaction_state.go:2122-2124`) is enabled, emitting `writes.SetEmptyRemoval(addr, ts.Version())` so pre-existing empty accounts are removed. ✓ H6.

### evm2

In May 2026, `reth` (`v2.2.0-26-ga60c3ee340`) used `bluealloy/revm` (`bd898624`) and `revme` passed both fixtures. On the 2026-12-13 pins, `reth` (`v2.12.1-116-g633973fb04`) replaced `revm` with `alloy-rs/evm2` (`v1.0.0`):

- `reth`'s `EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:55-104`) delegates block execution directly to `evm2::block::ethereum::EthBlockExecutor` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs`).
- Post-transaction finalization in `EthBlockExecutor::apply_post_execution_changes` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:311-369`) computes `block_requests_from_receipts`, calls `post_block_balance_state_changes` for rewards and withdrawals (gated on `SpecId::SHANGHAI`), and then runs `post_execution_system_call_state_changes`. ✓ H1, H7.
- `post_block_balance_state_changes` (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:541-577`) aggregates per-address increments via `withdrawal.amount_wei()` ✓ H2, H3, and invokes `apply_balance_increments` (`execution.rs:581-611`) with `eip161 = spec_id.enables(SpecId::SPURIOUS_DRAGON)`:
  ```rust
  let original = evm.read_account_info(&address).map_err(map_database_error)?;
  let current =
      if eip161 && increment.is_zero() && original.as_ref().is_none_or(AccountInfo::is_empty)
      {
          // The increment only touches the account, which EIP-161 removes when empty.
          None
      } else {
          let mut current = original.clone().unwrap_or_else(AccountInfo::empty);
          current.balance = current.balance.saturating_add(increment);
          Some(current)
      };
  if original == current {
      // Zero-value withdrawals still count as account accesses in the BAL.
      let Ok(()) = evm.overlay_db_mut().account_read(address, original.as_ref());
      continue;
  }
  changes.push((address, original, current));
  ```
- For `W > 0` on a fresh address (`original == None`), `current` becomes `Some(AccountInfo::empty()` with `balance = W * 1e9)`. ✓ H4, H5.
- For `W = 0` on a fresh address (`original == None`), `current == None` -> `original == current` -> BAL read recorded, no account created.
- For `W = 0` on a pre-existing empty account (`original == Some(empty)` where `AccountInfo::is_empty` in `vendor/evm2/crates/evm2/src/evm/state/account.rs:147-152` is true), `current` becomes `None`, `original != current`, and `commit_state_changes` (`execution.rs:482-502`) commits `(address, Some(empty), None)`, deleting the account. ✓ H6.
- `reth` explicitly tests this in `zero_withdrawals_apply_eip161_state_clearing` (`vendor/reth/crates/ethereum/evm/src/execution.rs:310-356`), asserting `output.account_state(&empty).unwrap().info.is_none()`.

### ethrex

In May 2026 (`v12.0.0-rc.2-0-gd71b53d68`), `ethrex`'s `LEVM::process_withdrawals` (`crates/vm/backends/levm/mod.rs:2102-2127`) used `.filter(|withdrawal| withdrawal.amount > 0)` and failed `test_preexisting_empty_account_withdrawal.json` with `StateRootMismatch`.

On the 2026-12-13 pin (`v33.0.0-149-g7d85e3fe8`), `LEVM::process_withdrawals` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19221-19255`) is called post-tx (and before `extract_all_requests_levm` / `extract_system_requests_levm`) in sequential (`mod.rs:12155`), BAL-parallel (`mod.rs:12374`), and streaming pipeline (`mod.rs:13049`) block execution, as well as `tracing.rs:89` and `payload.rs:2802`. ✓ H1, H7.

For `W > 0`, it converts `u128::from(withdrawal.amount) * u128::from(GWEI_TO_WEI)` ✓ H2 and calls `db.get_account_mut(address)` (auto-creating fresh accounts and accumulating balance) ✓ H3, H4, H5.

However, for `W = 0`, `ethrex` **still diverges** (`mod.rs:19233-19238`):

```rust
if withdrawal.amount == 0 {
    db.get_account(address).map_err(|_| {
        EvmError::DB(format!("Withdrawal account {address} could not be read"))
    })?;
    continue;
}
```

1. **No mutable touch on `W = 0`:** Although `ethrex` added `db.get_account(address)?` (and BAL `extend_touched_addresses` at `mod.rs:12150`, `13042`) so stateless witnesses include read proofs, `db.get_account(address)` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:1642-1644`) calls `load_account_inner(address, false)` (`gen_db.rs:1159-1161`). The account remains unmodified (`is_unmodified() == true`) and is not added to `dirty_accounts`.
2. **Double guard at state-transition extraction:** Both `GeneralizedDatabase::get_state_transitions` (`gen_db.rs:2035-2038, 2142-2143`) and `GeneralizedDatabase::get_state_transitions_tx` (`gen_db.rs:2192-2197, 2344-2345`) skip unmodified accounts AND explicitly suppress deletion of pre-existing empty accounts even when mutably accessed:
   ```rust
   // ethrex is a post-Merge client, empty accounts have already been pruned from the trie on Mainnet by the Merge (see EIP-161), so we won't have any empty accounts in the trie.
   let was_empty = initial_state_account.is_empty();
   let removed = new_state_account.is_empty() && !was_empty;
   ```
   Similarly, on the BAL-validated path, `bal_to_account_updates` (`levm/mod.rs:13137-13139`) skips accounts with only reads and no writes, and `process_withdrawals` does not record a balance write for `amount == 0`.
3. **Result:** On a pre-existing empty account `A` with `W = 0`, `ethrex` (`LEVM`) still never emits a removal update, leaving `A` in the trie with `codeHash = keccak("")` while all five other clients delete `A`. ✗ H6.

*(Note: `ethrex`'s separate experimental `guest-program-v2` stateless verifier in `vendor/ethrex/crates/guest-program-v2/crates/stateless/src/execution.rs:313-328` calls `state.create_ether(&Address(*address), amount, crypto)?; state.commit_transaction(crypto)?;` without a `withdrawal.amount == 0` skip, unlike `LEVM`.)*

### nethermind

On the 2026-12-13 pin (`2.4.0-preview-g73e998f1ba`), `nethermind` preserves the same behavior:

- `BlockProcessor` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:310-316`) runs `_systemContractHandler.ProcessWithdrawals(block, spec)` after all transactions and miner rewards, then explicitly calls `CommitState(spec)` before `ProcessExecutionRequests` (noting in a comment at lines 312-314 that system calls disable `Eip158Enabled`, so committing right after withdrawals ensures EIP-158 empty-account cleanup runs). ✓ H1, H7.
- `WithdrawalProcessor.ProcessWithdrawals` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:26-47`) iterates `block.Withdrawals` and calls `_stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address, withdrawal.AmountInWei, spec)` (`Withdrawal.AmountInWei => AmountInGwei * 1.GWei` at `Nethermind.Core/Withdrawal.cs:37`). ✓ H2, H3.
- `StateProvider.AddToBalanceAndCreateIfNotExists` (`vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:633-646`):
  - If `!AccountExists(address)`: calls `CreateAccount(address, balance)` (`StateProvider.cs:589-600`) ✓ H4, pushing `ChangeType.New` (with `Account.TotallyEmpty` when `balance.IsZero`). At `CommitChanges` (`StateProvider.cs:862-873`), `if (!removeEmptyAccounts || !account.IsEmpty)` skips `SetState` when `removeEmptyAccounts` (`releaseSpec.IsEip158Enabled && !isGenesis`, line 676) and `account.IsEmpty` are true.
  - If `AccountExists(address)`: calls `AddToBalance` -> `SetNewBalance` (`StateProvider.cs:302-321`). When `balanceChange.IsZero` and `releaseSpec.IsEip158Enabled && !isSubtracting`, it loads `touched = GetThroughCacheCheckExists()` and, if `touched.IsEmpty`, calls `PushTouch(address, touched, releaseSpec, true)`. At `CommitChanges` (`StateProvider.cs:843-852`), `ChangeType.Touch` with `removeEmptyAccounts && account.IsEmpty` calls `SetState(change.Address, null)`, deleting the pre-existing empty account. ✓ H6.

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1: order — withdrawals after txs | ✓ `PostExecution` -> `ProcessWithdrawals` | ✓ `AbstractBlockProcessor` -> `processWithdrawals` | ✓ `Merge.Finalize` post-tx | ✓ `apply_post_execution_changes` post-tx | ✓ `LEVM::process_withdrawals` post-tx | ✓ `BlockProcessor` -> `ProcessWithdrawals` |
| H2: gwei -> wei correct | ✓ `uint256` (`* params.GWei`) | ✓ `GWei.getAsWei()` | ✓ `uint256` (`* common.GWei`) | ✓ `withdrawal.amount_wei()` | ✓ `u128` (`* GWEI_TO_WEI`) | ✓ `UInt256` (`AmountInGwei * 1.GWei`) |
| H3: CREATE2'd address accumulates | ✓ `StateDB.AddBalance` | ✓ `getOrCreate.incrementBalance` | ✓ `TransactionState.AddBalance` | ✓ `apply_balance_increments` | ✓ `get_account_mut.balance +=` | ✓ `AddToBalanceAndCreateIfNotExists` |
| H4: fresh-address auto-create | ✓ `getOrNewStateObject` | ✓ `getOrCreate` | ✓ `TouchAccount` / `writeBalance` | ✓ `AccountInfo::empty` when `W > 0` | ✓ `get_account_mut` when `W > 0` | ✓ `CreateAccount` |
| H5: EIP-161 not applied to `W > 0` | ✓ `balance > 0` -> not empty | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6: zero-amount — fresh address | touches + `Finalise` deletes | `getOrCreate` + `clearAccountsThatAreEmpty` | `TouchAccount` + `withholdCreatedEmptyAccounts` | `current = None` -> no write | `db.get_account` read-only -> not created | `ChangeType.New` skipped at `Commit` |
| H6: zero-amount — pre-existing empty | ✓ touches -> `Finalise` deletes | ✓ `clearAccountsThatAreEmpty` deletes | ✓ `TouchAccount` + `encodeExistingEmptyRemovals` | ✓ `current = None` deletes | **✗ `db.get_account` read-only & `!was_empty` guard -> A persists** | ✓ `PushTouch` -> `Commit` deletes |
| H7: atomicity — post-tx commit | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

Two blockchain-test fixtures live in `items/096/fixture/`, generated by `items/096/fixture/gen_fixture.py` / `gen_fixture_v2.py` with constants computed by `items/096/fixture/block_hashes.go` / `block_hashes_v2.go`:

### F1: `test_zero_amount_withdrawal.json` (fresh-address zero-amount withdrawal — negative result)

- **Pre-state**: empty world state (`stateRoot = 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421`).
- **Trigger**: Block 1 (Shanghai) with 0 transactions and 1 withdrawal `{index: 0, validatorIndex: 0, address: 0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b, amount: 0}`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`: touch/create empty account and clear it via EIP-161/EIP-158 before commit -> empty trie root.
  - `ethrex`: `if withdrawal.amount == 0` performs read-only `db.get_account` and `continue`s -> no account created -> empty trie root.
- **Divergence claim**: None; all 6 clients converge on the empty-trie state root `0x56e81f17...b421`.

### F2: `test_preexisting_empty_account_withdrawal.json` (pre-existing empty account + zero-amount withdrawal — active 5-vs-1 divergence)

- **Pre-state**: account `A = 0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b` present in genesis trie with `{nonce: 0, balance: 0, code: 0x}` (`GENESIS_STATE_ROOT = 0x5d1399a956ed1353ce63c85e7dfea14c6687ae86f564da6f8508f39796620264`).
- **Trigger**: Block 1 (Shanghai, `BLOCK1_HASH = 0x77552c2d7784aed9e88ab748a7725bd9a4326d76c39c948232ad878fb4e3dd06`) with 0 transactions and 1 withdrawal `{index: 0, validatorIndex: 0, address: A, amount: 0}`, expecting post-block `stateRoot = 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421` (empty trie).
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`: **PASS** — touch `A` (or in `evm2` directly map `(Some(empty), 0)` to `None` under EIP-161), deleting `A` and producing the empty trie root.
  - `ethrex` (`LEVM`): **FAIL (`StateRootMismatch`)** — `LEVM::process_withdrawals` (`mod.rs:19233`) calls read-only `db.get_account(A)` and `continue`s, and `gen_db.rs:2143` / `2345` gates removal on `!was_empty`, so `A` persists in the trie and `ethrex` computes `0x5d1399a9...0264` instead of `0x56e81f17...b421`.
- **Divergence claim**: State root differs between `ethrex` (`0x5d1399a9...0264`) and the 5-client majority (`0x56e81f17...b421`).

### Execution results

- **May 2026 baseline (historical pins):**
  - `geth-evm blocktest` passed both `test_zero_amount_withdrawal.json` and `test_preexisting_empty_account_withdrawal.json` with `stateRoot = 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421`.
  - `revme blockchaintest` passed both fixtures (`1/1` passed on each).
- **2026-12-14 re-check on the 2026-12-13 pins:**
  - `cd vendor/go-ethereum && go run ../../items/096/fixture/block_hashes.go` exited 0 and reproduced `SHANGHAI_GENESIS_HASH`, `WITHDRAWALS_ROOT`, `BLOCK1_HASH`, and `BLOCK1_RLP` matching `gen_fixture.py`.
  - `cd vendor/go-ethereum && go run ../../items/096/fixture/block_hashes_v2.go` exited 0 and reproduced `GENESIS_STATE_ROOT`, `GENESIS_HASH`, `GENESIS_RLP`, `WITHDRAWALS_ROOT`, `BLOCK1_HASH`, and `BLOCK1_RLP` matching `gen_fixture_v2.py`.
  - `cd vendor/go-ethereum && go run ./cmd/evm blocktest ...` could not build in the sandbox because uncached CLI dependencies attempted to write to the read-only Go module cache.
  - `cd vendor/evm2 && cargo test --offline -p evm2 applies_withdrawals_from_shanghai` could not run in the sandbox because `alloy-chains` was absent from the offline Cargo crates index.
  - Consequently, 2026-12-13 behavior across all six clients is established by direct source inspection (re-confirming the May 2026 fixture divergence in `ethrex` and confirming `reth`'s explicit `zero_withdrawals_apply_eip161_state_clearing` unit test over `evm2`), and `status` is set to `source-code-reviewed`.

### Future fuzz vectors (not yet run)

- **T1.1 (canonical CREATE2 + non-zero withdrawal to same address).** Pre-state: empty. Block `N` tx 1 deploys `C` at salt `S` via `CREATE2`. Block `N` withdrawals list contains `{address: C, amount: 1 gwei}`. Expected: post-block state has `C` with `balance = B + 1e9 wei`.
- **T1.2 (CREATE2 with balance + withdrawal credits same address).** Tx 1 deploys `C` with `value = 1 ETH`. Withdrawal credits `1 gwei`. Final `C.balance = 1 ETH + 1e9 wei`.
- **T2.3 (CREATE2 + same-tx SELFDESTRUCT + withdrawal to address).** Tx 1 deploys `C`, then `SELFDESTRUCT`s `C` inside the same tx (deleting `C` at end-of-tx). Block withdrawal credits `C`'s address. At withdrawal time, `C` is deleted and `AddBalance` creates a new balance-only account.
- **T2.4 (multiple withdrawals to same address).** `N` entries targeting the same address (e.g., 16 withdrawals of `1 gwei`). Post-block balance `= pre + N * 1e9`.
- **T2.5 (max-u64 amount overflow probe).** Withdrawal `amount = u64::MAX` gwei (`(2^64 - 1) * 1e9 ≈ 1.84e28` wei, fitting in `u128` and `u256`).
- **T3.1 (revert-then-deploy + withdrawal).** Tx 1 attempts `CREATE2` at `A` and reverts; Tx 2 `CREATE2` at `A` succeeds; withdrawal credits `A`.
- **N1.4 (withdrawal to EIP-7702 delegated EOA).** `A` holds a 7702 delegation designator; withdrawal credits `A` unconditionally.

## Conclusion

- **Mainline non-zero withdrawal to CREATE2'd address: no divergence.** All six clients on the 2026-12-13 pins apply withdrawals post-tx, convert gwei to wei consistently, auto-create fresh accounts, and accumulate balances onto CREATE2-deployed contracts.
- **Zero-amount withdrawal to pre-existing empty account: divergence remains active (5-vs-1, `splits: [ethrex]`, `impact: synthetic-state`).**
  - Five clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`) delete pre-existing empty accounts touched by a zero-amount withdrawal under EIP-161/EIP-158.
  - `ethrex` (`LEVM::process_withdrawals` at `vendor/ethrex/crates/vm/backends/levm/mod.rs:19233-19238`) still skips mutable access on `withdrawal.amount == 0` (performing only a read-only `db.get_account` for witness completeness), and `GeneralizedDatabase::get_state_transitions` / `get_state_transitions_tx` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2142-2143`, `2344-2345`) still block deletion of pre-existing empty accounts via `!was_empty`.
  - Removing the divergence in `ethrex` `LEVM` requires both touching zero-amount withdrawal recipients mutably (or emitting explicit EIP-161 removals) and dropping the `!was_empty` restriction in `gen_db.rs` (plus handling zero-amount withdrawal empty-account removals in `bal_to_account_updates`).
- **Reachability:** Pre-existing empty accounts cannot exist on mainnet under EIP-161, so `impact` remains `synthetic-state`.
