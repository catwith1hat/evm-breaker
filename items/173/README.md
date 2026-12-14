---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [160, 164]
eips: [EIP-7928]
splits: [nethermind, reth]
# main_md_summary: EIP-7928 demands no-op SSTORE (post=pre) be demoted to storage_reads, not storage_changes. On May 2026 pins, nethermind kept the slot in storage_changes and reth/revm omitted it entirely (4-vs-2 split). Both were fixed upstream by 2026-12-13: nethermind rewrote BAL tracking (`BlockAccessListAtIndex`/`AccountChangesAtIndex`) with per-slot pre-tx comparison and read demotion, and reth migrated from revm to `alloy-rs/evm2` v1.0.0 whose `AccountChanges::visit` emits `storage_read` for unchanged loaded slots; all 6 clients now align at source level.
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 173: EIP-7928 net-zero filtering: storage no-op writes, reverted writes, balance unchanged

## Summary

EIP-7928 §"Recording Semantics by Change Type" (Last Call,
`vendor/EIPs/EIPS/eip-7928.md:204-258`) carries normative net-zero
filtering rules for storage, balances, code, and nonces:

> **Storage:**
> - **Writes include:**
>   - Any value change (post-value ≠ pre-value).
>   - **Zeroing** a slot (pre-value exists, post-value is zero).
> - **Reads include:**
>   - Slots accessed via `SLOAD` that are not written.
>   - Slots written with unchanged values (i.e., `SSTORE` where
>     post-value equals pre-value, also known as "no-op writes").
>
> Note: Implementations MUST compare each write against the storage
> value as of immediately before the current `block_access_index`
> (i.e., the cumulative state from all prior indices, falling back to
> the pre-block state) to correctly distinguish between actual writes
> and no-op writes. A no-op write MUST NOT remove `storage_changes`
> entries from earlier indices for the same slot.

> **Balance:**
> If an account's balance changes during a transaction, but its
> post-transaction balance is equal to its pre-transaction balance,
> then the change MUST NOT be recorded in `balance_changes`. The
> sender and recipient address MUST still be included in
> `AccountChanges`.

So four core cases produce **post-equals-pre** state (per tx or across
txs):

  1. **No-op `SSTORE`**: direct `SSTORE x` over `pre = x` (including
     `0 → 0`), or intra-tx round-trip `x → y → x`. Post-tx equals
     pre-tx → must be demoted to `storage_reads` (not
     `storage_changes`), without removing any earlier index's
     `storage_changes` entry for the same slot.
  2. **Reverted `SSTORE` inside `CALL` (or top-level `REVERT`)**:
     write `x → y` inside a frame that reverts; effective `post == pre`.
     Must not appear in `storage_changes` at this index; slot must be
     recorded in `storage_reads` (unless written at another index).
  3. **Cross-tx round-trip**: tx 1 writes `5 → 7`; tx 2 writes
     `7 → 5`. Post-block equals pre-block (`5`), but at each index
     `post ≠ pre-tx`. Per EIP-7928 (lines 218, 363–412), BOTH
     `(1, 7)` and `(2, 5)` MUST appear in `storage_changes` and the
     slot MUST NOT appear in `storage_reads`.
  4. **Balance round-trip / unchanged balance**: an account's balance
     changes during a transaction (e.g. `100 → 0 → 100`, a router
     receiving and forwarding `msg.value`, a reverted value-bearing
     `CALL`, or a zero-priority-fee coinbase credit) with
     `post == pre-tx`. Must NOT emit a `balance_changes` entry for
     that index, while keeping the address in `AccountChanges`.

**Historical finding (2026-05-09):** A 4-vs-2 split existed on the May
2026 pins: `geth`, `besu`, `erigon`, and `ethrex` correctly demoted
no-op `SSTORE` to `storage_reads`, whereas `nethermind` kept the slot
in `storage_changes` (and removed it from `storage_reads`) because
`HasStorageChangedDuringTx` only compared adjacent-instruction values,
and `reth`/`revm` omitted the slot from both `storage_reads` and
`storage_changes` because its journal-diff dropped unchanged slots and
never called `update_reads()`.

**2026-12-13 re-audit (`remediated: true`):** Both splits have been
**fixed upstream**, and all six clients are now aligned at source
level across all four cases:

| Client | 2026-12-13 Mechanism | Primary File:Line |
|---|---|---|
| geth | `dirtyStorage` pruned on `value == origin` (`GetCommittedState` pre-tx baseline); `StorageRead` recorded on load; `journalMutationState` diffs balance/nonce/code in `finaliseAmsterdam` | `core/state/state_object.go:184-284`, `core/state/statedb.go:877-960` |
| besu | `AccessLocationTracker` records slot/account touches across reverts and diffs post-tx `UpdateTrackingAccount` against pre-tx `getOriginalStorageValue`/`wrappedAccount` | `AccessLocationTracker.java:100-280`, `BlockAccessList.java:416-434` |
| erigon | `TransactionState.SetState`/journal drops reverted writes while keeping `ReadSet`; `BlockAccessListBuilder` nets writes against `storageReadValues` / prior-index write and balances against `balanceValue` / `initialBalanceValue` | `execution/state/versionedio.go:2997-3235`, `execution/state/journal.go:354-422` |
| evm2 (reth) | Replaced `revm` with `alloy-rs/evm2` v1.0.0; `State` retains un-journaled loaded accounts/slots across no-ops and `rollback`; `AccountChanges::visit` emits `storage_read`/`account_read` for unchanged entries | `evm/state/stream.rs:74-107`, `evm/bal/list.rs:120-168`, `evm/bal/changes.rs:247-302` |
| ethrex | `BlockAccessListRecorder` records read before write, checkpoints/restores writes on revert, runs `filter_net_zero_storage()`/`filter_net_zero_code()` at tx boundary, and filters balance round-trips in `build()` | `crates/common/types/block_access_list.rs:914-1063, 1399-1570` |
| nethermind | Rewrote BAL builder to per-tx `BlockAccessListAtIndex`/`AccountChangesAtIndex` tracking per-slot `PreTx` and `PreTxBalance`, with journaled `Restore` demoting reverted writes to reads | `BlockAccessLists/AccountChangesAtIndex.cs:230-268`, `BlockAccessListAtIndex.cs:115-140, 230-369` |

## Question

For each of the four cases above:

  1. **No-op `SSTORE`**: `SSTORE 5` over `pre = 5` (and `0 → 0`, or
     intra-tx `5 → 7 → 5`, or tx 2 no-op `7 → 7` after tx 1 wrote
     `5 → 7`). Is the slot in `storage_changes` or `storage_reads`
     (and are earlier-index writes preserved)?
  2. **Reverted `SSTORE` inside `CALL`**: `CALL` to a contract that
     does `SSTORE 7` then `REVERT`. Slot `pre = 5`, `post = 5`. Is the
     slot in `storage_changes`, `storage_reads`, or absent?
  3. **Cross-tx round-trip**: tx 1 writes `7` to slot, tx 2 writes `5`
     back. Slot pre-block = `5`, post-block = `5`. Per-tx-index
     entries: `(1, 7)`, `(2, 5)`. Are both in `storage_changes` and
     the slot absent from `storage_reads`?
  4. **Balance round-trip**: tx modifies an account's balance and
     restores it to `pre` (e.g., `pre = 100 → 0 → 100`, reverted value
     transfer, or zero-priority-fee coinbase). Is the address in
     `AccountChanges` with no `balance_changes` entry for that index?

## Hypotheses

*(Formed 2026-05-09 prior to initial source review.)*

- **H1.** No-op `SSTORE`: spec says `storage_reads`. All clients
  except besu likely correct (besu's `AccessLocationTracker` records
  every `SSTORE` event and may emit a no-op write into
  `storage_changes`).
- **H2.** Reverted `SSTORE`: the writes are journaled then rolled back
  at `REVERT`. `revm`/reth's post-hoc model captures the rolled-back
  state correctly. Per-opcode recorders need explicit revert handling
  (besu has journal/restore; ethrex has `checkpoint`/`restore`).
  Possible divergence: the slot may end up in `storage_changes` or in
  `storage_reads` (correct) or be omitted.
- **H3.** Cross-tx round-trip: initially ambiguous in the May 2026
  draft, but reading the `storage_changes` example in the EIP suggests
  both `(1, 7)` and `(2, 5)` belong in `storage_changes` (per-tx
  indices) and the slot is not in `storage_reads`. **All clients
  likely agree** on this case.
- **H4.** Balance round-trip: spec says balance unchanged → no
  `balance_changes` entry. Net-zero filters in erigon and ethrex catch
  this; besu's recorder catches it via `new != original`; geth's
  per-account finalise captures it via pre-tx balance comparison.
  nethermind's per-index dedup might or might not catch the
  round-trip. `revm`/reth's post-hoc state-delta only sees the net
  delta, so naturally aligns.

## Findings

### Spec

`vendor/EIPs/EIPS/eip-7928.md` (status `Last Call`,
`last-call-deadline: 2026-11-01`):

- **Uniqueness (lines 187–194):** a storage key MUST NOT appear in
  both `storage_changes` and `storage_reads` for the same account, and
  each `SlotChanges` entry MUST contain at least one `StorageChange`.
- **Storage (lines 206–218):** writes include `post ≠ pre` (including
  zeroing an existing non-zero slot); reads include `SLOAD`s not
  written and no-op `SSTORE`s (`post == pre`). Since May 2026, line
  218 was strengthened to resolve the H3 ambiguity explicitly:
  *"Implementations MUST compare each write against the storage value
  as of immediately before the current `block_access_index` (i.e., the
  cumulative state from all prior indices, falling back to the
  pre-block state) to correctly distinguish between actual writes and
  no-op writes. A no-op write MUST NOT remove `storage_changes` entries
  from earlier indices for the same slot."*
- **Balance (lines 220–243):** if an account's balance changes during
  a tx but `post == pre`, it MUST NOT be recorded in `balance_changes`
  while the address MUST remain in `AccountChanges` (line 235). Zero
  priority fees similarly include coinbase in `AccountChanges` without
  a `balance_changes` entry at that index (line 242).
- **Code / Nonce / Edge cases (lines 244–273):** unchanged post-tx
  code and nonce MUST NOT be recorded; reverted calls discard state
  changes while keeping accessed addresses and read/reverted-write
  storage keys in `storage_reads` (line 269); same-tx created and
  selfdestructed accounts convert read/modified slots to
  `storage_reads` unless written at another index (line 264). The
  reference STF (`build_bal`, lines 392–412) enforces disjointness via
  `sorted(data['storage_reads'] - set(data['storage_writes']))`.

### geth

**Confirmed spec-aligned (2026-05-09; re-verified 2026-12-13 on `v1.17.11-40-gd8087aba2`).**

*May 2026 audit:* `core/state/state_object.go:280-323` `finalise()`
explicitly compared `txPrestateVal` (from `GetCommittedState`) against
the post-execution value, excluding no-op writes from `StorageWrites`
so they surfaced in `storage_reads`.

*2026-12-13 re-audit:* geth refactored BAL construction into a per-tx
`stateAccessList *bal.ConstructionBlockAccessList` returned directly
by `StateDB.Finalise(rules)` (`core/state/statedb.go:831-834, 909-975`)
and merged across transactions via `ConstructionBlockAccessList.Merge`
(`core/types/bal/bal.go:158-195`). All four cases remain spec-aligned:

- **No-op `SSTORE` (direct and intra-tx `5 → 7 → 5`):**
  `stateObject.GetCommittedState(key)` (`core/state/state_object.go:184-224`)
  records `s.db.stateAccessList.StorageRead(s.address, key)` (line 187)
  and resolves the cumulative pre-tx baseline from `s.pendingStorage[key]`
  (prior committed tx in the same block) before `s.originStorage[key]` /
  trie reader. `SetState` (`state_object.go:228-239`) returns early on
  `prev == value`, and `setState` (`state_object.go:243-250`) executes
  `if value == origin { delete(s.dirtyStorage, key); return }`.
  `stateObject.finalise()` (`state_object.go:254-284`) only emits
  `StorageWrite` for slots remaining in `s.dirtyStorage`, so direct
  no-ops and intra-tx round-trips stay in `StorageReads`.
- **Reverted `SSTORE`:** `GetCommittedState` has already recorded
  `StorageRead` in `stateAccessList` (un-journaled). Journal revert
  calls `so.setState(key, prev, origin)`, pruning `dirtyStorage` when
  restored to `origin`. Slot stays in `StorageReads`.
- **Cross-tx round-trip & later no-op:** `finalise()` updates
  `s.pendingStorage[key] = value` (`state_object.go:276`), so tx 2's
  `GetCommittedState` sees `7` (not pre-block `5`). Writing `5` leaves
  `5 != 7` in `dirtyStorage`, emitting `(2, 5)` alongside `(1, 7)` on
  `Merge` (`bal.go:168-178`). A tx 2 no-op `7 → 7` puts `key` in tx 2's
  `StorageReads`, which `Merge` skips (`bal.go:179-183`) because
  `acc.StorageWrites[key]` already exists.
- **Balance round-trip:** `statedb.go:659` records `AccountRead(addr)`
  on load. `journalMutationState` (`core/state/journal.go:61-169`)
  stashes the pre-tx balance/nonce/code once on first mutation and
  clears the flag if all mutations revert. `finaliseAmsterdam` →
  `recordAccessListChanges` (`statedb.go:877-906`) checks
  `state.balanceSet && balance.Cmp(state.balance) != 0` (and symmetric
  checks for nonce and code), omitting net-zero balance changes while
  retaining the address.

### besu

**Confirmed spec-aligned (2026-05-09; re-verified 2026-12-13 on `main-rel-v26.12.0-1-g2e4ba6ee8a`).**

*May 2026 audit:* H1's concern about besu was refuted —
`AccessLocationTracker.java:168-181` compared `originalValue` against
`updatedValue` and demoted equal writes to reads.

*2026-12-13 re-audit:* The same diffing architecture remains intact
and was extended for shared-index system calls (`0` / `n+1`):

- **No-op `SSTORE` (direct and intra-tx `5 → 7 → 5`):** after
  pre-state gas validation (`remainingGas < accessCost`,
  `evm/.../operation/SStoreOperation.java:100-105`),
  `getStorageValue` (`AbstractOperation.java:173-181`) records
  `addSlotAccessForAccount(address, key)` in `AccessLocationTracker`.
  In `AccessLocationTracker.createPartialBlockAccessView(updater)`
  (`ethereum/core/.../mainnet/block/access/list/AccessLocationTracker.java:187-209`),
  each touched slot present in `account.getUpdatedStorage()` is
  compared against `account.getOriginalStorageValue(touchedSlot)`.
  Both `UpdateTrackingAccount.getOriginalStorageValue`
  (`UpdateTrackingAccount.java:301-310`) and
  `PathBasedWorldStateUpdateAccumulator.getPriorStorageValue`
  (`PathBasedWorldStateUpdateAccumulator.java:761-787`) always return
  a non-null `UInt256` (`UInt256.ZERO` when unset/cleared, or the
  prior tx's committed value). Hence `5 → 5`, `0 → 0`, and
  `5 → 7 → 5` all fail `isSet || isReset || isUpdate` and take the
  `else` branch: `accountBuilder.addStorageRead(slotKeyObj)` (line
  207).
- **Reverted `SSTORE`:** child frames revert their stacked
  `WorldUpdater` without removing entries from `AccessLocationTracker`,
  so `touchedSlots` retains the key while `updatedStorage` omits the
  reverted write (lines 138–141, 194–197), recording it as a
  `storageRead`.
- **Cross-tx round-trip & later no-op:** `AbstractBlockProcessor.java:317`
  calls `blockUpdater.markTransactionBoundary()` between transactions,
  so tx 2's `getOriginalStorageValue` sees tx 1's committed `7`. In
  `BlockAccessList.AccountBuilder` (`BlockAccessList.java:416-434`),
  `addStorageWrite` appends `(txIndex, value)` and removes `slot` from
  `slotReads`, while `addStorageRead` ignores slots already present in
  `slotWrites`. Both `(1, 7)` and `(2, 5)` are emitted for cross-tx
  round-trips, and a tx 2 no-op leaves `(1, 7)` intact without adding
  a duplicate read. Shared indices (`0`, `n+1`) additionally track
  `IndexStartAccount` (`AccessLocationTracker.java:214-280`) to net
  multi-call writes against index start.
- **Balance round-trip:** `AccessLocationTracker.java:164-185` emits
  `withPostBalance(newBalance)` only when
  `!newBalance.equals(wrappedAccount.getBalance())` (or
  `!newBalance.isZero()` for a newly created account), while
  `builder.getOrCreateAccountBuilder(address)` (line 124) always
  includes the touched address.

### erigon

**Confirmed spec-aligned (2026-05-09; re-verified 2026-12-13 on `v3.8.3-1605-gdc2e58c41e`).**

*May 2026 audit:* `execution/state/versionedio.go:1327-1336` cached
pre-tx slot values in `storageReadValues` and skipped writes matching
the original read value.

*2026-12-13 re-audit:* Erigon unified BAL assembly into
`BlockAccessListBuilder` (`execution/state/versionedio.go:2665-3260`)
fed by `TransactionState` (`execution/state/transaction_state.go`) and
`journal.go`. All four cases remain spec-aligned:

- **No-op `SSTORE` (direct and intra-tx `5 → 7 → 5`):**
  `TransactionState.SetState` (`transaction_state.go:1666-1689`) reads
  via `readStateForSet` (`read_paths.go:1439-1464`, recording the
  slot's pre-tx value in `s.reads`) and returns early without writing
  when `prev == value` (line 1680). For an intra-tx round-trip
  `5 → 7 → 5`, `WriteSet` carries final value `5`, and
  `accountState.applyWriteStorage` (`versionedio.go:3094-3105`) skips
  a first write whose value equals `account.storageReadValues[key]`,
  leaving the slot in `storageReads`.
- **Reverted `SSTORE`:** `journalEntry.revert` (`journal.go:383-422`)
  deletes or restores `s.writes` entries (`DelStorage` /
  `updateStorage`, `DelBalance` / `updateBalance`) while deliberately
  preserving `s.reads` (comment at lines 400–405). Thus a reverted
  write disappears from `writes.Storages()` while remaining in
  `rs.storage` → `storageReads`. Same-tx create+selfdestruct storage
  is similarly folded to reads by `WriteSet.zeroSameTxCreateDestructStorage`
  (`versionedio.go:1306-1320`).
- **Cross-tx round-trip & later no-op:** when a slot already has a
  prior-index write (`at >= 0`), `addStorageUpdate`
  (`versionedio.go:3203-3216`) compares against the last recorded
  write `sc.Changes[n-1].Value` (line 3211): a later tx no-op
  (`7 → 7` or `7 → 9 → 7`) matches `7` and returns early (preserving
  `(1, 7)` and keeping `storageReads` clear), whereas a cross-tx
  round-trip (`7 → 5`) differs from `7` and appends `(2, 5)`.
- **Balance round-trip:** `updateReadBalance` (`versionedio.go:3161-3173`),
  `applyWriteBalance` (`versionedio.go:3111-3140`), and
  `applyToBalance` (`versionedio.go:2997-3016`) track both
  `initialBalanceValue` and latest `balanceValue`, skipping intra-tx
  round-trips (`val.Eq(&account.balanceValue.Value)` or
  `len(entries) == 0 && val == initialBalanceValue`) while preserving
  cross-tx round-trips and keeping every touched address in `b.ac`.
  Intra-tx code round-trips are likewise cancelled at
  `transaction_state.go:1618-1631` and `versionedio.go:3027-3042`.

### evm2

**REMEDIATED UPSTREAM — spec-aligned on 2026-12-13 (`evm2` `v1.0.0`, `reth` `v2.12.1-116-g633973fb04`); previously VIOLATING under legacy `revm` (2026-05-09).**

*Historical May 2026 finding (`revm` `v106-84-gab63aab0` / `reth` `v2.1.0-105-g8ebfaff13`):*
Under legacy `revm`, journal-diff saw `old_value == new_value` for a
no-op `SSTORE`, produced no `EvmState` entry for the slot, and
`commit()` never called `update_reads()`. Consequently, the slot never
reached `into_alloy_account()` (`revm/crates/state/src/bal/account.rs:120-136`)
and was **omitted entirely** from both `storage_reads` and
`storage_changes` (same architectural gap as item #164).

*2026-12-13 re-audit (`alloy-rs/evm2` `v1.0.0` + `reth` `v2.12.1-116-g633973fb04`):*
`reth` replaced `revm` with `alloy-rs/evm2` (`vendor/reth/crates/ethereum/evm/src/executor.rs:165-171, 566-572, 648`; `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:389-394, 451-458`).
`evm2` redesigned transaction state and BAL streaming around an
overlay that retains **all** loaded accounts and storage slots
together with their transaction-boundary originals:

- **No-op `SSTORE` (direct `5 → 5`, `0 → 0`, and intra-tx `5 → 7 → 5`):**
  After EIP-2200 stipend and EIP-2929 cold-load gas checks in
  `sstore_with` (`vendor/evm2/crates/evm2/src/interpreter/instructions/host.rs:50-80`),
  `Host::sstore` (`vendor/evm2/crates/evm2/src/evm/mod.rs:2183-2215`)
  loads the slot into `account.storage.slots` via
  `StorageHandle::into_slot_with_skip_and_warm`
  (`evm/state/storage.rs:197-235`), inserting
  `StorageSlot { value: Tracked { original: 5, current: 5 }, .. }`,
  and calls `slot.write(*value)`. Even when `previous == value`
  (`StorageSlotHandle::set`, `evm/state/storage.rs:346-357`), the
  entry stays in `account.storage.slots`. On transaction commit
  (`CacheDB::commit`, `evm/db/cache.rs:158-162` → `BalContext::commit`,
  `evm/bal/bal_context.rs:182-187` → `AccountChanges::visit`,
  `evm/state/stream.rs:74-107`):

  ```rust
  // vendor/evm2/crates/evm2/src/evm/state/stream.rs:83-95
  for (&key, slot) in &storage.slots {
      let value = &slot.value;
      if slot.is_changed(storage.wiped) {
          sink.storage(StorageChange {
              address, key, original: value.original, current: value.current,
          })?;
      } else {
          sink.storage_read(address, key, value.original)?;
      }
  }
  ```

  Because `slot.is_changed(false)` checks `original != current`
  (`evm/state/storage.rs:63-65`), direct no-ops (`5 → 5`, `0 → 0`) and
  intra-tx round-trips (`5 → 7 → 5`) invoke `BalWriter::storage_read`
  (`evm/bal/list.rs:159-167`), which executes
  `self.bal.accounts.entry(address).or_default().storage.storage.entry(key).or_default()`.
  When materialized by `Bal::to_alloy_bal` (`evm/bal/list.rs:49-55`) or
  `StorageBal::into_vecs` (`evm/bal/account.rs:344-361`), empty
  `BalChanges` entries emit into `storage_reads` and non-empty ones
  into `storage_changes`.
- **Reverted `SSTORE`:** Loading an account (`evm/state/mod.rs:608-644`)
  or storage slot (`evm/state/storage.rs:197-235`) is un-journaled and
  is never evicted by `State::rollback` (`evm/state/mod.rs:891-933`),
  which only restores `slot.value.set_current(previous)` (line 917).
  Consequently, a reverted `SSTORE` leaves `original == current` in
  `account.storage.slots` and flows through `sink.storage_read` into
  `storage_reads`. Same-tx `SELFDESTRUCT` similarly zeroes loaded
  slots with `storage.wipe()` (`evm/state/mod.rs:980-1000`,
  `evm/state/storage.rs:247-261`), where `slot.is_changed(true)` is
  `!current.is_zero() == false`, routing them to `storage_reads`
  (tested in `evm/bal/list.rs:521-575`).
- **Cross-tx round-trip & later no-op:** `CacheDB::commit` updates the
  accepted overlay cache to `7` after tx 1, so tx 2 loads
  `original = 7`. Writing `5` passes `7 != 5` to `BalChanges::update`
  (`evm/bal/changes.rs:247-302`), which sees `last.block_access_index() != 2`
  and `last.value() (7) != 5` (lines 273–281) and pushes `(2, 5)`
  alongside `(1, 7)`. A tx 2 no-op `7 → 7` calls `BalWriter::storage_read`,
  where `entry(key).or_default()` preserves the existing `[(1, 7)]`
  changes without emitting a duplicate read.
- **Balance round-trip:** `AccountChanges::visit` (`evm/state/stream.rs:96-106`)
  routes unchanged accounts to `BalWriter::account_read` (inserting
  the address with empty change lists) and changed accounts to
  `AccountInfoBal::update` (`evm/bal/account.rs:220-236`), where
  `BalChanges::update_with_key` (`evm/bal/changes.rs:268-270`) returns
  early whenever `f(original_value) == f(&value)` and pops same-index
  reversions (lines 295–298). Zero-priority-fee coinbase is loaded via
  `host.state.account(&beneficiary)?.add_balance(beneficiary_reward)`
  (`vendor/evm2/crates/evm2/src/ethereum/mod.rs:821`), keeping coinbase
  in `AccountChanges` with no `balance_changes` entry.

### ethrex

**Confirmed spec-aligned (2026-05-09; re-verified 2026-12-13 on `v33.0.0-149-g7d85e3fe8`).**

*May 2026 audit:* `crates/common/types/block_access_list.rs:793-906`
`filter_net_zero_storage()` iterated `tx_initial_storage` at tx-end
and converted slots where `final_val == pre_value` to `storage_reads`.

*2026-12-13 re-audit:* Ethrex replaced full `BTreeMap` checkpoint
cloning with O(1) journal-length checkpoints and added parallel BAL
validation; all four cases remain spec-aligned across both sequential
building and parallel validation:

- **No-op `SSTORE` (direct and intra-tx `5 → 7 → 5`):** On Amsterdam,
  `tco_dispatch.rs:4409` gates its fast path to `fork < Fork::Amsterdam`,
  so all Amsterdam `SSTORE`s execute in
  `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:446-631`
  (and `crates/vm/levm/src/db/gen_db.rs:2709-2734`). After the
  pre-state gas gate, LEVM calls `recorder.record_storage_read(to, slot)`;
  only when `value != current_value` does it call
  `recorder.capture_pre_storage(to, slot, current_value)`
  (first-write-wins per tx) and `recorder.record_storage_write(to, slot, value)`.
  Thus direct no-ops leave only the read. For intra-tx `5 → 7 → 5`,
  `set_block_access_index` and `build()` run
  `filter_net_zero_storage()` (`block_access_list.rs:946-1007`), which
  truncates the current tx's suffix back to `boundary` (from
  `storage_writes_journal`), clears `reads_promoted_to_writes`, and
  inserts the slot into `storage_reads`.
- **Reverted `SSTORE`:** `BlockAccessListRecorder::checkpoint()` /
  `restore()` (`block_access_list.rs:1484-1570`) walks
  `storage_writes_journal` in reverse, truncating each slot's vector
  to `prev_len`; if a slot becomes empty (`prev_len == 0`), it removes
  the slot from `storage_writes` and inserts it into `storage_reads`
  (lines 1537–1546), while preserving `touched_addresses` and
  `storage_reads`.
- **Cross-tx round-trip & later no-op:** `set_block_access_index`
  clears `tx_initial_storage` and per-tx journals between indices
  (`block_access_list.rs:914-935`), so tx 2 captures `7` as its pre-tx
  baseline; writing `5` keeps both `(1, 7)` and `(2, 5)`. For a tx 2
  no-op (`7 → 7` or `7 → 9 → 7`), `filter_net_zero_storage` truncates
  only down to `boundary` (`len = 1`, preserving `(1, 7)`), and
  `build()` (`block_access_list.rs:1383-1388`) filters out any
  `storage_reads` entry that exists in `storage_writes` at any index.
- **Balance round-trip:** `gen_db.rs:2479-2480, 2511-2512` records
  `set_initial_balance` before every balance change; `build()`
  (`block_access_list.rs:1399-1428`) walks `changes_by_tx` with a
  rolling `prev_balance`, omitting indices where
  `initial_for_tx == final_for_tx` while keeping cross-tx round-trips
  and keeping the address in `touched_addresses`. Parallel BAL
  validation (`crates/vm/backends/levm/mod.rs:13759-13903, 14307-14735`)
  enforces symmetric no-op rejection against start-of-tx seeded values
  for balance, nonce, code, and storage.

### nethermind

**REMEDIATED UPSTREAM — spec-aligned on 2026-12-13 (`2.4.0-preview-g73e998f1ba`); previously VIOLATING (2026-05-09).**

*Historical May 2026 finding (`1.14.1-4180-g2b8b649217`):*
`Nethermind.Core/BlockAccessLists/BlockAccessList.cs:332-351`
`StorageChange()` unconditionally executed
`slotChanges.AddStorageChange(new(Index, after))` and
`accountChanges.RemoveStorageRead(key)` even when
`HasStorageChangedDuringTx` (`BlockAccessList.cs:478-517`, which only
compared adjacent-instruction values rather than pre-tx vs. post-tx)
returned `false`. As a result, no-op `SSTORE`s remained in
`storage_changes` instead of `storage_reads`.

*2026-12-13 re-audit (`2.4.0-preview-g73e998f1ba`):*
Nethermind completely replaced `BlockAccessList.cs` with per-tx
journaled slices (`BlockAccessListAtIndex` / `AccountChangesAtIndex`)
merged into `GeneratedBlockAccessList` / `GeneratedAccountChanges`,
driven by `TracedAccessWorldState`. All four cases are now
spec-aligned:

- **No-op `SSTORE` (direct `5 → 5`, `0 → 0`, and intra-tx `5 → 7 → 5`):**
  In `InstructionSStoreMetered`
  (`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:599-614, 785-792`),
  after pre-state access gas is consumed, `vm.WorldState.Get` reads
  the slot — which in `TracedAccessWorldState.GetStorageSlow`
  (`Nethermind.Evm/State/TracedAccessWorldState.cs:116-146`) records
  the slot via `AddStorageRead` (parallel) or
  `AddStorageReadUnchecked` (sequential, lines 140/143). When
  `currentValue == newValue`, `WorldState.Set` is not called (and even
  if called directly, `BlockAccessListAtIndex.AddStorageChange` at
  `BlockAccessListAtIndex.cs:232` returns early on `before == after`).
  For an intra-tx round-trip (`5 → 7 → 5`), `AccountChangesAtIndex.RecordStorageWrite`
  (`Nethermind.Core/BlockAccessLists/AccountChangesAtIndex.cs:230-268`)
  captures `slot.PreTx = before` on the first write (`!slot.HasPreTx`),
  compares `slot.PreTx != after` (line 244), and on restoration to
  `slot.PreTx` clears `slot.HasChange`, decrements `_storageChangeCount`,
  and adds the key back to `_storageReads` (lines 256–265):

  ```csharp
  // AccountChangesAtIndex.cs:244-265
  if (slot.PreTx != after)
  {
      slot.Change = new StorageChange(index, after);
      ...
  }
  else
  {
      if (hadChange)
      {
          slot.HasChange = false;
          slot.Change = default;
          _storageChangeCount--;
      }
      if (!_hasPendingRead || _pendingRead != key) _storageReads.Add(key);
  }
  ```

- **Reverted `SSTORE`:** `TracedAccessWorldState.TakeSnapshot` /
  `Restore` (`TracedAccessWorldState.cs:409-424`) delegates to
  `BlockAccessListAtIndex.Restore` (`BlockAccessListAtIndex.cs:306-369`).
  For `ChangeType.StorageChange` (lines 349–364), if `change.HasPrevious`
  it restores the prior in-tx change and removes the read; otherwise
  it calls `accountChanges.RemoveStorageChange(slot)` and
  `accountChanges.AddStorageRead(slot)` (with explicit EIP-7928
  comment at lines 359–362). Same-tx `DeleteAccount`
  (`BlockAccessListAtIndex.cs:254-298`) likewise moves all
  `StorageChanges` keys to `StorageReads`.
- **Cross-tx round-trip & later no-op:** each tx executes against a
  fresh `BlockAccessListAtIndex` slice (capturing the cumulative
  start-of-tx `PreTx` value) and merges monotonically into
  `GeneratedAccountChanges.Merge` (`GeneratedAccountChanges.cs:206-241`).
  Tx 1's `(1, 7)` and tx 2's `(2, 5)` are both appended to
  `GeneratedSlotChanges.Changes` while `_storageReads.Remove(kv.Key)`
  (line 229) and `if (!_storageChanges.ContainsKey(...))` (line 236)
  keep reads and changes disjoint and ensure a tx 2 no-op leaves
  `(1, 7)` intact.
- **Balance round-trip:** `BlockAccessListAtIndex.AddBalanceChange`
  (`BlockAccessListAtIndex.cs:115-140`) creates the account entry via
  `GetOrAddAccountChanges(address)`, returns early on `before == after`,
  captures `PreTxBalance ??= before` (line 126), and sets
  `accountChanges.BalanceChange = preTxBalance != after ? new BalanceChange(Index, after) : null`
  (lines 137–139). Unit tests covering all of these paths exist in
  `Nethermind.Core.Test/BlockAccessLists/AccountChangesAtIndexTests.cs`
  and `BlockAccessListJournalTests.cs`.

## Cross-reference table

### 2026-12-13 re-audit (all 6 clients aligned at source level)

| Case | spec (EIP-7928 Last Call) | geth | besu | erigon | evm2 (reth) | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Direct no-op `SSTORE` (`5 → 5`, `0 → 0`) | `storage_reads` | ✓ | ✓ | ✓ | ✓ *(fixed via evm2)* | ✓ | ✓ *(fixed via `AccountChangesAtIndex`)* |
| Intra-tx round-trip `SSTORE` (`5 → 7 → 5`) | `storage_reads` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Reverted `SSTORE` (`5 → 7`, `REVERT`) | `storage_reads` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Cross-tx round-trip (`tx1: 5 → 7`, `tx2: 7 → 5`) | `[(1, 7), (2, 5)]` in `storage_changes` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Later-tx no-op (`tx1: 5 → 7`, `tx2: 7 → 7`) | `[(1, 7)]` in `storage_changes`, not in reads | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Balance round-trip (`100 → 0 → 100` / reverted / 0-tip) | address in BAL, no `balance_changes` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

### Historical May 2026 baseline (pre-remediation 4-vs-2 split)

| Case | spec | geth | besu | erigon | revm (legacy) | ethrex | nethermind (legacy) |
|---|---|---|---|---|---|---|---|
| No-op `SSTORE` → reads | `storage_reads` | ✓ | ✓ | ✓ | **✗ omitted** | ✓ | **✗ in `storage_changes`** |
| Reverted `SSTORE` → reads | `storage_reads` | ✓ | ✓ | ✓ | likely ✗ omitted | ✓ | likely ✗ |
| Cross-tx round-trip | both in `storage_changes` | ✓ | ✓ | ✓ | depends | ✓ | ✓ |
| Balance round-trip | no entry | ✓ | ✓ | ✓ | ✓ | ✓ | likely ✓ |

## Empirical tests

### Fuzzing vectors

  * **F1 — No-op `SSTORE` (direct and intra-tx round-trip).**
    Pre-state: contract `0x...c0de` deployed with code
    `PUSH1 5; PUSH1 0; SSTORE; STOP` (`0x600560005500`) and committed
    `slot 0 = 5` (plus variant `PUSH1 7; PUSH1 0; SSTORE; PUSH1 5; PUSH1 0; SSTORE; STOP`
    and `0 → 0` variant). Trigger: value-0 EIP-1559 tx calling
    `0x...c0de`. Expected canonical outcome across all 6 clients on
    2026-12-13 pins: `0x...c0de` present in BAL with
    `storage_reads = [0x0]` and `storage_changes = []`. (Historical
    May 2026 divergence: `revm` omitted slot `0`, `nethermind` emitted
    slot `0` in `storage_changes`, producing 3 distinct
    `block_access_list_hash` values.)
  * **F2 — `SSTORE` inside `REVERT`.** Pre-state: contract with
    `slot 0 = 5` and code
    `PUSH1 7; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT`
    (`0x600760005560006000fd`). Trigger: tx calling the contract (and
    a variant via inner `CALL` whose caller succeeds). Expected
    canonical outcome across all 6 clients on 2026-12-13 pins: slot
    `0` in `storage_reads`, empty `storage_changes`.
  * **F3 — Cross-tx round-trip & later-tx no-op.** Pre-state:
    `slot 0 = 5`. Subcase F3a: tx 1 writes `7`, tx 2 writes `5` back.
    Expected canonical: `storage_changes = [[0, [[1, 7], [2, 5]]]]`,
    `storage_reads = []`. Subcase F3b: tx 1 writes `7`, tx 2 writes
    `7` (or `9` then `7`). Expected canonical:
    `storage_changes = [[0, [[1, 7]]]]`, `storage_reads = []`.
  * **F4 — Balance round-trip.** Pre-state: router contract `C` with
    balance `100` that forwards `msg.value` (`10 wei`) to recipient
    `D` (so `C` transitions `100 → 110 → 100` within tx 1), plus
    custom-chain zero-basefee/zero-tip sender round-trip and reverted
    value-bearing `CALL`. Expected canonical outcome across all 6
    clients: `C` (and reverted target) present in `AccountChanges`
    with empty `balance_changes`.

### Empirical anchor (2026-05-09, historical)

`probe/check_noop_sstore.go` originally drove geth (`HEAD 73944e329`)
against F1 (`0x600560005500` over committed `slot 0 = 5`), witnessing
`"storageReads": ["0x0"]` with no `"storageChanges"` (3/3 checks
passed, coinbase post-balance `23206`).

### Re-audit probe run (2026-12-13, geth `v1.17.11-40-gd8087aba2`)

Running the untouched May 2026 `probe/check_noop_sstore.go` against
`vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`) initially failed to
compile due to upstream geth API changes since May 2026:
`StateDB.Finalise` and `StateDB.Commit` now take `params.Rules`,
`StateDB.SetTxContext` now takes a third `blockAccessIndex uint32`
argument, `core.ApplyTransactionWithEVM` now takes `context.Context`
and returns `(*types.Receipt, *bal.ConstructionBlockAccessList, error)`
directly (removing `AddTransactionMutations` / `AddAccesses`), and
`BlockAccessList.JSONString()` was removed in favor of standard
`encoding/json` marshaling.

After updating `items/173/probe/check_noop_sstore.go` to the
2026-12-13 geth API, re-running it confirms geth continues to demote
F1 to `storageReads`:

```
$ cd vendor/go-ethereum && go run ../../items/173/probe/check_noop_sstore.go

=== C1: SSTORE 5 to slot already 5 (no-op write) ===
[
    {
        "address": "0x0000000000000000000000000000000000000001",
        "storageChanges": [],
        "storageReads": [],
        "balanceChanges": [
            {
                "blockAccessIndex": "0x1",
                "postBalance": "0x42d2"
            }
        ],
        "nonceChanges": [],
        "codeChanges": []
    },
    {
        "address": "0x000000000000000000000000000000000000c0de",
        "storageChanges": [],
        "storageReads": [
            "0x0"
        ],
        "balanceChanges": [],
        "nonceChanges": [],
        "codeChanges": []
    },
    {
        "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
        "storageChanges": [],
        "storageReads": [],
        "balanceChanges": [
            {
                "blockAccessIndex": "0x1",
                "postBalance": "0x56bc75e2d630de970"
            }
        ],
        "nonceChanges": [
            {
                "blockAccessIndex": "0x1",
                "postNonce": "0x1"
            }
        ],
        "codeChanges": []
    }
]

  PASS  C1: contract 0x000000000000000000000000000000000000c0DE present in BAL
  PASS  C1: no-op SSTORE slot in storageReads (spec-aligned demote)
  PASS  C1: no-op SSTORE slot NOT in storageChanges (spec-violation if true)

Done. Checks: 3  Failures: 0
```

Full 6-client runtime differential execution across F1–F4 on the
2026-12-13 pins has not been run in this re-audit; accordingly
`status` is set to `source-code-reviewed`.

## Mainnet reachability

Had the May 2026 splits shipped unpatched into Glamsterdam, both
no-op `SSTORE` (case 1) and reverted writes (case 2) would have fired
on day-1 canonical mainnet traffic — reentrancy guards toggling
`1 → 1`, idempotent setters, failed function calls rolling back
`SSTORE`s in reverted frames, and routers forwarding `msg.value` —
causing a three-way `block_access_list_hash` split (`{geth, besu,
erigon, ethrex}` vs. `nethermind` vs. `reth`). Because both
`nethermind` and `reth` (`evm2`) have fixed the divergences upstream
on the 2026-12-13 pins (`remediated: true`), the risk is closed at
source level pending 6-client differential fuzzing.

## Conclusion

**Remediated upstream (2026-12-13 re-audit, `status: source-code-reviewed`, `remediated: true`).**

1. **Historical May 2026 finding (4-vs-2 split):** `geth`, `besu`,
   `erigon`, and `ethrex` demoted no-op `SSTORE` (`post == pre-tx`)
   to `storage_reads`, whereas `nethermind` kept the slot in
   `storage_changes` (removing it from `storage_reads`) and
   `reth`/`revm` omitted the slot entirely from both lists.
2. **2026-12-13 re-audit (6-of-6 source-level agreement):**
   - **nethermind** (`2.4.0-preview-g73e998f1ba`): **FIXED.** Replaced
     legacy `BlockAccessList.cs` with per-tx `BlockAccessListAtIndex`
     / `AccountChangesAtIndex`, which records reads on `WorldState.Get`,
     tracks per-slot `PreTx` and `PreTxBalance`, demotes intra-tx
     restorations and `Restore`d writes to `StorageReads`, and merges
     per-tx slices monotonically into `GeneratedBlockAccessList`.
   - **reth / evm2** (`v2.12.1-116-g633973fb04` / `evm2` `v1.0.0`):
     **FIXED.** `reth` replaced `revm` with `alloy-rs/evm2`, whose
     transaction overlay retains every loaded account and storage slot
     across no-ops and `State::rollback` and streams unchanged slots
     through `AccountChanges::visit` → `BalWriter::storage_read` into
     `storage_reads`, while `BalChanges::update` nets intra-tx
     round-trips and preserves cross-tx round-trips.
   - **geth, besu, erigon, ethrex**: remain spec-aligned across direct
     no-op `SSTORE`, intra-tx write-then-restore, reverted `SSTORE`,
     cross-tx round-trip, later-tx no-op, and balance round-trip
     surfaces (with EIP-7928 Last Call line 218 now explicitly
     codifying the cumulative pre-tx baseline rule).
3. **Probe & status:** `items/173/probe/check_noop_sstore.go` was
   updated for `go-ethereum` `v1.17.11-40-gd8087aba2` and passes (3/3)
   witnessing canonical `storageReads` demotion on geth. Because full
   6-client differential execution of F1–F4 on the 2026-12-13 pins is
   still pending, status is `source-code-reviewed` with
   `remediated: true` and original `impact: mainnet-glamsterdam` /
   `splits: [nethermind, reth]` preserved for the remediated-findings
   ledger.
