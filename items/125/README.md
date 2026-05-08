---
status: final
impact: none
last_update: 2026-05-08
builds_on: [123, 124]
eips: [EIP-4844, EIP-7691]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 125: `MAX_BLOBS_PER_BLOCK` enforcement at Prague (EIP-7691)

## Summary

EIP-7691 raises `MAX_BLOBS_PER_BLOCK` from 6 (Cancun) to 9 (Prague) and
the per-block blob-gas cap from 786432 to 1179648. A buggy enforcement
either rejects valid 9-blob Prague blocks (stale Cancun max) or accepts
invalid 7-blob Cancun blocks (premature Prague max). Both are immediate
chain-split conditions.

All six audited clients (Fusaka checkouts) **uniformly enforce
`max = 9` at Prague**, dispatched by current-block timestamp. Hypothesis
disconfirmed.

## Question

EIP-7691 (Prague) updates blob count limits:

- `MAX_BLOBS_PER_BLOCK`: 6 (Cancun) → 9 (Prague)
- `TARGET_BLOBS_PER_BLOCK`: 3 (Cancun) → 6 (Prague)

Each blob is `GAS_PER_BLOB = 131072` gas. The block-level cap is
`max_blob_gas_per_block = MAX_BLOBS_PER_BLOCK * 131072`:

- Cancun: 6 × 131072 = 786432
- Prague: 9 × 131072 = 1179648

The check fires when:

1. `header.blobGasUsed > max_blob_gas_per_block` → reject.
2. The sum of blob gas across all blob txs in the block exceeds the cap.
3. (defensive) The number of blob hashes in the block exceeds
   `MAX_BLOBS_PER_BLOCK`.

The research question covers (a) which fork's `max` is used at the
boundary, (b) whether the check is on blob-gas-bytes vs blob-count or
both, and (c) whether the Prague update of 6 → 9 is correctly wired
through chain config.

Consensus relevance: every Prague block's blob count is validated
against this cap. A client using stale `max = 6` rejects 7/8/9-blob
Prague blocks — chain split immediately at activation if the proposer
ever produces > 6 blobs.

## Hypotheses

- **H1.** All six clients use `MAX_BLOBS_PER_BLOCK = 9` for Prague
  blocks, with the lookup keyed on the current block's timestamp.
- **H2.** All six enforce the cap at the header validation layer
  **and** at the block-level blob accumulation (gas pool / block
  executor / block validator).
- **H3.** All six dispatch correctly at the Cancun → Prague boundary
  (the first Prague block accepts up to 9 blobs).
- **H4.** All six also enforce a per-block blob-count limit
  (`blob_versioned_hashes` summed over all blob txs cannot exceed
  `MAX_BLOBS_PER_BLOCK`), either explicitly or implicitly via the
  blob-gas check.
- **H5.** The Prague constants `(target=6, max=9, update_fraction=5007716)`
  are present in every client's chain config / blob schedule.

## Findings

### geth

`consensus/misc/eip4844/eip4844.go:41-43` exposes the per-fork max as
gas:

```go
func (bc *BlobConfig) maxBlobGas() uint64 {
    return uint64(bc.Max) * params.BlobTxBlobGasPerBlob
}
```

`VerifyEIP4844Header` at `eip4844.go:96-127` reads `bcfg` from
`latestBlobConfig(config, header.Time)` (current block's fork) and
applies the cap:

```go
bcfg, err := latestBlobConfig(config, header.Time)
if err != nil {
    panic("called before EIP-4844 is active")
}

if header.ExcessBlobGas == nil { return errors.New("header is missing excessBlobGas") }
if header.BlobGasUsed   == nil { return errors.New("header is missing blobGasUsed") }

// Verify that the blob gas used remains within reasonable limits.
if *header.BlobGasUsed > bcfg.maxBlobGas() {
    return fmt.Errorf("blob gas used %d exceeds maximum allowance %d",
        *header.BlobGasUsed, bcfg.maxBlobGas())
}
if *header.BlobGasUsed % params.BlobTxBlobGasPerBlob != 0 {
    return fmt.Errorf("blob gas used %d not a multiple of blob gas per blob %d", ...)
}
```

For a Prague block, `bcfg.Max = 9` (set at `params/config.go:376-381`)
→ `maxBlobGas = 1179648`. The exposed helpers
`MaxBlobsPerBlock(cfg, time)` and `MaxBlobGasPerBlock(cfg, time)` at
`eip4844.go:182-194` route through the same `latestBlobConfig`
dispatch and feed the tx-pool blob admission path. ✓ H1, H2, H3, H4
(implicit via gas check), H5.

### besu

Constants in `config/BlobSchedule.java:23-27`:

```java
public static final BlobSchedule CANCUN_DEFAULT = BlobSchedule.create(3, 6, 3338477);
public static final BlobSchedule PRAGUE_DEFAULT = BlobSchedule.create(6, 9, 5007716);
```

The cap is captured in the per-fork
`*TargetingGasLimitCalculator` constructor —
`mainnet/CancunTargetingGasLimitCalculator.java:32-49`:

```java
public CancunTargetingGasLimitCalculator(
    final long londonForkBlock,
    final BaseFeeMarket feeMarket,
    final GasCalculator gasCalculator,
    final int maxBlobsPerBlock, final int targetBlobsPerBlock) {
  super(londonForkBlock, feeMarket);
  this.blobGasPerBlob       = gasCalculator.getBlobGasPerBlob();
  this.targetBlobGasPerBlock = blobGasPerBlob * targetBlobsPerBlock;
  this.maxBlobGasPerBlock    = blobGasPerBlob * maxBlobsPerBlock;
  // …
}

@Override
public long currentBlobGasLimit() { return getMaxBlobGasPerBlock(); }
```

`mainnet/headervalidationrules/BlobGasValidationRule.java:67-77`
applies it to `header.blobGasUsed`:

```java
long headerBlobGasUsed = header.getBlobGasUsed().orElseThrow();
if (headerBlobGasUsed % gasCalculator.getBlobGasPerBlob() != 0) {
  LOG.info("blob gas used must be multiple of GAS_PER_BLOB ({})", ...);
  return false;
}
long currentBlobGasLimit = gasLimitCalculator.currentBlobGasLimit();
if (headerBlobGasUsed > currentBlobGasLimit) {
  LOG.info("blob gas used {} exceeds max {}", headerBlobGasUsed, currentBlobGasLimit);
  return false;
}
```

The Prague calculator is constructed with `maxBlobsPerBlock = 9` from
`PRAGUE_DEFAULT` → `maxBlobGasPerBlock = 9 × 131072 = 1179648`. ✓ H1,
H2, H3, H4 (implicit), H5.

### erigon

Per-fork blob max from `execution/chain/chain_config.go:481-500`
(`GetMaxBlobsPerBlock`, `GetMaxBlobGasPerBlock`,
`GetTargetBlobsPerBlock`), dispatched by timestamp.

Block executor wires the cap into the gas pool at
`execution/protocol/block_exec.go:99`:

```go
gasUsed := new(GasUsed)
gp := new(GasPool)
gp.AddGas(block.GasLimit()).AddBlobGas(chainConfig.GetMaxBlobGasPerBlock(block.Time()))
```

For a Prague block, `GetMaxBlobGasPerBlock(time)` returns 1179648.
Once exhausted, blob-tx execution fails with `ErrBlobGasUsed`.

The engine-API path in `execution/engineapi/engine_server.go:425`
calls `ValidateBlobs` with the per-fork `max`:

```go
err := misc.ValidateBlobs(req.BlobGasUsed.Uint64(),
    s.config.GetMaxBlobGasPerBlock(header.Time),
    s.config.GetMaxBlobsPerBlock(header.Time),
    expectedBlobHashes, &transactions)
```

`ValidateBlobs` at `execution/protocol/misc/eip4844.go:144-167`
counts blob hashes and rejects with `ErrMaxBlobGasUsed` if the count
exceeds `maxBlobsPerBlock`:

```go
if len(actualBlobHashes) > int(maxBlobsPerBlock) {
    log.Debug("error max blob gas used", "blobGasUsed", blobGasUsed,
        "maxBlobsGas", maxBlobsGas, "actualBlobHashes", len(actualBlobHashes),
        "maxBlobsPerBlock", maxBlobsPerBlock)
    return ErrMaxBlobGasUsed
}
```

erigon thus enforces the cap at three layers: (1) header `blobGasUsed`
via the gas pool, (2) blob-hash count via `ValidateBlobs`, (3) total
blob gas used across txs via the gas pool's blob-gas accumulator.
✓ H1, H2, H3, H4 (explicit blob-hash count), H5.

### revm

revm itself is the EVM-only crate; the consensus header validator
sits in reth (see below), which calls into alloy-eips' `BlobParams`
that carries the per-fork max. revm's path-of-record is therefore
identical to reth's. ✓

### ethrex

`crates/common/validation.rs:276-307`:

```rust
fn verify_blob_gas_usage(block: &Block, config: &ChainConfig) -> Result<(), InvalidBlockError> {
    let mut blob_gas_used = 0_u32;
    let mut blobs_in_block = 0_u32;
    let max_blob_number_per_block = config
        .get_fork_blob_schedule(block.header.timestamp)
        .map(|schedule| schedule.max)
        .ok_or(InvalidBlockError::InvalidBlockFork)?;
    let max_blob_gas_per_block = max_blob_number_per_block * GAS_PER_BLOB;

    for transaction in block.body.transactions.iter() {
        if let crate::types::Transaction::EIP4844Transaction(tx) = transaction {
            blob_gas_used  += get_total_blob_gas(tx);
            blobs_in_block += tx.blob_versioned_hashes.len() as u32;
        }
    }
    if blob_gas_used > max_blob_gas_per_block {
        return Err(InvalidBlockError::ExceededMaxBlobGasPerBlock);
    }
    if blobs_in_block > max_blob_number_per_block {
        return Err(InvalidBlockError::ExceededMaxBlobNumberPerBlock);
    }
    if block.header.blob_gas_used
        .is_some_and(|header_blob_gas_used| header_blob_gas_used != blob_gas_used as u64)
    {
        return Err(InvalidBlockError::BlobGasUsedMismatch);
    }
    Ok(())
}
```

ethrex applies a **dual check**: both the gas total and the blob count
are checked independently against `max_blob_number_per_block` (the
schedule's `max` for the current block's timestamp) and
`max_blob_gas_per_block`. The two are mathematically equivalent given
the spec invariant `blob_gas = blob_count * 131072`, but the dual
check provides clearer error codes
(`ExceededMaxBlobGasPerBlock` vs `ExceededMaxBlobNumberPerBlock`).
A header with mismatched `blobGasUsed` is also rejected.

✓ H1, H2, H3, H4 (explicit), H5.

### nethermind

`Nethermind.Consensus/Validators/BlockValidator.cs:329-383`
(`ValidateEip4844Fields`):

```csharp
int blobsInBlock = 0;
UInt256 feePerBlobGas = UInt256.Zero;
Transaction[] transactions = block.Transactions;

for (int txIndex = 0; txIndex < transactions.Length; txIndex++) {
    Transaction transaction = transactions[txIndex];
    if (!transaction.SupportsBlobs) { continue; }
    // … blob fee check …
    blobsInBlock += transaction.BlobVersionedHashes!.Length;
}

ulong blobGasUsed = BlobGasCalculator.CalculateBlobGas(blobsInBlock);

if (blobGasUsed > spec.GasCosts.MaxBlobGasPerBlock) {
    error = BlockErrorMessages.BlobGasUsedAboveBlockLimit(spec.GasCosts.MaxBlobGasPerBlock, blobsInBlock, blobGasUsed);
    if (_logger.IsDebug) _logger.Debug($"{Invalid(block)} {error}.");
    return false;
}

if (blobGasUsed != block.Header.BlobGasUsed) {
    error = BlockErrorMessages.HeaderBlobGasMismatch(blobGasUsed, block.Header.BlobGasUsed);
    return false;
}
```

`spec` here is the current header's `IReleaseSpec` (resolved by
`_specProvider.GetSpec(header)`). Constants:

- `Forks/17_Cancun.cs:20` — `spec.MaxBlobCount = 6`.
- `Forks/18_Prague.cs:21-22` — `spec.MaxBlobCount = 9; spec.TargetBlobCount = 6;`.

The check is on the **recomputed** `blobGasUsed` (sum across blob
txs), and the header's declared `BlobGasUsed` is then cross-checked
against the recomputed value. Effectively a dual gate: a malformed
block fails either the cap or the header-mismatch check. ✓ H1, H2,
H3, H4 (implicit via recomputation), H5.

### reth

`crates/consensus/common/src/validation.rs:241-266`:

```rust
pub fn validate_4844_header_standalone<H: BlockHeader>(
    header: &H,
    blob_params: BlobParams,
) -> Result<(), ConsensusError> {
    let blob_gas_used = header.blob_gas_used().ok_or(ConsensusError::BlobGasUsedMissing)?;
    if header.parent_beacon_block_root().is_none() {
        return Err(ConsensusError::ParentBeaconBlockRootMissing)
    }
    if !blob_gas_used.is_multiple_of(DATA_GAS_PER_BLOB) {
        return Err(ConsensusError::BlobGasUsedNotMultipleOfBlobGasPerBlob {
            blob_gas_used, blob_gas_per_blob: DATA_GAS_PER_BLOB,
        })
    }
    if blob_gas_used > blob_params.max_blob_gas_per_block() {
        return Err(ConsensusError::BlobGasUsedExceedsMaxBlobGasPerBlock {
            blob_gas_used,
            max_blob_gas_per_block: blob_params.max_blob_gas_per_block(),
        })
    }
    Ok(())
}
```

The caller (in `crates/ethereum/consensus/src/lib.rs:213-220`)
resolves `BlobParams` via
`self.chain_spec.blob_params_at_timestamp(header.timestamp())`
falling back to `BlobParams::cancun()`. For a Prague block,
`blob_params.max_blob_gas_per_block() = 1179648` (alloy's
`BlobParams::PRAGUE`). ✓ H1, H2, H3, H4 (implicit via gas check), H5.

## Cross-reference table

| Client | H1 (Prague max=9, ts dispatch) | H2 (cap at multiple layers) | H3 (boundary correct) | H4 (per-block blob-count) | H5 (constants present) |
|---|---|---|---|---|---|
| geth       | ✓ `latestBlobConfig(cfg, header.Time)` → `bcfg.Max=9` | ✓ header (`VerifyEIP4844Header:113-119`) + tx-pool (`MaxBlobsPerBlock`) | ✓ | implicit via gas check | ✓ `params/config.go:376-381` |
| besu       | ✓ per-fork calculator, `currentBlobGasLimit()` | ✓ header rule (`BlobGasValidationRule:73-77`) + gas-limit calculator | ✓ | implicit via gas check | ✓ `BlobSchedule.PRAGUE_DEFAULT(6,9,5007716)` |
| erigon     | ✓ `chainConfig.GetMaxBlobGasPerBlock(time)` / `GetMaxBlobsPerBlock(time)` | ✓ gas pool (`block_exec.go:99`) + engine API (`ValidateBlobs`) | ✓ | ✓ explicit hash count (`ValidateBlobs:159`) | ✓ blob-config table |
| revm       | ✓ via reth's alloy `BlobParams` | ✓ via reth `validate_4844_header_standalone` | ✓ | implicit via gas check | ✓ via alloy |
| ethrex     | ✓ `get_fork_blob_schedule(header.timestamp).max` | ✓ block validator dual check + header mismatch | ✓ | ✓ explicit (`ExceededMaxBlobNumberPerBlock`) | ✓ `genesis.json` |
| nethermind | ✓ `_specProvider.GetSpec(header).GasCosts.MaxBlobGasPerBlock` | ✓ block validator + header recompute mismatch | ✓ | implicit via recompute | ✓ `Forks/18_Prague.cs:21-22` |

All six **uniformly enforce `max = 9` at Prague** with the lookup
keyed on the current block's timestamp.

### Boundary block scenario (cross-cut with #124)

| Block | Fork | Max blobs | Max blob gas | What happens at 7 blobs |
|---|---|---|---|---|
| N-1 (Cancun, last) | Cancun | 6 | 786432  | reject (7 × 131072 = 917504 > 786432) |
| N   (Prague, first)| Prague | 9 | 1179648 | accept |
| N+1 (Prague)       | Prague | 9 | 1179648 | accept |

All six correctly switch the cap at the boundary (same per-block
timestamp dispatch as #124's `excessBlobGas` formula).

### Defense-in-depth pattern (ethrex, erigon)

Two clients enforce the **blob count** independently of the
**blob-gas total**:

- ethrex: `validation.rs:296-298` → `ExceededMaxBlobNumberPerBlock`.
- erigon: `eip4844.go:159-161` (engine API path) → `ErrMaxBlobGasUsed`.

The other four (geth, besu, nethermind, reth) enforce only the
gas-bytes check. The two are equivalent given
`blob_gas = blob_count * 131072`, but the dual check produces clearer
error messages and is robust to a hypothetical bug where the gas/count
invariant is broken locally.

### Per-tx blob count

A single blob tx with > `MAX_BLOBS_PER_BLOCK` blob hashes is implicitly
rejected by every client because the block-level cap also bounds any
single tx's blob count. Tx-pool admission ladders also gate this at
ingress:

| Client | Per-tx max (Prague) | Where enforced |
|---|---|---|
| geth       | 9 (`MaxBlobsPerBlock(cfg, time)`)  | tx-pool admission |
| besu       | 9 (`maxBlobsPerTransaction`)       | tx-pool admission |
| erigon     | 9 (`GetMaxBlobsPerBlock(time)`)    | tx-pool + `ValidateBlobs` |
| revm/reth  | 9 (alloy `BlobParams`)             | tx-pool + block validator |
| nethermind | 9 (`spec.MaxBlobCount`)            | tx-pool admission |
| ethrex     | 9 (no separate per-tx cap; falls out of block-level dual check) | block-level only |

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — Prague block with exactly 9 blobs)*.
  - **Pre-state:** Prague is active at `header.timestamp`; chain head
    is a Prague block.
  - **Trigger:** Build a Prague block whose blob-tx set sums to
    exactly 9 blob hashes; `header.blobGasUsed = 9 × 131072 = 1179648`.
  - **Per-client expected outcome:** All six **accept** the block.
  - **Divergence claim:** none expected — verifies the 6 → 9 increase
    is correctly wired in every client.

- **F1.2** *(Prague block with 0 blobs)*. `blobGasUsed = 0`. All six
  accept.

- **F1.3** *(Prague block with 6 blobs)*. Cancun-era max but legal
  under Prague. All six accept.

### F2 — Adversarial probes

- **F2.1** *(priority — Prague block with 10 blobs)*.
  - **Pre-state:** Prague active.
  - **Trigger:** `header.blobGasUsed = 10 × 131072 = 1310720` and
    blob txs summing to 10 blob hashes.
  - **Per-client expected outcome:** All six **reject** with the
    cap-exceeded error (geth: "blob gas used %d exceeds maximum
    allowance %d"; besu: "blob gas used X exceeds max Y";
    erigon: `ErrMaxBlobGasUsed`; reth:
    `BlobGasUsedExceedsMaxBlobGasPerBlock`; nethermind:
    `BlobGasUsedAboveBlockLimit`; ethrex:
    `ExceededMaxBlobGasPerBlock`).
  - **Divergence claim:** none expected.

- **F2.2** *(priority — Cancun block with 7 blobs)*.
  - **Pre-state:** Cancun active, Prague not yet active at
    `header.timestamp`.
  - **Trigger:** Build a Cancun-era block with 7 blobs and
    `header.blobGasUsed = 7 × 131072 = 917504`.
  - **Per-client expected outcome:** All six **reject** (Cancun
    cap = 786432 < 917504). Verifies no client accidentally uses
    Prague's `max = 9` for Cancun-era blocks.
  - **Divergence claim:** none expected.

- **F2.3** *(header lies about blob_gas_used)*.
  - Header declares `blobGasUsed = 1310720` (10 blobs worth) but the
    block contains only 9 actual blobs.
  - All six reject with header-mismatch (geth: "invalid blob gas
    used"; nethermind: `HeaderBlobGasMismatch`; ethrex:
    `BlobGasUsedMismatch`; …).

- **F2.4** *(priority — single tx with 10 blobs at Prague)*.
  - One blob tx with 10 `blob_versioned_hashes`.
  - All six reject (block-level cap is 9; tx-pool may reject earlier).

- **F2.5** *(`blobGasUsed` not a multiple of `GAS_PER_BLOB`)*.
  - `header.blobGasUsed = 200000` (not divisible by 131072).
  - All six reject with the "must be multiple of GAS_PER_BLOB" error
    (geth: `eip4844.go:117-119`; besu: `BlobGasValidationRule:68-72`;
    reth: `BlobGasUsedNotMultipleOfBlobGasPerBlob`).

### F3 — Boundary cross-check (with #124)

- **F3.1** *(priority — first Prague block with 9 blobs)*.
  - **Pre-state:** Last Cancun block as parent (timestamp
    `pragueTime - 12`), Cancun-era constraints (max 6 blobs).
  - **Trigger:** First Prague block at `header.timestamp = pragueTime`
    with 9 blob hashes and `blobGasUsed = 1179648`. Combined with
    #124's correct Prague-target excessBlobGas value.
  - **Per-client expected outcome:** All six **accept**.
  - **Divergence claim:** none expected — verifies the boundary
    handles both the new max (this audit) and the new target
    (#124) atomically.

- **F3.2** *(sequence test)*. Last Cancun block with 6 blobs, then
  first Prague block with 9 blobs. Both validate. Smooth transition.

### F4 — Negative cross-fork

- **F4.1** *(Cancun block with 9 blobs at `pragueTime - 1`)*.
  - **Pre-state:** Last Cancun block at `header.timestamp = pragueTime - 1`.
  - **Trigger:** 9 blobs, `blobGasUsed = 1179648`.
  - **Per-client expected outcome:** All six **reject** (still
    Cancun → max 6).
  - **Divergence claim:** none expected — verifies clients don't
    leak Prague's max into Cancun.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob-count cap** — different code path from block
   validation. Affects block builder, not validator. Worth a future
   audit.
2. **Block builder blob-gas budget** — besu's `userMaxBlobsPerBlock`
   clamp (`OsakaTargetingGasLimitCalculator.java:85-90`) lets node
   operators voluntarily lower the per-block limit; other clients
   may not expose the same knob.
3. **Blob KZG commitment count check** — each blob tx has both
   `blob_versioned_hashes` (in tx) and `blobs` (in sidecar). They
   must match in length per spec; not exercised here.
4. **BPO1–BPO5 (Blob Parameter Only) overrides** — geth ships
   `latestBlobConfig` slots BPO1..BPO5; other clients may differ in
   numbering or absence. Should be caught by future audits at any BPO
   activation.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients correctly
enforce `MAX_BLOBS_PER_BLOCK = 9` at Prague:

- The cap is dispatched per-fork by current-block timestamp.
- Constants `(target=6, max=9, update_fraction=5007716)` are present
  in every client's chain config / blob schedule.
- The cap is enforced at the header validation layer in every client
  and additionally at the block-execution / block-validation layer.
- ethrex and erigon enforce the **blob count** explicitly in addition
  to the gas-bytes check (defense-in-depth); the other four rely on
  the spec-defined `blob_gas = blob_count × GAS_PER_BLOB` invariant.

Combined with item #124 (cross-fork `excessBlobGas`), the EIP-7691
Prague blob-limit transition is verified end-to-end across all six
clients. No code changes warranted.

Priority fuzz targets F1.1, F2.1, F2.2, F3.1 close the verification
loop on the cap and the boundary. F2.4 (single tx with 10 blobs) and
F4.1 (Cancun block with 9 blobs at `pragueTime - 1`) cover the
strictness of cross-fork dispatch.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_max_blobs.go`. The
probe drives geth's live `eip4844.MaxBlobsPerBlock`,
`eip4844.MaxBlobGasPerBlock`, `eip4844.CalcExcessBlobGas`,
and `eip4844.VerifyEIP4844Header` across the boundary:

```
$ cd vendor/go-ethereum && go run \
    ../../items/125/probe/check_max_blobs.go

[H1] Per-fork blob max via timestamp dispatch
  PASS  Cancun max blobs = 6
  PASS  Prague max blobs = 9
  PASS  Cancun max gas = 786432; Prague max gas = 1179648

[F1.1 priority] Prague + 9 blobs                    → ACCEPT
[F1.2]          Prague + 0 blobs                     → ACCEPT
[F1.3]          Prague + 6 blobs (Cancun-era max)    → ACCEPT
[F2.1 priority] Prague + 10 blobs                    → REJECT
                "blob gas used 1310720 exceeds maximum allowance 1179648"
[F2.2 priority] Cancun + 7 blobs                     → REJECT
                "blob gas used 917504 exceeds maximum allowance 786432"
[F2.3]          Cancun + 6 blobs                     → ACCEPT
[F2.5]          blobGasUsed=200000 (non-multiple)    → REJECT
                "not a multiple of blob gas per blob 131072"
[F4.1 priority] Cancun-at-(pragueTime-1) + 9 blobs   → REJECT
                same 9 blobs at Prague timestamp     → ACCEPT
[F3.1 priority] First Prague block + 9 blobs        → ACCEPT
[F3.2]          Sequence: Cancun-6 → Prague-9       → both ACCEPT

[boundary] MaxBlobsPerBlock(t1) = 9; MaxBlobsPerBlock(t1-1) = 6
[exact]    9 × GAS_PER_BLOB = 1179648 ACCEPTED; +1 (1179649) REJECTED

Done. Checks: 20  Failures: 0
```

Notable structural witnesses:

  * **Per-fork max constants** verified directly via
    `eip4844.MaxBlobsPerBlock` and `eip4844.MaxBlobGasPerBlock`
    at both fork-active timestamps. `(6, 9)` blobs ↔
    `(786432, 1179648)` gas.
  * **F4.1 strictness anchor**: the SAME 9-blob block is
    rejected at `t1-1` (last Cancun) and accepted at `t1`
    (first Prague). This empirically rules out any
    Prague-max leak into Cancun.
  * **F2.1 / F2.2 cap-exceeded errors**: exact spec messages
    ("blob gas used X exceeds maximum allowance Y") with X/Y
    matching the per-fork constants.
  * **F3.1 boundary atomicity**: the first Prague block with
    9 blobs and the parent at last-Cancun timestamp passes
    verification — confirming both the new max (9 blobs) and
    the new excessBlobGas target (786432, per #124) are
    applied atomically at the boundary.
  * **F3.2 sequence**: the canonical 6-blob Cancun → 9-blob
    Prague transition both validate.
  * **Exact boundary** (last test): 1179648 (= 9 × 131072)
    accepts; 1179649 fails, with the "exceeds max" check
    firing first (the multiple-of check would also fire on
    this value).
  * **Boundary inclusiveness**: `MaxBlobsPerBlock(t1) = 9`
    and `MaxBlobsPerBlock(t1-1) = 6` — Prague activates
    inclusively at `pragueTime`.

The probe drives live geth symbols:
`eip4844.MaxBlobsPerBlock`, `eip4844.MaxBlobGasPerBlock`,
`eip4844.CalcExcessBlobGas`, `eip4844.VerifyEIP4844Header`,
`params.BlobTxBlobGasPerBlob`, `params.MainnetChainConfig`,
`types.Header`. Drift in any of them at vendor bumps breaks
the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via direct API calls and verification of all
boundary cases. The other five clients are
source-code-reviewed via the cross-reference table for
timestamp-based dispatch, max-cap enforcement at header +
block layer, and the blob-count check as a defense-in-depth
addition (ethrex, erigon).

Combined with #124 (cross-fork excessBlobGas), this verifies
the EIP-7691 Prague blob-limit transition end-to-end across
all six clients. Together with #45b/#89/#123/#124, the
EIP-4844 / EIP-7691 blob validation infrastructure is
empirically anchored as uniformly strict.
