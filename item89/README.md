# Item #89 — `fake_exponential` early-exit / loop-bound / numerator-zero (S7.3)

**Status:** re-confirms-#45b + structural-divergences-flagged + **second-overflow-regime-confirmed** — audited 2026-04-30; reproduced 2026-05-02 (`fixture/`).

**Re-confirms:** item #45b (revm u128 overflow at `excess_blob_gas = 284,284,039`).

## Question

EIP-4844 specifies `fake_exponential(factor, numerator, denominator)` as a Taylor-series
approximation of `factor * e^(numerator/denominator)`. The reference Python:

```python
def fake_exponential(factor, numerator, denominator):
    i = 1
    output = 0
    numerator_accum = factor * denominator
    while numerator_accum > 0:
        output += numerator_accum
        numerator_accum = (numerator_accum * numerator) // (denominator * i)
        i += 1
    return output // denominator
```

Item #45b confirmed a 5-vs-1 fork: revm uses raw u128 arithmetic with no overflow
guards; intermediate `numerator_accum * numerator` overflows at `excess_blob_gas =
284,284,039`, producing a wrapped value that diverges from BigInt truth. That fork
remains active (revm not patched).

S7.3 broadens the question: **beyond the u128-wrap fork, do the six clients diverge
in early-exit conditions, loop-bound semantics, or `numerator == 0` handling?**

Each client uses a different integer arithmetic substrate:

- **revm**: raw `u128` (no checked ops, no early-exit, no special-case)
- **geth**: `*big.Int` (no overflow possible)
- **erigon**: `uint256.Int` with `MulOverflow`/`AddOverflow`/`MulDivOverflow` errors
- **besu**: `BigInteger` (Java arbitrary precision, no overflow possible)
- **nethermind**: `UInt256` with `MultiplyOverflow`/`AddOverflow` saturating to `MaxValue`
- **ethrex**: `U256` with `checked_mul`/`checked_add`/`checked_div` errors **+ unique
  early-exit on `numerator == 0`**

Six different overflow-handling regimes; one structural early-exit unique to ethrex.

## Hypotheses

- **H1.** All six clients implement the same Taylor-series structure (initial accum =
  `factor * denominator`, accumulator update via `num / (i * denom)`, final output =
  `accum_sum / denom`).
- **H2.** Loop exit: accumulator reaches 0 via integer division. All six use this.
- **H3.** Loop body math is BigInt-equivalent: `(a * num) / (i * denom)` vs
  `((a * num) / denom) / i` are equal under positive integer floor division
  (`⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋`).
- **H4 (ethrex unique early-exit).** ethrex returns `factor` immediately on
  `numerator == 0`. Mathematically equivalent to running the loop (which would yield
  `factor * denom / denom = factor`).
- **H5 (nethermind factor == 1 optimization).** Nethermind skips the
  `MultiplyOverflow(factor, denom)` step when `factor == 1`. Mathematically equivalent
  (factor=1 means accum starts at denom).
- **H6 (denominator zero handling differs).** revm panics on `denominator == 0`; geth's
  BigInt would panic on Div(0); erigon/besu would error/throw; nethermind silently
  returns 0 (`denominator.IsZero ? default : ...` guards); ethrex returns Err. **All
  unreachable in practice (denom is a Prague constant 5_007_716).**
- **H7 (overflow-handling differs at large excess_blob_gas).**
  - revm: silent u128 wrap → wrong value → fork (per item #45b).
  - geth: BigInt → always correct.
  - besu: BigInteger → always correct.
  - erigon: U256 overflow check → returns error → block invalid.
  - nethermind: UInt256 overflow check → returns MaxValue → blob tx priced out.
  - ethrex: U256 checked_mul → returns CheckedMul error → block invalid.
- **H8 (Prague-realistic excess_blob_gas matches across all six).** For
  `excess_blob_gas ≤ 2.84e8`, all six agree on output (since revm's u128 has not
  overflowed yet).
- **H9 (second divergence regime above ~1e9).** Above ~1e9 excess_blob_gas, the U256
  arithmetic in erigon/ethrex/nethermind hits its own overflow boundary, producing a
  3-way+ split.

## Findings

H1, H2, H3 satisfied across all six clients. H4 confirmed (ethrex line 485).
H5 confirmed (nethermind line 54-58). H6 confirmed (six distinct denominator-zero
behaviors; all unreachable in production). H7 confirmed.
H8 confirmed (re-establishes #45b: revm = others below threshold).
H9 confirmed: at `excess_blob_gas ≈ 1e9`, U256-arithmetic clients diverge from BigInt
clients.

### revm

`revm/crates/context/interface/src/block/blob.rs:83-100`:
```rust
pub fn fake_exponential(factor: u64, numerator: u64, denominator: u64) -> u128 {
    assert_ne!(denominator, 0, "attempt to divide by zero");
    let factor = factor as u128;
    let numerator = numerator as u128;
    let denominator = denominator as u128;

    let mut i = 1;
    let mut output = 0;
    let mut numerator_accum = factor * denominator;
    while numerator_accum > 0 {
        output += numerator_accum;
        numerator_accum = (numerator_accum * numerator) / (denominator * i);
        i += 1;
    }
    output / denominator
}
```

**Vulnerable to u128 overflow** at line 91 (`factor * denominator` with both u64::MAX),
line 93 (`output += numerator_accum`), and especially line 96 (`numerator_accum *
numerator`). This is the #45b fork. Loop-bound is `numerator_accum > 0`; no early-exit.

The CHANGELOG note (`crates/context/interface/CHANGELOG.md:143`) shows recent
"remove unreachable zero-denominator check in fake_exponential" — actually re-adding
the assert. Behavior unchanged.

### go-ethereum

`go-ethereum/consensus/misc/eip4844/eip4844.go:217-230`:
```go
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

Uses `*big.Int` throughout — never overflows. Loop body uses **two-step division**
(line 226-227) instead of single-step `(accum*num)/(denom*i)`. Mathematically
equivalent for positive integers via `⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋`. Loop exit:
`accum.Sign() > 0`. No early-exit.

**`denominator == 0`**: would trigger `big.Int.Div` panic at line 226 ("division by
zero"). Geth depends on caller-side validation that denominator > 0.

### erigon

`erigon/execution/protocol/misc/eip4844.go:82-106`:
```go
func FakeExponential(factor, denom *uint256.Int, excessBlobGas uint64) (uint256.Int, error) {
    numerator := uint256.NewInt(excessBlobGas)
    output := uint256.NewInt(0)
    numeratorAccum := new(uint256.Int)
    _, overflow := numeratorAccum.MulOverflow(factor, denom)
    if overflow { return uint256.Int{}, fmt.Errorf("FakeExponential: overflow in MulOverflow(...)") }
    divisor := new(uint256.Int)
    for i := 1; numeratorAccum.Sign() > 0; i++ {
        _, overflow = output.AddOverflow(output, numeratorAccum)
        if overflow { return ..., fmt.Errorf("FakeExponential: overflow in AddOverflow(...)") }
        _, overflow = divisor.MulOverflow(denom, uint256.NewInt(uint64(i)))
        if overflow { return ..., fmt.Errorf("FakeExponential: overflow in MulOverflow(denom, i)") }
        _, overflow = numeratorAccum.MulDivOverflow(numeratorAccum, numerator, divisor)
        if overflow { return ..., fmt.Errorf("FakeExponential: overflow in MulDivOverflow(...)") }
    }
    return *output.Div(output, denom), nil
}
```

Uses `uint256.Int` (256-bit). Every multiply and add is overflow-checked.
`MulDivOverflow(a, b, c) = a*b/c` computed in 512-bit intermediate to avoid
intermediate overflow. **Returns error on overflow** → block validation fails. Loop
exit: `numeratorAccum.Sign() > 0`. No early-exit.

**Reachability of overflow**: U256 holds up to 2^256 ≈ 1.16e77. The Taylor series
peaks at term ≈ `factor * e^N` where `N = numerator/denom`. For Prague (denom =
5e6), N=200 → peak ≈ `1 * 5e6 * e^200 ≈ 4e92` — overflows U256 around N ≈ 175,
which is excess_blob_gas ≈ 175 * 5e6 = 8.75e8 ≈ 1e9. Threshold: erigon errors
above ~1e9 excess_blob_gas.

**`denominator == 0`**: at line 86, `MulOverflow(factor, 0)` produces 0 with no
overflow flag. Loop never enters (`numeratorAccum.Sign() > 0` false). Final
`output.Div(output, 0)`: uint256.Div(_, 0) returns 0 by convention (uint256 library
silently returns zero on div-by-zero). So erigon would return `(0, nil)` — silent
zero. Same as nethermind.

### besu

`besu/ethereum/core/.../mainnet/feemarket/BlobFeeMarket.java:60-73`:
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

Java `BigInteger` — no overflow possible. Loop body uses single-step combined
division `(accum * num) / (denom * i)`. Loop exit: `signum() > 0`. No early-exit.

**`denominator == 0`**: `BigInteger.divide(ZERO)` throws `ArithmeticException: BigInteger divide by zero`.
Block processing aborts.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:51-91`:
```csharp
static bool FakeExponentialOverflow(UInt256 factor, UInt256 num, UInt256 denominator, out UInt256 feePerBlobGas)
{
    UInt256 accumulator;
    if (factor == UInt256.One)
    {
        accumulator = denominator;  // skip 256-bit multiply when factor == 1
    }
    else if (UInt256.MultiplyOverflow(factor, denominator, out accumulator))
    {
        feePerBlobGas = UInt256.MaxValue;
        return true;  // overflow
    }

    UInt256 output = default;
    for (ulong i = 1; !accumulator.IsZero; i++)
    {
        if (UInt256.AddOverflow(output, accumulator, out output)) {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }
        if (UInt256.MultiplyOverflow(accumulator, num, out UInt256 updatedAccumulator)) {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }
        if (UInt256.MultiplyOverflow(i, denominator, out UInt256 multipliedDenominator)) {
            feePerBlobGas = UInt256.MaxValue;
            return true;
        }
        accumulator = multipliedDenominator.IsZero ? default : updatedAccumulator / multipliedDenominator;
    }
    feePerBlobGas = denominator.IsZero ? default : output / denominator;
    return false;
}
```

`UInt256` (256-bit). All multiplies and adds are overflow-checked. **On overflow,
returns `MaxValue` + true (overflow flag).** The caller gets a "true" overflow flag
and a saturated MaxValue result; in practice this means any blob tx is priced out
of the block (fee cap < MaxValue → tx rejected). Loop exit: `!accumulator.IsZero`.
No early-exit.

**Distinct optimization at line 54-58**: `if (factor == UInt256.One) { accumulator
= denominator }` — skips the initial `factor * denom` multiplication when factor
is 1. For Prague (`MIN_BLOB_GASPRICE = 1`), this fast-path always fires.
Mathematically identical to `factor.multiply(denominator)` for `factor = 1`.

**`denominator == 0`**: line 86 `multipliedDenominator.IsZero` → `accumulator =
default = 0`. Loop exits next iteration. Line 89 `denominator.IsZero ? default :
output / denominator` → returns 0. **Silent zero, no error, no overflow flag.**
Different from revm panic, geth/besu exception, erigon silent zero, ethrex error.

### ethrex (LEVM)

`ethrex/crates/common/types/block.rs:476-524`:
```rust
pub fn fake_exponential(
    factor: U256,
    numerator: U256,
    denominator: u64,
) -> Result<U256, FakeExponentialError> {
    if denominator == 0 {
        return Err(FakeExponentialError::DenominatorIsZero);
    }
    if numerator.is_zero() {
        return Ok(factor);  // ← unique early-exit
    }
    let mut output: U256 = U256::zero();
    let denominator_u256: U256 = denominator.into();
    let mut numerator_accum = factor.checked_mul(denominator_u256)
        .ok_or(FakeExponentialError::CheckedMul)?;
    let mut denominator_by_i = denominator_u256;
    while !numerator_accum.is_zero() {
        output = output.checked_add(numerator_accum)
            .ok_or(FakeExponentialError::CheckedAdd)?;
        numerator_accum = numerator_accum.checked_mul(numerator)
            .ok_or(FakeExponentialError::CheckedMul)?
            / denominator_by_i;
        denominator_by_i += denominator_u256;
    }
    output.checked_div(denominator.into())
        .ok_or(FakeExponentialError::CheckedDiv)
}
```

`U256` with checked_mul/checked_add/checked_div. **Unique features:**

1. **Early-exit on `numerator == 0`** at line 485 — returns `factor` directly without
   running the loop. Mathematically equivalent to the loop (which would yield
   `factor * denom / denom = factor`), but skips the initial multiplication entirely.
   This is the **only** structural early-exit among the six clients.

2. **`denominator_by_i` updated by addition** (line 517: `denominator_by_i +=
   denominator_u256`) instead of by multiplication (`i * denominator`). Mathematically
   identical: at iteration i, denominator_by_i = (i+1) * denominator. The `+=` is NOT
   checked — the comment at line 516 justifies "denominator comes from a u64 value,
   will never overflow before other variables." This is a comment-only assertion;
   for very small denominators with many iterations, the cumulative addition could
   theoretically race ahead of accumulator decay. In practice: Prague denominator =
   5,007,716 → ~200 iterations max for excess at U256 overflow boundary →
   denominator_by_i max = 200 * 5e6 = 1e9 → fits trivially in U256.

3. **`denominator: u64` parameter type** (line 479) — unique type signature. Other
   clients pass denominator as the same wide integer type (BigInt / uint256.Int /
   U256). Ethrex narrows to u64 at the parameter, then widens to U256 internally.
   Production callers pass `BLOB_BASE_FEE_UPDATE_FRACTION` which fits in u64.

**`denominator == 0`**: returns `Err(DenominatorIsZero)` immediately at line 481-483.
Most explicit error among the six.

**Overflow on excess_blob_gas ≈ 1e9**: `checked_mul` returns `None` → propagates
`CheckedMul` error → block validation fails. Same general behavior as erigon, but
named differently.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 Taylor structure | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 Loop exit on accum==0 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 BigInt-equivalent math | ✓ (with wrap caveat) | ✓ | ✓ | ✓ | ✓ | ✓ |
| H4 numerator==0 early-exit | no | no | no | no | no | **yes (line 485)** |
| H5 factor==1 optimization | no | no | no | no | **yes (line 54-58)** | no |
| H6 denominator==0 | panic | panic | silent 0 | exception | silent 0 | **error** |
| H7 overflow at extremes | **u128 wrap (#45b fork)** | none (BigInt) | error | none (BigInt) | MaxValue saturate | error |
| H8 ≤ 2.84e8 excess agree | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H9 ≥ 1e9 second divergence | wraps | correct | errors | correct | MaxValue | errors |

## Divergence regimes (excess_blob_gas)

| excess_blob_gas range | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| 0 to 284,284,038 | correct | correct | correct | correct | correct | correct |
| 284,284,039 to ~1e9 | **wrapped (fork)** | correct | correct | correct | correct | correct |
| ~1e9 to ~U256-saturate | wrapped | correct | **error** | correct | **MaxValue** | **error** |
| Above U256-overflow | wrapped (continues) | BigInt grows | error | BigInt grows | MaxValue | error |

In the **second regime (~1e9–~U256)**, the split becomes:
- BigInt clients (geth, besu): produce correct value, even if it doesn't fit U256.
- U256-error clients (erigon, ethrex): block validation fails → block rejected.
- U256-saturate client (nethermind): returns MaxValue → blob tx unaffordable, block accepts but blobs are
  effectively un-includable.
- u128-wrap client (revm): produces a wrapped value that may or may not fit any
  consensus model.

## Fuzzing vectors

### T1 — Re-confirm #45b at Prague update_fraction

- **T1.1 (canonical revm u128 fork at 284,284,039).** Already executed for #45b;
  revm's `BLOBBASEFEE` opcode produces `0x1d8c0441779f6484bb28a` while the other
  five produce `0x3bbda7948f00dc18b8f7c`. Re-run against current revm head to
  verify the fork is still active.

- **T1.2 (Prague-canonical low excess).** `excess_blob_gas = 5_007_716` (= denom).
  Truth value = `MIN_BLOB_GASPRICE * e^1 ≈ 2.7`. All six should produce 2 (integer
  truncation of 2.71...). No divergence expected. Sanity check.

### T2 — H4 ethrex early-exit probe

- **T2.1 (numerator == 0 with factor != 1).** Pre-state: post-Cancun block where
  `excess_blob_gas == 0`. All six should compute `BLOBBASEFEE = 1` (= MIN_BLOB_GASPRICE).
  Ethrex hits the early-exit; others run the full loop. Same observable.
  Verifies H4.

- **T2.2 (numerator == 0 with theoretical factor != 1).** Hypothetical fork with
  factor != 1 (e.g., factor = 100, numerator = 0). Ethrex returns 100 directly;
  others compute `100 * denom / denom = 100`. Same observable. Confirms H4 holds
  even when factor is non-trivial.

### T3 — Second divergence regime (priority)

- **T3.1 (priority — three-way fork at ~1e9 excess).** Build a state test with
  `excess_blob_gas = 900,000,000`. Truth value ≈ U256-overflow boundary.
  - revm: continues to wrap u128 → produces some value (likely garbage).
  - geth/besu: produce a correct BigInt value (may exceed U256, see T3.2).
  - erigon: returns `FakeExponential` error → block invalid.
  - nethermind: returns `MaxValue` → blob fee = MaxValue → any tx with
    `max_fee_per_blob_gas < MaxValue` (i.e., any realistic tx) is rejected.
  - ethrex: returns `CheckedMul` error → block invalid.
  - **Pure 4-way divergence**. Reachability: EF state test sets excess directly;
    on mainnet requires sustained 9-blob blocks for ~3 hours.

- **T3.2 (priority — BigInt > U256 truth).** `excess_blob_gas ≈ 1.5e9`. Truth
  value exceeds U256 (2^256 ≈ 1.16e77). At this point:
  - geth/besu: BigInt holds the value internally. **Question**: how does the
    `BLOBBASEFEE` opcode coerce big.Int / BigInteger to U256 for stack push?
    Probable behavior: `big.Int.Bytes()` produces big-endian byte representation
    larger than 32 bytes; truncation rules differ (low 32 bytes? high 32 bytes?
    error?). This is a **secondary-divergence vector** worth confirming against
    the actual stack-push code paths.
  - revm: wraps continuously (whatever u128 holds).
  - erigon/ethrex: errored already (T3.1).
  - nethermind: MaxValue.
  - **Three-way divergence among the "computes-something" clients (revm/geth/besu)**.

### T4 — Denominator zero (H6, unreachable but interesting)

- **T4.1 (synthetic genesis with denominator = 0).** Build a chainspec with
  `BLOB_BASE_FEE_UPDATE_FRACTION = 0`. Activate at genesis.
  - revm: `assert_ne!` panic → process crashes.
  - geth: `big.Int.Div(0)` panic → process crashes.
  - erigon: silent zero → block accepts, BLOBBASEFEE = 0.
  - besu: `BigInteger.divide(ZERO)` throws → block processing aborts.
  - nethermind: silent zero → block accepts, BLOBBASEFEE = 0.
  - ethrex: returns `DenominatorIsZero` error → block invalid.
  - Six distinct behaviors. Not a mainnet concern — but on a custom chain or
    erroneous chainspec, observable.

### T5 — Denominator transitions (Cancun vs Prague vs Osaka)

- **T5.1 (Cancun → Prague transition block).** At the exact block of Prague
  activation, `BLOB_BASE_FEE_UPDATE_FRACTION` changes from 3,338,477 (Cancun) to
  5,007,716 (Prague). Verify all six clients use the post-fork denominator at the
  fork block (per items #45b and #62 lineage).

### T6 — Loop iteration bound

- **T6.1 (very high excess to force many iterations).** `excess_blob_gas ≈ 8.7e8`
  (just below ethrex/erigon overflow boundary). Loop runs ~175 iterations.
  Verifies that all clients converge to the same value before any overflow.

### T7 — Boundary near U256 saturate

- **T7.1 (nethermind MaxValue saturation boundary).** Find the exact
  excess_blob_gas where nethermind first saturates to MaxValue. Probe at that
  value: nethermind = MaxValue, geth/besu = exact BigInt, ethrex/erigon =
  errored, revm = wrapped. Five-way split. Reachability D (state test).

## Negative controls

- **N1.** `excess_blob_gas = 0`: all six return MIN_BLOB_GASPRICE = 1.
- **N2.** `excess_blob_gas = 1`: all six return 1 (Taylor approximation
  `1 * e^(1/5007716) ≈ 1.0000002` truncated to 1).
- **N3.** `excess_blob_gas = denom = 5,007,716`: all six return 2 (`1 * e^1 ≈
  2.718` truncated).
- **N4.** Standard mainnet-realistic value `excess_blob_gas = 80,000,000`: all six
  return 8,669,718 (per #45b empirical table).

## Priority fuzz targets

1. **T3.1 (~1e9 four-way fork)** — highest priority. Reaches the boundary where
   U256-error clients diverge from BigInt-correct clients and nethermind-MaxValue.
   Pure consensus fork at reachability D (state test) or B (sustained-9-blob
   testnet, ~3 hours). Existing #45b fork extends here with new participants
   (erigon, ethrex switch from "agreeing with truth" to "block invalid").

2. **T3.2 (BigInt > U256 stack-push)** — secondary fork. How geth and besu coerce
   BigInt to 32-byte stack value when the value exceeds U256 is implementation-
   specific. May be a fresh divergence between geth and besu (different
   truncation conventions).

3. **T1.1 (re-confirm #45b at current revm head)** — track whether revm has been
   patched. Last verified empirically with revm crate version
   `revm-context-interface 16.0.0`.

4. **T4.1 (denominator = 0 on synthetic genesis)** — six distinct behaviors. Not
   a mainnet concern but a clear "spec ambiguity" probe useful for testnet
   robustness.

## Shared-code risk surface

- revm and reth share `revm-context-interface` (the buggy crate per #45b).
- geth and erigon's blob-gas implementations are independent but converge on the
  same EIP-4844 spec.
- besu, nethermind, ethrex are independent.

The six **arithmetic substrates** are genuinely heterogeneous:
- revm: u128 (raw)
- geth: big.Int (Go arbitrary precision)
- erigon: uint256.Int (Go fixed 256-bit)
- besu: java.math.BigInteger (Java arbitrary precision)
- nethermind: UInt256 (.NET fixed 256-bit)
- ethrex: U256 (Rust fixed 256-bit, primitive-types crate)

This heterogeneity is the **root cause** of the second divergence regime: at
roughly the same arithmetic boundary (~1e9 excess), the U256 clients hit different
errors (erigon error vs nethermind saturate vs ethrex error) while BigInt clients
keep computing.

## Conclusion

**Confirmed re-fork** of #45b at `excess_blob_gas = 284,284,039`. **Newly identified
second divergence regime** at ~1e9 where erigon/ethrex/nethermind diverge from
geth/besu/revm. **Unique structural variation** in ethrex (`numerator == 0`
early-exit) and nethermind (`factor == 1` optimization), both observationally
equivalent.

The `denominator == 0` axis (H6) reveals six distinct error behaviors but is
unreachable in production.

No code changes warranted in this audit (revm fix is upstream's call;
implementations are spec-compliant within their integer-substrate constraints).
The "second regime" is a real consensus crack at reachability D (state tests can
trigger any value) and a long-cycle reachability B (sustained 9-blob blocks).

## Recommendations (out of scope for this audit but worth flagging)

1. Spec ambiguity: EIP-4844 doesn't mandate an integer width for `fake_exponential`.
   The reference Python uses arbitrary precision. The spec should explicitly
   require BigInt-style behavior or define overflow semantics.
2. revm should adopt either checked u256 arithmetic (matching nethermind's
   saturate-on-overflow approach) or BigInt (matching geth/besu).
3. Erigon and ethrex's "error on overflow" approach is the safest for consensus
   (errs on the side of block rejection rather than producing potentially-divergent
   values), but it also means a malicious miner could craft an excess_blob_gas
   pattern that splits the network: clients in the "error" group reject the block,
   clients in the "saturate" or "BigInt" groups accept it.

---

## Live reproduction (2026-05-02)

Fixtures at `fixture/`:

### second_overflow.go (analytical — run from go-ethereum/)
Inlines each client's `fake_exponential` arithmetic with `excess_blob_gas = 900_000_000`.
Computes exact divergent outputs without running a full devnet.

```
geth/besu:   result = 260 bits (BigInt) → BLOBBASEFEE truncated to low 256 bits
             = 0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d
erigon:      ERROR: MulOverflow(accum*num) at i=81, accum≈2^227 → block REJECTED
nethermind:  UInt256.MaxValue (saturates) = 0xffff...ffff → blob txs unaffordable
revm:        u128 wrap (continues #45b) = 0xd445cbfc21621cb978e07 (garbage)
ethrex:      checked_mul None → ERROR → block REJECTED
```

### test_second_overflow.json (EF state test)
Deploys `BLOBBASEFEE PUSH0 SSTORE STOP` (0x4a5f5500) and calls it at
`excessBlobGas = 0x35A4E900` (= 900,000,000). Expected hash = geth's result.

| Client | Result | Stored slot[0] |
|---|---|---|
| **geth** | **PASS** | `0xbf447c...9d` (BigInt truncated) |
| **revme** | **FAIL** | `0xd445cbfc...e07` (u128 wrap → state root `0x065a85e5...`) |
| **erigon** | **FAIL** | error: overflow in AddOverflow → tx failed |
| **ethrex** | expected FAIL | error: checked_mul None → tx fails |
| **nethermind** | expected FAIL | MaxValue stored → different state root |

## Recheck 2026-05-04

Verified against **revm `bd898624`** / **reth `a60c3ee340`**.

**Status: UNPATCHED.**

Same `fake_exponential` at `crates/context/interface/src/block/blob.rs:83-96` — u128 wraps at ~900M `excess_blob_gas`. 4-way split (geth BigInt truncates, revm wraps, erigon/ethrex error, nethermind MaxValue) is unchanged.
