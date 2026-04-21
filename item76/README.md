# Item #76 — SHL / SHR / SAR / BYTE / SIGNEXTEND at Prague

Audit date: **2026-04-21**. Cross-client consensus audit of the bitwise shift
and single-byte extraction opcode band at Prague, across six EL clients:
go-ethereum, erigon, besu, nethermind, ethrex (LEVM), reth/revm.

## Scope & gas

| Opcode     | Byte | Stack (pre) → (post) | Base gas | Tier    | EIP  |
|------------|------|----------------------|----------|---------|------|
| SIGNEXTEND | 0x0B | `[b, x] → [y]`       | 5        | Low     | Frontier |
| BYTE       | 0x1A | `[i, x] → [y]`       | 3        | VeryLow | Frontier |
| SHL        | 0x1B | `[s, x] → [x<<s]`    | 3        | VeryLow | EIP-145 |
| SHR        | 0x1C | `[s, x] → [x>>s]`    | 3        | VeryLow | EIP-145 |
| SAR        | 0x1D | `[s, x] → [x>>>s]`   | 3        | VeryLow | EIP-145 |

All five are Prague-stable: no EIP in the Pectra set modifies this family.
CLZ (0x1E) is Osaka+ and is out of scope here (already noted in revm as
`check!(.., OSAKA)` and in ethrex as `OpClzHandler`).

Semantics (yellow paper / EIP-145 definition):

- **SIGNEXTEND(b, x):** if `b >= 31`, returns `x` unchanged; otherwise treats
  the byte at position `b` (counted from the low end) as a signed byte and
  sign-extends it into the upper bytes.
- **BYTE(i, x):** returns the byte at position `i` counted **from the high
  end** (MSB = index 0, LSB = index 31), zero-extended; returns `0` when
  `i >= 32`.
- **SHL(s, x):** logical left shift `x << s` truncated mod 2^256; returns
  `0` when `s >= 256`.
- **SHR(s, x):** logical right shift `x >> s` (zero-fill); returns `0` when
  `s >= 256`.
- **SAR(s, x):** arithmetic right shift (sign-fill, treating `x` as two's
  complement); returns `0` if `x` is non-negative and `s >= 256`, returns
  `2^256-1` (all ones) if `x` is negative and `s >= 256`.

## 11-surface audit

### Per-client implementation table

| Client     | SIGNEXTEND | BYTE | SHL | SHR | SAR |
|------------|------------|------|-----|-----|-----|
| go-ethereum | `instructions.go:78-82` `num.ExtendSign(num,&back)` | `instructions.go:168-172` `val.Byte(&th)` | `instructions.go:189-198` `shift.LtUint64(256)` → `Lsh`/`Clear` | `instructions.go:203-211` `shift.LtUint64(256)` → `Rsh`/`Clear` | `instructions.go:217-231` `shift.GtUint64(256)` → saturation branch (by sign) / `SRsh` |
| erigon      | `instructions.go:145-149` identical to geth | `instructions.go:285-289` identical to geth | `instructions.go:316-327` identical to geth (LtUint64(256)) | `instructions.go:328-338` identical to geth (LtUint64(256)) | `instructions.go:344-356` **`shift.GtUint64(255)`** (different boundary from geth's `GtUint64(256)`) |
| besu        | `SignExtendOperation.java` `trimLeadingZeros().toInt()`, size>1 or value>=31 → no-op pass value1 | `ByteOperation.java` `trimLeadingZeros().toInt()`, size>1 → zero; `pos = index-32+size` guard | `ShlOperation.java` `shiftAmount.size()>4` post-trim → zero; else `toInt()` and `>= 256` → zero; else `value.shiftLeft(n)` | `ShrOperation.java` mirrors SHL structure → `value.shiftRight(n)` | `SarOperation.java` checks `get(0) < 0` sign first; saturation returns `ALL_BITS` / `Bytes.EMPTY`; else `value.shiftRight(n)` + OR-fill with `ALL_BITS.shiftLeft(256-n)` when negative |
| nethermind  | `EvmInstructions.Math2Param.cs` (OpSignExtend via generic Math2Param dispatch) | `EvmInstructions.Bitwise.cs` / `Math2Param.cs` (BYTE via generic) | `EvmInstructions.Shifts.cs:53-84` generic `InstructionShift<_, OpShl>` with `a >= 256` → PopLimbo+PushZero; `OpShl` uses `b << (int)a.u0` (limb 0 only) | `InstructionShift<_, OpShr>`; `OpShr` uses `b >> (int)a.u0` | `EvmInstructions.Shifts.cs:100-138` dedicated `InstructionSar`; `a >= 256` → sign-dispatch (`Int256.Sign >= 0` → zero, else `MinusOne`); else `As<UInt256,Int256>(ref b).RightShift((int)a, out result)` |
| ethrex      | `arithmetic.rs:238-268` `OpSignExtendHandler`: `usize::try_from(index)`, `x < 32` guard; bit-set path: `value \|= U256::MAX << (8*(x+1))`; bit-clear path: `x != 31` guard protects mask-shift | `bitwise_comparison.rs:200-222` `OpByteHandler`: `usize::try_from(index)`, `x < 32` → `value.byte(31-x)`; else zero | `bitwise_comparison.rs:224-242` `OpShlHandler`: `u8::try_from(shift)` → shift; `Err` (shift > 255) → zero | `bitwise_comparison.rs:244-262` `OpShrHandler`: symmetric to SHL | `bitwise_comparison.rs:264-284` `OpSarHandler`: match `(u8::try_from(shift), value.bit(255))` → `(Ok, false) ⇒ value >> s`; `(Ok, true) ⇒ !(!value >> s)`; `(Err, false) ⇒ 0`; `(Err, true) ⇒ U256::MAX` |
| revm        | `arithmetic.rs:116-126` `signextend`: `ext < U256::from(31)` guard; `bit_index = 8*ext+7`; `mask = (1<<bit_index)-1`; `x | !mask` or `x & mask` | `bitwise.rs:96-105` `byte`: `o1 = as_usize_saturated!(op1)`; `o1 < 32` → `op2.byte(31-o1)`; else zero | `bitwise.rs:108-117` `shl`: `shift = as_usize_saturated!(op1)`; `shift < 256` → `*op2 << shift`; else zero | `bitwise.rs:120-129` `shr`: symmetric | `bitwise.rs:132-143` `sar`: `shift < 256` → `op2.arithmetic_shr(shift)`; else sign-dispatch on `op2.bit(255)` → `U256::MAX` or `U256::ZERO` |

### SAR boundary divergence surface (geth vs erigon)

geth's `opSAR` uses `if shift.GtUint64(256)` (i.e., `shift > 256`) to take the
saturation branch, meaning `shift == 256` falls through to `SRsh(value,
256)`. erigon's `opSAR` uses `if shift.GtUint64(255)` (`shift >= 256`), so
`shift == 256` takes the saturation branch directly.

Checking holiman/uint256 v1.3.3 at
`uint256.go`:

- `SRsh` (lines 1236-1273): for non-negative `x`, delegates to
  `z.Rsh(x, n)`; for negative, handles `n >= 256` via
  `z.SetAllOne()`; otherwise computes arithmetic shift via XOR trick.
- `Rsh` (lines 1195-1224): handles `n >= 192` via
  `z.rsh192(x); z[0] >>= (n - 192)`. For `n == 256`, this becomes
  `z[0] >>= 64`. Go's spec (§ Operators) says unsigned right shift by the
  full bit-width is 0 (Go takes shift count mod nothing; shift ≥ width
  yields 0 for unsigned). So `Rsh(x, 256) = 0` for all `x`.
- `SRsh(x, 256)` for negative `x` → `SetAllOne()` = `2^256-1`. For
  non-negative `x` → `Rsh(x, 256) = 0`.

Geth's branch at `shift == 256` therefore computes `SRsh(value, 256)`, which
matches the saturation value erigon's branch writes directly. Observationally
equivalent for `shift == 256`.

### u256→shift-count decoding

Five distinct idioms across the six clients, identical to the BLOCKHASH #71
family but further narrowed for this family because each client needs to
distinguish `< 256` from `>= 256`:

| Client | Idiom | Fits-in-int? | Else |
|--------|-------|--------------|------|
| geth/erigon | `shift.LtUint64(256)` / `shift.GtUint64(N)` | holiman u256 method on all four limbs | saturation branch |
| besu | trim → `size > 4` ? saturation : `toInt() >= 256` ? zero : shift | post-trim byte size gate then Java int check | — |
| nethermind | `UInt256 a; if (a >= 256)` | native 256-bit compare | PopLimbo + PushZero |
| revm | `shift = as_usize_saturated!(op1)` | saturates u256 > usize::MAX to MAX; `shift < 256` | zero |
| ethrex | `u8::try_from(shift_amount)` | `Ok` on shift ≤ 255; else err | zero / MAX (SAR) |

Note: ethrex's `u8::try_from` path means any `shift >= 256` is rejected
uniformly, even for shift values like 256 or 2^256-1. This gives the same
semantic result as the other four decoding strategies.

### BYTE index decoding

| Client | Idiom | Reject boundary |
|--------|-------|-----------------|
| geth/erigon | `val.Byte(&th)` — holiman method internally checks `th.LtUint64(32)` | `th >= 32` → zero-fill |
| besu | `trimLeadingZeros().toInt()` + `pos = index-32+size` | `size>1` trimmed → zero; `pos >= size \|\| pos < 0` → zero |
| nethermind | via Math2Param dispatch | same semantics as revm/ethrex |
| revm | `as_usize_saturated!(op1)`, `o1 < 32` → `op2.byte(31-o1)` | else zero |
| ethrex | `usize::try_from(index)`, `x < 32` → `value.byte(31-x)` | else zero |

All five encodings agree on: `BYTE(i, x) = (x >> (8 * (31 - i))) & 0xFF` for
`0 ≤ i < 32`, else zero. Key test: `BYTE(32, x)` must be zero for any x;
`BYTE(2^256-1, x)` must be zero.

### SIGNEXTEND edge cases

All six clients skip work when `b >= 31`. Four distinct encodings:

- **geth/erigon:** `num.ExtendSign(num, &back)` — holiman internal handles
  `back >= 31` via early return.
- **besu:** `value0 = popStackItem().trimLeadingZeros()`; if `size > 1` or
  `toInt() >= 31`, push `Bytes32.leftPad(value1)` (i.e., pass-through).
- **nethermind:** generic Math2Param dispatch with SIGNEXTEND operation;
  internally uses `b >= 31` guard.
- **revm:** `if ext < U256::from(31)`, then compute `bit_index = 8*ext+7`,
  `mask = (1 << bit_index) - 1`, apply OR/AND. `ext >= 31` → no-op (x stays
  on top of stack).
- **ethrex:** `usize::try_from(index)` with `x < 32` guard; bit-set path
  uses `value |= U256::MAX << (8 * (x + 1))` — when `x == 31`, this is
  `MAX << 256`, which in ethrex's ethereum-types U256 shifts by width
  yield 0. Bit-clear path has explicit `x != 31` guard protecting the
  mask subtraction. **Potential divergence surface** if any ethereum-types
  version in ethrex's tree panics on shift-by-256 instead of returning 0.

### Boundary-value summary

For each opcode, the canonical boundary-value matrix (shift amount vs value):

| Input | SHL | SHR | SAR | BYTE | SIGNEXTEND |
|-------|-----|-----|-----|------|------------|
| s=0, x=1 | 1 | 1 | 1 | BYTE(0,1)=0 | SIGNEXTEND(0,1)=1 |
| s=255, x=1 | 1<<255 = 2^255 | 0 | 0 | BYTE(255,1)=0 | SIGNEXTEND(255,1)=1 |
| s=256, x=1 | 0 | 0 | 0 | 0 | 1 (b>=31 pass) |
| s=257, x=1 | 0 | 0 | 0 | 0 | 1 |
| s=2^256-1, x=1 | 0 | 0 | 0 | 0 | 1 |
| s=256, x=MAX (neg) | 0 | 0 | MAX | 0 | MAX |
| s=0, x=MAX | MAX | MAX | MAX | BYTE(0,MAX)=0xFF | MAX (pass) |
| s=255, x=MAX | 2^255 (only top bit) | 1 | MAX | 0 | MAX |
| s=1, x=0x80<<248 | 0 | 0x40<<248 | 0xC0<<248 | BYTE(1,...)=0x00 | — |
| b=31, x=anything | — | — | — | — | x unchanged |
| b=30, x=0x80 at byte 30 | — | — | — | — | bit 30*8+7 controls |

All six clients must agree on every row.

## Fuzzing vectors

### S1-S8 — SHL coverage
- **S1** SHL(0, 1) = 1 (identity).
- **S2** SHL(1, 2^255) = 0 (high-bit shifted out).
- **S3** SHL(255, 1) = 2^255.
- **S4** SHL(256, MAX) = 0.
- **S5** SHL(257, 1) = 0 (saturation past 256).
- **S6** SHL(2^64, 1) = 0 (u64-overflow in decoding).
- **S7** SHL(2^256-1, 1) = 0 (u256-max in decoding).
- **S8** SHL(0x100000000, 1) = 0 (besu: `size > 4` post-trim check exercises).

### R1-R8 — SHR coverage (mirror of SHL)
- **R1** SHR(0, 1) = 1.
- **R2** SHR(1, 1) = 0.
- **R3** SHR(255, 2^255) = 1.
- **R4** SHR(256, MAX) = 0.
- **R5** SHR(2^256-1, MAX) = 0.
- **R6** SHR(1, MAX) = (2^255)-1 (top bit cleared).
- **R7** SHR(160, addr_padded) = 20-byte address in low bits.
- **R8** SHR(0x100000000, MAX) = 0 (besu size>4 boundary).

### A1-A9 — SAR coverage (boundary-critical)
- **A1** SAR(0, -1) = -1 (identity, negative).
- **A2** SAR(255, -1) = -1 (all-ones preserved).
- **A3** SAR(255, 2^255) = -1 (negative MAX, → all ones).
- **A4** SAR(**256**, -1) = -1 — **geth's GtUint64(256) path diverges from erigon's GtUint64(255) path; both must agree**.
- **A5** SAR(256, 1) = 0 (non-negative saturation).
- **A6** SAR(257, -1) = -1.
- **A7** SAR(2^256-1, 2^255) = MAX (negative saturation far-range).
- **A8** SAR(2^256-1, 1) = 0 (non-negative saturation far-range).
- **A9** SAR(1, 2^255) = 0xC0<<248 (sign bit carried, high bit replicated). **Priority** — exercises each client's arithmetic-shift implementation on the sign bit.

### B1-B8 — BYTE coverage
- **B1** BYTE(0, 0xFF00..00) = 0xFF (high byte).
- **B2** BYTE(31, 0x..00FF) = 0xFF (low byte).
- **B3** BYTE(32, MAX) = 0 (out-of-range index).
- **B4** BYTE(2^256-1, MAX) = 0 (u256-max index).
- **B5** BYTE(16, 0x00..01 at byte 16 ..00) = 0x01.
- **B6** BYTE(0, 0) = 0.
- **B7** BYTE(1, 0x1234 at bytes 30-31) = 0x00 (high byte of 16-bit value in bytes 30-31 shown at index 30, not index 1).
- **B8** BYTE(31, PUSH1 0xAB) = 0xAB.

### X1-X7 — SIGNEXTEND coverage
- **X1** SIGNEXTEND(0, 0x7F) = 0x7F (non-negative byte).
- **X2** SIGNEXTEND(0, 0x80) = `0xFFFF...FF80` (negative byte extends).
- **X3** SIGNEXTEND(30, 0x80<<(30*8)) = sign-extended word with top byte 0xFF.
- **X4** SIGNEXTEND(**31**, MAX) = MAX (b>=31 pass-through). **Priority** — exercises ethrex's `x != 31` guard and the `MAX << 256` shift-by-width edge.
- **X5** SIGNEXTEND(31, 0x7F) = 0x7F (b>=31, pass).
- **X6** SIGNEXTEND(2^256-1, x) = x (far-range b pass).
- **X7** SIGNEXTEND(32, 0xFF) = 0xFF (b exactly 32, pass).

### P1-P5 — Priority probes
- **P1** SAR(256, MAX) and SAR(256, 2^255-1) back-to-back — exercises geth GtUint64(256) vs erigon GtUint64(255) boundary and besu's `shiftAmountInt >= 256` check.
- **P2** SIGNEXTEND(31, 2^255) — exercises ethrex's shift-by-256 edge in the bit-set path (`value |= MAX << 256`).
- **P3** SHL(0x100000000, 1) and SHR(0x100000000, 1) and SAR(0x100000000, -1) — exercises besu's `size > 4` post-trim short-circuit.
- **P4** BYTE(0xFFFFFFFF, 0xAA) — exercises nethermind's 256-bit compare vs revm/ethrex's saturated decoding.
- **P5** SAR(1, 0x8000...0000) (most negative value shifted by 1) — all clients must produce 0xC000...0000.

## Status

**No divergence found across the six clients at the source level for the
bitwise family at Prague.** All five opcodes produce identical outputs on
the boundary-value matrix above, subject to fuzzing verification.

Primary surfaces worth fuzz-verifying:

1. **SAR at shift==256 exactly** (A4, P1) — boundary encoding differs between
   geth's `GtUint64(256)` and erigon's `GtUint64(255)` but converges via
   SRsh internals.
2. **SIGNEXTEND at b==31 with bit-255 set** (P2) — ethrex's `U256::MAX << 256`
   relies on shift-by-width returning 0, which must hold in ethereum-types.
3. **u256-range shift amounts** (P3) — exercises each client's u256→shift
   decoding path (five distinct idioms).
4. **BYTE out-of-range index** (P4) — same five-idiom decoding surface.
5. **Arithmetic shift with sign bit** (A9, P5) — each client uses a
   different internal formulation (explicit XOR, `As<UInt256,Int256>`,
   `!(!v >> s)`, `arithmetic_shr`).
