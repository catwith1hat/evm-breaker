---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82, 100, 101, 109, 110, 111]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 113: EIP-7702 multi-auth-same-authority "last-valid-wins" semantics

## Summary

EIP-7702 spec: an authorization list can contain multiple
auth tuples for the same authority. Each must specify the
next nonce in sequence (`N+1, N+2, …`). The code field of
the authority is overwritten by the LAST valid auth's
target. Failed auths between valid ones must NOT roll back
prior successful set-code operations.

A client that processes the auth list out of order, fails
to re-read authority state per iteration, or rolls back on
intermediate failure would produce a different code state
for the authority → state-root divergence at reachability A.

**Hypothesis disconfirmed.** All six clients implement the
multi-auth-same-authority semantics correctly via the same
structural pattern:

1. **Forward iteration** — each client iterates the auth
   list in declared order via a single `for` loop.
2. **Fresh per-iteration state read** — each iteration
   reloads the authority account from the world state, so
   prior iterations' nonce bumps and code writes are
   observed.
3. **No rollback on intermediate failure** — auth-validation
   failures use `continue` (or, in geth's case, an explicit
   `// Note errors are ignored, we simply skip invalid
   authorizations here.` comment swallowing the error from
   `applyAuthorization`); prior successful auths' state
   changes persist.
4. **Re-delegation allowed** — an authority already carrying
   a 7702 designator can be re-delegated by a subsequent
   auth (the "destination has code" check accepts
   already-delegated as a valid pre-state).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: all six
implementations are unchanged. Osaka introduces no change to
EIP-7702 auth-list processing semantics.

This is a **uniform-strict** axis. Status
`source-code-reviewed`, impact `none`. No reachable
divergence on this surface.

The audit completes the EIP-7702 auth-processing semantics
suite: chain_id == 0 universal (item #100), self-delegation
nonce ordering (item #101), empty auth list / CREATE-type-4
rejection (item #109), low-s rule (item #110), y_parity ∈
{0, 1} (item #111), and now multi-auth-same-authority
last-valid-wins (this item).

## Question

For EIP-7702 multi-auth-same-authority handling at the
Fusaka EL fork target, do all six clients agree on:

1. **Forward iteration** of the auth list?
2. **Fresh per-iteration read** of authority state (so
   nonce bumps and code writes from earlier iterations are
   visible)?
3. **No rollback on intermediate failure** (a failing auth
   between valid ones must not undo prior successful
   set-code)?
4. **Re-delegation allowed** when an authority already has
   a 7702 designator?

## Hypotheses

- **H1.** All six clients iterate auth list in order
  (forward).
- **H2.** All six re-read authority state freshly per
  iteration (so iter `i` sees iter `i-1`'s nonce bump).
- **H3.** Failed intermediate auth does NOT roll back prior
  valid auths.
- **H4.** Re-delegation: an authority already carrying a
  7702 designator can be re-delegated by a subsequent auth
  (not blocked by "destination has code" check).

## Findings

H1, H2, H3, H4 satisfied across all six clients via uniform
"forward loop with fresh per-iter load" patterns.

### geth

`vendor/go-ethereum/core/state_transition.go:527-531`:

```go
// Apply EIP-7702 authorizations.
if msg.SetCodeAuthorizations != nil {
    for _, auth := range msg.SetCodeAuthorizations {
        // Note errors are ignored, we simply skip invalid authorizations here.
        st.applyAuthorization(&auth)
    }
}
```

Forward iteration. The explicit comment at line 528
documents the no-rollback semantics: errors from
`applyAuthorization` are silently ignored, so prior
successful auths' state mutations persist regardless of
later failures. ✓ H1, H3.

`applyAuthorization` at `state_transition.go:644-668`:

```go
// applyAuthorization applies an EIP-7702 code delegation to the state.
func (st *stateTransition) applyAuthorization(auth *types.SetCodeAuthorization) error {
    authority, err := st.validateAuthorization(auth)
    if err != nil {
        return err
    }

    // If the account already exists in state, refund the new account cost
    // charged in the intrinsic calculation.
    if st.state.Exist(authority) {
        st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)
    }

    // Update nonce and account code.
    st.state.SetNonce(authority, auth.Nonce+1, tracing.NonceChangeAuthorization)
    if auth.Address == (common.Address{}) {
        // Delegation to zero address means clear.
        st.state.SetCode(authority, nil, tracing.CodeChangeAuthorizationClear)
        return nil
    }

    // Otherwise install delegation to auth.Address.
    st.state.SetCode(authority, types.AddressToDelegation(auth.Address), tracing.CodeChangeAuthorization)

    return nil
}
```

Each call to `applyAuthorization` invokes
`validateAuthorization`, which reads `state.GetCode(authority)`
and `state.GetNonce(authority)` fresh — picking up any
prior iteration's `SetCode` / `SetNonce` mutations. ✓ H2.

`validateAuthorization` at `state_transition.go:633-636`:

```go
code := st.state.GetCode(authority)
if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
    return authority, ErrAuthorizationDestinationHasCode
}
```

Re-delegation: `ParseDelegation(code)` succeeds for any
existing 7702 designator (returning `ok = true`); the
condition `len(code) != 0 && !ok` is false → no
rejection. ✓ H4.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/CodeDelegationProcessor.java:71-85`:

```java
public CodeDelegationResult process(
    final WorldUpdater worldUpdater,
    final Transaction transaction,
    final Optional<AccessLocationTracker> eip7928AccessList) {
    final CodeDelegationResult result = new CodeDelegationResult();

    transaction
        .getCodeDelegationList()
        .get()
        .forEach(
            codeDelegation ->
                processCodeDelegation(worldUpdater, codeDelegation, result, eip7928AccessList));

    return result;
}
```

`forEach` iterates the list in order (Java's
`List.forEach` is documented to iterate in encounter
order). ✓ H1.

`processCodeDelegation` at `:87-180`:

```java
private void processCodeDelegation(
    final WorldUpdater worldUpdater,
    final CodeDelegation codeDelegation,
    final CodeDelegationResult result,
    final Optional<AccessLocationTracker> eip7928AccessList) {
    LOG.trace("Processing code delegation: {}", codeDelegation);

    if (maybeChainId.isPresent()
        && !codeDelegation.chainId().equals(BigInteger.ZERO)
        && !maybeChainId.get().equals(codeDelegation.chainId())) {
        // ... return; (skip on chain-id mismatch)
    }

    if (codeDelegation.nonce() == MAX_NONCE) { return; }
    if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) { return; }

    final Optional<Address> authorizer = codeDelegation.authorizer();
    if (authorizer.isEmpty()) { return; }

    final Optional<Account> maybeExistingAccount =
        Optional.ofNullable(worldUpdater.get(authorizer.get()));
    // ... per-iteration fresh world-updater read at line 127
    // ...

    if (codeDelegation.nonce() != maybeExistingAccount.get().getNonce()) {
        // ... return; (skip on nonce mismatch)
    }
    // ... apply set-code via codeDelegationService.processCodeDelegation
}
```

The per-iteration `worldUpdater.get(authorizer.get())` at
line 127 returns the most recent state of the authority
account, including any prior iteration's nonce bump and
code write. ✓ H2.

Failure paths use `return` (exits this iteration's lambda
invocation; the outer `forEach` continues). No transaction
rollback. ✓ H3.

`canSetCodeDelegation` (line 141) at the
`codeDelegationService` allows re-delegation: an account
already carrying a 7702 designator passes the check (per
item #82's audit). ✓ H4.

### erigon

`erigon/execution/protocol/txn_executor.go:737-816`:

```go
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
    // ...

    // 4. authority code should be empty or already delegated
    codeHash, err := st.state.GetCodeHash(authority)
    // ...
    if !codeHash.IsEmpty() {
        // check for delegation
        _, ok, err := st.state.GetDelegatedDesignation(authority)
        // ...
        if !ok {
            log.Debug("authority code is not empty or not delegated, skipping", "auth index", i)
            continue
        }
        // noop: has delegated designation
    }

    // 5. nonce check
    authorityNonce, err := st.state.GetNonce(authority)
    // ...
    if authorityNonce != auth.Nonce {
        log.Trace("invalid nonce, skipping", "auth index", i)
        continue
    }
    // ...

    // 7. set authority code
    if auth.Address == (common.Address{}) {
        if err := st.state.SetCode(authority, nil); err != nil { /* ... */ }
    } else {
        if err := st.state.SetCode(authority, types.AddressToDelegation(accounts.InternAddress(auth.Address))); err != nil { /* ... */ }
    }

    // 8. increase the nonce of authority
    if err := st.state.SetNonce(authority, authorityNonce+1); err != nil { /* ... */ }
}
```

Forward iteration via `for i, auth := range auths`. ✓ H1.

Per-iteration fresh reads:
- `st.state.GetCodeHash(authority)` at line 762 (re-read
  per iteration).
- `st.state.GetNonce(authority)` at line 780 (re-read per
  iteration).

These reads through `IntraBlockState` see the prior
iteration's `SetCode` / `SetNonce` mutations. ✓ H2.

Failure paths (`continue` at lines 743, 750, 774, 786) don't
roll back; prior `SetCode` / `SetNonce` calls persist. ✓ H3.

Re-delegation: line 766-777 explicitly handles "authority
has code" by checking `GetDelegatedDesignation(authority)`;
if the existing code IS a delegation, the iteration
proceeds (the `// noop: has delegated designation` comment
documents this). ✓ H4.

### revm

`revm/crates/handler/src/pre_execution.rs:240-300`:

```rust
pub fn apply_auth_list<
    JOURNAL: JournalTr,
    ERROR: From<InvalidTransaction> + From<<JOURNAL::Database as Database>::Error>,
>(
    chain_id: u64,
    refund_per_auth: u64,
    auth_list: impl Iterator<Item = impl AuthorizationTr>,
    journal: &mut JOURNAL,
) -> Result<u64, ERROR> {
    let mut refunded_accounts = 0;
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

        // recover authority and authorized addresses.
        let Some(authority) = authorization.authority() else {
            continue;
        };

        // warm authority account and check nonce.
        let mut authority_acc = journal.load_account_with_code_mut(authority)?;
        let authority_acc_info = &authority_acc.account().info;

        // 5. Verify the code of `authority` is either empty or already delegated.
        if let Some(bytecode) = &authority_acc_info.code {
            // if it is not empty and it is not eip7702
            if !bytecode.is_empty() && !bytecode.is_eip7702() {
                continue;
            }
        }

        // 6. Verify the nonce of `authority` is equal to `nonce`. ...
        if authorization.nonce() != authority_acc_info.nonce {
            continue;
        }
        // ...

        // 8. Set the code of `authority` to be `0xef0100 || address`. This is a delegation designation.
        // 9. Increase the nonce of `authority` by one.
        authority_acc.delegate(authorization.address());
    }
    // ...
}
```

Forward iteration via `for authorization in auth_list`. ✓ H1.

Per-iteration `journal.load_account_with_code_mut(authority)`
at line 270 returns the journal's current view, including
any prior iteration's `delegate()` call's nonce bump and
code write. ✓ H2.

Failure paths use `continue` (lines 254, 259, 265, 277,
283); no rollback. ✓ H3.

Re-delegation: line 274-278 — `if !bytecode.is_empty() &&
!bytecode.is_eip7702() { continue; }`. A 7702 designator
passes this check (`is_eip7702()` returns true), so the
iteration proceeds. ✓ H4.

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/vm/levm/src/utils.rs:287-387`:

```rust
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

    // 4. Add authority to accessed_addresses (as defined in EIP-2929).
    let authority_account = self.db.get_account(authority_address)?;
    let authority_exists = authority_account.exists;
    let authority_info = authority_account.info.clone();
    let authority_code = self.db.get_code(authority_info.code_hash)?;
    self.substate.add_accessed_address(authority_address);

    // 5. Verify the code of authority is either empty or already delegated.
    let empty_or_delegated = authority_code.bytecode.is_empty()
        || code_has_delegation(&authority_code.bytecode)?;
    // ...

    if !empty_or_delegated {
        continue;
    }

    // 6. Verify the nonce of authority is equal to nonce. ...
    if authority_info.nonce != auth_tuple.nonce {
        continue;
    }
    // ...

    // 8. Set the code of authority to be 0xef0100 || address.
    let delegation_bytes = [
        &SET_CODE_DELEGATION_BYTES[..],
        auth_tuple.address.as_bytes(),
    ]
    .concat();

    let code = if auth_tuple.address != Address::zero() {
        delegation_bytes.into()
    } else {
        Bytes::new()
    };
    self.update_account_bytecode(
        authority_address,
        Code::from_bytecode(code, self.crypto),
    )?;

    // 9. Increase the nonce of authority by one.
    self.increment_account_nonce(authority_address)
        .map_err(|_| TxValidationError::NonceIsMax)?;
}
```

Forward iteration. ✓ H1.

Per-iteration `self.db.get_account(authority_address)` at
line 309 returns a fresh read of the authority account.
`self.db.get_code(authority_info.code_hash)` at line 312
also reads fresh, including any prior iteration's
`update_account_bytecode` call. ✓ H2.

Failure paths use `continue` (lines 293, 299, 305, 329,
336); no rollback. ✓ H3.

Re-delegation: line 317-318 — `empty_or_delegated =
authority_code.bytecode.is_empty() ||
code_has_delegation(&authority_code.bytecode)?`. A 7702
designator passes via `code_has_delegation`. ✓ H4.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:303-334`:

```csharp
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

`foreach` iterates the auth list in declared order
(C# foreach over an array preserves order). ✓ H1.

Per-iteration `IsValidForExecution(authTuple, ...)` reads
the authority's nonce via `WorldState.GetNonce(authority)`
inside the validator chain — fresh per iteration, picking
up prior iterations' `IncrementNonce` and `SetDelegation`
calls. ✓ H2.

Failure paths: `IsValidForExecution` returns a non-Valid
result; the else-branch is skipped, but the outer foreach
continues. No transaction-level rollback. ✓ H3.

Re-delegation: `IsValidForExecution`'s code-already-set
check (per item #82's audit) accepts already-delegated as
a valid pre-state (`_codeInfoRepository.TryGetDelegation`
returns true → don't reject). ✓ H4.

## Cross-reference table

| Hypothesis                                              | revm/reth                                              | geth                                                                          | erigon                                                                  | besu                                                                                              | nethermind                                                                                                       | ethrex                                                                                                |
|---------------------------------------------------------|---------------------------------------------------------|--------------------------------------------------------------------------------|-------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------|
| H1: forward iteration                                   | ✓ `for authorization in auth_list` at `pre_execution.rs:250` | ✓ `for _, auth := range msg.SetCodeAuthorizations` at `:528`                    | ✓ `for i, auth := range auths` at `txn_executor.go:737`                  | ✓ Java `forEach` (encounter order) at `CodeDelegationProcessor.java:80-82`                          | ✓ `foreach (authTuple in tx.AuthorizationList)` at `TransactionProcessor.cs:308`                                  | ✓ `for auth_tuple in self.tx.authorization_list()...` at `utils.rs:287`                                |
| H2: fresh per-iter authority state read                 | ✓ `journal.load_account_with_code_mut(authority)` at `:270` | ✓ `state.GetCode(authority)`, `state.GetNonce(authority)` at `:633, 638` per call | ✓ `st.state.GetCodeHash(authority)`, `GetNonce(authority)` at `:762, 780` | ✓ `worldUpdater.get(authorizer.get())` at `:127` per iter                                          | ✓ `WorldState.GetNonce(authority)` inside `IsValidForExecution` per iter                                          | ✓ `self.db.get_account(authority_address)` at `:309` per iter                                          |
| H3: no rollback on intermediate failure                 | ✓ `continue` on every failure path                      | ✓ explicit comment "Note errors are ignored" at `:529`                          | ✓ `continue` on every failure path                                       | ✓ `return;` from lambda → `forEach` continues                                                       | ✓ non-Valid result → else-branch skipped, outer foreach continues                                                | ✓ `continue` on every failure path                                                                     |
| H4: re-delegation allowed                               | ✓ `bytecode.is_eip7702()` accepts existing designator   | ✓ `ParseDelegation(code)` returns ok=true for designator                        | ✓ `GetDelegatedDesignation` returns ok=true; `// noop` comment            | ✓ `codeDelegationService.canSetCodeDelegation` accepts already-delegated                          | ✓ `_codeInfoRepository.TryGetDelegation` returns true → no reject                                                | ✓ `code_has_delegation(&authority_code.bytecode)` accepts existing designator                          |

### Concrete sequence (per item #101 T2.1)

Three sequential auths from same authority A. Pre-tx:
A.nonce = N. After tx-level bump: A.nonce = N+1.

| Step          | Pre-state                                | Action                                                         | Post-state                                |
|---------------|-------------------------------------------|----------------------------------------------------------------|--------------------------------------------|
| Tx nonce bump | A.nonce = N                               | (caller bumped before auth list)                                | A.nonce = N+1                              |
| Auth 1        | A.nonce = N+1, A.code = empty             | `(_, T1, N+1)` — match → SetCode(A, designator(T1)), nonce++  | A.nonce = N+2, A.code = designator(T1)     |
| Auth 2        | A.nonce = N+2, A.code = designator(T1)    | `(_, T2, N+2)` — match + re-delegation OK → SetCode(A, designator(T2)), nonce++ | A.nonce = N+3, A.code = designator(T2)     |
| Auth 3        | A.nonce = N+3, A.code = designator(T2)    | `(_, T3, N+3)` — match + re-delegation OK → SetCode(A, designator(T3)), nonce++ | A.nonce = N+4, A.code = designator(T3)     |

Final state: A.code = designator(T3), A.nonce = N+4. All
six clients produce this exact final state via the
combination of forward iteration + fresh per-iter state
read + re-delegation acceptance.

### "Skip middle" sequence

Auth list `[(_, T1, N+1), (_, T2, WRONG), (_, T3, N+2)]`
(after tx-level bump A.nonce = N+1):

| Step    | Pre-state                                 | Action                                                                             | Post-state                                |
|---------|--------------------------------------------|------------------------------------------------------------------------------------|--------------------------------------------|
| Auth 1  | A.nonce = N+1                              | `(_, T1, N+1)` — match → SetCode + nonce bump                                       | A.nonce = N+2, A.code = designator(T1)     |
| Auth 2  | A.nonce = N+2, A.code = designator(T1)     | `(_, T2, WRONG)` — nonce mismatch → `continue`; A.code, A.nonce unchanged           | A.nonce = N+2, A.code = designator(T1)     |
| Auth 3  | A.nonce = N+2, A.code = designator(T1)     | `(_, T3, N+2)` — match (re-read sees N+2) + re-delegation OK → SetCode + nonce bump | A.nonce = N+3, A.code = designator(T3)     |

Final: A.code = designator(T3), A.nonce = N+3. The skipped
auth doesn't roll back the prior auth's set-code; the
re-read in iteration 3 sees the post-iteration-1 nonce.

## Empirical tests

### T1 — Mainline

- **T1.1 (priority — three sequential self-auths to same
  authority).** As the concrete sequence above. All six
  produce identical final state.
- **T1.2 (skip middle).** As the "Skip middle" sequence
  above. All six agree.
- **T1.3 (auth list reverse-ordered).** Auth list `[(_, T,
  N+3), (_, T, N+2), (_, T, N+1)]`. Only the first one
  matches the post-bump nonce N+1? No wait — post tx-bump
  authority is N+1. Auth 1 has nonce N+3 (mismatch) →
  skip. Auth 2 nonce N+2 → skip. Auth 3 nonce N+1 → match,
  apply. Final code = designator(T), nonce = N+2. Tests
  that only forward-aligned nonces succeed.

### T2 — Adversarial

- **T2.1 (priority — large auth list with same-authority
  duplicates).** 100 auths all from same authority, with
  nonces N+1, N+2, …, N+100. All apply; final code =
  designator(T_100), nonce = N+101. Stress probe; all six
  should agree.
- **T2.2 (priority — re-delegation cycle).** Auth list:
  `[(_, T1, N+1), (_, 0x0, N+2), (_, T2, N+3)]`. Auth 2
  clears delegation (sets code to empty); auth 3
  re-delegates. Tests that "code = empty" pre-state is
  accepted in iter 3 (which it always is per H4's
  empty-or-delegated check).
- **T2.3 (chain_id mismatch in middle auth).** Auth list:
  `[(_, T1, N+1), (chain_id=999, T2, N+2), (_, T3, N+2)]`.
  Auth 1 succeeds (nonce → N+2, code = T1). Auth 2 fails
  on chain_id check → skip; A.nonce stays N+2. Auth 3
  succeeds (nonce N+2 matches), code = T3. Per item #100
  cross-cut.

### N1 — Negative controls

- **N1.1 (single auth list).** Trivial baseline.
- **N1.2 (no duplicates — different authorities each
  auth).** Each authority's state independent. Per-iter
  fresh read still operates, but no cascading nonce bumps.
- **N1.3 (auth list with all failures).** All auths
  invalid (chain_id, nonce, signature). All `continue`;
  no state change to any authority.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement
EIP-7702 multi-auth-same-authority "last-valid-wins"
semantics correctly via the same structural pattern:

- **Forward iteration** — single `for` loop over the auth
  list in declared order.
- **Fresh per-iteration state read** — each iteration
  reloads the authority's nonce and code from the world
  state, so prior iterations' mutations are observed.
- **No rollback on intermediate failure** — failure paths
  use `continue` (or geth's swallowed-error pattern with
  the explicit comment); prior successful auths' state
  changes persist.
- **Re-delegation allowed** — the "destination has code"
  check in each client accepts already-delegated
  authorities via a delegation-aware predicate
  (`is_eip7702()`, `ParseDelegation(code)`,
  `GetDelegatedDesignation`, `canSetCodeDelegation`,
  `TryGetDelegation`, `code_has_delegation`).

The natural decomposition (per-iter fresh load + per-iter
mutate via the underlying world-state abstraction) makes
the bug class structurally hard to introduce — none of the
six clients caches authority state across iterations or
rolls back on failure.

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to EIP-7702 auth-list processing.

This audit completes the EIP-7702 auth-processing semantics
suite:

- chain_id == 0 universal (item #100).
- Self-delegation nonce ordering (item #101).
- Empty auth list / CREATE-type-4 rejection (item #109).
- Low-s rule (item #110).
- y_parity ∈ {0, 1} (item #111).
- Multi-auth-same-authority last-valid-wins (this item).

No code changes warranted. No reachable divergence on this
surface.

Recommendations for follow-up (out of scope):

1. **EIP-7702 spec clarity**: the spec implies forward
   iteration and last-valid-wins but doesn't state the
   no-rollback-on-intermediate-failure rule explicitly.
   An explicit pseudocode example with an intentional
   skip-middle case would help future implementers.
2. **EF state-test coverage**: explicit
   multi-auth-same-authority vectors with the
   skip-middle pattern (T1.2) and the cascade pattern
   (T1.1) would lock in the semantics across future
   client refactors.

### Adjacent untouched Prague-active consensus paths

1. **Receipt cumulativeGasUsed across types** — direct
   receipts root impact.
2. **Block size limits at Prague** — total RLP-encoded
   block size cap.
3. **Withdrawal request encoding boundary** — already
   covered by item #107 (uniform forward; no length
   validation).
4. **System-call gas accounting** — does the 30M gas
   budget have any per-client variation?
5. **EIP-7702 + MULTICALL / CREATE2 cross-cuts** — already
   covered by items #82, #102.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_multi_auth_cascade.go`. The probe builds an
in-memory `state.StateDB` and inlines the verbatim
`validateAuthorization` + `applyAuthorization` logic from
`state_transition.go:614-668` against geth's live state
primitives (`SetNonce`, `SetCode`, `GetNonce`, `GetCode`,
`AddAddressToAccessList`, `types.ParseDelegation`,
`types.AddressToDelegation`, `types.SetCodeAuthorization.Authority`,
`types.SignSetCode`):

```
$ cd vendor/go-ethereum && go run \
    ../../items/113/probe/check_multi_auth_cascade.go

[T1.1] cascade: 3 auths from same authority, sequential nonces 0,1,2
  All 3 apply; final code = designator(T3); final nonce = 3.

[T1.2] skip-middle: 2nd auth has wrong nonce → errNonceMismatch
  auth[0] applies; auth[1] skipped; auth[2] applies (re-read sees nonce=1).
  Final code = designator(T3); final nonce = 2.
  → middle skip did NOT roll back auth[0]'s code write.

[T1.3] re-delegation cycle: clear-to-0x0 in middle, then re-delegate
  auth[0] → designator(T1)
  auth[1] → empty (clear)
  auth[2] → designator(T2)
  Intermediate empty state observed in standalone snapshot.

[T2.1] authority has non-7702 code (regular contract) → all rejected
  errDestinationHasCode; code unchanged; nonce unchanged.

[T2.2] wrong chain_id in middle → middle skipped (errChainIDMismatch);
  auth[0] and auth[2] apply normally.

[T2.3] reverse-ordered nonces [2, 1, 0] — only auth[2] (nonce=0) matches
  auth[0,1] errNonceMismatch; auth[2] applies.
  Final code = designator(T3); final nonce = 1.

[T2.4] cascade: chain_id == 0 (universal) interleaved with explicit
  All 3 apply; cross-cuts item #100's universal-chain-id rule.

[stress] 50 sequential auths from same authority
  Final code = designator(T_49); final nonce = 50.

Done. Checks: 36  Failures: 0
```

The probe witnesses all four hypotheses end-to-end against
geth's live state machine:

  * **H1 (forward iteration)**: the loop in the probe
    iterates declared order; each auth's apply observes
    its predecessor's effects (T1.1 cascade succeeds only
    if iteration is forward).
  * **H2 (fresh per-iter read)**: T1.2's auth[2] applies
    with `auth.Nonce=1` and succeeds — proving the
    `GetNonce(authority)` call inside
    `validateAuthorization` re-reads after auth[0]'s
    `SetNonce(1)`. Same logic for T2.2's auth[2] applying
    after middle skipped.
  * **H3 (no rollback)**: T1.2/T2.2 final state is
    designator(T3), not designator(T1) — auth[0]'s
    SetCode persisted across the failed middle iteration,
    then was overwritten by auth[2]. T2.3 verifies the
    forward-only nonce alignment isn't subverted by
    rollback.
  * **H4 (re-delegation allowed)**: T1.1's auth[1] applies
    with auth[0] having already set a designator —
    confirming `ParseDelegation(code)` returns ok=true on
    an existing 7702 designator and the
    `len(code) != 0 && !ok` clause stays false. T1.3's
    re-delegation after explicit clear works because the
    empty side of "empty-or-delegated" also passes.

The 50-element stress test confirms the cascade scales
without state-cache anomalies. The T2.1 negative control
verifies non-delegation code blocks all auths — the gate
fires correctly when authority pre-state has, e.g.,
`60 00 60 00 fd` regular bytecode.

The probe drives geth's actual `state.StateDB`,
`tracing.NonceChangeAuthorization`,
`tracing.CodeChangeAuthorization`,
`tracing.CodeChangeAuthorizationClear` symbols — drift in
any of them at vendor bumps would break the probe.
Status promoted to `final`. The hypothesis-disconfirmed
conclusion (uniform-strict across all six clients) holds
with empirical anchoring on the geth side; the other five
clients are source-code-reviewed via the cross-reference
table.
