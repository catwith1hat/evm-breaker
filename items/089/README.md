---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [45]
eips: [EIP-4844, EIP-7516, EIP-7918]
splits: [erigon, ethrex, nethermind, reth]
# main_md_summary: Second `fake_exponential` overflow ladder (>128b at 444.3M, >256b intermediates at 726.2M/811.3M, >256b output at 888.6M+) → multi-way BLOBBASEFEE & block-validity split (reth/alloy-eips u128 ceiling replaces May 2026 revm; erigon/ethrex/nethermind failure paths verified)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 89: `fake_exponential` early-exit / loop-bound / arithmetic-overflow regimes at Prague/Osaka

## Summary

Six-client audit of EIP-4844's `fake_exponential(factor, numerator, denominator)` Taylor-series approximation (`factor * e**(numerator / denominator)`, `vendor/EIPs/EIPS/eip-4844.md:176-181`), the `BLOBBASEFEE` (`0x4a`) instruction (`vendor/EIPs/EIPS/eip-7516.md:27-34`), and the Osaka `calc_excess_blob_gas()` reserve-price consumer (`vendor/EIPs/EIPS/eip-7918.md:44-53`) across the Prague/Osaka target.

**2026-12-14 re-verification (2026-12-13 pins): second-regime divergence STILL ACTIVE (`impact: synthetic-state`, `splits: [erigon, ethrex, nethermind, reth]`, `status: source-code-reviewed`).**

1. **Historical May 2026 context preserved (`revm` & `#45` intermediate `u128` wrap):** In May 2026, `reth` used `bluealloy/revm` (`bd898624`). The original item #45 intermediate `u128` wrap (`excess_blob_gas = 284,284,039` under Prague `5,007,716`) had been patched in a May `revm` checkout to compute intermediates in `U256` with `(output / denominator).saturating_to::<u128>()`, while the unchecked `vendor/revm/crates/context/interface/src/block/blob.rs:83-100` still wrapped `u128` intermediates. On the **2026-12-13** pins, `reth` (`v2.12.1-116-g633973fb04`) has replaced `revm` with `alloy-rs/evm2` (`v1.0.0`) and delegates `blob_basefee` calculation to `alloy_eips::eip7840::BlobParams::calc_blob_fee(excess_blob_gas)` (`alloy-eips = "2.8.0"` in `vendor/reth/Cargo.lock`, `"2.7.0"` in `vendor/evm2/Cargo.lock`), whose return type is `u128`.
2. **Exact multi-threshold overflow ladder under Prague/Osaka (`factor = 1`, `UpdateFraction = 5,007,716`):**
   - **`0 ..= 444,298,780` (true result `<= 128` bits):** All six clients agree (assuming `alloy-eips 2.8.0` resolves the `284,284,039` intermediate wrap).
   - **`444,298,781 ..= 726,237,414` (true result `129..=210` bits, `> u128::MAX`):** `reth` (`calc_blob_fee -> u128`) cannot represent `> u128::MAX` (`<= 2^128 - 1`), splitting `1-vs-5` from `geth`, `besu`, `erigon`, `ethrex`, and `nethermind`.
   - **`726,237,415 ..= 811,346,078` (true result `210..=234` bits, intermediate `accum * num > 2^256 - 1` at `i = 146..95`):** `ethrex` (`LEVM`) returns `Err(FakeExponentialError::CheckedMul)` (rejecting block/tx execution), and `nethermind` (`BlockExecutionContext.GetBlobBaseFee`) throws `OverflowException` — **updating May 2026's description**, which previously assumed `nethermind` passed `UInt256.MaxValue` to `BLOBBASEFEE` and accepted the block, and conflated `ethrex`'s payload-builder `.unwrap_or_default()` (`0`) with `LEVM`'s error-propagating path. Meanwhile `erigon` survives up to `811,346,078` via 512-bit `MulDivOverflow`. Split: `3-vs-3` (`[ethrex, nethermind, reth]`).
   - **`811,346,079 ..= 888,597,561` (true result `234..=256` bits — still fits in a 256-bit `U256` EVM word!):** `erigon` was updated on `v3.8.3-1605` to loop on `!numeratorAccum.IsZero()` (fixing a prior bit-255 `Sign()` termination bug) and return `(uint256.Int, bool)`. At `811,346,079`, `erigon` hits `output.AddOverflow` (`i = 235`) and `NewEVMBlockContext` calls `panic(err)` (state-test util returns `err`). Only `geth` (`*big.Int`) and `besu` (`BigInteger`) produce the exact 256-bit EIP-4844 fee. **Split across `[erigon, ethrex, nethermind, reth]` (`2-vs-4`).**
   - **`>= 888,597,562` (including `900,000,000` in `items/089/fixture/test_second_overflow.json`, where true fee is `260` bits `> 2^256 - 1`):** Even `geth` and `besu` diverge here: `geth` silently truncates `opBlobBaseFee` mod `2^256` for non-blob txs (`SetFromBig` ignores overflow) while rejecting type-3 blob txs (`uint256.FromBig` overflow error), whereas `besu`'s `Wei.of(BigInteger)` throws an uncaught `IllegalArgumentException` before tx execution.
3. **Osaka / EIP-7918 secondary split (`ethrex` `calc_excess_blob_gas`):** `vendor/ethrex/crates/common/types/block.rs:1096` calls `calculate_base_fee_per_blob_gas(...).unwrap_or_default()`, which silently collapses overflow (`>= 726,237,415`) to `0`, erroneously satisfying `BLOB_BASE_COST * parent_base_fee_per_gas > GAS_PER_BLOB * 0` whenever `parent_base_fee_per_gas > 0`, whereas `erigon` explicitly guards `!overflow`, `geth`/`besu` compute `BigInt`, `nethermind` saturates `feePerBlobGas` to `UInt256.MaxValue`, and `evm2-eest` uses an early-exiting `U512` loop.

## Question

For EIP-4844's `fake_exponential`, EIP-7516's `BLOBBASEFEE`, and EIP-7918's Osaka reserve-price check on the 2026-12-13 pins:

1. Do all six clients still share the same Taylor-series structure (`accum = factor * denom`, `accum = (accum * num) / (denom * i)`, loop exit on `accum == 0`, output `= sum / denom`)?
2. How does `reth`'s migration from `revm` to `evm2` `v1.0.0` + `alloy-eips` `2.8.0` change the `284,284,039` vs `444,298,781` boundary?
3. At what exact `excess_blob_gas` thresholds under Prague/Osaka (`UpdateFraction = 5,007,716`) do `reth`, `ethrex`, `nethermind`, `erigon`, `besu`, and `geth` first overflow or diverge, and what are each client's actual error/panic/saturation/truncation semantics in block execution vs payload building?
4. Do `ethrex`'s `numerator == 0` early-exit and `nethermind`'s `factor == 1` fast-path remain observationally equivalent to the full loop?
5. How do all six clients behave for `denominator == 0` (custom/invalid chainspec)?
6. Does Osaka (`EIP-7918`) introduce any divergence via `fake_exponential` callers?

## Hypotheses

- **H1.** All six clients implement the same EIP-4844 Taylor-series structure (`accum = factor * denom`, term update `⌊accum * num / (denom * i)⌋`, `output / denom`).
- **H2.** Loop exits when `accum == 0` via unsigned zero check (note: May 2026 `erigon` used signed `Sign() > 0`, which was broken at bit 255 and has since been fixed to `!IsZero()`).
- **H3.** Loop body math (`(a * num) / (i * denom)` vs `((a * num) / denom) / i`) is equivalent for positive integers under floor division (`⌊a/(bc)⌋ = ⌊⌊a/b⌋/c⌋`).
- **H4.** `reth`'s switch to `evm2` `v1.0.0` delegates `fake_exponential` to `alloy-eips` `2.8.0` `BlobParams::calc_blob_fee -> u128`, eliminating `evm2`-internal `fake_exponential` while keeping a `u128` ceiling starting at `excess_blob_gas = 444,298,781` (Prague/Osaka `5,007,716`).
- **H5.** `ethrex` returns `Ok(factor)` immediately on `numerator == 0` (`block.rs:667-669`) — observationally equivalent to running the loop.
- **H6.** `nethermind` skips `MultiplyOverflow(factor, denominator)` when `factor == UInt256.One` (`BlobGasCalculator.cs:105-109`) — observationally equivalent when `MIN_BLOB_GASPRICE = 1`.
- **H7.** `denominator == 0` produces distinct client behaviours (panics in `geth`, exception in `besu`, silent `0` in `erigon` and `nethermind`, `Err(DenominatorIsZero)` / `0` in `ethrex`, host-dependent in `evm2`/`reth`), all unreachable under standard mainnet schedules.
- **H8.** In the second-regime ladder (`444.3M` to `900M+`), `reth` splits at `444,298,781` (`u128` cap), `ethrex` and `nethermind` split at `726,237,415` (`256`-bit `accum * num` overflow — `ethrex` `LEVM` returns error; `nethermind` `BlockExecutionContext` throws `OverflowException`), `erigon` splits at `811,346,079` (`AddOverflow` -> `panic(err)` in `NewEVMBlockContext`), and at `>= 888,597,562` (`> 2^256 - 1`, including `900M`), `besu` throws `IllegalArgumentException` in `Wei.of` while `geth` truncates `BLOBBASEFEE` mod `2^256` for non-blob txs.
- **H9.** All six clients agree for all `excess_blob_gas <= 444,298,780` (Prague/Osaka `5,007,716`) where the true output fits in `u128` (assuming `alloy-eips 2.8.0` avoids the historical `revm` `284.3M` intermediate wrap).
- **H10.** Under Osaka (`EIP-7918`), `ethrex`'s `calc_excess_blob_gas` (`block.rs:1096`) inherits `.unwrap_or_default() -> 0` from `calculate_base_fee_per_blob_gas`, diverging from the other five clients if `parent_excess_blob_gas >= 726,237,415` and `parent_base_fee_per_gas > 0`.

## Findings

### geth

`vendor/go-ethereum/consensus/misc/eip4844/eip4844.go:46-48, 223-238` (`v1.17.11-40-gd8087aba2`):

```go
// vendor/go-ethereum/consensus/misc/eip4844/eip4844.go:225-238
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

- Uses `*big.Int` throughout — never overflows internally or on return (H1/H2/H3 ✓). Uses two-step division (`Div(..., denominator)` then `Div(..., i)`).
- Prague/Osaka `DefaultPragueBlobConfig` (`vendor/go-ethereum/params/config.go:249-253`) sets `Target: 6, Max: 9, UpdateFraction: 5007716`.
- `NewEVMBlockContext` (`vendor/go-ethereum/core/evm.go:60-62`) sets `blobBaseFee = eip4844.CalcBlobFee(chain.Config(), header)`, and `tests/state_test_util.go:347` does the same.
- **At `excess_blob_gas >= 888,597,562` (including `900,000,000`), where true `blob_base_fee >= 2^256`:**
  - `opBlobBaseFee` (`vendor/go-ethereum/core/vm/eips.go:286-289`) calls `scope.Stack.get().SetFromBig(evm.Context.BlobBaseFee)`, ignoring `SetFromBig`'s overflow boolean and silently truncating the 256-bit stack push **mod `2^256`**. Thus non-blob txs execute and store `0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d` at `900M`.
  - For type-3 blob txs (`blobGas > 0`), `state_transition.go:497-500` checks `blobBaseFee, overflow := uint256.FromBig(st.evm.Context.BlobBaseFee); if overflow { return fmt.Errorf("invalid blobBaseFee: ...") }`, rejecting blob txs at `>= 888,597,562`.
- **Osaka `calcExcessBlobGas` (`eip4844.go:155-165`):** Uses `*big.Int` `bcfg.blobPrice(parentExcessBlobGas)`, exact for all `uint64`.
- **`denominator == 0`:** `big.Int.Div` panics ("division by zero").

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/feemarket/BlobFeeMarket.java:47-74` (`main-rel-v26.12.0-1-g2e4ba6ee8a`):

```java
// vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/feemarket/BlobFeeMarket.java:61-74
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

- `fakeExponential` uses Java `BigInteger` — never overflows internally (H1/H2/H3 ✓). `BlobSchedule.PRAGUE_DEFAULT` (`BlobSchedule.java:27`) uses `5007716` (inherited by Osaka).
- **256-bit output boundary (`>= 888,597,562`, including `900,000,000`):** `blobGasPricePerGas` (`BlobFeeMarket.java:48-51`) wraps the `BigInteger` result in `Wei.of(...)` (`vendor/besu/datatypes/src/main/java/org/hyperledger/besu/datatypes/Wei.java:50-52` -> `UInt256.valueOf(v)`). When `v >= 2^256`, `UInt256.valueOf(BigInteger)` throws `IllegalArgumentException` (uncaught in `AbstractBlockProcessor.java:215-224` and `StateTestSubCommand.java:575`), aborting block/state-test execution **before** any tx runs — splitting from `geth` on non-blob txs at `>= 888,597,562`!
- Below `888,597,562`, `BlobBaseFeeOperation` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/operation/BlobBaseFeeOperation.java:34-38`) pushes `frame.getBlobGasPrice().toBytes()`, matching `geth` exactly through `888,597,561`.
- **Osaka (`OsakaTargetingGasLimitCalculator.java:121`):** Calls `feeMarket.blobGasPricePerGas(BlobGas.of(parentExcessBlobGas))` (exact through `888,597,561`; throws `IllegalArgumentException` above).
- **`denominator == 0`:** `BigInteger.divide(BigInteger.ZERO)` throws `ArithmeticException: BigInteger divide by zero`.

### erigon

`vendor/erigon/execution/protocol/misc/eip4844.go:74-107, 156-174` (`v3.8.3-1605-gdc2e58c41e`) was **updated** since May 2026:

```go
// vendor/erigon/execution/protocol/misc/eip4844.go:87-107
func FakeExponential(factor, denom *uint256.Int, excessBlobGas uint64) (uint256.Int, bool) {
	numerator := uint256.NewInt(excessBlobGas)
	output := uint256.NewInt(0)
	numeratorAccum := new(uint256.Int)
	if _, overflow := numeratorAccum.MulOverflow(factor, denom); overflow {
		return uint256.Int{}, true
	}
	divisor := new(uint256.Int)
	for i := 1; !numeratorAccum.IsZero(); i++ {
		if _, overflow := output.AddOverflow(output, numeratorAccum); overflow {
			return uint256.Int{}, true
		}
		if _, overflow := divisor.MulOverflow(denom, uint256.NewInt(uint64(i))); overflow {
			return uint256.Int{}, true
		}
		if _, overflow := numeratorAccum.MulDivOverflow(numeratorAccum, numerator, divisor); overflow {
			return uint256.Int{}, true
		}
	}
	return *output.Div(output, denom), false
}
```

- **Key changes from May 2026:**
  1. Loop termination changed from `numeratorAccum.Sign() > 0` to `!numeratorAccum.IsZero()` (fixing a bug where `uint256.Int.Sign()` treats bit 255 as negative and prematurely terminated at `877,300,000`, now regression-tested at `vendor/erigon/execution/protocol/misc/eip4844_test.go:71-75`).
  2. Signature changed from `(uint256.Int, error)` to `(uint256.Int, bool)` with `GetBlobGasPrice` (`eip4844.go:156-162`) converting `overflow == true` into an `error`.
- **Exact overflow threshold (`811,346,079`):** Because `MulDivOverflow` computes `(numeratorAccum * numerator) / divisor` in 512-bit intermediate precision, `erigon` does **not** overflow at `726,237,415` (`ethrex`/`nethermind`), nor at `i = 81` `MulOverflow` as May 2026 `second_overflow.go` assumed. Instead, `erigon` first hits `output.AddOverflow` at **`excess_blob_gas = 811,346,079`** (`i = 235`; `eip4844_test.go:78-83`), and at `900,000,000` hits `AddOverflow` at `i = 112`.
- **Caller behaviour on overflow:**
  - `NewEVMBlockContext` (`vendor/erigon/execution/protocol/evm.go:63-69`): calls `misc.GetBlobGasPrice(...)` and executes **`if err != nil { panic(err) }`**.
  - `state_test_util.go:360-365`: returns `err` from `GetBlobGasPrice`.
- **Osaka `calcExcessBlobGas` (`eip4844.go:74-81`):** Explicitly checks `if !overflow && ...`, so overflow skips the EIP-7918 reserve branch (`// A blob base fee that overflows is far above the reserve price.`).
- **`denominator == 0`:** `MulOverflow(factor, 0)` sets `numeratorAccum = 0`, loop is skipped, `output.Div(0, 0)` returns `0` (`uint256.Int.Div` by zero yields `0`), returning `(0, false)`.

### evm2

`reth` (`v2.12.1-116-g633973fb04`) replaced `bluealloy/revm` with `alloy-rs/evm2` (`v1.0.0`):

```rust
// vendor/evm2/crates/evm2/src/interpreter/instructions/block.rs:79-82
#[instruction]
pub fn blobbasefee(cx: _) -> Result<out> {
    *out = cx.state.host().block_env().blob_basefee;
}
```

```rust
// vendor/reth/crates/ethereum/evm/src/convert.rs:118-123
fn blob_basefee(excess_blob_gas: Option<u64>, blob_params: Option<BlobParams>) -> U256 {
    excess_blob_gas
        .zip(blob_params)
        .map(|(excess_blob_gas, params)| U256::from(params.calc_blob_fee(excess_blob_gas)))
        .unwrap_or_default()
}
```

- **`evm2` itself** has no `fake_exponential` implementation; `op::blobbasefee` pushes `BlockEnvExt.blob_basefee: U256` directly.
- **`reth` and `evm2-eest` delegate to `alloy-eips`:** `vendor/reth/crates/ethereum/evm/src/convert.rs:118-123`, `vendor/evm2/crates/eest/src/execute.rs:557-562`, `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:1106-1109`, and `vendor/evm2/crates/cli/src/replay_bench.rs:626-628` all populate `blob_basefee` via `alloy_eips::eip7840::BlobParams::calc_blob_fee(excess_blob_gas)` (`alloy-eips = "2.8.0"` in `vendor/reth/Cargo.lock`, `"2.7.0"` in `vendor/evm2/Cargo.lock`). *(Note: external `alloy-eips` 2.7.0/2.8.0 `.rs` sources are not unpacked in the local cargo cache.)*
- **Persistent `u128` output ceiling (`>= 444,298,781`):** `BlobParams::calc_blob_fee` returns **`u128`** (proven directly by `U256::from(params.calc_blob_fee(...))` and `vendor/evm2/crates/cli/src/replay_bench.rs:628,637` where `blob_gasprice: u128`, plus `vendor/reth/crates/rpc/rpc-eth-types/src/receipt.rs:29`). Thus at any `excess_blob_gas >= 444,298,781` under Prague/Osaka `5,007,716` (including `726.2M`, `811.3M`, `888.6M`, and `900M`), `reth` / `evm2-eest` can only supply a `<= 128`-bit `blob_basefee` (`<= 0xffffffffffffffffffffffffffffffff`), splitting from `geth`/`besu`/`erigon`/`ethrex`/`nethermind` at `444.3M` and remaining distinct from `geth` (`256`-bit truncated) / `besu` (`IllegalArgumentException`) / `erigon` (`panic`) / `ethrex` (`Err`) / `nethermind` (`OverflowException`) at `900M`.
- **Osaka `EIP-7918` (`vendor/evm2/crates/eest/src/blockchaintest/execute.rs:1046-1067`):** `evm2-eest`'s `reserve_price_exceeds_blob_price` uses `U512` and short-circuits once `gas_per_blob * (sum / denominator) >= reserve_price`, avoiding 256-bit overflow.

### ethrex

`vendor/ethrex/crates/common/types/block.rs:641-718` (`v33.0.0-149-g7d85e3fe8`):

```rust
// vendor/ethrex/crates/common/types/block.rs:658-706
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
    ...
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

- Uses `U256` with `checked_mul` / `checked_add` / `checked_div` (H1/H2/H3 ✓).
- **Important correction to May 2026 narrative:** `ethrex` has **two distinct callers** of `fake_exponential`:
  1. **EVM / Block Execution (`LEVM`):** `vendor/ethrex/crates/vm/levm/src/utils.rs:141-154` (`get_base_fee_per_blob_gas`) calls `fake_exponential(...)` directly and propagates `Err(VMError::from(InternalError::FakeExponentialError(err)))` into `LEVM::execute_block` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:11983-11984`), `execute_block_parallel` (`mod.rs:13559`), and `setup_env` (`mod.rs:18619`). It does **not** collapse errors to `0` during block execution; on overflow (`>= 726,237,415` under Prague/Osaka `5,007,716`, `checked_mul` at `i = 146`, or `i = 81` at `900M`), block/tx execution fails with `FakeExponentialError::CheckedMul`.
  2. **Header / Payload / LStar helpers:** `calculate_base_fee_per_blob_gas` (`block.rs:641-652`) **still** uses `.unwrap_or_default()` (`-> U256::zero()`), called by `PayloadBuildContext::new_with_block_hash_cache` (`crates/blockchain/payload.rs:770`), `lstar_burned_fees` (`levm/mod.rs:223`), and **Osaka `calc_excess_blob_gas`** (`block.rs:1096`). Under Osaka (`EIP-7918`), if `parent_excess_blob_gas >= 726,237,415` and `parent_base_fee_per_gas > 0`, `calculate_base_fee_per_blob_gas` returns `0`, erroneously taking the reserve-price branch (`H10`).
- **Structural distinctions:** `if numerator.is_zero() { return Ok(factor); }` early-exit (H5 ✓); `denominator: u64` parameter; `denominator_by_i += denominator_u256`.
- **`denominator == 0`:** `fake_exponential` returns `Err(DenominatorIsZero)`; `calculate_base_fee_per_blob_gas` guards `if update_fraction == 0 { return U256::zero(); }`; `LEVM` `get_base_fee_per_blob_gas` returns `Err(FakeExponentialError::DenominatorIsZero)`.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:100-146` (`2.4.0-preview-g73e998f1ba`):

```csharp
// vendor/nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:102-145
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
                if (UInt256.AddOverflow(output, accumulator, out output)) { feePerBlobGas = UInt256.MaxValue; return true; }
                if (UInt256.MultiplyOverflow(accumulator, num, out UInt256 updatedAccumulator)) { feePerBlobGas = UInt256.MaxValue; return true; }
                if (UInt256.MultiplyOverflow(i, denominator, out UInt256 multipliedDenominator)) { feePerBlobGas = UInt256.MaxValue; return true; }
                accumulator = multipliedDenominator.IsZero ? default : updatedAccumulator / multipliedDenominator;
            }

            feePerBlobGas = denominator.IsZero ? default : output / denominator;
            return false;
        }
```

- Uses `UInt256` with overflow-checked `MultiplyOverflow`/`AddOverflow`, hitting overflow at the exact same threshold as `ethrex`: **`excess_blob_gas = 726,237,415`** (`MultiplyOverflow(accumulator, num, ...)` at `i = 146`, or `i = 81` at `900M`).
- **Important correction to May 2026 narrative:** While `FakeExponentialOverflow` sets `feePerBlobGas = UInt256.MaxValue` and returns `true`, `TryCalculateFeePerBlobGas` (`BlobGasCalculator.cs:76-89`) returns `false` — and **`BlockExecutionContext.GetBlobBaseFee`** (`vendor/nethermind/src/Nethermind/Nethermind.Evm/BlockExecutionContext.cs:63-68`) checks `!BlobGasCalculator.TryCalculateFeePerBlobGas(...)` and **throws `OverflowException("Blob gas price calculation led to overflow.")`**!
  - `BlockProcessor.ProcessBlock` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:229`) calls `CreateBlockExecutionContext(block.Header, spec)` outside a catch block, so block processing aborts with `OverflowException` (rather than accepting the block and pushing `UInt256.MaxValue` on `BLOBBASEFEE` as May 2026 claimed).
  - `TransactionProcessor.cs:1328-1330` returns `BalanceRequirementOverflow(tx, "BLOB_BASE_FEE_OVERFLOW", ...)` for blob txs if reached.
- **Osaka `CalculateExcessBlobGas` (`BlobGasCalculator.cs:170-183`):** Ignores the `bool` return of `TryCalculateFeePerBlobGas(..., out UInt256 feePerBlobGas)` — on overflow `feePerBlobGas == UInt256.MaxValue`, so `targetCost = GasPerBlob * UInt256.MaxValue` (wrapping/huge; `floorCost > targetCost` does not trigger the reserve branch unless `floorCost` itself exceeds it).
- **`factor == UInt256.One` fast-path:** `BlobGasCalculator.cs:105-109` skips `factor * denominator` when `factor == 1` (H6 ✓).
- **`denominator == 0`:** `multipliedDenominator.IsZero` and `denominator.IsZero` guards yield `feePerBlobGas = 0`, returning `(0, false)` (no overflow flag).

## Cross-reference table

All Prague/Osaka thresholds below use `factor = 1`, `UpdateFraction = 5,007,716` (`18_Prague.cs:23`, inherited by `19_Osaka.cs:8`):

| Hypothesis / Regime | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|
| **H1–H3: Taylor structure & math** | ✓ `*big.Int` | ✓ `BigInteger` | ✓ `uint256.Int` (`512b` `MulDivOverflow`) | Delegated to host (`alloy-eips 2.8.0` `u128`) | ✓ `U256` checked ops | ✓ `UInt256` overflow-checked |
| **H4: May 2026 `284.3M` `revm` wrap** | ✓ Exact | ✓ Exact | ✓ Exact | Remediated via `evm2` + `alloy-eips 2.8.0`; **new `u128` ceiling at `444.3M`** | ✓ Exact | ✓ Exact |
| **H5: `numerator == 0` early-exit** | No | No | No | Host-dependent | **Yes** (`block.rs:667`) | No |
| **H6: `factor == 1` fast-path** | No | No | No | Host-dependent | No | **Yes** (`BlobGasCalculator.cs:105`) |
| **H7: `denominator == 0`** | Panic (`big.Int.Div`) | `ArithmeticException` | Silent `0` (`uint256.Div`) | Host-dependent | `Err(DenominatorIsZero)` (`0` in payload helper) | Silent `0` (`IsZero` guards) |
| **H8a: `444,298,781 ..= 726,237,414` (`129..210b`)** | ✓ Exact | ✓ Exact | ✓ Exact | ✗ **Capped to `u128`** (`<= 2^128 - 1`) | ✓ Exact | ✓ Exact |
| **H8b: `726,237,415 ..= 811,346,078` (`210..234b`)** | ✓ Exact | ✓ Exact | ✓ Exact (`512b` `MulDivOverflow`) | ✗ `<= u128::MAX` | ✗ `LEVM` returns `Err(CheckedMul)` | ✗ `BlockExecutionContext` throws `OverflowException` |
| **H8c: `811,346,079 ..= 888,597,561` (`234..256b`, fits `U256`)** | ✓ Exact | ✓ Exact | ✗ `AddOverflow` (`i=235`) -> `panic(err)` | ✗ `<= u128::MAX` | ✗ `Err(CheckedMul)` | ✗ `OverflowException` |
| **H8d: `>= 888,597,562` (e.g. `900M`, `260b > U256`)** | Non-blob: truncates mod `2^256`; blob tx: `"invalid blobBaseFee"` | `Wei.of` throws `IllegalArgumentException` | ✗ `AddOverflow` (`i=112` at `900M`) -> `panic(err)` | ✗ `<= u128::MAX` | ✗ `Err(CheckedMul)` (`i=81` at `900M`) | ✗ `OverflowException` (`i=81` at `900M`) |
| **H9: `<= 444,298,780` (`<= u128::MAX`)** | ✓ Agree | ✓ Agree | ✓ Agree | ✓ Agree (via `alloy-eips 2.8.0`) | ✓ Agree | ✓ Agree |
| **H10: Osaka `EIP-7918` at `>= 726.2M`** | ✓ `*big.Int` | Exact `<= 888.6M`; throws above | `!overflow` guard skips reserve branch | `U512` early-exit in `evm2-eest` | ✗ `.unwrap_or_default() -> 0` triggers reserve branch! | `feePerBlobGas = MaxValue` |

## Empirical tests

### 1. Re-run of existing probes & unit tests (2026-12-14)

- **`go run items/089/fixture/second_overflow.go`:** Exited `0` on `go1.26.10`, printing the **May 2026** inline model for `EXCESS = 900_000_000, DENOM = 5_007_716`:
  - `geth / besu`: `260` bits, low 256 bits `0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d`.
  - `erigon`: `MulOverflow(accum*num) at i=81` *(stale vs 2026-12-13 `MulDivOverflow` 512-bit code, which hits `AddOverflow at i=112`)*.
  - `nethermind`: `UInt256.MaxValue` *(stale vs 2026-12-13 `BlockExecutionContext.GetBlobBaseFee`, which throws `OverflowException`)*.
  - `revm`: `0xd445cbfc21621cb978e07` *(stale: `revm` replaced by `evm2` + `alloy-eips 2.8.0` returning `u128`)*.
  - `ethrex`: incorrectly labelled `u128 checked_mul` in `second_overflow.go` (`ethrex` actually uses `U256::checked_mul`, failing at `i=81` in `LEVM`).
- **`python3 items/089/fixture/gen_fixture.py > /dev/null`:** Exited `0` (`excess_blob_gas hex: 0x35a4e900`), regenerating the May 2026 `items/089/fixture/test_second_overflow.json` fixture.
- **`cd vendor/go-ethereum && go test ./consensus/misc/eip4844 -run TestFakeExponential -v`:** `PASS` (`0.00s`, `go1.26.10`).
- **Python arbitrary-precision exact threshold verification (2026-12-14, `factor = 1`, `denom = 5,007,716`):**
  - `x = 444,298,780 (0x1a7b761c)`: `128` bits (`0xfffffcb339ab5a1efcc464f693f6dc52 <= u128::MAX`).
  - `x = 444,298,781 (0x1a7b761d)`: `129` bits (`0x10000000cbdb87ff85ab66dbce07f2db8 > u128::MAX`).
  - `x = 726,237,414 (0x2b4980e6)`: `210` bits, no 256-bit `accum * num` overflow; `x = 726,237,415 (0x2b4980e7)`: `accum * num` overflows `2^256 - 1` at `i = 146` (`ethrex`, `nethermind`).
  - `x = 811,346,078 (0x305c289e)`: `234` bits, no `AddOverflow`; `x = 811,346,079 (0x305c289f)`: `output + accum` overflows `2^256 - 1` at `i = 235` (`erigon` `AddOverflow`, matching `eip4844_test.go:78-83`).
  - `x = 888,597,561 (0x34f6ec39)`: `256` bits (`0xfffffcc01cea17a7237cdea6c0e070e808cfb1c2998b719689eb66dc07ca0943 <= U256::MAX`).
  - `x = 888,597,562 (0x34f6ec3a)`: `257` bits (`> U256::MAX`, `low256 = 0x00000019d00e7344a08d1927c545408ae937f230d2acb4d99cc0ace515e95be5`).
  - `x = 900,000,000 (0x35a4e900)`: `260` bits (`low256 = 0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d`), `erigon` `AddOverflow` at `i = 112`, `ethrex`/`nethermind` `MulOverflow` at `i = 81`.

### 2. Fuzzing vectors (executable PoC specifications)

#### Vector F1: `444,298,781` (`u128` output ceiling — `1-vs-5` split)

- **Pre-state:** Contract `0x1000000000000000000000000000000000001000` with code `0x4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`); EOA `0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b` (`balance = 0x100000000000000000`, `nonce = 0`). Prague/Osaka block header with `excess_blob_gas = 0x1a7b761d` (`444,298,781`) and `baseFeeUpdateFraction = 5,007,716`.
- **Trigger:** Legacy/EIP-1559 tx from EOA to `0x1000...1000`, empty data, `gasLimit = 0x061a80`.
- **Per-client expected outcome:**
  - `geth`, `besu`, `erigon`, `ethrex`, `nethermind`: store `0x0000000000000000000000000000000010000000cbdb87ff85ab66dbce07f2db8` (`340,282,367,930,392,127,163,462,355,603,498,675,640`) in slot `0`.
  - `reth` (`evm2` + `alloy-eips 2.8.0`): `calc_blob_fee` returns `u128` (`<= 0xffffffffffffffffffffffffffffffff`), writing a different value in slot `0`.
- **Divergence claim:** Post-state root diverges between `reth` and all five other clients.

#### Vector F2: `726,237,415` (256-bit `accum * num` overflow — `3-vs-3` split)

- **Pre-state:** Same contract and EOA; Prague/Osaka header with `excess_blob_gas = 0x2b4980e7` (`726,237,415`), `baseFeeUpdateFraction = 5,007,716`.
- **Trigger:** Legacy/EIP-1559 tx from EOA to `0x1000...1000`, empty data, `gasLimit = 0x061a80`.
- **Per-client expected outcome:**
  - `geth`, `besu`, `erigon`: compute exact 210-bit `blob_base_fee` and store it in slot `0`.
  - `ethrex`: `LEVM` returns `Err(FakeExponentialError::CheckedMul)` at `i = 146` (tx/block fails).
  - `nethermind`: `BlockExecutionContext.GetBlobBaseFee` throws `OverflowException` at `i = 146` (block execution aborts).
  - `reth`: `calc_blob_fee` returns `u128` (`<= 2^128 - 1`), storing wrong slot `0`.
- **Divergence claim:** State root / block validity diverges across `[ethrex, nethermind, reth]` vs `[geth, besu, erigon]`.

#### Vector F3: `811,346,079` (256-bit valid output, `erigon` `AddOverflow` — `2-vs-4` split)

- **Pre-state:** Same contract and EOA; Prague/Osaka header with `excess_blob_gas = 0x305c289f` (`811,346,079`), `baseFeeUpdateFraction = 5,007,716`.
- **Trigger:** Same tx as F1/F2.
- **Per-client expected outcome:**
  - `geth`, `besu`: compute exact 234-bit `blob_base_fee` and store it in slot `0`.
  - `erigon`: `FakeExponential` overflows `output.AddOverflow` at `i = 235` -> `NewEVMBlockContext` panics (`state_test_util.go` returns error).
  - `ethrex`: `LEVM` returns `Err(FakeExponentialError::CheckedMul)`.
  - `nethermind`: throws `OverflowException`.
  - `reth`: stores `u128`-bounded value (`<= u128::MAX`).
- **Divergence claim:** `splits: [erigon, ethrex, nethermind, reth]` diverge from `geth`/`besu` even though the exact EIP-4844 result fits in a 256-bit `U256` word.

#### Vector F4: `900,000,000` (`items/089/fixture/test_second_overflow.json`, `> 2^256 - 1`)

- **Pre-state:** `items/089/fixture/test_second_overflow.json` (`currentExcessBlobGas = 0x35a4e900`, contract `0x4a5f5500` at `0x1000...1000`).
- **Trigger:** Non-blob tx calling `0x1000...1000`.
- **Per-client expected outcome:**
  - `geth`: executes tx, truncates `opBlobBaseFee` mod `2^256`, stores `0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d`.
  - `besu`: `Wei.of(BigInteger)` throws uncaught `IllegalArgumentException` before tx execution.
  - `erigon`: `AddOverflow` at `i = 112` -> panic/error.
  - `ethrex`: `LEVM` returns `Err(FakeExponentialError::CheckedMul)` at `i = 81`.
  - `nethermind`: `BlockExecutionContext.GetBlobBaseFee` throws `OverflowException` at `i = 81`.
  - `reth`: `calc_blob_fee` returns `<= u128::MAX`, storing wrong value in slot `0`.
- **Divergence claim:** Multi-way split across all six clients (note: pending live 6-client differential execution on the 2026-12-13 binaries).

#### Vector F5: Osaka `EIP-7918` `calc_excess_blob_gas` at `parent_excess_blob_gas = 726,237,415`

- **Pre-state:** Osaka block whose parent has `excess_blob_gas = 726,237,415`, `blob_gas_used = 786,432` (6 blobs), `base_fee_per_gas = 1`.
- **Trigger:** Header validation of `excess_blob_gas`.
- **Per-client expected outcome:** `ethrex` (`block.rs:1096`) converts overflow to `0` via `.unwrap_or_default()`, taking the `EIP-7918` reserve branch and expecting `726,237,415 + 262,144 = 726,499,559`, whereas `geth`, `besu`, `erigon`, `nethermind`, and `evm2-eest` compute `726,237,415 + 786,432 - 786,432 = 726,237,415`.
- **Divergence claim:** Header `excess_blob_gas` validation splits `ethrex` from the other clients under Osaka.

## Conclusion

On the **2026-12-13** client pins, the second-regime `fake_exponential` divergence (`impact: synthetic-state`, `splits: [erigon, ethrex, nethermind, reth]`) remains **active**, with important updates across four clients compared to the May 2026 review:

1. **`evm2` / `reth`:** `reth` (`v2.12.1-116`) replaced `revm` with `evm2` (`v1.0.0`), which delegates `blob_basefee` to `alloy-eips` `2.8.0`'s `BlobParams::calc_blob_fee -> u128`. While `evm2` has no internal `fake_exponential`, the `u128` return ceiling keeps `reth` divergent starting at `excess_blob_gas = 444,298,781` (Prague/Osaka `5,007,716`).
2. **`erigon`:** Fixed its bit-255 `Sign()` loop bug (`!numeratorAccum.IsZero()`) and updated `FakeExponential` to return `(uint256.Int, bool)`. Because `MulDivOverflow` uses 512-bit intermediates, `erigon` stays exact through `811,346,078` before `AddOverflow` triggers at `811,346,079` (`NewEVMBlockContext` panics).
3. **`ethrex`:** Corrected May 2026's conflation of two callers: `LEVM` block/tx execution (`get_base_fee_per_blob_gas`) propagates `Err(FakeExponentialError::CheckedMul)` starting at `726,237,415` (rejecting the block/tx rather than returning `0`), whereas `calculate_base_fee_per_blob_gas` (`.unwrap_or_default() -> 0`) is used by payload building, LStar burned fees, and **Osaka `calc_excess_blob_gas`**, creating an additional `EIP-7918` divergence at `>= 726,237,415`.
4. **`nethermind`:** Corrected May 2026's claim that `UInt256.MaxValue` reaches `BLOBBASEFEE`: `BlockExecutionContext.GetBlobBaseFee` checks `!TryCalculateFeePerBlobGas(...)` and throws `OverflowException` starting at `726,237,415` (aborting block processing).
5. **`geth` & `besu`:** Agree on the exact EIP-4844 result through `888,597,561` (`<= 2^256 - 1`), and split from each other starting at `888,597,562` (`> 2^256 - 1`, including `900,000,000`), where `geth` truncates `BLOBBASEFEE` mod `2^256` on non-blob txs while `besu` throws `IllegalArgumentException` in `Wei.of`.

Next step: execute differential fuzz vectors F1–F5 against live 2026-12-13 client binaries in the fuzzing pipeline to advance from `status: source-code-reviewed` to `status: fuzzed`.
