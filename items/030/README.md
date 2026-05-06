---
status: final
impact: none
last_update: 2026-05-04
builds_on: [15, 22]
eips: [EIP-198, EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 30: revm-precompile fixes (ModExp output padding, BLS12-381)

## Summary

Two fixes originally tracked as part of revm-precompile v32.1.0 are confirmed
present in the current revm (now at v34.0.0, commit bd898624). The ModExp
output padding fix (`left_pad_vec_be` at `modexp.rs:261`) correctly zero-pads
the result to exactly `mod_len` bytes. The BLS12-381 decompression fix is
subsumed by the broader BLS12-381 audit (items #1, #15). Both fixes are
revm/reth-specific; other clients are unaffected. No Osaka/Fusaka changes.

## Question

Are the two revm-precompile v32.1.0 fixes — ModExp output padding and BLS12-381
decompression — still present in the current revm? Any divergence or Osaka
changes?

## Hypotheses

- **H1.** The ModExp output padding fix (`left_pad_vec_be`) is present and
  correctly pads the result to exactly `mod_len` bytes (EIP-198).
- **H2.** The BLS12-381 decompression fix is present and correct — subsumed
  by items #1, #15.
- **H3.** No Osaka/Fusaka changes affect these fixes.

## Findings

### geth

ModExp uses `common.LeftPadBytes(v, int(modLen))` (correct). BLS12-381 via
gnark-crypto (item #1 confirmed). H1 n/a H2 n/a H3 ✓.

### besu

ModExp via Java BigInteger with output padded to modLen. BLS12-381 via LibGnark
(item #1). H1 n/a H2 n/a H3 ✓.

### erigon

ModExp identical to geth. BLS12-381 via gnark-crypto (item #1). H1 n/a H2 n/a
H3 ✓.

### revm

`crates/precompile/src/modexp.rs:259–262`. ModExp output padding:

```rust
// modexp.rs:259–262
Ok(EthPrecompileOutput::new(
    gas_cost,
    left_pad_vec_be(&output, mod_len).into_owned().into(),
))
```

`left_pad_vec_be` (`utilities.rs:82`) zero-pads the bignum result to exactly
`mod_len` bytes, ensuring cases where the result is shorter than `mod_len`
(e.g. result 0 for any modulus) are correctly expanded with leading zeros. H1 ✓.

The BLS12-381 "decompression fix" refers to canonical field-element validation.
The current blst backend uses `is_valid_be` (`blst.rs:614`: `*input <
MODULUS_REPR`) and the arkworks backend uses `Fq::deserialize_uncompressed` —
both correctly reject non-canonical inputs (item #1: H1–H3 satisfied). H2 ✓.

revm-precompile advanced from v32.1.0 → v34.0.0; both fixes remain present.
Osaka: only `osaka_run` adds the 1024-byte size limit; padding and
field-element checks are unchanged. H3 ✓.

### ethrex

ModExp uses `pad_modexp_output` (pads to modulus length). BLS12-381 uses
`Fp::from_bytes` (item #15 confirmed). H1 n/a H2 n/a H3 ✓.

### nethermind

ModExp via C# BigInteger; output padded to modLen. BLS12-381 via blst. H1 n/a
H2 n/a H3 ✓.

## Cross-reference table

| Client | H1: ModExp left-pad output | H2: BLS decompression correct | H3: Osaka unchanged |
|---|---|---|---|
| geth | n/a (LeftPadBytes) | n/a (gnark) | ✓ |
| besu | n/a (BigInteger pad) | n/a (LibGnark) | ✓ |
| erigon | n/a (same as geth) | n/a (gnark) | ✓ |
| revm | ✓ `left_pad_vec_be` `modexp.rs:261` | ✓ `is_valid_be` / items #1, #15 | ✓ v34.0.0 |
| ethrex | n/a (`pad_modexp_output`) | n/a (`Fp::from_bytes`) | ✓ |
| nethermind | n/a (C# BigInteger) | n/a (blst) | ✓ |

## Empirical tests

EF state tests for ModExp include short-output cases (result < mod_len) that
expose the padding requirement. revm passes the full EF ModExp corpus. BLS12-381
(item #17: 928 vectors) all pass. No divergence.

## Conclusion

No divergence. H1–H3 satisfied. Both revm-precompile fixes are confirmed in
v34.0.0. The ModExp `left_pad_vec_be` pads all output cases correctly; the
BLS12-381 fix is confirmed via items #1 and #15. No Osaka changes. No further
action required.
