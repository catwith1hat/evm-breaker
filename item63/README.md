---
status: source-code-reviewed
impact: none
last_update: 2026-05-06
builds_on: []
eips: [EIP-150, EIP-161, EIP-2929, EIP-3541, EIP-7702, EIP-7907, EIP-8037]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 63: CALL / CALLCODE / DELEGATECALL / STATICCALL at Prague/Osaka

## Summary

Six-client audit of the four message-call opcodes at Prague,
re-verified against current trees for the Fusaka EL fork target.
Sixteen surfaces compared (static-context value reject, CALLCODE
exemption, value-transfer gas, new-account surcharge, EIP-2929 cold/
warm access, EIP-7702 delegation resolution, EIP-150 63/64 rule, call
stipend, memory expansion, depth-1024 soft fail, balance soft fail,
journal/snapshot discipline, EIP-3541 non-application to call targets,
EIP-8037 / EIP-7907 dormant gating). **No 5-of-6-vs-1 split** on any
surface. Six clients differ in *ordering* (geth warms cold targets
before the static-value reject; revm/erigon/nethermind/besu/ethrex
reject first), but every ordering path terminates in the same
observable state because access-list entries created in a frame that
exceptionally halts are reverted via the journal. EIP-7702 single-hop
delegation resolution (`0xef0100 || addr20`) is uniform. Status
`source-code-reviewed`. Osaka inherits the Prague call pipeline
unchanged; the Osaka EIP-7907 large-contract-access surcharge code is
plumbed but dormant under the Osaka fork target since the spec places
it on a future fork.

## Question

For the four call-family opcodes (`CALL`, `CALLCODE`, `DELEGATECALL`,
`STATICCALL`) at Prague/Osaka, do all six clients agree on the
observable outcome (post-state, gas charged, stack value pushed) for:

  1. Static-context CALL with `value ≠ 0` → exceptional halt with
     full child-frame gas burned.
  2. CALLCODE exempt from the above (value is nominal, no balance
     moves).
  3. DELEGATECALL / STATICCALL value semantics (apparent value
     inherited / forced zero).
  4. Value-transfer gas (`CallValueTransferGas = 9000`) +
     stipend (2300) + new-account surcharge (`CallNewAccountGas =
     25 000`) gating per EIP-161.
  5. EIP-2929 cold (2600) vs warm (100) target access; warm marking
     persists across child REVERT.
  6. EIP-7702 delegation resolution: target code `0xef0100 || addr` →
     warm the delegate, run delegate's code in child frame.
  7. EIP-150 63/64 gas-forwarding ceiling.
  8. Depth-1024 and `balance < value` soft-failure semantics
     (forwarded gas refunded, zero pushed, no exceptional halt).
  9. Journal/snapshot discipline on child REVERT.
  10. EIP-8037 (Amsterdam) and EIP-7907 (post-Osaka) dormant under
      Prague/Osaka.

## Hypotheses

- **H1.** All six clients reject `CALL(value ≠ 0)` inside a static
  frame as an exceptional halt that burns the child-frame's
  remaining gas.
- **H2.** All six exempt `CALLCODE` from the static-value reject (no
  balance moves).
- **H3.** EIP-2929 cold/warm access: target cold = 2600, warm = 100,
  consistent across the four call variants. The "additional cold
  cost" (2500 = 2600 − 100) when the access-list base warm has
  already been paid is uniform.
- **H4.** EIP-7702 single-hop delegation: when target code starts
  with `0xef0100`, the delegated address is warmed once (cold = 2600
  / warm = 100) and its bytecode substituted into the child frame.
  No client recurses.
- **H5.** New-account surcharge (`CallNewAccountGas = 25 000`) fires
  iff opcode = `CALL`, `value > 0`, target is empty per EIP-161
  (nonce = 0 ∧ balance = 0 ∧ codeHash = KECCAK_EMPTY).
- **H6.** Stipend = 2300 added to forwarded gas iff value transferred,
  refunded if child not entered.
- **H7.** Depth ≥ 1024 / `balance < value` → soft fail (no exceptional
  halt; stipend refunded).
- **H8.** Access-list entries created in a frame that REVERTs survive;
  entries in a frame that exceptionally halts are reverted.
- **H9.** Osaka inherits the Prague call pipeline unchanged.

## Findings

### geth

`opCall` (`core/vm/instructions.go:728–762`):

```go
// core/vm/instructions.go:728–746 (excerpted)
func opCall(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    stack := scope.Stack
    temp := stack.pop()
    gas := evm.callGasTemp
    addr, value, inOffset, inSize, retOffset, retSize := stack.pop(), stack.pop(), stack.pop(), stack.pop(), stack.pop(), stack.pop()
    toAddr := common.Address(addr.Bytes20())
    args := scope.Memory.GetPtr(inOffset.Uint64(), inSize.Uint64())

    if evm.readOnly && !value.IsZero() {
        return nil, ErrWriteProtection
    }
    if !value.IsZero() {
        gas += params.CallStipend
    }
    ret, returnGas, err := evm.Call(scope.Contract.Address(), toAddr, args, NewGasBudget(gas), &value)
    ...
}
```

The `if evm.readOnly && !value.IsZero() { return nil, ErrWriteProtection }`
check fires *after* `evm.callGasTemp` was set by the gas-table phase
which already warmed the target. On a static-context CALL with a cold
target, the warming happens before the rejection — but the journal
revert on `ErrWriteProtection` rolls back the access-list entry. H1,
H2 (CALLCODE has no `readOnly` check at `opCallCode`:776–778), H6
(stipend at `:744`), H8 ✓.

Cost gating in `core/vm/operations_acl.go:254–312` and
`core/vm/gas_table.go:380–414` (gasCall): cold (2600) / warm (100) /
value (9000) / new-account (25000 if `Empty(addr) && value > 0`).
H3, H5 ✓.

EIP-7702 resolution via `types.ParseDelegation(stateDB.GetCode(addr))`
returns `(ok, delegateAddr)`; the access-list helper warms the
delegate once. Single-hop only. H4 ✓.

Depth/balance soft-fail in `evm.Call` at `evm.go` (returns gas to
parent, zero pushed). H7 ✓.

EIP-3541 (`0xEF` prefix reject) applies to *creation* deployed
bytecode only — never to call targets (`evm.go:527–530` is in
`create`, not `Call`). EIP-8037 and EIP-7907 are not present in
geth's Prague path; they are Amsterdam-and-post-Osaka concerns.
Osaka's call dispatch (`opCall` etc.) is unchanged from Cancun. H9 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/CallOperation.java:90–96`
gates the static-value reject (the subclass override of
`AbstractCallOperation.execute` checks `frame.isStatic() &&
!value.isZero()` at the top, before `staticCost` runs).
`AbstractCallOperation.java:182–300` performs the cost calc:
`memoryExpansionGasCost`, `callOpCost`, `staticCost`,
`gasAvailableForChildCall` (63/64 + stipend). H1, H2, H6 ✓.

`PragueGasCalculator.java:112–131` carries the EIP-7702
`calculateCodeDelegationResolutionGas` charge. Single-hop resolution
via `CodeDelegationHelper.getTargetAddress`. H4 ✓.

Empty-account check via `Account.isEmpty()` (nonce = 0, code = ∅,
balance = 0); new-account surcharge (`callNewAccountGas`) only when
opcode = `CALL` and `value > 0`. H3, H5 ✓.

H7, H8, H9 ✓.

### erigon

`opCall` at `execution/vm/instructions.go:1087–1167` mirrors geth's
shape; static-value reject inside `opCall` body
(`evm.readOnly && !value.IsZero() { return … ErrWriteProtection }`).

Gas table at `execution/vm/operations_acl.go:319–436` and
`execution/vm/gas_table.go:437–552`: cold (2600), warm (100), value
(9000), new-account (25000), stipend (2300), 63/64. H1–H6 ✓.

EIP-7702 via `vm.GetDelegatedDesignation(addr)` — pattern match on
`0xef0100`, single-hop warm. H4 ✓. H7, H8, H9 ✓.

### revm

`crates/interpreter/src/instructions/contract.rs:119–280` —
`call`/`call_code`/`delegate_call`/`static_call` opcode bodies; the
static-value reject is at `:139–141`:

```rust
// revm/crates/interpreter/src/instructions/contract.rs:139–141
if context.interpreter.runtime_flag.is_static() && has_transfer {
    return Err(InstructionResult::CallNotAllowedInsideStatic);
}
```

(Cited in item #57 finding.)

Cost gating in `crates/interpreter/src/instructions/contract/call_helpers.rs:53–186`:
`load_account_delegated_handle_error` warms the target and resolves
EIP-7702 in one helper; `gas!` macro applies cold/warm/stipend/value.
`crates/context/src/journal/inner.rs:741–775` `load_account_delegated`
single-hops via `Bytecode::eip7702_address`. H1, H2, H4, H6 ✓.

H3, H5 ✓ via `gas_params.exp_cost` / call-cost helpers and
`is_empty()` predicate.

H7 ✓: depth/balance soft-fail in `pre_call_check` at
`crates/handler/src/precompile_provider.rs` and the per-frame call
helpers. H8 ✓ via journal `checkpoint_revert` semantics. H9 ✓ —
Osaka inherits Cancun call dispatch.

### ethrex

`crates/vm/levm/src/opcode_handlers/system.rs:30–444` carries
`generic_call` (the shared CALL/CALLCODE/DELEGATECALL/STATICCALL
implementation). Static-value reject at `:47–49` (item #38 quote):

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:47–49 (CALL handler)
if vm.current_call_frame.is_static && !value.is_zero() {
    return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
}
```

EIP-7702 resolution at `crates/vm/levm/src/utils.rs:249–278`
(`eip7702_get_code` — quoted in item #38) returns the resolved
`auth_address` and bytecode; warming happens via
`accrued_substate.add_accessed_address(auth_address)` at `:269`.
Single-hop only. H1, H4 ✓.

Cost calc inside `gas_cost::call` (cold 2600, warm 100, value 9000,
new-account 25000, stipend 2300, 63/64). H3, H5, H6 ✓.

H2 (CALLCODE exempt — only the CALL handler has the static-value
guard); H7 (depth/balance soft-fail via
`generic_call → handle_insufficient_balance`); H8, H9 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Call.cs:100–325`
implements all four variants via a generic dispatcher. Static-value
reject at the top of the CALL branch (`if (vmState.IsStatic && !value.IsZero) return StaticCallViolation`).
Constants:
  * `cold = 2600`, `warm = 100` (`ConsumeAccountAccessGas`).
  * `value = 9000`, `stipend = 2300`.
  * `new-account = 25000` gated on `chargesNewAccount` (IsDead +
    value).

EIP-7702 via `CodeInfoRepository.TryGetDelegation` — pattern match on
`0xef0100`, single-hop warm via `ConsumeAccountAccessGas`. The
`typeof(TOpCall) != typeof(OpCallCode)` guard is the explicit CALLCODE
exemption. H1–H6 ✓.

H7 (depth/balance soft-fail inline at `Call.cs:228–256`); H8, H9 ✓.

## Cross-reference table

| Hypothesis | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 static + value reject | ✓ `ErrWriteProtection` (after warm) | ✓ first (`ILLEGAL_STATE_CHANGE`) | ✓ `ErrWriteProtection` | ✓ `CallNotAllowedInsideStatic` | ✓ `OpcodeNotAllowedInStaticContext` | ✓ `StaticCallViolation` |
| H2 CALLCODE exempt | ✓ no readOnly check in `opCallCode` | ✓ subclass-only check | ✓ | ✓ | ✓ CALL-handler-only | ✓ `typeof != OpCallCode` |
| H3 cold 2600 / warm 100 | ✓ `gas_table.go` | ✓ `PragueGasCalculator` | ✓ | ✓ `call_helpers.rs` | ✓ `gas_cost::call` | ✓ `ConsumeAccountAccessGas` |
| H4 EIP-7702 single-hop | ✓ `ParseDelegation` | ✓ `CodeDelegationHelper` | ✓ `GetDelegatedDesignation` | ✓ `Bytecode::eip7702_address` | ✓ `eip7702_get_code` | ✓ `CodeInfoRepository.TryGetDelegation` |
| H5 new-account surcharge | ✓ `Empty + value` | ✓ `isEmpty + value` | ✓ | ✓ `is_empty + value` | ✓ `address_is_empty + value` | ✓ `IsDead + value` |
| H6 stipend 2300 | ✓ `params.CallStipend` | ✓ | ✓ | ✓ `call_stipend_reduction` | ✓ `gas_cost::call` | ✓ `gasAvailableForChildCall` |
| H7 soft-fail depth/balance | ✓ `evm.Call` | ✓ `AbstractCallOperation.java:282–296` | ✓ `evm.Call` | ✓ `pre_call_check` | ✓ `handle_insufficient_balance` | ✓ inline at `Call.cs:228–256` |
| H8 access-list survives child REVERT | ✓ | ✓ | ✓ | ✓ `checkpoint_revert` | ✓ `revert_backup` only on halt | ✓ |
| H9 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

Twelve fuzzing vectors (F1–F12) catalogued in the original audit
remain in the differential seed set; every claim is "no divergence":

  * **F1** — static-context `CALL(value=1)` with cold target. Verifies
    geth's warm-then-reject ordering does not leak state.
  * **F2** — `CALL(value=0)` to cold target with tight gas (2800).
    Verifies cold-access bookkeeping is uniform.
  * **F3** — `CALL` to EIP-7702 delegated account, cold delegate.
    Verifies single-hop resolution charges 100 (warm target) +
    2600 (cold delegate) = 2700 extra across all four call variants.
  * **F4** — `STATICCALL` to EIP-7702 delegate; delegate writes
    SSTORE. Verifies access-list retention across the access-list-
    vs-frame-revert boundary.
  * **F5** — `CALL(value=1)` where `balance < value`. Soft-failure
    semantics: 9000 charged, stipend refunded, push 0.
  * **F6** — new-account surcharge on `CALL(value)` to empty cold
    target. Verifies `CallNewAccountGas = 25000` triggering.
  * **F7** — `DELEGATECALL` propagating apparent value. Verifies
    `CALLVALUE` is the parent's value, `CALLER` is the parent's
    caller.
  * **F8** — `CALLCODE(value=1)` inside STATIC. Verifies CALLCODE
    is not rejected.
  * **F9** — CALL to precompile (cold/warm). Verifies precompile
    txn-warm-listing.
  * **F10** — `CALL` at exactly `gas = 2600` to cold target. Tests
    the `additional_cold_cost` boundary in revm.
  * **F11** — `CALL` to self with value (no balance change, still
    charge). Verifies no self-call optimization.
  * **F12** — `CALL` to target whose code is exactly `0xEF0100…`
    (3-byte malformed delegation). Verifies the length-23 guard
    `code_has_delegation` is uniform — also cross-references
    item #44 (revm shortcuts on the 2-byte `0xef01` prefix at the
    `Bytecode` decoder layer, but the delegation predicate proper is
    consistent).

EELS state-test fixtures cover the canonical paths under
`prague/eip7702_set_code_tx/test_call_*`; all six clients pass on
every CI run (item #25 cross-client EF suite).

## Conclusion

No consensus divergence on any call-family surface at Prague/Osaka.
Six clients differ in *ordering* of the static-value reject vs cold-
target warming (geth warms first; the other five reject first), but
the access-list journal revert on exceptional halt makes the
ordering unobservable. EIP-7702 single-hop delegation resolution is
uniform — pattern-match on `0xef0100`, warm the 20-byte suffix once
via the access-list helper, no recursion. EIP-3541 `0xEF`-prefix
rejection is creation-only (never applied to call targets) on every
client. EIP-8037 (Amsterdam state-gas reservoir) and EIP-7907
(post-Osaka large-contract surcharge) are plumbed but dormant under
the Fusaka EL fork target. Osaka inherits the Prague call pipeline
unchanged. Status remains `source-code-reviewed` pending the F1–F12
fuzzing harness; no current divergence and no further audit action.
