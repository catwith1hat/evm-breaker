---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [45b, 61, 64, 89, 91, 110, 123, 128, 142, 153, 188, 192]
eips: [EIP-2, EIP-155, EIP-1559, EIP-2681, EIP-2718, EIP-2930, EIP-4844, EIP-7691, EIP-7702, EIP-7825, EIP-7840, EIP-7892, EIP-7918, EIP-8037]
splits: [geth, besu, erigon, reth, ethrex, nethermind]
# main_md_summary: Multi-way numeric/validation splits across all 6 clients: evm2/reth saturating_add upfront balance check (S1); besu/erigon EIP-1559 baseFee wrap vs reth/ethrex u64 cap vs geth raw-RLP >2^256 (S2); besu 2^63 crash & erigon/nethermind/ethrex/reth/geth EIP-7918 & FakeExponential splits (S3); ethrex/besu signed 64-bit gas/blobGas bugs (S5-S6); nethermind legacy v>64b, besu Type-1 8B chain_id, ethrex u64 max_fee_per_gas (S7); besu BPO3-activates-Amsterdam & reth ForkId ordering (S8)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 195: Header and transaction validation numeric overflows, scalar width bounds, and secp256k1 r in [n, p)

## Summary

A direct source audit of all six Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) at the 2026-12-13 pins across eight H2-2026 validation and numeric-boundary surfaces reveals **full 6-of-6 parity on only two sub-surfaces** — EIP-7702 `r ∈ [n, p)` rejection (Surface 4) and top-level `CREATE` at sender `nonce == 2^64 - 2` (Surface 7c) — alongside **active multi-way consensus and validation splits on Surfaces 1, 2, 3, 5, 6, 7a–b, and 8**:

1. **Surface 1 (EIP-4844 `2^256` upfront balance check — 1-vs-5 split, `splits: [reth]`):** `besu` (fixed Dec 4), `geth`, `erigon`, `ethrex`, and `nethermind` all reject `gas_limit * max_fee_per_gas + blob_gas * max_fee_per_blob_gas + value >= 2^256`. `evm2` (`reth`) computes `max_gas_cost.saturating_add(max_blob_gas_cost).saturating_add(tx.value)` (`eip4844.rs:90`, and identically across all four other tx types), clamping at `U256::MAX` and admitting invalid overflowing txs whenever `sender.balance == 2^256 - 1`.
2. **Surface 2 (EIP-1559 `parent_base_fee * gas_delta` & `next_base_fee >= 2^256` — 4-way split):** `nethermind` (fixed Dec 10) uses 320-bit wide arithmetic and rejects `next_base_fee >= 2^256`; `besu` silently wraps both `parentBaseFee.multiply(gasDelta)` and `parentBaseFee.add(feeDelta)` mod `2^256`; `erigon` wraps `next_base_fee` mod `2^256` and discards `MulDivOverflow` on odd `parent.GasLimit`; `reth` and `ethrex` (main L1 client) cap `base_fee_per_gas` at `u64` (`< 2^64`); `geth` computes exact `*big.Int` and rejects `BitLen > 256` on Engine API, but raw RLP import accepts 33-byte `header.BaseFee >= 2^256` because `Header.SanityCheck()` is uncalled dead code.
3. **Surface 3 (EIP-7918 `BLOB_BASE_COST * parent_base_fee` & `FakeExponential` bit-255 — 5-way split):** `besu` throws `ArithmeticException` via `Wei.toLong()` at `parent.BaseFee >= 2^63` and wraps `blobGasBaseFee * 131072` mod `2^256` at `>= 2^239`; `erigon` and `nethermind` wrap `8192 * parent.BaseFee` mod `2^256` at `>= 2^243`; `reth` caps `calc_blob_fee` at `u128`; `ethrex` main client (lacking `guest-program-v2`'s 512-bit fix) and `nethermind` overflow `U256` `fake_exponential` near `~2^206`, with `ethrex` collapsing `Err` to `0` and **inverting the EIP-7918 reserve branch**; `erigon` overflows `FakeExponential` at `excess = 811,346,079` (`~2^233.75`) and **panics in `NewEVMBlockContext`**; `geth` computes exact `*big.Int` but silently truncates `BLOBBASEFEE` (`0x4a`) mod `2^256` when `>= 2^256`.
4. **Surface 4 (EIP-7702 `r ∈ [n, p)` — 6-of-6 aligned):** All six clients reject `r ∈ [n, p)` (`besu` fixed Aug 20 via `AbstractSECP256.isRecoverable`; `ethrex` has a benign `>` vs `>=` off-by-one caught by `libsecp256k1`/`k256`).
5. **Surface 5 (Signed 64-bit `tx.gasLimit >= 2^63` & `header.timestamp >= 2^63`):** Osaka+ tx gas caps reject `>= 2^63` unsigned in all six clients; pre-Osaka (Prague), `ethrex` (`gas_remaining: i64 = gas_limit as i64`) and `besu` (`tx.getGasLimit() < intrinsic`) falsely reject `tx.gasLimit >= 2^63` on `block.gasLimit >= 2^63` inputs. Post-merge `header.timestamp >= 2^63` is unsigned across all six clients, with residual signed `long` bugs in `besu`'s `Hardfork.compareTo`, `getNextProtocolSpec`, and pre-merge `TimestampMoreRecentThanParent`.
6. **Surface 6 (Header `blobGasUsed % 131072 != 0` & `> maxBlobGasPerBlock` — contained header-only split):** All six reject invalid full blocks pre-execution (except `besu` post-execution for `>= 2^63`). In standalone header validation, `geth`, `erigon` (fixed Dec 11), and `reth` enforce both checks unsigned; `besu` uses signed `headerBlobGasUsed > currentBlobGasLimit` (passing multiples of `131072` `>= 2^63`); `nethermind` and `ethrex` omit both checks from header-only validators.
7. **Surface 7 (Scalar width bounds & top-level `CREATE` at `nonce == 2^64 - 2`):** Top-level `CREATE` at `2^64 - 2` is clean across all six (`nethermind` fixed Jul 28). Width splits remain: `nethermind` rejects legacy EIP-155 `v >= 2^64` (breaking valid `chain_id ∈ [2^63 - 17, 2^64 - 1]`); `besu` accepts 33-byte legacy `v` (`< 2^264`) while capping Type-1 `chain_id` at 8 bytes (Types 2–4 allow 32 bytes); `reth`, `ethrex`, and `nethermind` cap all typed `chain_id` at 64 bits; `ethrex` caps EIP-1559/4844/7702 `max_fee_per_gas` and `max_priority_fee_per_gas` at **`u64`** (`< 2^64`, requiring `>= 387,382 ETH` upfront on Prague/Osaka mainnet).
8. **Surface 8 (BPO3+ blob schedule at/after `amsterdamTime`):** Standard `amsterdamTime <= bpo3Time` consensus blob schedules resolve cleanly in all six (`ethrex` fixed Nov 13; `geth` consensus clean). Residual bugs: `besu` silently activates **all Amsterdam EIPs** when `bpo3Time` is set without `amsterdamTime` (and crashes startup on `bpo3Time < amsterdamTime`); `erigon` maps `AmsterdamTime` to key `"gloas"` instead of `"amsterdam"`; `reth` leaves `[Bpo3..Bpo5, Amsterdam]` unsorted, corrupting EIP-2124 `ForkId` when `amsterdam_time < bpo3_time`; `geth`'s `LatestFork`/`ChainConfig.BlobConfig` prematurely reports BPO3+ in `eth_config` at `AmsterdamTime`; `nethermind` orders `bogotaTime` before `bpo3Time` in `ValidateForkOrder`.

Overall classification: **`impact: custom-chain`** (every consensus divergence requires either a custom chain configuration — `chain_id >= 2^63 - 17`, `bpo3Time` without `amsterdamTime`, genesis `baseFeePerGas >= 2^63` or `excessBlobGas >= 444M`, pre-Osaka `gasLimit >= 2^63` — synthetic `2^256 - 1` balances, or mainnet capital thresholds unreachable given realistic capital such as `>= 387,382 ETH` in one EOA for `max_fee_per_gas = 2^64`).

## Question

At the 2026-12-13 client pins, which of the eight H2-2026 header/transaction numeric overflow, scalar-width, secp256k1, and BPO3+ fork-ordering fixes landed cleanly across **all six** execution clients, and which still produce cross-client consensus, header-validation, P2P `ForkId`, or RPC divergences?

Normative references in `vendor/EIPs/EIPS/`:
- `eip-155.md:20-22`: `v = {0,1} + CHAIN_ID * 2 + 35` (unbounded `CHAIN_ID`).
- `eip-1559.md:187-195, 209, 215-217`: unbounded `parent_base_fee_per_gas * gas_used_delta // parent_gas_target // 8`, `expected_base_fee_per_gas == block.base_fee_per_gas`, `max_fee_per_gas < 2**256`.
- `eip-2681.md:28-29`: reject tx with `nonce >= 2^64 - 1`; `CREATE`/`CREATE2` opcodes push `0` at `nonce == 2^64 - 1` (top-level `CREATE` at `2^64 - 2` MUST succeed).
- `eip-4844.md:261-264, 284-287`: `max_total_fee = tx.gas * tx.max_fee_per_gas + get_total_blob_gas(tx) * tx.max_fee_per_blob_gas` (`+ tx.value`); `blob_gas_used <= MAX_BLOB_GAS_PER_BLOCK` and `block.header.blob_gas_used == blob_gas_used`.
- `eip-7702.md:88-93, 107-112`: `auth.chain_id < 2**256`, `auth.nonce < 2**64`, `auth.y_parity < 2**8`, `auth.r < 2**256`, `auth.s < 2**256`; `ecrecover` requires `0 < r < n`, `0 < s <= n/2`.
- `eip-7825.md:35-42` & `eip-8037.md:40, 76`: unsigned `tx.gas <= 2^24` (Osaka) / `<= 2^32 - 1` (Amsterdam).
- `eip-7918.md:44-52`: `BLOB_BASE_COST * parent.base_fee_per_gas > GAS_PER_BLOB * get_base_fee_per_blob_gas(parent)` (`BLOB_BASE_COST = 2**13 = 8192`).
- `eip-7840.md:30-43` & `eip-7892.md:46-60, 103-125`: per-timestamp `blobSchedule` activation independent of major hardforks.

## Hypotheses

- **H1 (Upfront balance check saturation/wrap):** At least one client still saturates or wraps `gas_limit * max_fee_per_gas + blob_gas * max_fee_per_blob_gas + value` at `2^256`, admitting invalid transactions when `sender.balance == 2^256 - 1`.
- **H2 (EIP-1559 fixed-width base fee divergence):** Clients split between unbounded `big.Int`, 320-bit checked `UInt256` rejecting `>= 2^256`, wrapping `UInt256` accepting a mod-`2^256` child base fee, and `u64`-capped headers rejecting `>= 2^64`.
- **H3 (EIP-7918 & `FakeExponential` width mismatch):** Clients diverge on `BLOB_BASE_COST * parent.BaseFee` (at `2^63`, `2^64`, `2^243`), `GAS_PER_BLOB * blob_base_fee` (at `2^239`), and `fake_exponential` intermediate overflow (`u128`, `U256` early overflow, bit-255, and `>= 2^256` `BLOBBASEFEE` handling).
- **H4 (EIP-7702 `r ∈ [n, p)` crypto-backend mismatch):** At least one client permits an `r ∈ [n, p)` on-curve x-coordinate to recover an authority instead of rejecting it.
- **H5 (Signed 64-bit comparison bugs):** Signed `long`/`i64` arithmetic in JVM/Rust/Go/C# causes `tx.gasLimit >= 2^63` or `header.timestamp >= 2^63` (or `header.blobGasUsed >= 2^63`) to wrap negative and invert bounds checks.
- **H6 (Missing pre-execution `blobGasUsed` header rules):** At least one client omits `blobGasUsed % 131072 != 0` or `blobGasUsed > maxBlobGasPerBlock` in standalone header verification.
- **H7 (RLP scalar width & CREATE `2^64 - 2` nonce regressions):** Clients disagree on legacy EIP-155 `v > 64` bits (`chain_id = 2^64 - 1`), 33-byte `v`, typed `chain_id`/`max_fee_per_gas` widths, or double-check `nonce == 2^64 - 1` on top-level `CREATE` at `2^64 - 2`.
- **H8 (BPO3+ vs `amsterdamTime` shadowing/ordering):** Hardcoded fork enum or milestone order causes `amsterdamTime` to shadow `bpo3Time`, prematurely expose `bpo3` before activation, corrupt `ForkId`, or accidentally trigger Amsterdam EIPs.

## Findings

### geth

- **S1 (EIP-4844 `2^256` upfront check — clean):** `core/state_transition.go:468-521` (`buyGas`) guards `GasLimit * GasPrice`, `GasLimit * GasFeeCap`, `+ Value`, `blobGas * BlobGasFeeCap`, `+ blobBalanceCheck`, `blobGas * blobBaseFee`, and `+ blobFee` via `uint256.Int.MulOverflow`/`AddOverflow`, returning `ErrInsufficientFunds` on any `>= 2^256` overflow (strictly exceeding any 256-bit `GetBalance`). Txpool `(*Transaction).Cost()` (`core/types/transaction.go:356-367`, `core/txpool/validation.go:286-292`) uses unbounded `*big.Int`.
- **S2 (EIP-1559 near-`2^256` — raw-RLP `>= 2^256` acceptance divergence):** `consensus/misc/eip1559/eip1559.go:60-102` (`CalcBaseFee`) uses unbounded `*big.Int` (zero intermediate overflow), and `VerifyEIP1559Header` (`:50-56`) checks only `header.BaseFee.Cmp(expectedBaseFee) != 0`. `Header.BaseFee` (`core/types/block.go:86`) decodes unbounded via `rlp/decode.go:864-905` (`decodeBigInt`). While Engine API rejects `BaseFeePerGas.BitLen() > 256` (`beacon/engine/types.go:406`), `Header.SanityCheck()` (`core/types/block.go:159-163`) has **zero callers**, so raw RLP block import accepts an empty child header with 33-byte `BaseFee >= 2^256`.
- **S3 (EIP-7918 & `FakeExponential` — exact reserve math, silent `BLOBBASEFEE` truncation):** `consensus/misc/eip4844/eip4844.go:46-54, 145-168, 225-238` computes `BLOB_BASE_COST * parent.BaseFee`, `fakeExponential`, and `blobPrice` in unbounded `*big.Int` (exact at `2^63`, `2^243`, bit-255, and `>= 2^256`; minor unchecked `uint64` `parentExcessBlobGas + parentBlobGasUsed` at `:146, :163`). However, `opBlobBaseFee` (`core/vm/eips.go:286-289`) calls `scope.Stack.get().SetFromBig(evm.Context.BlobBaseFee)` **discarding the overflow bool**, silently pushing `BlobBaseFee mod 2^256` for non-blob txs when `BlobBaseFee >= 2^256`.
- **S4 (EIP-7702 `r ∈ [n, p)` — clean):** `crypto/crypto.go:240-251` (`ValidateSignatureValues`) enforces `1 <= r < secp256k1N`, `1 <= s <= secp256k1halfN`, `v ∈ {0, 1}` before `crypto.Ecrecover` across EIP-7702 (`core/types/tx_setcode.go:173`), tx signing (`core/types/transaction_signing.go:484`), and `ecrecover` precompile (`core/vm/contracts.go:328`); cgo `libsecp256k1` independently rejects `r >= n`.
- **S5 (Signed 64-bit bounds — clean):** `tx.gasLimit`, `GasPool` (`core/gaspool.go:53-59`), `CheckGasLimitCap` (`core/state_transition.go:705-713`), `Header.Time`, `isTimestampForked` (`params/config.go:1200-1205`), and `opTimestamp` (`core/vm/instructions.go:442-445`) are all unsigned `uint64`. Block `header.GasLimit <= 0x7fffffffffffffff` (`params/protocol_params.go:28`, `consensus/beacon/consensus.go:229`) protects `VerifyGaslimit`'s `int64` diff (`consensus/misc/gaslimit.go:27-41`, except synthetic pre-London `parent.GasLimit >= 2^62` doubled at exact London block).
- **S6 (`blobGasUsed` header validation — clean):** `VerifyEIP4844Header` (`consensus/misc/eip4844/eip4844.go:112-117`) checks both `*header.BlobGasUsed > bcfg.maxBlobGas()` and `*header.BlobGasUsed % 131072 != 0` pre-execution via `beacon.verifyHeader` (`consensus/beacon/consensus.go:267`).
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — clean / 256-bit cap):** `validateDecoded` (`core/types/transaction.go:234-243`) enforces `v, r, s, chainID <= 256` bits at RLP decode; `deriveChainId` (`core/types/transaction_signing.go:514-524`) supports `v > 64` bits (`chain_id = 2^64 - 1`, 66-bit `v` succeeds) while rejecting 33-byte `v` (`chain_id >= 2^255 - 17`). Top-level `CREATE` (`core/state_transition.go:586, 857-881`, `core/vm/evm.go:491-494, 586, 695-698`) does not pre-increment nonce before `evm.Create`, incrementing `2^64 - 2 -> 2^64 - 1` once.
- **S8 (BPO3+ at/after `amsterdamTime` — consensus clean, `eth_config` bug):** Consensus `eip4844.latestBlobConfig` (`consensus/misc/eip4844/eip4844.go:65-82`) checks `IsBPO5..IsCancun` directly (correct). However, `CheckConfigForkOrder` (`params/config.go:836-844`) mandates `Amsterdam <= BPO3 <= BPO4 <= BPO5`, contradicting `params/forks/forks.go:42-50` (`BPO3..BPO5 < Amsterdam`) and `LatestFork`/`ChainConfig.BlobConfig` (`params/config.go:1047-1102`): at `AmsterdamTime <= time < BPO3Time`, `LatestFork` returns `forks.Amsterdam` and `BlobConfig(forks.Amsterdam)` **prematurely returns `BPO3`/`BPO4`/`BPO5`**, corrupting `eth_config` (`internal/ethapi/api.go:1318-1347`) and `logForkReadiness` (`core/blockchain.go:3000-3008`).

### besu

- **S1 (EIP-4844 `2^256` upfront check — fixed Dec 4):** `Transaction.calculateUpfrontGasCost` (`Transaction.java:767-777`) computes exact `BigInteger` `gasLimit * gasPrice + totalBlobGas * blobGasPrice` (unsigned 64-bit `gasLimit`), `MainnetTransactionValidator.validateCostAndFee` (`:286-296`) rejects `bitLength() > 256`, and `validateForSender` (`:317-344`) verifies `value <= senderBalance.subtract(maxUpfrontGasCost)` without wrapping.
- **S2 (EIP-1559 near-`2^256` — DOUBLE WRAPPING BUG):** `LondonFeeMarket.computeBaseFee` (`LondonFeeMarket.java:87-121`) uses wrapping 256-bit `Wei` arithmetic: `parentBaseFee.multiply(gasDelta)` (`:105, :110`) silently wraps mod `2^256` whenever `parentBaseFee * gasDelta >= 2^256` (both increase and decrease branches, e.g., `parentBaseFee >= 2^233` at `gasDelta = 15M`), and `parentBaseFee.add(feeDelta)` (`:106`) wraps `next_base_fee >= 2^256` mod `2^256` — `BaseFeeMarketBlockHeaderGasPriceValidationRule` (`:54-71`) then **accepts** a child header carrying the wrapped 256-bit `baseFee`!
- **S3 (EIP-7918 & `FakeExponential` — THREE BUGS):**
  1. `ExcessBlobGasCalculator.java:40` and `BlobGasValidationRule.java:58` call `parent.getBaseFee().orElse(Wei.ZERO).toLong()`, throwing uncaught `ArithmeticException` whenever `parent.BaseFee >= 2^63` (~9.22 ETH/gas).
  2. `OsakaTargetingGasLimitCalculator.java:127` computes `blobGasBaseFee.toUInt256().multiply(blobGasPerBlob)` in wrapping `UInt256` — wraps mod `2^256` for `blobGasBaseFee >= 2^239`, flipping the EIP-7918 reserve branch (`:129-135`); `:113-116` also uses signed `long` addition/comparison for `currentExcessBlobGas`.
  3. `BlobFeeMarket.java:49-74` computes `fakeExponential` in `BigInteger` (exact through bit-255 `[2^255, 2^256 - 1]`), but `Wei.of(...)` throws uncaught `IllegalArgumentException` when `>= 2^256` unconditionally in `BlobGasValidationRule` and `AbstractBlockProcessor:215-223`.
- **S4 (EIP-7702 `r ∈ [n, p)` — fixed Aug 20):** `AbstractSECP256.isRecoverable` (`AbstractSECP256.java:440, 467-473`) and `SECP256K1.java:160` enforce `1 <= r < curveOrder` and `1 <= s < curveOrder` before both native JNI and BouncyCastle recovery; `SECPSignature.create` (`:75-99`) enforces the same on regular txs and `ECRECPrecompiledContract`.
- **S5 (Signed 64-bit bounds — MULTIPLE SIGNED `long` BUGS):** `BytesValueRLPInput.readLongScalar()` (`:322-337`) decodes `[2^63, 2^64 - 1]` as negative `long`. On Osaka+, `MainnetTransactionValidator.java:116` uses `Long.compareUnsigned` (safe). Pre-Osaka, **three signed `long` bugs** interact: `MainnetBlockValidator.java:473` (`tx.getGasLimit() > blockGasLimit`) and `BlockGasAccountingStrategy.java:57-65, 106-119` (`txGasLimit <= remainingExecution`) both **pass** negative `tx.gasLimit >= 2^63`, while `MainnetTransactionProcessor.java:306` (`transaction.getGasLimit() < intrinsicExecutionGas`) **falsely rejects** `tx.gasLimit >= 2^63` on `block.gasLimit >= 2^63` inputs! For `timestamp`, post-merge `TimestampProtocolSpec` (`ScheduledProtocolSpec.java:65-68`) and `IncrementalTimestampRule` use `Long.compareUnsigned`, but `ScheduledProtocolSpec.Hardfork.compareTo` (`:36-41`), `DefaultProtocolSchedule.getNextProtocolSpec` (`:95-96`), `GenesisState.java:317-373`, `ForkIdManager.java:74-151`, and pre-merge `TimestampMoreRecentThanParent.java:53-56` still use signed `<`.
- **S6 (`blobGasUsed` header validation — SIGNED `>` BYPASS):** `BlobGasValidationRule.java:68-77` enforces `% 131072 != 0`, **but `:74` checks signed `if (headerBlobGasUsed > currentBlobGasLimit)`**: any `header.blobGasUsed >= 2^63` divisible by `131072` (e.g., `0x8000000000000000`) is negative and **passes standalone header validation** (contained on full blocks by `AbstractBlockProcessor.java:364-376` and `EngineNewPayloadV3.java:241-253`).
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — TYPE-1 `chain_id` ASYMMETRY & 33-BYTE LEGACY `v`):** `FrontierTransactionDecoder.java:81` decodes legacy `v` up to **33 bytes** (`readBigIntegerScalar(33)`, accepting `chain_id` up to `2^256 - 1` where all 5 others reject!). Conversely, `AccessListTransactionDecoder.java:45` caps Type-1 `chain_id` at **`Long.BYTES` (8 bytes, `< 2^64`)** whereas Types 2, 3, and 4 (`EIP1559:43`, `Blob:75`, `CodeDelegation:62, 109`) allow `Bytes32.SIZE` (32 bytes). Top-level `CREATE` at `nonce == 2^64 - 2` (`MainnetTransactionValidator.java:108-111`, `MainnetTransactionProcessor.java:251, 435`, `ContractCreationProcessor.java:127-177`) is clean.
- **S8 (BPO3+ at/after `amsterdamTime` — LINEAR MILESTONE BUG):** `MilestoneDefinitions.java:137-146` and `MainnetProtocolSpecs.java:1240-1294` hardcode `BPO2 -> AMSTERDAM -> BPO3 -> BPO4 -> BPO5`. While `bpo3Time >= amsterdamTime` works cleanly, (a) `bpo3Time < amsterdamTime` **crashes startup** in `ProtocolScheduleBuilder.validateForkOrder` (`:176-181`), and (b) configuring `bpo3Time` **without `amsterdamTime`** causes `createMilestones` (`:205-230`) to buffer `AMSTERDAM` in `pendingDefinitions` and **silently activate all Amsterdam EIPs at `bpo3Time`**!

### erigon

- **S1 (EIP-4844 `2^256` upfront check — clean consensus):** `execution/protocol/txn_executor.go:211-223, 389-422` (`UpfrontFees`, `preCheck`) checks every `MulOverflow`/`AddOverflow` in `uint256.Int`, returning `ErrInsufficientFunds`. (Non-consensus txpool `requiredBalance` at `txnprovider/txpool/pool.go:1661-1697` saturates at `maxUint256`.)
- **S2 (EIP-1559 near-`2^256` — DOUBLE BUG):** `execution/protocol/misc/eip1559.go:47-75` (`CalcBaseFee`) uses `*uint256.Int`:
  1. Line `60` computes `baseFeeDelta, _ := new(uint256.Int).MulDivOverflow(...)`, avoiding standard 256-bit multiply overflow **but discarding the overflow bool `_`** — truncating mod `2^256` when `parent.GasLimit = 2k + 1` (odd), `parent.GasUsed = 2k + 1`, and `parent.BaseFee * (k + 1)/k >= 2^256`.
  2. Line `67` executes unchecked `baseFeeDelta.Add(parent.BaseFee, baseFeeDelta)`, **silently wrapping `next_base_fee >= 2^256` mod `2^256`**, so `VerifyEip1559Header` (`:38-42`) accepts a child header carrying the wrapped 256-bit `BaseFee` (matching Besu's wrap, splitting from Nethermind/geth/reth/ethrex).
- **S3 (EIP-7918 & `FakeExponential` — PARTIALLY FIXED; WRAP + PANIC REMAIN):** `FakeExponential` (`execution/protocol/misc/eip4844.go:87-107`) fixed the bit-255 loop termination bug (now `!numeratorAccum.IsZero()` with checked ops), **but three bugs remain**:
  1. Line `78`: unchecked `uint256.NewInt(0).Mul(blobBaseCost, parent.BaseFee)` silently wraps mod `2^256` for `parent.BaseFee >= 2^243` (`8192 * 2^243 == 0` mod `2^256`), skipping EIP-7918 reserve pricing!
  2. Line `78` also uses unchecked `Mul(gasPerBlob, &refBlobBaseFee)` and short-circuits `!overflow` to `false`: because `FakeExponential` accumulates un-divided `output` in `uint256.Int`, it overflows early at `excess = 811,346,079` (`denom = 5,007,716`, true `refBlobBaseFee ≈ 2^233.75`), falsely skipping EIP-7918 reserve pricing when `parent.BaseFee > 2^238` and failing throughout bit-255 (`[2^255, 2^256)`).
  3. `NewEVMBlockContext` (`execution/protocol/evm.go:63-69`) calls **`panic(err)`** whenever `GetBlobGasPrice` overflows, crashing the node process on any block with `excess >= 811,346,079` (even an empty block).
- **S4 (EIP-7702 `r ∈ [n, p)` — clean):** `common/crypto/crypto.go:357-368` (`TransactionSignatureIsValid`) enforces `0 < r < secp256k1N`, `0 < s <= secp256k1halfN`, `v ∈ {0, 1}` before `Ecrecover` across EIP-7702 (`execution/types/authorization.go:147`), tx signing (`transaction_signing.go:383`), and `ecrecover` precompile (`execution/vm/contracts.go:332`).
- **S5 (Signed 64-bit bounds — clean):** `GasLimit`, `GasPool` (`execution/protocol/gaspool.go:181-197`), `ExceedsDeclaredGasCap` (`mdgas/md_gas.go:154-159`), `Header.Time`, `isForked` (`execution/chain/chain_config.go:975-980`), and `merge.go:325` are unsigned `uint64`; `header.GasLimit <= 0x7fffffffffffffff` (`merge.go:338`) guards `VerifyGaslimit`'s `int64` diff (`misc/gaslimit.go:32-46`).
- **S6 (`blobGasUsed` header validation — fixed Dec 11):** `VerifyCancunHeaderFields` (`execution/protocol/misc/eip4844.go:110-125`) enforces both `blobGasUsed > maxBlobGas` and `blobGasUsed % params.GasPerBlob != 0` pre-execution via `merge.VerifyHeaderWithParent` (`merge.go:371-376`), `forkchoice.go:451`, `stageloop.go:264`, and `engine_server.go:531`.
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — clean / 256-bit cap):** `Stream.ReadUint256` (`execution/rlp/decode.go:1031-1065`) caps all `V, R, S, ChainID` at 32 bytes (`errUint256Large`); `DeriveChainId` (`transaction_signing.go:401-414`) handles `v > 64` bits (`chain_id = 2^64 - 1`) cleanly in `uint256.Int`, while rejecting 33-byte `v` (and `chainIDMul.Lsh(chainID, 1)` at `:94` truncates bit 255 for `chainID >= 2^255`). Top-level `CREATE` at `2^64 - 2` (`txn_executor.go:278-285, 488-497, 539-548`, `execution/vm/evm.go:660-673`) increments nonce once to `2^64 - 1`.
- **S8 (BPO3+ at/after `amsterdamTime` — supported, `"gloas"` key quirk):** `Config.GetBlobConfig` (`execution/chain/chain_config.go:433-459`) selects latest `*activation <= time` with tie-break favoring later `bpo1..bpo5` after `AmsterdamTime`, and `CheckConfigForkOrder` (`:625-644`) branches `bpo1..5` and `amsterdamTime` independently off `osakaTime`. **Quirk (`:452`):** `override(c.AmsterdamTime, "gloas")` keys `AmsterdamTime` under `"gloas"`, silently ignoring `"blobSchedule": {"amsterdam": ...}`.

### evm2

Audited across `vendor/evm2` (`v1.0.0`) and `vendor/reth` (`v2.12.1-116`, pinning `evm2 = "1.0.0"`, `alloy-consensus = "2.8.0"`, `alloy-eips = "2.8.0"`; note external `alloy-*` crate sources are not cached on disk, so boundaries are cited strictly at `vendor/evm2` and `vendor/reth` call sites).

- **S1 (EIP-4844 `2^256` upfront check — LIVE CONSENSUS BUG, 1-vs-5 split):** `vendor/evm2/crates/evm2/src/ethereum/eip4844.rs:83-91` computes:
  ```rust
  let blob_gas_cost = U256::from(DATA_GAS_PER_BLOB) * U256::from(tx.blob_versioned_hashes.len());
  let max_blob_gas_cost = blob_gas_cost * max_fee_per_blob_gas;
  let max_gas_cost = U256::from(tx.gas_limit) * max_fee_per_gas;
  let sender_nonce = validate_sender_and_bump_nonce(
      req.host, caller, tx.nonce,
      max_gas_cost.saturating_add(max_blob_gas_cost).saturating_add(tx.value),
  )?;
  ```
  All four other tx handlers (`legacy.rs:64`, `eip2930.rs:72`, `eip1559.rs:77`, `eip7702.rs:90`) use identical `.saturating_add(tx.value)`. Because `validate_sender_and_bump_nonce` (`ethereum/mod.rs:454`) checks `sender.balance() < max_upfront` and `reth`'s `EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:188-203`) adds no upstream balance guard, any sender with `balance == U256::MAX` passes `U256::MAX < U256::MAX == false` when total max upfront cost `>= 2^256` — committing the invalid tx (even with status 1 if `effective_gas_cost + blob_basefee_cost + value <= U256::MAX`) while all 5 other clients reject the block! Additionally, `reth` txpool (`vendor/reth/crates/transaction-pool/src/traits.rs:1721-1736`) saturates `max_fee_per_blob_gas.saturating_mul(blob_gas_used as u128)` at **`u128::MAX`** (`2^128 - 1`) before saturating in `U256`.
- **S2 (EIP-1559 near-`2^256` — `u64` REPRESENTATION CAP):** `evm2`'s `BlockEnvExt.basefee` (`evm/env.rs:71`) is `U256`, but `reth`'s `EthPrimitives::BlockHeader = alloy_consensus::Header` (`crates/ethereum/primitives/src/lib.rs:48`) stores `base_fee_per_gas` as **`Option<u64>`** (`crates/consensus/consensus/src/lib.rs:423`, `crates/consensus/common/src/validation.rs:326-353`, `crates/chainspec/src/api.rs:70-72`), rejecting any header with `base_fee_per_gas >= 2^64` (192 bits below `2^256`). Genesis loading (`crates/chainspec/src/spec.rs:50, 524`) also silently truncates `genesis.base_fee_per_gas` via `fee as u64`.
- **S3 (EIP-7918 & `FakeExponential` — `u64` BASEFEE + `u128` BLOB FEE CEILING):** `reth` passes `u64` `parent_base_fee_per_gas` to `blob_params.next_block_excess_blob_gas_osaka` (`crates/consensus/common/src/validation.rs:441-446`), so `8192 * u64::MAX < 2^77` fits in `u128` (verified by `evm2/crates/eest/src/blockchaintest/execute.rs:1995-2016`), while `parent_base_fee >= 2^64` is unrepresentable. Worse, `reth` computes `BlockEnv.blob_basefee` via `U256::from(params.calc_blob_fee(excess_blob_gas))` (`crates/ethereum/evm/src/convert.rs:118-123`), where `calc_blob_fee` returns **`u128`** (`crates/rpc/rpc-eth-types/src/receipt.rs:29`), capping/diverging at `2^128 - 1` (~444.3M excess blob gas on Osaka) — 128 bits below bit-255!
- **S4 (EIP-7702 `r ∈ [n, p)` — clean):** `vendor/evm2/crates/evm2/src/ethereum/lazy_eip7702.rs:275-284` (`recover_authority`) enforces `s <= SECP256K1N_HALF` and calls `secp256k1 0.33.1` (`bitcoin_secp256k1.rs:17-27`) or `k256 0.14.0` (`k256.rs:11-30`), both rejecting `r == 0` and `r >= n` (unit-tested with `r == n` at `lazy_eip7702.rs:314-330`). `reth` enables `"evm2/secp256k1"` (`crates/evm/evm/Cargo.toml:78`).
- **S5 (Signed 64-bit bounds — clean):** All `tx.gas_limit`, `header.gas_limit` (`<= MAXIMUM_GAS_LIMIT_BLOCK = 2^63 - 1` at `validation.rs:29`), and `header.timestamp` comparisons across `evm2` (`ethereum/mod.rs:317-342, 407-426`, `interpreter/gas.rs:136-157`) and `reth` (`validation.rs:357-368`, `hardforks/mod.rs:21-23`) are unsigned `u64`/`U256`.
- **S6 (`blobGasUsed` header validation — clean):** `validate_4844_header_standalone` (`vendor/reth/crates/consensus/common/src/validation.rs:246-271`) enforces `!blob_gas_used.is_multiple_of(DATA_GAS_PER_BLOB)` and `blob_gas_used > blob_params.max_blob_gas_per_block()` via `EthBeaconConsensus::validate_header` (`crates/ethereum/consensus/src/lib.rs:223-231`), backed by pre-exec `validate_cancun_gas` and post-exec checks.
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — `u64` `chain_id`, CREATE clean):** Both `reth` and `evm2` type `ChainId` as `u64` (typed tx `chain_id >= 2^64` rejected at RLP decode; EIP-7702 auth `chain_id` is `U256` at `eip7702.rs:262-265`; legacy RLP `v` decode lives in external `alloy-consensus 2.8.0`). Top-level `CREATE` at `2^64 - 2` is clean: `validate_sender_and_bump_nonce` (`ethereum/mod.rs:451-467`) bumps once and returns pre-bump `sender_nonce`, while `create_preaccess_failure` (`interpreter/message.rs:189-205`) skips the `nonce == u64::MAX` EIP-2681 check at `depth == initial_call_depth`.
- **S8 (BPO3+ at/after `amsterdamTime` — blob lookup clean, `ForkId` BUG):** `EthChainSpec::blob_params_at_timestamp` (`crates/chainspec/src/api.rs:86-98`) checks `active_scheduled_params_at_timestamp(timestamp)` first (no Amsterdam shadowing). However, `From<Genesis> for ChainSpec` (`crates/chainspec/src/spec.rs:834-870`) appends `[Bpo3, Bpo4, Bpo5, Amsterdam, Bogota]` in hardcoded array order without sorting by timestamp: when `amsterdam_time < bpo3_time`, `ChainSpec::fork_id` (`spec.rs:685-701`) omits `amsterdam_time` from `forkhash` while `head < bpo3_time` and hashes `bpo3_time` before `amsterdam_time` afterward (permanently wrong CRC32 `ForkHash`, P2P disconnect).

### ethrex

Note: `vendor/ethrex` carries a separate zkVM guest (`crates/guest-program-v2/`) where Surfaces 2–3 have 512-bit fixes; the production L1 client (`crates/common`, `crates/vm/levm`, `crates/blockchain`) does **not** use `guest-program-v2` and retains the bugs below.

- **S1 (EIP-4844 `2^256` upfront check — clean consensus):** `DefaultHook::validate_sender_balance` (`crates/vm/levm/src/hooks/default_hook.rs:882-916`) and `get_max_blob_gas_price` (`crates/vm/levm/src/utils.rs:158-177`) use `checked_mul`/`checked_add`, rejecting any `>= 2^256` total cost (`max_fee_per_blob_gas * blob_gas` overflow maps to `InternalError::Overflow` -> `INVALID`). Non-consensus mempool `cost_without_base_fee` (`crates/common/types/transaction.rs:920-948`) uses `saturating_mul`/`saturating_add`.
- **S2 (EIP-1559 near-`2^256` — `u64` REPRESENTATION CAP):** `BlockHeader.base_fee_per_gas: Option<u64>` (`crates/common/types/block.rs:141`), `ExecutionPayload.base_fee_per_gas: u64` (`crates/networking/rpc/types/payload.rs:39`), and `calculate_base_fee_per_gas -> Option<u64>` (`block.rs:722-767`) reject any block with `base_fee_per_gas >= 2^64` (192 bits below `2^256`).
- **S3 (EIP-7918 & `FakeExponential` — THREE BUGS STILL LIVE IN MAIN L1 CLIENT):**
  1. `fake_exponential` (`crates/common/types/block.rs:658-706`) computes `output` and `numerator_accum * numerator` in 256-bit `U256`, overflowing well below bit-255 (`~2^206`, doc comment notes `~400M` numerator limit).
  2. `calculate_base_fee_per_blob_gas` (`block.rs:641-652`) calls `.unwrap_or_default()`, silently returning **`0`** on overflow! In `calc_excess_blob_gas` (`block.rs:1093-1104`), `GAS_PER_BLOB * 0 = 0 < BLOB_BASE_COST * parent_base_fee` **falsely triggers the EIP-7918 reserve-price branch** whenever `parent_excess_blob_gas` overflows `fake_exponential` (opposite of geth/erigon)! Also unchecked `u64` additions at `:1087, :1101` and panicking `U256::mul` at `:1095`.
  3. `LEVM::execute_block` (`crates/vm/backends/levm/mod.rs:11983-11984`, `execute_block_pipeline:12553`, `execute_block_parallel:13559`) unconditionally calls `get_base_fee_per_blob_gas()?`, rejecting every block once `fake_exponential` hits premature `U256` overflow (including valid bit-255 blocks).
- **S4 (EIP-7702 `r ∈ [n, p)` — clean despite off-by-one pre-check):** `eip7702_recover_address_inner` (`crates/vm/levm/src/utils.rs:672`) checks `r_signature > *SECP256K1_ORDER` (`>` instead of `>=`), letting exact `r == n` reach `crypto.secp256k1_ecrecover` (`crates/common/crypto/provider.rs:76-130`), which rejects `r >= n` in both `secp256k1 0.30.0` and `k256 0.13.4` (`Ok(None)`).
- **S5 (Signed 64-bit bounds — PRE-OSAKA `tx.gasLimit >= 2^63` BUG):** `CallFrame.gas_remaining` is signed **`i64`** initialized via `gas_remaining: gas_limit as i64` (`crates/vm/levm/src/call_frame.rs:487, 1200`). On Osaka+, EIP-7825/8037 caps run before `CallFrame::new`. On pre-Osaka (including Prague, where `check_gas_limit` at `block.rs:631-637` imposes no `<= 2^63 - 1` cap), any `tx.gas_limit >= 2^63` wraps negative and immediately fails `increase_consumed_gas` (`call_frame.rs:1246-1260`) -> `TxValidationError::IntrinsicGasTooLow`! `header.timestamp` is unsigned `u64` everywhere (`block.rs:127, 859`, `genesis.rs:385-433`).
- **S6 (`blobGasUsed` header validation — missing in header-only, clean in full-block pre-exec):** `validate_prague_header_fields`/`validate_cancun_header_fields` (`block.rs:950-1031`) check presence only, omitting `% 131072 != 0` and `> max`. Full-block `validate_block_pre_execution` -> `verify_blob_gas_usage` (`crates/common/validation.rs:378-414`, called at `blockchain.rs:4493`) enforces both pre-execution.
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — BONUS `u64` `max_fee_per_gas` BUG):** Legacy `v: U256` supports `chain_id = 2^64 - 1` (`derive_legacy_chain_id` at `transaction.rs:2789-2799`, rejects 33-byte `v`); typed `chain_id: u64` rejects `>= 2^64`; EIP-7702 auth `chain_id: U256` and `y_parity < 2^8` (`tx_fields.rs:78-82`). **Live scalar-width divergence:** `EIP1559Transaction` (`transaction.rs:619-620`), `EIP4844Transaction` (`:666-667`), and `EIP7702Transaction` (`:720-721`) store `max_priority_fee_per_gas` and `max_fee_per_gas` as **`u64`**, rejecting valid EIP-1559/4844/7702 txs with `max_fee_per_gas >= 2^64` at RLP decode! Top-level `CREATE` at `nonce == 2^64 - 2` (`default_hook.rs:117`, `execution_handlers.rs:141-204`) is clean.
- **S8 (BPO3+ at/after `amsterdamTime` — fixed Nov 13):** `ChainConfig::get_fork_blob_schedule` (`crates/common/types/genesis.rs:507-541`) selects `.max_by_key(|&(time, pos, _)| (time, pos))` with `bpo3..bpo5` ordered after `amsterdam` on ties (tested at `genesis.rs:1635-1663`).

### nethermind

- **S1 (EIP-4844 `2^256` upfront check — clean consensus):** `TransactionProcessorBase.BuyGas` (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:1291-1347`) and `BlobBaseFeeCalculator.TryCalculateBlobFees` (`:58-67`) guard all gas, value, and blob-fee products/sums with `UInt256.MultiplyOverflow`/`AddOverflow`. (Non-consensus `CalculateTransactionPotentialCost` and `BlockProductionTransactionPicker.HasEnoughFunds` use unchecked `UInt256`, contained by `BuyGas`.)
- **S2 (EIP-1559 near-`2^256` — fixed Dec 10):** `DefaultBaseFeeCalculator.TryCalculate` (`Nethermind.Core/BaseFeeCalculator.cs:35-144`) computes exact 320-bit `MultiplyWide`/`DivideWide` + `UInt256.AddOverflow`, returning `fits = false` on `next_base_fee >= 2^256`; `HeaderValidator.Validate1559` (`HeaderValidator.cs:192-199`) rejects with `BlockErrorMessages.BaseFeePerGasOverflow`, and `HeaderDecoder.cs:74` rejects `> 32`-byte `BaseFeePerGas` at RLP decode.
- **S3 (EIP-7918 & `FakeExponential` — TWO LIVE BUGS):**
  1. `BlobGasCalculator.CalculateExcessBlobGas` (`Nethermind.Evm/BlobGasCalculator.cs:172-177`) ignores `TryCalculateFeePerBlobGas`'s bool return (which sets `feePerBlobGas = UInt256.MaxValue` on overflow) and performs **unchecked `UInt256` multiplies**: `Eip7918Constants.BlobBaseCost * parentBlockHeader.BaseFeePerGas` wraps mod `2^256` for `parent.BaseFee >= 2^243` (skipping EIP-7918 reserve pricing), and `Eip4844Constants.GasPerBlob * feePerBlobGas` wraps `131072 * (2^256 - 1)` to `2^256 - 131072` (not infinity!).
  2. `FakeExponentialOverflow` (`BlobGasCalculator.cs:102-142`) overflows 256-bit `accumulator * num` near `~2^206` (far below bit-255), and `BlockExecutionContext.GetBlobBaseFee` (`BlockExecutionContext.cs:63-68`) throws `OverflowException` unconditionally for every block.
- **S4 (EIP-7702 `r ∈ [n, p)` — clean):** `BaseSignatureTxValidator` (`TxValidator.cs:523-539`) explicitly checks `0 < r < SecP256k1Curve.N`; EIP-7702 (`TransactionProcessor.cs:896, 989-997`) and `ECRecoverPrecompile.cs:83-90` delegate to `Nethermind.Crypto.SecP256k1.RecoverKeyFromCompact` (`libsecp256k1`), which rejects `r == 0` and `r >= n`.
- **S5 (Signed 64-bit bounds — clean consensus):** `Transaction.GasLimit` (`Transaction.cs:66`), `BlockHeader.Timestamp` (`BlockHeader.cs:83`), `GasLimitCapTxValidator` (`TxValidator.cs:595`), `ValidateGas` (`TransactionProcessor.cs:1184`), `ValidateTimestamp` (`HeaderValidator.cs:350`), and `ForkActivation.CompareTo` (`ForkActivation.cs:50`) are all unsigned `ulong`; `HeaderValidator.ValidateFieldLimit` (`:239`) caps `header.GasLimit <= 0x7FFFFFFFFFFFFFFF`. (Non-consensus logging `BlockHeader.TimestampDate` at `BlockHeader.cs:84` casts `(long)Timestamp`.)
- **S6 (`blobGasUsed` header validation — missing in header-only, clean in full-block pre-exec):** `HeaderValidator.ValidateBlobGasFields` (`HeaderValidator.cs:405-441`) checks only nullability, omitting `% 131072 != 0` and `> MaxBlobGasPerBlock`. Full-block `BlockValidator.ValidateEip4844Fields` (`BlockValidator.cs:454-468`, called pre-execution by `NewPayloadHandler.cs:274, 385`) enforces both via `blobsInBlock * 131072`.
- **S7 (Scalar bounds & CREATE at `2^64 - 2` — LEGACY `v > 64b` REJECTION, CREATE FIXED Jul 28):** `BaseTxDecoder.DecodeSignatureItems` (`BaseTxDecoder.cs:174`) and `LegacyTxDecoder.DecodeSignature` (`LegacyTxDecoder.cs:82-130`) decode legacy `v` as **`ulong`** and throw `RlpReaderException` for **all `v >= 2^64`**, rejecting valid EIP-155 legacy txs for `chain_id ∈ [2^63 - 17, 2^64 - 1]` (e.g. `chain_id = 2^64 - 1`, `v = 2^65 + 33`). Typed tx `chain_id` is `ulong` (`AccessListTxDecoder.cs:50`, `EIP1559TxDecoder.cs:18`); EIP-7702 auth `chain_id` is `UInt256` (`AuthorizationTupleDecoder.cs:27`). Top-level `CREATE` at `2^64 - 2` is fixed (`TxValidator.cs:613`, `TransactionProcessor.cs:1061, 1429-1470`, `TransactionExtensions.cs:15-18`, `VirtualMachine.ExecutionHandlers.cs:84-85`).
- **S8 (BPO3+ at/after `amsterdamTime` — works with `bogotaTime` ordering quirk):** `ChainSpecBasedSpecProvider.SetBlobScheduleParameters` (`:403-424`) selects max `Timestamp <= releaseStartTimestamp`, and `GethGenesisLoader._blobScheduleForks` (`:274-287`) breaks ties in favor of `BPO3 > Amsterdam`. **Quirk (`GethGenesisLoader.cs:104-108`):** `ValidateForkOrder` places `bogotaTime` before `bpo3Time..bpo5Time`, rejecting `amsterdamTime <= bpo3Time < bogotaTime` (and `bpo3Time < amsterdamTime`).

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` / `reth` | `ethrex` (L1 main) | `nethermind` | Consensus split? |
|---|---|---|---|---|---|---|---|
| **S1: EIP-4844 `2^256` upfront balance** | Checked `uint256` (clean) | Exact `BigInteger` (fixed) | Checked `uint256` (clean) | **`saturating_add` -> accepts at `U256::MAX`** | Checked `U256` (clean) | Checked `UInt256` (clean) | **YES — 1-vs-5 (`reth`)** |
| **S2a: EIP-1559 `baseFee * gasDelta` > `2^256`** | Exact `*big.Int` | **Wraps mod `2^256`** | `MulDivOverflow` (**discards odd-gasLimit ovf**) | **`u64` cap (`< 2^64`)** | **`u64` cap (`< 2^64`)** | Exact 320-bit wide (fixed) | **YES — multi-way** |
| **S2b: EIP-1559 `next_base_fee >= 2^256`** | Engine rejects; **raw RLP accepts 33B** | **Wraps mod `2^256`, accepts** | **Wraps mod `2^256`, accepts** | **`u64` cap (`< 2^64`)** | **`u64` cap (`< 2^64`)** | Rejects `BaseFeePerGasOverflow` | **YES — 4-way** |
| **S3a: EIP-7918 `8192 * parent.BaseFee`** | Exact `*big.Int` | **Throws `toLong()` at `2^63`**; wraps `blobFee*2^17` at `2^239` | **Wraps mod `2^256` at `2^243`** | `u64` `BaseFee` (`8192*u64` fits `u128`) | `u64` `BaseFee`; **`0` on `fake_exp` err flips branch!** | **Wraps mod `2^256` at `2^243`** & `131072*MaxValue` | **YES — multi-way** |
| **S3b: `FakeExponential` bit-255 & `>= 2^256`** | Exact `*big.Int`; **`opBlobBaseFee` wraps mod `2^256`** | Bit-255 ok; throws `IllegalArg` at `>= 2^256` | Overflows at `~2^233.75`; **`panic(err)` in block ctx** | **`u128` ceiling (`~444M` excess)** | Overflows `U256` `~2^206`; **rejects block** | Overflows `UInt256` `~2^206`; **throws `OverflowEx`** | **YES — 5-way** |
| **S4: EIP-7702 `r ∈ [n, p)`** | Rejects (`ValidateSignatureValues`) | Rejects (`isRecoverable`, fixed) | Rejects (`TransactionSignatureIsValid`) | Rejects (`secp256k1`/`k256`) | Rejects (`libsecp256k1`/`k256`; benign `>`) | Rejects (`libsecp256k1`) | **NO (6-of-6 aligned)** |
| **S5a: `tx.gasLimit >= 2^63`** | Unsigned `uint64` (clean) | Osaka+ ok; **Prague signed `<` rejects** | Unsigned `uint64` (clean) | Unsigned `u64` (clean) | Osaka+ ok; **Prague `i64` cast rejects** | Unsigned `ulong` (clean) | **YES pre-Osaka (`besu`, `ethrex`)** |
| **S5b: `header.timestamp >= 2^63`** | Unsigned `uint64` (clean) | Post-merge ok; **signed `Hardfork.compareTo`/pre-merge** | Unsigned `uint64` (clean) | Unsigned `u64` (clean) | Unsigned `u64` (clean) | Unsigned `ulong` (clean) | **Custom fork-ts only (`besu`)** |
| **S6: Header `blobGasUsed % 131072` & `> max`** | Both pre-exec header | `%` ok; **signed `>` passes `>= 2^63`** | Both pre-exec header (fixed) | Both pre-exec header | **Header-only omits**; full-block pre-exec ok | **Header-only omits**; full-block pre-exec ok | **Contained (header-only)** |
| **S7a: Legacy `v > 64b` (`chain_id = 2^64-1`) / 33B `v`** | `2^64-1` ok; rejects 33B `v` | `2^64-1` ok; **accepts 33B `v`** | `2^64-1` ok; rejects 33B `v` | `u64` `chain_id` (RLP in `alloy`) | `2^64-1` ok; rejects 33B `v` | **Rejects ALL `v >= 2^64`!** | **YES (`nethermind`, `besu`)** |
| **S7b: Typed `chain_id` / `max_fee_per_gas` width** | 256-bit / 256-bit | **Type-1 8B `chain_id`**, T2–4 32B / 256-bit | 256-bit / 256-bit | **64-bit `chain_id`** / 128-bit fee | **64-bit `chain_id` & `u64` `max_fee_per_gas`!** | **64-bit `chain_id`** / 256-bit fee | **YES (`ethrex`, `besu`, `reth`, `nethermind`)** |
| **S7c: Top-level `CREATE` at `nonce == 2^64 - 2`** | Succeeds (nonce -> `2^64-1`) | Succeeds (nonce -> `2^64-1`) | Succeeds (nonce -> `2^64-1`) | Succeeds (nonce -> `2^64-1`) | Succeeds (nonce -> `2^64-1`) | Succeeds (fixed) | **NO (6-of-6 aligned)** |
| **S8: BPO3+ at/after `amsterdamTime`** | Consensus ok; **`eth_config` premature BPO3** | `>=` ok; **BPO3 w/o Amsterdam activates Amsterdam!** | Works; **maps Amsterdam to `"gloas"`** | Blob ok; **unsorted `ForkId` bug** | Fixed (max `(time, pos)`) | Works (`bogotaTime` before `bpo3Time` quirk) | **YES (`besu`, `erigon`; P2P `reth`)** |

## Empirical tests

### Live Go probe against `vendor/go-ethereum`

Probe script: [check_validation_overflows.go](probe/check_validation_overflows.go).

**Execution scope:** Executed live against `vendor/go-ethereum` (`go version go1.26.10 linux/amd64`); the other five clients (`besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) were verified by direct source-code inspection. Full 6-client runtime differential execution is deferred (`status: source-code-reviewed`).

Command and exact output:

```text
$ cd vendor/go-ethereum && go run ../../items/195/probe/check_validation_overflows.go
=== Item #195 Probe: Header/Tx Validation Numeric Overflows & Bounds (geth) ===

[A] Surface 1: EIP-4844 2^256 upfront balance overflow check (geth ApplyMessage)
  PASS  EIP-4844 upfront cost == 2^256-1 accepted (err=<nil>)
  PASS  EIP-4844 upfront cost == 2^256 rejected (ErrInsufficientFunds) (err=insufficient funds for gas * price + value: address 0x1111111111111111111111111111111111111111 required balance exceeds 256 bits)
  PASS  EIP-4844 blobGas*blobFeeCap == 2^256 rejected (ErrInsufficientFunds) (err=insufficient funds for gas * price + value: address 0x1111111111111111111111111111111111111111 required balance exceeds 256 bits)

[B] Surface 2: EIP-1559 near-2^256 base fee (CalcBaseFee, VerifyEIP1559Header, RLP)
  PASS  CalcBaseFee intermediate > 2^256 (2^240 * 15M) exact without wrap (bitLen=241 exact=true)
  PASS  CalcBaseFee(2^256-1, target+1) returns exact 257-bit value (not wrapped mod 2^256) (bitLen=257 next=0x100000023ca98ce50e9b5ca0a331813ab66d9e2177017787af44b4f4215dd7040 wrappedMod256=0x23ca98ce50e9b5ca0a331813ab66d9e2177017787af44b4f4215dd7040)
  PASS  geth raw-RLP decodes 33-byte BaseFee>2^256 & VerifyEIP1559Header accepts (SanityCheck uncalled) (decErr=<nil> verifyErr=<nil> sanityErr=too large base fee: bitlen 257)
  PASS  geth VerifyEIP1559Header rejects wrapped mod-2^256 BaseFee child (Besu/Erigon target) (rejected=true)

[C] Surface 3: EIP-7918 huge base fee & FakeExponential bit-255 / >= 2^256
  PASS  Osaka CalcExcessBlobGas at parent.BaseFee=2^63 takes EIP-7918 reserve branch (got=1131072 want=1131072)
  PASS  Osaka CalcExcessBlobGas at parent.BaseFee=2^243 takes EIP-7918 reserve branch (no 2^256 wrap) (got=1131072 want=1131072)
  PASS  Osaka excess=811_346_079 (Erigon overflow): CalcBlobFee exact ~2^234 & reserve branch with BaseFee=2^250 (feeBitLen=234 gotExcess=811477151 want=811477151)
  PASS  CalcBlobFee bit-255 regime (excess=886_000_000 -> BitLen==256) (bitLen=256 hexPrefix=9864b7c6...)
  PASS  geth opBlobBaseFee at excess=900_000_000 (BitLen>256) silently truncates mod 2^256 (feeBitLen=260 err=<nil> storedEqMod256=true)

[D] Surface 4: EIP-7702 authorization signature r in [n, p)
  PASS  EIP-7702 r = 0 rejected (r=0x0 validate=false authErr=invalid transaction v, r, s values)
  PASS  EIP-7702 largest valid on-curve r < n recovers authority (r=0xfffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd036413f addr=0x6252F7437386A713fA0a45b29dFbAa979E748a5b)
  PASS  EIP-7702 r = n (exact group order) rejected (r=0xfffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141 validate=false authErr=invalid transaction v, r, s values)
  PASS  EIP-7702 smallest on-curve r in [n, p) (BouncyCastle trigger) rejected (r=0xfffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141 validate=false authErr=invalid transaction v, r, s values)
  PASS  EIP-7702 r = p - 1 (upper edge of [n, p)) rejected (r=0xfffffffffffffffffffffffffffffffffffffffffffffffffffffffefffffc2e validate=false authErr=invalid transaction v, r, s values)
  PASS  EIP-7702 r = p rejected (r=0xfffffffffffffffffffffffffffffffffffffffffffffffffffffffefffffc2f validate=false authErr=invalid transaction v, r, s values)

[E] Surface 5: Signed 64-bit boundaries (tx.gasLimit = 2^63, timestamp = 2^63)
  PASS  CheckGasLimitCap(2^63) Prague uncapped (err=<nil>)
  PASS  CheckGasLimitCap(2^63) Osaka rejected (err=transaction gas limit too high (cap: 16777216, tx: 9223372036854775808))
  PASS  CheckGasLimitCap(2^63) Amsterdam rejected (err=transaction gas limit too high (cap: 4294967295, tx: 9223372036854775808))
  PASS  Prague ApplyMessage tx.GasLimit=2^63 & Time=2^63 succeeds (contrasts ethrex/besu) (err=<nil> usedGas=43104 storedTS=0x8000000000000000)
  PASS  ChainConfig.IsOsaka at time=2^63 and 2^64-1 unsigned (both true)

[F] Surface 6: Header blobGasUsed divisibility & max cap (VerifyEIP4844Header)
  PASS  blobGasUsed = 1 (not multiple of 131072) rejected (err=blob gas used 1 not a multiple of blob gas per blob 131072)
  PASS  blobGasUsed = 131073 (131072+1) rejected (err=blob gas used 131073 not a multiple of blob gas per blob 131072)
  PASS  blobGasUsed = 10*131072 (> max 9*131072) rejected (err=blob gas used 1310720 exceeds maximum allowance 1179648)
  PASS  blobGasUsed = 2^63 (multiple of 131072, Besu signed bypass) rejected (err=blob gas used 9223372036854775808 exceeds maximum allowance 1179648)
  PASS  blobGasUsed = 9*131072 (exact max) accepted (err=<nil>)

[G] Surface 7: Legacy v > 64b, 33-byte v rejection, & top-level CREATE at nonce == 2^64-2
  PASS  Legacy EIP-155 chain_id=2^64-1 (66-bit v) RLP roundtrip & sender recovery succeeds (vBitLen=66 chainEq=true senderMatch=true)
  PASS  Legacy 33-byte v=2^256 rejected at RLP decode (validateDecoded) (err=transaction chain id or signature value exceeds 256 bits)
  PASS  Top-level CREATE at nonce == 2^64-2 succeeds, deploys code, increments nonce once to 2^64-1 (err=<nil> code=01 finalNonce=18446744073709551615)
  PASS  Top-level CREATE at nonce == 2^64-1 rejected with ErrNonceMax (err=nonce has max value: address 0x9999999999999999999999999999999999999999, nonce: 18446744073709551615)

[H] Surface 8: BPO3+ blob schedule activating at/after amsterdamTime
  PASS  CheckConfigForkOrder accepts AmsterdamTime(1000) < BPO3Time(2000) (err=<nil>)
  PASS  Consensus eip4844.MaxBlobsPerBlock respects BPO2(21) at t=1500 & BPO3(32) at t=2000 (t=1500->21 t=2000->32)
  PASS  Reproduced geth LatestFork/BlobConfig bug: at t=1500 (< BPO3Time), BlobConfig(LatestFork) prematurely returns BPO3(max=32) & LatestFork(2000)==Amsterdam (LatestFork(1500)=Amsterdam BlobConfig.Max=32 LatestFork(2000)=Amsterdam)

SUMMARY: 35/35 checks passed
```

### Differential fuzzing vectors

#### F1 — EIP-4844 upfront max cost `== 2^256` with `sender.balance == 2^256 - 1` (Surface 1)
- **Pre-state:** Osaka block (`base_fee = 1`, `excess_blob_gas = 0`, `blob_base_fee = 1`). Sender `0x1111...1111` holds `balance = 2^256 - 1` (`0xffff...ffff`), `nonce = 0`; target `0x2222...2222` holds `0x00` (`STOP`).
- **Trigger:** Type-3 EIP-4844 tx with `gas_limit = 21_000`, `max_fee_per_gas = 2`, `max_priority_fee_per_gas = 0`, `blob_versioned_hashes = [0x01aa...00]` (`blob_gas = 131_072`), `max_fee_per_blob_gas = 2`, `value = 2^256 - 1 - 152_072`. Max upfront cost = `42_000 + 262_144 + (2^256 - 1 - 152_072) = 2^256 + 152_071 >= 2^256`, while actual effective debit + value = `21_000 + 131_072 + value = 2^256 - 1`.
- **Per-client expected outcome:** `geth`, `besu`, `erigon`, `ethrex`, `nethermind` reject the tx/block (`ErrInsufficientFunds` / `UPFRONT_COST_EXCEEDS_UINT256`); **`reth`/`evm2`** saturates `max_upfront` to `2^256 - 1`, passes `balance < max_upfront`, executes the tx with **status 1**, increments sender nonce to `1`, and transfers `value`.
- **Divergence claim:** 1-vs-5 block-validity and `state_root`/`receipts_root` split (`reth` accepts; five others reject).

#### F2 — EIP-1559 `parent.BaseFee = 2^256 - 1` & `parent.BaseFee = 2^240` child header validation (Surface 2)
- **Pre-state:** Two Osaka parent headers with `gas_limit = 30_000_000`:
  - `P2a`: `base_fee = 2^240`, `gas_used = 30_000_000` (exact child `base_fee = 2^240 + 2^237 < 2^256`).
  - `P2b`: `base_fee = 2^256 - 1`, `gas_used = 15_000_001` (exact child `base_fee = 0x100000023ca98ce50e9b5ca0a331813ab66d9e2177017787af44b4f4215dd7040` > `2^256`; mod-`2^256` wrap = `0x23ca98ce50e9b5ca0a331813ab66d9e2177017787af44b4f4215dd7040`).
- **Trigger:** Empty child blocks: `B2a` with `base_fee = 2^240 + 2^237`; `B2b_wrap` with wrapped `base_fee = 0x23ca...7040`; `B2b_33b` with 33-byte RLP `base_fee = 0x100000023ca...7040`.
- **Per-client expected outcome:**
  - `B2a`: `geth`, `erigon`, `nethermind` accept; **`besu`** rejects (`Wei.multiply` wrap); **`reth`, `ethrex`** reject parent/child at `u64` decode.
  - `B2b_wrap`: **`besu`, `erigon`** accept; `geth`, `nethermind`, `reth`, `ethrex` reject.
  - `B2b_33b`: **`geth` raw RLP import** accepts (Engine API rejects); `besu`, `erigon`, `nethermind`, `reth`, `ethrex` reject.
- **Divergence claim:** 4-way block-validity split across custom-genesis high-base-fee chains.

#### F3 — EIP-7918 reserve branch & `FakeExponential` multi-regime split (Surface 3)
- **Pre-state:** Osaka (`target = 6`, `max = 9`, `updateFraction = 5_007_716`), empty child blocks with `blob_gas_used = 0`:
  - `P3a`: `parent.base_fee = 2^63`, `parent.excess_blob_gas = 1_000_000`, `parent.blob_gas_used = 393_216` (`3 * 131_072`); expected child `excess_blob_gas = 1_131_072` (reserve branch).
  - `P3b`: `parent.base_fee = 2^243`, same blob fields; expected child `excess_blob_gas = 1_131_072`.
  - `P3c`: `parent.base_fee = 1`, `parent.excess_blob_gas = 811_346_079`, `parent.blob_gas_used = 393_216`; expected child `excess_blob_gas = 810_952_863` (non-reserve branch); child includes tx running `0x4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`).
  - `P3d`: `parent.excess_blob_gas = 900_000_000` (`CalcBlobFee` is 260 bits `> 2^256`), child includes tx running `0x4a5f5500`.
- **Trigger:** Import child block for each parent `P3a`–`P3d`.
- **Per-client expected outcome:**
  - `P3a`: `geth`, `erigon`, `nethermind`, `reth`, `ethrex` accept; **`besu`** throws `ArithmeticException` (`Wei.toLong()`).
  - `P3b`: `geth` accepts `1_131_072`; **`erigon`, `nethermind`** wrap `8192 * 2^243 = 0` and expect `606_784`; `besu`/`reth`/`ethrex` fail on `parent.base_fee`.
  - `P3c`: `geth` and `besu` accept and store exact 234-bit `BLOBBASEFEE`; **`erigon`** panics in `NewEVMBlockContext`; **`nethermind`** throws `OverflowException`; **`ethrex`** rejects block AND computes wrong reserve-branch `excess_blob_gas = 811_477_151`; **`reth`** caps `BLOBBASEFEE` at `u128`.
  - `P3d`: **`geth`** accepts and stores `BlobBaseFee mod 2^256`; `besu`/`erigon`/`nethermind`/`ethrex` crash/throw/reject; `reth` caps at `u128`.
- **Divergence claim:** 5-way block-validity, crash/panic, `excess_blob_gas`, and `state_root` split.

#### F4 — EIP-7702 authorization signature with on-curve `r == n` (Surface 4, parity regression)
- **Pre-state:** Prague/Osaka block (`chain_id = 1`); sender funded, `nonce = 0`.
- **Trigger:** Type-4 EIP-7702 tx containing one authorization tuple `[chain_id=1, address=0xaaaa...aaaa, nonce=0, y_parity=0, r=0xfffffffffffffffffffffffffffffffebaaedce6af48a03bbfd25e8cd0364141, s=1]` (note `r == n` is a valid secp256k1 x-coordinate: `n^3 + 7` is a QR mod `p`).
- **Per-client expected outcome:** All six clients reject the tuple as unrecoverable (`authority = None`), skip code delegation, retain `PER_EMPTY_ACCOUNT_COST` without refund, and commit identical `state_root`.
- **Divergence claim:** None expected across the 6 pinned clients; guards against BouncyCastle / `ethrex` off-by-one regressions.

#### F5 — Pre-Osaka `tx.gasLimit == 2^63` and `header.timestamp == 2^63` (Surface 5)
- **Pre-state:** Custom Prague genesis with `gas_limit = 2^63`, `base_fee = 0`, `timestamp = 2^63 - 12`; target `0x7777...7777` runs `0x425f5500` (`TIMESTAMP; PUSH0; SSTORE; STOP`).
- **Trigger:** Prague block at `timestamp = 2^63` containing EIP-1559 tx with `gas_limit = 2^63`, `max_fee_per_gas = 0`, `value = 0`.
- **Per-client expected outcome:** `geth`, `erigon`, `reth`/`evm2`, `nethermind` accept and store `0x8000000000000000` in slot 0; **`ethrex`** (`gas_remaining = gas_limit as i64`) and **`besu`** (`tx.getGasLimit() < intrinsic`) reject with `IntrinsicGasTooLow` (and `besu` `Hardfork.compareTo` mis-orders fork timestamps `>= 2^63`).
- **Divergence claim:** 2-vs-4 block-validity split on pre-Osaka `tx.gasLimit >= 2^63`.

#### F6 — Standalone header validation with `blobGasUsed == 2^63` and `blobGasUsed == 1` (Surface 6)
- **Pre-state:** Valid Osaka parent header (`excess_blob_gas = 0`, `blob_gas_used = 0`).
- **Trigger:** Two standalone child headers (`VerifyHeader` / header sync): `H6a` with `blob_gas_used = 1` (not divisible by `131072`); `H6b` with `blob_gas_used = 0x8000000000000000` (`2^63`, divisible by `131072`, `> maxBlobGasPerBlock`).
- **Per-client expected outcome:**
  - `H6a`: `geth`, `besu`, `erigon`, `reth` reject at header validation; **`nethermind`, `ethrex`** accept header-only (reject full block pre-execution).
  - `H6b`: `geth`, `erigon`, `reth` reject at header validation; **`besu`** (signed `>`), **`nethermind`**, and **`ethrex`** accept header-only (reject full block).
- **Divergence claim:** Contained header-only validation split (no canonical state-root fork on full block import).

#### F7 — Legacy `v` for `chain_id = 2^64 - 1`, Type-1 `chain_id = 2^64`, EIP-1559 `max_fee_per_gas = 2^64`, and CREATE at `nonce == 2^64 - 2` (Surface 7)
- **Pre-state & Triggers:**
  - `T7a`: Custom chain `chain_id = 2^64 - 1`; signed legacy EIP-155 tx (`v = 2^65 + 33`, 9 bytes).
  - `T7b`: Custom chain `chain_id = 2^64`; signed Type-1 (EIP-2930) tx with 9-byte `chain_id = 2^64`.
  - `T7c`: Prague/Osaka chain (`chain_id = 1`); sender holds `400,000 ETH` (`> 21_000 * 2^64 wei`); signed Type-2 EIP-1559 tx with `gas_limit = 21_000`, `max_fee_per_gas = 2^64` (9 bytes), `max_priority_fee_per_gas = 0`, `value = 0`.
  - `T7d`: Sender at `nonce = 2^64 - 2`; top-level `CREATE` (`to = nil`) deploying `0x01`.
- **Per-client expected outcome:**
  - `T7a`: `geth`, `besu`, `erigon`, `ethrex` accept; **`nethermind`** rejects at RLP decode (`InvalidTxChainId`).
  - `T7b`: `geth`, `erigon` accept; **`besu`** (8-byte Type-1 cap), **`reth`**, **`ethrex`**, **`nethermind`** reject at RLP decode.
  - `T7c`: `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind` accept (charging only `21_000 * base_fee`); **`ethrex`** rejects at RLP decode (`RLPDecodeError::InvalidLength` on `u64` `max_fee_per_gas`).
  - `T7d`: All six accept, deploy `0x01`, and set sender nonce to `2^64 - 1`.
- **Divergence claim:** 1-vs-5 (`nethermind` on `T7a`; `ethrex` on `T7c`) and 4-vs-2 (`T7b`) block-validity splits; parity on `T7d`.

#### F8 — BPO3 configured without `amsterdamTime`, and `amsterdamTime < bpo3Time` (Surface 8)
- **Pre-state & Triggers:**
  - `C8a` (Pre-Amsterdam BPO3 custom chain): `osakaTime = 0`, `bpo1Time = 0`, `bpo2Time = 0`, `bpo3Time = 1000` (`max = 32`), `amsterdamTime = null`. Execute block at `t = 1000` containing a tx executing Amsterdam opcode `SLOTNUM` (`0x4b`).
  - `C8b` (Post-Amsterdam BPO3): `amsterdamTime = 1000`, `bpo3Time = 2000` (`max = 32`). Query `eth_config` at `t = 1500` and EIP-2124 `ForkId` at `t = 1500` and `t = 2000`.
- **Per-client expected outcome:**
  - `C8a`: `geth`, `erigon`, `reth`, `ethrex`, `nethermind` execute Osaka rules (`0x4b` halts `INVALID_OPCODE`); **`besu`** silently activates `AMSTERDAM` at `t = 1000`, executes `SLOTNUM` cleanly, and requires Amsterdam header fields (`slotNumber`, `blockAccessListHash`)!
  - `C8b`: All six agree on consensus blob limits (`21` at `t = 1500`, `32` at `t = 2000`); **`reth`** advertises a corrupted `ForkId` (P2P disconnect); **`geth`**'s `eth_config` prematurely reports `BPO3` (`max = 32`) at `t = 1500`.
- **Divergence claim:** 1-vs-5 consensus fork on `C8a` (`besu`), plus P2P `ForkId` (`reth`) and `eth_config` RPC (`geth`) divergences on `C8b`.

## Conclusion

Across the eight H2-2026 header/transaction numeric validation surfaces audited at the 2026-12-13 pins, only **EIP-7702 `r ∈ [n, p)`** (Surface 4) and **top-level `CREATE` at `nonce == 2^64 - 2`** (Surface 7c) achieve clean 6-of-6 consensus alignment. Every client exhibits at least one remaining boundary defect (`impact: custom-chain`, `splits: [geth, besu, erigon, reth, ethrex, nethermind]`):

- **`reth` / `evm2`**: `saturating_add` upfront balance bypass across all 5 tx types (S1); `u64` `base_fee_per_gas` cap (S2); `u128` `calc_blob_fee` ceiling (S3); `u64` typed `chain_id` (S7); unsorted `From<Genesis> for ChainSpec` `ForkId` corruption for `amsterdam_time < bpo3_time` (S8).
- **`besu`**: wrapping `Wei` EIP-1559 `parentBaseFee * gasDelta` and `next_base_fee >= 2^256` (S2); `Wei.toLong()` crash at `parent.BaseFee >= 2^63` and wrapping `blobGasBaseFee * 131072` at `>= 2^239` (S3); signed `long` bugs in pre-Osaka `tx.gasLimit >= 2^63` (S5) and header `blobGasUsed >= 2^63` (S6); Type-1 8-byte `chain_id` cap & 33-byte legacy `v` (S7); `bpo3Time` without `amsterdamTime` silently activating all Amsterdam EIPs (S8).
- **`erigon`**: wrapping EIP-1559 `next_base_fee >= 2^256` & discarded odd-gasLimit `MulDivOverflow` (S2); wrapping `8192 * parent.BaseFee` at `>= 2^243`, early `FakeExponential` overflow (`excess = 811,346,079`), and `panic(err)` in `NewEVMBlockContext` (S3); `"gloas"` instead of `"amsterdam"` blob schedule key (S8).
- **`ethrex` (main L1 client)**: `u64` `base_fee_per_gas` cap (S2); premature `U256` `fake_exponential` overflow with `.unwrap_or_default()` returning `0` and inverting EIP-7918 reserve pricing + unconditional block rejection (S3); `CallFrame.gas_remaining: i64` rejecting pre-Osaka `tx.gasLimit >= 2^63` (S5); `u64` `max_fee_per_gas`/`max_priority_fee_per_gas` on EIP-1559/4844/7702 txs (S7).
- **`nethermind`**: wrapping `8192 * parent.BaseFee` at `>= 2^243`, wrapping `131072 * UInt256.MaxValue`, and premature `FakeExponentialOverflow` throwing `OverflowException` (S3); header-only `blobGasUsed` omission (S6); legacy EIP-155 `v >= 2^64` RLP rejection breaking valid `chain_id ∈ [2^63 - 17, 2^64 - 1]` (S7); `bogotaTime` ordered before `bpo3Time` in `ValidateForkOrder` (S8).
- **`geth`**: raw-RLP acceptance of 33-byte `header.BaseFee >= 2^256` with uncalled `Header.SanityCheck()` (S2); silent mod-`2^256` truncation in `opBlobBaseFee` when `BlobBaseFee >= 2^256` (S3); `LatestFork`/`BlobConfig` prematurely exposing BPO3+ in `eth_config` at `AmsterdamTime` (S8).

Live execution of [check_validation_overflows.go](probe/check_validation_overflows.go) against `vendor/go-ethereum` passed all 35/35 assertions, directly reproducing `geth`'s raw-RLP 33-byte `BaseFee` acceptance, `opBlobBaseFee` mod-`2^256` truncation, and `LatestFork`/`BlobConfig` premature-BPO3 bug while pinning exact expected outputs for differential execution of vectors `F1`–`F8` across all six clients.
