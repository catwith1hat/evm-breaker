---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 83, 84]
eips: [EIP-1153, EIP-2200, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 92: TSTORE under STATICCALL through EIP-7702 delegation at Prague/Osaka

## Summary

Six-client audit of the composition of three orthogonal
features at the Prague/Osaka (Fusaka EL) target:

- **EIP-1153 (Cancun)**: TSTORE writes to transient storage of
  the executing account; must fail with WriteProtection if
  invoked in a static context.
- **EIP-2200 / Yellow Paper**: STATICCALL sets the
  readonly/static flag for the sub-call frame; any
  state-modifying opcode (SSTORE, TSTORE, LOG*, CREATE*,
  SELFDESTRUCT, CALL with value > 0) must revert.
- **EIP-7702 (Prague)**: an EOA can carry a delegation
  designator `0xef0100 || target` in its `code` field. Calls
  to this EOA execute the target's code in the EOA's context
  (`address(this) == EOA`).

The composition surface: an outer frame issues `STATICCALL(E, ...)`
where E is a 7702-delegated EOA. The CALL machinery resolves
E's code through the designator → target T's code is loaded →
executes in E's context with the static flag inherited from
STATICCALL. Inside T's code, TSTORE is encountered.

The structural property that prevents divergence is **frame-level
static flag, code-level designator resolution**: STATICCALL
sets `is_static = true` at frame creation independently of
which code is loaded; the 7702 designator only affects bytecode
source, not the frame's static flag. All six clients implement
this orthogonally:

| Client      | TSTORE static check                                                      | STATICCALL frame-creation static flag                                |
|-------------|---------------------------------------------------------------------------|----------------------------------------------------------------------|
| revm/reth   | `require_non_staticcall!(context.interpreter)` macro                      | `is_static: true` hardcoded in `CallInputs` (`contract.rs:277`)      |
| geth        | `if evm.readOnly { return ErrWriteProtection }`                           | `evm.Run(contract, input, true)` (third arg = readOnly)              |
| erigon      | same as geth                                                              | same as geth                                                         |
| besu        | `if (frame.isStatic()) return ILLEGAL_STATE_CHANGE`                       | builder `.isStatic(isStatic(frame))` with `StaticCallOperation.isStatic = true` |
| nethermind  | `if (vmState.IsStatic) goto StaticCallViolation`                          | `RentFrame(... isStatic: TOpCall.IsStatic \|\| vm.VmState.IsStatic ...)` with `OpStaticCall.IsStatic = true` |
| ethrex      | `if vm.current_call_frame.is_static { return ExceptionalHalt::OpcodeNotAllowedInStaticContext.into() }` | `generic_call(... true, true, ...)` (STATICCALL passes `is_static = true`) |

Status `source-code-reviewed`, impact `none`. Osaka introduces
no change.

The 7702 designator resolution (per item #82) operates on
bytecode loading — it returns the target's runtime bytes for
EVM dispatch — but never touches the frame's static flag,
caller, or executing-account fields. This orthogonality is
preserved structurally by every client's CALL/STATICCALL
handler architecture.

## Question

For TSTORE under STATICCALL through an EIP-7702-delegated EOA
at the Fusaka EL fork target, do all six clients agree on:

  1. TSTORE has an explicit static-context check at the op
     level?
  2. STATICCALL sets `is_static = true` (or equivalent flag)
     at frame creation, independently of code resolution?
  3. The 7702 designator resolution operates only on bytecode
     loading, not on the frame's static flag?
  4. Regular CALL inherits the parent's static flag?
  5. DELEGATECALL inherits the parent's static flag?
  6. STATICCALL through a 7702-EOA where the designator target
     is a precompile: the precompile doesn't execute TSTORE,
     so static has no observable effect there?
  7. STATICCALL through a 7702-EOA where the designator target
     is `0x0` (cleared delegation): treated as no-code account
     (per item #79); STATICCALL returns success-empty without
     executing any opcodes?
  8. STATICCALL through a 7702-EOA where the designator target
     is itself a 7702-EOA: only ONE level of delegation is
     followed (per item #82); second-level designator is NOT
     resolved — the bytes `0xef0100 ||...` are dispatched as
     raw bytecode and halt on `0xef` (INVALID via EIP-3541)?
  9. The host-level `tstore` callback trusts the gating already
     happened (no second static check at the host layer)?
  10. Osaka introduces no change?

## Hypotheses

- **H1.** TSTORE has an explicit static-context check at the
  op level in all six clients.
- **H2.** STATICCALL sets `is_static = true` (or equivalent
  flag) at frame creation, independently of code resolution.
  The 7702 designator only affects WHICH code runs, not the
  static flag.
- **H3.** Regular CALL inherits parent's static flag (i.e., a
  regular CALL inside a STATICCALL frame still has
  `is_static = true`).
- **H4.** DELEGATECALL inherits parent's static flag.
- **H5.** STATICCALL through a 7702-EOA where the target is a
  precompile: the precompile doesn't execute TSTORE, so the
  static flag has no observable effect.
- **H6.** STATICCALL through a 7702-EOA where the designator
  target is `0x0` (cleared delegation, per item #79): treated
  as no-code account; STATICCALL returns success-empty.
- **H7.** STATICCALL through a 7702-EOA where the designator
  target is itself a 7702-EOA: spec says only ONE level is
  followed (per item #82). Second-level designator NOT
  resolved — the target's `0xef0100 ||...` bytes are
  treated as raw code, dispatch fails on `0xef` (INVALID per
  EIP-3541). All six agree.
- **H8.** The host-level `tstore` callback (revm) /
  `setTransientState` (geth/erigon) /
  `frame.setTransientStorageValue` (besu) /
  `WorldState.SetTransientState` (nethermind) /
  `vm.substate.set_transient` (ethrex) is invoked AFTER the
  static check fires. The host trusts the gating already
  happened — no second static check at the host layer.
- **H9.** Osaka introduces no change.

## Findings

### geth

geth's TSTORE static-context check lives at
`core/vm/eips.go:209-218`:

```go
// opTstore implements TSTORE opcode
func opTstore(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    loc := scope.Stack.pop()
    val := scope.Stack.pop()
    evm.StateDB.SetTransientState(scope.Contract.Address(), loc.Bytes32(), val.Bytes32())
    return nil, nil
}
```

`evm.readOnly` is set by the STATICCALL handler at
`core/vm/evm.go:431-467`:

```go
// StaticCall executes the contract associated with the addr with the given input
// as parameters while disallowing any modifications to the state during the call.
func (evm *EVM) StaticCall(caller common.Address, addr common.Address, input []byte, gas GasBudget) (...) {
    // ...
    contract := NewContract(caller, addr, new(uint256.Int), gas, evm.jumpDests)
    contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))
    ret, err = evm.Run(contract, input, true)  // ← third arg is readOnly = true
    // ...
}
```

`evm.resolveCode(addr)` (per item #82) parses the 7702
designator and returns the target's code. The static flag is
set via `evm.Run(_, _, true)`. The interpreter then propagates
the readOnly flag in the `if readOnly && !evm.readOnly`
pattern that only "set-and-defer-reset" if transitioning from
non-static to static — nested CALLs from within a STATICCALL
frame keep the flag set.

### besu

besu's TSTORE static-context check lives at
`evm/src/main/java/.../operation/TStoreOperation.java:35-52`:

```java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    final UInt256 key = UInt256.fromBytes(frame.popStackItem());
    final UInt256 value = UInt256.fromBytes(frame.popStackItem());

    final long cost = gasCalculator().getTransientStoreOperationGasCost();

    final long remainingGas = frame.getRemainingGas();
    if (frame.isStatic()) {
        return new OperationResult(remainingGas, ExceptionalHaltReason.ILLEGAL_STATE_CHANGE);
    } else if (remainingGas < cost) {
        return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
    } else {
        frame.setTransientStorageValue(frame.getRecipientAddress(), key, value);
        return new OperationResult(cost, null);
    }
}
```

`frame.isStatic()` is set at frame construction. besu's
`StaticCallOperation` extends `AbstractCallOperation` and
overrides `isStatic(frame)` to return `true` regardless of
parent. The `MessageFrame.Builder` chain at
`AbstractCallOperation.java:275-294` includes
`.isStatic(isStatic(frame))` — `StaticCallOperation` returns
`true`, regular `CallOperation`/`DelegateCallOperation`/`CallCodeOperation`
return the parent's `frame.isStatic()`.

7702 designator resolution happens via
`CodeDelegationHelper.getTarget(...)` (per item #82), invoked
at `AbstractCallOperation.getCode(...)`. The returned target
code is passed only through the `.code(code)` builder slot
— NOT the `.isStatic(...)` slot.

### erigon

erigon's TSTORE static check at
`execution/vm/eips.go` mirrors geth byte-for-byte:

```go
func opTstore(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    if evm.readOnly {
        return pc, nil, ErrWriteProtection
    }
    // ...
}
```

STATICCALL handler at `execution/vm/evm.go` uses the same
`evm.Run(contract, input, true)` pattern. Same readOnly
preservation logic. 7702 resolution via
`IntraBlockState.ResolveCode` is independent.

### revm

revm's TSTORE static check lives at
`crates/interpreter/src/instructions/host.rs:253-264`:

```rust
/// EIP-1153: Transient storage opcodes
/// Store value to transient storage
pub fn tstore<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CANCUN);
    require_non_staticcall!(context.interpreter);
    popn!([index, value], context.interpreter);

    context
        .host
        .tstore(context.interpreter.input.target_address(), index, value);
    Ok(())
}
```

The `require_non_staticcall!` macro returns
`InstructionResult::StateChangeDuringStaticCall` early if the
interpreter's `runtime_flag.is_static() == true`. The same
macro is used by `log<N>` (line 191), `sstore` (line 282),
`selfdestruct` (line 318), and CREATE family — uniform
gating across all state-modifying opcodes.

STATICCALL handler at
`crates/interpreter/src/instructions/contract.rs:250-283`:

```rust
pub fn static_call<IT: ITy, H: Host + ?Sized>(mut context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, BYZANTIUM);
    popn!([local_gas_limit, to], context.interpreter);
    let to = Address::from_word(B256::from(to));
    // ...

    let (gas_limit, bytecode, bytecode_hash) =
        load_acc_and_calc_gas(&mut context, to, false, false, local_gas_limit)?;

    context
        .interpreter
        .bytecode
        .set_action(InterpreterAction::NewFrame(FrameInput::Call(Box::new(
            CallInputs {
                input: CallInput::SharedBuffer(input),
                gas_limit,
                target_address: to,
                caller: context.interpreter.input.target_address(),
                bytecode_address: to,
                known_bytecode: (bytecode_hash, bytecode),
                value: CallValue::Transfer(U256::ZERO),
                scheme: CallScheme::StaticCall,
                is_static: true,
                return_memory_offset,
                reservoir: context.interpreter.gas.reservoir(),
            },
        ))));
    Err(InstructionResult::Suspend)
}
```

`is_static: true` is hardcoded for STATICCALL. Compare with
regular CALL at `:163`:
`is_static: context.interpreter.runtime_flag.is_static()` —
inherits parent's flag. STATICCALL hardcodes `true`.

The `bytecode` and `bytecode_address` (loaded via
`load_acc_and_calc_gas` which goes through
`eip7702_load_bytecode_and_cost` per item #82) point to the
resolved target's code. The frame's `is_static` is set
independently in the same `CallInputs` struct.

reth wires this revm via standard reuse pattern; no overrides.

### ethrex

ethrex's TSTORE static check lives at
`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:204-218`:

```rust
pub struct OpTStoreHandler;
impl OpcodeHandler for OpTStoreHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        if vm.current_call_frame.is_static {
            return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
        }
        // ... gas charge + transient storage write ...
    }
}
```

STATICCALL handler at
`crates/vm/levm/src/opcode_handlers/system.rs:419-440`:

```rust
// Generic call.
vm.generic_call(
    gas_limit,
    U256::zero(),
    vm.current_call_frame.to,
    address,
    address,
    true,                             // should_transfer_value
    true,                             // is_static — hardcoded for STATICCALL
    data,
    return_offset,
    return_len,
    bytecode,
    is_delegation_7702,
)
```

Compare with regular CALL handler at `:160`:
`vm.current_call_frame.is_static` — inherits parent. CALLCODE
at `:256` and DELEGATECALL at `:347` similarly inherit.
Only STATICCALL hardcodes `true`.

`generic_call` at `:900` constructs the new `CallFrame` with
the passed `is_static`:

```rust
pub fn generic_call(
    &mut self,
    gas_limit: u64,
    value: U256,
    msg_sender: Address,
    to: Address,
    code_address: Address,
    should_transfer_value: bool,
    is_static: bool,
    calldata: Bytes,
    ret_offset: usize,
    ret_size: usize,
    bytecode: Code,
    is_delegation_7702: bool,
) -> Result<OpcodeResult, VMError> {
    // ...
}
```

The `is_delegation_7702` flag is independent of `is_static`
— it only affects bytecode source resolution.

### nethermind

nethermind's TSTORE static check lives at
`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:86-95`:

```csharp
public static EvmExceptionType InstructionTStore<TGasPolicy>(...)
{
    Metrics.TstoreOpcode++;

    VmState<TGasPolicy> vmState = vm.VmState;

    // Disallow storage modification during static calls.
    if (vmState.IsStatic) goto StaticCallViolation;

    TGasPolicy.Consume(ref gas, GasCostOf.TStore);
    // ...
}
```

`vmState.IsStatic` is set at frame construction. STATICCALL
handler in `EvmInstructions.Call.cs` constructs the new
`VmState` with `isStatic: TOpCall.IsStatic || vm.VmState.IsStatic`,
where `OpStaticCall.IsStatic` is the compile-time `true`.
Regular CALL/CALLCODE/DELEGATECALL types have
`IsStatic = false`, so they inherit the parent's
`vm.VmState.IsStatic`.

The `||` ensures: if the parent is already static, the child
remains static regardless of which CALL variant is used. This
preserves the static flag across nested CALLs inside a
STATICCALL frame.

7702 resolution via `CodeInfoRepository.GetCachedCodeInfo(_, followDelegation: true, _, _)`
returns the resolved bytecode but does not touch the
`IsStatic` flag.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                                | geth                                | besu                                                              | erigon                              | revm/reth                                                       | ethrex                                                       | nethermind                                                          |
|-----------------------------------------------------------|-------------------------------------|--------------------------------------------------------------------|-------------------------------------|------------------------------------------------------------------|---------------------------------------------------------------|---------------------------------------------------------------------|
| H1: TSTORE static-context check                            | `if evm.readOnly` (`eips.go:211`)   | `if (frame.isStatic())` (`TStoreOperation.java:44`)                | `if evm.readOnly`                    | `require_non_staticcall!` (`host.rs:257`)                        | `if vm.current_call_frame.is_static` (`stack_memory_storage_flow.rs:208`) | `if (vmState.IsStatic) goto StaticCallViolation` (`Storage.cs:95`)   |
| H2: STATICCALL hardcodes static                           | `evm.Run(_, _, true)` (`evm.go:467`) | `StaticCallOperation.isStatic` returns `true`; builder `.isStatic(isStatic(frame))` | `evm.Run(_, _, true)`        | `is_static: true` in `CallInputs` (`contract.rs:277`)            | `generic_call(... true, true, ...)` (`system.rs:435-436`)    | `OpStaticCall.IsStatic = true \|\| vm.VmState.IsStatic`             |
| H3: regular CALL inherits parent static                   | `evm.readOnly` propagates via `if readOnly && !evm.readOnly` guard | parent's `frame.isStatic()` propagated by builder           | same as geth                         | `is_static: context.interpreter.runtime_flag.is_static()` (`contract.rs:163`) | `vm.current_call_frame.is_static` (`system.rs:160`)         | `OpCall.IsStatic \|\| vm.VmState.IsStatic` — `OpCall.IsStatic = false` so inherits |
| H4: DELEGATECALL inherits                                 | same as H3                           | same                                                              | same                                 | same                                                             | `vm.current_call_frame.is_static` (`system.rs:347`)          | same as H3                                                          |
| H5: STATICCALL → 7702 → precompile                        | precompile doesn't execute TSTORE; static is irrelevant | same                                                  | same                                 | same                                                             | same                                                          | same                                                                |
| H6: STATICCALL → 7702 → zero-target (no-code)             | `resolveCode` returns empty after 7702-zero clears designator (item #79); STATICCALL returns success-empty | same                                                              | same                                 | `eip7702_load_bytecode_and_cost` returns empty bytecode          | same                                                          | same                                                                |
| H7: 7702 single-level (no chained)                        | "Note we only follow one level of delegation." (item #82)| same | same                                 | `Bytecode::eip7702_address` matches once                        | `code_has_delegation` checked once                            | `if (followDelegation)` branch fires once                           |
| H8: host trusts gating                                    | `evm.StateDB.SetTransientState` no static check        | `frame.setTransientStorageValue` no static check              | same                                 | `context.host.tstore` no static check                            | `vm.substate.set_transient` no static check                  | `WorldState.SetTransientState` no static check                       |
| H9: Osaka delta                                           | none                                | none                                                              | none                                 | none                                                             | none                                                          | none                                                                |

## Empirical tests

### Test T1.1: canonical STATICCALL → 7702-EOA → TSTORE

Pre-state: EOA E with delegation designator
`0xef0100 || T`, where T's runtime code is
`PUSH1 0x42 PUSH1 0x00 TSTORE STOP`. Outer contract C invokes
`STATICCALL(E, ...)`.

Expected (all six clients):
- STATICCALL frame has `is_static = true`.
- 7702 resolver returns T's code.
- T's code runs in E's context with `is_static = true`.
- TSTORE encounters static flag → reverts with WriteProtection
  (or equivalent halt: `ErrWriteProtection` /
  `ILLEGAL_STATE_CHANGE` /
  `OpcodeNotAllowedInStaticContext` / `StaticCallViolation` /
  `StateChangeDuringStaticCall`).
- Outer frame sees STATICCALL return with success bit 0.

### Test T1.2: STATICCALL → 7702-EOA → CALL → TSTORE

Pre-state: E delegated to T1; T1's code does
`CALL(T2, ...)`; T2's code does `TSTORE(0, 0x42)`. Outer does
`STATICCALL(E, ...)`.

Expected (all six):
- STATICCALL frame: `is_static = true`.
- T1 runs in E's context, `is_static = true`.
- CALL inherits `is_static = true`.
- T2 runs, TSTORE in static context → reverts.

### Test T1.3: STATICCALL → 7702-EOA → DELEGATECALL → TSTORE

Same as T1.2 but DELEGATECALL instead of CALL.
DELEGATECALL inherits static. TSTORE reverts. All six
agree.

### Test T2.1 (priority): STATICCALL → 7702-EOA → CALL → 7702-EOA → TSTORE

Two-level chain of 7702 EOAs reached via regular CALL within
a static context. Probe: does any client lose the static flag
at the second 7702 resolution?

Expected: no (static is frame-level, not bytecode-level), but
worth fuzzing because the composition is novel. All six should
revert at the inner TSTORE.

### Test T2.2 (priority): STATICCALL → 7702 → CREATE attempt

Inside the STATICCALL frame (executing T's code via 7702),
T's code does `CREATE(0, 0, 0)`. CREATE in static context
must revert. Verifies CREATE static-check composes with 7702
the same way as TSTORE.

### Test T2.3: STATICCALL → 7702-EOA-pointing-to-precompile

E delegated to address 0x4 (IDENTITY precompile).
STATICCALL(E, ...) calls IDENTITY in E's context. IDENTITY
doesn't have TSTORE.

Expected (all six): STATICCALL succeeds with input echoed.
No static-check fires (no state-modifying opcode encountered).

### Test T2.4: STATICCALL → 7702-EOA-with-zero-target

E's designator target is `0x0` (delegation cleared per
EIP-7702 §7, per item #79). The EOA's code is empty bytes
after the de-delegation, NOT the designator marker.

Expected (all six): STATICCALL(E, ...) is effectively a
STATICCALL to an empty-code EOA → returns success-empty. No
TSTORE executes (no code runs).

### Test T2.5: STATICCALL → 7702-EOA-pointing-to-self

E's designator target is E itself. Per EIP-7702 spec, this
is a valid (if weird) configuration. STATICCALL(E, ...)
loads E's code (which is the designator) → resolves to E's
code → which is also the designator.

Per item #82: only ONE level of delegation. Second-level
resolution is NOT followed; the target's `0xef0100 || E`
bytes are treated as raw bytecode in E's context. EVM
execution sees `0xef` (INVALID per EIP-3541) → halts with
`InvalidOpcode`.

Expected (all six): STATICCALL fails with INVALID halt;
outer frame sees status=0.

### Test T2.6: STATICCALL → 7702-EOA-pointing-to-another-7702-EOA

E1 → E2 (designator) → T (designator). Per item #82, only
one level followed: STATICCALL(E1, ...) loads E1's
designator, fetches E2's "code" which is the designator
`0xef0100 || T`. This designator is treated as raw bytecode
in E1's context. EVM sees `0xef` (INVALID) → halts.

All six agree.

### Test T3.1: STATICCALL → 7702-EOA → TLOAD

TLOAD does not have static-context check (per EIP-1153, TLOAD
is a read; static-allowed).

Expected (all six): TLOAD reads transient storage from E's
namespace (the executing-account, per item #83). Returns
whatever is stored or zero. No static violation.

### Test T3.2: STATICCALL → 7702-EOA → SSTORE

SSTORE is also gated by static. Probe verifies parity with
TSTORE (same mechanism).

Expected (all six): SSTORE in static context → reverts.

### Test T3.3: STATICCALL → 7702-EOA → LOG0

LOG opcodes are gated by static. Probe verifies LOG
static-check fires through 7702 designator chain. Builds on
item #83 (LOG.address under 7702 delegation).

Expected (all six): LOG in static context → reverts.

### Test N1: CALL → 7702-EOA → TSTORE

Counter-control. Non-static outer call. TSTORE succeeds
(executes in E's transient storage, per item #84).

Expected (all six): TSTORE writes the same value to E's
transient storage at the same key.

### Test N2: DELEGATECALL → 7702-EOA → TSTORE

Counter-control. Non-static. TSTORE writes to the
*delegator's* transient storage (since DELEGATECALL preserves
caller's address per item #83).

Expected (all six): TSTORE writes to the parent frame's
executing-account's transient storage namespace.

### Test N4: STATICCALL → non-7702-EOA → TSTORE

Plain STATICCALL to a non-delegated contract that does
TSTORE. TSTORE reverts with WriteProtection. Baseline that
confirms the static-check mechanism works without 7702.

## Conclusion

No semantic divergence identified across TSTORE under
STATICCALL through EIP-7702 delegation at the Prague/Osaka
(Fusaka EL) target across all six audited clients. The
composition of three orthogonal features (EIP-1153 TSTORE
static-check, EIP-2200 STATICCALL static-flag propagation,
EIP-7702 delegation resolution) preserves the
state-modification-blocked invariant by structural
decomposition:

- **Static flag is frame-level**, set at frame construction
  by the CALL/STATICCALL handler. STATICCALL hardcodes `true`;
  regular CALL/CALLCODE/DELEGATECALL inherit the parent's
  flag.
- **7702 designator resolution is bytecode-level**, operating
  on the code-loading layer (revm `eip7702_address`, geth
  `resolveCode`, erigon `ResolveCode`, besu
  `CodeDelegationHelper.getTarget`, nethermind
  `GetCachedCodeInfo(_, followDelegation: true, _)`, ethrex
  `eip7702_get_code` via `code_has_delegation`). The resolver
  never touches the frame's static flag.
- **TSTORE's static check** reads the frame-level flag (revm
  `runtime_flag.is_static()` via `require_non_staticcall!`,
  geth/erigon `evm.readOnly`, besu `frame.isStatic()`,
  nethermind `vmState.IsStatic`, ethrex
  `vm.current_call_frame.is_static`). The check fires on
  static-context TSTORE regardless of how the bytecode reached
  the executing frame.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change.

The audit's value is in confirming that the **composition** of
three cross-cutting features preserves the invariant in all
six implementations. Spec compliance is robust by design
(frame-level static flag, code-level designator resolution).

Priority fuzzing probes:

- **T1.1**: canonical STATICCALL → 7702 → TSTORE — basic
  verification.
- **T2.1**: deep CALL chain with mid-stream 7702 hop — most
  likely to surface a static-flag-loss bug. Reachability A.
- **T2.5 / T2.6**: self-referential / chained 7702
  designators — exercises the "only one level" rule. Spec-
  compliance probe; not directly about static flag but
  verifies the 7702 resolution doesn't have weird side-effects
  on frame state.
- **T3.2 / T3.3**: SSTORE / LOG static check via 7702 chain —
  parity verification with TSTORE.

Recommendations for follow-up (out of scope):

- The EIP-7702 spec could explicitly state "static flag is
  preserved across designator resolution" to remove any
  ambiguity for future implementers. Currently relies on the
  natural decomposition (frame-level vs code-level).
- EF state-test coverage of STATICCALL → 7702 →
  state-modifying-opcode compositions is worth a dedicated
  suite. Existing 7702 tests focus on the delegation
  mechanics; existing static-call tests focus on direct
  contracts. The intersection is sparse.

## Empirical anchor

`probe/check_tstore_static_7702.go` exercises the three-feature
composition matrix end-to-end through geth's `runtime.Execute`:

  * **T1.1 (priority)**: STATICCALL(E) where E is delegated to
    T (T's runtime is `TSTORE(0, 0x42); STOP`). Empirical:
    STATICCALL status = 0, `transient[E, 0] = 0` (write was
    rolled back). Confirms TSTORE's static-check fires through
    the 7702 designator chain. Geth's `evm.readOnly` flag at
    `core/vm/eips.go:211` blocks the write; the write would
    have landed in E's transient namespace per item #84 had
    the static flag not been set.
  * **N1 control**: CALL(E) (non-static) → status = 1,
    `transient[E, 0] = 0x42`, `transient[T, 0] = 0`. Confirms
    TSTORE writes to the executing-account E's namespace
    (NOT T's), per item #83's identity preservation.
  * **T3.1**: STATICCALL(E) where T's runtime is `TLOAD(0);
    MSTORE; RETURN(0, 32)`. Status = 1 (TLOAD has no
    static-context check). Confirms reads are allowed even
    under STATICCALL through 7702 — the static-check fires
    only on writes.
  * **N4 baseline**: STATICCALL to a plain (non-7702)
    contract with TSTORE → status = 0. Confirms the
    static-check mechanism is independent of 7702 — the
    baseline behavior holds without delegation.
  * **T1.2 (priority)**: 2-level chain. STATICCALL(E1) where
    E1 → T1; T1's runtime issues CALL(E2) where E2 → T
    (TSTORE). The 2-level chain crosses two 7702 hops AND
    one explicit CALL. T1's bytecode includes a JUMPI guard
    that REVERTs on inner-CALL-fail. Empirical: outer status
    = 0, confirming the static flag is preserved through:
    (a) the first 7702 designator resolution to T1's code,
    (b) the explicit CALL inside T1 (which inherits the
    parent's static flag), and (c) the second 7702
    designator resolution to T's code, where TSTORE's
    static-check fires. **Sharp test for the
    "frame-level static, code-level designator"
    orthogonality** — any client that lost the static flag
    at any of the three boundaries would surface as
    status=1.
  * **T1.3**: same as T1.2 but T1 issues DELEGATECALL
    instead of CALL. DELEGATECALL inherits static (per
    EIP-2200 spec). Empirical: status = 0 — DELEGATECALL
    correctly preserves the static flag through the
    composition.
  * **T2.5**: STATICCALL(E) where E's designator points to
    itself. Per item #82, only one level of delegation is
    followed; the second-level "code" is the designator
    bytes `0xef0100 || E`, which dispatch on `0xef` →
    INVALID per EIP-3541. Empirical: STATICCALL status = 0,
    confirming the one-hop rule via static-context.

12 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the
live EVM dispatch loop end-to-end through `runtime.Execute`,
exercising geth's `opTstore` static-check at
`core/vm/eips.go:211` and `evm.Run(_, _, true)` STATICCALL
flag-set at `core/vm/evm.go:467`. The T1.2 priority case is
the load-bearing empirical witness for the cross-cutting
composition: a 2-level chain through 7702 → CALL → 7702 →
TSTORE preserves the static flag at every boundary, and
the inner TSTORE correctly reverts. The N1 control case
confirms that the static flag is the **only** axis blocking
the TSTORE — when removed, the write lands in E's namespace
exactly as item #84's H9 hypothesis predicts. The remaining
five clients implement the static-check via different
patterns (revm `require_non_staticcall!`, besu
`frame.isStatic()`, nethermind `vmState.IsStatic`, ethrex
`current_call_frame.is_static`) but each hooks the check at
the same opcode-level position; the geth-only run validates
the structural orthogonality of the three features
(EIP-1153 static-check, EIP-2200 STATICCALL frame flag,
EIP-7702 designator resolution).
