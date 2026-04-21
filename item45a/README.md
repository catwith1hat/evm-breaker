---
item: 45a
title: Intrinsic gas vs EIP-7623 floor cost ordering
status: no-divergence
date_audited: 2026-04-20
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 45a. Intrinsic gas vs EIP-7623 floor cost ordering

**Status: Closed (2026-04-20) — all formulas algebraically identical across revm, besu, ethrex; both sub-leads (#45a-i authList/accessList accounting, #45a-ii signed/unsigned) now verified. No admission fork; only tracer-visible error-type taxonomy differences remain (non-forking under EF state-test comparator).**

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

**Conclusion for #45a**: no consensus fork on admission order. Error-type emission is non-forking under standard EF state-test comparator (post-state only). Sub-lead closure:

- **#45a-i (CLOSED 2026-04-20)**: reth/revm `calculate_initial_tx_gas_for_tx` and besu `transactionIntrinsicGasCost + baselineGas + max(floor)` produce algebraically identical output on all input shapes. Both formulas:
  ```
  intrinsic = 21000                            # TX_BASE_COST / tx_base_stipend
            + 4*zero + 16*nonzero              # calldata cost (Istanbul/EIP-2028)
            + 2400*accessList_addresses        # EIP-2930
            + 1900*accessList_storage_slots    # EIP-2930
            + 25000*authList_tuples            # EIP-7702 PER_EMPTY_ACCOUNT_COST (charged up-front)
            + [is_create: 32000 + 2*num_words(input)]   # EIP-2 + EIP-3860

  floor = 21000 + 10*(zero + 4*nonzero)        # EIP-7623
  ```
  Cross-verified against ethrex `crates/vm/levm/src/utils.rs:444-535` (`get_intrinsic_gas`) + `:538-562` (`get_min_gas_used`) which produces the same result.

  Key per-client implementation references:
  - **revm**: `crates/context/interface/src/cfg/gas_params.rs:748-783` (`GasParams::initial_tx_gas`). Multipliers: `tx_token_cost=4`, `tx_token_non_zero_byte_multiplier=4`, `tx_access_list_address_cost=2400`, `tx_access_list_storage_key_cost=1900`, `tx_eip7702_per_empty_account_cost=PER_EMPTY_ACCOUNT_COST=25000`, `tx_base_stipend=21000`, `tx_floor_cost_per_token=10`, `tx_floor_cost_base_gas=21000`. Validation in `crates/handler/src/validation.rs:228-257`.
  - **besu**: `FrontierGasCalculator.java:133-168` (`transactionIntrinsicGasCost` + `dynamicIntrinsicGasCost` + `callDataCost`), `BerlinGasCalculator.java:88-90` (`accessListGasCost`), `PragueGasCalculator.java:59-60` (`delegateCodeGasCost` = 25000 * len), `:99-109` (`transactionFloorCost` + `tokensInCallData`). Dispatch in `MainnetTransactionValidator.java:257-273`: `baselineGas = clampedAdd(accessListGasCost, delegateCodeGasCost)`; `intrinsicGasCostOrFloor = max(txIntrinsic, txFloor)`; reject when `compareUnsigned(intrinsicGasCostOrFloor, gasLimit) > 0`.
  - **ethrex**: `crates/vm/levm/src/utils.rs:444-535` (`get_intrinsic_gas`) — same coefficients (`TX_BASE_COST=21000`, `CREATE_BASE_COST=32000`, `ACCESS_LIST_ADDRESS_COST=2400`, `ACCESS_LIST_STORAGE_KEY_COST=1900`, `PER_EMPTY_ACCOUNT_COST=25000`, `TOTAL_COST_FLOOR_PER_TOKEN=10`).
  - **nethermind**: `src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:304-327` (`CalculateIntrinsicGas`) + `src/Nethermind/Nethermind.Evm/GasPolicy/IGasPolicy.cs:388-445` (shared helpers: `CalculateTokensInCallData`, `AccessListCost`, `AuthorizationListCost`, `CalculateFloorCost`) + `src/Nethermind/Nethermind.Evm/IntrinsicGasCalculator.cs` (`EthereumIntrinsicGas.MinimalGas = Math.Max(Standard, FloorGas)`). Prague non-EIP-8037 branch expands to: `21000 + GetBaseDataCost(tx) + tokens*4 + [is_create: 32000] + 2400*addr + 1900*keys + 25000*authCount` where `GetBaseDataCost` (in `ReleaseSpecExtensions.cs:20-23`) is `InitCodeWord(2) * ceil(len/32)` for create txns with EIP-3860 else 0, and `tokens = zero + 4*nonzero` (via `TxDataNonZeroMultiplier=4` post-EIP-2028). Constants from `src/Nethermind/Nethermind.Core/GasCostOf.cs:29-70`: `Transaction=21000`, `TxCreate=32000`, `TxDataZero=4`, `TxDataNonZeroEip2028=16`, `InitCodeWord=2`, `AccessAccountListEntry=2400`, `AccessStorageListEntry=1900`, `NewAccount=25000`, `TotalCostFloorPerTokenEip7623=10`, `PerAuthBaseCost=12500` (per-auth refund for existing accounts).
  - **go-ethereum**: `core/state_transition.go:71-117` (`IntrinsicGas`) + `:119-132` (`FloorDataGas`). Base constant folds tx-base + create-cost into `TxGasContractCreation=53000` for create txns (`=TxGas(21000)+TxCreate(32000)`), then adds `nz*TxDataNonZeroGasEIP2028(16) + z*TxDataZeroGas(4) + [create+EIP-3860: lenWords*InitCodeWordGas(2)] + addr*TxAccessListAddressGas(2400) + keys*TxAccessListStorageKeyGas(1900) + authList*CallNewAccountGas(25000)`. Floor: `TxGas(21000) + (nz*TxTokenPerNonZeroByte(4) + z) * TxCostFloorPerToken(10)`. Constants from `params/protocol_params.go:35-98`. Overflow-guarded with explicit `math.MaxUint64`-range checks at each add/mul.
  - **erigon**: `execution/protocol/mdgas/intrinsic_gas.go:62-193` (`IntrinsicGas` → `CalcIntrinsicGas`). Prague non-EIP-8037 branch: starts with `TxGasContractCreation=53000` (create) or `TxGas=21000`, adds `nz*TxDataNonZeroGasEIP2028(16) + z*TxDataZeroGas(4) + [create+EIP-3860: words*InitCodeWordGas(2)] + AccessListLen*TxAccessListAddressGas(2400) + StorageKeysLen*TxAccessListStorageKeyGas(1900) + AuthorizationsLen*PerEmptyAccountCost(25000)`. Separate `FloorGasCost` starts at `TxGas=21000` then adds `(dataLen + 3*nz) * TxTotalCostFloorPerToken(10)` — algebraically identical to `21000 + 10*(z + 4*nz)` since `dataLen + 3*nz = (z+nz) + 3*nz = z + 4*nz`. Constants from `execution/protocol/params/protocol.go:39-101,203`. Uses `math.SafeAdd`/`math.SafeMul` overflow guards returning `(result, overflow)`. Dispatch call-site `execution/protocol/txn_executor.go:537` sequentially tests `gas < intrinsicGas || gas < FloorGasCost`.

  EIP-7702 refund symmetry: revm `tx_eip7702_auth_refund = PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST = 12500`; besu `existingAccountGasRefund = newAccountGasCost() - PER_AUTH_BASE_COST = 12500`; nethermind `GasCostOf.NewAccount(25000) - GasCostOf.PerAuthBaseCost(12500) = 12500` (exposed via `GetCodeInsertRegularRefund` in `IGasPolicy.cs:287-288`). Identical per-auth post-execution refund for already-existing accounts — no forking risk on the refund path either.

  Overflow safety: besu uses `clampedAdd` with `Long.MIN/MAX_VALUE` sentinels; revm and ethrex use `checked_add`/`checked_mul` returning `OutOfGas`; go-ethereum uses `uint64` with explicit pre-add `math.MaxUint64`-range guards; erigon uses `math.SafeAdd`/`math.SafeMul` helpers returning an overflow bool; nethermind uses `long` with protocol-bound inputs (AccessList/AuthList length × block gas ceiling unreachable from 2^63). All six clients correctly reject when the intrinsic computation itself overflows — and the thresholds for overflow (payload ≥ 2^56 bytes, or ≥ 2^58 authList items) are unreachable on mainnet.

- **#45a-ii (CLOSED earlier)**: signed vs unsigned comparison. `floor_gas > gas_limit` uses unsigned comparison in every client (geth `uint64`, besu `Long.compareUnsigned`, revm `u64 >`, ethrex `u64`, nethermind `long` cast to `ulong`). No sign-flip risk on the 63rd bit — the gas limit protocol cap (30M) is 7 orders of magnitude below `2^63`, so signed/unsigned comparison would only ever differ in completely unreachable territory.

## Erigon re-audit note

**#45a Intrinsic vs EIP-7623 floor admission ordering** — `txn_executor.go:537` tests `st.msg.Gas() < intrinsicGas || st.msg.Gas() < intrinsicGasResult.FloorGasCost` (sequential order, both bounds enforced before tx runs). Error `ErrIntrinsicGas` / floor-specific error distinct; admission decision matches all other clients.
