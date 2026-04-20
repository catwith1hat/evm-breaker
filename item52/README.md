---
item: 52
title: Empty account handling (EIP-161) — CONFIRMED FORK (ethrex)
status: confirmed-forking
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 52. Empty account handling (EIP-161) — **CONFIRMED FORK (ethrex)**

**Status: Forking divergence found**

EIP-161 defines an "empty" account as `balance == 0 && nonce == 0 && codeHash == keccak(empty)`. Post-Spurious Dragon, touching an empty account must delete it at end-of-tx.

Test fixture: `empty_account_touch.json`. Pre-state seeds a fully empty account at `0x1111111111111111111111111111111111111111` (balance=0, nonce=0, code=empty). Tx: simple value=0 transfer from EOA to `0x1111...`.

Per EIP-161, the empty account must be deleted at end-of-tx.

Cross-client source audit of the "touched empty account is removed" path:

| Client | Code path | Behavior |
|---|---|---|
| geth | `statedb.go:741` `deleteEmptyObjects && obj.empty()` | ✓ removes touched + empty account regardless of initial state |
| besu | `WorldUpdater.java:150–153` `getTouchedAccounts().filter(Account::isEmpty).deleteAccount` | ✓ removes touched + empty account |
| reth/revm | `revm-context journal/inner.rs` `touch()` + `state_clear_aware_is_empty()` | ✓ removes touched + empty account |
| nethermind | `StateProvider.cs:544` `change.Account.IsEmpty && !isGenesis → SetState(..., null)`; empirical: root `0x8c9eb0b4…af47b21` (tx-target) and `0x0722ed2e…3d813f` (inner-CALL) both match geth exactly | ✓ removes empty account — same root as geth on both fixtures |
| erigon | `evm statetest` empirical: root `0x8c9eb0b4…af47b21` (tx-target) and `0x0722ed2e…3d813f` (inner-CALL) both match geth exactly | ✓ removes empty account — same root as geth on both fixtures |
| **ethrex** | `crates/vm/levm/src/db/gen_db.rs:386-387` `let removed = new_state_account.is_empty() && !was_empty` | **✗ DOES NOT remove pre-existing empty accounts** |

**Bug mechanism**: ethrex's `!was_empty` guard means if the pre-state already has an empty account (`was_empty=true`), touching it will NEVER mark `removed=true`. The comment at `gen_db.rs:384-385` explains the intent: "ethrex is a post-Merge client, empty accounts have already been pruned from the trie on Mainnet by the Merge (see EIP-161), so we won't have any empty accounts in the trie." The devs *assumed* the input state never contains empty accounts — a fixture that seeds one breaks this invariant, and the corresponding EIP-161 pass becomes a no-op.

**Empirical verification (2026-04-20)**:
- geth via `evm statetest --dump`: post-root `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21`, 2 accounts in dump (coinbase + sender). The 0x1111... account is deleted.
- ethrex via LEVM `all` test runner (with a debug-print patch that was reverted): post-root `0xc357e0ffec0c4533d3e38de5dc04dc914d3be32ed53546389247941cdb0e2c04`. `levm_account_updates` contained ONLY the coinbase and sender — no AccountUpdate for 0x1111... so the pre-state entry persisted in the trie.
- nethermind via `nethtest.dll`: `emptyAccountTouch_d0g0v0_` PASS, root `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21`; `emptyAccountTouchViaCall_d0g0v0_` PASS, root `0x0722ed2e4b0d0524f990e97b93e142ec6a775ca91a31ea8f9d639cee363d813f` — both match geth exactly.
- Roots differ → forking divergence between ethrex and the other 5.

**Real-world trigger path**: mainnet Prague state has no empty accounts (pruned at Spurious Dragon / Merge), so this bug never fires in current production. It would surface in:
1. A custom chain that starts post-Merge but has EIP-161-compliant empty-account quirks in genesis;
2. A fresh devnet / testnet where genesis includes balance-zero pre-funded placeholders (e.g., a deployment tool seeds accounts, later cancels, leaves empty);
3. Any state-test fixture (which is exactly what the CTF harness would use).

Logged as divergence D7. Fixture committed to `empty_account_touch.json`.

**Extended audit (2026-04-20)**:

*Three code sites in ethrex share the same broken pattern* (all compute `removed = is_empty_now && !was_empty_before`):
- `crates/vm/levm/src/db/gen_db.rs:386-387` — `get_state_transitions` (block-level LEVM path)
- `crates/vm/levm/src/db/gen_db.rs:488-489` — `get_state_transitions_tx` (per-tx LEVM path)
- `crates/vm/backends/levm/mod.rs:685-689` — BAL-replay path (`post_empty && !pre_empty`)

All three sites would need to be fixed — a single-site patch would still leave the bug reachable through either of the other two paths.

*Second fixture `empty_account_touch_via_call.json`* confirms the bug generalizes beyond the tx-target case. A contract at `0xc0de` with bytecode `6000600060006000600073<addr>612710f15000` (inner `CALL` to `0x1111...` with value=0, gas=10000) fires the same divergence:
- geth post-root: `0x0722ed2e4b0d0524f990e97b93e142ec6a775ca91a31ea8f9d639cee363d813f` (3 accounts — `0xc0de` contract, coinbase, sender; 0x1111 removed).
- ethrex LEVM: test fails (root mismatch), empty account persists.

The bug is in the state-diff *emission* phase, independent of how the account gets touched during execution (tx target, inner CALL, inner STATICCALL-then-write, SELFDESTRUCT beneficiary when self-inherits into empty target, withdrawals, etc.). Any path that calls `load_account` + `mark_modified` on a pre-existing empty account will be affected.

*Cases that do NOT trigger the bug* (confirmed by reading `gen_db.rs:326-347`, `389`):
- Empty account + CALL with value > 0 → `balance` changes → `acc_info_updated=true` → AccountUpdate emitted with `removed=false` (account is no longer empty, correctly stays in trie).
- Non-existent account touched → `initial_accounts_state` synthesizes an empty "zero" account; `was_empty=true`; same `continue` path — but since the account was not in the trie to begin with, the absence of emission is *correct* here (no spurious account added). Bug surfaces only when the initial trie actually contains the empty account.
- Touching a non-empty account that becomes empty (balance drained to 0) → `was_empty=false`, `is_empty_now=true` → `removed=true` (correct).

## Files

- `empty_account_touch.json` — EF state test; tx-target touch of pre-existing empty account (confirms 5-vs-1 split on post-root)
- `empty_account_touch_via_call.json` — EF state test; inner-CALL touch via contract (confirms bug extends to CALL paths)

## Erigon re-audit note

**#52 Empty account removal (EIP-161)** — confirmed via `erigon/build/bin/evm statetest` on both `item52/empty_account_touch.json` and `item52/empty_account_touch_via_call.json`: post-roots `0x8c9eb0b4…af47b21` and `0x0722ed2e…3d813f`, matching geth and nethermind. Erigon removes the touched empty account at end-of-tx. Part of the 5-way majority against ethrex (D7).
