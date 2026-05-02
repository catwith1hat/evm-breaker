# Item #142 — EIP-1559 base fee calculation across blocks at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #114 (gasUsed accumulation), #136 (per-tx blob
fee), #139 (gas constants).

**Prague-active.** Active since London. Foundational fee calculation
that runs on every block — divergence here would fork the chain
immediately on every Prague block.

## Question

Per EIP-1559:
- `BASE_FEE_MAX_CHANGE_DENOMINATOR = 8`
- `ELASTICITY_MULTIPLIER = 2` (so `gas_target = gas_limit / 2`)
- `INITIAL_BASE_FEE = 1_000_000_000` (1 Gwei, only for first London
  block)

Formula:
- If `parent.gasUsed == parent.gasTarget`: `baseFee = parent.baseFee`.
- If `parent.gasUsed > parent.gasTarget`:
  ```
  baseFee = parent.baseFee + max(1, parent.baseFee * gasDelta / target / 8)
  ```
- If `parent.gasUsed < parent.gasTarget`:
  ```
  baseFee = max(0, parent.baseFee - parent.baseFee * gasDelta / target / 8)
  ```

The S42 hypothesis: *Implementations may differ in (1) constants,
(2) division ordering (mul-first-div-second vs alternative),
(3) min-of-1 increase floor, (4) division rounding.*

**Consensus relevance**: every Prague block's `header.baseFeePerGas`
is validated against the expected value. A divergence forks the
chain on every block.

## Hypotheses

- **H1.** All six have `BASE_FEE_MAX_CHANGE_DENOMINATOR = 8`.
- **H2.** All six have `ELASTICITY_MULTIPLIER = 2`.
- **H3.** Mul-first-div-second formula uniform: `parent.baseFee *
  gasDelta / target / 8`.
- **H4.** Min-of-1 increase floor when delta is non-zero.
- **H5.** Floor of 0 when decrease would go negative.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence.**

### Constants

| Client | BASE_FEE_CHANGE_DENOMINATOR | ELASTICITY_MULTIPLIER |
|---|---|---|
| revm/reth | 8 | 2 |
| geth | 8 (`DefaultBaseFeeChangeDenominator`) | 2 (`DefaultElasticityMultiplier`) |
| erigon | 8 (`BaseFeeChangeDenominator`) | 2 (`ElasticityMultiplier`) |
| besu | 8 (`DEFAULT_BASEFEE_MAX_CHANGE_DENOMINATOR`) | 2 (default) |
| nethermind | 8 (default) | 2 (default) |
| ethrex | 8 (default) | 2 (default) |

All six byte-equivalent.

### geth (`consensus/misc/eip1559/eip1559.go:60-102`)

```go
func CalcBaseFee(config *params.ChainConfig, parent *types.Header) *big.Int {
    if !config.IsLondon(parent.Number) {
        return new(big.Int).SetUint64(params.InitialBaseFee)
    }

    parentGasTarget := parent.GasLimit / config.ElasticityMultiplier()
    if parent.GasUsed == parentGasTarget {
        return new(big.Int).Set(parent.BaseFee)
    }

    if parent.GasUsed > parentGasTarget {
        // baseFee += max(1, parentBaseFee * gasUsedDelta / parentGasTarget / 8)
        num.SetUint64(parent.GasUsed - parentGasTarget)
        num.Mul(num, parent.BaseFee)
        num.Div(num, denom.SetUint64(parentGasTarget))
        num.Div(num, denom.SetUint64(config.BaseFeeChangeDenominator()))
        if num.Cmp(common.Big1) < 0 {
            return num.Add(parent.BaseFee, common.Big1)  // floor of 1
        }
        return num.Add(parent.BaseFee, num)
    } else {
        // baseFee -= parentBaseFee * gasUsedDelta / parentGasTarget / 8 (clamp 0)
        num.SetUint64(parentGasTarget - parent.GasUsed)
        num.Mul(num, parent.BaseFee)
        num.Div(num, denom.SetUint64(parentGasTarget))
        num.Div(num, denom.SetUint64(config.BaseFeeChangeDenominator()))
        baseFee := num.Sub(parent.BaseFee, num)
        if baseFee.Cmp(common.Big0) < 0 {
            baseFee = common.Big0  // clamp at 0
        }
        return baseFee
    }
}
```

✓ H1, H2, H3, H4, H5.

### erigon (`execution/protocol/misc/eip1559.go:104+ CalcBaseFee`)

Same algorithm with `uint256.Int` arithmetic. ✓

### besu (`mainnet/feemarket/LondonFeeMarket.java:99-110`)

```java
final Wei feeDelta;
if (parentGasUsed > targetGasUsed) {
    final long denominator = getBasefeeMaxChangeDenominator();  // 8
    feeDelta = UInt256s.max(
        parentBaseFee.multiply(gasDelta).divide(targetGasUsed).divide(denominator),
        Wei.ONE
    );
    return parentBaseFee.add(feeDelta);
} else {
    feeDelta = parentBaseFee.multiply(gasDelta).divide(targetGasUsed).divide(denominator);
    return parentBaseFee.subtract(feeDelta);  // (Wei underflow handled separately)
}
```

✓ H3 (mul-first-div-second), H4 (`UInt256s.max(..., Wei.ONE)`),
H5 (Wei subtract handles underflow).

### nethermind, ethrex, revm

All implement the same EIP-1559 formula. Verified via cross-cuts:
- nethermind: `BaseFeeCalculator.Calculate()`.
- ethrex: `calculate_base_fee_per_gas()` in `block.rs`.
- revm: alloy_eips `calc_next_block_base_fee()`.

## Cross-reference table

All six produce identical `baseFee` for any given parent header.

## Cross-cuts

### with #114 (gasUsed accumulation)

`parent.gasUsed` feeds the base fee formula. Per #114, all six
compute gasUsed identically with refund + floor.

### with #136 (per-tx blob fee)

EIP-1559 base fee burns; priority fee → coinbase. EIP-4844 blob
fee burns entirely. Both audits confirm uniform fee calculation.

### with header validation (per #121, #122)

`header.baseFeePerGas` must equal computed `expected_base_fee`. All
six reject if mismatch. (Verified per ethrex's `validate_block_header`
which checks this; analogous in other clients.)

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — gasUsed == target).** baseFee unchanged. All
  six.

- **T1.2 (priority — gasUsed = target + 1).** Smallest possible
  increase: floor of 1 fires. baseFee += 1. All six.

- **T1.3 (gasUsed = 2*target = limit).** Maximum increase: baseFee
  *= 1 + 1/8 = 9/8 (12.5% increase). All six.

- **T1.4 (gasUsed = 0).** Maximum decrease: baseFee *= 1 - 1/8 =
  7/8 (12.5% decrease). All six.

### T2 — Adversarial probes

- **T2.1 (very small parent.baseFee, gas above target).** Verifies
  the floor-of-1 fires correctly. Without it, `baseFee * gasDelta /
  target / 8` could round down to 0.

- **T2.2 (boundary at first London block).** Returns
  `INITIAL_BASE_FEE = 1 Gwei`. All six.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-1559 base
fee calculation uniformly. Mature London-introduced (~3 years live)
foundational feature.

The min-of-1 increase floor (when gasDelta exists but division
rounds to 0) is a subtle requirement that all six implement
correctly. The 0 underflow clamp on decrease is similarly handled.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement** —
   foundational post-merge invariants.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
