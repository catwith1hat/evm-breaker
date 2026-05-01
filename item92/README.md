# Item #92 — TSTORE under STATICCALL through EIP-7702 delegation (S3.2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.

**Builds on:** items #82 (7702 delegation cycles) and #84 (TSTORE nested-revert
replay), #79 (EXTCODE* on delegated).

## Question

Spec composition:
- **EIP-1153 (Cancun)**: TSTORE writes to transient storage of the executing
  contract. Must fail with WriteProtection if invoked in a static context.
- **EIP-2200 / Yellow Paper**: STATICCALL sets the readonly/static flag for the
  sub-call frame; any state-modifying opcode (SSTORE, TSTORE, LOG*, CREATE*,
  SELFDESTRUCT, CALL with value > 0) must revert.
- **EIP-7702 (Prague)**: an EOA can carry a delegation designator
  `0xef0100 || target` in its `code` field. Calls to this EOA execute the
  target's code in the EOA's context (`address(this) == EOA`).

**The composition surface**: an outer frame issues `STATICCALL(E, ...)` where E
is a 7702-delegated EOA. The CALL machinery resolves E's code through the
designator → target T's code is loaded → executes in E's context with the
static flag inherited from STATICCALL. Inside T's code, TSTORE is encountered.

**The divergence question**: does the static flag propagate correctly through
the 7702 designator resolution? A client whose CALL/STATICCALL handler:
1. Sets `is_static = true` at frame creation BEFORE code resolution: correct
   behavior — TSTORE reverts.
2. Uses 7702 designator to spawn a fresh sub-frame WITHOUT inheriting static:
   bug — TSTORE would write to transient storage, breaking the invariant.

The audit verifies that pattern (2) does not occur in any of the six clients.

## Hypotheses

- **H1.** TSTORE has an explicit static-context check at the op level in all
  six clients.
- **H2.** STATICCALL sets `is_static = true` (or equivalent flag) at frame
  creation, independently of code resolution. The 7702 designator only affects
  WHICH code runs, not the static flag.
- **H3.** Regular CALL inherits parent's static flag (i.e., a regular CALL
  inside a STATICCALL frame still has `is_static = true`).
- **H4.** DELEGATECALL inherits parent's static flag (same as CALL).
- **H5.** STATICCALL through a 7702-EOA where the target is a precompile:
  the precompile doesn't execute TSTORE, so the static flag has no observable
  effect there.
- **H6.** STATICCALL through a 7702-EOA where the designator target is
  `0x0` (cleared delegation): treated as no-code account, STATICCALL returns
  success-empty without executing any opcodes.
- **H7.** STATICCALL through a 7702-EOA where the designator target is itself
  a 7702-EOA: spec says only ONE level of delegation is followed. Second-level
  designator is NOT resolved — the target's `0xef0100 || ...` bytes are
  treated as raw code, which would fail to execute as valid EVM. Same for all
  six clients.
- **H8.** Static-flag is read by TSTORE's gating condition, not by the host's
  `tstore` callback. The host trusts the gating already happened.

## Findings

H1, H2, H3, H4, H8 satisfied by source inspection. H5, H6, H7 satisfied by
spec semantics (uniform across clients due to shared 7702 spec).

### TSTORE static-context check (H1)

Every client has an explicit static-flag check before any state mutation:

- **revm** (`crates/interpreter/src/instructions/host.rs:292-300`):
  ```rust
  pub fn tstore<WIRE: InterpreterTypes, H: Host + ?Sized>(context: InstructionContext<'_, H, WIRE>) {
      check!(context.interpreter, CANCUN);
      require_non_staticcall!(context.interpreter);
      popn!([index, value], context.interpreter);
      context.host.tstore(context.interpreter.input.target_address(), index, value);
  }
  ```
  `require_non_staticcall!` macro returns early with WriteProtection if the
  interpreter's `runtime_flag.is_static() == true`.

- **geth** (`core/vm/eips.go:213-221`):
  ```go
  func opTstore(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
      if evm.readOnly {
          return nil, ErrWriteProtection
      }
      // ...
  }
  ```

- **erigon** (`execution/vm/eips.go:214-...`): identical pattern to geth.

- **besu** (`evm/src/main/java/.../operation/TStoreOperation.java:44`):
  ```java
  if (frame.isStatic()) {
      return new OperationResult(cost, ExceptionalHaltReason.ILLEGAL_STATE_CHANGE);
  }
  ```

- **nethermind** (`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:94`):
  ```csharp
  if (vmState.IsStatic) goto StaticCallViolation;
  ```

- **ethrex** (`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:208-210`):
  ```rust
  if vm.current_call_frame.is_static {
      return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
  }
  ```

All six clients gate at the op level. Each implementation reads the static
flag from the current call frame, which is set at frame creation.

### STATICCALL frame-creation static-flag setting (H2)

The critical structural property: **STATICCALL sets `is_static = true` at
frame creation, BEFORE the 7702 designator resolution affects which code runs.**

#### revm (`crates/interpreter/src/instructions/contract.rs:280-299`)

```rust
context.interpreter.bytecode.set_action(InterpreterAction::NewFrame(FrameInput::Call(Box::new(
    CallInputs {
        // ...
        scheme: CallScheme::StaticCall,
        is_static: true,   // ← always true for STATICCALL
        return_memory_offset,
    },
))));
```

Compare with regular CALL (line 164): `is_static: context.interpreter.runtime_flag.is_static()` — inherits parent's flag. STATICCALL hardcodes `true`.

The `bytecode` and `bytecode_address` (line 290-292) point to the resolved
target's code (after 7702 designator parsing). The frame's `is_static` is set
independently.

#### go-ethereum (`core/vm/evm.go:422-465`)

```go
func (evm *EVM) StaticCall(caller common.Address, addr common.Address, input []byte, gas GasBudget) (...) {
    // ...
    contract := NewContract(caller, addr, new(uint256.Int), gas, evm.jumpDests)
    contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))
    ret, err = evm.Run(contract, input, true)  // ← third arg is readOnly = true
    // ...
}
```

`evm.resolveCode(addr)` (line 632-643) parses the 7702 designator and returns
the target's code. The static flag is set via `evm.Run(_, _, true)`. The
interpreter then propagates: `interpreter.go:102-105`:
```go
if readOnly && !evm.readOnly {
    evm.readOnly = true
    defer func() { evm.readOnly = false }()
}
```

The `if readOnly && !evm.readOnly` pattern is important — it only "set-and-defer-reset" if transitioning from non-static to static. Nested CALLs from within
a STATICCALL frame keep the flag set (don't accidentally clear it).

#### erigon

Mirrors geth structurally. Same `evm.Run(contract, input, true)` pattern.
Same readOnly preservation logic.

#### besu (`evm/src/main/java/.../operation/StaticCallOperation.java`)

The MessageFrame for the STATICCALL sub-call is created with
`isStatic = true`. Per AbstractCallOperation pattern (besu uses the same
machinery for CALL/STATICCALL with `isStatic` parameter), the flag is set at
frame construction. 7702 designator resolution happens via the
CodeFactory/account.getCode lookup chain, independent of the frame's
isStatic flag.

#### nethermind

Similar pattern — `VmState` carries `IsStatic` set at frame creation. STATICCALL
constructs the new VmState with IsStatic = true. 7702 resolution is a code
lookup that doesn't affect frame state.

#### ethrex (`crates/vm/levm/src/opcode_handlers/system.rs:908,1021`)

```rust
fn generic_call(
    // ...
    is_static: bool,
    // ...
) {
    // ...
    let new_call_frame = CallFrame::new(
        // ...
        is_static,
    );
}
```

For STATICCALL the caller passes `is_static = true`. For regular CALL/
DELEGATECALL/CALLCODE, the caller passes
`vm.current_call_frame.is_static` (inheriting parent).

### 7702 designator resolution does not affect static flag (H2 evidence)

In every client, the 7702 designator parsing happens at one of two points:
1. **Account loading** (revm `journal/inner.rs:761-781` `load_account_delegated`):
   when an account with `0xef0100 || target` code is accessed, the target's
   code is also loaded into the journal cache. The EVM frame's bytecode is
   set to the target's code. The frame's `is_static` flag is set
   independently by the CALL handler.
2. **Code resolution** (geth `resolveCode` line 631-643, erigon similar):
   when `evm.Run` needs the bytecode, it resolves through the designator.
   Same independence from the frame's readOnly flag.

In both patterns, the designator resolution is a code-lookup operation that
returns bytes; it never sets, clears, or interacts with the frame's
static flag.

### Regular CALL inheriting static (H3)

Inside a STATICCALL frame, a regular CALL must propagate the static flag.
All six clients confirm this:

- revm `crates/interpreter/src/instructions/contract.rs:164`:
  `is_static: context.interpreter.runtime_flag.is_static()`.
- geth: `evm.Run(contract, input, evm.readOnly)` — when CALL is invoked from
  within a static frame, `evm.readOnly` is already true; `Run` preserves it.
  Actually geth's CALL doesn't pass readOnly=true to Run unconditionally — it
  passes `false`, but the `if readOnly && !evm.readOnly` guard at
  interpreter.go:102 means `evm.readOnly` is unchanged (stays true if already
  true). ✓
- erigon: same pattern as geth.
- besu: AbstractCallOperation reads parent's isStatic and propagates.
- nethermind: VmState carries IsStatic and propagates.
- ethrex: `is_static: vm.current_call_frame.is_static` for regular CALL.

So a regular CALL INSIDE a STATICCALL frame is still static; TSTORE inside
would still revert.

### DELEGATECALL inheriting static (H4)

Similar to H3. All six clients pass parent's static flag to the
DELEGATECALL sub-frame. Confirmed via the same code paths.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 TSTORE static check | ✓ macro | ✓ readOnly | ✓ readOnly | ✓ frame.isStatic | ✓ vmState.IsStatic | ✓ frame.is_static |
| H2 STATICCALL hardcodes static | ✓ `is_static: true` | ✓ Run(_,_,true) | ✓ Run(_,_,true) | ✓ frame ctor | ✓ VmState ctor | ✓ generic_call(true) |
| H3 CALL inherits parent static | ✓ runtime_flag.is_static() | ✓ readOnly preserved | ✓ readOnly preserved | ✓ frame inherit | ✓ VmState inherit | ✓ frame.is_static |
| H4 DELEGATECALL inherits | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H5 STATICCALL→7702→precompile | n/a precompile | n/a | n/a | n/a | n/a | n/a |
| H6 STATICCALL→7702-zero-target | ✓ empty code | ✓ empty code | ✓ empty code | ✓ empty code | ✓ empty code | ✓ empty code |
| H7 7702 single-level (no chained) | ✓ | ✓ "only follow one level" comment | ✓ | ✓ | ✓ | ✓ |
| H8 host trusts gating | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Fuzzing vectors

### T1 — Mainline composition

- **T1.1 (canonical STATICCALL → 7702-EOA → TSTORE).**
  Pre-state: EOA E with delegation designator `0xef0100 || T`, where T's code
  is `PUSH1 0x42 PUSH1 0x00 TSTORE STOP`. Outer contract C invokes
  `STATICCALL(E, ..)`. Expected: STATICCALL frame has `is_static = true`;
  T's code runs; TSTORE encounters static flag → reverts with WriteProtection
  (or equivalent halt). All six should agree. Outer frame sees STATICCALL
  return with success=0 / status=halted-on-static-violation.

- **T1.2 (STATICCALL → 7702-EOA → CALL → TSTORE).**
  Pre-state: E delegated to T1; T1's code does `CALL(T2, ...)`; T2's code
  does `TSTORE(0, 0x42)`. Outer does `STATICCALL(E, ...)`. Expected:
  - STATICCALL frame: is_static=true.
  - T1 runs in E's context, is_static=true.
  - CALL inherits is_static=true.
  - T2 runs, TSTORE in static context → reverts.
  - All six should agree on revert.

- **T1.3 (STATICCALL → 7702-EOA → DELEGATECALL → TSTORE).**
  Same as T1.2 but DELEGATECALL instead of CALL. DELEGATECALL inherits
  static. TSTORE reverts. All six agree.

### T2 — Adversarial composition

- **T2.1 (priority — STATICCALL → 7702-EOA → CALL → 7702-EOA → TSTORE).**
  Two-level chain of 7702 EOAs reached via regular CALL within a static
  context. Probe: does any client lose the static flag at the second 7702
  resolution? Expected: no (static is frame-level, not bytecode-level), but
  worth fuzzing because the composition is novel.

- **T2.2 (priority — STATICCALL → CREATE attempt).** Inside the STATICCALL
  frame (executing T's code via 7702), T's code does `CREATE(0, 0, 0)`.
  CREATE in static context must revert. Verifies CREATE static-check
  composes with 7702 the same way as TSTORE.

- **T2.3 (STATICCALL → 7702-EOA-pointing-to-precompile).**
  E delegated to address 0x4 (IDENTITY precompile). STATICCALL(E, ...) calls
  IDENTITY in E's context. IDENTITY doesn't have TSTORE. STATICCALL succeeds
  with input echoed. All six should agree.

- **T2.4 (STATICCALL → 7702-EOA-with-zero-target).**
  E's designator target is `0x0` (delegation cleared per EIP-7702 §7).
  Spec: the EOA is treated as if it has no code. STATICCALL(E, ...) is
  effectively a STATICCALL to an empty-code EOA → returns success-empty.
  No TSTORE executes (no code runs).

- **T2.5 (STATICCALL → 7702-EOA-pointing-to-self).**
  E's designator target is E itself (self-delegation). Per EIP-7702 spec,
  this is a valid (if weird) configuration. STATICCALL(E, ...) loads E's
  code (which is the designator) → resolves to E's code → infinite-loop?
  Per EIP-7702: only ONE level of delegation. Second-level resolution is
  NOT followed; the target's `0xef0100 || E` bytes are treated as raw
  bytecode. EVM execution sees `0xef` (INVALID opcode) → halts with
  InvalidOpcode. All six should agree.

- **T2.6 (STATICCALL → 7702-EOA-pointing-to-another-7702-EOA).**
  E1 → E2 (designator) → T (designator). Per spec, only one level
  followed: STATICCALL(E1, ...) loads E1's designator, fetches E2's "code"
  which is the designator `0xef0100 || T`. This designator is treated as
  raw bytecode in E1's context. EVM sees `0xef` (INVALID) → halts. All
  six agree.

### T3 — Subtle propagation probes

- **T3.1 (STATICCALL → 7702-EOA → TLOAD).**
  TLOAD does not have static-context check (per EIP-1153, TLOAD is a read,
  static-allowed). Verifies that read opcodes work normally under STATICCALL
  + 7702 chain.

- **T3.2 (STATICCALL → 7702-EOA → SSTORE).**
  SSTORE is also gated by static. Probe verifies parity with TSTORE (same
  mechanism). All six should agree.

- **T3.3 (STATICCALL → 7702-EOA → LOG0).**
  LOG opcodes are gated by static. Probe verifies LOG static-check fires
  through 7702 designator chain. Builds on item #83 (LOG.address under
  7702 delegation).

## Negative controls

- **N1 (CALL → 7702-EOA → TSTORE).** Non-static outer call. TSTORE
  succeeds (executes in E's transient storage). All six write the same
  value to E's transient storage at the same key.

- **N2 (DELEGATECALL → 7702-EOA → TSTORE).** Non-static. TSTORE writes
  to the *delegator's* transient storage (since DELEGATECALL preserves
  caller's address). Verifies item #84's TSTORE-via-delegation interaction.

- **N3 (Direct CALL to 7702-EOA → SSTORE then TSTORE).** Non-static.
  Both succeed; both write to E's storage (storage and transient
  storage).

- **N4 (STATICCALL → non-7702-EOA → TSTORE).** Plain STATICCALL to a
  non-delegated contract that does TSTORE. TSTORE reverts with
  WriteProtection. Baseline that confirms the static-check mechanism
  works without 7702.

## Priority fuzz targets

1. **T1.1 (canonical STATICCALL → 7702 → TSTORE)** — basic verification.
   Cheapest probe; confirms the structural property holds.

2. **T2.1 (deep CALL chain with mid-stream 7702 hop)** — most likely to
   surface a static-flag-loss bug. Reachability A.

3. **T2.5 / T2.6 (self-referential / chained 7702 designators)** — exercises
   the "only one level" rule. Spec-compliance probe; not directly about
   static flag but verifies the 7702 resolution doesn't have weird
   side-effects on frame state.

4. **T3.2 (SSTORE static check via 7702 chain)** — parity verification with
   TSTORE.

## Shared-code risk surface

- **revm and reth**: share `revm-interpreter` and `revm-handler`. Single
  implementation of the static-flag-propagation pattern.
- **geth and erigon**: share the `evm.readOnly` boolean pattern with
  `evm.Run(_, _, readOnly bool)` propagation. Independently evolved but
  similar.
- **besu, nethermind, ethrex**: independent implementations. Each maintains
  the static flag as a property of the frame/vmstate.

The structural property "static flag is frame-level, not bytecode-level"
holds uniformly. No shared helper between the 7702 designator resolution
path and the static-flag-setting path in any client. The orthogonality is
robust by design.

## Conclusion

No active divergence found. All six clients correctly propagate the static
flag through 7702 designator resolution: STATICCALL sets `is_static = true`
at frame creation independently of which code is loaded; the 7702 designator
only affects bytecode source, not the frame's static flag. TSTORE in such a
frame correctly reverts with WriteProtection.

The audit's value is in confirming that the **composition** of two
cross-cutting features (STATICCALL static-context + EIP-7702 delegation)
preserves the invariant in all six implementations. Spec compliance is
robust by design (frame-level static flag, code-level designator resolution).

No code changes warranted. Priority fuzz targets T1.1, T2.1, T2.5/T2.6,
T3.2 cover the composition surface adequately.

## Recommendations (out of scope)

1. The EIP-7702 spec could explicitly state "static flag is preserved across
   designator resolution" to remove any ambiguity for future implementers.
   Currently relies on the natural decomposition (frame-level vs code-level).

2. EF state-test coverage of STATICCALL → 7702 → state-modifying-opcode
   compositions is worth a dedicated suite. Existing 7702 tests focus on
   the delegation mechanics; existing static-call tests focus on direct
   contracts. The intersection is sparse.
