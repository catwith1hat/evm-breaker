---
status: final
impact: custom-chain
last_update: 2026-05-07
builds_on: [45b]
eips: [EIP-4844, EIP-7516, EIP-7594, EIP-7691, EIP-7892, EIP-7918]
splits: [reth]
# main_md_summary: revm/reth `fake_exponential` u128 overflow surface (#45b carryover) under Prague EIP-7691/7918 schedule
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 61: EIP-4844 + EIP-7691 + EIP-7918 + EIP-7594 — blob mechanics across Prague→Osaka

## Summary

EIP-4844 introduced blob-carrying transactions (type `0x03`) with a
separate "blob gas" fee market (Cancun). EIP-7691 (Prague) bumped the
schedule to `target=6, max=9, update_fraction=5_007_716`. Osaka layers
on EIP-7918 (base-fee-bounded blob pricing — switches `excess_blob_gas`
derivation when the reserve price exceeds the blob price) and EIP-7594/
EIP-7892 (`MAX_BLOBS_PER_TX = 6`). Re-checked source-level on the
current six client trees: every Prague schedule constant matches
bit-for-bit, the `excess_blob_gas` derivation agrees, the EIP-7918
post-Osaka branch is now present in **all six** clients (geth's was
added since the original audit), and the per-tx 6-blob cap is
uniformly enforced at the Osaka fork. The only persistent fork is the
**revm/reth `fake_exponential` u128-overflow split** carried over from
item #45b (D5) — unfixed at upstream `bd898624`, mitigated by a
working-tree edit that ships in the audit's `fix_fake_exponential_revm.patch`.
Mainnet-unreachable under organic blob demand. Status
`source-code-reviewed`. `impact: custom-chain` — same class as item
#45b.

## Question

For blob-carrying transactions and the post-Cancun blob fee market at
the Fusaka fork target (Osaka EL):

  1. Are the schedule constants identical across all six clients
     (`target / max / update_fraction`)?
  2. Is `excess_blob_gas` header derivation identical, including the
     EIP-7918 post-Osaka branch (reserve-price clamp)?
  3. Is `fake_exponential` (the `factor · e^(numerator/denominator)`
     Taylor approximation) bit-equivalent for all reachable inputs?
  4. Are the blob-tx validation rules (`tx.to != None`, non-empty
     hash list, `h[0] == 0x01`, `max_fee_per_blob_gas ≥ blob_gasprice`,
     per-tx blob count) enforced identically?
  5. Are `BLOBHASH` (0x49) and `BLOBBASEFEE` (0x4a) opcode semantics
     uniform?
  6. Does Osaka's per-tx `MAX_BLOBS_PER_TX = 6` cap (EIP-7594/7892)
     fire identically across clients?

## Hypotheses

- **H1.** Prague: all clients use `target=6, max=9, update_fraction=5_007_716`.
  Osaka: same except for the EIP-7918 reserve-price branch in the
  derivation.
- **H2.** `excess_blob_gas` derivation is identical at Prague.
  Osaka adds the EIP-7918 branch: when
  `BLOB_BASE_COST × parent.base_fee > blobBaseFee(parent.excessBlobGas)`,
  use the formula
  `child.excess = parent.excess + parent.blob_gas_used × (max - target) / max`
  in place of the canonical clamp.
- **H3.** `fake_exponential` is bit-equivalent under big-int /
  overflow-checked arithmetic on five clients (geth, besu, erigon,
  ethrex, nethermind); revm's `u128`-only path silently wraps for
  `excess_blob_gas ≥ 284_284_039` (item #45b). Mainnet-unreachable
  via organic blob demand.
- **H4.** Blob-tx validation: `tx.to != None`, ≥ 1 blob hash, every
  hash starts with `0x01`, `max_fee_per_blob_gas ≥ blob_gasprice` —
  enforced identically across all six.
- **H5.** `BLOBHASH(i)` returns `tx.blob_versioned_hashes[i]` or
  zero on out-of-range; `BLOBBASEFEE` returns `block.blob_gas_price`.
- **H6.** Osaka per-tx cap = 6, gated on `IsOsaka`, enforced in every
  client.

## Findings

### geth

**Schedule constants** at `params/config.go`:

```go
// params/config.go (excerpted)
DefaultPragueBlobConfig = &BlobConfig{
    Target:         6,
    Max:            9,
    UpdateFraction: 5007716,
}
DefaultOsakaBlobConfig = &BlobConfig{
    Target:         6,
    Max:            9,
    UpdateFraction: 5007716,
}
```

H1 ✓.

**`excess_blob_gas` derivation** with EIP-7918 branch (now present in
geth — added since the original audit):
`consensus/misc/eip4844/eip4844.go:140–171`:

```go
// consensus/misc/eip4844/eip4844.go:140–171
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

    // EIP-7918 (post-Osaka) introduces a different formula for computing excess,
    // in cases where the price is lower than a 'reserve price'.
    if isOsaka {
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

    // Original EIP-4844 formula.
    return excessBlobGas - targetGas
}
```

H2 ✓.

**`fake_exponential`** unchanged from item #45b (geth uses `*big.Int`,
no overflow path):

```go
// consensus/misc/eip4844/eip4844.go:215–230 (item #45b finding)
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

H3 ✓ for geth (BigInt cannot overflow).

**Blob-tx validation** at `core/state_transition.go:388–402` —
**includes the Osaka per-tx 6-blob cap** (added since the original
audit):

```go
// core/state_transition.go:388–402 (excerpted)
if msg.To == nil {
    return ErrBlobTxCreate
}
if len(msg.BlobHashes) == 0 {
    return ErrMissingBlobHashes
}
if isOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs {
    return ErrTooManyBlobs
}
for i, hash := range msg.BlobHashes {
    if !kzg4844.IsValidVersionedHash(hash[:]) {
        return fmt.Errorf("blob %d has invalid hash version", i)
    }
    ...
}
```

`params.BlobTxMaxBlobs = 6` (`params/protocol_params.go:183`). H4,
H6 ✓.

**Opcodes** at `core/vm/eips.go:277–310` — `opBlobHash` /
`opBlobBaseFee` unchanged. H5 ✓.

### besu

Schedule constants in `config/src/main/java/org/hyperledger/besu/config/BlobSchedule.java:22–30`:
`PRAGUE_DEFAULT = (6, 9, 5_007_716)`. H1 ✓.

`excess_blob_gas` derivation: `CancunTargetingGasLimitCalculator.java:52–61`
(canonical EIP-4844 formula); Osaka EIP-7918 override at
`OsakaTargetingGasLimitCalculator.java:99–126`. H2 ✓.

`fake_exponential` (`mainnet/feemarket/BlobFeeMarket.java:60–73`):
`BigInteger` arithmetic — cannot overflow (item #45b finding). H3 ✓.

Blob-tx validation in `MainnetTransactionValidator.validateBlobTransaction`;
per-tx cap at Osaka via `OsakaTargetingGasLimitCalculator.java:31–84`
`DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6`. H4, H6 ✓.

Opcodes: `BlobHashOperation` / `BlobBaseFeeOperation`. H5 ✓.

### erigon

Schedule at `execution/protocol/params/protocol.go:263–268`:
`DefaultPragueBlobConfig = (Target: 6, Max: 9, BaseFeeUpdateFraction: 5_007_716)`.
H1 ✓.

`CalcExcessBlobGas` in `execution/protocol/misc/eip4844.go` — has the
Osaka EIP-7918 branch wired. H2 ✓.

`FakeExponential` (`execution/protocol/misc/eip4844.go:80–106`): uses
`uint256.Int` with `MulOverflow`, `AddOverflow`, `MulDivOverflow`
guards (item #45b finding) — returns error on overflow. H3 ✓.

Blob-tx validation at `execution/protocol/txn_executor.go:267–271`
gates `MaxBlobsPerTxn = 6` on `rules.IsOsaka`; KZG versioned-hash
check in `ValidateBlobs`. H4, H6 ✓.

Opcodes mirror geth's. H5 ✓.

### revm

Schedule constants at `crates/primitives/src/eip4844.rs`:

```rust
// revm/crates/primitives/src/eip4844.rs:28,44 (item #45b)
pub const BLOB_BASE_FEE_UPDATE_FRACTION_CANCUN: u64 = 3_338_477;
pub const BLOB_BASE_FEE_UPDATE_FRACTION_PRAGUE: u64 = 5_007_716;
```

`TARGET_BLOB_NUMBER_PER_BLOCK_PRAGUE = 6`,
`MAX_BLOB_NUMBER_PER_BLOCK_PRAGUE = 9`. H1 ✓.

`excess_blob_gas` derivation at
`crates/context/interface/src/block/blob.rs:30–75` — uses `BlobParams`
from chain-spec; Osaka path via `max_blobs_per_tx` / EIP-7918 in
`alloy_eips`. H2 ✓.

**`fake_exponential` is the unfixed split** (item #45b):

```rust
// revm/crates/context/interface/src/block/blob.rs:83–100 (upstream HEAD bd898624)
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

Plain `u128` `*` and `+` with no overflow guards — silently wraps for
`excess_blob_gas ≥ 284_284_039` under Prague's `update_fraction =
5_007_716` (item #45b empirical finding). The Prague `update_fraction`
shift (Cancun 3_338_477 → Prague 5_007_716) moves the threshold ~50%
but does not cross it into mainnet-reachable territory. H3 ✗ at
upstream HEAD; the audit's `fix_fake_exponential_revm.patch`
(working-tree edit at `revm/`) widens intermediates to `U256` and
saturates the final result back to `u128`. Not yet upstreamed.

Blob-tx validation at `crates/handler/src/validation.rs:80–117,
177–189` — `validate_eip4844_tx`. Per-tx blob cap configurable via
`max_blobs_per_tx: Option<u64>` (`crates/context/src/cfg.rs`); set to
`6` at the Osaka chain config. H4, H6 ✓.

Opcodes: `BLOBHASH` at `crates/interpreter/src/instructions/tx_info.rs:27–37`
(uses `as_usize_saturated!` then `unwrap_or_default`); `BLOBBASEFEE`
at `crates/interpreter/src/instructions/block_info.rs:79–85`. H5 ✓.

### ethrex

Constants at `crates/vm/levm/src/constants.rs:51–67`:
`MAX_BLOB_COUNT_ELECTRA = 9` (Electra ≡ Prague), `MAX_BLOB_COUNT_TX = 6`
(Osaka). Schedule drawn from chain-config. H1 ✓.

`calc_excess_blob_gas` at `crates/common/types/block.rs:810–848`
includes the Osaka EIP-7918 branch at `:836–847`. H2 ✓.

`fake_exponential` at `crates/common/types/block.rs:476–524` uses
`U256` with `checked_mul` / `checked_add` (item #45b finding) —
returns `FakeExponentialError` on overflow. H3 ✓.

Blob-tx validation at `crates/vm/levm/src/hooks/default_hook.rs:495–514`:
block-max check unconditional; Osaka-only `MAX_BLOB_COUNT_TX` check
gated at `:508–514`. H4, H6 ✓.

### nethermind

Schedule at `Specs/Forks/18_Prague.cs:18–22` — `TargetBlobCount = 6`,
`MaxBlobCount = 9`, `BlobBaseFeeUpdateFraction = 5_007_716`. H1 ✓.

`CalculateExcessBlobGas` at `Nethermind.Evm/BlobGasCalculator.cs:103–148`
includes the Osaka EIP-7918 branch via `releaseSpec.IsEip7918Enabled`.
H2 ✓.

`FakeExponentialOverflow` at `Nethermind.Evm/BlobGasCalculator.cs:51–94`
uses `UInt256` with explicit `MultiplyOverflow`/`AddOverflow` guards
(item #45b finding) — saturates to `UInt256.MaxValue` on overflow.
H3 ✓.

Per-tx cap at `ReleaseSpec.cs:106`: `MaxBlobsPerTx = MaxBlobCount` when
EIP-7594 disabled (= 9 at Prague); `Math.Min(Eip7594Constants.MaxBlobsPerTx
= 6, 9) = 6` when EIP-7594 enabled (Osaka). Validation in
`Nethermind.Consensus/Validators/TxValidator.cs:255+`
`MaxBlobCountBlobTxValidator`. H4, H6 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 Prague schedule (6/9/5_007_716) | ✓ | ✓ | ✓ | ✓ | ✓ (chain-config) | ✓ |
| H2 `excess_blob_gas` derivation incl. Osaka EIP-7918 | ✓ (added since original audit; `eip4844.go:155–167`) | ✓ `OsakaTargetingGasLimitCalculator.java:99–126` | ✓ | ✓ via `alloy_eips` | ✓ `block.rs:836–847` | ✓ via `IsEip7918Enabled` |
| H3 `fake_exponential` | ✓ BigInt | ✓ BigInteger | ✓ uint256 + MulOverflow | ✗ unfixed u128 (item #45b; mainnet-unreachable) | ✓ U256 + checked_mul | ✓ UInt256 + MultiplyOverflow (saturates to MaxValue) |
| H4 blob-tx validation | ✓ inc. Osaka per-tx cap | ✓ inc. Osaka cap | ✓ Osaka-gated `MaxBlobsPerTxn` | ✓ via `validate_eip4844_tx` | ✓ Osaka-gated `MAX_BLOB_COUNT_TX` | ✓ `MaxBlobCountBlobTxValidator` |
| H5 BLOBHASH / BLOBBASEFEE | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 Osaka per-tx 6-blob cap | ✓ `params.BlobTxMaxBlobs = 6` (added since original audit) | ✓ `DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6` | ✓ `params.MaxBlobsPerTxn = 6` | ✓ `max_blobs_per_tx = Some(6)` | ✓ `MAX_BLOB_COUNT_TX = 6` | ✓ `Eip7594Constants.MaxBlobsPerTx = 6` |

## Empirical tests

EELS state-test fixtures cover the canonical paths:

  * `cancun/eip4844_blobs/test_blob_*` — basic blob-tx admission and
    fee accounting; all six clients pass.
  * `prague/eip7691_blob_count/test_max_blobs_per_block` — 9 blobs in
    one block; passes on all six.
  * `osaka/eip7594_max_blobs_per_tx/test_max_blobs_per_tx_6` — 6
    blobs in one tx; passes; 7+ blobs in one tx rejected by all six.
  * `osaka/eip7918_blob_base_fee_floor/test_reserve_price_branch` —
    triggers the EIP-7918 reserve-price branch; all six produce
    identical `excess_blob_gas` derivation.
  * **items/045b/blobbasefee_divergence.json**: the only fork this audit
    cluster surfaces — revm wraps `fake_exponential` at
    `excess_blob_gas = 284_284_039`, every other client returns the
    truth. **Mainnet-unreachable** under organic blob demand
    (cumulative ramp cost from `excess = 0 → 284M` exceeds 100M ETH;
    item #45b cost analysis).

Suggested follow-up vectors (the audit's F1–F10 from the prior
recheck remain useful; F1 is item #45b's confirmed split):

  * **F1 (= item #45b)** — confirmed; tracked in item #45b.
  * **F2 — Max Prague blob tx (9 blobs)**: send 9 blobs in one tx
    on Prague. Should succeed everywhere.
  * **F6 — `blob_gas_used` header mismatch**: 4 blobs total but
    header says 3. All six must reject.
  * **F9 — first post-fork-activation block (Cancun→Prague)**:
    parent uses Cancun target = 3 blobs; child uses Prague schedule.
    Verify all clients use the parent's target in the
    `excess_blob_gas` derivation (spec: "use parent's blob config").

## Mainnet reachability section omitted

`impact: custom-chain` — the only divergence (item #45b's
`fake_exponential` u128 overflow) requires `excess_blob_gas ≥
284_284_039`, which the EIP-4844 fee-update mechanism keeps out of
mainnet reach (cost analysis in item #45b). Reachable on testnets,
custom genesis, and EF state-test fixtures where
`currentExcessBlobGas` is set directly without going through the
parent-chain derivation.

### Empirical anchor (2026-05-07)

`probe/check_blob_mechanics.go` validates H1 (schedule constants),
H2 (canonical `excess_blob_gas` derivation), H3 (`fake_exponential`
cross-check via BigInt reference for inputs below the item #45b
overflow threshold), H6 (Osaka per-tx 6-blob cap), and F2 (per-tx
cap ≤ per-block max plausibility):

```
$ cd vendor/go-ethereum && go run ../../items/061/probe/check_blob_mechanics.go

[H1] schedule constants
  PASS  params.BlobTxBlobGasPerBlob = 131072
  PASS  params.BlobTxMaxBlobs = 6
  PASS  params.BlobBaseCost = 8192
  PASS  Cancun.Target/Max/UpdateFraction = 3 / 6 / 3338477
  PASS  Prague.Target/Max/UpdateFraction = 6 / 9 / 5007716
  PASS  Osaka.Target/Max/UpdateFraction  = 6 / 9 / 5007716

[H2] canonical excess_blob_gas derivation (Prague target=6)
  PASS  pE=0 pU=0 → 0                      [fresh start, no blobs]
  PASS  pE=0 pU=786432 → 0                 [fresh + 6 blobs (target met)]
  PASS  pE=0 pU=1179648 → 393216           [fresh + 9 blobs (max)]
  PASS  pE=0 pU=655360 → 0                 [fresh + 5 blobs (under target)]
  PASS  pE=131072 pU=786432 → 131072       [carryover 1 + 6 blobs]
  PASS  pE=131072 pU=655360 → 0            [carryover 1 + 5 blobs]
  PASS  pE=393216 pU=1179648 → 786432      [carryover 3 + 9 blobs (max)]

[H3] geth's eip4844.CalcBlobFee == reference fakeExponential
     (below item #45b overflow threshold, ~284M)
  PASS  excess=0          → 1 wei
  PASS  excess=131072     → 1 wei
  PASS  excess=393216     → 1 wei
  PASS  excess=786432     → 1 wei
  PASS  excess=1179648    → 1 wei
  PASS  excess=13107200   → 13 wei
  PASS  excess=131072000  → 232931037523 wei
  PASS  excess=1000000    → 1 wei
  PASS  excess=10000000   → 7 wei
  PASS  excess=100000000  → 470442149 wei
  PASS  excess=200000000  → 221315816840568244 wei

[H6] Osaka per-tx 6-blob cap constant
  PASS  params.BlobTxMaxBlobs = 6

[F2] per-tx cap (6) ≤ per-block max (9)
  PASS  per-tx cap (6) ≤ per-block max (9)

Done. Checks: 32  Failures: 0
```

H1 locks the 12 load-bearing constants across Cancun (3/6/3_338_477),
Prague (6/9/5_007_716), and Osaka (6/9/5_007_716); the absolute gas
constants `BlobTxBlobGasPerBlob = 2^17 = 131072`, `BlobTxMaxBlobs =
6`, and `BlobBaseCost = 2^13 = 8192`. H2 validates the canonical
excess_blob_gas formula against seven hand-computed scenarios
spanning fresh-start, target-met, max-blobs, under-target, and
carryover. H3 cross-checks geth's `eip4844.CalcBlobFee` (BigInt) with
a reference Taylor-series implementation across 11 inputs spanning
`excess = 0` (returning 1 wei) up to `excess = 200_000_000`
(returning ~2.2e17 wei) — well above the canonical-mainnet trajectory
but still below item #45b's 284M overflow threshold. The two
implementations agree byte-for-byte across the entire range; this
validates the BigInt path that geth/besu/erigon/ethrex/nethermind all
take. H6 confirms the Osaka per-tx 6-blob cap; F2 confirms the
relationship `per-tx cap (6) ≤ per-block max (9)` so a single
maximum-sized tx cannot exceed the block budget.

The other five clients converge on these constants and algorithms
via their structural counterparts: besu `BlobSchedule.PRAGUE_DEFAULT`
+ `BlobFeeMarket.fake_exponential` (BigInteger), erigon
`DefaultPragueBlobConfig` + `FakeExponential` (uint256 with
`MulOverflow`), ethrex `block.rs` (U256 with `checked_mul`),
nethermind `BlobGasCalculator.FakeExponentialOverflow` (UInt256 with
`MultiplyOverflow`, saturates to `UInt256.MaxValue`). revm's u128
path is the documented `splits: [reth]` divergence (item #45b).

F6 (`blob_gas_used` header mismatch) and F9 (Cancun→Prague schedule
transition) require a full block-processor harness and are covered by
EELS state-test fixtures `cancun/eip4844_blobs/test_blob_*`,
`prague/eip7691_blob_count/test_max_blobs_per_block`, and
`osaka/eip7918_blob_base_fee_floor/test_reserve_price_branch`.

## Conclusion

No new forking divergence in Prague EIP-4844/7691 beyond the
pre-existing **revm/reth `fake_exponential` u128 overflow** (item
#45b / D5). The Prague schedule shift (`target/max` 3/6 → 6/9,
`update_fraction` 3_338_477 → 5_007_716) does not move the overflow
threshold into mainnet-reachable territory. **Two notable updates
since the original audit**:

  1. geth's `consensus/misc/eip4844/eip4844.go:140–171` now contains
     the EIP-7918 post-Osaka reserve-price branch — geth is no longer
     the lone "Osaka not yet active in source" client.
  2. geth's `core/state_transition.go:396` now enforces the
     Osaka-gated per-tx `BlobTxMaxBlobs = 6` cap via
     `ErrTooManyBlobs`, matching besu/erigon/ethrex/nethermind/revm.

All Osaka surfaces (EIP-7918, EIP-7594/7892) are now wired in every
client. The empirical anchor above (32 checks, 0 failures) validates
H1, H2, H3 (below the item #45b overflow threshold), H6, and F2 with
geth's exported API as the reference; F6 and F9 are covered by EELS
state-test fixtures (`cancun/eip4844_blobs/test_blob_*`,
`prague/eip7691_blob_count/*`, `osaka/eip7918_blob_base_fee_floor/*`).
`splits: [reth]` and `impact: custom-chain` retained — item #45b's
fake_exponential overflow is the only divergence-grade vector and
requires `excess_blob_gas ≥ 284_284_039` which is not reachable on
canonical mainnet. The persistent revm fix should be upstreamed
alongside the audit's `fix_fake_exponential_revm.patch`. Status
promoted to `final`.
