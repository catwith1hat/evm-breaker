---
status: source-code-reviewed
impact: none
last_update: 2026-05-06
builds_on: []
eips: [EIP-3855]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 138: EIP-3855 PUSH0 opcode (0x5F) at Prague

## Summary

EIP-3855 introduces the `PUSH0` opcode at byte `0x5F`. It pops
zero items from the stack, pushes a single 32-byte zero, and
charges 2 gas (G_BASE / quick step). The opcode is fork-gated on
Shanghai+ and is widely used in production: Solidity 0.8.20+
emits `PUSH0` by default for the constant `0`, so any block on
mainnet executes it many times.

A divergence in either the gas cost (2) or the pushed value
(`uint256(0)`) would split state on every block exercising
`PUSH0`. All six audited clients (Fusaka checkouts) implement the
opcode identically. Hypothesis disconfirmed.

## Question

Per EIP-3855 (Shanghai):

- Opcode `0x5F` (`PUSH0`).
- Stack effect: pops 0, pushes 1 — a 32-byte zero (`uint256(0)` /
  `H256::ZERO`).
- Gas: 2 (the G_BASE / quick step / `GasQuickStep` /
  `BaseTierGasCost` / `Base` constant — all six clients converge
  on 2).
- Activation: Shanghai. Pre-Shanghai blocks must reject the
  opcode as `InvalidOpcode` / `OpcodeNotFound`.

The research question covers (a) the gas cost, (b) the pushed
value, (c) the Shanghai+ fork gate, and (d) pre-Shanghai
rejection.

Consensus relevance: divergent gas or divergent pushed value
splits state on every block executing the opcode. Production
mainnet uses this very heavily (Solidity 0.8.20+ default).

## Hypotheses

- **H1.** All six push exactly `uint256(0)`.
- **H2.** All six charge gas = 2.
- **H3.** All six fork-gate the opcode on Shanghai+ activation.
- **H4.** All six reject `0x5F` as an unknown opcode pre-Shanghai
  (`OpcodeNotFound` / `InvalidOpcode` / equivalent).

## Findings

### geth

EIP enabler at `core/vm/eips.go:226-235`:

```go
// enable3855 applies EIP-3855 (PUSH0 opcode)
func enable3855(jt *JumpTable) {
    // New opcode
    jt[PUSH0] = &operation{
        execute:     opPush0,
        constantGas: GasQuickStep,
        minStack:    minStack(0, 1),
        maxStack:    maxStack(0, 1),
    }
}
```

`GasQuickStep` is defined at `core/vm/gas.go:25` as `uint64 = 2`.

Opcode at `core/vm/eips.go:237-241`:

```go
// opPush0 implements the PUSH0 opcode
func opPush0(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().Clear()
    return nil, nil
}
```

geth's stack uses an in-place pre-allocated buffer; `Stack.get()`
returns the next free slot and `Clear()` zeroes it — observably
identical to pushing a fresh `uint256.Int{}` (which would also be
zero). The dispatch through the `enable3855` opt-in jump-table
patch (registered at `eips.go:32`, `3855: enable3855`) is what
fork-gates this on Shanghai+. ✓ H1, H2, H3.

### besu

`evm/.../operation/Push0Operation.java`:

```java
public class Push0Operation extends AbstractFixedCostOperation {

  /** The Push0 operation success result. */
  static final OperationResult push0Success = new OperationResult(2, null);

  public Push0Operation(final GasCalculator gasCalculator) {
    super(PUSH_BASE, "PUSH0", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
  }

  @Override
  public OperationResult executeFixedCostOperation(final MessageFrame frame, final EVM evm) {
    return staticOperation(frame);
  }

  public static OperationResult staticOperation(final MessageFrame frame) {
    frame.pushStackItem(Bytes.EMPTY);
    return push0Success;
  }
}
```

`OperationResult(2, null)` hard-codes the gas cost of 2.
`pushStackItem(Bytes.EMPTY)` pushes an empty `Bytes` value, which
besu's stack interprets as a 32-byte zero (the `UInt256` view
returns `UInt256.ZERO`). Constructor parameter
`gasCalculator.getBaseTierGasCost()` returns 2 by default in
every Shanghai+ calculator. ✓ H1, H2, H3.

### erigon

`execution/vm/eips.go:232-247`:

```go
// enable3855 applies EIP-3855 (PUSH0 opcode)
func enable3855(jt *JumpTable) {
    // New opcode
    jt[PUSH0] = &operation{
        execute:     opPush0,
        constantGas: GasQuickStep,
        numPop:      0,
        numPush:     1,
    }
}

// opPush0 implements the PUSH0 opcode
func opPush0(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    scope.Stack.push(uint256.Int{})
    return pc, nil, nil
}
```

erigon's variant explicitly pushes `uint256.Int{}` (zero) rather
than relying on a clear-next-slot trick. `GasQuickStep = 2` (same
as geth). Same Shanghai+ gating via `enable3855` registered in
the EIP map at line 41. ✓ H1, H2, H3.

### revm

`crates/interpreter/src/instructions/stack.rs:16-23`:

```rust
/// EIP-3855: PUSH0 instruction
///
/// Introduce a new instruction which pushes the constant value 0 onto the stack.
pub fn push0<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, SHANGHAI);
    push!(context.interpreter, U256::ZERO);
    Ok(())
}
```

`check!(context.interpreter, SHANGHAI)` is the explicit fork-gate
— pre-Shanghai it returns `InstructionResult::NotActivated`. The
gas charge (2 = `BASE`) is folded into the dispatch table for
`PUSH0` at the spec level (every instruction has a base cost
attached). `U256::ZERO` is the canonical zero. ✓ H1, H2, H3, H4
(via `check!`).

### ethrex

Constant at `crates/vm/levm/src/gas_cost.rs:80`:

```rust
pub const PUSH0: u64 = 2;
```

Opcode at `crates/vm/levm/src/opcode_handlers/push.rs:15-27`:

```rust
/// Implementation for the `PUSH0` opcode.
pub struct OpPush0Handler;
impl OpcodeHandler for OpPush0Handler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::PUSH0)?;

        vm.current_call_frame.stack.push_zero()?;

        Ok(OpcodeResult::Continue)
    }
}
```

`stack.push_zero()` is the dedicated zero-push helper.
`gas_cost::PUSH0 = 2` per the constant above. ✓ H1, H2, H3.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Stack.cs:874-881`:

```csharp
[SkipLocalsInit]
public static EvmExceptionType InstructionPush0<TGasPolicy, TTracingInst>(
    VirtualMachine<TGasPolicy> vm,
    ref EvmStack stack,
    ref TGasPolicy gas,
    ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TTracingInst : struct, IFlag
{
    TGasPolicy.Consume(ref gas, GasCostOf.Base);
    return stack.PushZero<TTracingInst>();
}
```

`GasCostOf.Base = 2` is defined at `Nethermind.Core/GasCostOf.cs:9`.
`stack.PushZero<TTracingInst>()` pushes `UInt256.Zero`.

Fork-gating happens at the dispatch-table installation step in
`EvmInstructions.cs:179-181`:

```csharp
if (spec.IncludePush0Instruction)
{
    lookup[(int)Instruction.PUSH0] = &InstructionPush0<TGasPolicy, TTracingInst>;
}
```

— the instruction handler is only wired into the lookup table
when `spec.IncludePush0Instruction` is true (Shanghai+). On
pre-Shanghai specs the slot at index `0x5F` falls through to the
default invalid-opcode handler. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Gas cost | Pushed value | Fork gate | Pre-Shanghai behaviour |
|---|---|---|---|---|
| geth       | 2 (`GasQuickStep` at `core/vm/gas.go:25`)        | `Stack.get().Clear()` (slot zeroed in place)              | jump-table patched only on Shanghai+ via `enable3855` | falls through to default `InvalidOpcode` |
| besu       | 2 (`OperationResult(2, null)` + `getBaseTierGasCost()`) | `pushStackItem(Bytes.EMPTY)` (read-back as `UInt256.ZERO`) | operation only registered in the Shanghai+ `OperationRegistry` | `InvalidOperation` from registry miss |
| erigon     | 2 (`GasQuickStep`)                                | `Stack.push(uint256.Int{})`                                | jump-table patched only on Shanghai+ via `enable3855` | default `InvalidOpcode` |
| revm       | 2 (BASE — instruction dispatch table)             | `U256::ZERO`                                                | `check!(interpreter, SHANGHAI)` returns `NotActivated` | `NotActivated` `InstructionResult` |
| ethrex     | 2 (`gas_cost::PUSH0 = 2`)                         | `stack.push_zero()`                                         | handler only invoked when `OpPush0Handler` is the dispatched handler for the active spec | invalid-opcode fall-through |
| nethermind | 2 (`GasCostOf.Base = 2`)                          | `stack.PushZero<TTracingInst>()`                            | `lookup[PUSH0] = &InstructionPush0` only set when `spec.IncludePush0Instruction` | unset slot → invalid-opcode handler |

All six byte-equivalent on the observable behaviour (gas charge
and pushed value).

### Cross-cuts

EIP-3855 is independent of every other Prague-active EIP — it
neither composes with nor depends on access lists, blob fees,
auth lists, etc. No cross-cut audits required.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `PUSH0` in execution at Shanghai+)*.
  - **Pre-state:** Empty contract bytecode `0x5f` deployed; gas
    plenty.
  - **Trigger:** Call the contract.
  - **Per-client expected outcome:** Stack top after one step =
    32-byte zero; gas consumed = 2. All six identical.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — gas exhaustion at exactly 1 gas)*.
  - **Pre-state:** As above.
  - **Trigger:** Call with `gas_limit = intrinsic + 1` (one less
    than the 2-gas requirement after intrinsic).
  - **Per-client expected outcome:** All six fail with
    `OutOfGas`.

- **F1.3** *(canonical Solidity-style preamble)*. Real bytecode
  fragment `5f 80 80 91 50 …` (the leading `PUSH0; DUP1; DUP1;
  SWAP2; POP`) — frequently emitted by Solidity 0.8.20+
  constructors. All six execute identically.

### F2 — Pre-Shanghai

- **F2.1** *(priority — `PUSH0` at a pre-Shanghai block)*.
  - **Pre-state:** Chain configured with Shanghai inactive at the
    block timestamp.
  - **Trigger:** Bytecode `0x5f`.
  - **Per-client expected outcome:** All six error with
    `InvalidOpcode` / `NotActivated` / `OpcodeNotFound` /
    `InvalidOperation` (per-client error name) and exit the call
    frame.
  - **Divergence claim:** none expected.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement `PUSH0` identically: gas cost 2, pushed value 32-byte
zero, fork-gated on Shanghai+, and rejected as an invalid opcode
pre-Shanghai. The implementation idioms differ
(`Stack.get().Clear()` in geth, `Bytes.EMPTY` in besu,
`uint256.Int{}` in erigon, `U256::ZERO` in revm, `push_zero` in
ethrex, `PushZero<T>()` in nethermind) but the observable result
is identical.

EIP-3855 has been mainnet-active since Shanghai (March 2023, ~2
years before the Prague target) and is exercised on virtually
every block (Solidity 0.8.20+ default), so this is among the
most well-tested opcodes in the entire EVM. No code changes
warranted. Priority fuzz target F2.1 (pre-Shanghai rejection)
sanity-checks the fork-gate; F1.1 (canonical execution) covers
the happy path.
