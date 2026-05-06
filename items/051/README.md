---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-160]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 51: EXP opcode gas calculation

## Summary

The EVM `EXP` opcode charges `BASE + BYTE_COST * exponent_byte_length`
where `BASE = 10` and `BYTE_COST = 50` post-EIP-160 (`10` pre-Frontier
→ `50` after Spurious Dragon). The audit question is whether every
client computes the same `exponent_byte_length` for the boundary cases
— specifically `exponent = 0` (where leading-zero handling determines
whether the byte length is 0 or 1) and large exponents (where `bitLen`
must round up correctly). Re-checked source-level: every client
computes `byte_length(0) = 0` (so EXP gas = 10 for zero exponent) and
uses one of three algebraically equivalent formulas for non-zero
exponent. Geth's `evm statetest` empirically produces gas-used that
matches the 10-charge for the zero-exponent vector. No divergence.
Osaka does not modify EXP.

## Question

Does each client charge the same gas for `EXP` across:

  1. `exponent = 0` (the byte-length-vs-leading-zero boundary case)?
  2. `exponent` ranging across 1 byte, 32 bytes, and the boundary
     between?
  3. Combined with the pre/post-EIP-160 byte-cost transition (50 vs 10
     gas/byte)?

## Hypotheses

- **H1.** Every client computes `exponent_byte_length(0) = 0` (so
  `EXP gas(zero) = BASE = 10`), via one of:
  - `(power.bitLen() + 7) / 8` returning 0 (geth, besu, ethrex);
  - early `is_zero()` short-circuit (revm `exp_cost`);
  - `CountLeadingZeros() >> 3 == 32` (nethermind), short-circuiting to
    `PushOne` without charging the byte-multiplied cost.
- **H2.** For non-zero exponent, every client computes
  `byte_length(power) = floor(log2(power)/8) + 1` via either
  `(bitLen + 7) / 8`, or `log2floor(power) / 8 + 1`, or
  `32 - (CountLeadingZeros / 8)` — algebraically equivalent.
- **H3.** Every client uses the EIP-160 byte cost of 50 from Spurious
  Dragon onward (active at every fork from Spurious Dragon through
  Osaka).
- **H4.** No Osaka EIP modifies the EXP gas schedule or the
  byte-length formula.

## Findings

### geth

`core/vm/gas_table.go:354–378`:

```go
// core/vm/gas_table.go:354–378
func gasExpFrontier(evm *EVM, contract *Contract, stack *Stack, mem *Memory, memorySize uint64) (GasCosts, error) {
    expByteLen := uint64((stack.back(1).BitLen() + 7) / 8)

    var (
        gas      = expByteLen * params.ExpByteFrontier // no overflow check required. Max is 256 * ExpByte gas
        overflow bool
    )
    if gas, overflow = math.SafeAdd(gas, params.ExpGas); overflow {
        return GasCosts{}, ErrGasUintOverflow
    }
    return GasCosts{RegularGas: gas}, nil
}

func gasExpEIP158(evm *EVM, contract *Contract, stack *Stack, mem *Memory, memorySize uint64) (GasCosts, error) {
    expByteLen := uint64((stack.back(1).BitLen() + 7) / 8)

    var (
        gas      = expByteLen * params.ExpByteEIP158 // no overflow check required. Max is 256 * ExpByte gas
        overflow bool
    )
    if gas, overflow = math.SafeAdd(gas, params.ExpGas); overflow {
        return GasCosts{}, ErrGasUintOverflow
    }
    return GasCosts{RegularGas: gas}, nil
}
```

`uint256.Int.BitLen()` returns 0 for zero → `expByteLen = 0` → `gas = 0
+ ExpGas = 10`. `params.ExpGas = 10` and `params.ExpByteFrontier = 10`
(`params/protocol_params.go:83,121`); `params.ExpByteEIP158` (= EIP-160's
50) is the post-Spurious-Dragon byte cost. H1, H2, H3, H4 ✓ — Osaka
inherits Prague's gasExpEIP158.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/ExpOperation.java:52–62`:

```java
// ExpOperation.java:52–62
public static OperationResult staticOperation(
    final MessageFrame frame, final GasCalculator gasCalculator) {
  final Bytes number = frame.popStackItem();
  final Bytes power = frame.popStackItem();

  final int numBytes = (power.bitLength() + 7) / 8;

  final long cost = gasCalculator.expOperationGasCost(numBytes);
  if (frame.getRemainingGas() < cost) {
    return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
  }
  ...
}
```

`Bytes.bitLength()` returns 0 for the all-zero `power` → `numBytes = 0`
→ `expOperationGasCost(0) = ExpGas + 0 = 10`. H1, H2, H3, H4 ✓.
`OsakaGasCalculator` extends `PragueGasCalculator` and does not
override `expOperationGasCost`.

### erigon

`execution/vm/gas_table.go:411–435`:

```go
// execution/vm/gas_table.go:411–435
func gasExpFrontier(_ *EVM, callContext *CallContext, availableGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
    expByteLen := uint64(common.BitLenToByteLen(callContext.Stack.data[callContext.Stack.len()-2].BitLen()))

    var (
        gas      = expByteLen * params.ExpByteFrontier // no overflow check required. Max is 256 * ExpByte gas
        overflow bool
    )
    if gas, overflow = math.SafeAdd(gas, params.ExpGas); overflow {
        return mdgas.MdGas{}, ErrGasUintOverflow
    }
    ...
}

func gasExpEIP160(_ *EVM, callContext *CallContext, availableGas mdgas.MdGas, memorySize uint64) (mdgas.MdGas, error) {
    expByteLen := uint64(common.BitLenToByteLen(callContext.Stack.data[callContext.Stack.len()-2].BitLen()))

    var (
        gas      = expByteLen * params.ExpByteEIP160 // no overflow check required. Max is 256 * ExpByte gas
        overflow bool
    )
    if gas, overflow = math.SafeAdd(gas, params.ExpGas); overflow {
        return mdgas.MdGas{}, ErrGasUintOverflow
    }
    ...
}
```

`common.BitLenToByteLen(0) = 0` → `gas = 0 + ExpGas = 10`. Bit-for-bit
equivalent to geth's logic. H1, H2, H3, H4 ✓.

### revm

Two-stage: a base table charges 10 unconditionally for EXP, then
`exp_cost(power)` returns the *additional* dynamic byte cost.

Base (`crates/interpreter/src/instructions.rs:304–318`):

```rust
// crates/interpreter/src/instructions.rs:308–318
const fn gas_table_impl() -> GasTable {
    use bytecode::opcode::*;
    let mut table = [0u16; 256];
    table[STOP as usize] = 0;
    table[ADD as usize] = 3;
    ...
    table[EXP as usize] = gas::EXP as u16; // base
    ...
}
```

```rust
// crates/context/interface/src/cfg/gas.rs:195–196
/// Base gas cost for EXP instruction.
pub const EXP: u64 = 10;
```

Dynamic (`crates/context/interface/src/cfg/gas_params.rs:354–363`):

```rust
// crates/context/interface/src/cfg/gas_params.rs:354–363
/// `EXP` opcode cost calculation.
#[inline]
pub fn exp_cost(&self, power: U256) -> u64 {
    if power.is_zero() {
        return 0;
    }
    // EIP-160: EXP cost increase
    self.get(GasId::exp_byte_gas())
        .saturating_mul(log2floor(power) / 8 + 1)
}
```

Instruction (`crates/interpreter/src/instructions/arithmetic.rs:87–95`):

```rust
// crates/interpreter/src/instructions/arithmetic.rs:87–95
pub fn exp<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    gas!(
        context.interpreter,
        context.host.gas_params().exp_cost(*op2)
    );
    *op2 = op1.pow(*op2);
    Ok(())
}
```

For `power = 0`: base table charges 10 + `exp_cost` returns 0 → total
10. H1 ✓. For non-zero `power`: base 10 + `byte_gas * (log2floor(power)
/ 8 + 1)` — algebraically equivalent to `(bitLen + 7) / 8 = floor(log2 /
8) + 1`. H2 ✓. `exp_byte_gas` defaults to 50 post-EIP-160. H3, H4 ✓.

### ethrex

`crates/vm/levm/src/gas_cost.rs:25,250–264`:

```rust
// crates/vm/levm/src/gas_cost.rs:25
pub const EXP_STATIC: u64 = 10;
```

```rust
// crates/vm/levm/src/gas_cost.rs:250–264
pub fn exp(exponent: U256) -> Result<u64, VMError> {
    let exponent_byte_size = (exponent.bits().checked_add(7).ok_or(OutOfGas)?) / 8;

    let exponent_byte_size: u64 = exponent_byte_size
        .try_into()
        .map_err(|_| ExceptionalHalt::VeryLargeNumber)?;

    let exponent_byte_size_cost = EXP_DYNAMIC_BASE
        .checked_mul(exponent_byte_size)
        .ok_or(OutOfGas)?;

    EXP_STATIC
        .checked_add(exponent_byte_size_cost)
        .ok_or(OutOfGas.into())
}
```

`U256::bits()` returns 0 for zero → `(0 + 7) / 8 = 0` → `gas = 10 + 50
* 0 = 10`. H1, H2, H3 ✓. `EXP_DYNAMIC_BASE` is 50 post-Spurious Dragon.
H4 ✓ — no Osaka change.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:263–303`:

```csharp
// EvmInstructions.Math2Param.cs:263–303 (excerpted)
public static EvmExceptionType InstructionExp<TGasPolicy, TTracingInst>(VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TTracingInst : struct, IFlag
{
    // Charge the fixed gas cost for exponentiation.
    TGasPolicy.Consume(ref gas, GasCostOf.Exp);

    // Pop the base value and exponent from the stack.
    if (!stack.PopUInt256(out UInt256 a, out UInt256 exponent))
    {
        goto StackUnderflow;
    }

    // Determine the effective byte-length of the exponent.
    int leadingZeros = exponent.CountLeadingZeros() >> 3;
    if (leadingZeros == 32)
    {
        // Exponent is zero, so the result is 1.
        return stack.PushOne<TTracingInst>();
    }

    int expSize = 32 - leadingZeros;
    // Deduct gas proportional to the number of 32-byte words needed to represent the exponent.
    TGasPolicy.Consume(ref gas, vm.Spec.GasCosts.ExpByteCost * expSize);

    ...
}
```

For zero exponent: `CountLeadingZeros() == 256` → `leadingZeros = 32`
→ short-circuits to `PushOne` without charging `ExpByteCost * expSize`.
Only the fixed `GasCostOf.Exp = 10` was charged at line 268 → total 10.
H1 ✓. For non-zero: `expSize = 32 - leadingZeros` = byte length, where
`leadingZeros` is the number of fully-zero 8-bit limbs at the
most-significant end — algebraically equivalent to `(bitLen + 7) / 8`.
H2 ✓. `ExpByteCost = 50` post-EIP-160. H3, H4 ✓.

## Cross-reference table

| Client | Zero-exponent path | Non-zero formula | Total gas (zero exponent) | H4 Osaka unchanged |
|---|---|---|---|---|
| geth | `BitLen() = 0` → `expByteLen = 0` | `(BitLen + 7) / 8` | 10 (= ExpGas) | ✓ |
| besu | `bitLength() = 0` → `numBytes = 0` | `(bitLength + 7) / 8` | 10 (= `expOperationGasCost(0)`) | ✓ |
| erigon | `BitLenToByteLen(0) = 0` | `BitLenToByteLen(BitLen)` | 10 (= ExpGas) | ✓ |
| revm | `exp_cost(0) = 0` (early `is_zero()` return) | `log2floor(power) / 8 + 1` | 10 (base table EXP = 10) | ✓ |
| ethrex | `bits() = 0` → `byte_size = 0` | `(bits + 7) / 8` | 10 (= EXP_STATIC) | ✓ |
| nethermind | `CountLeadingZeros() == 256 → leadingZeros = 32` short-circuits to `PushOne` | `32 - (CountLeadingZeros / 8)` | 10 (= GasCostOf.Exp charged before short-circuit) | ✓ |

All three formulas (`(bitLen + 7) / 8`, `log2floor / 8 + 1`,
`32 - clz/8`) produce the same byte-length for any non-zero `power`.

## Empirical tests

State-test fixture: `items/051/exp_gas_zero_exponent.json`. Contract at
`0x...c0de` has bytecode `6000 600b 0a 5f 55 00`
(`PUSH1 0; PUSH1 11; EXP; PUSH0; SSTORE; STOP`); a tx calls it.

Geth result: gas-used = 43,118 = 21,000 (intrinsic) + 3 (PUSH1) + 3
(PUSH1) + **10 (EXP=10)** + 2 (PUSH0) + 22,100 (SSTORE: cold + new
storage slot) + 0 (STOP). Post-state root
`0x06d79f85…b7eb3`; `storage[0] = 1` (= 11^0).

Differential mechanism: the EXP=10 charge is directly observable in the
gas accounting — any client charging 60 (i.e. `BASE + 50 * 1` for a
spurious "byte_length(0) = 1" branch) would fail the post-state root
match because the coinbase fee balance (= `gasUsed * priority_fee`)
would be `50 * priority_fee` larger. Source audits confirm no client
reaches the `byte_length = 1` branch for zero input.

The non-zero edge equivalence is exercised across the full EELS state-
test suite (including the `frontier_to_spurious_dragon` boundary tests
that pin both `ExpByteFrontier = 10` and `ExpByteEIP158 = 50`).

## Conclusion

No divergence. All six clients charge the EIP-160 base + dynamic gas
formula for EXP with one of three algebraically-equivalent byte-length
computations, and every client computes `byte_length(0) = 0` so the
zero-exponent case costs exactly 10 gas. The empirical state-test
fixture in this directory confirms gas-used and post-state root for
the zero-exponent case on geth; the source audits show no other client
can deviate. Osaka does not modify EXP gas, the byte-length formula,
or the base/byte cost constants. No further audit action.
