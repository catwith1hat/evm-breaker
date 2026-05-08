---
status: final
impact: none
last_update: 2026-05-08
builds_on: [6, 53, 63, 79]
eips: [EIP-3541, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 82: EIP-7702 delegation cycles (one-hop resolution) at Prague/Osaka

## Summary

Six-client audit of EIP-7702 delegation-resolution logic under
cyclic and chained delegation designators at the Prague/Osaka
(Fusaka EL) target. EIP-7702 spec language (§"Behavior") is
unambiguous:

> In case a delegation designator points to another designator
> (a "chain of designators"), creating a potential for infinite
> recursion, clients must retrieve only the first code and then
> stop following the designator chain.

All six clients implement strict one-hop resolution: a single
`if/match` checking for the designator prefix, a single
follow-up code load against the target, and **no second
delegation check on the loaded bytes**. If the target's code
is itself a designator, the 23-byte `0xef0100 ‖ ...` marker is
returned verbatim to the interpreter. Since EIP-3541
(Shanghai+) reserves `0xef`-leading bytecode as INVALID, the
interpreter halts at PC=0 with an INVALID-opcode exception
(consuming the frame's remaining gas). Cycles A→B→A,
self-delegation A→A, and chains A→B→C all converge on this
behaviour. Status `source-code-reviewed`, impact `none`. Osaka
introduces no change.

The six resolver implementations are:
- **revm/reth:** `if let Some(address) = account.code.as_ref().and_then(Bytecode::eip7702_address)` in `crates/interpreter/src/instructions/contract/call_helpers.rs:168`. Tx-entry analogue at `crates/handler/src/execution.rs:24-37` uses the same `Bytecode::eip7702_address` accessor.
- **geth:** `if target, ok := types.ParseDelegation(code); ok { return evm.StateDB.GetCode(target) }` at `core/vm/evm.go:641-651`, with literal comment `"Note we only follow one level of delegation."` Used uniformly from CALL / CALLCODE / DELEGATECALL / STATICCALL.
- **erigon:** `IntraBlockState.ResolveCode` at `execution/state/intra_block_state.go:803-817` — single `ParseDelegation` branch. Companion `ResolveCodeHash` and `GetDelegatedDesignation` follow the same pattern.
- **besu:** `CodeDelegationHelper.getTarget` at `evm/.../worldstate/CodeDelegationHelper.java:83-103` returns the target's raw cached code via `processTargetCode`, with no nested `hasCodeDelegation` check.
- **nethermind:** `CodeInfoRepository.GetCachedCodeInfo(address, followDelegation, spec, out _)` at `Nethermind.Evm/CodeInfoRepository.cs:43-63` — single `if (followDelegation)` branch around one `InternalGetCodeInfo` lookup. The `followDelegation` flag is the explicit on/off switch (false for EXTCODE*, true for CALL family).
- **ethrex:** `eip7702_get_code` at `crates/vm/levm/src/utils.rs:249-278` — early-return on non-delegation, single `get_account_code(auth_address)` follow-up.

None of the six contains a loop or repeated `ParseDelegation`
call on the loaded bytes. Spec compliance is structural — no
client needs an explicit cycle-detection short-circuit because
the one-hop semantics make cycles inert.

## Question

For EIP-7702 delegation under chained or cyclic designators at
the Fusaka EL fork target, do all six clients agree on:

  1. CALL/CALLCODE/DELEGATECALL/STATICCALL of an authority A
     whose code is `0xef0100 ‖ B` performs exactly one hop —
     loads B's raw on-chain code, regardless of whether B's
     code is itself a designator?
  2. The tx-entry frame (CALL with `tx.to = A` where A is a
     delegated authority) uses the same one-hop resolver as
     the call opcodes?
  3. Cyclic delegation A→B→A produces an INVALID-opcode halt
     at PC=0 because the loaded bytes start with `0xef`
     (EIP-3541 reservation)?
  4. Self-delegation A→A produces the same INVALID halt?
  5. Chain A→B→C with C holding real code does NOT execute C's
     code — it executes B's marker and halts INVALID, because
     resolution stops at B?
  6. EIP-2929 access bookkeeping is correct: the resolver warms
     the delegation target on first access (one extra account
     access per CALL), no third or further warming for the
     cycle's continuation?
  7. EXTCODE* opcodes (covered in item #79) use the raw
     non-resolving accessor and therefore observe the
     authority's designator, not the target's code, even in
     the presence of cycles?
  8. Osaka introduces no change to one-hop semantics?

## Hypotheses

- **H1.** Every client's resolver is structurally one-hop: a
  single `if`/`match` checking for the designator prefix, a
  single follow-up code load on the target, and no nested
  `ParseDelegation` / `eip7702_address` / `code_has_delegation`
  check on the loaded bytes. Spec compliance is therefore
  guaranteed by control-flow shape, not by a runtime
  cycle-detection mechanism.
- **H2.** All six clients use the same one-hop resolver from
  every call entry path: tx-entry (top-level CALL with
  `tx.to = authority`), CALL, CALLCODE, DELEGATECALL,
  STATICCALL.
- **H3.** Cyclic delegation A→B→A and self-delegation A→A
  produce identical observable behaviour: the resolver returns
  B's (or A's) marker bytes; the interpreter executes byte 0
  (`0xef`) and halts INVALID via EIP-3541's reservation; the
  frame's remaining gas is consumed; the caller sees status=0
  with empty return data.
- **H4.** Chain A→B→C with C holding distinguishable code does
  NOT execute C's code. The resolver returns B's marker
  bytes; the interpreter halts on `0xef` before reaching any
  state mutation that would witness C's code.
- **H5.** EXTCODE* opcodes (item #79) use the raw accessor and
  observe the designator regardless of cycles.
- **H6.** Osaka introduces no change to EIP-7702 delegation
  resolution. EOF (EIP-7692) does not interact with legacy
  delegation semantics.

## Findings

### geth

geth's resolver lives in `core/vm/evm.go:639-666`. The
intentional comment `// Note we only follow one level of
delegation.` documents the spec contract:

```go
// resolveCode returns the code associated with the provided account. After
// Prague, it can also resolve code pointed to by a delegation designator.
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

// resolveCodeHash returns the code hash associated with the provided address.
// After Prague, it can also resolve code hash of the account pointed to by a
// delegation designator. Although this is not accessible in the EVM it is used
// internally to associate jumpdest analysis to code.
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

`resolveCode` and `resolveCodeHash` are called uniformly from
the four call-family handlers in `core/vm/evm.go`:

```go
// core/vm/evm.go:302 (Call)
code := evm.resolveCode(addr)
// :309
contract.SetCallCode(evm.resolveCodeHash(addr), code)
// :367 (CallCode), :411 (DelegateCall), :462 (StaticCall)
contract.SetCallCode(evm.resolveCodeHash(addr), evm.resolveCode(addr))
```

Each call site invokes the resolver exactly once per
dispatch. The returned bytes are the raw target code (which
may itself be a designator marker); the interpreter receives
those bytes verbatim and dispatches on the first byte. EIP-3541
(`0xef`-reserved opcode space) ensures dispatch on `0xef`
halts INVALID.

The contrast with `EXTCODE*` (item #79) is explicit:
`opExtCodeSize` / `opExtCodeHash` / `opExtCodeCopy` use the
raw `StateDB.GetCode/GetCodeSize/GetCodeHash/Empty` accessors
without going through `resolveCode` — so cycles don't propagate
into introspection paths.

### besu

besu uses a static helper `CodeDelegationHelper.getTarget` in
`evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:83-127`:

```java
public static Target getTarget(
    final WorldUpdater worldUpdater,
    final Predicate<Address> isPrecompile,
    final Account account,
    final Optional<? extends Eip7928AccessList> eip7928AccessList)
    throws IllegalArgumentException {
    if (account == null) {
        throw new IllegalArgumentException("Account must not be null.");
    }

    if (!hasCodeDelegation(account.getCode())) {
        throw new IllegalArgumentException("Account does not have code delegation.");
    }

    final Address targetAddress =
        Address.wrap(account.getCode().slice(CODE_DELEGATION_PREFIX.size()));

    return new Target(
        targetAddress,
        processTargetCode(worldUpdater, isPrecompile, targetAddress, eip7928AccessList));
}

private static Code processTargetCode(
    final WorldUpdater worldUpdater,
    final Predicate<Address> isPrecompile,
    final Address targetAddress,
    final Optional<? extends Eip7928AccessList> eip7928AccessList) {
    if (targetAddress == null) {
        return EMPTY_CODE;
    }

    final Account targetAccount = worldUpdater.get(targetAddress);
    eip7928AccessList.ifPresent(t -> t.addTouchedAccount(targetAddress));

    if (targetAccount == null || isPrecompile.test(targetAddress)) {
        return EMPTY_CODE;
    }

    // Bonsai accounts may have a fully cached code, so we use that one
    if (targetAccount.getCodeCache() != null) {
        return targetAccount.getOrCreateCachedCode();
    }

    return targetAccount.getOrCreateCachedCode();
}
```

Three structural observations:

1. `hasCodeDelegation(code)` is the **single** designator check
   on the outer account's code (line 93). Once `targetAddress`
   is extracted from the prefix-stripped slice (line 97-98),
   `processTargetCode` is called.
2. `processTargetCode` does NOT call `hasCodeDelegation` on
   the target's code. It returns `targetAccount.getOrCreateCachedCode()`
   verbatim. If the target's code is itself a designator marker,
   those 23 bytes are returned to the caller.
3. `eip7928AccessList.ifPresent(t -> t.addTouchedAccount(targetAddress))`
   records the EIP-7928 BAL touch for the target — exactly one
   target access per resolver invocation.

`getTarget` is invoked from `AbstractCallOperation.getCode` for
the four call-family opcodes and from `MainnetTransactionProcessor`
for the tx-entry path. Same one-hop semantics across all
entry points.

### erigon

erigon's resolver is `ResolveCode` at
`execution/state/intra_block_state.go:803-817`:

```go
func (sdb *IntraBlockState) ResolveCode(addr accounts.Address) ([]byte, error) {
    // committed=false so the tx's own writes (e.g. from EIP-7702 authorization
    // list) are visible. With committed=true the parallel executor reads stale
    // delegation code from the version map instead of the current tx's SetCode.
    // CodePath exemptions in versionedRead already handle SelfDestruct cases.
    code, err := sdb.getCode(addr, false)
    // eip-7702
    if delegation, ok := types.ParseDelegation(code); ok {
        return sdb.getCode(delegation, false)
    }
    if err != nil {
        return nil, err
    }
    return code, nil
}
```

Companion `ResolveCodeHash` at lines 788-801:

```go
func (sdb *IntraBlockState) ResolveCodeHash(addr accounts.Address) (accounts.CodeHash, error) {
    // eip-7702
    dd, ok, err := sdb.GetDelegatedDesignation(addr)

    if ok {
        return sdb.GetCodeHash(dd)
    }

    if err != nil {
        return accounts.NilCodeHash, err
    }

    return sdb.GetCodeHash(addr)
}
```

`GetDelegatedDesignation` at lines 819-838 is the underlying
primitive — exactly one `ParseDelegation` call:

```go
func (sdb *IntraBlockState) GetDelegatedDesignation(addr accounts.Address) (accounts.Address, bool, error) {
    // eip-7702 - for account read recording we don't count this as
    // it may not result in an actual gas recorded access - if it
    // is it will be marked via a direct call
    stateObject, err := sdb.getStateObject(addr, false)
    if err != nil {
        return accounts.ZeroAddress, false, err
    }
    if stateObject != nil && !stateObject.deleted {
        code, err := stateObject.Code()

        if err != nil {
            return accounts.ZeroAddress, false, err
        }
        if delegation, ok := types.ParseDelegation(code); ok {
            return delegation, true, nil
        }
    }
    return accounts.ZeroAddress, false, nil
}
```

Note that `ResolveCode` does not invoke `GetDelegatedDesignation`
— it inlines the single `ParseDelegation` directly. Either way,
the loaded `delegation` target's code is fetched via
`getCode(delegation, false)` and returned without a second
delegation check.

### revm

revm's resolver lives in
`crates/interpreter/src/instructions/contract/call_helpers.rs:167-185`,
inside the `eip7702_load_bytecode_and_cost` helper called from
the four call opcodes:

```rust
// load delegate code if account is EIP-7702
if let Some(address) = account.code.as_ref().and_then(Bytecode::eip7702_address) {
    // EIP-7702 is enabled after berlin hardfork.
    cost += warm_storage_read_cost;
    if cost > remaining_gas {
        return Err(LoadError::ColdLoadSkipped);
    }

    // skip cold load if there is enough gas to cover the cost.
    let skip_cold_load = remaining_gas < cost + additional_cold_cost;
    let delegate_account =
        host.load_account_info_skip_cold_load(address, true, skip_cold_load)?;

    if delegate_account.is_cold {
        cost += additional_cold_cost;
    }
    bytecode = delegate_account.code.clone().unwrap_or_default();
    code_hash = delegate_account.code_hash();
}

Ok((cost, state_gas_cost, bytecode, code_hash))
```

`Bytecode::eip7702_address` returns `Some(address)` only when
the bytecode variant is `Eip7702`. The `bytecode` assignment
on line 183 is unconditional — it stores `delegate_account.code`
verbatim, whether or not those bytes are themselves a
designator marker. There is no recursive call back into
`eip7702_load_bytecode_and_cost`.

The tx-entry path is at `crates/handler/src/execution.rs:12-61`:

```rust
pub fn create_init_frame<CTX: ContextTr>(
    ctx: &mut CTX,
    gas_limit: u64,
    reservoir: u64,
) -> Result<FrameInput, ...> {
    let (tx, journal) = ctx.tx_journal_mut();
    let input = tx.input().clone();

    match tx.kind() {
        TxKind::Call(target_address) => {
            let account = &journal.load_account_with_code(target_address)?.info;

            let known_bytecode = if let Some(delegated_address) =
                account.code.as_ref().and_then(Bytecode::eip7702_address)
            {
                let account = &journal.load_account_with_code(delegated_address)?.info;
                (
                    account.code_hash(),
                    account.code.clone().unwrap_or_default(),
                )
            } else {
                (
                    account.code_hash(),
                    account.code.clone().unwrap_or_default(),
                )
            };
            // ... build CallInputs ...
        }
        // ...
    }
}
```

Same single `if let` with `Bytecode::eip7702_address` — no
nested check on the loaded `delegated_address`'s code.

reth wires this revm via the standard reuse pattern; no
delegation-resolution logic is overridden.

### ethrex

ethrex's resolver is `eip7702_get_code` in
`crates/vm/levm/src/utils.rs:249-278`:

```rust
/// Gets code of an account, returning early if it's not a delegated account, otherwise
/// Returns tuple (is_delegated, eip7702_cost, code_address, code).
/// Notice that it also inserts the delegated account to the "accessed accounts" set.
///
/// Where:
/// - `is_delegated`: True if account is a delegated account.
/// - `eip7702_cost`: Cost of accessing the delegated account (if any)
/// - `code_address`: Code address (if delegated, returns the delegated address)
/// - `code`: Bytecode of the code_address, what the EVM will execute.
pub fn eip7702_get_code(
    db: &mut GeneralizedDatabase,
    accrued_substate: &mut Substate,
    address: Address,
) -> Result<(bool, u64, Address, Code), VMError> {
    // Address is the delgated address
    let bytecode = db.get_account_code(address)?;

    // If the Address doesn't have a delegation code
    // return false meaning that is not a delegation
    // return the same address given
    // return the bytecode of the given address
    if !code_has_delegation(&bytecode.bytecode)? {
        return Ok((false, 0, address, bytecode.clone()));
    }

    // Here the address has a delegation code
    // The delegation code has the authorized address
    let auth_address = get_authorized_address_from_code(&bytecode.bytecode)?;

    let access_cost = if accrued_substate.add_accessed_address(auth_address) {
        COLD_ADDRESS_ACCESS_COST
    } else {
        WARM_ADDRESS_ACCESS_COST
    };

    let authorized_bytecode = db.get_account_code(auth_address)?.clone();

    Ok((true, access_cost, auth_address, authorized_bytecode))
}
```

Three observations:

1. `code_has_delegation(&bytecode.bytecode)` is the **single**
   designator check (line 261). It returns false for
   non-delegated codes (early-return at line 262), true for
   delegated codes.
2. After extracting `auth_address` from the marker (line 267),
   `db.get_account_code(auth_address)` is called once (line
   275) and the bytes are returned verbatim. There is NO
   second `code_has_delegation` check on `authorized_bytecode`.
3. `add_accessed_address(auth_address)` records the EIP-2929
   access for the target — exactly once per resolver
   invocation, and only when the outer account IS a delegation.

`code_has_delegation` at line 180 is a local-only check (no
lookup):

```rust
pub fn code_has_delegation(code: &Bytes) -> Result<bool, VMError> {
    // Checks for SET_CODE_DELEGATION_BYTES prefix and 23-byte length.
}
```

### nethermind

nethermind's resolver is `CodeInfoRepository.GetCachedCodeInfo`
at `Nethermind.Evm/CodeInfoRepository.cs:43-63`:

```csharp
public CodeInfo GetCachedCodeInfo(Address codeSource, bool followDelegation, IReleaseSpec vmSpec, out Address? delegationAddress)
{
    delegationAddress = null;
    if (vmSpec.IsPrecompile(codeSource))
    {
        _worldState.AddAccountRead(codeSource);
        return _localPrecompiles[codeSource];
    }

    CodeInfo codeInfo = InternalGetCodeInfo(codeSource, vmSpec);

    if (!codeInfo.IsEmpty && ICodeInfoRepository.TryGetDelegatedAddress(codeInfo.CodeSpan, out delegationAddress))
    {
        if (followDelegation)
        {
            codeInfo = InternalGetCodeInfo(delegationAddress, vmSpec);
        }
    }

    return codeInfo;
}
```

`TryGetDelegatedAddress(codeSpan, out delegationAddress)` is
the **single** designator check (line 54). Inside the `if
(followDelegation)` block, `InternalGetCodeInfo(delegationAddress)`
is called once (line 58) — there is no nested `TryGetDelegatedAddress`
on the resulting `codeInfo`.

`InternalGetCodeInfo` at line 65-69 just hashes and loads —
no delegation logic:

```csharp
private CodeInfo InternalGetCodeInfo(Address codeSource, IReleaseSpec vmSpec)
{
    ValueHash256 codeHash = _worldState.GetCodeHash(codeSource);
    return _codeInfoLoader(codeSource, codeHash, vmSpec);
}
```

The `followDelegation` parameter is the explicit on/off switch
between resolving and raw access:
- CALL / CALLCODE / DELEGATECALL / STATICCALL pass
  `followDelegation: true`.
- EXTCODE* pass `followDelegation: false` (per item #79 audit).

This means nethermind's resolver function has no separate
"raw" variant — the same function does both, gated by the
flag. The single-`if` resolution shape ensures one-hop
semantics in the resolving direction.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                                            | besu                                                       | erigon                                              | revm                                                                  | ethrex                                                  | nethermind                                                                  |
|---------------------------------------------------------|-------------------------------------------------|-------------------------------------------------------------|------------------------------------------------------|------------------------------------------------------------------------|----------------------------------------------------------|------------------------------------------------------------------------------|
| H1: single `ParseDelegation` / `eip7702_address` check  | `ParseDelegation(code)` (one call)              | `hasCodeDelegation(account.getCode())` (one call)           | `ParseDelegation(code)` (one call)                   | `Bytecode::eip7702_address` (one match)                                | `code_has_delegation(&bytecode.bytecode)` (one call)     | `TryGetDelegatedAddress(codeInfo.CodeSpan, ...)` (one call)                  |
| H1: no second check on loaded bytes                     | `return GetCode(target)` directly               | `processTargetCode` returns raw target code                 | `return getCode(delegation, false)` directly         | `bytecode = delegate_account.code.clone().unwrap_or_default()`         | `authorized_bytecode = get_account_code(auth_address)`   | `codeInfo = InternalGetCodeInfo(delegationAddress, vmSpec)` (no recursion) |
| H2: same resolver across CALL/CALLCODE/DELEGATECALL/STATICCALL | `resolveCode` at evm.go:302/367/411/462    | `getTarget` from `AbstractCallOperation.getCode`            | `ResolveCode` invoked from CallContext binders        | `eip7702_load_bytecode_and_cost` helper                                | `eip7702_get_code` from CALL handlers                    | `GetCachedCodeInfo(_, true, _, _)` from CALL handlers                       |
| H2: tx-entry uses same resolver                         | tx entry calls into Call which uses `resolveCode` | `MainnetTransactionProcessor.process` calls `getTarget`    | tx entry path uses `ResolveCode`                     | `create_init_frame` (`execution.rs:24-37`) uses `Bytecode::eip7702_address` | tx entry uses `eip7702_set_access_code` + `eip7702_get_code` | tx entry uses `GetCachedCodeInfo(_, true, _, _)`                            |
| H3: A→B→A resolves to B's marker → INVALID halt         | bytes start `0xef` → EIP-3541 INVALID            | bytes start `0xef` → INVALID                                 | bytes start `0xef` → INVALID                          | bytes start `0xef` → INVALID                                            | bytes start `0xef` → INVALID                              | bytes start `0xef` → INVALID                                                 |
| H4: A→A resolves to A's marker → INVALID halt           | same                                             | same                                                         | same                                                  | same                                                                    | same                                                      | same                                                                         |
| H5: A→B→C does not execute C's code                     | resolution stops at B                            | resolution stops at B                                        | resolution stops at B                                 | resolution stops at B                                                  | resolution stops at B                                    | resolution stops at B                                                        |
| H6: EIP-2929 warming on resolver                        | `gasEip2929AccountCheck(target)` in CALL handler | `eip7928AccessList.ifPresent(... addTouchedAccount(target))` | EIP-2929 in CallContext                              | `cost += warm/cold` in `eip7702_load_bytecode_and_cost`                | `add_accessed_address(auth_address)` in `eip7702_get_code` | implicit via `_worldState.AddAccountRead` + 2929 charge in CALL handler     |
| H7: EXTCODE* uses raw accessor                          | item #79 confirmed                               | item #79 confirmed                                           | item #79 confirmed                                    | item #79 confirmed                                                      | item #79 confirmed                                        | `GetCachedCodeInfo(_, false, _, _)` per item #79                            |
| H8: Osaka delta                                         | none                                             | none                                                          | none                                                  | none                                                                    | none                                                      | none                                                                         |

## Empirical tests

### Test C1 (priority): two-address cycle A→B→A

Pre-state: A and B are EOAs.

Tx:
1. Type-4 tx with auth list `[(A → B), (B → A)]`. Both auths
   apply.
2. After auths: A's code = `0xef0100 ‖ B`, B's code = `0xef0100 ‖ A`.
3. CALL A with empty input.

Expected (all six clients):
- Resolver loads A's code → detects designator → extracts B.
- Resolver loads B's code → returns to interpreter.
- Interpreter dispatches on B's code = `0xef0100 ‖ A`. Byte 0
  is `0xef` → EIP-3541 reserves → INVALID-opcode halt.
- Frame consumes all remaining gas; caller sees status=0 with
  empty return data.

EIP-2929: A is warmed at the CALL access; B is warmed by the
resolver's one-hop access. No further warming for the
"continuation" of the cycle.

### Test C2: self-delegation A→A

Pre-state: A is an EOA.

Tx:
1. Type-4 tx with auth `[(A → A)]`.
2. After auth: A's code = `0xef0100 ‖ A`.
3. CALL A.

Expected (all six): resolver loads A's code → detects
designator → extracts A → loads A's code (same designator) →
returns to interpreter. Interpreter halts INVALID on `0xef`.

### Test C3 (priority): chain A→B→C with C holding distinguishable code

Pre-state: C is a deployed contract whose code returns `42`
(`0x2A`):

```
PUSH1 0x2A    (push 42)
PUSH1 0x00
MSTORE
PUSH1 0x20
PUSH1 0x00
RETURN
```

Tx:
1. Type-4 tx with auth list `[(A → B), (B → C)]`.
2. After auths: A's code = `0xef0100 ‖ B`, B's code = `0xef0100 ‖ C`.
3. CALL A.

Expected (all six): resolver loads A's code → detects
designator → extracts B → loads B's code → returns to
interpreter. Interpreter dispatches on B's code = `0xef0100 ‖ C`.
Byte 0 is `0xef` → INVALID halt. **C's code is never loaded
for execution; the return data is empty, NOT 42.**

A correctly-implemented one-hop client returns status=0 with
empty data. A faulty multi-hop client would return status=1
with `0x000...02A` (the 32-byte word containing 42). This is
the sharpest positive-control vector for one-hop enforcement.

### Test C4: EXTCODE* on cycle A→B→A

Pre-state same as C1.

Bytecode: PUSH20 A, EXTCODESIZE, STOP.

Expected (all six, per item #79): EXTCODESIZE returns 23 (the
designator length). NOT `len(B's code) = 23` (which happens to
be the same because B is also a designator in this cycle —
but the 23 is from A's own marker, not from a resolution).

Bytecode: PUSH20 A, EXTCODEHASH, STOP.

Expected: `keccak256(0xef0100 ‖ B)`. NOT `keccak256(0xef0100 ‖ A)`,
NOT `keccak256("")`.

### Test C5 (priority): DELEGATECALL through cycle

Pre-state same as C1. Contract X exists at address X with
some storage `s[0] = 100`.

X's bytecode includes `DELEGATECALL(gas, A, ...)`.

Expected (all six): DELEGATECALL invokes the resolver at A,
which returns B's marker bytes. Interpreter halts INVALID at
PC=0 inside the delegated frame. DELEGATECALL returns
status=0. No state mutation in X (no SSTORE was executed).

This exercises a different code path from CALL — verifies that
DELEGATECALL also uses the one-hop resolver.

### Test C6: STATICCALL through cycle, gas measurement

Pre-state same as C1. Contract X executes:

```
GAS                            (push remaining gas: G_pre)
PUSH 32, PUSH 0, PUSH 0, PUSH 0
PUSH20 A
GAS                            (push G_inner)
STATICCALL                     (gas, addr, in_off, in_len, out_off, out_len)
GAS                            (push G_post)
```

Expected (all six): STATICCALL forwards `gas` to the inner
frame. The inner frame's resolver charges EIP-2929 for B (cold
or warm depending on prior accesses) plus the warm-storage-read
for the resolver's own access. The interpreter halts INVALID
inside B's marker, consuming all remaining gas of the inner
frame. STATICCALL returns status=0 with empty data.

Gas accounting: `G_pre - G_post` = STATICCALL base + EIP-2929
charge for A + EIP-2929 charge for B + (gas forwarded - 0)
where the inner frame consumed everything. All six clients
should report identical numbers.

### Test C7: tx-entry through cycle

Pre-state same as C1.

Tx:
1. Type-4 tx with `tx.to = A` and an auth list that establishes
   A → B, B → A in this same tx.
2. tx.input = arbitrary (not consumed).

Expected (all six): tx-entry resolver reads A's code →
designator → loads B's code → returns to top-level frame.
Top-level interpreter halts INVALID on `0xef`. tx completes
with status=0 and gas refund.

This tests the tx-entry resolver code path independently of
the in-EVM call opcodes (which is a separate code path in revm
and geth).

## Conclusion

No semantic divergence identified across EIP-7702 delegation
resolution under chained or cyclic designators at the
Prague/Osaka (Fusaka EL) target across all six audited
clients. Every resolver is structurally one-hop: a single
designator-prefix check, a single follow-up code load, no
nested check on the loaded bytes. Spec compliance is
guaranteed by control-flow shape — none of the six clients
needs an explicit cycle-detection mechanism, because the
one-hop semantics make cycles inert. Cycles A→B→A,
self-delegation A→A, and chains A→B→C all converge on the
same observable behaviour: the resolver returns the target's
raw bytes (which begin with the designator marker `0xef0100`),
the interpreter dispatches on byte 0 (`0xef`), EIP-3541's
reservation triggers an INVALID-opcode halt at PC=0, and the
frame's remaining gas is consumed.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change to one-hop semantics. The literal comment
`// Note we only follow one level of delegation.` in geth's
`resolveCode` and `resolveCodeHash` continues to document the
spec contract.

The six implementations are structurally distinct:
- **geth/erigon** inline a single `ParseDelegation` branch
  inside `resolveCode` / `ResolveCode`.
- **besu** uses a static helper `getTarget` whose internal
  `processTargetCode` is non-recursive.
- **revm** dispatches on `Bytecode::eip7702_address` (a method
  on the Bytecode enum that returns `Some(address)` only for
  the `Eip7702` variant).
- **ethrex** uses a free-function `eip7702_get_code` with an
  early-return on non-delegation.
- **nethermind** uses a unified `GetCachedCodeInfo` with a
  `followDelegation` flag; the same function serves both
  resolving and raw paths.

All six produce the same observable behaviour. None has a
regression path that would silently chase a chain of
designators.

Priority fuzzing probes: `C1` (canonical two-cycle A→B→A —
INVALID halt expected); `C3` (chain A→B→C with distinguishable
C — must NOT execute C's code); `C5` (DELEGATECALL through
cycle — separate code path from CALL); `C7` (tx-entry resolver
independently of in-EVM call opcodes — particularly relevant
for revm's `create_init_frame` and besu's
`MainnetTransactionProcessor`).

## Empirical anchor

`probe/check_delegation_cycle.go` builds three distinct
designator-graph scenarios in a fresh `state.StateDB` and
exercises geth's `evm.resolveCode` end-to-end via
`runtime.Execute`. Each test contract pushes
`(retLen=32, retOffset=0, argsLen=0, argsOffset=0, value=0,
PUSH20 target, GAS)` and invokes `CALL`, then MSTOREs the
status flag at memory offset 32. The 64-byte RETURN exposes
both the inner frame's returndata (memory[0..32]) and the inner
CALL status (memory[32..64]).

  * **C1 (priority)**: cycle A→B→A. After CALL A: inner
    CALL status = 0 (the inner frame halted INVALID on the
    `0xef` byte of B's marker, EIP-3541 reservation), inner
    returndata = 32 zero bytes (empty — the inner frame never
    reached a RETURN).
  * **C2**: self-delegation A→A. Same INVALID-halt behavior;
    inner status = 0, returndata empty.
  * **C3 (priority)**: chain A→B→C where C is a real contract
    whose runtime returns the literal `42`. After CALL A:
    inner status = 0, inner returndata = 0 — C's code is
    **NOT** executed because resolution stops at B (which is
    itself a marker; the interpreter halts INVALID on B's
    `0xef`). A faulty multi-hop client would chase the chain to
    C and return `(status=1, retdata=42)`. As a sanity
    cross-check, the probe also CALLs C directly and verifies
    `(status=1, retdata=42)` — proving the test bytecode is
    correct and the C3 zero-result is purely the result of
    one-hop semantics.
  * **C4**: EXTCODESIZE(A) on the C1 cycle returns 23 — the
    raw designator length, NOT B's code length. Anchors the
    EXTCODE*-uses-raw-accessor invariant from item #79 against
    the cyclic state.
  * **C4b**: in the C3 chain, EXTCODESIZE(A) = 23,
    EXTCODESIZE(B) = 23 (both are designators), and
    EXTCODESIZE(C) = 10 (C's actual runtime length). Confirms
    that EXTCODE* bypasses the resolver in every link of the
    chain.

16 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives the live
EVM dispatch loop end-to-end through
`evm.resolveCode` (which contains the literal comment
`// Note we only follow one level of delegation.`), so the
one-hop semantics are validated against the actual code path
that fires for CALL / CALLCODE / DELEGATECALL / STATICCALL in
geth. The C3 priority case is the sharpest one-hop enforcement
vector: any regression that chased a two-hop chain would be
immediately visible as `retdata=42` on the inner call — and the
direct-CALL-C cross-check proves the bytecode would in fact
produce 42 if the resolver mistakenly followed the chain. The
remaining five clients implement the resolver via different
data structures (revm `Bytecode::eip7702_address`, besu
`CodeDelegationHelper.getTarget`, erigon
`IntraBlockState.ResolveCode`, ethrex `eip7702_get_code`,
nethermind `GetCachedCodeInfo` with `followDelegation: true`)
but each contains exactly one designator-prefix check and no
nested check on the loaded bytes — so the C3 zero-result is
expected to hold structurally across all six clients.
