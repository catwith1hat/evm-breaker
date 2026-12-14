---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [54]
eips: [EIP-161]
splits: [erigon, reth]
# main_md_summary: `codeHash=0` in EIP-161 predicate: 2-vs-4 split (`erigon`, `reth` `CacheDB` vs `geth`, `besu`, `ethrex`, `nethermind`)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 99: `codeHash == 0` in EIP-161 empty-account predicate (S8.2)

## Summary

EIP-161 (`vendor/EIPs/EIPS/eip-161.md`) defines an empty account as having "no code and zero nonce and zero balance". The canonical trie encoding of no code is `codeHash = keccak("")` (`0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`). However, the MPT account RLP `[nonce, balance, storageRoot, codeHash]` accepts any 32-byte value for `codeHash`, including `0x000…000`. While no mainnet consensus rule produces `codeHash = 0`, it can be injected via custom genesis, state-test fixtures, or malformed state/snap-sync inputs.

The S8.2 hypothesis tests whether an empty-account predicate checks **only** `codeHash == keccak("")` or **also** treats `codeHash == 0` as empty.

**Historical May 2026 finding (3-vs-3 split)**:
In May 2026 (`revm` `bd898624`, `besu` `26.5.0-20`, `erigon` `v3.4.0-646`), three clients treated `codeHash = 0` as empty (`revm` via `is_empty_code_hash() || code_hash.is_zero()`, `erigon` via `EmptyCodeHash || ZeroCodeHash || NilCodeHash`, and `besu` implicitly via `!getCode().isEmpty()`), while three (`geth`, `ethrex`, `nethermind`) compared strictly against `keccak("")`.

**2026-12-14 re-verification (shifted to 2-vs-4 split)**:
Re-auditing against the 2026-12-13 pins (where `reth` replaced `revm` with `alloy-rs/evm2` `v1.0.0`) reveals two major changes:

1. **`besu` moved to strict (`no longer splits`)**: `AccountState.hasCode()` in `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/account/AccountState.java:105-107` changed from `!getCode().isEmpty()` to `!Hash.EMPTY.equals(getCodeHash())`, and `UpdateTrackingAccount.hasCode()` checks `!Hash.EMPTY.equals(oldCodeHash)` when `updatedCode == null`. Besu now treats `codeHash = 0` as non-empty (`isEmpty() == false`).
2. **`evm2` predicate is strict, but `CacheDB` normalizes `0 -> KECCAK256_EMPTY`**: `AccountInfo::is_empty()` in `vendor/evm2/crates/evm2/src/evm/state/account.rs:147-158` removed `|| self.code_hash.is_zero()` and now checks `self.code_hash == KECCAK256_EMPTY` strictly. However, `CacheDB::get_account` in `vendor/evm2/crates/evm2/src/evm/db/cache.rs:362-364, 435-439` runs `normalize_code_hash`, rewriting `code_hash.is_zero()` to `KECCAK256_EMPTY` on load. Because `reth`'s `BasicBlockExecutor`, witness validation, `PayloadBuilder`, `StateCacheDb`, and `evm2`'s `InMemoryDB`/`eest` execute through `CacheDB`, `reth` still treats `codeHash = 0` as empty on those paths (whereas non-witness `payload_validator` execution bypasses `CacheDB`).
3. **`erigon` remains permissive at Finalise / CREATE collision**: `CodeHash.IsEmpty()` (`vendor/erigon/execution/types/accounts/key_types.go:221-223`) still treats `ZeroCodeHash` as empty, driving `encodeExistingEmptyRemovals` (end-of-tx Finalise), `deriveEmptyRemoval`, `readCodeHash`, and `hasCreateCollision` (while `TransactionState.Empty` checks `codeHash == accounts.EmptyCodeHash` unless `readCodeHash` warmed `s.reads` first).

| Treats `codeHash == 0` as empty (in whole or via `CacheDB`) | Strict against `keccak("")` only |
|------------------------------------------------------------|----------------------------------|
| `erigon`, `reth` (via `evm2::evm::CacheDB` normalization) | `geth`, `besu`, `ethrex`, `nethermind` |

Impact remains `synthetic-state`: unreachable on mainnet, but diverges on crafted synthetic state.

## Question

For the EIP-161 empty-account predicate on the 2026-12-13 client pins, do all six clients agree on whether an account with `(nonce=0, balance=0, codeHash=0x000…000)` is empty?

Sub-questions:
1. Does each client's `is_empty` / `empty` / `IsEmpty` predicate test only canonical `keccak("")`, or also the zero hash?
2. Does any database/cache wrapper normalize `codeHash = 0` to `keccak("")` before the predicate runs, or inspect code bytes instead of `codeHash`?
3. What is the observable consequence on (a) end-of-tx EIP-161 empty-account deletion, (b) CALL `NEW_ACCOUNT_COST` gas accounting, and (c) CREATE/CREATE2 collision detection?
4. Is `codeHash = 0` reachable on mainnet under any consensus rule? (No.) Reachable on synthetic state? (Yes — custom genesis, state-test fixtures, malformed DB/snap-sync inputs.)

## Hypotheses

- **H1.** All six clients implement EIP-161's empty-account predicate (`empty()`, `isEmpty()`, `Empty`, `is_empty()`, `IsEmpty` / `IsDeadAccount`).
- **H2.** Clients diverge on whether an account with `(nonce=0, balance=0, codeHash=0)` satisfies the emptiness predicate (either in the predicate itself or via a DB-load normalization layer).
- **H3.** End-of-tx EIP-161 cleanup deletes touched empty accounts; any divergence directly alters the post-state root.
- **H4.** `CALL` / `SELFDESTRUCT` `NEW_ACCOUNT_COST` (25,000 gas) and `CREATE`/`CREATE2` collision checks read emptiness / empty-code-hash; divergence alters gas used, receipt roots, or deployment success.
- **H5.** Checking code bytes (`!getCode().isEmpty()`) rather than `codeHash` avoids codeHash sentinel sensitivity when the code KV store has no entry for `0x000…000`; conversely, comparing `codeHash == keccak("")` treats `0x000…000` as non-empty code.

## Findings

H1 holds across all six clients. **H2 now yields a 2-vs-4 split (`splits: [erigon, reth]`)**: `geth`, `besu`, `ethrex`, and `nethermind` strictly require `codeHash == keccak("")`; `erigon` treats `ZeroCodeHash` as empty in Finalise, `readCodeHash`, and `hasCreateCollision`; and `evm2`/`reth` has a strict `AccountInfo::is_empty()` predicate but normalizes `codeHash = 0 -> KECCAK256_EMPTY` inside `CacheDB`. H5's code-bytes path in `besu` was replaced by a `Hash.EMPTY.equals(getCodeHash())` check.

### geth

`vendor/go-ethereum/core/state/state_object.go:89-92`:

```go
// empty returns whether the account is considered empty.
func (s *stateObject) empty() bool {
	return s.data.Nonce == 0 && s.data.Balance.IsZero() && bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())
}
```

`StateDB.Empty(addr)` (`vendor/go-ethereum/core/state/statedb.go:331-334`) returns `so == nil || so.empty()`. Strict byte-equality against `types.EmptyCodeHash` (`keccak("")`) means `codeHash = 0x000…000` makes `empty()` return `false` (non-empty).

Used in:
- `StateDB.Finalise` (`vendor/go-ethereum/core/state/statedb.go:850`) and `finaliseAmsterdam` (`statedb.go:946`): `rules.IsEIP158 && obj.empty()` retains the `codeHash = 0` account if touched.
- `gasCall` (`vendor/go-ethereum/core/vm/gas_table.go:451`): `transfersValue && evm.StateDB.Empty(address)` does **not** charge `CallNewAccountGas`.
- `evm.create` / `chargeAccountCreation` (`vendor/go-ethereum/core/vm/evm.go:534, 559`): Amsterdam creation state-gas check sees `!Empty(addr)`.

Verdict: **STRICT** (`empty() == false` for `codeHash = 0`).

### besu

**Changed since May 2026.** In `besu` `main-rel-v26.12.0-1-g2e4ba6ee8a`, `AccountState.hasCode()` no longer loads bytecode from the KV store (`!getCode().isEmpty()`). Instead, `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/account/AccountState.java:105-107, 142-144` checks the `codeHash` field directly:

```java
  default boolean hasCode() {
    return !Hash.EMPTY.equals(getCodeHash());
  }
...
  default boolean isEmpty() {
    return getNonce() == 0 && getBalance().isZero() && !hasCode();
  }
```

All concrete worldstate account wrappers preserve this strict `Hash.EMPTY` comparison when code has not been rewritten in-tx:
- `UpdateTrackingAccount.hasCode()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/UpdateTrackingAccount.java:222-225`): `return updatedCode == null ? !Hash.EMPTY.equals(oldCodeHash) : updatedCode.getSize() > 0;` — when `oldCodeHash` is `0x000…000` and `updatedCode == null`, `!Hash.EMPTY.equals(oldCodeHash)` is `true`.
- `JournalAccountV2.hasCode()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/v2/worldstate/JournalAccountV2.java:204-209`): delegates to `parentAccount.hasCode()` when `code == null`.
- `BonsaiAccount` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/pathbased/bonsai/account/BonsaiAccount.java:48, 289-291`) and `ForestMutableWorldState.WorldStateAccount` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/forest/worldview/ForestMutableWorldState.java:233, 303-305`) inherit `AccountState.hasCode()` and `AccountState.isEmpty()`.
- `PatriciaTrieAccountValue.readFrom` (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/common/PatriciaTrieAccountValue.java:132-137`) maps RLP `null` (`0x80`) to `Hash.EMPTY`, whereas 32 zero bytes (`0x000…000`) are read via `in.readBytes32()` into `Hash.ZERO`.

Used in `WorldUpdater.clearAccountsThatAreEmpty()` (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:150-153`, invoked at `MainnetTransactionProcessor.java:669-671`), `SpuriousDragonGasCalculator` (`85, 99`), and `AmsterdamGasCalculator` (`393`).

Verdict: **STRICT** (`isEmpty() == false` for `codeHash = 0` — no longer splits from `geth`/`ethrex`/`nethermind`).

### erigon

`vendor/erigon/execution/types/accounts/key_types.go:205-227`:

```go
type CodeHash unique.Handle[common.Hash]

var (
	ZeroCodeHash  = InternCodeHash(common.Hash{})
	NilCodeHash   = CodeHash{}
	EmptyCodeHash = InternCodeHash(empty.CodeHash)
)

func (h CodeHash) IsEmpty() bool {
	return h == EmptyCodeHash || h == ZeroCodeHash || h == NilCodeHash
}
```

`Account.IsEmptyCodeHash()` (`vendor/erigon/execution/types/accounts/account.go:588-590`) returns `a.CodeHash.IsEmpty()`. `DeserialiseV3` (`account.go:630-637`) interns 32 zero bytes as `ZeroCodeHash`, while `Account.Empty()` (`account.go:262-264`) checks `a.CodeHash == EmptyCodeHash`.

Across `vendor/erigon/execution/`, `ZeroCodeHash` is treated as empty in key consensus paths:
- **End-of-tx Finalise** (`encodeExistingEmptyRemovals`, `vendor/erigon/execution/state/transaction_state.go:2267`):
  `if !bal.IsZero() || nonce != 0 || !codeHash.IsEmpty() { continue }` — since `ZeroCodeHash.IsEmpty()` is `true`, a touched `(nonce=0, balance=0, codeHash=0)` account is deleted (`writes.SetEmptyRemoval`).
- **Parallel BAL empty-removal derivation** (`deriveEmptyRemoval`, `vendor/erigon/execution/state/versionmap_access.go:403, 411`): checks `!ch.IsEmpty()` and `!acc.CodeHash.IsEmpty()`.
- **`readCodeHash`** (`vendor/erigon/execution/state/read_paths.go:1372-1376`): normalizes `v.IsEmpty()` to `accounts.EmptyCodeHash` and caches it in `s.reads`.
- **`hasCreateCollision`** (`vendor/erigon/execution/vm/evm.go:700`): checks `targetNonce != 0 || !targetCodeHash.IsEmpty()`, treating `ZeroCodeHash` as having no code.
- **Commitment emission** (`TestEmitTouched_ZeroCodeHashFoldsAsEmpty`, `vendor/erigon/execution/stagedsync/committer_emit_test.go:217-232`): folds `ZeroCodeHash` to `empty.CodeHash`.

Intra-client nuance for `TransactionState.Empty(addr)`: `emptyFromWarmReads` and `emptyFromFields` (`vendor/erigon/execution/state/transaction_state.go:768, 790`) test `codeHash == accounts.EmptyCodeHash`. When `Empty(addr)` runs before `GetCodeHash(addr)`, `refreshCodeHash` (`read_paths.go:1418-1422`) returns the raw `ZeroCodeHash`, making `Empty(addr)` return `false`; if `GetCodeHash(addr)` already ran (`readCodeHash` at `read_paths.go:1374-1376`), `s.reads` holds `EmptyCodeHash` and `Empty(addr)` returns `true`.

Verdict: **PERMISSIVE / DIVERGENT** (deletes `codeHash = 0` accounts at Finalise and ignores `codeHash = 0` in `hasCreateCollision`).

### evm2

**Changed since May 2026 (`revm` replaced by `evm2` `v1.0.0`).** At the `AccountInfo` predicate layer (`vendor/evm2/crates/evm2/src/evm/state/account.rs:146-158`), the legacy `|| self.code_hash.is_zero()` branch from `revm` is gone:

```rust
    /// Returns whether this account is empty by the Spurious Dragon definition.
    #[inline]
    pub fn is_empty(&self) -> bool {
        let empty = self.balance.is_zero() && self.nonce == 0 && self.is_empty_code_hash();
        #[cfg(feature = "account-ext")]
        let empty = empty && self.extension.is_empty();
        empty
    }

    /// Returns whether the code hash is the empty code hash.
    #[inline]
    pub fn is_empty_code_hash(&self) -> bool {
        self.code_hash == KECCAK256_EMPTY
    }
```

`Account::is_existing_dead` (`account.rs:255-257`), `AccountHandle::is_empty_for_new_account_gas` (`account.rs:468-473`), and `State::finalize_transaction` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:973, 1002-1005`) all use `AccountInfo::is_empty()`.

**However**, at the database-cache layer (`vendor/evm2/crates/evm2/src/evm/db/cache.rs:200-202, 362-364, 435-439`), `CacheDB::get_account` (and `insert_contract_inner`) explicitly normalizes zero code hashes to `KECCAK256_EMPTY`:

```rust
        // The cache fields are public, so entries written directly can still carry a zero hash.
        if let Some(info) = &mut account {
            normalize_code_hash(info);
        }
...
/// Maps a zero code hash, which some databases use for no code, to the empty code hash.
#[inline]
fn normalize_code_hash(info: &mut AccountInfo) {
    if info.code_hash.is_zero() {
        info.code_hash = KECCAK256_EMPTY;
    }
}
```

(Tested directly by `cache_db_normalizes_zero_code_hash` at `cache.rs:593-613`.)

In `vendor/reth`:
- `BasicBlockExecutor` (`vendor/reth/crates/evm/evm/src/execute.rs:1064, 1075`), witness generation (`vendor/reth/crates/engine/tree/src/tree/payload_validator.rs:1106`), `PayloadBuilder` (`vendor/reth/crates/ethereum/payload/src/lib.rs:204`), `StateCacheDb` (`vendor/reth/crates/rpc/rpc-eth-types/src/cache/db.rs:21`), and `evm2`'s `eest` runner (`vendor/evm2/crates/eest/src/execute.rs:533`, `blockchaintest/execute.rs:1085`) execute over `CacheDB` / `InMemoryDB`, so `codeHash = 0` is rewritten to `KECCAK256_EMPTY` on load and `is_empty()` evaluates to `true`.
- By contrast, non-witness block validation (`payload_validator.rs:1110`) and `execute_block_bal` (`payload_validator.rs:1269`) pass `StateProviderDatabase` (`vendor/reth/crates/evm/evm/src/database.rs:66-68`) without `CacheDB`, forwarding `Account::into()` directly into `evm2`'s strict `AccountInfo::is_empty()`.

Verdict: **STRICT at `AccountInfo::is_empty()`, PERMISSIVE / DIVERGENT in `CacheDB`-backed `reth`/`evm2` execution**.

### ethrex

`vendor/ethrex/crates/common/types/account.rs:1132-1136`:

```rust
impl AccountInfo {
    pub fn is_empty(&self) -> bool {
        self.balance.is_zero() && self.nonce == 0 && self.code_hash == *EMPTY_KECCAK_HASH
    }
}
```

(Note: the historical `EMPTY_KECCACK_HASH` misspelling from May 2026 has been corrected to `EMPTY_KECCAK_HASH`.)

`LevmAccount::has_code` and `LevmAccount::is_empty` (`vendor/ethrex/crates/vm/levm/src/account.rs:524-534`) check `self.info.code_hash != *EMPTY_KECCAK_HASH` and `self.info.is_empty()`. `default_hook.rs:198, 207`, `system.rs:233, 1061, 1349`, and `guest-program-v2` (`vendor/ethrex/crates/guest-program-v2/crates/evm/src/state.rs:491-493`) all compare strictly against `EMPTY_KECCAK_HASH`. `AccountState::decode_unfinished` (`account.rs:985-1000`) decodes 32-byte `code_hash` verbatim.

Verdict: **STRICT** (`is_empty() == false` for `codeHash = 0`).

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/Account.cs:48, 64, 85`:

```csharp
_codeHash = codeHash == Keccak.OfAnEmptyString ? null : codeHash;
...
public bool IsEmpty => _codeHash is null && Balance.IsZero && Nonce == 0;
```

And `AccountStruct.IsEmpty` (`Account.cs:142`):

```csharp
public bool IsEmpty => Balance.IsZero && Nonce == 0 && CodeHash == Keccak.OfAnEmptyString.ValueHash256;
```

For `codeHash = 0x000…000`, `_codeHash` remains non-null (`0x000…000 != Keccak.OfAnEmptyString`), so both `Account.IsEmpty` and `AccountStruct.IsEmpty` return `false`. `StateProvider.IsDeadAccount` (`vendor/nethermind/src/Nethermind/Nethermind.State/StateProvider.cs:140-144`), `StateProvider.Commit` (`StateProvider.cs:847, 865`), and `WorldState.IsDeadAccount` (`WorldState.cs:493-497`) all use `IsEmpty`. `AccountDecoder.TryReadHash` (`AccountDecoder.cs:307-325`) reads 32-byte hashes verbatim (only `_slimFormat` with `0x80` restores `Keccak.OfAnEmptyString`).

Verdict: **STRICT** (`IsEmpty == false` for `codeHash = 0`).

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 | ethrex | nethermind |
|------------|------|------|--------|------|--------|------------|
| H1: implements `is_empty` | ✓ `state_object.go:90-92` | ✓ `AccountState.java:142-144` | ✓ `key_types.go:221-223`, `transaction_state.go:679, 2267` | ✓ `account.rs:147-158` | ✓ `account.rs:1132-1136` | ✓ `Account.cs:85, 142` |
| H2: treats `codeHash == 0` as empty | ✗ strict `EmptyCodeHash` | ✗ strict `!Hash.EMPTY.equals(getCodeHash())` (changed from `!getCode().isEmpty()`) | ✓ `CodeHash.IsEmpty()` covers `ZeroCodeHash` | ✗ `AccountInfo::is_empty()` strict; ✓ `CacheDB` normalizes `0 -> KECCAK256_EMPTY` (`cache.rs:435-439`) | ✗ strict `EMPTY_KECCAK_HASH` | ✗ strict `_codeHash is null` / `Keccak.OfAnEmptyString` |
| H3: Finalise deletion (`T1.1`) | ✗ retains | ✗ retains | ✓ deletes (`encodeExistingEmptyRemovals` at `transaction_state.go:2267`) | ✓ deletes under `CacheDB` (`InMemoryDB`, `BasicBlockExecutor`, witness); ✗ retains if `StateProviderDatabase` bypasses `CacheDB` | ✗ retains | ✗ retains |
| H4: `NEW_ACCOUNT_COST` / `CREATE2` collision | ✗ alive / collides | ✗ alive / collides | `Empty()`: `false` cold / `true` after `readCodeHash`; `hasCreateCollision`: ✓ no collision (`evm.go:700`) | ✓ dead / no collision under `CacheDB`; ✗ alive / collides without `CacheDB` | ✗ alive / collides | ✗ alive / collides |
| H5: code-bytes vs codeHash check | codeHash-direct | codeHash-direct (updated from code-bytes in 2026) | codeHash-direct (3 sentinels) | codeHash-direct + `CacheDB` normalization | codeHash-direct | codeHash-direct |

**2026-12-13 split**: 2-vs-4 (`splits: [erigon, reth]`, shifted from May 2026's 3-vs-3 `[besu, erigon, reth]`).

## Empirical tests

### 2026-12-14 probe verification (`items/099/fixture/`)

| Probe | Command | 2026-12-14 Result |
|-------|---------|-------------------|
| `predicate_check_geth.go` | `cd vendor/go-ethereum && go run ../../items/099/fixture/predicate_check_geth.go` | **Passed**: confirms `geth` `stateObject.empty()` returns `false` for `0x000...000`, `true` for `keccak("")`, `false` for arbitrary hash against `v1.17.11-40-gd8087aba2`. |
| `gen_fixture.go` | `cd vendor/go-ethereum && go run ../../items/099/fixture/gen_fixture.go` | **Passed**: builds genesis `STATE_ROOT=0x4df8c5fa6cef18c3f49806a8c433ffdd9268cf67ad496d1f4667884d340e3f04` with `TARGET.codeHash = 0x000...000` and signed tx `0x2f1c0d...2e426`. |
| `gen_fixture.py` | `python3 items/099/fixture/gen_fixture.py > /dev/null` | **Passed**: emits blockchain-test JSON fixture (`genesisHash=0xf1ea13...bf16`). |
| `predicate_check.rs` / `evm_run.rs` | `items/099/fixture/Cargo.toml` | **Historical (May 2026)**: targets legacy `vendor/revm`; superseded by `vendor/evm2` `v1.0.0` (`AccountInfo::is_empty` strict; `CacheDB::normalize_code_hash` pinned by upstream unit test `cache_db_normalizes_zero_code_hash` at `vendor/evm2/crates/evm2/src/evm/db/cache.rs:593-613`). |

### F-vectors

#### F1 (`T1.1`) — Touched `codeHash = 0` account at end-of-tx Finalise

- **Pre-state**:
  - `SENDER` (`0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b`): `balance = 1 ETH`, `nonce = 0`, `codeHash = keccak("")`.
  - `CALLER` (`0x1000000000000000000000000000000000001000`): `balance = 0`, `nonce = 1`, `code = 0x6000600060006000600073b94f5374fce5edbc8e2a8697c15331677e6ebf0b620ffffff100` (zero-value `CALL` to `TARGET`, `STOP`).
  - `TARGET` (`0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b`): `balance = 0`, `nonce = 0`, `storageRoot = EMPTY_ROOT`, `codeHash = 0x000...000` (injected at raw trie level; genesis `stateRoot = 0x4df8c5fa6cef18c3f49806a8c433ffdd9268cf67ad496d1f4667884d340e3f04`).
- **Trigger**: Legacy EIP-155 tx from `SENDER` (`nonce=0`, `to=CALLER`, `gasLimit=100000`, `gasPrice=1`, `value=0`, `chainId=1`, RLP `0xf8608001830186a0941000000000000000000000000000000000001000808025a06b7ac9269a78c074396460f9ab03da066ed0e3a6afca47e05bc1bfd6cd09534fa027374406601d25b8d2b82a52d75c19865ae82dd064baec82bb59acdba085fd14`) under SpuriousDragon+ (`EIP-161` active).
- **Per-client expected outcome**:
  - `geth`, `besu`, `ethrex`, `nethermind`: `TARGET` is touched by `CALL(value=0)` and `is_empty(TARGET) == false` -> `TARGET` is retained in post-state.
  - `erigon`: `encodeExistingEmptyRemovals` (`!codeHash.IsEmpty()`) evaluates `ZeroCodeHash.IsEmpty() == true` -> `TARGET` is deleted from post-state.
  - `reth` (`evm2` via `CacheDB`): `CacheDB::get_account` normalizes `codeHash = 0 -> KECCAK256_EMPTY`, so `State::finalize_transaction` evaluates `is_empty() == true` -> `TARGET` is deleted (unless executing directly over `StateProviderDatabase` without `CacheDB`).
- **Divergence claim**: Post-state trie root (`stateRoot`) diverges between the strict group (`TARGET` present) and the permissive group (`TARGET` deleted).

#### F2 (`T2.1`) — `CALL` with non-zero value to `codeHash = 0` target (`NEW_ACCOUNT_COST`)

- **Pre-state**: `SENDER` with `1 ETH`, `CALLER` contract executing `CALL(TARGET, value=1 wei)`, and `TARGET` with `(nonce=0, balance=0, codeHash=0x000...000)`.
- **Trigger**: Tx from `SENDER` to `CALLER` with `gasLimit = 60000`.
- **Per-client expected outcome**:
  - `geth`, `besu`, `ethrex`, `nethermind`: `TARGET` is considered alive (`is_empty == false`), so no `NEW_ACCOUNT_COST` (`25_000`) is charged.
  - `reth` (`evm2` via `CacheDB`): `CacheDB` normalizes `codeHash = 0 -> KECCAK256_EMPTY`, so `is_empty_for_new_account_gas` charges `25_000` gas.
  - `erigon`: `TransactionState.Empty` returns `false` on cold `refreshCodeHash` (no `25_000` charge), or `true` (`25_000` charge) if `readCodeHash` already populated `s.reads` with `EmptyCodeHash`.
- **Divergence claim**: Gas used, sender ETH refund, `receiptRoot`, and `stateRoot` diverge.

#### F3 (`T2.2`) — `CREATE2` collision check against `codeHash = 0` account

- **Pre-state**: `TARGET` at the deterministic `CREATE2` address of `(CALLER, salt=0, keccak(initcode))` with `(nonce=0, balance=0, codeHash=0x000...000, storageRoot=EMPTY_ROOT)`.
- **Trigger**: Tx calling `CALLER`, which executes `CREATE2` to that address.
- **Per-client expected outcome**:
  - `geth`, `besu`, `ethrex`, `nethermind`: `codeHash != keccak("")` triggers `CREATE2` collision -> deployment fails, returns `0`.
  - `erigon` (`hasCreateCollision` checks `!targetCodeHash.IsEmpty()`) and `reth` (`evm2` via `CacheDB` normalizing `0 -> KECCAK256_EMPTY`): no collision detected -> `CREATE2` proceeds and deploys code.
- **Divergence claim**: Deployment success/failure, `stateRoot`, and `receiptRoot` diverge.

## Conclusion

The `codeHash == 0` EIP-161 emptiness divergence remains **active on synthetic state (`impact: synthetic-state`)**, but has **shifted from a 3-vs-3 split in May 2026 to a 2-vs-4 split on the 2026-12-13 client pins**:

- **Remediated in `besu`**: `AccountState.hasCode()` now tests `!Hash.EMPTY.equals(getCodeHash())`, moving `besu` into the strict group alongside `geth`, `ethrex`, and `nethermind`.
- **Partially remediated at predicate layer in `evm2`, still permissive in `CacheDB`**: `evm2` `v1.0.0` removed `|| self.code_hash.is_zero()` from `AccountInfo::is_empty()`, but `CacheDB::get_account` still normalizes `0 -> KECCAK256_EMPTY` (`normalize_code_hash`), preserving the permissive behavior on `CacheDB`-backed `reth` and `evm2` (`InMemoryDB`) execution paths.
- **Unchanged in `erigon`**: `CodeHash.IsEmpty()` still treats `ZeroCodeHash` as empty across `encodeExistingEmptyRemovals`, `deriveEmptyRemoval`, `readCodeHash`, and `hasCreateCollision`.

Because no mainnet consensus rule can produce `codeHash = 0`, mainnet state remains unaffected, while custom genesis, state-test fixtures, or malformed DB/snap-sync state will fork `erigon` and `CacheDB`-backed `reth` from `geth`, `besu`, `ethrex`, and `nethermind`.
