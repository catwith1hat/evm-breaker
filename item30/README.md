---
item: 30
title: revm-precompile v32.1.0 fixes
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 30. revm-precompile v32.1.0 fixes

**Status: Already applied in CTF version**

Two fixes in revm-precompile v32.1.0:
- ModExp output padding fix (`left_pad_vec_be`)
- KZG/BLS decompression fix
Both are already in the reth CTF version (v2.0.0-45).

## Erigon re-audit note

**#30 revm-precompile v32.1.0 fixes** — reth-specific; not applicable.
