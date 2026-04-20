---
item: 1
title: BLS12-381 G1Add / G2Add (ethrex manual implementation)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 1. BLS12-381 G1Add / G2Add (ethrex manual implementation)

**Status: No divergence found**

ethrex manually implements G1Add (0x0b) and G2Add (0x0d) using lambdaworks field arithmetic instead of a library. All other clients use gnark-crypto or blst.

- Ran all 112 go-ethereum G1Add test vectors through lambdaworks: **all pass**.
- Ran all 112 go-ethereum G2Add test vectors through lambdaworks: **all pass**.
- Fp2 representation ordering verified: lambdaworks uses `[c0, c1]` matching EVM encoding.
- Point-at-infinity, doubling, negation cases all handled correctly.
- Affine addition formula is standard and correct.

## Erigon re-audit note

**#1 G1Add / G2Add** — `execution/vm/contracts.go:906-933,1009-1037`. Uses gnark-crypto `bls12381.G1Affine.Add` / `G2Affine.Add` (projective internally). Exact input length enforced (`len(input) != 256` / `!= 512`). Field decoding via `decodeBLS12381FieldElement` (`contracts.go:1223-1237`): checks top 16 bytes = 0, then `fp.BigEndian.Element` rejects values ≥ p. Same library path as go-ethereum/besu. No manual affine arithmetic, so ethrex-style y=0 division-by-zero is unreachable.
