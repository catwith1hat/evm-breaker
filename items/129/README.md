---
status: final
impact: none
last_update: 2026-05-08
builds_on: [94, 98]
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 129: EIP-2537 BLS12-381 G1_ADD / G2_ADD precompile point-at-infinity at Prague

## Summary

EIP-2537's `BLS12_G1ADD` (0x0b) and `BLS12_G2ADD` (0x0d) take two
encoded curve points and return their sum. The point at infinity is
encoded as all-zeros (no special tag) and the spec **forbids
subgroup checks on ADD** (subgroup membership is the caller's
responsibility). This item audits whether (1) the all-zeros input
is accepted, (2) any client erroneously performs a subgroup check,
(3) `inf + P = P` produces byte-identical canonical output across
clients, and (4) decode-time field-element validation (top 16 bytes
must be zero, value < p) is uniform.

All six audited clients (Fusaka checkouts) implement G1_ADD / G2_ADD
uniformly. The codebases split into two crypto-library families —
gnark-crypto (geth, erigon, besu via JNI) and BLST (revm, ethrex,
nethermind) — and both libraries implement the same EIP-2537
semantics. nethermind adds an explicit `IsInf` short-circuit that is
observationally equivalent to BLST's library-level handling.
Hypothesis disconfirmed.

## Question

Per EIP-2537:

- **`BLS12_G1ADD` (0x0b)**: input = 256 bytes (two G1 points × 128
  each); output = 128-byte G1 point (sum).
- **`BLS12_G2ADD` (0x0d)**: input = 512 bytes (two G2 points × 256
  each); output = 256-byte G2 point.

Each G1 point is `(x, y)` with each coordinate stored as 64 bytes
(16-byte zero pad + 48-byte big-endian field element modulo
`p = 0x1a01...aaab`). G2 doubles this with each coordinate being a
Fp2 element (two Fp values).

The point at infinity is encoded as **all-zeros**, with no
distinguishing tag. Spec semantics: `inf + P = P`, `inf + inf = inf`.

EIP-2537 is explicit on subgroup membership:

> Note: The function should not perform a subgroup check for input
> points. The verification of subgroup membership is the
> responsibility of the user.

This is intentional: the curve addition law is well-defined for all
curve points (not just subgroup elements). A naive
`IsInSubgroup`-then-add implementation would be both wasteful and
specification-incorrect.

The research question covers (a) handling of the all-zeros (infinity)
input, (b) accidental subgroup checks, (c) byte-level encoding of
the result for `inf + P = P`, and (d) decode-time validation that
neither rejects valid inputs nor admits non-canonical encodings.

Consensus relevance: precompile output bytes feed directly into the
calling contract via `RETURNDATA`. A divergent byte sequence — even
for a numerically equivalent point — produces different traces
downstream → state-root divergence.

## Hypotheses

- **H1.** All six accept all-zeros (infinity) input as a valid G1/G2
  point.
- **H2.** All six perform `IsOnCurve` validation at decode time.
- **H3.** All six **skip** the subgroup check on G1_ADD / G2_ADD.
- **H4.** All six produce byte-identical output for `inf + P = P`,
  `P + inf = P`, and `inf + inf = inf` cases.
- **H5.** All six reject non-canonical field elements (top 16 bytes
  non-zero, or 48-byte value ≥ p).

## Findings

### geth

`core/vm/contracts.go:926-960` (`bls12381G1Add`):

```go
// bls12381G1Add implements EIP-2537 G1Add precompile.
type bls12381G1Add struct{}

func (c *bls12381G1Add) Run(input []byte) ([]byte, error) {
    if len(input) != 256 {
        return nil, errBLS12381InvalidInputLength
    }
    var err error
    var p0, p1 *bls12381.G1Affine
    if p0, err = decodePointG1(input[:128]); err != nil { return nil, err }
    if p1, err = decodePointG1(input[128:]); err != nil { return nil, err }

    // No need to check the subgroup here, as specified by EIP-2537

    p0.Add(p0, p1)
    return encodePointG1(p0), nil
}
```

The explicit comment at line 953 cites EIP-2537 for the
subgroup-skip. ✓ H3.

`decodePointG1` at `contracts.go:1202-1222` checks `IsOnCurve()` and
rejects if false (✓ H2). `decodeBLS12381FieldElement` at
`contracts.go:1253-1269` rejects field elements whose top 16 bytes
are non-zero, then constructs the element via
`fp.BigEndian.Element(&res)` which itself rejects values ≥ p (✓
H5):

```go
func decodeBLS12381FieldElement(in []byte) (fp.Element, error) {
    if len(in) != 64 {
        return fp.Element{}, errors.New("invalid field element length")
    }
    for i := 0; i < 16; i++ {
        if in[i] != byte(0x00) {
            return fp.Element{}, errBLS12381InvalidFieldElementTopBytes
        }
    }
    var res [48]byte
    copy(res[:], in[16:])
    return fp.BigEndian.Element(&res)
}
```

For all-zeros input gnark's `IsOnCurve()` returns true (infinity is
on the projective curve), and the affine `Add` handles infinity
correctly. ✓ H1, H4.

### besu

`evm/.../precompile/BLS12G1AddPrecompiledContract.java:23-43`:

```java
public class BLS12G1AddPrecompiledContract extends AbstractBLS12PrecompiledContract {

  private static final int PARAMETER_LENGTH = 256;
  private static final Cache<Integer, PrecompileInputResultTuple> g1AddCache =
      AbstractPrecompiledContract.resultCacheBuilder().build();

  BLS12G1AddPrecompiledContract() {
    super("BLS12_G1ADD", LibGnarkEIP2537.BLS12_G1ADD_OPERATION_SHIM_VALUE, PARAMETER_LENGTH);
  }

  @Override
  public long gasRequirement(final Bytes input) {
    return 375L;
  }
}
```

besu's BLS12 precompiles bind to `LibGnarkEIP2537` — a JNI shim into
the same gnark-crypto Go library used by geth/erigon. Decode +
on-curve check + add semantics are inherited verbatim. The Caffeine
cache (line 26-27) is a performance optimization keyed on
`Hash(input)`; cached results are byte-identical to gnark's output.
✓ H1–H5 inherited from gnark-crypto.

### erigon

`execution/vm/contracts.go:898-933`:

```go
type bls12381G1Add struct{}

func (c *bls12381G1Add) Run(input []byte) ([]byte, error) {
    if len(input) != 256 {
        return nil, errBLS12381InvalidInputLength
    }
    p0, err := decodePointG1(input[:128])
    if err != nil { return nil, err }
    p1, err := decodePointG1(input[128:])
    if err != nil { return nil, err }

    // Compute r = p_0 + p_1
    p0.Add(&p0, &p1)
    return encodePointG1(&p0), nil
}
```

Same gnark-crypto-backed pattern as geth. erigon does not carry the
explicit "no subgroup check" comment, but the implementation calls
`G1Affine.Add` directly with no subgroup gate, achieving identical
behaviour. The decode helpers `decodePointG1` and
`decodeBLS12381FieldElement` are byte-for-byte ports of geth's. ✓
H1–H5.

### revm

`crates/precompile/src/bls12_381/g1_add.rs:20-45`:

```rust
pub fn g1_add(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    if G1_ADD_BASE_GAS_FEE > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }

    if input.len() != G1_ADD_INPUT_LENGTH {
        return Err(PrecompileHalt::Bls12381G1AddInputLength);
    }

    // Extract coordinates from padded input
    let [a_x, a_y] = remove_g1_padding(&input[..PADDED_G1_LENGTH])?;
    let [b_x, b_y] = remove_g1_padding(&input[PADDED_G1_LENGTH..])?;

    let a = (*a_x, *a_y);
    let b = (*b_x, *b_y);

    let unpadded_result = crypto().bls12_381_g1_add(a, b)?;

    // Pad the result for EVM compatibility
    let padded_result = pad_g1_point(&unpadded_result);

    Ok(EthPrecompileOutput::new(
        G1_ADD_BASE_GAS_FEE,
        padded_result.into(),
    ))
}
```

`remove_g1_padding` enforces top-16-bytes-zero (✓ H5). The actual
addition is delegated through the `crypto()` trait, whose default
implementation backs onto BLST. BLST's `blst_p1_add_or_double_affine`
correctly handles the infinity affine encoding. No subgroup check on
the call path. ✓ H1, H2 (via BLST's affine validation), H3, H4.

### ethrex

`crates/vm/levm/src/precompiles.rs:1056-1107` (`bls12_g1add`):

```rust
pub fn bls12_g1add(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    let (x_data, calldata) = calldata
        .split_first_chunk::<128>()
        .ok_or(PrecompileError::ParsingInputError)?;
    let (y_data, calldata) = calldata
        .split_first_chunk::<128>()
        .ok_or(PrecompileError::ParsingInputError)?;
    if !calldata.is_empty() {
        return Err(PrecompileError::ParsingInputError.into());
    }

    increase_precompile_consumed_gas(BLS12_381_G1ADD_COST, gas_remaining)
        .map_err(|_| PrecompileError::NotEnoughGas)?;

    let ax = parse_bls12_padded_fp(x_data[..64].try_into().map_err(...)?)?;
    let ay = parse_bls12_padded_fp(x_data[64..128].try_into().map_err(...)?)?;
    let bx = parse_bls12_padded_fp(y_data[..64].try_into().map_err(...)?)?;
    let by = parse_bls12_padded_fp(y_data[64..128].try_into().map_err(...)?)?;

    let result = crypto
        .bls12_381_g1_add((ax, ay), (bx, by))
        .map_err(bls12_g1_crypto_error)?;

    let mut output = [0u8; 128];
    output[16..64].copy_from_slice(&result[..48]);
    output[80..128].copy_from_slice(&result[48..96]);
    Ok(Bytes::copy_from_slice(&output))
}
```

`parse_bls12_padded_fp` enforces top-16-bytes-zero and value < p (✓
H5). The actual addition is delegated to `crypto.bls12_381_g1_add`,
whose default implementation backs onto BLST (same library as
nethermind and revm). The 96-byte unpadded result is re-padded
(16-zero + 48-byte each coordinate) before return. ✓ H1, H2, H3, H4
via BLST.

### nethermind

`Nethermind.Evm.Precompiles/std/Bls12381G1AddPrecompile.cs:14-42`:

```csharp
[SkipLocalsInit]
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    Metrics.Bls12381G1AddPrecompile++;

    if (!ValidateInputLength(inputData))
        return Errors.InvalidInputLength;

    G1 x = new(stackalloc long[G1.Sz]);
    G1 y = new(stackalloc long[G1.Sz]);
    Result result =
        x.TryDecodeRaw(inputData[..Eip2537.LenG1].Span) &&
        y.TryDecodeRaw(inputData[Eip2537.LenG1..].Span);

    if (result)
    {
        // adding to infinity point has no effect
        if (x.IsInf())
            return inputData[Eip2537.LenG1..].ToArray();

        if (y.IsInf())
            return inputData[..Eip2537.LenG1].ToArray();

        G1 res = x.Add(y);
        return res.EncodeRaw();
    }

    return result.Error!;
}
```

Distinctive pattern: explicit `IsInf` short-circuit that returns the
**raw input bytes** for the non-infinity point, without re-encoding
through BLST. This is observationally equivalent to the other
clients' library-level handling **iff** the input is canonically
encoded — which the `TryDecodeRaw` check ensures (it validates
top-16-bytes-zero and value < p before the `IsInf` branch). For
canonical input:

- The non-infinity point's raw 128 bytes are byte-identical to what
  BLST would produce after a round trip (16-zero pad + 48-byte
  big-endian × 2).
- For `inf + inf` both `x.IsInf()` and `y.IsInf()` are true; the
  first shortcut fires and returns y's all-zeros bytes — also the
  correct canonical encoding of infinity.

`G1.Add` uses BLST under the hood. No subgroup check on the call
path. ✓ H1, H2, H3, H4, H5.

## Cross-reference table

| Client | Crypto library | H1 (∞ accepted) | H2 (`IsOnCurve` at decode) | H3 (no subgroup check on ADD) | H5 (top-16 zero + value < p) |
|---|---|---|---|---|---|
| geth       | gnark-crypto (Go)        | ✓ via gnark `Add` | ✓ explicit `decodePointG1` line 1217 | ✓ explicit comment, line 953 | ✓ `decodeBLS12381FieldElement` |
| besu       | gnark-crypto via JNI      | ✓ inherited | ✓ inherited | ✓ inherited (JNI shim) | ✓ inherited |
| erigon     | gnark-crypto             | ✓ via gnark `Add` | ✓ `decodePointG1` (geth port) | ✓ no gate before `Add` | ✓ ported `decodeBLS12381FieldElement` |
| revm       | BLST (C)                 | ✓ via BLST | ✓ implicit in BLST affine ops | ✓ no gate before `bls12_381_g1_add` | ✓ `remove_g1_padding` |
| ethrex     | BLST                     | ✓ via BLST | ✓ implicit in BLST | ✓ no gate before `bls12_381_g1_add` | ✓ `parse_bls12_padded_fp` |
| nethermind | BLST                     | ✓ explicit `IsInf` shortcut + BLST | ✓ implicit in BLST decode | ✓ no gate before `Add` | ✓ `TryDecodeRaw` |

H4 (byte-identical output for `inf + P = P`, `P + inf = P`,
`inf + inf = inf`) holds for all six because:

- The four library-level handlers (geth, besu, erigon, revm, ethrex)
  re-encode the result using the canonical 16-zero-pad + 48-byte
  format. For `inf + P` this yields P's canonical encoding.
- nethermind's shortcut returns the raw input bytes, which
  `TryDecodeRaw` has already validated to be canonical — so the
  output matches what re-encoding would produce.

### Two crypto-library families

The codebases split cleanly along library lines:

- **gnark-crypto (Go)**: geth, erigon, besu (via JNI shim
  `LibGnarkEIP2537`). The Add law is implemented in
  `bls12381.G1Affine.Add` / `G2Affine.Add`.
- **BLST (C)**: revm, ethrex, nethermind. The Add law is
  `blst_p1_add_or_double_affine` / `blst_p2_add_or_double_affine`.

Both libraries are battle-tested, implement the same EIP-2537
semantics, and produce byte-identical outputs for canonical inputs.
The cross-library equivalence is itself a strong cross-implementation
verification.

### Cross-cuts with #94 (BLS MSM k = 0) and #98 (BLS MSM k = 1)

- Item #94: BLS MSM with empty input (k = 0). All six converge on
  success returning the identity (infinity) point.
- Item #98: BLS MSM with k = 1 (single pair). All six produce
  correct gas (12000) and result.
- This audit (#129): BLS ADD with infinity edge cases. All six
  uniform.

Combined, the BLS12-381 precompile suite has been audited across
three surfaces (k = 0 MSM, k = 1 MSM, infinity ADD). Remaining
unaudited are `PAIRING_CHECK` (0x11), `MAP_FP_TO_G1` (0x12),
`MAP_FP2_TO_G2` (0x13), and the deprecated `G1_MUL` / `G2_MUL`
addresses.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — generator + generator)*. Add the G1
  generator to itself; all six produce the doubled generator.
  Verifies the doubling formula in `Add`.
- **F1.2** *(priority — `inf + generator`)*. First input all-zeros,
  second input the G1 generator. All six produce the canonical
  encoding of the generator. Tests nethermind's `IsInf` shortcut
  against the gnark/BLST library paths.
- **F1.3** *(`generator + inf`)*. Mirror of F1.2 — tests the
  symmetric shortcut (`y.IsInf()` branch in nethermind).
- **F1.4** *(priority — `inf + inf`)*. Both inputs all-zeros.
  Output all-zeros (infinity).

### F2 — Adversarial / edge cases

- **F2.1** *(priority — point not on curve)*. Field elements decode
  cleanly (top 16 bytes zero, value < p) but `(x, y)` is not a
  curve point. All six reject with "invalid point: not on curve" or
  the library's equivalent.
- **F2.2** *(priority — non-subgroup point + generator)*. Input is
  on-curve but not in the subgroup of order r. Per EIP-2537 no
  subgroup check fires; all six output the (non-subgroup) sum.
  Strongest test for H3 — verifies neither library family has
  drifted into adding a subgroup gate.
- **F2.3** *(top-16-bytes non-zero)*. Field element with non-zero
  top byte. All six reject (geth: `errBLS12381InvalidFieldElementTopBytes`;
  ethrex: `parse_bls12_padded_fp` error; nethermind: `TryDecodeRaw`
  failure).
- **F2.4** *(field element ≥ p)*. Field element value is exactly p
  or p+1. All six reject at decode.
- **F2.5** *(priority — `generator + (-generator) = inf`)*. Add a
  point to its negation. Result is all-zeros. Basic correctness
  check.

### F3 — G2 parity

- **F3.1** *(`G2 inf + G2 generator`)*. Mirror of F1.2 for G2_ADD.
  All six clients implement G2_ADD with the same library family
  used for G1_ADD; the corresponding nethermind file is
  `Bls12381G2AddPrecompile.cs` with the same `IsInf` shortcut.
- **F3.2** *(G2 generator + G2 generator)*. Mirror of F1.1.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients implement
EIP-2537 G1_ADD and G2_ADD precompiles uniformly:

- The all-zeros (infinity) input is accepted as a valid point.
- Decode-time validation enforces on-curve membership and rejects
  non-canonical field elements (top-16-bytes-zero, value < p).
- No client performs a subgroup check on ADD, complying with
  EIP-2537.
- Output bytes are identical across all six for the
  `inf + P = P`, `P + inf = P`, and `inf + inf = inf` cases.

The implementations cleanly bifurcate into two crypto-library
families (gnark-crypto: geth/erigon/besu; BLST: revm/ethrex/nethermind),
with nethermind adding an explicit `IsInf` short-circuit that is
observationally equivalent to BLST's library-level handling. The
cross-library equivalence is a strong cross-implementation
verification: two independent BLS12-381 codebases produce
byte-identical outputs on canonical inputs.

No code changes warranted. Priority fuzz targets are F1.4 (`inf + inf`),
F2.2 (non-subgroup-point ADD — the strongest H3 test), and F2.5
(`P + (-P) = inf`). F3.1 / F3.2 close the G2 parity. Remaining
EIP-2537 audit surface: `PAIRING_CHECK` (0x11) — the most
security-sensitive precompile, with subgroup checks **required** per
spec and worth a dedicated audit.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_bls12_add.go`. The
probe drives geth's live `vm.PrecompiledContractsPrague`
G1_ADD (0x0b) and G2_ADD (0x0d) precompiles directly with
crafted inputs:

```
$ cd vendor/go-ethereum && go run \
    ../../items/129/probe/check_bls12_add.go

[precondition] precompiles registered at 0x0b and 0x0d
               G1 generator encoded as 128 bytes

[F1.4 priority] G1_ADD: inf + inf = inf
  PASS  output is all-zeros (infinity, 128 bytes)
[F1.2 priority] G1_ADD: inf + G = G
[F1.3 priority] G1_ADD: G + inf = G
[F2.5]          G1_ADD: G + (-G) = inf (negation flips y)
[F1.1 priority] G1_ADD: G + G = 2G (doubling)
                deterministic across calls

[H5] G1_ADD: top-16 bytes non-zero → "invalid field element top bytes"
[H5] G1_ADD: field element value = p → "invalid fp.Element encoding"

[length] G1_ADD: 100/257-byte input → "invalid input length"
[H2]     G1_ADD: not-on-curve (1, 1) → "invalid point: not on curve"

[F1.4 G2 parity] G2_ADD: inf + inf = inf (256-byte zero output)
[F3.1 priority]  G2_ADD: inf + G2 = G2 (byte-equal to G2 generator)
[length]         G2_ADD: 100-byte input → "invalid input length"

Done. Checks: 26  Failures: 0
```

Notable structural witnesses:

  * **H1 + H4 anchor** (F1.2/F1.3/F1.4): all-zeros input is
    accepted as the infinity point; `inf + P = P` and
    `P + inf = P` produce byte-identical canonical encoding;
    `inf + inf = inf` returns 128 zero bytes (G1) / 256 zero
    bytes (G2). The byte-equality vs the input bytes
    confirms canonical encoding round-trips.
  * **F2.5 negation anchor**: `G + (-G) = inf` works
    correctly using `(-G).y = p - G.y` on the curve `y² = x³ + 4`.
    Confirms the additive group structure.
  * **F1.1 doubling**: `G + G = 2G` produces a non-trivial
    output (≠ G, ≠ inf) and is deterministic across calls.
  * **H5 decode-time validation**: top-16-bytes non-zero
    rejected with the exact spec error message
    `"invalid field element top bytes"`; field element
    value = p rejected with `"invalid fp.Element encoding"`.
  * **H2 on-curve check**: bogus point `(1, 1)` (not on
    curve `y² = x³ + 4`) rejected with
    `"invalid point: not on curve"`.
  * **Length checks**: 100-byte and 257-byte inputs both
    rejected with `"invalid input length"`. G1_ADD requires
    exactly 256 bytes; G2_ADD exactly 512.
  * **G2 parity**: same semantics for G2_ADD with G2
    generator constants (Fp2 coordinates) — `inf + G2_gen
    = G2_gen` byte-equal verified.

The probe drives live geth symbols:
`vm.PrecompiledContractsPrague`, `vm.PrecompiledContract.Run`,
`common.HexToAddress`. Drift in the precompile dispatch or
the underlying gnark-crypto `G1Affine.Add` / `G2Affine.Add`
breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via direct precompile invocation across all
H1–H5 corner cases. The other five clients are
source-code-reviewed via the cross-reference table for
gnark-crypto (geth/erigon/besu) and BLST (revm/ethrex/
nethermind) library-family equivalence.

Cross-cuts items #94 (BLS MSM k=0), #98 (BLS MSM k=1),
#104 (KZG precompile). Remaining EIP-2537 audit surface
(per the conclusion): `PAIRING_CHECK` (0x11),
`MAP_FP_TO_G1` (0x12), `MAP_FP2_TO_G2` (0x13).
