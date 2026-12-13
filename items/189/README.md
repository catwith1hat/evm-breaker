---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [157, 160, 161, 171, 174]
eips: [EIP-2780, EIP-2929, EIP-3529, EIP-4844, EIP-7702, EIP-7825, EIP-7928, EIP-8037]
splits: [reth]
# main_md_summary: evm2 v1.0.0 pinned by reth hardcodes WARM_STORAGE_READ_COST (100) on EIP-2780 top-level delegation (custom-chain split); four other post-v1.0.0 evm2/BAL bugs are contained in stock reth.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 189: Unshipped evm2 post-v1.0.0 consensus and parallel-BAL bugs live in reth

## Summary

`reth` (`v2.12.1-116`, `vendor/reth/Cargo.toml:452`) pins `evm2 = "1.0.0"`, which lacks several post-v1.0.0 fixes in `evm2` and exhibits a parallel-BAL admission gap in `reth`. Across the five audited surfaces compared against all six execution clients:

1. **BAL inline bytecode caching (`CacheDB::get_account`) — `contained` (non-consensus RPC leak).** `evm2`'s `CacheDB::get_account` overlays BAL `AccountInfo` (with inline `code: Some(code)`) without inserting that bytecode into `self.cache.contracts`, so a subsequent `CacheDB::get_code_by_hash` misses for same-block deployments. In stock `reth` parallel BAL consensus execution (`execute_block_bal`), this is **contained**: `make_db` supplies a raw `StateProviderDatabase` (no intermediate `CacheDB`), workers never commit back to their `CacheDB`, and every `evm2` `State` code loader (`AccountHandle::load_code`, `AccountHandle::original_code`, `State::code_untracked`) short-circuits on inline `Some(code) if !code.is_empty()` without calling `get_code_by_hash`. Direct `CacheDB` consumers (including `reth`'s `debug_traceCall` inspector path) remain exposed.
2. **Pre-EIP-8037 block gas admission (`evm2#1228`) — `contained`.** `EthBlockExecutor::validate_transaction_gas_limit` compares capped `regular_limit = min(tx_gas_limit, tx_gas_limit_cap)` against `block_available_gas` even when `!separate_block_gas` (Osaka). On standard Osaka, all five Ethereum transaction handlers enforce `validate_tx_gas_limit_cap` with the same cap `C`, making block acceptance logically identical (`(min(L, C) > A) || (L > C) ⇔ (L > A) || (L > C)`), changing only error ordering when `C <= A < L`. Disabling EIP-7825 sets `C = u64::MAX`, neutralizing `min(L, C)`.
3. **Parallel BAL per-tx blob gas admission — `contained`.** `reth`'s `bal/execute.rs` commit loop omits per-tx blob gas validation, `evm2`'s `commit_transaction` omits `validate_transaction_blob_gas`, and `reth`'s `EthBlockExecutor::new` leaves `EthBlockRules.max_blob_gas_per_block = None`. On live Engine API payloads, `PayloadValidator` still enforces `max_blob_gas_per_block` and header/tx sum equality across three `EthBeaconConsensus` layers (standalone header, pre-execution `validate_cancun_gas`, and post-execution `validate_block_post_execution_with_bal_hashes`).
4. **`GasTracker::used()` negative-refund underflow (`evm2#1249`) — `contained` (dead code).** Casting signed `self.refunded: i64` via `self.refunded as u64` wraps any negative refund to `>= 2^63`, making `saturating_sub` return `0`. Exhaustive scan across `vendor/evm2/crates` and `vendor/reth/crates` confirms zero callers outside `Gas::used()` itself; actual settlement uses `MessageResultExt::final_refund`, which guards `refunded() <= 0`.
5. **EIP-2780 top-level delegate hardcoded warm cost (`evm2#1247`) — `custom-chain` (`splits: [reth]`).** `evm2`'s EIP-2780 top-level EIP-7702 delegation path reads dynamic `cold_account_additional_cost()` from `gas_params` but hardcodes `u64::from(WARM_STORAGE_READ_COST)` (`100`) instead of `gas_params.get(GasId::WarmStorageReadCost)`. On default mainnet/Amsterdam schedules `WarmStorageReadCost == 100` (no mainnet split), but on any custom chain adjusting warm access cost (e.g. `200`, matching `evm2`'s own EIP-2780 unit test), `reth`/`evm2` undercharges top-level delegated calls by `WarmStorageReadCost - 100` gas for both warm and cold delegation targets, splitting from dynamic-schedule clients such as `besu`.

Overall verdict: **`impact: custom-chain`**, **`splits: [reth]`**.

## Question

Which of the five post-v1.0.0 `evm2` / parallel-BAL defects present in `reth` (`v2.12.1-116`, pinning `evm2 v1.0.0`) can cause a cross-client consensus divergence on Prague, Osaka, Amsterdam (Glamsterdam), or custom chain configurations, and how do the five other Ethereum execution clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) handle the exact same surfaces?

## Hypotheses

- **H1 (BAL inline bytecode caching):** Because `CacheDB::get_account` omits `insert_contract_inner` for BAL-populated code, a second transaction in an Amsterdam block calling a contract deployed in an earlier transaction of the same block could fail `get_code_by_hash` during `reth` parallel BAL execution (`mainnet-glamsterdam` if unmitigated; `contained` if `State` always consumes inline `AccountInfo.code` and `reth` never strips it).
- **H2 (Pre-EIP-8037 block gas admission, `evm2#1228`):** Comparing `min(tx_gas_limit, tx_gas_limit_cap) > available` on Osaka could admit an over-block-gas transaction or diverge from the five other clients when `tx_gas_limit > block_available_gas >= tx_gas_limit_cap` (or when EIP-7825 is disabled on a custom chain).
- **H3 (Parallel BAL blob gas admission):** Because `reth`'s parallel BAL executor neither sets `max_blob_gas_per_block` nor calls `validate_transaction_blob_gas` in `bal/execute.rs`, an Amsterdam block exceeding `max_blob_gas_per_block` could bypass blob gas limits unless upstream/downstream consensus validation rejects it.
- **H4 (`GasTracker::used()` underflow, `evm2#1249`):** A negative refund counter on `GasTracker` could zero out reported gas used via `i64 -> u64` wraparound if any consensus or receipt path in `evm2` or `reth` calls `GasTracker::used()` or `Gas::used()`.
- **H5 (EIP-2780 top-level delegate warm cost, `evm2#1247`):** Hardcoding `WARM_STORAGE_READ_COST` (`100`) instead of querying `GasId::WarmStorageReadCost` on EIP-2780 top-level EIP-7702 delegation diverges from `evm2`'s own `CALL` opcode and from dynamic gas-schedule clients (`besu`) on any custom chain where warm access cost != `100`.

## Findings

### geth

- **Surface #1 (BAL inline bytecode):** `vendor/go-ethereum/core/state/reader_eip_7928.go:213-303` wraps the parent state reader in `ReaderWithBlockLevelAccessList`, which overrides `Has` (`:279-284`), `Code` (`:289-294`), and `CodeSize` (`:298-303`) to serve same-block deployed bytecode directly from `r.lookup.Code(addr, r.txIndex)` before falling back to `r.Reader`. Parallel workers in `vendor/go-ethereum/core/state_processor_parallel.go:155-280` read through this wrapper, so code-by-address and code-size lookups always see earlier in-block deployments.
- **Surface #2 (Pre-EIP-8037 block gas admission):** `vendor/go-ethereum/core/state_transition.go:593-598` checks `CheckGasLimitCap` (`!rules.IsAmsterdam && rules.IsOsaka && gasLimit > params.MaxTxGas`, `:705-713`) before checking the block gas pool. At `:689-697`, pre-Amsterdam calls uncapped `st.gp.CheckGasLegacy(st.msg.GasLimit)` (`vendor/go-ethereum/core/gaspool.go:53-59`), whereas `CheckGasAmsterdam(min(gasLimit, params.MaxTxGas), gasLimit)` (`gaspool.go:64-72`) is gated strictly on `rules.IsAmsterdam`.
- **Surface #3 (Blob gas admission):** `vendor/go-ethereum/consensus/misc/eip4844/eip4844.go:112-117` enforces `*header.BlobGasUsed <= bcfg.maxBlobGas()`, and `vendor/go-ethereum/core/block_validator.go:90-113` (`ValidateBody`) verifies `blobs == *header.BlobGasUsed / BlobTxBlobGasPerBlob` before either sequential or parallel execution runs.
- **Surface #4 (Refund underflow):** `StateDB.GetRefund()` is unsigned `uint64` (cannot go negative). `calcRefund(gasUsedBeforeRefund uint64) uint64` (`vendor/go-ethereum/core/state_transition.go:1265-1275`) caps `refund := gasUsedBeforeRefund / quotient` against `st.state.GetRefund()` in `uint64`.
- **Surface #5 (EIP-2780 top-level delegation warm cost):** `chargeCallRecipientEIP2780` (`vendor/go-ethereum/core/state_transition.go:1028-1055`, `:1042-1045`) charges `params.WarmAccountAccessAmsterdam` (`100`) or `params.ColdAccountAccessAmsterdam` (`3000`). Both top-level and opcode paths use protocol constants (no mutable per-chain warm-cost parameter table).

### besu

- **Surface #1 (BAL inline bytecode):** `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/pathbased/bonsai/worldview/bal/BonsaiBalWorldStateUpdateAccumulator.java:64-97` overrides both `onAccountValueLoaded` and `onCodeValueLoaded` (`:87-89`, calling `blockAccessListOverlay.applyToCode(address, codeValue::setUpdated)`), backed by `BlockAccessListOverlay.java:83-93,145-155` returning the latest BAL `codeChanges` entry strictly prior to `maxTxIndexExclusive`. `BalConcurrentTransactionProcessor.java:80-97,154-203` wires a per-tx accumulator for every parallel worker.
- **Surface #2 (Pre-EIP-8037 block gas admission):** `AbstractBlockProcessor.java:660-687` delegates to `BlockGasAccountingStrategy.hasBlockCapacity` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BlockGasAccountingStrategy.java:61-69`), whose default pre-Amsterdam 1D implementation checks uncapped `txGasLimit <= remainingExecution`. Only the `AMSTERDAM` override (`:106-119`) applies `Math.min(txMaxGasLimit, txGasLimit) <= executionAvailable && txGasLimit <= stateAvailable`.
- **Surface #3 (Blob gas admission):** `BlobGasValidationRule.java:67-78` rejects headers with `headerBlobGasUsed > currentBlobGasLimit` or non-multiples of `getBlobGasPerBlob()`, and `AbstractBlockProcessor.java:341-346,364-376` accumulates `currentBlobGasUsed` per transaction and checks `currentBlobGasUsed == headerBlobGasUsed`.
- **Surface #4 (Refund underflow):** `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/gascalculator/AmsterdamGasCalculator.java:413-435` (`calculateGasRefund`) computes `Math.min(executionRefund, maxRefundAllowance)` in signed `long` (non-negative `MessageFrame` refund counter) and returns `gasLimit - Math.max(gasUsed, floorCost)`.
- **Surface #5 (EIP-2780 top-level delegation warm cost):** `MainnetTransactionProcessor.java:908` calls `TopLevelTransactionSupport.chargeTransactionEntry` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/TopLevelTransactionSupport.java:123-147`) -> `chargeAccountAccess` (`:104-113`), which dynamically queries `gasCalculator.getWarmStorageReadCost()` (`:107`) and `gasCalculator.getColdAccountAccessCost()` (`:108`). Any custom Besu `GasCalculator` overriding `getWarmStorageReadCost()` propagates consistently to both top-level EIP-2780 delegation and in-EVM `CALL`.

### erigon

- **Surface #1 (BAL inline bytecode):** `vendor/erigon/execution/state/block_state.go:44-46` calls `NewVersionMap(changes)` (`vendor/erigon/execution/state/versionmap.go:615-649`), which seeds every BAL `CodeChanges` entry upfront via `vm.seedCodeBytes(addr, v, e, code)` (`WriteCode`, `WriteCodeSize`, `WriteCodeHash`). Parallel workers read through `versionedStateReader.ReadAccountCode` (`vendor/erigon/execution/state/versionedio.go:2144-2171`) and `ReadAccountCodeSize` (`:2173-2198`), hitting `vr.versionMap` before falling back to `vr.stateReader`.
- **Surface #2 (Pre-EIP-8037 block gas admission):** `InclusionContributions(gas, isAmsterdam, skipExecutionGasCap)` (`vendor/erigon/execution/protocol/gaspool.go:213-221`) returns uncapped `(gas, 0)` whenever `!isAmsterdam` (`:214-216`) and applies `min(MaxTxnGasLimit, gas)` only when `isAmsterdam` (`:220`). `txn_executor.go:315-320` checks `CheckBlockGasInclusion` before EIP-7825 `ExceedsDeclaredGasCap` (`:361-363`).
- **Surface #3 (Blob gas admission):** `CheckBlockGasInclusion` (`vendor/erigon/execution/protocol/gaspool.go:181-197`) enforces `blobGas > gp.blobGas` per transaction and `buyGas` (`txn_executor.go:229-233`) deducts `st.gp.SubBlobGas(st.msg.BlobGas())`, in addition to header/body validation.
- **Surface #4 (Refund underflow):** `vendor/erigon/execution/state/transaction_state.go:142,642-656` stores `refund uint64`; `SubRefund` rejects `gas > ts.refund` with an error rather than allowing negative values. Settlement caps `min(st.state.GetRefund(), ...)` in `uint64`.
- **Surface #5 (EIP-2780 top-level delegation warm cost):** `HandleRuntimeCall` (`vendor/erigon/execution/protocol/runtime_gas.go:92-100`) uses protocol constants `params.ColdAccountAccessCostEIP8038` and `params.WarmStorageReadCostEIP2929` (no mutable per-chain warm-cost parameter table).

### evm2

`vendor/reth/Cargo.toml:452` pins `evm2 = "1.0.0"`, matching `vendor/evm2/Cargo.toml:20` (`version = "1.0.0"`).

- **Surface #1 (BAL inline bytecode caching — bug in `CacheDB`, `contained` on `reth` consensus path):**
  In `vendor/evm2/crates/evm2/src/evm/db/cache.rs:336-371`, `CacheDB::get_account` caches backing-DB inline code via `Self::insert_contract_inner(contracts, &mut info)` (`:352`) and clears `info.code = None` (`:353`), then overlays BAL changes via `self.bal_context.populate_bal_account(bal_account, &mut account)` (`:367-369`), where `AccountInfoBal::populate_account_info` (`vendor/evm2/crates/evm2/src/evm/bal/account.rs:194-214`) sets `account.code_hash = *code_hash; account.code = Some(code.clone());` (`:209-210`). Crucially, `CacheDB::get_account` **never** inserts that BAL-supplied `code` into `self.cache.contracts`, and `CacheDB::get_code_by_hash` (`cache.rs:374-380`) checks only `self.cache.contracts` before falling back to `self.db.get_code_by_hash(code_hash)`. For a contract deployed in tx `i` and queried by hash in tx `j > i`, `self.db` only contains pre-block state, so a direct `CacheDB::get_code_by_hash` call misses (returning empty bytecode or a DB error).
  **Why this is contained in stock `reth` Amsterdam block validation:**
  1. `PayloadValidator::execute_block_bal` (`vendor/reth/crates/engine/tree/src/tree/payload_validator.rs:1241-1305`) constructs `make_db` returning `StateProviderDatabase::new(provider)` (`:1269`) directly — there is no outer `CacheDB` wrapping it and stripping `info.code = None`.
  2. Each parallel worker (`vendor/reth/crates/engine/tree/src/tree/payload_processor/bal/worker.rs:90-96,122-124`) wraps `WorkerDatabase` inside `evm2`'s `State` (one `CacheDB`), attaches the read BAL via `set_block_access_list`, and runs `execute_transaction_without_commit` (never committing back to the worker's `CacheDB`).
  3. `State::account_raw_with_skip` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:634-641`) preserves the returned `AccountInfo` with `code: Some(code)` on both `original` and `present`. Every `evm2` EVM code loader — `AccountHandle::load_code` (`state/account.rs:480-494`), `AccountHandle::original_code` (`state/account.rs:503-517`), and `State::code_untracked` (`state/mod.rs:742-755`) — short-circuits on `Some(code) if !code.is_empty()` and checks `is_empty_code_hash()` before ever invoking `database.get_code_by_hash`.
  4. The canonical commit executor (`bal/execute.rs:155-197`) has no read BAL attached and inserts every deployed contract into `self.cache.contracts` on commit (`cache.rs:177-179`).
  5. **Residual non-consensus exposure:** `reth`'s `debug_traceCall` (`vendor/reth/crates/rpc/rpc/src/debug.rs:694-710`) attaches a BAL to `StateCacheDb` via `replay_block_until` (`rpc-eth-types/src/cache/db.rs:216-224`) and then passes `&mut db` directly to `inspector.get_trace(...)`, where tracer helpers calling `db.get_code_by_hash` can miss same-block deployed contracts.

- **Surface #2 (Pre-EIP-8037 block gas admission, `evm2#1228` — bug in `EthBlockExecutor`, `contained` on standard Osaka):**
  In `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:494-522`, `validate_transaction_gas_limit` computes `let regular_limit = transaction_gas_limit.min(self.evm.version().tx_gas_limit_cap);` (`:499`) unconditionally and then checks `(regular_limit > available)` even in the `!self.separate_block_gas` branch (`:510-513`). Per EIP-7825 and EIP-8037, pre-Amsterdam blocks use a single 1D gas pool against the uncapped `transaction_gas_limit`.
  **Why this is contained on standard Osaka and custom `!EIP7825` chains:**
  - All five Ethereum tx handlers (`legacy.rs:41`, `eip2930.rs:42`, `eip1559.rs:47`, `eip4844.rs:55`, `eip7702.rs:56`) unconditionally invoke `validate_tx_gas_limit_cap` (`ethereum/mod.rs:336-342`) against the exact same `version.tx_gas_limit_cap` (`C`). Because `((min(L, C) > A) || (L > C)) ⇔ ((L > A) || (L > C))` holds identically for all `L, C, A ∈ u64`, every invalid block rejected by the spec is still rejected by `reth`/`evm2`. Only the error variant and ordering differ when `C <= A < L` (e.g., `C = 2^24 = 16,777,216`, `A = 20,000,000`, `L = 25,000,000`): `validate_transaction_gas_limit` returns `Ok(())` and tx validation subsequently fails with `GasLimitCapExceeded` instead of `TransactionGasLimitMoreThanAvailableBlockGas`.
  - Disabling EIP-7825 sets `tx_gas_limit_cap = u64::MAX`, making `min(L, u64::MAX) == L`. Only standalone callers of `validate_transaction_gas_limit` (`bal/execute.rs:173,183`, `payload_validator.rs:1428`) or a hypothetical custom `TxHandler` that omits `validate_tx_gas_limit_cap` while keeping `C < u64::MAX` would mis-admit `L > A`.

- **Surface #3 (Parallel BAL per-tx blob gas admission — `contained` on live Engine API path):**
  Three gaps stack inside the executor layer: (i) `EthBlockRules::new` (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:80`) initializes `max_blob_gas_per_block: None`; (ii) `reth`'s `EthBlockExecutor::new` (`vendor/reth/crates/ethereum/evm/src/executor.rs:92-96`) never overrides `max_blob_gas_per_block`; and (iii) on the parallel BAL path, each worker calls `execute_transaction_without_commit` (`block/ethereum/mod.rs:560`) with `self.blob_gas_used == 0`, while the sequential commit loop (`vendor/reth/crates/engine/tree/src/tree/payload_processor/bal/execute.rs:163-194`) calls only `validate_transaction_gas_limit` + `commit_transaction` (`block/ethereum/mod.rs:567-582`), neither of which calls `validate_transaction_blob_gas`.
  **Why this is contained in live `reth`:** `PayloadValidator::validate_block_with_state` (`vendor/reth/crates/engine/tree/src/tree/payload_validator.rs:521,806,829,1012-1033,1484`) still enforces EIP-4844 blob gas caps via `EthBeaconConsensus` at three checkpoints:
  1. `validate_header` -> `validate_4844_header_standalone` (`vendor/reth/crates/consensus/common/src/validation.rs:263-268`): rejects `header.blob_gas_used > blob_params.max_blob_gas_per_block()`.
  2. `validate_block_pre_execution_with_tx_root` (`payload_validator.rs:1027`) -> `validate_cancun_gas` (`consensus/common/src/validation.rs:76-88,224-226`): rejects if `sum(tx_blob_gas) != header.blob_gas_used`.
  3. `validate_post_execution` (`payload_validator.rs:1484`) -> `EthBeaconConsensus::validate_block_post_execution` (`ethereum/consensus/src/lib.rs:125`) -> `validate_block_post_execution_with_bal_hashes` (`ethereum/consensus/src/validation.rs:79-91`): rejects if `header_blob_gas_used != result.blob_gas_used`.
  Consequently, no over-cap block can pass `newPayload`; only direct library callers of `bal::execute_block` bypass blob limits (and `newPayload` wastes worker CPU before awaiting `validated_block` at `payload_validator.rs:806`).

- **Surface #4 (`GasTracker::used()` negative-refund underflow, `evm2#1249` — `contained` / dead code):**
  `vendor/evm2/crates/evm2/src/interpreter/gas.rs:306-309` defines:
  ```rust
  pub const fn used(&self) -> u64 {
      self.spent().saturating_sub(self.refunded as u64)
  }
  ```
  Because `self.refunded` is `i64` (updated via `record_refund(i64)`), any negative refund (e.g. `-1`) casts to `u64::MAX` (`18_446_744_073_709_551_615`), collapsing `used()` to `0`. However, a workspace-wide scan of every `.rs` file in `vendor/evm2/crates/` and `vendor/reth/crates/` finds **zero** callers outside the forwarding wrapper `Gas::used()` (`gas.rs:682-684`, also uncalled). Actual transaction settlement uses `MessageResultExt::final_refund` (`vendor/evm2/crates/evm2/src/interpreter/host.rs:71-84`), which explicitly guards `if self.gas.refunded() <= 0 || max_refund_quotient == 0 { return 0; }`.

- **Surface #5 (EIP-2780 top-level delegate hardcoded warm cost, `evm2#1247` — `custom-chain` divergence):**
  In `vendor/evm2/crates/evm2/src/ethereum/mod.rs:603-626`, top-level resolution of an EIP-7702 delegated recipient under `EvmFeatures::EIP2780` executes:
  ```rust
  let cold_additional = host.version().gas_params.cold_account_additional_cost();
  if tx_gas.spend(u64::from(WARM_STORAGE_READ_COST)).is_err() {
      return Ok(halted(host));
  }
  ```
  Line 612 reads `GasId::ColdAccountAdditionalCost` from the configurable `gas_params` table, whereas line 613 hardcodes the constant `WARM_STORAGE_READ_COST` (`100`) instead of `host.version().gas_params.get(GasId::WarmStorageReadCost)`. By contrast, in the exact same crate:
  - `interpreter/instructions/system.rs:102` (`CALL` opcode) reads `gas_params.get(GasId::WarmStorageReadCost)`.
  - `ethereum/mod.rs:966` (`eip2780_base_to_value_gas`) reads `params.get(GasId::WarmStorageReadCost)` — and `ethereum/mod.rs:1630` explicitly unit-tests overriding `GasId::WarmStorageReadCost` to `200`.
  On default Amsterdam schedules `GasId::WarmStorageReadCost == 100` (`version/gas_params.rs:604`), so mainnet is unaffected. On any custom Amsterdam-derived chain overriding `WarmStorageReadCost = W != 100` (e.g. `W = 200`), `evm2`/`reth` undercharges by `W - 100` on **both** warm delegation targets (`100` vs `W`) and cold delegation targets (`100 + cold_additional` vs `W + cold_additional`), causing `gasUsed`, OOG boundary, `stateRoot`, and `receiptsRoot` divergence against `besu` (which queries `gasCalculator.getWarmStorageReadCost()`) and against `evm2`'s own `CALL` semantics.

### ethrex

- **Surface #1 (BAL inline bytecode):** `seed_one_address_info_from_bal` (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:54-168`) parses BAL code via `code_from_bal(&entry.new_code)` (`:89,206-215`) and explicitly inserts it into the code table (`:162-165`: `db.codes.entry(hash).or_insert(code_obj); db.bal_seeded_code_hashes.insert(hash);`), guaranteeing hash-based code hits for same-block deployments.
- **Surface #2 (Pre-EIP-8037 block gas admission):** `check_gas_limit` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:263-275`) checks uncapped `tx_gas_limit > block_gas_limit.saturating_sub(block_gas_used)` (`:268`) pre-Amsterdam; `check_2d_gas_allowance` (`:423-457`) caps `regular_contrib = tx_gas.min(TX_MAX_GAS_LIMIT_AMSTERDAM)` strictly on Amsterdam. `default_hook.rs:75-88` enforces `POST_OSAKA_GAS_LIMIT_CAP` on Osaka.
- **Surface #3 (Blob gas admission):** `verify_blob_gas_usage` (`vendor/ethrex/crates/common/validation.rs:378-414`) sums blob gas across all block transactions and enforces `blob_gas_used <= max_blob_gas_per_block`, `blobs_in_block <= max_blob_number_per_block`, and `header.blob_gas_used == blob_gas_used`.
- **Surface #4 (Refund underflow):** `vm.substate.refunded_gas` is `u64`; `compute_gas_refunded` (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:483-488`) caps `refunded_gas.min(ctx_result.gas_used / MAX_REFUND_QUOTIENT)` and `compute_actual_gas_used` (`:491-505`) uses `checked_sub`.
- **Surface #5 (EIP-2780 top-level delegation warm cost):** `vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:265-279` uses compile-time constant `WARM_ADDRESS_ACCESS_COST` (`100`, `gas_cost.rs:176`) and `cold_account_access_cost(fork)` (no per-chain mutable gas-param table).

### nethermind

- **Surface #1 (BAL inline bytecode):** `vendor/nethermind/src/Nethermind/Nethermind.State/BlockAccessListBasedWorldState.cs:35,52-53,73,345-359,572-602` pre-indexes all BAL code changes once per block via `_codeChangesByHash = _suggestedBlockAccessList?.GetCodeChangesByHash()` (`:73`) and serves both `GetCode(Address)` and `GetCode(in ValueHash256 codeHash)` (`TryGetDeclaredCode`) from entries with `entry.Index < _blockAccessIndex`.
- **Surface #2 (Pre-EIP-8037 block gas admission):** `Eip8037BlockGasInclusionCheck.cs:18-78` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/Eip8037BlockGasInclusionCheck.cs:72`) computes `executionReservation = spec.IsEip8037Enabled ? WorstCaseExecution(tx.GasLimit) : tx.GasLimit` — uncapped pre-EIP-8037, capped only when `IsEip8037Enabled`.
- **Surface #3 (Blob gas admission):** `BlockValidator.cs:454-469` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/BlockValidator.cs`) sums block transaction blob gas and enforces `blobGasUsed <= spec.GasCosts.MaxBlobGasPerBlock` and `blobGasUsed == block.Header.BlobGasUsed`.
- **Surface #4 (Refund underflow):** `TransactionProcessor.cs:2072-2087` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:2076`) explicitly branches on signed `long refund`: `ulong operationGas = refund >= 0 ? spentGas - (ulong)refund : spentGas + (ulong)(-refund);` and reports `refund > 0 ? (ulong)refund : 0` (`:2087`).
- **Surface #5 (EIP-2780 top-level delegation warm cost):** `TransactionProcessor.cs:1496-1519` charges top-level delegation target access via the unified `TGasPolicy.TryConsumeAccountAccessGas` (`EthereumGasPolicy.cs:264-289`), which charges `spec.GasCosts.ColdAccountAccessCost` (`:305`) if cold and constant `GasCostOf.WarmStateRead` (`100`, `:287`) if warm — matching its in-EVM `CALL` path (`VirtualMachine.GuestHandlers.zkevm.cs:3344`).

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind | Verdict |
|---|---|---|---|---|---|---|---|
| #1 BAL inline bytecode lookup by hash | `ReaderWithBlockLevelAccessList.Code` serves BAL code directly | `BonsaiBalWorldStateUpdateAccumulator.onCodeValueLoaded` overlays BAL code | `NewVersionMap` seeds `seedCodeBytes` into `VersionMap` | `CacheDB::get_account` omits `insert_contract_inner` for BAL code; **contained** in `reth` consensus by `State` inline-code fast path (`debug_traceCall` RPC exposed) | `seed_one_address_info_from_bal` inserts into `db.codes` | `BlockAccessListBasedWorldState` pre-indexes `_codeChangesByHash` | `contained` (consensus) |
| #2 Pre-EIP-8037 block gas admission (`evm2#1228`) | `CheckGasLimitCap` then uncapped `CheckGasLegacy` | Uncapped `txGasLimit <= remainingExecution` pre-Amsterdam | `InclusionContributions` returns uncapped `(gas, 0)` when `!isAmsterdam` | Compares `min(L, C) > A` even when `!separate_block_gas`; **contained** on Osaka by `validate_tx_gas_limit_cap` (error-order diff only when `C <= A < L`) | Uncapped `tx_gas_limit` check pre-Amsterdam | `IsEip8037Enabled ? WorstCaseExecution(tx.GasLimit) : tx.GasLimit` | `contained` |
| #3 Parallel BAL blob gas admission | `eip4844.go` + `ValidateBody` header & sum check | `BlobGasValidationRule` + `AbstractBlockProcessor` sum check | `GasPool.CheckBlockGasInclusion` per-tx + `SubBlobGas` | `bal/execute.rs` + `commit_transaction` + `EthBlockRules::new` omit per-tx cap; **contained** in live `reth` by 3 `EthBeaconConsensus` checks | `verify_blob_gas_usage` cap & header equality | `BlockValidator` cap & header equality | `contained` |
| #4 `GasTracker::used()` negative refund (`evm2#1249`) | `uint64` refund (`calcRefund`) | Signed `long` `Math.min` (`AmsterdamGasCalculator`) | `uint64` refund; `SubRefund` rejects underflow | `self.spent().saturating_sub(self.refunded as u64)` wraps negative `i64` to `0`; **0 callers** outside `gas.rs` (`final_refund` guards `<= 0`) | `u64` `refunded_gas` + `checked_sub` | Explicit `refund >= 0` branch before `ulong` cast | `contained` (dead code) |
| #5 EIP-2780 top-level delegate warm cost (`evm2#1247`) | Constant `WarmAccountAccessAmsterdam` (100) | Dynamic `gasCalculator.getWarmStorageReadCost()` | Constant `WarmStorageReadCostEIP2929` (100) | Hardcodes `WARM_STORAGE_READ_COST` (100) while reading dynamic `cold_account_additional_cost()` and `GasId::WarmStorageReadCost` elsewhere | Constant `WARM_ADDRESS_ACCESS_COST` (100) | Unified `TryConsumeAccountAccessGas` with `GasCostOf.WarmStateRead` (100) | **`custom-chain`** (`splits: [reth]`) |

## Empirical tests

### Verification probe

The static source-pattern and arithmetic verification probe [check_evm2_unshipped_consensus.py](probe/check_evm2_unshipped_consensus.py) inspects all six vendored client trees, checks the `reth` -> `evm2 v1.0.0` Cargo pin, verifies every file/line cited above, runs an exhaustive 162-triple truth-table proof for Surface #2, performs an exhaustive `.used()` caller scan across all of `vendor/evm2/crates/` and `vendor/reth/crates/` for Surface #4, and computes exact custom-chain gas deltas for Surface #5.

**Scope disclosure:** This probe performs static source inspection and arithmetic verification only; live 6-client differential execution has not yet been run (`status: source-code-reviewed`).

```text
$ python3 items/189/probe/check_evm2_unshipped_consensus.py
Item 189 probe: Unshipped evm2 post-v1.0.0 consensus and parallel-BAL bugs live in reth
== 0. Version pin verification ==
  [PASS] reth/Cargo.toml pins evm2 = 1.0.0 (line 452)
  [PASS] evm2/Cargo.toml workspace version is 1.0.0 (line 20)

== 1. Surface #1: BAL inline bytecode caching in parallel execution ==
  [PASS] evm2 CacheDB::get_account caches backing-DB inline code (cache.rs:336)
  [PASS] evm2 CacheDB::get_account overlays BAL account (cache.rs:336)
  [PASS] evm2 CacheDB::get_account does NOT insert BAL inline code into self.cache.contracts (BUG CONFIRMED in CacheDB)
  [PASS] evm2 CacheDB::get_code_by_hash consults only self.cache.contracts then self.db (cache.rs:374)
  [PASS] evm2 BAL AccountInfoBal::populate_account_info attaches inline Bytecode to AccountInfo.code (evm/bal/account.rs:190)
  [PASS] evm2 AccountHandle::load_code short-circuits on inline BAL code (state/account.rs:480)
  [PASS] evm2 AccountHandle::original_code short-circuits on inline BAL code (state/account.rs:503)
  [PASS] evm2 State::code_untracked short-circuits on inline BAL code (state/mod.rs:742)
  [PASS] reth parallel BAL make_db hands raw StateProviderDatabase (no outer CacheDB) (payload_validator.rs:1266)
  [PASS] reth BAL workers run execute_transaction_without_commit without committing to worker CacheDB (bal/worker.rs:124)
  [PASS] reth debug_traceCall passes BAL-attached StateCacheDb to inspector.get_trace (non-consensus RPC surface) (rpc/rpc/src/debug.rs:694)
  [PASS] geth ReaderWithBlockLevelAccessList serves BAL code directly (reader_eip_7928.go:280)
  [PASS] besu BonsaiBalWorldStateUpdateAccumulator overlays BAL code (line 88)
  [PASS] erigon NewVersionMap seeds BAL code bytes into VersionMap (versionmap.go:620)
  [PASS] ethrex seed_one_address_info_from_bal inserts BAL code into db.codes (gen_db.rs:163)
  [PASS] nethermind BlockAccessListBasedWorldState pre-indexes BAL code by hash (line 73)

== 2. Surface #2: Pre-EIP-8037 block gas admission bug (evm2#1228) ==
  [PASS] evm2 compares capped regular_limit > available in !separate_block_gas branch (block/ethereum/mod.rs:494 (BUG CONFIRMED))
  [PASS] evm2 legacy.rs enforces validate_tx_gas_limit_cap (legacy.rs:41)
  [PASS] evm2 eip2930.rs enforces validate_tx_gas_limit_cap (eip2930.rs:42)
  [PASS] evm2 eip1559.rs enforces validate_tx_gas_limit_cap (eip1559.rs:47)
  [PASS] evm2 eip4844.rs enforces validate_tx_gas_limit_cap (eip4844.rs:55)
  [PASS] evm2 eip7702.rs enforces validate_tx_gas_limit_cap (eip7702.rs:56)
  [PASS] Boolean equivalence ((min(L,C) > A) || (L > C)) == ((L > A) || (L > C)) verified on 162 edge triples (contained on standard Osaka)
  [PASS] Counterexample C=16,777,216 <= A=20,000,000 < L=25,000,000: validate_transaction_gas_limit returns Ok (min(L,C)=16777216 <= A=20000000 < L=25000000)
  [PASS] geth uses uncapped CheckGasLegacy pre-Amsterdam (state_transition.go:696)
  [PASS] besu uses uncapped txGasLimit <= remainingExecution pre-Amsterdam (BlockGasAccountingStrategy.java:64)
  [PASS] erigon InclusionContributions returns uncapped (gas, 0) when !isAmsterdam (gaspool.go:213)
  [PASS] ethrex checks uncapped tx_gas_limit pre-Amsterdam (backends/levm/mod.rs:268)
  [PASS] nethermind uses uncapped tx.GasLimit when !IsEip8037Enabled (Eip8037BlockGasInclusionCheck.cs:72)

== 3. Surface #3: reth parallel BAL per-tx blob gas admission ==
  [PASS] evm2 EthBlockRules::new defaults max_blob_gas_per_block to None (block/ethereum/mod.rs:67)
  [PASS] evm2 commit_transaction does NOT call validate_transaction_blob_gas (block/ethereum/mod.rs:567)
  [PASS] reth EthBlockExecutor::new does NOT populate EthBlockRules.max_blob_gas_per_block (ethereum/evm/src/executor.rs:92)
  [PASS] reth bal/execute.rs commit loop omits per-tx blob gas admission (bal/execute.rs:163)
  [PASS] reth layer 1: validate_4844_header_standalone enforces header.blob_gas_used <= max_blob_gas_per_block (consensus/common/src/validation.rs:263)
  [PASS] reth layer 2: validate_cancun_gas enforces sum(tx blob gas) == header.blob_gas_used (consensus/common/src/validation.rs:76)
  [PASS] reth layer 3: validate_block_post_execution_with_bal_hashes enforces header == result.blob_gas_used (ethereum/consensus/src/validation.rs:85)
  [PASS] reth EthBeaconConsensus::validate_block_post_execution dispatches to validate_block_post_execution_with_bal_hashes (ethereum/consensus/src/lib.rs:125)
  [PASS] reth PayloadValidator wires both pre-exec and post-exec blob gas checks around BAL execution (payload_validator.rs:1027,1484 (CONTAINED))
  [PASS] geth enforces header.BlobGasUsed <= maxBlobGas()
  [PASS] besu BlobGasValidationRule enforces headerBlobGasUsed <= currentBlobGasLimit
  [PASS] erigon GasPool enforces per-tx blobGas <= gp.blobGas
  [PASS] ethrex verify_blob_gas_usage enforces blob_gas_used <= max_blob_gas_per_block
  [PASS] nethermind BlockValidator enforces blobGasUsed <= MaxBlobGasPerBlock

== 4. Surface #4: GasTracker::used() negative-refund underflow (evm2#1249) ==
  [PASS] evm2 GasTracker::used casts i64 self.refunded as u64 before saturating_sub (interpreter/gas.rs:307 (BUG CONFIRMED))
  [PASS] Arithmetic demo: spent=50_000, refunded=-1 => (-1i64 as u64)=u64::MAX => saturating_sub=0 (buggy_used=0)
  [PASS] Zero `.used()` callers anywhere across vendor/evm2/crates and vendor/reth/crates outside gas.rs (callers=0 (CONTAINED / DEAD CODE))
  [PASS] evm2 real settlement final_refund guards refunded() <= 0 (interpreter/host.rs:71)
  [PASS] geth calcRefund uses unsigned uint64 refund
  [PASS] besu AmsterdamGasCalculator caps refund via signed long Math.min
  [PASS] erigon SubRefund rejects underflow on uint64 refund
  [PASS] ethrex uses u64 refunded_gas with min cap (default_hook.rs:483)
  [PASS] nethermind explicitly branches on signed refund >= 0 before ulong cast

== 5. Surface #5: EIP-2780 top-level delegate hardcoded warm cost (evm2#1247) ==
  [PASS] evm2 top-level EIP-2780 delegation reads dynamic cold_additional but hardcodes WARM_STORAGE_READ_COST (100) (ethereum/mod.rs:604 (CUSTOM-CHAIN BUG CONFIRMED))
  [PASS] evm2 same file uses GasId::WarmStorageReadCost dynamically (with unit test overriding it to 200) (ethereum/mod.rs:966 and test :1630)
  [PASS] evm2 in-EVM CALL uses dynamic gas_params.get(GasId::WarmStorageReadCost) (instructions/system.rs:102)
  [PASS] Default Amsterdam schedule has WarmStorageReadCost == 100 (no mainnet split) (version/gas_params.rs:604)
  [PASS] Custom-chain delta when WarmStorageReadCost=200: warm=100 vs 200 (-100 gas), cold=3000 vs 3100 (-100 gas) (impact: custom-chain, splits: [reth])
  [PASS] besu TopLevelTransactionSupport queries gasCalculator.getWarmStorageReadCost() dynamically (TopLevelTransactionSupport.java:107)
  [PASS] geth uses protocol constant WarmAccountAccessAmsterdam
  [PASS] erigon HandleRuntimeCall uses protocol constant WarmStorageReadCostEIP2929
  [PASS] ethrex uses constant WARM_ADDRESS_ACCESS_COST
  [PASS] nethermind uses unified TryConsumeAccountAccessGas with GasCostOf.WarmStateRead

ALL CHECKS PASSED.
Classification: impact=custom-chain, splits=[reth]
  - Surfaces #1, #2, #3, #4: contained in stock reth (bugs confirmed in evm2 v1.0.0 / bal/execute.rs)
  - Surface  #5 (evm2#1247): custom-chain consensus split when WarmStorageReadCost != 100
```

### Fuzzing vectors

#### F1 — Same-block BAL deployment followed by call + RPC `debug_traceCall` (Surface #1)

- **Pre-state:** Amsterdam fork active (`EIP-7928`). Sender `A` (`0x1111...1111`, balance `10 ETH`, nonce `0`). No code at CREATE address `C = keccak256(rlp([A, 0]))[12:]`.
- **Trigger:** Two-tx block with valid EIP-7928 BAL recording `C`'s `code_change` at block access index `1`:
  - `tx0` (index `1`, from `A`, `to: None`, `gas_limit: 200_000`): initcode `0x656042600055006000526006601af3` deploying runtime bytecode `0x604260005500` (`PUSH1 0x42 PUSH1 0x00 SSTORE STOP`) at `C`.
  - `tx1` (index `2`, from `A`, `to: C`, `gas_limit: 100_000`, `data: 0x`): calls `C`, writing `slot[0] = 0x42`.
  - Secondary RPC trigger: `debug_traceCall` against block at `tx_index = 1` with `prestateTracer` / JS tracer reading `C`'s bytecode via `db.get_code_by_hash`.
- **Per-client expected outcome:**
  - Block consensus (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`): **all 6 agree** (`tx1` succeeds, `C.storage[0] == 0x42`, matching `stateRoot`, `receiptsRoot`, `blockAccessListHash`). In `reth`, `State`'s inline `AccountInfo.code` fast path avoids `CacheDB::get_code_by_hash`.
  - Direct `CacheDB::get_code_by_hash(&keccak256(0x604260005500))` after `CacheDB::get_account(&C)` (and `reth` `debug_traceCall` inspector path): `reth`/`evm2` misses `self.cache.contracts` and falls back to pre-block `self.db`, returning empty/missing bytecode while the other 5 clients serve `0x604260005500`.
- **Divergence claim:** None on consensus roots (`contained`); non-consensus divergence in `CacheDB::get_code_by_hash` / `debug_traceCall` tracing output.

#### F2 — Osaka transaction with `tx_gas_limit > block_available_gas >= EIP-7825 cap` (Surface #2, `evm2#1228`)

- **Pre-state:** Osaka fork active (`EIP-7825` cap `C = 16,777,216`; `!EIP-8037`), block `gas_limit = 30,000,000`. Sender `A` (`balance: 100 ETH`, `nonce: 0`), gas-burner contract `B` consuming `10,000,000` gas.
- **Trigger:** Two-tx block:
  - `tx0`: calls `B` with `gas_limit = 10,000,000`, using `10,000,000` gas (`block_available_gas` `A = 20,000,000`).
  - `tx1`: EIP-1559 transfer from `A` with `gas_limit = 25,000,000` (`C = 16,777,216 <= A = 20,000,000 < L = 25,000,000`).
- **Per-client expected outcome:**
  - `besu`, `erigon`, `ethrex`, `nethermind`: reject `tx1` at block-gas admission (`25,000,000 > 20,000,000`).
  - `geth`: rejects `tx1` at `CheckGasLimitCap` (`25,000,000 > 16,777,216`) before gas-pool check.
  - `reth`/`evm2`: `validate_transaction_gas_limit(25_000_000)` falsely returns `Ok(())` because `min(25_000_000, 16_777_216) <= 20,000,000`, then `validate_tx_gas_limit_cap` rejects `tx1` with `GasLimitCapExceeded`.
- **Divergence claim:** None on block validity (`contained` — all 6 reject the block); error-ordering divergence on standard Osaka and false admission only for standalone `validate_transaction_gas_limit` callers.

#### F3 — Amsterdam parallel-BAL block exceeding `max_blob_gas_per_block` (Surface #3)

- **Pre-state:** Amsterdam fork active (`EIP-7928`, `EIP-4844` with `max_blobs_per_block = M`, `max_blob_gas_per_block = M * 131,072`). Sender `A` with `100 ETH`.
- **Trigger:** Block containing `M + 1` EIP-4844 blob transactions (each carrying 1 blob = `131,072` blob gas, total `(M + 1) * 131,072`) with valid BAL and header `blob_gas_used` set either to `(M + 1) * 131,072` (case a) or `M * 131,072` (case b).
- **Per-client expected outcome:**
  - All 6 clients reject the block on Engine API `newPayload`. In `reth`, `bal::execute_block` alone commits all `M + 1` transactions without error (`max_blob_gas_per_block: None` and no blob check in `bal/execute.rs`), but `PayloadValidator` rejects case (a) via `validate_4844_header_standalone` and case (b) via `validate_cancun_gas` and `validate_block_post_execution_with_bal_hashes`.
- **Divergence claim:** None on live Engine API consensus (`contained`); direct library callers of `bal::execute_block` without `EthBeaconConsensus` accept the over-cap block.

#### F4 — `GasTracker::used()` with negative refund counter (Surface #4, `evm2#1249`)

- **Pre-state:** Unit/library harness invoking `GasTracker::new(100_000)`, spending `50_000` gas, and calling `record_refund(-1)` (e.g. refund reversal semantics).
- **Trigger:** Evaluate `tracker.used()` vs real transaction finalization `MessageResultExt::final_refund`.
- **Per-client expected outcome:**
  - `evm2` `GasTracker::used()` returns `0` (via `50_000u64.saturating_sub(u64::MAX)`); `evm2` real tx settlement (`final_refund`) clamps `refunded <= 0` to `0` and charges `50_000` gas.
  - `geth`, `besu`, `erigon`, `ethrex`, `nethermind`: never underflow (`uint64`/`u64` refunds or signed `refund >= 0` branch), charging `50_000` gas.
- **Divergence claim:** None on live consensus (`contained` — zero callers in `evm2` or `reth`).

#### F5 — Custom Amsterdam chain with `WarmStorageReadCost = 200` calling EIP-7702 delegated EOA (Surface #5, `evm2#1247`)

- **Pre-state:** Custom Amsterdam-derived chain (`EIP-2780`, `EIP-7702`, `EIP-8037`, `EIP-8038`) with custom gas schedule overriding `WarmStorageReadCost = 200` (keeping Amsterdam's `ColdAccountAdditionalCost = 2900`, `TxBaseStipend = 12_000`, `TxAccessListAddressCost = 4_180` per `version/gas_params.rs:601-620`).
  - Sender `A` (`0x1111...1111`, balance `10 ETH`, nonce `0`).
  - Delegated EOA `D` (`0x2222...2222`, code `0xef0100` || `T`).
  - Delegate target `T` (`0x3333...3333`, code `0x600160005500` — `PUSH1 1 PUSH1 0 SSTORE STOP`).
- **Trigger:** EIP-2930 / EIP-1559 transaction from `A` to `D` with `accessList: [(T, [])]` (pre-warming `T`), `value = 0`, `data = 0x`, and `gas_limit = intrinsic + 150` (specifically tight between `intrinsic + 100` and `intrinsic + 200`; or ample `gas_limit = 100_000` to observe `gasUsed` delta even without OOG).
- **Per-client expected outcome:**
  - `reth` (`evm2 v1.0.0`): `prepare_initial_frame` (`ethereum/mod.rs:613`) charges hardcoded `WARM_STORAGE_READ_COST = 100` for warm target `T` instead of `200`. Under tight `gas_limit = intrinsic + 150`, `T` enters execution (remaining `50` gas) instead of halting OOG at delegation resolution; under `gas_limit = 100_000`, `reth` reports `100` fewer gas used (and pays `100 * effective_gas_price` less to coinbase / refunds `100 * effective_gas_price` more to `A`). For cold `T` (omitting `accessList`), `reth` charges `100 + 2900 = 3000` instead of `200 + 2900 = 3100` — still `100` gas short.
  - `besu` (with matching custom `GasCalculator` returning `getWarmStorageReadCost() == 200`): `TopLevelTransactionSupport.chargeAccountAccess` (`:107`) charges `200` for warm `T` (or `cold` for cold `T`), halting OOG under `intrinsic + 150` and recording `+100` higher `gasUsed` under `100_000`.
  - (`geth`, `erigon`, `ethrex`, `nethermind` hardcode `100` globally across both top-level and opcode paths since they do not expose a configurable warm-read gas schedule.)
- **Divergence claim:** On a custom chain overriding `WarmStorageReadCost != 100`, `reth` (`evm2 v1.0.0`) diverges in `stateRoot` (sender/coinbase balances and, at the tight OOG boundary, `D.storage[0]`) and `receiptsRoot` (`status` and `cumulativeGasUsed`) from dynamic-schedule clients (`besu`) and even from `evm2`'s own in-EVM `CALL` gas table.

## Conclusion

Auditing all five unshipped post-v1.0.0 `evm2` and parallel-BAL surfaces live in `reth` (`v2.12.1-116`, pinning `evm2 = "1.0.0"`) across all six execution clients confirms that **none of the five surfaces produces a mainnet Prague, Osaka, or Amsterdam consensus split**, while **one surface (`evm2#1247`) produces a concrete `custom-chain` consensus split (`splits: [reth]`)**:

- **Contained in stock `reth` (4 surfaces):** Surface #1 (`CacheDB::get_account` omitting BAL bytecode insertion) is masked on `reth`'s parallel BAL consensus path by `State`'s inline-code fast path and raw `StateProviderDatabase` wiring, leaking only to direct `CacheDB` / `debug_traceCall` RPC consumers; Surface #2 (`evm2#1228`) is algebraically masked on standard Osaka by `validate_tx_gas_limit_cap` across all five tx handlers; Surface #3 (omitted parallel-BAL blob gas admission) is blocked by three `EthBeaconConsensus` checks in `PayloadValidator`; Surface #4 (`evm2#1249`) is dead code with zero callers in `evm2` or `reth`.
- **Custom-chain split (1 surface):** Surface #5 (`evm2#1247`) hardcodes `WARM_STORAGE_READ_COST` (`100`) on EIP-2780 top-level EIP-7702 delegation while adjacent code and `besu` query dynamic warm storage read cost, causing a `100 - W` gas divergence (`stateRoot` and `receiptsRoot` split) on any custom chain setting `WarmStorageReadCost != 100`.
- **Recommended remediation:** Upgrade `reth`'s `evm2` dependency past `v1.0.0` (picking up `evm2#1228`, `evm2#1247`, `evm2#1249`, and `CacheDB::get_account` BAL contract caching), and populate `EthBlockRules.max_blob_gas_per_block` + enforce per-tx blob gas admission in `bal/execute.rs` so standalone callers and early-abort parallel execution enforce EIP-4844 caps consistently.
