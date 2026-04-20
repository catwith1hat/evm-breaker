---
item: 34
title: CVE-2025-30147 (besu bn254 subgroup check)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 34. CVE-2025-30147 (besu bn254 subgroup check)

**Status: Fixed in CTF version**

CVE-2025-30147: besu bn254 ecAdd/ecMul accepted G2 points not in the correct subgroup. Fixed in besu 25.3.0. Since CTF version is 26.4.0, this is already patched. Not exploitable.

## Erigon re-audit note

**#31–#34, #37, #41, #46–#47** — Besu-specific `UInt256` audits; not applicable to erigon (which uses the battle-tested `holiman/uint256` library). (Bullet shared with items #31, #32, #37, #41, #46, #47.)
