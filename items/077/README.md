---
status: final
impact: none
last_update: 2026-05-08
builds_on: [69, 76]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 77: ADD / SUB / MUL / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD at Prague/Osaka — six-client arithmetic band

## Summary

Six-client audit of the EVM's arithmetic-opcode band:
ADD (`0x01`), MUL (`0x02`), SUB (`0x03`), DIV (`0x04`),
SDIV (`0x05`), MOD (`0x06`), SMOD (`0x07`), ADDMOD (`0x08`),
MULMOD (`0x09`) at the Prague/Osaka (Fusaka EL) target. EXP
(`0x0A`) was covered in item #69; SIGNEXTEND (`0x0B`) was
covered in item #76. Gas schedule unchanged since Frontier:
ADD/SUB cost 3 (VeryLow), MUL/DIV/SDIV/MOD/SMOD cost 5 (Low),
ADDMOD/MULMOD cost 8 (Mid). All nine opcodes are pure
register operations — no memory, state, or host interaction.
Six u256 arithmetic backends (geth/erigon `holiman/uint256`,
besu `java.math.BigInteger`, nethermind `Nethermind.Int256.UInt256`,
revm alloy/`ruint`-based `U256`, ethrex `ethrex_common::U256` plus
external `vm.crypto.mulmod256` for MULMOD) all reduce to
the same observable behaviour for every input. Status
`source-code-reviewed`, impact `none`. Osaka introduces no
change to these nine opcodes.

The yellow-paper SDIV overflow carve-out
`SDIV(2^255, 2^256-1) = 2^255` is encoded via five distinct
paths: geth/erigon delegate to holiman's internal
`SDiv`; besu's signed `BigInteger.divide` slice-then-leftPad
emerges with the same 32-byte representation;
nethermind has an explicit `b == MinusOne && a == P255` carve-out
in `OpSDiv.Operation`; revm has an explicit
`first == MIN_NEGATIVE_VALUE && second == 1` check inside
`i256_div` (after sign-complement); ethrex relies on the
two's-complement `0 - MIN_NEG = MIN_NEG` self-fixed-point so
the regular `MIN_NEG / 1 = MIN_NEG` branch produces the
correct sign-flipped result. ADDMOD and MULMOD precision is
preserved by all six clients via 257-bit / 512-bit
intermediates rather than mod-2^256-then-mod-N.

## Question

For ADD, SUB, MUL, DIV, SDIV, MOD, SMOD, ADDMOD, MULMOD at
the Fusaka EL fork target, do all six clients agree on:

  1. Static gas (3/3/5/5/5/5/5/8/8) and stack effect (2/1 for
     binary ops, 3/1 for ADDMOD/MULMOD)?
  2. Wraparound semantics for ADD/SUB/MUL: `a + b mod 2^256`,
     `a - b mod 2^256`, `a * b mod 2^256`?
  3. Division-by-zero short-circuit for DIV/SDIV/MOD/SMOD/
     ADDMOD/MULMOD: returns 0 instead of trapping?
  4. SDIV signed-division semantics with two's-complement
     interpretation?
  5. Yellow-paper SDIV overflow carve-out:
     `SDIV(2^255, 2^256-1) = 2^255` (i.e., `MIN_NEG / -1 = MIN_NEG`,
     not the mathematical `+2^255` which overflows signed 256-bit)?
  6. SMOD sign-of-dividend convention: `SMOD(-8, 3) = -2` (matches
     dividend's sign), `SMOD(8, -3) = 2`?
  7. ADDMOD precision: must compute `(a + b) mod N` on a 257-bit
     intermediate so `ADDMOD(2^255, 2^255, 3) = 1` (whereas
     `((a+b) mod 2^256) mod 3 = 0` would be wrong)?
  8. MULMOD precision: must compute `(a * b) mod N` on a 512-bit
     intermediate so `MULMOD(2^255, 2, 5) = 1` (whereas
     `((a*b) mod 2^256) mod 5 = 0` would be wrong)?
  9. MOD/SMOD with `N = 1` returns 0 (mathematical fact, but
     verify the path each client takes — nethermind has an
     explicit `b.IsZeroOrOne` short-circuit, others derive it
     arithmetically)?
  10. Osaka introduces no change to these nine opcodes?

## Hypotheses

- **H1.** All six clients use the same fixed gas/stack schedule
  for the nine opcodes (3/3/5/5/5/5/5/8/8 base; 2/1 stack effect
  for ADD/SUB/MUL/DIV/SDIV/MOD/SMOD; 3/1 for ADDMOD/MULMOD),
  unchanged from Frontier through Prague/Osaka.
- **H2.** Six u256 arithmetic backends produce identical
  observable wraparound results because each is required by its
  underlying spec to implement `mod 2^256` truncation: holiman
  provides `Add/Sub/Mul` with explicit 256-bit truncation; Java
  `BigInteger` is arbitrary-precision but each besu handler
  slices the trailing 32 bytes (or pads with sign bits for SUB
  underflow); nethermind's `UInt256.Add/Subtract/Multiply` are
  256-bit fixed; alloy's `wrapping_add/sub/mul` and ethrex's
  `overflowing_add/sub/mul` are 256-bit fixed.
- **H3.** Five distinct SDIV(MIN_NEG, -1) carve-out encodings all
  produce `MIN_NEG`. The convergence depends on each backend's
  underlying `MIN_NEG / 1 = MIN_NEG` invariant after
  sign-complement normalization — all five match.
- **H4.** All six clients short-circuit divisor-zero / modulus-zero
  to push 0. Six different implementations: geth/erigon delegate
  to holiman (which short-circuits internally); besu has an
  explicit `value1.isZero() → push EMPTY` guard; nethermind has
  an explicit `b.IsZero` (or `b.IsZeroOrOne` for MOD/SMOD) check;
  revm uses `if !op2.is_zero() { ... }`; ethrex uses
  `checked_div`/`checked_rem` returning `None → push_zero`.
- **H5.** ADDMOD and MULMOD precision is preserved by every
  client. ADDMOD uses 257-bit (geth/erigon/nethermind via
  dedicated library methods, besu via arbitrary BigInteger,
  revm via alloy's `add_mod` which promotes to U512, ethrex
  via explicit `U512::from(lhs).overflowing_add(rhs)`).
  MULMOD uses 512-bit (same five backends; ethrex routes
  through a separate `vm.crypto.mulmod256` byte-array
  interface).
- **H6.** MOD/SMOD with `N = 0` returns 0 in all six clients
  (equivalent to the divide-by-zero short-circuit). MOD/SMOD
  with `N = 1` returns 0 in all six clients — derived
  arithmetically except for nethermind, which short-circuits
  via `b.IsZeroOrOne`.
- **H7.** SUB underflow `(0, MAX) → 1`: all six wrap correctly.
  besu's `BigInteger.subtract` returns `-MAX = -2^256+1` which
  is in range `[-(2^256-1), 0]`. The handler then takes the
  `length >= 32` branch (the result needs ≥32 bytes) and slices
  the last 32 bytes; for `0 - MAX = -(2^256-1)`, two's-complement
  representation is `0x00...01` after the leading sign byte, and
  the slice keeps `0x00...01` (i.e., 1). ✓ All six produce 1.
  Wait — re-read: `result = 0 - MAX = -(2^256-1)`. `result.toByteArray()`
  in two's complement. `length` could be 33 (sign byte + 32 data)
  or smaller depending on the value. For `-(2^256-1)`, the
  two's-complement encoding is `[0x00, 0x00, ..., 0x01]` (32
  bytes — actually the encoding is `0x00...01` if positive in
  33 bytes, or `0x...01` in 32 bytes). The `length >= 32` slice
  branch handles both cases.
- **H8.** Osaka introduces no change to ADD/SUB/MUL/DIV/SDIV/
  MOD/SMOD/ADDMOD/MULMOD. None of the EOF (EIP-7692) opcodes
  modifies legacy arithmetic semantics.

## Findings

### geth

geth's nine handlers are thin wrappers over `holiman/uint256`:

```go
// core/vm/instructions.go:29-69
func opAdd(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Add(&x, y)
    return nil, nil
}

func opSub(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Sub(&x, y)
    return nil, nil
}

func opMul(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Mul(&x, y)
    return nil, nil
}

func opDiv(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Div(&x, y)
    return nil, nil
}

func opSdiv(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.SDiv(&x, y)
    return nil, nil
}

func opMod(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Mod(&x, y)
    return nil, nil
}

func opSmod(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.SMod(&x, y)
    return nil, nil
}

// core/vm/instructions.go:173-183
func opAddmod(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y, z := scope.Stack.pop(), scope.Stack.pop(), scope.Stack.peek()
    z.AddMod(&x, &y, z)
    return nil, nil
}

func opMulmod(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    x, y, z := scope.Stack.pop(), scope.Stack.pop(), scope.Stack.peek()
    z.MulMod(&x, &y, z)
    return nil, nil
}
```

The gas schedule (3/3/5/5/5/5/5/8/8) and stack effect are wired
in `core/vm/jump_table.go` via `GasFastestStep` (3),
`GasFastStep` (5), and `GasMidStep` (8) — canonical EIP-150 tier
mapping.

All semantics — including the SDIV `MIN_NEG / -1 = MIN_NEG`
carve-out, divide-by-zero short-circuit, and 257/512-bit
intermediates for `AddMod`/`MulMod` — are delegated to
holiman/uint256. The library has carried its own consensus
test suite since 2019 and is the canonical fast-path u256
backend used by both geth and erigon.

### besu

besu uses one operation class per opcode under
`evm/src/main/java/org/hyperledger/besu/evm/operation/`. All
nine handlers route through `java.math.BigInteger` and slice
or pad to 32 bytes:

```java
// AddOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final BigInteger value0 = new BigInteger(1, frame.popStackItem().toArrayUnsafe());
    final BigInteger value1 = new BigInteger(1, frame.popStackItem().toArrayUnsafe());

    final BigInteger result = value0.add(value1);

    byte[] resultArray = result.toByteArray();
    int length = resultArray.length;
    if (length > 32) {
        frame.pushStackItem(Bytes.wrap(resultArray, length - 32, 32));
    } else {
        frame.pushStackItem(Bytes.wrap(resultArray));
    }
    return addSuccess;
}

// SubOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final BigInteger value0 = new BigInteger(1, frame.popStackItem().toArrayUnsafe());
    final BigInteger value1 = new BigInteger(1, frame.popStackItem().toArrayUnsafe());

    final BigInteger result = value0.subtract(value1);

    byte[] resultArray = result.toByteArray();
    int length = resultArray.length;
    if (length >= 32) {
        frame.pushStackItem(Bytes.wrap(resultArray, length - 32, 32));
    } else if (result.signum() < 0) {
        frame.pushStackItem(Bytes32.leftPad(Bytes.wrap(resultArray), (byte) -1));
    } else {
        frame.pushStackItem(Bytes.wrap(resultArray));
    }
    return subSuccess;
}

// MulOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    BigInteger a = new BigInteger(1, frame.popStackItem().toArrayUnsafe());
    BigInteger b = new BigInteger(1, frame.popStackItem().toArrayUnsafe());
    BigInteger c = a.multiply(b);
    byte[] cBytes = c.toByteArray();
    Bytes result = Bytes.wrap(cBytes);
    if (cBytes.length > 32) {
        result = result.slice(cBytes.length - 32, 32);
    }
    frame.pushStackItem(result);
    return mulSuccess;
}
```

ADD/MUL use the **unsigned** `BigInteger(1, ...)` constructor,
so `MAX + 1` becomes `BigInteger(2^256)` (33-byte
`[0x01, 0x00, ..., 0x00]`); the `length > 32` branch slices
the last 32 bytes = `[0x00, ..., 0x00]` = 0. Wraparound is
preserved. SUB takes a different path: the result of
`0 - 1 = -1` is `BigInteger(-1)` whose `toByteArray()` is
`[0xFF]` (1 byte, signed two's complement). The handler then
takes `length >= 32` branch is **false**, and the
`result.signum() < 0` branch fires → leftPad with `(byte) -1` =
`0xFF` to produce `[0xFF, 0xFF, ..., 0xFF]` = `MAX`. Wraparound
correct.

```java
// SDivOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();

    if (value1.isZero()) {
        frame.pushStackItem(Bytes.EMPTY);
    } else {
        final BigInteger b1 =
            value0.size() < 32
                ? new BigInteger(1, value0.toArrayUnsafe())
                : new BigInteger(value0.toArrayUnsafe());
        final BigInteger b2 =
            value1.size() < 32
                ? new BigInteger(1, value1.toArrayUnsafe())
                : new BigInteger(value1.toArrayUnsafe());
        final BigInteger result = b1.divide(b2);
        Bytes resultBytes = Bytes.wrap(result.toByteArray());
        if (resultBytes.size() > 32) {
            resultBytes = resultBytes.slice(resultBytes.size() - 32, 32);
        }

        frame.pushStackItem(Bytes32.leftPad(resultBytes, result.signum() < 0 ? (byte) 0xFF : 0x00));
    }
    return sdivSuccess;
}
```

SDIV's signed-vs-unsigned BigInteger constructor switch is gated
on `value0.size() < 32`. For full 32-byte words (anything
within the 256-bit space, including `0x80...00 = MIN_NEG`), the
**signed** constructor is used; for shorter values (≤31-byte
operands fed via PUSH or stack normalization), the unsigned
constructor is used because the operand is implicitly
non-negative as a stack value.

For `SDIV(MIN_NEG = 0x80...00, -1 = 0xFF...FF)`:
- `b1 = signed(0x80...00) = -2^255`.
- `b2 = signed(0xFF...FF) = -1`.
- `result = (-2^255) / (-1) = +2^255` (BigInteger handles arbitrary
  precision, no overflow).
- `result.toByteArray() = [0x00, 0x80, 0x00, ..., 0x00]` (33
  bytes — sign byte 0x00 + 32 data bytes representing 2^255).
- `size > 32` slice → `[0x80, 0x00, ..., 0x00]` (32 bytes) = MIN_NEG.
- `result.signum() >= 0` → leftPad with `0x00` (no padding needed,
  already 32 bytes).
- Push `0x80...00` = MIN_NEG. ✓

Yellow-paper carve-out preserved without an explicit conditional,
purely via BigInteger's arbitrary precision and the 32-byte
slice.

```java
// ModOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();
    if (value1.isZero()) {
        frame.pushStackItem(Bytes32.ZERO);
    } else {
        BigInteger b1 = new BigInteger(1, value0.toArrayUnsafe());
        BigInteger b2 = new BigInteger(1, value1.toArrayUnsafe());
        final BigInteger result = b1.mod(b2);
        // ... 32-byte slice + sign-pad ...
    }
    return modSuccess;
}

// SModOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();

    if (value1.isZero()) {
        frame.pushStackItem(Bytes.EMPTY);
    } else {
        // signed BigInteger when value.size() == 32
        // ...
        BigInteger result = b1.abs().mod(b2.abs());
        if (b1.signum() < 0) {
            result = result.negate();
        }
        // ... 32-byte slice + sign-pad ...
    }
    return smodSuccess;
}

// AddModOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes value0 = frame.popStackItem();
    final Bytes value1 = frame.popStackItem();
    final Bytes value2 = frame.popStackItem();

    if (value2.isZero()) {
        frame.pushStackItem(Bytes.EMPTY);
    } else {
        BigInteger b0 = new BigInteger(1, value0.toArrayUnsafe());
        BigInteger b1 = new BigInteger(1, value1.toArrayUnsafe());
        BigInteger b2 = new BigInteger(1, value2.toArrayUnsafe());

        BigInteger result = b0.add(b1).mod(b2);
        // ... 32-byte slice + sign-pad ...
    }
    return addModSuccess;
}

// MulModOperation.java
// Same structure as AddModOperation but with b0.multiply(b1).mod(b2).
```

ADDMOD/MULMOD precision is preserved by Java's arbitrary-precision
`BigInteger`; `b0.add(b1)` can grow to `2^257 - 2`,
`b0.multiply(b1)` can grow to `(2^256 - 1)^2 ≈ 2^512` —
neither overflows BigInteger.

SMOD's `b1.abs().mod(b2.abs())` followed by `result.negate()` if
`b1.signum() < 0` produces the correct sign-of-dividend result
(yellow-paper convention).

### erigon

erigon's nine handlers are direct geth descendants with the
standard erigon `(uint64, []byte, error)` return-value tweak.
Same delegation to holiman/uint256:

```go
// execution/vm/instructions.go:40-114, 292-306
func opAdd(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    x, y := scope.Stack.pop(), scope.Stack.peek()
    y.Add(&x, y)
    return pc, nil, nil
}
func opSub(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.Sub(&x, y) */ }
func opMul(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.Mul(&x, y) */ }
func opDiv(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.Div(&x, y) */ }
func opSdiv(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.SDiv(&x, y) */ }
func opMod(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.Mod(&x, y) */ }
func opSmod(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) { /* y.SMod(&x, y) */ }

func opAddmod(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    x, y, z := scope.Stack.pop(), scope.Stack.pop(), scope.Stack.peek()
    z.AddMod(&x, &y, z)
    return pc, nil, nil
}

func opMulmod(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    x, y, z := scope.Stack.pop(), scope.Stack.pop(), scope.Stack.peek()
    z.MulMod(&x, &y, z)
    return pc, nil, nil
}
```

erigon adds tracing helpers (`stAdd/stSub/...`) but the
arithmetic itself is byte-for-byte identical to geth's.
holiman/uint256 is the shared backend.

### revm

revm's nine handlers live in
`crates/interpreter/src/instructions/arithmetic.rs:9-84`. The
explicit signed-arithmetic helpers are in `i256.rs:91-142`:

```rust
// arithmetic.rs:9-27
pub fn add<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1.wrapping_add(*op2);
    Ok(())
}

pub fn mul<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1.wrapping_mul(*op2);
    Ok(())
}

pub fn sub<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = op1.wrapping_sub(*op2);
    Ok(())
}

// arithmetic.rs:30-66 (DIV/SDIV/MOD/SMOD)
pub fn div<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    if !op2.is_zero() {
        *op2 = op1.wrapping_div(*op2);
    }
    Ok(())
}

pub fn sdiv<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = i256_div(op1, *op2);
    Ok(())
}

pub fn rem<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    if !op2.is_zero() {
        *op2 = op1.wrapping_rem(*op2);
    }
    Ok(())
}

pub fn smod<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    *op2 = i256_mod(op1, *op2);
    Ok(())
}

// arithmetic.rs:71-83
pub fn addmod<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1, op2], op3, context.interpreter);
    *op3 = op1.add_mod(op2, *op3);
    Ok(())
}

pub fn mulmod<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1, op2], op3, context.interpreter);
    *op3 = op1.mul_mod(op2, *op3);
    Ok(())
}
```

`i256_div` (in `i256.rs:91-117`) handles signed division with
explicit MIN_NEG carve-out:

```rust
pub fn i256_div(mut first: U256, mut second: U256) -> U256 {
    let second_sign = i256_sign_compl(&mut second);
    if second_sign == Sign::Zero {
        return U256::ZERO;
    }

    let first_sign = i256_sign_compl(&mut first);
    if first == MIN_NEGATIVE_VALUE && second == U256::from(1) {
        return two_compl(MIN_NEGATIVE_VALUE);
    }

    let mut d = first / second;
    u256_remove_sign(&mut d);

    if (first_sign == Sign::Minus && second_sign != Sign::Minus)
        || (second_sign == Sign::Minus && first_sign != Sign::Minus)
    {
        two_compl(d)
    } else {
        d
    }
}

pub fn i256_mod(mut first: U256, mut second: U256) -> U256 {
    let first_sign = i256_sign_compl(&mut first);
    if first_sign == Sign::Zero {
        return U256::ZERO;
    }

    let second_sign = i256_sign_compl(&mut second);
    if second_sign == Sign::Zero {
        return U256::ZERO;
    }

    let mut r = first % second;
    u256_remove_sign(&mut r);

    if first_sign == Sign::Minus {
        two_compl(r)
    } else {
        r
    }
}
```

`i256_sign_compl(&mut value)` returns the sign and replaces
`value` with its two's-complement absolute value in place.
For `MIN_NEG = 0x80...0`, `0 - MIN_NEG = MIN_NEG` (overflow
wraps), so after `i256_sign_compl(MIN_NEG)`, `first` is still
`MIN_NEG` and `first_sign` is `Sign::Minus`. The explicit
`first == MIN_NEGATIVE_VALUE && second == U256::from(1)` check
catches the SDIV(MIN_NEG, -1) overflow case (after second has
been abs-ed to 1) and returns `two_compl(MIN_NEG) = MIN_NEG`.

ADDMOD/MULMOD use alloy's `add_mod` / `mul_mod` U256 methods,
which internally promote to U512 for the intermediate product/sum
and reduce modulo the third operand. Precision-preserving.

reth wires this revm via the standard reuse pattern; no
arithmetic logic is overridden.

### ethrex

ethrex's nine handlers live in
`crates/vm/levm/src/opcode_handlers/arithmetic.rs:25-220`:

```rust
// arithmetic.rs:25-68 (ADD/SUB/MUL via overflowing_*)
pub struct OpAddHandler;
impl OpcodeHandler for OpAddHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::ADD)?;
        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        let (res, _) = lhs.overflowing_add(rhs);
        vm.current_call_frame.stack.push(res)?;
        Ok(OpcodeResult::Continue)
    }
}
// OpSubHandler / OpMulHandler analogous, using overflowing_sub / overflowing_mul

// arithmetic.rs:71-85 (DIV via checked_div)
pub struct OpDivHandler;
impl OpcodeHandler for OpDivHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::DIV)?;
        let [lhs, rhs] = *vm.current_call_frame.stack.pop()?;
        match lhs.checked_div(rhs) {
            Some(res) => vm.current_call_frame.stack.push(res)?,
            None => vm.current_call_frame.stack.push_zero()?,
        }
        Ok(OpcodeResult::Continue)
    }
}

// arithmetic.rs:88-120 (SDIV)
pub struct OpSDivHandler;
impl OpcodeHandler for OpSDivHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::SDIV)?;

        let [mut lhs, mut rhs] = *vm.current_call_frame.stack.pop()?;

        let mut sign = false;
        if lhs.bit(255) {
            lhs = U256::zero().overflowing_sub(lhs).0;
            sign = !sign;
        }
        if rhs.bit(255) {
            rhs = U256::zero().overflowing_sub(rhs).0;
            sign = !sign;
        }

        match lhs.checked_div(rhs) {
            Some(mut res) => {
                if sign {
                    res = U256::zero().overflowing_sub(res).0;
                }
                vm.current_call_frame.stack.push(res)?
            }
            None => vm.current_call_frame.stack.push_zero()?,
        }

        Ok(OpcodeResult::Continue)
    }
}

// arithmetic.rs:122-170 (MOD/SMOD)
// SMOD uses (!lhs).overflowing_add(U256::one()) for two's-complement abs.

// arithmetic.rs:172-196 (ADDMOD via U512)
pub struct OpAddModHandler;
impl OpcodeHandler for OpAddModHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::ADDMOD)?;

        let [lhs, rhs, r#mod] = *vm.current_call_frame.stack.pop()?;
        if r#mod.is_zero() || r#mod == U256::one() {
            vm.current_call_frame.stack.push_zero()?;
        } else {
            let res = U512::from(lhs).overflowing_add(rhs.into()).0 % r#mod;
            vm.current_call_frame
                .stack
                .push(U256([res.0[0], res.0[1], res.0[2], res.0[3]]))?;
        }
        Ok(OpcodeResult::Continue)
    }
}

// arithmetic.rs:198-220 (MULMOD via external crypto module)
pub struct OpMulModHandler;
impl OpcodeHandler for OpMulModHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::MULMOD)?;

        let [multiplicand, multiplier, modulus] = *vm.current_call_frame.stack.pop()?;
        if modulus.is_zero() || multiplicand.is_zero() || multiplier.is_zero() {
            vm.current_call_frame.stack.push_zero()?;
        } else {
            let a_bytes = multiplicand.to_big_endian();
            let b_bytes = multiplier.to_big_endian();
            let m_bytes = modulus.to_big_endian();
            let result_bytes = vm.crypto.mulmod256(&a_bytes, &b_bytes, &m_bytes);
            let product_mod = U256::from_big_endian(&result_bytes);
            vm.current_call_frame.stack.push(product_mod)?;
        }
        Ok(OpcodeResult::Continue)
    }
}
```

Gas constants in `crates/vm/levm/src/gas_cost.rs:16-24`:
`ADD = 3, MUL = 5, SUB = 3, DIV = 5, SDIV = 5, MOD = 5,
SMOD = 5, ADDMOD = 8, MULMOD = 8`. Canonical schedule.

Three convergence-relevant observations:

1. **`checked_div`/`checked_rem` returning `None` for zero divisor** —
   ethrex uses Rust's standard integer-method idiom; `None` arm
   pushes zero. No explicit `is_zero()` predicate needed.
2. **SDIV(MIN_NEG, -1) via two's-complement self-fixed-point** —
   no explicit carve-out. `0 - MIN_NEG` wraps back to `MIN_NEG`
   via `overflowing_sub`, sign flips to `true`. `0 - (-1)` =
   `0 - MAX = 1` (overflow wraps) — wait, let me re-verify:
   `U256::zero().overflowing_sub(MAX) = (1, true)` because
   `0 - (2^256 - 1) = -(2^256 - 1)` which mod 2^256 = 1. So
   `rhs = 1` after abs. `sign = true XOR true = false`. Then
   `lhs.checked_div(rhs) = MIN_NEG.checked_div(1) = Some(MIN_NEG)`.
   `if sign { negate }` is false, so push `MIN_NEG`. ✓ Yellow-paper
   carve-out preserved naturally.
3. **MULMOD via external `vm.crypto.mulmod256`** — ethrex routes
   the 512-bit-precision multiply-modulo through a separately-
   maintained crypto module via a big-endian byte-array
   interface. The byte-array round-trip (
   `to_big_endian` → mulmod256 → `from_big_endian`) preserves
   the 512-bit precision but introduces a marshaling boundary
   not present in the other five clients. Functionally
   equivalent, structurally distinct.

Plus an early `multiplicand.is_zero() || multiplier.is_zero()`
short-circuit avoids the byte-array marshaling for trivial
inputs.

### nethermind

nethermind's nine handlers route through generic
`InstructionMath2Param<TGasPolicy, TOpMath, TTracingInst>`
(SHL/SHR-style monomorphized dispatch) and
`InstructionMath3Param<TGasPolicy, TOpMath, TTracingInst>`. The
operation structs are in
`Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:79-207`
and
`Nethermind.Evm/Instructions/EvmInstructions.Math3Param.cs:52-60`:

```csharp
// Math2Param.cs:79-103 (ADD/SUB/MUL)
public struct OpAdd : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => UInt256.Add(in a, in b, out result);
}
public struct OpSub : IOpMath2Param {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => UInt256.Subtract(in a, in b, out result);
}
public struct OpMul : IOpMath2Param {
    public static long GasCost => GasCostOf.Low;
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => UInt256.Multiply(in a, in b, out result);
}

// Math2Param.cs:109-124 (DIV)
public struct OpDiv : IOpMath2Param {
    public static long GasCost => GasCostOf.Low;
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) {
        if (b.IsZero) {
            result = default;
        } else {
            UInt256.Divide(in a, in b, out result);
        }
    }
}

// Math2Param.cs:133-159 (SDIV with explicit MIN_NEG carve-out)
public struct OpSDiv : IOpMath2Param {
    public static long GasCost => GasCostOf.Low;
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) {
        if (b.IsZero) {
            result = default;
        } else if (As<UInt256, Int256>(ref AsRef(in b)) == Int256.MinusOne && a == P255) {
            // Special overflow case: when a equals P255 and divisor is -1.
            result = P255;
        } else {
            SkipInit(out result);
            Int256.Divide(
                in As<UInt256, Int256>(ref AsRef(in a)),
                in As<UInt256, Int256>(ref AsRef(in b)),
                out As<UInt256, Int256>(ref result));
        }
    }
}

// Math2Param.cs:164-179 (MOD with IsZeroOrOne short-circuit)
public struct OpMod : IOpMath2Param {
    public static long GasCost => GasCostOf.Low;
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) {
        if (b.IsZeroOrOne) {
            result = default;
        } else {
            UInt256.Mod(in a, in b, out result);
        }
    }
}

// Math2Param.cs:186-207 (SMOD with IsZeroOrOne short-circuit)
public struct OpSMod : IOpMath2Param {
    public static long GasCost => GasCostOf.Low;
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result) {
        if (b.IsZeroOrOne) {
            result = default;
        } else {
            SkipInit(out result);
            As<UInt256, Int256>(ref AsRef(in a))
                .Mod(
                    in As<UInt256, Int256>(ref AsRef(in b)),
                    out As<UInt256, Int256>(ref result));
        }
    }
}

// Math3Param.cs:52-60 (ADDMOD/MULMOD)
public struct OpAddMod : IOpMath3Param {
    public static void Operation(in UInt256 a, in UInt256 b, in UInt256 c, out UInt256 result)
        => UInt256.AddMod(in a, in b, in c, out result);
}
public struct OpMulMod : IOpMath3Param {
    public static void Operation(in UInt256 a, in UInt256 b, in UInt256 c, out UInt256 result)
        => UInt256.MultiplyMod(in a, in b, in c, out result);
}
```

The generic `InstructionMath3Param` in `Math3Param.cs:22-50`
short-circuits when the modulus `c` is zero by overwriting the
top stack slot with a zero `Vector256<byte>`:

```csharp
public static EvmExceptionType InstructionMath3Param<TGasPolicy, TOpMath, TTracingInst>(...) {
    TGasPolicy.Consume(ref gas, TOpMath.GasCost);

    ref byte topRef = ref stack.Pop2Peek32Bytes(out UInt256 a, out UInt256 b, out bool ok);
    if (!ok) goto StackUnderflow;

    EvmStack.ReadUInt256FromSlot(ref topRef, out UInt256 c);
    if (c.IsZero) {
        Unsafe.As<byte, Vector256<byte>>(ref topRef) = default;
    } else {
        TOpMath.Operation(in a, in b, in c, out UInt256 result);
        EvmStack.WriteUInt256ToSlot(ref topRef, in result);
    }
    // ...
}
```

Three convergence-relevant observations:

1. **Explicit `b.IsZero → result = default` short-circuit in DIV
   and SDIV.** Avoids calling `UInt256.Divide` / `Int256.Divide`
   with a zero divisor (which would otherwise throw or return
   undefined behaviour). Same outcome as geth/erigon's holiman
   internal short-circuit, besu's `value1.isZero() → push EMPTY`,
   revm's `if !op2.is_zero()`, and ethrex's `checked_div → None`.
2. **Explicit MIN_NEG / -1 carve-out in OpSDiv.** The
   `As<UInt256, Int256>(ref AsRef(in b)) == Int256.MinusOne && a == P255`
   check fires before the call to `Int256.Divide`. Without this
   check, `Int256.Divide(MIN_NEG, -1)` would either trap on
   overflow or return an undefined value depending on the
   underlying library.
3. **`IsZeroOrOne` short-circuit in OpMod and OpSMod.** Beyond
   the standard zero check, also short-circuits `b == 1`. This
   is a minor optimization (avoids calling `UInt256.Mod` / `Int256.Mod`
   when the result is trivially zero) and is observationally
   identical to the other five clients, which derive `MOD(a, 1) = 0`
   arithmetically.

`Nethermind.Int256.UInt256.AddMod` is documented as preserving
257-bit precision; `UInt256.MultiplyMod` is documented as
preserving 512-bit precision. Both are CLR intrinsics
implemented in unsafe code.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                                | geth                                | besu                                              | erigon                                | revm                                  | ethrex                                       | nethermind                                       |
|-----------------------------------------------------------|-------------------------------------|---------------------------------------------------|---------------------------------------|---------------------------------------|----------------------------------------------|--------------------------------------------------|
| H1: gas/stack 3/3/5/5/5/5/5/8/8                           | `GasFastestStep/Fast/Mid`           | `getVeryLowTier/LowTier/MidTier`                  | inherits geth                         | `gas!(VERYLOW/LOW/MID)`               | `gas_cost::ADD/SUB/MUL/DIV/SDIV/MOD/SMOD/ADDMOD/MULMOD` | `GasCostOf.VeryLow/Low/Mid`                      |
| H2: ADD/SUB/MUL wraparound                                | holiman `Add/Sub/Mul`               | BigInteger + 32-byte slice (or sign-pad for SUB)  | same                                  | `wrapping_add/sub/mul`                | `overflowing_add/sub/mul`                    | `UInt256.Add/Subtract/Multiply`                  |
| H3: SDIV(MIN_NEG, -1) = MIN_NEG                           | holiman `SDiv` internal             | signed BigInteger.divide → 33-byte slice          | same                                  | `i256_div` explicit `MIN_NEG && 1`    | self-fixed-point (`0 - MIN_NEG = MIN_NEG`)   | explicit `b == MinusOne && a == P255`            |
| H4: divisor-zero short-circuit                            | holiman internal                    | `value1.isZero() → push EMPTY`                    | same                                  | `if !op2.is_zero()`                   | `checked_div/rem → None → push_zero`         | `b.IsZero → result = default`                    |
| H5: ADDMOD precision                                      | holiman 257-bit `AddMod`            | BigInteger arbitrary precision                    | same                                  | alloy `add_mod` (U512 internally)     | explicit `U512::from(lhs).overflowing_add(rhs)` | `UInt256.AddMod` 257-bit intrinsic               |
| H5: MULMOD precision                                      | holiman 512-bit `MulMod`            | BigInteger arbitrary precision                    | same                                  | alloy `mul_mod` (U512 internally)     | external `vm.crypto.mulmod256` byte-array I/O | `UInt256.MultiplyMod` 512-bit intrinsic          |
| H6: MOD(a, 0) = 0                                         | holiman internal                    | `value1.isZero() → push Bytes32.ZERO`             | same                                  | `if !op2.is_zero()`                   | `checked_rem → None`                         | `b.IsZeroOrOne → default`                        |
| H6: MOD(a, 1) = 0                                         | derived arithmetically              | `b1.mod(BigInteger.ONE) = ZERO`                   | same                                  | `wrapping_rem(_, 1) = 0`              | `checked_rem(a, 1) = Some(0)`                | explicit `IsZeroOrOne` short-circuit             |
| H7: SUB(0, MAX) = 1                                       | holiman internal                    | `BigInteger -MAX` then 32-byte slice              | same                                  | `wrapping_sub`                        | `overflowing_sub`                            | `UInt256.Subtract`                               |
| H8: Osaka delta                                           | none                                | none                                              | none                                  | none                                  | none                                         | none                                             |

## Empirical tests

### Test A1: ADD identity

Bytecode: PUSH1 1, PUSH1 2, ADD, STOP.

  - PUSH1 (3), PUSH1 (3), ADD (3) — pops `(2, 1)`, pushes `3`.
  - STOP.

Gas: `3 + 3 + 3 = 9`. All six clients: stack top = 3.

### Test A2: ADD overflow

Bytecode: PUSH1 1, PUSH32 MAX, ADD.

  - ADD pops `(MAX, 1)`, pushes `(MAX + 1) mod 2^256 = 0`.

All six: 0.

### Test S1 (priority): SUB underflow

Bytecode: PUSH32 MAX, PUSH1 0, SUB.

  - SUB pops `(0, MAX)` and pushes `0 - MAX mod 2^256 = 1`.

- geth/erigon: holiman `Sub` returns 1 directly.
- besu: `BigInteger(0).subtract(BigInteger(MAX)) = -MAX`. `toByteArray()`
  yields `[0x00, 0x00, ..., 0x01]` (32 bytes — big-endian
  two's-complement, sign byte 0x00 then 31 bytes representing
  `-(2^256-1) mod 2^256 = 1`). Wait — actually `-MAX = -(2^256-1)`.
  In two's-complement 257-bit, that is `0x100...001` (257 bits)
  but as `BigInteger`, `(-MAX).toByteArray()` is the minimal two's-complement
  representation. The actual bytes are `[0x...]` where the array
  size depends on how many high-order bits match the sign bit.
  Concretely: `-MAX = -2^256 + 1`. In two's-complement 257 bits,
  that's `0x100000...0001` (1 + 256 zero/one bits)... Actually
  `BigInteger(-MAX)` produces an array of 33 bytes:
  `[0xFF, 0x00, 0x00, ..., 0x01]` — the 0xFF being the sign byte.
  `length = 33 ≥ 32` → slice last 32 bytes = `[0x00, 0x00, ..., 0x01]` = 1.
  ✓ Wraparound preserved.
- revm: `wrapping_sub(0, MAX) = 1`.
- ethrex: `overflowing_sub(0, MAX).0 = 1`.
- nethermind: `UInt256.Subtract(0, MAX, out result) = 1` (256-bit
  modular).

All six: 1.

### Test M1: MUL overflow

Bytecode: PUSH32 MAX, PUSH1 2, MUL.

  - MUL pops `(2, MAX)`, pushes `2 * MAX mod 2^256 = MAX - 1`.

All six: `0xFF...FE`.

### Test D1: DIV by zero

Bytecode: PUSH1 0, PUSH1 7, DIV.

  - DIV pops `(7, 0)`. Divisor is zero.

All six: 0 (six different code paths but identical result).

### Test SD1 (priority): SDIV(MIN_NEG, -1) yellow-paper carve-out

Bytecode: PUSH32 `0xFF...FF` (-1), PUSH32 `0x80...00` (MIN_NEG), SDIV.

  - SDIV pops `(MIN_NEG, -1)`. Should produce MIN_NEG (yellow paper
    F.6.3 — the mathematical `+2^255` overflows signed 256-bit).

- geth/erigon: holiman `SDiv(MIN_NEG, -1)` returns MIN_NEG via internal handling.
- besu: signed `BigInteger.divide(-2^255, -1) = +2^255`. `toByteArray()` =
  `[0x00, 0x80, 0x00, ..., 0x00]` (33 bytes). `size > 32` → slice =
  `[0x80, 0x00, ..., 0x00]` = MIN_NEG. `signum() >= 0` → leftPad with 0 (no padding). Push MIN_NEG.
- revm: `i256_sign_compl(rhs)` returns `Sign::Minus`, abs = 1.
  `i256_sign_compl(lhs)` returns `Sign::Minus`, abs = MIN_NEG (overflow).
  Explicit check `first == MIN_NEGATIVE_VALUE && second == U256::from(1)` fires →
  `two_compl(MIN_NEGATIVE_VALUE) = MIN_NEG`. ✓
- ethrex: `lhs.bit(255) = true → lhs = 0 - MIN_NEG = MIN_NEG (overflow); sign = !sign`.
  `rhs.bit(255) = true → rhs = 0 - MAX = 1; sign = !sign`. `sign = false`.
  `MIN_NEG.checked_div(1) = Some(MIN_NEG)`. Push MIN_NEG. ✓
- nethermind: explicit `As<UInt256, Int256>(ref AsRef(in b)) == Int256.MinusOne && a == P255 → result = P255`. Push P255 = MIN_NEG.

All six: MIN_NEG (`0x80...00`). ✓

### Test MD1 (priority): MOD with N = 1

Bytecode: PUSH1 1, PUSH1 7, MOD.

  - MOD pops `(7, 1)` → 0.

- geth/erigon: holiman `Mod(7, 1) = 0` arithmetically.
- besu: `BigInteger(7).mod(BigInteger.ONE) = 0`.
- revm: `wrapping_rem(7, 1) = 0`.
- ethrex: `7.checked_rem(1) = Some(0)`.
- nethermind: explicit `b.IsZeroOrOne` short-circuit → `default = 0`.

All six: 0. (nethermind takes a slightly different path but produces
the same result.)

### Test AM1 (priority): ADDMOD precision

Bytecode: PUSH1 3, PUSH32 `0x80...00` (2^255), PUSH32 `0x80...00` (2^255), ADDMOD.

  - ADDMOD pops `(2^255, 2^255, 3)`, computes `(2^255 + 2^255) mod 3 = (2^256) mod 3 = 1`.
  - A buggy `((a + b) mod 2^256) mod 3 = 0` would be wrong.

- geth/erigon: holiman `AddMod(2^255, 2^255, 3)`. Internal 257-bit handling. Result: 1.
- besu: `BigInteger(2^255).add(BigInteger(2^255)) = 2^256`. `mod(3) = 1`.
- revm: alloy's `U256::add_mod(2^255, 2^255, 3)` internally promotes to U512.
  `(2^255 + 2^255) = 2^256 mod 3 = 1`.
- ethrex: `U512::from(2^255).overflowing_add(2^255).0 = U512(2^256)` (no overflow at U512).
  `% 3 = 1`. Truncate to U256 = 1.
- nethermind: `UInt256.AddMod(2^255, 2^255, 3, out result)` 257-bit intrinsic. Result: 1.

All six: 1.

### Test MM1 (priority): MULMOD precision

Bytecode: PUSH1 5, PUSH1 2, PUSH32 `0x80...00` (2^255), MULMOD.

  - MULMOD pops `(2^255, 2, 5)`, computes `(2^255 * 2) mod 5 = (2^256) mod 5 = 1`.
  - A buggy `((a * b) mod 2^256) mod 5 = 0` would be wrong.

- geth/erigon: holiman `MulMod(2^255, 2, 5)`. 512-bit internal. Result: 1.
- besu: `BigInteger(2^255).multiply(BigInteger(2)) = 2^256`. `mod(5) = 1`.
- revm: alloy's `U256::mul_mod(2^255, 2, 5)`. 512-bit internal. Result: 1.
- ethrex: `vm.crypto.mulmod256(2^255_be, 2_be, 5_be)` returns `[0x00, ..., 0x01]`.
  `U256::from_big_endian(...) = 1`.
- nethermind: `UInt256.MultiplyMod(2^255, 2, 5, out result)` 512-bit intrinsic. Result: 1.

All six: 1.

### Test SMD1: SMOD sign-of-dividend

Bytecode: PUSH1 3, PUSH32 `0xFF...F8` (-8 in two's-complement), SMOD.

  - SMOD pops `(-8, 3)`. Yellow paper: result has sign of dividend → `-2`.

- geth/erigon: holiman `SMod(-8, 3) = -2` (i.e., `0xFF...FE`).
- besu: `b1.abs().mod(b2.abs()) = 8.mod(3) = 2`. `b1.signum() < 0 → result.negate() = -2`.
- revm: `i256_sign_compl(lhs) = Sign::Minus, abs = 8`. `i256_sign_compl(rhs) = Sign::Plus, abs = 3`.
  `8 % 3 = 2`. `first_sign == Sign::Minus → two_compl(2) = -2`.
- ethrex: `lhs.bit(255) = true → lhs = 8` (two's-complement abs). `rhs.bit(255) = false`.
  `sign = true`. `8.checked_rem(3) = Some(2)`. `if sign → res = !2 + 1 = -2`.
- nethermind: `Int256.Mod(-8, 3, out result) = -2`.

All six: `0xFF...FE` = -2. ✓

## Conclusion

No semantic divergence identified across ADD / SUB / MUL / DIV /
SDIV / MOD / SMOD / ADDMOD / MULMOD at the Prague/Osaka (Fusaka EL)
target across all six audited clients. Six u256 arithmetic
backends (`holiman/uint256` for geth/erigon, `java.math.BigInteger`
for besu, `Nethermind.Int256.UInt256` + `Int256` for nethermind,
alloy/`ruint`-based `U256` for revm, `ethrex_common::U256` plus
`U512` plus external `vm.crypto.mulmod256` for ethrex) all
reduce to the same observable behaviour for every input. The
yellow-paper SDIV(MIN_NEG, -1) overflow carve-out is encoded
five different ways — explicit conditional in nethermind and
revm, signed-BigInteger 33-byte slice in besu, two's-complement
self-fixed-point in ethrex, holiman internal in geth/erigon —
all producing `MIN_NEG`. ADDMOD and MULMOD precision is
preserved by every client via 257-bit / 512-bit intermediates.
nethermind's `b.IsZeroOrOne` short-circuit in MOD/SMOD is a
minor optimization that's observationally identical to the
other five clients' arithmetic-derived `MOD(a, 1) = 0`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to these nine opcodes.

Priority fuzzing probes: `SDIV(MIN_NEG, -1)` (exercises five
distinct yellow-paper-carve-out encodings — must produce
MIN_NEG); `ADDMOD(2^255, 2^255, 3)` and `MULMOD(2^255, 2, 5)`
(exercise 257/512-bit precision — must produce 1 each, not 0);
`SUB(0, MAX)` (exercises besu's 33-byte two's-complement
BigInteger slice path vs others' simple `wrapping_sub` —
must produce 1); `MOD(7, 1)` (exercises nethermind's
`IsZeroOrOne` short-circuit vs others' arithmetic-derived
zero — must produce 0); `MULMOD` with random non-zero operands
(exercises ethrex's `vm.crypto.mulmod256` byte-array round-trip
vs the other five clients' library-integrated 512-bit path).

## Empirical anchor

`probe/check_arithmetic.go` runs against geth's vendor tree via
`runtime.Execute`. Each test pushes operands deepest-first,
runs the opcode, MSTOREs the result at offset 0, and RETURNs 32
bytes. Per-frame bookkeeping is `21 + OP` for binary opcodes and
`24 + OP` for ternary opcodes (3 × PUSH32 plus the standard
MSTORE / RETURN tail), and the probe asserts both the 32-byte
result and the gas total on every test.

  * **H1 constants**: `vm.GasFastestStep == 3` (ADD/SUB),
    `vm.GasFastStep == 5` (MUL/DIV/SDIV/MOD/SMOD),
    `vm.GasMidStep == 8` (ADDMOD/MULMOD).
  * **ADD**: `ADD(1, 2) = 3`; `ADD(1, MAX) = 0` (wraparound).
  * **SUB (priority)**: `SUB(0, MAX) = 1` — anchors the besu
    33-byte `BigInteger.subtract` two's-complement slice path
    against geth's holiman `wrapping_sub`. Plus `SUB(5, 7) = -2`
    (= `0xFF…FE`).
  * **MUL**: `MUL(2, MAX) = MAX − 1` (wraparound), `MUL(7, 11) = 77`.
  * **DIV**: `DIV(7, 0) = 0` (zero divisor short-circuit),
    `DIV(20, 7) = 2`.
  * **SDIV (priority)**: `SDIV(MIN_NEG, −1) = MIN_NEG`
    (yellow-paper carve-out — the mathematical `+2^255` overflows
    signed 256-bit; all five carve-out encodings must converge on
    `MIN_NEG`). Plus `SDIV(−8, 2) = −4`, `SDIV(0, −3) = 0`.
  * **MOD (priority)**: `MOD(7, 1) = 0` — anchors nethermind's
    `IsZeroOrOne` short-circuit against the other five clients'
    arithmetic-derived zero. Plus `MOD(7, 0) = 0`,
    `MOD(20, 7) = 6`.
  * **SMOD**: `SMOD(−8, 3) = −2` (sign of dividend), `SMOD(8, −3) = 2`.
  * **ADDMOD (priority)**: `ADDMOD(2^255, 2^255, 3) = 1` —
    anchors the 257-bit precision claim (the buggy
    `((a + b) mod 2^256) mod 3 = 0` would fail). Plus
    `ADDMOD(MAX, 1, 7) = 2`, `ADDMOD(_, _, 0) = 0`.
  * **MULMOD (priority)**: `MULMOD(2^255, 2, 5) = 1` — anchors
    the 512-bit precision claim. Plus `MULMOD(MAX, MAX, MAX) = 0`,
    `MULMOD(7, 11, 0) = 0`.
  * **MULMOD random sweep**: 50 random `(a, b, N)` triples (with
    `N ≥ 2`) cross-checked against `big.Int` reference. 50/50
    match — confirms the holiman `MulMod` 512-bit precision path
    is consistent with the canonical reference for arbitrary
    inputs. Symmetric `ADDMOD random sweep` of 50 inputs also
    matches 50/50.

28 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end, so the gas totals confirm each
opcode's tier assignment in `core/vm/jump_table.go` (3 / 5 / 8
gas per VeryLow / Low / Mid tier) — every test reports
`bookkeep + OP` gas, with no surprises. The yellow-paper SDIV
carve-out (`SDIV(MIN_NEG, −1) = MIN_NEG`) and the ADDMOD/MULMOD
extended-precision claims are the load-bearing semantic
hypotheses in this audit; both are validated by direct
execution under geth (which delegates to holiman/uint256 — the
shared backend for geth and erigon — the same library that has
carried its own consensus test suite since 2019). The remaining
five clients' source-only paths are documented in the Findings
sections, and each cross-references the same modular-arithmetic
invariant that the geth-only run exercises here.
