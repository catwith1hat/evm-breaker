# Item #75 — RETURN / REVERT / STOP / INVALID at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Eleven-surface audit of the four frame-exit opcodes across the six clients
(go-ethereum, erigon, besu, nethermind, revm/reth, ethrex/LEVM) at the Prague
hard fork.

These opcodes are the primary exit points of an EVM frame. Together with
SELFDESTRUCT (covered in item #70) and "out of gas" / "stack underflow" /
"stack overflow" / "invalid jump" (covered under the opcodes that produce
them), they cover the complete set of frame-termination paths.

---

## 1. Opcode inventory and gas

| Opcode    | Hex  | Base | Dynamic        | Pops | Pushes | Caller gas    | Returndata populated |
|-----------|------|------|----------------|------|--------|---------------|----------------------|
| STOP      | 0x00 | 0    | 0              | 0    | 0      | gas refunded  | empty                |
| RETURN    | 0xF3 | 0    | memory-expand  | 2    | 0      | gas refunded  | from memory[o..o+l]  |
| REVERT    | 0xFD | 0    | memory-expand  | 2    | 0      | gas refunded  | from memory[o..o+l]  |
| INVALID   | 0xFE | all  | —              | 0    | 0      | all gas burnt | empty                |

Gas uniform across all six clients. No Prague delta.

Every unassigned opcode byte in the 256-slot opcode table is also treated as
INVALID (same "burn all gas" outcome) in all six clients.

---

## 2. Per-client implementation table

| Client     | RETURN                                                               | REVERT                                                                  | STOP                                                            | INVALID                                                        |
|------------|----------------------------------------------------------------------|-------------------------------------------------------------------------|-----------------------------------------------------------------|----------------------------------------------------------------|
| go-ethereum| `core/vm/instructions.go:867-872` (opReturn → errStopToken)          | `core/vm/instructions.go:874-880` (opRevert → ErrExecutionReverted)     | `core/vm/instructions.go:886-888` (opStop → errStopToken)       | `core/vm/instructions.go:882-884` (opUndefined → ErrInvalidOp) |
| erigon     | `execution/vm/instructions.go:1282-1286` (opReturn → errStopToken)   | `execution/vm/instructions.go:1288-1293` (opRevert → ErrExecutionReverted) | `execution/vm/instructions.go:1299-1301` (opStop)             | `execution/vm/instructions.go:1295-1297`                       |
| besu       | `evm/.../ReturnOperation.java` (setState CODE_SUCCESS, setOutputData)| `evm/.../RevertOperation.java` (setState REVERT, setRevertReason)       | `evm/.../StopOperation.java` (setState CODE_SUCCESS)            | `evm/.../InvalidOperation.java` (INVALID_RESULT, 0 cost)       |
| nethermind | `.../EvmInstructions.Call.cs:341-367` (InstructionReturn → None)     | `.../EvmInstructions.ControlFlow.cs:163-188` (InstructionRevert → Revert)| `.../EvmInstructions.ControlFlow.cs:153-155` (InstructionStop → Stop) | `.../EvmInstructions.ControlFlow.cs:297-299` (InstructionBadInstruction)|
| revm/reth  | `revm/crates/interpreter/src/instructions/control.rs:92-98` (ret)    | `revm/crates/interpreter/src/instructions/control.rs:101-108` (revert)  | `revm/crates/interpreter/src/instructions/control.rs:111-113` (stop) | `revm/crates/interpreter/src/instructions/control.rs:116-123`  |
| ethrex     | `crates/vm/levm/src/opcode_handlers/system.rs:446-465` (OpReturnHandler)| `crates/vm/levm/src/opcode_handlers/system.rs:651-670` (OpRevertHandler)| `crates/vm/levm/src/opcode_handlers/mod.rs:22-27` (OpStopHandler → Halt)| `crates/vm/levm/src/opcode_handlers/mod.rs:29-34` (OpInvalidHandler → InvalidOpcode)|

---

## 3. RETURN / REVERT — offset and length decoding (u256 → u64/usize)

Same five-way variety as BLOCKHASH (#71), memory primitives (#73), and
control flow (#74), re-homed to memory expansion:

| Client     | offset decode                                                    | length decode                                                    | len=0 short-circuit         |
|------------|------------------------------------------------------------------|------------------------------------------------------------------|-----------------------------|
| go-ethereum| `offset.Uint64()` (truncate)                                     | `size.Uint64()` (truncate)                                       | GetCopy + calcMemSize64     |
| erigon     | same as geth                                                     | same as geth                                                     | same                        |
| besu       | `clampedToLong(popStackItem())` (saturate to Long.MAX)           | `clampedToLong(popStackItem())` (saturate to Long.MAX)           | `calculateNewActiveWords`   |
| nethermind | `PopUInt256` (exact UInt256)                                     | `PopUInt256` (exact UInt256)                                     | `CalculateMemoryCost`       |
| revm       | `as_usize_saturated!(offset)` inside `if len != 0` guard         | `as_usize_or_fail!(interpreter, len)` (halt on overflow)         | `if len != 0 { ... }`       |
| ethrex     | `size_offset_to_usize(len, offset)` (returns (0,0) if size==0)   | `u256_to_usize(size)?` when size!=0                              | explicit zero short-circuit |

**Len=0 with offset=u256::MAX equivalence:**

- **geth/erigon:** `calcMemSize64` checks `length64 == 0` first → returns
  (0, false) regardless of offset. `GetCopy` checks `size == 0` first →
  returns nil. No OOG.
- **besu:** `clampedToLong(u256::MAX)` = `Long.MAX_VALUE`. Then
  `calculateNewActiveWords(Long.MAX_VALUE, 0)` checks `numBytes == 0` first
  → returns activeWords (no change). No expansion. No OOG.
- **nethermind:** `CalculateMemoryCost(..., length, ...)` checks
  `length.IsZero` first → returns 0 cost. No OOG.
- **revm:** `if len != 0 { let offset = as_usize_or_fail!(...) }` — offset
  never converted when len==0. Empty output. No OOG.
- **ethrex:** `size_offset_to_usize(size, offset)` when size==0 returns
  (0, 0) without converting offset. Empty output. No OOG.

All six produce identical outcome: empty return data, no memory expansion, no
OOG, frame halts cleanly. Verified.

**Len>0 with offset+len overflow u64/usize::**

All six charge memory-expansion gas; when the resulting memory size exceeds a
reasonable bound, memory-expansion cost exceeds remaining gas → OOG halt with
all gas consumed. Different intermediate representations converge on the same
outcome.

---

## 4. Gas-refund semantics on exit

| Exit path | Unused gas to caller | Caller CALL success bit | Returndata to caller |
|-----------|----------------------|-------------------------|----------------------|
| STOP      | yes                  | 1                       | empty                |
| RETURN    | yes                  | 1                       | memory[o..o+l]       |
| REVERT    | yes (EIP-140)        | 0                       | memory[o..o+l]       |
| INVALID   | no (burn all)        | 0                       | empty                |
| OOG halt  | no (burn all)        | 0                       | empty                |

Uniform across all six clients. The "REVERT refunds gas" behavior is
EIP-140's defining feature, active since Byzantium. No Pectra EIP changes it.

---

## 5. Caller returndata buffer population

Per EIP-211 (active since Byzantium), the caller's return-data buffer is set
after a subcall returns:

- **RETURN from callee:** buffer = callee's memory[o..o+l].
- **REVERT from callee:** buffer = callee's memory[o..o+l].
- **STOP from callee:** buffer = empty (zero-length).
- **INVALID / OOG / stack-underflow / stack-overflow / invalid-jump /
  write-protection from callee:** buffer = empty.

Verified in all six client CALL-return handling paths (covered in item #63).

---

## 6. CREATE / CREATE2 interaction

The child frame of a CREATE/CREATE2 is init-code, and its exit path determines
what bytecode gets deployed:

| Exit path | Deployed bytecode      | CREATE pushes | 200 gas/byte charged | Max code size enforced |
|-----------|------------------------|---------------|----------------------|------------------------|
| STOP      | empty (0 bytes)        | new address   | yes (0 bytes = 0)    | N/A (0 bytes)          |
| RETURN    | memory[o..o+l]         | new address   | yes (200 × l)        | yes (EIP-170: 24576)   |
| REVERT    | none (init-code fails) | 0             | no                   | N/A                    |
| INVALID   | none (all gas burned)  | 0             | no                   | N/A                    |

All six clients agree. CREATE + RETURN with output > 24576 bytes fails
deploy (EIP-170). CREATE + RETURN with output starting with 0xEF fails (EIP-3541,
Shanghai+). No Prague delta.

---

## 7. Static-context rules

RETURN, REVERT, STOP, and INVALID are all allowed inside a static call
(STATICCALL frame). No write-protection violation for any of these four
opcodes. Contrast with SSTORE / LOG / CREATE / CREATE2 / SELFDESTRUCT /
CALL-with-value, which are forbidden in static context.

Verified by absence of `readOnly` / `is_static` checks in every handler across
all six clients.

---

## 8. Undefined opcode handling

| Client     | Undefined-opcode handler                                                    | Outcome        |
|------------|-----------------------------------------------------------------------------|----------------|
| go-ethereum| `opUndefined` (jump_table fill), returns `&ErrInvalidOpCode{opcode: ...}`   | all gas burnt  |
| erigon     | same as geth                                                                | all gas burnt  |
| besu       | `InvalidOperation` class (used for both 0xFE and every unassigned byte)     | all gas burnt  |
| nethermind | `InstructionBadInstruction` (default lookup[i] = &InstructionBadInstruction)| all gas burnt  |
| revm       | `unknown` function (InstructionResult::OpcodeNotFound)                      | all gas burnt  |
| ethrex     | `OpInvalidHandler` → `ExceptionalHalt::InvalidOpcode`                       | all gas burnt  |

**0xFE specifically designated INVALID:** Equivalent to any other unassigned
byte. `INVALID` is the "nominal" invalid opcode and has the same runtime
effect as executing `0x21` or any other undefined byte.

At Prague, the defined opcode bytes include the EIP-7702 machinery (none
exposed as new opcodes — delegation is a transaction-type feature, not an
opcode) and all legacy opcodes through Cancun (PUSH0, MCOPY, TSTORE, TLOAD,
BLOBHASH, BLOBBASEFEE). No new opcodes at Prague itself.

---

## 9. Interpreter-loop exit signal

Each client encodes the exit differently:

| Client     | STOP signal                 | RETURN signal             | REVERT signal                    | INVALID signal                       |
|------------|-----------------------------|---------------------------|----------------------------------|--------------------------------------|
| go-ethereum| `errStopToken` (cleared)    | `errStopToken` (cleared)  | `ErrExecutionReverted`           | `&ErrInvalidOpCode{}`                |
| erigon     | `errStopToken`              | `errStopToken`            | `ErrExecutionReverted`           | `&ErrInvalidOpCode{}`                |
| besu       | `MessageFrame.State.CODE_SUCCESS` + OK result | same + outputData | `MessageFrame.State.REVERT` + outputData | `ExceptionalHaltReason.INVALID_OPERATION` |
| nethermind | `EvmExceptionType.Stop`     | `None` + `vm.ReturnData` set → loop breaks | `EvmExceptionType.Revert` | `EvmExceptionType.BadInstruction`    |
| revm       | `InstructionResult::Stop`   | `InterpreterAction::Return`| `InstructionResult::Revert`     | `InstructionResult::OpcodeNotFound` or `InvalidFEOpcode` |
| ethrex     | `OpcodeResult::Halt` (Ok)   | `OpcodeResult::Halt`      | `Err(VMError::RevertOpcode)`     | `Err(ExceptionalHalt::InvalidOpcode)`|

Five different signal encodings; same five observable behaviors at the call
boundary (caller's CALL-result construction collapses all of them into the
standard (success_bit, returndata, gas_left) tuple).

---

## 10. Potential divergence probes (pre-fuzzing hypotheses)

1. **RETURN(offset=u256::MAX, len=0)** — all five decoding strategies must
   agree on "no OOG, empty output". Critical test.
2. **REVERT(offset=u256::MAX, len=0)** — same surface for REVERT path.
3. **REVERT(0, 0)** — verify empty revert reason is the canonical empty
   Bytes object (not null, not uninitialized).
4. **RETURN(0, 2^32)** — memory expansion must OOG-halt in all six.
5. **STOP after expensive memory use** — verify remaining gas is correctly
   refunded to caller in all six.
6. **INVALID (0xFE) directly** — all six burn all gas, return empty.
7. **Undefined byte (0x21, 0x5C - wait 0x5C is MCOPY at Cancun; use 0x4B)** —
   all six treat as INVALID.
8. **CREATE with RETURN(0, 24577)** — EIP-170 enforcement (all six fail).
9. **CREATE with RETURN of code starting with 0xEF** — EIP-3541 enforcement.
10. **RETURN immediately inside an already-reverting nested call** — verify
    the outer CALL sees success bit 1 (because the current frame RETURNed,
    regardless of what happened below).
11. **Nested REVERT propagation** — outer CALL sees success bit 0, revert
    reason propagated to the outer's RETURNDATA buffer.
12. **INVALID inside static call** — all gas burnt, static call returns 0
    (not write-protection violation, which would also burn gas but semantics
    differ for rich debugging).

---

## 11. Fuzzing vectors

### RETURN vectors (R1-R7)

- **R1:** `PUSH1 0x00 PUSH1 0x00 RETURN` — len=0, offset=0, empty output.
- **R2:** `PUSH1 0x20 PUSH1 0x00 RETURN` — len=32, offset=0, returns 32 zero
  bytes (after memory expansion of 1 word = 3 gas).
- **R3:** `PUSH1 0x00 PUSH32 0xFF..FF RETURN` — len=0, offset=u256::MAX,
  must succeed with empty output in all six.
- **R4:** `PUSH32 0xFF..FF PUSH1 0x00 RETURN` — len=u256::MAX, offset=0, OOG
  in all six (memory-expansion cost explodes).
- **R5:** `PUSH1 0x20 PUSH1 0x20 RETURN` — len=32, offset=32, memory expands
  to 64 bytes (2 words = 6 gas), returns 32 zero bytes from offset 32.
- **R6:** `PUSH1 0x01 PUSH1 0x1F RETURN` — len=1, offset=31, memory expands
  to 32 bytes (1 word = 3 gas), returns 1 byte from offset 31.
- **R7 (CREATE interaction):** `CREATE` with init-code `PUSH1 0x00 PUSH1 0x00 RETURN` —
  deploys 0 bytes at new address; caller stack receives new contract address.

### REVERT vectors (V1-V6)

- **V1:** `PUSH1 0x00 PUSH1 0x00 REVERT` — empty revert reason; caller sees
  success=0, returndata empty.
- **V2:** `PUSH1 0x04 PUSH1 0x00 MSTORE ... REVERT` — typical Solidity
  revert with 4-byte selector + 32-byte reason.
- **V3:** `PUSH1 0x00 PUSH32 0xFF..FF REVERT` — len=0 with u256::MAX offset,
  empty revert reason.
- **V4 (gas refund):** REVERT with remaining gas 1000000; caller receives
  the 1000000 back (contrast with INVALID which would burn it).
- **V5 (CREATE interaction):** `CREATE` with init-code ending in REVERT —
  caller's stack pushes 0 (failure), gas refunded to caller (not burnt).
- **V6 (nested propagation):** A REVERTs with reason "XYZ"; B CALLs A;
  caller of B sees B's own REVERT reason (not propagated unless B
  explicitly propagates via RETURNDATACOPY+REVERT).

### STOP vectors (S1-S4)

- **S1:** `STOP` as very first opcode of frame — empty output, 0 gas
  consumed (excluding intrinsic).
- **S2:** `PUSH1 0x00 POP STOP` — verify remaining gas is correctly
  accounted (3+2+0 = 5 gas on top of intrinsic).
- **S3 (CREATE interaction):** `CREATE` with init-code `STOP` — deploys
  empty bytecode at new address (contract exists but has 0 code).
- **S4:** Empty code (0 bytes) — interpreter STOPs immediately on entry
  (verified in geth by `len(contract.Code) == 0` early return; analogous in
  other clients).

### INVALID vectors (I1-I5)

- **I1:** `INVALID` as very first opcode — all gas burned.
- **I2:** `PUSH1 0x00 INVALID` — 3 gas for PUSH1 + all remaining burned.
- **I3 (undefined byte):** `0x21` (unassigned) — same outcome as INVALID.
- **I4 (CREATE interaction):** `CREATE` with init-code `INVALID` — caller
  stack receives 0, all init-code gas burned.
- **I5 (static context):** `STATICCALL` to contract whose code is `INVALID`
  — caller receives 0, not a write-protection violation.

### Priority / cross-cutting probes (P1-P5)

- **P1 (priority):** `PUSH1 0x00 PUSH32 0xFF..FF RETURN` — exercises all
  five u256 offset-decoding idioms when len=0.
- **P2 (priority):** `PUSH32 0xFF..FF PUSH1 0x00 RETURN` — u256::MAX length
  explodes memory-expansion cost uniformly.
- **P3 (priority):** Nested CALL where callee STOPs after extensive MSTORE
  — verify remaining-gas accounting at caller is identical in all six.
- **P4 (priority):** CREATE with init-code returning 24577 bytes (1 over
  EIP-170 limit) — all six reject deploy.
- **P5 (priority):** CREATE with init-code returning code starting with
  0xEF (EIP-3541) — all six reject deploy.

---

## 12. Conclusion

No semantic divergence across the four frame-exit opcodes at Prague across
all six audited clients. Five u256-decoding idioms (same family as items #71,
#73, #74), five distinct interpreter-loop exit signals, and three different
"len=0 short-circuits offset overflow" implementations all reduce to the
same observable behavior. CREATE/CREATE2 + RETURN/REVERT/STOP/INVALID
interactions uniform.

Twenty-two fuzzing vectors recorded (R1-R7, V1-V6, S1-S4, I1-I5, P1-P5).
Priority vectors: **P1** (u256::MAX offset with len=0 — exercises all five
decoding idioms), **P2** (u256::MAX length OOG), **P3** (gas accounting on
STOP after memory use), **P4** (EIP-170 code-size limit), **P5** (EIP-3541
0xEF prefix rejection).

Next open item candidates: shifts (SHL/SHR/SAR), SIGNEXTEND/BYTE,
block-info family (COINBASE/TIMESTAMP/NUMBER/PREVRANDAO/GASLIMIT/CHAINID/
BASEFEE/BLOBBASEFEE), env-info family (ADDRESS/ORIGIN/CALLER/CALLVALUE/
CALLDATALOAD/CALLDATASIZE/CODESIZE/GASPRICE/RETURNDATASIZE/BLOBHASH/MSIZE),
stack manipulation (PUSH/POP/DUP/SWAP).
