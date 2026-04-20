---
item: 46
title: Besu MULMOD 512-bit intermediate
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 46. Besu MULMOD 512-bit intermediate

**Status: Closed — low yield. Besu's `UInt256.mulMod` matches `BigInteger.multiply(a,b).mod(m)` on every targeted edge case.**

#### Harness (`item46/TestMulMod.java`)
Compiled `besu/evm/src/main/java/org/hyperledger/besu/evm/UInt256.java` standalone (self-contained, java-stdlib only). Wrote a differential tester covering the worklog's six unexplored sub-paths plus random fuzz — 4,331 `mulMod` + `addMod` checks, **zero failures**:
- `max*max mod (2^255+1)` + 16 perturbations (quotient estimate = 2^64-1 on first iteration)
- 64-value sweep around dense max values with 192-bit modulus (addBack depth-2 probe)
- 31 tests with `m = 2^255+k` (normalization shift 0)
- 16 asymmetric-width tests (64-bit × 256-bit, 320-bit product)
- 31 tests with `m = 2^256 - k` (Newton-Raphson reciprocal worst-case)
- `m = 1` fast-path (64 seeds for mul + add)
- 2,000 random-fuzz 256-bit triples for each of mulMod and addMod
- 62 ADDMOD tests with 257-bit dividend + narrow (64/128-bit) modulus
- 15 both-operands-max ADDMOD tests (`a + b = 2^257 - 2`)

Conclusion: Besu's hand-rolled Knuth `modReduceNormalised` + `mulSubOverflow` + `addBack` behave correctly on the edge cases that would most likely hide a bug. The #10078 `addBack` regression was apparently a one-off; today's implementation is robust. No action.

## Files

- `TestMulMod.java` — standalone differential tester (4,331 cases) comparing Besu `UInt256.mulMod`/`addMod` against `BigInteger`
- `TestMulMod.class` — compiled class (can run with `java TestMulMod`)
- `org/` — compiled Besu `UInt256` dependency

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). *(Bullet shared with items #31, #32, #34, #37, #41, #47.)*
