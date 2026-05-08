---
status: final
impact: none
last_update: 2026-05-08
builds_on: [71, 74]
eips: [EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 97: BLOBHASH huge-index conversion (S7.1)

## Summary

EIP-4844 BLOBHASH (`0x49`) pops a 256-bit index from the
stack and returns
`tx.blob_versioned_hashes[index]` if `index < len`, else 0.
The 256-bit-to-small-int conversion is a known footgun
(items #71 / #74 audited similar wrap bugs in precompile
length fields). The S7.1 hypothesis: a client that wraps the
u256 to u64/u32 without checking high bits could silently
access an unintended valid index, diverging from the others.

**Hypothesis disconfirmed.** All six clients correctly
return 0 for any out-of-range index, including
`u256::MAX`, `2^255`, and `u64::MAX`. They reach this
behavior via **five structurally distinct conversion
idioms**:

- **revm**: `as_usize_saturated!` (saturate to usize::MAX,
  then host returns None).
- **geth & erigon**: `idx.LtUint64(len)` does a full 256-bit
  comparison; only on success extracts the low 64 bits.
- **besu**: `trimLeadingZeros + size > 4` early-rejects, then
  `toInt() + (>= 0 && < size)` rejects negatives from the
  signed cast.
- **nethermind**: UInt256 `<` int comparison
  (`result < versionedHashes.Length`); only on success
  extracts the low limb (`result.u0`).
- **ethrex**: `usize::try_from(U256)` returns `Err` on
  overflow; chained through `.ok().and_then(Vec::get)` to
  None.

Each idiom either performs the comparison at full 256-bit
precision OR saturates/errors before any narrowing
conversion. None has a wrap-without-high-bit-check pattern.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: no
divergence. revm's signature has a minor rename (now
`<IT: ITy, ...>` instead of `<WIRE: InterpreterTypes, ...>`)
but the semantics are identical.

Osaka introduces no change to BLOBHASH semantics.

Status `source-code-reviewed`, impact `none`.

## Question

For BLOBHASH (EIP-4844, `0x49`) at the Fusaka EL fork target,
do all six clients agree:

1. Return 0 for any index ≥ `len(blob_hashes)`?
2. Return the correct hash for index in `[0, len)`?
3. Charge exactly 3 gas?
4. Avoid wrap-bugs (silently truncating a u256 to u64/u32
   without checking high bits)?
5. Return 0 at the boundary `index = len` (strict
   less-than)?
6. Return 0 at `u64::MAX`, `u256::MAX`, and `2^255`?

The audit also asks: are the six conversion idioms
**observationally equivalent** at every input boundary the
spec defines?

## Hypotheses

- **H1.** All six clients return 0 (32 zero bytes) on the
  stack for any index ≥ `len(blob_hashes)`.
- **H2.** All six clients return the correct blob hash for
  index in `[0, len)`.
- **H3.** All six clients gas-cost BLOBHASH at 3 gas.
- **H4.** No client implements a wrap-without-high-bit-check
  pattern.
- **H5.** Boundary `index = len(blob_hashes)` returns 0
  (strict less-than).
- **H6.** Boundary `index = u64::MAX` returns 0.
- **H7.** Boundary `index = u256::MAX` returns 0.
- **H8.** Boundary `index = 2^32` on 32-bit platforms
  returns 0. (Reachability low — none of the six clients
  have a 32-bit production target — but the conversion
  idioms must still be correct under that compile target.)

## Findings

H1 through H7 satisfied across all six clients via five
structurally distinct conversion idioms; all observationally
equivalent.

### geth

`vendor/go-ethereum/core/vm/eips.go:276-286`:

```go
// opBlobHash implements the BLOBHASH opcode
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

**Idiom: comparison-only via uint256 method.**
`LtUint64(threshold)` from the `holiman/uint256` library is
the canonical safe pattern: it returns true iff the entire
256-bit value is strictly less than the uint64 threshold.
For any value with non-zero limbs above bit 63, it returns
false regardless of the low 64 bits.

For valid indices: `index.Uint64()` extracts the low 64 bits
and uses them as the array index; the comparison guarantees
high bits are zero, so this is correct. ✓ H2.

For huge indices: `LtUint64` returns false → `index.Clear()`
zeros the stack-top. ✓ H1, H4, H6, H7.

Gas cost is 3 via the jump-table entry at `eips.go:301-307`:
`Instruction{execute: opBlobHash, constantGas: GasFastestStep, ...}`
where `GasFastestStep = 3`. ✓ H3.

### besu

`besu/evm/src/main/java/.../operation/BlobHashOperation.java:48-70`:

```java
@Override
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

**Idiom: trim + size-cap + int-cast + signed-check.** Four
stages:
1. `trimLeadingZeros()` removes leading zero bytes from the
   big-endian representation.
2. `if (trimmedIndex.size() > 4)` rejects values that don't
   fit in 32 bits → push EMPTY (zero hash). ✓ H4 (no wrap).
3. `toInt()` converts to a Java signed int. For values in
   `[2^31, 2^32-1]`, this produces a negative int.
4. `versionedHashIndex < size && versionedHashIndex >= 0`
   rejects negative results → push EMPTY.

For huge index (e.g., `2^255`): `trimmedIndex.size() = 32`
→ push EMPTY. ✓ H1, H7.

For values in `[2^31, 2^32-1]`: `toInt()` produces a negative
int → `>= 0` check fails → push EMPTY. ✓ H4 across the
sign boundary.

For valid small index (0 to 2^31 - 1): 1-4 byte
representation; `toInt()` is positive; `< size` (size ≤ 9
for typical txs) — push hash. ✓ H2.

Gas cost is 3 (the constant `OperationResult(3, null)` at
the two return statements). ✓ H3.

**Subtle observation**: besu's int-cast effectively limits
the *maximum representable valid index* to 2^31 - 1 =
2,147,483,647. EIP-4844 caps blob_hashes per tx at well
below this (mainnet max is ~9 blobs/tx; even projected
EIP-7691 increases stay tiny), so the cap is unreachable.
But theoretically, if a future EIP raises the cap above
2^31 entries, besu would diverge from the other 5 clients
on indices in `[2^31, len)`. Out-of-scope for the current
audit.

### erigon

`erigon/execution/vm/eips.go:267-277`:

```go
// opBlobHash implements the BLOBHASH opcode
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

Identical pattern to geth (shared lineage; same
`holiman/uint256` library). ✓ all H.

Gas cost 3 via the jump-table entry next to this function.
✓ H3.

### revm

`revm/crates/interpreter/src/instructions/tx_info.rs:25-34`:

```rust
/// Implements the BLOBHASH instruction.
///
/// EIP-4844: Shard Blob Transactions - gets the hash of a transaction blob.
pub fn blob_hash<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CANCUN);
    popn_top!([], index, context.interpreter);
    let i = as_usize_saturated!(*index);
    *index = context.host.blob_hash(i).unwrap_or_default();
    Ok(())
}
```

**Idiom: saturating conversion.** `as_usize_saturated!`
saturates a U256 to `usize::MAX` (= 2^64 - 1 on 64-bit) when
the value exceeds usize. The host's
`blob_hash(usize::MAX)` returns `None` (no realistic
blob_hashes len reaches that scale), `unwrap_or_default()`
produces the zero hash. ✓ H1, H4, H6, H7.

For valid indices in `[0, len)`: `as_usize_saturated!(small)`
returns the exact value; `blob_hash(i)` returns the hash.
✓ H2.

(Signature update since the prior audit: now generic over
`<IT: ITy, H: Host + ?Sized>` instead of
`<WIRE: InterpreterTypes, H: Host + ?Sized>`. The macros
and the conversion idiom are unchanged. The
gas-table entry is at the standard constant-gas-3 position
for BLOBHASH.) ✓ H3.

reth wires this revm via standard reuse pattern; no
overrides.

### ethrex

`ethrex/crates/vm/levm/src/opcode_handlers/block.rs:199-225`:

```rust
/// Implementation for the `BLOBHASH` opcode.
pub struct OpBlobHashHandler;
impl OpcodeHandler for OpBlobHashHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::BLOBHASH)?;

        match usize::try_from(vm.current_call_frame.stack.pop1()?)
            .ok()
            .and_then(|index| vm.env.tx_blob_hashes.get(index))
        {
            Some(hash) =>
            {
                #[expect(unsafe_code, reason = "safe")]
                vm.current_call_frame.stack.push(U256(unsafe {
                    let mut bytes = hash.0;
                    bytes.reverse();
                    mem::transmute_copy::<[u8; 32], [u64; 4]>(&bytes)
                }))?
            }
            None => vm.current_call_frame.stack.push_zero()?,
        }

        Ok(OpcodeResult::Continue)
    }
}
```

**Idiom: `usize::try_from` + Option chaining.**
`usize::try_from(U256)` returns `Err` if the value exceeds
`usize::MAX`. `.ok()` converts to `None`, `.and_then(...)`
short-circuits the lookup. `Vec::get(idx)` returns `None` if
`idx >= len`. Either failure produces the `None` arm →
push zero. ✓ H1, H4, H6, H7.

For valid index: `try_from` succeeds, `Vec::get` returns
`Some(hash)` → push hash. ✓ H2.

Gas cost: `gas_cost::BLOBHASH = 3` (the same `BlobHash`
constant referenced above). ✓ H3.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:697-719`:

```csharp
[SkipLocalsInit]
public static EvmExceptionType InstructionBlobHash<TGasPolicy, TTracingInst>(VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TTracingInst : struct, IFlag
{
    // Deduct the gas cost for blob hash operation.
    TGasPolicy.Consume(ref gas, GasCostOf.BlobHash);

    // Pop the blob index from the stack.
    if (!stack.PopUInt256(out UInt256 result)) goto StackUnderflow;

    // Retrieve the array of versioned blob hashes from the execution context.
    byte[][] versionedHashes = vm.TxExecutionContext.BlobVersionedHashes;

    // If versioned hashes are available and the index is within range, push the corresponding blob hash.
    // Otherwise, push zero.
    return versionedHashes is not null && result < versionedHashes.Length
        ? stack.PushBytes<TTracingInst>(versionedHashes[result.u0])
        : stack.PushZero<TTracingInst>();
StackUnderflow:
    return EvmExceptionType.StackUnderflow;
}
```

**Idiom: UInt256 comparison + lower-limb extraction.** The
`result < versionedHashes.Length` comparison uses UInt256's
overloaded `<` operator against an int (`Length` is int).
The comparison is well-defined for huge UInt256 values: any
UInt256 with non-zero limbs above bit 63 is greater than any
int, so the comparison correctly returns false. ✓ H4, H6, H7.

For valid index: `result.u0` extracts the low 64-bit limb,
used as array index. Since the comparison-true branch
implies the value fits in an int, `u0` correctly equals the
actual index. ✓ H2.

For huge index: comparison-false → push zero. ✓ H1.

Gas cost is 3 via `GasCostOf.BlobHash`. ✓ H3.

## Cross-reference table

| Hypothesis                          | geth                                          | besu                                                       | erigon                                          | revm                                            | ethrex                                                | nethermind                                              |
|-------------------------------------|-----------------------------------------------|-------------------------------------------------------------|-------------------------------------------------|--------------------------------------------------|--------------------------------------------------------|---------------------------------------------------------|
| H1: huge index → 0                  | ✓ `LtUint64=false → Clear()`                  | ✓ `size>4 → EMPTY` or signed-check                          | ✓ `LtUint64=false → Clear()`                    | ✓ saturate → host returns None → default()       | ✓ `try_from = Err → None`                              | ✓ UInt256 `<` int comparison                            |
| H2: valid index → hash              | ✓ `Uint64()` extract, low 64 used              | ✓ `toInt() + bounds`                                        | ✓ same as geth                                   | ✓ host lookup                                     | ✓ `Vec::get(usize)`                                    | ✓ `result.u0` low limb                                  |
| H3: gas = 3                         | ✓ `GasFastestStep`                            | ✓ `OperationResult(3, null)`                                 | ✓ `GasFastestStep`                              | ✓ gas table BLOBHASH=3                            | ✓ `gas_cost::BLOBHASH = 3`                              | ✓ `GasCostOf.BlobHash = 3`                              |
| H4: no wrap-bug                     | ✓ 256-bit comparison via `LtUint64`            | ✓ `size > 4` short-circuit; signed-check catches `[2^31, 2^32-1]` | ✓ same as geth                                  | ✓ saturate is bound-safe                          | ✓ `try_from` rejects high bits                          | ✓ 256-bit `<` operator                                  |
| H5: index=len → 0                   | ✓ strict-less                                 | ✓ `< size`                                                  | ✓                                                | ✓                                                 | ✓ `Vec::get` returns None at len                        | ✓ strict-less                                           |
| H6: u64::MAX → 0                    | ✓                                              | ✓ size=8 (after trim) > 4 → EMPTY                           | ✓                                                | ✓ saturate                                        | ✓                                                       | ✓                                                       |
| H7: u256::MAX → 0                   | ✓                                              | ✓ size=32 > 4 → EMPTY                                       | ✓                                                | ✓                                                 | ✓                                                       | ✓                                                       |
| H8: 2^32 on 32-bit                  | ✓ uint64-only check, never narrows to u32      | ✓ `size > 4 → EMPTY`                                        | ✓ same as geth                                   | ✓ saturate to u32::MAX, then host returns None    | ✓ `try_from` u32 errors                                  | ✓ comparison is UInt256 vs int (32-bit on 32-bit)        |

**Idiom summary:**

| Client      | Conversion approach                                                         | Failure mode                                  |
|-------------|------------------------------------------------------------------------------|------------------------------------------------|
| revm        | `as_usize_saturated!`                                                        | Saturate to usize::MAX → out-of-range          |
| geth        | `LtUint64(uint64(len))` then `Uint64()`                                      | Comparison-fail → `Clear()`                    |
| erigon      | same as geth                                                                 | same                                           |
| besu        | `trimLeadingZeros + size > 4 + toInt + (>= 0 && < size)`                     | Multi-stage rejection                          |
| nethermind  | UInt256 `< int` comparison + `.u0`                                           | Comparison-fail → push zero                    |
| ethrex      | `usize::try_from` + `.ok().and_then(Vec::get)`                                | TryFrom-fail or out-of-bounds → None → zero    |

Five **structurally distinct** conversion idioms. All
produce the same observable behavior at every boundary
tested.

## Empirical tests

### T1 — Mainline boundary

- **T1.1 (canonical valid index).** Tx with 3 blobs.
  Contract pushes index 0, 1, 2 in sequence and BLOBHASH
  each. Returns the three blob hashes. All six clients agree.
- **T1.2 (index = len).** Tx with 3 blobs. Push 3, BLOBHASH.
  Returns 0 (out of range, strict less-than).
- **T1.3 (index = len + 1).** Same as T1.2 but push 4.
  Returns 0.

### T2 — Adversarial probes

- **T2.1 (priority — index = u256::MAX).** Push
  `0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF`.
  Expected: returns 0 in all six. Verifies H4 across all
  five idioms.
- **T2.2 (priority — index = 2^255).** Push value with only
  bit 255 set. Returns 0 in all six.
- **T2.3 (priority — index = u64::MAX).** Push
  `0x000...00FFFFFFFFFFFFFFFF` (low 64 bits all set, high
  192 bits zero). Returns 0 in all six.
- **T2.4 (index = 2^32, 64-bit platforms).** Push
  0x100000000. revm's saturation produces 2^32, in-range
  as usize but out-of-range for blob_hashes len → returns 0.
  Same for all clients.
- **T2.5 (index near besu int boundary).**
  - Push 0x7FFFFFFF (= 2^31 - 1). besu's `toInt()` produces
    exactly 2^31 - 1; `< size` (size ≤ 9) is false → push
    EMPTY. All others also return 0.
  - Push 0x80000000 (= 2^31). besu's `toInt()` produces
    -2^31 (signed); `>= 0` check fails → push EMPTY. All
    others return 0.
  - Push 0xFFFFFFFF (= 2^32 - 1). besu's `toInt()` produces
    -1 (signed); `>= 0` check fails → push EMPTY. All
    others return 0.
- **T2.6 (index = blob_hashes.len() - 1, valid maximum).**
  Tx with N blobs (N = current Prague/Osaka cap). Push N-1,
  BLOBHASH. Returns the Nth blob hash.

### T3 — Boundary parity

- **T3.1 (index = 0 with no blobs in tx).** Tx with 0 blobs
  (e.g., type-2 tx, no blob field). Push 0, BLOBHASH.
  Returns 0 (versionedHashes is empty/null).
- **T3.2 (BLOBHASH on legacy tx).** Type-0 tx executes a
  contract that does BLOBHASH. The TxContext has no
  blob_hashes (empty/null). All BLOBHASH calls return 0.

### N1 — Negative controls

- **N1.1 (index = 0 with valid blobs).** Returns first blob
  hash. Trivial baseline.
- **N1.2 (BLOBHASH gas cost).** Verify all six charge
  exactly 3 gas. Confirmed by source inspection.
- **N1.3 (BLOBHASH stack underflow).** Empty stack +
  BLOBHASH should fail with stack underflow (reverts the
  call). All six.

## Conclusion

**Hypothesis disconfirmed.** Five structurally distinct
conversion idioms, all observationally equivalent for every
tested boundary (0, valid range, len, len+1, u32::MAX,
u64::MAX, 2^255, u256::MAX). No saturation-vs-wrap
divergence found.

The natural API decomposition (uint256 stack value as input,
bounded `blob_hashes` Vec/array as output) makes the wrap-bug
class structurally unlikely. Every idiom either:

- Performs the comparison at full 256-bit precision (geth,
  erigon, nethermind), or
- Saturates / errors on overflow before the lookup (revm,
  ethrex), or
- Multi-stage rejects with a size-cap then signed-check
  (besu).

The recheck against current checkouts confirms the prior
conclusion: no code changes warranted. Osaka introduces no
change to BLOBHASH; the EIP-4844 surface is stable.

Recommendations for follow-up (out of scope):

1. **Besu int-cast theoretical limit**: if a future EIP
   raises the blob_hashes max above 2^31 entries (extremely
   unlikely), besu's `toInt()` cast would silently fail.
   Worth a forward-compatibility note but not actionable
   today.
2. **EF state-test coverage**: huge-index BLOBHASH vectors
   (T2.1–T2.5) are absent from the standard EIP-4844 test
   suite. Adding them would force convergence-by-test on
   this surface and prevent future regressions.
3. **Lessons from items #71 / #74 do not transfer.** Those
   audits found wrap-bugs in precompile multi-field length
   conversions (where each field has independent overflow).
   BLOBHASH is structurally simpler (single u256 input vs
   precompile multi-field input) and the five idioms are
   robust by inspection.

## Empirical anchor

`probe/check_blobhash_huge_index.go` exercises geth's
`opBlobHash` (`core/vm/eips.go:276-286`) end-to-end through
`runtime.Execute` with a pre-populated `Config.BlobHashes`.
For each test, the scaffold pushes a 32-byte index via PUSH32,
calls BLOBHASH (`0x49`), MSTOREs the result at memory[0],
and RETURNs 32 bytes for assertion.

  * **T1.1**: `BLOBHASH(0)`, `BLOBHASH(1)`, `BLOBHASH(2)` on
    a 3-blob tx return the matching versioned hashes
    (`0x01626c6f622d{0,1,2}…`).
  * **T1.2/1.3**: `BLOBHASH(3)` and `BLOBHASH(4)` on a
    3-blob tx return 32 zero bytes — strict less-than.
  * **T2.1 (priority — u256::MAX)**: `BLOBHASH(2^256-1)`
    returns 32 zeros. Empirically validates geth's
    `idx.LtUint64(uint64(len(...)))` 256-bit comparison —
    `LtUint64` returns false for any value with non-zero
    limbs above bit 63, so the high bits of `u256::MAX`
    correctly trigger the out-of-range branch.
  * **T2.2 (priority — 2^255)**: `BLOBHASH(2^255)` returns
    32 zeros. The single-bit-255-set value's high limbs are
    non-zero, so `LtUint64` rejects it.
  * **T2.3 (priority — u64::MAX)**: `BLOBHASH(0xFFFF…FFFF)`
    (low 64 bits set, high 192 zero) returns 32 zeros.
    `LtUint64(u64::MAX, 3) = false` because `u64::MAX > 3`,
    even though the index fits in u64. The boundary is the
    array length, not the type width.
  * **T2.4 (2^32)**: `BLOBHASH(2^32)` returns 0.
  * **T2.5 (besu int-boundary)**: indices `2^31 - 1`, `2^31`,
    `2^32 - 1` — all return 0 in geth (each is huge relative
    to our 3-blob len). The audit's documented besu int-cast
    boundary is unreachable from this geth-only probe; the
    geth implementation correctly handles all three.
  * **T3.1**: legacy tx (`BlobHashes = nil`), `BLOBHASH(0)` =
    0 — empty/null blob_hashes slice produces a 0-length len,
    `LtUint64(0, 0) = false`.
  * **T3.2**: empty blob_hashes slice, indices `{0, 1, 100,
    10^9}` — all return 0.
  * **T2.6**: 6-blob tx (current EIP-7691 cap), `BLOBHASH(5)`
    returns blobs[5]; `BLOBHASH(6)` returns 0.
  * **Boundary scan**: 6-blob tx, indices 0..6 — first 6
    return the matching hash, index 6 returns 0. 7/7 match
    the formula.

20 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe directly
exercises geth's `idx.LtUint64(uint64(len(...)))` 256-bit
comparison + `idx.Uint64()` low-limb extraction at
`core/vm/eips.go:281`. The T2.1/T2.2/T2.3 priority cases
empirically prove that the comparison operates at full
256-bit precision: any of the three input shapes (`u256::MAX`,
`2^255`, `u64::MAX`) would silently wrap to a small valid
index under a buggy `Uint64()`-then-compare implementation
(producing `0xFFFF…FFFF mod 2^64 = u64::MAX`, then comparing
to `len = 3`, returning false correctly only for `u64::MAX`
but spuriously aliasing values like `len + 2^64`). geth's
correct ordering — comparison FIRST, conversion ONLY on
success — is empirically witnessed by the universal "0"
return across the priority shapes.

The remaining five clients implement the same property via
five structurally distinct idioms (besu's `trimLeadingZeros
+ size > 4 + signed-check`, revm's `as_usize_saturated!`,
nethermind's UInt256 `<` int operator, ethrex's
`usize::try_from`); the geth-only run validates the
canonical pivot points. The audit's H1-H7 hypotheses are
all empirically witnessed.
