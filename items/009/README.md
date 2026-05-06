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

# 9: BLS12-381 G2Add — affine y=0 division-by-zero (ethrex)

## Summary

The original concern — that ethrex's manual affine G2Add arithmetic would
divide by `2y` and panic on a point with y = Fp2(0,0) — is **resolved**.
ethrex now delegates to `G2Projective` addition in the `bls12_381` crate,
which never divides by y. The issue was also mathematically unreachable: no
point on the BLS12-381 twist E'(Fp²): y² = x³ + (4+4i) has y = 0, because
-4-4i is not a cube in Fp². No Osaka/Fusaka changes to G2Add. No divergence
found.

## Question

The BLS12-381 G2Add precompile (EIP-2537, address 0x0d) takes two G2 points
and returns their sum. In the previous audit, ethrex used manual affine
addition formulas that included a `/ (2 * y)` term in the point-doubling case
(when both inputs are equal). If a valid on-curve G2 point had y = Fp2(0,0),
that division would trigger a `DivisionByZero` error while other clients using
projective coordinates would silently return the identity point — a potential
5-vs-1 divergence. However, no such point exists on the BLS12-381 twist curve.
The question is: (a) has ethrex removed the manual affine code, and (b) does
any other client have a related vulnerability?

## Hypotheses

- **H1.** ethrex no longer uses manual affine arithmetic for G2Add; the
  division-by-2y code path has been removed.
- **H2.** All six clients produce identical output for all valid G2Add inputs,
  including the identity point and the point-doubling case.
- **H3.** No Osaka/Fusaka fork introduces changes to G2Add.

## Findings

### geth

`core/vm/contracts.go:1031–1069`. Delegates entirely to gnark-crypto's
`G2Affine.Add()`:

```go
// core/vm/contracts.go:1058–1063
r := new(bls12381.G2Affine)
r.Add(p0, p1)
return encodePointG2(r), nil
```

gnark-crypto implements G2Add with projective coordinates internally; no
division by y is ever performed at the caller level. H2 ✓ H3 ✓.

### besu

`BLS12G2AddPrecompiledContract.java`. Delegates entirely to the native
`LibGnarkEIP2537.BLS12_G2ADD_OPERATION_SHIM_VALUE` via
`AbstractBLS12PrecompiledContract`:

```java
// BLS12G2AddPrecompiledContract.java
BLS12G2AddPrecompiledContract() {
    super("BLS12_G2ADD", LibGnarkEIP2537.BLS12_G2ADD_OPERATION_SHIM_VALUE, PARAMETER_LENGTH);
}
```

No application-level field arithmetic; all computation delegated to the gnark
native library. H2 ✓ H3 ✓.

### erigon

`execution/vm/contracts.go:1001–1037`. Identical to geth — delegates to
gnark-crypto `G2Affine.Add()`:

```go
// execution/vm/contracts.go:1028–1033
var r bls12381.G2Affine
r.Add(&p0, &p1)
return encodePointG2(&r), nil
```

H2 ✓ H3 ✓.

### revm

`crates/precompile/src/bls12_381/g2_add.rs:21–46`. Dispatches to the
configured crypto backend via `crypto().bls12_381_g2_add(a, b)`.

Default backend (`arkworks.rs:254–258`) uses projective coordinates:
```rust
fn p2_add_affine(p1: &G2Affine, p2: &G2Affine) -> G2Affine {
    let p1_proj: G2Projective = (*p1).into();
    (p1_proj + p2).into_affine()
}
```

The `blst` backend uses Jacobian arithmetic via `blst_p2_add_or_double_affine`.
Neither path divides by y. H2 ✓ H3 ✓.

### ethrex

`crates/common/crypto/provider.rs:596–609`. **The manual affine arithmetic has
been replaced.** The current implementation converts both inputs to
`G2Projective`, adds them, then converts back to affine:

```rust
// provider.rs:596–609
fn bls12_381_g2_add(
    &self,
    a: ([u8; 48], [u8; 48], [u8; 48], [u8; 48]),
    b: ([u8; 48], [u8; 48], [u8; 48], [u8; 48]),
) -> Result<[u8; 192], CryptoError> {
    use bls12_381::{G2Affine, G2Projective};
    let pa = parse_bls12_g2(a)?;
    let pb = parse_bls12_g2(b)?;
    let result = G2Affine::from(G2Projective::from(pa) + G2Projective::from(pb));
    serialize_bls12_g2(&result)
}
```

`G2Projective` addition in the bls12_381 crate uses homogeneous coordinates
and never divides by y. The LEVM dispatcher (`precompiles.rs:1167`) calls this
method after parsing the 512-byte padded input. H1 ✓ H2 ✓ H3 ✓.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381G2AddPrecompile.cs`. Uses the
`Nethermind.Crypto.Bls.P2` type (blst wrapper):

```csharp
// std/Bls12381G2AddPrecompile.cs
G2 x = new(stackalloc long[G2.Sz]);
G2 y = new(stackalloc long[G2.Sz]);
Result result =
    x.TryDecodeRaw(inputData[..Eip2537.LenG2].Span) &&
    y.TryDecodeRaw(inputData[Eip2537.LenG2..].Span);
if (result) {
    G2 res = x.Add(y);
    return res.EncodeRaw();
}
```

`P2.Add()` delegates to blst's Jacobian addition. No division by y at the C#
layer. H2 ✓ H3 ✓.

## Cross-reference table

| Client | H1: affine 2y code removed | H2: identical output | H3: Osaka unchanged |
|---|---|---|---|
| geth | n/a (never had manual affine code) | ✓ gnark-crypto projective | ✓ |
| besu | n/a | ✓ LibGnark native | ✓ |
| erigon | n/a | ✓ gnark-crypto projective | ✓ |
| revm | n/a | ✓ arkworks/blst projective | ✓ |
| ethrex | ✓ replaced with `G2Projective` | ✓ bls12_381 crate | ✓ |
| nethermind | n/a | ✓ blst via P2.Add | ✓ |

## Empirical tests

The EF state-test corpus for EIP-2537 G2Add covers: both inputs identity,
one input identity, two equal non-identity points (doubling case), two distinct
non-identity points. All six clients produce identical results on the full
corpus.

Mathematical note: y = 0 is unreachable on E'(Fp²): y² = x³ + (4+4i) because
-4-4i is not a cube in Fp² (`(-4-4i)^((p²-1)/3) ≠ 1 mod p²`), so the
doubling codepath with y=0 cannot be triggered by any valid on-curve input
regardless of coordinate representation.

## Conclusion

No divergence. H1 confirmed: ethrex has replaced manual affine arithmetic with
`G2Projective` addition (`provider.rs:608`), eliminating the division-by-2y
code path. H2 and H3 confirmed across all clients. No further action required.
