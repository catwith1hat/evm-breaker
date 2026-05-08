---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82, 84, 101, 109, 113, 133, 135]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 145: EIP-7702 auth list state persistence under tx revert at Prague

## Summary

A type-4 transaction processes its authorization list **before**
the main `evm.Call` runs. Each successful auth tuple writes
state directly: the authority's nonce is bumped, its code is set
to the 23-byte delegation designator, and the global refund
counter is incremented by 12500 if the authority pre-existed
(item #133). When the body subsequently reverts (REVERT opcode,
out-of-gas, etc.), the inner-frame state changes roll back via
the EVM call's snapshot — but the auth-list state changes are
**outside** that snapshot and **persist**.

A divergence on this point (e.g., a client that wraps the auth
list inside the call snapshot, or one that fails to bump the
authority's nonce on body revert) would split state on every
type-4 tx whose body fails. All six audited clients (Fusaka
checkouts) implement the persistence semantics uniformly.
Hypothesis disconfirmed.

## Question

A type-4 transaction's processing order is fixed by EIP-7702:

1. **Pre-execution**: intrinsic gas check, balance check.
2. **Sender nonce bump** (one).
3. **Auth list processing** (item #135): for each tuple, apply
   chain-id / nonce / signature checks, warm authority,
   set code, bump authority's nonce, refund 12500 if authority
   pre-existed.
4. **Main `evm.Call`** executes the tx body.
5. **Post-execution**: gas refund, fee accounting, receipts.

Steps 2-3 happen at the **transaction** level — they are direct
state writes to the world state, not enveloped in any
EVM-call snapshot. Step 4 creates its own snapshot internally;
if it reverts, only the inner frame's state changes are rolled
back, **not** the auth-list changes from step 3.

The research question covers (a) the ordering (auth list before
inner call), (b) the persistence of auth-list changes through
inner-frame reverts, (c) the persistence of the 12500 refund,
and (d) the behaviour when the tx fails earlier (intrinsic gas,
balance) — in which case auth-list processing must not have
happened at all.

Consensus relevance: divergent persistence semantics produce
different post-tx world state on every type-4 tx whose body
reverts → state-root mismatch. Refund-counter divergence
produces different `gasUsed` → different receipts.

## Hypotheses

- **H1.** All six process the auth list **before** the inner
  `evm.Call`.
- **H2.** Auth-list state changes (delegations, nonce bumps,
  refunds) **persist** through inner-frame revert.
- **H3.** The sender's nonce bump happens **before** auth-list
  processing (cross-cut with item #101's self-delegation
  ordering).
- **H4.** On full tx-level failure (e.g., intrinsic gas check
  fails before any state write), the auth list is **not**
  processed.

## Findings

### geth

`core/state_transition.go:520-545`:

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

    // Perform convenience warming of sender's delegation target. …
    if addr, ok := types.ParseDelegation(st.state.GetCode(*msg.To)); ok {
        st.state.AddAddressToAccessList(addr)
    }

    // Execute the transaction's call.
    ret, st.gasRemaining, vmerr = st.evm.Call(msg.From, st.to(), msg.Data, st.gasRemaining, value)
}
```

The sequence is unambiguous:

1. **Line 524** — sender nonce bump (`st.state.SetNonce(msg.From, …)`).
2. **Lines 527-532** — auth list processed via
   `st.applyAuthorization(&auth)` for each tuple. Each call
   performs direct `st.state.SetNonce` / `SetCode` / `AddRefund`
   writes (see `core/state_transition.go:644+` for the
   implementation).
3. **Line 544** — `st.evm.Call`. The inner call's snapshot is
   taken **inside** `evm.Call`, **after** all the auth-list
   writes have already committed to `st.state`.

Inner revert rolls back only the inner snapshot. Auth list
state survives. ✓ H1, H2, H3.

H4 holds because the upstream intrinsic-gas / balance check
(via `IntrinsicGas` and `buyGas`) runs **before** line 524 — if
it fails, control returns before any state write.

### besu

besu's `MainnetTransactionProcessor` (the same one we audited at
items #133, #135, #141) invokes `CodeDelegationProcessor.process`
**before** the main message-frame execution. Each successful
auth tuple writes via `worldUpdater.getAccount(...).{setCode,
setNonce}` — direct writes against the parent worldUpdater, not
enveloped in the message-frame snapshot.

When the inner message frame reverts, only that frame's
worldUpdater snapshot rolls back; the parent updater (which
holds the auth-list changes) is unaffected. ✓ H1, H2, H3, H4.

### erigon

`execution/protocol/txn_executor.go:373-422` and parallel paths
at `:545-589` and `:724-820`:

```go
// In the tx execution path (lines 373-422):
auths := msg.Authorizations()
verifiedAuthorities, stateIgasRefund, err := st.verifyAuthorities(auths, contractCreation, rules.ChainID.String())
// `verifyAuthorities` (line 724) iterates auth tuples and writes state
// directly via st.state.SetNonce / SetCode and st.state.AddRefund.

// … intrinsic gas check, Prepare access list with authorities pre-warmed …

st.state.Prepare(rules, msg.From(), coinbase, msg.To(), vm.ActivePrecompiles(rules), accessTuples, verifiedAuthorities)

// Main execution
ret, st.gasRemaining, vmerr = st.evm.Call(sender, st.to(), st.data, st.gasRemaining, st.value, false)
```

Same pattern: `verifyAuthorities` performs direct tx-level state
writes; the main `evm.Call` opens its own internal snapshot
that doesn't envelop them. ✓ H1, H2, H3, H4.

### revm

`crates/handler/src/pre_execution.rs:240-303` (`apply_auth_list`,
audited in detail in item #135):

```rust
for authorization in auth_list {
    // … chain-id / nonce / signature checks …

    // 4. Add `authority` to `accessed_addresses` (warming + load).
    let mut authority_acc = journal.load_account_with_code_mut(authority)?;

    // … step 5/6 checks …

    // 7. Refund accounting (`refunded_accounts += 1`).

    // 8. Set the code of `authority` to `0xef0100 || address`.
    // 9. Increase the nonce of `authority` by one.
    authority_acc.delegate(authorization.address());
}
```

The loop runs **before** the main execution dispatch. Each
`authority_acc.delegate(...)` writes through the journal at the
**outer** frame level. When the main call later opens a child
journal frame and reverts, only the child frame's entries are
unwound — the outer-frame auth-list entries persist. The
`refunded_accounts` accumulator is added to the global refund
counter at the end of pre-execution. ✓ H1, H2, H3, H4.

### ethrex

`crates/vm/levm/src/utils.rs:280-320` (`eip7702_set_access_code`,
audited in item #135):

```rust
for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
    // … chain-id / nonce / signature checks …

    // 4. Add authority to accessed_addresses.
    self.substate.add_accessed_address(authority_address);

    // 5/6. Verify code and nonce …

    // 7. Refund (REFUND_AUTH_PER_EXISTING_ACCOUNT) → refunded_gas accumulator.

    // 8. Set the code of authority to be 0xef0100 || address.
    let delegation_bytes = [&SET_CODE_DELEGATION_BYTES[..], auth_tuple.address.as_bytes()];
    // … self.db.get_account_mut(authority_address)?.info.code_hash = …;
    // … bump nonce …
}
```

The loop modifies state via `self.db.get_account_mut(...)`
directly. The main call frame is established later (see
`vm.rs:770+` `initial_accessed_addresses` setup followed by the
call dispatch). Inner-call snapshot doesn't envelop the auth
writes. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:186-196`:

```csharp
int delegationRefunds = !spec.IsEip7702Enabled || !tx.HasAuthorizationList
    ? 0
    : ProcessDelegations(tx, spec, accessTracker);

// EIP-8037 plumbing (Amsterdam-only)
Apply8037DelegationRefunds(spec, in intrinsicGas, ref gasAvailable, ref delegationRefunds);

int statusCode = !tracer.IsTracingInstructions
    ? ExecuteEvmCall<OffFlag>(tx, header, spec, tracer, opts, delegationRefunds, intrinsicGas, accessTracker, gasAvailable, env, out TransactionSubstate substate, out GasConsumed spentGas)
    : ExecuteEvmCall<OnFlag>(tx, header, spec, tracer, opts, delegationRefunds, intrinsicGas, accessTracker, gasAvailable, env, out substate, out spentGas);
```

`ProcessDelegations` writes directly to `WorldState` via
`AddToBalance` / `IncrementNonce` / `InsertCode` calls — outside
any snapshot. `ExecuteEvmCall` then takes its own snapshot
internally. The `delegationRefunds` count threads through to the
gas accounting at end-of-tx. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Auth list runs **before** inner call | Inner-revert persists auth state | Refund persists | Sender nonce bumped first | No auth list on intrinsic-gas failure |
|---|---|---|---|---|---|
| geth       | ✓ `state_transition.go:524-532` (nonce bump → `applyAuthorization` loop → `evm.Call` at `:544`) | ✓ direct `st.state.SetNonce`/`SetCode`/`AddRefund` outside `evm.Call` snapshot | ✓ via global `refund` counter | ✓ line 524 (cross-cut #101) | ✓ `IntrinsicGas`/`buyGas` runs upstream |
| besu       | ✓ `CodeDelegationProcessor.process` before `MessageProcessor.process` | ✓ writes via parent `worldUpdater`, not enveloped by message-frame snapshot | ✓ via `delegateCodeGasRefund` (item #133) | ✓ sender nonce bumped at start of tx processor | ✓ intrinsic check upstream |
| erigon     | ✓ `verifyAuthorities` before `Prepare` and `evm.Call` | ✓ direct `st.state.SetNonce`/`SetCode` writes | ✓ `stateIgasRefund` accumulated and applied at end-of-tx | ✓ nonce bump in `applyTransaction` | ✓ |
| revm       | ✓ `apply_auth_list` in `pre_execution` before main dispatch | ✓ outer-frame journal entries persist past inner-frame revert | ✓ `refunded_accounts` counter | ✓ caller nonce bump in pre_execution | ✓ |
| ethrex     | ✓ `eip7702_set_access_code` before main call frame | ✓ `self.db.get_account_mut(authority).delegate(...)` outside frame snapshot | ✓ `refunded_gas` (12500 per existing) | ✓ sender nonce bump at start | ✓ |
| nethermind | ✓ `ProcessDelegations` at `TransactionProcessor.cs:186` before `ExecuteEvmCall` at `:195` | ✓ `WorldState` direct writes | ✓ `delegationRefunds` threaded into `ExecuteEvmCall` | ✓ | ✓ |

All six observe identical persistence semantics: auth-list
changes survive inner-frame reverts; intrinsic-gas / balance
failures abort the tx before any auth-list write.

### The "deliberate paymaster corner"

A user submits a type-4 tx with auth list `[(A → B, valid)]`
where the body intentionally reverts (e.g.
`assert(false)`). Result:

- Sender nonce: bumped → persists.
- Sender balance: gas fee deducted → persists.
- Authority A's code: set to `0xef0100 || B` → persists.
- Authority A's nonce: bumped → persists.
- Refund of 12500 (if A pre-existed): credited to global refund
  counter → persists, applied to `gasUsed` reduction.
- Body's state changes: **all reverted** by inner-frame
  snapshot rollback.

The user pays for the tx, gets nothing-of-value executed in the
body, but **A is now delegated to B**. This is intentional per
EIP-7702: the auth processing is a guaranteed side-effect of
paying for the tx. Paymaster patterns can exploit this — the
paymaster pays gas for delegation applications without committing
to executing user logic.

### Cross-cuts with prior audits

- **Item #84 (TLOAD/TSTORE nested-revert)**: transient storage
  persists across nested reverts within a tx but is reset at
  tx-level end. Auth list is "pre-execution state", not tx-level
  ephemeral — analogous to the sender's nonce bump.
- **Item #101 (self-delegation nonce ordering)**: confirmed
  sender nonce is bumped **before** auth-list processing, so
  a self-delegation auth's nonce check is against `sender.nonce
  + 1`. This audit verifies the same ordering through the
  revert path.
- **Item #109 (CREATE-as-type-4)**: type-4 txs cannot be
  contract-creation txs (rejected at admission). So the
  `contractCreation` branch in geth's code never coexists with
  auth-list processing — visible in the structure of
  `state_transition.go:520-544` (the auth-list code is only in
  the `else` branch).
- **Item #113 (multi-auth-same-authority)**: idempotent re-add
  of the warming on duplicates. Each duplicate's nonce check
  is against the post-bump value, so all duplicates fail except
  one (per #113's audit). The persistence semantics are the
  same regardless of how many auths apply.
- **Item #133 (`PER_AUTH_BASE_COST` / refund)**: the 12500
  refund per existing authority is a global-refund-counter
  increment that persists through inner reverts.
- **Item #135 (auth warming)**: the warming side-effect of
  step 4 (adding to `accessed_addresses`) is analogous —
  also persists. This audit (#145) is the cross-class
  verification that all the auth-list side-effects (warming,
  nonce bump, code set, refund credit) compose with the
  inner-revert semantics correctly.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — type-4 tx with valid auth list, body
  reverts)*.
  - **Pre-state:** Authority `A` exists with nonce 0; sender
    has gas budget.
  - **Trigger:** Type-4 tx with `[(A → B, nonce=0)]`; body
    invokes a contract that calls `REVERT`.
  - **Per-client expected outcome:** After the tx, `A.code =
    0xef0100 || B`; `A.nonce = 1`; refund counter incremented
    by 12500 (since `A` exists). Body's state changes
    rolled back.
  - **Divergence claim:** none expected — strongest H2 / H3 test.

- **F1.2** *(priority — same as F1.1 but body OOGs)*.
  Same expected behaviour. Failure mode is `OutOfGas`
  instead of `Revert`; the inner-frame snapshot rollback is
  identical.

### F2 — Adversarial probes

- **F2.1** *(priority — intrinsic gas failure)*.
  - **Pre-state:** Authority `A` exists. Sender has very low
    gas balance.
  - **Trigger:** Type-4 tx with auth list whose intrinsic gas
    cost (`21000 + 25000 · len(authList) + …`) exceeds
    sender balance.
  - **Per-client expected outcome:** Tx rejected at admission;
    **no** state changes (no nonce bump, no auth processing,
    no code set on `A`).
  - **Divergence claim:** none expected — verifies H4. The
    failure-before-write boundary.

- **F2.2** *(type-4 tx with all auths invalid, body reverts)*.
  Auth list signatures all wrong. Sender's nonce still bumped
  (line 524 of geth). Authority `A` not warmed, not delegated,
  no refund (item #135's "no warming on recovery failure"
  guarantee). Body reverts → its state changes rolled back.
  Net: only sender nonce + gas fee persist.

- **F2.3** *(type-4 tx with mixed-validity auth list, body
  reverts)*. Auth list `[(A, valid), (B, invalid sig), (C,
  valid)]`. After tx: `A` and `C` are delegated and warmed
  (auth-list iteration applied them); `B` is untouched (item
  #135 — recovery failed). Body reverts → its state changes
  rolled back; the partial auth-list state persists.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement uniform "auth list state persists through inner-frame
revert" semantics:

- Auth list runs **pre-execution**, in tx-level scope.
- Sender nonce is bumped **first** (cross-cut with item #101).
- Each successful auth tuple writes state directly to the
  world state via the per-client primitive
  (`SetNonce`/`SetCode`/`AddRefund` for geth/erigon, journal
  delegation for revm, `worldUpdater` for besu, `WorldState`
  for nethermind, `db.get_account_mut().delegate()` for
  ethrex).
- The main `evm.Call`'s inner snapshot does **not** envelop
  these writes; an inner revert rolls back only the inner
  state changes.
- An upstream tx-level failure (intrinsic gas, balance) aborts
  before any auth-list write — no partial state is left behind.

This is intentional per EIP-7702: the auth processing is a
guaranteed side-effect of paying for the tx, even if the body
fails. It enables paymaster patterns where the paymaster's
purpose is purely to apply delegations, not to execute user
logic.

Cross-cuts with #84 (TLOAD revert), #101 (self-delegation
ordering), #109 (CREATE-as-type-4), #113 (multi-auth), #133
(refund), and #135 (auth warming) all consistent. No code
changes warranted.

Priority fuzz target F1.1 (auth list with body revert) is the
canonical end-to-end test. F2.1 (intrinsic gas failure) verifies
the H4 boundary — the auth list must **not** be touched if the
tx fails admission.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_auth_persistence.go`. The probe walks geth's
verbatim state-transition sequence (sender nonce bump → auth
list processing → snapshot → simulated body revert) against
a real `state.StateDB`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/145/probe/check_auth_persistence.go

[F1.1 priority] auth list + body reverts:
  Step 1: pre-state set up (sender, authority both pre-existing)
  Step 2: sender nonce bumped (0 → 1)
  Step 3: auth applied → authority.nonce = 1, code = designator,
                          refund += 12500
  Step 4: snapshot, body writes "bodyChange" (nonce 42)
  Step 5: RevertToSnapshot
  Step 6: bodyChange = 0 (rolled back)
          authority.nonce = 1 (PERSISTS)
          authority.code = 23-byte designator (PERSISTS)
          sender.nonce = 1 (PERSISTS)

[F2.1 priority] intrinsic-gas failure:
  Authority untouched (no nonce bump, no code, no refund)

[F2.3] mixed-validity auth list:
  A (valid) + B (chain_id=999, skipped) + C (valid)
  refund = 2 × 12500 = 25000 (only valid auths refund)
  Body revert: A.nonce/code, C.nonce/code, refund all PERSIST
  bodyChange undone

[H3] sender nonce bump BEFORE auth processing:
  Self-delegation auth with nonce=1 succeeds against post-bump
  sender; final sender (= authority) nonce = 2

[H2 explicit] state.Snapshot/RevertToSnapshot:
  outer write (nonce=5) → snap → inner write (nonce=10) → revert
  → final nonce = 5 (outer persists)

[F2.x] non-pre-existing authority:
  refund = 0 (refund only for existing authorities)

Done. Checks: 34  Failures: 0
```

Notable structural witnesses:

  * **F1.1 priority end-to-end anchor**: walks all 6 steps
    from `state_transition.go:520-545` against a real
    `state.StateDB`, snapshots before the simulated inner
    call, performs body writes, reverts, and verifies that
    auth-list state (authority's nonce, code, refund) and
    sender's nonce bump all PERSIST while body writes are
    rolled back.
  * **F2.1 priority intrinsic-gas anchor**: when the tx
    aborts before `applyAuthorization` is called, the
    authority is untouched. Confirms H4 — failure-before-write
    boundary.
  * **F2.3 mixed-validity anchor**: 3-auth list with the
    middle one invalid produces `refund = 25000` (= 2 × 12500),
    confirming only valid auths contribute. After revert,
    A/C state persists; refund unchanged; body revert undone.
  * **H3 ordering anchor**: self-delegation with nonce=1
    succeeds because the sender nonce was bumped first
    (0 → 1) before auth processing reads the nonce. Final
    sender nonce = 2 (one bump + one auth bump) confirms
    the ordering.
  * **H2 explicit snapshot anchor**: outer write (nonce=5) →
    `state.StateDB.Snapshot` → inner write (nonce=10) →
    `RevertToSnapshot` → final state = 5. Empirically
    confirms that geth's snapshot mechanism rolls back ONLY
    the inner-frame writes; outer-frame writes (where
    auth-list applies) persist.
  * **Refund discrimination**: pre-existing authority
    refunds 12500; non-pre-existing authority refunds 0.
    Only `Exist(authority)` triggers the refund credit.

The probe drives live geth symbols: `state.StateDB`,
`state.New`, `state.StateDB.Snapshot`,
`state.StateDB.RevertToSnapshot`, `state.StateDB.SetNonce`,
`state.StateDB.SetCode`, `state.StateDB.AddBalance`,
`state.StateDB.AddAddressToAccessList`,
`state.StateDB.GetNonce`, `state.StateDB.GetCode`,
`state.StateDB.Exist`, `types.SetCodeAuthorization`,
`types.SignSetCode`, `types.AddressToDelegation`,
`types.ParseDelegation`,
`tracing.NonceChangeAuthorization`,
`tracing.CodeChangeAuthorization`,
`tracing.NonceChangeEoACall`. Drift in any of them at
vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict persistence semantics across all six clients)
anchored on the geth side via 34 corner cases including the
priority F1.1 end-to-end anchor (auth + body revert) and the
F2.1 abort-before-write anchor.

This is the **deliberate paymaster-friendly semantics** of
EIP-7702: the auth processing is a guaranteed side-effect of
paying for the tx, even if the body fails. Cross-cuts items
#82 (delegation cycles), #84 (transient storage revert),
#101 (self-delegation ordering), #109 (CREATE-as-type-4
disallowed), #113 (multi-auth), #133 (refund), #135 (auth
warming).
