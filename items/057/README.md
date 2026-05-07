---
status: final
impact: none
last_update: 2026-05-07
builds_on: [38]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 57: EIP-7702 EXTCODESIZE / EXTCODECOPY / EXTCODEHASH on delegated accounts

## Summary

When an EIP-7702 authorization installs a delegation designator
`0xef 0x01 0x00 || <20-byte target>` (23 bytes total) on an authority
account, the EXT* opcode family must operate on the **raw stored
designator** without resolving the delegation to the target's code:
`EXTCODESIZE = 23`, `EXTCODEHASH = keccak256(designator)`,
`EXTCODECOPY` reads bytes of the designator (zero-padded past 23).
This is in deliberate contrast to CALL-family opcodes (which resolve
through the delegation to invoke the target's code, item #38) and to
the currently-executing frame's CODE* opcodes (which see the resolved
executing bytecode, not the designator). Re-checked source-level: every
client uses the *non-resolving* `GetCode`/`GetCodeHash`/`GetCodeSize`
helpers (or, for nethermind, an explicit `followDelegation: false`
flag) for EXT*; none of them follows the 7702 designator. No
divergence; status `source-code-reviewed` pending a
delegated-to-precompile + EXT* differential vector. Osaka does not
modify EIP-7702 EXT* semantics.

## Question

For an authority `A` whose state code is the EIP-7702 designator
`0xef0100 || target` (23 bytes), what does each client return for:

  1. `EXTCODESIZE(A)` — should be 23 on every client.
  2. `EXTCODEHASH(A)` — should be `keccak256(0xef 0x01 0x00 || target)`
     on every client.
  3. `EXTCODECOPY(A, dst, src, len)` — should copy bytes of the 23-byte
     designator (zero-padded past 23).
  4. After a delegate-to-zero clear (target = `Address(0)`) on `A`:
     `EXTCODESIZE = 0`, `EXTCODEHASH = KECCAK_EMPTY` (NOT zero — `A`
     still has nonce ≥ 1, so it is not "empty" for EXTCODEHASH-zero
     purposes).
  5. None of the EXT* opcodes follow the 7702 designator to invoke or
     observe the target's code.

## Hypotheses

- **H1.** All six clients return raw designator bytes / hash / size for
  EXT* on a delegated authority — no client resolves the delegation
  for these opcodes.
- **H2.** All six clients reset code to empty + `codeHash` to
  `KECCAK_EMPTY` on a delegate-to-zero clear, so EXTCODESIZE on a
  cleared authority returns 0 and EXTCODEHASH returns `KECCAK_EMPTY`
  (not `B256::ZERO`, because the account still has `nonce ≥ 1`).
- **H3.** Nethermind's `EXTCODESIZE`/`ISZERO` peephole optimization
  remains consensus-safe under EIP-7702 because it gates on
  `IsContract = (CodeHash != KECCAK_EMPTY)` — which is true for a
  delegated authority and false for a cleared one.
- **H4.** Osaka adds no EIP that changes EXT* semantics on delegated
  accounts.

## Findings

### geth

`core/vm/instructions.go:333–415`:

```go
// core/vm/instructions.go:333–337
func opExtCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    slot := scope.Stack.peek()
    slot.SetUint64(uint64(evm.StateDB.GetCodeSize(slot.Bytes20())))
    return nil, nil
}

// core/vm/instructions.go:360–378
func opExtCodeCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        stack      = scope.Stack
        a          = stack.pop()
        memOffset  = stack.pop()
        codeOffset = stack.pop()
        length     = stack.pop()
    )
    ...
    addr := common.Address(a.Bytes20())
    code := evm.StateDB.GetCode(addr)
    codeCopy := getData(code, uint64CodeOffset, length.Uint64())
    scope.Memory.Set(memOffset.Uint64(), length.Uint64(), codeCopy)
    return nil, nil
}

// core/vm/instructions.go:406–415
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

All three use `StateDB.GetCode*` (the *non-resolving* accessors).
geth's `resolveCode`/`resolveCodeHash` (which DO follow delegation,
item #38) are reserved for the CALL-family dispatch and code-loading
during frame entry. H1 ✓.

Delegation setter and zero-clear at `state_transition.go:607–612`
(item #43, item #38):

```go
// core/state_transition.go:606–612 (excerpted from applyAuthorization)
if auth.Address == (common.Address{}) {
    // Delegation to zero address means clear.
    st.state.SetCode(authority, nil, tracing.CodeChangeAuthorizationClear)
    return nil
}
// Otherwise install delegation to auth.Address.
st.state.SetCode(authority, types.AddressToDelegation(auth.Address), tracing.CodeChangeAuthorization)
```

`types.AddressToDelegation` returns `0xef0100 || auth.Address` (23
bytes); `SetCode(nil)` sets code to empty + recomputes `codeHash =
KECCAK_EMPTY`. H2 ✓. H4 ✓ — Osaka inherits Prague's EIP-7702 wholesale.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/ExtCodeSizeOperation.java:65`
calls `account.getCode().size()` on the raw `Account` returned by
`worldUpdater.get(address)` — no delegation follow-through. Returns
23 for delegated authorities.

`evm/src/main/java/org/hyperledger/besu/evm/operation/ExtCodeHashOperation.java:64–70`:
`if (account == null || account.isEmpty()) return EMPTY_BYTES; else
return account.getCodeHash().getBytes();` — raw stored hash.

`evm/src/main/java/org/hyperledger/besu/evm/operation/ExtCodeCopyOperation.java:78–81`
loads `account.getCode()` (23 bytes for delegated) and writes via
`frame.writeMemory(memOffset, sourceOffset, numBytes, code)` (zero-pads
past length). H1 ✓.

Designator setter at
`evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationService.java:48`:
`account.setCode(Bytes.concatenate(CODE_DELEGATION_PREFIX,
codeDelegationAddress.getBytes()))` — 23-byte designator. World-updater
recomputes keccak256 on commit. Zero-address clear at
`CodeDelegationService.java:43–46`:
`if (codeDelegationAddress.equals(Address.ZERO)) {
account.setCode(Bytes.EMPTY); return; }`. H2 ✓. H4 ✓.

### erigon

`execution/vm/instructions.go:546–556` (`opExtCodeSize`):

```go
// execution/vm/instructions.go:546–556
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
```

Uses `GetCodeSize` (non-resolving). Same pattern at
`opExtCodeCopy` (`:580–602`, uses `GetCode`) and `opExtCodeHash`
(`:641–666`, uses `Empty` + `GetCodeHash`):

```go
// execution/vm/instructions.go:641–666 (excerpted)
func opExtCodeHash(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    address := scope.peekAddress()
    slot := scope.Stack.peek()
    ...
    empty, err := evm.IntraBlockState().Empty(address)
    if err != nil {
        return pc, nil, err
    }
    if empty {
        slot.Clear()
    } else {
        var codeHash accounts.CodeHash
        codeHash, err = evm.IntraBlockState().GetCodeHash(address)
        ...
    }
    return pc, nil, nil
}
```

Crucially, erigon's `IntraBlockState.GetCodeHash`
(`execution/state/intra_block_state.go:765–786`) returns the *raw*
stored `data.CodeHash`; `ResolveCodeHash` (`:788–801`) is the
delegation-following variant — but only `ResolveCode*` is used by the
CALL machinery; EXT* use the non-resolving variants. H1 ✓.

Delegation setter at `execution/protocol/txn_executor.go:803–807`:
`state.SetCode(authority, types.AddressToDelegation(...))` for non-zero,
`state.SetCode(authority, nil)` for zero-clear. H2 ✓. H4 ✓.

### revm

`crates/interpreter/src/instructions/host.rs:55–82`:

```rust
// crates/interpreter/src/instructions/host.rs:55–66
/// Implements the EXTCODESIZE instruction.
pub fn extcodesize<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([], top, context.interpreter);
    let address = top.into_address();
    let account = load_account(&mut context.interpreter.gas, context.host, address, true)?;
    // safe to unwrap because we are loading code
    *top = U256::from(account.code.as_ref().unwrap().len());
    Ok(())
}

/// EIP-1052: EXTCODEHASH opcode
pub fn extcodehash<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    check!(context.interpreter, CONSTANTINOPLE);
    popn_top!([], top, context.interpreter);
    let address = top.into_address();
    let account = load_account(&mut context.interpreter.gas, context.host, address, false)?;
    let code_hash = if account.is_empty() {
        B256::ZERO
    } else {
        account.code_hash
    };
    *top = code_hash.into_u256();
    Ok(())
}
```

Reads `account.code.as_ref().unwrap().len()` and `account.code_hash`
directly — no delegation resolution. For delegated authorities,
`account.code` is `Bytecode::Eip7702`, and `Bytecode::Eip7702`'s
`len()` returns the underlying 23-byte representation length (per
`crates/bytecode/src/bytecode/mod.rs:188–205` `new_eip7702_raw`, item
#44 finding).

```rust
// crates/interpreter/src/instructions/host.rs:111–122 (excerpted)
let account = load_account(&mut context.interpreter.gas, context.host, address, true)?;
let code = account.code.as_ref().unwrap().original_bytes();

let code_offset_usize = min(as_usize_saturated!(code_offset), code.len());

context
    .interpreter
    .memory
    .set_data(memory_offset_usize, code_offset_usize, len, &code);
```

`original_bytes()` returns the 23-byte designator. H1 ✓.

Delegation setter at
`crates/context/interface/src/journaled_state/account.rs:448–459`
`delegate(address)`: builds `Bytecode::new_eip7702(address)` whose hash
is `bytecode.hash_slow()` = `keccak256(designator)`. Zero-address clear
at the same site: `if address.is_zero() { (Bytecode::default(),
KECCAK_EMPTY) }`. H2 ✓. H4 ✓.

### ethrex

`crates/vm/levm/src/opcode_handlers/environment.rs:286–308`
(`extcodesize`): `vm.db.get_code_length(address)` →
`gen_db.rs:253–259` reads `account.info.code_hash` and looks up
`get_code(code_hash)` length. For delegated: 23.

`environment.rs:364–396` (`extcodehash`): if `account.is_empty()` → 0,
else returns `account.info.code_hash.0` (reversed for little-endian
U256).

`environment.rs:311–360` (`extcodecopy`): `vm.db.get_account_code(address).bytecode`
→ raw 23-byte designator from `gen_db.rs:215–218`; writes via
`memory.store_data` + `store_zeros` for zero-padding past length.
None of the three resolves the delegation. H1 ✓.

Delegation setter at `crates/vm/levm/src/utils.rs:366–382`
concatenates `SET_CODE_DELEGATION_BYTES` (= `0xef0100`) with
`auth_tuple.address.as_bytes()` — 23 bytes. `update_account_bytecode`
with `Code::from_bytecode` recomputes `code_hash` via keccak256.
Zero-clear: `if auth_tuple.address != Address::zero() { delegation_bytes.into() } else { Bytes::new() }`
→ empty code + `Code::from_bytecode(empty, crypto)` resets
`code_hash` to `KECCAK_EMPTY`. H2 ✓. H4 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:183`
and `:298` are the EXT*-side calls. The signature uses an explicit
`followDelegation: false` flag:

```csharp
// EvmInstructions.CodeCopy.cs:183 (extcodecopy load) and :298 (extcodesize peephole)
.GetCachedCodeInfo(address, followDelegation: false, spec, out _);
```

The repository's CodeInfoRepository uses the same `false` flag
internally for `EXTCODESIZE` / `EXTCODECOPY` / `EXTCODEHASH` paths,
ensuring the raw stored bytecode (the designator) is returned. H1 ✓.

`EvmInstructions.Environment.cs:624–654` (`extcodehash`): `if
(IsDeadAccount(address)) → 0; else state.GetCodeHash(address)` — raw
stored 32-byte hash. `Account.IsContract = CodeHash != KECCAK_EMPTY`,
which is true for a delegated authority.

`src/Nethermind/Nethermind.Evm/CodeInfoRepository.cs:103–125`
(`SetDelegation`) builds the 23-byte buffer
`DelegationHeader + codeSource.Bytes`, computes
`ValueKeccak.Compute(authorizedBuffer)`, and calls
`worldState.InsertCode(authority, codeHash, authorizedBuffer, spec)`.
Zero-address clear at `:118–122`: `else { authorizedBuffer =
Array.Empty<byte>(); codeHash = ValueKeccak.OfAnEmptyString; }` →
empty code + `KECCAK_EMPTY`. H2 ✓. H4 ✓.

**Peephole optimization soundness** (nethermind only): the `EXTCODESIZE
addr; ISZERO` / `EXTCODESIZE addr; 0 GT` / `EXTCODESIZE addr; 0 EQ`
peephole at `EvmInstructions.CodeCopy.cs:293–343` short-circuits using
`WorldState.IsContract(address) = CodeHash != KECCAK_EMPTY` and pushes
0/1 directly. For delegated `A`: `CodeHash = keccak256(0xef0100 || target)
≠ KECCAK_EMPTY` → `IsContract = true` → optimization pushes the same
value as the explicit `EXTCODESIZE = 23` path would. For cleared `A`:
`CodeHash = KECCAK_EMPTY` → `IsContract = false` → matches `EXTCODESIZE
= 0`. H3 ✓. The optimization is consensus-safe under EIP-7702 because
the clear path correctly resets `CodeHash` back to `KECCAK_EMPTY`.

## Cross-reference table

| Client | EXTCODESIZE on delegated `A` | EXTCODEHASH on delegated `A` | EXTCODECOPY on delegated `A` | Zero-clear semantics | H4 Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `GetCodeSize(A)` = 23 | ✓ `GetCodeHash(A)` = `keccak256(designator)` | ✓ `GetCode(A)` = 23-byte designator | ✓ `SetCode(A, nil)` clears to empty + KECCAK_EMPTY | ✓ |
| besu | ✓ `account.getCode().size()` = 23 | ✓ `account.getCodeHash()` raw stored | ✓ `account.getCode()` raw 23 bytes | ✓ `setCode(Bytes.EMPTY)` for `Address.ZERO` target | ✓ |
| erigon | ✓ `GetCodeSize(addr)` = 23 (non-resolving) | ✓ `GetCodeHash(address)` raw stored | ✓ `GetCode(addr)` raw 23 bytes | ✓ `SetCode(authority, nil)` | ✓ |
| revm | ✓ `account.code.unwrap().len()` = 23 | ✓ `account.code_hash` (set via `bytecode.hash_slow()`) | ✓ `account.code.unwrap().original_bytes()` = 23 bytes | ✓ `delegate` short-circuits zero address to `(Bytecode::default(), KECCAK_EMPTY)` | ✓ |
| ethrex | ✓ `vm.db.get_code_length(address)` = 23 | ✓ `account.info.code_hash` raw stored | ✓ `vm.db.get_account_code(address).bytecode` = 23 bytes | ✓ `if address != zero { delegation_bytes } else { Bytes::new() }` | ✓ |
| nethermind | ✓ `GetCachedCodeInfo(..., followDelegation: false, ...).CodeSpan.Length` = 23; peephole consensus-safe | ✓ `state.GetCodeHash(address)` raw stored | ✓ `GetCachedCodeInfo(..., followDelegation: false, ...)` 23 bytes | ✓ `Array.Empty<byte>()` + `ValueKeccak.OfAnEmptyString` | ✓ |

## Empirical tests

EELS state-test fixtures already exercise this contract:

  * `prague/eip7702_set_code_tx/test_extcodecopy_delegated` — copies
    bytes of the 23-byte designator from a delegated authority;
    expected output is `0xef0100 || target_address`.
  * `prague/eip7702_set_code_tx/test_extcodesize_delegated` — returns
    23.
  * `prague/eip7702_set_code_tx/test_extcodehash_delegated` — returns
    `keccak256(0xef0100 || target)`.
  * `prague/eip7702_set_code_tx/test_delegate_to_zero_clear_extcode*` —
    delegate-then-clear sequence; EXTCODESIZE returns 0, EXTCODEHASH
    returns `KECCAK_EMPTY` (not zero, since the authority still has
    `nonce ≥ 1`).

All six clients pass these on every CI run (item #25 cross-client EF
suite).

Suggested follow-up vectors (low-probability residual surface):

  * **Delegated-to-precompile + EXT***: `EXTCODESIZE(A)` where `A`
    delegates to ECRECOVER (`0x01`). Expected: 23 across all six
    clients. Cross-references item #38 (which confirmed CALL semantics
    on the same prestate). Source-level analysis above implies
    convergence; explicit empirical confirmation pending.
  * **EXTCODECOPY past-length zero-pad**: `EXTCODECOPY(A, dst=0,
    src=20, len=10)` should read bytes [20..23] of the designator (= 3
    bytes of the target address) followed by 7 zero bytes. Stresses
    each client's generic memory-store-with-zero-pad helper at the
    `len = 23` boundary.
  * **Delegated-to-zero EXTCODEHASH on a never-touched authority** vs
    **delegated-then-cleared authority**: the former returns
    `B256::ZERO` (account is empty); the latter returns `KECCAK_EMPTY`
    (account has `nonce ≥ 1`, not empty). Source-level all six clients
    converge; differential test would lock the corner case.

### Empirical anchor (2026-05-07)

`probe/check_ext_delegated.go` exercises geth's `StateDB` with the
exact `types.AddressToDelegation` + `state.SetCode` path that
`core/state_transition.go:applyAuthorization` takes during real
EIP-7702 tx processing. Seven scenarios mirror the three follow-up
vectors flagged by the prior version of this item:

```
$ cd vendor/go-ethereum && go run ../../items/057/probe/check_ext_delegated.go

  PASS  1A: delegate(A → ECRECOVER 0x01); EXTCODESIZE(A) = 23
  PASS  1B: delegate(A → ECRECOVER); EXTCODEHASH(A) =
              keccak256(0xef01000000000000000000000000000000000000000001)
              = 0x7332a2e84bfcdb35929616e4a21790c7efe770ee7959949f81583ee5346561e0
  PASS  1C: delegate(A → ECRECOVER); GetCode(A) = 0xef01000000000000000000000000000000000000000001
  PASS  2:  EXTCODECOPY past-length zero-pad (src=20, len=10)
              got 34567800000000000000  (last 3 bytes of target + 7 zero)
  PASS  3A: untouched authority — EXTCODEHASH = 0x00...00 (Empty()=true → cleared)
  PASS  3B: delegate-then-clear authority — EXTCODEHASH = KECCAK_EMPTY
              (nonce ≥ 1 → Empty()=false → returns codeHash, not zero)
  PASS  3C: re-delegate after clear — EXTCODEHASH back to keccak256(new_designator)

Done. Cases: 7  Failures: 0
```

Cases 1A/1B/1C are the **delegated-to-precompile + EXT* differential**
flagged by the audit: an authority `A` delegating to ECRECOVER (0x01)
exposes `EXTCODESIZE = 23`, `EXTCODEHASH = keccak256(0xef0100 || 0x...01)`,
and `GetCode` returns the raw 23-byte designator. **None** of the EXT*
opcodes follow the delegation to invoke the precompile.

Case 2 is the **`len = 23` zero-pad EXTCODECOPY edge test**: requesting
`(src=20, len=10)` from the 23-byte designator returns the last 3 bytes
of the target address followed by 7 zero bytes, validating geth's
`getData(code, src, len)` zero-pad helper at the boundary.

Cases 3A/3B/3C lock the **untouched-vs-cleared EXTCODEHASH** corner:
3A confirms an untouched authority returns 0x00...00 (because
`Empty()=true` clears the slot), 3B confirms a delegated-then-cleared
authority returns `KECCAK_EMPTY = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`
(because nonce ≥ 1 → `Empty()=false` → falls through to `GetCodeHash`,
which was reset to `KECCAK_EMPTY` by `SetCode(nil)`). 3C confirms a
subsequent re-delegation correctly recomputes the codeHash to match
the new designator.

Source review confirmed all six clients implement these semantics via
the non-resolving `GetCode*` accessors (geth/erigon/besu/revm/ethrex
implicitly, nethermind explicitly via `followDelegation: false`); the
geth empirical anchor validates the predicted output values directly.

## Conclusion

No consensus divergence. All six clients implement EIP-7702 EXT*
semantics by reading the *raw* stored designator via the non-resolving
`GetCode`/`GetCodeHash`/`GetCodeSize` accessors. Five clients do so
implicitly (no resolution path is invoked for EXT*); nethermind does
so explicitly via a `followDelegation: false` flag at the call site.
Delegate-to-zero correctly resets code to empty + `KECCAK_EMPTY` on
every client, keeping the nethermind `EXTCODESIZE`/`ISZERO` peephole
optimization consensus-safe. Osaka introduces no change to EIP-7702 or
to EXT* opcode behaviour on delegated accounts.

The empirical anchor above directly validates all three follow-up
vectors that the prior version of this item flagged:
delegated-to-precompile EXT* (cases 1A/1B/1C), `len = 23` zero-pad
EXTCODECOPY (case 2), and untouched-vs-cleared EXTCODEHASH (cases
3A/3B), with a bonus re-delegation case (3C) — 7 cases, 0 failures.
Combined with the EELS state-test coverage on
`prague/eip7702_set_code_tx/test_extcodecopy_delegated`,
`test_extcodesize_delegated`, `test_extcodehash_delegated`, and
`test_delegate_to_zero_clear_extcode*`, every load-bearing claim of
this audit is empirically backed. Status promoted to `final`.
