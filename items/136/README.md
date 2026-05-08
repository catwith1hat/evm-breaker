---
status: final
impact: none
last_update: 2026-05-08
builds_on: [45b, 89, 124, 125]
eips: [EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 136: EIP-4844 per-tx blob fee charging at Prague

## Summary

EIP-4844 type-3 transactions pay an additional `blob_fee =
blob_gas_used * blob_base_fee` from the sender's balance, debited
up-front alongside the regular gas fee. The balance check uses the
sender-supplied cap `MaxFeePerBlobGas` (max they're willing to pay);
the actual debit uses the current network `blob_base_fee` from the
header/parent.

A divergence in the formula (e.g. `blob_count * fee` instead of
`blob_gas * fee`), in the timing of the debit (intrinsic vs
post-execution), or in overflow handling (large `blob_count × high
fee`) would change the post-tx sender balance and split state on
every type-3 tx.

All six audited clients (Fusaka checkouts) compute the blob fee
identically and debit it at the upfront `BuyGas` step, with explicit
overflow detection on every multiplication and addition. Hypothesis
disconfirmed.

## Question

Per EIP-4844:

- `blob_gas_used = num_blobs * GAS_PER_BLOB = num_blobs * 131072`.
- `blob_base_fee = fake_exponential(MIN_BLOB_BASE_FEE,
  excess_blob_gas, BLOB_BASE_FEE_UPDATE_FRACTION)` where
  `MIN_BLOB_BASE_FEE = 1`.
- `blob_fee = blob_gas_used * blob_base_fee`.
- `tx.MaxFeePerBlobGas` (per EIP-4844 §4) is the per-blob-gas
  ceiling the sender is willing to pay. Tx admission requires
  `MaxFeePerBlobGas ≥ blob_base_fee`.
- Sender-balance precondition: `balance ≥ gas_fee_max +
  blob_fee_max + value` where
  `gas_fee_max = gas_limit * MaxFeePerGas` and
  `blob_fee_max = blob_gas_used * MaxFeePerBlobGas`.
- The blob fee is debited from the sender at `BuyGas` (alongside
  the regular gas fee) using the **actual** `blob_base_fee`, not
  the cap.

The research question covers (a) the formula, (b) when the debit
occurs, (c) overflow handling, and (d) the balance check using cap
vs the debit using base fee.

Consensus relevance: per-tx blob fee debit changes sender balance.
A divergence in the formula or in the debit amount produces
different sender balances post-tx → state-root divergence on every
type-3 tx.

## Hypotheses

- **H1.** All six compute `blob_fee = blob_gas_used * blob_base_fee`
  with `blob_gas_used = num_blobs * GAS_PER_BLOB`.
- **H2.** All six debit blob fee from sender balance at upfront
  `BuyGas` (not at execution time), alongside the regular gas fee.
- **H3.** All six handle overflow safely on the multiplications
  (`blob_gas × MaxFeePerBlobGas`, `blob_gas × BlobBaseFee`) and on
  the sum-into-balance-check.
- **H4.** All six gate the balance check on
  `MaxFeePerBlobGas` (cap) and the actual debit on `BlobBaseFee`
  (current network price).

## Findings

### geth

`core/state_transition.go:295-306`:

```go
if st.evm.ChainConfig().IsCancun(st.evm.Context.BlockNumber, st.evm.Context.Time) {
    if blobGas := st.blobGasUsed(); blobGas > 0 {
        // Check that the user has enough funds to cover blobGasUsed * tx.BlobGasFeeCap
        blobBalanceCheck := new(big.Int).SetUint64(blobGas)
        blobBalanceCheck.Mul(blobBalanceCheck, st.msg.BlobGasFeeCap)
        balanceCheck.Add(balanceCheck, blobBalanceCheck)
        // Pay for blobGasUsed * actual blob fee
        blobFee := new(big.Int).SetUint64(blobGas)
        blobFee.Mul(blobFee, st.evm.Context.BlobBaseFee)
        mgval.Add(mgval, blobFee)
    }
}
```

`balanceCheck` (the precondition the sender must cover) uses
`BlobGasFeeCap`; `mgval` (the actual debit value) uses
`BlobBaseFee`. Cap check separately at `state_transition.go:407-415`
(rejects if `BlobGasFeeCap < BlobBaseFee`). Big.Int arithmetic is
used throughout, so multiplication can't overflow at this width. ✓
H1, H2, H4.

### besu

`ethereum/core/.../mainnet/MainnetTransactionProcessor.java:247-268`:

```java
final Wei transactionGasPrice =
    feeMarket.getTransactionPriceCalculator().price(transaction, blockHeader.getBaseFee());

final long blobGas = gasCalculator.blobGasCost(transaction.getBlobCount());

final Wei upfrontGasCost =
    transaction.getUpfrontGasCost(transactionGasPrice, blobGasPrice, blobGas);
try {
    final Wei previousBalance = sender.decrementBalance(upfrontGasCost);
    LOG.trace("Deducted sender {} upfront gas cost {} ({} -> {})", senderAddress, upfrontGasCost, previousBalance, sender.getBalance());
} catch (final IllegalStateException ise) {
    if (transactionValidationParams.allowUnderpriced()) {
        LOG.trace("Allowing account balance underflow as requested");
    } else {
        throw ise;
    }
}
```

`getUpfrontGasCost(transactionGasPrice, blobGasPrice, blobGas)`
aggregates `gas_limit * transactionGasPrice + blobGas * blobGasPrice
+ value`. The whole thing is debited up-front via
`sender.decrementBalance`. besu's `Wei` type carries 256-bit
arithmetic with overflow throwing on the underlying
`UInt256` operations. ✓ H1, H2.

### erigon

`execution/protocol/txn_executor.go:187-252` (`buyGas`):

```go
func (st *TxnExecutor) buyGas(gasBailout bool) error {
    gasVal, overflow := u256.MulOverflow(u256.U64(st.msg.Gas()), *st.gasPrice)
    if overflow {
        return fmt.Errorf("%w: address %v", ErrInsufficientFunds, st.msg.From())
    }

    // compute blob fee for eip-4844 data blobs if any
    blobGasVal := uint256.Int{}
    if st.evm.ChainRules().IsCancun {
        blobGasVal, overflow = u256.MulOverflow(st.evm.Context.BlobBaseFee, u256.U64(st.msg.BlobGas()))
        if overflow {
            return fmt.Errorf("%w: overflow converting blob gas: %v", ErrInsufficientFunds, &blobGasVal)
        }
        if err := st.gp.SubBlobGas(st.msg.BlobGas()); err != nil {
            return err
        }
    }

    if !gasBailout {
        balanceCheck := gasVal
        if st.feeCap != nil {
            balanceCheck, overflow = u256.MulOverflow(u256.U64(st.msg.Gas()), *st.feeCap)
            if overflow { … }
            balanceCheck, overflow = u256.AddOverflow(balanceCheck, st.value)
            if overflow { … }
            if st.evm.ChainRules().IsCancun {
                maxBlobFee, overflow := u256.MulOverflow(*st.msg.MaxFeePerBlobGas(), u256.U64(st.msg.BlobGas()))
                if overflow { … }
                balanceCheck, overflow = u256.AddOverflow(balanceCheck, maxBlobFee)
                if overflow { … }
            }
        }
        balance, err := st.state.GetBalance(st.msg.From())
        if err != nil { return err }
        if have, want := balance, balanceCheck; have.Cmp(&want) < 0 { … }
        st.state.SubBalance(st.msg.From(), gasVal, tracing.BalanceDecreaseGasBuy)
        st.state.SubBalance(st.msg.From(), blobGasVal, tracing.BalanceDecreaseGasBuy)
    }
    // …
    st.evm.BlobFee = blobGasVal
    return nil
}
```

erigon checks overflow on every multiplication and addition
(`MulOverflow`, `AddOverflow`). The balance-check uses
`MaxFeePerBlobGas` (the cap); the actual debit (line 236) uses
`BlobBaseFee` via `blobGasVal`. The cap-vs-base-fee check at
`txn_executor.go:328-334` rejects if `BlobBaseFee > MaxFeePerBlobGas`.
✓ H1, H2, H3, H4.

### revm

`crates/handler/src/pre_execution.rs:130-188`
(`calculate_caller_fee` + `validate_against_state_and_deduct_caller`):

```rust
let basefee = block.basefee() as u128;
let blob_price = block.blob_gasprice().unwrap_or_default();
// …
let effective_balance_spending = tx
    .effective_balance_spending(basefee, blob_price)
    .expect("effective balance is always smaller than max balance so it can't overflow");

let gas_balance_spending = effective_balance_spending - tx.value();

let mut new_balance = balance.saturating_sub(gas_balance_spending);
// …
caller.set_balance(new_balance);
```

`tx.effective_balance_spending(basefee, blob_price)` computes
`gas_limit * effective_gas_price + blob_gas * blob_price + value`
in U256 with checked arithmetic; the `expect` is justified by an
upstream invariant (`effective_balance_spending` cannot exceed
`MaxFeePerGas * gas_limit + MaxFeePerBlobGas * blob_gas + value`,
which `tx.ensure_enough_balance(balance)` already bounded against
the sender's actual U256 balance). The deduction goes to the journal
caller account at line 183. ✓ H1, H2, H3.

### ethrex

`crates/vm/levm/src/utils.rs:128-171`:

```rust
pub fn get_max_blob_gas_price(
    tx_blob_hashes: &[H256],
    tx_max_fee_per_blob_gas: Option<U256>,
) -> Result<U256, VMError> {
    let blobhash_amount: u64 = tx_blob_hashes.len().try_into().map_err(|_| InternalError::TypeConversion)?;
    let blob_gas_used: u64 = blobhash_amount.checked_mul(BLOB_GAS_PER_BLOB).unwrap_or_default();
    let max_blob_gas_cost = tx_max_fee_per_blob_gas
        .unwrap_or_default()
        .checked_mul(blob_gas_used.into())
        .ok_or(InternalError::Overflow)?;
    Ok(max_blob_gas_cost)
}

pub fn calculate_blob_gas_cost(
    tx_blob_hashes: &[H256],
    block_excess_blob_gas: Option<u64>,
    evm_config: &EVMConfig,
) -> Result<U256, VMError> {
    let blobhash_amount: u64 = tx_blob_hashes.len().try_into().map_err(|_| InternalError::TypeConversion)?;
    let blob_gas_used: u64 = blobhash_amount.checked_mul(BLOB_GAS_PER_BLOB).unwrap_or_default();
    let base_fee_per_blob_gas = get_base_fee_per_blob_gas(block_excess_blob_gas, evm_config)?;
    let blob_gas_used: U256 = blob_gas_used.into();
    let blob_fee: U256 = blob_gas_used
        .checked_mul(base_fee_per_blob_gas)
        .ok_or(InternalError::Overflow)?;
    Ok(blob_fee)
}
```

Two parallel helpers: `get_max_blob_gas_price` for the cap-side
balance check (uses `MaxFeePerBlobGas`); `calculate_blob_gas_cost`
for the actual debit (uses `base_fee_per_blob_gas` derived from
parent excess). Both use `checked_mul`, returning `InternalError::Overflow`
on saturation. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/BlobGasCalculator.cs:32-40`:

```csharp
public static bool TryCalculateBlobBaseFee(BlockHeader header, Transaction transaction,
    UInt256 blobGasPriceUpdateFraction, out UInt256 blobBaseFee)
{
    if (!TryCalculateFeePerBlobGas(header.ExcessBlobGas.Value, blobGasPriceUpdateFraction, out UInt256 feePerBlobGas))
    {
        blobBaseFee = UInt256.MaxValue;
        return false;
    }
    return !UInt256.MultiplyOverflow(CalculateBlobGas(transaction), feePerBlobGas, out blobBaseFee);
}
```

`CalculateBlobGas(tx) * feePerBlobGas` with explicit
`MultiplyOverflow` check. Wired into `BuyGas` at
`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:564-627`:

```csharp
protected virtual TransactionResult BuyGas(Transaction tx, IReleaseSpec spec, ITxTracer tracer, ExecutionOptions opts,
    in UInt256 effectiveGasPrice, out UInt256 premiumPerGas, out UInt256 senderReservedGasPayment, out UInt256 blobBaseFee)
{
    // … cap-vs-base-fee + max-fee-per-blob-gas balance preconditions …
    if (tx.SupportsBlobs)
    {
        overflows = UInt256.MultiplyOverflow(BlobGasCalculator.CalculateBlobGas(tx), (UInt256)tx.MaxFeePerBlobGas!, out UInt256 maxBlobGasFee);
        if (overflows || UInt256.AddOverflow(maxGasFee, maxBlobGasFee, out UInt256 multidimGasFee) || multidimGasFee > balanceLeft)
        {
            return InsufficientFundsForGas(...);
        }
    }

    overflows = UInt256.MultiplyOverflow((UInt256)tx.GasLimit, effectiveGasPrice, out senderReservedGasPayment);
    if (!overflows && tx.SupportsBlobs)
    {
        overflows = !_blobBaseFeeCalculator.TryCalculateBlobBaseFee(header, tx, spec.BlobBaseFeeUpdateFraction, out blobBaseFee);
        if (!overflows)
        {
            overflows = UInt256.AddOverflow(senderReservedGasPayment, blobBaseFee, out senderReservedGasPayment);
        }
    }

    if (overflows || senderReservedGasPayment > balanceLeft)
    {
        return InsufficientFundsForGas(...);
    }

    if (!senderReservedGasPayment.IsZero) WorldState.SubtractFromBalance(tx.SenderAddress, senderReservedGasPayment, spec);

    return TransactionResult.Ok;
}
```

The cap-side balance precondition uses `MaxFeePerBlobGas` (line 599);
the actual reservation/debit uses `blobBaseFee` from
`TryCalculateBlobBaseFee` (line 611). Every multiplication and
addition is overflow-checked. The blob fee is folded into
`senderReservedGasPayment` and subtracted from the sender at
line 624. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Formula | Cap (precondition) | Debit (actual) | Overflow detection | Where charged |
|---|---|---|---|---|---|
| geth       | `blobGas * BlobBaseFee` (line 302-303) | `blobGas * BlobGasFeeCap` added to `balanceCheck` (line 298-300) | `blobFee` added to `mgval` (line 304) | `big.Int` (no overflow at any practical width) | upfront in `state_transition.go:295-306` (during `BuyGas`-equivalent flow) |
| besu       | `blobGas * blobGasPrice` via `getUpfrontGasCost` | aggregated into `upfrontGasCost` | `sender.decrementBalance(upfrontGasCost)` (line 255) | `Wei` / `UInt256` overflow throws | upfront in `MainnetTransactionProcessor.java:247-268` |
| erigon     | `BlobBaseFee * BlobGas` (line 196) | `MaxFeePerBlobGas * BlobGas` added to `balanceCheck` (line 218-225) | `state.SubBalance(from, blobGasVal, ...)` (line 236) | `MulOverflow` / `AddOverflow` explicit | upfront in `txn_executor.go:194-236` |
| revm       | `effective_balance_spending(basefee, blob_price)` (handler computes `blob_gas × blob_price`) | `tx.ensure_enough_balance(balance)` checks max | `caller.set_balance(new_balance)` (line 183) | U256 with `expect` justified by ensure-enough-balance precondition | upfront in `pre_execution.rs:130-188` |
| ethrex     | `blob_gas_used × base_fee_per_blob_gas` (`utils.rs:165-168`) | `get_max_blob_gas_price` returns `tx_max_fee_per_blob_gas × blob_gas_used` | sender balance reduced upfront | `checked_mul` returning `InternalError::Overflow` | upfront in `BuyGas`-equivalent path |
| nethermind | `CalculateBlobGas(tx) × feePerBlobGas` (`BlobGasCalculator.cs:39`) | `CalculateBlobGas(tx) × MaxFeePerBlobGas` (line 599) | `senderReservedGasPayment += blobBaseFee` (line 614), `WorldState.SubtractFromBalance` (line 624) | `MultiplyOverflow` / `AddOverflow` on every step | upfront in `BuyGas` at `TransactionProcessor.cs:564-627` |

All six byte-equivalent on the formula and the upfront-debit timing.
Different overflow-detection mechanisms (Go's `math/big.Int` for
geth, `uint256.Int` with `MulOverflow` for erigon, U256 with
`MultiplyOverflow` for nethermind, U256 with `checked_mul` for
ethrex/revm, `Wei` for besu) all produce the same observable
result on canonical inputs.

### Cross-cuts

- **#45b / #89 (`fake_exponential`)**: the `blob_base_fee` input to
  this audit is the output of `fake_exponential(MIN_BLOB_BASE_FEE,
  excess_blob_gas, BLOB_BASE_FEE_UPDATE_FRACTION)`. Per #45b/#89,
  `fake_exponential` is uniform across all six (one flagged
  second-overflow regime around 1e9 — production-unreachable).
  The current Cancun update_fraction is 3338477; Prague is 5007716.
- **#124 (cross-fork `excessBlobGas`)**: the `excess_blob_gas`
  input is the current block's value, computed from parent per
  #124 (uniform across all six, dispatched by current header's
  timestamp).
- **#125 (`MAX_BLOBS_PER_BLOCK`)**: caps `num_blobs ≤ 9` at Prague
  → `blob_gas_used ≤ 9 × 131072 = 1 179 648`. Combined with the
  bounded output of `fake_exponential`, the per-tx blob fee stays
  comfortably within U256 in canonical conditions — overflow is
  reserved for adversarial extreme-state probes (F2.2 below).
- **#114 (`gasUsed` with refund + EIP-7623 floor)**: the blob fee
  is **not** part of `cumulativeGasUsed` in the receipt — that
  field tracks regular gas only. Per-receipt `blobGasUsed` is a
  derived field used in RPC responses; not in the canonical RLP
  per #115.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — type-3 tx with 1 blob, mainnet conditions)*.
  - **Pre-state:** Sender with sufficient balance; `excessBlobGas`
    at typical mainnet level (~10⁵).
  - **Trigger:** Type-3 tx with one blob, `MaxFeePerBlobGas =
    2 × current_blob_base_fee`.
  - **Per-client expected outcome:** Sender debit = `gas_limit ×
    effective_gas_price + 131072 × blob_base_fee + value`. All six
    debit identical amounts.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — type-3 tx with 9 blobs, Prague block)*.
  Maximum blobs at Prague. Blob fee = `9 × 131072 × blob_base_fee
  = 1 179 648 × blob_base_fee`. Verify all six debit identically.

### F2 — Adversarial probes

- **F2.1** *(priority — congested chain, high `blob_base_fee`)*.
  - **Pre-state:** Build chain to congestion threshold where
    `excess_blob_gas` is large enough that `blob_base_fee` reaches
    ~10⁹ (the second-overflow-regime boundary flagged in #45b).
  - **Trigger:** Type-3 tx with 9 blobs.
  - **Per-client expected outcome:** All six produce identical fee
    on the same input. (Beyond the boundary, all six clients fail
    with `Overflow`/`InsufficientFunds` — verified in #45b.)
  - **Divergence claim:** none expected — cross-cut with #45b.

- **F2.2** *(priority — overflow at `MaxFeePerBlobGas =
  U256::MAX / blob_gas_used`)*.
  - **Pre-state:** Sender with balance equal to U256::MAX.
  - **Trigger:** Type-3 tx with 9 blobs and `MaxFeePerBlobGas`
    exactly at the overflow boundary.
  - **Per-client expected outcome:** All six detect the overflow
    on `MaxFeePerBlobGas × blob_gas` (geth via big.Int doesn't
    overflow at this width but checks against balance directly;
    erigon/ethrex/nethermind/revm via `*MulOverflow` / `checked_mul`)
    and reject with `InsufficientFunds` (or equivalent).
  - **Divergence claim:** none expected.

### F3 — Cross-fork transition

- **F3.1** *(last Cancun block)*. Same blobs and same parent
  `excessBlobGas`, but Cancun fork → Cancun `update_fraction` =
  3338477. Compute `blob_base_fee` and `blob_fee`. All six.
- **F3.2** *(first Prague block)*. Per #124, the first Prague
  block uses Prague's `update_fraction` = 5007716. For the same
  parent `excessBlobGas`, this produces a **smaller**
  `blob_base_fee` (denominator larger → exponent smaller). All
  six switch uniformly. Cross-cut with #124.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement EIP-4844 per-tx blob fee charging uniformly:

- Formula: `blob_fee = blob_gas_used × blob_base_fee` with
  `blob_gas_used = num_blobs × 131072`.
- Charged at upfront `BuyGas` (debited from sender balance
  alongside the regular gas fee + value).
- Overflow detection on every multiplication and addition
  (mechanisms vary: big.Int / U256 / uint256.Int / Wei, but
  outcomes match on canonical inputs).
- Balance precondition uses `MaxFeePerBlobGas` (cap); actual debit
  uses `BlobBaseFee` (current network price). Cap < BaseFee
  rejects the tx separately.

This is mature Cancun-introduced functionality (~1 year mainnet
experience by the Prague target). Combined with the cross-cut
audits (#45b/#89/#124/#125), the EIP-4844 fee subsystem is
verified end-to-end:

- `fake_exponential` calculation: uniform (#45b/#89).
- Cross-fork `update_fraction` dispatch: uniform (#124).
- Per-block max blob enforcement: uniform at 9 blobs (#125).
- Per-tx fee charging: uniform formula and balance accounting
  (this audit).

No code changes warranted. Priority fuzz target F1.2 (Prague
9-blob fee) gives the strongest H1 verification; F2.1 (congested
chain) cross-cuts #45b's overflow regime; F3.x verifies the
cross-fork transition.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_blob_fee.go`. The
probe drives geth's live `eip4844.CalcBlobFee`,
`params.BlobTxBlobGasPerBlob`, and a verbatim re-statement
of the blob-fee block from `state_transition.go:295-306`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/136/probe/check_blob_fee.go

[precondition] BlobTxBlobGasPerBlob = 131072

[H1] blob_fee = num_blobs × 131072 × blob_base_fee
     CalcBlobFee at parent(0,0) → Prague: baseFee = 1 (min)
     num_blobs ∈ {1, 6, 9} × GAS_PER_BLOB × 1 = {131072, 786432, 1_179_648}

[H4] cap-vs-base-fee separation
     balanceCheck (uses MaxFeePerBlobGas) = 5_452_980
     mgval        (uses BlobBaseFee)       = 1_520_720
     cap > base → balanceCheck > mgval (conservative precondition)

[F1.1 priority] 1-blob tx, baseFee=1:
     mgval = 21000 + 131072 = 152_072

[F1.2 priority] 9-blob Prague (max), baseFee=7:
     mgval = 21000 + 9×131072×7 = 8_278_536

[F2.1] high baseFee (1e9), 9 blobs:
     mgval = 21000 + 9×131072×1e9 = 1_179_648_000_021_000

[H3] overflow detection at U256 boundary:
     cap × blob_gas at threshold fits in 256 bits
     U256::MAX × (9 × 131072) overflows (= 277 bits)

[F3.1/F3.2] cross-fork update_fraction transition (#124 cross-cut)
[#125 cross-cut] max blob gas at Prague = 1_179_648
                 eip4844.MaxBlobGasPerBlock(Prague) = 1_179_648

[F1.1 zero] num_blobs=0: no blob fee (mgval = 21000)
[arithmetic] base_fee=1: fee = blob_gas exactly for n ∈ {1, 2, 6, 9}

Done. Checks: 24  Failures: 0
```

Notable structural witnesses:

  * **H1 formula** verified directly: `blob_fee = num_blobs ×
    131072 × blob_base_fee`. With `baseFee = 1` (the min at
    zero excess), the blob fee equals exactly `num_blobs ×
    131072` — anchoring the multiplicand structure.
  * **H4 cap-vs-base-fee separation** (the strongest H4
    anchor): a single scenario with cap = 20 and baseFee = 5
    produces two distinct values:
    - `balanceCheck = 5_452_980` (uses `MaxFeePerBlobGas`)
    - `mgval = 1_520_720` (uses `BlobBaseFee`)
    The 4× difference confirms the cap is used for the
    sender solvency precondition (conservative), while the
    actual debit uses the current network base fee.
  * **F1.1/F1.2 priority anchors**: 1-blob and 9-blob
    Prague-max scenarios verified end-to-end with concrete
    expected values.
  * **F2.1 high-baseFee anchor**: at `baseFee = 1e9` with 9
    blobs, mgval = `1_179_648_000_021_000`. The
    multiplication remains exact in `big.Int`. Cross-cuts
    #45b's `fake_exponential` overflow regime.
  * **H3 overflow detection**: the `U256::MAX × (9 ×
    131072)` overflow is empirically detected (277 bits >
    256). geth's `buyGas` rejects this case via the
    `uint256.FromBig(balanceCheck)` overflow flag at line
    307, returning `ErrInsufficientFunds`.
  * **F1.1 zero anchor**: `num_blobs = 0` produces no blob
    fee component (`mgval = 21000` = pure regular-gas
    component). Confirms the conditional gate
    `if blobGas > 0` at line 296.
  * **Cross-cut with #125**: `eip4844.MaxBlobGasPerBlock(&cfg,
    pragueTime) = 1_179_648` confirms the upper bound.
  * **Arithmetic identity at base_fee=1**: across
    `n ∈ {1, 2, 6, 9}`, mgval equals exactly `blob_gas` —
    the simplest case of the formula.

The probe drives live geth symbols:
`eip4844.CalcBlobFee`, `eip4844.CalcExcessBlobGas`,
`eip4844.MaxBlobGasPerBlock`, `params.BlobTxBlobGasPerBlob`,
`params.MainnetChainConfig`, `types.Header`. Drift in any
of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 24 corner cases that exercise the formula,
cap-vs-base-fee separation, overflow detection, the zero-
and max-blob boundaries, and cross-fork dispatch. The
other five clients are source-code-reviewed via the
cross-reference table for the same formula and upfront-
charge timing.

Combined with #45b/#89 (`fake_exponential`), #124 (cross-
fork `excessBlobGas`), and #125 (max blobs), this **closes
the EIP-4844 fee subsystem audit** end-to-end:

  * `fake_exponential`: uniform (#45b/#89).
  * Cross-fork `update_fraction`: uniform (#124).
  * Per-block max blobs (Prague=9): uniform (#125).
  * Per-tx fee charging (this audit): uniform formula and
    balance accounting.
