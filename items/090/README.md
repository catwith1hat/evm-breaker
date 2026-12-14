---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: [86]
eips: [EIP-2935, EIP-7709]
splits: [nethermind]
# main_md_summary: EIP-2935 syscall-revert (Prague/Osaka): nethermind still bypasses EVM and writes slot; geth/besu/erigon/reth/ethrex execute EVM and tolerate failure (Amsterdam aligns all 6)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 90: EIP-2935 history-storage population pattern at Prague/Osaka and Amsterdam — EVM-call vs EVM-bypass divergence

## Summary

Six-client audit of the EIP-2935 history-storage contract population
across **Prague, Osaka (Fusaka EL), and Amsterdam (Glamsterdam EL)**.
EIP-2935 deploys a system contract at
`0x0000F90827F1C53a10cb7A02335B175320002935` with bytecode that
maintains a ring buffer of 8191 parent block hashes. At every
post-Prague non-genesis block `N`, the protocol writes `parent_hash`
(= hash of block `N-1`) to slot `(N-1) % 8191`. Smart contracts can then
`STATICCALL` the contract with a 32-byte block number to read older
hashes beyond `BLOCKHASH`'s 256-block window.

**`BLOCKHASH` remains unchanged across Prague, Osaka, and Amsterdam.**
EIP-7709 (the `BLOCKHASH` contract-storage source switch) is inactive
in all six clients on Prague, Osaka, and Amsterdam (Nethermind gates it
behind `IsEip7709Enabled`, defaulting to `false`; Besu removed its unused
`Eip7709PreExecutionProcessor` draft). All six clients resolve `BLOCKHASH`
via the 256-block chain lookup.

**2026-12-13 re-verification vs. May 2026 historical baseline:**

- **Historical May 2026 finding (`splits: [erigon, nethermind]`):**
  In May 2026, `erigon` (`StoreBlockHashesEip2935`) and `nethermind`
  (`BlockhashStore.ApplyBlockhashStateChanges`) bypassed the EVM and
  wrote slot `(N-1) % 8191` directly, while the four EVM-call clients
  fragmented on system-call failure: `geth` panicked (`panic(err)`),
  `besu` threw `RuntimeException` (failing the block), `reth`/`revm`
  strict-rejected the block, and `ethrex` discarded `ExecutionReport`
  via `?`. Live reproduction against `items/090/fixture/test_2935_revert.json`
  (2026-05-02 / 2026-05-08) confirmed the split.
- **Current 2026-12-13 finding (`splits: [nethermind]` on Prague/Osaka;
  all 6 aligned on Amsterdam):**
  Five clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`) have
  converged on **EVM execution + tolerant error handling** across
  Prague, Osaka, and Amsterdam:
  - `geth` removed `panic(err)` in `ProcessParentBlockHash`.
  - `besu` switched `PraguePreExecutionProcessor` from `process(...)` to
    `processUnchecked(...)`.
  - `erigon` deleted `execution/protocol/misc/eip2935.go`
    (`StoreBlockHashesEip2935`) and now executes `syscall(params.HistoryStorageAddress, ...)`
    in `merge.go`, logging a warning and continuing on error.
  - `reth` migrated from `revm` to `alloy-rs/evm2` v1.0.0, whose
    `execute_system_call` explicitly tolerates reverts and halts for
    `BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS`.
  - `ethrex` continues to discard `ExecutionReport.result` in
    `process_block_hash_history`.
  - **`nethermind` is now the sole remaining splitter on Prague and
    Osaka:** `BlockhashStore.ApplyBlockhashStateChanges` still bypasses
    the EVM and directly writes `worldState.Set(...)` whenever
    `worldState.IsContract(eip2935Account)` is true (covering Prague,
    Osaka, and any BAL-enabled fork without EIP-8037). On **Amsterdam**
    (`spec.IsEip7928Enabled && spec.IsEip8037Enabled`), Nethermind
    switches in `BlockAccessListManager.SystemContracts.cs` to an EVM
    `SystemCall` (`preExecution.TxProcessor.Execute`), aligning all six
    clients from Amsterdam onward.

| Client | Prague / Osaka pattern | Amsterdam pattern | Empty-code behaviour | Contract-revert / OOG behaviour (Prague / Osaka) | Contract-revert / OOG behaviour (Amsterdam) |
|---|---|---|---|---|---|
| `geth` | EVM call (`ProcessParentBlockHash`) | EVM call (+ EIP-8037 state budget) | No-op (`len(code) == 0` -> `err = nil`) | Reverts call substate, ignores `err`, accepts block (slot unwritten) | Same + records BAL read |
| `besu` | EVM call (`processUnchecked`) | EVM call (+ EIP-8037 reservoir) | Logs `WARN`, no-op (BAL touched in Amsterdam) | Logs `WARN`, rolls back call updater, accepts block (slot unwritten) | Same + records BAL read |
| `erigon` | EVM call (`syscall` in `merge.go`) | EVM call (+ `StateGasSystemMaxSstores`) | No-op (`code.Len() == 0` -> `err = nil`) | Reverts snapshot, logs `Warn`, accepts block (slot unwritten) | Same + marks BAL access |
| `evm2` (`reth`) | EVM call (`execute_system_call`) | EVM call (+ EIP-8037 reservoir) | No-op (`system_call` empty call succeeds) | Rolls back pending state, ignores `!is_success()`, accepts block (slot unwritten) | Same + records BAL read |
| `ethrex` | EVM call (`process_block_hash_history`) | EVM call (no `+ TX_BASE_COST` pad) | No-op (2935 excluded from empty-code precheck) | `VM::execute` rolls back substate/journal, discards `TxResult`, accepts block (slot unwritten) | Same + records BAL read |
| **`nethermind`** | **Direct state write (`BlockhashStore`)** | EVM `SystemCall` (`BlockAccessListManager`) | Silent skip (`!worldState.IsContract`) | **Bypasses EVM -> writes `parentHash` directly to slot -> stateRoot mismatch (1-vs-5 split)** | Executes EVM `SystemCall`, ignores `TransactionResult`, accepts block (slot unwritten) |

Because canonical mainnet EIP-2935 bytecode never reverts or OOGs on a
`SYSTEM_ADDRESS` call, the active 1-vs-5 Prague/Osaka divergence is
dormant on mainnet and reachable only on **custom chainspecs** or
state/blockchain-test fixtures deploying non-canonical bytecode at
`0x0000F90827F1C53a10cb7A02335B175320002935`. Impact remains
`custom-chain`; status is `source-code-reviewed` on the 2026-12-13 pins.

## Question

For EIP-2935 history-storage population across Prague, Osaka, and
Amsterdam, do all six clients agree on:

1. Address identity: `0x0000F90827F1C53a10cb7A02335B175320002935`?
2. Storage layout: slot for block `N-1` is `(N - 1) % 8191`?
3. System-call parameters (when EVM-executed): `caller = SYSTEM_ADDRESS`
   (`0xfffffffffffffffffffffffffffffffffffffffe`), `gas_limit = 30,000,000`
   (plus EIP-8037 state-gas reservoir in Amsterdam), `value = 0`,
   `gas_price = 0`, `calldata = 32-byte parent_hash`?
4. Fork gate: invoke at every post-Prague non-genesis block (Prague,
   Osaka, and Amsterdam)?
5. Genesis skip: block `0` does not invoke EIP-2935 (no parent block)?
6. `BLOCKHASH` opcode source unchanged across Prague, Osaka, and
   Amsterdam (in-memory/chain 256-block lookup; EIP-7709 OFF)?
7. Direct-write equivalence: Nethermind's direct state write on
   Prague/Osaka matches the five EVM-call clients **provided** the
   contract holds canonical bytecode?
8. Failure handling on revert / halt / OOG / empty code: do all six
   clients now agree, or does Nethermind's Prague/Osaka direct-write
   bypass still produce a post-state root split?
9. Amsterdam transition: does Amsterdam (EIP-7928 BAL + EIP-8037 state
   gas) align all six clients on EVM execution?

## Hypotheses

- **H1.** All six clients use canonical address
  `0x0000F90827F1C53a10cb7A02335B175320002935`.
- **H2.** Slot for block `N-1` is `(N - 1) % 8191` across all six
  clients.
- **H3.** EVM-call parameters align (`SYSTEM_ADDRESS`, 30M execution
  gas limit, 0 value, 0 gas price, 32-byte `parent_hash`), with
  Amsterdam adding EIP-8037 state-gas reservoir headroom (`16` new-slot
  SSTOREs) so canonical storage writes cannot OOG.
- **H4.** All six clients invoke EIP-2935 on every post-Prague
  non-genesis block across Prague, Osaka, and Amsterdam.
- **H5.** Genesis (block `0`) skips EIP-2935 in all six clients.
- **H6.** `BLOCKHASH` uses the 256-block chain lookup in all six clients
  across Prague, Osaka, and Amsterdam; EIP-7709 remains OFF.
- **H7.** With canonical EIP-2935 bytecode, Nethermind's Prague/Osaka
  direct write produces the exact same state root as the five EVM-call
  clients.
- **H8.** On Prague/Osaka with non-canonical reverting, halting, or OOG
  bytecode at `HISTORY_STORAGE_ADDRESS`, the five EVM-call clients
  (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`) all tolerate the
  failure and leave slot `(N - 1) % 8191` unwritten, whereas `nethermind`
  bypasses the EVM and writes `parent_hash` directly into storage,
  creating a 1-vs-5 `stateRoot` divergence (`splits: [nethermind]`).
- **H9.** On Amsterdam (`IsEip7928Enabled && IsEip8037Enabled`),
  Nethermind switches to an EVM `SystemCall`, eliminating the revert/OOG
  state-root split across all six clients.
- **H10.** On empty code (`codeSize == 0`), all six clients treat
  EIP-2935 as a silent/logged no-op with identical post-state on
  Prague and Osaka.

## Findings

### geth

`geth` invokes `ProcessParentBlockHash` from `PreExecution` at
`vendor/go-ethereum/core/state_processor.go:190-193`:

```go
	// EIP-2935
	if config.IsPrague(number, time) {
		ProcessParentBlockHash(parent.Hash(), evm, blockAccessList)
	}
```

This is shared by both sequential (`state_processor.go:119`) and parallel
(`vendor/go-ethereum/core/state_processor_parallel.go:229`) execution,
as well as block generation (`vendor/go-ethereum/core/chain_makers.go:382-388`),
and covers Prague, Osaka, and Amsterdam (`config.IsPrague` remains true).
Genesis block `0` is never passed to `Process` (which fetches
`parent` at `state_processor.go:100`).

`ProcessParentBlockHash` (`vendor/go-ethereum/core/state_processor.go:435-467`)
was updated since May 2026 to **drop `if err != nil { panic(err) }`**:

```go
	gasLimit, gasBudget := systemCallGasBudget(evm)
	msg := &Message{
		From:      params.SystemAddress,
		GasLimit:  gasLimit,
		GasPrice:  uint256.NewInt(0),
		GasFeeCap: uint256.NewInt(0),
		GasTipCap: uint256.NewInt(0),
		To:        &params.HistoryStorageAddress,
		Data:      prevHash.Bytes(),
	}
	evm.SetTxContext(NewEVMTxContext(msg))
	evm.StateDB.Prepare(evm.GetRules(), common.Address{}, common.Address{}, nil, nil, nil)
	evm.StateDB.SetTxContext(common.Hash{}, 0, 0)
	evm.StateDB.AddAddressToAccessList(params.HistoryStorageAddress)

	// Apply pending delegations only on success. In theory, the system
	// contracts are not expected to run SETSELFGELEGATE at all.
	_, _, err := evm.Call(msg.From, *msg.To, msg.Data, gasBudget, common.U2560)
	if err == nil {
		evm.StateDB.ApplyPendingDelegations()
	}
	accessList := evm.StateDB.Finalise(evm.GetRules())
	if evm.GetRules().IsAmsterdam {
		blockAccessList.Merge(accessList)
	}
```

Constants live at `vendor/go-ethereum/params/protocol_params.go:211, 255-257`:
`HistoryServeWindow = 8191`,
`HistoryStorageAddress = common.HexToAddress("0x0000F90827F1C53a10cb7A02335B175320002935")`.

- **Gas budget (`state_processor.go:383-395`):** `30_000_000` execution
  gas pre-Amsterdam; on Amsterdam (`evm.GetRules().IsAmsterdam`), adds
  `stateBudget := params.SystemMaxSStoresPerCall * evm.Context.CostPerStateByte * params.StorageCreationSize`
  (`16 * 1530 * 64`).
- **Empty code (`core/vm/evm.go:296-300, 315-316`):** zero-value call to
  a non-existent or empty-code account returns `(nil, ..., nil)` as a
  no-op.
- **Revert / halt / OOG (`core/vm/evm.go:329-332`):** `evm.Call` reverts
  to snapshot (`evm.StateDB.RevertToSnapshot(snapshot)`) and returns
  non-nil `err`. `ProcessParentBlockHash` discards `err` (skipping
  `ApplyPendingDelegations()`), calls `Finalise`, merges the BAL in
  Amsterdam, and **accepts/continues block execution** with slot
  `(N-1) % 8191` unwritten.
- **`BLOCKHASH` (`core/vm/instructions.go:407-430`):** uses `evm.Context.GetHash`
  over `[upper - 256, upper)`. EIP-7709 is not active.

### besu

Besu's `MainnetProtocolSpecs.java:857-864, 941-942` installs
`PraguePreExecutionProcessor` for `pragueDefinition`, and both
`osakaDefinition` (`:995`) and `amsterdamDefinition` (`:1105`, via
`bpo2Definition` -> `bpo1Definition` -> `osakaDefinition`) inherit it
without overriding `preExecutionProcessor`. (Non-system-contract PoA
chains keep `FrontierPreExecutionProcessor`.)

`PraguePreExecutionProcessor.java:32-72` was updated since May 2026 to
**stop calling `processor.process(...)`** (which threw `RuntimeException`
on halt/revert) and instead calls `processor.processUnchecked(...)`:

```java
  private static final Address HISTORY_STORAGE_ADDRESS =
      Address.fromHexString("0x0000f90827f1c53a10cb7a02335b175320002935");

  @Override
  public Void process(
      final BlockProcessingContext context,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    super.process(context, accessLocationTracker);
    SystemCallProcessor processor =
        new SystemCallProcessor(context.getProtocolSpec().getTransactionProcessor());

    Bytes inputData = context.getBlockHeader().getParentHash().getBytes();
    // EIP-2935: a missing or failing history storage contract does not invalidate the block
    processor.processUnchecked(historyStorageAddress, context, inputData, accessLocationTracker);
    return null;
  }
```

In `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:55-66, 123-198, 255, 316-320`:

- **Parameters:** `SYSTEM_ADDRESS` (`0xff..fe`), `SYSTEM_CALL_GAS_LIMIT = 30_000_000L`,
  `Wei.ZERO` value/gasPrice, `inputData = parentHash`. On Amsterdam
  (`systemCallStateGasReservoir()` at `:316-320`), seeds
  `initialStateGasReservoir` with `storageSetStateGas() * 16L`
  (`SYSTEM_MAX_SSTORES_PER_CALL`).
- **Empty code (`execute` `:155-163`, `processUnchecked` `:138`):** records
  `accessLocationTracker.get().addTouchedAccount(callAddress)`, sees
  `maybeContract == null || maybeContract.getCode().isEmpty()`, applies
  the BAL tracker, logs `WARN`, and returns without committing state.
- **Revert / halt / OOG (`execute` `:191-197`, `processUnchecked` `:130-137`):**
  runs inside a child `systemCallUpdater`; if `frame.getState() != COMPLETED_SUCCESS`,
  `systemCallUpdater.commit()` and `blockUpdater.commit()` are skipped,
  `applyAccessLocationTracker` still records BAL accesses, `processUnchecked`
  logs `WARN`, and **block execution continues** without throwing.
- **EIP-7709:** `Eip7709PreExecutionProcessor.java` has been removed from
  `mainnet/blockhash/`. `BLOCKHASH` continues to use `BlockHashLookup`.

### erigon

Erigon **completely eliminated its May 2026 direct-write bypass**:
`execution/protocol/misc/eip2935.go` (`StoreBlockHashesEip2935`) is
deleted. Instead, `vendor/erigon/execution/protocol/rules/merge/merge.go:478-486`
now executes EIP-2935 via an EVM system call:

```go
	if config.IsPrague(header.Time) && header.Number.Sign() != 0 {
		tracer.EmitSystemCallStart(vmContext)
		if tracer != nil && tracer.OnSystemCallEnd != nil {
			defer tracer.OnSystemCallEnd()
		}
		if _, err := syscall(params.HistoryStorageAddress, header.ParentHash[:], state, header, false /* constCall */); err != nil {
			logger.Warn("Failed to call history storage contract", "err", err)
		}
	}
```

Key details verified across `merge.go`, `execution/protocol/block_exec.go`,
and `execution/vm/evm.go`:

- **Gate & genesis:** `config.IsPrague(header.Time) && header.Number.Sign() != 0`
  covers Prague, Osaka, and Amsterdam, and explicitly skips genesis
  (`header.Number.Sign() == 0`).
- **Address & parameters (`protocol/params/protocol.go:279`, `protocol/block_exec.go:52, 273-323`):**
  `HistoryStorageAddress = 0x0000F90827F1C53a10cb7A02335B175320002935`,
  `SysCallGasLimit = 30_000_000`, `caller = params.SystemAddress`,
  `value = 0`, `gasPrice = 0`, `data = header.ParentHash[:]`. On
  Amsterdam (`evm.ChainRules().IsAmsterdam` at `block_exec.go:302-306`),
  `mdGas.State = params.StateGasSystemMaxSstores` (`16 * 64 * 1530`).
- **Empty code (`execution/vm/evm.go:347, 383-385, 410-415`):** marks
  BAL address access at `:347`; if `!exist` under EIP-161 with zero
  value, or `code.Len() == 0`, `evm.Call` returns `err = nil` (no-op).
- **Revert / halt / OOG (`execution/vm/evm.go:419-420`, `merge.go:483-485`):**
  on `err != nil`, `evm.Call` invokes `handleFrameRevert`, rolling back
  to the snapshot and returning `err`. `merge.go` logs a warning and
  returns `nil`, **accepting/continuing the block** with slot
  `(N-1) % 8191` unwritten.
- **No remaining direct-write path:** `grep` across
  `vendor/erigon/execution/` confirms zero callers or remnants of
  `StoreBlockHashesEip2935`.

### evm2

`reth` replaced `bluealloy/revm` with `alloy-rs/evm2` (`v1.0.0`).
EIP-2935 pre-execution lives in
`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:261-308`:

```rust
    if spec_id.enables(SpecId::PRAGUE) && block_number != 0 {
        let _ = execute_system_call(
            evm,
            block_state,
            stream_state,
            on_state_update,
            HISTORY_STORAGE_ADDRESS,
            system_calls.parent_hash.0.into(),
        )?;
    }
```

And `execute_system_call` at `execution.rs:450-480`:

```rust
    let executed = evm.system_call(SystemTx::new(address, data)).map_err(map_handler_error)?;
    // History and beacon-root calls accept reverts and halts, unlike request-producing calls.
    if !executed.result().is_success()
        && !matches!(address, BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS)
    {
        ...
    }
    let outcome = executed.detach();
    Ok(commit_detached_transaction(evm, block_state, stream_state, on_state_update, outcome))
```

- **Constants & gas (`vendor/evm2/crates/evm2/src/evm/system.rs:29, 32, 38, 44, 164-171`):**
  `SYSTEM_ADDRESS = 0xff..fe`, `HISTORY_STORAGE_ADDRESS = 0x0000F90827F1C53a10cb7A02335B175320002935`,
  `SYSTEM_CALL_GAS_LIMIT = 30_000_000`. When `EvmFeatures::EIP8037`
  (Amsterdam) is active, `execute_system_call` funds `reservoir = SstoreSetState * SYSTEM_MAX_SSTORES_PER_CALL` (`16`).
- **Gate & genesis:** `spec_id.enables(SpecId::PRAGUE) && block_number != 0`
  covers Prague, Osaka, and Amsterdam while skipping block `0`.
- **Empty code (`system.rs:374-389`, `system_call_to_missing_code_is_noop`):**
  calling an address without code succeeds with 0 gas used and no state
  changes.
- **Revert / halt / OOG (`system.rs:392-421`, `system_call_reverts_state_changes`; `vendor/reth/crates/ethereum/evm/src/execution.rs:480-519`, `system_call_failures_follow_contract_policy`):**
  `evm.system_call` reverts pending state changes when execution fails,
  and `execution.rs:460-462` explicitly **does not fail the block** for
  `HISTORY_STORAGE_ADDRESS` (even when `REVERT` or `INVALID` is deployed,
  as directly verified by `reth`'s own `system_call_failures_follow_contract_policy`
  unit test).

### ethrex

`ethrex` invokes `LEVM::process_block_hash_history` when
`fork >= Fork::Prague` (covering Prague, Osaka, and Amsterdam) in both
`prepare_block` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19535-19538`)
and `apply_system_calls` (`vendor/ethrex/crates/vm/backends/mod.rs:361-368`):

```rust
    pub fn process_block_hash_history(
        block_header: &BlockHeader,
        db: &mut GeneralizedDatabase,
        vm_type: VMType,
        crypto: &dyn Crypto,
    ) -> Result<(), EvmError> {
        if let VMType::L2(_) = vm_type {
            return Err(EvmError::InvalidEVM(
                "process_block_hash_history should not be called for L2 VM".to_string(),
            ));
        }

        generic_system_contract_levm(
            block_header,
            Bytes::copy_from_slice(block_header.parent_hash.as_bytes()),
            db,
            HISTORY_STORAGE_ADDRESS.address,
            SYSTEM_ADDRESS,
            vm_type,
            crypto,
        )?;
        Ok(())
    }
```

- **Constants & gas (`crates/vm/system_contracts.rs:26-33`, `levm/mod.rs:19556-19582`):**
  `HISTORY_STORAGE_ADDRESS = 0x0000F90827F1C53a10cb7A02335B175320002935`,
  `SYSTEM_ADDRESS`, `gas_limit = SYS_CALL_GAS_LIMIT` (`30_000_000`,
  without any `+ TX_BASE_COST` padding), `is_system_call: true`, and
  `block_gas_limit: block_header.gas_limit` (so Amsterdam's EIP-8037
  `cost_per_state_byte` is computed from the real block gas limit).
- **Empty code (`levm/mod.rs:19604-19613`, `system_contracts.rs:91-102`):**
  the empty-code precheck inside `generic_system_contract_levm` checks
  only `PRAGUE_SYSTEM_CONTRACTS` (7002/7251) and `AMSTERDAM_REQUEST_PREDEPLOYS`
  (8282) — **not** `HISTORY_STORAGE_ADDRESS`. Empty code executes as a
  no-op and succeeds.
- **Revert / halt / OOG (`levm/mod.rs:19298-19307`, `levm/src/vm.rs:2678-2715`):**
  `VM::execute` rolls back execution substate and state journal on
  `TxResult::Revert(...)` / halt / OOG and returns `Ok(ExecutionReport)`.
  `process_block_hash_history` discards `ExecutionReport` via `?; Ok(())`
  without checking `report.result` (unlike `read_withdrawal_requests`
  and `dequeue_consolidation_requests`, which reject on `TxResult::Revert`).
  *(Historical note: the May 2026 README's Empirical anchor table
  labelled ethrex "rejects" against `test_2935_revert.json` only because
  that fixture had `stateRoot = ERIGON_STATE_ROOT`, which ethrex
  mismatched — ethrex itself tolerates the syscall revert and leaves
  slot 0 unwritten, matching the 5-client consensus on 2026-12-13.)*

### nethermind

Nethermind exhibits a **fork-dependent split between Prague/Osaka and
Amsterdam**:

1. **Prague and Osaka — STILL bypasses the EVM (`splits: [nethermind]`):**
   In `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:84, 255`:
   ```csharp
   _systemContractHandler = _balManager.Enabled ? _balSystemContractHandler.Value : _standardSystemContractHandler.Value;
   ```
   Pre-Amsterdam (`spec.BlockLevelAccessListsEnabled == false`),
   `_balManager.Enabled` is `false` (`BlockAccessListManager.cs:135-136`).
   Thus `ApplyPreExecutionChanges` invokes `BlockhashStore.ApplyBlockhashStateChanges`
   (`vendor/nethermind/src/Nethermind/Nethermind.Blockchain/Blocks/BlockhashStore.cs:20-59`):
   ```csharp
    public void ApplyBlockhashStateChanges(BlockHeader blockHeader, IReleaseSpec spec)
    {
        if (!TryGetParentHashCell(blockHeader, spec, out StorageCell blockHashStoreCell)) return;

        worldState.Set(blockHashStoreCell, blockHeader.ParentHash!.ToUInt256());
        worldState.RecordBytecodeAccess(blockHashStoreCell.Address);
    }

    public bool TryGetHistoryContract(BlockHeader header, IReleaseSpec spec, [NotNullWhen(true)] out Address? historyContract)
    {
        historyContract = null;
        if (!spec.IsEip2935Enabled || header.IsGenesis || header.ParentHash is null) return false;

        Address eip2935Account = spec.Eip2935ContractAddress ?? Eip2935Constants.BlockHashHistoryAddress;
        if (!worldState.IsContract(eip2935Account)) return false;

        historyContract = eip2935Account;
        return true;
    }
   ```
   Whenever `worldState.IsContract(eip2935Account)` is true (including
   any non-canonical `REVERT`, `INVALID`, or OOG bytecode), Nethermind
   writes `blockHeader.ParentHash!.ToUInt256()` directly to slot
   `(ulong)(header.Number - 1) % spec.Eip2935RingBufferSize` (`8191`)
   without calling the EVM. If no contract exists (`!IsContract`), or on
   genesis (`header.IsGenesis`), it skips silently.

2. **Amsterdam (EIP-7928 + EIP-8037) — switches to EVM `SystemCall`:**
   When `_balManager.Enabled` is `true` (`IsEip7928Enabled == true`,
   non-genesis), `BlockAccessListManager.SystemContracts.cs:32-55` runs:
   ```csharp
    public void ApplyBlockhashStateChanges(BlockHeader header, IReleaseSpec spec)
    {
        CheckInitialized();

        TxProcessorWithWorldState preExecution = _txProcessorWithWorldStateManager.GetPreExecution();
        BlockhashStore blockhashStore = new(preExecution.WorldState);
        if (!spec.IsEip8037Enabled)
        {
            blockhashStore.ApplyBlockhashStateChanges(header, spec);
            return;
        }

        if (!blockhashStore.TryGetHistoryContract(header, spec, out Address? historyContract)) return;

        // EIP-2935 runs whatever code the account holds; a direct storage write matches only the canonical bytecode.
        SystemCall transaction = new()
        {
            GasLimit = Eip8037Constants.SystemCallGasLimit,
            Data = header.ParentHash!.Bytes.ToArray(),
            To = historyContract,
            SenderAddress = Address.SystemUser,
        };
        preExecution.TxProcessor.Execute(transaction, NullTxTracer.Instance);
    }
   ```
   - On canonical **Amsterdam** (`IsEip8037Enabled = true`,
     `25_Amsterdam.cs:24`), Nethermind calls `preExecution.TxProcessor.Execute`
     (routed to `SystemTransactionProcessor` in `TransactionProcessor.cs:264-265`),
     which executes the account's actual EVM bytecode with the EIP-8037
     state reservoir (`EthereumGasPolicy.cs:74`) and discards the
     `TransactionResult` — reverting any storage writes on `REVERT`/OOG
     and continuing the block, **matching the other 5 clients**.
   - Note that `BlockAccessListManager.SystemContracts.cs:38` still
     falls back to `blockhashStore.ApplyBlockhashStateChanges` if
     `!spec.IsEip8037Enabled` (e.g., `Amsterdam.NoEip8037Instance`).
   - Also note that on Amsterdam empty code (`!worldState.IsContract`),
     `TryGetHistoryContract` returns `false` before `TxProcessor.Execute`,
     relying on `IsContract` (`GetCodeHash`) for any BAL read recording.

3. **EIP-7709 (`BLOCKHASH`):** `IsEip7709Enabled` remains `false` in
   Prague, Osaka, and Amsterdam (`18_Prague.cs`, `19_Osaka.cs`,
   `25_Amsterdam.cs`; `ChainSpecBasedSpecProvider.cs:345` defaults
   `Eip7709TransitionTimestamp` to `ulong.MaxValue`).

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 (`reth`) | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1: address `0x0000F908...2935` | `params.HistoryStorageAddress` | `HISTORY_STORAGE_ADDRESS` | `params.HistoryStorageAddress` | `HISTORY_STORAGE_ADDRESS` | `HISTORY_STORAGE_ADDRESS.address` | `Eip2935Constants.BlockHashHistoryAddress` |
| H2: slot `(N-1) % 8191` | canonical bytecode | canonical bytecode | canonical bytecode | canonical bytecode | canonical bytecode | Prague/Osaka: direct `(Number - 1) % 8191`; Amsterdam: bytecode |
| H3: syscall params (`SystemAddress` / 30M / 0 / `parentHash`) | ✓ (+ state budget on Amsterdam) | ✓ (+ reservoir on Amsterdam) | ✓ (+ `StateGasSystemMaxSstores` on Amsterdam) | ✓ (+ reservoir on Amsterdam) | ✓ (`SYS_CALL_GAS_LIMIT`, real `block_gas_limit`) | Prague/Osaka: bypassed; Amsterdam: `SystemCall` |
| H4: Prague / Osaka / Amsterdam gate | `config.IsPrague(number, time)` | `PraguePreExecutionProcessor` (inherited by Osaka, Amsterdam) | `config.IsPrague(header.Time)` | `spec_id.enables(SpecId::PRAGUE)` | `fork >= Fork::Prague` | `spec.IsEip2935Enabled` (`Prague`+) |
| H5: genesis skip | `Process` requires `parent` | caller-gated | `header.Number.Sign() != 0` | `block_number != 0` | caller-gated | `!header.IsGenesis` |
| H6: `BLOCKHASH` unchanged (256-block lookup; EIP-7709 OFF) | ✓ (`opBlockhash`) | ✓ (`Eip7709PreExecutionProcessor` removed) | ✓ | ✓ | ✓ | ✓ (`IsEip7709Enabled = false`) |
| H7: canonical-bytecode equivalence | ✓ (EVM call) | ✓ (EVM call) | ✓ (EVM call) | ✓ (EVM call) | ✓ (EVM call) | ✓ (direct write matches canonical bytecode) |
| H8: revert / halt / OOG on Prague & Osaka | **accepts block**, reverts call, slot unwritten | **accepts block** (logs `WARN`), reverts call, slot unwritten | **accepts block** (logs `Warn`), reverts call, slot unwritten | **accepts block**, reverts call, slot unwritten | **accepts block**, rolls back call, slot unwritten | **DIVERGES (`splits: [nethermind]`): bypasses EVM and writes `parentHash` to slot -> `stateRoot` mismatch** |
| H9: revert / halt / OOG on Amsterdam | **accepts block**, slot unwritten | **accepts block**, slot unwritten | **accepts block**, slot unwritten | **accepts block**, slot unwritten | **accepts block**, slot unwritten | **aligned:** `TxProcessor.Execute(SystemCall)` reverts call, slot unwritten |
| H10: empty code (`codeSize == 0`) | silent no-op | logs `WARN`, no-op | silent no-op | silent no-op | silent no-op | silent skip (`!IsContract`) |

## Empirical tests

### F1: Prague / Osaka non-canonical `REVERT` bytecode at `HISTORY_STORAGE_ADDRESS` (1-vs-5 `stateRoot` split)

- **Artifact:** `items/090/fixture/test_2935_revert.json` (regenerable via
  `python3 items/090/fixture/gen_fixture.py`; hashes computed by
  `items/090/fixture/genesis_hash.go`).
- **Pre-state:** `network: "Prague"` (same behaviour under `"Osaka"`),
  `0x0000F90827F1C53a10cb7A02335B175320002935` deployed with `nonce: 1`,
  `balance: 0`, `code: 0xfd` (`REVERT`, single-byte opcode causing stack
  underflow halt / revert).
- **Trigger:** Empty Block 1 (`number: 1`, `timestamp: 1`, `transactions: []`).
- **Expected 2026-12-13 per-client outcomes (source-verified):**
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`: execute EVM
    system call -> halt on stack underflow -> revert syscall substate,
    tolerate failure, accept Block 1 with `HISTORY_STORAGE_ADDRESS`
    storage empty -> post-block `stateRoot` equals genesis `stateRoot`
    (`0xa582e14c1817273e8186de49d5fd4994c5e6d671647210a9ca6bb9d23025113e`).
  - `nethermind`: `BlockhashStore.ApplyBlockhashStateChanges` checks
    `worldState.IsContract` (`true` for `0xfd`), **bypasses the EVM**,
    and directly writes `genesisHash` (`0xe8936fc6...`) into slot `0` ->
    post-block `stateRoot` is `0xe690695be79221e2b678f0ed3a5fbd412c299633bb94518964e7b9bb0673f504`.
- **Divergence claim:** On a Prague or Osaka block header carrying the
  5-client `stateRoot` (`0xa582...`), `geth`/`besu`/`erigon`/`reth`/`ethrex`
  accept Block 1 while `nethermind` rejects it on `stateRoot` mismatch;
  conversely, on a header carrying `nethermind`'s `stateRoot`
  (`0xe690...`, as in `test_2935_revert.json`), `nethermind` accepts and
  the other five reject on `stateRoot` mismatch.
- **Note on existing fixture / probe execution on 2026-12-13:**
  `python3 items/090/fixture/gen_fixture.py` ran cleanly on 2026-12-14
  and reproduces `test_2935_revert.json`. Attempting `go run ./cmd/evm blocktest ../../items/090/fixture/test_2935_revert.json`
  inside `vendor/go-ethereum` failed at module resolution in the
  offline sandbox (`go: writing go.mod cache: read-only file system`), so
  2026-12-13 status is recorded as `source-code-reviewed`. Note also
  that `test_2935_revert.json` still carries May 2026's
  `expectException: "BlockException.SYSTEM_CONTRACT_CALL_FAILED"` — on
  2026-12-13 pins, no client rejects Block 1 for
  `SYSTEM_CONTRACT_CALL_FAILED`; the split is purely `stateRoot`
  (`0xa582...` vs `0xe690...`).

### F2: Prague / Osaka OOG bytecode at `HISTORY_STORAGE_ADDRESS` (1-vs-5 `stateRoot` split)

- **Pre-state:** Same as F1, except `0x0000F90827F1C53a10cb7A02335B175320002935`
  holds an infinite-loop bytecode preceded by a storage write, e.g.
  `0x60016000555b600056` (`PUSH1 1 PUSH1 0 SSTORE JUMPDEST PUSH1 0 JUMP`)
  which consumes all `30,000,000` gas and halts with OOG.
- **Trigger:** Empty Prague or Osaka Block 1 (`number: 1`, `timestamp: 1`).
- **Expected 2026-12-13 per-client outcomes:**
  - `geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`: execute EVM
    system call -> hit OOG at 30M gas -> revert the `SSTORE(0, 1)` ->
    tolerate failure -> slot `0` remains `0` (`stateRoot` = `0xa582...`
    modulo bytecode hash).
  - `nethermind`: bypasses EVM -> directly writes `genesisHash` to slot
    `0` (`stateRoot` differs).
- **Divergence claim:** Identical 1-vs-5 `stateRoot` divergence (`splits: [nethermind]`).

### F3: Amsterdam non-canonical `REVERT` / OOG bytecode at `HISTORY_STORAGE_ADDRESS` (all 6 aligned)

- **Pre-state:** Same as F1/F2, on `Amsterdam` (`IsEip7928Enabled = true`,
  `IsEip8037Enabled = true`).
- **Trigger:** Empty Amsterdam Block 1 (`number: 1`, `timestamp: 1`).
- **Expected 2026-12-13 per-client outcomes:**
  All six clients — including `nethermind` via
  `BlockAccessListManager.SystemContracts.cs:44-54` — execute the
  bytecode via EVM (`SystemCall`), revert the call on `REVERT`/OOG,
  tolerate the failure, and leave slot `0` unwritten. No `stateRoot`
  split.

### F4: Empty code at `HISTORY_STORAGE_ADDRESS` on Prague / Osaka

- **Pre-state:** Prague or Osaka genesis with no code at
  `0x0000F90827F1C53a10cb7A02335B175320002935`.
- **Trigger:** Empty Block 1 (`number: 1`, `timestamp: 1`).
- **Expected 2026-12-13 per-client outcomes:**
  All six clients accept Block 1 and leave storage empty (`geth`,
  `erigon`, `evm2`/`reth`, `ethrex` execute an empty no-op call; `besu`
  logs `WARN` and skips; `nethermind` skips via `!IsContract`). No
  state-root divergence.

### Historical May 2026 empirical anchor (pre-remediation baseline)

In May 2026 (`go_ethereum_version: v1.17.2-107-gefd6cdcff`, `revm: bd898624`),
`items/090/fixture/test_2935_revert.json` (`block1.stateRoot = 0xe690...`
and `expectException = BlockException.SYSTEM_CONTRACT_CALL_FAILED`) was
reproduced live on 2026-05-02 and 2026-05-08:

- `geth` (`cmd/evm blocktest`): crashed with `panic: stack underflow (0 <=> 2)`
  from `ProcessParentBlockHash` (`if err != nil { panic(err) }`).
- `revme` (`revme blockchaintest`): `Passed: 1, Failed: 0` (strictly rejected
  Block 1 on system-call halt).
- `besu`: threw `RuntimeException: System call halted: Stack underflow`.
- `erigon`, `nethermind`: bypassed EVM and matched `stateRoot = 0xe690...`.

All four divergence modes (`geth` panic, `besu` RuntimeException,
`erigon` direct-write bypass, `revm` strict-reject) were subsequently
removed upstream by the 2026-12-13 pins, leaving only `nethermind`'s
Prague/Osaka direct-write bypass.

## Conclusion

The 2026-12-13 re-verification across all six clients on Prague, Osaka,
and Amsterdam shows major upstream convergence alongside **one remaining
active divergence**:

1. **Five clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`)
   now match end-to-end across Prague, Osaka, and Amsterdam:**
   - `erigon` eliminated `StoreBlockHashesEip2935` (direct write) and
     moved to `syscall(params.HistoryStorageAddress, ...)` with warning
     and continue (`execution/protocol/rules/merge/merge.go:478-486`).
   - `geth` removed `panic(err)` (`core/state_processor.go:459-466`).
   - `besu` moved to `processUnchecked` (`PraguePreExecutionProcessor.java:64`).
   - `reth`/`evm2` explicitly exempts `HISTORY_STORAGE_ADDRESS` from
     system-call failure rejection (`execution.rs:460-462`).
   - `ethrex` continues to ignore `ExecutionReport.result` in
     `process_block_hash_history` (`levm/mod.rs:19286-19308`).
2. **`nethermind` remains the sole active splitter (`splits: [nethermind]`)
   on Prague and Osaka:**
   `BlockhashStore.ApplyBlockhashStateChanges` (`BlockhashStore.cs:20-59`)
   still bypasses the EVM and directly writes `parentHash` to slot
   `(N-1) % 8191` whenever `worldState.IsContract(eip2935Account)` is
   true. On a custom Prague or Osaka chainspec (or fixture) where
   `0x0000F90827F1C53a10cb7A02335B175320002935` holds reverting, halting,
   or OOG bytecode, all six clients accept the block, but Nethermind
   writes slot `(N-1) % 8191` while the other five leave it unwritten —
   a 1-vs-5 `stateRoot` split.
3. **Amsterdam aligns all six clients:**
   When EIP-7928 and EIP-8037 are both active (`25_Amsterdam.cs`),
   `BlockAccessListManager.SystemContracts.cs:44-54` routes EIP-2935
   through `preExecution.TxProcessor.Execute(SystemCall, ...)` and
   ignores `TransactionResult`, matching the five other clients on
   revert/OOG.
4. **Canonical mainnet & `BLOCKHASH`:**
   Canonical EIP-2935 bytecode cannot revert or OOG on a `SYSTEM_ADDRESS`
   call, so the active Prague/Osaka split stays `impact: custom-chain`.
   EIP-7709 remains OFF in all six clients across Prague, Osaka, and
   Amsterdam.
