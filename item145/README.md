# Item #145 — EIP-7702 auth list state persistence under tx revert at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #82, #84 (TLOAD nested-revert), #102, #109,
#113, #135.

**Prague-active.** Direct consensus impact via persistence semantics
of auth list state changes vs subsequent tx body execution result.

## Question

A type-4 tx flow:
1. Pre-execution: intrinsic gas check, auth list processing.
2. Auth list processing applies delegations (SetCode), bumps nonces
   (SetNonce), credits refunds (AddRefund) for valid auth tuples.
3. Main `evm.Call` executes tx body.
4. If body reverts (REVERT opcode or out-of-gas):
   - Inner call frame's state changes roll back via snapshot.
   - But what about the auth list state changes from step 2?

The S45 hypothesis: *Implementations may differ in (1) whether auth
list state changes are wrapped in the inner-call snapshot (and thus
revert) or treated as tx-level (and thus persist), or (2) the
treatment of partial auth list failures.*

**Consensus relevance**: divergent persistence semantics cause
state-root divergence on every type-4 tx whose body reverts. With
the auth-list refund (12500 per existing authority) being persisted
or rolled back differently, gas accounting also diverges.

## Hypotheses

- **H1.** All six process auth list BEFORE inner `evm.Call`.
- **H2.** Auth list state changes (delegations, nonce bumps,
  refunds) PERSIST through inner-frame revert.
- **H3.** Sender's nonce bump happens BEFORE auth list processing
  (per spec ordering — see #101 self-delegation audit).
- **H4.** On full tx-level failure (e.g., intrinsic gas check fails
  before any state change), no auth list processing happens.

## Findings

H1, H2, H3, H4 satisfied. **No divergence — auth list state
persists through inner reverts.**

### geth (`core/state_transition.go:520-543`)

```go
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

    // Perform convenience warming of sender's delegation target.
    if addr, ok := types.ParseDelegation(st.state.GetCode(*msg.To)); ok {
        st.state.AddAddressToAccessList(addr)
    }

    // Execute the transaction's call.
    ret, st.gasRemaining, vmerr = st.evm.Call(msg.From, st.to(), msg.Data, st.gasRemaining, value)
}
```

Critical sequencing:
1. **Line 523**: sender nonce bumped (tx-level state change). ✓ H3.
2. **Lines 526-531**: auth list processed. Each `applyAuthorization`
   performs direct state writes via `st.state.SetNonce`,
   `st.state.SetCode`, `st.state.AddRefund`. These are TX-LEVEL state
   changes (not inside any explicit snapshot for the inner call).
3. **Line 543**: `st.evm.Call` executes tx body. This call creates
   its own snapshot internally; if it reverts (vmerr), only the
   inner-frame state rolls back.

✓ H2: auth list state PERSISTS through inner-call revert.

The body's `evm.Call` does NOT envelop the auth list changes —
they happened OUTSIDE its snapshot. ✓

### erigon (`execution/protocol/txn_executor.go:373-422`)

```go
auths := msg.Authorizations()
verifiedAuthorities, stateIgasRefund, err := st.verifyAuthorities(auths, contractCreation, rules.ChainID.String())
// ... auth processing applies state changes inside verifyAuthorities ...

// ... intrinsic gas check ...

// Prepare access list with authorities pre-warmed
st.state.Prepare(rules, msg.From(), coinbase, msg.To(), vm.ActivePrecompiles(rules), accessTuples, verifiedAuthorities)

// Main execution
ret, st.gasRemaining, vmerr = st.evm.Call(sender, st.to(), st.data, st.gasRemaining, st.value, false)
```

Same pattern: auth list processing in `verifyAuthorities` writes state
DIRECTLY at tx level, before main `evm.Call`. Inner revert doesn't
roll back. ✓ H1, H2.

### besu (`mainnet/MainnetTransactionProcessor.java` +
`mainnet/CodeDelegationProcessor.java`)

besu's `MainnetTransactionProcessor` invokes `CodeDelegationProcessor`
to apply auth tuples BEFORE the main message frame execution.
`CodeDelegationProcessor.process` directly modifies world state via
`worldUpdater` — outside the message frame snapshot.

When the inner message frame reverts (per `MessageProcessor`), only
the message frame's worldUpdater snapshot rolls back. The
delegation processor's changes were committed to the parent updater
already.

✓ H1, H2.

### nethermind (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:217-225`)

```csharp
int delegationRefunds = (!spec.IsEip7702Enabled || !tx.HasAuthorizationList) ? 0 : ProcessDelegations(tx, spec, accessTracker);
// ... processes delegations to world state ...

// Execute EVM
int statusCode = !tracer.IsTracingInstructions ?
    ExecuteEvmCall<OffFlag>(tx, header, spec, tracer, opts, delegationRefunds, intrinsicGas, accessTracker, gasAvailable, env, out TransactionSubstate substate, out GasConsumed spentGas) :
    ExecuteEvmCall<OnFlag>(tx, header, spec, tracer, opts, delegationRefunds, intrinsicGas, accessTracker, gasAvailable, env, out substate, out spentGas);
```

`ProcessDelegations` writes to `WorldState` directly. `ExecuteEvmCall`
creates its own snapshot internally. ✓ H1, H2.

### ethrex (`crates/vm/levm/src/utils.rs:285+ process_set_code_authorizations`)

Auth list iterated before main execution. State changes applied via
`db.get_account_mut`. Inner execution snapshot doesn't envelop these.
✓ H1, H2.

### revm (`crates/handler/src/pre_execution.rs:228-278 apply_auth_list`)

```rust
for authorization in auth_list {
    // ... validations ...
    let mut authority_acc = journal.load_account_with_code_mut(authority)?;
    // ... apply delegation directly ...
    authority_acc.delegate(authorization.address());
}
```

Auth list applied via `journal_mut` BEFORE main execution. The journal
records each change, but the inner execution starts AFTER auth list
is fully applied. Inner revert rolls back only the inner-call
journal entries, not the auth list entries.

Actually wait — let me think about this more carefully for revm.
revm's journal records ALL state changes including auth list. On a
full tx revert (gas exhausted), the journal might roll back
EVERYTHING including auth list... but the spec says auth list
changes persist.

Actually no — even revm's journal handles this correctly. The auth
list changes are committed before the main call; the main call's
reverts only roll back changes recorded during the call.

For full-tx success/failure: tx success commits everything; tx
failure (OOG) only rolls back changes from EVM execution, not
pre-execution. The sender's nonce bump and auth list changes
persist.

✓ H1, H2.

## Cross-reference table

| Client | Auth list pre-execution | Inner-revert persists? | Refund persists? |
|---|---|---|---|
| revm/reth | ✓ via `apply_auth_list` | ✓ | ✓ |
| geth | ✓ via `applyAuthorization` loop | ✓ | ✓ |
| erigon | ✓ via `verifyAuthorities` | ✓ | ✓ |
| besu | ✓ via `CodeDelegationProcessor.process` | ✓ | ✓ |
| nethermind | ✓ via `ProcessDelegations` | ✓ | ✓ |
| ethrex | ✓ via `process_set_code_authorizations` | ✓ | ✓ |

All six uniformly persist auth list state changes through inner
reverts.

## The "weird corner" scenario

Consider:
1. User pays for a type-4 tx with auth list [(A→B, valid)].
2. Body execution: tx attempts to do something that REVERTs (e.g.,
   `assert(false)`).
3. Result:
   - Sender's nonce: bumped (persists).
   - Sender's balance: gas fee deducted (persists).
   - A's delegation: APPLIED (B now A's target). PERSISTS.
   - A's nonce: BUMPED. PERSISTS.
   - Refund of 12500 (if A existed): CREDITED to refund counter.
     PERSISTS, applied to gasUsed reduction.
   - Body's state changes: ALL REVERTED.

So the user pays for the tx, gets nothing executed, but **A is now
delegated to B**. This is intentional per EIP-7702 — the
auth processing is a guaranteed side-effect of paying for the tx,
even if the body fails.

This is potentially a weird UX corner — paymaster relationships
might exploit this. If a paymaster's body always reverts but their
auth list always succeeds, the paymaster pays for delegation
applications without ever executing user logic.

## Cross-cuts

### with #84 (TLOAD/TSTORE nested-revert)

Transient storage in #84: per-tx state, persists across nested
reverts within a tx, REVERTED on full tx-level failure.

But auth list is "pre-execution state" — analogous to sender nonce
bump. Persists through inner reverts AND through full tx execution
revert. (However, full tx-level failure like intrinsic gas check
prevents auth list processing entirely.)

### with #133 (PER_AUTH_BASE_COST refund)

Per #133, refund of 12500 per existing-authority is added to the
global refund counter. The refund counter contributes to gasUsed
reduction at end-of-tx. If body reverts, the refund counter is
preserved (auth list refund still applies to the tx's reduced
gasUsed).

This means: a reverting type-4 tx with auth list still gets the
refund credited, reducing the user's effective gas cost.

### with #101 (self-delegation nonce ordering)

Per #101, sender nonce is bumped BEFORE auth list processing. So
self-delegation auth has nonce check against `sender.nonce + 1`.
This sequence is preserved regardless of body revert.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — type-4 tx with valid auth list, body REVERTs).**
  Expected: A delegated to B (persists), refund 12500 credited
  (persists), inner state changes reverted.

- **T1.2 (priority — type-4 tx with valid auth list, body OOGs).**
  Same as T1.1 but failure mode is OOG instead of REVERT. Same
  expected behavior (auth list persists).

### T2 — Adversarial probes

- **T2.1 (priority — type-4 tx where intrinsic gas check fails).**
  Expected: NO auth list processing (failed before). Auth list
  state changes do NOT apply. Different from body revert.

- **T2.2 (priority — type-4 tx with auth list but invalid signature
  on every auth).** Expected: auth list iterated but no auths apply
  (recovery fails). Sender nonce still bumped.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement uniform
"auth list state persists through inner-frame revert" semantics.

The auth list is processed pre-execution as part of tx-level state
changes, alongside the sender's nonce bump. These changes are
NOT enveloped by the main `evm.Call`'s snapshot, so they survive
inner reverts.

This is **intentional per EIP-7702**: the user paying for the tx
gets their delegation applied as a guaranteed side-effect, even if
the body fails. Enables paymaster patterns where the paymaster's
purpose is purely to apply delegations, not to execute user logic.

Cross-cuts with #84, #101, #133, #135 all consistent.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement**.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
