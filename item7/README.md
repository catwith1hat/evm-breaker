---
item: 7
title: EIP-7883 / EIP-7823 (Osaka ModExp changes)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 7. EIP-7883 / EIP-7823 (Osaka ModExp changes)

**Status: Not applicable**

These EIPs are Osaka-only (not yet live). Prague fork does not enable them.

## Erigon re-audit note

**#7 EIP-7883 / EIP-7823** — `contracts.go:487-491,586-597` are gated by `c.osaka`. Prague uses `&bigModExp{eip2565: true}` (line 195), so the Osaka-only upper bounds (`base/exp/mod ≤ 1024`) and the 16× adjExpFactor do **not** apply at Prague.
