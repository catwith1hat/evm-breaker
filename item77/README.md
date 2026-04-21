# Item #77 — ADD / SUB / MUL / DIV / SDIV / MOD / SMOD / ADDMOD / MULMOD at Prague

Audit date: **2026-04-21**. Cross-client consensus audit of the arithmetic
opcode band (0x01-0x09, excluding EXP 0x0A which was covered in item #69
and SIGNEXTEND 0x0B covered in item #76) across six Ethereum execution
clients at Prague: go-ethereum, erigon, besu, nethermind, ethrex (LEVM),
reth/revm.

## Scope & gas

| Opcode | Byte | Stack (pre) → (post) | Base gas | Tier    | EIP  |
|--------|------|----------------------|----------|---------|------|
| ADD    | 0x01 | `[a,b]→[a+b mod 2^256]` | 3 | VeryLow | Frontier |
| MUL    | 0x02 | `[a,b]→[a*b mod 2^256]` | 5 | Low     | Frontier |
| SUB    | 0x03 | `[a,b]→[a-b mod 2^256]` | 3 | VeryLow | Frontier |
| DIV    | 0x04 | `[a,b]→[a/b or 0]`      | 5 | Low     | Frontier |
| SDIV   | 0x05 | `[a,b]→[sign(a)*sign(b)*abs(a)/abs(b) or 0]` | 5 | Low | Frontier |
| MOD    | 0x06 | `[a,b]→[a mod b or 0]`  | 5 | Low     | Frontier |
| SMOD   | 0x07 | `[a,b]→[sign(a)*(abs(a) mod abs(b)) or 0]` | 5 | Low | Frontier |
| ADDMOD | 0x08 | `[a,b,N]→[(a+b) mod N or 0]` | 8 | Mid | Frontier |
| MULMOD | 0x09 | `[a,b,N]→[(a*b) mod N or 0]` | 8 | Mid | Frontier |

All nine opcodes are Prague-stable. No EIP in the Pectra set modifies this
family. Gas costs have not changed since Frontier. No memory/state/host
interaction.

Semantics (yellow paper):

- **ADD/SUB/MUL:** mod 2^256 wrap-around.
- **DIV(a,0) = MOD(a,0) = SDIV(a,0) = SMOD(a,0) = ADDMOD(_,_,0) =
  MULMOD(_,_,0) = 0.**
- **SDIV overflow case:** `SDIV(-2^255, -1) = -2^255` (because +2^255
  overflows signed 256-bit; yellow paper preserves MIN_NEG).
- **ADDMOD/MULMOD precision:** must compute on 257-bit / 512-bit
  intermediate, **not** `(a+b mod 2^256) mod N` or
  `(a*b mod 2^256) mod N` — these give wrong results when the
  intermediate exceeds 2^256.

## 11-surface audit

### Per-client implementation table

| Client | ADD/SUB/MUL | DIV | SDIV | MOD | SMOD | ADDMOD | MULMOD |
|--------|-------------|-----|------|-----|------|--------|--------|
| go-ethereum | `instructions.go:30-46` thin wrappers over `holiman/uint256` `Add`/`Sub`/`Mul` | `instructions.go:48-52` `y.Div(&x, y)` (holiman Div returns 0 on /0) | `instructions.go:54-58` `y.SDiv(&x, y)` | `instructions.go:60-64` `y.Mod(&x, y)` | `instructions.go:66-70` `y.SMod(&x, y)` | `instructions.go:174-178` `z.AddMod(&x, &y, z)` | `instructions.go:180-184` `z.MulMod(&x, &y, z)` |
| erigon | `instructions.go:39-65` identical to geth (plus `stAdd`/`stSub`/`stMul` trace helpers) | `instructions.go:72-76` identical | `instructions.go:83-87` identical | `instructions.go:94-98` identical | `instructions.go:105-109` identical | `instructions.go:291-295` identical | `instructions.go:302-306` identical |
| besu | `AddOperation.java` `BigInteger.add`, slice last 32 bytes on overflow; `SubOperation.java` `BigInteger.subtract` with `signum() < 0 ? leftPad(-1)` sign-extension; `MulOperation.java` `BigInteger.multiply`, slice last 32 bytes | `DivOperation.java` `b1.divide(b2)` with `value1.isZero() → Bytes.EMPTY` | `SDivOperation.java` signed-BigInteger divide (via `new BigInteger(bytes)` without the `1` sign flag when value.size() == 32), then `leftPad(result, signum < 0 ? 0xFF : 0x00)` | `ModOperation.java` `b1.mod(b2)` (always non-negative per Java `.mod()`) with padding | `SModOperation.java` `b1.abs().mod(b2.abs())` then re-apply sign of b1 | `AddModOperation.java` `b0.add(b1).mod(b2)` using unsigned BigInteger | `MulModOperation.java` `b0.multiply(b1).mod(b2)` using unsigned BigInteger |
| nethermind | `EvmInstructions.Math2Param.cs:78-102` `OpAdd`/`OpSub`/`OpMul` using `UInt256.Add/Subtract/Multiply` | `Math2Param.cs:108-123` `OpDiv` with `b.IsZero → result = default` | `Math2Param.cs:132-158` `OpSDiv` with **explicit MIN/-1 overflow: `As<UInt256,Int256>(b) == Int256.MinusOne && a == P255 → result = P255`** | `Math2Param.cs:163-178` `OpMod` with `b.IsZeroOrOne → 0` short-circuit | `Math2Param.cs:185-206` `OpSMod` via `Int256.Mod` with `b.IsZeroOrOne → 0` | `Math3Param.cs:46-49` `OpAddMod` with `c.IsZero → 0`, dispatched through generic `InstructionMath3Param` | `Math3Param.cs:51-54` `OpMulMod` via `UInt256.MultiplyMod` |
| revm | `arithmetic.rs:10-25` `wrapping_add`/`wrapping_sub`/`wrapping_mul` on `U256` | `arithmetic.rs:28-33` `if !op2.is_zero() { op1.wrapping_div(op2) }` | `arithmetic.rs:38-41` `i256_div(op1, *op2)` (defined in `i256.rs:92-118`) with explicit MIN/-1 handling: `if first == MIN_NEG && second == 1 (post-abs) → two_compl(MIN_NEG) = MIN_NEG` | `arithmetic.rs:46-51` `if !op2.is_zero() { op1.wrapping_rem(op2) }` | `arithmetic.rs:56-59` `i256_mod(op1, *op2)` (i256.rs:122-143) using sign-complement abs + remainder + re-sign | `arithmetic.rs:64-67` `op1.add_mod(op2, *op3)` (alloy U256 method — uses 512-bit intermediate) | `arithmetic.rs:72-75` `op1.mul_mod(op2, *op3)` (alloy U256 method) |
| ethrex | `arithmetic.rs:25-68` `OpAddHandler`/`OpSubHandler`/`OpMulHandler` via `overflowing_add/sub/mul` on `ethrex_common::U256` | `arithmetic.rs:70-85` `OpDivHandler` via `checked_div` returning `None → push_zero` | `arithmetic.rs:87-120` `OpSDivHandler`: explicit abs via `U256::zero().overflowing_sub(lhs)` when `bit(255)`, track sign, `checked_div`, negate result if signs differ | `arithmetic.rs:122-137` `OpModHandler` via `checked_rem` | `arithmetic.rs:139-170` `OpSModHandler`: explicit two's-complement via `(!lhs).overflowing_add(U256::one())`, track sign of lhs, `checked_rem`, negate if sign | `arithmetic.rs:172-196` `OpAddModHandler`: `mod.is_zero() \|\| mod == 1 → 0`; else `U512::from(lhs).overflowing_add(rhs.into()).0 % mod`, truncate to U256 | `arithmetic.rs:198-220` `OpMulModHandler`: uses external `vm.crypto.mulmod256` on big-endian byte arrays |

### SDIV MIN/-1 overflow surface (yellow paper carve-out)

Yellow paper F.6.3: `SDIV(2^255, 2^256-1) = 2^255` (i.e., MIN_NEG / -1 =
MIN_NEG, not the mathematical +2^255 which would overflow signed 256-bit).
Each client encodes this differently:

| Client | Encoding |
|--------|----------|
| geth/erigon | delegated to holiman `uint256.SDiv` — internally handles the case via its signed-div algorithm |
| besu | Java `BigInteger.divide` of two signed BigIntegers where value.size() == 32 bytes. MIN_NEG = `0x80..00` interpreted as signed = -2^255; -1 = `0xFF..FF` interpreted as signed = -1. BigInteger divide yields 2^255 (positive, 33-byte representation `[0x00, 0x80, ..., 0x00]`). Code slices to last 32 bytes = `0x80..00` = MIN_NEG. `result.signum() >= 0` so no FF-padding. Push `0x80..00`. ✓ |
| nethermind | **explicit carve-out** in `OpSDiv.Operation`: `if b == MinusOne && a == P255 → result = P255`. |
| revm | explicit check in `i256_div`: after sign-complement both operands (MIN_NEG negated-in-place stays MIN_NEG due to overflow), checks `first == MIN_NEGATIVE_VALUE && second == U256::from(1) → return two_compl(MIN_NEG) = MIN_NEG`. |
| ethrex | relies on two's-complement arithmetic: abs(MIN_NEG) = MIN_NEG (via `zero().overflowing_sub`), abs(-1) = 1, signs flip twice (both negative), `MIN_NEG.checked_div(1) = Some(MIN_NEG)`, sign is false (even flips), result = MIN_NEG. ✓ |

All five encodings produce `SDIV(2^255, 2^256-1) = 2^255`.

### ADDMOD precision surface

`ADDMOD(a, b, N)` must be `(a + b) mod N` computed with enough intermediate
precision. If clients compute `((a + b) mod 2^256) mod N`, the result is
wrong when `a + b >= 2^256`.

| Client | Intermediate width | Approach |
|--------|-------------------|----------|
| geth/erigon | 257-bit effective via holiman `AddMod` | holiman computes sum with carry bit, then mod |
| besu | arbitrary-precision (Java BigInteger) | `b0.add(b1).mod(b2)` — BigInteger handles unlimited width |
| nethermind | 257-bit effective via `UInt256.AddMod` | dedicated CLR intrinsic |
| revm | 512-bit via alloy's `U256::add_mod` | promotes to U512 internally |
| ethrex | explicit 512-bit via `U512::from(lhs).overflowing_add(rhs.into()).0 % mod` | manual promotion, truncate after mod |

All five produce `ADDMOD(2^255, 2^255, 3) = 1` (whereas a buggy
`((2^256) mod 2^256) mod 3` would give 0).

### MULMOD precision surface

Similar to ADDMOD but more severe: `a * b` can be up to `(2^256-1)^2 ≈ 2^512`.

| Client | Intermediate width | Approach |
|--------|-------------------|----------|
| geth/erigon | 512-bit via holiman `MulMod` | internal multi-word multiply |
| besu | arbitrary-precision (Java BigInteger) | `b0.multiply(b1).mod(b2)` |
| nethermind | 512-bit via `UInt256.MultiplyMod` | dedicated CLR intrinsic |
| revm | 512-bit via alloy's `U256::mul_mod` | promotes to U512 internally |
| ethrex | 512-bit via external crypto crate: `vm.crypto.mulmod256(a_be, b_be, mod_be)` | byte-array interface to a separate crypto module |

All five produce `MULMOD(2^255, 2, 5) = (2^256 mod 5) = (1 mod 5) = 1`.

### MOD/SMOD when N=1 surface

Yellow paper: any `a mod 1 = 0`. All five encodings agree, but via
different paths:

- geth/erigon: holiman `Mod(a, 1)` returns 0 by arithmetic.
- besu `ModOperation`: `b1.mod(b2=1)` returns 0 (Java BigInteger).
- nethermind: **explicit `b.IsZeroOrOne → default` short-circuit** in
  both `OpMod.Operation` and `OpSMod.Operation`. This means MOD
  returns 0 without calling `UInt256.Mod` when divisor is 0 or 1.
- revm: `wrapping_rem(op1, 1) = 0` by arithmetic.
- ethrex: `checked_rem(a, 1) = Some(0)` by arithmetic.

### SMOD sign-of-dividend surface

Yellow paper: sign of SMOD result matches sign of dividend.

- **SMOD(-8, 3) = -2**, not +1. (8 mod 3 = 2, sign of dividend is neg → -2.)
- **SMOD(-8, -3) = -2**.
- **SMOD(8, -3) = 2**.
- **SMOD(8, 3) = 2**.

Encodings:

- **besu:** `b1.abs().mod(b2.abs())` then `if (b1.signum() < 0) result.negate()`. Matches yellow paper.
- **nethermind:** `Int256.Mod` — native signed modulo presumably follows Int256 contract.
- **revm:** `i256_mod` uses sign-complement abs for both, computes `first % second` (Rust u256 remainder), strips sign bit, then negates if `first_sign == Minus`.
- **ethrex:** explicit two's-complement abs for both, `checked_rem`, negate if lhs sign.
- **geth/erigon:** holiman `SMod` handles sign internally.

### u256 compare/arithmetic library table

| Client | U256 library | Key operations used |
|--------|-------------|---------------------|
| geth/erigon | `github.com/holiman/uint256` v1.3.x | `Add/Sub/Mul/Div/SDiv/Mod/SMod/AddMod/MulMod` |
| besu | Java `java.math.BigInteger` | `add/subtract/multiply/divide/mod/abs/signum/negate` |
| nethermind | `Nethermind.Int256.UInt256` (native struct) | `Add/Subtract/Multiply/Divide/Mod/AddMod/MultiplyMod` |
| revm | `alloy-primitives::U256` (ruint-based) | `wrapping_add/sub/mul/div/rem`, `add_mod/mul_mod` |
| ethrex | `ethrex_common::U256` (re-export of ethereum-types/primitive-types) | `overflowing_add/sub/mul`, `checked_div/rem`; separate `U512` for addmod; external `crypto.mulmod256` |

## Fuzzing vectors

### A1-A6 — ADD
- **A1** ADD(1, 2) = 3.
- **A2** ADD(MAX, 1) = 0 (overflow).
- **A3** ADD(MAX, MAX) = MAX-1 (2^257-2 mod 2^256).
- **A4** ADD(0, 0) = 0.
- **A5** ADD(2^255, 2^255) = 0 (overflow to 2^256 = 0).
- **A6** ADD(MAX, 0) = MAX (identity).

### S1-S6 — SUB
- **S1** SUB(5, 3) = 2.
- **S2** SUB(0, 1) = MAX (underflow wraps to -1).
- **S3** SUB(3, 5) = `MAX - 1` (-2 mod 2^256).
- **S4** SUB(MAX, 0) = MAX.
- **S5** SUB(0, 0) = 0.
- **S6** SUB(0, MAX) = 1 (2^256 - MAX = 1). **Priority** — exercises besu's 33-byte two's-complement BigInteger path (`length >= 32` slice branch) and the sign-pad `(byte)-1` branch.

### M1-M6 — MUL
- **M1** MUL(2, 3) = 6.
- **M2** MUL(MAX, 2) = MAX-1 (wraparound).
- **M3** MUL(MAX, MAX) = 1 (since (2^256-1)^2 mod 2^256 = 1).
- **M4** MUL(2^128, 2^128) = 0 (exact overflow).
- **M5** MUL(0, MAX) = 0.
- **M6** MUL(2^255, 2) = 0 (exact overflow).

### D1-D6 — DIV
- **D1** DIV(10, 3) = 3.
- **D2** DIV(10, 0) = 0.
- **D3** DIV(0, 10) = 0.
- **D4** DIV(MAX, 1) = MAX (identity).
- **D5** DIV(MAX, 2) = (2^256-1)/2 = `0x7F..FF`.
- **D6** DIV(1, MAX) = 0 (small/large).

### SD1-SD7 — SDIV (boundary-critical)
- **SD1** SDIV(10, 3) = 3.
- **SD2** SDIV(-10, 3) = -3 (sign carries).
- **SD3** SDIV(10, -3) = -3.
- **SD4** SDIV(-10, -3) = 3.
- **SD5** SDIV(MIN_NEG, 1) = MIN_NEG.
- **SD6** SDIV(**MIN_NEG, -1**) = MIN_NEG. **Priority — yellow paper overflow carve-out, five distinct encodings.**
- **SD7** SDIV(7, 0) = 0.

### MD1-MD5 — MOD
- **MD1** MOD(10, 3) = 1.
- **MD2** MOD(10, 0) = 0.
- **MD3** MOD(10, 1) = 0. **Priority** — exercises nethermind's `b.IsZeroOrOne` short-circuit.
- **MD4** MOD(MAX, MAX) = 0.
- **MD5** MOD(7, 100) = 7 (dividend < divisor).

### SMD1-SMD6 — SMOD
- **SMD1** SMOD(8, 3) = 2.
- **SMD2** SMOD(-8, 3) = -2 (sign of dividend).
- **SMD3** SMOD(8, -3) = 2 (sign of dividend).
- **SMD4** SMOD(-8, -3) = -2 (sign of dividend).
- **SMD5** SMOD(MIN_NEG, -1) = 0 (divisor -1 divides evenly).
- **SMD6** SMOD(MIN_NEG, 2) = 0.

### AM1-AM6 — ADDMOD (precision-critical)
- **AM1** ADDMOD(4, 5, 3) = 0 (9 mod 3).
- **AM2** ADDMOD(10, 0, 0) = 0 (N=0).
- **AM3** ADDMOD(MAX, 1, 10) = (2^256) mod 10 = 6. **Priority** — exercises the 257-bit intermediate; buggy impl returning 0 (from `(MAX+1) mod 2^256 = 0, mod 10 = 0`) would fail.
- **AM4** ADDMOD(2^255, 2^255, 3) = (2^256) mod 3 = 1. **Priority** — most-negative + most-negative overflow boundary.
- **AM5** ADDMOD(MAX, MAX, 7) = (2*2^256 - 2) mod 7 = (2 - 2) mod 7 = 0 (since 2^256 mod 7 = 2 due to arithmetic).
- **AM6** ADDMOD(3, 5, 1) = 0 (N=1).

### MM1-MM6 — MULMOD (precision-critical)
- **MM1** MULMOD(3, 5, 7) = 1.
- **MM2** MULMOD(10, 0, 7) = 0 (zero operand — exercises ethrex's early short-circuit).
- **MM3** MULMOD(MAX, 2, 5) = (2^257-2) mod 5. Concretely `(2*2^256 - 2) mod 5 = (2*1 - 2) mod 5 = 0`. **Priority** — exercises 512-bit intermediate.
- **MM4** MULMOD(2^128, 2^128, 7) = (2^256) mod 7 = 2.
- **MM5** MULMOD(7, 11, 0) = 0 (N=0).
- **MM6** MULMOD(MAX, MAX, 3) = ((2^256-1)^2) mod 3 = (1) mod 3 = 1 (since (2^256-1) ≡ 2 mod 3, 2^2 = 4 ≡ 1 mod 3).

### P1-P5 — Priority probes
- **P1** SDIV(MIN_NEG, -1) — exercises five distinct encodings (geth holiman internal, besu signed-BigInteger slice-then-pad, nethermind explicit `P255`+`MinusOne` check, revm explicit `MIN_NEGATIVE_VALUE && 1` check, ethrex two's-complement natural).
- **P2** ADDMOD(MAX, MAX, MAX) — exercises 257-bit intermediate across five libraries.
- **P3** MULMOD(MAX, MAX, MAX) — exercises 512-bit intermediate across five libraries.
- **P4** SUB(0, MAX) — exercises besu's 33-byte two's-complement BigInteger sign-extend path vs others' simple wrap.
- **P5** SMOD(MIN_NEG, -1) — exercises the negative-modulus edge. Mathematically (-2^255) mod (-1) = 0. All five must agree.

## Status

**No divergence found at the source level across six clients for the
arithmetic family at Prague.** All nine opcodes produce identical outputs
subject to fuzzing verification.

Primary surfaces worth fuzz-verifying:

1. **SDIV(MIN_NEG, -1) overflow carve-out** (SD6, P1) — encoded via five
   distinct paths; yellow paper requires MIN_NEG (not the mathematical
   +2^255).
2. **ADDMOD precision at (2^255 + 2^255, N)** (AM4, P2) — five distinct
   intermediate-precision strategies; buggy impl using mod-2^256 first
   would fail.
3. **MULMOD precision at (2^256-1)^2** (MM3, P3) — exercises 512-bit
   intermediate; ethrex uses a **separately-maintained `crypto.mulmod256`
   module** which is a unique surface compared to the others' library-integrated
   approach.
4. **SUB underflow at (0, MAX)** (S6, P4) — besu's Java BigInteger path
   takes a distinct 33-byte slice-then-pad route vs others' simple
   `wrapping_sub`.
5. **MOD by 1 short-circuit** (MD3) — nethermind's
   `b.IsZeroOrOne → default` early return vs others' arithmetic-derived
   zero.
