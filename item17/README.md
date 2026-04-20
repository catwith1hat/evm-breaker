---
item: 17
title: BLS12-381 refactored code — full go-ethereum test vector suite
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 17. BLS12-381 refactored code — full go-ethereum test vector suite

**Status: No divergence found — all 892 tests pass**

After ethrex updated to commit `28f3e58677`, the BLS precompile code was significantly refactored:
- `parse_coordinate` → `parse_bls12_padded_fp` (padding only) + `Fp::from_bytes` (modulus validation)
- `from_uncompressed` replaced by `new_unchecked(x, y)` + explicit `is_on_curve()` checks
- lambdaclass bls12_381 fork changed from `expose-fp-struct` to `expose-affine-constructors` branch
- Crypto operations moved to `provider.rs` behind `Crypto` trait

Ran all go-ethereum BLS12-381 test vectors through the bls12_381 crate (ethrex code path):
- G1ADD: 112 success + 6 fail-rejection = all pass
- G1MSM: 154 success + 7 fail-rejection = all pass
- G2ADD: 112 success + 6 fail-rejection = all pass
- G2MSM: 153 success + 7 fail-rejection = all pass
- MAP_FP_TO_G1: 105 success + 5 fail-rejection = all pass
- MAP_FP2_TO_G2: 105 success + 5 fail-rejection = all pass
- PAIRING: 106 success + 9 fail-rejection = all pass

## Files

- `test-vectors/` — Rust harness that runs all 892 go-ethereum BLS12-381 test vectors through the ethrex (bls12_381 crate) code path.

## Erigon re-audit note

**#17 Full BLS test vector suite** — erigon uses the same gnark-crypto library as go-ethereum; the 892-vector cross-check that passed for geth/ethrex also applies here transitively.
