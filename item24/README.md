---
item: 24
title: Recent security fixes review
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 24. Recent security fixes review

**Status: Not applicable to Prague**

Commit 1858fece94 fixes 4 vulnerabilities in atomic batch/APPROVE opcodes — these are ethrex-specific features (EIP-8141 frame transactions), not standard Prague EVM opcodes. Cannot trigger via standard transactions.

## Erigon re-audit note

**#24 Recent security fixes** — ethrex-specific (EIP-8141 frames); not applicable to erigon.
