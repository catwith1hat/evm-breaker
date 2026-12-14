---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: []
eips: [EIP-161]
splits: [ethrex]
# main_md_summary: ethrex `!was_empty` guard: pre-existing empty accounts not deleted by EIP-161
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 52: EIP-161 empty-account state-clearing — ethrex misses pre-existing empties

## Summary

EIP-161 (Spurious Dragon, `vendor/EIPs/EIPS/eip-161.md`) defines an "empty" account as having no code, zero nonce, and zero balance (`balance == 0 && nonce == 0 && codeHash == keccak("")`), and specifies in rule (d): "At the end of the transaction, any account *touched* by the execution of that transaction which is now *empty* SHALL instead become non-existent (i.e. **deleted**)." Five clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`) implement this with a `touched && is_empty()` predicate that does **not** depend on whether the account was already empty in the pre-state. `ethrex` implements it as `is_empty_now && !was_empty` — meaning a pre-existing empty account is *never* marked `removed = true` even when touched, and additionally short-circuits zero-value `transfer` calls without marking the target modified.

Re-verified on the **2026-12-13** client pins (preserving historical May 2026 audit context where `reth` used `revm`): the bug remains **unfixed** across all three emission sites in `vendor/ethrex` (`crates/vm/levm/src/db/gen_db.rs:2142-2145`, `crates/vm/levm/src/db/gen_db.rs:2344-2347`, and `crates/vm/backends/levm/mod.rs:13187-13191`). Meanwhile, `reth` migrated to `alloy-rs/evm2` `v1.0.0` and `erigon` refactored its state layer to `TransactionState`, and both remain spec-compliant alongside `geth`, `besu`, and `nethermind`.

Mainnet Prague/Osaka state contains no empty accounts (pruned at Spurious Dragon and again at the Merge), so the divergence is **not** mainnet-reachable; it surfaces on custom genesis, devnets, and EF state-test fixtures. Historical May 2026 `evm statetest` / runner executions on `items/052/empty_account_touch.json` and `items/052/empty_account_touch_via_call.json` confirmed a 5-vs-1 split with `ethrex` as the sole outlier; on the 2026-12-13 pins the item is re-verified at source level (`status: source-code-reviewed`).

## Question

For a transaction that *touches* a pre-existing empty account (`balance == 0`, `nonce == 0`, empty code) without otherwise making it non-empty (zero-value tx target, zero-value inner `CALL`, `SELFDESTRUCT`-to-empty beneficiary, zero-fee coinbase touch, etc.):

1. Does each client mark the empty account for deletion at end-of-tx per EIP-161 state-clearing?
2. Does the post-state root reflect the deletion (i.e. the empty account no longer appears in the trie)?
3. Does any client implement the predicate as `is_empty_now && !was_empty`, accidentally exempting pre-existing empties from cleanup?

## Hypotheses

- **H1.** `geth`, `besu`, `erigon`, `evm2`/`reth`, and `nethermind` delete every touched empty account at end-of-tx, regardless of whether it was empty in the pre-state.
- **H2.** `ethrex`'s `removed = is_empty_now && !was_empty` predicate (plus zero-value `transfer` skipping `get_account_mut`) silently skips pre-existing empties — a client-unique 5-vs-1 divergence.
- **H3.** The bug fires on every code path that touches the account (tx-target, inner `CALL`, BAL replay, etc.), because the offending predicate is in the state-diff *emission* phase across all three emission paths.
- **H4.** Mainnet (post-Merge) state has no pre-existing empty accounts; custom genesis, devnets, and EF state-test fixtures can.
- **H5.** Neither Osaka nor Amsterdam/EIP-8246 changes EIP-161's rule (d) for touched empty accounts.

## Findings

### geth

`vendor/go-ethereum/core/state/statedb.go:831-875` (`Finalise`) and `vendor/go-ethereum/core/state/statedb.go:905-976` (`finaliseAmsterdam`), with `empty()` in `vendor/go-ethereum/core/state/state_object.go:90-92`:

```go
// vendor/go-ethereum/core/state/statedb.go:850-852 (Finalise)
if obj.selfDestructed || (rules.IsEIP158 && obj.empty()) {
    delete(s.stateObjects, obj.address)
    s.markDelete(addr)
```

In `finaliseAmsterdam` (`statedb.go:946-949`), the same `case rules.IsEIP158 && obj.empty():` branch deletes `s.stateObjects[obj.address]` and calls `s.markDelete(addr)`. `obj.empty()` checks `s.data.Nonce == 0 && s.data.Balance.IsZero() && bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())` (`state_object.go:90-92`) without checking whether the account was previously empty. `AddBalance` (`statedb.go:460-465`) touches the account in `s.journal.mutations` even when `amount` is zero. H1 holds for `geth`.

### besu

`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:150-153`, called from `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionProcessor.java:669-671`:

```java
// WorldUpdater.java:150-153
default void clearAccountsThatAreEmpty() {
  new ArrayList<>(getTouchedAccounts())
      .stream().filter(Account::isEmpty).forEach(a -> deleteAccount(a.getAddress()));
}
```

`AccountState.isEmpty()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/account/AccountState.java:142-144`) checks `getNonce() == 0 && getBalance().isZero() && !hasCode()`. Every touched account that is currently empty is deleted regardless of pre-state emptiness. H1 holds for `besu`.

### erigon

Refactored since May 2026 onto `TransactionState` (`vendor/erigon/execution/state/transaction_state.go`). On zero-value balance credits, `AddBalance` (`transaction_state.go:1046-1051`) delegates to `TouchAccount` (`transaction_state.go:1078-1117`), which writes `BalancePath=0` even when the pre-existing account is already empty. At transaction finalization, `FinalizedWrites` (`transaction_state.go:2140-2169`) invokes `withholdCreatedEmptyAccounts` (`2289-2314`) for accounts absent before the tx and `encodeExistingEmptyRemovals` (`2232-2282`) for existing accounts:

```go
// vendor/erigon/execution/state/transaction_state.go:2267-2280
if !bal.IsZero() || nonce != 0 || !codeHash.IsEmpty() {
    continue
}
if _, sd := realSelfDestruct[addr]; sd {
    writes.SetContractRemoval(addr, ts.Version())
} else {
    writes.SetEmptyRemoval(addr, ts.Version())
}
```

`WriteFlushedTo` (`transaction_state.go:2349-2369`) translates `bal.Deletes()` into `stateWriter.DeleteAccount(addr, original)`. There is no `was_empty` exclusion, and `execution/state/created_empty_versioned_test.go:239-274` (`TestFinalizedWritesRemoveTouchedEmptyAccount`) explicitly pins deletion of a pre-existing empty account touched with `AddBalance(addr, 0, 0)`. H1 holds for `erigon`.

### evm2

On the 2026-12-13 pin, `reth` uses `alloy-rs/evm2` `v1.0.0` (replacing legacy `revm`). `State::transfer` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:758-762`) explicitly calls `self.account(to)?.touch()` when `value.is_zero()`. At transaction finalization, `State::finalize_transaction` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:960-1011`) deletes every touched dead account under `EvmFeatures::EIP161`:

```rust
// vendor/evm2/crates/evm2/src/evm/state/mod.rs:972-976, 1002-1005
} else if entry.flags.contains(AccountFlags::TOUCHED)
    && if eip161 { entry.is_existing_dead() } else { entry.present.is_none() }
{
    finalize.push(address);
}
...
if eip161 {
    self.account(address)?.delete_for_finalization();
    self.storage(address)?.wipe();
}
```

`is_existing_dead()` (`vendor/evm2/crates/evm2/src/evm/state/account.rs:255-257`) checks `self.present.as_ref().is_some_and(AccountInfo::is_empty)` where `AccountInfo::is_empty` (`account.rs:147-151`) checks zero balance, zero nonce, and empty code hash (with no `was_empty` clause). `delete_for_finalization()` sets `self.tracked.present = None` (`account.rs:692-694`), which `reth`'s `state_update_to_hashed_post_state` (`vendor/reth/crates/evm/execution-types/src/compat.rs:10-23`) converts to `hashed_state.accounts.insert(hashed_address, None)` (explicit trie deletion). H1 holds for `evm2`/`reth`.

### ethrex

Still vulnerable on the 2026-12-13 pin (`v33.0.0-149-g7d85e3fe8`). All three state-transition emission sites retain the `was_empty` / `pre_empty` guard:

1. **Block-level `get_state_transitions`** (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2140-2148`):

```rust
// vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2140-2148
// "At the end of the transaction, any account touched by the execution of that transaction which is now empty SHALL instead become non-existent (i.e. deleted)."
// ethrex is a post-Merge client, empty accounts have already been pruned from the trie on Mainnet by the Merge (see EIP-161), so we won't have any empty accounts in the trie.
let was_empty = initial_state_account.is_empty();
let removed = new_state_account.is_empty() && !was_empty;

if !removed && !acc_info_updated && !storage_updated && !removed_storage {
    // Account hasn't been updated
    continue;
}
```

2. **Per-tx `get_state_transitions_tx`** (`vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2344-2347`):

```rust
// vendor/ethrex/crates/vm/levm/src/db/gen_db.rs:2344-2347
let was_empty = initial_state_account.is_empty();
let removed = new_state_account.is_empty() && !was_empty;

if !removed && !acc_info_updated && !storage_updated && !removed_storage {
```

3. **BAL-replay `bal_to_account_updates`** (`vendor/ethrex/crates/vm/backends/levm/mod.rs:13186-13191`, and skipping read-only entries at `13132-13139`):

```rust
// vendor/ethrex/crates/vm/backends/levm/mod.rs:13186-13191
// Detect account removal (EIP-161): post-state empty but pre-state existed
let post_empty = balance.is_zero() && nonce == 0 && code_hash == *EMPTY_KECCAK_HASH;
let pre_empty = prestate.balance.is_zero()
    && prestate.nonce == 0
    && prestate.code_hash == *EMPTY_KECCAK_HASH;
let removed = post_empty && !pre_empty;
```

In addition, `GeneralizedDatabase::transfer` (`gen_db.rs:2518-2530`) short-circuits on `value != U256::zero()` without calling `get_account_mut` (leaving `status == AccountStatus::Unmodified`), and `pay_coinbase_fee` (`crates/vm/levm/src/hooks/default_hook.rs:540-551`) only calls `vm.db.get_account(vm.env.coinbase)` when `coinbase_fee.is_zero()`. Even if an account *is* marked modified, `was_empty == true` forces `removed = false` at all three emission sites, so a pre-existing empty account in the trie is never emitted with `removed: true` and persists in the post-state trie. Note that `crates/vm/backends/levm/mod.rs:22211` tests only non-existent (`exists == false`) empty-account touches, not pre-existing empties in the trie. H2 and H3 hold for `ethrex`.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:302-317` (`SetNewBalance`) pushes a `Touch` change when `balanceChange.IsZero`, `releaseSpec.IsEip158Enabled && !isSubtracting`, and `touched.IsEmpty`. In `Commit` (`StateProvider.cs:676`), `bool removeEmptyAccounts = releaseSpec.IsEip158Enabled && !isGenesis;`, and `CommitChanges` (`StateProvider.cs:843-852`) deletes any touched or updated empty account:

```csharp
// vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:843-852
case ChangeType.Touch:
case ChangeType.Update:
    {
        Account account = change.RequiredAccount;
        if (removeEmptyAccounts && account.IsEmpty)
        {
            if (isTracing) TraceRemoveEmpty(change);
            SetState(change.Address, null);
```

`Account.IsEmpty` (`vendor/nethermind/src/Nethermind/Nethermind.Core/Account.cs:85,142`) checks zero balance, zero nonce, and empty code hash with no `was_empty` distinction (`GuestWorldState.cs:474,1124` applies the same rule). H1 holds for `nethermind`.

## Cross-reference table

| Client | Predicate | Pre-existing empty + touch | Post-state root on `empty_account_touch.json` |
|---|---|---|---|
| `geth` | `rules.IsEIP158 && obj.empty()` | Deletes | `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21` (May 2026 statetest; source-verified 2026-12-13) |
| `besu` | `getTouchedAccounts().stream().filter(Account::isEmpty)` | Deletes | Source-equivalent to `geth` (2026-12-13) |
| `erigon` | `encodeExistingEmptyRemovals`: `bal.IsZero() && nonce == 0 && codeHash.IsEmpty()` | Deletes | `0x8c9eb0b4…af47b21` (May 2026 statetest; `TransactionState` verified 2026-12-13) |
| `evm2` (`reth`) | `TOUCHED && entry.is_existing_dead()` -> `delete_for_finalization()` | Deletes | Source-equivalent to `geth` (`evm2` v1.0.0 verified 2026-12-13) |
| **`ethrex`** | **`is_empty_now && !was_empty` (3 sites) + zero-value `transfer` skip** | **Does NOT delete pre-existing empty** | **`0xc357e0ffec0c4533d3e38de5dc04dc914d3be32ed53546389247941cdb0e2c04`** (May 2026 run; bug unfixed 2026-12-13) |
| `nethermind` | `removeEmptyAccounts && account.IsEmpty` -> `SetState(..., null)` | Deletes | `0x8c9eb0b4…af47b21` (May 2026 `nethtest.dll`; source-verified 2026-12-13) |

## Empirical tests

Two EF state-test fixtures live in this directory:

- **F1 (`items/052/empty_account_touch.json`)**:
  - **Pre-state**: `0x1111111111111111111111111111111111111111` exists in `pre` with `balance: 0`, `nonce: 0`, `code: 0x`, `storage: {}`; sender `0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b` has `balance: 0x0de0b6b3a7640000`, `nonce: 0`.
  - **Trigger**: Legacy Prague tx from sender to `0x1111…1111` with `value: 0`, `data: 0x`, `gasLimit: 0x7a120`, `gasPrice: 0x0a`.
  - **Expected outcome**: `geth`, `besu`, `erigon`, `reth`/`evm2`, and `nethermind` delete `0x1111…1111` at end-of-tx (post-state root `0x8c9eb0b457d44b7746245dd619f16c11719f9ab463319f9690e03b431af47b21`); `ethrex` retains `0x1111…1111` in the trie (historical post-state root `0xc357e0ffec0c4533d3e38de5dc04dc914d3be32ed53546389247941cdb0e2c04`).
  - **Divergence claim**: State root differs (`0x1111…1111` absent vs present in state trie).

- **F2 (`items/052/empty_account_touch_via_call.json`)**:
  - **Pre-state**: Same empty `0x1111…1111` and funded sender, plus contract `0x000000000000000000000000000000000000c0de` with bytecode `0x60006000600060006000731111111111111111111111111111111111111111612710f15000` (`CALL` with `value = 0` to `0x1111…1111`).
  - **Trigger**: Legacy Prague tx from sender to `0xc0de` with `value: 0`.
  - **Expected outcome**: Five clients delete `0x1111…1111` (post-state root `0x0722ed2e4b0d0524f990e97b93e142ec6a775ca91a31ea8f9d639cee363d813f`); `ethrex` retains `0x1111…1111` and diverges on state root.

**Historical empirical record (2026-04-20 / May 2026 pins)** — not yet re-executed on the 2026-12-13 binaries:
- `geth evm statetest --dump`: matched both expected roots; dump contained only coinbase + sender (F1) and coinbase + sender + `0xc0de` (F2).
- `nethermind nethtest.dll`: PASS on both fixtures.
- `erigon evm statetest`: PASS on both fixtures.
- `ethrex` LEVM runner: `levm_account_updates` omitted `0x1111…1111`, leaving it in the trie (`0xc357e0ff…2c04` on F1).

## Conclusion

The EIP-161 pre-existing empty-account state-clearing divergence in `ethrex` remains **active and unfixed** on the **2026-12-13** pins (`ethrex` `v33.0.0-149-g7d85e3fe8`), maintaining a **5-vs-1 split** (`splits: [ethrex]`, `impact: custom-chain`). All three `ethrex` emission sites (`crates/vm/levm/src/db/gen_db.rs:2142-2145`, `gen_db.rs:2344-2347`, and `crates/vm/backends/levm/mod.rs:13187-13191`) still guard `removed` with `!was_empty` / `!pre_empty`, and `GeneralizedDatabase::transfer` (`gen_db.rs:2524`) still skips `get_account_mut` on zero-value transfers. All five other clients — including `reth` on its new `alloy-rs/evm2` `v1.0.0` engine and `erigon` on its refactored `TransactionState` — unconditionally clear touched empty accounts per EIP-161 rule (d). Because post-Merge canonical Ethereum mainnet state contains no empty accounts, impact remains `custom-chain` (custom genesis, devnets, state-test fixtures).
