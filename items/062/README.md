---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [52]
eips: [EIP-684, EIP-7610, EIP-3541, EIP-3860, EIP-170, EIP-6780, EIP-2929, EIP-7702, EIP-7954, EIP-8253]
splits: [ethrex, geth, reth]
# main_md_summary: EIP-7610 retirement flip: ethrex still rejects storage-only CREATE, while geth inherits and evm2/reth leaks pre-existing storage at commit
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 62: CREATE / CREATE2 contract-creation pipeline — EIP-7610 retirement flip

## Summary

Six-client re-audit of the contract-creation pipeline (`CREATE`, `CREATE2`, and tx-to-nil creation) across Prague, Osaka, and Amsterdam/Glamsterdam surfaces at the 2026-12-13 pins. In the prior 2026-05-07 audit, EIP-7610 (reject creation when the destination has non-empty storage) was enforced generically by besu, erigon, nethermind, and ethrex, via a 28-address mainnet-only allowlist in geth (`core/vm/eip7610.go`), and omitted by legacy revm/reth (`splits: [geth, reth]`).

Since then, upstream EELS retroactively dropped EIP-7610 for all forks (`ethereum/execution-specs#3417`; see also EIP-8253 Draft, proposing a one-time irregular nonce bump on the 28 historical pre-Spurious-Dragon mainnet accounts instead of a permanent runtime storage check). **Five clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`) removed the EIP-7610 storage check** and now enforce only EIP-684 (`nonce != 0 || code != empty`). This produces an **EIP-7610 retirement flip** plus a secondary **storage-clearing split**, yielding a **four-way divergence** on a storage-only target `{nonce = 0, code = ∅, storage != ∅}`:

1. **Collision flip (5-vs-1):** **`ethrex`** still enforces `self.has_storage` in `LevmAccount::create_would_collide()` (`crates/vm/levm/src/account.rs:528-530`) on both tx-to-nil and opcode `CREATE`/`CREATE2`, rejecting deployments that all five other clients allow.
2. **Pre-existing storage handling among the 5 allowing clients (3-vs-1-vs-1):**
   - **`besu`, `erigon`, `nethermind`** wipe pre-existing storage before initcode (`SLOAD` returns `0`), restore it on initcode revert, and clear the persistent storage trie on commit.
   - **`geth`** *(live-verified via Go probe)* **does not clear storage** on `StateDB.CreateContract`: initcode `SLOAD` sees the pre-existing non-zero value (`0xdeadbeef`) and committed post-state retains it.
   - **`evm2`/`reth`** hides pre-existing storage during initcode and same-block transactions via `AccountFlags::DISCARDS_STORAGE`, **but** commits `AccountStatus::InMemoryChange` (`was_destroyed() == false` → `wipe_storage = false`), leaving untouched pre-existing DB slots unwiped at block commit.

All other creation-pipeline surfaces (depth, balance, creator nonce bump, address derivation, EIP-2929 prewarm, EIP-158 `nonce = 1`, EIP-6780 mark-created, EIP-3541 `0xEF` rejection, EIP-170/3860/7954 size caps, EIP-7702 raw-code-hash collision) remain aligned across all six clients. `impact: custom-chain` (mainnet-unreachable under Keccak-256 preimage resistance for the 28 closed pre-EIP-161 accounts; directly forkable on custom chains/devnets/shadow forks with storage-only genesis allocations).

## Question

At the 2026-12-13 client pins (Prague/Osaka live, Amsterdam/Glamsterdam scaffolded), do all six clients agree on:

1. **EIP-684 / EIP-7610 collision predicate:** Does every client check only `nonce != 0 || code != empty` (EIP-684), or does any client still reject `storage != empty` (EIP-7610)?
2. **Pre-existing storage wipe & revert safety:** Among clients allowing creation onto `{nonce = 0, code = ∅, storage != ∅}`, does initcode `SLOAD` return `0`, does a reverting initcode restore pre-existing storage, and does a succeeding creation wipe pre-existing storage in the committed trie?
3. **Core creation invariants:** Depth (`1024`), balance check, irreversible creator nonce bump, `CREATE`/`CREATE2` address derivation, EIP-2929 prewarm surviving collision, EIP-158 `nonce = 1`, EIP-6780 same-tx `SELFDESTRUCT` marker, EIP-3541 `0xEF` rejection, and EIP-7702 delegation collision via raw stored code hash.
4. **Code and initcode size limits:** EIP-170 (`0x6000`) / EIP-3860 (`0xC000`) through Osaka, raised under Amsterdam/EIP-7954 to `0x10000` / `0x20000`.

## Hypotheses

- **H1 (EIP-7610 retirement flip).** `geth`, `besu`, `erigon`, `evm2`/`reth`, and `nethermind` enforce only EIP-684 (`nonce != 0 || code != empty`), while `ethrex` still enforces EIP-7610 (`has_storage`) across tx-to-nil and `CREATE`/`CREATE2` (canonical and TCO dispatch).
- **H2 (Initcode storage visibility & revert restoration).** All five allowing clients clear pre-existing storage before initcode (`SLOAD == 0`) and restore it if initcode reverts. *(Refuted for `geth`.)*
- **H3 (Committed storage-trie wipe).** On successful deployment onto a storage-only account, all five allowing clients wipe pre-existing slots from the committed trie (`storageRoot == EmptyRootHash` when no new slots are written). *(Refuted for `geth` and `evm2`/`reth`.)*
- **H4 (Core pipeline & EIP-7702).** Depth, balance, nonce bump, EIP-2929 prewarm, EIP-158 `nonce = 1`, EIP-6780 mark-created, EIP-3541 `0xEF` rejection, and EIP-7702 raw-code-hash collision agree across all six clients.
- **H5 (Size limits — EIP-170/3860/7954).** All six enforce `0x6000` / `0xC000` through Osaka and `0x10000` / `0x20000` under Amsterdam (EIP-7954).

## Findings

### geth

**EIP-7610 removed (H1 ✓), but NO storage wipe on creation (H2 ✗, H3 ✗).** `vendor/go-ethereum/core/vm/eip7610.go` has been deleted. `vendor/go-ethereum/core/vm/evm.go:593-623` checks only nonce and raw code hash (non-delegation-resolved, so EIP-7702 designators still collide), then calls `CreateContract`:

```go
// vendor/go-ethereum/core/vm/evm.go:597-623
contractHash := evm.StateDB.GetCodeHash(address)
if evm.StateDB.GetNonce(address) != 0 ||
    (contractHash != (common.Hash{}) && contractHash != types.EmptyCodeHash) {
    halt := gas.ExitHalt()
    return nil, common.Address{}, halt, ErrContractAddressCollision
}
snapshot := evm.StateDB.Snapshot()
if !evm.StateDB.Exist(address) {
    evm.StateDB.CreateAccount(address)
}
evm.StateDB.CreateContract(address)
if evm.chainRules.IsEIP158 {
    evm.StateDB.SetNonce(address, 1, tracing.NonceChangeNewContract)
}
```

For a pre-existing storage-only account, `StateDB.Exist(address)` (`core/state/statedb.go:325-327`) is `true`, so `CreateAccount` is skipped. `StateDB.CreateContract(address)` (`core/state/statedb.go:731-737`) only sets `obj.newContract = true` (EIP-6780) and journals `createContractChange`. `stateObject.GetCommittedState` (`core/state/state_object.go:184-224`) only returns zero when `s.address` is in `s.db.stateObjectsDestruct`, never for `newContract`. Thus initcode `SLOAD` returns the pre-existing storage value and a succeeding deployment commits the old slots intact (verified live below). On initcode revert, `RevertToSnapshot` rolls back any `SSTORE` and preserves the pre-existing storage root.

Corroborating skips: `vendor/go-ethereum/tests/state_test.go:61-64` and `tests/block_test.go:70-73` skip `RevertInCreateInInit`, `InitCollisionParis`, `dynamicAccountOverwriteEmpty_Paris`, and `create2collisionStorageParis`. H4/H5 ✓: EIP-2929 prewarm before snapshot (`evm.go:590-592`), EIP-3541 (`:660`), EIP-7954 `MaxCodeSizeAmsterdam = 65536` (`params/protocol_params.go:165`; `core/vm/common.go:29-52`).

### besu

**EIP-7610 removed; full revertible storage wipe (H1 ✓, H2 ✓, H3 ✓).** `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/processor/ContractCreationProcessor.java:121-124, 168-170`:

```java
// ContractCreationProcessor.java:121-124, 168-170
private static boolean accountExists(final Account account) {
  // EIP-684: a sent transaction or deployed code blocks creation; storage alone does not
  return account.getNonce() != 0 || account.hasCode();
}
// ... inside start() else branch:
contract.setNonce(initialContractNonce);
contract.clearStorage();
frame.setState(MessageFrame.State.CODE_EXECUTING);
```

- **Initcode:** `SLOAD` and `getOriginalStorageValue` return `UInt256.ZERO` (`JournaledAccount.java:287-303`, `JournalAccountV2.java:256, 312-324`).
- **Revert:** `JournaledAccount.undo` restores `storageWasCleared.undo(mark)` (`JournaledAccount.java:400`) and `TransactionJournalV2.undoTo` restores `storageEpoch` and `storageCleared` (`TransactionJournalV2.java:270-275`), recovering pre-existing slots.
- **Commit:** `PathBasedWorldStateUpdateAccumulator.commitUpdatedAccount` adds `updatedAddress` to `storageToClear` (`:639-643`); `DefaultStateRootCommitter` starts from `Hash.EMPTY_TRIE_HASH` and clears Bonsai storage (`:246-256, 272-285`).

Corroborating comment: `GeneralStateReferenceTestTools.java:116-124` cites `ethereum/execution-specs#3417` dropping EIP-7610 retroactively for every fork and ignores `create2collisionStorageParis`, `InitCollisionParis`, `dynamicAccountOverwriteEmpty_Paris`, and `RevertInCreateInInit*`. H4/H5 ✓: `AbstractCreateOperation.java:79-149`, `EvmSpecVersion.java:108-110` (`MAX_CODE_SIZE_AMSTERDAM = 0x10000`).

### erigon

**EIP-7610 removed; full revertible storage wipe (H1 ✓, H2 ✓, H3 ✓).** `vendor/erigon/execution/vm/evm.go:687-701` dropped `HasStorage(address)`:

```go
// vendor/erigon/execution/vm/evm.go:687-701
func (evm *EVM) hasCreateCollision(address accounts.Address) (bool, error) {
    if exists, err := evm.intraBlockState.Exist(address); err != nil || !exists {
        return false, err
    }
    targetCodeHash, err := evm.intraBlockState.GetCodeHash(address)
    // ...
    targetNonce, err := evm.intraBlockState.GetNonce(address)
    // ...
    return targetNonce != 0 || !targetCodeHash.IsEmpty(), nil
}
```

After snapshotting (`evm.go:780`), Erigon calls `evm.intraBlockState.CreateAccount(address, true)` (`:783`) → `TransactionState.createAccount` (`execution/state/transaction_state.go:1915-2063`):
- Snapshots prior writes into `kindResetObject` (`:1868-1880`), sets `CreateContract = true`, and bumps `incarnation = prevInc + 1` (`:2036-2037`).
- **Initcode:** `originStorageDirect` (`read_paths.go:30-33`) and `readCore` (`:493-495`) return zero when `ownCreateContract(addr)` is true; `seedStorageOrigin` (`:821-823`) skips caching cold origins while `ownCreateContract` is set so revert cannot poison subsequent reads.
- **Revert:** `kindResetObject` calls `restoreCreateFields` (`journal.go:321-326`, `versionedio.go:1466-1498`), dropping `CreateContract` and `Incarnation` writes and restoring pre-existing storage.
- **Commit:** `transaction_state.go:2383-2387` calls `stateWriter.CreateContract(addr)` → `w.tx.DomainDelPrefix(kv.StorageDomain, addressValue[:], w.txNum)` (`execution/state/rw_v3.go:874-883`), permanently wiping prior storage.

H4/H5 ✓: EIP-2929 prewarm (`evm.go:674-676`), EIP-161 `nonce = 1` (`:786-790`), EIP-3541 (`:832-834`), EIP-7954 `MaxCodeSizeAmsterdam = 64 * 1024` (`execution/protocol/params/protocol.go:155-156`; `common.go:84-115`).

### evm2

**EIP-7610 omitted (H1 ✓); in-VM & same-block wipe (H2 ✓), but NO persistent trie wipe at block commit (H3 ✗).** `reth` delegates execution to `alloy-rs/evm2` (`vendor/reth/crates/ethereum/evm/src/executor.rs`). In `vendor/evm2/crates/evm2/src/evm/state/mod.rs:802-835`:

```rust
// vendor/evm2/crates/evm2/src/evm/state/mod.rs:802-805, 834
let mut target = self.account(address)?;
if target.get().is_some_and(|account| account.nonce != 0 || !account.is_empty_code_hash()) {
    return Ok(Err(InstrStop::CreateCollision));
}
// ...
target.mark_created_discarding_storage();
```

`mark_created_discarding_storage()` (`state/account.rs:224-227`) sets `AccountFlags::CREATED | AccountFlags::DISCARDS_STORAGE` while leaving `account.storage.wiped == false`:
- **Initcode & same-block reads see `0`:** `StorageHandle::read_slot` (`state/storage.rs:226`) passes `storage.wiped || discards_storage` to `read_unloaded_slot`, returning `0`. `CacheDB::commit` (`db/cache.rs:165-173`) sets `wiped = overlay.wiped || entry.discards_storage()`, so subsequent same-block transactions also read `0`.
- **Revert preserves committed DB:** `State::rollback` (`state/mod.rs:900-910`) restores `previous_flags` (clearing `DISCARDS_STORAGE`). Rollback intentionally does not evict slots loaded as `0` during initcode (`state/mod.rs:488-493, 1289-1314`), but since `original == current == 0`, `is_changed()` is `false` and the backing DB slot stays intact.
- **Persistent commit leaks pre-existing storage (H3 ✗):** `AccountChanges::visit` (`state/stream.rs:80-82`) only emits `sink.storage_wipe(address)` when `storage.wiped` is true — never for `DISCARDS_STORAGE` (comment at `db/cache.rs:165-166`: *"without a storage wipe reaching the state stream"*). `BlockState::commit_account` (`block/state.rs:63, 104-105, 119`) computes `wiped = false` and `previous_status.on_created()` → `AccountStatus::InMemoryChange` (`account_status.rs:72-91`). Because `InMemoryChange.was_destroyed()` is `false` (`:48-50, 206`), `BundleState::to_plain_state` (`bundle_state.rs:587, 621`) emits `wipe_storage: false`. Downstream in `reth`, both `zero_destroyed_account_storage` (`vendor/reth/crates/trie/trie/src/hashed_cursor/mod.rs:98`) and DB commit (`vendor/reth/crates/storage/provider/src/providers/database/provider.rs:3006`) only wipe when `was_destroyed()` / `wipe_storage` is true. Untouched pre-existing slots therefore persist in `reth`'s state trie and reappear in the next block.

Corroborating skips: `vendor/evm2/crates/eest/src/runner.rs:128-138` and `blockchaintest/runner.rs:143-153` ignore `eip7610_create_collision`, `create2collisionStorageParis.json`, etc. H4/H5 ✓: `evm/mod.rs:1695-1825`, `constants.rs:8-22` (`MAX_CODE_SIZE_AMSTERDAM = 0x10000`, `MAX_INITCODE_SIZE_AMSTERDAM = 0x20000`).

### ethrex

**Lone 1-of-6 dissenter: EIP-7610 STILL ENFORCED (H1 ✗).** `vendor/ethrex/crates/vm/levm/src/account.rs:435-450, 493, 528-530` retains the three-condition EIP-7610 check:

```rust
// vendor/ethrex/crates/vm/levm/src/account.rs:528-530
pub fn create_would_collide(&self) -> bool {
    self.has_code() || self.has_nonce() || self.has_storage
}
```

`has_storage` is derived from `state.storage_root != *EMPTY_TRIE_HASH` (`account.rs:493`), `!storage.is_empty()` for genesis (`:475`), and `UNMATERIALISED_STORAGE_ROOT` in `crates/blockchain/vm.rs:258, 363`. Every creation path calls `create_would_collide()`:
- **Top-level tx-to-nil CREATE:** `execution_handlers.rs:152` in `handle_create_transaction()`, called from both `VM::execute` (`vm.rs:2695`) and `VM::execute_fresh` (`vm.rs:2839`). On `has_storage == true`, ethrex zeros `gas_remaining` and returns `TxResult::Revert(ExceptionalHalt::AddressAlreadyOccupied)`.
- **Opcode `CREATE` (`0xF0`) and `CREATE2` (`0xF5`):** `opcode_handlers/system.rs:1385` in `generic_create()` (called by `OpCreateHandler` at `:992` and `OpCreate2Handler` at `:1028`). Both canonical and TCO dispatch use these handlers — `tco_dispatch.rs` omits inline `0xF0`/`0xF5` entries and falls back via `TcoExit::SlowOp` into `opcode_table` (`tco_dispatch.rs:5084-5094`, `opcodes.rs:560-561`). On `has_storage == true`, ethrex burns reserved child `gas_limit`, refunds Amsterdam `NEW_ACCOUNT` state gas (`:1389-1391`), and pushes `0` (`FAIL`) without running initcode.

Because ethrex halts before initcode, H2/H3 are never entered. H4/H5 ✓: EIP-2929 prewarm before collision (`system.rs:1333`), EIP-3541 (`execution_handlers.rs:217-219`), EIP-7954 `AMSTERDAM_MAX_CODE_SIZE = 0x10000` (`crates/common/constants.rs:95`, `levm/src/constants.rs:44-46`).

### nethermind

**EIP-7610 removed; full revertible storage wipe (H1 ✓, H2 ✓, H3 ✓).** `vendor/nethermind/src/Nethermind/Nethermind.State/WorldState.cs:485-491` (and `GuestWorldState.cs:380`) enforces only EIP-684:

```csharp
// Nethermind.State/WorldState.cs:485-491
public bool IsNonZeroAccount(Address address, out bool accountExists)
{
    DebugGuardInScope();
    Account? account = _stateProvider.GetThroughCache(address);
    accountExists = account is not null;
    return account is not null && (account.IsContract || account.Nonce != 0);
}
```

Both opcode creation (`EvmInstructions.Create.cs:300, 329, 357`) and tx-to-nil creation (`TransactionProcessor.cs:1592, 2028-2039`) check `IsNonZeroAccount` and, after `TakeSnapshot()`, call `ClearStorage(contractAddress)`:
- **Initcode:** `PersistentStorageProvider.ClearStorage` (`PersistentStorageProvider.cs:868-913`) checks `HasStorageToClear` (`:927-941`, including `CurrentScope.Get(address)?.HasStorage`), calls `contractState.ClearRevertibly()` (`:907, 1356-1362`), marks `_toUpdateRoots[address] = true`, and journals a `StorageClearChange`; initcode `SLOAD` sees `0`.
- **Revert:** `RestoreStorageClear` (`:949-988`) restores `BlockChange`, `WasCleared`, `_originalValues`, and `_toUpdateRoots`, recovering pre-existing slots.
- **Commit:** `FlushToTree` → `ProcessStorageChanges` (`:1591-1596`) executes `storageWriteBatch.Clear()`, wiping the persistent storage trie.

Corroborating exclusions: `Ethereum.Test.Base/FixtureExclusions.cs:18-39` excludes `create2collisionStorage*`, `InitCollisionParis`, `dynamicAccountOverwriteEmpty*`, `RevertInCreateInInit*`, and `eip7610_create_collision`. H4/H5 ✓: EIP-2929 `WarmUp` before snapshot (`EvmInstructions.Create.cs:297, 325`), `CodeDepositHandler.cs:32, 63`, EIP-7954 `MaxCodeSizeEip7954` (`Nethermind.Specs/Forks/25_Amsterdam.cs:21-22`).

## Cross-reference table

| Client | H1: EIP-7610 retired (allow storage-only) | H2: Initcode `SLOAD == 0` & revert restores | H3: Commit wipes pre-existing trie storage | H4: Core pipeline & EIP-7702 | H5: EIP-170/3860/7954 caps |
|---|---|---|---|---|---|
| **geth** | ✓ EIP-684 only (`core/vm/evm.go:597-600`; `eip7610.go` removed) | ✗ **No wipe** — initcode `SLOAD` returns pre-existing slot (live-proven); revert preserves slot | ✗ **Inherits storage** — `CreateContract` only sets `newContract=true` (`statedb.go:731-737`) | ✓ | ✓ `0x6000`/`0xC000`, Amsterdam `0x10000`/`0x20000` |
| **besu** | ✓ EIP-684 only (`ContractCreationProcessor.java:121-124`) | ✓ `contract.clearStorage()` (`:169`); `JournaledAccount`/`TransactionJournalV2` undo restores | ✓ `storageToClear` wipes Bonsai trie (`DefaultStateRootCommitter.java:246-285`) | ✓ | ✓ `EvmSpecVersion.java:108-110` |
| **erigon** | ✓ EIP-684 only (`execution/vm/evm.go:687-701`) | ✓ `ownCreateContract` returns `0` (`read_paths.go:31-33`); `resetObjectChange` restores (`journal.go:321-326`) | ✓ `Writer.CreateContract` calls `DomainDelPrefix` (`rw_v3.go:874-883`) | ✓ | ✓ `protocol.go:155-156` |
| **evm2** | ✓ EIP-684 only (`state/mod.rs:803-805`) | ✓ `DISCARDS_STORAGE` makes initcode & same-block `SLOAD` return `0` (`storage.rs:226`); revert keeps DB intact | ✗ **Leaks at commit** — `AccountStatus::InMemoryChange` has `was_destroyed()==false` → `wipe_storage=false` (`bundle_state.rs:621`) | ✓ | ✓ `constants.rs:8-22` |
| **ethrex** | ✗ **Still enforces EIP-7610** (`has_storage` at `account.rs:528-530`, `execution_handlers.rs:152`, `system.rs:1385`) | N/A — halts before initcode (`AddressAlreadyOccupied` / push `0`, burns forwarded gas) | N/A — creation rejected, original storage untouched | ✓ | ✓ `common/constants.rs:95` |
| **nethermind** | ✓ EIP-684 only (`WorldState.cs:485-491`) | ✓ `ClearStorage` (`Create.cs:357`, `TransactionProcessor.cs:2036`); `RestoreStorageClear` (`:949-988`) restores | ✓ `storageWriteBatch.Clear()` (`PersistentStorageProvider.cs:1591-1596`) | ✓ | ✓ `25_Amsterdam.cs:21-22` |

## Empirical tests

### Live Go probe against `vendor/go-ethereum` (2026-12-13)

Text-only probe: [`items/062/probe/check_eip7610_removal.go`](probe/check_eip7610_removal.go). Executed live against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`, Prague/Osaka, `ChainID=1`); the other five clients (`besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) are source-code-verified at the 2026-12-13 pins (full 6-client runtime differential execution is deferred).

```bash
(cd vendor/go-ethereum && go run ../../items/062/probe/check_eip7610_removal.go)
```

Recorded output (verbatim key lines):
```text
Case A1 (CREATE2, bal=10, succeeds): target=0x2f2fe11EE106Fe5753d4C0C792584A52070F4800
  CREATE2 succeeded=true, nonce=1, code=0x00..00deadbeef
  post-commit slots: slot0=0x...deadbeef slot1=0x...deadbeef storageRoot=0x9ef4ac359b520e85a8d396b77c852eac6ed95cf7352f66c731fcd6e47cc58e43
Case A2 (CREATE2, bal=0, succeeds):  CREATE2 succeeded=true, nonce=1, code=0x00..00deadbeef, slot0=0x...deadbeef, slot1=0x...deadbeef
Case B1 (CREATE2, bal=10, reverts):  target=0x6Cc4E2E014078C33b491327B548E06054417b345
  CREATE2 succeeded=false, child revert data=0x00..00deadbeef
  post-commit state: exists=true nonce=0 code=0x slot0=0x...deadbeef storageRoot=0x4ae3a24841e4183a9b6b03501362e471ce86eb0866055d8ddb2514d0b74818ca
Case B2 (CREATE2, bal=0, reverts):   CREATE2 succeeded=false, child revert data=0x00..00deadbeef, exists=true slot0=0x...deadbeef
Control C1 (nonce=1) / C2 (code=0x00): CREATE2 succeeded=false (EIP-684 still active)
Case D (top-level evm.Create, bal=10): target=0x6295eE1B4F6dD65047762F924Ecd367c17eaBf8f
  err=<nil>, deployedCode=0x00..00deadbeef, slot0=0x...deadbeef, slot1=0x...deadbeef, initcode saw pre-existing slot0? true
```

This live execution proves that after removing `eip7610.go`, geth allows `CREATE2` and tx-to-nil `CREATE` onto storage-only accounts even on `ChainID=1`, **and** initcode `SLOAD(0)` returns the pre-existing `0xdeadbeef` (which persists post-commit rather than being wiped).

**Historical baseline (2026-05-07):** Prior to EIP-7610 retirement, `items/062/kurtosis_demo/` reproduced a live erigon ↔ reth/revm fork, and `fixture/eip7610_collision_renamed.json` (`create2collisionStorageParis`) split revm and non-mainnet geth against erigon/besu/nethermind/ethrex. At the 2026-12-13 pins that fixture is retired upstream and skipped by geth, besu, evm2, and nethermind, while ethrex still enforces its pre-retirement expectation.

### Executable fuzzing vectors

#### F1 — Four-way split: `CREATE2` onto storage-only account reading `SLOAD(0)`
- **Pre-state:** `origin = 0xa94f...bf0b` (`bal = 1e18`, `nonce = 0`); `factory = 0x1000...0001` (`nonce = 1`, calls `CREATE2(0, 0, 12, 0)` on initcode `0x5f54806001555f5260205ff3`, which runs `SLOAD(0)`, `SSTORE(1, v)`, and returns `v` as 32-byte code); `target = 0x2f2fe11EE106Fe5753d4C0C792584A52070F4800` (`bal = 10`, `nonce = 0`, `code = 0x`, `storage[0] = 0xdeadbeef`).
- **Trigger:** Tx from `origin` to `factory` (`gas = 1_000_000`, Prague/Osaka).
- **Per-client expected outcome:**
  - **besu / erigon / nethermind:** `CREATE2` succeeds; `SLOAD(0) == 0`; `code = 0x00..00` (32 zero bytes); `slot0 = 0` (wiped); `slot1 = 0`; `storageRoot = EmptyRootHash`.
  - **evm2 / reth:** `CREATE2` succeeds; `SLOAD(0) == 0`; `code = 0x00..00`; `slot1 = 0`; **but `wipe_storage = false` retains `slot0 = 0xdeadbeef` in committed trie** (`storageRoot != EmptyRootHash`).
  - **geth** *(live-verified)*: `CREATE2` succeeds; **`SLOAD(0) == 0xdeadbeef`**; `code = 0x00..00deadbeef`; `slot0 = 0xdeadbeef`; `slot1 = 0xdeadbeef`; `storageRoot = 0x9ef4ac35...`.
  - **ethrex:** `CREATE2` collides on `has_storage`, pushes `0`, burns forwarded gas; `target` stays `{nonce = 0, code = 0x, slot0 = 0xdeadbeef}`.
- **Divergence claim:** **Four distinct post-state roots** (plus receipt `gasUsed` divergence for ethrex's burned child gas and geth's `0 → 0xdeadbeef` `SSTORE` on `slot1`).

#### F2 — Three-way split: reverting `CREATE2` returning `SLOAD(0)`
- **Pre-state:** Same as F1, with initcode `0x5f545f526112345f5560205ffd` (`SLOAD(0)`, `MSTORE(0, v)`, `SSTORE(0, 0x1234)`, `REVERT(0, 32)`) targeting `0x6Cc4E2E014078C33b491327B548E06054417b345` (`bal = 10` or `0`, `nonce = 0`, `code = 0x`, `storage[0] = 0xdeadbeef`). Factory copies `RETURNDATACOPY` into `factory.slot0`.
- **Trigger:** Tx from `origin` to `factory` (`gas = 1_000_000`).
- **Per-client expected outcome:** **besu / erigon / evm2(reth) / nethermind** read `0`, revert with 32 zero bytes, restore `target.slot0 = 0xdeadbeef`, refund unspent gas (`factory.slot0 = 0`). **geth** *(live-verified)* reads `0xdeadbeef`, reverts with `0x00..00deadbeef`, restores `target.slot0 = 0xdeadbeef` (`factory.slot0 = 0xdeadbeef`). **ethrex** collides before initcode, empty returndata, burns all forwarded execution gas (`factory.slot0 = 0`).
- **Divergence claim:** Three-way split across state root (`factory.slot0` in geth) and receipt `gasUsed` (ethrex).

#### F3 — Top-level tx-to-nil `CREATE` onto storage-only account
- **Pre-state:** `origin = 0xa94f...bf0b` (`nonce = 0`, `bal = 1e18`); `target = create_addr(origin, 0) = 0x6295eE1B4F6dD65047762F924Ecd367c17eaBf8f` (`bal = 10`, `nonce = 0`, `code = 0x`, `storage[0] = 0xdeadbeef`).
- **Trigger:** Creation tx (`to = nil`, `data = 0x600260005360016000f3`, deploying `0x02` without touching storage).
- **Per-client expected outcome:** **besu / erigon / nethermind** succeed (`status = 1`, `code = 0x02`, `nonce = 1`, `storage = {}`); **geth / evm2(reth)** succeed (`status = 1`, `code = 0x02`, `nonce = 1`, **`storage[0] = 0xdeadbeef`**); **ethrex** reverts (`status = 0`, `AddressAlreadyOccupied`, consumes full `tx.gas_limit`, `target` unchanged).
- **Divergence claim:** Receipt root (`status` & `gasUsed` in ethrex) and three-way state-root split.

#### F4 — Cross-block storage resurrection in `evm2`/`reth`
- **Pre-state:** Same as F3.
- **Trigger:** Block 1 deploys runtime bytecode `0x5f545f5260205ff3` (`SLOAD(0)` → `RETURN`) at `target`; Block 2 calls `target` and persists return data to a caller slot.
- **Per-client expected outcome:** **besu / erigon / nethermind** return `0` in Block 2; **evm2 / reth** would return `0` within Block 1 (via `CacheDB`), **but return `0xdeadbeef` in Block 2 from the unwiped DB**; **geth** returns `0xdeadbeef` in both blocks; **ethrex** fails Block 1 deployment so Block 2 calls empty code.
- **Divergence claim:** Block 1 state-root split and Block 2 execution-output + state-root divergence.

## Conclusion

Re-audit at the 2026-12-13 pins confirms a complete **EIP-7610 retirement flip** accompanied by a secondary storage-clearing split (`splits: [ethrex, geth, reth]`, `impact: custom-chain`, `status: source-code-reviewed`):

1. **`ethrex`** is now the sole client still enforcing EIP-7610 (`has_storage` in `account.rs:528-530`, `execution_handlers.rs:152`, `system.rs:1385`) after EELS (`execution-specs#3417`) and the other five clients dropped it.
2. **`geth`** *(live-verified via `items/062/probe/check_eip7610_removal.go`)* dropped `eip7610.go` without wiping pre-existing storage in `CreateContract`, so deployments onto a storage-only account inherit existing storage during initcode and at commit.
3. **`evm2`/`reth`** hides pre-existing storage during initcode and same-block transactions via `AccountFlags::DISCARDS_STORAGE`, but commits `AccountStatus::InMemoryChange` (`wipe_storage = false`), leaving untouched DB slots unwiped in the committed trie.
4. **`besu`, `erigon`, `nethermind`** agree on clean wipe semantics (allow creation, initcode `SLOAD == 0`, revert-safe restoration, persistent trie cleared on commit).

**Reachability:** On canonical mainnet, only 28 closed pre-Spurious-Dragon accounts have `{nonce = 0, code = ∅, storage != ∅}`, all at Keccak-derived addresses unreachable under preimage resistance (per EIP-8253 Security Considerations); EIP-8253 proposes retiring them permanently via a one-time irregular nonce bump to `1`. The split is immediately forkable on custom chains, devnets, shadow forks, and state-test fixtures allocating storage-only genesis accounts.

**Next steps:** Execute F1–F4 differentially across all six live client binaries to advance `status` from `source-code-reviewed` to `fuzzed`, remove `has_storage` in `ethrex`, and align post-retirement storage semantics (`clearStorage` vs inheritance) across `geth`, `evm2`/`reth`, and `besu`/`erigon`/`nethermind`.
