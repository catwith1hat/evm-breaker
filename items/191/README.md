---
status: source-code-reviewed
impact: contained
last_update: 2026-12-13
builds_on: [71, 175]
eips: [EIP-3675, EIP-7928]
splits: [geth, ethrex]
# main_md_summary: ethrex/main (`v33.0.0-149-g7d85e3fe8`) carries five unmerged storage/Engine-API/RPC defects: (1) `CanonicalChainCache::get(u64::MAX)` collides with `EMPTY_SLOT=u64::MAX` returning `Some(0x00..00)` (blocked from EVM `BLOCKHASH`); (2) `forkchoice_update_locked_with_head` borrows `&_guard` across detached `spawn_blocking`, releasing `fcu_lock` on HTTP cancellation mid-DB-commit; (3) witness (+ destructive prune) & BAL persist to RocksDB before block staging; (4) `install_overlay_for_reorg`/`abort_reorg` clear `disk_state_root` but leave `LatestBlockHeader::state_root_on_disk` stale (plus U1/U2/U4 known-bug tests); (5) `eth_simulateV1` unchecked `prev_timestamp + 12` wraps/panics (geth also wraps silently in Go). 1-vs-5 on Surfaces 1–4 (`ethrex`), 2-vs-4 on Surface 5 (`ethrex`, `geth`); `contained` (no deterministic L1 state-root split).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 191: ethrex/main unmerged v34.0.0 canonical-cache, FCU-lock, and pre-commit persistence bugs

## Summary

This item audits five unmerged Engine API, storage-cache, persistence-ordering, deep-reorg, and RPC simulation hardening defects present on `vendor/ethrex` (`main` @ `v33.0.0-149-g7d85e3fe8`) and cross-checks the equivalent invariants across all six execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`).

Normative anchors from `vendor/EIPs/EIPS/`:

- **EIP-3675 §"Fork choice rule"** (`vendor/EIPs/EIPS/eip-3675.md:134-136`): *"On each occurrence of a `POS_FORKCHOICE_UPDATED` event including the first one, the following actions **MUST** be taken: Consider the chain starting at genesis and ending with the head block nominated by the event as the canonical blockchain. Set the head of the canonical blockchain to the corresponding block nominated by the event."*
- **EIP-7928 §"Engine API"** (`vendor/EIPs/EIPS/eip-7928.md:317`): *"The EL MUST keep BALs available via `engine_getPayloadBodiesBy*V2` for at least `HISTORY_PRUNE_EPOCHS` (14299 epochs), the retention window of block bodies..."*

Source audit confirms **all five defects live on `ethrex/main`** (`1-vs-5` against the other five clients on Surfaces 1–4, plus `2-vs-4` on Surface 5 where `geth` also wraps `eth_simulateV1` timestamps silently in Go without panicking):

1. **Canonical-cache sentinel collision (`canonical_cache.rs:26, 74-80`)**: `EMPTY_SLOT = BlockNumber::MAX` (`u64::MAX`), and `CanonicalChainCache::get(number)` checks `(slot.0 == number).then_some(slot.1)` without excluding `EMPTY_SLOT`. Whenever slot `4095` (`u64::MAX % 4096`) is empty, `get(u64::MAX)` returns `Some(BlockHash::zero())`. Blocked from EVM `BLOCKHASH` by `block_number < vm.env.block_number`.
2. **FCU lock released across `spawn_blocking` on cancellation (`store.rs:5050-5283, 7949-8040`, `rpc.rs:3326`)**: `forkchoice_update_locked_with_head` borrows `_guard: &tokio::sync::MutexGuard<'_, ()>` on the async stack while `forkchoice_update_inner_with` runs the RocksDB commit on a detached `tokio::task::spawn_blocking` thread. Dropping the inline Axum HTTP handler future (e.g., on CL 8s timeout) immediately releases both `fcu_lock` mutexes while RocksDB mutation continues unlocked, leaves optimistic `latest_block_header` un-rolled-back, and triggers `AbortReorgGuard::drop -> abort_reorg()` during deep reorgs even as the detached commit writes the new canonical head and `DEEP_REORG_MARKER_KEY`.
3. **Pre-commit witness and BAL DB persistence (`blockchain.rs:7893-7930`, `store.rs:7376-7428`)**: Both `store_witness` (including destructive `cleanup_old_witnesses` pruning of older canonical witnesses) and `store_block_access_list_encoded` (whose errors are swallowed via `warn!`) commit to RocksDB *before* `store_block_with_depth_and_parent_root` succeeds, enabling orphaned BALs served directly by `snap/2` (`server.rs:3528-3553`), premature witness deletion, or blocks stored without their EIP-7928 BAL.
4. **Deep-reorg stale head state-root memo (`store.rs:11512-11547, 11644-11661, 17134, 17203`)**: `install_overlay_for_reorg` and `abort_reorg` replace `trie_cache` with a fresh empty cache and call `trie_commits.bump_epoch()` (clearing `disk_state_root`), but never clear `LatestBlockHeader::state_root_on_disk` (or `known_synced`), leaving `has_state_root_memoized` returning `true` for a wiped head root. Corroborated by three `#[ignore]`d known-bug tests (`store_reorg_known_bugs_tests.rs` U1/U2/U4) checked in on `main`.
5. **`eth_simulateV1` unchecked `u64` timestamp overflow (`blockchain/simulate.rs:194, 212`, `rpc/eth/simulate.rs:339, 357`)**: `prev_timestamp + 12` silently wraps in `[profile.release]` (downgrading `chain_config.fork(timestamp)` to pre-Shanghai/pre-Prague) and panics in debug/`release-fast` (`overflow-checks = true`).

**Impact classification: `contained`.** None of the five surfaces produces a deterministic EVM state-root split on a valid canonical L1 transaction or block; they are confined to storage/RPC/P2P hardening and local CL-EL HTTP cancellation/reorg-recovery hazards.

## Question

1. Does `ethrex`'s `CanonicalChainCache::get(u64::MAX)` sentinel collision reach EVM `BLOCKHASH` or consensus validation, or is it confined to `Store`/RPC lookups?
2. Under Engine API HTTP cancellation/timeout, can `ethrex` release `fcu_lock` while its RocksDB forkchoice commit is still executing, and how do the other five clients prevent concurrent/reordered FCU writes?
3. What happens in `ethrex` when block staging fails after `store_witness` / `store_block_access_list_encoded` have already committed to RocksDB, compared against block/BAL atomicity in the other five clients?
4. Do `install_overlay_for_reorg` and `abort_reorg` leave any head state-root memo stale, and what callers consume that memo?
5. How does each of the six clients handle `u64` overflow when auto-incrementing block timestamps (`+ 12`) in `eth_simulateV1`?

## Hypotheses

- **H1.** `CanonicalChainCache::get(u64::MAX)` returns `Some(BlockHash::zero())` whenever slot 4095 is empty, but EVM `BLOCKHASH` rejects `u64::MAX` before calling the store because `block_number < current_number` is unsatisfiable for `u64::MAX`.
- **H2.** `ethrex` is the only client whose FCU serialization guard is dropped on async HTTP future cancellation while its DB commit keeps running on a blocking pool thread; the other five clients serialize FCU on non-cancellable threads, synchronous locks, or a single actor loop.
- **H3.** `ethrex` commits witnesses (with destructive pruning) and BALs to RocksDB before block staging succeeds, violating atomicity invariants enforced by the other five clients.
- **H4.** `ethrex`'s `LatestBlockHeader::state_root_on_disk` memo assumes a canonical head's state is never evicted while it remains head, which breaks across `install_overlay_for_reorg` and `abort_reorg`.
- **H5.** `ethrex`'s unchecked `prev_timestamp + 12` in `eth_simulateV1` either panics (debug/`release-fast`) or silently wraps and downgrades hardfork selection (release), diverging from clients that check overflow explicitly.

## Findings

### geth

**Clean on Surfaces 1–4; shares silent `uint64` timestamp wraparound (without panic) on Surface 5.**

- **Canonical lookup (Surface 1)**: `HeaderChain.GetCanonicalHash(number uint64)` (`vendor/go-ethereum/core/headerchain.go:471-473`) reads directly from `rawdb.ReadCanonicalHash(hc.chainDb, number)` — no fixed-size ring buffer and no `MaxUint64` sentinel. `numberCache` (`headerchain.go:66`) maps `common.Hash -> uint64` via LRU.
- **FCU serialization (Surface 2)**: `ConsensusAPI.forkchoiceUpdated` (`vendor/go-ethereum/eth/catalyst/api.go:300-305`) holds `api.forkchoiceLock.Lock(); defer api.forkchoiceLock.Unlock()` synchronously across `chain.SetCanonical(block)` (`api.go:420`). Go does not preemptively unwind a goroutine on HTTP `ctx.Done()`, so client disconnect never drops `forkchoiceLock` mid-commit.
- **BAL/block atomicity (Surface 3)**: `BlockChain.writeBlockWithState` (`vendor/go-ethereum/core/blockchain.go:1752-1771`) calls `rawdb.WriteBlock(batch, block)` (`core/rawdb/accessors_chain.go:737-745`), which writes body, header, and `WriteAccessList(db, hash, number, accessList)` inside the same atomic `ethdb.Batch` alongside receipts and preimages; `batch.Write()` failure aborts via `log.Crit`.
- **Head state & reorg (Surface 4)**: No stale `state_root_on_disk` memo decoupled from trie layer eviction; `SetCanonical` updates head atomically under `bc.chainmu`.
- **`eth_simulateV1` timestamp (Surface 5 — silent wrap)**: `simulator.sanitizeChain` (`vendor/go-ethereum/internal/ethapi/simulate.go:627, 643`) computes `t = prevTimestamp + timestampIncrement` (`timestampIncrement = 12`) using unchecked Go `uint64` addition. Passing block 1 `time: 0xfffffffffffffff5` and omitting block 2 `time` silently wraps to `1` (`< prevTimestamp`) without panicking, bypassing the `t <= prevTimestamp` guard (which runs only in the `else` branch at line 647) and downgrading `IsShanghai`/`IsCancun` in `makeHeaders` (`simulate.go:676-690`).

### besu

**Clean across all five surfaces.**

- **Canonical lookup (Surface 1)**: `DefaultBlockchain.getBlockHashByNumber(long number)` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/chain/DefaultBlockchain.java:621-623`) delegates to `blockchainStorage.getBlockHash(number)`, returning `Optional<Hash>` with no sentinel collision.
- **FCU serialization (Surface 2)**: `EngineForkchoiceUpdatedV1` extends `OrderedExecutionJsonRpcMethod` (`vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/methods/OrderedExecutionJsonRpcMethod.java:38-83`), submitting FCU calls to `EngineCallSequencer` on a single dedicated Vertx thread in arrival order. On `cf.get(30_000L)` timeout (`lines 98-105`), the HTTP worker returns `TIMEOUT_ERROR` without cancelling or releasing the sequencer thread — the FCU completes serially before the next FCU starts.
- **BAL/block atomicity (Surface 3)**: `DefaultBlockchain.appendBlockHelper` (`DefaultBlockchain.java:782-805`) writes header, body, `updater.putBlockAccessList(hash, bal)`, receipts, TD, and canonical index inside one atomic `BlockchainStorage.Updater` transaction (`updater.commit()`), populating `blockAccessListCache` only after commit.
- **Head state & reorg (Surface 4)**: `EngineForkchoiceUpdatedV1.dependsOnEarlierCalls` (`EngineForkchoiceUpdatedV1.java:121-123`) queries `worldStateArchive.isWorldStateAvailable(...)` directly; no uninvalidated head-state memo across reorg aborts.
- **`eth_simulateV1` timestamp (Surface 5)**: `BlockStateCalls.fillBlockStateCalls` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/transaction/BlockStateCalls.java:75-108`) adds `SLOT_DURATION_SECONDS = 12` to Java signed `long`, then unconditionally validates `if (timestamp <= currentTimestamp)` in `add()` (`line 100`), rejecting signed overflow with `BlockStateCallError.TIMESTAMPS_NOT_ASCENDING`.

### erigon

**Clean across all five surfaces.**

- **Canonical lookup (Surface 1)**: `rawdb.ReadCanonicalHash` (`vendor/erigon/db/rawdb/accessors_chain.go:50-59`) queries MDBX `kv.HeaderCanonical` directly with big-endian encoded `number`, returning `(common.Hash{}, nil)` on miss — no sentinel slot array.
- **FCU serialization (Surface 2)**: `EngineServer.forkchoiceUpdated` (`vendor/erigon/execution/engineapi/engine_server.go:918, 955-956`) acquires `e.lock.Lock(); defer e.lock.Unlock()` synchronously across `HandleForkChoice`. Client disconnect does not release the mutex mid-mutation.
- **BAL/block atomicity (Surface 3)**: `InsertBlocks` (`vendor/erigon/execution/execmodule/inserters.go:175-189`) writes header, TD, body, and `rawdb.WriteBlockAccessListBytes(blockOverlay, blockHash, height, blockAccessListBytes)` into the same `blockOverlay` (flushed atomically to MDBX) in header → body → BAL order, and propagates any BAL write error immediately.
- **Head state & reorg (Surface 4)**: MDBX transactional domains and staged unwinds keep canonical headers and state synchronized without a decoupled head-state-on-disk memo.
- **`eth_simulateV1` timestamp (Surface 5)**: `sanitizeSimulatedBlocks` (`vendor/erigon/rpc/jsonrpc/eth_simulation.go:419, 438, 454-460`) explicitly calls `nextTimestamp(prev)` using `math.SafeAdd(prev, timestampIncrement)`, returning `invalidBlockTimestampError("block timestamp overflows after %d", prev)` on overflow.

### evm2

**Clean across all five surfaces (`vendor/reth` + `vendor/evm2`).**

- **Canonical lookup & `BLOCKHASH` (Surface 1)**: `InMemoryCanonicalBlocks` (`vendor/reth/crates/chain-state/src/in_memory/blocks.rs:431-452`) stores canonical hashes in `numbers: BTreeMap<BlockNumber, B256>` (no ring buffer, no `u64::MAX` sentinel); `CanonicalInMemoryState::hash_by_number` (`canonical.rs:407-409`) returns `Option<B256>`. In `vendor/evm2/crates/evm2/src/interpreter/instructions/block.rs:10-21`, `blockhash` uses `block_env().number.checked_sub(*number)` and returns `Word::ZERO` whenever `diff == 0 || diff > BLOCK_HASH_HISTORY` or `checked_sub` is `None`.
- **FCU serialization (Surface 2)**: `EngineApiTreeHandler` (`vendor/reth/crates/engine/tree/src/tree/mod.rs:741-785`) is a single-actor loop pulling `BeaconEngineMessage::ForkchoiceUpdated` sequentially from an mpsc channel and running `self.on_forkchoice_updated(state, payload_attrs)` to completion before reading the next message. Dropping the caller's oneshot receiver (`tx.send(...)` at `line 781`) merely increments `failed_forkchoice_updated_response_deliveries` — it cannot cancel or unlock an in-flight FCU.
- **BAL/block atomicity (Surface 3)**: During `newPayload` (`vendor/reth/crates/engine/tree/src/tree/insert.rs:511-521`), `RocksDBBalStore::insert` (`crates/storage/provider/src/bal/rocksdb.rs:159-162`) writes **only to an in-memory buffer**. Disk flush occurs in `PersistenceService` (`crates/engine/tree/src/persistence.rs:180-214`) exclusively for canonical blocks via `bal_store().flush(&canonical_blocks)?` (propagating errors via `?` so no persisted block lacks its BAL) before `provider_rw.save_blocks(&input)?; provider_rw.commit()?;`, and `bal_store().prune(block_number)` runs strictly *after* `provider_rw.commit()?` (`lines 232-236`).
- **Head state & reorg (Surface 4)**: `InMemoryBlocks` updates canonical/non-canonical maps and head pointers atomically under a single `RwLock` (`canonical.rs:54-56`); no stale head-state memo survives reorg/eviction.
- **`eth_simulateV1` timestamp (Surface 5)**: `sanitize_chain` (`vendor/reth/crates/rpc/rpc-eth-types/src/simulate.rs:244-249, 274-279`) uses `prev_timestamp.checked_add(timestamp_increment)`, returning `EthSimulateError::BlockTimestampInvalid` on overflow.

### ethrex

**Confirmed 5 unmerged defects on `main` (`v33.0.0-149-g7d85e3fe8`).**

1. **Canonical-cache `u64::MAX` sentinel collision (`vendor/ethrex/crates/storage/canonical_cache.rs:23-26, 54, 69-80`)**:
   - `CANONICAL_HASH_SLOTS = 4096`; `const EMPTY_SLOT: BlockNumber = BlockNumber::MAX;` (`line 26`); all slots initialize to `(EMPTY_SLOT, BlockHash::zero())` (`line 54`).
   - `get(&self, number: BlockNumber)` (`lines 74-80`) reads `self.slot(number)` (`number % 4096`, so `u64::MAX` maps to slot `4095`) and returns `(slot.0 == number).then_some(slot.1)` with **no `number == EMPTY_SLOT` guard** (contrasting with `encode_number` at `lines 251-258`, which explicitly guards `safe`/`finalized` sentinels `u64::MAX` and `u64::MAX - 1`).
   - Whenever slot `4095` is empty (from startup until block `4095` is cached, and again after any `remove`/`invalidate` covering height `4095 + 4096*k`), `Store::get_canonical_block_hash(u64::MAX)` (`store.rs:4780`), `get_canonical_block_hash_sync(u64::MAX)` (`store.rs:5612`), and `canonical_hash_in(..., u64::MAX)` (`store.rs:3197`) all return `Ok(Some(H256::zero()))`.
   - **Containment**: EVM `OpBlockHashHandler` (`crates/vm/levm/src/opcode_handlers/block.rs:43-49`) guards `block_number < vm.env.block_number && vm.env.block_number - block_number <= LAST_AVAILABLE_BLOCK_LIMIT`, which is mathematically false for `block_number == u64::MAX`. `StoreVmDatabase::get_block_hash` (`crates/blockchain/vm.rs:1463-1475`) also rejects `cur_number < block_number` on the header walk before the `get_canonical_block_hash_sync` fallback at `line 1486`. RPC callers (`eth_getBlockByNumber`, `eth_getBlockReceipts`, `eth_feeHistory`, `debug_traceBlockByNumber`) receive `Some(H256::zero())`, perform a spurious zero-hash header lookup returning `None`, and skip missing-canonical short-circuits; `debug_setHead("0xffffffffffffffff")` (`debug/set_head.rs:40-59`) bypasses its `"block ... not found"` check and passes `H256::zero()` into `apply_fork_choice`, which rejects `head_hash.is_zero()` (`fork_choice.rs:118-120`).
2. **FCU lock dropped across detached `spawn_blocking` on cancellation (`vendor/ethrex/crates/storage/store.rs:5050-5283, 7949-8040`; `crates/networking/rpc/rpc.rs:3325-3326`; `crates/blockchain/fork_choice.rs:901-921, 1048-1062`)**:
   - Auth-RPC awaits `engine_forkchoiceUpdatedV1..V4` inline inside the Axum HTTP handler (`rpc.rs:3326`).
   - `Store::forkchoice_update_locked_with_head` (`store.rs:7949-7995`) takes `_guard: &tokio::sync::MutexGuard<'_, ()>`, speculatively mutates `self.latest_block_header.update(new_head.clone())` at `line 7977` *before* DB commit, and awaits `self.forkchoice_update_inner_with(...).await` (`line 7987`).
   - `forkchoice_update_inner_with` (`store.rs:5050-5283`) spawns `tokio::task::spawn_blocking(move || { ... })` (`line 5070`) without moving an owned lock guard into the blocking closure, then `.await`s the `JoinHandle` (`line 5281`).
   - If the CL drops/cancels the HTTP request (e.g., on the standard 8-second Engine API timeout during I/O stall or deep reorg) at `.await`, Rust drops the future: (a) both `BlockWorkerChannel::fcu_lock` (`engine/fork_choice.rs:727`) and `Store::fcu_lock` (`fork_choice.rs:154`) **unlock immediately** while the blocking thread continues writing `CANONICAL_BLOCK_HASHES`, `CHAIN_DATA`, `STATE_HISTORY` pruning, `DEEP_REORG_MARKER_KEY`, and `self.canonical`; (b) `latest_block_header` is **never rolled back** (rollback at `store.rs:7991` runs only on `Err`); (c) post-commit publication (`commit_canonical`, `set_committed_head`, `set_safe_commit_root` at `lines 7997-8037`) never executes; (d) during deep reorgs (`fork_choice.rs:901-921`), `AbortReorgGuard::drop` runs `store.abort_reorg()` (`line 1057`), **wiping the overlay and replayed layers from `trie_cache` even as the detached blocking thread commits the new canonical branch and `DEEP_REORG_MARKER_KEY` to RocksDB**. An immediately following FCU #2 acquires both locks concurrently with FCU #1's detached thread, enabling `prev_finalized` double-pruning (`store.rs:5044-5045`), TOCTOU on `LatestBlockNumber`, and late-commit overwrite of a newer canonical head on disk.
3. **Pre-commit witness and BAL DB persistence (`vendor/ethrex/crates/blockchain/blockchain.rs:7893-7930`; `crates/storage/store.rs:7376-7428, 7496-7502`; `crates/networking/p2p/rlpx/connection/server.rs:3528-3553`)**:
   - After `validate_state_root` (`blockchain.rs:7853`), `add_block_pipeline_inner` calls `self.storage.store_witness(block_hash, block_number, w)?` (`line 7897`) and `self.storage.store_block_access_list_encoded(block_hash, encoded)` (`line 7912`, logging and swallowing any error at `line 7914`) **before** calling `self.store_block_with_depth_and_parent_root(...)` (`line 7918`).
   - `store_witness` (`store.rs:7386-7388`) commits directly to `EXECUTION_WITNESSES` AND executes `cleanup_old_witnesses(block_number)` (`lines 7391-7427`), advancing `oldest_witness_block_number` and irreversibly deleting older canonical witnesses (`<= block_number - 128`).
   - If `store_block_with_depth_and_parent_root` fails (`take_last_flush_error` at `store.rs:5933`, shutdown at `5938`, channel error at `5985`, or crash), the block is never stored, yet older witnesses were deleted and `EXECUTION_WITNESSES` / `BLOCK_ACCESS_LISTS` retain orphaned records. `snap/2` `build_snap2_bal_response_cancellable` (`server.rs:3528-3553`) reads `BLOCK_ACCESS_LISTS` directly without checking header existence (relying on the violated assumption *"a stored BAL implies the block was admitted post-Amsterdam"*), serving orphaned BALs for non-existent blocks. Conversely, if BAL write fails at `line 7912`, the error is swallowed and the block is committed without its EIP-7928 BAL.
4. **Deep-reorg stale head state-root memo & known overlay/side-fork bugs (`vendor/ethrex/crates/storage/store.rs:4933-4954, 11512-11547, 11644-11661, 17131-17134, 17198-17208, 17418-17435`; `crates/storage/store_reorg_known_bugs_tests.rs:1-415`)**:
   - `LatestBlockHeader::state_root_on_disk` (`store.rs:17134`) caches that the current head's state root exists, relying on the comment *"a head's state is not pruned while it is the head"* (`lines 17132-17133`), and is cleared **only** in `LatestBlockHeaderCache::update` (`line 17203`).
   - Both `install_overlay_for_reorg` (`store.rs:11512-11547`) and `abort_reorg` (`store.rs:11644-11661`) replace `self.trie_cache` with a fresh empty `TrieLayerCache` (discarding all in-memory diff layers for the current head above disk root `D`) and call `self.trie_commits.bump_epoch()` (clearing `TrieCommitMarker::disk_state_root` at `store.rs:2356`), **but neither clears `latest_block_header.state_root_on_disk` nor calls `forget_synced()`**.
   - After an aborted deep reorg (e.g., invalid competing branch triggers `AbortReorgGuard::drop -> abort_reorg`), `has_state_root(head.state_root)` is `false` while `has_state_root_memoized(head.state_root)` stays `true` — causing `eth_syncing` (`networking/rpc/eth/client.rs:220`) to falsely report `Synced`, breaking `debug_traceCall` (`tracing.rs:1053`), bypassing state checks in non-Engine `apply_fork_choice` (`fork_choice.rs:300`), and letting `fork_choice.rs:193` wrongly short-circuit a finalized ancestor FCU when empty blocks share `head.state_root`.
   - Corroborating evidence checked into `vendor/ethrex/crates/storage/store_reorg_known_bugs_tests.rs`: three `#[ignore]`d failing tests document **U1** (`lines 100-196`: side-fork below disk layer reads canonical disk state via `get_account_state_by_root` / `open_state_trie`, though `newPayload` guards `can_extend_state_root`), **U2** (`lines 339-415`: forkchoice reconciliation commit overwrites concurrent overlay install), and **U4** (`lines 269-312`: block layer install overwrites concurrent overlay install).
5. **`eth_simulateV1` unchecked `u64` timestamp overflow (`vendor/ethrex/crates/networking/rpc/eth/simulate.rs:339, 357`; `crates/blockchain/simulate.rs:55, 194, 212`; `Cargo.toml:58-84`)**:
   - Both RPC pre-sanitization (`rpc/eth/simulate.rs:339, 357`: `prev_timestamp += 12` / `prev_timestamp + 12`) and engine sanitization (`blockchain/simulate.rs:194, 212`: `prev_timestamp + SIMULATED_BLOCK_TIME`) perform unchecked `u64` addition on caller-controlled `blockOverrides.time`.
   - Under `[profile.dev]` and `[profile.release-fast]` (`Cargo.toml:83`, `overflow-checks = true`), an unauthenticated `eth_simulateV1` request with block 1 `time: 0xfffffffffffffff5` and block 2 omitted `time` **panics**.
   - Under `[profile.release]` (`Cargo.toml:58-61`, `overflow-checks` unset/false), it **silently wraps** (`u64::MAX + 12 == 11`), skipping the `time <= prev_timestamp` check (only in `Some(time)`) and downgrading `chain_config.fork(timestamp)` in `make_sim_header` (`blockchain/simulate.rs:243-308`) to pre-Shanghai/pre-Cancun/pre-Prague.

### nethermind

**Clean across all five surfaces.**

- **Canonical lookup (Surface 1)**: `BlockTree.FindCanonicalBlockInfo(ulong blockNumber)` (`vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BlockTree.cs:839-855`) loads `ChainLevelInfo` and returns nullable `BlockInfo?` — no sentinel slot collision.
- **FCU serialization (Surface 2)**: `EngineRpcModule.ForkchoiceUpdated` (`vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/EngineRpcModule.Paris.cs:32-80`) acquires `SemaphoreSlim _locker` (`WaitAsync(LockTimeout)`, releasing only in `finally` after `Handle` completes), and `ForkchoiceUpdatedHandler` (`Handlers/ForkchoiceUpdatedHandler.cs:298-327`) acquires synchronous `BlockTreeMutationLock` across `TryUpdateMainChain` and `ForkChoiceUpdated`.
- **BAL/block atomicity (Surface 3)**: `BlockTree.SuggestBlock` (`BlockTree.cs:538-548`) enqueues `_headerStore.InsertDeferred(header)`, `_blockStore.InsertDeferred(block)`, and `_balStore.InsertFromBlockDeferred(block)` onto an ordered deferred queue in strict header → body → BAL order (never writing BAL before header/body, and repairing missing parts on re-suggest at `lines 493-507`).
- **Head state & reorg (Surface 4)**: `ForkchoiceUpdatedHandler` (`line 305`) checks `stateReader.HasStateForBlock(newHeadHeader)` directly under `BlockTreeMutationLock`; no uninvalidated head-state memo across reorgs.
- **`eth_simulateV1` timestamp (Surface 5)**: `SimulateTxExecutor.Execute` (`vendor/nethermind/src/Nethermind/Nethermind.JsonRpc/Modules/Eth/SimulateTxExecutor.cs:204-205, 229-230, 262-265`) explicitly guards `if (lastBlockTime > ulong.MaxValue - _secondsPerSlot) return DefaultTimeOverflow(lastBlockTime);`, returning `ErrorCodes.BlockTimestampNotIncreased`.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 (reth) | ethrex | nethermind | Split |
|---|---|---|---|---|---|---|---|
| 1. Canonical hash cache `u64::MAX` | Direct `rawdb` read (safe) | `Optional<Hash>` (safe) | Direct MDBX read (safe) | `BTreeMap<BlockNumber, B256>` (safe) | **`EMPTY_SLOT = u64::MAX`, `get(u64::MAX) == Some(0x00..00)`** (blocked from `BLOCKHASH`) | Nullable `BlockInfo?` (safe) | 1-vs-5 (`ethrex`) |
| 2. FCU lock under HTTP cancellation | Sync `forkchoiceLock`, non-cancellable goroutine | Single-thread `EngineCallSequencer` | Sync `e.lock`, non-cancellable goroutine | Single-actor channel loop | **Borrows `&_guard` across detached `spawn_blocking` in inline Axum handler** | `SemaphoreSlim` + sync `BlockTreeMutationLock` | 1-vs-5 (`ethrex`) |
| 3. BAL / witness commit order | Single atomic `ethdb.Batch` | Single atomic `Updater.commit()` | Same `blockOverlay` / MDBX flush (header→body→BAL) | Mem buffer on insert; canonical flush before commit, prune after | **Witness (+ destructive prune) & BAL committed to DB *before* block staging; BAL error swallowed** | Ordered deferred queue (header→body→BAL) | 1-vs-5 (`ethrex`) |
| 4. Deep-reorg head state-root memo | No decoupled memo | Direct `isWorldStateAvailable` | Transactional MDBX domains | Single-`RwLock` `InMemoryBlocks` | **`state_root_on_disk` not cleared by `install_overlay_for_reorg`/`abort_reorg`; U1/U2/U4 `#[ignore]` bugs** | Direct `HasStateForBlock` | 1-vs-5 (`ethrex`) |
| 5. `eth_simulateV1` `prev_ts + 12` overflow | **Unchecked `uint64` wrap** (no panic) | Rejects (`TIMESTAMPS_NOT_ASCENDING`) | Rejects (`math.SafeAdd`) | Rejects (`checked_add`) | **Unchecked `u64` add: wraps in release (fork downgrade), panics in debug/`release-fast`** | Rejects (`DefaultTimeOverflow`) | 2-vs-4 (`ethrex`, `geth`) |

## Empirical tests

### Probe execution (`items/191/probe/check_ethrex_v34_gap.py`)

**Execution transparency:** No live execution-client binaries were executed in this audit (`status: source-code-reviewed`; full 6-client runtime differential fuzzing is deferred). The probe performs **38 static cross-client source-invariant checks** across all six pinned vendor trees plus **3 deterministic pure-Python logic models** (`M1` ring-buffer collision, `M2` `u64` timestamp overflow/fork-downgrade, `M3` stale `state_root_on_disk` state machine).

Command: `python3 items/191/probe/check_ethrex_v34_gap.py` (exit code `0`):

```text
=== Surface 4b: Missing LatestBlockHeader invalidation checks ===

  CONFIRMED  ethrex  install_overlay_for_reorg (store.rs:11512) never clears latest_block_header.state_root_on_disk or known_synced
  CONFIRMED  ethrex  abort_reorg (store.rs:11644) never clears latest_block_header.state_root_on_disk or known_synced
  CONFIRMED  ethrex  Cargo.toml:58 [profile.release] omits overflow-checks = true (release builds silently wrap u64 addition)

=== Deterministic Logic Models (pure Python, no live client execution) ===

  PASS  M1 (CanonicalChainCache): get(u64::MAX) == Some(0x00..00) on fresh cache
        slot = u64::MAX % 4096 = 4095; after block 4095 fill -> None;
        after remove(4095) -> Some(0x00..00) again; EVM BLOCKHASH guard blocks u64::MAX.

  PASS  M2 (simulate.rs timestamp + 12 overflow):
        prev=0xfffffffffffffff5 -> release wraps to 1 (< prev, pre-Shanghai); debug/release-fast panics.
        prev=0xffffffffffffffff -> release wraps to 11 (< prev, pre-Shanghai); debug/release-fast panics.

  PASS  M3 (deep-reorg stale head state-root memo):
        before abort: ground_truth=True,  has_state_root_memoized=True
        after  abort: ground_truth=False, has_state_root_memoized=True (STALE!),
                      disk_state_root=None (properly cleared by bump_epoch).

=== Summary ===
Total checks: 41  Failures: 0
```

### Fuzzing vectors

#### F1: `CanonicalChainCache::get(u64::MAX)` sentinel collision

- **Pre-state**: Fresh node at canonical height `N < 4095` (or any height after reorg/invalidation of height `4095 + 4096*k`, leaving ring slot `4095` holding `(EMPTY_SLOT, 0x00..00)`).
- **Trigger**:
  1. Direct store / RPC query for block number `0xffffffffffffffff` (`u64::MAX`): `debug_setHead("0xffffffffffffffff")` and `eth_getBlockByNumber("0xffffffffffffffff", false)`.
  2. EVM contract executing `PUSH32 0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff BLOCKHASH` (and `PUSH8 0xffffffffffffffff BLOCKHASH`) inside block `N`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`: canonical-hash lookup returns `None`/`0x00..00` miss; `debug_setHead` fails as block-not-found; EVM `BLOCKHASH` returns `0`.
  - `ethrex`: `Store::get_canonical_block_hash(u64::MAX)` returns `Ok(Some(0x00..00))`; `debug_setHead` skips `"block ... not found"` and hits `apply_fork_choice`'s `InvalidHeadHash` error; `eth_getBlockByNumber` performs a zero-hash DB lookup before returning `null`; EVM `BLOCKHASH` returns `0` (guarded by `block_number < vm.env.block_number`).
- **Divergence claim**: No state/receipts/requests/withdrawals root divergence; `ethrex` violates `Store::get_canonical_block_hash` contract (`Some(0x00..00)` vs `None`) and RPC error diagnostics (`contained`).

#### F2: Engine API FCU HTTP cancellation mid-`spawn_blocking` commit

- **Pre-state**: Synced Prague/Osaka node at canonical head `H_100` (with valid executed blocks `H_101a` and `H_101b` on competing forks, or a deep reorg branch `B_50..B_101` whose replay succeeded and reached `forkchoice_update_locked_with_marker`).
- **Trigger**: CL sends `engine_forkchoiceUpdatedV3(head = H_101a)` over Auth-RPC, then closes the HTTP socket (e.g., 8s timeout) while `forkchoice_update_inner_with`'s `spawn_blocking` thread is paused inside RocksDB write/commit (`store.rs:5070-5280`). Immediately send `engine_forkchoiceUpdatedV3(head = H_101b)`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`: FCU #1 finishes atomically under its lock/actor before FCU #2 begins; final canonical head on disk and in memory is `H_101b`.
  - `ethrex`: Dropping FCU #1's Axum future releases both `fcu_lock` mutexes immediately; FCU #2 acquires the locks and commits `H_101b`; FCU #1's detached `spawn_blocking` thread can commit *after* FCU #2, overwriting disk canonical head back to `H_101a` while `latest_block_header` remains `H_101b` (or racing `prev_finalized` to double-prune `STATE_HISTORY`). In the deep-reorg case, `AbortReorgGuard::drop` wipes `trie_cache` while disk commits the reorged canonical chain + `DEEP_REORG_MARKER_KEY`.
- **Divergence claim**: Local canonical-head split-brain between RocksDB and in-memory caches (and broken deep-reorg overlay state) on the affected `ethrex` node; requires local CL-EL HTTP cancellation timing rather than a consensus tx/block (`contained`).

#### F3: Pre-commit witness + BAL DB write followed by block-staging failure

- **Pre-state**: Amsterdam-activated node with `precompute_witnesses = true`, canonical head at block `200`, valid witnesses stored for blocks `73..=200`. Inject a staging failure (e.g., prior deferred `last_flush_error` or persist-worker channel shutdown) before importing valid Amsterdam block `B_201` with non-empty BAL `BAL_201`.
- **Trigger**: Submit `engine_newPayloadV5(B_201, BAL_201)`, then query `snap/2` `GetBlockAccessLists([hash(B_201)])` and `debug_executionWitness(73)`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`: Failed block import leaves neither an orphaned BAL nor pruned older witnesses; `GetBlockAccessLists` returns `None` for unstored `B_201`.
  - `ethrex`: `store_witness` (`blockchain.rs:7897`) commits `B_201`'s witness and runs `cleanup_old_witnesses(201)`, permanently deleting block `73`'s canonical witness; `store_block_access_list_encoded` (`line 7912`) commits `BAL_201`; `store_block_with_depth_and_parent_root` (`line 7918`) then fails and rolls back staging. `snap/2` (`server.rs:3545`) serves orphaned `BAL_201` for an unadmitted block while block `73`'s witness is lost.
- **Divergence claim**: No EVM state-root divergence; P2P `snap/2` / witness-retention / EIP-7928 storage-atomicity divergence on `ethrex` (`contained`).

#### F4: Stale `LatestBlockHeader::state_root_on_disk` after aborted deep reorg

- **Pre-state**: Synced node at canonical head `H_100` (`state_root = R_100`) residing in `trie_cache` above disk commit root `D_36` (`DB_COMMIT_THRESHOLD = 64`). Poll `eth_syncing` once so `has_state_root_memoized(R_100)` caches `latest_block_header.state_root_on_disk = Some(R_100)`.
- **Trigger**: Send `engine_forkchoiceUpdatedV3` targeting a deep-reorg branch `B_30..B_101` where `B_101` is execution-invalid. `reorg_apply_deep` calls `install_overlay_for_reorg` (wiping `H_100`'s layers from `trie_cache`), fails replay on `B_101`, and `AbortReorgGuard::drop` runs `store.abort_reorg()` (resetting `trie_cache` to empty while disk remains at `D_36`). Next call `eth_syncing`, `debug_traceCall` at `H_100`, or FCU to a finalized empty-block ancestor sharing `R_100`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`: Head state remains intact or unavailability is reported truthfully.
  - `ethrex`: `has_state_root(R_100)` is now `false`, yet `has_state_root_memoized(R_100)` returns `true` (stale `state_root_on_disk`). `eth_syncing` falsely reports `false` (Synced), `debug_traceCall` takes the `on_stored_state` path and errors opening the missing trie, and `fork_choice.rs:193` skips reorg if a finalized ancestor shares `R_100`.
- **Divergence claim**: No deterministic EVM state-root mismatch on valid canonical blocks; local sync/RPC/FCU state-availability divergence on `ethrex` (`contained`).

#### F5: `eth_simulateV1` `u64` timestamp `+ 12` overflow

- **Pre-state**: Post-Prague synced node at any head block `H` (`timestamp = 1750000000`).
- **Trigger**: Public JSON-RPC call `eth_simulateV1` with two `blockStateCalls`:
  - Block 1: `blockOverrides: { "time": "0xfffffffffffffff5" }` (`u64::MAX - 10`), `calls: []`
  - Block 2: `blockOverrides: {}` (omitted `time`), `calls: [{ "to": "<contract returning TIMESTAMP + PUSH0/PREVRANDAO/BLOBBASEFEE>" }]`
- **Per-client expected outcome**:
  - `besu`, `erigon`, `reth`/`evm2`, `nethermind`: Reject cleanly with a timestamp-ordering / overflow JSON-RPC error (`-38014` / `TIMESTAMPS_NOT_ASCENDING` / `BlockTimestampInvalid` / `BlockTimestampNotIncreased`).
  - `geth`: Silently wraps `0xfffffffffffffff5 + 12 -> 1` in Go `uint64` (`internal/ethapi/simulate.go:643`), simulating block 2 at `timestamp = 1` (pre-Shanghai/pre-Prague rules) without panicking.
  - `ethrex`: Panics in debug / `release-fast` builds (`overflow-checks = true`); silently wraps to `timestamp = 1` in `[profile.release]` (`Cargo.toml:58-61`), downgrading `chain_config.fork(1)` in `make_sim_header` (`blockchain/simulate.rs:243`).
- **Divergence claim**: Pure JSON-RPC (`eth_simulateV1`) divergence (`2-vs-4`, `ethrex` and `geth` vs the other four); never mutates canonical chain state (`contained`).

## Conclusion

All five unmerged `ethrex/main` (`v33.0.0-149-g7d85e3fe8`) defects are confirmed by direct source inspection across all six client trees and verified with static checks + pure-Python logic models in `items/191/probe/check_ethrex_v34_gap.py` (`41/41` checks passed). Surfaces 1–4 are strictly **1-vs-5 (`ethrex`)**, while Surface 5 (`eth_simulateV1` timestamp `+ 12` overflow) is **2-vs-4 (`ethrex`, `geth`)** because `geth` also performs unchecked `uint64` addition in `sanitizeChain` (wrapping silently without panicking).

Because none of the five defects causes a deterministic EVM state-root split on a valid canonical L1 transaction or block, the item is classified **`impact: contained`** with **`splits: [geth, ethrex]`** and **`status: source-code-reviewed`** (pending 6-client runtime differential execution). Among the five gaps, **Surface 2 (FCU lock dropped across detached `spawn_blocking` on HTTP cancellation)** and **Surface 4 (stale `state_root_on_disk` memo + U1/U2/U4 deep-reorg overlay bugs)** carry the highest operational severity for mainnet validators running `ethrex`, since CL timeouts or failed deep reorgs can desynchronize canonical DB state from in-memory caches until restart/resync.
