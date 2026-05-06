---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-7623]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 11: EIP-7623 floor data gas

## Summary

All six clients implement EIP-7623 floor data gas consistently at Prague and
Osaka: tokens = zero_bytes × 1 + nonzero_bytes × 4; TOKEN_COST_FLOOR = 10;
floor = 21,000 + tokens × 10. The floor is enforced both at admission
(gas_limit ≥ floor) and post-execution (effective_gas = max(floor,
gas_used − refunds)). No Osaka/Fusaka-specific changes to EIP-7623. A
post-Osaka fork ("Glamsterdam") introduces EIP-7976 (token cost → 16,
all bytes) and EIP-7981 (access-list floor); these are out of scope.

## Question

EIP-7623 (Prague) raises the minimum gas cost for calldata-heavy transactions
by introducing a floor: each byte of calldata contributes to a token count,
and the transaction must pay at least `21,000 + tokens × 10` gas regardless
of actual execution cost. Do all clients agree on the token formula, the
constant, and where in the execution pipeline the floor is applied?

## Hypotheses

- **H1.** Token formula: `tokens = zero_bytes × 1 + nonzero_bytes × 4`.
- **H2.** Floor formula: `21,000 + tokens × 10` (TOKEN_COST_FLOOR = 10).
- **H3.** Admission check: `gas_limit ≥ floor` (reject if below).
- **H4.** Post-execution enforcement: `effective_gas = max(floor, gas_used_before_refunds − refund)`.
- **H5.** No Osaka/Fusaka fork changes EIP-7623 behavior.

## Findings

### geth

`core/state_transition.go:119–148`. The `FloorDataGas` function:

```go
// core/state_transition.go:119–148
func FloorDataGas(rules params.Rules, data []byte) (uint64, error) {
    if rules.IsAmsterdam {
        // EIP-7976 (post-Osaka): all bytes as 4 tokens at 16 gas/token — out of scope
        tokens = uint64(len(data)) * params.TxTokenPerNonZeroByte
        tokenCost = params.TxCostFloorPerToken7976
    } else {
        z  := uint64(bytes.Count(data, []byte{0}))
        nz := uint64(len(data)) - z
        tokens    = nz*params.TxTokenPerNonZeroByte + z  // H1: nonzero×4 + zero×1
        tokenCost = params.TxCostFloorPerToken            // H2: = 10
    }
    return params.TxGas + tokens*tokenCost, nil           // H2: 21000 + tokens×10
}
```

Constants (`params/protocol_params.go:97–99`):
`TxTokenPerNonZeroByte = 4`, `TxCostFloorPerToken = 10`.

Admission (`state_transition.go:482`): `if msg.GasLimit < floorDataGas`.
Post-execution (`state_transition.go:556–558`):
```go
if used := st.gasUsed(); used < floorDataGas {
    st.gasRemaining.Charge(vm.GasCosts{RegularGas: floorDataGas - used})
}
```
H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### besu

`PragueGasCalculator.java:37, 96–106`:

```java
// PragueGasCalculator.java:37, 96–106
private static final long TOTAL_COST_FLOOR_PER_TOKEN = 10L;        // H2

public long transactionFloorCost(final Transaction transaction) {
    return clampedAdd(
        getMinimumTransactionCost(),                                 // 21000
        tokensInCallData(transaction.getPayload().size(),
                         transaction.getPayloadZeroBytes())
            * TOTAL_COST_FLOOR_PER_TOKEN);                          // H2: ×10
}
private long tokensInCallData(final long payloadSize, final long zeroBytes) {
    return clampedAdd(zeroBytes, (payloadSize - zeroBytes) * 4);    // H1: z + nz×4
}
```

Post-execution (`PragueGasCalculator.java:77`):
`final long totalGasUsed = Math.max(executionGasUsed, transactionFloorCost(transaction));` H4 ✓.
H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### erigon

`execution/protocol/mdgas/intrinsic_gas.go:149–200` — erigon uses the
algebraically equivalent form `dataLen + 3×nz` = z + 4×nz:

```go
// intrinsic_gas.go:183–196
costPerToken = params.TxTotalCostFloorPerToken  // H2: = 10
if args.IsEIP7623 && dataLen > 0 {
    nzTokens, _ := math.SafeMul(3, nz)
    calldataFloorTokens, _ = math.SafeAdd(dataLen, nzTokens)
    // dataLen + 3×nz = (z+nz) + 3×nz = z + 4×nz  ✓ H1
}
```

Admission (`txn_executor.go:537`): `if st.msg.Gas() < FloorGasCost`.
Post-execution (`txn_executor.go:618`): `max(blockRegular, FloorGasCost)`.
H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### revm

`crates/context/interface/src/cfg/gas.rs:237, 449–452`:

```rust
// gas.rs:237
pub const TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10;  // H2

// gas.rs:449–452
pub fn get_tokens_in_calldata(input: &[u8], non_zero_data_multiplier: u64) -> u64 {
    let zero_data_len     = input.iter().filter(|v| **v == 0).count() as u64;
    let non_zero_data_len = input.len() as u64 - zero_data_len;
    zero_data_len + non_zero_data_len * non_zero_data_multiplier  // H1: z + nz×4
}
```

Post-execution (`crates/handler/src/post_execution.rs:33–43`):
```rust
pub const fn eip7623_check_gas_floor(gas: &mut Gas, init_and_floor_gas: InitialAndFloorGas) {
    let gas_used_after_refund = gas_used_before_refund.saturating_sub(gas.refunded() as u64);
    if gas_used_after_refund < init_and_floor_gas.floor_gas {
        gas.set_spent(init_and_floor_gas.floor_gas + gas.reservoir());  // H4
        gas.set_refund(0);
    }
}
```
H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### ethrex

`crates/vm/levm/src/gas_cost.rs:199` and
`crates/vm/levm/src/hooks/default_hook.rs:394–421`:

```rust
// gas_cost.rs:199
pub const STANDARD_TOKEN_COST: u64 = 4;
pub const TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10;  // H2

// default_hook.rs:394–408
let calldata_cost: u64 = gas_cost::tx_calldata(&calldata)?;
// tx_calldata = zero_bytes×4 + nonzero_bytes×16
let tokens_in_calldata: u64 = calldata_cost / STANDARD_TOKEN_COST;  // H1: z + nz×4
let floor_cost_by_tokens = tokens_in_calldata
    .checked_mul(TOTAL_COST_FLOOR_PER_TOKEN)?  // H2: ×10
    .checked_add(TX_BASE_COST)?;               // +21000

if vm.current_call_frame.gas_limit < floor_cost_by_tokens {
    return Err(TxValidationError::IntrinsicGasBelowFloorGasCost.into());  // H3
}
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### nethermind

`Nethermind.Evm/GasPolicy/IGasPolicy.cs:448–451` and `GasCostOf.cs:70`:

```csharp
// GasCostOf.cs:70
public const long TotalCostFloorPerTokenEip7623 = 10;  // H2

// IGasPolicy.cs:448–451
protected static long CalculateFloorCost(...) => spec switch
{
    { IsEip7623Enabled: true } =>
        GasCostOf.Transaction                            // 21000
        + tokensInCallData * spec.GasCosts.TotalCostFloorPerToken,  // H2: ×10
};
// tokensInCallData = zero_bytes + nonzero_bytes×4  ✓ H1
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

## Cross-reference table

| Client | H1: tokens = z + nz×4 | H2: floor = 21000 + t×10 | H3: admission | H4: post-exec max | H5: Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `nz×4 + z` | ✓ `TxCostFloorPerToken=10` | ✓ line 482 | ✓ `charge(floor-used)` | ✓ |
| besu | ✓ `z + nz×4` | ✓ `TOTAL_COST_FLOOR_PER_TOKEN=10` | ✓ gas calculator | ✓ `Math.max(exec, floor)` | ✓ |
| erigon | ✓ `dataLen + 3×nz` = z+4nz | ✓ `TxTotalCostFloorPerToken=10` | ✓ `Gas() < FloorGasCost` | ✓ `max(block, floor)` | ✓ |
| revm | ✓ `z + nz×multiplier` (mult=4) | ✓ `TOTAL_COST_FLOOR_PER_TOKEN=10` | ✓ `InitialAndFloorGas` | ✓ `eip7623_check_gas_floor` | ✓ |
| ethrex | ✓ `calldata_cost/4` = z+4nz | ✓ `TOTAL_COST_FLOOR_PER_TOKEN=10` | ✓ `gas_limit < floor` | ✓ `max(floor, gas_used)` | ✓ |
| nethermind | ✓ `z + nz×4` | ✓ `TotalCostFloorPerTokenEip7623=10` | ✓ gas policy | ✓ `Math.Max(regular, floor)` | ✓ |

## Empirical tests

EF state tests for EIP-7623 cover: zero-byte-only calldata, nonzero-byte-only
calldata, mixed calldata, gas_limit exactly at floor, gas_limit one below floor
(rejected), execution gas below floor (floor charged). All six clients pass.

Note: several clients implement the post-Osaka EIP-7976 path (token cost → 16,
all bytes) already, gated behind a future fork flag. At Osaka this path is
inactive; EIP-7623 behaviour is unchanged.

## Conclusion

No divergence. All five hypotheses satisfied across all six clients. EIP-7623
is stable from Prague through Osaka/Fusaka. No further action required.
