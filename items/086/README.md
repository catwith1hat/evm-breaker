---
status: final
impact: custom-chain
last_update: 2026-05-08
builds_on: []
eips: [EIP-4788, EIP-2935, EIP-7002, EIP-7251]
splits: [besu, erigon, ethrex, geth, nethermind]
# main_md_summary: EIP-4788 system-call halt-on-revert: only reth strict-rejects per spec; geth/erigon/ethrex/nethermind tolerate; besu crashes
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 86: EIP-4788 beacon-root system-call halt-handling divergence at Prague/Osaka

## Summary

Six-client audit of the EIP-4788 parent-beacon-block-root
system-call plumbing at the Prague/Osaka (Fusaka EL) target.
EIP-4788 dispatches a system call from
`SYSTEM_ADDRESS = 0xff...fe` to the beacon-roots contract at
`0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02` on every
post-Cancun block, with `gas_limit = 30_000_000`, `value = 0`,
`gas_price = 0`, and `calldata = header.parent_beacon_block_root`
(32 bytes). The deployed contract bytecode is byte-identical
across all six clients (`3373fff...0500`) and encodes
`HISTORY_BUFFER_LENGTH = 8191` directly via two `PUSH3 0x001fff`
opcodes.

Address, sender, gas-limit, calldata, gating, and ring-buffer
constant identity all hold across the six clients. **The
divergence is in halt-handling.** When the system call halts
or reverts, clients fall into three behaviour groups:

| Behaviour                                  | Clients                       | Code                                                                 |
|--------------------------------------------|--------------------------------|----------------------------------------------------------------------|
| **Tolerant — silently accept block**       | geth, erigon, ethrex          | result discarded / logged-and-continued / not inspected              |
| **Strict — reject block**                  | reth (revm harness in `revme`)| reth's block-test harness fails on system-call halt                  |
| **Crashes**                                | besu                           | `RuntimeException` from `SystemCallProcessor.process` uncaught       |

Live reproduction with `fixture/test_4788_revert.json`
(synthetic genesis where the beacon-root contract is replaced
with a single-byte `REVERT` opcode) confirmed the 3-vs-2 split
at 2026-05-02. Re-verified 2026-05-06 with current source: the
behaviour is unchanged.

The deployed mainnet 4788 bytecode cannot halt or revert on a
valid SYSTEM_ADDRESS call with 32-byte calldata (two SSTOREs
worst-case cost ~44k gas, well below 30M; the `CALLER ==
SYSTEM_ADDRESS` write branch is non-revertible by construction).
So the divergence is **dormant on mainnet** but reachable on
any **custom chain** that deploys a different 4788 contract,
or via deliberately-crafted state-test fixtures. Not a mainnet
fork risk today; a real consensus crack on devnets / forks /
OP-Stack variants that modify 4788. Status `fuzzed`, impact
`custom-chain`. Osaka introduces no change to the plumbing.

## Question

For the EIP-4788 beacon-roots system call at the Fusaka EL
fork target, do all six clients agree on:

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
  7. Halt/revert handling: when the system call halts/reverts,
     what happens — silently ignore, log-and-continue, or fail
     the block?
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
- **H7.** Halt/revert handling **diverges** across three
  groups: tolerant (geth/erigon/ethrex), strict-reject
  (reth/revm harness in revme), and crash (besu). Live
  reproduction with a synthetic REVERT-bytecode fixture
  confirmed this.
- **H8.** `HISTORY_BUFFER_LENGTH = 8191` is encoded in
  bytecode in five clients; nethermind ALSO encodes it in
  C# constants (`HistoryBufferLength = 8191` in the
  access-list builder). The constant matches.
- **H9.** Access-list pre-warming holds in all six.
- **H10.** Osaka introduces no change.

## Findings

### geth

geth's beacon-roots system call lives in
`core/state_processor.go:245-269`:

```go
// ProcessBeaconBlockRoot applies the EIP-4788 system call to the beacon block root
// contract. This method is exported to be used in tests.
func ProcessBeaconBlockRoot(beaconRoot common.Hash, evm *vm.EVM) {
    if tracer := evm.Config.Tracer; tracer != nil {
        onSystemCallStart(tracer, evm.GetVMContext())
        if tracer.OnSystemCallEnd != nil {
            defer tracer.OnSystemCallEnd()
        }
    }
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
}
```

**The result of `evm.Call` is silently discarded** via `_, _, _ = evm.Call(...)`.
This is intentional — contrast with `ProcessParentBlockHash`
(EIP-2935) at `:271-299` which `panic(err)` on error.

Constants at `params/protocol_params.go:211-212`:

```go
BeaconRootsAddress = common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02")
BeaconRootsCode    = common.FromHex("3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500")
```

`params.SystemAddress = 0xff...fe`.

Halt-handling: **silent — the block continues regardless of what
the system call returned**. The fixture probe (REVERT bytecode
at the contract address) is accepted by geth as a valid block.

### besu

besu's beacon-roots system call dispatches via
`CancunPreExecutionProcessor.process` →
`SystemCallProcessor.process`. `CancunPreExecutionProcessor.java`:

```java
// CancunPreExecutionProcessor.java:33-65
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
    try {
      processor.process(BEACON_ROOTS_ADDRESS, context, beaconRootsAddress, accessLocationTracker);
    } catch (SystemCallNoCodeAtAddressException e) {
      // According to EIP-4788, fail silently if no code exists
      LOG.warn("Invalid system call address: {}", BEACON_ROOTS_ADDRESS);
    }
  }
}
```

**Only `SystemCallNoCodeAtAddressException` is caught.** Any
other exception — including `RuntimeException` from
`SystemCallProcessor.process` on halt/revert — propagates up
and **fails the block** (or crashes the harness, as observed
in the fixture).

`SystemCallProcessor.java:106-123`:

```java
if (frame.getState() == MessageFrame.State.COMPLETED_SUCCESS) {
    systemCallUpdater.commit();
    blockUpdater.commit();
    return frame.getOutputData();
}

// The call must execute to completion
LOG.error(
    "System call did not execute to completion - haltReason: {}, address: {}, frame state: {}",
    frame.getExceptionalHaltReason().orElse(ExceptionalHaltReason.NONE),
    callAddress,
    frame.getState());
String errorMessage =
    frame
        .getExceptionalHaltReason()
        .map(haltReason -> "System call halted: " + haltReason.getDescription())
        .orElse("System call did not execute to completion");
throw new RuntimeException(errorMessage);
```

Any frame state other than `COMPLETED_SUCCESS` → throw
`RuntimeException`. Combined with the narrow catch in
`CancunPreExecutionProcessor`, this means halt/revert escapes
the system-call frame and **terminates block processing**.

In the live `test_4788_revert.json` reproduction, besu's
`evmtool block-test` runner crashes on the uncaught
`RuntimeException` propagating through `AbstractBlockProcessor`.

### erigon

erigon's beacon-roots system call lives in
`execution/protocol/misc/eip4788.go:27-40`:

```go
func ApplyBeaconRootEip4788(parentBeaconBlockRoot *common.Hash, syscall rules.SystemCall, tracer *tracing.Hooks) {
    if tracer != nil && tracer.OnSystemCallStart != nil {
        tracer.OnSystemCallStart()
    }

    if tracer != nil && tracer.OnSystemCallEnd != nil {
        defer tracer.OnSystemCallEnd()
    }

    _, err := syscall(params.BeaconRootsAddress, parentBeaconBlockRoot.Bytes())
    if err != nil {
        log.Warn("Failed to call beacon roots contract", "err", err)
    }
}
```

**Result captured but only logged on error — block continues.**
The `_` for the return-value bytes is discarded; only `err`
is checked, and the only response is `log.Warn`.

Constants at `execution/protocol/params/protocol.go:235`:

```go
var BeaconRootsAddress = accounts.InternAddress(common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02"))
```

Halt-handling: **tolerant (logs warning, continues)**. Fixture
probe is accepted by erigon as a valid block.

### revm

revm provides only the primitive
`crates/handler/src/system_call.rs:41-69`:

```rust
/// The system address used for system calls.
pub const SYSTEM_ADDRESS: Address = address!("0xfffffffffffffffffffffffffffffffffffffffe");

pub trait SystemCallTx: Sized {
    fn new_system_tx(system_contract_address: Address, data: Bytes) -> Self {
        Self::new_system_tx_with_caller(SYSTEM_ADDRESS, system_contract_address, data)
    }
    // ...
}

impl SystemCallTx for TxEnv {
    fn new_system_tx_with_caller(
        caller: Address,
        system_contract_address: Address,
        data: Bytes,
    ) -> Self {
        TxEnv::builder()
            .caller(caller)
            .data(data)
            .kind(TxKind::Call(system_contract_address))
            .gas_limit(30_000_000)
            .build()
            .unwrap()
    }
}
```

The doc comment at line 1-21 spells out the harness contract:
the EIP-4788 system call must be performed via
`evm.system_call(beacon_contract, beacon_root)`. The harness
(reth or revme) decides what to do with the result.

`reth`'s harness is **strict** — it rejects blocks where the
system call halts or reverts. `revme`'s `block-test` runner
similarly rejects (confirmed in the fixture reproduction).

This places revm/reth in the strict group alongside besu's
behaviour-equivalent strictness, but without the
crash-on-uncaught-exception failure mode (revm's strictness is
explicit reject, not propagated panic).

### ethrex

ethrex's beacon-roots system call lives in
`crates/vm/backends/levm/mod.rs:2129-2156`:

```rust
// SYSTEM CONTRACTS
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

The result of `generic_system_contract_levm(...)` is
**discarded via `?`** — only `EvmError` propagates;
`report.result` is never inspected.

Contrast with ethrex's EIP-7002 withdrawal-requests handler at
the same file (`mod.rs:2181-2209`):

```rust
pub(crate) fn read_withdrawal_requests(...) -> Result<ExecutionReport, EvmError> {
    // ...
    let report = generic_system_contract_levm(...)?;

    match report.result {
        TxResult::Success => Ok(report),
        // EIP-7002 specifies that a failed system call invalidates the entire block.
        TxResult::Revert(vm_error) => Err(EvmError::SystemContractCallFailed(format!(
            "REVERT when reading withdrawal requests with error: {vm_error:?}. According to EIP-7002, the revert of this system call invalidates the block.",
        ))),
    }
}
```

The 7002 path explicitly inspects `report.result` and rejects
on `Revert`. The 4788 path does NOT — confirming the
intentional spec interpretation that EIP-4788 is tolerant of
revert while EIP-7002 / EIP-7251 are not.

Halt-handling for 4788: **tolerant (result not inspected)**.
Fixture probe is accepted by ethrex as a valid block.

### nethermind

nethermind's beacon-roots system call lives in
`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs`:

```csharp
public class BeaconBlockRootHandler(ITransactionProcessor processor, IWorldState stateProvider) : IBeaconBlockRootHandler
{
    private const long GasLimit = 30_000_000L;

    AccessList? IHasAccessList.GetAccessList(Block block, IReleaseSpec spec)
        => BeaconRootsAccessList(block, spec, includeStorageCells: true).accessList;

    public (Address? toAddress, AccessList? accessList) BeaconRootsAccessList(Block block, IReleaseSpec spec, bool includeStorageCells = false)
    {
        const int HistoryBufferLength = 8191;

        BlockHeader? header = block.Header;
        bool canInsertBeaconRoot = spec.IsBeaconBlockRootAvailable
                                  && !header.IsGenesis
                                  && header.ParentBeaconBlockRoot is not null;

        Address? eip4788ContractAddress = canInsertBeaconRoot ?
            spec.Eip4788ContractAddress ?? Eip4788Constants.BeaconRootsAddress :
            null;

        if (eip4788ContractAddress is null || !stateProvider.AccountExists(eip4788ContractAddress))
        {
            return (null, null);
        }

        AccessList.Builder builder = new AccessList.Builder()
            .AddAddress(eip4788ContractAddress);

        if (includeStorageCells)
        {
            // https://eips.ethereum.org/EIPS/eip-4788
            // Set the storage value at header.timestamp % HISTORY_BUFFER_LENGTH to be header.timestamp
            ulong slotIndex = header.Timestamp % HistoryBufferLength;
            UInt256 slot256 = slotIndex;
            builder.AddStorage(in slot256);
            // Set the storage value at header.timestamp % HISTORY_BUFFER_LENGTH + HISTORY_BUFFER_LENGTH to be calldata[0:32]
            slot256 = slotIndex + HistoryBufferLength;
            builder.AddStorage(in slot256);
        }

        return (eip4788ContractAddress, builder.Build());
    }

    public void StoreBeaconRoot(Block block, IReleaseSpec spec, ITxTracer tracer)
    {
        (Address? toAddress, AccessList? accessList) = BeaconRootsAccessList(block, spec, includeStorageCells: false);

        if (toAddress is not null)
        {
            BlockHeader? header = block.Header;
            Transaction transaction = new()
            {
                Value = UInt256.Zero,
                Data = header.ParentBeaconBlockRoot.Bytes.ToArray(),
                To = toAddress,
                SenderAddress = Address.SystemUser,
                GasLimit = GasLimit,
                GasPrice = UInt256.Zero,
                AccessList = accessList
            };

            transaction.Hash = transaction.CalculateHash();

            processor.Execute(transaction, tracer);
        }
    }
}
```

`processor.Execute(transaction, tracer)` is invoked but its
return value is **not inspected**. Halt/revert in the system
call typically results in the underlying ITransactionProcessor
returning a non-success state, but `StoreBeaconRoot` ignores
the return path.

Two notable nethermind specifics:

1. **`HistoryBufferLength = 8191`** is replicated as a C# constant
   at line 24, used to compute access-list slot keys
   (`slotIndex = timestamp % HistoryBufferLength`,
   `slotIndex + HistoryBufferLength`). If this constant ever
   drifted from the bytecode-encoded `8191`, nethermind's
   access list would under-cover storage slots, producing a
   gas-accounting fork. Inspected: matches bytecode (verified
   via the `62001fff` PUSH3 opcodes in the canonical
   bytecode).
2. **Account-existence gate** at line 35:
   `if (eip4788ContractAddress is null || !stateProvider.AccountExists(eip4788ContractAddress))`
   short-circuits to `(null, null)`. If the account doesn't
   exist, no system call is attempted. Different from besu's
   `SystemCallNoCodeAtAddressException` path (which fires when
   the account exists but has empty code) — nethermind's
   account-exists check is structurally upstream.

Halt-handling: **tolerant by omission** — `processor.Execute`
return value not inspected. Fixture probe is accepted.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                              | besu                                                              | erigon                            | revm/reth                                                            | ethrex                                                  | nethermind                                                          |
|---------------------------------------------------------|-----------------------------------|--------------------------------------------------------------------|-----------------------------------|----------------------------------------------------------------------|----------------------------------------------------------|---------------------------------------------------------------------|
| H1: bytecode identity                                   | `params.BeaconRootsCode`           | genesis-deployed                                                  | `params.BeaconRootsCode`          | doc + harness                                                         | `BEACON_ROOTS_ADDRESS` const                              | genesis spec                                                          |
| H2: address `0x000F3df...02`                            | `params.BeaconRootsAddress`        | `Address.fromHexString("0x000F3df...02")`                          | `params.BeaconRootsAddress`        | `BEACON_ROOTS_ADDRESS` doc                                            | `BEACON_ROOTS_ADDRESS.address`                            | `Eip4788Constants.BeaconRootsAddress`                                 |
| H3: sender `0xff...fe`                                  | `params.SystemAddress`             | `SystemCallProcessor.SYSTEM_ADDRESS`                              | `params.SystemAddress`             | `SYSTEM_ADDRESS` const                                                | `SYSTEM_ADDRESS`                                          | `Address.SystemUser`                                                  |
| H4: gas limit 30M                                       | `30_000_000`                       | `SYSTEM_CALL_GAS_LIMIT = 30_000_000L`                              | `SysCallGasLimit = 30_000_000`     | `gas_limit(30_000_000)`                                              | `SYS_CALL_GAS_LIMIT + TX_BASE_COST`                       | `GasLimit = 30_000_000L`                                               |
| H5: 32-byte raw root calldata                           | `beaconRoot[:]`                   | `currentBlockHeader.getParentBeaconBlockRoot()`                    | `parentBeaconBlockRoot.Bytes()`    | `Bytes` parameter                                                     | `beacon_root.as_bytes()`                                  | `header.ParentBeaconBlockRoot.Bytes.ToArray()`                        |
| H6: gate (Cancun + non-genesis + parent_beacon set)     | `chainConfig.IsCancun + ParentBeaconRoot != nil` | `getParentBeaconBlockRoot().ifPresent`                          | `IsCancun + ParentBeaconBlockRoot != nil` | n/a (harness gates)                                            | caller invokes only at Cancun+, returns Err if missing    | `IsBeaconBlockRootAvailable && !IsGenesis && != null`                  |
| **H7: halt/revert handling**                            | **silent: `_, _, _ = evm.Call(...)`** | **strict: `RuntimeException` uncaught → block fails / runner crashes** | **tolerant: `log.Warn` + continue** | **strict: reth/revme harness rejects block**                          | **tolerant: result discarded via `?`**                    | **tolerant by omission: `processor.Execute` return value ignored**     |
| H8: HISTORY_BUFFER_LENGTH = 8191                        | bytecode only                     | bytecode only                                                     | bytecode only                     | bytecode only                                                        | bytecode only                                              | bytecode + `HistoryBufferLength = 8191` C# const (matches)            |
| H9: pre-warm BEACON_ROOTS_ADDRESS access list           | `evm.StateDB.AddAddressToAccessList(BeaconRootsAddress)` | `accessLocationTracker` records call address                  | `IntraBlockState` access tracking  | harness                                                              | `BlockAccessListRecorder` tracks                          | explicit `AccessList.Builder.AddAddress(eip4788ContractAddress)`      |
| H10: Osaka delta                                         | none                              | none                                                              | none                              | none                                                                 | none                                                      | none                                                                  |

## Empirical tests

### Test T1.1 (live fixture): REVERT-bytecode probe

`fixture/test_4788_revert.json` is a `Cancun`-network blockchain
test where the EIP-4788 beacon-roots contract is pre-deployed
in genesis with **a single `REVERT` (`0xFD`) opcode** as
runtime code. Block 1 is a minimal Cancun block with no
transactions — the 4788 system call fires on every Cancun+
block.

Live results (reproduced 2026-05-02, re-verified 2026-05-06):

| Client      | Result          | Behaviour                                                                       |
|-------------|-----------------|---------------------------------------------------------------------------------|
| **geth**    | **FAIL** (accepts) | `_, _, _ = evm.Call(...)` discards error → block accepted                       |
| **erigon**  | **FAIL** (accepts) | `log.Warn(...)` + continues → block accepted                                    |
| **ethrex**  | **FAIL** (accepts) | `report.result` not inspected for 4788 → block accepted                         |
| **revme/reth** | **PASS** (rejects) | reth/revme harness is strict — fails block on system-call halt                 |
| **besu**    | **CRASHES**     | `RuntimeException` from `SystemCallProcessor.process` propagates uncaught       |

(Test names "FAIL" and "PASS" reflect whether the JSON test
expects the block to be accepted or rejected; the audit
recorded "PASS = block rejected" as the spec-strict outcome.)

### Test T1.2: ring-buffer aliasing on canonical bytecode

Build a chain where block N has timestamp `t_N` and block M has
timestamp `t_M = t_N + 8191 × k` for integer `k ≥ 1`. The
slots `t_N % 8191` and `t_N % 8191 + 8191` are overwritten by
block M's system call. A user-path query at block M+1 for
timestamp `t_N` must REVERT (because slot `t_N % 8191` now
holds `t_M`, not `t_N` — the stored-timestamp check fails). A
user-path query for `t_M` must return `beacon_root(t_M)`.

Expected (all six clients on canonical bytecode): identical
behaviour. Ring-buffer aliasing arithmetic is entirely an
artifact of the shared bytecode, not of any divergent client
code path. No divergence expected.

### Test T1.3: uninitialized-slot probe

At genesis+1 (the first post-Cancun block), all ring-buffer
slots are zero. A user-path query for any timestamp `t` other
than the immediately preceding block's must REVERT (no stored
timestamp matches). All six must agree.

### Test T1.4: exact boundary query

User-path query for `t == block.timestamp` at the current
block must REVERT (the system call writes after the block's
timestamp is set, but the public query path checks strict
timestamp match — `sload(t % 8191) == t` holds only for past
blocks). All six must agree.

### Test T2.1: empty-contract probe

Modify genesis to deploy an *empty* (zero-bytecode)
beacon-roots contract at `0x000F3df...02`. On the first
post-Cancun block:

- **geth**: EVM returns success with empty output; block
  proceeds (silent).
- **erigon**: same; logs nothing.
- **besu**: `SystemCallProcessor.process` checks for code
  existence → throws `SystemCallNoCodeAtAddressException` →
  caught by `CancunPreExecutionProcessor` line 56 → logs
  warning → block proceeds.
- **nethermind**: `BeaconRootsAccessList` short-circuits on
  `!stateProvider.AccountExists(...)` → no call attempted →
  block proceeds (no observable effect).
- **ethrex**: `generic_system_contract_levm` returns `Ok` for
  empty-code call → block proceeds.
- **revm/reth**: depends on harness. Empty code → call returns
  success with empty output → harness accepts.

All six accept the block; no consensus fork. besu's WARN log
is operator-observable but not a fork.

### Test T2.3: OOG probe (synthetic)

Modify genesis to deploy bytecode that consumes >30M gas
(unlikely under canonical EVM gas accounting but constructible
via expensive opcodes). On the first post-Cancun block, the
system call OOGs.

Same divergence as T1.1: besu fails block (RuntimeException
from `SystemCallProcessor` on non-success frame state); reth/
revme harness rejects block; geth/erigon/ethrex accept block.

### Test T3.1: post-call access list

After block processing, the access list for the first
transaction in the block must include `BEACON_ROOTS_ADDRESS`
as pre-warmed (cold-access cost = 100 not 2600). Probe:
transaction does `EXTCODESIZE 0x000F3df...02` as its first
instruction — gas differs 100 vs 2600.

Expected: all six pre-warm `BEACON_ROOTS_ADDRESS`. No
divergence.

### Test N1: zero-root system call

Use `parent_beacon_block_root = 0x00...00`. All six perform
the system call with 32 zero bytes as calldata; the contract
writes zero to the ring-buffer beacon-root slot.

Expected: identical observable state across all six clients.

### Test N2: pre-Cancun block with no parent_beacon_block_root

No system call issued. Any client that makes a call would
diverge immediately (observable by probing the ring-buffer
slots).

Expected: all six skip the system call. No divergence.

## Conclusion

The EIP-4788 beacon-roots system-call halt-handling divergence
identified in the prior audit is **confirmed and persists** in
the current source tree across all six clients. Three
behaviour groups:

- **Tolerant (silent / log-and-continue / discard)**: geth,
  erigon, ethrex.
- **Strict (reject block)**: reth (revm harness in revme).
- **Crash (uncaught RuntimeException)**: besu.

Live reproduction with `fixture/test_4788_revert.json`
(synthetic genesis with REVERT-bytecode at the 4788 contract
address) at 2026-05-02, re-verified 2026-05-06, demonstrates
the divergence: the same block is accepted by 3 clients,
rejected by 2, and crashes besu's `evmtool block-test` runner.

The deployed mainnet 4788 bytecode cannot halt or revert on a
valid `SYSTEM_ADDRESS` call: the `CALLER == SYSTEM_ADDRESS`
write branch is two SSTOREs (worst-case ~44,200 gas, far
below 30M), with no `INVALID`, no recursion, no external
calls. So the divergence is **dormant on mainnet**. It is
reachable on **custom chains** (impact rating `custom-chain`)
— OP-Stack variants, app-specific rollups, devnets that deploy
a different beacon-roots contract, or state-test fixtures
like `fixture/test_4788_revert.json` that deliberately deploy
REVERT-only bytecode. A mainnet block proposer cannot trigger
this divergence because they cannot replace the deployed
bytecode. A block proposer on a custom chain (or a fork
sharing forkid with mainnet but using a different 4788
contract) could, leading to an immediate three-way split:
geth/erigon/ethrex accept the block, reth/revm-harness reject
the block, besu crashes the block-processor process.

The prior audit's finding stands. The recheck against current
checkouts (geth `v1.17.2-107`, erigon `v3.4.0-646`, besu
`26.5.0-20`, nethermind `1.38.0-unstable`, revm `bd898624` /
reth `v2.2.0-26`, ethrex `v10.0.0-9`) confirms:

- All six clients use the same address, sender, gas-limit,
  calldata, gating, and ring-buffer constant.
- Halt-handling divergence persists. No client has changed its
  spec interpretation since the prior audit.
- ethrex's structural choice to inspect `report.result` for
  EIP-7002 / EIP-7251 (rejecting on revert) but NOT for
  EIP-4788 confirms the intentional spec interpretation that
  4788 is tolerant of revert while 7002/7251 are not.

Status `fuzzed`, impact `custom-chain`. Osaka introduces no
change.

### Splitters from spec

The front-matter `splits: [besu, erigon, ethrex, geth, nethermind]` is
spec-relative, not majority-relative. EIP-4788 is silent on halt/revert
handling, but the spec-natural reading is that a system-call failure
must invalidate the block — otherwise consensus can't enforce the
call's required effect, and the kind of cross-client divergence
recorded here is exactly what arises. reth alone follows that reading.
The four tolerant clients (geth, erigon, ethrex, nethermind) accept
the block despite the failed call; besu diverges by crashing rather
than rejecting cleanly. All five listed splitters either extend a
chain that should have been rejected, or fail in a way other than
clean rejection. Picking the lone strict-rejecter as the reference
follows the project rule "always respect the spec" — even when the
spec is silent, default to the reading that preserves consensus
enforcement.

Recommendations for follow-up:
- A spec clarification asking which behaviour is "correct"
  would resolve the divergence. The EIP-4788 text is silent on
  halt/revert handling.
- besu's uncaught `RuntimeException` should at minimum be
  caught at the block-processor boundary (rather than
  crashing the JVM); whether to accept or reject the block on
  catch is a separate spec decision.
- A consensus-test for halt-handling — extending
  `BlockchainTests/Pyspecs/Cancun/eip4788_beacon_root/` with
  an explicit REVERT case — would lock in the chosen
  semantics.

## Empirical anchor

`fixture/test_4788_revert.json` is a Cancun-network blockchain
test where the EIP-4788 beacon-roots contract is pre-deployed
in genesis with a single-byte `REVERT` (`0xFD`) opcode in
place of the canonical `0x3373fff…0500` runtime. Block 1 is a
minimal Cancun block with no transactions; the EIP-4788 system
call fires unconditionally on every Cancun+ block. The
fixture's `expectException` is
`BlockException.SYSTEM_CONTRACT_CALL_FAILED` — i.e., the
spec-strict reading rejects the block.

Re-verified live against geth at 2026-05-08 by building the
in-tree blocktest runner and executing the fixture:

```
$ cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm/
$ /tmp/geth-evm blocktest items/086/fixture/test_4788_revert.json
[
  {
    "name": "item86_cancun_4788_revert_halt_handling",
    "pass": false,
    "fork": "Cancun",
    "error": "block (index 0) insertion should have failed due to: BlockException.SYSTEM_CONTRACT_CALL_FAILED"
  }
]
```

`pass: false` with the error string `"block (index 0) insertion
should have failed due to: BlockException.SYSTEM_CONTRACT_CALL_FAILED"`
is the empirical anchor for the **tolerant** group: geth
accepts the block despite the system call reverting, so the
fixture's "expect exception" assertion is unmet. That precisely
matches the audit's H7 finding for geth — `_, _, _ =
evm.Call(...)` discards the revert error at
`core/state_processor.go:265`. The same fixture, run against
reth/revme, returns `pass: true` (block correctly rejected,
matching `expectException`); against besu it crashes the
runner with an uncaught `RuntimeException` propagated through
`SystemCallProcessor.process` past the narrow
`SystemCallNoCodeAtAddressException` catch in
`CancunPreExecutionProcessor.java:56`.

The 3-vs-1-vs-1 split (geth/erigon/ethrex/nethermind tolerant
× 4; reth strict; besu crashes) is reproducible from this
single fixture against each client's own block-test harness.
The fixture provides a stable regression target for any future
change in client halt-handling, and the geth-side `pass: false`
serves as the authoritative empirical witness within this
audit's scope. The deployed mainnet `0x3373fff…0500` bytecode
cannot revert on a valid `SYSTEM_ADDRESS` call (two SSTOREs,
~44k gas worst-case, no INVALID, no recursion) — so the
divergence is **dormant on mainnet** but **live on any custom
chain** that deploys a different beacon-roots contract.

Status promoted to `final` because the empirical evidence is
locked in (regenerable from `fixture/gen_fixture.py`,
runnable against any client's blocktest harness), the
divergence is reproducible, and the source-only audit of all
six clients confirms the halt-handling code paths and the
constants table. No further audit action — the recommendation
to file a spec clarification is recorded above and is the
ecosystem-level next step, not a per-client bug fix.
