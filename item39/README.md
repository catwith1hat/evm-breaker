---
item: 39
title: EIP-6780 same-tx SELFDESTRUCT on a prefunded future contract address
status: open
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 39. EIP-6780 same-tx SELFDESTRUCT on a prefunded future contract address

**Status: Narrowed candidate — semantics appear aligned, but this is still worth an explicit cross-client test**

Investigated the post-Cancun edge case where an address is funded first, then later in the same or a later transaction becomes a contract address, and that contract immediately executes `SELFDESTRUCT`.

Current picture:
- **reth** has the clearest explicit coverage. `test_selfdestruct_same_tx_preexisting_account_post_dencun` asserts that if the future CREATE address is prefunded, then a contract created at that address and selfdestructed in the same transaction is still considered "created in same tx" and is deleted at end-of-tx.
- **go-ethereum** code aligns with that outcome: `CreateContract(address)` marks the account as `newContract` even if the account already existed with plain ETH balance, and `SelfDestruct6780` destroys whenever `newContract` is true.
- **besu** code also aligns: `ContractCreationProcessor.start()` calls `frame.addCreate(contractAddress)` before initcode runs, `SelfDestructOperation` checks `frame.wasCreatedInTransaction(...)`, and `EVMExecutor` deletes all accounts in `getSelfDestructs()` at the end of execution.
- **ethrex** also appears aligned: `get_tx_callee()` / CREATE paths record the address in `created_accounts`, `SELFDESTRUCT` checks `substate.is_account_created(&to)`, and end-of-tx cleanup in `delete_self_destruct_accounts()` wipes the account.
- **nethermind** follows the same model: `SELFDESTRUCT` checks whether the executing account is in `CreateList`, pushes it to `DestroyList` if so, and `TransactionProcessor` deletes all destroy-list accounts after successful execution.

Why this area is still interesting:
- **reth** has a dedicated regression test for the prefunded-address variant.
- **ethrex** previously had a nearby bug in batch state transitions for "created then selfdestructed" accounts, where a spurious empty account leaf could survive instead of being skipped.
- **besu** and **nethermind** do not appear to have equally explicit regression coverage for the prefunded future-address case.

Concrete transaction shape to test next:
- tx1: send ETH to the future CREATE address
- tx2: deploy initcode that immediately does `ADDRESS SELFDESTRUCT` (or `PUSH20 beneficiary SELFDESTRUCT`) with nonzero value
- inspect after tx2:
  - account existence
  - balance
  - code
  - storage
- then send ETH again to that address and verify it behaves as a plain empty account with no leftover code/storage

This is the best remaining non-arithmetic lead at the moment because it combines:
- subtle state-lifecycle semantics,
- known prior implementation bugs nearby,
- and uneven explicit test coverage across clients.

## Erigon re-audit note

**#39–#40, #48–#49 SELFDESTRUCT EIP-6780** — `instructions.go::opSelfdestruct6780` at ~line 1328. Computes `newContract := IsNewContract(self)`. If `newContract`: `SubBalance(self)` + `AddBalance(beneficiary)` with self-beneficiary guard, then `Selfdestruct(self)`. If not: transfer-only when `self != beneficiary`, no deletion. Same-tx prefunded CREATE + SELFDESTRUCT: `IsNewContract` returns true → balance transferred to beneficiary, account marked for end-of-tx removal. Self-beneficiary variant: balance zeroed (no net self-transfer because same account), marked for removal. Matches geth/besu/nethermind/reth. (Bullet shared with items #40, #48, #49.)
