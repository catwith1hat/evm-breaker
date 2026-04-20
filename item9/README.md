---
item: 9
title: BLS12-381 G2ADD division-by-zero (ethrex affine y=0)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 9. BLS12-381 G2ADD division-by-zero (ethrex affine y=0)

**Status: No divergence — mathematically impossible**

ethrex uses manual affine arithmetic for G2ADD and divides by `2*y` during point doubling. If a valid on-curve point had y=Fp2(0,0), ethrex would hit `DivisionByZero` while other clients (using projective coordinates) would correctly return the identity point.

However, y=0 requires x³ = -b' = -(4+4i) in Fp2. Algebraic analysis:
- If x = a(1-i) with a³=2 in Fp, then x³ = 2(-2-2i) = -4-4i. But 2^((p-1)/3) ≠ 1 mod p, so 2 is NOT a cube in Fp.
- More generally, (-4-4i)^((p²-1)/3) ≠ 1 in Fp2 (computed numerically), so **-4-4i is not a cube in Fp2 at all**.
- Therefore no y=0 points exist on E': y² = x³ + (4+4i). The division-by-zero cannot be triggered.

## Erigon re-audit note

**#9 BLS12-381 G2ADD y=0 trap** — gnark-crypto uses projective coordinates internally, never divides by y. Mathematically unreachable anyway (-4-4i is not a cube in Fp2).
