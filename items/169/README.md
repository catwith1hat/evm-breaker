---
status: final
impact: synthetic-state
last_update: 2026-05-09
builds_on: [52, 60, 96, 160]
eips: [EIP-4895, EIP-161, EIP-7928]
splits: [ethrex]
# main_md_summary: EIP-7928 says withdrawal recipients MUST be in BAL regardless of amount. All 6 clients record them — BAL hashes match. Ethrex composes with #60: BAL recorder records the recipient (extend_touched_addresses bypasses the amount filter), but the state-transition pipeline filters amount > 0 in process_withdrawals — recipient address is NOT actually touched in state, so EIP-161 cleanup of pre-existing empty accounts doesn't fire. The divergence shows up as a state-root mismatch, NOT a BAL hash mismatch.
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

**Confirmed spec-aligned (2026-05-09).**

`vendor/go-ethereum/consensus/beacon/consensus.go:347-363`:

```go
// ensure that target account is included as a read in the
// BAL even if the withdrawal amount is zero
state.GetBalance(w.Address)               // line 354
state.AddBalance(w.Address, amount, ...)  // line 359
```

The explicit `GetBalance(w.Address)` at line 354 is **deliberate**
spec-alignment — the team added it specifically to ensure
amount=0 recipients land in the BAL via the canonical access-list
hooks. ✓

### besu

**Confirmed spec-aligned (2026-05-09).**

`vendor/besu/ethereum/.../mainnet/WithdrawalsProcessor.java:28-46`
calls `addTouchedAccount(account.getAddress())` unconditionally
per withdrawal. ✓

### erigon

**Confirmed spec-aligned (2026-05-09).**

`vendor/erigon/execution/protocol/rules/merge/merge.go:180-190`
loops over withdrawals with no amount filter, calls
`state.AddBalance(addresses.InternAddress(w.Address),
*amountInWei, ...)` for each. The standard AddBalance path
marks the recipient touched even at amount=0. ✓

### revm

**Confirmed spec-aligned (2026-05-09).**

`vendor/revm/bins/revme/src/cmd/blockchaintest/post_block.rs:37-48`
loops over withdrawals (no amount filter) and calls
`evm.ctx_mut().journal_mut().balance_incr(withdrawal.address,
amount.saturating_mul(U256::from(ONE_GWEI)))`. The journal's
`balance_incr` (in `crates/context/src/journal/inner.rs`)
unconditionally calls `load_account_mut(db, address)` which
marks the account as touched in the journal. Even with
`saturating_mul(0) = 0`, the touch fires and surfaces in
`EvmState` — ✓ via item #164's confirmed account-level
mechanism (empty `BalWrites`).

### ethrex

**Confirmed BAL-aligned, state-NOT-aligned (2026-05-09).**
This is the internal inconsistency.

`vendor/ethrex/crates/vm/backends/levm/mod.rs:344-350` — BAL
recorder:

```rust
// Withdrawal recipients regardless of amount. The amount
// filter only applies to balance_changes, not
// touched_addresses.
recorder.extend_touched_addresses(
    withdrawals.iter().map(|w| w.address)
);
```

`vendor/ethrex/crates/vm/backends/levm/mod.rs:2467-2476`
state transition `process_withdrawals`:

```rust
.filter(|withdrawal| withdrawal.amount > 0)
```

The amount=0 recipient is in the BAL (via the explicit
extend_touched_addresses) but **not in state-modified set** —
the underlying account is never `get_account_mut`'d, so
EIP-161 cleanup of pre-existing empty accounts doesn't fire.
This is the existing #60 / #96 finding surfaced through the
BAL lens.

Effect: BAL hash matches the canonical 5; state root differs.
The chain-split signal is the state root, NOT the BAL hash.

### nethermind

**Confirmed spec-aligned (2026-05-09).**

`vendor/nethermind/.../Withdrawals/WithdrawalProcessor.cs:25-46`
loops over all withdrawals (no amount filter), calls
`AddToBalanceAndCreateIfNotExists(withdrawal.Address,
withdrawal.AmountInWei, spec)` for every withdrawal. The call
touches the account regardless of amount. ✓

## Cross-reference table

| Aspect | spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| `X` in BAL on amount=0 | required | ✓ (explicit GetBalance) | ✓ | ✓ | ✓ (balance_incr → touch) | ✓ (extend_touched) | ✓ |
| `balance_changes` for `X` on amount=0 | empty | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| State touches `X` on amount=0 | required (EIP-161) | ✓ | ✓ | ✓ | ✓ | ✓ | **✗ (#60 bug)** | ✓ |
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


## Conclusion

**Source-level verified 2026-05-09.** All 6 clients are
spec-aligned on the BAL recording layer — the recipient
address appears in BAL with empty `balance_changes` on
amount=0 withdrawals across geth (explicit `GetBalance`),
besu (`addTouchedAccount` unconditional), erigon
(standard `AddBalance` path), nethermind
(`AddToBalanceAndCreateIfNotExists`), reth/revm (`balance_incr
→ load_account_mut → EvmState entry → empty BalWrites`), and
ethrex (`extend_touched_addresses` bypasses the amount filter).

**BAL hashes therefore match across all 6 clients on
amount=0 withdrawals.** The chain-split signal is **state root**,
not BAL hash, and is the existing #60 / #96 / #52 finding —
ethrex's `process_withdrawals` filter at `mod.rs:1877, 2109`
prevents the actual touch. EIP-161 cleanup of pre-existing
empty accounts doesn't fire on ethrex.

Impact downgraded from `mainnet-glamsterdam` to
`synthetic-state` because:

  1. The BAL layer itself is spec-aligned in all clients.
  2. The state-root divergence requires a pre-existing empty
     account, which is unreachable on canonical mainnet
     (pruned by Spurious Dragon and Merge).

Splits remain `[ethrex]` to document the internal
inconsistency: the BAL records the recipient as touched, but
the state pipeline doesn't actually touch the underlying
account. Architectural anti-pattern even if the current
observable matches across clients on the BAL.

The fix for #60 (remove `amount > 0` filter from
`process_withdrawals`) closes this item end-to-end without
touching the BAL recorder. Status: `source-code-reviewed →
final` after empirical witness below.

## Empirical anchor (2026-05-09)

`probe/check_amount_zero_withdrawal.go` drives geth's
canonical withdrawal-Finalize path on an in-memory
`state.StateDB` and inspects the resulting BAL:

| #  | amount      | expected outcome                                |
|----|-------------|-------------------------------------------------|
| C1 | 0           | recipient IN BAL with empty balance_changes     |
| C2 | 32 gwei     | recipient IN BAL with balance_changes recorded  |

Run on bal-devnet-6 geth (HEAD `73944e329`):

```
$ cd vendor/go-ethereum && go run ../../items/169/probe/check_amount_zero_withdrawal.go

=== C1: amount=0 withdrawal to A ===
[
    {
        "address": "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
    }
]

  PASS  C1: recipient 0xaaAa…aaAa is in BAL on amount=0 withdrawal (spec mandate)
  PASS  C1: recipient 0xaaAa…aaAa has NO balanceChanges (amount was 0 → no balance to record)

=== C2: amount>0 withdrawal to B (positive control) ===
[
    {
        "address": "0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
        "balanceChanges": [
            {
                "txIndex": "0x1",
                "balance": "32000000000000000000"
            }
        ]
    }
]

  PASS  C2: recipient 0xbBbB…bBbB in BAL on amount>0 withdrawal
  PASS  C2: recipient 0xbBbB…bBbB HAS balanceChanges (amount>0 → balance change)

Done. Checks: 4  Failures: 0
```

C1 is the empirical witness for the BAL-side property:

  * Recipient `0xAaAa…AAAa` appears in the BAL with **NO**
    `balanceChanges` field. This is the canonical "address
    is touched but balance unchanged" shape mandated by
    EIP-7928 §"Scope and Inclusion" + §"Balance" for amount=0
    withdrawals.
  * The mechanism is `consensus/beacon/consensus.go:354`'s
    explicit `state.GetBalance(w.Address)` (with the inline
    comment "ensure that target account is included as a
    read in the BAL even if the withdrawal amount is zero").
    The unconditional read marks the recipient as accessed
    in the journal; the BAL recorder picks it up via the
    standard access-list pathway. Subsequent
    `state.AddBalance(w.Address, 0, ...)` does not produce
    a balanceChanges entry because `0 + 0 = 0`.

C2 is the positive control: amount=32 gwei (32×10⁹ wei =
3.2×10¹⁰ wei = `32000000000000000000` per the gwei→wei
conversion at `consensus.go:357-358`) appears in
`balanceChanges` at txIndex 0x1 (post-execution = `n+1` with
n=0 user txs in the probe).

The probe witnesses **only the BAL-side property**: amount=0
recipient is in the BAL. It does NOT exercise the ethrex
state-side bug — that's `process_withdrawals` filtering
`amount > 0` at `crates/vm/backends/levm/mod.rs:1877, 2109`,
which is the existing #60/#96 finding. Composing #60 with
this probe: the BAL hashes match across all six clients on
amount=0 withdrawals (per the source-level audit), but
ethrex's state root diverges (per #60's empirical fixture)
when the recipient is a pre-existing empty account that
EIP-161 should clean up.

Status: `source-code-reviewed → final`. Splits remain
`[ethrex]` to document the internal inconsistency
(state-vs-BAL); impact `synthetic-state` (mainnet has no
pre-existing empty accounts to trigger the EIP-161 path).
