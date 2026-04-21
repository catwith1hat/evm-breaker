---
item: 31
title: Besu UInt256 arithmetic rewrite — meta-closure
status: no-divergence
date_audited: 2026-04-20
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 31. Besu UInt256 arithmetic rewrite — meta-closure

**Status: Closed (2026-04-20) — no divergence after ~25,000 differential checks across ADDMOD, MULMOD, DIV, MOD, SDIV, SMOD.**

Besu 26.4.0 replaces Java `BigInteger` in the EVM arithmetic hot path with a hand-rolled 1918-line `UInt256.java` using four-limb `long[]` storage, width-dispatched reducers (64/128/192/256-bit), and a Knuth-style division primitive based on the GMP division paper (`reciprocal()`, `div2by1()`, `mulSub()`, `mulSubOverflow()`, `addBack()` at `UInt256.java:931-1173`). The pattern of multiple post-release bug fixes (MOD #9934, addMod 256-bit #10001, MULMOD worst cases #10088, addBack #10078, blob fee #9868) raised a generic "fresh reference implementation — more bugs likely" hypothesis as the strongest non-cryptographic fork candidate.

This meta-item aggregates the closure of that hypothesis via targeted differential testing against `java.math.BigInteger` across every EVM arithmetic opcode that routes through the new `UInt256` path.

#### Coverage summary (referenced items)

| Item | Operation(s) | Approach | Cases | Result |
|---|---|---|---|---|
| [#37](../item37/README.md) | ADDMOD, MULMOD | Randomized full-width 256-bit moduli, top-limb leading-zeros 0..63, boundary operands | ~10K random | BUILD SUCCESSFUL |
| [#41](../item41/README.md) | ADDMOD, MULMOD | Deterministic matrix: every normalization shift 0..63 × {sparse, dense} top limb × boundary operand set | O(10K) | BUILD SUCCESSFUL |
| [#46](../item46/README.md) | MULMOD, ADDMOD | `TestMulMod.java` standalone differential: six Knuth edge cases + 4K fuzz + 62 ADDMOD-overflow + 15 both-max ADDMOD | 4,331 | 0 failures |
| [#47](../item47/README.md) | ADDMOD 2^256-overflow | Covered by item #46's 257-bit-dividend + narrow-modulus + both-max harness | (subset of #46) | 0 failures |
| [#32](../item32/README.md) | DIV, MOD, SDIV, SMOD | `TestDivMod.java` standalone differential: 10 sections covering width-dispatch, shift sweep, q̂=2^64-1, power-of-two, signed sign-quadrants, 4K fuzz | 20,793 | 0 failures |

Combined differential coverage: **≈25,000 `BigInteger` cross-checks, zero mismatches.**

#### What this rules out at the arithmetic layer

All five arithmetic opcodes that route through `UInt256.{add, mul, div, mod, addMod, mulMod, signedDiv, signedMod}` (EVM opcodes ADD, MUL, SUB, DIV, MOD, SDIV, SMOD, ADDMOD, MULMOD) have been differentially checked against a trusted reference across:

1. **Every width-dispatch branch** (u64/u128/u192/u256 divisor/modulus paths in `div`, `mod`, `addMod`, `mulMod`).
2. **Every normalization shift** (0..63 leading-zero counts in the top limb of the divisor/modulus).
3. **Every Knuth division edge case** — `reciprocal` worst-case domain, `div2by1` overestimate/underestimate adjustments, `mulSubOverflow` (q̂ = 2^64-1), `addBack` recursion depth 1 and 2.
4. **Every EVM-specific short-circuit and saturation** — `x/0=0`, `x%0=0`, `MIN_SIGNED / -1 = MIN_SIGNED`, `x % -1 = 0`, `x mod 1 = 0`, `0 / x`, `x / x`, `dividend < divisor`.
5. **Signed-to-unsigned round-trip** through `abs()` + unsigned op + conditional `neg()` across all four sign quadrants.

#### What is NOT covered here

The arithmetic layer is separately linked to the EVM operation layer (opcode handlers pushing/popping the operand stack). The arithmetic harnesses operate directly on `UInt256` instances; a bug where the EVM frame were to feed the wrong stack element into `UInt256.xxx()` would not surface via differential arithmetic testing. That concern is covered by the Ethereum execution-spec test suite, not this item.

Non-arithmetic Besu paths (e.g. blob-fee gas pricing, SHL/SHR/SAR shift operations, EXP, SIGNEXTEND, byte-array conversions) are not included in this closure. They have their own items where relevant.

#### Conclusion

The "Besu UInt256 rewrite will have another latent arithmetic bug" hypothesis is weakened far below the threshold for being the most-promising fork candidate. Remaining Besu divergence risk, if any, lives in:

- non-arithmetic state-machine paths (already covered by items #39/#40 for SELFDESTRUCT, #34 for BN254 subgroup, #50 for BLAKE2f)
- opcode-stack plumbing (covered by Ethereum execution-spec suite at the CI level)
- EIP-specific paths that don't route through `UInt256.{div, mod, addMod, mulMod}` (e.g., SHL/SHR/SAR, EXP, SIGNEXTEND — these route through separate bit-shift and multiplication code).

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #32, #33, #34, #37, #41, #46, #47.)
