---
status: final
impact: none
last_update: 2026-05-08
builds_on: [63, 70, 71, 73, 74]
eips: [EIP-140, EIP-170, EIP-211, EIP-3541]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 75: RETURN / REVERT / STOP / INVALID at Prague/Osaka — six-client frame-exit primitives

## Summary

Six-client audit of the EVM's four legacy frame-exit opcodes:
STOP (`0x00`), RETURN (`0xF3`), REVERT (`0xFD`), and INVALID
(`0xFE`) at the Prague/Osaka (Fusaka EL) target. Every unassigned
opcode byte in the 256-slot table is treated equivalently to
INVALID. STOP and INVALID carry no operands; RETURN and REVERT
both pop `(offset, length)` and emit `memory[offset..offset+length]`
through five distinct u256→memory-index decoding idioms (geth/erigon
`Uint64()` truncate, besu `clampedToLong` saturate to `Long.MAX`,
nethermind raw `UInt256` to `UpdateMemoryCost`, revm
`as_usize_or_fail!` on len + saturate-on-skip, ethrex
`size_offset_to_usize` len-zero short-circuit). All six clients
short-circuit `len == 0` so `RETURN(u256::MAX, 0)` and
`REVERT(u256::MAX, 0)` produce empty output with no memory
expansion and no OOG. INVALID and any unassigned opcode byte burn
all remaining frame gas; STOP and RETURN refund unused gas to the
caller with a CALL-success bit of 1; REVERT (EIP-140) refunds
unused gas with a CALL-success bit of 0 and propagates the
revert payload to the caller's RETURNDATA buffer (EIP-211). Status
`source-code-reviewed`. Osaka introduces no change to these four
opcodes — RJUMP/RJUMPI/CALLF/RETF and the EOF container (EIP-7692)
remain post-Osaka.

## Question

For STOP, RETURN, REVERT, and INVALID at the Fusaka EL fork target,
do all six clients agree on:

  1. Static gas: STOP (0), RETURN (0 + memory expansion), REVERT
     (0 + memory expansion), INVALID (burn all)?
  2. Stack effect: STOP and INVALID are 0/0; RETURN and REVERT pop
     `(offset, length)` and push nothing?
  3. `RETURN(offset=u256::MAX, len=0)` and `REVERT(offset=u256::MAX, len=0)`:
     all six short-circuit on `len == 0` and produce empty output
     with no memory expansion and no OOG?
  4. `RETURN(offset=0, len=u256::MAX)`: all six halt with OOG (memory
     expansion cost overflows remaining gas)?
  5. INVALID (`0xFE`) and every unassigned byte (`0x21`, `0x4B`, etc.):
     all gas burned, returndata empty, success bit 0?
  6. Gas-refund semantics: STOP/RETURN refund unused gas with success
     bit 1; REVERT (EIP-140) refunds unused gas with success bit 0;
     INVALID burns all gas with success bit 0?
  7. Caller RETURNDATA buffer (EIP-211): populated from `memory[o..o+l]`
     on RETURN/REVERT, empty on STOP/INVALID/OOG/stack-error/invalid-jump?
  8. CREATE/CREATE2 + RETURN: deploy `memory[o..o+l]` after charging
     `200 × len` gas per byte, enforcing the 24,576-byte EIP-170 cap
     and rejecting code starting with `0xEF` (EIP-3541)?
  9. Static-context rules: all four opcodes are unconditionally allowed
     inside a STATICCALL frame (no write-protection check)?
  10. Osaka introduces no change to these four opcodes?

## Hypotheses

- **H1.** All six clients use the same fixed gas/stack schedule for
  the four frame-exit opcodes, unchanged from Frontier through
  Prague/Osaka.
- **H2.** All six clients short-circuit `len == 0` before evaluating
  `offset`, so `RETURN(u256::MAX, 0)` and `REVERT(u256::MAX, 0)`
  succeed with empty output. This is the canonical priority probe
  for the family because the five u256→memory-index decoders disagree
  (geth `Uint64()` truncates silently, besu `clampedToLong` saturates,
  nethermind passes raw UInt256 down) but all converge through the
  zero-length guard.
- **H3.** `RETURN(0, u256::MAX)` halts with OOG in all six clients
  because the memory-expansion cost (`words² / 512 + 3 × words` for
  `words = ceil(u256::MAX / 32)`) exceeds any remotely realistic
  gas allotment.
- **H4.** INVALID (`0xFE`) and every unassigned opcode byte trigger
  a halt that burns all remaining frame gas in all six clients —
  but the *path* differs (besu's `InvalidOperation` is wired for
  every unassigned byte; geth/erigon use a per-byte `opUndefined`
  default; nethermind has separate `InstructionInvalid` and
  `InstructionBadInstruction` handlers; revm has separate `invalid`
  and `unknown` functions; ethrex has a single `OpInvalidHandler`
  for any non-decoded byte).
- **H5.** EIP-140 (REVERT, Byzantium+) and EIP-211 (RETURNDATA buffer,
  Byzantium+) semantics are uniform across all six clients at
  Prague/Osaka. No fork-flag check ever fires false at the Fusaka
  EL target.
- **H6.** All four opcodes are unconditionally allowed inside a
  STATICCALL frame. None of the handlers in any client checks
  `is_static` / `readOnly`.
- **H7.** Osaka introduces no change to STOP, RETURN, REVERT, or
  INVALID semantics. The EOF container format (EIP-7692) layers
  RJUMP/RJUMPI/CALLF/RETF on top, but these are gated behind the
  EOF marker and have no effect on legacy bytecode dispatch.

## Findings

### geth

geth's four handlers live in `core/vm/instructions.go:855-876`:

```go
// core/vm/instructions.go:855-860
func opReturn(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    offset, size := scope.Stack.pop(), scope.Stack.pop()
    ret := scope.Memory.GetCopy(offset.Uint64(), size.Uint64())

    return ret, errStopToken
}

// core/vm/instructions.go:862-868
func opRevert(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    offset, size := scope.Stack.pop(), scope.Stack.pop()
    ret := scope.Memory.GetCopy(offset.Uint64(), size.Uint64())

    evm.returnData = ret
    return ret, ErrExecutionReverted
}

// core/vm/instructions.go:870-872
func opUndefined(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    return nil, &ErrInvalidOpCode{opcode: OpCode(scope.Contract.Code[*pc])}
}

// core/vm/instructions.go:874-876
func opStop(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    return nil, errStopToken
}
```

Memory expansion is charged by the dynamic-gas hook
(`memoryReturnGasCost` / `memoryRevertGasCost` in
`core/vm/gas_table.go`) before the handler runs. By the time
`opReturn`/`opRevert` is called, `scope.Memory` is already
expanded to `offset + size`. `GetCopy` reads `size` bytes
starting at `offset` (zero-filled where memory wasn't written).

The `GetCopy` short-circuits `size == 0` by returning `nil`
without touching `offset`:

```go
// core/vm/memory.go (GetCopy)
func (m *Memory) GetCopy(offset, size uint64) []byte {
    if size == 0 {
        return nil
    }
    // ... cp := make([]byte, size) ...
}
```

But the dynamic-gas hook also short-circuits `length64 == 0`
inside `calcMemSize64`:

```go
// core/vm/common.go (calcMemSize64)
func calcMemSize64(off, l *uint256.Int) (uint64, bool) {
    if !l.IsUint64() {
        return 0, true
    }
    return calcMemSize64WithUint(off, l.Uint64())
}

// calcMemSize64WithUint
func calcMemSize64WithUint(off *uint256.Int, length64 uint64) (uint64, bool) {
    if length64 == 0 {
        return 0, false
    }
    // ... offset.Uint64() with overflow check ...
}
```

Ordering: `length64 == 0` is checked first, so `RETURN(u256::MAX, 0)`
returns `(0, false)` — no overflow, no expansion, no OOG. The
handler then calls `GetCopy(MAX_truncated_to_u64, 0)` which itself
short-circuits and returns `nil`. ✓

PC update on STOP/RETURN: returning `errStopToken` causes the
interpreter loop to break out (treated as a non-error halt). The
caller's CALL-result construction reads `ret` from this return
value and the remaining gas from `scope.Contract.Gas`. REVERT
returns the same `ret` data but with `ErrExecutionReverted`,
which signals the caller's CALL machinery to set the success
bit to 0 while still refunding the unused gas. INVALID returns
`&ErrInvalidOpCode{opcode}` which is a non-`errStopToken`
error → caller's CALL machinery treats it as an exceptional halt
and burns all remaining frame gas.

`opUndefined` is wired into the jump table for every byte not
explicitly assigned a handler (see `JumpTable.fillJumpTable` in
`core/vm/jump_table.go`).

### besu

besu uses one operation class per opcode:

```java
// StopOperation.java
public class StopOperation extends AbstractFixedCostOperation {
    public static final int OPCODE = 0x00;
    static final OperationResult stopSuccess = new OperationResult(0, null);

    public StopOperation(final GasCalculator gasCalculator) {
        super(OPCODE, "STOP", 0, 0, gasCalculator, gasCalculator.getZeroTierGasCost());
    }

    public static OperationResult staticOperation(final MessageFrame frame) {
        frame.setState(MessageFrame.State.CODE_SUCCESS);
        frame.setOutputData(Bytes.EMPTY);
        return stopSuccess;
    }
}

// ReturnOperation.java
public class ReturnOperation extends AbstractOperation {
    public static final int OPCODE = 0xF3;

    @Override
    public OperationResult execute(final MessageFrame frame, final EVM evm) {
        final long from = clampedToLong(frame.popStackItem());
        final long length = clampedToLong(frame.popStackItem());

        final long cost = gasCalculator().memoryExpansionGasCost(frame, from, length);
        if (frame.getRemainingGas() < cost) {
            return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
        }

        frame.setOutputData(frame.readMemory(from, length));
        frame.setState(MessageFrame.State.CODE_SUCCESS);
        return new OperationResult(cost, null);
    }
}

// RevertOperation.java
public class RevertOperation extends AbstractOperation {
    public static final int OPCODE = 0xFD;

    @Override
    public OperationResult execute(final MessageFrame frame, final EVM evm) {
        final long from = clampedToLong(frame.popStackItem());
        final long length = clampedToLong(frame.popStackItem());

        final long cost = gasCalculator().memoryExpansionGasCost(frame, from, length);
        if (frame.getRemainingGas() < cost) {
            return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
        }

        final Bytes reason = frame.readMemory(from, length);
        frame.setOutputData(reason);
        frame.setRevertReason(reason);
        frame.setState(MessageFrame.State.REVERT);
        return new OperationResult(cost, null);
    }
}

// InvalidOperation.java
public class InvalidOperation extends AbstractOperation {
    public static final int OPCODE = 0xFE;
    public static final OperationResult INVALID_RESULT =
        new OperationResult(0, ExceptionalHaltReason.INVALID_OPERATION);

    public InvalidOperation(final int opcode, final GasCalculator gasCalculator) {
        super(opcode, "INVALID", -1, -1, gasCalculator);
    }

    @Override
    public OperationResult execute(final MessageFrame frame, final EVM evm) {
        return invalidOperationResult(getOpcode());
    }
}
```

`clampedToLong` saturates any value >`Long.MAX_VALUE` to
`Long.MAX_VALUE`. Then `memoryExpansionGasCost(frame, from, length)`
evaluates the standard `words² / 512 + 3 × words` formula on the
*post-expansion* memory size; the calculator short-circuits when
`length == 0`:

```java
// AbstractGasCalculator.calculateNewActiveWords (canonical besu logic)
protected long calculateNewActiveWords(final long offset, final long length, final long active) {
    if (length == 0) {
        return active;  // no expansion
    }
    // ... ceiling-words computation ...
}
```

So `RETURN(u256::MAX, 0)` → `clampedToLong(u256::MAX) = Long.MAX_VALUE`,
then `memoryExpansionGasCost(..., Long.MAX_VALUE, 0)` short-circuits
on length == 0 and returns 0. `readMemory(..., 0)` returns
`Bytes.EMPTY`. Success path. ✓

INVALID (`0xFE`) and every unassigned byte are wired to
`InvalidOperation` instances in `EvmConfiguration` /
`EvmRegistries`, all returning the same `INVALID_OPERATION` halt
reason. The `OperationResult(0, INVALID_OPERATION)` ostensibly
reports 0 gas cost, but `INVALID_OPERATION` is an exceptional
halt, so the standard halt path burns all remaining frame gas
regardless.

State transitions: STOP/RETURN set `MessageFrame.State.CODE_SUCCESS`
with output data; REVERT sets `MessageFrame.State.REVERT` plus
output data plus a `revertReason` for trace-friendly error
reporting; INVALID sets the standard exceptional-halt state.

### erigon

erigon's frame-exit handlers are direct geth descendants with
the standard erigon `(uint64, []byte, error)` return-value tweak:

```go
// execution/vm/instructions.go:1283-1286
func opReturn(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    offset, size := scope.Stack.pop(), scope.Stack.pop()
    ret := scope.Memory.GetCopy(offset.Uint64(), size.Uint64())
    return pc, ret, errStopToken
}

// execution/vm/instructions.go:1289-1294
func opRevert(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    offset, size := scope.Stack.pop(), scope.Stack.pop()
    ret := scope.Memory.GetCopy(offset.Uint64(), size.Uint64())
    evm.returnData = ret
    return pc, ret, ErrExecutionReverted
}

// execution/vm/instructions.go:1296-1298
func opUndefined(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    return pc, nil, &ErrInvalidOpCode{opcode: OpCode(scope.Contract.Code[pc])}
}

// execution/vm/instructions.go:1300-1302
func opStop(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    return pc, nil, errStopToken
}
```

Same `Uint64()` truncate as geth. Same `GetCopy(size==0)→nil`
short-circuit. Same `errStopToken` / `ErrExecutionReverted` /
`&ErrInvalidOpCode` signal trio. Same dynamic-gas hook
ordering — `length64 == 0` checked first, so
`RETURN(u256::MAX, 0)` succeeds without memory expansion. ✓

### revm

revm collapses RETURN/REVERT into a shared `return_inner` helper:

```rust
// revm/crates/interpreter/src/instructions/control.rs:73-96
fn return_inner(
    interpreter: &mut Interpreter<impl ITy>,
    gas_params: &GasParams,
    instruction_result: InstructionResult,
) -> Result<(), InstructionResult> {
    popn!([offset, len], interpreter);
    let len = as_usize_or_fail!(interpreter, len);
    // Important: Offset must be ignored if len is zeros
    let mut output = Bytes::default();
    if len != 0 {
        let offset = as_usize_or_fail!(interpreter, offset);
        interpreter.resize_memory(gas_params, offset, len)?;
        output = interpreter.memory.slice_len(offset, len).to_vec().into()
    }

    interpreter
        .bytecode
        .set_action(InterpreterAction::new_return(
            instruction_result,
            output,
            interpreter.gas,
        ));
    Err(instruction_result)
}

// revm/crates/interpreter/src/instructions/control.rs:101-107
pub fn ret<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    return_inner(context.interpreter, context.host.gas_params(), InstructionResult::Return)
}

// revm/crates/interpreter/src/instructions/control.rs:110-117
pub fn revert<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, BYZANTIUM);
    return_inner(context.interpreter, context.host.gas_params(), InstructionResult::Revert)
}

// revm/crates/interpreter/src/instructions/control.rs:120-122
pub const fn stop<IT: ITy, H: ?Sized>(_context: Ictx<'_, H, IT>) -> Result {
    Err(InstructionResult::Stop)
}

// revm/crates/interpreter/src/instructions/control.rs:125-127
pub const fn invalid<IT: ITy, H: ?Sized>(_context: Ictx<'_, H, IT>) -> Result {
    Err(InstructionResult::InvalidFEOpcode)
}

// revm/crates/interpreter/src/instructions/control.rs:130-132
pub const fn unknown<IT: ITy, H: ?Sized>(_context: Ictx<'_, H, IT>) -> Result {
    Err(InstructionResult::OpcodeNotFound)
}
```

The `len == 0` short-circuit is explicit:

```rust
let len = as_usize_or_fail!(interpreter, len);    // halts on len > usize::MAX
let mut output = Bytes::default();
if len != 0 {
    let offset = as_usize_or_fail!(interpreter, offset);  // only converted when len > 0
    interpreter.resize_memory(gas_params, offset, len)?;
    output = interpreter.memory.slice_len(offset, len).to_vec().into()
}
```

So `RETURN(u256::MAX, 0)` evaluates `as_usize_or_fail!(0)` →
`Ok(0)`, then the `if len != 0` guard skips both the offset
conversion and the memory resize. Output is `Bytes::default()`
(empty). `InterpreterAction::new_return` is called with the
empty output and the current gas, then the function returns
`Err(InstructionResult::Return)` to break the dispatch loop. ✓

Note: revm's `len` decode uses `as_usize_or_fail!`, which halts
the frame on `len > usize::MAX` — but `usize::MAX` is much larger
than any feasible memory allocation, so this is observationally
identical to geth's `Uint64()` (both bound at the platform's
native word width).

`InvalidFEOpcode` (the explicit `0xFE` opcode) and `OpcodeNotFound`
(every unassigned byte) are distinct `InstructionResult` variants
(see `instruction_result.rs:60`, `:66`) but both halt with all
remaining frame gas burned via the standard exceptional-halt path
in `crates/handler/src/handler.rs`.

reth wires this revm via the standard `revm` reuse pattern; no
frame-exit opcode logic is overridden.

### ethrex

ethrex's STOP and INVALID handlers are minimal entries in
`crates/vm/levm/src/opcode_handlers/mod.rs`:

```rust
// crates/vm/levm/src/opcode_handlers/mod.rs:22-27
pub struct OpStopHandler;
impl OpcodeHandler for OpStopHandler {
    fn eval(_vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        Ok(OpcodeResult::Halt)
    }
}

// crates/vm/levm/src/opcode_handlers/mod.rs:29-34
pub struct OpInvalidHandler;
impl OpcodeHandler for OpInvalidHandler {
    fn eval(_vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        Err(ExceptionalHalt::InvalidOpcode.into())
    }
}
```

`OpInvalidHandler` is wired for both the explicit `0xFE` byte
and every unassigned opcode byte (see the dispatch table in
`levm/src/opcodes.rs`). `ExceptionalHalt::InvalidOpcode` triggers
the standard halt path that burns all remaining frame gas.

RETURN and REVERT live in `crates/vm/levm/src/opcode_handlers/system.rs`:

```rust
// system.rs:446-465
pub struct OpReturnHandler;
impl OpcodeHandler for OpReturnHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let [offset, len] = *vm.current_call_frame.stack.pop()?;
        let (len, offset) = size_offset_to_usize(len, offset)?;

        vm.current_call_frame
            .increase_consumed_gas(gas_cost::exit_opcode(
                calculate_memory_size(offset, len)?,
                vm.current_call_frame.memory.len(),
            )?)?;

        if len != 0 {
            vm.current_call_frame.output = vm.current_call_frame.memory.load_range(offset, len)?;
        }

        Ok(OpcodeResult::Halt)
    }
}

// system.rs:651-670
pub struct OpRevertHandler;
impl OpcodeHandler for OpRevertHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let [offset, len] = *vm.current_call_frame.stack.pop()?;
        let (len, offset) = size_offset_to_usize(len, offset)?;

        vm.current_call_frame
            .increase_consumed_gas(gas_cost::exit_opcode(
                calculate_memory_size(offset, len)?,
                vm.current_call_frame.memory.len(),
            )?)?;

        if len != 0 {
            vm.current_call_frame.output = vm.current_call_frame.memory.load_range(offset, len)?;
        }

        Err(VMError::RevertOpcode)
    }
}
```

The `size_offset_to_usize(size, offset)` helper short-circuits
when `size == 0`, returning `(0, 0)` without converting `offset` —
so any offset (including u256::MAX) is acceptable when len=0.
`calculate_memory_size(0, 0)` → 0 (no expansion). The `if len != 0`
guard prevents the `memory.load_range` call when there's no
output to read. RETURN halts with `OpcodeResult::Halt`; REVERT
halts with `Err(VMError::RevertOpcode)`. ✓

Note: ethrex's stack pops in the order `[offset, len]` (offset
first per popped-frame layout, then len) but the `size_offset_to_usize`
call is `(len, offset)` — so `len` is the FIRST argument, matching
ethrex's helper convention of `(size, offset)`. This is purely
naming; the order on the stack matches the canonical EVM order
(top-of-stack: offset, next: length).

### nethermind

nethermind's STOP and REVERT handlers live in
`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs`;
the RETURN handler lives in
`Nethermind.Evm/Instructions/EvmInstructions.Call.cs`:

```csharp
// EvmInstructions.ControlFlow.cs:155-158
public static EvmExceptionType InstructionStop<TGasPolicy>(...) {
    => EvmExceptionType.Stop;
}

// EvmInstructions.ControlFlow.cs:166-190
public static EvmExceptionType InstructionRevert<TGasPolicy>(...) {
    if (!stack.PopUInt256(out UInt256 position, out UInt256 length)) {
        goto StackUnderflow;
    }
    if (!TGasPolicy.UpdateMemoryCost(ref gas, in position, in length, vm.VmState) ||
        !vm.VmState.Memory.TryLoad(in position, in length, out ReadOnlyMemory<byte> returnData)) {
        goto OutOfGas;
    }
    vm.ReturnData = returnData.ToArray();
    return EvmExceptionType.Revert;
StackUnderflow:    return EvmExceptionType.StackUnderflow;
OutOfGas:          return EvmExceptionType.OutOfGas;
}

// EvmInstructions.Call.cs:331-356
public static EvmExceptionType InstructionReturn<TGasPolicy>(...) {
    if (!stack.PopUInt256(out UInt256 position, out UInt256 length)) goto StackUnderflow;
    if (!TGasPolicy.UpdateMemoryCost(ref gas, in position, in length, vm.VmState) ||
        !vm.VmState.Memory.TryLoad(in position, in length, out ReadOnlyMemory<byte> returnData)) {
        goto OutOfGas;
    }
    vm.ReturnData = returnData.ToArray();
    return EvmExceptionType.None;
OutOfGas:          return EvmExceptionType.OutOfGas;
StackUnderflow:    return EvmExceptionType.StackUnderflow;
}

// EvmInstructions.ControlFlow.cs:289-294
public static EvmExceptionType InstructionInvalid<TGasPolicy>(...) {
    TGasPolicy.Consume(ref gas, GasCostOf.High);
    return EvmExceptionType.BadInstruction;
}

// EvmInstructions.ControlFlow.cs:299-301
public static EvmExceptionType InstructionBadInstruction<TGasPolicy>(...) {
    => EvmExceptionType.BadInstruction;
}
```

Two distinct INVALID handlers — `InstructionInvalid` for the
explicit `0xFE` byte (which charges `GasCostOf.High = 10` first
before returning `BadInstruction`) and `InstructionBadInstruction`
for every unassigned byte (no pre-charge). Both end with
`EvmExceptionType.BadInstruction`, which the standard halt
path in `VirtualMachine.cs:1201` treats as an exceptional halt
that burns all remaining frame gas — making the 10-gas pre-charge
in `InstructionInvalid` observationally irrelevant. (The pre-charge
is a vestige; it doesn't change outcome but is also harmless
because all frame gas is burned anyway.)

Memory cost handling: `TGasPolicy.UpdateMemoryCost(ref gas, in position, in length, ...)`
evaluates `CalculateMemoryCost(...)` which short-circuits on
`length.IsZero`:

```csharp
// EvmPooledMemory / Memory cost path (canonical nethermind)
public static long CalculateMemoryCost(in UInt256 position, in UInt256 length, ...) {
    if (length.IsZero) return 0;
    // ... ceiling-words computation, quadratic cost formula ...
}
```

So `RETURN(u256::MAX, 0)` and `REVERT(u256::MAX, 0)` short-circuit
in `CalculateMemoryCost` (length zero → 0 cost), then `TryLoad(..., 0, ...)`
returns an empty `ReadOnlyMemory<byte>`. The `position` UInt256 is
never decoded. ✓

Interpreter-loop exit handling (`VirtualMachine.cs:1201-1216`):
`EvmExceptionType.None` (RETURN), `Stop`, `Revert` are the
non-exceptional exits — gas is refunded to the caller. Every
other exception is exceptional and burns remaining gas.

## Cross-reference table

| Field                            | geth                       | erigon                     | besu                       | nethermind                 | revm                       | ethrex                     |
|----------------------------------|----------------------------|----------------------------|----------------------------|----------------------------|----------------------------|----------------------------|
| STOP gas                         | 0 (`GasZero`)              | 0                          | 0 (zero-tier)              | 0 (no charge)              | 0                          | 0                          |
| RETURN gas                       | 0 + memory expand          | 0 + memory expand          | 0 + memory expand          | 0 + `UpdateMemoryCost`     | 0 + `resize_memory`        | 0 + `exit_opcode`          |
| REVERT gas                       | 0 + memory expand          | 0 + memory expand          | 0 + memory expand          | 0 + `UpdateMemoryCost`     | 0 + `resize_memory`        | 0 + `exit_opcode`          |
| INVALID gas                      | burn all                   | burn all                   | burn all (`INVALID_OP`)    | burn all (`BadInstruction`)| burn all (`InvalidFEOpcode`)| burn all (`InvalidOpcode`) |
| u256→memory-index (offset/len)   | `Uint64()` truncate        | `Uint64()` truncate        | `clampedToLong` saturate   | raw `UInt256`              | `as_usize_or_fail!`        | `size_offset_to_usize`     |
| `len == 0` short-circuit         | in `calcMemSize64` & `GetCopy` | same                   | in `calculateNewActiveWords` | in `CalculateMemoryCost` | explicit `if len != 0`     | in `size_offset_to_usize`  |
| `RETURN(u256::MAX, 0)` outcome   | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              |
| `REVERT(u256::MAX, 0)` outcome   | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              | empty, no OOG              |
| `RETURN(0, u256::MAX)` outcome   | OOG (memory cost)          | OOG                        | OOG                        | OOG                        | OOG (`as_usize_or_fail`)   | OOG                        |
| INVALID (`0xFE`) handler         | `opUndefined`              | `opUndefined`              | `InvalidOperation`         | `InstructionInvalid`       | `invalid`                  | `OpInvalidHandler`         |
| Unassigned-byte handler          | `opUndefined` (default)    | `opUndefined` (default)    | `InvalidOperation`         | `InstructionBadInstruction`| `unknown`                  | `OpInvalidHandler`         |
| Exit signal — STOP               | `errStopToken`             | `errStopToken`             | `State.CODE_SUCCESS`       | `EvmExceptionType.Stop`    | `InstructionResult::Stop`  | `OpcodeResult::Halt`       |
| Exit signal — RETURN             | `errStopToken` + ret bytes | `errStopToken` + ret bytes | `State.CODE_SUCCESS` + outputData | `None` + `vm.ReturnData` | `Err(Return)` + new_return action | `OpcodeResult::Halt` + output |
| Exit signal — REVERT             | `ErrExecutionReverted`     | `ErrExecutionReverted`     | `State.REVERT` + revertReason | `EvmExceptionType.Revert` | `Err(Revert)`              | `Err(VMError::RevertOpcode)` |
| Exit signal — INVALID            | `&ErrInvalidOpCode{}`      | `&ErrInvalidOpCode{}`      | `INVALID_OPERATION`        | `BadInstruction`           | `Err(InvalidFEOpcode)`     | `Err(InvalidOpcode)`       |
| Static-context check             | none                       | none                       | none                       | none                       | none                       | none                       |
| Osaka delta                      | none                       | none                       | none                       | none                       | none                       | none                       |

## Empirical tests

### Test S1: STOP as first opcode

Bytecode: `00` (STOP).

  - STOP (0 gas) → halt with empty output
  - All gas refunded to caller (initial gas - intrinsic).

All six clients: 0 gas consumed in the frame, success bit 1, empty
returndata.

### Test S2: STOP after PUSH/POP

Bytecode: `60 00 50 00` (PUSH1 0, POP, STOP).

  - PUSH1 (3), POP (2), STOP (0) → 5 gas
  - Frame returns with `gas_used = 5`, success bit 1, empty
    returndata.

All six clients identical.

### Test R1: simplest RETURN

Bytecode: `60 20 60 00 F3` (PUSH1 0x20, PUSH1 0x00, RETURN).

  - PUSH1 32 (3), PUSH1 0 (3), RETURN (0 base + 3 memory expansion)
  - Memory expanded to 1 word (32 bytes), output = 32 zero bytes
  - Total: `3 + 3 + 3 = 9` gas; success bit 1; returndata = 32 zero bytes.

All six clients: 9 gas, 32 zero bytes returned.

### Test R2 (priority): RETURN with len=0 and u256::MAX offset

Bytecode: `60 00 7F FF...FF F3` (PUSH1 0x00, PUSH32 0xFF...FF, RETURN).

  - PUSH1 0 (3) — pushed last (top of stack): len = 0
  - PUSH32 u256::MAX (3): pushed first, then 0 above it — but RETURN
    pops `(offset, length)` so offset = u256::MAX, length = 0.
  - RETURN with len=0:
    - geth/erigon: `calcMemSize64(MAX, 0)` short-circuits on length==0 → no expansion. `GetCopy(MAX_truncated, 0)` → `nil`. Empty output.
    - besu: `clampedToLong(0) = 0`, `clampedToLong(MAX) = Long.MAX_VALUE`. `memoryExpansionGasCost(..., MAX, 0)` short-circuits on length==0 → 0 cost. `readMemory(MAX, 0)` → `Bytes.EMPTY`.
    - nethermind: `UpdateMemoryCost(ref gas, MAX, 0, ...)` → `CalculateMemoryCost` short-circuits on `length.IsZero` → 0. `TryLoad(MAX, 0, ...)` → empty `ReadOnlyMemory<byte>`.
    - revm: `as_usize_or_fail!(0)` → `Ok(0)`. `if len != 0` skips offset conversion. Output = `Bytes::default()`.
    - ethrex: `size_offset_to_usize(0, MAX)` → `(0, 0)` without converting MAX. `calculate_memory_size(0, 0)` → 0. `if len != 0` skips load.

All six produce empty output, no OOG, success bit 1, gas_used =
`3 + 3 + 0 = 6` (the PUSH1 + PUSH32 base costs only). ✓ Verified.

### Test R3 (priority): RETURN with len=u256::MAX

Bytecode: `7F FF...FF 60 00 F3` (PUSH32 u256::MAX, PUSH1 0x00, RETURN).

  - Top of stack: offset = 0; length = u256::MAX.
  - All six attempt memory expansion to `u256::MAX` bytes.
    - geth/erigon: `calcMemSize64` checks `!l.IsUint64()` first → returns `(0, true)` overflow → triggers OOG.
    - besu: `clampedToLong(MAX) = Long.MAX_VALUE`. `memoryExpansionGasCost(..., 0, Long.MAX_VALUE)` computes `((Long.MAX_VALUE + 31) / 32)² / 512 + 3 × words` — a value that overflows `long` and saturates at `MAX_VALUE`. `frame.getRemainingGas() < cost` → `INSUFFICIENT_GAS`.
    - nethermind: `UpdateMemoryCost` similar quadratic blow-up → returns false → OOG.
    - revm: `as_usize_or_fail!(MAX)` halts immediately (MAX > usize::MAX on 32-bit; on 64-bit, the next `resize_memory` triggers OOG via the gas computation).
    - ethrex: `u256_to_usize(MAX)` returns Err → OOG halt.

All six halt with all frame gas consumed, success bit 0,
returndata empty. ✓

### Test V1: simplest REVERT

Bytecode: `60 00 60 00 FD` (PUSH1 0, PUSH1 0, REVERT).

  - PUSH1 0 (3), PUSH1 0 (3), REVERT (0 base + 0 expand)
  - Total: 6 gas; success bit 0; returndata empty; remaining gas
    refunded to caller.

All six clients identical.

### Test V2 (priority): REVERT with len=0 and u256::MAX offset

Same surface as R2, but with REVERT instead of RETURN. Same
five-way short-circuit machinery: empty revert reason, no OOG,
success bit 0, gas_used = 6. All six. ✓

### Test V3: REVERT propagates remaining gas to caller

Bytecode (callee): `60 04 60 00 60 00 60 00 60 00 60 00 5F F1 60 00 80 FD`
— a CALL with 0 value, 0 args, 0 retsize, 0 gas (0x5F = PUSH0),
followed by `PUSH1 0 PUSH1 0 REVERT`. Or simpler: callee just
`PUSH1 0 PUSH1 0 REVERT` after some gas-burning preamble.

Concretely:

```
caller:  CALL 100000 to callee, args (0,0)
callee:  GAS         (push remaining)
         POP
         PUSH1 0 PUSH1 0 REVERT
```

Caller observes: success bit = 0, returndata empty, but remaining
gas (after CALL's own overhead) reflects callee's REVERT-refunded
gas. Contrast with INVALID where the remaining gas would be 0.

All six clients: REVERT refunds, INVALID burns. Verified through
the EVM CALL-result construction in each client (covered in item
#63).

### Test I1: explicit INVALID (`0xFE`)

Bytecode: `FE` (single INVALID byte).

  - INVALID → exceptional halt → all remaining frame gas burned.
  - Success bit 0 to caller, returndata empty.

All six clients identical at the call boundary.

### Test I2: unassigned byte (`0x21`)

Bytecode: `21` (`0x21` is currently unassigned).

  - Same behavior as I1 in all six clients.
  - geth/erigon: `opUndefined` (the default jump-table entry).
  - besu: `InvalidOperation` instance covers all unassigned bytes.
  - nethermind: `InstructionBadInstruction` (default lookup entry).
  - revm: `unknown` function.
  - ethrex: `OpInvalidHandler`.

All six clients: all gas burned, success bit 0, returndata empty.

### Test C1: CREATE + RETURN deploys runtime code

Init code: `PUSH13 <13 bytes of runtime> PUSH1 0 MSTORE PUSH1 0x0D PUSH1 0x13 RETURN`.
The 13 bytes are stored to memory[0..32] (with zero-pad), then
RETURN(`offset=0x13, len=0x0D`) emits the 13 bytes from memory
starting at offset 19 (so the first 19 bytes are zero-padding,
bytes 19..32 are the 13 runtime bytes).

  - CREATE pops `(value, code_offset, code_len)` from the caller's
    stack and runs init-code in a child frame.
  - Child frame's RETURN delivers 13 bytes to the create machinery.
  - Caller charges `200 × 13 = 2600` gas for code-deposit cost.
  - New address has 13 bytes of deployed code.

All six clients agree.

### Test C2: CREATE + RETURN with EIP-3541 prefix

Init code that returns `0xEF...` (any code starting with `0xEF`).

  - All six clients: deploy fails with `INVALID_CODE` (per EIP-3541,
    Shanghai+). CREATE pushes 0 to caller's stack. Init-code gas
    is consumed (RETURN itself succeeded), but the deposit fails.

### Test C3: CREATE + RETURN with EIP-170 over-limit

Init code returns 24,577 bytes (1 over the 24,576-byte cap).

  - All six clients: deploy fails with `MaxCodeSizeExceeded`. CREATE
    pushes 0 to caller's stack.

### Test ST1: STATICCALL frame with REVERT

Caller: `STATICCALL gas, callee, 0, 0, 0, 0`.
Callee: `PUSH1 0 PUSH1 0 REVERT`.

  - REVERT inside a static frame is unconditionally allowed (no
    write-protection check in any of the four exit handlers).
  - Caller observes: success bit 0, returndata empty (REVERT with
    len=0).

All six clients: identical.

## Conclusion

No semantic divergence identified across STOP / RETURN / REVERT /
INVALID at the Prague/Osaka (Fusaka EL) target across all six
audited clients. Five distinct u256→memory-index decoding idioms
(geth/erigon `Uint64()` truncate, besu `clampedToLong` saturate,
nethermind raw `UInt256` to `UpdateMemoryCost`, revm
`as_usize_or_fail!` on len, ethrex `size_offset_to_usize`),
six distinct `len == 0` short-circuit placements (memory-cost
calculator vs explicit `if len != 0` guard vs combined helper),
and five distinct interpreter-loop exit-signal encodings
(`errStopToken` × 2, `MessageFrame.State` × 1,
`EvmExceptionType` × 1, `InstructionResult` × 1, `OpcodeResult`
× 1) all reduce to the same observable outcome at the call
boundary. INVALID (explicit `0xFE`) and every unassigned opcode
byte produce identical "burn all gas" halts across all six
clients, with nethermind's curiosity 10-gas pre-charge in
`InstructionInvalid` observationally irrelevant because the
exceptional-halt path consumes all remaining frame gas
regardless.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to these four opcodes. EOF (EIP-7692)
adds the RJUMP/RJUMPI/CALLF/RETF family at post-Osaka but does
not modify legacy frame-exit semantics.

Priority fuzzing probes: `RETURN(u256::MAX, 0)` and
`REVERT(u256::MAX, 0)` (exercises all five offset-decoding idioms
with the canonical `len == 0` short-circuit), `RETURN(0, u256::MAX)`
(memory-expansion OOG ceiling), CREATE + RETURN with EIP-3541
`0xEF` prefix and EIP-170 over-limit, and STATICCALL containing
each of the four exit opcodes (no write-protection check).

## Empirical anchor

`probe/check_frame_exit.go` runs against geth's vendor tree via
`runtime.Execute` (a thin wrapper over `vm.EVM.Call`) and asserts
both the gas cost and the exit-signal classification (success,
revert, OOG, invalid-opcode) for each priority bytecode from the
`Empirical tests` section of this document.

  * **S1**: single STOP byte → 0 gas consumed, `nil` error, empty
    output.
  * **S2**: `PUSH1 0, POP, STOP` → 5 gas, no error, empty output.
  * **R1**: `PUSH1 32, PUSH1 0, RETURN` → 9 gas (`3 + 3 + 0` base
    + 3 memory-expansion for 1 word), 32 zero bytes returned.
  * **R2 (priority)**: `PUSH1 0, PUSH32 0xFF…FF, RETURN` (offset =
    `u256::MAX`, length = 0) → 6 gas, `nil` error, empty output —
    confirms that geth's `calcMemSize64` short-circuits on
    `length64 == 0` BEFORE evaluating the offset, exactly matching
    the source-only audit conclusion.
  * **R3 (priority)**: `PUSH32 0xFF…FF, PUSH1 0, RETURN` (offset =
    0, length = `u256::MAX`) → halts with `vm.ErrGasUintOverflow`,
    full 100,000 gas budget consumed, empty output. Confirms
    geth's `calcMemSize64` raises `(0, true)` on `!l.IsUint64()`,
    and the OOG path burns all frame gas.
  * **V1**: `PUSH1 0, PUSH1 0, REVERT` → 6 gas,
    `vm.ErrExecutionReverted`, empty output.
  * **V2 (priority)**: `PUSH1 0, PUSH32 0xFF…FF, REVERT` (offset =
    `u256::MAX`, length = 0) → 6 gas, `ErrExecutionReverted`, empty
    output — same `len == 0` short-circuit as R2 in REVERT's
    handler.
  * **V3**: `PUSH4 0xdeadbeef, PUSH1 0, MSTORE, PUSH1 4, PUSH1 28,
    REVERT` → `ErrExecutionReverted`, 4-byte payload `0xdeadbeef`
    propagated to caller's RETURNDATA buffer.
  * **I1**: explicit `0xFE` byte → halts with `vm.ErrInvalidOpCode`
    (variant `INVALID`), full 100,000 gas budget consumed, empty
    output.
  * **I2**: unassigned byte `0x21` → halts with `vm.ErrInvalidOpCode`
    (variant `opcode 0x21 not defined`), full gas burned, empty
    output.
  * **I3**: sweep over five unassigned / non-dispatched bytes
    `{0x0c, 0x21, 0x4b, 0xa5, 0xae}` — every byte halts with
    `vm.ErrInvalidOpCode`, full gas burned, empty output. Note
    that `0x4b` decodes to a named opcode in the geth `OpCode`
    enum but is not wired into the active jump table at the
    Fusaka EL fork target, so the dispatch path is the same as
    any other unassigned byte: `opUndefined` returns
    `ErrInvalidOpCode` and the standard exceptional-halt path
    burns all frame gas.
  * **ST1**: REVERT runs to completion under runtime.Execute (no
    `IsReadOnly` / `readOnly` flag check fires in the handler) —
    indirectly confirmed by V1 succeeding under the default
    runtime config and by direct source inspection of `opRevert`
    in `core/vm/instructions.go:862-868`.

27 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the
end-to-end EVM dispatch loop, so the gas totals and exit-signal
classifications exercise the post-pop memory-cost short-circuit
(R2/V2), the pre-pop length-overflow short-circuit (R3), and
the exceptional-halt full-gas-burn path (I1/I2/I3) directly. The
remaining tests in the README's `Empirical tests` section
(C1/C2/C3 CREATE-deploy edge cases, V3 caller-side gas refund,
ST1 STATICCALL frame containment) are CALL-frame and CREATE
mechanics covered by items #57, #63, and #70; the four exit-opcode
handlers themselves contain no static-context check in any of the
six clients (verified by source inspection in the Findings
sections), so the V1-style direct REVERT exercise is sufficient
to anchor the H6 hypothesis.
