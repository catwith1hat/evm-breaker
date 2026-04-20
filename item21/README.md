---
item: 21
title: KZG point evaluation precompile (0x0a)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 21. KZG point evaluation precompile (0x0a)

**Status: No divergence found**

ethrex uses `kzg-rs` (pure Rust) by default; go-ethereum uses `go-kzg-4844` (gnark-crypto); reth/nethermind use `c-kzg` (C). All three paths:
- Require exactly 192 bytes input
- Verify versioned_hash = SHA256(commitment) with byte[0] = 0x01
- Delegate z/y < BLS_MODULUS validation to the underlying library (none check at precompile level)
- Return constant 64-byte output (FIELD_ELEMENTS_PER_BLOB || BLS_MODULUS)
- Gas: 50000 (constant)

kzg-rs uses `bls12_381::Scalar::from_bytes` which rejects z >= r. go-kzg-4844 uses gnark-crypto's `fr.Element.SetBytes` which also validates. Both reject the same inputs. No divergence path found.

## Erigon re-audit note

**#21 KZG point evaluation (0x0a)** — `common/crypto/kzg/kzg.go:106`: `PointEvaluationPrecompile` via `github.com/crate-crypto/go-eth-kzg` (distinct library from geth's go-kzg-4844 and reth's c-kzg — three independent libraries). 192-byte length check, SHA256-based versioned-hash check with 0x01 prefix, 64-byte constant output.
