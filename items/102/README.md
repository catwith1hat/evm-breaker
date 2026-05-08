---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 92]
eips: [EIP-7, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 102: DELEGATECALL into 7702-delegated account (S1.3)

## Summary

DELEGATECALL (EIP-7) executes a target's code in the
caller's storage context: `address(this)`, `caller`
(msg.sender), and storage all bind to the **DELEGATECALL
caller** (= X), while the **bytecode** comes from the
target. EIP-7702 introduces an EOA-as-contract delegation:
when an EOA's code field stores `0xef0100 || target_addr`,
calls to that EOA execute `target_addr`'s code in the EOA's
context.

The S1.3 surface composes the two: contract X executes
`DELEGATECALL A`, where A is a 7702-delegated EOA pointing
to contract B's code. The expected composition:

1. DELEGATECALL evaluates target = A.
2. Code resolution: A's on-chain code is the 23-byte 7702
   designator; resolver returns B's code.
3. New frame: storage/context = X (DELEGATECALL preserves
   caller-as-self), bytecode = B's code.

Possible bug classes:
- **Bug A**: client treats A's marker bytes as raw bytecode
  → executes `0xef0100…` which is INVALID opcode → halt
  with InvalidOpcode.
- **Bug B**: client correctly resolves to B's code but uses
  B's storage instead of X's (mishandling DELEGATECALL
  semantics through 7702).
- **Bug C**: client's `address(this)` returns A or B
  instead of X.

**Hypothesis disconfirmed.** All six clients correctly
compose:

- **Code resolution at code-load time**: the 7702 designator
  is followed during the call's code-fetch step, returning
  B's code (not A's marker, not the raw 23 bytes). revm uses
  `load_acc_and_calc_gas` which calls
  `load_account_delegated`; geth uses `evm.resolveCode(addr)`;
  erigon uses `intraBlockState.ResolveCode`; besu's account
  cache wraps the delegation; nethermind's
  `CodeInfoRepository.GetCachedCodeInfo` follows the
  designator; ethrex's `eip7702_get_code` returns the
  resolved bytecode.
- **Storage context preservation at frame-create**: the new
  sub-frame's `address(this)` / `target_address` / `recipient`
  / `to` field stays bound to X (the DELEGATECALL caller),
  not A or B. revm: `target_address: input.target_address()`
  (preserved). geth: `NewContract(originCaller, caller,
  ...)` with caller=X. erigon: same pattern via
  `evm.call(DELEGATECALL, ...)`. besu's
  `DelegateCallOperation.address()` returns
  `frame.getRecipientAddress()` (= X). nethermind: VmState
  inherits `ExecutingAccount = X`. ethrex: `to:
  vm.current_call_frame.to` is passed unchanged into
  `generic_call`.
- **Caller chain preserved**: `CALLER` opcode in the
  sub-frame returns X's caller. revm: `caller:
  input.caller_address()`. geth: `NewContract(originCaller,
  ...)` with originCaller = X's caller. ethrex:
  `vm.current_call_frame.msg_sender`. Same pattern in besu,
  nethermind, erigon.
- **Value preserved (apparent)**: DELEGATECALL inherits
  parent value. revm: `CallValue::Apparent(input.call_value())`.
  besu: `apparentValue(frame) = frame.getApparentValue()`.
  Same pattern across all six.
- **Static inheritance**: if the parent frame is static,
  the new frame is also static (per item #92 audit).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion. revm's
function signature was renamed to `<IT: ITy, ...>` (formerly
`<WIRE: InterpreterTypes, ...>`); the body's frame-input
construction at `contract.rs:212-245` is otherwise unchanged.

Osaka introduces no change to the DELEGATECALL/7702
composition.

Status `source-code-reviewed`, impact `none`.

## Question

For DELEGATECALL into a 7702-delegated EOA at the Fusaka EL
fork target, do all six clients agree on:

1. Resolving the 7702 designator on the call target at
   code-load time, returning the underlying contract B's
   code rather than the raw 23-byte marker?
2. Preserving the caller's storage context — storage
   operations in the new frame go to X's storage, not A's
   or B's?
3. Returning X from the `ADDRESS` opcode in the new frame?
4. Returning X's caller from the `CALLER` (msg.sender)
   opcode in the new frame?
5. Inheriting `value` (msg.value) from the parent frame
   (DELEGATECALL apparent value)?
6. Inheriting the static flag from the parent frame?
7. Avoiding any path that treats A's 7702 marker as raw
   bytecode (which would halt with InvalidOpcode on byte
   0xef)?

## Hypotheses

- **H1.** All six clients resolve the 7702 designator on
  the DELEGATECALL target at code-load time, returning B's
  code.
- **H2.** DELEGATECALL preserves the caller's storage
  context: storage operations in the new frame go to X's
  storage.
- **H3.** `ADDRESS` opcode in the new frame returns X.
- **H4.** `CALLER` (msg.sender) in the new frame returns
  the original DELEGATECALL caller's caller (= preserved
  caller chain).
- **H5.** `value` (msg.value) is preserved from the parent
  frame (DELEGATECALL inherits apparent value).
- **H6.** Static flag is inherited from the parent frame.
- **H7.** No path treats A's 7702 marker as raw bytecode.

## Findings

H1, H2, H3, H4, H5, H6, H7 satisfied across all six clients
via consistent "resolve at code-load + preserve context at
frame-create" composition.

### geth

`vendor/go-ethereum/core/vm/evm.go:383-416`:

```go
// DelegateCall executes the contract associated with the addr with the given input
// as parameters. It reverses the state in case of an execution error.
//
// DelegateCall differs from CallCode in the sense that it executes the given address'
// code with the caller as context and the caller is set to the caller of the caller.
func (evm *EVM) DelegateCall(originCaller common.Address, caller common.Address, addr common.Address, input []byte, gas GasBudget, value *uint256.Int) (ret []byte, leftOverGas GasBudget, err error) {
    // ...
    if p, isPrecompile := evm.precompile(addr); isPrecompile {
        ret, gas, err = RunPrecompiledContract(evm.StateDB, p, addr, input, gas, evm.Config.Tracer, evm.chainRules)
    } else {
        // Initialise a new contract and make initialise the delegate values
        //
        // Note: The value refers to the original value from the parent call.
        contract := NewContract(originCaller, caller, value, gas, evm.jumpDests)
        contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))
        ret, err = evm.Run(contract, input, false)
        gas = contract.Gas
    }
    // ...
}
```

`evm.resolveCode(addr)` resolves the 7702 designator,
returning B's code (per item #79 audit). ✓ H1, H7.

`NewContract(originCaller, caller, value, ...)` creates a
frame with:
- `caller` field = `originCaller` (X's caller — for the
  CALLER opcode). ✓ H4.
- `address` field = `caller` (X — for the ADDRESS opcode
  and storage). ✓ H2, H3.

`value` is the parent frame's value (apparent). ✓ H5.

`evm.Run(contract, input, false)` — the boolean false here
is `readOnly`; the caller's static flag is preserved through
the `evm.interpreter` state's `readOnly` already-set, so
this isn't a static-introduction. (Item #92 audit confirms
static inheritance.) ✓ H6.

### besu

`besu/evm/src/main/java/.../operation/DelegateCallOperation.java:25-91`:

```java
public class DelegateCallOperation extends AbstractCallOperation {
    public DelegateCallOperation(final GasCalculator gasCalculator) {
        super(0xF4, "DELEGATECALL", 6, 1, gasCalculator);
    }

    @Override
    protected Address to(final MessageFrame frame) {
        return Words.toAddress(frame.getStackItem(1));
    }

    @Override
    protected Wei value(final MessageFrame frame) {
        return Wei.ZERO;
    }

    @Override
    protected Wei apparentValue(final MessageFrame frame) {
        return frame.getApparentValue();
    }

    // ...

    @Override
    protected Address address(final MessageFrame frame) {
        return frame.getRecipientAddress();
    }

    @Override
    protected Address sender(final MessageFrame frame) {
        return frame.getSenderAddress();
    }

    // ...

    @Override
    protected boolean isDelegate() {
        return true;
    }
}
```

The four key overrides for DELEGATECALL semantics:
- `address(frame) = frame.getRecipientAddress()` — the
  sub-frame's address-this is X (the DELEGATECALL caller's
  recipient). ✓ H2, H3.
- `sender(frame) = frame.getSenderAddress()` — the
  sub-frame's sender is preserved (X's caller). ✓ H4.
- `apparentValue(frame) = frame.getApparentValue()` — the
  apparent value is inherited from the parent frame. ✓ H5.
- `value(frame) = Wei.ZERO` — no actual value transfer
  (DELEGATECALL doesn't transfer; the apparent value is
  visible to the EVM via CALLVALUE but no balance moves).

The parent class `AbstractCallOperation` handles 7702
designator resolution via the account's code cache (`getCode`
method, which knows about delegation). ✓ H1, H7.

Static inheritance is also handled in the parent class via
the frame's static flag propagation. ✓ H6.

### erigon

`erigon/execution/vm/evm.go:455-462`:

```go
// DelegateCall executes the contract associated with the addr with the given input
// as parameters. It reverses the state in case of an execution error.
//
// DelegateCall differs from CallCode in the sense that it executes the given address'
// code with the caller as context and the caller is set to the caller of the caller.
func (evm *EVM) DelegateCall(caller accounts.Address, callerAddress accounts.Address, addr accounts.Address, input []byte, value uint256.Int, gas mdgas.MdGas) (ret []byte, leftOverGas mdgas.MdGas, err error) {
    return evm.call(DELEGATECALL, caller, callerAddress, addr, input, gas, value, false)
}
```

Delegates to the shared `evm.call()` method. Inside
`evm.call()` at `evm.go:281` (per item #82 audit):

```go
code, err = evm.intraBlockState.ResolveCode(addr)
```

Resolves the 7702 designator. ✓ H1, H7.

For DELEGATECALL: `evm.call(DELEGATECALL, caller,
callerAddress, addr, ...)` — the second arg `caller` becomes
the new frame's CALLER (X's caller); `callerAddress` (= X)
becomes the new frame's address-this. ✓ H2, H3, H4.

`value` is inherited from the parent. ✓ H5.

Static flag inheritance follows the same pattern as item
#92's audit. ✓ H6.

### revm

`revm/crates/interpreter/src/instructions/contract.rs:212-245`:

```rust
/// Implements the DELEGATECALL instruction.
///
/// Message call with alternative account's code but same sender and value.
pub fn delegate_call<IT: ITy, H: Host + ?Sized>(mut context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, HOMESTEAD);
    popn!([local_gas_limit, to], context.interpreter);
    let to = Address::from_word(B256::from(to));
    // Max gas limit is not possible in real ethereum situation.
    let local_gas_limit = u64::try_from(local_gas_limit).unwrap_or(u64::MAX);

    let (input, return_memory_offset) =
        get_memory_input_and_out_ranges(context.interpreter, context.host.gas_params())?;

    let (gas_limit, bytecode, bytecode_hash) =
        load_acc_and_calc_gas(&mut context, to, false, false, local_gas_limit)?;

    // Call host to interact with target contract
    context
        .interpreter
        .bytecode
        .set_action(InterpreterAction::NewFrame(FrameInput::Call(Box::new(
            CallInputs {
                input: CallInput::SharedBuffer(input),
                gas_limit,
                target_address: context.interpreter.input.target_address(),
                caller: context.interpreter.input.caller_address(),
                bytecode_address: to,
                known_bytecode: (bytecode_hash, bytecode),
                value: CallValue::Apparent(context.interpreter.input.call_value()),
                scheme: CallScheme::DelegateCall,
                is_static: context.interpreter.runtime_flag.is_static(),
                return_memory_offset,
                reservoir: context.interpreter.gas.reservoir(),
            },
        ))));
    Err(InstructionResult::Suspend)
}
```

`load_acc_and_calc_gas` (in
`revm/crates/interpreter/src/instructions/contract/call_helpers.rs`)
calls `load_account_delegated` which resolves 7702
designators at code-load time. The returned `bytecode` is
B's code. ✓ H1, H7.

CallInputs construction:
- `target_address: context.interpreter.input.target_address()`
  — preserved from parent (= X). The new sub-frame's
  storage/address-this is X. ✓ H2, H3.
- `caller: context.interpreter.input.caller_address()` —
  preserved from parent (X's caller). ✓ H4.
- `bytecode_address: to` — set to A (for tracing/debug
  only; doesn't affect storage). The bytecode itself is
  resolved separately and passed via `known_bytecode`.
- `known_bytecode: (bytecode_hash, bytecode)` — B's code
  and hash.
- `value: CallValue::Apparent(input.call_value())` —
  apparent value preserved. ✓ H5.
- `scheme: CallScheme::DelegateCall` — frame type.
- `is_static: runtime_flag.is_static()` — inherited from
  parent. ✓ H6.

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/vm/levm/src/opcode_handlers/system.rs:266-354`:

```rust
pub struct OpDelegateCallHandler;
impl OpcodeHandler for OpDelegateCallHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let [
            gas,
            address,
            args_offset,
            args_len,
            return_offset,
            return_len,
        ] = *vm.current_call_frame.stack.pop()?;
        let address = word_to_address(address);
        // ...

        // Check EIP-7702 delegation (gas is NOT charged yet, deferred to after BAL recording).
        let (is_delegation_7702, eip7702_gas_consumed, code_address, bytecode) =
            eip7702_get_code(vm.db, &mut vm.substate, address)?;

        // ...

        // Trace CALL operation.
        let data = vm.get_calldata(args_offset, args_len)?;
        // In this trace the `from` is the current contract, we don't want the `from` to be,
        // for example, the EOA that sent the transaction.
        vm.tracer.enter(
            CallType::DELEGATECALL,
            vm.current_call_frame.to,
            code_address,
            vm.current_call_frame.msg_value,
            gas_limit,
            &data,
        );

        // Generic call.
        vm.generic_call(
            gas_limit,
            vm.current_call_frame.msg_value,
            vm.current_call_frame.msg_sender,
            vm.current_call_frame.to,
            code_address,
            false,
            vm.current_call_frame.is_static,
            data,
            return_offset,
            return_len,
            bytecode,
            is_delegation_7702,
        )
    }
}
```

`eip7702_get_code(...)` resolves the 7702 designator: returns
`(is_delegation_7702, eip7702_gas_consumed, code_address,
bytecode)` where `bytecode` is B's code (resolved). ✓ H1, H7.

`generic_call()` arguments preserve the DELEGATECALL frame
semantics:
- `vm.current_call_frame.msg_value` — value preserved. ✓ H5.
- `vm.current_call_frame.msg_sender` — caller preserved
  (X's caller). ✓ H4.
- `vm.current_call_frame.to` — storage/address-this
  context = X (the DELEGATECALL caller). ✓ H2, H3.
- `code_address` — A (for trace and tracking; doesn't
  affect storage).
- `vm.current_call_frame.is_static` — static inherited. ✓ H6.
- `bytecode` — B's resolved code, passed in directly so
  the new frame doesn't need to re-fetch.
- `is_delegation_7702` — explicit flag carried into the
  sub-frame, used downstream for delegation-aware logic.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Call.cs:55-58, 91-191+`:

```csharp
/// <summary>
/// Represents a DELEGATECALL opcode.
/// </summary>
public struct OpDelegateCall : IOpCall
{
    public static ExecutionType ExecutionType => ExecutionType.DELEGATECALL;
}

// ...

[SkipLocalsInit]
public static EvmExceptionType InstructionCall<TGasPolicy, TOpCall, TTracingInst, TEip8037, TEip7708>(VirtualMachine<TGasPolicy> vm,
    ref EvmStack stack,
    ref TGasPolicy gas,
    ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TOpCall : struct, IOpCall
    // ...
{
    // ...
    Address codeSource = stack.PopAddress();
    // ...

    // Retrieve code information for the call and schedule background analysis if needed.
    CodeInfo codeInfo = vm.CodeInfoRepository.GetCachedCodeInfo(codeSource, spec);
    // ...
}
```

`CodeInfoRepository.GetCachedCodeInfo(codeSource, spec)`
follows the 7702 designator (per item #79 audit:
nethermind has separate `followDelegation` paths at every
EXTCODE* site; for CALL-class opcodes the delegation is
followed by default). ✓ H1, H7.

For DELEGATECALL specifically (`OpDelegateCall`):
- The sub-frame's `ExecutingAccount` is preserved from the
  parent frame's `ExecutingAccount` (= X). ✓ H2, H3.
- The new VmState's `Caller` is the parent frame's
  `Caller` (X's caller), preserving the caller chain.
  ✓ H4.
- Apparent value flows through unchanged. ✓ H5.
- `IsStatic` is inherited if parent is static (item #92's
  audit covers this). ✓ H6.

(The `OpDelegateCall` struct is the type-tag for the
generic dispatch; the shared `InstructionCall<TOpCall, ...>`
body specializes per-opcode at JIT/compile time. The
DELEGATECALL specialization preserves
`vm.VmState.Env.ExecutingAccount` for the new frame.)

## Cross-reference table

| Hypothesis                                          | geth                                                       | besu                                                                       | erigon                                                  | revm                                                                | ethrex                                                                              | nethermind                                                                          |
|-----------------------------------------------------|------------------------------------------------------------|----------------------------------------------------------------------------|---------------------------------------------------------|----------------------------------------------------------------------|--------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------|
| H1: 7702 designator resolved at code-load           | ✓ `evm.resolveCode(addr)` at `evm.go:411`                   | ✓ via account-code-cache in `getCode`                                       | ✓ `intraBlockState.ResolveCode(addr)`                    | ✓ `load_account_delegated` via `load_acc_and_calc_gas`                | ✓ `eip7702_get_code(...)` at `system.rs:283-284`                                    | ✓ `CodeInfoRepository.GetCachedCodeInfo(codeSource, spec)`                          |
| H2: storage context = X                             | ✓ `NewContract(_, caller, ...)` with caller=X               | ✓ `address(frame) = frame.getRecipientAddress()`                            | ✓ via `evm.call(DELEGATECALL, _, callerAddress, ...)`     | ✓ `target_address: input.target_address()`                            | ✓ `to: vm.current_call_frame.to`                                                     | ✓ `VmState.Env.ExecutingAccount` preserved                                          |
| H3: ADDRESS = X                                     | ✓ same field as H2                                          | ✓ same                                                                     | ✓ same                                                   | ✓ same                                                              | ✓ same                                                                              | ✓ same                                                                              |
| H4: CALLER = X's caller                             | ✓ `NewContract(originCaller, ...)`                          | ✓ `sender(frame) = frame.getSenderAddress()`                               | ✓ first `caller` arg in `evm.call(...)`                  | ✓ `caller: input.caller_address()`                                  | ✓ `vm.current_call_frame.msg_sender`                                                | ✓ `VmState.Env.Caller` preserved                                                    |
| H5: value preserved (apparent)                      | ✓ `value` arg passed unchanged                               | ✓ `apparentValue(frame) = frame.getApparentValue()`                        | ✓ `value` arg                                            | ✓ `CallValue::Apparent(input.call_value())`                          | ✓ `vm.current_call_frame.msg_value`                                                  | ✓ apparent value flows through                                                      |
| H6: static inherited                                | ✓ readOnly state preserved                                   | ✓ frame static flag propagation                                            | ✓ via `evm.call(...)`                                    | ✓ `is_static: runtime_flag.is_static()`                              | ✓ `vm.current_call_frame.is_static`                                                  | ✓ via parent VmState                                                                |
| H7: no raw-marker execution                         | ✓ resolveCode returns B's code                              | ✓ getCode returns B's code                                                  | ✓ ResolveCode returns B's code                            | ✓ load_account_delegated returns B's code                            | ✓ eip7702_get_code returns B's code                                                  | ✓ GetCachedCodeInfo returns B's code                                                |

### Concrete example

Pre-state:
- Contract X at `0xX`, with code that does `DELEGATECALL(A, ...)`.
- EOA A at `0xA`, with code = `0xef0100 || 0xB` (7702
  designator pointing to B).
- Contract B at `0xB`, with code = `PUSH1 0x42 PUSH1 0x00 SSTORE STOP`.

Execution:
1. EOA E calls X. New frame: address=X, caller=E, code=X's
   code.
2. X executes DELEGATECALL(A, ...). Code-load on A: 7702
   designator parsed, B's code returned.
3. New sub-frame: address=X (preserved), caller=E
   (preserved per DELEGATECALL), code=B's code.
4. B's code runs: `SSTORE(0, 0x42)` writes to **X's
   storage** (not A's, not B's).
5. STOP returns from sub-frame.

Post-state:
- X's storage[0] = 0x42.
- A's storage unchanged.
- B's storage unchanged.

All six clients produce this exact post-state.

## Empirical tests

### T1 — Mainline DELEGATECALL → 7702

- **T1.1 (canonical SSTORE through DELEGATECALL+7702).** As
  in the example above. Verifies storage write goes to X.
  Probe each client for: (a) X.storage[0] = 0x42, (b)
  A.storage unchanged, (c) B.storage unchanged. All six
  should agree.
- **T1.2 (ADDRESS opcode).** B's code = `ADDRESS PUSH1 0x00
  SSTORE STOP`. Expected: X.storage[0] = X's address
  (left-padded). Verifies H3.
- **T1.3 (CALLER opcode).** B's code = `CALLER PUSH1 0x00
  SSTORE STOP`. Expected: X.storage[0] = E (the EOA that
  called X). Verifies H4.
- **T1.4 (CALLVALUE opcode).** EOA E sends 1 wei to X with
  payload that triggers DELEGATECALL(A, ...). B's code reads
  CALLVALUE. Expected: CALLVALUE = 1 wei (preserved through
  DELEGATECALL+7702). Verifies H5.

### T2 — Adversarial probes

- **T2.1 (priority — DELEGATECALL chain X→A(→B)→C(→D)).**
  B's code does `DELEGATECALL(C, ...)` where C is also
  7702-delegated to D. Expected: B's frame uses X's
  storage; B's DELEGATECALL further preserves X's storage
  (DELEGATECALL chain). Inside D's code: ADDRESS=X,
  storage writes go to X. Verifies recursive composition.
- **T2.2 (priority — DELEGATECALL into 7702-delegated EOA
  pointing to another 7702-EOA).** A's designator points
  to A2 (also 7702). Per EIP-7702 spec: only ONE level of
  designator follow. A2's "code" is treated as raw
  bytecode = `0xef0100 || A3`. EVM sees `0xef` as INVALID
  opcode → halt. Verifies single-hop resolution. Cross-cuts
  item #82 / item #92 T2.6.
- **T2.3 (DELEGATECALL into 7702-delegated EOA with zero
  target).** A's designator is `0xef0100 ||
  0x0000000000000000000000000000000000000000` (cleared
  delegation). Per spec, the EOA is treated as having no
  code. DELEGATECALL to A with empty code: returns
  success-empty (no execution). All six.
- **T2.4 (priority — DELEGATECALL into 7702-EOA pointing to
  precompile).** A's designator points to address 0x4
  (IDENTITY precompile). Per EIP-7702 spec, delegation can
  target any address, including precompiles.
  DELEGATECALL(A) with input → resolves to precompile
  0x4 → IDENTITY echoes input. Precompiles don't use
  storage, so this is a no-op for storage. Verifies the
  resolution works for precompile targets.
- **T2.5 (DELEGATECALL into 7702-EOA pointing to
  non-existent address).** A's designator points to
  `0xCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC` which has
  no code. Resolution returns empty bytecode. DELEGATECALL
  with empty code: returns success-empty.

### T3 — Composition with other opcodes (cross-cuts)

- **T3.1 (DELEGATECALL+7702+TSTORE under STATICCALL).**
  Cross-cut with item #92. STATICCALL → DELEGATECALL →
  7702 → TSTORE. The static flag propagates through
  DELEGATECALL (per item #92 H4), and through 7702
  resolution. TSTORE in B's code reverts.
- **T3.2 (DELEGATECALL+7702+SSTORE).** B's code does
  SSTORE. Storage writes go to X. Verifies the write target
  is X (not A, not B).
- **T3.3 (DELEGATECALL+7702+SELFDESTRUCT).** B's code does
  `SELFDESTRUCT(beneficiary)`. The "self" being destroyed
  is X (the storage-context address), not A or B.
  Cross-cuts item #88 / item #95.
- **T3.4 (DELEGATECALL+7702+LOG0).** B's code emits LOG0.
  The log's `address` field is X (the executing address).
  Verifies item #83 (S8.8 LOG.address under 7702) holds
  through DELEGATECALL chain.

### N1 — Negative controls

- **N1.1 (regular CALL into 7702-EOA).** Standard 7702
  call, not DELEGATECALL. New frame: address=A (the EOA),
  caller=X. Storage writes go to A. Verifies H1 alone
  (resolve to B's code) without the storage-preservation
  aspect of DELEGATECALL.
- **N1.2 (DELEGATECALL into non-delegated contract).**
  Plain DELEGATECALL. No 7702. Verifies the H7 path
  doesn't apply when target has no designator.
- **N1.3 (DELEGATECALL with target having empty code).**
  Target has no code (and no designator). DELEGATECALL
  returns success-empty. Baseline.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly
compose DELEGATECALL with EIP-7702 delegation:

- The 7702 designator on the target is resolved at
  code-load time (returning B's code, not A's marker).
- The new frame preserves the caller's storage context:
  storage operations target X (the DELEGATECALL caller),
  not A (the delegated EOA) or B (the resolved code source).
- ADDRESS, CALLER, CALLVALUE, and storage all behave per
  spec.
- Static flag inheritance propagates through both
  DELEGATECALL semantics and the 7702 resolution.

The audit's value is in confirming the **composition** of
two cross-cutting features (DELEGATECALL frame semantics +
EIP-7702 designator resolution) preserves the spec
invariants across all six implementations. The structural
property "code resolution is independent of frame
construction" makes the bug class structurally hard to
introduce — the resolution returns just the bytecode bytes,
and the frame construction sets the address fields
independently.

Three structural patterns yield the same observable
behavior:
1. `target_address` field preserved from parent input
   (revm).
2. `address` field set explicitly to the DELEGATECALL
   caller (geth, erigon: via `NewContract(originCaller,
   caller, ...)`; ethrex: `to: vm.current_call_frame.to`).
3. `recipientAddress` / `ExecutingAccount` carried in
   frame state (besu, nethermind).

The recheck against current checkouts confirms the prior
conclusion: revm's function signature renamed to `<IT: ITy,
...>` (was `<WIRE: InterpreterTypes, ...>`) but the
frame-input construction is unchanged. No code changes
warranted. Priority fuzz targets T1.1, T2.1, T2.2, T2.4
close the verification loop on the composition surface.

Recommendations for follow-up (out of scope):

1. **EIP-7702 spec composition note**: explicitly document
   that DELEGATECALL preserves the caller's storage
   context, and 7702 resolution affects only the bytecode
   source, not the frame's address fields. Currently
   implied but not stated explicitly.
2. **EF state-test coverage**: explicit DELEGATECALL+7702
   vectors with storage writes are sparse. Adding T1.1 /
   T1.2 / T2.1 to the suite would lock in the composition
   semantics.
3. **Multi-level chain probe**: T2.1 (X→A(→B)→C(→D)) is a
   non-trivial composition that's worth a dedicated test
   fixture covering 2+ levels of DELEGATECALL+7702.

## Empirical anchor

`probe/check_delegatecall_7702.go` exercises the
DELEGATECALL+7702 composition end-to-end through geth's
`runtime.Execute`. Each test pre-deploys:

  * **X** at `0x...5555`: contract whose runtime is
    `DELEGATECALL(A, 0, 0, 0, 0)` followed by STOP.
  * **A** at `0x...7777`: EOA with code = 23-byte 7702
    designator pointing at the test's chosen code-source.
  * **B** at `0x...8888`: contract with the runtime under
    test (varies per scenario).

The scaffold (the `runtime.Execute` "contract" address)
CALLs X. Inside X: DELEGATECALL(A) → 7702 resolver returns
B's code → B's code runs in **X's context**.

  * **T1.1 (priority)**: B's runtime = `PUSH1 0x42 PUSH1 0
    SSTORE STOP`. Empirical: `X.storage[0] = 0x42`,
    `A.storage[0] = 0`, `B.storage[0] = 0`. The SSTORE
    landed at X's storage despite the bytecode coming from
    B and the call hopping through A.
  * **T1.2**: B's runtime = `ADDRESS PUSH1 0 SSTORE STOP`.
    Empirical: `X.storage[0] = X` (left-padded into the
    32-byte slot). Cross-checks confirm `ADDRESS != A` and
    `ADDRESS != B`. The audit's H3 invariant holds — ADDRESS
    in the DELEGATECALL+7702 sub-frame returns the
    DELEGATECALL caller, not the delegated EOA or the
    bytecode source.
  * **T1.3 (priority)**: B's runtime emits `LOG0`.
    Empirical: 1 log; `log.address = X` (not A, not B).
    Confirms item #83's identity-preservation property
    holds through the additional DELEGATECALL layer.
  * **T2.2 (priority — one-hop rule)**: A delegates to A2
    (which is itself 7702-delegated to B). The 7702
    resolver follows ONE hop: A → A2's "code", which is the
    23-byte designator marker. The marker dispatches as raw
    bytecode → byte 0 = `0xef` → INVALID per EIP-3541 →
    halt. Empirical: outer DELEGATECALL status = 0 (the
    inner frame halted INVALID; X's storage[0] = 0).
    Confirms the single-hop rule from item #82.
  * **T2.4 (priority — precompile target)**: A delegates to
    precompile `0x04` (IDENTITY). Empirical: outer
    DELEGATECALL status = 1; the call succeeds (IDENTITY's
    no-op semantic means no observable state change, but
    the success bit confirms the resolver routed to the
    precompile correctly).
  * **N1.2 control**: standard DELEGATECALL into B (no
    7702). Empirical: `X.storage[0] = 0x99`,
    `B.storage[0] = 0`. Baseline confirming the H7 path
    (designator resolution) is not invoked when there's no
    7702 designator on the call target — and DELEGATECALL's
    standard semantics still preserve X's storage.
  * **Sanity**: A's pre-state code is 23 bytes, beginning
    with `0xef0100`.

21 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the
live EVM dispatch loop through `runtime.Execute`,
exercising both `evm.resolveCode(addr)` (for the 7702
designator follow at code-load time) and `NewContract(originCaller,
caller, ...)` (for the DELEGATECALL frame construction with
caller=X). The T1.1 priority case is the load-bearing
demonstration of the "resolve at code-load + preserve at
frame-create" structural decomposition: the SSTORE
correctly lands at X's storage while the bytecode came from
B via A's designator.

The remaining five clients implement the same composition
via different patterns (besu's `DelegateCallOperation.address(frame)
= getRecipientAddress`, erigon's `evm.call(DELEGATECALL, ...)`
with caller-as-callerAddress, revm's `target_address:
input.target_address()` preservation, ethrex's `to:
vm.current_call_frame.to`, nethermind's `VmState.Env.ExecutingAccount`
inheritance); each is documented in the Findings section.
The geth-only run validates the canonical composition
behaviors (T1.1, T1.2, T1.3, T2.2, T2.4); cross-client
equivalence follows from source-only audit.
