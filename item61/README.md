---
item: 61
title: EIP-4844 blob transactions + EIP-7691 Prague blob-count increase — cross-client audit
status: no-new-divergence-pending-fuzzing
date_audited: 2026-04-21
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
see_also: [item45b]
---

# 61. EIP-4844 blob transactions + EIP-7691 Prague blob-count bump

**Status: No new forking divergence found.** The `fake_exponential` u128-overflow split (revm/reth vs others) is already catalogued as [item #45b](../item45b/README.md) / D5; this audit re-confirms it on the Prague schedule and rules out new splits across the other 8 surfaces. All six clients agree on the Prague schedule constants (target=6, max=9, `update_fraction=5_007_716`), the per-tx blob cap (effectively block-max at Prague; per-tx `=6` only starts at Osaka), `blob_gas_used` header validation, versioned-hash validation, opcode semantics, and fee/pricing checks.

## Scope

Cancun (EIP-4844) introduced blob-carrying transactions (type `0x03`) with a separate "blob gas" fee market. Prague (EIP-7691) bumps three schedule constants:

|            | Cancun    | **Prague** | Osaka (FYI) |
|------------|-----------|------------|-------------|
| target     | 3         | **6**      | 6 (same)    |
| max        | 6         | **9**      | 9 (same)    |
| update_fraction | 3_338_477 | **5_007_716** | 5_007_716 (same) |

Osaka adds EIP-7918 (base-fee-bounded blob pricing) and EIP-7594/EIP-7892 (`MAX_BLOBS_PER_TX = 6`). Those are out of Prague scope and are only noted below where a client's code path for them is interleaved with the Prague path.

Nine surfaces compared bit-for-bit:
1. Prague schedule constants (target / max / update_fraction)
2. `excess_blob_gas` header derivation
3. `fake_exponential` / `get_base_fee_per_blob_gas`
4. `blob_gas_used` header validation (`% GAS_PER_BLOB == 0` and `≤ max_blob_gas_per_block`)
5. Blob transaction validation (to ≠ None, non-empty list, `blob[0] == 0x01`, `max_fee_per_blob_gas ≥ block_blob_gas_price`)
6. Balance check (`gasLimit * gasFeeCap + value + blob_gas * max_fee_per_blob_gas`)
7. `BLOBHASH` (0x49) opcode
8. `BLOBBASEFEE` (0x4a) opcode
9. Per-tx blob count cap (Prague has none; Osaka adds 6)

## 1. Prague schedule constants

| Client | Site | `target / max / update_fraction` |
|---|---|---|
| geth | [`params/config.go:354-358`](../go-ethereum/params/config.go) | `6 / 9 / 5_007_716` (`DefaultPragueBlobConfig`) |
| besu | [`BlobSchedule.java:22-30`](../besu/config/src/main/java/org/hyperledger/besu/config/BlobSchedule.java) | `6 / 9 / 5_007_716` (`PRAGUE_DEFAULT`) |
| reth | [`crates/chainspec/src/spec.rs:2850-2878`](../reth/crates/chainspec/src/spec.rs) (test config shows test-mode 3/6/3338477; mainnet config uses `alloy::BlobParams::prague()` which is `6/9/5_007_716`) | `6 / 9 / 5_007_716` (mainnet) |
| revm | [`crates/primitives/src/eip4844.rs:31-44`](../revm/crates/primitives/src/eip4844.rs) | `TARGET_BLOB_NUMBER_PER_BLOCK_PRAGUE=6`, `MAX_BLOB_NUMBER_PER_BLOCK_PRAGUE=9`, `BLOB_BASE_FEE_UPDATE_FRACTION_PRAGUE=5_007_716` |
| ethrex | [`crates/common/types/blobs_bundle.rs`](../ethrex/crates/common/types/blobs_bundle.rs), [`crates/vm/levm/src/constants.rs:51-67`](../ethrex/crates/vm/levm/src/constants.rs) | `MAX_BLOB_COUNT_ELECTRA = 9` (Electra==Prague); schedule drawn from chain-config |
| nethermind | [`Specs/Forks/18_Prague.cs:18-22`](../nethermind/src/Nethermind/Nethermind.Specs/Forks/18_Prague.cs) | `TargetBlobCount=6`, `MaxBlobCount=9`, `BlobBaseFeeUpdateFraction=5_007_716` |
| erigon | [`execution/protocol/params/protocol.go:263-268`](../erigon/execution/protocol/params/protocol.go) | `Target:6, Max:9, BaseFeeUpdateFraction:5_007_716` (`DefaultPragueBlobConfig`) |

Unanimous.

## 2. `excess_blob_gas` header derivation

Canonical formula (Cancun/Prague):
```
excess = parent.excess_blob_gas + parent.blob_gas_used
if excess < target_blob_gas: return 0
return excess - target_blob_gas
```

| Client | Site |
|---|---|
| geth | [`consensus/misc/eip4844/eip4844.go:62-82`](../go-ethereum/consensus/misc/eip4844/eip4844.go) — `CalcExcessBlobGas`; **no EIP-7918 branch** (Osaka not yet active in source) |
| besu | [`CancunTargetingGasLimitCalculator.java:52-61`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/CancunTargetingGasLimitCalculator.java); Osaka overrides at [`OsakaTargetingGasLimitCalculator.java:99-126`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/OsakaTargetingGasLimitCalculator.java) (EIP-7918) |
| reth/revm | [`crates/context/interface/src/block/blob.rs:30-75`](../revm/crates/context/interface/src/block/blob.rs) — uses `BlobParams` from chain-spec; Osaka path via `max_blobs_per_tx` / EIP-7918 in `alloy_eips` |
| ethrex | [`crates/common/types/block.rs:810-848`](../ethrex/crates/common/types/block.rs) — `calc_excess_blob_gas`; Osaka EIP-7918 branch at 836-847 |
| nethermind | [`Evm/BlobGasCalculator.cs:103-148`](../nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs) — `CalculateExcessBlobGas`; Osaka EIP-7918 branch checked via `releaseSpec.IsEip7918Enabled` |
| erigon | [`execution/protocol/misc/eip4844.go`](../erigon/execution/protocol/misc/eip4844.go) — `CalcExcessBlobGas`; Osaka EIP-7918 branch present |

For Prague the formula is identical across all six. Osaka's EIP-7918 branch (which bounds the blob base fee by the execution-layer base fee) is implemented by besu/revm/ethrex/nethermind/erigon; geth's in-tree source snapshot does not yet contain it but that is Osaka-scope and out of this audit.

## 3. `fake_exponential` — the D5 split (already item #45b)

Taylor approximation of `factor · e^(numerator/denominator)`:
```
i = 1; output = 0; accum = factor * denominator
while accum > 0:
    output += accum
    accum = (accum * numerator) / (denominator * i)
    i += 1
return output / denominator
```

Three implementation families:

| Family | Clients | Arithmetic | Overflow |
|---|---|---|---|
| **Big-integer** (arbitrary precision) | geth, besu | `big.Int` / `BigInteger` | cannot overflow |
| **Bounded with explicit overflow detection** | erigon, nethermind, ethrex | uint256 / ulong / u64 with `checked_mul`/`checked_add` | returns error, block rejected |
| **Bounded without overflow check** | revm, reth | raw `u128` multiplication | **panics in debug, wraps in release** |

The third family is the splitting surface, already audited as [item #45b](../item45b/README.md) ("D5" in the worklog). With Prague `update_fraction = 5_007_716`:
- `accum_1 = 1 · 5_007_716` = `~5.0e6`
- Every subsequent step multiplies `accum` by `excess_blob_gas` and divides by `5_007_716 · i`.
- Overflow happens when `accum * numerator` exceeds `2^128 ≈ 3.4e38`.
- For revm's u128 path, an adversarially-crafted header with `excess_blob_gas > 2^60` pushes `accum` above the u128 ceiling inside the first few iterations.
- **Prague scope confirmation**: the u128 path is reached with the Prague `update_fraction=5_007_716` *and* a `blob_gas_used` header value >≈ `2^60`, which in turn requires `parent.excess_blob_gas + parent.blob_gas_used ≥ 2^60`. Mainnet headers can never reach this (blob_gas_used ≤ `9 · 131072 = 1_179_648` per block), but a locally-constructed fixture with an arbitrary header value does.

Prague does not introduce new vulnerability relative to Cancun on this front — the update_fraction change (3_338_477 → 5_007_716) moves the overflow threshold by only ~50%; the split is the same split.

Reference code sites (for completeness, since the reader may want to verify Prague constants flow into the same buggy code):
- geth: [`consensus/misc/eip4844/eip4844.go:91-118`](../go-ethereum/consensus/misc/eip4844/eip4844.go)
- besu: [`mainnet/feemarket/BlobFeeMarket.java`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/feemarket/BlobFeeMarket.java)
- erigon: [`execution/protocol/misc/eip4844.go` → `FakeExponential`](../erigon/execution/protocol/misc/eip4844.go)
- ethrex: [`crates/common/types/block.rs:476-524`](../ethrex/crates/common/types/block.rs) (returns `FakeExponentialError`)
- nethermind: [`Nethermind.Evm/BlobGasCalculator.cs:22-75`](../nethermind/src/Nethermind/Nethermind.Evm/BlobGasCalculator.cs) — `FakeExponentialOverflow` with overflow flag
- **revm / reth**: [`crates/context/interface/src/block/blob.rs:83-100`](../revm/crates/context/interface/src/block/blob.rs) — raw u128

## 4. `blob_gas_used` header validation

All six clients verify:
(a) header field is present post-Cancun,
(b) `blob_gas_used % 131_072 == 0`,
(c) `blob_gas_used ≤ max_blob_gas_per_block = max_blobs · 131_072` = `1_179_648` at Prague,
(d) sum of `GAS_PER_BLOB · len(tx.blob_versioned_hashes)` across block txs equals the header value.

| Client | Site |
|---|---|
| geth | [`consensus/misc/eip4844/eip4844.go:42-56`](../go-ethereum/consensus/misc/eip4844/eip4844.go) — `VerifyEIP4844Header` |
| besu | `BlockHeaderValidator` + `ExcessBlobGasCalculator` (sums tx blobs and compares) |
| reth | [`crates/consensus/common/src/validation.rs:79-85, 237-265`](../reth/crates/consensus/common/src/validation.rs) — `validate_body_against_header` + `validate_4844_header_standalone` |
| revm | header validation lives in the caller (revme) — sum-of-blobs is enforced by `validate_eip4844_tx` per tx |
| ethrex | [`crates/common/validation.rs:279-305`](../ethrex/crates/common/validation.rs) — `BlobGasUsedMismatch` |
| nethermind | [`Blockchain/Validators/ShardBlobBlockValidator.cs`](../nethermind/src/Nethermind/Nethermind.Blockchain/Validators/ShardBlobBlockValidator.cs) — checks (a)-(c); [`BlockProcessor`](../nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs) checks (d) |
| erigon | `execution/stagedsync/stage_headers.go` + `ValidateBlobs` |

Unanimous.

## 5. Blob transaction validation

Spec requires:
- `tx.to != None` (no contract creation)
- `len(blob_versioned_hashes) ≥ 1`
- each `h[0] == 0x01` (`VERSIONED_HASH_VERSION_KZG`)
- `max_fee_per_blob_gas ≥ block.blob_gas_price`
- `len(blob_versioned_hashes) ≤ max_blob_count` (= 9 at Prague via block cap)

| Client | Site |
|---|---|
| geth | [`core/state_transition.go:260-395`](../go-ethereum/core/state_transition.go) — `preCheck`; `kzg4844.IsValidVersionedHash` at [`crypto/kzg4844/kzg4844.go:165-168`](../go-ethereum/crypto/kzg4844/kzg4844.go) |
| besu | `MainnetTransactionValidator.validateBlobTransaction` |
| reth/revm | [`crates/handler/src/validation.rs:80-117, 177-189`](../revm/crates/handler/src/validation.rs) — `validate_eip4844_tx` |
| ethrex | [`crates/vm/levm/src/hooks/default_hook.rs:495-514`](../ethrex/crates/vm/levm/src/hooks/default_hook.rs) — block-max check; Osaka-only `MAX_BLOB_COUNT_TX` check at 508-514 |
| nethermind | [`Consensus/Validators/TxValidator.cs:255+`](../nethermind/src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs) — `MaxBlobCountBlobTxValidator` |
| erigon | [`execution/protocol/txn_executor.go:267-271`](../erigon/execution/protocol/txn_executor.go) — Osaka-only `MaxBlobsPerTxn` check; KZG versioned-hash check in `ValidateBlobs` |

All six enforce (1)-(5). Failure behavior uniform: reject tx or, where the tx is in a block, reject the block.

## 6. Balance check

`balance ≥ gas_limit · max_fee_per_gas + value + blob_gas · max_fee_per_blob_gas` — geth [`core/state_transition.go:360-395`](../go-ethereum/core/state_transition.go) `buyGas` is canonical; all others match. No divergence.

## 7. `BLOBHASH` (0x49)

Pushes `tx.blob_versioned_hashes[i]` or 0 if `i` out-of-range. Cancun+.

| Client | Site |
|---|---|
| geth | [`core/vm/eips.go:277-300`](../go-ethereum/core/vm/eips.go) — `opBlobHash`: `index.LtUint64(uint64(len(BlobHashes)))` |
| besu | `BlobHashOperation` |
| reth/revm | [`crates/interpreter/src/instructions/tx_info.rs:27-37`](../revm/crates/interpreter/src/instructions/tx_info.rs) — `as_usize_saturated!(*index); blob_hash(i).unwrap_or_default()` |
| ethrex | `crates/vm/levm/src/opcodes.rs` — canonical |
| nethermind | `EvmInstructions.Blobhash` |
| erigon | `core/vm/eips.go` — aligned with geth |

Unanimous.

## 8. `BLOBBASEFEE` (0x4a)

Pushes `block.blob_gas_price`. Cancun+ (EIP-7516).

| Client | Site |
|---|---|
| geth | [`core/vm/eips.go:301-310`](../go-ethereum/core/vm/eips.go) — pushes `evm.Context.BlobBaseFee` |
| revm/reth | [`crates/interpreter/src/instructions/block_info.rs:79-85`](../revm/crates/interpreter/src/instructions/block_info.rs) — pushes `host.blob_gasprice()` (Cancun gate) |

Unanimous.

## 9. Per-tx blob count — Prague vs Osaka

Prague spec imposes **no** per-tx cap; the block max (9 blobs) is the operative cap. Osaka (EIP-7594/EIP-7892) introduces `MAX_BLOBS_PER_TX = 6`. Where clients expose a configurable `max_blobs_per_tx`, it may be set per-spec in chain config.

| Client | Prague per-tx cap | Osaka per-tx cap | Site |
|---|---|---|---|
| geth | none (block cap only) | none in source | — |
| besu | `maxBlobGasPerBlock` (no separate per-tx cap: [`CancunTargetingGasLimitCalculator.java:82-84`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/CancunTargetingGasLimitCalculator.java)) | `DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6` ([`OsakaTargetingGasLimitCalculator.java:31-84`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/OsakaTargetingGasLimitCalculator.java)) | ✓ |
| reth/revm | configurable `max_blobs_per_tx: Option<u64>` ([`crates/context/src/cfg.rs`](../revm/crates/context/src/cfg.rs)). Mainnet Prague: unset → block cap | set to 6 at Osaka via chain config | ✓ |
| ethrex | none (block cap only) | `MAX_BLOB_COUNT_TX = 6` ([`constants.rs:51-67`](../ethrex/crates/vm/levm/src/constants.rs)) enforced only for `fork >= Fork::Osaka` at [`default_hook.rs:508-514`](../ethrex/crates/vm/levm/src/hooks/default_hook.rs) | ✓ |
| nethermind | `MaxBlobsPerTx = MaxBlobCount` when EIP-7594 disabled ([`ReleaseSpec.cs:106`](../nethermind/src/Nethermind/Nethermind.Specs/ReleaseSpec.cs)) = 9 | `= Math.Min(Eip7594Constants.MaxBlobsPerTx=6, 9) = 6` | ✓ |
| erigon | none (block cap only) | `params.MaxBlobsPerTxn = 6` ([`params/protocol.go:191`](../erigon/execution/protocol/params/protocol.go)) gated on `rules.IsOsaka` ([`txn_executor.go:267-271`](../erigon/execution/protocol/txn_executor.go)) | ✓ |

Under Prague all six clients effectively allow up to 9 blobs in a single tx. Unanimous.

## Per-client source map (quick reference)

- **geth**: `consensus/misc/eip4844/eip4844.go` (schedule, `fake_exponential`, `VerifyEIP4844Header`); `core/state_transition.go:260-395` (tx validation, buyGas); `crypto/kzg4844/kzg4844.go:165-168` (versioned-hash); `core/vm/eips.go:277-310` (BLOBHASH, BLOBBASEFEE); `params/config.go:340-365` (blob config).
- **besu**: `config/src/main/java/org/hyperledger/besu/config/BlobSchedule.java` (schedule); `ethereum/core/src/main/java/.../BlobFeeMarket.java` (`fakeExponential`); `.../CancunTargetingGasLimitCalculator.java` (Prague `computeExcessBlobGas` + `transactionBlobGasLimitCap`); `.../OsakaTargetingGasLimitCalculator.java` (EIP-7918 + per-tx cap=6); tx validation in `MainnetTransactionValidator`.
- **reth**: `crates/chainspec/src/spec.rs` (BlobParams wiring); `crates/consensus/common/src/validation.rs:79-85, 237-265` (header + body blob_gas_used); delegates compute to revm + `alloy_eips`.
- **revm**: `crates/primitives/src/eip4844.rs:31-44` (Prague constants); `crates/context/interface/src/block/blob.rs:30-100` (schedule wiring + u128 `fake_exponential`); `crates/handler/src/validation.rs:80-117, 177-189` (tx validation); `crates/interpreter/src/instructions/tx_info.rs:27-37` (BLOBHASH); `crates/interpreter/src/instructions/block_info.rs:79-85` (BLOBBASEFEE); `crates/context/src/cfg.rs` (`max_blobs_per_tx`).
- **ethrex**: `crates/common/types/block.rs:476-524, 810-848` (`fake_exponential`, `calc_excess_blob_gas` with Osaka EIP-7918); `crates/common/validation.rs:279-305` (blob_gas_used sum); `crates/vm/levm/src/constants.rs:51-67` (blob-count constants); `crates/vm/levm/src/hooks/default_hook.rs:495-514` (per-tx validation).
- **nethermind**: `Nethermind.Core/Eip4844Constants.cs` and `Eip7594Constants.cs` (constants); `Nethermind.Specs/Forks/18_Prague.cs` (Prague schedule); `Nethermind.Specs/ReleaseSpec.cs:105-106` (`MaxBlobCount`, `MaxBlobsPerTx`); `Nethermind.Evm/BlobGasCalculator.cs` (`TryCalculateFeePerBlobGas`, `FakeExponentialOverflow`, `CalculateExcessBlobGas` with Osaka EIP-7918); `Nethermind.Consensus/Validators/TxValidator.cs:255+` (`MaxBlobCountBlobTxValidator`).
- **erigon**: `execution/protocol/params/protocol.go:191, 250-269` (schedule, `MaxBlobsPerTxn`); `execution/protocol/misc/eip4844.go` (`CalcExcessBlobGas` with Osaka EIP-7918, `FakeExponential` with uint256 overflow, `ValidateBlobs`); `execution/protocol/txn_executor.go:267-271` (per-tx cap Osaka-gated).

## Fuzzing vectors

- **F1 — u128 overflow on adversarial header (already item #45b / D5).** Construct a fixture block where `excess_blob_gas > 2^60` (not reachable on canonical mainnet where `blob_gas_used ≤ 1_179_648` per block, but freely settable in a custom chain config or locally-constructed tests-fork header). Expected: revm/reth panic (debug) or wrap to a wrong `blob_gas_price` (release); geth/besu/erigon/nethermind/ethrex reject the block or return the canonical large fee. This is the Prague restatement of the Cancun finding. Nothing new.

- **F2 — Max Prague blob tx (9 blobs in one tx).** Send a single blob tx with 9 `blob_versioned_hashes`. Prague has no per-tx cap; this must succeed on all six clients. If it fails on any client it indicates a premature per-tx cap (e.g. Osaka's 6 being applied to Prague).

- **F3 — Blob count boundary at block cap.** Block containing two blob txs with 5 + 5 blobs (=10 > 9) must be rejected by all six; 5 + 4 (=9) must be accepted.

- **F4 — `blob_versioned_hash` first byte != 0x01.** Blob tx where some `h[0] == 0x00` or `h[0] == 0x02`. All clients must reject.

- **F5 — `max_fee_per_blob_gas` exactly one less than block blob base fee.** With `excess_blob_gas` tuned so `blob_gasprice = k`, send a tx with `max_fee_per_blob_gas = k - 1`. All clients must reject. `max_fee_per_blob_gas = k` must accept.

- **F6 — `blob_gas_used` header mismatch.** Block body has 3 blob txs totaling 4 blobs (`4 · 131_072 = 524_288`), header says `blob_gas_used = 393_216` (=3 blobs). All clients must reject. Separate vector: header `blob_gas_used = 393_217` (not a multiple of `131_072`) must be rejected by (a)-check.

- **F7 — `excess_blob_gas` derivation at clamp-to-zero boundary.** Parent with `excess_blob_gas = 0`, `blob_gas_used = 5 · 131_072 = 655_360` (below target `6 · 131_072 = 786_432`). Child `excess_blob_gas` must be `0` on all six clients.

- **F8 — `excess_blob_gas` derivation at target boundary.** Parent with `excess_blob_gas = 0`, `blob_gas_used = 6 · 131_072 = 786_432` (exactly target). Child `excess_blob_gas` must be `0` on all six clients.

- **F9 — First post-fork-activation block.** Transition block at Prague activation where parent is Cancun-format (max=6). Child `excess_blob_gas` derivation must use parent's Cancun target `= 3 · 131_072` to subtract (spec: "use parent's blob config"). Verify all six clients use the parent's target, not the child's. This is subtle because some clients gate the formula on the child's spec; geth's `CalcExcessBlobGas` resolves the config via parent-time.

- **F10 — BLOBHASH index overflow.** `PUSH32 2^256-1; BLOBHASH` — index is wider than `usize`. All clients must return `0`. revm uses `as_usize_saturated!` which saturates to `usize::MAX`; the subsequent `.unwrap_or_default()` returns 0. Geth uses `index.LtUint64(uint64(len(BlobHashes)))` which returns false for any u256 index ≥ 2^64, pushing 0. Both paths are consistent. Worth re-running on a block where `len(BlobHashes) > 0` to confirm the bounds check doesn't accidentally truncate.

## Conclusion

No new forking divergence identified in Prague EIP-4844/7691 beyond the pre-existing **revm/reth `fake_exponential` u128 overflow** (item #45b / worklog D5). Prague's schedule change (target/max 3/6 → 6/9, `update_fraction` 3_338_477 → 5_007_716) is applied uniformly by all six clients and does not shift the overflow threshold into reachable mainnet values. Per-tx blob count is unanimously un-capped at Prague (= 9 blobs per tx effective via block cap); the 6-blob cap is Osaka-only and is enforced by all clients that have Osaka implemented.

Ten fuzzing vectors recorded (F1 re-confirming D5 on Prague constants; F2–F10 targeting boundaries, validation rules, and the Cancun→Prague activation transition).
