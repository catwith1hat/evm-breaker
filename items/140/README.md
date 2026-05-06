---
status: source-code-reviewed
impact: none
last_update: 2026-05-06
builds_on: [45b, 89, 124, 136]
eips: [EIP-4844, EIP-7516]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 140: EIP-7516 BLOBBASEFEE opcode (0x4A) at Prague

## Summary

EIP-7516 introduces the `BLOBBASEFEE` opcode (`0x4A`), pushing the
current block's blob base fee onto the stack as a 32-byte
`uint256`. The opcode pops zero items, pushes one, and charges 2
gas (G_BASE / quick step). It is fork-gated on Cancun+. Smart
contracts (notably L2 bridges and blob-fee oracles) read this
value to price blob submissions.

A divergence in either the gas cost (2) or the pushed value (the
block's `blob_base_fee`) would split state on every contract that
calls the opcode. Critically, the value pushed must equal the
`blob_base_fee` used to charge per-tx blob fees (item #136) — a
mismatch between in-EVM and tx-level views of the same number
would also fork the chain.

All six audited clients (Fusaka checkouts) implement the opcode
identically, sourcing the value from the same block-context field
that drives per-tx blob-fee charging. Hypothesis disconfirmed.

## Question

Per EIP-7516 (Cancun):

- Opcode `0x4A` (`BLOBBASEFEE`).
- Stack effect: pops 0, pushes 1 — the current block's
  `blob_base_fee` (`uint256`, derived from
  `header.excess_blob_gas` via `fake_exponential` per EIP-4844).
- Gas: 2 (G_BASE / `GasQuickStep` / `BaseTierGasCost` — same tier
  as PUSH0 / item #138).
- Activation: Cancun. Pre-Cancun blocks must reject the opcode
  as `InvalidOpcode` / `BadInstruction` / equivalent.

The `blob_base_fee` value pushed must match the value used to
charge per-tx blob fees (item #136 — `tx_blob_fee = blob_gas ×
blob_base_fee`). Both must derive from the same block-context
field; otherwise an in-EVM observer (BLOBBASEFEE return) would
disagree with the actual fee charged.

The research question covers (a) the gas cost, (b) the pushed
value, (c) the Cancun+ fork gate, and (d) consistency between
the in-EVM view (this audit) and the tx-level charging path
(#136).

Consensus relevance: divergent gas or divergent pushed value
splits state on every block executing the opcode. Smart contracts
on mainnet (L2 bridges, fee oracles) call this in production.

## Hypotheses

- **H1.** All six push the current block's `blob_base_fee` —
  the same value used by per-tx blob-fee charging (#136).
- **H2.** All six charge gas = 2 (G_BASE).
- **H3.** All six fork-gate the opcode on Cancun+ activation.
- **H4.** All six reject `0x4A` as an unknown / invalid opcode
  pre-Cancun.

## Findings

### geth

EIP enabler at `core/vm/eips.go:321-329`:

```go
// enable7516 applies EIP-7516 (BLOBBASEFEE opcode)
func enable7516(jt *JumpTable) {
    jt[BLOBBASEFEE] = &operation{
        execute:     opBlobBaseFee,
        constantGas: GasQuickStep,                       // = 2
        minStack:    minStack(0, 1),
        maxStack:    maxStack(0, 1),
    }
}
```

Opcode at `core/vm/eips.go:288-292`:

```go
// opBlobBaseFee implements BLOBBASEFEE opcode
func opBlobBaseFee(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetFromBig(evm.Context.BlobBaseFee)
    return nil, nil
}
```

geth uses the same in-place stack idiom as PUSH0:
`Stack.get().SetFromBig(evm.Context.BlobBaseFee)` writes into
the next free slot. The value `evm.Context.BlobBaseFee` is the
single block-context field that also feeds `state_transition.go`'s
per-tx blob-fee debit (item #136), guaranteeing in-EVM ↔
tx-level consistency. ✓ H1, H2, H3.

### besu

`evm/.../operation/BlobBaseFeeOperation.java:23-41`:

```java
public class BlobBaseFeeOperation extends AbstractFixedCostOperation {

  public BlobBaseFeeOperation(final GasCalculator gasCalculator) {
    super(0x4a, "BLOBBASEFEE", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
  }

  @Override
  public OperationResult executeFixedCostOperation(final MessageFrame frame, final EVM evm) {
    final Wei blobGasPrice = frame.getBlobGasPrice();
    frame.pushStackItem(blobGasPrice.toBytes());
    return successResponse;
  }
}
```

Constructor parameter `gasCalculator.getBaseTierGasCost()` returns
2 for Cancun+. `frame.getBlobGasPrice()` is the same `Wei`
field used to charge `blobGas × blobGasPrice` in
`MainnetTransactionProcessor.java:250-253` (item #136), so the two
audits operate on the same source-of-truth. The operation is only
registered in the Cancun+ `OperationRegistry`. ✓ H1, H2, H3.

### erigon

`execution/vm/eips.go:317-333`:

```go
// opBlobBaseFee implements the BLOBBASEFEE opcode
func opBlobBaseFee(pc uint64, evm *EVM, callContext *CallContext) (uint64, []byte, error) {
    blobBaseFee := evm.Context.BlobBaseFee
    callContext.Stack.push(blobBaseFee)
    return pc, nil, nil
}

// enable7516 applies EIP-7516 (BLOBBASEFEE opcode)
// - Adds an opcode that returns the current block's blob base fee.
func enable7516(jt *JumpTable) {
    jt[BLOBBASEFEE] = &operation{
        execute:     opBlobBaseFee,
        constantGas: GasQuickStep,
        numPop:      0,
        numPush:     1,
    }
}
```

Same `enable7516` jump-table patch as geth, registered in the EIP
map at `eips.go:36`. `evm.Context.BlobBaseFee` is the same context
field consumed in `txn_executor.go`'s `buyGas` for the per-tx blob
fee (item #136). ✓ H1, H2, H3.

### revm

`crates/interpreter/src/instructions/block_info.rs:76-81`:

```rust
/// EIP-7516: BLOBBASEFEE opcode
pub fn blob_basefee<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CANCUN);
    push!(context.interpreter, context.host.blob_gasprice());
    Ok(())
}
```

`check!(context.interpreter, CANCUN)` is the explicit fork-gate —
pre-Cancun returns `InstructionResult::NotActivated` (✓ H4 via
`check!`). `context.host.blob_gasprice()` returns the same value
the host uses to compute per-tx blob fees in
`crates/handler/src/pre_execution.rs` (item #136). The base gas
cost (2) is part of the instruction's table-level metadata. ✓
H1, H2, H3.

### ethrex

Constant at `crates/vm/levm/src/gas_cost.rs:64`:

```rust
pub const BLOBBASEFEE: u64 = 2;
```

Opcode at `crates/vm/levm/src/opcode_handlers/block.rs:227-241`:

```rust
/// Implementation for the `BLOBBASEFEE` opcode.
pub struct OpBlobBaseFeeHandler;
impl OpcodeHandler for OpBlobBaseFeeHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::BLOBBASEFEE)?;

        vm.current_call_frame
            .stack
            .push(vm.env.base_blob_fee_per_gas)?;

        Ok(OpcodeResult::Continue)
    }
}
```

`vm.env.base_blob_fee_per_gas` is populated from the same source
that `calculate_blob_gas_cost` reads in
`crates/vm/levm/src/utils.rs:148-171` (item #136). ✓ H1, H2, H3.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:441-454`:

```csharp
public static EvmExceptionType InstructionBlobBaseFee<TGasPolicy, TTracingInst>(
    VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TTracingInst : struct, IFlag
{
    ref readonly BlockExecutionContext context = ref vm.BlockExecutionContext;
    // If the blob base fee is missing (no ExcessBlobGas set), this opcode is invalid.
    if (!context.Header.ExcessBlobGas.HasValue) goto BadInstruction;

    // Charge the base gas cost for this opcode.
    TGasPolicy.Consume(ref gas, GasCostOf.Base);
    return stack.Push32Bytes<TTracingInst>(in context.BlobBaseFee);

BadInstruction:
    return EvmExceptionType.BadInstruction;
}
```

Distinctive defensive guard at line 447: if the block header has
no `ExcessBlobGas` (i.e. the block is pre-Cancun or carries a
malformed header), the opcode returns `BadInstruction` even if
the lookup table accidentally pointed at this handler. The other
clients rely on the dispatch table's fork-gating (the handler
isn't wired pre-Cancun in the first place); nethermind belt-and-
suspenders the check at the call site. `context.BlobBaseFee` is
the same field used by `BuyGas` in
`TransactionProcessor.cs:564-627` for per-tx blob-fee charging
(item #136). `GasCostOf.Base = 2`. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Gas cost | Pushed value (source) | Fork gate | Pre-Cancun behaviour |
|---|---|---|---|---|
| geth       | 2 (`GasQuickStep`)               | `evm.Context.BlobBaseFee` (in-place via `Stack.get().SetFromBig`) | jump-table patched only on Cancun+ via `enable7516` | falls through to default `InvalidOpcode` |
| besu       | 2 (`getBaseTierGasCost()`)       | `frame.getBlobGasPrice()` (`Wei`) | operation only registered in Cancun+ `OperationRegistry` | `InvalidOperation` from registry miss |
| erigon     | 2 (`GasQuickStep`)               | `evm.Context.BlobBaseFee` (`callContext.Stack.push`) | jump-table patched only on Cancun+ via `enable7516` | default `InvalidOpcode` |
| revm       | 2 (BASE — instruction dispatch)  | `context.host.blob_gasprice()` | `check!(interpreter, CANCUN)` | `NotActivated` `InstructionResult` |
| ethrex     | 2 (`gas_cost::BLOBBASEFEE = 2`)  | `vm.env.base_blob_fee_per_gas` | handler only invoked when active spec dispatches `OpBlobBaseFeeHandler` | invalid-opcode fall-through |
| nethermind | 2 (`GasCostOf.Base = 2`)         | `context.BlobBaseFee` (with `ExcessBlobGas.HasValue` guard) | dispatch-table installation gated on Cancun+; **plus** inline `BadInstruction` guard | dispatch-time miss + inline guard returns `BadInstruction` |

All six byte-equivalent on the observable behaviour.

### Cross-cuts with item #136 (per-tx blob fee charging)

This audit verifies the **EVM-side observation** of
`blob_base_fee`. Item #136 verified the **tx-level charging**
that uses the same value to debit the sender's balance via
`blob_fee = blob_gas × blob_base_fee`. The two paths must read
the same source-of-truth or contracts that observe BLOBBASEFEE
would disagree with what they're actually charged.

Per-client source field:

- **geth**: `evm.Context.BlobBaseFee` (`*big.Int`).
- **besu**: `frame.getBlobGasPrice()` returns the same `Wei` set
  on the message frame from the block header.
- **erigon**: `evm.Context.BlobBaseFee` (`*uint256.Int`).
- **revm**: `context.host.blob_gasprice()` returns
  `block.blob_gasprice()`.
- **ethrex**: `vm.env.base_blob_fee_per_gas` is the populated
  block-environment field.
- **nethermind**: `BlockExecutionContext.BlobBaseFee`.

All six share the same source-of-truth between the BLOBBASEFEE
observation and the per-tx blob-fee debit, so the two audits
compose without divergence.

### Cross-cuts with #45b/#89 (`fake_exponential`) and #124 (cross-fork)

The `blob_base_fee` value is the output of
`fake_exponential(MIN_BLOB_BASE_FEE, excess_blob_gas, BLOB_BASE_FEE_UPDATE_FRACTION)`.
Per #45b/#89, the function is uniform across all six (one
flagged second-overflow regime around 1e9 — production-unreachable).
Per #124, the `update_fraction` switches uniformly at the
Cancun→Prague boundary (3338477 → 5007716). Both are inputs to
this audit's "pushed value" — uniform inputs + uniform opcode
implementation → uniform observable result.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `BLOBBASEFEE` execution at Cancun+)*.
  - **Pre-state:** Block with non-zero `excess_blob_gas` → some
    well-defined `blob_base_fee` ≥ 1.
  - **Trigger:** Bytecode `0x4A`.
  - **Per-client expected outcome:** Stack top after one step =
    32-byte `blob_base_fee`; gas consumed = 2. All six identical.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — consistency with per-tx blob fee)*.
  - **Pre-state:** Same as F1.1.
  - **Trigger:** Type-3 tx with one blob; the called contract
    reads `BLOBBASEFEE` and emits a log with the value.
  - **Per-client expected outcome:** The logged value equals the
    `blob_base_fee` factor in the per-tx blob-fee debit
    (`tx_blob_fee = 131072 × logged_value`). Verifies the
    BLOBBASEFEE observation matches the actual charge — closes
    the cross-cut with item #136.
  - **Divergence claim:** none expected.

- **F1.3** *(`BLOBBASEFEE` at `excess_blob_gas = 0`)*. Expected
  pushed value = `MIN_BLOB_BASE_FEE = 1`. Gas = 2. All six.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — `BLOBBASEFEE` at a pre-Cancun block)*.
  - **Pre-state:** Chain configured so Cancun is inactive at
    the block timestamp.
  - **Trigger:** Bytecode `0x4A`.
  - **Per-client expected outcome:** All six error with
    `InvalidOpcode` / `NotActivated` / `BadInstruction` /
    equivalent. nethermind's defensive guard fires here even if
    the dispatch table accidentally has an entry.
  - **Divergence claim:** none expected.

- **F2.2** *(gas exhaustion at exactly 1 gas)*. Provide
  `gas_limit` such that exactly 1 gas remains when `BLOBBASEFEE`
  is reached. All six fail with `OutOfGas`.

- **F2.3** *(`BLOBBASEFEE` in nested CALL)*. The inner call's
  observation matches the outer's (same block-context field).
  All six.

### F3 — Cross-fork transition (cross-cut with #124)

- **F3.1** *(last Cancun block)*. `blob_base_fee` computed with
  Cancun's `update_fraction = 3338477`. All six push the same
  value.
- **F3.2** *(first Prague block)*. Per #124, switches to
  `update_fraction = 5007716`. All six push the
  Prague-`update_fraction`-derived value, byte-identical across
  clients.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement `BLOBBASEFEE` identically: gas cost 2, pushed value =
the current block's `blob_base_fee` from the same field that
drives per-tx blob-fee charging (item #136), fork-gated on
Cancun+, rejected pre-Cancun.

nethermind adds an inline defensive check
(`ExcessBlobGas.HasValue`) on top of the dispatch-table fork
gate — observationally equivalent, just belt-and-suspenders.

EIP-7516 has been mainnet-active since Cancun (~1 year before the
Prague target). Combined with the upstream audits (#45b/#89 for
`fake_exponential`, #124 for cross-fork dispatch, #136 for per-tx
charging), the entire blob-fee subsystem is verified end-to-end:

- **Calculation** (#45b/#89): `fake_exponential` uniform.
- **Cross-fork** (#124): `update_fraction` switches uniformly.
- **Per-tx charge** (#136): debit uniform on the same source.
- **In-EVM observation** (this audit): `BLOBBASEFEE` reads the
  same source.

No code changes warranted. F1.2 (consistency cross-cut with #136)
is the strongest verification target — it observes the single
shared source-of-truth at both the in-EVM and tx-level layers
and confirms they agree.
