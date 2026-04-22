# Item #83 — EIP-7702 executing-account identity preservation (S8.8)

**Status:** no-divergence-found-pending-fuzzing — audited 2026-04-22.

## Question

When a CALL lands in an EOA `A` that has a 7702 delegation designator pointing at contract `B`, the bytecode to execute is `B`'s, but the *executing account* per EIP-7702 is `A`. Every opcode whose semantics pin to the current frame's account identity — `LOG` (log.address), `ADDRESS`, `CALLER` (from the child's perspective), `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE` (storage namespace), `SELFBALANCE`, `BALANCE(ADDRESS)`, and `SELFDESTRUCT`'s beneficiary vs. victim — must all resolve against `A`, not against `B`.

A client that mistakenly used `B` for any of these would produce the wrong log.address, the wrong ADDRESS push, the wrong storage slot namespace, etc. — a deep semantic divergence invisible to simple delegation-chain tests.

This item audits the **context-identity separation** between *where code comes from* (B) and *who is executing* (A) across all six clients for every opcode that reads frame identity.

## Hypotheses

- H1: Every client maintains two distinct fields in the call-frame / execution-environment struct: one for "executing account" (A, storage/log identity) and one for "bytecode source" (B, where the 7702-resolved code lives).
- H2: Every CALL-family handler, when consuming a 7702 designator, sets executing-account = A (the on-stack target) and code-source = B (the delegation target), NOT the reverse, and NOT both to B.
- H3: LOG handlers emit with address = executing-account (A).
- H4: ADDRESS pushes executing-account (A); CALLER pushes the parent frame's executing-account (which, for a normal CALL, is the caller of A).
- H5: SLOAD/SSTORE/TLOAD/TSTORE namespace on executing-account (A); SELFBALANCE / BALANCE(ADDRESS) load A's balance.
- H6: Separation holds identically across CALL / CALLCODE / DELEGATECALL / STATICCALL. In particular, DELEGATECALL from A into B-via-7702 preserves A's parent-frame identity all the way through — DELEGATECALL's existing "preserve caller context" semantics compose with 7702's "run B's code under A's identity" correctly.

## Findings

All six clients separate code-source from executing-account and route every identity opcode through executing-account. No divergence identified by source audit.

### revm

- Frame-level separation lives in `CallInputs` (`crates/interpreter/src/interpreter_action/call_inputs.rs:71-106`):
  - `bytecode_address: Address` — where the code lives (post-7702 resolution: B).
  - `target_address: Address` — executing account (A).
  - `caller: Address` — the frame's caller.
- 7702 resolution at `crates/interpreter/src/instructions/call_helpers.rs:166-183` and at tx-entry `crates/handler/src/handler.rs:326-342` — single `if let`, no loop; overwrites *only* the code bytes/hash, never `target_address`.
- CALL dispatch (`crates/interpreter/src/instructions/contract.rs`):
  - CALL (155-167): `target_address: to` (on-stack A), `caller: interpreter.input.target_address()` (current frame's A) — child gets A as its executing account.
  - CALLCODE (199-211): `target_address: interpreter.input.target_address()` — preserved.
  - DELEGATECALL (242-255): `target_address: interpreter.input.target_address()`, `caller: interpreter.input.caller_address()` — both inherited from parent.
  - STATICCALL (286-296): `target_address: to`.
- Identity opcodes (`crates/interpreter/src/instructions/system.rs:39-64`, `host.rs:316-347`):
  - `ADDRESS` pushes `target_address()`.
  - `CALLER` pushes `caller_address()`.
  - `LOG` builds `Log { address: context.interpreter.input.target_address(), ... }`.
- Storage / balance: SLOAD, SSTORE, TLOAD, TSTORE, SELFBALANCE all key on `target_address()`.

### go-ethereum

- 7702 resolution at `core/vm/evm.go:562-574`:
  ```go
  func (evm *EVM) resolveCode(addr common.Address) []byte {
      code := evm.StateDB.GetCode(addr)
      if !evm.chainRules.IsPrague { return code }
      if target, ok := types.ParseDelegation(code); ok {
          // Note we only follow one level of delegation.
          return evm.StateDB.GetCode(target)
      }
      return code
  }
  ```
  This function returns bytecode only — the caller keeps passing the original `addr` (A) as the contract's address.
- CALL (`core/vm/evm.go:230-235`): `contract := NewContract(caller, addr, value, gas, ...)` — `contract.address = addr` = A. Code is `evm.resolveCode(addr)` = B's code, but `contract.self` is set from `addr` = A.
- CALLCODE (`evm.go:296`): `NewContract(caller, caller, ...)` — `contract.address = caller` (preserved).
- DELEGATECALL (`evm.go:340`): `NewContract(originCaller, caller, ...)` — preserves parent's addr + caller.
- STATICCALL (`evm.go:391`): addr = target.
- Contract identity (`core/vm/contract.go:152-154`): `func (c *Contract) Address() common.Address { return c.address }`.
- LOG (`core/vm/instructions.go:932-957`, `makeLog`): `Address: scope.Contract.Address()` = c.address = A.
- ADDRESS (`instructions.go:253-254`): `scope.Contract.Address()`.
- CALLER (`instructions.go:270`): `scope.Contract.Caller()`.
- SELFBALANCE / SLOAD / SSTORE / TLOAD / TSTORE all use `scope.Contract.Address()`.

### erigon v3.0.0-beta1-3506

- 7702 resolution at `execution/state/intra_block_state.go:802-816`:
  ```go
  func (sdb *IntraBlockState) ResolveCode(addr accounts.Address) ([]byte, error) {
      code, err := sdb.getCode(addr, false)
      if delegation, ok := types.ParseDelegation(code); ok {
          return sdb.getCode(delegation, false)
      }
      ...
  }
  ```
- CALL / CALLCODE / DELEGATECALL / STATICCALL at `execution/vm/evm.go:382-407`: same pattern as geth — CALL sets `contract.addr = addr` (= A), CALLCODE/DELEGATECALL preserve caller.
- LOG (`execution/vm/instructions.go:1474-1496`, `makeLog`): `Address: scope.Contract.Address().Value()` = A.
- ADDRESS / CALLER (`instructions.go:378-414`): `scope.Contract.Address()`, `scope.Contract.Caller()`.
- Storage/balance opcodes use `scope.Contract.Address()` consistently.

### besu

- Child-frame address, sender, to are subclass-resolved in `AbstractCallOperation` at lines 275-288:
  ```java
  MessageFrame.Builder builder = MessageFrame.builder()
      .parentMessageFrame(frame)
      .initialGas(...)
      .address(address(frame))       // ← executing account
      .contract(to)                   // ← code-source address (used only for code lookup)
      ...
  ```
- Subclass `address(MessageFrame)` returns:
  - `CallOperation.address` → `to(frame)` = on-stack target A.
  - `CallCodeOperation.address` → `frame.getRecipientAddress()` (preserved).
  - `DelegateCallOperation.address` → `frame.getRecipientAddress()` (preserved).
  - `StaticCallOperation.address` → `to(frame)`.
- 7702 resolution at `AbstractCallOperation.getCode` (lines 362-404): `CodeDelegationHelper.getTarget(...)` — single call, no loop. Target code is loaded via `processTargetCode` and passed *only* through the `.code(code)` builder call. `.address(...)` is never reassigned to the target.
- LOG (`operation/LogOperation.java:61-71`): `Address address = frame.getRecipientAddress(); ... frame.addLog(new Log(address, data, builder.build()));` — uses executing account (A).
- ADDRESS (`operation/AddressOperation.java:36`): `frame.pushStackItem(frame.getRecipientAddress().getBytes())`.
- CALLER (`operation/CallerOperation.java:36`): `frame.pushStackItem(frame.getSenderAddress().getBytes())`.
- SLOAD (`operation/SLoadOperation.java:56`): `getAccount(frame.getRecipientAddress(), frame)`.
- SSTORE (`operation/SStoreOperation.java:70`): `getMutableAccount(frame.getRecipientAddress(), frame)`.
- SELFBALANCE (`operation/SelfBalanceOperation.java:40`): `final Address accountAddress = frame.getRecipientAddress();`.

### nethermind

- Explicit separation in `ExecutionEnvironment.cs:24-43`:
  ```csharp
  public CodeInfo CodeInfo { get; private set; }        // bytecode (may be delegated target's)
  public Address ExecutingAccount { get; private set; } // storage/log identity (A)
  public Address Caller { get; private set; }
  public Address? CodeSource { get; private set; }      // raw address the code resides at
  ```
  The doc comment at line 28 even calls out: "in DELEGATECALL this will be equal to caller".
- CALL dispatch at `Instructions/EvmInstructions.Call.cs:147-151`:
  ```csharp
  Address caller = typeof(TOpCall) == typeof(OpDelegateCall) ? env.Caller : env.ExecutingAccount;
  Address target = (typeof(TOpCall) == typeof(OpCall) || typeof(TOpCall) == typeof(OpStaticCall))
      ? codeSource
      : env.ExecutingAccount;
  ```
  Then lines 277-285:
  ```csharp
  ExecutionEnvironment callEnv = ExecutionEnvironment.Rent(
      codeInfo: codeInfo,
      executingAccount: target,   // ← A for CALL/STATICCALL, preserved for CALLCODE/DELEGATECALL
      caller: caller,
      codeSource: codeSource,     // ← A as raw address; 7702 resolution happens inside GetCachedCodeInfo
      ...);
  ```
- 7702 resolution at `CodeInfoRepository.cs:45-68` — single `if (followDelegation)` branch with `InternalGetCodeInfo(delegationAddress)`; returns a CodeInfo whose bytes are B's, but the ExecutingAccount field above is unaffected.
- ADDRESS (`Instructions/EvmInstructions.Environment.cs:500-501`): `=> vmState.Env.ExecutingAccount`.
- CALLER (`EvmInstructions.Environment.cs:510-511`): `=> vmState.Env.Caller`.
- LOG (`EvmInstructions.Stack.cs:758-761`): `new LogEntry(vmState.Env.ExecutingAccount, data.ToArray(), topics)`.
- SLOAD (`EvmInstructions.Storage.cs:49`): `StorageCell storageCell = new(vm.VmState.Env.ExecutingAccount, in result)`.
- SSTORE (`Storage.cs:103`): same — ExecutingAccount.
- TLOAD / TSTORE: same (`Storage.cs:366`, `:476`).
- SELFBALANCE (`Environment.cs:603`): `vm.WorldState.GetBalance(vm.VmState.Env.ExecutingAccount)`.
- Storage refactor-safety: **all** 9 identity-reading sites (`grep ExecutingAccount Instructions`) go through `Env.ExecutingAccount`. No code path reads `CodeSource` for identity.

### ethrex LEVM

- Frame struct (`crates/vm/levm/src/call_frame.rs:245-335`):
  ```rust
  pub struct CallFrame {
      ...
      pub msg_sender: Address,
      pub to: Address,          // executing account (A)
      pub code_address: Address, // bytecode source (B post-7702)
      pub bytecode: Code,
      ...
  }
  ```
  Constructor `CallFrame::new(msg_sender, to, code_address, bytecode, ...)` at `call_frame.rs:337-388` takes `to` and `code_address` as separate parameters — impossible to collapse them without changing the signature.
- 7702 resolution at `utils.rs:249-278` (`eip7702_get_code`): single check, returns `(is_delegation, gas, auth_address, bytecode)` tuple. Only `bytecode` becomes the child's `bytecode`; `auth_address` becomes `code_address`; the on-stack `address` (A) becomes `to`.
- CALL (`opcode_handlers/system.rs:153-166`):
  ```rust
  vm.generic_call(
      gas_limit, value,
      vm.current_call_frame.to,   // parent's to = new frame's msg_sender
      callee,                      // ← new frame's to (A)
      code_address,                // ← new frame's code_address (B)
      ...)
  ```
- CALLCODE (`system.rs:249-262`): `generic_call(..., to=vm.current_call_frame.to, code_address=code_address, ...)` — preserves parent's `to`.
- DELEGATECALL (`system.rs:340-353`): `generic_call(..., msg_sender=parent.msg_sender, to=parent.to, code_address=code_address, ...)` — fully preserves parent's identity.
- STATICCALL (`system.rs:419-432`): same shape as CALL — `to=callee`, `code_address=code_address`.
- LOG (`opcode_handlers/logging.rs:45-50`): `Log { address: vm.current_call_frame.to, topics, data }`.
- ADDRESS (`opcode_handlers/environment.rs:43`): `bytes[12..].copy_from_slice(&vm.current_call_frame.to.0)`.
- CALLER (`environment.rs:122`): `bytes[12..].copy_from_slice(&vm.current_call_frame.msg_sender.0)`.
- SLOAD (`stack_memory_storage_flow.rs:229`): `let address = vm.current_call_frame.to`.
- SSTORE (`stack_memory_storage_flow.rs:269`): `let to = vm.current_call_frame.to`.
- TLOAD / TSTORE (`:197`, `:217`): `vm.substate.get_transient(&vm.current_call_frame.to, &key)`.
- SELFBALANCE (`opcode_handlers/block.rs:169`): `let address = vm.current_call_frame.to`.

## Cross-client cross-reference table

| opcode / identity source | revm | geth | erigon | besu | nethermind | ethrex LEVM |
|--------------------------|------|------|--------|------|------------|-------------|
| frame field for executing account | `CallInputs.target_address` | `Contract.address` (via `Contract.self`) | `Contract.addr` | `MessageFrame` recipient (set via `.address(...)`) | `Env.ExecutingAccount` | `CallFrame.to` |
| frame field for bytecode source | `CallInputs.bytecode_address` | returned by `resolveCode`; not stored separately on contract | returned by `ResolveCode` | `.contract(to)` | `Env.CodeSource` | `CallFrame.code_address` |
| LOG.address | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |
| ADDRESS | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |
| CALLER | `caller_address()` | `scope.Contract.Caller()` | `scope.Contract.Caller()` | `frame.getSenderAddress()` | `Env.Caller` | `current_call_frame.msg_sender` |
| SLOAD namespace | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |
| SSTORE namespace | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |
| TLOAD / TSTORE namespace | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |
| SELFBALANCE | `target_address()` | `scope.Contract.Address()` | `scope.Contract.Address()` | `frame.getRecipientAddress()` | `Env.ExecutingAccount` | `current_call_frame.to` |

All six rows align. Not a single client routes an identity opcode through the bytecode-source field.

## Fuzzing vectors

Mainline positive controls (should ALL pass — client that diverges has a deep bug):

- **L1.1 — LOG.address == A.** Authority `A` delegates to `B`, where `B` = compiled `PUSH0 PUSH0 LOG0 STOP`. Send tx with `tx.to = A`. Expected: receipt contains one log with `address = A`. A client that writes `B` into `log.address` is emitting logs attributed to the delegation target — semantic catastrophe.
- **L1.2 — LOG.address under DELEGATECALL.** Contract `C` does `DELEGATECALL` into `A` (which is 7702-delegated to `B`). Expected: LOG.address = `C` (not `A`, not `B`). Tests the DELEGATECALL-through-7702 composition.
- **L1.3 — LOG.address under CALLCODE.** Same as L1.2 but `CALLCODE`. Expected: LOG.address = `C`.
- **A1.1 — ADDRESS == A.** `B` = `ADDRESS PUSH0 MSTORE PUSH1 20 PUSH1 12 RETURN`. Call into A. Expected: returned word = `A` (padded).
- **A1.2 — ADDRESS under DELEGATECALL.** `C` DELEGATECALLs into `A` which is delegated to `B` = `ADDRESS PUSH0 MSTORE ...`. Expected: returned word = `C`.
- **R1.1 — CALLER == msg.sender(A).** External address `E` calls `A` (delegated to `B`). `B` = `CALLER PUSH0 MSTORE ...`. Expected: returned word = `E`.
- **R1.2 — CALLER under DELEGATECALL.** `C` (delegated to `D`) DELEGATECALLs into `A` (delegated to `B`). `B` reads CALLER. Expected: returned word = caller of `C` (preserves DELEGATECALL semantics).
- **S1.1 — SSTORE to slot 0 lands in A's storage.** `B` = `PUSH1 0x42 PUSH0 SSTORE STOP`. Call into A. After: `storage(A, 0) == 0x42`, `storage(B, 0) == 0` (B's slot untouched).
- **S1.2 — SLOAD reads A's storage.** Pre-seed `storage(A, 0) = 0x99`, `storage(B, 0) = 0x11`. `B` = `PUSH0 SLOAD PUSH0 MSTORE PUSH1 20 PUSH0 RETURN`. Expected: returned = `0x99`.
- **T1.1 — TSTORE/TLOAD namespace.** Same as S1.1/S1.2 but TSTORE/TLOAD within a single tx.
- **SB1.1 — SELFBALANCE == A.balance.** Pre-seed `balance(A) = 7 wei`, `balance(B) = 99 wei`. `B` = `SELFBALANCE PUSH0 MSTORE PUSH1 20 PUSH0 RETURN`. Expected: returned = 7 (not 99).

Priority adversarial vectors (higher chance of catching a real bug):

- **L2.1 (priority)** — **LOG.address consistency under 7702 nested under DELEGATECALL under 7702.**
  - `C` is delegated to `D` (7702).
  - `D` executes `DELEGATECALL` into `A`.
  - `A` is delegated to `B` (7702).
  - `B` emits a LOG.
  - Expected: LOG.address = `C` (the outermost executing account).
  - This is the most likely place for a client to "collapse" identity back to the code-source at one of the two 7702 hops. Each client must preserve `C` identity across *four* layers of indirection (entry→7702→delegatecall→7702→B-code).
- **L2.2** — **LOG.address from precompile-like 7702 target.** `A` is delegated to `B`, where `B` contains `0xef01...` prefix (invalid 7702 marker but not actually a designator — e.g. `0xef0100` followed by bytes designed to trigger EIP-3541 halt). Expected: INVALID halt, no LOG emitted. Catches clients that inadvertently recurse into B's "pseudo-designator".
- **A2.1** — **ADDRESS after SELFDESTRUCT of A's delegation.** Pre: A has a 7702 designator to B. In tx: call A; B executes SELFDESTRUCT(beneficiary=A). Then *later in the same tx* a second call to A emits ADDRESS. Expected: still `A` (SELFDESTRUCT does not clear 7702 designator, and post-EIP-6780 doesn't remove account unless created-in-tx).
- **S2.1** — **SSTORE under 7702 → CREATE inside B.** B does `SSTORE; CREATE; SSTORE` — the CREATE's storage must be namespaced to the new contract, while the inner B `SSTORE`s must still land in `A`. Tests that the frame-identity separation survives child-frame nesting correctly.

## Negative controls (should fail — guaranteed divergence if any client has a bug)

- **N1.1** — If any client puts `B` in `log.address`: the on-chain receipts for logs emitted by 7702-delegated code would show `B` as emitter. Simple exercise of L1.1 above would detect.
- **N1.2** — If a client collapses `to == code_address` in the child frame (accidentally assigning `to := code_address` after 7702 resolution), SSTORE lands in B's storage namespace — visible via S1.1 post-state comparison on `storage(B, 0)`.

## Why this is load-bearing

7702 and DELEGATECALL both implement "run someone else's code with my identity". DELEGATECALL's "my identity" means the parent frame's identity. 7702's "my identity" means the delegating EOA. Clients have to carry *two* separate notions of "where does code come from" vs "who am I" in every frame. The audit shows every client has those two fields genuinely separate — nethermind's explicit `ExecutingAccount` vs `CodeSource`, ethrex's `to` vs `code_address`, revm's `target_address` vs `bytecode_address`, geth/erigon's `Contract.address` vs the unstored return of `resolveCode`/`ResolveCode`, besu's `.address(...)` vs `.contract(...)` builder split.

Because the field separation is explicit in the type system and every opcode goes through the "identity" field (verified by exhaustive `grep` per client), this is a class of bug that requires a constructor/dispatch error, not an opcode error. That makes it much less likely to occur but correspondingly high-impact if it does.

## Recommended action

Add mainnet-shadow fuzzing vectors L1.1 / A1.1 / R1.1 / S1.1 / SB1.1 as a baseline smoke suite: any client that fails one fails visibly and catastrophically. Then schedule L2.1 as the priority adversarial vector — it composes the two identity-preserving features and is the sharpest test of correctness.

No code changes warranted by this audit.
