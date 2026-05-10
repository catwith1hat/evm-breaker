---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [160, 167, 174]
eips: [EIP-7702, EIP-7928]
splits: []
# main_md_summary: EIP-7702 only resolves one delegation hop — A delegating to B which delegates to C should NOT execute C; the EVM stops at B's delegation designator. But during a CALL to A, the EVM resolves A→B and reads B's code; B's code IS a delegation designator pointing to C. Question: does C enter the BAL via that read? Per spec only B is "loaded as execution target"; C is just a byte pattern in B's code. Per-client behaviour unverified. Spawned from #160's adjacent-surface review.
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

EIP-7702 specifies that delegation resolution stops after **one
hop**:

> If the target also has a delegation designator, the call is
> made with that target's code anyway (no recursive resolution);
> the second-hop's target is NOT executed.

Item #174 (final) audited the single-hop case: A delegates to T,
a CALL to A dispatches to T. Both A and T are in BAL on dispatch.

This item audits the multi-hop case: A→B→C where:
  * Authority A has delegation designator pointing to B.
  * B itself happens to have delegation designator pointing to C
    (e.g., because B is also a delegated authority, or because
    someone deployed a delegation-shaped contract at B).
  * Per spec, on CALL to A, the EVM resolves A→B and uses B's
    code (the `0xef0100<C>` designator) as the executable code
    of the call — but does NOT recurse to C.

So the canonical observable on a CALL to A:
  * A in BAL (the target the user called).
  * B in BAL (the delegation target — its code was loaded).
  * **C NOT in BAL** — C was never loaded as an execution target;
    it only appears as a byte pattern inside B's code.

But:
  * Some clients may "helpfully" parse B's code as a second-hop
    delegation and pre-warm C, leaking it into the BAL (over-
    inclusion bug, similar shape to item #167's preemptive
    auth bug).
  * Some clients may never parse B's code as a delegation in
    this context, getting it right by accident.

This is the dual of #174: there we audited "target NOT in BAL
during AUTH"; here we audit "second-hop target NOT in BAL during
DISPATCH".

A subtler variant: what if the user's tx CALLs A, A's delegation
points to B, B is itself delegated. The EVM treats B's `0xef0100
<C>` as bytecode and tries to *execute* it. The first byte
`0xef` is a designated invalid opcode (per EIP-3541 / EIP-3540
EOF prefix), so the call **fails**. So the multi-hop chain
naturally aborts — but the BAL recording up to that abort point
is the question.

## Question

For a tx that CALLs A, where A is delegated to B, and B itself
has the bytecode `0xef0100<C>` (a delegation designator):

  1. Is A in BAL? (Yes — user-initiated call target.)
  2. Is B in BAL? (Yes — A's delegation target, loaded for
     code retrieval.)
  3. Is C in BAL? (Spec: NO. Per-client: TBD.)
  4. Does the call fail with "invalid opcode" because B's code
     starts with `0xef` (EOF prefix), and is that abort
     captured uniformly across clients?
  5. If A and B are both EOAs that have BEEN delegated (rather
     than B being a contract at a coincidentally-delegation-
     shaped address), does the answer differ?

## Hypotheses

- **H1.** Spec-aligned across all six clients: only A and B are
  loaded as execution targets; C is never accessed at the EVM
  level. C is not in BAL.
- **H2.** Some clients may have a "pre-resolve delegation
  chain" optimization that follows multi-hop chains internally
  before dispatch. Such a client would access C's state and
  add it to BAL. **Possible 1-vs-5 split.**
- **H3.** Some clients may incorrectly parse B's code as
  delegation when B was registered via EIP-7702 auth, vs. when
  B is just a contract at a delegation-shaped address. The two
  sources of "B has delegation designator code" should produce
  identical observables; if they don't, it's a different
  divergence.
- **H4.** The EOF-prefix invalid-opcode abort happens after the
  EVM tries to interpret `0xef0100<C>` as bytecode. The
  preceding code-read of B already added B to BAL. The abort
  itself doesn't produce additional BAL entries. So the BAL
  shape is "A and B with empty/standard change sets, possibly
  some sender accounting".

## Findings

### geth

**TBD** — verification needed. Mapping: `vendor/go-ethereum/core/vm/evm.go`
`Call()` / `resolveCode()`. After resolving A→B, the EVM
gets B's code via `GetCode(B)`. If `resolveCode` only does
one level of delegation parsing, C is not accessed.
Spec-aligned by construction. Empirical witness needed.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed.

### ethrex

**TBD** — verification needed. Mapping per #174: ethrex has
explicit `record_bal_call_touch` with `is_delegation_7702`
flag at `opcode_handlers/system.rs:73-83, 898`. The flag
applies once per CALL; if the resolved target's code is
itself a delegation pattern, the flag wouldn't fire a
second time. Likely spec-aligned.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| A in BAL on CALL to A | required | TBD | TBD | TBD | TBD | TBD | TBD |
| B in BAL (single-hop delegation) | required | ✓ (per #174) | ✓ | ✓ | ✓ | ✓ | ✓ |
| C in BAL (multi-hop) | NOT required | TBD | TBD | TBD | TBD | TBD | TBD |
| Call aborts with invalid opcode | yes | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — A delegates to B, B is a contract whose bytecode is
    a delegation designator pointing to C.** Tx: regular EIP-1559
    CALL to A. Expected canonical: A and B in BAL; C NOT in
    BAL; call returns failure (EOF prefix invalid opcode).
  * **F2 — Same as F1 but B is also a delegated authority** (i.e.,
    B's code was set via EIP-7702 auth pointing at C, not by
    SetCode at deploy). Equivalent observable; verify the
    different source of B's delegation code doesn't change the
    BAL shape.
  * **F3 — Three-hop: A→B→C→D.** Same shape; verify only A and
    B in BAL; C and D NOT in BAL.
  * **F4 — Negative control: A delegates to B, B has normal
    bytecode (no delegation prefix).** Expected: A and B in BAL;
    B's code runs successfully. Same as #174's positive
    control.

F1 is the minimum reproducer.

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients (one-hop-only resolution is the standard
EIP-7702 implementation; recursing would require explicit
multi-hop logic that no client has flagged in source review).

Composes with #174 for the complete picture of EIP-7702
target inclusion in BAL: #174 covers single-hop creation
(target NOT in BAL during auth, IS in BAL during dispatch);
#180 covers multi-hop dispatch (only first hop in BAL,
not deeper hops).

Source-code-review pass needed on each client's
`resolveCode` / delegation parsing to confirm one-hop limit
is not violated by any "smart" pre-resolution optimisation.
