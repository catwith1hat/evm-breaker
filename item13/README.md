---
item: 13
title: BLS12-381 G2 coordinate ordering (Fp2)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 13. BLS12-381 G2 coordinate ordering (Fp2)

**Status: No divergence found**

EVM format: `c0(real) || c1(imaginary)` for each Fp2 element. Verified all clients handle the swap correctly:
- bls12_381 crate `to_uncompressed()` outputs `c1||c0` — ethrex swaps in `parse_g2_point` and output encoding.
- blst `Serialize()` outputs `c1||c0` — nethermind swaps in `EncodeRaw`. reth's `encode_g2_point` uses `fp[0]`=c0, `fp[1]`=c1 directly.
- gnark-crypto uses `A0`=real, `A1`=imaginary — go-ethereum/besu encode in correct order natively.

## Erigon re-audit note

**#13 G2 coordinate ordering (Fp2)** — `contracts.go:1214` constructs `G2Affine{X: E2{A0: x0, A1: x1}, Y: E2{A0: y0, A1: y1}}` and encoding at `contracts.go:1248-1257` writes `A0` before `A1`. EVM format is `c0||c1` (real||imag) per EIP-2537 — gnark's `A0=real, A1=imag` so no swap needed.
