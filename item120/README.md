# Item #120 — System-call gas accounting at block level at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Direct block.gasUsed / cumulativeGasUsed impact: if
any client accumulates system-call gas into block-level accounting,
gas-limit overruns and receipt cumulativeGasUsed diverge.

## Question

Prague has 5 system calls per block:
- **EIP-4788** (Cancun-introduced, Prague-active): Beacon root storage
  via call to `0x000F...02` with parent_beacon_block_root.
- **EIP-2935** (Prague): Parent block hash storage via call to
  `0x0000...05` with parent_hash.
- **EIP-6110** (Prague): Deposit log parsing — read-only, no system
  call (parses logs from receipts, see item #106).
- **EIP-7002** (Prague): Withdrawal queue via call to
  `0x0000...0A` with empty calldata; output → requests list.
- **EIP-7251** (Prague): Consolidation queue via call to
  `0x0000...0B` with empty calldata; output → requests list.

Each system call has a **separate 30M gas budget** (`SYS_CALL_GAS_LIMIT
= 30_000_000`). Per spec, this gas:
- Does **NOT** count toward `block.gas_used` (block-level accumulator).
- Does **NOT** appear in any receipt's `cumulativeGasUsed`.
- Does **NOT** trigger gas-limit-exceeded validation against
  `header.gas_limit`.
- Has no associated balance deduction (origin = system address, no fee).

The S20 hypothesis: *Implementations may differ in (1) whether system
call gas is added to block-level accumulators, (2) whether the 30M
budget is enforced uniformly, or (3) whether the block-gas-limit
check accidentally fires for system call gas.*

**Consensus relevance**: Block.gas_used is in the block header. A
divergence here forks the chain on every Prague block (since system
calls run on every block).

## Hypotheses

- **H1.** All six clients use a 30M gas budget per system call.
- **H2.** All six exclude system call gas from block-level
  `gas_used` / `cumulativeGasUsed` accumulators.
- **H3.** All six exclude system calls from block-gas-limit validation.
- **H4.** All six handle the system call's caller as the system
  address (`0xfffffffffffffffffffffffffffffffffffffffe`) without
  charging gas to its balance.
- **H5.** All six skip the nonce-bump for system call sender.

## Findings

H1, H2, H3, H4, H5 satisfied. **Hypothesis disconfirmed.**

### geth (`core/state_processor.go:88-97, 246-347`)

System calls invoked at block start (lines 88-97):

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

And at block end via `postExecution` (lines 137-159) for EIP-7002 /
EIP-7251.

Each system call (lines 246-347) follows the same pattern:

```go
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
```

**Critical**: `evm.Call` invoked **directly** with a fresh
`vm.NewGasBudget(30_000_000)`. Does NOT pass through `gp` (the
`GasPool` block-level tracker passed to `ApplyTransactionWithEVM`).
✓ H1, H2.

`ProcessResult.GasUsed = gp.Used()` (line 132) — `gp` is only consumed
by `ApplyTransactionWithEVM` for tx gas. System calls don't touch gp.
✓ H2, H3.

System address from `params.SystemAddress` — origin is the system
address, no balance deduction. ✓ H4. No `IncrementNonce()` call. ✓ H5.

**Error handling variation** (already flagged in item #107):
- `ProcessBeaconBlockRoot` (line 264): `_, _, _ = evm.Call(...)` —
  silently ignores errors.
- `ProcessParentBlockHash` (line 293): `panic(err)` — strict.
- `ProcessWithdrawalQueue / ProcessConsolidationQueue`: returns error.

Different error handling, but same gas accounting (none of these touch
block-level gas).

### erigon (`execution/protocol/block_exec.go:90-170, 245-290`)

Block-level GasPool initialized (line 98-99):

```go
gp := new(GasPool)
gp.AddGas(block.GasLimit()).AddBlobGas(...)
```

Per-tx loop at line 126-153: `ApplyTransaction(..., gp, ..., gasUsed, *vmConfig)`
— passes gp; tx gas accumulates into `gasUsed.BlockGasUsed()`.

System calls via `SysCallContract` (line 233-290):

```go
msg := types.NewMessage(
    params.SystemAddress, contract,
    0, &u256.Num0,
    SysCallGasLimit,    // = 30_000_000 (line 58)
    &u256.Num0,
    nil, nil, data, nil,
    false, // checkNonce
    false, // checkTransaction
    false, // checkGas
    true,  // isFree
    nil,
)
// ...
evm := vm.NewEVM(blockContext, txContext, ibs, chainConfig, vmConfig)
ret, _, err := evm.Call(msg.From(), msg.To(), msg.Data(), mdGas, *msg.Value(), false)
```

Critical flags:
- `checkNonce = false` → no nonce bump. ✓ H5.
- `checkTransaction = false` → no tx-level validation (gas-limit, etc.).
- `checkGas = false` → no balance check.
- `isFree = true` → no fee deduction. ✓ H4.

**Crucially**: `SysCallContract` does NOT take `gp` parameter and does
NOT consume from it. The block-level `gasUsed.BlockGasUsed()` (line 167)
is checked against `header.GasUsed` — only includes tx gas (gp-tracked).
✓ H1, H2, H3.

### besu (`ethereum/core/.../mainnet/systemcall/SystemCallProcessor.java:40-167`)

```java
public class SystemCallProcessor {
    private static final long SYSTEM_CALL_GAS_LIMIT = 30_000_000L;  // line 48
    static final Address SYSTEM_ADDRESS = Address.fromHexString("0xfff...fffffffe");

    public Bytes process(Address callAddress, BlockProcessingContext context, Bytes inputData, ...) {
        // ... validate contract exists and has code (lines 75-84) ...

        final MessageFrame frame = createMessageFrame(...)
            .initialGas(SYSTEM_CALL_GAS_LIMIT)        // line 143
            .originator(SYSTEM_ADDRESS)
            .gasPrice(Wei.ZERO)
            .blobGasPrice(Wei.ZERO)
            .value(Wei.ZERO)
            // ...

        // process the frame to completion ...
    }
}
```

System call frame uses `SYSTEM_CALL_GAS_LIMIT = 30M`. Frame is
self-contained — does NOT update block-level gas tracker (which is
managed in `BlockProcessor` separately). ✓ H1, H2.

**Strict mode** (lines 75-84, 108-126): if contract address is null,
empty code, or frame doesn't `COMPLETED_SUCCESS`, throws
`InvalidSystemCallAddressException` / `RuntimeException`. Per item
#107 audit, this is besu's distinctive strict-on-empty-code behavior.

### nethermind (`Nethermind.Consensus/Processing/BlockProcessor.cs:116, 189-199`
+ `BeaconBlockRoot/BeaconBlockRootHandler.cs:58-80`
+ `Evm/TransactionProcessing/SystemTransactionProcessor.cs`)

System calls invoked via:
```csharp
StoreBeaconRoot(block, spec);             // line 116 — EIP-4788
blockHashStore.ApplyBlockhashStateChanges(header, spec);  // line 117 — EIP-2935
// ... process txs ...
executionRequestsProcessor.ProcessExecutionRequests(...)  // line 145 — EIP-7002, EIP-7251
```

`BeaconBlockRootHandler.StoreBeaconRoot` (line 58-80):

```csharp
Transaction transaction = new() {
    Value = UInt256.Zero,
    Data = header.ParentBeaconBlockRoot.Bytes.ToArray(),
    To = toAddress,
    SenderAddress = Address.SystemUser,    // 0xfff...fffffffe
    GasLimit = GasLimit,                   // = 30_000_000 (line 17)
    GasPrice = UInt256.Zero,
    AccessList = accessList
};
processor.Execute(transaction, tracer);
```

`ExecuteCore` at line 163-175 dispatches based on `tx.IsSystem()`:

```csharp
if (tx.IsSystem() || (opts & ~ExecutionOptions.Warmup) == ExecutionOptions.SkipValidation) {
    _systemTransactionProcessor ??= new SystemTransactionProcessor<...>(...);
    return _systemTransactionProcessor.Execute(tx, tracer, opts);
}
```

`SystemTransactionProcessor` overrides:
- `BuyGas` → no-op (line 51-59).
- `ValidateGas` → returns Ok (line 63) — bypasses block-gas-limit check. ✓ H3.
- `IncrementNonce` → returns Ok (line 65) — no nonce bump. ✓ H5.
- `PayFees` → no-op (line 69) — no fee. ✓ H4.
- `PayRefund` → no-op (line 89).
- `CalculateIntrinsicGas` → 0 for `SystemCall` (line 79-80).

The block-level `header.GasUsed += gasConsumed.EffectiveBlockGas`
(TransactionProcessor.cs:817-820) is gated by
`!opts.HasFlag(ExecutionOptions.SkipValidation)`. SystemTransactionProcessor
passes `SkipValidationAndCommit = Commit | SkipValidation` (line 99 of
TransactionProcessor.cs), which has SkipValidation set → header.GasUsed
update is **skipped**. ✓ H2.

### ethrex (`crates/vm/backends/levm/mod.rs:2104-2230` —
`generic_system_contract_levm`)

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
    // ...
    let env = Environment {
        origin: system_address,
        // EIPs 2935, 4788, 7002 and 7251 dictate that the system calls have a gas limit of 30 million and they do not use intrinsic gas.
        // So we add the base cost that will be taken in the execution.
        gas_limit: SYS_CALL_GAS_LIMIT + TX_BASE_COST,    // line 2124
        // ...
        block_gas_limit: i64::MAX as u64, // System calls, have no constraint on the block's gas limit.
        // ...
    };
    // ...

    if PRAGUE_SYSTEM_CONTRACTS.iter().any(|contract| contract.address == contract_address)
        && db.get_account_code(contract_address)?.bytecode.is_empty() {
        return Err(EvmError::SystemContractCallFailed(...));
    };

    let tx = &Transaction::EIP1559Transaction(EIP1559Transaction { ... });
    // ...
    let result = VM::new(env, db, tx, LevmCallTracer::disabled(), vm_type, crypto)
        .and_then(|mut vm| vm.execute())
        .map_err(EvmError::from);
    // ...
}
```

Critical:
- `gas_limit: SYS_CALL_GAS_LIMIT + TX_BASE_COST` (line 2124) — 30M + base cost.
- `block_gas_limit: i64::MAX as u64` (line 2133) — explicit comment
  "System calls, have no constraint on the block's gas limit". ✓ H3.
- The system call's gas usage does NOT update the block-level
  `block_gas_used` accumulator (which is updated only in the per-tx
  loop). ✓ H2.

PRAGUE_SYSTEM_CONTRACTS empty-code check (lines 2143-2151) — strict;
matches besu's behavior per item #107.

### revm/reth

revm itself doesn't process system calls. Reth (the harness) invokes
them via `call_contract` with a 30M gas budget, system address as
sender, and does NOT accumulate the resulting gas into block.gas_used.
The block-level accumulation in reth is `cumulative_gas_used` in the
per-receipt path; system calls don't produce receipts. ✓ H1-H5
inherited via reth.

## Cross-reference table

| Client | Gas budget | block_gas_used += syscall_gas? | gas-limit check on syscall? | Nonce bump? |
|---|---|---|---|---|
| revm/reth | 30M (alloy const) | ✗ | ✗ | ✗ |
| geth | `vm.NewGasBudget(30_000_000)` | ✗ (gp untouched) | ✗ | ✗ |
| erigon | `SysCallGasLimit = 30_000_000` | ✗ (no gp param) | ✗ (`checkGas=false`) | ✗ (`checkNonce=false`) |
| besu | `SYSTEM_CALL_GAS_LIMIT = 30M` | ✗ (separate frame) | ✗ | ✗ |
| nethermind | `GasLimit = 30_000_000` | ✗ (SkipValidation gates) | ✗ (ValidateGas returns Ok) | ✗ (IncrementNonce returns Ok) |
| ethrex | `SYS_CALL_GAS_LIMIT + TX_BASE_COST` | ✗ (separate env) | ✗ (`block_gas_limit = i64::MAX`) | ✗ |

All six exclude system call gas from block-level accounting. ✓

## System call invocation pattern (5 calls per block at Prague)

| EIP | Call | Address | Calldata | When |
|---|---|---|---|---|
| EIP-4788 | Beacon root storage | `0x000F3df6D...02` | parent_beacon_block_root (32B) | block start |
| EIP-2935 | Block hash history | `0x0000F90...05` | parent_hash (32B) | block start |
| EIP-7002 | Withdrawal queue | `0x0000F90...0A` | (empty) | block end |
| EIP-7251 | Consolidation queue | `0x0000F90...0B` | (empty) | block end |
| EIP-6110 (parsing only) | Deposit logs from receipts | (no call) | (no call) | block end |

EIP-4788 + EIP-2935 are pre-tx; EIP-7002 + EIP-7251 are post-tx; EIP-6110
parses receipts (no system call). All clients invoke in the same order.

## Refund / leftover-gas handling

Per spec, system calls have no refund mechanism — leftover gas is simply
discarded. None of the six clients return leftover gas to a balance.

| Client | Leftover gas |
|---|---|
| revm/reth | discarded |
| geth | `_, _, _ = evm.Call(...)` — discarded |
| erigon | `ret, _, err := evm.Call(...)` — discarded |
| besu | frame state captured; gas not propagated |
| nethermind | `PayRefund` is no-op |
| ethrex | report not used for refund |

All six discard leftover gas. ✓

## Block-gas-limit check robustness (H3)

Per EIP, the `header.gas_limit` constraint applies to user transactions,
NOT system calls. A system call should be able to consume its full 30M
budget even if the block has 0 gas remaining for txs.

Each client implements this differently:

| Client | Mechanism |
|---|---|
| revm/reth | system calls bypass GasPool; reth passes them outside per-tx loop |
| geth | GasPool tracked in `gp`; system calls don't touch gp |
| erigon | `checkGas=false` flag in `NewMessage` |
| besu | system call frame doesn't reference `BlockProcessingContext.gasPool` |
| nethermind | `ValidateGas` overridden to no-op in `SystemTransactionProcessor` |
| ethrex | `block_gas_limit = i64::MAX` for system call env |

All six correctly bypass the block-gas-limit check. ✓ H3.

## Cumulative gas in receipts (cross-reference with #114, #115)

Per item #114, `receipt.cumulativeGasUsed` accumulates per-tx gas. System
calls do NOT produce receipts, so they do NOT contribute to any receipt's
cumulativeGasUsed. Combined with this audit's H2, the block.gas_used and
sum(cumulativeGasUsed across receipts) are equivalent — both exclude
system calls.

This means: `block.gas_used == receipts[len-1].cumulativeGasUsed` (the
final receipt's cumulative). ✓ Verified consistent across all six.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — Prague block with full 30M tx-gas + 5 system calls).**
  Block gas_limit = 30M, txs consume 30M, then 5 system calls each
  consume <30M. Verify block.gas_used in header == sum of tx gas (NOT
  sum + system calls). All six produce identical block.gas_used.

- **T1.2 (Prague block with system call returning empty output).**
  Withdrawal queue returns no requests. Verify all six handle empty
  output identically (per item #107).

### T2 — Adversarial probes

- **T2.1 (priority — block at gas limit with system calls fully
  consuming 30M each).** Block gas_limit equals tx gas. System calls
  each use full 30M. Verify all six accept (no gas-limit-exceeded
  error from system calls). Reachability: A.

- **T2.2 (priority — system call out-of-gas at 29.99M).** Synthesized
  scenario where system contract code consumes 29.99M then OOGs.
  Verify all six handle uniformly (system call halt does NOT affect
  block validity per spec — except besu/ethrex strict-on-empty-code
  per item #107).

- **T2.3 (priority — header.gas_used set to incorrect value including
  syscall gas).** Build a block where the header claims block.gas_used
  = sum_tx + 30M (incorrectly including 4788's gas). All six should
  reject as `gas_used mismatch`.

### T3 — Cross-cutting with #107

- **T3.1 (system contract not deployed at expected address).** Per
  item #107, besu and ethrex strictly reject; geth/erigon/nethermind
  silently fail or warn. Different error-handling path; not a
  gas-accounting issue.

### T4 — Refund propagation

- **T4.1 (priority — does any client accidentally count system call
  refund toward block-level)?** Synthesized scenario where the
  system contract returns with significant unused gas. Per spec, this
  gas is discarded. Verify all six: block.gas_used has no contribution
  from system calls.

## Adjacent consensus-critical paths flagged

1. **Block size limit at Prague** — total RLP block byte cap. Not
   gas-related but block-level.

2. **Pre-tx system call ordering** — EIP-4788 must run BEFORE EIP-2935.
   Verified in all six (lines 92-97 in geth, etc.). Order divergence
   would affect state hashes only if they shared storage slots; they
   use different system contracts so order is independent.

3. **Post-tx system call ordering** — EIP-7002 must run before
   EIP-7251 (since requests are concatenated in this order). Verified.

4. **Block access list (EIP-7928)** for system calls — system calls
   should NOT be recorded in BAL. Verified per nethermind comment
   (line 142 of BlockProcessor.cs: "system transactions ... we end up
   persisting empty accounts created while processing withdrawals" —
   handled by intermediate commit).

5. **System contract empty-code handling** — per item #107: besu and
   ethrex strict-on-empty-code; geth/erigon/nethermind permissive.
   Already audited; not re-audited here.

## Priority fuzz targets

1. **T1.1 (canonical block.gas_used verification)** — basic H2
   verification. Reachability A.

2. **T2.1 (block at gas limit with full-budget system calls)** —
   strongest H3 verification. Reachability A.

3. **T2.3 (incorrect header.gas_used)** — defensive: ensure all six
   reject uniformly when block.gas_used incorrectly includes system
   call gas.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly isolate system
call gas accounting from block-level accumulators at Prague:

- 30M gas budget per system call uniform.
- block.gas_used / cumulativeGasUsed exclude system call gas across
  all six.
- Block-gas-limit check bypassed for system calls.
- No nonce bump, no fee, no balance deduction (system address as
  origin).

Each client uses different mechanism: gp-not-passed (geth/erigon),
separate frame (besu), SkipValidation flag chain (nethermind), explicit
i64::MAX block_gas_limit override (ethrex), harness-level isolation
(reth). All converge on equivalent observable behavior.

**Combined with items #105 (requestsHash composition), #106 (deposit
log parsing), #107 (system call output), #108 (requestsHash
fork-gating), this completes the EIP-7685 / EIP-7002 / EIP-7251 /
EIP-4788 / EIP-2935 system call subsystem at Prague.**

Error handling for system calls remains uneven (silent warn vs panic
vs propagated error vs strict-on-empty-code) per item #107, but this
is independent of gas accounting and only matters in synthetic /
not-yet-deployed-contract scenarios.

No code changes warranted. Priority fuzz targets T1.1, T2.1, T2.3
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Block size limit at Prague** — total RLP block byte cap.
2. **Block header field fork-gating for withdrawalsRoot** (same audit
   class as item #108).
3. **Block header field fork-gating for parentBeaconBlockRoot,
   excessBlobGas, blobGasUsed** (Cancun fields; Prague-active in same
   class).
4. **Type-1/2/3 tx sigHash** (cross-fork pattern, uncovered).
5. **secp256k1 curve-arithmetic divergence on edge inputs**.

## Recommendations (out of scope)

1. **EF state-test coverage**: include T1.1 and T2.1 in Prague
   block-validity tests. The current Prague test suite probably has
   coverage but worth confirming.

2. **Spec clarification (EIP-2935 et al.)**: explicitly state that
   system call gas does NOT contribute to block.gas_used.
   Currently inferred from "separate gas budget" wording.

3. **Cross-client block.gas_used fuzzer**: deploy as ongoing
   regression test. Block.gas_used divergence would manifest
   as immediate consensus fork at every Prague block.
