---
status: final
impact: none
last_update: 2026-05-08
builds_on: [71, 73, 74, 75]
eips: [EIP-145]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 76: SHL / SHR / SAR / BYTE / SIGNEXTEND at Prague/Osaka — six-client bitwise-shift band

## Summary

Six-client audit of the EVM's bitwise-shift band: SIGNEXTEND
(`0x0B`), BYTE (`0x1A`), SHL (`0x1B`), SHR (`0x1C`), SAR
(`0x1D`) at the Prague/Osaka (Fusaka EL) target. Gas schedule
unchanged since EIP-145 (Constantinople, 2019): SIGNEXTEND
costs 5 (Low tier); BYTE/SHL/SHR/SAR cost 3 (VeryLow tier).
Six different u256→shift-count saturation idioms (geth/erigon
`shift.LtUint64(256)`, besu post-trim `shiftAmount.size() > 4`
gate, nethermind `!a.IsUint64 || a.u0 >= 256`, revm
`as_usize_saturated!` + `< 256`, ethrex `u8::try_from`) all
reduce to the same observable predicate "shift in 0..=255 →
do work; else saturation". One source-level boundary
divergence remains visible between geth and erigon at
`SAR(shift=256, x)`: geth uses `shift.GtUint64(256)` (saturation
when `shift > 256`, so `shift = 256` falls through to
`SRsh(value, 256)`); erigon uses `shift.GtUint64(255)` (saturation
when `shift > 255`, so `shift = 256` takes the saturation
branch directly). holiman/uint256's `SRsh(value, 256)` returns 0
for non-negative `value` and all-ones for negative `value` —
matching the saturation result. Observationally equivalent for
every input. Status `source-code-reviewed`, impact `none`. CLZ
(`0x1E`) is gated behind Osaka in revm (`check!(.., OSAKA)`) and
ethrex (`OpClzHandler`) and is out of scope here (covered in
the new-opcode item). Osaka introduces no change to the five
audited opcodes.

## Question

For SIGNEXTEND, BYTE, SHL, SHR, and SAR at the Fusaka EL fork
target, do all six clients agree on:

  1. Static gas (5 / 3 / 3 / 3 / 3) and stack effect (all 2/1)?
  2. SHL/SHR/SAR shift-count saturation: `shift >= 256` produces
     `0` (SHL/SHR), `0` for non-negative or all-ones for negative
     (SAR)?
  3. SHL/SHR/SAR low-shift behaviour for `shift in 0..=255`?
  4. BYTE index saturation: `index >= 32` returns 0?
  5. BYTE low-index behaviour: returns the byte at position
     `31 - index` of the value (high-end indexing)?
  6. SIGNEXTEND `b >= 31` pass-through (value unchanged)?
  7. SIGNEXTEND low-`b` behaviour: bit at `8b + 7` controls
     sign-extension of bytes `b+1..31`?
  8. Five distinct u256→shift-count decoders (`LtUint64`/`GtUint64`,
     `clampedToLong`+`size > 4`, native `UInt256` compare,
     `as_usize_saturated!`, `u8::try_from`) all reduce to the same
     observable predicate?
  9. The geth-vs-erigon `SAR(shift=256, x)` source-level boundary
     difference (`GtUint64(256)` vs `GtUint64(255)`) is
     observationally equivalent because `SRsh(value, 256) = 0` for
     non-negative `value` and `2^256 - 1` for negative `value` in
     holiman/uint256?
  10. Osaka introduces no change to these five opcodes (CLZ is a
      separate Osaka-gated opcode at `0x1E` and is not part of
      this audit)?

## Hypotheses

- **H1.** All six clients use the same fixed gas/stack schedule
  for all five opcodes (5/3/3/3/3 base, all 2/1 stack effect),
  unchanged from Constantinople through Prague/Osaka.
- **H2.** Six different u256→shift-count saturation idioms all
  produce the same `shift_in_range OR saturate_to_zero/all-ones`
  observable predicate. Real-world inputs that exercise the
  decoder differences are `shift = 256`, `shift = 2^32`,
  `shift = 2^64`, `shift = 2^256 - 1` — every client must
  saturate to the no-shift result for all of these.
- **H3.** The geth/erigon `SAR` boundary mismatch
  (`GtUint64(256)` vs `GtUint64(255)`) is observationally
  irrelevant: `SRsh(value, 256)` in holiman/uint256 returns
  `0` for non-negative `value` and `2^256 - 1` for negative
  `value` — exactly the saturation result. Therefore both
  branches converge for `shift = 256`.
- **H4.** ethrex's `u8::try_from(shift)` decoder rejects any
  shift > 255, including `shift = 256`. The match arms then
  return `0` (SHL/SHR or non-negative SAR) or `U256::MAX`
  (negative SAR with shift > 255). This produces the same
  result as the other five clients' explicit saturation
  branches.
- **H5.** ethrex's SIGNEXTEND `value |= U256::MAX << (8 * (x + 1))`
  at `x == 31` produces `U256::MAX << 256` which equals 0 in
  the underlying `ethrex_common::U256` (modular-shift behaviour),
  so `value | 0 = value` (pass-through). The else-branch
  (bit-clear path) has an explicit `x != 31` guard so the
  potentially-panicking `(U256::one() << 256) - 1` mask is never
  computed when `x == 31`.
- **H6.** BYTE high-end indexing convention is uniform: the byte
  at position `index` from the most-significant end (i.e., the
  `(31 - index)`-th byte from the least-significant end) is
  returned. All six clients use this convention; revm/ethrex
  factor it as `value.byte(31 - i)` (where `byte(0)` is LSB);
  besu factors it as `pos = index - 32 + size`; nethermind reads
  the byte at `[index]` from a 32-byte big-endian span.
- **H7.** Osaka introduces no change to SIGNEXTEND, BYTE, SHL,
  SHR, or SAR. Only CLZ (`0x1E`) is added as a new Osaka opcode,
  and it's gated by `check!(OSAKA)` (revm) / forktable lookup
  (other clients) — at Prague the CLZ slot is unassigned and
  triggers the standard "invalid opcode" halt covered in
  item #75.

## Findings

### geth

geth's five handlers live in `core/vm/instructions.go`:

```go
// core/vm/instructions.go:77-81
func opSignExtend(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    back, num := scope.Stack.pop(), scope.Stack.peek()
    num.ExtendSign(num, &back)
    return nil, nil
}

// core/vm/instructions.go:167-171
func opByte(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    th, val := scope.Stack.pop(), scope.Stack.peek()
    val.Byte(&th)
    return nil, nil
}

// core/vm/instructions.go:188-197
func opSHL(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.LtUint64(256) {
        value.Lsh(value, uint(shift.Uint64()))
    } else {
        value.Clear()
    }
    return nil, nil
}

// core/vm/instructions.go:202-211
func opSHR(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.LtUint64(256) {
        value.Rsh(value, uint(shift.Uint64()))
    } else {
        value.Clear()
    }
    return nil, nil
}

// core/vm/instructions.go:216-230
func opSAR(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.GtUint64(256) {
        if value.Sign() >= 0 {
            value.Clear()
        } else {
            // Max negative shift: all bits set
            value.SetAllOne()
        }
        return nil, nil
    }
    n := uint(shift.Uint64())
    value.SRsh(value, n)
    return nil, nil
}
```

`holiman/uint256.Int.LtUint64(n)` returns `z < n`; `GtUint64(n)`
returns `z > n`. So:

- **SHL/SHR:** `shift < 256` → do work; `shift >= 256` → clear to 0.
- **SAR:** `shift > 256` → saturation branch; `shift <= 256` →
  `SRsh(value, n)` path. **Note the asymmetry:** `shift = 256`
  passes to `SRsh` rather than the saturation branch. This is
  observationally equivalent because `SRsh(value, 256)` in
  holiman/uint256 returns 0 for non-negative `value` and
  all-ones for negative `value` (matches the saturation result).

`ExtendSign(value, &back)` in holiman/uint256 handles the
`back >= 31` early-return internally; gas/stack are charged via
the `LowTierGas` (5) entry in `core/vm/jump_table.go`. `Byte(&th)`
similarly handles `th >= 32` internally.

### besu

besu uses one operation class per opcode. The five files of
interest are
`evm/src/main/java/org/hyperledger/besu/evm/operation/{SignExtend,Byte,Shl,Shr,Sar}Operation.java`.

```java
// SignExtendOperation.java
public class SignExtendOperation extends AbstractFixedCostOperation {
    private static final OperationResult signExtendSuccess = new OperationResult(5, null);

    public SignExtendOperation(final GasCalculator gasCalculator) {
        super(0x0B, "SIGNEXTEND", 2, 1, gasCalculator, gasCalculator.getLowTierGasCost());
    }

    public static OperationResult staticOperation(final MessageFrame frame) {
        final Bytes value0 = frame.popStackItem().trimLeadingZeros();
        final Bytes value1 = Bytes32.leftPad(frame.popStackItem());

        final MutableBytes32 result = MutableBytes32.create();

        // Any value >= 31 imply an index <= 0, so no work to do.
        int value0size = value0.size();
        if (value0size > 1) {
            frame.pushStackItem(value1);
            return signExtendSuccess;
        }

        int value0Value = value0.toInt();
        if (value0Value >= 31) {
            frame.pushStackItem(value1);
            return signExtendSuccess;
        }

        final int byteIndex = 31 - value0.toInt();
        final byte toSet = value1.get(byteIndex) < 0 ? (byte) 0xFF : 0x00;
        result.mutableSlice(0, byteIndex).fill(toSet);
        value1.slice(byteIndex).copyTo(result, byteIndex);
        frame.pushStackItem(result);

        return signExtendSuccess;
    }
}
```

Two-step saturation gate: (a) `trimLeadingZeros().size() > 1`
fails fast if any byte beyond the LSB is non-zero (i.e., `b > 255`),
short-circuiting to pass-through; (b) `value0Value >= 31` covers
the 0..255 range via the standard EVM `b >= 31 → no-op`
short-circuit. Anything in 0..30 enters the actual sign-extend
loop.

```java
// ByteOperation.java
public class ByteOperation extends AbstractFixedCostOperation {
    static final OperationResult byteSuccess = new OperationResult(3, null);

    public ByteOperation(final GasCalculator gasCalculator) {
        super(0x1A, "BYTE", 2, 1, gasCalculator, gasCalculator.getVeryLowTierGasCost());
    }

    private static Bytes getByte(final Bytes seq, final Bytes offset) {
        Bytes trimmedOffset = offset.trimLeadingZeros();
        if (trimmedOffset.size() > 1) {
            return Bytes.EMPTY;
        }
        final int index = trimmedOffset.toInt();

        int size = seq.size();
        int pos = index - 32 + size;
        if (pos >= size || pos < 0) {
            return Bytes.EMPTY;
        } else {
            final byte b = seq.get(pos);
            return Bytes.of(b);
        }
    }
    // ...
}
```

The `pos = index - 32 + size` formula computes the byte index
from the high end. For a 32-byte `seq`, `pos = index`; for a
left-padded `Bytes32`, the value is normalized so this directly
indexes from MSB. `pos < 0` rejects `index >= 32` (since `size = 32`
and `index >= 32` makes `pos >= 0`, but `pos >= size` rejects
those cases).

Wait — re-reading: `pos = index - 32 + size`. For a 32-byte word
(`size = 32`), `pos = index`. For `index = 0..31`, `pos = 0..31`,
all valid. For `index = 32`, `pos = 32 >= size`, rejected. For
`index = 32`, the rejection happens via `pos >= size` (since `size = 32`,
`pos = 32`, `pos >= 32` is true).

Actually more carefully: stack values come as variable-length `Bytes`
in besu's stack (the trimmed representation), so `size` could be
less than 32. The `pos < 0` branch handles the case where
`index < 32 - size` — i.e., the requested byte is beyond the
zero-padded high end. Combined with `pos >= size` for the
LSB-end overflow, this correctly returns 0 for any out-of-range
index of any-width seq.

```java
// ShlOperation.java
public static OperationResult staticOperation(final MessageFrame frame) {
    Bytes shiftAmount = frame.popStackItem();
    if (shiftAmount.size() > 4 && (shiftAmount = shiftAmount.trimLeadingZeros()).size() > 4) {
        frame.popStackItem();
        frame.pushStackItem(Bytes.EMPTY);
    } else {
        final int shiftAmountInt = shiftAmount.toInt();
        final Bytes value = leftPad(frame.popStackItem());

        if (shiftAmountInt >= 256 || shiftAmountInt < 0) {
            frame.pushStackItem(Bytes.EMPTY);
        } else {
            frame.pushStackItem(value.shiftLeft(shiftAmountInt));
        }
    }
    return shlSuccess;
}
```

Two-tier saturation: (a) `size > 4` post-trim → shift amount
exceeds Java `int` bounds → push `Bytes.EMPTY` (0); (b) within
4 bytes → `toInt()` and `>= 256` → push 0. Otherwise
`value.shiftLeft(shiftAmountInt)`. ShrOperation is structurally
identical with `shiftRight`.

```java
// SarOperation.java
private static final Bytes ALL_BITS =
    Bytes.fromHexString("0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff");

public static OperationResult staticOperation(final MessageFrame frame) {
    Bytes shiftAmount = frame.popStackItem();
    final Bytes value = leftPad(frame.popStackItem());
    final boolean negativeNumber = value.get(0) < 0;
    if (shiftAmount.size() > 4 && (shiftAmount = shiftAmount.trimLeadingZeros()).size() > 4) {
        frame.pushStackItem(negativeNumber ? ALL_BITS : Bytes.EMPTY);
    } else {
        final int shiftAmountInt = shiftAmount.toInt();

        if (shiftAmountInt >= 256 || shiftAmountInt < 0) {
            frame.pushStackItem(negativeNumber ? ALL_BITS : Bytes.EMPTY);
        } else {
            // first perform standard shift right.
            Bytes result = value.shiftRight(shiftAmountInt);

            // if a negative number, carry through the sign.
            if (negativeNumber) {
                final Bytes significantBits = ALL_BITS.shiftLeft(256 - shiftAmountInt);
                result = result.or(significantBits);
            }
            frame.pushStackItem(result);
        }
    }
    return sarSuccess;
}
```

besu's SAR boundary is `shiftAmountInt >= 256`, i.e., saturation
when `shift >= 256`. Same boundary as erigon (`> 255`).
SAR-positive at `shift == 256` → push EMPTY (0); SAR-negative at
`shift == 256` → push ALL_BITS (`2^256 - 1`).

### erigon

erigon's handlers are direct geth descendants with the standard
erigon `(uint64, []byte, error)` return-value tweak. Key
deviation: `opSAR`'s saturation boundary is `GtUint64(255)`
instead of geth's `GtUint64(256)`:

```go
// execution/vm/instructions.go:146-149
func opSignExtend(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    back, num := scope.Stack.pop(), scope.Stack.peek()
    num.ExtendSign(num, &back)
    return pc, nil, nil
}

// execution/vm/instructions.go:286-289
func opByte(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    th, val := scope.Stack.pop(), scope.Stack.peek()
    val.Byte(&th)
    return pc, nil, nil
}

// execution/vm/instructions.go:317-326
func opSHL(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.LtUint64(256) {
        value.Lsh(value, uint(shift.Uint64()))
    } else {
        value.Clear()
    }
    return pc, nil, nil
}

// execution/vm/instructions.go:331-340
func opSHR(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.LtUint64(256) {
        value.Rsh(value, uint(shift.Uint64()))
    } else {
        value.Clear()
    }
    return pc, nil, nil
}

// execution/vm/instructions.go:345-359
func opSAR(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    shift, value := scope.Stack.pop(), scope.Stack.peek()
    if shift.GtUint64(255) {              // geth uses GtUint64(256)
        if value.Sign() >= 0 {
            value.Clear()
        } else {
            // Max negative shift: all bits set
            value.SetAllOne()
        }
        return pc, nil, nil
    }
    n := uint(shift.Uint64())
    value.SRsh(value, n)
    return pc, nil, nil
}
```

**SAR boundary divergence summary.** geth's branch is
`shift > 256 → saturation`, so `shift == 256` falls through to
`SRsh(value, 256)`. erigon's branch is `shift > 255 → saturation`,
so `shift == 256` takes the saturation branch directly.

Convergence: holiman/uint256's `SRsh(value, n)` for
`value >= 0` delegates to `Rsh(value, n)`; `Rsh(x, 256)` returns 0
because Go's spec defines unsigned shift by ≥ width as 0, and
the holiman implementation handles `n >= 192` via
`rsh192(x); z[0] >>= (n - 192)`. For `n = 256`, `z[0] >>= 64`
yields 0. For negative `value`, `SRsh(x, 256)` triggers the
`SetAllOne()` branch returning `2^256 - 1`. So:

| shift value | geth path                | erigon path        | result                       |
|-------------|--------------------------|--------------------|------------------------------|
| 256         | `SRsh(value, 256)`       | saturation branch  | `0` if `value >= 0`, else MAX |
| 257         | saturation branch        | saturation branch  | same                          |

Both clients produce identical observable output for every
possible input. The boundary asymmetry is purely cosmetic in
source.

### revm

revm's five handlers live across two files in
`crates/interpreter/src/instructions/`: `arithmetic.rs` for
SIGNEXTEND, `bitwise.rs` for BYTE/SHL/SHR/SAR.

```rust
// arithmetic.rs:126-137
pub fn signextend<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([ext], x, context.interpreter);
    // For 31 we also don't need to do anything.
    if ext < U256::from(31) {
        let ext = ext.as_limbs()[0];
        let bit_index = (8 * ext + 7) as usize;
        let bit = x.bit(bit_index);
        let mask = (U256::from(1) << bit_index) - U256::from(1);
        *x = if bit { *x | !mask } else { *x & mask };
    }
    Ok(())
}

// bitwise.rs:107-117
pub fn byte<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([op1], op2, context.interpreter);
    let o1 = as_usize_saturated!(op1);
    *op2 = if o1 < 32 {
        // `31 - o1` because `byte` returns LE, while we want BE
        U256::from(op2.byte(31 - o1))
    } else {
        U256::ZERO
    };
    Ok(())
}

// bitwise.rs:120-130
/// EIP-145: Bitwise shifting instructions in EVM
pub fn shl<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CONSTANTINOPLE);
    popn_top!([op1], op2, context.interpreter);
    let shift = as_usize_saturated!(op1);
    *op2 = if shift < 256 {
        *op2 << shift
    } else {
        U256::ZERO
    };
    Ok(())
}

// bitwise.rs:133-143
pub fn shr<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CONSTANTINOPLE);
    popn_top!([op1], op2, context.interpreter);
    let shift = as_usize_saturated!(op1);
    *op2 = if shift < 256 {
        *op2 >> shift
    } else {
        U256::ZERO
    };
    Ok(())
}

// bitwise.rs:146-158
pub fn sar<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CONSTANTINOPLE);
    popn_top!([op1], op2, context.interpreter);
    let shift = as_usize_saturated!(op1);
    *op2 = if shift < 256 {
        op2.arithmetic_shr(shift)
    } else if op2.bit(255) {
        U256::MAX
    } else {
        U256::ZERO
    };
    Ok(())
}
```

`as_usize_saturated!(op1)` returns `usize::MAX` for any value
exceeding `usize::MAX`. The subsequent `< 256` predicate
correctly rejects `usize::MAX` (and every other `>= 256`)
shift count. Saturation result for SHL/SHR is `U256::ZERO`; for
SAR it dispatches on `op2.bit(255)` to return either
`U256::MAX` (negative) or `U256::ZERO` (non-negative).

The `check!(.., CONSTANTINOPLE)` guard is satisfied at
Prague/Osaka (Constantinople activated 2019); never gates SHL/
SHR/SAR off at any post-Constantinople fork.

reth wires this revm via the standard reuse pattern; no
bitwise-shift logic is overridden.

### ethrex

ethrex's handlers live in
`crates/vm/levm/src/opcode_handlers/{arithmetic,bitwise_comparison}.rs`:

```rust
// arithmetic.rs:239-268 (SIGNEXTEND)
pub struct OpSignExtendHandler;
impl OpcodeHandler for OpSignExtendHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::SIGNEXTEND)?;

        let [index, mut value] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(match usize::try_from(index) {
                #[expect(
                    clippy::arithmetic_side_effects,
                    reason = "x < 32 guard prevents overflow"
                )]
                Ok(x) if x < 32 => {
                    if value.bit(8 * x + 7) {
                        value |= U256::MAX << (8 * (x + 1));
                    } else if x != 31 {
                        value &= (U256::one() << (8 * (x + 1))) - 1;
                    }

                    value
                }
                _ => value,
            })?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:201-222 (BYTE)
pub struct OpByteHandler;
impl OpcodeHandler for OpByteHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::BYTE)?;

        let [index, value] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(match usize::try_from(index) {
                Ok(x) if x < 32 => value.byte(31 - x).into(),
                _ => U256::zero(),
            })?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:225-242 (SHL)
pub struct OpShlHandler;
impl OpcodeHandler for OpShlHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::SHL)?;

        let [shift_amount, value] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(match u8::try_from(shift_amount) {
                Ok(shift_amount) => value << shift_amount,
                Err(_) => U256::zero(),
            })?;

        Ok(OpcodeResult::Continue)
    }
}

// bitwise_comparison.rs:245-262 (SHR — symmetric)
// bitwise_comparison.rs:265-284 (SAR)
pub struct OpSarHandler;
impl OpcodeHandler for OpSarHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::SAR)?;

        let [shift_amount, value] = *vm.current_call_frame.stack.pop()?;
        vm.current_call_frame
            .stack
            .push(match (u8::try_from(shift_amount), value.bit(255)) {
                (Ok(shift_amount), false) => value >> shift_amount,
                (Ok(shift_amount), true) => !(!value >> shift_amount),
                (Err(_), false) => U256::zero(),
                (Err(_), true) => U256::MAX,
            })?;

        Ok(OpcodeResult::Continue)
    }
}
```

Gas constants in `crates/vm/levm/src/gas_cost.rs:27-41`:
`SIGNEXTEND = 5`, `BYTE = 3`, `SHL = 3`, `SHR = 3`, `SAR = 3`.
Canonical schedule.

Three convergence-relevant observations:

1. **`u8::try_from(shift_amount)`** rejects every shift > 255.
   For SHL/SHR, `Err(_)` → `U256::zero()`. For SAR, the match
   on `(Err(_), bit_255)` returns `U256::MAX` for negative values
   and `U256::zero()` for non-negative — same as the explicit
   saturation branch in geth/erigon.
2. **`u8::try_from(256_u256)` returns `Err`**, so `shift = 256`
   is correctly handled. Same as besu's `>= 256` and revm's
   `< 256`.
3. **SAR's negative-shift idiom `!(!value >> shift)`**: for
   negative `value`, `!value` flips all bits (now in 0..2^255-1),
   logical right shift by `shift` zero-fills high bits, then
   `!` flips back — producing one-fill on the high bits. This is
   the standard "unsigned shift then complement-trick" arithmetic
   shift. Equivalent to revm's `arithmetic_shr` and geth's `SRsh`.

SIGNEXTEND `x == 31` edge: when `x == 31`, the bit-set path
computes `value |= U256::MAX << 256`. The underlying U256 (from
ethrex's `ethrex_common`/`ethereum_types` shim) implements `<<`
with modular semantics — `MAX << 256 == 0` — so
`value | 0 = value` (pass-through). The bit-clear path is
guarded by `else if x != 31` to skip the `(U256::one() << 256) - 1`
mask computation entirely. Both branches collapse to the
canonical `b >= 31 → no-op` semantics.

### nethermind

nethermind's handlers split across two files: SIGNEXTEND/BYTE in
`Nethermind.Evm/Instructions/EvmInstructions.Math1Param.cs`,
and SHL/SHR/SAR in
`Nethermind.Evm/Instructions/EvmInstructions.Shifts.cs`. SHL/SHR
share a generic `InstructionShift<TGasPolicy, TOpShift>`; SAR
has its own `InstructionSar` because the saturation branch
needs sign awareness.

```csharp
// EvmInstructions.Math1Param.cs:117-144 (BYTE)
public static EvmExceptionType InstructionByte<TGasPolicy, TTracingInst>(...)
{
    TGasPolicy.Consume(ref gas, GasCostOf.VeryLow);

    if (!stack.PopUInt256(out UInt256 a)) goto StackUnderflow;
    Span<byte> bytes = stack.PopWord256();

    // If the position is out-of-range, push zero.
    if (!a.IsUint64 || a.u0 >= 32) {
        return stack.PushZero<TTracingInst>();
    }

    // PopWord256 always returns 32 bytes and we've just checked a.u0 < 32.
    return stack.PushByte<TTracingInst>(
        Unsafe.Add(ref MemoryMarshal.GetReference(bytes), (nint)a.u0));

StackUnderflow:    return EvmExceptionType.StackUnderflow;
}

// EvmInstructions.Math1Param.cs:151-189 (SIGNEXTEND)
public static EvmExceptionType InstructionSignExtend<TGasPolicy>(...)
{
    TGasPolicy.Consume(ref gas, GasCostOf.Low);

    if (!stack.PopUInt256(out UInt256 a)) goto StackUnderflow;
    if (a >= BigInt32) {
        // Out-of-range index: no extension needed, value already on top.
        if (!stack.EnsureDepth(1)) goto StackUnderflow;
        return EvmExceptionType.None;
    }

    int position = 31 - (int)a;
    Span<byte> bytes = stack.PeekWord256();
    sbyte sign = (sbyte)bytes[position];

    if (sign >= 0) {
        BytesZero32.AsSpan(0, position).CopyTo(bytes[..position]);
    } else {
        BytesMax32.AsSpan(0, position).CopyTo(bytes[..position]);
    }

    return EvmExceptionType.None;
StackUnderflow:    return EvmExceptionType.StackUnderflow;
}

// EvmInstructions.Shifts.cs:53-76 (SHL/SHR generic)
public static EvmExceptionType InstructionShift<TGasPolicy, TOpShift, TTracingInst>(...)
{
    TGasPolicy.Consume(ref gas, TOpShift.GasCost);

    if (!stack.PopUInt256(out UInt256 a, out UInt256 b)) goto StackUnderflow;

    // Direct limb access avoids the full 256-bit vector compare the JIT emits for `a >= 256`.
    if (!a.IsUint64 || a.u0 >= 256) {
        return stack.PushZero<TTracingInst>();
    }

    TOpShift.Operation(in a, in b, out UInt256 result);
    return stack.PushUInt256<TTracingInst>(in result);
StackUnderflow:    return EvmExceptionType.StackUnderflow;
}

// EvmInstructions.Shifts.cs:93-122 (SAR)
public static EvmExceptionType InstructionSar<TGasPolicy, TTracingInst>(...)
{
    TGasPolicy.Consume(ref gas, GasCostOf.VeryLow);

    if (!stack.PopUInt256(out UInt256 a, out UInt256 b)) goto StackUnderflow;

    // If the shift amount is 256 or more, the result depends solely on the sign of the value.
    if (!a.IsUint64 || a.u0 >= 256) {
        return As<UInt256, Int256>(ref b).Sign >= 0
            ? stack.PushZero<TTracingInst>()
            : stack.PushSignedInt256<TTracingInst>(in Int256.MinusOne);
    }

    As<UInt256, Int256>(ref b).RightShift((int)a, out Int256 result);
    return stack.PushUInt256<TTracingInst>(in As<Int256, UInt256>(ref result));
StackUnderflow:    return EvmExceptionType.StackUnderflow;
}

// OpShl / OpShr (lines 128-154)
public struct OpShl : IOpShift {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => result = b << (int)a.u0;
}
public struct OpShr : IOpShift {
    public static void Operation(in UInt256 a, in UInt256 b, out UInt256 result)
        => result = b >> (int)a.u0;
}
```

Saturation predicate: `!a.IsUint64 || a.u0 >= 256` —
short-circuit-evaluated. `a.IsUint64` checks limbs `u1`, `u2`,
`u3` are zero; if so, `a.u0` is the only relevant limb. Then
`a.u0 >= 256` rejects shifts of 256 or more. For BYTE the
boundary is `>= 32`; for SIGNEXTEND `>= BigInt32 = 32`; for
SHL/SHR/SAR `>= 256`. All canonical.

SAR uses `As<UInt256, Int256>(ref b)` (a zero-copy
reinterpretation of the same memory as a signed two's-complement
Int256), then `.RightShift((int)a, out Int256 result)`. This is
the native arithmetic-shift implementation in Nethermind.Int256.
Equivalent to revm's `arithmetic_shr`, geth's `SRsh`, and
ethrex's `!(!v >> s)` idiom.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent
finding.

| Hypothesis                                              | geth                             | besu                                  | erigon                          | revm                              | ethrex                                    | nethermind                                |
|---------------------------------------------------------|----------------------------------|---------------------------------------|---------------------------------|-----------------------------------|-------------------------------------------|-------------------------------------------|
| H1: gas/stack (5/3/3/3/3, all 2/1)                      | `params.LowGas/VeryLow`          | `getLowTierGas/VeryLowTier`           | inherits geth                   | `gas!(LOW)/VERYLOW`               | `gas_cost::SIGNEXTEND/BYTE/SHL/SHR/SAR`   | `GasCostOf.Low/VeryLow`                   |
| H2: u256→shift saturation                               | `LtUint64(256)/GtUint64(N)`      | `size > 4` post-trim, `>= 256`        | same as geth (boundary differs) | `as_usize_saturated! < 256`       | `u8::try_from`                            | `!a.IsUint64 \|\| a.u0 >= 256`            |
| H3: SAR(256, x) source-level boundary                   | `GtUint64(256)` → `SRsh(.., 256)`| `>= 256` → saturation                 | `GtUint64(255)` → saturation    | `< 256` else U256::ZERO/MAX       | `u8::try_from(256) = Err` → 0/MAX         | `>= 256` → 0/`MinusOne`                   |
| H4: ethrex shift-Err saturation                         | n/a                              | n/a                                   | n/a                             | n/a                               | `(Err, false)` 0; `(Err, true)` MAX       | n/a                                       |
| H5: SIGNEXTEND b >= 31 pass-through                     | `ExtendSign` early-return        | `value0Value >= 31` → push value1     | inherits geth                   | `if ext < U256::from(31)` skip    | `match _ => value` arm                    | `if (a >= BigInt32) return None`          |
| H5: SIGNEXTEND b < 31 work                              | `ExtendSign(num, &back)`         | byte fill loop                        | same                            | mask + OR/AND                     | mask + OR/AND with `x != 31` guard        | byte fill loop                            |
| H6: BYTE high-end indexing                              | `holiman.Byte(&th)` (`31 - i`)   | `pos = index - 32 + size`             | same                            | `op2.byte(31 - o1)`               | `value.byte(31 - x)`                      | direct `bytes[(int)a.u0]` of 32-byte BE   |
| H6: BYTE index >= 32                                    | `Byte` returns 0 internally      | `pos >= size \|\| pos < 0` → empty    | same                            | `else U256::ZERO`                 | `_ => U256::zero()`                       | `if (a.u0 >= 32) PushZero`                |
| H6: BYTE u256-MAX index                                 | handled in `Byte`                | `size > 1` post-trim → empty          | same                            | `as_usize_saturated!` then `>= 32`| `usize::try_from` Err → 0                 | `!a.IsUint64` short-circuits              |
| H7: SAR negative-shift (x = -1, shift = 1)              | `SRsh(value, 1)`                 | shiftRight + ALL_BITS OR-fill         | same                            | `arithmetic_shr(1)`               | `!(!value >> 1)`                          | `Int256.RightShift(1)`                    |
| H8: Osaka delta                                         | none                             | none                                  | none                            | none                              | none                                      | none                                      |

## Empirical tests

### Test S1: SHL identity

Bytecode: `60 01 60 00 1B 00` (PUSH1 1, PUSH1 0, SHL, STOP).
Stack → SHL pops `(shift = 0, value = 1)` → push 1.

All six clients: stack top = `1`. Gas: `3 + 3 + 3 = 9`.

### Test S2: SHL high-bit drops out

Bytecode: PUSH1 0x01, then push `2^255`, then SHL, STOP.
SHL pops `(shift = 1, value = 2^255)` → `value << 1` = `2^256` →
truncated to 0.

All six clients: 0.

### Test S3: SHL boundary exactly 256

Bytecode: PUSH1 0x01, then push 0x100 (256), then SHL, STOP.
SHL pops `(shift = 256, value = 1)`.

- geth/erigon: `LtUint64(256)` is false → `value.Clear()` → 0.
- besu: `size > 4` is false; `shiftAmountInt = 256`; `>= 256` → push EMPTY (0).
- revm: `as_usize_saturated!(256) = 256`; `256 < 256` false → `U256::ZERO`.
- ethrex: `u8::try_from(256_u256)` → Err → `U256::zero()`.
- nethermind: `a.u0 = 256`; `>= 256` → `PushZero`.

All six: 0.

### Test S4: SHL with shift = u256::MAX

Bytecode: PUSH1 0x01, PUSH32 `0xFF...FF`, SHL.

- geth/erigon: `LtUint64(256)` is false → 0.
- besu: `shiftAmount.size() > 4` (32 bytes) and trim doesn't reduce
  it (all bytes 0xFF) → push EMPTY (0). Note: this exercises the
  `size > 4` post-trim short-circuit.
- revm: `as_usize_saturated!(MAX) = usize::MAX`; `usize::MAX < 256`
  false → 0.
- ethrex: `u8::try_from(MAX)` → Err → 0.
- nethermind: `!a.IsUint64` → true → `PushZero`.

All six: 0.

### Test A1: SAR identity (negative)

Bytecode: push -1 (`0xFF...FF`), push 0, SAR.

- geth: `GtUint64(256)` false → `SRsh(MAX, 0)` → MAX (no shift).
- erigon: `GtUint64(255)` false → same.
- besu: `shiftAmountInt = 0`, `< 256` → `value.shiftRight(0)` =
  value, then OR-fill `ALL_BITS << 256 = ALL_BITS << 256` —
  besu's tuweni `Bytes32.shiftLeft(256)` returns all-zero
  Bytes32 (shift-by-width yields zero-out), so OR-fill is no-op.
  Result: MAX.
- revm: `arithmetic_shr(0)` = MAX.
- ethrex: `(Ok(0), true)` → `!(!MAX >> 0) = !(0 >> 0) = !0 = MAX`.
- nethermind: `Int256.RightShift(0) = MAX`.

All six: `0xFF...FF`.

### Test A2 (priority): SAR(shift = 256, value = -1)

Bytecode: push -1, push 0x100 (256), SAR.

- geth: `GtUint64(256)` false (256 is not strictly greater than
  256) → falls through to `SRsh(MAX, 256)`. holiman/uint256
  `SRsh(value, 256)` for negative `value` → `SetAllOne()` =
  MAX. Result: MAX.
- erigon: `GtUint64(255)` true → saturation branch. `value.Sign() < 0`
  → `SetAllOne()` = MAX. Result: MAX.
- besu: `shiftAmountInt = 256` >= 256 → `negativeNumber` true →
  push ALL_BITS = MAX.
- revm: `as_usize_saturated!(256) = 256`; `256 < 256` false →
  `op2.bit(255)` true → MAX.
- ethrex: `u8::try_from(256_u256)` → Err; bit(255) true →
  `(Err(_), true)` → MAX.
- nethermind: `a.u0 = 256` ≥ 256 → `Sign < 0` → push `MinusOne`
  = MAX.

All six: MAX. **The geth/erigon source-level boundary asymmetry
produces no observable difference.** ✓

### Test A3: SAR(shift = 256, value = 1)

Same as A2 but value = 1 (non-negative).

- geth: `SRsh(1, 256)`. `holiman.SRsh` for non-negative delegates
  to `Rsh(1, 256)`. `Rsh(x, 256)` returns 0 (Go shift-by-width
  semantics). Result: 0.
- erigon: saturation, `Sign >= 0` → `Clear()` = 0.
- All six: 0.

### Test B1: BYTE identity

Bytecode: push `0xFF00...00` (high byte 0xFF, rest 0), push 0, BYTE.
BYTE(0, val) returns the most-significant byte.

All six clients: 0xFF.

### Test B2: BYTE out-of-range index

Bytecode: push MAX, push 0x20 (32), BYTE.

All six clients: 0.

### Test B3 (priority): BYTE with u256::MAX index

Bytecode: push MAX, push MAX, BYTE.

- geth: `holiman.Byte(&th)` checks `th.LtUint64(32)` → false → zeroes value.
- besu: `trimmedOffset.size() > 1` (32 bytes after trim, all FF) → empty.
- revm: `as_usize_saturated!(MAX) = usize::MAX`; `< 32` false → 0.
- ethrex: `usize::try_from(MAX)` Err on 32-bit / `_ => U256::zero()` arm.
- nethermind: `!a.IsUint64` short-circuits → PushZero.

All six: 0.

### Test X1: SIGNEXTEND identity

Bytecode: push 0x7F (127), push 0 (b=0, 1 byte at low end), SIGNEXTEND.
The byte at position 0 (lowest byte) is 0x7F = 0b01111111, top
bit clear → no sign extension.

All six clients: 0x7F.

### Test X2: SIGNEXTEND with negative byte

Bytecode: push 0x80 (128), push 0, SIGNEXTEND.
The byte at position 0 has top bit set → sign-extend.

All six clients: `0xFF...FF80`.

### Test X3 (priority): SIGNEXTEND(b = 31)

Bytecode: push MAX, push 0x1F (31), SIGNEXTEND.
b == 31 → no-op pass-through.

- geth: `ExtendSign` early-return on back >= 31 → MAX.
- besu: `value0Value = 31 >= 31` → push value1 unchanged → MAX.
- erigon: same as geth → MAX.
- revm: `if ext < U256::from(31)` is false → skip → MAX.
- ethrex: `match _ => value` → MAX. Edge note: even if `Ok(31)`
  matched and entered the work block, `value.bit(8*31+7) = bit(255)`
  would be true, computing `value |= U256::MAX << 256 = value | 0
  = value` (pass-through). The match condition `x < 32` includes
  31, but the result is the same.
- nethermind: `a >= BigInt32 = 32` is false (a = 31, not 32);
  drops to position computation: `position = 31 - 31 = 0`; sign
  byte at position 0 is 0xFF → fill bytes[0..0] which is empty
  span → no change → MAX.

All six: MAX.

### Test X4 (priority): SIGNEXTEND(b = u256::MAX)

Bytecode: push MAX, push MAX, SIGNEXTEND.

- geth: `ExtendSign` internal handles back > 31 → no-op.
- besu: `value0.size() > 1` after trim (32 bytes, all FF) → push value1 unchanged.
- erigon: same.
- revm: `ext < U256::from(31)` false → no-op.
- ethrex: `usize::try_from(MAX)` Err on 32-bit → `_ => value` arm.
- nethermind: `a >= BigInt32` true → no extension.

All six: MAX (pass-through).

## Conclusion

No semantic divergence identified across SIGNEXTEND, BYTE, SHL,
SHR, SAR at the Prague/Osaka (Fusaka EL) target across all six
audited clients. Six distinct u256→shift-count saturation idioms
(`LtUint64`/`GtUint64` predicates on holiman/uint256, post-trim
`size > 4` gate plus `>= 256` Java int compare in besu, native
`UInt256` direct-limb compare in nethermind, `as_usize_saturated!`
+ `< 256` in revm, `u8::try_from` match-arm dispatch in ethrex)
all reduce to the same observable behaviour on the entire u256
input space. The geth/erigon `SAR` source-level boundary
asymmetry (`GtUint64(256)` vs `GtUint64(255)`) is observationally
equivalent because holiman/uint256's `SRsh(value, 256)` returns
`0` for non-negative `value` and `2^256 - 1` for negative
`value` — exactly matching the saturation result.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to these five opcodes. CLZ (`0x1E`) is the
only new Osaka opcode in the bitwise-shift band and is gated
separately (revm `check!(.., OSAKA)`, ethrex `OpClzHandler`),
out of scope here.

Priority fuzzing probes: `SAR(shift = 256, x = -1)` (exercises
the geth/erigon source-level boundary divergence — both must
return MAX); `SAR(shift = 256, x = 1)` (must return 0); `SHL
(shift = 2^256 - 1, x = 1)` (exercises every client's u256→shift
decoder — must return 0); `SIGNEXTEND(b = 31, x = 2^255)`
(exercises ethrex's shift-by-256 edge in the bit-set path); and
`BYTE(index = 2^256 - 1, x = MAX)` (exercises every client's
u256→byte-index decoder — must return 0).

## Empirical anchor

`probe/check_shift_band.go` runs against geth's vendor tree via
`runtime.Execute`. Each test is encoded as
`PUSH32 <value>, PUSH32 <opArg>, <op>, PUSH1 0, MSTORE, PUSH1 32,
PUSH1 0, RETURN`, so the post-op stack top is MSTORE'd to memory
offset 0 and the 32-byte big-endian result lands in returndata.
Per-frame bookkeeping is `2 × PUSH32 (3) + OP + PUSH1 0 (3) +
MSTORE (3 + 3 mem-expand for 1 word) + PUSH1 32 (3) + PUSH1 0 (3)
+ RETURN (0)` = 21 + OP_GAS, which the probe asserts on every
test (24 gas for VeryLow ops, 26 gas for SIGNEXTEND).

  * **H1 constants**: `vm.GasFastStep == 5` (SIGNEXTEND),
    `vm.GasFastestStep == 3` (BYTE / SHL / SHR / SAR).
  * **S1 / S2 / S3 / S4** SHL: `SHL(0, 1) = 1`,
    `SHL(1, 2^255) = 0` (high bit drops), `SHL(256, 1) = 0`
    (boundary saturation), `SHL(u256::MAX, 1) = 0` (decoder
    saturation).
  * **SHR sanity**: `SHR(2, 8) = 2`, `SHR(256, MAX) = 0`.
  * **A1 / A2 / A3** SAR — the priority cases: `SAR(0, -1) = MAX`,
    `SAR(256, -1) = MAX` (geth's `GtUint64(256)` source-level
    boundary asymmetry must converge with erigon's `GtUint64(255)`
    — both produce MAX because `holiman.SRsh(MAX, 256)` triggers
    the `SetAllOne()` branch for negative values), and
    `SAR(256, 1) = 0`. Also `SAR(257, -1) = MAX`,
    `SAR(MAX, -1) = MAX`, `SAR(MAX, 1) = 0`,
    `SAR(1, -1) = MAX` (sign carries through arithmetic shift).
  * **B1 / B2 / B3** BYTE: `BYTE(0, 0xFF00…00) = 0xFF` (high-end
    indexing), `BYTE(31, 0xAB) = 0xAB` (LSB at index 31),
    `BYTE(32, MAX) = 0` (out-of-range), `BYTE(MAX, MAX) = 0`
    (decoder saturation).
  * **X1 / X2 / X3 / X4** SIGNEXTEND: `SIGNEXTEND(0, 0x7F) = 0x7F`
    (top bit clear, no extend), `SIGNEXTEND(0, 0x80) = 0xFF…FF80`
    (sign-extend), `SIGNEXTEND(31, MAX) = MAX` (b ≥ 31
    pass-through — the priority ethrex `x == 31` shift-by-256
    edge), `SIGNEXTEND(MAX, MAX) = MAX` (decoder saturation),
    `SIGNEXTEND(31, 2^255) = 2^255` (the explicit ethrex bit-set
    edge case from H5: `value | (MAX << 256)` must collapse to
    `value`), `SIGNEXTEND(1, 0x80FF) = 0xFF…FF80FF` (sign carry
    from byte 1).
  * **shift=255 boundary**: `SHL(255, 1) = 2^255`,
    `SHR(255, MAX) = 1`, `SAR(255, -1) = MAX`,
    `SAR(255, 1) = 0` — the largest in-range shift values, last
    before saturation.

30 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end, so the gas totals also confirm
each opcode's tier assignment in `core/vm/jump_table.go` (3 gas
for VeryLow, 5 gas for Low) — every test reports `bookkeep + OP`
gas, with no surprises. The geth-vs-erigon `SAR(256, x)`
boundary asymmetry is empirically harmless: both the
`SRsh(value, 256)` fall-through path (geth) and the explicit
saturation branch (erigon) produce identical MAX/0 results for
the negative/non-negative cases.
