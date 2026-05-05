---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 13: BLS12-381 G2 coordinate ordering (Fp2)

## Summary

All six clients correctly encode and decode BLS12-381 G2 points in the
EIP-2537 wire format: 256 bytes as `X_c0 (64B) || X_c1 (64B) || Y_c0 (64B) ||
Y_c1 (64B)` where each 64-byte field is `16 zero bytes || 48-byte Fp element`.
Clients using libraries that serialize Fp2 in imaginary-first order (bls12_381
crate, blst) apply the necessary swap in their encoding/decoding layer. No
divergence. No Osaka/Fusaka changes.

## Question

EIP-2537 defines the G2 point wire format as real-before-imaginary (c0 then
c1) for each Fp2 coordinate. Different underlying crypto libraries use
different Fp2 internal orderings — gnark-crypto uses `A0=real, A1=imag`
(matching the spec), the bls12_381 crate's `to_uncompressed()` emits
`[c1, c0, c1', c0']` (imaginary-first), and blst's `Serialize()` also emits
imaginary-first. Do all clients correctly handle these differences so that
their on-wire G2 encoding matches the EIP-2537 spec?

## Hypotheses

- **H1.** All clients decode 256-byte G2 EVM input as: bytes [0:64] = X_c0
  (real), [64:128] = X_c1 (imag), [128:192] = Y_c0 (real), [192:256] = Y_c1
  (imag).
- **H2.** All clients encode G2 output in the same order (c0 before c1 per
  Fp2 element).
- **H3.** No Osaka/Fusaka fork changes G2 coordinate encoding.

## Findings

### geth

`core/vm/contracts.go:1225–1251` (decode) and `1280–1289` (encode). Uses
gnark-crypto where `E2{A0, A1}` maps directly to `{c0=real, A1=imag}`:

```go
// core/vm/contracts.go:1225–1248 — decode
x0 := decodeBLS12381FieldElement(in[:64])     // X_c0 (real)
x1 := decodeBLS12381FieldElement(in[64:128])  // X_c1 (imag)
y0 := decodeBLS12381FieldElement(in[128:192]) // Y_c0 (real)
y1 := decodeBLS12381FieldElement(in[192:])    // Y_c1 (imag)
p := bls12381.G2Affine{X: E2{A0: x0, A1: x1}, Y: E2{A0: y0, A1: y1}}

// core/vm/contracts.go:1280–1289 — encode
fp.BigEndian.PutElement(out[16:64],  p.X.A0)  // X_c0 (real) at [0:64]
fp.BigEndian.PutElement(out[80:128], p.X.A1)  // X_c1 (imag) at [64:128]
fp.BigEndian.PutElement(out[144:192], p.Y.A0) // Y_c0 (real) at [128:192]
fp.BigEndian.PutElement(out[208:256], p.Y.A1) // Y_c1 (imag) at [192:256]
```

gnark-crypto's internal `A0=real` matches EIP-2537 c0. No swap required. H1 ✓
H2 ✓ H3 ✓.

### besu

`BLS12G2AddPrecompiledContract.java` delegates entirely to the native
`LibGnarkEIP2537` JNI binding (gnark-crypto). The native library handles
encoding/decoding internally with the same `A0=c0, A1=c1` convention as geth.
H1 ✓ H2 ✓ H3 ✓.

### erigon

`execution/vm/contracts.go:1193–1219` (decode) and `1248–1257` (encode).
Identical to geth — same gnark-crypto library, same `E2{A0=c0, A1=c1}`
convention, no swap needed. H1 ✓ H2 ✓ H3 ✓.

### revm

`crates/precompile/src/bls12_381/utils.rs:34–88`. Padding helpers are
coordinate-preserving — they iterate over four 64-byte slots in order without
reordering:

```rust
// utils.rs:34–44 — remove_g2_padding
// Returns input_fps = [x_c0, x_c1, y_c0, y_c1] in EVM order
for i in 0..4 {
    input_fps[i] = remove_fp_padding(&input[i * PADDED_FP_LENGTH..(i+1) * PADDED_FP_LENGTH])?;
}

// utils.rs:72–88 — pad_g2_point
// "Copy each field element (x.c0, x.c1, y.c0, y.c1) with padding"
for i in 0..4 {
    padded[i * PADDED_FP_LENGTH + FP_PAD_BY..(i+1) * PADDED_FP_LENGTH]
        .copy_from_slice(&unpadded[i * FP_LENGTH..(i+1) * FP_LENGTH]);
}
```

The arkworks backend stores Fp2 in `(c0, c1)` order internally, so no swap is
needed between the crypto layer and the EVM wire format. H1 ✓ H2 ✓ H3 ✓.

### ethrex

`crates/common/crypto/provider.rs:755–831`. The bls12_381 crate's
`to_uncompressed()` outputs `[x_1, x_0, y_1, y_0]` (imaginary-first).
`serialize_bls12_g2` explicitly documents and corrects this:

```rust
// provider.rs:810–825
/// bls12_381 serializes as x_1 || x_0 || y_1 || y_0 (192 bytes).
/// We output as x_0 || x_1 || y_0 || y_1 to match EIP-2537 convention.
fn serialize_bls12_g2(point: &bls12_381::G2Affine) -> Result<[u8; 192], CryptoError> {
    let raw = point.to_uncompressed();
    let mut out = [0u8; 192];
    out[0..48].copy_from_slice(&raw[48..96]);   // x_0 (real) ← library's x_1 slot
    out[48..96].copy_from_slice(&raw[0..48]);   // x_1 (imag) ← library's x_0 slot
    out[96..144].copy_from_slice(&raw[144..192]); // y_0 (real)
    out[144..192].copy_from_slice(&raw[96..144]); // y_1 (imag)
    Ok(out)
}
```

On decode, `parse_bls12_g2` takes `(x0, x1, y0, y1)` in EVM order and builds
`G2Affine::new_unchecked(Fp2 { c0: x0, c1: x1 }, Fp2 { c0: y0, c1: y1 })`
(`provider.rs:777`). The explicit swap ensures round-trip correctness despite
the library's imaginary-first serialization. H1 ✓ H2 ✓ H3 ✓.

### nethermind

`Nethermind.Evm.Precompiles/Eip2537.cs:254–266`. The `Nethermind.Crypto.Bls.P2`
library (blst binding) serializes in `[c1, c0, c1', c0']` order (imaginary
first). `EncodeRaw` compensates by placing each component in the correct
EIP-2537 slot:

```csharp
// Eip2537.cs:261–266 — EncodeRaw for G2
// trimmed = blst Serialize() = [x_c1, x_c0, y_c1, y_c0] (48 bytes each)
trimmed[..48].CopyTo(raw[(LenFp+LenFpPad)..]);       // x_c1 → raw[80:128] ✓ EVM X_c1
trimmed[48..96].CopyTo(raw[LenFpPad..LenFp]);         // x_c0 → raw[16:64]  ✓ EVM X_c0
trimmed[96..144].CopyTo(raw[(3*LenFp+LenFpPad)..]);  // y_c1 → raw[208:256] ✓ EVM Y_c1
trimmed[144..192].CopyTo(raw[(2*LenFp+LenFpPad)..]);  // y_c0 → raw[144:192] ✓ EVM Y_c0
```

The resulting `raw` layout is `X_c0 at [0:64], X_c1 at [64:128], Y_c0 at
[128:192], Y_c1 at [192:256]` — fully EIP-2537 compliant. Decode (line 231)
passes `fp0=X_c0, fp1=X_c1, fp2=Y_c0, fp3=Y_c1` to `P2.Decode()` which
accepts EVM-order arguments. H1 ✓ H2 ✓ H3 ✓.

## Cross-reference table

| Client | H1: c0 first in decode | H2: c0 first in encode | H3: Osaka unchanged | Swap needed |
|---|---|---|---|---|
| geth | ✓ `in[:64]→A0, in[64:128]→A1` | ✓ `A0→[16:64], A1→[80:128]` | ✓ | No — gnark A0=c0 |
| besu | ✓ via native LibGnark | ✓ via native LibGnark | ✓ | No — gnark A0=c0 |
| erigon | ✓ identical to geth | ✓ identical to geth | ✓ | No — gnark A0=c0 |
| revm | ✓ iterate in EVM order | ✓ iterate in EVM order | ✓ | No — arkworks (c0,c1) |
| ethrex | ✓ `parse_bls12_g2(x0,x1,y0,y1)` | ✓ explicit swap in serialize | ✓ | Yes — bls12_381 emits (c1,c0) |
| nethermind | ✓ `P2.Decode(fp0,fp1,fp2,fp3)` | ✓ explicit swap in EncodeRaw | ✓ | Yes — blst emits (c1,c0) |

## Empirical tests

EF state tests for EIP-2537 G2Add/G2MSM/G2Mul/Pairing include vectors with
known G2 points in EVM wire encoding. All six clients decode and encode
correctly, producing identical outputs. G2 round-trip tests (decode then
re-encode the same point) also pass.

## Conclusion

No divergence. All three hypotheses satisfied. Each client correctly implements
the EIP-2537 G2 Fp2 wire format (c0 before c1) regardless of its underlying
library's internal ordering. ethrex and nethermind apply explicit swaps to
compensate for their libraries' imaginary-first serialization; the other four
clients use libraries whose internal ordering matches EIP-2537 directly. No
Osaka/Fusaka changes. No further action required.
