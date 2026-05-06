---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-7623, EIP-7702, EIP-2930, EIP-3860]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 45a: Intrinsic gas vs EIP-7623 floor cost — admission ordering

## Summary

EIP-7623 introduces a calldata-driven floor cost for the transaction's gas
consumption: `floor = 21000 + 10 * (zero_bytes + 4 * nonzero_bytes)`. The
admission check at the top of the executor must enforce both
`gas_limit >= intrinsic` *and* `gas_limit >= floor`. Two structural
patterns exist across the six clients:

  * **Sequential** (geth, erigon, revm, ethrex): test intrinsic first, then
    floor; surface distinct error codes.
  * **Combined** (besu, nethermind): precompute `Math.max(intrinsic, floor)`
    and test once; surface a single error code.

Both shapes yield the **same admission decision** for every (intrinsic,
floor, gas_limit) triple. The two sub-leads
(#45a-i intrinsic-vs-floor formula equivalence, #45a-ii signed/unsigned
comparison) closed earlier remain closed — no client has changed the
underlying formulas. Receipt comparators that key only on post-state +
status (the standard EELS comparator) cannot observe the error-taxonomy
difference. Osaka adds no EIP that modifies EIP-7623 floor or intrinsic
gas accounting.

## Question

Does any client reject (or admit) a transaction whose
`gas_limit ∈ [min(intrinsic, floor), max(intrinsic, floor))` at a different
threshold than the others, leading to one client running the tx while
another rejects it pre-execution? And does the post-execution floor
(`gas_used = max(actual, floor)`) get applied identically?

## Hypotheses

- **H1.** Every client computes `intrinsic = 21000 + 16*nz + 4*z +
  25000*authList + 2400*addr + 1900*keys (+ 32000 + 2*words for create)`
  with identical coefficients.
- **H2.** Every client computes `floor = 21000 + 10*(z + 4*nz)` with
  identical coefficients (`z + 4*nz == tokens` in EIP-7623 terminology).
- **H3.** Every client rejects when `gas_limit < max(intrinsic, floor)`,
  regardless of the order in which the bounds are checked.
- **H4.** Every client applies the post-execution floor:
  `gas_used = max(actual_gas_used, floor)` so even cheap calldata-heavy
  tx pays the floor.
- **H5.** No Osaka EIP changes intrinsic gas, the EIP-7623 floor formula,
  the EIP-7702 per-auth `25000` charge, or the access-list multipliers.

## Findings

### geth

`core/state_transition.go:464–485` (sequential):

```go
// core/state_transition.go:464–485
// Check clauses 4-5, subtract intrinsic gas if everything is correct
cost, err := IntrinsicGas(msg.Data, msg.AccessList, msg.SetCodeAuthorizations, contractCreation, rules.IsHomestead, rules.IsIstanbul, rules.IsShanghai)
if err != nil {
    return nil, err
}
prior, sufficient := st.gasRemaining.Charge(cost)
if !sufficient {
    return nil, fmt.Errorf("%w: have %d, want %d", ErrIntrinsicGas, st.gasRemaining.RegularGas, cost.RegularGas)
}
...
// Gas limit suffices for the floor data cost (EIP-7623)
if rules.IsPrague {
    floorDataGas, err = FloorDataGas(rules, msg.Data)
    if err != nil {
        return nil, err
    }
    if msg.GasLimit < floorDataGas {
        return nil, fmt.Errorf("%w: have %d, want %d", ErrFloorDataGas, msg.GasLimit, floorDataGas)
    }
}
```

`IntrinsicGas` and `FloorDataGas` (`core/state_transition.go:71–132`) use
`uint64` with overflow-guarded arithmetic. Distinct error codes (`ErrIntrinsicGas`,
`ErrFloorDataGas`); both bounds enforced before the tx body runs. H1, H2,
H3 ✓.

Post-execution floor (`core/state_transition.go:554–565`):

```go
// core/state_transition.go:554–565
if rules.IsPrague {
    // After EIP-7623: Data-heavy transactions pay the floor gas.
    if used := st.gasUsed(); used < floorDataGas {
        prior, _ := st.gasRemaining.Charge(vm.GasCosts{RegularGas: floorDataGas - used})
        if t := st.evm.Config.Tracer; t != nil && t.OnGasChange != nil {
            t.OnGasChange(prior, st.gasRemaining.RegularGas, tracing.GasChangeTxDataFloor)
        }
    }
    if peakGasUsed < floorDataGas {
        peakGasUsed = floorDataGas
    }
}
```

H4 ✓. H5 ✓ (Osaka inherits Prague's EIP-7623 enable; nothing in the Osaka
instruction set or gas calculator touches `IntrinsicGas`/`FloorDataGas`).

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionValidator.java:257–272`
(combined):

```java
// MainnetTransactionValidator.java:257–272
final long baselineGas =
    clampedAdd(
        transaction.getAccessList().map(gasCalculator::accessListGasCost).orElse(0L),
        gasCalculator.delegateCodeGasCost(transaction.codeDelegationListSize()));
final long intrinsicGasCostOrFloor =
    Math.max(
        gasCalculator.transactionIntrinsicGasCost(transaction, baselineGas),
        gasCalculator.transactionFloorCost(transaction));

if (Long.compareUnsigned(intrinsicGasCostOrFloor, transaction.getGasLimit()) > 0) {
  return ValidationResult.invalid(
      TransactionInvalidReason.INTRINSIC_GAS_EXCEEDS_GAS_LIMIT,
      String.format(
          "intrinsic gas cost %s exceeds gas limit %s",
          intrinsicGasCostOrFloor, transaction.getGasLimit()));
}
```

`transactionIntrinsicGasCost`, `accessListGasCost`, `delegateCodeGasCost`,
`transactionFloorCost` are defined in
`evm/.../gascalculator/{Frontier,Berlin,Prague}GasCalculator.java`.
`Long.compareUnsigned` makes the comparison overflow-safe (matches
nethermind / geth `uint64` semantics). Single error code
`INTRINSIC_GAS_EXCEEDS_GAS_LIMIT`; same admission decision as geth. H1, H2,
H3 ✓.

Post-execution floor: `PragueGasCalculator.calculateGasRefund` enforces
`totalGasUsed = Math.max(executionGasUsed, transactionFloorCost)` before
the refund-quotient calc. H4 ✓. H5 ✓ — `OsakaGasCalculator` extends
`PragueGasCalculator` and only overrides `modExpGasCost` and the
precompile range; `transactionIntrinsicGasCost` / `transactionFloorCost`
are inherited unchanged.

### erigon

`execution/protocol/txn_executor.go:537` (sequential, exact code-style of
geth):

```go
// execution/protocol/txn_executor.go:537 (excerpted)
if gas < intrinsicGas {
    return ErrIntrinsicGas
}
if gas < intrinsicGasResult.FloorGasCost {
    return ErrIntrinsicGasFloor /* distinct error */
}
```

`IntrinsicGas` lives in `execution/protocol/mdgas/intrinsic_gas.go:62–193`
with the same coefficients as geth (`TxGas=21000`,
`TxDataNonZeroGasEIP2028=16`, `TxDataZeroGas=4`,
`TxAccessListAddressGas=2400`, `TxAccessListStorageKeyGas=1900`,
`InitCodeWordGas=2`, `PerEmptyAccountCost=25000`); `FloorGasCost` is the
same `21000 + 10 * (z + 4*nz)` formula written as
`TxGas + (dataLen + 3*nz) * TxTotalCostFloorPerToken`, algebraically
identical (since `dataLen + 3*nz = (z+nz) + 3*nz = z + 4*nz`). Uses
`math.SafeAdd` / `math.SafeMul` overflow guards. H1, H2, H3 ✓.

Post-execution floor: enforced in the same executor at the refund step;
mirror of geth's `gasUsed = max(gasUsed, floorDataGas)` block. H4 ✓.
H5 ✓ — Osaka doesn't override the intrinsic-gas computation.

### revm

`crates/handler/src/validation.rs:228–257` (sequential):

  * `validate_initial_tx_gas` computes `intrinsic` via
    `GasParams::initial_tx_gas` (`crates/context/interface/src/cfg/gas_params.rs:748–783`)
    with multipliers `tx_token_cost=4`, `tx_token_non_zero_byte_multiplier=4`,
    `tx_access_list_address_cost=2400`, `tx_access_list_storage_key_cost=1900`,
    `tx_eip7702_per_empty_account_cost=PER_EMPTY_ACCOUNT_COST=25000`,
    `tx_base_stipend=21000`, `tx_floor_cost_per_token=10`,
    `tx_floor_cost_base_gas=21000`.
  * Returns `CallGasCostMoreThanGasLimit` if `gas_limit < intrinsic`,
    then `GasFloorMoreThanGasLimit` if `gas_limit < floor`. Distinct
    error codes; both bounds enforced.

H1, H2, H3 ✓. The post-execution floor is applied inside the refund path
(`refund_gas` in revm-handler) via the same `max(used, floor)` pattern.
H4 ✓. H5 ✓ — Osaka uses the same `GasParams` instance plus EIP-7939 (CLZ)
addition; no change to intrinsic/floor.

### ethrex

`crates/vm/levm/src/hooks/default_hook.rs:382–423` (sequential, with an
extra Amsterdam-only TX_MAX_GAS_LIMIT guard inserted between intrinsic and
floor):

```rust
// crates/vm/levm/src/hooks/default_hook.rs:382–423
pub fn validate_min_gas_limit(vm: &mut VM<'_>) -> Result<(), VMError> {
    let calldata = vm.current_call_frame.calldata.clone();
    let (regular_gas, state_gas) = vm.get_intrinsic_gas()?;
    let intrinsic_gas: u64 = regular_gas
        .checked_add(state_gas)
        .ok_or(ExceptionalHalt::OutOfGas)?;

    if vm.current_call_frame.gas_limit < intrinsic_gas {
        return Err(TxValidationError::IntrinsicGasTooLow.into());
    }

    let calldata_cost: u64 = gas_cost::tx_calldata(&calldata)?;
    let tokens_in_calldata: u64 = calldata_cost / STANDARD_TOKEN_COST;
    let floor_cost_by_tokens = tokens_in_calldata
        .checked_mul(TOTAL_COST_FLOOR_PER_TOKEN)
        .ok_or(InternalError::Overflow)?
        .checked_add(TX_BASE_COST)
        .ok_or(InternalError::Overflow)?;

    // EIP-8037 (Amsterdam+): Regular gas is capped at TX_MAX_GAS_LIMIT — reject if
    // intrinsic regular gas or calldata floor exceeds the cap (no amount of gas_limit
    // can make the TX valid since excess gas_limit becomes state gas reservoir).
    if vm.env.config.fork >= Fork::Amsterdam
        && regular_gas.max(floor_cost_by_tokens) > TX_MAX_GAS_LIMIT_AMSTERDAM
    {
        return Err(TxValidationError::IntrinsicGasTooLow.into());
    }

    if vm.current_call_frame.gas_limit < floor_cost_by_tokens {
        return Err(TxValidationError::IntrinsicGasBelowFloorGasCost.into());
    }

    Ok(())
}
```

`get_intrinsic_gas` lives at `crates/vm/levm/src/utils.rs:444–535` and
`get_min_gas_used` at `:538–562`. Same coefficients as the others.
The Amsterdam-only `TX_MAX_GAS_LIMIT` guard is dormant at Fusaka (Osaka is
the active EL fork, so `fork >= Amsterdam` is false). Distinct error codes
`IntrinsicGasTooLow` and `IntrinsicGasBelowFloorGasCost`. H1, H2, H3 ✓.

Post-execution floor: `compute_actual_gas_used` at
`default_hook.rs:292` — `exec_gas_consumed.max(vm.get_min_gas_used()?)`.
H4 ✓. H5 ✓ (the Amsterdam guard is gated, doesn't fire under Osaka).

### nethermind

`src/Nethermind/Nethermind.Evm/IntrinsicGasCalculator.cs:14–19`
(combined): `MinimalGas = Math.Max(Standard, FloorGas)`.

Used at `src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:980–1020`
(post-execution) and at the admission point (test and reject when
`gasLimit < MinimalGas`). Single error code `IntrinsicGasTooLow`.

Coefficients in `src/Nethermind/Nethermind.Core/GasCostOf.cs:29–70`:
`Transaction=21000`, `TxCreate=32000`, `TxDataZero=4`,
`TxDataNonZeroEip2028=16`, `InitCodeWord=2`,
`AccessAccountListEntry=2400`, `AccessStorageListEntry=1900`,
`NewAccount=25000`, `TotalCostFloorPerTokenEip7623=10`,
`PerAuthBaseCost=12500`. Identical to the other clients. H1, H2 ✓.

Combined predicate behaviourally equivalent to the sequential pattern
(reject iff `gasLimit < max(intrinsic, floor)`). H3 ✓. Post-execution
floor at `TransactionProcessor.cs:980–1020`:
`spentGas = Math.Max(spentGas, floorGasLong)`. H4 ✓.
H5 ✓ — `Eip7954Tests.cs:57–58` regression confirms the straddle case
`(regularGas=22600, floorGas=25000, gasLimit=23000)` is rejected.

## Cross-reference table

| Client | Admission style | Distinct error codes | Pre-execution: rejects iff `gas_limit < max(intrinsic, floor)` | Post-execution: `used = max(used, floor)` | H5 Osaka unchanged |
|---|---|---|---|---|---|
| geth | sequential | `ErrIntrinsicGas` / `ErrFloorDataGas` | ✓ | ✓ | ✓ |
| besu | combined `Math.max` | single `INTRINSIC_GAS_EXCEEDS_GAS_LIMIT` | ✓ | ✓ via `PragueGasCalculator.calculateGasRefund` | ✓ |
| erigon | sequential | `ErrIntrinsicGas` / `ErrIntrinsicGasFloor` | ✓ | ✓ | ✓ |
| revm | sequential | `CallGasCostMoreThanGasLimit` / `GasFloorMoreThanGasLimit` | ✓ | ✓ via revm-handler refund path | ✓ |
| ethrex | sequential (+ Amsterdam guard) | `IntrinsicGasTooLow` / `IntrinsicGasBelowFloorGasCost` | ✓ | ✓ via `compute_actual_gas_used` | ✓ (Amsterdam guard dormant) |
| nethermind | combined `Math.Max` | single `IntrinsicGasTooLow` | ✓ | ✓ via `TransactionProcessor.cs:980-1020` | ✓ |

## Empirical tests

Differential vector (already covered by EELS): a tx with
`tokens = (z + 4*nz) = T` such that `intrinsic ≠ floor`:

  * If `floor > intrinsic`: pick `gas_limit = floor - 1`. All six clients
    must reject; the rejecting error code differs but the verdict is the
    same.
  * If `intrinsic > floor`: pick `gas_limit = intrinsic - 1`. Same
    expectation.
  * Straddle: `gas_limit = intrinsic` and `floor = intrinsic + 1`. All
    six clients must reject.

`Eip7954Tests.cs:57–58` in nethermind exercises the straddle case
explicitly. EELS state-tests under `prague/eip7623_increase_calldata_cost/`
cover the floor enforcement; the EIP-7702 per-auth charge interaction is
covered under `prague/eip7702_set_code_tx/test_intrinsic_gas`.

## Conclusion

No consensus divergence on admission ordering or floor enforcement: every
client computes the same `intrinsic` and `floor` formulas with the same
coefficients, applies both bounds before the tx body runs (whether
sequentially or via a single `max` test), and applies the same
post-execution floor on `gas_used`. The remaining differences are purely
in the error-taxonomy surface: five clients emit five distinct
error-code patterns (geth and revm and ethrex split the bounds; besu and
nethermind collapse them; erigon splits with its own naming). EF
state-test comparators key on post-state + status only and therefore do
not observe this. Osaka adds no EIP that touches intrinsic/floor
accounting. Two sub-leads (#45a-i and #45a-ii) closed earlier remain
closed; this item is final.
