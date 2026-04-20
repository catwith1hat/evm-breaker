---
item: 47
title: Besu ADDMOD overflow edge
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 47. Besu ADDMOD overflow edge

**Status: Closed — low yield. Covered by `item46/TestMulMod.java` (addMod cases (6) above).**

All four worklog concerns were addressed: sum-crosses-2^256 with 64-bit and 128-bit moduli, both operands = 2^256 - 1, modulus = top bit of sum (`m = 2^255 ± k`), and modulus = 1 (62 mul + add tests). Zero failures.

See also [item46/README.md](../item46/README.md) for the full harness and test matrix.

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). *(Bullet shared with items #31, #32, #34, #37, #41, #46 — last item in this group.)*
