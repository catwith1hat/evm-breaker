---
item: 16
title: BLS12-381 scalar reduction in MSM (Scalar::from_raw mod r)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 16. BLS12-381 scalar reduction in MSM (Scalar::from_raw mod r)

**Status: No divergence**

Investigated whether `Scalar::from_raw` (Montgomery reduction mod r) produces different results from blst's 256-bit double-and-add. Since BLS12-381 G1 has order r, `scalar * P = (scalar mod r) * P` for all on-curve points. Both paths produce identical results mathematically. No divergence possible.

## Erigon re-audit note

**#16 Scalar reduction in MSM** — `contracts.go:983,1087`: `scalars[i].SetBytes(...)` on gnark `fr.Element`. Mathematically equivalent across clients (`s*P = (s mod r)*P` on order-r groups).
