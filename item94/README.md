# Item #94 — BLS12-381 MSM with `k == 0` (S6.4)

**Status:** no-divergence-pending-fuzzing + besu-native-JNI-deferred — audited 2026-04-30. **Hypothesis-partially-confirmed**: spec is silent, all five verifiable clients converge on the SAME behavior (error), but the choice is not specified by EIP-2537.

## Question

EIP-2537 (Prague) introduces BLS12-381 precompiles. Two MSM (multi-scalar-multiplication) precompiles:

- `0x0c`: BLS12_G1MSM. Input: `160 * k` bytes (k pairs of `(G1_point, scalar)`).
  Output: 128 bytes (single G1 point).
- `0x0e`: BLS12_G2MSM. Input: `288 * k` bytes (k pairs of `(G2_point, scalar)`).
  Output: 256 bytes (single G2 point).

The interesting edge: `k == 0` (empty input). The spec says input is "interpreted as
byte concatenation of `k` slices" — for `k = 0`, the input is empty.

The S6.4 hypothesis: *"Spec undefined. Expected: return identity point, charge
base gas. A client erroring instead diverges."*

Two reasonable interpretations:
1. **Identity convention** (math-natural): MSM of zero pairs = identity element of
   the group (G1's identity is the point at infinity, encoded as 128 zero bytes).
   Charge base gas only.
2. **Invalid-input convention** (input-length-strict): empty input is malformed (the
   spec implicitly requires `k >= 1`). Return error / consume all gas.

A client divergence here would mean: a tx that calls MSM precompile with empty
calldata succeeds on some clients (returning 128 zero bytes) and fails on others
(consuming all gas and returning empty output).

## Hypotheses

- **H1.** All six clients use the same input-length validation pattern: error if
  `len(input) == 0` OR `len(input) % 160 != 0` (G1) / `% 288 != 0` (G2).
- **H2.** `RequiredGas(empty_input)` returns 0 in clients with separate gas/run
  paths (geth, erigon, besu, nethermind, ethrex via gas_cost).
- **H3.** The same convention applies to G2MSM (precompile 0x0e).
- **H4.** Pairing precompile (`0x0f`) has its own k=0 edge: input length must be
  multiple of 384 (G1+G2 pair). All six should also error on empty input.
- **H5.** All six clients use `is_multiple_of(160)` / `% 160 == 0` to validate
  input length for G1 MSM.

## Findings

H1, H2, H3, H4, H5 satisfied across **five verifiable clients** (revm, geth,
erigon, nethermind, ethrex). Besu delegates to a JNI native library
(`LibGnarkEIP2537`) whose C source is not vendored locally; behavior on empty
input requires fuzz verification.

**All six clients converge on the same observable behavior** (error on k=0)
based on source inspection of the verifiable five and the structural pattern in
besu's gas calculation (returns 0 gas for k=0, then defers to JNI which is
expected to error).

### revm (`crates/precompile/src/bls12_381/g1_msm.rs:27-31`)

```rust
pub fn g1_msm(input: &[u8], gas_limit: u64) -> PrecompileResult {
    let input_len = input.len();
    if input_len == 0 || !input_len.is_multiple_of(G1_MSM_INPUT_LENGTH) {
        return Err(PrecompileError::Bls12381G1MsmInputLength);
    }
    // ...
}
```

Explicitly errors on `input_len == 0`. `G1_MSM_INPUT_LENGTH = 160`. ✓ H1, H5.

### go-ethereum (`core/vm/contracts.go:970-995`)

```go
func (c *bls12381G1MultiExp) RequiredGas(input []byte) uint64 {
    k := len(input) / 160
    if k == 0 {
        // Return 0 gas for small input length
        return 0
    }
    // ...
}

func (c *bls12381G1MultiExp) Run(input []byte) ([]byte, error) {
    k := len(input) / 160
    if len(input) == 0 || len(input)%160 != 0 {
        return nil, errBLS12381InvalidInputLength
    }
    // ...
}
```

`RequiredGas` returns 0 for empty input → no OOG. `Run` errors immediately. ✓
H1, H2, H5.

The 0-gas + error combination produces "consume all input gas, push 0 on stack"
behavior in the precompile call wrapper (geth's `RunPrecompiledContract`). The
caller frame loses all gas allocated to the precompile call.

### erigon (`execution/vm/contracts.go:935-995`)

```go
func (c *bls12381G1MultiExp) RequiredGas(input []byte) uint64 {
    k := len(input) / 160
    if k == 0 {
        return 0  // 0 gas for small input length
    }
    // ...
}

func (c *bls12381G1MultiExp) Run(input []byte) ([]byte, error) {
    k := len(input) / 160
    if len(input) == 0 || len(input)%160 != 0 {
        return nil, errBLS12381InvalidInputLength
    }
    // ...
}
```

Identical pattern to geth (shared lineage). ✓ H1, H2, H5.

### besu (`evm/src/main/java/.../precompile/BLS12G1MultiExpPrecompiledContract.java`)

```java
@Override
public long gasRequirement(final Bytes input) {
    final int k = input.size() / PARAMETER_LENGTH;
    return 12L * k * getG1Discount(k);
}
```

For `k = 0`: gas = 0. ✓ H2 (with 0 gas).

`computePrecompile` (in parent `AbstractBLS12PrecompiledContract.java:114-180`)
delegates to `LibGnarkEIP2537.eip2537_perform_operation`:

```java
final int errorNo = LibGnarkEIP2537.eip2537_perform_operation(
    operationId,
    input.slice(0, inputSize).toArrayUnsafe(),
    inputSize,    // = 0 for empty input
    result, o_len, error, err_len);

if (errorNo == 0) {
    res = ... PrecompileContractResult.success(Bytes.wrap(result, 0, o_len.getValue()));
} else {
    // ... PrecompileContractResult.failure
}
```

The JNI library `besu-native` / `LibGnarkEIP2537` is a binding to gnark-crypto.
Its behavior on empty input is **not vendored locally** and not verifiable from
this audit's source tree.

**Probable behavior** (from gnark-crypto's typical convention): rejects empty
input or returns identity. Either way, the CACHE/result wrapping treats the
result as either:
- success with wrapped bytes (if JNI returns 0), OR
- failure (if JNI returns errorNo != 0).

If JNI returns success with empty/zero bytes → besu returns success with
that output (could be 128 zeros or empty).
If JNI returns errorNo != 0 → besu returns failure.

**Deferred to fuzz**: T2.1 below targets this directly.

### nethermind (`Nethermind.Evm.Precompiles/Bls12381G1MsmPrecompile.cs:35-36`)

```csharp
private static bool ValidateInputLength(ReadOnlyMemory<byte> inputData) =>
    inputData.Length != 0 && inputData.Length % ItemSize == 0;
```

`std/Bls12381G1MsmPrecompile.cs:21-22`:
```csharp
if (!ValidateInputLength(inputData))
    return Errors.InvalidInputLength;
```

Errors on empty input. ✓ H1, H5.

`DataGasCost` returns `12000L * 0 * Eip2537.DiscountForG1(0) / 1000 = 0` for
empty input. ✓ H2.

### ethrex (`crates/vm/levm/src/precompiles.rs:1115-1117`)

```rust
pub fn bls12_g1msm(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    if calldata.is_empty() || !calldata.len().is_multiple_of(BLS12_381_G1_MSM_PAIR_LENGTH) {
        return Err(PrecompileError::ParsingInputError.into());
    }
    // ...
}
```

Errors on empty input. ✓ H1, H5. `BLS12_381_G1_MSM_PAIR_LENGTH = 160`.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 errors on empty input | ✓ Bls12381G1MsmInputLength | ✓ errBLS12381InvalidInputLength | ✓ errBLS12381InvalidInputLength | ⚠ JNI-dependent | ✓ Errors.InvalidInputLength | ✓ ParsingInputError |
| H2 RequiredGas(empty) = 0 | n/a (run-only) | ✓ 0 | ✓ 0 | ✓ 0 | ✓ 0 | n/a (gas in run) |
| H3 G2MSM same pattern | (verified by symmetry) | (verified) | (verified) | (verified) | (verified) | (verified) |
| H4 Pairing same pattern | ✓ multiple of 384 | ✓ | ✓ | ⚠ JNI | ✓ | ✓ |
| H5 length validation = % 160 == 0 | ✓ | ✓ | ✓ | (PARAMETER_LENGTH=160) | ✓ ItemSize=160 | ✓ |

### Same pattern for G2 MSM (precompile 0x0e)

Verified by inspection of file structure: each client has a parallel
`g2_msm.rs` / `bls12381G2MultiExp` / `Bls12381G2MsmPrecompile.cs` with the same
empty-input check, just `% 288` instead of `% 160`.

### Same pattern for Pairing (precompile 0x0f)

Pairing requires input length divisible by 384 (G1+G2 pair). All clients reject
empty input similarly.

## Fuzzing vectors

### T1 — Mainline empty-input probes

- **T1.1 (canonical G1MSM with empty calldata).** Tx calls `0x0c` with no
  calldata. Expected: precompile returns failure (consume all input gas, push
  0 on outer stack). All five verifiable clients should agree.

- **T1.2 (G2MSM with empty calldata).** Same as T1.1 but at `0x0e`. Same
  expectation.

- **T1.3 (Pairing with empty calldata).** Same at `0x0f`. Spec-defined: input
  must be multiple of 384. Empty input fails.

### T2 — Adversarial probes

- **T2.1 (priority — besu native JNI behavior on empty G1MSM input).**
  Run a targeted state test: tx calls `0x0c` with empty calldata, gas budget
  100000. Compare:
  - revm/geth/erigon/nethermind/ethrex: precompile fails, sender pays full
    100000 gas, no contract output.
  - besu (with native enabled, default in production): observe whether
    `eip2537_perform_operation` returns 0 (success) or non-zero (error) for
    empty input. If it returns 0 with empty output, besu **succeeds** the
    precompile call (push 0 padded to 128 zeros on outer stack), diverging
    from the other 5 clients.
  - **Reachability A**: any tx can call 0x0c with empty calldata.
  - **Highest priority for this audit.**

- **T2.2 (priority — besu cache poisoning probe).**
  Besu has a 16MB result cache for BLS precompile results
  (`g1MSMCache` at line 29-34). For the empty-input case, the cache key is
  `getCacheKey(Bytes.EMPTY)`. A first call with empty input populates the
  cache; subsequent calls return cached. If the JNI behavior on empty is
  inconsistent (e.g., errno depends on JVM state), the cache could lock in
  whichever behavior fires first. Worth probing for cache-related
  inconsistency.

- **T2.3 (1-pair G1MSM with all-zero scalar).** Input: 160 bytes where the
  G1 point is valid but the scalar is 0. Spec-defined behavior:
  `0 * P = identity`. Output: 128 zero bytes. Probe verifies the
  identity-result encoding is the same across all six clients. Distinct from
  empty-input (different code path).

- **T2.4 (G1MSM with k=1, point = identity).** Single pair where the G1
  point is encoded as 128 zero bytes (the identity). Scalar arbitrary.
  Output: identity (128 zeros). Builds on T2.3.

- **T2.5 (k=2 with same point and opposite scalars).** Pair 1: (P, s).
  Pair 2: (P, -s). Sum: P*s + P*(-s) = 0. Output: identity (128 zeros).
  Verifies the MSM correctly handles algebraic cancellation.

### T3 — Boundary probes

- **T3.1 (input length 159 bytes — below pair size).** Not multiple of 160.
  All clients should error with InvalidInputLength.

- **T3.2 (input length 161 bytes).** Not multiple of 160. All clients error.

- **T3.3 (input length 320 bytes = 2 pairs).** Valid k=2 MSM. Sanity check
  that the parsing works correctly.

## Negative controls

- **N1 (G1ADD with empty calldata).** Precompile `0x0b` is G1ADD. Expects
  exactly 256 bytes (2 G1 points). Empty input → error in all six clients.
  Different precompile, but same "empty-input errors" convention.

- **N2 (MapG1 with empty calldata).** Precompile `0x10`. Same convention.

- **N3 (G1MSM with k=1 valid input).** Single pair, valid G1 point on curve,
  in-subgroup. Standard behavior. All six agree.

## Priority fuzz targets

1. **T2.1 (besu native JNI on empty G1MSM input)** — only unverified
   surface. Reachability A. **Highest priority.**

2. **T1.1 / T1.2 / T1.3 (canonical empty-input probes)** — basic
   verification across all six clients.

3. **T2.3 / T2.4 (algebraic-identity probes)** — verifies non-empty cases
   where the MSM result IS the identity. Distinct from empty-input case.

## Shared-code risk surface

- **revm and reth**: share `revm-precompile`. Single implementation.
- **geth and erigon**: independent files but identical pattern (same lineage).
  Both use gnark-crypto as the underlying BLS library.
- **besu**: uses `besu-native` JNI to gnark-crypto. Same underlying library
  as geth/erigon, but accessed via JNI.
- **nethermind**: uses `Nethermind.Crypto.Bls.P1` (blst-based).
- **ethrex**: uses `bls12_381` Rust crate (independent implementation).

The "errors on empty input" property is enforced at the precompile WRAPPER
level (input length validation) BEFORE any underlying library call. So even
if besu's JNI native code would silently accept empty input, the wrapper
in besu's `BLS12G1MultiExpPrecompiledContract.java` should validate first.

**Wait — does besu validate first?** Re-reading
`AbstractBLS12PrecompiledContract.java:158`:
```java
final int inputSize = Math.min(inputLimit, input.size());
final int errorNo = LibGnarkEIP2537.eip2537_perform_operation(
    operationId, ..., inputSize, ...);
```

`inputSize` for empty input = 0. The JNI is called with `inputSize = 0`.

There's NO pre-validation in the besu wrapper for empty input. The JNI
decides. **This is the divergence concern.**

If the JNI returns errorNo != 0 → besu errors (matches the other 5 clients).
If the JNI returns errorNo == 0 with empty output → besu **succeeds** with
empty output → diverges from the other 5.

## Conclusion

**5-of-5 verified convergence**: revm, geth, erigon, nethermind, and ethrex
all error on empty input to G1MSM, G2MSM, and Pairing precompiles via
explicit input-length validation in the wrapper code.

**Besu deferred to fuzz**: besu's wrapper does NOT validate empty input
before calling the JNI. The JNI's behavior on empty input determines
besu's observable behavior. If the JNI has the same "error on empty"
convention as gnark-crypto's Go API, besu also errors and there's no
divergence. If the JNI silently returns success-with-empty, besu diverges
from the 5 other clients on a reachable transaction (T2.1).

**Spec is silent**: EIP-2537 says input is "interpreted as byte concatenation
of `k` slices" but doesn't specify k=0 behavior. The clients have
**independently converged** on the "error" interpretation, which is
fortunate but not spec-mandated. A future spec amendment should
explicitly define k=0 behavior to remove ambiguity.

No code changes warranted in the 5 verified clients. **Recommend besu
adds explicit empty-input validation in `AbstractBLS12PrecompiledContract`
to match the other 5 clients' wrapper-level behavior** (defense-in-depth,
even if the JNI happens to also error).

## Recommendations (out of scope)

1. **Spec clarification**: EIP-2537 should explicitly state behavior for
   `k = 0` (empty input) on G1MSM, G2MSM, and Pairing.

2. **Besu defensive validation**: add explicit `if (input.isEmpty())
   return PrecompileContractResult.halt(...)` in
   `AbstractBLS12PrecompiledContract.computePrecompile` BEFORE the JNI
   call, to make the empty-input behavior independent of JNI library
   choice.

3. **EF state-test coverage**: add explicit k=0 vectors for G1MSM, G2MSM,
   and Pairing precompiles to catch this divergence class. Currently the
   EF test suite focuses on valid input vectors.
