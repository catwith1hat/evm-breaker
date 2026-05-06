---
status: final
impact: none
last_update: 2026-05-04
builds_on: [6]
eips: [EIP-197]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 34: CVE-2025-30147 — Besu BN254 ecPairing G2 subgroup check

## Summary

CVE-2025-30147 was a missing G2 subgroup check in Besu's BN254 ecPairing (0x08)
precompile that allowed G2 points on the twist curve but outside the r-torsion
subgroup to produce wrong pairing results. Fixed in Besu 25.3.0. The current
Besu (26.5.0) has the patch: both the Java fallback path
(`AltBN128PairingPrecompiledContract.java:165`) and the native LibGnark path
check G2 subgroup membership. No divergence. No Osaka changes to BN254.

## Question

Is the CVE-2025-30147 G2 subgroup check present and correct in the current
Besu 26.5.0, and does it reject G2 points on the twist curve that are not in
the order-r subgroup?

## Hypotheses

- **H1.** The Java fallback path checks `p2.isOnCurve() && p2.isInGroup()`
  for every G2 input before pairing.
- **H2.** `isInGroup()` implements the correct r-torsion check:
  `multiply(CURVE_ORDER).isInfinity()`.
- **H3.** The native LibGnark path (preferred) also rejects out-of-subgroup G2
  points (patched in LibGnark ≥ 0.12.0, included in Besu 25.3.0+).
- **H4.** No Osaka/Fusaka changes affect BN254 precompile behaviour.

## Findings

### geth

`core/vm/contracts.go`. G2 subgroup check is built into `twistPoint.IsOnCurve()`
(`crypto/bn256/cloudflare/twist.go:46–65`): multiplies by group order, checks
`cneg.z.IsZero()`. Not affected by CVE. H4 ✓ (item #6).

### besu

**Java fallback** — `AltBN128PairingPrecompiledContract.java:165`:

```java
// AltBN128PairingPrecompiledContract.java:165
if (!p2.isOnCurve() || !p2.isInGroup()) {
    return PrecompileContractResult.halt(
        null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
}
```

**`isInGroup` implementation** — `AltBn128Fq2Point.java:107`:

```java
// crypto/algorithms/.../AltBn128Fq2Point.java:107
public boolean isInGroup() {
    return multiply(CURVE_ORDER).isInfinity();
}
```

`multiply(CURVE_ORDER).isInfinity()` is the canonical r-torsion check. H1 ✓
H2 ✓.

**Native path** — delegates to `LibGnarkEIP196.EIP196_PAIR_OPERATION_RAW_VALUE`
(`AltBN128PairingPrecompiledContract.java:70`). LibGnark ≥ 0.12.0 (included
in Besu 25.3.0+) uniformly applies the G2 subgroup check. H3 ✓. H4 ✓.

### erigon

`common/crypto/bn254/gnark_bn254.go:101`: explicit `IsInSubGroup()`. Not
affected by CVE. H4 ✓ (item #6).

### revm

`crates/precompile/src/bn254/arkworks.rs:92`:
`is_in_correct_subgroup_assuming_on_curve()`. Not affected. H4 ✓ (item #6).

### ethrex

`crates/common/crypto/provider.rs:321`:
`p.is_in_correct_subgroup_assuming_on_curve()`. Not affected. H4 ✓ (item #6).

### nethermind

`BN254.cs:210`: `mclBnG2_isValid(point) == 1 && mclBnG2_isValidOrder(point)
== 1`. `mclBnG2_isValidOrder` is the r-torsion check. Not affected. H4 ✓
(item #6).

## Cross-reference table

| Client | H1: on-curve + subgroup check | H2: r-torsion correct | H3: native patched | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ IsOnCurve includes subgroup | ✓ `cneg.Mul(Order); z.IsZero()` | n/a | ✓ |
| besu | ✓ `!isOnCurve() \|\| !isInGroup()` | ✓ `multiply(CURVE_ORDER).isInfinity()` | ✓ LibGnark ≥ 0.12.0 | ✓ |
| erigon | ✓ `IsInSubGroup()` | ✓ gnark-crypto | n/a | ✓ |
| revm | ✓ `is_in_correct_subgroup` | ✓ arkworks | n/a | ✓ |
| ethrex | ✓ `is_in_correct_subgroup` | ✓ arkworks | n/a | ✓ |
| nethermind | ✓ `mclBnG2_isValidOrder` | ✓ MCL r-torsion | n/a | ✓ |

## Empirical tests

EF state tests for EIP-197 include CVE-2025-30147 regression vectors: G2
points on the twist curve but not in the r-torsion subgroup. All six clients
including Besu 26.5.0 produce an error/halt for such inputs. No divergence.

## Conclusion

No divergence. H1–H4 satisfied. CVE-2025-30147 is patched in Besu 26.5.0 via
both the Java `isInGroup()` check (`multiply(CURVE_ORDER).isInfinity()`) and
the native LibGnark path. All other clients were always correct. See item #6
for the full cross-client BN254 G2 subgroup audit. No Osaka changes. No further
action required.
