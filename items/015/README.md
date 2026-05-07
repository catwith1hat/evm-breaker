---
status: final
impact: mainnet-everyone
last_update: 2026-05-07
builds_on: []
eips: [EIP-2537]
splits: [ethrex]
# main_md_summary: ethrex BLS12-381 `from_uncompressed` misinterpreted byte[0]=0x40 as the infinity flag, returning the identity point instead of rejecting coords ≥ p (5-vs-1; fixed upstream in ethrex 28f3e58677)
remediated: true
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 15: BLS12-381 `parse_coordinate` missing modulus validation — infinity-flag bug (ethrex, fixed)

## Summary

A prior ethrex bug allowed a BLS12-381 field coordinate with value ≥ p
(specifically byte[0] = 0x40, interpreted by the bls12_381 crate as the BLS
infinity flag) to bypass modulus validation and return the identity point
instead of an error. This produced a 5-vs-1 divergence on G1MSM, G2MSM, and
PAIRING. The fix was merged in ethrex commit `28f3e58677`: `parse_coordinate`
was replaced by `parse_bls12_padded_fp` + `parse_bls12_g1` (at
`provider.rs:724`) which uses `Fp::from_bytes` — a strict < p check. The fix
is confirmed present in the current ethrex. No Osaka/Fusaka changes required.

## Question

ethrex's original `parse_coordinate` extracted the 48-byte field element from
the 64-byte padded EVM encoding and passed it to `G1Affine::from_uncompressed`
from the bls12_381 crate. That function interprets the top three bits of byte 0
as BLS12-381 serialisation flags (bit 6 = 0x40 = "infinity"). Any coordinate
with byte[0] = 0x40 would be misinterpreted as the identity flag. Valid
EIP-2537 coordinates always have byte[0] ∈ [0x00, 0x1A] (since p < 2^381 and
byte[0] of p is 0x1A). The question is whether the fix is complete and no
similar issue remains in the current code.

## Hypotheses

- **H1.** The current ethrex code uses `Fp::from_bytes` (strict < p) rather
  than `from_uncompressed` (flag-bit interpretation) for all BLS12-381
  precompiles.
- **H2.** A coordinate with byte[0] = 0x40 (value ≥ p) is now rejected by
  ethrex with an error, not treated as infinity.
- **H3.** All other clients were already correct (strict < p check) at the
  time of the original bug and remain so.
- **H4.** No Osaka/Fusaka fork re-introduces or changes the relevant code path.

## Findings

### geth

`core/vm/contracts.go:1255–1269`. `decodeBLS12381FieldElement` validates
top-16 bytes then calls gnark's `fp.BigEndian.Element` which rejects ≥ p:

```go
// core/vm/contracts.go:1255–1269
func decodeBLS12381FieldElement(in []byte) (fp.Element, error) {
    for i := 0; i < 16; i++ {
        if in[i] != byte(0x00) {
            return fp.Element{}, errBLS12381InvalidFieldElementTopBytes
        }
    }
    var res [48]byte
    copy(res[:], in[16:])
    return fp.BigEndian.Element(&res)   // rejects coord >= p
}
```

A coordinate with byte[0] = 0x40 has a non-zero first byte → rejected at the
top-16 check before reaching gnark. H3 ✓ H4 ✓.

### besu

Delegates to native `LibGnarkEIP2537` (gnark-crypto). gnark uses
`SetBytesCanonical` which rejects any coordinate ≥ p. H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go`. `decodeBLS12381FieldElement` is byte-for-byte
identical to geth — same top-16 zero check and `fp.BigEndian.Element` strict
< p rejection. H3 ✓ H4 ✓.

### revm

`crates/precompile/src/bls12_381/blst.rs:571–578`. The blst backend's
`read_fp`:

```rust
// blst.rs:571–578
fn read_fp(input: &[u8; FP_LENGTH]) -> Result<blst_fp, PrecompileHalt> {
    if !is_valid_be(input) {                      // is_valid_be: *input < MODULUS_REPR
        return Err(PrecompileHalt::NonCanonicalFp);
    }
    unsafe { blst_fp_from_bendian(&mut fp, input.as_ptr()); }
    Ok(fp)
}
// blst.rs:614: fn is_valid_be(input: &[u8; 48]) -> bool { *input < MODULUS_REPR }
```

`MODULUS_REPR[0] = 0x1A < 0x40`, so `is_valid_be([0x40, ...])` is false →
`NonCanonicalFp`. H3 ✓ H4 ✓.

### ethrex

**Prior buggy code**: `parse_coordinate` in the old `precompiles.rs:1943`
passed raw bytes to `G1Affine::from_uncompressed`. That function treats bit 6
of byte 0 as the BLS infinity flag; a 0x40-prefixed coordinate was silently
decoded as the identity point.

**Current code** (`crates/common/crypto/provider.rs:724–750`):

```rust
// provider.rs:724–750
fn parse_bls12_g1((x_bytes, y_bytes): ([u8;48],[u8;48])) -> Result<G1Affine, CryptoError> {
    let x = Fp::from_bytes(&x_bytes)          // strict < p; no flag-bit interpretation
        .into_option()
        .ok_or(CryptoError::InvalidInput("G1 x coordinate >= field modulus"))?;
    let y = Fp::from_bytes(&y_bytes)
        .into_option()
        .ok_or(CryptoError::InvalidInput("G1 y coordinate >= field modulus"))?;
    // ... on-curve check ...
    Ok(affine)
}
```

The LEVM precompile layer (`precompiles.rs:1046–1053`) validates the 16-byte
zero padding before passing to the crypto backend:

```rust
// precompiles.rs:1046–1053
fn parse_bls12_padded_fp(padded: &[u8; 64]) -> Result<[u8; 48], VMError> {
    if padded[..16] != [0u8; 16] {
        return Err(PrecompileError::ParsingInputError.into());
    }
    Ok(padded[16..64].try_into()?)
}
```

A coordinate with byte[0] = 0x40 is rejected at the padding check (first byte
is non-zero). Even without the padding check, `Fp::from_bytes` on the 48-byte
unpadded value would reject ≥ p. H1 ✓ H2 ✓ H4 ✓.

### nethermind

`Nethermind.Evm.Precompiles/std/`. `TryDecodeRaw` uses the blst library for
field element decoding; blst rejects coordinates ≥ p (same as revm/blst). H3
✓ H4 ✓.

## Cross-reference table

| Client | H1: Fp::from_bytes (ethrex) | H2: 0x40-coord rejected | H3: was already correct | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | n/a | ✓ top-16 check + gnark < p | ✓ | ✓ |
| besu | n/a | ✓ LibGnark SetBytesCanonical | ✓ | ✓ |
| erigon | n/a | ✓ identical to geth | ✓ | ✓ |
| revm | n/a | ✓ `is_valid_be` < MODULUS | ✓ | ✓ |
| ethrex | ✓ `Fp::from_bytes` at `provider.rs:729` | ✓ padding check + `Fp::from_bytes` | n/a (was bug) | ✓ |
| nethermind | n/a | ✓ blst via `TryDecodeRaw` | ✓ | ✓ |

## Empirical tests

The original divergence was reproduced in `verify_fork/` using this crafted
G1MSM input (160 bytes, k=1):

```
x = 0x0000_0000_0000_0000_0000_0000_0000_0000_4000...  (byte[16]=0x40, value > p)
y = 0x0000...0000                                       (zero)
scalar = 1
```

- **Old ethrex**: `from_uncompressed` sees 0x40 = infinity flag → returns identity →
  G1MSM returns 128 zero bytes (success).
- **All other clients**: coordinate ≥ p → error.

At the current ethrex version (`v10.0.0-9-g274fb64411`):
- `parse_bls12_padded_fp` rejects the 0x40 byte in the padding check immediately.
- `Fp::from_bytes` would also reject it if the padding check were bypassed.
- No divergence remains.

The `fork_demo/` Rust crate demonstrates the original bls12_381 vs blst
difference. The `verify_fork/` crate is the EF-style reproducer.

## Mainnet reachability

Pre-fix: **mainnet-everyone**. Any sender could call G1MSM (`0x0c`),
G2MSM (`0x0e`), or PAIRING (`0x0f`) with an EIP-2537-shaped input where
some 48-byte coordinate had `byte[0] = 0x40` (a value ≥ p, which the
spec mandates be rejected). Other clients returned the
`InvalidFieldElement` error; ethrex's `parse_coordinate` →
`G1Affine::from_uncompressed` interpreted the `0x40` bit as the BLS
serialization "infinity" flag and returned the identity point. The
diverging precompile result propagated to the calling frame's stack →
diverging gas accounting → diverging state root.

Post-fix: section retained for historical reference. ethrex commit
`28f3e58677` replaced the offending decoder with `Fp::from_bytes`
(strict < p check). Confirmed in current ethrex (`v10.0.0-9-g274fb64411`)
at `crates/common/crypto/provider.rs:724`. Audit role on this item is
closed (`remediated: true`).

## Conclusion

Fixed. H1 and H2 confirmed: ethrex now uses `Fp::from_bytes` (strict < p) in
`provider.rs:724` via `parse_bls12_g1`, eliminating the flag-bit confusion. H3
confirmed: all other clients were already clean — geth/erigon reject at the
top-16 padding check, blst-based clients (revm, nethermind) reject via
`is_valid_be < MODULUS`, besu via gnark `SetBytesCanonical`. H4 confirmed: no
Osaka/Fusaka changes. The fix was merged in ethrex commit `28f3e58677`.
