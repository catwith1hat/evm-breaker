---
status: final
impact: none
last_update: 2026-05-10
builds_on: [160, 164]
eips: [EIP-2929, EIP-2930, EIP-7928]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 177: EIP-7928 prewarmed-but-not-accessed access list entries in BAL

## Summary

EIP-2929 introduced cold/warm access pricing; EIP-2930 (type-1)
and EIP-1559+ (type-2) txs let the sender prewarm specific
addresses and storage slots via the `accessList` field. The
warming happens at tx start, so a prewarmed entry is "warm" even
if execution never actually accesses it.

EIP-7928 §"Recording Semantics" records *execution accesses* —
slots the executing bytecode actually reads, not slots in the
EIP-2929 access list. So a prewarmed entry that's never touched
should NOT appear in the BAL.

The architectural question: do clients' EIP-2929 access list and
EIP-7928 BAL recorder share the same underlying data structure,
or are they separate? If shared, prewarmed entries leak into BAL.
If separate, prewarmed entries stay in the warm/cold tracker only.

## Question

For a type-1 or type-2 tx with `accessList = [(A, [k1])]` whose
execution never reads/writes A or k1:

  1. Does each client's BAL include A?
  2. Does each client's BAL include k1 in `storage_reads`?
  3. If yes for either, is the divergence visible in the BAL hash?
  4. Inverse case: a non-prewarmed address B that execution
     accesses — does it land in BAL the same way as if it were
     prewarmed?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, nethermind: prewarmed-but-
  untouched entries are NOT in BAL. Per-opcode hooks fire only on
  actual access. Spec-aligned.
- **H2.** revm/reth: prewarmed entries enter `EvmState` at tx
  start; the post-hoc recorder iterates `EvmState` and emits all
  entries. **Possible 5-vs-1 split: reth over-records.**
- **H3.** Alternatively, revm distinguishes "prewarmed via access
  list" from "actually accessed" via a separate flag, in which
  case the recorder is spec-aligned.

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

`vendor/go-ethereum/core/state/statedb.go:1474-1507` — `Prepare()`
initializes `s.accessList` (warm/cold flags) and separately
`s.stateReadList = bal.NewStateAccessList()` at line 1505.
Lines 1491-1495 iterate `msg.AccessList` and call `al.AddAddress()`
/ `al.AddSlot()` — these only modify `accessList`, never
`stateReadList`.

The recorder at line 601 — single call site
`s.stateReadList.AddAccount(addr)` — lives inside `getStateObject()`
and fires on actual account loads (BALANCE, EXTCODE*, etc.), not
on prewarming. Independent data structures by construction;
spec-aligned.

### besu

**Confirmed spec-aligned (2026-05-10).**

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionProcessor.java:240-305`
builds `eip2930WarmAddressList` and `eip2930StorageList` from the
tx `accessList`. Lines 2032-2037 (`MessageFrame.Builder`) call
`warmUpAddress()` / `warmUpStorage()` (gas-cost trackers only).

The BAL recorder is `AccessLocationTracker.java:38`, hooked from
opcode handlers — BALANCE (`AbstractOperation.java:102`),
EXTCODESIZE/HASH/COPY (lines 117, 133, 147), SLOAD/SSTORE
(`SStoreOperation.java:137`), CALL family
(`AbstractCallOperation.java:368`). The two structures
(`eip2930WarmAddresses` vs. `AccessLocationTracker`) are
independent; spec-aligned.

### erigon

**Confirmed spec-aligned (2026-05-10).**

`vendor/erigon/execution/state/intra_block_state.go:2220-2269` —
`Prepare()` populates `sdb.accessList` (warm/cold) at lines
2230-2247. Line 2266 initializes `sdb.addressAccess = make(map...)`
(BAL marker) as empty.

`intra_block_state.go:2308` — `MarkAddressAccess(addr)` is called
by opcode handlers and is the path that populates
`sdb.addressAccess`. `versionedio.go:1104-1185`
`AsBlockAccessList()` iterates `sdb.addressAccess` only —
prewarmed entries in `sdb.accessList` never enter the BAL map
unless an opcode marks them. Independent; spec-aligned.

### revm

**Confirmed spec-aligned (2026-05-10).**

The audit team initially suspected a 5-vs-1 over-record bug, but
the source is dispositive against H2:

`vendor/revm/crates/handler/src/pre_execution.rs:50-61` builds
the access list map and calls `journal.warm_access_list(map)`.
`vendor/revm/crates/context/src/journal.rs:174-176`
`warm_access_list()` calls
`self.inner.warm_addresses.set_access_list(access_list)` — updates
the `warm_addresses` field only.
`vendor/revm/crates/context/src/journal/warm_addresses.rs:92-94`
`set_access_list()` assigns to `self.access_list`; does NOT touch
`EvmState`.

The BAL recorder at
`vendor/revm/crates/database/interface/src/bal.rs:198-204`
`BalState::commit()` iterates `changes: &EvmState`. Accounts
only enter `EvmState` via `load_account_info_skip_cold_load()`
during opcode execution
(`vendor/revm/crates/interpreter/src/instructions/host.rs:26`).
Prewarmed-but-untouched entries remain in `warm_addresses` only
— `EvmState` never sees them.

The `warm_addresses` and `EvmState` structures are independent;
spec-aligned. Item #164's bug (storage_reads omitted) is
unrelated to this surface.

### ethrex

**Confirmed spec-aligned (2026-05-10).**

`vendor/ethrex/tooling/ef_tests/state/runner/levm_runner.rs:149-193`
parses the access list and passes it to the VM, which initializes
warm/cold state separately from the BAL recorder.

The BAL recorder at
`vendor/ethrex/crates/vm/levm/src/opcode_handlers/environment.rs:67,
301, 330, ~380` records on actual BALANCE, EXTCODESIZE, EXTCODECOPY,
EXTCODEHASH execution via `record_touched_address(target)`. The
recorder uses `touched_addresses: IndexSet<Address>` at
`vendor/ethrex/crates/common/types/block_access_list.rs:739-780`.
Independent structures; spec-aligned.

### nethermind

**Confirmed spec-aligned (2026-05-10).**

`vendor/nethermind/src/Nethermind/Nethermind.State/TracedAccessWorldState.cs:41-42`
`WarmUp(accessList)` delegates to `_innerWorldState.WarmUp()` —
the underlying warm/cold gas tracker.

The BAL recorder at `TracedAccessWorldState.cs:186-192`
`AddAccountRead(address)` records to `_generatingBlockAccessList`,
called from opcode handlers (BALANCE, EXTCODE* paths). The
warm/cold tracker and the BAL recorder use separate structures;
spec-aligned.

## Cross-reference table

| Surface | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Prewarmed addr untouched → in BAL? | NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO |
| Prewarmed slot untouched → in storage_reads? | NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO | ✓ NO |
| Non-prewarmed accessed addr → in BAL? | YES | ✓ (per #164 C3) | ✓ | ✓ | ✓ | ✓ | ✓ (per #164 C3) |
| Underlying structure | separate | separate | separate | separate | separate | separate | separate |

## Empirical tests

  * **F1 — Type-2 tx with unused access list entry.** Tx
    `accessList = [(A, [0x42])]`; A is an EOA with no
    interaction; bytecode is `PUSH1 0; PUSH1 0; RETURN`. Expected
    canonical: A NOT in BAL, slot `0x42` NOT in `storage_reads`.
  * **F2 — Type-2 tx with mixed access list.** `accessList =
    [(A, [k1, k2])]`; bytecode reads A.k1 (warm hit), never reads
    A.k2. Expected: A in BAL, k1 in `storage_reads`, k2 NOT in
    `storage_reads`.
  * **F3 — Type-1 tx (EIP-2930) variant of F1.** Same shape,
    different tx-type encoding.
  * **F4 — Negative control: non-prewarmed accessed addr.** B
    not in `accessList` but accessed via opcode. Expected: B in
    BAL — same as #164 C3.

## Conclusion

**Source-level verified 2026-05-10. No divergence found.**

All six clients implement the same architectural separation:

  1. **Prewarming (tx start)** populates a warm/cold tracker
     that is read-only gas accounting — no journal entry, no
     state mutation.
  2. **BAL recording (during execution)** fires only when
     opcode handlers (BALANCE, EXTCODE*, SLOAD, CALL) execute.

Prewarmed-but-untouched entries are marked warm (saving gas on
the cold-load cost if accessed) but never enter the BAL. Source
is dispositive — H2 (reth over-records) is rejected.

Even revm/reth — which #164 confirmed has architectural quirks
in the BAL recorder — uses two completely separate fields
(`warm_addresses` vs. `EvmState`), so the prewarming path
cannot leak into the BAL.

## Empirical anchor (2026-05-10)

`probe/check_prewarm_not_in_bal.go` drives geth via
`core.ApplyTransactionWithEVM` with a type-2 (DynamicFee) tx
whose `accessList = [(B, [0x42])]` and bytecode is `STOP`. The
prewarm path runs at tx start; the bytecode then does nothing,
so neither B nor slot 0x42 is touched during execution.

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/177/probe/check_prewarm_not_in_bal.go

Setup:
  sender         = 0x65D08a056c…
  target         = 0x…c0de (bytecode = STOP)
  prewarmed addr = 0x…beef
  prewarmed slot = 0x42

=== Tx with prewarmed access list, bytecode = STOP ===
[
    { "address": "0x…01" (coinbase) },
    { "address": "0x…c0de" (target, no change set) },
    { "address": "0x65d08a…" (sender, balance + nonce changes) }
]

    PASS  prewarmed addr (B) NOT in BAL
          (spec: warm-only entries don't enter BAL)
    PASS  prewarmed slot (0x42) NOT in any storageReads
          (spec: warm-only slots don't enter BAL)
    PASS  target (call recipient) IS in BAL
    PASS  sender IS in BAL with nonce + balance changes

Done. Checks: 4  Failures: 0
```

4/4 PASS — the BAL contains exactly:
  * `coinbase` (block reward),
  * `target` (call recipient — entered via the call dispatch),
  * `sender` (nonce + balance from tx accounting).

The prewarmed `B` and slot `0x42` do NOT appear, confirming
geth's architectural separation between `s.accessList` (the
EIP-2929 warm/cold tracker) and `s.stateReadList` (the EIP-7928
BAL recorder). Per #177 §Findings, all six clients implement
the same separation; the empirical witness on geth is the
canonical anchor.

Status: `source-code-reviewed → final`. Impact: `none`
unchanged. Item closed unless a regression is introduced.
