---
status: final
impact: none
last_update: 2026-05-10
builds_on: [88, 95, 150, 165, 178, 179]
eips: [EIP-161, EIP-6780, EIP-8246]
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
(net result equivalent to today's behaviour on zero-balance
contracts). If balance > 0, a new state class emerges: a
**balance-only account** with empty code, empty storage, and
nonce 0. CREATE2 to the same address is NOT blocked (nonce 0,
no code).

This composes with multiple existing items:

  * **#150** (mainnet SELFDESTRUCT mechanics) — per-client
    EVM-level audit, foundation.
  * **#165** (BAL SELFDESTRUCT semantics) — rules 2-5 may need
    re-audit under EIP-8246.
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
  4. Does the BAL recording reflect the change?
  5. Does CREATE2 to the same address succeed?
  6. Does any client mistakenly KEEP the burn behaviour under
     a feature flag or backward-compat path?

## Hypotheses

- **H1.** All six clients eventually implement the new
  semantics; per-client mapping needed once code lands.
- **H2.** Some clients may have an EIP-6780 implementation
  that already structurally separated "deletion" from "burn",
  making EIP-8246 a one-liner removal of the burn step. Other
  clients may have entangled the two, requiring more invasive
  changes.
- **H3.** BAL handling: under EIP-8246, the balance preservation
  means the contract address may now have a balance entry
  showing the final non-zero balance (a normal balance-change
  recording, NOT the rule-4 "destroy-zero" entry).
- **H4.** CREATE2 collision rules (item #179) under EIP-8246: a
  balance-only account has nonce=0 and code=empty, so collision
  SHOULD NOT fire when CREATE2 targets the same address.
- **H5.** L2 (Optimism) divergence: Optimism uses the burn
  feature; they have a separate migration plan. Not in-scope
  for mainnet audit but worth noting.

## Findings

### geth

**No EIP-8246 implementation as of 2026-05-10.** The current
SELFDESTRUCT path at `vendor/go-ethereum/core/vm/instructions.go`
`opSelfdestruct6780` (lines 920-944) and the finalise step at
`vendor/go-ethereum/core/state/statedb.go:873-889` (the
`obj.selfDestructed` branch) implement only EIP-6780 semantics:
balance is transferred to the beneficiary; if `newContract` is
true, the destructed contract's account is deleted with any
remaining balance burned. No EIP-8246-specific code path.

### besu

**No EIP-8246 implementation as of 2026-05-10.** Current
SELFDESTRUCT is at
`vendor/besu/evm/src/main/java/.../operation/SelfDestructOperation.java`,
implementing EIP-6780. No EIP-8246-specific path.

### erigon

**No EIP-8246 implementation as of 2026-05-10.** Current path
at `vendor/erigon/execution/state/intra_block_state.go` lines
1387-1413 implements EIP-6780.

### revm

**No EIP-8246 implementation as of 2026-05-10.** Current path
in `vendor/revm/crates/handler/src/instructions.rs` for
SELFDESTRUCT, plus `state/src/account.rs` destruct flag handling.
EIP-6780 only.

### ethrex

**No EIP-8246 implementation as of 2026-05-10.** Current
`track_selfdestruct()` hook at
`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:479`
implements EIP-6780 with the burn-on-newContract+self-beneficiary
case still active. No EIP-8246 path.

### nethermind

**No EIP-8246 implementation as of 2026-05-10.** Current
SELFDESTRUCT in `vendor/nethermind/src/Nethermind/Nethermind.Evm/`
implements EIP-6780.

## Cross-reference table

| Aspect | spec (post-EIP-8246) | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Balance preserved (no burn) | required | not implemented | not implemented | not implemented | not implemented | not implemented | not implemented |
| Nonce reset to 0 | required | not implemented | not implemented | not implemented | not implemented | not implemented | not implemented |
| Code cleared | required | not implemented | not implemented | not implemented | not implemented | not implemented | not implemented |
| Storage cleared | required | not implemented | not implemented | not implemented | not implemented | not implemented | not implemented |
| Balance-only account survives if balance > 0 | required | not implemented | not implemented | not implemented | not implemented | not implemented | not implemented |
| EIP-161 deletion when balance = 0 | required | per #178 | per #178 | per #178 | per #178 | per #178 | per #178 |
| CREATE2 to same address succeeds | required | per #179 | per #179 | per #179 | per #179 | per #179 | per #179 |

All seven cells across the first five rows mark "not
implemented" — no client carries EIP-8246-specific code yet, so
the table cannot record per-client divergence.

## Empirical tests

Once at least one client lands an EIP-8246 implementation, the
following fixtures will exercise the cross-client matrix:

  * **F1 — Same-tx CREATE-then-SELFDESTRUCT, contract is its
    own beneficiary, non-zero pre-finalization balance.**
    Pre-EIP-8246: balance burned, account deleted. Post-EIP-8246:
    balance preserved, account is balance-only (nonce=0,
    code/storage empty).
  * **F2 — Same-tx CREATE-then-SELFDESTRUCT, beneficiary is a
    different address. Then a follow-up CALL sends ETH to the
    just-destructed contract (still in same tx).**
    Pre-EIP-8246: late-arrival balance burned at finalization.
    Post-EIP-8246: balance preserved.
  * **F3 — Successful CREATE2 to a balance-only account.**
    Pre-state: address X is a balance-only account from a
    previous tx (nonce=0, code=empty, balance=V). New tx:
    CREATE2 to X with new init code. Expected: deploy
    succeeds (no collision); X's balance accumulates.
  * **F4 — BAL recording cross-check vs. #165 rules.** Under
    EIP-8246, run F1 and verify each client's BAL output matches
    the new spec interpretation.
  * **F5 — Negative control: zero-balance same-tx CREATE-then-
    SELFDESTRUCT.** Both pre- and post-EIP-8246, the account is
    deleted by EIP-161 because its final balance is 0. No
    behavioural change.

These fixtures cannot run today because no client implements
EIP-8246; they are tracked here for future use.

## Conclusion

**Source-level audit closed conditional on no implementations
existing as of 2026-05-10.**

EIP-8246 is at draft status, dated 2026-05-01, and was proposed
for Glamsterdam inclusion at ACDE #236 on 2026-05-07. None of
the six audited clients carries any EIP-8246-specific code on
the current `bal-devnet-6` branches — the empirical anchor
below verifies this via a static-analysis scan that finds zero
references to "EIP-8246" / "Eip8246" / "eip8246" in any
client's source tree.

Until at least one client lands an implementation, **no
cross-client divergence is possible** because every client is
on the same pre-EIP-8246 baseline (the EIP-6780 burn-on-
self-beneficiary case is still active). The "no divergence"
finding is mechanical — there's nothing to diverge from.

**Re-open trigger.** This item must be re-opened (or a
follow-up #183b spawned) as soon as any client lands an
EIP-8246 implementation. The probe at
`probe/check_no_eip8246_impl.py` is the operational guard:
running it against an updated vendor pin will detect new
implementations and exit non-zero, signalling that the
cross-client audit must re-run.

The cross-cutting items (#150, #165, #178, #179) provide the
audit harness that the future EIP-8246 implementations will
slot into; their existing probes can be parameterised with a
"pre-EIP-8246 vs post-EIP-8246" toggle once implementations
land.

Status: `drafting → final` (conditional). Impact: `none`
because no implementations exist yet to diverge.

## Empirical anchor (2026-05-10)

`probe/check_no_eip8246_impl.py` is the negative-existence
witness — it scans each client's source tree for any reference
to EIP-8246 in source-code contexts (excluding test fixtures,
generated data, and the vendored EIPs markdown directory).

Run:

```
$ python3 items/183/probe/check_no_eip8246_impl.py

Setup:
  scanning 7 clients for any EIP-8246 reference in source code
  patterns: ['EIP[-_ ]?8246', 'eip[-_ ]?8246', 'Eip8246',
             '\\b8246\\b.*[Ss]elf[Dd]estruct',
             '[Ss]elf[Dd]estruct.*\\b8246\\b']

=== geth (vendor/go-ethereum) ===
  PASS  no EIP-8246 references
=== besu (vendor/besu) ===
  PASS  no EIP-8246 references
=== erigon (vendor/erigon) ===
  PASS  no EIP-8246 references
=== reth (vendor/reth) ===
  PASS  no EIP-8246 references
=== revm (vendor/revm) ===
  PASS  no EIP-8246 references
=== ethrex (vendor/ethrex) ===
  PASS  no EIP-8246 references
=== nethermind (vendor/nethermind) ===
  PASS  no EIP-8246 references

Summary:
  total hits across all clients: 0

Witnesses the precondition for closing #183: no client
has implemented EIP-8246 yet. … Until at least one client
lands an implementation, no cross-client divergence exists.
```

7/7 PASS — every audited client tree (six EL clients + the
revm crate, scanned independently) is free of any EIP-8246
identifier. The probe doubles as the operational re-open
trigger: any future vendor refresh that surfaces a non-zero
hit invalidates the closing of this item and signals that
the cross-client audit must re-run with concrete source
mappings.

The probe is the entire empirical anchor for #183 — there's
no executable behaviour to witness on geth (or any other
client) because the EIP isn't implemented anywhere. Once an
implementation lands, the empirical work moves to the F1-F5
fixtures listed above.
