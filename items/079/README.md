---
status: final
impact: none
last_update: 2026-05-08
builds_on: [12, 75]
eips: [EIP-1052, EIP-2929, EIP-7702, EIP-7928]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 79: EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on EIP-7702-delegated accounts at Prague/Osaka

## Summary

Six-client audit of EXTCODESIZE (`0x3B`), EXTCODEHASH (`0x3F`),
and EXTCODECOPY (`0x3C`) when the queried address is an
EIP-7702 authority whose on-chain code is the 23-byte
`0xef0100 ‖ target_address` delegation designator. Per EIP-7702
spec, the EXTCODE* opcodes must expose the **raw on-chain bytes**
of the authority — not the resolved target's code. Only
CALL/CALLCODE/DELEGATECALL/STATICCALL trigger the
delegation-resolution one-hop dispatch. All six clients
implement this distinction by maintaining two parallel state-code
accessors: a raw one (used by EXTCODE* and most opcodes) and a
delegation-resolving one (used only by CALL-family dispatch).

Expected outputs against a non-zero authority A → target B:
- `EXTCODESIZE(A) = 23` (NOT `len(code_B)`)
- `EXTCODEHASH(A) = keccak256(0xef0100 ‖ B)` (NOT `keccak256(code_B)`)
- `EXTCODECOPY(A, dest, src, len)` reads the 23-byte marker, NOT B's code

Expected against zero-address authority (de-delegation): code
cleared, codeHash reset to `keccak256("")`. EIP-1052's empty-account
predicate then determines whether EXTCODEHASH returns 0 or
`keccak256("")` — typically `keccak256("")` because the auth tuple
itself bumps the authority's nonce.

nethermind is distinctive in two ways: (1) consolidates raw and
resolving into one method `GetCachedCodeInfo(addr, followDelegation,
spec)` parameterized by an explicit flag (every EXTCODE* call site
passes `followDelegation: false`); and (2) applies a peephole
optimization for `EXTCODESIZE; ISZERO/GT-with-0/EQ-with-0` patterns
using `WorldState.IsContract(addr)` (defined as `codeHash !=
keccak256("")`) instead of computing the actual code length —
observationally equivalent because every authorization path keeps
codeHash and stored bytes in lock-step. Status `source-code-reviewed`,
impact `none`. Osaka introduces no change to these three opcodes.

revm still has a dead-code `EIP7702_MAGIC_HASH` constant declared
in `crates/bytecode/src/eip7702.rs:7` that is never referenced
(only `EIP7702_MAGIC` and `EIP7702_MAGIC_BYTES` are used in
`bytecode/mod.rs`). The actual codeHash computation is
`keccak256(designator)` via standard `hash_slow()`. Persistent
cleanliness item, not a correctness bug.

## Question

For a Prague/Osaka (Fusaka EL) state where authority A has been
authorized via a type-4 (SET_CODE) transaction to delegate to a
non-zero target B, and a separate authority Z has been
de-delegated by authorizing it to the zero address, do all six
clients agree on:

  1. `EXTCODESIZE(A) = 23` — the on-chain raw byte length, NOT
     `len(code_B)`?
  2. `EXTCODEHASH(A) = keccak256(0xef0100 ‖ B)` — the hash of
     the designator marker, NOT `keccak256(code_B)`?
  3. `EXTCODECOPY(A, dest, src, len)` reads from the 23-byte
     marker (with zero-fill past index 23), NOT from B's code?
  4. Zero-address de-delegation: `EXTCODESIZE(Z) = 0`,
     `EXTCODEHASH(Z) = keccak256("")` if Z has nonce ≥ 1
     (typical because the auth tuple itself bumps the nonce), or
     `0` if Z is otherwise empty per EIP-1052?
  5. `EXTCODECOPY(Z, ...)` writes zero bytes (and zero-fills
     beyond)?
  6. EIP-2929 cold/warm access: each EXTCODE* call charges 2600
     gas on first access to the address, 100 gas thereafter,
     with no implicit charging of the delegation target?
  7. Six clients each maintain a raw vs resolving accessor
     dichotomy, with EXTCODE* invoking the raw side?
  8. nethermind's `EXTCODESIZE {ISZERO|GT-with-0|EQ-with-0}`
     peephole using `IsContract(addr)` is observationally
     equivalent to the non-peephole path on every delegated
     state?
  9. Each client stores the 23-byte designator at
     authorization-apply time and updates `codeHash` to
     `keccak256(designator)` in lock-step, with no client using
     a synthetic or pre-computed magic-hash constant in place
     of the real keccak?
  10. Osaka introduces no change to these three opcodes
      (EXTCODE* semantics are inherited from Prague unchanged)?

## Hypotheses

- **H1.** All six clients use a non-resolving (raw) state-code
  accessor for EXTCODESIZE/EXTCODEHASH/EXTCODECOPY. The opcode
  must return the on-chain bytes of the authority address, not
  the resolved target's code. Spec rationale: EIP-7702 §8 calls
  out that delegation resolution applies to dispatch (CALL
  family), not to introspection (EXTCODE*).
- **H2.** All six clients store the 23-byte `0xef0100 ‖ target`
  designator into the authority's code field at
  authorization-apply time and compute `codeHash =
  keccak256(designator)` in lock-step. No client uses a
  synthetic or magic-hash constant.
- **H3.** Zero-address authorization is a de-delegation primitive:
  it clears the authority's code (sets to empty) and resets
  `codeHash` to `keccak256("")`. EXTCODE* against the de-delegated
  authority subsequently observes a code-less account.
- **H4.** EIP-1052's empty-account predicate (used by EXTCODEHASH
  to decide between returning `0` and `keccak256("")`) factors in
  nonce, balance, and codeHash. A de-delegated authority typically
  has nonce ≥ 1 (because the auth tuple itself bumps the nonce
  before clearing the code), so EXTCODEHASH returns
  `keccak256("")`, not 0.
- **H5.** EIP-2929 access charges are levied against the
  authority address only. EXTCODE* does NOT implicitly charge
  for access to the delegation target. Target access is a
  CALL-dispatch concern (see item #12 for the full
  delegation+2929 matrix).
- **H6.** nethermind's `IsContract(addr)` predicate (`codeHash !=
  keccak256("")`) agrees with `EXTCODESIZE != 0` in every valid
  state across all six authorization-apply paths. The peephole
  optimization for `EXTCODESIZE {ISZERO|GT-0|EQ-0}` is
  observationally equivalent.
- **H7.** EXTCODECOPY past the 23-byte boundary zero-fills
  correctly in all six clients. `EXTCODECOPY(A, 0, 0, 32)`
  writes the 23-byte marker followed by 9 zero bytes;
  `EXTCODECOPY(A, 0, 23, 32)` writes 32 zero bytes.
- **H8.** Osaka introduces no change to EXTCODE* semantics.
  EIP-7702 was finalized at Prague; Osaka does not modify the
  dispatch or introspection rules for delegated accounts.

## Findings

### geth

geth's three handlers live in `core/vm/instructions.go:333-415`
and explicitly use the raw `evm.StateDB` accessors:

```go
// core/vm/instructions.go:333-337
func opExtCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    slot := scope.Stack.peek()
    slot.SetUint64(uint64(evm.StateDB.GetCodeSize(slot.Bytes20())))
    return nil, nil
}

// core/vm/instructions.go:360-378
func opExtCodeCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        stack      = scope.Stack
        a          = stack.pop()
        memOffset  = stack.pop()
        codeOffset = stack.pop()
        length     = stack.pop()
    )
    uint64CodeOffset, overflow := codeOffset.Uint64WithOverflow()
    if overflow {
        uint64CodeOffset = math.MaxUint64
    }
    addr := common.Address(a.Bytes20())
    code := evm.StateDB.GetCode(addr)
    codeCopy := getData(code, uint64CodeOffset, length.Uint64())
    scope.Memory.Set(memOffset.Uint64(), length.Uint64(), codeCopy)

    return nil, nil
}

// core/vm/instructions.go:406-415
func opExtCodeHash(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    slot := scope.Stack.peek()
    address := common.Address(slot.Bytes20())
    if evm.StateDB.Empty(address) {
        slot.Clear()
    } else {
        slot.SetBytes(evm.StateDB.GetCodeHash(address).Bytes())
    }
    return nil, nil
}
```

The contrast with the resolving path is explicit at
`core/vm/evm.go:639-666`:

```go
// core/vm/evm.go:639-651
func (evm *EVM) resolveCode(addr common.Address) []byte {
    code := evm.StateDB.GetCode(addr)
    if !evm.chainRules.IsPrague {
        return code
    }
    if target, ok := types.ParseDelegation(code); ok {
        // Note we only follow one level of delegation.
        return evm.StateDB.GetCode(target)
    }
    return code
}

// core/vm/evm.go:657-666
func (evm *EVM) resolveCodeHash(addr common.Address) common.Hash {
    if evm.chainRules.IsPrague {
        code := evm.StateDB.GetCode(addr)
        if target, ok := types.ParseDelegation(code); ok {
            // Note we only follow one level of delegation.
            return evm.StateDB.GetCodeHash(target)
        }
    }
    return evm.StateDB.GetCodeHash(addr)
}
```

`resolveCode` and `resolveCodeHash` are called from CALL /
CALLCODE / DELEGATECALL / STATICCALL dispatch sites
(`evm.go:302`, `:309`, `:367`, `:411`, `:462`) but never from the
EXTCODE* handlers. The dichotomy is preserved by call-site
discipline.

Authorization-apply at `core/state_transition.go:644-668`:

```go
func (st *stateTransition) applyAuthorization(auth *types.SetCodeAuthorization) error {
    authority, err := st.validateAuthorization(auth)
    if err != nil {
        return err
    }

    if st.state.Exist(authority) {
        st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)
    }

    // Update nonce and account code.
    st.state.SetNonce(authority, auth.Nonce+1, tracing.NonceChangeAuthorization)
    if auth.Address == (common.Address{}) {
        // Delegation to zero address means clear.
        st.state.SetCode(authority, nil, tracing.CodeChangeAuthorizationClear)
        return nil
    }

    // Otherwise install delegation to auth.Address.
    st.state.SetCode(authority, types.AddressToDelegation(auth.Address), tracing.CodeChangeAuthorization)

    return nil
}
```

`types.AddressToDelegation(target)` produces
`append([0xef, 0x01, 0x00], target...)` — exactly the 23-byte
designator. `SetCode(authority, marker)` updates both the code
field and the codeHash field via the StateDB layer; for the
zero-address path, `SetCode(authority, nil)` clears code and
sets codeHash to `keccak256("")`.

### besu

besu uses one operation class per opcode in
`evm/src/main/java/org/hyperledger/besu/evm/operation/`. All
three use `account.getCode()` / `account.getCodeHash()` which
return raw on-chain bytes (besu does not have a delegation-aware
variant of these methods on the `Account` interface):

```java
// ExtCodeSizeOperation.java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    try {
        final Address address = Words.toAddress(frame.popStackItem());
        final boolean accountIsWarm =
            frame.warmUpAddress(address) || gasCalculator().isPrecompile(address);
        final long cost = cost(accountIsWarm);
        if (frame.getRemainingGas() < cost) {
            return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
        } else {
            final Account account = getAccount(address, frame);

            Bytes codeSize = (account == null) ? Bytes.EMPTY : Words.intBytes(account.getCode().size());
            frame.pushStackItem(codeSize);

            return new OperationResult(cost, null);
        }
    } catch (...) { ... }
}

// ExtCodeHashOperation.java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    try {
        final Address address = Words.toAddress(frame.popStackItem());
        final boolean accountIsWarm =
            frame.warmUpAddress(address) || gasCalculator().isPrecompile(address);
        final long cost = cost(accountIsWarm);
        if (frame.getRemainingGas() < cost) {
            return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
        }

        final Account account = getAccount(address, frame);

        if (account == null || account.isEmpty()) {
            frame.pushStackItem(Bytes.EMPTY);
        } else {
            frame.pushStackItem(account.getCodeHash().getBytes());
        }
        return new OperationResult(cost, null);
    } catch (...) { ... }
}

// ExtCodeCopyOperation.java
public OperationResult execute(final MessageFrame frame, final EVM evm) {
    final Address address = Words.toAddress(frame.popStackItem());
    final long memOffset = clampedToLong(frame.popStackItem());
    final long sourceOffset = clampedToLong(frame.popStackItem());
    final long numBytes = clampedToLong(frame.popStackItem());

    final boolean accountIsWarm =
        frame.warmUpAddress(address) || gasCalculator().isPrecompile(address);
    final long cost = cost(frame, memOffset, numBytes, accountIsWarm);
    if (frame.getRemainingGas() < cost) {
        return new OperationResult(cost, ExceptionalHaltReason.INSUFFICIENT_GAS);
    }

    final Account account = getAccount(address, frame);
    final Bytes code = account != null ? account.getCode() : Bytes.EMPTY;

    frame.writeMemory(memOffset, sourceOffset, numBytes, code);

    return new OperationResult(cost, null);
}
```

`Account.getCode()` returns the raw on-chain bytes; for a
delegated authority, that's exactly the 23-byte designator. The
delegation-resolving call site is `CodeDelegationHelper.getTarget(...)`
in the message-call processor, invoked from CALL/CALLCODE/etc.,
not from EXTCODE*.

EIP-1052 empty-account handling: `account == null ||
account.isEmpty()` covers both the non-existent and
empty-but-existent cases, returning `Bytes.EMPTY` (which the
framework normalizes to a 32-byte zero word on the stack).

### erigon

erigon's three handlers live in
`execution/vm/instructions.go:546-666` with EIP-7928 BAL
recording added on top of the geth-derived structure:

```go
// execution/vm/instructions.go:546-557
func opExtCodeSize(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    addr := scope.peekAddress()
    slot := scope.Stack.peek()
    // BAL: EXTCODESIZE is a real state access per EIP-7928.
    evm.IntraBlockState().MarkAddressAccess(addr, false)
    codeSize, err := evm.IntraBlockState().GetCodeSize(addr)
    if err != nil {
        return pc, nil, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
    slot.SetUint64(uint64(codeSize))
    return pc, nil, nil
}

// execution/vm/instructions.go:580-602
func opExtCodeCopy(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    addr := scope.peekAddress()
    stack := &scope.Stack
    stack.pop() // consume addr
    memOffset := stack.pop()
    codeOffset := stack.pop()
    length := stack.pop()
    // BAL: EXTCODECOPY is a real state access per EIP-7928.
    evm.IntraBlockState().MarkAddressAccess(addr, false)
    len64 := length.Uint64()

    code, err := evm.IntraBlockState().GetCode(addr)
    if err != nil {
        return pc, nil, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }

    codeOffset64, overflow := codeOffset.Uint64WithOverflow()
    if overflow {
        codeOffset64 = math.MaxUint64
    }
    scope.Memory.SetFromData(memOffset.Uint64(), len64, codeOffset64, code)
    return pc, nil, nil
}

// execution/vm/instructions.go:641-666 (with comment block 604-640)
// (7) Caller tries to get the code hash of a delegated account, the result should be
// equal the result of calling extcodehash on the account directly.
func opExtCodeHash(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    address := scope.peekAddress()
    slot := scope.Stack.peek()

    // BAL: EXTCODEHASH is a real state access per EIP-7928 — mark as
    // non-revertable.  Also ensures non-existent accounts appear in the BAL
    // when Empty() returns true and GetCodeHash is never called.
    evm.IntraBlockState().MarkAddressAccess(address, false)

    empty, err := evm.IntraBlockState().Empty(address)
    if err != nil {
        return pc, nil, err
    }
    if empty {
        slot.Clear()
    } else {
        var codeHash accounts.CodeHash
        codeHash, err = evm.IntraBlockState().GetCodeHash(address)
        // ...
    }
    return pc, nil, nil
}
```

Three observations:

1. **Comment (7) explicitly documents the spec contract** that
   "the code hash of a delegated account ... should be equal the
   result of calling extcodehash on the account directly" — i.e.,
   no resolution. erigon uses the raw `GetCodeHash` accessor.
2. **EIP-7928 BAL recording** via `MarkAddressAccess(addr, false)`
   tags the authority address (the one being inspected), not any
   delegation target. The `false` flag indicates a non-write
   access. Matches spec.
3. **Resolving accessors** `IntraBlockState.ResolveCodeHash` and
   `IntraBlockState.ResolveCode` (in
   `execution/state/intra_block_state.go:788-803`) are called
   from CALL-family handlers and never from EXTCODE*.

### revm

revm's three handlers live in
`crates/interpreter/src/instructions/host.rs:59-122` and use
direct field access on the loaded account:

```rust
// host.rs:59-66
pub fn extcodesize<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([], top, context.interpreter);
    let address = top.into_address();
    let account = load_account(&mut context.interpreter.gas, context.host, address, true)?;
    // safe to unwrap because we are loading code
    *top = U256::from(account.code.as_ref().unwrap().len());
    Ok(())
}

// host.rs:69-82
pub fn extcodehash<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CONSTANTINOPLE);
    popn_top!([], top, context.interpreter);
    let address = top.into_address();
    let account = load_account(&mut context.interpreter.gas, context.host, address, false)?;
    // if account is empty, code hash is zero
    let code_hash = if account.is_empty() {
        B256::ZERO
    } else {
        account.code_hash
    };
    *top = code_hash.into_u256();
    Ok(())
}

// host.rs:87-123
pub fn extcodecopy<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn!(
        [address, memory_offset, code_offset, len_u256],
        context.interpreter
    );
    let address = address.into_address();

    let len = as_usize_or_fail!(context.interpreter, len_u256);
    gas!(
        context.interpreter,
        context.host.gas_params().extcodecopy(len)
    );

    let mut memory_offset_usize = 0;
    if len != 0 {
        memory_offset_usize = as_usize_or_fail!(context.interpreter, memory_offset);
        context
            .interpreter
            .resize_memory(context.host.gas_params(), memory_offset_usize, len)?;
    }

    let account = load_account(&mut context.interpreter.gas, context.host, address, true)?;
    let code = account.code.as_ref().unwrap().original_bytes();

    let code_offset_usize = min(as_usize_saturated!(code_offset), code.len());

    context
        .interpreter
        .memory
        .set_data(memory_offset_usize, code_offset_usize, len, &code);
    Ok(())
}
```

`account.code` is the raw bytecode field in the loaded `Account`
struct — for a delegated authority, that's the 23-byte
`Bytecode::Eip7702(target)` variant. `.original_bytes()` returns
the underlying 23-byte slice (`0xef0100 ‖ target`). `account.code_hash`
is the cached `keccak256(designator)`.

The bytecode constants for EIP-7702 are in
`crates/bytecode/src/eip7702.rs`:

```rust
pub const EIP7702_MAGIC_HASH: B256 =
    b256!("0xeadcdba66a79ab5dce91622d1d75c8cff5cff0b96944c3bf1072cd08ce018329");
pub const EIP7702_MAGIC: u16 = 0xEF01;
pub const EIP7702_VERSION: u8 = 0x00;
pub const EIP7702_MAGIC_BYTES: &[u8] = &hex!("ef01");
```

`EIP7702_MAGIC_HASH` is declared but never referenced (grep
across `crates/` shows the only usages are the declaration line
itself). Only `EIP7702_MAGIC_BYTES` and `EIP7702_VERSION` are
used at `crates/bytecode/src/bytecode/mod.rs:160`,`:177`,`:192`
for designator detection and construction. The actual codeHash
is computed as `keccak256(designator)` via the standard
`Bytecode` `hash_slow()` path. **Latent cleanliness item**, not
a correctness bug — if any code path mistakenly used the magic
constant, every delegated account would share a single codeHash
and break state-root consensus globally. Worth a periodic
re-grep.

reth wires this revm via the standard reuse pattern; no
EXTCODE* logic is overridden.

### ethrex

ethrex's three handlers live in
`crates/vm/levm/src/opcode_handlers/environment.rs:286-400`
and route through the `vm.db` accessors:

```rust
// environment.rs:287-308 (EXTCODESIZE)
pub struct OpExtCodeSizeHandler;
impl OpcodeHandler for OpExtCodeSizeHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let address = word_to_address(vm.current_call_frame.stack.pop1()?);
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::extcodesize(
                vm.substate.add_accessed_address(address),
            )?)?;

        // State access AFTER gas check passes (using optimized code length lookup)
        let account_code_length = vm.db.get_code_length(address)?.into();

        // Record address touch for BAL (after gas check passes)
        if let Some(recorder) = vm.db.bal_recorder.as_mut() {
            recorder.record_touched_address(address);
        }

        vm.current_call_frame.stack.push(account_code_length)?;

        Ok(OpcodeResult::Continue)
    }
}

// environment.rs:312-361 (EXTCODECOPY)
pub struct OpExtCodeCopyHandler;
impl OpcodeHandler for OpExtCodeCopyHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let [address, dst_offset, src_offset, len] = *vm.current_call_frame.stack.pop()?;
        let address = word_to_address(address);
        let (len, dst_offset) = size_offset_to_usize(len, dst_offset)?;
        let src_offset = u256_to_usize(src_offset).unwrap_or(usize::MAX);

        vm.current_call_frame
            .increase_consumed_gas(gas_cost::extcodecopy(
                len,
                calculate_memory_size(dst_offset, len)?,
                vm.current_call_frame.memory.len(),
                vm.substate.add_accessed_address(address),
            )?)?;

        // Record address touch for BAL (after gas check passes)
        if let Some(recorder) = vm.db.bal_recorder.as_mut() {
            recorder.record_touched_address(address);
        }

        // Ensure the account is loaded even for size=0, so that access tracking
        // (used by parallel BAL validation) records this address.
        let _ = vm.db.get_account(address)?;

        if len > 0 {
            let data = vm
                .db
                .get_account_code(address)?
                .bytecode
                .get(src_offset..)
                .unwrap_or_default();
            let data = data.get(..len).unwrap_or(data);

            vm.current_call_frame.memory.store_data(dst_offset, data)?;
            if data.len() < len {
                vm.current_call_frame
                    .memory
                    .store_zeros(dst_offset + data.len(), len - data.len())?;
            }
        }

        Ok(OpcodeResult::Continue)
    }
}

// environment.rs:364-400 (EXTCODEHASH)
pub struct OpExtCodeHashHandler;
impl OpcodeHandler for OpExtCodeHashHandler {
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        let address = word_to_address(vm.current_call_frame.stack.pop1()?);
        vm.current_call_frame
            .increase_consumed_gas(gas_cost::extcodehash(
                vm.substate.add_accessed_address(address),
            )?)?;

        let account = vm.db.get_account(address)?;
        let account_is_empty = account.is_empty();
        let account_code_hash = account.info.code_hash.0;

        if let Some(recorder) = vm.db.bal_recorder.as_mut() {
            recorder.record_touched_address(address);
        }

        if account_is_empty {
            vm.current_call_frame.stack.push_zero()?;
        } else {
            vm.current_call_frame.stack.push(/* big-endian U256 of code_hash */)?;
        }
        // ...
    }
}
```

Three observations:

1. **Raw accessors throughout.** `db.get_code_length(addr)`,
   `db.get_account_code(addr).bytecode`, `db.get_account(addr).info.code_hash`
   all read the on-chain bytes/hash without delegation
   resolution. The resolving accessor `eip7702_get_code(...)` in
   `vm/levm/src/utils.rs` is called from CALL handlers only.
2. **EIP-7928 BAL recording** via `bal_recorder.record_touched_address(address)`
   tags the authority address. Same convention as erigon.
3. **EIP-1052 empty-account check** via `account.is_empty()` —
   pushes zero for empty, the raw `code_hash` (big-endian as a
   U256 word) for non-empty.

The 23-byte designator construction at authorization-apply time
is in `vm/levm/src/utils.rs:374-378`:

```rust
let code = if auth_tuple.address != Address::zero() {
    delegation_bytes.into()
} else {
    Bytes::new()
};
```

Followed by `update_account_bytecode` which sets both the
code field and the code_hash field (computed as
`keccak256(code)` lazily in the `Code` struct).

### nethermind

nethermind's handlers live in
`Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:151-303`
(EXTCODECOPY and EXTCODESIZE) and
`EvmInstructions.Environment.cs:603-628` (EXTCODEHASH). All
three pass `followDelegation: false` to the unified
`GetCachedCodeInfo` accessor:

```csharp
// EvmInstructions.CodeCopy.cs:151-210 (EXTCODECOPY)
public static EvmExceptionType InstructionExtCodeCopy<TGasPolicy, TTracingInst>(...)
{
    IReleaseSpec spec = vm.Spec;
    Address address = stack.PopAddress();
    if (address is null ||
        !stack.PopUInt256(out UInt256 a, out UInt256 b, out UInt256 result))
        goto StackUnderflow;

    TGasPolicy.ConsumeDataCopyGas(ref gas, isExternalCode: true,
        spec.GasCosts.ExtCodeCost,
        GasCostOf.Memory * EvmCalculations.Div32Ceiling(in result, out bool outOfGas));
    if (outOfGas) goto OutOfGas;

    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, spec, in vm.VmState.AccessTracker, vm.TxTracer.IsTracingAccess, address))
        goto OutOfGas;

    if (!result.IsZero) {
        if (!TGasPolicy.UpdateMemoryCost(ref gas, in a, result, vm.VmState))
            goto OutOfGas;

        vm.WorldState.AddAccountRead(address);

        CodeInfo codeInfo = vm.CodeInfoRepository
            .GetCachedCodeInfo(address, followDelegation: false, spec, out _);

        ReadOnlySpan<byte> externalCode = codeInfo.CodeSpan;
        ZeroPaddedSpan slice = externalCode.SliceWithZeroPadding(in b, (int)result);
        if (!vm.VmState.Memory.TrySave(in a, in slice)) goto OutOfGas;
        // ...
    } else {
        vm.WorldState.AddAccountRead(address);
    }
    return EvmExceptionType.None;
    // ...
}

// EvmInstructions.CodeCopy.cs:229-303 (EXTCODESIZE with peephole)
public static EvmExceptionType InstructionExtCodeSize<TGasPolicy, TTracingInst>(...)
{
    IReleaseSpec spec = vm.Spec;
    TGasPolicy.Consume(ref gas, spec.GasCosts.ExtCodeCost);

    Address address = stack.PopAddress();
    if (address is null) goto StackUnderflow;

    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, spec, in vm.VmState.AccessTracker, vm.TxTracer.IsTracingAccess, address))
        goto OutOfGas;

    vm.WorldState.AddAccountRead(address);

    // Attempt a peephole optimization when tracing is not active and code is available.
    ReadOnlySpan<byte> codeSection = vm.VmState.Env.CodeInfo.CodeSpan;
    if (!TTracingInst.IsActive && programCounter < codeSection.Length)
    {
        bool optimizeAccess = false;
        Instruction nextInstruction = (Instruction)codeSection[programCounter];
        if (nextInstruction == Instruction.ISZERO)
        {
            optimizeAccess = true;
        }
        else if ((nextInstruction == Instruction.GT || nextInstruction == Instruction.EQ) &&
                 stack.PeekUInt256IsZero())
        {
            optimizeAccess = true;
            if (!stack.PopLimbo()) goto StackUnderflow;
        }

        if (optimizeAccess)
        {
            vm.OpCodeCount++;
            programCounter++;
            TGasPolicy.Consume(ref gas, GasCostOf.VeryLow);

            bool isCodeLengthNotZero = vm.WorldState.IsContract(address);
            if (nextInstruction == Instruction.GT)
            {
                isCodeLengthNotZero = !isCodeLengthNotZero;
            }

            return !isCodeLengthNotZero
                ? stack.PushOne<TTracingInst>()
                : stack.PushZero<TTracingInst>();
        }
    }

    // No optimization applied: load the account's code from storage.
    ReadOnlySpan<byte> accountCode = vm.CodeInfoRepository
        .GetCachedCodeInfo(address, followDelegation: false, spec, out _)
        .CodeSpan;
    return stack.PushUInt32<TTracingInst>((uint)accountCode.Length);
    // ...
}

// EvmInstructions.Environment.cs:603-628 (EXTCODEHASH)
public static EvmExceptionType InstructionExtCodeHash<TGasPolicy, TTracingInst>(...)
{
    IReleaseSpec spec = vm.Spec;
    TGasPolicy.Consume(ref gas, spec.GasCosts.ExtCodeHashCost);

    Address address = stack.PopAddress();
    if (address is null) goto StackUnderflow;
    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, spec, in vm.VmState.AccessTracker, vm.TxTracer.IsTracingAccess, address)) goto OutOfGas;

    IWorldState state = vm.WorldState;
    if (state.IsDeadAccount(address))
    {
        return stack.PushZero<TTracingInst>();
    }
    ValueHash256 hash = state.GetCodeHash(address);
    return stack.Push32Bytes<TTracingInst>(in hash);
    // ...
}
```

Four observations:

1. **`followDelegation: false` is the explicit, self-documenting
   spec reminder.** Every EXTCODE* call site passes `false`; the
   resolving CALL-handler call sites pass `true`. A future
   refactor that flipped the default would instantly produce
   wrong EXTCODE* output.
2. **EXTCODESIZE peephole optimization.** When the next opcode
   is `ISZERO`, or `GT`/`EQ` with a zero on top of stack, the
   handler skips the actual code-load path and uses
   `WorldState.IsContract(addr)` instead — defined in
   `Account.cs` as `CodeHash != Keccak.OfAnEmptyString.ValueHash256`.
   Since every authorization-apply path keeps codeHash and
   stored bytes in lock-step, this predicate agrees with
   `EXTCODESIZE != 0` in every state:

   | State                              | code length | codeHash               | IsContract | EXTCODESIZE != 0 |
   |------------------------------------|-------------|------------------------|------------|------------------|
   | Non-zero delegation A → B          | 23          | `keccak256(designator)`| true       | true ✓           |
   | Zero-address delegation (cleared)  | 0           | `keccak256("")`        | false      | false ✓          |
   | Plain EOA (no code ever set)       | 0           | `0` or `keccak256("")` | false      | false ✓          |
   | Plain deployed contract            | ≥ 1         | `keccak256(code)`      | true       | true ✓           |

   Latent fragility: if any future storage path desynchronizes
   codeHash from stored bytes, this peephole would diverge.
3. **`IsDeadAccount(addr)` predicate** for EXTCODEHASH includes
   the `Empty` test (per EIP-161 / EIP-1052), so a dead/empty
   account returns 0 instead of `keccak256("")`.
4. **`AddAccountRead(address)` records BAL access** alongside
   the EIP-2929 access tracking. Same convention as erigon's
   `MarkAddressAccess`.

Authorization-apply at `Nethermind.Evm/CodeInfoRepository.cs`
constructs the 23-byte buffer and computes `ValueKeccak.Compute(buffer)`
for the codeHash. For zero-address auth, the buffer is
`Array.Empty<byte>()` and codeHash is `ValueKeccak.OfAnEmptyString`.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                                          | geth                                          | besu                                           | erigon                                              | revm                                                  | ethrex                                                          | nethermind                                                                 |
|---------------------------------------------------------------------|-----------------------------------------------|------------------------------------------------|------------------------------------------------------|-------------------------------------------------------|------------------------------------------------------------------|----------------------------------------------------------------------------|
| H1: EXTCODE* uses raw accessor                                      | `StateDB.GetCode/Hash/Size`                    | `account.getCode()/.getCodeHash()`              | `IntraBlockState.GetCode/Hash/Size`                  | `account.code` field, `account.code_hash`             | `db.get_code_length/get_account_code/get_account.info.code_hash` | `GetCachedCodeInfo(addr, followDelegation: false)`                          |
| H1: resolving accessor exists, used only by CALL                    | `evm.resolveCode/Hash` at evm.go:639-666       | `CodeDelegationHelper.getTarget` in CALL processor | `IntraBlockState.ResolveCode/Hash` at intra_block_state.go:788-803 | `Bytecode::Eip7702` resolution in CALL handlers | `eip7702_get_code` in vm/levm/src/utils.rs                       | same `GetCachedCodeInfo` with `followDelegation: true`                      |
| H2: 23-byte designator stored, codeHash = keccak(marker)            | `types.AddressToDelegation(target)` + `SetCode`| `Bytes.concatenate(prefix, target)` + `setCode`| same pattern as geth                                  | `Bytecode::new_eip7702(target)` + lazy `hash_slow()` | `[SET_CODE_DELEGATION_BYTES, target]` + `update_account_bytecode` | 23-byte buffer + `ValueKeccak.Compute(buffer)`                              |
| H3: zero-address auth clears code, codeHash = keccak256("")          | `SetCode(authority, nil, ClearAuthorization)`  | `account.setCode(Bytes.EMPTY)`                  | same                                                  | `(Bytecode::default(), KECCAK_EMPTY)`                  | `code = Bytes::new()` + `update_account_bytecode`                | `authorizedBuffer = Array.Empty<byte>()`, `codeHash = OfAnEmptyString`      |
| H4: EIP-1052 empty-account → 0 (else codeHash)                      | `StateDB.Empty(addr)` → `slot.Clear()`         | `account == null \|\| account.isEmpty()` → EMPTY| `IntraBlockState.Empty(addr)` → `slot.Clear()`        | `account.is_empty()` → `B256::ZERO`                    | `account.is_empty()` → `push_zero`                                | `state.IsDeadAccount(addr)` → `PushZero`                                   |
| H5: EIP-2929 charges authority only, not target                     | `gasEip2929AccountCheck(addr)` prelude          | `frame.warmUpAddress(address)`                  | EIP-2929 + `MarkAddressAccess(addr, false)`           | `load_account(... gas, ...)` charges addr             | `add_accessed_address(address)` charges addr only                | `ConsumeAccountAccessGas(ref gas, ..., address)` charges addr only         |
| H6: nethermind peephole equivalence                                 | n/a                                             | n/a                                              | n/a                                                   | n/a                                                    | n/a                                                              | `IsContract(addr) = (codeHash != keccak256(""))` agrees in every state      |
| H7: EXTCODECOPY zero-fills past designator                          | `getData(code, off, len)` zero-fills           | `frame.writeMemory(memOffset, sourceOffset, numBytes, code)` | `Memory.SetFromData` zero-fills                       | `set_data(memory, code_offset, len, &code)` zero-fills | `store_data` + `store_zeros(dst_offset + data.len(), len - data.len())` | `SliceWithZeroPadding(b, (int)result)`                                     |
| H8: Osaka delta                                                     | none                                            | none                                              | none (BAL bookkeeping is EIP-7928, present already)  | none                                                   | none                                                              | none                                                                       |

## Empirical tests

### Test D1 (priority): EXTCODESIZE on non-zero delegation

Pre-state: A is EOA; B is a 100-byte deployed contract. Apply
type-4 tx authorizing A → B. After auth: A has code
`0xef0100 ‖ B` (23 bytes), nonce = old + 1.

Bytecode: PUSH20 A, EXTCODESIZE, STOP.

  - All six clients: stack top = 23. NOT 100.
  - Cross-check: PUSH20 B, EXTCODESIZE, STOP → stack top = 100
    (B is unaffected by A's delegation; its own code unchanged).

### Test D2 (priority): EXTCODEHASH on non-zero delegation

Pre-state same as D1.

Bytecode: PUSH20 A, EXTCODEHASH, STOP.

  - All six clients: stack top = `keccak256(0xef0100 ‖ B)`.
  - Specifically NOT `keccak256(code_B)` (which would be the
    target's codeHash).

### Test D3: EXTCODECOPY first byte is 0xEF

Pre-state same as D1.

Bytecode: PUSH1 23, PUSH1 0, PUSH1 0, PUSH20 A, EXTCODECOPY,
PUSH1 0, MLOAD, STOP.

  - All six clients: memory[0..23] = 23-byte designator.
    `memory[0] = 0xEF`, `memory[1] = 0x01`, `memory[2] = 0x00`,
    `memory[3..23] = B` (20 bytes).
  - The first byte being `0xEF` immediately distinguishes raw
    designator from B's code (which typically starts with
    `0x60` for a PUSH1 prologue).

### Test D6: EXTCODECOPY past 23-byte boundary zero-fills

Pre-state same as D1.

Bytecode: PUSH1 48, PUSH1 0, PUSH1 0, PUSH20 A, EXTCODECOPY.

  - All six clients: memory[0..23] = designator,
    memory[23..48] = 25 zero bytes.
  - Exercises `getData` / `writeMemory` / `set_data` /
    `store_zeros` / `SliceWithZeroPadding` zero-fill paths.

### Test Z1: Zero-address de-delegation → EXTCODESIZE = 0

Pre-state: A had previous non-zero delegation. Apply type-4 tx
authorizing A → `0x00...00`. After auth: A's code is empty,
codeHash = `keccak256("")`, nonce bumped further.

Bytecode: PUSH20 A, EXTCODESIZE.

  - All six clients: 0.

### Test Z2 (priority): Zero-address de-delegation → EXTCODEHASH

Pre-state same as Z1. A has nonce ≥ 1 (because the auth tuple
itself bumped it; A was non-empty before too).

Bytecode: PUSH20 A, EXTCODEHASH.

  - All six clients:
    `keccak256("") = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`.
  - NOT 0, because A is non-empty (nonce ≥ 1).

### Test Z5: Auth A → 0 on previously-untouched A

Pre-state: A is an EOA with nonce = 0, balance = 0, no code.
Apply type-4 tx authorizing A → `0x00...00`. After auth: A has
nonce = 1 (bumped by the auth even though the code-clear is a
no-op), balance = 0, no code.

Bytecode: PUSH20 A, EXTCODEHASH.

  - All six clients: A is non-empty (nonce ≥ 1) → return
    `keccak256("")`. Some spec readers might expect 0 here; the
    nonce-bump rescues it.

### Test G1/G2: EIP-2929 cold/warm

Bytecode: PUSH20 A, EXTCODESIZE, POP, PUSH20 A, EXTCODESIZE.

  - First EXTCODESIZE: 2600 gas (cold).
  - Second EXTCODESIZE: 100 gas (warm, A in accessed list).
  - Total: `2 × 3 (PUSH20) + 2600 + 2 (POP) + 100 = 2708` plus
    base 0 for EXTCODESIZE itself.

### Test P1 (priority): nethermind peephole on non-zero delegation

Bytecode: PUSH20 A, EXTCODESIZE, ISZERO, PUSH1 X, JUMPI.

Pre-state same as D1. EXTCODESIZE expected = 23, ISZERO of 23 = 0,
JUMPI not taken.

  - geth/besu/erigon/revm/ethrex: full path. EXTCODESIZE pushes
    23 → ISZERO pops 23 → pushes 0 → JUMPI pops (0, X) → not taken.
  - nethermind: peephole detects `EXTCODESIZE` followed by `ISZERO`,
    invokes `IsContract(A)` → true (because codeHash = keccak256(designator) != keccak256("")) → push 0 (ISZERO would have produced 0) → skip ISZERO → JUMPI pops (0, X) → not taken.

Same observable stack at JUMPI; same gas charged (`EXTCODESIZE` +
2600/100 cold/warm + `VERYLOW = 3` for the skipped ISZERO).
Different trace.

### Test P2 (priority): nethermind peephole on zero-delegated

Pre-state: Z is zero-delegated authority. Same bytecode as P1
with Z in place of A.

  - All clients: EXTCODESIZE = 0, ISZERO = 1, JUMPI taken.
  - nethermind peephole: `IsContract(Z) = false` (because
    codeHash = keccak256("")) → push 1 → JUMPI taken.

Same observable stack; same gas; different trace.

## Conclusion

No semantic divergence identified across EXTCODESIZE /
EXTCODEHASH / EXTCODECOPY on EIP-7702-delegated accounts at the
Prague/Osaka (Fusaka EL) target across all six audited clients.
Every client correctly distinguishes raw introspection
(EXTCODE* — returns the on-chain 23-byte designator and its
codeHash `keccak256(designator)`) from delegation-resolving
dispatch (CALL family — follows the one-hop designator to the
target's code). Every client correctly handles the zero-address
de-delegation special case: code is cleared and codeHash is
reset to `keccak256("")`. EIP-1052's empty-account predicate
correctly factors in the nonce bump from the auth tuple itself,
so a typically-authorized authority returns `keccak256("")` from
EXTCODEHASH (not 0). EIP-2929 access charges are levied against
the authority address only; the delegation target is not charged
on EXTCODE* (only on CALL, where item #12 covers the full
matrix). erigon and ethrex track EIP-7928 BAL access for the
authority address (matching spec); the other four clients
do not yet enforce EIP-7928.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to these three opcodes.

Distinctive surfaces worth periodic stress-fuzzing:
- **nethermind's `GetCachedCodeInfo(addr, followDelegation: false, spec)`
  flag** — any regression that flips the default on the EXTCODE*
  call sites would instantly fork. The flag is explicit and
  self-documenting; a future helper extraction should preserve
  it.
- **nethermind's EXTCODESIZE `{ISZERO|GT|EQ}` peephole** —
  observationally equivalent today because
  `IsContract(addr) = (codeHash != keccak256(""))` agrees with
  `code.length != 0` in every authorization-apply path. Latent
  fragility if any future storage path desynchronizes codeHash
  from stored bytes.
- **revm's dead-code `EIP7702_MAGIC_HASH` constant** at
  `crates/bytecode/src/eip7702.rs:7` — declared but never
  referenced. Worth periodic re-grep in case a future code path
  mistakes it for the designator's codeHash. Confirmed unused
  in `crates/bytecode/src/`, `crates/interpreter/src/`,
  `crates/handler/src/`, `crates/context/`.
- **revm's lazy hashing via `OnceLock`** — first EXTCODEHASH
  query forces a `keccak256(23 bytes)` compute. First-access
  latency, not correctness.
- **EIP-1052 × EIP-7702 interaction for zero-delegated authorities**
  (Z2, Z5, P4) — every client's empty-account predicate
  correctly factors in nonce.

Priority fuzzing probes: `EXTCODESIZE(non_zero_delegated_A) == 23`
exactly (catches any accidental use of the resolving accessor);
`EXTCODEHASH(non_zero_delegated_A) == keccak256(0xef0100 ‖ B)`
(catches any synthetic-hash bug); `EXTCODECOPY(A, 0, 0, 23)` first
byte is `0xEF` (catches any resolving-accessor bug);
`EXTCODEHASH(zero_delegated_A) == keccak256("")` when A has nonce ≥ 1
(EIP-1052 × EIP-7702 corner); nethermind peephole on both
non-zero and zero-delegated authorities (verifies `IsContract`
agreement with non-peephole path).

## Empirical anchor

`probe/check_eip7702_extcode.go` builds a fresh geth `state.StateDB`
pre-populated with three accounts and a Prague-enabled
`ChainConfig` (`PragueTime = 0`, `OsakaTime = 0`), then runs
seven probe contracts under `runtime.Execute`:

  * **A (authority)**: `nonce = 1`, `code =
    types.AddressToDelegation(B)` (the canonical 23-byte
    `0xef0100 ‖ B` designator), `codeHash = keccak256(designator)`.
  * **B (target)**: `nonce = 1`, 100-byte deterministic non-`0xEF`
    code starting with `0x60` (PUSH1).
  * **Z (zero-delegated authority)**: `nonce = 1`, `code = ""`,
    `codeHash = keccak256("")`.
  * **U (unknown / non-existent)**: never touched.

Setup-phase sanity (9 checks): `len(A.code) == 23`,
`A.code[0..3] == 0xef0100`, `A.codeHash == keccak256(designator)`,
`len(B.code) == 100`, `B.codeHash == keccak256(B.code)`,
`len(Z.code) == 0`, `Z.codeHash == keccak256("")`.

  * **D1 (priority)**: `EXTCODESIZE(A) = 23` — confirms geth's
    `opExtCodeSize → StateDB.GetCodeSize(addr)` returns the raw
    designator length, not `len(B.code) = 100`. Any regression
    that mistakenly used the resolving `evm.resolveCode` would
    return 100.
  * **D2 (priority)**: `EXTCODEHASH(A) =
    keccak256(0xef0100 ‖ B)`. Confirmed against
    `crypto.Keccak256Hash(delegation)` — also explicitly checks
    `gotHash != keccak256(B.code)` to catch any
    synthetic-hash bug. The result is the canonical 32-byte hash
    (revm's dead-code `EIP7702_MAGIC_HASH` is NOT used in any
    path; geth uses the live `keccak` of the actual designator).
  * **D3 (priority)**: `EXTCODECOPY(A, 0, 0, 23)` — `memory[0] =
    0xEF`, `memory[1] = 0x01`, `memory[2] = 0x00`,
    `memory[3..23] = B`. The `0xEF` first byte unambiguously
    distinguishes the raw designator from `B.code`'s `0x60`
    prologue. Plus `memory[23..32]` zero-fill verifies the EVM
    memory's auto-zero-fill semantics across the 32-byte
    word boundary.
  * **D4**: `EXTCODESIZE(B) = 100` — sanity that target B's own
    code is unaffected by A's delegation.
  * **D5**: `EXTCODECOPY(A, 0, 0, 48)` — `bytes[0..23] =
    designator`, `bytes[23..48] = 25 zero bytes` (zero-fill past
    the 23-byte boundary).
  * **D6**: `EXTCODECOPY(B, 0, 0, 32) = codeB[0..32]` with
    `out[0] = 0x60` (the PUSH1 prologue, not 0xEF) — explicit
    target-vs-designator distinction.
  * **Z1**: `EXTCODESIZE(Z) = 0` — zero-delegated authority
    correctly observes empty code.
  * **Z2 (priority)**: `EXTCODEHASH(Z) = keccak256("")` because
    `Z.nonce = 1` (the auth tuple itself bumped the nonce, so Z
    is non-empty per EIP-1052; `keccak256("") =
    0xc5d246…d85a470`). Anchors the EIP-1052 × EIP-7702 corner.
  * **U**: `EXTCODEHASH(U) = 0` — non-existent account returns 0
    per EIP-1052 (the empty-account predicate fires).
  * **G1/G2**: `EIP-2929 cold/warm` — `PUSH20 A, EXTCODESIZE,
    POP, PUSH20 A, EXTCODESIZE, MSTORE, RETURN` consumes
    `2723 = 3 + 2600 + 2 + 3 + 100 + 3 + 6 + 3 + 3` gas (cold
    EXTCODESIZE charges 2600, warm second access charges 100).

26 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. Setup is built around
`types.AddressToDelegation(B)` (which produces exactly
`append([0xef, 0x01, 0x00], B.bytes...)`) and `StateDB.SetCode` /
`SetNonce`, which are the same API geth's `state_transition.go`
authorization-apply path uses — so the pre-populated state is
indistinguishable from a state produced by a real type-4
SET_CODE transaction. The probe drives the live EVM dispatch
loop end-to-end, so the EIP-2929 cold/warm gas accounting
exercises the real `gasEip2929AccountCheck` prelude that geth
attaches to EXTCODE* in `core/vm/jump_table.go`.
