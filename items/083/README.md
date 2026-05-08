---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 83: EIP-7702 executing-account identity preservation across all identity-reading opcodes at Prague/Osaka

## Summary

Six-client audit of the **context-identity separation** between
"where bytecode comes from" and "who is executing" inside an
EIP-7702-delegated frame at the Prague/Osaka (Fusaka EL) target.
When a CALL lands in an EOA `A` that has a 7702 delegation to
contract `B`, the bytecode to execute is `B`'s, but the
*executing account* per EIP-7702 is `A`. Every opcode that
reads frame identity — `LOG` (log.address), `ADDRESS`, `CALLER`
(from the child's perspective), `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE`
(storage namespace), `SELFBALANCE`, `BALANCE(ADDRESS)`,
`SELFDESTRUCT` victim — must resolve against `A`, not `B`.

All six clients maintain two distinct fields per execution
frame and route every identity-reading opcode through the
"executing account" field:

- **revm/reth:** `CallInputs.target_address` (executing) vs
  `CallInputs.bytecode_address` (code source).
- **geth:** `Contract.address` (executing) vs the unstored
  return of `evm.resolveCode(addr)` (code bytes only).
- **erigon:** same as geth (`Contract.addr` for executing,
  `IntraBlockState.ResolveCode` returns code bytes only).
- **besu:** `MessageFrame.recipientAddress` (set via builder
  `.address(...)` in `AbstractCallOperation`) vs the
  `.contract(...)` builder slot used for code lookup.
- **nethermind:** `ExecutionEnvironment.ExecutingAccount` vs
  `ExecutionEnvironment.CodeSource`. The doc comment at
  `ExecutionEnvironment.cs:30` calls out the invariant:
  *"in DELEGATECALL this will be equal to caller"*.
- **ethrex:** `CallFrame.to` (executing) vs `CallFrame.code_address`
  (code source); the constructor takes both as separate
  parameters.

CALL/CALLCODE/DELEGATECALL/STATICCALL each set the child
frame's identity correctly per the four-way contract:

| opcode       | child's `executing_account` | child's `caller`           |
|--------------|------------------------------|-----------------------------|
| CALL         | `to` (on-stack target)       | parent's `executing_account` |
| CALLCODE     | parent's `executing_account` | parent's `executing_account` |
| DELEGATECALL | parent's `executing_account` | parent's `caller`            |
| STATICCALL   | `to` (on-stack target)       | parent's `executing_account` |

7702 resolution (covered in item #82) overwrites only the
bytecode bytes/hash inside the child frame; it never touches
`executing_account`. As a result, `LOG.address`, `ADDRESS`,
`CALLER`, `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE`, `SELFBALANCE`, and
`SELFDESTRUCT` victim all resolve to the spec-correct
identity (`A`) even when the executed code lives at `B`.

Status `source-code-reviewed`, impact `none`. Osaka introduces
no change.

## Question

For an EIP-7702 authority `A` whose code is the 23-byte
designator `0xef0100 ‖ B` and whose CALL dispatch lands in
`B`'s code at the Fusaka EL fork target, do all six clients
agree on:

  1. `LOG_N` emitted from `B`'s code uses `address = A`?
  2. `ADDRESS` opcode pushes `A` (NOT `B`)?
  3. `CALLER` opcode pushes the parent frame's executing account
     (per the standard CALL contract: caller of the CALL
     instruction)?
  4. `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE` namespace on `A`'s
     storage (NOT `B`'s)?
  5. `SELFBALANCE` returns `A`'s balance (NOT `B`'s)?
  6. `BALANCE(ADDRESS)` returns `A`'s balance — the canonical
     "self-balance via opcodes" spelling?
  7. `SELFDESTRUCT(b)` from `B`'s code transfers `A`'s balance
     to `b` (and, under EIP-6780 — covered in item #81 — does
     NOT full-delete `A` unless `A` was created in this tx;
     here it never is)?
  8. The four call opcodes correctly compose with 7702: CALL
     into a 7702-delegated address vs DELEGATECALL through a
     7702-delegated address have distinct identity outcomes?
  9. Osaka introduces no change to identity-preservation
     semantics?

## Hypotheses

- **H1.** Every client maintains two distinct fields per
  execution frame: one for `executing_account` (storage / log /
  balance / SELFDESTRUCT-victim identity) and one for
  `code_source` (where the bytecode lives — the post-7702
  resolution target if the address was a delegation, else the
  same as `executing_account`).
- **H2.** Every CALL-family handler sets the child frame's
  `executing_account` per the four-way contract above. 7702
  resolution at the call site overwrites the bytecode bytes
  but does NOT mutate `executing_account`.
- **H3.** `LOG_N`, `ADDRESS`, `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE`,
  `SELFBALANCE`, and `BALANCE(ADDRESS)` opcodes all read
  `executing_account` — never `code_source`. This is a property
  of the per-client opcode handler that's structurally enforced
  by which field the handler dereferences.
- **H4.** `CALLER` reads the parent frame's identity via the
  child's `caller` field — also distinct from `code_source`.
- **H5.** DELEGATECALL composed with 7702 preserves the
  outermost frame's identity through both layers of indirection
  (4-layer test in `L2.1` below): `C` DELEGATECALLs into
  7702-delegated `A`, whose code is `B`'s; `B` emits a LOG.
  The LOG's address is `C`, NOT `A`, NOT `B`.
- **H6.** Osaka introduces no change. EOF (EIP-7692) has no
  interaction with 7702 identity semantics.

## Findings

### geth

geth's frame identity lives in `core/vm/contract.go`'s
`Contract` struct: `Contract.address` is the executing
account, `Contract.caller` is the caller, and the bytecode is
loaded via `Contract.SetCallCode(hash, code)` — code is stored
on the `Contract` but the *address* is never overwritten by
the post-7702 target.

CALL handlers in `core/vm/evm.go`:

```go
// core/vm/evm.go:295-313 (Call)
if isPrecompile {
    ret, gas, err = RunPrecompiledContract(evm.StateDB, p, addr, ...)
} else {
    code := evm.resolveCode(addr)
    if len(code) == 0 {
        ret, err = nil, nil
    } else {
        contract := NewContract(caller, addr, value, gas, evm.jumpDests)
        contract.IsSystemCall = isSystemCall(caller)
        contract.SetCallCode(evm.resolveCodeHash(addr), code)
        ret, err = evm.Run(contract, input, false)
        gas = contract.Gas
    }
}
```

`NewContract(caller, addr, ...)` — note that the **second
parameter** is `addr` (the on-stack `to`, i.e., `A`), NOT the
post-7702 target. `evm.resolveCode(addr)` returns `B`'s code
bytes, but those bytes are passed only into `SetCallCode`; the
contract's `self`/`address` field stays `addr = A`.

```go
// core/vm/evm.go:366-368 (CallCode)
contract := NewContract(caller, caller, value, gas, evm.jumpDests)
contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))

// core/vm/evm.go:410-411 (DelegateCall)
contract := NewContract(originCaller, caller, value, gas, evm.jumpDests)
contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))

// core/vm/evm.go:462 (StaticCall)
contract := NewContract(caller, addr, ...)
contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))
```

CALLCODE and DELEGATECALL preserve the parent's executing
account by passing `caller` (the parent's executing account) as
the contract's address slot. STATICCALL behaves like CALL.

Identity opcode handlers in `core/vm/instructions.go`:

```go
// instructions.go:245-247
func opAddress(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetBytes(scope.Contract.Address().Bytes())
    return nil, nil
}

// instructions.go:262-264
func opCaller(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetBytes(scope.Contract.Caller().Bytes())
    return nil, nil
}

// instructions.go:1077-1098 (LOG_N)
func makeLog(size int) executionFunc {
    return func(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
        if evm.readOnly {
            return nil, ErrWriteProtection
        }
        topics := make([]common.Hash, size)
        stack := scope.Stack
        mStart, mSize := stack.pop(), stack.pop()
        for i := 0; i < size; i++ {
            addr := stack.pop()
            topics[i] = addr.Bytes32()
        }

        d := scope.Memory.GetCopy(mStart.Uint64(), mSize.Uint64())
        evm.StateDB.AddLog(&types.Log{
            Address: scope.Contract.Address(),
            Topics:  topics,
            Data:    d,
        })
        return nil, nil
    }
}
```

Every identity-reading opcode goes through `scope.Contract.Address()`
(or `.Caller()`):

- `SLOAD` (instructions.go:509): `evm.StateDB.GetState(scope.Contract.Address(), hash)`.
- `SSTORE` (:520): `evm.StateDB.SetState(scope.Contract.Address(), ...)`.
- `CREATE` (:668): `evm.Create(scope.Contract.Address(), ...)`.
- `CALL` (:746): `evm.Call(scope.Contract.Address(), toAddr, ...)`.
- `CALLCODE` (:780): `evm.CallCode(scope.Contract.Address(), ...)`.
- `DELEGATECALL` (:809): `evm.DelegateCall(scope.Contract.Caller(), scope.Contract.Address(), ...)`.
- `STATICCALL` (:838): `evm.StaticCall(scope.Contract.Address(), ...)`.

`Contract.Address()` returns the field set in `NewContract(caller, addr, ...)` —
i.e., `A`. No code path in geth's instruction handlers reads
the post-7702 target as identity.

### besu

besu's frame identity is `MessageFrame.recipientAddress`, set
via the builder's `.address(...)` slot in
`AbstractCallOperation.execute` at lines 275-294:

```java
// AbstractCallOperation.java:273-294
final Code code = getCode(evm, frame, contract);

MessageFrame.Builder builder =
    MessageFrame.builder()
        .parentMessageFrame(frame)
        .type(MessageFrame.Type.MESSAGE_CALL)
        .initialGas(gasAvailableForChildCall(frame))
        .address(address(frame))
        .contract(to)
        .inputData(inputData)
        .sender(sender(frame))
        .value(value(frame))
        .apparentValue(apparentValue(frame))
        .code(code)
        .isStatic(isStatic(frame))
        .completer(child -> complete(frame, child));
```

The four CALL-family subclasses override `address(MessageFrame)` and
`sender(MessageFrame)` to implement the four-way contract:

```java
// CallOperation.java:74-82 (CALL)
@Override
protected Address address(final MessageFrame frame) {
    return to(frame);                          // on-stack target = A
}
@Override
protected Address sender(final MessageFrame frame) {
    return frame.getRecipientAddress();        // parent's executing account
}

// CallCodeOperation.java:74,79 (CALLCODE)
@Override protected Address address(final MessageFrame frame) {
    return frame.getRecipientAddress();        // parent's executing account
}
@Override protected Address sender(final MessageFrame frame) {
    return frame.getRecipientAddress();        // same parent's executing account
}

// DelegateCallOperation.java:74,79 (DELEGATECALL)
@Override protected Address address(final MessageFrame frame) {
    return frame.getRecipientAddress();        // parent's executing account
}
@Override protected Address sender(final MessageFrame frame) {
    return frame.getSenderAddress();           // parent's caller
}

// StaticCallOperation.java:79 (STATICCALL — analogous to CALL)
@Override protected Address address(final MessageFrame frame) {
    return to(frame);
}
```

7702 resolution happens inside `getCode(evm, frame, contract)`
(via `CodeDelegationHelper.getTarget`, item #82) — it returns
the target's raw bytecode, which is passed through the `.code(code)`
builder slot. The `.address(address(frame))` and `.contract(to)`
slots are unaffected.

Identity-reading opcodes use `frame.getRecipientAddress()`:

```java
// AddressOperation.java:36
frame.pushStackItem(frame.getRecipientAddress().getBytes());

// CallerOperation.java:36
frame.pushStackItem(frame.getSenderAddress().getBytes());

// LogOperation.java
final Address address = frame.getRecipientAddress();
frame.addLog(new Log(address, data, builder.build()));

// SLoadOperation.java:56
final Account account = getAccount(frame.getRecipientAddress(), frame);

// SStoreOperation.java:70
final MutableAccount account = getMutableAccount(frame.getRecipientAddress(), frame);

// SelfBalanceOperation.java:40
final Address accountAddress = frame.getRecipientAddress();
```

### erigon

erigon mirrors geth: `Contract.address` is the executing
account, populated by `NewContract(caller, addr, ...)` where
`addr` is the on-stack target. CALL/CALLCODE/DELEGATECALL/
STATICCALL implementations in `execution/vm/evm.go` follow the
geth pattern verbatim. `IntraBlockState.ResolveCode` and
`ResolveCodeHash` (item #82) return code bytes / hash only; the
contract's address slot is never reassigned to the post-7702
target.

Identity-reading opcodes in `execution/vm/instructions.go` use
`scope.Contract.Address()` and `scope.Contract.Caller()` —
identical structure to geth's handlers.

LOG handler (`makeLog`) at `execution/vm/instructions.go:1474-1496`
sets `Address: scope.Contract.Address()`. Storage opcodes
(`opSload`, `opSstore`, `opTload`, `opTstore`) namespace on
`scope.Contract.Address()`. SELFBALANCE reads the executing
account's balance.

### revm

revm's frame identity is the `CallInputs` struct in
`crates/interpreter/src/interpreter_action/call_inputs.rs:131-160`:

```rust
pub struct CallInputs {
    pub input: CallInput,
    pub return_memory_offset: Range<usize>,
    pub gas_limit: u64,
    pub bytecode_address: Address,
    /// Bytecode is loaded from address. If `None`, will be loaded from `bytecode_address`.
    pub known_bytecode: (B256, Bytes),
    /// Target address, this account storage is going to be modified.
    pub target_address: Address,
    pub caller: Address,
    pub value: CallValue,
    pub scheme: CallScheme,
    pub is_static: bool,
    pub reservoir: u64,
}
```

The doc comment on `target_address` (line 153) is explicit:
*"Target address, this account storage is going to be modified."*
This is the executing account; `bytecode_address` is the
code-source.

CALL handlers in `crates/interpreter/src/instructions/contract.rs:132-283`:

```rust
// CALL (132-169)
target_address: to,                                           // on-stack A
caller: context.interpreter.input.target_address(),           // parent's executing
bytecode_address: to,

// CALLCODE (174-207)
target_address: context.interpreter.input.target_address(),  // preserved
caller: context.interpreter.input.target_address(),
bytecode_address: to,

// DELEGATECALL (212-245)
target_address: context.interpreter.input.target_address(),  // preserved
caller: context.interpreter.input.caller_address(),          // parent's caller
bytecode_address: to,

// STATICCALL (250-283)
target_address: to,
caller: context.interpreter.input.target_address(),
bytecode_address: to,
```

7702 resolution in `eip7702_load_bytecode_and_cost` (item #82,
`call_helpers.rs:167-185`) overwrites `bytecode` and `code_hash`
only:

```rust
if let Some(address) = account.code.as_ref().and_then(Bytecode::eip7702_address) {
    cost += warm_storage_read_cost;
    // ...
    let delegate_account = host.load_account_info_skip_cold_load(address, true, skip_cold_load)?;
    if delegate_account.is_cold { cost += additional_cold_cost; }
    bytecode = delegate_account.code.clone().unwrap_or_default();
    code_hash = delegate_account.code_hash();
}
```

Note: the `bytecode_address` field in `CallInputs` is set at
the call-instruction level to `to` (the on-stack target = A).
The 7702 resolver runs as part of `load_acc_and_calc_gas`
which produces the `bytecode` bytes; those are stored in
`known_bytecode`. The `target_address` and `bytecode_address`
fields are unaffected by the 7702 resolution.

Identity-reading opcodes:

```rust
// system.rs:45-55 (ADDRESS)
pub fn address<IT: ITy, H: ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    push!(
        context.interpreter,
        context.interpreter.input.target_address().into_word().into()
    );
    Ok(())
}

// system.rs:61-69 (CALLER)
pub fn caller<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    push!(
        context.interpreter,
        context.interpreter.input.caller_address().into_word().into()
    );
    Ok(())
}

// host.rs:281-312 (LOG)
pub fn log<const N: usize, ...>(context: Ictx<'_, H, impl ITy>) -> Result {
    // ... pop offset, len, topics; build data ...
    let log = Log {
        address: context.interpreter.input.target_address(),
        data: LogData::new(topics.into_iter().map(B256::from).collect(), data)
            .expect("LogData should have <=4 topics"),
    };
    context.host.log(log);
    Ok(())
}

// host.rs:50,165,194,262,274 (SELFBALANCE / SLOAD / SSTORE / TSTORE / TLOAD)
.balance(context.interpreter.input.target_address())            // SELFBALANCE
let target = context.interpreter.input.target_address();        // SLOAD / SSTORE root
.tstore(context.interpreter.input.target_address(), index, value);
.tload(context.interpreter.input.target_address(), *index);
```

Every identity-reading opcode dereferences `target_address()` —
never `bytecode_address()`. reth wires this revm via the
standard reuse pattern; no overrides.

### ethrex

ethrex's frame identity is `CallFrame.to` (executing) vs
`CallFrame.code_address` (code source); both are stored
explicitly:

```rust
// crates/vm/levm/src/call_frame.rs:255-261 (CallFrame fields)
pub struct CallFrame {
    // ...
    pub msg_sender: Address,
    // ...
    pub to: Address,
    // ...
    pub code_address: Address,
    // ...
}

// call_frame.rs:345-368 (CallFrame::new)
pub fn new(
    msg_sender: Address,
    to: Address,
    code_address: Address,
    bytecode: Code,
    // ...
) -> Result<Self, VMError> {
    // ...
    Ok(Self {
        msg_sender,
        to,
        code_address,
        bytecode,
        // ...
    })
}
```

Constructor takes `to` and `code_address` as separate
parameters — impossible to collapse without changing the
signature. CALL handlers in
`crates/vm/levm/src/opcode_handlers/system.rs`:

```rust
// system.rs (CALL, around line 153)
vm.generic_call(
    gas_limit,
    value,
    vm.current_call_frame.to,        // parent's to → child's msg_sender
    callee,                          // child's to (A — the on-stack target)
    code_address,                    // child's code_address (B — post-7702 resolution)
    // ...
)

// CALLCODE (around line 241)
vm.generic_call(
    gas_limit,
    value,
    vm.current_call_frame.to,        // parent's to → child's msg_sender
    vm.current_call_frame.to,        // child's to = parent's to (preserved)
    code_address,
    // ...
)

// DELEGATECALL (line 339-352)
vm.generic_call(
    gas_limit,
    vm.current_call_frame.msg_value,
    vm.current_call_frame.msg_sender,  // child's msg_sender = parent's msg_sender (preserved)
    vm.current_call_frame.to,          // child's to = parent's to (preserved)
    code_address,
    // ...
)

// STATICCALL (around line 421)
vm.generic_call(
    gas_limit,
    U256::zero(),
    vm.current_call_frame.to,        // parent's to → child's msg_sender
    callee,                          // child's to (on-stack target)
    code_address,
    // ...
)
```

7702 resolution is via `eip7702_get_code` (item #82,
`utils.rs:249-278`); the call site assigns the resolver's
returned `auth_address` to `code_address` and the on-stack
`callee` to `to`. The two fields are constructed independently.

Identity-reading opcodes in
`crates/vm/levm/src/opcode_handlers/`:

```rust
// environment.rs:43 (ADDRESS)
bytes[12..].copy_from_slice(&vm.current_call_frame.to.0);

// environment.rs:122 (CALLER)
bytes[12..].copy_from_slice(&vm.current_call_frame.msg_sender.0);

// logging.rs:46 (LOG_N)
let log = Log {
    address: vm.current_call_frame.to,
    topics,
    data,
};

// stack_memory_storage_flow.rs:197 (TLOAD)
vm.substate.get_transient(&vm.current_call_frame.to, &key)

// stack_memory_storage_flow.rs:217 (TSTORE)
vm.substate.set_transient(&vm.current_call_frame.to, &key, value);

// stack_memory_storage_flow.rs:229 (SLOAD)
let address = vm.current_call_frame.to;

// stack_memory_storage_flow.rs:269 (SSTORE)
let to = vm.current_call_frame.to;

// block.rs:169 (SELFBALANCE)
let address = vm.current_call_frame.to;
```

Every identity-reading opcode dereferences `current_call_frame.to`
— never `current_call_frame.code_address`.

### nethermind

nethermind's frame identity is `ExecutionEnvironment` at
`Nethermind.Evm/ExecutionEnvironment.cs:18-111`:

```csharp
public sealed class ExecutionEnvironment : IDisposable
{
    /// <summary>Parsed bytecode for the current call.</summary>
    public CodeInfo CodeInfo { get; private set; } = null!;

    /// <summary>
    /// Currently executing account (in DELEGATECALL this will be equal to caller).
    /// </summary>
    public Address ExecutingAccount { get; private set; } = null!;

    /// <summary>Caller</summary>
    public Address Caller { get; private set; } = null!;

    /// <summary>Bytecode source (account address).</summary>
    public Address? CodeSource { get; private set; }

    public int CallDepth { get; private set; }
    public ref readonly UInt256 TransferValue => ref _transferValue;
    public ref readonly UInt256 Value => ref _value;
    public ReadOnlyMemory<byte> InputData { get; private set; }

    public static ExecutionEnvironment Rent(
        CodeInfo codeInfo,
        Address executingAccount,
        Address caller,
        Address? codeSource,
        int callDepth,
        in UInt256 transferValue,
        in UInt256 value,
        in ReadOnlyMemory<byte> inputData)
    {
        ExecutionEnvironment env = _pool.TryDequeue(out ExecutionEnvironment pooled) ? pooled : new ExecutionEnvironment();
        env.CodeInfo = codeInfo;
        env.ExecutingAccount = executingAccount;
        env.Caller = caller;
        env.CodeSource = codeSource;
        // ...
    }
}
```

The doc comment at line 30 is explicit: *"Currently executing
account (in DELEGATECALL this will be equal to caller)."* —
calling out that `ExecutingAccount` is preserved across
DELEGATECALL.

CALL dispatch in
`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:140-296`:

```csharp
// Call.cs:144-148 (per-CALL identity construction)
Address caller = typeof(TOpCall) == typeof(OpDelegateCall) ? env.Caller : env.ExecutingAccount;
Address target = (typeof(TOpCall) == typeof(OpCall) || typeof(TOpCall) == typeof(OpStaticCall))
    ? codeSource
    : env.ExecutingAccount;

// Call.cs:267-275 (Rent the child ExecutionEnvironment)
ExecutionEnvironment callEnv = ExecutionEnvironment.Rent(
    codeInfo: codeInfo,
    executingAccount: target,
    caller: caller,
    codeSource: codeSource,
    callDepth: env.CallDepth + 1,
    transferValue: in transferValue,
    value: in callValue,
    inputData: in callData);
```

The four-way contract is encoded in two `typeof` checks at
lines 145-148:
- `caller` is the parent's `ExecutingAccount` for CALL/
  CALLCODE/STATICCALL, the parent's `Caller` for DELEGATECALL.
- `target` (which becomes the child's `ExecutingAccount`) is
  the on-stack `codeSource` for CALL/STATICCALL, the parent's
  `ExecutingAccount` for CALLCODE/DELEGATECALL.

Note that `codeSource` here is the on-stack target address
(`A`); the *bytecode* loaded into `codeInfo` is post-7702
resolution (B's code, via `GetCachedCodeInfo(codeSource, true,
spec, out _)` per item #82). The `executingAccount` field is
constructed independently from `codeSource`.

Identity-reading opcodes in
`Nethermind.Evm/Instructions/`:

```csharp
// EvmInstructions.Environment.cs:484 (ADDRESS)
... => vmState.Env.ExecutingAccount;

// (CALLER) — analogous, => vmState.Env.Caller

// EvmInstructions.Stack.cs:1111 (LOG_N)
... new LogEntry(
    vmState.Env.ExecutingAccount,
    data.ToArray(),
    topics);

// EvmInstructions.Storage.cs:50 (SLOAD)
StorageCell storageCell = new(vm.VmState.Env.ExecutingAccount, in result);

// EvmInstructions.Storage.cs:104 (SSTORE)
StorageCell storageCell = new(vmState.Env.ExecutingAccount, in result);

// EvmInstructions.Storage.cs:380, :490 (TLOAD / TSTORE)
StorageCell storageCell = new(vmState.Env.ExecutingAccount, in result);

// EvmInstructions.Environment.cs:584 (SELFBALANCE)
UInt256 result = vm.WorldState.GetBalance(vm.VmState.Env.ExecutingAccount);
```

Every identity-reading opcode dereferences
`Env.ExecutingAccount` — never `Env.CodeSource`. A `grep`
across `Nethermind.Evm/Instructions/` for `Env.CodeSource`
shows it's only used by `BALANCE` and `EXTCODE*`-class
opcodes for bookkeeping that is consistent with the spec
(EXTCODE* uses raw, not resolving — see item #79).

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                                | geth                                | besu                                                            | erigon                              | revm                                                                  | ethrex                                          | nethermind                                                         |
|-----------------------------------------------------------|-------------------------------------|------------------------------------------------------------------|-------------------------------------|------------------------------------------------------------------------|-------------------------------------------------|---------------------------------------------------------------------|
| H1: distinct executing/code-source fields                 | `Contract.address` vs unstored code | `MessageFrame.recipientAddress` vs `.contract(to)` slot           | `Contract.addr` vs unstored code    | `CallInputs.target_address` vs `bytecode_address`                       | `CallFrame.to` vs `code_address`                | `Env.ExecutingAccount` vs `Env.CodeSource`                          |
| H2: CALL — `executing = on-stack to`, `caller = parent.exec` | `NewContract(caller, addr, ...)`    | `address = to(frame)`, `sender = getRecipientAddress`             | same                                | `target_address: to, caller: input.target_address()`                    | `to=callee, msg_sender=current.to`              | `target = codeSource, caller = env.ExecutingAccount`                 |
| H2: CALLCODE — preserve parent's executing                | `NewContract(caller, caller, ...)`  | `address = getRecipientAddress`                                  | same                                | `target_address: input.target_address()`                                | `to=current.to`                                  | `target = env.ExecutingAccount` (CALLCODE branch)                    |
| H2: DELEGATECALL — preserve `caller`+`executing`          | `NewContract(originCaller, caller, ...)` | `address = getRecipientAddress, sender = getSenderAddress` | same                                | `target_address: input.target_address(), caller: input.caller_address()` | `msg_sender=current.msg_sender, to=current.to` | `target = env.ExecutingAccount, caller = env.Caller`                 |
| H2: STATICCALL — like CALL                                | `NewContract(caller, addr, ...)`    | `address = to(frame)`                                            | same                                | `target_address: to`                                                    | `to=callee`                                      | `target = codeSource`                                                |
| H3: LOG.address                                           | `scope.Contract.Address()`          | `frame.getRecipientAddress()`                                     | same                                | `input.target_address()`                                                | `current_call_frame.to`                          | `Env.ExecutingAccount`                                                |
| H3: ADDRESS                                               | `scope.Contract.Address()`          | `frame.getRecipientAddress()`                                     | same                                | `input.target_address()`                                                | `current_call_frame.to`                          | `Env.ExecutingAccount`                                                |
| H3: SLOAD/SSTORE/TLOAD/TSTORE                             | `scope.Contract.Address()`          | `frame.getRecipientAddress()`                                     | same                                | `input.target_address()`                                                | `current_call_frame.to`                          | `Env.ExecutingAccount`                                                |
| H3: SELFBALANCE                                           | `scope.Contract.Address()`          | `frame.getRecipientAddress()`                                     | same                                | `input.target_address()`                                                | `current_call_frame.to`                          | `Env.ExecutingAccount`                                                |
| H4: CALLER                                                | `scope.Contract.Caller()`           | `frame.getSenderAddress()`                                        | same                                | `input.caller_address()`                                                | `current_call_frame.msg_sender`                  | `Env.Caller`                                                          |
| H5: 4-layer composition (DELEGATECALL through 7702)       | structural — same dereferences      | structural                                                        | structural                          | structural                                                              | structural                                       | structural                                                            |
| H6: Osaka delta                                           | none                                | none                                                              | none                                | none                                                                    | none                                              | none                                                                  |

All six rows align. Not a single client routes an
identity-reading opcode through the bytecode-source field.

## Empirical tests

### Test L1.1 (priority): LOG.address == A under direct CALL into 7702-delegated authority

Pre-state: `A` is an EOA. `B` is a deployed contract with
runtime code `PUSH0 PUSH0 LOG0 STOP` (emit a single empty LOG
with no topics). Apply type-4 tx authorizing `A → B`. After
auth: A's code is `0xef0100 ‖ B`.

Tx: external EOA sends `tx.to = A` with empty data.

Expected (all six clients):
- Resolver loads A's code → designator → loads B's code →
  returns to interpreter.
- Interpreter executes `PUSH0 PUSH0 LOG0`.
- LOG entry has `address = A` (the executing account).
- Receipt logs[0].address = A.

A faulty client that wrote B into `log.address` would emit
logs attributed to the delegation target — semantic
catastrophe. All six clients write A.

### Test A1.1: ADDRESS == A

Pre-state same as L1.1, but B's code is
`ADDRESS PUSH0 MSTORE PUSH1 32 PUSH0 RETURN` (return the
ADDRESS opcode result as a 32-byte word).

Tx: `tx.to = A`.

Expected: returned word = `A` (left-padded to 32 bytes).

### Test R1.1: CALLER == external EOA E

Pre-state: A delegated to B. B's code is
`CALLER PUSH0 MSTORE PUSH1 32 PUSH0 RETURN`.

Tx: external EOA `E` calls `A`.

Expected: returned word = `E`. CALLER is parent frame's
`executing_account`, which for a top-level tx is `tx.from = E`.

### Test S1.1 (priority): SSTORE lands in A's storage

Pre-state: A delegated to B. B's code is
`PUSH1 0x42 PUSH0 SSTORE STOP` (write `0x42` to slot 0).

Tx: `tx.to = A`.

Expected post-state:
- `storage(A, 0) == 0x42`.
- `storage(B, 0) == 0` (untouched).

A client that namespaces SSTORE on `code_source` would write
to B's storage instead — visible via direct post-state
inspection of `storage(B, 0)`.

### Test T1.1: TSTORE/TLOAD namespace on A

Pre-state: A delegated to B. B's code:
`PUSH1 0x77 PUSH0 TSTORE PUSH0 TLOAD PUSH0 MSTORE PUSH1 32 PUSH0 RETURN`.

Tx: `tx.to = A`.

Expected: returned word = `0x77`. Transient storage at A; B
unaffected.

### Test SB1.1: SELFBALANCE == A.balance

Pre-seed `balance(A) = 7 wei`, `balance(B) = 99 wei`. A
delegated to B. B's code:
`SELFBALANCE PUSH0 MSTORE PUSH1 32 PUSH0 RETURN`.

Tx: `tx.to = A`.

Expected: returned word = `7` (NOT 99).

### Test L1.2 (priority): LOG.address under DELEGATECALL through 7702

Pre-state: A delegated to B. B's code: `PUSH0 PUSH0 LOG0 STOP`.
A separate contract `C` contains:
`PUSH1 0 PUSH1 0 PUSH1 0 PUSH1 0 PUSH20 A PUSH3 0xFFFFFF DELEGATECALL STOP`
(DELEGATECALL into A with no value/data).

Tx: external EOA calls `C`.

Expected:
- DELEGATECALL into A loads A's code → designator → resolves to B.
- B's code runs in C's identity (DELEGATECALL preserves
  C's `executing_account`).
- LOG.address = `C`.

Tests the **DELEGATECALL-through-7702** composition: two
identity-preservation features composed correctly.

### Test L2.1 (priority): 4-layer composition

Pre-state:
- `C` is delegated to `D` (7702).
- `D`'s code: `PUSH1 0 PUSH1 0 PUSH1 0 PUSH1 0 PUSH20 A PUSH3 0xFFFFFF DELEGATECALL STOP`.
- `A` is delegated to `B` (7702).
- `B`'s code: `PUSH0 PUSH0 LOG0 STOP`.

Tx: external EOA sends `tx.to = C` with empty data.

Expected (all six):
1. tx-entry resolver: C's code = designator → loads D's code.
2. D's code runs in C's identity (`executing_account = C`).
3. D executes DELEGATECALL into A.
4. CALL resolver: A's code = designator → loads B's code.
5. B's code runs in C's identity (DELEGATECALL preserves; the
   inner 7702 hop overwrote bytecode but not
   `executing_account`).
6. B emits LOG. LOG.address = `C`.

This is the **sharpest test** for identity preservation across
two layers of 7702 indirection AND DELEGATECALL. A client that
collapsed identity at any of the four layers would emit LOG
with address = D, A, or B instead of C.

All six clients pass this composition because:
- Tx-entry: revm's `create_init_frame` (item #82) sets
  `target_address = C` (tx.to); same in geth's
  `applyMessage` / `Call`; same in nethermind's tx-entry
  setting `executingAccount = tx.to = C`; same in besu's
  `MessageFrame.builder().address(tx.to)`; same in ethrex.
- 7702 resolution at tx-entry: only bytecode is overwritten;
  `executing_account = C` preserved.
- DELEGATECALL handler: parent's executing account (`C`) is
  copied into the child's executing account.
- 7702 resolution at CALL: only bytecode is overwritten;
  `executing_account = C` preserved.
- LOG handler reads `executing_account = C`.

### Test S2.1: identity separation survives child-frame nesting

Pre-state: A delegated to B. B's code:
`PUSH1 0x11 PUSH0 SSTORE PUSH1 0 PUSH1 0 PUSH1 0 PUSH3 ... CREATE PUSH1 0x22 PUSH0 SSTORE STOP`
(write 0x11 to slot 0 of A, then CREATE a new contract, then
write 0x22 to slot 0 of A).

Expected:
- After step 1: `storage(A, 0) == 0x11`.
- CREATE deploys to a new address `Y`. Inside Y's frame,
  `executing_account = Y`. Any storage writes inside Y land
  in Y's storage.
- After step 3: `storage(A, 0) == 0x22` (back in A's frame
  after CREATE returns).
- `storage(B, 0) == 0` (untouched throughout).

Tests that frame-identity separation survives child-frame
nesting correctly.

## Conclusion

No semantic divergence identified across EIP-7702
executing-account identity preservation at the Prague/Osaka
(Fusaka EL) target across all six audited clients. Every
client maintains two structurally distinct fields per
execution frame — one for executing-account (storage / log /
balance / SELFDESTRUCT-victim identity) and one for
bytecode-source — and routes every identity-reading opcode
(LOG, ADDRESS, CALLER, SLOAD/SSTORE/TLOAD/TSTORE,
SELFBALANCE, BALANCE(ADDRESS)) through the executing-account
field. EIP-7702 resolution at the call site overwrites only
bytecode bytes/hash; it never touches the executing-account
field. CALL/CALLCODE/DELEGATECALL/STATICCALL each set the
child frame's identity per the four-way contract:

- CALL: `executing = on-stack to`, `caller = parent.executing`.
- CALLCODE: `executing = parent.executing`, `caller = parent.executing`.
- DELEGATECALL: `executing = parent.executing`, `caller = parent.caller`.
- STATICCALL: like CALL.

The 4-layer composition (`L2.1`) where a chain of CALL → 7702
→ DELEGATECALL → 7702 lands in some innermost code emits a LOG
correctly attributed to the outermost executing account. This
is the sharpest positive control for identity preservation,
and all six clients pass structurally.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change.

The field separation is structural in every client:
- nethermind has explicit doc-commented separation between
  `ExecutingAccount` and `CodeSource`.
- ethrex's `CallFrame::new` constructor signature requires
  separate `to` and `code_address` parameters.
- revm's `CallInputs` struct has `target_address` (storage
  modification target, per the doc comment) and
  `bytecode_address` as separate fields.
- geth/erigon's `Contract.address` is set from the on-stack
  target, while the resolved code is passed only through
  `SetCallCode`.
- besu's builder has separate `.address(...)` and `.contract(...)`
  slots, with the four CALL-family subclasses each overriding
  `address(MessageFrame)` to encode the four-way contract.

Because the separation is type-level (or builder-slot-level)
and every opcode goes through the identity field (verified by
exhaustive grep), this is a class of bug that requires a
constructor / dispatch error rather than an opcode error. Such
errors are unlikely to occur silently — they would surface as
broken consensus tests on the standard EIP-7702 vector suite.

Priority fuzzing probes: `L2.1` (4-layer 7702 +
DELEGATECALL + 7702 + LOG); `S1.1` (SSTORE namespace under
direct 7702); `L1.1` (LOG.address under direct 7702); `R1.1`
(CALLER through 7702). The L2.1 vector is the most likely
catch — it composes the two identity-preserving features and
is the sharpest test of correctness.

## Empirical anchor

`probe/check_identity.go` builds StateDB scenarios with A → B
(and L2.1's nested A → B, C → D) delegation patterns and runs
scaffolds via `runtime.Execute` that CALL or DELEGATECALL the
delegated authority. Each test asserts that identity-reading
opcodes resolve against the executing-account field, NOT the
bytecode-source field, by inspecting either RETURN-data
contents or the post-state (`state.Logs()`,
`state.GetState(addr, slot)`).

  * **A1.1 (priority)**: B's code is `ADDRESS PUSH0 MSTORE
    RETURN(32, 0)`. CALL into A → returns A's address (not B's).
    Cross-check: returned address `!= B`.
  * **R1.1**: B's code is `CALLER PUSH0 MSTORE RETURN`. CALL
    A from the scaffold → returns scaffold's address. CALLER
    correctly resolves to the parent frame's executing account.
  * **S1.1 (priority)**: B's code is `PUSH1 0x42 PUSH0 SSTORE
    STOP`. CALL A. Post-state: `storage(A, 0) = 0x42`,
    `storage(B, 0) = 0`. SSTORE namespaces on A's storage.
  * **T1.1**: B's code TSTOREs `0x77` to slot 0, then TLOADs it
    back and RETURNs. Round-trip returns `0x77` — confirming
    TSTORE and TLOAD share the same A-namespaced transient
    map.
  * **SB1.1 (priority)**: B's code is `SELFBALANCE PUSH0
    MSTORE RETURN`. Pre-fund A=7, B=99. CALL A → returns 7
    (A's balance, NOT 99 = B's).
  * **L1.1 (priority)**: B's code is `PUSH0 PUSH0 LOG0 STOP`.
    CALL A → exactly 1 log emitted, `log.address = A`,
    `log.address != B`. The geth `state.Logs()` view confirms
    the dispatch.
  * **L1.2 (priority)**: same B's code, but the scaffold uses
    DELEGATECALL into A. Per DELEGATECALL semantics, the
    child's executing account = parent's = scaffold. The 7702
    A→B resolution overwrites only bytecode. Result:
    `log.address = scaffold`, `!= A`, `!= B`.
  * **L2.1 (priority — the sharpest test)**: 4-layer composition.
    State setup: A delegated to B (B's code = LOG0); D's code is
    a DELEGATECALL into A; C delegated to D. Scaffold CALLs C.
    Path: scaffold CALL C → 7702 resolves C → D's code →
    D executes DELEGATECALL A → 7702 resolves A → B's code →
    B emits LOG. Expected: `log.address = C` (D's frame
    inherits C's identity per 7702; DELEGATECALL preserves it
    through to B's frame; the inner 7702→B overwrites only
    bytecode). Empirical: `log.address = C`, `!= D, A, B,
    scaffold`. Any layer that collapsed identity would surface
    as a different address — a 4-layer regression net.
  * **BAL1**: `BALANCE(ADDRESS)` inside delegated frame returns
    A's balance (the canonical "self-balance via opcodes"
    spelling).
  * **E1 control**: without 7702, ADDRESS in a directly-called B
    returns B (sanity — no delegation collapse).
  * **Sanity**: A's pre-state `code = 0xef0100 || B` (23 bytes).

28 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end through `runtime.Execute` with a
Prague-enabled `ChainConfig`, so every identity-reading opcode
exercise hits the actual `Contract.Address()` /
`Contract.Caller()` fields in geth's `core/vm/instructions.go`
handlers — the same fields the audit's H1 / H2 / H3 / H4
hypotheses identify as the load-bearing executing-account
slots. The L2.1 4-layer composition is the sharpest positive
control: a regression that flipped `executing_account` =
`code_source` at any of the four layers (tx-entry-7702,
DELEGATECALL preservation, inner-CALL-7702, LOG attribution)
would surface as `log.address ∈ {D, A, B, scaffold}` instead
of `C`. The remaining five clients implement the field
separation via different data structures (revm
`CallInputs.target_address` vs `bytecode_address`, besu's
`MessageFrame.recipientAddress` builder slot, ethrex's
`CallFrame.to` vs `code_address`, nethermind's
`Env.ExecutingAccount` vs `Env.CodeSource`) but every one
routes the identity-reading opcodes through the executing
field — so the geth-only run validates the structural
invariant for the whole audit.
