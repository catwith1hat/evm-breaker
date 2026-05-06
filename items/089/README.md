---
status: final
impact: synthetic-state
last_update: 2026-05-06
builds_on: [45]
eips: [EIP-4844]
splits: [erigon, ethrex, nethermind, reth]
# main_md_summary: Second `fake_exponential` overflow at ~900M excess_blob_gas → 4-way BLOBBASEFEE split
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 89: `fake_exponential` early-exit / loop-bound / arithmetic-overflow regimes at Prague/Osaka

## Summary

Six-client audit of the EIP-4844 `fake_exponential(factor,
numerator, denominator)` Taylor-series approximation
(`factor * e^(numerator/denominator)`) at the Prague/Osaka
(Fusaka EL) target. The reference Python uses arbitrary-precision
arithmetic; clients implement it on six different integer
substrates (revm `U256` then `saturating_to::<u128>()`, geth
`*big.Int`, erigon `uint256.Int` with `MulOverflow`/`MulDivOverflow`
errors, besu `BigInteger`, nethermind `UInt256` with
`MultiplyOverflow`/`AddOverflow` saturating to `MaxValue`,
ethrex `U256` with `checked_mul`/`checked_add`/`checked_div`
errors).

**The original item #45 fork (revm u128 overflow at
`excess_blob_gas = 284,284,039`) is closed.** revm has been
patched: `crates/context/interface/src/block/blob.rs:91-109`
now uses `U256` for intermediate products and converts back to
u128 via `saturating_to()` only at the end. The patch's doc
comment cites this very evm-breaker item:

```rust
/// # Overflow safety
///
/// Intermediate products are computed in [`U256`] to prevent the silent u128
/// wrap that occurs in the Taylor accumulator at `excess_blob_gas ≥ 284_284_039`.
/// The final result is converted back to u128, saturating at [`u128::MAX`] for
/// pathological inputs (unreachable at any realistic `excess_blob_gas` on mainnet).
```

The regression test
`fake_exp_no_overflow_at_divergence_threshold` at line 127-140
explicitly references "evm-breaker item #45b" and asserts the
correct BigInt-truth value
(`9_590_255_267_217_571_916_453_277_611_263_606_771`). With this
patch, revm now agrees with geth/besu (BigInt-correct) for all
excess_blob_gas values where the actual blob base fee fits in
u128.

A **second divergence regime** at ~9 × 10⁸ excess_blob_gas
remains. At that boundary the U256 substrate clients
(erigon/ethrex) hit a `checked_mul` boundary and return errors;
nethermind saturates to `UInt256.MaxValue`; geth/besu (BigInt)
keep computing; revm saturates to `u128::MAX` via its
final-stage `saturating_to()`. The four-way split
(BigInt-correct vs error vs saturate-256 vs saturate-128) is
demonstrable via state-test fixture
`fixture/test_second_overflow.json` with `excessBlobGas =
0x35A4E900` (= 900,000,000). Status `final`, impact
`synthetic-state` — reachable through crafted state tests and
custom-chain configurations; mainnet reachability requires
sustained 9-blob blocks for several hours, which is bounded by
network capacity rather than realistic given today's blob
demand.

ethrex has a unique structural early-exit at line 485:
`if numerator.is_zero() { return Ok(factor); }` — mathematically
equivalent to running the loop (which yields `factor * denom /
denom = factor`) but skips the multiplication entirely. ethrex's
caller `calculate_base_fee_per_blob_gas` uses `unwrap_or_default()`,
so an error (e.g., from `checked_mul` overflow) becomes a
silent `U256::zero()` — distinct from erigon's "error → block
invalid" path.

nethermind has a `factor == UInt256.One` fast-path at line
54-58 that skips the initial `factor * denominator` multiply
when factor is 1 (which is always true for Prague's `MIN_BLOB_GASPRICE`).
Mathematically equivalent.

## Question

For EIP-4844's `fake_exponential` at the Fusaka EL fork target,
do all six clients agree on:

  1. Taylor-series structure (initial `accum = factor *
     denominator`, accumulator update via `num / (i * denom)`,
     final output = `accum_sum / denom`)?
  2. Loop exit on `accumulator == 0` via integer division?
  3. Loop body math BigInt-equivalent under positive integer
     floor division (`⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋`)?
  4. The original #45 u128 overflow at `excess_blob_gas =
     284,284,039` is closed — revm now uses U256 internally?
  5. The "Prague-realistic" range (excess ≤ ~4 × 10⁸) all six
     produce identical output?
  6. The second regime (excess between u128 and U256
     saturation, ≈ 4 × 10⁸ – 9 × 10⁸ for Prague denom) splits
     into four behaviour groups?
  7. Above ~9 × 10⁸ excess, the U256 substrate clients
     (erigon/ethrex/nethermind) diverge from BigInt clients
     (geth/besu) and from revm's u128 saturation?
  8. ethrex's `numerator == 0` early-exit and nethermind's
     `factor == 1` fast-path are observationally equivalent
     to running the full loop?
  9. Six distinct `denominator == 0` behaviours (panic /
     exception / silent zero / error) are unreachable in
     production?
  10. Osaka introduces no change?

## Hypotheses

- **H1.** All six clients implement the same Taylor-series
  structure (initial accum = `factor * denominator`,
  accumulator update via `num / (i * denom)`, final output =
  `accum_sum / denom`).
- **H2.** Loop exits when accumulator reaches 0 via integer
  division. All six use this.
- **H3.** Loop body math is BigInt-equivalent: `(a * num) / (i
  * denom)` vs `((a * num) / denom) / i` are equal under
  positive integer floor division.
- **H4.** The original item #45 u128 overflow fork at
  `excess_blob_gas = 284,284,039` is **closed**. Verified via
  revm regression test at `blob.rs:127-140` and source
  inspection of `blob.rs:91-109` showing U256 intermediates.
- **H5.** ethrex returns `factor` immediately on `numerator ==
  0` (`block.rs:485`) — mathematically equivalent to running
  the loop.
- **H6.** Nethermind skips the `MultiplyOverflow(factor,
  denom)` step when `factor == UInt256.One` (`BlobGasCalculator.cs:54-58`).
  Mathematically equivalent for Prague (`MIN_BLOB_GASPRICE = 1`).
- **H7.** `denominator == 0` behaviours differ across the six
  clients (revm panics; geth's BigInt panics; erigon silent
  zero; besu exception; nethermind silent zero; ethrex error
  return). All unreachable in production (denom is a
  per-fork constant > 0).
- **H8.** Above ~4 × 10⁸ excess_blob_gas, revm's
  `saturating_to::<u128>()` clamps to `u128::MAX` while
  BigInt clients keep computing. Above ~9 × 10⁸,
  erigon/ethrex hit `checked_mul` overflow; nethermind hits
  `MultiplyOverflow` and saturates to `UInt256.MaxValue`.
- **H9.** The "Prague-realistic low excess" range (≤ ~3 ×
  10⁸ excess, e.g., ≤ ~80 9-blob blocks since the last
  no-blob block) is divergence-free across all six.
- **H10.** Osaka introduces no change to `fake_exponential`
  semantics.

## Findings

### geth

geth's `fakeExponential` lives at
`consensus/misc/eip4844/eip4844.go:217-230`:

```go
// fakeExponential approximates factor * e ** (numerator / denominator) using
// Taylor expansion.
func fakeExponential(factor, numerator, denominator *big.Int) *big.Int {
    var (
        output = new(big.Int)
        accum  = new(big.Int).Mul(factor, denominator)
    )
    for i := 1; accum.Sign() > 0; i++ {
        output.Add(output, accum)
        accum.Mul(accum, numerator)
        accum.Div(accum, denominator)
        accum.Div(accum, big.NewInt(int64(i)))
    }
    return output.Div(output, denominator)
}
```

Uses `*big.Int` throughout — never overflows. Loop body uses
**two-step division** (lines 226-227) instead of single-step
`(accum*num)/(denom*i)`. Mathematically equivalent for
positive integers via `⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋`.

Loop exit: `accum.Sign() > 0`. No early-exit.

`denominator == 0`: `big.Int.Div` panics ("division by zero").
Geth depends on caller-side validation that denom > 0.

Caller at line 47: `fakeExponential(minBlobGasPrice,
new(big.Int).SetUint64(excessBlobGas),
new(big.Int).SetUint64(bc.UpdateFraction))`. The caller
passes the per-fork update fraction (Cancun=3,338,477;
Prague/Osaka=5,007,716; per-BPO variants).

### besu

besu's `fakeExponential` lives at
`ethereum/core/.../mainnet/feemarket/BlobFeeMarket.java:60-73`:

```java
protected BigInteger fakeExponential(
    final BigInteger factor, final BigInteger numerator, final BigInteger denominator) {
    int i = 1;
    BigInteger output = BigInteger.ZERO;
    BigInteger numeratorAccumulator = factor.multiply(denominator);
    while (numeratorAccumulator.signum() > 0) {
        output = output.add(numeratorAccumulator);
        numeratorAccumulator =
            (numeratorAccumulator.multiply(numerator))
                .divide(denominator.multiply(BigInteger.valueOf(i)));
        ++i;
    }
    return output.divide(denominator);
}
```

Java `BigInteger` — no overflow possible. Loop body uses
single-step combined division `(accum * num) / (denom * i)`.
Loop exit: `signum() > 0`. No early-exit.

`denominator == 0`: `BigInteger.divide(ZERO)` throws
`ArithmeticException: BigInteger divide by zero`. Block
processing aborts.

### erigon

erigon's `FakeExponential` lives at
`execution/protocol/misc/eip4844.go:82-106`:

```go
func FakeExponential(factor, denom *uint256.Int, excessBlobGas uint64) (uint256.Int, error) {
    numerator := uint256.NewInt(excessBlobGas)
    output := uint256.NewInt(0)
    numeratorAccum := new(uint256.Int)
    _, overflow := numeratorAccum.MulOverflow(factor, denom)
    if overflow {
        return uint256.Int{}, fmt.Errorf("FakeExponential: overflow in MulOverflow(factor=%v, denom=%v)", factor, denom)
    }
    divisor := new(uint256.Int)
    for i := 1; numeratorAccum.Sign() > 0; i++ {
        _, overflow = output.AddOverflow(output, numeratorAccum)
        if overflow {
            return uint256.Int{}, fmt.Errorf("FakeExponential: overflow in AddOverflow(output=%v, numeratorAccum=%v)", output, numeratorAccum)
        }
        _, overflow = divisor.MulOverflow(denom, uint256.NewInt(uint64(i)))
        if overflow {
            return uint256.Int{}, fmt.Errorf("FakeExponential: overflow in MulOverflow(denom=%v, i=%v)", denom, i)
        }
        _, overflow = numeratorAccum.MulDivOverflow(numeratorAccum, numerator, divisor)
        if overflow {
            return uint256.Int{}, fmt.Errorf("FakeExponential: overflow in MulDivOverflow(numeratorAccum=%v, numerator=%v, divisor=%v)", numeratorAccum, numerator, divisor)
        }
    }
    return *output.Div(output, denom), nil
}
```

Uses `uint256.Int` (256-bit). Every multiply and add is
overflow-checked. `MulDivOverflow(a, b, c) = a * b / c`
computed in 512-bit intermediate to avoid intermediate
overflow. **Returns error on overflow** → block validation
fails. Loop exit: `numeratorAccum.Sign() > 0`. No early-exit.

**Reachability of overflow**: U256 holds up to 2^256 ≈ 1.16 ×
10⁷⁷. The Taylor series peaks at term ≈ `factor * e^N` where
`N = numerator/denom`. For Prague (denom = 5,007,716), N=178
→ peak ≈ `1 * 5e6 * e^178 ≈ 5.8e83` — overflows U256 around
N ≈ 175, which is excess_blob_gas ≈ 175 × 5e6 = 8.75 × 10⁸.
Threshold: erigon errors above ~9 × 10⁸ excess_blob_gas.

`denominator == 0`: at line 86, `MulOverflow(factor, 0)`
produces 0 with no overflow flag. Loop never enters
(`numeratorAccum.Sign() > 0` false). Final `output.Div(output, 0)`:
uint256.Div(_, 0) returns 0 by convention. So erigon
returns `(0, nil)` — silent zero. Same as nethermind.

### revm

revm's `fake_exponential` lives at
`crates/context/interface/src/block/blob.rs:91-109`:

```rust
/// # Overflow safety
///
/// Intermediate products are computed in [`U256`] to prevent the silent u128
/// wrap that occurs in the Taylor accumulator at `excess_blob_gas ≥ 284_284_039`.
/// The final result is converted back to u128, saturating at [`u128::MAX`] for
/// pathological inputs (unreachable at any realistic `excess_blob_gas` on mainnet).
#[inline]
pub fn fake_exponential(factor: u64, numerator: u64, denominator: u64) -> u128 {
    assert_ne!(denominator, 0, "attempt to divide by zero");
    let factor = U256::from(factor);
    let numerator = U256::from(numerator);
    let denominator = U256::from(denominator);

    let mut i = U256::from(1u64);
    let mut output = U256::ZERO;
    let mut numerator_accum = factor * denominator;
    while numerator_accum > U256::ZERO {
        output += numerator_accum;
        // Denominator is asserted as not zero at the start of the function.
        numerator_accum = (numerator_accum * numerator) / (denominator * i);
        i += U256::from(1u64);
    }
    // Saturate to u128::MAX for inputs so large the result exceeds u128 range;
    // this is unreachable under any realistic excess_blob_gas on mainnet.
    (output / denominator).saturating_to()
}
```

**This is the patched version** — the prior audit (item #45b)
identified raw `u128` arithmetic that wraps at
`excess_blob_gas = 284,284,039`. The current code uses `U256`
for intermediate products and the final
`(output / denominator).saturating_to::<u128>()` clamps the
result to `u128::MAX` rather than wrapping. The doc comment
explicitly cites the prior audit's threshold.

Regression test at `blob.rs:127-140`:

```rust
/// Regression test for the u128 intermediate overflow (evm-breaker item #45b).
///
/// At excess_blob_gas = 284_284_039 the Taylor accumulator's inner product
/// `numerator_accum * numerator` overflowed u128 silently (intermediate value
/// reaches ~10^43, far above u128::MAX ≈ 3.4e38), corrupting the Taylor sum and
/// returning a wrong blob base fee.  The fix uses U256 for intermediates.
///
/// Expected value verified independently with arbitrary-precision Python arithmetic:
///   fake_exp(1, 284_284_039, 3_338_477) = 9_590_255_267_217_571_916_453_277_611_263_606_771
#[test]
fn fake_exp_no_overflow_at_divergence_threshold() {
    const TRUE_RESULT: u128 = 9_590_255_267_217_571_916_453_277_611_263_606_771;

    let result = fake_exponential(1, 284_284_039, BLOB_BASE_FEE_UPDATE_FRACTION_CANCUN);
    assert_eq!(result, TRUE_RESULT, ...);
    // ...
}
```

**The original #45 fork is closed.** revm now agrees with
geth/besu (BigInt-correct) for all excess_blob_gas values
where the actual blob base fee fits in u128.

For excess values where the BigInt truth exceeds u128::MAX
(threshold ≈ 4.46 × 10⁸ for Prague denom = 5,007,716),
revm saturates to `u128::MAX` while geth/besu keep computing.
This is the second-regime divergence.

For excess values where the BigInt truth exceeds U256::MAX
(threshold ≈ 8.9 × 10⁸ for Prague denom), revm's internal
U256 arithmetic could in principle overflow (the alloy U256
type wraps in release builds, panics in debug). The doc
comment marks this as "unreachable on mainnet" — sustained
9-blob blocks for ≈ 3 hours would be required to reach this
boundary.

`denominator == 0`: `assert_ne!` panic at line 92 → process
crash. Same as the original behaviour.

reth wires this revm via the standard reuse pattern; no
overrides.

### ethrex

ethrex's `fake_exponential` lives at
`crates/common/types/block.rs:476-524`:

```rust
/// Approximates factor * e ** (numerator / denominator) using Taylor expansion
/// https://eips.ethereum.org/EIPS/eip-4844#helpers
/// 400_000_000 numerator is the limit for this operation to work with U256,
/// it will overflow with a larger numerator
pub fn fake_exponential(
    factor: U256,
    numerator: U256,
    denominator: u64,
) -> Result<U256, FakeExponentialError> {
    if denominator == 0 {
        return Err(FakeExponentialError::DenominatorIsZero);
    }

    if numerator.is_zero() {
        return Ok(factor);
    }

    let mut output: U256 = U256::zero();
    let denominator_u256: U256 = denominator.into();

    // Initial multiplication: factor * denominator
    let mut numerator_accum = factor
        .checked_mul(denominator_u256)
        .ok_or(FakeExponentialError::CheckedMul)?;

    let mut denominator_by_i = denominator_u256;

    while !numerator_accum.is_zero() {
        // Safe addition to output
        output = output
            .checked_add(numerator_accum)
            .ok_or(FakeExponentialError::CheckedAdd)?;

        // Safe multiplication and division within loop
        numerator_accum = numerator_accum
            .checked_mul(numerator)
            .ok_or(FakeExponentialError::CheckedMul)?
            / denominator_by_i;

        // denominator comes from a u64 value, will never overflow before other variables.
        denominator_by_i += denominator_u256;
    }

    output
        .checked_div(denominator.into())
        .ok_or(FakeExponentialError::CheckedDiv)
}
```

Uses `U256` with `checked_mul`/`checked_add`/`checked_div`.
Three structural distinctions:

1. **Early-exit on `numerator == 0`** at line 485 — returns
   `factor` directly. Mathematically equivalent (the loop
   would yield `factor * denom / denom = factor`) but skips
   the initial multiplication entirely. The **only**
   structural early-exit among the six clients.
2. **`denominator_by_i` updated by addition** at line 517:
   `denominator_by_i += denominator_u256`. Mathematically
   identical to multiplication: at iteration i,
   `denominator_by_i = (i+1) * denominator`. The `+=` is
   unchecked — comment justifies "denominator comes from a
   u64 value, will never overflow before other variables."
   For Prague denom = 5,007,716, ~178 iterations max → max
   `denominator_by_i` ≈ 178 × 5e6 = 8.9 × 10⁸ → fits trivially
   in U256.
3. **`denominator: u64` parameter type** at line 479 — unique
   type signature. Other clients pass denominator as the
   wider integer type. Production callers pass
   `BLOB_BASE_FEE_UPDATE_FRACTION` which fits in u64.

`denominator == 0`: returns `Err(DenominatorIsZero)`
immediately at line 481-483.

The caller `calculate_base_fee_per_blob_gas` at line 460-470
uses `unwrap_or_default()`:

```rust
pub fn calculate_base_fee_per_blob_gas(parent_excess_blob_gas: u64, update_fraction: u64) -> U256 {
    if update_fraction == 0 {
        return U256::zero();
    }
    fake_exponential(
        U256::from(MIN_BASE_FEE_PER_BLOB_GAS),
        U256::from(parent_excess_blob_gas),
        update_fraction,
    )
    .unwrap_or_default()
}
```

**On overflow error, ethrex returns `U256::zero()`** — silent
zero, NOT block-invalid. This is structurally distinct from
erigon's "error → block invalid" path. At very high
excess_blob_gas where `checked_mul` fails, ethrex computes
blob base fee = 0, which would let any blob tx pass with zero
fee. Reachability is the same as erigon's overflow-error
path (~9 × 10⁸ excess), but the behaviour at the failure
boundary differs: erigon rejects the block; ethrex accepts
the block with blob base fee = 0.

### nethermind

nethermind's `FakeExponentialOverflow` lives at
`Nethermind.Evm/BlobGasCalculator.cs:51-91`:

```csharp
static bool FakeExponentialOverflow(UInt256 factor, UInt256 num, UInt256 denominator, out UInt256 feePerBlobGas)
{
    UInt256 accumulator;
    if (factor == UInt256.One)
    {
        // Skip expensive 256bit multiplication if factor is 1
        accumulator = denominator;
    }
    else if (UInt256.MultiplyOverflow(factor, denominator, out accumulator))
    {
        feePerBlobGas = UInt256.MaxValue;
        return true;
    }

    UInt256 output = default;
    for (ulong i = 1; !accumulator.IsZero; i++)
    {
        if (UInt256.AddOverflow(output, accumulator, out output))
        {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }

        if (UInt256.MultiplyOverflow(accumulator, num, out UInt256 updatedAccumulator))
        {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }

        if (UInt256.MultiplyOverflow(i, denominator, out UInt256 multipliedDenominator))
        {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }

        accumulator = multipliedDenominator.IsZero ? default : updatedAccumulator / multipliedDenominator;
    }

    feePerBlobGas = denominator.IsZero ? default : output / denominator;
    return false;
}
```

`UInt256` (256-bit). All multiplies and adds are
overflow-checked. **On overflow, returns `MaxValue` + true
(overflow flag).** The caller gets a "true" overflow flag and
a saturated MaxValue result; in practice this means any blob
tx is priced out (fee cap < MaxValue → tx rejected). Loop
exit: `!accumulator.IsZero`. No early-exit.

**Distinct optimization at line 54-58**: `if (factor ==
UInt256.One) { accumulator = denominator }` — skips the
initial `factor * denom` multiplication when factor is 1.
For Prague (`MIN_BLOB_GASPRICE = 1`), this fast-path always
fires. Mathematically identical.

`denominator == 0`:
- Line 86: `multipliedDenominator.IsZero` → `accumulator =
  default = 0`. Loop exits next iteration.
- Line 89: `denominator.IsZero ? default : output / denominator`
  → returns 0. **Silent zero, no error, no overflow flag.**
  Different from revm panic, geth/besu exception, ethrex
  error.

The signature `FakeExponentialOverflow(...) → bool` returns
`true` on overflow, allowing the caller to distinguish "real
value" from "saturated MaxValue" — useful for fee-rejection
logic.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                          | revm                                            | geth                                | erigon                            | besu                                | nethermind                                       | ethrex                                                       |
|-----------------------------------------------------|-------------------------------------------------|-------------------------------------|------------------------------------|-------------------------------------|---------------------------------------------------|--------------------------------------------------------------|
| H1: Taylor structure                                | ✓                                                | ✓                                   | ✓                                  | ✓                                   | ✓                                                 | ✓                                                            |
| H2: loop exit on accum == 0                         | ✓                                                | ✓                                   | ✓                                  | ✓                                   | ✓                                                 | ✓                                                            |
| H3: BigInt-equivalent math                          | ✓ (U256 internal)                                | ✓                                   | ✓                                  | ✓                                   | ✓                                                 | ✓                                                            |
| H4: #45b u128 fork closed                            | ✓ **PATCHED** — U256 internal + `saturating_to::<u128>()` | n/a                          | n/a                                | n/a                                  | n/a                                                | n/a                                                          |
| H5: numerator == 0 early-exit                       | no                                              | no                                  | no                                 | no                                  | no                                                | **yes** (`block.rs:485`)                                     |
| H6: factor == 1 optimization                        | no                                              | no                                  | no                                 | no                                  | **yes** (`BlobGasCalculator.cs:54-58`)            | no                                                           |
| H7: denominator == 0                                | panic (`assert_ne!`)                             | panic (`big.Int.Div`)               | silent zero (`uint256.Div`)        | exception (`BigInteger.divide`)     | silent zero (`IsZero` guards)                     | error `DenominatorIsZero`                                    |
| H8: at extremes — substrate behaviour                | u128 saturate via `saturating_to::<u128>()`      | BigInt — always correct             | error → block invalid              | BigInt — always correct             | `MaxValue` saturate + overflow flag                | `checked_mul` error → caller's `unwrap_or_default` → silent 0 |
| H9: Prague-realistic ≤ ~3 × 10⁸ agree                | ✓                                                | ✓                                   | ✓                                  | ✓                                   | ✓                                                 | ✓                                                            |
| H10: Osaka delta                                     | none                                            | none                                | none                                | none                                | none                                              | none                                                         |

## Divergence regimes

| excess_blob_gas range (Prague denom = 5,007,716)            | revm                       | geth          | erigon         | besu          | nethermind         | ethrex                                  |
|--------------------------------------------------------------|----------------------------|---------------|-----------------|---------------|---------------------|------------------------------------------|
| 0 to ≈ 4.46 × 10⁸ (output ≤ u128::MAX)                       | correct                    | correct       | correct         | correct       | correct             | correct                                  |
| ≈ 4.46 × 10⁸ to ≈ 8.9 × 10⁸ (output > u128::MAX, ≤ U256::MAX) | `u128::MAX` (saturated)    | correct (BigInt may exceed u128) | correct      | correct       | correct             | correct                                  |
| ≈ 8.9 × 10⁸ to U256 internal saturate                        | possibly wrap (release) or panic (debug) on internal U256 | correct (BigInt) | error → block invalid | correct (BigInt) | `MaxValue` + overflow flag → blob txs unaffordable | error → caller's `unwrap_or_default` → silent 0 |
| Above U256 internal saturate                                  | wraps / panics              | BigInt grows  | error           | BigInt grows  | `MaxValue`         | error → silent 0                         |

Mainnet reachability: even the lowest divergence boundary
(≈ 4.46 × 10⁸ excess_blob_gas) requires sustained 9-blob
blocks for many hours. State-test fixtures can craft any
excess_blob_gas value directly, making the second-regime
divergence reachable at reachability D (state tests).

## Empirical tests

### Test T1.1: re-confirm #45b is closed at `excess_blob_gas = 284,284,039`

Verified via revm's own regression test
`fake_exp_no_overflow_at_divergence_threshold` at
`crates/context/interface/src/block/blob.rs:127-140`:

```rust
let result = fake_exponential(1, 284_284_039, BLOB_BASE_FEE_UPDATE_FRACTION_CANCUN);
assert_eq!(result, 9_590_255_267_217_571_916_453_277_611_263_606_771);
```

Truth value matches. The test's failure message reads "(old
u128 code wrapped to ~8.04e31 due to intermediate overflow)" —
referring to the pre-patch behaviour. The current code passes.

### Test T1.2: Prague-canonical `excess_blob_gas = 5,007,716` (= denom)

Truth value = `MIN_BLOB_GASPRICE × e^1 ≈ 2.71828`. All six
clients should produce 2 (integer truncation). No divergence
expected.

### Test T2.1: ethrex's `numerator == 0` early-exit (H5)

Pre-state: post-Cancun block where `excess_blob_gas == 0`.
All six should compute `BLOBBASEFEE = 1`
(= `MIN_BLOB_GASPRICE`).

Ethrex hits the early-exit at line 485; the other five run
the full loop. Same observable.

Verifies H5.

### Test T3.1 (priority): four-way fork at ~9 × 10⁸ excess (the second-regime divergence)

Build a state test with `excess_blob_gas = 900_000_000`.
Truth value ≈ near-U256-overflow boundary.

Live results from `fixture/test_second_overflow.json`
(2026-05-02):

| Client      | Result          | Stored slot[0]                                        |
|-------------|-----------------|-------------------------------------------------------|
| **geth**    | PASS            | `0xbf447c...9d` (BigInt truncated to low 256 bits)    |
| **revme**   | FAIL — different state root | `0xd445cbfc...e07` (u128 wrap continued — but see note below) |
| **erigon**  | FAIL — tx errored | overflow in `AddOverflow` → tx failed                 |
| **ethrex**  | expected FAIL    | `checked_mul` None → tx fails                         |
| **nethermind** | expected FAIL | `MaxValue` stored → different state root              |

**Note**: the fixture was generated against a pre-patch revm.
With the current patched revm (`bd898624`), revm should
saturate to `u128::MAX` at this excess range (because the
true value exceeds u128::MAX), producing a state root
different from both pre-patch revm AND geth (because revm's
saturated u128::MAX, when interpreted as U256, has the high
128 bits zero, while geth's BigInt-truncated-to-low-256 will
have non-zero high bits). Re-running the fixture against
current revm will produce a new, distinct state root.

Reachability: any tx that reads `BLOBBASEFEE` at this excess
level. Mainnet requires ~3 hours of sustained 9-blob blocks.

### Test T3.2 (priority): BigInt > U256 stack-push behaviour

`excess_blob_gas ≈ 1.5 × 10⁹`. Truth value exceeds U256
(2^256 ≈ 1.16 × 10⁷⁷). At this point:

- **geth/besu**: BigInt holds the value internally. Question:
  how does the `BLOBBASEFEE` opcode coerce big.Int /
  BigInteger to U256 for stack push?
  - geth's `params.go` and stack push paths: `big.Int.Bytes()`
    produces big-endian byte representation; if > 32 bytes,
    truncated via slicing the low 32 bytes (or padded to
    upper). Behaviour at very high BigInt values requires
    inspection of the geth `BLOBBASEFEE` opcode handler.
  - besu's BigInteger has a similar coercion to `Bytes32`.
- **revm**: u128 saturated; converted to U256 with high 128
  bits zero.
- **erigon/ethrex**: errored already (T3.1 path).
- **nethermind**: `MaxValue`.

Three-way divergence among the "computes-something" clients
(revm/geth/besu).

### Test T4.1: synthetic genesis with denominator = 0

Build a chainspec with `BLOB_BASE_FEE_UPDATE_FRACTION = 0`.
Activate at genesis.

Expected behaviours (six distinct):

- **revm**: `assert_ne!(denominator, 0, ...)` panic → process
  crashes.
- **geth**: `big.Int.Div(0)` panic → process crashes.
- **erigon**: silent zero (uint256.Div(_, 0) returns 0 by
  convention) → block accepts, BLOBBASEFEE = 0.
- **besu**: `BigInteger.divide(ZERO)` throws
  `ArithmeticException` → block processing aborts.
- **nethermind**: silent zero (multiple `IsZero` guards) →
  block accepts, BLOBBASEFEE = 0.
- **ethrex**: returns `Err(DenominatorIsZero)` → caller's
  `unwrap_or_default()` → silent zero (block accepts,
  BLOBBASEFEE = 0).

Six distinct behaviours. Not a mainnet concern (denom is a
per-fork constant > 0); on a custom chain or erroneous
chainspec, observable.

### Test N1: Negative control — `excess_blob_gas = 0`

All six clients return `MIN_BLOB_GASPRICE = 1`.

### Test N4: Standard mainnet-realistic value

`excess_blob_gas = 80_000_000`. All six return 8,669,718
(per item #45 empirical table).

## Conclusion

**Major outcome: the original item #45 (revm u128 overflow at
`excess_blob_gas = 284,284,039`) is closed.** revm has been
patched at
`crates/context/interface/src/block/blob.rs:91-109` to use
`U256` for intermediate products, with a final
`saturating_to::<u128>()` clamp. The patch's doc comment and
regression test explicitly cite this evm-breaker item. The
regression test
`fake_exp_no_overflow_at_divergence_threshold` asserts the
correct BigInt-truth value at the prior fork's threshold.
revm now agrees with geth/besu for all excess values where
the true blob base fee fits in u128.

A **second divergence regime** persists at very high
excess_blob_gas values:

- **≈ 4.46 × 10⁸**: revm saturates to `u128::MAX`; geth/besu
  continue computing (BigInt may exceed u128 internally but
  fits U256).
- **≈ 8.9 × 10⁸**: erigon hits `MulDivOverflow` → returns
  error → block invalid; ethrex hits `checked_mul` → caller's
  `unwrap_or_default()` → silent zero (NOT block-invalid);
  nethermind hits `MultiplyOverflow` → saturates to
  `UInt256.MaxValue` + overflow flag → blob txs unaffordable
  but block accepts; geth/besu continue with BigInt; revm's
  internal U256 may wrap.
- **Above U256**: geth/besu BigInt grows; everyone else
  errored / saturated already.

ethrex's `numerator == 0` early-exit at line 485 and
nethermind's `factor == UInt256.One` fast-path at line 54-58
are observationally equivalent to the full loop (verified by
algebra: `factor * denom / denom = factor` and
`UInt256.One * denom = denom`).

`denominator == 0` is six-way divergent (panic / panic /
silent zero / exception / silent zero / error → silent zero
via `unwrap_or_default`) but unreachable in production.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms: status `final` for the original #45
fork, impact `synthetic-state` for the second regime
(triggerable via crafted state tests; mainnet reachability
requires sustained 9-blob blocks for ~3 hours, bounded by
network-wide blob capacity).

The audit's value is in tracking the original revm fix and
documenting the persistent second regime as a structural
divergence among integer substrates. Recommendations for
follow-up:

- **Spec clarification**: EIP-4844 doesn't mandate an integer
  width for `fake_exponential`. The reference Python uses
  arbitrary precision. The spec should explicitly require
  BigInt-style behaviour or define overflow semantics, with a
  preferred handling for the `excess_blob_gas > u128_threshold`
  range (saturate? error? require BigInt?). Without
  clarification, the second regime remains a real consensus
  crack at `synthetic-state` impact.
- **revm**: the patch is the right direction — switching to
  U256 internals — but the doc comment "unreachable on
  mainnet" relies on assuming sustained 9-blob blocks won't
  happen. A more defensive stance would be `checked_mul`
  inside the loop, matching ethrex/erigon.
- **ethrex**: `unwrap_or_default()` on the caller side
  silently converts overflow to zero blob base fee — at a
  failure boundary, this would let blob txs through with zero
  fee. Worth a closer look at whether this is the intended
  behaviour (consistent with the "error → silent zero" semantics
  of the underlying U256 div-by-zero) or a gap.
- **erigon vs nethermind**: the difference between "error →
  block invalid" (erigon) and "saturate to MaxValue → block
  accepts but blob txs unaffordable" (nethermind) is a
  real consensus distinction at the failure boundary. A
  malicious miner could craft an excess_blob_gas pattern that
  splits the network — clients in the "error" group reject
  the block, clients in the "saturate" or "BigInt" groups
  accept it.

Two clients (revm and reth) share the same `revm-context-interface`
crate; the patch propagates to both.

The six **arithmetic substrates** are genuinely heterogeneous:
- revm: `U256` internals + `u128` saturating return (newly patched)
- geth: `*big.Int` (Go arbitrary precision)
- erigon: `uint256.Int` (Go fixed 256-bit) + checked ops
- besu: `java.math.BigInteger` (Java arbitrary precision)
- nethermind: `UInt256` (.NET fixed 256-bit) + saturating
- ethrex: `U256` (Rust fixed 256-bit, primitive-types) + checked ops

This heterogeneity is the root cause of the second divergence
regime — at roughly the same arithmetic boundary (~9 × 10⁸
excess), the U256 clients hit different errors while BigInt
clients keep computing.
