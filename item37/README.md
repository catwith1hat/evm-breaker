---
status: final
impact: none
last_update: 2026-05-05
builds_on: [32, 36]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 37: Besu UInt256 full-width 256-bit ADDMOD/MULMOD stress tests

## Summary

Stress test the least-covered branch of Besu's bespoke `UInt256` arithmetic:
ADDMOD/MULMOD with **full-width 256-bit moduli** (`u3 != 0`), the path that
exercises `Modulus256.sum` / `Modulus256.mul` and the
`modReduceNormalised(UInt512, …) → modReduceNormalisedSlowPath(UInt576, …)`
reducer. Besu is the only client running a hand-rolled limb reducer here; geth,
erigon, revm and ethrex defer to mature libraries (`holiman/uint256`, ruint,
`ethereum_types::U512`), nethermind defers to the external `Nethermind.Int256`
package. The hypothesis was a "fresh implementation, narrow path" risk.

Result: **no current divergence**. The targeted methods originally added in
this item have been folded into Besu's broader property-based suite
(`UInt256PropertyBasedTest.java`), which now exercises the same surfaces with
shaped generators (`ALL_FF`, `LIMB_SIGN_BITS`, `FIXED_TOP_LIMBS`) and varying
operand widths. Two real arithmetic bugs in this exact path were caught and
fixed in Besu after the original audit (PRs #10001 and #10078), confirming the
hypothesis was directionally correct; both are present in 26.5.0. Osaka/Fusaka
add no opcode-level changes to ADDMOD/MULMOD.

## Question

Does Besu's `UInt256` produce the same ADDMOD/MULMOD results as the other
clients on the full-width modulus path (`u3 != 0`), where the reducer must
fully exercise `modReduceNormalised(UInt512, …)` and its slow-path branch?

## Hypotheses

- **H1.** ADDMOD with `modulus.u3 != 0`, where `(a + b)` overflows 256 bits
  (carry into bit 256), reduces correctly through `Modulus256.sum` →
  `modReduceNormalised(UInt257, …)`.
- **H2.** MULMOD with `modulus.u3 != 0`, where `a * b` produces a full
  512-bit product, reduces correctly through `Modulus256.mul` →
  `modReduceNormalised(UInt512, …)`. This includes the
  `modReduceNormalisedSlowPath(UInt576, …)` branches selected by `v.u8`,
  `v.u7` and `v.u6`.
- **H3.** Boundary moduli stress `Long.numberOfLeadingZeros(u3)` ∈ {0, …, 63}
  so the normalisation `shift` covers the full range, exposing any
  off-by-one in `shiftLeftWide` / `shiftRight` pairing.
- **H4.** No Osaka/Fusaka EIP changes ADDMOD/MULMOD semantics or gas.

## Findings

### geth

`core/vm/instructions.go:173–183` dispatches both opcodes directly to
`holiman/uint256`:

```go
// core/vm/instructions.go:173–183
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

The full-width modulus path lives in `holiman/uint256@v1.3.2/uint256.go:215`
(`AddMod`, with the `m[3] != 0` fast-path branch) and `:720` (`MulMod`, which
takes the `Reciprocal(m) → reduce4` path when `m[3] != 0`):

```go
// holiman/uint256@v1.3.2/uint256.go:720–730
func (z *Int) MulMod(x, y, m *Int) *Int {
    if x.IsZero() || y.IsZero() || m.IsZero() {
        return z.Clear()
    }
    var p [8]uint64
    umul(x, y, &p)

    if m[3] != 0 {
        mu := Reciprocal(m)
        return z.reduce4(&p, m, &mu)
    }
    ...
}
```

`holiman/uint256` is the de-facto reference for 256-bit EVM arithmetic; many
years of fuzz / property-test exposure across clients. Osaka instruction set
(`core/vm/jump_table.go:103–107`) only adds EIP-7939 (CLZ); ADDMOD/MULMOD
inherit unchanged from Frontier. H1, H2, H3, H4 ✓ via shared library.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/UInt256.java`. Hand-rolled
4×64-bit limb representation. Full-width modulus dispatch at `:592–617`:

```java
// UInt256.java:592–617
public UInt256 addMod(final UInt256 other, final UInt256 modulus) {
  if (isZero()) return other.mod(modulus);
  if (other.isZero()) return this.mod(modulus);
  if (modulus.isZeroOrOne()) return ZERO;
  if (modulus.u3 != 0) return modulus.sum(this, other);          // ← H1 path
  if (modulus.u2 != 0) return modulus.asUInt192().sum(this, other);
  if (modulus.u1 != 0) return modulus.asUInt128().sum(this, other);
  return modulus.asUInt64().sum(this, other);
}

public UInt256 mulMod(final UInt256 other, final UInt256 modulus) {
  if (this.isZero() || other.isZero() || modulus.isZeroOrOne()) return ZERO;
  if (this.isOne()) return other.mod(modulus);
  if (other.isOne()) return this.mod(modulus);
  if (modulus.u3 != 0) return modulus.mul(this, other);          // ← H2 path
  if (modulus.u2 != 0) return modulus.asUInt192().mul(this, other);
  if (modulus.u1 != 0) return modulus.asUInt128().mul(this, other);
  return modulus.asUInt64().mul(this, other);
}
```

The `Modulus256` reducer is at `:1121–1141` (sum, mul) and `:1247–1305`
(`modReduceNormalised` overloads + `modReduceNormalisedSlowPath`). The
slow-path takes one of three branches keyed on `v.u8`, `v.u7`, `v.u6`:

```java
// UInt256.java:1286–1305
private UInt256 modReduceNormalisedSlowPath(final UInt576 v,
                                            final int shift, final long inv) {
  QR256 qr;
  if (v.u8 != 0 || Long.compareUnsigned(v.u7, u3) >= 0) {
    qr = reduceStep(v.u8, v.u7, v.u6, v.u5, v.u4, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u3, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u2, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u1, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u0, inv);
  } else if (v.u7 != 0 || Long.compareUnsigned(v.u6, u3) >= 0) {
    qr = reduceStep(v.u7, v.u6, v.u5, v.u4, v.u3, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u2, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u1, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u0, inv);
  } else {
    qr = reduceStep(v.u6, v.u5, v.u4, v.u3, v.u2, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u1, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u0, inv);
  }
  return qr.r.shiftRight(shift);
}
```

Two real bugs were fixed on this exact code path between the original audit
and 26.5.0 (both present in HEAD now):

* **PR #10001** "Fix addMod case in Modulus256" (commit `668fff0fe6`,
  2026-03-11). Wrong fast-path predicates in `reduceNormalised(UInt256, …)`
  and `reduceNormalised(UInt257, …)` produced wrong addMod results for some
  256-bit moduli.
* **PR #10078** "fix UInt256: Take result from addBack in mulSubOverflow"
  (commit `f48338ce64`, 2026-03-20). `mulSubOverflow` / `addBack` interaction
  could yield the wrong remainder.

Neither bug is present in 26.5.0. **Crucially, this is the kind of bug item
37 was constructed to surface, and they have now been independently caught
upstream.**

The current Besu test suite still exercises this path with high coverage:

* `evm/src/test/java/org/hyperledger/besu/evm/UInt256Test.java:478–508`
  (`mulModRandom`, 1000 random samples up to 256 bits each).
* `:511–552` (`mulModRandomWideMR`, 1000 random samples specifically for the
  multiply-then-reduce path).
* `evm/src/test/java/org/hyperledger/besu/evm/UInt256PropertyBasedTest.java:284–328`
  (`property_addMod_matchesBigInteger`, `property_mulMod_matchesBigInteger`)
  and `:2167–2206` (`property_addMod_matches_big_integer_unsigned`,
  `property_mulMod_matches_big_integer_unsigned`) using the
  `bytes0to64_shaped` provider, which biases towards `ALL_ZERO`, `ALL_FF`,
  `LIMB_SIGN_BITS`, `FIXED_TOP_LIMBS` boundary patterns and required lengths
  `{0,1,7,8,9,15,16,17,31,32,33,64}`.

This is a strict superset of the two methods originally added by this item
(`addModRandomFullWidth256Boundary`, `mulModRandomFullWidth256Boundary`):
shaped patterns + required-length arrays cover the `u3 != 0` boundary the
same way the bespoke test forced it via `MSB |= 0x80`.

The Osaka gas calculator
(`evm/src/main/java/org/hyperledger/besu/evm/gascalculator/OsakaGasCalculator.java`)
inherits from `PragueGasCalculator`; only `modExpGasCost` and the precompile
range change. ADDMOD/MULMOD opcode gas (`GasCostOf.Mid`) is untouched.

H1, H2, H3 ✓ for current source. H4 ✓.

### erigon

`execution/vm/instructions.go:292–306`:

```go
// execution/vm/instructions.go:292–306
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

Same `holiman/uint256` library as geth (erigon `go.mod:69` pins
`v1.3.3-0.20260228135838-087f4b32f234`, which is API-compatible with
`v1.3.2`). H1, H2, H3, H4 ✓.

### revm

`crates/interpreter/src/instructions/arithmetic.rs:71–84`:

```rust
// crates/interpreter/src/instructions/arithmetic.rs:71–84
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

`U256` is `ruint::Uint<256, 4>` (re-exported via `crates/primitives/src/lib.rs:43`).
`add_mod` / `mul_mod` are part of the generic ruint implementation; full-width
modular reduction goes through 512-bit intermediate widening. Mature library,
shared by reth, foundry, scroll, optimism. H1, H2, H3, H4 ✓.

### ethrex

`crates/vm/levm/src/opcode_handlers/arithmetic.rs:172–219`:

```rust
// crates/vm/levm/src/opcode_handlers/arithmetic.rs:172–219
pub struct OpAddModHandler;
impl OpcodeHandler for OpAddModHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        ...
        if r#mod.is_zero() || r#mod == U256::one() {
            vm.current_call_frame.stack.push_zero()?;
        } else {
            let res = U512::from(lhs).overflowing_add(rhs.into()).0 % r#mod;
            vm.current_call_frame.stack.push(
                U256([res.0[0], res.0[1], res.0[2], res.0[3]]))?;
        }
        ...
    }
}

pub struct OpMulModHandler;
impl OpcodeHandler for OpMulModHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        ...
        let a_bytes = multiplicand.to_big_endian();
        let b_bytes = multiplier.to_big_endian();
        let m_bytes = modulus.to_big_endian();
        let result_bytes = vm.crypto.mulmod256(&a_bytes, &b_bytes, &m_bytes);
        ...
    }
}
```

ADDMOD widens to `U512` before the modular reduction; MULMOD delegates to
`mulmod256` at `crates/common/crypto/provider.rs:385–405`:

```rust
// crates/common/crypto/provider.rs:385–405
fn mulmod256(&self, a: &[u8; 32], b: &[u8; 32], m: &[u8; 32]) -> [u8; 32] {
    let a = ethereum_types::U256::from_big_endian(a);
    let b = ethereum_types::U256::from_big_endian(b);
    let m = ethereum_types::U256::from_big_endian(m);

    let result = if m.is_zero() {
        ethereum_types::U256::zero()
    } else {
        let product = a.full_mul(b);                       // 512-bit product
        let m512 = ethereum_types::U512::from(m);
        if product < m512 {
            product.try_into().unwrap_or(ethereum_types::U256::zero())
        } else {
            let (_, rem) = product.div_mod(m512);
            rem.try_into().unwrap_or(ethereum_types::U256::zero())
        }
    };

    result.to_big_endian()
}
```

Full-width modulus is handled by `ethereum_types::U512::div_mod` — a
well-exercised path. H1, H2, H3, H4 ✓ (re-confirmed against item #36, where
ethrex and geth agreed on 16+ ADDMOD/MULMOD/SDIV/SMOD/EXP boundary fixtures).

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Math3Param.cs:52–60`:

```csharp
// EvmInstructions.Math3Param.cs:52–60
public struct OpAddMod : IOpMath3Param
{
    public static void Operation(in UInt256 a, in UInt256 b, in UInt256 c, out UInt256 result)
        => UInt256.AddMod(in a, in b, in c, out result);
}

public struct OpMulMod : IOpMath3Param
{
    public static void Operation(in UInt256 a, in UInt256 b, in UInt256 c, out UInt256 result)
        => UInt256.MultiplyMod(in a, in b, in c, out result);
}
```

`UInt256` here is the external `Nethermind.Int256` NuGet package — the
canonical 256-bit type used across the whole nethermind codebase, not a
per-EVM hand-rolled implementation. H1, H2, H3, H4 ✓.

## Cross-reference table

| Client | H1 ADDMOD `u3!=0` | H2 MULMOD `u3!=0` | H3 boundary normalisation | H4 Osaka unchanged | Backing implementation |
|---|---|---|---|---|---|
| geth | ✓ | ✓ | ✓ | ✓ | `holiman/uint256` |
| besu | ✓ (PR #10001 fix landed) | ✓ (PR #10078 fix landed) | ✓ via property-based shaped tests | ✓ | bespoke `UInt256.java` (only client with hand-rolled reducer) |
| erigon | ✓ | ✓ | ✓ | ✓ | `holiman/uint256` |
| revm | ✓ | ✓ | ✓ | ✓ | `ruint::Uint<256,4>` |
| ethrex | ✓ (`U512` intermediate) | ✓ (`U512 × U512` div_mod) | ✓ | ✓ | `ethereum_types::U256/U512` (parity) |
| nethermind | ✓ | ✓ | ✓ | ✓ | `Nethermind.Int256` (external) |

## Empirical tests

Besu in-tree:

* `evm/src/test/java/org/hyperledger/besu/evm/UInt256Test.java:478–552`
  (`mulModRandom`, `mulModRandomWideMR`) — 2 × 1000 random samples comparing
  `UInt256.mulMod` against `BigInteger`.
* `evm/src/test/java/org/hyperledger/besu/evm/UInt256PropertyBasedTest.java:284–328`
  and `:2167–2206` — jqwik property tests for `addMod`/`mulMod` against
  `BigInteger` using shaped generators (`bytes0to64_shaped`) that hit
  full-width 256-bit boundaries via `LIMB_SIGN_BITS`, `FIXED_TOP_LIMBS`,
  `ALL_FF` patterns and required lengths `{17, 31, 32, 33, 64}`.

Cross-client (item #36 fixtures, re-confirmed): MULMOD/ADDMOD over a 16-case
matrix of width / boundary operands. geth ↔ ethrex agreement → 0 mismatches.

## Conclusion

No current divergence. Item 37's hypothesis — that Besu's hand-rolled `UInt256`
might harbour bugs in the full-width 256-bit modular reducer — was *correct in
direction*: the upstream fixes #10001 (addMod for 256-bit modulus) and #10078
(mulSubOverflow/addBack) landed after the original audit and are present in
26.5.0. The two stress methods originally added by this item are no longer
present by name; they have been refactored into the broader property-based
suite (`UInt256PropertyBasedTest.java`) which covers the same surfaces with
strictly more thorough generators. All other clients defer to mature shared
libraries on this opcode pair. No Osaka/Fusaka changes touch ADDMOD/MULMOD.
No further action.
