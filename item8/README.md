---
item: 8
title: Precompile input length handling
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 8. Precompile input length handling

**Status: No divergence found**

All clients require exact input lengths for BLS12-381 precompiles (e.g., exactly 256 bytes for G1Add).

## Erigon re-audit note

**#8 Precompile input lengths** — exact-equality checks across all BLS12-381 precompiles (`contracts.go:910,1013,1271,1304`) and P256 (`contracts.go:1365`). No `>=`/`<=` leniency.
