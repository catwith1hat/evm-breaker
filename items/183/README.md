---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [88, 95, 150, 165, 178, 179]
eips: [EIP-161, EIP-6780, EIP-8246]
splits: []
# main_md_summary: EIP-8246 removes the remaining ETH-burn cases from SELFDESTRUCT (post-EIP-6780, only same-tx CREATE-then-destroy could still burn). Account is NOT deleted on positive balance — instead nonce=0, code/storage cleared, balance preserved. New "balance-only account" state class. Composes with #150 (mainnet SELFDESTRUCT mechanics), #165 (BAL semantics rules 2-5), #178 (EIP-161 dust clearing), #179 (CREATE2 collision). Per-client cross-check needed.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 183: EIP-8246 remove SELFDESTRUCT burn

## Summary

EIP-8246 removes the last ETH-burn semantics from SELFDESTRUCT.
After EIP-6780 (Cancun), only same-tx CREATE-then-SELFDESTRUCT
could still burn ETH (e.g. when the contract is its own
beneficiary, or when the contract receives more ETH after
SELFDESTRUCT but before tx finalization). EIP-8246 eliminates
those cases.

New semantics for an account marked for self-destruction at
tx finalization:

  1. nonce reset to 0,
  2. balance unchanged (NO burn),
  3. code cleared,
  4. storage cleared.

If the resulting balance is 0, EIP-161 deletes the account
(net result equivalent to today's behavior on zero-balance
contracts). If balance > 0, a new state class emerges: a
**balance-only account** with empty code, empty storage, and
nonce 0. CREATE2 to the same address is NOT blocked (nonce 0,
no code).

This composes with multiple existing items:

  * **#150** (mainnet SELFDESTRUCT mechanics) — per-client
    EVM-level audit, foundation.
  * **#165** (BAL SELFDESTRUCT semantics) — rules 2-5 may
    need re-audit under EIP-8246 (no balance-zero entry; the
    balance is preserved, so spec rule 4 may need
    interpretation update).
  * **#178** (EIP-161 dust clearing) — net behaviour for
    zero-balance accounts unchanged.
  * **#179** (CREATE2 collision) — balance-only accounts have
    nonce 0 and no code, so CREATE2 collision rules don't fire.
  * **#88** / **#95** — earlier SELFDESTRUCT corner cases.

L2 caveat (per spec): Optimism-based chains use the burn
behaviour regularly; they need a separate migration plan.

## Question

For a same-tx CREATE-then-SELFDESTRUCT scenario where the
contract has a non-zero balance at tx finalization (e.g. it
received value via CALL after SELFDESTRUCT executed):

  1. Pre-EIP-8246: balance is BURNED; account deleted.
  2. Post-EIP-8246: balance preserved; account becomes a
     balance-only state row (nonce=0, no code, no storage).
  3. Does each client implement the new semantics correctly?
  4. Does the BAL recording reflect the change? Specifically:
     - Should #165 rule 4 (balance-zero entry only if pre-tx
       > 0) still fire? Under EIP-8246, the balance does NOT
       go to zero — so per the existing rule, no balance entry.
       But the post-tx balance IS in a different state row
       (the original contract's address with cleared code/
       nonce/storage but unchanged balance). Spec
       interpretation needs cross-check.
  5. Does CREATE2 to the same address succeed? (Spec says yes,
     because nonce=0 and code=empty.)
  6. Does any client mistakenly KEEP the burn behavior under
     a feature flag or backward-compat path?

## Hypotheses

- **H1.** All six clients eventually implement the new
  semantics; per-client mapping needed at this writing.
- **H2.** Some clients may have an EIP-6780 implementation
  that already structurally separated "deletion" from "burn",
  making EIP-8246 a one-liner removal of the burn step.
  Other clients may have entangled the two, requiring more
  invasive changes.
- **H3.** BAL handling: under EIP-8246, the balance preservation
  means the contract address may now have a balance entry
  showing the final non-zero balance (a normal balance-change
  recording, NOT the rule-4 "destroy-zero" entry). #165 rule 2
  (no nonce changes) and rule 3 (no code changes) likely still
  apply since the spec text says "code is cleared" — but the
  pre→post code transition (from contract code → empty) is
  itself a code change per rule 3, an awkward composition.
  Spec interpretation needed.
- **H4.** CREATE2 collision rules (item #179) under EIP-8246:
  a balance-only account has nonce=0 and code=empty, so
  collision SHOULD NOT fire when CREATE2 targets the same
  address. Per-client verification needed.
- **H5.** L2 (Optimism) divergence: Optimism uses the burn
  feature; they have a separate migration plan. Not
  in-scope for mainnet audit but worth noting.

## Findings

### geth

**TBD** — verification needed. Mapping starting points:
`vendor/go-ethereum/core/vm/instructions.go::opSelfdestruct6780`
(the EIP-6780 entry); `vendor/go-ethereum/core/state/statedb.go`
around the `obj.selfDestructed` finalise branch (lines
873-889 today). Look for any new fork-gating on
`isAmsterdam` / EIP-8246-specific symbol.

### besu

**TBD** — verification needed. Mapping:
`vendor/besu/.../SelfDestructOperation.java` and the
WorldUpdater finalize step.

### erigon

**TBD** — verification needed. Mapping:
`vendor/erigon/execution/state/intra_block_state.go` around
the SELFDESTRUCT path (lines 1387-1413 today).

### revm

**TBD** — verification needed. Mapping:
`vendor/revm/crates/handler/src/instructions.rs` for
SELFDESTRUCT, plus `state/src/account.rs` for the destruct
flag handling.

### ethrex

**TBD** — verification needed. Mapping:
`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:479`
`track_selfdestruct()` is the cleanest existing implementation;
EIP-8246 likely modifies its balance-handling step.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Aspect | spec (post-EIP-8246) | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Balance preserved (no burn) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Nonce reset to 0 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Code cleared | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Storage cleared | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Balance-only account survives if balance > 0 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EIP-161 deletion still fires when balance = 0 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| CREATE2 to same address succeeds (nonce=0, code=empty) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| BAL: balance entry on preserved-balance address | spec interpretation | TBD | TBD | TBD | TBD | TBD | TBD |
| BAL: no nonce_changes / code_changes | per #165 rules 2-3 | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — Same-tx CREATE-then-SELFDESTRUCT, contract is its
    own beneficiary, non-zero pre-finalization balance.** Pre-
    EIP-8246: balance burned, account deleted. Post-EIP-8246:
    balance preserved, account is balance-only (nonce=0,
    code/storage empty).
  * **F2 — Same-tx CREATE-then-SELFDESTRUCT, beneficiary is a
    different address. Then a follow-up CALL sends ETH to the
    just-destructed contract (still in same tx).**
    Pre-EIP-8246: the late-arrival balance is burned at
    finalization. Post-EIP-8246: balance preserved.
  * **F3 — Successful CREATE2 to a balance-only account.**
    Pre-state: address X is a balance-only account from a
    previous tx (nonce=0, code=empty, balance=V).
    New tx: CREATE2 to X with new init code. Expected: deploy
    succeeds (no collision); X's balance accumulates.
  * **F4 — BAL recording cross-check vs. #165 rules.** Under
    EIP-8246, run the F1 scenario and verify each client's
    BAL output matches the new spec interpretation
    (no nonce/code changes; balance entry only if changed
    from pre-tx baseline).
  * **F5 — Negative control: zero-balance same-tx CREATE-then-
    SELFDESTRUCT.** Both pre- and post-EIP-8246, the account
    is deleted by EIP-161 because its final balance is 0. No
    behavioural change. Verify each client agrees.

## Conclusion

**Drafting.** Pre-implementation audit. EIP-8246 status is
"Draft" (not yet SFI for Glamsterdam — proposed at ACDE #236
on 2026-05-07). If accepted, the audit cluster needs to
re-visit #150 (mainnet SELFDESTRUCT) and #165 (BAL
semantics) under the new rules.

Spec-interpretation question to flag with EIP-7928 authors:
under EIP-8246, the SELFDESTRUCT'd contract's balance may
remain non-zero post-tx; the BAL recording rules in #165
were written assuming the post-tx balance is always 0
(rule 4: "balance entry only if pre-tx balance was
positive"). With EIP-8246, the post-tx balance can also be
non-zero — the rule needs an explicit interpretation
(probably: "balance entry only if the post-tx balance
DIFFERS from the pre-tx balance" — the standard balance-
change rule).

Source-code-review pass needed once a reference
implementation lands in any of the six clients (no current
`bal-devnet-X` branch carries EIP-8246 as of 2026-05-10).
