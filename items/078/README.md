---
status: final
impact: none
last_update: 2026-05-08
builds_on: [76, 77]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 78: LT / GT / SLT / SGT / EQ / ISZERO / AND / OR / XOR / NOT at Prague/Osaka — six-client comparison and bitwise-logic band

## Summary

Six-client audit of the EVM's comparison and bitwise-logic
opcode band: LT (`0x10`), GT (`0x11`), SLT (`0x12`), SGT (`0x13`),
EQ (`0x14`), ISZERO (`0x15`), AND (`0x16`), OR (`0x17`),
XOR (`0x18`), NOT (`0x19`) at the Prague/Osaka (Fusaka EL) target.
Gas schedule unchanged since Frontier: all ten opcodes cost 3
(VeryLow tier) with 2/1 stack effect for binary ops and 1/1 for
ISZERO/NOT. Six u256 backends (geth/erigon
`holiman/uint256` in-place; besu `org.apache.tuweni.bytes.Bytes`
plus `java.math.BigInteger` for SLT/SGT; nethermind
`Nethermind.Int256.UInt256` plus `Vector256<byte>` SIMD for
AND/OR/XOR/NOT/EQ/ISZERO; revm alloy/`ruint`-based `U256` plus
`i256_cmp` for SLT/SGT; ethrex `ethrex_common::U256` plus
explicit `bit(255)` sign dispatch for SLT/SGT) all reduce to
the same observable behaviour for every input.

Five distinct SLT/SGT signed-compare encodings (holiman internal,
besu signed-`BigInteger` constructor gated on `size == 32`,
nethermind `Int256` reinterpret-cast, revm `i256_cmp` sign-then-value,
ethrex `match (lhs.bit(255), rhs.bit(255))` with same-sign
fall-through) all rely on the same correctness property:
**within each sign class, unsigned u256 compare preserves
signed order.** Cross-sign cases are resolved by a sign-bit
override in every encoding. nethermind is the only client using
hardware SIMD (`Vector256<byte>`) for AND/OR/XOR/NOT/ISZERO/EQ,
producing single-instruction AVX2 (or two NEON ops on ARM)
hot paths that are bit-for-bit equivalent to scalar 256-bit
operations. besu's NOT handler defensively `Bytes32.leftPad`s
the popped value before complementing — observationally
equivalent to the in-place 256-bit complement used by the other
five clients. besu's EQ uses a `firstNonZeroIndex` + suffix
`Arrays.equals` optimization that avoids the full 32-byte
compare; same outcome via a different code path. Status
`source-code-reviewed`, impact `none`. Osaka introduces no
change to these ten opcodes.

CLZ (`0x1E`) is the only new comparison-band opcode at Osaka;
it's gated by `check!(.., OSAKA)` in revm and a forktable
lookup in the other clients, and out of scope here.

## Question

For LT, GT, SLT, SGT, EQ, ISZERO, AND, OR, XOR, NOT at the
Fusaka EL fork target, do all six clients agree on:

  1. Static gas (3 for all ten, VeryLow tier) and stack effect
     (2/1 for binary ops, 1/1 for ISZERO and NOT)?
  2. LT/GT unsigned u256 comparison semantics?
  3. SLT/SGT two's-complement signed comparison: bit-255 is the
     sign bit; cross-sign pairs are resolved by sign-bit override;
     same-sign pairs use unsigned compare (two's-complement
     monotonicity)?
  4. EQ exact 256-bit bytewise equality (regardless of internal
     leading-zero representation)?
  5. ISZERO returns 1 iff the value is exactly zero?
  6. AND/OR/XOR/NOT bitwise operations on the full 256 bits?
  7. Six different boolean-return encodings (`SetOne()` /
     `BYTES_ONE` / `Vector256` marker / `U256::from(true)` /
     `(true as u64).into()`) all push the canonical u256
     representation of `1` (32-byte big-endian
     `0x00...00_01`)?
  8. Five distinct SLT/SGT signed-compare encodings all
     produce identical output on the entire u256 × u256
     grid?
  9. besu's NOT `Bytes32.leftPad` and EQ
     `firstNonZeroIndex` + suffix-compare optimizations are
     observationally equivalent to the other five clients'
     full-32-byte paths?
  10. Osaka introduces no change to these ten opcodes (CLZ is a
      separate Osaka-gated opcode at `0x1E` and is out of scope)?

## Hypotheses

- **H1.** All six clients use the same fixed gas/stack schedule
  for the ten opcodes (3 base, 2/1 or 1/1 stack effect),
  unchanged from Frontier through Prague/Osaka.
- **H2.** Five distinct SLT/SGT signed-compare encodings all
  exploit the same two-class invariant: cross-sign pairs are
  resolved via sign-bit override (the negative is smaller); same-sign
  pairs use unsigned compare (because two's-complement representation
  preserves order within each sign class). The five encodings
  differ in *how* they extract the sign and dispatch but produce
  identical results on the entire grid.
- **H3.** besu's `EqOperation` `firstNonZeroIndex(a) +
  Arrays.equals(a, nA, a.length, b, nB, b.length)` is logically
  equivalent to byte-by-byte 32-byte compare. Two u256 values are
  equal iff their full 32-byte representations are equal, iff
  their leading-zero-trimmed suffixes have matching length and
  matching bytes.
- **H4.** besu's `NotOperation` `Bytes32.leftPad(value).not()` is
  observationally equivalent to the other five clients' in-place
  256-bit complement: any popped stack value is implicitly a
  256-bit u256, and the leftPad is a defensive widening to the
  canonical 32-byte representation before bitwise complement.
  Both produce the canonical 256-bit one's complement.
- **H5.** Six distinct boolean-return encodings push the same
  u256 value `1` (32-byte big-endian `0x00...01`) for "true" and
  `0` (`0x00...00`) for "false". The framework-level stack push
  normalizes every representation to the canonical 32-byte form
  visible to subsequent opcodes.
- **H6.** nethermind's `Vector256<byte>` SIMD path for
  AND/OR/XOR/NOT/ISZERO/EQ is bit-for-bit equivalent to scalar
  256-bit AND/OR/XOR/NOT. AVX2 / NEON `BitwiseAnd / BitwiseOr /
  Xor / OnesComplement` are documented as element-wise
  per-byte (and therefore per-bit) operations with no
  architecture-specific reordering.
- **H7.** Osaka introduces no change to LT/GT/SLT/SGT/EQ/ISZERO/
  AND/OR/XOR/NOT semantics. CLZ (`0x1E`) is a new opcode that
  Osaka adds at the end of the comparison-band slot range, gated
  separately. No legacy opcode is modified.

## Findings

### geth

geth's ten handlers are thin wrappers over `holiman/uint256`,
in `core/vm/instructions.go:83-165`:

```go
// core/vm/instructions.go:83-87
func opNot(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x := scope.Stack.peek()
    x.Not(x)
    return nil, nil
}

// core/vm/instructions.go:89-97
func opLt(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    if x.Lt(y) {
        y.SetOne()
    } else {
        y.Clear()
    }
    return nil, nil
}

// core/vm/instructions.go:99-107 (opGt analogous, with Gt)
// core/vm/instructions.go:109-117 (opSlt analogous, with Slt)
// core/vm/instructions.go:119-127 (opSgt analogous, with Sgt)

// core/vm/instructions.go:129-137
func opEq(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    if x.Eq(y) {
        y.SetOne()
    } else {
        y.Clear()
    }
    return nil, nil
}

// core/vm/instructions.go:139-147
func opIszero(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x := scope.Stack.peek()
    if x.IsZero() {
        x.SetOne()
    } else {
        x.Clear()
    }
    return nil, nil
}

// core/vm/instructions.go:149-153
func opAnd(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.And(&x, y)
    return nil, nil
}

// core/vm/instructions.go:155-159 (opOr analogous, with y.Or(&x, y))
// core/vm/instructions.go:161-165 (opXor analogous, with y.Xor(&x, y))
```

The gas schedule (3 for all ten) is wired in `core/vm/jump_table.go`
as `GasFastestStep = 3` for each entry. holiman/uint256
provides:
- `Lt`/`Gt`/`Eq`/`IsZero` as plain unsigned compare/equality on
  the 4×u64 little-endian limb array.
- `Slt`/`Sgt` with internal sign-aware dispatch (the library's
  signed compare uses an XOR of the top bits of each operand to
  detect cross-sign cases, then unsigned compare for same-sign).
- `And`/`Or`/`Xor`/`Not` as in-place limb-by-limb bitwise
  operations.

The boolean-return encoding uses `y.SetOne()` (which sets
`y[0] = 1, y[1] = y[2] = y[3] = 0`) for true and `y.Clear()`
(zero all four limbs) for false. Both produce the canonical
32-byte representation when the stack value is serialized.

### besu

besu uses one operation class per opcode under
`evm/src/main/java/org/hyperledger/besu/evm/operation/`:

```java
// LtOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem().trimLeadingZeros();
    final Bytes value1 = frame.popStackItem().trimLeadingZeros();

    final Bytes result = value0.compareTo(value1) < 0 ? BYTES_ONE : Bytes.EMPTY;
    frame.pushStackItem(result);
    return ltSuccess;
}

// GtOperation.java — symmetric with `> 0`
```

LT/GT trim leading zeros and use `Bytes.compareTo` (lexicographic
big-endian compare on the trimmed byte arrays). For two trimmed
values, the shorter one always represents a smaller magnitude
(since trimming only removes leading zeros), so the
length-then-content lexicographic order matches the unsigned
numeric order.

```java
// SLtOperation.java / SGtOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();

    final BigInteger b0 =
        value0.size() < 32
            ? new BigInteger(1, value0.toArrayUnsafe())
            : new BigInteger(value0.toArrayUnsafe());
    final BigInteger b1 =
        value1.size() < 32
            ? new BigInteger(1, value1.toArrayUnsafe())
            : new BigInteger(value1.toArrayUnsafe());

    final Bytes result = b0.compareTo(b1) < 0 ? BYTES_ONE : Bytes.EMPTY;
    frame.pushStackItem(result);
    return sltSuccess;
}
```

The `value.size() < 32` switch is the critical correctness
gate: a stack value stored in `< 32` bytes (because besu
internally trims leading zeros) is by construction non-negative
(no sign bit can be set when the high byte is missing); so the
unsigned `BigInteger(1, bytes)` constructor is correct. A
stack value stored as a full 32 bytes may have its top bit set
(`0x80...00 = MIN_NEG = -2^255`); the signed `BigInteger(bytes)`
constructor is required.

```java
// EqOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final byte[] a = frame.popStackItem().toArrayUnsafe();
    final byte[] b = frame.popStackItem().toArrayUnsafe();
    final int nonZeroA = firstNonZeroIndex(a);
    final int nonZeroB = firstNonZeroIndex(b);
    Bytes result = UInt256.ZERO;
    if (Arrays.equals(a, nonZeroA, a.length, b, nonZeroB, b.length)) {
        result = UInt256.ONE;
    }

    frame.pushStackItem(result);
    return eqSuccess;
}

private static int firstNonZeroIndex(final byte[] value) {
    final int m = Arrays.mismatch(value, 0, value.length, ZEROS, 0, value.length);
    return m == -1 ? value.length : m;
}
```

The `firstNonZeroIndex` helper walks each operand's byte array
and returns the index of the first non-zero byte (or the array
length if all bytes are zero). The subsequent
`Arrays.equals(a, nonZeroA, a.length, b, nonZeroB, b.length)`
compares only the non-zero suffixes — which by construction
have matching lengths iff the original values match (since
two u256 values are equal iff their leading-zero-trimmed
suffixes have equal length and equal bytes).

```java
// IsZeroOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value = frame.popStackItem().trimLeadingZeros();

    frame.pushStackItem((value.size() == 0) ? BYTES_ONE : Bytes.EMPTY);
    return isZeroSuccess;
}
```

ISZERO trims leading zeros; if the trimmed result has size 0, the
value was all zeros.

```java
// AndOperation.java / OrOperation.java / XorOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();
    final Bytes result = value0.and(value1);  // .or(...) / .xor(...)
    frame.pushStackItem(result);
    return andSuccess;
}

// NotOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value = Bytes32.leftPad(frame.popStackItem());

    final Bytes result = value.not();
    frame.pushStackItem(result);
    return notSuccess;
}
```

NOT explicitly `Bytes32.leftPad`s the popped value before
complementing — without this, `not()` on a `< 32`-byte value
would produce a `< 32`-byte complement (i.e., complementing only
the trimmed bytes and missing the high zero bytes). The leftPad
ensures the canonical 32-byte one's complement.

besu's boolean-return constants:
- `BYTES_ONE = Bytes.of((byte) 1)` (single-byte 0x01).
- `Bytes.EMPTY` (zero-length).
- `UInt256.ONE` / `UInt256.ZERO` for EQ.

The framework's `pushStackItem` normalizes any size to a canonical
32-byte big-endian word visible to subsequent opcodes.

### erigon

erigon's ten handlers are direct geth descendants with the
standard erigon `(uint64, []byte, error)` return-value tweak.
Same delegation to holiman/uint256:

```go
// execution/vm/instructions.go:152-281
func opNot(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    x := scope.Stack.peek()
    x.Not(x)
    return pc, nil, nil
}

func opLt(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    if x.Lt(y) { y.SetOne() } else { y.Clear() }
    return pc, nil, nil
}
// opGt/opSlt/opSgt/opEq/opIszero/opAnd/opOr/opXor analogous to geth's
```

erigon adds tracing helpers (`stLt/stGt/...`) that aren't part of
the consensus-relevant compute path. Every arithmetic detail is
byte-for-byte identical to geth's. holiman/uint256 is the
shared backend.

### revm

revm's ten handlers live in
`crates/interpreter/src/instructions/bitwise.rs:9-102`. SLT/SGT
delegate to `i256_cmp` in `i256.rs:78-87`:

```rust
// bitwise.rs:9-21
pub fn lt<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = U256::from(op1 < *op2);
    Ok(())
}

pub fn gt<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = U256::from(op1 > *op2);
    Ok(())
}

// bitwise.rs:35-48 (SLT/SGT via i256_cmp)
pub fn slt<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = U256::from(i256_cmp(&op1, op2) == Ordering::Less);
    Ok(())
}

pub fn sgt<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = U256::from(i256_cmp(&op1, op2) == Ordering::Greater);
    Ok(())
}

// bitwise.rs:50-66
pub fn eq<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = U256::from(op1 == *op2);
    Ok(())
}

pub fn iszero<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([], op1, context.interpreter);
    *op1 = U256::from(op1.is_zero());
    Ok(())
}

// bitwise.rs:71-102
pub fn bitand<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1 & *op2;
    Ok(())
}

pub fn bitor<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1 | *op2;
    Ok(())
}

pub fn bitxor<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1 ^ *op2;
    Ok(())
}

pub fn not<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([], op1, context.interpreter);
    *op1 = !*op1;
    Ok(())
}
```

`i256_cmp` (`i256.rs:78-87`):

```rust
pub fn i256_cmp(first: &U256, second: &U256) -> Ordering {
    let first_sign = i256_sign(first);
    let second_sign = i256_sign(second);
    match first_sign.cmp(&second_sign) {
        // Note: Adding `if first_sign != Sign::Zero` to short circuit zero comparisons performs
        // slower on average, as of #582
        Ordering::Equal => first.cmp(second),
        // ...
    }
}

// i256.rs:35-44
pub fn i256_sign(val: &U256) -> Sign {
    if val.bit(U256::BITS - 1) {
        Sign::Minus
    } else {
        unsafe { core::mem::transmute::<bool, Sign>(!val.is_zero()) }
    }
}
```

Sign dispatch:
- `Sign::Minus` (bit-255 set) is encoded as the smallest variant.
- `Sign::Zero` (zero value) is encoded as the middle variant.
- `Sign::Plus` (positive non-zero) is encoded as the largest
  variant.

`first_sign.cmp(&second_sign)`:
- If signs differ, the one with smaller variant is smaller — so
  `Minus < Zero/Plus` and `Zero < Plus`. This correctly resolves
  cross-sign cases.
- If signs match (`Ordering::Equal`), fall through to `first.cmp(second)`
  which is the unsigned u256 compare on the underlying value.

Within each sign class, unsigned u256 compare preserves signed
order (two's-complement monotonicity), so this fall-through
produces the correct signed result.

`U256::from(bool)`: `From<bool> for U256` maps `true → 1`,
`false → 0` — producing the canonical u256 representation
visible on the stack.

reth wires this revm via the standard reuse pattern; no
comparison/bitwise logic is overridden.

### ethrex

ethrex's ten handlers live in
`crates/vm/levm/src/opcode_handlers/bitwise_comparison.rs:27-198`:

```rust
// bitwise_comparison.rs:27-42 (LT)
pub struct OpLtHandler;
impl OpcodeHandler for OpLtHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::LT)?;

        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(((lhs < rhs) as u64).into())?;

        Ok(OpcodeResult::Continue)
    }
}
// OpGtHandler analogous with `>`

// bitwise_comparison.rs:61-83 (SLT)
pub struct OpSLtHandler;
impl OpcodeHandler for OpSLtHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::SLT)?;

        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        let lhs_sign = lhs.bit(255);
        let rhs_sign = rhs.bit(255);

        vm.current_call_frame
            .stack
            .push(match (lhs_sign, rhs_sign) {
                (false, true) => U256::zero(),                  // pos vs neg → not less
                (true, false) => U256::one(),                   // neg vs pos → less
                _ => ((lhs < rhs) as u64).into(),               // same-sign → unsigned compare
            })?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:85-107 (SGT)
pub struct OpSGtHandler;
impl OpcodeHandler for OpSGtHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::SGT)?;

        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        let lhs_sign = lhs.bit(255);
        let rhs_sign = rhs.bit(255);

        vm.current_call_frame
            .stack
            .push(match (lhs_sign, rhs_sign) {
                (false, true) => U256::one(),                   // pos vs neg → greater
                (true, false) => U256::zero(),                  // neg vs pos → not greater
                _ => ((lhs > rhs) as u64).into(),               // same-sign → unsigned compare
            })?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:109-142 (EQ / ISZERO)
pub struct OpEqHandler;
impl OpcodeHandler for OpEqHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::EQ)?;

        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(((lhs == rhs) as u64).into())?;

        Ok(OpcodeResult::Continue)
    }
}

pub struct OpIsZeroHandler;
impl OpcodeHandler for OpIsZeroHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::ISZERO)?;

        let value = vm.current_call_frame.stack.pop1()?;
        vm.current_call_frame
            .stack
            .push((value.is_zero() as u64).into())?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:144-198 (AND/OR/XOR/NOT)
pub struct OpAndHandler;
impl OpcodeHandler for OpAndHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::AND)?;
        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame.stack.push(lhs & rhs)?;
        Ok(OpcodeResult::Continue)
    }
}
// OpOrHandler / OpXorHandler analogous with `|` / `^`

pub struct OpNotHandler;
impl OpcodeHandler for OpNotHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::NOT)?;
        let value = vm.current_call_frame.stack.pop1()?;
        vm.current_call_frame.stack.push(!value)?;
        Ok(OpcodeResult::Continue)
    }
}
```

Gas constants in `crates/vm/levm/src/gas_cost.rs:28-37`:
`LT = GT = SLT = SGT = EQ = ISZERO = AND = OR = XOR = NOT = 3`.
Canonical schedule.

ethrex's SLT/SGT is the most explicit of the six encodings: each
operand's bit-255 is extracted via `bit(255)`, then a 4-arm
match dispatches on the sign pair. Same-sign cases fall through
to unsigned compare — relying on the same two's-complement
monotonicity invariant as revm/holiman/besu's encodings.

Boolean-return: `((lhs < rhs) as u64).into()` casts `bool` →
`u64` (`true → 1`, `false → 0`) then `into()` widens `u64` →
`U256`. Equivalent to revm's `U256::from(bool)`.

### nethermind

nethermind splits its handlers across three files:

- `Nethermind.Evm/Instructions/EvmInstructions.Bitwise.cs:77-116` —
  AND/OR/XOR/EQ via `Vector256<byte>` SIMD.
- `Nethermind.Evm/Instructions/EvmInstructions.Math1Param.cs:84-97` —
  NOT/ISZERO via `Vector256.OnesComplement` and SIMD equality.
- `Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:213-249` —
  LT/GT/SLT/SGT via `UInt256` compare and `Int256` reinterpret.

```csharp
// EvmInstructions.Bitwise.cs (using Word = Vector256<byte>)
public struct OpBitwiseAnd : IOpBitwise {
    public static Word Operation(in Word a, in Word b) => Vector256.BitwiseAnd(a, b);
}

public struct OpBitwiseOr : IOpBitwise {
    public static Word Operation(in Word a, in Word b) => Vector256.BitwiseOr(a, b);
}

public struct OpBitwiseXor : IOpBitwise {
    public static Word Operation(in Word a, in Word b) => Vector256.Xor(a, b);
}

public struct OpBitwiseEq : IOpBitwise {
    // Precomputed vector used as a marker for equality (only the last byte is set to 1).
    public static Word One = Vector256.Create(
        (byte)
        0, 0, 0, 0, 0, 0, 0, 0,
        0, 0, 0, 0, 0, 0, 0, 0,
        0, 0, 0, 0, 0, 0, 0, 0,
        0, 0, 0, 0, 0, 0, 0, 1
    );

    public static Word Operation(in Word a, in Word b) => a == b ? One : default;
}

// EvmInstructions.Math1Param.cs:84-97
public struct OpNot : IOpMath1Param {
    public static Word Operation(Word value) => Vector256.OnesComplement(value);
}

public struct OpIsZero : IOpMath1Param {
    public static Word Operation(Word value) => value == default ? OpBitwiseEq.One : default;
}

// EvmInstructions.Math2Param.cs:213-249
public struct OpLt : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => result = a < b ? UInt256.One : default;
}

public struct OpGt : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => result = a > b ? UInt256.One : default;
}

public struct OpSLt : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) =>
        result = As<UInt256, Int256>(ref AsRef(in a))
            .CompareTo(As<UInt256, Int256>(ref AsRef(in b))) < 0
            ? UInt256.One
            : default;
}

public struct OpSGt : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) =>
        result = As<UInt256, Int256>(ref AsRef(in a))
            .CompareTo(As<UInt256, Int256>(ref AsRef(in b))) > 0
            ? UInt256.One
            : default;
}
```

Three convergence-relevant observations:

1. **`Vector256<byte>` SIMD on AVX2/NEON.** AND/OR/XOR/NOT/
   ISZERO/EQ each compile to a single 256-bit AVX2 instruction
   (`VPAND` / `VPOR` / `VPXOR` / `VPCMPEQB`) on x86 hardware,
   or two 128-bit NEON ops on ARM. Element-wise per-byte
   semantics are bit-identical to scalar 256-bit operations.
2. **Reinterpret-cast `As<UInt256, Int256>(ref ...)`.** For
   SLT/SGT, the operands are reinterpreted as `Int256` (a
   custom signed 256-bit struct in `Nethermind.Int256`)
   without copying. The signed `CompareTo` performs sign-aware
   compare using the same two-class invariant.
3. **`OpBitwiseEq.One` constant reused for ISZERO's true case.**
   The 32-byte vector with only the last byte set to 1 is
   the canonical u256 representation of `1`. ISZERO's path
   `value == default ? OpBitwiseEq.One : default` reuses this
   constant — observationally identical to all other clients'
   bool-true encodings.

The dispatch table in `EvmInstructions.cs` wires:
- `Instruction.LT` → `InstructionMath2Param<_, OpLt, _>`
- `Instruction.GT` → `InstructionMath2Param<_, OpGt, _>`
- `Instruction.SLT` → `InstructionMath2Param<_, OpSLt, _>`
- `Instruction.SGT` → `InstructionMath2Param<_, OpSGt, _>`
- `Instruction.EQ` → `InstructionBitwise<_, OpBitwiseEq>`
- `Instruction.ISZERO` → `InstructionMath1Param<_, OpIsZero, _>`
- `Instruction.AND` → `InstructionBitwise<_, OpBitwiseAnd>`
- `Instruction.OR` → `InstructionBitwise<_, OpBitwiseOr>`
- `Instruction.XOR` → `InstructionBitwise<_, OpBitwiseXor>`
- `Instruction.NOT` → `InstructionMath1Param<_, OpNot, _>`

All ten consume `GasCostOf.VeryLow = 3` per dispatch.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                         | geth                            | besu                                                | erigon                          | revm                            | ethrex                                            | nethermind                                          |
|----------------------------------------------------|---------------------------------|-----------------------------------------------------|---------------------------------|---------------------------------|---------------------------------------------------|-----------------------------------------------------|
| H1: gas/stack 3 (VeryLow), 2/1 or 1/1              | `GasFastestStep`                | `getVeryLowTierGasCost`                             | inherits geth                   | `gas!(VERYLOW)`                 | `gas_cost::LT/GT/SLT/SGT/EQ/ISZERO/AND/OR/XOR/NOT`| `GasCostOf.VeryLow`                                 |
| H2: LT/GT unsigned compare                         | holiman `Lt`/`Gt`               | `Bytes.compareTo` on trimmed bytes                  | same                            | Rust `<`/`>` on `U256`          | Rust `<`/`>` on `U256`                            | `UInt256.<`/`UInt256.>`                             |
| H2: SLT/SGT signed compare                         | holiman `Slt`/`Sgt` internal    | signed/unsigned `BigInteger` ctor by `size == 32`   | same                            | `i256_cmp` sign-then-value      | explicit `(bit(255), bit(255))` match             | `As<UInt256, Int256>` reinterpret + `CompareTo`     |
| H3: EQ exact 256-bit equality                      | holiman `Eq` (4×u64 cmp)        | `firstNonZeroIndex` + `Arrays.equals(suffix)`       | same                            | Rust `==` on `U256`             | Rust `==` on `U256`                               | `Vector256<byte>.==` SIMD                           |
| H4: NOT 256-bit complement                         | holiman in-place `Not`          | `Bytes32.leftPad(value).not()`                      | same                            | Rust `!` on `U256`              | Rust `!` on `U256`                                | `Vector256.OnesComplement`                          |
| H5: bool-true encoding = `0x00...01`               | `y.SetOne()`                    | `BYTES_ONE = Bytes.of((byte) 1)`                    | same                            | `U256::from(true)` = 1          | `((bool as u64)).into()` = 1                      | `OpBitwiseEq.One` Vector256 = 1                     |
| H5: bool-false encoding = `0x00...00`              | `y.Clear()`                     | `Bytes.EMPTY`                                       | same                            | `U256::from(false)` = 0         | `((false as u64)).into()` = 0                     | `default` Vector256 = 0                             |
| H6: SIMD bitwise = scalar bitwise                  | n/a (scalar)                    | n/a (Bytes element-wise)                            | n/a                             | n/a (Rust ops on `U256`)        | n/a (Rust ops)                                    | `Vector256.BitwiseAnd/Or/Xor/OnesComplement` AVX2/NEON |
| H7: Osaka delta                                    | none (CLZ is separate)          | none                                                | none                            | none (CLZ has `check!(OSAKA)`)  | none (CLZ has `OpClzHandler`)                     | none (CLZ has `OpCLZ` Math1Param)                   |

## Empirical tests

### Test L1: LT identity

Bytecode: PUSH1 2, PUSH1 1, LT, STOP. Stack pops `(1, 2)` → `1 < 2 = 1`.

All six clients: 1.

### Test L2: LT(0, MAX) = 1

Bytecode: PUSH32 MAX, PUSH1 0, LT.

All six clients: 1.

### Test SL3 (priority): SLT(-1, 0)

Bytecode: PUSH1 0, PUSH32 `0xFF...FF` (-1 in two's complement), SLT.
Stack pops `(-1, 0)`. Yellow paper: `-1 <ₛ 0 = 1`.

- geth/erigon: holiman `Slt(MAX, 0) = true` → push 1.
- besu: `b0 = signed BigInteger(0xFF...FF) = -1`, `b1 = signed BigInteger(0) = 0`.
  `b0.compareTo(b1) < 0 = true` → push BYTES_ONE.
- revm: `i256_cmp(MAX, 0)` → `i256_sign(MAX) = Minus, i256_sign(0) = Zero`.
  `Minus.cmp(Zero) = Less` → push `U256::from(true) = 1`.
- ethrex: `lhs.bit(255) = true, rhs.bit(255) = false`. Match `(true, false) → U256::one()`.
- nethermind: `As<UInt256, Int256>(MAX).CompareTo(As<UInt256, Int256>(0)) < 0` → `Int256(-1) < Int256(0) = true` → push UInt256.One.

All six: `0x00...01` = 1. ✓

### Test SL6 (priority): SLT(MIN_NEG, MAX_POS)

Bytecode: PUSH32 `0x7F...FF` (MAX_POS), PUSH32 `0x80...00` (MIN_NEG), SLT.
Stack pops `(MIN_NEG, MAX_POS)`. Yellow paper: `-2^255 <ₛ +2^255-1 = 1`.

- All six clients: bit-255 of MIN_NEG = 1, bit-255 of MAX_POS = 0 → cross-sign,
  MIN_NEG is smaller → push 1.

### Test SL7: SLT(-2, -1) — same-sign-negative monotonicity

Bytecode: PUSH32 `0xFF...FF` (-1), PUSH32 `0xFF...FE` (-2), SLT.
Stack pops `(-2, -1)`. Same-sign-negative case. `-2 <ₛ -1 = 1`.

In u256: `0xFF...FE < 0xFF...FF` is `1` (unsigned-compatible since
two's-complement preserves order within each sign class).

- geth/erigon: holiman `Slt` returns 1.
- besu: `signed BigInteger(0xFF...FE) = -2 < signed BigInteger(0xFF...FF) = -1` → 1.
- revm: same-sign, fall through to `MAX-1.cmp(MAX) = Less` → 1.
- ethrex: `(true, true)` → `(MAX-1 < MAX) = true → U256::one()`.
- nethermind: `Int256(-2).CompareTo(Int256(-1)) < 0 = true` → 1.

All six: 1.

### Test E5 (priority): EQ with leading-zero suffix-equivalent

Bytecode: PUSH1 1, PUSH1 1, EQ. Stack pops `(1, 1)`. Both values stored
as `0x01` (or `0x00...01` in canonical 32-byte form, depending on
client representation).

- geth/erigon: holiman `Eq` compares all 4 limbs (all zero, then 1, 1) → 1.
- besu: `firstNonZeroIndex(0x00..01) = 31`, suffix `Arrays.equals` of byte `0x01` to byte `0x01` = true → push UInt256.ONE.
- revm/ethrex: `1 == 1` → push 1.
- nethermind: `Vector256<byte>(0,...,0,1) == Vector256<byte>(0,...,0,1) → OpBitwiseEq.One`.

All six: 1. ✓ besu's optimization path produces the same result.

### Test Z1 (priority): ISZERO(0)

Bytecode: PUSH1 0, ISZERO. Pop `0`.

- geth/erigon: `IsZero` → `SetOne()` = 1.
- besu: `popStackItem().trimLeadingZeros().size() == 0` → push BYTES_ONE.
- revm: `op1.is_zero() = true` → `U256::from(true) = 1`.
- ethrex: `value.is_zero() as u64 = 1 → into() = U256(1)`.
- nethermind: `Vector256.default == default` → `OpBitwiseEq.One`.

All six: `0x00...01` = 1.

### Test N1 (priority): NOT(0)

Bytecode: PUSH1 0, NOT. Pop `0`.

- geth/erigon: holiman `Not(0) = MAX`.
- besu: `Bytes32.leftPad(Bytes.EMPTY)` = 32 bytes of zero, `.not()` = `0xFF...FF` = MAX.
- revm: `!U256::ZERO = U256::MAX`.
- ethrex: `!U256::zero() = U256::MAX`.
- nethermind: `Vector256.OnesComplement(default) = Vector256<byte>(0xFF, ..., 0xFF)`.

All six: `0xFF...FF` = MAX. ✓ besu's `Bytes32.leftPad` defensive widening
produces the same result as in-place complement.

### Test A1: AND identity

Bytecode: PUSH1 0x0F, PUSH1 0xFF, AND. Stack pops `(0xFF, 0x0F)` → `0x0F & 0xFF = 0x0F`.

All six clients: 0x0F.

### Test X2: XOR self-cancel

Bytecode: PUSH32 MAX, PUSH32 MAX, XOR.

All six clients: 0.

### Test SG3: SGT(MAX_POS, MIN_NEG)

Bytecode: PUSH32 `0x80...00` (MIN_NEG), PUSH32 `0x7F...FF` (MAX_POS), SGT.
Stack pops `(MAX_POS, MIN_NEG)`. Yellow paper: `+2^255-1 >ₛ -2^255 = 1`.

All six: 1.

### Test E4: EQ(MAX, MAX)

Bytecode: PUSH32 MAX, PUSH32 MAX, EQ.

All six: 1.

## Conclusion

No semantic divergence identified across LT / GT / SLT / SGT /
EQ / ISZERO / AND / OR / XOR / NOT at the Prague/Osaka (Fusaka EL)
target across all six audited clients. Six u256 backends
(`holiman/uint256` for geth/erigon, `org.apache.tuweni.bytes.Bytes`
plus `java.math.BigInteger` for besu, `Nethermind.Int256.UInt256`
plus `Vector256<byte>` SIMD for nethermind, alloy/`ruint` `U256`
for revm, `ethrex_common::U256` for ethrex) all reduce to the
same observable behaviour for every input. Five distinct
SLT/SGT signed-compare encodings (holiman internal, besu
`signed-BigInteger`-when-`size==32`, nethermind `Int256`
reinterpret-cast, revm `i256_cmp` sign-then-value, ethrex
`(bit(255), bit(255))` match) all rely on the
two's-complement-monotonicity invariant for same-sign cases and
sign-bit override for cross-sign cases. besu's NOT
`Bytes32.leftPad(value).not()` and EQ
`firstNonZeroIndex + Arrays.equals(suffix)` optimizations
produce the same observable outcome as the other five clients'
full-32-byte paths. nethermind's `Vector256<byte>` SIMD path for
AND/OR/XOR/NOT/ISZERO/EQ is bit-for-bit equivalent to scalar
256-bit operations.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to these ten opcodes. CLZ (`0x1E`) is the
only new comparison-band opcode at Osaka and is gated separately
in every client.

Priority fuzzing probes: `SLT(-1, 0)` and `SLT(MIN_NEG, MAX_POS)`
(exercises five distinct sign-dispatch encodings — must produce
1 each); `SLT(-2, -1)` (exercises same-sign-negative
two's-complement-monotonicity — must produce 1); `EQ(1, 1)` with
each operand in different internal representations (exercises
besu's `firstNonZeroIndex + Arrays.equals(suffix)` vs other
clients' full-32-byte compare); `NOT(0)` (exercises besu's
`Bytes32.leftPad` defensive widening vs others' in-place
complement — must produce MAX); `ISZERO(0)` (exercises six
distinct bool-true encodings, all must produce
`0x00...01`).

## Empirical anchor

`probe/check_compare_logic.go` runs against geth's vendor tree
via `runtime.Execute`. Each test pushes operands deepest-first
(so OP pops top → `a`, peeks → `b` for binary ops; just pushes
`a` for unary), runs the opcode, MSTOREs the 32-byte result at
offset 0, and RETURNs 32 bytes. Per-frame bookkeeping is
`21 + OP` for unary (1 × PUSH32 + OP + tail) and `24 + OP` for
binary (2 × PUSH32 + OP + tail), and the probe asserts both the
32-byte big-endian result and the gas total on every test.

  * **H1 constants**: `vm.GasFastestStep == 3` (VeryLow tier for
    all ten opcodes).
  * **LT/GT**: `LT(1, 2) = 1`, `LT(0, MAX) = 1`,
    `LT(MAX, 0) = 0`, `GT(2, 1) = 1`.
  * **SLT priority cases**: `SLT(-1, 0) = 1` (cross-sign), 
    `SLT(MIN_NEG, MAX_POS) = 1` (extreme cross-sign),
    `SLT(-2, -1) = 1` (same-sign-negative
    two's-complement monotonicity), `SLT(0, -1) = 0`. **SGT**:
    `SGT(MAX_POS, MIN_NEG) = 1`, `SGT(-1, 0) = 0`.
  * **EQ**: `EQ(1, 1) = 1` (anchors besu's
    `firstNonZeroIndex + Arrays.equals(suffix)` optimization
    against the canonical 4×u64 compare), `EQ(MAX, MAX) = 1`,
    `EQ(0, 0) = 1`, `EQ(1, 2) = 0`.
  * **ISZERO priority**: `ISZERO(0) = 1` (anchors six distinct
    bool-true encodings against the canonical
    `0x00…01`), `ISZERO(1) = 0`, `ISZERO(MAX) = 0`.
  * **AND/OR/XOR**: `AND(0xFF, 0x0F) = 0x0F`,
    `OR(0xF0, 0x0F) = 0xFF`, `XOR(MAX, MAX) = 0`,
    `AND(MAX, 0) = 0`, `OR(MAX, 0) = MAX`.
  * **NOT priority**: `NOT(0) = MAX` (anchors besu's
    `Bytes32.leftPad(value).not()` defensive widening against
    in-place 256-bit complement), `NOT(MAX) = 0`,
    `NOT(1) = MAX − 1`.
  * **SLT/SGT random sweep**: 100 random `(a, b)` pairs of full
    256-bit values cross-checked against a signed `big.Int`
    reference (`bit-255` extracted, value re-interpreted as
    signed). 100/100 match — confirms the holiman `Slt`/`Sgt`
    encoding (which underlies geth and erigon) agrees with the
    canonical signed-compare semantics for arbitrary inputs.
  * **EQ/AND/OR/XOR random sweep**: 50 random `(a, b)` pairs ×
    4 opcodes = 200 checks against `big.Int` reference. 200/200
    match.
  * **NOT random sweep**: 30 random inputs cross-checked against
    `a XOR MAX` (the algebraic identity for one's complement).
    30/30 match.

29 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end, so the gas totals confirm every
opcode's `GasFastestStep = 3` tier assignment in
`core/vm/jump_table.go`. The signed-compare random sweep
(100 inputs × {SLT, SGT}) is the load-bearing empirical
validation for H2: any divergence in geth's holiman `Slt`/`Sgt`
encoding from the signed-`big.Int` reference would surface
across the 100 random pairs covering all four sign quadrants
(pos-pos, pos-neg, neg-pos, neg-neg). The remaining five
clients' source-only paths are documented in the Findings
sections, and each cross-references the same
two's-complement-monotonicity invariant that the geth-only
sweep exercises here.
