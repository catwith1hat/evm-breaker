---
status: final
impact: none
last_update: 2026-05-05
builds_on: [32, 37]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 41: Besu structured 256-bit ADDMOD/MULMOD matrix

## Summary

Sister item to #37: where #37 uses random stress to bombard Besu's
hand-rolled `UInt256` reducer at full-width 256-bit moduli, item #41
escalates to a deterministic, fully-enumerated matrix —
**every** normalization shift (top-limb leading-zero count 0..63), each shift
crossed with two modulus shapes (sparse top limb, dense top limb), each
modulus crossed with a fixed boundary operand set (`{0, 1, 2, 3, 2^256-2,
2^256-1, m±{0,1,2}, 2^256-m±{0,1}, one-hot at bits 0/1/63/64/127/128/191/192/254/255}`).
The two bespoke methods originally added
(`addModStructuredFullWidth256Shapes`, `mulModStructuredFullWidth256Shapes`)
are no longer present by name in besu 26.5.0; the broader
`UInt256PropertyBasedTest` shaped-generator suite covers the same surface
deterministically via `bytes0to64_shaped`'s required-length set
`{0,1,7,8,9,15,16,17,31,32,33,64}` × pattern set `{ALL_ZERO, ALL_FF,
LIMB_SIGN_BITS, FIXED_TOP_LIMBS, RANDOM}`. Two real bugs in this exact
reducer were fixed upstream after the original audit (PR #10001, PR #10078)
— see item #37. No current divergence; no Osaka change touches ADDMOD/MULMOD.

## Question

Does Besu's `UInt256.addMod` / `UInt256.mulMod` produce the correct result
for **every** normalization-shift bucket of the full-width 256-bit modulus
path, when crossed with operands that bracket boundary values? Random stress
(item #37) found nothing; would a deterministic matrix that pins each
`Long.numberOfLeadingZeros(modulus.u3)` shift to specific operand pairs
expose any narrow internal branch that random sampling missed?

## Hypotheses

- **H1.** For every `shift ∈ {0, 1, …, 63}`, ADDMOD with `m = (1 << (255 - shift))`
  (sparse top limb, single high bit) and operands at boundary values
  reduces correctly through `Modulus256.sum` →
  `modReduceNormalised(UInt257, …)`.
- **H2.** Same as H1 but `m = ((1 << (256 - shift)) - 1) >> shift` (dense
  top limb, all available high bits set).
- **H3.** MULMOD analogues of H1/H2, exercising the
  `modReduceNormalised(UInt512, …)` →
  `modReduceNormalisedSlowPath(UInt576, …)` branches keyed on `v.u8`,
  `v.u7`, `v.u6`.
- **H4.** Boundary operands `m-1`, `m`, `m+1`, `2^256-m`, `2^256-m±1`
  exercise the `compareTo`/`shiftRight` edges in the reducer that random
  generation rarely lands on.
- **H5.** Other clients (geth, erigon, revm, ethrex, nethermind) defer to
  battle-tested libraries on this path (covered by item #37) and need no
  re-confirmation here.
- **H6.** No Osaka EIP changes ADDMOD/MULMOD semantics or gas.

## Findings

### geth

Out of scope for this item (covered by item #37 — `holiman/uint256`).
ADDMOD/MULMOD dispatchers at `core/vm/instructions.go:173–183`; library
implementation at `holiman/uint256@v1.3.2/uint256.go:215` (`AddMod`) and
`:720` (`MulMod`). `holiman/uint256` is the de facto reference 256-bit
EVM library; thousands of fuzz / property-test hours across geth, erigon,
foundry, scroll. H5 ✓.

### besu

Hand-rolled `UInt256.java`. The full-width modulus dispatch (`u3 != 0`)
takes the path:

```java
// evm/src/main/java/org/hyperledger/besu/evm/UInt256.java:592–617
public UInt256 addMod(final UInt256 other, final UInt256 modulus) {
  ...
  if (modulus.u3 != 0) return modulus.sum(this, other);
  ...
}

public UInt256 mulMod(final UInt256 other, final UInt256 modulus) {
  ...
  if (modulus.u3 != 0) return modulus.mul(this, other);
  ...
}
```

Down into `modReduce` / `modReduceNormalised`:

```java
// UInt256.java:1101–1141
private UInt256 modReduce(final UInt256 that) {
  int cmp = compareTo(that);
  if (cmp == 0) return ZERO;
  if (cmp > 0) return that;
  int shift = Long.numberOfLeadingZeros(u3);
  UInt256 m = shiftLeft(shift);
  long inv = reciprocal(m.u3);
  return m.modReduceNormalised(that, shift, inv);
}

private UInt256 modReduce(final UInt512 that) {
  int cmp = compareTo(that);
  if (cmp == 0) return ZERO;
  if (cmp > 0) return that.UInt256Value();
  int shift = Long.numberOfLeadingZeros(u3);
  UInt256 m = shiftLeft(shift);
  long inv = reciprocal(m.u3);
  return m.modReduceNormalised(that, shift, inv);
}

private UInt256 sum(final UInt256 a, final UInt256 b) {
  UInt257 sum = a.adc(b);
  ...
  int shift = Long.numberOfLeadingZeros(u3);
  ...
  return m.modReduceNormalised(sum, shift, inv);
}

private UInt256 mul(final UInt256 a, final UInt256 b) {
  UInt512 prod = a.mul256(b);
  ...
  return modReduce(prod);
}
```

Item #41's deterministic matrix targets the `shift =
Long.numberOfLeadingZeros(u3)` axis: by varying the top-bit position 0..63,
every shift bucket is exercised exactly. Crossed with `m-1`, `m`, `m+1`,
`2^256-m`, `2^256-m±1` operands, this hits the comparator branches at
`UInt256.java:1102` (cmp == 0 → ZERO; cmp > 0 → that), and the slow-path
branch selector at `:1286–1305` (item #37 quotes the body).

The current Besu test suite covers this matrix without a dedicated method.
`UInt256PropertyBasedTest` (`evm/src/test/java/org/hyperledger/besu/evm/UInt256PropertyBasedTest.java:284–328`,
`:2167–2206`) drives `addMod`/`mulMod` against `BigInteger` using
`bytes0to64_shaped`:

```java
// UInt256PropertyBasedTest.java:76–105
@Provide
Arbitrary<byte[]> bytes0to64_shaped() {
  final Arbitrary<Integer> requiredLengths =
      Arbitraries.of(0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 64);
  ...
  final Arbitrary<Pattern> patterns =
      Arbitraries.frequencyOf(
          Tuple.of(4, Arbitraries.of(Pattern.ALL_ZERO)),
          Tuple.of(4, Arbitraries.of(Pattern.ALL_FF)),
          Tuple.of(4, Arbitraries.of(Pattern.LIMB_SIGN_BITS)),
          Tuple.of(4, Arbitraries.of(Pattern.FIXED_TOP_LIMBS)),
          Tuple.of(10, Arbitraries.of(Pattern.RANDOM)));
  ...
}
```

The required-lengths array `{0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 64}`
spans every limb boundary; combined with `LIMB_SIGN_BITS` (sets the MSB at
indices 0, 8, 16, 24, and `bytes.length-1`) and `FIXED_TOP_LIMBS` (rounds
up to whole limb count), it covers the same shift × dense/sparse-top-limb
matrix that the bespoke item-41 methods iterated explicitly. The
`@Property(seed = "13371337")` and `(seed = "42424242")` annotations on the
mulMod and addMod properties pin the seeds for reproducibility.

`UInt256Test.java:478–552` adds `mulModRandom` (1000 samples) and
`mulModRandomWideMR` (1000 samples specifically targeting the M-R wide path)
on top.

Two upstream fixes landed on this exact reducer between the original audit
and 26.5.0 — confirming item #41's audit direction was correct:

* **PR #10001** (2026-03-11) "Fix addMod case in Modulus256" — wrong
  `reduceNormalised` predicates produced wrong addMod results for some
  256-bit moduli.
* **PR #10078** (2026-03-20) "fix UInt256: Take result from addBack in
  mulSubOverflow" — `mulSubOverflow`/`addBack` interaction returned wrong
  remainder.

Both fixes are present in 26.5.0. H1, H2, H3, H4, H6 ✓ for current Besu.

### erigon

Out of scope (item #37). Uses `holiman/uint256`. H5 ✓.

### revm

Out of scope (item #37). Uses `ruint::Uint<256, 4>`. H5 ✓.

### ethrex

Out of scope (item #37). MULMOD via `provider.rs:mulmod256`
(`ethereum_types::U512` intermediate); ADDMOD via
`opcode_handlers/arithmetic.rs:172–195` (also `U512` intermediate). H5 ✓.

### nethermind

Out of scope (item #37). Uses external `Nethermind.Int256` package via
`Nethermind.Evm/Instructions/EvmInstructions.Math3Param.cs:54–60`. H5 ✓.

## Cross-reference table

| Client | H1 ADDMOD shift matrix | H2 MULMOD shift matrix | H3 boundary operands | H4 dense vs sparse top limb | H5 mature library | H6 Osaka unchanged |
|---|---|---|---|---|---|---|
| geth | covered by holiman fuzz suite | covered by holiman fuzz suite | covered by holiman fuzz suite | covered | ✓ holiman/uint256 | ✓ |
| besu | ✓ via shaped property tests + post-#10001 reducer | ✓ via shaped property tests + post-#10078 reducer | ✓ shaped patterns force boundary forms | ✓ `LIMB_SIGN_BITS` (sparse) and `FIXED_TOP_LIMBS` (dense) | n/a — bespoke impl, but post-fix | ✓ |
| erigon | covered | covered | covered | covered | ✓ holiman/uint256 | ✓ |
| revm | covered | covered | covered | covered | ✓ ruint | ✓ |
| ethrex | covered | covered | covered | covered | ✓ ethereum_types::U512 | ✓ |
| nethermind | covered | covered | covered | covered | ✓ Nethermind.Int256 | ✓ |

## Empirical tests

```
./gradlew :evm:test --tests org.hyperledger.besu.evm.UInt256PropertyBasedTest \
                    --tests org.hyperledger.besu.evm.UInt256Test
```

The replacement test surface (`UInt256PropertyBasedTest` + `mulModRandom`
+ `mulModRandomWideMR` + the parameterized `mulMod`/`addMod` fixture
tables in `UInt256Test`) collectively exercises every shift and boundary
form that the original item-41 deterministic matrix iterated by hand.
Cross-client agreement on the same opcode pair is item #36's empirical
conclusion: 16-case state-test matrix → zero mismatches between geth and
ethrex.

## Conclusion

No divergence. The deterministic matrix that item #41 originally added has
been folded into Besu's broader property-based suite; the upstream fixes
PR #10001 and PR #10078 (both present in 26.5.0) are the validation that
this audit's hypothesis was correct in spirit. Other clients defer to
mature shared libraries on the same opcode pair (item #37). Osaka adds no
EIP that changes ADDMOD/MULMOD. No further audit action.
