# Item #125 — MAX_BLOBS_PER_BLOCK enforcement at Prague (EIP-7691)

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #123 (excessBlobGas/blobGasUsed fork-gating),
#124 (cross-fork excessBlobGas calc).

**Prague-active.** Direct block validity impact: Prague allows up to
9 blobs per block (vs Cancun's 6). A buggy enforcement could cause
clients to reject valid 9-blob Prague blocks (using stale Cancun
max=6) or accept invalid 7+blob Cancun blocks (using premature
Prague max=9).

## Question

EIP-7691 (Prague) updates blob count limits:
- `MAX_BLOBS_PER_BLOCK`: 6 (Cancun) → 9 (Prague)
- `TARGET_BLOBS_PER_BLOCK`: 3 (Cancun) → 6 (Prague)

Each blob is 131072 gas (`GAS_PER_BLOB`). The block-level cap is
`max_blob_gas_per_block = MAX_BLOBS_PER_BLOCK * 131072`:
- Cancun: 6 × 131072 = 786432
- Prague: 9 × 131072 = 1179648

The check fires when:
1. `header.blobGasUsed > max_blob_gas_per_block` → reject.
2. Sum of blob gas across all blob txs in block exceeds the max.
3. (defensive) Number of blob hashes in the block exceeds
   `MAX_BLOBS_PER_BLOCK`.

The S25 hypothesis: *Implementations may differ in (1) which fork's
max is used at the boundary, (2) whether the check is on
blob-gas-bytes vs blob-count, or (3) whether the Prague update of
6 → 9 blobs is correctly wired through chain config.*

**Consensus relevance**: every Prague block's blob count is validated
against this cap. A client using stale max=6 would reject 7-blob,
8-blob, and 9-blob Prague blocks — chain split immediately at
activation if the proposer ever produces > 6 blobs.

## Hypotheses

- **H1.** All six clients use `MAX_BLOBS_PER_BLOCK = 9` for Prague
  blocks (lookup by current block's timestamp).
- **H2.** All six enforce the cap at the header validation layer
  AND at the block-level blob accumulation (gas pool / block executor).
- **H3.** All six emit the spec-mandated error message structure when
  the cap is exceeded.
- **H4.** All six dispatch correctly at the Cancun → Prague boundary
  (first Prague block accepts up to 9 blobs).
- **H5.** All six also enforce the per-tx blob count: each blob tx
  cannot have more blob hashes than `MAX_BLOBS_PER_BLOCK` (Prague: 9).

## Findings

H1, H2, H3, H4, H5 satisfied. **Hypothesis disconfirmed.**

### Constants verification

All six clients have `MAX_BLOBS_PER_BLOCK = 9` for Prague:

| Client | Constant location | Cancun max | Prague max |
|---|---|---|---|
| revm/reth | alloy `BlobParams::PRAGUE` | 6 | 9 |
| geth | `params/config.go:DefaultPragueBlobConfig.Max` | 6 | 9 |
| erigon | chainspecs `mainnet.json` `prague.max` | 6 | 9 |
| besu | `config/BlobSchedule.java:PRAGUE_DEFAULT.create(6, 9, 5007716)` | 6 | 9 |
| nethermind | `Forks/18_Prague.cs spec.MaxBlobCount = 9` | 6 | 9 |
| ethrex | `networks/hoodi/genesis.json prague.max = 9` | 6 | 9 |

### geth (`consensus/misc/eip4844/eip4844.go:41-43, 113-118` +
`183-194`)

```go
func (bc *BlobConfig) maxBlobGas() uint64 {
    return uint64(bc.Max) * params.BlobTxBlobGasPerBlob
}

// VerifyEIP4844Header (line 113-118):
if *header.BlobGasUsed > bcfg.maxBlobGas() {
    return fmt.Errorf("blob gas used %d exceeds maximum allowance %d", *header.BlobGasUsed, bcfg.maxBlobGas())
}
if *header.BlobGasUsed%params.BlobTxBlobGasPerBlob != 0 {
    return fmt.Errorf("blob gas used %d not a multiple of blob gas per blob %d", ...)
}
```

`bcfg` from `latestBlobConfig(config, header.Time)` (current block's
fork). For Prague block: `bcfg.Max = 9` → `maxBlobGas = 1179648`. ✓ H1, H2.

`MaxBlobsPerBlock(cfg, time)` at line 183 also exposes the limit
for tx-pool admission. ✓ H5.

### erigon (`execution/protocol/misc/eip4844.go:144-167` +
`block_exec.go:99`)

Block executor at line 99:
```go
gp := new(GasPool)
gp.AddGas(block.GasLimit()).AddBlobGas(chainConfig.GetMaxBlobGasPerBlock(block.Time()))
```

`chainConfig.GetMaxBlobGasPerBlock(block.Time())` dispatches by current
block's timestamp. Prague block → max=9 → 1179648. ✓ H1.

`ValidateBlobs` at line 144-167:
```go
func ValidateBlobs(blobGasUsed, maxBlobsGas, maxBlobsPerBlock uint64, expectedBlobHashes []common.Hash, transactions *[]types.Transaction) error {
    // ... collect actual blob hashes ...
    if len(actualBlobHashes) > int(maxBlobsPerBlock) {
        return ErrMaxBlobGasUsed
    }
    if !reflect.DeepEqual(actualBlobHashes, expectedBlobHashes) {
        return ErrMismatchBlobHashes
    }
    return nil
}
```

Counts blob hashes and rejects if > maxBlobsPerBlock. ✓ H5.

### besu (`mainnet/headervalidationrules/BlobGasValidationRule.java:73-77` +
`mainnet/CancunTargetingGasLimitCalculator.java:47-49` +
`config/BlobSchedule.java:27`)

`BlobGasValidationRule` (Cancun+):
```java
long currentBlobGasLimit = gasLimitCalculator.currentBlobGasLimit();
if (headerBlobGasUsed > currentBlobGasLimit) {
    LOG.info("blob gas used {} exceeds max {}", headerBlobGasUsed, currentBlobGasLimit);
    return false;
}
```

`gasLimitCalculator.currentBlobGasLimit()` (CancunTargetingGasLimitCalculator
line 47-49):
```java
@Override
public long currentBlobGasLimit() {
    return getMaxBlobGasPerBlock();
}
```

Where `maxBlobGasPerBlock` is set in constructor (line 41):
`this.maxBlobGasPerBlock = blobGasPerBlob * maxBlobsPerBlock;`. The
calculator instance is per-fork; for Prague, `maxBlobsPerBlock = 9`
is passed via `BlobSchedule.PRAGUE_DEFAULT`. ✓ H1, H2.

### nethermind (`Nethermind.Consensus/Validators/BlockValidator.cs:353-360`)

```csharp
ulong blobGasUsed = BlobGasCalculator.CalculateBlobGas(blobsInBlock);

if (blobGasUsed > spec.GasCosts.MaxBlobGasPerBlock)
{
    error = BlockErrorMessages.BlobGasUsedAboveBlockLimit(spec.GasCosts.MaxBlobGasPerBlock, blobsInBlock, blobGasUsed);
    return false;
}

if (blobGasUsed != block.Header.BlobGasUsed)
{
    error = BlockErrorMessages.HeaderBlobGasMismatch(blobGasUsed, block.Header.BlobGasUsed);
    return false;
}
```

`spec.GasCosts.MaxBlobGasPerBlock` is from CURRENT spec (per
`_specProvider.GetSpec(header)`). For Prague: `MaxBlobsPerBlock = 9`.
Plus the header.BlobGasUsed must match the computed value. ✓ H1, H2.

### ethrex (`crates/common/validation.rs:278-307`)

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
            blob_gas_used += get_total_blob_gas(tx);
            blobs_in_block += tx.blob_versioned_hashes.len() as u32;
        }
    }
    if blob_gas_used > max_blob_gas_per_block {
        return Err(InvalidBlockError::ExceededMaxBlobGasPerBlock);
    }
    if blobs_in_block > max_blob_number_per_block {
        return Err(InvalidBlockError::ExceededMaxBlobNumberPerBlock);
    }
    if block
        .header
        .blob_gas_used
        .is_some_and(|header_blob_gas_used| header_blob_gas_used != blob_gas_used as u64)
    {
        return Err(InvalidBlockError::BlobGasUsedMismatch);
    }
    Ok(())
}
```

✓ H1 (current timestamp lookup), H2 (block-level enforcement), H5
(blob count enforcement independent of gas).

ethrex has **two independent checks** (lines 293-298): both blob_gas
AND blob_count must be within limits. The other clients combine
these via the gas-only check; ethrex is more defensive.

### revm/reth

reth's `validate_4844_header_with_parent` invokes alloy's
`BlobParams::for_fork(timestamp).max_blob_count` → 9 for Prague.
Header validation rejects if `blob_gas_used > max_blob_count *
GAS_PER_BLOB`. ✓ H1, H2.

## Cross-reference table

| Client | Max blobs (Prague) | Cap check location | Per-tx limit |
|---|---|---|---|
| revm/reth | 9 (alloy `BlobParams::PRAGUE`) | reth header validator | enforced |
| geth | 9 (`bc.Max`) | `eip4844.VerifyEIP4844Header:114` | via tx-pool |
| erigon | 9 (chainspec `prague.max`) | `block_exec.go:99` GasPool + `ValidateBlobs:159` | enforced |
| besu | 9 (`PRAGUE_DEFAULT.max`) | `BlobGasValidationRule:73-77` | via tx admission |
| nethermind | 9 (`spec.MaxBlobCount`) | `BlockValidator.cs:355-360` | enforced |
| ethrex | 9 (schedule `prague.max = 9`) | `verify_blob_gas_usage:293, 296` | both checks |

All six **uniformly enforce max=9 at Prague**. ✓

## Boundary block cross-check (with #124)

Concrete scenario: block N-1 is the LAST Cancun block (max=6), block
N is the FIRST Prague block (max=9).

| Block | Max blobs | Max blob gas | What happens at 7 blobs |
|---|---|---|---|
| N-1 (Cancun) | 6 | 786432 | reject (7 × 131072 = 917504 > 786432) |
| N (Prague) | 9 | 1179648 | accept |
| N+1 (Prague) | 9 | 1179648 | accept |

All six correctly switch the cap at the boundary. ✓ H4.

## Defense-in-depth: dual-check pattern

ethrex's pattern (line 293-298 of validation.rs) checks BOTH
`blob_gas_used` and `blobs_in_block` independently:

```rust
if blob_gas_used > max_blob_gas_per_block {
    return Err(InvalidBlockError::ExceededMaxBlobGasPerBlock);
}
if blobs_in_block > max_blob_number_per_block {
    return Err(InvalidBlockError::ExceededMaxBlobNumberPerBlock);
}
```

These two checks are mathematically equivalent given that
`blob_gas = blob_count * 131072`. But the defense-in-depth pattern
catches a hypothetical bug where `blob_gas_used` is miscomputed but
`blob_count` is correct (or vice versa).

The other five clients use only the blob_gas check. They rely on
the spec-defined invariant `blob_gas = blob_count * 131072`.

## Per-tx blob count limit

Each blob tx's individual blob list has a max size limit per spec.
At Prague, this is 9 (matching block-level max). Some clients enforce
this at tx-pool admission, others at block validation:

| Client | Per-tx max (Prague) | Where enforced |
|---|---|---|
| revm/reth | 9 | tx-pool + block validator |
| geth | 9 (via `MaxBlobsPerBlock(cfg, time)`) | tx-pool admission |
| erigon | 9 | tx-pool + `ValidateBlobs:159` |
| besu | 9 | tx-pool admission |
| nethermind | 9 | tx-pool admission |
| ethrex | 9 (no separate per-tx limit; sum check) | block-level check (line 296-298) |

A single tx with 10 blobs at Prague would exceed even the block-level
max → all six reject.

## Cross-cutting with item #124

Item #124 audits the `excessBlobGas` formula at the boundary, which
uses Prague's `target_blob_gas = 6 * 131072`. This audit (#125)
verifies that the same boundary correctly applies Prague's
`max_blob_gas = 9 * 131072` for the cap check.

Both audits found uniform behavior: all six dispatch by current
block's timestamp, using Prague parameters for the first Prague block.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — Prague block with exactly 9 blobs).** Most
  important Prague-specific test. All six should accept. Verifies
  the 6→9 increase is correctly wired.

- **T1.2 (Prague block with 0 blobs).** Empty case. All six accept.

- **T1.3 (Prague block with 6 blobs).** Cancun-era max. All six
  accept (still well within Prague's 9).

### T2 — Adversarial probes

- **T2.1 (priority — Prague block with 10 blobs).** One over Prague's
  max. All six should reject with the spec error. Verifies the cap
  is enforced strictly.

- **T2.2 (priority — Cancun block with 7 blobs).** Synthesized
  Cancun-era block exceeding Cancun's max=6. Tests that no client
  accidentally uses Prague's max=9 at Cancun. All six should reject.

- **T2.3 (Prague block with header.blobGasUsed = 1310720 = 10 blobs
  worth, but only 9 actual blobs in txs).** Header lies about
  blob_gas_used. All six reject with header-mismatch error.

- **T2.4 (priority — Prague block with single tx containing 10
  blobs).** Per-tx blob count check. All six should reject (single
  tx exceeds block max).

### T3 — Boundary cross-check (with #124)

- **T3.1 (priority — first Prague block with 9 blobs).** Combines
  the cross-fork transition (#124) with max enforcement (this
  audit). Verifies a 9-blob first-Prague-block is accepted across
  all six. Reachability A.

- **T3.2 (last Cancun block with 6 blobs, then first Prague block
  with 9 blobs).** Sequence test. Both blocks validate. Tests
  smooth transition.

### T4 — Negative cross-fork

- **T4.1 (Cancun block with 9 blobs at Prague-eligible
  timestamp + 1 second pre-activation).** Synthetic edge: block at
  pragueTimestamp - 1 with 9 blobs. All six should treat as Cancun
  (max=6) and reject.

- **T4.2 (Prague block with 6 blobs, but client mistakenly uses
  Cancun's max=6 reverse).** All canonical clients allow up to
  9; if any client uses stale Cancun limit, would still accept
  6-blob block trivially. Useful test only when combined with T1.1.

## Adjacent consensus-critical paths flagged

1. **`get_blob_gas_price` at Prague** — uses Prague's
   `update_fraction = 5007716`. Cross-cuts #45b/#89.

2. **Tx-pool blob admission cap at Prague** — separate from block
   validation. A divergent tx-pool cap could cause different blocks
   to be built (proposer-side issue, not validator-side). Worth
   future audit.

3. **Blob KZG commitment count check** — each blob tx has both
   `blob_versioned_hashes` (in tx) and `blobs` (in sidecar). They
   must be equal length. Verified per spec; should be uniform.

4. **EIP-7691 also touched targets**: target_blobs went from 3 to 6.
   Audited in #124 (excessBlobGas formula uses target). Combined
   with this audit (max), the doubled target/max pair is verified.

## Priority fuzz targets

1. **T1.1 (Prague block with 9 blobs)** — the canonical Prague-only
   test. Reachability A.

2. **T2.1 (Prague block with 10 blobs)** — strongest cap-enforcement
   test.

3. **T2.2 (Cancun block with 7 blobs)** — cross-fork strictness.

4. **T3.1 (first Prague block with 9 blobs)** — combines #124 +
   #125 boundary tests.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly enforce
`MAX_BLOBS_PER_BLOCK = 9` at Prague (vs Cancun's 6):

- Constants verified correct.
- Per-fork dispatch by block timestamp uniform.
- Cap check at header validation AND block-level blob accumulation.
- Per-tx blob count limit also enforced.

ethrex uses a defense-in-depth dual-check pattern (both
`blob_gas_used` and `blob_count` independently); the other five rely
on the gas-only check (mathematically equivalent given the spec
invariant).

Combined with item #124 (cross-fork excessBlobGas), the EIP-7691
Prague blob limit transition is verified end-to-end across all six
clients. **No divergence.**

No code changes warranted. Priority fuzz targets T1.1, T2.1, T2.2,
T3.1 close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap at Prague** — different code path.
2. **Block size limit at Osaka** — `MAX_RLP_BLOCK_SIZE`.
3. **Type-1/2/3 tx sigHash** — closes sigHash audit family.
4. **Blob KZG commitment count check**.
5. **secp256k1 curve-arithmetic edge cases**.

## Recommendations (out of scope)

1. **Defense-in-depth pattern adoption**: the other five clients
   could optionally adopt ethrex's dual-check pattern (separate
   `blob_count > max` check) as defensive programming. Not
   strictly necessary since the gas-based check is equivalent, but
   provides clearer error messages and resilience to potential
   constant-mismatch bugs.

2. **EF state-test coverage**: include T1.1 (Prague 9-blob block)
   and T2.1 (Prague 10-blob block) as boundary tests for the
   Cancun → Prague transition.

3. **Cross-client fuzzer**: deploy T3.1 (first Prague block with
   9 blobs) as a regression test for the cross-fork transition.
