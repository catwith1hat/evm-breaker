---
item: 33
title: ECRECOVER edge case testing
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 33. ECRECOVER edge case testing

**Status: No divergence found**

Tested ECRECOVER (precompile 0x01) with edge case inputs through geth:
- `r = secp256k1_n` → empty return (correct, r must be < n)
- `r = n - 1` → empty return (valid r but no valid curve point)
- `s = n` → empty return (correct, s must be < n)
- `v = 0` (not 27/28) → empty return
- `hash = 0` → empty return or valid recovery depending on r,s

All match expected behavior. No divergence vector.

## Erigon re-audit note

**#33 ECRECOVER edge cases** — erigon's predicates match geth (see [item4/README.md](../item4/README.md)). Same empty-return behavior for invalid r/s/v.
