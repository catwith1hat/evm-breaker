---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [26, 64, 93, 114, 157]
eips: [EIP-2780, EIP-7623, EIP-7778, EIP-7825, EIP-7976, EIP-7981, EIP-8037]
splits: [geth, ethrex]
# main_md_summary: EIP-8037 reinterprets EIP-7825's 2^24 tx cap as execution-gas-only and adds TX_MAX_TOTAL_GAS_LIMIT = 2^32-1. May 2026 audit flagged geth (skipped cap on Amsterdam) and ethrex (disabled cap entirely); both fixed upstream by 2026-12-13, with all 6 clients (including evm2/reth and nethermind) now aligned on consensus gas-cap, 2D inclusion, and reservoir-split rules.
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 161: EIP-8037 runtime regular-gas cap at Amsterdam

## Summary

**2026-12-13 re-audit verdict: remediated upstream across all six clients (`remediated: true`, `status: source-code-reviewed`).**

EIP-8037 (State Creation Gas Cost Increase; `vendor/EIPs/EIPS/eip-8037.md`, Last Call, deadline 2026-11-01) reinterprets EIP-7825's `TX_MAX_GAS_LIMIT = 16,777,216` (`2^24`) so that it bounds **execution gas** (formerly termed "regular gas") while state creation gas can exceed `2^24` through the state-gas reservoir, subject to a new absolute per-transaction ceiling `TX_MAX_TOTAL_GAS_LIMIT = 4,294,967,295` (`2^32 - 1`).

Normative transaction-validation and reservoir-split rules in `vendor/EIPs/EIPS/eip-8037.md:31-40, 72-104, 236-282, 413`:

1. **Absolute total gas limit cap:** `tx.gas <= TX_MAX_TOTAL_GAS_LIMIT` (`2^32 - 1`), superseding EIP-7825's flat `tx.gas <= 2^24` (which remains active on Osaka pre-Amsterdam).
2. **Intrinsic / floor execution-gas cap:** `max(intrinsic_gas, calldata_floor_gas_cost) <= TX_MAX_GAS_LIMIT` (`2^24`), where `intrinsic_gas` is state-independent per EIP-2780 (anchored on the decomposed base, with EIP-7976/7981 64 gas/byte data floor and EIP-8038 `7,816` per-auth base).
3. **2D block inclusion check:** `min(TX_MAX_GAS_LIMIT, tx.gas) <= block_gas_limit - block_execution_gas_used` **and** `tx.gas <= block_gas_limit - block_state_gas_used`.
4. **Reservoir-enforced runtime execution-gas cap:**
   ```python
   evm_gas = tx.gas - intrinsic_gas
   execution_gas_budget = TX_MAX_GAS_LIMIT - intrinsic_gas
   gas_left = min(execution_gas_budget, evm_gas)
   state_gas_reservoir = evm_gas - gas_left
   ```
   Execution-gas charges draw strictly from `gas_left`; state-gas charges draw from `state_gas_reservoir` first and spill into `gas_left` (with LIFO refills and cross-frame spill repayment on child success). Per the rationale (`eip-8037.md:413`), *"Exceeding the execution gas budget behaves identically to running out of gas — no special error is needed."*
5. **2D block accounting (with EIP-7778):** `tx_execution_gas = max(tx_gas_used_before_refund - tx_state_gas, calldata_floor_gas_cost)`, `tx_state_gas = evm_state_gas_used`, and `block.gas_used = max(block_execution_gas_used, block_state_gas_used)`.

**Historical May 2026 findings (`2026-05-09` pins):** On early incomplete Amsterdam branches, `geth` (`v1.17.2-116-g73944e329`, `core/state_transition.go:392-394`) skipped the EIP-7825 admission check on Amsterdam without yet enforcing either the `max(intrinsic, floor) <= 2^24` cap, `TX_MAX_TOTAL_GAS_LIMIT`, or the reservoir `gas_left` split; `ethrex` (`v4.0.1-rc.2-740-g1780e4cd5`, `crates/common/validation.rs:150`) disabled the cap entirely on Amsterdam; `besu` added an explicit post-frame `regularConsumed > 2^24` check; `erigon` and legacy `revm` enforced the intrinsic cap; and `nethermind` was an unverified gap. That audit flagged `splits: [geth, ethrex]` at `impact: mainnet-glamsterdam`.

**2026-12-13 status:** Direct source inspection across all six client trees shows that **both `geth` and `ethrex` remediated the May 2026 gaps**, `reth` migrated to `alloy-rs/evm2 v1.0.0`, the `nethermind` verification gap is closed, and **all six clients now agree on every consensus surface** (total cap `2^32 - 1`, Osaka flat cap `2^24`, intrinsic/floor cap `2^24`, 2D block inclusion check, reservoir split capping runtime execution gas at `2^24 - intrinsic`, and 2D pre-refund block gas accounting). One minor **non-consensus** mempool difference remains in `ethrex` (its txpool omits `max(intrinsic, floor) <= 2^24` at admission, deferring deterministic rejection to LEVM execution/payload building). Full 6-client runtime differential execution on the 2026-12-13 pins remains pending (`status: source-code-reviewed`).

## Question

Under EIP-8037 (Last Call) at Amsterdam, do all six clients enforce the same consensus gas-limit caps and execution-vs-state accounting at the same pipeline points?

Surfaces audited:

1. **Absolute per-tx total cap (Amsterdam):** `tx.gas <= TX_MAX_TOTAL_GAS_LIMIT` (`2^32 - 1 = 4,294,967,295`).
2. **Flat per-tx cap (Osaka pre-Amsterdam):** EIP-7825 `tx.gas <= TX_MAX_GAS_LIMIT` (`2^24 = 16,777,216`).
3. **Pre-execution intrinsic & calldata-floor execution cap (Amsterdam):** `max(intrinsic_gas, calldata_floor_gas_cost) <= 2^24` (using EIP-2780 decomposed base, EIP-7976/7981 64 gas/byte data floor, and EIP-8038 `7,816` per-auth intrinsic cost).
4. **Pre-tx 2D block inclusion check (Amsterdam):** `min(2^24, tx.gas) <= block_gas_limit - block_execution_gas_used` and `tx.gas <= block_gas_limit - block_state_gas_used`.
5. **Runtime execution-gas cap via reservoir split:** `gas_left = min(2^24 - intrinsic_gas, tx.gas - intrinsic_gas)`, `state_gas_reservoir = (tx.gas - intrinsic_gas) - gas_left`, with execution opcodes unable to draw from the reservoir (exhaustion produces standard OOG halt while preserving unspent reservoir) and state gas excluded from the `2^24` cap.
6. **Block gas accounting (EIP-8037 + EIP-7778):** `tx_execution_gas = max(tx_gas_used_before_refund - tx_state_gas, calldata_floor_gas_cost)` and `block.gas_used = max(sum_execution, sum_state)`.

## Hypotheses

- **H1 (High `tx.gas` accepted up to `2^32 - 1`).** Complete Amsterdam implementations allow `tx.gas > 2^24` up to `TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1` (subject to 2D block gas headroom), while rejecting `tx.gas > 2^32 - 1` before execution.
- **H2 (Runtime execution gas bounded at `2^24` by reservoir split).** Complete Amsterdam implementations cap `gas_left` at `2^24 - intrinsic_gas` and place overflow in `state_gas_reservoir`, so any execution loop attempting to consume more than `2^24` execution gas halts out-of-gas cleanly with the unspent reservoir preserved (no block invalidation, no unbounded execution burn).
- **H3 (Intrinsic/floor execution gas above `2^24` uniformly rejected).** Any Amsterdam tx with `max(intrinsic_gas, calldata_floor_gas_cost) > 2^24` is rejected as an invalid transaction before execution, regardless of `tx.gas`.
- **H4 (State gas excluded from the `2^24` cap and bounded by 2D block headroom).** State gas draws from `state_gas_reservoir` (above `2^24`) without tripping the execution-gas cap, while pre-tx 2D inclusion enforces both `min(2^24, tx.gas) <= execution_available` and `tx.gas <= state_available`.
- **H5 (May 2026 `geth`/`ethrex` splits closed; `nethermind` verified).** Both `geth` and `ethrex` now enforce H1–H4 identically to `besu`, `erigon`, `evm2`/`reth`, and `nethermind` on all consensus paths, and `besu`'s extra post-frame check cannot diverge from the reservoir split.
- **H6 (Osaka regression guard).** On Osaka without Amsterdam, all six clients retain EIP-7825's flat `tx.gas <= 2^24` rejection.

## Findings

### geth

**2026-05-09 (historical, `v1.17.2-116-g73944e329`):** Confirmed laxer than spec. `core/state_transition.go:392-394` gated the EIP-7825 check on `if !isAmsterdam && isOsaka`, skipping the pre-execution check on Amsterdam entirely; `buyGas()` at line 362 only soft-capped pool deduction at `min(GasLimit, MaxTxGas)` with no intrinsic-cap rejection, no `TX_MAX_TOTAL_GAS_LIMIT`, and no reservoir `gas_left` cap.

**2026-12-13 re-audit (`v1.17.11-40-gd8087aba2`): Remediated — fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

- **Constants (`vendor/go-ethereum/params/protocol_params.go:31-32, 107`):**
  `MaxTxGas = 1 << 24` (`16,777,216`), `MaxTxTotalGas = 1<<32 - 1` (`4,294,967,295`), `ExecutionPerAuthBaseCost = 7816`.
- **Total & Osaka gas-limit caps (`vendor/go-ethereum/core/state_transition.go:593-598, 705-713`):**
  `preCheck()` calls `CheckGasLimitCap(msg.GasLimit, rules)`:
  ```go
  if rules.IsAmsterdam && gasLimit > params.MaxTxTotalGas {
      return fmt.Errorf("%w (cap: %d, tx: %d)", ErrGasLimitTooHigh, params.MaxTxTotalGas, gasLimit)
  }
  if !rules.IsAmsterdam && rules.IsOsaka && gasLimit > params.MaxTxGas {
      return fmt.Errorf("%w (cap: %d, tx: %d)", ErrGasLimitTooHigh, params.MaxTxGas, gasLimit)
  }
  ```
- **Intrinsic & calldata-floor execution cap (`vendor/go-ethereum/core/state_transition.go:747, 822-853`):**
  `CheckIntrinsicGas` checks `gasLimit < intrinsicGas`, `gasLimit < floorDataGas` (Prague+), and:
  ```go
  if rules.IsAmsterdam && !skipExecutionGasCap && max(intrinsicGas, floorDataGas) > params.MaxTxGas {
      return 0, 0, fmt.Errorf("%w: intrinsic cost %v, floor: %v", ErrFloorDataGas, intrinsicGas, floorDataGas)
  }
  ```
  Both `IntrinsicGas` (`:80-162`) and `FloorDataGas` (`:200-259`) use EIP-2780's decomposed `intrinsicBaseGasEIP2780` (`:166-197`) and EIP-7976/7981's 64 gas/byte floor.
- **2D block gas inclusion (`vendor/go-ethereum/core/state_transition.go:689-695`, `core/gaspool.go:64-72`, `core/state_processor_parallel.go:270`):**
  Both sequential (`preCheck`) and parallel (`processParallel`) paths run `gp.CheckGasAmsterdam(min(msg.GasLimit, params.MaxTxGas), msg.GasLimit)`, verifying `initial - cumulativeExecution >= min(tx.gas, 2^24)` and `initial - cumulativeState >= tx.gas`.
- **Reservoir split & runtime cap (`vendor/go-ethereum/core/state_transition.go:534-540`, `core/vm/gascosts.go:86-163, 209-299`):**
  `initRuntimeGasBudget` sets `evmGas = msg.GasLimit - intrinsicGas`, `gasLeft = min(params.MaxTxGas - intrinsicGas, evmGas)`, and `st.gasRemaining = vm.NewGasBudget(gasLeft, evmGas - gasLeft)`. Execution charges deduct solely from `ExecutionGas` (`ChargeExecutionOnly` / `charge`), while state charges draw from `StateGas` before spilling into `ExecutionGas` (tracking `Spilled` for LIFO `RefundState` and `Absorb`). Exhausting `ExecutionGas` halts OOG while `ExitHalt()` preserves the reservoir (`gascosts.go:232-247`).
- **Block accounting & txpool (`core/state_transition.go:1067-1123`, `core/gaspool.go:92-104, 141-151`, `core/txpool/validation.go:93, 132`):**
  `txExecutionGas = max(gasUsedBeforeRefund - txStateGas, floorDataGas)` (EIP-7778 pre-refund + EIP-8037 per-dimension floor), `gp.Used() = max(cumulativeExecution, cumulativeState)`. Txpool enforces both `CheckGasLimitCap` and `CheckIntrinsicGas`.

### besu

**2026-05-09 (historical, `26.4.0-27-ga2f3330170`):** Validated `tx.gasLimit < intrinsicRegular + intrinsicState` at admission (`MainnetTransactionProcessor.java:316-337`) and added an explicit post-frame `regularConsumed > 2^24` check (`:433-476`).

**2026-12-13 re-audit (`main-rel-v26.12.0-1-g2e4ba6ee8a`): Fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

- **Constants & gas-limit caps (`MainnetProtocolSpecs.java:1005-1015, 1164-1186`, `OsakaTargetingGasLimitCalculator.java:37, 66, 104-106`, `AmsterdamTargetingGasLimitCalculator.java:33, 51, 55-57`):**
  `EIP_7825_TRANSACTION_GAS_LIMIT_CAP = 16_777_216L` (Osaka `tx.gas` cap; Amsterdam `transactionIntrinsicGasLimitCap()`) and `EIP_8037_TRANSACTION_TOTAL_GAS_LIMIT_CAP = 4_294_967_295L` (`2^32 - 1`, Amsterdam `transactionGasLimitCap()`). `Eip8037StateGasCostCalculator.TX_MAX_GAS_LIMIT = 16_777_216L` (`Eip8037StateGasCostCalculator.java:52, 106-108`).
- **Pre-execution validation (`MainnetTransactionValidator.java:113-123, 258-284`):**
  Enforces `Long.compareUnsigned(transaction.getGasLimit(), txGasLimitCap) <= 0` (`2^24` on Osaka, `2^32 - 1` on Amsterdam) and computes `intrinsicGasCostOrFloor = Math.max(transactionIntrinsicGasCost, transactionFloorCost)` (using `AmsterdamGasCalculator.java:133-134, 184-263` with `EXECUTION_PER_AUTH_BASE_COST = 7_816`, EIP-2780 decomposed base, and 64 gas/byte floor), rejecting when `Long.compareUnsigned(intrinsicGasCostOrFloor, intrinsicGasLimitCap) > 0` (`> 2^24`) or `> transaction.getGasLimit()`. (Note: `Eip8037StateGasCostCalculator.AUTH_BASE_EXECUTION_GAS = 7_500L` at `:41` is unused by transaction validation/execution.)
- **2D block inclusion (`BlockGasAccountingStrategy.java:95-126`, `AbstractBlockProcessor.java:265-273, 660-687`):**
  `BlockGasAccountingStrategy.AMSTERDAM.hasBlockCapacity` checks `Math.min(txMaxGasLimit, txGasLimit) <= Math.max(0L, blockGasLimit - cumulativeExecutionGas)` and `txGasLimit <= Math.max(0L, blockGasLimit - cumulativeStateGas)`.
- **Reservoir split & defense-in-depth runtime guard (`MainnetTransactionProcessor.java:366-384, 505-523, 543-563`, `MessageFrame.java:1266-1350`):**
  Lines 377-383 now implement the exact EIP-8037 reservoir split:
  ```java
  final long executionBudget = Math.max(0L, executionGasLimit - intrinsicExecutionGas);
  final long initialGas = Math.min(executionBudget, gasAvailable);
  final long initialStateGasReservoir = gasAvailable - initialGas;
  ```
  Because `initialGas <= 2^24 - intrinsicExecutionGas` and execution opcodes only decrement `remainingGas`, any execution-heavy tx naturally hits OOG at `executionConsumed <= 2^24` while preserving the reservoir. The legacy post-frame check `executionConsumed > executionGasLimit` (`:507-522`) remains purely as a defense-in-depth invariant guard (as noted at `:644`) and cannot trigger under normal execution — including on top-level halts where `prepCharges` rollback runs afterwards (`:552-562`), keeping `executionConsumed <= 2^24` at `:510`.
- **Block accounting (`TransactionGasAccounting.java:90-105`, `BlockGasAccountingStrategy.java:98-125`):**
  `flooredExecutionGas = Math.max(consumedGas - stateGas, floorCost)` (pre-refund), `effectiveGasUsed = Math.max(cumulativeExecutionGas, cumulativeStateGas)`.

### erigon

**2026-05-09 (historical, `v3.0.0-beta1-3695-gdf1a3b2601`):** Validated `max(intrinsicRegularGas, floorGasCost) > MaxTxnGasLimit` at `execution/protocol/txn_executor.go:337-352` and relied on pool deduction at `:520-532` without an explicit post-execution runtime check.

**2026-12-13 re-audit (`v3.8.3-1605-gdc2e58c41e`): Fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

- **Constants (`vendor/erigon/execution/protocol/params/protocol.go:33-35, 252`):**
  `MaxTxnGasLimit = 16_777_216`, `MaxTxnTotalGasLimit = 4_294_967_295`, `ExecutionPerAuthBaseCostEIP8038 = 7816`.
- **Total & Osaka gas-limit caps (`execution/protocol/mdgas/md_gas.go:154-159`, `execution/protocol/txn_executor.go:361-363`):**
  `preCheck` checks `if st.msg.CheckGas() && rules.IsOsaka && mdgas.ExceedsDeclaredGasCap(gas, rules.IsAmsterdam)`, where `ExceedsDeclaredGasCap` tests `gasLimit > params.MaxTxnTotalGasLimit` on Amsterdam and `gasLimit > params.MaxTxnGasLimit` on Osaka.
- **Intrinsic & floor execution cap (`execution/protocol/mdgas/intrinsic_gas.go:54-67`, `txn_executor.go:364-367`):**
  `intrinsic.ExceedsExecutionGasCap(rules.IsAmsterdam)` rejects when `max(ExecutionGas, FloorGasCost) > params.MaxTxnGasLimit` (with EIP-2780 decomposed base and EIP-7976/7981 floor in `CalcIntrinsicGas`, `intrinsic_gas.go:108-317`).
- **2D block inclusion (`execution/protocol/gaspool.go:181-221`, `txn_executor.go:315-320`):**
  `InclusionContributions` returns `(min(params.MaxTxnGasLimit, gas), gas)` on Amsterdam; `CheckBlockGasInclusion` verifies both `executionGas <= gp.executionGas` and `stateGas <= gp.stateGas`.
- **Reservoir split & runtime cap (`execution/protocol/mdgas/md_gas.go:92-132, 167-180`, `txn_executor.go:500`):**
  `mdgas.SplitTxnGasLimit` sets `evmGas = txnGasLimit - intrinsicGas`, `executionGasBudget = params.MaxTxnGasLimit - intrinsicGas`, `gasLeft = min(executionGasBudget, evmGas)`, `stateGasReservoir = evmGas - gasLeft`. `mdgas.Consume` deducts `ExecutionGas` strictly from `remaining.Execution` and `StateGas` from `remaining.State` with spill into `remaining.Execution` and LIFO `Refill`.
- **Block accounting & txpool (`txn_executor.go:593-601, 651-658`, `state_processor.go:45-53`, `txnprovider/txpool/pool.go:1455`):**
  `blockStateGasUsed = combined.StateClamped()`, `blockExecutionGasUsed = max(combined.Execution, FloorGasCost)`, `BlockGasUsed() = max(BlockExecution, BlockState)`. Txpool mirrors both `ExceedsDeclaredGasCap` and `ExceedsExecutionGasCap`.

### evm2

**2026-05-09 (historical, legacy `revm` `v106-84-gab63aab0` / `reth` `v2.1.0-105-g8ebfaff13`):** Enforced `tx.gas_limit <= cap` on pre-Amsterdam (`validation.rs:150-159`) and `min_regular_gas > tx_gas_limit_cap` on Amsterdam (`:273-280`), relying on handler gas deduction without an explicit post-frame runtime check.

**2026-12-13 re-audit (`evm2 v1.0.0`, `reth v2.12.1-116-g633973fb04`): Fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

`reth` replaced `revm` with `alloy-rs/evm2 v1.0.0`, delegating block execution to `evm2::block::ethereum::EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:61, 181-229`).

- **Constants & fork gating (`vendor/evm2/crates/evm2/src/constants.rs:27`, `version/mod.rs:38-45, 102-108, 125-127, 172-173`):**
  `MAX_TX_GAS_LIMIT_OSAKA = 16_777_216` (`2^24`), `MAX_TX_TOTAL_GAS_LIMIT_AMSTERDAM = (1 << 32) - 1` (`4,294,967,295`). `Version::tx_gas_caps()` returns `(tx_total_gas_cap, tx_gas_limit_cap)` = `(2^32 - 1, 2^24)` when `EvmFeatures::EIP8037` is active, and `(tx_gas_limit_cap, u64::MAX)` = `(2^24, u64::MAX)` on Osaka.
- **Total, Osaka, and intrinsic/floor caps (`vendor/evm2/crates/evm2/src/ethereum/mod.rs:336-364, 407-426, 897-972`):**
  Every Ethereum transaction handler (`legacy.rs:41, 58-59`, `eip2930.rs:42, 66-67`, `eip1559.rs:47, 71-72`, `eip4844.rs:55, 80-81`, `eip7702.rs:56, 70, 84-85`) executes:
  1. `validate_tx_gas_limit_cap(version, tx.gas_limit)` → rejects `tx.gas_limit > tx_gas_caps().0` (`2^32 - 1` Amsterdam, `2^24` Osaka).
  2. `validate_intrinsic_gas` and `validate_floor_gas` → rejects `tx.gas_limit < intrinsic` or `tx.gas_limit < floor_gas` (with EIP-2780 base, EIP-7976/7981 floor, and `7,816` per-auth cost in `eip7702_authorization_gas`, `eip7702.rs:70, 231, 499`).
  3. `validate_execution_gas_limit_cap(version, tx.gas_limit, intrinsic, floor_gas)` → rejects when `tx.gas_limit > cap && max(intrinsic, floor_gas) > cap` (`cap = 2^24`; when `tx.gas_limit <= cap`, checks (2) already reject any `max(intrinsic, floor_gas) > cap`).
- **2D block inclusion (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:494-522, 532, 558`):**
  `EthBlockExecutor::validate_transaction_gas_limit` checks `regular_limit = tx.gas_limit.min(tx_gas_limit_cap) <= block_gas_limit - block_regular_gas_used` and `tx.gas_limit <= block_gas_limit - block_state_gas_used` when `separate_block_gas` (EIP-8037) is active.
- **Reservoir split & runtime cap (`vendor/evm2/crates/evm2/src/ethereum/mod.rs:511-534`, `interpreter/gas.rs:241-247, 323-365`):**
  `initial_gas_and_reservoir` computes `execution_gas_limit = min(tx_gas_limit, cap).saturating_sub(intrinsic)` and `reservoir = (tx_gas_limit - intrinsic) - execution_gas_limit`. `GasTracker::spend` deducts execution charges solely from `remaining` (returning `OutOfGas` on exhaustion), while `spend_state` draws from `reservoir` first then spills into `remaining` with LIFO restoration and `absorb_returned_reservoir`.
- **Block accounting & reth txpool (`evm/tx.rs:131-142`, `block/ethereum/mod.rs:402-406, 604-619`, `reth/crates/ethereum/evm/src/lib.rs:160-175`, `reth/crates/transaction-pool/src/validate/eth.rs:605, 643-647`):**
  `TxResult::execution_gas_spent()` computes `max(total_gas_spent - state_gas_spent, floor_gas)` (pre-refund); `final_block_gas_used` takes `max(block_regular_gas_used, block_state_gas_used)`. Reth's txpool uses `tx_gas_caps().0` and `ensure_intrinsic_gas` (backed by `evm2` rules).

### ethrex

**2026-05-09 (historical, `v4.0.1-rc.2-740-g1780e4cd5`):** Confirmed laxest implementation — cap disabled entirely on Amsterdam (`crates/common/validation.rs:150` skipped `POST_OSAKA_GAS_LIMIT_CAP` on Amsterdam with neither intrinsic cap, total cap, nor reservoir cap).

**2026-12-13 re-audit (`v33.0.0-149-g7d85e3fe8`): Remediated on all consensus paths — fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

- **Constants (`vendor/ethrex/crates/common/constants.rs:91-104`):**
  `POST_OSAKA_GAS_LIMIT_CAP = 16777216`, `TX_MAX_GAS_LIMIT_AMSTERDAM = 1 << 24`, `TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM = u32::MAX as u64` (`4,294,967,295`).
- **Total & Osaka gas-limit caps (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:70-89`, `crates/common/validation.rs:49-53, 419-430`):**
  While stateless `validation.rs:49-53` still limits `verify_transaction_max_gas_limit` (the flat `2^24` check) to `osaka && !amsterdam`, LEVM's `default_hook.rs:75-88` now enforces the protocol cap on every transaction in block execution:
  ```rust
  let total_gas_cap = if vm.env.config.fork >= Fork::Amsterdam {
      TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM
  } else {
      POST_OSAKA_GAS_LIMIT_CAP
  };
  if !vm.env.disable_gas_allowance_check
      && vm.env.config.fork >= Fork::Osaka
      && vm.tx.gas_limit() > total_gas_cap
  {
      return Err(VMError::from(TxValidationError::TxMaxGasLimitExceeded { ... }));
  }
  ```
- **Intrinsic & floor execution cap (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:69, 681-718`, `levm/src/utils.rs:1196-1335`):**
  `validate_min_gas_limit` computes `floor_cost_by_tokens` (EIP-2780 decomposed base + EIP-7976/7981 64 gas/byte floor; `PER_AUTH_BASE_COST_AMSTERDAM = 7816` in `get_intrinsic_gas`) and rejects:
  ```rust
  if vm.env.config.fork >= Fork::Amsterdam
      && !vm.env.disable_execution_gas_cap
      && regular_gas.max(floor_cost_by_tokens) > TX_MAX_GAS_LIMIT_AMSTERDAM
  {
      return Err(TxValidationError::IntrinsicGasTooLow.into());
  }
  ```
- **2D block inclusion (`vendor/ethrex/crates/vm/backends/levm/mod.rs:423-457, 12020-12027, 12635-12642, 13954-13961`, `crates/blockchain/payload.rs:3133-3139`):**
  `check_2d_gas_allowance` enforces `tx_gas.min(TX_MAX_GAS_LIMIT_AMSTERDAM) <= block_gas_limit - block_gas_used_regular` and `tx_gas <= block_gas_limit - block_gas_used_state` across sequential execution, parallel execution, parallel BAL validation, and payload building.
- **Reservoir split & runtime cap (`vendor/ethrex/crates/vm/levm/src/utils.rs:1138-1179`, `levm/src/vm.rs:2109-2270`):**
  `add_intrinsic_gas` computes `regular_gas_budget = TX_MAX_GAS_LIMIT_AMSTERDAM.saturating_sub(regular_gas)`, `gas_left = regular_gas_budget.min(execution_gas)`, and `reservoir = execution_gas.saturating_sub(gas_left)`, pre-consuming `reservoir` from `current_call_frame.gas_remaining` and placing it in `self.state_gas_reservoir`. Execution opcodes deduct strictly from `gas_remaining` (OOG on exhaustion; `default_hook.rs:374-376` preserves unspent reservoir on halt), while `charge_state_gas` draws from `state_gas_reservoir` first then spills into `gas_remaining` with LIFO `credit_state_gas_refund` and `repay_state_gas_spill`.
- **Block accounting (`default_hook.rs:427-460`, `backends/levm/mod.rs:12069-12095, 13969-13982`):**
  `ctx_result.gas_used = regular_gas.max(floor) + state_gas`, from which `backends/levm/mod.rs` accumulates `block_regular_gas_used += report.gas_used - state_gas` and `block_state_gas_used += state_gas`, setting `block_gas_used = block_regular_gas_used.max(block_state_gas_used)`.
- **Non-consensus mempool note (`crates/blockchain/blockchain.rs:9478-9489, 9538-9541`, `crates/blockchain/mempool.rs:2664-2710`):**
  Mempool admission enforces `tx.gas_limit() <= TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM` and `tx.gas_limit() >= max(intrinsic, floor)`, but does not itself reject `max(intrinsic, floor) > 2^24` when `tx.gas_limit() >= max(intrinsic, floor)`. Such a transaction is deterministically rejected by LEVM `default_hook.rs:707-712` during payload building (and evicted via `payload.rs:3477` `is_deterministic_invalid`) and during block validation — zero consensus impact.

### nethermind

**2026-05-09 (historical, `1.14.1-4180-g2b8b649217`):** Verification gap — sampled `TransactionProcessor.cs:511-537` did not show an explicit `TX_MAX_GAS_LIMIT` check, and only post-execution `Calculate8037BlockRegularGas()` (`:1016-1019`) was visible.

**2026-12-13 re-audit (`2.4.0-preview-g73e998f1ba`): Verification gap closed — fully aligned with EIP-8037 Last Call (H1–H6 ✓).**

- **Constants & fork gating (`Nethermind.Core/Eip7825Constants.cs:8`, `Nethermind.Core/Eip8037Constants.cs:17`, `Nethermind.Core/Specs/IReleaseSpecExtensions.cs:90-106`, `Nethermind.Specs/Forks/25_Amsterdam.cs:14-27`):**
  `DefaultTxGasLimitCap = 16_777_216`, `TxMaxTotalGasLimit = 4_294_967_295`. `spec.GetTxGasLimitCap()` returns `TxMaxTotalGasLimit` when `IsEip8037Enabled`, `DefaultTxGasLimitCap` when `IsEip7825Enabled` (Osaka), else `ulong.MaxValue`.
- **Total & Osaka gas-limit caps (`Nethermind.Consensus/Validators/TxValidator.cs:34, 47, 59, 71, 84, 585-599`, `BlockValidator.cs:358, 369`, `Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:1082-1083`):**
  `GasLimitCapTxValidator` (invoked for every non-frame tx during block validation in `BlockValidator.cs` and mempool filtering in `MalformedTxFilter.cs`) rejects `tx.GasLimit > releaseSpec.GetTxGasLimitCap()` (`2^24` on Osaka, `2^32 - 1` on Amsterdam). In addition, `TransactionProcessor.cs:1082-1083` directly enforces `spec.IsEip8037Enabled && !SkipSenderChecks && !opts.HasFlag(ExecutionOptions.SkipTxGasCaps) && tx.GasLimit > Eip8037Constants.TxMaxTotalGasLimit`.
- **Intrinsic & floor execution cap (`TxValidator.cs:187-192`, `TransactionProcessor.cs:1085-1086`, `Nethermind.Evm/GasPolicy/IGasPolicy.cs:432-439`, `IntrinsicGasCalculator.cs:81-98`):**
  Both `IntrinsicGasTxValidator` and `TransactionProcessor` check `spec.IsEip8037Enabled && intrinsicGas.ExceedsCap(16_777_216, out execution, out floor)`, where `ExceedsCap` tests `execution > cap || floor > cap`. `EthereumGasPolicy.CalculateIntrinsicGasWithoutMemo` (`EthereumGasPolicy.cs:812-841`) uses EIP-2780 decomposed base (`:819-828`), EIP-7976/7981 floor, and `Eip8038Constants.PerAuthBaseExecution` (`7,816`, `IntrinsicGasCalculator.cs:95`).
- **2D block inclusion (`Nethermind.Evm/GasPolicy/Eip8037BlockGasInclusionCheck.cs:14-78`, `BlockProcessor.ParallelBlockValidationTransactionsExecutor.cs:94`, `BlockAccessListManager.Validation.cs:60, 122-155`, `BlockProcessor.BlockProductionTransactionPicker.cs:87`):**
  On Amsterdam (`balManager.Enabled == true` via `IsEip7928Enabled`), both sequential (`ProcessTransactionsSequential`) and parallel (`IncrementalValidation`) block validation call `BlockAccessListManager.CheckPerTxInclusion` → `Eip8037BlockGasInclusionCheck.Validate`, enforcing `Math.Min(16_777_216, tx.GasLimit) <= blockGasLimit - cumulativeExecution` and `tx.GasLimit <= blockGasLimit - cumulativeState`.
- **Reservoir split & runtime cap (`Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:146-248, 844-872`, `TransactionProcessor.cs:863-866`):**
  `TryCreateAvailableFromIntrinsic` computes `maxGasLeft = DefaultTxGasLimitCap.SaturatingSub(intrinsicGas.Value)`, `reservoir = evmGas.SaturatingSub(maxGasLeft)`, and `Value = evmGas - reservoir`. Execution charges call `TryConsume` on `Value` only; state charges call `TryConsumeStateGas` drawing from `StateReservoir` first and spilling into `Value` with LIFO `RestoreChildStateGas` / `RepayStateGasSpill`.
- **Block accounting (`Eip8037BlockGasInclusionCheck.cs:56-57`, `TransactionProcessor.cs:1844, 1876, 1912, 2165`, `BlockAccessListManager.Validation.cs:82, 108`):**
  `CalculateBlockExecutionGas = Math.Max(preRefundGas.SaturatingSub(blockStateGas), calldataFloor)` and `header.GasUsed = EthereumGasPolicy.CombineBlockGas(totalExecutionGas, totalStateGas)` (`max`).

## Cross-reference table

| Surface | EIP-8037 Last Call Spec | geth | besu | erigon | evm2 | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| `TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1` (Amsterdam) | `tx.gas <= 4,294,967,295` | ✓ `state_transition.go:706` *(fixed)* | ✓ `MainnetTransactionValidator.java:119` | ✓ `md_gas.go:156` | ✓ `ethereum/mod.rs:336` | ✓ `default_hook.rs:76` *(fixed)* | ✓ `TxValidator.cs:595` & `TransactionProcessor.cs:1082` |
| Osaka flat cap `tx.gas <= 2^24` | `tx.gas <= 16,777,216` | ✓ `state_transition.go:709` | ✓ `OsakaTargetingGasLimitCalculator.java:37` | ✓ `md_gas.go:158` | ✓ `version/mod.rs:126` | ✓ `default_hook.rs:78` & `validation.rs:421` | ✓ `TxValidator.cs:595` |
| Intrinsic & floor cap `max(intrinsic, floor) <= 2^24` | reject pre-exec | ✓ `state_transition.go:849` *(fixed)* | ✓ `MainnetTransactionValidator.java:268` | ✓ `intrinsic_gas.go:65` | ✓ `ethereum/mod.rs:347` | ✓ `default_hook.rs:709` *(fixed; consensus)* | ✓ `TxValidator.cs:187` & `TransactionProcessor.cs:1085` |
| Pre-tx 2D block inclusion check | `min(2^24, tx.gas) <= exec_avail` & `tx.gas <= state_avail` | ✓ `gaspool.go:64` & `state_processor_parallel.go:270` | ✓ `BlockGasAccountingStrategy.java:106` | ✓ `gaspool.go:181, 213` | ✓ `block/ethereum/mod.rs:494` | ✓ `backends/levm/mod.rs:423` | ✓ `Eip8037BlockGasInclusionCheck.cs:18` |
| Runtime execution cap via reservoir split | `gas_left = min(2^24 - intrinsic, evm_gas)`, OOG on exhaust | ✓ `state_transition.go:534` *(fixed)* | ✓ `MainnetTransactionProcessor.java:381` (+ defense-in-depth `:511`) | ✓ `md_gas.go:167` | ✓ `ethereum/mod.rs:511` | ✓ `levm/src/utils.rs:1157` *(fixed)* | ✓ `EthereumGasPolicy.cs:859` |
| State gas excluded from `2^24` cap | reservoir draws first, spills to `gas_left` | ✓ `gascosts.go:109` | ✓ `MessageFrame.java:1266` | ✓ `md_gas.go:101` | ✓ `interpreter/gas.rs:350` | ✓ `levm/src/vm.rs:2123` | ✓ `EthereumGasPolicy.cs:154` |
| 2D block gas accounting (EIP-7778 + floor) | `max(sum(max(pre_refund - state, floor)), sum(state))` | ✓ `state_transition.go:1087`, `gaspool.go:144` | ✓ `TransactionGasAccounting.java:102` | ✓ `txn_executor.go:597`, `state_processor.go:45` | ✓ `evm/tx.rs:131`, `block/ethereum/mod.rs:604` | ✓ `default_hook.rs:455`, `backends/levm/mod.rs:12076` | ✓ `Eip8037BlockGasInclusionCheck.cs:56`, `BlockAccessListManager.Validation.cs:82` |

## Empirical tests

### Differential test vectors (executable specifications)

- **F1 (`TX_MAX_TOTAL_GAS_LIMIT` boundary on Amsterdam):**
  - **Pre-state:** Block `gas_limit = 5_000_000_000`, `base_fee = 7`, Amsterdam active. Sender `0x65d0…b9fa` with nonce `0` and balance `10^28 wei`.
  - **Trigger:** Two single-tx blocks with EIP-1559 call to EOA `0x…ff`, `value = 0`, `data = 0x`: (a) `tx.gas = 4,294,967,295` (`2^32 - 1`), (b) `tx.gas = 4,294,967,296` (`2^32`).
  - **Expected outcome (6-of-6):** (a) accepted (`gasUsed = 15,000` per EIP-2780 zero-value call to distinct EOA); (b) rejected pre-execution (`ErrGasLimitTooHigh` / `EXCEEDS_TRANSACTION_GAS_LIMIT` / `TxGasLimitGreaterThanCap` / `TxMaxGasLimitExceeded` / `GasLimitExceedsMaxTotalCap`).
  - **Divergence claim:** None expected on 2026-12-13 pins (regression guard against total-cap omission).

- **F2 (Runtime execution-gas burner with `tx.gas > 2^24` on Amsterdam):**
  - **Pre-state:** Block `gas_limit = 60_000_000`, Amsterdam active. Contract at `0x…aa` executing an infinite gas-burning loop (`0x5b600056`: `JUMPDEST; PUSH1 0; JUMP`). Sender with nonce `0`, balance `10^28 wei`.
  - **Trigger:** EIP-1559 tx to `0x…aa` with `tx.gas = 33,554,432` (`2^25`), `value = 0`, `data = 0x`.
  - **Expected outcome (6-of-6):** Transaction is **valid and included**; `gas_left` starts at `16,777,216 - 15,000 = 16,762,216` and `state_gas_reservoir` starts at `16,777,216`. The loop exhausts `gas_left` and halts OOG (status `0x0`); `state_gas_reservoir` (`16,777,216`) is preserved and returned to the sender; `receipt.gasUsed = 16,777,216`, `block_execution_gas_used = 16,777,216`, `block_state_gas_used = 0`, `block.gasUsed = 16,777,216`.
  - **Divergence claim:** On May 2026 pins, `geth`/`ethrex` lacked the reservoir `gas_left` split and would burn `2^25` execution gas (splitting `receipt.gasUsed`, `block.gasUsed`, and sender/coinbase balances). On 2026-12-13 pins, all six agree.

- **F3 (Intrinsic / calldata-floor execution gas exceeding `2^24` on Amsterdam):**
  - **Pre-state:** Block `gas_limit = 60_000_000`, Amsterdam active. Sender with nonce `0`, balance `10^28 wei`.
  - **Trigger:** Two txs with `tx.gas = 25,000,000` (`> floor` and `> intrinsic`):
    - **F3a (floor-driven):** Self-transfer (`to = sender`, `value = 0`, base `12,000`) with `262,000` zero bytes of calldata (`intrinsic = 12,000 + 262,000 * 4 = 1,060,000 <= 2^24`, `calldata_floor = 12,000 + 262,000 * 64 = 16,780,000 > 2^24`).
    - **F3b (intrinsic-driven):** Self-transfer with `2,147` EIP-7702 authorizations (`intrinsic = 12,000 + 2,147 * 7,816 = 16,792,952 > 2^24`, `floor = 12,000 <= 2^24`).
  - **Expected outcome (6-of-6):** Both blocks **rejected** pre-execution because `max(intrinsic_gas, calldata_floor_gas_cost) > 16,777,216`.
  - **Divergence claim:** May 2026 `geth`/`ethrex` accepted both; 2026-12-13 pins reject uniformly (note `ethrex` mempool admits F3a/F3b until LEVM execution rejects them).

- **F4 (State-gas-heavy tx exceeding `2^24` total gas while execution gas stays below `2^24`):**
  - **Pre-state:** Block `gas_limit = 60_000_000`, Amsterdam active. Contract at `0x…bb` writing `200` fresh non-zero storage slots (`200 * 97,920 = 19,584,000` state gas; ~`2.5M` execution gas).
  - **Trigger:** EIP-1559 tx to `0x…bb` with `tx.gas = 30,000,000`.
  - **Expected outcome (6-of-6):** Accepted and succeeds (status `0x1`); state gas (`19,584,000`) draws from `state_gas_reservoir` (`13,222,784`) and spills `6,361,216` into `gas_left`; `block_state_gas_used = 19,584,000`, `block_execution_gas_used < 16,777,216`, `block.gasUsed = 19,584,000`.
  - **Divergence claim:** None expected on 2026-12-13 pins.

- **F5 (Pre-tx 2D block inclusion boundary on Amsterdam):**
  - **Pre-state:** Block `gas_limit = 60_000_000`, Amsterdam active. Prior txs in the same block have consumed `block_execution_gas_used = 45,000,000` and `block_state_gas_used = 0` (`execution_available = 15,000,000`, `state_available = 60,000,000`).
  - **Trigger:** Next tx with `tx.gas = 20,000,000` (simple 15k EOA call).
  - **Expected outcome (6-of-6):** Block **rejected** pre-execution because `min(16,777,216, 20,000,000) = 16,777,216 > 15,000,000` (`execution_available`), even though actual execution gas would be `15,000`. Conversely, if `block_execution_gas_used = 40,000,000` (`execution_available = 20,000,000`), a tx with `tx.gas = 30,000,000` is **accepted** because `min(2^24, 30M) = 16,777,216 <= 20M` and `30M <= 60M`.
  - **Divergence claim:** None expected on 2026-12-13 pins.

- **F6 (Osaka pre-Amsterdam flat EIP-7825 cap regression):**
  - **Pre-state:** Block `gas_limit = 60_000_000`, Osaka active (Amsterdam inactive).
  - **Trigger:** Plain transfer with `tx.gas = 16,777,216` (`2^24`) vs `16,777,217` (`2^24 + 1`).
  - **Expected outcome (6-of-6):** `2^24` accepted; `2^24 + 1` rejected pre-execution.

### Historical May 2026 geth probe (`fixture/probe_gas_cap.py`) and 2026-12-13 re-run status

In May 2026, `items/161/fixture/probe_gas_cap.py` drove `geth-evm t8n` (HEAD `73944e329`) across four boundary cases:

| # | `gas_limit` | fork | May 2026 observed (`73944e329`) | Spec-canonical outcome (EIP-8037 Last Call) |
|---|---|---|---|---|
| C1 | `2^24` | Osaka | accepted | accepted |
| C2 | `2^24 + 1` | Osaka | rejected (`transaction gas limit too high (cap: 16777216, tx: 16777217)`) | rejected |
| C3 | `2^24 + 1` | Amsterdam | accepted | **accepted** (`tx.gas <= 2^32 - 1`; excess seeds reservoir) |
| C4 | `2^25` | Amsterdam | accepted | **accepted** (`tx.gas <= 2^32 - 1`; excess seeds reservoir) |

Historical May 2026 output on `bal-devnet-6` geth (`73944e329`):

```text
$ python3 items/161/fixture/probe_gas_cap.py
=== EIP-8037 cap probe — geth on Osaka vs. Amsterdam ===
  PASS  C1: gas_limit = 2^24 on Osaka (right at cap)
        observed: accepted
        expected: accepted

  PASS  C2: gas_limit = 2^24 + 1 on Osaka (just over cap)
        observed: rejected (transaction gas limit too high (cap: 16777216, tx: 16777217))
        expected: rejected

  PASS  C3: gas_limit = 2^24 + 1 on Amsterdam (geth skip)
        observed: accepted
        expected: accepted

  PASS  C4: gas_limit = 2^25 on Amsterdam (geth skip)
        observed: accepted
        expected: accepted

Done. Failures: 0
```

**Important 2026-12-13 methodological note on `fixture/probe_gas_cap.py`:**

1. The May 2026 prose misattributed C3/C4 acceptance as a geth bug ("the remaining four clients ... would reject C3/C4"). Under EIP-8037 (`eip-8037.md:68, 76-78, 92-99`), accepting a plain transfer with `tx.gas = 2^24 + 1` or `2^25` on Amsterdam is **spec-compliant** in all six clients; the actual May 2026 geth/ethrex consensus bugs were missing the `max(intrinsic, floor) <= 2^24` rejection (F3), missing the reservoir-capped `gas_left <= 2^24 - intrinsic` runtime enforcement (F2), and missing `TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1` (F1).
2. **2026-12-13 re-run status:** `fixture/probe_gas_cap.py` could not be executed live against the `v1.17.11-40-gd8087aba2` pin in this offline sandbox: no prebuilt `/tmp/geth-evm` binary is present, and `go build ./cmd/evm` (as well as `go test ./core`) attempts to fetch updated module versions (e.g. `github.com/cockroachdb/pebble/v2 v2.1.4`, `github.com/urfave/cli/v2 v2.27.5`, `github.com/stretchr/testify v1.12.1`) into the read-only module cache. Upstream regression coverage in the pinned trees directly tests F1–F5:
   - **geth:** `vendor/go-ethereum/core/eip8037_test.go:553-650` (`TestValidationExecutionGasAvailable`, `TestValidationStateGasAvailable`, `TestValidationStateGasOverflowAllowed`, `TestValidationIntrinsicExecutionCap`, `TestValidationTotalGasCap`, `TestValidationFloorCostCap`).
   - **besu:** `BlockGasAccountingStrategyTest.java:190-220`, `AbstractBlockProcessorTest.java:214-245`.
   - **erigon:** `execution/protocol/gaspool_test.go:27-75`, `mdgas/md_gas_test.go:85-100`, `txn_executor_test.go:772-820`.
   - **evm2 / reth:** `crates/evm2/src/ethereum/mod.rs:1475-1565`, `crates/evm2/src/version/mod.rs:395-435`, `reth/crates/ethereum/evm/src/executor.rs:855-880`.
   - **nethermind:** `Eip8037BlockGasInclusionCheckTests.cs:159-230`, `Eip8037GasAccountingTests.cs:205-240`.
   - Full 6-client runtime differential execution of F1–F6 on the 2026-12-13 pins remains open (`status: source-code-reviewed`).

## Mainnet reachability

*(Historical reachability of the pre-remediation May 2026 divergence — retained for the `mainnet-glamsterdam` classification prior to upstream remediation.)*

EIP-8037 activates on mainnet with Glamsterdam (Amsterdam EL). Before upstream remediation in `geth` and `ethrex`, any user could have triggered a day-1 Glamsterdam chain split via public-mempool transactions:

- **F2 (unbounded runtime execution burn):** A transaction with `tx.gas = 2^25` calling a regular-gas burner contract targeting `2^24 + ε` execution gas would have halted OOG at `16,777,216` execution gas (with `2^24` reservoir returned) on spec-compliant clients, while pre-fix `geth` and `ethrex` (lacking the reservoir `gas_left` split) would have executed past `2^24` and diverged on `receipt.gasUsed`, `block.gasUsed`, and sender/coinbase balances.
- **F3 (intrinsic/floor execution gas above `2^24`):** A transaction with `tx.gas = 25,000,000` and `262,000` zero calldata bytes (`calldata_floor = 16,780,000 > 2^24`) would have been rejected as an invalid block by `besu`, `erigon`, `reth`/`evm2`, and `nethermind`, while pre-fix `geth` and `ethrex` would have accepted and executed it.

With all six clients aligned on the 2026-12-13 pins (`remediated: true`), neither vector splits consensus on Glamsterdam.

## Conclusion

**Remediated upstream across all six clients (source-code-reviewed on 2026-12-13 pins).**

The May 2026 audit identified genuine consensus splits on early Amsterdam branches in **`geth`** (which skipped the EIP-7825 admission check on Amsterdam without enforcing the intrinsic/floor cap, total cap, or reservoir split) and **`ethrex`** (which disabled the cap entirely), alongside a verification gap in **`nethermind`** and spec ambiguity over whether a separate post-frame runtime check was required.

By 2026-12-13, EIP-8037 (Last Call) settled the exact rules — `TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1`, `max(intrinsic_gas, calldata_floor_gas_cost) <= 2^24`, pre-tx 2D block inclusion (`min(2^24, tx.gas) <= execution_available` and `tx.gas <= state_available`), structural runtime enforcement via the reservoir split (`gas_left = min(2^24 - intrinsic, evm_gas)` with OOG on exhaustion), and 2D pre-refund block accounting — and **all six clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) implement all six consensus surfaces consistently**:

- **`geth` (`v1.17.11-40-gd8087aba2`):** Fixed via `CheckGasLimitCap`, `CheckIntrinsicGas`, `CheckGasAmsterdam`, and `initRuntimeGasBudget` (`GasBudget`).
- **`ethrex` (`v33.0.0-149-g7d85e3fe8`):** Fixed on all consensus paths via `default_hook.rs` (`TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM` + `validate_min_gas_limit`), `check_2d_gas_allowance`, and `add_intrinsic_gas` reservoir pre-consumption. (Its mempool still defers the `max(intrinsic, floor) <= 2^24` check to LEVM execution/payload building, which is non-consensus.)
- **`besu` (`main-rel-v26.12.0-1-g2e4ba6ee8a`):** Aligned via `AmsterdamTargetingGasLimitCalculator`, `MainnetTransactionValidator`, `BlockGasAccountingStrategy.AMSTERDAM`, and `MainnetTransactionProcessor` reservoir split (retaining its post-frame check strictly as a defense-in-depth invariant guard).
- **`erigon` (`v3.8.3-1605-gdc2e58c41e`):** Aligned via `ExceedsDeclaredGasCap`, `ExceedsExecutionGasCap`, `InclusionContributions`/`CheckBlockGasInclusion`, and `SplitTxnGasLimit`.
- **`evm2` (`v1.0.0`) / `reth` (`v2.12.1-116-g633973fb04`):** Aligned via `Version::tx_gas_caps`, `validate_tx_gas_limit_cap`, `validate_execution_gas_limit_cap`, `EthBlockExecutor::validate_transaction_gas_limit`, and `initial_gas_and_reservoir`.
- **`nethermind` (`2.4.0-preview-g73e998f1ba`):** Verification gap closed; aligned via `GetTxGasLimitCap`, `GasLimitCapTxValidator`, `IntrinsicGasTxValidator`, `TransactionProcessor`, `Eip8037BlockGasInclusionCheck`, and `EthereumGasPolicy.TryCreateAvailableFromIntrinsic`.

Marked `remediated: true` and `status: source-code-reviewed` (retaining `impact: mainnet-glamsterdam` and `splits: [geth, ethrex]` to record the remediated May 2026 findings). Full 6-client differential execution of F1–F6 on the 2026-12-13 pins remains a verification follow-up.
