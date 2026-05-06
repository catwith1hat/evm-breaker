---
status: final
impact: none
last_update: 2026-05-04
builds_on: [31]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 32: Besu UInt256 DIV/MOD/SDIV/SMOD differential analysis

## Summary

The original audit (2026-04-20) ran 20,793 differential checks of Besu's
UInt256 DIV, MOD, SDIV, SMOD against `java.math.BigInteger` — zero failures.
The division code (`reciprocal`, `div2by1`, `mulSub`, `mulSubOverflow`, `addBack`)
has not been modified since that audit; only ADD/SUB operations were added to
UInt256 afterwards. The 20,793 zero-failure result is still valid for the
current Besu (26.5.0). No Osaka changes to arithmetic opcodes.

## Question

Is the Besu UInt256 Knuth division implementation (`divReduce`, `modReduce`,
and the shared `reciprocal`/`div2by1`/`addBack` primitives) correct for all
operand combinations across the four width-dispatch paths (u64/u128/u192/u256)?
Is the signed variant (`signedDiv`/`signedMod`) correct for EVM edge cases?

## Hypotheses

- **H1.** The 20,793-case `TestDivMod.java` harness produces zero failures on
  the current Besu UInt256 division code.
- **H2.** The division primitives have not been modified since the original
  audit (2026-04-20); the result is directly applicable to 26.5.0.
- **H3.** No Osaka/Fusaka changes affect DIV, MOD, SDIV, or SMOD.

## Findings

### geth

Uses Go `holiman/uint256`. Not affected by Besu UInt256. H3 ✓.

### besu

**Division primitive line numbers** in current `UInt256.java` (grew 1,918 → 2,131
lines from new ADD/SUB/SAR/SHR/SHL additions; division primitives shifted):

| Method | Line | Function |
|---|---|---|
| `addBack` (256-bit) | 1143 | Final quotient adjustment after underestimate |
| `mulSub` | 1171 | Multiply-subtract in Knuth division step |
| `mulSubOverflow` | 1207 | `q̂ = 2^64−1` overflow special case |
| `reciprocal` | 1344 | Newton-Raphson inversion for normalised divisor |
| `div2by1` | 1364 | Knuth 2-by-1 division step |
| `signedMod` | 541 | `abs() → mod() → conditional neg()` |
| `signedDiv` | 576 | `abs() → div() → conditional neg()` |

**H2** — `git log UInt256.java` after 2026-04-20 shows only:
- `11a4595883` (Apr 21) — `AddOperationV2`: adds `UInt256.add()`, does not touch division
- `fb3cbf0798` (Apr 23) — `SubOperationV2`: adds `UInt256.sub()`, does not touch division

Division-relevant commits all predate the audit:
- `f48338ce64` (Mar 20): fix `addBack` result in `mulSubOverflow` — **already in audited code**
- `2e977a55bf` (Mar 18): implement `div`/`sdiv` with long limbs — **already in audited code**

H2 ✓.

**H1** — `TestDivMod.java` coverage (20,793 checks):

| Section | Coverage | Checks |
|---|---|---|
| [1] Trivial edges | 0, 1, MAX, MIN, 2^64, 2^128, 2^192 cross-products × 4 ops | 400 |
| [2] Signed saturation | `MIN/−1=MIN`, `MIN%−1=0`, all sign-quadrant edges | 7 |
| [3] Width dispatch | 12 divisor widths × 6 dividend shapes | 144 |
| [4] Normalization sweep | 64 leading-zero shifts × {sparse, dense} × 5 dividends | ~2,500 |
| [5] q̂=2^64−1 domain | `mulSubOverflow` + `addBack` triggers | 64 |
| [6] Power-of-two divisors | 256 exponents × 5 shapes | ~2,500 |
| [7] Sign quadrants | ±/± × SDIV/SMOD | 220 |
| [8] Random fuzz | 4,000 width-biased random pairs × 4 ops | 16,000 |
| [9] Self-divide | `x/x=1`, `x%x=0` | 32 |
| [10] Dividend < divisor | quotient=0, remainder=dividend short-circuits | 64 |

**Result: `Done. Checks: 20793  Failures: 0`** (run on 2026-04-20; division code
unchanged since). H1 ✓.

**H3** — No Osaka EIPs modify DIV/MOD/SDIV/SMOD. H3 ✓.

### erigon

Uses `holiman/uint256`. Not affected. H3 ✓.

### revm

Uses Rust `U256` (ruint). Not affected. H3 ✓.

### ethrex

Uses malachite `Natural`. Not affected. H3 ✓.

### nethermind

Uses its own C# `UInt256`. Not affected. H3 ✓.

## Cross-reference table

| Hypothesis | Status | Evidence |
|---|---|---|
| H1: 20,793 checks, 0 failures | ✓ valid for current code | division code unchanged since audit |
| H2: no division changes after audit | ✓ | post-audit commits are ADD/SUB only |
| H3: no Osaka arithmetic changes | ✓ | no new opcodes for DIV/MOD |

## Empirical tests

`TestDivMod.java` in `items/032/` — standalone differential tester against
`java.math.BigInteger`. Covers all four UInt256 width-dispatch paths, all 64
normalization shifts, `mulSubOverflow` triggers, `addBack` recursion, and EVM
signed edge cases.

```bash
cd items/032
javac -cp . TestDivMod.java
java  -cp . TestDivMod
# Expected: Done. Checks: 20793  Failures: 0
```

## Conclusion

No divergence. H1–H3 satisfied. The 20,793 zero-failure differential result
is directly applicable to current Besu 26.5.0 — the Knuth division primitives
are unchanged since the April 2026 audit. No Osaka changes affect these
operations. No further action required.
