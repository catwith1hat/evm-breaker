# Item #73 — MLOAD / MSTORE / MSTORE8 at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the three memory primitive opcodes. All three share the gas formula `3 + memory_expansion`, differ only in access width (MLOAD/MSTORE = 32 bytes; MSTORE8 = 1 byte) and in what they do with the stack value (MSTORE8 writes only the least-significant byte).

| Opcode | Hex | Stack (top-to-bottom before) | Stack after | Memory access |
| --- | --- | --- | --- | --- |
| MLOAD   | 0x51 | `offset` | `word` | read 32 bytes at `offset` |
| MSTORE  | 0x52 | `offset, value` | (none) | write 32-byte big-endian `value` at `offset` |
| MSTORE8 | 0x53 | `offset, value` | (none) | write `value & 0xff` (one byte) at `offset` |

These are the EVM's *only* raw memory primitives — every other memory mutation (`CALLDATACOPY`, `CODECOPY`, `MCOPY`, `LOG`, `RETURN`, KECCAK256 range-read, etc.) goes through memory-expansion helpers but not through these three opcodes. That makes this family the narrowest surface covered so far: 3-byte stack, one-word I/O, no host interaction, no state. The divergence surfaces are correspondingly narrow: (1) u256→u64 offset decoding (same variety as BLOCKHASH #71), (2) LSB extraction conventions for MSTORE8 (five different byte-access idioms, all observationally equivalent for the spec), (3) memory-expansion arithmetic ceiling-word rounding.

## Surfaces audited

1. **Opcode introductions.** All three active since Frontier. No changes in any subsequent hard fork through Prague.
2. **Stack shapes.** MLOAD: 1-in-1-out. MSTORE/MSTORE8: 2-in-0-out.
3. **Static gas 3 (`VeryLow` / `GasFastestStep`).** Same constant for all three since Frontier.
4. **Memory expansion:**
   - MLOAD → expand to `offset + 32` (rounded up to word boundary).
   - MSTORE → expand to `offset + 32` (rounded up to word boundary).
   - MSTORE8 → expand to `offset + 1` (rounded up to word boundary). **Critical:** +1 byte still rounds to the next 32-byte boundary, so writing at offset 0 expands memory to 32, writing at offset 31 expands to 32, writing at offset 32 expands to 64.
5. **Offset decoding.** Each client handles u256 offsets >u64::MAX differently (saturation vs halt), but this is observationally equivalent when coupled with the memory-expansion-overflow check (any offset that doesn't fit in u64 blows gas before reaching the opcode body).
6. **Stack-underflow behavior.** Each client halts with its stack-underflow error class. Base gas 3 charging order varies (some charge before pop, some after) — observationally equivalent under frame-level all-gas-burn.
7. **Memory auto-zero-fill on expansion.** Newly expanded memory is zero-initialized in all six clients. MLOAD from never-written memory returns 32 zero bytes.
8. **Big-endian 32-byte word semantics for MSTORE.** The 256-bit stack value is stored in big-endian order (most significant byte at `offset`, least significant at `offset+31`).
9. **MSTORE8 LSB extraction.** The EVM spec says MSTORE8 writes `value mod 256`. Each client extracts the LSB via different primitives — six different encodings, all correct.
10. **Overlap between MSTORE8 writes.** Each MSTORE8 touches exactly 1 byte; memory expansion accumulates correctly across sequential writes.
11. **Memory max size.** All six clients cap memory expansion at ~32 MB before gas explodes past any realistic frame budget. No hard cap; OOG is the implicit limit.

## Per-client base-gas and memory-model constants

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Base gas | `params.GasFastestStep = 3` | gas params `VERY_LOW = 3` | `params.GasFastestStep = 3` | `GasCostOf.VeryLow = 3` | `getVeryLowTierGasCost = 3` | `gas_cost::MLOAD/MSTORE/MSTORE8 = 3` |
| Word rounding | `toWordSize(n) = (n+31)/32` | `num_words(n)` | `toWordSize` | `EvmCalculations.Div32Ceiling` | internal `memoryExpansionGasCost` | `ceil_div32` inside `calculate_memory_size` |
| Memory-gas formula | `words² / 512 + 3·words` | same | same | same | same | same |

Source pointers (concise — all gas is `3 + memory_expansion`; no client deviates from this):

- **geth:** `core/vm/instructions.go:499-516`
  - `opMload`: peek top, `v.SetBytes(Memory.GetPtr(v.Uint64(), 32))` — in-place stack edit.
  - `opMstore`: pop offset, pop val (`uint256.Int`), `Memory.Set32(mStart.Uint64(), &val)` — big-endian 32-byte store.
  - `opMstore8`: pop offset, pop val, `Memory.store[off.Uint64()] = byte(val.Uint64())` — direct slice write. `byte(val.Uint64())` takes LSB of u64, which equals LSB of the u256 (mod 2^8). Memory bounds are guaranteed by the preceding memory-expansion gas phase.
  - Gas: `gas_table.go` — `memoryGasCost` + constant 3. Dynamic gas returns memory-gas; constant gas adds 3.
  - Memory-size function: `memory_table.go:39-49` — `memoryMLoad`/`memoryMStore`/`memoryMStore8` compute the new memory size as `offset + 32` / `offset + 1`.

- **erigon:** `execution/vm/instructions.go:760-788` — byte-for-byte equivalent to geth's implementation. Same `Memory.Set32` / `Memory.store[...]` / `Memory.GetPtr`. Differences: separate memory-size table, but identical math.

- **besu:** three operation files (see Read output above):
  - `MLoadOperation.java`: pop offset (`clampedToLong` → long), compute `mLoadOperationGasCost(frame, location)`, gas-check, `readMutableMemory(location, 32, true).copy()` — the `true` enables auto-expansion, and `.copy()` materializes bytes to push. Pushes via `pushStackItem(value)`.
  - `MStoreOperation.java`: pop offset (`clampedToLong`), pop value (raw `Bytes`), gas-check, `writeMemoryRightAligned(location, 32, value, true)` — right-aligned (big-endian) 32-byte store.
  - `MStore8Operation.java`: pop offset (`clampedToLong`), pop value (raw `Bytes`), `theByte = (value.size() > 0) ? value.get(value.size() - 1) : 0` — takes the last byte of the Bytes representation (the LSB in big-endian). Zero-byte value produces 0 as expected. Gas-check, `writeMemory(location, theByte, true)`.

- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs`:
  - `InstructionMLoad` (line 236-): `Consume(VeryLow)`; `PopUInt256(out result)`; `UpdateMemoryCost(ref gas, in result, in BigInt32, vmState)` — this is the memory-expansion gas charge; `TryLoadSpan(in result, out bytes)` — reads 32 bytes; pushes via `PushBytes<TTracingInst>(bytes)`.
  - `InstructionMStore` (line 143-): `Consume(VeryLow)`; `PopUInt256(out offset)`; `PopWord256()` returns a direct span into the stack buffer — no intermediate UInt256 conversion; `UpdateMemoryCost(BigInt32)`; `TrySaveWord`.
  - `InstructionMStore8` (line 189-): `Consume(VeryLow)`; `PopUInt256(out offset)`; `PopByte()` — specialized: `Unsafe.Add(ref bytes, WordSize - sizeof(byte))` reads byte at offset 31 (the LSB in big-endian stack representation); `UpdateMemoryCost(UInt256.One)`; `TrySaveByte`.

- **revm:** `crates/interpreter/src/instructions/memory.rs:11-40`:
  - `mload`: `popn_top!([], top)` (peek); `as_usize_or_fail!(top)` — fails on overflow → halt; `resize_memory!(offset, 32)` — charges mem-expansion gas; `*top = U256::try_from_be_slice(memory.slice_len(offset, 32))` (in-place stack edit).
  - `mstore`: `popn!([offset, value])`; `as_usize_or_fail!(offset)`; `resize_memory!(offset, 32)`; `memory.set(offset, &value.to_be_bytes::<32>())`.
  - `mstore8`: `popn!([offset, value])`; `as_usize_or_fail!(offset)`; `resize_memory!(offset, 1)`; `memory.set(offset, &[value.byte(0)])`. **`value.byte(0)`** on alloy's `U256` returns the LSB (the spec defines `byte(n)` as the n-th byte in little-endian, so byte(0) = least significant).
  - Base gas 3 is charged by the outer dispatch loop before entering the function.

- **ethrex:** `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:79-144`:
  - `OpMLoadHandler::eval` (line 79): `u256_to_usize(stack.pop1()?)?` — fails on overflow with `VMError`; `increase_consumed_gas(gas_cost::mload(calculate_memory_size(offset, 32), memory.len()))` — combined base 3 + mem-expansion; `memory.load_word(offset)` reads 32 bytes; push.
  - `OpMStoreHandler::eval` (line 99): `[offset, value] = *stack.pop()?`; optional debug hook; `u256_to_usize(offset)?`; gas charge; `memory.store_word(offset, value)`.
  - `OpMStore8Handler::eval` (line 124): `[offset, value] = *stack.pop()?`; `u256_to_usize(offset)?`; `value.byte(0)` — alloy U256 convention (LSB); `gas_cost::mstore8(calculate_memory_size(offset, 1), memory.len())`; `memory.store_data(offset, &[byte])`.

## MSTORE8 LSB-extraction matrix (observational equivalence)

Let `v` be a u256 stack value. MSTORE8 must store `v mod 256`.

| Client | Encoding | Maps to | Notes |
| --- | --- | --- | --- |
| geth    | `byte(val.Uint64())` | `val.Uint64() & 0xff` → LSB of 64-bit slice → LSB of u256 | holohedral-safe |
| erigon  | `byte(val.Uint64())` | same | same |
| besu    | `value.get(value.size() - 1)` | last byte of big-endian Bytes → LSB | handles size 0 edge via `?:` |
| nethermind | `stack.PopByte()` → `Unsafe.Add(ref bytes, 31)` | 32nd byte of big-endian stack word → LSB | works directly on stack buffer |
| revm    | `value.byte(0)` | alloy U256 `byte(0)` = byte at LE index 0 = LSB | checked |
| ethrex  | `value.byte(0)` | same as revm | checked |

All six return the same byte for any u256 `v`. Edge cases:
- `v = 0`: all six produce 0.
- `v = 2^256 - 1`: all six produce 0xff.
- `v = 0x100`: all six produce 0x00.
- `v = 0x1234567890abcdef`: all six produce 0xef.
- `v` built from a 2-byte PUSH2 (stack value has only 2 low bytes set): all six produce the low byte.

**Besu's `value.size() == 0` guard** is defensive — in practice the stack always yields a full 32-byte value, but the guard handles a hypothetical empty-Bytes input without segfaulting.

## Offset-overflow handling (u256 > u64::MAX)

Same variety of strategies as in item #71 BLOCKHASH, all observationally equivalent:

- **geth/erigon:** `memory_table.go` memory-size function computes `calcMemSize64WithUint(offset, 32)`, which returns `(0, true)` — overflow flag → gas function returns `ErrGasUintOverflow` → halt with OOG. The opcode body never runs.
- **besu:** `clampedToLong` returns `Long.MAX_VALUE` on overflow → `mLoadOperationGasCost(frame, Long.MAX_VALUE)` explodes gas → insufficient → halt.
- **nethermind:** `UpdateMemoryCost` returns `false` on overflow → halt. Opcode body never writes memory.
- **revm:** `as_usize_or_fail!` halts immediately on u256>usize::MAX (on 64-bit platforms usize==u64) before any memory work.
- **ethrex:** `u256_to_usize` returns `Err` on overflow → propagates as VMError.

All six halt on offset >= 2^64. Observationally equivalent.

## Memory-expansion ceiling-word details (MSTORE8 edge)

| offset | `new_bytes = offset + 1` | words_rounded_up | memory size after |
| :-: | :-: | :-: | :-: |
| 0 | 1 | 1 | 32 |
| 31 | 32 | 1 | 32 |
| 32 | 33 | 2 | 64 |
| 63 | 64 | 2 | 64 |
| 64 | 65 | 3 | 96 |

All six clients compute this identically. Common bugs avoided:
- Using `(offset + 1) / 32` (floor) instead of `(offset + 32) / 32` (ceil) — would under-count by 1 word for offsets that land on exact word boundaries.
- Using `offset + 32` regardless of access width (would over-charge MSTORE8 by up to 31 bytes worth of expansion).

Confirmed correct in all six via direct code inspection:
- geth: `calcMemSize64WithUint(offset, 1)` for MSTORE8, `calcMemSize64WithUint(offset, 32)` for MLOAD/MSTORE.
- revm: `resize_memory!(offset, 1)` vs `resize_memory!(offset, 32)`.
- besu: `mStore8OperationGasCost` vs `mLoadOperationGasCost`/`mStoreOperationGasCost`.
- nethermind: `UpdateMemoryCost(..., UInt256.One, ...)` vs `UpdateMemoryCost(..., BigInt32, ...)`.
- ethrex: `calculate_memory_size(offset, 1)` vs `calculate_memory_size(offset, 32)`.

## Fuzzing vectors

### MLOAD (L1-L8)
- **L1.** Fresh memory MLOAD(0) → 32 zero bytes, memory expands to 32.
- **L2.** MLOAD(0) after MSTORE(0, value) → returns value.
- **L3.** MLOAD(16) after MSTORE(0, A) MSTORE(32, B) — straddles two words. Returns bytes 16..47 = (low 16 of A) || (high 16 of B).
- **L4.** MLOAD(31) after MSTORE(0, A) MSTORE(32, B) — straddles word boundary by 1 byte.
- **L5.** MLOAD(u64::MAX - 31) — memory expansion overflow check.
- **L6.** MLOAD(2^64) — halt via offset-overflow.
- **L7.** MLOAD with gas = exactly 3 (base) but offset=0 and no prior memory — must also pay memory-expansion gas for 32 bytes → OOG.
- **L8.** MLOAD at offset > current memory size — expands memory, returns zeros for newly-created region.

### MSTORE (S1-S7)
- **S1.** MSTORE(0, 0xff...ff) — memory bytes 0..31 = `0xff * 32`.
- **S2.** MSTORE(32, v) — memory word at offset 32 = v, memory size = 64.
- **S3.** MSTORE(1, v) — unaligned write, memory expands to 64 (since offset+32 = 33 rounds to 64).
- **S4.** MSTORE(31, v) — straddles word boundary, memory = 64.
- **S5.** MSTORE(u64::MAX - 10, v) — memory expansion overflow.
- **S6.** MSTORE(2^64, v) — halt.
- **S7.** MSTORE then MLOAD at same offset — roundtrip preserves value.

### MSTORE8 (B1-B10) — LSB extraction surface
- **B1.** MSTORE8(0, 0xab) — memory[0] = 0xab, memory size = 32.
- **B2.** MSTORE8(0, 0x123456) — memory[0] = 0x56 (LSB), memory size = 32.
- **B3.** MSTORE8(0, 2^256 - 1) — memory[0] = 0xff, memory size = 32.
- **B4.** MSTORE8(0, 0x100) — memory[0] = 0x00.
- **B5.** MSTORE8(32, 0xab) — memory size expands to 64.
- **B6.** MSTORE8(31, 0xab) — memory[31] = 0xab, memory size still 32 (no expansion needed past 32 because +1 byte fits in first word).
- **B7.** MSTORE8(63, 0xab) — memory[63] = 0xab, memory size = 64.
- **B8.** Sequential MSTORE8 calls filling bytes 0..31 — each charges base 3 + (possibly 0) expansion; total gas = 32·3 (base) + one-time 3-gas for the initial expansion to 32.
- **B9.** MSTORE8(0, v) MSTORE8(1, w) MLOAD(0) — returns `(v<<248) | (w<<240)` (with zeros in the rest). Confirms byte-level write interleaves correctly with word-level read.
- **B10.** MSTORE8(0, (stack_value from PUSH2 0xabcd)) — memory[0] = 0xcd. Confirms PUSH2 semantics: stack value = 0x00...00abcd (big-endian), LSB is 0xcd.

### Priority vectors (highest bug-yield)
- **P1 (MSTORE8 LSB).** `MSTORE8(0, 0x1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef)`. All six must produce byte 0xef. A client that took the leftmost byte (MSB) instead of the rightmost would write 0x12. revm/ethrex's `value.byte(0)` and geth/erigon's `byte(val.Uint64())` and besu's `value.get(value.size()-1)` and nethermind's `PopByte` all correctly return 0xef; covered by direct inspection.
- **P2 (MSTORE8 on zero-initialized Bytes).** `MSTORE8(0, 0)` after pushing 0 onto the stack — besu's `(value.size() > 0) ? get(size-1) : 0` short-circuit protects against an empty-Bytes input; the other clients never see an empty value because the stack always materializes 32 bytes. Equivalent in all six.
- **P3 (Memory-expansion at offset exactly 2^32).** This would overflow gas calculation in any client using 32-bit arithmetic; all six use 64-bit+ and halt via the standard overflow-to-halt path. Confirmed.
- **P4 (Adjacent MSTORE/MLOAD ordering).** `MSTORE(0, v); MLOAD(32)` — the MLOAD reads a word at offset 32, which is *different* from the just-stored word at offset 0. Memory has been expanded to 64 by the MLOAD (since it needs bytes 32..63), and those bytes are zero. Result: `MLOAD(32) = 0`. A client that aliased word indices (treating offset 32 as "second word after offset 0") could still be correct, but a client that confused word-aligned offsets could fail.
- **P5 (Offset-saturation divergence with MSTORE8).** `MSTORE8(2^64, value)` — all six halt. But `MSTORE8(2^63, value)`? On 32-bit platforms this would overflow `usize`, but all six clients assume 64-bit usize/long. Halting via the offset-overflow path. Confirmed for all six.

## Summary

No divergence expected. The memory-primitives family is the narrowest audited surface so far: three opcodes, uniform gas formula `3 + memory_expansion`, identical semantics across all six clients at Prague. Five different LSB-extraction idioms for MSTORE8 are observationally equivalent. Memory-expansion ceiling-word rounding is correct in all six — confirmed by inspection of each client's size-computing function. Offset-overflow handling is uniform (halt).

Priority fuzzing vectors: **P1** (MSTORE8 LSB on a value with distinct high/low bytes), **P2** (MSTORE8 on a zero-padded Bytes), **P4** (MLOAD after MSTORE at a non-overlapping offset). Full coverage of this family is achievable with ~25 focused tests.
