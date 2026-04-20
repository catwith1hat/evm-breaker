---
item: 37
title: Besu UInt256 full-width 256-bit stress tests
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 37. Besu UInt256 full-width 256-bit stress tests

**Status: No divergence found**

Added two focused Besu tests to target the least-covered part of the new `UInt256` implementation:
- `addModRandomFullWidth256Boundary`
- `mulModRandomFullWidth256Boundary`

Test strategy:
- Force **full-width 256-bit moduli** (`u3 != 0`) so execution stays on the `UInt256` reducer path.
- Randomize top-limb leading zeros from **0 to 63** to stress normalization shifts in `modReduceNormalised`.
- Bias operands toward boundary values: `m-1`, `m`, `m+1`, `2^256-1`, `2^256-m`, one-hot values, and random 256-bit values.
- Compare against Java `BigInteger`.

Execution:
- `./gradlew :evm:test --tests org.hyperledger.besu.evm.UInt256Test.addModRandomFullWidth256Boundary --tests org.hyperledger.besu.evm.UInt256Test.mulModRandomFullWidth256Boundary`
- Result: **BUILD SUCCESSFUL**

This substantially reduces confidence in the remaining generic "fresh Besu UInt256 bug" hypothesis. Any remaining arithmetic divergence is likely narrower than broad MULMOD/ADDMOD reducer breakage.

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #31, #32, #34, #41, #46, #47.)
