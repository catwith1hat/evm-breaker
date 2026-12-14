---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [10, 43, 100, 113, 145, 160, 163]
eips: [EIP-2780, EIP-7702, EIP-7928, EIP-8037]
splits: [besu]
# main_md_summary: EIP-7928 mandates EIP-7702 authority inclusion in BAL only after authority is loaded/warmed (fail-before-load excluded; fail-after-load included with empty change set). Besu previously recorded preemptively at CodeDelegationProcessor.java:128 (May 2026 1-vs-5 split); fixed upstream by refactoring CodeDelegationProcessor to emit AuthorityAccess strictly post-ecrecover and replaying BAL touches in MainnetTransactionProcessor.chargeCodeDelegationAccesses — all 6 clients align on 2026-12-13 pins (including reth/evm2 v1.0.0 and EIP-2780/8037 runtime OOG rollback).
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 167: EIP-7928 EIP-7702 authority recording on failed delegation

## Summary

EIP-7928 §"Edge Cases (Normative)" (`vendor/EIPs/EIPS/eip-7928.md:272`) carries a precise rule for EIP-7702 authorizations (updated since May 2026 to clarify multi-authorization diffing and phrasing, with the same load-boundary invariant):

> **EIP-7702 Delegations:** The authority address MUST be included after any successful authorization. Its final nonce and code are compared with their pre-transaction values, including when several authorizations affect the same authority. Fields that differ MUST be recorded, and unchanged fields MUST NOT be recorded. **If authorization fails after the authority address has been loaded and added to `accessed_addresses` (per EIP-2929), the authority MUST still be included, and the failed authorization contributes no changes. If authorization fails before the authority is loaded, it MUST NOT, by itself, cause the authority to be included.** The delegation target MUST NOT be included during delegation creation or modification and MUST only be included once it is actually loaded as an execution target (e.g., via `CALL`/`CALLCODE`/`DELEGATECALL`/`STATICCALL` under authority execution).

In Glamsterdam/Amsterdam, EIP-2780 (`vendor/EIPs/EIPS/eip-2780.md:92, 100-109`) and EIP-8037 (`vendor/EIPs/EIPS/eip-8037.md:180-190, 213-215`) also decompose state-dependent authorization gas (`NEW_ACCOUNT`, `ACCOUNT_WRITE`, `AUTH_BASE`) into runtime charges applied after validation succeeds; EIP-2780 explicitly preserves the validation/warming order (`eip-2780.md:109`), and EIP-7928 §"Edge Cases (Normative) / Exceptional halts" (`eip-7928.md:269`) adds that if a transaction halts on a runtime gas charge during authorization processing, pre-execution delegations roll back while already-loaded authorities remain in the BAL with empty change sets, and unreached later authorities and `tx.to` are never loaded and MUST NOT be included.

The EIP-7702 authorization validation pipeline (`vendor/EIPs/EIPS/eip-7702.md:107-128`, extended by EIP-2780):

1. Verify `chain_id == 0 || chain_id == current_chain_id` (no state access).
2. Verify `nonce < 2^64 - 1` (no state access).
3. Validate signature (`y_parity ∈ {0,1}`, `r ∈ [1, n)`, `s ∈ [1, n/2]`) and recover `authority = ecrecover(...)` (no state access).
4. **State-access boundary:** load `authority` and add it to `accessed_addresses` (EIP-2929).
5. Verify code of `authority` is empty or already an EIP-7702 delegation (state access).
6. Verify nonce of `authority` equals `auth_tuple.nonce` (state access).
7. Charge EIP-2780/8037 runtime authorization gas (`NEW_ACCOUNT` state gas, first-write `ACCOUNT_WRITE` execution gas, net-new `AUTH_BASE` state gas); pre-Amsterdam, apply existing-account refund.
8. Set authority code to `0xef0100 || address` (or clear if `address == 0`) and increment authority nonce.

The spec dividing line sits strictly between step 3 and step 4: failures at steps 1–3 MUST NOT include the authority in the BAL; failures at steps 5–6 or runtime OOG at step 7 MUST include the loaded authority with an empty change set (and runtime OOG must not load subsequent authorities or `tx.to`).

**Historical May 2026 verdict (`splits: [besu]`, `mainnet-glamsterdam`):** On the 2026-05-09 pins, `besu` (`26.4.0-27-ga2f3330170`) recorded the authority preemptively at `CodeDelegationProcessor.java:128` inside the authorization loop before early validation checks completed, creating a 1-vs-5 consensus split against `geth`, `erigon`, `nethermind`, `ethrex`, and `reth`/`revm`.

**2026-12-13 re-audit verdict (`remediated: true` — 6-of-6 spec-aligned):** Besu completely refactored `CodeDelegationProcessor.java` and `MainnetTransactionProcessor.java` upstream. `CodeDelegationProcessor` no longer touches `eip7928AccessList`; it rejects steps 1–3 (`isCodeDelegationValid` and `codeDelegation.authorizer()`) before emitting any `AuthorityAccess` record, emits `AuthorityAccess.touchOnly(authorizer)` on steps 5–6, and defers BAL recording to `MainnetTransactionProcessor.chargeCodeDelegationAccesses`, which replays touches in order and stops on runtime OOG before touching later authorities or `tx.to`. Following `reth`'s migration from `revm` to `alloy-rs/evm2` (`v1.0.0`), all six clients now agree 6-of-6 on steps 1–3, steps 5–6, step 7 (EIP-2780/8037 runtime OOG rollback), and success (including multi-auth net-zero code diffing and delegation-target non-inclusion). Live verification against `geth` (`v1.17.11-40`) passes 22/22 checks via `core.ApplyMessage`; full 6-client differential runtime execution remains deferred (`status: source-code-reviewed`).

## Question

For an EIP-7702 type-4 transaction with an authorization list under Glamsterdam (EIP-7928 + EIP-2780 + EIP-8037):

1. If the auth tuple's `chain_id` does not match (step 1 fails, before load), is the authority excluded from the BAL?
2. If the auth tuple's `nonce` is `2^64 - 1` (step 2 fails, before load), is the authority excluded from the BAL?
3. If signature validation or `ecrecover` fails (`y_parity > 1`, `s > secp256k1n/2`, `r/s` out of `[1, n)`, failed recovery — step 3 fails, before load), is the authority excluded from the BAL?
4. If the authority's code is non-empty and not an EIP-7702 delegation (step 5 fails, after load), is the authority included in the BAL with an empty change set?
5. If the authority's nonce mismatches (step 6 fails, after load), is the authority included in the BAL with an empty change set?
6. If the transaction halts out-of-gas during EIP-2780/8037 runtime authorization gas charging (step 7, after load), is the loaded authority included in the BAL with an empty change set (delegations rolled back), while unreached subsequent authorities and `tx.to` are excluded?
7. On success: is the authority included in the BAL with post-tx `nonce_changes` and `code_changes` (omitting `code_changes` when net post-tx code equals pre-tx code), while the delegation target is excluded unless actually executed?

## Hypotheses

- **H1 (historical — verified 2026-05-09, re-verified 2026-12-13).** `ethrex` matches the spec on all branches via `record_touched_address` placed after step 4 and before steps 5–6 in `eip7702_set_access_code`.
- **H2 (historical — confirmed 2026-05-09, remediated upstream by 2026-12-13).** `besu` previously recorded the authority preemptively at `CodeDelegationProcessor.java:128` before step 1–3 checks completed. On `main-rel-v26.12.0-1-g2e4ba6ee8a`, verify whether the refactor closed every step 1–3 path and handles step 7 runtime OOG properly.
- **H3 (historical — verified 2026-05-09, re-verified 2026-12-13 including `revm → evm2`).** Verify `geth`, `erigon`, `evm2`/`reth`, and `nethermind` on all seven branches — especially `evm2 v1.0.0`'s overlay/rollback `BalWriter` path after replacing `revm`.
- **H4 (minimum negative control).** A type-4 tx with an auth tuple where `chain_id = 999` (on network `chain_id = 1`) must exclude the authority from the BAL.
- **H5 (Glamsterdam extension — EIP-2780/8037 runtime OOG).** A type-4 tx with two valid auth tuples `[A0, A1]` whose gas covers intrinsic cost (`TX_BASE + COLD_ACCOUNT_ACCESS + 2 * 7816`) but runs out of gas on `A0`'s runtime charges must include `A0` with an empty change set and exclude both `A1` and `tx.to`.

## Findings

### geth

**Confirmed spec-aligned on all branches (2026-05-09 and 2026-12-13).**

*Historical (2026-05-09, `v1.17.2-116-g73944e329`):* `core/state_transition.go:763` called `st.state.AddAddressToAccessList(authority)` only after steps 1–3 passed; BAL construction folded `(accesses, mutations)` returned by `StateDB.Finalise(true)`.

*2026-12-13 re-audit (`v1.17.11-40-gd8087aba2`):* Geth integrated BAL construction directly into `StateDB.stateAccessList` (`*bal.ConstructionBlockAccessList`, initialized in `StateDB.Prepare` when `rules.IsAmsterdam`, `vendor/go-ethereum/core/state/statedb.go:1601-1603`). Every account lookup through `getStateObject(addr)` calls `s.stateAccessList.AccountRead(addr)` unconditionally (`statedb.go:656-660`), regardless of existence, and `RevertToSnapshot` (`statedb.go:819-821`) never reverts `stateAccessList`.

In `vendor/go-ethereum/core/state_transition.go:1137-1167` (`validateAuthorization`):

```go
// Step 1: chain_id (no state access)
if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(st.evm.ChainConfig().ChainID) != 0 {
    return authority, ErrAuthorizationWrongChainID
}
// Step 2: nonce overflow (no state access)
if auth.Nonce+1 < auth.Nonce {
    return authority, ErrAuthorizationNonceOverflow
}
// Step 3: signature bounds (V in {0,1}, R/S in range, low-s) + ecrecover (tx_setcode.go:171-189)
authority, err = auth.Authority()
if err != nil {
    return authority, fmt.Errorf("%w: %v", ErrAuthorizationInvalidSignature, err)
}
// Step 4: warm + load authority (GetCode -> getStateObject -> stateAccessList.AccountRead)
st.state.AddAddressToAccessList(authority)
code := st.state.GetCode(authority)
// Step 5: code check (after load)
if len(code) != 0 && !types.IsEIP7702Delegation(code) {
    return authority, ErrAuthorizationDestinationHasCode
}
// Step 6: nonce match (after load)
if have := st.state.GetNonce(authority); have != auth.Nonce {
    return authority, ErrAuthorizationNonceMismatch
}
```

- **Steps 1–3:** Early returns precede `AddAddressToAccessList` and `GetCode`; authority never enters `stateAccessList`. ✓
- **Steps 5–6:** `GetCode(authority)` at line 1157 has already recorded `AccountRead(authority)`; returning `ErrAuthorizationDestinationHasCode` or `ErrAuthorizationNonceMismatch` leaves authority in the BAL with an empty change set. ✓
- **Step 7 (Amsterdam EIP-2780/8037 runtime OOG):** In `applyAuthorization` (`state_transition.go:1188-1232`), if `st.chargeRuntimeGas(cost)` fails it returns `ErrOutOfGasRuntime`, aborting `applyAuthorizations` (`1254-1262`) before loading later authorities. `executeCall` (`912-923`) calls `st.state.RevertToSnapshot(snapshot)` and `st.haltTopFrame(...)` before `chargeCallRecipientEIP2780` (so `tx.to` is never loaded; `Prepare` at `statedb.go:1581-1584` only warms `dst` in `accessList` without calling `getStateObject`). Already-loaded authorities remain in `stateAccessList` with reverted (empty) change sets. ✓
- **Success:** `recordAccessListChanges` (`statedb.go:877-906`) compares post-tx balance, nonce, and code against pre-tx snapshots (`!bytes.Equal(code, state.code)`), omitting net-zero code changes; delegation target is never loaded. ✓

### besu

**Remediated upstream — 1-vs-5 violation fixed; confirmed spec-aligned on all branches (2026-12-13).**

*Historical (2026-05-09, `26.4.0-27-ga2f3330170`):* Besu previously called `eip7928AccessList.ifPresent(t -> t.addTouchedAccount(authorizer.get()))` at `CodeDelegationProcessor.java:128` inside `processCodeDelegation` on a preemptive path before early validation checks (at minimum `chain_id` mismatch) short-circuited, causing a confirmed 1-vs-5 spec violation (`splits: [besu]`).

*2026-12-13 re-audit (`main-rel-v26.12.0-1-g2e4ba6ee8a`):* `CodeDelegationProcessor.java` has been completely refactored and no longer accepts or touches `Eip7928AccessList`. Instead, `CodeDelegationProcessor.process(worldUpdater, transaction)` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/CodeDelegationProcessor.java:74-217`) returns a `CodeDelegationResult` carrying an ordered `List<AuthorityAccess>` (`CodeDelegationResult.java:42-49`):

```java
// CodeDelegationProcessor.java:108-132
if (!isCodeDelegationValid(codeDelegation)) {          // step 1: chainId, step 2: MAX_NONCE (-1L), step 3a: s > halfCurveOrder
  return;                                              // no AuthorityAccess recorded
}

final Optional<Address> maybeAuthorizer = codeDelegation.authorizer(); // step 3b: recId in {0,1}, r/s in [1,n), ecrecover
if (maybeAuthorizer.isEmpty()) {
  return;                                              // no AuthorityAccess recorded
}

final Address authorizer = maybeAuthorizer.get();
final Optional<Account> maybeExistingAccount =
    Optional.ofNullable(worldUpdater.get(authorizer)); // read-only lookup on deferred delegationUpdater

if (!canSetCodeDelegation(codeDelegation, maybeExistingAccount)) { // steps 5-6: code check & nonce match
  result.addAuthorityAccess(CodeDelegationResult.AuthorityAccess.touchOnly(authorizer));
  return;
}
```

Signature validation in step 3 is airtight across both native JNI and BouncyCastle backends: `CodeDelegationProcessor.java:186` enforces `s <= halfCurveOrder`, `CodeDelegation.java:149-151` rejects `recId < 0 || recId > 1` (covering RLP `y_parity >= 2` including signed-byte values `128..255`), and `AbstractSECP256.isRecoverable` (`AbstractSECP256.java:440, 467-473`, also enforced on JNI at `SECP256K1.java:160`) rejects `r` or `s` outside `[1, n)`. `Account.MAX_NONCE` is `-1L` (unsigned `2^64 - 1`, `Account.java:34`).

BAL recording now runs in `MainnetTransactionProcessor.java`:

- **Amsterdam (`stateGasCalc.isActive()`):** `CodeDelegationProcessor.process` runs against an uncommitted child `delegationUpdater = worldState.updater()` (`MainnetTransactionProcessor.java:334-343`), which does not touch `AccessLocationTracker`. In `chargeTopFrame` (`886-912`), `chargeCodeDelegationAccesses` (`929-955`) replays `delegationAccesses` in transaction order:
  1. Calls `accessList.get().addTouchedAccount(access.authority())` (line 937) for every recovered authority — both `touchOnly` (steps 5–6 failures, all charge flags `false`) and valid authorizations.
  2. Charges `newAccount`, `accountWrite`, and `authBase` (lines 940–952). On the first OOG it returns `false` immediately, so subsequent authorities are never touched, `if (!outOfGas)` (line 894) skips `addTouchedAccount(to)` (line 901) and `chargeTransactionEntry`, and line 534 (`if (deferredDelegationUpdater != null && !prepCharges.halted())`) skips committing `delegationUpdater` — leaving loaded authorities in the BAL with empty change sets and omitting unreached authorities and `tx.to`.
  3. Eager frame-code resolution (`processCodeFromAccount` at line 460–465) passes `Optional.empty()` for `accessLocationTracker` when `stateGasActive` is true (`delegationTargetCode`, line 994), preventing premature BAL touches on `tx.to`'s delegation target.
- **Pre-Amsterdam (`!stateGasCalc.isActive()`):** Lines 348–353 record `addTouchedAccount(access.authority())` only for entries in `codeDelegationResult.authorityAccesses()` — strictly post-ecrecover.
- **Net-zero diffing:** `AccessLocationTracker.createPartialBlockAccessView` (`AccessLocationTracker.java:160-185`) emits `code_changes` only when `codeWasUpdated() && !account.getCodeHash().equals(wrappedAccount.getCodeHash())` (or `account.hasCode()` for newly created accounts), matching EIP-7928.
- **Regression tests added upstream:** `CodeDelegationProcessorTest.shouldRecordNoAccessWhenSignatureValidationFails` (`CodeDelegationProcessorTest.java:425-438`) and `shouldRecordTouchOnlyAccessForRejectedAuthorization` (`408-422`) explicitly assert the step 1–3 vs step 5–6 boundary. ✓

### erigon

**Confirmed spec-aligned on all branches (2026-05-09 and 2026-12-13).**

*Historical (2026-05-09, `v3.0.0-beta1-3695-gdf1a3b2601`):* `execution/protocol/txn_executor.go:810` called `MarkAddressAccess(authority, false)` only after `continue` on ecrecover failure.

*2026-12-13 re-audit (`v3.8.3-1605-gdc2e58c41e`):* In `vendor/erigon/execution/protocol/txn_executor.go:733-849` (`verifyAuthorities`):

```go
// Step 1: chainId check (lines 750-753)
if !auth.ChainID.IsZero() && !auth.ChainID.Eq(chainID) {
    continue
}
// Steps 2 & 3: nonce == math.MaxUint64, yParity <= 1, low-s & r/s bounds, ecrecover
// (execution/types/authorization.go:73-80, 135-160 via RecoverSigner / RecoverSigners)
if err != nil {
    continue
}
authority := accounts.InternAddress(signer)
// Step 4: warm + non-revertable BAL access mark (lines 770-771)
st.state.AddAddressToAccessList(authority)
st.state.MarkAddressAccess(authority, false)
// Step 5: code check (lines 774-788) -> continue if non-empty and not delegated
// Step 6: nonce check (lines 791-798) -> continue if authorityNonce != auth.Nonce
// Step 7: Amsterdam EIP-2780/8037 runtime charges (lines 804-826) -> return vm.ErrRuntimeOutOfGas
```

- **Steps 1–3:** `continue` precedes `MarkAddressAccess`; `RecoverSigner()` (`authorization.go:74-76, 140-159`) checks `Nonce == math.MaxUint64`, `yParity > 1`, `TransactionSignatureIsValid(..., false)` (low-s and `[1, n)` bounds), and `crypto.Ecrecover`. Authority never enters `reads.access`. ✓
- **Steps 5–6:** `MarkAddressAccess(authority, false)` at line 771 has already recorded `authority` in `ts.reads.access` (`execution/state/transaction_state.go:2540-2555`) with `revertable: false`; skipping at lines 786 or 797 leaves an empty-change BAL entry. ✓
- **Step 7 (Amsterdam runtime OOG):** Returning `vm.ErrRuntimeOutOfGas` (lines 806, 810, 822) aborts the loop before later authorities; `txn_executor.go:532-574` skips `handleRuntimeCall` (so `tx.to` is not loaded — `Prepare` at `transaction_state.go:2488-2496` only marks `coinbase`) and calls `st.state.RevertToSnapshot(runtimeSnapshot, vmerr)`, preserving the non-revertable `MarkAddressAccess` entry while rolling back mutations. ✓

### evm2

**Confirmed spec-aligned on all branches (2026-12-13, replacing `revm`).**

*Historical (2026-05-09, `revm v106-84-gab63aab0` / `reth v2.1.0-105-g8ebfaff13`):* `revm`'s `apply_auth_list` (`crates/handler/src/pre_execution.rs:278`) skipped steps 1–3 before `journal.load_account_with_code_mut(authority)?`, and failed-after-load authorities remained in `EvmState` with empty `BalWrites`.

*2026-12-13 re-audit (`evm2 v1.0.0` / `reth v2.12.1-116-g633973fb04`):* `reth` replaced `revm` with `alloy-rs/evm2` and directly consumes `evm2::evm::Bal` (`vendor/reth/crates/ethereum/evm/src/execution.rs:96, 137, 338`; `executor.rs:137-169`).

In `vendor/evm2/crates/evm2/src/ethereum/eip7702.rs:257-289` (`validate_one_auth`):

```rust
let auth_chain_id = authorization.chain_id();
if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) {
    return Ok(None); // Step 1: before load
}
if authorization.nonce() == u64::MAX {
    return Ok(None); // Step 2: before load
}
let Some(authority) = authorization.authority() else {
    return Ok(None); // Step 3: y_parity in {0,1}, s <= SECP256K1N_HALF, ecrecover (lazy_eip7702.rs:275-284)
};
let mut account = host.state.account(&authority)?; // Step 4: inserts into State::accounts (original == present)
account.warm();
...
let delegated_now = !code.is_empty();
if delegated_now && !code.is_eip7702() {
    return Ok(None); // Step 5: after load
}
if authorization.nonce() != authority_nonce {
    return Ok(None); // Step 6: after load
}
```

- **Steps 1–3:** `return Ok(None)` runs before `host.state.account(&authority)?`. `recover_authority` (`lazy_eip7702.rs:275-284`, unit-tested at lines 293–334 against high-s, `y = 2`, `r = 0`, `r = n`, `s = 0`) rejects all invalid signatures cleanly. Authority never enters `State::accounts`. ✓
- **Steps 5–6:** `host.state.account(&authority)?` calls `account_raw_with_skip` (`crates/evm2/src/evm/state/mod.rs:608-659`), inserting `authority` into `State::accounts` with `original == present`. Returning `Ok(None)` at lines 281 or 284 leaves the entry unchanged; at commit, `AccountChanges::visit` (`state/stream.rs:96-107`) invokes `sink.account_read(address, self.current)`, and `BalWriter::account_read` (`bal/list.rs:149-156`) inserts `AccountBal::default()` (empty change lists). ✓
- **Step 7 (Amsterdam EIP-2780/8037 runtime OOG):** `apply_auth_list` (`eip7702.rs:435-452`) returns `Ok(true)` immediately when `accounting.accepted(authority, &auth)` fails, stopping before later authorities are loaded. `execute_prepared_inner` (`145-225`) builds `halted_initial_frame` (188–197, skipping `prepare_initial_frame` so `tx.to` is never loaded — `warm_base_accounts` at `ethereum/mod.rs:472-480` only populates `prewarm_set`, not `State::accounts`) and calls `req.host.state.rollback(runtime_checkpoint, features)` (`state/mod.rs:891-906`), which restores `present = original` in place without evicting loaded entries from `State::accounts`. Loaded authorities therefore emit `account_read` (empty change set). ✓
- **Success:** `AccountInfoBal::update` (`bal/account.rs:220-236`) diffs `original` vs `present` (`original.code_hash != present.code_hash`), omitting unchanged fields; delegation target is never loaded during authorization processing. ✓

### ethrex

**Confirmed spec-aligned on all branches (2026-05-09 and 2026-12-13).**

*Historical (2026-05-09, `v4.0.1-rc.2-740-g1780e4cd5`):* `crates/vm/levm/src/utils.rs:280-364` placed `recorder.record_touched_address(authority_address)` between step 4 and step 5.

*2026-12-13 re-audit (`v33.0.0-149-g7d85e3fe8`):* `eip7702_set_access_code` (`vendor/ethrex/crates/vm/levm/src/utils.rs:885-1109`) retains the exact placement and adds Amsterdam EIP-2780/8037 runtime gas metering:

- **Steps 1–3 (`utils.rs:953-978`):** `chain_id` mismatch (957–959), `nonce == u64::MAX` (963–965), and signature/recovery failure via `eip7702_recover_address_inner` (`664-732`: checks `s ∈ (0, n/2]`, `r ∈ (0, n]` + `crypto.recover_signer` rejecting `r == n`, `y_parity ∈ {0, 1}`) all `continue` before `get_account` and `record_touched_address`. ✓
- **Steps 4–6 (`utils.rs:980-1016`):** Loads `authority_account` (981), adds to `substate.accessed_addresses` (985), calls `recorder.record_touched_address(authority_address)` (1002–1004), and THEN checks `!empty_or_delegated` (1006–1008) and `authority_info.nonce != auth_tuple.nonce` (1014–1016). Failed-after-load authorities remain in BAL with empty change sets. ✓
- **Step 7 (Amsterdam runtime OOG, `utils.rs:1018-1054`):** On OOG from `NEW_ACCOUNT` (1023), `ACCOUNT_WRITE` (1031), or `AUTH_BASE` (1048), calls `self.fail_prepare_region()` (`vm.rs:2371-2386`) and returns `Ok(())` immediately (never reaching later authorities). `fail_prepare_region` invokes `bal_recorder.restore(checkpoint)` (`crates/common/types/block_access_list.rs:1494-1506`), which discards balance/nonce/code mutations while keeping `touched_addresses` intact, and sets `pending_prep_oog = true`. In `hooks/default_hook.rs:988-1009`, `set_bytecode_and_code_address` skips recording both `tx.to` and any delegation target when `vm.pending_prep_oog` is set. ✓

### nethermind

**Confirmed spec-aligned on all branches (2026-05-09 and 2026-12-13).**

*Historical (2026-05-09, `1.14.1-4180-g2b8b649217`):* `TransactionProcessor.cs:428` warmed and loaded the authority post-ecrecover in `IsValidForExecution()`.

*2026-12-13 re-audit (`2.4.0-preview-g73e998f1ba`):* In `vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:869-1025`:

- **Steps 1–3 (`IsValidForExecution`, lines 970–997):** Although `ProcessDelegations` performs pure-crypto `Ecdsa.RecoverAddress(authTuple)` at line 896 (`EthereumEcdsaExtensions.cs:375-379`, no state touch), `IsValidForExecution` rejects `ChainId != 0 && SpecProvider.ChainId != ChainId` (977–981), `Nonce == ulong.MaxValue` (983–987), and `Authority is null || s > SecP256k1Curve.HalfN || V - Signature.VOffset > 1` (989–997) BEFORE `accessTracker.WarmUp` (1005) and BEFORE any `WorldState` call. Authority never enters `TracedAccessWorldState`. ✓
- **Steps 4–6 (`TransactionProcessor.cs:1005-1024`):** Calls `accessTracker.WarmUp(authority)` (1005) and `WorldState.HasCode(authority)` (1007), which calls `WorldState.TryGetAccount` (`AccountStateProviderExtensions.cs:11-12`) → `TracedAccessWorldState.TryGetAccount` (`TracedAccessWorldState.cs:336-340`), unconditionally invoking `AddAccountRead(authority)` even if the account does not exist. Subsequent returns on `!hasDelegation` (1010–1014) or `authNonce != authorizationTuple.Nonce` (1017–1022, after `GetNonce` also calls `AddAccountRead` at `TracedAccessWorldState.cs:271`) leave the authority in `BlockAccessListAtIndex` with an empty change set. ✓
- **Step 7 (Amsterdam EIP-8037 runtime OOG, `TransactionProcessor.cs:465-511, 903-926`):** `ProcessDelegations` returns `false` on the first OOG (`NEW_ACCOUNT` 907, `ACCOUNT_WRITE` 915, `AUTH_BASE` 922), aborting before later authorities are reached. `topFrameOutOfGas = true` sets `loadRecipient = false` (line 486), causing `BuildExecutionEnvironment` (`1474-1482`) to skip warming/loading `tx.To`. `WorldState.Restore(preExecutionSnapshot)` (line 505) calls `BlockAccessListAtIndex.Restore` (`BlockAccessListAtIndex.cs:306-350`), which reverts balance/nonce/code/storage changes in place without evicting entries from `_accountChanges` (line 309 comment), preserving loaded authorities with empty change sets. ✓
- **Success:** `BlockAccessListAtIndex.AddCodeChange` (`BlockAccessListAtIndex.cs:149-175`) tracks `PreTxCode` and clears `CodeChange` if post-tx code equals pre-tx code; delegation target is never loaded during `SetDelegation`. ✓

## Cross-reference table

### 2026-12-13 pins (6-of-6 spec-aligned; historical Besu split remediated)

| Scenario / failure point | Spec (EIP-7928 / EIP-2780) | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Step 1 (`chain_id` mismatch) | not in BAL | ✓ | ✓ *(fixed)* | ✓ | ✓ | ✓ | ✓ |
| Step 2 (`nonce == u64::MAX`) | not in BAL | ✓ | ✓ *(fixed)* | ✓ | ✓ | ✓ | ✓ |
| Step 3 (`ecrecover` / low-s / `y_parity` / `r,s` fail) | not in BAL | ✓ | ✓ *(fixed)* | ✓ | ✓ | ✓ | ✓ |
| Step 5 (non-empty non-delegation code) | in BAL, empty changes | ✓ | ✓ (`touchOnly`) | ✓ | ✓ (`account_read`) | ✓ | ✓ |
| Step 6 (authority nonce mismatch) | in BAL, empty changes | ✓ | ✓ (`touchOnly`) | ✓ | ✓ (`account_read`) | ✓ | ✓ |
| Step 7 (Amsterdam runtime OOG in auth list) | loaded auth in BAL (empty); later auths & `tx.to` not in BAL | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Success (set / update / clear; net-zero code diff) | in BAL with changed fields; target not in BAL | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

### Historical 2026-05-09 pins (for audit trail)

| Failure point | Spec | geth | besu (`26.4.0-27`) | erigon | revm (`v106-84`) | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Step 1 (`chain_id`) | not in BAL | ✓ | **in BAL** (preemptive at `CodeDelegationProcessor.java:128`) | ✓ | ✓ | ✓ | ✓ |
| Step 2 (`nonce == u64::MAX`) | not in BAL | ✓ | **in BAL** | ✓ | ✓ | ✓ | ✓ |
| Step 3 (`ecrecover` fail) | not in BAL | ✓ | **in BAL** | ✓ | ✓ | ✓ | ✓ |
| Step 5 (code) | empty changes in BAL | ✓ | in BAL | ✓ | ✓ (empty `BalWrites`) | ✓ | ✓ |
| Step 6 (nonce mismatch) | empty changes in BAL | ✓ | in BAL | ✓ | ✓ (empty `BalWrites`) | ✓ | ✓ |
| Success | in BAL with nonce+code | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

### Executable F-vectors

- **F1 — `chain_id` mismatch (historical Besu split reproducer / regression check):**
  - *Pre-state:* Amsterdam active, `chain_id = 1`; funded sender `S`, funded EOA authority `X` (nonce `0`, empty code), target `T = 0x...beef`.
  - *Trigger:* Type-4 tx (`gasLimit = 500_000`) with one auth tuple signed by `X` carrying `chain_id = 999`, `address = T`, `nonce = 0`.
  - *Per-client expected outcome (2026-12-13):* All 6 clients skip the auth tuple before load; `X` and `T` are absent from the BAL. (Historical May 2026 Besu included `X` preemptively.)
  - *Divergence claim:* None on 2026-12-13 pins (remediated); historically caused a `block_access_list_hash` mismatch on Besu.
- **F2 — `nonce == u64::MAX` / `ecrecover` failure (steps 2–3 before load):**
  - *Pre-state:* Same as F1.
  - *Trigger:* (a) Auth tuple signed by `X` with `chain_id = 1`, `nonce = 2^64 - 1`; or (b) auth tuple with `r = 0, s = 0, y_parity = 0` (or `s > secp256k1n/2`, or `y_parity = 2`, or `r = secp256k1n`).
  - *Per-client expected outcome (2026-12-13):* All 6 clients skip before load; no extra authority entry in BAL.
  - *Divergence claim:* None on 2026-12-13 pins.
- **F3 — Non-empty non-delegation code (step 5 after load):**
  - *Pre-state:* Authority `X` has nonce `0` and non-delegation bytecode `0x600060005200`.
  - *Trigger:* Type-4 tx with valid auth tuple signed by `X` (`chain_id = 1`, `nonce = 0`, `address = T`).
  - *Per-client expected outcome (2026-12-13):* All 6 clients include `X` in BAL with empty `storage_changes`, `storage_reads`, `balance_changes`, `nonce_changes`, and `code_changes`.
  - *Divergence claim:* None.
- **F4 — Nonce mismatch (step 6 after load):**
  - *Pre-state:* Authority `X` has empty code and nonce `7`.
  - *Trigger:* Type-4 tx with valid auth tuple signed by `X` (`chain_id = 1`, `nonce = 0`, `address = T`).
  - *Per-client expected outcome (2026-12-13):* All 6 clients include `X` in BAL with empty change lists.
  - *Divergence claim:* None.
- **F5 — Success (happy path):**
  - *Pre-state:* Authority `X` has empty code and nonce `0`; `T = 0x...beef` is not called.
  - *Trigger:* Type-4 tx with valid auth tuple signed by `X` (`chain_id = 1`, `nonce = 0`, `address = T`).
  - *Per-client expected outcome (2026-12-13):* All 6 clients include `X` in BAL with `nonce_changes = [(1, 1)]` and `code_changes = [(1, 0xef0100000000000000000000000000000000000000beef)]`; `T` is absent from BAL.
  - *Divergence claim:* None.
- **F6 — Amsterdam EIP-2780/8037 runtime OOG during authorization list (step 7 after load):**
  - *Pre-state:* Amsterdam active (`CPSB = 1530`); funded sender `S`, distinct recipient `R`, funded EOA `X1` (nonce `0`, empty code), unreached EOA `X2` (nonce `0`, empty code).
  - *Trigger:* Type-4 tx to `R` (`value = 0`, empty calldata, `gasLimit = 32_000` > intrinsic `12_000 + 3_000 + 2*7_816 = 30_632`, leaving `1_368` gas < `ACCOUNT_WRITE` `9_000` + `AUTH_BASE` `35_190`) carrying two valid auth tuples `[auth(X1), auth(X2)]`.
  - *Per-client expected outcome (2026-12-13):* All 6 clients include the tx as a valid OOG halt, roll back pre-execution delegations, include `X1` in BAL with an empty change set, and exclude both `X2` and `R` from BAL.
  - *Divergence claim:* None (regression guard for the Glamsterdam runtime-gas boundary).

### Live verification probe (2026-12-13)

The original May 2026 `items/167/probe/check_failed_auth_bal.go` failed to compile unmodified against `go-ethereum v1.17.11-40-gd8087aba2` because geth renamed `types.AddressToDelegation` → `types.AddressToEIP7702Delegation`, changed `StateDB.Finalise(bool)` → `StateDB.Finalise(params.Rules) *bal.ConstructionBlockAccessList` and `StateDB.Commit(uint64, bool, bool)` → `StateDB.Commit(params.Rules, uint64)`, and replaced external `AddTransactionMutations`/`AddAccesses` with integrated `StateDB.stateAccessList` recording.

`items/167/probe/check_failed_auth_bal.go` was updated on 2026-12-13 to drive geth's **real** `core.ApplyMessage` + `StateDB.Finalise(rules)` under Amsterdam across all seven cases (`C1`–`C7`, including `C7` EIP-2780 runtime OOG). Only `geth` was executed live here; the remaining five clients (`besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) are source-code-verified (`status: source-code-reviewed`), with Besu's unit tests (`CodeDelegationProcessorTest`) corroborating the fix at source level.

Exact output from `(cd vendor/go-ethereum && go run ../../items/167/probe/check_failed_auth_bal.go)`:

```text
Setup (Amsterdam, chain_id=1):
  sender     = 0x0000000000000000000000000000000000001111
  recipient  = 0x0000000000000000000000000000000000002222
  authority  = 0x65D08a056c17Ae13370565B04cF77D2AfA1cB9FA
  authority2 = 0x2c7536E3605D9C16a7a3D7b1898e529396a65c23
  target     = 0x000000000000000000000000000000000000bEEF

=== C1: chain_id mismatch (fail step 1, before load) ===
    PASS  tx succeeds (invalid auth tuple skipped)
    PASS  authority NOT in BAL (spec: not loaded → not included)
    PASS  delegation target NOT in BAL

=== C2: nonce overflow (fail step 2, before load) ===
    PASS  tx succeeds (invalid auth tuple skipped)
    PASS  authority NOT in BAL (spec: not loaded → not included)

=== C3: ecrecover failure (fail step 3, before load) ===
    PASS  tx succeeds (invalid auth tuple skipped)
    PASS  authority NOT in BAL (spec: ecrecover never produced authority)

=== C4: code-not-empty (fail step 5, after load) ===
    PASS  tx succeeds (invalid auth tuple skipped)
    PASS  authority IN BAL (spec: loaded → included)
    PASS  authority entry has EMPTY change set
    authority BAL entry: {"address":"0x65d08a056c17ae13370565b04cf77d2afa1cb9fa","storageChanges":[],"storageReads":[],"balanceChanges":[],"nonceChanges":[],"codeChanges":[]}

=== C5: nonce mismatch (fail step 6, after load) ===
    PASS  tx succeeds (invalid auth tuple skipped)
    PASS  authority IN BAL (spec: loaded → included)
    PASS  authority entry has EMPTY change set
    authority BAL entry: {"address":"0x65d08a056c17ae13370565b04cf77d2afa1cb9fa","storageChanges":[],"storageReads":[],"balanceChanges":[],"nonceChanges":[],"codeChanges":[]}

=== C6: success (full auth-applied path) ===
    PASS  tx succeeds
    PASS  authority IN BAL
    PASS  authority entry HAS nonceChanges + codeChanges
    PASS  delegation target NOT in BAL (not executed)
    authority BAL entry: {"address":"0x65d08a056c17ae13370565b04cf77d2afa1cb9fa","storageChanges":[],"storageReads":[],"balanceChanges":[],"nonceChanges":[{"blockAccessIndex":"0x1","postNonce":"0x1"}],"codeChanges":[{"blockAccessIndex":"0x1","newCode":"0xef0100000000000000000000000000000000000000beef"}]}

=== C7: Amsterdam EIP-2780 runtime OOG during auth list ===
    PASS  tx halts with ErrOutOfGas (valid tx, runtime halt)
    PASS  first authority IN BAL (loaded before OOG)
    PASS  first authority has EMPTY change set (delegation rolled back)
    PASS  second authority NOT in BAL (OOG aborted loop before load)
    PASS  tx.To NOT in BAL (halted before recipient load)

Done. Checks: 22  Failures: 0
```

### Historical empirical anchor (2026-05-09)

On `go-ethereum v1.17.2-116-g73944e329`, the original inline-mirror version of `probe/check_failed_auth_bal.go` (mirroring `state_transition.go:740-811` and folding `(accesses, mutations)` into `bal.ConstructionBlockAccessList`) ran 15/15 PASS across C1–C6, witnessing geth's exact spec alignment while Besu (`26.4.0-27-ga2f3330170`) deviated at `CodeDelegationProcessor.java:128`.

## Mainnet reachability

EIP-7702 is mainnet-active since Prague (Pectra); Glamsterdam (EIP-7928 / EIP-2780 / EIP-8037) is not yet mainnet-activated. Historically (May 2026 pins), Besu's preemptive recording would have produced a `block_access_list_hash` consensus fork on Glamsterdam activation on **any** canonical type-4 transaction containing even one auth tuple failing chain-id, nonce-overflow, or signature recovery (hence `impact: mainnet-glamsterdam`, `splits: [besu]`). Following Besu's upstream remediation (`main-rel-v26.12.0-1-g2e4ba6ee8a`), this divergence is closed (`remediated: true`) and no longer splits on mainnet Glamsterdam traffic.

## Conclusion

**Remediated upstream (re-audited 2026-12-13, `status: source-code-reviewed`, `remediated: true`).**

- **Historical May 2026 split (`splits: [besu]`):** Besu (`26.4.0-27-ga2f3330170`) called `eip7928AccessList.addTouchedAccount` preemptively at `CodeDelegationProcessor.java:128`, recording authorities on failed-before-load authorizations in violation of EIP-7928 §"Edge Cases".
- **2026-12-13 resolution (6-of-6 alignment):** Besu (`main-rel-v26.12.0-1-g2e4ba6ee8a`) refactored `CodeDelegationProcessor.java` to decouple BAL recording from authorization parsing, returning early before `AuthorityAccess` creation on all step 1–3 failures (`chain_id`, `MAX_NONCE`, low-s, `recId`, `[1, n)` bounds, `ecrecover`), emitting `AuthorityAccess.touchOnly(authorizer)` on step 5–6 failures, and replaying `addTouchedAccount` in `MainnetTransactionProcessor.chargeCodeDelegationAccesses` so even Amsterdam EIP-2780 runtime OOG preserves loaded authorities and excludes unreached authorities and `tx.to`.
- **Cross-client parity:** `geth` (`v1.17.11-40`), `besu` (`main-rel-v26.12.0-1`), `erigon` (`v3.8.3-1605`), `evm2`/`reth` (`v1.0.0` / `v2.12.1-116`), `ethrex` (`v33.0.0-149`), and `nethermind` (`2.4.0-preview`) all enforce the exact EIP-7928 + EIP-2780 boundary across steps 1–3, steps 5–6, step 7 runtime OOG, and success.
- **Remaining verification:** Live probe passes 22/22 on `geth` (`core.ApplyMessage`); item remains `status: source-code-reviewed` pending optional 6-client differential fuzzing across F1–F6.
