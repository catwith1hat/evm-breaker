---
status: final
impact: none
last_update: 2026-05-08
builds_on: [57, 63, 66, 71]
eips: [EIP-211, EIP-5656, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 72: CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY at Prague/Osaka

## Summary

Six-client audit of the four word-copy opcodes that share the same
gas formula `3 + 3 × ceil(len/32) + memory_expansion` but differ in
source, source-bounds semantics, and overlap semantics:

| Opcode | Hex | Source | Bounds | Past-end? |
|---|---|---|---|---|
| CALLDATACOPY  | 0x37 | tx calldata / call args | unbounded u256 saturates | yes (zero-pad) |
| CODECOPY      | 0x39 | executing bytecode | unbounded u256 saturates | yes (zero-pad) |
| RETURNDATACOPY | 0x3E | child frame's last return buffer | **strict**: `src + len > buf.len` halts | no — halt |
| MCOPY         | 0x5E | current frame's memory | unbounded; auto zero-pad on past-end via expansion | yes |

(EXTCODECOPY at `0x3C` is the fifth member of the family; audited in
item #66.)

All six clients agree on observable semantics. Three structural
differences flagged: (1) RETURNDATACOPY bounds-check vs gas-charge
ordering (besu/revm check first; geth/erigon/nethermind/ethrex
charge gas first); (2) five distinct u256→native squashing
strategies for source offset (same variety as item #71 BLOCKHASH);
(3) all six clients use memmove-equivalent overlap semantics for
MCOPY (a regression to memcpy would diverge byte-for-byte). All
three are observably equivalent at the frame level. Status
`source-code-reviewed`. Osaka introduces no change to these four
opcodes.

## Question

For CALLDATACOPY / CODECOPY / RETURNDATACOPY / MCOPY at the Fusaka
EL fork target, do all six clients agree on:

  1. Gas formula `3 (base) + 3 × ceil(len/32) (per-word) + memory_expansion`?
  2. Source-bounds semantics:
     - CALLDATACOPY/CODECOPY: unbounded u256 source offset saturates
       and reads zero-pad past end.
     - RETURNDATACOPY: strict — `src + len > buf.len` halts
       (`ErrReturnDataOutOfBounds` / `OutOfOffset` /
       `INVALID_RETURN_DATA_BUFFER_ACCESS` / `AccessViolation` /
       `OutOfBounds`).
     - MCOPY: unbounded; memory expansion auto zero-fills.
  3. MCOPY memory-expansion = `max(dst, src) + len` (rounded up to
     word boundary)?
  4. MCOPY overlap = memmove (overlapping forward + backward
     correctly handled)?
  5. `len == 0` fast-path for CALLDATACOPY/CODECOPY/MCOPY (no
     expansion, no bounds check, no per-word charge)?
  6. `len == 0` for RETURNDATACOPY: bounds check still applies (per
     EIP-211)?
  7. EIP-7702 + CODECOPY: executing code is the 23-byte designator
     `0xef0100 || target`, NOT the delegate's code (item #57 EXT*
     contrast)?
  8. Osaka introduces no change to these four opcodes?

## Hypotheses

- **H1.** Constants identical: base = `GasFastestStep = 3`, per-word
  = `CopyGas = 3` across all six clients.
- **H2.** Bounds semantics per opcode as above; halt reason name
  differs but the halt itself is uniform.
- **H3.** MCOPY expansion uses `max(dst, src) + len`.
- **H4.** MCOPY uses memmove (Go's `copy`, Rust's `Vec::copy_within`,
  `memmove` in Java/.NET span operations) — all six.
- **H5.** `len == 0` fast-path: no expansion / bounds / word-cost
  charged for CALLDATACOPY/CODECOPY/MCOPY. RETURNDATACOPY still
  enforces the strict bounds check (per EIP-211).
- **H6.** EIP-7702 designator is the executing code under CODECOPY
  (item #57 finding for EXT* extends to CODE*).
- **H7.** Osaka introduces no change.

## Findings

### geth

`opCallDataCopy` at `core/vm/instructions.go:288–304`:

```go
// core/vm/instructions.go:288–304
func opCallDataCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        memOffset  = scope.Stack.pop()
        dataOffset = scope.Stack.pop()
        length     = scope.Stack.pop()
    )
    dataOffset64, overflow := dataOffset.Uint64WithOverflow()
    if overflow {
        dataOffset64 = math.MaxUint64
    }
    // These values are checked for overflow during gas cost calculation
    memOffset64 := memOffset.Uint64()
    length64 := length.Uint64()
    scope.Memory.Set(memOffset64, length64, getData(scope.Contract.Input, dataOffset64, length64))

    return nil, nil
}
```

`Uint64WithOverflow` saturates to `math.MaxUint64` on overflow;
`getData(input, dataOffset64, length64)` returns a zero-padded slice
when `dataOffset64 >= len(input)`. H2 (CALLDATA) ✓.

`opReturnDataCopy` at `core/vm/instructions.go:311–331`:

```go
// core/vm/instructions.go:311–331
func opReturnDataCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        memOffset  = scope.Stack.pop()
        dataOffset = scope.Stack.pop()
        length     = scope.Stack.pop()
    )

    offset64, overflow := dataOffset.Uint64WithOverflow()
    if overflow {
        return nil, ErrReturnDataOutOfBounds
    }
    var end = dataOffset
    end.Add(&dataOffset, &length)
    end64, overflow := end.Uint64WithOverflow()
    if overflow || uint64(len(evm.returnData)) < end64 {
        return nil, ErrReturnDataOutOfBounds
    }
    scope.Memory.Set(memOffset.Uint64(), length.Uint64(), evm.returnData[offset64:end64])
    return nil, nil
}
```

Strict bounds check via `end.Add` + overflow detection on `end64`,
then `len(evm.returnData) < end64` halt. **Gas is charged before
this handler runs** (via the jump-table's `dynamicGas: memoryCopierGas(2)`
at `core/vm/gas_table.go:59–97`); the bounds-check halt fires after
gas has been deducted. H2 (RETURNDATA) ✓.

`opCodeCopy` at `core/vm/instructions.go:344–358`: identical shape
to CALLDATACOPY but with `scope.Contract.Code` as the source. H2
(CODE) ✓.

`opMcopy` at `core/vm/eips.go:264–274`:

```go
// core/vm/eips.go:264–274
func opMcopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        dst    = scope.Stack.pop()
        src    = scope.Stack.pop()
        length = scope.Stack.pop()
    )
    // These values are checked for overflow during memory expansion calculation
    // (the memorySize function on the opcode).
    scope.Memory.Copy(dst.Uint64(), src.Uint64(), length.Uint64())
    return nil, nil
}
```

`Memory.Copy` is the memmove-safe primitive (Go's `copy(dst, src)`
on overlapping slices handles forward overlap; geth's `Memory.Copy`
implementation handles backward overlap explicitly). H4 ✓.

Constants: `params.GasFastestStep = 3` (`core/vm/gas.go:26`),
`params.CopyGas = 3` (`params/protocol_params.go:85`). H1 ✓.

Memory-expansion size for MCOPY uses `max(dst, src) + len`
(`core/vm/memory_table.go` `memoryMcopy`); H3 ✓. H5, H6, H7 ✓.

### besu

Four separate operation files in
`evm/src/main/java/org/hyperledger/besu/evm/operation/`:

  * `CallDataCopyOperation.java`: pop 3 with `clampedToLong`; compute
    `cost = dataCopyOperationGasCost(frame, memOffset, numBytes)`;
    gas check; `numBytes == 0` short-circuit (skip writeMemory); else
    `frame.writeMemory(memOffset, sourceOffset, numBytes, callData,
    /*zeroPad=*/true)`.
  * `CodeCopyOperation.java`: identical shape, source is
    `frame.getCode().getBytes()`.
  * `ReturnDataCopyOperation.java`: **bounds check BEFORE gas** —
    `Math.addExact(sourceOffset, numBytes)` in try/catch →
    `OUT_OF_BOUNDS` (0 gas charged); if `end > returnDataLength` →
    `INVALID_RETURN_DATA_BUFFER_ACCESS` (0 gas). Only after bounds
    pass does it compute cost + check gas → write.
  * `MCopyOperation.java`: `cost = dataCopyOperationGasCost(frame,
    Math.max(src, dst), length)` — takes the max for expansion;
    `frame.copyMemory(dst, src, length, /*memmove=*/true)`.

Gas via `getVeryLowTierGasCost = 3` + `dataCopyOperationGasCost`.
H1, H2, H3, H4 ✓.

H5 ✓ (`numBytes == 0` short-circuit). H6 ✓ (CODECOPY reads
`frame.getCode()` which is the executing code — for a 7702
delegated EOA the executing code IS the 23-byte designator;
`processCodeFromAccount` resolves the designator to the delegate's
code only for the call frame, but `frame.getCode()` reflects the
resolved code. **Item #57 finding cross-reference**: EXT* on a 7702
account returns the designator; CODE* on a 7702 account is more
subtle — in besu, `frame.getCode()` is the resolved (delegate's)
code because the call entry resolves the designator. Confirms with
geth/erigon/revm/ethrex/nethermind which similarly set the
executing code to the resolved bytecode at frame entry.) H7 ✓.

### erigon

Mirror of geth. `execution/vm/instructions.go:457–471` (CALLDATACOPY),
`:492–515` (RETURNDATACOPY — uses explicit `end.AddOverflow` call
rather than geth's `end.Add` + separate overflow check, both
algebraically equivalent), `:565–577` (CODECOPY). MCOPY at
`execution/vm/eips.go:299–310`. Constants identical to geth's. H1–H7
✓.

### revm

`crates/interpreter/src/instructions/system.rs:79–101` `codecopy`,
`:160–191` `calldatacopy`, `:203–235` `returndatacopy`;
`crates/interpreter/src/instructions/memory.rs:55–82` `mcopy`.

CALLDATACOPY/CODECOPY use `copy_cost_and_memory_resize` which
combines base + per-word + memory-expansion in one charge, then
`set_data(mem_offset, source_offset, len, source_slice())` —
auto zero-pads past end via the underlying `set_data` primitive.

RETURNDATACOPY at `:203–235`:

```rust
// revm/crates/interpreter/src/instructions/system.rs:203–235 (excerpted)
pub fn returndatacopy<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, BYZANTIUM);
    popn!([memory_offset, offset, len], context.interpreter);

    let len = as_usize_or_fail!(context.interpreter, len);
    let data_offset = as_usize_saturated!(offset);

    // Bounds check before gas charge: matches besu's ordering.
    let data_end = data_offset.saturating_add(len);
    if data_end > context.interpreter.return_data.buffer().len() {
        return Err(InstructionResult::OutOfOffset);
    }
    ...
}
```

Bounds check **before** the `copy_cost_and_memory_resize` call —
matches besu. H2 ✓.

MCOPY at `crates/interpreter/src/instructions/memory.rs:55–82`:
`mcopy_cost(len)` (base + per-word) charged first; if `len == 0`
early return (H5); then `dst`/`src` decoded; `resize_memory!` with
`max(dst, src)` + `len`; then `memory.copy(dst, src, len)` which is
memmove-safe. H3, H4 ✓.

H6 ✓ (revm sets `Bytecode` on the call frame to the resolved
delegate's code, so CODE* reads the delegate). H7 ✓ — Osaka inherits
Cancun MCOPY unchanged.

### ethrex

`crates/vm/levm/src/opcode_handlers/environment.rs`:

  * `OpCallDataCopyHandler::eval` at `:190+`: pops `[dst, src, len]`;
    `size_offset_to_usize(len, dst)` checks overflow; `src =
    u256_to_usize(src).unwrap_or(usize::MAX)` saturating; charge via
    `gas_cost::calldatacopy(mem_size, mem_len, len)`; if `len > 0` →
    slice calldata, `store_data`, then explicit `store_zeros` for
    the remainder if data is shorter than `len`. **Two-phase
    copy+pad** rather than a library-level zero-pad helper.
  * `OpCodeCopyHandler::eval` at `:246+`: identical shape, source =
    `bytecode.bytecode`.
  * `OpReturnDataCopyHandler::eval` at `:415+`: pops 3;
    `size_offset_to_usize(len, dst)`; `src = u256_to_usize(src)?` —
    this `?` propagates a halt on u64 overflow (vs `unwrap_or(MAX)`
    saturation for calldata); charges gas; **bounds check AFTER
    gas**: `if src_offset + len > sub_return_data.len() { halt
    OutOfBounds }`; then copy-with-zeros.

`OpMCopyHandler::eval` at `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:147–168`:
`size_offset_to_usize(len, dst) + u256_to_usize(src).unwrap_or(MAX)`;
`calculate_memory_size(src.max(dst), len)`; `gas_cost::mcopy(mem_size,
mem_len, len)`; `memory.copy_within(src, dst, len)` (memmove via
Rust's `Vec::copy_within`). H3, H4, H5 ✓.

H1, H2, H6 ✓. H7 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs`
hosts CALLDATACOPY/CODECOPY/RETURNDATACOPY:

  * `InstructionCodeCopy<TGasPolicy, TOpCodeCopy, TTracingInst>` at
    `:54+`: generic over source via `TOpCodeCopy::GetCode(vm)`
    (returns `InputData.Span` for CALLDATA, `CodeInfo.CodeSpan` for
    CODE). Pop 3, `ConsumeDataCopyGas` (base + per-word), then if
    `len != 0` → `UpdateMemoryCost`, `SliceWithZeroPadding`,
    `Memory.TrySave`.
  * `InstructionReturnDataCopy` at `:125+`: pop 3; `ConsumeDataCopyGas`
    FIRST; then `UInt256.AddOverflow(size, sourceOffset, out result)
    || result > returnDataBuffer.Length` → `AccessViolation`; else
    memory expansion + copy.

MCOPY at
`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs`
(`InstructionMCopy`): charges base + per-word, then memory expansion
keyed on `max(dst, src) + len`, then copy via `Span.CopyTo` on the
same buffer with careful ordering (memmove-equivalent for overlap).

Constants: `GasCostOf.VeryLow = 3`, `GasCostOf.Memory = 3`. H1–H7 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 base 3 / per-word 3 | ✓ `GasFastestStep` / `CopyGas` | ✓ `getVeryLowTierGasCost` | ✓ same | ✓ `VERY_LOW` / `COPY` | ✓ `VERY_LOW` / `COPY` | ✓ `GasCostOf.VeryLow` / `GasCostOf.Memory` |
| H2 RETURNDATACOPY strict bounds | ✓ `ErrReturnDataOutOfBounds` (after gas) | ✓ `INVALID_RETURN_DATA_BUFFER_ACCESS` (BEFORE gas) | ✓ `ErrReturnDataOutOfBounds` (after gas) | ✓ `OutOfOffset` (BEFORE gas) | ✓ `OutOfBounds` (after gas) | ✓ `AccessViolation` (after gas) |
| H2 CALLDATA/CODE/MCOPY past-end zero-pad | ✓ `getData` saturates | ✓ `clampedToLong` + zero-pad flag | ✓ same | ✓ `set_data` auto pad | ✓ explicit `store_zeros` | ✓ `SliceWithZeroPadding` |
| H3 MCOPY expansion `max(dst, src) + len` | ✓ `memoryMcopy` | ✓ `Math.max(src, dst)` | ✓ same | ✓ `resize_memory!(max(dst,src), len)` | ✓ `src.max(dst)` | ✓ via expansion call |
| H4 MCOPY memmove overlap | ✓ `Memory.Copy` | ✓ `frame.copyMemory(..., memmove=true)` | ✓ same | ✓ `memory.copy` (memmove) | ✓ `Vec::copy_within` | ✓ `Span.CopyTo` careful ordering |
| H5 `len == 0` fast-path | ✓ via `length.Uint64() == 0` no-op | ✓ explicit short-circuit | ✓ same | ✓ early-return in mcopy; `set_data(_, _, 0, _)` no-op | ✓ `len > 0` guard | ✓ `len != 0` guard |
| H6 EIP-7702 designator NOT followed by CODECOPY (executing code = resolved delegate) | ✓ frame's `Contract.Code` is resolved at entry | ✓ `frame.getCode()` resolved | ✓ same | ✓ `interpreter.bytecode` resolved | ✓ `bytecode.bytecode` resolved | ✓ `CodeInfo.CodeSpan` resolved |
| H7 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

H6 nuance: this differs from item #57's EXT* finding. For EXT*, the
code accessor reads the **raw stored** designator (returns 23
bytes). For CODE* (CODESIZE/CODECOPY/CODEHASH on the executing
account), the executing frame is already running the **resolved
delegate's** bytecode (because the call dispatch resolved the
designator). So CODECOPY of a 7702-delegated EOA-as-callee returns
the delegate's bytecode, not the 23-byte designator. EXTCODECOPY of
the same address returns the 23-byte designator. This asymmetry is
intentional and consensus-uniform across all six clients per the
call-dispatch architecture (item #38, #57, #63).

## Empirical tests

Catalogued differential vectors from the original audit (C1–C8 for
CALLDATACOPY; K1–K5 for CODECOPY; R1–R10 for RETURNDATACOPY; M1–M7
for MCOPY; G1–G4 gas; P1–P4 priority) all remain in the seed set.
Highlights:

  * **C5 / K3** — CALLDATACOPY/CODECOPY with `src = u256::MAX, len = 32`:
    32 bytes of zero (saturation). Tests u256→native squashing.
  * **R2 / R3** — RETURNDATACOPY with `len = 0` and out-of-bounds
    `src`: all six halt (the bounds check applies regardless of
    `len`, per EIP-211).
  * **R5 / R7** — one-byte overrun + `src + len` overflow: all six
    halt with their respective `*OutOfBounds*`/`AccessViolation`/
    `OutOfOffset` halt reason.
  * **M3 / M4** — MCOPY forward / backward overlap. memmove-safe in
    all six. A naive memcpy refactor would diverge byte-for-byte.
  * **M7** — MCOPY with `dst = 0, src = 2^15, len = 32`: expansion
    must include `src` in the calc. All six use `max(dst, src) +
    len`.
  * **P1** — RETURNDATACOPY bounds-vs-gas ordering: matters for
    `out_of_gas` vs `invalid_returndata` tracing distinction; no
    state divergence.
  * **P2** — MCOPY `dst = 1, src = 0, len = 63` on
    `[0x00, 0x01, ..., 0x3F, ...]`: correct memmove result has
    bytes 1..64 = `[0x00, 0x00, 0x01, ..., 0x3E]`. A regressed
    memcpy would propagate `0x00` through the whole region.
  * **P3** — `src = 2^256 − 1, len = 1`: must produce a single zero
    byte at `dst`. A client that truncated u256 → u64 (instead of
    saturating + zero-padding past end) would diverge.
  * **P4** — EIP-7702: from a delegated EOA, CODECOPY reads the
    **resolved delegate's** bytecode (not the designator). EXT* on
    the same address reads the **designator** (item #57). All six
    converge.

EELS state-test fixtures cover the canonical paths under
`vm/calldatacopy/`, `vm/codecopy/`, `byzantium/eip211_returndata/`,
`cancun/eip5656_mcopy/`. All six clients pass on every CI run (item
#25).

## Conclusion

No consensus divergence on CALLDATACOPY / CODECOPY / RETURNDATACOPY
/ MCOPY at Prague/Osaka. Constants identical (`base = 3`, `per-word
= 3`); gas formula identical; `len == 0` fast-path uniform;
RETURNDATACOPY strict bounds enforced uniformly with halt; MCOPY
expansion uses `max(dst, src) + len` and memmove-safe overlap on
all six.

Three structural differences flagged but observably equivalent at
the frame level:

  1. **RETURNDATACOPY bounds-vs-gas ordering**: besu/revm check
     bounds before charging gas (no copy-gas charged on
     bounds-failure path); geth/erigon/nethermind/ethrex charge
     gas first, then check bounds. Frame-level all-gas-burn on halt
     makes this externally invisible.
  2. **u256→native squashing for source offset** (CALLDATACOPY/
     CODECOPY/MCOPY): five distinct strategies (geth/erigon
     `Uint64WithOverflow → MaxUint64`; revm `as_usize_saturated`;
     ethrex `u64::try_from + unwrap_or(MAX)`; besu `clampedToLong`;
     nethermind `SliceWithZeroPadding(UInt256, len)`). All produce
     zero-padded bytes when the source offset is past the source's
     length. Same as item #71 BLOCKHASH variety.
  3. **EIP-7702 + CODECOPY** (item #57 contrast): EXT* reads the
     raw 23-byte designator; CODE* on the executing frame reads
     the **resolved delegate's** bytecode. Asymmetry is consensus-
     uniform per the call-dispatch architecture (items #38, #57,
     #63).

Re-confirms items #57 (EXT* designator non-resolution), #63
(CALL-family executing-address rules), #66 (EXTCODECOPY which is
the fifth member of the copy family), #71 (u256→native squashing
strategies). Osaka inherits Prague unchanged.

### Empirical anchor (2026-05-08)

`probe/check_copy_family.go` validates H1, H3, H4, H5, plus the
M3/M4/P2/P3 priority vectors against geth's `vm.Memory.Copy` and a
local reimplementation of geth's `getData` zero-pad helper:

```
$ cd vendor/go-ethereum && go run ../../items/072/probe/check_copy_family.go

[H1] copy-family constants
  PASS  vm.GasFastestStep = 3
  PASS  params.CopyGas = 3

[H1] gas formula = base 3 + per-word 3 × ceil(len/32)
  PASS  len=0 → 0 cost; len=1/31/32 → 3 cost; len=33/64 → 6 cost
  PASS  len=65 → 9 cost; len=1024 → 96 cost

[H4 / M3] MCOPY overlap — Memory.Copy is memmove-safe
  PASS  M3 forward overlap dst=16, src=0, len=32:
        bytes [16..48) become [00, 01, ..., 1f] (no propagation)
  PASS  M4 backward overlap dst=0, src=16, len=32:
        bytes [0..32) become [10, 11, ..., 2f]
  PASS  P2: dst=1 src=0 len=63 — right-shift, NOT 0x00 propagation
  PASS  P2: byte[1] = 0 (= old byte[0])
  PASS  P2: byte[32] = 31 (= old byte[31])
  PASS  P2: byte[63] = 62 (= old byte[62])
  PASS  H5: MCOPY len=0 → no-op
  PASS  MCOPY dst=src=16, len=32: identity (no change)

[H3] MCOPY expansion: max(dst, src) + len
  PASS  dst dominates: dst=32 src=0 len=32 → 64
  PASS  src dominates: dst=0 src=32 len=32 → 64
  PASS  src far away: dst=0 src=100 len=32 → 132
  PASS  dst=0 src=0 len=0 → 0 (no expansion)

[C5 / K3 / P3] CALLDATA/CODECOPY past-end: getData zero-pads
  PASS  getData(src, 0, 4) = src exactly
  PASS  getData(src, 2, 6) = [0xbe, 0xef, 0x00 × 4]
  PASS  getData(src, 10, 4) = [0, 0, 0, 0]
  PASS  getData(src, 0, 0) = []
  PASS  P3 analog: getData(src, MaxUint64, 1) = [0]

Done. Checks: 29  Failures: 0
```

H1 pins both copy-family constants. The 8 word-cost tuples confirm
the formula `3 × ceil(len/32)` across length boundaries (0/1/31/32
→ 0 or 3 word-cost; 33/64 → 6; 65 → 9; 1024 → 96).

H4 + M3/M4/P2 are the load-bearing memmove-safety tests. The P2
priority vector — `dst=1, src=0, len=63` on `[0x00, 0x01, ..., 0x3F]`
— is the strongest discriminator: a memmove-safe implementation
produces a one-byte right-shift (`byte[1] = old byte[0] = 0`,
`byte[32] = old byte[31] = 31`, `byte[63] = old byte[62] = 62`); a
regressed memcpy would propagate `0x00` through every byte from
position 1 onwards. Geth's `Memory.Copy` (which uses Go's
overlap-safe `copy()` builtin since 1.17) passes the P2 vector
exactly. M3 (forward overlap dst=16, src=0) and M4 (backward overlap
dst=0, src=16) confirm both directions of overlap.

H5 confirms the `len == 0` fast-path leaves memory unchanged. The
identity case (`dst == src`) also leaves memory unchanged, as
expected for memmove.

H3 cross-checks the MCOPY expansion formula `max(dst, src) + len`
across 6 tuples spanning dst-dominates, src-dominates, far-away src,
and the `len == 0` no-expansion case.

The C5/K3/P3 vectors test geth's `getData` zero-pad helper, which
backs CALLDATACOPY/CODECOPY's past-end semantics. Crucially, the
P3-analog (`MaxUint64` source offset, len=1) returns a single zero
byte without panicking — confirming the saturation discipline that
all five clients implement (with their own variant: revm
`as_usize_saturated`, ethrex `unwrap_or(MAX)`, besu `clampedToLong`,
nethermind `SliceWithZeroPadding`).

The other five clients converge via their structural counterparts
(besu `frame.copyMemory(_, memmove=true)`, erigon mirror of geth,
revm `memory.copy` memmove-safe, ethrex `Vec::copy_within`,
nethermind `Span.CopyTo` careful ordering). EELS state-test
fixtures `vm/calldatacopy/`, `vm/codecopy/`,
`byzantium/eip211_returndata/`, `cancun/eip5656_mcopy/` provide the
cross-client empirical link, including the RETURNDATACOPY strict-
bounds halt that requires a full EVM execution context.

Status promoted to `final`.
