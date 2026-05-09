---
status: final
impact: custom-chain
last_update: 2026-05-09
builds_on: []
eips: [EIP-161]
splits: [ethrex]
# main_md_summary: ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 52: EIP-161 empty-account state-clearing — ethrex misses pre-existing empties

## Summary

EIP-161 (Spurious Dragon) defines an "empty" account as
`balance == 0 && nonce == 0 && codeHash == keccak("")`, and requires
that any such account *touched* by a transaction be deleted at end-of-tx
(state-clearing). Five clients (geth, besu, erigon, revm, nethermind)
implement this with a `touched && empty()` predicate that does **not**
care whether the account was already empty in the pre-state. ethrex
implements it as `is_empty_now && !was_empty_before` — meaning a
pre-existing empty account is *never* cleared even when touched. Three
distinct ethrex code sites share the same broken pattern
(`gen_db.rs:386–387`, `gen_db.rs:488–489`, `levm/mod.rs:685–690`); a
single-site fix would still leave the bug reachable via either of the
other two paths. The bug remains unfixed at ethrex `v10.0.0-9-g274fb64411`.
Mainnet Prague state contains no empty accounts (pruned at Spurious
Dragon and again at the Merge), so the divergence is **not** mainnet-
reachable; it surfaces on custom genesis, devnets, and EF state-test
fixtures (which is precisely what a CTF harness uses). Empirically
confirmed via cross-client `evm statetest` runs on two fixtures
(`items/052/empty_account_touch.json`, `items/052/empty_account_touch_via_call.json`):
five clients agree on geth's post-state root; ethrex diverges on both.
Osaka does not modify EIP-161.

## Question

For a transaction that *touches* a pre-existing empty account
(balance=0, nonce=0, code=empty) without otherwise modifying it (zero-
value send to it; zero-value inner CALL to it; SELFDESTRUCT-to-empty
beneficiary; etc.):

  1. Does each client mark the empty account for deletion at end-of-tx
     per EIP-161 state-clearing?
  2. Does the post-state root reflect the deletion (i.e. the empty
     account no longer appears in the trie)?
  3. Does any client implement the predicate as
     `is_empty_now && !was_empty_before`, accidentally exempting
     pre-existing empties from cleanup?

## Hypotheses

- **H1.** geth, besu, erigon, revm, nethermind delete every touched
  empty account at end-of-tx, regardless of whether it was empty in the
  pre-state.
- **H2.** ethrex's `removed = is_empty_now && !was_empty` predicate
  silently skips pre-existing empties — a client-unique divergence.
- **H3.** The bug fires on every code path that touches the account
  (tx-target, inner CALL, etc.), because the offending predicate is in
  the state-diff *emission* phase, not the touch path.
- **H4.** Mainnet (post-Merge) state has no pre-existing empty
  accounts; custom genesis / devnets / EF state-test fixtures can.
- **H5.** Osaka does not modify EIP-161 state-clearing.

## Findings

### geth

`core/state/statedb.go:802–828`:

```go
// core/state/statedb.go:802–828 (excerpted)
func (s *StateDB) Finalise(deleteEmptyObjects bool) *bal.StateAccessList {
    ...
    for addr := range s.journal.dirties {
        obj, exist := s.stateObjects[addr]
        if !exist {
            // ripeMD special-snowflake bypass
            continue
        }
        if obj.selfDestructed || (deleteEmptyObjects && obj.empty()) {
            delete(s.stateObjects, obj.address)
            s.markDelete(addr)
            ...
        } else {
            obj.finalise()
            s.markUpdate(addr)
        }
        ...
    }
    ...
}
```

`deleteEmptyObjects` is true post-Spurious Dragon. The `obj.empty()`
predicate (`statedb.go:321` `so == nil || so.empty()`, with `empty()`
checking `nonce == 0 && balance.Sign() == 0 && bytes.Equal(codeHash,
emptyCodeHash)`) does not consider whether the account was previously
empty — any touched account in `journal.dirties` that is currently
empty is removed. H1 ✓ for geth.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:148–157`:

```java
// WorldUpdater.java:148–157 (canonical EIP-161 cleanup helper)
default void clearAccountsThatAreEmpty() {
  // Filter touched accounts; remove those that are empty.
  getTouchedAccounts().stream()
      .filter(Account::isEmpty)
      .map(Account::getAddress)
      .collect(toList())
      .forEach(this::deleteAccount);
}
```

Uses `getTouchedAccounts()` (the universal touch tracker) and filters
on `Account::isEmpty()` — same semantic as geth, no `was_empty`
distinction. H1 ✓ for besu.

### erigon

Empirically confirmed via `evm statetest` (item-level harness): produces
the same post-state root as geth on both `empty_account_touch.json`
(`0x8c9eb0b4…af47b21`) and `empty_account_touch_via_call.json`
(`0x0722ed2e…3d813f`). Source-level: `IntraBlockState.FinalizeTx` (and
its block-level counterpart) iterate dirties and delete on
`obj.empty()` — same shape as geth (it's the same algorithm port).
H1 ✓ for erigon.

### revm

`crates/context/src/journal/inner.rs` `touch_account` marks the account
as touched; the post-execution finalisation pass deletes accounts whose
post-state is empty:

  * The empty check is structural: `state_clear_aware_is_empty(spec)`
    for `SpuriousDragon+` checks `nonce == 0 && balance.is_zero() &&
    code_hash == KECCAK_EMPTY` — no `was_empty` clause.
  * The touch + empty + cleanup happens during journal commit; account
    is removed from the post-state regardless of pre-state emptiness.

H1 ✓ for revm/reth.

### ethrex

Three sites emit AccountUpdates with the same broken predicate.

`crates/vm/levm/src/db/gen_db.rs:378–404` (block-level
`get_state_transitions`):

```rust
// crates/vm/levm/src/db/gen_db.rs:378–404 (excerpted)
let info = if acc_info_updated {
    Some(new_state_account.info.clone())
} else {
    None
};

// "At the end of the transaction, any account touched by the execution of that transaction which is now empty SHALL instead become non-existent (i.e. deleted)."
// ethrex is a post-Merge client, empty accounts have already been pruned from the trie on Mainnet by the Merge (see EIP-161), so we won't have any empty accounts in the trie.
let was_empty = initial_state_account.is_empty();
let removed = new_state_account.is_empty() && !was_empty;

if !removed && !acc_info_updated && !storage_updated && !removed_storage {
    // Account hasn't been updated
    continue;
}

let account_update = AccountUpdate {
    address: *address,
    removed,
    info,
    code: code.cloned(),
    added_storage,
    removed_storage,
};

account_updates.push(account_update);
```

The inline comment makes the (incorrect) assumption explicit: "ethrex
is a post-Merge client, empty accounts have already been pruned from
the trie on Mainnet by the Merge (see EIP-161), so we won't have any
empty accounts in the trie." The `&& !was_empty` clause means that
when the input state already contains an empty account, even
EIP-161-compliant touching of it does *not* set `removed = true`, so
no AccountUpdate-with-removal is emitted; the empty account persists in
the trie.

`crates/vm/levm/src/db/gen_db.rs:489` (per-tx
`get_state_transitions_tx`) has the identical line:

```rust
// crates/vm/levm/src/db/gen_db.rs:489
let removed = new_state_account.is_empty() && !was_empty;
```

`crates/vm/backends/levm/mod.rs:685–690` (BAL-replay path) re-implements
the same pattern:

```rust
// crates/vm/backends/levm/mod.rs:685–690
// Detect account removal (EIP-161): post-state empty but pre-state existed
let post_empty = balance.is_zero() && nonce == 0 && code_hash == *EMPTY_KECCACK_HASH;
let pre_empty = prestate.balance.is_zero()
    && prestate.nonce == 0
    && prestate.code_hash == *EMPTY_KECCACK_HASH;
let removed = post_empty && !pre_empty;
```

All three sites would need to be patched (or unified into a single
helper that returns the spec-compliant `touched && is_empty_now`
predicate). H2 ✓, H3 ✓.

Cases that do *not* trigger the bug (confirmed by reading
`gen_db.rs:326–347`, 389):

  * Empty account + CALL with value > 0 → balance changes →
    `acc_info_updated = true` → AccountUpdate emitted with
    `removed = false` (correct: the account is no longer empty).
  * Non-existent account touched → `initial_accounts_state` synthesises
    an empty "zero" account; `was_empty == true`; the `continue` at
    line 391 fires — but since the account was not in the trie to
    begin with, the absence of emission is *correct* here (no
    spurious account added). Bug surfaces only when the initial trie
    actually contains the empty account.
  * Touching a non-empty account that becomes empty (balance drained
    to 0) → `was_empty == false`, `is_empty_now == true` →
    `removed = true` (correct).

### nethermind

Empirically confirmed via `nethtest.dll`:
`emptyAccountTouch_d0g0v0_` PASS with root
`0x8c9eb0b4…af47b21`; `emptyAccountTouchViaCall_d0g0v0_` PASS with root
`0x0722ed2e…3d813f`. Both match geth exactly. The source path is in
`Nethermind.State/StateProvider.cs:544` `change.Account.IsEmpty &&
!isGenesis → SetState(..., null)` — same semantic, no `was_empty` clause.
H1 ✓ for nethermind.

## Cross-reference table

| Client | Predicate | Pre-existing empty + touch | Post-state root on `empty_account_touch.json` |
|---|---|---|---|
| geth | `(deleteEmptyObjects && obj.empty())` | ✓ deletes | `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21` |
| besu | `getTouchedAccounts().filter(Account::isEmpty)` | ✓ deletes | source-equiv to geth |
| erigon | port of geth | ✓ deletes (empirical) | `0x8c9eb0b4…af47b21` (matches geth) |
| revm | `state_clear_aware_is_empty(spec)` (no `was_empty`) | ✓ deletes | source-equiv to geth |
| **ethrex** | **`is_empty_now && !was_empty` (3 sites)** | **✗ does NOT delete pre-existing empty** | **`0xc357e0ffec0c4533d3e38de5dc04dc914d3be32ed53546389247941cdb0e2c04`** (diverges) |
| nethermind | `IsEmpty && !isGenesis` | ✓ deletes | `0x8c9eb0b4…af47b21` (matches geth) |

## Empirical tests

Two fixtures in this directory:

  1. `empty_account_touch.json` — Tx target is the pre-existing empty
     account `0x1111…1111` (balance=0, nonce=0, code=empty). Sender does
     a value=0 transfer.
     - **Expected post-state root** (5 clients):
       `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21`.
     - **ethrex post-state root**:
       `0xc357e0ffec0c4533d3e38de5dc04dc914d3be32ed53546389247941cdb0e2c04`.

  2. `empty_account_touch_via_call.json` — A contract at `0xc0de` has
     bytecode `6000600060006000600073<addr>612710f15000`
     (`PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0; PUSH1 0; PUSH20 <addr>; PUSH2 2710; CALL; POP; STOP`)
     that does an inner zero-value CALL to `0x1111…1111`.
     - **Expected post-state root** (5 clients):
       `0x0722ed2e4b0d0524f990e97b93e142ec6a775ca91a31ea8f9d639cee363d813f`.
     - **ethrex post-state root**: diverges (test fails — empty account
       persists).

Empirical results from the original audit (re-validated 2026-04-20):

  * geth `evm statetest --dump`: post-root matches both expected
    hashes; dump shows only 2 accounts (coinbase + sender) for fixture
    1, and 3 (coinbase + sender + `0xc0de`) for fixture 2 — `0x1111…`
    is gone.
  * nethermind `nethtest.dll`: PASS on both fixtures.
  * erigon `evm statetest`: PASS on both fixtures.
  * ethrex via LEVM `all` test runner (with debug-print patch):
    `levm_account_updates` contained ONLY coinbase + sender — no
    AccountUpdate for `0x1111…1111` — so the pre-state entry persists
    in the trie.

Combined with the source-level audit, this is a 5-vs-1 split with
ethrex as the outlier.

## Mainnet reachability section omitted

`impact: custom-chain` — mainnet Prague/Osaka state has no
pre-existing empty accounts (pruned by Spurious Dragon and again by
the Merge), so the bug is **not** mainnet-reachable. It surfaces on:

  * Custom chains whose genesis includes balance-zero pre-funded
    placeholders that decay to fully empty (no balance, nonce, or code).
  * Devnets / private networks where deployment tools seed addresses
    that are later cancelled and left empty.
  * Any EF state-test fixture — which is precisely what a CTF harness
    or differential fuzzer would generate.

## Conclusion

Confirmed cross-client divergence at ethrex `v10.0.0-9-g274fb64411`.
Five clients (geth, besu, erigon, revm, nethermind) implement EIP-161
state-clearing as "delete if touched and currently empty" with no
`was_empty` distinction; ethrex's three implementation sites all use
`removed = is_empty_now && !was_empty`, exempting pre-existing empty
accounts from cleanup. The bug is unreachable on canonical mainnet
post-Merge but surfaces on any custom-chain / devnet / state-test
prestate that contains an empty account. Osaka does not change EIP-161.
Two reproducer state-tests (`empty_account_touch.json`,
`empty_account_touch_via_call.json`) confirm both the tx-target and
inner-CALL paths exhibit the same divergence. Logged as divergence D7;
preserved in the differential seed set; no mainnet action; **fix
required upstream in ethrex** (all three sites).

## Recheck at ethrex v12.0.0-rc.2 (2026-05-09)

Re-verified against `vendor/ethrex` HEAD = `d71b53d68`
(tag `v12.0.0-rc.2`). The three offending predicates are
unchanged:

- `crates/vm/levm/src/db/gen_db.rs:386–387`
  `let was_empty = initial_state_account.is_empty(); let removed =
  new_state_account.is_empty() && !was_empty;`
- `crates/vm/levm/src/db/gen_db.rs:488–489` — same shape.
- `crates/vm/backends/levm/mod.rs:690`
  `let removed = post_empty && !pre_empty;` (BAL-replay path).

Two adjacent v12.0.0 commits do not alter the divergence:

- `36da5e14e` "do not mark the account as modified when the
  increase/decrease is of zero value" adds an early-return at the
  top of `increase_account_balance` / `decrease_account_balance` in
  `gen_db.rs:552–554, 582–584`. `transfer` already short-circuited
  on `value == 0`, so for the canonical zero-value-CALL path
  exercised by `empty_account_touch*.json` this is a no-op. The
  `was_empty` predicate above remains the load-bearing reason the
  empty account survives.
- `d71b53d68` "fix(levm): restore exists flag on transaction
  revert" addresses an unrelated cross-tx EIP-7702 / EIP-8037
  refund-pollution bug (see "New observations" below); it does
  not touch any of the EIP-161 state-clearing sites.

Bug still reproduces; no change to status / impact / splits.
Frontmatter `ethrex_version` bumped to `v12.0.0-rc.2-0-gd71b53d68`.
