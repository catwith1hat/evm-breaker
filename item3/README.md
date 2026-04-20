---
item: 3
title: ModExp gas calculation — exponent=0 / BitLen underflow (Nethermind)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 3. ModExp gas calculation — exponent=0 / BitLen underflow (Nethermind)

**Status: No divergence found**

Nethermind line: `iterationCount = (uint)Math.Max(1, exponent.BitLen - 1);`
- `UInt256.BitLen` returns `int`, so `0 - 1 = -1`, `Math.Max(1, -1) = 1`. Correct per spec.
- All clients produce iteration_count=1 for exponent=0 (spec: `max(0, 1) = 1`).

## Erigon re-audit note

**#3 ModExp exp=0 (EIP-2565)** — `contracts.go:480-565`. With `expLen=0 → expHeadExplicitBytes=[]`, `expBitWidth=0`, then `expHeadBits = max(0,1) - 1 = 0`, `adjExpLen = max(8*0 + 0, 1) = 1`. Correctly yields iteration_count=1, matching spec.
