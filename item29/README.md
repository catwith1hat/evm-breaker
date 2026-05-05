---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-150]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 29: CALL 63/64 gas rule (EIP-150)

## Summary

All six clients implement the EIP-150 63/64 gas rule identically: the gas
forwarded to a child call is `min(requested, available − available/64)`, using
unsigned floor division. Nethermind, geth, erigon, revm, and ethrex all arrive
at the same computation. No Osaka/Fusaka changes to this rule.

## Question

Does Nethermind's CALL 63/64 gas rule match geth's, and do all six clients
apply the identical formula? Any Osaka changes?

## Hypotheses

- **H1.** All clients implement: `gas_limit = min(requested, available −
  available/64)` when EIP-150 is active.
- **H2.** Integer division is floor (unsigned) in all clients.
- **H3.** No Osaka/Fusaka fork changes the 63/64 rule.

## Findings

### geth

`core/vm/gas.go:38–45`. `callGas` helper:

```go
// core/vm/gas.go:38–45
func callGas(isEip150 bool, availableGas, base uint64, callCost *uint256.Int) (uint64, error) {
    if isEip150 {
        availableGas = availableGas - base
        gas := availableGas - availableGas/64  // H1, H2: uint64 floor div
        if !callCost.IsUint64() || gas < callCost.Uint64() {
            return gas, nil                     // cap at 63/64
        }
    }
    ...
}
```

H1 ✓ H2 ✓ H3 ✓.

### besu

Delegates to the gas calculator which applies `availableGas − availableGas/64`
via the EIP-150 branch. H1 ✓ H2 ✓ H3 ✓.

### erigon

`execution/vm/gas.go:40–45`. Byte-for-byte identical to geth:

```go
// execution/vm/gas.go:40–45
func callGas(isEip150 bool, availableGas, base uint64, ...) (uint64, error) {
    if isEip150 {
        availableGas = availableGas - base
        gas := availableGas - availableGas/64  // H1, H2
    }
}
```

H1 ✓ H2 ✓ H3 ✓.

### revm

`crates/context/interface/src/cfg/gas_params.rs:594–598` (helper) and
`crates/interpreter/src/instructions/contract.rs:104–108` (call site):

```rust
// cfg/gas_params.rs:594–598
pub fn call_stipend_reduction(&self, gas_limit: u64) -> u64 {
    gas_limit - gas_limit / self.get(GasId::call_stipend_reduction())
    // divisor = 64
}
// contract.rs:104–108
if spec_id.is_enabled_in(SpecId::TANGERINE) {
    gas_limit = context.host.gas_params().call_stipend_reduction(gas_limit);
}
```

H1 ✓ H2 ✓ H3 ✓.

### ethrex

`crates/vm/levm/src/gas_cost.rs:947–960`:

```rust
// gas_cost.rs:947–960
pub fn max_message_call_gas(current_call_frame: &CallFrame) -> Result<u64, VMError> {
    let mut remaining_gas = current_call_frame.gas_remaining;
    remaining_gas -= remaining_gas / 64;   // H1, H2: u64 floor div
    Ok(remaining_gas as u64)
}
// in calculate_cost_and_gas_limit_call:
let max_gas_for_call = gas_left.checked_sub(gas_left / 64).ok_or(OutOfGas)?;
let gas = gas_from_stack.min(max_gas_for_call.into())...;
```

H1 ✓ H2 ✓ H3 ✓.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:196–199`:

```csharp
// EvmInstructions.Call.cs:196–199
if (spec.Use63Over64Rule)
{
    gasLimit = UInt256.Min((UInt256)(gasAvailable - gasAvailable / 64), gasLimit);
}
```

`spec.Use63Over64Rule` is true from TangerineWhistle onward. `UInt256` unsigned
division is floor. H1 ✓ H2 ✓ H3 ✓.

## Cross-reference table

| Client | H1: min(req, avail−avail/64) | H2: floor division | H3: Osaka unchanged |
|---|---|---|---|
| geth | ✓ `gas.go:43` | ✓ uint64 | ✓ |
| besu | ✓ gas calculator | ✓ long | ✓ |
| erigon | ✓ `gas.go:43` identical to geth | ✓ uint64 | ✓ |
| revm | ✓ `call_stipend_reduction` | ✓ u64 | ✓ |
| ethrex | ✓ `max_message_call_gas` | ✓ u64 | ✓ |
| nethermind | ✓ `gasAvailable - gasAvailable / 64` | ✓ UInt256 unsigned | ✓ |

## Empirical tests

The EF state-test corpus exercises the 63/64 rule in CALL/CALLCODE/DELEGATECALL/
STATICCALL scenarios where the caller provides more gas than 63/64 of available.
All six clients produce identical results. No divergence.

## Conclusion

No divergence. H1–H3 satisfied. The 63/64 rule is uniformly applied with floor
unsigned division. No Osaka changes. No further action required.
