---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [59, 62, 105, 107, 108, 134, 170, 172, 190, 194]
eips: [EIP-170, EIP-3860, EIP-7685, EIP-7928, EIP-7954, EIP-7997, EIP-8037, EIP-8282]
splits: [reth]
# main_md_summary: Reth/evm2 omits the EIP-8282 empty-code pre-check on 0x03/0x04 builder request system calls (treating codeless targets as no-ops, synthetic-state 1-vs-5 split); all six clients match canonical EIP-8282 addresses/ordering/BAL N+1, omit any EIP-7997 irregular fork-boundary deployment, and enforce EIP-7954 64 KiB / 128 KiB code and initcode limits identically.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 208: EIP-8282 builder execution requests, EIP-7997 removal, and EIP-7954 64 KiB / 128 KiB code size limits at Amsterdam

## Summary

Cross-client audit of three Amsterdam (Glamsterdam EL) specification surfaces across all six execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) at the 2026-12-13 release pins:

1. **EIP-8282 builder execution requests (`0x03` deposit, `0x04` exit) — 5-of-6 vs 1-of-6 split on missing-code validation (`splits: [reth]`, `impact: synthetic-state`)**: All six clients agree on the canonical predeploy addresses (`0x0000bFF46984e3725691FA540a8C7589300D8282` for `0x03`, `0x000064D678505ad48F8cCb093BC65613800E8282` for `0x04`), canonical predeploy bytecode/code hashes, Amsterdam fork gating (Hoodi `amsterdamTime = 1797361944`), ascending request-type ordering (`0x00 -> 0x01 -> 0x02 -> 0x03 -> 0x04`), empty-output omission (`len <= 1`), EIP-7928 BAL index `N + 1` recording with `SYSTEM_ADDRESS` excluded, and genesis `requestsHash = EmptyRequestsHash`. However, `eip-8282.md:61` mandates: *"If there is no code at either address once the EIP is active, every block from activation onward MUST be invalid."* Five clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) explicitly enforce `codeSize == 0` rejection before invoking the `0x03`/`0x04` system calls. **Only `reth`/`evm2`** omits this check in production execution (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:419-480`, `evm/system.rs:6-7,374-389`), silently treating codeless system-contract targets as empty successful no-ops. The omission is patched only inside `evm2`'s EEST harness (`crates/eest/src/blockchaintest/execute.rs:680-706`) and corroborated by six explicit EIP-8282 `deploy_after_fork` failures in `vendor/reth/.github/scripts/hive/expected_failures.yaml:52-58,177-180`. On mainnet/Hoodi, both contracts are pre-deployed before Amsterdam activation, so this classifies as **`synthetic-state`** (crafted pre-state or late-deployment fork-boundary chain).
2. **EIP-7997 removal — 6-of-6 convergent**: Per `vendor/EIPs/EIPS/eip-7997.md:44`, *"Client software MUST NOT check for the existence of the contract at the fork boundary."* None of the six clients execute an irregular state transition deploying `0x4e59b44847b379578588920cA78FbF26c0B4956C` at Amsterdam activation or check for its presence during block processing. (`geth` retains the constant only for local `--dev` / simulated genesis; `ethrex` retains it only in devnet fixtures and L2 SDK tooling.)
3. **EIP-7954 64 KiB / 128 KiB code and initcode limits — 6-of-6 consensus convergent**: All six clients raise `MAX_CODE_SIZE` from `0x6000` (`24,576`) to `0x10000` (`65,536`) and `MAX_INITCODE_SIZE` from `0xC000` (`49,152`) to `0x20000` (`131,072`) strictly at Amsterdam across `CREATE`, `CREATE2`, and tx-to-nil creation, rejecting `65,537` and `131,073` before EIP-8037 code-deposit state-gas / target-access charges. All six reject invalid BALs carrying `> 65,536`-byte `code_changes` (`geth` and `ethrex` pre-execution; `besu`, `erigon`, `reth`/`evm2`, and `nethermind` on BAL/execution mismatch, with Nethermind bounding RLP decode at `1,000,000` bytes). No `u16` PC truncation or stale 24 KiB consensus cap exists in JUMPDEST caches, RLP block decoders, or `reth`'s `evm2` JIT (`--jit` overrides `evm2-jit-runtime`'s stale `24 KiB` fallback threshold with `0` = unlimited). All six default mempool policies remain capped at `128 KiB` (`131,072` B) encoded tx size (non-consensus gossip policy; maximal `131,072`-byte initcode txs require direct builder inclusion).

## Question

Do any of the six execution clients diverge at Amsterdam on:
1. **EIP-8282** (`vendor/EIPs/EIPS/eip-8282.md:39-42,61,101`): builder deposit (`0x03`, `0x0000bFF46984e3725691FA540a8C7589300D8282`) and builder exit (`0x04`, `0x000064D678505ad48F8cCb093BC65613800E8282`) addresses, fork gating, empty-code rejection (*"If there is no code at either address once the EIP is active, every block from activation onward MUST be invalid"*), ascending request ordering, empty-output omission, EIP-7928 BAL index `N + 1` recording, or genesis/Engine API `requestsHash`?
2. **EIP-7997 removal** (`vendor/EIPs/EIPS/eip-7997.md:36,44`): ensuring no client runs an Amsterdam fork-boundary irregular state transition deploying `0x4e59b44847b379578588920cA78FbF26c0B4956C` (*"Client software MUST NOT check for the existence of the contract at the fork boundary"*)?
3. **EIP-7954** (`vendor/EIPs/EIPS/eip-7954.md:25-26`): raising `MAX_CODE_SIZE` to `0x10000` (`65,536` B) and `MAX_INITCODE_SIZE` to `0x20000` (`131,072` B) across `CREATE`, `CREATE2`, tx-to-nil creation, BAL `code_changes` validation, JUMPDEST caches, RLP block decoding, and `evm2` JIT limits?

## Hypotheses

- **H1 (EIP-8282 address / fork-gate / ordering / BAL `N+1` drift)**: A client carrying stale devnet-6 builder predeploy addresses, wrong fork activation (e.g., Prague instead of Amsterdam), wrong `0x03`/`0x04` order or empty-request hashing, or missing BAL index `N + 1` inclusion would fork every Amsterdam block.
- **H2 (EIP-8282 missing-code validation)**: A client omitting the normative `eip-8282.md:61` empty-code check on `0x03`/`0x04` will treat codeless system contracts as successful no-ops instead of invalidating the block.
- **H3 (EIP-7997 stale irregular transition)**: Any client still executing an Amsterdam fork-boundary state transition deploying `0x4e59b44847b379578588920cA78FbF26c0B4956C` would fork the Amsterdam activation block's `stateRoot` and `blockAccessListHash`.
- **H4 (EIP-7954 boundary / BAL / cache / JIT truncation)**: An off-by-one (`>=` vs `>`) at `65,536`/`131,072`, a stale `24,576`/`49,152` cap in `CREATE`/`CREATE2`/tx-to-nil, BAL `code_changes` decoding, RLP block decoding, JUMPDEST caches, `u16` PC arithmetic (`pc >= 65,536` inside `131,072`-byte initcode), or `evm2` JIT bytecode limits could cause a consensus split.

## Findings

### geth

- **EIP-8282 (`params/protocol_params.go`, `core/state_processor.go`, `core/state_processor_parallel.go`, `core/genesis.go`, `eth/catalyst/api.go`)**:
  - Canonical addresses and reference bytecodes live at `params/protocol_params.go:268-271` (`BuilderDepositAddress = 0x0000BFF46984E3725691FA540A8C7589300D8282`, `BuilderExitAddress = 0x000064D678505AD48F8CCB093BC65613800E8282`); Hoodi sets `amsterdamTime = 1797361944` (`params/chainspecs/hoodi.json:26`).
  - `PostExecution` (`core/state_processor.go:200-238`, shared by parallel execution at `core/state_processor_parallel.go:313`) processes `0x00` deposits, `0x01` withdrawals, and `0x02` consolidations under `rules.IsPrague`, then `0x03` builder deposits and `0x04` builder exits strictly under `if rules.IsAmsterdam` (`:230-238`).
  - `processRequestsSystemCall` (`core/state_processor.go:506-550`) enforces empty-code rejection, records into BAL at `blockAccessIndex = uint32(len(txs)+1)` (`:141,527,540-542`) with `SYSTEM_ADDRESS` excluded, and omits empty outputs (`if len(ret) == 0 { return nil }`, `:543-545`):
    ```go
    // vendor/go-ethereum/core/state_processor.go:506-509,540-545
    func processRequestsSystemCall(...) error {
        if evm.StateDB.GetCodeSize(addr) == 0 {
            return fmt.Errorf("empty system contract: no code at %v", addr)
        }
        ...
        if rules.IsAmsterdam { blockAccessList.Merge(bal) }
        if len(ret) == 0 { return nil } // skip empty output
    ```
  - Genesis sets `EmptyRequestsHash` when `IsPrague` (`core/genesis.go:546-548`); Engine API `validateRequests` (`eth/catalyst/api.go:1495-1508`) enforces `len >= 2` and strictly ascending type bytes.
- **EIP-7997**: `DeterministicFactoryAddress` (`params/protocol_params.go:283-284`) is referenced only in `SystemContractAllocs()` (`core/genesis.go:669-711`), invoked solely by `--dev` / simulated backends (`:746`, `ethclient/simulated/backend.go:86`) and tests — never in `PreExecution` (`core/state_processor.go:174-195`).
- **EIP-7954**: `MaxCodeSizeAmsterdam = 65536`, `MaxInitCodeSizeAmsterdam = 2 * MaxCodeSizeAmsterdam` (`params/protocol_params.go:165-166`). `CheckMaxInitCodeSize` / `CheckMaxCodeSize` (`core/vm/common.go:29-54`) use strict `>` checks across tx-to-nil (`core/state_transition.go:683`), `CREATE`/`CREATE2` (`core/vm/gas_table.go:336,359,556,581`), and code deposit (`core/vm/evm.go:666,684`, before EIP-8037 deposit charges). BAL pre-execution validation rejects `len(change.NewCode) > params.MaxCodeSizeAmsterdam` (`core/types/bal/bal_encoding.go:319-323`, called from `core/block_validator.go:129`). Sharded 64 MiB `shardedJumpDestCache` (`core/jumpdest.go:39-43,68-95`) and `uint64` PCs have no 16-bit or 24 KiB limit. Mempool policy caps wire tx at `128 KiB` (`core/txpool/legacypool/legacypool.go:56`); consensus RLP block decoding has no 128 KiB tx cap (bounded by `MaxBlockSize = 8_388_608`, `params/protocol_params.go:213`).

### besu

- **EIP-8282 (`RequestContractAddresses.java`, `MainnetRequestsProcessor.java`, `MainnetProtocolSpecs.java`, `SystemCallProcessor.java`)**:
  - Canonical defaults at `RequestContractAddresses.java:32-37` (`0x0000BFF46984E3725691FA540A8C7589300D8282`, `0x000064D678505AD48F8CCB093BC65613800E8282`); Hoodi `amsterdamTime = 1797361944` (`config/src/main/resources/hoodi.json:25`).
  - `MainnetProtocolSpecs.java:1193-1225` installs `amsterdamRequestsProcessors` (`MainnetRequestsProcessor.java:31-50`) at Amsterdam, storing processors in `ImmutableSortedMap` ordered by `RequestType` enum (`DEPOSIT=0x00, WITHDRAWAL=0x01, CONSOLIDATION=0x02, BUILDER_DEPOSIT=0x03, BUILDER_EXIT=0x04`, `RequestProcessorCoordinator.java:32,57-58`).
  - `SystemCallProcessor.java:88-94,159-163` throws `SystemCallNoCodeAtAddressException` when `maybeContract == null || maybeContract.getCode().isEmpty()`:
    ```java
    // vendor/besu/.../mainnet/systemcall/SystemCallProcessor.java:88-93,159-163
    final Account maybeContract = systemCallUpdater.get(callAddress);
    if (maybeContract == null || maybeContract.getCode().isEmpty()) {
      applyAccessLocationTracker(accessLocationTracker, context, systemCallUpdater);
      return Optional.empty();
    }
    // process(): .orElseThrow(() -> new SystemCallNoCodeAtAddressException(...));
    ```
  - `BodyValidation.requestsHash` (`BodyValidation.java:81-92`) skips `!request.getData().isEmpty()`. Post-execution runs with `AccessLocationTracker` at `numberOfTransactions + 1L` (`AbstractBlockProcessor.java:392-429`, `BlockAccessList.java:200-203`). Genesis sets `EmptyRequestsHash` (`GenesisState.java:229`). Engine API validates strict order and non-empty payloads (`EngineNewPayloadV4.java:95-104`, `MainnetRequestsValidator.java:45-71`).
- **EIP-7997**: Zero references to `7997` or `4e59b44847b379` in the codebase; no fork-boundary deployment.
- **EIP-7954**: `EvmSpecVersion.java:75-76,108,111` sets `MAX_CODE_SIZE_AMSTERDAM = 0x10000` and `MAX_INITCODE_SIZE_AMSTERDAM = 0x20000`. Enforced in `MainnetTransactionValidator.java:139` (tx-to-nil), `AbstractCreateOperation.java:92` (`getInputSize(frame) > evm.getMaxInitcodeSize()` before memory read/target access), and `MaxCodeSizeRule.java:49` (`contractCodeSize <= maxCodeSize` before deposit gas in `ContractCreationProcessor.java:186-202`). No pre-exec 64 KiB cap in `BlockAccessListDecoder.java:98-106`; invalid `> 65,536` BAL entries fail BAL hash/execution comparison. `JumpDestOnlyCodeCache` (`JumpDestOnlyCodeCache.java:35,47`, 32 MB default) and `int`/`long[]` `Code` have no 16-bit PC cap. Mempool cap is `128 KiB` (`TransactionPoolConfiguration.java:114`), not consensus.

### erigon

- **EIP-8282 (`execution/protocol/params/protocol.go`, `execution/protocol/misc/eip8282.go`, `execution/protocol/rules/merge/merge.go`, `execution/types/eip7685_requests.go`)**:
  - Canonical addresses at `params/protocol.go:296-303`, request types `0x03`/`0x04` and `KnownRequestTypes` at `types/eip7685_requests.go:29-38`, reference bytecodes at `misc/eip8282.go:34-43` (byte-identical to Geth), Hoodi `amsterdamTime = 1797361944` (`execution/chain/spec/chainspecs/hoodi.json:26`).
  - `merge.go:252-270` gates `DequeueBuilderDepositRequests` and `DequeueBuilderExitRequests` on `config.IsAmsterdam(header.Time)` after `0x00`/`0x01`/`0x02`. Both reject `codeSize == 0` (`misc/eip8282.go:46-54,67-75`):
    ```go
    // vendor/erigon/execution/protocol/misc/eip8282.go:47-53
    codeSize, err := state.GetCodeSize(builderDepositAddress)
    if err != nil { return nil, err }
    if codeSize == 0 {
        return nil, fmt.Errorf("[EIP-8282] Syscall failure: Empty Code at BuilderDepositAddress=%x", builderDepositAddress)
    }
    ```
  - Empty returns (`size == 0`) yield `nil` via `Memory.GetCopy` (`execution/vm/memory.go:139-142`), and `FlatRequests.Hash()` (`eip7685_requests.go:60-77`) additionally skips `len(req.RequestData) == 0`.
  - Block-end finalization acquires `TxIndex = len(txs)` (`execution/protocol/block_exec.go:218-220`), which maps to BAL index `TxIndex + 1 = len(txs) + 1` (`execution/state/versionmap.go:2721-2723`). Genesis writes `EmptyRequestsHash` (`genesis_write.go:617-620`); Engine API validates ascending non-empty requests (`engine_server.go:427-439`).
- **EIP-7997**: Zero references to `7997` or `4e59b44847b379`; no fork-boundary deployment.
- **EIP-7954**: `MaxCodeSizeAmsterdam = 64 * 1024`, `MaxInitCodeSizeAmsterdam = 2 * MaxCodeSizeAmsterdam` (`params/protocol.go:153-156`); `CheckMaxCodeSize`/`CheckMaxInitCodeSize` (`execution/vm/common.go:84-118`) enforce strict `>` across tx-to-nil (`txn_executor.go:431`), `CREATE`/`CREATE2` (`gas_table.go:364,481`), and code deposit (`evm.go:829`). BAL decoding (`execution/types/block_access_list.go:700-708,1259-1264`) imposes no pre-exec 64 KiB cap; oversized BAL code fails execution/BAL comparison. 64 MB `jumpDestCache` (`execution/vm/contract.go:53-57`) and `uint64` PCs have no 16-bit cap. Mempool caps serialized non-blob txs at `txnMaxSize = 128 * 1024` (`txnprovider/txpool/pool.go:1752-1761`); consensus block RLP decoding has no 128 KiB cap.

### evm2

- **EIP-8282 (`vendor/evm2/crates/evm2/src/evm/system.rs`, `block/ethereum/execution.rs`, `block/ethereum/mod.rs`) — DIVERGENCE (`splits: [reth]`)**:
  - Canonical addresses at `evm/system.rs:55-60` (`0x0000BFF46984E3725691FA540A8C7589300D8282`, `0x000064D678505AD48F8CCB093BC65613800E8282`); types `0x03`/`0x04` at `block/ethereum/execution.rs:42-44`; gated on `if spec_id.enables(SpecId::AMSTERDAM)` (`:419-445`) after `0x00`/`0x01`/`0x02`.
  - BAL index is set to `self.receipts.len() as u64 + 1 + self.bal_index_offset` before post-execution (`block/ethereum/mod.rs:315,350,389-394`, parallel path `reth/crates/engine/tree/src/tree/payload_processor/bal/execute.rs:197`). Empty outputs are omitted by `push_request_with_type`. Genesis sets `EmptyRequestsHash` (`reth/crates/chainspec/src/spec.rs:73-76`), and Engine API validates ascending non-empty requests (`reth/crates/payload/primitives/src/lib.rs:748-771`).
  - **Missing empty-code check (1-vs-5 consensus divergence)**: Neither `post_execution_system_call_state_changes` nor `execute_system_call` (`block/ethereum/execution.rs:419-480`) checks whether the target contract has non-empty bytecode. `Evm::system_call` explicitly treats codeless addresses as successful empty no-ops (`evm/system.rs:6-7,150-200,374-389`):
    ```rust
    // vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:458-462
    let executed = evm.system_call(SystemTx::new(address, data)).map_err(map_handler_error)?;
    // History and beacon-root calls accept reverts and halts, unlike request-producing calls.
    if !executed.result().is_success()
        && !matches!(address, BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS)
    ```
    Corroborating evidence: `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:680-706` manually injects an empty-code check in the test runner (*"// A request system contract without code makes the block invalid (execution-specs `SYSTEM_CONTRACT_EMPTY`); the executor runs the call as a no-op."*), and `vendor/reth/.github/scripts/hive/expected_failures.yaml:52-58,177-180` lists six failing EIP-8282 `deploy_after_fork` test cases, noting: *"the block is accepted where the fixture expects it to be rejected."*
- **EIP-7997**: Zero references to `7997` or `4e59b44847b379`; `pre_execution_system_call_state_changes` (`execution.rs:261-308`) runs only EIP-4788 and EIP-2935.
- **EIP-7954 & JIT**: `MAX_CODE_SIZE_AMSTERDAM = 0x10000`, `MAX_INITCODE_SIZE_AMSTERDAM = 2 * MAX_CODE_SIZE_AMSTERDAM` (`constants.rs:8-22`, `version/mod.rs:129-135,175-176`). Enforced via `>` in tx-to-nil (`ethereum/mod.rs:385-396`), `CREATE`/`CREATE2` (`interpreter/instructions/system.rs:430`), JIT builtin `__revmc_builtin_create` (`jit/builtins/src/lib.rs:626`), and code deposit (`evm/mod.rs:1795`, before EIP-8037 state gas). BAL conversion (`evm/bal/changes.rs:134-139`) calls `Bytecode::new_raw_checked` (`bytecode/mod.rs:207-213`), which checks only EIP-7702 format (no 64 KiB pre-exec cap); oversized BAL code fails execution/BAL hash check. `JumpTable` (`jump_table.rs:9-12`) uses `usize` `bit_len`; Reth's RPC cache uses `MAX_CODE_SIZE_AMSTERDAM` (`rpc-eth-types/src/cache/db.rs:192`). Standalone `evm2-jit-runtime` retains a stale `DEFAULT_JIT_MAX_BYTECODE_LEN = 24 * 1024` (`jit/runtime/src/runtime/config.rs:17`, safe interpreter fallback, non-consensus), which Reth overrides with `DEFAULT_MAX_BYTECODE_LEN = 0` (`reth/crates/node/core/src/args/jit.rs:35-36,72`, `node.rs:510`); `evm2-jit-codegen` uses 32-bit PCs (`u32`, `bytecode/mod.rs:174,179`) and `i64`/`i32` jump tables (`translate/mod.rs:2102-2173`). Mempool default cap is `128 KiB` (`reth/crates/node/core/src/args/txpool.rs:657`, `validate/eth.rs:514-521`); consensus RLP decode has no 128 KiB cap.

### ethrex

- **EIP-8282 (`crates/vm/system_contracts.rs`, `crates/common/types/requests.rs`, `crates/vm/backends/levm/mod.rs`)**:
  - Canonical addresses at `system_contracts.rs:55-73,99-102` (`AMSTERDAM_REQUEST_PREDEPLOYS`, `active_since_fork: Amsterdam`); types `0x03`/`0x04` and empty-omission `is_empty() => len <= 1` at `types/requests.rs:20-21,27-29,70-71,87-92`. Hoodi `amsterdamTime = 1797361944` (`cmd/ethrex/networks/hoodi/genesis.json:23`).
  - `extract_system_requests_levm` (`levm/mod.rs:19657-19695`) gates `read_builder_deposit_requests` and `dequeue_builder_exit_requests` (`:19409-19468`) on `fork >= Fork::Amsterdam`. `generic_system_contract_levm` (`:19604-19613`) explicitly rejects empty code for both Prague and Amsterdam request predeploys:
    ```rust
    // vendor/ethrex/crates/vm/backends/levm/mod.rs:19604-19613
    if PRAGUE_SYSTEM_CONTRACTS.iter().chain(AMSTERDAM_REQUEST_PREDEPLOYS.iter())
        .any(|contract| contract.address == contract_address)
        && db.get_account_code(contract_address)?.is_empty()
    {
        return Err(EvmError::SystemContractCallFailed(format!(
            "System contract: {contract_address} has no code after deployment"
        )));
    };
    ```
  - All three execution modes (sequential `:12139-12164`, parallel BAL `:12362-12385`, streaming `:13033-13059`) set `bal_index = transactions.len() + 1` and exclude `SYSTEM_ADDRESS`. Genesis sets `EmptyRequestsHash` (`types/genesis.rs:756-759`); Engine API enforces ascending non-empty requests (`rpc/engine/payload.rs:2301-2314`).
- **EIP-7997**: Appears only in devnet fixture `fixtures/networks/snap2-devnet.yaml:92-104` and L2 tooling; zero irregular transition in `levm/mod.rs` or `system_contracts.rs`.
- **EIP-7954**: `AMSTERDAM_MAX_CODE_SIZE: u64 = 0x10000` (`crates/common/constants.rs:95`), `AMSTERDAM_INIT_CODE_MAX_SIZE = 2 * AMSTERDAM_MAX_CODE_SIZE as usize` (`levm/src/constants.rs:44-46`). Strict `>` checks in tx-to-nil (`hooks/default_hook.rs:737-754`), `CREATE`/`CREATE2` (`opcode_handlers/system.rs:1241-1249`), and code deposit (`execution_handlers.rs:225-243`). Pre-execution BAL validator `validate_bal_code_sizes(bal, AMSTERDAM_MAX_CODE_SIZE)` (`crates/common/validation.rs:167,250-267`) rejects `> 65,536`-byte `code_changes` at Engine API (`payload.rs:2280`), parallel LEVM (`levm/mod.rs:12265`), sync/healing, and stateless guest:
    ```rust
    // vendor/ethrex/crates/common/validation.rs:254-263
    for account in bal.accounts() {
        for change in &account.code_changes {
            let size = change.new_code.len();
            if u64::try_from(size).map_or(true, |size| size > max_code_size) {
                return Err(InvalidBlockError::BlockAccessListCodeTooLarge {
                    address: account.address, size, max: max_code_size,
                });
            }
        }
    }
    ```
  - `CallFrame::pc` is `usize` (`levm/src/call_frame.rs:481`), `DeployedCodeCache::MAX_ENTRY_BYTES = 64 * 1024` (`levm/src/db/gen_db.rs:299,345`), and `basic_block.rs:652,701-712` safely bounds `u16` block-table indices (`blocks.len() < usize::from(u16::MAX)`) with `u32` `end_pc`. Mempool caps txs at `128 KiB` (`constants.rs:43`, `blockchain.rs:9448-9456`); consensus decode is unbounded by 128 KiB.

### nethermind

- **EIP-8282 (`Nethermind.Core/Eip8282Constants.cs`, `Nethermind.Specs/Forks/25_Amsterdam.cs`, `Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs`)**:
  - Canonical addresses (`0x0000BFF4...8282`, `0x000064D6...8282`) and code hashes (`0x1dd29c1e...b98d`, `0x90a0b24e...9f2f`) at `Eip8282Constants.cs:18-30`; request types `3`/`4` at `ExecutionRequest.cs:14-15`; enabled at `25_Amsterdam.cs:27` (`IsEip8282Enabled = true`). Hoodi `amsterdamTime = 1797361944` (`Chains/hoodi.json:24`).
  - `ProcessExecutionRequests` (`ExecutionRequestsProcessor.cs:148-190`) runs `0x00 -> 0x01 -> 0x02`, then `0x03` and `0x04` under `if (spec.BuilderRequestsEnabled)` (`:173-182`). `ReadRequests` (`:296-322`) rejects `!state.HasCode(contractAddress)` and omits empty outputs:
    ```csharp
    // vendor/nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:299-316
    if (!state.HasCode(contractAddress))
        throw new InvalidBlockException(block, contractEmptyError);
    ...
    if (tracer.ReturnValue is null || tracer.ReturnValue.Length == 0)
        return;
    ```
  - BAL records post-execution at `N + 1` (`BlockAccessListManager.SystemContracts.cs:85-91`), with explicit EIP-8282 reserve/validation awareness (`BlockAccessListManager.Validation.cs:385-440`, `BlockAccessListItemReserve.cs:35-38,63-69`). Genesis sets `EmptyRequestsHash` (`ChainSpecLoader.cs:438,447-451`, `GethGenesisLoader.cs:341-344`); Engine API enforces strict ascending non-empty requests (`IExecutionPayloadParams.cs:51-80`).
- **EIP-7997**: Zero references to `7997` or `4e59b44847b379`; no fork-boundary deployment.
- **EIP-7954**: `MaxCodeSizeEip7954 = 65_536` (`CodeSizeConstants.cs:8-9`), `MaxInitCodeSize => 2 * spec.MaxCodeSize` (`IReleaseSpecExtensions.cs:15`), enabled in `25_Amsterdam.cs:21-22` and `ChainSpecBasedSpecProvider.cs:375-382`. Strict `>` checks in tx-to-nil (`TransactionExtensions.cs:58`, `TransactionProcessor.cs:1112`), `CREATE`/`CREATE2` (`EvmInstructions.Create.cs:163`), and code deposit (`CodeDepositHandler.cs:32,63`). BAL RLP decode applies an anti-DoS ceiling of `Eip7928Constants.MaxCodeSize = 1_000_000` (`CodeChangeDecoder.cs:20,28,38`, `Eip7928Constants.cs:17`); entries in `65,537..1,000,000` fail post-execution BAL comparison. `StaticCodeCache.cs:22-23,76-80` adds a `LargeCodeSize = MaxCodeSizeEip7954` (64 KiB) tier. Mempool caps txs at `128 KiB` (`TxPoolConfig.cs:40`, `SizeTxFilter.cs:14-25`), not consensus.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind | Verdict |
| --- | --- | --- | --- | --- | --- | --- | --- |
| EIP-8282 `0x03` / `0x04` addresses | `0x0000bFF4…8282` / `0x000064D6…8282` | Canonical (default) | Canonical (default) | Canonical | Canonical | Canonical | 6/6 match |
| EIP-8282 fork gate & Hoodi time | Amsterdam (`1797361944`) | Amsterdam (`1797361944`) | Amsterdam (`1797361944`) | Amsterdam | Amsterdam (`1797361944`) | Amsterdam (`1797361944`) | 6/6 match |
| EIP-8282 empty-code rejection | Reject (`GetCodeSize==0`) | Reject (`NoCode` exc.) | Reject (`codeSize==0`) | **NO-OP (omitted in prod)** | Reject (`code.is_empty()`) | Reject (`!HasCode`) | **5-vs-1 (`splits: [reth]`)** |
| Request order (`0x00..0x04`), empty omit, BAL `N+1` | Yes, `SYS` excl. | Yes, `SYS` excl. | Yes, `SYS` excl. | Yes, `SYS` excl. | Yes, `SYS` excl. | Yes, `SYS` excl. | 6/6 match |
| Genesis `requestsHash` & Engine API ordering | `EmptyRequestsHash`, asc. `>=2B` | `EmptyRequestsHash`, asc. `>=2B` | `EmptyRequestsHash`, asc. `>=2B` | `EmptyRequestsHash`, asc. `>=2B` | `EmptyRequestsHash`, asc. `>=2B` | `EmptyRequestsHash`, asc. `>=2B` | 6/6 match |
| EIP-7997 irregular transition at Amsterdam | None (`--dev` only) | None | None | None | None (fixture/L2 only) | None | 6/6 compliant |
| EIP-7954 runtime code (`65,536` ok / `65,537` err) | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil/JIT | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | 6/6 match |
| EIP-7954 initcode (`131,072` ok / `131,073` err) | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil/JIT | `CREATE`/`2`/tx-to-nil | `CREATE`/`2`/tx-to-nil | 6/6 match |
| BAL `code_changes` `> 65,536` rejection | Pre-exec (`65,536` cap) | Post-exec BAL mismatch | Post-exec BAL mismatch | Post-exec BAL mismatch | Pre-exec (`65,536` cap) | Decode `1 MB` + post-exec | 6/6 reject (timing differs) |
| JUMPDEST caches / PC width / JIT / RLP consensus | 64 MiB LRU, `uint64` | 32 MB cache, `int` | 64 MiB LRU, `uint64` | `usize`; Reth JIT `0` (unlim.) | `usize` PC, 64 KiB cache | 64 KiB `LargeCodeSize` tier | 6/6 safe |

## Empirical tests

### Probe execution (`items/208/probe/check_eip8282_eip7954.go`)

Executed live against `vendor/go-ethereum` (`cd vendor/go-ethereum && go run ../../items/208/probe/check_eip8282_eip7954.go`):

```text
=== Section 1: EIP-8282 builder execution requests (0x03, 0x04) ===
  [PASS] B1: canonical addresses match (0x03=0x0000bFF46984e3725691FA540a8C7589300D8282, 0x04=0x000064D678505ad48F8cCb093BC65613800E8282); code hashes match Nethermind Eip8282Constants (0x1dd29c1e0dbc3ab6..., 0x90a0b24eb190d6c5...); Hoodi amsterdamTime=1797361944
  [PASS] B2: Osaka skips missing 0x03/0x04 (ok); Amsterdam rejects missing 0x03 (failed to process builder deposit queue: empty system contract: no code at 0x0000bFF46984e3725691FA540a8C7589300D8282) and missing 0x04 (failed to process builder exit queue: empty system contract: no code at 0x000064D678505ad48F8cCb093BC65613800E8282)
  [PASS] B3: INHIBITOR cleared; empty->EmptyRequestsHash; 5-type order [0x00..0x04] lens=[193,77,117,185,69] requestsHash=0x7508bc52d4a833c5...; BAL index N+1=4 (dep=true, exit=true, SYSTEM_ADDRESS=false)
=== Section 2: EIP-7997 removal (no irregular state transition at Amsterdam) ===
  [PASS] N1: PreExecution at Amsterdam activation (t=1000) ran EIP-4788 & EIP-2935 only; 0x4e59b44847b379578588920cA78FbF26c0B4956C codeSize=0 exist=false inBAL=false
=== Section 3: EIP-7954 64 KiB / 128 KiB code & initcode limits at Amsterdam ===
  [PASS] C1: CheckMaxCodeSize / CheckMaxInitCodeSize exact boundaries: Osaka(24576/24577, 49152/49153), Amsterdam(65536/65537, 131072/131073)
  [PASS] C2: runtime code limit 65,536 ok (CREATE, CREATE2, tx-to-nil gasUsed=100504843, JUMPDEST@pc=65535 executed) vs 65,537 reject (max code size exceeded: code size 65537 limit 65536); Osaka 24,577 reject
  [PASS] C3: initcode limit 131,072 ok (CREATE, CREATE2, tx-to-nil gasUsed=8412608, >16-bit JUMP to pc=131070 succeeded) vs 131,073 reject (max initcode size exceeded: code size 131073 limit 131072); Osaka 49,153 reject
  [PASS] C4: BAL BlockAccessList.Validate: 65,536-byte code_change=ok, 65,537-byte code_change=err(code change contained oversized code)
ALL PROBE CHECKS PASSED
```

### Fuzzing vectors

#### F1: EIP-8282 missing-code builder deposit (`0x03`) or builder exit (`0x04`) at Amsterdam
- **Pre-state**: Amsterdam active (`timestamp >= amsterdamTime`). Beacon-roots, history-storage, withdrawal (`0x00000961…7002`), and consolidation (`0x0000BBdD…7251`) predeploys hold canonical bytecode; `0x0000bFF46984e3725691FA540a8C7589300D8282` or `0x000064D678505ad48F8cCb093BC65613800E8282` has empty code (`codeHash == KECCAK256_EMPTY`), with balance `0` or `1 wei`.
- **Trigger**: Empty Amsterdam block (`transactions = []`, `requestsHash = EmptyRequestsHash`, `blockAccessList` matching empty-call post-execution).
- **Per-client expected outcome**: `geth`, `besu`, `erigon`, `ethrex`, and `nethermind` reject the block (`INVALID` / `SYSTEM_CONTRACT_EMPTY`); `reth`/`evm2` executes a no-op system call and accepts the block.
- **Divergence claim**: **5-vs-1 block-validity split (`splits: [reth]`)**; directly corroborated by `vendor/reth/.github/scripts/hive/expected_failures.yaml:52-58,177-180`.

#### F2: EIP-8282 full 5-type request ordering, `INHIBITOR` clearing, and BAL index `N + 1`
- **Pre-state**: Amsterdam active with all six canonical system contracts deployed; `BuilderExitAddress` slot `0` initialized to `2^256 - 1` (`INHIBITOR`).
- **Trigger**: Block 1 empty (clears `INHIBITOR`, produces `requestsHash = EmptyRequestsHash`). Block 2 contains `N = 5` txs triggering one `DepositEvent` (`0x00`), one EIP-7002 withdrawal (`0x01`), one EIP-7251 consolidation (`0x02`), one EIP-8282 builder deposit (`0x03`, 184 B calldata, `value = 1 ETH + 1 wei`), and one EIP-8282 builder exit (`0x04`, 48 B calldata, `value = 1 wei`).
- **Per-client expected outcome**: All 6 clients produce `requests = [0x00||192B, 0x01||76B, 0x02||116B, 0x03||184B, 0x04||68B]`, identical `requestsHash`, and BAL mutations at `blockAccessIndex = 6` (`N + 1`) with `SYSTEM_ADDRESS` absent.
- **Divergence claim**: None expected (6-of-6 convergent; differential regression check).

#### F3: EIP-7997 non-deployment across the Osaka -> Amsterdam fork boundary
- **Pre-state**: Osaka block `N` where `0x4e59b44847b379578588920cA78FbF26c0B4956C` does not exist (`nonce = 0`, `code = ""`).
- **Trigger**: Block `N + 1` at `timestamp = amsterdamTime` (`transactions = []`).
- **Per-client expected outcome**: All 6 clients leave `0x4e59b44847b379578588920cA78FbF26c0B4956C` absent with identical `stateRoot` and `blockAccessListHash`.
- **Divergence claim**: None expected (verifies absence of stale irregular state transition).

#### F4: EIP-7954 exact runtime code boundary (`65,536` vs `65,537` bytes) across `CREATE`, `CREATE2`, and tx-to-nil
- **Pre-state**: Amsterdam active, funded caller (`balance = 100 ETH`), block `gasLimit = 200_000_000`, `costPerStateByte = 1530`.
- **Trigger**: Six creation executions (tx-to-nil, `CREATE`, `CREATE2` x sizes `65,536` and `65,537`) using initcode `606160005360ff60015360ff6002536056600353605b6200ffff53620100006000f3` (for `65,536`, deploying `PUSH2 0xffff; JUMP` + `JUMPDEST` at `pc = 65535`) and the `+1` variant `620100016000f3` (for `65,537`), followed by calling each deployed `65,536`-byte contract.
- **Per-client expected outcome**: All 6 clients deploy the `65,536`-byte contracts (`gasUsed = 100,504,843` for tx-to-nil), execute `JUMP` to `pc = 65535` cleanly, and reject all three `65,537`-byte attempts with `MAX_CODE_SIZE_EXCEEDED` before charging EIP-8037 code-deposit state gas.
- **Divergence claim**: None expected (6-of-6 boundary and JIT/cache regression check, including `reth --jit`).

#### F5: EIP-7954 exact initcode boundary (`131,072` vs `131,073` bytes) and `> 16`-bit PC execution
- **Pre-state**: Amsterdam active, funded caller, block `gasLimit = 60_000_000`.
- **Trigger**: Tx-to-nil (`gasLimit = 16_000_000`), `CREATE`, and `CREATE2` with `131,072`-byte initcode `6201fffe56 || (0xfe * 131065) || 5b00` (`PUSH3 0x01fffe; JUMP` over `INVALID` padding to `JUMPDEST; STOP` at `pc = 131,070`), plus the `131,073`-byte variant.
- **Per-client expected outcome**: All 6 clients succeed on `131,072` bytes (proving `pc = 131,070` is not truncated mod `65,536` into `0xfe` `INVALID`) and reject `131,073` bytes (`MAX_INITCODE_SIZE_EXCEEDED` pre-execution on tx-to-nil; exceptional halt before target access on `CREATE`/`CREATE2`).
- **Divergence claim**: None expected (6-of-6 check; also exercises consensus RLP acceptance above the 128 KiB mempool cap).

#### F6: EIP-7928 / EIP-7954 oversized BAL `code_changes` (`65,537` bytes)
- **Pre-state**: Valid Amsterdam pre-state.
- **Trigger**: Crafted Amsterdam block header + BAL containing a `CodeChange` with `len(new_code) = 65,537` bytes (matching header `blockAccessListHash`).
- **Per-client expected outcome**: `geth` and `ethrex` reject pre-execution; `besu`, `erigon`, `reth`/`evm2`, and `nethermind` reject on execution/BAL comparison. All 6 return `INVALID`.
- **Divergence claim**: None on block validity (6-of-6 reject; rejection-stage timing only).

## Conclusion

Source-code audit across all six clients and empirical verification against `go-ethereum` confirm **one unremediated consensus divergence** within this scope: `reth`/`evm2` omits the normative EIP-8282 empty-code pre-check on `0x03` builder deposit and `0x04` builder exit system calls (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:419-480`), accepting blocks against codeless predeploys that `geth`, `besu`, `erigon`, `ethrex`, and `nethermind` reject (`impact: synthetic-state`, `splits: [reth]`). Because canonical mainnet and Hoodi deploy both contracts prior to Amsterdam activation, the split is unreachable under normal mainnet state transitions without crafted pre-state. All other audited surfaces — EIP-8282 addresses, code hashes, Amsterdam fork gating, request ordering, empty-output omission, BAL index `N + 1` recording, EIP-7997 non-deployment at the fork boundary, and EIP-7954's `65,536`-byte runtime / `131,072`-byte initcode limits across execution, BAL validation, JUMPDEST caches, and `evm2` JIT — are 6-of-6 consensus-aligned pending differential multi-client fuzzing of `F1`–`F6`.
