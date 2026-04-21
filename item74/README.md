# Item #74 — JUMP / JUMPI / JUMPDEST / PC / GAS at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Eleven-surface audit of the control-flow primitive opcodes across the six
clients (go-ethereum, erigon, besu, nethermind, revm/reth, ethrex/LEVM) at the
Prague hard fork.

This item completes the control-flow primitives. EXT(CODE)JUMP-family opcodes
are EOF (Osaka+) and therefore out of scope here; RETURN / REVERT / STOP
(frame-exit) are covered in a subsequent item.

---

## 1. Opcode inventory, gas, stack effect

| Opcode    | Hex  | Gas | Pops | Pushes | Purpose                              |
|-----------|------|-----|------|--------|--------------------------------------|
| JUMP      | 0x56 | 8   | 1    | 0      | Unconditional jump to valid JUMPDEST |
| JUMPI     | 0x57 | 10  | 2    | 0      | Conditional jump when `cond != 0`    |
| PC        | 0x58 | 2   | 0    | 1      | Push current PC of the PC opcode     |
| GAS       | 0x5A | 2   | 0    | 1      | Push remaining gas after base charge |
| JUMPDEST  | 0x5B | 1   | 0    | 0      | No-op marker; only valid jump target |

All costs uniform across all six clients. No Prague delta.

MSIZE (0x59) belongs to this opcode band but is covered in item #73 coverage
(memory primitives). Listed here only to enumerate the 0x58-0x5B range.

---

## 2. Per-client implementation table

| Client     | Opcode handler location                                                                    | Jumpdest analysis location                                          |
|------------|--------------------------------------------------------------------------------------------|---------------------------------------------------------------------|
| go-ethereum| `core/vm/instructions.go:536-579` (opJump, opJumpi, opJumpdest, opPc, opGas)               | `core/vm/analysis_legacy.go` (bitvec + codeBitmapInternal)          |
| erigon     | `execution/vm/instructions.go:816-903`                                                     | `execution/vm/contract.go:72-112` + codeBitmap (shared approach)    |
| besu       | `evm/.../operation/{Jump,Jumpi,JumpDest,PC,Gas}Operation.java` + `JumpService.java`        | `evm/.../Code.java:132-375` (calculateJumpDestBitMask, long[] chunk)|
| nethermind | `Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:30-322`                        | `Nethermind.Evm/CodeAnalysis/JumpDestinationAnalyzer.cs` (SIMD)     |
| revm/reth  | `revm/crates/interpreter/src/instructions/control.rs:14-57` + `system.rs:240`              | `revm/crates/bytecode/src/legacy/analysis.rs:10-62` (BitVec<u8>)    |
| ethrex     | `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:47-76, 372-446`           | `crates/common/types/account.rs:58-79` (compute_jump_targets)       |

---

## 3. JUMP / JUMPI jump-target decoding (u256 → code index)

Five distinct encodings, same u256 → integer saturation story as BLOCKHASH (#71)
and the word-copy family (#72), but re-homed to a different invalid-path result.

| Client     | u256 → code-index step                                                        | Overflow outcome                       |
|------------|-------------------------------------------------------------------------------|----------------------------------------|
| go-ethereum| `pos.Uint64WithOverflow()` then `udest >= len(code)` check                    | overflow → `false` → ErrInvalidJump    |
| erigon     | `pos.Uint64WithOverflow()` then `udest >= len(Code)` check                    | overflow → `false, false` → same halt  |
| besu       | `dest.trimLeadingZeros().toInt()` inside try/catch                            | `IllegalArgumentException` → invalid   |
| nethermind | `if (jumpDestination > int.MaxValue) return false; (int)jumpDestination.u0`   | > int32::MAX → invalid                 |
| revm       | `as_usize_saturated!(target)`  (saturates to usize::MAX on overflow)          | usize::MAX → bit lookup miss → invalid |
| ethrex     | `target.try_into().unwrap_or(usize::MAX)` (u256 → usize, saturate on `Err`)   | usize::MAX → `bytecode.get()` None     |

**Verification note:** for any u256 value `v`, the set of clients that accept
`v` as a valid jump target equals the set that consider `v < code.len() AND
bitmap[v] == 1`. For `v >= 2^31` (nethermind's int cap) or `v >= 2^32` (besu's
toInt bound), every client returns invalid because no real code can have
`len > 2^24`. Observationally equivalent on the entire u256 decision tree.

---

## 4. JUMPDEST-analysis algorithm surface

All six clients implement essentially the same algorithm: scan the bytecode
left-to-right, skipping PUSH1..PUSH32 immediate data (1..32 bytes), marking
every encountered JUMPDEST opcode (0x5B) as valid.

| Client     | Data structure                                          | Iteration style         | Caching                                     |
|------------|---------------------------------------------------------|-------------------------|---------------------------------------------|
| go-ethereum| `bitvec []byte` (1 bit per code byte)                   | setN / set8 / set16     | per-codehash map on Contract                |
| erigon     | same as geth (shared lineage)                           | same                    | LRU `jumpDestCache` keyed by code hash      |
| besu       | `long[]` (64 positions per `long`)                      | per-opcode switch       | cached on `Code` object; lazy on first jump |
| nethermind | `long[]`                                                | SIMD (V512/V128) + scalar tail | cached per CodeInfo, built once lazily |
| revm/reth  | `BitVec<u8, Lsb0>`                                      | pointer-walking loop    | stored in Bytecode, built at code-load time |
| ethrex     | `Vec<u32>` of JUMPDEST positions (sorted, binary search)| scalar                  | stored in `Code` struct                     |

Algorithm-level behaviors verified equivalent:

- JUMPDEST opcode byte inside a PUSH immediate is NOT a valid destination
  (e.g. `PUSH2 0x5B00` — the 0x5B at offset 1 is data, not code).
- JUMPDEST at code-end (`[..., 0x5B]`) IS valid at `code.len()-1`.
- PUSHN at code-end with truncated immediate (e.g. `[..., PUSH32]` with <32
  bytes remaining) — all clients advance the iterator past end of code and the
  loop exits cleanly; the trailing zero-pad positions are irrelevant because
  they're beyond `code.len()` anyway and fail the `pc < code.len()` guard at
  the JUMP-validity check layer.
- Empty code (`len == 0`) — JUMP to any destination is invalid because no
  bitmap bit is set. Geth returns early (analysis over empty code = empty
  bitvec). Nethermind returns `_emptyJumpDestinationBitmap`. Others similar.

---

## 5. JUMPI condition non-zero test

All six use "any byte of the 32-byte condition word is non-zero".

| Client     | Non-zero test                                                                      |
|------------|------------------------------------------------------------------------------------|
| go-ethereum| `!cond.IsZero()` on `*uint256.Int`                                                 |
| erigon     | `!cond.IsZero()`                                                                   |
| besu       | `condition.trimLeadingZeros().size() == 0` → no-jump                               |
| nethermind | `Unsafe.As<byte, Vector256<byte>>(ref condition) != default`                       |
| revm       | `!cond.is_zero()` on `U256`                                                        |
| ethrex     | `!condition.is_zero()`                                                             |

All five observationally equivalent (any `c > 0` → jump; `c == 0` → fall
through).

---

## 6. Post-jump PC update convention

Each client has its own interpreter-loop invariant about when PC is
incremented, leading to two classes of PC update code:

| Client     | After successful JUMP/JUMPI, PC becomes        | Why                                                       |
|------------|------------------------------------------------|-----------------------------------------------------------|
| go-ethereum| `*pc = pos.Uint64() - 1`                       | loop does `pc++` unconditionally before next step         |
| erigon     | return `pos.Uint64() - 1`                      | same loop convention                                      |
| besu       | `frame.setPC(jumpDestination)`                 | loop reads PC directly                                    |
| nethermind | `programCounter = jumpDestination`             | loop reads PC directly                                    |
| revm       | `absolute_jump(target)` → instruction pointer  | instruction pointer is the PC cursor                      |
| ethrex     | `pc = target.wrapping_add(1)` (skip JUMPDEST)  | ethrex fuses the JUMPDEST gas-charge into the jump itself |

**ethrex gas-accounting convergence check:** ethrex charges `JUMP (8) + JUMPDEST (1) = 9`
inside the jump handler and advances PC past the JUMPDEST. Other clients
charge 8 in JUMP, land at the JUMPDEST opcode, execute it (1 gas), then PC
advances. Both paths: total 9 gas, PC ends at `target + 1`. Uniform outcome.

Same for JUMPI→taken: ethrex charges 10 + 1 = 11 in the JUMPI handler; others
charge 10 in JUMPI then 1 in JUMPDEST = 11. Uniform.

JUMPI→not-taken (condition zero): no JUMPDEST gas charged by any client. ✓

---

## 7. PC opcode: value pushed

All six push the PC of the PC opcode byte itself (pre-increment value),
obtained via two idioms:

| Client     | Value pushed                                                                        |
|------------|-------------------------------------------------------------------------------------|
| go-ethereum| `*pc` (passed as pre-increment arg to the handler)                                  |
| erigon     | `pc` (handler signature, same semantics)                                            |
| besu       | `frame.getPC()` (handler runs before PC is stepped past the opcode)                 |
| nethermind | `(uint)(programCounter - 1)` (handler runs after opcode-byte fetch advanced PC)     |
| revm       | `bytecode.pc() - 1` (same post-fetch convention)                                    |
| ethrex     | `pc.wrapping_sub(1)` (same post-fetch convention)                                   |

All push the same value (the PC of the PC opcode byte). Verified.

---

## 8. GAS opcode: value pushed

All six push `remaining_gas - 2` where 2 is the base cost of the GAS opcode
itself.

| Client     | Pushed expression                                                                   |
|------------|-------------------------------------------------------------------------------------|
| go-ethereum| `scope.Contract.Gas` (gas already deducted before handler runs)                     |
| erigon     | `scope.gas` (same pre-charge convention)                                            |
| besu       | `frame.getRemainingGas() - gasCost` (explicit post-charge)                          |
| nethermind | `(ulong)GetRemainingGas(in gas)` (gas pre-decremented by `TGasPolicy.Consume`)      |
| revm       | `interpreter.gas.remaining()` (gas pre-decremented)                                 |
| ethrex     | `current_call_frame.gas_remaining` (gas pre-decremented via `increase_consumed_gas`)|

All push the same u64 value (remaining after 2-gas deduction). Verified.

---

## 9. Prague-era considerations

- **No EOF.** JUMPF / RJUMP / RJUMPI / CALLF / RETF and the EOF container
  format are Osaka+ (EIP-7692 / EOF v1). At Prague, only legacy JUMP/JUMPI
  exist, and all six clients' EOF paths (where present) are inert.
- **No Prague change to control flow.** None of the Pectra EIPs
  (2537/2935/6110/7002/7251/7623/7685/7691/7702) modifies JUMP, JUMPI,
  JUMPDEST, PC, or GAS semantics.
- **EIP-7702 interaction.** Delegations are visible to CODESIZE/CODECOPY but
  JUMPDEST analysis runs on the executing code (designator for the delegated
  EOA's direct execution is never-executed; actual execution only happens on
  the delegated contract's code, which gets its own analysis). No divergence
  surface here.
- **Frame-level gas invariants.** All five invalid-jump outcomes trigger an
  exceptional halt that burns all remaining frame gas (standard EVM rule).
  This folds any gas-charge-ordering differences into a uniform "all gas
  consumed on halt" outcome at the frame boundary.

---

## 10. Potential divergence probes (pre-fuzzing hypotheses)

Surfaces ranked by where real-world divergence could theoretically arise:

1. **Jumpdest analysis on boundary-PUSHN bytecodes.** Code ending in
   `[..., PUSH32]` (no immediate bytes) or `[..., PUSH32, ...<31 bytes>]`
   (truncated immediate). geth pads the bitvec with 4 extra bytes; revm pads
   with `push_overflow + 1` bytes of STOP; ethrex uses a Vec<u32> so no
   padding concern. All arrive at the same verdict ("no JUMPDEST found") but
   via different zero-pad strategies.
2. **JUMP target = `2^256 - 1`.** Exercises the five u256 → usize/u64
   decoding strategies. All return invalid.
3. **JUMP target = `code.len()` (exactly one past end).** Invalid in all six.
4. **JUMP target = `code.len() - 1` where that byte is JUMPDEST.** Valid in
   all six.
5. **JUMPI condition = `2^255` (only top bit set).** Non-zero, takes the jump
   in all six.
6. **JUMPI condition = `2^256 - 1` (all bits set).** Non-zero, takes the jump.
7. **PC opcode at position 0, at 4096, and at code-end-1.** Pushes the exact
   byte offset in all six.
8. **GAS opcode at various remaining-gas levels.** Pushes `remaining - 2`.
9. **GAS opcode as the first non-setup opcode in an intrinsic-gas-exhausted
   frame.** Should trigger out-of-gas before any push; same behavior in all
   six (pre-charge convention).
10. **Jumpdest analysis caching interaction.** geth caches per-codehash;
    erigon uses an LRU; nethermind/revm cache per CodeInfo/Bytecode; ethrex
    stores `jump_targets` on `Code`. Caching is a performance concern, not a
    semantic one — but a bug in cache invalidation after EIP-7702 delegation
    updates could theoretically cause stale-jumptable reads. Out of scope for
    opcode semantics, flagged as a safety surface.

---

## 11. Fuzzing vectors

### JUMP vectors (J1-J6)

- **J1:** `PUSH1 0x05 JUMP JUMPDEST STOP` — simplest forward jump, target = 5
  (JUMPDEST is at byte 5).
- **J2:** `PUSH1 0x00 JUMP STOP` — jump to offset 0. Invalid (byte 0 is
  PUSH1, not JUMPDEST). ErrInvalidJump in all six.
- **J3:** `PUSH32 0xFF...FF JUMP STOP` — u256::MAX target. All six overflow
  to invalid-jump halt with all gas consumed.
- **J4:** `PUSH1 0x03 JUMP 0x5B STOP` — target points at a 0x5B byte that is
  data inside a preceding PUSH? Construct: `PUSH1 0x5B JUMP STOP` where the
  0x5B is the immediate of PUSH1 (not a JUMPDEST). Expected: invalid jump.
- **J5:** `JUMPDEST PUSH1 0x00 JUMP` — jump to byte 0 which IS a JUMPDEST.
  Valid; infinite loop until out-of-gas in all six.
- **J6:** Code = `[PUSH1, 0x5B]` (2 bytes, PUSH1 immediate is 0x5B). JUMP to
  offset 1: invalid (0x5B is data).

### JUMPI vectors (I1-I6)

- **I1:** `PUSH1 0x01 PUSH1 0x06 JUMPI JUMPDEST STOP` — condition=1, target=6,
  takes jump. Valid in all six.
- **I2:** `PUSH1 0x00 PUSH1 0x06 JUMPI JUMPDEST STOP` — condition=0, no jump.
  PC advances past JUMPI. All six fall through.
- **I3:** `PUSH32 0xFF...FF PUSH1 0x06 JUMPI JUMPDEST STOP` — condition is
  u256::MAX (non-zero), target=6, takes jump. Valid.
- **I4:** `PUSH32 0x80...00 PUSH1 0x06 JUMPI ...` — condition has only top
  bit set. Non-zero: takes jump.
- **I5:** `PUSH1 0x01 PUSH32 0xFF...FF JUMPI ...` — condition=1 (non-zero),
  target=u256::MAX. Takes-jump path invoked, fails overflow check, invalid
  jump halt. All six agree.
- **I6:** `PUSH1 0x00 PUSH32 0xFF...FF JUMPI ...` — condition=0, target is
  ignored, no jump. All six fall through without evaluating target validity.

### JUMPDEST vectors (D1-D3)

- **D1:** `JUMPDEST STOP` — JUMPDEST as first opcode, executed. Charges 1 gas.
- **D2:** `PUSH1 0x5B STOP` — the 0x5B at position 1 is PUSH1's immediate,
  not a JUMPDEST opcode. Never executed as an instruction.
- **D3:** `PUSH32 <30 bytes of data> 0x5B 0x5B JUMP` — the two 0x5B bytes at
  positions 31 and 32 are data inside PUSH32; jump to offset 31 or 32 is
  invalid.

### PC vectors (P1-P4)

- **P1:** `PC STOP` — pushes 0.
- **P2:** `PUSH1 0x00 POP PC STOP` — pushes 3 (byte offset of the PC opcode).
- **P3:** `JUMPDEST PC STOP` — pushes 1 (PC opcode is at offset 1, after the
  JUMPDEST at offset 0).
- **P4:** Deeply-embedded PC: 200 bytes of PUSH/POP noise, then `PC STOP` at
  offset 200. Pushes 200.

### GAS vectors (G1-G5)

- **G1:** `GAS STOP` — pushes `initial_gas - 2`. Verify equality across
  clients.
- **G2:** `GAS GAS STOP` — pushes `initial_gas - 2` then `initial_gas - 4`
  (second GAS charges another 2 before pushing).
- **G3:** `PUSH1 0x00 MLOAD POP GAS STOP` — MLOAD triggers memory expansion
  (3 gas word + 3 gas MLOAD base); verify that GAS pushes the correct
  post-expansion remainder.
- **G4:** `GAS` at the very last gas unit before out-of-gas — exercise the
  `GetRemainingGas(in gas) < 0` boundary in nethermind and the equivalent
  pre-charge check in the other clients.
- **G5:** `GAS CALL ...` — use GAS's pushed value as the `gas` argument to a
  subcall; exercises the 63/64 retention rule indirectly but at least verifies
  that GAS's value matches the caller's view of remaining gas before the CALL
  gas computation.

### Cross-family / priority probes (X1-X5)

- **X1 (priority):** `PUSH1 0x5F JUMP` — jump to offset 0x5F (95) where a
  JUMPDEST byte happens to live inside PUSH data of an earlier opcode. Tests
  the analysis's correctness about PUSH-immediate masking.
- **X2 (priority):** `PUSH32 0xFF...FF JUMP` — u256::MAX target, exercises all
  five u256-saturation encodings.
- **X3 (priority):** Code ending in `[..., PUSH32]` with no immediates —
  exercises all six clients' end-of-code padding conventions in the analysis
  pass.
- **X4 (priority):** `PUSH1 0x01 PUSH32 0xFF...FF JUMPI STOP JUMPDEST STOP` —
  JUMPI with non-zero cond and overflowing target; must invalid-halt, not
  silently skip-to-next.
- **X5 (priority):** Back-to-back `GAS` opcodes at an expanding-memory
  context — verify that 2-gas-per-GAS and memory-expansion interleaving
  produces identical remaining-gas values in every client.

---

## 12. Conclusion

No semantic divergence identified across the five control-flow primitive
opcodes at the Prague hard fork across all six audited clients. Five
u256-decoding idioms, six bitmap/vector jump-dest data structures, and three
interpreter-loop PC conventions all reduce to the same observable behavior.

Twenty-five fuzzing vectors recorded (J1-J6, I1-I6, D1-D3, P1-P4, G1-G5,
X1-X5). Priority vectors: **X1** (PUSH-immediate masking), **X2**
(u256::MAX target), **X3** (end-of-code padding), **X4** (JUMPI overflow
target with non-zero cond), **X5** (GAS + memory expansion interleaving).

Next open item candidates: frame-exit family (RETURN/REVERT/STOP/INVALID),
shifts (SHL/SHR/SAR), SIGNEXTEND/BYTE, block-info family, env-info family,
stack manipulation (PUSH/POP/DUP/SWAP).
