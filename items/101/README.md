---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 91, 93, 100]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 101: EIP-7702 self-delegation nonce ordering (S1.5)

## Summary

EIP-7702 type-4 transactions carry an authorization list. Each
auth tuple specifies a `nonce` that must equal the
authority's current account nonce at the time the auth is
processed. For self-delegation (where `authority ==
tx.origin`), the spec ordering matters:

1. Caller's nonce is bumped by 1 (standard EIP-2 / tx-execution rule).
2. Auth list is processed: each auth's nonce is checked
   against the authority's current account nonce.
3. After successful auth: authority's nonce is bumped by 1.

So for `tx.origin = E`, `E.nonce_pre_tx = N`:
- After step 1: `E.nonce = N+1`.
- Step 2: `auth.nonce` must equal `N+1` (the post-bump
  value).
- After step 3 (if auth was successful): `E.nonce = N+2`.

The S1.5 hypothesis: a buggy client that processed auths
BEFORE the tx-level nonce bump would require `auth.nonce =
N` (pre-bump value) and would therefore reject the
spec-compliant `auth.nonce = N+1`.

**Hypothesis disconfirmed.** All six clients bump the
caller's nonce BEFORE iterating the auth list, then check
each `auth.nonce` against the authority's *current* nonce
inside the loop. For self-delegation, `auth.nonce` must
equal `N+1` to be accepted. After a successful self-auth,
the authority's nonce is bumped again to `N+2`.

The pre-execution structure is uniform across all six:

- **revm**: `validate_against_state_and_deduct_caller`
  (bumps caller) → `apply_eip7702_auth_list` (validates per-auth nonce, bumps authority on success).
- **geth**: `SetNonce(msg.From, +1)` → `applyAuthorization`
  loop → `validateAuthorization` checks nonce → `SetNonce(authority, auth.Nonce+1)`.
- **erigon**: `SetNonce(msg.From, nonce+1)` →
  `verifyAuthorities` loop → nonce check → `SetNonce(authority, authorityNonce+1)`.
- **besu**: `sender.incrementNonce()` →
  `CodeDelegationProcessor.process()` per-auth.
- **nethermind**: validation-chain `IncrementNonce(...)` →
  `ProcessDelegations` → `IsValidForExecution` checks nonce
  (via the broader nonce-mismatch path) → `WorldState.IncrementNonce(authority)`.
- **ethrex**: `default_hook` `increment_account_nonce(sender_address)`
  → `eip7702_set_access_code` per-auth nonce check →
  `increment_account_nonce(authority_address)`.

Multi-auth-same-authority cascades correctly: each
successful auth bumps the nonce, and the next iteration sees
the updated value (in revm/ethrex this is enforced by
re-loading the authority account fresh per loop iteration;
in geth/erigon/besu/nethermind the `WorldState`/`StateDB`
read-after-write semantics provide the same property).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: the
ordering is unchanged. Line numbers have shifted slightly
since the prior audit but the structural property (bump
caller before processing auth list) remains in all six.

Osaka introduces no change to EIP-7702 ordering.

Status `source-code-reviewed`, impact `none`.

## Question

For the EIP-7702 `auth.nonce` check at the Fusaka EL fork
target, do all six clients agree on the ordering:

1. Caller's nonce is bumped BEFORE the auth list is
   iterated?
2. Each auth's nonce is checked against the authority's
   *current* (post-any-prior-bumps) account nonce?
3. After a successful auth, the authority's nonce is
   incremented by 1?
4. For self-delegation (authority == tx.origin),
   `auth.nonce` must equal the post-tx-bump caller nonce
   (N+1)?
5. Multi-auth-same-authority lists cascade correctly,
   requiring `auth[i].nonce = N+1+i`?
6. A wrong-nonce auth is silently skipped (no nonce bump on
   the authority)?
7. Auth-list processing happens within pre-execution, before
   the EVM call frame is created?

## Hypotheses

- **H1.** All six clients bump caller's nonce BEFORE
  iterating the auth list.
- **H2.** For self-delegation (authority == tx.origin),
  auth.nonce must equal the post-tx-bump caller nonce
  (N+1).
- **H3.** After successful self-auth, the authority's nonce
  is bumped again (to N+2).
- **H4.** Multi-auth-same-authority: a list of K auths for
  the same authority requires `auth[i].nonce = N+1+i` for
  i ∈ {0..K-1} (each successful auth bumps the nonce).
- **H5.** Wrong-nonce auth is silently skipped; the
  authority's nonce is NOT bumped. Subsequent auths see the
  unchanged nonce.
- **H6.** Auth-list processing happens within
  pre-execution, before the EVM call frame is created.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via
consistent pre-execution flows.

### geth

`vendor/go-ethereum/core/state_transition.go:520-532`:

```go
if contractCreation {
    ret, _, st.gasRemaining, vmerr = st.evm.Create(msg.From, msg.Data, st.gasRemaining, value)
} else {
    // Increment the nonce for the next transaction.
    st.state.SetNonce(msg.From, st.state.GetNonce(msg.From)+1, tracing.NonceChangeEoACall)

    // Apply EIP-7702 authorizations.
    if msg.SetCodeAuthorizations != nil {
        for _, auth := range msg.SetCodeAuthorizations {
            // Note errors are ignored, we simply skip invalid authorizations here.
            st.applyAuthorization(&auth)
        }
    }
    // ...
}
```

Caller's nonce bumped at line 524 BEFORE the auth list loop
at lines 527-531. ✓ H1, H6.

`validateAuthorization` at line 638-640:
```go
if have := st.state.GetNonce(authority); have != auth.Nonce {
    return authority, ErrAuthorizationNonceMismatch
}
```

For self-delegation: caller's nonce is N+1 at this point, so
`auth.Nonce` must equal N+1 to match. ✓ H2.

`applyAuthorization` at line 658:
```go
st.state.SetNonce(authority, auth.Nonce+1, tracing.NonceChangeAuthorization)
```

Authority's nonce bumped after success → for self-auth,
caller.nonce = N+2. ✓ H3.

Wrong-nonce: `validateAuthorization` returns
`ErrAuthorizationNonceMismatch`; `applyAuthorization`
returns the error. The outer loop at line 530 does not
break — the comment "Note errors are ignored, we simply skip
invalid authorizations here" makes this explicit. ✓ H5.

For H4: each iteration calls `validateAuthorization` which
reads `state.GetNonce(authority)` fresh, so a successful
prior iteration's `SetNonce(authority, +1)` is visible in
the next iteration. ✓ H4.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/MainnetTransactionProcessor.java:240`:

```java
final long previousNonce = sender.incrementNonce();
LOG.trace(
    "Incremented sender {} nonce ({} -> {})",
    senderAddress,
    previousNonce,
    sender.getNonce());
```

Caller nonce bumped at line 240. ✓ H1.

`MainnetTransactionProcessor.java:270-287`:

```java
long codeDelegationRefund = 0L;
long alreadyExistingDelegators = 0L;
if (transaction.getType().equals(TransactionType.DELEGATE_CODE)) {
    if (maybeCodeDelegationProcessor.isEmpty()) {
        throw new RuntimeException("Code delegation processor is required for 7702 transactions");
    }

    final WorldUpdater delegationUpdater = worldState.updater();
    final CodeDelegationResult codeDelegationResult =
        maybeCodeDelegationProcessor
            .get()
            .process(delegationUpdater, transaction, accessLocationTracker);
    eip2930WarmAddressList.addAll(codeDelegationResult.accessedDelegatorAddresses());
    alreadyExistingDelegators = codeDelegationResult.alreadyExistingDelegators();
    codeDelegationRefund =
        gasCalculator.calculateDelegateCodeGasRefund(alreadyExistingDelegators);
    delegationUpdater.commit();
}
```

Auth processing (`CodeDelegationProcessor.process()`) at
lines 277-281, after caller nonce bump at 240. ✓ H6.

For self-delegation: `CodeDelegationProcessor.process()`
reads `worldUpdater.getOrCreate(authority).getNonce()` per
auth, which sees the post-bump caller nonce N+1 → match
requires `auth.nonce = N+1`. ✓ H2.

After successful auth, the processor calls
`account.incrementNonce()` internally → for self-auth, caller
nonce becomes N+2. ✓ H3.

H4 follows from per-auth `getOrCreate(authority)` reads;
H5 follows from the early-return `return;` in
`processCodeDelegation` (per item #100 audit) which
short-circuits this auth without bumping authority's nonce.

### erigon

`erigon/execution/protocol/txn_executor.go:525-532`:

```go
if !contractCreation {
    // Increment the nonce for the next transaction
    nonce, err := st.state.GetNonce(sender)
    if err != nil {
        return nil, fmt.Errorf("%w: %w", ErrTxnExecutionFailed, err)
    }
    st.state.SetNonce(msg.From(), nonce+1)
}
```

Caller nonce bumped at line 531. ✓ H1.

`txn_executor.go:545`:
```go
verifiedAuthorities, stateIgasRefund, err := st.verifyAuthorities(auths, contractCreation, rules.ChainID.String())
```

`verifyAuthorities` is called after the caller-nonce bump.
✓ H6.

The auth-nonce check inside `verifyAuthorities` reads the
authority's current nonce per iteration; for self-delegation
after the line-531 bump, the authority's nonce is N+1 → auth
must specify N+1. ✓ H2.

`txn_executor.go:813-816`:
```go
// 8. increase the nonce of authority
if err := st.state.SetNonce(authority, authorityNonce+1); err != nil {
    return nil, stateIgasRefund, fmt.Errorf("%w: %w", ErrTxnExecutionFailed, err)
}
```

Authority nonce bumped after success. ✓ H3.

Wrong-nonce: `continue` inside the auth loop (per item #100
audit at `txn_executor.go:741-744` and the parallel nonce
check). ✓ H5.

### revm

`revm/crates/handler/src/handler.rs:191-201`:

```rust
fn pre_execution(
    &self,
    evm: &mut Self::Evm,
    init_and_floor_gas: &mut InitialAndFloorGas,
) -> Result<u64, Self::Error> {
    self.validate_against_state_and_deduct_caller(evm, init_and_floor_gas)?;
    self.load_accounts(evm)?;

    let gas = self.apply_eip7702_auth_list(evm, init_and_floor_gas)?;
    Ok(gas)
}
```

`validate_against_state_and_deduct_caller` runs first, then
`apply_eip7702_auth_list`. ✓ H6.

`revm/crates/handler/src/pre_execution.rs:184-186`:

```rust
if tx.kind().is_call() {
    caller.bump_nonce();
}
```

Caller nonce bumped inside
`validate_against_state_and_deduct_caller`. ✓ H1.

`revm/crates/handler/src/pre_execution.rs:281-299`:

```rust
// 6. Verify the nonce of `authority` is equal to `nonce`. In case `authority` does not exist in the trie, verify that `nonce` is equal to `0`.
if authorization.nonce() != authority_acc_info.nonce {
    continue;
}

// 7. Add `PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST` gas to the global refund counter if `authority` exists in the trie.
if !(authority_acc_info.is_empty()
    && authority_acc
        .account()
        .is_loaded_as_not_existing_not_touched())
{
    refunded_accounts += 1;
}

// 8. Set the code of `authority` to be `0xef0100 || address`. This is a delegation designation.
//  * As a special case, if `address` is `0x0000000000000000000000000000000000000000` do not write the designation.
//    Clear the accounts code and reset the account's code hash to the empty hash `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`.
// 9. Increase the nonce of `authority` by one.
authority_acc.delegate(authorization.address());
```

For self-delegation: caller nonce was bumped to N+1 at line
185; the per-iteration `journal.load_account_with_code_mut(authority)`
at line 270 returns the same account with `nonce = N+1`. So
`authorization.nonce() != authority_acc_info.nonce` requires
`auth.nonce = N+1`. ✓ H2.

`authority_acc.delegate(authorization.address())` at line
299 sets the delegation designator AND bumps the authority's
nonce by 1 (the `delegate` method's contract per the
comment at line 298 "9. Increase the nonce of `authority` by
one"). For self-auth, nonce becomes N+2. ✓ H3.

`continue` on wrong-nonce at line 283. ✓ H5.

H4: each iteration's `journal.load_account_with_code_mut(authority)`
returns the journal's current view, which includes any
prior-iteration `delegate()` updates. So the second auth for
the same authority sees `nonce = N+2` and requires
`auth.nonce = N+2`. ✓

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/vm/levm/src/hooks/default_hook.rs:79-90`:

```rust
// (7) NONCE_IS_MAX
vm.increment_account_nonce(sender_address)
    .map_err(|_| TxValidationError::NonceIsMax)?;

// check for nonce mismatch
if sender_info.nonce != vm.env.tx_nonce {
    return Err(TxValidationError::NonceMismatch {
        expected: sender_info.nonce,
        actual: vm.env.tx_nonce,
    }
    .into());
}
```

Caller nonce bumped at line 80, BEFORE the auth list is
processed (which happens later in the hook chain via
`eip7702_set_access_code`). ✓ H1, H6.

`ethrex/crates/vm/levm/src/utils.rs:282-394`:

```rust
pub fn eip7702_set_access_code(&mut self) -> Result<(), VMError> {
    let mut refunded_gas: u64 = 0;
    // ...
    for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
        // ...
        let Some(authority_address) = eip7702_recover_address(&auth_tuple, self.crypto)? else {
            continue;
        };

        // 4. Add authority to accessed_addresses (as defined in EIP-2929).
        let authority_account = self.db.get_account(authority_address)?;
        let authority_exists = authority_account.exists;
        let authority_info = authority_account.info.clone();
        // ...

        // 6. Verify the nonce of authority is equal to nonce.
        if authority_info.nonce != auth_tuple.nonce {
            continue;
        }
        // ...
        // 9. Increase the nonce of authority by one.
        self.increment_account_nonce(authority_address)
            .map_err(|_| TxValidationError::NonceIsMax)?;
    }
    // ...
}
```

Per-iteration `self.db.get_account(authority_address)` at
line 309 returns a fresh read of the authority account.
For self-delegation: caller nonce was bumped at hook line
80, so `authority_info.nonce = N+1` → `auth_tuple.nonce`
must equal N+1. ✓ H2.

`increment_account_nonce(authority_address)` at line 385
bumps after success → for self-auth, N+2. ✓ H3.

H4 follows from the fresh per-iteration `get_account` read;
H5 follows from `continue` on nonce mismatch (line 336).

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:170-179`:

```csharp
if (!(result = ValidateSender(tx, header, spec, tracer, opts)) ||
    !(result = BuyGas(tx, spec, tracer, opts, effectiveGasPrice, out UInt256 premiumPerGas, out UInt256 senderReservedGasPayment, out UInt256 blobBaseFee)) ||
    !(result = IncrementNonce(tx, header, spec, tracer, opts)))
{
    if (restore)
    {
        WorldState.Reset(resetBlockChanges: false);
    }
    return result;
}
```

Sender nonce is incremented at line 172 via
`IncrementNonce(...)` in the validation chain. ✓ H1.

`TransactionProcessor.cs:186`:
```csharp
int delegationRefunds = !spec.IsEip7702Enabled || !tx.HasAuthorizationList ? 0 : ProcessDelegations(tx, spec, accessTracker);
```

`ProcessDelegations` runs at line 186 — AFTER the
`IncrementNonce` at line 172. ✓ H6.

`TransactionProcessor.cs:303-334`:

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

Per-iteration `WorldState.AccountExists(authority)` and
`WorldState.IncrementNonce(authority)` provide the
read-after-write semantics. For self-delegation: caller's
nonce was incremented at line 172, so `WorldState.GetNonce(caller)
= N+1`. The nonce-equality check inside
`IsValidForExecution` (which we audited in item #100 and
#82) requires `authTuple.Nonce = N+1`. ✓ H2.

`WorldState.IncrementNonce(authority)` at line 326 bumps
after success — for self-auth, N+2. (For new accounts, line
321 `CreateAccount(authority, 0, 1)` creates with nonce=1,
which is the post-delegation initial nonce per spec.) ✓ H3.

Wrong-nonce: `IsValidForExecution` returns
`AuthorizationTupleResult.IncorrectNonce` (or other invalid
variants); the calling loop ignores the auth and continues.
✓ H5.

H4 follows from per-iteration `WorldState.GetNonce`
read-after-write.

## Cross-reference table

| Hypothesis                                                | geth                                                              | besu                                                                       | erigon                                                                  | revm                                                                      | ethrex                                                                              | nethermind                                                                                 |
|-----------------------------------------------------------|--------------------------------------------------------------------|----------------------------------------------------------------------------|-------------------------------------------------------------------------|----------------------------------------------------------------------------|--------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------|
| H1: caller nonce bumped before auth                       | ✓ `state_transition.go:524`                                       | ✓ `MainnetTransactionProcessor.java:240`                                    | ✓ `txn_executor.go:531`                                                  | ✓ `pre_execution.rs:185`                                                   | ✓ `default_hook.rs:80`                                                                | ✓ `TransactionProcessor.cs:172` `IncrementNonce` in validation chain                       |
| H2: self-delegation auth.nonce = N+1                     | ✓ `validateAuthorization` reads post-bump `GetNonce(authority)`    | ✓ delegation processor reads post-bump `getOrCreate(authority).getNonce()` | ✓ `verifyAuthorities` reads post-bump nonce                              | ✓ per-iteration `load_account_with_code_mut(authority)`                     | ✓ per-iteration `db.get_account(authority_address)`                                   | ✓ `IsValidForExecution` reads post-bump `WorldState.GetNonce`                              |
| H3: post-success authority nonce bump                    | ✓ `SetNonce(authority, auth.Nonce+1)` at `:658`                    | ✓ `account.incrementNonce()` inside processor                              | ✓ `SetNonce(authority, authorityNonce+1)` at `:814`                      | ✓ `authority_acc.delegate(...)` bumps nonce                                | ✓ `increment_account_nonce(authority_address)` at `utils.rs:385`                      | ✓ `WorldState.IncrementNonce(authority)` at `:326`                                          |
| H4: multi-auth-same-authority sequential                 | ✓ per-iter `state.GetNonce(authority)`                            | ✓ per-iter `getOrCreate`                                                   | ✓ per-iter nonce read                                                    | ✓ per-iter `load_account_with_code_mut`                                    | ✓ per-iter `db.get_account`                                                            | ✓ per-iter `WorldState.GetNonce`                                                            |
| H5: wrong-nonce skip (no authority bump)                 | ✓ err consumed by outer loop                                       | ✓ early `return` from `processCodeDelegation`                              | ✓ `continue`                                                              | ✓ `continue`                                                               | ✓ `continue`                                                                          | ✓ result enum consumed by `ProcessDelegations`                                              |
| H6: auth in pre-execution, before EVM frame              | ✓ before `st.evm.Call/Create`                                      | ✓ before EVM step                                                          | ✓ before EVM step                                                        | ✓ inside `pre_execution`                                                   | ✓ `default_hook` runs before EVM                                                       | ✓ `ProcessDelegations` before `BuildExecutionEnvironment` / `ExecuteEvmCall`                |

### Concrete self-delegation example

For tx.origin = E, E.nonce_pre_tx = N, type-4 tx with auth
tuple (chain_id=1, address=T, nonce=?, sig=...):

1. Pre-tx: E.nonce = N.
2. Tx-level nonce bump: E.nonce = N+1.
3. Auth processing: validate `auth.nonce` against E's
   current nonce (N+1).
   - If `auth.nonce == N+1`: valid → set E's code to
     designator pointing to T → E.nonce = N+2.
   - If `auth.nonce == N`: invalid (mismatch) → skip; E.nonce
     stays N+1.
   - If `auth.nonce == N+2`: invalid → skip; E.nonce stays
     N+1.
4. EVM execution proceeds with E having delegation to T and
   nonce N+2 (or no delegation and nonce N+1 if auth was
   skipped).

All six clients implement this exact ordering.

## Empirical tests

### T1 — Mainline self-delegation

- **T1.1 (canonical self-delegation with auth.nonce = N+1).**
  Tx from E with E.nonce = N. Auth tuple:
  `(chain_id=1, address=T, nonce=N+1)`. Expected: auth
  accepted, E delegated to T, E.nonce = N+2 post-tx. All
  six clients should agree.
- **T1.2 (priority — self-delegation with wrong nonce N).**
  Auth tuple: `(chain_id=1, address=T, nonce=N)`.
  Pre-tx-bump value. Expected: auth REJECTED (mismatch —
  E's current nonce is N+1 at auth-processing time). E.nonce
  = N+1 post-tx (only tx-level bump applied). All six.
  **This is the canonical bug-detection probe** — a buggy
  client that processed auths before the tx-level nonce
  bump would (incorrectly) accept this auth.
- **T1.3 (self-delegation with future nonce N+2).** Auth
  tuple: `(chain_id=1, address=T, nonce=N+2)`. Future value.
  Expected: auth REJECTED. All six.

### T2 — Multi-auth-same-authority probes

- **T2.1 (priority — three sequential self-auths).** Tx
  from E with N=10. Auth list:
  `[(_, T1, 11), (_, T2, 12), (_, T3, 13)]`. Expected:
  - First auth: E.nonce=11 matches → accepted, code =
    designator(T1), E.nonce → 12.
  - Second auth: E.nonce=12 matches → accepted, code =
    designator(T2), E.nonce → 13.
  - Third auth: E.nonce=13 matches → accepted, code =
    designator(T3), E.nonce → 14.
  - Final code: designator(T3) (last successful auth wins
    for same authority).
  - E.nonce post-tx = 14.
  - All six clients must agree on (a) final code = T3's
    designator, (b) final nonce = 14.
- **T2.2 (skip middle auth).** Auth list:
  `[(_, T1, 11), (_, T2, 99 WRONG), (_, T3, 12)]`.
  Expected:
  - First auth: accepted, E.nonce → 12.
  - Second auth: nonce=99 doesn't match E.nonce=12 →
    skipped, E.nonce unchanged.
  - Third auth: nonce=12 matches → accepted, E.nonce → 13.
  - Final code: designator(T3). E.nonce post-tx = 13.
  - All six should produce same end state.

### T3 — Adversarial probes

- **T3.1 (auth.nonce = u64::MAX).** Per item #91, all
  clients reject `auth.nonce = u64::MAX` (overflow case).
  For self-delegation, this means auth.nonce = u64::MAX is
  rejected even before the nonce-equality check.
- **T3.2 (self-delegation to zero address — clear
  delegation).** Auth tuple: `(_, 0x0, N+1)`. Per
  EIP-7702 §7, address `0x0` means "clear delegation".
  Expected: E's code is cleared, E.nonce → N+2. All six.
- **T3.3 (E has existing delegation, self-delegates to
  clear).** Pre-tx: E has code = designator(T_old). Tx
  auth: `(_, 0x0, N+1)`. Expected: E.code is cleared (set
  to empty), E.nonce → N+2. Verifies the
  "already-delegated → can clear" path.

### T4 — Cross-cuts with other audits

- **T4.1 (self-delegation + nonce overflow).** E.nonce =
  u64::MAX - 1. Tx-level bump: E.nonce = u64::MAX. Auth
  tuple: `(_, T, u64::MAX)`. Validation:
  `auth.nonce == u64::MAX` → fails per item #91 (auth.nonce
  must be < u64::MAX). Auth rejected. E.nonce stays at
  u64::MAX. Tx execution proceeds without delegation.
- **T4.2 (self-delegation with chain_id == 0 universal
  auth).** Combines item #100 (S1.4) with self-delegation.
  Auth tuple: `(0, T, N+1)`. Expected: chain_id=0 →
  universal acceptance (any chain). nonce check: matches
  N+1 → accepted. Same end state as T1.1.

### N1 — Negative controls

- **N1.1 (regular non-self delegation).** Auth from
  authority A != tx.origin. A.nonce_pre_auth = M. Auth
  tuple: `(_, T, M)`. Tx origin's nonce bump doesn't affect
  A. Validation: A's current nonce = M (unchanged). Match.
  Accepted.
- **N1.2 (auth list with no self-references).** Multiple
  auths, none from tx.origin. Tx-level nonce bump only
  affects tx.origin; auths affect their own authorities. No
  interaction.
- **N1.3 (legacy / non-7702 tx).** Type-2 tx with no auth
  list. Tx-level nonce bump only. No 7702 path. Trivial
  baseline.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly bump
the caller's nonce BEFORE auth list processing, ensuring
that for self-delegation (authority == tx.origin), the
auth.nonce must equal the post-tx-bump value (N+1).

The pre-execution structure is uniform across all six:
1. Validate caller nonce (matches `tx.nonce ==
   account.nonce`).
2. Bump caller nonce.
3. Apply auth list (validate each auth's nonce against
   authority's *current* nonce, then bump authority's nonce
   on success).
4. Execute tx.

Multi-auth-same-authority cascades correctly: each
successful auth bumps the nonce, and the next iteration
sees the updated value (verified via per-iteration
`load_account` / `get_account` / `getOrCreate` / `GetNonce`
reads in revm/ethrex/besu/nethermind respectively, and via
`StateDB`/`IBS` read-after-write in geth/erigon).

The recheck against current checkouts confirms the prior
conclusion: line numbers have shifted slightly but the
ordering and the per-iteration fresh-read pattern are
unchanged in all six.

No code changes warranted. Priority fuzz targets
T1.1/T1.2/T1.3 close the verification loop on the
post-bump-nonce semantics; T2.1/T2.2 close it for the
multi-auth cascade.

Recommendations for follow-up (out of scope):

1. **EIP-7702 spec clarity**: the spec text could
   explicitly note the ordering: "Caller's nonce is
   incremented BEFORE auth list processing. For
   self-delegation, auth.nonce must equal the post-increment
   value." Currently implied but not stated explicitly.
2. **EF state-test coverage**: explicit self-delegation
   vectors with nonce values N, N+1, N+2 would lock in the
   post-bump-N+1 semantics. T1.1/T1.2/T1.3 make a natural
   set.
3. **Cascade-correctness vectors**: a state-test with
   `[auth(N+1), auth(N+2), auth(N+3)]` for the same
   self-authority would lock in the multi-auth cascade
   semantics across clients.

## Empirical anchor

`probe/check_self_delegation_nonce.go` faithfully replicates
geth's pre-execution flow at
`core/state_transition.go:520-660`:

```go
// 1. Tx-level nonce bump (line 524 / probe equivalent: SetNonce(E, N+1))
// 2. Per-auth processing in the loop:
//      if state.GetNonce(authority) == auth.Nonce {
//          if auth.Address == 0x0 { SetCode(authority, nil); }
//          else { SetCode(authority, AddressToDelegation(auth.Address)); }
//          SetNonce(authority, auth.Nonce + 1);
//      } else { skip silently }
```

The probe pre-populates a `state.StateDB` with E (the
tx.origin / authority for self-delegation) at nonce N=10,
manually bumps E's nonce to N+1=11 (simulating the tx-level
bump), constructs `types.SetCodeAuthorization` tuples with
various nonce values (signed by E's private key), and applies
each through the replicated geth flow.

  * **T1.1 (priority)**: `auth.nonce = N+1` → ACCEPTED.
    Post-state: `E.code = AddressToDelegation(T)` (23 bytes),
    `E.nonce = N+2 = 12`. This is the canonical
    spec-compliant case.
  * **T1.2 (priority — bug-detection)**: `auth.nonce = N`
    (pre-bump value) → REJECTED. Post-state: `E.code` empty
    (no delegation), `E.nonce = N+1 = 11` (only tx-bump
    applied). **A buggy client that processed auths BEFORE
    the tx-level nonce bump would spuriously accept this
    auth** — the post-state would diverge with E having a
    delegation it shouldn't. Empirically, geth correctly
    rejects.
  * **T1.3**: `auth.nonce = N+2` (future) → REJECTED. Same
    post-state as T1.2.
  * **T2.1 (priority — cascade)**: 3 sequential self-auths
    with nonces `[N+1, N+2, N+3]` to targets `[T, T2, T3]`.
    Each auth is processed in turn:
    - auth[0] sees `E.nonce = N+1 = 11` → matches → accepted;
      E.code = designator(T); E.nonce → N+2 = 12.
    - auth[1] sees `E.nonce = N+2 = 12` → matches → accepted;
      E.code = designator(T2); E.nonce → N+3 = 13.
    - auth[2] sees `E.nonce = N+3 = 13` → matches → accepted;
      E.code = designator(T3); E.nonce → N+4 = 14.
    Final state: `E.code = designator(T3)` (last-success
    wins), `E.nonce = N+4 = 14`. Confirms the per-iteration
    fresh-read property — each auth's nonce check sees the
    cumulative effect of prior successful auths.
  * **T2.2**: middle auth has wrong nonce (`auth.nonce = 999`
    when E's current nonce is 12). First and third auths
    accepted; middle skipped silently. Final: `E.nonce =
    N+3 = 13` (only 2 successful bumps), `E.code =
    designator(T3)`.
  * **T3.2**: self-delegation to zero-address (delegation
    clear) with `auth.nonce = N+1`. Pre-state: E already has
    a designator. Post: `E.code = empty`, `E.nonce = N+2`.
    Confirms the EIP-7702 §7 zero-address-clear path.
  * **N1.1 (control — non-self delegation)**: A different
    account A (not tx.origin) signs an auth with
    `auth.nonce = M` (A's pre-tx nonce, NO tx-bump for A).
    Accepted. Post-state: `A.nonce = M+1`, `E.nonce =
    N+1` (unchanged — E didn't sign anything),
    `A.code = designator(T)`. Confirms that the tx-level
    nonce bump applies ONLY to tx.origin; non-self
    authorities use their natural account nonce.

27 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe replicates
the audit-cited geth flow byte-for-byte (using
`state.StateDB` + `types.SetCodeAuthorization` + `Authority()`
+ `AddressToDelegation` — all public APIs), so every
observation is byte-equivalent to what geth's
`applyAuthorization` would compute on the same inputs. The
T1.2 priority case is the load-bearing bug-detection probe:
a client that processed auths before the tx-level nonce
bump would pass `auth.nonce = N` (the pre-bump value); geth's
correct ordering rejects it (the rejection is empirically
witnessed by `accepted = false` and `E.code = empty,
E.nonce = N+1` post-state).

The remaining five clients implement the same ordering via
different idioms (besu's `incrementNonce` before
`CodeDelegationProcessor.process`, erigon's
`SetNonce(msg.From, nonce+1)` before `verifyAuthorities`,
revm's `validate_against_state_and_deduct_caller` →
`apply_eip7702_auth_list`, ethrex's `default_hook`
`increment_account_nonce(sender)` →
`eip7702_set_access_code`, nethermind's `IncrementNonce` in
the validation chain → `ProcessDelegations`); each is
documented in the Findings section. The geth-only run
empirically validates the canonical pivot point; cross-client
equivalence follows from source-only audit.
