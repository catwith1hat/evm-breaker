---
status: final
impact: none
last_update: 2026-05-07
builds_on: [32, 37, 41, 46, 47]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 31: Besu UInt256 arithmetic rewrite — meta-closure

## Summary

The original meta-closure (2026-04-20) ran ~25,000 differential checks on
ADDMOD, MULMOD, DIV, MOD, SDIV, SMOD against `java.math.BigInteger` and found
zero mismatches. That finding stands unchanged. Since the original audit,
Besu 26.5.0 has extended the UInt256 rewrite to ADD (AddOperationV2), SUB
(SubOperationV2), and SAR/SHR/SHL. These new operations use simpler algorithms
than the Knuth division chain and are lower-risk, but have not yet been
differentially tested. No Osaka arithmetic changes.

## Question

Does the Besu UInt256 arithmetic rewrite have remaining undetected divergences?
Has the 26.5.0 release extended the UInt256 surface beyond the original closure?

## Hypotheses

- **H1.** The ~25,000 differential checks on ADDMOD, MULMOD, DIV, MOD, SDIV,
  SMOD remain valid: zero mismatches, no regression in the covered operations.
- **H2.** Since the original audit, ADD (AddOperationV2), SUB (SubOperationV2),
  and SAR/SHR/SHL now route through UInt256 — new surface not previously covered.
- **H3.** The new ADD/SUB/SAR/SHR/SHL operations are algorithmically simpler
  than the Knuth division primitives and lower-risk.
- **H4.** No Osaka/Fusaka changes affect EVM arithmetic opcodes.

## Findings

### geth

Uses `uint256` / `math/big`. Not affected by Besu UInt256. H4 ✓.

### besu

**H1 — original coverage unchanged**: Items #32, #37, #41, #46, #47 ran ~25,000
`BigInteger` cross-checks across ADDMOD, MULMOD, DIV, MOD, SDIV, SMOD — zero
failures. The underlying `UInt256.java` code for these operations (the Knuth
`reciprocal`/`div2by1`/`mulSub`/`addBack` chain at lines 1107–1234) has not
been modified since those audits; recent commits add new methods but leave the
division core intact. `UInt256.java` has grown from 1,918 to 2,131 lines,
entirely from new method additions. H1 ✓.

**H2 — new operations since original audit**:

Three commits added after the original audit (all April 2026):

*SAR/SHR/SHL moved to UInt256* (commit `8e4ef80c40`). `UInt256.java:667`:
```java
public UInt256 sar(final UInt256 shift) {
    int bitShift;
    if (shift.u3() != 0 || shift.u2() != 0 || shift.u1() != 0
        || Long.compareUnsigned(shift.u0(), 256) >= 0) { bitShift = 256; }
    else { bitShift = (int) shift.u0(); }
    long fill = (u3 < 0 ? -1L : 0);    // sign extension for SAR
    return sar0(bitShift, fill);         // SHR uses fill=0
}
```

*AddOperationV2* (commit `11a4595883`) and *SubOperationV2* (commit `fb3cbf0798`).
`AddOperationV2.java` / `SubOperationV2.java`:
```java
final UInt256 r = valueA.add(valueB);   // carry-propagation mod 2^256
// respectively:
final UInt256 r = valueA.sub(valueB);   // borrow-propagation mod 2^256
```

Both V2 operations are in the EVM v2 execution path (`EVM.java:497,499`), which
is marked experimental (`// TODO EVMv2: implement remaining opcodes in v2; until
then fall through to v1`). H2 ✓.

**H3** — ADD/SUB are simple four-limb carry/borrow propagation. SAR/SHR/SHL use
shift-and-fill on limb arrays with large-shift clamping. None involve the
`reciprocal`/`div2by1` Knuth algorithm. Substantially lower complexity. H3 ✓.

**H4** — No new arithmetic opcodes in Osaka. H4 ✓.

### erigon

Uses `holiman/uint256` Go library. Not affected. H4 ✓.

### revm

Uses Rust `U256` (ruint). Not affected. H4 ✓.

### ethrex

Uses malachite `Natural`. Not affected. H4 ✓.

### nethermind

Uses its own C# UInt256 (unrelated to Besu). Not affected. H4 ✓.

## Cross-reference table

| Operation | H1: orig valid | H2: new surface | H3: simpler | H4: Osaka unchanged |
|---|---|---|---|---|
| ADDMOD/MULMOD (items #37,#41,#46) | ✓ | n/a | n/a | ✓ |
| DIV/MOD/SDIV/SMOD (item #32) | ✓ | n/a | n/a | ✓ |
| ADD via AddOperationV2 | n/a | ✓ new | ✓ carry | ✓ |
| SUB via SubOperationV2 | n/a | ✓ new | ✓ borrow | ✓ |
| SAR/SHR/SHL via UInt256 | n/a (was excluded) | ✓ now in UInt256 | ✓ shift+clamp | ✓ |

## Empirical tests

Original audit: ~25,000 differential checks — zero mismatches (items #32, #37,
#41, #46, #47). EF state-test corpus covers ADD/SUB/SAR/SHR/SHL; Besu 26.5.0
passes the full corpus, providing empirical coverage of the new operations.

### F1 — ADD/SUB/SAR/SHR/SHL differential closure (2026-05-07)

`TestAddSubShift.java` in this directory — extends the same `BigInteger`
differential pattern from `items/032/TestDivMod.java` to the five new
operations added in besu 26.5.0. Section coverage:

1. trivial edges: 14 boundary values × 14 boundary values for ADD/SUB
2. ADD wrap-around: max+1=0, complement, doubling, x+max identity
3. SUB underflow: 0-1=max, x-x=0, x-max=x+1
4. carry/borrow propagation across all four limb boundaries (u0/u1/u2/u3)
5. shift-amount sweep 0..256 × 5 representative values per shift for
   SHL/SHR/SAR
6. shift ≥ 256 clamp (SHL/SHR → 0; SAR → 0 if positive, MAX_U256 if negative)
7. 4000 random ADD/SUB pairs + 4000 random shift triplets (biased toward
   the [0, 256) and near-256 ranges where the limb-shift code branches)
8. algebraic identities: (x+y)-y == x and (x<<k)>>k == x mod 2^(256-k)

Run from this directory:

```bash
cd items/031
javac -cp . TestAddSubShift.java
java  -cp . TestAddSubShift
```

Result on besu `26.5.0-20-gf41869ed79`:

```
Done. Checks: 25183  Failures: 0
```

The new ADD/SUB/SAR/SHR/SHL surface in besu 26.5.0 is now empirically
covered at the same depth as the original Knuth division audit.
Combined with the original closure, every UInt256 EVM-arithmetic
operation (ADD, SUB, ADDMOD, MULMOD, DIV, MOD, SDIV, SMOD,
SAR, SHR, SHL) has been differentially validated against Java
`BigInteger`.

## Conclusion

No active divergence. H1–H4 satisfied. The original audit coverage remains
valid. Three new operation categories (ADD, SUB, SAR/SHR/SHL) extend the
UInt256 surface in 26.5.0; F1 above closes the differential gap that the
prior version of this item flagged as a recommended follow-up. The "latent
arithmetic bug" hypothesis is now empirically dismissed across the full
UInt256 EVM surface.

Code citations re-verified against besu `26.5.0-20-gf41869ed79` on
2026-05-07: `UInt256.java:462` (`add`), 474 (`sub`), 667 (`sar`), 691
(`shr`), 765 (`shl`); the Knuth division core at lines 1107-1234 is
unchanged from the original audits in #32/#37/#41/#46/#47. No regressions
detected; status promoted to `final`.
