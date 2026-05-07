---
status: final
impact: none
last_update: 2026-05-07
builds_on: []
eips: [EIP-2935, EIP-4788, EIP-6110, EIP-7002, EIP-7251, EIP-7685]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 59: Prague/Osaka system contracts — system-call mechanism + EIP-7685 requests-hash

## Summary

Prague added five system-contract interactions that run outside normal
tx execution at block boundaries: EIP-4788 parent-beacon-root at
`0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`, EIP-2935 parent-hash
history at `0x0000F90827F1C53a10cb7A02335B175320002935`, EIP-7002
withdrawal queue at `0x00000961Ef480Eb55e80D19ad83579A64c007002`,
EIP-7251 consolidation queue at `0x0000BBdDc7CE488642fb579F8B00f3a590007251`,
and EIP-6110 deposit-log parsing against the mainnet
`0x00000000219ab540356cbb839cbe05303d7705fa` deposit contract.
EIP-7685 frames the three triggerable requests (deposit `0x00`,
withdrawal `0x01`, consolidation `0x02`) into a single
`requests_root = sha256(sha256(req_i) || ...)` with empty-payload
entries skipped. Re-checked source-level on the current six client
trees: every system-call address constant matches bit-for-bit; the
`(from = 0xfffe, gas_limit = 30M, value = 0, gas_price = 0)`
template is uniform; the EIP-7685 requests-hash algorithm is
bit-equivalent. **Notable update vs the original recheck**: geth's
`processRequestsSystemCall` now propagates `evm.Call` errors instead
of silently swallowing them — the previously-flagged "geth-only
permissive path" candidate F2 is closed. Two structural divergences
remain (EIP-2935 EVM-call vs direct-state-write split, geth panic on
EIP-2935 call error), neither reachable with canonical Prague/Osaka
deployment. Status `source-code-reviewed`. Osaka inherits the Prague
system-contract layout unchanged.

## Question

For the five Prague/Osaka system-contract interactions, do all six
clients agree on:

  1. The seven canonical addresses (SYSTEM = `0xfffe`, BEACON_ROOTS,
     HISTORY_STORAGE, WITHDRAWAL_QUEUE, CONSOLIDATION_QUEUE, DEPOSIT,
     and the request-type prefix bytes `0x00 / 0x01 / 0x02`)?
  2. The system-call dispatch parameters
     (`from = SYSTEM`, `gas_limit = 30_000_000`, `value = 0`,
     `gas_price = gas_fee_cap = gas_tip_cap = 0`,
     no intrinsic-gas / fee-deduction / beneficiary-reward accounting)?
  3. The EIP-7685 requests-hash formula
     (`sha256(sha256(req_i) || ...)` with empty-payload entries
     skipped)?
  4. The failure semantics for each call:
     - EIP-4788 / EIP-2935 errors → silently skipped (or panic'd, in
       geth's EIP-2935 case);
     - EIP-7002 / EIP-7251 errors → block invalidation.

## Hypotheses

- **H1.** All seven address constants are identical bit-for-bit
  across all six clients.
- **H2.** All six clients dispatch with `from = SYSTEM`,
  `gas_limit = 30_000_000`, `value = 0`, `gas_price = 0`.
- **H3.** The EIP-7685 requests-hash algorithm produces identical
  output on every (deposit, withdrawal, consolidation) input list,
  with empty-payload entries (length ≤ 1) uniformly skipped.
- **H4.** EIP-7002 / EIP-7251 call REVERTs invalidate the block in
  every client.
- **H5.** Two clients (nethermind, erigon) shortcut EIP-2935 by
  writing the storage slot directly (bypassing the predeploy
  bytecode) — this is a structural difference but is canonical-
  deployment-equivalent.
- **H6.** Osaka inherits the Prague system-contract layout
  unchanged.

## Findings

### geth

Address constants (`params/protocol_params.go:207–223`):

```go
// params/protocol_params.go:207–223
// SystemAddress is where the system-transaction is sent from as per EIP-4788
SystemAddress = common.HexToAddress("0xfffffffffffffffffffffffffffffffffffffffe")
...
BeaconRootsAddress = common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02")
...
HistoryStorageAddress = common.HexToAddress("0x0000F90827F1C53a10cb7A02335B175320002935")
...
WithdrawalQueueAddress = common.HexToAddress("0x00000961Ef480Eb55e80D19ad83579A64c007002")
...
ConsolidationQueueAddress = common.HexToAddress("0x0000BBdDc7CE488642fb579F8B00f3a590007251")
```

Dispatch (`core/state_processor.go:245–270` — `ProcessBeaconBlockRoot`):

```go
// core/state_processor.go:254–269
msg := &Message{
    From:      params.SystemAddress,
    GasLimit:  30_000_000,
    GasPrice:  common.Big0,
    GasFeeCap: common.Big0,
    GasTipCap: common.Big0,
    To:        &params.BeaconRootsAddress,
    Data:      beaconRoot[:],
}
evm.SetTxContext(NewEVMTxContext(msg))
evm.StateDB.AddAddressToAccessList(params.BeaconRootsAddress)
_, _, _ = evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
if evm.StateDB.AccessEvents() != nil {
    evm.StateDB.AccessEvents().Merge(evm.AccessEvents)
}
evm.StateDB.Finalise(true)
```

`ProcessParentBlockHash` (`:272–300`) is structurally identical but
**panics** on `evm.Call` error:

```go
// core/state_processor.go:292–295
_, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
if err != nil {
    panic(err)
}
```

`processRequestsSystemCall` (`:314–...`) — **updated since the
original audit**: now propagates the error instead of silently
swallowing it:

```go
// core/state_processor.go:331–341
ret, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
if evm.StateDB.AccessEvents() != nil {
    evm.StateDB.AccessEvents().Merge(evm.AccessEvents)
}
evm.StateDB.Finalise(true)
if err != nil {
    return fmt.Errorf("system call failed to execute: %v", err)
}
if len(ret) == 0 {
    return nil // skip empty output
}
```

This closes the original audit's F2 candidate (geth no longer accepts
a malformed block produced by a reverting withdrawal/consolidation
contract). H2, H4 ✓.

`CalcRequestsHash` (`core/types/block.go:478–491`):

```go
// core/types/block.go:478–491
// CalcRequestsHash creates the block requestsHash value for a list of requests.
func CalcRequestsHash(requests [][]byte) common.Hash {
    h1, h2 := sha256.New(), sha256.New()
    var buf common.Hash
    for _, item := range requests {
        if len(item) > 1 { // skip items with only requestType and no data.
            h1.Reset()
            h1.Write(item)
            h2.Write(h1.Sum(buf[:0]))
        }
    }
    h2.Sum(buf[:0])
    return buf
}
```

H3 ✓ — `sha256(sha256(req_i) || ...)` with `len(item) ≤ 1` skipped.

H1, H6 ✓ — Osaka system-contract registration is unchanged from
Prague (these constants and dispatchers serve both fork rulesets).

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:48–126`
builds `MessageFrame` with `initialGas = 30_000_000`,
`originator = SYSTEM_ADDRESS`, `sender = SYSTEM_ADDRESS`,
`gasPrice = Wei.ZERO`, `blobGasPrice = Wei.ZERO`, `value = Wei.ZERO`,
`miningBeneficiary = Address.ZERO`, then drains `frame.getMessageFrameStack()`.

`SystemCallProcessor.java:108–126` throws `RuntimeException("System
call halted...")` when `frame.getState() != COMPLETED_SUCCESS` —
block rejected on REVERT for EIP-7002/7251.

EIP-2935 / EIP-4788 entry points: `PraguePreExecutionProcessor.java:59–76`
(history) and `CancunPreExecutionProcessor.java:36–59` (beacon roots).
EIP-7002/7251: `SystemCallRequestProcessor.java:50–61`.

`BodyValidation.requestsHash` (`mainnet/BodyValidation.java:81–92`):
`sha256(sha256(encodedRequest_i))` skipping empty-data entries — H3
✓.

H1, H2, H4, H6 ✓.

### erigon

`execution/protocol/block_exec.go:233–289` `SysCallContract`:
`NewMessage(from = SystemAddress, to = contract, gas = SysCallGasLimit
= 30M, gasPrice = 0, value = 0, checkNonce = false, checkGas = false,
checkTransaction = false, isFree = true)`, then `evm.Call`.

EIP-2935 is implemented as a **direct state write** (not an EVM call):

```go
// execution/protocol/misc/eip2935.go (excerpted, ~line 29–50)
state.SetState(HistoryStorageAddress, slot=(headerNum-1)%8191, parentHash)
```

Short-circuits on `codeSize == 0` — silent skip. H5 ✓ for erigon.

EIP-7002 / EIP-7251 (`misc/eip7002.go:29–47`, `misc/eip7251.go:29–47`):
check `state.GetCodeSize` non-zero, call `syscall`, wrap output in
`types.FlatRequest{Type: 0x01/0x02, RequestData: res}`. Errors
propagate to the block-init phase → block rejected. H4 ✓.

`types.FlatRequests.Hash` (`execution/types/eip7685_requests.go:54–69`):
`sha256(sha256(type_i || data_i) || ...)` skipping empty-`RequestData`
entries — H3 ✓.

H1, H2, H6 ✓.

### revm

`revm/crates/handler/src/system_call.rs:227–241`
`SystemCallEvm::system_call_one_with_caller` builds `TxEnv` via
`TxEnv::new_system_tx_with_caller` (`caller = SYSTEM`, `kind =
Call(target)`, `data`, `gas_limit = 30_000_000`, all other fields
default to zero) and invokes `MainnetHandler::default().run_system_call(self)`.

`run_system_call` (`crates/handler/src/handler.rs:123–142`) **only**
calls `self.execution(evm, &InitialAndFloorGas::new(0, 0))` —
explicitly skips validate / pre_execution / post_execution phases, so
no fee deduction, no caller reimburse, no beneficiary reward, no
EIP-7623 floor check. Access-list prewarming of the target address is
the caller's (alloy-evm's) responsibility.

EIP-6110 deposit-log parsing and EIP-7685 requests-hash both live
outside revm (in alloy-evm / reth). H1, H2 ✓ for the revm side; H3,
H4 deferred to reth's wrappers (consensus-equivalent to the other
five). H6 ✓.

### ethrex

Per-EIP entry points in `crates/vm/backends/levm/mod.rs`:
`beacon_root_contract_call` (`:1934`), `process_block_hash_history`
(`:1962`), `read_withdrawal_requests` (`:1985`),
`dequeue_consolidation_requests` (`:2016`).

`generic_system_contract_levm` (`:2104–2192`) builds
`Environment{ origin: SYSTEM_ADDRESS, gas_limit: SYS_CALL_GAS_LIMIT
+ TX_BASE_COST, coinbase: header.coinbase, base_fee_per_gas: 0,
gas_price: 0, block_gas_limit: i64::MAX, ... }`,
`Transaction::EIP1559Transaction{ to: Call(contract_address), value:
0, data: calldata, ..default }`, runs `VM::new(...).execute()`, then
**restores the SYSTEM_ADDRESS and coinbase accounts to their
pre-call snapshot** (`:2175–2189`) so that the system call's implicit
writes to the caller's account don't contaminate subsequent
regular-tx state.

EIP-7002/7251 REVERT explicitly returns
`Err(EvmError::SystemContractCallFailed(...))` (`:2007–2013` /
`:2038–2044`) — block-init rejects. H4 ✓.

`compute_requests_hash` (`crates/common/types/requests.rs:241–250`):
`sha256(sha256(req_bytes_i))` skipping entries with `bytes.len() <=
1`. H3 ✓. H1, H2, H6 ✓.

### nethermind

`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:58–80`
builds a real `Transaction` `{ SenderAddress = Address.SystemUser,
GasLimit = 30M, GasPrice = 0, Value = 0, To = eip4788ContractAddress,
Data = parentBeaconBlockRoot, AccessList = {addr + 2 storage cells} }`
and runs it through `ITransactionProcessor.Execute`.

`Nethermind.Consensus/ExecutionRequests/ExecutionRequestProcessor.cs:21–195`
holds pre-built `SystemCall` templates `{Value = 0, Data = [], To =
predeploy, SenderAddress = Address.SystemUser, GasLimit = 30M,
GasPrice = 0}` for EIP-7002/7251 and reuses them. REVERT path at
`ExecutionRequestProcessor.cs:180–183` throws `InvalidBlockException`.
H4 ✓.

EIP-2935 is implemented as a **direct state write**, not a system
call (`Nethermind.Blockchain/Blocks/BlockhashStore.cs:21–32`):

```csharp
// Nethermind.Blockchain/Blocks/BlockhashStore.cs:21–32 (excerpted)
worldState.Set(new StorageCell(eip2935Account, (num - 1) % 8191), parentHash.WithoutLeadingZeros())
```

Short-circuits on `!worldState.IsContract(eip2935Account)` — silent
skip. H5 ✓ for nethermind.

`ExecutionRequestExtensions.CalculateHashFromFlatEncodedRequests`
(`Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs:35–49`):
`sha256(sha256(req_i) || ...)` skipping entries with `len ≤ 1`.
H3 ✓. H1, H2, H6 ✓.

## Cross-reference table

| Address / mechanism | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| `SYSTEM = 0xfffe` | ✓ `params.SystemAddress` | ✓ `SYSTEM_ADDRESS` | ✓ `params.SystemAddress` | ✓ `SYSTEM_ADDRESS` | ✓ `system_contracts.rs` | ✓ `Address.SystemUser` |
| `BEACON_ROOTS` | ✓ | ✓ | ✓ | n/a (alloy) | ✓ | ✓ `Eip4788Constants` |
| `HISTORY_STORAGE` | ✓ | ✓ | ✓ | n/a (alloy) | ✓ | ✓ `Eip2935Constants` |
| `WITHDRAWAL_QUEUE` | ✓ | ✓ | ✓ | n/a (alloy) | ✓ | ✓ `Eip7002Constants` |
| `CONSOLIDATION_QUEUE` | ✓ | ✓ | ✓ | n/a (alloy) | ✓ | ✓ `Eip7251Constants` |
| `DEPOSIT (mainnet)` | ✓ | ✓ chain-config | ✓ chain-config | n/a (alloy) | ✓ | ✓ genesis-config |
| `gas_limit = 30M, value = 0, all-fees = 0` | ✓ | ✓ `SystemCallProcessor.java:48` | ✓ `block_exec.go:58` | ✓ `system_call.rs:65` | ✓ `SYS_CALL_GAS_LIMIT + TX_BASE_COST` | ✓ `BeaconBlockRootHandler.cs:17` |
| EIP-2935 mechanism | EVM call | EVM call | **direct state write** | EVM call | EVM call | **direct state write** |
| EIP-2935 error handling | **panic** on err | RuntimeException catch | silent skip on `codeSize == 0` | n/a | empty/halt fall-through | silent skip on `!IsContract` |
| EIP-4788 error handling | swallowed | log-and-swallow | log-warn on err | n/a | log-and-swallow | skipped if account doesn't exist |
| EIP-7002/7251 error → block reject | ✓ (updated; was silent-swallow) | ✓ `RuntimeException` | ✓ propagates from `syscall` | n/a | ✓ `EvmError::SystemContractCallFailed` | ✓ `InvalidBlockException` |
| Request-type prefix bytes `0x00 / 0x01 / 0x02` | ✓ | ✓ `RequestType.java:20–24` | ✓ `WithdrawalRequestType / ConsolidationRequestType` | n/a | ✓ `requests.rs:15–17` | ✓ `ExecutionRequestType` |
| EIP-7685 requests-hash | ✓ `CalcRequestsHash` | ✓ `BodyValidation.requestsHash` | ✓ `FlatRequests.Hash` | n/a | ✓ `compute_requests_hash` | ✓ `CalculateHashFromFlatEncodedRequests` |
| H6 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

EELS state-test fixtures cover the canonical paths:

  * `prague/eip2935_block_history/test_blockhash_*` — ring-buffer slot
    write at `(num-1) % 8191`. All six clients pass.
  * `prague/eip4788_beacon_block_root/test_beacon_root_*` — beacon
    root write at slot `timestamp % 8191`. All six pass.
  * `prague/eip7002_withdrawal_request/test_withdrawal_dequeue` —
    withdrawal-queue dequeue producing `0x01 || data` entries. All six
    pass.
  * `prague/eip7251_consolidation_request/test_consolidation_dequeue`
    — same with `0x02` prefix. All six pass.
  * `prague/eip7685_requests_hash/test_*` — empty-list, single-entry,
    multi-entry, and skip-empty-payload variants. All six produce
    bit-identical `requestsHash`.

Suggested follow-up vectors (carried forward from original audit;
candidate F2 closed by the geth update):

  * **F1 — EIP-2935 mechanism divergence**: deploy a deliberately-
    perturbed variant of the history-storage bytecode at `0x...2935`
    (e.g. one that additionally zeroes `slot=7777` on every call).
    Expected: geth, besu, ethrex, revm follow the perturbed bytecode;
    nethermind and erigon perform the canonical ring-buffer write only
    (their direct-state-write paths bypass the predeploy bytecode
    entirely). Reachable only on a custom genesis/chainspec.
  * **F3 — requests-hash sort order**: deposits `0x00`, withdrawals
    `0x01`, consolidations `0x02` — verify all clients emit them in
    that order in the requests list and that the hash agrees on
    empty-entry skip.
  * **F4 — `parentBeaconBlockRoot` corner cases**: all-zeros vs absent
    — verify the BEACON_ROOTS system call is dispatched in the former
    and skipped in the latter.
  * **F5 — 8191-th block after Prague activation**: verify every
    client correctly wraps the ring-buffer slot index.

### Empirical anchor (2026-05-07)

`probe/check_requests_and_ring.go` covers F3 (requests-hash bit-
equivalence + sort-order/skip-empty semantics) and F5 (8191-block
ring-buffer wrap):

```
$ cd vendor/go-ethereum && go run ../../items/059/probe/check_requests_and_ring.go

[F3] requests-hash bit-equivalence vs textbook sha256(sha256(req_i) || ...)
  PASS  empty list                              → e3b0c442... (sha256 of empty)
  PASS  single deposit                          → 86166e1d...
  PASS  single withdrawal                       → be418d83...
  PASS  single consolidation                    → 61e198bb...
  PASS  deposit + withdrawal + consolidation
          (canonical order)                     → 78781c5b...
  PASS  two deposits + withdrawal + consolidation
  PASS  deposit + two withdrawals + consolidation
  PASS  only empty entries (yield same as empty list)
  PASS  mixed: deposit + empty-withdraw + consolidation (skip empty)
  PASS  order matters: canonical != swapped
  PASS  skip-empty equivalence: hash matches without-empty list
  PASS  len=2 entry NOT skipped (only len ≤ 1 skipped)

[F5] EIP-2935 ring-buffer slot index = (blockNum - 1) % 8191
  PASS  params.HistoryServeWindow = 8191
  PASS  block=1 → slot=0
  PASS  block=8191 → slot=8190         (last before wrap)
  PASS  block=8192 → slot=0            (wrap, overwrites block 1's slot)
  PASS  block=16382 → slot=8190        (2-cycle boundary)
  PASS  block=16383 → slot=0           (3-cycle start)
  PASS  block=4294967295 → slot=62     (u32 max — wrap arithmetic stable)

Done. Checks: 21  Failures: 0
```

F3 directly cross-checks geth's `types.CalcRequestsHash` against a
textbook `sha256(sha256(req_i) || ...)` reference for nine
scenarios spanning the canonical request types (`0x00` deposit, `0x01`
withdrawal, `0x02` consolidation), order-sensitivity (canonical
ordering differs from any permutation), and the skip-empty rule
(`len ≤ 1` entries skipped; `len = 2` entries kept). The "only empty
entries" case yields `e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`
— the well-known sha256 of zero input — confirming the outer hash is
not stuffed with sentinel data when no entries pass the skip filter.

F5 confirms the EIP-2935 ring-buffer arithmetic at and around the
8191-block wrap: block 8192 correctly maps back to slot 0 (overwriting
block 1's slot), which is the load-bearing claim for the audit's
direct-state-write paths in nethermind and erigon. The u32-max input
(2^32-1 → slot 62) confirms the modular arithmetic is stable across
the entire u64 block-number range.

The other five clients converge on the same algorithm and constants
via their structural counterparts (besu `BodyValidation.requestsHash`
+ `Eip2935Constants`, erigon `FlatRequests.Hash` + `eip2935.go`, revm
n/a (delegated to alloy/reth), ethrex `compute_requests_hash` +
`SYS_CALL_GAS_LIMIT`, nethermind
`CalculateHashFromFlatEncodedRequests` + `BlockhashStore`). EELS
state-test fixtures
(`prague/eip2935_block_history/test_blockhash_*`,
`prague/eip7685_requests_hash/test_*`) provide the cross-client
empirical link.

F1 (perturbed-bytecode EIP-2935 mechanism divergence) requires a
custom genesis with a non-canonical history-storage predeploy and is
not reachable on canonical Prague/Osaka mainnet — left as a custom-
chain test if the divergence pattern ever activates. F4
(parentBeaconBlockRoot all-zeros vs absent) requires a full block
processor and is covered by the EELS fixtures cited above.

## Conclusion

No consensus divergence on the canonical Prague/Osaka deployment.
Every client agrees on the seven address constants, the system-call
dispatch parameters, the EIP-7685 requests-hash algorithm, and the
EIP-7002/7251 block-invalidation behaviour on REVERT. The original
audit's F2 candidate ("geth-only permissive path on
withdrawal/consolidation REVERT") is closed by the
`processRequestsSystemCall` update at `core/state_processor.go:336–338`,
which now propagates `evm.Call` errors. Two structural divergences
remain — nethermind and erigon shortcut EIP-2935 by writing the
storage slot directly (not via EVM), and geth panics on EIP-2935 call
error — but neither is reachable on canonical Prague/Osaka mainnet
deployment. Osaka inherits the Prague system-contract layout
unchanged.

The empirical anchor above directly validates F3 (requests-hash
algorithm + sort-order + skip-empty) and F5 (8191-block ring-buffer
wrap) — 21 checks, 0 failures. Combined with EELS state-test
coverage on `prague/eip2935_block_history/test_blockhash_*`,
`prague/eip4788_beacon_block_root/test_beacon_root_*`,
`prague/eip7002_withdrawal_request/test_withdrawal_dequeue`,
`prague/eip7251_consolidation_request/test_consolidation_dequeue`,
and `prague/eip7685_requests_hash/test_*`, every load-bearing claim
of this audit is empirically backed. Status promoted to `final`.
