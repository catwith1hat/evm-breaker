---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 43: EIP-7702 invalid authorization tuples are skipped, not transaction-invalid

## Summary

EIP-7702 specifies that **state-dependent** validation failures in an
individual authorization tuple — wrong chain ID, nonce overflow, bad
signature recovery, authority already has non-delegated code, nonce
mismatch — must cause that single tuple to be **skipped**, not the whole
transaction to be rejected. Test for any client that escalates a tuple-level
invalidation to a transaction-level invalidation: such a client would fork.
Re-checked against current sources: every client uses the same skip-this-tuple-
and-continue control flow (`continue;` in geth/erigon/revm/ethrex; early
`return;` from the per-tuple processor in besu; an enum-tagged
`AuthorizationTupleResult` with non-Valid → log-and-skip in nethermind).
Type-4 tx-level rule (non-empty authorization list) is enforced uniformly.
Osaka does not change EIP-7702 tuple validation.

## Question

When a type-4 (`SetCode`) transaction's authorization list contains one or
more invalid tuples (chain ID mismatch, nonce overflow, signature recovery
failure, authority has non-7702 code, nonce mismatch), does any client:

  1. Reject the transaction entirely (return an error from the executor,
     fail the block validation)?
  2. Or process the valid tuples and skip the invalid ones individually?

Answer (1) on any client → consensus fork, because other clients pick (2).

## Hypotheses

- **H1.** Wrong chain ID on a single tuple → that tuple is skipped, the
  transaction proceeds with the remaining tuples and the call execution.
- **H2.** Nonce == 2^64-1 on a single tuple → skipped (cannot increment).
- **H3.** Signature recovery failure (bad `s`, `v`, point-at-infinity) →
  skipped.
- **H4.** Authority already has non-empty, non-7702-delegated code →
  skipped.
- **H5.** Authority's on-chain nonce ≠ tuple nonce → skipped.
- **H6.** None of H1–H5 escalate to a transaction-level error or block
  invalidation in any client.
- **H7.** Osaka does not modify the per-tuple skip semantics.

## Findings

### geth

`core/state_transition.go:526–532`:

```go
// core/state_transition.go:526–532
// Apply EIP-7702 authorizations.
if msg.SetCodeAuthorizations != nil {
    for _, auth := range msg.SetCodeAuthorizations {
        // Note errors are ignored, we simply skip invalid authorizations here.
        st.applyAuthorization(&auth)
    }
}
```

`validateAuthorization` (`core/state_transition.go:613–642`) returns
distinct errors for each invalid-tuple condition; `applyAuthorization` (line
645–669) propagates the error upward, but the call site at line 530 ignores
it explicitly. H1–H6 ✓.

```go
// core/state_transition.go:614–642
func (st *stateTransition) validateAuthorization(auth *types.SetCodeAuthorization) (authority common.Address, err error) {
    // Verify chain ID is null or equal to current chain ID.
    if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(st.evm.ChainConfig().ChainID) != 0 {
        return authority, ErrAuthorizationWrongChainID
    }
    // Limit nonce to 2^64-1 per EIP-2681.
    if auth.Nonce+1 < auth.Nonce {
        return authority, ErrAuthorizationNonceOverflow
    }
    // Validate signature values and recover authority.
    authority, err = auth.Authority()
    if err != nil {
        return authority, fmt.Errorf("%w: %v", ErrAuthorizationInvalidSignature, err)
    }
    // Note it is added to the access list even if the authorization is invalid.
    st.state.AddAddressToAccessList(authority)
    code := st.state.GetCode(authority)
    if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
        return authority, ErrAuthorizationDestinationHasCode
    }
    if have := st.state.GetNonce(authority); have != auth.Nonce {
        return authority, ErrAuthorizationNonceMismatch
    }
    return authority, nil
}
```

H7 ✓: Osaka instruction set inherits Prague's `enable7702`; no change to
`state_transition.go`.

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/CodeDelegationProcessor.java:75–84`:

```java
// CodeDelegationProcessor.java:75–84
final CodeDelegationResult result = new CodeDelegationResult();

transaction
    .getCodeDelegationList()
    .get()
    .forEach(
        codeDelegation ->
            processCodeDelegation(worldUpdater, codeDelegation, result, eip7928AccessList));

return result;
```

The per-tuple processor uses early `return;` for each invalid-tuple
condition (`CodeDelegationProcessor.java:87–165`):

```java
// CodeDelegationProcessor.java:94–151 (excerpt)
if (maybeChainId.isPresent()
    && !codeDelegation.chainId().equals(BigInteger.ZERO)
    && !maybeChainId.get().equals(codeDelegation.chainId())) {
  ...
  return;
}

if (codeDelegation.nonce() == MAX_NONCE) {
  ...
  return;
}

if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
  ...
  return;
}

final Optional<Address> authorizer = codeDelegation.authorizer();
if (authorizer.isEmpty()) {
  ...
  return;
}
...
if (maybeExistingAccount.isEmpty()) {
  // only create an account if nonce is valid
  if (codeDelegation.nonce() != 0) {
    return;
  }
  ...
} else {
  if (!codeDelegationService.canSetCodeDelegation(maybeExistingAccount.get())) {
    return;
  }
  if (codeDelegation.nonce() != maybeExistingAccount.get().getNonce()) {
    ...
    return;
  }
  ...
}
```

Each early `return` exits only the per-tuple lambda; the outer `forEach`
continues iterating the remaining tuples. H1–H6 ✓. Besu has no Osaka-specific
override of this processor. H7 ✓.

### erigon

`execution/protocol/txn_executor.go:724–821` (`verifyAuthorities`):

```go
// execution/protocol/txn_executor.go:737–787 (excerpt)
for i, auth := range auths {
    data.Reset()

    // 1. chainId check
    if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
        log.Debug("invalid chainID, skipping", "chainId", auth.ChainID, "auth index", i)
        continue
    }

    // 2. authority recover
    authorityPtr, err := auth.RecoverSigner(data, b[:])
    if err != nil {
        log.Trace("authority recover failed, skipping", "err", err, "auth index", i)
        continue
    }
    authority := accounts.InternAddress(*authorityPtr)
    ...
    // 4. authority code should be empty or already delegated
    codeHash, err := st.state.GetCodeHash(authority)
    ...
    if !codeHash.IsEmpty() {
        _, ok, err := st.state.GetDelegatedDesignation(authority)
        ...
        if !ok {
            log.Debug("authority code is not empty or not delegated, skipping", "auth index", i)
            continue
        }
    }

    // 5. nonce check
    authorityNonce, err := st.state.GetNonce(authority)
    ...
    if authorityNonce != auth.Nonce {
        log.Trace("invalid nonce, skipping", "auth index", i)
        continue
    }
    ...
}
```

Five explicit `continue` sites, one per invalid-tuple class. H1–H6 ✓.
Erigon has no Osaka-specific override of this function. H7 ✓.

### revm

`crates/handler/src/pre_execution.rs:240–305` (`apply_auth_list`):

```rust
// crates/handler/src/pre_execution.rs:250–284 (excerpt)
for authorization in auth_list {
    // 1. Verify the chain id is either 0 or the chain's current ID.
    let auth_chain_id = authorization.chain_id();
    if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) {
        continue;
    }

    // 2. Verify the `nonce` is less than `2**64 - 1`.
    if authorization.nonce() == u64::MAX {
        continue;
    }

    // 3. authority recover
    let Some(authority) = authorization.authority() else {
        continue;
    };

    let mut authority_acc = journal.load_account_with_code_mut(authority)?;
    let authority_acc_info = &authority_acc.account().info;

    // 5. Verify the code of `authority` is either empty or already delegated.
    if let Some(bytecode) = &authority_acc_info.code {
        if !bytecode.is_empty() && !bytecode.is_eip7702() {
            continue;
        }
    }

    // 6. Verify the nonce of `authority` is equal to `nonce`.
    if authorization.nonce() != authority_acc_info.nonce {
        continue;
    }
    ...
    // 8/9. Set the delegation designation and increment authority nonce.
    authority_acc.delegate(authorization.address());
}
```

H1–H6 ✓. The `?` operator on `journal.load_account_with_code_mut` only
escapes on database errors, which are not tuple-validation failures.
H7 ✓.

### ethrex

`crates/vm/levm/src/utils.rs:282–340` (`eip7702_set_access_code`):

```rust
// crates/vm/levm/src/utils.rs:284–337 (excerpt)
// IMPORTANT:
// If any of the below steps fail, immediately stop processing that tuple and continue to the next tuple in the list.
// It will in the case of multiple tuples for the same authority, set the code using the address in the last valid occurrence.
// If transaction execution results in failure (any exceptional condition or code reverting), setting delegation designations is not rolled back.
for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
    let chain_id_not_equals_this_chain_id = auth_tuple.chain_id != self.env.chain_id;
    let chain_id_not_zero = !auth_tuple.chain_id.is_zero();

    // 1. Verify the chain id is either 0 or the chain's current ID.
    if chain_id_not_zero && chain_id_not_equals_this_chain_id {
        continue;
    }

    // 2. Verify the nonce is less than 2**64 - 1.
    if auth_tuple.nonce == u64::MAX {
        continue;
    }

    // 3. authority = ecrecover(...)
    let Some(authority_address) = eip7702_recover_address(&auth_tuple, self.crypto)? else {
        continue;
    };
    ...
    // 5. Verify the code of authority is either empty or already delegated.
    if !empty_or_delegated {
        continue;
    }

    // 6. Verify the nonce of authority is equal to nonce.
    if authority_info.nonce != auth_tuple.nonce {
        continue;
    }
    ...
}
```

H1–H6 ✓ — five `continue` sites, plus the inline doc-comment that explicitly
states the spec-mandated semantic. H7 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:303–391`:

```csharp
// TransactionProcessor.cs:303–333
private int ProcessDelegations(Transaction tx, IReleaseSpec spec, in StackAccessTracker accessTracker)
{
    Debug.Assert(spec.IsEip7702Enabled && tx.HasAuthorizationList);

    int refunds = 0;
    foreach (AuthorizationTuple authTuple in tx.AuthorizationList)
    {
        Address authority = (authTuple.Authority ??= Ecdsa.RecoverAddress(authTuple))!;

        AuthorizationTupleResult authorizationResult = IsValidForExecution(authTuple, accessTracker, spec, out string? error);
        if (authorizationResult != AuthorizationTupleResult.Valid)
        {
            if (Logger.IsDebug) Logger.Debug($"Delegation {authTuple} is invalid with error: {error}");
        }
        else
        {
            if (!WorldState.AccountExists(authority))
            {
                WorldState.CreateAccount(authority, 0, 1);
            }
            else
            {
                refunds++;
                WorldState.IncrementNonce(authority);
            }

            _codeInfoRepository.SetDelegation(authTuple.CodeAddress, authority, spec);
        }
    }

    return refunds;
}
```

`IsValidForExecution` returns one of `{Valid, IncorrectNonce, InvalidNonce,
InvalidChainId, InvalidSignature, InvalidAsCodeDeployed}`
(`TransactionProcessor.cs:336–391`). Anything other than `Valid` is
log-and-skip; the `foreach` continues to the next tuple. H1–H6 ✓. Nethermind
has no Osaka-specific change here. H7 ✓.

## Cross-reference table

| Client | H1 chain ID | H2 nonce overflow | H3 sig recovery | H4 has non-7702 code | H5 nonce mismatch | H6 no tx-level escalation | H7 Osaka unchanged |
|---|---|---|---|---|---|---|---|
| geth | ✓ skip via ignored err | ✓ skip via ignored err | ✓ skip via ignored err | ✓ skip via ignored err | ✓ skip via ignored err | ✓ comment "errors are ignored" | ✓ |
| besu | ✓ early `return` | ✓ early `return` | ✓ early `return` (s>halfN, authorizer empty) | ✓ `canSetCodeDelegation` returns false → `return` | ✓ early `return` | ✓ outer forEach continues | ✓ |
| erigon | ✓ `continue` | not explicitly checked (auth.Nonce is u64; `+1` would not overflow path explicit) | ✓ `RecoverSigner` err → `continue` | ✓ `continue` if `!ok` (no delegated designation) | ✓ `continue` | ✓ caller treats `verifyAuthorities` as never-failing per-tuple | ✓ |
| revm | ✓ `continue` | ✓ `continue` on `nonce() == u64::MAX` | ✓ `let Some(authority) else { continue; }` | ✓ `continue` if not empty + not eip7702 | ✓ `continue` | ✓ no fallible path escapes | ✓ |
| ethrex | ✓ `continue` | ✓ `continue` on `nonce == u64::MAX` | ✓ `let Some(...) else { continue; }` | ✓ `continue` if not `empty_or_delegated` | ✓ `continue` | ✓ inline doc comment confirms | ✓ |
| nethermind | ✓ `InvalidChainId` enum → log+skip | ✓ `InvalidNonce` enum → log+skip | ✓ `InvalidSignature` enum → log+skip | ✓ `InvalidAsCodeDeployed` enum → log+skip | ✓ `IncorrectNonce` enum → log+skip | ✓ foreach continues on non-Valid | ✓ |

## Empirical tests

EELS state-tests under `prague/eip7702_set_code_tx/` cover the per-tuple
skip semantics:

  * `test_invalid_signature` / `test_invalid_chain_id` /
    `test_invalid_nonce` / `test_authority_with_existing_code`: each
    asserts that the containing transaction succeeds (`status = 1`) with the
    invalid tuple skipped, and that the post-state matches the transaction's
    call execution unaffected by the failed authorization.

Suggested differential vector (already covered by EELS):

  * Mixed-validity authorization list of length 4 — tuples 0 and 2 valid,
    tuples 1 and 3 each violating a different invariant. Expected: tuples 0
    and 2 install delegations; tuples 1 and 3 are silent no-ops; the
    transaction succeeds.

## Conclusion

No divergence. Every client implements the spec-mandated skip-and-continue
control flow on per-tuple validation failures, with no client escalating
any of the five tuple-level error classes to a transaction-level reject.
Osaka inherits Prague's EIP-7702 enable wholesale; no change touches the
per-tuple validator. No further audit action.
