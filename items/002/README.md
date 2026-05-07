---
status: final
impact: none
last_update: 2026-05-07
builds_on: []
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 2: BLS12-381 MAP_FP2_TO_G2 with zero input — ethrex hardcoded constant

## Summary

ethrex's BLS12-381 backend uses the pure-Rust `bls12_381` crate
(zkcrypto/bls12_381) — distinct from BLST used by revm and
nethermind, and gnark-crypto used by geth/erigon/besu. The
crate's `map_to_curve` has a documented bug for the zero Fp2
input. ethrex sidesteps this by hardcoding the canonical 256-byte
output of `MAP_FP2_TO_G2(Fp::zero(), Fp::zero())` as the constant
`FP2_ZERO_MAPPED_TO_G2` at `crates/vm/levm/src/precompiles.rs:47-60`
and dispatching to it ahead of the buggy library call at line 1463.

This audit verifies that ethrex's hardcoded constant matches
gnark-crypto's canonical output for the same input. The
verification is empirical: an auxiliary script
(`items/131/check_fp2_zero.go`) computes
`bls12381.MapToG2(E2{A0: 0, A1: 0})` via gnark and byte-compares
against ethrex's constant. Result: **byte-identical match**. No
consensus risk; ethrex is observationally equivalent to the
other five clients on this input.

This item was the original finding that drove the broader audit
in item #131 (the full `MAP_FP_TO_G1` / `MAP_FP2_TO_G2` audit
across all six clients). The full cross-client closure lives in
#131; this item is preserved as the focused empirical-verification
record for the workaround constant.

## Question

The pure-Rust `bls12_381` crate (used by ethrex) has a
documented bug in `map_to_curve` for `Fp2::zero()` input — it
produces an incorrect / inconsistent result, distinct from the
canonical EIP-2537 output for that input. ethrex's source
comment at `precompiles.rs:44-46` flags it explicitly:

> Precomputed result for MAP_FP2_TO_G2 when input is
> `(Fp::zero(), Fp::zero())`. The `bls12_381` crate's
> `map_to_curve` does not handle the zero Fp2 case correctly,
> so we return the known-correct padded result directly.

ethrex therefore intercepts the `(0, 0)` input case and returns
a hardcoded 256-byte constant `FP2_ZERO_MAPPED_TO_G2`. The
question is: does this hardcoded constant equal the canonical
output produced by gnark-crypto / BLST / any spec-compliant
implementation for the same input?

If yes: ethrex is observationally equivalent to the other five
clients on this input, and there is no consensus risk.

If no: ethrex would diverge silently on `MAP_FP2_TO_G2(0, 0)` —
splitting the chain on any block exercising the precompile with
this input.

## Hypotheses

- **H1.** ethrex's hardcoded `FP2_ZERO_MAPPED_TO_G2` constant
  (256 bytes) matches the canonical output produced by
  gnark-crypto's `bls12381.MapToG2(E2{A0: 0, A1: 0})`.
- **H2.** The canonical output is itself the spec-compliant
  result that the other five clients produce (geth/erigon/besu
  via gnark-crypto, revm/nethermind via BLST).

## Findings

### geth

`core/vm/contracts.go:1332-1359` (`bls12381MapG2`) calls
`bls12381.MapToG2(bls12381.E2{A0: c0, A1: c1})` directly with
no special-casing for the zero input. gnark-crypto handles the
zero Fp2 input correctly. ✓ H2.

### besu

`evm/.../precompile/BLS12MapFp2ToG2PrecompiledContract.java:23-46`
binds via `LibGnarkEIP2537.BLS12_MAP_FP2_TO_G2_OPERATION_SHIM_VALUE`
into the same gnark-crypto library. ✓ H2.

### erigon

`execution/vm/contracts.go:1300-1327` (`bls12381MapFp2ToG2`)
calls `bls12381.MapToG2(bls12381.E2{A0: c0, A1: c1})` — same
gnark-crypto path as geth. No hardcoded constant; library output
matches the canonical reference. ✓ H2.

### revm

`crates/precompile/src/bls12_381/map_fp2_to_g2.rs:24-45` delegates
to `crypto().bls12_381_fp2_to_g2((*input_p0_x, *input_p0_y))`.
The default `crypto()` implementation backs onto BLST. BLST
handles the zero Fp2 input correctly. ✓ H2.

### ethrex

`crates/vm/levm/src/precompiles.rs:44-60` defines the constant:

```rust
/// Precomputed result for MAP_FP2_TO_G2 when input is (Fp::zero(), Fp::zero()).
/// The bls12_381 crate's map_to_curve does not handle the zero Fp2 case correctly,
/// so we return the known-correct padded result directly.
const FP2_ZERO_MAPPED_TO_G2: [u8; 256] = [
    0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 131, 32, 137, 110, 201, 238, 249, 213, 230,
    25, 132, 141, 194, 156, 226, 102, 244, 19, 208, 45, 211, 29, 155, 157, 68, 236, 12, 121, 205,
    97, 241, 139, 7, 93, 219, 166, 215, 189, 32, 183, 255, 39, 164, 179, 36, 191, 206, 0, 0, 0, 0,
    0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 10, 103, 209, 33, 24, 181, 163, 91, 176, 45, 46, 134, 179,
    235, 250, 126, 35, 65, 13, 185, 61, 227, 159, 176, 109, 112, 37, 250, 149, 233, 111, 250, 66,
    138, 122, 39, 195, 174, 77, 212, 180, 11, 210, 81, 172, 101, 136, 146, 0, 0, 0, 0, 0, 0, 0, 0,
    0, 0, 0, 0, 0, 0, 0, 0, 2, 96, 224, 54, 68, 209, 162, 195, 33, 37, 107, 50, 70, 186, 210, 184,
    149, 202, 209, 56, 144, 203, 230, 248, 93, 245, 81, 6, 160, 211, 52, 96, 79, 177, 67, 199, 160,
    66, 216, 120, 0, 98, 113, 134, 91, 195, 89, 65, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
    4, 198, 151, 119, 164, 63, 11, 218, 7, 103, 157, 88, 5, 230, 63, 24, 207, 78, 14, 124, 97, 18,
    172, 127, 112, 38, 109, 25, 155, 79, 118, 174, 39, 198, 38, 154, 60, 238, 189, 174, 48, 128,
    110, 154, 118, 170, 223, 92,
];
```

The dispatch at `precompiles.rs:1462-1464`:

```rust
if c0 == [0u8; 48] && c1 == [0u8; 48] {
    return Ok(Bytes::copy_from_slice(&FP2_ZERO_MAPPED_TO_G2));
}
```

When the parsed Fp2 input has both coordinates zero, ethrex
returns the hardcoded constant directly — bypassing the buggy
`bls12_381` crate `map_to_curve` call that would otherwise run
on line 1466-1468.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381Fp2ToG2Precompile.cs:14-39`
uses BLST via `G2.MapTo(fp0, fp1)`. Same library family as
revm; BLST handles zero Fp2 correctly. ✓ H2.

## Cross-reference table

| Client | MAP_FP2_TO_G2(0, 0) source | Library | Output for zero input |
|---|---|---|---|
| geth       | `bls12381.MapToG2`             | gnark-crypto | canonical |
| besu       | `LibGnarkEIP2537` JNI shim     | gnark-crypto | canonical (inherited) |
| erigon     | `bls12381.MapToG2`             | gnark-crypto | canonical (geth port) |
| revm       | `crypto().bls12_381_fp2_to_g2` | BLST         | canonical |
| ethrex     | `FP2_ZERO_MAPPED_TO_G2` const  | hardcoded (workaround for `bls12_381` crate bug) | canonical, **byte-verified against gnark output** |
| nethermind | `G2.MapTo`                     | BLST         | canonical |

## Empirical tests

### F1 — Empirical byte-equality verification

- **F1.1** *(priority — gnark canonical vs ethrex constant)*.
  - **Pre-state:** None.
  - **Trigger:** Run `items/131/check_fp2_zero.go`:
    ```
    cd go-ethereum && go run ../items/131/check_fp2_zero.go
    ```
    The script computes
    `bls12381.MapToG2(E2{A0: 0, A1: 0})` via gnark-crypto,
    serialises via geth's `encodePointG2`, and byte-compares
    against ethrex's `FP2_ZERO_MAPPED_TO_G2`.
  - **Per-client expected outcome:** Both byte sequences are
    256 bytes and byte-identical.
  - **Empirical result (re-confirmed 2026-05-07 against
    ethrex `v11.0.0-4-g3aaeae948` and go-ethereum
    `v1.17.2-107-gefd6cdcff`)**: **MATCH — ethrex
    `FP2_ZERO_MAPPED_TO_G2` is correct. No consensus risk.**
    Output:

    ```
    canonical (256 bytes): 00000000000000000000000000000000018320896ec9eef9d5e619848dc29ce266f413d02dd31d9b9d44ec0c79cd61f18b075ddba6d7bd20b7ff27a4b324bfce…
    ethrex    (256 bytes): 00000000000000000000000000000000018320896ec9eef9d5e619848dc29ce266f413d02dd31d9b9d44ec0c79cd61f18b075ddba6d7bd20b7ff27a4b324bfce…

    MATCH — ethrex FP2_ZERO_MAPPED_TO_G2 is correct. No consensus risk.
    ```

  - **Divergence claim:** none — empirically verified.

## Conclusion

**No consensus risk on the zero-Fp2 input to MAP_FP2_TO_G2.**
ethrex's hardcoded constant `FP2_ZERO_MAPPED_TO_G2` at
`crates/vm/levm/src/precompiles.rs:47-60` matches gnark-crypto's
canonical `MapToG2(E2{0, 0})` output byte-for-byte (verified
empirically by `items/131/check_fp2_zero.go`). The other five
clients (geth/erigon/besu via gnark; revm/nethermind via BLST)
both produce the same canonical output, so ethrex is
observationally equivalent.

The workaround is a maintenance liability: any update to the
`bls12_381` crate must re-run the verification script to
ensure the constant remains canonical (or the workaround can be
removed once the upstream `map_to_curve` bug is fixed). Until
then, the constant should remain in place.

This item is the focused, empirically-verified record of the
ethrex workaround. The broader cross-client audit of the
`MAP_FP_TO_G1` / `MAP_FP2_TO_G2` precompiles across all six
clients lives in **item #131**; that audit reaches the same
conclusion through source-code review of all six clients and
references the same `check_fp2_zero.go` verification script.
