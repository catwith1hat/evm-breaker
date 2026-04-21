# Item #78 — LT / GT / SLT / SGT / EQ / ISZERO / AND / OR / XOR / NOT at Prague

Audit date: **2026-04-21**. Cross-client consensus audit of the comparison
and bitwise-logic opcode band (0x10-0x19, excluding BYTE 0x1A / SHL 0x1B /
SHR 0x1C / SAR 0x1D / SIGNEXTEND 0x0B covered in item #76) across six
Ethereum execution clients at Prague: go-ethereum, erigon, besu,
nethermind, ethrex (LEVM), reth/revm.

## Scope & gas

| Opcode  | Byte | Stack (pre) → (post)              | Base gas | Tier    | EIP      |
|---------|------|-----------------------------------|----------|---------|----------|
| LT      | 0x10 | `[a,b] → [a < b  ? 1 : 0]`        | 3        | VeryLow | Frontier |
| GT      | 0x11 | `[a,b] → [a > b  ? 1 : 0]`        | 3        | VeryLow | Frontier |
| SLT     | 0x12 | `[a,b] → [a <ₛ b ? 1 : 0]`        | 3        | VeryLow | Frontier |
| SGT     | 0x13 | `[a,b] → [a >ₛ b ? 1 : 0]`        | 3        | VeryLow | Frontier |
| EQ      | 0x14 | `[a,b] → [a == b ? 1 : 0]`        | 3        | VeryLow | Frontier |
| ISZERO  | 0x15 | `[a]   → [a == 0 ? 1 : 0]`        | 3        | VeryLow | Frontier |
| AND     | 0x16 | `[a,b] → [a & b]`                 | 3        | VeryLow | Frontier |
| OR      | 0x17 | `[a,b] → [a | b]`                 | 3        | VeryLow | Frontier |
| XOR     | 0x18 | `[a,b] → [a ^ b]`                 | 3        | VeryLow | Frontier |
| NOT     | 0x19 | `[a]   → [~a]`                    | 3        | VeryLow | Frontier |

All ten opcodes are Prague-stable. No Pectra EIP modifies this family.
Gas has not changed since Frontier. No memory/state/host interaction.

Semantics (yellow paper):

- **LT/GT** — unsigned u256 compare.
- **SLT/SGT** — two's-complement signed compare. Bit 255 is the sign bit;
  `MIN_NEG = 0x80..00 = -2^255`, `MAX_POS = 0x7F..FF = 2^255 - 1`, and
  `MAX_U256 = 0xFF..FF = -1` in signed form.
- **EQ** — exact 256-bit bytewise equality.
- **ISZERO** — returns 1 iff value is exactly zero.
- **AND/OR/XOR/NOT** — bitwise operations; NOT is one's-complement of u256.

## 11-surface audit

### Per-client implementation table

| Client      | LT / GT / EQ / ISZERO | SLT / SGT | AND / OR / XOR / NOT |
|-------------|----------------------|-----------|----------------------|
| go-ethereum | `instructions.go:84-130` all via holiman `Lt/Gt/Eq/IsZero` with `SetOne()`/`Clear()` on `y` | `instructions.go:99-121` `x.Slt(y)`/`x.Sgt(y)` (holiman internal sign dispatch) | `instructions.go:140-172` `y.And(&x,y)`/`y.Or(&x,y)`/`y.Xor(&x,y)`/`x.Not(x)` (all holiman in-place) |
| erigon      | identical to geth `instructions.go:120-170` (plus `stLt`/`stGt`/etc. trace helpers) | identical to geth | identical to geth |
| besu        | `LtOperation.java` / `GtOperation.java`: `trimLeadingZeros().compareTo()` returning `BYTES_ONE` / `Bytes.EMPTY`; `EqOperation.java`: `firstNonZeroIndex(a/b)` then `Arrays.equals(a, nonZeroA, a.length, b, nonZeroB, b.length)` returning `UInt256.ONE` / `UInt256.ZERO`; `IsZeroOperation.java`: `trimLeadingZeros().size() == 0 ? BYTES_ONE : Bytes.EMPTY` | `SLtOperation.java` / `SGtOperation.java`: build `BigInteger` from each operand — **signed constructor `new BigInteger(bytes)` only when `size == 32`; unsigned `new BigInteger(1, bytes)` when `size < 32`** — then `compareTo() < 0` / `> 0` | `AndOperation.java`: `value0.and(value1)`; `OrOperation.java`: `value0.or(value1)`; `XorOperation.java`: `value0.xor(value1)`; `NotOperation.java`: `Bytes32.leftPad(frame.popStackItem()).not()` — **32-byte left-pad before complement** |
| nethermind  | `EvmInstructions.Bitwise.cs` `OpBitwiseEq` (`a == b ? Vector256<byte>(0,…,0,1) : default`); `EvmInstructions.Math1Param.cs:83-109` `OpIsZero` (`value == default ? OpBitwiseEq.One : default`); `EvmInstructions.Math2Param.cs:208-238` `OpLt`/`OpGt` via `UInt256` compare | `Math2Param.cs:240-260` `OpSLt`/`OpSGt` via `As<UInt256,Int256>(a).CompareTo(As<UInt256,Int256>(b))` | `Bitwise.cs` `OpBitwiseAnd`/`OpBitwiseOr`/`OpBitwiseXor` via `Vector256.BitwiseAnd/BitwiseOr/Xor`; `Math1Param.cs` `OpNot` via `Vector256.OnesComplement` — **SIMD 256-bit single-instruction path on x86/ARM** |
| revm        | `bitwise.rs` `lt`/`gt`: `U256::from(bool)` from `op1 < *op2`; `eq`: `U256::from(op1 == *op2)`; `iszero`: `U256::from(op1.is_zero())` | `slt`/`sgt` in `bitwise.rs` use `i256_cmp(&op1, op2) == Ordering::Less` / `> Ordering::Equal` — `i256_cmp` compares sign-dispatch then value | `bitand`/`bitor`/`bitxor`/`not` in `bitwise.rs`: direct Rust operators `*op2 = op1 & *op2` / `\|` / `^` / `! value` on `U256` |
| ethrex      | `opcode_handlers/bitwise_comparison.rs:27-120` `OpLtHandler` (`((lhs < rhs) as u64).into()`), `OpGtHandler` (`((lhs > rhs) as u64).into()`), `OpEqHandler` (`((lhs == rhs) as u64).into()`), `OpIsZeroHandler` (`(value.is_zero() as u64).into()`) | `OpSLtHandler`/`OpSGtHandler` in `bitwise_comparison.rs:75-110`: **explicit sign dispatch** — `let lhs_sign = lhs.bit(255); let rhs_sign = rhs.bit(255);` then match on `(lhs_sign, rhs_sign)` with same-sign fallthrough `(lhs < rhs) as u64` (two's-complement monotonicity) | `OpAndHandler`/`OpOrHandler`/`OpXorHandler`/`OpNotHandler` in `bitwise_comparison.rs:140-198`: Rust operators on ethrex `U256` — `lhs & rhs`, `lhs \| rhs`, `lhs ^ rhs`, `!value` |

### Boolean-return encoding surface

All ten opcodes produce a u256 where "true" = `0x0..01` and "false" =
`0x0..00`. Each client encodes this differently, and the encoding has a
slight performance/space footprint but is observationally equivalent:

| Client      | True encoding                         | False encoding | Notes |
|-------------|---------------------------------------|----------------|-------|
| geth/erigon | `y.SetOne()` on in-place holiman      | `y.Clear()`    | Reuses second operand slot |
| besu        | `BYTES_ONE` constant `Bytes.of((byte)1)` — note single byte, not 32 | `Bytes.EMPTY`  | Framework pushes 32-byte-padded value on stack |
| nethermind  | `Vector256<byte>(0,0,…,0,0x01)`       | `default`      | 256-bit SIMD marker; `OpBitwiseEq.One` reused |
| revm        | `U256::from(bool)`                    | `U256::ZERO`   | `From<bool>` maps `true→1`, `false→0` |
| ethrex      | `((bool as u64) as U256)`             | `U256::zero()` | Cast via `as u64` then into U256 |

### SLT / SGT signed-compare surface

Five distinct encodings. All five yield equivalent output by the yellow
paper's two's-complement signed-compare semantics. Key correctness
observation: **for same-sign values, unsigned u256 compare preserves signed
order** (two's-complement monotonicity). Only cross-sign pairs require a
sign-bit override.

| Client | Encoding |
|--------|----------|
| geth/erigon | `x.Slt(y)` / `x.Sgt(y)` — holiman internal does sign-aware compare via XOR of top bits then unsigned compare |
| besu | Build `BigInteger` per operand: **if `size == 32` use signed ctor `new BigInteger(bytes)`; if `size < 32` use unsigned ctor `new BigInteger(1, bytes)`**. Then `compareTo`. The size check is critical — pre-trimmed 31-byte values never have a sign bit to interpret, so they are always non-negative. |
| nethermind | `As<UInt256,Int256>(ref a).CompareTo(As<UInt256,Int256>(ref b))` — bitwise reinterpret-cast UInt256 → Int256 (a custom struct) which implements signed CompareTo |
| revm | `i256_cmp(&op1, op2)` in `i256.rs`: switches on `(i256_sign(a), i256_sign(b))` — if signs differ, the negative is smaller; if signs match, unsigned compare (two's-complement preserves order within each sign class) |
| ethrex | `lhs.bit(255)` / `rhs.bit(255)` explicit sign extraction, `match (lhs_sign, rhs_sign)`: `(false,true)→false` (lhs pos, rhs neg → lhs > rhs), `(true,false)→true` (lhs neg, rhs pos → lhs < rhs), otherwise `(lhs < rhs)` unsigned |

**Correctness proof for "same-sign unsigned compare preserves signed
order":** Within positive values (sign bit 0), the u256 representation is
identical to the signed representation, and unsigned compare is trivially
signed-compare. Within negative values (sign bit 1), `−a = 2^256 − a` in
u256, so the mapping is a strictly monotonic decreasing transform; but
both operands are transformed the same way, so their u256 order equals
their signed-value order. Example: `-1 = 0xFF..FF` (larger u256) >
`-2 = 0xFF..FE` (smaller u256), and indeed `-1 > -2` in signed.
All five encodings rely on this property implicitly or explicitly.

### EQ leading-zero optimization surface (besu)

besu's `EqOperation.java` does a **firstNonZeroIndex(a)** scan on each
operand and then compares only the non-zero suffixes:

```java
final int nonZeroA = firstNonZeroIndex(a);
final int nonZeroB = firstNonZeroIndex(b);
result = (a.length - nonZeroA == b.length - nonZeroB
          && Arrays.equals(a, nonZeroA, a.length, b, nonZeroB, b.length))
         ? UInt256.ONE : UInt256.ZERO;
```

All other clients compare full 32-byte representations. besu's approach
is observationally equivalent: two u256 values are equal iff their
full representations are equal, iff their leading-zero-trimmed suffixes
are equal with matching trimmed length.

Fuzzing target: values with differing leading-zero widths. E.g.
`EQ(0x0000..01, 0x00..01)` — besu's code path trims both to 1 byte each;
all other clients compare 32 bytes byte-by-byte.

### NOT left-pad surface (besu)

besu's `NotOperation.java`:

```java
final Bytes value = Bytes32.leftPad(frame.popStackItem()).not();
frame.pushStackItem(value);
```

The `Bytes32.leftPad` call is a safeguard for the case where the popped
value is stored in compressed (non-32-byte) form. After left-padding to 32
bytes, `not()` produces a full 32-byte complement. Other clients' u256
types inherently carry 256 bits of state, so no padding is needed.

Fuzzing target: `NOT(0)` (result = MAX_U256). besu's code path creates a
`Bytes32.leftPad` of 0, then `.not()` → `0xFF..FF`. Others compute
`!U256::zero()` or `Vector256.OnesComplement(default)` directly.

### nethermind SIMD distinctiveness

nethermind is the only client using hardware SIMD for this opcode family:

```csharp
// EvmInstructions.Bitwise.cs
struct OpBitwiseAnd : IOpBitwise {
    static Word Operation(in Word a, in Word b) => Vector256.BitwiseAnd(a, b);
}
struct OpBitwiseOr  : IOpBitwise { … Vector256.BitwiseOr … }
struct OpBitwiseXor : IOpBitwise { … Vector256.Xor … }
struct OpBitwiseEq  : IOpBitwise {
    static readonly Word One = Vector256.Create(
        (byte)0,0,0,0, 0,0,0,0, 0,0,0,0, 0,0,0,0,
        0,0,0,0, 0,0,0,0, 0,0,0,0, 0,0,0,1);
    static Word Operation(in Word a, in Word b) => a == b ? One : default;
}

// EvmInstructions.Math1Param.cs
struct OpNot    : IOpMath1Param { … Vector256.OnesComplement(value) … }
struct OpIsZero : IOpMath1Param {
    static Word Operation(in Word value) =>
        value == default ? OpBitwiseEq.One : default;
}
```

Net effect: AND/OR/XOR/NOT/ISZERO/EQ each compile to a single 256-bit
AVX2 instruction on x86 hardware (or two 128-bit NEON ops on ARM).
Divergence risk: none, because Vector256 semantics are bit-for-bit
equivalent to scalar 256-bit AND/OR/XOR/NOT.

### u256 compare/bitwise library table

| Client | u256 library | Compare/bitwise primitives |
|--------|--------------|----------------------------|
| geth/erigon | `github.com/holiman/uint256` | `Lt/Gt/Slt/Sgt/Eq/IsZero/And/Or/Xor/Not` (in-place on 4×u64 array) |
| besu | Java `org.apache.tuweni.bytes.Bytes` / `Bytes32` + `java.math.BigInteger` for signed compare | `compareTo` on trimmed bytes; `BigInteger.compareTo` for SLT/SGT; `Bytes.and/or/xor/not` element-wise |
| nethermind | `Nethermind.Int256.UInt256` (struct with 4×u64) plus `Vector256<byte>` SIMD view | `==`, `<`, `>`, `Vector256.BitwiseAnd/Or/Xor/OnesComplement`, `As<UInt256,Int256>` reinterpret for signed compare |
| revm | `alloy-primitives::U256` (ruint-based, 4×u64 little-endian) | Rust `<`, `>`, `==`, `is_zero()`, operators `&`/`\|`/`^`/`!`; custom `i256_cmp`/`i256_sign` helpers in `i256.rs` |
| ethrex | `ethrex_common::U256` (re-export of ethereum-types/primitive-types, 4×u64 little-endian) | Rust `<`, `>`, `==`, `is_zero()`, operators `&`/`\|`/`^`/`!`; explicit `.bit(255)` sign check |

### Stack-handling convention

All ten opcodes follow the standard "pop operands, push result" contract:

- LT/GT/SLT/SGT/EQ/AND/OR/XOR: pop 2, push 1 (net −1 stack).
- ISZERO/NOT: pop 1, push 1 (net 0 stack).
- Minimum stack depth checks enforced uniformly via each client's
  preflight (geth/erigon `minStack`/`maxStack`, besu `stackUnderflow`,
  nethermind `stackGuard`, revm/ethrex `require_stack!`).

No divergence in stack-underflow/overflow handling.

### Static-context surface

All ten opcodes are read-only pure computation. None of them touch
state, memory, or external hosts. None have EIP-214 STATICCALL
write-protection implications. No divergence possible here.

### Gas-charging surface

All ten opcodes unconditionally charge exactly 3 gas (VeryLow tier).
No dynamic component. Verified in all six clients' gas tables:

- geth: `jump_table.go:289-341` `gasTable[LT..NOT] = GasFastestStep` (3).
- erigon: identical jump table structure.
- besu: `FrontierGasCalculator.java` — all ten map to `getVeryLowTierGasCost() = 3L`.
- nethermind: `EvmInstructions.Math*.cs` all pass `GasCostOf.VeryLow = 3`.
- revm: `bitwise.rs` — `gas!(interpreter, VERYLOW)` at top of each handler.
- ethrex: `OpCostAdjuster` constants `VERYLOW = 3` applied uniformly.

### Exit-code surface

All ten opcodes return normally with no halt, no revert, no invalid-
opcode handling — they cannot fail except by stack underflow or OOG,
both of which are handled by the outer interpreter dispatch. No
divergence.

## Fuzzing vectors

### L1-L6 — LT
- **L1** LT(1, 2) = 1.
- **L2** LT(2, 1) = 0.
- **L3** LT(0, 0) = 0 (equality → false).
- **L4** LT(MAX, 0) = 0 (u256-max is not < 0).
- **L5** LT(0, MAX) = 1.
- **L6** LT(2^255, 2^255 + 1) = 1 (boundary around sign bit).

### G1-G6 — GT (mirror of LT)
- **G1** GT(2, 1) = 1.
- **G2** GT(1, 2) = 0.
- **G3** GT(0, 0) = 0.
- **G4** GT(MAX, 0) = 1.
- **G5** GT(0, MAX) = 0.
- **G6** GT(2^255 + 1, 2^255) = 1.

### SL1-SL8 — SLT (boundary-critical)
- **SL1** SLT(1, 2) = 1 (both positive, unsigned-compatible).
- **SL2** SLT(2, 1) = 0.
- **SL3** SLT(-1, 0) = 1 (`0xFF..FF` vs `0x00..00` — unsigned would give 0; signed gives 1). **Priority** — exercises five distinct sign-dispatch encodings.
- **SL4** SLT(0, -1) = 0.
- **SL5** SLT(MIN_NEG, 0) = 1 (`0x80..00` is most-negative).
- **SL6** SLT(MIN_NEG, MAX_POS) = 1 (`-2^255 < 2^255-1`). **Priority** — exercises cross-sign-class path with extreme operands.
- **SL7** SLT(-2, -1) = 1 (`0xFF..FE < 0xFF..FF` in unsigned too, so same-sign shortcut validates two's-complement-monotonicity).
- **SL8** SLT(-1, -2) = 0.

### SG1-SG6 — SGT (mirror)
- **SG1** SGT(0, -1) = 1.
- **SG2** SGT(-1, 0) = 0.
- **SG3** SGT(MAX_POS, MIN_NEG) = 1.
- **SG4** SGT(MIN_NEG, MAX_POS) = 0.
- **SG5** SGT(-1, -2) = 1 (same-sign-negative pair — tests two's-complement-monotonicity in all five encodings).
- **SG6** SGT(-2, -1) = 0.

### E1-E6 — EQ
- **E1** EQ(5, 5) = 1.
- **E2** EQ(5, 6) = 0.
- **E3** EQ(0, 0) = 1.
- **E4** EQ(MAX, MAX) = 1.
- **E5** EQ(`0x0000..01`, `0x0000..01`) = 1 — exercises besu's **firstNonZeroIndex** optimization (both trim to single-byte `0x01`). **Priority** — differential path for besu vs full-32-byte compare clients.
- **E6** EQ(`0x80..00`, `0x7F..FF`) = 0 (sign-bit boundary).

### Z1-Z5 — ISZERO
- **Z1** ISZERO(0) = 1. **Priority** — trivial but exercises all five bool encodings (geth SetOne, besu BYTES_ONE, nethermind OpBitwiseEq.One Vector256, revm `U256::from(true)`, ethrex `(true as u64).into()`).
- **Z2** ISZERO(1) = 0.
- **Z3** ISZERO(MAX) = 0.
- **Z4** ISZERO(2^255) = 0 (sign bit alone is non-zero).
- **Z5** ISZERO(`0x0000..01`) = 0.

### A1-A5 — AND
- **A1** AND(0xFF, 0x0F) = 0x0F.
- **A2** AND(0, MAX) = 0.
- **A3** AND(MAX, MAX) = MAX.
- **A4** AND(0xAA..AA, 0x55..55) = 0 (alternating bits, all cleared).
- **A5** AND(2^255, MAX) = 2^255 (sign bit only).

### O1-O4 — OR
- **O1** OR(0xF0, 0x0F) = 0xFF.
- **O2** OR(0, MAX) = MAX.
- **O3** OR(0xAA..AA, 0x55..55) = MAX (alternating bits).
- **O4** OR(0, 0) = 0.

### X1-X4 — XOR
- **X1** XOR(0xF0, 0xFF) = 0x0F.
- **X2** XOR(MAX, MAX) = 0 (self-XOR).
- **X3** XOR(0xAA..AA, 0x55..55) = MAX.
- **X4** XOR(0, MAX) = MAX.

### N1-N4 — NOT
- **N1** NOT(0) = MAX. **Priority** — exercises besu's `Bytes32.leftPad(0).not()` path vs others' direct complement.
- **N2** NOT(MAX) = 0.
- **N3** NOT(2^255) = `0x7F..FF` = MAX_POS (signed boundary).
- **N4** NOT(1) = MAX − 1 = `0xFF..FE`.

### P1-P5 — Priority probes
- **P1** SLT(MIN_NEG, MAX_POS) — exercises five distinct SLT sign-handling encodings (holiman internal, besu signed-BigInteger when size==32, nethermind Int256 reinterpret-cast, revm i256_cmp sign-then-value, ethrex bit(255) match).
- **P2** SGT(-1, 0) — cross-sign boundary exercising all five SGT paths; trivially wrong if a client uses unsigned compare.
- **P3** EQ(`0x0000..01`, `0x0000..01`) — besu's firstNonZeroIndex + Arrays.equals suffix-compare vs others' full-32-byte compare.
- **P4** ISZERO(0) — exercises all five bool-true encodings (SetOne / BYTES_ONE / Vector256 marker / `U256::from(true)` / `(true as u64).into()`).
- **P5** NOT(0) — exercises besu's `Bytes32.leftPad` pre-complement normalization vs others' direct `!U256::zero()` / `Vector256.OnesComplement(default)`.

## Status

**No divergence found at the source level across six clients for the
comparison-and-logic opcode family at Prague.** All ten opcodes produce
identical outputs subject to fuzzing verification.

Primary surfaces worth fuzz-verifying:

1. **SLT/SGT sign dispatch** (SL3, SL6, SG3, P1, P2) — five distinct
   encodings (holiman internal, besu signed-BigInteger constructor-gated
   on size==32, nethermind Int256 reinterpret, revm i256_cmp, ethrex
   explicit bit(255) dispatch). Same-sign-negative pairs (SL7, SG5) also
   stress the "unsigned compare preserves signed order within sign class"
   invariant.
2. **EQ leading-zero optimization** (E5, P3) — besu's
   `firstNonZeroIndex` + `Arrays.equals(suffix)` vs full-32-byte compare
   across other five clients; observationally equivalent but a distinct
   code path.
3. **NOT left-pad** (N1, P5) — besu's `Bytes32.leftPad(x).not()` vs
   others' in-place 256-bit complement; the leftPad is defensive and
   should never produce a different result, but if any cryptographic
   subsystem changed Bytes-length invariants it could drift.
4. **nethermind SIMD Vector256** — AND/OR/XOR/NOT/ISZERO/EQ compile to
   single AVX2 (or two NEON) instructions. Known to match scalar
   semantics bit-for-bit, but worth stressing with values that differ
   across all 32 bytes.
5. **Bool-return encoding** (Z1, P4) — five encodings for the `1` and
   `0` push values. Externally-observable as u256 on the stack, so any
   bug here (e.g. pushing a 32-byte `0x00..02` by accident) would
   immediately fork a downstream comparison.
