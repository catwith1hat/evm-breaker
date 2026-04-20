---
item: 15
title: BLS12-381 `parse_coordinate` missing modulus validation (ethrex) — INFINITY FLAG BUG
status: no-divergence
date_audited: original (fixed in ethrex commit 28f3e58677; reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 15. BLS12-381 `parse_coordinate` missing modulus validation (ethrex) — INFINITY FLAG BUG

**Status: FIXED in latest ethrex (commit 28f3e58677)**

ethrex's `parse_coordinate` function (`precompiles.rs:1943`) validates that the 16-byte padding is zero and extracts the 48-byte coordinate, but does NOT check that the coordinate value is < p (the BLS12-381 field modulus). The coordinate is then passed to `G1Affine::from_uncompressed()` (or G2 equivalent) from the `bls12_381` crate.

The `bls12_381` crate's `from_uncompressed` interprets the top 3 bits of byte[0] as BLS serialization flags:
- Bit 7 (0x80): compression flag
- Bit 6 (0x40): infinity flag
- Bit 5 (0x20): sort flag

EIP-2537 uses raw big-endian field element encoding with NO flag bits. Since the BLS12-381 modulus p = 0x1a0111ea..., valid field elements always have the top 3 bits clear (0x1a = 0b00011010). But if an attacker sends a coordinate with byte[0] = 0x40 (value > p), the crate interprets this as the "infinity" flag and returns the identity point instead of rejecting the input.

**Affected precompiles**: G1MSM (0x0c), G2MSM (0x0e), PAIRING (0x0f) — all that use `parse_g1_point`/`parse_g2_point` with the bls12_381 crate. G1ADD and G2ADD are NOT affected (they use lambdaworks with explicit `>= MODULUS` checks).

**Forking input for G1MSM (0x0c)**:
```
Input (160 bytes, 1 pair):
  x: 0x0000000000000000000000000000000040000000000000000000000000000000
     0000000000000000000000000000000000000000000000000000000000000000
  y: 0x0000000000000000000000000000000000000000000000000000000000000000
     0000000000000000000000000000000000000000000000000000000000000000
  scalar: 0x0000000000000000000000000000000000000000000000000000000000000001
```

**Client behavior**:
- **ethrex**: `from_uncompressed` sees infinity flag (0x40) → returns identity. MSM computes `1 * identity = identity`. Precompile succeeds, returns 128 zero bytes.
- **reth** (blst): `blst_fp_from_bendian` stores 0x40...0 as Fp value > p. `blst_p1_affine_on_curve` returns false. Precompile fails.
- **go-ethereum** (gnark-crypto): Field element validation rejects value ≥ p. Precompile fails.
- **nethermind** (blst): Same as reth — fails.
- **besu** (LibGnarkEIP2537): Same as go-ethereum — fails.

**Verified**: Rust test at `verify_fork/` confirms divergence between bls12_381 crate and blst.

**Note**: This bug was fixed in the latest ethrex (verified at commit `28f3e58677`). The code was refactored: `parse_coordinate` replaced by `parse_bls12_padded_fp` + `parse_bls12_g1` which uses `Fp::from_bytes` (rejects >= p) instead of `G1Affine::from_uncompressed` (had flag-bit confusion). No longer exploitable.

## Files

- `verify_fork/` — Rust crate that reproduces the divergence between the bls12_381 crate (ethrex path) and blst (reth/nethermind path) on the crafted 0x40 infinity-flag input.

## Erigon re-audit note

**#15 `parse_coordinate` infinity-flag bug (ethrex)** — not applicable; erigon's `decodeBLS12381FieldElement` does strict `< p` via gnark `fp.BigEndian.Element`, no serialization-flag bits interpreted.
