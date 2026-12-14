---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [31, 37, 46, 47, 62, 70, 81, 183, 189]
eips: [EIP-161, EIP-684, EIP-2929, EIP-3651, EIP-6780, EIP-7610, EIP-7708, EIP-8037, EIP-8246]
splits: [reth, geth, ethrex]
# main_md_summary: Reth wipe-marker-free trie leaks parent storage on pre-Cancun/synthetic DestroyedChanged & payload-builder, and evm2 df9d3445 + geth finaliseAmsterdam retain pre-existing storage on EIP-8246 survivors; Reth prewarm-reuse, Besu EVM v2, and Besu pow2 UInt256 are sound.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 200: Reth speculative prewarm-reuse & wipe-marker-free sparse trie, and Besu EVM v2 / pow2 UInt256 arithmetic

## Summary

Cross-client audit of four H2-2026 execution rewrites in `reth`/`evm2` and `besu`, verified against all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) at the 2026-12-13 pins:

1. **Reth `--engine.prewarm-reuse` (`none`):** Opt-in (`default_value_t = false`) and automatically disabled under EIP-8037 (Amsterdam). `BALANCE_TRACKER_STEPS` hooks the exact 7 instructions that can read mutable block-env fields or balances (`BALANCE`, `SELFBALANCE`, `SELFDESTRUCT`, `COINBASE`, `TIMESTAMP`, `DIFFICULTY`/`PREVRANDAO`, `GASLIMIT`), while `env_differences` enforces strict equality on all other block/version fields (`number`, `basefee`, `difficulty`, `blob_basefee`, `slot_num`, `parent_hash`, `chain_id`, gas params). `AccountRead::compare`, `ReadSet::finish`, and `PrewarmedTx::validate` soundly guard zero-balance transitions (EIP-161 / `CALL` new-account gas), `MAX_REBASED_BALANCE (2^128 - 1)` overflow, `POOL_BENEFICIARY` aliasing (including `block.beneficiary == POOL_BENEFICIARY`), and EIP-3651 coinbase OOG.
2. **Reth wipe-marker-free sparse trie, `SynchronousStateRootJob`, `ExecutionCache`, & `evm2` `df9d3445` (`custom-chain`, `splits: [reth, geth, ethrex]`):**
   - **Pure 1-vs-5 `reth` split (`F1`):** Reth removed wipe markers from `HashedStorage`, `StorageTrieUpdates`, and `state_update_to_hashed_post_state`, relying on `zero_destroyed_account_storage` during serial `hashed_post_state`. Two uncontained paths bypass that guard on pre-Cancun blocks (including post-Merge Paris–Shanghai chains where inter-tx `SELFDESTRUCT` was live) or crafted state with storage on a codeless empty account: (a) `SparseTrieCacheTask::encode_account_leaf_value` (`sparse_trie.rs:1596-1609`) checks `storage_root == EMPTY_ROOT_HASH`, so destroying a contract with parent storage emits a zombie empty `TrieAccount` carrying the stale `storage_root` (contained on `newPayload` by `verified_sparse_outcome` serial fallback, but uncontained under `--engine.share-sparse-trie-with-payload-builder`); (b) `SynchronousStateRootJob` (active under `--engine.state-root-fallback` and **by default on hosts with `<= 4` CPU cores**) builds `HashedPostState::from_bundle_state` without `zero_destroyed_account_storage` (`payload_validator.rs:798-800`), and `StateRoot` only adds final `info == None` accounts to `prefix_sets.destroyed_accounts` (`trie.rs:359-375`) — leaking stale parent storage on same-block `SELFDESTRUCT -> CREATE2` (`DestroyedChanged`).
   - **Four-way Amsterdam EIP-8246 survivor split (`F2`, extending items #62 and #183):** On a synthetic storage-only pre-funded address `{nonce = 0, balance > 0, code = ∅, storage[K1] = V}`, same-tx `CREATE2 -> SSTORE -> SELFDESTRUCT(self)` splits clients 3-vs-1-vs-1-vs-1: `besu`, `erigon`, and `nethermind` wipe `K1` (`storageRoot == EMPTY_ROOT_HASH`); `ethrex` rejects `CREATE2` via EIP-7610 (`has_storage`); `geth`'s `finaliseAmsterdam` (`statedb.go:933-937`) constructs `o := newObject(s, obj.address, obj.origin)`, copying `obj.origin.Root` without wiping `K1`; and `evm2` `df9d3445` (`state/mod.rs:994-999`) sets `zero_loaded_only = survives && discards_storage()` (`storage.wiped = false`), causing `BlockState::commit_account` to emit `AccountStatus::InMemoryChange` (`was_destroyed() == false`), bypassing even `zero_destroyed_account_storage` and `ExecutionCache::insert_state` so `K1` survives in Reth's committed trie while `evm2`'s `CacheDB` reads `0`.
3. **Besu EVM v2 & `TransactionJournalV2` (`none`):** Experimental opt-in (`--Xevm-v2`, default `false`). Single-journal rollback (`TransactionJournalV2`), monotonic `storageEpoch`, per-depth `StacksV2` pooling, `STACK_TOP_BIASES` XOR dispatch in `runToHaltV2Untraced`, and zero-copy `inputDataFromCallerMemoryV2` maintain full parity with Besu v1 and the other five clients.
4. **Besu `UInt256.addMod` & `mulMod` power-of-two fast paths (`none`):** Active by default (`enableOptimizedOpcodes = true`) in both v1 and v2. Exhaustive bit-exact verification across all `k = 1..255` (including boundary limbs and `a + b >= 2^256` / `a * b >= 2^256` overflow) confirms exact mathematical equivalence (`0` mismatches in 139,074 modular vectors).

## Question

At the 2026-12-13 client pins, do any of the four execution-layer rewrites — (1) Reth `--engine.prewarm-reuse`, (2) Reth's wipe-marker-free sparse trie / `ExecutionCache` and `evm2` `df9d3445`, (3) Besu's EVM v2 (`--Xevm-v2`) single-journal interpreter, and (4) Besu's `UInt256.addMod`/`mulMod` power-of-two bitmask fast paths — introduce a cross-client consensus divergence on Prague, Osaka, Amsterdam, or custom/pre-Cancun chains?

## Hypotheses

- **H1 (Reth `--engine.prewarm-reuse` env & rebase soundness):** `BALANCE_TRACKER_STEPS` might miss block-env opcodes (`BASEFEE`, `BLOBBASEFEE`, `NUMBER`, `BLOCKHASH`, `SLOTNUM`, `ORIGIN`), or `AccountMatch::Rebase` might break `CALL` new-account gas, `SELFBALANCE`, EIP-7708 logs, EIP-161 empty deletion, or `POOL_BENEFICIARY` handling. *(Refuted — sound and default-off.)*
- **H2 (Reth wipe-marker-free sparse trie / `SynchronousStateRootJob` / `ExecutionCache`):** Removing wipe markers from `HashedStorage` and `compat.rs` causes stale parent storage to survive when an account with pre-existing storage is destroyed or destroyed-then-recreated (`DestroyedChanged`) on paths that do not invoke `zero_destroyed_account_storage`. *(Confirmed on pre-Cancun / custom chains and crafted state — `F1`.)*
- **H3 (`evm2` `df9d3445` EIP-8246 survivor storage wipe):** Skipping `storage.wipe()` (`zero_loaded_only`) for same-tx-created EIP-8246 survivors leaves pre-existing storage unwiped on `{nonce = 0, balance > 0, code = ∅, storage != ∅}`, splitting from reference clients (`besu`, `erigon`, `nethermind`) and diverging internally between `CacheDB` and Reth's committed trie / `ExecutionCache`. *(Confirmed on synthetic/custom Amsterdam state — `F2`, where `geth`'s `finaliseAmsterdam` also retains `obj.origin.Root`.)*
- **H4 (Besu EVM v2 parity):** `TransactionJournalV2` rollback, `StacksV2` per-depth reuse (unzeroed arrays), `STACK_TOP_BIASES` XOR dispatch, or `childCallFrameV2` zero-copy calldata might diverge from Besu v1 or the five other clients. *(Refuted — sound and default-off.)*
- **H5 (Besu `UInt256` pow2 `addMod`/`mulMod`):** `maskLow` limb masks, Java signed `long` (`Long.MIN_VALUE`), `a + b >= 2^256` / `a * b >= 2^256` wrapping, or `maskLow(0)`/`maskLow(256)` might yield wrong modular residues for `modulus = 2^k`. *(Refuted — exact for all reachable `1 <= k <= 255` and `m ∈ {0, 1}`.)*

## Findings

### geth

- **Prewarm / speculative reuse:** `statePrefetcher.Prefetch` (`vendor/go-ethereum/core/state_prefetcher.go:50-105`) executes transactions on `statedb.Copy()` strictly to warm caches and discards all state mutations; no speculative execution outputs are reused.
- **Storage wipe, destroy-recreate, & EIP-8246 (`F2` splitter):**
  - Pre-Amsterdam (`Finalise`, `vendor/go-ethereum/core/state/statedb.go:850-863`): destroyed or EIP-161-empty accounts are removed from `s.stateObjects`, recorded in `s.stateObjectsDestruct[addr]`, and marked via `s.markDelete(addr)`. If recreated in a later tx of the same block, `getStateObject` short-circuits to `nil` (`statedb.go:666-668`), `stateObject.GetCommittedState` returns `0` (`vendor/go-ethereum/core/state/state_object.go:202-205`), `markUpdate` sets `op.wipe = true` (`statedb.go:1656-1658`), and `Commit` wipes prior storage (`statedb.go:1288`). Thus geth handles `F1` (`DestroyedChanged`) cleanly.
  - **Amsterdam EIP-8246 (`finaliseAmsterdam`, `statedb.go:926-938`):** For a same-tx-created selfdestruct survivor (`!obj.Balance().IsZero()`), geth executes:
    ```go
    // vendor/go-ethereum/core/state/statedb.go:933-937
    if !obj.Balance().IsZero() {
        o := newObject(s, obj.address, obj.origin)
        o.setBalance(new(uint256.Int).Set(obj.Balance()))
        s.setStateObject(o)
        s.markUpdate(addr)
    }
    ```
    Because `newObject` (`state_object.go:95-105`) sets `o.data = *obj.origin` (without resetting `Root` to `EmptyRootHash` or adding `addr` to `stateObjectsDestruct`), if `obj.origin` carried pre-existing storage (`R_old != EmptyRootHash`, as in `F2`), `geth` retains `R_old` both during initcode (`CreateContract` at `statedb.go:731-737` does not wipe storage, item #62) and after EIP-8246 finalization, dropping even explicit `SSTORE(K1, 0)` writes made before `SELFDESTRUCT`.
- **Journal rollback:** Single flat `journal` (`vendor/go-ethereum/core/state/journal.go:55-130`) with `Snapshot()` / `RevertToSnapshot()` (`statedb.go:814-821`) and special RIPEMD-160 (`0x03`) empty-touch retention (`statedb.go:838-849,913-924`).
- **`ADDMOD` / `MULMOD`:** `opAddmod` and `opMulmod` (`vendor/go-ethereum/core/vm/instructions.go:173-183`) delegate directly to `holiman/uint256` (`z.AddMod`, `z.MulMod`), computing exact 512-bit intermediate results modulo `z`.

### besu

- **Prewarm / speculative reuse:** No speculative tx-output reuse; parallel execution is limited to EIP-7928 BAL workers (`BalConcurrentTransactionProcessor`).
- **Storage wipe, destroy-recreate, & EIP-8246 (reference behavior):** Both v1 (`AbstractWorldUpdater`) and v2 (`TransactionJournalV2.commitToParent`, `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/v2/worldstate/TransactionJournalV2.java:321-357`) explicitly propagate `storageCleared` (`target.clearStorage()`) on contract creation (`ContractCreationProcessor`) and on `SELFDESTRUCT` (`SelfDestructOperationV2`), including EIP-8246 survivors where nonce/code/storage are cleared while balance is preserved:
  ```java
  // vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/v2/worldstate/TransactionJournalV2.java:347-355
  if (account.storageCleared) {
    target.clearStorage();
  }
  account.slots.forEach(
      (key, slot) -> {
        if (account.isWritten(slot)) {
          target.setStorageValue(key.value, slot.current);
        }
      });
  ```
  Both `F1` and `F2` yield `storageRoot == EMPTY_ROOT_HASH`.
- **EVM v2 (`--Xevm-v2`, default OFF) & `TransactionJournalV2`:**
  - Opt-in flag `--Xevm-v2` defaults to `false` in `EvmOptions.java:39,87`, `EvmConfiguration.java:54-55` (`DEFAULT = new EvmConfiguration(32_000L, WorldUpdaterMode.STACKED, true, false)`), and `EvmToolCommandOptionsModule.java:147-153`. Rejects any non-1024 `evmstacksize` (`EvmConfiguration.java:74-78`).
  - `TransactionJournalV2` (`MainnetTransactionProcessor.java:388-393`) activates when `messageCallProcessor.runsOnEvmV2() && operationTracer.allowsJournal()`. A single flat undo log tracks `openUpdaters`, per-frame `mark`, and monotonic `storageEpoch` (`nextStorageEpoch()` never reused so reverted-epoch slots cannot alias recreated slots). `Slot.loggedAt >= innermostMark()` deduplicates per-frame writes; EIP-2930 `accessListSlots` bypass `SLOT_WARMED` logging so reverts preserve pre-warmed slots while runtime `warmUpStorage` logs `SLOT_WARMED` so reverts re-cool them.
  - `StacksV2` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/frame/StacksV2.java:33-127`) caches `long[4096]` arrays per call depth (`0..20`) in thread-local storage plus a 16-entry `deep` pool; every frame path — `completedSuccess` (`AbstractMessageProcessor.java:205`), `completedFailed` (`:230`), and `haltBeforeStart` (`:308-327`) — releases the stack via `frame.releaseStackV2()` (`MessageFrame.java:720-724`). Although arrays are not zeroed on reuse, all v2 operations bound reads by `stackTopV2` and zero upper limbs on partial loads (`CallDataLoadOperationV2.java:91-109`, `PushOperationV2.java:125-200`).
  - `EVM.runToHaltV2Untraced` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/EVM.java:576-786`) matches all 17 `STACK_TOP_BIASES` entries (`EVM.java:163-180`) with exact `base ^ op` XOR restores, and `childCallFrameV2` (`MessageFrame.java:293-326`) / `inputDataFromCallerMemoryV2` (`MessageFrame.java:630-641`) safely alias immutable caller memory while the caller frame is suspended (`AbstractCallOperationV2.java:288-309`).
- **`UInt256.addMod` & `mulMod` power-of-two fast paths (default ON):**
  - Invoked by default in v1 (`AddModOperationOptimized.java:58`, `MulModOperationOptimized.java:56`, since `enableOptimizedOpcodes = true`) and v2 (`AddModOperationV2`, `MulModOperationV2`).
  - `UInt256.java:721-788` guards `modulus.isZeroOrOne()` -> `ZERO`, tests single-bit limb power-of-two (`(u & (u - 1)) == 0` with lower limbs zero — valid in Java two's complement even for negative `Long.MIN_VALUE = 0x8000_0000_0000_0000L`, where `Long.numberOfTrailingZeros` returns `63` giving `k ∈ {63, 127, 191, 255}`), and returns `add(other).maskLow(k)` / `mul(other).maskLow(k)`.
  - Overflow soundness: `add(other)` computes `(a + b) mod 2^256` and `mul(other)` computes `(a * b) mod 2^256`. Since `2^k | 2^256` for every `1 <= k <= 255`, `((a op b) mod 2^256) mod 2^k ≡ (a op b) mod 2^k` identically even when `a + b >= 2^256` or `a * b >= 2^256`.
  - `maskLow(n)` (`UInt256.java:525-534`) is `private` with caller invariant `1 <= n < 256`:
    ```java
    // vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/UInt256.java:525-534
    private UInt256 maskLow(final int n) {
      final int limbsKept = n >>> 6;
      final int bitsInTop = n & 63;
      final long topMask = bitsInTop == 0 ? 0L : (1L << bitsInTop) - 1L;
      final long m0 = limbsKept > 0 ? u0 : (u0 & topMask);
      final long m1 = limbsKept > 1 ? u1 : (limbsKept == 1 ? (u1 & topMask) : 0L);
      final long m2 = limbsKept > 2 ? u2 : (limbsKept == 2 ? (u2 & topMask) : 0L);
      final long m3 = limbsKept == 3 ? (u3 & topMask) : 0L;
      return new UInt256(m3, m2, m1, m0);
    }
    ```
    At `n = 0` it returns `ZERO` (safe); at `n = 256` `limbsKept == 4` would erroneously zero `m3` (`limbsKept == 3 ? ... : 0L`), but `2^256` is unrepresentable in `UInt256` so `maskLow(256)` is unreachable. `UInt256.div` (`UInt256.java:669-696`) uses the same sound pow2 guard with `shiftRight(k)`.

### erigon

- **Prewarm / speculative reuse:** Erigon's parallel executor (`vendor/erigon/execution/stagedsync/exec3_parallel.go`) reuses worker pools and conflict-validates versioned reads (`VersionMap`) within a block rather than reusing pre-slot mempool execution outputs across mismatched headers.
- **Storage wipe, destroy-recreate, & EIP-8246 (reference behavior):** `opSelfdestruct6780` (`vendor/erigon/execution/vm/instructions.go:1514-1556`) calls `ts.Selfdestruct(self, rules.IsAmsterdam)` (`vendor/erigon/execution/state/transaction_state.go:1762-1825`), which records `SelfDestructPath = true`, resets `Incarnation = 0`, and preserves balance when `preserveBalance == true` (EIP-8246). Commitment emission (`VersionMapView.AccountUpdate`, `vendor/erigon/execution/state/commitment_emit.go:30-45`) propagates `DeleteStorageSubtree: true` and `wasDeleted` (DestroyedAt verdict), pruning the storage subtree for both `F1` and `F2`.
- **Journal rollback:** Compact union `journal` pooled via `sync.Pool` (`vendor/erigon/execution/state/journal.go:33-65`), unwound in `TransactionState.RevertToSnapshot` (`transaction_state.go:2089-2112`).
- **`ADDMOD` / `MULMOD`:** `opAddmod` (`instructions.go:385-389`) uses `uint256.AddMod`; `opMulmod` (`instructions.go:396-411`) caches the reciprocal per-frame for 4-limb moduli (`z[3] != 0`) via `uint256.Reciprocal` + `MulModWithReciprocal` (exact 512-bit modular reduction).

### evm2

*(Covers both `vendor/evm2` and `vendor/reth`, mapped to consensus client `reth` in `splits:`.)*

- **Surface 1 — Reth `--engine.prewarm-reuse` (sound, opt-in):**
  - Opt-in flag `--engine.prewarm-reuse` / `RETH_ENGINE_PREWARM_REUSE` defaults to `false` (`vendor/reth/crates/node/core/src/args/engine.rs:576-580,667`; `crates/engine/primitives/src/config.rs:229,287,378`), and `cfg_reuses_prewarm_results` (`vendor/reth/crates/engine/tree/src/tree/payload_processor/reuse.rs:71-73`) returns `!version.feature(EvmFeatures::EIP8037)`, disabling reuse on Amsterdam. Recording EVMs also disable JIT (`txpool_prewarm/worker.rs:235-239`, `prewarm.rs:816-820`).
  - `BALANCE_TRACKER_STEPS` (`reuse.rs:57-67`) inserts exactly 7 opcodes:
    ```rust
    // vendor/reth/crates/engine/tree/src/tree/payload_processor/reuse.rs:57-67
    const BALANCE_TRACKER_STEPS: OpcodeSet = {
        let mut steps = OpcodeSet::EMPTY;
        steps.insert(op::BALANCE);
        steps.insert(op::SELFBALANCE);
        steps.insert(op::SELFDESTRUCT);
        steps.insert(op::COINBASE);
        steps.insert(op::TIMESTAMP);
        steps.insert(op::DIFFICULTY);
        steps.insert(op::GASLIMIT);
        steps
    };
    ```
    Omitting `BASEFEE`, `BLOBBASEFEE`, `NUMBER`, `SLOTNUM`, `BLOCKHASH`, `ORIGIN`, `GASPRICE`, and `CHAINID` is sound because `env_differences` (`vendor/reth/crates/engine/tree/src/tree/txpool_prewarm/mod.rs:172-201`) requires exact equality on `spec_id`, `gas_params`, `features | (NONCE_CHECK | BALANCE_CHECK)`, `chain_id`, `tx_gas_limit_cap`, `memory_limit`, `max_code_size`, `max_initcode_size`, `max_blobs_per_tx`, and `block.{number, basefee, difficulty, blob_basefee, slot_num}`; `txpool_prewarm/mod.rs:153` checks `s.parent_hash == parent_hash` (fixing all 256 `BLOCKHASH` values); tx-hash lookup fixes `ORIGIN`/`GASPRICE`/`BLOBHASH`; and `payload_validator.rs:1428` checks `tx.gas_limit <= block.gas_limit` before `take_valid`.
  - `AccountRead::compare` (`reuse.rs:369-399`) refuses `AccountMatch::Rebase` if `speculative.balance == 0`, `current.balance == 0`, `current.balance > MAX_REBASED_BALANCE (2^128 - 1)`, account existence differs, or any non-balance field differs; `ReadSet::finish` (`reuse.rs:467-492`) forces `BalanceDependency::Exact` globally if any read balance exceeds `MAX_REBASED_BALANCE`. Non-zero-to-non-zero rebasing prevents EIP-161 emptiness and `CALL` new-account-gas flips. `SELFBALANCE` and `SELFDESTRUCT` mark `destination` as `Exact`; `BALANCE` marks `stack[0]` as `Exact`; `OutOfFunds` marks `caller` as `Exact`; successful value transfers record `AtLeast(speculative.saturating_sub(min(left, paid)))`. `PrewarmedTx::validate` (`reuse.rs:281-345`) rejects rebasing any account with `created || selfdestructed || storage.wiped`.
  - `POOL_BENEFICIARY` (`0x...beef0`, `reuse.rs:51`): `BalanceTracker::frame_end` (`reuse.rs:988-994`) sets `block_env.beneficiary = true` on ANY `is_out_of_gas()` frame (guarding cold vs EIP-3651-warm coinbase OOG) or if `POOL_BENEFICIARY` was read at depth 0 before fee settlement; `PoolResults::store` (`reuse.rs:712`) drops any tx with `block_env.beneficiary`; `PrewarmResults::seed` (`reuse.rs:146-148`) drops any tx whose read set touches actual `block.beneficiary`; `validate` (`reuse.rs:323-338`) rejects missing/overflowing/EIP-161-empty actual beneficiaries and applies the `POOL_BENEFICIARY` restore before the beneficiary credit (handling `block.beneficiary == POOL_BENEFICIARY`).
- **Surface 2 — Reth wipe-marker-free sparse trie, `SynchronousStateRootJob`, `ExecutionCache`, & `evm2` `df9d3445` (`F1` & `F2` splitter):**
  - Reth removed wipe flags from `HashedStorage` (`crates/trie/common/src/hashed_state.rs:315-318`), `StorageTrieUpdates` (`crates/trie/common/src/updates.rs:15-26`), and `state_update_to_hashed_post_state` (`crates/evm/execution-types/src/compat.rs:10-37`), relying instead on `zero_destroyed_account_storage` (`crates/trie/trie/src/hashed_cursor/mod.rs:91-118`, filtering `account.was_destroyed() && account.original_info.is_some()`), invoked from `OverlayStateProvider::hashed_post_state` (`storage-overlay/src/provider.rs:909-933`) and `LatestStateProviderRef::hashed_post_state` (`provider/src/providers/state/latest.rs:282-294`).
  - **Bug 2a (`F1` — Sparse trie & `SynchronousStateRootJob`):**
    ```rust
    // vendor/reth/crates/engine/tree/src/tree/state_root_strategy/sparse_trie.rs:1596-1609
    fn encode_account_leaf_value(account: Option<Account>, storage_root: B256, ...) -> Vec<u8> {
        if account.as_ref().is_none_or(|account| account.is_empty()) && storage_root == EMPTY_ROOT_HASH {
            return Vec::new();
        }
        account.unwrap_or_default().into_trie_account(storage_root).encode(account_rlp_buf);
        account_rlp_buf.clone()
    }
    ```
    When a pre-Cancun (or synthetic) account with parent storage (`storage_root != EMPTY_ROOT_HASH`) is destroyed, `compat.rs:19-34` emits `accounts[H(addr)] = None` and no storage updates. `promote_pending_account_updates` (`sparse_trie.rs:1081-1104`) retains the parent `storage_root`, so `encode_account_leaf_value` does **not** return `Vec::new()` and instead encodes a zombie empty `TrieAccount` carrying the stale `storage_root`. On `newPayload` with the default sparse-trie task (`>= 5` cores), `verified_sparse_outcome` (`state_root_strategy/mod.rs:1137-1160`) detects the header-root mismatch and falls back to `compute_serial` (`:1120-1131`), which calls `provider.hashed_post_state` (`zero_destroyed_account_storage`) and replaces `hashed_state` (`payload_validator.rs:878-879`). However: (i) `--engine.share-sparse-trie-with-payload-builder` (`state_root_strategy/mod.rs:983-1019`) has no header root to trigger fallback; and (ii) `SynchronousStateRootJob` (`state_root_strategy/mod.rs:912-919,1061-1071`, used under `--engine.state-root-fallback` and **by default on `<= 4` CPU cores**, `engine.rs:801-822`) computes the root from `HashedPostState::from_bundle_state` (`payload_validator.rs:798-800`) **without** `zero_destroyed_account_storage`: `StateRoot` (`trie.rs:359-375`) only puts final `info == None` accounts into `prefix_sets.destroyed_accounts`, so same-block `SELFDESTRUCT -> CREATE2` (`DestroyedChanged`, final `info.is_some()`) leaks stale parent storage into the state root.
  - **Bug 2b (`F2` — `evm2` `df9d3445` EIP-8246 survivor + `ExecutionCache`):** In `vendor/evm2/crates/evm2/src/evm/state/mod.rs:994-1000` (tested in `eip8246_created_survivor_keeps_old_storage`, `:1220-1242`), `finalize_transaction` skips `storage.wipe()` for same-tx-created EIP-8246 survivors:
    ```rust
    // vendor/evm2/crates/evm2/src/evm/state/mod.rs:994-999
    // A created survivor that discarded its old storage keeps it unloaded, and later
    // transactions read it as zero. One that did not discard has no such reads, so its
    // storage is wiped.
    let zero_loaded_only = survives && self.accounts[address].discards_storage();
    let mut storage = self.storage(address)?;
    if zero_loaded_only { storage.zero_loaded() } else { storage.wipe() }
    ```
    On synthetic `{nonce = 0, balance > 0, code = ∅, storage[K1] = V}`, `create_account` (`state/mod.rs:802-805`) allows creation (no EIP-7610 check), `DISCARDS_STORAGE` hides `K1` in initcode and wipes `K1` in `CacheDB`, **but** `BlockState::commit_account` (`block/state.rs:102-119`) assigns `AccountStatus::InMemoryChange` (`was_destroyed() == false`) with unloaded `K1` absent from `storage`. This bypasses `zero_destroyed_account_storage`, `SparseTrieCacheTask`, AND `ExecutionCache::insert_state` (`cached_state.rs:1160-1181`, which also only clears `storage_cache` on destroy if `original_info` had non-empty code), leaving `K1 = V` in Reth's committed trie and `ExecutionCache`.
- **`ADDMOD` / `MULMOD`:** `vendor/evm2/crates/evm2/src/interpreter/instructions/arithmetic.rs:41-48` delegates directly to `alloy_primitives::U256::add_mod` and `mul_mod`.

### ethrex

- **Prewarm / speculative reuse:** `vendor/ethrex/crates/blockchain/prewarm.rs:1-19` stages mempool speculative outputs in `PrewarmedTxMap`, validated before reuse by `prewarm_env_compatible` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:2579-2621`) — matching Reth's invariants by requiring exact `parent_hash`, `fork`, `number`, `base_fee_per_gas`, `excess_blob_gas`, `base_blob_fee_per_gas`, `tx.gas_limit <= header.gas_limit`, checking `used_timestamp`/`used_gaslimit`/`used_prevrandao`/`used_coinbase`, and enforcing EIP-3651 warm-coinbase isolation (`coinbase_touch`, `account_reads`, `slot_reads`, `cold_checked_addresses`).
- **Storage wipe, destroy-recreate, & EIP-8246 (`F2` EIP-7610 splitter):** `delete_self_destruct_accounts` (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:557-629`) takes displaced storage into `state_journal`, clears `account.storage`, sets `account.has_storage = false`, and marks `account.mark_destroyed()` (plus `account.mark_modified()` on Amsterdam EIP-8246 so `DestroyedModified` emits `removed_storage = true`), handling `F1` cleanly. On `F2`, however, `LevmAccount::create_would_collide` (`crates/vm/levm/src/account.rs:528-530`, item #62) still checks `self.has_storage` and rejects the `CREATE2` before initcode runs.
- **Journal rollback:** Single flat `StateJournal` (`vendor/ethrex/crates/vm/levm/src/call_frame.rs:599-655`) with monotonic `dedup_epoch` and `displaced_storage` restoration.
- **`ADDMOD` / `MULMOD`:** Both canonical (`vendor/ethrex/crates/vm/levm/src/opcode_handlers/arithmetic.rs:159-240`) and TCO dispatch (`vendor/ethrex/crates/vm/levm/src/tco_dispatch.rs:1219-1275`) call `u256_div::add_mod` and `Crypto::mulmod256` (exact 512-bit modular arithmetic).

### nethermind

- **Prewarm / speculative reuse:** `MempoolStatePrewarmer` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/MempoolStatePrewarmer.cs:22-86`) and `PrewarmingSession` (`PrewarmingSession.cs:14-58`) only warm state/code caches during inter-slot idle time and cancel on block arrival; speculative tx execution results are never reused.
- **Storage wipe, destroy-recreate, & EIP-8246 (reference behavior):** `TransactionProcessor.DestroyAccount` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:105-120`, invoked at `:546-573` and `:1735-1766`) calls `MarkStorageDestroyed` (when committing) or journaled `ClearStorage` (during block build-up / restore), calls `DeleteAccount(toBeDestroyed)`, and under EIP-8246 (`removeSelfdestructBurn && !balance.IsZero`) recreates a clean balance-only account via `CreateAccount(toBeDestroyed, balance)`. Both `F1` and `F2` yield `storageRoot == EMPTY_ROOT_HASH`.
- **Journal rollback:** `WorldState.TakeSnapshot` / `Restore` (`vendor/nethermind/src/Nethermind/Nethermind.State/WorldState.cs:221-232,523-544`) journals account state, persistent storage, and transient storage together via `JournalCollection` / `JournalSet`.
- **`ADDMOD` / `MULMOD`:** `EvmInstructions.Arith256.std.cs:14-19` (`OpAddMod`, `OpMulMod`) delegates directly to `Nethermind.Int256.UInt256.AddMod` and `UInt256.MultiplyMod`.

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` (`reth`) | `ethrex` | `nethermind` | Consensus split? |
|---|---|---|---|---|---|---|---|
| Speculative tx-result reuse | None (cache prefetch only) | None | Intra-block parallel only | `--engine.prewarm-reuse` (opt-in, off on EIP-8037); sound guards | `PrewarmedTxMap` with `prewarm_env_compatible` | None (cache prewarm only) | **No** |
| Pre-Cancun/synthetic `SELFDESTRUCT` -> `CREATE2` (`F1`) | Wipes (`stateObjectsDestruct` + `op.wipe`) | Wipes (`clearStorage`) | Wipes (`DeleteStorageSubtree`) | **Leaks parent storage** on `SynchronousStateRootJob` (`<=4` cores / `--engine.state-root-fallback`) & `--engine.share-sparse-trie-with-payload-builder` | Wipes (`mark_destroyed` -> `removed_storage`) | Wipes (`ClearStorage` / `MarkStorageDestroyed`) | **Yes (1-vs-5: `reth`)** — custom-chain / pre-Cancun |
| Amsterdam EIP-8246 survivor over `{nonce=0, bal>0, code=∅, slot!=0}` (`F2`) | **Retains `origin.Root`** (`finaliseAmsterdam` `newObject(s, addr, obj.origin)`) | Wipes (`storageRoot == EMPTY`) | Wipes (`storageRoot == EMPTY`) | **Leaks `slot`** in trie & `ExecutionCache` (`df9d3445` `zero_loaded_only` + `InMemoryChange`) while `CacheDB` reads `0` | **Rejects `CREATE2`** (EIP-7610 `has_storage`, #62) | Wipes (`storageRoot == EMPTY`) | **Yes (3-vs-1-vs-1-vs-1: `reth`, `geth`, `ethrex`)** — synthetic/custom |
| EVM interpreter & single-journal rollback | Flat `journal` | v1 `STACKED` (default); v2 `--Xevm-v2` `TransactionJournalV2` + `StacksV2` (opt-in, parity OK) | Pooled `journal` | `evm2` journal | Flat `StateJournal` | `WorldState` `Snapshot`/`Restore` | **No** |
| `ADDMOD` / `MULMOD` pow2 moduli | `holiman/uint256` | `UInt256.maskLow` pow2 fast path (default ON; verified exact `k=1..255`) | `uint256` + reciprocal cache | `alloy_primitives::U256` | `u256_div::add_mod` / `Crypto::mulmod256` | `Nethermind.Int256.UInt256` | **No** |

## Empirical tests

### Probe execution

Probe: [check_reth_besu_exec_rewrites.py](probe/check_reth_besu_exec_rewrites.py)

Command: `python3 items/200/probe/check_reth_besu_exec_rewrites.py`

```text
[PASS] Check 1: Source-level invariants verified across reth, evm2, and besu
       - Reth BALANCE_TRACKER_STEPS (7): BALANCE, SELFBALANCE, SELFDESTRUCT, COINBASE, TIMESTAMP, DIFFICULTY, GASLIMIT
       - Besu STACK_TOP_BIASES entries: 17/17 matched with `base ^ op` XORs; UInt256.maskLow call sites: 8 (4 addMod, 4 mulMod)
[PASS] Check 2: Besu UInt256 pow2 fast paths verified across all k=1..255 (addMod=69537, mulMod=69537, div=4179, 0 mismatches)
       - Boundary k=[1, 63, 64, 65, 127, 128, 191, 192, 255] (incl. Long.MIN_VALUE sign bit at k=63,127,191,255) & a+b>=2^256 / a*b>=2^256: EXACT
       - Private maskLow edge cases: maskLow(MAX, 0)=0x0 (safe); unreachable maskLow(MAX, 256)=0x0000000000000000ffffffffffffffffffffffffffffffffffffffffffffffff (guarded by private + 2^256 > UInt256.MAX)
[PASS] Check 3: Reth --engine.prewarm-reuse BalanceTracker & rebase invariants verified
[PASS] Check 4: F1 (Reth wipe-marker-free trie) & F2 (EIP-8246 survivor) divergences reproduced
       - F1a SparseTrieCacheTask zombie leaf on destroyed parent-storage account: RLP(TrieAccount(empty=True, storage_root=0x9999_stale_parent_storage_root))
       - F1b SynchronousStateRootJob (--engine.state-root-fallback / <=4 cores) DestroyedChanged wipes parent storage: False
       - F2 EIP-8246 survivor storage[K1]: besu/erigon/nethermind=0, ethrex=CREATE2_REVERT(K1=0xdeadbeef), geth=0xdeadbeef(initcode+trie), reth/evm2=0(initcode/CacheDB) vs 0xdeadbeef(committed trie & ExecutionCache)

ALL CHECKS PASSED
```

### Fuzzing vectors

#### F1 — Reth wipe-marker-free `SynchronousStateRootJob` & `SparseTrieCacheTask` parent-storage leak (pre-Cancun / custom chain)

- **Pre-state (Shanghai / pre-Cancun chain, no EIP-6780):**
  - EOA `A` (`0x1111...1111`): `balance = 10 ETH`, `nonce = 0`.
  - Factory `F` (`0x2222...2222`): `nonce = 1`, code deploys initcode `0x60016000526001601ff3` (deploys 1-byte runtime `0x00`) via `CREATE2(value=0, offset=0, size=10, salt=0)`.
  - Contract `C` (`CREATE2(F, salt=0, keccak256(initcode))`): `nonce = 1`, `code = 0x33ff` (`CALLER; SELFDESTRUCT`), `storage[0x01] = 0xdeadbeef` (`storageRoot != EMPTY_ROOT_HASH`).
- **Trigger (single block containing two transactions):**
  - **Tx 1:** `A -> C`, empty calldata -> `C` executes `SELFDESTRUCT(A)`.
  - **Tx 2:** `A -> F`, calldata triggering `CREATE2` at `C` -> recreates `C` with code `0x00` and zero new `SSTORE` writes (`DestroyedChanged`).
  - *(Variant F1a: omit Tx 2 and build payload via Reth `--engine.share-sparse-trie-with-payload-builder`.)*
- **Per-client expected outcome:**
  - `geth`, `besu`, `erigon`, `ethrex`, `nethermind`: Tx 1 destroys `C` and wipes `storage[0x01]`; Tx 2 recreates `C` with `storageRoot == EMPTY_ROOT_HASH`.
  - `reth` (`SynchronousStateRootJob`: default on `<= 4` CPU cores or `--engine.state-root-fallback`; and `--engine.share-sparse-trie-with-payload-builder`): `HashedPostState::from_bundle_state` omits `zero_destroyed_account_storage` and `DestroyedChanged` is absent from `prefix_sets.destroyed_accounts`, so `C` retains `storage[0x01] = 0xdeadbeef` (`storageRoot != EMPTY_ROOT_HASH`). On Variant F1a, `encode_account_leaf_value(None, stale_storage_root)` emits a non-empty zombie `TrieAccount` instead of deleting `C`.
- **Divergence claim:** Block `stateRoot` differs (`reth` splits 1-vs-5; on `newPayload` with `>= 5` cores and default flags, `verified_sparse_outcome` catches F1a/F1b via serial fallback).

#### F2 — Amsterdam EIP-8246 same-tx `CREATE2 -> SSTORE -> SELFDESTRUCT(self)` on synthetic storage-only account

- **Pre-state (Amsterdam fork, EIP-8246 active):**
  - EOA `A`: `balance = 10 ETH`, `nonce = 0`.
  - Factory `F`: deploys initcode `0x600160025530ff` (`PUSH1 1; PUSH1 2; SSTORE; ADDRESS; SELFDESTRUCT`) via `CREATE2(value=0, salt=0)` and stores the returned address in `F.storage[0]`.
  - Target `T = CREATE2(F, salt=0, keccak256(0x600160025530ff))`: synthetic genesis account with `nonce = 0`, `balance = 100 wei`, `code = ∅`, `storage[0x01] = 0xdeadbeef`.
- **Trigger:**
  - **Tx 1:** `A -> F` invoking `CREATE2` onto `T`.
- **Per-client expected outcome:**
  - `besu`, `erigon`, `nethermind`: `CREATE2` succeeds (`F.storage[0] = T`), initcode writes `slot 2` then `SELFDESTRUCT(T)`, EIP-8246 preserves `balance = 100 wei` and clears nonce, code, and **all** storage -> `T.storageRoot == EMPTY_ROOT_HASH`.
  - `ethrex`: rejects `CREATE2` via EIP-7610 (`has_storage`) -> `F.storage[0] = 0`, `T` untouched (`storage[0x01] = 0xdeadbeef`).
  - `geth`: allows `CREATE2` without wiping; `finaliseAmsterdam` constructs `newObject(s, T, obj.origin)` preserving `obj.origin.Root` -> `F.storage[0] = T`, `T.storage[0x01] = 0xdeadbeef`.
  - `reth` (`evm2` `df9d3445`): allows `CREATE2`, hides `slot 1` in initcode and wipes it in `CacheDB`, but emits `storage.wiped = false` and `AccountStatus::InMemoryChange` (`was_destroyed() == false`) -> `F.storage[0] = T`, committed trie & `ExecutionCache` retain `T.storage[0x01] = 0xdeadbeef` (while same-EVM `CacheDB` reads `0`).
- **Divergence claim:** Block `stateRoot` (and `F.storage[0]` / gas used for `ethrex`) splits 3-vs-1-vs-1-vs-1 (`besu`/`erigon`/`nethermind` vs `reth` vs `geth` vs `ethrex`; if initcode also `SLOAD(1)`-branches, `geth` further splits from `reth` on execution trace & receipts).

#### F3 — Reth `--engine.prewarm-reuse` rebasing & `POOL_BENEFICIARY` aliasing regression vector

- **Pre-state (Prague/Osaka):** `A` (`balance = 1 ETH`), `B` (`balance = 50 wei`), `POOL_BENEFICIARY = 0x0000...beef0` (`balance = 50 wei`); mempool prewarm runs `Tx1` (`A -> B`, value `100 wei`, `maxPriorityFeePerGas = 1 gwei`) against parent `H0`.
- **Trigger:** Block on `H0` sets `block.beneficiary = 0x0000...beef0`, preceded by `Tx0` crediting `A` (`+1 ETH`), `B` (`+200 wei`), and `POOL_BENEFICIARY` (`+25 wei`), followed by `Tx1`.
- **Per-client expected outcome:** All six clients (including `reth --engine.prewarm-reuse`, which rebases `A`/`B` and restores `POOL_BENEFICIARY` prior to crediting `block.beneficiary`) produce identical post-balances, gas used, receipts, and `stateRoot`.
- **Divergence claim:** None (regression check confirming soundness of `PrewarmedTx::validate` ordering and `AccountMatch::Rebase`).

#### F4 — Besu `UInt256` pow2 `ADDMOD`/`MULMOD` & EVM v2 `TransactionJournalV2` regression vector

- **Pre-state (Prague/Osaka):** Contract `M` running `ADDMOD(2^256 - 1, 2^256 - 1, 2^k)` and `MULMOD(2^256 - 1, 2^256 - 3, 2^k)` for `k ∈ {1, 63, 64, 65, 127, 128, 191, 192, 255}` plus `m ∈ {0, 1}`, and a nested sub-call writing `SSTORE(1, 7)` + `CALL(0x03, 0)` + `REVERT` followed by `SSTORE(1, 9)`.
- **Trigger:** Single tx invoking `M` across all six clients (with Besu tested under both default v1 and `--Xevm-v2`).
- **Per-client expected outcome:** Identical stack outputs, `SSTORE` gas refunds, `0x03` RIPEMD-160 handling, receipts, and `stateRoot` across all six clients.
- **Divergence claim:** None (confirms v1/v2 parity and `UInt256.maskLow` exactness).

## Conclusion

- **No consensus divergence** was found in **Reth `--engine.prewarm-reuse`** (opt-in, disabled on EIP-8037, sound `BALANCE_TRACKER_STEPS`/`env_differences`/`AccountRead::compare`/`POOL_BENEFICIARY` guards), **Besu EVM v2 / `TransactionJournalV2`** (opt-in `--Xevm-v2`, full v1 parity), or **Besu `UInt256.addMod`/`mulMod` pow2 fast paths** (default-on, mathematically exact across all reachable `k ∈ 1..255`).
- **Two `custom-chain` / synthetic-state storage-wipe divergences** were identified:
  1. **Reth wipe-marker-free trie (`F1`, 1-vs-5 `reth`-only):** `SparseTrieCacheTask::encode_account_leaf_value` (`sparse_trie.rs:1596-1609`, uncontained on `--engine.share-sparse-trie-with-payload-builder`) and `SynchronousStateRootJob` (`payload_validator.rs:798-800`, active on `--engine.state-root-fallback` and **by default on `<= 4` CPU cores**) fail to wipe pre-existing parent storage on destroyed / `DestroyedChanged` accounts on pre-Cancun chains or crafted state.
  2. **Amsterdam EIP-8246 survivor over storage-only account (`F2`, 3-vs-1-vs-1-vs-1: `reth`, `geth`, `ethrex` vs `besu`/`erigon`/`nethermind`):** `evm2` `df9d3445` (`zero_loaded_only` -> `AccountStatus::InMemoryChange`) bypasses Reth's `zero_destroyed_account_storage` and `ExecutionCache`, while `geth`'s `finaliseAmsterdam` (`newObject(s, obj.address, obj.origin)`) copies `obj.origin.Root` without wiping, and `ethrex` still rejects the creation via EIP-7610 (item #62).
- Neither `F1` nor `F2` is reachable on live canonical post-Cancun Prague/Osaka/Amsterdam mainnet (EIP-6780 restricts `SELFDESTRUCT` to same-tx contracts, and Keccak-256 preimage resistance guards the 28 historical pre-EIP-161 storage-only addresses). Verdict: `status: source-code-reviewed`, `impact: custom-chain`, `splits: [reth, geth, ethrex]`.
