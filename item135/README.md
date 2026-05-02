# Item #135 — EIP-7702 access list pre-warming of authority addresses (EIP-2929) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #79, #82, #100, #101, #109, #110, #111, #113,
#119, #133.

**Prague-active.** Direct gas accounting impact via warm-vs-cold
access pricing for subsequent CALL/SLOAD operations on authority.

## Question

Per EIP-7702 spec step 4: *"Add authority to accessed_addresses (as
defined in EIP-2929)."*

This means after recovering an authority's address via ECDSA, the
client must add it to the per-tx access list. Subsequent operations
on this address (e.g., CALL from another contract, SLOAD on its
storage) are charged warm-access prices (100 gas) instead of
cold-access prices (2600+).

The S35 hypothesis: *Implementations may differ in (1) when the
warming happens (before vs after subsequent validations), (2) whether
warming happens for invalid auth tuples (chain_id mismatch, nonce
overflow, signature invalid, etc.), or (3) edge cases like duplicate
authorities in the same auth list.*

**Consensus relevance**: a divergence in warming behavior causes
gas-cost differences for subsequent operations on the authority
address → state divergence on tx that interacts with the authority
post-auth-list.

## Hypotheses

- **H1.** All six warm authority **after successful ECDSA recovery**.
- **H2.** All six skip warming when recovery fails (chain_id
  mismatch, nonce overflow, signature invalid, low-s violation,
  y_parity invalid).
- **H3.** All six warm authority **even if subsequent validation
  fails** (code-not-delegated, nonce-mismatch).
- **H4.** All six handle duplicate authorities (item #113) without
  redundant warming (re-add is idempotent).

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### geth (`core/state_transition.go:612-640`)

```go
func (st *stateTransition) validateAuthorization(auth *types.SetCodeAuthorization) (authority common.Address, err error) {
    // 1. chain_id check
    if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(...) != 0 {
        return authority, ErrAuthorizationWrongChainID  // NO warming
    }
    // 2. nonce overflow check
    if auth.Nonce+1 < auth.Nonce {
        return authority, ErrAuthorizationNonceOverflow  // NO warming
    }
    // 3. signature recovery
    authority, err = auth.Authority()
    if err != nil {
        return authority, ...  // NO warming
    }
    // Note it is added to the access list even if the authorization is invalid.
    st.state.AddAddressToAccessList(authority)  // WARMING happens here

    // 4. code check
    if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
        return authority, ErrAuthorizationDestinationHasCode  // already warmed
    }
    // 5. nonce check
    if have := st.state.GetNonce(authority); have != auth.Nonce {
        return authority, ErrAuthorizationNonceMismatch  // already warmed
    }
}
```

✓ H1, H2, H3.

Comment at line 631 explicitly states the warming-on-invalid-auth
intent: "Note it is added to the access list even if the
authorization is invalid."

### erigon (`execution/protocol/txn_executor.go:735-755`)

```go
// 1. chainId check
if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
    continue  // NO warming
}
// 2. authority recover
authorityPtr, err := auth.RecoverSigner(data, b[:])
if err != nil {
    continue  // NO warming
}
authority := accounts.InternAddress(*authorityPtr)

// 3. add authority account to accesses_addresses
verifiedAuthorities = append(verifiedAuthorities, authority)
// authority is added to accessed_address in prepare step
st.state.MarkAddressAccess(authority, false)  // WARMING

// 4. authority code should be empty or already delegated
if !codeHash.IsEmpty() {
    if !ok {
        continue  // already warmed
    }
}
```

✓ H1, H2, H3.

### besu (`ethereum/core/.../mainnet/CodeDelegationProcessor.java:90-129`)

```java
// chain_id, nonce, low-s, signature recovery checks first
if (chainIdMismatch) return;  // NO warming
if (nonce == MAX_NONCE) return;  // NO warming
if (signature.getS().compareTo(halfCurveOrder) > 0) return;  // NO warming

final Optional<Address> authorizer = codeDelegation.authorizer();
if (authorizer.isEmpty()) return;  // signature recovery failed, NO warming

// WARMING
eip7928AccessList.ifPresent(t -> t.addTouchedAccount(authorizer.get()));
result.addAccessedDelegatorAddress(authorizer.get());

// subsequent code/nonce checks may skip but authority IS warmed
```

✓ H1, H2, H3.

Note: besu maintains TWO access lists — EIP-2929
(`addAccessedDelegatorAddress`) and EIP-7928 (`addTouchedAccount`,
Block Access List for Amsterdam). Both are populated on successful
recovery.

### nethermind (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:354-389`)

```csharp
// chain_id, nonce, signature checks
if (chainIdMismatch) return InvalidChainId;  // NO warming
if (nonce == MAX) return InvalidNonce;  // NO warming
// low-s, y_parity, authority recovery
if (authority is null || s > halfN || ...) return InvalidSignature;  // NO warming

accessTracker.WarmUp(authorizationTuple.Authority);  // WARMING (line 383)

// subsequent code-deployed check
if (HasCode && !TryGetDelegation) {
    return InvalidAsCodeDeployed;  // already warmed
}
```

✓ H1, H2, H3.

### ethrex (`crates/vm/levm/src/utils.rs:285-326`)

```rust
// 1. chain_id check
if chain_id_not_zero && chain_id_not_equals_this_chain_id {
    continue;  // NO warming
}
// 2. nonce overflow
if auth_tuple.nonce == u64::MAX {
    continue;  // NO warming
}
// 3. authority = ecrecover(...)
let Some(authority_address) = eip7702_recover_address(&auth_tuple, self.crypto)? else {
    continue;  // NO warming
};

// 4. Add authority to accessed_addresses
self.substate.add_accessed_address(authority_address);  // WARMING

// 5. Verify code is empty or delegated
if !empty_or_delegated {
    continue;  // already warmed
}
```

✓ H1, H2, H3.

### revm (`crates/handler/src/pre_execution.rs:228-278`)

```rust
for authorization in auth_list {
    // 1. chain_id check
    if !auth_chain_id.is_zero() && auth_chain_id != current { continue; }  // NO warming
    // 2. nonce check
    if authorization.nonce() == u64::MAX { continue; }  // NO warming
    // 3. authority recovery
    let Some(authority) = authorization.authority() else {
        continue;  // NO warming
    };

    // 4. Add `authority` to `accessed_addresses`
    let mut authority_acc = journal.load_account_with_code_mut(authority)?;  // WARMING
    // load_account_with_code_mut warms the account in the journal

    // 5. code check
    if !bytecode.is_empty() && !bytecode.is_eip7702() {
        continue;  // already warmed
    }
    // ...
}
```

✓ H1, H2, H3.

Comment at line 246-247: "warm authority account and check nonce. /
4. Add `authority` to `accessed_addresses` (as defined in
[EIP-2929](./eip-2929.md).)"

## Cross-reference table

| Client | Warming method | Pre-recovery warm? | Post-validation warm? |
|---|---|---|---|
| revm/reth | `journal.load_account_with_code_mut(authority)` | ✗ | ✓ |
| geth | `state.AddAddressToAccessList(authority)` | ✗ | ✓ |
| erigon | `state.MarkAddressAccess(authority, false)` | ✗ | ✓ |
| besu | `result.addAccessedDelegatorAddress(authorizer)` + `addTouchedAccount` | ✗ | ✓ |
| nethermind | `accessTracker.WarmUp(authority)` | ✗ | ✓ |
| ethrex | `substate.add_accessed_address(authority)` | ✗ | ✓ |

All six produce identical observable warming behavior.

## Spec-vs-implementation: warming order

Per EIP-7702 spec, the auth list processing steps are:
1. chain_id check
2. nonce check
3. authority = ecrecover(...)
4. **Add authority to accessed_addresses**
5. Verify code is empty or delegated
6. Verify nonce matches
7. Apply delegation

All six clients follow this order: warming happens at step 4, AFTER
recovery (step 3) and BEFORE code/nonce validation (steps 5-6). If
steps 1-3 fail, no warming. If steps 5-6 fail, warming has already
happened.

## Cross-cuts

### with #82 (delegation cycles)

Per #82 audit, delegation cycles (A→B→A) resolve to one-hop only.
The authority warming applies to A (the EOA being delegated), not
the target B. Subsequent CALL on A goes to B's code (cold-access on
B unless B is also in access list).

### with #79 (EXTCODE* on delegated)

Per #79 audit: "EIP-2929 charges authority address only, not
delegation target — CALL dispatch is the only place target access
is charged."

Combined with this audit (#135): authority is warmed during auth-list
processing, target is NOT warmed by this step. If subsequent code
calls authority, the CALL dispatch path may warm the target.

### with #113 (multi-auth-same-authority)

Per #113: if the auth list has duplicate authorities, all are
processed in order with fresh state per iteration. Warming on
duplicates is idempotent (re-warming an already-warm address is a
no-op).

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — type-4 tx with auth list, then CALL authority).**
  Tx: auth list = [auth(A→B)], then calldata invokes a contract
  that CALLs A. After auth list, A is warm. CALL A costs warm-access
  (100). All six should match.

- **T1.2 (priority — same as T1.1 but auth list has invalid tuple).**
  Auth list = [auth(invalid signature for A)]. After processing, A
  should NOT be warm (recovery failed). Subsequent CALL A costs
  cold-access (2600+).

### T2 — Adversarial / edge cases

- **T2.1 (priority — chain_id mismatch).** Auth tuple has wrong
  chain_id. Authority NOT warmed. Subsequent CALL costs cold.

- **T2.2 (priority — code-not-delegated invalid auth).** Auth tuple
  signature valid, but authority has non-delegation code. Per spec,
  the auth is rejected (step 5) but authority IS warmed (step 4
  already happened). Subsequent CALL authority costs warm.

- **T2.3 (priority — nonce-mismatch invalid auth).** Same as T2.2
  but nonce check fails (step 6). Authority is warmed; subsequent
  CALL costs warm.

- **T2.4 (duplicate authority in auth list — multi-auth #113).**
  Auth list = [auth(A, n=5), auth(A, n=6)]. First processes A's nonce
  to 6. Second tuple's nonce check matches (after first auth bumped
  it to 6). Second auth applies. A is warmed once at first auth
  (idempotent on second).

## Adjacent consensus-critical paths flagged

1. **Authority warming in non-7702 contexts**: outside of type-4
   txs, no authority concept exists. EIP-2929 access list is
   independent. No issue.

2. **EIP-7928 (Amsterdam) Block Access List**: besu adds authorities
   to BOTH EIP-2929 and EIP-7928 lists. Other clients may differ at
   Amsterdam activation. Worth audit then.

## Priority fuzz targets

1. **T2.2 (code-not-delegated authority warming)** — verifies the
   subtle "warm-even-if-invalid-after-recovery" rule. Reachability A.

2. **T2.1 (chain_id-mismatch no-warming)** — verifies the
   "no-warming-before-recovery-success" rule.

3. **T1.1 (canonical warm-after-auth)** — basic verification.

## Conclusion

**Hypothesis disconfirmed.** All six clients warm authority addresses
identically per EIP-7702 spec step 4:
- After successful ECDSA recovery.
- Before subsequent code/nonce validation.
- Even if subsequent validation fails (subtle but spec-correct).
- No warming for chain_id-mismatch, nonce-overflow, signature-invalid,
  or low-s/y_parity-invalid auth tuples.

The behavior is uniform across two crypto library families
(secp256k1 implementations) and three access-list mechanisms
(geth's `AccessList`, besu's separate EIP-2929 and EIP-7928 trackers,
nethermind's `accessTracker`).

Cross-cuts with #79, #82, #113 all consistent.

No code changes warranted. Priority fuzz targets T2.2, T2.1, T1.1
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 Block Access List interaction with EIP-7702** — future
   Amsterdam audit.

## Recommendations (out of scope)

1. **EF state-test coverage**: T2.2 (code-not-delegated authority
   warming) is a subtle case. Verify the test suite includes
   "subsequent CALL costs warm" for this scenario.

2. **No client changes needed**: behavior is uniform and correct.
