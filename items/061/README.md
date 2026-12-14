---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: [45b]
eips: [EIP-4844, EIP-7516, EIP-7594, EIP-7691, EIP-7840, EIP-7892, EIP-7918]
splits: [geth, besu, erigon, reth, ethrex, nethermind]
# main_md_summary: Legacy revm #45b u128 wrap remediated via evm2/alloy-eips, but 6-way extreme-regime blob splits remain: reth u128 calc_blob_fee cap (~444.3M excess) & u64 base_fee/saturating_add upfront; besu toLong()/UInt256/Wei.of; erigon/nethermind/ethrex U256 fake_exponential & EIP-7918 wraps/inversion; geth opBlobBaseFee mod-2^256 truncation
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 61: EIP-4844 + EIP-7691 + EIP-7918 + EIP-7594 — blob mechanics across Prague→Osaka→BPO1/BPO2

## Summary

EIP-4844 introduced type-`0x03` blob-carrying transactions with a
separate blob gas fee market (Cancun). EIP-7691 (Prague) bumped the
schedule to `target=6, max=9, update_fraction=5_007_716`. Osaka (Fusaka
EL) layers on EIP-7918 (base-fee-bounded blob pricing via `BLOB_BASE_COST
= 2^13`) and EIP-7594 (`MAX_BLOBS_PER_TX = 6`), while EIP-7892 BPO1
(`10/15/8_346_193`) and BPO2 (`14/21/11_684_671`) scale per-block blob
capacity without changing the per-tx 6-blob cap.

**Historical May 2026 finding vs 2026-12-13 pins:**

- **Legacy `revm` `#45b` finding (`284,284,039` silent `u128` wrap) is
  remediated:** `reth` replaced `bluealloy/revm` with `alloy-rs/evm2`
  `v1.0.0` (using `alloy-eips` `v2.7.0`/`v2.8.0`), eliminating the
  silent `u128` intermediate wrap at `excess_blob_gas = 284,284,039`.
- **All canonical mainnet paths are 6-of-6 aligned:** schedule
  constants across Cancun/Prague/Osaka/BPO1/BPO2, standard-range
  `excess_blob_gas` and EIP-7918 reserve-price derivation, type-3 tx
  validation, `BLOBHASH`, and the Osaka/BPO `MAX_BLOBS_PER_TX = 6` cap
  converge across all six clients.
- **Residual extreme-regime splits remain across all six clients (`impact:
  custom-chain`, `splits: [geth, besu, erigon, reth, ethrex,
  nethermind]`):**
  1. `reth` / `evm2`: `BlobParams::calc_blob_fee` returns **`u128`**
     (saturating at `2^128 - 1` around `excess_blob_gas ≈ 444.3M` under
     `5_007_716`), `Header.base_fee_per_gas` is capped at `u64`, and
     `eip4844.rs:90` uses `.saturating_add(tx.value)` in the upfront
     balance check (admitting `>= 2^256` total cost when `balance ==
     U256::MAX`).
  2. `besu`: `ExcessBlobGasCalculator.java:40` / `BlobGasValidationRule.java:58`
     call `.toLong()` on `parent.getBaseFee()` (throwing
     `ArithmeticException` at `>= 2^63`); `OsakaTargetingGasLimitCalculator.java:127`
     wraps `blobGasBaseFee * 131072` mod `2^256` (flipping EIP-7918 at
     `>= 2^239`) and `:113-116` uses signed `long` for
     `parentExcessBlobGas + parentBlobGasUsed`; `BlobFeeMarket.java:49`
     throws `IllegalArgumentException` in `Wei.of(...)` at `>= 2^256`;
     `BlobGasValidationRule.java:74` compares `headerBlobGasUsed` signed.
  3. `erigon`: `eip4844.go:78` wraps `8192 * parent.BaseFee` mod `2^256`
     at `>= 2^243`; `FakeExponential` overflows `uint256.Int` early at
     `excess = 811_346_079` (`~2^233.75`); `evm.go:67` calls `panic(err)`
     in `NewEVMBlockContext`.
  4. `ethrex`: `Header.base_fee_per_gas` is `u64`; `fake_exponential`
     overflows `U256` early (`~811M` / `~2^206`) and
     `calculate_base_fee_per_blob_gas` collapses `Err` to `0` (`block.rs:651`),
     **inverting the EIP-7918 reserve branch** (`block.rs:1093-1104`)
     while `get_base_fee_per_blob_gas()?` rejects the block.
  5. `nethermind`: `BlobGasCalculator.cs:172-177` ignores the overflow
     `bool`, wraps `8192 * BaseFeePerGas` mod `2^256` at `>= 2^243` and
     `131072 * UInt256.MaxValue` to `2^256 - 131072`, and
     `BlockExecutionContext.cs:66` throws `OverflowException` on
     `FakeExponentialOverflow`.
  6. `geth`: `*big.Int` math in `eip4844.go` is exact, **except**
     `opBlobBaseFee` (`core/vm/eips.go:287`) calls `SetFromBig` discarding
     overflow, silently truncating `BLOBBASEFEE` (`0x4a`) mod `2^256`
     when `>= 2^256`.

All divergences require custom-genesis / synthetic extreme state (`excess_blob_gas >= ~444.3M`, `base_fee >= 2^63`, or `balance == 2^256 - 1`) and are mainnet-unreachable under organic traffic (`impact: custom-chain`; `## Mainnet reachability` omitted).

## Question

For blob-carrying transactions and the blob fee market across Prague,
Osaka (Fusaka EL), and BPO1/BPO2 on the 2026-12-13 client pins:

  1. Are the schedule constants identical across all six clients
     (`Cancun 3/6/3_338_477`, `Prague/Osaka 6/9/5_007_716`, `BPO1
     10/15/8_346_193`, `BPO2 14/21/11_684_671`), including EIP-7892's
     inheritance of Prague/BPO schedules at Osaka?
  2. Is `excess_blob_gas` header derivation identical, including the
     EIP-7918 post-Osaka reserve-price branch (`BLOB_BASE_COST *
     parent.base_fee > GAS_PER_BLOB * blob_base_fee`), and where do
     integer widths diverge?
  3. Is `fake_exponential` (and downstream `BlockEnv.blob_basefee`) still
     subject to legacy `revm`'s `284,284,039` `u128` wrap in `evm2` /
     `reth`, and what are the exact cross-client overflow/saturation
     boundaries?
  4. Are blob-tx validation rules (`tx.to != None`, non-empty hash list,
     `h[0] == 0x01`, `max_fee_per_blob_gas >= blob_gasprice`, upfront
     balance check) enforced identically?
  5. Are `BLOBHASH` (`0x49`) and `BLOBBASEFEE` (`0x4a`) opcode semantics
     uniform, including `>= 2^128` and `>= 2^256` regimes?
  6. Does Osaka's per-tx `MAX_BLOBS_PER_TX = 6` cap (EIP-7594) hold
     uniformly at Osaka and across BPO1/BPO2 (`max = 15, 21`)?

## Hypotheses

- **H1.** All six clients share identical schedule constants for Cancun
  (`3/6/3_338_477`), Prague/Osaka (`6/9/5_007_716`), BPO1
  (`10/15/8_346_193`), and BPO2 (`14/21/11_684_671`). Per EIP-7892,
  Osaka inherits Prague's schedule without a separate Osaka `BlobConfig`.
- **H2.** `excess_blob_gas` derivation matches on canonical inputs,
  including Osaka's EIP-7918 reserve branch (`BLOB_BASE_COST = 8192`),
  but diverges across clients on extreme `parent.base_fee` (`>= 2^63`,
  `>= 2^64`, `>= 2^243`) and overflowing `blob_base_fee` (`>= 2^128`,
  `>= ~2^233.75`, `>= 2^239`).
- **H3.** Legacy `revm`'s `284,284,039` `u128` wrap (#45b) is gone after
  `reth` migrated to `evm2` + `alloy-eips`, but `alloy-eips`'s
  `calc_blob_fee -> u128` still caps `blob_basefee` at `2^128 - 1`
  (`~444.3M` excess on Prague/Osaka), splitting from `U256`/`uint256`
  clients (which fail around `~811M`) and `BigInt` clients (`geth`,
  `besu`).
- **H4.** Core type-3 validation (`to != None`, `len >= 1`, `h[0] ==
  0x01`, `max_fee_per_blob_gas >= blob_gasprice`) matches across all six;
  `evm2`'s `.saturating_add(tx.value)` upfront balance check diverges on
  `>= 2^256` upfront max cost at `balance == U256::MAX`.
- **H5.** `BLOBHASH(i)` is identical across all six; `BLOBBASEFEE`
  diverges when `blob_base_fee` crosses `2^128` (`reth`), `U256`
  `fake_exponential` limits (`erigon`, `ethrex`, `nethermind`), and
  `2^256` (`geth` mod-`2^256` wrap vs `besu` `IllegalArgumentException`).
- **H6.** Osaka's `MAX_BLOBS_PER_TX = 6` cap is enforced uniformly at
  Osaka, BPO1, and BPO2 across all six clients.

## Findings

### geth

- **Schedule constants (`params/config.go:243-282, 595-608`,
  `params/chainspecs/mainnet.json:24-49`):** `DefaultCancunBlobConfig =
  (3, 6, 3338477)`, `DefaultPragueBlobConfig = (6, 9, 5007716)`,
  `DefaultBPO1BlobConfig = (10, 15, 8346193)`, `DefaultBPO2BlobConfig =
  (14, 21, 11684671)`. Since May 2026, `DefaultOsakaBlobConfig` and
  `BlobScheduleConfig.Osaka` were **removed** per EIP-7892 (`params/config.go:597-599`:
  *"Named forks such as Osaka or Amsterdam inherit the most recently
  configured BPO entry and must not declare their own BlobConfig"*).
  `latestBlobConfig` (`consensus/misc/eip4844/eip4844.go:56-89`)
  resolves `IsBPO5 -> ... -> IsBPO1 -> IsPrague -> IsCancun` by timestamp.
  H1 ✓.
- **`excess_blob_gas` (`consensus/misc/eip4844/eip4844.go:129-169`):**
  `CalcExcessBlobGas` passes `isOsaka = config.IsOsaka(config.LondonBlock,
  headTimestamp)` and `latestBlobConfig(config, headTimestamp)`. In
  `calcExcessBlobGas`: `reservePrice = 8192 * parent.BaseFee` and
  `blobPrice = bcfg.blobBaseFee(parentExcessBlobGas) * 131072` are
  computed in unbounded `*big.Int` (exact at `2^63`, `2^243`, and `>=
  2^256`; minor unchecked `uint64` `parentExcessBlobGas +
  parentBlobGasUsed` at `:146, :163`). H2 ✓.
- **`fake_exponential` (`consensus/misc/eip4844/eip4844.go:46-48,
  225-238`):** Unbounded `*big.Int` Taylor expansion, exact at all
  excess values. H3 ✓.
- **Blob-tx validation (`core/state_transition.go:468-521, 630-670`,
  `params/protocol_params.go:208`):** `msg.To == nil`, `len(msg.BlobHashes)
  == 0`, `rules.IsOsaka && len(msg.BlobHashes) > params.BlobTxMaxBlobs`
  (`= 6`, enforced at Osaka, BPO1, and BPO2), `kzg4844.IsValidVersionedHash`,
  `BlobGasFeeCap.CmpBig(BlobBaseFee) < 0`, and `uint256`
  `MulOverflow`/`AddOverflow` upfront balance checks. H4, H6 ✓.
- **Opcodes (`core/vm/eips.go:274-289, 299-326`):** `opBlobHash`
  matches spec. However, `opBlobBaseFee` (`:286-289`) executes
  `scope.Stack.get().SetFromBig(evm.Context.BlobBaseFee)`, discarding
  the returned overflow boolean and **silently truncating `BLOBBASEFEE`
  mod `2^256`** when `BlobBaseFee >= 2^256` (confirmed live in probe at
  `excess = 900_000_000`, `bitLen = 260`). H5 partial ✗ at `>= 2^256`.

### besu

- **Schedule constants (`config/src/main/java/org/hyperledger/besu/config/BlobSchedule.java:24-30`,
  `config/src/main/resources/mainnet.json:32-46`):** `CANCUN_DEFAULT =
  (3, 6, 3338477)`, `PRAGUE_DEFAULT = (6, 9, 5007716)`, `BPO2_DEFAULT =
  (14, 21, 11684671)`; `mainnet.json` sets `bpo1 = (10, 15, 8346193)`
  and `bpo2 = (14, 21, 11684671)`. `MainnetProtocolSpecs.java:1041-1093,
  1335-1351` applies BPO schedules via `applyBlobSchedule`. H1 ✓.
- **`excess_blob_gas` (`OsakaTargetingGasLimitCalculator.java:108-136`,
  `ExcessBlobGasCalculator.java:31-42`, `BlobGasValidationRule.java:56-77`):**
  Canonical path matches spec; EIP-7918 branch uses `BLOB_BASE_COST = 1 <<
  13`. **Three extreme-input bugs:** (1) `ExcessBlobGasCalculator.java:40`
  and `BlobGasValidationRule.java:58` call `parent.getBaseFee().orElse(Wei.ZERO).toLong()`,
  throwing uncaught `ArithmeticException` at `parent.BaseFee >= 2^63`;
  (2) `OsakaTargetingGasLimitCalculator.java:127` computes
  `blobGasBaseFee.toUInt256().multiply(blobGasPerBlob)` in wrapping
  `UInt256`, wrapping mod `2^256` when `blobGasBaseFee >= 2^239` and
  flipping the EIP-7918 branch; (3) `:113-116` uses signed `long` for
  `parentExcessBlobGas + parentBlobGasUsed`. Additionally,
  `BlobGasValidationRule.java:74` checks `headerBlobGasUsed >
  currentBlobGasLimit` signed (allowing `>= 2^63` multiples of `131072`
  through standalone header validation). H2 partial ✗.
- **`fake_exponential` (`BlobFeeMarket.java:47-74`, `Wei.java:50-52`):**
  `fakeExponential` computes in arbitrary-precision `BigInteger` (exact
  even through bit-255 `[2^255, 2^256 - 1]`), but `Wei.of(...)` constructs
  `UInt256.valueOf(BigInteger)`, throwing uncaught `IllegalArgumentException`
  when `fakeExponential >= 2^256`. H3 partial ✗ at `>= 2^256`.
- **Blob-tx validation (`MainnetTransactionValidator.java:125-137,
  233-256, 286-296`, `MainnetBlobsValidator.java:108-146`,
  `OsakaTargetingGasLimitCalculator.java:40, 81-82`):** `PROTOCOL_MAX_BLOBS_PER_TRANSACTION
  = 6` clamped with `Math.min(6, maxBlobsPerBlock)` keeps per-tx cap at
  6 across Osaka, BPO1, and BPO2. Upfront `BigInteger` cost check rejects
  `bitLength() > 256` (`MainnetTransactionValidator.java:286-296`). H4,
  H6 ✓.
- **Opcodes (`BlobHashOperation.java:49-70`, `BlobBaseFeeOperation.java:34-39`):**
  `BlobHashOperation` and `BlobBaseFeeOperation` push 32-byte `Wei`. H5
  (reverts/throws before opcode if `blobGasPrice >= 2^256`).

### erigon

- **Schedule constants (`execution/protocol/params/protocol.go:195-204,
  313-323`, `execution/chain/spec/chainspecs/mainnet.json:33-47`,
  `execution/chain/chain_config.go:433-459`):** `DefaultCancunBlobConfig
  = (3, 6, 3338477)`, `DefaultPragueBlobConfig = (6, 9, 5007716)`,
  `mainnet.json` configures `bpo1 = (10, 15, 8346193)` and `bpo2 = (14,
  21, 11684671)`. `GetBlobConfig` selects the latest `*activation <= time`.
  H1 ✓.
- **`excess_blob_gas` (`execution/protocol/misc/eip4844.go:62-83`):**
  EIP-7918 branch (`if config.IsOsaka(currentHeaderTime)`) has two
  extreme-regime bugs at `:77-78`: (1) unchecked
  `uint256.NewInt(0).Mul(blobBaseCost, parent.BaseFee)` wraps mod
  `2^256` at `parent.BaseFee >= 2^243`; (2) `!overflow` short-circuits
  to `false` when `FakeExponential` overflows `uint256.Int` early
  (`excess >= 811_346_079`), skipping the reserve branch even if
  `parent.BaseFee >= 2^238`. H2 partial ✗.
- **`fake_exponential` (`execution/protocol/misc/eip4844.go:87-107,
  156-174`, `execution/protocol/evm.go:62-69`):** Uses `uint256.Int`
  with `MulOverflow`/`AddOverflow`/`MulDivOverflow` guards. Because
  `output` accumulates `term * denom` before the final `/ denom`, it
  overflows early at `excess = 811_346_079` under `5_007_716` (`~2^233.75`,
  tested at `eip4844_test.go:78-81`), and `NewEVMBlockContext` (`evm.go:67`)
  calls **`panic(err)`**, crashing the node process. H3 partial ✗.
- **Blob-tx validation (`execution/protocol/txn_executor.go:268-270,
  339-359, 396-423`, `execution/types/blob_tx.go:43-59`):** Enforces
  `rules.IsOsaka && len(st.msg.BlobHashes()) > params.MaxBlobsPerTxn`
  (`= 6`, holding across Osaka/BPO1/BPO2), `ValidateBlobPrerequisites`,
  `blobGasPrice.Cmp(&maxFeePerBlobGas) > 0`, and `uint256`
  `MulOverflow`/`AddOverflow` upfront balance checks. H4, H6 ✓.
- **Opcodes (`execution/vm/eips.go:269-278, 306-310`):** `opBlobHash`
  and `opBlobBaseFee` match spec whenever block context succeeds. H5
  partial ✗ (`panic(err)` before execution at `excess >= 811_346_079`).

### evm2

Audited across `vendor/evm2` (`v1.0.0`, pinning `alloy-eips = "2.7.0"`
in `Cargo.lock:169-170`) and `vendor/reth` (`v2.12.1-116-g633973fb04`,
pinning `evm2 = "1.0.0"` and `alloy-eips = "2.8.0"` in `Cargo.lock:291-292`;
note external `alloy-*` crate sources are not cached locally on disk in
this sandbox, so boundaries at `BlobParams::calc_blob_fee` and
`next_block_excess_blob_gas_osaka` are cited at `vendor/evm2` /
`vendor/reth` call sites and unit tests).

- **Schedule constants (`vendor/reth/crates/chainspec/src/spec.rs:135-138,
  1344-1345, 2977-3005`, `vendor/evm2/crates/eest/src/blockchaintest/types.rs:474-483`):**
  `BlobParams::cancun() = (3, 6, 3338477)`, `prague() = osaka() = (6, 9,
  5007716)`, `bpo1() = (10, 15, 8346193)`, `bpo2() = (14, 21, 11684671)`.
  H1 ✓.
- **`excess_blob_gas` (`vendor/reth/crates/consensus/common/src/validation.rs:422-456`,
  `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:1016-1067,
  1995-2016`):** `reth` passes `parent_base_fee_per_gas: u64` (`Header.base_fee_per_gas`
  is `Option<u64>`) to `blob_params.next_block_excess_blob_gas_osaka(...)`.
  Unlike `evm2`'s EEST test runner (`execute.rs:1016-1067`, which writes a
  custom `U512` `reserve_price_exceeds_blob_price` because *"the blob
  price exceeds `u128`"* at `:2010` and `base_fee` can exceed `u64`),
  `reth` rejects `parent.base_fee_per_gas >= 2^64` and relies on `u128`
  `calc_blob_fee` inside `next_block_excess_blob_gas_osaka`. H2 partial ✗.
- **`fake_exponential` & `blob_basefee` (`vendor/reth/crates/ethereum/evm/src/convert.rs:83,
  111, 118-123`, `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:1106-1109`):**
  Both `reth` and `evm2` populate `BlockEnv.blob_basefee: U256` via
  `U256::from(params.calc_blob_fee(excess_blob_gas))`. `evm2`/`alloy-eips`
  replaced legacy `revm`, remediating `#45b`'s `284,284,039` silent `u128`
  wrap. **However**, `BlobParams::calc_blob_fee` returns **`u128`**
  (documented in `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:2010`
  and `vendor/reth/crates/rpc/rpc-eth-types/src/receipt.rs:29`), capping
  `blob_basefee` at `u128::MAX = 2^128 - 1` once `excess_blob_gas >=
  ~444.3M` under `5_007_716` (`~740.6M` under BPO1, `~1.037B` under BPO2).
  In addition, `EthEvmEnv::block_blob_base_fee` (`vendor/reth/crates/ethereum/evm/src/lib.rs:156-158`,
  called by payload builder at `payload/src/lib.rs:224` and RPC)
  further saturates via `.saturating_to()` to **`u64`**. H3 partial ✗.
- **Blob-tx validation (`vendor/evm2/crates/evm2/src/ethereum/eip4844.rs:51-54,
  83-91, 149-170`, `vendor/evm2/crates/evm2/src/version/mod.rs:137-145`,
  `vendor/reth/crates/ethereum/evm/src/lib.rs:321-324`):**
  `validate_blobs` enforces non-empty, `<= version.max_blobs_per_tx`,
  and `blob[0] == VERSIONED_HASH_VERSION_KZG` (`0x01`); `validate_blob_fee`
  enforces `max_fee_per_blob_gas >= blob_basefee`. `reth` sets
  `version.max_blobs_per_tx = blob_params.max_blobs_per_tx as usize` (`6`
  for Osaka, BPO1, and BPO2; `9` for Prague). **Upfront balance split:**
  `eip4844.rs:90` computes `max_gas_cost.saturating_add(max_blob_gas_cost).saturating_add(tx.value)`,
  clamping `>= 2^256` total cost to `U256::MAX` and admitting invalid txs
  when `sender.balance == U256::MAX`. H4 partial ✗; H6 ✓.
- **Opcodes (`vendor/evm2/crates/evm2/src/interpreter/instructions/block.rs:73-82`):**
  `blobhash` uses `index.to_usize_saturated()` and `get(index).copied().unwrap_or_default()`;
  `blobbasefee` pushes `cx.state.host().block_env().blob_basefee` (which
  is capped at `u128::MAX` by `calc_blob_fee`). H5 partial ✗ at `>= 2^128`.

### ethrex

- **Schedule constants (`crates/common/types/constants.rs:9-10, 35-37`,
  `crates/common/types/genesis.rs:175-213, 507-541`,
  `crates/vm/levm/src/constants.rs:75-78`):** Cancun `(3, 6, 3338477)`,
  Prague/Osaka `(6, 9, 5007716)`, BPO1 `(10, 15, 8346193)`, BPO2 `(14,
  21, 11684671)`. `get_fork_blob_schedule` dispatches by timestamp. H1 ✓.
- **`excess_blob_gas` (`crates/common/types/block.rs:141, 641-652,
  1082-1107`):** `BlockHeader.base_fee_per_gas` is `Option<u64>`. In
  `calc_excess_blob_gas`, the Osaka EIP-7918 check calls
  `calculate_base_fee_per_blob_gas(...)` which does `.unwrap_or_default()`,
  returning **`0`** whenever `fake_exponential` overflows `U256` (`~811M`
  under `5_007_716`). Then `GAS_PER_BLOB * 0 = 0 < BLOB_BASE_COST *
  parent_base_fee_per_gas` **falsely triggers the EIP-7918 reserve
  branch** for any `parent_base_fee_per_gas > 0` (also unchecked `u64`
  adds at `:1087, :1101` and panicking `U256::mul` at `:1095`). H2
  partial ✗.
- **`fake_exponential` (`crates/common/types/block.rs:641-706`,
  `crates/vm/levm/src/utils.rs:141-154`, `crates/vm/backends/levm/mod.rs:11983-11984`):**
  Production L1 client uses 256-bit `U256` with `checked_mul`/`checked_add`/`checked_div`
  (note `crates/guest-program-v2` has a separate 512-bit implementation not
  used by L1). Above `U256` overflow, `get_base_fee_per_blob_gas()?`
  returns `Err` and `LEVM::execute_block` rejects the entire block. H3
  partial ✗.
- **Blob-tx validation (`crates/vm/levm/src/hooks/default_hook.rs:721-735,
  765-825, 882-916`):** `validate_4844_tx` checks non-empty,
  `VALID_BLOB_PREFIXES` (`0x01`), block-max, and `vm.env.config.fork >=
  Fork::Osaka && blob_count > MAX_BLOB_COUNT_TX` (`= 6`, holding across
  BPO1/BPO2); `validate_max_fee_per_blob_gas` and `checked_mul`/`checked_add`
  upfront balance check match spec. H4, H6 ✓.
- **Opcodes (`crates/vm/levm/src/opcode_handlers/block.rs:213-254`):**
  `OpBlobHashHandler` and `OpBlobBaseFeeHandler` match spec whenever
  `get_base_fee_per_blob_gas()` succeeds. H5 partial ✗ above `U256`
  `fake_exponential` overflow.

### nethermind

- **Schedule constants (`Nethermind.Specs/Forks/18_Prague.cs:21-23`,
  `19_Osaka.cs`, `20_BPO1.cs:11-13`, `21_BPO2.cs:11-13`):** Prague/Osaka
  `(6, 9, 5007716)`, BPO1 `(10, 15, 8346193)`, BPO2 `(14, 21, 11684671)`.
  H1 ✓.
- **`excess_blob_gas` (`Nethermind.Evm/BlobGasCalculator.cs:148-186`):**
  EIP-7918 branch (`releaseSpec.IsEip7918Enabled`) at `:170-183` ignores
  the `bool` return from `TryCalculateFeePerBlobGas` (which sets
  `feePerBlobGas = UInt256.MaxValue` on overflow) and performs unchecked
  `UInt256` multiplies: `8192 * parentBlockHeader.BaseFeePerGas` wraps
  mod `2^256` at `>= 2^243`, and `131072 * UInt256.MaxValue` wraps to
  `2^256 - 131072`. H2 partial ✗.
- **`fake_exponential` (`BlobGasCalculator.cs:100-146`,
  `BlockExecutionContext.cs:63-68`):** `FakeExponentialOverflow` uses
  `UInt256` with `AddOverflow`/`MultiplyOverflow`, saturating to
  `UInt256.MaxValue` and returning `true`; `BlockExecutionContext.GetBlobBaseFee`
  throws `OverflowException` when `TryCalculateFeePerBlobGas` returns
  `false`. H3 partial ✗.
- **Blob-tx validation (`ReleaseSpec.cs:115`, `Eip7594Constants.cs:11`,
  `TxValidator.cs:427-495`, `BlockValidator.cs:411-471`,
  `TransactionProcessor.cs:1316-1343`):** `MaxBlobsPerTx =>
  IsEip7594Enabled ? Math.Min(6, MaxBlobCount) : MaxBlobCount` keeps
  per-tx cap at 6 across Osaka, BPO1, and BPO2. Versioned-hash, fee-cap,
  and `UInt256` checked upfront balance checks match spec. H4, H6 ✓.
- **Opcodes (`EvmInstructions.Environment.cs:451-465, 818-843`):**
  `InstructionBlobHash` and `InstructionBlobBaseFee` match spec whenever
  `GetBlobBaseFee` succeeds. H5 partial ✗ on `OverflowException`.

## Cross-reference table

| Aspect | `geth` | `besu` | `erigon` | `evm2` / `reth` | `ethrex` | `nethermind` |
|---|---|---|---|---|---|---|
| H1 Schedule (`Cancun`/`Prague`/`Osaka`/`BPO1`/`BPO2`) | ✓ (`Osaka` inherits Prague/BPO per EIP-7892) | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 `excess_blob_gas` + EIP-7918 | ✓ canonical; `uint64` add at `2^64` | ✗ `toLong()` throws `>= 2^63`; `blobFee*2^17` wraps `>= 2^239` | ✗ `8192*BaseFee` wraps `>= 2^243`; skips on ovf | ✗ `u64` `base_fee`; `u128` `calc_blob_fee` cap | ✗ `u64` `base_fee`; **`0` on `fake_exp` err inverts EIP-7918** | ✗ `8192*BaseFee` wraps `>= 2^243`; `131072*MaxValue` wraps |
| H3 `fake_exponential` (`#45b` & extreme) | ✓ `*big.Int` exact | ✓ `BigInteger`; `Wei.of` throws `>= 2^256` | ✗ `uint256` ovf at `811_346_079`; `panic(err)` | ✗ `#45b` fixed, **caps at `u128::MAX` (`~444.3M`)** | ✗ `U256` ovf `~811M`; rejects block | ✗ `UInt256` ovf `~811M`; throws `OverflowException` |
| H4 Blob-tx validation | ✓ | ✓ | ✓ | ✗ **`saturating_add` upfront at `U256::MAX`** | ✓ | ✓ |
| H5 `BLOBHASH` / `BLOBBASEFEE` | ✗ **`opBlobBaseFee` wraps mod `2^256`** | ✓ `< 2^256`; throws `>= 2^256` | ✗ `panic` at `>= 811_346_079` | ✗ caps at `u128::MAX` (`~444.3M`) | ✗ rejects block on `U256` ovf | ✗ throws `OverflowException` |
| H6 Osaka/BPO `MAX_BLOBS_PER_TX = 6` | ✓ `BlobTxMaxBlobs = 6` | ✓ `Math.min(6, max)` | ✓ `MaxBlobsPerTxn = 6` | ✓ `max_blobs_per_tx = 6` | ✓ `MAX_BLOB_COUNT_TX = 6` | ✓ `Math.Min(6, MaxBlobCount)` |

## Empirical tests

### Live Go probe against `vendor/go-ethereum` (`2026-12-14`)

1. **Original May 2026 probe (`items/061/probe/check_blob_mechanics.go`):**
   Running the unmodified May 2026 probe against `vendor/go-ethereum`
   (`v1.17.11-40-gd8087aba2`) failed to compile because EIP-7892 removed
   `DefaultOsakaBlobConfig` and `BlobScheduleConfig.Osaka`:

```text
$ cd vendor/go-ethereum && go run ../../items/061/probe/check_blob_mechanics.go
# command-line-arguments
../../items/061/probe/check_blob_mechanics.go:89:36: undefined: params.DefaultOsakaBlobConfig
../../items/061/probe/check_blob_mechanics.go:90:33: undefined: params.DefaultOsakaBlobConfig
../../items/061/probe/check_blob_mechanics.go:91:44: undefined: params.DefaultOsakaBlobConfig
../../items/061/probe/check_blob_mechanics.go:148:5: unknown field Osaka in struct literal of type params.BlobScheduleConfig
../../items/061/probe/check_blob_mechanics.go:148:20: undefined: params.DefaultOsakaBlobConfig
```

2. **Updated probe (`items/061/probe/check_blob_mechanics.go`):**
   Updated the probe for the 2026-12-13 EIP-7892 BPO layout (Cancun,
   Prague, Osaka inheritance, BPO1, BPO2, EIP-7918 reserve branch,
   extreme `CalcBlobFee` thresholds, and `SetFromBig` mod-`2^256`
   truncation). Executed live against `vendor/go-ethereum`:

```text
$ cd vendor/go-ethereum && go run ../../items/061/probe/check_blob_mechanics.go
[H1] schedule constants (2026-12-13 EIP-7892 BPO layout)
  PASS  params.BlobTxBlobGasPerBlob  [got=131072 want=131072]
  PASS  params.BlobTxMaxBlobs  [got=6 want=6]
  PASS  params.BlobBaseCost  [got=8192 want=8192]
  PASS  Cancun.Target  [got=3 want=3]
  PASS  Cancun.Max  [got=6 want=6]
  PASS  Cancun.UpdateFraction  [got=3338477 want=3338477]
  PASS  Prague.Target  [got=6 want=6]
  PASS  Prague.Max  [got=9 want=9]
  PASS  Prague.UpdateFraction  [got=5007716 want=5007716]
  PASS  BPO1.Target  [got=10 want=10]
  PASS  BPO1.Max  [got=15 want=15]
  PASS  BPO1.UpdateFraction  [got=8346193 want=8346193]
  PASS  BPO2.Target  [got=14 want=14]
  PASS  BPO2.Max  [got=21 want=21]
  PASS  BPO2.UpdateFraction  [got=11684671 want=11684671]
  PASS  Osaka inherits Prague Target  [got=6 want=6]
  PASS  Osaka inherits Prague Max  [got=9 want=9]
  PASS  BPO1 Target  [got=10 want=10]
  PASS  BPO1 Max  [got=15 want=15]
  PASS  BPO2 Target  [got=14 want=14]
  PASS  BPO2 Max  [got=21 want=21]

[H2] excess_blob_gas derivation (Prague canonical + Osaka EIP-7918)
  PASS  Prague pE=0 pU=0  [got=0 want=0 (fresh start, no blobs)]
  PASS  Prague pE=0 pU=786432  [got=0 want=0 (fresh + 6 blobs (target met))]
  PASS  Prague pE=0 pU=1179648  [got=393216 want=393216 (fresh + 9 blobs (max))]
  PASS  Prague pE=0 pU=655360  [got=0 want=0 (fresh + 5 blobs (under target))]
  PASS  Prague pE=131072 pU=786432  [got=131072 want=131072 (carryover 1 + 6 blobs)]
  PASS  Prague pE=131072 pU=655360  [got=0 want=0 (carryover 1 + 5 blobs)]
  PASS  Prague pE=393216 pU=1179648  [got=786432 want=786432 (carryover 3 + 9 blobs)]
  PASS  Osaka EIP-7918 BaseFee=16 (no reserve)  [got=393216 want=393216]
  PASS  Osaka EIP-7918 BaseFee=17 (reserve active)  [got=393216 want=393216]
  PASS  Osaka EIP-7918 reserve scales carryover  [got=1048576 want=1048576]

[H3] CalcBlobFee == reference fakeExponential + extreme threshold bitLen
  PASS  Prague excess=0  [bitLen=1 prefix=1]
  PASS  Prague excess=131072  [bitLen=1 prefix=1]
  PASS  Prague excess=100M  [bitLen=29 prefix=470442149]
  PASS  legacy revm #45b threshold (284,284,039)  [bitLen=82 prefix=4513890120847598646169468]
  PASS  near u128 ceiling (~444.3M)  [bitLen=129 prefix=340365211038648073055667094539123767254]
  PASS  Erigon uint256 overflow threshold (811,346,079)  [bitLen=234 prefix=23122735928277315223002264205955086985999396346439594896808683454333354]
  PASS  item #89 >2^256 threshold (900M)  [bitLen=260 prefix=1128641559578877373527033468910819553115627901862717335369860918279355161995421]
  PASS  BPO1 excess=200M  [bitLen=35 prefix=25527476631]
  PASS  BPO2 excess=200M  [bitLen=25 prefix=27137919]
  PASS  H5 geth SetFromBig overflows & truncates mod 2^256 at excess=900M  [bitLen=260 overflowed=true]

[H6] Osaka per-tx 6-blob cap <= per-block max
  PASS  Osaka cap (6) <= block max (9)  [6 <= 9]
  PASS  BPO1 cap (6) <= block max (15)  [6 <= 15]
  PASS  BPO2 cap (6) <= block max (21)  [6 <= 21]

Done. Checks: 44  Failures: 0
```

Full 6-client differential execution of the extreme-regime vectors below
remains deferred (`status: source-code-reviewed`).

### Differential fuzzing vectors

#### F1 — Legacy `#45b` parity regression (`excess_blob_gas = 284,284,039`) vs `u128` ceiling (`excess_blob_gas = 444,300,000`)

- **Pre-state:** Custom Osaka genesis (`target = 6`, `max = 9`,
  `updateFraction = 5_007_716`). Contract `0x4444...4444` deploys code
  `0x4a5f5500` (`BLOBBASEFEE; PUSH0; SSTORE; STOP`). Two test blocks:
  `B_284M` with `excess_blob_gas = 284_284_039`, and `B_444M` with
  `excess_blob_gas = 444_300_000`.
- **Trigger:** Empty-blob type-2 tx calling `0x4444...4444` in each
  block.
- **Per-client expected outcome:**
  - `B_284M`: All six 2026-12-13 clients (including `reth`/`evm2` via
    `alloy-eips`, unlike legacy `revm`) store the 82-bit truth
    `4_513_890_120_847_598_646_169_468`.
  - `B_444M`: `geth`, `besu`, `erigon`, `ethrex`, and `nethermind`
    store the 129-bit truth `340_365_211_038_648_073_055_667_094_539_123_767_254`;
    **`reth` / `evm2`** saturates `calc_blob_fee` to `u128::MAX`
    (`340_282_366_920_938_463_463_374_607_431_768_211_455`).
- **Divergence claim:** 1-vs-5 `state_root` split (`reth` vs 5 others)
  on `B_444M`; confirms legacy `#45b` remediation on `B_284M`.

#### F2 — `fake_exponential` `uint256` early overflow + EIP-7918 branch inversion (`excess_blob_gas = 811,346,079`)

- **Pre-state:** Custom Osaka parent header with `excess_blob_gas =
  811_346_079`, `blob_gas_used = 393_216`, `base_fee_per_gas = 1`.
  True `blob_base_fee` is 234 bits (`~2.31e70`), so `8192 * 1 < 131072 *
  2.31e70` and expected child `excess_blob_gas = 810_952_863`. Child
  includes a call to `0x4a5f5500`.
- **Trigger:** Import and execute child block.
- **Per-client expected outcome:**
  - `geth`, `besu`: accept child with `excess_blob_gas = 810_952_863`
    and store exact 234-bit `BLOBBASEFEE`.
  - `erigon`: `FakeExponential` overflows `uint256.Int` (`eip4844_test.go:81`)
    and `NewEVMBlockContext` panics (`evm.go:67`).
  - `nethermind`: `FakeExponentialOverflow` overflows and
    `BlockExecutionContext.GetBlobBaseFee` throws `OverflowException`.
  - `ethrex`: `calculate_base_fee_per_blob_gas` collapses `Err` to `0`,
    falsely triggers EIP-7918 reserve branch (`excess_blob_gas =
    811_477_151`), and `LEVM::execute_block` rejects the block.
  - `reth` / `evm2`: accepts `excess_blob_gas = 810_952_863` and stores
    `u128::MAX` in slot 0.
- **Divergence claim:** 4-way block-validity, crash, `excess_blob_gas`,
  and `state_root` split.

#### F3 — `BLOBBASEFEE >= 2^256` (`excess_blob_gas = 900,000,000`) & EIP-7918 `parent.base_fee` wraps (`2^63`, `2^243`)

- **Pre-state:** Custom Osaka blocks:
  - `P3a`: `parent.base_fee = 2^63`, `parent.excess_blob_gas =
    1_000_000`, `parent.blob_gas_used = 393_216` (expected child
    `excess_blob_gas = 1_131_072`).
  - `P3b`: `parent.base_fee = 2^243`, same blob fields (expected
    `1_131_072`).
  - `P3c`: `excess_blob_gas = 900_000_000` (`CalcBlobFee` is 260 bits
    `> 2^256`), tx runs `0x4a5f5500`.
- **Trigger:** Import child block for `P3a`–`P3c`.
- **Per-client expected outcome:**
  - `P3a`: `geth`, `erigon`, `nethermind`, `reth`, `ethrex` accept
    `1_131_072`; **`besu`** throws `ArithmeticException` (`Wei.toLong()`).
  - `P3b`: `geth` accepts `1_131_072`; **`erigon`, `nethermind`** wrap
    `8192 * 2^243 = 0` and expect `606_784`; `besu`/`reth`/`ethrex` fail
    on `parent.base_fee`.
  - `P3c`: **`geth`** accepts and stores `BlobBaseFee mod 2^256`;
    `besu`/`erigon`/`nethermind`/`ethrex` throw/panic/reject; `reth`
    saturates at `u128::MAX`.
- **Divergence claim:** Multi-way block-validity, `excess_blob_gas`, and
  `state_root` split.

#### F4 — EIP-4844 `>= 2^256` upfront balance check & BPO1/BPO2 `MAX_BLOBS_PER_TX = 6` parity

- **Pre-state:** Osaka/BPO2 block (`base_fee = 1`, `excess_blob_gas = 0`,
  `max_blobs_per_block = 21`).
  - `T4a`: Sender `0x1111...1111` has `balance = 2^256 - 1`; type-3 tx
    with `gas_limit = 21_000`, `max_fee_per_gas = 2`, 1 blob (`131_072`),
    `max_fee_per_blob_gas = 2`, `value = 2^256 - 1 - 152_072` (max
    upfront `= 2^256 + 152_071 >= 2^256`, actual debit `= 2^256 - 1`).
  - `T4b`: Single type-3 tx with `7` blobs on BPO2 (`max_blobs_per_block
    = 21`).
- **Trigger:** Execute `T4a` and `T4b`.
- **Per-client expected outcome:**
  - `T4a`: `geth`, `besu`, `erigon`, `ethrex`, `nethermind` reject;
    **`reth` / `evm2`** saturates `max_upfront` at `U256::MAX` and
    executes with status `1`.
  - `T4b`: All six clients reject `7`-blob tx (`MAX_BLOBS_PER_TX = 6`).
- **Divergence claim:** 1-vs-5 (`reth`) `state_root` split on `T4a`;
  6-of-6 parity regression on `T4b`.

## Conclusion

Re-verification on the 2026-12-13 pins shifts Item #61's split profile:

1. **Legacy `#45b` remediated:** `reth`'s migration from `revm` to
   `alloy-rs/evm2 v1.0.0` (`alloy-eips v2.8.0`) eliminated the
   `excess_blob_gas = 284,284,039` silent `u128` wrap.
2. **EIP-7892 BPO1/BPO2 aligned:** All six clients converge on Cancun
   (`3/6/3_338_477`), Prague/Osaka (`6/9/5_007_716`), BPO1 (`10/15/8_346_193`),
   and BPO2 (`14/21/11_684_671`), and enforce `MAX_BLOBS_PER_TX = 6`
   across Osaka, BPO1, and BPO2. (`geth` removed `DefaultOsakaBlobConfig`
   and `BlobScheduleConfig.Osaka`, requiring an update to
   `items/061/probe/check_blob_mechanics.go`, which now passes 44/44
   live checks.)
3. **Six-way extreme-regime splits remain (`impact: custom-chain`,
   `splits: [geth, besu, erigon, reth, ethrex, nethermind]`):**
   - `reth` / `evm2`: `calc_blob_fee` `u128` ceiling (`~444.3M` excess),
     `u64` `base_fee_per_gas` cap, `.saturating_add` upfront balance
     check (`eip4844.rs:90`).
   - `besu`: `Wei.toLong()` `ArithmeticException` (`>= 2^63`), wrapping
     `blobGasBaseFee * 131072` (`>= 2^239`), `Wei.of` `IllegalArgumentException`
     (`>= 2^256`), signed `long` `currentExcessBlobGas` and `blobGasUsed`.
   - `erigon`: wrapping `8192 * parent.BaseFee` (`>= 2^243`), early
     `FakeExponential` `uint256` overflow (`811_346_079`), `panic(err)`
     in `NewEVMBlockContext`.
   - `ethrex` (L1 main): `u64` `base_fee_per_gas`, early `U256`
     `fake_exponential` overflow collapsing to `0` and inverting the
     EIP-7918 reserve branch (`block.rs:651, 1093-1104`).
   - `nethermind`: wrapping `8192 * BaseFeePerGas` (`>= 2^243`) and
     `131072 * UInt256.MaxValue`, early `FakeExponentialOverflow` throwing
     `OverflowException`.
   - `geth`: `opBlobBaseFee` (`core/vm/eips.go:287`) silently truncating
     `BLOBBASEFEE >= 2^256` mod `2^256`.

Status is `source-code-reviewed` pending 6-client differential execution
of `F1`–`F4`.
