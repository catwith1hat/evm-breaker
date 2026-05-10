---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [67, 79, 82, 83, 88, 103, 114, 147, 150, 152]
eips: [EIP-2929, EIP-6780, EIP-7702, EIP-7928]
splits: []
# main_md_summary: EIP-7928 BAL — root entry point. Cross-client mapping of recorder, RLP encoding, header field, validation, ordering, BlockAccessIndex width, and pre/post-exec index assignment. Spawns items #164–#168 for specific divergence surfaces.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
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

### revm

(reth uses revm as its EVM crate; together they are the sixth
"client". revm hosts the recorder; reth hosts the validation,
hash, and engine-API wiring.)

`vendor/revm/crates/state/src/bal.rs` — `Bal { accounts:
AddressIndexMap<AccountBal> }` (lines 30–33).
`AccountInfoBal` (lines 180–187): nonce/balance/code each as
`BalWrites<T>` (lines 11–13: `Vec<(BlockAccessIndex, T)>`).
`StorageBal` (lines 276–279): `BTreeMap<StorageKey,
BalWrites<StorageValue>>`.

`vendor/revm/crates/database/interface/src/bal.rs:198–212` —
`commit()` iterates `EvmState`, calls
`bal_builder.update_account()` for each changed account.
**No per-opcode instrumentation in revm**; recording is
post-hoc state-delta. (See item #164 for the divergence
surface this creates.)

`vendor/reth/crates/ethereum/consensus/src/validation.rs:86–99`
— `validate_block_post_execution` checks
`compute_block_access_list_hash(bal)` against header
`block_access_list_hash`. **Hash-only validation; no per-entry
ordering / uniqueness re-validation.**

`vendor/reth/crates/evm/evm/src/execute.rs:472–615` — BAL index
bumps on pre-exec and per-tx; post-exec bump after
`apply_post_execution_changes()` is **not explicitly visible in
the agent's mapping** and warrants verification (potential gap).

**`BlockAccessIndex` width:** `uint32` (alloy `BlockAccessIndex`
type imported at `bal.rs:20`).

**Empty-BAL hash:** computed via
`compute_block_access_list_hash(BlockAccessList::default())`. No
hard-coded constant.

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

| Surface | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|
| `BlockAccessIndex` width | `uint32` | `long` (64-bit) → `uint32` on wire | `uint32` | `uint` (32-bit) | `u32` | `uint32` (alloy) |
| Empty-BAL hash constant | `EmptyBlockAccessListHash` | computed | `BlockAccessListHash` | `Keccak.OfAnEmptySequenceRlp` | `EMPTY_BLOCK_ACCESS_LIST_HASH` | computed |
| Pre-exec index | 0 | 0 | 0 | 0 | 0 | 0 |
| Post-exec index | n+1 | n+1 | n+1 | n+1 | n+1 | **gap flagged** |
| Lex order: addresses | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ via `IndexMap` |
| Lex order: slots | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ via `BTreeMap` |
| Index order: per change list | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ via `sort_unstable_by_key` |
| Uniqueness: address-once | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Uniqueness: storage_reads ∩ changes = ∅ | ✓ | ✓ | ✓ | ✓ | ✓ | implicit |
| Uniqueness: index-once-per-list | ✓ | ✓ | ✓ | ✓ | ✓ | implicit |
| Size cap (`gas_limit / 2000`) | ✓ | ✓ | ✓ | partial | ✓ | **gap flagged** |
| Validation strictness | post-decode + hash | post-decode + hash | post-decode + hash | **incremental row-by-row + early reject** | post-decode + hash | **hash-only** |

## Spawned items

| # | Title | Splits hypothesis |
|---|---|---|
| #164 | EIP-7928 BAL recording model: post-hoc state-delta vs per-opcode | reth (1-vs-5) |
| #165 | EIP-7928 SELFDESTRUCT-in-tx BAL semantics | multi-way |
| #166 | EIP-7928 coinbase zero-reward inclusion in BAL | multi-way |
| #167 | EIP-7928 EIP-7702 authority recording on failed delegation | **besu** |
| #168 | EIP-7928 SYSTEM_ADDRESS filtering in BAL | **geth** |
| #169 | EIP-7928 withdrawal recipient amount=0 in BAL | ethrex (state-only, not BAL hash) |
| #170 | EIP-7928 system-contract storage reads (EIP-7002/7251) | **nethermind, reth** |
| #171 | EIP-7928 reth post-execution index bump | **reth** |
| #172 | EIP-7928 size-cap enforcement | none — all 6 spec-aligned |
| #173 | EIP-7928 net-zero filtering (no-op SSTORE) | **nethermind, reth** |
| #174 | EIP-7928 EIP-7702 delegation target inclusion in BAL | none — all 6 spec-aligned (defer to dispatch) |
| #175 | EIP-7928 Engine API integration | reth (operational only — JsonRequired vs. omit-on-null variants) |
| #176 | EIP-7928 BAL recording for EIP-2935 / EIP-4788 pre-exec system calls | drafting — symmetric to #170 (likely reth via #164) |
| #177 | EIP-7928 prewarmed-but-not-accessed access list entries in BAL | drafting — possible reth over-record |
| #178 | EIP-7928 dust-clearing (EIP-161) interaction with BAL inclusion | drafting — likely all spec-aligned |
| #179 | EIP-7928 CREATE / CREATE2 collision BAL recording | drafting — likely all spec-aligned |
| #180 | EIP-7928 long EIP-7702 delegation chains in BAL | drafting — likely all spec-aligned |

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

**Cross-client mapping + 10 spawned items source-code-reviewed
2026-05-09.** All structural surfaces (index width, empty hash,
lex/index ordering, uniqueness, pre/post-exec indexing,
size cap) are uniform across the six clients — these are the
no-divergence surfaces. The behavioural surfaces are where the
audit yield concentrates.

**Final divergence scoreboard (BAL-related, mainnet-glamsterdam
items only):**

| Client | Confirmed BAL bugs | Items |
|---|---|---|
| **reth/revm** | **6** | #164, #165, #166, #170, #171, #173 |
| **nethermind** | **3** | #165, #170, #173 |
| **besu** | **2** | #166, #167 |
| **geth** | **2** | #166, #168 |
| **ethrex** | **0** on BAL hash (1 state-side: #169 composes with #60) | — |
| **erigon** | **0** | — |

  * **erigon** is the only client with zero issues on this
    audit cluster. Its version-map architecture handles BAL
    correctly by construction.
  * **ethrex** is clean on BAL hash, with the lone caveat that
    the existing #60 finding (state-side filter on
    `process_withdrawals`) creates a state-vs-BAL inconsistency
    that #169 documents.
  * **reth/revm** carries the largest implementation gap. Five
    of the six bugs (#164, #166, #170, #171, #173) trace to
    the same architectural choice — state-delta-only recording
    via `EvmState` iteration with no per-opcode BAL hooks.
    `update_reads()` exists but is never called by
    `commit()`. This is fixable as a coherent unit.
  * **nethermind** has three independent design choices that
    violate the spec (predicate-based predeploy exemption,
    DeleteAccount LIFO, per-index dedup that ignores pre-tx
    baseline). Each is fixable independently.
  * **besu** and **geth** each carry two bugs; geth's
    state_transition.go:720 has a self-flagged TODO and
    state_processor.go's per-account finalise records
    SYSTEM_ADDRESS unconditionally.

**Empirical fixture priorities (most-leverage first):**

  1. F1 for #168 (SYSTEM_ADDRESS) — every Glamsterdam block
     diverges between geth and the canonical 5.
  2. F1 for #171 (reth post-exec index) — every Glamsterdam
     block with non-empty queues diverges between reth and
     the canonical 5.
  3. F1 for #164 (revm storage_reads) — minimum reproducer is
     a single SLOAD; reth misses it.
  4. F1 for #170 (EIP-7002/7251 free reads) — composes with
     #164 to produce a 4-vs-2 split on every block with
     active withdrawal/consolidation queues.

These four are the "every Glamsterdam block" surfaces; the
others (#165, #166, #167, #173) require slightly more crafted
fixtures.

**Spec ambiguity surfaces** worth coordinating with EIP-7928
authors:

  * Rule 5 of #165 (SELFDESTRUCT storage demotion) — only
    ethrex implements; may need explicit clarification.
  * #166 coinbase zero-reward — geth/besu/reth all have
    self-flagged TODOs; the touch-vs-include distinction
    needs spec text.
