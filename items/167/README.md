---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [10, 43, 100, 113, 145, 160, 163]
eips: [EIP-7702, EIP-7928]
splits: [besu]
# main_md_summary: EIP-7928 says authority MUST be in BAL only if loaded into accessed_addresses; if auth fails before loading, MUST NOT be included. Besu records authority preemptively before delegation resolution — likely 1-vs-5 spec violation.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 167: EIP-7928 EIP-7702 authority recording on failed delegation

## Summary

EIP-7928 §"Edge Cases" carries a precise rule for EIP-7702
authorisations:

> **EIP-7702 Delegations:** The authority address MUST be
> included with nonce and code changes after any successful
> delegation set, update, or clear. **If authorization fails
> after the authority address has been loaded and added to
> `accessed_addresses` (per EIP-2929), it MUST still be included
> with an empty change set; if authorization fails before the
> authority is loaded, it MUST NOT be included.** The
> delegation target MUST NOT be included during delegation
> creation or modification and MUST only be included once it is
> actually loaded as an execution target …

The boundary line is sharp: **authority loaded ⇒ included** (with
empty changes if auth then failed); **authority not loaded ⇒
excluded entirely**.

The audit project's existing item #43 (final) covers the EIP-7702
auth-tuple validation steps. The relevant point is that auth
processing has multiple validation steps:

  1. Verify chain_id (no state access).
  2. Verify nonce field is `< u64::MAX` (no state access).
  3. **Recover authority via ecrecover** (no state access).
  4. Add authority to `accessed_addresses` (EIP-2929) **state
     access boundary**.
  5. Verify code of authority is empty or already delegated
     (state access).
  6. Verify nonce of authority matches `auth_tuple.nonce`
     (state access).
  7. Refund / state-gas accounting (item #133, #157).
  8. Set authority code = delegation designator.

The spec dividing line — "authority loaded" — sits between step
3 and step 4 (or between step 4 and step 5, ambiguously, since
the access-list add IS the load). If validation fails at step
1, 2, or 3 (fail before load), authority must NOT be in BAL. If
it fails at step 5 or 6 (fail after load), authority MUST be in
BAL with empty change set. If it succeeds, authority MUST be in
BAL with `nonce_changes` (the bumped nonce) and `code_changes`
(the delegation designator).

The agent's mapping flagged besu as adding authority
preemptively before delegation resolution
(`CodeDelegationProcessor.java:128, 139, 155`). That suggests
besu records the authority **even on chain-id mismatch** or
**ecrecover failure** — a 1-vs-5 spec violation.

ethrex records authority via
`crates/vm/levm/src/utils.rs:325`
`record_touched_address(authority_address)`, called between step
4 and step 5 in `eip7702_set_access_code`
(`utils.rs:280–364`) — spec-aligned.

The other clients' precise recording-call timing was not surfaced
in the mapping; needs verification.

## Question

For an EIP-7702 type-4 transaction with an authorisation list:

  1. If the auth tuple's `chain_id` doesn't match (step 1 fails,
     before load), is the authority in the BAL?
  2. If the auth tuple's nonce field is `u64::MAX` (step 2 fails,
     before load), is the authority in the BAL?
  3. If `ecrecover` fails (step 3 fails, before load), is the
     authority in the BAL?
  4. If the authority's code is non-empty and not a delegation
     (step 5 fails, after load), is the authority in the BAL
     with empty change set?
  5. If the authority's nonce mismatches (step 6 fails, after
     load), is the authority in the BAL with empty change set?
  6. On success: is the authority in the BAL with
     `nonce_changes = [(i, nonce+1)]` and `code_changes = [(i,
     delegation_designator)]`?

## Hypotheses

- **H1.** ethrex matches the spec on all six branches via the
  `record_touched_address` placement at
  `utils.rs:325` (between step 4 and step 5).
- **H2.** besu records authority in **all** branches (preemptive
  addition before step 1 / 2 / 3 evaluation), violating the
  spec for chain_id / nonce / ecrecover failures.
- **H3.** geth, erigon, nethermind, reth/revm: behaviour
  unverified; possible variations on whether ecrecover failure
  emits a BAL entry.
- **H4.** The chain_id mismatch case is the cleanest negative
  test: a tx with one auth tuple where `chain_id = 999` (vs.
  network's `1`) means authority is recovered but never added
  to `accessed_addresses`. Spec: authority NOT in BAL. Besu:
  authority IN BAL.
- **H5.** Item #163 (cross-tx EIP-7702 exists pollution,
  ethrex-only, remediated upstream) is unrelated but in the
  same domain — the test scaffolding (helper bytecode, fresh
  authority key, etc.) can be reused for this item's fixtures.

## Findings

### geth

`core/state_processor.go` and EVM auth processing path: not
mapped in detail. Source-read needed.

### besu

`vendor/besu/ethereum/.../CodeDelegationProcessor.java:128, 139,
155`:

```java
// (mapping report; preemptive addition before delegation
// resolution check)
addTouchedAccount(authority_address);
// then validation
```

Per the agent's interpretation: "failed delegations still record
the authority address" — i.e., even chain_id / nonce / ecrecover
failures emit a BAL entry. **Likely 1-vs-5 spec violation.**

### erigon

`vendor/erigon/execution/protocol/state/`: auth processing path
not mapped. The general pattern ("BAL entries follow state
reads/writes via the version map") suggests authority is
recorded via the access-list add at step 4 — only after a
successful ecrecover. Likely spec-aligned, but unverified.

### revm

`vendor/revm/crates/handler/src/handler.rs` auth processing flow:
not directly mapped. revm's post-hoc state-delta model means
authority appears in BAL iff the auth processing produced a
state mutation. Branch behaviour:

  * Steps 1, 2, 3 fail (no state access) → no BAL entry. ✓ vs.
    spec.
  * Steps 5, 6 fail (state access happened but no mutation) →
    revm's `accessed_addresses` set is updated, but BAL recorder
    relies on `EvmState` mutations. **Authority likely NOT in
    BAL** — same divergence axis as item #164.

If item #164's broader divergence is confirmed, this item's
behaviour for revm/reth is the **subset of #164** specific to
EIP-7702: revm under-records authorities on failed-after-load
auths.

### ethrex

`vendor/ethrex/crates/vm/levm/src/utils.rs:280–364`:

```rust
pub fn eip7702_set_access_code(&mut self) -> Result<(), VMError> {
    for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
        // Step 1: chain id
        if chain_id_not_zero && chain_id_not_equals_this_chain_id {
            continue;  // fail before load → not in BAL ✓
        }
        // Step 2: nonce
        if auth_tuple.nonce == u64::MAX {
            continue;  // fail before load → not in BAL ✓
        }
        // Step 3: ecrecover
        let Some(authority_address) = eip7702_recover_address(&auth_tuple, self.crypto)? else {
            continue;  // fail before load → not in BAL ✓
        };
        // Step 4: add to access list, load authority
        let authority_account = self.db.get_account(authority_address)?;
        let authority_exists = authority_account.exists;
        let authority_info = authority_account.info.clone();
        let authority_code = self.db.get_code(authority_info.code_hash)?;
        self.substate.add_accessed_address(authority_address);

        // Step 4a (post-load): record for BAL **regardless of remaining validation**
        if let Some(recorder) = self.db.bal_recorder.as_mut() {
            recorder.record_touched_address(authority_address);
        }

        // Step 5: code check
        let empty_or_delegated = authority_code.bytecode.is_empty()
            || code_has_delegation(&authority_code.bytecode)?;
        if !empty_or_delegated {
            continue;  // fail after load → in BAL with empty changes ✓
        }
        // Step 6: nonce match
        if authority_info.nonce != auth_tuple.nonce {
            continue;  // fail after load → in BAL with empty changes ✓
        }
        // Step 7: refund (item #133/#157)
        // Step 8: set delegation code
        ...
    }
    Ok(())
}
```

Direct match for the spec on all six branches.

### nethermind

Auth processing path not specifically mapped. Likely spec-aligned
via `AddAccountRead`, but unverified.

## Cross-reference table

| Failure point | Spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Step 1 (chain_id) | not in BAL | ? | **in BAL** (preemptive) | likely ✓ | likely ✓ | ✓ | likely ✓ |
| Step 2 (nonce) | not in BAL | ? | **in BAL** | likely ✓ | likely ✓ | ✓ | likely ✓ |
| Step 3 (ecrecover) | not in BAL | ? | **in BAL** | likely ✓ | likely ✓ | ✓ | likely ✓ |
| Step 5 (code) | empty changes in BAL | ? | in BAL | likely ✓ | likely ✓ | ✓ | likely **not** in BAL (#164) |
| Step 6 (nonce mismatch) | empty changes in BAL | ? | in BAL | likely ✓ | likely ✓ | ✓ | likely **not** in BAL (#164) |
| Success | in BAL with nonce+code | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

  * **F1 — chain_id mismatch.** Tx with auth tuple `chain_id =
    999`, network `chain_id = 1`. Authority `X` is in calldata's
    auth list. Expected canonical: X not in BAL. Besu (per H2):
    X in BAL.
  * **F2 — ecrecover failure.** Auth tuple with crafted r, s
    that produce no valid recovery (or recovery to the zero
    address — needs care). Authority undefined. Expected
    canonical: no extra BAL entry; tx-level state mutations
    (sender nonce, gas) only.
  * **F3 — Code-not-empty failure.** Auth tuple with valid
    signature for authority `X`. Pre-state has `X` with non-empty
    non-delegation code. Expected canonical: X in BAL with empty
    change set (auth fails after load).
  * **F4 — Nonce mismatch.** Auth tuple `nonce = 5` for
    authority `X` whose actual nonce is `7`. Expected canonical:
    X in BAL with empty change set.
  * **F5 — Success.** Standard happy-path. Expected: X in BAL
    with `nonce_changes = [(1, 6)]`, `code_changes = [(1,
    0xef0100<delegation_target>)]`.

F1 is the cleanest negative test for besu's preemptive recording.

## Mainnet reachability

Glamsterdam not yet activated. EIP-7702 is mainnet-active
at Prague (Pectra). Once Glamsterdam activates, this
divergence is mainnet-reachable on **any** type-4 tx whose
auth list contains even one tuple with a wrong chain_id, an
ecrecover failure, or a nonce mismatch. Spam-resistance
auth-tuple entries in production txs make this common.

## Conclusion

Hypothesis stage. Item #43 (final) and #145 (final) cover the
adjacent EIP-7702 mechanics; this item adds the BAL-recording
layer.

ethrex's source-level alignment is verifiable directly. Besu's
preemptive-recording flag from the agent is concerning and
warrants F1-F4 as the first concrete fixtures. The geth /
erigon / nethermind / revm recording timing all need
source-reading verification before the splits column can be
finalised.
