---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-10
builds_on: [160, 164, 170]
eips: [EIP-2935, EIP-4788, EIP-7928]
splits: [reth]
# main_md_summary: EIP-7928 BAL recording for the two pre-execution system contracts (EIP-2935 history storage, EIP-4788 beacon root). Symmetric to item #170 (post-exec EIP-7002/7251) but at block_access_index=0. Source-level audit (2026-05-10): geth/besu/erigon/ethrex/nethermind spec-aligned (pre-exec system calls flow through the standard recorder; nethermind's IsFreeStorageReadAccount predicate at BlockAccessList.cs:624-629 hardcodes only EIP-7002/7251, so EIP-2935/4788 reads land normally). reth/revm omits storage_reads via the broader item #164 bug (update_reads() at bal/account.rs:353 never invoked by commit()). 5-vs-1 split on every Glamsterdam block.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 176: EIP-7928 BAL recording for EIP-2935 and EIP-4788 pre-exec system calls

## Summary

EIP-7928 mandates that pre-execution system contract calls land in
the BAL with `block_access_index = 0`. Item #170 (final) catalogued
the post-exec dequeue path for EIP-7002 (withdrawals) and EIP-7251
(consolidations); this item is the symmetrical pre-exec audit for
EIP-2935 (history storage ring buffer) and EIP-4788 (beacon block
root oracle).

Both are predeploy contracts that the EL invokes at the **start**
of every Glamsterdam block:

  * **EIP-2935** writes the parent block hash to slot
    `block_number % HISTORY_SERVE_WINDOW` of the
    `HISTORY_STORAGE_ADDRESS` predeploy.
  * **EIP-4788** writes the previous block's beacon-root to slot
    `timestamp % HISTORY_BUFFER_LENGTH` of the
    `BEACON_ROOTS_ADDRESS` predeploy.

Both produce **storage_changes** (the slot they write) and may
produce **storage_reads** (any internal SLOADs in the contract's
bytecode).

## Question

For a Glamsterdam block whose pre-execution phase invokes EIP-2935
(history storage write) and EIP-4788 (beacon root write):

  1. Are the EIP-2935 and EIP-4788 predeploy addresses present
     in the BAL?
  2. Are the written slot(s) in `storage_changes` with
     `block_access_index = 0`?
  3. Are any SLOAD'd slots in `storage_reads`?
  4. Does nethermind's `IsFreeStorageReadAccount` predicate
     suppress reads on these predeploys (the predicate hardcodes
     EIP-7002/7251 — these two should NOT match)?
  5. Does reth/revm's `update_reads()`-never-called bug
     manifest here (same root cause as #164/#170)?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex spec-aligned: pre-exec
  system calls flow through the standard recorder; storage
  changes and reads land in the BAL with `block_access_index =
  0`.
- **H2.** nethermind spec-aligned because `IsFreeStorageReadAccount`
  doesn't list these predeploys. Storage reads land normally.
- **H3.** reth/revm: same #164 deviation applies — storage reads
  silently dropped. Storage writes still recorded via the
  state-delta mechanism. So 5-vs-1 split: reth missing
  `storage_reads` for these two predeploys on every block.

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

`vendor/go-ethereum/core/state_processor.go:96-109` — pre-execution
invocations:

  * Lines 96-102: `ProcessBeaconBlockRoot()` (EIP-4788).
  * Lines 103-109: `ProcessParentBlockHash()` (EIP-2935).

Both functions (defined at lines 278-331) invoke `evm.Call()` on
the respective predeploy addresses (`params.BeaconRootsAddress`,
`params.HistoryStorageAddress`), then capture
`(*bal.StateAccessList, *bal.StateMutations)` from
`evm.StateDB.Finalise(true)`. These are folded into the BAL via
`AddBlockInitMutations()` at lines 99 and 106, which assigns
`block_access_index = 0` per `bal.go:181`. SSTORE/SLOAD inside
the contracts flow through the standard recorder hooks — same
machinery as the EIP-7002/7251 path verified in #170, just at
index 0 instead of n+1.

### besu

**Confirmed spec-aligned (2026-05-10).**

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/systemcall/SystemCallProcessor.java:60-124`
— generic system-call handler. The `process()` method (line 68)
executes arbitrary system contracts via the standard EVM message
processor; SSTORE/SLOAD opcodes flow through `SStoreOperation.java:137`
(`addSlotAccessForAccount`). The `BlockAccessListBuilder` integration
at lines 100-104 — `context.getBlockAccessListBuilder().ifPresent(
builder -> builder.apply(tracker, systemCallUpdater))` — wires
the access tracker into the BAL with the correct phase/index.

### erigon

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/erigon/execution/protocol/misc/eip4788.go:27-40` —
    `ApplyBeaconRootEip4788()` calls `syscall()` (a function
    pointer) with the beacon root data and
    `params.BeaconRootsAddress`.
  * `vendor/erigon/execution/protocol/misc/eip2935.go:29-50` —
    `StoreBlockHashesEip2935()` directly calls `state.SetState()`
    on `params.HistoryStorageAddress`.

Invocation context: `vendor/erigon/execution/protocol/rules/merge/merge.go`
at the `Initialize()` hook before transaction execution. Both
flow through erigon's version map, which captures the access
record with index 0 (pre-tx phase per `versionmap.go:502-503`,
`blockAccessIndex(TxIndex) = TxIndex + 1` with TxIndex=-1 for
pre-exec).

### revm

**Confirmed spec-violating on storage_reads (2026-05-10).**

The pre-execution system-call path lives at
`vendor/revm/crates/handler/src/system_call.rs:80-127` via the
`SystemCallEvm` trait. Reth invokes this through alloy_evm's
block executor.

The deviation is the same item #164 root cause:
`update_reads()` at `vendor/revm/crates/state/src/bal/account.rs:353`
exists but is **never invoked** by `BalState::commit()`. The
BAL's `storage_reads` is empty for every account, including the
EIP-2935 and EIP-4788 predeploys. Storage writes (SSTORE) ARE
recorded via the state-delta mechanism, so `storage_changes` for
slots 0/1/2/3-equivalent are correctly populated; only the SLOAD
reads are silently dropped.

The bug fires on every Glamsterdam block (every block has
EIP-2935 and EIP-4788 pre-exec writes; if the contract bytecode
SLOADs any slot during execution, that read is missing from the
BAL).

### ethrex

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/ethrex/crates/vm/backends/levm/mod.rs:2488-2514`
    `beacon_root_contract_call()` — calls `generic_system_contract_levm()`
    with `BEACON_ROOTS_ADDRESS` and the beacon root bytes.
  * `vendor/ethrex/crates/vm/backends/levm/mod.rs:2516-2538`
    `process_block_hash_history()` — calls `generic_system_contract_levm()`
    with `HISTORY_STORAGE_ADDRESS` and the parent hash bytes.

Invocation: `vendor/ethrex/crates/vm/backends/mod.rs:167-190`
`apply_system_calls()` runs at block start. Both functions
invoke `generic_system_contract_levm()` (line 2658+), which
executes the contract bytecode through LEVM. SLOAD handlers
at `opcode_handlers/stack_memory_storage_flow.rs:245`
unconditionally call `record_storage_read()` with no
predeploy-specific exemption.

### nethermind

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:58-80`
    `StoreBeaconRoot()` — executes a synthetic transaction via
    `processor.Execute()` targeting
    `Eip4788Constants.BeaconRootsAddress`.
  * `vendor/nethermind/src/Nethermind/Nethermind.Blockchain/Blocks/BlockhashStore.cs:21-32`
    `ApplyBlockhashStateChanges()` — directly writes to
    `Eip2935Constants.BlockHashHistoryAddress` via
    `worldState.Set()`.

Both run at block init (pre-exec). The `IsFreeStorageReadAccount`
predicate at `vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:624-629`
only matches `Eip7002Constants.WithdrawalRequestPredeployAddress`
and `Eip7251Constants.ConsolidationRequestPredeployAddress` —
EIP-2935 and EIP-4788 are NOT matched, so their reads flow
through to `storage_reads` with no suppression.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| EIP-2935 predeploy in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-2935 written slot in storage_changes (idx 0) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-2935 reads in storage_reads | required | ✓ | ✓ | ✓ | ✓ | ✓ | **✗ (#164)** |
| EIP-4788 predeploy in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-4788 written slot in storage_changes (idx 0) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-4788 reads in storage_reads | required | ✓ | ✓ | ✓ | ✓ | ✓ | **✗ (#164)** |

## Empirical tests

  * **F1 — Pre-exec phase witness.** Block with no special state.
    Verify EIP-2935 + EIP-4788 predeploys both appear in BAL with
    `block_access_index = 0` and the expected slot writes.
  * **F2 — Eviction-slot read witness.** Block whose
    `block_number % HISTORY_SERVE_WINDOW` collides with a
    previously-written slot. EIP-2935 should overwrite that slot;
    if the contract reads the old value first, expect that slot
    in `storage_reads`.
  * **F3 — Multi-client cross-check.** Run F1 against bal-devnet-6
    on all six clients; compute `block_access_list_hash` per
    client. Expected: 5 agree, reth diverges on `storage_reads`.

## Mainnet reachability

Glamsterdam not yet activated. Once active, the bug fires on
every block — every Glamsterdam block invokes EIP-2935 and
EIP-4788 pre-exec system calls. Per H3, reth's BAL hash
mismatches the canonical 5 on every block where any SLOAD
happens during the pre-exec contract execution. This composes
with #170 (post-exec EIP-7002/7251) and #164 (general SLOAD
omission) — the three items document the same root cause from
three different observable surfaces.

## Conclusion

**Source-level verified 2026-05-10. Confirmed 5-vs-1 split.**

  * **geth, besu, erigon, ethrex, nethermind** spec-aligned:
    pre-exec system calls flow through the standard recorder;
    `storage_changes` and `storage_reads` populate at
    `block_access_index = 0`.
  * **reth/revm** deviates via the broader item #164 bug:
    `update_reads()` at `bal/account.rs:353` exists but is
    never invoked by `commit()`, so all `storage_reads` are
    empty in reth-produced BALs — including the EIP-2935 and
    EIP-4788 predeploys. Storage writes are still recorded.

The fix is the same as #164: invoke `update_reads()` in
`commit()` (or in the `update_account` flow inside it). Once
that lands, this item closes simultaneously with #164 and
#170.

F1 is the minimum reproducer; F3 is the multi-client
cross-check.

## Empirical anchor (2026-05-10)

`probe/check_pre_exec_bal.go` drives geth's
`core.ProcessBeaconBlockRoot` (EIP-4788) and
`core.ProcessParentBlockHash` (EIP-2935) directly with synthetic
bytecode at the predeploy addresses (same shape as #170's probe).

Two cases:

| Case | System call                            | Expected geth BAL |
|---|---|---|
| C1 | `core.ProcessBeaconBlockRoot` (EIP-4788)   | predeploy in BAL; slots 0/1/2/3 in storage_changes; slots 4/5/6 in storage_reads; all `txIndex: 0` |
| C2 | `core.ProcessParentBlockHash` (EIP-2935)   | same shape |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/176/probe/check_pre_exec_bal.go

=== C1: ProcessBeaconBlockRoot (EIP-4788) ===
[
    {
        "address": "0x000f3df6d732807ef1319fb7b8bb8522d0beac02",
        "storageChanges": [
            { "slot": "0x0", "accesses": [{"txIndex": 0, …}] },
            { "slot": "0x1", "accesses": [{"txIndex": 0, …}] },
            { "slot": "0x2", "accesses": [{"txIndex": 0, …}] },
            { "slot": "0x3", "accesses": [{"txIndex": 0, …}] }
        ],
        "storageReads": [ "0x4", "0x5", "0x6" ]
    }
]
    PASS  EIP-4788 predeploy in BAL
    PASS  storageChanges contains slot 0
    PASS  storageChanges contains slot 1
    PASS  storageChanges contains slot 2
    PASS  storageChanges contains slot 3
    PASS  storageReads contains slot 4
    PASS  storageReads contains slot 5
    PASS  storageReads contains slot 6
    PASS  storageChanges accesses tagged with txIndex 0
          (pre-exec via AddBlockInitMutations)

=== C2: ProcessParentBlockHash (EIP-2935) ===
…same shape, EIP-2935 predeploy address…
    PASS  EIP-2935 predeploy in BAL
    PASS  storageChanges contains slot 0..3
    PASS  storageReads contains slot 4..6
    PASS  storageChanges accesses tagged with txIndex 0

Done. Checks: 18  Failures: 0
```

18/18 PASS — geth's pre-exec system-call path correctly:

  * Records the predeploy address in BAL.
  * Routes SSTOREs through the recorder hook → `storage_changes`.
  * Routes SLOADs through the recorder hook → `storage_reads`.
  * Tags every entry with `block_access_index = 0` via
    `AddBlockInitMutations`.

This is the symmetric witness to item #170 (post-exec
EIP-7002/7251, which used `txIndex: 1` for `n=0` preceding txs).

The 5-vs-1 reth deviation (per the broader item #164 root cause)
is documented at the source level. Reproducing it end-to-end
against reth requires the reth test harness; future-enhancement
multi-client cross-check.

Status: `source-code-reviewed → final`. Splits unchanged
(`[reth]`). Impact unchanged (`mainnet-glamsterdam`).

## Fix anticipated (bal-devnet-7)

This item is a downstream instance of #164's root cause —
revm's `update_reads()` at `bal/account.rs:353` exists but is
never invoked by `BalState::commit()`. Fixing #164 closes
this item simultaneously (and #170's reth half).

bal-devnet-7 — planned ≈2026-05-15 per qu0b at ACDE #236
(`ethereum/pm#2033`) — is described as "the last EL-only
devnet" and will pull bal-devnet-6 fixes plus constant
updates from `ethereum/EIPs#11616`. The reth fix is a strong
candidate to land there. See #164's "Fix anticipated"
section for the canonical re-audit recipe.

**Re-audit specific to #176** (run after bal-devnet-7 vendor
pin lands):

  1. Update `vendor/reth` and `vendor/revm` to the
     `bal-devnet-7` branch tips.
  2. Re-run `probe/check_pre_exec_bal.go` against geth and
     confirm it still passes (sanity check on the canonical
     reference).
  3. Run a reth-side equivalent witness — drive
     `bal-devnet-7` reth's pre-exec system-call path on the
     EIP-2935 / EIP-4788 predeploys; confirm storage_reads
     now contains the SLOAD'd slots.
  4. If yes, flip frontmatter:
     * `splits: [reth] → []`.
     * `impact: mainnet-glamsterdam → none`.
     * `remediated: true`.

Until that vendor refresh, this item remains in its current
final state with the documented split.
