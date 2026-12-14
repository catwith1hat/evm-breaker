---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [52, 58, 81, 84, 141, 147, 154, 157, 163, 165, 191]
eips: [EIP-161, EIP-1153, EIP-2200, EIP-2929, EIP-3651, EIP-6780, EIP-7702, EIP-7708, EIP-7928, EIP-8037]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 198: ethrex LEVM canonical speculative replay (WarmedTx), SlotEntry/TcoSlotCache, inline TransientStorage, and FlatStateCache

## Summary

Line-by-line source audit of five performance-critical execution and caching subsystems landed in `ethrex` (`v33.0.0-149-g7d85e3fe8`, Dec 6–13, 2026), cross-referenced against all five peer execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`):

1. **Canonical speculative replay (`WarmedTx::holds()` / `WarmedTx::apply()`)**, `has_evicted_current_accounts` eviction latching, 8192-bit blocked-Bloom `SpeculativeSlotIndex`, and `base_is_parent_store` zero-store-probe invariants.
2. **4-slot `TcoSlotCache` + 48-byte `SlotEntry`** (`tx_epoch`, `flags`, `journal_epoch`, `original_idx`) and out-of-line `Substate::tx_originals` rollback.
3. **8-slot inline `TransientStorage` + `transient_journal_epoch`** deduplication and `op_tstore` TCO dispatch.
4. **Empty-EOA positive-value `CALL` frame elision** (`elide_value_transfer_call`) across Prague/Osaka and Amsterdam (EIP-161, EIP-7702, EIP-7708, EIP-7928, EIP-8037).
5. **Persistent cross-block `FlatStateCache`** (`wipe_gen` invalidation, 64-block `UndoBlock` ring, `ForkOverlay` reorg isolation, and BAL `normalize_access_list`).

**Verdict (`impact: none`)**: Source inspection finds no consensus soundness gap in any of the five subsystems at `v33.0.0-149-g7d85e3fe8`. Every fast path is gated by explicit read-dependency checks, monotonic generation/epoch fences, RAII pointer-invalidation guards, or safe miss-on-uncertainty fallbacks. Six executable F-vectors (`F1`–`F6`) are queued for differential fuzzing to establish runtime equivalence across all six clients.

## Question

Do `ethrex`'s five LEVM/blockchain acceleration layers (`WarmedTx` speculative replay, 48B `SlotEntry`/`TcoSlotCache`, 8-slot inline `TransientStorage`, empty-EOA `CALL` frame elision, and persistent `FlatStateCache`) admit any execution, gas, receipt, BAL, or state-root divergence against `geth`, `besu`, `erigon`, `evm2`/`reth`, and `nethermind` under Prague, Osaka, or Amsterdam rules?

## Hypotheses

- **H1 (`WarmedTx` read-dependency / coinbase / Bloom / `base_is_parent_store` soundness)**: Replaying ~78% of pre-Amsterdam mainnet transactions without re-execution or parent-store probes could accept a stale capture if: (a) a pre-slot mempool capture warmed under `parent.coinbase` misses an EIP-3651 cold-vs-warm OOG on `header.coinbase`; (b) a balance rebase violates EIP-161 emptiness (`balance == 0` flip), sender affordability, or `U256` overflow; (c) an account evicted after `SELFDESTRUCT` escapes `holds_inner` via `skip_initial_on_miss`; or (d) `SpeculativeSlotIndex` Bloom races or `OverlayDb` reads violate `base_is_parent_store`.
- **H2 (`SlotEntry` / `TcoSlotCache` / `tx_originals` rollback)**: Co-locating warmth, `HAS_ORIGINAL`, and `original_idx` in a 48-byte `SlotEntry` alongside a 4-entry raw-pointer `TcoSlotCache` could leak stale pointers across `CALL`/`DELEGATECALL`/`CREATE`/`REVERT`/`SELFDESTRUCT` or trigger a `revm 84fe60ca`-class reverted-warm `original_value` gas/refund mismatch under EIP-2200/EIP-2929.
- **H3 (`TransientStorage` 8→9 spill and `transient_journal_epoch` reuse)**: Spilling from the 8-slot inline array to `SeededHashMap` mid-frame, eliding `clear_last_slot()` in TCO `op_tstore`, or reusing `transient_journal_epoch` across nested `push_backup`/`commit_backup`/`revert_backup` could drop an undo entry and violate EIP-1153 ("If a frame reverts, all writes to transient storage that took place between entry to the frame and the return are reverted, including those that took place in inner calls", `vendor/EIPs/EIPS/eip-1153.md:62`).
- **H4 (Empty-EOA positive-value `CALL` frame elision)**: Bypassing `CallFrame` allocation on positive-value `CALL` to empty code could mis-handle the 2300 gas stipend, EIP-161 touch/transfer (`vendor/EIPs/EIPS/eip-161.md:22-32`), EIP-7708 transfer logs (`vendor/EIPs/EIPS/eip-7708.md:30`), EIP-7928 BAL recording (`vendor/EIPs/EIPS/eip-7928.md:103`), EIP-8037 new-account state gas and LIFO spill repayment (`vendor/EIPs/EIPS/eip-8037.md:114`), or EIP-7702 delegated EOAs whose delegate has empty code (`vendor/EIPs/EIPS/eip-7702.md:139-166`).
- **H5 (`FlatStateCache` cross-block `wipe_gen` and reorg `ForkOverlay`)**: A `SELFDESTRUCT`+`CREATE2` recreate across blocks, a `wipe_gen` wrap, a reorg through the 64-block `UndoBlock` ring / `ForkOverlay`, or Amsterdam `normalize_access_list` could serve stale pre-wipe storage slots or corrupted account roots.

## Findings

### geth

- **Speculative replay**: Pre-Amsterdam execution is strictly sequential (`vendor/go-ethereum/core/state_processor.go:69-140`). Parallel execution in `core/state_processor_parallel.go:65-91` returns `errPreAmsterdam` / `errNoAccessList` unless Amsterdam is active and a BAL is present; background prefetching warms reads only and never commits speculative tx outputs.
- **Storage slot cache & `original_value`**: `stateObject` keeps separate `originStorage`, `pendingStorage`, `dirtyStorage`, and `uncommittedStorage` maps (`core/state/state_object.go:220-297`). `SetState` (`228-239`) appends `journal.storageChange(addr, key, prev, origin)`, whose `revert` (`core/state/journal.go:584-586`) restores `dirtyStorage` without touching `originStorage`—immune to reverted-warm `original_value` corruption.
- **Transient storage**: `transientStorage` is a flat `map[transientStorageKey]common.Hash` (`core/state/transient_storage.go:34-55`). Every non-noop `SetTransientState` (`core/state/statedb.go:558-565`) journals `transientStorageChange` (`core/state/journal.go:601-603`) without inline spill or epoch dedup.
- **Empty-code `CALL`**: `EVM.Call` (`core/vm/evm.go:276-334`) runs `CreateAccount` + `Transfer` (EIP-161/EIP-7708), resolves code via `evm.resolveCode(addr)` (following EIP-7702 delegations first), and skips `evm.Run` when `len(code) == 0` (`314-317`), returning `gas.Exit(nil)` (full stipend + reservoir intact).
- **Persistent flat state**: `triedb/pathdb/difflayer.go:34-130` maintains an immutable parent-linked tree of `diffLayer`s keyed by state root (`states *StateSetWithOrigin`), isolating reorgs and `SELFDESTRUCT` wipes per root without wipe-generation counters.

### besu

- **Speculative replay**: `OptimisticConcurrentTransactionProcessor` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/parallelization/OptimisticConcurrentTransactionProcessor.java:71-130, 350-470`) executes transactions speculatively (and chains same-sender txs up to `MAX_CHAIN_LENGTH = 64`), validated on commit by `TransactionCollisionDetector` (`TransactionCollisionDetector.java:78-120`), which checks `wouldDropBeneficiaryDeletion`, account/slot collisions, and carried balance/nonce deltas against `blockAccumulator`.
- **Storage slot cache & `original_value`**: `JournaledAccount.getOriginalStorageValue` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/JournaledAccount.java:297-304`) queries the pre-tx backing `account.getStorageValue(key)` (or `ZERO` if `storageWasCleared || account == null`), completely separate from the per-frame `updatedStorage` map.
- **Transient storage**: `MessageFrame` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/frame/MessageFrame.java:379, 1829-1857`) stores EIP-1153 slots in `txContext.transientStorage()`, an `UndoMap<AddressStorageSlotKey, Bytes32>` (`TxContext.java:281`) rolled back via monotonic `undoMark` checkpoints.
- **Empty-code `CALL`**: `MessageCallProcessor.start` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/processor/MessageCallProcessor.java:113-190`) runs `transferValue(frame)` (including `getOrCreate`, balance updates, EIP-7928 touched accounts, and EIP-7708 `transferLogEmitter.emitTransferLog`) and always enters `CODE_EXECUTING` for non-precompiles rather than eliding the frame.
- **Persistent flat state**: `BonsaiWorldStateProvider` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/pathbased/bonsai/provider/BonsaiWorldStateProvider.java:44-150`) persists flat state keyed by path and uses stored `TrieLog` diffs (`getTrieLog`) to roll back or switch heads cleanly on reorgs.

### erigon

- **Speculative replay / MVCC**: Erigon uses per-block MVCC `VersionMap` (`vendor/erigon/execution/state/versionmap.go:265-325`) with immutable `originAccounts`/`originStorage`, per-address cell locks, and `sealed` transaction watermarks rather than zero-store-probe prewarmed replay.
- **Storage slot cache & `original_value`**: `TransactionState.GetCommittedState` (`vendor/erigon/execution/state/transaction_state.go:995-1003`) reads pre-tx committed storage independently of tx writes; `SetState` (`1666-1689`) pushes `journal.storageChange(addr, key, prev, commited)` so reverts delete or restore cells without disturbing committed origins.
- **Transient storage**: `transientStorage` (`vendor/erigon/execution/state/transient_storage.go:32-134`) uses an append-only slice per account that linearly scans up to `transientScanLimit = 32` slots before building `index map[TransientKey]int` (`126-132`). Because indices only append, `journal.transientStorageChange(addr, i, prev)` (`61`) stays index-stable across the slice-to-map promotion, and `restore` (`68-72`) writes back in-bounds values directly.
- **Empty-code `CALL`**: `EVM.call` (`vendor/erigon/execution/vm/evm.go:297-423`) resolves EIP-7702 code via `ResolveCode(addr, evm.chainRules.IsPrague)` (`333`), records BAL access (`347`), runs `CreateAccount` and `Transfer` (`386-405`), and only enters `evm.Run` when `code.Len() > 0` (`410-415`), skipping frame execution for empty code with full gas returned.
- **Persistent flat state**: `SharedDomains` (`vendor/erigon/db/state/execctx/domain_shared.go:224, 863-925`) stores temporal MDBX domains and handles reorgs via `Unwind(txNumUnwindTo, changeset)`, dropping in-memory state `[txNumUnwindTo, ∞)`, untouching commitment keys, and calling `invalidateCaches(txNumUnwindTo)` / `stageCacheUnwind`.

### evm2

- **Speculative replay (`reth`)**: `reth` implements an analogous pre-Amsterdam speculative reuse engine in `vendor/reth/crates/engine/tree/src/tree/payload_processor/reuse.rs` (`cfg_reuses_prewarm_results` gates on `!version.feature(EvmFeatures::EIP8037)` at `71-73`, invoked by `payload_validator.rs:1379-1441`). `PrewarmedTx::validate` (`reuse.rs:281-344`) validates every storage and account read against the live `State` DB (rather than skipping parent-store probes), classifies balance dependencies (`None` / `AtLeast(min)` / `Exact`, capped by `MAX_REBASED_BALANCE = u128::MAX` at `46, 391, 467-470`) via the `BalanceTracker` inspector (`965-1100`), rejects zero-balance flips (`388-390`) and destroyed/wiped accounts (`301-303`), and for txpool seeds uses synthetic `POOL_BENEFICIARY = 0x...beef0` (`51`) while rejecting any tx that hit OOG, executed `COINBASE`, or accessed either beneficiary (`146-150, 712-715, 988-995`) or would leave an EIP-161 empty beneficiary (`328-332`).
- **Storage slot cache & `original_value` (`evm2`)**: `StorageSlot` (`vendor/evm2/crates/evm2/src/evm/state/storage.rs:51-73`) wraps `Tracked<Word>` (immutable tx-boundary `original` + mutable `current`) and `is_warm`. `into_slot_inner` (`197-235`) seeds `is_warm` from `prewarm_set` (EIP-2930) and pushes `JournalEntry::StorageWarmed` on cold loads; `State::rollback` (`evm/state/mod.rs:891-933`) restores `slot.value.set_current(previous)` and clears runtime `is_warm` while preserving `original`—eliminating `revm 84fe60ca`-class bugs.
- **Transient storage (`evm2`)**: `State.transient_storage` is a `StorageKeyMap<Word>` (`evm/state/mod.rs:59, 839-876`). Every non-noop `tstore` pushes `JournalEntry::TransientStorageChange { address, key, previous }`, rolled back at `920-927`.
- **Empty-code `CALL` (`evm2`)**: `execute_call_message` (`vendor/evm2/crates/evm2/src/evm/mod.rs:1834-1876`) performs depth check, `state.transfer`, `log_eip7708_transfer`, and precompile dispatch, then returns `InstrStop::Stop` with full `message.gas_limit` and `message.reservoir` when `message.code.is_empty()` (`1864-1873`).
- **Persistent flat state (`reth`)**: `ExecutionCache` (`vendor/reth/crates/engine/execution-cache/src/cached_state.rs:954-1080`) maintains fixed-size sharded `FixedCache` tables for accounts, storage, and code, scoped per parent block hash via `SavedCache` (`payload_processor/mod.rs:509-575`) and invalidated/discarded on mismatched parents rather than replaying undo rings.

### ethrex

All five target surfaces were audited line-by-line in `vendor/ethrex`:

#### 1. Canonical speculative replay (`WarmedTx::holds()` / `WarmedTx::apply()` / `SpeculativeSlotIndex`)

- **Scope gate**: Canonical replay is enabled strictly pre-Amsterdam (`!is_amsterdam`, `!is_lstar`, `VMType::L1`, `NativeCrypto`, non-`FrameTransaction`, `bal.is_none()`, `!collect_witness`; `crates/vm/backends/levm/mod.rs:12660-12666`, `crates/blockchain/blockchain.rs:4742, 4767-4770`).
- **Read dependencies & balance rebasing**: `AccountReadCheck::matches_fields` (`levm/mod.rs:1975-2012`) enforces exact `code_hash`, `has_storage`, `exists`, `!destroyed`, and zero-vs-nonzero parity on `balance` and `nonce` (preserving EIP-161 emptiness, `EXTCODEHASH`, `EXTCODESIZE`, and `CALL_TO_EMPTY_ACCOUNT`), plus `exact_balance` (recorded on `BALANCE`, `SELFBALANCE`, `SELFDESTRUCT`, and failed affordability at `environment.rs:70`, `block.rs:182`, `system.rs:1062, 1275, 1585`), `min_balance` (`observe_balance_at_least`, `gen_db.rs:1763-1780`), `max_balance_increase` (`observe_balance_increase`, `gen_db.rs:1784-1799` guarding `U256` overflow), and `exact_nonce` (`sender`, `CREATE`/`CREATE2`, `increment_account_nonce`, and EIP-7702 authority validation before nonce comparison at `utils.rs:1013-1016`). `apply_warmed_account_write` (`gen_db.rs:1486-1543`) applies balance as a signed delta (`after - before`) and updates `nonce` only when `after.nonce != before.nonce` (which always has `exact_nonce == true`).
- **Coinbase & pre-slot mempool isolation**: `pay_coinbase` runs with `reads_paused = true` (`default_hook.rs:532-534`). Direct tx touches on `coinbase` reject capture whenever `coinbase == sender`, exact balance/nonce/slot was read, `code_hash != EMPTY`, `!exists`, zero balance, or nonce/storage changed (`levm/mod.rs:2140-2169`); otherwise `CoinbaseTouchCheck` enforces matching metadata and overflow safety (`2861-2910`). Pre-slot mempool warming (`prewarm.rs:631`) clones `parent.coinbase`; `prewarm_env_compatible` (`levm/mod.rs:2579-2621`, fork-checked at `seed_from_prewarmed_range_inner:7850-7855` and `blockchain.rs:4635-4637`) enforces EIP-3651 warm-coinbase isolation:

```rust
// vendor/ethrex/crates/vm/backends/levm/mod.rs:2608-2619
if header.coinbase != env.coinbase
    && (self.env_reads.used_coinbase
        || self.coinbase_touch.is_some()
        || self.account_reads.iter().any(|r| r.address == header.coinbase)
        || self.slot_reads.contains_address(header.coinbase)
        || self.cold_checked_addresses.contains(&header.coinbase))
{
    return false;
}
```

  Every cold-access OOG exit records `cold_checked_addresses` (`environment.rs:64, 283, 330, 383`; `system.rs:133, 1055, 1497`); warm-hit accesses on `env.coinbase` always load `get_account(env.coinbase)` and either set `coinbase_touch` or reject capture, while warm-OOG paths also OOG when cold. TCO fast paths (`tco_dispatch.rs:1707-1885`, `vm.rs:1149-1151`) bail to slow handlers whenever `db.tx_reads.is_some()`.
- **`SELFDESTRUCT`+`CREATE2` & `has_evicted_current_accounts` latch**: Destroyed prior-tx accounts fail `!destroyed` (`levm/mod.rs:2011`); clean same-tx ephemeral `CREATE`/`CREATE2`+`SELFDESTRUCT` (`!before.exists`, `AccountStatus::Destroyed`, empty post-state, pre-Amsterdam) emits zero writes while forcing `exact_balance = true, exact_nonce = true` and zero pre-tx storage (`2192-2253`). Every `current_accounts_state.remove` (`gen_db.rs:2359-2360, 2369-2370`), non-empty `initial_accounts_state` storage (`gen_db.rs:1122, 1315`), `l2_hook.rs:813`, and block-entry `latch_initial_accounts_divergence` (`levm/mod.rs:2651-2659, 12590`) latches `has_evicted_current_accounts = true`, forcing `holds_inner` (`2689`) to probe `initial_accounts_state`. Before publishing `any_destroyed` to `CommittedOverlay`, Core 0 flushes prior deferred writes (`12766-12782`) so `slot_cid < clear_cid` ordering holds.
- **`SpeculativeSlotIndex` 8192-bit blocked Bloom & `base_is_parent_store`**: The 128×64-bit Bloom filter (`SPEC_SLOT_BLOOM_WORDS = 128`, `levm/mod.rs:4120-4151`) is monotone per block (bits never cleared mid-block); `bloom_insert` executes `fetch_or(mask, Ordering::Release)` (`4214`) before shard insertion and `version.fetch_add(1, Ordering::Release)`, paired with `Acquire` loads in `bloom_might_contain` (`4221`). Any capture that observed a forwarded write forces `base_is_parent_store = false` (`17355-17356, 18133-18134`), as do multi-tx units (`tx_in_unit_idx > 0`) and `prior_overlay_cid.is_some()` (`17676-17683`). Setting `base_is_parent_store = true` over `OverlayDb` when `!forwarded` is sound because `OverlayDb` publishes only canonical post-tx mutations that remain resident in `current_accounts_state` or `initial_accounts_state` for the entire block.

#### 2. 4-slot `TcoSlotCache` + 48-byte `SlotEntry` + `tx_originals`

- `SlotEntry` (`crates/vm/levm/src/account.rs:27-35`) is statically asserted to 48 bytes and co-locates epoch-scoped flags with out-of-line original-value indexing:

```rust
// vendor/ethrex/crates/vm/levm/src/account.rs:27-35
pub struct SlotEntry {
    pub current: U256,
    pub tx_epoch: u32,
    pub flags: u32,
    pub journal_epoch: u32,
    pub original_idx: u32,
}
const _: () = assert!(size_of::<SlotEntry>() == 48);
```

- `db.begin_tx()` advances `tx_epoch` (skipping `0` and scrubbing both account maps on `u32::MAX` wrap; `gen_db.rs:923-940`), while `StateJournal::prepare_for_new_tx()` (`call_frame.rs:634-636`) resets `dedup_epoch = 1`.
- `TcoSlotCache` (`vm.rs:1063-1280`, `tco_dispatch.rs:4993-5062`) is guarded by RAII `TcoChainCleanupGuard`, which zeroes `db_ptr`, `cached_to_account`, `last_slot_ptr`, and `slot_cache_len = 0` on every TCO exit, bail, or unwind—guaranteeing complete invalidation across every `CALL`/`DELEGATECALL`/`CREATE`/`REVERT`/`SELFDESTRUCT`. Within a chain, `sload_warm_lookup`/`sstore_warm_pre_amsterdam` clear `last_slot_ptr` before mutable map probes, `op_warm_account_query` calls `clear_account_and_last_slot_ptr()` when `addr != to` (`tco_dispatch.rs:1911`), and `check_cancelled_cold` clears all slot pointers.
- `tx_originals` rollback (`vm.rs:351-411`, `gen_db.rs:2602-2685`): every first-time `SLOT_FLAG_HAS_ORIGINAL` pushes `SubstateJournalEntry::SlotOriginal(addr, key)`; `revert_backup_with_db` truncates `tx_originals.truncate(cp.tx_originals_len)` only when `db.is_some()` (`vm.rs:355-360`) while clearing `SLOT_FLAG_HAS_ORIGINAL` (`390-403`) and clearing `SLOT_FLAG_WARM` via `AccessedSlot` (`376-389`) for non-EIP-2930 slots (leaving EIP-2930 pre-warmed slots warm). This eliminates `revm 84fe60ca`-style reverted-warm `original_value` bugs.

#### 3. 8-slot inline `TransientStorage` + `transient_journal_epoch`

- `TransientStorage` (`crates/vm/levm/src/environment.rs:15-260`) stores up to `TRANSIENT_INLINE_CAP = 8` non-zero entries inline; zero writes to absent keys are no-ops (`160-162, 216-218`). The 9th distinct non-zero key triggers `spill_inline_to_overflow()`:

```rust
// vendor/ethrex/crates/vm/levm/src/environment.rs:225-238
fn spill_inline_to_overflow(&mut self) {
    let n = usize::from(self.inline_len).min(TRANSIENT_INLINE_CAP);
    if self.overflow.capacity() < 16 { self.overflow.reserve(16); }
    for entry in &self.inline[..n] {
        self.overflow.insert((entry.address, entry.key), (entry.value, entry.journal_epoch));
    }
    self.inline_len = TRANSIENT_SPILLED;
}
```

- `clear_for_pool` (`vm.rs:6363`) resets `inline_len = 0` unconditionally between pooled VMs.
- `op_tstore` (`tco_dispatch.rs:4510-4620`) safely omits `clear_last_slot()` because `TransientStorage` resides in `vm.substate`, disjoint from `vm.db`/`current_accounts_state`/`tco_cache`.
- `transient_journal_epoch` (`vm.rs:172, 300-366`) increments via `saturating_add(1)` on `push_backup`, `commit_backup`, `revert_backup_inner`, and `clear_transient_storage`; saturating at `u32::MAX` disables dedup (`epoch != u32::MAX`, `environment.rs:206`), and `restore_entry` resets `journal_epoch = 0` (`251`). No epoch-aliasing revert hazard exists.

#### 4. Empty-EOA positive-value `CALL` frame elision

- Guard (`crates/vm/levm/src/opcode_handlers/system.rs:1873-1901`):

```rust
// vendor/ethrex/crates/vm/levm/src/opcode_handlers/system.rs:1873-1901
} else if bytecode.as_ref().is_none_or(Code::is_empty)
    && ((!should_transfer_value && value.is_zero())
        || (should_transfer_value && code_address == to && callcode_target.is_none()))
    && !self.tracer.active && !self.opcode_tracer.active && !self.validation_observer.active
{
    ...
    if should_transfer_value && !value.is_zero() {
        self.elide_value_transfer_call(msg_sender, to, callcode_target, value)?;
    }
    self.current_call_frame.gas_remaining = new_gas_remaining;
    self.current_call_frame.stack.push(SUCCESS)?;
    if self.env.config.fork >= Fork::Amsterdam {
        self.repay_state_gas_spill()?;
    }
}
```

- Returns full `gas_limit` (including the 2300 stipend from `call_from_static_cost`) to `current_call_frame.gas_remaining`, executes `elide_value_transfer_call` (`1962-1979`: `state_journal` + BAL checkpoint/commit around `self.transfer`, then `add_call_eth_transfer_logs` for EIP-7708), pushes `SUCCESS`, and runs `repay_state_gas_spill()` on Amsterdam+ (`1899-1901`, matching `handle_return_call:2102-2104`).
- Calling an EIP-7702 delegated EOA whose delegate has empty code sets `code_address == auth_address != to` (while self-delegation loads 23-byte non-empty bytecode), so positive-value elision is skipped (`code_address == to` is `false`). Zero-value elision matches the non-elided path identically (`system.rs:1945`).

#### 5. Persistent `FlatStateCache`

- `SlotEntry` (`crates/blockchain/flat_state_cache.rs:287-296`, 88 bytes) tags each cached slot with `wipe_gen: u32`. `normalize_updates` (`2412-2508`) records a wipe whenever `removed || removed_storage` with `entry.wrote || prior_root != Some(EMPTY_TRIE_HASH)` (using merkleization-sourced `prior_storage_roots` so mid-block evictions cannot hide pre-existing storage). `apply_block` (`2553-2619`) bumps monotonic `next_wipe_gen` under an odd/even seqlock epoch; `u32::MAX` exhaustion triggers `clear_locked` and resets `next_wipe_gen = 1` (`2597-2603`).
- Reorgs use a 64-block (`UNDO_DEPTH`) / 32 MiB `UndoBlock` ring (`unwind_one`, `2694-2759`) and `ForkOverlay` (`overlay_for`, `2762-2787`; `storage_with_overlay`, `3471-3504`), which disables fills (`set_fills`, `3389-3392`), folds `UndoBlock` priors newest-to-oldest, overrides `wipe_gen`, and verifies `epoch_is` before and after reads:

```rust
// vendor/ethrex/crates/blockchain/flat_state_cache.rs:3487-3503
if !self.cache.epoch_is(self.epoch) { return None; }
let wipe_gen = match gen_override {
    Some(wipe_gen) => wipe_gen,
    None => match self.wipes.as_deref() { None => 0, Some(snap) => snap.gen_of(&address) },
};
let value = prior.filter(|entry| entry.wipe_gen == wipe_gen).map(|entry| U256(entry.value));
if !self.cache.epoch_is(self.epoch) { return None; }
value
```

- A concurrent `fill_slot` writing a higher `wipe_gen` before unwind degrades safely to a cache miss rather than a stale hit; lock poisoning clears the cache (`1400-1404`).
- On Amsterdam+ parallel BAL execution, `normalize_access_list` (`2510-2549`) omits `wipes` safely because EIP-6780/EIP-8246 restrict `SELFDESTRUCT` wipes to same-tx created contracts (which cannot hold pre-block storage), marks `AccountState::default()` as `ACCOUNT_ABSENT` (`344-356`), and evicts accounts (`None`) whenever `reported_root` is unavailable.

### nethermind

- **Speculative replay**: Pre-Amsterdam execution is sequential (`BlockProcessor.ParallelBlockValidationTransactionsExecutor.cs:58-68` delegates to `inner` whenever `!balManager.Enabled`). `BlockCachePreWarmer` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockCachePreWarmer.cs:40-120`) warms `PreBlockCaches` / `NodeStorageCache` reads only and does not replay speculative transaction receipts or state diffs into canonical execution.
- **Storage slot cache & `original_value`**: `PersistentStorageProvider` (`vendor/nethermind/src/Nethermind/Nethermind.State/PersistentStorageProvider.cs:49-150`) tracks EIP-1283/2200 originals in `_originalValues` keyed by `_originalsRound` (advanced every tx via `EndOriginalsRound`), paired with `_storageClearJournal` and `_clearOriginals` for safe revert rollback.
- **Transient storage**: `TransientStorageProvider` (`vendor/nethermind/src/Nethermind/Nethermind.State/TransientStorageProvider.cs:16-56`) inherits `PartialStorageProviderBase` journaled snapshot/restore and elides absent-slot zero writes via `SetZero` (`36-42`).
- **Empty-code `CALL`**: `EvmInstructions.Call.cs:309-334` implements an explicit EOA fast path (`codeInfo.IsEmpty && !TTracingInst.IsActive && !vm.IsTracingActions`, gated against EIP-8360 transient creates and opcode hooks) that pushes success before mutating balances, returns `gasLimitUl` (including stipend), transfers value, emits EIP-7708 `AddTransferLog<TEip7708>`, and calls `AddToBalanceAndCreateIfNotEmpty`.
- **Persistent flat state**: `PreBlockCaches` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/State/PreBlockCaches.cs:19-77, 235-248`) uses `SeqlockCache` for accounts and storage, tracks wiped contracts via `WipedContracts` (`BypassesStorageCache` until full clear past `MaxStorageWipesBeforeClear`), and clears caches completely on state-root mismatch in `PrepareFor(stateRoot)`.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|
| Pre-Amsterdam speculative tx replay | No (BAL-only Amsterdam) | Yes (`OptimisticConcurrentTransactionProcessor` + `TransactionCollisionDetector`) | No (MVCC `VersionMap` Block-STM) | Yes (`reth` `PrewarmResults` + `BalanceTracker`, live DB check) | Yes (`WarmedTx` + `SpeculativeSlotIndex`, zero-store-probe `holds()`) | No (read-warming `BlockCachePreWarmer` only) |
| Storage slot `original_value` & revert cache | Separate `originStorage` / `dirtyStorage` maps | `JournaledAccount` queries pre-tx backing account | `GetCommittedState` + `journal.storageChange` | `StorageSlot(Tracked<Word>, is_warm)` + `StorageWarmed` journal | 48B `SlotEntry` (`tx_epoch`/`flags`/`original_idx`) + `tx_originals` + `TcoSlotCache` RAII guard | `_originalValues` + `_originalsRound` + `_storageClearJournal` |
| EIP-1153 `TransientStorage` representation | `map[(addr, key)]Hash` + journal | `UndoMap` + `undoMark` | Append-only slice (<=32 linear) -> map + index journal | `StorageKeyMap<Word>` + `TransientStorageChange` | 8-slot inline -> `SeededHashMap` spill + `transient_journal_epoch` dedup | `PartialStorageProviderBase` + `SetZero` no-op elision |
| Empty-code positive-value `CALL` elision | Skips `evm.Run` after `resolveCode` + `Transfer` | Full frame (`MessageCallProcessor`) | Skips `evm.Run` after `ResolveCode` + `Transfer` | Skips `run_frame` after `transfer` + EIP-7708 log | `elide_value_transfer_call` (direct EOA only; skips 7702 empty delegate) | EOA fast path (`EvmInstructions.Call.cs:310-334`) |
| Cross-block flat cache & `SELFDESTRUCT` / reorg | `pathdb` root-keyed `diffLayer` tree | Bonsai flat DB + `TrieLog` rollback | `SharedDomains` MDBX + `Unwind(txNum)` | `ExecutionCache` (`SavedCache` per parent hash) | `FlatStateCache` (`wipe_gen` + 64-block `UndoBlock` ring + `ForkOverlay`) | `PreBlockCaches` (`SeqlockCache` + `WipedContracts` + `PrepareFor` clear) |

## Empirical tests

### Probe execution

Static source-invariant verification across all six client trees and executable state-machine models for `F1`–`F6` live in [check_ethrex_speculative_replay.py](probe/check_ethrex_speculative_replay.py). Running `python3 items/198/probe/check_ethrex_speculative_replay.py` exited `0`:

```text
[PASS] Source-invariant checks verified across all 6 clients (34 groups):
  - ethrex:WarmedTx ... nethermind:preBlockCaches (34/34 passed)
[PASS] Model 1 (F1/F2): WarmedTx prewarm_env_compatible, AccountReadCheck, 8192-bit Bloom monotonicity
[PASS] Model 2 (F3): SlotEntry tx_epoch/HAS_ORIGINAL + tx_originals revert + TcoSlotCache invalidation
[PASS] Model 3 (F4): 8->9 inline TransientStorage spill + transient_journal_epoch dedup & u32::MAX saturation
[PASS] Model 4 (F5): Empty-EOA positive-value CALL frame elision matrix (incl. EIP-7702 empty delegate)
[PASS] Model 5 (F6): FlatStateCache wipe_gen invalidation, 64-block UndoBlock unwind, ForkOverlay, u32::MAX clear
SUMMARY: 0 soundness divergences detected across all 5 audited ethrex subsystems.
```

### Fuzzing vectors (pending multi-client differential execution)

#### F1 — Pre-slot mempool `WarmedTx` under `header.coinbase != parent.coinbase` (EIP-3651 cold-access OOG)
- **Pre-state**: Prague/Osaka parent block `N-1` with `parent.coinbase = C_parent` (funded EOA); `C_actual` (funded EOA, `C_actual != C_parent`); contract `X` with bytecode `PUSH20 C_actual; BALANCE; STOP` (or `GAS; PUSH2 200; SUB; PUSH1 0... CALL` targeting `C_actual` with 500 gas left). Sender `S` funded with 1 ETH, nonce 0.
- **Trigger**: Pre-slot mempool prewarmer warms `tx0: S -> X` with tight `gas_limit` so `BALANCE(C_actual)` fails cold OOG (2600 > remaining >= 100) under `env.coinbase = C_parent`. Block `N` includes `tx0` with `header.coinbase = C_actual`.
- **Per-client expected outcome**: All six clients execute `BALANCE(C_actual)` at warm cost (100 gas, EIP-3651) and succeed. `ethrex` records `C_actual` in `cold_checked_addresses` (`environment.rs:64`), rejects the prewarmed capture in `prewarm_env_compatible` (`levm/mod.rs:2616`), and re-executes canonically; `reth` rejects via `result.stop.is_out_of_gas()` (`reuse.rs:990`).
- **Divergence claim**: None expected (all six agree on receipt status, `gas_used`, and `state_root`); tests that `ethrex` does not replay the OOG prewarm capture.

#### F2 — Cross-tx balance rebase, EIP-161 zero-transition, and `SELFDESTRUCT`+`CREATE2` eviction latch (`WarmedTx`)
- **Pre-state**: Prague/Osaka block with funded `S1`, `S2`, empty address `E` (`balance=0, nonce=0, code=empty`), prefunded future `CREATE2` address `D` (`balance=1 wei`), and factory `F`.
- **Trigger**: Same block contains: `tx0` (`S1` sends `1 wei` to `E` and `1 ETH` to `S2`); `tx1` (`S1 -> F` executes `CREATE2` at `D`, writes `SSTORE(1, 0xaa)`, and `SELFDESTRUCT(S1)`); `tx2` (`S2` sends `0.5 ETH` to `E` with `CALL` gas sized for non-empty vs empty target, and reads `BALANCE(D)`).
- **Per-client expected outcome**: All six clients charge `CALL_TO_EMPTY_ACCOUNT` on `tx0`, skip it on `tx2` (since `E` is now non-empty), observe `BALANCE(D) == 0`, and produce identical post-state. `ethrex` rejects `tx2`'s Wave-1 capture on both `zero_matches` for `E` (`levm/mod.rs:1994`) and `has_evicted_current_accounts` + `!destroyed` for `D` (`gen_db.rs:2370`, `levm/mod.rs:2831-2843`).
- **Divergence claim**: None expected; differential execution verifies `state_root` and `receipts_root` parity when `tx_idx` flushes evict `D`.

#### F3 — Reverted-warm `SSTORE` (`revm 84fe60ca`-class) across EIP-2930 and cold slots (`SlotEntry`/`TcoSlotCache`)
- **Pre-state**: Prague/Osaka contract `C` with pre-tx storage `slot[1] = 10`, `slot[2] = 20`; bytecode invokes self-`CALL` to inner helper that executes `SSTORE(1, 11); SSTORE(2, 22); REVERT`, then outer frame executes `SLOAD(1); SSTORE(1, 10); SSTORE(2, 25); STOP`.
- **Trigger**: EIP-2930/EIP-1559 tx `S -> C` with `access_list = [(C, [1])]` (slot 1 pre-warmed, slot 2 cold).
- **Per-client expected outcome**: All six clients revert inner `SSTORE`s, keep slot 1 warm (100 gas) while restoring slot 2 to cold (+2100 gas), and preserve `original_value = 10` for slot 1 (no-op 100 gas) and `original_value = 20` for slot 2 (2900 reset + 2100 cold). `ethrex` clears `SLOT_FLAG_HAS_ORIGINAL` + truncates `tx_originals` on revert (`vm.rs:359, 390-403`) and invalidates `TcoSlotCache` via `TcoChainCleanupGuard`.
- **Divergence claim**: None expected; verifies identical `gas_used`, refunds, and `state_root` across all six clients.

#### F4 — 8→9 inline `TransientStorage` spill across nested `CALL`/commit/`REVERT` (EIP-1153)
- **Pre-state**: Prague/Osaka contract `T` whose outer frame executes `TSTORE(k, k*10)` for `k = 1..8`, updates `TSTORE(1, 111)`, calls child 1 which executes `TSTORE(9, 90); TSTORE(2, 222); TSTORE(2, 223); RETURN`, updates `TSTORE(2, 224)`, calls child 2 which executes `TSTORE(2, 999); TSTORE(10, 1000); REVERT`, then writes `TLOAD(2)` and `TLOAD(9)` and `TLOAD(10)` to persistent storage `slot[0..2]` (plus a variant where outer frame itself reverts inside a wrapper `CALL`).
- **Trigger**: Transaction calling `T`.
- **Per-client expected outcome**: All six clients persist `slot[0] = 224`, `slot[1] = 90`, `slot[2] = 0` (and all zeros in the outer-revert variant). `ethrex` migrates all 8 `(value, journal_epoch)` entries in `spill_inline_to_overflow` (`environment.rs:225-238`) and bumps `transient_journal_epoch` on every `push_backup`/`commit_backup`/`revert_backup_inner`.
- **Divergence claim**: None expected; verifies `state_root` and `gas_used` equivalence across the 8→9 inline-to-overflow boundary.

#### F5 — Empty-EOA positive-value `CALL` elision vs. EIP-7702 empty delegate & Amsterdam EIP-7708/7928/8037
- **Pre-state**: Contract `M` funded with `1 ETH`; non-existent EOA `U`; EIP-7702 delegated EOA `D` (`0xef0100 || E_empty` where `E_empty` has empty code); self-delegated EOA `D_self` (`0xef0100 || D_self`).
- **Trigger**: Under both Prague and Amsterdam, `M` executes: (1) `CALL(gas=0, U, value=1 wei)` checking returned stipend + EIP-7708 log + EIP-8037 spill repayment; (2) `CALL(gas=10000, D, value=1 wei)`; (3) `CALL(gas=10000, D_self, value=1 wei)`.
- **Per-client expected outcome**: All six clients credit `U`, `D`, `D_self` by `1 wei`, return unused stipend, emit identical EIP-7708 `SYSTEM_ADDRESS` transfer logs (Amsterdam), record identical EIP-7928 BAL entries (including `E_empty`), and charge/repay identical EIP-8037 state gas. `ethrex` elides only (1) and takes full call frames for (2) (`code_address != to`) and (3) (23-byte non-empty code).
- **Divergence claim**: None expected; confirms `state_root`, `receipts_root`, and `block_access_list_hash` agreement.

#### F6 — Cross-block `FlatStateCache` `wipe_gen` invalidation & `ForkOverlay` reorg
- **Pre-state**: Pre-Cancun (or custom pre-EIP-6780 chain) block `B1` deploys contract `K` via `CREATE2` with `slot[1] = 0x11`, `slot[2] = 0x22`, warming both in `FlatStateCache`.
- **Trigger**: Block `B2` calls `SELFDESTRUCT` on `K`, re-deploys `K` via `CREATE2` writing only `slot[1] = 0x99`, leaving `slot[2] = 0`; sibling fork `B2'` built on parent `B1` reads `SLOAD(1)` and `SLOAD(2)` on `K`, followed by a reorg unwinding `B2` to `B1` and importing `B2'`.
- **Per-client expected outcome**: On `B2` child `B3`, all six clients read `slot[1] = 0x99, slot[2] = 0`; on `B2'`, all six read `slot[1] = 0x11, slot[2] = 0x22`. `ethrex`'s `FlatStateCache` increments `K`'s `wipe_gen` in `B2`, serves `B2'` via `ForkOverlay` (`overlay_for` + `storage_with_overlay`), and restores `B1`'s priors cleanly in `unwind_one`.
- **Divergence claim**: None expected; verifies cross-block `state_root` parity across `SELFDESTRUCT`+recreate and reorgs.

## Conclusion

Source-code review across all six execution clients confirms that `ethrex`'s five LEVM/blockchain acceleration layers (`WarmedTx` speculative replay + `SpeculativeSlotIndex`, 48B `SlotEntry`/`TcoSlotCache`, 8-slot inline `TransientStorage`, empty-EOA positive-value `CALL` frame elision, and persistent `FlatStateCache`) preserve consensus equivalence (`impact: none`) at `v33.0.0-149-g7d85e3fe8`. Every aggressive shortcut is paired with explicit soundness invariants (`AccountReadCheck::matches_fields`, `cold_checked_addresses`, `has_evicted_current_accounts`, `TcoChainCleanupGuard`, `tx_originals` + `SlotOriginal` rollback, `transient_journal_epoch` saturation, `code_address == to` elision gating, and monotonic `wipe_gen` + `ForkOverlay` seqlock double-checks). Vectors `F1`–`F6` remain queued for live 6-client differential fuzzing to advance this item from `source-code-reviewed` to `fuzzed`.
