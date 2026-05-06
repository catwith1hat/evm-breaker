---
status: source-code-reviewed
impact: unknown
last_update: 2026-05-06
builds_on: []
eips: [EIP-2537]
splits: []
# main_md_summary: BLS12-381 MSM/Pairing on empty input (k=0): 5 clients error explicitly; besu's JNI-deferred behavior unverified pending fuzz
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 94: BLS12-381 MSM with `k == 0` (S6.4)

## Summary

EIP-2537 (Prague, retained at Osaka) introduces three BLS12-381
precompiles whose input is "interpreted as byte concatenation
of `k` slices": G1MSM (`0x0c`, 160 bytes/pair), G2MSM (`0x0e`,
288 bytes/pair), and Pairing (`0x0f`, 384 bytes/pair). For
`k == 0` (empty input) the spec is silent on the expected
behavior. Two natural interpretations exist:

1. **Identity convention** (math-natural): MSM of zero pairs
   = identity element, charge base gas, return 128 zero bytes.
2. **Invalid-input convention** (length-strict): empty input
   is malformed, return error / consume all gas.

S6.4 hypothesis: a client erroring while another returns
identity diverges on a reachable transaction.

**Five of six verifiable clients** (revm, geth, erigon,
nethermind, ethrex) explicitly **error on empty input** via
wrapper-level length validation BEFORE any underlying-library
call. **Besu** delegates directly to a JNI native library
(`LibGnarkEIP2537`) without wrapper-level pre-validation —
its observable behavior on empty input is determined by the
JNI binding. The JNI source is not vendored locally; this
remains the only unverified surface in this audit.

Status `source-code-reviewed` for the five direct-source
clients; `impact: unknown` until besu's JNI is fuzzed (T2.1).
Most likely outcome is `none` (gnark-crypto's Go API errors
on empty input, and besu's JNI is a binding to gnark-crypto),
but the wrapper-level absence of pre-validation in besu makes
this a fuzz-priority class.

Osaka introduces no change to the EIP-2537 precompile
surface.

## Question

For BLS12-381 MSM precompiles with `k == 0` (empty input) at
the Fusaka EL fork target, do all six clients converge on the
same observable behavior — either error-on-empty
(invalid-input convention) or identity-result (math-natural
convention)?

Sub-questions:
- Does any client return identity (128 zero bytes for G1MSM
  or 256 zero bytes for G2MSM) and charge base gas?
- Does any client succeed silently with empty output?
- Do all clients agree on the same gas-charge for k=0
  (either 0 or all-input-gas)?

## Hypotheses

- **H1.** All six clients error on `k == 0` (empty input)
  with an InvalidInputLength-class error.
- **H2.** `RequiredGas(empty_input)` returns 0 in clients
  with separate gas/run paths (geth, erigon, besu,
  nethermind), so the input-length error in `Run` is what
  determines the observable behavior (consume all gas).
- **H3.** The same convention applies to G2MSM (precompile
  `0x0e`, pair length 288).
- **H4.** The same convention applies to Pairing (`0x0f`,
  pair length 384) — empty input rejected.
- **H5.** All six clients use `len % 160 == 0` (G1MSM) /
  `% 288 == 0` (G2MSM) / `% 384 == 0` (Pairing) as the input
  length validation, AND a positive-length precondition.

## Findings

H1, H2, H3, H4, H5 satisfied across **five verifiable
clients** (revm, geth, erigon, nethermind, ethrex). Besu's
wrapper has no pre-validation; the JNI's behavior determines
the observable outcome.

### geth

`go-ethereum/core/vm/contracts.go:970-995`:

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

`RequiredGas` returns 0 for empty input → no OOG. `Run`
errors immediately. ✓ H1, H2, H5.

The 0-gas-charge + Run-time-error combination produces
"consume all input gas, push 0 on stack" behavior in geth's
`RunPrecompiledContract` wrapper. The caller frame loses all
gas allocated to the precompile call.

G2MSM (`bls12381G2MultiExp` at `contracts.go:1075-1094`) and
Pairing (`bls12381Pairing` at `contracts.go:1139-1180`) have
identical structure with `% 288` and `% 384` respectively.
✓ H3, H4.

### besu

`besu/evm/src/main/java/.../precompile/BLS12G1MultiExpPrecompiledContract.java:42-45`:

```java
@Override
public long gasRequirement(final Bytes input) {
    final int k = input.size() / PARAMETER_LENGTH;
    return 12L * k * getG1Discount(k);
}
```

For `k = 0`: `gasRequirement = 12 * 0 * getG1Discount(0) = 0`
(but `getG1Discount(0)` returns `G1_DISCOUNT_TABLE[0] = -1`,
so the expression is `0 * -1 = 0`). ✓ H2.

`computePrecompile` lives in the parent
`AbstractBLS12PrecompiledContract.java:113-190`:

```java
public PrecompileContractResult computePrecompile(
    final Bytes input, @NotNull final MessageFrame messageFrame) {

    PrecompileInputResultTuple res = null;
    Integer cacheKey = null;
    final Bytes cachedInput = input.size() > inputLimit ? input.slice(0, inputLimit) : input;

    if (enableResultCaching) {
        cacheKey = AbstractPrecompiledContract.getCacheKey(input, inputLimit);
        res = getCache().getIfPresent(cacheKey);
        // ... (cache lookup branches)
    }

    final byte[] result = new byte[LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_RESULT_BYTES];
    final byte[] error = new byte[LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_ERROR_BYTES];

    final IntByReference o_len = new IntByReference(LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_RESULT_BYTES);
    final IntByReference err_len = new IntByReference(LibGnarkEIP2537.EIP2537_PREALLOCATE_FOR_ERROR_BYTES);

    final int inputSize = Math.min(inputLimit, input.size());
    final int errorNo = LibGnarkEIP2537.eip2537_perform_operation(
            operationId, input.slice(0, inputSize).toArrayUnsafe(), inputSize,
            result, o_len, error, err_len);

    if (errorNo == 0) {
        res = new PrecompileInputResultTuple(
            enableResultCaching ? cachedInput.copy() : input,
            PrecompileContractResult.success(Bytes.wrap(result, 0, o_len.getValue())));
    } else {
        // ... PrecompileContractResult.halt(null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR))
    }
    // ...
}
```

For empty input: `inputSize = 0`. The JNI is called with
zero-length data. There is **no pre-validation** of input
length in the besu wrapper before the JNI call. Whether
besu errors or succeeds-with-empty depends entirely on the
JNI's behavior — which is not vendored locally.

If `LibGnarkEIP2537.eip2537_perform_operation` returns
errorNo != 0 → besu errors (matches the other 5 clients).
If it returns errorNo == 0 with `o_len = 0` (or any o_len) →
besu **succeeds** with that output and diverges from the
other 5 clients.

Cache concern: `g1MSMCache` keys on
`getCacheKey(input, inputLimit)`. For empty input the key
is constant. A first call populates the cache; subsequent
calls return cached. If JNI behavior on empty has any state
dependency (e.g., warmup, JVM state), the cache could
permanently lock in whichever outcome fires first.

### erigon

`erigon/execution/vm/contracts.go:935-995` — identical
pattern to geth (shared lineage; same gnark-crypto-based
implementation):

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

✓ H1, H2, H5. G2MSM and Pairing follow the same pattern.
✓ H3, H4.

### revm

`revm/crates/precompile/src/bls12_381/g1_msm.rs:30-34`:

```rust
pub fn g1_msm(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    let input_len = input.len();
    if input_len == 0 || !input_len.is_multiple_of(G1_MSM_INPUT_LENGTH) {
        return Err(PrecompileHalt::Bls12381G1MsmInputLength);
    }

    let k = input_len / G1_MSM_INPUT_LENGTH;
    let required_gas = msm_required_gas(k, &DISCOUNT_TABLE_G1_MSM, G1_MSM_BASE_GAS_FEE);
    if required_gas > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }
    // ...
}
```

Explicitly errors on `input_len == 0`. `G1_MSM_INPUT_LENGTH = 160`.
✓ H1, H5.

(`PrecompileHalt::Bls12381G1MsmInputLength` is the current
revm halt-reason name; prior audit referenced
`PrecompileError::Bls12381G1MsmInputLength`. The error
remains a dedicated variant of the precompile-halt enum and
is observable as a halt with no output.)

The combined gas-and-run signature (`g1_msm(input,
gas_limit)`) collapses geth's separate `RequiredGas`/`Run`
paths. For empty input the function returns early with the
halt reason; the precompile dispatch wrapper consumes all
allocated gas. ✓ H2 (effective).

G2MSM (`g2_msm.rs`) and Pairing (`pairing.rs`) follow the
same pattern with `% 288` and `% 384`. ✓ H3, H4.

reth wires this revm via standard reuse pattern; no overrides.

### ethrex

`ethrex/crates/vm/levm/src/precompiles.rs:1109-1117`:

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

Errors on empty input. ✓ H1, H5.
`BLS12_381_G1_MSM_PAIR_LENGTH = 160` at line 31.

G2MSM (`bls12_g2msm` at `precompiles.rs:1246-1254`):
```rust
if calldata.is_empty() || !calldata.len().is_multiple_of(BLS12_381_G2_MSM_PAIR_LENGTH) {
    return Err(PrecompileError::ParsingInputError.into());
}
```
✓ H3.

Pairing (`bls12_pairing_check` at `precompiles.rs:1317-1329`):
```rust
if calldata.is_empty()
    || !calldata
        .len()
        .is_multiple_of(BLS12_381_PAIRING_CHECK_PAIR_LENGTH)
{
    return Err(PrecompileError::ParsingInputError.into());
}
```
✓ H4. `BLS12_381_PAIRING_CHECK_PAIR_LENGTH = 384` at line 33.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm.Precompiles/Bls12381G1MsmPrecompile.cs:25-36`:

```csharp
public long BaseGasCost(IReleaseSpec _) => 0L;

public long DataGasCost(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    int k = inputData.Length / ItemSize;
    return 12000L * k * Eip2537.DiscountForG1(k) / 1000;
}

public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _);

private static bool ValidateInputLength(ReadOnlyMemory<byte> inputData) =>
    inputData.Length != 0 && inputData.Length % ItemSize == 0;
```

`DataGasCost` for empty input: `k = 0`, returns
`12000L * 0 * DiscountForG1(0) / 1000 = 0`. ✓ H2.

`std/Bls12381G1MsmPrecompile.cs:17-27`:

```csharp
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    Metrics.Bls12381G1MsmPrecompile++;

    if (!ValidateInputLength(inputData))
        return Errors.InvalidInputLength;
    // ...
}
```

Errors on empty input via `ValidateInputLength`. ✓ H1, H5.
`ItemSize = 160` at line 15.

G2MSM and Pairing precompiles follow the same pattern in
their respective files.

## Cross-reference table

| Hypothesis                                  | revm                                          | geth                                                | erigon                                              | besu                                          | nethermind                                                | ethrex                                                   |
|---------------------------------------------|------------------------------------------------|-----------------------------------------------------|-----------------------------------------------------|------------------------------------------------|------------------------------------------------------------|----------------------------------------------------------|
| H1: errors on empty input                   | ✓ `PrecompileHalt::Bls12381G1MsmInputLength`  | ✓ `errBLS12381InvalidInputLength`                   | ✓ `errBLS12381InvalidInputLength`                   | ⚠ JNI-dependent (no wrapper validation)        | ✓ `Errors.InvalidInputLength`                              | ✓ `PrecompileError::ParsingInputError`                   |
| H2: gas-cost for empty = 0                  | n/a (single-pass `g1_msm` halts early)        | ✓ `RequiredGas` returns 0                            | ✓ `RequiredGas` returns 0                            | ✓ `gasRequirement = 0`                          | ✓ `DataGasCost = 0`, `BaseGasCost = 0`                      | n/a (gas charged in `Run` after length check)             |
| H3: G2MSM same pattern                      | ✓ `% 288` in `g2_msm.rs`                       | ✓ `% 288` at `contracts.go:1075`                     | ✓ `% 288` parallel to G1                             | ⚠ JNI-dependent                                | ✓ `% 288` in `Bls12381G2MsmPrecompile.cs`                  | ✓ `% 288` at `precompiles.rs:1252`                        |
| H4: Pairing same pattern                    | ✓ `% 384` in `pairing.rs`                      | ✓ `% 384` at `contracts.go:1139`                     | ✓ `% 384` parallel                                   | ⚠ JNI-dependent                                | ✓ `% 384` in `Bls12381PairingPrecompile.cs`                | ✓ `% 384` at `precompiles.rs:1326`                        |
| H5: validation = `% pair_size == 0` and len > 0 | ✓ `is_multiple_of(...)` and `!= 0`         | ✓ `len(input) == 0 \|\| len(input)%160 != 0`        | ✓ same                                              | ⚠ no wrapper check                            | ✓ `inputData.Length != 0 && inputData.Length % ItemSize == 0` | ✓ `is_empty() \|\| !is_multiple_of(160)`                |

## Empirical tests

### T1 — Mainline empty-input probes

- **T1.1 (canonical G1MSM with empty calldata).** Tx calls
  `0x0c` with no calldata. Expected: precompile fails
  (consume all input gas, no output). All five verifiable
  clients should agree.
- **T1.2 (G2MSM with empty calldata).** Same as T1.1 but at
  `0x0e`. Same expectation.
- **T1.3 (Pairing with empty calldata).** Same at `0x0f`.
  Spec-defined: input must be multiple of 384. Empty input
  fails.

### T2 — Adversarial probes (priority for besu fuzz)

- **T2.1 (priority — besu native JNI behavior on empty
  G1MSM input).** Targeted state-test vector: tx calls `0x0c`
  with empty calldata, gas budget 100000. Compare:
  - revm/geth/erigon/nethermind/ethrex: precompile fails,
    sender pays full 100000 gas, no contract output.
  - besu (native enabled, default in production): observe
    whether `eip2537_perform_operation` returns 0 (success)
    or non-zero (error). If it returns 0 with empty output,
    besu **succeeds** the precompile call (push padded
    zeros to the outer stack), diverging from the other 5
    clients on a reachable transaction.
  - Reachability A: any tx can call `0x0c` with empty
    calldata. **Highest priority.**
- **T2.2 (priority — besu cache poisoning probe).** Besu
  result-cache (`g1MSMCache`) keys on `getCacheKey(input,
  inputLimit)`. For empty input the key is constant. First
  call populates cache; subsequent calls return cached.
  If JNI behavior on empty has any non-determinism (warmup,
  JVM state) the cache locks in the first outcome. Probe
  with thousands of empty-input calls under contention.
- **T2.3 (1-pair G1MSM, scalar = 0).** Input: 160 bytes,
  valid G1 point in subgroup, scalar = 0. Spec: `0 * P =
  identity`. Output: 128 zero bytes. Distinct code path
  from empty input (k=1 vs k=0).
- **T2.4 (G1MSM with k=1, point = identity).** Single pair
  where the G1 point is encoded as 128 zero bytes (the
  identity at infinity). Scalar arbitrary. Output: identity
  (128 zeros).
- **T2.5 (k=2 with same point and opposite scalars).**
  Pair 1: (P, s). Pair 2: (P, -s). Sum =
  P*s + P*(-s) = 0 (identity). Verifies correct algebraic
  cancellation; output should be identity (128 zeros).

### T3 — Boundary probes

- **T3.1 (input length 159 bytes — below pair size).** Not
  a multiple of 160. All clients should error with
  InvalidInputLength.
- **T3.2 (input length 161 bytes).** Not multiple of 160.
  All clients error.
- **T3.3 (input length 320 bytes = 2 pairs).** Valid k=2
  MSM. Sanity check that the parsing works correctly.

### N1 — Negative controls

- **N1.1 (G1ADD with empty calldata).** Precompile `0x0b`
  expects exactly 256 bytes. Empty input → error in all six
  clients. Same "empty-input errors" convention.
- **N1.2 (MapG1 with empty calldata).** Precompile `0x10`.
  Same convention.
- **N1.3 (G1MSM with k=1 valid input).** Single pair, valid
  G1 point on curve and in-subgroup, non-zero scalar.
  Standard behavior. All six should agree.

## Conclusion

**Five-of-five direct-source convergence**: revm, geth,
erigon, nethermind, and ethrex all error on empty input to
G1MSM, G2MSM, and Pairing precompiles via explicit
input-length validation in the wrapper code (with the
positive-length precondition `input != 0` AND
`input % pair_size == 0`).

**Besu deferred to fuzz**: besu's `AbstractBLS12PrecompiledContract.computePrecompile`
does NOT validate empty input before calling the JNI. The
JNI's behavior on empty input determines besu's observable
behavior. If the JNI inherits gnark-crypto's typical "error
on empty" Go-API convention, besu also errors and there's no
divergence. If the JNI silently returns
success-with-empty-output, besu diverges from the 5 other
clients on a reachable transaction (T2.1).

**Spec is silent**: EIP-2537 says input is "interpreted as
byte concatenation of `k` slices" but doesn't specify k=0
behavior. The five direct-source clients have
**independently converged** on the "error" interpretation,
which is fortunate but not spec-mandated. A future spec
amendment should explicitly define k=0 behavior for the
three MSM/pairing precompiles to remove ambiguity.

**Osaka introduces no change** to the EIP-2537 surface, so
the recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: source
status is `source-code-reviewed` for the five
direct-source clients; impact remains `unknown` until
T2.1 fuzzes besu's JNI behavior.

Recommendations for follow-up (out of scope):

1. **Spec clarification**: EIP-2537 should explicitly state
   behavior for `k = 0` (empty input) on G1MSM, G2MSM, and
   Pairing.
2. **Besu defensive validation**: add explicit `if
   (input.isEmpty())` short-circuit in
   `AbstractBLS12PrecompiledContract.computePrecompile`
   BEFORE the JNI call, to make empty-input behavior
   independent of JNI library choice. Defense-in-depth even
   if the JNI happens to also error.
3. **EF state-test coverage**: add explicit k=0 vectors for
   G1MSM, G2MSM, and Pairing precompiles to catch this
   divergence class. Currently the EF test suite focuses on
   valid-input vectors.
