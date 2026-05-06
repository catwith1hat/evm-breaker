---
status: final
impact: custom-chain
last_update: 2026-05-05
builds_on: []
eips: [EIP-4844]
splits: [reth]
# main_md_summary: revm/reth `fake_exponential` u128 overflow → wrong BLOBBASEFEE
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 45b: Blob tx (type-3) base-fee interaction — `fake_exponential` u128 overflow

## Summary

revm computes EIP-4844's `fake_exponential` (used to derive
`blob_base_fee` from `excess_blob_gas`) using raw `u128` arithmetic with
no overflow guards. The Taylor-series intermediate `numerator_accum *
numerator` overflows u128 silently for `excess_blob_gas ≥ 284,284,039`
under the Prague/Osaka `UpdateFraction = 5_007_716`, producing a wrong
blob base fee that diverges from the BigInt/U256/UInt256 truth value
computed by all five other clients (geth, erigon, besu, ethrex,
nethermind). At the threshold, true result fits in 82 bits — i.e. the
final answer fits in u128 cleanly; only the intermediate product
overflows. Status remains **confirmed-forking** in upstream revm
(`bd898624`); a candidate fix (`fix_fake_exponential_revm.patch`,
applied as a working-tree edit during testing) wraps the loop in `U256`
and saturates the final result back to u128. The fix is **not yet
upstreamed**. Mainnet reachability is bounded by the cost of organically
ramping `excess_blob_gas` to ~284 M (cumulative cost crosses 100M ETH
well before the threshold); reachable on testnets, EF state-tests, and
custom genesis where `currentExcessBlobGas` is set directly. Osaka does
not change `UpdateFraction` from Prague (5,007,716) so the threshold is
unchanged for the current Fusaka EL.

## Question

For an `excess_blob_gas` large enough that the EIP-4844 Taylor-series
accumulator's intermediate product `numerator_accum * numerator` exceeds
`u128::MAX = 2^128 - 1 ≈ 3.4e38`, does any client compute the wrong
`blob_base_fee`? Specifically:

  1. Does revm's `u128`-only implementation wrap and produce a value
     different from the BigInt truth?
  2. Do the other five clients agree with each other on the truth value?
  3. Is the wrong value usable to construct a tx that admits on revm but
     rejects on others (or vice versa), producing divergent state roots
     in a single block?
  4. Is the threshold reachable on canonical mainnet? On testnets? In
     state-test fixtures?

## Hypotheses

- **H1.** revm's `fake_exponential`
  (`crates/context/interface/src/block/blob.rs:91`) uses unchecked `u128`
  arithmetic and silently wraps on intermediate overflow.
- **H2.** All five other clients use overflow-safe types (BigInt, U256
  with checked ops, UInt256 with `MultiplyOverflow`/`AddOverflow`, or
  uint256.Int with `MulOverflow`/`AddOverflow`/`MulDivOverflow` guards)
  and either compute the truth or surface a defined error.
- **H3.** The first divergence threshold is `excess_blob_gas =
  284,284,039` under Prague/Osaka `UpdateFraction = 5,007,716`. The true
  result at the threshold fits in 82 bits; only the intermediate
  overflows.
- **H4.** A type-3 tx with `max_fee_per_blob_gas` between revm's wrapped
  value and the truth produces an admit-on-revm / reject-on-others split
  → divergent state roots in a single block.
- **H5.** Mainnet reachability of the threshold is gated by the
  exponential blob fee schedule: cumulative cost from `excess=0 → 284M`
  exceeds any realistic capital. Testnets, custom-genesis, and
  EF state-test fixtures (where `currentExcessBlobGas` is set directly)
  remain reachable.
- **H6.** Osaka's `BlobConfig` does not change `UpdateFraction` from
  Prague, so the 284,284,039 threshold is unchanged at the active Fusaka
  EL.

## Findings

### geth

`consensus/misc/eip4844/eip4844.go:215–230`:

```go
// consensus/misc/eip4844/eip4844.go:215–230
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

`*big.Int` cannot overflow; the result is exact regardless of `excess`.
H2 ✓. The Osaka `BlobConfig` (`params/config.go:382–387`) keeps Prague's
`UpdateFraction = 5007716`:

```go
// params/config.go:382–387
// DefaultOsakaBlobConfig is the default blob configuration for the Osaka fork.
DefaultOsakaBlobConfig = &BlobConfig{
    Target:         6,
    Max:            9,
    UpdateFraction: 5007716,
}
```

H6 ✓.

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/feemarket/BlobFeeMarket.java:60–73`:

```java
// BlobFeeMarket.java:60–73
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

`BigInteger` cannot overflow. H2 ✓. Besu's Osaka fee-market wiring uses
the same `BlobFeeMarket` instance with the Prague/Osaka update fraction;
no change at Osaka.

### erigon

`execution/protocol/misc/eip4844.go:80–106`:

```go
// execution/protocol/misc/eip4844.go:80–106
// FakeExponential approximates factor * e ** (num / denom) using a taylor expansion
// as described in the EIP-4844 spec.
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

`uint256.Int` (256-bit) plus explicit `MulOverflow` / `AddOverflow` /
`MulDivOverflow` guards. At the 284 M threshold, the 82-bit truth fits in
u256 with vast headroom; no overflow path triggers — erigon returns the
correct value. For pathologically large inputs that would exceed u256
itself (≈ `excess_blob_gas ≥ 9e8`), `MulDivOverflow` returns a defined
error and the caller propagates. H2 ✓.

### revm

`crates/context/interface/src/block/blob.rs:83–100` (HEAD `bd898624`,
`d4b39c85`):

```rust
// revm/crates/context/interface/src/block/blob.rs:83–100 (upstream HEAD)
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

        // Denominator is asserted as not zero at the start of the function.
        numerator_accum = (numerator_accum * numerator) / (denominator * i);
        i += 1;
    }
    output / denominator
}
```

Plain `u128` `*` and `+` with no overflow guards. reth's
`[profile.release]` does not enable `overflow-checks`, so release builds
silently wrap on intermediate overflow. At `excess_blob_gas = 284,284,039`
the inner product `numerator_accum * numerator` peaks at ~10^43 — far
above `u128::MAX ≈ 3.4e38` — corrupting the Taylor sum. The wrapped
result `2,232,503,661,301,042,500,055,690` differs from the truth
`4,513,890,120,847,598,646,169,468` by 2.28e24 wei/blob-gas. H1 ✓, H3 ✓.

A candidate fix (`items/045b/fix_fake_exponential_revm.patch`) widens the
intermediate to U256 and saturates the final result back to u128:

```rust
// proposed (applied as working-tree edit, not committed upstream)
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
        numerator_accum = (numerator_accum * numerator) / (denominator * i);
        i += U256::from(1u64);
    }
    (output / denominator).saturating_to()
}
```

The patch ships with a regression test
`fake_exp_no_overflow_at_divergence_threshold` that pins the truth at
the 284,284,039 threshold and references "evm-breaker item #45b" inline.
The patch has **not** been merged upstream as of revm `bd898624`.

### ethrex

`crates/common/types/block.rs:476–524`:

```rust
// crates/common/types/block.rs:476–524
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
    let mut numerator_accum = factor
        .checked_mul(denominator_u256)
        .ok_or(FakeExponentialError::CheckedMul)?;
    let mut denominator_by_i = denominator_u256;

    while !numerator_accum.is_zero() {
        output = output
            .checked_add(numerator_accum)
            .ok_or(FakeExponentialError::CheckedAdd)?;
        numerator_accum = numerator_accum
            .checked_mul(numerator)
            .ok_or(FakeExponentialError::CheckedMul)?
            / denominator_by_i;
        denominator_by_i += denominator_u256;
    }
    output
        .checked_div(denominator.into())
        .ok_or(FakeExponentialError::CheckedDiv)
}
```

U256 with `checked_mul` / `checked_add` / `checked_div`; on overflow,
returns a typed `FakeExponentialError` and the caller propagates as a
block-execution failure. At the 284 M threshold the 82-bit truth fits
trivially. H2 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:51–94`:

```csharp
// BlobGasCalculator.cs:51–94
static bool FakeExponentialOverflow(UInt256 factor, UInt256 num, UInt256 denominator, out UInt256 feePerBlobGas)
{
    UInt256 accumulator;
    if (factor == UInt256.One)
    {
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

UInt256 (256-bit) with `MultiplyOverflow`/`AddOverflow` guards. On
overflow the function saturates `feePerBlobGas = UInt256.MaxValue` and
the caller treats any tx referencing it as fee-cap-too-low (universal
rejection). At 284 M the truth fits in 82 bits; nethermind returns the
exact value. H2 ✓.

## Cross-reference table

| Client | Type for accumulator | Behaviour at `excess_blob_gas = 284_284_039` | H6 Osaka unchanged |
|---|---|---|---|
| geth | `*big.Int` | truth: `4,513,890,120,847,598,646,169,468` (✓) | ✓ Osaka uses Prague's UpdateFraction=5_007_716 |
| besu | `BigInteger` | truth (✓) | ✓ |
| erigon | `uint256.Int` + `MulOverflow`/`AddOverflow`/`MulDivOverflow` | truth (✓) | ✓ |
| revm | `u128` (no guards) | **wrapped: `2,232,503,661,301,042,500,055,690`** (✗) | ✓ — same threshold under Osaka |
| ethrex | `U256` + `checked_mul`/`add`/`div` | truth (✓) | ✓ |
| nethermind | `UInt256` + `MultiplyOverflow`/`AddOverflow` (saturates to MaxValue on overflow) | truth (✓) | ✓ |

## Empirical tests

EF state-test fixture `items/045b/blobbasefee_divergence.json`:

  * `env.currentExcessBlobGas = 0x10f1d487` (= 284,284,039)
  * Contract at `0x…c0de` with bytecode `4a5f5500` (`BLOBBASEFEE; PUSH0;
    SSTORE; STOP`)
  * Tx from EOA calls the contract; the value of `BLOBBASEFEE` is stored
    at slot 0; post-state slot value is the cross-client comparator.

Empirical results (item directory has the harnesses):

  * geth (`evm statetest`): `0x03bbda7948f00dc18b8f7c` = 4.51e24 ✓ (truth)
  * ethrex (`cargo test -p ef_tests-state`): same truth value ✓
  * nethermind (`Nethermind.Test.Runner`): same truth value ✓
  * erigon (`go test … -run TestBlobBaseFeeAtCTFThreshold` calling
    `misc.FakeExponential` directly): same truth value ✓
  * besu: source-level only (no executed runner); BigInteger guarantees truth
  * **revm** (via `items/045b/src/bin/revm_exec.rs` exercising the same
    `revm-context-interface` crate revision pinned by reth): **wrapped
    value 2.23e24** ✗

Threshold confirmation: `items/045b/src/bin/threshold.rs` binary-searches
the smallest `excess_blob_gas` at which revm wraps; result confirmed at
**284,284,039**.

## Mainnet reachability section omitted

`impact: custom-chain` — the divergence requires `excess_blob_gas ≥
284,284,039`, which the EIP-4844 fee schedule keeps out of mainnet
reach. From the cost-table in `items/045b/estimate_cost.py`: cumulative
cost from `excess=0 → 100 M` already exceeds 55 ETH; from `0 → 150 M`
exceeds 160 M ETH; reaching 284 M is astronomically expensive. The
header field is `u64` so trivially representable; reaching it via
parent-chain header derivation requires sustained ≥ 9-blob blocks for
~362 consecutive slots (~72 minutes) at exponentially-growing fees.
Custom-chain / testnet / EF state-test reachability is unrestricted —
state tests set `currentExcessBlobGas` directly with no parent-chain
verification.

## Conclusion

Confirmed cross-client divergence at upstream revm HEAD `bd898624`. revm
silently wraps `u128` intermediates in `fake_exponential` at
`excess_blob_gas ≥ 284,284,039`; the five other clients (geth, erigon,
besu, ethrex, nethermind) all use overflow-safe types and produce the
truth value (or a defined typed error / saturation in pathologically
large cases). The divergence is **mainnet-unreachable** under the
exponential blob-fee economics but reachable on **testnets, custom
genesis, and EF state-test fixtures**; the impact ladder is therefore
`custom-chain`. Osaka does not change `UpdateFraction`, so the 284 M
threshold is unchanged at the active Fusaka EL fork. A candidate fix
(`fix_fake_exponential_revm.patch`, applied locally as a working-tree
edit during testing) widens the loop to U256 and saturates back to u128;
the patch has **not** been merged upstream. Preserve in the differential
seed set; coordinate with the revm maintainers for upstream landing.
