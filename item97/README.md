# Item #97 — BLOBHASH huge-index conversion (S7.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** items #71 / #74 (precompile usize-conversion lineage).

## Question

EIP-4844 introduces BLOBHASH (opcode `0x49`):

```
stack input:  index (uint256)
stack output: blob_versioned_hashes[index] (bytes32) if index < len, else 0
gas cost: 3
```

The index is consumed as a 256-bit unsigned integer from the stack but must be
converted to a small integer (usize / int / int32 / int64) for array lookup.
The S7.1 hypothesis: *"Decodes via the same five u256→usize idioms audited in
#71 / #74. One saturation-vs-wrap bug = fork on hostile index."*

Reachable scenario: a contract pushes a huge value (e.g., 2^255 or
2^64) onto the stack and executes BLOBHASH. Per spec: returns 0 (out of range).
Bug class: a client that wraps the u256 to u64/u32 without checking high bits
might silently access an unintended valid index.

The audit verifies that every client correctly handles huge indices with no
wrap-bug.

## Hypotheses

- **H1.** All six clients return 0 (zero hash, 32 zero bytes) on the stack
  for any index ≥ `len(blob_hashes)`.
- **H2.** All six clients return the correct blob hash for index in
  `[0, len(blob_hashes))`.
- **H3.** All six clients gas-cost the BLOBHASH opcode at 3 gas (per spec).
- **H4 (no wrap-bug).** None of the six clients silently wrap a huge u256
  index to a small integer without checking high bits, which would cause an
  unintended valid-range access.
- **H5 (boundary `index = len(blob_hashes)`).** All six return 0 (strict
  less-than comparison).
- **H6 (boundary `index = u64::MAX`).** All six return 0 (out of range; no
  wrap to a small index).
- **H7 (boundary `index = u256::MAX`).** All six return 0.
- **H8 (boundary `index = 2^32` on 32-bit platforms).** All six return 0.
  Reachability: revm or ethrex compiled for 32-bit target; not relevant on
  mainnet 64-bit nodes but matters for embedded/resource-constrained
  variants.

## Findings

H1, H2, H3, H4, H5, H6, H7 satisfied across all six clients via **five
distinct conversion idioms**, all observationally equivalent.

### revm (`crates/interpreter/src/instructions/tx_info.rs:30-37`)

```rust
pub fn blob_hash<WIRE: InterpreterTypes, H: Host + ?Sized>(
    context: InstructionContext<'_, H, WIRE>,
) {
    check!(context.interpreter, CANCUN);
    popn_top!([], index, context.interpreter);
    let i = as_usize_saturated!(*index);
    *index = context.host.blob_hash(i).unwrap_or_default();
}
```

**Idiom: saturating conversion.** `as_usize_saturated!` saturates a U256 to
`usize::MAX` (= 2^64 - 1 on 64-bit) when the value exceeds usize. The
host's `blob_hash(usize::MAX)` returns `None` (way out of any realistic
blob_hashes len), `unwrap_or_default()` produces the zero hash. ✓ H1, H4.

For valid indices in `[0, len)`: `as_usize_saturated!(small)` returns the
exact value; `blob_hash(i)` returns the hash. ✓ H2.

### go-ethereum (`core/vm/eips.go:281-290`)

```go
func opBlobHash(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    index := scope.Stack.peek()
    if index.LtUint64(uint64(len(evm.TxContext.BlobHashes))) {
        blobHash := evm.TxContext.BlobHashes[index.Uint64()]
        index.SetBytes32(blobHash[:])
    } else {
        index.Clear()
    }
    return nil, nil
}
```

**Idiom: comparison-only via uint256 method.** `LtUint64(threshold)` on a
uint256.Int returns true iff the entire 256-bit value is less than the
uint64 threshold. For any value with non-zero high bits (> 2^64 - 1), it
returns false regardless of low bits. ✓ H4 (no wrap).

For valid indices: `index.Uint64()` extracts the low 64 bits, used as array
index. ✓ H2.

For huge indices: `LtUint64` false → `index.Clear()` zeros the stack-top.
✓ H1.

### erigon (`execution/vm/eips.go:267-277`)

```go
func opBlobHash(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    idx := scope.Stack.peek()
    if idx.LtUint64(uint64(len(evm.BlobHashes))) {
        hash := evm.BlobHashes[idx.Uint64()]
        idx.SetBytes(hash.Bytes())
    } else {
        idx.Clear()
    }
    return pc, nil, nil
}
```

Identical pattern to geth (shared lineage). Same `LtUint64` idiom. ✓ all H.

### besu (`evm/src/main/java/.../operation/BlobHashOperation.java:48-70`)

```java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    Bytes versionedHashIndexParam = frame.popStackItem();
    if (frame.getVersionedHashes().isPresent()) {
        List<VersionedHash> versionedHashes = frame.getVersionedHashes().get();
        Bytes trimmedIndex = versionedHashIndexParam.trimLeadingZeros();
        if (trimmedIndex.size() > 4) {
            // won't fit in an int
            frame.pushStackItem(Bytes.EMPTY);
            return new OperationResult(3, null);
        }
        int versionedHashIndex = trimmedIndex.toInt();
        if (versionedHashIndex < versionedHashes.size() && versionedHashIndex >= 0) {
            VersionedHash requested = versionedHashes.get(versionedHashIndex);
            frame.pushStackItem(requested.getBytes());
        } else {
            frame.pushStackItem(Bytes.EMPTY);
        }
    } else {
        frame.pushStackItem(Bytes.EMPTY);
    }
    return new OperationResult(3, null);
}
```

**Idiom: trim + size-cap + int-cast + signed-check.** Three stages:
1. `trimLeadingZeros()` removes leading zero bytes.
2. `if (trimmedIndex.size() > 4)` rejects values that don't fit in 32 bits
   (push EMPTY).
3. `toInt()` converts to Java signed int. For values 2^31–(2^32-1), this
   produces a negative int.
4. `versionedHashIndex < size && versionedHashIndex >= 0` rejects negative
   results (push EMPTY).

For huge index (e.g., 2^255):
- After trimming: `trimmedIndex.size() = 32` (or whatever the leading-non-
  zero bytes count). > 4 → push EMPTY. ✓ H1.

For index in [2^31, 2^32-1]:
- After trimming: 4 bytes.
- `toInt()` produces negative int.
- `>= 0` check fails → push EMPTY. ✓ H1.

For valid small index (0 to 2^31-1):
- 1-4 byte representation.
- `toInt()` is positive.
- `< size` check (where size ≤ 9 for typical txs) — true if index < size.
- Push hash. ✓ H2.

**Subtle observation**: besu's int-cast effectively limits the *maximum
representable valid index* to 2^31 - 1 = 2,147,483,647. In practice,
blob_hashes is bounded to ~9 entries per tx (EIP-4844 max), so this is
unreachable. But theoretically, if blob_hashes had ≥ 2^31 entries, besu
would be the only client unable to look up indices in the upper half.

### nethermind (`Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:727-755`)

```csharp
public static EvmExceptionType InstructionBlobHash<...>(...)
{
    TGasPolicy.Consume(ref gas, GasCostOf.BlobHash);
    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;
    byte[][] versionedHashes = vm.TxExecutionContext.BlobVersionedHashes;
    if (versionedHashes is not null && result < versionedHashes.Length)
    {
        stack.PushBytes<TTracingInst>(versionedHashes[result.u0]);
    }
    else
    {
        stack.PushZero<TTracingInst>();
    }
    return EvmExceptionType.None;
}
```

**Idiom: UInt256 comparison + lower-limb extraction.** The `result <
versionedHashes.Length` comparison uses UInt256's overloaded `<` operator
against an int (Length is int). The comparison is well-defined for huge
UInt256 values: any UInt256 with non-zero high limbs is greater than any
int, so the comparison correctly returns false.

For valid index: `result.u0` extracts the low 64-bit limb, used as array
index. Since the comparison-true branch implies the value fits in an int,
`u0` correctly equals the actual index.

For huge index: comparison-false → push zero. ✓ H1, H4.

### ethrex (`crates/vm/levm/src/opcode_handlers/block.rs:200-225`)

```rust
pub struct OpBlobHashHandler;
impl OpcodeHandler for OpBlobHashHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::BLOBHASH)?;

        match usize::try_from(vm.current_call_frame.stack.pop1()?)
            .ok()
            .and_then(|index| vm.env.tx_blob_hashes.get(index))
        {
            Some(hash) => { /* push hash */ }
            None => vm.current_call_frame.stack.push_zero()?,
        }
        // ...
    }
}
```

**Idiom: `usize::try_from` + Option chaining.**
`usize::try_from(U256)` returns `Err` if value > usize::MAX. `.ok()`
converts to None. `.and_then(...)` skips the lookup. `Vec::get(idx)` returns
None if idx >= len. Either failure produces `None` → push zero. ✓ H1, H4.

For valid index: `try_from` succeeds, `get(idx)` returns Some(hash) → push
hash. ✓ H2.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 huge index → 0 | ✓ saturate→len-overflow | ✓ LtUint64=false | ✓ LtUint64=false | ✓ size>4 / signed-check | ✓ UInt256 cmp | ✓ try_from→Err |
| H2 valid index → hash | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 gas = 3 | ✓ Instruction::new(_, 3) | ✓ GasCostOf.BlobHash | ✓ same | ✓ OperationResult(3,...) | ✓ GasCostOf.BlobHash | ✓ gas_cost::BLOBHASH |
| H4 no wrap-bug | ✓ saturate is bound-safe | ✓ LtUint64 256-bit | ✓ same | ✓ size-cap + signed-check | ✓ 256-bit cmp | ✓ try_from rejects |
| H5 index=len → 0 | ✓ strict-less | ✓ | ✓ | ✓ | ✓ | ✓ get returns None |
| H6 u64::MAX → 0 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H7 u256::MAX → 0 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H8 2^32 on 32-bit | ✓ saturate to u32::MAX | ✓ uint64-only check | ✓ | ✓ | ✓ | ✓ try_from u32 |

**Idiom**:

| Client | Conversion approach | Failure mode |
|---|---|---|
| revm | `as_usize_saturated!` | Saturate to usize::MAX → out-of-range |
| geth | `LtUint64(uint64(len))` then `Uint64()` | Comparison-fail → 0 |
| erigon | same as geth | same |
| besu | `trimLeadingZeros + size>4 + toInt + >= 0` | Multi-stage rejection |
| nethermind | UInt256 `< int` cmp + `.u0` | Comparison-fail → 0 |
| ethrex | `usize::try_from` + Option chain | TryFrom-fail → None → 0 |

Five **structurally distinct** conversion idioms. All produce the same
observable behavior at every boundary tested. The hypothesis (saturation-vs-
wrap divergence) is **disconfirmed**: no client implements a wrap-without-
high-bit-check pattern.

## Fuzzing vectors

### T1 — Mainline boundary

- **T1.1 (canonical valid index).** Tx with 3 blobs. Contract pushes
  index 0, 1, 2 in sequence and BLOBHASH each. Returns the three blob
  hashes. All six clients agree.

- **T1.2 (index = len).** Tx with 3 blobs. Push 3, BLOBHASH. Returns 0
  (out of range, strict less-than). All six.

- **T1.3 (index = len + 1).** Same as T1.2 but push 4. Returns 0.

### T2 — Adversarial probes

- **T2.1 (priority — index = u256::MAX).**
  Push 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF
  onto stack. BLOBHASH. Expected: returns 0 in all six clients. Verifies
  H4 across all five idioms.

- **T2.2 (priority — index = 2^255).**
  Push value with only bit 255 set. BLOBHASH. Returns 0 in all six.

- **T2.3 (priority — index = u64::MAX).**
  Push `0x000...FFFFFFFFFFFFFFFF` (low 64 bits all set, high 192 bits
  zero). BLOBHASH. Returns 0 in all six (assuming blob_hashes len < 2^64,
  always true).

- **T2.4 (index = 2^32, 64-bit platforms).**
  Push 0x100000000 (low bit of 5th byte set). BLOBHASH. On 64-bit: revm's
  saturation produces 2^32, in-range as usize but out-of-range for
  blob_hashes len → returns 0. Same for all clients.

- **T2.5 (index near besu int boundary).**
  Push 0x7FFFFFFF (= 2^31 - 1, max signed int). BLOBHASH. besu's int-cast
  is exactly 2^31 - 1 (no overflow). Lookup at 2^31 - 1 is out of range
  (only ~9 blobs) → returns 0. All six agree.

  Push 0x80000000 (= 2^31, first negative int when cast). besu's int-cast
  produces -2^31 (signed). `>= 0` check fails → push EMPTY. All other
  clients also return 0 (out-of-range).

- **T2.6 (index = blob_hashes.len() - 1, valid maximum).**
  Tx with 9 blobs (Prague max). Push 8, BLOBHASH. Returns the 9th blob
  hash. All six.

### T3 — Boundary parity

- **T3.1 (index = 0 with no blobs in tx).**
  Tx with 0 blobs (e.g., type-2 tx, no blob field). Push 0, BLOBHASH.
  Returns 0 (versionedHashes is empty/null). All six handle null/empty.

- **T3.2 (BLOBHASH on legacy tx).**
  Type-0 tx executes a contract that does BLOBHASH. The TxContext has no
  blob_hashes (empty). All BLOBHASH calls return 0. Verifies the
  null-blobs path.

## Negative controls

- **N1 (index = 0 with valid blobs).** Returns first blob hash. Trivial
  baseline.

- **N2 (BLOBHASH gas cost).** Verify all six charge exactly 3 gas. ✓ from
  source inspection.

- **N3 (BLOBHASH stack underflow).** Empty stack + BLOBHASH should fail
  with stack underflow (reverts the call). All six.

## Priority fuzz targets

1. **T2.1 / T2.2 / T2.3 (huge-index probes)** — verifies all five
   conversion idioms produce 0. Cheapest fuzz vector across the audit.

2. **T2.5 (besu int boundary)** — exercises besu's signed-int cast edge
   at 2^31. Other clients have no analog; verifies they all converge on
   the same out-of-range zero.

3. **T1.2 (index = len)** — strict-less-than verification.

## Shared-code risk surface

- **revm and reth**: share `as_usize_saturated!` macro for opcode
  conversions across multiple instructions (MLOAD, MSTORE, etc.). A bug
  in this macro would affect more than just BLOBHASH.

- **geth and erigon**: share the `LtUint64(threshold)` pattern via the
  `holiman/uint256` library. Independent reimplementation but identical
  semantics.

- **besu, nethermind, ethrex**: independent. Three distinct strategies:
  - besu: trim + cast (multi-stage rejection)
  - nethermind: UInt256 comparison
  - ethrex: TryFrom

The five idiom diversity is the audit's strongest defense: a bug in any
single conversion approach would surface as divergence against the four
other approaches. **None of the five has a wrap-without-high-bit-check
pattern.**

## Conclusion

**Hypothesis disconfirmed.** Five structurally distinct conversion idioms,
all observationally equivalent for every tested boundary (0, valid range,
len, len+1, u32::MAX, u64::MAX, 2^255, u256::MAX). No saturation-vs-wrap
divergence found.

The natural API decomposition (uint256 stack value as input, bounded
blob_hashes Vec/array as output) makes the wrap-bug class structurally
unlikely. Every idiom either:
- Performs the comparison at full 256-bit precision (geth, erigon, nethermind),
  or
- Saturates / errors on overflow before the lookup (revm, ethrex), or
- Multi-stage rejects (besu).

No code changes warranted. Priority fuzz targets T2.1–T2.5 close the
verification loop on all five idioms.

## Recommendations (out of scope)

1. The five distinct conversion idioms are all correct. No spec change
   needed.

2. **Besu int-cast theoretical limit**: if a future EIP raises the
   blob_hashes max above 2^31 entries (extremely unlikely), besu's
   `toInt()` cast would silently fail. Worth a forward-compatibility note
   but not actionable today.

3. **EF state-test coverage**: huge-index BLOBHASH vectors (T2.1–T2.3)
   are absent from the standard EIP-4844 test suite. Adding them would
   force convergence-by-test on this surface.

4. The S7.1 hypothesis was inspired by item #71 / #74 lineage where
   precompile usize conversions had wrap-bugs. BLOBHASH is structurally
   simpler (single u256 input vs precompile multi-field input) and the
   five idioms are robust by inspection. **The lessons from #71/#74 do
   not transfer to BLOBHASH — different code-path class.**
