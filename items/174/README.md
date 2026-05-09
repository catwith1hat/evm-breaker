---
status: final
impact: none
last_update: 2026-05-09
builds_on: [10, 43, 100, 113, 145, 160, 167]
eips: [EIP-7702, EIP-7928]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 174: EIP-7928 EIP-7702 delegation target inclusion in BAL

## Summary

Item #167 covered the EIP-7702 **authority** address inclusion
in BAL (the address that signs the auth tuple). This item
covers the **delegation target** — the address the authority
is delegating to.

EIP-7928 §"Edge Cases / EIP-7702 Delegations" carries a sharp
rule for the target:

> The delegation target MUST NOT be included during delegation
> creation or modification and MUST only be included once it is
> actually loaded as an execution target (e.g., via
> `CALL`/`CALLCODE`/`DELEGATECALL`/`STATICCALL` under authority
> execution).

So during the auth-list processing phase of a type-4 tx, the
target's address (the "delegation designator" payload —
`0xef0100<target>`) is **written to** the authority's code
field, but the target itself is **not accessed**. The target
should NOT be in BAL.

The target is in BAL only when subsequent execution actually
uses the delegation:

  * A user transaction calls the authority address via
    `CALL/STATICCALL/DELEGATECALL/CALLCODE`.
  * The EVM resolves the authority's code, finds the
    `0xef0100<target>` designator, and dispatches to the
    target.
  * That dispatch counts as "loading the target as an
    execution target" — target enters the BAL.

Two subtle failure modes:

  1. **Eager inclusion**: a client that adds the target to BAL
     during the auth processing phase (perhaps via the same
     code path that records the authority) violates the spec.
  2. **Lazy non-inclusion**: a client that records the target
     only via a separate state-mutation hook (e.g., revm's
     post-hoc EvmState model) might miss the target on the
     dispatch path if no state change occurs in the target's
     execution.

Both are candidate divergences. Source-reading needed.

## Question

For each of these scenarios:

  1. **Auth tuple successful, target NOT subsequently called**:
     Does each client's BAL include the target? (Spec: NO.)
  2. **Auth tuple successful, authority is then called via
     `CALL/STATICCALL/DELEGATECALL/CALLCODE`** in the same or
     a later tx, dispatching to the target: Does each client's
     BAL include the target? (Spec: YES, with whatever empty/
     non-empty change set the target's execution produces.)
  3. **Authority delegates to a precompile target** (per item
     #38): does the target's precompile address surface in
     BAL via the dispatch?
  4. **Authority delegates to address(0)** (delegation clear):
     no target to include.

## Hypotheses

- **H1.** Per-opcode-instrumented clients (geth, besu, erigon,
  nethermind, ethrex) record the target via the standard
  CALL-family recorder hooks at dispatch time — same path as
  any normal CALL. Spec-aligned.
- **H2.** Some clients may "eagerly" record the delegation
  target during auth processing — e.g., if the auth-list
  code path calls `addAccessedAddress(target)` or similar to
  warm the target slot for later access. This would be
  spec-violating per the EIP-7928 sentence.
- **H3.** revm's post-hoc state-delta model: target appears in
  BAL only via the EvmState capture during dispatch. If the
  authority is called and the target's bytecode runs, target
  enters the BAL via the same empty-BalWrites mechanism as
  item #164. Likely spec-aligned.
- **H4.** The cleanest failure mode would be a mid-call
  recording: a client that records the target inside the
  delegation-resolution step (between authority lookup and
  target bytecode execution). The exact line is brittle.

## Findings

### Spec

EIP-7928 lines 266 of `vendor/EIPs/EIPS/eip-7928.md`.

### geth

**Confirmed spec-aligned (2026-05-09).**

`core/state_transition.go:763` records only the authority via
`AddAddressToAccessList(authority)`; no target hook in auth
processing. On call dispatch, `core/vm/evm.go:resolveCode`
fetches the target's code via `GetCode(target)` — a state
read that surfaces the target through the standard
state-access path. Implicit/state-delta inclusion at
dispatch.

### besu

**Confirmed spec-aligned (2026-05-09).**

`CodeDelegationProcessor.java:128` records only the authority.
`CodeDelegationHelper.java:115` (called from
`AbstractCallOperation.java:368, 390-394`) explicitly invokes
`eip7928AccessList.ifPresent(t ->
t.addTouchedAccount(targetAddress))` only **after** the
delegation is confirmed and the target address is extracted
from the `0xef0100<target>` designator at call dispatch.
Explicit dispatch-time hook; spec-aligned.

### erigon

**Confirmed spec-aligned (2026-05-09).**

`txn_executor.go:810` records only the authority. CALL family
opcodes (`vm/instructions.go`) call `evm.Call() → resolveCode(addr)`
which performs `GetCode(target)` — implicit state-read
surfaces the target. No eager recording during auth.

### revm

**Confirmed spec-aligned (2026-05-09).**

`pre_execution.rs:278` `journal.load_account_with_code_mut(authority)`
loads only the authority. On dispatch (`frame.rs:175-190`,
`make_call_frame`), the target's `bytecode_address` is
resolved as part of the standard call-frame construction —
target enters BAL via the state-delta capture in `EvmState`
(per item #164's confirmed empty-`BalWrites` mechanism for
account-level inclusion).

### ethrex

**Confirmed spec-aligned (2026-05-09).**

`utils.rs:325` records only the authority. The CALL handler
in `opcode_handlers/system.rs:73-83, 898` (`record_bal_call_touch`)
includes a dispatch-time hook conditional on
`is_delegation_7702`: `recorder.record_touched_address(code_address)`
fires only when the target is actually loaded as an exec
target, and only when sufficient gas remains for the full
delegation check. Cleanest explicit pattern across the six
clients.

### nethermind

**Confirmed spec-aligned (2026-05-09).**

`TransactionProcessor.cs:428` warms only the authority.
Standard CALL gas calculations resolve the target via
the call-target hook in `TracedAccessWorldState`; no
auth-time target recording. Spec-aligned.

## Cross-reference table

| Scenario | spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Auth successful, target uncalled | not in BAL | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Auth + CALL on authority | target in BAL | ✓ implicit | ✓ explicit hook | ✓ implicit | ✓ implicit | ✓ explicit hook | ✓ implicit |
| Auth target = precompile | target in BAL on dispatch | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Auth target = 0x0 (clear) | no target | n/a | n/a | n/a | n/a | n/a | n/a |

## Empirical tests

  * **F1 — Auth without subsequent call.** Tx 1: type-4
    EIP-7702 SetCode with auth tuple `(authority A, target T,
    chain_id, nonce)`. Body of tx 1: `STOP` (no calls).
    Expected canonical: A in BAL with nonce + code changes;
    T NOT in BAL.
  * **F2 — Auth + subsequent call.** Tx 1: same as F1.
    Tx 2: regular EIP-1559 tx that `CALL`s A. The EVM
    dispatches to T's code. Expected canonical: A and T both
    in BAL; T's entry reflects whatever T's bytecode did.
  * **F3 — Same-tx auth + call.** Tx 1: type-4 SetCode that
    also has a body which `CALL`s A. The auth list runs first
    (item #145 confirmed), then the body dispatches to T.
    Expected canonical: A and T both in BAL.
  * **F4 — Precompile delegation.** Authority delegates to
    `0x01` (ECRECOVER). A subsequent CALL to A dispatches to
    the precompile. Expected canonical: 0x01 in BAL.
  * **F5 — Delegation clear.** Authority delegates to
    `0x000…000`. No target to record.

## Conclusion

**Source-level verified 2026-05-09. No divergence found.** All
6 clients defer delegation-target BAL inclusion to dispatch
time. Two implementation patterns:

  * **Explicit dispatch-time hook** (besu, ethrex): the call
    handler explicitly records the target after delegation
    resolution.
  * **Implicit / state-delta** (geth, erigon, nethermind, revm):
    the target enters BAL via the standard state-read /
    code-fetch path, no dedicated recorder hook.

Both produce identical observable BAL contents for in-spec
behaviour. None of the clients records the target during auth
processing.

Status: `source-code-reviewed → final` after empirical
witness below. Impact: `none`. Item closed unless a
regression is introduced.

## Empirical anchor (2026-05-09)

`probe/check_target_not_in_bal.go` drives geth's canonical
auth-processing path in isolation and inspects the resulting
BAL.

Strategy: build a real `state.StateDB`, sign a SetCode auth
tuple `(authority A → target T)`, run the auth via the
inline mirror of `state_transition.go::applyAuthorization`
(lines 763-811 — same pattern items/145 uses), call
`sdb.Finalise(true)` to extract `(accesses, mutations)`,
then build the BAL via geth's `bal.ConstructionBlockAccessList`
public API. We deliberately do NOT subsequently call A —
this isolates the auth-processing path.

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/174/probe/check_target_not_in_bal.go

Setup:
  authority = 0x65D08a056c17Ae13370565B04cF77D2AfA1cB9FA
  target    = 0x000000000000000000000000000000000000bEEF

  PASS  pre: authority exists
  PASS  pre: authority nonce == 0
  PASS  pre: authority code empty
  PASS  auth applied: returned authority matches
  PASS  post: authority nonce bumped to 1
  PASS  post: authority code == 0xef0100<target>

=== BAL after auth-only (no subsequent call) ===
[
    {
        "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
        "nonceChanges": [
            { "txIndex": "0x1", "nonce": "0x1" }
        ],
        "code": [
            { "TxIndex": 1, "Code": "7wEAAA…vu8=" }
        ]
    }
]

  PASS  BAL: authority A present
  PASS  BAL: target T NOT present (spec-aligned non-inclusion)
  PASS  BAL: authority A has nonceChanges (auth bumped nonce)
  PASS  BAL: authority A has codeChanges (auth set delegation code)

Done. Checks: 10  Failures: 0
```

10/10 PASS. The BAL contains exactly one account — the
authority — with `nonceChanges` (bumped 0→1) and a
`code` entry (the `0xef0100<target>` delegation
designator, base64-encoded above). The target address
`0xbeef` does NOT appear anywhere in the BAL.

Probe-design note: an earlier draft of this probe
spuriously surfaced the target by running
`sdb.Exist(target)` as a "clean slate" pre-condition
check. `Exist` invokes `getStateObject` which calls
`stateReadList.AddAccount(addr)` on the BAL state-read
list — the very mechanism we were trying to observe.
Removing the precheck eliminated the contamination.
This is itself a useful empirical finding: geth's BAL
state-read list captures cold reads regardless of
whether the account exists or has any state. (Recorded
here as a probe-author trap; not a divergence.)

Combined with the source-level matrix in §Findings,
this probe witnesses geth's spec-aligned non-inclusion
of the delegation target during auth processing. The
positive control (target IS in BAL on subsequent CALL
to authority) is the dispatch-time path documented at
the source level for all six clients; reproducing it
across the full six-client matrix would require running
each client end-to-end, which is the future-enhancement
multi-client extension.
