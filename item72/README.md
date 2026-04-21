# Item #72 — CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the four word-copy opcodes that share the same gas formula `3 + 3·ceil(len/32) + memory_expansion` but differ in source, source-bounds semantics, and overlap semantics:

| Opcode | Hex | Source | Bounds on source | Zero-pad past end? |
| --- | --- | --- | --- | --- |
| CALLDATACOPY  | 0x37 | `frame.input` (tx calldata or call args) | unbounded u256 offset saturates | yes |
| CODECOPY      | 0x39 | `frame.code` (executing bytecode) | unbounded u256 offset saturates | yes |
| RETURNDATACOPY | 0x3E | child frame's last return buffer | **strict**: `src + len > returndata.len` halts | no — halt on overrun |
| MCOPY         | 0x5E | current frame's memory (same as dest) | none (reads whatever is in memory, which zero-pads when out of expanded region) | yes via memory auto-zero-fill |

(EXTCODECOPY, opcode 0x3C, is the fifth member of the word-copy family and was audited separately in item #66 together with EXTCODESIZE/EXTCODEHASH/BALANCE.)

All six clients agree on semantics. The primary divergence surfaces are:
- **RETURNDATACOPY bounds-check vs gas-charge ordering** (besu checks bounds first for 0 gas on failure; others charge gas first). Observationally equivalent under frame-level all-gas-burn on halt.
- **u256→u64 saturation strategy for source offset** (same variety as item #71 BLOCKHASH).
- **MCOPY memory-expansion** `max(dst, src) + len` vs separate dst and src expansions — all six agree on `max(dst, src)+len`.

## Surfaces audited

1. **Opcode introductions.** CALLDATACOPY/CODECOPY at Frontier. RETURNDATACOPY at Byzantium (EIP-211). MCOPY at Cancun (EIP-5656). All four active at Prague.
2. **Stack pop order.** Three items; for CALLDATACOPY/CODECOPY/RETURNDATACOPY: `(destOffset, srcOffset, len)`. For MCOPY: `(destOffset, srcOffset, len)` — same shape. No outputs.
3. **Base gas 3 (`VeryLow` / `GasFastestStep`).** Same constant since Frontier.
4. **Per-word gas 3 (`CopyGas` / `VERY_LOW` / `Memory`).** `3 × ceil(len/32)`. Applied to the source `len`, not to the source offset or destination offset.
5. **Memory expansion.** Destination region `[destOffset, destOffset+len)` must fit in memory. For MCOPY, both source and destination regions matter — all six clients use `max(dst, src)+len` as the effective expansion window.
6. **Source-offset decoding.** For CALLDATACOPY/CODECOPY, an overflowing u256 source offset is saturated to `u64::MAX` (or `usize::MAX`), which then reads past the end and zero-fills. For RETURNDATACOPY, overflow is a halt trigger (the strict bounds check rejects it).
7. **Source read with zero-pad past end.** CALLDATACOPY/CODECOPY/MCOPY quietly zero-fill the region beyond the source's effective end. No client throws on past-end reads for these three.
8. **RETURNDATACOPY strict bounds.** If `srcOffset + len > returnDataBuffer.len`, halt. Handled variously as: `ErrReturnDataOutOfBounds` (geth/erigon), `OutOfOffset` (revm), `INVALID_RETURN_DATA_BUFFER_ACCESS` (besu), `AccessViolation` (nethermind), `ExceptionalHalt::OutOfBounds` (ethrex).
9. **Overflow on `srcOffset + len`.** u256 addition can overflow; must be detected before the bounds comparison. geth uses `end.Add` then `Uint64WithOverflow`; erigon uses explicit `AddOverflow`; besu uses `Math.addExact` in a try/catch; nethermind uses `UInt256.AddOverflow`; revm uses `saturating_add` (which doesn't overflow but still produces the right comparison because `usize::MAX > any buffer length`); ethrex uses `src_offset + len` after both have been sized down to `usize` inside the bounds check.
10. **`len == 0` fast-path.** All six skip the copy entirely when `len == 0`. Memory is NOT expanded; destination offset is not decoded. Matches KECCAK256 / CALLDATACOPY / LOG behavior (item #68, #67).
11. **Bounds-check vs gas-charge ordering for RETURNDATACOPY.** besu alone does the bounds check before charging any gas — an out-of-bounds RETURNDATACOPY costs 0 gas on the bounds-failure path. Others charge constant gas + per-word gas first, then check. Observationally equivalent because any EVM halt consumes all remaining frame gas anyway.

## Per-client gas and constant mapping

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Base | `params.GasFastestStep = 3` | `VERY_LOW = 3` | `params.GasFastestStep = 3` | `GasCostOf.VeryLow = 3` | `getVeryLowTierGasCost = 3` | `VERY_LOW = 3` |
| Per word | `params.CopyGas = 3` | `COPY = 3` | `params.CopyGas = 3` | `GasCostOf.Memory = 3` | via `dataCopyOperationGasCost` | `COPY = 3` |
| Memory ceiling-word | `toWordSize(n)` | `memory::num_words` | `toWordSize` | `EvmCalculations.Div32Ceiling` | internal to gas-calculator | `ceil_div32` in `calculate_memory_size` |

Source pointers:

- **geth:**
  - `core/vm/instructions.go:296-312` (`opCallDataCopy`: pop 3; overflow→`math.MaxUint64`; `getData(Input, dataOffset64, length64)` returns zero-padded slice; `Memory.Set` writes).
  - `core/vm/instructions.go:319-339` (`opReturnDataCopy`: pop 3; `offset64, overflow = dataOffset.Uint64WithOverflow` → overflow halts `ErrReturnDataOutOfBounds`; `end.Add(&dataOffset, &length)` then `end.Uint64WithOverflow` → overflow or `end64 > len(returnData)` halts; `Memory.Set` writes from buffer).
  - `core/vm/instructions.go:352-366` (`opCodeCopy`: pop 3; overflow→`math.MaxUint64`; `getData(Contract.Code, offset, length)` zero-pads; `Memory.Set` writes).
  - `core/vm/eips.go:265-275` (`opMcopy`: pop 3; direct `Memory.Copy(dst, src, length)` which handles overlap).
  - `core/vm/gas_table.go:59-97` (`memoryCopierGas` factory: `memoryGasCost` for expansion, then `toWordSize(words) × CopyGas`, `SafeMul`/`SafeAdd` for u64 overflow checks. The `stackpos=2` argument tells it where to find the length stack item — same slot for CALLDATACOPY/CODECOPY/MCOPY/RETURNDATACOPY; `stackpos=3` for EXTCODECOPY).
- **erigon:**
  - `execution/vm/instructions.go:457-471` (`opCallDataCopy`: same shape as geth; `Memory.SetFromData`).
  - `execution/vm/instructions.go:492-515` (`opReturnDataCopy`: `Uint64WithOverflow` for offset; `end.AddOverflow` for explicit overflow check; then `end64 > len(returnData)` → `ErrReturnDataOutOfBounds`). Note the explicit `AddOverflow` distinct from geth's `end.Add`+separate overflow check.
  - `execution/vm/instructions.go:565-577` (`opCodeCopy`).
  - `execution/vm/eips.go:299-310` (`opMcopy`).
- **besu:** four separate files in `evm/src/main/java/org/hyperledger/besu/evm/operation/`:
  - `CallDataCopyOperation.java`: pop 3 with `clampedToLong`; compute `cost = dataCopyOperationGasCost(frame, memOffset, numBytes)`; gas check; `numBytes == 0` short-circuit (skip writeMemory); else `frame.writeMemory(memOffset, sourceOffset, numBytes, callData, true)` — the last boolean enables zero-padding past end.
  - `CodeCopyOperation.java`: same shape.
  - `ReturnDataCopyOperation.java`: **bounds check BEFORE gas**: `Math.addExact(sourceOffset, numBytes)` in try/catch → `OUT_OF_BOUNDS` (0 gas); if `end > returnDataLength` → `INVALID_RETURN_DATA_BUFFER_ACCESS` (0 gas). Only after bounds pass does it compute cost + check gas → write.
  - `MCopyOperation.java`: `cost = dataCopyOperationGasCost(frame, Math.max(src, dst), length)` (takes the max of the two offsets for expansion); gas check; `frame.copyMemory(dst, src, length, true)`.
- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs`:
  - `InstructionCodeCopy<TGasPolicy, TOpCodeCopy, TTracingInst>` (line 54): generic over source — `TOpCodeCopy::GetCode(vm)` returns the byte span. Pop 3, `ConsumeDataCopyGas` (base + per-word), then if `len != 0` → `UpdateMemoryCost`, `SliceWithZeroPadding`, `Memory.TrySave`. The generic dispatch instantiates `OpCallDataCopy` (returns `InputData.Span`) or `OpCodeCopy` (returns `CodeInfo.CodeSpan`).
  - `InstructionReturnDataCopy` (line 125): pop 3; `ConsumeDataCopyGas` FIRST; then `UInt256.AddOverflow(size, sourceOffset, out result) || result > returnDataBuffer.Length` → `AccessViolation`; else memory expansion + copy.
  - MCOPY lives at `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs` (InstructionMCopy). Charges base + per-word gas, then `max(dst, src)+len` memory expansion.
- **revm:**
  - `crates/interpreter/src/instructions/system.rs:79-101` (`codecopy`: pop 3; `copy_cost_and_memory_resize` handles base+word+memory in one call; `set_data(mem_offset, code_offset, len, bytecode_slice())` — auto zero-pads past end).
  - `crates/interpreter/src/instructions/system.rs:160-191` (`calldatacopy`: pop 3; `copy_cost_and_memory_resize`; branches on `CallInput::Bytes` (owned) vs `CallInput::SharedBuffer` (zero-copy from parent). Zero-pad via `set_data`).
  - `crates/interpreter/src/instructions/system.rs:203-235` (`returndatacopy`: `check!(BYZANTIUM)`; pop 3; `len = as_usize_or_fail`; `data_offset = as_usize_saturated`; **bounds check BEFORE gas** — `data_end = data_offset.saturating_add(len)`; if `data_end > buffer.len()` → `OutOfOffset` halt; then `copy_cost_and_memory_resize`; then `set_data`). Same ordering as besu.
  - `crates/interpreter/src/instructions/memory.rs:55-82` (`mcopy`: `check!(CANCUN)`; pop 3; `len = as_usize_or_fail`; `mcopy_cost(len)` (base + per-word); if `len == 0` early return; then `dst`/`src = as_usize_or_fail`; `resize_memory` with `max(dst, src)` and `len`; `memory.copy(dst, src, len)` handles overlap).
- **ethrex:** `crates/vm/levm/src/opcode_handlers/environment.rs`:
  - `OpCallDataCopyHandler::eval` (line 190): pop 3 as `[dst, src, len]`; `size_offset_to_usize(len, dst)` checks overflow; `src = u256_to_usize(src).unwrap_or(usize::MAX)`; charge via `gas_cost::calldatacopy(mem_size, mem_len, len)`; if `len > 0` → slice calldata, `store_data`, and if data is shorter than `len` → `store_zeros` for the padding. **Explicit two-phase copy+pad** rather than library-level zero-pad.
  - `OpCodeCopyHandler::eval` (line 246): identical shape, source is `bytecode.bytecode`.
  - `OpReturnDataCopyHandler::eval` (line 415): pop 3; `size_offset_to_usize` for len; `src = u256_to_usize(src)?` — note this uses `?` not `unwrap_or(MAX)`, so u64-overflow is a halt trigger here (vs saturation for calldata); charge gas; then **bounds check AFTER gas**: `if src_offset + len > sub_return_data.len() { halt OutOfBounds }`; then copy-with-zeros.
  - `OpMCopyHandler::eval` at `stack_memory_storage_flow.rs:147-168`: pop 3; `size_offset_to_usize(len, dst)` + `u256_to_usize(src).unwrap_or(MAX)`; `calculate_memory_size(src.max(dst), len)`; `gas_cost::mcopy(mem_size, mem_len, len)`; `memory.copy_within(src, dst, len)` (handles overlap).

## Semantic comparison (by case)

Let `C` be the source (calldata / code / memory), `|C|` its length, `R` the return-data buffer (or empty at tx start / after non-REVERT halt).

### CALLDATACOPY / CODECOPY (src-bounded + zero-pad)

For any `srcOffset ∈ [0, u256::MAX]` and `len > 0`:

| Case | Behavior |
| --- | --- |
| `srcOffset + len <= |C|` | copy `C[srcOffset..srcOffset+len]` into memory |
| `srcOffset <= |C| < srcOffset + len` | copy `C[srcOffset..|C|]` then zero-fill the remainder |
| `srcOffset > |C|` (including overflow) | zero-fill all `len` bytes of destination |

All six clients produce the same byte-level state. The overflow-to-saturation differs in encoding but not in result:
- geth/erigon: `Uint64WithOverflow` → `math.MaxUint64` → `getData` returns empty (via slice `>=len(C)`) → zero-fill.
- besu: `clampedToLong` returns `Long.MAX_VALUE` on overflow → `writeMemory` zero-fills (since sourceOffset past end).
- nethermind: `SliceWithZeroPadding(sourceOffset UInt256, len)` handles the u256 internally; if `sourceOffset > code.Length`, returns all-zero.
- revm: `as_usize_saturated` → `usize::MAX` → `set_data` with `code_offset = usize::MAX` → zero-fill.
- ethrex: `u256_to_usize(src).unwrap_or(usize::MAX)` → same path.

### RETURNDATACOPY (strict bounds)

For `srcOffset + len > |R|` (any overflow, end > buffer length, or direct overrun):

| Client | Accounting before halt | Halt reason |
| --- | --- | --- |
| geth | constant 3 + per-word 3·ceil(len/32) + mem-expansion **charged** | `ErrReturnDataOutOfBounds` |
| erigon | same | `ErrReturnDataOutOfBounds` |
| nethermind | `ConsumeDataCopyGas` **charged** | `AccessViolation` |
| revm | **no gas charged for copy** — bounds check precedes `copy_cost_and_memory_resize` | `OutOfOffset` |
| besu | **no gas charged for copy** — bounds check precedes gas check | `OUT_OF_BOUNDS` or `INVALID_RETURN_DATA_BUFFER_ACCESS` |
| ethrex | constant 3 + per-word 3·ceil(len/32) + mem-expansion **charged** | `ExceptionalHalt::OutOfBounds` |

**Observational equivalence:** Under the EVM's frame-level "halt consumes all remaining gas" invariant, the parent frame observes the same post-call state regardless of whether the child charged `3 + 3·w` or `0` before halting — the child's remaining gas is burned either way. Within the failing frame, all state changes are rolled back via snapshot on the parent's CALL wrapper. So divergent internal accounting is not externally visible.

### MCOPY (in-place, overlap-safe)

For `len > 0`:
- All six clients expand memory to `max(dst, src) + len` (rounded up to word boundary).
- All six correctly handle overlap — the underlying primitive is `memmove`-equivalent (not `memcpy`). In geth `Memory.Copy` is implemented with `copy(m.store[dst:], m.store[src:src+len])` where Go's `copy` is defined to work correctly for overlapping slices in the `dst < src` case; the `dst > src` case is handled by backward-copy internally. Similarly, revm uses `memmove`, besu uses `MutableBytes.copy` (safe), ethrex uses `Vec::copy_within` (memmove), nethermind uses `Span.CopyTo` on the same buffer with careful ordering.

### `len == 0` special case for all four opcodes

All six clients: no memory expansion, no bounds check (even for RETURNDATACOPY — geth/erigon: `length.Uint64() == 0` → `Memory.Set(offset, 0, ...)` is a no-op, but the bounds check still runs against `end = srcOffset + 0 = srcOffset`; if srcOffset overflows or `srcOffset > |R|`, halt. Wait — this IS a subtle divergence surface. Let me verify):

**Refined RETURNDATACOPY `len == 0` with `srcOffset > |R|`:**

- geth: `offset64, overflow = dataOffset.Uint64WithOverflow`; if overflow → halt. else `end.Add(&dataOffset, &length)` where length=0 → end==dataOffset; `end.Uint64WithOverflow` — no new overflow; `end64 > len(returnData)` → if `dataOffset > |R|` → **halt**. So RETURNDATACOPY with `len=0` and `srcOffset=u64::MAX` with `|R|=10` halts.
- erigon: same — `end.AddOverflow(&dataOffset, &length)` with length=0 won't overflow; `end64 > len(returnData)` same halt.
- besu: `Math.addExact(sourceOffset, 0) = sourceOffset`; `end > returnDataLength` → halt.
- nethermind: `UInt256.AddOverflow(0, sourceOffset, out result)` = no overflow, result=sourceOffset; `result > returnDataBuffer.Length` → `AccessViolation` halt.
- revm: `data_end = data_offset.saturating_add(0) = data_offset`; `data_end > buffer.len()` → halt. Same behavior.
- ethrex: `src_offset + len > sub_return_data.len()` with `len=0` → `src_offset > len` → halt.

**All six halt on `RETURNDATACOPY(dst, srcOffset, 0)` when `srcOffset > |R|`.** This is actually spec-correct behavior (EIP-211: the strict bounds check applies regardless of len). No divergence.

**`CALLDATACOPY/CODECOPY/MCOPY` with `len == 0`:** all clients skip everything, regardless of offsets. No halt even if srcOffset is u256::MAX. Matches spec.

## Fuzzing vectors

### CALLDATACOPY (C1-C8)
- **C1.** Zero-length: `CALLDATACOPY(dst=0, src=0, len=0)` — no-op, no gas beyond 3, no memory expansion.
- **C2.** Full copy: `CALLDATACOPY(dst=0, src=0, len=|calldata|)`.
- **C3.** Past-end read: `CALLDATACOPY(dst=0, src=|calldata|-10, len=32)` — 10 bytes from calldata, 22 bytes zero.
- **C4.** Fully past-end: `CALLDATACOPY(dst=0, src=|calldata|+1000, len=32)` — 32 bytes of zero.
- **C5.** Overflow source: `CALLDATACOPY(dst=0, src=u256::MAX, len=32)` — 32 bytes of zero (saturation).
- **C6.** Large `len` triggering OOG: `CALLDATACOPY(dst=0, src=0, len=2^32)` — word count blows up gas.
- **C7.** `len = 32, dst = u64::MAX - 16` — memory expansion overflow → OOG.
- **C8.** `CALLDATACOPY` inside a `DELEGATECALL` frame — calldata is the parent's calldata forwarded; same data read.

### CODECOPY (K1-K5)
- **K1.** Zero-length: no-op.
- **K2.** Full copy: `CODECOPY(dst=0, src=0, len=|code|)`.
- **K3.** Past-end: zero-pad.
- **K4.** During CREATE init-code (executing code is the init-code, not yet deployed): CODECOPY reads init-code bytes.
- **K5.** After EIP-7702 delegation: executing code for a delegated EOA is the *designator* code, not the delegated-to's code. CODECOPY reads the designator (the 23-byte `0xef0100 || address`). Distinct from EXTCODECOPY which reads the target.

### RETURNDATACOPY (R1-R10) — highest divergence risk
- **R1.** Zero-length, empty buffer: `RETURNDATACOPY(dst=0, src=0, len=0)` after tx-start — should succeed (buffer.len == 0, srcOffset == 0, `0 > 0` is false).
- **R2.** Zero-length with out-of-bounds src: `RETURNDATACOPY(dst=0, src=1, len=0)` with empty buffer → **halt** in all six. (The `src > buf.len` check still fires.)
- **R3.** Zero-length with u64::MAX src: `RETURNDATACOPY(dst=0, src=u64::MAX, len=0)` → halt. (Confirms overflow and bounds apply to `len=0`.)
- **R4.** Exact-fit: `RETURNDATACOPY(dst=0, src=0, len=|R|)` — succeed.
- **R5.** One-byte overrun: `RETURNDATACOPY(dst=0, src=0, len=|R|+1)` → halt.
- **R6.** Mid-buffer: `RETURNDATACOPY(dst=0, src=|R|/2, len=|R|/2)` — succeed.
- **R7.** src + len overflow: `RETURNDATACOPY(dst=0, src=u64::MAX - 10, len=20)` → halt via overflow detection.
- **R8.** src = u256::MAX, len = 0: halt. Exercises each client's u256→u64 narrowing on the bounds path.
- **R9.** Buffer from REVERT: a REVERT in a child frame populates the parent's return buffer with the revert data; RETURNDATACOPY must read it.
- **R10.** Buffer from CALL to precompile: BN254 ecAdd produces 64 bytes of return data; `RETURNDATACOPY(dst=0, src=0, len=64)` reads it.

### MCOPY (M1-M7)
- **M1.** Zero-length: no-op.
- **M2.** Disjoint forward copy: `dst=0, src=64, len=32` — expand to 96, copy 32 bytes.
- **M3.** Overlap forward: `dst=16, src=0, len=32` — overlap, memmove semantics (fill 16..47 with 0..31).
- **M4.** Overlap backward: `dst=0, src=16, len=32` — copies 16..47 into 0..31.
- **M5.** Exact overlap: `dst=src=0, len=32` — no-op semantically.
- **M6.** Large `len` triggers OOG: `dst=0, src=0, len=2^32`.
- **M7.** Memory expansion via source-dominant: `dst=0, src=2^15, len=32` — expansion is driven by src (2^15 + 32), not dst (0 + 32). All six must include src in expansion calc.

### Gas edge cases (G1-G4)
- **G1.** Exactly 3 gas, len=0: succeeds.
- **G2.** Exactly 2 gas: underflow, halt.
- **G3.** Exactly `3 + 3·ceil(len/32)` gas with dst in existing memory: succeeds.
- **G4.** One less gas than G3: OOG halt; frame burns remaining.

### Priority fuzzing vectors
- **P1 (RETURNDATACOPY bounds-ordering surface).** `RETURNDATACOPY(dst=0, src=0, len=|R|+1)` with `|R|=1024` and frame gas = exactly the memory-expansion cost to reach dst=0..1024. geth/erigon/nethermind/ethrex will OOG-fail during the gas charge (if insufficient). revm/besu will halt with bounds-failure before charging. All halt-all-gas at frame level. No observable state divergence, but the `out_of_gas` vs `invalid_returndata` distinction matters for tracing/debugging.
- **P2 (MCOPY overlap).** `MCOPY` with `dst=1, src=0, len=63` on memory initialized `[0x00, 0x01, ..., 0x3E, 0x3F, ...]`. Correct forward-overlap memmove result: bytes 1..64 become `[0x00, 0x00, 0x01, ..., 0x3E]`. A naive `memcpy` (byte-by-byte ascending) would incorrectly propagate 0x00 through the whole region. All six use memmove; a client that regressed to memcpy would diverge byte-for-byte.
- **P3 (Source offset saturation for CALLDATACOPY/CODECOPY).** `src = 2^256 - 1, len = 1` — must produce a single zero byte at dst. A client that casts u256 to u64 via truncation (instead of saturation + read-past-end zero-pad) would produce `C[u64::MAX mod something]` which is wrong.
- **P4 (EIP-7702 + CODECOPY).** From a delegated EOA, CODECOPY reads the 23-byte designator, not the delegation target. A client that followed delegation for CODECOPY (as if it were EXTCODECOPY with EIP-7702 follow) would diverge.

## Summary

No divergence expected across the six clients at Prague. All four opcodes share the same gas formula and the same `len == 0` fast-path. The primary implementation variety is in:
1. RETURNDATACOPY bounds-check ordering (besu/revm check first; others charge gas first) — observationally equivalent under frame-level all-gas-burn.
2. u256→u64 saturation strategy for source offset — five distinct encodings, all observationally equivalent (same as BLOCKHASH in item #71).
3. Overlap handling in MCOPY — all six use memmove; regression risk if any client refactored to memcpy.

Priority fuzzing vectors: **P1** (RETURNDATACOPY bounds-before-gas surface), **P2** (MCOPY overlap memmove correctness), **P3** (source-offset saturation on u256::MAX), **P4** (EIP-7702 delegation is NOT followed by CODECOPY, unlike EXTCODECOPY).
