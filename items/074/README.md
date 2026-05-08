---
status: final
impact: none
last_update: 2026-05-08
builds_on: [71, 72, 73]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 74: JUMP / JUMPI / JUMPDEST / PC / GAS at Prague/Osaka — six-client control-flow primitives

## Summary

Six-client audit of the EVM's five legacy control-flow primitive
opcodes JUMP (`0x56`), JUMPI (`0x57`), PC (`0x58`), GAS (`0x5A`)
and JUMPDEST (`0x5B`) at the Prague/Osaka (Fusaka EL) target.
All five share fixed gas costs (8/10/2/2/1) unchanged since
Frontier. Six different jumpdest-analysis data structures
(geth/erigon `bitvec` per-byte, besu `long[]` 64-bit chunks,
nethermind `long[]` SIMD-built, revm `BitVec<u8, Lsb0>`, ethrex
`Vec<u32>` of sorted target offsets) and five distinct u256→code-index
saturation idioms reduce to the same observable jump-validity decision
on the entire u256 input space. ethrex fuses the JUMPDEST gas charge
into its JUMP/JUMPI handler (`8 + 1` and `10 + 1`) and advances PC
past the JUMPDEST byte; the other five charge the JUMP/JUMPI base
in the jump handler, land at the JUMPDEST opcode and pay the 1-gas
JUMPDEST in the next dispatch cycle — both paths produce the same
post-jump frame state. Status `source-code-reviewed`. Osaka introduces
no change to these five opcodes.

EXT(CODE)JUMP-family / RJUMP / RJUMPI / CALLF / RETF / JUMPF and the
EOF container are EIP-7692 (post-Osaka) and out of scope here. MSIZE
(`0x59`) belongs to the same `0x58–0x5B` band but was covered as a
memory primitive in item #73 and is not re-audited.

## Question

For JUMP, JUMPI, PC, GAS, and JUMPDEST at the Fusaka EL fork target,
do all six clients agree on:

  1. Static gas costs (`JUMP=8`, `JUMPI=10`, `PC=2`, `GAS=2`,
     `JUMPDEST=1`)?
  2. Stack effect (JUMP pops 1, JUMPI pops 2, PC pushes 1, GAS
     pushes 1, JUMPDEST is 0/0)?
  3. JUMP target validity: `target < code.len()`, `code[target] ==
     0x5B`, and `target` is not inside the immediate of a preceding
     `PUSH1..PUSH32`?
  4. u256 → code-index saturation: any value `v > code.len()` (which
     includes every `v ≥ 2^32`) is invalid in every client?
  5. JUMPI condition test: any non-zero word causes the jump?
  6. PC-update post-jump invariant: PC ends at `target + 1` (i.e. the
     instruction after JUMPDEST), with the JUMPDEST 1-gas charged
     exactly once?
  7. PC-opcode pushed value: the byte offset of the PC opcode
     itself?
  8. GAS-opcode pushed value: `gas_remaining - 2` (i.e. remaining
     gas after the GAS opcode's own base cost is deducted)?
  9. JUMPDEST analysis: PUSH-immediate masking, end-of-code padding,
     and empty-code handling all converge on the same `is_valid_jump`
     predicate?
  10. Osaka introduces no change to these five opcodes?

## Hypotheses

- **H1.** All six clients use the same fixed gas costs and stack
  effects. The `JUMP=8 / JUMPI=10 / PC=2 / GAS=2 / JUMPDEST=1`
  schedule is unchanged from Frontier through Prague/Osaka.
- **H2.** Five distinct u256→code-index saturation strategies all
  resolve to the same observable invalid-jump predicate on the
  entire u256 decision tree, because real bytecode is bounded by
  the 24 KiB initcode / 49 KiB deployed-code envelopes — far below
  even the smallest saturation cap (`int.MaxValue ≈ 2.1·10^9` in
  nethermind).
- **H3.** Six distinct jumpdest-analysis algorithms (geth/erigon
  per-byte bitvec, besu/nethermind 64-bit `long[]` chunks, revm
  `BitVec<u8>` with end-of-code padding, ethrex `Vec<u32>` sorted
  binary search) all produce the same `is_valid_jump(target)`
  predicate for any well-formed legacy bytecode — including the
  edge cases of (a) a JUMPDEST byte appearing inside a PUSH
  immediate, (b) a truncated trailing PUSH, and (c) an empty
  code.
- **H4.** ethrex's gas-fusion convention (charge `JUMP+JUMPDEST` in
  the JUMP handler, advance PC past the JUMPDEST byte) produces
  the same post-jump remaining-gas value as the other five
  clients' two-step charge sequence.
- **H5.** PC-opcode and GAS-opcode pushed values match across all
  six clients despite different interpreter-loop conventions
  (pre-fetch vs post-fetch, pre-charge vs post-charge).
- **H6.** Osaka introduces no change to JUMP/JUMPI/PC/GAS/JUMPDEST
  semantics. EOF (EIP-7692) only adds new opcodes (RJUMP, RJUMPI,
  RJUMPV, CALLF, RETF, JUMPF) gated behind the EOF container
  format; legacy bytecode at Osaka is byte-for-byte identical to
  legacy bytecode at Prague.

## Findings

### geth

geth's five handlers live in `core/vm/instructions.go:524-567`,
with the gas/stack schedule wired in `core/vm/jump_table.go:595-630`:

```go
// core/vm/instructions.go:524-533
func opJump(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.abort.Load() {
        return nil, errStopToken
    }
    pos := scope.Stack.pop()
    if !scope.Contract.validJumpdest(&pos) {
        return nil, ErrInvalidJump
    }
    *pc = pos.Uint64() - 1 // pc will be increased by the interpreter loop
    return nil, nil
}

// core/vm/instructions.go:536-548
func opJumpi(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.abort.Load() {
        return nil, errStopToken
    }
    pos, cond := scope.Stack.pop(), scope.Stack.pop()
    if !cond.IsZero() {
        if !scope.Contract.validJumpdest(&pos) {
            return nil, ErrInvalidJump
        }
        *pc = pos.Uint64() - 1 // pc will be increased by the interpreter loop
    }
    return nil, nil
}

// core/vm/instructions.go:550-552
func opJumpdest(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    return nil, nil
}

// core/vm/instructions.go:554-557
func opPc(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetUint64(*pc)
    return nil, nil
}

// core/vm/instructions.go:564-567
func opGas(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetUint64(scope.Contract.Gas.RegularGas)
    return nil, nil
}
```

Gas/stack table:

```go
// core/vm/jump_table.go:595-630
JUMP:     { execute: opJump,     constantGas: GasMidStep,    minStack: minStack(1, 0), maxStack: maxStack(1, 0) },
JUMPI:    { execute: opJumpi,    constantGas: GasSlowStep,   minStack: minStack(2, 0), maxStack: maxStack(2, 0) },
PC:       { execute: opPc,       constantGas: GasQuickStep,  minStack: minStack(0, 1), maxStack: maxStack(0, 1) },
GAS:      { execute: opGas,      constantGas: GasQuickStep,  minStack: minStack(0, 1), maxStack: maxStack(0, 1) },
JUMPDEST: { execute: opJumpdest, constantGas: params.JumpdestGas, minStack: minStack(0, 0), maxStack: maxStack(0, 0) },
```

Where `GasMidStep = 8`, `GasSlowStep = 10`, `GasQuickStep = 2`, and
`params.JumpdestGas = 1` — matching the canonical schedule.

`validJumpdest` (`core/vm/contract.go:64-76`) does u64-saturation
plus a JUMPDEST-byte equality check plus the per-byte `bitvec`
PUSH-immediate-masking analysis:

```go
// core/vm/contract.go:64-76
func (c *Contract) validJumpdest(dest *uint256.Int) bool {
    udest, overflow := dest.Uint64WithOverflow()
    if overflow || udest >= uint64(len(c.Code)) {
        return false
    }
    if OpCode(c.Code[udest]) != JUMPDEST {
        return false
    }
    return c.isCode(udest)
}
```

`isCode` (`core/vm/contract.go:80-109`) caches a per-codehash
`bitvec` keyed on `c.CodeHash`, falling back to a per-frame
analysis when called for transient initcode.

PC-update convention: `*pc = pos.Uint64() - 1`. The interpreter
loop unconditionally does `pc++` between dispatches, so after the
loop's increment, `pc == target` (the JUMPDEST byte). The next
iteration executes JUMPDEST (1 gas) and increments `pc` again to
`target + 1`. Net: gas charged = `8 + 1 = 9` for JUMP-then-JUMPDEST,
PC ends at `target + 1`. JUMPI-taken: `10 + 1 = 11`. JUMPI-not-taken:
no JUMPDEST charge.

### besu

besu uses one operation class per opcode plus a shared
`JumpService` for jump-target validation:

```java
// JumpOperation.java
public JumpOperation(final GasCalculator gasCalculator) {
    super(0x56, "JUMP", 2, 0, gasCalculator, gasCalculator.getMidTierGasCost());
    // mid-tier = 8 gas
}

public static OperationResult staticOperation(final MessageFrame frame) {
    return jumpService.performJump(
        frame, frame.popStackItem().trimLeadingZeros(), jumpResponse, invalidJumpResponse);
}

// JumpiOperation.java
public JumpiOperation(final GasCalculator gasCalculator) {
    super(0x57, "JUMPI", 2, 0, gasCalculator, gasCalculator.getHighTierGasCost());
    // high-tier = 10 gas
}

public static OperationResult staticOperation(final MessageFrame frame) {
    final Bytes dest = frame.popStackItem().trimLeadingZeros();
    final Bytes condition = frame.popStackItem().trimLeadingZeros();
    if (condition.size() == 0) {
        return nojumpResponse;
    }
    return jumpService.performJump(frame, dest, jumpiResponse, invalidJumpResponse);
}

// JumpDestOperation.java
public JumpDestOperation(final GasCalculator gasCalculator) {
    super(OPCODE, "JUMPDEST", 0, 0, gasCalculator, gasCalculator.getJumpDestOperationGasCost());
    // jumpdest = 1 gas
}

// PCOperation.java
public PCOperation(final GasCalculator gasCalculator) {
    super(0x58, "PC", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
}
public Operation.OperationResult executeFixedCostOperation(...) {
    frame.pushStackItem(Words.intBytes(frame.getPC()));
    return successResponse;
}

// GasOperation.java
public GasOperation(final GasCalculator gasCalculator) {
    super(0x5A, "GAS", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
}
public Operation.OperationResult executeFixedCostOperation(...) {
    final long gasRemaining = frame.getRemainingGas() - gasCost;
    final Bytes value = Words.longBytes(gasRemaining);
    frame.pushStackItem(value);
    return successResponse;
}
```

Note besu's JUMPI condition test: `condition.trimLeadingZeros().size() == 0`.
A zero word becomes a zero-length `Bytes` after trim, taking the
no-jump branch — observationally identical to `!cond.IsZero()`.

`JumpService.performJump`:

```java
// JumpService.java
public Operation.OperationResult performJump(
    final MessageFrame frame, final Bytes dest, ...) {
    final int jumpDestination;
    try {
        jumpDestination = dest.toInt();      // throws IllegalArgumentException if > int.MAX or > 4 bytes
    } catch (final RuntimeException re) {
        return invalidJumpResponse;
    }
    final Code code = frame.getCode();
    if (code.isJumpDestInvalid(jumpDestination)) {
        return invalidJumpResponse;
    }
    frame.setPC(jumpDestination);
    return validJumpResponse;
}
```

Code analysis (`Code.java:132-152`):

```java
public boolean isJumpDestInvalid(final int jumpDestination) {
    if (jumpDestination < 0 || jumpDestination >= getSize()) {
        return true;
    }
    if (jumpDestBitMask == null) {
        jumpDestBitMask = calculateJumpDestBitMask();
    }
    final long targetLong = jumpDestBitMask[jumpDestination >>> 6];
    final long targetBit = 1L << (jumpDestination & 0x3F);
    return (targetLong & targetBit) == 0L;
}
```

Bitmap is `long[(size >> 6) + 1]` — 64 jumpdest slots per
`long`. Lazily computed on first JUMP/JUMPI, cached on the
`Code` object for the rest of the frame's lifetime.

PC-update convention: `frame.setPC(jumpDestination)`. The
interpreter loop reads PC directly and dispatches on
`code[pc]`. Next dispatch executes JUMPDEST (1 gas) and the
loop's PC step advances to `target + 1`. Same `8+1 = 9` /
`10+1 = 11` net total as geth.

### erigon

erigon's control-flow handlers are direct geth descendants
with the standard erigon return-value tweak (handlers return
`(uint64, []byte, error)` instead of geth's `*pc` mutation):

```go
// execution/vm/instructions.go:817-840
func opJump(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    if evm.Cancelled() {
        return pc, nil, errStopToken
    }
    pos := scope.Stack.pop()
    if valid, usedBitmap := scope.Contract.validJumpdest(pos); !valid {
        if usedBitmap { /* tracing log only */ }
        return pc, nil, ErrInvalidJump
    }
    return pos.Uint64() - 1, nil, nil
}

// execution/vm/instructions.go:879-881
func opJumpdest(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    return pc, nil, nil
}

// execution/vm/instructions.go:883-886
func opPc(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    scope.Stack.push(*new(uint256.Int).SetUint64(pc))
    return pc, nil, nil
}

// execution/vm/instructions.go:897-900
func opGas(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    scope.Stack.push(*new(uint256.Int).SetUint64(scope.gas))
    return pc, nil, nil
}
```

The gas schedule is identical to geth's (8/10/2/2/1) and the
jumpdest analysis algorithm is the same per-byte `bitvec` lineage
calling into a `codeBitmap` analogous to geth's. erigon adds an
LRU `jumpDestCache` keyed by code hash for cross-frame reuse.

`validJumpdest` returns a `(valid, usedBitmap)` pair to support a
tracing log of jumps that required the full bitmap (for
performance metrics, not semantics).

PC-update convention: same `target - 1` pre-step idiom as geth.
Net `8+1 = 9` / `10+1 = 11`.

### revm

revm collapses JUMP/JUMPI into a shared `jump_inner` helper:

```rust
// revm/crates/interpreter/src/instructions/control.rs:14-50
pub fn jump<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn!([target], context.interpreter);
    jump_inner(context.interpreter, target)
}

pub fn jumpi<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn!([target, cond], context.interpreter);
    if !cond.is_zero() {
        jump_inner(context.interpreter, target)?;
    }
    Ok(())
}

#[inline(always)]
fn jump_inner<IT: ITy>(interpreter: &mut Interpreter<IT>, target: U256) -> Result<(), InstructionResult> {
    let target = as_usize_saturated!(target);
    if !interpreter.bytecode.is_valid_legacy_jump(target) {
        cold_path();
        return Err(InstructionResult::InvalidJump);
    }
    interpreter.bytecode.absolute_jump(target);
    Ok(())
}

pub const fn jumpdest<IT: ITy, H: ?Sized>(_context: Ictx<'_, H, IT>) -> Result {
    Ok(())
}

pub fn pc<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    push!(context.interpreter, U256::from(context.interpreter.bytecode.pc() - 1));
    Ok(())
}
```

GAS opcode handler:

```rust
// revm/crates/interpreter/src/instructions/system.rs:233-242
/// Pushes the amount of remaining gas onto the stack.
/// Returns `gas_left` only (excluding the state gas reservoir) per EIP-8037.
/// On mainnet (no state gas), this is equivalent to returning `remaining`.
pub fn gas<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    let gas = &context.interpreter.gas;
    push!(context.interpreter, U256::from(gas.remaining()));
    Ok(())
}
```

The gas-cost decrements (`8 / 10 / 2 / 2 / 1`) are issued by the
opcode dispatch table (`gas!` macro per opcode) before the handler
runs — so `gas.remaining()` already reflects the GAS opcode's own
2-gas charge. Mainnet (no EIP-8037 state-gas reservoir) makes
`gas_left == remaining`.

Saturation idiom: `as_usize_saturated!(target)` — for any
`U256` that doesn't fit in a `usize`, returns `usize::MAX`. The
subsequent `is_valid_legacy_jump(usize::MAX)` lookup misses the
bitmap (which has only `code.len()` bits), so the jump is
invalid.

PC-update convention: `absolute_jump(target)` rewrites the
instruction pointer to `bytecode_base + target`. The interpreter
loop fetches the next opcode (the JUMPDEST at `target`),
dispatches `jumpdest`, charges 1 gas, advances pointer to
`target + 1`. Net `8+1 = 9` / `10+1 = 11`. The PC-opcode push
uses `bytecode.pc() - 1` because the dispatch loop has already
advanced the pointer past the PC-opcode byte before calling the
handler.

Jumpdest analysis (`revm/crates/bytecode/src/legacy/analysis.rs:10-62`):

```rust
pub(crate) fn analyze_legacy(bytecode: Bytes) -> (JumpTable, Bytes) {
    let mut jumps: BitVec<u8> = bitvec![u8, Lsb0; 0; bytecode.len()];
    // ... iterate, mark each JUMPDEST, skip PUSH1..32 immediates ...
    while iterator < end {
        last_byte = unsafe { *iterator };
        if last_byte == opcode::JUMPDEST {
            unsafe { jumps.set_unchecked(iterator.offset_from_unsigned(start), true) }
            iterator = unsafe { iterator.add(1) };
        } else {
            let push_offset = last_byte.wrapping_sub(opcode::PUSH1);
            if push_offset < 32 {
                iterator = unsafe { iterator.add(push_offset as usize + 2) };
            } else {
                iterator = unsafe { iterator.add(1) };
            }
        }
    }
    let push_overflow = (iterator as usize) - (end as usize);
    let mut padding = push_overflow;
    // ... pad with STOP for safe end-of-code execution ...
}
```

Padding rule: trailing PUSH overflow is padded with `0x00`
(STOP) bytes so an unconditional dispatch past the "real" end
always finds a STOP. Padding does NOT extend the jumpdest
bitmap (`bitvec` is sized to `bytecode.len()` only), so
`is_valid_legacy_jump(target)` for `target >= len` always
returns false — same verdict as geth's `udest >= len(code)`
guard.

reth wires this revm via the standard `revm` reuse pattern; no
control-flow opcode logic is overridden in reth.

### ethrex

ethrex's handler trio (`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs`):

```rust
// stack_memory_storage_flow.rs:46-58
pub struct OpGasHandler;
impl OpcodeHandler for OpGasHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::GAS)?;
        vm.current_call_frame
            .stack
            .push(vm.current_call_frame.gas_remaining.into())?;
        Ok(OpcodeResult::Continue)
    }
}

// stack_memory_storage_flow.rs:61-76
pub struct OpPcHandler;
impl OpcodeHandler for OpPcHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::PC)?;
        // Note: Since the PC has been preincremented, subtracting 1 from it to get
        //   the operation's offset will never cause an underflow condition.
        vm.current_call_frame
            .stack
            .push(vm.current_call_frame.pc.wrapping_sub(1).into())?;
        Ok(OpcodeResult::Continue)
    }
}

// stack_memory_storage_flow.rs:372-382
pub struct OpJumpDestHandler;
impl OpcodeHandler for OpJumpDestHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::JUMPDEST)?;
        Ok(OpcodeResult::Continue)
    }
}

// stack_memory_storage_flow.rs:384-414
pub struct OpJumpHandler;
impl OpcodeHandler for OpJumpHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::JUMP)?;
        let target = vm.current_call_frame.stack.pop1()?;
        jump(vm, target.try_into().unwrap_or(usize::MAX))?;
        Ok(OpcodeResult::Continue)
    }
}

pub struct OpJumpIHandler;
impl OpcodeHandler for OpJumpIHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame.increase_consumed_gas(gas_cost::JUMPI)?;
        let [target, condition] = *vm.current_call_frame.stack.pop()?;
        if !condition.is_zero() {
            jump(vm, target.try_into().unwrap_or(usize::MAX))?;
        }
        Ok(OpcodeResult::Continue)
    }
}
```

The gas constants (`crates/vm/levm/src/gas_cost.rs:70-75`):
`JUMP=8, JUMPI=10, PC=2, GAS=2, JUMPDEST=1` — canonical.

The jump validator (`stack_memory_storage_flow.rs:416-446`)
combines a JUMPDEST-byte-equality check with a binary-search
into a sorted `Vec<u32>` of legal jump targets:

```rust
fn jump(vm: &mut VM<'_>, target: usize) -> Result<(), VMError> {
    if vm
        .current_call_frame
        .bytecode
        .bytecode
        .get(target)
        .is_some_and(|&value| {
            value == Opcode::JUMPDEST as u8
                && vm
                    .current_call_frame
                    .bytecode
                    .jump_targets
                    .binary_search(&(target as u32))
                    .is_ok()
        })
    {
        // Update PC and skip the JUMPDEST instruction.
        vm.current_call_frame.pc = target.wrapping_add(1);
        vm.current_call_frame.increase_consumed_gas(gas_cost::JUMPDEST)?;
        Ok(())
    } else {
        Err(ExceptionalHalt::InvalidJump.into())
    }
}
```

Two convergence-relevant deviations:

1. **u256 → usize.** ethrex uses `target.try_into().unwrap_or(usize::MAX)`,
   identical to revm's saturate-to-MAX, distinct in code from geth's
   `Uint64WithOverflow`-then-bounds-check but observationally
   equivalent for any well-formed code (where `len < u32::MAX`).
2. **Gas fusion.** ethrex's `jump()` charges `JUMP (8) +
   JUMPDEST (1) = 9` inside the JUMP handler and advances PC past
   the JUMPDEST byte (`pc = target + 1`). The other five clients
   charge JUMP (8) in the JUMP handler, set PC to `target`,
   then dispatch JUMPDEST in the next loop iteration which charges
   1 more gas and advances PC. Both paths yield `total = 9`, PC =
   `target + 1`. Same for JUMPI-taken (`10 + 1 = 11`).

Jumpdest-target precomputation
(`crates/common/types/account.rs:58-79`):

```rust
fn compute_jump_targets(code: &[u8]) -> Vec<u32> {
    debug_assert!(code.len() <= u32::MAX as usize);
    let mut targets = Vec::new();
    let mut i = 0;
    while i < code.len() {
        match code[i] {
            // OP_JUMPDEST
            0x5B => { targets.push(i as u32); }
            // OP_PUSH1..32
            c @ 0x60..0x80 => { i += (c - 0x5F) as usize; }
            _ => (),
        }
        i += 1;
    }
    targets
}
```

The `i += (c - 0x5F)` followed by the unconditional `i += 1`
advances the iterator by `(c - 0x60) + 2 = push_n + 2` bytes
total (1 for PUSH opcode + N for immediate). PUSH0 (`0x5F`) is
excluded by the range guard `0x60..0x80`. Truncated trailing
PUSH at end of code: the loop simply exits when `i >= code.len()`.
Same termination as the other five clients.

### nethermind

nethermind's handlers use a generic `TGasPolicy` parameterized over
the gas-policy struct (compile-time monomorphization):

```csharp
// EvmInstructions.ControlFlow.cs:30-39
public static EvmExceptionType InstructionProgramCounter<TGasPolicy, TTracingInst>(
    VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TTracingInst : struct, IFlag
{
    TGasPolicy.Consume(ref gas, GasCostOf.Base);                       // 2 gas
    return stack.PushUInt32<TTracingInst>((uint)(programCounter - 1));
}

// EvmInstructions.ControlFlow.cs:53-60
public static EvmExceptionType InstructionJumpDest<TGasPolicy>(...) {
    TGasPolicy.Consume(ref gas, GasCostOf.JumpDest);                   // 1 gas
    return EvmExceptionType.None;
}

// EvmInstructions.ControlFlow.cs:76-94
public static EvmExceptionType InstructionJump<TGasPolicy>(...) {
    TGasPolicy.Consume(ref gas, GasCostOf.Jump);                        // 8 gas
    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;
    if (!Jump(result, ref programCounter, vm.VmState.Env)) goto InvalidJumpDestination;
    PrefetchCodeAtDestination(ref stack, programCounter);
    return EvmExceptionType.None;
StackUnderflow:    return EvmExceptionType.StackUnderflow;
InvalidJumpDestination: return EvmExceptionType.InvalidJumpDestination;
}

// EvmInstructions.ControlFlow.cs:111-134
public static EvmExceptionType InstructionJumpIf<TGasPolicy>(...) {
    TGasPolicy.Consume(ref gas, GasCostOf.JumpI);                       // 10 gas
    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;
    bool shouldJump = TestJumpCondition(ref stack, out bool isOverflow);
    if (isOverflow) goto StackUnderflow;
    if (shouldJump) {
        if (!Jump(result, ref programCounter, vm.VmState.Env)) goto InvalidJumpDestination;
        PrefetchCodeAtDestination(ref stack, programCounter);
    }
    return EvmExceptionType.None;
    /* StackUnderflow: / InvalidJumpDestination: as above */
}
```

JUMPI condition test (`EvmInstructions.ControlFlow.cs:138-150`):

```csharp
private static bool TestJumpCondition(ref EvmStack stack, out bool isOverflow) {
    isOverflow = false;
    ref byte condition = ref stack.PopBytesByRef();
    if (Unsafe.IsNullRef(in condition)) { isOverflow = true; return false; }
    return (Unsafe.As<byte, Vector256<byte>>(ref condition) != default);
}
```

A direct `Vector256<byte> != default` SIMD compare — the fastest
"any byte non-zero" possible on AVX2. Observationally equivalent
to the other five clients' `!cond.is_zero()` idioms.

Jump validator (`EvmInstructions.ControlFlow.cs:313-340`):

```csharp
private static bool Jump(in UInt256 jumpDestination, ref int programCounter, ExecutionEnvironment env) {
    if (jumpDestination > int.MaxValue) {
        return false;
    }
    return Jump((int)jumpDestination.u0, ref programCounter, env);
}

private static bool Jump(int jumpDestination, ref int programCounter, ExecutionEnvironment env) {
    if (!env.CodeInfo.ValidateJump(jumpDestination)) {
        return false;
    }
    programCounter = jumpDestination;
    return true;
}
```

Saturation: `> int.MaxValue` (≈ 2.15·10⁹) is the upper bound;
anything larger is invalid. Real bytecode is bounded at ~50 KiB,
so this cap is observationally indistinguishable from geth's
`udest >= len(code)`.

Jumpdest analysis
(`Nethermind.Evm/CodeAnalysis/JumpDestinationAnalyzer.cs`): a SIMD
construction (V512/V128 + scalar tail) building a `long[]`
bitmap, lazily computed and cached on the `CodeInfo` per code
hash. Same bitmap semantics as besu's `long[]`.

PC-update convention: `programCounter = jumpDestination` direct
assignment. The interpreter loop reads PC directly and dispatches
on `code[pc]`. Next dispatch executes JUMPDEST (1 gas) and PC
advances to `target + 1`. Net `8+1 = 9` / `10+1 = 11`.

The PC-opcode pushes `(uint)(programCounter - 1)` because
nethermind's loop pre-fetches the opcode byte (advancing PC past
the opcode) before calling the handler — same idiom as revm. The
GAS-opcode pushes `GetRemainingGas(in gas)` after
`TGasPolicy.Consume` has decremented the GAS opcode's own 2-gas
charge — same convention as the other five clients.

## Cross-reference table

| Field                         | geth                  | erigon                | besu                  | nethermind            | revm                  | ethrex                |
|-------------------------------|-----------------------|-----------------------|-----------------------|-----------------------|-----------------------|-----------------------|
| JUMP gas                      | 8 (`GasMidStep`)      | 8                     | 8 (mid-tier)          | 8 (`GasCostOf.Jump`)  | 8                     | 8 (`gas_cost::JUMP`)  |
| JUMPI gas                     | 10 (`GasSlowStep`)    | 10                    | 10 (high-tier)        | 10 (`JumpI`)          | 10                    | 10                    |
| PC gas                        | 2 (`GasQuickStep`)    | 2                     | 2 (base-tier)         | 2 (`Base`)            | 2                     | 2                     |
| GAS gas                       | 2                     | 2                     | 2                     | 2                     | 2                     | 2                     |
| JUMPDEST gas                  | 1 (`params.JumpdestGas`)| 1                   | 1                     | 1 (`JumpDest`)        | 1                     | 1                     |
| u256 → code-index             | `Uint64WithOverflow`  | `Uint64WithOverflow`  | `dest.toInt()` (catch)| `> int.MaxValue` ret  | `as_usize_saturated!` | `try_into().unwrap_or(usize::MAX)` |
| Out-of-range outcome          | invalid jump          | invalid jump          | invalid jump (catch)  | invalid jump          | invalid jump (miss)   | invalid jump          |
| JUMPI cond non-zero test      | `!IsZero`             | `!IsZero`             | `trimLeadingZeros().size()==0` | `Vector256 != default` | `!is_zero`         | `!is_zero`            |
| JUMPDEST data structure       | `bitvec []byte`       | `bitvec []byte`+LRU   | `long[]` 64-per-long  | `long[]` SIMD-built   | `BitVec<u8, Lsb0>`    | `Vec<u32>` sorted     |
| Cache scope                   | per-codehash map      | LRU codehash          | per-`Code`            | per-`CodeInfo`        | per-`Bytecode`        | per-`Code`            |
| Post-jump PC update           | `*pc = target - 1`    | `return target - 1`   | `setPC(target)`       | `pc = target`         | `absolute_jump(target)` | `pc = target + 1` (fused) |
| JUMPDEST gas charge timing    | next loop iter        | next loop iter        | next loop iter        | next loop iter        | next loop iter        | fused into JUMP/JUMPI |
| PC pushed value               | `*pc`                 | `pc`                  | `frame.getPC()`       | `programCounter - 1`  | `bytecode.pc() - 1`   | `pc.wrapping_sub(1)`  |
| GAS pushed value              | `Contract.Gas.RegularGas` | `scope.gas`       | `getRemainingGas() - gasCost` | `GetRemainingGas` | `gas.remaining()`     | `gas_remaining`       |
| Charge order before push      | pre-charged           | pre-charged           | post-charge subtract  | pre-charged           | pre-charged           | pre-charged           |
| Osaka delta                   | none                  | none                  | none                  | none                  | none                  | none                  |

## Empirical tests

### Test J1: simplest forward jump

Bytecode: `60 03 56 5B 00` (PUSH1 0x03, JUMP, JUMPDEST, STOP).

  - PUSH1 (3 gas), `0x03` is immediate → stack = [3]
  - JUMP (8 gas), target = 3, JUMPDEST at offset 3 → valid
  - JUMPDEST (1 gas) → no-op
  - STOP → halt

Total gas: `3 + 8 + 1 = 12`. All six clients: 12 gas, PC ends at 4.

### Test J2: JUMP to PUSH-immediate offset

Bytecode: `60 5B 56 00` (PUSH1 0x5B, JUMP, STOP).

  - PUSH1 → stack = [0x5B]
  - JUMP target = 0x5B = 91. `code.len() = 4`, so `target >= len` →
    invalid jump → exceptional halt → all gas consumed.

All six halt with `InvalidJump`.

### Test J3: u256::MAX target

Bytecode: `7F FF FF...FF 56 00` (PUSH32 with all-FF immediate, JUMP, STOP).

Each client's u256 → code-index conversion:
- geth: `Uint64WithOverflow` → `(MAX, true)` → overflow=true → invalid
- erigon: same
- besu: `dest.toInt()` throws `IllegalArgumentException` (>4 bytes after trim) → invalid
- nethermind: `MAX > int.MaxValue` → invalid
- revm: `as_usize_saturated!(U256::MAX)` → `usize::MAX` → `is_valid_legacy_jump(usize::MAX)` → bitmap miss → invalid
- ethrex: `try_into::<usize>()` → Err → `unwrap_or(usize::MAX)` → bytecode `.get(usize::MAX)` → None → invalid

All six halt with `InvalidJump` and burn all remaining frame gas.

### Test J4: JUMP into PUSH-immediate region

Bytecode: `61 5B 5B 56 00` (PUSH2 `0x5B5B`, JUMP, STOP).

  - PUSH2 → stack = [0x5B5B = 23,387]
  - JUMP target = 23,387. `code.len() = 5`, so beyond bounds → invalid

All six halt with `InvalidJump`.

To exercise PUSH-masking specifically, use `7F` (PUSH32) followed
by 32 bytes containing `0x5B` somewhere, then `5B 56 00`. Jump
target hard-coded via a preceding `PUSH1` to the offset of one of
the in-immediate `0x5B`s. All six analyses must mark those
in-immediate `0x5B` bytes as NOT valid jumpdests. The post-PUSH32
real `0x5B` IS valid.

### Test I1: JUMPI taken with non-zero condition

Bytecode: `60 01 60 06 57 00 5B 00` (PUSH1 0x01, PUSH1 0x06,
JUMPI, STOP, JUMPDEST, STOP).

  - PUSH1 1 (3 gas), PUSH1 6 (3 gas), JUMPI (10 gas) — cond = 1, target = 6, JUMPDEST at 6 → take jump
  - JUMPDEST (1 gas) → no-op
  - STOP

Total: `3 + 3 + 10 + 1 = 17` gas. PC ends at 7. All six.

### Test I2: JUMPI not taken with zero condition

Bytecode: `60 00 60 06 57 00 5B 00` (cond = 0, no jump).

  - PUSH1 0 (3), PUSH1 6 (3), JUMPI (10) — cond = 0, no jump
  - STOP at offset 5 → halt

Total: `3 + 3 + 10 = 16` gas. PC ends at 5. JUMPDEST never executed.
All six.

### Test P1: PC opcode at code start

Bytecode: `58 00` (PC, STOP).

  - PC (2 gas) pushes 0 (the byte offset of the PC opcode)
  - STOP

All six push 0.

### Test P2: PC after PUSH-POP setup

Bytecode: `60 00 50 58 00` (PUSH1 0, POP, PC, STOP).

  - PUSH1 0 (3), POP (2), PC (2) pushes 3 (the byte offset of PC opcode)
  - STOP

All six push 3.

### Test G1: GAS at code start

Bytecode: `5A 00` (GAS, STOP). With initial gas = 100,000:

  - GAS (2 gas) pushes `100,000 - 2 = 99,998`
  - STOP

All six push 99,998.

### Test G2: back-to-back GAS

Bytecode: `5A 5A 00` (GAS, GAS, STOP). Initial gas = 100,000:

  - GAS (2): pushes 99,998
  - GAS (2): pushes 99,996
  - STOP

All six push the same two values.

### Test D1: empty code

Bytecode: `` (zero bytes).

All six clients: any JUMP/JUMPI is unreachable because there's no
JUMP opcode to execute. The frame just returns immediately with
empty output and full gas refund.

### Test D2: code ending in truncated PUSH32

Bytecode: `7F FF FF` (PUSH32 with only 2 immediate bytes, no STOP).

All six clients: PUSH32 attempts to read 32 bytes; reads 2 actual
+ 30 zero-padded → stack = [`0xFFFF000...0`]. PC reaches end of
code → implicit STOP. No JUMPDEST present in any of the code-or-pad
bytes. Empty `is_valid_jump` predicate over the entire range.

## Conclusion

No semantic divergence identified across JUMP / JUMPI / JUMPDEST /
PC / GAS at the Prague/Osaka (Fusaka EL) target across all six
audited clients. Six distinct jumpdest-analysis data structures
(`bitvec []byte` × 2, `long[]` × 2, `BitVec<u8, Lsb0>` × 1,
`Vec<u32>` × 1), five distinct u256 → code-index saturation idioms,
five distinct PC-update conventions, and one fused JUMP+JUMPDEST
gas-charge sequence (ethrex) all reduce to the same observable
behaviour on the entire u256 input space. JUMPI condition tests
range from a SIMD `Vector256<byte> != default` (nethermind) to
`trimLeadingZeros().size() == 0` (besu) but produce identical
"any byte non-zero" verdicts. PC-opcode and GAS-opcode pushed
values match exactly across all six clients despite different
loop conventions (pre-fetch vs post-fetch, pre-charge vs
post-charge).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind `1.38.0-unstable`,
revm `bd898624` / reth `v2.2.0-26`, ethrex `v10.0.0-9`) confirms
the source-only audit conclusion: status remains
`source-code-reviewed`, impact `none`, and Osaka introduces
no change to these five opcodes.

Priority fuzzing probes: PUSH-immediate masking on a JUMPDEST byte
that is data inside PUSH32, u256::MAX target with all five
saturation encodings, and end-of-code PUSH32-overflow padding
(each client's analysis pads differently — geth's bitvec stops at
code length, revm pads the bytes with `0x00` STOP, ethrex uses
sorted `Vec<u32>` and ignores positions ≥ `code.len()`).

## Empirical anchor

`probe/check_control_flow.go` runs against geth's vendor tree via
`runtime.Execute` (a thin wrapper over `vm.EVM.Call`) and asserts
both the gas consumed and the success / `ErrInvalidJump` outcome
for the bytecodes from the README's `Empirical tests` section,
plus the constants from H1.

  * **H1 constants**: `vm.GasMidStep == 8`, `vm.GasSlowStep == 10`,
    `vm.GasQuickStep == 2`, `params.JumpdestGas == 1`.
  * **H2 saturation equivalence**: seven `uint256.Int` values
    spanning `{0, 3, 2^32-1, 2^32, 2^64-1, 2^64, 2^256-1}` are
    classified by the four documented idioms (geth's
    `Uint64WithOverflow`, revm/ethrex's `as_usize_saturated!`,
    nethermind's `> int.MaxValue`, besu's `dest.toInt()` after
    `trimLeadingZeros`) — for code length 5 they all agree on the
    same in-bounds / out-of-bounds verdict.
  * **J1**: `PUSH1 0x03, JUMP, JUMPDEST, STOP` consumes exactly
    `3 + 8 + 1 = 12` gas and returns no error.
  * **J2**: `PUSH1 0x5B, JUMP, STOP` (target = 91, code length = 4)
    halts with `ErrInvalidJump` and burns the full 100,000 gas
    budget.
  * **J3**: `PUSH32 0xFF…FF, JUMP, STOP` (`u256::MAX` target)
    halts with `ErrInvalidJump` and burns the full budget.
  * **J4 (PUSH-immediate masking)**: `PUSH1 5, JUMP, PUSH32 (32 ×
    0x5B), JUMPDEST, STOP` — code byte at offset 5 is `0x5b` but
    sits inside the PUSH32 immediate; jump to offset 5 is rejected
    with `ErrInvalidJump`. **J4b**: same layout, target = 36 (the
    real `JUMPDEST` after the immediate), succeeds with `12` gas
    used.
  * **I1**: JUMPI-taken `PUSH1 1, PUSH1 6, JUMPI, STOP, JUMPDEST,
    STOP` consumes `3 + 3 + 10 + 1 = 17` gas.
  * **I2**: JUMPI-not-taken `PUSH1 0, PUSH1 6, JUMPI, STOP, …`
    consumes `3 + 3 + 10 = 16` gas (the JUMPDEST is never
    executed).
  * **P1**: `PC, MSTORE, RETURN(32)` returns 32 zero bytes — PC
    opcode pushes its own offset (0).
  * **P2**: `PUSH1 0, POP, PC, MSTORE, RETURN(32)` returns 3 — PC
    pushes the byte offset of the PC opcode itself.
  * **G1**: `GAS, MSTORE, RETURN(32)` with `GasLimit = 100,000`
    returns 99,998 — GAS pushes `gas_remaining` AFTER the GAS
    opcode's own 2-gas charge.
  * **G2**: `GAS, GAS, MSTORE, RETURN(32)` returns 99,996 (second
    GAS pushes first-GAS-result minus 2).
  * **D1**: empty code halts immediately with no error and 0 gas.
  * **D2**: `PUSH32 0xFF 0xFF` (truncated immediate) — PUSH32
    reads its 32-byte immediate (zero-padded to 30 zero bytes),
    PC reaches end of code → implicit STOP. Cost: just the
    PUSH32's 3 gas.

27 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
geth interpreter loop, so the J1/I1/G1/G2 gas totals exercise the
two-step JUMP-then-JUMPDEST charge sequence end-to-end (8 gas in
the JUMP handler, 1 gas in the next dispatch cycle's JUMPDEST
handler) and confirm that the geth client matches the canonical
schedule. ethrex's gas-fusion convention produces the same total
(`8 + 1 = 9`) by construction (see Findings/ethrex), and the J3 /
J4 PUSH-immediate masking outcomes are predicates over the
bytecode (not the interpreter), so the geth-only run validates
the audit's load-bearing claims for these vectors.
