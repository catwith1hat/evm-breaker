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

# 14: BLS12-381 G1Add — identity-point (infinity) shortcut in Nethermind

## Summary

Nethermind's G1Add (EIP-2537, address 0x0b) explicitly short-circuits when
either input is the identity point, returning the other input unchanged. This
is correct per EIP-2537. All other clients rely on their underlying crypto
library's algebraic handling of the identity element. All six clients produce
the same output for infinity inputs. No divergence. No Osaka/Fusaka changes.

## Question

EIP-2537 specifies that G1Add must return the identity point if one operand is
identity + identity, and the other point if one operand is identity. Nethermind
implements this as an explicit pre-addition shortcut. The concern is whether:
(a) the validation before the shortcut is complete (field element < p, on-curve
check), so a malformed "infinity" input cannot bypass validation; and (b) the
returned bytes are the correct encoding of the other point.

## Hypotheses

- **H1.** Nethermind's infinity shortcut only fires AFTER full input validation
  (field elements < p, on-curve check), so no malformed point can trigger it.
- **H2.** When the shortcut fires, the returned bytes are the canonical EVM
  encoding of the other input point (i.e. the raw validated bytes from the
  input, re-sliced).
- **H3.** All six clients produce identical output for infinity-point G1Add
  inputs.
- **H4.** No Osaka/Fusaka fork changes G1Add infinity handling.

## Findings

### geth

`core/vm/contracts.go:926–962`. No explicit infinity check — delegates to
gnark-crypto's `G1Affine.Add()`:

```go
// core/vm/contracts.go:944–960
if p0, err = decodePointG1(input[:128]); err != nil { return nil, err }
if p1, err = decodePointG1(input[128:]); err != nil { return nil, err }
// No need to check the subgroup here, as specified by EIP-2537
p0.Add(p0, p1)
return encodePointG1(p0), nil
```

`decodePointG1` validates field elements < p and checks `IsOnCurve()`. gnark-crypto's
`Add` handles the identity element algebraically. H3 ✓ H4 ✓.

### besu

`BLS12G1AddPrecompiledContract.java`. Delegates entirely to the native
`LibGnarkEIP2537.BLS12_G1ADD_OPERATION_SHIM_VALUE` JNI binding. Validation,
infinity handling, and output encoding are all inside the gnark native library.
H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go:898–933`. Identical structure to geth — no explicit
infinity check, delegates to gnark-crypto `G1Affine.Add()` after full
validation in `decodePointG1`. H3 ✓ H4 ✓.

### revm

`crates/precompile/src/bls12_381/g1_add.rs:20–45`. No explicit infinity check:

```rust
// g1_add.rs:29–44
let [a_x, a_y] = remove_g1_padding(&input[..PADDED_G1_LENGTH])?;
let [b_x, b_y] = remove_g1_padding(&input[PADDED_G1_LENGTH..])?;
let unpadded_result = crypto().bls12_381_g1_add((*a_x, *a_y), (*b_x, *b_y))?;
let padded_result = pad_g1_point(&unpadded_result);
```

The blst backend (`bls12_381/blst.rs`) decodes both points, adds them via
`blst_p1_add_or_double_affine`, and re-encodes. blst represents the identity as
(0, 0) Fp elements; addition with the identity returns the other point with (0,
0) encoded correctly. H3 ✓ H4 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:1056–1107`. No explicit infinity check —
delegates to `crypto.bls12_381_g1_add()` after padding/field-element
validation:

```rust
// precompiles.rs:1077–1102
let ax = parse_bls12_padded_fp(x_data[..64].try_into()?)?;
let ay = parse_bls12_padded_fp(x_data[64..128].try_into()?)?;
let bx = parse_bls12_padded_fp(y_data[..64].try_into()?)?;
let by = parse_bls12_padded_fp(y_data[64..128].try_into()?)?;
let result = crypto.bls12_381_g1_add((ax, ay), (bx, by))?;
```

The crypto backend (`provider.rs`) calls `G1Projective::from(pa) +
G1Projective::from(pb)` which correctly handles the identity. H3 ✓ H4 ✓.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381G1AddPrecompile.cs`. Full
implementation:

```csharp
// std/Bls12381G1AddPrecompile.cs (complete Run method)
G1 x = new(stackalloc long[G1.Sz]);
G1 y = new(stackalloc long[G1.Sz]);
Result result =
    x.TryDecodeRaw(inputData[..Eip2537.LenG1].Span) &&  // validates field < p + on-curve
    y.TryDecodeRaw(inputData[Eip2537.LenG1..].Span);    // same for second point

if (result) {
    // adding to infinity point has no effect
    if (x.IsInf())
        return inputData[Eip2537.LenG1..].ToArray();  // return P1 raw bytes
    if (y.IsInf())
        return inputData[..Eip2537.LenG1].ToArray();  // return P0 raw bytes
    G1 res = x.Add(y);
    return res.EncodeRaw();
}
return result.Error!;
```

**H1**: `TryDecodeRaw` runs FIRST, before any infinity check. Both points are
fully validated (field element < p, on-curve) before `IsInf()` is tested. An
encoding with non-zero padding or a coordinate ≥ p would be rejected by
`TryDecodeRaw`, never reaching the shortcut. ✓

**H2**: The returned bytes are the raw input slice (`inputData[Eip2537.LenG1..]`
or `inputData[..Eip2537.LenG1]`). Since `TryDecodeRaw` already validated that
the point is a correctly-padded canonical EVM encoding, returning the raw input
bytes IS the correct canonical encoding of the other point. ✓

H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: validation before shortcut | H2: correct return bytes | H3: identical output | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | n/a (no shortcut) | n/a | ✓ gnark Add | ✓ |
| besu | n/a (native) | n/a | ✓ LibGnark | ✓ |
| erigon | n/a (no shortcut) | n/a | ✓ gnark Add | ✓ |
| revm | n/a (no shortcut) | n/a | ✓ blst (0,0) | ✓ |
| ethrex | n/a (no shortcut) | n/a | ✓ G1Projective | ✓ |
| nethermind | ✓ TryDecodeRaw runs first | ✓ raw validated input bytes | ✓ | ✓ |

## Empirical tests

EF state tests for EIP-2537 G1Add cover: identity + identity = identity,
P + identity = P, identity + P = P, P + (-P) = identity. All six clients
produce identical 128-byte results. The Nethermind shortcut produces the same
bytes as gnark/blst full addition.

## Conclusion

No divergence. All four hypotheses satisfied. Nethermind's explicit infinity
shortcut is correct and safe: validation runs before the shortcut fires, and
the returned bytes are the canonical encoding of the other input. All other
clients rely on their library's algebraic identity-element handling with
identical results. No Osaka/Fusaka changes. No further action required.
