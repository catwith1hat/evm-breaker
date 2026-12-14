---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [38, 39, 48, 52, 66, 70, 81, 95, 148, 163]
eips: [EIP-158, EIP-161, EIP-1052, EIP-3541, EIP-3607, EIP-6780, EIP-7610, EIP-7702, EIP-7805, EIP-7851, EIP-8037, EIP-8141]
splits: [geth, besu, erigon, reth, ethrex, nethermind]
# main_md_summary: Across seven state/fork-gating surfaces at the 2026-12-13 pins: (S5) ethrex omits `fork >= Prague` on EIP-3607 sender exemption, CALL-family, and top-level `tx.to` 0xef0100 resolution (1-vs-5 custom-chain split); (S1) besu Bonsai `getStorageValueByStorageSlotKey` omits `storageToClear` after `CREATE` clears tombstones (stale read + SLOAD resurrection + EIP-2200 gas corruption), geth MPT errors on EIP-161 empty-with-storage, reth sync/sparse-trie/cache drop storage wipes, ethrex skips pre-existing empty deletions, nethermind `BuildUp` defers EIP-161 commit; (S3) all 6 agree on precompile EXTCODE*, but split on synthetic 0xef0100 at/to precompiles (`ethrex`/`nethermind`/`besu`); (S4) RIPEMD-160 `0x03` nested/edge reverts split besu (2-level), erigon (0-then-1 revert), reth/evm2 (value=1 revert), nethermind (zero-bal SELFDESTRUCT), and ethrex (all); (S2/S6/S7) clean on canonical MPT Prague/Osaka/Amsterdam (with reth ungated `engine_getInclusionListV1` RPC bleed and besu non-finally reset note).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 196: Same-block remove/recreate storage persistence, precompile bytecode inspection, pre-Prague EIP-7702 gating, and early Hegota fork-gating bleed

## Summary

We audited seven historical regression and fork-boundary surfaces across all six production Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) at the 2026-12-13 pins:

1. **S1 — Same-block multi-tx account removal + recreation/funding storage persistence** (`nethermind` #15959/#16777 and `erigon` #25240 verified fixed on canonical validation): All six clients agree on canonical Prague/Osaka/Amsterdam same-tx `CREATE`+`SELFDESTRUCT` (EIP-6780) followed by Tx2 recreation/funding/EIP-7702. However, when a pre-block account holds residual storage (pre-Cancun `SELFDESTRUCT` on a custom chain, or synthetic EIP-161 empty account with storage), five clients split: **`besu`** Bonsai `getStorageValueByStorageSlotKey` omits `storageToClear.contains(address)` after `CREATE`/`CREATE2` wipes `pendingStorageUpdates`, causing a pure `SLOAD` in Tx3 to read stale storage, resurrect it into the state root, and corrupt EIP-2200 gas; **`geth`** MPT `handleDestruction` rejects the block with `"unexpected storage wiping"` post-Cancun; **`reth`** drops wipes in `SynchronousStateRootJob` (`--engine.disable-state-root-task`), `SparseTrieCacheTask` payload building, and `ExecutionCache::insert_state` (`!had_code`); **`ethrex`** never deletes pre-existing empty accounts (`was_empty` guard) and fails to clear `added_storage` in witness `AccountUpdate::merge`; and **`nethermind`** `ExecutionOptions.BuildUp` defers EIP-161 commits until block end. Only **`erigon`** is clean across all paths.
2. **S2 — EIP-7702 `load_account_delegated` `is_empty` contamination:** **6-of-6 clean.** Every client checks emptiness strictly on the delegated EOA (`Account A`), never on an empty delegate target (`Account B`), across `CALL`, `SELFDESTRUCT`, and Amsterdam EIP-8037 `NEW_ACCOUNT` state gas.
3. **S3 — Precompile address holding bytecode & zero-value `CALL` to empty precompile** (`nethermind` #15988, `erigon` #23672 verified fixed): **6-of-6 agree** that `EXTCODESIZE`, `EXTCODECOPY`, and `EXTCODEHASH` read real state bytecode/hash, regular `CALL*` prioritizes the precompile, and zero-value `CALL` to an absent precompile persists nothing. Synthetic-state splits remain when a precompile holds `0xef0100 || target` (**`ethrex`** runs `target` instead of the precompile; **`nethermind`** skips delegation gas/warming), when an EOA delegates to a precompile holding bytecode (**`besu`**, **`nethermind`** return `EMPTY_CODE` per EIP-7702 text vs 4 others running its bytecode), and on pre-existing empty precompiles (**`ethrex`** skips EIP-161 deletion).
4. **S4 — RIPEMD-160 (`0x03`) touch surviving nested reverts** (`nethermind` #13016, `erigon` #22854): On absent `0x03`, 6-of-6 agree. On synthetic pre-existing empty `0x03`, **five clients diverge from `geth`'s reference semantics on specific revert shapes**: **`besu`** drops `0x03` deletion on 2-level nested reverts across all three updater modes; **`erigon`** loses the touch when reverted `CALL(0x03, 0)` is followed by reverted `CALL(0x03, 1)` (`j.dirties` cleared); **`reth`/`evm2`** unconditionally preserves `TOUCHED` on reverted `CALL(0x03, 1)` and OOG `SELFDESTRUCT(0x03)` (1-vs-5 spurious deletion); **`nethermind`** misses reverted zero-balance `SELFDESTRUCT(0x03)`; and **`ethrex`** never deletes pre-existing empty `0x03`.
5. **S5 — Pre-Prague EIP-7702 `0xef0100` designator gating:** **Confirmed 1-vs-5 consensus split in `ethrex`.** While type-4 tx rejection is gated, `ethrex` omits `fork >= Fork::Prague` in `validate_sender` (exempting `0xef0100` senders from EIP-3607), `peek_code_ref_split` / `peek_delegation_cold` (all four `CALL`-family opcodes), and `eip7702_peek_delegation` (top-level `tx.to`), executing delegated bytecode pre-Prague where all five other clients reject the sender or halt on opcode `0xef`. Reachable from clean genesis on any pre-London custom chain (before EIP-3541 banned deploying `0xef*`) or pre-Prague synthetic state (`impact: custom-chain`).
6. **S6 — Mid-block rejected-block world-state / cache reset:** All six isolate consensus failure paths (`besu` Nov 24 `s280` fix verified on all explicit failure paths + `EvmInterruptedException`/`MerkleTrieException`/`StorageException`), with a defensive gap in `besu` because `resetWorldStateOnFailure` sits outside `finally`.
7. **S7 — Early Bogota/Hegota fork-gating bleed:** **Zero consensus-splitting bleed** into standard MPT Prague, Osaka, or Amsterdam across all six clients. Non-consensus / experimental bleeds observed: **`reth`** `engine_getInclusionListV1` lacks a Bogota gate and unconditionally advertises Bogota capabilities; **`geth`** experimental EIP-8297 PBT `trie/pbt/trie.go:477` calls `ParseDelegation(code)` (`isBogota=true`), leaking `0xef0101` into `delegationLeafKey`.

## Question

At the 2026-12-13 execution-client pins, do all six clients agree with the canonical EIP specifications (`vendor/EIPs/EIPS/eip-{158,161,1052,3541,3607,6780,7610,7702,7805,7851,8037,8141}.md`) and with each other across seven regression-prone state and fork-gating surfaces?

1. **(S1)** When Tx1 removes an account (same-tx `CREATE`+`SELFDESTRUCT`, EIP-161 empty deletion, or pre-Cancun `SELFDESTRUCT`) and Tx2/Tx3 in the same block recreate, fund, or EIP-7702-authorize it (optionally reading untouched slots or writing back pre-block values), do flat state, tries, caches, and journals stay consistent?
2. **(S2)** On a value-bearing `CALL` (or `SELFDESTRUCT` / top-level `tx.to`) targeting an EIP-7702 delegated EOA `A` (`0xef0100 || B`) whose delegate `B` is empty, does every client evaluate `is_empty` on `A` (`false`) rather than `B` (`true`), avoiding spurious `25,000` / EIP-8037 `NEW_ACCOUNT` state gas?
3. **(S3)** When a precompile address holds bytecode in state, do `EXTCODESIZE`/`EXTCODECOPY`/`EXTCODEHASH` inspect the stored bytecode while `CALL*` runs the precompile, and does zero-value `CALL` to an empty precompile avoid persisting an empty account?
4. **(S4)** Under EIP-161 (`vendor/EIPs/EIPS/eip-161.md:60-69`), does a touch on RIPEMD-160 (`0x03`) survive arbitrary nested reverts without spuriously firing on non-zero-value reverts or creating an absent `0x03`?
5. **(S5)** Before Prague activates, does every client enforce EIP-3607 against `0xef0100` senders, execute `0xef` as `INVALID` on `CALL*`/`tx.to` to `0xef0100` accounts, and reject type-4 transactions?
6. **(S6)** When a block fails mid-block (gas budget, invalid tx, post-execution/state-root error), do all six clients discard partial mutations before validating a sibling block on the same parent?
7. **(S7)** Are all merged Bogota/Hegota features (EIP-7851, EIP-8483, EIP-8141, EIP-7805, EIP-5920, EIP-8250, EIP-8298, EIP-7906, EIP-8151) sealed off from Prague, Osaka, and Amsterdam?

## Hypotheses

- **H1 (S1 stale-storage resurrection):** At least one client drops a same-block storage-wipe marker when an account is deleted and recreated in the same block, causing stale pre-block slots to leak into reads, state roots, or flat-state caches.
- **H2 (S2 EIP-7702 `is_empty` contamination):** `evm2` or another client overwrites the callee's `is_empty` bit with the delegate target's `is_empty` during `CALL`, wrongly charging `25,000` gas or EIP-8037 `NEW_ACCOUNT` state gas.
- **H3 (S3 precompile bytecode / empty-touch mismatch):** At least one client short-circuits `EXTCODE*` on `isPrecompile`, mishandles synthetic `0xef0100` bytecode at/targeting a precompile, or leaves a zero-value-called empty precompile in state.
- **H4 (S4 RIPEMD-160 revert-edge split):** Client-specific workarounds for mainnet block 2,675,119 diverge on 2-level nested reverts, sequential zero-then-nonzero reverts, reverted value-bearing calls, or reverted zero-balance `SELFDESTRUCT`.
- **H5 (S5 pre-Prague `0xef0100` gating omission):** `ethrex` omits `Fork::Prague` gating when checking `0xef0100` delegation indicators on senders, `CALL`-family opcodes, or `tx.to`.
- **H6 (S6 rejected-block state leakage):** A client reuses a mutated `WorldState` or execution cache across sibling block validation after a mid-block failure.
- **H7 (S7 early Bogota/Hegota bleed):** Merged experimental Hegota/Bogota tx decoders, `0xef0101` delegation parsers, opcodes, or FOCIL hooks leak into Prague, Osaka, or Amsterdam.

## Findings

### geth

- **S1 (Same-block remove/recreate):** Canonical EIP-6780 same-tx `CREATE`+`SELFDESTRUCT` + Tx2 recreate/write-back is clean: `StateDB.Finalise` (`vendor/go-ethereum/core/state/statedb.go:850-859, 939-952`) inserts removed accounts into `s.stateObjectsDestruct[addr]` and marks `wipe = true`; `stateObject.GetCommittedState` (`core/state/state_object.go:202-205`) returns `common.Hash{}` when `addr` is in `stateObjectsDestruct`, preventing DB fallback or write-back elision. **Synthetic-state MPT split:** in `handleDestruction` (`core/state/statedb.go:1318-1323`):
  ```go
  if prev.Root == types.EmptyRootHash { continue }
  if rules.IsCancun { return nil, nil, fmt.Errorf("unexpected storage wiping, %x", addr) }
  ```
  Touching a synthetic pre-state EIP-161 empty account with residual storage causes `Commit` to abort with an error in MPT mode (unlike PBT mode at `:1309-1316`, Erigon, and Nethermind). *(Amsterdam EIP-8246 note: `statedb.go:933-937` recreates non-zero-balance self-destructed objects from `obj.origin` without `stateObjectsDestruct`; safe under EIP-7610.)*
- **S2 (`is_empty`):** Clean. `gasCallIntrinsic` (`core/vm/gas_table.go:425, 450-456`), `stateGasCall8037` (`:628-644`), `makeSelfdestructGasFn` (`core/vm/operations_acl.go:299, 316-318`), `gasSelfdestruct8037And8038` (`gas_table.go:654, 671-674`), and `chargeCallRecipientEIP2780` (`core/state_transition.go:1034`) all evaluate `StateDB.Empty(target)` strictly on Account A prior to delegation resolution.
- **S3 (Precompile bytecode & zero-value call):** `opExtCodeSize`/`opExtCodeCopy`/`opExtCodeHash` (`core/vm/instructions.go:325-400`) read `StateDB` directly with no `isPrecompile` short-circuit; `EVM.Call`/`CallCode`/`DelegateCall`/`StaticCall` (`core/vm/evm.go:295-325, 362, 403, 450`) dispatch `isPrecompile` before `resolveCode`; absent precompiles touched with `value=0` are deleted in `Finalise` (`statedb.go:850-859`). On synthetic `0xef0100` at a precompile, `operations_acl.go:412` still charges delegation gas/warming (matching 5-of-6); on EOA delegating to a precompile holding bytecode, `resolveCode` (`evm.go:717-719`) runs that bytecode (4-vs-2 vs Besu/Nethermind).
- **S4 (RIPEMD-160):** Reference implementation (`core/state/journal.go:279-286, 380-398`; `core/state/state_object.go:485-495`): `touchChange` fires on zero-value `AddBalance` when `s.empty()`, invoking `j.ripemdMagic()` to add an un-journaled `journalMutationKindTouch` count that survives arbitrary nested/sequential reverts. Non-zero `CALL(0x03, 1)` uses `SetBalance` (no `touch()`), and absent `0x03` is skipped at `statedb.go:838-849, 913-924`.
- **S5 (Pre-Prague `0xef0100`):** Clean at consensus: `state_transition.go:605` gates sender exemption on `types.IsEIP7702Delegation(code) && rules.IsPrague`; `evm.go:714, 729` gate `resolveCode`/`resolveCodeHash` on `IsPrague`; `jump_table.go:114-118` installs `enable7702` only at Prague; `state_transition.go:674` rejects type-4 pre-Prague. *(Contained note: `state_transition.go:930` warms a pre-Prague `tx.to` delegation in the per-tx access list without checking `IsPrague`, but `resolveCode` halts immediately on `0xef` so the entry is unobservable; non-consensus `txpool.IsEOA` at `core/txpool/validation.go:228` also omits `IsPrague`.)*
- **S6 (Rejected-block reset):** Clean. Every `ProcessBlock` creates a fresh `StateDB` (`core/blockchain.go:2285-2305, 2415-2428`) and commits only after `Process` and `ValidateState` pass.
- **S7 (Bogota/Hegota bleed):** Clean on MPT Prague/Osaka/Amsterdam. Only types `0x00..0x04` exist (`core/types/transaction.go:48-55`); `ParseDelegationForFork(code, isBogota)` (`core/types/tx_setcode.go:52-57`) gates `0xef0101` at all EVM/state-transition call sites; `SETSELFDELEGATE (0xa7)` (`core/vm/jump_table.go:94-98`) and EIP-8483 (`core/state_processor.go:240-251`) require `rules.IsBogota`; `BogotaTime` is `nil` in mainnet/testnet chainspecs. *(Experimental PBT bleed: `trie/pbt/trie.go:477` calls `types.ParseDelegation(code)`, which hardcodes `isBogota=true`, storing `0xef0101` under `delegationLeafKey` pre-Bogota on EIP-8297 PBT chains. Also `params/forks/forks.go:43-49` vs `params/config.go:837-843, 1048-1057` misorders `BPO3..5` before `Amsterdam` in `eth_config`, not consensus.)*

### besu

- **S1 (Same-block remove/recreate — CONFIRMED BUG in Bonsai):** `PathBasedWorldStateUpdateAccumulator.getPriorStorageValue` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/pathbased/bonsai/worldview/accumulator/PathBasedWorldStateUpdateAccumulator.java:783-785`) checks `if (storageToClear.contains(address)) return UInt256.ZERO;`, **but `getStorageValueByStorageSlotKey` (`:724-758`) omits that check**. Meanwhile, when Tx2 executes `CREATE`/`CREATE2` (`ContractCreationProcessor.java:169` calls `contract.clearStorage()`), `commitUpdatedAccount` (`:639-666`) executes:
  ```java
  if (tracked.getStorageWasCleared()) {
    storageToClear.add(updatedAddress);
    pendingStorageUpdates.clear();
    accountsToUpdate.preload(updatedAddress);
  }
  ...
  if (pendingStorageUpdates.isEmpty()) { storageToUpdate.remove(updatedAddress); }
  ```
  This wipes the `(K -> null)` delete tombstones written by Tx1's deletion (pre-Cancun `SELFDESTRUCT` or EIP-161 empty-with-storage deletion). When Tx3 executes `SLOAD(K)`, `getStorageValueByStorageSlotKey` misses `storageToUpdate`, falls through to pre-block Bonsai DB, returns stale `V1`, and caches `BonsaiValue(V1, V1)` into `storageToUpdate`; at block end `DefaultStateRootCommitter.java:221` (`if (storageCleared || !storageUpdate.getValue().isUnchanged())`) **permanently resurrects `K=V1` into the state root from a read-only `SLOAD`**! On `SSTORE`, `getStorageValue == V1` vs `getPriorStorageValue == 0` corrupts EIP-2200 gas and refunds. Additionally, `ContractCreationProcessor.accountExists` (`:121-124`) lacks EIP-7610's storage-root collision check, and `TrieDisabledStateRootCommitter.java:117-144` never honors `storageToClear`, leaving deleted slots orphaned in flat DB.
- **S2 (`is_empty`):** Clean across EVM v1 and v2 (`SpuriousDragonGasCalculator.java:79-87`, `AbstractCallOperation.java:246-248, 379-387`, `AbstractCallOperationV2.java:245-247, 369-377`, `SelfDestructOperation.java:92-115`, `TopLevelTransactionSupport.java:125-132`).
- **S3 (Precompile bytecode & zero-value call):** `ExtCodeSizeOperation`/`ExtCodeCopyOperation`/`ExtCodeHashOperation` (v1 & v2) read real state bytecode/hash; `MessageCallProcessor.java:119-124` runs precompiles first; `clearAccountsThatAreEmpty()` (`MainnetTransactionProcessor.java:669-671`) clears absent zero-value-called precompiles. On EOA delegating to a precompile holding synthetic bytecode, `CodeDelegationHelper.java:119-121` returns `EMPTY_CODE` (2-vs-4 with Nethermind, matching literal EIP-7702 text).
- **S4 (RIPEMD-160 — CONFIRMED 2-LEVEL NESTED REVERT BUG):** `AbstractMessageProcessor.clearAccumulatedStateBesidesGasAndOutput` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/processor/AbstractMessageProcessor.java:124-154`) iterates `worldUpdater.getTouchedAccounts()`, reverts, calls `worldUpdater.deleteAccount(0x03)`, and commits to the parent updater. In **all three** updater modes — default `StackedUpdater` (`StackedUpdater.java:65-70, 89-93`, where `deleteAccount` moves `0x03` from `updatedAccounts` to `deletedAccounts` and `getTouchedAccounts()` returns only `updatedAccounts`), EVM v2 `TransactionJournalV2` (`TransactionJournalV2.java:290-302`, where `account.exists` becomes `false`), and `JournaledUpdater` (`:89-106`) — the parent's `getTouchedAccounts()` no longer contains `0x03`. When the parent frame then reverts (2-level nested revert or `0x03` OOG + parent revert), `parent.revert()` undoes the deletion and **empty `0x03` survives**.
- **S5 (Pre-Prague `0xef0100`):** Clean across all four sub-surfaces (`MainnetTransactionValidator.java:99-106, 375-381`; `EVM.java:285-287` `followsCodeDelegation()`; `PragueGasCalculator.java:109-128`; `TopLevelTransactionSupport.java:84, 134`).
- **S6 (Rejected-block reset — Nov 24 `s280` verified, residual defensive gap):** Because `PathBasedWorldStateProvider` reuses the single mutable `headWorldState` (`PathBasedWorldState.close()` at `:407-415` is a no-op when `isModifyingHeadWorldState()`), `AbstractBlockProcessor.java:691-695` calls `resetWorldStateOnFailure(worldState)` on all 12 explicit failure returns plus `catch (EvmInterruptedException)` (`:560`) and `catch (MerkleTrieException | StorageException)` (`:566`). However, it is **absent from the `finally` block** (`:568-579`), so any other uncaught `RuntimeException`/`Error` escaping after Tx 1..k would leave `headWorldState.accumulator` dirty for a sibling block.
- **S7 (Bogota/Hegota bleed):** Clean. Only tx types `0x00..0x04` exist; `CodeDelegationHelper.java:40` matches strictly `"ef0100"`; `PayOperation` (EIP-5920) is confined to `FUTURE_EIPS` (`MainnetEVMs.java:1225-1231, 1440-1447`); `InclusionListValidator` (`AbstractBlockProcessor.java:379-390`) receives empty lists and never rejects blocks; `bogotaTime` is empty in all canonical chainspecs.

### erigon

- **S1 (Same-block remove/recreate — #25240 verified clean):** `FinalizedWrites` (`vendor/erigon/execution/state/transaction_state.go:2232-2282`) encodes EIP-161 and self-destruct removals; `VersionMap.AccountLifecycleAt` (`versionmap.go:1310-1387`) and `readCore` (`read_paths.go:473-491, 599-612`) return zero across any same-block destruction or `storageClearedByCreate`; `ApplyWrites` (`rw_v3.go:222-251`) and `SharedDomains.DomainDel` (`db/state/execctx/domain_shared.go:2001-2015`) cascade `DomainDelPrefix(StorageDomain)` before the `len(prevVal) == 0` short-circuit.
- **S2 (`is_empty`):** Clean (`execution/vm/gas_table.go:594-616, 809-825`; `operations_acl.go:318, 333-351, 419`; `execution/protocol/runtime_gas.go:68-76`).
- **S3 (Precompile bytecode & zero-value call — #23672 verified):** `opExtCodeSize`/`opExtCodeCopy`/`opExtCodeHash` (`execution/vm/instructions.go:647-756`) read real `TransactionState` bytecode/hash; `evm.go:332, 407, 449, 515, 571` run precompiles first; `withholdCreatedEmptyAccounts` (`transaction_state.go:2289-2314`) omits absent zero-value-called precompiles while `encodeExistingEmptyRemovals` (`:2232-2282`) deletes pre-existing ones.
- **S4 (RIPEMD-160 — CONFIRMED SEQUENTIAL-REVERT BUG):** `kindTouch.revert` (`vendor/erigon/execution/state/journal.go:415-421`) preserves `BalancePath=0` in `ts.writes` when `je.account == ripemd` (so simple 2-level nested reverts work), **but** `journal.revert` (`journal.go:153-157`) still decrements `j.dirties[0x03]` to 0 and deletes `0x03` from `j.dirties`. If a second subcall in the same tx then executes `CALL(0x03, value=1)` and reverts, `writeHit` (`transaction_state.go:2846-2849`) returns `false` because `0x03` is not in `j.dirties`, `readCore` returns `wasCommited = true`, `kindBalance` is pushed with `flagCommitted`, and reverting `Subcall2` (`journal.go:354-356`) executes **`s.writes.DelBalance(0x03)`**, erasing the surviving touch so `0x03` is **not deleted**.
- **S5 (Pre-Prague `0xef0100`):** Clean across all four sub-surfaces (`txn_executor.go:294-312, 372-376`; `jump_table.go:142-147`; `evm.go:333, 452, 518, 574`; `runtime_gas.go:81-85`; `set_code_tx.go:47-50, 215-217`).
- **S6 (Rejected-block reset):** Clean. `ValidateChain` (`execution/execmodule/exec_module.go:674-744`) allocates fresh `roTx`, `SharedDomains(WithLocalCacheUnwind)`, `BlockOverlay`, and `BlockState`; `ForkValidator` (`fork_validator.go:300-304`) closes/nils `sharedDom` and rolls back `roTx` on rejection.
- **S7 (Bogota/Hegota bleed):** Clean on consensus/admission. `executeFrameTransaction` (`execution/protocol/frame_transaction.go:39-44`), `FrameTransaction.AsMessage` (`:554`), `MakeSigner` (`transaction_signing.go:46, 84, 279`), `TxPool.validateFrame` (`txnprovider/txpool/frame_transactions.go:164-167`), `newBogotaInstructionSet` (`jump_table.go:106-120`), `PrecompiledContractsBogota` (`contracts.go:113, 241-245`, tier-keyed cache), EIP-8298 adoption (`evm.go:813`), and `engine_getInclusionListV1` (`engine_server.go:1598-1601`) all require `IsBogota`; `ParseDelegation` (`set_code_tx.go:448-455`) matches `{0xef, 0x01, 0x00}` only. *(Minor txpool wire note: `pool_txn_parser.go:78, 156, 469` decodes type `0x06` before `validateFrame` rejects it with `TypeNotActivated`.)*

### evm2

`reth` delegates EVM and block execution directly to `vendor/evm2` (`vendor/reth/crates/ethereum/evm/src/executor.rs:1-4, 173-229`).

- **S1 (Same-block remove/recreate — `evm2` clean, 3 Reth trie/cache gaps):** Within `evm2`, `finalize_transaction` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:960-1010`), `CacheDB::commit` / `get_storage` (`evm/db/cache.rs:167-189, 394-410`), `BlockState::commit_account` (`block/state.rs:100-154`, preserving write-back via `wiped_lifetime`), and `to_plain_state` (`bundle_state.rs:587-624`) all propagate `wipe_storage` cleanly. However, in **`reth`**:
  1. **`SynchronousStateRootJob` (`--engine.disable-state-root-task`):** `HashedStorage` (`vendor/reth/crates/trie/common/src/hashed_state.rs:45-67`) has no `wiped` flag; `payload_validator.rs:798-800` calls `HashedPostState::from_bundle_state` without `zero_destroyed_account_storage`, leaving untouched pre-block slots in the storage trie and `HashedStorages` after a same-block wipe/recreate.
  2. **`SparseTrieCacheTask` (`sparse_trie.rs:651-689, 1596-1609`):** Never clears `self.storage[addr]` on account deletion, and `encode_account_leaf_value` (`:1601`) encodes a deleted `None` account with non-empty `storage_root` instead of removing the leaf. Engine validation auto-recovers via serial fallback (`state_root_strategy/mod.rs:1120-1160`), **but payload building (`:983-1019`) lacks a header-root check** and seals a wrong state root.
  3. **`ExecutionCache::insert_state` (`cached_state.rs:1160-1181`):** Skips `self.clear()` when `account.was_destroyed()` and `!had_code`, leaking cached storage of a deleted codeless account into Block N+1.
- **S2 (`is_empty`):** Clean (`vendor/evm2/crates/evm2/src/interpreter/instructions/system.rs:91-130, 564-579`; `evm/mod.rs:2252-2294`; `ethereum/mod.rs:587-600`): `load_acc_and_calc_gas` explicitly uses `account.is_empty_for_new_account_gas` (Account A), not `delegated_account`. *(Legacy `vendor/revm` also carries the #3802 fix at `journal/inner.rs:789-810`.)*
- **S3 (Precompile bytecode & zero-value call):** Clean on `EXTCODE*` (`interpreter/instructions/env.rs:113-143`), precompile precedence (`evm/mod.rs:406-409`: `self.precompiles.contains(&message.call_target)`), and absent zero-value calls (`evm/state/mod.rs:758-762, 969-977`).
- **S4 (RIPEMD-160 — CONFIRMED 1-vs-5 SPURIOUS-DELETION BUG):** In `State::rollback` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:900-910`):
  ```rust
  JournalEntry::AccountChange { address, previous, previous_flags } => {
      if let Some(entry) = self.accounts.get_mut(&address) {
          entry.present = previous;
          let keep_touch = features.contains(EvmFeatures::EIP161)
              && address == Address::with_last_byte(3);
          let kept = if keep_touch { AccountFlags::TOUCHED } else { AccountFlags::empty() };
          entry.flags = (previous_flags - kept) | (entry.flags & kept);
      }
  }
  ```
  Because `State::transfer` (`state/mod.rs:782-787`) sets `AccountFlags::TOUCHED` even for **`value > 0`**, reverting `CALL(0x03, value=1)` (e.g. OOG in `0x03` or parent revert) keeps `TOUCHED` on `0x03` and **deletes pre-existing empty `0x03`** where all five other clients keep it! Worse, `interpreter/instructions/system.rs:564-574` executes `host.selfdestruct` (calling `State::transfer` -> `touch()`) *before* spending the 25,000 new-account gas, so an OOG `SELFDESTRUCT(0x03)` with non-zero balance also spuriously deletes `0x03`.
- **S5 (Pre-Prague `0xef0100`):** Clean across all four sub-surfaces (`version/mod.rs:805-809`; `ethereum/mod.rs:268-277, 441-450, 603-633`; `interpreter/instructions/system.rs:99-113`; `reth` txpool `eth.rs:474, 745`).
- **S6 (Rejected-block reset):** Clean. `CachedStateProvider` runs `LookupOnly` (`payload_validator.rs:695-713`); mid-block errors drop `CacheTaskHandle` (`execution_outcome: None`); post-execution/state-root failures drop `valid_block_tx`, causing `PrewarmCacheTask::save_cache` (`prewarm.rs:485-503`) to clear the cache via `cached.take()` under the mutex before unlocking; unaccepted `SparseTrie` is never republished.
- **S7 (Bogota/Hegota bleed — RPC bleed only):** `evm2` tops out at `SpecId::AMSTERDAM` (`spec_id.rs:10-83`) with zero Bogota opcodes/tx types, and `check_eip7702` (`bytecode/mod.rs:207-250`) strictly requires version `0x00`. In `reth`, `engine_newPayloadV6`/`engine_forkchoiceUpdatedV5` are fork-gated (`payload/primitives/src/lib.rs:253-274`) and `Bogota` is `Never` on canonical chainspecs, **but `engine_getInclusionListV1` (`vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs:494-510`) omits any Bogota fork check** (returning mempool txs on Prague/Osaka/Amsterdam instead of `-38005`), and `capabilities.rs:25-44` unconditionally advertises Bogota methods. *(Non-consensus `0xef0101` quirk: `db-common/src/init.rs:394` and `rpc-eth-types/src/cache/db.rs:193` reject `0xef0101` via `new_raw_checked`; `storage/rpc-provider/src/lib.rs:1062` panics via `new_raw`.)*

### ethrex

- **S1 (Same-block remove/recreate):** Canonical EIP-6780 same-tx `CREATE`+`SELFDESTRUCT` + Tx2 recreate/write-back is clean across `default_hook.rs:557-629`, `gen_db.rs:1235-1244, 1839-1844, 2087-2106, 2243-2335`, streaming merkleizer, `TrieLayer.wiped_storages`, and `FlatStateCache`. **Two gaps:** (1) `gen_db.rs:2142-2148, 2344-2347` computes `let was_empty = initial_state_account.is_empty(); let removed = new_state_account.is_empty() && !was_empty;`, so a synthetic pre-block EIP-161 empty account with residual storage is never deleted and retains stale storage; (2) witness `AccountUpdate::merge` (`vendor/ethrex/crates/common/types/account_update.rs:40-52`) never clears `self.added_storage` when `other.removed || other.removed_storage`, retaining pre-destruction slots across multi-flush witness builds.
- **S2 (`is_empty`):** Clean (`opcode_handlers/system.rs:228-239, 1089-1107`; `hooks/default_hook.rs:206-207, 246-256`): evaluates `account.is_empty()` strictly on Account A before delegation resolution.
- **S3 (Precompile bytecode & zero-value call — 1-vs-5 splits on synthetic state):** `EXTCODE*` (`opcode_handlers/environment.rs:272-413`; `tco_dispatch.rs:1869-1965`) reads real state bytecode/hash, regular bytecode on a precompile yields to the precompile, and absent zero-value-called precompiles are not persisted. **Split 1 (`CALL*` to precompile holding synthetic `0xef0100 || target`):** `opcode_handlers/system.rs:402-408` (and `:583`, `:747`, `:902`):
  ```rust
  let is_precompile = !is_delegation_7702
      && precompiles::is_precompile_with_moves(&code_address, fork, vm.vm_type, ...);
  ```
  `peek_code_ref_split` runs first and sets `is_delegation_7702 = true`, disabling `is_precompile` so `ethrex` executes `target`'s bytecode on subcalls while all five other clients run the precompile! **Split 2:** pre-existing empty precompiles are never deleted (`gen_db.rs:2142-2148`).
- **S4 (RIPEMD-160 — 1-vs-5 split on pre-existing empty `0x03`):** LEVM has no RIPEMD-160 rollback exception (`call_frame.rs:957-969`, `utils.rs:74-89`) and never deletes pre-existing empty accounts (`gen_db.rs:2142-2148`), so empty `0x03` always survives (absent `0x03` remains absent).
- **S5 (Pre-Prague `0xef0100` — CONFIRMED 1-vs-5 CONSENSUS SPLIT):** Type-4 txs ARE properly rejected pre-Prague (`default_hook.rs:834-836`; `blockchain.rs:9527-9531`), **but THREE consensus execution paths omit `fork >= Fork::Prague`**:
  1. **Sender EOA check (`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:143-146, 859-864`; also `l2_hook.rs:657-660` and mempool `blockchain.rs:9606-9633`):**
     ```rust
     pub fn validate_sender(sender_address: Address, code: &[u8]) -> Result<(), VMError> {
         if !code.is_empty() && !code_has_delegation(code)? {
             return Err(TxValidationError::SenderNotEOA(sender_address).into());
         }
         Ok(())
     }
     ```
     Exempts `0xef0100 || target` senders from EIP-3607 on pre-Prague forks!
  2. **`CALL` / `CALLCODE` / `DELEGATECALL` / `STATICCALL` (`vendor/ethrex/crates/vm/levm/src/opcode_handlers/system.rs:41-65, 91-113, 245-256, 485-496, 654-665, 811-822`):** `peek_code_ref_split` -> `peek_delegation_cold` passes `fork` ONLY to `cold_account_access_cost(fork)` (`:62`), never checking `fork >= Fork::Prague`; pre-Prague calls charge delegate access gas, warm `target`, and execute `target`'s code instead of halting on `0xef`.
  3. **Top-level `tx.to` (`default_hook.rs:994-995`; `utils.rs:762-839`):** `eip7702_get_code_opt` -> `eip7702_peek_delegation` likewise never checks `fork >= Fork::Prague`, warming and executing `target` on pre-Prague forks instead of halting on `0xef`.
- **S6 (Rejected-block reset):** Clean (`blockchain.rs:7766-7930`, `gen_db.rs:595-747`): fresh `GeneralizedDatabase`/`CachingDatabase`/`MerkleScheduler` per block; `store_block_updates` and `flat_state.enqueue_internal` execute only after `validate_state_root` passes.
- **S7 (Bogota/Hegota bleed):** Clean. EIP-8141 (`vm.rs:2870-2877`, `blockchain.rs:9366-9368`, `opcodes.rs:450-462`) is strictly gated on `Fork::Hegota`; `LStar` (`0x0101` precompile, `burned_fees`) is gated on `Fork::LStar`; `is_eip7702_delegation` (`crates/common/types/account.rs:863-872`) matches strictly `[0xef, 0x01, 0x00]`; `hegotaTime`/`lstarTime` are unset in canonical genesis files.

### nethermind

- **S1 (Same-block remove/recreate — #15959/#16777 verified on validation; `BuildUp` gap):** On validation (`commit = true`), `StateProvider.SetState` (`vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:1048-1074`) resolves uncached pre-state via `Tree.Get(address)` and records `_removedWithStorage` / `_removedSinceCommit`; `WorldState.Commit` (`WorldState.cs:507`) calls `_persistentStorageProvider.ClearStorageOfRemovedAccounts()` -> `ResetContractState`, setting `WasCleared` so write-back of identical pre-clear values is never elided (`PersistentStorageProvider.std.cs:67-83`, `.zkevm.cs:52-62`), and `FlatWorldStateScope.cs:912-924` clears flat storage. **Residual block-production gap:** under `ExecutionOptions.BuildUp` (`TransactionProcessor.cs:229-238, 329`), `WorldState.Commit` is deferred to block end (`BlockProcessor.cs:292`), so if Tx1 pushes `ChangeType.Touch` on a pre-block empty account with residual storage and Tx2 funds/7702-delegates it (`ChangeType.Update`), backward commit at `StateProvider.cs:797-905` skips the earlier `Touch`, preserving residual storage unlike validation.
- **S2 (`is_empty`):** Clean (`EvmInstructions.Call.cs:167-169, 210-229, 381-389`; `EvmInstructions.ControlFlow.cs:489-500, 578-583`; `TransactionProcessor.cs:494-499, 606-610`): checks `state.IsDeadAccount(target)` strictly on Account A.
- **S3 (Precompile bytecode & zero-value call — #15988 verified; 1-vs-5 delegation-gas split):** `EvmInstructions.CodeCopy.cs:293-295, 437-461` (`GetCodeAtPrecompileAddress`) and `EvmInstructions.Environment.cs:659-667` read real state bytecode/hash for `EXTCODECOPY`/`EXTCODESIZE`/`EXTCODEHASH`; absent zero-value-called precompiles are never persisted (`VirtualMachine.cs:1772-1775`; `StateProvider.cs:862-873`). **Synthetic-state split:** `CodeInfoRepository.GetCachedCodeInfo` (`CodeInfoRepository.cs:74-82`) returns `PrecompileCodeInfo` before parsing `DelegatedAddress`, so on `CALL*` to a precompile holding synthetic `0xef0100 || target`, Nethermind **skips the 2600/100 delegation resolution gas and warming** (1-vs-5 vs all others); `GetDelegatedCodeInfo` (`:101-108`) returns `_emptyCodeInfo` when an EOA delegates to a precompile holding bytecode (2-vs-4 with Besu).
- **S4 (RIPEMD-160 — #13016 verified for calls; `SELFDESTRUCT` gap):** `_shouldRestoreRipemdTouch` (`VirtualMachine.cs:127-133, 1785-1792`, replayed at `:1115, 1158, 1208, 1433` and `TransactionProcessor.cs:1652, 1709`) handles arbitrary nested and sequential call reverts and keeps absent `0x03` absent. **Gap:** the flag is set ONLY inside `RunPrecompile` (`:1785-1792`), not in `InstructionSelfDestruct` (`EvmInstructions.ControlFlow.cs:542-545`), so a reverted zero-balance `SELFDESTRUCT(0x03)` fails to delete empty `0x03` (2-vs-4 with Ethrex).
- **S5 (Pre-Prague `0xef0100`):** Clean across all four sub-surfaces (`IReadOnlyStateProviderExtensions.cs:30-69`; `CodeInfoRepository.cs:86` `vmSpec.IsEip7702Enabled`; `TxValidator.cs:74-75`).
- **S6 (Rejected-block reset):** Clean. `BranchProcessor.Process` (`BranchProcessor.cs:94-332`) runs `DrainAndClear` in `catch` and `worldStateCloser?.Dispose()` -> `WorldState.EndScope()` -> `Reset()` + `_currentScope.Dispose()` (`WorldState.cs:376-397`) in `finally`, discarding uncommitted `SnapshotBundle`/trie mutations.
- **S7 (Bogota/Hegota bleed):** Clean on standard `foundation.json` nodes. `TxValidator.cs:89-90`, `TransactionProcessorBase.FrameTx.cs:113-116`, `NotSupportedTxFilter.cs:37-42`, `VirtualMachine.OpcodeHandlers.cs:218-235, 368-369, 762-860`, `VirtualMachine.cs:1882-1883`, `CodeDepositHandler.cs:103`, and `GetInclusionListTransactionsHandler.cs:37-38` gate all EIP-8141/7805/5920/8298/8151/7906 features on per-EIP spec flags; `Eip7702Constants.cs:12, 25-27` strictly matches `0xef0100`. *(Non-mainnet quirk: `MainnetSpecProvider.cs:33-34, 67-68` maps `ulong.MaxValue` -> `Bogota.Instance`, so `StatelessSpecProvider`/`MainnetSpecProvider.Instance` callers see `GetFinalSpec().IsEip7805Enabled == true`.)*

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind | Split class |
|---|---|---|---|---|---|---|---|
| **S1a** Same-tx `CREATE`+`SD` + Tx2 recreate/write-back (Prague+) | Clean | Clean | Clean (#25240) | Clean | Clean | Clean (#15959/#16777) | **6/6 agree** |
| **S1b** Pre-block acct w/ residual storage removed + recreated (pre-Cancun / synthetic EIP-161) | **MPT Commit error** (`statedb.go:1321`) | **Stale SLOAD + root resurrection + EIP-2200 bug** | Clean | **Sync root / SparseTrie PB / ExecCache gaps** | **Never deletes empty** + witness `merge` bug | Clean (val); **`BuildUp` gap** | **Multi-way (`custom-chain` / `synthetic-state`)** |
| **S2** EIP-7702 value-`CALL` to delegated EOA -> empty delegate | Clean (A) | Clean (A) | Clean (A) | Clean (A) | Clean (A) | Clean (A) | **6/6 agree** |
| **S3a** Precompile w/ bytecode: `EXTCODE*` + regular `CALL*` + absent 0-val `CALL` | Clean | Clean | Clean (#23672) | Clean | Clean (absent); **keeps pre-existing empty** | Clean (#15988) | **6/6 agree** (1-vs-5 on pre-existing empty) |
| **S3b** Precompile w/ synthetic `0xef0100`; EOA -> precompile w/ code | Runs precomp + gas; runs code | Runs precomp + gas; **`EMPTY_CODE`** | Runs precomp + gas; runs code | Runs precomp + gas; runs code | **Runs delegate**; runs code | Runs precomp (**no gas**); **`EMPTY_CODE`** | **1-vs-5 / 2-vs-4 (`synthetic-state`)** |
| **S4** RIPEMD-160 (`0x03`) touch across reverts (pre-existing empty `0x03`) | Reference | **2-level revert keeps `0x03`** | **0-then-1 revert keeps `0x03`** | **Value=1 revert & OOG SD delete `0x03`** | **Never deletes `0x03`** | **Zero-bal SD revert keeps `0x03`** | **Multi-way (`synthetic-state`)** |
| **S5** Pre-Prague `0xef0100` sender / `CALL*` / `tx.to` / type-4 | Clean *(contained warm)* | Clean | Clean | Clean | **Ungated sender + `CALL*` + `tx.to`** | Clean | **1-vs-5 `ethrex` (`custom-chain`)** |
| **S6** Mid-block rejected-block state/cache reset | Clean | `s280` fixed *(non-`finally` gap)* | Clean | Clean | Clean | Clean | **6/6 agree** (consensus paths) |
| **S7** Early Bogota/Hegota bleed (MPT Prague/Osaka/Amsterdam) | Clean *(PBT bleed)* | Clean | Clean | Clean *(ungated `getInclusionListV1` RPC)* | Clean | Clean *(`MainnetSpecProvider` quirk)* | **6/6 agree** (MPT consensus) |

## Empirical tests

### Live go-ethereum Verification Probe

We wrote and executed [check_state_and_gating_edges.go](probe/check_state_and_gating_edges.go) live against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`) via `cd vendor/go-ethereum && go run ../../items/196/probe/check_state_and_gating_edges.go`. **Transparency:** Only `go-ethereum` was executed live in this probe; `besu`, `erigon`, `reth`/`evm2`, `ethrex`, and `nethermind` are source-code-verified (`status: source-code-reviewed`), with full 6-client differential execution queued for the fuzzing loop.

Exact probe output (`20/20` checks passed):

```text
=== Item #196 Empirical Witness (go-ethereum v1.17.11-40-gd8087aba2) ===

[P1] Surface 1: Same-block remove/recreate & synthetic EIP-161 residual storage
  PASS  P1a same-block CREATE2+SD -> CREATE2+SLOAD+writeback       (tx1Err=<nil> tx2Err=<nil> commitErr=<nil> preReadSlot1=0x0 persistedSlot0=0xdead)
  PASS  P1b Prague MPT Commit on EIP-161 empty w/ residual storage (txErr=<nil> commitErr="unexpected storage wiping, 000000000000000000000000000000000000dead")

[P2] Surface 2: EIP-7702 CALL is_empty uses delegated EOA, not empty delegate
  PASS  P2a Prague value-CALL to delegated->empty skips NEW_ACCOUNT (deleg-plain=2600 (want coldDelegate=2600), absent-plain=25000 (want newAcct=25000))
  PASS  P2b Amsterdam (EIP-8037) value-CALL to delegated->empty skips NEW_ACCOUNT (deleg-plain=3000 (want coldDelegate=3000), absent-plain=183600 (want newAcct=183600))

[P3] Surface 3: Precompile bytecode inspection & zero-value CALL to absent precompile
  PASS  P3a EXTCODE* sees 0x04 bytecode; STATICCALL runs IDENTITY  (size=10 copyMatch=true hashMatch=true callRet="hello")
  PASS  P3b zero-value CALL to absent precompile 0x02 not persisted (Exist(0x02)=false)

[P4] Surface 4: RIPEMD-160 (0x03) touch survival under reverts
  PASS  P4a 2-level nested revert deletes pre-existing empty 0x03  (preExist=true postExist=false (contrasts besu))
  PASS  P4b sequential CALL(0x03,0)+rev then CALL(0x03,1)+rev deletes (postExist=false (contrasts erigon))
  PASS  P4c reverted non-zero CALL(0x03,1) keeps empty 0x03        (postExist=true (contrasts evm2/reth))
  PASS  P4d reverted zero-bal SELFDESTRUCT(0x03) deletes empty 0x03 (postExist=false (contrasts nethermind))
  PASS  P4e absent 0x03 + nested revert remains absent             (postExist=false)

[P5] Surface 5: Pre-Prague EIP-7702 0xef0100 gating (Cancun vs Prague)
  PASS  P5a Cancun rejects 0xef0100 sender (ErrSenderNoEOA)        (err=sender not an eoa: address 0x90F8bf6A479f320ead074411a4B0e7944Ea8c9C1, len(code): 23 (contrasts ethrex))
  PASS  P5b Cancun CALL(0xef0100) halts on 0xef (ok=0, ret=0)      (ok=0 ret=0x0 (contrasts ethrex))
  PASS  P5c Cancun top-level tx.to=0xef0100 halts (0xef INVALID)   (vmErr=invalid opcode: opcode 0xef not defined retLen=0 (contrasts ethrex))
  PASS  P5d Cancun rejects type-4 SetCodeTx (ErrTxTypeNotSupported) (err=transaction type not supported: setcode tx (sender 0x65D08a056c17Ae13370565B04cF77D2AfA1cB9FA))
  PASS  P5e Prague control: 0xef0100 sender ok & CALL returns 0x42 (senderErr=<nil> ok=1 ret=0x42)

[P6] Surface 7: Early Bogota EIP-7851 (0xef0101 / 0xa7) gating
  PASS  P6a Prague (pre-Bogota) rejects 0xef0101 & 0xa7            (senderErr=sender not an eoa: address 0x90F8bf6A479f320ead074411a4B0e7944Ea8c9C1, len(code): 23 callOk=0 ret=0x0 0xa7Err=invalid opcode: SETSELFDELEGATE)
  PASS  P6b Osaka (pre-Bogota) rejects 0xef0101 & 0xa7             (senderErr=sender not an eoa: address 0x90F8bf6A479f320ead074411a4B0e7944Ea8c9C1, len(code): 23 callOk=0 ret=0x0 0xa7Err=invalid opcode: SETSELFDELEGATE)
  PASS  P6c Amsterdam (pre-Bogota) rejects 0xef0101 & 0xa7         (senderErr=sender not an eoa: address 0x90F8bf6A479f320ead074411a4B0e7944Ea8c9C1, len(code): 23 callOk=0 ret=0x0 0xa7Err=invalid opcode: SETSELFDELEGATE)
  PASS  P6d Bogota (control) activates 0xef0101 & 0xa7 (ECDSA still disabled) (senderErr=sender not an eoa: address 0x90F8bf6A479f320ead074411a4B0e7944Ea8c9C1, len(code): 23 callOk=1 ret=0x42 0xa7Err=<nil> wrote7851=true)

Summary: 20/20 checks passed
```

### Executable Fuzzing Vectors

- **F1 (Surface 5 — Pre-Prague `0xef0100` 1-vs-5 split in `ethrex`):**
  - **Pre-state:** Fork = `Cancun` (`PragueTime = nil`; or `Berlin` where Tx0 deploys `D` via `CREATE`). `Target = 0x..0042` holds `0x604260005260206000f3` (returns `0x42`). `D` (known EOA key) holds 1 ETH and 23-byte code `0xef0100 || Target`. `Caller` holds `CALL(100000, D, 0, 0, 0, 0, 32); SSTORE(0, ok); SSTORE(1, MLOAD(0)); STOP`.
  - **Trigger:** (a) Type-2 tx from `D` to `0x..0001`, `gas=100000`; (b) Type-2 tx from EOA `S` to `Caller`; (c) Type-2 tx from `S` directly to `D`.
  - **Per-client expected outcome:** `geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind` reject (a) as invalid block (`ErrSenderNoEOA`), return `slot0=0, slot1=0` on (b) (halt on `0xef`), and fail (c) with `status=0` consuming full gas. **`ethrex`** accepts (a), returns `slot0=1, slot1=0x42` on (b) (charging cold `2600` delegate gas and warming `Target`), and succeeds (c) with `status=1, return=0x42`.
  - **Divergence claim:** Block validity differs on (a); state root and receipts root differ on (b) and (c) (`1-vs-5`, `ethrex`).

- **F2 (Surface 1 — Same-block remove + `CREATE2` + read-only `SLOAD` resurrection in `besu` & MPT error in `geth`):**
  - **Pre-state:** Fork = `Shanghai` (pre-Cancun `SELFDESTRUCT`) OR `Prague` (synthetic EIP-161 empty `A` with `nonce=0, bal=0, code="", slot[0]=0xbeef`). `Factory` deploys `A` at salt `0` with runtime `0x60005460015500` (`SSTORE(1, SLOAD(0))`) or pure read `0x6000545000` (`SLOAD(0); POP; STOP`).
  - **Trigger (single block):** Tx1 removes `A` (Shanghai `SELFDESTRUCT`, or Prague zero-value `CALL(A, 0)`); Tx2 invokes `Factory` to `CREATE2` `A` without writing `slot[0]`; Tx3 calls `A` (executing `SLOAD(0)`).
  - **Per-client expected outcome:** `erigon` and `nethermind` (validation) read `0`, leave `slot[0]` cleared, and commit cleanly. **`besu`** (Bonsai) reads stale `0xbeef` in Tx3 AND resurrects `slot[0]=0xbeef` into the post-block storage trie even for pure `SLOAD(0); POP; STOP`. On the Prague synthetic variant, **`geth`** MPT aborts `Commit` with `"unexpected storage wiping"`, **`ethrex`** keeps `A` and `0xbeef`, and **`reth`** with `--engine.disable-state-root-task` (or payload builder) retains `0xbeef` in the storage trie.
  - **Divergence claim:** State root (and Tx3 storage/gas in receipts) diverges across `besu`, `geth`, `reth`, `ethrex` vs `erigon`/`nethermind`.

- **F3 (Surface 3 — Synthetic `0xef0100` on precompile & EOA delegating to precompile holding bytecode):**
  - **Pre-state:** Fork = `Prague`. (a) Precompile `0x04` (IDENTITY) holds 23-byte `0xef0100 || Target` (`Target = 0x..0042` returns `0x42`). (b) EOA `A` holds `0xef0100 || 0x04` while `0x04` holds `0x602a60005260206000f3`.
  - **Trigger:** (a) Contract calls `STATICCALL(0x04, "hello")` and measures gas + return data; (b) Contract calls `STATICCALL(A, "")` and stores return word in `slot[0]`.
  - **Per-client expected outcome:** On (a), `geth`/`besu`/`erigon`/`reth` run IDENTITY (`"hello"`) AND charge `2600` cold delegation gas; **`nethermind`** runs IDENTITY with `2600` less gas (no delegation warming); **`ethrex`** skips IDENTITY and runs `Target`, returning `0x42`! On (b), `besu`/`nethermind` return empty (`0x0`), while `geth`/`erigon`/`reth`/`ethrex` execute `0x04`'s stored bytecode and return `0x2a`.
  - **Divergence claim:** State root and receipts (`gasUsed`) split 3-way on (a) (`ethrex` vs `nethermind` vs 4 others) and 2-vs-4 on (b).

- **F4 (Surface 4 — RIPEMD-160 `0x03` 2-level nested revert split in `besu` & `ethrex`):**
  - **Pre-state:** Fork = `Prague`. `0x03` exists as an empty account (`nonce=0, bal=0, code=""`). `Sub2` runs `CALL(0x03, val=0); REVERT`; `Sub1` runs `CALL(Sub2, val=0); REVERT`; `Outer` runs `CALL(Sub1, val=0); STOP`.
  - **Trigger:** Tx to `Outer` (`gas=500000`).
  - **Per-client expected outcome:** `geth`, `erigon`, `reth`/`evm2`, `nethermind` delete `0x03` at tx end; **`besu`** (all 3 updater modes) and **`ethrex`** keep `0x03` alive.
  - **Divergence claim:** State root diverges (`2-vs-4`, `besu`, `ethrex`).

- **F5 (Surface 4 — RIPEMD-160 `0x03` sequential zero-then-nonzero revert split in `erigon` & `ethrex`):**
  - **Pre-state:** Fork = `Prague`. `0x03` exists as empty. `Sub1` runs `CALL(0x03, val=0); REVERT`; `Sub2` (funded 1 ETH) runs `CALL(0x03, val=1); REVERT`; `Outer` calls `Sub1` then `Sub2` and `STOP`s.
  - **Trigger:** Tx to `Outer` (`gas=500000`).
  - **Per-client expected outcome:** `geth`, `besu`, `reth`/`evm2`, `nethermind` delete `0x03`; **`erigon`** (`j.dirties[0x03]` cleared after `Sub1`, then `Sub2` revert executes `DelBalance`) and **`ethrex`** keep `0x03`.
  - **Divergence claim:** State root diverges (`2-vs-4`, `erigon`, `ethrex`).

- **F6 (Surface 4 — RIPEMD-160 `0x03` reverted value=1 call 1-vs-5 split in `reth`/`evm2`):**
  - **Pre-state:** Fork = `Prague`. `0x03` exists as empty. `Sub2` (funded 1 ETH) runs `CALL(0x03, val=1); REVERT`; `Outer` calls `Sub2` and `STOP`s.
  - **Trigger:** Tx to `Outer` (`gas=500000`).
  - **Per-client expected outcome:** `geth`, `besu`, `erigon`, `ethrex`, `nethermind` keep `0x03`; **`reth`/`evm2`** unconditionally preserves `AccountFlags::TOUCHED` on rollback and deletes `0x03`.
  - **Divergence claim:** State root diverges (`1-vs-5`, `reth`).

- **F7 (Surface 4 — RIPEMD-160 `0x03` reverted zero-balance `SELFDESTRUCT` split in `nethermind` & `ethrex`):**
  - **Pre-state:** Fork = `Prague`. `0x03` exists as empty. `SD` (`bal=0`) runs `PUSH20 0x03; SELFDESTRUCT`; `Sub1` calls `SD` then `REVERT`s; `Outer` calls `Sub1` and `STOP`s.
  - **Trigger:** Tx to `Outer` (`gas=500000`).
  - **Per-client expected outcome:** `geth`, `besu`, `erigon`, `reth`/`evm2` delete `0x03`; **`nethermind`** (`_shouldRestoreRipemdTouch` only set in `RunPrecompile`) and **`ethrex`** keep `0x03`.
  - **Divergence claim:** State root diverges (`2-vs-4`, `nethermind`, `ethrex`).

## Conclusion

On canonical MPT Ethereum mainnet at Prague, Osaka, and Amsterdam, all six clients agree across Surfaces 2, 6, and 7 and across canonical EIP-6780 same-block remove/recreate (Surface 1a) and precompile `EXTCODE*` inspection (Surface 3a). However, source inspection and live `geth` witness execution expose real consensus-splitting defects at `custom-chain` and `synthetic-state` boundaries:

- **Highest-priority fix (`custom-chain`, 1-vs-5):** `ethrex` must gate `validate_sender` (`default_hook.rs:859-864`), `peek_code_ref_split`/`peek_delegation_cold` (`opcode_handlers/system.rs:41-113`), `eip7702_peek_delegation` (`utils.rs:803-839`), and mempool sender validation (`blockchain.rs:9606-9633`) on `fork >= Fork::Prague`.
- **High-priority state-layer fixes (`custom-chain` / `synthetic-state`):** `besu` should guard `PathBasedWorldStateUpdateAccumulator.getStorageValueByStorageSlotKey` on `storageToClear.contains(address)` (and move `resetWorldStateOnFailure` into `AbstractBlockProcessor`'s `finally` block); `reth` should propagate storage wipes into `HashedPostState`/`SparseTrieCacheTask`/`ExecutionCache::insert_state` (and gate `engine_getInclusionListV1` on Bogota); `geth` should align MPT `handleDestruction` with PBT when EIP-161 clears empty-with-storage accounts and gate `trie/pbt/trie.go:477` on `isBogota`; `nethermind` should flush EIP-161 deletions between txs in `BuildUp`.
- **Historical/synthetic consistency (`synthetic-state`):** Clients diverge across every non-trivial RIPEMD-160 (`0x03`) revert shape (`besu` 2-level, `erigon` sequential 0-then-1, `evm2`/`reth` value=1 & OOG `SELFDESTRUCT`, `nethermind` zero-balance `SELFDESTRUCT`, `ethrex` all) and on precompiles holding synthetic `0xef0100` (`ethrex` execution vs `nethermind` gas). Full 6-client differential execution of F1–F7 remains queued to advance this item from `source-code-reviewed` to `fuzzed`.
