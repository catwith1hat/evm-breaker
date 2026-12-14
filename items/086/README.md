---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: []
eips: [EIP-4788, EIP-2935, EIP-7002, EIP-7251]
splits: [besu, erigon, ethrex, geth, nethermind]
# main_md_summary: EIP-4788 system-call halt-on-revert: remediated upstream — besu (processUnchecked) and reth (evm2) now accept BEACON_ROOTS_ADDRESS reverts/halts, aligning all 6 clients on tolerant acceptance
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 86: EIP-4788 beacon-root system-call halt-handling divergence at Prague/Osaka

## Summary

Six-client audit of the EIP-4788 parent-beacon-block-root
system-call plumbing at the Prague/Osaka (Fusaka EL) target,
re-verified against the **2026-12-13** client pins (where `reth`
replaced `revm` with `alloy-rs/evm2` v1.0.0). EIP-4788 dispatches a
system call from `SYSTEM_ADDRESS = 0xff...fe` to the beacon-roots
contract at `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02` on every
post-Cancun block, with `gas_limit = 30_000_000`, `value = 0`,
`gas_price = 0`, and `calldata = header.parent_beacon_block_root`
(32 bytes). The deployed contract bytecode is byte-identical
across all six clients (`3373fff...0500`) and encodes
`HISTORY_BUFFER_LENGTH = 8191` directly via two `PUSH3 0x001fff`
opcodes.

### Historical May 2026 divergence vs. 2026-12-13 remediation

In the **May 2026** audit (on `revm` / May 2026 client pins), address,
sender, gas-limit, calldata, gating, and ring-buffer constant
identity all held, while **halt/revert handling diverged** across
three groups when `BEACON_ROOTS_ADDRESS` reverted or halted:

| Behaviour (May 2026)                       | Clients (May 2026)             | 2026-12-13 status                                                                 |
|--------------------------------------------|--------------------------------|-----------------------------------------------------------------------------------|
| **Tolerant — accept block**                | geth, erigon, ethrex, nethermind | **Unchanged** (still tolerant: accept block, discard/warn on failure)             |
| **Strict — reject block**                  | reth (`revm` / `revme`)        | **Remediated → Tolerant** (`evm2` exempts `BEACON_ROOTS_ADDRESS` & `HISTORY_STORAGE_ADDRESS`) |
| **Crashes**                                | besu                           | **Remediated → Tolerant** (`CancunPreExecutionProcessor` now calls `processUnchecked`) |

Live reproduction in May 2026 with `items/086/fixture/test_4788_revert.json`
(synthetic genesis where the beacon-root contract is replaced with a
single-byte `REVERT` opcode) confirmed the three-way split at
2026-05-02 / 2026-05-08.

**On the 2026-12-13 pins, the divergence is completely remediated
upstream (0 active splitters remain):**

- **besu** replaced `processor.process(...)` (which threw an uncaught
  `RuntimeException` on revert/halt) with `processor.processUnchecked(...)`
  in `CancunPreExecutionProcessor.java:49-51` (`// EIP-4788: a missing
  or failing beacon roots contract does not invalidate the block`).
- **reth / evm2** replaced `revm` with `alloy-rs/evm2` v1.0.0. In
  `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:459-462`,
  `execute_system_call` now explicitly accepts reverts and halts for
  `BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS`, and `reth`'s
  `system_call_failures_follow_contract_policy` test
  (`vendor/reth/crates/ethereum/evm/src/execution.rs:480-519`) asserts
  that `BEACON_ROOTS_ADDRESS` with `REVERT` or `INVALID` succeeds
  (`result.unwrap()`). *(The standalone `evm2` EEST fixture runner in
  `vendor/evm2/crates/eest/src/execute.rs:502` still asserts
  `executed.result().is_success()`, but `reth` block execution does not
  use that crate.)*
- **geth, erigon, ethrex, and nethermind** remain tolerant on
  `BEACON_ROOTS_ADDRESS` revert, OOG/halt, and empty/missing code.

All six clients now agree on tolerant acceptance when
`BEACON_ROOTS_ADDRESS` reverts, OOGs, or has empty code. Historical
`impact: custom-chain` and `splits: [besu, erigon, ethrex, geth, nethermind]`
are retained in front matter with `remediated: true`.

## Question

For the EIP-4788 beacon-roots system call at the Fusaka EL
fork target (and re-verified on the 2026-12-13 pins), do all six
clients agree on:

  1. Bytecode identity: the byte-identical deployed runtime
     code at `0x000F3df...02`?
  2. Address identity: `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`?
  3. Sender identity: `SYSTEM_ADDRESS = 0xff...fe`?
  4. Gas-limit identity: 30,000,000?
  5. Calldata identity: raw 32-byte
     `header.parent_beacon_block_root` with no length prefix
     or padding?
  6. Gate identity: invoke iff (post-Cancun) AND (non-genesis)
     AND (parent_beacon_block_root present)?
  7. Halt/revert/OOG/empty-code handling: when the system call
     reverts, OOGs/halts, or targets empty/missing code, what happens
     — silently ignore, log-and-continue, fail the block, or crash?
  8. Ring-buffer constant identity: `HISTORY_BUFFER_LENGTH = 8191`
     encoded only in the deployed bytecode (not as a separate
     client-side constant that could drift)?
  9. Access-list identity: pre-warm `BEACON_ROOTS_ADDRESS`
     before the system call?
  10. Osaka introduces no change to the plumbing?

## Hypotheses

- **H1.** Bytecode identity holds.
- **H2-H6.** Address, sender, gas-limit, calldata, and gate
  identity all hold.
- **H7.** *(Historical May 2026)* Halt/revert handling **diverged**
  across three groups: tolerant (geth/erigon/ethrex/nethermind),
  strict-reject (reth/revm harness), and crash (besu). *(2026-12-13
  re-verification)* Both `besu` and `reth` (`evm2`) moved to tolerant
  handling, resolving H7 across all six clients for revert, OOG/halt,
  and empty/missing code.
- **H8.** `HISTORY_BUFFER_LENGTH = 8191` is encoded in
  bytecode in five clients; nethermind ALSO encodes it in
  C# constants (`HistoryBufferLength = 8191` in the
  access-list builder). The constant matches.
- **H9.** Access-list pre-warming holds in all six.
- **H10.** Osaka introduces no change.

## Findings

### geth

geth's beacon-roots system call lives in
`vendor/go-ethereum/core/state_processor.go:399-431`, invoked from
`PreExecution` at `:186-189`:

```go
// PreExecution (vendor/go-ethereum/core/state_processor.go:186-189)
// EIP-4788
if beaconRoot != nil {
	ProcessBeaconBlockRoot(*beaconRoot, evm, blockAccessList)
}

// ProcessBeaconBlockRoot (vendor/go-ethereum/core/state_processor.go:399-431)
func ProcessBeaconBlockRoot(beaconRoot common.Hash, evm *vm.EVM, blockAccessList *bal.ConstructionBlockAccessList) {
	if tracer := evm.Config.Tracer; tracer != nil {
		onSystemCallStart(tracer, evm.GetVMContext())
		if tracer.OnSystemCallEnd != nil {
			defer tracer.OnSystemCallEnd()
		}
	}
	gasLimit, gasBudget := systemCallGasBudget(evm)
	msg := &Message{
		From:      params.SystemAddress,
		GasLimit:  gasLimit,
		GasPrice:  uint256.NewInt(0),
		GasFeeCap: uint256.NewInt(0),
		GasTipCap: uint256.NewInt(0),
		To:        &params.BeaconRootsAddress,
		Data:      beaconRoot[:],
	}
	evm.SetTxContext(NewEVMTxContext(msg))
	evm.StateDB.Prepare(evm.GetRules(), common.Address{}, common.Address{}, nil, nil, nil)
	evm.StateDB.SetTxContext(common.Hash{}, 0, 0)
	evm.StateDB.AddAddressToAccessList(params.BeaconRootsAddress)

	// Apply pending delegations only on success. In theory, the system
	// contracts are not expected to run SETSELFDELEGATE at all.
	_, _, err := evm.Call(msg.From, *msg.To, msg.Data, gasBudget, common.U2560)
	if err == nil {
		evm.StateDB.ApplyPendingDelegations()
	}
	accessList := evm.StateDB.Finalise(evm.GetRules())
	if evm.GetRules().IsAmsterdam {
		blockAccessList.Merge(accessList)
	}
}
```

`systemCallGasBudget` (`:383-395`) sets `gasLimit = 30_000_000` with
zero state-gas budget pre-Amsterdam (Cancun/Prague/Osaka), and adds
`SystemMaxSStoresPerCall * CostPerStateByte * StorageCreationSize`
under EIP-8037 (Amsterdam+).

**The error from `evm.Call` is still ignored** at `:423-426` (only
skipping `ApplyPendingDelegations()` when `err != nil`, and
`ProcessBeaconBlockRoot` has no error return). Inside `evm.Call`
(`vendor/go-ethereum/core/vm/evm.go:296-333`):

- **Revert / OOG / halt**: `err != nil` causes
  `evm.StateDB.RevertToSnapshot(snapshot)` (`:329-332`);
  `ProcessBeaconBlockRoot` returns normally and the block is accepted.
- **Empty / missing code**: if `!evm.StateDB.Exist(addr)` and
  `IsEIP158 && value.IsZero()` (`:296-300`), `evm.Call` returns
  `nil, gas, nil` without creating an account; if the account exists
  with `len(code) == 0` (`:315-316`), `evm.Call` returns `ret, err = nil, nil`.
  Block is accepted.

Constants at `vendor/go-ethereum/params/protocol_params.go:249-253`:

```go
SystemAddress      = common.HexToAddress("0xfffffffffffffffffffffffffffffffffffffffe")
BeaconRootsAddress = common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02")
BeaconRootsCode    = common.FromHex("3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500")
```

2026-12-13 behaviour: **tolerant** on revert, OOG/halt, and empty code.

### besu

In May 2026, `CancunPreExecutionProcessor` called
`processor.process(...)`, which only caught
`SystemCallNoCodeAtAddressException` and let `RuntimeException`
escape on revert/halt, failing the block / crashing `evmtool`.

On the 2026-12-13 pin, **besu has fixed this**.
`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/blockhash/CancunPreExecutionProcessor.java:28-58`:

```java
public class CancunPreExecutionProcessor extends FrontierPreExecutionProcessor {
  Address BEACON_ROOTS_ADDRESS =
      Address.fromHexString("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02");

  @Override
  public Void process(
      final BlockProcessingContext context,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    ProcessableBlockHeader currentBlockHeader = context.getBlockHeader();
    currentBlockHeader
        .getParentBeaconBlockRoot()
        .ifPresent(beaconRoot -> process(context, beaconRoot, accessLocationTracker));
    return null;
  }

  private void process(
      final BlockProcessingContext context,
      final Bytes32 beaconRootsAddress,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    SystemCallProcessor processor =
        new SystemCallProcessor(context.getProtocolSpec().getTransactionProcessor());
    // EIP-4788: a missing or failing beacon roots contract does not invalidate the block
    processor.processUnchecked(
        BEACON_ROOTS_ADDRESS, context, beaconRootsAddress, accessLocationTracker);
  }
}
```

`SystemCallProcessor.processUnchecked` and `execute` in
`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:123-198`:

```java
  public void processUnchecked(
      final Address callAddress,
      final BlockProcessingContext context,
      final Bytes inputData,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    execute(callAddress, context, inputData, accessLocationTracker)
        .ifPresentOrElse(
            frame -> {
              if (frame.getState() != MessageFrame.State.COMPLETED_SUCCESS) {
                LOG.warn(
                    "System call failed - haltReason: {}, address: {}",
                    frame.getExceptionalHaltReason().orElse(ExceptionalHaltReason.NONE),
                    callAddress);
              }
            },
            () -> LOG.warn("Invalid system call, no code at address {}", callAddress));
  }
```

Inside `execute(...)` (`:146-198`):
- **Empty / missing code**: `maybeContract == null || maybeContract.getCode().isEmpty()`
  (`:160-163`) returns `Optional.empty()`, `processUnchecked` logs
  `LOG.warn`, and no exception is thrown.
- **Revert / OOG / halt**: `frame.getState()` is `REVERT` or
  `EXCEPTIONAL_HALT`, so `execute` skips `systemCallUpdater.commit(); blockUpdater.commit();`
  (`:193-196`), `processUnchecked` logs `LOG.warn`, and returns normally.

Constants: `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` (`:55`),
`SYSTEM_ADDRESS = 0xff...fe` (`:65-66`). Note that `PraguePreExecutionProcessor`
(`PraguePreExecutionProcessor.java:32-66`) extends
`CancunPreExecutionProcessor` (`super.process(...)`) and likewise uses
`processUnchecked` for EIP-2935.

2026-12-13 behaviour: **tolerant** on revert, OOG/halt, and empty code
(remediated from May 2026 crash/reject).

### erigon

erigon's beacon-roots system call lives in
`vendor/erigon/execution/protocol/misc/eip4788.go:27-42`, invoked from
`Merge.Initialize` in
`vendor/erigon/execution/protocol/rules/merge/merge.go:473-477`:

```go
// vendor/erigon/execution/protocol/rules/merge/merge.go:473-477
	if config.IsCancun(header.Time) && header.ParentBeaconBlockRoot != nil {
		misc.ApplyBeaconRootEip4788(header.ParentBeaconBlockRoot, func(addr accounts.Address, data []byte) ([]byte, error) {
			return syscall(addr, data, state, header, false /* constCall */)
		}, tracer, vmContext)
	}

// vendor/erigon/execution/protocol/misc/eip4788.go:27-42
func ApplyBeaconRootEip4788(
	parentBeaconBlockRoot *common.Hash,
	syscall rules.SystemCall,
	tracer *tracing.Hooks,
	vmctx *tracing.VMContext,
) {
	tracer.EmitSystemCallStart(vmctx)
	if tracer != nil && tracer.OnSystemCallEnd != nil {
		defer tracer.OnSystemCallEnd()
	}

	_, err := syscall(params.BeaconRootsAddress, parentBeaconBlockRoot[:])
	if err != nil {
		log.Warn("Failed to call beacon roots contract", "err", err)
	}
}
```

The underlying `SysCallContract` / `sysCallContract` in
`vendor/erigon/execution/protocol/block_exec.go:248-323` uses
`SysCallGasLimit = uint64(30_000_000)` (`:52`; plus Amsterdam EIP-8037
state-gas reservoir `params.StateGasSystemMaxSstores` at `:302-306`),
`params.SystemAddress`, `value = 0`, `isFree = true`, and invokes
`evm.Call(...)` (`vendor/erigon/execution/vm/evm.go:292`).

- **Revert / OOG / halt**: `evm.Call` reverts its snapshot on error and
  returns `err != nil`; `ApplyBeaconRootEip4788` logs `log.Warn` and
  returns nothing (`Merge.Initialize` returns `nil`), so the block is
  accepted.
- **Empty / missing code**: `evm.Call` returns `err == nil` with empty
  output and no state change; block is accepted.

Constants at `vendor/erigon/execution/protocol/params/protocol.go:273-276`:
`SystemAddress = 0xff...fe`, `BeaconRootsAddress = 0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`.

2026-12-13 behaviour: **tolerant** (logs warning, continues) on revert,
OOG/halt, and empty code.

### evm2

`reth` replaced `revm` with `alloy-rs/evm2` v1.0.0; `reth`'s
`EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:61,173-175`)
delegates `apply_pre_execution_changes` directly to
`evm2::block::ethereum::EthBlockExecutor`, which invokes
`pre_execution_system_call_state_changes` in
`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:261-308`:

```rust
// vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:272-294
    if spec_id.enables(SpecId::CANCUN) {
        let parent_beacon_block_root = system_calls
            .parent_beacon_block_root
            .ok_or(BlockValidationError::MissingParentBeaconBlockRoot)?;

        if block_number == 0 {
            if !parent_beacon_block_root.is_zero() {
                return Err(BlockValidationError::CancunGenesisParentBeaconBlockRootNotZero {
                    parent_beacon_block_root,
                }
                .into());
            }
        } else {
            let _ = execute_system_call(
                evm,
                block_state,
                stream_state,
                on_state_update,
                BEACON_ROOTS_ADDRESS,
                parent_beacon_block_root.0.into(),
            )?;
        }
    }
```

And `execute_system_call` (`:450-480`) now explicitly exempts
`BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS` from
failure-on-revert/halt:

```rust
// vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:450-480
fn execute_system_call<T: EvmTypes>(
    evm: &mut Evm<'_, T>,
    block_state: &mut BlockState,
    stream_state: bool,
    on_state_update: &mut impl FnMut(StateUpdate),
    address: Address,
    data: Bytes,
) -> Result<TxResult<T>, BlockExecutionError> {
    let executed = evm.system_call(SystemTx::new(address, data)).map_err(map_handler_error)?;
    // History and beacon-root calls accept reverts and halts, unlike request-producing calls.
    if !executed.result().is_success()
        && !matches!(address, BEACON_ROOTS_ADDRESS | HISTORY_STORAGE_ADDRESS)
    {
        let reason = executed.result().stop;
        let _ = executed.discard();
        return Err(/* ... */);
    }
    let outcome = executed.detach();
    Ok(commit_detached_transaction(evm, block_state, stream_state, on_state_update, outcome))
}
```

In `vendor/evm2/crates/evm2/src/evm/system.rs:29-41, 124-200`,
`SystemTx::new` sets `caller = SYSTEM_ADDRESS` (`0xff...fe`) and
`gas_limit = SYSTEM_CALL_GAS_LIMIT` (`30_000_000`); `execute_system_call`
calls `self.state.prewarm(&system_contract_address)` (`:152`) and seeds
the EIP-8037 reservoir only when `EvmFeatures::EIP8037` is active (`:164-168`).

- **Revert / OOG / halt**: `Evm::system_call` catches EVM reverts and
  exceptional halts (`InstrStop::OutOfGas`, `InvalidOpcode`, `Revert`),
  rolls back the frame changes, and returns `Ok(ExecutedTx)` with
  `result().is_success() == false`. `execute_system_call` skips the
  error branch for `BEACON_ROOTS_ADDRESS`, detaches the empty state
  delta, and accepts the block. This is explicitly verified in `reth`'s
  unit test `system_call_failures_follow_contract_policy`
  (`vendor/reth/crates/ethereum/evm/src/execution.rs:480-519`), which
  deploys `REVERT` (`[PUSH0, PUSH0, REVERT]`) and `INVALID` at
  `BEACON_ROOTS_ADDRESS` and asserts `result.unwrap()` (whereas
  `WITHDRAWAL_REQUEST_ADDRESS` and `CONSOLIDATION_REQUEST_ADDRESS`
  assert `result.unwrap_err()`).
- **Empty / missing code**: `prepare_initial_frame`
  (`vendor/evm2/crates/evm2/src/ethereum/mod.rs:587-592`) loads empty
  bytecode without creating a missing non-value account, and
  `execute_initial_frame` completes with `is_success() == true` and no
  state changes; block is accepted.

*(Note: `vendor/evm2/crates/eest/src/execute.rs:495-504` — a standalone
EEST fixture-execution harness crate inside `evm2` — still has
`assert!(executed.result().is_success(), "pre-block system call failed: {address}");`,
which is a test-runner assertion and is not used by `reth`.)*

2026-12-13 behaviour: **tolerant** on revert, OOG/halt, and empty code
(remediated from May 2026 `revm` strict-reject).

### ethrex

ethrex's beacon-roots system call lives in
`vendor/ethrex/crates/vm/backends/levm/mod.rs:19258-19284`, invoked from
`prepare_block` at `:19531-19533`:

```rust
// prepare_block (vendor/ethrex/crates/vm/backends/levm/mod.rs:19531-19533)
        if block_header.parent_beacon_block_root.is_some() && fork >= Fork::Cancun {
            Self::beacon_root_contract_call(block_header, db, vm_type, crypto)?;
        }

// beacon_root_contract_call (vendor/ethrex/crates/vm/backends/levm/mod.rs:19258-19284)
    pub fn beacon_root_contract_call(
        block_header: &BlockHeader,
        db: &mut GeneralizedDatabase,
        vm_type: VMType,
        crypto: &dyn Crypto,
    ) -> Result<(), EvmError> {
        if let VMType::L2(_) = vm_type {
            return Err(EvmError::InvalidEVM(
                "beacon_root_contract_call should not be called for L2 VM".to_string(),
            ));
        }

        let beacon_root = block_header.parent_beacon_block_root.ok_or_else(|| {
            EvmError::Header("parent_beacon_block_root field is missing".to_string())
        })?;

        generic_system_contract_levm(
            block_header,
            Bytes::copy_from_slice(beacon_root.as_bytes()),
            db,
            BEACON_ROOTS_ADDRESS.address,
            SYSTEM_ADDRESS,
            vm_type,
            crypto,
        )?;
        Ok(())
    }
```

In `generic_system_contract_levm` (`:19543-19644`):
- `gas_limit` is `SYS_CALL_GAS_LIMIT = 30_000_000`
  (`vendor/ethrex/crates/vm/levm/src/constants.rs:21`), with intrinsic
  gas zeroed for `is_system_call: true`.
- The empty-code rejection guard at `:19604-19613` checks
  `PRAGUE_SYSTEM_CONTRACTS` (`WITHDRAWAL_REQUEST_PREDEPLOY_ADDRESS`,
  `CONSOLIDATION_REQUEST_PREDEPLOY_ADDRESS`) and
  `AMSTERDAM_REQUEST_PREDEPLOYS` (`vendor/ethrex/crates/vm/system_contracts.rs:91-102`).
  `BEACON_ROOTS_ADDRESS` is **not** in either list.
- `beacon_root_contract_call` discards the returned `ExecutionReport`
  via `?; Ok(())`, in deliberate contrast to `read_withdrawal_requests`
  (`:19369-19375`) and `dequeue_consolidation_requests` (`:19400-19406`),
  which match `TxResult::Revert` and return `Err(EvmError::SystemContractCallFailed(...))`.
- **Revert / OOG / halt**: `VM::execute()` (`vendor/ethrex/crates/vm/levm/src/vm.rs:3804, 4209, 4224, 6163-6189`)
  returns `Ok(ExecutionReport { result: TxResult::Revert(...), ... })`
  on `REVERT`, `OutOfGas`, and exceptional halts; `beacon_root_contract_call`
  ignores `report.result` and returns `Ok(())`.
- **Empty / missing code**: `VM::execute()` takes `is_simple_transfer_fast_path()`
  (`:2650-2670`) with `TxResult::Success` and no state changes; block is accepted.

2026-12-13 behaviour: **tolerant** (result not inspected) on revert,
OOG/halt, and empty code.

### nethermind

nethermind's beacon-roots system call lives in
`vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:14-86`,
invoked from `BlockProcessor.ApplyPreExecutionChanges`
(`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:254`):

```csharp
// BeaconBlockRootHandler.cs:63-82
    public void StoreBeaconRoot(Block block, IReleaseSpec spec, ITxTracer tracer)
    {
        (Address? toAddress, AccessList? accessList) = BeaconRootsAccessList(block, spec, includeStorageCells: false);

        if (toAddress is not null)
        {
            BlockHeader? header = block.Header;
            // EIP-8037 adds a state reservoir without reducing the 30M execution budget.
            // Retain the pre-fork intrinsic charge to avoid changing pre-Amsterdam consensus behavior.
            Transaction transaction = spec.IsEip8037Enabled
                ? new SystemCall { GasLimit = Eip8037Constants.SystemCallGasLimit }
                : new Transaction { GasLimit = LegacyGasLimit };
            transaction.Data = header.ParentBeaconBlockRoot.Bytes.ToArray();
            transaction.To = toAddress;
            transaction.SenderAddress = Address.SystemUser;
            transaction.AccessList = accessList;

            processor.Execute(transaction, tracer);
        }
    }
```

Key properties verified on the 2026-12-13 pin:
1. `processor.Execute(transaction, tracer)` (`SystemTransactionProcessor`
   in `vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/SystemTransactionProcessor.cs:59-67`)
   returns a `TransactionResult` that `StoreBeaconRoot` **does not inspect**.
   - **Revert / OOG / halt**: `ExecuteEvmCall` rolls back state changes
     and `FinalizeTransaction` returns `TransactionResult.Ok`; no
     exception is thrown and block processing continues.
   - **Empty / missing code**: `BeaconRootsAccessList` (`:36-39`)
     returns `(null, null)` if `!stateProvider.AccountExists(eip4788ContractAddress)`,
     skipping `processor.Execute` entirely; if the account exists with
     empty code, `TransactionProcessorBase` routes through
     `ExecuteSimpleTransfer` (`TransactionProcessor.cs:362-365`) with
     zero value (no-op). Block is accepted in both cases.
2. `HistoryBufferLength = 8191` (`BeaconBlockRootHandler.cs:25`)
   matches the bytecode's `62001fff` constant, and
   `Eip4788Constants.BeaconRootsAddress` (`Nethermind.Core/Eip4788Constants.cs:19`)
   matches `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`.

2026-12-13 behaviour: **tolerant** (return value ignored) on revert,
OOG/halt, and empty/missing code.

## Cross-reference table

Hypotheses on rows; clients on columns (verified on 2026-12-13 pins).

| Hypothesis                                              | geth                                                      | besu                                                                | erigon                                    | evm2 (reth)                                                     | ethrex                                                   | nethermind                                                          |
|---------------------------------------------------------|-----------------------------------------------------------|---------------------------------------------------------------------|-------------------------------------------|-----------------------------------------------------------------|----------------------------------------------------------|---------------------------------------------------------------------|
| H1: bytecode identity                                   | `params.BeaconRootsCode`                                  | genesis-deployed                                                    | alloc specs (`3373fff...0500`)            | `BEACON_ROOTS_CODE`                                             | genesis spec (`3373fff...0500`)                          | genesis spec                                                        |
| H2: address `0x000F3df...02`                            | `params.BeaconRootsAddress`                               | `BEACON_ROOTS_ADDRESS`                                              | `params.BeaconRootsAddress`               | `BEACON_ROOTS_ADDRESS`                                          | `BEACON_ROOTS_ADDRESS.address`                           | `Eip4788Constants.BeaconRootsAddress`                               |
| H3: sender `0xff...fe`                                  | `params.SystemAddress`                                    | `SystemCallProcessor.SYSTEM_ADDRESS`                                | `params.SystemAddress`                    | `SYSTEM_ADDRESS`                                                | `SYSTEM_ADDRESS`                                         | `Address.SystemUser`                                                |
| H4: gas limit 30M                                       | `30_000_000` (+ EIP-8037 state budget at Amsterdam+)      | `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` (+ EIP-8037 reservoir)        | `SysCallGasLimit = 30_000_000` (+ EIP-8037) | `SYSTEM_CALL_GAS_LIMIT = 30_000_000` (+ EIP-8037 reservoir)     | `SYS_CALL_GAS_LIMIT = 30_000_000`                        | `LegacyGasLimit = 30_000_000UL` (`SystemCall` at EIP-8037)          |
| H5: 32-byte raw root calldata                           | `beaconRoot[:]`                                           | `currentBlockHeader.getParentBeaconBlockRoot()`                     | `parentBeaconBlockRoot[:]`                | `parent_beacon_block_root.0.into()`                             | `beacon_root.as_bytes()`                                 | `header.ParentBeaconBlockRoot.Bytes.ToArray()`                      |
| H6: gate (Cancun + non-genesis + parent_beacon set)     | `beaconRoot != nil` in `PreExecution`                     | `CancunPreExecutionProcessor` + `getParentBeaconBlockRoot()`        | `IsCancun && ParentBeaconBlockRoot != nil` | `SpecId::CANCUN && block_number != 0` (+ zero check at genesis) | `parent_beacon_block_root.is_some() && fork >= Cancun`   | `IsBeaconBlockRootAvailable && !IsGenesis && != null`               |
| **H7: revert / OOG / halt handling**                    | **tolerant: `err` ignored (`_, _, err := evm.Call`)**     | **tolerant (remediated): `processUnchecked` logs warn, continues**  | **tolerant: `log.Warn` + continue**       | **tolerant (remediated): `BEACON_ROOTS_ADDRESS` exempted**      | **tolerant: `report.result` discarded via `?; Ok(())`**  | **tolerant: `processor.Execute` return value ignored**              |
| H7b: empty / missing code handling                      | tolerant: no-op (`Exist` / `len(code)==0`)                | tolerant: `Optional.empty()` → `LOG.warn`                           | tolerant: `err == nil`, no-op             | tolerant: empty code succeeds, no-op                            | tolerant: fast-path `TxResult::Success`, not in error list | tolerant: `!AccountExists` skips; empty code → no-op                |
| H8: `HISTORY_BUFFER_LENGTH = 8191`                      | bytecode only                                             | bytecode only                                                       | bytecode only                             | bytecode only                                                   | bytecode only                                            | bytecode + `HistoryBufferLength = 8191` C# const (matches)          |
| H9: pre-warm `BEACON_ROOTS_ADDRESS` access list           | `AddAddressToAccessList(BeaconRootsAddress)`              | `accessLocationTracker` / frame warming                             | `evm.Call` / `MarkAddressAccess`          | `self.state.prewarm(&system_contract_address)`                  | `VM::new` warms `tx.to`                                  | `AccessList` with `eip4788ContractAddress`                          |
| H10: Osaka delta                                        | none                                                      | none                                                                | none                                      | none                                                            | none                                                     | none                                                                |

## Empirical tests

### Probe verification (2026-12-14)

- `python3 items/086/fixture/gen_fixture.py` ran cleanly (exit 0) and
  emits the canonical `item86_cancun_4788_revert_halt_handling` fixture
  matching `items/086/fixture/test_4788_revert.json`.
- Offline `go run` / `cargo test --offline` inside the sandbox could not
  link external module dependencies (read-only Go module cache / missing
  offline Cargo index for `evm2-cli`), so live client binaries were not
  re-executed on the 2026-12-13 pins; instead, 2026-12-13 behaviour is
  established from direct source inspection (plus `reth`'s in-tree unit
  test `system_call_failures_follow_contract_policy` at
  `vendor/reth/crates/ethereum/evm/src/execution.rs:480-519`).

### Test T1.1 (historical May 2026 live fixture): REVERT-bytecode probe (`items/086/fixture/test_4788_revert.json`)

- **Pre-state**: `Cancun` genesis with `BEACON_ROOTS_ADDRESS`
  (`0x000f3df6d732807ef1319fb7b8bb8522d0beac02`) deployed with `nonce: 1`,
  `balance: 0`, and single-byte `REVERT` (`0xFD`) runtime code.
- **Trigger**: Block 1 (minimal empty Cancun block with
  `parentBeaconBlockRoot = 0x00...00`). Fixture sets
  `expectException: BlockException.SYSTEM_CONTRACT_CALL_FAILED`.

Historical May 2026 live results (reproduced 2026-05-02, re-verified
2026-05-08 with `geth-evm blocktest`, where `pass: false` meant geth
accepted the block):

| Client         | May 2026 result          | 2026-12-13 source expectation                                                                       |
|----------------|--------------------------|-----------------------------------------------------------------------------------------------------|
| **geth**       | **FAIL** (accepts)       | Accepts (`err` ignored at `state_processor.go:423-426`)                                             |
| **erigon**     | **FAIL** (accepts)       | Accepts (`log.Warn` + continue at `eip4788.go:38-41`)                                               |
| **ethrex**     | **FAIL** (accepts)       | Accepts (`report.result` discarded at `levm/mod.rs:19274-19283`)                                    |
| **nethermind** | Accepts                  | Accepts (`processor.Execute` return ignored at `BeaconBlockRootHandler.cs:80`)                      |
| **reth**       | **PASS** (rejects, revm) | **Accepts** (`evm2` exempts `BEACON_ROOTS_ADDRESS` at `execution.rs:460-462`)                       |
| **besu**       | **CRASHES** (`RuntimeException`) | **Accepts** (`CancunPreExecutionProcessor.java:50` uses `processUnchecked`)               |

### Test T1.2: ring-buffer aliasing on canonical bytecode

- **Pre-state**: Canonical `BEACON_ROOTS_CODE` at `BEACON_ROOTS_ADDRESS`.
- **Trigger**: Block `N` at timestamp `t_N`, block `M` at
  `t_M = t_N + 8191 * k` (`k >= 1`), then user-path query at block `M+1`
  for `t_N` (must `REVERT`) and `t_M` (must return `beacon_root(t_M)`).
- **Expected**: All six clients agree (no divergence).

### Test T1.3: uninitialized-slot probe

- **Pre-state**: Fresh Cancun genesis with canonical bytecode.
- **Trigger**: Block 1 user-path query for any non-genesis timestamp
  other than the preceding block's timestamp.
- **Expected**: All six clients `REVERT` identically.

### Test T1.4: exact boundary query

- **Pre-state**: Canonical `BEACON_ROOTS_CODE`.
- **Trigger**: User-path query for `t == block.timestamp` (written at
  start of block `N` by `set()`) vs. `t == block.timestamp + 1`
  (unwritten).
- **Expected**: All six clients return `parent_beacon_block_root` for
  `t == block.timestamp` and `REVERT` for `t == block.timestamp + 1`.
  No divergence.

### Test T2.1: empty-code / missing-account probe

- **Pre-state**: Genesis where `BEACON_ROOTS_ADDRESS` either has empty
  code (`code: 0x`, `nonce: 1`) or does not exist in state.
- **Trigger**: Block 1 (minimal Cancun block).
- **Expected (2026-12-13)**: All six clients (`geth`, `besu`, `erigon`,
  `reth`/`evm2`, `ethrex`, `nethermind`) perform no state mutations and
  **accept the block** (`besu` emits a `WARN` log). No consensus fork.

### Test T2.3: OOG / INVALID halt probe

- **Pre-state**: Genesis where `BEACON_ROOTS_ADDRESS` contains `0xFE`
  (`INVALID`) or an infinite `JUMPDEST PUSH1 0x00 JUMP` loop (>30M gas).
- **Trigger**: Block 1 (minimal Cancun block).
- **Expected (2026-12-13)**: All six clients roll back any partial
  call state and **accept the block**. (Previously in May 2026, `besu`
  crashed and `reth`/`revm` rejected.)

### Test T3.1: system-call access-list pre-warming

- **Pre-state**: Canonical `BEACON_ROOTS_CODE`.
- **Trigger**: Block 1 runs EIP-4788 system call; its system-call
  execution frame starts with `BEACON_ROOTS_ADDRESS` pre-warmed.
- **Expected**: All six pre-warm `BEACON_ROOTS_ADDRESS` for the system
  call frame. No divergence.

### Test N1: zero-root system call

- **Pre-state**: Canonical `BEACON_ROOTS_CODE`.
- **Trigger**: Post-Cancun block with `parent_beacon_block_root = 0x00...00`.
- **Expected**: All six write `0` to `timestamp % 8191 + 8191` and
  `timestamp` to `timestamp % 8191`. No divergence.

### Test N2: pre-Cancun block with no `parent_beacon_block_root`

- **Pre-state**: Pre-Cancun block.
- **Trigger**: Standard Shanghai/pre-Cancun block.
- **Expected**: All six skip the EIP-4788 system call. No divergence.

## Conclusion

The EIP-4788 beacon-roots system-call halt-handling divergence
confirmed in May 2026 (`impact: custom-chain`, `splits: [besu, erigon,
ethrex, geth, nethermind]`) has been **completely remediated upstream**
on the **2026-12-13** client pins:

- **besu** (`CancunPreExecutionProcessor.java:49-51`) switched from
  `SystemCallProcessor.process` (which threw an uncaught
  `RuntimeException`) to `SystemCallProcessor.processUnchecked`, logging
  a warning and accepting the block when `BEACON_ROOTS_ADDRESS` reverts,
  halts, or has no code.
- **reth / evm2** (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:459-462`
  and `vendor/reth/crates/ethereum/evm/src/execution.rs:480-519`)
  explicitly exempts `BEACON_ROOTS_ADDRESS` and `HISTORY_STORAGE_ADDRESS`
  from system-call failure rejection, accepting blocks when
  `BEACON_ROOTS_ADDRESS` reverts or halts.
- **geth, erigon, ethrex, and nethermind** remain tolerant across
  revert, OOG/halt, and empty/missing code.

All six clients now exhibit identical consensus behaviour across
canonical bytecode, `REVERT`, `OutOfGas`/`INVALID`, and empty/missing
code at `BEACON_ROOTS_ADDRESS`. Zero active splitters remain; the item
is marked `remediated: true` with historical `impact: custom-chain` and
`splits: [besu, erigon, ethrex, geth, nethermind]` preserved.
