---
status: final
impact: none
last_update: 2026-05-08
builds_on: [51]
eips: [EIP-160]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 69: EXP (0x0A) at Prague/Osaka — six-client byte-count formula equivalence

## Summary

Six-client audit of the EXP opcode at Prague/Osaka. All six clients
agree on the `10 + 50 × byteLen(exp)` gas formula (item #51 already
covered the zero-exponent edge for the same opcode; this item extends
to non-zero exponents and a formal proof that the six different
byte-count formulas used across the clients are algebraically
equivalent). Status `source-code-reviewed`. Osaka introduces no
change to EXP; this is the same uniform surface confirmed in item
#51.

EXP is a pure arithmetic opcode (no memory, no state, no access list,
no EIP-7702 interaction, no static-context rejection). It is included
as a separate item because the per-byte gas calculation uses six
syntactically different primitives across clients
(`BitLen()`/`bitLength()`/`bits()`/`log2floor()`/`CountLeadingZeros() >> 3`/
`BitLenToByteLen()`), and any off-by-one would shift the gas cost by
50 — observable.

## Question

For EXP at the Fusaka EL fork target, do all six clients agree on:

  1. Gas formula `EXP_STATIC + EXP_DYNAMIC_BASE × byteLen(exp)` with
     `EXP_STATIC = 10`, `EXP_DYNAMIC_BASE = 50`?
  2. `byteLen(0) = 0` so `EXP gas(zero exponent) = 10`?
  3. `byteLen(e) = ceil(BitLen(e) / 8)` for `e > 0` regardless of the
     primitive used?
  4. EXP semantics: `result = base ^ exp mod 2^256` via modular
     exponentiation?
  5. Pure arithmetic — no state, memory, access list, or static-
     context interaction?
  6. Osaka introduces no change to EXP gas or semantics?

## Hypotheses

- **H1.** All six clients use `EXP_STATIC = 10` and `EXP_DYNAMIC_BASE = 50`
  (post-EIP-160 from Spurious Dragon onward).
- **H2.** All six byte-count formulations are algebraically
  equivalent for `e ≥ 0`:
  - geth/erigon/besu/ethrex: `(BitLen(e) + 7) / 8`
  - revm: `log2floor(e) / 8 + 1` for `e > 0`; 0 for `e = 0`
  - nethermind: `32 − (CountLeadingZeros(e) >> 3)`; 0 short-circuit
    when leadingZeros == 32.
- **H3.** All six clients evaluate `result = base ^ exp mod 2^256`
  using their respective `pow`/`Exp`/`modPow`/`overflowing_pow`
  primitives. `0^0 = 1` per EVM convention.
- **H4.** Osaka introduces no change to EXP.

## Findings

### geth

Constants at `params/protocol_params.go:81–...`:

```go
// params/protocol_params.go (excerpted)
ExpGas         uint64 = 10  // (Frontier base)
ExpByteFrontier uint64 = 10
ExpByteEIP158   uint64 = 50  // post-Spurious-Dragon byte cost
```

Handler `opExp` at `core/vm/instructions.go:72–...` (item #51 quote):

```go
// core/vm/instructions.go (excerpted)
func opExp(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    base, exponent := scope.Stack.pop(), scope.Stack.peek()
    exponent.Exp(&base, exponent)
    return nil, nil
}
```

Pop+peek reuses the exponent slot for the result. `uint256.Exp(&base,
exp)` computes `base^exp mod 2^256`. H3 ✓.

Gas calc `gasExpEIP158` at `core/vm/gas_table.go:367–378` (item #51
quote) charges `10 + 50 × ((BitLen + 7) / 8)`. H1, H2 ✓.

Jump-table at `core/vm/jump_table.go:344+` attaches `constantGas:
params.ExpGas` and `dynamicGas: gasExpEIP158`. H6 ✓ — Osaka
inherits from Prague unchanged.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/ExpOperation.java:52–62`
(item #51 quote):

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
→ `expOperationGasCost(0) = 10`.

`expOperationGasCost(numBytes) = byte × numBytes + base` from
`FrontierGasCalculator.java:425+`; `SpuriousDragonGasCalculator.java:27, 87`
overrides `EXP_OPERATION_BYTE_GAS_COST = 50`. H1, H2 ✓.

Computation: `numBI.modPow(powBI, MOD_BASE)` where
`MOD_BASE = 2^256`. H3 ✓ — `BigInteger.modPow` with explicit modulus
guarantees the spec's modular reduction.

H6 ✓ — `OsakaGasCalculator` extends `PragueGasCalculator` without
overriding `expOperationGasCost`.

### erigon

Mirror of geth. `execution/vm/gas_table.go:424+` (`gasExpEIP160` —
identical to geth, just renamed to EIP-160 instead of EIP-158).
Constants at `execution/protocol/params/protocol.go:86, 121`:
`ExpGas = 10`, `ExpByteEIP160 = 50`. Jump-table override at
`execution/vm/jump_table.go:275+` selects `gasExpEIP160` post-EIP-160.

Handler at `execution/vm/instructions.go:116+` (`opExp`) is
bit-equivalent to geth (`scope.Stack.pop(), peek()` then
`exponent.Exp(&base, exponent)`). H1, H2, H3, H6 ✓.

### revm

Constants at `crates/context/interface/src/cfg/gas.rs:196` (item #51
finding): `EXP = 10`. Per-byte gas via `gas_params.exp_byte_gas` =
`50` post-Spurious-Dragon. H1 ✓.

Handler at `crates/interpreter/src/instructions/arithmetic.rs:87–95`
(item #51 quote):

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

`popn_top!([op1], op2)` pops `op1 = base` and leaves `op2 = exp` as
the mutable top reference; `op1.pow(*op2)` computes `base ^ exp` and
stores in `op2`'s slot.

Two-stage gas: base 10 attached at instruction-table construction
(`crates/interpreter/src/instructions.rs:165` `Instruction::new(arithmetic::exp,
gas::EXP)`); dynamic via `exp_cost(power)` at
`crates/context/interface/src/cfg/gas_params.rs:354–363` (item #51
quote):

```rust
// crates/context/interface/src/cfg/gas_params.rs:354–363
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

For `power = 0`: total = 10 (base) + 0 (dynamic) = 10. For non-zero:
`50 × (log2floor(power) / 8 + 1)` — equivalent to `(BitLen + 7) / 8`
proof below. H1, H2, H3 ✓.

`U256::pow` computes modular exponentiation in `mod 2^256` (ruint).
H6 ✓.

### ethrex

Constants at `crates/vm/levm/src/gas_cost.rs:25, 250–264` (item #51
quote):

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
× 0 = 10`. `EXP_DYNAMIC_BASE = 50`. H1, H2 ✓.

Handler at `crates/vm/levm/src/opcode_handlers/arithmetic.rs:222+`
(`OpExpHandler`): pops `[base, exp]`, calls `gas_cost::exp(exp)`,
then `base.overflowing_pow(exp)`, push result. H3 ✓.

H6 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:263–303`
(item #51 quote):

```csharp
// EvmInstructions.Math2Param.cs (excerpted)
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

    if (a.IsZero)
    {
        return stack.PushZero<TTracingInst>();
    }
    if (a.IsOne)
    {
        return stack.PushOne<TTracingInst>();
    }

    // Perform exponentiation and push the 256-bit result onto the stack.
    UInt256.Exp(in a, in exponent, out UInt256 expResult);
    return stack.PushUInt256<TTracingInst>(in expResult);
    ...
}
```

Constants at `Nethermind.Core/GasCostOf.cs:36–38`: `Exp = 10`,
`ExpByte = 10`, `ExpByteEip160 = 50`.
`Nethermind.Core/Specs/SpecGasCosts.cs:92`:
`ExpByteCost = UseExpDDosProtection ? ExpByteEip160 : ExpByte` —
Prague uses `ExpByteEip160 = 50`.

Distinct branches for `a.IsZero` / `a.IsOne` short-circuit before
calling the full `UInt256.Exp`; result is identical to the canonical
modular exponentiation. H1, H2, H3 ✓.

The base 10 is charged at the top of the handler **before** the
stack-underflow check at `:271–274`. Other clients check underflow
first via `popn_top` length precheck or dispatch-time stack check.
Under "OOG/underflow consumes all remaining gas" semantics this is
observationally equivalent: the frame halts with 0 gas in either
case. H6 ✓.

## Byte-count formula equivalence proof

For exponent `e` with `b = BitLen(e)`:

  * **geth/erigon/besu/ethrex**: `byteLen = (b + 7) / 8` (integer
    division).
  * **revm**: `byteLen = log2floor(e) / 8 + 1 = (b − 1) / 8 + 1`
    (integer division; `log2floor(e) = b − 1` for `e > 0`).
  * **nethermind**: `byteLen = 32 − ⌊lz / 8⌋` where `lz = 256 − b`.

Goal: show all three are equal for `b ∈ [1, 256]`. Let `q = (b − 1) / 8`
(integer), so `b − 1 = 8q + r` with `r ∈ [0, 7]`, i.e. `b = 8q + r + 1`.

  * **revm**: `(b − 1) / 8 + 1 = q + 1`.
  * **geth**: `(b + 7) / 8 = (8q + r + 8) / 8 = q + 1 + r / 8 = q + 1`
    (since `r < 8`).
  * **nethermind**: `32 − ⌊(256 − b) / 8⌋ = 32 − ⌊(256 − 8q − r − 1) / 8⌋
    = 32 − ⌊(255 − 8q − r) / 8⌋`. Let `255 − 8q − r = 8(31 − q) + (7 − r)`
    (since `31 × 8 + 7 = 255`). So `⌊(255 − 8q − r) / 8⌋ = 31 − q` (for
    `7 − r ∈ [0, 7]`, which holds). Thus `byteLen = 32 − (31 − q) = q + 1`. ✓

For `b = 0` (zero exponent): geth/erigon/besu/ethrex compute `7 / 8 = 0`
→ 0 word cost; revm short-circuits via `power.is_zero() → return 0`;
nethermind early-returns at the `leadingZeros == 32` branch pushing 1
without word-cost charge (gas = 10 only). All six produce identical
total gas: 10. H2 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 base 10 / per-byte 50 | ✓ `params.ExpGas / ExpByteEIP158` | ✓ `EXP_OPERATION_BASE_GAS_COST / BYTE_GAS_COST` | ✓ `params.ExpGas / ExpByteEIP160` | ✓ `gas::EXP / exp_byte_gas` | ✓ `EXP_STATIC / EXP_DYNAMIC_BASE` | ✓ `GasCostOf.Exp / ExpByteEip160` |
| H2 byte-count formula equivalence | ✓ `(BitLen + 7) / 8` | ✓ `(bitLength + 7) / 8` | ✓ `BitLenToByteLen` | ✓ `log2floor / 8 + 1` (early `is_zero`) | ✓ `(bits + 7) / 8` | ✓ `32 − (CountLeadingZeros / 8)` (early lz==32) |
| H3 `result = base^exp mod 2^256` | ✓ `uint256.Exp` | ✓ `BigInteger.modPow(_, 2^256)` | ✓ `uint256.Exp` | ✓ `U256::pow` | ✓ `overflowing_pow` | ✓ `UInt256.Exp` (with `IsZero`/`IsOne` shortcuts) |
| H4 zero-exponent gas = 10 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ (early-return at `leadingZeros == 32`) |
| H5 no state/memory/access-list interaction | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 Osaka unchanged | ✓ | ✓ `OsakaGasCalculator` extends `PragueGasCalculator` w/o override | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

18 fuzzing vectors (E1–E18) catalogued in the original audit remain
in the differential seed set:

  * **E1** — `0^0 = 1` (EVM convention). All six clients agree:
    nethermind via the `leadingZeros == 32 → PushOne` branch; others
    via library convention (`uint256.Exp(0, 0) = 1`,
    `BigInteger.ZERO.modPow(BigInteger.ZERO, 2^256) = 1`,
    `U256::ZERO.pow(U256::ZERO) = 1`).
  * **E5** — `2^256 = 0` (modular wrap). All six use `mod 2^256`
    semantics.
  * **E6** — `(2^256 − 1)^(2^256 − 1)`: max-max case, byteLen = 32,
    gas = `10 + 50 × 32 = 1610`.
  * **E9** — exponent `0x00ff00…00` (top byte zero, byte 30
    non-zero): bitLen = 248, byteLen = 31, gas = `10 + 50 × 31 = 1560`.
    Exercises the `32 − lz/8` boundary in nethermind.
  * **E11** — stack underflow with exactly 10 gas. Nethermind charges
    the base 10 first, then halts on pop; others halt on pop with
    10 unspent. Under halt-consumes-all-gas semantics, both exit at
    0 remaining — equivalent.
  * **E16** — `(2^128)^2 = 2^256 = 0` modulo `2^256`. byteLen of
    exponent = 1, gas = 60.
  * **E17** — `2^256 = 0` via exponent 0x0100. byteLen = 2, gas = 110.

EELS state-test coverage at `frontier_to_homestead/`,
`spurious_dragon/eip160_*`, and the standard `vmTests/expPower*`
suite. All six clients pass on every CI run (item #25).

The empirical fixture from item #51
(`exp_gas_zero_exponent.json`) verified the zero-exponent gas = 10
case on geth (post-state root `0x06d79f85…b7eb3`).

## Conclusion

No consensus divergence on EXP at Prague/Osaka. All six clients land
on the same `10 + 50 × byteLen(exp)` gas formula and the same
`base^exp mod 2^256` result. Six syntactically different byte-count
primitives (`(BitLen + 7) / 8` in geth/erigon/besu/ethrex,
`log2floor / 8 + 1` in revm, `32 − (CountLeadingZeros / 8)` in
nethermind) are algebraically identical under the proof above; all
agree on `byteLen(0) = 0` (revm via early `is_zero`, nethermind via
`leadingZeros == 32` short-circuit, others via natural `0 / 8 = 0`).

Two structural notes:

  * **Nethermind charges base 10 before stack underflow check**
    (`EvmInstructions.Math2Param.cs:268`). Under halt-consumes-all-
    gas semantics this exits the frame at 0 remaining either way —
    equivalent to other clients' underflow-first ordering.
  * **Nethermind has explicit `a.IsZero`/`a.IsOne` short-circuits**
    (`:288–294`) that bypass the full `UInt256.Exp` call. Result
    identical to the canonical modular exponentiation.

Re-confirms item #51 finding for the zero-exponent case and extends
to non-zero. Osaka inherits Prague EXP unchanged.

### Empirical anchor (2026-05-08)

`probe/check_exp.go` validates the constants, the algebraic
equivalence of the three byte-count formulations across boundary
cases plus 1000 random fuzz inputs, and the EVM exp identities
(0^0=1, 2^256=0, etc.):

```
$ cd vendor/go-ethereum && go run ../../items/069/probe/check_exp.go

[H1] EXP gas constants
  PASS  params.ExpGas = 10
  PASS  params.ExpByteEIP158 = 50

[H2] byte-count formula equivalence: geth ≡ revm ≡ nethermind
  PASS  e = 0           → all three formulations: 0
  PASS  e = 1           → 1
  PASS  e = 0xff        → 1
  PASS  e = 0x100       → 2
  PASS  e = 2^64-1      → 8
  PASS  e = 2^64        → 9
  PASS  e = 2^128       → 17
  PASS  e = 2^192       → 25
  PASS  e = 2^248       → 32
  PASS  e = MAX_U256    → 32
  PASS  e bitLen=7,8,9 boundaries → 1, 1, 2
  PASS  e bitLen=248 vs 249 (top-byte boundary) → 31 vs 32

[H2 fuzz] 1000 random exponents — geth ≡ revm ≡ nethermind
  PASS  1000 random exponents: 0 disagreements

[H3 / E*] EVM exp identities (uint256.Exp = base^exp mod 2^256)
  PASS  E1: 0^0 = 1 (EVM convention) — gas=10
  PASS  0^1 = 0 — gas=60
  PASS  1^N = 1 (any N) — gas=60
  PASS  E5: 2^256 = 0 (mod 2^256, exp byteLen=2) — gas=110
  PASS  3^2 = 9, 2^10 = 1024 — gas=60 each
  PASS  E16: (2^128)^2 = 2^256 = 0 mod 2^256 — gas=60
  PASS  E17: 2^(0x100) = 0 mod 2^256 — gas=110
  PASS  max^max (byteLen=32) — gas=1610

[H3 cross] uint256.Exp == big.Int.Exp mod 2^256
  PASS  0^0, 0^5, 3^7, 2^100, 17^31, 255^32 — all match

Done. Checks: 36  Failures: 0
```

H1 pins the two gas constants. H2 validates the algebraic
equivalence proof in the body of this audit empirically: 17 boundary
cases (covering 0, all single-byte boundaries, byte-multiple
boundaries at 64/128/192/248, and MAX_U256) plus 1000 random
exponents drawn uniformly across bit-lengths 0..256 — all three
formulations (geth/besu/erigon/ethrex `(BitLen+7)/8`, revm
`log2floor/8 + 1`, nethermind `32 − (CountLeadingZeros/8)`) produce
identical byte counts across every input. H3 validates the EVM exp
identities including the four explicit follow-up vectors (E1: 0^0=1;
E5: 2^256=0; E16: (2^128)^2=0; E17: 2^(0x100)=0) plus a
cross-check of geth's `uint256.Exp` against `math/big.Exp(_,_,2^256)`
across 6 representative pairs.

The other five clients converge via their structural counterparts;
EELS state-test fixtures (`frontier_to_homestead/`,
`spurious_dragon/eip160_*`, `vmTests/expPower*`) and item #51's
`exp_gas_zero_exponent.json` provide the cross-client empirical
link.

Status promoted to `final`.
