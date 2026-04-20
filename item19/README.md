---
item: 19
title: BLS12-381 pairing identity handling
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 19. BLS12-381 pairing identity handling

**Status: No divergence (theoretical)**

ethrex passes identity points to `multi_miller_loop` directly, while reth skips pairs with infinity points. Mathematically `e(O, Q) = 1` in Gt, so skipping is equivalent to including. Both produce correct results. All 106 go-ethereum pairing test vectors pass (see [item17/README.md](../item17/README.md)).

## Erigon re-audit note

**#19 BLS12-381 pairing identity** — `contracts.go` pairing path uses gnark's `bls12381.PairingCheck`; gnark handles identity points natively.
