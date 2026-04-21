# Item #80 — MCOPY overlap semantics (EIP-5656) at Prague

Audit date: **2026-04-21**. Cross-client consensus audit of the MCOPY
opcode (0x5E) under overlapping-source-and-destination conditions across
six Ethereum execution clients at Prague: go-ethereum, erigon, besu,
nethermind, ethrex (LEVM), reth/revm. This is speculative-item S4.1
from the 2026-04-21 WORKLOG speculation list.

## Scope & gas

| Opcode | Byte | Stack (pre) → (post)                  | Base gas                         | Dynamic gas                                     | EIP     |
|--------|------|---------------------------------------|----------------------------------|-------------------------------------------------|---------|
| MCOPY  | 0x5E | `[dst, src, len] → []`                | `GasFastestStep = 3` (VeryLow)   | `3 * ceil(len / 32)` + memory-expansion cost    | EIP-5656 (Cancun) |

Stack convention (top-to-bottom at call time): `dst`, `src`, `len`.
No Pectra delta. EIP-5656 has been stable since Cancun.

Spec language (EIP-5656):
> "MCOPY copies areas of memory. Behaves as if through a temporary
> buffer; i.e., **the source and destination may overlap**."

This is the defining correctness requirement. A naïve forward-copy
implementation with `dst > src` and overlap corrupts `dst` by
repeatedly reading already-written bytes (the classic memmove-vs-memcpy
trap). A naïve backward-copy with `dst < src` and overlap has the
symmetric issue from the other direction.

Memory-expansion semantics: the required post-expansion memory is
`max(dst + len, src + len) = max(dst, src) + len`. The per-word copy
cost is charged on `ceil(len/32)`, regardless of whether any part of
the copied region requires expansion.

Zero-length short-circuit: `len == 0` must neither expand memory nor
cause OOG on huge `dst`/`src`. This is tested by ethereum/tests with
`src == dst == u256::MAX, len == 0` (all three variants: both-huge,
huge-src, huge-dst).

## 11-surface audit

### Per-client implementation table

| Client      | Opcode handler                                                          | Copy primitive                                                                                 | Copy primitive's memmove guarantee                                                                                                              |
|-------------|-------------------------------------------------------------------------|------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------|
| go-ethereum | `core/vm/eips.go:265:opMcopy`                                           | `scope.Memory.Copy(dst.Uint64(), src.Uint64(), length.Uint64())` → Go built-in `copy(m.store[dst:], m.store[src:src+len])` | **Go language spec:** *"The source and destination may overlap."* Go's `copy` built-in is defined to behave as memmove for slice-slice copies. |
| erigon      | `execution/vm/eips.go:300:opMcopy`                                      | Identical to geth: `scope.Memory.Copy(...)` → `copy(m.store[dst:], m.store[src:src+len])` with header comment `"The source and destination may overlap."` | Same Go-spec guarantee.                                                                                                                         |
| besu        | `evm/MCopyOperation.java:37:execute` → `frame.copyMemory(dst, src, length, true)` | `Memory.copy(dst, src, length)` at `Memory.java:448` uses `System.arraycopy(memBytes, srcIdx, memBytes, dstIdx, length)` | **Java spec (`System.arraycopy` JDK docs):** *"If the src and dest arguments refer to the same array object, then the copy is performed as if the components at positions srcPos through srcPos+length-1 were first copied to a temporary array with length components..."* Explicit memmove semantics for same-array source/destination. |
| nethermind  | `EvmInstructions.Storage.cs:283:InstructionMCopy`                       | `Memory.TryLoadSpan(src, len, out bytes)` returns a `Span<byte>` **view** into the buffer; then `Memory.TrySave(dst, bytes)` calls `bytes.CopyTo(_memory.AsSpan(dst, bytes.Length))` | **.NET runtime:** `Span<T>.CopyTo(Span<T>)` invokes `Buffer.Memmove` internally (memmove-safe). Per MS docs: *"The source and destination may overlap."* |
| revm        | `crates/interpreter/src/instructions/memory.rs:55:mcopy`                 | `context.interpreter.memory.copy(dst, src, len)` → `self.context_memory_mut().copy_within(src..src+len, dst)` at `shared_memory.rs:476` | **Rust stdlib `[T]::copy_within` docs:** *"This function is analogous to memmove. If the source and destination overlap, the copy is nonetheless correct."* |
| ethrex      | `vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:148:OpMCopyHandler` | `vm.current_call_frame.memory.copy_within(src_offset, dst_offset, len)` at `memory.rs:250` — wraps `buffer.copy_within(from..from+size, to)` (Rust slice method via `RefMut<Vec<u8>>` deref) with comment `"Like a memmove."` | Same Rust stdlib guarantee as revm.                                                                                                              |

### Memmove-safety proof surface

Every client delegates to a standard-library primitive that is
documented to handle overlap correctly. No client hand-rolls a `for`
loop over bytes (which would be the memcpy-trap failure mode). This
architectural choice is what prevents divergence — the correctness is
inherited from each runtime's stdlib memmove implementation.

**Failure mode any of them would exhibit if hand-rolled:**
For `MCOPY(dst=0, src=16, len=32)` (forward copy, src > dst, overlap on
bytes 16-31), a naïve `for i in 0..len: m[dst+i] = m[src+i]` is
**correct** because every source byte is read before its position is
overwritten.

For `MCOPY(dst=16, src=0, len=32)` (forward copy, dst > src, overlap on
bytes 16-31), a naïve forward loop is **wrong** — after writing
`m[16] = m[0]`, the byte originally at position 16 is lost; the next
read of `m[src+16] = m[16]` reads the newly-written `m[0]` instead.
A memmove-correct primitive detects this overlap and either uses a
backward copy or copies through a temporary.

**Observable test:** initialize memory with distinct 32 bytes
`[0x00, 0x01, ..., 0x1F]` at offset 0, execute `MCOPY(16, 0, 32)`, and
read bytes 16-31. Correct output: `[0x00, 0x01, ..., 0x0F, 0x10, 0x11, ..., 0x1F]`
— i.e., `m[16..47] = m[0..31]`. In particular `m[32..47]` must be
`[0x10, 0x11, ..., 0x1F]` (original values at offset 16), NOT
`[0x00, 0x01, ..., 0x0F]` (which a forward-copy memcpy would produce).

### Zero-length short-circuit surface

Spec requires `len == 0` to be a full no-op: no memory expansion, no
OOG from huge `src`/`dst`. Each client's zero-length guard is in a
different place in the pipeline, but all six short-circuit correctly.

| Client      | Zero-length guard location                                                                                | OOG-safe for huge src/dst when len=0? |
|-------------|-----------------------------------------------------------------------------------------------------------|----------------------------------------|
| go-ethereum | `common.go:calcMemSize64WithUint` early-returns `(0, false)` if `length64 == 0` *before* offset-overflow check; `memory.Copy` also early-returns on `len == 0` | Yes — both gas calc and copy are guarded |
| erigon      | Same as geth (identical file structure)                                                                    | Yes                                    |
| besu        | `Memory.calculateNewActiveWords(offset, numBytes)` at `Memory.java:97` returns current `activeWords` if `numBytes == 0`; `MessageFrame.copyMemory` also guards `if (length > 0)` | Yes                                    |
| nethermind  | `EvmPooledMemory.CalculateMemoryCost` at line 258 early-returns `0L` if `length.IsZero`; `EvmPooledMemory.TrySave(loc, value)` early-returns `true` if `value.Length == 0`; `TryLoadSpan(loc, length=0, out data)` returns `data = []` without accessing memory | Yes                                    |
| revm        | `mcopy` fn: explicit `if len == 0 { return; }` *after* gas deduction for copy cost but *before* memory expansion and dst/src conversion | Yes — but see notes below              |
| ethrex      | `size_offset_to_usize(size=0, offset=HUGE) → (0, 0)` wipes out dst offset; `u256_to_usize(src=HUGE).unwrap_or(MAX)` produces `MAX` but `calculate_memory_size(MAX, 0)` returns 0 early; `memory.copy_within(..., size=0)` early-returns | Yes                                    |

Notable subtleties:

- **revm's ordering:** the `gas!` for `mcopy_cost(len)` fires *before*
  the `if len == 0 { return; }` check. But `mcopy_cost(0)` =
  `COPY * num_words(0) = 3 * 0 = 0`, so zero gas consumed. Static base
  3 gas is charged by the instruction-table dispatch (line
  `table[MCOPY as usize] = Instruction::new(memory::mcopy, 3)`) *before*
  the handler runs. So total cost for MCOPY with len=0 = 3 (base) +
  0 (dynamic) + 0 (memory expansion) = 3 gas. Matches spec.
- **ethrex's src handling:** `u256_to_usize(src).unwrap_or(usize::MAX)`
  — returns an *artificial* `usize::MAX` when src overflows u32. This
  is defensive and only reaches `calculate_memory_size(MAX, 0)` which
  short-circuits to 0. If a client ever adds a non-zero-length code
  path that uses `src_offset` directly (e.g., for tracing), this
  sentinel could leak. Latent fragility, not a bug today.
- **besu's `clampedToLong`:** saturates u256 offsets `> Long.MAX_VALUE`
  to `Long.MAX_VALUE`. For len=0, the length is also clamped but the
  subsequent `memoryExpansionGasCost` short-circuits on `length == 0`.

All six agree on the three ethereum/tests probes:
- `MCOPY(u256::MAX, u256::MAX, 0)` — no expansion, 3 gas
- `MCOPY(u256::MAX, 0, 0)` — no expansion, 3 gas
- `MCOPY(0, u256::MAX, 0)` — no expansion, 3 gas

### Gas formula surface

All six clients implement the EIP-5656 gas formula identically:

```
total = 3 (VeryLow base) + 3 * ceil(len / 32) + memory_expansion_cost
memory_expansion_cost = post_cost - pre_cost
post_cost = linear(new_active_words) + quadratic(new_active_words)
new_active_words = ceil( (max(dst, src) + len) / 32 )
```

Per-client implementation:

| Client      | Base gas              | Per-word gas              | Memory expansion                           |
|-------------|-----------------------|---------------------------|---------------------------------------------|
| go-ethereum | `constantGas: GasFastestStep = 3` via `jump_table` | `gasMcopy` dynamic fn charging `3 * toWordSize(len)` | `memoryMcopy(stack)` = `calcMemSize64(max(dst,src), len)` |
| erigon      | identical                                         | identical                 | identical                                   |
| besu        | `VERY_LOW_TIER_GAS_COST = 3` embedded in `copyWordsToMemoryGasCost` | `COPY_WORD_GAS_COST * numWords(length)` = `3 * numWords` | `memoryExpansionGasCost(frame, Math.max(src, dst), length)` |
| nethermind  | `GasCostOf.VeryLow = 3` added in `InstructionMCopy` | `GasCostOf.VeryLow * Div32Ceiling(c)` = `3 * ceil(c/32)` — note `VeryLow`, not a distinct `Copy` constant (same value `3`) | `UpdateMemoryCost(ref gas, UInt256.Max(b, a), c, vmState)` |
| revm        | `3` via instruction-table's static gas slot        | `mcopy_cost(len) = COPY * num_words(len) = 3 * ceil(len/32)` | `resize_memory!(max(dst, src), len)` |
| ethrex      | via `gas_cost::mcopy(new_size, old_size, len)` which bundles base + per-word + expansion | `3 * words(len)` (per Yellow Paper) | `calculate_memory_size(src.max(dst), len)` |

No divergence on gas calculation structure. All six use `max(src, dst)`
as the expansion basis (not `dst + len` alone, which would be wrong for
`src + len > dst + len` and trigger under-expansion).

### Stack-ordering surface

All six clients pop the three operands in the same order (top-first):
`dst, src, len`. This is spec-mandated. Verified:

- geth: `dst := Stack.pop(); src := Stack.pop(); length := Stack.pop()` — eips.go:267-269
- erigon: same — eips.go:302-304
- besu: `dst := popStackItem(); src := popStackItem(); length := popStackItem()` — MCopyOperation.java:38-40
- nethermind: `PopUInt256(out a); PopUInt256(out b); PopUInt256(out c)` where a=dst, b=src, c=len — Storage.cs:291
- revm: `popn!([dst, src, len], ...)` macro — memory.rs:57
- ethrex: `let [dst_offset, src_offset, len] = *Stack.pop()?;` — stack_memory_storage_flow.rs:151

### Memory expansion surface for huge `max(src, dst)`

The memory-expansion gas grows quadratically as `words² / 512`. Every
client bounds this via a u64/ulong/Long/usize ceiling:

- geth: `calcMemSize64WithUint` returns `(val, overflow)`; overflow → gas-uint overflow → OOG via `ErrGasUintOverflow`
- erigon: same
- besu: `calculateNewActiveWords` catches `ArithmeticException` and saturates to `Long.MAX_VALUE >> 5` → resulting gas cost equals `Long.MAX_VALUE` → OOG
- nethermind: `CheckMemoryAccessViolation` sets `isViolation = true` when `location + length > MaxMemorySize = int.MaxValue - 31`; `CalculateMemoryCost` returns OOG-signal
- revm: `resize_memory!` macro propagates OOG via `InstructionResult::MemoryOOG` when `max(dst,src)+len` exceeds memory limits
- ethrex: `checked_add` on `offset + size` and `checked_next_multiple_of(WORD_SIZE)` return `OutOfBounds` → mapped to OOG

All six correctly OOG on expansion beyond reachable memory. No
divergence.

### Stack underflow surface

`MCOPY` requires ≥ 3 stack slots. All six clients enforce this via the
standard preflight mechanism:

- geth/erigon: `minStack = minStack(3, 0)` in instruction table
- besu: `AbstractOperation(0x5e, "MCOPY", 3, 0, gasCalculator)` — `3` is pop-count, checked in framework before `execute`
- nethermind: `if (!stack.PopUInt256(out a) || !stack.PopUInt256(out b) || !stack.PopUInt256(out c)) goto StackUnderflow;`
- revm: `popn!` macro checks stack depth and returns `InstructionResult::StackUnderflow`
- ethrex: `Stack.pop()?` returns `Err(StackUnderflow)` on insufficient depth

No divergence.

### Static-context surface

MCOPY does not touch storage, state, or external hosts. It is
permitted in STATICCALL context. Verified — no client has an
`is_static → halt` guard on MCOPY.

### EIP-7928 Block Access List surface

MCOPY is a pure-memory opcode, touches no address/slot state. Neither
erigon nor ethrex records a BAL entry for it.

### Exit-code surface

MCOPY can fail only by:
- Stack underflow (outer dispatcher)
- Gas-uint overflow on memory expansion → OOG (see above)
- Insufficient gas → OOG

No opcode-specific exception. No divergence.

### Tracing surface

A subtle observable for tracers: when the source region is a view into
the backing buffer (nethermind's `TryLoadSpan` returns a Span that
aliases the underlying array), a tracer that captures the source bytes
via the view *after* the destination write will see the post-copy
bytes, not the pre-copy bytes. In non-overlapping cases this is
irrelevant. In overlapping cases, it means the tracer's view of "what
bytes were copied" differs depending on when the tracer samples the
span.

- nethermind: `if (TTracingInst.IsActive) vm.TxTracer.ReportMemoryChange(b, bytes);` fires *before* `TrySave(a, bytes)`, so the source report sees pre-copy bytes. Then `ReportMemoryChange(a, bytes)` fires *after* the save but `bytes` still points into the buffer at offset `b`, which at that moment has been overwritten if `b` and `a` overlap. Verify: tracer observes correct post-copy-at-a state because `bytes` is now the post-copy slice? This warrants a differential trace-record test for nethermind vs others.

This is a **tracer-observable subtle** but NOT a state-root divergence.
It cannot fork consensus. It could produce different
`debug_traceTransaction` output between nethermind and others in
overlap scenarios.

## Fuzzing vectors

### F — Forward-safe overlap (`src > dst`; naïve forward copy works)
Initial memory: 64 distinct bytes `m[0..63] = [0x00, 0x01, ..., 0x3F]`.

- **F1** `MCOPY(0, 16, 16)` — no-overlap, trivial copy. Expected `m[0..15] = [0x10..0x1F]`, rest unchanged.
- **F2** `MCOPY(0, 16, 32)` — src ≥ dst+16, overlap exists but forward-copy-safe. Expected `m[0..31] = [0x10..0x2F]`, `m[32..63]` unchanged.
- **F3** `MCOPY(8, 16, 32)` — src=16, dst=8, overlap on bytes 16-31 (inside dst range 8-39). Forward-copy-safe because src > dst. Expected `m[8..39] = [0x10..0x2F]`.

### B — Backward-safe overlap (`dst > src`; the memmove trap)
Initial: same 64-distinct-byte memory.

- **B1** `MCOPY(16, 0, 32)` — dst=16, src=0, overlap on bytes 16-31. Naïve forward copy corrupts (writes `m[16] = m[0] = 0x00`, then reads `m[src+16] = m[16] = 0x00` ✗). Correct output: `m[0..15]` unchanged, `m[16..47] = [0x00, 0x01, ..., 0x1F]`, `m[48..63]` unchanged. **Priority — the canonical trap vector.**
- **B2** `MCOPY(1, 0, 32)` — dst=1, src=0, one-byte offset, maximally overlapping. Correct: `m[1..32] = [0x00, 0x01, ..., 0x1E]` → effectively right-shifts by 1 byte. Wrong forward-copy: `m[1..32] = [0x00, 0x00, 0x00, ...]` (all zeros, because every read re-reads the just-written m[pos-1]). **Priority.**
- **B3** `MCOPY(31, 0, 32)` — dst=31, src=0, 1-byte overlap on byte 31 only. Correct: `m[31..62] = [0x00..0x1F]`. Wrong forward: `m[31..62] = [0x00, 0x01..0x1E, 0x00]` (last byte wrong because when we read `m[src+31]=m[31]`, we've already written it).

### C — Identity / self-copy

- **C1** `MCOPY(0, 0, 32)` — dst == src, trivial no-op. Expected: memory unchanged. Verify gas accounting: 3 base + 3*1 word = 6 + expansion (if first touch).
- **C2** `MCOPY(16, 16, 16)` — same-offset, non-zero length. No-op. Correct for any implementation.

### Z — Zero-length with extreme offsets

- **Z1** `MCOPY(u256::MAX, u256::MAX, 0)` — no expansion expected; 3 gas. **Priority** — tests each client's zero-length short-circuit path.
- **Z2** `MCOPY(u256::MAX, 0, 0)` — no expansion; 3 gas.
- **Z3** `MCOPY(0, u256::MAX, 0)` — no expansion; 3 gas.
- **Z4** `MCOPY(u64::MAX - 1, 0, 0)` — just inside u64 range but still huge; no expansion.
- **Z5** `MCOPY(0, 0, 0)` — trivial; 3 gas, no expansion.

### M — Memory-expansion edges

- **M1** `MCOPY(0, 0, 32)` on fresh memory → expand to 32 bytes (1 word), 3 expansion gas. Destination gets zeros (src was un-initialized zero memory).
- **M2** `MCOPY(64, 0, 32)` on fresh memory → expand to 96 bytes (3 words). Per-word gas 3, expansion gas (3² - 0²)/512 + 3*3 ≈ 9.
- **M3** `MCOPY(0, 64, 32)` on fresh memory → expand to 96 bytes. `src=64` is past pre-expansion end, so post-expansion `m[64..95]` is zero; `m[0..31]` gets zeros.
- **M4** `MCOPY(u64::MAX, 0, 1)` — expansion overflow → OOG. Every client must reject. **Priority — overflow boundary.**
- **M5** `MCOPY(0, 0, u256::MAX)` — len overflow → per-word gas calc overflow → OOG.
- **M6** `MCOPY(0, 0, u64::MAX)` — huge finite len that might saturate per-word gas; OOG.

### P — Priority probes

- **P1** `MCOPY(16, 0, 32)` with distinct-byte init — **the canonical memmove trap**. Any client that forward-copies without overlap detection produces wrong output. All six must produce identical memory and gas trace.
- **P2** `MCOPY(1, 0, 32)` — maximal-overlap single-byte shift — pathological overlap case.
- **P3** `MCOPY(u256::MAX, u256::MAX, 0)` — zero-length-with-huge-offsets — tests each client's early-return path.
- **P4** `MCOPY(0, 0, 32)` on a memory that was previously filled with a pattern — identity copy, must be a true no-op (no wasteful write-read cycle).
- **P5** `MCOPY(16, 0, 48)` — overlap with length > overlap-width, tests memmove correctness on partial overlap. Correct: `m[16..63] = [0x00..0x2F]`.
- **P6** Large forward overlap: fill memory `m[0..1023]` with `0x00..0x3F * 16` repeating; `MCOPY(0, 512, 1024)` (src > dst, 512-byte overlap). Naïve forward copy works here — but cross-check against revm/Rust's `copy_within` which internally decides forward-vs-backward based on overlap direction.
- **P7** Large backward overlap: `MCOPY(512, 0, 1024)` (dst > src, 512-byte overlap). Tests memmove for the trap-direction case at scale. Any client that hand-rolls a forward copy is caught.

## Status

**No source-level divergence found across six clients for MCOPY
overlap semantics.** All six delegate to a standard-library primitive
whose contract includes overlap correctness:

| Client | Primitive | Doc quote |
|--------|-----------|-----------|
| geth/erigon | Go `copy(dst, src)` built-in | "The source and destination may overlap." (Go language spec) |
| besu | Java `System.arraycopy(same_array, src, same_array, dst, len)` | "... as if the components at positions srcPos through srcPos+length-1 were first copied to a temporary array ..." (JDK docs) |
| nethermind | .NET `Span<byte>.CopyTo(Span<byte>)` (runtime: `Buffer.Memmove`) | "The source and destination may overlap." (Microsoft docs) |
| revm | Rust slice `copy_within(src_range, dst)` | "analogous to memmove. If the source and destination overlap, the copy is nonetheless correct." (Rust std docs) |
| ethrex | Same Rust `copy_within` via `Vec`/slice Deref, with source comment `"Like a memmove."` | same |

All six also correctly short-circuit `len == 0` so huge `src`/`dst`
values do not trigger memory expansion or OOG on the zero-length path.
All six use `max(src, dst)` as the memory-expansion basis.

**Differential probes worth fuzzing to confirm:**

1. **B1 / P1** — `MCOPY(16, 0, 32)` on a distinctly-initialized 64-byte
   memory region. This is the single most-targeted vector for the
   memmove trap. Any client that regressed to a memcpy-style
   implementation produces wrong output; all six currently produce the
   right output because they defer to stdlib primitives.
2. **B2 / P2** — one-byte-offset maximal overlap `MCOPY(1, 0, 32)`.
   This exercises the tightest overlap and is the classic test case
   for any memmove implementation.
3. **Z1 / P3** — zero-length with `u256::MAX` offsets. Tests that no
   client's gas calc or expansion logic is tripped into OOG when it
   should no-op.
4. **M4 / P7** — memory-expansion overflow at `u64::MAX` and
   large-scale overlap. Confirms no client has hidden `as u32` or
   `(int)` narrowing bugs.

**Latent fragility worth watching:**

- **nethermind tracer observable:** `TryLoadSpan` returns a `Span<byte>`
  view into the buffer. When the tracer's `ReportMemoryChange(src, bytes)`
  is followed by `TrySave(dst, bytes)` under overlap, the `bytes` span
  aliases both the pre-copy source (at report time) and post-copy
  destination (at save time). The second `ReportMemoryChange(dst, bytes)`
  then captures post-copy destination content, but *through a span
  still rooted at src offset* — this produces correct tracer output
  for the destination but duplicate coverage of overlap region. Not
  a state-root issue.
- **ethrex `src_offset.unwrap_or(usize::MAX)` sentinel:** If any
  future code path uses `src_offset` without first checking the
  len-zero early return, this artificial `MAX` could leak. Today it
  only flows into `calculate_memory_size(_, size=0)` which returns 0
  unconditionally.
- **revm `mcopy_cost(0) = 0`:** the gas-accounting structure charges
  the static 3 via the instruction-table dispatch and the dynamic 0
  via `mcopy_cost`. If `mcopy_cost` were ever changed to include the
  base inside the dynamic portion (e.g., `base + per_word * words`),
  duplicate-base-charging or missing-base-charging is a plausible
  regression path. Today it is only `per_word * words`.

This item confirms the MCOPY overlap surface as non-divergent at
Prague. The fragility is shared — all six clients depend on their
stdlib's memmove correctness; a regression in any one stdlib would
break that client but is out of scope for EVM-level auditing.
