---
status: source-code-reviewed
impact: mainnet-glamsterdam
last_update: 2026-12-13
builds_on: [88, 95, 150, 160]
eips: [EIP-6780, EIP-7928, EIP-8246]
splits: [nethermind, reth]
# main_md_summary: EIP-7928 + EIP-8246 SELFDESTRUCT-in-tx requires no nonce/code changes, balance_changes iff post-finalization != pre-tx balance, and intra-tx storage writes demoted to storage_reads. May 2026 pin had nethermind and reth/revm recording nonce/code changes and failing storage demotion (4-vs-2); remediated upstream on 2026-12-13 pins (reth migrated to alloy-rs/evm2 v1.0.0; nethermind refactored DeleteAccount in BlockAccessListAtIndex; all 6 clients align on EIP-7928 + EIP-8246).
remediated: true
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 165: EIP-7928 SELFDESTRUCT-in-tx BAL semantics

## Summary

**Remediated upstream (re-audited 2026-12-13).** All six execution clients
now implement the updated EIP-7928 + EIP-8246 Amsterdam `SELFDESTRUCT`
block-access-list semantics consistently at the source level.

### Spec evolution (May 2026 → December 2026)

In May 2026, EIP-7928 §"Edge Cases" specified pre-EIP-8246 burn semantics:

> **SELFDESTRUCT (in-transaction) [May 2026]:** Accounts destroyed within a
> transaction MUST be included in `AccountChanges` without nonce or code
> changes. However, if the account had a positive balance pre-transaction,
> the balance change to zero MUST be recorded. Storage keys within the
> self-destructed contracts that were modified or read MUST be included as
> a `storage_reads` entry.

Between May and December 2026, **EIP-8246** (*Remove SELFDESTRUCT Burn*,
`vendor/EIPs/EIPS/eip-8246.md`, Last Call 2026-11-04) was activated in
Amsterdam across all six clients, and **EIP-7928** §"Edge Cases (Normative)"
(`vendor/EIPs/EIPS/eip-7928.md:264`) was updated to match:

> **SELFDESTRUCT (in-transaction) [Dec 2026]:** Accounts created within a
> transaction whose `SELFDESTRUCT` in that same transaction is not reverted
> MUST be included in `AccountChanges`. Their balance, nonce and code after
> transaction finalization are compared with their pre-transaction values.
> Fields that differ MUST be recorded, and unchanged fields MUST NOT be
> recorded. Storage keys read or modified in those accounts count as reads
> for the transaction and MUST be included in `storage_reads`, unless the
> key has a recorded storage change at any index, in which case it appears
> only in `storage_changes`.

Combined with EIP-6780 (`vendor/EIPs/EIPS/eip-6780.md`) and EIP-8246
(`vendor/EIPs/EIPS/eip-8246.md:34-49`):

- **Pre-existing contracts** (not created in the same transaction) executing
  `SELFDESTRUCT` are **not** marked for self-destruction: balance transfers to
  a non-self beneficiary (no-op if `beneficiary == self`), and standard BAL
  recording applies.
- **Same-tx created + `SELFDESTRUCT`'d contracts** (not reverted) have
  nonce reset to `0`, code cleared, all storage cleared, and **balance
  preserved** at transaction finalization (with EIP-161 deleting empty
  zero-balance accounts). Therefore for contract `C` at tx index `i`:
  1. **Rule 1 (Address inclusion):** `C` (and the beneficiary, line 107) MUST
     appear in `AccountChanges`.
  2. **Rule 2 (`nonce_changes = []`):** Post-finalization nonce (`0`) equals
     pre-tx nonce (`0`, enforced by EIP-684 creation collision) → MUST NOT
     record `nonce_changes` for tx `i`.
  3. **Rule 3 (`code_changes = []`):** Post-finalization code (empty) equals
     pre-tx code (empty, enforced by EIP-684) → MUST NOT record `code_changes`
     for tx `i`, even when runtime bytecode was deployed and subsequently
     destroyed in the same transaction.
  4. **Rule 4 (Balance diff under EIP-8246):** Record `(i, post_balance)` in
     `balance_changes` **iff** `post_balance != pre_tx_balance`:
     - Pre-tx `> 0`, swept to other (`post = 0`) → `[(i, 0)]`.
     - Pre-tx `0`, endowed `> 0` + `SELFDESTRUCT(self)` (or credited later in
       tx, including as coinbase fee recipient) → `[(i, post_balance)]`.
     - Pre-tx `B > 0`, `0` endowment + `SELFDESTRUCT(self)` (`post = B`) →
       omitted (net-zero).
     - Pre-tx `0`, swept to other (`post = 0`) → omitted (net-zero).
  5. **Rule 5 (Storage demotion & cross-tx precedence):** Intra-tx storage
     reads and writes to `C` count as reads and appear in `storage_reads`,
     **unless** the slot has a recorded `storage_changes` entry at any index
     in the same block (e.g. `C` is recreated via `CREATE2` in a later tx and
     the slot is written), in which case it appears only in `storage_changes`
     (`eip-7928.md:192,264`).

### Historical May 2026 finding vs 2026-12-13 remediation

- **May 2026 pin (`splits: [nethermind, reth]`):** `reth/revm`
  (`vendor/revm/crates/state/src/bal/account.rs:56–71,215–232,339–347`)
  violated rules 2, 3, and 5 by comparing against `empty_info` (recording
  spurious `nonce_changes` / `code_changes`) and recording destroyed slots as
  writes-to-zero. `nethermind` (`BlockAccessList.cs:291–330`) had an
  unfiltered `DeleteAccount` path that preserved/leaked nonce/code entries,
  dropped destroyed writes instead of demoting them to reads, and lacked a
  pre-balance guard. `geth`, `besu`, `erigon`, and `ethrex` agreed on
  rules 2–3, with `geth` empirically verified on rules 2–5.
- **2026-12-13 re-audit (`remediated: true`):**
  - **reth** replaced `revm` with `alloy-rs/evm2` v1.0.0: `finalize_transaction()`
    now resolves EIP-8246 survivors / deletions and wipes/zeroes storage
    *before* `BalWriter` diffs `original` vs `present`, fixing rules 2, 3, 4,
    and 5 completely.
  - **nethermind** refactored BAL construction into `BlockAccessListAtIndex` +
    `TracedAccessWorldState`: `DeleteAccount` now explicitly demotes
    `StorageChanges` to `StorageReads`, clears `NonceChange` and `CodeChange`,
    and nets balance via `PreTxBalance` across `DeleteAccount` + EIP-8246
    `CreateAccount`, fixing rules 2, 3, 4, and 5 completely.
  - **geth**, **besu**, **erigon**, and **ethrex** all updated their
    finalization and BAL pipelines for EIP-8246 + EIP-7928 and align on all
    five rules.

## Question

For a transaction `i` in an Amsterdam block (EIP-6780 + EIP-7928 + EIP-8246)
that executes `SELFDESTRUCT` on a contract `C`:

1. Is `C` (and the beneficiary) present in `AccountChanges`?
2. For same-tx created + destroyed `C`, are `nonce_changes` and `code_changes`
   empty at index `i` (including when `CREATE`/`CREATE2` deployed runtime
   bytecode before a same-tx call executed `SELFDESTRUCT`)?
3. Does `balance_changes` contain `(i, post_balance)` iff
   `post_balance != pre_tx_balance` across all EIP-8246 cases (sweep to other,
   self-beneficiary preserving balance, pre-funded unchanged self-beneficiary,
   post-destruct credit, and coinbase priority-fee credit)?
4. Are intra-tx storage writes to `C` (both before and after `SELFDESTRUCT`
   within tx `i`) demoted to `storage_reads` rather than `storage_changes`,
   while respecting cross-tx precedence if a later tx recreates `C` via
   `CREATE2` and writes the same slot?
5. Do pre-existing contracts executing `SELFDESTRUCT` remain undestroyed per
   EIP-6780, recording normal balance/storage diffs without triggering rules
   2–5?

## Hypotheses

### Historical May 2026 hypotheses (preserved)

- **H1.** ethrex matches the spec exactly via `track_selfdestruct()`.
- **H2.** geth matches the spec on the balance branch (`txPreBalance > 0`);
  storage writes-to-reads conversion needs verification.
- **H3.** besu does not convert storage writes to reads on `SELFDESTRUCT`
  (entries leak into `storage_changes`). *(Refuted on 2026-12-13 pin.)*
- **H4.** nethermind's `DeleteAccount` LIFO walk preserves nonce/code changes
  and omits storage demotion. *(Confirmed on May 2026 pin; remediated by
  2026-12-13.)*
- **H5.** erigon's net-zero balance filter coincidentally aligns on balance;
  rule 5 demotion needs verification. *(Explicitly implemented via
  `zeroSameTxCreateDestructStorage` by 2026-12-13.)*
- **H6.** revm/reth's `update_selfdestruct()` violates rules 2, 3, and 5.
  *(Confirmed on May 2026 revm pin; remediated via migration to `evm2` v1.0.0.)*
- **H7.** EIP-6780 restricts destruction (and therefore rules 2–5) to same-tx
  `CREATE`/`CREATE2`-then-`SELFDESTRUCT`.

### 2026-12-13 re-audit hypotheses (EIP-8246 + evm2)

- **H8.** Migrating `reth` from `revm` to `alloy-rs/evm2` v1.0.0 eliminates
  reth's rules 2, 3, and 5 violations because `State::finalize_transaction`
  materializes the EIP-8246 post-state before `BalWriter` visits the overlay.
- **H9.** `nethermind`'s refactor to `BlockAccessListAtIndex.DeleteAccount`
  and `TransactionProcessor.DestroyAccount` resolves its May 2026 rules 2–5
  violations, including pre-funded EIP-8246 balance-unchanged round-trips.
- **H10.** Under EIP-8246, a contract that survives with non-zero balance
  (`SELFDESTRUCT(self)` or post-destruct credit) might bypass zero-balance
  deletion branches and leak `storage_changes`, `nonce_changes`, or
  `code_changes` in clients that previously tied BAL cleanup to account
  deletion (notably `besu`, `erigon`, `geth`, `nethermind`, `ethrex`).

## Findings

### geth

**Historical (2026-05-09):** Confirmed spec-aligned on rules 2–5 via
`statedb.go:873–896` (`selfDestructed` skipped `obj.finalise()`, checked
`!obj.txPreBalance.IsZero()`, and relied on `stateReadList` for rule 5
demotion; empirically witnessed 15/15 PASS in `probe/check_selfdestruct_bal.go`).

**2026-12-13 re-audit (`v1.17.11-40-gd8087aba2`): Confirmed spec-aligned on
all EIP-7928 + EIP-8246 rules (rules 1–5 + empirical witness 34/34 PASS).**

- **Opcode (`vendor/go-ethereum/core/vm/instructions.go:932–975`,
  `opSelfdestruct6780`):** Checks `newContract := evm.StateDB.IsNewContract(this)`
  (line 941). When `newContract` is true, moves balance if `this != beneficiary`,
  skips the self-beneficiary balance burn when `evm.chainRules.IsAmsterdam`
  (lines 948–955, EIP-8246), and calls `evm.StateDB.SelfDestruct(this)` (line
  956). For `!newContract`, only transfers when `this != beneficiary` (lines
  960–963) without marking `selfDestructed`. Emits EIP-7708 transfer logs only
  when `!balance.IsZero() && this != beneficiary` (lines 966–968).
- **Finalization (`vendor/go-ethereum/core/state/statedb.go:909–976`,
  `finaliseAmsterdam`):** For `case obj.selfDestructed:` (lines 926–944):
  - If `!obj.Balance().IsZero()` (EIP-8246 survivor), replaces `s.stateObjects[addr]`
    with a fresh `newObject(s, obj.address, obj.origin)` carrying only
    `obj.Balance()` (nonce `0`, `EmptyCodeHash`, empty storage) and calls
    `s.markUpdate(addr)` (lines 933–937).
  - If `obj.Balance().IsZero()`, deletes `s.stateObjects[addr]`, marks deleted,
    and records in `stateObjectsDestruct` (lines 938–944).
  - In **both** branches, `obj.finalise()` is **not** called, so
    `s.stateAccessList.StorageWrite(...)` (`state_object.go:281–283`) is never
    emitted for any dirty slot.
- **BAL metadata diff (`statedb.go:877–906`, `recordAccessListChanges`):**
  Reads post-finalization `balance`, `nonce`, `code` from `s.stateObjects[addr]`
  (or `0` / `0` / `nil` if deleted) and compares against the pre-tx originals
  stashed on first mutation in `journal.go:139–172` (`stashBalance`,
  `stashNonce`, `stashCode`).
  - Rule 2 & 3: Post-finalization `nonce == 0 == state.nonce` and `code == nil == state.code`
    → no `NonceChange` or `CodeChange`, even if runtime code was deployed
    before same-tx destruction.
  - Rule 4: Emits `BalanceChange(blockAccessIndex, addr, balance)` iff
    `state.balanceSet && balance.Cmp(state.balance) != 0` — exact for all
    EIP-8246 survivor, pre-funded unchanged, and swept-to-zero cases.
- **Storage demotion & cross-tx merge (`state_object.go:184–188`,
  `core/types/bal/bal.go:158–195`):** Every `SLOAD` and `SSTORE` calls
  `GetCommittedState(key)`, which records `stateAccessList.StorageRead(addr, key)`.
  Because `obj.finalise()` is skipped, all touched/written slots remain in
  `StorageReads`. At block assembly, `ConstructionBlockAccessList.Merge`
  (`bal.go:177`) deletes a slot from `StorageReads` if any other transaction
  writes it.
- **Revert safety (`journal.go:507–512`):** `selfDestructChange.revert` resets
  `obj.selfDestructed = false` on frame revert.
- **Upstream tests (`core/eip7928_test.go:1159–1289`):** Explicit coverage of
  `TestBALSelfDestructBeneficiaryWithValueTransfer`,
  `TestBALSelfDestructPreExistingContract`,
  `TestBALSelfDestructToSelfKeepsBalance`,
  `TestBALSelfDestructToSelfPrefundedUnchanged`, and
  `TestBALSelfDestructStorageRead`.

### besu

**Historical (2026-05-09):** Inferred spec-aligned on rules 2–3; rule 5
demotion was suspected missing (H3).

**2026-12-13 re-audit (`main-rel-v26.12.0-1-g2e4ba6ee8a`): Confirmed
spec-aligned on all EIP-7928 + EIP-8246 rules (rules 1–5; H3 refuted).**

- **Opcode (`SelfDestructOperation.java:125–152` and V2
  `SelfDestructOperationV2.java:103–125`):** Computes
  `willBeDestroyed = !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress())`.
  Sweeps balance via `decrementBalance` + `incrementBalance` (net no-op on
  self-beneficiary). When `willBeDestroyed`, calls `frame.addSelfDestruct(...)`
  and only zeroes balance when `!gasCalculator().isSelfDestructBalancePreserved()`
  (`AmsterdamGasCalculator.java:380` returns `true` for EIP-8246).
- **Finalization (`TopLevelTransactionSupport.java:199–213`,
  `MainnetTransactionProcessor.java:667–674`):**
  1. `topLevelSupport.settleSelfDestructs(worldState, effectiveSelfDestructs)`
     runs after `creditCoinbase`. Under EIP-8246 (`isSelfDestructBalancePreserved()`),
     it executes `account.setNonce(0L)`, `account.setCode(Bytes.EMPTY)`, and
     `account.clearStorage()` while leaving balance intact.
  2. `UpdateTrackingAccount.clearStorage()` (`UpdateTrackingAccount.java:341–347`)
     sets `storageWasCleared = true` and calls `updatedStorage.clear()`. On the
     EVM V2 journal path, `JournalAccountV2.clearStorage()`
     (`JournalAccountV2.java:338–347`) increments `storageEpoch` so prior dirty
     slots report `isWritten == false`, and `settleSelfDestructs` runs on the
     post-commit `StackedUpdater`.
  3. `worldState.clearAccountsThatAreEmpty()` (line 670) deletes accounts whose
     final balance is zero (EIP-161).
- **BAL view construction (`AccessLocationTracker.java:100–212`):** Runs *after*
  `settleSelfDestructs` and `clearAccountsThatAreEmpty`:
  - **Zero-balance deleted branch (`isDeleted == true`, lines 137–148):**
    Emits all `touchedSlots` as `StorageRead` (rule 5), omits nonce/code
    (rules 2–3), and emits `withPostBalance(Wei.ZERO)` iff
    `findOriginalAccount(stackedUpdater, address)` (lines 306–316, walking up
    to the parent block updater) had a non-zero pre-tx balance (rule 4).
  - **EIP-8246 surviving positive-balance branch (`isDeleted == false`, lines
    151–209):** `newNonce == 0` and `code == Bytes.EMPTY` (`hasCode() == false`,
    `getCodeHash() == Hash.EMPTY`), so neither `withNonceChange` nor
    `withNewCode` fires (rules 2–3). Balance is compared against
    `wrappedAccount.getBalance()` (or `0` for new accounts), emitting
    `withPostBalance(newBalance)` iff changed (rule 4). Because `clearStorage()`
    emptied `updatedStorage`, every slot in `touchedSlots` (populated by
    `SStoreOperation.java:160` / `SStoreOperationV2.java:145` and `SLOAD`) hits
    `!present` (line 194) and calls `accountBuilder.addStorageRead(slotKeyObj)`
    (rule 5).
- **Cross-tx merge (`BlockAccessList.java:416–434`):** `AccountBuilder.addStorageWrite`
  removes the slot from `slotReads`, preserving rule 5 uniqueness across txs.

### erigon

**Historical (2026-05-09):** Inferred spec-aligned on rules 2–4; rule 5
demotion was flagged as missing.

**2026-12-13 re-audit (`v3.8.3-1605-gdc2e58c41e`): Confirmed spec-aligned on
all EIP-7928 + EIP-8246 rules (rules 1–5).**

- **Opcode (`vendor/erigon/execution/vm/instructions.go:1514–1557`,
  `opSelfdestruct6780`):** Checks `clearContract := ts.ContractCreatedInTx(self)`.
  Skips `SubBalance` on self-beneficiary under `rules.IsAmsterdam` (line 1531,
  EIP-8246), transfers to `beneficiaryAddr` if `toOtherAccount`, and calls
  `ts.Selfdestruct(self, rules.IsAmsterdam)` when `clearContract` (line 1544).
- **State write-set (`execution/state/transaction_state.go:1762–1827`):**
  With `preserveBalance == true`, `selfdestruct` records `SelfDestructPath=true`,
  `IncarnationPath=0`, and a non-deleted `BalancePath` cell holding
  `prevBalance` (line 1819), keeping the account alive for any later same-tx
  credit (including coinbase priority fees).
- **Write-set finalization (`execution/state/versionedio.go:1297–1381`,
  `execution/state/transaction_state.go:2140–2314`):**
  1. `ws.Finalize()` runs `zeroSameTxCreateDestructStorage()`
     (`versionedio.go:1306–1320`), setting every `ws.storage[addr]` slot value
     to zero for same-tx create+selfdestruct contracts, followed by `Snapshot()`
     (`versionedio.go:1358–1378`), which drops `address`, `nonce`, `code`,
     `codeHash`, and `codeSize` whenever `sd == true` (enforcing rules 2 & 3).
  2. Under `chainRules.IsAmsterdam`, `publishCreateDestructAsBalances(writes)`
     (`transaction_state.go:2178–2213`) rewrites surviving create+destruct
     accounts into balance-only writes (`EmptyCodeHash`, `balance`, no nonce/code;
     deletes `writes.storage[addr]` when `!existed` and preserves zeroed slots
     when `existed && balance > 0`).
  3. `withholdCreatedEmptyAccounts` (`transaction_state.go:2289–2314`) and
     `encodeExistingEmptyRemovals` (`transaction_state.go:2232–2282`, using
     `createdSelfDestructEmpty` → `SetContractRemoval`) clean up zero-balance
     accounts.
- **BAL builder (`execution/state/versionedio.go:2687–3266`,
  `BlockAccessListBuilder.Add`):**
  - Rule 1: `rs.access` (`MarkAddressAccess` at `vm/evm.go:677`,
    `transaction_state.go:2540`) and `rs.balance`/`rs.storage` guarantee `C`
    and its beneficiary appear in `b.ac` even when `withholdCreatedEmptyAccounts`
    drops all writes.
  - Rules 2 & 3: No nonce or code writes survive `Snapshot()` /
    `publishCreateDestructAsBalances`.
  - Rule 4: `applyWriteBalance` (`versionedio.go:3111–3140`) and
    `applyToBalance` (`versionedio.go:2997–3016`) net writes against
    `initialBalanceValue` and `balanceValue`, omitting net-zero balance changes
    (including pre-funded unchanged self-destruct-to-self) while preserving
    genuine depletions and EIP-8246 balance increases across single and
    multi-tx blocks.
  - Rule 5: `SSTORE` records the slot's pre-tx read (`0`) in `rs.storage`
    (`read_paths.go:677–702,1468–1470`), populating `account.storageReadValues[key] = 0`
    and `account.storageReads`. When zeroed writes remain (`existed && balance > 0`),
    `applyWriteStorage` (`versionedio.go:3094–3105`) sees `val == origVal == 0`
    and returns early without adding a `StorageChange`; if a later tx writes a
    non-zero value to the slot, `addStorageUpdate` calls `removeStorageRead`
    (`versionedio.go:3205`).

### evm2

**Historical (2026-05-09, legacy `revm` `v106-84-gab63aab0`):** Confirmed
**spec-VIOLATING** on rules 2, 3, and 5 (`vendor/revm/crates/state/src/bal/account.rs:56–71,215–232,339–347`):
`update_selfdestruct()` called `AccountInfoBal::update()` with `empty_info`
against pre-finalization state (emitting spurious `nonce_changes = [(i, 0)]`
and `code_changes = [(i, empty_code)]`) and recorded destroyed storage slots
as writes-to-zero rather than demoting them to `storage_reads`.

**2026-12-13 re-audit (`reth v2.12.1-116-g633973fb04` + `alloy-rs/evm2 v1.0.0`):
REMEDIATED — confirmed spec-aligned on all EIP-7928 + EIP-8246 rules (rules
1–5; H8 confirmed).**

`reth` replaced `revm` with `alloy-rs/evm2` v1.0.0 and delegates BAL building
directly to `evm2`'s `BalContext` (`vendor/reth/crates/ethereum/evm/src/execution.rs:96,157`,
`executor.rs:648`):

- **Opcode (`vendor/evm2/crates/evm2/src/evm/mod.rs:2252–2294`, `selfdestruct`):**
  Computes `should_destroy = !features.contains(EvmFeatures::EIP6780) || account.is_created()`
  (line 2267). Transfers balance when `contract != target`; skips the
  self-beneficiary burn when `self.feature(EvmFeatures::EIP8246)` is active
  (line 2276); marks `AccountFlags::DESTROYED` via `mark_destructed()` when
  `should_destroy` (line 2284). Rollback restores `previous_flags`
  (`state/mod.rs:900–909`).
- **Transaction finalization (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:960–1011`,
  `finalize_transaction`):** Runs *before* the BAL writer observes the
  transaction overlay:
  - For each account with `AccountFlags::DESTROYED`, computes
    `survives = eip8246 && !account.balance().is_zero()` (line 986).
  - If `survives`, calls `account.reset_selfdestructed_for_finalization()`
    (`state/account.rs:704–707`), setting
    `present = Some(empty_account().with_balance(balance))` (nonce `0`,
    `KECCAK256_EMPTY`, preserved balance).
  - Otherwise calls `account.delete_for_finalization()`
    (`state/account.rs:692–694`), setting `present = None`.
  - For storage (lines 997–999), calls `storage.zero_loaded()` (when
    `survives && discards_storage()`, `state/storage.rs:257–261`) or
    `storage.wipe()` (`state/storage.rs:247–250`, setting `wiped = true` and
    calling `zero_loaded()`). Every loaded slot has its `current` value reset
    to `Word::ZERO`.
- **State-change streaming (`state/stream.rs:74–107`, `state/storage.rs:63–65`):**
  `AccountChanges::visit` checks `slot.is_changed(storage.wiped)`:
  - When `storage.wiped == true`, `!current.is_zero()` is `false` (all
    `current == 0`).
  - When `storage.wiped == false` (`survives && discards_storage()`), newly
    created accounts loaded slots with `original == 0` (`state/mod.rs:834`,
    `storage.rs:226`) and `zero_loaded()` set `current = 0`, so
    `original != current` is `false`.
  - In both cases, every loaded or written storage slot emits
    `sink.storage_read(address, key, value.original)` instead of
    `sink.storage(...)` (rule 5).
  - Because `self.selfdestructed == true`, `is_info_changed()` is `true`
    (`stream.rs:62–64`), so `sink.account(...)` is always invoked (rule 1).
- **BAL commit (`evm/bal/list.rs:92–168`, `BalWriter`; `evm/bal/account.rs:220–236`;
  `evm/bal/changes.rs:258–302`):**
  - `BalWriter::account` compares `change.original.unwrap_or(&absent)` against
    `change.current.unwrap_or(&absent)` (where `absent = AccountInfo::default()`
    has balance `0`, nonce `0`, `KECCAK256_EMPTY`).
  - Rules 2 & 3: Both pre-tx `original` and finalized `current` have
    `nonce == 0` and `code_hash == KECCAK256_EMPTY`, so `nonce.update` and the
    `code_hash` branch emit nothing.
  - Rule 4: `balance.update(index, &original.balance, present.balance)` emits
    `(index, post_balance)` iff `post_balance != original.balance`, matching
    every EIP-8246 case including multi-tx sequences (`BalChanges::update_with_key`,
    `changes.rs:258–302`).
  - Rule 5: `BalWriter::storage_read` inserts an empty `BalChanges` via
    `entry(key).or_default()`, which `to_alloy_bal()` (`list.rs:49–55`) places
    in `storage_reads` iff no transaction in the block recorded a write for
    `key`. Unit tests `commit_selfdestruct_uses_finalized_post_state` and
    `commit_records_wiped_slot_zeroing_as_read` (`list.rs:521–575`) plus
    `eip8246_selfdestruct_preserves_balance_at_finalization` (`evm/mod.rs:4823–4882`)
    cover these invariants directly.

### ethrex

**Historical (2026-05-09):** Confirmed spec-aligned on all rules via
`track_selfdestruct()` (`hooks/default_hook.rs:479`).

**2026-12-13 re-audit (`v33.0.0-149-g7d85e3fe8`): Confirmed spec-aligned on
all EIP-7928 + EIP-8246 rules (rules 1–5).**

- **Opcode (`vendor/ethrex/crates/vm/levm/src/opcode_handlers/system.rs:1035–1180`,
  `OpSelfdestructHandler::eval`):** Performs two-phase EIP-7928 gas validation
  under Amsterdam (lines 1048–1099), records `beneficiary` and `to` as touched
  and captures `initial_balance` when `balance > 0` (lines 1079–1085). Under
  EIP-8246 (`fork >= Fork::Amsterdam`), skips `vm.transfer` when
  `to == beneficiary` (line 1128) and skips balance zeroing (line 1137), while
  calling `vm.substate.add_selfdestruct(to)` only when
  `vm.substate.is_account_created(&to)` (lines 1133, 1146).
- **Finalization (`crates/vm/levm/src/hooks/default_hook.rs:388–393,557–629`,
  `delete_self_destruct_accounts`):** Runs *after* `refund_sender` and
  `pay_coinbase` (so a coinbase contract retains its priority fee). Under
  Amsterdam (`lines 600–612`), preserves `account.info.balance`, resets
  `nonce = 0`, sets `code_hash = *EMPTY_KECCAK_HASH`, clears `account.storage`,
  marks destroyed/modified, and calls
  `recorder.track_selfdestruct(*address, preserve_balance /* true */)` (lines
  622–625).
- **BAL cleanup (`crates/common/types/block_access_list.rs:1747–1822`,
  `track_selfdestruct`):**
  - Rule 1: `address` remains in `touched_addresses`.
  - Rules 2 & 3: Removes all entries at `idx` from `nonce_changes` (lines
    1751–1756) and `code_changes` (lines 1790–1795).
  - Rule 4: With `preserve_balance == true`, leaves recorded `balance_changes`
    intact (skipping the pre-Amsterdam zero-collapse block at lines 1769–1787);
    at `build()` time (lines 1399–1428), per-tx round-trip filtering compares
    each tx's `final_for_tx` against `prev_balance` (seeded from
    `initial_balances`) and omits net-zero round-trips while keeping genuine
    EIP-8246 preserved balances and depletions.
  - Rule 5: Removes all `storage_writes` at `idx`, inserts those slots into
    `storage_reads`, and undoes `reads_promoted_to_writes` (lines 1798–1821).
    At `build()` time (lines 1380–1393), `storage_reads` filters out any slot
    present in `storage_writes` at another tx index.
- **Parallel BAL validation (`crates/vm/backends/levm/mod.rs:13801–13826,14307–14735`):**
  Tracks `AccountStatus::Destroyed | AccountStatus::DestroyedModified` accounts
  and folds their `shadow_reads` into `reads_satisfied` while still rejecting
  undeclared/phantom reads and validating post-finalization fields.

### nethermind

**Historical (2026-05-09, `1.14.1-4180-g2b8b649217`):** Confirmed
**spec-VIOLATING** on rules 2, 3, and 5 (and suspect on rule 4) at
`BlockAccessList.cs:291–330` (`DeleteAccount`).

**2026-12-13 re-audit (`2.4.0-preview-g73e998f1ba`): REMEDIATED — confirmed
spec-aligned on all EIP-7928 + EIP-8246 rules (rules 1–5; H9 confirmed).**

Nethermind replaced the May 2026 `BlockAccessList.cs` implementation with a
per-index `BlockAccessListAtIndex` + `TracedAccessWorldState` +
`GeneratedAccountChanges` pipeline, with EIP-8246 enabled in Amsterdam
(`src/Nethermind/Nethermind.Specs/Forks/25_Amsterdam.cs:20,24,26`):

- **Opcode (`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:474–560`):**
  Marks `vmState.AccessTracker.ToBeDestroyed(executingAccount)` only when
  `destroys` (same-tx `CreateList.Contains(executingAccount)` under EIP-6780,
  lines 477–480). For self-targeting `SELFDESTRUCT` under EIP-8246
  (`TSpec.RemoveSelfdestructBurn`), jumps directly to `Stop` without
  subtracting balance (lines 550–551).
- **Finalization (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:105–120,537–573`):**
  Runs `FinalizeDestroyedAccount` → `DestroyAccount` *after*
  `UpdateHeaderGasUsedAndPayFees`:
  1. Clears storage (`MarkStorageDestroyed` or `ClearStorage`).
  2. Calls `worldState.DeleteAccount(toBeDestroyed)`.
  3. When `removeSelfdestructBurn && !balance.IsZero`, calls
     `worldState.CreateAccount(toBeDestroyed, balance)` (nonce `0`, empty code,
     preserved balance).
- **BAL recording (`Nethermind.Evm/State/TracedAccessWorldState.cs:317–328,554–566`;
  `Nethermind.Core/BlockAccessLists/BlockAccessListAtIndex.cs:115–140,254–298`):**
  `BlockAccessListAtIndex.DeleteAccount(address, oldBalance)` (lines 254–298)
  now:
  - Pushes undo records into the internal `_changes` journal strictly for
    snapshot `Restore()` (lines 261–290; tested in
    `BlockAccessListJournalTests.cs:327–364`).
  - **Rule 5:** Calls `accountChanges.AddStorageRead(kv.Key)` for every slot in
    `accountChanges.StorageChanges` (line 260), then calls
    `accountChanges.ClearStorageChanges()` (line 293).
  - **Rules 2 & 3:** Explicitly clears `accountChanges.NonceChange = null` and
    `accountChanges.CodeChange = null` (lines 294–295).
  - **Rule 4 (including EIP-8246):** Calls `AddBalanceChange(address, oldBalance, 0)`
    (line 297), which records `PreTxBalance ??= oldBalance` (line 126) and sets
    `BalanceChange = preTxBalance != after ? new BalanceChange(Index, after) : null`
    (lines 137–139). When EIP-8246 preserves a non-zero balance, the immediate
    `CreateAccount(toBeDestroyed, balance)` calls `RecordCreateAccount` →
    `AddBalanceChange(address, 0, balance)` (`TracedAccessWorldState.cs:560`),
    which compares `balance` against the retained `PreTxBalance`:
    - Pre-tx `0`, post `100` → emits `(Index, 100)`.
    - Pre-tx `77`, post `77` (pre-funded `SELFDESTRUCT(self)` with `0` endowment)
      → `DeleteAccount` sets `PreTxBalance = 77` and `BalanceChange = (Index, 0)`,
      then `CreateAccount` compares `77 == 77` and clears `BalanceChange = null`.
    - Pre-tx `77`, post `0` → `SubtractFromBalance` sets `PreTxBalance = 77`
      and `BalanceChange = (Index, 0)`; `CreateAccount` is skipped.
- **Cross-tx merge (`Nethermind.Core/BlockAccessLists/GeneratedAccountChanges.cs:206–241`):**
  `Merge` removes a slot from `_storageReads` if any subsequent transaction
  writes to that slot (line 229) and skips adding a read if a prior transaction
  wrote it (line 236).

## Cross-reference table

### 2026-12-13 pin (Amsterdam: EIP-6780 + EIP-7928 + EIP-8246)

| Aspect | Spec | geth | besu | erigon | evm2 (reth) | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Rule 1: Address & beneficiary present | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Rule 2: `nonce_changes = []` (incl. post-deploy same-tx destruct) | ✓ | ✓ (`finaliseAmsterdam` skips `finalise`, `recordAccessListChanges` diffs `0==0`) | ✓ (`settleSelfDestructs` `setNonce(0)`) | ✓ (`Snapshot()` drops `nonce` when `sd`) | ✓ (`finalize_transaction` resets nonce to `0` before `BalWriter`) | ✓ (`track_selfdestruct` removes `nonce_changes`) | ✓ (`DeleteAccount` sets `NonceChange = null`) |
| Rule 3: `code_changes = []` (incl. post-deploy same-tx destruct) | ✓ | ✓ (`recordAccessListChanges` diffs `nil==nil`) | ✓ (`settleSelfDestructs` `setCode(EMPTY)`) | ✓ (`Snapshot()` drops `code` when `sd`) | ✓ (`finalize_transaction` clears code before `BalWriter`) | ✓ (`track_selfdestruct` removes `code_changes`) | ✓ (`DeleteAccount` sets `CodeChange = null`) |
| Rule 4: `balance_changes` iff `post != pre` (EIP-8246 preserve + delete) | ✓ | ✓ (`finaliseAmsterdam` keeps `o.Balance()` or deletes; diffs `state.balance`) | ✓ (`settleSelfDestructs` keeps balance; `AccessLocationTracker` diffs pre-tx) | ✓ (`publishCreateDestructAsBalances` + `applyWriteBalance` net-zero filter) | ✓ (`reset_selfdestructed_for_finalization` / `delete_for_finalization` + `BalWriter`) | ✓ (`preserve_balance=true` + `build()` round-trip filter) | ✓ (`DeleteAccount` + EIP-8246 `CreateAccount` netted against `PreTxBalance`) |
| Rule 5: Intra-tx storage writes → `storage_reads` (unless written in another tx) | ✓ | ✓ (`stateAccessList.StorageRead` + skip `obj.finalise()` + `Merge` dedup) | ✓ (`clearStorage()` empties `updatedStorage`; `touchedSlots` → `addStorageRead`) | ✓ (`zeroSameTxCreateDestructStorage` + `applyWriteStorage` net-zero fold) | ✓ (`wipe()`/`zero_loaded()` → `storage_read` in `AccountChanges::visit`) | ✓ (`track_selfdestruct` demotes `storage_writes` → `storage_reads`) | ✓ (`DeleteAccount` demotes `StorageChanges` → `StorageReads` + `Merge` dedup) |
| EIP-6780: Pre-existing contract not destroyed | ✓ | ✓ (`IsNewContract`) | ✓ (`wasCreatedInTransaction`) | ✓ (`ContractCreatedInTx`) | ✓ (`account.is_created()`) | ✓ (`is_account_created`) | ✓ (`CreateList.Contains`) |
| Reverted subcall rolls back destruct marker | ✓ | ✓ (`selfDestructChange.revert`) | ✓ (frame-local set) | ✓ (`journal.selfdestructChange`) | ✓ (`State::rollback` restores flags) | ✓ (substate undo log) | ✓ (`JournalSet<Address>`) |

### Historical May 2026 comparison (preserved)

| Aspect (May 2026) | spec (May 2026) | geth | besu | erigon | revm (legacy) | ethrex | nethermind (legacy) |
|---|---|---|---|---|---|---|---|
| `nonce_changes = []` (rule 2) | ✓ | ✓ | ✓ | ✓ | **✗ recorded `nonce=0`** | ✓ | **✗ `DeleteAccount` leaked LIFO** |
| `code_changes = []` (rule 3) | ✓ | ✓ | ✓ | ✓ | **✗ recorded empty code** | ✓ | **✗** |
| Balance entry iff `pre > 0` (rule 4) | ✓ | ✓ | ~ | ✓ | ✓ | ✓ | ~ (no `pre>0` check) |
| Storage writes → reads (rule 5) | ✓ | ✓ (witnessed) | ~ | ~ | **✗ writes-to-zero** | ✓ | **✗ omitted, not demoted** |

## Empirical tests

### Differential fuzzing vectors (F1–F8)

- **F1 — Same-tx CREATE-then-SELFDESTRUCT, pre-funded balance > 0, sweep to other.**
  - *Pre-state:* Sender `S` funded; predicted address `C = CreateAddress(S, 0)`
    pre-funded with `1 ETH` (nonce 0, empty code, empty storage); beneficiary
    `B` with balance `0`.
  - *Trigger:* Creation tx (`to = nil`, `value = 0`) with initcode
    `PUSH20 B; SELFDESTRUCT` (`0x73 <B> ff`).
  - *Expected outcome (all 6 clients):* Tx succeeds; `C` is deleted (balance 0,
    EIP-161); `B` receives `1 ETH`. BAL entry for `C`: `balance_changes = [(1, 0)]`,
    `nonce_changes = []`, `code_changes = []`, `storage_changes = []`,
    `storage_reads = []`.
  - *Divergence claim (historical):* May 2026 `nethermind` and `reth/revm`
    diverged in `block_access_list_hash` by emitting `nonce_changes` /
    `code_changes`. On 2026-12-13 pins, expected 6-of-6 agreement.

- **F2 — Same-tx CREATE-then-SSTORE-then-SELFDESTRUCT (initcode, 0 value).**
  - *Pre-state:* `S` funded; `C = CreateAddress(S, 0)` absent; `B` absent.
  - *Trigger:* Creation tx (`to = nil`, `value = 0`) with initcode
    `PUSH1 1; PUSH1 0; SSTORE; PUSH20 B; SELFDESTRUCT` (`0x600160005573 <B> ff`).
  - *Expected outcome (all 6 clients):* `C` in `AccountChanges` with
    `storage_reads = [0x0]`, `storage_changes = []`, `balance_changes = []`,
    `nonce_changes = []`, `code_changes = []`.
  - *Divergence claim (historical):* May 2026 `reth/revm` wrote `0x0 -> 0` to
    `storage_changes`; May 2026 `nethermind` omitted `0x0` from both lists. On
    2026-12-13 pins, expected 6-of-6 agreement.

- **F3 — Factory deploys runtime code `R`, then same-tx CALLs `C` → SSTORE + SELFDESTRUCT.**
  - *Pre-state:* `S` funded; pre-deployed factory `F` (nonce 1) executing
    `CREATE` with calldata initcode returning `R = 0x600160005573 <B> ff`, then
    immediately `CALL`ing the created address `C = CreateAddress(F, 1)`.
  - *Trigger:* Call tx to `F` passing initcode that deploys `R`.
  - *Expected outcome (all 6 clients):* Both `SetNonce(C, 1)` and `SetCode(C, R)`
    execute before `SELFDESTRUCT`, then finalization clears nonce, code, and
    storage. BAL entry for `C`: `nonce_changes = []`, `code_changes = []`,
    `balance_changes = []`, `storage_changes = []`, `storage_reads = [0x0]`.
  - *Divergence claim:* Strongest test of rules 2, 3, and 5 (unlike initcode-only
    destructs where `SetCode` never executes).

- **F4 — EIP-8246: Same-tx CREATE with positive value + SELFDESTRUCT to self.**
  - *Pre-state:* `S` funded; `C = CreateAddress(S, 0)` absent (pre-tx balance 0).
  - *Trigger:* Creation tx (`to = nil`, `value = 100`) with initcode
    `ADDRESS; SELFDESTRUCT` (`0x30ff`).
  - *Expected outcome (all 6 clients):* Per EIP-8246, `C` survives as a
    balance-only account (`balance = 100, nonce = 0, code = empty`). BAL entry
    for `C`: `balance_changes = [(1, 100)]`, `nonce_changes = []`,
    `code_changes = []`.
  - *Divergence claim:* Would diverge on both `stateRoot` and
    `block_access_list_hash` if any client retained pre-EIP-8246 burn behavior.

- **F5 — EIP-8246: Pre-funded address + CREATE (0 value) + SELFDESTRUCT to self (unchanged balance) + SSTORE.**
  - *Pre-state:* `S` funded; `C = CreateAddress(S, 0)` pre-funded with `77 wei`
    (nonce 0, empty code, empty storage).
  - *Trigger:* Creation tx (`to = nil`, `value = 0`) with initcode
    `PUSH1 42; PUSH1 5; SSTORE; ADDRESS; SELFDESTRUCT` (`0x602a60055530ff`).
  - *Expected outcome (all 6 clients):* `C` survives with `balance = 77`
    (equals pre-tx `77`). BAL entry for `C`: `balance_changes = []`,
    `nonce_changes = []`, `code_changes = []`, `storage_changes = []`,
    `storage_reads = [0x5]`.
  - *Divergence claim:* Tests H10 (surviving EIP-8246 account must still demote
    storage writes to reads and suppress net-zero balance entry).

- **F6 — Pre-existing contract SELFDESTRUCT (EIP-6780 control).**
  - *Pre-state:* `S` funded; pre-deployed contract `P` (nonce 1, balance `1 ETH`,
    code `PUSH20 B; SELFDESTRUCT`).
  - *Trigger:* Call tx to `P` with `value = 0`.
  - *Expected outcome (all 6 clients):* `P` is not destroyed; balance moves to
    `B`. BAL entry for `P`: `balance_changes = [(1, 0)]`, `nonce_changes = []`,
    `code_changes = []`. BAL entry for `B`: `balance_changes = [(1, 1 ETH)]`.

- **F7 — Multi-tx same-block CREATE2 + SSTORE + SELFDESTRUCT, then CREATE2 recreate + SSTORE.**
  - *Pre-state:* `S` funded; pre-deployed CREATE2 factory `F`.
  - *Trigger:*
    - Tx 1: `F` `CREATE2`s `C` (salt `0`, initcode `SSTORE(5, 1); SELFDESTRUCT(B)`).
    - Tx 2: `F` `CREATE2`s `C` (salt `0`, initcode deploying contract that writes
      `SSTORE(5, 2)` without self-destructing).
  - *Expected outcome (all 6 clients):* Slot `5` is demoted to a read in tx 1
    and written in tx 2; per `eip-7928.md:192,264`, BAL entry for `C` contains
    `storage_changes = [(0x5, [(2, 2)])]` and `storage_reads = []` (slot `5`
    MUST NOT appear in both lists).

- **F8 — EIP-8246: Same-tx CREATE2 + SELFDESTRUCT(other) where `C == block.coinbase` (priority fee > 0).**
  - *Pre-state:* `block.coinbase = C` (absent, balance 0); `F` pre-deployed.
  - *Trigger:* Tx 1 (with non-zero priority fee `tip > 0`) calls `F` to
    `CREATE2` `C` (`value = 0`) whose initcode runs `SELFDESTRUCT(B)`.
  - *Expected outcome (all 6 clients):* Priority fee `F_tip > 0` lands on
    `coinbase == C` and is preserved under EIP-8246 at tx finalization. BAL
    entry for `C`: `balance_changes = [(1, F_tip)]`, `nonce_changes = []`,
    `code_changes = []`.

### Empirical anchor (2026-05-09, preserved)

On the May 2026 geth pin (`v1.17.2-116-g73944e329`),
`items/165/probe/check_selfdestruct_bal.go` ran C1 (CREATE-then-SELFDESTRUCT),
C2 (CREATE-then-SSTORE-then-SELFDESTRUCT), and C3 (pre-existing contract
SELFDESTRUCT control) via `core.ApplyTransactionWithEVM`, passing **15/15
checks** and refuting the initial source-reading suspicion that geth lacked
rule 5 storage demotion.

### Empirical anchor (2026-12-13, updated geth probe)

Running the original May 2026 probe verbatim against `vendor/go-ethereum`
`v1.17.11-40-gd8087aba2` failed to compile due to upstream geth API changes
(`StateDB.Finalise(rules)`, `StateDB.Commit(rules, block)`,
`StateDB.SetTxContext(hash, ti, blockAccessIndex)`,
`core.ApplyTransactionWithEVM(ctx, ...)` returning `(*Receipt, *ConstructionBlockAccessList, error)`,
and `BlockContext.CostPerStateByte`).

`items/165/probe/check_selfdestruct_bal.go` was updated to the 2026-12-13 geth
APIs and extended with **C4** (EIP-8246 `CREATE(value=100) + SELFDESTRUCT(self)`),
**C5** (EIP-8246 pre-funded `77 wei` + `CREATE(0) + SELFDESTRUCT(self)`), and
**C6** (factory deploys runtime code `R`, then same-tx calls `C` which executes
`SSTORE(0, 1) + SELFDESTRUCT(beneficiary)`):

```
$ cd vendor/go-ethereum && GOCACHE=/tmp/gocache go run ../../items/165/probe/check_selfdestruct_bal.go
=== C1: CREATE-then-SELFDESTRUCT (no SSTORE, no value) ===
    PASS  Tx succeeded
    PASS  Created contract C in BAL
    PASS  C has NO nonceChanges (rule 2)
    PASS  C has NO codeChanges (rule 3)
    PASS  C has NO balanceChanges (rule 4: pre-tx 0 == post-tx 0)
=== C2: CREATE-then-SSTORE-then-SELFDESTRUCT ===
    PASS  Tx succeeded
    PASS  Created contract C in BAL
    PASS  C has NO nonceChanges (rule 2)
    PASS  C has NO codeChanges (rule 3)
    PASS  C has NO balanceChanges (rule 4)
    PASS  C has NO storageChanges (rule 5)
    PASS  C has storageReads with slot 0 (rule 5)
=== C3: pre-existing contract SELFDESTRUCT (EIP-6780 control) ===
    PASS  Tx succeeded
    PASS  Pre-existing contract in BAL
    PASS  EIP-6780: nonceChanges absent
    PASS  EIP-6780: codeChanges absent
    PASS  EIP-6780: balanceChanges PRESENT with postBalance=0
=== C4: EIP-8246 CREATE(value=100) + SELFDESTRUCT(self) ===
    PASS  Tx succeeded
    PASS  C4 contract C in BAL
    PASS  C4 EIP-8246: balanceChanges=[(1, 100)] (balance preserved)
    PASS  C4 NO nonceChanges
    PASS  C4 NO codeChanges
=== C5: EIP-8246 pre-funded(77) + CREATE(value=0) + SELFDESTRUCT(self) ===
    PASS  Tx succeeded
    PASS  C5 contract C in BAL
    PASS  C5 EIP-8246: NO balanceChanges (post 77 == pre 77)
    PASS  C5 NO nonceChanges
    PASS  C5 NO codeChanges
=== C6: Factory deploys runtime code R, then same-tx SSTORE+SELFDESTRUCT ===
    PASS  Tx succeeded
    PASS  C6 deployed contract C in BAL
    PASS  C6 NO nonceChanges (SetNonce(1) cleared to 0)
    PASS  C6 NO codeChanges (SetCode(R) cleared to empty)
    PASS  C6 NO balanceChanges
    PASS  C6 NO storageChanges (erased write demoted)
    PASS  C6 slot 0 in storageReads

Done. Checks: 34  Failures: 0
```

**34/34 PASS on geth.** Full 6-client runtime differential execution of F1–F8
on the 2026-12-13 pins has not yet been run, so `status` remains
`source-code-reviewed`.

## Mainnet reachability

Had the May 2026 `nethermind` and `reth/revm` divergences persisted into
Glamsterdam activation, any unprivileged transaction sender deploying a
contract and executing `SELFDESTRUCT` in the same transaction (via initcode or
same-tx factory call) would have produced a `block_access_list_hash` mismatch
(4-vs-2 chain split on `mainnet-glamsterdam`).

Note that the May 2026 prose briefly overstated reachability as covering
pre-existing contracts; as corrected in the May 2026 empirical anchor and
confirmed by EIP-6780 + EIP-7928:264, rules 2–5 apply specifically to
**same-transaction `CREATE`/`CREATE2` + `SELFDESTRUCT`** (pre-existing
contracts only move balance without triggering destruction). Same-tx
create-and-destroy remains trivially permissionless for any transaction sender,
which justified `mainnet-glamsterdam`.

With both `reth` (`evm2` v1.0.0) and `nethermind` (`BlockAccessListAtIndex` +
`DestroyAccount`) fixed upstream as of 2026-12-13 — and all six clients aligned
on EIP-8246 balance preservation — the divergence is **remediated** ahead of
Glamsterdam activation (`remediated: true`).

## Conclusion

**Source-level re-audited 2026-12-13 (`remediated: true`, `status: source-code-reviewed`):**

- **Both May 2026 splits (`[nethermind, reth]`) are fixed upstream:**
  - **reth / evm2 (`v1.0.0`)**: Replaced legacy `revm`. `finalize_transaction`
    now resolves EIP-8246 balance-only survivors and zero-balance deletions
    plus storage `wipe()`/`zero_loaded()` *before* `BalWriter` diffs pre-tx vs
    post-finalization state — eliminating the rules 2, 3, and 5 violations.
  - **nethermind (`2.4.0-preview-g73e998f1ba`)**: Refactored into
    `BlockAccessListAtIndex.DeleteAccount` + `TransactionProcessor.DestroyAccount`.
    `DeleteAccount` now demotes `StorageChanges` to `StorageReads`, clears
    `NonceChange` and `CodeChange`, and nets balances against `PreTxBalance`
    across EIP-8246 `CreateAccount` — eliminating the rules 2, 3, 4, and 5
    violations.
- **All four remaining clients (`geth`, `besu`, `erigon`, `ethrex`) are
  confirmed spec-aligned** on all five EIP-7928 rules and on EIP-8246's
  no-burn balance preservation semantics, including deployed-runtime-code
  same-tx destruction and cross-tx `CREATE2` recreation precedence.
- **Empirical status:** Geth empirically verified 34/34 PASS on C1–C6 (covering
  EIP-6780, EIP-7928, and EIP-8246) on the 2026-12-13 pin. Full 6-client
  differential execution of F1–F8 remains the closing runtime verification step
  to advance `status` from `source-code-reviewed` to `fuzzed` / `final`.

Items #88, #95, and #150 cover the EVM-level `SELFDESTRUCT` mechanics; this
item covers the EIP-7928 BAL recording layer and its interaction with EIP-8246.
