---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: []
eips: [EIP-4844, EIP-7516, EIP-7691, EIP-7840]
splits: [reth]
# main_md_summary: reth/alloy-eips calc_blob_fee still capped at u128 (444.3M excess_blob_gas ceiling); May 2026 revm 284.3M intermediate wrap replaced by evm2 + alloy-eips 2.8.0
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 45b: Blob tx (type-3) base-fee interaction — `fake_exponential` u128 overflow

## Summary

**2026-12-14 re-verification (2026-12-13 pins): divergence STILL ACTIVE with shifted threshold (`splits: [reth]`, `impact: custom-chain`).**

In May 2026, `reth` used `bluealloy/revm` (`bd898624`), whose `fake_exponential` (`vendor/revm/crates/context/interface/src/block/blob.rs:83-100`) used unchecked `u128` arithmetic. Its Taylor-series intermediate product `numerator_accum * numerator` silently wrapped `u128` starting at `excess_blob_gas = 284,284,039` under Prague/Osaka `UpdateFraction = 5,007,716` (`192,204,553` under Cancun `3,338,477`), even though the true result at `284,284,039` (`4,513,890,120,847,598,646,169,468`) fits in 82 bits. A candidate fix (`items/045b/fix_fake_exponential_revm.patch`) widened the loop to `U256` and saturated back to `u128`.

On the **2026-12-13** pins (`reth` `v2.12.1-116-g633973fb04` having replaced `revm` with `alloy-rs/evm2` `v1.0.0`):

1. **`evm2` delegates `blob_basefee` to the host (`alloy-eips`).** `vendor/evm2/crates/evm2/` no longer implements `fake_exponential` or `calc_blob_gasprice` at all; `BlockEnvExt.blob_basefee` (`crates/evm2/src/evm/env.rs:77`) is a `U256` supplied by the caller, and `op::BLOBBASEFEE` (`crates/evm2/src/interpreter/instructions/block.rs:81`) reads it directly. Both `reth` (`vendor/reth/crates/ethereum/evm/src/convert.rs:118-123`) and `evm2-eest` (`vendor/evm2/crates/eest/src/execute.rs:557-562`, `blockchaintest/execute.rs:1106-1109`) populate `blob_basefee` via `alloy_eips::eip7840::BlobParams::calc_blob_fee(excess_blob_gas)` (`alloy-eips = "2.8.0"` in `vendor/reth/Cargo.lock:291-292`, `"2.7.0"` in `vendor/evm2/Cargo.lock:169-170`).
2. **Intermediate `284,284,039` wrap remediated upstream, but `u128` output ceiling remains.** Upstream `alloy-rs/alloy` fixed intermediate `fake_exponential` overflow in `alloy-eips` v2.3.0 (`PR #3961`, `fix(eips): avoid fake exponential overflow`) and v2.4.0 (`PR #4526`, `perf(eips): compute fake exponential in u128`). *(Note: external `alloy-eips` 2.7.0/2.8.0 `.rs` sources are not cached on disk in this sandbox.)* Crucially, `BlobParams::calc_blob_fee` **still returns `u128`** — proven directly by `U256::from(params.calc_blob_fee(...))`, `vendor/reth/crates/ethereum/evm/src/lib.rs:601,618`, and `vendor/reth/crates/rpc/rpc-eth-types/src/fee_history.rs:380,398`. Once the true `blob_base_fee` exceeds `u128::MAX = 2^128 - 1` (**`excess_blob_gas >= 444,298,781`** under Prague/Osaka `5,007,716`, or `>= 296,199,158` under Cancun `3,338,477`), `reth` cannot represent the true `> 128`-bit fee, whereas all five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) compute exact 129–209-bit blob base fees cleanly up to `excess_blob_gas = 726,237,414`.
3. **Additional `reth` payload-builder `u64` narrowing.** `EthEvmEnv::block_blob_base_fee()` (`vendor/reth/crates/ethereum/evm/src/lib.rs:156-158`) saturates `self.block.blob_basefee` to `u64` for `BestTransactionsAttributes` (`vendor/reth/crates/ethereum/payload/src/lib.rs:224,242`).

`impact: custom-chain` remains unchanged: organically pushing `excess_blob_gas` to `284M` or `444.3M` under EIP-4844's exponential fee schedule requires astronomical ETH burn, whereas custom chains, devnets, and EF state tests can set `excess_blob_gas` directly in genesis/header/env.

## Question

For an `excess_blob_gas` large enough that EIP-4844's Taylor-series `fake_exponential` intermediate product (`numerator_accum * numerator`) or final result exceeds `u128::MAX = 2^128 - 1 ≈ 3.40e38` (and comparing up to 256-bit limits across all six clients):

1. On the 2026-12-13 pins, does `reth` / `evm2` (via `alloy-eips` `2.8.0` / `2.7.0`) still compute a wrong `blob_base_fee` at `excess_blob_gas = 284,284,039`, or does the divergence shift to the `u128::MAX` output ceiling (`444,298,781` under Prague/Osaka `UpdateFraction = 5,007,716`)?
2. How do all five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) compare at `284,284,039`, `444,298,781`, and their own 256-bit overflow thresholds?
3. Does the `reth` `u128` ceiling still produce an admit-on-`reth` / reject-on-others type-3 tx split and divergent `BLOBBASEFEE` (`0x4a`) state roots in a single block?
4. Is the threshold reachable on canonical mainnet, or only on custom chains, testnets, and state-test fixtures?

Normative references in `vendor/EIPs/EIPS/`:
- `eip-4844.md:86-94, 176-181`: `fake_exponential(MIN_BASE_FEE_PER_BLOB_GAS, header.excess_blob_gas, BLOB_BASE_FEE_UPDATE_FRACTION)` using arbitrary-precision integers.
- `eip-7516.md` & `eip-7691.md` & `eip-7840.md`: `BLOBBASEFEE` (`0x4a`) pushes `get_base_fee_per_blob_gas(header)` (`256`-bit EVM stack word); Prague/Osaka `BLOB_BASE_FEE_UPDATE_FRACTION = 5_007_716`.

## Hypotheses

- **H1 (Historical May 2026 `revm` intermediate `u128` wrap — remediated by `evm2` + `alloy-eips`).** Legacy `revm`'s `fake_exponential` (`vendor/revm/crates/context/interface/src/block/blob.rs:83-100`) silently wrapped `u128` intermediates at `excess_blob_gas = 284,284,039` (`UpdateFraction = 5,007,716`). Switching `reth` to `evm2` + `alloy-eips 2.8.0` removes `revm` and remediates the `284,284,039` intermediate wrap.
- **H2 (2026-12-13 `reth` / `alloy-eips` `u128` output ceiling — active at `444,298,781`).** `BlobParams::calc_blob_fee` still returns `u128`, capping `reth`'s `BlockEnvExt.blob_basefee` at `<= u128::MAX` starting at `excess_blob_gas = 444,298,781` (where true `blob_base_fee` is 129 bits), while all five other clients remain exact up to `726,237,414`.
- **H3 (Higher 256-bit overflow ladder across `ethrex`, `nethermind`, `erigon`, `besu`, `geth`).** Above `444,298,781`, fixed-width 256-bit clients hit their own overflow limits at distinct thresholds (`726,237,415` for `ethrex`/`nethermind`, `811,346,079` for `erigon`), while `geth` and `besu` remain exact through `2^256 - 1` (`888,597,561`).
- **H4 (Block-execution split).** At `excess_blob_gas >= 444,298,781`, both (a) a non-blob tx executing `BLOBBASEFEE; PUSH0; SSTORE` and (b) a type-3 blob tx with `max_fee_per_blob_gas = u128::MAX` produce divergent state roots / block validity between `reth` and the five other clients.
- **H5 (Reachability).** Exponential fee growth (`e^(excess / update_fraction)`) makes organic mainnet reachability astronomically impossible; custom chains, testnets, and state-test fixtures remain directly affected.
- **H6 (Osaka / BPO schedule invariance for Prague/Osaka base schedule).** Osaka inherits Prague's `UpdateFraction = 5,007,716` across all six clients, so the `284,284,039` (historical) and `444,298,781` (live `u128` ceiling) thresholds are unchanged under Osaka before BPO1+ overrides.

## Findings

### geth

`vendor/go-ethereum/consensus/misc/eip4844/eip4844.go:46-48, 225-238` is unchanged on `v1.17.11-40-gd8087aba2`:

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

- `*big.Int` cannot overflow internally or on return; `fakeExponential` computes the exact EIP-4844 value for all `uint64` inputs (H2/H3 ✓).
- `vendor/go-ethereum/params/config.go:248-282` sets `DefaultPragueBlobConfig` (`Target: 6, Max: 9, UpdateFraction: 5007716`), and `params/chainspecs/{mainnet,sepolia,hoodi,bloatnet}.json` preserve `5007716` into Osaka (until BPO1 `8346193`, BPO2 `11684671`, etc.). H6 ✓.
- At `excess_blob_gas >= 888,597,562` (where true `blob_base_fee >= 2^256`), `opBlobBaseFee` (`vendor/go-ethereum/core/vm/eips.go:286-289`) executes `scope.Stack.get().SetFromBig(evm.Context.BlobBaseFee)` and discards the overflow bool, silently truncating mod `2^256`.

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/feemarket/BlobFeeMarket.java:47-74` is unchanged on `main-rel-v26.12.0-1-g2e4ba6ee8a`:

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

- `BigInteger` computes the exact value with zero intermediate overflow (H2/H3 ✓).
- `blobGasPricePerGas` (`BlobFeeMarket.java:49-51`) wraps the result in `Wei.of(...)` (`datatypes/src/main/java/org/hyperledger/besu/datatypes/Wei.java:50-52` -> `UInt256.valueOf(v)`), which is exact through `2^256 - 1` (`excess <= 888,597,561`) and throws an uncaught `IllegalArgumentException` at `excess_blob_gas >= 888,597,562` (`AbstractBlockProcessor.java:221`).
- `BlobSchedule.PRAGUE_DEFAULT` (`vendor/besu/config/src/main/java/org/hyperledger/besu/config/BlobSchedule.java:27`) uses `5007716`, inherited by Osaka (`MainnetProtocolSpecs.java`). H6 ✓.
- `BlobBaseFeeOperation` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/operation/BlobBaseFeeOperation.java:34-38`) pushes `frame.getBlobGasPrice().toBytes()`.

### erigon

`vendor/erigon/execution/protocol/misc/eip4844.go:85-107, 156-174` on `v3.8.3-1605-gdc2e58c41e` was **updated** since May 2026:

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

- Signature changed from `(uint256.Int, error)` to `(uint256.Int, bool)`, and the loop guard changed from `numeratorAccum.Sign() > 0` to `!numeratorAccum.IsZero()` (fixing a historical bit-255 loop termination bug; unit-tested in `eip4844_test.go:72-75`).
- Because `uint256.MulDivOverflow` evaluates the product `(numeratorAccum * numerator)` in 512 bits before dividing by `divisor`, erigon avoids the 256-bit intermediate product overflow that stops `ethrex` and `nethermind` at `726,237,415`.
- Erigon computes exact values up to **`excess_blob_gas = 811,346,078`** (234-bit output) and overflows `output.AddOverflow` at **`excess_blob_gas = 811,346,079`** (`i = 235`), explicitly pinned by `TestFakeExponentialOverflowThreshold` (`vendor/erigon/execution/protocol/misc/eip4844_test.go:77-83`).
- On overflow, `GetBlobGasPrice` (`eip4844.go:156-162`) returns an error and `NewEVMBlockContext` (`vendor/erigon/execution/protocol/evm.go:65-68`) executes **`panic(err)`**. `opBlobBaseFee` (`execution/vm/eips.go:306-310`) pushes `evm.Context.BlobBaseFee`.
- Prague/Osaka `UpdateFraction = 5007716` (`execution/chain/spec/chainspecs/mainnet.json:36`). H2/H3/H6 ✓.

### evm2

**Historical May 2026 (`revm` `bd898624`):** `vendor/revm/crates/context/interface/src/block/blob.rs:83-100` computed `fake_exponential` in raw unchecked `u128`, wrapping `numerator_accum * numerator` silently at `excess_blob_gas = 284,284,039` (`5,007,716` fraction) to `2,232,503,661,301,042,500,055,690` instead of `4,513,890,120,847,598,646,169,468`.

**2026-12-13 pins (`vendor/evm2` `v1.0.0` + `vendor/reth` `v2.12.1-116-g633973fb04`):**

1. **`evm2` core does not compute `fake_exponential`.** `vendor/evm2/crates/evm2/src/evm/env.rs:77` stores `pub blob_basefee: U256` in `BlockEnvExt`, `op::BLOBBASEFEE` (`crates/evm2/src/interpreter/instructions/block.rs:81`) executes `*out = cx.state.host().block_env().blob_basefee;`, and `eip4844.rs:52,97` validates `max_fee_per_blob_gas < req.host.block.blob_basefee` and charges `blob_gas_cost * req.host.block.blob_basefee`.
2. **Host computation delegates to `alloy-eips` `BlobParams::calc_blob_fee -> u128`.**
   - `vendor/reth/crates/ethereum/evm/src/convert.rs:71-123` (`block_env_with_blob_params`, `payload_block_env`):
     ```rust
     // vendor/reth/crates/ethereum/evm/src/convert.rs:118-123
     fn blob_basefee(excess_blob_gas: Option<u64>, blob_params: Option<BlobParams>) -> U256 {
         excess_blob_gas
             .zip(blob_params)
             .map(|(excess_blob_gas, params)| U256::from(params.calc_blob_fee(excess_blob_gas)))
             .unwrap_or_default()
     }
     ```
   - `vendor/evm2/crates/eest/src/execute.rs:557-562` and `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:1106-1109` (`U256::from(params.calc_blob_fee(...))`) and `vendor/evm2/crates/cli/src/replay_bench.rs:628` call the same `alloy_eips::eip7840::BlobParams::calc_blob_fee`.
   - `vendor/reth/Cargo.lock:291-292` pins `alloy-eips = "2.8.0"`, and `vendor/evm2/Cargo.lock:169-170` pins `alloy-eips = "2.7.0"`. (External `alloy-eips` crate sources are not cached on disk in this sandbox.)
3. **Remediated at `284,284,039`, still capped at `u128::MAX` (`444,298,781`).**
   - Upstream `alloy-rs/alloy` merged `PR #3961` (`fix(eips): avoid fake exponential overflow` in `v2.3.0`) and `PR #4526` (`perf(eips): compute fake exponential in u128` in `v2.4.0`), remediating the intermediate `u128` wrap at `excess_blob_gas = 284,284,039` (where the true 82-bit result fits in `u128`).
   - However, `BlobParams::calc_blob_fee` **still returns `u128`**, proven directly on disk by `U256::from(params.calc_blob_fee(...))` (`convert.rs:121`), `test_evm_env_for_header_uses_chain_blob_params` (`vendor/reth/crates/ethereum/evm/src/lib.rs:601,618`), `FeeHistoryEntry::next_block_blob_fee(&self) -> Option<u128>` (`vendor/reth/crates/rpc/rpc-eth-types/src/fee_history.rs:380,398`), and `build_receipt` (`receipt.rs:29`).
   - Consequently, for any `excess_blob_gas >= 444,298,781` (Prague/Osaka `5,007,716`) or `>= 296,199,158` (Cancun `3,338,477`), where the true `blob_base_fee` is `>= 2^128`, `reth` is strictly capped inside `u128` (`<= u128::MAX`) and diverges from all five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`). H1 ✓, H2 ✓.
4. **Additional `u64` truncation in `EthEvmEnv::block_blob_base_fee`.** `vendor/reth/crates/ethereum/evm/src/lib.rs:156-158` returns `self.block.blob_basefee.saturating_to::<u64>()`, capping payload-builder / txpool `BestTransactionsAttributes` (`vendor/reth/crates/ethereum/payload/src/lib.rs:224,242`) at `u64::MAX` (`excess >= 221,394,405`).

### ethrex

`vendor/ethrex/crates/common/types/block.rs:641-718` on `v33.0.0-149-g7d85e3fe8` (moved from `476-524` in May 2026):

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
    let mut numerator_accum = factor
        .checked_mul(denominator_u256)
        .ok_or(FakeExponentialError::CheckedMul)?;
    let mut denominator_by_i = denominator_u256;
    {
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
}
```

- Exact at `284,284,039` (82 bits) and `444,298,781` (129 bits), matching `geth`/`besu`/`erigon`/`nethermind` (H2 ✓).
- Under Prague/Osaka `5,007,716` (`crates/common/types/genesis.rs:183-197`), `numerator_accum.checked_mul(numerator)` overflows 256 bits at **`excess_blob_gas = 726,237,415`** (`i = 146`, where `output / denominator` is ~210 bits), returning `Err(FakeExponentialError::CheckedMul)`.
- `LEVM::execute_block` (`crates/vm/backends/levm/mod.rs:11983-11984`) calls `get_base_fee_per_blob_gas(block.header.excess_blob_gas, &evm_config)?` (`crates/vm/levm/src/utils.rs:141-154`), rejecting the block on overflow; `op_blobbasefee` (`crates/vm/levm/src/opcode_handlers/block.rs:240-252` and `tco_dispatch.rs:1999-2013`) pushes `vm.env.base_blob_fee_per_gas`. (Meanwhile `calculate_base_fee_per_blob_gas` at `block.rs:641-652` collapses `Err` to `U256::zero()` via `.unwrap_or_default()`.)

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:74-146` on `2.4.0-preview-g73e998f1ba` (moved from `51-94` in May 2026; adds `FeePerBlobGasMemo` cache and a `factor == UInt256.One` fast path):

```csharp
// vendor/nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs:102-142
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

- Exact at `284,284,039` and `444,298,781` (H2 ✓).
- Hits `UInt256.MultiplyOverflow(accumulator, num, ...)` at the exact same 256-bit threshold as `ethrex`: **`excess_blob_gas = 726,237,415`** under Prague/Osaka `5,007,716` (`18_Prague.cs:23`, inherited by `19_Osaka.cs:8`). On overflow, `TryCalculateFeePerBlobGas` returns `false` (`feePerBlobGas = UInt256.MaxValue`), and `BlockExecutionContext.GetBlobBaseFee` (`BlockExecutionContext.cs:63-68`) throws `OverflowException("Blob gas price calculation led to overflow.")`. `InstructionBlobBaseFee` (`Instructions/EvmInstructions.Environment.cs:451-465`) pushes `context.BlobBaseFee`.

## Cross-reference table

All Prague/Osaka thresholds below use `factor = 1`, `UpdateFraction = 5,007,716` (inherited by Osaka across all six clients; H6 ✓):

| Client | Accumulator / return type | `excess = 284,284,039` (82b truth: `4.51389e24`) | `excess = 444,298,781` (129b truth: `3.40282e38 > u128::MAX`) | First divergence / overflow threshold (`excess_blob_gas`) | Behaviour at own overflow threshold |
|---|---|---|---|---|---|
| **geth** | `*big.Int` / `uint256` stack | Exact (`0x3bbda7948f00dc18b8f7c`) ✓ | Exact (`0x10000000cbdb87ff85ab66dbce07f2db8`) ✓ | `888,597,562` (`>= 2^256`) | `opBlobBaseFee` truncates mod `2^256` (`SetFromBig`) |
| **besu** | `BigInteger` / `Wei` (`UInt256`) | Exact ✓ | Exact ✓ | `888,597,562` (`>= 2^256`) | `Wei.of` throws `IllegalArgumentException` |
| **erigon** | `uint256.Int` (`512b` `MulDivOverflow`) | Exact ✓ | Exact ✓ | `811,346,079` (`AddOverflow` at `i=235`, 234b truth) | `NewEVMBlockContext` calls `panic(err)` |
| **evm2 / reth** | `alloy-eips 2.8.0` `calc_blob_fee -> u128` | Remediated in `alloy-eips` (`v2.3.0+`; legacy `revm` wrapped to `2.23250e24`) | **Capped in `u128` (`<= 2^128 - 1`)** ✗ | **`444,298,781`** (`> u128::MAX`; `block_blob_base_fee` caps at `u64::MAX` at `221,394,405`) | Returns `<= u128::MAX` (`BLOBBASEFEE` & blob fee check wrong) |
| **ethrex** | `U256` + `checked_mul`/`add`/`div` | Exact ✓ | Exact ✓ | `726,237,415` (`checked_mul` at `i=146`, 210b truth) | `LEVM::execute_block` rejects block (`FakeExponentialError`) |
| **nethermind** | `UInt256` + `MultiplyOverflow`/`AddOverflow` | Exact ✓ | Exact ✓ | `726,237,415` (`MultiplyOverflow` at `i=146`, 210b truth) | `BlockExecutionContext.GetBlobBaseFee` throws `OverflowException` |

## Empirical tests

### 1. Historical May 2026 probes & state-test fixture (`excess_blob_gas = 284,284,039`)

- Fixture `items/045b/blobbasefee_divergence.json`:
  - `env.currentExcessBlobGas = 0x10f1d487` (`284,284,039`), Prague `baseFeeUpdateFraction = 0x4c6964` (`5,007,716`).
  - Contract `0x000000000000000000000000000000000000c0de` with bytecode `4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`).
  - May 2026 results: `geth`, `ethrex`, `nethermind`, `erigon` produced `0x03bbda7948f00dc18b8f7c` (`4,513,890,120,847,598,646,169,468`); legacy `revm` (`items/045b/src/bin/revm_exec.rs`, `threshold.rs`) produced `0x1d8c0441779f6484bb28a` (`2,232,503,661,301,042,500,055,690`).
- **2026-12-14 re-run of `items/045b/Cargo.toml` probe (`cargo run --offline --manifest-path items/045b/Cargo.toml --bin revm_exec`):**
  - Exited with `error: no matching package named revm-context-interface found` (and targets legacy `revm-context-interface = "16.0.0"`, no longer used by `reth`).
- **2026-12-14 re-run of `items/045b/estimate_cost.py` (`python3 items/045b/estimate_cost.py`):**
  - Executed cleanly (`exit 0`). Note that `estimate_cost.py` uses Cancun `BLOB_BASE_FEE_UPDATE_FRACTION = 3_338_477` and `TARGET = 3`, reporting `55.4012 ETH` cumulative cost at `100,000,000`, `1.599e+08 ETH` at `150,000,000`, and `>1e15 ETH (astronomical)` at `284,284,039`. Under Prague/Osaka `5,007,716` up to `444,298,781`, the cumulative cost is similarly astronomical (`> 1e15 ETH`).

### 2. 2026-12-14 unit-test & Python exact-threshold verification

- **`geth` (`cd vendor/go-ethereum && go test ./consensus/misc/eip4844 -run TestFakeExponential -v`):**
  - `PASS` (`0.009s`, `go1.26.10`).
- **`erigon` (`cd vendor/erigon && GOTOOLCHAIN=local go test ./execution/protocol/misc -run "TestFakeExponential|TestGetBlobGasPrice" -v`):**
  - Failed to run in sandbox because `vendor/erigon/go.mod` requires `go >= 1.27.4` while sandbox provides `go1.26.10`; source inspection confirms `TestFakeExponentialOverflowThreshold` pins `811,346,078` ok / `811,346,079` overflow (`vendor/erigon/execution/protocol/misc/eip4844_test.go:78-83`).
- **Python arbitrary-precision verification (run 2026-12-14 against `UpdateFraction = 5,007,716`):**
  - `x = 284,284,039 (0x10f1d487)`: exact = `4,513,890,120,847,598,646,169,468` (82 bits, `0x3bbda7948f00dc18b8f7c`); legacy `u128` wrap = `2,232,503,661,301,042,500,055,690`.
  - `x = 444,298,780 (0x1a7b761c)`: exact = `340,282,299,990,988,936,369,579,685,675,873,524,818` (128 bits, `<= u128::MAX`).
  - `x = 444,298,781 (0x1a7b761d)`: exact = `340,282,367,930,392,127,163,462,355,603,498,675,640` (129 bits, `0x10000000cbdb87ff85ab66dbce07f2db8` > `u128::MAX`).
  - `x = 726,237,414 (0x2b4980e6)`: exact = `961578950919035896645235727215044357863200894583656484505639689` (210 bits); `x = 726,237,415` triggers 256-bit `accumulator * numerator` overflow at `i = 146` (`ethrex` / `nethermind`).
  - `x = 811,346,078 (0x305c289e)`: exact (234 bits); `x = 811,346,079` triggers 256-bit `output + accumulator` overflow at `i = 235` (`erigon`).
  - `x = 888,597,561 (0x34f6ec39)`: exact (256 bits); `x = 888,597,562` crosses `2^256` (`besu` throws `IllegalArgumentException`, `geth` `BLOBBASEFEE` wraps mod `2^256`).

### 3. Fuzzing vectors (executable PoC specifications)

#### Vector F1 (historical May 2026 `revm` intermediate wrap — expected aligned on 2026-12-13 pins)

- **Pre-state:** Contract `0x000000000000000000000000000000000000c0de` with code `0x4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`); EOA sender `0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b` with balance `1e18` wei and nonce `0`. Prague block header with `excess_blob_gas = 284,284,039` (`0x10f1d487`) and `baseFeeUpdateFraction = 5,007,716`.
- **Trigger:** Legacy/EIP-1559 tx from EOA to `0x...c0de` with empty calldata, `gas_limit = 500,000`.
- **Per-client outcome:** `geth`, `besu`, `erigon`, `ethrex`, `nethermind`, and `reth` (via `evm2` + `alloy-eips 2.8.0`, per upstream PRs `#3961`/`#4526`) all write `0x03bbda7948f00dc18b8f7c` (`4,513,890,120,847,598,646,169,468`) to slot `0`. (Historical `revm` `bd898624` wrote `0x1d8c0441779f6484bb28a`.)
- **Divergence claim:** None on 2026-12-13 pins (pending differential execution of `alloy-eips 2.8.0` binary in a networked harness).

#### Vector F2 (2026-12-13 `reth` / `alloy-eips` `calc_blob_fee` `u128` output ceiling — 1-vs-5 split)

- **Pre-state:** Same contract `0x...c0de` (`0x4a5f5500`) and EOA sender with balance `10^46` wei (sufficient for `blob_gas * max_fee_per_blob_gas` if sending a type-3 tx) and nonce `0`. Prague/Osaka block header with `excess_blob_gas = 444,298,781` (`0x1a7b761d`), `baseFeeUpdateFraction = 5,007,716`.
- **Trigger (variant F2a — `BLOBBASEFEE` opcode):** Any non-blob tx calling `0x...c0de` with empty calldata, `gas_limit = 500,000`.
- **Trigger (variant F2b — type-3 blob tx admission):** Type-3 tx with `1` blob (`blob_gas = 131,072`) and `max_fee_per_blob_gas = 0xffffffffffffffffffffffffffffffff` (`u128::MAX`).
- **Per-client outcome:**
  - `geth`, `besu`, `erigon`, `ethrex`, `nethermind`: compute exact 129-bit `blob_base_fee = 0x10000000cbdb87ff85ab66dbce07f2db8` (`340,282,367,930,392,127,163,462,355,603,498,675,640 > u128::MAX`). In **F2a**, all five write `0x10000000cbdb87ff85ab66dbce07f2db8` to slot `0`. In **F2b**, all five **reject** the type-3 tx because `max_fee_per_blob_gas < blob_base_fee`.
  - `reth` (`evm2` `v1.0.0` + `alloy-eips` `2.8.0`): `BlobParams::calc_blob_fee` returns a `u128` (`<= 0xffffffffffffffffffffffffffffffff`). In **F2a**, slot `0` receives a value `<= u128::MAX` (`!= 0x10000000cbdb87ff85ab66dbce07f2db8`). In **F2b**, `max_fee_per_blob_gas >= blob_basefee` passes (`u128::MAX >= u128`) and the invalid type-3 tx is **admitted**.
- **Divergence claim:** State root (and receipts root / block validity in F2b) diverges between `reth` and all five other clients (`splits: [reth]`).

## Conclusion

On the **2026-12-13** pins, `reth`'s migration from `bluealloy/revm` to `alloy-rs/evm2` `v1.0.0` + `alloy-eips` `2.8.0` **remediated** the May 2026 `revm` intermediate `u128` wrap at `excess_blob_gas = 284,284,039`, and `erigon` independently fixed its bit-255 `FakeExponential` loop termination bug. **However, `reth` remains a 1-vs-5 consensus splitter (`splits: [reth]`) on `fake_exponential` / `calc_blob_fee` `u128` overflow:** `BlobParams::calc_blob_fee` still returns `u128`, capping `reth`'s `BlockEnvExt.blob_basefee` at `u128::MAX = 2^128 - 1` once `excess_blob_gas >= 444,298,781` (Prague/Osaka `UpdateFraction = 5,007,716`), while all five other clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) remain exact through `excess_blob_gas = 726,237,414` (where `ethrex`/`nethermind` hit 256-bit `checked_mul`/`MultiplyOverflow`, followed by `erigon` at `811,346,079` and `besu`/`geth` at `888,597,562`).

**`impact: custom-chain`** is preserved (not `mainnet-*`): reaching `444.3M` `excess_blob_gas` organically on mainnet is prevented by EIP-4844's exponential fee curve (exceeding `10^15 ETH` far below the threshold), whereas custom chains, devnets, and EF state tests set `excess_blob_gas` directly. Differential execution of Vector F2 in a full 6-client runner remains pending (`status: source-code-reviewed`).
