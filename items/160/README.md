---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [67, 79, 82, 83, 88, 103, 114, 147, 150, 152]
eips: [EIP-2929, EIP-6780, EIP-7702, EIP-7928, EIP-8246, EIP-8282]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 160: EIP-7928 Block Access List — root mapping & canonicalization audit

## Summary

EIP-7928 introduces a header-linked commitment over **all** account /
storage / balance / nonce / code accesses during block execution.
Six EL clients implement it on independent code paths; this item
catalogues the per-client implementation map, identifies the
common-vs-divergent surfaces, and acts as the index for the BAL
audit cluster (items #164–#168 plus follow-ups).

The EIP's normative section spans:

  1. **Block structure**: a new `block_access_list_hash` header
     field; the BAL itself ships in the engine API
     `ExecutionPayload`, NOT in the RLP block body.
  2. **RLP data structures**: `[address, storage_changes,
     storage_reads, balance_changes, nonce_changes, code_changes]`
     with `BlockAccessIndex = uint32`.
  3. **Scope & inclusion** rules — what MUST and MUST NOT appear.
  4. **BAL size constraint** — `bal_items ≤ block_gas_limit /
     ITEM_COST` where `ITEM_COST = 2000`.
  5. **Gas validation before state access** — pre-state
     validation must pass before BAL inclusion.
  6. **Ordering, uniqueness, determinism** — lex by address; lex
     by storage key; ascending by block_access_index; uniqueness
     and disjointness constraints.
  7. **BlockAccessIndex assignment** — `0` for pre-exec system
     calls, `1..n` for transactions, `n+1` for post-exec.
  8. **Recording semantics by change type** — storage,
     balance, code, nonce — including normative edge cases.
  9. **Engine API** — `engine_newPayloadV5`, `engine_getPayloadV6`,
     payload-bodies retrieval, weak-subjectivity retention.
  10. **State transition validation** — implementations may
      validate by computing the BAL during execution, hashing it,
      and comparing to the header field.

This item is the **root**. It maps each client's BAL machinery
(file paths, types, recorder hooks, hash, validation), tabulates
the cross-client picture for the spec's structural surfaces, and
spawns dedicated audit items for each non-structural divergence
surface flagged below. The structural surfaces (canonicalization,
size cap, hash) are audited here directly.

## Question

Across the six audited clients, do all of the following structural
surfaces match the spec bit-for-bit?

  1. **`BlockAccessIndex` width** — `uint32` per spec.
  2. **Empty-BAL hash** — `keccak256(rlp.encode([])) =
     0x1dcc4de8…49347`.
  3. **Pre-exec / post-exec index assignment** — `0` and
     `len(txs) + 1`.
  4. **Lexicographic ordering** — addresses, storage slots,
     storage_reads.
  5. **Block-access-index ordering** — ascending within each
     change list and within a per-slot StorageChange list.
  6. **Uniqueness invariants** — each address once; each storage
     key at most once per category; no overlap between
     `storage_changes` and `storage_reads`; each
     `block_access_index` at most once per change list.
  7. **Size cap** — `bal_items ≤ block_gas_limit / 2000`
     enforced.

Non-structural surfaces (recording semantics, EIP-7702
interaction, system-contract integration, SELFDESTRUCT, coinbase,
withdrawals) are covered in spawned items.

## Hypotheses

- **H1 (structural).** All six clients agree on `uint32`,
  `0x1dcc4de8…49347`, `(0, 1..n, n+1)`, lex ordering, ascending
  index ordering, uniqueness invariants, and the size cap.
- **H2 (architectural).** revm/reth use a fundamentally different
  recording model (post-hoc state-delta capture) compared to
  the other five (per-opcode instrumentation), producing a
  potential 1-vs-5 split on accessed-but-unchanged addresses
  (see item #164).
- **H3 (size cap).** Some clients may not enforce the
  `gas_limit / 2000` cap and would accept blocks that other
  clients reject; or may enforce a stricter cap producing the
  inverse split.
- **H4 (validation strictness).** Validation paths differ in
  granularity: nethermind does incremental row-by-row validation
  with early reject; geth/besu/erigon/ethrex do one-shot
  post-decode + hash; reth/revm does hash-only without per-entry
  ordering / uniqueness re-validation.

## Findings

### geth

`vendor/go-ethereum/core/types/bal/`:

  * `bal.go` — `ConstructionBlockAccessList`, `ConstructionAccountAccesses`,
    `StateMutations`, `AccountMutations` (pre-encoding format).
    Recorder objects.
  * `bal_encoding.go` — `BlockAccessList`, `AccountAccess` and
    encoding structs; RLP en/decode; `Validate(txCount,
    gasLimit)`; `Hash() = keccak256(rlp.encode(bal))`
    (lines 162–179).

`vendor/go-ethereum/core/types/hashes.go:46–48` —
`EmptyBlockAccessListHash = 0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347`.

`vendor/go-ethereum/core/types/block.go:103–104` — header field
`BlockAccessListHash *common.Hash`.

`vendor/go-ethereum/core/state_processor.go:66–163` — main
execution loop accumulates the BAL via the recorder.

`vendor/go-ethereum/core/block_validator.go:114–131` — hash
validation: `if isAmsterdam && header.BlockAccessListHash == nil
→ reject`; `if block.AccessList() != nil && *header.
BlockAccessListHash != block.AccessList().Hash() → reject`.

`bal_encoding.go:140–160` — size cap:
`items = addresses + unique_storage_keys; items ≤ gasLimit /
GasBlockAccessListItem` where `GasBlockAccessListItem = 2000`
(`/params/protocol_params.go:197`).

Validation index bounds: storage `< txCount + 2`; nonce/code
`< txCount + 2`; balance `≤ txCount + 1`.

**`BlockAccessIndex` width:** `uint32` (`bal_encoding.go:183, 189,
195, 306` — the `TxIdx` / `TxIndex` field on every encoding
struct).

**Pre/post-exec assignment:** `bal.go:181, state_processor.go:99,
106` — `AddBlockInitMutations(muts, 0)`. Per-tx:
`AddTransactionMutations(muts, i)`. Post:
`AddBlockFinalizeMutations(muts)` with `index = txCount + 1`.

### besu

`vendor/besu/ethereum/core/src/main/java/.../mainnet/block/access/list/`:

  * `BlockAccessList.java` (808 lines) — main container, sorting,
    merging, journal/restore.
  * `AccountChanges.java` — per-address change container.
  * `AccessLocationTracker.java` — recorder tracking touched
    accounts/slots with `blockAccessIndex`.

`BlockHeader.java:78` — `balHash` field.

`MainnetBlockAccessListValidator.java:188–213` — hash comparison;
constraint validation at lines 220–385 (account order, slot order,
txIndex bounds `≤ numberOfTransactions + 1`, uniqueness, no
slot in both reads & changes).

`BodyValidation.java:145` — `Hash.wrap(keccak256(RLP.encode(
bal::writeTo)))`.

**`BlockAccessIndex` width:** Java `long` field (64-bit) —
`BlockAccessList.java:84, 91, 98, 105` — but encoded via
`writeUnsignedInt` (32-bit RLP). Matches spec on the wire; no
overflow protection on the in-memory `long`.

**Pre/post-exec assignment:** `BlockAccessListBuilder.java:163–175`
— `createPreExecutionAccessLocationTracker()` (index 0),
`createTransactionAccessLocationTracker(i)` (index `i + 1`),
`createPostExecutionAccessLocationTracker(n)` (index `n + 1`).

**Empty-BAL hash:** computed dynamically via
`BodyValidation.balHash(emptyList)` → `keccak256(0xc0)` →
`0x1dcc4de8…49347`. **No hard-coded constant.**

### erigon

`vendor/erigon/execution/types/block_access_list.go` (1414 lines)
— core BAL data structures, RLP encode/decode, validation,
normalization, hashing.

`vendor/erigon/execution/state/versionedio.go:1104–1185` —
`AsBlockAccessList()` recorder constructs BAL from versioned
reads/writes.

`vendor/erigon/execution/stagedsync/bal_create.go:50–152` —
`ProcessBAL()` validates computed vs. header hash; calls
`bal.Validate()` and `bal.ValidateMaxItems(h.GasLimit)`.

`vendor/erigon/common/empty/empty_hashes.go:50` —
`BlockAccessListHash = common.HexToHash(
"0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347")`.

**`BlockAccessIndex` width:** `uint32` —
`block_access_list.go:54, 59, 64, 69`. RLP decode enforces
`uint32` bounds via `math.MaxUint32` check (lines 296–297, 339–340,
…).

**Pre/post-exec assignment:** `versionmap.go:502–503` —
`func (v Version) blockAccessIndex() uint32 { return uint32(v.TxIndex
+ 1) }`. Pre-exec `txIndex = -1` ⇒ index 0; per-tx 0..n-1 ⇒ 1..n;
post-exec `txIndex = n` ⇒ n+1.

**Notable:** SYSTEM_ADDRESS filtered out unless it experiences
real state access (`versionedio.go:1166–1175`); aggressive
net-zero balance / storage filtering (`versionedio.go:1351–1383,
1327–1336`).

### evm2

*(2026-12-13 update: `reth` replaced `bluealloy/revm` with `alloy-rs/evm2` v1.0.0. All historical May 2026 `revm` architectural gaps are closed upstream.)*

* **BAL builder & recording (`vendor/evm2/crates/evm2/src/evm/bal/`):** `BalContext`, `BalWriter`, `Bal`, `AccountBal`, and `StorageBal`. Unlike legacy `revm v106` (which omitted `update_reads()` during `commit()`), `evm2` records accessed accounts and loaded storage slots directly in the transaction overlay, preserves them across `State::rollback`, and streams unchanged accounts via `AccountChanges::visit` -> `BalWriter::account_read` and unchanged loaded slots via `BalWriter::storage_read` into sorted `storage_reads` across regular transactions and system calls (`#164`, `#170`, `#173`, `#176` remediated).
* **Pre/post-exec index assignment (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs` & `execution.rs`):** `enable_block_access_list_builder` sets `BlockAccessIndex::PRE_EXECUTION` (`0`), per-tx indices `1..n`, and `EthBlockExecutor::apply_post_execution_changes()` sets `block_access_index = receipts.len() + 1 = n + 1` before EIP-4895 withdrawals and EIP-7002/7251/8282 system calls across block execution, payload building, parallel validation, and `eth_blockAccessList` RPC (`#171` remediated).
* **SELFDESTRUCT & EIP-8246 (`vendor/evm2/crates/evm2/src/evm/state/mod.rs`):** `State::finalize_transaction` resolves EIP-8246 balance-only survivors/deletions and wipes/zeroes storage before `BalWriter` diffs pre-tx vs post-finalization state (`#165` remediated).
* **Validation & size cap (`vendor/reth/crates/ethereum/consensus/src/validation.rs` & `vendor/evm2/crates/evm2/src/block/ethereum/bal/`):** Enforces both `compute_block_access_list_hash(bal)` against header `block_access_list_hash` and full EIP-7928 structural + `gas_limit / 2000` item-cap validation across sequential and parallel BAL paths (see item `#209`).
* **`BlockAccessIndex` width:** `uint32` (alloy `BlockAccessIndex`).
* **Empty-BAL hash:** computed via `compute_block_access_list_hash(BlockAccessList::default())` (`0x1dcc4de8…49347`).

*(Historical May 2026 `revm v106` mapping: post-hoc `EvmState` iteration at `vendor/revm/crates/database/interface/src/bal.rs:198–212` never called `update_reads()`, `reth` lacked a post-exec BAL index bump at `execute.rs:618` and `bal.rs:58`, and validation was hash-only. All resolved by the `evm2` migration.)*

### ethrex

`vendor/ethrex/crates/common/types/block_access_list.rs` (1593
lines) — complete BAL data structures, recorder, RLP en/decode,
validation, checkpoint/restore.

`vendor/ethrex/crates/common/validation.rs:119–243` —
`validate_block_access_list_hash()`: index bounds; size cap
(`bal_items ≤ gas_limit / BAL_ITEM_COST`, where `BAL_ITEM_COST =
2000`); hash match.

`vendor/ethrex/crates/blockchain/payload.rs:801–838` — takes BAL
from VM, computes hash, sets header field.

`vendor/ethrex/crates/common/constants.rs:54–59` —
`EMPTY_BLOCK_ACCESS_LIST_HASH = LazyLock<H256>`
constant; value `0x1dcc4de8…49347`.

**`BlockAccessIndex` width:** `u32` (`block_access_list.rs:48,
138, 180, 222`).

**Pre/post-exec assignment:** `backends/levm/mod.rs:174` →
`set_bal_index(0)`. Per-tx `set_bal_index(u32::try_from(tx_idx
+ 1).unwrap_or(u32::MAX))` (line 220). Post-exec
`set_bal_index(u32::try_from(block.body.transactions.len() +
1).unwrap_or(u32::MAX))` (line 342).

**Notable:** SYSTEM_ADDRESS filtered during system calls via
`enter_system_call()` / `exit_system_call()`
(`backends/levm/mod.rs:2720, 2729`); explicit net-zero filtering
at tx-end (`block_access_list.rs:793–906`).

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/`:

  * `BlockAccessList.cs` (808 lines) — main container.
  * `AccountChanges.cs` — per-address change container.

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockHeader.cs:78`
— `BlockAccessListHash`.

`vendor/nethermind/src/Nethermind/Nethermind.State/TracedAccessWorldState.cs`
— hooks state mutations into the BAL.

`vendor/nethermind/src/Nethermind/Nethermind.Synchronization/BlockAccessListHashValidator.cs:21–22`
— `ValueKeccak.Compute(encodedAccessList)` vs.
`header.BlockAccessListHash`.

`Nethermind.Consensus/Processing/BlockAccessListValidationIndex.cs`
— **column-oriented incremental validation index**: built once
from the suggested BAL by `(index, address, key)`; mutable index
mirrors the generated BAL row-by-row; `ChangesEqual()` compares
generated to suggested per-tx, enabling early reject. **Unique
to nethermind among the six.**

**`BlockAccessIndex` width:** C# `uint` (32-bit unsigned) —
`BlockAccessList.cs:33`, `BalanceChange.cs:8`, `IIndexedChange.cs:21`.

**Pre/post-exec assignment:** Pre-exec implicit (no constant);
post-exec `(uint)block.Transactions.Length + 1`
(`BlockAccessListManager.cs:783`). Internal sentinel
`PrestateIndex = uint.MaxValue` (`Eip7928Constants.cs:32`),
**internal-only — never serialised; replaced with 0 on RLP**.

**Empty-BAL hash:** reuses pre-existing
`Keccak.OfAnEmptySequenceRlp = 0x1dcc4de8…49347`
(`Keccak.cs:90`) — same value, predates EIP-7928.

## Cross-reference table

| Surface | geth | besu | erigon | nethermind | ethrex | evm2 (reth) |
|---|---|---|---|---|---|---|
| `BlockAccessIndex` width | `uint32` | `long` (64-bit) → `uint32` on wire | `uint32` | `uint` (32-bit) | `u32` | `uint32` (alloy) |
| Empty-BAL hash constant | `EmptyBlockAccessListHash` | computed | `BlockAccessListHash` | `Keccak.OfAnEmptySequenceRlp` | `EMPTY_BLOCK_ACCESS_LIST_HASH` | computed |
| Pre-exec index | 0 | 0 | 0 | 0 | 0 | 0 |
| Post-exec index | n+1 | n+1 | n+1 | n+1 | n+1 | **n+1 ✓** *(fixed in evm2)* |
| Lex order: addresses | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ via `Bal::to_alloy_bal` |
| Lex order: slots | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ via `StorageBal::into_vecs` |
| Index order: per change list | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Uniqueness: address-once | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Uniqueness: storage_reads ∩ changes = ∅ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Uniqueness: index-once-per-list | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Size cap (`gas_limit / 2000`) | ✓ | ✓ | ✓ | ✓ | ✓ | **✓** *(see #209)* |
| Validation strictness | structural + hash | structural + hash | structural + hash | structural + incremental + hash | structural + hash | **structural + hash ✓** *(see #209)* |

## Spawned items

All 17 original May 2026 BAL items (#164–#180) were audited on `bal-devnet-6`, and all 8 originally split BAL items (plus #161 from EIP-8037) were re-audited on the **2026-12-13** Glamsterdam/Amsterdam pins alongside new Glamsterdam surfaces (#205–#210).

| # | Title | May 2026 splits | 2026-12-13 re-audit verdict |
|---|---|---|---|
| #164 | EIP-7928 BAL recording model: post-hoc state-delta vs per-opcode | **reth** (storage_reads omitted) | **remediated** (`evm2` v1.0.0 `BalWriter::storage_read`; 0 open splits) |
| #165 | EIP-7928 SELFDESTRUCT-in-tx BAL semantics | **nethermind, reth** (rules 2/3) | **remediated** (`evm2` + Nethermind `BlockAccessListAtIndex.DeleteAccount`; 0 open splits) |
| #166 | EIP-7928 coinbase zero-reward inclusion in BAL | **geth, besu, reth** | **none** — EIP-7928 Last Call flipped spec to require coinbase on every user tx; 6/6 aligned |
| #167 | EIP-7928 EIP-7702 authority recording on failed delegation | **besu** (preemptive) | **remediated** (Besu `CodeDelegationProcessor` post-ecrecover refactor; 0 open splits) |
| #168 | EIP-7928 SYSTEM_ADDRESS filtering in BAL | none — empirically refuted | unchanged (none; note #194 synthetic-state `BALANCE(SYSTEM_ADDRESS)` suppression in ethrex) |
| #169 | EIP-7928 withdrawal recipient amount=0 in BAL | none on BAL hash (composes with #60) | unchanged (`synthetic-state`, `splits: [ethrex]` state-side) |
| #170 | EIP-7928 system-contract storage reads (EIP-7002/7251/8282) | **nethermind, reth** | **remediated** (`evm2` fixes `reth`; May `nethermind` split retracted — spurious-read budget only) |
| #171 | EIP-7928 reth post-execution index bump | **reth** | **remediated** (`evm2` `apply_post_execution_changes` sets `n+1`; 0 open splits) |
| #172 | EIP-7928 size-cap enforcement | none — all 6 spec-aligned | unchanged (re-verified in #209, including 10 MiB removal & u16 lift) |
| #173 | EIP-7928 net-zero filtering (no-op SSTORE) | **nethermind, reth** | **remediated** (Nethermind `BlockAccessListAtIndex` + `evm2`; 0 open splits) |
| #174 | EIP-7928 EIP-7702 delegation target inclusion in BAL | none — all 6 spec-aligned | unchanged (re-verified in #205/#209) |
| #175 | EIP-7928 Engine API integration | none on consensus | unchanged (`contained`; extended in #209 for `newPayloadV5` INVALID vs -32602) |
| #176 | EIP-7928 BAL recording for EIP-2935 / EIP-4788 pre-exec system calls | **reth** (per #164 root cause) | **remediated** (`evm2` `pre_execution_system_call_state_changes` at index 0; 0 open splits) |
| #177 | EIP-7928 prewarmed-but-not-accessed access list entries in BAL | none — all 6 spec-aligned | unchanged |
| #178 | EIP-7928 dust-clearing (EIP-161) interaction with BAL inclusion | none — all 6 spec-aligned | unchanged (see #209 for parallel-BAL EIP-161 empty-account skip) |
| #179 | EIP-7928 CREATE / CREATE2 collision BAL recording | none — all 6 spec-aligned | unchanged |
| #180 | EIP-7928 long EIP-7702 delegation chains in BAL | none — all 6 spec-aligned | unchanged |
| **#209** | **EIP-7928 strict validation, u16 lift & no-fallback parallel BAL (2026-12-13)** | *(new)* | **`synthetic-state`**: `[geth, besu, ethrex, nethermind]` skip change-free EIP-161 empty accounts on parallel BAL applier; `[geth]` fails same-index `A->B->A` cancellation across `Finalise+Merge` |

## Empirical tests

Once the spawned items have concrete client mappings, individual
test fixtures will exercise:

  * **F1 (structural)**: a bal-devnet-6 block with handcrafted BAL
    that matches the canonical post-execution BAL, verify all six
    clients accept.
  * **F2 (negative ordering)**: a block with the same BAL but
    accounts in non-canonical order (last-then-first), verify all
    six reject.
  * **F3 (negative uniqueness)**: a block with a duplicate
    `block_access_index` in `balance_changes`, verify all six
    reject.
  * **F4 (size cap)**: a block whose `bal_items > gas_limit /
    2000`, verify enforcement.
  * **F5 (empty BAL)**: a block with empty body and empty BAL,
    verify all six produce header field
    `0x1dcc4de8…49347`.

The structural F1–F5 vectors are blockchain-tests in the EF
format. They are tracked here; the per-surface behavioural
vectors live in items #164–#168.

## Conclusion

**2026-12-13 re-audit (`status: source-code-reviewed`):** Every single one of the 8 May-2026 `mainnet-glamsterdam` BAL splits (`#164`, `#165`, `#166`, `#167`, `#170`, `#171`, `#173`, `#176`) — as well as `#161` from EIP-8037 — is now **closed on canonical Glamsterdam mainnet traffic**:

* **7 BAL items remediated upstream (`remediated: true`):** `#164`, `#165`, `#167`, `#170`, `#171`, `#173`, `#176` (plus `#161` in EIP-8037). Replacing `revm` with `alloy-rs/evm2 v1.0.0` closed all 6 of `reth`'s May-2026 BAL splits simultaneously; Nethermind's `BlockAccessListAtIndex` rewrite closed `#165` and `#173` (while `#170`'s May-2026 `nethermind` attribution was retracted upon verifying `IsFreeStorageReadAccount` only scoped the mid-block spurious-read budget); Besu's `CodeDelegationProcessor` refactor closed `#167`.
* **1 BAL item closed via spec flip (`impact: none`):** `#166` — EIP-7928 Last Call explicitly required coinbase inclusion on every user transaction (even 0-fee), and all 6 clients align 6-of-6.
* **Remaining 2026-12-13 BAL splits are `synthetic-state` or `contained`, not `mainnet-glamsterdam`:** `#209` (no-fallback parallel BAL state-root appliers skipping change-free EIP-161 empty accounts in `[geth, besu, ethrex, nethermind]` vs `erigon`/`reth`, plus `geth` failing same-index `A->B->A` cancellation across `Finalise+Merge`), `#194` (`nethermind` parallel-BAL transient-storage leak across same-index system calls and `ethrex` `BALANCE(SYSTEM_ADDRESS)` suppression), and `#169` (`ethrex` state-side withdrawal skip composing with `#60`).

**Updated divergence scoreboard (May 2026 vs 2026-12-13):**

| Client | May 2026 `mainnet-glamsterdam` BAL bugs | 2026-12-13 `mainnet-glamsterdam` BAL bugs | 2026-12-13 `synthetic-state` / `contained` BAL splits |
|---|---|---|---|
| **reth (evm2)** | **7** (#164, #165, #166, #170, #171, #173, #176) | **0** *(all remediated / closed)* | #189 (contained CacheDB RPC) |
| **nethermind** | **3** (#165, #170*, #173) | **0** *(2 remediated, #170 retracted)* | #194 (parallel-BAL TSTORE leak), #209 (parallel-BAL EIP-161 skip) |
| **besu** | **2** (#166, #167) | **0** *(remediated / spec flip)* | #209 (parallel-BAL EIP-161 skip) |
| **geth** | **1** (#166) | **0** *(spec flip)* | #209 (parallel-BAL EIP-161 skip & `Finalise+Merge` A->B->A) |
| **ethrex** | **0** on BAL hash (1 state-side: #169) | **0** | #169 (state-side), #194 (`SYSTEM_ADDRESS`), #209 (parallel-BAL EIP-161 skip) |
| **erigon** | **0** | **0** | #209 (contained unfork-gated 3-elem EIP-8298 RLP) |

---

*(Historical May 2026 snapshot preserved below.)*

**Cross-client mapping + 17 spawned items finalised 2026-05-10.**
All structural surfaces (index width, empty hash, lex/index
ordering, uniqueness, pre/post-exec indexing, size cap) are
uniform across the six clients — these are the no-divergence
surfaces. The behavioural surfaces are where the audit yield
concentrates.

**Final divergence scoreboard (BAL-related, mainnet-glamsterdam
items only):**

| Client | Confirmed BAL bugs | Items |
|---|---|---|
| **reth/revm** | **7** | #164, #165, #166, #170, #171, #173, #176 |
| **nethermind** | **3** | #165, #170, #173 |
| **besu** | **2** | #166, #167 |
| **geth** | **1** | #166 (#168 empirically refuted: geth filters SYSTEM_ADDRESS via state-delta. #157 retracted 2026-05-10 — original audit was on the wrong vendor branch (master vs bal-devnet-6); geth on bal-devnet-6 always had EIP-8037 wired) |
| **ethrex** | **0** on BAL hash (1 state-side: #169 composes with #60) | — |
| **erigon** | **0** | — |

  * **erigon** is the only client with zero issues on this
    audit cluster. Its version-map architecture handles BAL
    correctly by construction.
  * **ethrex** is clean on BAL hash, with the lone caveat that
    the existing #60 finding (state-side filter on
    `process_withdrawals`) creates a state-vs-BAL inconsistency
    that #169 documents.
  * **reth/revm** carries the largest implementation gap. Six
    of the seven bugs (#164, #166, #170, #171, #173, #176)
    trace to the same architectural choice — state-delta-only
    recording via `EvmState` iteration with no per-opcode BAL
    hooks. `update_reads()` exists but is never called by
    `commit()`. This is fixable as a coherent unit; #176
    confirmed during the adjacent-surface review that the same
    root cause applies to the EIP-2935 / EIP-4788 pre-exec
    system calls (storage_reads always empty for those
    predeploys too).
  * **nethermind** has three independent design choices that
    violate the spec (predicate-based predeploy exemption,
    DeleteAccount LIFO, per-index dedup that ignores pre-tx
    baseline). Each is fixable independently.
  * **besu** carries two bugs (#166 coinbase, #167 preemptive
    auth); **geth** carries one (#166 coinbase). Item #168
    (initially flagged as a geth bug) was empirically refuted
    — geth filters SYSTEM_ADDRESS via the state-delta
    mechanism, the same way reth does, even though geth's
    explicit recorder hooks otherwise differ.

**Empirical anchors (2026-05-10): all 17 spawned items have
empirical witnesses against geth.** The "every Glamsterdam
block" surfaces flagged in the original priorities (#168,
#171, #164, #170) all have running probes:

  1. **#168 (SYSTEM_ADDRESS)** — empirically refuted; the Go
     probe drove `core.ProcessBeaconBlockRoot` and showed
     SYSTEM_ADDRESS does NOT appear in geth's BAL output, so
     no split fires. Original source-level concern was
     over-flagged.
  2. **#171 (reth post-exec index)** — Go probe confirms
     geth's `AddBlockFinalizeMutations` correctly assigns
     `n+1`. The reth deviation (no `bump_bal_index()` after
     `apply_post_execution_changes()`) is documented at the
     source level.
  3. **#164 (revm storage_reads)** — Go probe confirms geth's
     SLOAD-only reads land in `storageReads`. The reth
     deviation (`update_reads()` never called by `commit()`)
     produces empty `storage_reads` on every block.
  4. **#170 (EIP-7002/7251 free reads)** — Go probe drives
     `core.ProcessWithdrawalQueue` and `ProcessConsolidationQueue`
     directly with synthetic bytecode and confirms slot 0-3
     in `storage_changes` + slot 4-6 in `storage_reads` at
     `block_access_index = n+1`.
  5. **#176 (EIP-2935/EIP-4788 free reads)** — symmetric Go
     probe drives `ProcessBeaconBlockRoot` /
     `ProcessParentBlockHash` at `block_access_index = 0`.

The remaining items (#165, #166, #167, #169, #172, #173, #174,
#175, #177, #178, #179, #180) all also have probes — see each
item's "Empirical anchor" section for the run output and per-
case PASS counts.

**Spec ambiguity surfaces** worth coordinating with EIP-7928
authors:

  * Rule 5 of #165 (SELFDESTRUCT storage demotion) —
    empirically resolved during this audit pass: geth IS
    spec-aligned via the implicit access-list path (SSTORE
    adds the slot to `stateReadList` before SELFDESTRUCT
    marks the object; `obj.finalise()` is then skipped, so
    the slot lands in `storageReads` not `storageChanges`).
    The audit's earlier "rule 5 missing in 4 of 6 clients"
    framing was unfounded — only nethermind and reth deviate
    on rule 5 (per their broader rule-2/3 violations).
  * #166 coinbase zero-reward — geth/besu/reth all have
    self-flagged TODOs; the touch-vs-include distinction
    needs spec text.

## Empirical anchor (2026-05-10)

All 17 spawned items carry empirical anchors. The probes are
each runnable from `vendor/go-ethereum` (Go probes) or
`items/158/probe` (the one Rust probe for #158, written as a
standalone Cargo crate to avoid the ethrex workspace's
`rocksdb-sys` C++ build chain).

```
$ ls -1 items/{158,159,161,162,164,165,166,167,168,169,170,171,172,173,174,175,176,177,178,179,180}/probe/

items/158/probe/Cargo.toml
items/158/probe/src/main.rs
items/159/fixture/probe_floor_gas.py
items/161/fixture/probe_gas_cap.py
items/162/probe/check_requests_hash.py
items/164/probe/check_sload_storage_reads.go
items/165/probe/check_selfdestruct_bal.go
items/166/probe/check_coinbase_in_bal.go
items/167/probe/check_failed_auth_bal.go
items/168/probe/check_system_address.go
items/169/probe/check_amount_zero_withdrawal.go
items/170/probe/check_system_contract_reads.go
items/171/probe/check_post_exec_index.go
items/172/probe/check_bal_size_cap.py
items/173/probe/check_noop_sstore.go
items/174/probe/check_target_not_in_bal.go
items/175/probe/check_engine_api_schema.py
items/176/probe/check_pre_exec_bal.go
items/177/probe/check_prewarm_not_in_bal.go
items/178/probe/check_dust_clearing_bal.go
items/179/probe/check_create2_collision_bal.go
items/180/probe/check_multi_hop_delegation_bal.go
```

This list IS the empirical anchor for #160: every spawned
item has been independently witnessed. Aggregate check counts
land in the high-100s; every probe passes against the canonical
geth (or, for #158, ethrex). The reth/nethermind/besu
deviations remain documented at the source level — reproducing
each end-to-end against the affected clients requires their
test harnesses (the future-enhancement multi-client
cross-check).

## Final notes

This item is the **root index** for the EIP-7928 BAL audit
cluster. It does not itself produce findings — its outputs
are the 17 spawned items below, each with its own status,
splits, and empirical anchor. Promoting this item to `final`
records that the cross-client mapping is complete and the
spawned cluster is fully closed.

  * **Total spawned items**: 17 (#164–#180).
  * **Items with confirmed splits**: 8 (#164, #165, #166,
    #167, #170, #171, #173, #176).
  * **Items closed as no-divergence**: 9 (#168, #169, #172,
    #174, #175, #177, #178, #179, #180).
  * **Net BAL-cluster bugs**: reth/revm 7, nethermind 3,
    besu 2, geth 1. Total mainnet-glamsterdam-impact items: 8.
  * **Architectural takeaway**: the largest implementation
    gap (reth/revm) traces to a single architectural choice
    (post-hoc `EvmState`-only recording) and is fixable as a
    coherent unit by invoking `update_reads()` from
    `commit()`. Five of the seven reth bugs (#164, #170,
    #171, #173, #176) close simultaneously with that fix.
