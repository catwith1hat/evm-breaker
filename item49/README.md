---
item: 49
title: SELFDESTRUCT (EIP-6780) + CREATE in same tx, self-beneficiary
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 49. SELFDESTRUCT (EIP-6780) + CREATE in same tx, self-beneficiary

**Status: Closed — no fork. All 5 clients burn the balance and remove the created account.**

#### Harness (`item49/selfdestruct_self_beneficiary.json`)
Like [item48/README.md](../item48/README.md) but initcode is `0x30ff` = `ADDRESS; SELFDESTRUCT` (self as beneficiary). Pre-state seeds CREATE target with 100 wei. Post-state: account removed, balance burned.

geth empirical: post-state root `0xa4a813f677d0a158f8adc59ecb6bc12574c6ada314aad0064be9a4e8d9a0d49e`. Dump shows only 2 accounts (coinbase + sender); the CREATE target with its 100 wei is gone. Net balance in the universe decreased by 100 wei.

#### Source-level verification of self-beneficiary branch
- **besu** `SelfDestructOperation.java:120-144`: `getOrCreateAccount(beneficiary)` returns the same `MutableAccount` instance as `getMutableAccount(originator)` (same updater, same address). Sequence `decrementBalance(x); incrementBalance(x)` on the same object is a no-op (0→100 intermediate), then line 143 `setBalance(ZERO)` finalizes. `addSelfDestruct(originator)` marks removal.
- **reth/revm** `revm-context-11.0.2/src/journal/inner.rs:506-537`: the `if address != target` guard (line 506) **skips the balance-add to beneficiary** when self-targeted — so beneficiary is never credited. Then `is_created_locally()` is true → mark destroyed + `balance = U256::ZERO`. No extra journaling that would resurrect the balance.
- **nethermind** `EvmInstructions.ControlFlow.cs:229-271`: `createInSameTx` true → `ToBeDestroyed`. Self-inheritor path: line 254 `!inheritorAccountExists` false; line 258 `!inheritor.Equals(executingAccount)` false → **no balance add**. Line 265 `selfdestructOnlyOnSameTx && !createInSameTx && …` false (since createInSameTx=true). Line 271 `SubtractFromBalance(executingAccount, result)` zeroes balance. End-of-tx cleanup removes account.
- **ethrex** `system.rs:598-611`: `vm.transfer(to, beneficiary, balance)` with `to == beneficiary` is a decrement-then-increment on the same account (`gen_db.rs:606-608`) — net zero intermediate + final restoration to 100. Then line 603 `self.balance = U256::zero()` forces 0 regardless of transfer outcome. `add_selfdestruct(to)` marks removal.

**Conclusion**: four clients reach the "burn balance + destroy account" state along cosmetically different paths, but all five land at the same end-of-tx post-state. The earlier worklog concern ("nethermind's `ApplyBalanceChanges` could order differently for self-to-self") is addressed: nethermind's self-inheritor path skips the add entirely, avoiding the concern.

Not a candidate for a forking CTF tx.

## Files

- `selfdestruct_self_beneficiary.json` — EF state test fixture for the self-beneficiary CREATE + SELFDESTRUCT scenario

## Erigon re-audit note

**#39–#40, #48–#49 SELFDESTRUCT EIP-6780** — `instructions.go::opSelfdestruct6780` at ~line 1328. Computes `newContract := IsNewContract(self)`. If `newContract`: `SubBalance(self)` + `AddBalance(beneficiary)` with self-beneficiary guard, then `Selfdestruct(self)`. If not: transfer-only when `self != beneficiary`, no deletion. Same-tx prefunded CREATE + SELFDESTRUCT: `IsNewContract` returns true → balance transferred to beneficiary, account marked for end-of-tx removal. Self-beneficiary variant: balance zeroed (no net self-transfer because same account), marked for removal. Matches geth/besu/nethermind/reth. *(Bullet shared with items #39, #40, #48 — last item in this group.)*
