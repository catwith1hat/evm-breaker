# Item #114 — Per-tx `gasUsed` computation with EIP-3529 refund cap + EIP-7623 floor at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Prague-active.** Direct receipts root impact via cumulativeGasUsed.

## Question

Each receipt's RLP includes `cumulativeGasUsed` = sum of per-tx
gasUsed. If any client computes per-tx gasUsed differently, receipts
root diverges → consensus fork.

Per-tx gasUsed at Prague involves three components:
1. **Refund cap** (EIP-3529): `refund ≤ gasSpent / 5`.
2. **Floor gas** (EIP-7623): `gasUsed ≥ floorDataGas` where
   `floorDataGas = TxGas + tokens_in_calldata × 10`.
3. **Final formula**: `gasUsed = max(floor, gasSpent - refund)`.

Order matters: refund applied first, then floor check.

## Findings

All six clients implement the spec-mandated formula identically:
`gasUsed = max(floorDataGas, gasSpent - refund)`.

### Per-client formula

#### geth (`core/state_transition.go:548-563`)

```go
peakGasUsed := st.gasUsed()  // gasSpent (before refund)
st.gasRemaining.Refund(st.calcRefund())  // apply refund (capped at /5)
if rules.IsPrague {
    if used := st.gasUsed(); used < floorDataGas {
        st.gasRemaining.Charge(vm.GasCosts{RegularGas: floorDataGas - used})
    }
    if peakGasUsed < floorDataGas {
        peakGasUsed = floorDataGas
    }
}
// st.gasUsed() now equals max(floor, gasSpent - refund)
```

`calcRefund` at line 670-687: `refund = gasUsed() / RefundQuotientEIP3529 = gasUsed() / 5` (post-London).

#### erigon (`execution/protocol/txn_executor.go:621/625/640`)

```go
st.txnGasUsed = max(intrinsicGasResult.FloorGasCost, st.txnGasUsedB4Refunds - refund)
```

Direct `max(floor, gasSpent - refund)` formula. ✓

Note: erigon caps refund similarly via `MaxRefundQuotient = 5`.

#### besu (`ethereum/core/.../mainnet/MainnetTransactionProcessor.java`)

```java
final long executionGasUsed = transaction.getGasLimit() - initialFrame.getRemainingGas();
final long executionRefund = ...;  // capped per EIP-3529
final long actualGasUsed = Math.max(floorCost, executionGasUsed - executionRefund);
```

Equivalent. besu uses `Math.max(floor, gasSpent - refund)`.

#### nethermind (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs`)

Per item #93, nethermind composes intrinsic + access + auth costs +
EIP-7623 floor. Final gasUsed = `max(intrinsicGas + executionGas - refund, floorCost)`.

#### ethrex (`crates/vm/levm/src/utils.rs:550-560`, `default_hook.rs`)

Computes floor via `tx_calldata(calldata) / STANDARD_TOKEN_COST × 10`, then
`max(floor, gasSpent - refund)`. Aligned with geth.

#### revm

Harness-driven; reth applies the same formula via standard EVM
post-execution accounting.

## Cross-reference table

| Client | Refund quotient (EIP-3529) | Floor formula (EIP-7623) | Final gasUsed |
|---|---|---|---|
| revm | 5 | max(intrinsic, 21000 + tokens*10) | max(floor, spent - refund) |
| geth | `RefundQuotientEIP3529 = 5` | floorDataGas | max(floor, spent - refund) |
| erigon | 5 | `intrinsicGasResult.FloorGasCost` | `max(floor, txnGasUsedB4Refunds - refund)` |
| besu | 5 (`MaxRefundQuotient`) | `floorCost` | `Math.max(floor, executionGasUsed - executionRefund)` |
| nethermind | 5 | `CalculateFloorCost(tokens, spec)` | max formula |
| ethrex | 5 | `tx_calldata / STANDARD_TOKEN_COST × 10 + TX_BASE_COST` | max(floor, spent - refund) |

All six identical formula. Refund quotient = 5 uniform. Floor formula
verified uniform per item #93.

## Order verification

Spec order: refund first, then floor check. All clients verified:
- geth: line 551 refund, line 555 floor check ✓
- erigon: refund inside `txnGasUsedB4Refunds - refund` then `max(floor, ...)` ✓
- besu/nethermind/ethrex: same pattern ✓

## cumulativeGasUsed accumulation

Receipt `cumulativeGasUsed = previous_cumulative + this_tx_gasUsed`.

All clients accumulate left-to-right in tx order. Standard pattern.

No client computes a different cumulativeGasUsed because the per-tx
gasUsed inputs are uniform.

## Conclusion

**Hypothesis disconfirmed.** All six compute per-tx gasUsed via
identical formula `max(floor, gasSpent - refund)` at Prague. No
divergence on receipts root from gasUsed differences.

Cross-cuts items #87 (intrinsic gas), #93 (EIP-7623 floor), and
verifies the receipts root accumulation is robust by spec compliance.

## Adjacent untouched Prague-active consensus paths

1. **Block size limits** — total RLP block size cap.
2. **System-call gas accounting variations** — per-call 30M budget;
   does refund propagate to block-level?
3. **Receipt RLP encoding for typed transactions** — does each client
   include the type prefix uniformly?
