---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [59, 120, 157, 161]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7825, EIP-8037, EIP-8282]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 192: EIP-8037 total tx gas cap (2^32 - 1) and system-call state-gas reservoir split

## Summary

Two post-May-2026 EIP-8037 (Amsterdam) additions were audited across all six production Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) and contrasted against retired legacy `vendor/revm` (`61eb0f23`):

1. **Absolute total transaction gas cap (`TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1 = 4,294,967,295`)**: under Amsterdam, EIP-7825's `2^24` cap bounds only execution gas (`max(intrinsic_gas, calldata_floor_gas_cost) <= TX_MAX_GAS_LIMIT`), while `tx.gas` as a whole must satisfy `tx.gas <= 2^32 - 1` (`vendor/EIPs/EIPS/eip-8037.md:40,76`).
2. **System-call state-gas reservoir split (`30,000,000` `gas_left` + `16 × 64 × 1,530 = 1,566,720` `state_gas_reservoir`)**: system calls (EIP-4788, EIP-2935, EIP-7002, EIP-7251, and Amsterdam's EIP-8282 builder deposit/exit) retain `30,000,000` in `gas_left` and receive an additional `1,566,720` strictly in `state_gas_reservoir`, remaining isolated from block gas accounting (`vendor/EIPs/EIPS/eip-8037.md:35-39,288-300`).

**Result (`impact: none` across all 6 production clients):** All six production clients implement both surfaces identically at source level — exact constant `4,294,967,295` with unsigned strict-`>` comparison on Amsterdam across all transaction types, and exact `(gas_left = 30,000,000, state_gas_reservoir = 1,566,720)` split on Amsterdam (`reservoir = 0` pre-Amsterdam) across all six system contracts. Both surfaces *did* diverge in retired legacy `vendor/revm` (`61eb0f23`), which omits `TX_MAX_TOTAL_GAS_LIMIT` entirely (`validation.rs:150-160`) and places all `31,566,720` system-call gas into regular `gas_left` with `reservoir = 0` even pre-Amsterdam (`system_call.rs:46-47`, `cfg/gas.rs:569-577`); `reth` replaced `revm` with `alloy-rs/evm2`, closing both divergences in production.

## Question

At the 2026-12-13 Amsterdam client pins, do all six production EL clients agree with the canonical EIP-8037 specification (`vendor/EIPs/EIPS/eip-8037.md`) and with each other on:

1. **Total tx gas cap (`TX_MAX_TOTAL_GAS_LIMIT`):**
   - Exact constant (`4,294,967,295 = 2^32 - 1`), strict `>` vs `>=` boundary, unsigned 64-bit handling (including `tx.gas >= 2^63`), fork gating (Osaka `2^24` vs Amsterdam `2^32 - 1`), and coverage across all transaction types and validation/txpool layers.
2. **System-call gas budget & reservoir split (`SYSTEM_CALL_GAS_LIMIT`):**
   - Normative rule (`eip-8037.md:290-300`): *"The gas limit of system contracts ... is updated from `30M` to `SYSTEM_CALL_GAS_LIMIT = 30_000_000 + STATE_BYTES_PER_STORAGE_SET × CPSB × SYSTEM_MAX_SSTORES_PER_CALL` ... The additional `STATE_BYTES_PER_STORAGE_SET × CPSB × SYSTEM_MAX_SSTORES_PER_CALL` is placed in `state_gas_reservoir` while the rest of the system call's gas is placed in `gas_left`."*
   - Does any client give `30M` with `reservoir = 0`, or lump `31,566,720` into `gas_left` (as legacy `revm` did), or leak the Amsterdam reservoir into pre-Amsterdam forks, or miss any of EIP-4788, EIP-2935, EIP-7002, EIP-7251, or EIP-8282?

## Hypotheses

- **H1 (`TX_MAX_TOTAL_GAS_LIMIT` omission or boundary mismatch):** At least one client omits `tx.gas <= 2^32 - 1` on Amsterdam (mirroring legacy `revm`), uses `>=` instead of `>`, or mishandles signed 64-bit `tx.gas >= 2^63`.
- **H2 (System-call budget not split into reservoir):** At least one client initializes Amsterdam system calls with `(30M, 0)` (risking OOG on state-gas growth) or `(31,566,720, 0)` (observable via `GAS` opcode and spilling execution headroom into regular gas, mirroring legacy `revm`).
- **H3 (Incomplete system-contract coverage or pre-fork bleed):** At least one client applies the `(30M, 1,566,720)` split to only a subset of system contracts (e.g., missing EIP-2935 or EIP-8282) or leaks the `1,566,720` bonus into pre-Amsterdam forks.
- **H4 (Block-gas accounting leakage):** At least one client counts system-call execution or state-gas reservoir usage toward `header.gas_used` or `block_state_gas_used`.

## Findings

### geth

**Spec-aligned on both surfaces.**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/go-ethereum/params/protocol_params.go:31-32` defines `MaxTxGas uint64 = 1 << 24` and `MaxTxTotalGas uint64 = 1<<32 - 1`. Enforcement is centralized in `CheckGasLimitCap` (`vendor/go-ethereum/core/state_transition.go:705-713`):
  ```go
  func CheckGasLimitCap(gasLimit uint64, rules params.Rules) error {
      if rules.IsAmsterdam && gasLimit > params.MaxTxTotalGas {
          return fmt.Errorf("%w (cap: %d, tx: %d)", ErrGasLimitTooHigh, params.MaxTxTotalGas, gasLimit)
      }
      if !rules.IsAmsterdam && rules.IsOsaka && gasLimit > params.MaxTxGas {
          return fmt.Errorf("%w (cap: %d, tx: %d)", ErrGasLimitTooHigh, params.MaxTxGas, gasLimit)
      }
      return nil
  }
  ```
  Unsigned `uint64`, strict `>`, called for all transaction types in `stateTransition.preCheck` (`core/state_transition.go:595`) and `txpool/validation.go:93`.
- **Surface 2 (System-call reservoir split):** `vendor/go-ethereum/params/protocol_params.go:226,228-229` pins `StorageCreationSize = 64`, `CostPerStateByte = 1530`, `SystemMaxSStoresPerCall = 16` (`core/evm.go:83` loads `CostPerStateByte` into `BlockContext`). `systemCallGasBudget` (`vendor/go-ethereum/core/state_processor.go:383-395`) builds the two-dimensional `vm.GasBudget`:
  ```go
  func systemCallGasBudget(evm *vm.EVM) (gasLimit uint64, gasBudget vm.GasBudget) {
      if !evm.GetRules().IsAmsterdam {
          gasLimit = 30_000_000
          gasBudget = vm.NewGasBudget(gasLimit, 0)
      } else {
          stateBudget := params.SystemMaxSStoresPerCall * evm.Context.CostPerStateByte * params.StorageCreationSize
          gasLimit = 30_000_000
          gasBudget = vm.NewGasBudget(gasLimit, stateBudget)
      }
      return gasLimit, gasBudget
  }
  ```
  `ExecutionGas = 30_000_000`, `StateGas = 1_566_720` on Amsterdam (`0` pre-Amsterdam). Invoked uniformly across EIP-4788 (`state_processor.go:406`), EIP-2935 (`:442`), and `processRequestsSystemCall` (`:516`) serving EIP-7002 (`:472`), EIP-7251 (`:478`), and EIP-8282 builder deposit/exit (`:484,:490`), on both sequential (`:119,:141`) and parallel (`core/state_processor_parallel.go:229,:313`) paths. No `GasPool` is passed, so block gas counters are untouched.

### besu

**Spec-aligned on both surfaces.**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AmsterdamTargetingGasLimitCalculator.java:33,51,55-57` defines `EIP_8037_TRANSACTION_TOTAL_GAS_LIMIT_CAP = 4_294_967_295L`, passes it as `transactionGasLimitCap()` (wired at `MainnetProtocolSpecs.java:1170`), and keeps `transactionIntrinsicGasLimitCap()` at `16_777_216L`. `MainnetTransactionValidator.java:113-123` enforces the total cap with explicit unsigned 64-bit comparison (preventing negative-`long` bypasses for `tx.gas >= 2^63`):
  ```java
  final long txGasLimitCap = gasLimitCalculator.transactionGasLimitCap();
  if (!transactionValidationParams.isAllowExceedingGasLimit()
      && txGasLimitCap != Long.MAX_VALUE
      && Long.compareUnsigned(transaction.getGasLimit(), txGasLimitCap) > 0) {
    return ValidationResult.invalid(
        TransactionInvalidReason.EXCEEDS_TRANSACTION_GAS_LIMIT, ...);
  }
  ```
- **Surface 2 (System-call reservoir split):** `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:55,62,234,255,316-320` defines `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` and `SYSTEM_MAX_SSTORES_PER_CALL = 16L`, constructing each system frame with `.initialGas(SYSTEM_CALL_GAS_LIMIT)` and `.initialStateGasReservoir(systemCallStateGasReservoir())`:
  ```java
  private long systemCallStateGasReservoir() {
    final StateGasCostCalculator stateGasCalc =
        mainnetTransactionProcessor.getGasCalculator().stateGasCostCalculator();
    return stateGasCalc.storageSetStateGas() * SYSTEM_MAX_SSTORES_PER_CALL;
  }
  ```
  On Amsterdam, `Eip8037StateGasCostCalculator.java:26,54,86-88` computes `64 * 1530L = 97_920L`, yielding reservoir `1_566_720L`; pre-Amsterdam `StateGasCostCalculator.NONE.storageSetStateGas()` returns `0L`. Used uniformly by EIP-4788 (`CancunPreExecutionProcessor.java:47`), EIP-2935 (`PraguePreExecutionProcessor.java:59`), and EIP-7002/7251/8282 (`MainnetRequestsProcessor.java:31-66` via `SystemCallRequestProcessor.java:54`).

### erigon

**Spec-aligned on both surfaces.**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/erigon/execution/protocol/params/protocol.go:33,35` defines `MaxTxnGasLimit uint64 = 16_777_216` and `MaxTxnTotalGasLimit uint64 = 4_294_967_295`. `vendor/erigon/execution/protocol/mdgas/md_gas.go:154-159` switches caps on `isAmsterdam`:
  ```go
  func ExceedsDeclaredGasCap(gasLimit uint64, isAmsterdam bool) bool {
      if isAmsterdam {
          return gasLimit > params.MaxTxnTotalGasLimit
      }
      return gasLimit > params.MaxTxnGasLimit
  }
  ```
  Called in `TxnExecutor` pre-check (`execution/protocol/txn_executor.go:361`: `if st.msg.CheckGas() && rules.IsOsaka && mdgas.ExceedsDeclaredGasCap(gas, rules.IsAmsterdam)`) and txpool (`txnprovider/txpool/pool.go:1455`). Unsigned `uint64`, strict `>`. (Minor defensive note: the outer `rules.IsOsaka` guard is always true on canonical Amsterdam chains where `Osaka <= Amsterdam`.)
- **Surface 2 (System-call reservoir split):** `vendor/erigon/execution/protocol/params/protocol.go:227,229-230,236` precomputes `StateGasSystemMaxSstores = StateBytesPerStorageSet * CostPerStateByte * SystemMaxSstoresPerCall` (`64 * 1530 * 16 = 1_566_720`). `sysCallContract` (`execution/protocol/block_exec.go:52,278,298-306`) sets `SysCallGasLimit = uint64(30_000_000)` and forks the reservoir on `IsAmsterdam`:
  ```go
  mdGas := mdgas.MdGas{Execution: msg.Gas(), State: 0}
  if evm.ChainRules().IsAmsterdam {
      mdGas.State = params.StateGasSystemMaxSstores
  }
  ```
  All six system calls — EIP-4788 (`rules/merge/merge.go:474`), EIP-2935 (`:483`), EIP-7002 (`:237`), EIP-7251 (`:244`), and EIP-8282 builder deposit/exit (`:254,:263`) — as well as parallel execution (`execution/stagedsync/exec3_parallel.go:3471`) route through `SysCallContract*` -> `sysCallContract` with no block gas pool.

### evm2

**Spec-aligned on both surfaces (resolving both legacy `vendor/revm` divergences).**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/evm2/crates/evm2/src/constants.rs:27` defines `pub const MAX_TX_TOTAL_GAS_LIMIT_AMSTERDAM: u64 = (1 << 32) - 1;`. `Version::tx_gas_caps` (`crates/evm2/src/version/mod.rs:102-108,173`) returns `(self.tx_total_gas_cap, self.tx_gas_limit_cap)` when `EvmFeatures::EIP8037` is enabled and `(self.tx_gas_limit_cap, u64::MAX)` otherwise. `validate_tx_gas_limit_cap` (`crates/evm2/src/ethereum/mod.rs:336-342`) checks `if tx_gas_limit > cap` (unsigned `u64`, strict `>`) and is invoked by all five transaction handlers (`legacy.rs:41`, `eip2930.rs:42`, `eip1559.rs:47`, `eip4844.rs:55`, `eip7702.rs:56`). `reth` forwards `version.tx_gas_caps().0` into txpool validation (`vendor/reth/crates/ethereum/evm/src/lib.rs:160-171`, `crates/transaction-pool/src/validate/eth.rs:643-647`).
- **Surface 2 (System-call reservoir split):** `vendor/evm2/crates/evm2/src/evm/system.rs:32,38,164-171` defines `SYSTEM_CALL_GAS_LIMIT = 30_000_000`, `SYSTEM_MAX_SSTORES_PER_CALL = 16`, and initializes the `GasTracker` with `(30_000_000, reservoir)`:
  ```rust
  let reservoir = if self.feature(EvmFeatures::EIP8037) {
      self.version().gas_params.get(GasId::SstoreSetState) * SYSTEM_MAX_SSTORES_PER_CALL
  } else {
      0
  };
  let gas_limit = gas_limit.min(u64::MAX - reservoir);
  let mut tx_gas = GasTracker::new_with_execution_gas_and_reservoir(gas_limit, reservoir);
  ```
  `version/mod.rs:452,861` sets `AMSTERDAM_CPSB = 1530` and `SstoreSetState = 64 * AMSTERDAM_CPSB` (`97,920`), giving `reservoir = 1,566,720` on Amsterdam and `0` pre-Amsterdam. `block/ethereum/execution.rs:285,297,393,406,420,433,458` routes all six system calls (EIP-4788, EIP-2935, EIP-7002, EIP-7251, EIP-8282 deposit/exit) through `evm.system_call(SystemTx::new(...))`, outside block gas accounting.
- **Historical comparison — retired legacy `vendor/revm` (`61eb0f23`):** Two confirmed divergences existed in legacy `revm` (no longer used by `reth`):
  1. `vendor/revm/crates/handler/src/validation.rs:150-160` gates the tx gas cap behind `if !context.cfg().is_amsterdam_eip8037_enabled()`, omitting `TX_MAX_TOTAL_GAS_LIMIT` completely on Amsterdam.
  2. `vendor/revm/crates/handler/src/system_call.rs:46-47,79` sets `TxEnv.gas_limit = 30_000_000 + 64 * 1530 * 16 = 31_566_720` unconditionally (even pre-Amsterdam), and `handler.rs:131-132` invokes `tx_gas` with `InitialAndFloorGas::new(0, 0)`. Inside `vendor/revm/crates/context/interface/src/cfg/gas.rs:569-577`, `self.initial_total_gas() == 0` overrides `tx_gas_limit_cap = u64::MAX`, setting `regular_gas_limit = 31_566_720` and `reservoir = 0` — placing the entire `1,566,720` extra budget into `gas_left` instead of `state_gas_reservoir` across all forks.

### ethrex

**Spec-aligned on both surfaces.**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/ethrex/crates/common/constants.rs:104` defines `pub const TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM: u64 = u32::MAX as u64;` (`4,294,967,295`). `DefaultHook::prepare_execution` (`crates/vm/levm/src/hooks/default_hook.rs:75-88`) enforces it for all transaction types:
  ```rust
  let total_gas_cap = if vm.env.config.fork >= Fork::Amsterdam {
      TX_MAX_TOTAL_GAS_LIMIT_AMSTERDAM
  } else {
      POST_OSAKA_GAS_LIMIT_CAP
  };
  if !vm.env.disable_gas_allowance_check
      && vm.env.config.fork >= Fork::Osaka
      && vm.tx.gas_limit() > total_gas_cap
  {
      return Err(VMError::from(TxValidationError::TxMaxGasLimitExceeded { ... }));
  }
  ```
  Unsigned `u64`, strict `>`, mirrored identically in mempool admission (`crates/blockchain/blockchain.rs:9478-9489`). Although `CallFrame::new` casts `gas_limit as i64` earlier during `VM::new` (`levm/src/call_frame.rs:1200`), `prepare_execution` compares `u64` fields (`vm.current_call_frame.gas_limit` and `vm.tx.gas_limit()`) and rejects `tx.gas > 2^32 - 1` before execution ever reads `gas_remaining`.
- **Surface 2 (System-call reservoir split):** `crates/vm/levm/src/constants.rs:21,28` sets `SYS_CALL_GAS_LIMIT = 30_000_000` and `SYSTEM_MAX_SSTORES_PER_CALL = 16`; `gas_cost.rs:189,195-197` pins `STATE_BYTES_PER_STORAGE_SET = 64` and `cost_per_state_byte(_) = 1530` (`vm.rs:1988-1995` computes `state_gas_storage_set = 97,920` on `fork >= Fork::Amsterdam`). `generic_system_contract_levm` (`crates/vm/backends/levm/mod.rs:19566,19580`) sets `gas_limit: SYS_CALL_GAS_LIMIT` and `is_system_call: true`; `default_hook.rs:39-55` zeroes intrinsic gas and calls `add_intrinsic_gas` (`crates/vm/levm/src/utils.rs:1138-1154`):
  ```rust
  if self.env.config.fork >= Fork::Amsterdam {
      if self.env.is_system_call {
          let sys_reservoir = self.state_gas_storage_set.saturating_mul(SYSTEM_MAX_SSTORES_PER_CALL);
          self.state_gas_reservoir = sys_reservoir;
          self.state_gas_reservoir_initial = sys_reservoir;
      } ...
  ```
  Leaving `gas_remaining = 30_000_000` and setting `state_gas_reservoir = 1_566_720` on Amsterdam (`0` pre-Amsterdam). All six system calls (EIP-4788 `:19274`, EIP-2935 `:19298`, EIP-7002 `:19359`, EIP-7251 `:19390`, EIP-8282 deposit `:19421` & exit `:19452`) route through `generic_system_contract_levm`, excluded from block gas accounting.

### nethermind

**Spec-aligned on both surfaces.**

- **Surface 1 (`TX_MAX_TOTAL_GAS_LIMIT`):** `vendor/nethermind/src/Nethermind/Nethermind.Core/Eip8037Constants.cs:17` defines `public const ulong TxMaxTotalGasLimit = 4_294_967_295;` (`Transaction.GasLimit` is `ulong`, `Transaction.cs:66`). Enforced in both EVM execution (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:1082`: `if (spec.IsEip8037Enabled && !SkipSenderChecks && !opts.HasFlag(ExecutionOptions.SkipTxGasCaps) && tx.GasLimit > Eip8037Constants.TxMaxTotalGasLimit)`) and stateless/txpool validation (`GasLimitCapTxValidator`, `Nethermind.Consensus/Validators/TxValidator.cs:595-598` using `IReleaseSpecExtensions.GetTxGasLimitCap()`, `IReleaseSpecExtensions.cs:90-93`), across all five Amsterdam transaction types (`TxValidator.cs:34,47,59,71,84`). Unsigned `ulong`, strict `>`.
- **Surface 2 (System-call reservoir split):** `Eip8037Constants.cs:19-22` defines `SystemCallBaseGasLimit = 30_000_000`, `SystemMaxSstoresPerCall = 16`, `SystemCallStateReservoir = 64 * 1530 * 16 = 1_566_720` (`GasCostOf.cs:77-78`), and `SystemCallGasLimit = 31_566_720`. For `tx is SystemCall`, `SystemTransactionProcessor.cs:98-121` calls `EthereumGasPolicy.CreateSystemTransactionIntrinsicGas` (`Value = 0, StateReservoir = 1_566_720`) and `TryCreateSystemTransactionAvailableGas` (`Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:78-94`):
  ```csharp
  if (spec.IsEip8037Enabled)
  {
      long reservoir = Math.Min((long)gasLimit, intrinsicGas.StateReservoir);
      available = new EthereumGasPolicy
      {
          Value = gasLimit - (ulong)reservoir, // 31_566_720 - 1_566_720 = 30_000_000
          StateReservoir = reservoir,          // 1_566_720
          StateGasUsed = intrinsicGas.StateGasUsed, // 0
          StateGasSpill = 0,
      };
      return true;
  }
  return TryCreateAvailableFromIntrinsic(gasLimit, in intrinsicGas, spec, out available);
  ```
  On Amsterdam (`25_Amsterdam.cs:20,24`), all six system calls construct `new SystemCall { GasLimit = Eip8037Constants.SystemCallGasLimit }` — EIP-4788 (`BeaconBlockRootHandler.cs:73`), EIP-2935 (`BlockAccessListManager.SystemContracts.cs:47-54`, active whenever BAL is enabled on non-genesis Amsterdam blocks), and EIP-7002/7251/8282 (`ExecutionRequestsProcessor.cs:28,48-86`) — yielding `Value = 30_000_000` and `StateReservoir = 1_566_720`. Pre-Amsterdam (`spec.IsEip8037Enabled == false`), `TryCreateAvailableFromIntrinsic` (`EthereumGasPolicy.cs:846-870`) subtracts `intrinsicTotal = 1_566_720` from `31_566_720`, cleanly yielding `Value = 30_000_000` and `StateReservoir = 0`. `SystemTransactionProcessor.cs:66` sets `SkipValidation`, preventing `UpdateHeaderGasUsedAndPayFees` (`TransactionProcessor.cs:766`) from mutating block gas counters.

## Cross-reference table

| Client | H1: `TX_MAX_TOTAL_GAS_LIMIT` (`2^32 - 1`, `>`, unsigned, Amsterdam) | H2: System-call split (`30M` `gas_left` + `1,566,720` reservoir) | H3: All 6 syscalls covered & pre-Amsterdam `reservoir = 0` | H4: Excluded from block gas accounting |
|---|---|---|---|---|
| **geth** | Pass (`MaxTxTotalGas = 1<<32 - 1`, `uint64 >`, `state_transition.go:706`) | Pass (`NewGasBudget(30M, 1_566_720)`, `state_processor.go:390-392`) | Pass (4788, 2935, 7002, 7251, 8282; `0` pre-Amsterdam) | Pass (no `GasPool`) |
| **besu** | Pass (`4_294_967_295L`, `Long.compareUnsigned > 0`, `MainnetTransactionValidator.java:119`) | Pass (`initialGas(30M)`, `initialStateGasReservoir(1_566_720)`, `SystemCallProcessor.java:234,255`) | Pass (all 6 via `SystemCallProcessor`; `NONE = 0` pre-Amsterdam) | Pass (isolated frame) |
| **erigon** | Pass (`MaxTxnTotalGasLimit = 4_294_967_295`, `uint64 >`, `md_gas.go:156`) | Pass (`MdGas{Execution: 30M, State: 1_566_720}`, `block_exec.go:298-306`) | Pass (all 6 via `sysCallContract`; `0` pre-Amsterdam) | Pass (no `GasPool`) |
| **evm2 / reth** | Pass (`(1 << 32) - 1`, `u64 >`, `ethereum/mod.rs:338` & reth txpool) | Pass (`new_with_execution_gas_and_reservoir(30M, 1_566_720)`, `evm/system.rs:164-171`) | Pass (all 6 via `Evm::system_call`; `0` pre-Amsterdam) | Pass (outside block gas) |
| **ethrex** | Pass (`u32::MAX as u64`, `u64 >`, `default_hook.rs:75-88` & mempool) | Pass (`gas_remaining = 30M`, `state_gas_reservoir = 1_566_720`, `utils.rs:1138-1154`) | Pass (all 6 via `generic_system_contract_levm`; `0` pre-Amsterdam) | Pass (`is_system_call`) |
| **nethermind** | Pass (`4_294_967_295`, `ulong >`, `TransactionProcessor.cs:1082` & `TxValidator.cs:596`) | Pass (`Value = 30M`, `StateReservoir = 1_566_720`, `EthereumGasPolicy.cs:80-91`) | Pass (all 6 via `SystemCall`; pre-Amsterdam `Value = 30M, Reservoir = 0`) | Pass (`SkipValidation`) |
| *legacy `revm` (`61eb0f23`, retired)* | **Fail** — cap skipped when EIP-8037 enabled (`validation.rs:150-160`) | **Fail** — `regular = 31_566_720`, `reservoir = 0` (`system_call.rs:46-47`, `cfg/gas.rs:569-577`) | **Fail** — leaks `31_566_720` into pre-Amsterdam forks | Pass |

## Empirical tests

### Verification probe (live execution on `go-ethereum`)

Probe script: [check_eip8037_cap_and_syscall_reservoir.go](probe/check_eip8037_cap_and_syscall_reservoir.go).

**Execution scope:** Executed live against `vendor/go-ethereum` (`go version go1.26.10`); the other five production clients (`besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) and retired `vendor/revm` were verified by direct source inspection. Full 6-client runtime differential fuzzing is deferred (`status: source-code-reviewed`).

Command and exact output:

```text
$ cd vendor/go-ethereum && go run ../../items/192/probe/check_eip8037_cap_and_syscall_reservoir.go
=== Item #192 Probe: EIP-8037 TX_MAX_TOTAL_GAS_LIMIT & System-Call Reservoir (geth) ===

[A] CheckGasLimitCap boundary matrix (Prague / Osaka / Amsterdam)
  PASS  params.MaxTxGas == 2^24 (got 16777216)
  PASS  params.MaxTxTotalGas == 2^32-1 (got 4294967295)
  PASS  EIP-8037 system state-gas constants (16*64*1530 = 1566720)
  PASS  Prague gas=2^32 (uncapped) (err=<nil>)
  PASS  Osaka gas=2^24 (at EIP-7825 cap) (err=<nil>)
  PASS  Osaka gas=2^24+1 (above EIP-7825 cap) (err=transaction gas limit too high (cap: 16777216, tx: 16777217))
  PASS  Osaka gas=2^32-1 (above EIP-7825 cap) (err=transaction gas limit too high (cap: 16777216, tx: 4294967295))
  PASS  Amsterdam gas=2^24 (at execution cap) (err=<nil>)
  PASS  Amsterdam gas=2^24+1 (reservoir allowed) (err=<nil>)
  PASS  Amsterdam gas=2^32-1 (at EIP-8037 total cap) (err=<nil>)
  PASS  Amsterdam gas=2^32 (1 above EIP-8037 total cap) (err=transaction gas limit too high (cap: 4294967295, tx: 4294967296))
  PASS  Amsterdam gas=2^63 (unsigned MSB boundary) (err=transaction gas limit too high (cap: 4294967295, tx: 9223372036854775808))
  PASS  Amsterdam gas=2^64-1 (MaxUint64) (err=transaction gas limit too high (cap: 4294967295, tx: 18446744073709551615))

[B] Live core.ApplyMessage under Amsterdam (block GasLimit = 5,000,000,000)
  PASS  ApplyMessage tx.gas=2^32-1 accepted & succeeds (err=<nil> usedGas=15000 entryExec=16762216 entryState=4278190079)
  PASS  ApplyMessage tx.gas=2^32-1 reservoir split exact (exec=16762216 (2^24 - 15000), reservoir=4278190079 (2^32-1 - 2^24))
  PASS  ApplyMessage tx.gas=2^32 rejected with ErrGasLimitTooHigh (err=transaction gas limit too high (cap: 4294967295, tx: 4294967296))

[C] System-call gas budget & reservoir inspection (Osaka vs Amsterdam)
  PASS  Osaka EIP-4788 entry budget (exec=30000000 state=0)
  PASS  Osaka EIP-2935 entry budget (exec=30000000 state=0)
  PASS  Osaka EIP-7002 entry budget (err=<nil> exec=30000000 state=0)
  PASS  Osaka EIP-7251 entry budget (err=<nil> exec=30000000 state=0)
  PASS  Amsterdam EIP-4788 entry budget (exec=30000000 state=1566720)
  PASS  Amsterdam EIP-2935 entry budget (exec=30000000 state=1566720)
  PASS  Amsterdam EIP-7002 entry budget (err=<nil> exec=30000000 state=1566720)
  PASS  Amsterdam EIP-7251 entry budget (err=<nil> exec=30000000 state=1566720)
  PASS  Amsterdam EIP-8282 builder deposit entry budget (err=<nil> exec=30000000 state=1566720)
  PASS  Amsterdam EIP-8282 builder exit entry budget (err=<nil> exec=30000000 state=1566720)

[D] Live EVM GAS opcode & 16-vs-17 SSTORE reservoir-boundary probe (Amsterdam)
  PASS  17-SSTORE system-call probe succeeded (err=<nil> reqLen=161)
  PASS  GAS opcode at entry observes 30,000,000 - 2 (NOT legacy revm 31,566,718) (GAS=29999998 (entryExec=30000000, entryState=1566720))
  PASS  16th new SSTORE draws state gas from reservoir with 0 spill into gas_left (gas_left delta for slot #16 = 12117 (want 12117))
  PASS  17th new SSTORE spills exactly 97,920 (64 * 1530) into gas_left (delta17=110037, delta16=12117, spill=97920 (want 97920))
  PASS  Exit state-gas reservoir fully exhausted (0 remaining) (exitExec=29696217 exitState=0)

SUMMARY: 31/31 checks passed
```

### Differential fuzzing vectors

#### F1 — `TX_MAX_TOTAL_GAS_LIMIT` exact upper boundary (`2^32 - 1` vs `2^32`)

- **Pre-state:** Amsterdam fork active (`block.gas_limit = 5_000_000_000`, `base_fee = 1`). Sender `0xaaaa...aaaa` funded with `10^21 wei`, nonce `0`; target `0xbbbb...bbbb` holds bytecode `0x00` (`STOP`).
- **Trigger:** Two EIP-1559 transactions (`max_fee_per_gas = 1`, `max_priority_fee_per_gas = 0`, `value = 0`, `data = 0x`):
  - `T1a`: `gas_limit = 4_294_967_295` (`0xffffffff`).
  - `T1b`: `gas_limit = 4_294_967_296` (`0x100000000`).
- **Per-client expected outcome:**
  - All 6 production clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`): accept `T1a` (`used_gas = 15_000`, initial `gas_left = 16_762_216`, `reservoir = 4_278_190_079`, unspent reservoir returned at settlement) and reject a block containing `T1b` as invalid (`TxGasLimitGreaterThanCap` / `ErrGasLimitTooHigh`).
  - Legacy `revm` (`61eb0f23`): erroneously accepts `T1b` (no total gas cap check).
- **Divergence claim:** None across the 6 production clients; validates parity on `state_root` and block validity against legacy `revm` regression.

#### F2 — Unsigned 64-bit `tx.gas = 2^63` rejection under Amsterdam

- **Pre-state:** Same as F1 (`block.gas_limit = 2^63 - 1` or `2^63`, `base_fee = 0`, sender balance `0`, `max_fee_per_gas = 0`).
- **Trigger:** EIP-1559 transaction with `gas_limit = 9_223_372_036_854_775_808` (`0x8000000000000000`).
- **Per-client expected outcome:** All 6 production clients reject the transaction prior to execution (specifically verifying Java signed-`long` handling via `Long.compareUnsigned` in `besu` and `i64` cast ordering in `ethrex`).
- **Divergence claim:** None expected; closes signed-width comparison risks.

#### F3 — System-call `GAS` opcode observation and 16-vs-17 new-slot `SSTORE` spill boundary

- **Pre-state:** Amsterdam block (`block_number = 1`) with probe bytecode `5a600052 [6001 60{01..0f} 55] 5a602052 6001601055 5a604052 5a606052 6001601155 5a608052 60a06000f3` deployed at `WITHDRAWAL_REQUEST_ADDRESS` (`0x00000961Ef480Eb55e80D19ad83579A64c007002`) — or equivalently at any of the other 5 system contract addresses (EIP-4788, EIP-2935, EIP-7251, EIP-8282 builder deposit/exit). All storage slots start at `0`.
- **Trigger:** End-of-block EIP-7002 system call (`caller = 0xfffffffffffffffffffffffffffffffffffffffe`, `data = 0x`).
- **Per-client expected outcome:**
  - All 6 production clients: entry `GAS` returns `29,999,998` (`30,000,000 - 2`); 16th `SSTORE` deducts `12,117` from `gas_left` (zero state-gas spill) and drains reservoir from `97,920` to `0`; 17th `SSTORE` deducts `110,037` from `gas_left` (`12,117 + 97,920` spill); `requests_hash` commits to identical 160-byte return payload prefixed with `0x01`; `header.gas_used == 0`.
  - Legacy `revm` (`61eb0f23`): entry `GAS` returns `31,566,718` (`31,566,720 - 2`), and *every* new `SSTORE` (slots 1..17) spills `97,920` directly from `gas_left`, producing a different return payload and `requests_hash`.
- **Divergence claim:** None across the 6 production clients; directly separates `(30M, 1_566_720)` from `(30M, 0)` and `(31_566_720, 0)` in `requests_hash` (or `state_root` if stored in slot `0`).

#### F4 — Pre-Amsterdam (Osaka) system-call isolation (no reservoir bleed)

- **Pre-state:** Osaka (pre-Amsterdam) block with bytecode `5a5f5500` (`GAS; PUSH0; SSTORE; STOP`) deployed at `WITHDRAWAL_REQUEST_ADDRESS` (`0x00000961Ef480Eb55e80D19ad83579A64c007002`).
- **Trigger:** Post-block EIP-7002 system call (`caller = 0xfffffffffffffffffffffffffffffffffffffffe`, `data = 0x`).
- **Per-client expected outcome:**
  - All 6 production clients: slot `0` stores `29,999,998` (`30,000,000 - 2`), confirming zero pre-fork bleed of `1,566,720` into Osaka (and Nethermind's pre-Amsterdam EIP-4788 likewise uses `LegacyGasLimit = 30_000_000`, never `31_566_720`).
  - Legacy `revm` (`61eb0f23`): stores `31,566,718`, mutating `state_root` on Osaka/Prague/Cancun.
- **Divergence claim:** None across the 6 production clients.

## Conclusion

Source-code review across all six production Ethereum execution clients at the 2026-12-13 pins confirms full cross-client alignment with EIP-8037 on both audited surfaces (`impact: none`):

1. All six clients enforce `tx.gas <= 4,294,967,295` (`2^32 - 1`) on Amsterdam using unsigned 64-bit strict-`>` comparison across all transaction types and txpool admission.
2. All six clients initialize Amsterdam system calls (EIP-4788, EIP-2935, EIP-7002, EIP-7251, EIP-8282 builder deposit & exit) with `gas_left = 30,000,000` and `state_gas_reservoir = 1,566,720` (`16 × 64 × 1,530`), keep pre-Amsterdam system calls at `(30,000,000, 0)`, and isolate system-call gas from block-level gas accounting.
3. Live verification against `vendor/go-ethereum` confirmed all 31 boundary, `ApplyMessage`, `OnEnterV2`, `GAS`-opcode, and 16-vs-17 `SSTORE` spill checks. Both divergences present in retired legacy `vendor/revm` (`61eb0f23`) are eliminated in `reth` following its migration to `alloy-rs/evm2`.

Next step to advance from `source-code-reviewed` to `fuzzed`: execute vectors `F1`–`F4` differentially across all six compiled Amsterdam client binaries.
