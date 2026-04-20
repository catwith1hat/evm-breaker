---
item: 45a
title: Intrinsic gas vs EIP-7623 floor cost ordering
status: no-divergence-pending-fuzzing
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 45a. Intrinsic gas vs EIP-7623 floor cost ordering

**Status: Investigated — no admission fork found; tracer-visible error-type divergence noted.**

EIP-7623 introduces a post-execution "floor" on the gas a transaction must consume based on the token count in its calldata:
```
tokens       = zero_bytes + 4 * nonzero_bytes
floor_cost   = 21000 + 10 * tokens          (TX_BASE + FLOOR_PER_TOKEN * tokens)
intrinsic    = 21000 + 16 * nonzero + 4 * zero + 25000 * authList + 2 * tokens_init_code  (+ accessList)
effective_intrinsic = max(intrinsic, floor_cost)
```

Two places where clients can disagree:
- **Pre-execution admission**: `gas_limit >= effective_intrinsic`. If client A tests `gas_limit >= intrinsic` first (before taking the max) and client B tests `gas_limit >= max(...)`, there is a window where the tx is admitted by A and rejected by B.
- **Post-execution floor**: after execution, `gas_used = max(gas_used, floor_cost)` — i.e. even a cheap tx pays the floor. Off-by-one here leaves different final balances.

Per-client admission-check source review:

| Client | Style | Code reference | Error code(s) |
|--------|-------|-----------------|----------------|
| go-ethereum | **Sequential** — intrinsic first, floor second | `core/state_transition.go:420+` inside `TransitionDb` | `ErrIntrinsicGas` then `ErrFloorDataGas` (distinct) |
| besu | **Combined** — `Math.max(intrinsic, floor)` single check | `ethereum/core/.../MainnetTransactionValidator.java:257-273` | `INTRINSIC_GAS_EXCEEDS_GAS_LIMIT` (single) |
| reth/revm | **Sequential** — intrinsic first, floor second | `revm-handler-12.0.2/src/validation.rs:228-257` `validate_initial_tx_gas` | `CallGasCostMoreThanGasLimit` then `GasFloorMoreThanGasLimit` (distinct) |
| ethrex | **Sequential** — intrinsic first, floor second | `crates/vm/levm/src/hooks/default_hook.rs:380-424` `validate_min_gas_limit` | `IntrinsicGasTooLow` then `IntrinsicGasBelowFloorGasCost` (distinct); plus Amsterdam-specific `TX_MAX_GAS_LIMIT` check |
| nethermind | **Combined** — precomputed `MinimalGas = Math.Max(Standard, FloorGas)` | `Nethermind.Evm/IntrinsicGasCalculator.cs:14-19`; `TransactionProcessor.cs:980-1020` | `IntrinsicGasTooLow` (single) |

**Admission verdict (all 5 clients)**: reject when `gas_limit < max(intrinsic, floor)`. No admission-order divergence — every client applies both bounds before the tx can run, even if via different code paths. Dedicated Nethermind regression test (`Eip7954Tests.cs:57-58`) confirms straddle case `regularGas=22600, floorGas=25000, gasLimit=23000` is rejected.

**Post-execution floor application**: all 5 clients apply `actual_gas_used = max(exec_gas, floor_cost)` Prague+. Code refs:
- geth `core/state_transition.go:515-523`: `if st.gasUsed() < floorDataGas { st.gasRemaining = st.initialGas - floorDataGas }`
- besu `PragueGasCalculator.java:60-110` `calculateGasRefund`: `totalGasUsed = Math.max(executionGasUsed, transactionFloorCost)`; `MainnetTransactionProcessor.java:510-549` for integration.
- ethrex `default_hook.rs:292` `compute_actual_gas_used`: `exec_gas_consumed.max(vm.get_min_gas_used()?)`.
- nethermind `TransactionProcessor.cs:980-1020`: `blockGas = Math.Max(txRegularGas, floorGasLong); spentGas = Math.Max(spentGas, floorGasLong)`.
- reth/revm: floor enforcement handled inside the handler's refund path (revm-handler-12.0.2).

**Divergences observed (non-forking on admission, but potentially tracer-visible):**
1. **Error-type divergence**: 5 clients report 4 different error taxonomies for the same reject condition:
   - geth distinguishes `ErrIntrinsicGas` vs `ErrFloorDataGas`
   - reth/revm distinguishes `CallGasCostMoreThanGasLimit` vs `GasFloorMoreThanGasLimit`
   - ethrex distinguishes `IntrinsicGasTooLow` vs `IntrinsicGasBelowFloorGasCost`
   - besu collapses both to `INTRINSIC_GAS_EXCEEDS_GAS_LIMIT`
   - nethermind collapses both to `IntrinsicGasTooLow`
   If the CTF harness inspects an RPC error code or a state-test per-tx error field, this could discriminate. EF state tests typically compare only post-state root + logs + receipt status, so under standard harness this is invisible. Worth double-checking whether `exception` strings are compared.
2. **Ordering divergence on straddle**: When `intrinsic > gas_limit` AND `floor > gas_limit`, geth/reth/ethrex surface `IntrinsicGas`-family error first; besu/nethermind surface a single combined error. If one client has a bug in its intrinsic calculator (overflow, authList miscount) but not in floor calc (or vice versa), the ordering changes which bug gets hit. Not currently observed but worth fuzzing.
3. **ethrex Amsterdam `TX_MAX_GAS_LIMIT` check** in `validate_min_gas_limit`: active only in Amsterdam+ (post-Prague). Not in Prague scope here but confirms other clients may not have this check on future forks.
4. **Potential arithmetic edge case**: on Prague, `intrinsic = 21000 + 16*nonzero + 4*zero + 25000*authList + 2*tokens_init_code (+ accessList)`. `floor = 21000 + 10*tokens` where `tokens = zero + 4*nonzero`. With 30M gas limit and minimum tokens, `intrinsic` is dominated by `16*nonzero`. For a tx with ~7.5M nonzero calldata bytes at 16 gas each, intrinsic approaches `gas_limit`. Also `tokens = 4*7.5M = 30M` so `floor = 21000 + 10*30M = 300_021_000` — way over any reasonable block limit. geth/nethermind use `uint64` arithmetic (no overflow risk); besu uses `long` with `clampedAdd` guards; ethrex uses `u64`; reth/revm uses `u64`. No arithmetic divergence observed in this gas range.

**Conclusion for #45a**: no consensus fork on admission order alone. Moves lower on priority. Error-type emission is non-forking under standard EF state-test comparator (post-state only). If CTF harness compares error strings, revisit. Sub-leads for future:
- **#45a-i**: try building a tx where reth/revm's `calculate_initial_tx_gas_for_tx` and besu's `transactionIntrinsicGasCost` disagree due to authList or access-list accounting. Requires deep read of both formulas.
- **#45a-ii**: examine whether any client's `floor_gas > gas_limit` comparison uses signed vs unsigned. geth `uint64`, besu `long` with `Long.compareUnsigned`, ethrex `u64`, nethermind `long` via `ulong` cast — confirmed unsigned everywhere.

## Erigon re-audit note

**#45a Intrinsic vs EIP-7623 floor admission ordering** — `txn_executor.go:537` tests `st.msg.Gas() < intrinsicGas || st.msg.Gas() < intrinsicGasResult.FloorGasCost` (sequential order, both bounds enforced before tx runs). Error `ErrIntrinsicGas` / floor-specific error distinct; admission decision matches all other clients.
