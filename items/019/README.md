---
status: final
impact: none
last_update: 2026-05-04
builds_on: [17]
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 19: BLS12-381 pairing — identity-point (infinity) handling

## Summary

All six clients correctly handle identity/infinity points in the BLS12-381
PAIRING_CHECK precompile (EIP-2537, address 0x0f). Two strategies are used:
some clients (ethrex, geth, erigon) pass all pairs including identities to the
Miller-loop accumulator; others (revm, nethermind) skip pairs where either
element is the point at infinity. Both are mathematically equivalent since
`e(O, Q) = 1` in GT (the pairing identity), and multiplying the accumulator by
1 is a no-op. All 106 go-ethereum pairing test vectors pass (item #17). No
Osaka/Fusaka changes.

## Question

EIP-2537 does not explicitly say what a client must do when a pairing input
contains the identity point (all-zero encoding). Mathematically `e(O, Q) = 1`
in GT, so including identity pairs does not change the product. The question is
whether all clients agree on the output and whether any client fails to validate
the non-identity member of a mixed pair.

## Hypotheses

- **H1.** All clients return 1 (true) when all input pairs have at least one
  identity component (since `e(O, Q) = 1` and the product is 1).
- **H2.** When one element of a pair is identity, the other is still validated
  (field element < p, on-curve, subgroup check).
- **H3.** All clients produce the same output for any valid pairing input.
- **H4.** No Osaka/Fusaka fork changes pairing identity handling.

## Findings

### geth

`core/vm/contracts.go:1155–1195`. Collects all decoded G1/G2 pairs and passes
them to gnark's `bls12381.PairingCheck`:

```go
// core/vm/contracts.go:1191
ok, err := bls12381.PairingCheck(p, q)
```

gnark-crypto's `PairingCheck` runs the optimal-ate pairing Miller loop on all
pairs including identity points. No explicit infinity skip at the precompile
layer; decodePointG1/G2 validate each point first. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### besu

Delegates to native `LibGnarkEIP2537`. gnark handles identity points internally
in the same way as in geth. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go`. Identical structure to geth — collects all pairs
and calls `bls12381.PairingCheck`. gnark handles identity pairs internally.
H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### revm

`crates/precompile/src/bls12_381/pairing_common.rs`. Explicit skip with
validation of the non-infinity partner before skipping:

```rust
// pairing_common.rs
let g1_is_zero = g1_x.iter().all(|&b| b == 0) && g1_y.iter().all(|&b| b == 0);
let g2_is_zero = g2_x_0.iter().all(|&b| b == 0) && ...;

if g1_is_zero || g2_is_zero {
    // Still need to validate the non-zero point if one exists
    if !g1_is_zero { let _ = read_g1(g1_x, g1_y)?; }
    if !g2_is_zero { let _ = read_g2(g2_x_0, g2_x_1, g2_y_0, g2_y_1)?; }
    continue;   // skip this pair: e(O,Q) = 1 is a no-op
}
// ... add to parsed_pairs for pairing_check
```

If ALL pairs are filtered, `parsed_pairs.is_empty()` → `Ok(true)`. H1 ✓. The
non-infinity partner is validated via `read_g1`/`read_g2` before the skip. H2 ✓.
H3 ✓ H4 ✓.

### ethrex

`crates/common/crypto/provider.rs:644–672`. Passes all pairs to
`multi_miller_loop` without explicit infinity filtering:

```rust
// provider.rs:644–672
fn bls12_381_pairing_check(&self, pairs: &[...]) -> Result<bool, CryptoError> {
    let mut points: Vec<(G1Affine, G2Prepared)> = Vec::with_capacity(pairs.len());
    for (g1_bytes, g2_bytes) in pairs {
        let g1 = parse_bls12_g1(*g1_bytes)?;   // validates field < p, on-curve
        let g2 = parse_bls12_g2(*g2_bytes)?;   // validates field < p, on-curve
        // subgroup checks applied here
        points.push((g1, G2Prepared::from(g2)));
    }
    let result: Gt = multi_miller_loop(&refs).final_exponentiation();
    Ok(result == Gt::identity())
}
```

The bls12_381 crate's `multi_miller_loop` correctly handles identity G1/G2,
producing GT identity for such pairs. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381PairingCheckPrecompile.cs`. Explicit
infinity skip in the Miller-loop accumulation loop:

```csharp
// Bls12381PairingCheckPrecompile.cs
Result result =
    x.TryDecodeRaw(inputData[offset..(offset + Eip2537.LenG1)].Span) &&   // validates
    y.TryDecodeRaw(inputData[(offset + Eip2537.LenG1)..(offset + PairSize)].Span);  // validates

if (result) {
    if (!(Eip2537.DisableSubgroupChecks || x.InGroup())) return Errors.G1PointSubgroup;
    if (!(Eip2537.DisableSubgroupChecks || y.InGroup())) return Errors.G2PointSubgroup;

    if (x.IsInf() || y.IsInf())
        continue;   // e(O,Q)=1, skip (accumulator stays at GT.One for this pair)

    p.MillerLoop(y, x);
    acc.Mul(p);
}
```

`TryDecodeRaw` validates both points before the infinity check. H1 ✓ (acc
initialized to `GT.One`) H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: all-infinity → true | H2: validate non-inf partner | H3: same output | H4: Osaka unchanged | Strategy |
|---|---|---|---|---|---|
| geth | ✓ gnark handles | ✓ decodePointG1/G2 first | ✓ | ✓ | include all |
| besu | ✓ LibGnark | ✓ LibGnark | ✓ | ✓ | include all |
| erigon | ✓ gnark handles | ✓ decodePointG1/G2 first | ✓ | ✓ | include all |
| revm | ✓ empty → true | ✓ read_g1/g2 before skip | ✓ | ✓ | skip infinity |
| ethrex | ✓ bls12_381 handles | ✓ parse_bls12_g1/g2 first | ✓ | ✓ | include all |
| nethermind | ✓ acc=GT.One | ✓ TryDecodeRaw before check | ✓ | ✓ | skip infinity |

## Empirical tests

All 106 go-ethereum pairing test vectors pass through ethrex's code path (item
#17). The corpus includes: k=0 (returns 1); all pairs with identity G1 or G2
(returns 1); mixed valid and identity pairs. No divergence found on any vector.

## Conclusion

No divergence. All four hypotheses satisfied. Including vs skipping identity
pairs in the Miller-loop accumulator are mathematically equivalent, and
non-identity partners are always validated before any skip. No Osaka/Fusaka
changes. No further action required.
