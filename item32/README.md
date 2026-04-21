---
item: 32
title: Besu UInt256 reciprocal/div2by1 deep analysis (DIV/MOD/SDIV/SMOD)
status: no-divergence
date_audited: 2026-04-20
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 32. Besu UInt256 reciprocal/div2by1 deep analysis — DIV/MOD/SDIV/SMOD differential

**Status: Closed (2026-04-20) — 20,793 differential checks vs `BigInteger`, zero failures.**

Original deep-dive into besu's Knuth division primitives (`reciprocal()`, `div2by1()`, `mulSub()`, `mulSubOverflow()`, `addBack()` at `UInt256.java:931-1173`) identified no bug but flagged that each **width-dispatch** (64/128/192/256-bit divisor) has its own independent `divReduce` implementation. Items #37/#41/#46/#47 tested the shared `modReduceNormalised` core via ADDMOD/MULMOD exhaustively; DIV and MOD re-use the same primitives (`reciprocal`, `div2by1`, `addBack`) but go through separate `divReduce` / `divReduceNormalised` bodies at `UInt256.java:1095, 1294, 1524, 1813`. Signed variants (`signedDiv`, `signedMod` at `UInt256.java:512-554`) route through `abs()` + unsigned `div/mod` + conditional `neg()` — adding EVM edge cases around `MIN_SIGNED / -1` saturation, `MIN_SIGNED % -1 = 0`, and `x % -1 = 0` short-circuits.

#### Harness: `TestDivMod.java` (differential vs `java.math.BigInteger`)

Self-contained Java-stdlib harness over the compiled `org.hyperledger.besu.evm.UInt256` (copied from `item46/org/`). 10 test sections, 20,793 total checks:

| Section | Purpose | Checks |
|---|---|---|
| [1] trivial edges | 0, 1, 2, MAX, MAX-1, 2^255, 2^255-1, 2^64, 2^128, 2^192 cross-product on DIV/MOD/SDIV/SMOD | 400 |
| [2] signed-overflow saturation | `MIN / -1 = MIN`, `MIN % -1 = 0`, `MIN / 1`, `MIN / -2`, `MIN % -2`, `-1 / -1`, `-1 % -1` | 7 |
| [3] width dispatch | 12 divisor widths (u64/u128/u192/u256 all at MSB-barely / MSB-set / near-max) × 6 dividend shapes on DIV/MOD | 144 |
| [4] normalization-shift sweep | 64 top-limb leading-zero counts × {sparse, dense} top-limb × 5 dividends × DIV/MOD | ~2500 |
| [5] quotient-estimate near 2^64-1 | 32 perturbations of dividend/divisor where `div2by1` produces `q̂ = MAX_U64` first iteration (`mulSubOverflow` path) | 64 |
| [6] power-of-two divisors | 256 divisor exponents × 5 dividend shapes × DIV/MOD (exercises `div2by1` degenerate case) | ~2500 |
| [7] signed sign-quadrant | 5 positive × 6 negative signed operands, all four `±/±` quadrants × SDIV/SMOD | 220 |
| [8] random fuzz | 4000 random pairs with width-biased divisor (25% u64, 25% u128, 25% u192, 25% u256) × DIV/MOD/SDIV/SMOD | 16000 |
| [9] self-divide | 8 values × {DIV, MOD, SDIV, SMOD} — `x/x=1`, `x%x=0` invariants | 32 |
| [10] dividend < divisor | 32 pairs where quotient=0, remainder=dividend — short-circuit path at `divReduce`:1098 and `modReduce`:892 | 64 |

Execution (in `item32/`):

```
javac -cp . TestDivMod.java
java -cp . TestDivMod
```

**Result: `Done. Checks: 20793  Failures: 0`.**

#### What this rules out

The harness specifically exercises:

1. **Width-dispatched `divReduce` / `modReduce` paths** — every section covers at least two widths; section [3] is a deterministic 4-width cross-product.
2. **All 64 normalization shifts** on the 256-bit divisor path via section [4] — parallels the same strategy that closed ADDMOD/MULMOD in item #41.
3. **`reciprocal` worst-case domain** — section [5] targets divisors near 2^255 and 2^256-k where Newton-Raphson refinement sees the tightest bounds.
4. **`mulSubOverflow` (q̂ = 2^64-1) triggers** — section [5] constructs dividend/divisor pairs where the first-iteration quotient estimate hits the overflow special case at `UInt256.java:995-1025`.
5. **`addBack` recursion** — power-of-two divisors and extreme-value fuzz naturally produce underestimates that trigger `addBack`; no depth-2 recursion failure observed.
6. **Signed-to-unsigned round-trip** — sections [2] and [7] verify that `abs()` → `div()`/`mod()` → `neg()` produces the correct EVM result for every sign quadrant, including the EVM-specific `MIN_SIGNED / -1 = MIN_SIGNED` saturation that arises naturally from `abs(MIN)=MIN` and `neg(MIN)=MIN` in two's-complement 256-bit arithmetic.
7. **Short-circuits**: `cmp == 0` → `ZERO` (MOD) / `ONE` (DIV) at `UInt256.java:891, 1097`; `cmp > 0` → dividend/zero at `892, 1098`; `modulus == MAX_U256` short-circuit in `signedMod` at `:513`; `divisor.u0 == 0 || 1` specializations at `:499, 534`.

#### Why this closes the hypothesis

The original worry was "each width has its own implementation, so bugs in one width won't surface when testing another." Sections [3] and [8] deterministically and randomly cover all four widths in the DIV/MOD dispatch. The reciprocal/div2by1/mulSubOverflow/addBack primitives are the same code shared between MULMOD/ADDMOD (already cleared by items #37/#41/#46/#47 with 4,331 cases) and DIV/MOD (now cleared by item #32 with 20,793 cases). Total differential coverage across all Besu UInt256 arithmetic ops: ~25,000 cases, zero `BigInteger` mismatches.

The "fresh Besu UInt256 bug" fork hypothesis is now weakened below the threshold where further coverage likely yields divergence. Any remaining bug would live in a very narrow internal branch unreached by both randomized and structured boundary testing.

#### Files

- `TestDivMod.java` — standalone differential tester (20,793 cases) for DIV/MOD/SDIV/SMOD against `BigInteger`.
- `TestDivMod.class` — compiled class; run with `java -cp . TestDivMod`.
- `org/` — compiled Besu `UInt256` dependency (mirror of `item46/org/`).

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #31, #33, #34, #37, #41, #46, #47.)
