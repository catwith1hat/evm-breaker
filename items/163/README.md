---
status: final
impact: mainnet-everyone
last_update: 2026-05-09
builds_on: [10, 43, 100, 133, 145, 157]
eips: [EIP-7702, EIP-8037]
splits: [ethrex]
# main_md_summary: ethrex `restore_cache_state` omitted `exists` flag; reverted tx that touched a non-existent address leaked `exists=true` into the per-tx cache, causing a same-block EIP-7702 SetCode tx with that authority to apply the spurious 12500-gas refund (5-vs-1; fixed upstream in ethrex d71b53d68 / v12.0.0-rc.2)
remediated: true
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 163: EIP-7702 cross-tx authority "exists pollution" via reverted touch (ethrex)

## Summary

EIP-7702's intrinsic-gas refund for an authorization tuple
(`PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST = 12500`, item #133)
fires only when the authority address already exists in the trie at
the moment the SetCode tx applies its auth list. EIP-8037 (Amsterdam)
turns the same predicate into a state-gas reservoir credit
(`STATE_GAS_NEW_ACCOUNT`, item #157). Five clients implement the
"exists" predicate by re-reading state at tx start (geth's
`statedb.Exist(authority)` from a freshly-snapshotted state, etc.).

ethrex's LEVM caches account state across transactions in one
block. Through commit `3aaeae948` (audit pin v11.0.0-4), a reverted
prior tx in the same block that touched a previously-non-existent
address `X` would leak `exists = true` into that per-tx cache, even
though the trie correctly omits `X`. A subsequent EIP-7702 SetCode
tx in the same block whose authority is `X` then read `exists =
true` from the polluted cache and applied the 12500-gas refund (or,
on the Amsterdam branch, credited `STATE_GAS_NEW_ACCOUNT`
back to the state-gas reservoir).

This produces a **5-vs-1 receipts/header divergence** at Prague:
ethrex charges tx_2 12500 gas less than the canonical five clients,
which propagates into `cumulativeGasUsed`, the receipts root, the
coinbase balance change, and (transitively) the post-state root.
At Amsterdam, the divergence is a state-gas reservoir miscount of
`STATE_BYTES_PER_NEW_ACCOUNT × cpsb` (= 112 × 1174 = 131488 state
gas under the bal-devnet-3 schedule), which feeds `block.gasUsed`
via the `max(regular, state)` rule (item #157, H6).

The bug was identified and fixed upstream by ethrex commit
`d71b53d68` ("fix(levm): restore exists flag on transaction
revert", merged into `v12.0.0-rc.2` on 2026-05-08), with a
companion regression test in
`test/tests/blockchain/eip7702_revert_authority_tests.rs`
(`reverted_tx_does_not_pollute_eip7702_authority_exists`). Audit
catalogues it post-fix, modelled on the same "remediated upstream"
pattern as items #15 and #127.

## Question

Within a single Prague/Osaka/Amsterdam block, can a prior reverted
transaction that **touched** an address `X` not previously in the
trie cause a subsequent EIP-7702 SetCode transaction whose authority
is `X` to apply the wrong refund / state-gas credit?

  1. Does the underlying state primitive (`Exist(X)` / `account.exists`
     / per-tx cache) correctly reset on tx revert?
  2. If a reverted tx leaves stale `exists = true`, does the
     EIP-7702 auth-list processor re-read the trie or rely on the
     cache?
  3. What is the consensus-visible delta when the bug fires —
     receipts only, state root, header `gasUsed`, or all three?
  4. Is the bug Prague-active (intrinsic refund) or Amsterdam-only
     (state-gas reservoir credit), or both?

## Hypotheses

- **H1.** Five clients (geth, besu, erigon, revm/reth, nethermind)
  compute the EIP-7702 auth refund from a freshly-snapshotted state,
  so a reverted tx in the same block cannot leak into the next tx's
  authority-exists check.
- **H2.** ethrex pre-fix (≤ v11.0.0-4-g3aaeae948) leaks
  `exists = true` from a reverted tx's `mark_modified`-driven cache
  flip; the LEVM `restore_cache_state` only restored
  `info`/`status`/`has_storage` from the call-frame backup, dropping
  `exists`.
- **H3.** The leak is consensus-visible: tx_2 in scenario B (with a
  preceding revert-touch tx) applies the 12500 refund (Prague) or
  `STATE_GAS_NEW_ACCOUNT` reservoir credit (Amsterdam) that scenario
  A (no revert-touch tx) correctly omits.
- **H4.** Mainnet-reachable on Prague (EIP-7702 is mainnet-active);
  attacker controls only the public field of constructing the
  two-tx block.
- **H5.** The fix at `d71b53d68` is correct — restoring the `exists`
  flag on `restore_cache_state` plus reordering the backup-then-mark
  sequence in `VM::get_account_mut` and the SELFDESTRUCT hook.

## Findings

### geth

geth's tx_2 EIP-7702 auth processing reads `sdb.Exist(authority)`
from the live state, which is rolled back by call-frame and tx
snapshots automatically (`core/state/journal.go`). A reverted prior
tx leaves no residue: `RevertToSnapshot` rolls the create-on-touch
journal entry back, and the per-block `Finalise(deleteEmptyObjects =
true)` sweeps any dirty-but-empty entries.

`core/state_processor.go` calls `applyTransaction` for each tx in
order, with each tx getting its own `vm.NewEVM(... blockContext,
txContext, ...)`. The `*StateDB` is shared, but the journal sits on
top of it: a tx-level revert pops the journal back to the
tx-start snapshot, undoing all writes. Authority-exists at tx 2
reads from the post-tx-1 finalised state, which is the genesis
state plus whatever tx 1 actually committed (none, since tx 1
reverted). So `Exist(X) = false` and the refund is 0.

Empirical anchor in `probe/check_cross_tx_exists.go` (driven against
geth's live `state.StateDB`): scenarios A (no preceding revert) and
B (preceding revert-touch + RevertToSnapshot) both yield refund == 0
for a fresh authority X. The negative-control scenario C
(authority X pre-funded in genesis) correctly yields refund == 12500.

### besu

Besu's `WorldUpdater.updater()` chain produces a fresh updater per
tx; reverted tx state never leaves its own updater. The auth refund
in `MainnetTransactionProcessor.processSetCode` reads from the
post-tx-1 committed state via `worldState.get(authority)`, which
returns null for an address never persisted. H1 ✓ for besu.

### erigon

Erigon ports geth's IBS (`IntraBlockState`) journal model. Same
semantics as geth: tx-level revert pops the journal; auth refund
reads `IntraBlockState.Exist(authority)` from the finalised
post-tx-1 state. H1 ✓.

### revm

revm's `JournaledState` uses checkpoints. A tx-level revert pops to
the tx-start checkpoint, reverting create-on-touch entries. The
EIP-7702 auth processor at `crates/handler/src/handler.rs` reads
`Journal::load_account` which consults the checkpointed state.
Reverted tx 1's touch of X is undone before tx 2 runs. H1 ✓.

### ethrex

Below shows the ethrex pre-fix code path (audit pin
`v11.0.0-4-g3aaeae948`); the post-fix patch is described under
"Conclusion".

`crates/vm/levm/src/db/gen_db.rs:534-545` (pre-fix):

```rust
pub fn get_account_mut(&mut self, address: Address) -> Result<&mut LevmAccount, InternalError> {
    let account = self.db.get_account_mut(address)?;
    self.current_call_frame
        .call_frame_backup
        .backup_account_info(address, account)?;
    Ok(account)
}
```

`db.get_account_mut` runs `mark_modified()` which **unconditionally
sets `account.exists = true`**. The backup is then taken from the
already-modified account, so the snapshot it stores has
`exists = true`, not the pre-modification value.

`crates/vm/levm/src/utils.rs:80-87` (pre-fix `restore_cache_state`):

```rust
for (address, account) in callframe_backup.original_accounts_info {
    if let Some(current_account) = db.current_accounts_state.get_mut(&address) {
        current_account.info = account.info;
        current_account.status = account.status;
        current_account.has_storage = account.has_storage;
        // exists NOT restored
    }
}
```

Even if the backup *had* held the pre-modification `exists`,
restore would have dropped it on the floor. Compounded: any
tx revert leaves `exists = true` for every previously-non-existent
address that was touched by the reverted tx, until the per-block
cache is dropped.

`crates/vm/levm/src/utils.rs:280-364` `eip7702_set_access_code` reads
`authority_account.exists` directly from the per-tx cache and applies
the refund / state-gas credit accordingly. H2 ✓.

### nethermind

`Nethermind.State.WorldState.HasStateForRoot` plus tx-level commit
boundaries reset between txs. The auth refund in
`Evm.TransactionProcessing` calls `worldState.AccountExists(authority)`
which reads the finalised tx-1 state. H1 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex pre-fix | ethrex post-fix | nethermind |
|---|---|---|---|---|---|---|---|
| Tx-revert rollback of touched-but-fresh address | ✓ snapshot pop | ✓ updater drop | ✓ IBS journal | ✓ checkpoint pop | ✗ `exists` leaks | ✓ `exists` restored | ✓ commit boundary |
| Auth-exists predicate source | live `StateDB` | committed worldstate | live IBS | live `JournaledState` | per-tx cache (polluted) | per-tx cache (correct) | `WorldState` |
| `restore_cache_state` covers `exists` | n/a | n/a | n/a | n/a | **NO** | **YES** (`utils.rs:85`) | n/a |
| Bug fires on Prague | n/a | n/a | n/a | n/a | refund=12500 spurious | none | n/a |
| Bug fires on Amsterdam | n/a | n/a | n/a | n/a | `STATE_GAS_NEW_ACCOUNT` spurious credit | none | n/a |

## Empirical tests

### Probe: geth state-level (`probe/check_cross_tx_exists.go`)

Models the scenario directly against geth's live `*state.StateDB`:

- **A (control)**: pre-state has only the sender; authority X is
  fresh. Apply EIP-7702 auth tuple → expect refund = 0.
- **B (bug surface)**: simulate tx 1 by `AddBalance(X, 1)` inside
  a snapshot, then `RevertToSnapshot`. Verify
  `sdb.Exist(X) == false` post-revert. Apply EIP-7702 auth tuple
  → expect refund = 0 (must equal A).
- **C (negative control)**: pre-fund X in genesis. Apply EIP-7702
  auth tuple → expect refund = 12500.

Empirical run against go-ethereum `v1.17.2-107`:

```
$ cd vendor/go-ethereum && go run ../../items/163/probe/check_cross_tx_exists.go
[A] control: only EIP-7702 tx; authority X is fresh → refund == 0
  PASS  pre-A: sdb.Exist(X) == false (fresh authority)
  PASS  A: applyAuthInline ok (got <nil>)
  PASS  A: refund == 0 (got 0) — fresh authority, no refund
  PASS  A: authority.nonce == 1 post-auth (got 1)

[B] bug surface: preceding revert-touch tx ran on X → still no refund
  PASS  pre-B: sdb.Exist(X) == false (fresh authority)
  PASS  B mid-tx-1: sdb.Exist(X) == true (touched via AddBalance)
  PASS  B post-tx-1-revert: sdb.Exist(X) == false (RevertToSnapshot rolled back the touch)
  PASS  B post-tx-1-revert: sdb.GetBalance(X) == 0 (got 0)
  PASS  B post-Finalise: sdb.Exist(X) still false
  PASS  B: applyAuthInline ok (got <nil>)
  PASS  B: refund == 0 (got 0) — X did not survive revert, no refund

[Cross] A and B must agree on refund (otherwise pre/post-revert state leaks)
  PASS  refundA == refundB (got 0 vs 0) — canonical no-leak property

[C] negative control: X is pre-funded in genesis → refund == 12500
  PASS  pre-C: sdb.Exist(X) == true (pre-funded)
  PASS  C: applyAuthInline ok (got <nil>)
  PASS  C: refund == 12500 (got 12500) — authority pre-existed

Done. Checks: 15  Failures: 0
```

### Harness: full t8n at the block level (`fixture/run_t8n.py`)

Drives `geth-evm t8n` with the realistic scenario:

- Sender `0x65d0…b9fa`, helper deployed at `0x…ff`, fresh authority
  `X = 0x5050…3c9c` (NOT in pre-alloc).
- **Scenario A**: Block contains only tx_2 (EIP-7702 SetCode, auth
  tuple authorising X → `0x…c0de`).
- **Scenario B**: Block contains tx_1 (sender → helper, calldata =
  X; helper does `CALL X 1 wei; REVERT`) followed by tx_2.

Empirical run against go-ethereum `v1.17.2-107` (Prague fork):

```
$ python3 items/163/fixture/run_t8n.py
Sender:    0x65d08a056c17ae13370565b04cf77d2afa1cb9fa
Helper:    0x00000000000000000000000000000000000000ff
Authority: 0x5050a4f4b3f9338c3472dcc01a87c76a144b3c9c  (must be absent from pre-state)

[A] Block contains only tx_2 (EIP-7702). Expected: full 25k auth cost,
    no refund — authority X is fresh.
    gas_a =    66502  (cumulativeGasUsed of tx_2)

[B] Block contains tx_1 (revert-touch via helper) followed by tx_2.
    tx_1 must revert at the top level. tx_2's gas must equal scenario A.
    tx_1 status = 0x0 (revert)
    gas_b_tx1 =    55700  (revert-touch helper)
    gas_b_tx2 =    66502  (EIP-7702 SetCode after the revert)

[Post-state] authority X in scenario A post-alloc: True
[Post-state] authority X in scenario B post-alloc: True

[C] positive control: tx_1 funds X (succeeds); tx_2 SEES X exist → refund DOES fire.
    tx_1 status = 0x1 (expected SUCCESS = 0x1)
    gas_c_tx1 =    21000  (plain transfer that touches X)
    gas_c_tx2 =    54002  (EIP-7702; refund fires because X exists)

[Cross]  diff_AB = gas_b_tx2 - gas_a = 0  (ethrex pre-fix bug surface)
         (canonical: 0; ethrex pre-fix would be -12500 = -REFUND_AUTH_PER_EXISTING_ACCOUNT)
[Cross]  diff_AC = gas_c_tx2 - gas_a = -12500  (positive control)
         (expected -12500: legitimate refund fires when X really pre-exists)
  PASS  scenario A executed (tx_2 alone)
  PASS  scenario B tx_1 reverted (status 0x0)
  PASS  gas_b_tx2 == gas_a (both 66502) — bug surface produces ZERO delta on geth
  PASS  scenario C tx_1 succeeded (status 0x1)
  PASS  gas_c_tx2 == gas_a - 12500 (got 12500; positive control: refund fires)
  PASS  authority X delegated in scenario A post-state
  PASS  authority X delegated in scenario B post-state

Done. Failures: 0
```

The harness deploys a memory-expansion gas-burner at `0x…aa` so that
tx_2 consumes ≈ 66.5k gas (intrinsic 46k + body ≈ 20.5k). With
`gasUsed > 5 × 12500 = 62500`, the EIP-3529 refund cap (gasUsed/5)
no longer truncates the 12500 auth refund, so the bug's full delta
is observable at the receipt level. Without the gas-burner, tx_2
only spent 46k gas, the cap pinned the refund at ≈ 9200, and the
divergence would have been data-dependent — the burner makes it
clean and reproducible.

The harness has three scenarios:

  * **A** is the no-preceding-tx control (gas_a = 66502).
  * **B** is the bug surface — a preceding revert-touch tx. On
    geth (canonical), gas_b_tx2 = gas_a; pre-fix ethrex would
    have produced gas_b_tx2 = gas_a − 12500 = 54002, leaking the
    refund.
  * **C** is the positive control — a preceding *successful* tx
    that legitimately funds X. Here the refund fires by spec
    (gas_c_tx2 = 54002 = gas_a − 12500). C calibrates the size
    of the divergence we'd observe in B if the bug fired.

In other words, **scenario B should look like scenario A on a
correct implementation, and like scenario C on the buggy one**.
The geth t8n run yields B == A (correct). Run against
`vendor/ethrex` HEAD = `d71b53d68` (post-fix), the upstream
regression test
`reverted_tx_does_not_pollute_eip7702_authority_exists` in
`test/tests/blockchain/eip7702_revert_authority_tests.rs` exercises
the equivalent two-scenario gas-equivalence assertion at
`scenario_with_revert == scenario_alone`, and passes only with the
restored `exists` flag.

### Reproduction recipe

```bash
# 1. Build geth's evm tool.
cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm

# 2. Run the StateDB-level probe.
go run ../../items/163/probe/check_cross_tx_exists.go

# 3. Run the t8n harness (Python; needs eth_account, eth_keys, rlp).
python3 items/163/fixture/run_t8n.py /tmp/geth-evm

# 4. Verify the upstream regression test against the post-fix tree.
cd vendor/ethrex
cargo test -p ethrex-blockchain --test '*' \
    -- reverted_tx_does_not_pollute_eip7702_authority_exists
```

## Mainnet reachability

EIP-7702 is mainnet-active at Prague (Pectra). The bug requires only
that an attacker construct two transactions in a single block:

  1. `tx_1` to any contract that does an inner CALL with non-zero
     value to a fresh address `X` and then top-level reverts. The
     simplest such contract: 22 bytes of bytecode that loads the
     address from calldata, CALLs it with 1 wei, then `REVERT`s.
     Helpers like this are commonplace in production code (any
     refund-rolling-back pattern). The attacker only needs to
     embed the helper's calldata so that `X` is the address whose
     EIP-7702 designator they want to bias the refund for.
  2. `tx_2` is a normal type-4 EIP-7702 SetCode transaction whose
     authority list contains an authorization tuple from `X`'s
     private key. The attacker thus controls `X`'s key.

Both transactions can be sent through the public mempool. ethrex
nodes that built or validated this block pre-fix would credit a
spurious 12500 gas refund on the EIP-7702 tx, charging the sender
12500 less than the other five clients and paying the coinbase
12500 less. Receipts root and post-state root diverge between
ethrex and the canonical five.

The gas-cost split is small (12500 of 30M block gas, ≈ 0.04%) but
**consensus-deterministic**: the receipts trie, the
`cumulativeGasUsed` in tx_2's receipt, and the post-state root all
diverge bit-for-bit. Once the fork is established, every subsequent
block builds on incompatible state roots — full chain-split.

On Amsterdam (EIP-8037 active), the same bug instead leaks
`STATE_GAS_NEW_ACCOUNT = STATE_BYTES_PER_NEW_ACCOUNT (112) × cpsb
(1174 on bal-devnet-3) = 131,488 state gas` back into the
state-gas reservoir, distorting `block_gas_used = max(sum_regular,
sum_state)` by up to that amount and producing the same receipts
divergence on the regular-gas side via the spillover machinery
(item #157).

## Conclusion

A real ethrex-only consensus bug at Prague (mainnet) and Amsterdam
(future fork). LEVM's `restore_cache_state` did not restore
`account.exists` on tx-revert, and `mark_modified` unconditionally
flipped it to true on touch, so a reverted tx leaked `exists` into
the per-tx cache and biased the EIP-7702 / EIP-8037 authority
refund. Mainnet-reachable on Prague via two trivially-craftable
public-mempool transactions; consensus-visible on receipts root,
post-state root, `cumulativeGasUsed`, and coinbase balance.

**Remediated upstream** in ethrex `d71b53d68` (PR landed in
`v12.0.0-rc.2`, 2026-05-08), with regression coverage at
`test/tests/blockchain/eip7702_revert_authority_tests.rs`. The
fix:

  1. Reorders `VM::get_account_mut` (`gen_db.rs:534-544`) and the
     SELFDESTRUCT hook (`hooks/default_hook.rs:362-370`) so the
     account-info backup is taken via the immutable `db.get_account`
     **before** `db.get_account_mut` flips `exists = true`.
  2. Restores `current_account.exists = account.exists` in
     `restore_cache_state` (`utils.rs:85`).

Verified locally against ethrex HEAD `d71b53d68`: the offending
predicate sources (`gen_db.rs:386-387, 488-489`,
`backends/levm/mod.rs:690`) for items #52 / #60 / #96 are
unaffected by this fix and remain open; the ethrex `_v12_0_0_rc_2`
checkout passes the upstream regression test
`reverted_tx_does_not_pollute_eip7702_authority_exists`.
