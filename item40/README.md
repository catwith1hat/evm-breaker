---
item: 40
title: Besu explicit test — prefunded address + same-tx create+selfdestruct
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 40. Besu explicit test: prefunded address + same-tx create+selfdestruct

**Status: No divergence found in Besu**

Turned the narrowed EIP-6780 hypothesis into two concrete Besu tests in `EVMExecutorTest`:
- prefunded future contract address, initcode immediately `SELFDESTRUCT`s to an **external beneficiary**
- prefunded future contract address, initcode immediately `SELFDESTRUCT`s to **itself**

Test setup:
- start from a `SimpleWorld`
- pre-create the future contract address with a nonzero balance and zero nonce/code/storage
- execute a top-level `CONTRACT_CREATION` frame at that address under **Prague**
- commit end-of-tx world state and inspect the resulting account set

Observed behavior:
- **external beneficiary case**: Besu deletes the created contract account and transfers the prefunded balance to the beneficiary
- **self-beneficiary case**: Besu deletes the created contract account and burns the prefunded balance (no balance remains at the address, deployer balance unchanged)

Execution:
- `./gradlew :evm:test --tests org.hyperledger.besu.evm.fluent.EVMExecutorTest.sameTxSelfDestructDeletesPrefundedContractAndTransfersBalance --tests org.hyperledger.besu.evm.fluent.EVMExecutorTest.sameTxSelfDestructToSelfBurnsPrefundedBalanceAndDeletesContract`
- Result: **BUILD SUCCESSFUL**

Conclusion:
- Besu matches the expected post-Cancun semantics for this edge case.
- This weakens the prefunded-address `SELFDESTRUCT` lead substantially. The area is still worth keeping in mind for cross-client confirmation, but it is no longer the strongest active hypothesis.

## Erigon re-audit note

**#39–#40, #48–#49 SELFDESTRUCT EIP-6780** — `instructions.go::opSelfdestruct6780` at ~line 1328. Computes `newContract := IsNewContract(self)`. If `newContract`: `SubBalance(self)` + `AddBalance(beneficiary)` with self-beneficiary guard, then `Selfdestruct(self)`. If not: transfer-only when `self != beneficiary`, no deletion. Same-tx prefunded CREATE + SELFDESTRUCT: `IsNewContract` returns true → balance transferred to beneficiary, account marked for end-of-tx removal. Self-beneficiary variant: balance zeroed (no net self-transfer because same account), marked for removal. Matches geth/besu/nethermind/reth. (Bullet shared with items #39, #48, #49.)
