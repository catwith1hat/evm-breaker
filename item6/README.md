---
item: 6
title: BN254 ecAdd/ecMul/ecPairing
status: open
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 6. BN254 ecAdd/ecMul/ecPairing

**Status: Partially investigated**

- ethrex uses `ark_bn254::Fq::from_be_bytes_mod_order()` but validates coordinates < p first via `validate_bn254_g1_coords()`, so no silent reduction occurs.
- Subgroup checks in ecPairing are present in both go-ethereum and ethrex.
- No divergence identified yet.

## Erigon re-audit note

**#6 BN254** — `common/crypto/bn254/gnark_bn254.go` `UnmarshalCurvePointG1` uses gnark `SetBytesCanonical` (rejects ≥ p) + `IsInSubGroup()`. `UnmarshalCurvePointG2` unpacks EIP-197 order (X.A1 | X.A0 | Y.A1 | Y.A0). Pairing via gnark-crypto. No silent modular reduction.
