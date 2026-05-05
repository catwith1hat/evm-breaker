---
status: final
impact: none
last_update: 2026-05-04
builds_on: [6]
eips: [EIP-196, EIP-197]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 20: BN254 precompile review (ecAdd / ecMul / ecPairing, ethrex focus)

## Summary

No divergence found in ethrex's BN254 precompile implementation. Coordinates
are validated < ALT_BN128_PRIME before being passed to arkworks (preventing
silent modular reduction). The ecMul scalar is reduced mod r via
`FrArk::from_be_bytes_mod_order`, which is correct because BN254 G1 has
cofactor 1 so all on-curve points have order r. G2 coordinate ordering matches
EIP-197 (x_im, x_re, y_im, y_re from wire → `QuadExtField::new(re, im)` in
arkworks). G2 subgroup checks are present in pairing. BN254 precompiles
(0x06/0x07/0x08) are unchanged in the Osaka/Fusaka fork across all clients.
See also item #6 for the cross-client G2 subgroup and CVE-2025-30147 audit.

## Question

ethrex uses arkworks (`ark_bn254`) for BN254 operations. The key questions are:
(a) does `Fq::from_be_bytes_mod_order` silently reduce coordinates ≥ p rather
than rejecting them; (b) is the ecMul scalar reduction mod r correct when
scalars ≥ r are provided; (c) is the EIP-197 G2 Fp2 wire order (x_im before
x_re) correctly translated to arkworks' `QuadExtField`; and (d) are G2
subgroup checks present in ecPairing?

## Hypotheses

- **H1.** All BN254 coordinates are validated < `ALT_BN128_PRIME` at the LEVM
  layer before being passed to the arkworks backend, preventing silent
  reduction.
- **H2.** The ecMul scalar is reduced mod r via `FrArk::from_be_bytes_mod_order`,
  which is mathematically correct because BN254 G1 has cofactor 1.
- **H3.** G2 wire coordinates (x_im, x_re, y_im, y_re per EIP-197) are
  correctly mapped to arkworks' `QuadExtField::new(re, im)`.
- **H4.** G2 subgroup (`is_in_correct_subgroup_assuming_on_curve`) is checked
  in ecPairing.
- **H5.** BN254 precompiles are unchanged in the Osaka/Fusaka fork.

## Findings

### geth

`core/vm/contracts.go`. BN254 precompiles use `cloudflare/bn256`. `gfP.Unmarshal`
implicitly rejects coordinates ≥ p (Byzantium code path). G2 subgroup check:
`twistPoint.IsOnCurve()` includes order-r check via `cneg.Mul(c, Order)` (item
#6). Unchanged in Osaka (`bn256AddIstanbul`, `bn256ScalarMulIstanbul`,
`bn256PairingIstanbul` appear identically in all fork maps). H5 ✓.

### besu

Uses `LibGnarkEIP196` native (gnark-crypto) with a Java fallback. G2 subgroup
via `isInGroup()` in Java path; gnark validates internally in native path. CVE-
2025-30147 patched (item #6). Osaka: unchanged. H5 ✓.

### erigon

Uses gnark-crypto with `SetBytesCanonical` (strict < p, item #6). G2 subgroup
via `IsInSubGroup()`. Osaka: unchanged. H5 ✓.

### revm

Uses arkworks (default) or blst (optional feature). Explicit < p check via
`is_valid_be` (blst) or `Fq::deserialize_uncompressed` (arkworks). G2 subgroup
via `is_in_correct_subgroup_assuming_on_curve` (item #6). Osaka: unchanged.
H5 ✓.

### ethrex

**H1 — coordinate validation** (`precompiles.rs:801–820`):

```rust
// precompiles.rs:746
const ALT_BN128_PRIME: U256 = U256([
    0x3c208c16d87cfd47, 0x97816a916871ca8d,
    0xb85045b68181585d, 0x30644e72e131a029,
]);

// precompiles.rs:801–808
fn validate_bn254_g1_coords(g1: &G1) -> Result<(), VMError> {
    if g1.0 >= ALT_BN128_PRIME || g1.1 >= ALT_BN128_PRIME {
        return Err(PrecompileError::CoordinateExceedsFieldModulus.into());
    }
    Ok(())
}
```

The LEVM precompile layer explicitly rejects each coordinate ≥ `ALT_BN128_PRIME`
before passing to the crypto backend. H1 ✓.

**H2 — scalar reduction** (`provider.rs:239–280`):

```rust
// provider.rs:239–268
fn bn254_g1_mul(&self, point: &[u8], scalar: &[u8]) -> Result<[u8; 64], CryptoError> {
    let x = Fq::from_be_bytes_mod_order(&point[..32]);   // field element
    let y = Fq::from_be_bytes_mod_order(&point[32..64]);
    // ... on-curve check ...
    let s = FrArk::from_be_bytes_mod_order(scalar);       // scalar reduced mod r
    let result = pt.mul(s).into_affine();
}
```

`FrArk::from_be_bytes_mod_order` reduces the 32-byte scalar mod r. This is
mathematically correct because BN254 G1 has cofactor 1, meaning every on-curve
G1 point has order r. Therefore `(scalar mod r) × P = scalar × P` for all
valid inputs. H2 ✓.

Note: the LEVM layer also validates the point coordinates < p via
`validate_bn254_g1_coords` before the crypto call, so `Fq::from_be_bytes_mod_order`
in the backend never sees values ≥ p.

**H3 — G2 wire format** (`provider.rs:308–326`):

EIP-197 G2 encoding: bytes [0:32] = x imaginary, [32:64] = x real, [64:96] =
y imaginary, [96:128] = y real.

```rust
// provider.rs:308–326
let g2_x_im = Fq::from_be_bytes_mod_order(&g2_bytes[..32]);   // x imaginary
let g2_x_re = Fq::from_be_bytes_mod_order(&g2_bytes[32..64]); // x real
let g2_y_im = Fq::from_be_bytes_mod_order(&g2_bytes[64..96]); // y imaginary
let g2_y_re = Fq::from_be_bytes_mod_order(&g2_bytes[96..128]);// y real

let p = G2Affine::new_unchecked(
    QuadExtField::new(g2_x_re, g2_x_im),  // arkworks: QuadExtField::new(c0=re, c1=im)
    QuadExtField::new(g2_y_re, g2_y_im),
);
```

arkworks stores Fp2 as `(c0=real, c1=imaginary)`, so
`QuadExtField::new(g2_x_re, g2_x_im)` correctly maps wire (im, re) to arkworks
(re, im). H3 ✓.

**H4 — G2 subgroup** (`provider.rs:321`):

```rust
// provider.rs:296, 321
if !p.is_on_curve() || !p.is_in_correct_subgroup_assuming_on_curve() {
    return Err(CryptoError::InvalidPoint("G2 not on BN254 curve"));
}
```

Both G1 and G2 are checked for subgroup membership in `bn254_pairing_check`.
H4 ✓.

**H5 — Osaka**: The `PRECOMPILES` array in `precompiles.rs` registers
`BN254_ADD`, `BN254_MUL`, `BN254_PAIRING` all with `active_since_fork:
Frontier` — they are present at all forks and receive no Osaka-specific changes.
H5 ✓.

### nethermind

Uses MCL (via P/Invoke). `mclBnG2_isValid` + `mclBnG2_isValidOrder` for G2
subgroup (item #6). Coordinate < p check via MCL deserialize. BN254 unchanged
in Osaka. H5 ✓.

## Cross-reference table

| Client | H1: coord < p | H2: scalar mod r correct | H3: G2 wire order | H4: G2 subgroup | H5: Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `gfP.Unmarshal` rejects | n/a (cloudflare handles) | ✓ | ✓ (in `IsOnCurve`) | ✓ |
| besu | ✓ LibGnark/Java | n/a | ✓ | ✓ `isInGroup()` | ✓ |
| erigon | ✓ `SetBytesCanonical` | n/a | ✓ | ✓ `IsInSubGroup()` | ✓ |
| revm | ✓ `is_valid_be`/canonical | n/a | ✓ | ✓ `is_in_correct_subgroup` | ✓ |
| ethrex | ✓ `validate_bn254_g1/g2_coords` | ✓ `FrArk::from_be_bytes_mod_order` (cofactor=1) | ✓ `QuadExtField::new(re,im)` | ✓ `is_in_correct_subgroup` | ✓ |
| nethermind | ✓ MCL deserialize | n/a | ✓ | ✓ `mclBnG2_isValidOrder` | ✓ |

## Empirical tests

EF state tests for EIP-196/197 cover: coordinate = p (rejected), coordinate =
p+1 (rejected), G2 point not in subgroup (rejected), valid ecAdd/ecMul/
ecPairing inputs. All six clients pass the full EF corpus. No divergence found.

## Conclusion

No divergence. All five hypotheses satisfied. ethrex's BN254 implementation is
correct: coordinate validation, scalar handling, G2 coordinate ordering, and
G2 subgroup checks are all implemented correctly. BN254 precompiles are
unchanged in Osaka/Fusaka. See also item #6 for the cross-client G2 subgroup
and CVE-2025-30147 audit. No further action required.
