---
status: final
impact: none
last_update: 2026-05-08
builds_on: [129, 130]
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 131: EIP-2537 BLS12-381 MAP_FP_TO_G1 (0x10) / MAP_FP2_TO_G2 (0x11) at Prague

## Summary

The two SWU-map precompiles convert a field element to a curve
point. The Simplified Shallue–van de Woestijne–Ulas map is at the
heart of `hash_to_curve` for BLS-based protocols (signature
aggregation, threshold sigs). Edge cases — zero field elements,
quadratic non-residues, values near `p - 1` — exercise the SWU
exception branches and any underlying-library bugs.

All six audited clients (Fusaka checkouts) implement
`MAP_FP_TO_G1` (0x10) and `MAP_FP2_TO_G2` (0x11) with consistent
input validation, the EIP-2537-final gas costs (5500 and 23800),
and canonical SWU output. **One notable detail**: ethrex's
underlying `bls12_381` Rust crate has a documented bug in
`map_to_curve` for the `(0, 0)` Fp2 input. ethrex works around
this with a hardcoded canonical 256-byte constant
(`FP2_ZERO_MAPPED_TO_G2`) at `crates/vm/levm/src/precompiles.rs:47-60`,
dispatched before the buggy library call at line 1462-1464. The
workaround keeps ethrex byte-equivalent to the other five clients
on this input. Hypothesis disconfirmed under that contingency.

## Question

Per EIP-2537 (Pectra-final):

- **`BLS12_MAP_FP_TO_G1` (0x10)** — input = 64 bytes (one Fp
  element); output = 128-byte G1 point; gas = 5500.
- **`BLS12_MAP_FP2_TO_G2` (0x11)** — input = 128 bytes (one Fp2
  element = two Fp); output = 256-byte G2 point; gas = 23800.

The SWU map deterministically converts every field element to a
valid subgroup point (after cofactor clearing). Edge cases of
particular interest:

- Zero field element (`Fp::zero()`, `Fp2::zero()`).
- Field elements that are quadratic non-residues (the SWU map has
  branches for residues vs non-residues).
- Field elements near the boundary (`p - 1`).
- Field elements ≥ p (must be rejected at decode).

The research question covers (a) zero-input handling — including
known underlying-library bugs, (b) cofactor clearing approach, and
(c) byte-level encoding of the output G1/G2 point.

Consensus relevance: BLS-based protocols on-chain use
`hash_to_curve = SWU(hash(message))`. A divergence in `MAP_FP_TO_G1`
directly forks the chain on any block exercising hash-to-curve.

Note on gas: the previous spec draft used 75000 for
`MAP_FP2_TO_G2`; the Pectra-final EIP-2537 lowered this to **23800**
(consistent with item #98's MSM k=1 G2 gas of 22500 — they're
calibrated together).

## Hypotheses

- **H1.** All six accept all canonically-encoded field elements as
  valid input (no rejection beyond top-16-bytes-zero and value < p).
- **H2.** All six produce byte-identical G1/G2 points for the same
  Fp/Fp2 input.
- **H3.** All six handle zero Fp/Fp2 input correctly (the canonical
  SWU map of zero per EIP-2537 reference vectors).
- **H4.** All six use gas formulas `5500` for `MAP_FP_TO_G1` and
  `23800` for `MAP_FP2_TO_G2`.

## Findings

### geth

`core/vm/contracts.go:1291-1359`:

```go
type bls12381MapG1 struct{}

func (c *bls12381MapG1) RequiredGas(input []byte) uint64 {
    return params.Bls12381MapG1Gas
}

func (c *bls12381MapG1) Run(input []byte) ([]byte, error) {
    if len(input) != 64 {
        return nil, errBLS12381InvalidInputLength
    }
    fe, err := decodeBLS12381FieldElement(input)
    if err != nil { return nil, err }
    r := bls12381.MapToG1(fe)
    return encodePointG1(&r), nil
}

type bls12381MapG2 struct{}

func (c *bls12381MapG2) Run(input []byte) ([]byte, error) {
    if len(input) != 128 {
        return nil, errBLS12381InvalidInputLength
    }
    c0, err := decodeBLS12381FieldElement(input[:64]); if err != nil { return nil, err }
    c1, err := decodeBLS12381FieldElement(input[64:]); if err != nil { return nil, err }
    r := bls12381.MapToG2(bls12381.E2{A0: c0, A1: c1})
    return encodePointG2(&r), nil
}
```

Constants at `params/protocol_params.go:168-169`:

```go
Bls12381MapG1Gas uint64 = 5500  // Gas price for BLS12-381 mapping field element to G1 operation
Bls12381MapG2Gas uint64 = 23800 // Gas price for BLS12-381 mapping field element to G2 operation
```

Uses gnark-crypto's `bls12381.MapToG1` / `MapToG2`. Both helpers
handle zero input correctly (gnark's reference implementation maps
`0 → (constant subgroup point)` per the EIP-2537 reference). ✓
H1, H2, H3, H4.

### besu

`evm/.../precompile/BLS12MapFpToG1PrecompiledContract.java:23-46`:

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

`BLS12MapFp2ToG2PrecompiledContract.java:23-46` mirrors the pattern
with `PARAMETER_LENGTH = 128`,
`LibGnarkEIP2537.BLS12_MAP_FP2_TO_G2_OPERATION_SHIM_VALUE`, and
`gasRequirement` returning `23_800L`. JNI-shimmed gnark-crypto
inherits the canonical SWU semantics. ✓ H1, H2, H3, H4.

### erigon

`execution/vm/contracts.go:1259-1326`:

```go
type bls12381MapFpToG1 struct{}

func (c *bls12381MapFpToG1) RequiredGas(input []byte) uint64 {
    return params.Bls12381MapFpToG1Gas
}

func (c *bls12381MapFpToG1) Run(input []byte) ([]byte, error) {
    if len(input) != 64 {
        return nil, errBLS12381InvalidInputLength
    }
    fe, err := decodeBLS12381FieldElement(input)
    if err != nil { return nil, err }
    r := bls12381.MapToG1(fe)
    return encodePointG1(&r), nil
}

type bls12381MapFp2ToG2 struct{}

func (c *bls12381MapFp2ToG2) Run(input []byte) ([]byte, error) {
    if len(input) != 128 {
        return nil, errBLS12381InvalidInputLength
    }
    c0, err := decodeBLS12381FieldElement(input[:64]); if err != nil { return nil, err }
    c1, err := decodeBLS12381FieldElement(input[64:]); if err != nil { return nil, err }
    r := bls12381.MapToG2(bls12381.E2{A0: c0, A1: c1})
    return encodePointG2(&r), nil
}
```

Constants at `execution/protocol/params/protocol.go:174-175`:

```go
Bls12381MapFpToG1Gas  uint64 = 5500
Bls12381MapFp2ToG2Gas uint64 = 23800
```

Same gnark-crypto-backed pattern as geth, with more descriptive
type names. ✓ H1, H2, H3, H4.

### revm

`crates/precompile/src/bls12_381/map_fp_to_g1.rs:21-41`:

```rust
pub fn map_fp_to_g1(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    if MAP_FP_TO_G1_BASE_GAS_FEE > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }

    if input.len() != PADDED_FP_LENGTH {
        return Err(PrecompileHalt::Bls12381MapFpToG1InputLength);
    }

    let input_p0 = remove_fp_padding(input)?;

    let unpadded_result = crypto().bls12_381_fp_to_g1(input_p0)?;

    let padded_result = pad_g1_point(&unpadded_result);

    Ok(EthPrecompileOutput::new(
        MAP_FP_TO_G1_BASE_GAS_FEE,
        padded_result.into(),
    ))
}
```

`crates/precompile/src/bls12_381/map_fp2_to_g2.rs:24-45` follows
the same pattern for Fp2 → G2.

Constants at `crates/precompile/src/bls12_381_const.rs:46-49`:

```rust
pub const MAP_FP_TO_G1_BASE_GAS_FEE:  u64 = 5500;
pub const MAP_FP2_TO_G2_BASE_GAS_FEE: u64 = 23800;
```

Both delegate to `crypto().bls12_381_fp_to_g1` / `bls12_381_fp2_to_g2`,
whose default reth implementation uses BLST. BLST's
`blst_map_to_g1` / `blst_map_to_g2` handle zero input correctly
(no library bug). The `remove_fp_padding` / `remove_g2_padding`
helpers enforce top-16-bytes-zero and value < p. revm even has a
sanity test at `map_fp_to_g1.rs:48-53` verifying that a non-canonical
Fp input is rejected with `PrecompileHalt::NonCanonicalFp`. ✓ H1,
H2, H3, H4.

### ethrex

`crates/vm/levm/src/precompiles.rs:1403-1433` (`bls12_map_fp_to_g1`):

```rust
pub fn bls12_map_fp_to_g1(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    if calldata.len() != BLS12_381_FP_VALID_INPUT_LENGTH {
        return Err(PrecompileError::ParsingInputError.into());
    }
    increase_precompile_consumed_gas(BLS12_381_MAP_FP_TO_G1_COST, gas_remaining)?;

    let fp = parse_bls12_padded_fp(
        calldata[0..PADDED_FIELD_ELEMENT_SIZE_IN_BYTES].try_into()
            .map_err(|_| InternalError::TypeConversion)?,
    )?;

    let result = crypto.bls12_381_fp_to_g1(&fp)
        .map_err(crypto_error_to_precompile)?;

    let mut output = [0u8; 128];
    output[16..64].copy_from_slice(&result[0..48]);
    output[80..128].copy_from_slice(&result[48..96]);
    Ok(Bytes::copy_from_slice(&output))
}
```

`crates/vm/levm/src/precompiles.rs:1435-1479` (`bls12_map_fp2_to_g2`)
contains the **`(0, 0)` workaround**:

```rust
pub fn bls12_map_fp2_to_g2(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    if calldata.len() != BLS12_381_FP2_VALID_INPUT_LENGTH {
        return Err(PrecompileError::ParsingInputError.into());
    }
    increase_precompile_consumed_gas(BLS12_381_MAP_FP2_TO_G2_COST, gas_remaining)?;

    let c0 = parse_bls12_padded_fp(/* calldata[0..64] */)?;
    let c1 = parse_bls12_padded_fp(/* calldata[64..128] */)?;

    if c0 == [0u8; 48] && c1 == [0u8; 48] {
        return Ok(Bytes::copy_from_slice(&FP2_ZERO_MAPPED_TO_G2));
    }

    let result = crypto.bls12_381_fp2_to_g2((c0, c1))
        .map_err(crypto_error_to_precompile)?;

    let mut output = [0u8; 256];
    output[16..64].copy_from_slice(&result[0..48]);
    output[80..128].copy_from_slice(&result[48..96]);
    output[144..192].copy_from_slice(&result[96..144]);
    output[208..256].copy_from_slice(&result[144..192]);
    Ok(Bytes::copy_from_slice(&output))
}
```

The constant at `crates/vm/levm/src/precompiles.rs:44-60`:

```rust
/// Precomputed result for MAP_FP2_TO_G2 when input is (Fp::zero(), Fp::zero()).
/// The bls12_381 crate's map_to_curve does not handle the zero Fp2 case correctly,
/// so we return the known-correct padded result directly.
const FP2_ZERO_MAPPED_TO_G2: [u8; 256] = [
    0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 131, 32, 137, 110, 201, 238, 249, 213, 230,
    25, 132, 141, 194, 156, 226, 102, 244, 19, 208, 45, 211, 29, 155, 157, 68, 236, 12, 121, 205,
    97, 241, 139, 7, 93, 219, 166, 215, 189, 32, 183, 255, 39, 164, 179, 36, 191, 206, 0, 0, 0, 0,
    /* … 256 bytes total: x_0||x_1||y_0||y_1 padded G2 representation … */
];
```

Gas constants at `crates/vm/levm/src/gas_cost.rs:192-195`:

```rust
pub const BLS12_381_MAP_FP_TO_G1_COST:  u64 = 5500;
pub const BLS12_381_MAP_FP2_TO_G2_COST: u64 = 23800;
```

ethrex's `crypto.bls12_381_fp2_to_g2` default backs onto the
pure-Rust `bls12_381` crate (zkcrypto/bls12_381) — **distinct from
the BLST library used by revm and nethermind**. The `bls12_381`
crate has a documented bug in `map_to_curve` for `Fp2::zero()`
input, which ethrex bypasses by intercepting the `(0, 0)` case
with the hardcoded canonical result.

The auxiliary script at `items/131/check_fp2_zero.go` independently
verifies that ethrex's `FP2_ZERO_MAPPED_TO_G2` constant matches
what gnark-crypto's `MapToG2(E2{A0: 0, A1: 0})` produces — i.e.
the workaround returns the canonical EIP-2537 result. Provided that
constant remains correct (no silent breakage if the `bls12_381`
crate is updated), ethrex is byte-equivalent to the other five
clients on this input.

✓ H1, H2 (under workaround validity), H3 (via workaround), H4.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381FpToG1Precompile.cs:14-33`:

```csharp
[SkipLocalsInit]
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    Metrics.Bls12381FpToG1Precompile++;

    if (!ValidateInputLength(inputData))
        return Errors.InvalidInputLength;

    G1 res = new(stackalloc long[G1.Sz]);
    Result result = Eip2537.ValidRawFp(inputData.Span);

    if (!result)
        return result.Error!;

    // map field point to G1
    ReadOnlySpan<byte> fp = inputData[Eip2537.LenFpPad..Eip2537.LenFp].Span;
    res.MapTo(fp);

    return res.EncodeRaw();
}
```

`Bls12381Fp2ToG2Precompile.cs:14-39` mirrors the pattern, validating
**both** Fp halves of the Fp2 input via `Eip2537.ValidRawFp`
(top-16-bytes-zero + value < p) before calling
`G2.MapTo(fp0, fp1)`.

Gas constants at
`Nethermind.Evm.Precompiles/Bls12381FpToG1Precompile.cs:23` and
`Bls12381Fp2ToG2Precompile.cs:23`:

```csharp
public long BaseGasCost(IReleaseSpec _) => 5500L;   // FpToG1
public long BaseGasCost(IReleaseSpec _) => 23800L;  // Fp2ToG2
```

Uses BLST (`Nethermind.Crypto.Bls.P1` / `P2`) — the same library as
revm, distinct from ethrex's `bls12_381` crate. BLST handles zero
input correctly. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | H1 (canonical input) | H2 (byte-identical output) | H3 (zero handling) | H4 (5500 / 23800 gas) | Crypto library |
|---|---|---|---|---|---|
| geth       | ✓ `decodeBLS12381FieldElement` | ✓ via gnark `MapToG1/G2` | ✓ library handles | ✓ `Bls12381MapG1Gas`, `MapG2Gas` | gnark-crypto (Go) |
| besu       | ✓ via JNI shim length check | ✓ via gnark JNI | ✓ inherited | ✓ `5_500L`, `23_800L` | gnark-crypto via JNI |
| erigon     | ✓ same `decodeBLS12381FieldElement` (geth port) | ✓ via gnark | ✓ library handles | ✓ `Bls12381MapFpToG1Gas`, `MapFp2ToG2Gas` | gnark-crypto |
| revm       | ✓ `remove_fp_padding` (rejects with `NonCanonicalFp`) | ✓ via BLST | ✓ library handles | ✓ `MAP_FP_TO_G1_BASE_GAS_FEE`, `MAP_FP2_TO_G2_BASE_GAS_FEE` | BLST |
| ethrex     | ✓ `parse_bls12_padded_fp` | ✓ via `bls12_381` crate **+ explicit (0,0) workaround** | ✓ workaround for Fp2 zero, library otherwise | ✓ `BLS12_381_MAP_FP_TO_G1_COST`, `MAP_FP2_TO_G2_COST` | `bls12_381` (Rust) — distinct from BLST |
| nethermind | ✓ `Eip2537.ValidRawFp` | ✓ via BLST | ✓ library handles | ✓ `BaseGasCost = 5500L / 23800L` | BLST |

All six produce byte-identical output for canonical inputs,
including the zero Fp2 case once ethrex's workaround is applied.

### Three crypto-library families

This audit confirms three distinct crypto-library families across
the six clients:

- **gnark-crypto (Go)** — geth, erigon, besu (via JNI shim
  `LibGnarkEIP2537`).
- **BLST (C)** — revm, nethermind. (Items #129 and #130 also
  routed ethrex through BLST, but for `MAP_FP*` precompiles the
  ethrex `crypto` trait routes through the third family.)
- **`bls12_381` Rust crate (zkcrypto/bls12_381)** — ethrex.

The `bls12_381` crate's edge-case bug (`map_to_curve` for zero Fp2)
is a *known issue* in the upstream library; ethrex's workaround
sidesteps it. This is **not a current consensus divergence** — the
hardcoded constant returns the canonical result — but it is a
maintenance liability: any update to the `bls12_381` crate must be
re-tested against EIP-2537 reference vectors to ensure the
workaround stays valid (or is removed because the upstream bug is
fixed).

`items/131/check_fp2_zero.go` provides an independent witness:
running it links against gnark-crypto, computes
`MapToG2(E2{A0: 0, A1: 0})`, and byte-compares the output against
`FP2_ZERO_MAPPED_TO_G2`. Standing regression coverage.

### Cross-cuts with #129 (G1/G2 ADD) and #130 (PAIRING_CHECK)

All four BLS12-381 audits exercise the same field-element decode
path (`top-16-bytes-zero` + `value < p`) and the same encoding
back to padded G1/G2 representation. Where ADD has *no subgroup
check* (per spec) and PAIRING_CHECK *requires* subgroup checks,
the SWU map *implicitly* produces a subgroup point through
cofactor clearing — no explicit subgroup check is required at the
precompile level because the map-then-clear pipeline guarantees
membership.

| Property | ADD #129 | PAIRING_CHECK #130 | MAP #131 |
|---|---|---|---|
| `IsOnCurve` at decode | ✓ explicit | ✓ explicit | n/a (input is a field element, not a point) |
| Subgroup check | **forbidden** | **required** | implicit via cofactor clearing |
| Gas | 375 / 600 | `32600·k + 37700` | 5500 / 23800 |
| Library mix | gnark / BLST | gnark / BLST | gnark / BLST / `bls12_381` |

ethrex's per-precompile library choice (BLST for ADD/PAIRING in
items #129 and #130, but `bls12_381` for MAP_FP*) is the only
client of the six that mixes libraries within the same EIP family.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — random Fp input, MAP_FP_TO_G1)*. 100 random
  Fp values; run on each of the six clients; expect byte-identical
  G1 outputs.
- **F1.2** *(priority — zero Fp input, MAP_FP_TO_G1)*. Input = 64
  zero bytes. All six produce the canonical SWU(0) → G1 point.
- **F1.3** *(priority — random Fp2 input, MAP_FP2_TO_G2)*. 100
  random `(Fp, Fp)` pairs. Expect byte-identical G2 outputs.
- **F1.4** *(priority — zero Fp2 input, MAP_FP2_TO_G2)*.
  - **Pre-state:** Input = 128 zero bytes
    (`Fp2 = (Fp::zero(), Fp::zero())`).
  - **Trigger:** Call `MAP_FP2_TO_G2(0x11)` on each of the six
    clients.
  - **Per-client expected outcome:** All six output the same 256
    bytes — gnark-crypto/geth, gnark-crypto/erigon, gnark-crypto/besu,
    BLST/revm, BLST/nethermind via library; ethrex via the
    `FP2_ZERO_MAPPED_TO_G2` hardcoded workaround.
  - **Divergence claim:** none expected, **but contingent on
    ethrex's workaround constant being correct**. The auxiliary
    script `items/131/check_fp2_zero.go` verifies this against
    gnark-crypto.

### F2 — Adversarial probes

- **F2.1** *(`Fp = p - 1`)*. Maximum valid Fp value. All six
  process identically.
- **F2.2** *(`Fp = p`, `Fp = p + 1`)*. Invalid (≥ p). All six reject
  at decode.
- **F2.3** *(priority — Fp at quadratic non-residue)*.
  - **Pre-state:** A specific Fp value known to be a non-residue.
    The SWU map has a branch on residue/non-residue status; this
    test exercises the non-residue path.
  - **Trigger:** Call `MAP_FP_TO_G1` with the non-residue input.
  - **Per-client expected outcome:** All six output the same G1
    point — verifies both library families implement the SWU
    branches identically.
- **F2.4** *(top-16-bytes non-zero)*. All six reject (geth:
  `errBLS12381InvalidFieldElementTopBytes`; revm:
  `NonCanonicalFp`; ethrex: `parse_bls12_padded_fp` error;
  nethermind: `Eip2537.ValidRawFp` failure).

### F3 — ethrex workaround verification

- **F3.1** *(priority — ethrex `FP2_ZERO_MAPPED_TO_G2` byte-equality)*.
  - **Pre-state:** None.
  - **Trigger:** Compile and run `items/131/check_fp2_zero.go`
    (`go run ../items/131/check_fp2_zero.go` from `go-ethereum/`).
  - **Per-client expected outcome:** The script computes
    `bls12381.MapToG2(E2{A0: 0, A1: 0})` via gnark-crypto and
    byte-compares against the hardcoded constant. Output:
    `MATCH — ethrex FP2_ZERO_MAPPED_TO_G2 is correct.`
  - **Divergence claim:** none; standing regression coverage.

- **F3.2** *(cross-library matrix)*. Run a matrix of
  Fp / Fp2 inputs through gnark-crypto, BLST, and the
  `bls12_381` crate independently; compare outputs. The three
  must agree on canonical inputs; on the zero Fp2 input the
  `bls12_381` crate is known to differ — the workaround must
  remain in place until that crate is fixed.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement EIP-2537 `MAP_FP_TO_G1` (5500 gas) and `MAP_FP2_TO_G2`
(23800 gas) with consistent input validation and canonical SWU
output. Three crypto-library families are in use (gnark-crypto,
BLST, `bls12_381` Rust crate), with ethrex the lone client using
the third family for these two precompiles.

The `bls12_381` crate's `map_to_curve` bug for `Fp2::zero()` is
sidestepped by ethrex's hardcoded `FP2_ZERO_MAPPED_TO_G2` constant
at `crates/vm/levm/src/precompiles.rs:44-60`, dispatched ahead of
the buggy library call at line 1462-1464. The constant matches
gnark-crypto's canonical output (verified by
`items/131/check_fp2_zero.go`); under that contingency ethrex is
byte-equivalent to the other five clients.

**No current consensus divergence**, but the workaround is a
maintenance liability: any update to the `bls12_381` crate
requires re-running the verification script to ensure the
constant is still canonical (or replacing the workaround with the
library call once the upstream bug is fixed).

No code changes warranted assuming the workaround stays valid.
Priority fuzz targets F1.4 (zero Fp2 cross-client), F2.3 (residue
vs non-residue branches), F3.1 (workaround constant verification)
close the verification loop. F3.1 in particular should be wired
into ethrex CI as standing regression coverage.

Recommendation (out of scope but worth flagging upstream): ethrex
could either (a) switch the `MAP_FP*` precompiles to BLST to match
the rest of its BLS12-381 surface, eliminating the workaround, or
(b) upstream a fix to the `bls12_381` crate's `map_to_curve` for
the zero Fp2 case.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_swu_map.go`. The
probe drives geth's live `vm.PrecompiledContractsPrague` at
addresses 0x10 (MAP_FP_TO_G1) and 0x11 (MAP_FP2_TO_G2)
directly:

```
$ cd vendor/go-ethereum && go run \
    ../../items/131/probe/check_swu_map.go

[H4] gas constants: MAP_FP_TO_G1=5500, MAP_FP2_TO_G2=23800
     params.Bls12381MapG1Gas = 5500; MapG2Gas = 23800
     RequiredGas confirmed for both

[F1.2 priority] MAP_FP_TO_G1: zero Fp → real G1 point
       (deterministic, canonical padding)
[F1.4 priority] MAP_FP2_TO_G2: zero Fp2 → real G2 point
       (deterministic, all 4 zero pads canonical)
[F1.1] SWU(1) ≠ SWU(0) (deterministic but distinct)
[F2.1] Fp = p - 1 → ACCEPT (max valid)
[F2.2] Fp = p / Fp = p+1 → "invalid fp.Element encoding"
[F2.4] top-16 nonzero → "invalid field element top bytes"
[length] FpToG1: 63/64/65/empty checks
         Fp2ToG2: 127/128/129/64 checks
[F2.4 G2] top-16-nonzero in either Fp half rejected
[F2.2 G2] c0 = p → rejected
[output] G1: 128 bytes (16-zero × 2)
         G2: 256 bytes (16-zero × 4)
[determinism] same input → same output across multiple calls

Done. Checks: 44  Failures: 0
```

Notable structural witnesses:

  * **H4 gas constants** verified directly: `5500` for
    `MAP_FP_TO_G1` and `23800` for `MAP_FP2_TO_G2`.
    `RequiredGas` returns the constant regardless of input
    contents (no per-input scaling).
  * **F1.2 zero Fp** (priority): 64-byte zero input produces
    a non-trivial 128-byte G1 point with canonical padding
    (16-zero pad on each coordinate). Output is deterministic
    across calls.
  * **F1.4 zero Fp2** (priority): 128-byte zero input
    produces a non-trivial 256-byte G2 point with all four
    16-byte zero pads canonical. The probe verifies geth's
    gnark-crypto path handles this correctly. The
    cross-cutting `items/131/check_fp2_zero.go` separately
    verifies that ethrex's `FP2_ZERO_MAPPED_TO_G2` constant
    matches gnark-crypto's output for this case.
  * **SWU branch differentiation (F1.1)**: `SWU(1) ≠ SWU(0)`
    confirms the map is non-trivial — distinct inputs give
    distinct outputs.
  * **Boundary acceptance**: `Fp = p - 1` (the largest valid
    field element) is accepted and produces a valid G1 point.
  * **Boundary rejection**: `Fp = p` and `Fp = p + 1` rejected
    with `"invalid fp.Element encoding"` (gnark's underlying
    field-element decoder catches values ≥ p).
  * **Top-16 byte-stripped form**: `"invalid field element
    top bytes"` for both G1 and G2 inputs (verified for both
    halves of Fp2).
  * **Length gates**: 63/65/empty rejected for FpToG1;
    127/129/64 rejected for Fp2ToG2.
  * **Output canonical structure**: G1 = 128 bytes with
    `[zero(16) || x(48) || zero(16) || y(48)]`; G2 = 256
    bytes with `[zero(16) || c(48)]` × 4.
  * **Determinism**: 3-call repetition of `MAP_FP_TO_G1` and
    2-call repetition of `MAP_FP2_TO_G2` produce
    byte-identical outputs.

The probe drives live geth symbols:
`vm.PrecompiledContractsPrague`, `vm.PrecompiledContract.Run`,
`vm.PrecompiledContract.RequiredGas`,
`params.Bls12381MapG1Gas`, `params.Bls12381MapG2Gas`. Drift
in the precompile dispatch or the gnark-crypto `MapToG1` /
`MapToG2` functions breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 44 corner cases including the zero-input H3
anchor for both Fp and Fp2. The other five clients are
source-code-reviewed via the cross-reference table:

  * gnark-crypto family: geth, erigon, besu (via JNI shim).
  * BLST family: revm, nethermind.
  * `bls12_381` Rust crate (third family): ethrex — with
    the documented `(0, 0)` Fp2 workaround intercepting via
    the hardcoded `FP2_ZERO_MAPPED_TO_G2` constant.

The auxiliary `items/131/check_fp2_zero.go` provides
standing regression coverage that ethrex's workaround
constant remains canonical (matching gnark-crypto's
output).

Combined with #94 (BLS MSM k=0), #98 (BLS MSM k=1), #129
(G1/G2 ADD), #130 (PAIRING_CHECK), this **closes 5 of the
6 EIP-2537 precompile audits**. The remaining audit
surface is `G1_MUL` / `G2_MUL` (deprecated single-pair
multiplication, addresses 0x0c / 0x0e — likely uniform per
the gnark-vs-BLST pattern observed throughout this audit
class).
