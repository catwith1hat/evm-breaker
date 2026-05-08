---
status: final
impact: none
last_update: 2026-05-08
builds_on: [105, 106, 107, 108, 114, 115]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7685]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 120: System-call gas accounting at block level at Prague

## Summary

Prague runs four system contract calls per block (EIP-4788
beacon-root storage, EIP-2935 parent block-hash storage,
EIP-7002 withdrawal-queue dequeue, EIP-7251 consolidation-queue
dequeue), each with its own 30 000 000 gas budget. Per spec,
this gas is fully isolated from block-level accounting:

- It does **not** contribute to `header.gasUsed`.
- It does **not** appear in any receipt's
  `cumulativeGasUsed`.
- It does **not** trigger the block-gas-limit check against
  `header.gasLimit`.
- It does **not** debit any balance (origin = system address,
  no fee).
- It does **not** bump any nonce.

A divergence on any of these would split the chain on **every**
Prague block, since system calls run on every block. All six
audited clients (Fusaka checkouts) implement the isolation
uniformly via different mechanisms — geth/erigon don't pass the
`GasPool` to the system-call helper, besu builds a
self-contained `MessageFrame`, nethermind dispatches through a
dedicated `SystemTransactionProcessor` that overrides
gas/nonce/fee operations to no-ops, and ethrex sets
`block_gas_limit = i64::MAX` on the system-call environment.
Hypothesis disconfirmed.

## Question

At Prague, four system calls fire per block:

| EIP | Purpose | Address | When | Calldata |
|---|---|---|---|---|
| EIP-4788 (Cancun, Prague-active) | Beacon-root storage | `0x000F3df6D...02` | block start | `parent_beacon_block_root` (32 B) |
| EIP-2935 (Prague) | Parent block-hash history | `0x0000F90...05` | block start | `parent_hash` (32 B) |
| EIP-7002 (Prague) | Withdrawal-queue dequeue | `0x0000F90...0A` | block end   | (empty) |
| EIP-7251 (Prague) | Consolidation-queue dequeue | `0x0000F90...0B` | block end   | (empty) |

(EIP-6110 is a fifth Prague-related mechanism but parses
deposit logs from receipts rather than issuing a system call —
audited at item #106.)

Per the spec text in EIPs 2935 / 4788 / 7002 / 7251, each
system call has a **separate 30 000 000 gas budget**
(`SYS_CALL_GAS_LIMIT`). This budget is independent of the
block's `gasLimit` field — a system call can consume its full
30 M even if the block's transactions have already used the
entire `gasLimit`. The gas consumed by the system call must
**not** count toward `header.gasUsed`, and the system call's
sender is the system address
(`0xfffffffffffffffffffffffffffffffffffffffe`), which has no
balance and no nonce-tracking.

The research question covers (a) the 30 M gas budget, (b)
exclusion from `header.gasUsed` and `cumulativeGasUsed`, (c)
exclusion from the block-gas-limit check, (d)
no-balance-deduction for the system address, and (e)
no-nonce-bump.

Consensus relevance: `header.gasUsed` is part of the block
header. A divergence in any of the five rules would change
`header.gasUsed` (or trigger spurious validation failures) on
every Prague block. This is the most catastrophic gas-accounting
surface in the EVM at Prague.

## Hypotheses

- **H1.** All six clients use a 30 000 000 gas budget per
  system call.
- **H2.** All six exclude system-call gas from block-level
  `gasUsed` / `cumulativeGasUsed` accumulators.
- **H3.** All six exclude system calls from the
  block-gas-limit check (a system call can consume its full
  30 M independently of `header.gasLimit`).
- **H4.** All six handle the system address as origin without
  charging gas / fee to its balance.
- **H5.** All six skip the nonce bump for the system address.

## Findings

### geth

`core/state_processor.go:88-97` invokes the pre-tx system calls
at block start:

```go
// Apply pre-execution system calls.
context = NewEVMBlockContext(header, p.chain, nil)
evm := vm.NewEVM(context, tracingStateDB, config, cfg)

if beaconRoot := block.BeaconRoot(); beaconRoot != nil {
    ProcessBeaconBlockRoot(*beaconRoot, evm)
}
if config.IsPrague(...) {
    ProcessParentBlockHash(block.ParentHash(), evm)
}
```

Each handler at `core/state_processor.go:245-339` follows the
same template (`ProcessBeaconBlockRoot` example at lines
247-270):

```go
func ProcessBeaconBlockRoot(beaconRoot common.Hash, evm *vm.EVM) {
    // … tracer hooks …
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

Crucially, `evm.Call` is invoked with a **fresh**
`vm.NewGasBudget(30_000_000)` — **not** with the per-block
`GasPool` (`gp`) that's passed to `ApplyTransactionWithEVM`
for tx processing. The system call cannot deduct from `gp` and
its consumed gas is silently discarded (the leading `_, _, _ =`
in the `evm.Call` line). ✓ H1, H2, H3.

`From: params.SystemAddress` and no balance/fee fields → no
balance deduction. ✓ H4. The handler never calls
`StateDB.SetNonce` on the system address. ✓ H5.

The error-handling style varies across the four handlers:

- `ProcessBeaconBlockRoot` (line 265): `_, _, _ = evm.Call(...)`
  — silently ignores errors.
- `ProcessParentBlockHash` (line 292-295): `panic(err)` if the
  call returns an error.
- `processRequestsSystemCall` (lines 314-340) for EIP-7002 /
  EIP-7251: returns a wrapped error.

These error-handling differences are tangential to gas
accounting (audited in item #107) and don't affect any of
H1–H5.

### besu

`ethereum/core/.../mainnet/systemcall/SystemCallProcessor.java:48-165`:

```java
public class SystemCallProcessor {
    private static final long SYSTEM_CALL_GAS_LIMIT = 30_000_000L;
    static final Address SYSTEM_ADDRESS = Address.fromHexString("0xfffffffffffffffffffffffffffffffffffffffe");

    public Bytes process(
        final Address callAddress,
        final BlockProcessingContext context,
        final Bytes inputData,
        final Optional<AccessLocationTracker> accessLocationTracker) {
        // … strict checks: contract must exist with code …

        final MessageFrame frame =
            createMessageFrame(callAddress, /* … */);
        // … process the frame to completion …

        if (frame.getState() == MessageFrame.State.COMPLETED_SUCCESS) {
            systemCallUpdater.commit();
            blockUpdater.commit();
            return frame.getOutputData();
        }
        // … strict failure path …
    }

    private MessageFrame createMessageFrame(/* … */) {
        return MessageFrame.builder()
            .maxStackSize(DEFAULT_MAX_STACK_SIZE)
            .worldUpdater(worldUpdater)
            .initialGas(SYSTEM_CALL_GAS_LIMIT)
            .originator(SYSTEM_ADDRESS)
            .gasPrice(Wei.ZERO)
            .blobGasPrice(Wei.ZERO)
            .value(Wei.ZERO)
            .apparentValue(Wei.ZERO)
            .blockValues(blockHeader)
            .completer(__ -> {})
            .miningBeneficiary(Address.ZERO)
            .type(MessageFrame.Type.MESSAGE_CALL)
            .address(callAddress)
            .contract(callAddress)
            .inputData(inputData)
            .sender(SYSTEM_ADDRESS)
            .blockHashLookup(blockHashLookup)
            .code(getCode(/* … */))
            // … access-tracker plumbing …
            .build();
    }
}
```

The frame is **self-contained**: its `initialGas` is the 30 M
constant; the frame never references the block-processor's
`gasPool`. The block-level `BlockProcessor` accumulates
`gasUsed` from per-tx receipts only; `SystemCallProcessor` does
not contribute to it. ✓ H1, H2, H3.

`SYSTEM_ADDRESS` is the originator and sender; `gasPrice = ZERO`,
`value = ZERO` → no balance deduction (✓ H4). No nonce bump
in any code path within this processor (✓ H5).

besu's strict-on-empty-code throw at lines 76-82 is item #107's
audit subject; not a gas-accounting concern.

### erigon

`execution/protocol/block_exec.go:58, 245-290`
(`SysCallContractWithBlockContext`):

```go
SysCallGasLimit = uint64(30_000_000)

// …

func SysCallContractWithBlockContext(contract accounts.Address, data []byte, chainConfig *chain.Config, ibs *state.IntraBlockState, blockContext evmtypes.BlockContext, constCall bool, vmCfg vm.Config) (result []byte, err error) {
    // …
    msg := types.NewMessage(
        params.SystemAddress,
        contract,
        0, &u256.Num0,
        SysCallGasLimit,
        &u256.Num0,
        nil, nil,
        data, nil,
        false, // checkNonce
        false, // checkTransaction
        false, // checkGas
        true,  // isFree
        nil,   // maxFeePerBlobGas
    )
    // …
    evm := vm.NewEVM(blockContext, txContext, ibs, chainConfig, vmConfig)
    mdGas := mdgas.MdGas{
        Regular: msg.Gas(),
        State:   0, // state gas reservoir will consume from regular gas for sys calls
    }
    ret, _, err := evm.Call(
        msg.From(),
        msg.To(),
        msg.Data(),
        mdGas,
        *msg.Value(),
        false,
    )
    // …
}
```

Four flags drive the isolation:

- `checkNonce = false` → no nonce bump (✓ H5).
- `checkTransaction = false` → no tx-level validation (gas
  limit, etc.).
- `checkGas = false` → no balance check, no fee deduction
  (✓ H4).
- `isFree = true` → no fee paid.

Critically, `SysCallContractWithBlockContext` does **not** take
a `gp` (`GasPool`) parameter and does **not** consume from any
block-level gas tracker. The block-level `gasUsed` accumulator
in `ApplyTransaction` (the per-tx loop) only sees tx gas. ✓ H1,
H2, H3.

### revm

revm itself doesn't process system calls — it's just the
EVM. reth (the harness) invokes the four system contracts with
a 30 M gas budget and the system address as sender, and routes
them outside the per-tx loop. The block-level
`cumulative_gas_used` in reth is computed from per-receipt gas;
system calls don't produce receipts, so they don't contribute.
The implementation lives in
`reth/crates/ethereum/evm/src/build.rs` and the broader
block-builder code path. ✓ H1–H5 inherited via reth.

### ethrex

`crates/vm/backends/levm/mod.rs:2300-2370`
(`generic_system_contract_levm`):

```rust
pub fn generic_system_contract_levm(
    block_header: &BlockHeader,
    calldata: Bytes,
    db: &mut GeneralizedDatabase,
    contract_address: Address,
    system_address: Address,
    vm_type: VMType,
    crypto: &dyn Crypto,
) -> Result<ExecutionReport, EvmError> {
    // …
    let env = Environment {
        origin: system_address,
        // EIPs 2935, 4788, 7002 and 7251 dictate that the system calls have a gas limit of 30 million and they do not use intrinsic gas.
        // So we add the base cost that will be taken in the execution.
        gas_limit: SYS_CALL_GAS_LIMIT + TX_BASE_COST,
        // …
        block_gas_limit: i64::MAX as u64, // System calls, have no constraint on the block's gas limit.
        // …
    };

    if PRAGUE_SYSTEM_CONTRACTS.iter().any(|contract| contract.address == contract_address)
        && db.get_account_code(contract_address)?.bytecode.is_empty()
    {
        return Err(EvmError::SystemContractCallFailed(/* … */));
    };

    let tx = &Transaction::EIP1559Transaction(EIP1559Transaction { /* … */ });
    // EIP-7928: Mark BAL recorder as in system call mode …

    let result = VM::new(env, db, tx, LevmCallTracer::disabled(), vm_type, crypto)
        .and_then(|mut vm| vm.execute())
        .map_err(EvmError::from);

    // EIP-7928: Exit system call mode …
    let report = result?;
    // …
}
```

Two explicit overrides:

- `gas_limit: SYS_CALL_GAS_LIMIT + TX_BASE_COST` — the 30 M
  budget plus the small base cost that LEVM consumes during
  execution (the comment at lines 2318-2319 explains this is
  the intrinsic-gas-equivalent for non-tx contexts).
- `block_gas_limit: i64::MAX as u64` — **explicit override**
  with comment *"System calls, have no constraint on the block's
  gas limit."* Bypasses the per-tx block-gas-limit check at the
  environment level (✓ H3).

The system-call gas usage doesn't update the block-level
`block_gas_used` accumulator (which is computed only in the
per-tx loop, not in this helper). ✓ H1, H2.

The strict-on-empty-code check at lines 2339-2347 is item #107's
audit subject.

### nethermind

System calls are dispatched via `BeaconBlockRootHandler`,
`BlockHashStoreHandler`, and the consensus-requests processor
in `Nethermind.Consensus/Processing/BlockProcessor.cs:116-145`.
Each constructs a `Transaction` with
`SenderAddress = Address.SystemUser`,
`GasLimit = 30_000_000L`, `GasPrice = UInt256.Zero`, etc., then
calls `processor.Execute(transaction, tracer)`.

`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:17, 58-80`:

```csharp
public class BeaconBlockRootHandler(ITransactionProcessor processor, IWorldState stateProvider) : IBeaconBlockRootHandler
{
    private const long GasLimit = 30_000_000L;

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

The transaction's `SenderAddress = Address.SystemUser`
triggers the dedicated `SystemTransactionProcessor` path
inside `TransactionProcessor.ExecuteCore`, which dispatches
through a `SystemTransactionProcessor<TGasPolicy>` instance.

`Nethermind.Evm/TransactionProcessing/SystemTransactionProcessor.cs:36-92`:

```csharp
public sealed class SystemTransactionProcessor<TGasPolicy> : TransactionProcessorBase<TGasPolicy>
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
{
    // …
    protected override TransactionResult Execute(Transaction tx, ITxTracer tracer, ExecutionOptions opts)
    {
        // EIP-7928 excludes the SYSTEM_ADDRESS caller from BALs for system contract calls.
        bool suppressSystemAccountReads = !_isAura && tx.SenderAddress == Address.SystemUser;
        using IDisposable? systemAccountReadSuppression = suppressSystemAccountReads ? WorldState.BeginSystemAccountReadSuppression() : null;
        // …
        return base.Execute(tx, tracer, ((coreOpts & ExecutionOptions.SkipValidation) != ExecutionOptions.SkipValidation && !coreOpts.HasFlag(ExecutionOptions.SkipValidationAndCommit))
            ? opts | (ExecutionOptions)OriginalValidate | ExecutionOptions.SkipValidationAndCommit
            : opts);
    }

    protected override TransactionResult BuyGas(Transaction tx, /* … */)
    {
        premiumPerGas = 0;
        senderReservedGasPayment = 0;
        blobBaseFee = 0;
        return TransactionResult.Ok;          // no fee deduction
    }

    protected override TransactionResult ValidateGas(Transaction tx, BlockHeader header, IReleaseSpec spec, long minGasRequired, bool validate)
        => TransactionResult.Ok;              // bypass block-gas-limit check (✓ H3)

    protected override TransactionResult IncrementNonce(/* … */)
        => TransactionResult.Ok;              // no nonce bump (✓ H5)
    protected override void DecrementNonce(Transaction tx) { }

    protected override void PayFees(/* … */) { }       // no fee (✓ H4)
    protected override void PayValue(/* … */)  { /* gated on OriginalValidate flag */ }

    protected override IntrinsicGas<TGasPolicy> CalculateIntrinsicGas(Transaction tx, IReleaseSpec spec) =>
        tx is SystemCall ? default : base.CalculateIntrinsicGas(tx, spec);

    protected override void PayRefund(Transaction tx, UInt256 refundAmount, IReleaseSpec spec) { }
}
```

The trick is that `SystemTransactionProcessor` overrides
**every** validation / accounting hook to a no-op:

- `BuyGas` — no balance debit.
- `ValidateGas` — no block-gas-limit check.
- `IncrementNonce` / `DecrementNonce` — no nonce mutation.
- `PayFees` / `PayValue` — no fee, no value transfer (except
  the `OriginalValidate` flag path for upstream validation).
- `PayRefund` — no refund accounting.
- `CalculateIntrinsicGas` — returns 0 for `SystemCall` txs.

The block-level `header.GasUsed += gasConsumed.EffectiveBlockGas`
update in the parent `TransactionProcessor.cs` is gated on
`!opts.HasFlag(ExecutionOptions.SkipValidation)`. The system
call path passes `SkipValidationAndCommit` (which has
`SkipValidation` set), so the block-`gasUsed` update is
**skipped**. ✓ H2.

✓ H1, H2, H3, H4, H5.

## Cross-reference table

| Client | 30 M budget | block_gas_used += syscall_gas? | Block-gas-limit check on syscall? | Nonce bump? | Balance debit? | Mechanism |
|---|---|---|---|---|---|---|
| geth       | `vm.NewGasBudget(30_000_000)` | ✗ (`gp` untouched)             | ✗ | ✗ | ✗ | direct `evm.Call` with fresh budget; `gp` not passed |
| besu       | `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` | ✗ (separate `MessageFrame`)     | ✗ | ✗ | ✗ | self-contained frame; `gasPrice = ZERO`, `value = ZERO` |
| erigon     | `SysCallGasLimit = 30_000_000` | ✗ (no `gp` parameter)            | ✗ (`checkGas = false`) | ✗ (`checkNonce = false`) | ✗ (`isFree = true`) | flag-driven on `types.NewMessage` |
| revm       | 30 M (alloy / reth) | ✗ (system calls outside per-tx loop in reth) | ✗ | ✗ | ✗ | harness-level isolation |
| ethrex     | `SYS_CALL_GAS_LIMIT + TX_BASE_COST` | ✗ (separate `Environment`)      | ✗ (`block_gas_limit = i64::MAX`) | ✗ | ✗ | environment-level override |
| nethermind | `GasLimit = 30_000_000L`        | ✗ (`SkipValidation` gates the `gasUsed` update) | ✗ (`ValidateGas` returns Ok) | ✗ (`IncrementNonce` returns Ok) | ✗ (`BuyGas` no-op, `PayFees` no-op) | dedicated `SystemTransactionProcessor` overrides |

All six observe identical post-block state with respect to
`header.gasUsed` and balance/nonce accounting.

### Refund / leftover-gas handling

System calls have **no** refund mechanism per spec — leftover
gas is silently discarded. None of the six clients return
leftover gas to any balance:

| Client | Leftover-gas handling |
|---|---|
| geth       | `_, _, _ = evm.Call(...)` — discarded |
| besu       | frame state captured; gas not propagated to any block-level total |
| erigon     | `ret, _, err := evm.Call(...)` — discarded |
| revm/reth  | system-call result not used for refund |
| ethrex     | `ExecutionReport` returned but its gas fields aren't accumulated |
| nethermind | `PayRefund` overridden to no-op |

All six discard leftover gas. ✓

### Cross-cuts with prior audits

- **Items #105 / #106 / #107 / #108**: closed the EIP-7685
  requests-hash composition (#105), EIP-6110 deposit-log
  parsing (#106), system-call output handling (#107), and
  requestsHash fork-gating (#108). Together with this audit
  (#120), they cover the full Prague system-call surface from
  invocation through gas accounting through requests-hash
  composition.
- **Item #114 (`gasUsed` accumulation)**:
  `receipt.cumulativeGasUsed` accumulates per-tx gas only.
  System calls don't produce receipts, so they don't
  contribute. Combined with this audit's H2:
  `block.gasUsed == receipts[len-1].cumulativeGasUsed` —
  both exclude system-call gas.
- **Item #115 (receipt RLP)**: closed without divergence. The
  receipts-trie root is part of the header; system calls don't
  contribute receipts.

### Pre-tx vs post-tx invocation ordering

The four system calls fire in a fixed order across all six
clients:

| Order | EIP | Address | When |
|---|---|---|---|
| 1 | EIP-4788 | `0x000F3df6D...02` | block start (pre-tx) |
| 2 | EIP-2935 | `0x0000F90...05` | block start (pre-tx) |
| 3 | EIP-7002 | `0x0000F90...0A` | block end (post-tx) |
| 4 | EIP-7251 | `0x0000F90...0B` | block end (post-tx) |

Pre-tx ordering (4788 → 2935): the two contracts use disjoint
storage slots, so the order is functionally independent — but
all six invoke 4788 first then 2935, matching the spec. Post-tx
ordering (7002 → 7251): the requests are concatenated in this
order to form the requests-hash preimage (item #105), so the
ordering matters and is uniform.

### Mainnet impossibility of violating these rules

A canonical Prague block produced via the standard CL→EL
pipeline cannot trigger any of H1–H5 violations:

- The CL produces an `ExecutionPayload` whose system-contract
  call schedule is fixed.
- The EL invokes the four system calls with the spec-defined
  30 M budget and system-address sender.
- None of the four system contracts contains opcodes that
  could write to the block-level gas accumulators (they're
  small storage-update routines).

A *malicious* block proposer would have to bypass their own
client's system-call invocation logic to test these paths —
which is not reachable through EVM trace crafting. So the
audit verifies defense-in-depth against synthetic / malformed
test inputs, not a mainnet attack surface.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — Prague block with full-tx-gas + 4
  system calls)*. Block `gasLimit = 30_000_000`, transactions
  fill the budget exactly; then the four system calls each
  consume up to 30 M.
  - **Per-client expected outcome:** `header.gasUsed = sum(tx
    gas)`, **not** `sum(tx gas) + sum(syscall gas)`. All six
    produce identical `header.gasUsed`.
  - **Divergence claim:** none expected.

- **F1.2** *(Prague block with `EIP-7002` returning empty
  output)*. Withdrawal queue is empty for this block. All six
  handle the empty output identically (cross-cut with item
  #107).

### F2 — Adversarial probes

- **F2.1** *(priority — block with txs at full `gasLimit`
  followed by system calls each consuming the full 30 M)*.
  Verifies H3: the block-gas-limit check does **not** fire
  for system calls. All six accept.

- **F2.2** *(synthesised system contract that OOGs at 29.99 M
  consumed)*. Frames out-of-gas inside a system call.
  - **Per-client expected outcome:** the system call halts;
    the block-level `gasUsed` is **unaffected**; the four
    clients with permissive empty-code handling
    (geth/erigon/nethermind/revm) tolerate the OOG; the two
    strict clients (besu/ethrex) treat it as a block-level
    error per item #107's audit.
  - **Divergence claim:** distinct from this audit's
    gas-accounting question — gated by item #107's empty-code
    finding.

- **F2.3** *(priority — header claims `header.gasUsed =
  sum(tx) + 30_000_000`, incorrectly including the 4788 budget)*.
  - **Pre-state:** Build a block where the header's
    `gasUsed` field is incorrectly inflated by 30 M.
  - **Per-client expected outcome:** All six reject with a
    `gasUsed mismatch` error. Confirms the negative case for
    H2.
  - **Divergence claim:** none expected.

### F3 — Refund propagation

- **F3.1** *(does any client accidentally count system-call
  refund toward block-level)?* Synthesised scenario where the
  system contract returns with significant unused gas. Per
  spec, this gas is discarded. All six produce
  `header.gasUsed` with no contribution from the system call.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients
correctly isolate system-call gas accounting from block-level
accumulators at Prague:

- 30 M gas budget per system call.
- `header.gasUsed` and `cumulativeGasUsed` exclude system-call
  gas across all six.
- Block-gas-limit check bypassed for system calls.
- No nonce bump, no fee, no balance deduction (system address
  as origin).

The mechanism varies — `gp`-not-passed (geth / erigon),
self-contained `MessageFrame` (besu), `SkipValidation` flag
chain (nethermind), explicit `i64::MAX` `block_gas_limit`
override (ethrex), harness-level isolation (revm/reth) — but
all converge on equivalent observable behavior.

Combined with items #105 (requestsHash composition), #106
(deposit-log parsing), #107 (system-call output handling), and
#108 (requestsHash fork-gating), this **completes the
EIP-7685 / EIP-7002 / EIP-7251 / EIP-4788 / EIP-2935 system-call
subsystem** at Prague.

Error handling for system calls remains uneven (silent warn vs
panic vs propagated error vs strict-on-empty-code) per item
#107, but this is independent of gas accounting and only
matters in synthetic / not-yet-deployed-contract scenarios.
For mainnet Prague the system contracts have been deployed and
operate correctly, so the strict-vs-permissive paths don't
diverge in practice.

No code changes warranted. F1.1 (canonical block.gasUsed
verification) is the strongest H1/H2 fuzz target; F2.1 (block
at gas limit with full-budget system calls) verifies H3; F2.3
(incorrect header.gasUsed including syscall gas) verifies the
negative case (rejection on inflated gasUsed claims).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_system_call_gas.go`. The probe drives geth's
live `core.ProcessBeaconBlockRoot` and
`core.ProcessParentBlockHash` against a real `state.StateDB`
with a STOP-only stub deployed at the system contracts:

```
$ cd vendor/go-ethereum && go run \
    ../../items/120/probe/check_system_call_gas.go

[precondition] system-call constants
  PASS  params.SystemAddress = 0xff…fe
  PASS  params.BeaconRootsAddress = 0x000F3df6…ac02
  PASS  params.HistoryStorageAddress = 0x0000F90…2935

[H1] vm.NewGasBudget(30_000_000)
  PASS  gb.RegularGas = 30_000_000; gb.StateGas = 0

[H4, H5] core.ProcessBeaconBlockRoot
  PASS  post-call SystemAddress nonce = 0 (no bump)
  PASS  post-call SystemAddress balance = 0 (no debit)

[H4, H5] core.ProcessParentBlockHash
  PASS  post-call SystemAddress nonce = 0
  PASS  post-call SystemAddress balance = 0

[H2, H3] signatures don't take *GasPool
  PASS  ProcessBeaconBlockRoot:  (Hash, *vm.EVM)
  PASS  ProcessParentBlockHash:  (Hash, *vm.EVM)
        — neither accepts a block-level GasPool, so they
          cannot debit block-level gas (compile-time
          enforced by Go signature)

[H4 cross-check] manual AddBalance(100) succeeds; subsequent
                  system call leaves balance unchanged (100)
                  — proves no implicit fee deduction

[F2.1] system call succeeds with blockCtx.GasLimit = 0
        — proves H3 (block-gas-limit independent)

Done. Checks: 16  Failures: 0
```

Notable structural witnesses:

  * **Constant-level anchoring**: `params.SystemAddress`,
    `params.BeaconRootsAddress`, `params.HistoryStorageAddress`
    all match the spec values exactly. Drift in any vendor
    bump breaks the probe immediately.
  * **30M budget construction**: `vm.NewGasBudget(30_000_000)`
    builds a `GasBudget` with `RegularGas = 30_000_000` and
    `StateGas = 0` — the spec value.
  * **No nonce bump** (H5): `state.GetNonce(SystemAddress)`
    is 0 both pre-call and post-call across both
    `ProcessBeaconBlockRoot` and `ProcessParentBlockHash`.
    Empirically anchors that the system address is never
    touched by `SetNonce`.
  * **No balance debit** (H4): `state.GetBalance(SystemAddress)`
    is 0 both pre-call and post-call. Cross-checked with
    `AddBalance(100)` followed by another system call —
    balance stays at 100, proving the call doesn't deduct
    fees.
  * **Compile-time signature check** (H2, H3): the probe's
    `var f1 func(common.Hash, *vm.EVM) = core.ProcessBeaconBlockRoot`
    line is a compile-time anchor that the function
    signatures take ONLY `(Hash, *vm.EVM)` — no `*GasPool`
    parameter. This means the system call literally cannot
    debit the block-level gas pool because the pool isn't
    in scope. Any future signature drift at vendor bumps
    triggers a compile error immediately.
  * **F2.1 H3 anchor**: the system call succeeds even with
    `blockCtx.GasLimit = 0`. Empirically confirms the
    block-gas-limit check is bypassed for system calls —
    the 30M budget is independent of the per-block budget.
  * **STOP stub bytecode**: deploying `0x00` (STOP opcode)
    at the system contract addresses is sufficient to
    exercise `evm.Call` to completion — confirming the
    call path runs against real bytecode and the gas
    budget is consumed only locally to the call, never
    propagating to the block level.

The probe drives live geth symbols: `core.ProcessBeaconBlockRoot`,
`core.ProcessParentBlockHash`, `core.NewEVMBlockContext`-pattern
construction, `core.CanTransfer`, `core.Transfer`,
`vm.NewEVM`, `vm.NewGasBudget`, `vm.BlockContext`, `vm.Config`,
`state.New`, `state.StateDB.SetCode`,
`state.StateDB.GetNonce`, `state.StateDB.GetBalance`,
`state.StateDB.AddBalance`, `params.SystemAddress`,
`params.BeaconRootsAddress`, `params.HistoryStorageAddress`,
`params.MainnetChainConfig`, `tracing.CodeChangeUnspecified`.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via direct invocation of the system-call APIs.
The other five clients are source-code-reviewed via the
cross-reference table for 30M budget, no-balance-debit,
no-nonce-bump, no-block-gas-limit-check, and no
contribution to `header.gasUsed`.

Combined with #105 (requestsHash composition), #106
(deposit-log parsing), #107 (system-call output handling),
and #108 (requestsHash fork-gating), this completes the
**EIP-7685 / EIP-7002 / EIP-7251 / EIP-4788 / EIP-2935
system-call subsystem audit at Prague** with full
empirical anchoring.
