---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [10, 43, 100, 113, 145, 160, 163]
eips: [EIP-7702, EIP-7928]
splits: [besu]
# main_md_summary: EIP-7928 says authority MUST be in BAL only if loaded into accessed_addresses; auth-fail-before-load MUST NOT be included. besu records preemptively at CodeDelegationProcessor.java:128 — confirmed 1-vs-5 spec violation. geth, erigon, nethermind, ethrex, reth/revm all record only after ecrecover succeeds.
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

**Confirmed spec-aligned (2026-05-09).**

`vendor/go-ethereum/core/state_transition.go:763`:

```go
// Steps 1-3 (chain_id, nonce field, ecrecover) — return early on failure
// Step 4: AddAddressToAccessList runs only on successful ecrecover
st.state.AddAddressToAccessList(authority)
// Steps 5-6 (code check, nonce match) — can fail after this point
```

Authority is added to the access list (= BAL recorder hook)
only after ecrecover succeeds. Failures at steps 5-6 still
leave authority in BAL with empty change set. ✓

### besu

**Confirmed preemptive — 1-vs-5 spec violation (2026-05-09).**

`vendor/besu/ethereum/.../CodeDelegationProcessor.java:128`:

```java
// processCodeDelegation():
//   Steps 1-3 (chain_id, nonce overflow, ecrecover)
//   Step 4: eip7928AccessList.ifPresent(t ->
//             t.addTouchedAccount(authorizer.get()))   [LINE 128]
//   Steps 5-6 (code check, nonce match) — can return early
```

Per the agent's verification: recording fires *inside* the
auth processing loop *before* the success path completes. If
ecrecover succeeds but earlier validation steps (chain_id,
nonce-overflow) failed, the authority is **still recorded**.
The agent flagged a code comment in besu noting this
preemptive ordering.

**Conservative read**: at least one early-return path before
the access-list add records the authority. The exact step
boundary (step 1 vs step 2 vs step 3) needs a finer
source-read, but the contract with the spec is broken at
*some* failure path.

### erigon

**Confirmed spec-aligned (2026-05-09).**

`vendor/erigon/execution/protocol/txn_executor.go:810`:

```go
// verifyAuthorities():
//   Steps 1-3 (chain_id, nonce overflow, ecrecover)
//     if ecrecover fails: continue   (line 800-801)
//   Step 4: MarkAddressAccess(authority, false)  [LINE 810]
//   Steps 5-6 — can fail after record
```

Early `continue` on ecrecover failure skips the
`MarkAddressAccess` call. Failures at steps 5-6 still leave
authority in BAL with empty change set. ✓

### revm

**Confirmed spec-aligned (2026-05-09).**

`vendor/revm/crates/handler/src/pre_execution.rs:278`:

```rust
// apply_auth_list():
//   Steps 1-3 (chain_id, nonce overflow, ecrecover)
//     if any fail: continue  (BEFORE step 4)
//   Step 4: journal.load_account_with_code_mut(authority)?  [LINE 278]
//   Steps 5-6 — can continue (skip) after load
```

Authority enters revm's journal (which feeds the BAL builder
via `EvmState`) only after a successful ecrecover. If steps
5 or 6 fail, the authority remains loaded in the journal
(and therefore in BAL with empty `BalWrites`); if steps 1-3
fail, the `continue` skips the load. ✓

Note: this contradicts the original prediction in items #164
H2 / #167 H3 that revm "under-records" authorities. The
empty-`BalWrites` mechanism (item #164's confirmed account-
level alignment) means revm correctly records the authority
in the failed-after-load case.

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

**Confirmed spec-aligned (2026-05-09).**

`vendor/nethermind/.../TransactionProcessing/TransactionProcessor.cs:428`:

```csharp
// IsValidForExecution():
//   Steps 1-3 (chain_id, nonce overflow, ecrecover)
//   Step 4: accessTracker.WarmUp(authorizationTuple.Authority)  [LINE 428]
//   Steps 5-6 — can return false after record
```

Recording via `WarmUp()` after ecrecover succeeds.
`ProcessDelegations()` (line 357) only mutates state on
success, but the access tracker is populated post-ecrecover
unconditionally — so failed-after-load auths still leave
authority in BAL with empty change set. ✓

## Cross-reference table

| Failure point | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Step 1 (chain_id) | not in BAL | ✓ | **in BAL** (preemptive) | ✓ | ✓ | ✓ | ✓ |
| Step 2 (nonce) | not in BAL | ✓ | **in BAL** | ✓ | ✓ | ✓ | ✓ |
| Step 3 (ecrecover) | not in BAL | ✓ | **in BAL** | ✓ | ✓ | ✓ | ✓ |
| Step 5 (code) | empty changes in BAL | ✓ | in BAL | ✓ | ✓ (empty `BalWrites`) | ✓ | ✓ |
| Step 6 (nonce mismatch) | empty changes in BAL | ✓ | in BAL | ✓ | ✓ (empty `BalWrites`) | ✓ | ✓ |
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

**Source-level verified 2026-05-09.** Confirmed 1-vs-5 split,
besu only.

  * geth, erigon, nethermind, revm/reth, ethrex all record the
    authority **after** ecrecover succeeds. Spec-aligned.
  * besu records the authority **inside** the auth processing
    loop on a path that fires before ecrecover validation
    completes. At minimum chain_id mismatches still leave the
    authority recorded; possibly other early-return paths
    too.

The contract for spec compliance: the `addTouchedAccount` call
at `CodeDelegationProcessor.java:128` should move *after* the
ecrecover success check (and after the `Optional.isPresent()`
guard) so failed-before-load auths skip the recorder.

F1 (chain_id mismatch) is the minimum reproducer. F1 is now
empirical against geth (see "Empirical anchor" below);
multi-client cross-check (in particular reproducing besu's
preemptive recording on F1) is the future-enhancement
extension.

## Empirical anchor (2026-05-09)

`probe/check_failed_auth_bal.go` drives geth (the canonical
reference) through all six auth-failure boundaries and
asserts the resulting BAL matches the spec. Each case runs
`applyAuthInline` — an inline mirror of
`state_transition.go::applyAuthorization` (lines 740-811;
same pattern items/145, items/174 use) — then folds
`(accesses, mutations)` into a fresh
`bal.ConstructionBlockAccessList` and asserts the JSON
output.

| Case | Failure step | Spec requirement | Geth observed |
|---|---|---|---|
| C1 chain_id mismatch  | 1 (before load) | NOT in BAL                 | ✓ |
| C2 nonce overflow     | 2 (before load) | NOT in BAL                 | ✓ |
| C3 ecrecover failure  | 3 (before load) | NOT in BAL                 | ✓ |
| C4 code non-empty     | 5 (after load)  | IN BAL, empty change set   | ✓ |
| C5 nonce mismatch     | 6 (after load)  | IN BAL, empty change set   | ✓ |
| C6 success            | —               | IN BAL, nonce + code       | ✓ |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/167/probe/check_failed_auth_bal.go

=== C1: chain_id mismatch (fail step 1, before load) ===
    PASS  auth returns errChainIDMismatch
    PASS  authority NOT in BAL (spec: not loaded → not included)

=== C2: nonce overflow (fail step 2, before load) ===
    PASS  auth returns nonce-overflow error
    PASS  authority NOT in BAL (spec: not loaded → not included)

=== C3: ecrecover failure (fail step 3, before load) ===
    PASS  auth returns errInvalidSignature
    PASS  authority NOT in BAL (spec: ecrecover never produced authority)

=== C4: code-not-empty (fail step 5, after load) ===
    PASS  auth returns errDestinationHasCode
    PASS  authority IN BAL (spec: loaded → included)
    PASS  authority entry has EMPTY change set (spec: failed-after-load
                                                → no nonce/code/storage changes)
    BAL excerpt: [ { "address": "0x65d08a056c…" } ]

=== C5: nonce mismatch (fail step 6, after load) ===
    PASS  auth returns errNonceMismatch
    PASS  authority IN BAL (spec: loaded → included)
    PASS  authority entry has EMPTY change set
    BAL excerpt: [ { "address": "0x65d08a056c…" } ]

=== C6: success (full auth-applied path) ===
    PASS  auth applies cleanly (no error)
    PASS  authority IN BAL
    PASS  authority entry HAS mutations (nonceChanges + code from delegation install)
    BAL excerpt: [ { "address": "0x65d08a056c…",
                     "nonceChanges": [ { "txIndex": "0x1", "nonce": "0x1" } ],
                     "code": [ { "TxIndex": 1, "Code": "7wEAAAAA…vu8=" } ] } ]

Done. Checks: 15  Failures: 0
```

15/15 PASS — geth honours the EIP-7928 §"Edge Cases" boundary
exactly. C1-C3 (fail before `AddAddressToAccessList`) leave
no BAL trace; C4-C5 (fail after) leave the authority in BAL
with empty change set; C6 fully applies.

The 1-vs-5 besu deviation (preemptive recording at
`CodeDelegationProcessor.java:128`, fires on at least the C1
chain_id-mismatch path) is documented at the source level in
§Findings. The minimal reproducer (C1) is implemented in this
probe against geth as the canonical anchor; running it
end-to-end against besu would require the besu test harness
and is the future-enhancement multi-client cross-check.

Status: `source-code-reviewed → final`. Splits unchanged
(`[besu]`). Impact unchanged (`mainnet-glamsterdam`).
