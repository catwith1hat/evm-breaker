---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [52, 60, 96, 160]
eips: [EIP-4895, EIP-161, EIP-7928]
splits: [ethrex]
# main_md_summary: EIP-7928 says withdrawal recipients MUST be in BAL "regardless of whether the withdrawal amount is non-zero". ethrex's `process_withdrawals` filter (item #60) skips amount=0 entries, but its BAL recorder explicitly records ALL withdrawal recipients. Internal inconsistency: amount=0 withdrawals appear in BAL but are not touched, so the post-state and BAL diverge.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 169: EIP-7928 withdrawal recipient amount=0 inclusion in BAL

## Summary

EIP-7928 §"Scope and Inclusion" mandates:

> Withdrawal recipient addresses, regardless of whether the
> withdrawal amount is non-zero

And §"Balance" (under recording semantics):

> Withdrawal recipients (system withdrawals, EIP-4895)

The EIP separates **inclusion in `AccountChanges`** (always
required) from **inclusion in `balance_changes`** (only if value
changed). For an amount=0 withdrawal, the recipient address must
be in BAL with empty change lists.

This composes interestingly with the audit's existing item **#60
(final)**, which documented that ethrex's `process_withdrawals`
contains a unique `filter(|withdrawal| withdrawal.amount > 0)`
clause at `crates/vm/backends/levm/mod.rs:1877, 2109` — i.e.,
ethrex never **touches** the recipient on amount=0 withdrawals.
The five other clients use a touch-based path
(`AddBalance(addr, 0)` / equivalent) that marks the account dirty
even at amount=0, triggering EIP-161 cleanup of empty accounts.

For BAL, the question is whether ethrex's `process_withdrawals`
filter likewise prevents BAL recording — in which case ethrex
diverges from the spec on every amount=0 withdrawal. The
mapping from item #160 says:

> ALL withdrawal recipients are recorded (via
> `extend_touched_addresses()`), even if withdrawal amount is 0.
> Per comment: "Withdrawal recipients regardless of amount. The
> amount filter only applies to balance_changes, not
> touched_addresses."
> — `vendor/ethrex/crates/vm/backends/levm/mod.rs:344-350`

So ethrex's BAL recorder is **explicit and spec-aligned**:
amount=0 recipients are touched-addresses-recorded. **But** the
recorded BAL entry will include the address with empty change
lists, while the actual state transition (per item #60) does not
touch the underlying account at all — so the post-state of an
amount=0 withdrawal to a pre-existing empty account in ethrex
omits the EIP-161 cleanup.

This is an **internal inconsistency** in ethrex: the BAL says
"this account was accessed", but the state transition didn't
access it. On a Glamsterdam mainnet, ethrex would either:

  1. Emit a BAL with the recipient included → other clients see
     the same BAL → they validate it against their own state
     transition (which DID touch the account and DID delete the
     empty one) → state roots diverge.
  2. Or emit a BAL without the recipient → fails BAL hash
     validation against the BAL prepared by other clients.

Either way the chain forks. This is the BAL-layer manifestation
of the existing #60 / #52 / #96 ethrex EIP-161 bug.

The other five clients' withdrawal-amount=0 BAL behaviour was
not surfaced explicitly in the cross-client mapping — they
likely all touch the account (per item #60's "5 clients
PASS / ethrex FAIL" empirical finding) and therefore also
record it in BAL.

## Question

For a block containing a withdrawal `(address X, amount 0)`:

  1. Is `X` present in each client's `BlockAccessList`?
  2. Are `balance_changes` for `X` empty (since amount=0 means no
     balance change)?
  3. Does ethrex's BAL include `X` (per the comment above) while
     ethrex's state transition does NOT touch `X` (per item #60)?
     If so, what `block_access_list_hash` does ethrex compute?
  4. What `block_access_list_hash` does each of the other five
     clients compute? Are they identical?

## Hypotheses

- **H1.** geth, besu, erigon, nethermind, reth/revm all touch
  the recipient on amount=0 withdrawals (per the per-opcode
  recording model) and include `X` in BAL with empty change
  lists.
- **H2.** ethrex's BAL recorder follows the explicit
  `extend_touched_addresses()` path and includes `X` in BAL,
  matching H1.
- **H3.** ethrex's state-transition pipeline (per item #60) does
  NOT touch the recipient's underlying state on amount=0
  withdrawals. The state root differs from the other five clients.
- **H4.** The BAL hashes are therefore identical across all six
  clients (H1+H2 agree on the BAL contents) — but the state
  roots differ. So the chain-split signal is the post-state
  root mismatch, not the BAL hash mismatch.
- **H5.** Conversely: if **revm/reth's** post-hoc state-delta
  recorder doesn't include amount=0 recipients (because there's
  no `EvmState` mutation), then **revm/reth diverges from the
  other 5** on the BAL — adding a second axis on top of #164.

## Findings

### Spec

EIP-7928 line 106 (under §"Scope and Inclusion") and line 227
(under §"Balance"): inclusion required regardless of amount.

### geth

`/core/state_processor.go:146` → `engine.Finalize()` processes
withdrawals. The withdrawal handler in `consensus/beacon/consensus.go`
calls `state.AddBalance(w.Address, w.Amount, ...)`. AddBalance
with `Amount=0` still touches and journal-dirties the account
(this is the canonical EIP-161 behaviour, item #60 H1).

`AddBalance` triggers the per-account access-list machinery →
the address ends up in the touched set → BAL recorder emits an
`AccountAccess` entry with empty changes.

Spec-aligned. The address is in BAL.

### besu

`vendor/besu/.../WithdrawalsProcessor.java:37` —
`addTouchedAccount(withdrawal.recipient)`. Always called per
withdrawal, regardless of amount.

Spec-aligned.

### erigon

`vendor/erigon/execution/state/...` withdrawal flow uses
`state.AddBalance(addr, amount, ...)`. Same pattern as geth.
Spec-aligned.

### revm

`vendor/reth/crates/.../ post-execution withdrawal handling`:
not explicitly mapped. revm's post-hoc state-delta recorder
records iff `EvmState` shows a change. Amount=0 withdrawal:

  * If reth uses standard `state.AddBalance(addr, 0, ...)` →
    `EvmState` has the account in its journal as touched even
    if no balance changed → BAL entry emitted.
  * If reth's withdrawal path bypasses the journal for amount=0
    → no `EvmState` entry → no BAL entry.

The agent's mapping for reth's withdrawal flow was thin. Need
source-read at the post-execution change path.

### ethrex

`vendor/ethrex/crates/vm/backends/levm/mod.rs:344–350`:

```rust
// (excerpted from agent mapping)
// Withdrawal recipients regardless of amount.
// The amount filter only applies to balance_changes,
// not touched_addresses.
extend_touched_addresses(withdrawal_recipients);
```

The BAL recorder explicitly bypasses the amount filter for
touched_addresses. So the BAL entry IS emitted.

But: `process_withdrawals` (lines 1877, 2109) still filters
amount > 0 for the actual balance update. So the underlying
state account is not touched.

Net effect:

  * BAL entry emitted ✓
  * State account not modified, EIP-161 cleanup not triggered ✗

This is the same defect class as item #60 / #96 / #52, surfaced
through the BAL layer. The chain-split signal is the post-state
root, not the BAL hash.

### nethermind

`vendor/nethermind/.../TracedAccessWorldState.cs:` the withdrawal
handler invokes the state transition's `AddBalance` path.
Spec-aligned.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| `X` in BAL on amount=0 | required | likely ✓ | ✓ | likely ✓ | likely ✓ | ✓ (per source comment) | ? |
| `balance_changes` for `X` on amount=0 | empty | ✓ | ✓ | ✓ | ✓ | ✓ | ? |
| State touches `X` on amount=0 | required (EIP-161) | ✓ | ✓ | ✓ | ✓ | **✗ (#60 bug)** | likely ✓ |
| State root matches canonical | n/a | ✓ | ✓ | ✓ | ✓ | **✗ on #60 fixture** | ? |

## Empirical tests

  * **F1 — Reuse item #96 fixture.** The existing
    `items/096/fixture/test_preexisting_empty_account_withdrawal.json`
    has the exact pre-state needed: account `A = {nonce:0,
    balance:0, code:0x}`, block 1 contains a single
    `(A, amount=0)` withdrawal.
    - State-transition outcome (item #96): 5/6 clients delete A
      via EIP-161; ethrex retains A → state-root mismatch.
    - **New BAL question**: with EIP-7928 active, does the BAL
      include A?
    - Re-run on Glamsterdam-config to capture both signals.
  * **F2 — Amount=0 withdrawal to fresh address.** No
    pre-existing account at A. Block 1 has
    `(A, amount=0)` withdrawal. Expected canonical: A in BAL
    with empty changes; A absent from post-state (created and
    deleted by EIP-161). ethrex: A in BAL but never created in
    state — both client and BAL produce empty entry → no diff
    here.
  * **F3 — Amount>0 withdrawal to fresh address.** Standard case.
    All 6 should agree.
  * **F4 — Mixed amounts in same block.** Withdrawals
    `[(A, 0), (B, 1)]`. BAL must include A (empty) and B (with
    `balance_changes`).

F1 is the highest-leverage fixture: tests both the EIP-161
state-transition correctness (item #96) and the BAL inclusion
correctness in one shot.

## Mainnet reachability

Glamsterdam not yet activated. The amount=0 withdrawal
pre-condition (a pre-existing empty account at the recipient
address) is unreachable on canonical mainnet (pruned by
Spurious Dragon, Merge); reachable on custom chains and EF
fixtures. Composes with the existing #60 finding (ethrex's
`amount > 0` filter in `process_withdrawals`). Day-1 mainnet
risk: low (no empty accounts) but consensus-deterministic
on any custom chain, devnet, or fork-test.

## Conclusion

This item is the BAL-layer composition of the existing #52 / #60
/ #96 ethrex EIP-161 cluster. The bug surface is the **same**
preconditions; the audit-relevant question is whether the BAL
hash diverges as well as the state root. Per the source comment
in ethrex (`mod.rs:344–350`), ethrex's BAL is spec-aligned even
though its state transition isn't — so the divergence is on the
state root, not the BAL hash. Reth's flow needs verification.

The fix for #60 (remove the `amount > 0` filter from
`process_withdrawals`) would also close this item without
touching the BAL recorder.
