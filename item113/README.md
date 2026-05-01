# Item #113 — EIP-7702 multi-auth-same-authority "last-valid-wins" semantics

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** items #82, #100, #101, #109, #110, #111. **Prague-active.**

## Question

EIP-7702 spec: an auth list can contain multiple auth tuples for the
same authority. Each must have the next nonce in sequence (N+1, N+2,
...). The code field of the authority is overwritten by the LAST valid
auth's target. Failed auths between valid ones must NOT roll back
prior successful set-code operations.

**Consensus relevance**: a client that processes auth list out of
order, fails to re-read authority state per iteration, or rolls back
on intermediate failure would produce a different code state for the
authority → state-root divergence at reachability A.

## Hypotheses

- **H1**: All six clients iterate auth list in order (forward).
- **H2**: All six re-read authority state freshly per iteration
  (so iter i sees iter i-1's nonce bump).
- **H3**: Failed intermediate auth does NOT roll back prior valid
  auths.
- **H4**: Re-delegation: an authority already carrying a 7702
  designator can be re-delegated by a subsequent auth (not blocked
  by "destination has code" check).

## Findings

H1, H2, H3, H4 satisfied across all six clients.

### H1 — forward order

- revm `pre_execution.rs:228` `for authorization in auth_list`
- geth `state_transition.go:527` `for _, auth := range msg.SetCodeAuthorizations`
- erigon `txn_executor.go:733` `for i, auth := range auths`
- ethrex `utils.rs:287` `for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default()`
- besu/nethermind: similar list iteration (verified in prior items).

All forward iteration. ✓

### H2 — fresh authority state per iteration

- revm `pre_execution.rs:248` `let mut authority_acc = journal.load_account_with_code_mut(authority)?` — fresh load each iteration.
- geth `state_transition.go:633` `code := st.state.GetCode(authority)` and `:637` `have := st.state.GetNonce(authority)` — fresh per call (StateDB is mutated by prior SetNonce/SetCode).
- erigon: similar pattern via IntraBlockState fresh reads.
- ethrex `utils.rs:309` `let authority_account = self.db.get_account(authority_address)?` — fresh per iteration (per item #101).
- besu/nethermind: WorldUpdater pattern returns the most recent state.

✓ All six.

### H3 — no rollback on intermediate failure

- All six clients use `continue` (or equivalent) on auth validation failure. No transaction-level rollback. Prior successful auths' set-code persists.
- E.g., revm line 232/237/243/255/261 all `continue` to next iteration.
- geth `applyAuthorization` returns error, but the loop in `state_transition.go:528-530` ignores errors: "Note errors are ignored, we simply skip invalid authorizations here." — explicit comment.

### H4 — re-delegation allowed

- revm line 252-256: rejects only if code is non-empty AND non-7702. A 7702 designator passes. ✓
- geth line 634: `if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok { reject }`. 7702 designator passes ParseDelegation, so `ok = true`, `!ok = false`, condition false, no reject. ✓
- erigon, besu, nethermind, ethrex: per item #82's audit, all allow re-delegation.

### Concrete sequence

Three sequential auths from same authority A (per #101 T2.1):
- Pre-tx: A.nonce = N.
- Tx-level bump: A.nonce = N+1.
- Auth 1 (chain_id=1, address=T1, nonce=N+1):
  - Validate: matches A.nonce=N+1.
  - Set A.code = designator(T1), bump A.nonce → N+2.
- Auth 2 (chain_id=1, address=T2, nonce=N+2):
  - Re-read A: nonce=N+2, code=designator(T1).
  - Validate: nonce matches. Code is 7702 designator → pass H4.
  - Set A.code = designator(T2), bump A.nonce → N+3.
- Auth 3 (chain_id=1, address=T3, nonce=N+3):
  - Re-read A: nonce=N+3, code=designator(T2).
  - Validate: pass.
  - Set A.code = designator(T3), bump A.nonce → N+4.
- Final: A.code = designator(T3), A.nonce = N+4.

All six produce this exact final state.

### "Skip middle" sequence

Auth list: `[(_, T1, N+1), (_, T2, WRONG), (_, T3, N+2)]`.
- Auth 1: valid. A.code = T1, A.nonce → N+2.
- Auth 2: nonce=WRONG ≠ N+2. Skip. State unchanged.
- Auth 3: nonce=N+2 matches A.nonce=N+2. Valid. A.code = T3, A.nonce → N+3.
- Final: A.code = designator(T3), A.nonce = N+3.

All six produce same state.

## Conclusion

**Hypothesis disconfirmed**. All six clients implement multi-auth-
same-authority correctly:
- Forward iteration.
- Fresh state read per iteration (so each auth sees prior bumps).
- No rollback on intermediate failure.
- Re-delegation allowed (7702 designator counts as "delegated", not "has code").

The natural decomposition (per-iter fresh load + per-iter mutate)
makes the bug class structurally hard to introduce. No divergence.

This audit completes the EIP-7702 auth-processing semantics:
- chain_id == 0 universal (item #100).
- Self-delegation nonce ordering (item #101).
- Empty auth list / CREATE-type-4 (item #109).
- Low-s rule (item #110).
- y_parity ∈ {0,1} (item #111).
- Multi-auth-same-authority last-valid-wins (this item).

## Adjacent untouched Prague-active consensus paths

1. **Receipt cumulativeGasUsed across types** — direct receipts root impact.

2. **Block size limits at Prague** — total RLP-encoded block size cap.

3. **Withdrawal request encoding boundary** — already covered by #107
   (uniform forward; no length validation).

4. **System-call gas accounting** — does the 30M gas budget have any
   per-client variation?

5. **EIP-7702 + MULTICALL / CREATE2 cross-cuts** — already covered by
   #82, #102.
