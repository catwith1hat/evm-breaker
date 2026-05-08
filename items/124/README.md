---
status: final
impact: none
last_update: 2026-05-08
builds_on: [45b, 89, 123]
eips: [EIP-4844, EIP-7691, EIP-7918]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 124: Cross-fork `excessBlobGas` calculation at Cancun → Prague transition (EIP-7691)

## Summary

EIP-7691 doubles the blob target/max and changes `BLOB_BASE_FEE_UPDATE_FRACTION`
between Cancun and Prague. The transition is a candidate for divergence: the
spec mandates that the **first Prague block** computes its `excessBlobGas`
using **Prague's** `target` (not the Cancun target inherited via the parent).
A client that mistakenly uses the parent block's fork target produces a value
off by 393216, instantly forking at activation.

All six audited clients (Fusaka checkouts) **uniformly use the current
block's fork parameters** — the schedule is dispatched by `header.timestamp`
in every implementation. Hypothesis disconfirmed.

## Question

EIP-7691 (Prague) updates blob gas parameters:

- `TARGET_BLOBS_PER_BLOCK`: 3 (Cancun) → 6 (Prague)
- `MAX_BLOBS_PER_BLOCK`: 6 (Cancun) → 9 (Prague)
- `BLOB_BASE_FEE_UPDATE_FRACTION`: 3338477 (Cancun) → 5007716 (Prague)

Per EIP-7691:

> "In order to ensure smooth transition to higher TARGET, when the chain
> transitions to the new Prague fork, EXCESS_BLOB_GAS for the first Prague
> block is calculated using the new TARGET_BLOB_GAS_PER_BLOCK value."

Concretely, the first Prague block N (parent Cancun) must compute
`excess_blob_gas = max(0, parent.excess + parent.used - 786432)` using
**Prague's** `target = 6` (= 786432 gas), not Cancun's `target = 3` (=
393216 gas). This research question covers (a) which fork's target is used
at the boundary, (b) which fork's `UPDATE_FRACTION` feeds `fake_exponential`
for the blob base fee, and (c) the per-block dispatch pattern (timestamp vs
block number, current vs parent).

Consensus relevance: every Prague block's `header.excessBlobGas` is
validated against the locally-computed expected value. A mismatch at the
fork boundary forks the chain immediately and permanently.

## Hypotheses

- **H1.** All six clients use the **current block's fork parameters**
  (Prague `target`, Prague `update_fraction`) at Prague block N regardless
  of the parent's fork.
- **H2.** All six dispatch the blob schedule by **block timestamp** (not
  block number).
- **H3.** All six use the same Cancun/Prague/Osaka constants
  (`(3, 6, 3338477)`, `(6, 9, 5007716)`, `(6, 9, 5007716)`).
- **H4.** The transition is symmetric: the **last** Cancun block uses
  Cancun parameters; the **first** Prague block uses Prague parameters.
- **H5.** The EIP-7918 (Osaka) reserve-price branch is gated uniformly
  on Osaka activation and is not exercised at Prague-only blocks.

## Findings

### geth

`consensus/misc/eip4844/eip4844.go:131-171` — `CalcExcessBlobGas` reads the
schedule from `latestBlobConfig(config, headTimestamp)` (the current
block's timestamp), then calls `calcExcessBlobGas`:

```go
func CalcExcessBlobGas(config *params.ChainConfig, parent *types.Header, headTimestamp uint64) uint64 {
    isOsaka := config.IsOsaka(config.LondonBlock, headTimestamp)
    bcfg, err := latestBlobConfig(config, headTimestamp)
    if err != nil {
        panic("calculating excess blob gas on nil blob config")
    }
    return calcExcessBlobGas(isOsaka, bcfg, parent)
}

func calcExcessBlobGas(isOsaka bool, bcfg BlobConfig, parent *types.Header) uint64 {
    var parentExcessBlobGas, parentBlobGasUsed uint64
    if parent.ExcessBlobGas != nil {
        parentExcessBlobGas = *parent.ExcessBlobGas
        parentBlobGasUsed = *parent.BlobGasUsed
    }
    var (
        excessBlobGas = parentExcessBlobGas + parentBlobGasUsed
        targetGas     = uint64(bcfg.Target) * params.BlobTxBlobGasPerBlob
    )
    if excessBlobGas < targetGas {
        return 0
    }
    if isOsaka {
        // EIP-7918 reserve-price branch
        var (
            baseCost     = big.NewInt(params.BlobBaseCost)
            reservePrice = baseCost.Mul(baseCost, parent.BaseFee)
            blobPrice    = bcfg.blobPrice(parentExcessBlobGas)
        )
        if reservePrice.Cmp(blobPrice) > 0 {
            scaledExcess := parentBlobGasUsed * uint64(bcfg.Max-bcfg.Target) / uint64(bcfg.Max)
            return parentExcessBlobGas + scaledExcess
        }
    }
    return excessBlobGas - targetGas
}
```

`latestBlobConfig` at `eip4844.go:56-91` dispatches by **timestamp**, not
block number, and probes BPO5 → BPO4 → … → Osaka → Prague → Cancun in
descending order:

```go
switch {
case cfg.IsBPO5(london, time) && s.BPO5 != nil: bc = s.BPO5
// …
case cfg.IsOsaka(london, time) && s.Osaka != nil: bc = s.Osaka
case cfg.IsPrague(london, time) && s.Prague != nil: bc = s.Prague
case cfg.IsCancun(london, time) && s.Cancun != nil: bc = s.Cancun
default: return BlobConfig{}, errors.New("no blob config")
}
```

For the first Prague block, `IsPrague(time) = true`, so `bc = s.Prague`
and `bcfg.Target = 6` → `targetGas = 786432`. Constants verified at
`params/config.go:369-387`:

```go
DefaultCancunBlobConfig = &BlobConfig{ Target: 3, Max: 6, UpdateFraction: 3338477 }
DefaultPragueBlobConfig = &BlobConfig{ Target: 6, Max: 9, UpdateFraction: 5007716 }
DefaultOsakaBlobConfig  = &BlobConfig{ Target: 6, Max: 9, UpdateFraction: 5007716 }
```

✓ H1, H2, H3, H5.

### besu

Per-fork dedicated `*TargetingGasLimitCalculator` instances supplied via
the protocol schedule. The `targetBlobGasPerBlock` is captured in the
constructor; the calculator selected for a given block depends on the
fork active at that block's timestamp.

`CancunTargetingGasLimitCalculator.java:32-61`:

```java
public CancunTargetingGasLimitCalculator(
    final long londonForkBlock, final BaseFeeMarket feeMarket,
    final GasCalculator gasCalculator,
    final int maxBlobsPerBlock, final int targetBlobsPerBlock) {
  super(londonForkBlock, feeMarket);
  this.blobGasPerBlob = gasCalculator.getBlobGasPerBlob();
  this.targetBlobGasPerBlock = blobGasPerBlob * targetBlobsPerBlock;
  this.maxBlobGasPerBlock = blobGasPerBlob * maxBlobsPerBlock;
  // …
}

@Override
public long computeExcessBlobGas(
    final long parentExcessBlobGas,
    final long parentBlobGasUsed,
    final long parentBaseFeePerGas) {
  final long currentExcessBlobGas = parentExcessBlobGas + parentBlobGasUsed;
  if (currentExcessBlobGas < targetBlobGasPerBlock) { return 0L; }
  return currentExcessBlobGas - targetBlobGasPerBlock;
}
```

`OsakaTargetingGasLimitCalculator.java:99-126` adds the EIP-7918 branch on
top, using the same constructor-captured `targetBlobGasPerBlock`:

```java
@Override
public long computeExcessBlobGas(
    final long parentExcessBlobGas, final long parentBlobGasUsed, final long parentBaseFeePerGas) {
  final long currentExcessBlobGas = parentExcessBlobGas + parentBlobGasUsed;
  if (currentExcessBlobGas < getTargetBlobGasPerBlock()) { return 0L; }

  Wei blobGasBaseFee = feeMarket.blobGasPricePerGas(BlobGas.of(parentExcessBlobGas));
  UInt256 parentBaseFee = UInt256.valueOf(parentBaseFeePerGas);
  UInt256 blobGasPerBlob = UInt256.valueOf(getBlobGasPerBlob());
  UInt256 baseFeeCostPerBlob = parentBaseFee.multiply(UInt256.valueOf(BLOB_BASE_COST));
  UInt256 effectiveBlobGasCost = blobGasBaseFee.toUInt256().multiply(blobGasPerBlob);
  if (baseFeeCostPerBlob.compareTo(effectiveBlobGasCost) > 0) {
    return parentExcessBlobGas
        + parentBlobGasUsed * (maxBlobsPerBlock - targetBlobsPerBlock) / maxBlobsPerBlock;
  } else {
    return currentExcessBlobGas - getTargetBlobGasPerBlock();
  }
}
```

For a Prague block the protocol schedule supplies a Prague-targeting
calculator (extends Cancun, with `targetBlobsPerBlock = 6`). Each block
invokes the calculator scoped to its **own** fork — there is no
cross-block parent-fork leak. ✓ H1, H2.

### erigon

`execution/protocol/misc/eip4844.go:49-78`:

```go
// CalcExcessBlobGas implements calc_excess_blob_gas from EIP-4844
// Updated for EIP-7691: currentHeaderTime is used to determine the fork, and hence params
// Also updated for EIP-7918: Blob base fee bounded by execution cost
func CalcExcessBlobGas(config *chain.Config, parent *types.Header, currentHeaderTime uint64) uint64 {
    var parentExcessBlobGas, parentBlobGasUsed uint64
    if parent.ExcessBlobGas != nil { parentExcessBlobGas = *parent.ExcessBlobGas }
    if parent.BlobGasUsed   != nil { parentBlobGasUsed   = *parent.BlobGasUsed }
    target := config.GetTargetBlobsPerBlock(currentHeaderTime)
    targetBlobGas := target * params.GasPerBlob

    if parentExcessBlobGas+parentBlobGasUsed < targetBlobGas {
        return 0
    }
    if config.IsOsaka(currentHeaderTime) {
        max := config.GetMaxBlobsPerBlock(currentHeaderTime)
        refBlobBaseFee, err := GetBlobGasPrice(config, parentExcessBlobGas, currentHeaderTime)
        if err != nil { panic(err) }
        if uint256.NewInt(0).Mul(blobBaseCost, parent.BaseFee).Cmp(uint256.NewInt(0).Mul(gasPerBlob, &refBlobBaseFee)) > 0 {
            return parentExcessBlobGas + parentBlobGasUsed*(max-target)/max
        }
    }
    return parentExcessBlobGas + parentBlobGasUsed - targetBlobGas
}
```

`config.GetTargetBlobsPerBlock` resolves the per-fork blob config by
**timestamp** at `execution/chain/chain_config.go:495-500`:

```go
func (c *Config) GetTargetBlobsPerBlock(time uint64) uint64 {
    if blobConfig := c.GetBlobConfig(time); blobConfig != nil {
        return blobConfig.Target
    }
    return 0
}
```

The function-level comment at `eip4844.go:50` explicitly cites EIP-7691:
*"currentHeaderTime is used to determine the fork, and hence params"*.
✓ H1, H2, H5.

### revm

revm itself is the EVM-only crate and does not own the consensus header
validator. The blob-params plumbing lives in `alloy-eips` via
`BlobParams::next_block_excess_blob_gas_osaka(parent_excess, parent_used,
parent_base_fee)`, called from reth (see below) with the
current-block-timestamp's `BlobParams`. revm's path-of-record for
`excessBlobGas` validation is therefore identical to reth's. ✓

### ethrex

`crates/common/types/block.rs:803-848`:

```rust
fn validate_excess_blob_gas(
    header: &BlockHeader,
    parent_header: &BlockHeader,
    chain_config: &ChainConfig,
) -> Result<(), InvalidBlockHeaderError> {
    let expected_excess_blob_gas = chain_config
        .get_fork_blob_schedule(header.timestamp)
        .map(|schedule| {
            calc_excess_blob_gas(parent_header, schedule, chain_config.fork(header.timestamp))
        })
        .unwrap_or_default();
    if header
        .excess_blob_gas
        .is_none_or(|header_excess_blob_gas| header_excess_blob_gas != expected_excess_blob_gas)
    {
        return Err(InvalidBlockHeaderError::ExcessBlobGasIncorrect);
    }
    Ok(())
}

pub fn calc_excess_blob_gas(parent: &BlockHeader, schedule: ForkBlobSchedule, fork: Fork) -> u64 {
    let parent_blob_gas_used    = parent.blob_gas_used.unwrap_or_default();
    let parent_base_fee_per_gas = parent.base_fee_per_gas.unwrap_or_default();
    let parent_excess_blob_gas  = parent.excess_blob_gas.unwrap_or_default();

    let excess_blob_gas         = parent_excess_blob_gas + parent_blob_gas_used;
    let target_blob_gas_per_block = (schedule.target * GAS_PER_BLOB) as u64;
    if excess_blob_gas < target_blob_gas_per_block { return 0; }

    if fork >= Fork::Osaka
        && U256::from(BLOB_BASE_COST * parent_base_fee_per_gas)
            > (U256::from(GAS_PER_BLOB))
                * calculate_base_fee_per_blob_gas(parent_excess_blob_gas, schedule.base_fee_update_fraction)
    {
        return parent_excess_blob_gas
            + parent_blob_gas_used * (schedule.max as u64 - schedule.target as u64) / schedule.max as u64;
    }

    excess_blob_gas - target_blob_gas_per_block
}
```

Both the schedule lookup `get_fork_blob_schedule(header.timestamp)` and
the fork dispatch `chain_config.fork(header.timestamp)` use the **current
block's** timestamp, as does the EIP-7918 `BLOB_BASE_COST`/base-fee gate.
✓ H1, H2, H5.

### nethermind

`Nethermind.Evm/BlobGasCalculator.cs:96-134`:

```csharp
public static ulong? CalculateExcessBlobGas(BlockHeader? parentBlockHeader, IReleaseSpec releaseSpec)
{
    if (!releaseSpec.IsEip4844Enabled) { return null; }
    if (parentBlockHeader is null)     { return 0; }

    ulong excessBlobGas = parentBlockHeader.ExcessBlobGas ?? 0;
    ulong blobGasUsed   = parentBlockHeader.BlobGasUsed   ?? 0;
    ulong parentBlobGas = excessBlobGas + blobGasUsed;
    ulong targetBlobGasPerBlock = releaseSpec.GasCosts.TargetBlobGasPerBlock;

    if (parentBlobGas < targetBlobGasPerBlock) { return 0; }

    if (releaseSpec.IsEip7918Enabled)
    {
        TryCalculateFeePerBlobGas(parentBlockHeader, releaseSpec.BlobBaseFeeUpdateFraction, out UInt256 feePerBlobGas);
        UInt256 floorCost  = Eip7918Constants.BlobBaseCost  * parentBlockHeader.BaseFeePerGas;
        UInt256 targetCost = Eip4844Constants.GasPerBlob    * feePerBlobGas;
        if (floorCost > targetCost)
        {
            ulong target = releaseSpec.TargetBlobCount;
            ulong max    = releaseSpec.MaxBlobCount;
            return excessBlobGas + (blobGasUsed * (max - target) / max);
        }
    }

    return parentBlobGas - targetBlobGasPerBlock;
}
```

The `releaseSpec` argument is the **current header's** spec —
`Nethermind.Consensus/Validators/HeaderValidator.cs:354-401` resolves it
via `_specProvider.GetSpec(header)` (by header timestamp/number) before
calling `BlobGasCalculator.CalculateExcessBlobGas(parent, spec)`:

```csharp
ulong? expectedExcessBlobGas = CalculateExcessBlobGas(parent, spec);
if (header.ExcessBlobGas != expectedExcessBlobGas) {
    error = BlockErrorMessages.IncorrectExcessBlobGas(expectedExcessBlobGas, header.ExcessBlobGas);
    return false;
}
// …
protected virtual ulong? CalculateExcessBlobGas(BlockHeader parent, IReleaseSpec spec) =>
    BlobGasCalculator.CalculateExcessBlobGas(parent, spec);
```

Constants verified at `Nethermind.Specs/Forks/17_Cancun.cs:22`
(`BlobBaseFeeUpdateFraction = 3338477`) and
`Forks/18_Prague.cs:23` (`= 5007716`). ✓ H1, H2, H3, H5.

### reth

`crates/consensus/common/src/validation.rs:417-451` —
`validate_4844_header_with_parent` is the entry point. The caller in
`crates/ethereum/consensus/src/lib.rs:213-220` resolves the `BlobParams`
by current-header timestamp before dispatching:

```rust
if self.chain_spec.is_cancun_active_at_timestamp(header.timestamp()) {
    if !self.skip_blob_gas_used_check {
        validate_4844_header_standalone(
            header,
            self.chain_spec
                .blob_params_at_timestamp(header.timestamp())
                .unwrap_or_else(BlobParams::cancun),
        )?;
    }
}
```

The expected value is computed in `validation.rs:437-441`:

```rust
let expected_excess_blob_gas = blob_params.next_block_excess_blob_gas_osaka(
    parent_excess_blob_gas,
    parent_blob_gas_used,
    parent_base_fee_per_gas,
);
if expected_excess_blob_gas != excess_blob_gas {
    return Err(ConsensusError::ExcessBlobGasDiff { … });
}
```

`blob_params` here is the **current-block-timestamp's** `BlobParams`
(Prague variant for the first Prague block); the alloy-eips
`next_block_excess_blob_gas_osaka` carries the EIP-7918 branch but only
takes effect when `BlobParams` carries Osaka constants. ✓ H1, H2, H5.

## Cross-reference table

| Client | H1 (current-fork target) | H2 (timestamp dispatch) | H3 (3338477 / 5007716) | H4 (symmetric transition) | H5 (Osaka EIP-7918 gated) |
|---|---|---|---|---|---|
| geth       | ✓ `latestBlobConfig(cfg, headTimestamp)`             | ✓ | ✓ `params/config.go:371-387`                | ✓ | ✓ `if isOsaka` branch |
| besu       | ✓ per-fork calculator from protocol schedule         | ✓ | ✓ chainspec JSON                            | ✓ | ✓ `OsakaTargetingGasLimitCalculator` only |
| erigon     | ✓ `config.GetTargetBlobsPerBlock(currentHeaderTime)` | ✓ | ✓ blob-config table                         | ✓ | ✓ `if config.IsOsaka(time)` |
| revm       | ✓ via reth's alloy `BlobParams`                      | ✓ | ✓ via alloy                                 | ✓ | ✓ via alloy `next_block_excess_blob_gas_osaka` |
| ethrex     | ✓ `chain_config.get_fork_blob_schedule(header.timestamp)` | ✓ | ✓ `cmd/ethrex/networks/*/genesis.json` | ✓ | ✓ `if fork >= Fork::Osaka` |
| nethermind | ✓ `_specProvider.GetSpec(header)`                    | ✓ | ✓ `Forks/17_Cancun.cs`, `18_Prague.cs`      | ✓ | ✓ `if releaseSpec.IsEip7918Enabled` |

All six **uniformly use the current block's fork parameters**. ✓ H1–H5.

### Boundary block scenario

| Block | Fork | `target_blob_gas_per_block` | `update_fraction` |
|---|---|---|---|
| N-1 (last Cancun) | Cancun | 393216 (3 blobs × 131072) | 3338477 |
| N (first Prague)  | Prague | 786432 (6 blobs × 131072) | 5007716 |
| N+1 (Prague)      | Prague | 786432                    | 5007716 |

The first Prague block uses Prague's larger target (786432) → larger
negative pressure on `excessBlobGas` → blob fees can drop faster,
accommodating the doubled max blobs (6 → 9). All six implement this. The
buggy alternative (`get_fork_blob_schedule(parent.timestamp)`) is absent
from every codebase checked.

### Cross-class with item #45b / #89 (`fake_exponential`)

Blob base fee is `fake_exponential(min_blob_fee, excessBlobGas,
update_fraction)`. At the Prague boundary the same `excessBlobGas`
value is fed into `fake_exponential` with the larger Prague
`update_fraction` (5007716), giving a smaller fee — intentional per
EIP-7691. All six correctly switch `update_fraction` at the boundary
(verified by the same schedule-lookup paths above). The
second-overflow regime around 1e9 flagged in #45b/#89 still applies
but is not reached by canonical boundary-block excess values.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — first Prague block, parent is last Cancun)*.
  - **Pre-state:** Parent is the last Cancun block at timestamp
    `pragueTime - 12` with `(parent.excessBlobGas, parent.blobGasUsed)`
    covering {(0, 0), (786432, 393216), (10·786432, 786432)}.
  - **Trigger:** Build the first Prague block at `header.timestamp =
    pragueTime`.
  - **Per-client expected outcome:** `expected_excess = max(0,
    parent.excess + parent.used - 786432)` (Prague target). All six
    accept canonical and reject any other value.
  - **Divergence claim:** none expected — H1 holds uniformly.

- **F1.2** *(parent at zero)*. Parent excess=0, used=0 → first Prague
  expected 0 (since `0 + 0 < 786432`). All six.

- **F1.3** *(parent saturated)*. Parent excess=large, used=786432
  (6 blobs) → first Prague expected `parent.excess + 786432 - 786432 =
  parent.excess`. All six.

### F2 — Adversarial probes

- **F2.1** *(priority — boundary inclusiveness)*.
  - **Pre-state:** Cancun chain head at `pragueTime - 12`.
  - **Trigger:** Build a block at `header.timestamp = pragueTime` exactly.
  - **Per-client expected outcome:** All six treat this as a Prague
    block (`IsPrague(time)` / `is_prague_active_at_timestamp` returns
    true at `time == pragueTime`).
  - **Divergence claim:** none expected.

- **F2.2** *(boundary at `pragueTime - 1`)*. Last Cancun block; all six
  treat as Cancun. Symmetric H4 check.

- **F2.3** *(priority — sequence of three blocks across activation)*.
  Timestamps `pragueTime - 12`, `pragueTime`, `pragueTime + 12`. Each
  block uses its own fork's parameters. Verifies no cross-block fork
  leak.

- **F2.4** *(large excessBlobGas at boundary)*. Parent
  `excessBlobGas = 2^60`. Verify no overflow in any client when
  computing the first Prague block's excessBlobGas. Cross-cuts #45b's
  overflow regime.

### F3 — Cross-cutting with #123

- **F3.1** *(priority — first Prague block with header value computed
  using Cancun target)*.
  - **Pre-state:** Last Cancun block as parent.
  - **Trigger:** Build first Prague block with `header.excessBlobGas =
    parent.excess + parent.used - 393216` (the buggy "Cancun-target"
    formula).
  - **Per-client expected outcome:** All six **reject** with
    `invalid excessBlobGas: have X, want Y` (canonical Y uses Prague
    target = 786432).
  - **Divergence claim:** none expected — all six recompute locally and
    must reject.

- **F3.2** *(canonical mirror of F3.1)*. First Prague block with
  `header.excessBlobGas = parent.excess + parent.used - 786432`
  (Prague-target formula). All six accept.

## Adjacent untouched Prague-active consensus paths

1. **`MAX_BLOBS_PER_BLOCK` enforcement at Prague** — first Prague block
   should accept up to 9 blobs (Prague's max). Verify all six use
   Prague's max=9, not Cancun's max=6, at the boundary. Same dispatch
   pattern; presumed correct but worth a separate fuzz pass.
2. **Tx-pool blob-count admission at fork boundary** — different code
   path from header validation; same divergence class.
3. **Block-builder `blockBuilderBlobGasLimit`** — capped per-fork (besu
   has explicit `userMaxBlobsPerBlock` clamp; others may differ).
4. **Cancun → Osaka transition** — EIP-7918 reserve-price formula
   activates. Worth a future audit at Osaka activation.
5. **BPO1–BPO5 Blob Parameter Only forks (geth)** — geth ships the BPO
   override slots in `latestBlobConfig`. Worth verifying other clients
   adopt the same numbering or explicitly reject mainnet config they
   don't recognize.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients correctly use
the current block's fork parameters at the Cancun → Prague boundary:

- Schedule lookup is by `header.timestamp` in every implementation.
- Constants (3, 6, 9; 3338477, 5007716) match across all six.
- The EIP-7918 reserve-price branch is uniformly Osaka-gated.
- No client uses parent-fork target / parent-fork update_fraction at the
  boundary.

This is the second uniformly-strict result in the EIP-4844 family
(alongside #123's `excessBlobGas`/`blobGasUsed` fork-gating),
reinforcing the pattern: blob-related validation infrastructure shipped
mature and well-tested. The cross-fork `excessBlobGas` calculation is
one of the most divergence-prone areas in spec, but EIP-7691's explicit
transition language and EF state-test coverage have driven uniform
implementation.

No code changes warranted. Priority fuzz targets F1.1, F3.1, F2.1, F2.4
remain useful as ongoing regression coverage for any future blob
parameter fork (Osaka, BPO1–BPO5).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_prague_boundary.go`. The probe drives geth's
live `eip4844.CalcExcessBlobGas` and `eip4844.VerifyEIP4844Header`
across the Cancun → Prague transition with a synthetic
chain config (`CancunTime` + `PragueTime` set to known
distinct values):

```
$ cd vendor/go-ethereum && go run \
    ../../items/124/probe/check_prague_boundary.go

[precondition] BlobTxBlobGasPerBlob = 131072
               Cancun target × GAS_PER_BLOB = 393216
               Prague target × GAS_PER_BLOB = 786432

[H1, H4] First Prague block (time=t1) uses Prague target (786432)
  PASS  child.excess = 1310720
        — Cancun-formula would give 1703936 (DIFFERENT)
[H4]   Last Cancun block (time=t1-1) uses Cancun target (393216)
  PASS  child.excess = 1703936
        — Prague-formula would give 1310720 (DIFFERENT)
[H1, H2] Same parent → different child excess depending on child time
  PASS  Cancun (1703936) - Prague (1310720) = 393216 = (pragueTarget - cancunTarget)
[F2.1] boundary inclusiveness: IsPrague(t1) = true; IsPrague(t1-1) = false
[F1.2] parent excess=0, used=0 → first Prague excess = 0
[F3.1] buggy Cancun-target excessBlobGas at first Prague block:
       REJECT "invalid excessBlobGas: have 1703936, want 1310720"
[F3.2] canonical Prague-target excessBlobGas: ACCEPT
[F2.3] sequence of 3 blocks across activation:
       A (Cancun-target), B (Prague-target), C (Prague-target)
[F2.4] large parent.excessBlobGas (2^60) at boundary: no overflow

Done. Checks: 20  Failures: 0
```

Notable structural witnesses:

  * **Same-parent / different-child differential (H1, H2)**: the
    same parent header produces two different child excess
    values depending on the child's timestamp:
    - `t = t1 - 1` (last Cancun) → 1703936
    - `t = t1` (first Prague) → 1310720
    The difference is exactly 393216 = `pragueTarget -
    cancunTarget`, empirically anchoring the schedule
    dispatch by timestamp.
  * **F3.1 buggy formula rejected**: a header with
    `excessBlobGas = 1703936` (Cancun-formula at first
    Prague block) is rejected by `VerifyEIP4844Header` with
    the exact spec message `"invalid excessBlobGas: have
    1703936, want 1310720"`. This is the divergence-prone
    case the audit flags — and geth correctly catches it.
  * **F3.2 canonical accepted**: the matching Prague-formula
    `excessBlobGas = 1310720` passes verification.
  * **Boundary inclusiveness (F2.1)**: `IsPrague(t1) = true`
    and `IsPrague(t1-1) = false` — the fork activates
    inclusively at `pragueTime`.
  * **3-block sequence (F2.3)**: anchors the symmetric
    transition. Block A (last Cancun) uses Cancun target;
    block B (first Prague, parent A) uses Prague target;
    block C (second Prague) also uses Prague target.
    Each block's excess computation uses its own fork's
    parameters — no cross-block fork leak.
  * **Large-excess no-overflow (F2.4)**: with parent
    `excessBlobGas = 2^60`, the first Prague block computes
    `1152921504606846976` cleanly without overflow.
  * **Spec constants empirically grounded**:
    Cancun target = `3 × 131072 = 393216`;
    Prague target = `6 × 131072 = 786432`.

The probe drives live geth symbols:
`eip4844.CalcExcessBlobGas`, `eip4844.VerifyEIP4844Header`,
`params.BlobTxBlobGasPerBlob`, `params.MainnetChainConfig`,
`params.ChainConfig.IsPrague`, `types.Header`. Drift in any
of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side with a direct test of the spec-divergent case
(F3.1: buggy Cancun-target formula → REJECT) plus a
3-block sequence demonstrating no cross-block fork leak.
The other five clients are source-code-reviewed via the
cross-reference table for timestamp-dispatch, current-fork
target, and EIP-7918 Osaka gating.

This **closes the EIP-4844 / EIP-7691 boundary computation
audit**. Combined with #45b/#89/#123, the blob-related
validation infrastructure is uniformly strict and well-
tested across all six clients — a marked contrast to the
header-field-fork-gating class (#108/#121/#122) where 3 of
4 fields show divergences.
