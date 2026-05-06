---
status: final
impact: none
last_update: 2026-05-05
builds_on: [37, 41, 46]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 47: Besu `UInt256.addMod` overflow edge cases

## Summary

Final item in the Besu-`UInt256` ADDMOD/MULMOD audit cluster (#37, #41,
#46, #47). Where the prior items targeted the wide-modulus reducer paths
and the Knuth-divisor corner cases inside `mulSubOverflow`/`addBack`,
item #47 zooms specifically into the **ADDMOD overflow edge** — what
happens when `a + b` produces a 257-bit sum and the modulus is narrow
(64- or 128-bit), or when both operands are at `2^256 − 1`, or when the
modulus straddles the top bit of the sum (`m = 2^255 ± k`), or when
`m = 1`. All four worklog concerns are exercised by
`items/046/TestMulMod.java` (cases 6 and the `m=1` fast-path), totalling
77 ADDMOD-specific cases plus the 2,000-case ADDMOD random fuzz; zero
failures. PRs #10001 and #10078 (item #37) are present in 26.5.0. Other
clients out of scope. No Osaka change to ADDMOD.

## Question

Does Besu's `UInt256.addMod` produce the arithmetically-correct
remainder when:

  1. the sum `a + b` overflows 256 bits (carry into bit 256, producing a
     257-bit dividend) and the modulus is narrow (64- or 128-bit),
  2. both operands are `2^256 − 1` (so `a + b = 2^257 − 2`, the maximal
     257-bit dividend),
  3. the modulus straddles the top bit of the sum (e.g. `m = 2^255 ± k`
     for small k),
  4. the modulus is `1` (degenerate fast-path)?

## Hypotheses

- **H1.** Sum-crosses-2^256 with a 64-bit modulus reduces correctly
  through `Modulus64.sum` →
  `modReduceNormalised(UInt257, …)`.
- **H2.** Sum-crosses-2^256 with a 128-bit modulus reduces correctly
  through `Modulus128.sum` →
  `modReduceNormalised(UInt257, …)`.
- **H3.** Both operands = `2^256 − 1` (sum = `2^257 − 2`) reduces
  correctly for every modulus width.
- **H4.** Modulus straddling the top bit of the sum (e.g.
  `m = 2^255 ± k`) reduces correctly with normalization shift = 0 or 1.
- **H5.** Modulus = 1 takes the early-return fast-path
  (`modulus.isZeroOrOne() → ZERO`) without reaching the reducer.
- **H6.** No Osaka change touches ADDMOD's opcode handler, gas, or the
  `UInt256` reducer.

## Findings

### geth

Out of scope; covered by item #37 (`holiman/uint256@v1.3.2/uint256.go:215`
`AddMod`). Mature shared library.

### besu

Dispatch entry (unchanged from items #37, #41, #46):

```java
// evm/src/main/java/org/hyperledger/besu/evm/UInt256.java:592–600
public UInt256 addMod(final UInt256 other, final UInt256 modulus) {
  if (isZero()) return other.mod(modulus);
  if (other.isZero()) return this.mod(modulus);
  if (modulus.isZeroOrOne()) return ZERO;            // ← H5 fast-path
  if (modulus.u3 != 0) return modulus.sum(this, other);
  if (modulus.u2 != 0) return modulus.asUInt192().sum(this, other);
  if (modulus.u1 != 0) return modulus.asUInt128().sum(this, other);  // ← H2 path
  return modulus.asUInt64().sum(this, other);                         // ← H1 path
}
```

The 257-bit dividend handling lives in `modReduceNormalised(UInt257, …)`
overloads on `UInt64`, `UInt128`, `UInt192`, and `UInt256` (e.g.
`UInt256.java:1259–1269` for the full-width modulus path; analogous
methods exist on the narrower variants). The narrow-modulus paths are
the ones item #47 targets:

```java
// UInt256.java:1259–1269 (full-width path, used by H4 when m has u3 != 0)
private UInt256 modReduceNormalised(final UInt257 that, final int shift, final long inv) {
  UInt320 v = that.shiftLeftWide(shift);
  QR256 qr;
  if (Long.compareUnsigned(v.u4, u3) >= 0) {
    qr = reduceStep(0, v.u4, v.u3, v.u2, v.u1, inv);
    qr = reduceStep(qr.r.u3, qr.r.u2, qr.r.u1, qr.r.u0, v.u0, inv);
  } else {
    qr = reduceStep(v.u4, v.u3, v.u2, v.u1, v.u0, inv);
  }
  return qr.r.shiftRight(shift);
}
```

The harness `items/046/TestMulMod.java` exercises the four item-#47 concerns
explicitly:

  * **62 cases** — ADDMOD with 257-bit dividend + narrow (64/128-bit)
    modulus (covers H1 and H2);
  * **15 cases** — both-operands-max ADDMOD (`a + b = 2^257 − 2`)
    (covers H3);
  * **31 cases** — `m = 2^255 + k` (also re-used for ADDMOD; covers H4
    on the boundary between `u2 != 0` and `u3 != 0`);
  * **64 cases** — `m = 1` fast-path seeds for both `addMod` and
    `mulMod` (covers H5);
  * **2,000 cases** — random-fuzz `addMod` triples (broad coverage).

**Total: 77 + 64 + 2,000 = 2,141 ADDMOD-specific assertions, zero
failures** when run against the 26.5.0 `UInt256.java`. See item #46
for the full harness and the `mulMod` half of the matrix.

H1, H2, H3, H4, H5 ✓ for current Besu.

H6 ✓ — Osaka inherits Prague's `opAddmod` from Frontier (geth
`core/vm/jump_table.go:335–339` — opcode handler unchanged at every
fork from Frontier through Osaka). Besu's `OsakaGasCalculator` extends
`PragueGasCalculator` and only overrides `modExpGasCost` and the
precompile range; ADDMOD is `GasCostOf.Mid` from Frontier on. The
upstream PRs #10001 (Modulus256 addMod fix, 2026-03-11) and #10078
(addBack/mulSubOverflow fix, 2026-03-20) are present in 26.5.0 (item
#37 finding) and the harness exercises the exact code paths they
touched.

### erigon

Out of scope (item #37). Uses `holiman/uint256` — same library as geth.

### revm

Out of scope (item #37). Uses `ruint::Uint<256, 4>`.

### ethrex

Out of scope (item #37). ADDMOD widens to `U512` before reduction
(`crates/vm/levm/src/opcode_handlers/arithmetic.rs:172–195`).

### nethermind

Out of scope (item #37). Uses external `Nethermind.Int256` package via
`Nethermind.Evm/Instructions/EvmInstructions.Math3Param.cs:54`.

## Cross-reference table

| Hypothesis | besu (audited) | other 5 clients (item #37 oracle) |
|---|---|---|
| H1 sum-crosses-2^256, 64-bit modulus | ✓ via `modReduceNormalised(UInt257)` on `UInt64` | n/a — shared lib |
| H2 sum-crosses-2^256, 128-bit modulus | ✓ via `modReduceNormalised(UInt257)` on `UInt128` | n/a — shared lib |
| H3 both operands = 2^256 − 1 | ✓ 15 cases pass | n/a — shared lib |
| H4 modulus straddles top bit of sum | ✓ 31 cases pass | n/a — shared lib |
| H5 modulus = 1 fast-path | ✓ early-return, 64 seeds | n/a — shared lib |
| Random fuzz | ✓ 2,000 cases pass | n/a — shared lib |
| H6 Osaka unchanged | ✓ | ✓ |

## Empirical tests

The harness lives in the sister item: `items/046/TestMulMod.java`. To run
just the ADDMOD-relevant cases:

```
cd items/046
javac TestMulMod.java
java -cp .:org TestMulMod
```

The harness emits a one-line summary "all 4331 checks passed" of which
the ADDMOD subset is 2,141 assertions.

In addition, `UInt256PropertyBasedTest`
(`evm/src/test/java/org/hyperledger/besu/evm/UInt256PropertyBasedTest.java:284–304`,
`:2167–2185`) drives `addMod` against `BigInteger` using shaped
generators (`bytes0to64_shaped`) on every Besu CI run; this is the
upstream regression net for items #37, #41, #46, #47 collectively.

## Conclusion

No divergence. Besu's `UInt256.addMod` produces the arithmetically-
correct remainder on every overflow edge case the worklog identified —
257-bit dividend with narrow modulus, both-operands-max sum, modulus
straddling the top bit of the sum, and the `m = 1` fast-path. The PRs
#10001 and #10078 fixes (item #37) are present in 26.5.0 and exercised
by the harness without surfacing any new asymmetry. Other clients defer
to mature shared libraries on this opcode pair (item #37). Osaka
introduces no change. This item closes the Besu-`UInt256` audit cluster
(#37, #41, #46, #47); the upstream property-based suite is the
continuing regression net.
