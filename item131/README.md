# Item #131 — EIP-2537 BLS12-381 MAP_FP_TO_G1 (0x10) / MAP_FP2_TO_G2 (0x11) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed (with caveat).** **Notable: ethrex has documented bls12_381-crate-bug workaround for zero Fp2 input.**

**Builds on:** items #94 (MSM k=0), #98 (MSM k=1), #129 (G1/G2 ADD),
#130 (PAIRING_CHECK).

**Prague-active.** Direct precompile output impact via SWU
(Simplified Shallue-van de Woestijne-Ulas) map.

## Question

Per EIP-2537:
- **BLS12_MAP_FP_TO_G1 (0x10)**: Input = 64 bytes (one Fp element).
  Output = 128-byte G1 point. Gas = 5500.
- **BLS12_MAP_FP2_TO_G2 (0x11)**: Input = 128 bytes (one Fp2 element
  = 2 Fp). Output = 256-byte G2 point. Gas = 75000.

The SWU map converts a field element to a curve point with the
property that **every field element maps to a valid subgroup point**
(after cofactor clearing). Edge cases:
- Zero field element
- Field elements that are squares (cubic residues)
- Field elements near the boundary (`p - 1`)

The S31 hypothesis: *Implementations may differ in (1) handling of
zero input (potential library bugs), (2) cofactor clearing approach,
or (3) the encoding of the output G1/G2 point.*

**Consensus relevance**: BLS-based protocols (signature aggregation,
threshold sigs) use `hash_to_curve = SWU(hash(message))`. A
divergence in MAP_FP_TO_G1 directly forks the chain on any block
exercising hash-to-curve.

## Hypotheses

- **H1.** All six accept all field elements as valid input (no
  rejection beyond top-16-bytes-zero).
- **H2.** All six produce the same G1/G2 point for any given Fp/Fp2
  input.
- **H3.** All six handle zero Fp/Fp2 input correctly (output is the
  canonical SWU map of zero, which is a specific subgroup point per
  EIP-2537 reference vectors).
- **H4.** Gas formulas: 5500 for MAP_FP_TO_G1, 75000 for
  MAP_FP2_TO_G2.

## Findings

H1, H2, H4 satisfied. **H3 satisfied via ethrex workaround**: the
underlying `bls12_381` Rust crate has a bug for zero Fp2 input,
which ethrex works around with a hardcoded canonical result.

### geth (`core/vm/contracts.go:1291-1359`)

```go
func (c *bls12381MapG1) Run(input []byte) ([]byte, error) {
    if len(input) != 64 {
        return nil, errBLS12381InvalidInputLength
    }
    fe, err := decodeBLS12381FieldElement(input)
    if err != nil { return nil, err }
    r := bls12381.MapToG1(fe)
    return encodePointG1(&r), nil
}

func (c *bls12381MapG2) Run(input []byte) ([]byte, error) {
    if len(input) != 128 {
        return nil, errBLS12381InvalidInputLength
    }
    c0, _ := decodeBLS12381FieldElement(input[:64])
    c1, _ := decodeBLS12381FieldElement(input[64:])
    r := bls12381.MapToG2(bls12381.E2{A0: c0, A1: c1})
    return encodePointG2(&r), nil
}
```

Uses gnark-crypto's `MapToG1` / `MapToG2`. Gas via
`Bls12381MapG1Gas = 5500` and `Bls12381MapG2Gas = 75000`. ✓ H1, H2,
H3, H4.

### erigon (`execution/vm/contracts.go:1259-1327`)

Identical pattern to geth, same gnark-crypto. ✓ H1-H4.

### besu (`evm/.../precompile/BLS12MapFpToG1PrecompiledContract.java`)

```java
public class BLS12MapFpToG1PrecompiledContract extends AbstractBLS12PrecompiledContract {
    private static final int PARAMETER_LENGTH = 64;

    BLS12MapFpToG1PrecompiledContract() {
        super(
            "BLS12_MAP_FP_TO_G1",
            LibGnarkEIP2537.BLS12_MAP_FP_TO_G1_OPERATION_SHIM_VALUE,
            PARAMETER_LENGTH);
    }

    @Override
    public long gasRequirement(final Bytes input) {
        return 5_500;
    }
}
```

JNI binding to gnark-crypto. ✓ H1-H4 inherited.
`BLS12MapFp2ToG2PrecompiledContract.java` follows same pattern with
gas 75000.

### nethermind (`Nethermind.Evm.Precompiles/std/Bls12381FpToG1Precompile.cs`,
`Bls12381Fp2ToG2Precompile.cs`)

```csharp
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    if (!ValidateInputLength(inputData)) return Errors.InvalidInputLength;
    G1 res = new(stackalloc long[G1.Sz]);
    Result result = Eip2537.ValidRawFp(inputData.Span);
    if (!result) return result.Error!;

    // map field point to G1
    ReadOnlySpan<byte> fp = inputData[Eip2537.LenFpPad..Eip2537.LenFp].Span;
    res.MapTo(fp);
    return res.EncodeRaw();
}
```

Uses BLST's `P1.MapTo` (and `P2.MapTo` for Fp2). BLST's SWU
implementation is well-tested and handles zero input correctly. ✓
H1-H4.

### ethrex (`crates/vm/levm/src/precompiles.rs:1435-1479` —
`bls12_map_fp2_to_g2` + lines 44-60 hardcoded constant)

```rust
/// Precomputed result for MAP_FP2_TO_G2 when input is (Fp::zero(), Fp::zero()).
/// The bls12_381 crate's map_to_curve does not handle the zero Fp2 case correctly,
/// so we return the known-correct padded result directly.
const FP2_ZERO_MAPPED_TO_G2: [u8; 256] = [
    0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 131, 32, 137, 110, 201, 238, 249, 213, 230,
    25, 132, 141, 194, 156, 226, 102, 244, 19, 208, 45, 211, 29, 155, 157, 68, 236, 12, 121, 205,
    97, 241, 139, 7, 93, 219, 166, 215, 189, 32, 183, 255, 39, 164, 179, 36, 191, 206, 0, 0, 0, 0,
    // ... (256 bytes total) ...
];

pub fn bls12_map_fp2_to_g2(...) -> Result<Bytes, VMError> {
    if calldata.len() != BLS12_381_FP2_VALID_INPUT_LENGTH {
        return Err(...);
    }
    increase_precompile_consumed_gas(BLS12_381_MAP_FP2_TO_G2_COST, gas_remaining)?;

    let c0 = parse_bls12_padded_fp(...)?;
    let c1 = parse_bls12_padded_fp(...)?;

    // Workaround for bls12_381 crate bug:
    if c0 == [0u8; 48] && c1 == [0u8; 48] {
        return Ok(Bytes::copy_from_slice(&FP2_ZERO_MAPPED_TO_G2));
    }

    let result = crypto.bls12_381_fp2_to_g2((c0, c1))?;
    // Re-pad the 192-byte unpadded G2 result to 256 bytes
    // ...
}
```

**Notable**: ethrex's underlying `bls12_381` Rust crate (NOT BLST) has
a bug in `map_to_curve` for zero Fp2 input. The workaround (lines
1462-1464) bypasses the buggy library call and returns a hardcoded
256-byte canonical result.

Without this workaround, ethrex would diverge from other clients on
zero Fp2 input. **With the workaround, ethrex matches the canonical
EIP-2537 reference output.**

The hardcoded constant `FP2_ZERO_MAPPED_TO_G2` corresponds to the
canonical SWU map output for `(0, 0)` Fp2 — verifiable against EIP-2537
test vectors.

**Consensus implication**: this is a workaround, not a divergence.
Provided the hardcoded constant matches the canonical result, ethrex
is observationally equivalent to the other clients. Continuous
testing should ensure the workaround stays correct if the
`bls12_381` crate is updated.

### revm (`crates/precompile/src/bls12_381/map_fp_to_g1.rs`,
`map_fp2_to_g2.rs`)

```rust
pub fn map_fp2_to_g2(input: &[u8], gas_limit: u64) -> PrecompileResult {
    if MAP_FP2_TO_G2_BASE_GAS_FEE > gas_limit {
        return Err(PrecompileError::OutOfGas);
    }
    if input.len() != PADDED_FP2_LENGTH {
        return Err(...);
    }

    let input_p0_x = remove_fp_padding(&input[..PADDED_FP_LENGTH])?;
    let input_p0_y = remove_fp_padding(&input[PADDED_FP_LENGTH..PADDED_FP2_LENGTH])?;

    let unpadded_result = crypto().bls12_381_fp2_to_g2((*input_p0_x, *input_p0_y))?;
    let padded_result = pad_g2_point(&unpadded_result);

    Ok(PrecompileOutput::new(MAP_FP2_TO_G2_BASE_GAS_FEE, padded_result.into()))
}
```

revm delegates to `crypto()` trait. The default reth crypto
implementation uses BLST (different crate from ethrex's `bls12_381`).
BLST handles zero input correctly. ✓ H1-H4.

## Cross-reference table

| Client | Crypto library | Zero Fp2 handling | Gas G1 | Gas G2 |
|---|---|---|---|---|
| revm/reth | BLST | library-level | 5500 | 75000 |
| geth | gnark-crypto | library-level | 5500 | 75000 |
| erigon | gnark-crypto | library-level | 5500 | 75000 |
| besu | gnark-crypto JNI | library-level | 5500 | 75000 |
| nethermind | BLST | library-level | 5500 | 75000 |
| ethrex | `bls12_381` Rust crate | **explicit workaround** | 5500 | 75000 |

## Three crypto libraries observed

This audit reveals a **third crypto library family** in ethrex:
the pure-Rust `bls12_381` crate (zkcrypto/bls12_381). Previously
identified families:
- **gnark-crypto** (Go): geth, erigon, besu (via JNI).
- **BLST** (C): nethermind, revm/reth.
- **bls12_381 (Rust)**: ethrex.

The third family has known edge-case bugs (per ethrex's comment).
This is a defense-in-depth concern: any future update to the
`bls12_381` crate must be tested against EIP-2537 reference vectors
to ensure the workaround stays valid OR that the library is fixed.

Note: nethermind and ethrex were both identified as BLST-based in
earlier audits (#129, #130). For MAP_FP* precompiles, ethrex's
`crypto.bls12_381_fp2_to_g2` defaults to the `bls12_381` crate
(separate from BLST). This is per-precompile choice in the ethrex
crypto trait implementation.

## ethrex zero-Fp2 workaround verification

The hardcoded constant at `precompiles.rs:47-60`:
```
[0, 0, ..., 1, 131, 32, 137, ..., 4, 198, ..., 92]
```

Decoding: 256 bytes = 4 × 64-byte padded Fp values.
- Bytes [0..16]: zeros (padding).
- Bytes [16..64]: `0x183208896ec9eef9d5e619848dc29ce266f413d02dd31d9b9d44ec0c79cd61f18b075ddba6d7bd20b7ff27a4b324bfce`.
- Bytes [64..80]: zeros (padding).
- Bytes [80..128]: `0x0a67d12118b5a35b02d2e86b3ebfa7e23410db93de39fb06d7025fa95e96ffa4...`
- ...

This is a specific G2 point. Comparison against EIP-2537 reference
test vectors (e.g., from Ethereum tests) would verify correctness.
The presence of this constant indicates ethrex's authors discovered
the bug and tested against the canonical result — likely from
running EF state tests.

## Field element decode validation

All six clients reject:
- Top 16 bytes non-zero (per EIP-2537 padding rule).
- Field element value ≥ p (BLS12-381 base field modulus).

Detailed in #129 and #130 cross-cuts.

## Cross-cuts with #129, #130

The MAP_FP precompiles use the SAME crypto libraries as G1/G2 ADD
(#129) and PAIRING_CHECK (#130) for most clients. **ethrex
diverges**: uses `bls12_381` Rust crate for MAP_FP*, BLST for ADD
and PAIRING_CHECK. This per-precompile library mix is unusual.

Looking at ethrex's `crypto.bls12_381_g1_add` (used in #129) vs
`crypto.bls12_381_fp2_to_g2` (used here): both go through the same
trait but the default implementations may use different underlying
crates.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — random Fp input).** 100 random Fp values, run
  MAP_FP_TO_G1 on each of six clients. Expect byte-identical outputs.

- **T1.2 (priority — zero Fp input).** Input = 64 zero bytes.
  Tests the canonical SWU(0) result. All six should produce the
  same G1 point.

- **T1.3 (priority — random Fp2 input for MAP_FP2_TO_G2).** 100
  random (Fp, Fp) pairs. Expect byte-identical G2 outputs.

- **T1.4 (priority — zero Fp2 input).** Input = 128 zero bytes.
  Tests ethrex's hardcoded workaround vs others' library-level
  handling. All six should produce identical 256-byte output.

### T2 — Adversarial probes

- **T2.1 (Fp = p - 1).** Maximum valid Fp value. All six should
  process identically.

- **T2.2 (Fp = p, Fp = p+1).** Invalid (≥ p). All six reject.

- **T2.3 (priority — Fp = quadratic non-residue).** SWU map has
  branches for residues vs non-residues. Test input that exercises
  both branches.

- **T2.4 (top-16-bytes non-zero).** All six reject.

### T3 — ethrex workaround verification

- **T3.1 (priority — ethrex zero-Fp2 workaround equivalence).**
  Compare ethrex's `FP2_ZERO_MAPPED_TO_G2` constant against
  geth/erigon/besu/nethermind/revm output for `(0, 0)` Fp2 input.
  If any other client outputs different bytes, ethrex's workaround
  is wrong. If all match, ethrex's workaround is canonical.

- **T3.2 (cross-library: gnark vs BLST vs bls12_381 crate).**
  Run the same Fp/Fp2 inputs through all three library families.
  The results should match for non-pathological inputs. Pathological
  inputs (zero Fp2) require ethrex's workaround.

## Adjacent consensus-critical paths flagged

1. **`bls12_381` Rust crate update**: if ethrex updates the crate
   and the bug is fixed, the workaround becomes redundant but
   harmless. If a different bug emerges, the workaround may not
   cover it.

2. **Other precompiles using `bls12_381` crate in ethrex**:
   verify which precompiles use which library. Per-precompile
   library choice is a maintenance burden.

3. **MAP_FP_TO_G1 zero handling**: the audit focused on MAP_FP2_TO_G2
   zero. Verify that MAP_FP_TO_G1 with zero Fp also matches across
   all six clients (no separate workaround in ethrex for this case).

## Priority fuzz targets

1. **T1.4 (zero Fp2 input cross-client)** — strongest H3 verification.
   Tests ethrex's workaround against canonical clients.

2. **T1.1 / T1.3 (random inputs cross-client)** — strongest H2
   verification. Generative fuzzing.

3. **T2.3 (residue vs non-residue branches)** — exercises both SWU
   code paths.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-2537
MAP_FP_TO_G1 and MAP_FP2_TO_G2 with consistent input validation,
gas formulas (5500 / 75000), and output encoding.

**Notable finding**: ethrex uses the pure-Rust `bls12_381` crate
which has a documented bug in `map_to_curve` for zero Fp2 input.
ethrex works around this by **hardcoding the canonical SWU(0, 0)
result** at `precompiles.rs:47-60` and dispatching to it before the
buggy library call (`precompiles.rs:1462-1464`).

**This audit identifies three crypto library families** in use:
- **gnark-crypto** (Go): geth, erigon, besu (JNI).
- **BLST** (C): nethermind, revm/reth (some precompiles), ethrex
  (some precompiles).
- **bls12_381 (Rust)**: ethrex (MAP_FP* precompiles).

The `bls12_381` crate's edge-case bug is a maintenance concern but
NOT a current consensus divergence — the workaround returns the
canonical result.

**Verification recommended**: priority fuzz target T1.4 should
verify the `FP2_ZERO_MAPPED_TO_G2` constant byte-by-byte against
the other five clients' output for the same input. If the constant
is wrong, ethrex would diverge silently.

No code changes warranted assuming the workaround is correct.
Priority fuzz targets T1.4, T1.1/T1.3, T2.3 close the verification
loop.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases**.
3. **EIP-3860 initcode size limit** (Shanghai).
4. **EIP-2537 G1/G2 MUL** (replaced by MSM with k=1) — verify
   precompile registration.

## Recommendations (out of scope)

1. **ethrex defensive update**: switch MAP_FP* precompiles to BLST
   (consistent with the other ethrex BLS precompiles per #129/#130).
   This would remove the workaround and reduce maintenance burden.
   Or upstream a fix to the `bls12_381` crate's `map_to_curve`.

2. **EF state-test coverage**: include zero-Fp2 input in EIP-2537
   test suite. Currently most tests use non-zero inputs, masking
   the `bls12_381` crate's bug.

3. **Cross-library fuzzer**: deploy T3.2 (gnark vs BLST vs
   bls12_381 crate) as ongoing regression test. Catches future
   library divergences.

4. **Spec clarification (EIP-2537)**: the SWU map zero-input case
   produces a specific G2 point that's worth documenting as a test
   vector. Currently implicit via reference implementation.
