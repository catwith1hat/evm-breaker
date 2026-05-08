---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82, 113, 119, 133]
eips: [EIP-2929, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 135: EIP-7702 access list pre-warming of authority addresses (EIP-2929) at Prague

## Summary

EIP-7702 spec step 4 directs the client to add each successfully-recovered
authority address to the EIP-2929 `accessed_addresses` set. Subsequent
operations against that authority (CALL, SLOAD on its storage,
EXTCODE*) are then charged warm-access gas (100) rather than
cold-access gas (2600+).

The subtle correctness rule is **when** the warming happens:

- **Before** subsequent code/nonce validation (steps 5-6 of the
  spec).
- **Not** before successful ECDSA recovery (steps 1-3 must pass
  first).

A divergence in this ordering would produce different gas costs
for downstream operations on the authority — a state-root
divergence on any tx that touches an authority post-auth-list
processing.

All six audited clients (Fusaka checkouts) implement the warming
in the spec-mandated order: chain_id check → nonce check →
ECDSA recovery → **warm authority** → code/nonce checks → apply
delegation. Hypothesis disconfirmed.

## Question

Per EIP-7702 spec, each authorization tuple is processed via
seven steps:

1. Verify `chain_id` is 0 or the current chain's ID.
2. Verify `nonce` is less than `2**64 - 1` (overflow check).
3. Recover `authority = ecrecover(keccak(MAGIC || RLP([chain_id,
   address, nonce])), y_parity, r, s)` — with `s ≤ secp256k1n/2`.
4. **Add `authority` to `accessed_addresses` (per EIP-2929).**
5. Verify `authority`'s code is empty or a 7702 delegation.
6. Verify `authority`'s nonce equals `auth.nonce`.
7. Apply the delegation (set code to `0xef0100 || address`,
   bump nonce, refund gas if authority pre-existed).

The research question covers (a) when warming occurs (step 4
specifically), (b) whether warming is skipped on
recovery-failed tuples (steps 1-3 fail → no warming), (c)
whether warming happens even when **subsequent** validation fails
(steps 5-6 fail → warming has already happened), and (d)
duplicate authorities in the same auth list.

Consensus relevance: a divergence in warming behaviour produces
gas-cost differences for any downstream operation on the
authority address. Cold-vs-warm is a 25× ratio (2600 vs 100), so
even a single CALL post-auth would split state on a divergent
client.

## Hypotheses

- **H1.** All six warm authority **after** successful ECDSA
  recovery.
- **H2.** All six **skip** warming when recovery fails (chain_id
  mismatch, nonce overflow, signature invalid, low-s violation,
  y_parity invalid).
- **H3.** All six warm authority **even if subsequent validation
  fails** (code-not-delegated at step 5; nonce-mismatch at step
  6).
- **H4.** All six handle duplicate authorities (the cross-cut
  with item #113) idempotently — re-warming an already-warm
  address is a no-op.

## Findings

### geth

`core/state_transition.go:613-642` — `validateAuthorization`:

```go
func (st *stateTransition) validateAuthorization(auth *types.SetCodeAuthorization) (authority common.Address, err error) {
    // Verify chain ID is null or equal to current chain ID.
    if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(st.evm.ChainConfig().ChainID) != 0 {
        return authority, ErrAuthorizationWrongChainID                       // step 1 — NO warming
    }
    // Limit nonce to 2^64-1 per EIP-2681.
    if auth.Nonce+1 < auth.Nonce {
        return authority, ErrAuthorizationNonceOverflow                      // step 2 — NO warming
    }
    // Validate signature values and recover authority.
    authority, err = auth.Authority()
    if err != nil {
        return authority, fmt.Errorf("%w: %v", ErrAuthorizationInvalidSignature, err)  // step 3 — NO warming
    }
    // Check the authority account
    //  1) doesn't have code or has exisiting delegation
    //  2) matches the auth's nonce
    //
    // Note it is added to the access list even if the authorization is invalid.
    st.state.AddAddressToAccessList(authority)                               // step 4 — WARMING
    code := st.state.GetCode(authority)
    if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
        return authority, ErrAuthorizationDestinationHasCode                 // step 5 — already warmed
    }
    if have := st.state.GetNonce(authority); have != auth.Nonce {
        return authority, ErrAuthorizationNonceMismatch                      // step 6 — already warmed
    }
    return authority, nil
}
```

The comment at line 632 captures the intent verbatim: *"Note it is
added to the access list even if the authorization is invalid."*
The `applyAuthorization` caller at line 645-646 takes the
post-validate path. ✓ H1, H2, H3.

### besu

`ethereum/core/.../mainnet/CodeDelegationProcessor.java:87-129`
(`processCodeDelegation`):

```java
private void processCodeDelegation(
    final WorldUpdater worldUpdater,
    final CodeDelegation codeDelegation,
    final CodeDelegationResult result,
    final Optional<AccessLocationTracker> eip7928AccessList) {

    if (maybeChainId.isPresent()
        && !codeDelegation.chainId().equals(BigInteger.ZERO)
        && !maybeChainId.get().equals(codeDelegation.chainId())) {
        return;                                                              // step 1 — NO warming
    }
    if (codeDelegation.nonce() == MAX_NONCE) {
        return;                                                              // step 2 — NO warming
    }
    if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
        return;                                                              // step 3 (low-s) — NO warming
    }
    final Optional<Address> authorizer = codeDelegation.authorizer();
    if (authorizer.isEmpty()) {
        return;                                                              // step 3 (recover) — NO warming
    }

    // Use read-only get() to avoid marking the account as touched during validation.
    final Optional<Account> maybeExistingAccount =
        Optional.ofNullable(worldUpdater.get(authorizer.get()));
    eip7928AccessList.ifPresent(t -> t.addTouchedAccount(authorizer.get())); // step 4 — WARMING (BAL)
    result.addAccessedDelegatorAddress(authorizer.get());                    // step 4 — WARMING (EIP-2929)

    // … step 5 (code check), step 6 (nonce check) follow …
}
```

besu maintains **two access trackers**: the EIP-2929 set
(`addAccessedDelegatorAddress`) and the EIP-7928 Block Access
List (`addTouchedAccount`, used at Amsterdam). Both are populated
on the same step-4 codepath; downstream validation failures
(steps 5-6) do not undo the warming.

The comment at line 124-125 documents the deliberate choice to
use read-only `get()` rather than `getAccount()` so that the
account's "touched" flag is not flipped during validation —
otherwise empty accounts would be incorrectly deleted by
`clearAccountsThatAreEmpty()` even when the authorization is
skipped. ✓ H1, H2, H3.

### erigon

`execution/protocol/txn_executor.go:730-820` (`verifyAuthorities`):

```go
verifiedAuthorities := make([]accounts.Address, 0)
if len(auths) > 0 {
    if contractCreation {
        return nil, stateIgasRefund, errors.New("contract creation not allowed with type4 txs")
    }
    var b [32]byte
    data := bytes.NewBuffer(nil)
    for i, auth := range auths {
        data.Reset()

        // 1. chainId check
        if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
            log.Debug("invalid chainID, skipping", "chainId", auth.ChainID, "auth index", i)
            continue                                                         // NO warming
        }

        // 2. authority recover
        authorityPtr, err := auth.RecoverSigner(data, b[:])
        if err != nil {
            log.Trace("authority recover failed, skipping", "err", err, "auth index", i)
            continue                                                         // NO warming
        }
        authority := accounts.InternAddress(*authorityPtr)

        // 3. add authority account to accesses_addresses
        verifiedAuthorities = append(verifiedAuthorities, authority)
        // authority is added to accessed_address in prepare step

        // BAL: captures authorities even if validation fails
        st.state.MarkAddressAccess(authority, false)                         // step 4 — WARMING

        // 4. authority code should be empty or already delegated
        codeHash, err := st.state.GetCodeHash(authority)
        // … steps 5-6 follow …
    }
}
```

Note erigon's BAL comment at line 758: *"BAL: captures authorities
even if validation fails"* — the same step-4-after-recovery rule.
The `verifiedAuthorities` slice is later consumed in `Prepare`
(lines 419, 587) which seeds the EIP-2929 access list at the
start of the tx. ✓ H1, H2, H3.

### revm

`crates/handler/src/pre_execution.rs:240-303` (`apply_auth_list`):

```rust
for authorization in auth_list {
    // 1. Verify the chain id is either 0 or the chain's current ID.
    let auth_chain_id = authorization.chain_id();
    if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) {
        continue;                                                            // NO warming
    }

    // 2. Verify the `nonce` is less than `2**64 - 1`.
    if authorization.nonce() == u64::MAX {
        continue;                                                            // NO warming
    }

    // recover authority and authorized addresses.
    // 3. `authority = ecrecover(keccak(MAGIC || rlp([chain_id, address, nonce])), y_parity, r, s]`
    let Some(authority) = authorization.authority() else {
        continue;                                                            // NO warming (recovery failed)
    };

    // warm authority account and check nonce.
    // 4. Add `authority` to `accessed_addresses` (as defined in [EIP-2929](./eip-2929.md).)
    let mut authority_acc = journal.load_account_with_code_mut(authority)?;  // WARMING via journal load
    let authority_acc_info = &authority_acc.account().info;

    // 5. Verify the code of `authority` is either empty or already delegated.
    if let Some(bytecode) = &authority_acc_info.code {
        if !bytecode.is_empty() && !bytecode.is_eip7702() {
            continue;                                                        // already warmed
        }
    }

    // 6. Verify the nonce of `authority` is equal to `nonce`.
    if authorization.nonce() != authority_acc_info.nonce {
        continue;                                                            // already warmed
    }
    // … steps 7-9: refund + delegate + nonce bump …
}
```

The spec-quote comment at line 269-270 makes the step explicit.
revm's warming side-effect comes from
`journal.load_account_with_code_mut(authority)` — loading an
account through the journal puts it into `accessed_addresses`
(the journal's hot/cold tracker is the same set EIP-2929
queries). ✓ H1, H2, H3.

### ethrex

`crates/vm/levm/src/utils.rs:280-320` (`eip7702_set_access_code`):

```rust
for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
    let chain_id_not_equals_this_chain_id = auth_tuple.chain_id != self.env.chain_id;
    let chain_id_not_zero = !auth_tuple.chain_id.is_zero();

    // 1. Verify the chain id is either 0 or the chain's current ID.
    if chain_id_not_zero && chain_id_not_equals_this_chain_id {
        continue;                                                            // NO warming
    }

    // 2. Verify the nonce is less than 2**64 - 1.
    if auth_tuple.nonce == u64::MAX {
        continue;                                                            // NO warming
    }

    // 3. authority = ecrecover(keccak(MAGIC || rlp([chain_id, address, nonce])), y_parity, r, s)
    //    s value must be less than or equal to secp256k1n/2, as specified in EIP-2.
    let Some(authority_address) = eip7702_recover_address(&auth_tuple, self.crypto)? else {
        continue;                                                            // NO warming
    };

    // 4. Add authority to accessed_addresses (as defined in EIP-2929).
    let authority_account = self.db.get_account(authority_address)?;
    let authority_exists = authority_account.exists;
    let authority_info = authority_account.info.clone();
    let authority_code = self.db.get_code(authority_info.code_hash)?;
    self.substate.add_accessed_address(authority_address);                   // WARMING

    // 5. Verify the code of authority is either empty or already delegated.
    let empty_or_delegated = authority_code.bytecode.is_empty()
        || code_has_delegation(&authority_code.bytecode)?;
    // … step 5 / 6 / 7 follow …
}
```

The step numbering in the comments mirrors the EIP-7702 spec
verbatim. ✓ H1, H2, H3.

### nethermind

`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:350-391`
(`ValidateAuthorizationTuple`):

```csharp
if (authorizationTuple.ChainId != 0 && SpecProvider.ChainId != authorizationTuple.ChainId) {
    error = $"Chain id ({authorizationTuple.ChainId}) does not match.";
    return AuthorizationTupleResult.InvalidChainId;                          // NO warming
}

if (authorizationTuple.Nonce == ulong.MaxValue) {
    error = $"Nonce ({authorizationTuple.Nonce}) must be less than 2**64 - 1.";
    return AuthorizationTupleResult.InvalidNonce;                            // NO warming
}

UInt256 s = new(authorizationTuple.AuthoritySignature.SAsSpan, isBigEndian: true);
if (authorizationTuple.Authority is null
    || s > SecP256k1Curve.HalfN
    // V minus the offset can only be 1 or 0 since eip-155 does not apply to Setcode signatures
    || authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1) {
    error = "Bad signature.";
    return AuthorizationTupleResult.InvalidSignature;                        // NO warming
}

accessTracker.WarmUp(authorizationTuple.Authority);                          // WARMING

if (WorldState.HasCode(authorizationTuple.Authority)
    && !_codeInfoRepository.TryGetDelegation(authorizationTuple.Authority, spec, out _)) {
    error = $"Authority ({authorizationTuple.Authority}) has code deployed.";
    return AuthorizationTupleResult.InvalidAsCodeDeployed;                   // already warmed
}

UInt256 authNonce = WorldState.GetNonce(authorizationTuple.Authority);
if (authNonce != authorizationTuple.Nonce) {
    error = …;
    return AuthorizationTupleResult.IncorrectNonce;                          // already warmed
}
```

nethermind merges signature checks (recovery failure, low-s,
y_parity bound) into a single guard at line 365-371; the warming
fires on line 374 only after all three signature-validity
predicates pass. ✓ H1, H2, H3.

## Cross-reference table

| Client | H1 (warm post-recovery) | H2 (skip on recovery fail) | H3 (warm even if step 5/6 fails) | Warming primitive |
|---|---|---|---|---|
| geth       | ✓ `state_transition.go:633` | ✓ chain_id / nonce / `Authority()` early returns | ✓ comment line 632 *"added to the access list even if the authorization is invalid"* | `state.AddAddressToAccessList(authority)` |
| besu       | ✓ `CodeDelegationProcessor.java:128-129` | ✓ chain_id / nonce / low-s / `authorizer.isEmpty()` early returns | ✓ warming precedes step-5 code check at line 131+ | `result.addAccessedDelegatorAddress` + `eip7928AccessList.addTouchedAccount` |
| erigon     | ✓ `txn_executor.go:759` | ✓ chain_id / `RecoverSigner` early `continue` | ✓ comment line 758 *"BAL: captures authorities even if validation fails"* | `state.MarkAddressAccess(authority, false)` (BAL) + `Prepare` populates EIP-2929 list |
| revm       | ✓ `pre_execution.rs:270` (journal load) | ✓ chain_id / nonce / `authority()` early `continue` | ✓ subsequent code/nonce checks `continue` after warming | `journal.load_account_with_code_mut(authority)` |
| ethrex     | ✓ `utils.rs:313` | ✓ chain_id / nonce / `eip7702_recover_address` early `continue` | ✓ step-5 `empty_or_delegated` check follows warming | `substate.add_accessed_address(authority_address)` |
| nethermind | ✓ `TransactionProcessor.cs:374` | ✓ chain_id / nonce / signature / Authority-null early returns | ✓ `InvalidAsCodeDeployed` returned after warming | `accessTracker.WarmUp(authority)` |

All six implement the spec-mandated step ordering verbatim:
chain_id → nonce → ECDSA recovery → **warm** → code/nonce
checks → apply.

H4 (duplicate-authority idempotency) is satisfied by every
client's underlying access-list data structure: re-adding an
already-warm address is a no-op (set semantics, hash-set or
journal-marked accounts).

### Cross-cuts

- **Item #82 (delegation cycles A→B→A)**: the warming applies to
  the EOA `A` being delegated. The target `B` is **not** warmed
  by this step — only the auth-list processing path warms `A`.
  Subsequent CALL on `A` dispatches to `B`'s code; if `B` is not
  separately in the access list, that dispatch hits cold-access
  pricing for `B`.
- **Item #113 (multi-auth-same-authority)**: with duplicates in
  the auth list, all are processed in order against fresh
  per-iteration state. Each successful step-4 re-adds `A` to the
  access list — idempotent, no extra gas charged for the second
  warming attempt because EIP-2929 charges the cold→warm
  transition only on the first hit.
- **Item #119 (auth tuple sigHash)**: defines exactly the
  ECDSA preimage that step 3 uses; this audit assumes that
  predicate is uniform (it is — closed in #119).
- **Item #133 (PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST)**:
  the refund condition piggybacks on each client's "exists"
  predicate; warming and existence are independent dimensions.
  No interaction observed between #133 and this audit on Prague
  mainnet inputs.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — type-4 tx with auth list, then CALL
  authority)*.
  - **Pre-state:** Authority `A` is a fresh EOA (no code, nonce
    0, balance 0).
  - **Trigger:** Type-4 tx with auth list `[auth(A → B)]`,
    calldata invokes a contract that performs `CALL A`.
  - **Per-client expected outcome:** After the auth-list
    processing, `A` is warm. The subsequent `CALL A` is charged
    warm-access (100 gas) on every client.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — same as F1.1 but auth list has an invalid
  signature for `A`)*.
  - **Pre-state:** Same as F1.1.
  - **Trigger:** Type-4 tx with auth list `[auth(invalid sig for A)]`;
    calldata performs `CALL A`.
  - **Per-client expected outcome:** Recovery (step 3) fails →
    no warming. Subsequent `CALL A` is charged cold-access
    (2600+) on every client.
  - **Divergence claim:** none expected.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — chain_id mismatch)*.
  - **Pre-state:** Authority `A` is a fresh EOA.
  - **Trigger:** Type-4 tx with auth list whose tuple has
    `chain_id` ≠ this chain's ID and ≠ 0; calldata performs
    `CALL A`.
  - **Per-client expected outcome:** Step 1 fails → no warming.
    `CALL A` is cold-access on every client.

- **F2.2** *(priority — code-not-delegated authority warming)*.
  - **Pre-state:** Authority `A` has non-empty, non-delegation
    code (e.g., from a prior `CREATE` to `A`'s address — only
    reachable on testnets / synthetic state).
  - **Trigger:** Type-4 tx with auth list `[auth(A → B)]` where
    the signature is valid; calldata performs `CALL A`.
  - **Per-client expected outcome:** Step 5 fails (code is not
    empty and not a 7702 delegation) → the auth is rejected,
    **but `A` was already warmed at step 4**. Subsequent
    `CALL A` is charged warm-access (100 gas) on every client.
  - **Divergence claim:** none expected — strongest H3 test.

- **F2.3** *(priority — nonce-mismatch authority warming)*.
  - **Pre-state:** Authority `A` is an EOA with nonce 5.
  - **Trigger:** Type-4 tx with auth list `[auth(A → B, nonce=4)]`
    (mismatched); calldata performs `CALL A`.
  - **Per-client expected outcome:** Step 6 fails → auth
    rejected, but `A` was warmed at step 4. `CALL A` is warm.

- **F2.4** *(duplicate authority — multi-auth #113 cross-cut)*.
  - **Pre-state:** Authority `A` is an EOA with nonce 5.
  - **Trigger:** Type-4 tx with auth list
    `[auth(A → B, nonce=5), auth(A → C, nonce=6)]`. First
    processes `A` (nonce 5 → 6), warms `A`. Second matches
    nonce 6, applies delegation to `C`.
  - **Per-client expected outcome:** Both auths apply; final
    delegation for `A` is `C`. `A` is warm exactly once
    (idempotent re-add on the second iteration).

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients warm
authority addresses identically per EIP-7702 spec step 4:

- **After** successful ECDSA recovery (steps 1-3 must pass).
- **Before** subsequent code-and-nonce validation (steps 5-6 may
  fail, but warming has already happened — the subtle but
  spec-correct rule).
- **Idempotent** on duplicate authorities (set semantics).

Three different access-list mechanisms are in use across the six
clients (geth's `AccessList`, besu's separate EIP-2929 +
EIP-7928 trackers, nethermind's `accessTracker`,
revm's journal load, ethrex's `substate.add_accessed_address`,
erigon's `MarkAddressAccess` + later `Prepare`-driven seeding) —
all produce identical observable warming behaviour.

Cross-cuts with items #82 (delegation cycles), #113
(multi-auth-same-authority), #119 (auth tuple sigHash), and #133
(EIP-7702 gas constants) are all consistent.

No code changes warranted. Priority fuzz target F2.2
(code-not-delegated authority warming — the strongest H3 test)
verifies the subtle "warm-even-if-invalid-after-recovery" rule;
F2.1 (chain_id mismatch) verifies the
"no-warming-before-recovery-success" rule; F1.1 covers the
canonical happy path. F2.4 (duplicate authority) cross-cuts with
#113 to confirm idempotency.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_auth_warming.go`.
The probe drives a verbatim re-statement of geth's
`validateAuthorization` from
`state_transition.go:613-642` against a real `state.StateDB`,
then queries `AddressInAccessList` to confirm warming state:

```
$ cd vendor/go-ethereum && go run \
    ../../items/135/probe/check_auth_warming.go

[F1.1 priority] canonical auth → authority warmed
  pre: NOT warmed; post: IS warmed.

[F1.2 / F2.1 priority] chain_id mismatch (step 1) → NOT warmed
  validateAuth → errChainIDMismatch
  post: authority NOT in access list.

[F2.2 priority] code-not-delegated → REJECTED at step 5 but WARMED at step 4
  validateAuth → errDestinationHasCode
  post: authority IS in access list (warmed despite rejection).

[F2.3 priority] nonce mismatch → REJECTED at step 6 but WARMED at step 4
  validateAuth → errNonceMismatch
  post: authority IS in access list (warmed despite rejection).

[F2.4] duplicate authority → idempotent re-add
  auth[0] succeeds; warms.
  After applyAuthorization simulation: nonce bumped, code set.
  auth[1] (matching new nonce) succeeds; still warmed.

[step 2] nonce overflow → NOT warmed
[step 3] invalid signature → NOT warmed
[step 1 universal] chain_id = 0 (universal) → warmed
[refund target] existing authority (nonce > 0) → warmed at step 4

Done. Checks: 21  Failures: 0
```

Notable structural witnesses:

  * **H1 anchor (F1.1)**: pre-call `AddressInAccessList(authority)
    = false`; post-call `= true`. Empirically witnesses the
    spec-mandated step-4 warming after successful ECDSA
    recovery.
  * **H2 anchor (F1.2/F2.1, step 2, step 3)**: 3 distinct
    failure paths that short-circuit BEFORE step 4:
    - chain_id mismatch (step 1) → `errChainIDMismatch`
    - nonce overflow (step 2) → `errNonceOverflow`
    - invalid signature (step 3) → `errInvalidSignature`
    All three leave the authority NOT in the access list.
  * **H3 anchor (F2.2/F2.3, the strongest)**: two distinct
    failure paths AFTER step 4:
    - code-not-delegated (step 5) → `errDestinationHasCode`
    - nonce mismatch (step 6) → `errNonceMismatch`
    BOTH reject the auth, but the authority IS in the access
    list — warming has already happened at step 4 and is
    NOT undone by the subsequent failure. This is the
    subtle spec-mandated behavior captured by geth's
    comment line 632: *"Note it is added to the access list
    even if the authorization is invalid."*
  * **H4 idempotency (F2.4)**: duplicate authority across
    iterations. After the first iteration warms + bumps
    nonce + sets delegation, the second iteration succeeds
    against the new nonce; re-warming is a no-op (set
    semantics).
  * **Universal chain_id (=0)**: cross-cut with item #100
    — `chain_id = 0` passes step 1 regardless of the actual
    chain, then warms normally.
  * **Existing authority (refund target)**: cross-cut with
    item #133's PER_AUTH_BASE_COST refund — an existing
    authority (nonce > 0) is warmed at step 4, and the
    refund logic in `applyAuthorization` proceeds.

The probe drives live geth symbols: `state.StateDB`,
`state.New`, `StateDB.AddAddressToAccessList`,
`StateDB.AddressInAccessList` (used purely for
verification), `StateDB.SetCode`, `StateDB.SetNonce`,
`StateDB.GetCode`, `StateDB.GetNonce`,
`types.SetCodeAuthorization`, `types.SignSetCode`,
`types.SetCodeAuthorization.Authority`,
`types.ParseDelegation`, `types.AddressToDelegation`,
`tracing.NonceChange*`, `tracing.CodeChange*`. Drift in any
of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 21 corner cases that exercise all six
spec-validation steps, both passing and failing arms. The
critical step-4-after-recovery / step-4-before-step-5/6
ordering is empirically witnessed by F2.2 and F2.3 (the
"warm despite rejection" anchor). The other five clients
are source-code-reviewed via the cross-reference table for
the same step ordering and warming primitive.

Cross-cuts items #82 (delegation cycles), #113 (multi-auth
same authority), #119 (auth tuple sigHash), #133 (gas
constants). Closes the EIP-7702 access-list-warming surface
in the audit's auth-tuple-validation triplet (#119/#133/this).
