---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [86, 90, 105, 106]
eips: [EIP-7002, EIP-7251, EIP-7685, EIP-8282]
splits: [reth]
# main_md_summary: reth/evm2 omits empty-code pre-check on EIP-7002/7251/8282 request system calls (geth fixed; 1-vs-5 flip)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 107: EIP-7002/7251/8282 request system calls — empty-code check flip

## Summary

Post-Prague blocks invoke end-of-block system calls from `SYSTEM_ADDRESS` (`0xfffffffffffffffffffffffffffffffffffffffe`) to dequeue EIP-7685 execution requests; Amsterdam (EIP-8282) extends the same pattern with two builder request predeploys:

- **EIP-7002 (`0x01`)**: `0x00000961Ef480Eb55e80D19ad83579A64c007002` — 76 B/record (`source_address(20) || validator_pubkey(48) || amount(8 LE)`).
- **EIP-7251 (`0x02`)**: `0x0000BBdDc7CE488642fb579F8B00f3a590007251` — 116 B/record (`source_address(20) || source_pubkey(48) || target_pubkey(48)`).
- **EIP-8282 deposit (`0x03`, Amsterdam)**: `0x0000bFF46984e3725691FA540a8C7589300D8282` — 184 B/record (`pubkey(48) || withdrawal_credentials(32) || amount(8 LE) || signature(96)`).
- **EIP-8282 exit (`0x04`, Amsterdam)**: `0x000064D678505ad48F8cCb093BC65613800E8282` — 68 B/record (`source_address(20) || pubkey(48)`).

All three specs normatively mandate that **both** empty code at the contract address and any system-call failure invalidate the block (`vendor/EIPs/EIPS/eip-7002.md:160-161`, `eip-7251.md:157-158`, `eip-8282.md:61,101`). Returned bytes are prefixed with their 1-byte type and committed into `header.requests_hash` per `eip-7685.md:52-70`.

**2026-12-13 re-audit result — complete 1-vs-5 flip (`[geth]` → `[reth]`):**

1. **Historical gap closed in geth**: On the 2026-05-08 pins (`v1.17.2-107`), `geth` was the sole dissenter (`splits: [geth]`) because `processRequestsSystemCall` lacked an empty-code pre-check. On `v1.17.11-40`, `geth` added `if evm.StateDB.GetCodeSize(addr) == 0` at `core/state_processor.go:507-509`, covering all four request contracts (7002, 7251, and both 8282 predeploys). Confirmed live via `items/107/probe/check_empty_request_contracts.go`.
2. **New sole dissenter — `reth` / `evm2` (`splits: [reth]`)**: Following `reth`'s migration from `revm` to `evm2` (`v1.0.0`), `evm2::block::ethereum::execution::post_execution_system_call_state_changes` (`execution.rs:381-448`) and `execute_system_call` (`execution.rs:450-480`) **deliberately omit** the empty-code check on all four request contracts. `Evm::system_call` treats a missing-code target as a successful no-op (`system.rs:6-7, 374-389`), codified by unit test `request_contract_without_code_produces_no_requests` (`block/ethereum/tests.rs:220-231`). `reth`'s `EthBlockExecutor` (`executor.rs:61, 224-229`) and `EthBeaconConsensus` (`validation.rs:124-135`) add no empty-code guard. Crucially, `evm2`'s EEST test runner patches around this out-of-band (`crates/eest/src/blockchaintest/execute.rs:680-706`), and `reth`'s `ef-tests` skips fixtures lacking 7002/7251 code (`blockchain_test.rs:161-168, 221`) — masking the production divergence from spec test suites.
3. **All other surfaces agree 6-of-6**: system-call parameters (H1), type-byte prepend and ascending ordering `0x00..0x04` (H2), empty-output exclusion from `requests_hash` (H3), strict block rejection on REVERT/OOG/INVALID across all four contracts (H4), uniform non-validation of 76/116/184/68-byte record multiples (H5), and verbatim LE byte-order forwarding (H6).

Impact remains `synthetic-state`: canonical mainnet predeploys 7002/7251 before Prague and mandates deploying 8282 via EIP-7997 before Amsterdam activation (none of the canonical bytecodes contain `SELFDESTRUCT`). Any synthetic state or misconfigured custom Prague/Amsterdam chain omitting any of the four predeploys will fork `reth` away from the other five clients.

## Question

Across all six clients on the 2026-12-13 pins (covering Prague EIP-7002/7251 and Amsterdam EIP-8282):

1. Do all six reject blocks when any active request system contract (`0x01`–`0x04`) has empty code (`codeSize == 0`), whether absent or balance-only?
2. Do all six strictly invalidate blocks on system-call `REVERT`, OOG, or exceptional halt across all four request contracts?
3. Do all six agree on system-call parameters, ascending type-byte prefixing (`0x00..0x04`), empty-output exclusion, opaque byte-layout forwarding (no 76/116/184/68-byte multiple check), and LE amount preservation?

## Hypotheses

- **H1 (invocation params):** All six call each active request contract from `SYSTEM_ADDRESS` with `30_000_000` execution gas (plus Amsterdam EIP-8037 state-gas reservoir), `value = 0`, `gas_price = 0`, and empty calldata.
- **H2 (type prefix & ordering):** All six prepend `0x01`, `0x02`, `0x03`, `0x04` in strict ascending order after deposits (`0x00`).
- **H3 (empty output skip):** All six omit zero-length return payloads from the EIP-7685 `requests_hash` commitment (`sha256("")` when all are empty).
- **H4 (strict on revert/halt):** All six invalidate the block on `REVERT`, OOG, or `INVALID` for all four request contracts (contrast with EIP-4788/2935 tolerance splits in #86/#90).
- **H5 (output length validation):** Do any clients enforce record-size alignment (`len % 76/116/184/68 == 0`) during block execution, or is opaque forwarding uniform?
- **H6 (byte-order preservation):** All six forward returned bytes verbatim without altering LE `amount` encodings.
- **H7 (empty-code pre-check — primary divergence surface):** After geth's fix and reth's migration to `evm2`, do all six enforce `codeSize > 0` before/during request system calls in production block execution?

## Findings

H1–H4 and H6 hold 6-of-6. H5 is uniformly unvalidated across all six production executors (opaque forwarding → no EL-EL divergence). **H7 diverges 5-vs-1 (`splits: [reth]`)**: geth, besu, erigon, ethrex, and nethermind reject empty code on all four request contracts; `evm2`/`reth` accepts it as a no-op in production and checks it only in test harnesses.

### geth

`vendor/go-ethereum/core/state_processor.go:200-238, 471-552` (also invoked by parallel execution at `core/state_processor_parallel.go:313`):

```go
// core/state_processor.go:506-510, 537-551
func processRequestsSystemCall(requests *[][]byte, rules params.Rules, evm *vm.EVM, requestType byte, addr common.Address, blockAccessIndex uint32, blockAccessList *bal.ConstructionBlockAccessList) error {
	if evm.StateDB.GetCodeSize(addr) == 0 {
		return fmt.Errorf("empty system contract: no code at %v", addr)
	}
...
	if err != nil {
		return fmt.Errorf("system call failed to execute: %v", err)
	}
	if rules.IsAmsterdam {
		blockAccessList.Merge(bal)
	}
	if len(ret) == 0 {
		return nil // skip empty output
	}
	requestsData := make([]byte, len(ret)+1)
	requestsData[0] = requestType
	copy(requestsData[1:], ret)
	*requests = append(*requests, requestsData)
	return nil
}
```

- **Empty-code pre-check (H7) — FIXED:** `GetCodeSize(addr) == 0` rejects both absent and balance-only empty-code accounts across `ProcessWithdrawalQueue` (`0x01`, line 472), `ProcessConsolidationQueue` (`0x02`, line 478), `ProcessBuilderDepositQueue` (`0x03`, line 484), and `ProcessBuilderExitQueue` (`0x04`, line 490). Addresses match spec in `params/protocol_params.go:260-271`.
- **H1–H6:** `systemCallGasBudget` supplies 30M execution gas (+ Amsterdam EIP-8037 state reservoir, `state_processor.go:383-395`), `From = params.SystemAddress`, empty `Data`, zero fees/value. Any `err != nil` fails the block (line 537). `len(ret) == 0` is skipped (line 543) and `types.CalcRequestsHash` (`core/types/block.go:514-526`) skips `len(item) <= 1`. No length-multiple check on `ret`.

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/requests/MainnetRequestsProcessor.java:21-70` registers `WITHDRAWAL` (`0x01`) and `CONSOLIDATION` (`0x02`) for Prague, and `amsterdamRequestsProcessors` adds `BUILDER_DEPOSIT` (`0x03`) and `BUILDER_EXIT` (`0x04`), all via `SystemCallRequestProcessor` (`SystemCallRequestProcessor.java:50-61`) using canonical defaults in `RequestContractAddresses.java:24-38`.

```java
// systemcall/SystemCallProcessor.java:88-98, 159-163
final MessageFrame frame =
    execute(callAddress, context, inputData, accessLocationTracker)
        .orElseThrow(
            () -> new SystemCallNoCodeAtAddressException(
                "Invalid system call, no code at address " + callAddress));
if (frame.getState() == MessageFrame.State.COMPLETED_SUCCESS) {
  return frame.getOutputData();
}
// ... throws RuntimeException(...) on any revert/halt/OOG
```

In `execute()` (`SystemCallProcessor.java:159-163`), `maybeContract == null || maybeContract.getCode().isEmpty()` returns `Optional.empty()`, causing `process()` to throw `SystemCallNoCodeAtAddressException`. `AbstractBlockProcessor.java:417-437` catches `Exception`, resets world state, and rejects the block.

- **Empty-code pre-check (H7):** Strict on all four contracts.
- **H1–H6:** `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` (+ Amsterdam state-gas reservoir, `SystemCallProcessor.java:55-62, 234-255`), `SYSTEM_ADDRESS`, empty `Bytes.EMPTY` input. `RequestProcessorCoordinator` uses `ImmutableSortedMap.naturalOrder()` on `RequestType` (`0x00..0x04`, `RequestType.java:18-28`). `BodyValidation.requestsHash` (`BodyValidation.java:81-92`) skips `!request.getData().isEmpty()` and hashes opaquely without length-multiple validation.

### erigon

`vendor/erigon/execution/protocol/misc/eip7002.go:30-48`, `eip7251.go:30-48`, and `eip8282.go:46-85` share an identical strict pattern, invoked in ascending order by `execution/protocol/rules/merge/merge.go:237-276` (with `config.IsAmsterdam(header.Time)` gating EIP-8282 at line 252):

```go
// execution/protocol/misc/eip8282.go:46-63 (identical to eip7002.go:30-47, eip7251.go:30-47, eip8282.go:67-84)
func DequeueBuilderDepositRequests(syscall rules.SystemCall, state *state.TransactionState, builderDepositAddress accounts.Address) (*types.FlatRequest, error) {
	codeSize, err := state.GetCodeSize(builderDepositAddress)
	if err != nil {
		return nil, err
	}
	if codeSize == 0 {
		return nil, fmt.Errorf("[EIP-8282] Syscall failure: Empty Code at BuilderDepositAddress=%x", builderDepositAddress)
	}
	res, err := syscall(builderDepositAddress, nil)
	if err != nil {
		return nil, fmt.Errorf("[EIP-8282] Unprecedented Syscall failure: BuilderDepositAddress=%x error=%s", builderDepositAddress, err.Error())
	}
	if res != nil {
		return &types.FlatRequest{Type: types.BuilderDepositRequestType, RequestData: slices.Clone(res)}, nil
	}
	return nil, nil
}
```

- **Empty-code pre-check (H7):** Explicit `codeSize == 0` error on all four request contracts; `merge.go:238-266` aborts `Finalize` and rejects the block. Addresses match in `execution/protocol/params/protocol.go:282-304`.
- **H1–H6:** `sysCallContract` (`execution/protocol/block_exec.go:52, 273-323`) runs from `params.SystemAddress` with `SysCallGasLimit = 30_000_000` (+ Amsterdam EIP-8037 state reservoir). `FlatRequests.Hash()` (`execution/types/eip7685_requests.go:60-77`) skips `len(req.RequestData) == 0` and hashes `Type || RequestData` opaquely without length-multiple checks.

### evm2

`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:381-480` implements the post-execution request system calls used directly by `reth`'s `EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:61, 97-103, 216-229`):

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
        return Err(match address {
            WITHDRAWAL_REQUEST_ADDRESS => BlockValidationError::WithdrawalRequestsContractCall { ... },
            CONSOLIDATION_REQUEST_ADDRESS => BlockValidationError::ConsolidationRequestsContractCall { ... },
            _ => BlockValidationError::other(SystemCallFailed { address, reason }),
        }.into());
    }
    let outcome = executed.detach();
    Ok(commit_detached_transaction(evm, block_state, stream_state, on_state_update, outcome))
}
```

- **Empty-code pre-check (H7) — MISSING (SOLE DISSENTER, `splits: [reth]`):**
  - `post_execution_system_call_state_changes` (`execution.rs:381-448`) calls `execute_system_call` for `WITHDRAWAL_REQUEST_ADDRESS`, `CONSOLIDATION_REQUEST_ADDRESS` (Prague+), and `BUILDER_DEPOSIT_REQUEST_ADDRESS`, `BUILDER_EXIT_REQUEST_ADDRESS` (Amsterdam+, addresses match spec in `evm/system.rs:47-60`). Neither function checks whether the target has code.
  - `Evm::system_call` (`vendor/evm2/crates/evm2/src/evm/system.rs:6-7, 124-200`) explicitly defines calling a codeless address as a successful no-op (*"Calling an address without code succeeds as an empty call and produces no state changes"*, verified by `system_call_to_missing_code_is_noop` at `system.rs:374-389`).
  - `vendor/evm2/crates/evm2/src/block/ethereum/tests.rs:220-231` (`request_contract_without_code_produces_no_requests`) explicitly tests that `EthBlockExecutor::finish()` returns `Ok` with empty `requests` when 7002 and 7251 have no code.
  - `reth` performs no compensating check in `EthBlockExecutor` (`vendor/reth/crates/ethereum/evm/src/executor.rs:216-229`) or `EthBeaconConsensus` (`vendor/reth/crates/ethereum/consensus/src/validation.rs:124-135`, which checks only `requests_hash`).
  - **Harness masking:** `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:680-706` inserts an explicit pre-check over all four request addresses *only* inside the EEST runner (`// A request system contract without code makes the block invalid (execution-specs SYSTEM_CONTRACT_EMPTY); the executor runs the call as a no-op.`), and `vendor/reth/testing/ef-tests/src/cases/blockchain_test.rs:158-168, 221` skips Prague fixtures lacking 7002/7251 code (`lacks_request_contracts`).
- **H1–H6:** `SystemTx::default()` uses `SYSTEM_ADDRESS` and `SYSTEM_CALL_GAS_LIMIT = 30_000_000` (+ Amsterdam EIP-8037 reservoir, `system.rs:164-171`). Reverts, OOG, and halts all have `!is_success()` and reject the block for all four contracts (`execution.rs:460-477`). Outputs are forwarded opaquely via `requests.push_request_with_type` without length validation.

### ethrex

`vendor/ethrex/crates/vm/backends/levm/mod.rs:19347-19469, 19543-19738` and `crates/vm/system_contracts.rs:35-102`:

```rust
// crates/vm/backends/levm/mod.rs:19604-19613
if PRAGUE_SYSTEM_CONTRACTS
    .iter()
    .chain(AMSTERDAM_REQUEST_PREDEPLOYS.iter())
    .any(|contract| contract.address == contract_address)
    && db.get_account_code(contract_address)?.is_empty()
{
    return Err(EvmError::SystemContractCallFailed(format!(
        "System contract: {contract_address} has no code after deployment"
    )));
};
```

- **Empty-code pre-check (H7):** Explicit check inside `generic_system_contract_levm` covers both `PRAGUE_SYSTEM_CONTRACTS` (7002, 7251) and `AMSTERDAM_REQUEST_PREDEPLOYS` (8282 deposit, exit), defined with canonical addresses at `system_contracts.rs:35-73, 91-102`.
- **H1–H6:** `generic_system_contract_levm` runs with `origin = SYSTEM_ADDRESS`, `gas_limit = SYS_CALL_GAS_LIMIT` (30M), zero fees/value (`levm/mod.rs:19554-19583`). All four wrappers (`read_withdrawal_requests`, `dequeue_consolidation_requests`, `read_builder_deposit_requests`, `dequeue_builder_exit_requests`) match `TxResult::Revert(vm_error)` — which covers REVERT, OOG, INVALID, and all halts (`crates/vm/levm/src/errors.rs:279-282`) — and fail the block with `EvmError::SystemContractCallFailed`. `finish_all_requests_levm` (`levm/mod.rs:19700-19722`) and `Requests::encode` / `compute_requests_hash` (`crates/common/types/requests.rs:75-96, 259-268`) prepend `0x01..0x04` opaquely, skip `len <= 1`, and perform no length-multiple check.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:48-86, 148-192, 296-322`:

```csharp
// ExecutionRequestsProcessor.cs:296-322
private void ReadRequests(Block block, IWorldState state, Address contractAddress, ref ArrayPoolListRef<byte[]> requests,
    Transaction systemTx, ExecutionRequestType type, string contractEmptyError, string contractFailedError)
{
    if (!state.HasCode(contractAddress))
    {
        throw new InvalidBlockException(block, contractEmptyError);
    }
    CallOutputTracer tracer = new();
    _transactionProcessor.Execute(systemTx, tracer);
    if (tracer.StatusCode == StatusCode.Failure)
    {
        throw new InvalidBlockException(block, contractFailedError);
    }
    if (tracer.ReturnValue is null || tracer.ReturnValue.Length == 0)
    {
        return;
    }
    byte[] buffer = new byte[tracer.ReturnValue.Length + 1];
    buffer[0] = (byte)type;
    tracer.ReturnValue.AsSpan().CopyTo(buffer.AsSpan(1));
    requests.Add(buffer);
}
```

- **Empty-code pre-check (H7):** `!state.HasCode(contractAddress)` checks `CodeHash != Keccak.OfAnEmptyString.ValueHash256` (`Nethermind.Core/Account.cs:136`) and throws `InvalidBlockException` with distinct messages (`BlockErrorMessages.cs:153-175`) across all four contracts (7002, 7251, and under `spec.BuilderRequestsEnabled`, both EIP-8282 contracts; canonical addresses in `Eip7002Constants.cs:14`, `Eip7251Constants.cs:14`, `Eip8282Constants.cs:19-22`).
- **H1–H6:** All four `SystemCall` templates use `Address.SystemUser`, `Value = 0`, `GasPrice = 0`, `Data = []`, `GasLimit = Eip8037Constants.SystemCallGasLimit` (30M base + EIP-8037 state reservoir, `Eip8037Constants.cs:19-22`). `CallOutputTracer.MarkAsFailed` sets `StatusCode.Failure` on REVERT, OOG, and all halts (`CallOutputTracer.cs:37-46`), throwing `InvalidBlockException`. `ReadRequests` forwards bytes opaquely without length-multiple checks (`ExecutionRequestExtensions.DecodeFlatRequests` checks multiples at line 206 only in `Nethermind.Stateless.Executor/IO/NewPayloadRequest.cs:74`, not block execution). `CalculateHashFromFlatEncodedRequests` (`ExecutionRequestExtensions.cs:34-50`) skips `Length <= 1`.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|
| **H1: syscall params** (SYS_ADDR, 30M + 8037 res., val=0, data=`""`) | ✓ `state_processor.go:516-529` | ✓ `SystemCallProcessor.java:234-255` | ✓ `block_exec.go:274-321` | ✓ `system.rs:77-95,150-180` | ✓ `levm/mod.rs:19554-19583` | ✓ `ExecutionRequestsProcessor.cs:48-86` |
| **H2: type prefix & order (`0x00..0x04`)** | ✓ `state_processor.go:216-238` | ✓ `RequestType.java:18-28` | ✓ `merge.go:226-270` | ✓ `execution.rs:393-445` | ✓ `levm/mod.rs:19673-19721` | ✓ `ExecutionRequestsProcessor.cs:156-182` |
| **H3: empty output skipped in hash** | ✓ `len(ret) == 0` | ✓ `!getData().isEmpty()` | ✓ `len(RequestData) == 0` | ✓ `push_request_with_type` | ✓ `request_bytes.len() > 1` | ✓ `ReturnValue.Length == 0` |
| **H4: strict on REVERT / OOG / INVALID (all 4)** | ✓ wrapped err | ✓ `RuntimeException` | ✓ explicit err | ✓ `BlockValidationError` | ✓ `SystemContractCallFailed` | ✓ `InvalidBlockException` |
| **H5: output length multiple check (76/116/184/68)** | ✗ none (opaque) | ✗ none (opaque) | ✗ none (opaque) | ✗ none (opaque) | ✗ none (opaque) | ✗ none in exec (opaque) |
| **H6: LE byte-order preserved** | ✓ raw copy | ✓ raw `Bytes` | ✓ `slices.Clone` | ✓ raw `iter().copied()` | ✓ raw `Vec<u8>` | ✓ `AsSpan().CopyTo` |
| **H7: empty-code pre-check (7002/7251/8282)** | ✓ **FIXED** (`GetCodeSize == 0`) | ✓ `SystemCallNoCodeAtAddressException` | ✓ `codeSize == 0` | **✗ NONE in prod** (EEST harness only) | ✓ `PRAGUE_SYSTEM_CONTRACTS` + `AMSTERDAM_REQUEST_PREDEPLOYS` | ✓ `!state.HasCode(addr)` |

### Historical shift vs. #86 (4788) and #90 (2935)

- **2026-05-08 (`v1.17.2-107` / `revm`):** `splits: [geth]` — geth lacked the empty-code check on 7002/7251 while erigon, besu, nethermind, and ethrex enforced it.
- **2026-12-13 (`v1.17.11-40` / `evm2 v1.0.0`):** `splits: [reth]` — geth closed its gap across 7002/7251/8282; `evm2`'s production executor deliberately omits the check for all four contracts and relies on `eest`'s runner wrapper (`execute.rs:680-706`). Unlike EIP-4788 (#86) and EIP-2935 (#90), all six remain uniformly strict on `REVERT`/OOG/halt for 7002/7251/8282.

## Empirical tests

### Executable F-vectors

- **F1 (Prague, EIP-7002 empty code — absent account):**
  - *Pre-state*: Prague active at genesis; `0x0000BBdDc7CE488642fb579F8B00f3a590007251` deployed with `0x00` (`STOP`); `0x00000961Ef480Eb55e80D19ad83579A64c007002` absent (`codeSize = 0`).
  - *Trigger*: Block 1 with zero transactions, `header.requests_hash = 0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` (`sha256("")`).
  - *Per-client expected outcome*: **geth, besu, erigon, ethrex, nethermind** REJECT the block (empty system contract error). **reth (`evm2`)** ACCEPTS the block (system call is a no-op, empty requests hash matches).
  - *Divergence claim*: 5-vs-1 block validity split (`splits: [reth]`).
- **F2 (Prague, EIP-7251 empty code — balance-only EOA):**
  - *Pre-state*: Prague active; `0x00000961Ef480Eb55e80D19ad83579A64c007002` deployed with `0x00`; `0x0000BBdDc7CE488642fb579F8B00f3a590007251` has `balance = 1 wei`, `code = 0x`.
  - *Trigger*: Block 1 with zero transactions, `header.requests_hash = EMPTY_REQUESTS_HASH`.
  - *Per-client expected outcome*: **geth, besu, erigon, ethrex, nethermind** REJECT (`GetCodeSize == 0` / `code.isEmpty()` / `!HasCode`). **reth (`evm2`)** ACCEPTS.
  - *Divergence claim*: 5-vs-1 block validity split even when the account exists in state with non-zero balance.
- **F3 (Amsterdam, EIP-8282 builder deposit `0x03` or builder exit `0x04` empty code):**
  - *Pre-state*: Amsterdam active; 7002 (`0x01`), 7251 (`0x02`), and one of the two 8282 predeploys deployed with `0x00`; the other 8282 address (`0x0000bFF46984e3725691FA540a8C7589300D8282` or `0x000064D678505ad48F8cCb093BC65613800E8282`) has `code = 0x`.
  - *Trigger*: Block 1 with zero transactions, `header.requests_hash = EMPTY_REQUESTS_HASH` (and BAL committing to the system-call account reads as produced by `evm2`).
  - *Per-client expected outcome*: **geth, besu, erigon, ethrex, nethermind** REJECT per `eip-8282.md:61`. **reth (`evm2`)** ACCEPTS.
  - *Divergence claim*: 5-vs-1 block validity split on Amsterdam EIP-8282 activation.
- **F4 (Negative control — strict revert/halt H4 across all 4 contracts):**
  - *Pre-state*: Amsterdam active; three request contracts deployed with `0x00`, fourth deployed with `0x5f5ffd` (`PUSH0 PUSH0 REVERT`) or `0xfe` (`INVALID`).
  - *Trigger*: Block 1 with zero transactions.
  - *Per-client expected outcome*: All six clients REJECT uniformly (no divergence).
  - *Divergence claim*: None (confirms H4 strict parity).
- **F5 (Negative control — opaque non-aligned output H5):**
  - *Pre-state*: Amsterdam active; `0x00000961...7002` returns 75 zero bytes (`0x604b5ff3`), `0x0000BBdD...7251` is `0x00`, `0x0000bFF4...8282` returns 183 zero bytes (`0x60b75ff3`), `0x000064D6...8282` returns 67 zero bytes (`0x60435ff3`).
  - *Trigger*: Block 1 with zero transactions and `header.requests_hash = 0x4f0b1e7b42891fd223b76d9473e32a724e5c43d4d21c0f38ebd957eaf7165b3d`.
  - *Per-client expected outcome*: All six clients ACCEPT with identical `requests_hash` (opaque forwarding; CL rejects downstream).
  - *Divergence claim*: None at EL-EL boundary.

### Live verification probe (`items/107/probe/check_empty_request_contracts.go`)

- **Executed live:** `geth` (`v1.17.11-40-gd8087aba2`) calling `core.ProcessWithdrawalQueue`, `core.ProcessConsolidationQueue`, `core.ProcessBuilderDepositQueue`, `core.ProcessBuilderExitQueue`, and `core.PostExecution` directly against in-memory `StateDB`s.
- **Source-verified only (full 6-client runtime differential execution deferred):** `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`. (Legacy 2026-05-08 simulated probe remains archived under `items/107/fixture/empty_code_check.go` for historical reference.)

Exact output from `(cd vendor/go-ethereum && go run ../../items/107/probe/check_empty_request_contracts.go)`:

```text
=== Item #107 Go Probe: geth request system call checks (Prague + Amsterdam) ===
Rules: IsPrague=true IsOsaka=true IsAmsterdam=true IsBogota=false

[1] Empty code (absent account) per-contract direct call:
  PASS EIP-7002 WithdrawalQueue (0x01)      addr=0x00000961Ef480Eb55e80D19ad83579A64c007002 REJECTED: empty system contract: no code at 0x00000961Ef480Eb55e80D19ad83579A64c007002
  PASS EIP-7251 ConsolidationQueue (0x02)   addr=0x0000BBdDc7CE488642fb579F8B00f3a590007251 REJECTED: empty system contract: no code at 0x0000BBdDc7CE488642fb579F8B00f3a590007251
  PASS EIP-8282 BuilderDeposit (0x03)       addr=0x0000bFF46984e3725691FA540a8C7589300D8282 REJECTED: empty system contract: no code at 0x0000bFF46984e3725691FA540a8C7589300D8282
  PASS EIP-8282 BuilderExit (0x04)          addr=0x000064D678505ad48F8cCb093BC65613800E8282 REJECTED: empty system contract: no code at 0x000064D678505ad48F8cCb093BC65613800E8282

[2] Empty code (balance-only account, balance=1 wei, codeSize=0):
  PASS EIP-7002 WithdrawalQueue (0x01)      addr=0x00000961Ef480Eb55e80D19ad83579A64c007002 REJECTED: empty system contract: no code at 0x00000961Ef480Eb55e80D19ad83579A64c007002
  PASS EIP-7251 ConsolidationQueue (0x02)   addr=0x0000BBdDc7CE488642fb579F8B00f3a590007251 REJECTED: empty system contract: no code at 0x0000BBdDc7CE488642fb579F8B00f3a590007251
  PASS EIP-8282 BuilderDeposit (0x03)       addr=0x0000bFF46984e3725691FA540a8C7589300D8282 REJECTED: empty system contract: no code at 0x0000bFF46984e3725691FA540a8C7589300D8282
  PASS EIP-8282 BuilderExit (0x04)          addr=0x000064D678505ad48F8cCb093BC65613800E8282 REJECTED: empty system contract: no code at 0x000064D678505ad48F8cCb093BC65613800E8282

[3] core.PostExecution with 3-of-4 deployed (omitting each contract in turn):
  PASS omit EIP-7002 WithdrawalQueue (0x01)      REJECTED: failed to process withdrawal queue: empty system contract: no code at 0x00000961Ef480Eb55e80D19ad83579A64c007002
  PASS omit EIP-7251 ConsolidationQueue (0x02)   REJECTED: failed to process consolidation queue: empty system contract: no code at 0x0000BBdDc7CE488642fb579F8B00f3a590007251
  PASS omit EIP-8282 BuilderDeposit (0x03)       REJECTED: failed to process builder deposit queue: empty system contract: no code at 0x0000bFF46984e3725691FA540a8C7589300D8282
  PASS omit EIP-8282 BuilderExit (0x04)          REJECTED: failed to process builder exit queue: empty system contract: no code at 0x000064D678505ad48F8cCb093BC65613800E8282

[4] Positive control (all 4 contracts deployed with STOP 0x00):
  PASS ACCEPTED len(reqs)=0 requestsHash=0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855 (matches EmptyRequestsHash)

[5] Strict REVERT (0x5f5ffd) and INVALID (0xfe) rejection (H4):
  PASS REVERT  EIP-7002 WithdrawalQueue (0x01)      REJECTED: system call failed to execute: execution reverted
  PASS REVERT  EIP-7251 ConsolidationQueue (0x02)   REJECTED: system call failed to execute: execution reverted
  PASS REVERT  EIP-8282 BuilderDeposit (0x03)       REJECTED: system call failed to execute: execution reverted
  PASS REVERT  EIP-8282 BuilderExit (0x04)          REJECTED: system call failed to execute: execution reverted
  PASS INVALID EIP-7002 WithdrawalQueue (0x01)      REJECTED: system call failed to execute: invalid opcode: INVALID
  PASS INVALID EIP-7251 ConsolidationQueue (0x02)   REJECTED: system call failed to execute: invalid opcode: INVALID
  PASS INVALID EIP-8282 BuilderDeposit (0x03)       REJECTED: system call failed to execute: invalid opcode: INVALID
  PASS INVALID EIP-8282 BuilderExit (0x04)          REJECTED: system call failed to execute: invalid opcode: INVALID

[6] Opaque non-aligned return forwarding (H5):
  PASS ACCEPTED opaque non-aligned outputs:
       type=0x01 payloadLen=75 totalLen=76 prefix=01000000...
       type=0x03 payloadLen=183 totalLen=184 prefix=03000000...
       type=0x04 payloadLen=67 totalLen=68 prefix=04000000...
       requestsHash=0x4f0b1e7b42891fd223b76d9473e32a724e5c43d4d21c0f38ebd957eaf7165b3d

RESULT: ALL CHECKS PASSED (geth strictly enforces empty-code & revert/halt checks on 7002/7251/8282)
```

## Conclusion

On the 2026-12-13 pins, the item #107 empty-code pre-check divergence **flipped cleanly from `splits: [geth]` to `splits: [reth]`** and now spans four request system contracts (Prague EIP-7002/7251 + Amsterdam EIP-8282 `0x03`/`0x04`):

- **geth** remediated its prior gap at `core/state_processor.go:507-509` and now joins **besu, erigon, ethrex, and nethermind** in strictly invalidating blocks when any active request system contract has empty code.
- **reth (`evm2 v1.0.0`)** deliberately omits the empty-code check in `post_execution_system_call_state_changes` / `execute_system_call` (`execution.rs:381-480`), accepting codeless request contracts as no-ops while masking the deviation from spec tests via an out-of-band check in `crates/eest/src/blockchaintest/execute.rs:680-706`.
- **Byte-layout handling and revert/halt strictness (H1–H6)** are completely uniform across all six clients, including EIP-8282.

**Impact:** `synthetic-state` — mainnet predeploys EIP-7002/7251 before Prague and mandates deploying EIP-8282 before Amsterdam activation, so canonical mainnet traffic is unaffected; however, any synthetic state, custom chain, or misconfigured devnet activating Prague/Amsterdam without deploying one of the four contracts forks `reth` from the remaining five clients.

**Recommended upstream fix:** Move the empty-code check from `evm2/crates/eest/src/blockchaintest/execute.rs:682-706` into `evm2::block::ethereum::execution::post_execution_system_call_state_changes` (or `execute_system_call` for non-`BEACON_ROOTS`/`HISTORY_STORAGE` addresses) so `reth`'s production block executor matches EIP-7002/7251/8282 and the other five clients.
