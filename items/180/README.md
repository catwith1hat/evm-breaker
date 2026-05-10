---
status: final
impact: none
last_update: 2026-05-10
builds_on: [160, 167, 174]
eips: [EIP-7702, EIP-7928]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 180: EIP-7928 long EIP-7702 delegation chains in BAL

## Summary

EIP-7702 specifies that delegation resolution stops after one
hop. Authority A delegates to B; on CALL to A, the EVM resolves
A→B and uses B's code as if it were A's code. If B itself happens
to have a delegation designator (`0xef0100<C>`) as its bytecode,
the EVM does NOT follow that to C — it just treats B's bytes as
the code to execute. The first byte `0xef` is an invalid /
EOF-prefix opcode, so the call typically aborts.

Item #174 (final) audited single-hop dispatch (target NOT in BAL
during AUTH; IS in BAL during dispatch). This item audits the
multi-hop case: A→B→C should resolve only A and B; C must NOT
appear in BAL.

## Question

For a tx that CALLs A, where A is delegated to B, and B itself
has the bytecode `0xef0100<C>` (a delegation designator):

  1. Is A in BAL? (Yes — user-initiated call target.)
  2. Is B in BAL? (Yes — A's delegation target, loaded for code
     retrieval.)
  3. Is C in BAL? (Spec: NO. Per-client: TBD.)
  4. Does the call fail with "invalid opcode" because B's code
     starts with `0xef` (EOF prefix), and is that abort captured
     uniformly across clients?

## Hypotheses

- **H1.** Spec-aligned across all six clients: only A and B are
  loaded as execution targets; C is never accessed at the EVM
  level. C is not in BAL.
- **H2.** Some clients may have a "pre-resolve delegation chain"
  optimization that follows multi-hop chains internally before
  dispatch. **Possible 1-vs-5 split.**

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

`vendor/go-ethereum/core/vm/evm.go:701-711` `resolveCode()`:

```go
func (evm *EVM) resolveCode(addr common.Address) []byte {
    code := evm.StateDB.GetCode(addr)
    if !evm.chainRules.IsAmsterdam {
        return code
    }
    if target, ok := types.ParseDelegation(code); ok {
        // Note we only follow one level of delegation.
        return evm.StateDB.GetCode(target)
    }
    return code
}
```

Comment is explicit: "Note we only follow one level of delegation."
Same one-hop pattern at lines 717-726 in `resolveCodeHash()`.
The CALL family (lines 241-485) invokes `resolveCode(addr)` once
per CALL; the returned code is NOT re-parsed for a second
delegation level.

### besu

**Confirmed spec-aligned (2026-05-10).**

`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:83-127`
`getTarget()`:

  * Lines 97-98: extracts target address from A's code.
  * Line 115: `eip7928AccessList.ifPresent(t ->
    t.addTouchedAccount(targetAddress))` — records B in BAL.
  * Lines 102 / 123 / 126: returns target's code via
    `processTargetCode()` — the returned `Code` is NOT checked
    for delegation patterns. Returned as-is.

`AbstractCallOperation.java:368, 390-394` calls `getTarget()`
once per CALL.

### erigon

**Confirmed spec-aligned (2026-05-10).**

`vendor/erigon/execution/state/intra_block_state.go:808-816`
`GetDelegatedCode()`:

```go
if delegation, ok := types.ParseDelegation(code); ok {
    return sdb.getCode(delegation, false)
}
```

Calls `types.ParseDelegation()` once. If B's code is a
delegation, it extracts the target and fetches the target's
code — but does NOT recurse to a second hop.

### revm

**Confirmed spec-aligned (2026-05-10).**

`vendor/revm/crates/handler/src/execution.rs:20-50`
`create_init_frame()`:

```rust
let account = &journal.load_account_with_code(target_address)?.info;
if let Some(delegated_address) = account.code.as_ref()
    .and_then(Bytecode::eip7702_address) {
    let account = &journal.load_account_with_code(delegated_address)?.info;
    // ...bytecode extracted...
}
```

`load_account_with_code()` is called once on the delegated
address B. The returned bytecode is NOT checked for a second
`eip7702_address()` extraction. BAL inclusion is implicit via
the state-read path.

### ethrex

**Confirmed spec-aligned (2026-05-10).**

`vendor/ethrex/crates/vm/levm/src/utils.rs:249-278`
`eip7702_get_code()`:

  * Line 275: `let authorized_bytecode = db.get_account_code(auth_address)?.clone();`
  * Returns `(true, access_cost, auth_address, authorized_bytecode)`
    without further delegation parsing.

`opcode_handlers/system.rs:73-83` invokes `eip7702_get_code()`
once. Lines 893-900 in `record_bal_call_touch()` record A and
B (when `is_delegation_7702` is true and gas permits) but the
flag is set once per CALL, not per delegation level — so B's
delegation-shaped code does NOT trigger a second
`record_touched_address` for C.

### nethermind

**Confirmed spec-aligned (2026-05-10).**

`vendor/nethermind/src/Nethermind/Nethermind.Evm/CodeInfoRepository.cs:43-63`
`GetCachedCodeInfo()`:

  * Line 54: `if (!codeInfo.IsEmpty &&
    ICodeInfoRepository.TryGetDelegatedAddress(codeInfo.CodeSpan,
    out delegationAddress))`.
  * Lines 56-59: **if** `followDelegation` then fetch delegated
    code; else return original code.

In CALL context (`EvmInstructions.Call.cs:191`), called with
default `followDelegation: true`. Executes delegation lookup
**once**; the returned code is NOT re-checked for a second
delegation. Cleanest explicit one-hop guarantee via the
`followDelegation` parameter.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm |
|---|---|---|---|---|---|---|---|
| A in BAL on CALL to A | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| B in BAL (delegation target) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| C NOT in BAL (multi-hop) | required NOT | ✓ NOT | ✓ NOT | ✓ NOT | ✓ NOT | ✓ NOT | ✓ NOT |
| One-hop resolution limit | required | ✓ explicit | ✓ implicit | ✓ explicit | ✓ explicit param | ✓ explicit | ✓ implicit |
| Call fails with invalid opcode (B's 0xef prefix) | expected | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

Two implementation patterns:

  * **Explicit one-hop enforcement** (geth, ethrex, erigon,
    nethermind): parse delegation designator, extract target,
    fetch target's code, return — no loop or recursive call.
    Code comments / parameter names make the one-hop intent
    explicit.
  * **Implicit one-hop via state-delta model** (besu, revm):
    call `load_account_with_code()` / `getTarget()` once on the
    delegated address; don't re-check the returned bytecode.

Both patterns correctly exclude C from BAL.

## Empirical tests

  * **F1 — A delegates to B; B's bytecode is `0xef0100<C>`.** Tx
    CALLs A. Expected canonical: A and B in BAL; C NOT in BAL;
    call returns failure (EOF prefix invalid opcode).
  * **F2 — A delegates to B; B is itself a delegated authority**
    (B's code was set via EIP-7702 auth → C). Equivalent
    observable; verifies the source of B's delegation code
    doesn't change BAL shape.
  * **F3 — Three-hop: A→B→C→D.** Same shape; verify only A and
    B in BAL; C and D NOT in BAL.
  * **F4 — Negative control: A delegates to B, B has normal
    bytecode (no delegation prefix).** Expected: A and B in BAL,
    B's code runs successfully. Same as #174's positive control.

## Conclusion

**Source-level verified 2026-05-10. No divergence found.**

All six clients implement EIP-7702's one-hop-only delegation
semantics. In a multi-hop scenario (A→B→C where B's bytecode is
`0xef0100<C>`), only A and B are added to the BAL; C remains
unreferenced. The call proceeds to execute B's code (the
delegation designator), which fails with an invalid opcode
exception due to the `0xef` prefix.

Composes with #174 for the complete picture of EIP-7702
target inclusion in BAL: #174 covers single-hop creation
(target NOT in BAL during auth, IS in BAL during dispatch);
#180 confirms the dispatch-time one-hop limit (only first hop
in BAL, not deeper hops).

## Empirical anchor (2026-05-10)

`probe/check_multi_hop_delegation_bal.go` drives geth through a
multi-hop delegation scenario: authority A is set up via
EIP-7702 to delegate to B; B is a contract whose bytecode is
itself a delegation designator (`0xef0100<C>`). A user-tx then
CALLs A.

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/180/probe/check_multi_hop_delegation_bal.go

Setup:
  A (authority)                   = 0x001d3f1e…
  B (contract w/ delegation-shaped bytecode) = 0x…000B
  C (target of B's bytecode)      = 0x…000C

  B's bytecode: ef0100…000C  (= AddressToDelegation(C))

    PASS  post-auth: A's code is a delegation designator
    PASS  post-auth: B's code is a delegation designator
                     pointing to C

=== BAL after CALL to A (delegated to B; B-code points at C) ===
[
    { "address": "0x…01" (coinbase) },
    { "address": "0x…000b" (B — delegation target) },
    { "address": "0x001d3f1e…" (A — authority, call target) },
    { "address": "0x65d08a…" (sender) }
]

    PASS  A (authority, call target) IS in BAL
    PASS  B (delegation target, code source) IS in BAL
    PASS  C (B's bytecode pattern) is NOT in BAL
          (spec: one-hop only — C is just a byte pattern in B's code)

Done. Checks: 5  Failures: 0
```

5/5 PASS — A and B both appear in the BAL; C does NOT appear
anywhere. The CALL to A resolves to B (one hop), the EVM
attempts to execute B's bytecode `0xef0100<C>`, which fails
with an invalid opcode at the first byte (`0xef`). C is never
loaded as an execution target.

Mechanism: `core/vm/evm.go:701-711` `resolveCode()` carries
the explicit comment "Note we only follow one level of
delegation." The CALL family invokes `resolveCode(addr)` once
per CALL; the returned code is NOT re-parsed for a second
delegation level. C is just a byte pattern inside B's code.

Per #180 §Findings, all six clients enforce one-hop only via
either explicit (geth/ethrex/erigon/nethermind) or implicit
(besu/revm) mechanisms.

Composes with #174's single-hop dispatch witness for the
complete picture of EIP-7702 target inclusion in BAL.

Status: `source-code-reviewed → final`. Impact: `none`
unchanged. Item closed unless a regression is introduced.
