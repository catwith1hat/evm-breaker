# Item #82 — EIP-7702 delegation cycles (one-hop resolution) at Prague

Audit date: **2026-04-22**. Cross-client consensus audit of the
EIP-7702 delegation-resolution logic under cyclic and chained
delegation designators across six Ethereum execution clients at
Prague: go-ethereum, erigon, besu, nethermind, ethrex (LEVM),
reth/revm. This is speculative-item S1.1 from the 2026-04-21
WORKLOG speculation list.

## Scope

EIP-7702 introduces delegation designators: an EOA's on-chain code
becomes the 23-byte sequence `0xef0100 ‖ target_address`. When the
EOA is the target of CALL, STATICCALL, DELEGATECALL, or CALLCODE,
execution uses the code deployed at `target_address`. EXTCODESIZE,
EXTCODEHASH, and EXTCODECOPY return the designator itself (covered
by item #79).

Spec language (EIP-7702 §"Behavior"):

> In case a delegation designator points to another designator
> (a "chain of designators"), creating a potential for infinite
> recursion, clients must retrieve only the first code and then
> stop following the designator chain.

In other words: **strict one-hop resolution**. If A delegates to B
and B is also a delegation designator (cycle A→B→A, self-loop A→A,
or chain A→B→C), clients must NOT chase the second hop. The first
hop yields B's raw on-chain bytes (which may themselves be a
designator), and those bytes are fed verbatim to the interpreter.
Since the designator prefix is `0xef` and EIP-3541 reserves the
`0xef`-leading opcode family as INVALID, the interpreter halts at
PC=0 with an INVALID-opcode exception.

This audit verifies that every client's resolution path is a
single, non-recursive unwrap — **never a loop**.

## Hypothesis (five divergence surfaces)

1. **Resolution depth.** Any `while`/recursion/chain-walking that
   follows designator chains diverges from spec.
2. **Cross-call-path consistency.** CALL, CALLCODE, DELEGATECALL,
   STATICCALL, plus the top-level tx entry point, must all use the
   same one-hop resolver. A divergent implementation (e.g.
   DELEGATECALL resolves but STATICCALL doesn't) would fork.
3. **Self-delegation (A→A).** Degenerate 1-cycle. The first hop
   resolves to A itself; A's code is the designator; interpreter
   halts on `0xef`. Any cycle-detection short-circuit that e.g.
   returns empty bytecode diverges.
4. **Zero-address target (A→0x0).** Per EIP-7702 §7, a signed auth
   with `target == 0x0` clears delegation (resets code to empty).
   The applied-state has no designator; loads return empty bytecode,
   not the `0xef0100 ‖ 0x0..0` marker.
5. **Gas accounting for the second-hop access.** EIP-7702 specifies
   the delegation target is account-accessed once per CALL/...
   invocation, charging warm/cold per EIP-2929. In a cycle A→B→A,
   loading A's code warms A; the single-hop unwrap loads B and
   warms B. No third warming occurs.

## Per-client audit

### revm / reth — one-hop (`if let Some(address) = eip7702_address`)

`crates/interpreter/src/instructions/contract/call_helpers.rs:166-183`:

```rust
// load delegate code if account is EIP-7702
if let Some(address) = account.code.as_ref().and_then(Bytecode::eip7702_address) {
    cost += warm_storage_read_cost;
    // ...
    let delegate_account = host.load_account_info_skip_cold_load(address, true, skip_cold_load)?;
    if delegate_account.is_cold { cost += additional_cold_cost; }
    bytecode = delegate_account.code.clone().unwrap_or_default();
    code_hash = delegate_account.code_hash();
}
```

Single `if let`. No loop, no second unwrap. If `delegate_account.code`
is itself a designator, the designator bytes are assigned to
`bytecode` and returned to the interpreter.

Tx-entry analogue at `crates/handler/src/handler.rs:326-342` in
`first_frame_input`: single `if let Some(delegated_address) = ...
.eip7702_address()` — one hop.

**Verdict: one-hop, consistent across tx-entry + all four call
opcodes.**

### go-ethereum — one-hop with explicit "only follow one level" comment

`core/vm/evm.go:562-574`:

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
```

The comment is literal and intentional. `resolveCode` is called
uniformly from CALL (line 230), CALLCODE (line 296), DELEGATECALL
(line 340), and STATICCALL (line 391). Companion `resolveCodeHash`
at lines 580-589 has the same one-hop structure for the
jumpdest-analysis key.

**Verdict: one-hop, consistent.**

### erigon — one-hop (`ResolveCode` with single `ParseDelegation`)

`execution/state/intra_block_state.go:802-816`:

```go
func (sdb *IntraBlockState) ResolveCode(addr accounts.Address) ([]byte, error) {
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

Companion `ResolveCodeHash` at lines 787-800 has the same
one-`ParseDelegation` structure. `GetDelegatedDesignation` at
lines 818-837 is the primitive both rely on — it also does exactly
one ParseDelegation.

**Verdict: one-hop.** Comment at line 806-807 calls out the
committed=false flag rationale (so the tx's own SetCode writes are
visible), unrelated to cycle handling.

### besu — one-hop via `CodeDelegationHelper.getTarget`

`evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:83-127`:

```java
public static Target getTarget(
    final WorldUpdater worldUpdater,
    final Predicate<Address> isPrecompile,
    final Account account,
    final Optional<? extends Eip7928AccessList> eip7928AccessList)
    throws IllegalArgumentException {
  if (!hasCodeDelegation(account.getCode())) {
    throw new IllegalArgumentException("Account does not have code delegation.");
  }
  final Address targetAddress =
      Address.wrap(account.getCode().slice(CODE_DELEGATION_PREFIX.size()));
  return new Target(
      targetAddress,
      processTargetCode(worldUpdater, isPrecompile, targetAddress, eip7928AccessList));
}

private static Code processTargetCode(...) {
  // ... fetch targetAccount
  if (targetAccount == null || isPrecompile.test(targetAddress)) return EMPTY_CODE;
  return targetAccount.getOrCreateCachedCode();
}
```

`processTargetCode` returns the target's raw bytecode (via
`getOrCreateCachedCode()`) — no further `hasCodeDelegation` check.
Caller `AbstractCallOperation.getCode` at line 385-403 invokes
`getTarget` only after confirming the outer account IS a delegation,
and uses the returned code directly.

Tx-entry analogue at
`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionProcessor.java:750`
calls the same `getTarget`.

**Verdict: one-hop.**

### nethermind — one-hop via `GetCachedCodeInfo(..., followDelegation: true, ...)`

`src/Nethermind/Nethermind.Evm/CodeInfoRepository.cs:45-68`:

```csharp
public CodeInfo GetCachedCodeInfo(Address codeSource, bool followDelegation, IReleaseSpec vmSpec, out Address? delegationAddress)
{
    delegationAddress = null;
    if (vmSpec.IsPrecompile(codeSource)) { ... return _localPrecompiles[codeSource]; }
    CodeInfo codeInfo = InternalGetCodeInfo(codeSource);
    if (!codeInfo.IsEmpty && ICodeInfoRepository.TryGetDelegatedAddress(codeInfo.CodeSpan, out delegationAddress))
    {
        if (followDelegation)
        {
            codeInfo = InternalGetCodeInfo(delegationAddress);
        }
    }
    return codeInfo;
}
```

Single `if` guarded by `TryGetDelegatedAddress` and the caller's
`followDelegation` flag. No loop. `InternalGetCodeInfo` at
line 70-74 just hashes+loads — no further delegation resolution.
`EXTCODE*` call sites pass `followDelegation: false` (per item #79
audit), and CALL / CALLCODE / DELEGATECALL / STATICCALL pass
`followDelegation: true`.

**Verdict: one-hop, with the `followDelegation` parameter
preventing cross-wiring between raw and resolving accessors.**

### ethrex LEVM — one-hop via `eip7702_get_code`

`crates/vm/levm/src/utils.rs:249-278`:

```rust
pub fn eip7702_get_code(
    db: &mut GeneralizedDatabase,
    accrued_substate: &mut Substate,
    address: Address,
) -> Result<(bool, u64, Address, Code), VMError> {
    let bytecode = db.get_account_code(address)?;
    if !code_has_delegation(&bytecode.bytecode)? {
        return Ok((false, 0, address, bytecode.clone()));
    }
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

Single `code_has_delegation` check; one `get_account_code(auth_address)`
lookup; no re-check on the returned bytecode. If `auth_address`'s
code is also a designator, those bytes are returned verbatim.

**Verdict: one-hop.**

## Cross-client summary

| Client      | Resolver function                                   | Structure                            | Comment |
|-------------|-----------------------------------------------------|--------------------------------------|---------|
| revm/reth   | `call_helpers::eip7702_load_bytecode_and_cost`      | single `if let Some(address) = ...`  | — |
| go-ethereum | `EVM.resolveCode` / `resolveCodeHash`               | single `if target, ok := Parse...`   | "Note we only follow one level of delegation." |
| erigon      | `IntraBlockState.ResolveCode` / `ResolveCodeHash`   | single `ParseDelegation`             | — |
| besu        | `CodeDelegationHelper.getTarget`                    | `processTargetCode` returns raw code | — |
| nethermind  | `CodeInfoRepository.GetCachedCodeInfo(..., true, ...)` | single `if followDelegation`     | `followDelegation` parameter gates |
| ethrex LEVM | `eip7702_get_code`                                  | single `code_has_delegation` + one `get_account_code` | — |

All six clients implement strict one-hop resolution. None chases
designator chains. None has cycle-detection logic (which would be
unnecessary given one-hop semantics).

## Observable behavior under cycle A→B→A

1. `CALL A` enters the resolver.
2. Load A's account; detect marker `0xef0100 ‖ B`; extract B.
3. Load B's account; fetch B's code. B's code is `0xef0100 ‖ A`
   (another marker).
4. Return B's code (23 bytes starting with `0xef`) to the interpreter.
5. Interpreter begins at PC=0; reads `0xef`; EIP-3541 designates
   `0xef` as invalid/reserved; opcode table maps to INVALID →
   halt with OOG-equivalent exception (consumes all remaining
   gas of the call frame).
6. The frame's gas is consumed; control returns to the caller with
   status=0. State changes within the (zero-length) frame are
   reverted.

All six clients exhibit this behavior identically.

**Self-delegation (A→A):** same as above with one address. Designator
points to A; A's code is a designator; interpreter halts on `0xef`.

**Chain A→B→C:** one hop to B; B's code is `0xef0100 ‖ C`; return
B's marker bytes; interpreter halts on `0xef`. C's code is never
fetched for execution.

## Fuzzing vectors (design-only; not yet executed)

### C1 — Two-address cycle
- **C1.1**: Two authorizations in one tx. Auth1: A → B. Auth2: B → A.
  Then `CALL(A, value=0, input=0x)`. Expected: INVALID halt; frame
  consumes remaining gas; caller sees status=0, empty return data.
  Gas charge: tx-entry warm-access A (already warm from tx.to if
  A is tx.to); resolver warms B; total `warm_storage_read_cost +
  cold_account_access_cost` for B's delegation target access.
- **C1.2**: Same as C1.1 but CALL(B) instead. Symmetric.

### C2 — Self-delegation
- **C2.1**: Single auth: A → A. `CALL(A)`. One-hop resolves to A
  itself; A's code is its own designator; INVALID halt.
- **C2.2**: A → A via two hops in one tx? Not expressible — each
  auth tuple lists only one `(chain_id, address, nonce, v, r, s)`.
  Self-delegation is always one-hop-to-self.

### C3 — Chain A→B→C (non-cyclic, three-hop prevention)
- **C3.1**: Two auths: A → B, B → C. C is a real contract with code
  `PUSH1 0x2A PUSH1 0x00 MSTORE PUSH1 0x20 PUSH1 0x00 RETURN`
  (returns `0x2a` / 42 in a 32-byte word). `CALL(A)` must NOT
  return 42 — it must halt on INVALID (because one-hop resolution
  yields B's marker, not C's code). This is the strictest cycle-
  prevention test.
- **C3.2**: Four-hop chain A→B→C→D with D containing real code.
  Same expectation as C3.1 — INVALID.

### C4 — Interaction with opcode resolution rules
- **C4.1**: Inside C3.1 (A→B→C), execute `EXTCODESIZE(A)` from
  some other contract X. Expected: 23 (the designator length).
  EXTCODE* opcodes never follow the designator (per item #79).
  Unrelated to one-hop but worth pinning.
- **C4.2**: Inside C1.1 (A→B→A), execute `EXTCODEHASH(A)`. Expected:
  `keccak256(0xef0100 ‖ B)`. Not `keccak256(0xef0100 ‖ A)`, not
  `keccak256("")`.

### C5 — DELEGATECALL through a cycle
- **C5.1**: Contract X contains `DELEGATECALL A`. Auths: A → B,
  B → A. DELEGATECALL binds X's storage/context to the code loaded
  from A's delegation resolution. That code is B's marker → INVALID
  halt on entry → DELEGATECALL returns status=0, no state mutation
  in X. Priority vector: ensures DELEGATECALL doesn't recurse.

### C6 — STATICCALL through cycle with gas-measurement probe
- **C6.1**: Contract X: `STATICCALL(gas, A, ...)`. Auths: A → B,
  B → A. Measure gas forwarded vs. gas consumed in the sub-call.
  Expected: the sub-call consumes `gas` minus any gas refunded on
  INVALID (none — INVALID consumes all). All six clients should
  report identical gas consumption.

### C7 — Cycle through zero address
- **C7.1**: Auth1: A → 0x0 (clears A's delegation per EIP-7702 §7;
  A's code becomes empty, not `0xef0100 ‖ 0x0..0`). Then `CALL(A)`:
  A's code is empty → no delegation to resolve → CALL returns
  success with empty data, no INVALID. This IS observable: naive
  "always attach designator" implementations would fork here.
  Covered by item #79 Z-class vectors but included for completeness.

### C8 — Cycle + tx-entry optimization
- **C8.1**: Type-4 tx with `tx.to = A`; auth list includes A → B,
  B → A applied earlier in same block or same tx. Tx-entry must
  use the one-hop resolver (`first_frame_input` / equivalent).
  Expected: INVALID halt inside B's code as the entry frame;
  tx completes with status=0; gas refund normal.

### Priority vectors

- **C3.1** — chain A→B→C with C having distinguishable code. The
  sharpest positive-control for one-hop enforcement. A recursing
  client would return 42; a correct client halts INVALID.
- **C1.1** — canonical two-cycle.
- **C5.1** — DELEGATECALL through cycle; exercises a different code
  path from CALL.
- **C8.1** — tx-entry resolver; independent code path from opcode
  resolvers in at least revm (first_frame_input) and geth.

## Status

**no-divergence-pending-fuzzing** — audited 2026-04-22. All six
clients implement strict one-hop delegation resolution with
non-recursive structure across tx-entry and all four call opcodes.
EIP-7702 cyclic and chained designators uniformly result in
INVALID-opcode halts via EIP-3541's `0xef` reservation. No
divergence surface identified.

## Cross-references

- Item #79 (EXTCODESIZE / EXTCODEHASH / EXTCODECOPY on delegated
  account; confirms EXTCODE* uses raw — non-resolving — accessors)
- Item #63 (EIP-7702 auth processing; chain-id, nonce, zero-address
  cases)
- Item #53 (EIP-7702 delegation validation)
- Item #6 (EIP-7702 baseline behavior)
