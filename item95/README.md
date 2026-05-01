# Item #95 — `tx.to` == SELFDESTRUCT'd contract in same block (S8.7)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.

**Builds on:** items #88 (S2.2 SELFDESTRUCT(self) burn semantics), #81 (S2.1
`created_in_tx` set across nested reverts).

## Question

Composition surface across the EIP-6780 / Cancun spec:

- Pre-Cancun: SELFDESTRUCT always destroys (clears code, balance, account).
- Post-Cancun (EIP-6780): SELFDESTRUCT destroys only if the account was
  *created in the current transaction*. Otherwise, only the balance is
  transferred to the beneficiary; the code, storage, and account remain.

The S8.7 surface: contract X exists at block N (deployed in some prior block).
Block N+1 contains:
- Tx 1: calls SELFDESTRUCT on X (where X is *not* same-tx-created from
  tx 1's perspective). Per spec, X's balance transfers to beneficiary; X's
  code/storage/account remain.
- Tx 2: calls X (`tx.to = X`). Per spec, X's code is still executable; X's
  balance is now 0 (transferred away in tx 1); subsequent state changes
  proceed normally.

The audit verifies that every client correctly:

1. **Does not** mark X for deletion in tx 1's SELFDESTRUCT (since X is
   non-same-tx-created).
2. **Does** transfer X's balance to the beneficiary, leaving X with
   balance = 0.
3. **Does** preserve X's code/account/storage at the end of tx 1.
4. **Does** allow tx 2 to call X normally, seeing the post-transfer state
   (code intact, balance 0).
5. **Resets the "created in current tx" flag** between txs, so X is not
   incorrectly perceived as same-tx-created in tx 2.

A divergence here would mean a real consensus split: subsequent calls to X
behaving differently across clients (some seeing intact contract, others
seeing empty account).

## Hypotheses

- **H1 (deletion mark conditional on same-tx-created).** Each client's
  selfdestruct queue / state-object-flag is set ONLY when the account was
  created in the current tx. Non-same-tx SELFDESTRUCT must NOT mark for
  deletion.
- **H2 (balance transfer correctness).** Non-same-tx SELFDESTRUCT correctly
  transfers balance from X to beneficiary, leaving X with balance = 0.
- **H3 (Finalise/commit between txs preserves X).** When the
  end-of-tx finalize runs, X (without deletion mark) survives and its code
  remains accessible.
- **H4 (tx-2 call succeeds).** Tx 2's `CALL X` finds X's code intact and
  executes it normally with balance 0.
- **H5 (created-in-tx flag reset).** The "created_in_tx" flag (geth
  `newContract`, revm `created_locally`, nethermind `CreateList`, etc.)
  is reset at tx boundaries, so X is correctly perceived as "non-same-tx-
  created" in tx 2.
- **H6 (no carryover across blocks).** The per-tx and per-block state is
  fully isolated. A SELFDESTRUCT in block N does not affect a CALL in
  block N+1.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via independent
per-tx / per-state-object flag-reset mechanisms.

### H1 — deletion mark conditional on same-tx-created

Per item #88's audit, each client gates the deletion-marker on
"created in current tx":

- **revm** (`crates/context/src/journal/inner.rs:664-672`): only pushes to
  `selfdestructed_addresses` and calls `mark_selfdestructed_locally()`
  when `acc.is_created_locally() == true`.
- **geth** (`core/vm/instructions.go:924`): only calls
  `evm.StateDB.SelfDestruct(this)` when `newContract == true`.
- **erigon** (`execution/vm/instructions.go:1344-1349`): only calls
  `ibs.Selfdestruct(self)` when `newContract == true`.
- **besu** (`evm/src/main/java/.../operation/SelfDestructOperation.java:141-144`):
  only calls `frame.addSelfDestruct(...)` and `setBalance(Wei.ZERO)` when
  `willBeDestroyed == true`.
- **nethermind** (`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:232`):
  only calls `vmState.AccessTracker.ToBeDestroyed(executingAccount)` when
  `!selfdestructOnlyOnSameTx || createInSameTx`.
- **ethrex** (`crates/vm/levm/src/opcode_handlers/system.rs:601-611`):
  only calls `vm.substate.add_selfdestruct(to)` when
  `vm.substate.is_account_created(&to) == true`.

For non-same-tx SELFDESTRUCT, **none** of these queues / flags fire. ✓ H1.

### H2 — balance transfer correctness

Per item #88, all six clients correctly transfer X's balance to beneficiary
in the non-same-tx case:

- **revm** (`journal/inner.rs:643-647 + 691`): transfer balance to target,
  zero out source balance. Final source = 0, target += balance.
- **geth** (`core/vm/instructions.go:933-936`): SubBalance + AddBalance.
  Same result.
- **erigon** (`execution/vm/instructions.go:1353-1356`): same as geth.
- **besu** (`SelfDestructOperation.java:128-129`): always
  decrementBalance(originator) + incrementBalance(beneficiary).
- **nethermind** (`EvmInstructions.ControlFlow.cs:254-271`): conditional
  AddToBalance to inheritor + SubtractFromBalance from executing.
- **ethrex** (`opcode_handlers/system.rs:598`): `vm.transfer(to, beneficiary,
  balance)`.

All correctly produce: source balance = 0, beneficiary balance += original. ✓ H2.

### H3 — Finalise/commit between txs preserves X

#### geth (`core/state/statedb.go:799-840`)

```go
func (s *StateDB) Finalise(deleteEmptyObjects bool) *bal.StateAccessList {
    for addr := range s.journal.dirties {
        obj, exist := s.stateObjects[addr]
        // ...
        if obj.selfDestructed || (deleteEmptyObjects && obj.empty()) {
            delete(s.stateObjects, obj.address)
            s.markDelete(addr)
            // ...
        } else {
            obj.finalise()
            s.markUpdate(addr)
        }
        // ...
    }
    s.clearJournalAndRefund()
}
```

For non-same-tx SELFDESTRUCT: `obj.selfDestructed = false`. Object NOT
deleted. `obj.empty()` returns false because X has code (`codeHash !=
keccak("")`). Object survives Finalise.

`obj.finalise()` is called (`state_object.go:251-287`) which moves dirty
storage to pending and resets `s.newContract = false` (line 286).

Tx 2 starts with X intact: code present, balance 0, nonce unchanged,
`newContract = false`. ✓ H3 + H5.

#### revm (`journal/inner.rs:900-918`)

When tx 2 cold-loads X:
```rust
account.mark_warm_with_transaction_id(self.transaction_id);
// if it is cold loaded and we have selfdestructed locally it means that
// account was selfdestructed in previous transaction and we need to clear its information and storage.
if account.is_selfdestructed_locally() {
    account.selfdestruct();
    account.unmark_selfdestructed_locally();
}
*account.original_info = account.info.clone();
account.unmark_created_locally();
```

For non-same-tx SELFDESTRUCT, X's `is_selfdestructed_locally()` was never
set (per H1). So the wipe at line 906-908 does NOT trigger. X retains its
code/balance/storage. `unmark_created_locally()` at line 913 ensures
`created_locally = false` in tx 2. ✓ H3 + H5.

#### erigon and besu and nethermind and ethrex

Mirror the same pattern: per-tx flags are reset at tx boundaries; non-same-tx
SELFDESTRUCT'd contracts survive Finalise/commit because they were never
flagged for deletion.

- **erigon**: `IntraBlockState.FinalizeTx` (similar to geth's Finalise).
  Only contracts in the selfdestruct queue are wiped.
- **besu**: `frame.addSelfDestruct` adds to a per-frame queue; only
  same-tx-created contracts are added. Cleanup at end-of-tx.
- **nethermind**: `vmState.AccessTracker.ToBeDestroyed` adds to
  `DestroyList`; processed at end-of-tx. `StackAccessTracker.Clear()`
  (`StackAccessTracker.cs:111-119`) clears `CreateList` between txs.
- **ethrex**: `substate.add_selfdestruct` adds to the per-tx selfdestruct
  list; processed at tx commit. The substate's
  `created_accounts` (which feeds `is_account_created`) is reset between
  txs.

### H4 — tx 2's CALL X succeeds with code intact

After Finalise/commit, X's code is in the world state. Tx 2's CALL X:

1. Loads X cold (since X is fresh in tx 2's access list).
2. Reads X's code via the standard code-loading path (state DB → hash →
   bytecode store).
3. Resolves any 7702 designator (per item #82).
4. Creates a sub-call frame and executes X's code.

All six clients perform this lookup identically. Tx 2's call succeeds with
X's original code, balance 0, nonce unchanged.

### H5 — created-in-tx flag reset between txs

Confirmed in:
- **geth**: `state_object.go:286` `s.newContract = false` in
  `obj.finalise()`. Comment line 283-285: "Revoke the flag at the end of
  the transaction. It finalizes the status of the newly-created object as
  it's no longer eligible for self-destruct by EIP-6780."
- **revm**: `journal/inner.rs:913` `account.unmark_created_locally()` on
  cold-load (transaction_id mismatch).
- **nethermind**: `StackAccessTracker.Clear()` line 117: `CreateList.Clear()`.
- **erigon, besu, ethrex**: similar (per #88's audit, the
  `is_account_created` / `wasCreatedInTransaction` lookups are tx-scoped).

### H6 — no carryover across blocks

State commits between blocks; new block starts with a fresh tx-counter and
freshly-loaded state objects. The `newContract` / `created_locally` flag
is automatically false for any X loaded fresh in block N+1.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 deletion mark conditional | ✓ `is_created_locally()` | ✓ `if newContract` | ✓ `if newContract` | ✓ `willBeDestroyed` | ✓ `createInSameTx` | ✓ `is_account_created(&to)` |
| H2 balance transfer correctness | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 Finalise preserves X | ✓ no wipe (no selfdestruct flag) | ✓ Finalise skip | ✓ FinalizeTx skip | ✓ end-of-tx skip | ✓ DestroyList omits | ✓ substate selfdestruct list omits |
| H4 tx 2 CALL succeeds | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H5 flag reset between txs | ✓ `unmark_created_locally` on cold-load | ✓ `obj.finalise()` clears `newContract` | ✓ FinalizeTx | ✓ end-of-tx clear | ✓ `CreateList.Clear()` | ✓ substate reset |
| H6 no carryover across blocks | ✓ fresh tx_counter | ✓ fresh statedb | ✓ fresh IBS | ✓ fresh frame | ✓ fresh state | ✓ fresh substate |

## Fuzzing vectors

### T1 — Mainline same-block SELFDESTRUCT + CALL

- **T1.1 (canonical: tx 1 SELFDESTRUCT(X), tx 2 CALL X).**
  Pre-state: contract X deployed in block N-1 with code `[STOP]`, balance 1
  ETH, nonce 1.
  Block N tx 1: address E does CALL to a contract that internally does
  `SELFDESTRUCT(beneficiary)` on X (assume X has a public function for
  this — or simulate via a delegatecall pattern).
  Block N tx 2: address F does `CALL X`.
  Expected per spec:
  - End of tx 1: X.balance = 0, X.code = original, X.nonce = 1.
    beneficiary.balance += 1 ETH.
  - In tx 2: CALL X executes X's code (STOP). Returns success-empty.
  - All six clients should agree on the post-block state and on tx 2's
    receipt.

- **T1.2 (tx 1 SELFDESTRUCT(X) with X.code != STOP, tx 2 CALL X with input).**
  X has bytecode `PUSH1 0x42 PUSH1 0x00 RETURN` (returns `0x42`).
  Tx 2 calls X. Expected: returndata = `0x42`. All six agree.

- **T1.3 (tx 1 SELFDESTRUCT-self on X, tx 2 CALL X).**
  Tx 1 calls X.selfdestruct(X) (self-target on non-same-tx, per item #88
  T1.2 → no-op). X.balance unchanged. Tx 2 calls X normally. All six
  agree.

### T2 — Adversarial probes

- **T2.1 (priority — tx 1 SELFDESTRUCT(X) + tx 2 SELFDESTRUCT(X) again).**
  Both txs SELFDESTRUCT X (non-same-tx). Tx 1 transfers balance, tx 2
  transfers 0 (since balance is already 0). Probe verifies: (a) the
  selfdestruct queue is per-tx (tx 1's destruct doesn't carry over), (b)
  tx 2's SELFDESTRUCT also doesn't delete X (non-same-tx).

- **T2.2 (priority — tx 1 deploys X via CREATE2, tx 2 SELFDESTRUCT(X)).**
  Tx 1 deploys X at salt S. Tx 2 SELFDESTRUCT(X). X is same-tx-created
  *for tx 1 only*; from tx 2's perspective, X is non-same-tx (created in
  tx 1, not tx 2). So tx 2's SELFDESTRUCT only transfers balance,
  no deletion.
  **This is the canonical S8.7 case.** Verifies that the
  `newContract`/`created_locally` flag was correctly reset at the end of
  tx 1, so tx 2 sees X as non-same-tx.

- **T2.3 (tx 1 deploys + SELFDESTRUCT-X, tx 2 CALL X).**
  Tx 1: deploy X (CREATE2) + immediate SELFDESTRUCT(X) in same tx (X is
  same-tx-created, gets deleted at end-of-tx).
  Tx 2: CALL X.
  Expected: X is gone (deleted by tx 1). CALL to X is CALL-to-empty-account
  → returns success-empty (or "no code"). All six agree.
  Distinct from T1.x because X actually was deleted.

- **T2.4 (tx 1 SELFDESTRUCT(X) at non-zero gas-price, tx 2 CREATE2 at X).**
  Tx 1 SELFDESTRUCTs X (non-same-tx). X survives. Tx 2 attempts
  CREATE2 at X's address with different bytecode. **Expected: collision**
  because X exists with non-zero `codeHash` and possibly non-zero `nonce`.
  All six should reject the CREATE2 with a collision per EIP-684 / 7610
  rules.
  Builds on item #62 (revm storage-root collision gap). For S8.7, the
  question is whether the collision detection correctly fires given X
  survives tx 1.

- **T2.5 (storage preservation).** Tx 1 SELFDESTRUCT(X) (non-same-tx). X
  has non-empty storage. Tx 2 SLOADs X.slot[0]. Expected: returns the
  pre-tx-1 stored value. Verifies storage is preserved across the
  non-same-tx SELFDESTRUCT.

- **T2.6 (nonce preservation).** Same as T2.5 but for nonce. Tx 2 reads
  X.nonce via `EXTCODEHASH` derivation or by checking CREATE2 collision.
  X.nonce should be unchanged from pre-tx-1.

### T3 — Edge cases

- **T3.1 (tx 1 SELFDESTRUCT(X), tx 2 X CALLs Y).**
  X's code makes a CALL to Y. Verifies that tx 2 can not only call X but
  X's nested calls also work. Standard cascading-call semantics.

- **T3.2 (tx 1 transfers all balance to X via SELFDESTRUCT-Y, tx 2 X
  uses balance).** Y selfdestructs to X (non-same-tx). X's balance is now
  Y's balance. Tx 2 has X spend that balance. Verifies balance accounting
  is correct end-to-end.

- **T3.3 (tx 1 multiple SELFDESTRUCT calls).** Tx 1 calls a contract Z
  whose code does SELFDESTRUCT(X1), SELFDESTRUCT(X2), SELFDESTRUCT(X3) in
  sequence. None are same-tx-created. All three transfer balance to
  beneficiary; none are deleted. Tx 2 calls X1, X2, X3 — all intact.

## Negative controls

- **N1 (tx 1 SELFDESTRUCT(X) where X IS same-tx-created).** Different
  scenario from S8.7. X is deleted at end-of-tx-1. Tx 2's CALL X →
  empty-account behavior. This is the standard EIP-6780 same-tx case
  covered by item #88 / EF tests.

- **N2 (tx 1 normal CALL X, tx 2 normal CALL X).** No SELFDESTRUCT. Both
  txs see X intact. Trivial baseline.

- **N3 (tx 1 SELFDESTRUCT(X) at block N, tx 2 CALL X at block N+1).** No
  same-block constraint. Cross-block scenario. State commits at block
  boundary; X is loaded fresh in block N+1. Same final behavior as
  T1.1 but tests the block-commit boundary.

- **N4 (X has 7702 delegation designator).** X is a 7702-delegated EOA.
  Tx 1 SELFDESTRUCT(X) (where X is non-same-tx). Per EIP-7702, EOAs
  carrying delegation designators have nonce > 0 and "code" = 23-byte
  designator. SELFDESTRUCT on such an account: spec is unclear. Probable:
  treats X as a normal account, transfers balance, leaves designator
  intact. Tx 2 calls X → resolves through designator → executes target's
  code. Cross-cuts items #82, #92.

## Priority fuzz targets

1. **T2.2 (canonical CREATE-then-SELFDESTRUCT-then-CALL across txs)** —
   verifies the `newContract` flag reset between txs. Highest priority
   because a flag-persistence bug would cause tx 2's SELFDESTRUCT to
   incorrectly delete X. Reachability A.

2. **T2.3 (same-tx CREATE+SELFDESTRUCT, then cross-tx CALL)** — verifies
   that same-tx-created + same-tx-SELFDESTRUCT produces a fully-deleted
   contract that subsequent txs see as empty.

3. **T1.1 (basic non-same-tx SELFDESTRUCT + CALL)** — canonical
   verification.

4. **T2.5 / T2.6 (storage and nonce preservation)** — verifies that the
   non-same-tx SELFDESTRUCT preserves all account fields except balance.

## Shared-code risk surface

- **revm and reth**: share `revm-context` Journal, single
  `unmark_created_locally` impl.
- **geth**: `state_object.go:286` `obj.finalise()` reset.
- **erigon**: independent IBS implementation but same lineage as geth.
- **besu**: independent `MutableAccount` and `MessageFrame` machinery.
- **nethermind**: independent via `StackAccessTracker.CreateList`.
- **ethrex**: independent via substate `created_accounts` set.

The "created-in-tx flag is per-tx" property is enforced by independent
mechanisms in each client. Six different patterns; all converge on the
same observable behavior.

## Conclusion

No active divergence found. The S8.7 scenario (tx 2's CALL to an
X-that-was-non-same-tx-SELFDESTRUCT'd-by-tx-1 in same block) is correctly
handled by all six clients:

1. Non-same-tx SELFDESTRUCT does not flag X for deletion in any client.
2. X's code, storage, and nonce are preserved across the tx-1 commit.
3. X's balance is correctly cleared (= 0) and transferred to beneficiary.
4. Tx 2 sees X intact with balance = 0; CALL succeeds normally.
5. The "created-in-tx" flag is reset at every tx boundary in all six
   clients, preventing tx 2 from incorrectly perceiving X as same-tx-
   created.

The audit's value is in confirming that the cross-tx state isolation
correctly composes with EIP-6780's deletion semantics. Six independent
implementations of "per-tx state tracking + per-block commit" all
converge on the spec's intended behavior.

No code changes warranted. Priority fuzz targets T2.2, T2.3, T1.1, T2.5/T2.6
cover the surface adequately.

## Recommendations (out of scope)

1. EF state-test coverage of cross-tx-same-block SELFDESTRUCT + CALL
   compositions is sparse. Existing 6780 tests focus on within-single-tx
   scenarios. A dedicated suite for cross-tx scenarios would catch
   per-tx-flag-reset bugs.

2. The N4 case (SELFDESTRUCT on 7702-delegated EOA, then CALL) is
   technically reachable via 7702 but is an unusual interaction. Worth
   a dedicated audit cross-cutting items #82, #88, #92.
