---
item: 20
title: BN254 precompile review
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 20. BN254 precompile review

**Status: No divergence found**

ethrex validates coordinates < ALT_BN128_PRIME before `Fq::from_be_bytes_mod_order`, so no silent reduction. ecMul scalar uses `FrArk::from_be_bytes_mod_order` (reduces mod r) but BN254 G1 has cofactor 1, so all on-curve points have order r — reduction is mathematically correct. G2 coordinate ordering in pairing matches EIP-197 (x_im, x_re, y_im, y_re → QuadExtField::new(re, im)).

## Erigon re-audit note

**#20 BN254 precompile review** — confirmed gnark-crypto path (see [item6/README.md](../item6/README.md)); `IsInSubGroup()` applied in both ecMul and ecPairing.
