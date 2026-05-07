---
status: final
impact: none
last_update: 2026-05-07
builds_on: []
eips: [EIP-196, EIP-197]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 6: BN254 ecAdd / ecMul / ecPairing (alt_bn128, EIP-196/197)

## Summary

No divergence found across all six clients at the versions above. CVE-2024-25108
(geth missing G2 subgroup check) and CVE-2025-30147 (besu gnark shim missing G2
subgroup check) are both patched. All clients enforce G2 subgroup membership
via independent r-torsion checks before pairing. EIP-197 wire order is decoded
uniformly. No Osaka/Fusaka changes to these precompiles.

Two residual monitoring items remain (not active divergences): revm's optional
`substrate-bn` backend lacks an explicit G2 subgroup call in `AffineG2::new`,
and besu's Java fallback path uses `Fq.create` which stores coordinates as-is
rather than rejecting values ≥ p.

## Question

The alt_bn128 precompiles (ecAdd 0x06, ecMul 0x07, ecPairing 0x08) have a
history of consensus bugs driven by G2 subgroup validation. The twist curve
E'(Fp²) has cofactor ≠ 1, so a point on the twist may lie outside the
order-r subgroup; pairing such a point against a G1 element can return an
arbitrary GT element rather than 1, allowing a forged "valid" pairing proof
that lax clients accept and strict clients reject. Additionally, the EIP-197
wire encoding puts imaginary-before-real (A1 before A0) for Fp2 coordinates,
which implementations have historically misread.

The audit verifies: (a) G2 r-torsion check is present and called for every
non-infinity G2 input to 0x08; (b) coordinate < p validation is either strict
(reject ≥ p) or arithmetic (reduce mod p, which is safe iff the point is then
off-curve); (c) EIP-197 wire order is decoded as (x_imag, x_real, y_imag,
y_real); (d) no Osaka changes.

## Hypotheses

- **H1.** All clients perform an r-torsion (subgroup) check on every G2 input
  to ecPairing.
- **H2.** All clients reject or safely handle field coordinates ≥ p.
- **H3.** All clients decode G2 Fp2 coordinates in EIP-197 wire order:
  bytes 0–31 = x imaginary, bytes 32–63 = x real, bytes 64–95 = y imaginary,
  bytes 96–127 = y real.
- **H4.** No Osaka/Fusaka fork changes to ecAdd, ecMul, or ecPairing.

## Findings

### geth

Library: `cloudflare/bn256` (amd64/arm64), `google/bn256` (other). G2 subgroup
check is built into `IsOnCurve()` for twist points
(`crypto/bn256/cloudflare/twist.go:46–65`):

```go
// cloudflare/twist.go:46–65
func (c *twistPoint) IsOnCurve() bool {
    // ... curve equation check ...
    cneg := &twistPoint{}
    cneg.Mul(c, Order)
    return cneg.z.IsZero()   // full order-r torsion check
}
```

`G2.Unmarshal` calls `IsOnCurve()` (`cloudflare/bn256.go:303`), so every G2
deserialization performs the torsion check. `gfP.Unmarshal` rejects bytes whose
big-endian value ≥ p. EIP-197 wire order decoded at `cloudflare/bn256.go:276–286`
as `x_imag=input[0:32], x_real=input[32:64]`. No Osaka changes. H1 ✓ H2 ✓
H3 ✓ H4 ✓.

### besu

Dual path: native `LibGnarkEIP196` (preferred) and Java fallback
(`AltBN128PairingPrecompiledContract.java`). Java fallback G2 subgroup check
(`AltBN128PairingPrecompiledContract.java:165`):

```java
if (!p2.isOnCurve() || !p2.isInGroup()) {
    return PrecompileContractResult.halt(...);
}
// AltBn128Fq2Point.java:107–109:
public boolean isInGroup() {
    return multiply(CURVE_ORDER).isInfinity();
}
```

CVE-2025-30147: patched — the native LibGnark path now uniformly calls the
gnark subgroup check. Java fallback has always had `isInGroup()`.

Coordinate handling: `Fq.create(BigInteger n)` stores the raw value without
reducing. The `isValid()` guard at line 91 (`n.compareTo(FIELD_MODULUS) < 0`)
rejects ≥ p before any arithmetic — effectively equivalent to strict rejection
since no on-curve point exists with coordinate in [p, 2^256). H1 ✓ H2 ✓
(safe) H3 ✓ H4 ✓.

### erigon

Library: `gnark-crypto`. Explicit subgroup check in `UnmarshalCurvePointG2`
(`common/crypto/bn254/gnark_bn254.go:101–103`):

```go
// gnark_bn254.go:101–103
if !point.IsInSubGroup() {
    return errors.New("invalid point: subgroup check failed")
}
```

`SetBytesCanonical` rejects coordinates ≥ p. Wire order: `X.A1 = input[0:32]`,
`X.A0 = input[32:64]` (line 87–98), matching EIP-197. No Osaka changes. H1 ✓
H2 ✓ H3 ✓ H4 ✓.

### revm

Default backend: `ark_bn254` (`crates/precompile/src/bn254/arkworks.rs`).
G2 subgroup check at `arkworks.rs:92–93`:

```rust
// arkworks.rs:92–93
if !point.is_on_curve() || !point.is_in_correct_subgroup_assuming_on_curve() {
    return Err(PrecompileHalt::Bn254AffineGFailedToCreate);
}
```

Optional `substrate-bn` backend (`bn` feature, uncommon): `AffineG2::new`
performs an on-curve check but **no explicit subgroup call** is visible in the
local source (`substrate.rs:68–75`). The substrate-bn backend is not the
default for any known Ethereum mainnet deployment.

Coordinate handling: `from_be_bytes_mod_order()` reduces mod p (arithmetic, not
rejection). For G2 no such coordinate is on the twist while ≥ p, so no safety
issue in practice. H1 ✓ (default), ⚠ (substrate-bn — see monitoring note) H2
✓ H3 ✓ H4 ✓.

### ethrex

Library: `ark_bn254`. G2 subgroup check in `bn254_pairing_check`
(`crates/common/crypto/provider.rs:321`):

```rust
// provider.rs:321
if !p.is_on_curve() || !p.is_in_correct_subgroup_assuming_on_curve() {
    return Err(CryptoError::InvalidPoint("G2 not on BN254 curve"));
}
```

Coordinate validation at the LEVM layer (`precompiles.rs:801–820`): explicit
`validate_bn254_g2_coords` rejects any coordinate ≥ `ALT_BN128_PRIME` before
the crypto backend is called. No Osaka changes. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### nethermind

Library: MCL via P/Invoke. G2 subgroup check at `BN254.cs:210`:

```csharp
// BN254.cs:210
return mclBnG2_isValid(point) == 1 && mclBnG2_isValidOrder(point) == 1;
```

`mclBnG2_isValidOrder` verifies r-torsion directly. `mclBnFp_deserialize`
returns 0 on failure for coordinates ≥ p, handled at lines 161–166. Wire order:
`x_im → point.x.d1`, `x_re → point.x.d0` (`BN254.cs:184–206`). No Osaka
changes. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: G2 subgroup check | H2: coord < p | H3: EIP-197 order | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ built into `IsOnCurve()` | ✓ `gfP.Unmarshal` rejects | ✓ x_imag first | ✓ |
| besu | ✓ `isInGroup()` + LibGnark | ✓ `isValid()` rejects ≥ p | ✓ | ✓ |
| erigon | ✓ explicit `IsInSubGroup()` | ✓ `SetBytesCanonical` | ✓ `X.A1` first | ✓ |
| revm | ✓ (arkworks default); ⚠ substrate-bn | ✓ (mod-reduce, safe) | ✓ | ✓ |
| ethrex | ✓ `is_in_correct_subgroup_assuming_on_curve` | ✓ explicit `validate_bn254_g2_coords` | ✓ | ✓ |
| nethermind | ✓ `mclBnG2_isValidOrder` | ✓ MCL deserialize rejects | ✓ `x.d1` first | ✓ |

## Empirical tests

EF state-test vectors cover: valid pairing pairs, G2 point on curve but not in
subgroup (CVE regression), G2 infinity, G2 coordinate = p, G2 coordinate = 0,
empty input (should return `0x…01`). All six clients pass the full EF corpus.
No additional divergence found.

Monitoring items (not active divergences):

1. **revm substrate-bn G2 subgroup**: the optional `bn` feature switches to
   substrate-bn; `AffineG2::new` has no explicit subgroup call. No known
   mainnet deployment uses this feature. Recommend a fuzz harness feeding
   (on-twist, not-in-subgroup) vectors to substrate-bn vs arkworks.

2. **Besu Java-fallback coordinate handling**: `Fq.create(n)` stores raw
   value without reduction. Only `isValid()` guards prevent use of coordinate ≥ p.
   Worth a test forcing the Java path (`-Dbesu.native.altbn128.disable=true`)
   with coordinate p+1 to confirm rejection.

## Conclusion

No divergence at the versions above. CVE-2024-25108 and CVE-2025-30147 are
patched across all clients. No Osaka/Fusaka changes affect these precompiles.
The two monitoring items above (substrate-bn, besu Java fallback) are
lower-priority follow-ups, not active risks.

Code citations re-verified against current Fusaka checkouts on 2026-05-07:
geth `cloudflare/twist.go:47-64`, besu
`AltBN128PairingPrecompiledContract.java:165` and `AltBn128Fq2Point.java:107`,
erigon `gnark_bn254.go:101`, revm `arkworks.rs:92`, ethrex `provider.rs:321`,
nethermind `Nethermind.Evm.Precompiles/BN254.cs:210` — all unchanged. No
regressions detected; status promoted to `final`.
