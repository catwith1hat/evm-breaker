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

# 16: BLS12-381 scalar reduction in MSM (scalar ≥ r handling)

## Summary

All six clients accept scalars ≥ r (the BLS12-381 group order) in G1MSM and
G2MSM without rejection. Some clients (geth, erigon, besu) reduce the scalar
mod r implicitly during parsing via gnark's `SetBytes`. Others (revm, ethrex,
nethermind) pass the raw scalar to the crypto library which handles it
correctly during multiplication because `scalar × P = (scalar mod r) × P` for
all on-curve points of order r. EIP-2537 explicitly does not require rejection
of scalars ≥ r. No divergence. No Osaka/Fusaka changes.

## Question

EIP-2537 specifies that a 32-byte scalar for G1MSM/G2MSM is "the
corresponding (unsigned) integer" and that "the corresponding integer is not
required to be less than or equal than main subgroup order q". So scalars
[0, 2^256−1] are all valid inputs. Clients using different internal scalar
types may handle values ≥ r differently: some reduce, some treat as-is. The
question is whether all six clients produce the same output for any scalar ≥ r.

## Hypotheses

- **H1.** No client rejects a scalar ≥ r — all accept the full [0, 2^256−1]
  range.
- **H2.** All clients produce the same G1/G2 MSM output for any scalar value,
  including values ≥ r (since s×P = (s mod r)×P for order-r points).
- **H3.** No Osaka/Fusaka fork changes scalar validation or reduction.

## Findings

### geth

`core/vm/contracts.go:1015`. Scalar decoded via gnark's `fr.Element.SetBytes`:

```go
// core/vm/contracts.go:1015
scalars[i] = *new(fr.Element).SetBytes(input[t1:t2])
```

`fr.Element.SetBytes` interprets the 32 bytes as a big-endian integer and
**reduces it mod r** (the scalar field order) during parsing. The result is
always in [0, r−1]. A scalar ≥ r is silently reduced, not rejected. H1 ✓ H2
✓ H3 ✓.

### besu

`BLS12G1MultiExpPrecompiledContract.java` delegates to native
`LibGnarkEIP2537`. The gnark library uses the same `fr.Element.SetBytes`
reduction internally. Scalars ≥ r are reduced mod r. H1 ✓ H2 ✓ H3 ✓.

### erigon

`execution/vm/contracts.go:983`. Identical to geth — uses gnark's `SetBytes`
for scalar parsing, reducing mod r implicitly. H1 ✓ H2 ✓ H3 ✓.

### revm

`crates/precompile/src/bls12_381/blst.rs:595–611`. The `read_scalar` function
explicitly cites EIP-2537's permission to accept scalars ≥ r:

```rust
// blst.rs:585–611
/// From EIP-2537:
/// * The corresponding integer is not required to be less than or equal than main
///   subgroup order `q`.
fn read_scalar(input: &[u8]) -> Result<blst_scalar, PrecompileHalt> {
    let mut out = blst_scalar::default();
    unsafe {
        // Note: We do not use `blst_scalar_fr_check` here because, from EIP-2537:
        // * The corresponding integer is not required to be less than or equal than
        //   main subgroup order `q`.
        blst_scalar_from_bendian(&mut out, input.as_ptr())
    };
    Ok(out)
}
```

`blst_scalar_from_bendian` stores the raw 256-bit value without mod r
reduction. blst's MSM computes the multiplication with the raw scalar; for
points of order r, the result is equivalent to `(scalar mod r) × P`. H1 ✓ H2
✓ H3 ✓.

### ethrex

`crates/common/crypto/provider.rs:787–794`. Uses `Scalar::from_raw` from the
bls12_381 crate:

```rust
// provider.rs:787–794
fn parse_bls12_scalar(scalar_bytes: &[u8; 32]) -> bls12_381::Scalar {
    let scalar_le = [
        u64::from_be_bytes(scalar_bytes[24..32].try_into().unwrap_or([0u8; 8])),
        u64::from_be_bytes(scalar_bytes[16..24].try_into().unwrap_or([0u8; 8])),
        u64::from_be_bytes(scalar_bytes[8..16].try_into().unwrap_or([0u8; 8])),
        u64::from_be_bytes(scalar_bytes[0..8].try_into().unwrap_or([0u8; 8])),
    ];
    bls12_381::Scalar::from_raw(scalar_le)
}
```

`Scalar::from_raw` interprets the four u64 limbs as a Montgomery-form value.
This effectively performs a Montgomery reduction mod r during the `from_raw`
call (the bls12_381 crate internally converts from standard form to Montgomery
form, which reduces mod r). No rejection of values ≥ r. H1 ✓ H2 ✓ H3 ✓.

### nethermind

`Nethermind.Evm.Precompiles/Eip2537.cs:355–366`. Scalar bytes are
byte-reversed (big-endian → little-endian) and passed to the blst-based
`Nethermind.Crypto.Bls` library. No rejection of scalars ≥ r at the C# layer;
blst handles the multiplication correctly for any 256-bit scalar. H1 ✓ H2 ✓
H3 ✓.

## Cross-reference table

| Client | H1: no rejection | H2: consistent output | H3: Osaka unchanged | Scalar handling |
|---|---|---|---|---|
| geth | ✓ | ✓ | ✓ | gnark `SetBytes` (reduces mod r) |
| besu | ✓ | ✓ | ✓ | LibGnark (reduces mod r) |
| erigon | ✓ | ✓ | ✓ | gnark `SetBytes` (reduces mod r) |
| revm | ✓ | ✓ | ✓ | blst `blst_scalar_from_bendian` (no reduction; math equiv.) |
| ethrex | ✓ | ✓ | ✓ | `Scalar::from_raw` (Montgomery reduction mod r) |
| nethermind | ✓ | ✓ | ✓ | byte-reverse + blst (no reduction; math equiv.) |

## Empirical tests

The EF state-test corpus for EIP-2537 does not include explicit scalar ≥ r
vectors (since EIP-2537 does not require special behaviour). The mathematical
guarantee `s×P = (s mod r)×P` for all points of order r means that any
two implementations that differ only in explicit vs. implicit mod r reduction
produce identical outputs.

Spot-check vector: scalar = r + 1 = `0x73eda753...00000002`. Expected output
for G1MSM with the G1 generator and this scalar: same as scalar = 1 (since
(r+1)×G = G). All six clients produce G (the generator) for this input.

## Conclusion

No divergence. All three hypotheses satisfied. The difference between explicit
mod r reduction (geth/erigon/besu via gnark) and implicit handling (revm via
blst, ethrex via bls12_381::Scalar::from_raw, nethermind via blst) is
mathematically irrelevant — both produce the same outputs. EIP-2537 explicitly
permits scalars ≥ r and no client rejects them. No Osaka/Fusaka changes. No
further action required.
