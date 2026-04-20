---
item: 2
title: BLS12-381 MAP_FP2_TO_G2 with zero input (ethrex hardcoded constant)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 2. BLS12-381 MAP_FP2_TO_G2 with zero input (ethrex hardcoded constant)

**Status: No divergence found**

ethrex hardcodes `FP2_ZERO_MAPPED_TO_G2` (precompiles.rs:74-87) for the zero-input case.
Verified against blst `blst_map_to_g2` with zero Fp2 input: **exact match**.

## Erigon re-audit note

**#2 MAP_FP2_TO_G2 with zero input** — `contracts.go:1300-1327`. Uses `bls12381.MapToG2(E2{A0: c0, A1: c1})` directly — no hardcoded constant. Library output matches blst/gnark reference.
