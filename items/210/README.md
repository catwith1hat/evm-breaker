---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [62, 150, 154, 183, 196, 200]
eips: [EIP-161, EIP-684, EIP-1559, EIP-3607, EIP-6780, EIP-7610, EIP-7702, EIP-7708, EIP-8037, EIP-8246]
splits: [geth, besu, reth, ethrex, nethermind]
# main_md_summary: Canonical Prague/Osaka/Amsterdam converge 6/6 on destroyed coinbase fees, sender refunds, and no-burn EIP-7708 logs; splits occur on synthetic pre-storage EIP-8246 survivors (geth finaliseAmsterdam, evm2 df9d3445/reth, ethrex EIP-7610, besu Bonsai multi-tx) and custom-chain EIP-7708-without-8246 burn-log ordering/topics (nethermind).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 210: EIP-7708 / EIP-8246 destroyed coinbase fee ordering, destroyed sender gas refund, burn-log ordering, and survivor storage wipes

## Summary

Cross-client source audit of `SELFDESTRUCT` finalization interactions with EIP-7708 (`vendor/EIPs/EIPS/eip-7708.md`, Last Call, `requires: 1559, 4788, 6780, 8246`) and EIP-8246 (`vendor/EIPs/EIPS/eip-8246.md`, Last Call, `requires: 161, 6780`) across all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) at the 2026-12-13 pins:

1. **Destroyed `coinbase` fee ordering & cross-tx persistence — 6-of-6 convergent on Prague/Osaka and Amsterdam:**
   - **Pre-Amsterdam (Cancun/Prague/Osaka, EIP-6780 without EIP-8246):** All six clients burn the transaction priority fee when `header.Coinbase` is created and `SELFDESTRUCT`ed in the same succeeding transaction (`geth`/`besu`/`erigon`/`evm2`/`ethrex` credit coinbase before destroy finalization deletes it; `nethermind` runs `DestroyAccounts` early pre-EIP-8037 and explicitly skips `PayFees` for a destroyed coinbase at `TransactionProcessor.cs:1999`).
   - **Amsterdam (EIP-8246 + EIP-7708):** All six clients preserve `coinbase`'s surviving balance (`endowment + tip` on self-destruct-to-self; `tip` on self-destruct-to-other), clear nonce/code/storage, prune empty `tip == 0` accounts via EIP-161, emit zero burn or priority-fee logs, and accumulate subsequent same-block tx fees without deleting `coinbase` (confirming `erigon#24880`/`#26095` across both serial and parallel `exec3_parallel.go` paths).
2. **Destroyed sender (`tx.from`) gas refund — 6-of-6 convergent:** Under Cancun–Amsterdam (EIP-6780), `tx.from`'s pre-execution nonce increment (`nonce >= 1`) blocks same-tx `CREATE`/`CREATE2` (EIP-684), and an EIP-7702 delegated sender executing `SELFDESTRUCT` is not same-tx-created so it only sweeps balance and retains its gas refund. On pre-Cancun / synthetic contract senders, all six burn the unused gas refund when `tx.from` self-destructs in a succeeding tx and preserve it on inner/top-level revert (confirming `nethermind#16277` / `28a68d56c2` at `TransactionProcessor.cs:2084`).
3. **EIP-7708 burn-log emission & multi-destruct ordering — 6-of-6 convergent on canonical Amsterdam; custom-chain split (`F5`, `splits: [nethermind]`):** Per `vendor/EIPs/EIPS/eip-7708.md:58-60`, *"After EIP-8246, ETH can no longer be burned via `SELFDESTRUCT` to self or by sending ETH to an account marked for selfdestruction. Therefore, this EIP does not specify this edge-case."* Four clients (`geth` via `5131c031d`, `erigon`, `evm2`/`reth`, `ethrex`) completely deleted `EthBurnLogEvent` (`0xcc16f5db...`) and end-of-tx burn loops; `besu` and `nethermind` retain gated burn helpers disabled on canonical Amsterdam. On a custom chain enabling EIP-7708 without EIP-8246 (`ChainSpecBasedSpecProvider.cs:342,365,373`), `nethermind` iterates `JournalSet<Address>` in **insertion order** rather than lexicographical order (`besu`) and emits obsolete `SelfDestructSignature` (`0x4bfaba34...`) when EIP-8037 is off.
4. **Same-tx-created EIP-8246 survivor storage wipe — 6-of-6 convergent on fresh addresses; synthetic-state multi-way split (`F3`/`F4`, `splits: [geth, besu, reth, ethrex]`):** On canonical fresh/zero-storage addresses, all six clear storage, nonce, and code while preserving balance. On a synthetic storage-bearing pre-funded address `{nonce: 0, balance > 0, code: ∅, storage[K1]: V1}`, `erigon` and `nethermind` wipe `K1` cleanly (`storageRoot == EMPTY_ROOT_HASH`), whereas `ethrex` rejects `CREATE2` (EIP-7610 `has_storage`), `geth`'s `finaliseAmsterdam` (`statedb.go:933-937`) retains `obj.origin.Root` (confirmed live in probe `W2`), `evm2` `df9d3445` (`state/mod.rs:997-999`) sets `zero_loaded_only = true` (`storage.wiped = false`, `AccountStatus::InMemoryChange`) leaking `K1` in Reth's trie while wiping `CacheDB`, and `besu` Bonsai (`PathBasedWorldStateUpdateAccumulator.java:724-752`) omits `storageToClear` on multi-tx same-block reads (`F4`).

## Question

At the 2026-12-13 pins under Prague, Osaka, and Amsterdam, do all six execution clients agree on: (1) priority-fee ordering, EIP-8246 preservation, cross-tx survival, and log emission for a same-tx-created and self-destructed `coinbase`; (2) gas-refund settlement when `tx.from` executes `SELFDESTRUCT` (committed vs reverted, and under EIP-7702); (3) EIP-7708 transfer-log filtering, removal of `Burn` logs under EIP-8246, and multi-destruct log ordering; and (4) complete storage clearing on same-tx-created EIP-8246 balance-only survivors?

Normative specification anchors (read directly from `vendor/EIPs/EIPS/`):

- **EIP-8246 (`vendor/EIPs/EIPS/eip-8246.md:34-49`, status: Last Call, `requires: 161, 6780`):**
  > 1. When `SELFDESTRUCT` is executed in the same transaction as the contract was created, and if the beneficiary address is the executing account address, the balance of this account remains unchanged.
  > 2. During transaction finalization, all accounts marked for selfdestruction, instead of being deleted, are modified as follows: 1. nonce is reset to 0, 2. balance is unchanged, 3. code is cleared, 4. all storage is cleared.
  > Note: If the resulting balance is 0, the account is *empty* and is deleted from the state by EIP-161.
- **EIP-7708 (`vendor/EIPs/EIPS/eip-7708.md:12,27-40,58-60`, status: Last Call, `requires: 1559, 4788, 6780, 8246`):**
  > A log, identical to a LOG3, is issued for: Any nonzero-value-transferring transaction / `CALL` / `SELFDESTRUCT` to a different account, or `CREATE` / `CREATE2` to the created account ... emitting address `0xfffffffffffffffffffffffffffffffffffffffe` (`SYSTEM_ADDRESS`), `topics[0] = 0xddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef` ... After EIP-8246, ETH can no longer be burned via `SELFDESTRUCT` to self or by sending ETH to an account marked for selfdestruction. Therefore, this EIP does not specify this edge-case.

## Hypotheses

- **H1 (Destroyed `coinbase` fee ordering & parallel persistence):** Crediting priority fees after destroy finalization pre-Amsterdam, failing to preserve coinbase fees under EIP-8246, or clobbering the surviving balance-only coinbase in a subsequent same-block tx (e.g. parallel fee finalization) would fork `stateRoot`. *(Refuted — 6-of-6 convergent on Prague/Osaka and Amsterdam, including `erigon` parallel execution.)*
- **H2 (Destroyed sender gas refund):** Refunding unused gas to a self-destructed `tx.from` after destroy finalization (resurrecting `tx.from`) or failing to refund when `SELFDESTRUCT` reverted would diverge `stateRoot`. *(Refuted — 6-of-6 convergent; `nethermind#16277` guards both paths.)*
- **H3 (Residual EIP-7708 burn logs & ordering):** A client failing to gate off or remove `EthBurnLogEvent` (`0xcc16f5db...`) after EIP-8246, or iterating multi-destruct burn logs in non-lexicographical order on custom EIP-7708-without-8246 configs, would diverge `receiptsRoot`/`logsBloom`. *(Refuted on canonical Amsterdam; confirmed on custom-chain EIP-7708-without-8246 for `nethermind` — `F5`.)*
- **H4 (EIP-8246 survivor storage wipe):** Skipping full storage wipes on same-tx-created EIP-8246 survivors (`evm2` `df9d3445` `zero_loaded_only`, `geth` `finaliseAmsterdam`, `besu` Bonsai `storageToClear`) leaks pre-existing storage on synthetic `{nonce: 0, balance > 0, code: ∅, storage != ∅}` accounts. *(Confirmed on synthetic Amsterdam state — `F3`/`F4`; 6-of-6 convergent on fresh zero-storage accounts.)*

## Findings

### geth

- **Coinbase fee ordering & sender gas refund:** `stateTransition.execute` (`vendor/go-ethereum/core/state_transition.go:787-810`) runs `settleGas` (`AddBalance(st.msg.From, refund)` at `:1127`) and `AddBalance(st.evm.Context.Coinbase, fee)` (`:809`) **before** `applyTransactionWithEVM` invokes `evm.StateDB.Finalise(rules)` (`vendor/go-ethereum/core/state_processor.go:312`).
  - Pre-Amsterdam (`Finalise`, `vendor/go-ethereum/core/state/statedb.go:850-859`): `if obj.selfDestructed || (rules.IsEIP158 && obj.empty())` deletes the object and marks `s.markDelete(addr)`, burning both destroyed coinbase tips and (on pre-Cancun synthetic contract senders) unused sender gas refunds. Reverted `SELFDESTRUCT`s roll back `obj.selfDestructed` via journal (`:549-552,819-821`).
  - Amsterdam (`finaliseAmsterdam`, `statedb.go:926-944`): preserves `!obj.Balance().IsZero()` (which already includes `fee`), resets nonce/code, and omits `addr` from `stateObjectsDestruct`, so subsequent same-block txs accumulate tips onto the surviving account cleanly; zero-balance accounts fall into the `else` delete branch (EIP-161).
- **EIP-7708 transfer logs (burn log removed):** `EthBurnLogEvent` was removed (`5131c031d`). Only `params.EthTransferLogEvent` (`0xddf252ad...`, `vendor/go-ethereum/params/protocol_params.go:290`) and `types.EthTransferLog` (`vendor/go-ethereum/core/types/log.go:70-81`, emitter `params.SystemAddress = 0xff..fe`) exist. Emitted in `Transfer` (`vendor/go-ethereum/core/evm.go:146-148`) and `opSelfdestruct6780` (`vendor/go-ethereum/core/vm/instructions.go:966-968`):
  ```go
  // vendor/go-ethereum/core/vm/instructions.go:944-968
  if newContract {
      if this != beneficiary {
          evm.StateDB.AddBalance(beneficiary, balance, tracing.BalanceIncreaseSelfdestruct)
          evm.StateDB.SubBalance(this, balance, tracing.BalanceDecreaseSelfdestruct)
      } else if !evm.chainRules.IsAmsterdam {
          evm.StateDB.SubBalance(this, balance, tracing.BalanceDecreaseSelfdestruct)
      }
      evm.StateDB.SelfDestruct(this)
  }
  ...
  if evm.chainRules.IsAmsterdam && !balance.IsZero() && this != beneficiary {
      evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
  }
  ```
- **EIP-8246 survivor storage wipe (`F3`/`F4` splitter):** `finaliseAmsterdam` (`statedb.go:933-937`) constructs `o := newObject(s, obj.address, obj.origin); o.setBalance(new(uint256.Int).Set(obj.Balance()))`. On fresh addresses (`obj.origin == nil` or `Root == EmptyRootHash`), same-tx `dirtyStorage` is dropped cleanly. On synthetic `{nonce: 0, balance > 0, code: ∅, storage[K1]: V1}`, `newObject` (`vendor/go-ethereum/core/state/state_object.go:95-105`) copies `o.data = *obj.origin`, retaining `obj.origin.Root != EmptyRootHash` and discarding even explicit `SSTORE(K1, 0)` writes made during initcode (empirically confirmed in probe `W2`).

### besu

- **Coinbase fee ordering & sender gas refund:** `MainnetTransactionProcessor.java:581` refunds the sender (`sender.incrementBalance(refundedWei)`), `:640-641` credits coinbase (`TopLevelTransactionSupport.creditCoinbase`), and `:667-671` runs `topLevelSupport.settleSelfDestructs(worldState, effectiveSelfDestructs)` followed by `worldState.clearAccountsThatAreEmpty()` (where `effectiveSelfDestructs = txSucceeded ? initialFrame.getSelfDestructs() : Set.of()` at `:646-647`).
  - Pre-Amsterdam (`isSelfDestructBalancePreserved() == false`): `settleSelfDestructs` (`TopLevelTransactionSupport.java:211`) calls `worldState::deleteAccount`, burning destroyed coinbase tips and destroyed sender gas refunds.
  - Amsterdam (`AmsterdamGasCalculator.java:380` returns `true`): `settleSelfDestructs` (`TopLevelTransactionSupport.java:200-209`) keeps the balance (including priority fee) and clears nonce, code, and storage; zero-balance survivors are deleted at `:670`.
- **EIP-7708 logs:** `EIP7708TransferLogEmitter.java:56-166` still defines `BURN_TOPIC` (`0xcc16f5db...`) and `emitClosureLogs` (sorting lexicographically via `Comparator.comparing(e -> e.getKey().getBytes().toHexString())` at `:161`), **but** Amsterdam disables both burn paths via `isSelfDestructBalancePreserved()` in `SelfDestructOperation.java:136-141`, `SelfDestructOperationV2.java:111-116`, and `MainnetTransactionProcessor.java:652-655`:
  ```java
  // vendor/besu/.../MainnetTransactionProcessor.java:652-655
  if (!gasCalculator.isSelfDestructBalancePreserved()) {
    transferLogEmitter.emitClosureLogs(
        worldState, effectiveSelfDestructs, initialFrame::addLog);
  }
  ```
  `MessageCallProcessor.java:188`, `ContractCreationProcessor.java:165`, and `SelfDestructOperation{,V2}` emit `TRANSFER_TOPIC` from `0xff..fe` iff `value > 0 && !from.equals(to)`.
- **EIP-8246 survivor storage wipe (single-tx clean, multi-tx Bonsai `F4` splitter):** `TopLevelTransactionSupport.java:207` calls `account.clearStorage()`, which `PathBasedWorldStateUpdateAccumulator.commitUpdatedAccount` (`PathBasedWorldStateUpdateAccumulator.java:639-643`) translates into `storageToClear.add(updatedAddress); pendingStorageUpdates.clear()` — setting `EMPTY_TRIE_HASH` on single-tx commit (`BonsaiWorldState.java:140`, `FrontierRootHashTracker.java:112`). However, `getStorageValueByStorageSlotKey` (`PathBasedWorldStateUpdateAccumulator.java:724-752`) does **not** check `storageToClear.contains(address)` (unlike `getPriorStorageValue` at `:783`), so in a multi-tx same-block sequence on synthetic pre-storage (`F4`: `CREATE2+SELFDESTRUCT(self)` -> `CREATE2(SLOAD)` -> `CALL`), Tx 2 reads and re-caches stale `K1 = V1` from disk.

### erigon

- **Coinbase fee ordering & cross-tx persistence (`erigon#24880`/`#26095` verified):**
  - **Serial (`execution/protocol/txn_executor.go:642,660,863,892`):** `refundGas` and `payCoinbase` run before `ts.FinalizedWrites(rules)`. Pre-Amsterdam, `opSelfdestruct6780` (`execution/vm/instructions.go:1544`) calls `ts.Selfdestruct(self, false)` which stamps `vw.valStatus = ValueDeleted` (`execution/state/transaction_state.go:1821,2622`); `recordWriteBalance` (`:2601-2605`) preserves `ValueDeleted` across subsequent `AddBalance` calls, so destroyed coinbase tips and destroyed sender refunds are deleted at finalization. Under Amsterdam (`preserveBalance = true`), `Selfdestruct` writes a live balance cell (`:1819`), `payCoinbase` adds the tip, and `publishCreateDestructAsBalances` (`transaction_state.go:2178-2213`) materializes a balance-only account (or EIP-161 removes it if zero).
  - **Parallel (`execution/stagedsync/exec3_parallel.go:1941-2208`):** Workers run `ApplyMessageNoFeeBurnOrTip`; `calcFees` mirrors serial tip burning vs Amsterdam preservation directly:
    ```go
    // vendor/erigon/execution/stagedsync/exec3_parallel.go:2059-2068
    coinbaseWasContract := !coinbaseEmptyCodeHash || coinbaseHasCodeHashWrite || coinbaseCreatedContract
    burnCoinbaseTip := !chainRules.IsAmsterdam && coinbaseSelfdestructed && coinbaseWasContract
    coinbaseNetDestructed := burnCoinbaseTip && !coinbaseCreatedContract
    if !burnCoinbaseTip {
        newCoinbaseBalance.Add(&newCoinbaseBalance, &coinbaseFee)
    }
    ```
    Pre-Amsterdam (`burnCoinbaseTip == true`), `calcFees` suppresses the tip and emits `SetContractRemoval` (`:2088,2113`). Under Amsterdam (`burnCoinbaseTip == false`), it credits `coinbaseFee`, emits `BalancePath` + `AddressPath` (`:2134-2172`), `WithoutVanished` (`execution/state/versionmap_writeview.go:228`) retains nonzero EIP-8246 balances, and `ApplyWrites` (`execution/state/rw_v3.go:205-235`) sets `sdPreservedBalance = true` so subsequent txs in the block read `LifecycleRevived` (`versionmap.go:1372-1375`) and accumulate fees cleanly. For destroyed contract senders, `touchedSenderAccount` (`exec3_parallel.go:2313-2323`) forces re-execution off `chargeSenderAtValidation`.
- **EIP-7708 logs:** `EthBurnLogEvent` is completely removed. `execution/protocol/misc/eip7708.go:35-68` defines only `EthTransferLogEvent` (`0xddf252ad...`) from `params.SystemAddress`, emitted in `Transfer` (`:64-66`) and `opSelfdestruct6780` (`instructions.go:1548-1550`) iff `rules.IsEIPEnabled(7708) && !balance.IsZero() && toOtherAccount`.
- **EIP-8246 survivor storage wipe (reference behavior on `F3` and `F4`):** `WriteSet.zeroSameTxCreateDestructStorage` (`execution/state/versionedio.go:1306-1320`) zeroes same-tx slot writes; for pre-existing addresses, `publishCreateDestructAsBalances` (`transaction_state.go:2200-2206`) retains `CreateContract` + `Incarnation = 0` while clearing `SelfDestruct`, so `rw_v3.go:239-250` runs `domains.DomainDelPrefix(kv.StorageDomain, ...)` and `read_paths.go:488,609` (`storageClearedByCreate`) ensures subsequent same-block reads return `0`.

### evm2

- **Coinbase fee ordering & sender gas refund:** `default_settle_gas` (`vendor/evm2/crates/evm2/src/ethereum/mod.rs:800-824`) credits `caller_refund` (`:812`) and `beneficiary_reward` (`:821`) before `Evm::finish_executed_tx` (`vendor/evm2/crates/evm2/src/evm/mod.rs:1043`) calls `self.state.finalize_transaction(version)`. In `finalize_transaction` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:979-1000`):
  - Pre-Amsterdam (`eip8246 == false`): `survives` is `false` -> `account.delete_for_finalization()` + `storage.wipe()`, burning destroyed coinbase tips and destroyed sender gas refunds.
  - Amsterdam (`eip8246 == true`): `survives = !account.balance().is_zero()` preserves balance (including `beneficiary_reward`) via `reset_selfdestructed_for_finalization()` (`account.rs:704-707`), resetting nonce to `0` and code to empty; zero-balance accounts call `delete_for_finalization()`.
- **EIP-7708 logs:** Burn logs are completely removed (`constants.rs:53-54` defines only `EIP7708_TRANSFER_TOPIC`). `eip7708_transfer_log` (`evm/mod.rs:2407-2416`) emits `LOG3` from `SYSTEM_ADDRESS` iff `!value.is_zero() && from != to`, invoked on calls (`:1746`), creates (`:1858`), and `selfdestruct` (`:2271-2275`, strictly inside `if contract != target`). On self-target under EIP-8246 (`:2276`), balance is untouched and no log is emitted.
- **EIP-8246 survivor storage wipe (`df9d3445` — `F3`/`F4` splitter in Reth):**
  ```rust
  // vendor/evm2/crates/evm2/src/evm/state/mod.rs:997-999
  let zero_loaded_only = survives && self.accounts[address].discards_storage();
  let mut storage = self.storage(address)?;
  if zero_loaded_only { storage.zero_loaded() } else { storage.wipe() }
  ```
  Because `create` calls `target.mark_created_discarding_storage()` (`state/mod.rs:834`), a same-tx-created EIP-8246 survivor takes `zero_loaded()` (`storage.rs:257-261`), leaving `storage.wiped == false`. On fresh addresses this correctly zeroes same-tx `SSTORE`s (`original == current == 0`). On synthetic `{nonce: 0, balance > 0, code: ∅, storage[K1]: V1}`, however: (a) `BlockState::commit_account` (`vendor/evm2/crates/evm2/src/block/state.rs:63,100-119`) sees `wiped == false, created == true, current == Some(...)` and assigns `AccountStatus::InMemoryChange` (`was_destroyed() == false`, `storage_was_destroyed == false`); (b) even if initcode wrote `SSTORE(K1, 0)`, `discards_storage` loaded `K1`'s original as `0` (`storage.rs:226`), so `changed_slots()` omits `K1`; (c) Reth's `zero_destroyed_account_storage` (`vendor/reth/crates/trie/trie/src/hashed_cursor/mod.rs:98`) and `ExecutionCache::insert_state` (`vendor/reth/crates/engine/execution-cache/src/cached_state.rs:1160`) gate on `account.was_destroyed()`, leaving `K1 = V1` in Reth's committed trie while `evm2`'s `CacheDB::commit` (`vendor/evm2/crates/evm2/src/evm/db/cache.rs:167`, `wiped = overlay.wiped || entry.discards_storage()`) wipes `K1` in-memory.

### ethrex

- **Coinbase fee ordering & sender gas refund:** `DefaultHook::finalize_execution` (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:388-392`) executes strictly in order: `refund_sender` -> `pay_coinbase` -> `delete_self_destruct_accounts`.
  - Pre-Amsterdam (`fork < Fork::Amsterdam`, `:614-617`): `*account = LevmAccount::default(); account.mark_destroyed();` deletes destroyed coinbase (burning tip) and destroyed sender (burning gas refund). Top-level reverts clear `selfdestruct_set` (`vm.rs:434-438`).
  - Amsterdam (`fork >= Fork::Amsterdam`, `:600-613`): preserves `account.info.balance` (already including `coinbase_fee`), clears nonce/code/storage, and marks `DestroyedModified` (if balance is `0`, `get_state_transitions` at `db/gen_db.rs:2143` sets `removed = new_state_account.is_empty() && !was_empty` per EIP-161):
    ```rust
    // vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:600-613
    if vm.env.config.fork >= Fork::Amsterdam {
        let account = vm.db.get_account_mut(*address)?;
        let preserved_balance = account.info.balance;
        account.info.nonce = 0;
        account.info.code_hash = *EMPTY_KECCAK_HASH;
        account.storage.clear();
        account.has_storage = false;
        account.info.balance = preserved_balance;
        account.mark_destroyed();
        account.mark_modified();
    }
    ```
- **EIP-7708 logs:** Burn logs are completely removed (`default_hook.rs:564-565`). `VM::push_eth_transfer_logs` (`vendor/ethrex/crates/vm/levm/src/vm.rs:6001-6019`) emits `create_eth_transfer_log` (`utils.rs:1694-1717`, `SYSTEM_ADDRESS`, `TRANSFER_EVENT_TOPIC`) iff `!value.is_zero() && fork >= Fork::Amsterdam && from != to` across top-level tx, `CALL` (`CALLCODE` passes `to == from` to suppress consensus log, `:6037-6049`), `CREATE`/`CREATE2` (`system.rs:1444`), and `SELFDESTRUCT` (`system.rs:1153`).
- **EIP-8246 survivor storage wipe (`F3`/`F4` EIP-7610 collision splitter):** On fresh addresses, `delete_self_destruct_accounts` (`default_hook.rs:591,606-612`) clears storage cleanly. On synthetic `{nonce: 0, balance > 0, code: ∅, storage[K1]: V1}`, `create_would_collide()` (`vendor/ethrex/crates/vm/levm/src/account.rs:528-530`) checks `self.has_code() || self.has_nonce() || self.has_storage` (EIP-7610), aborting `CREATE`/`CREATE2` before initcode executes and leaving `K1 = V1` intact.

### nethermind

- **Coinbase fee ordering & sender gas refund (`nethermind#16277` / `28a68d56c2` verified):**
  - **Pre-EIP-8037 (Cancun/Prague/Osaka):** `ExecuteEvmCall` (`TransactionProcessor.cs:1684-1693`) runs `DestroyAccounts` **before** `Refund` (`:1693`) and `UpdateHeaderGasUsedAndPayFees` (`:537`). Both settlement sites carry explicit guards so post-state matches the other five clients:
    ```csharp
    // vendor/nethermind/.../TransactionProcessing/TransactionProcessor.cs:1999,2084
    if (statusCode == StatusCode.Failure || !substate.DestroyListContains(header.GasBeneficiary) || spec.IsEip8037Enabled || spec.IsEip8246Enabled)
        WorldState.AddToBalanceAndCreateIfNotEmpty(header.GasBeneficiary!, fees, spec);
    ...
    if (ShouldRefundGas(tx, opts, in gasPrice) && (spec.IsEip8037Enabled || substate.ShouldRevert || substate.IsError || !substate.DestroyListContains(tx.SenderAddress)))
        PayRefund(tx, (tx.GasLimit - spentGasAfterFloor) * gasPrice, spec);
    ```
    Thus pre-Amsterdam, a succeeding destroyed coinbase receives no tip and a succeeding destroyed sender receives no gas refund; reverted self-destructs restore `JournalSet<Address>` (`DestroyList`) or set `ShouldRevert`/`IsError` and settle normally.
  - **Amsterdam (`25_Amsterdam.cs:17,24,26`: `IsEip7708Enabled = IsEip8037Enabled = IsEip8246Enabled = true`):** `deferFinalization = true` (`:1684`) defers destroy finalization to `:541-573` **after** `Refund` and `PayFees`, where `DestroyAccount` (`:105-120`) clears storage, deletes the account, and recreates it balance-only (`CreateAccount(toBeDestroyed, balance)`) when `!balance.IsZero` (keeping `coinbase` fees across subsequent txs).
- **EIP-7708 logs & custom-chain burn-log ordering/topic split (`F5` splitter):** On canonical Amsterdam, `RemoveSelfdestructBurn == true` suppresses self-SD logs (`EvmInstructions.ControlFlow.cs:550`: `goto Stop`) and sets `logBurn = spec.IsEip7708Enabled && !removeSelfdestructBurn` to `false` (`TransactionProcessor.cs:547`), matching all peers. However, `ChainSpecBasedSpecProvider.cs:342,365,373` allows enabling EIP-7708 without EIP-8246 independently; in that custom-chain mode: (1) `foreach (Address toBeDestroyed in destroyList)` (`TransactionProcessor.cs:551,1745`) enumerates `JournalSet<Address>` (`JournalSet.cs:87`) in **insertion order** rather than lexicographical address order (`besu`); and (2) when `!IsEip8037Enabled`, Nethermind emits obsolete `TransferLog.SelfDestructSignature` (`0x4bfaba34...`, `TransferLog.cs:17`, `VirtualMachine.cs:2439`, `TransactionProcessor.cs:1754`) instead of `BurnSignature` (`0xcc16f5db...`) and runs `DestroyAccounts` before `PayFees`.
- **EIP-8246 survivor storage wipe (reference behavior on `F3` and `F4`):** `PrepareDeployment` (`:2036`) and `DestroyAccount` (`:110-119`: `MarkStorageDestroyed` on commit or `ClearStorage` in build-up, followed by `DeleteAccount` + `CreateAccount`) wipe pre-existing storage `K1` cleanly in both single-tx and multi-tx blocks.

## Cross-reference table

| Surface / Scenario | geth | besu | erigon | evm2 / reth | ethrex | nethermind | Split? |
|---|---|---|---|---|---|---|---|
| **S1a**: Pre-Amsterdam destroyed `coinbase` tip | Burned (`Finalise`) | Burned (`deleteAccount`) | Burned (serial & parallel) | Burned (`delete_for_finalization`) | Burned (`LevmAccount::default`) | Burned (`PayFees` guard) | **None (6/6)** |
| **S1b**: Amsterdam destroyed `coinbase` tip + Tx 1 | Preserved (`B+F`/`F`), Tx 1 adds | Preserved, Tx 1 adds | Preserved, Tx 1 adds (`#24880`/`#26095`) | Preserved, Tx 1 adds | Preserved, Tx 1 adds | Preserved, Tx 1 adds | **None (6/6)** |
| **S2**: Destroyed `tx.from` refund (pre-6780 & 7702) | Burned / kept on revert; 7702 kept | Same | Same (`touchedSenderAccount`) | Same | Same | Same (`#16277` guard) | **None (6/6)** |
| **S3a**: Canonical Amsterdam EIP-7708 logs | `Transfer` only; burn removed (`5131c031d`) | `Transfer` only; burn gated off | `Transfer` only; burn removed | `Transfer` only; burn removed | `Transfer` only; burn removed | `Transfer` only; burn gated off | **None (6/6)** |
| **S3b**: Custom-chain EIP-7708 w/o EIP-8246 (`F5`) | N/A (bundled) | Sorted `BURN_TOPIC` (`0xcc16f5db`) | N/A (bundled) | N/A (bundled) | N/A (bundled) | **Insertion order**; `0x4bfaba34` w/o 8037 | **`custom-chain` (`nethermind`)** |
| **S4a**: Amsterdam fresh EIP-8246 survivor storage | Cleared (`EmptyRootHash`) | Cleared | Cleared | Cleared (`zero_loaded`) | Cleared | Cleared | **None (6/6)** |
| **S4b**: Synthetic pre-storage single-tx (`F3`) | **Retains `K1`** (`origin.Root`) | Cleared (`storageToClear`) | Cleared (`DomainDelPrefix`) | **Trie retains `K1`** (`df9d3445`); `CacheDB` clears | **Rejects `CREATE2`** (EIP-7610) | Cleared (`MarkStorageDestroyed`) | **`synthetic-state` (`geth, reth, ethrex`)** |
| **S4c**: Synthetic pre-storage multi-tx (`F4`) | **Retains `K1`** | **Bonsai reads stale `K1`** | Cleared (`storageClearedByCreate`) | **Trie retains `K1`** / `CacheDB` reads `0` | **Rejects `CREATE2`** | Cleared | **`synthetic-state` (`geth, besu, reth, ethrex`)** |

## Empirical tests

### Probe execution (`items/210/probe/check_eip7708_8246_destruct.go`)

Executed against `vendor/go-ethereum` via:

```bash
cd vendor/go-ethereum && go run ../../items/210/probe/check_eip7708_8246_destruct.go
```

Exact output (exit code `0`):

```text
=== Section 1: Destroyed coinbase fee ordering & cross-tx persistence ===
  [PASS] C1 (Prague): self-SD & other-SD both burn coinbase tip (gasUsed=58036/85741, coinbaseExist=false, benefBal=1000, logs=0)
  [PASS] C2 (Amsterdam self-SD coinbase + Tx1): bal0=646484 (1000+322742*2), nonce=0, code=0, slot5=0, logs0=1(Transfer), bal1=691484 (+15000*3)
  [PASS] C3 (Amsterdam other-SD coinbase): tip=2 -> coinbaseBal=816682(exist=true,logs=2); tip=0 -> coinbaseExist=false(EIP-161)
=== Section 2: Destroyed sender (tx.from) gas refund ===
  [PASS] S1 (Berlin contract sender): commit-SD burns refund (senderExist=false, benef=8000000); inner-reverted-SD keeps refund (senderBal=9436470, gasUsed=56353)
  [PASS] S2 (Amsterdam EIP-7702 delegated sender): EIP-6780 keeps sender alive, swept=45000000, refund=2843970, logs=1(Transfer)
=== Section 3: EIP-7708 log filtering & multi-destruct no-burn check (Amsterdam) ===
  [PASS] L1 (Amsterdam multi-destruct & filters): addrA=0xc1e45641(bal=111) > addrB=0x76C745C1(bal=77); exact 4 Transfer logs, 0 Burn logs, zero-val & self-CALL & self-SD omitted
=== Section 4: Same-tx EIP-8246 survivor storage wipe (fresh vs synthetic pre-storage) ===
  [PASS] W1 (Amsterdam fresh survivor): bal=500, nonce=0, code=0, slot1=0x00, storageRoot=EmptyRootHash
  [CONFIRMED SPLIT] W2 (Amsterdam synthetic pre-storage): bal=150, nonce=0, code=0, K2=0x00, BUT geth retains stale K1=0xbeef (storageRoot=0x02dffd0c9faf != EmptyRootHash)
ALL CHECKS PASSED
```

### Fuzzing vectors

- **F1 (Amsterdam destroyed `coinbase` fee preservation & same-block Tx 1 accumulation — convergence test):**
  - **Pre-state:** Amsterdam fork (`baseFee = 10`). `sender` (`0x10..01`, `nonce = 0`, `balance = 1 ETH`); `coinbase = CREATE(sender, 0)` absent (variant b: pre-funded with `balance = 5, nonce = 0, code = ∅`); `beneficiary = 0x20..02` absent.
  - **Trigger:** Block with `header.Coinbase = coinbase` and two txs: Tx 0 (`CREATE`, `value = 1000`, `tip = 2`, initcode `60aa60055530ff` for self-SD or `73<beneficiary>ff` for other-SD); Tx 1 (`CALL` to `beneficiary`, `value = 0`, `tip = 3`).
  - **Per-client expected outcome:** All 6 clients keep `coinbase` alive after Tx 0 (`nonce = 0, code = ∅, slot5 = 0`, `balance = 1000 + gasUsed0*2` on self-SD or `gasUsed0*2` on other-SD), emit `1` (`Transfer(sender, coinbase, 1000)`) or `2` (`+ Transfer(coinbase, beneficiary, 1000)`) EIP-7708 logs with `0` burn/fee logs, and end Tx 1 with `balance += gasUsed1*3`.
  - **Divergence claim:** None expected (`6/6` convergence regression test for `erigon#24880`/`#26095` and pre-Amsterdam vs Amsterdam parity).

- **F2 (Pre-Cancun destroyed `tx.from` gas refund vs Amsterdam EIP-7702 delegated sender — convergence test):**
  - **Pre-state:** Variant a (Berlin with EIP-3607 skipped / synthetic): `sender` has `balance = 10_000_000`, `code = 73<beneficiary>ff`. Variant b (Amsterdam): `sender` has `balance = 50_000_000`, `code = ef0100 || impl` where `impl` has `73<beneficiary>ff`.
  - **Trigger:** Variant a: Tx 0 (`to = sender`, `gas = 200_000`, `gasPrice = 10`) succeeding vs inner-reverted via `router -> helper -> CALL(sender) -> REVERT`. Variant b: Tx 0 (`to = sender`, `gas = 500_000`, `gasFeeCap = 10`, `gasTipCap = 0`).
  - **Per-client expected outcome:** Variant a: all 6 delete `sender` (burning unused gas refund) when committed and refund `10_000_000 - gasUsed*10` when inner-reverted (`nethermind#16277`). Variant b: all 6 sweep `45_000_000` to `beneficiary`, keep `sender` alive with its gas refund and delegation code, and emit 1 `Transfer(sender, beneficiary, 45_000_000)` log.
  - **Divergence claim:** None expected (`6/6` convergence verification).

- **F3 (Single-tx Amsterdam EIP-8246 survivor storage wipe on synthetic pre-storage — 4-way split):**
  - **Pre-state:** Amsterdam fork. `sender` (`nonce = 0, balance = 1 ETH`); `target = CREATE(sender, 0)` pre-allocated with `{nonce: 0, balance: 100, code: ∅, storage[0x01]: 0xbeef}`.
  - **Trigger:** Tx 0 (`CREATE`, `value = 50`, `gas = 1_000_000`, initcode `5f60015561cafe60025530ff` — `SSTORE(1, 0); SSTORE(2, 0xcafe); ADDRESS; SELFDESTRUCT`).
  - **Per-client expected outcome:** `besu`, `erigon`, `nethermind` succeed with `balance = 150, nonce = 0, code = ∅, storage[1] = 0, storage[2] = 0, storageRoot = EMPTY_ROOT_HASH`; `geth` succeeds with `balance = 150` but **retains `storage[1] = 0xbeef`** (`storageRoot = 0x02dffd0c9faf...`, confirmed live in `W2`); `reth`/`evm2` succeeds with `balance = 150` but `AccountStatus::InMemoryChange` (`wiped = false`) **retains `storage[1] = 0xbeef`** in Reth's committed trie while `CacheDB` reads `0`; `ethrex` halts `CREATE` with EIP-7610 collision (`balance = 100`, `storage[1] = 0xbeef`, `0` Transfer logs).
  - **Divergence claim:** `stateRoot` splits 4 ways (`{besu, erigon, nethermind}` vs `geth`/`reth` vs `ethrex`) and `receiptsRoot` splits (`ethrex` omits the `Transfer(sender, target, 50)` log and fails tx status `0` vs `1`).

- **F4 (Multi-tx same-block Amsterdam EIP-8246 survivor + `CREATE2` recreate + `SLOAD` on synthetic pre-storage — adds Besu Bonsai split):**
  - **Pre-state:** Amsterdam fork. `factory` (`nonce = 1, balance = 1 ETH`); `target = CREATE2(factory, salt=0, initA)` pre-allocated with `{nonce: 0, balance: 100, code: ∅, storage[0x01]: 0xbeef}`.
  - **Trigger:** Same block, 3 txs: Tx 0 calls `factory` to `CREATE2(target)` with `initA = 30ff` (`ADDRESS; SELFDESTRUCT`); Tx 1 calls `factory` to `CREATE2(target)` deploying runtime code `600154600055` (`SSTORE(0, SLOAD(1))`); Tx 2 calls `target` directly.
  - **Per-client expected outcome:** `erigon` and `nethermind` read `SLOAD(1) == 0` in Tx 2 and leave `storage[0] = 0, storage[1] = 0`; `besu` Bonsai omits `storageToClear` in `getStorageValueByStorageSlotKey`, reading stale `0xbeef` in Tx 2 and writing `storage[0] = 0xbeef` (with EIP-2200 gas difference); `geth` retains `storage[1] = 0xbeef` and writes `storage[0] = 0xbeef`; `reth`/`evm2` reads `0` from `CacheDB` in Tx 2 (`storage[0] = 0`) while committing stale `storage[1] = 0xbeef` in Reth's trie; `ethrex` rejects Tx 0/Tx 1 `CREATE2` via EIP-7610.
  - **Divergence claim:** `stateRoot` and Tx 2 `gasUsed`/`receiptsRoot` diverge across `{erigon, nethermind}` vs `besu` vs `geth` vs `reth` vs `ethrex`.

- **F5 (Custom-chain EIP-7708 enabled without EIP-8246 — multi-destruct burn-log ordering & topic split):**
  - **Pre-state:** Custom chain config activating EIP-7708 (`Eip7708TransitionTimestamp = 0`) with EIP-8246 disabled (`Eip8246TransitionTimestamp = ∞`) — Variant a with EIP-8037 enabled, Variant b with EIP-8037 disabled. `factory` holds `balance = 1000`.
  - **Trigger:** Tx 0 deploys `C_hi` (`addr > C_lo`, `value = 111`, initcode `30ff`) then `C_lo` (`value = 222`, initcode `73<beneficiary>ff`) followed by `CALL(C_lo, value = 77)` (both retain residual burned balances).
  - **Per-client expected outcome:** `besu` emits `[Burn(C_lo, 77), Burn(C_hi, 111)]` sorted ascending with `BURN_TOPIC` (`0xcc16f5db...`) in both variants; `nethermind` emits `[Burn(C_hi, 111), Burn(C_lo, 77)]` in **insertion order** (and in Variant b emits `SelfDestructSignature = 0x4bfaba34...` instead of `0xcc16f5db...`, omitting coinbase priority fees from any destroyed-coinbase burn log). `geth`/`erigon`/`evm2`/`ethrex` cannot run EIP-7708 without EIP-8246 because burn-log logic was removed.
  - **Divergence claim:** `receiptsRoot` and `logsBloom` diverge between `nethermind` and `besu` on log order (and topic hash without EIP-8037).

## Conclusion

On canonical **Prague, Osaka, and Amsterdam** chains (without synthetic storage-bearing codeless nonce-0 accounts or decoupled EIP-7708/EIP-8246 custom schedules), all six execution clients **converge 6-of-6** across destroyed `coinbase` fee ordering and cross-tx survival (`erigon#24880`/`#26095`), destroyed `tx.from` gas refunds (`nethermind#16277`), EIP-7708 transfer-log emission and absence of burn logs (`geth 5131c031d`), and fresh EIP-8246 survivor storage clearing. Residual consensus divergences are confined to **`custom-chain`** (`F5`: Nethermind's insertion-order / legacy-topic burn logs when EIP-7708 is configured without EIP-8246) and **`synthetic-state`** (`F3`/`F4`: pre-existing storage retention on EIP-8246 survivors across `geth`, `reth`/`evm2` `df9d3445`, `ethrex` EIP-7610, and `besu` Bonsai multi-tx reads, where `erigon` and `nethermind` implement EIP-8246's full storage wipe cleanly).
