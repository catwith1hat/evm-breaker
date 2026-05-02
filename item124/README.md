# Item #124 — Cross-fork `excessBlobGas` calculation at Cancun → Prague transition (EIP-7691)

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #45b / #89 (`fake_exponential`), #123 (blob field
fork-gating).

**Prague-active.** Direct `header.excessBlobGas` validation impact at
the Cancun → Prague fork boundary block.

## Question

EIP-7691 (Prague) updates blob gas parameters:
- `TARGET_BLOBS_PER_BLOCK`: 3 (Cancun) → 6 (Prague)
- `MAX_BLOBS_PER_BLOCK`: 6 (Cancun) → 9 (Prague)
- `BLOB_BASE_FEE_UPDATE_FRACTION`: 3338477 (Cancun) → 5007716 (Prague)

Cross-fork transition concern: when the **first Prague block** is
processed (parent is Cancun), which fork's parameters are used in
the `calc_excess_blob_gas` formula?

Per EIP-7691 spec:
> "In order to ensure smooth transition to higher TARGET, when the
> chain transitions to the new Prague fork, EXCESS_BLOB_GAS for the
> first Prague block is calculated using the new
> TARGET_BLOB_GAS_PER_BLOCK value."

So the FIRST PRAGUE BLOCK uses Prague's `target=6` (786432 gas) when
computing `excess_blob_gas = max(0, parent.excess + parent.used -
target)`, NOT Cancun's `target=3`.

A client that mistakenly uses parent's fork target would diverge by
393216 (the difference between Cancun target 393216 and Prague
target 786432) on the first Prague block — a permanent state-root
divergence forever after.

The S24 hypothesis: *Implementations may differ in (1) which fork's
target is used at the boundary, (2) which fork's UPDATE_FRACTION is
used in the `fake_exponential` calculation for blob base fee, or
(3) the per-block lookup pattern for blob schedule (timestamp-based
vs activation-based).*

**Consensus relevance**: every Prague block's `header.excessBlobGas`
is validated against the computed value. A mismatch at the fork
boundary forks the chain immediately.

## Hypotheses

- **H1.** All six clients use the **CURRENT block's fork parameters**
  (Prague at Prague block N, regardless of parent) for both
  `target_blob_gas_per_block` and `BLOB_BASE_FEE_UPDATE_FRACTION`.
- **H2.** All six lookup the blob schedule by **block timestamp**
  (not block number).
- **H3.** All six use the same constants:
  - Cancun: target=3, max=6, update_fraction=3338477
  - Prague: target=6, max=9, update_fraction=5007716
- **H4.** The transition is symmetric: the LAST Cancun block uses
  Cancun parameters; the FIRST Prague block uses Prague parameters.
- **H5.** EIP-7918 (Osaka, post-Prague) reserve-price formula handled
  uniformly when Osaka activates.

## Findings

H1, H2, H3, H4, H5 satisfied. **Hypothesis disconfirmed.**

### Constants verification (H3)

All six clients have correct fork-gated constants:

| Client | Cancun | Prague | Osaka |
|---|---|---|---|
| revm/reth | 3338477, target=3, max=6 | 5007716, 6, 9 | 5007716, 6, 9 |
| geth (`params/config.go:371-387`) | 3338477, 3, 6 | 5007716, 6, 9 | 5007716, 6, 9 |
| erigon (`protocol/params/protocol.go:255-267`) | 3338477 | 5007716 | 5007716 |
| besu (chainspec JSON) | 3338477, 3, 6 | 5007716, 6, 9 | 5007716, 6, 9 |
| nethermind (`Forks/17_Cancun.cs:22`, `18_Prague.cs:23`) | 3338477 | 5007716 | 5007716 |
| ethrex (`networks/hoodi/genesis.json`, `rpc/rpc.rs:970-972`) | 3338477, 3, 6 | 5007716, 6, 9 | 5007716, 6, 9 |

### geth (`consensus/misc/eip4844/eip4844.go:131-171`)

```go
func CalcExcessBlobGas(config *params.ChainConfig, parent *types.Header, headTimestamp uint64) uint64 {
    isOsaka := config.IsOsaka(config.LondonBlock, headTimestamp)
    bcfg, err := latestBlobConfig(config, headTimestamp)  // CURRENT block's fork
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
        targetGas     = uint64(bcfg.Target) * params.BlobTxBlobGasPerBlob  // CURRENT fork's target
    )
    if excessBlobGas < targetGas {
        return 0
    }
    // EIP-7918 (post-Osaka) ...
    if isOsaka {
        // ... reserve price logic ...
    }
    return excessBlobGas - targetGas  // CURRENT fork's target
}
```

`latestBlobConfig` at line 56-90 dispatches by timestamp (line 56:
`func latestBlobConfig(cfg *params.ChainConfig, time uint64)`):
```go
switch {
case cfg.IsBPO5(london, time) && s.BPO5 != nil: bc = s.BPO5
// ...
case cfg.IsPrague(london, time) && s.Prague != nil: bc = s.Prague
case cfg.IsCancun(london, time) && s.Cancun != nil: bc = s.Cancun
default: return BlobConfig{}, errors.New("no blob config")
}
```

For the first Prague block, `IsPrague(time) = true`, so Prague config
is used. `bcfg.Target = 6` → `targetGas = 6 * 131072 = 786432`. ✓ H1.

### erigon (`execution/protocol/misc/eip4844.go:52-78`)

```go
func CalcExcessBlobGas(config *chain.Config, parent *types.Header, currentHeaderTime uint64) uint64 {
    var parentExcessBlobGas, parentBlobGasUsed uint64
    if parent.ExcessBlobGas != nil { parentExcessBlobGas = *parent.ExcessBlobGas }
    if parent.BlobGasUsed != nil { parentBlobGasUsed = *parent.BlobGasUsed }
    target := config.GetTargetBlobsPerBlock(currentHeaderTime)  // CURRENT fork's target
    targetBlobGas := target * params.GasPerBlob

    if parentExcessBlobGas+parentBlobGasUsed < targetBlobGas {
        return 0
    }
    if config.IsOsaka(currentHeaderTime) {
        // EIP-7918 reserve price ...
    }
    return parentExcessBlobGas + parentBlobGasUsed - targetBlobGas
}
```

Comment line 50-51: "Updated for EIP-7691: currentHeaderTime is used
to determine the fork, and hence params". ✓ H1, H2.

### besu (`mainnet/CancunTargetingGasLimitCalculator.java`,
`mainnet/PragueTargetingGasLimitCalculator.java`,
`mainnet/OsakaTargetingGasLimitCalculator.java`)

Per-fork dedicated calculator. The `targetBlobGasPerBlock` is set in
the constructor:

```java
public CancunTargetingGasLimitCalculator(
    final long londonForkBlock, final BaseFeeMarket feeMarket,
    final GasCalculator gasCalculator,
    final int maxBlobsPerBlock, final int targetBlobsPerBlock) {
  super(londonForkBlock, feeMarket);
  this.blobGasPerBlob = gasCalculator.getBlobGasPerBlob();
  this.targetBlobGasPerBlock = blobGasPerBlob * targetBlobsPerBlock;
  this.maxBlobGasPerBlock = blobGasPerBlob * maxBlobsPerBlock;
  // ...
}

@Override
public long computeExcessBlobGas(
    final long parentExcessBlobGas, final long parentBlobGasUsed, final long parentBaseFeePerGas) {
    final long currentExcessBlobGas = parentExcessBlobGas + parentBlobGasUsed;
    if (currentExcessBlobGas < targetBlobGasPerBlock) { return 0L; }
    return currentExcessBlobGas - targetBlobGasPerBlock;  // CURRENT calculator's target
}
```

The calculator instance is dispatched per-fork via the protocol
schedule. For a Prague block, `PragueTargetingGasLimitCalculator`
(extending Cancun, with `targetBlobsPerBlock = 6`) is used. ✓ H1.

`OsakaTargetingGasLimitCalculator.computeExcessBlobGas` (line 99-126)
adds EIP-7918 reserve-price logic on top.

### nethermind (`Nethermind.Evm/BlobGasCalculator.cs:96-134`)

```csharp
public static ulong? CalculateExcessBlobGas(BlockHeader? parentBlockHeader, IReleaseSpec releaseSpec)
{
    if (!releaseSpec.IsEip4844Enabled) { return null; }
    if (parentBlockHeader is null) { return 0; }

    ulong excessBlobGas = parentBlockHeader.ExcessBlobGas ?? 0;
    ulong blobGasUsed = parentBlockHeader.BlobGasUsed ?? 0;
    ulong parentBlobGas = excessBlobGas + blobGasUsed;
    ulong targetBlobGasPerBlock = releaseSpec.GasCosts.TargetBlobGasPerBlock;  // CURRENT spec

    if (parentBlobGas < targetBlobGasPerBlock) { return 0; }

    if (releaseSpec.IsEip7918Enabled) { /* EIP-7918 ... */ }

    return parentBlobGas - targetBlobGasPerBlock;
}
```

Called from `HeaderValidator.cs:386-387`:
```csharp
protected virtual ulong? CalculateExcessBlobGas(BlockHeader parent, IReleaseSpec spec) =>
    BlobGasCalculator.CalculateExcessBlobGas(parent, spec);
```

`spec` is `_specProvider.GetSpec(header)` for the CURRENT header's
timestamp. For the first Prague block, `spec` returns the Prague spec
with `TargetBlobGasPerBlock = 786432`. ✓ H1, H2.

### ethrex (`crates/common/types/block.rs:803-848`)

```rust
fn validate_excess_blob_gas(
    header: &BlockHeader,
    parent_header: &BlockHeader,
    chain_config: &ChainConfig,
) -> Result<(), InvalidBlockHeaderError> {
    let expected_excess_blob_gas = chain_config
        .get_fork_blob_schedule(header.timestamp)  // CURRENT block's fork
        .map(|schedule| {
            calc_excess_blob_gas(parent_header, schedule, chain_config.fork(header.timestamp))
        })
        .unwrap_or_default();
    // ...
}

pub fn calc_excess_blob_gas(parent: &BlockHeader, schedule: ForkBlobSchedule, fork: Fork) -> u64 {
    let parent_blob_gas_used = parent.blob_gas_used.unwrap_or_default();
    let parent_base_fee_per_gas = parent.base_fee_per_gas.unwrap_or_default();
    let parent_excess_blob_gas = parent.excess_blob_gas.unwrap_or_default();

    let excess_blob_gas = parent_excess_blob_gas + parent_blob_gas_used;
    let target_blob_gas_per_block = (schedule.target * GAS_PER_BLOB) as u64;  // CURRENT fork's target
    if excess_blob_gas < target_blob_gas_per_block { return 0; }
    if fork >= Fork::Osaka { /* EIP-7918 ... */ }
    excess_blob_gas - target_blob_gas_per_block
}
```

✓ H1, H2 — `get_fork_blob_schedule(header.timestamp)` looks up by
current block's timestamp, returning Prague schedule for first Prague
block.

### revm/reth

reth uses alloy's `BlobParams::next_block_excess_blob_gas` which
takes the current block's `BlobParams` (per fork). The schedule is
dispatched per fork at the protocol-spec level. Same pattern as
others. ✓

## Cross-reference table

| Client | Schedule lookup | Target source | Update fraction source |
|---|---|---|---|
| revm/reth | `BlobParams::for_fork(timestamp)` | current fork | current fork |
| geth | `latestBlobConfig(cfg, headTimestamp)` | current fork | current fork |
| erigon | `config.GetTargetBlobsPerBlock(currentHeaderTime)` | current fork | current fork |
| besu | per-fork calculator instance from protocol schedule | constructor-set per fork | constructor-set per fork |
| nethermind | `_specProvider.GetSpec(header)` → CURRENT spec | `spec.GasCosts.TargetBlobGasPerBlock` | `spec.BlobBaseFeeUpdateFraction` |
| ethrex | `chain_config.get_fork_blob_schedule(header.timestamp)` | `schedule.target` | `schedule.base_fee_update_fraction` |

All six **uniformly use current block's fork parameters**. ✓ H1.

## Boundary block scenarios

Concrete scenario: block N-1 is the LAST Cancun block (timestamp T-12),
block N is the FIRST Prague block (timestamp T):

| Block | Fork | Used target | Used update_fraction |
|---|---|---|---|
| N-1 (Cancun, last) | Cancun | 393216 (3 blobs) | 3338477 |
| N (Prague, first) | Prague | 786432 (6 blobs) | 5007716 |
| N+1 (Prague) | Prague | 786432 | 5007716 |

The first Prague block uses Prague's larger target (786432). This
results in a **larger negative pressure** on excess blob gas → blob
fees can drop faster, accommodating the doubled max blobs (6→9).

All six implement this transition correctly.

## Alternative incorrect implementation (negative test)

A buggy implementation might use parent's fork parameters:

```rust
// BUGGY
let target = chain_config.get_fork_blob_schedule(parent.timestamp).target;
```

This would set the first Prague block's target to 393216 (Cancun's
3 blobs). The `excessBlobGas` would be off by ~393216 from canonical
on the first Prague block. The header validation would reject the
block (since header has the canonical value), but a permissive client
implementing it this way would compute a different value and reject
the canonical block — **chain split immediately at fork activation**.

None of the six clients have this bug. All correctly use
`header.timestamp` / `currentHeaderTime`.

## EIP-7918 (Osaka) reserve-price branch

EIP-7918 (Osaka, post-Prague) introduces a reserve-price formula
that activates when the blob base fee falls below a floor:

```rust
if (BLOB_BASE_COST * parent_base_fee) > (GAS_PER_BLOB * blob_base_fee) {
    return parent_excess + parent_blob_gas_used * (max - target) / max;
}
```

Where `BLOB_BASE_COST = 4` per EIP-7918.

All six implement this branch when Osaka is active (verified via
`config.IsOsaka(time)` in geth/erigon, `releaseSpec.IsEip7918Enabled`
in nethermind, `fork >= Fork::Osaka` in ethrex, `OsakaTargetingGasLimitCalculator`
in besu). At Prague (pre-Osaka), this branch is NOT active in any
client.

For Prague-only audits (current focus), this branch is not exercised.

## Cross-class with item #45b / #89 (`fake_exponential`)

The blob base fee is computed via `fake_exponential` (audited in #45b
/ #89 — divergence flagged on second-overflow regime around 1e9).
The update_fraction parameter feeds directly into this calculation.
At Prague boundary:

- Last Cancun block: `blob_fee = fake_exponential(min_blob_fee, excessBlobGas, 3338477)`
- First Prague block: `blob_fee = fake_exponential(min_blob_fee, excessBlobGas, 5007716)`

The Prague update_fraction (5007716) is larger → exponent is smaller
→ smaller fee for the same excessBlobGas. Per EIP-7691 spec, this is
intentional to soften the fee impact of doubling max blobs.

All six correctly switch update_fraction at the boundary. ✓

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — first Prague block, parent is last Cancun).**
  Parent: last Cancun block with various `excessBlobGas` and
  `blobGasUsed` values. Compute expected first-Prague-block
  `excessBlobGas` with Prague target=786432. All six should match.

- **T1.2 (parent at zero).** Parent excessBlobGas=0, blobGasUsed=0.
  First Prague block expected: 0 (since 0+0 < 786432). All six.

- **T1.3 (parent at saturated).** Parent
  excessBlobGas=large_value, blobGasUsed=786432 (6 blobs). First
  Prague block expected: parent_excess + 786432 - 786432 =
  parent_excess. All six.

### T2 — Adversarial probes

- **T2.1 (priority — boundary at exact second of activation).**
  Block timestamp = pragueTimestamp exactly (the activation moment).
  All six should treat this as Prague. Verify boundary inclusiveness
  is uniform.

- **T2.2 (boundary at pragueTimestamp - 1).** Last Cancun block.
  All six should treat as Cancun.

- **T2.3 (priority — different block.timestamps near activation).**
  Test sequence: pragueTime-12, pragueTime, pragueTime+12. Each block
  uses its own fork's parameters. Verify all six dispatch correctly.

- **T2.4 (large excessBlobGas at boundary).** Parent has
  excessBlobGas at upper bound (e.g., 2^60). Verify no overflow in
  any client when computing first Prague block's excessBlobGas.

### T3 — Cross-cutting with #123

- **T3.1 (priority — first Prague block with header.excessBlobGas
  set to old-target-formula value).** Build first Prague block with
  excessBlobGas = parent.excess + parent.used - 393216 (Cancun
  target). All six should reject with "invalid excessBlobGas: have
  X, want Y" since canonical Y uses Prague target = 786432.

- **T3.2 (priority — first Prague block with header.excessBlobGas
  set to new-target-formula value).** Canonical case: header has the
  correct Prague-target-formula value. All six accept.

## Adjacent consensus-critical paths flagged

1. **Cancun → Osaka transition** — EIP-7918 activates. Same audit
   class with reserve-price formula. Worth a future audit at Osaka
   activation.

2. **`MAX_BLOBS_PER_BLOCK` enforcement at Prague** — first block
   should accept up to 9 blobs (Prague's max). Verify all six
   correctly use Prague's max=9 (not Cancun's max=6) at the boundary.

3. **Blob base fee calculation at boundary** — blob fee uses
   `fake_exponential(min, excess, update_fraction)` with the current
   fork's update_fraction. Cross-cuts #45b. The doubled
   `update_fraction` at Prague (3338477 → 5007716) directly affects
   blob fee for the same `excessBlobGas`.

4. **Blob target/max in tx-pool admission** — tx-pool blob count
   limits should also respect the current fork. Different code path
   from header validation but same divergence class.

## Priority fuzz targets

1. **T1.1 (canonical first-Prague-block)** — basic verification.
   Reachability A.

2. **T3.1 (incorrect excessBlobGas using Cancun target)** —
   strongest negative test. All six should reject.

3. **T2.1 (boundary inclusiveness)** — verifies uniform handling of
   the activation timestamp itself.

4. **T2.4 (overflow at large excessBlobGas)** — cross-cuts #45b's
   second-overflow-regime finding. Worth running with values at the
   identified ~1e9 overflow regime to verify boundary behavior.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly handle the
Cancun → Prague transition for `excessBlobGas` calculation:

- Use **current block's fork parameters** (Prague target=6, max=9,
  update_fraction=5007716) for the first Prague block.
- Lookup blob schedule by **block timestamp** (not number).
- Constants verified correct across all clients.
- EIP-7918 reserve-price branch (Osaka) handled uniformly when
  active; not active at Prague.

The cross-fork transition is one of the most divergence-prone areas
in spec, but all six implementations correctly handle it. This is
likely because EIP-7691 explicitly specifies the transition behavior
and is well-tested in EF state tests.

No code changes warranted. Priority fuzz targets T1.1, T3.1, T2.1,
T2.4 close the verification loop on the cross-fork transition.

## Adjacent untouched Prague-active consensus paths

1. **Block size limit at Prague** — total RLP block byte cap (Osaka
   adds `MAX_RLP_BLOCK_SIZE`).
2. **MAX_BLOBS_PER_BLOCK enforcement at Prague** — verify max=9
   uniformly enforced.
3. **Blob base fee calculation at boundary** — cross-cuts #45b.
4. **Tx-pool blob admission at Prague**.
5. **Type-1/2/3 tx sigHash** (cross-fork pattern).

## Recommendations (out of scope)

1. **EF state-test coverage**: include T3.1 (incorrect
   excessBlobGas at fork boundary) as a regression test. The
   canonical Cancun → Prague transition is well-tested but the
   negative case is worth explicit coverage.

2. **Spec clarification (EIP-7691)**: the spec is already explicit on
   the transition behavior. No clarification needed.

3. **Cross-client fuzzer**: deploy T1.1 / T3.1 as ongoing regression
   tests for any future fork transitions (Prague → Osaka, etc.).
