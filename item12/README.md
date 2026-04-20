---
item: 12
title: BLS12-381 MSM discount tables
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 12. BLS12-381 MSM discount tables

**Status: No divergence found**

All five clients use identical 128-entry discount tables for G1MSM and G2MSM gas calculation. Formula: `gas = k * mul_cost * discount[min(k,128)-1] / 1000`.

## Erigon re-audit note

**#12 BLS12-381 MSM discount tables** — `contracts.go:947-952,1051-1055` look up `params.Bls12381MSMDiscountTableG1`/`G2` keyed on `min(k, tableLen)`. Tables are the 128-entry EIP-2537 values shared across all clients.
