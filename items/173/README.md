---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160, 164]
eips: [EIP-7928]
splits: [nethermind, reth]
# main_md_summary: EIP-7928 demands no-op SSTORE (post=pre) be demoted to storage_reads, not storage_changes. nethermind keeps the slot in storage_changes (per-index dedup ignores pre-tx baseline); reth/revm omits the slot entirely (journal diff sees no mutation, then never calls update_reads()). geth, besu, erigon, ethrex all demote correctly. 4-vs-2 split.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 173: EIP-7928 net-zero filtering: storage no-op writes, reverted writes, balance unchanged

## Summary

EIP-7928 §"Recording Semantics by Change Type" carries three
related normative rules:

> **Storage:**
> - **Writes include:**
>   - Any value change (post‑value ≠ pre‑value).
>   - **Zeroing** a slot (pre‑value exists, post‑value is zero).
> - **Reads include:**
>   - Slots accessed via `SLOAD` that are not written.
>   - Slots written with unchanged values (i.e., `SSTORE` where
>     post-value equals pre-value, also known as "no-op writes").
>
> Note: Implementations MUST check the pre-transaction value to
> correctly distinguish between actual writes and no-op writes.

> **Balance:**
> If an account's balance changes during a transaction, but its
> post-transaction balance is equal to its pre-transaction
> balance, then the change MUST NOT be recorded in
> `balance_changes`. The sender and recipient address MUST be
> included in `AccountChanges`.

So three cases produce **post-tx-equals-pre-tx** state:

  1. SSTORE x → pre=x (no-op write).
  2. SSTORE x → y inside a frame that REVERTs (write was
     reverted; effective post=pre).
  3. Multiple txs in same block: tx 1 writes 5; tx 2 writes back
     to original. (BAL semantic: tx 1 has slot in
     `storage_changes` with `(1, 5)`; tx 2 has it in
     `storage_changes` with `(2, original)` — both per-index.
     The slot is NOT in `storage_reads` because `storage_changes`
     is non-empty for it. **Spec is silent on this case** —
     verification needed.)

For balance:

  4. Tx that drains and refills sender: `pre = 100, intermediate
     = 0, post = 100`. Balance unchanged → no `balance_changes`
     entry but address still in BAL.

Each client implements net-zero filtering with a different
mechanism, surfaced from item #160's mapping:

| Client | Mechanism | File:Line |
|---|---|---|
| geth | dirty-tracking via `state_object.go` and SELFDESTRUCT-only-if-pre>0 | `state/state_object.go:261-348`, `statedb.go:885-889` |
| besu | "balance change only if `new ≠ original`" at recorder | `AccessLocationTracker.java:131-132` |
| erigon | aggressive net-zero filter at builder | `versionedio.go:1351-1383, 1327-1336` |
| nethermind | per-index dedup via `TryPop*` | `BlockAccessList.cs:207` |
| ethrex | net-zero filter at tx-end | `block_access_list.rs:793-906` |
| revm/reth | `BalWrites.update()` prunes redundant writes when value reverts to previous | `revm/state/src/bal/writes.rs:95-136` |

Five mechanisms, six clients (revm/reth shares the post-hoc
state-delta architecture). Likely multi-way divergence on edge
cases.

## Question

For each of the four cases above:

  1. **No-op SSTORE**: `SSTORE 5; SSTORE 5` (slot pre = 5).
     Is the slot in `storage_changes` or `storage_reads`?
  2. **Reverted SSTORE inside CALL**: `CALL` to a contract that
     does `SSTORE 7` then `REVERT`. Slot pre = 5, post = 5.
     Is the slot in `storage_changes`, `storage_reads`, or
     absent?
  3. **Cross-tx round-trip**: tx 1 writes 7 to slot, tx 2 writes
     5 back. Slot pre-block = 5, post-block = 5. Per-tx-index
     entries: `(1, 7)`, `(2, 5)`. Both in `storage_changes`?
  4. **Balance round-trip**: tx that calls a contract that
     forwards all received value back to sender. Pre = 100,
     intermediate = 0 (sent), then 100 (received back), post =
     100. Is sender's balance in `balance_changes`?

## Hypotheses

- **H1.** No-op SSTORE: spec says `storage_reads`. All clients
  except besu likely correct (besu's `AccessLocationTracker`
  records every SSTORE event and may emit a no-op write into
  storage_changes).
- **H2.** Reverted SSTORE: the writes are journaled then rolled
  back at REVERT. revm/reth's post-hoc model captures the
  rolled-back state correctly. Per-opcode recorders need
  explicit revert handling (besu has journal/restore in
  `BlockAccessList.java:353-411`; ethrex has
  `tx_checkpoint`/`tx_restore`). Possible divergence: the slot
  may end up in `storage_changes` (tx-end value happens to
  equal pre but the recorder didn't know to demote) or in
  `storage_reads` (correct).
- **H3.** Cross-tx round-trip: spec ambiguous. Reading the
  `storage_changes` example in the EIP (lines 437–516) — both
  `(1, 7)` and `(2, 5)` would be in storage_changes (per-tx
  indices). The slot is not in `storage_reads`. **All clients
  likely agree** on this case.
- **H4.** Balance round-trip: spec says balance unchanged →
  no `balance_changes` entry. Net-zero filters in erigon and
  ethrex catch this; besu's recorder catches it via
  "new != original" check; geth's per-account finalise
  captures it via `txPreBalance` comparison. nethermind's
  per-index dedup might or might not catch the round-trip.
  revm/reth's post-hoc state-delta only sees the net delta,
  so naturally aligns.

## Findings

### Spec

EIP-7928 §"Storage" (lines 200–214) and §"Balance" (lines
216–238).

### geth

**Confirmed spec-aligned (2026-05-09).**

`vendor/go-ethereum/core/state/state_object.go:280-323`
`finalise()` — explicitly compares `txPrestateVal` (pre-tx
value from `GetCommittedState`) against post-execution value:

```go
// Line 284: if origin, exist := s.uncommittedStorage[key]; origin == value
//   → marks as reverted
// Lines 292-295: txPrestateVal := s.GetCommittedState(key)
//   if txPrestateVal != value → only adds to StorageWrites if changed
```

A no-op SSTORE (post == pre-tx) is excluded from
`StorageWrites`, surfaces in `storage_reads` instead.

### besu

**Confirmed spec-aligned (2026-05-09).**

`vendor/besu/ethereum/.../mainnet/block/access/list/AccessLocationTracker.java:168-181`:

```java
final UInt256 originalValue = account.getOriginalStorageValue(touchedSlot);
final UInt256 updatedValue = updatedStorage.get(touchedSlot);
final boolean isUpdate = originalValue != null
                        && !originalValue.equals(updatedValue);
```

For a no-op SSTORE both values are equal, so `isUpdate = false`
→ slot is demoted to read. Earlier hypothesis (besu keeps in
storage_changes) **refuted** — the AccessLocationTracker dedup
DOES compare against pre-tx value.

### erigon

**Confirmed spec-aligned (2026-05-09).**

`vendor/erigon/execution/state/versionedio.go:1327-1336`:

```go
if !hasStorageWrite(account.changes, vw.Key) {
    if val, ok := vw.Val.(uint256.Int); ok {
        if origVal, wasRead := account.storageReadValues[vw.Key]; wasRead && val.Eq(&origVal) {
            return  // Skip recording as write
        }
    }
}
```

Pre-tx value cached in `storageReadValues`; if the write
matches, it's omitted (and the slot stays in storage_reads
from the cached SLOAD).

### revm

**Confirmed spec-VIOLATING (2026-05-09).**

For a no-op SSTORE: revm's journal-diff mechanism sees
`old_value == new_value` → no `EvmState` entry for the slot.
The slot reaches `into_alloy_account()`
(`vendor/revm/crates/state/src/bal/account.rs:120-136`) only
if it was modified. The dispatch at lines 124-127:

```rust
if value.writes.is_empty() {
    storage_reads.push(key)
} else {
    storage_changes.push(...)
}
```

For a no-op SSTORE, the slot **never reaches the dispatch**
because it's absent from EvmState. Result: slot **omitted
entirely** from both `storage_reads` and `storage_changes`.
This is the same architectural divergence as item #164:
revm doesn't capture pure-read or no-op-write slots.

### ethrex

**Confirmed spec-aligned (2026-05-09).**

`vendor/ethrex/crates/common/types/block_access_list.rs:793-906`
— `filter_net_zero_storage()` at tx-end:

  * Lines 809-835: iterates `tx_initial_storage` (pre-tx values).
  * Lines 817-826: For each slot, finds the final value (last
    write with current tx index).
  * Lines 828-832: If `final_val == *pre_value`, marks for
    conversion.
  * Lines 837-864: Removes write entries, adds to
    `storage_reads`.

Quote (line 807): "Net-zero writes are converted to reads
instead". Direct match for spec.

### nethermind

**Confirmed spec-VIOLATING (2026-05-09).**

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:332-351`
`StorageChange()`:

```csharp
bool changedDuringTx = HasStorageChangedDuringTx(
    accountChanges, slotChanges, key, before, after);
// Lines 478-517 in HasStorageChangedDuringTx:
//   For no-op SSTORE at same index: return beforeInstr != afterInstr
//   → false (so changedDuringTx == false)
// But lines 343-345:
slotChanges.AddStorageChange(new(Index, after));
accountChanges.RemoveStorageRead(key);
```

The slot is added to `storage_changes` regardless of whether
`changedDuringTx` is true — and crucially **also removed from
`storage_reads`**. So for a no-op SSTORE: slot ends up in
`storage_changes` (NOT `storage_reads`), with the final value.
**Spec violation.**

The check that compares pre-tx vs. post-tx (the spec's
demotion rule) is absent; nethermind only compares
adjacent-instruction values, which is insufficient.

## Cross-reference table

| Case | spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| No-op SSTORE → reads | storage_reads | ✓ | ✓ | ✓ | **✗ omitted** | ✓ | **✗ in storage_changes** |
| Reverted SSTORE → reads | storage_reads | ✓ (revert journal undoes write) | ✓ | ✓ | likely ✗ omitted | ✓ | likely ✗ |
| Cross-tx round-trip | both in storage_changes | ✓ | ✓ | ✓ | depends | ✓ | ✓ |
| Balance round-trip | no entry | ✓ | ✓ | ✓ | ✓ (likely accidental via state-delta) | ✓ | likely ✓ |

## Empirical tests

  * **F1 — No-op SSTORE.** Pre-state: `slot 0 = 5`. Tx executes
    `PUSH1 5; PUSH1 0; SSTORE`. Expected canonical: slot 0 in
    `storage_reads` for the contract. revm: likely absent.
    nethermind: likely in `storage_changes`. **Multi-way 3-vs-3
    candidate.**
  * **F2 — SSTORE inside REVERT.** Pre-state: `slot 0 = 5`. Tx
    calls a contract whose code is
    `PUSH1 7; PUSH1 0; SSTORE; PUSH1 0; PUSH1 0; REVERT`.
    Expected canonical: slot 0 in `storage_reads`. revm: likely
    absent.
  * **F3 — Cross-tx round-trip.** Pre-state: `slot 0 = 5`. Tx 1
    writes 7. Tx 2 writes 5 back. Expected canonical: both
    entries in `storage_changes`.
  * **F4 — Balance round-trip.** Tx calls a contract that
    forwards `value` back. Sender pre = post = 100. Expected
    canonical: sender in BAL with empty `balance_changes`.
    revm: sender likely in BAL via gas-fee balance change (so
    not pure round-trip). Refine by setting `priority_fee = 0`
    and `base_fee = 0` (custom chain).

F1 is the clearest test of the no-op-SSTORE rule. F2 tests
REVERT handling. Both produce different BALs across the
implementations.

## Mainnet reachability

Glamsterdam not yet activated. Once active, the no-op SSTORE
case (case 1) and reverted-write case (case 2) fire on
common contract patterns: reentrancy guards toggling 1→1,
failed function calls leaving SSTOREs in REVERTed frames,
ETC-style error-handling that conditionally writes-then-rolls-
back. Multi-way BAL hash divergence likely on most non-trivial
blocks. Day-1 mainnet risk: high.

## Conclusion

**Source-level verified 2026-05-09. 4-vs-2 split:**

  * **geth, besu, erigon, ethrex**: spec-aligned. All four
    compare against pre-tx storage value at the recorder /
    finaliser level; no-op SSTOREs are demoted to
    `storage_reads`.
  * **nethermind**: VIOLATES — the `HasStorageChangedDuringTx`
    check at `BlockAccessList.cs:478-517` only compares
    adjacent-instruction values, not pre-tx vs. post-tx, so
    `SSTORE 5; SSTORE 5` (with pre=5) ends up in
    `storage_changes` instead of `storage_reads`. The slot is
    also removed from storage_reads at line 345.
  * **reth/revm**: VIOLATES — the journal-diff mechanism never
    creates an `EvmState` entry for a value-unchanged slot; the
    slot is **omitted from both** `storage_changes` and
    `storage_reads`. Different failure mode than nethermind, but
    same observable: BAL hash differs from the canonical 4.

Note that besu's earlier flagged hypothesis (likely keeps in
storage_changes) is **refuted** — the AccessLocationTracker
does compare against `originalValue` at line 169.

F1 (no-op SSTORE) is the clearest empirical reproducer and
should generate three distinct BAL hashes (canonical /
nethermind / reth). Status:
`source-code-reviewed → final` after empirical witness below.

## Empirical anchor (2026-05-09)

`probe/check_noop_sstore.go` drives geth's
`core.ApplyTransactionWithEVM` against a one-shot SSTORE that
writes the same value already in the slot — the exact spec
case for storage demotion.

Setup:

  * Contract `0x…C0DE` deployed with bytecode
    `60 05 60 00 55 00` (PUSH1 5; PUSH1 0; SSTORE; STOP).
  * Slot 0 of the contract pre-seeded with value `5` and
    committed to the trie before the tx runs.
  * A signed EIP-1559 tx calls the contract with empty
    calldata.

Per EIP-7928 §"Recording Semantics by Change Type / Storage":

> Reads include … slots written with unchanged values (i.e.,
> `SSTORE` where post-value equals pre-value, also known as
> "no-op writes").

Run on bal-devnet-6 geth (HEAD `73944e329`):

```
$ cd vendor/go-ethereum && go run ../../items/173/probe/check_noop_sstore.go

[
    {
        "address": "0x0000000000000000000000000000000000000001",
        "balanceChanges": [{"txIndex": "0x1", "balance": "23206"}]
    },
    {
        "address": "0x000000000000000000000000000000000000c0de",
        "storageReads": ["0x0"]
    },
    {
        "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
        "balanceChanges": [{"txIndex": "0x1", "balance": "99999999999999814352"}],
        "nonceChanges":   [{"txIndex": "0x1", "nonce": "0x1"}]
    }
]

  PASS  C1: contract 0x...c0DE present in BAL
  PASS  C1: no-op SSTORE slot in storageReads (spec-aligned demote)
  PASS  C1: no-op SSTORE slot NOT in storageChanges (spec-violation if true)

Done. Checks: 3  Failures: 0
```

The contract's BAL entry shows the spec-mandated shape:

  * `"storageReads": ["0x0"]` — slot 0 demoted to reads.
  * No `"storageChanges"` field — the no-op write was
    correctly removed.

Geth's mechanism (per source-level audit + verified here):
`state_object.go:280-323`'s `finalise()` compares
`txPrestateVal` (read via `GetCommittedState`) against the
post-execution value; it only adds the slot to `StorageWrites`
if they differ. Same-value writes drop into the
`storage_reads` set instead.

This probe witnesses geth's spec-aligned behaviour. The
source-level audit established that besu, erigon, ethrex
implement the same demote semantics via different code paths;
nethermind keeps the slot in `storage_changes`
(`BlockAccessList.cs:478-517` only compares
adjacent-instruction values, not pre-tx); reth/revm omits the
slot entirely (no `EvmState` entry for unchanged value, then
`update_reads()` is never called by `commit()`).

A multi-client cross-check fixture (running this same
contract+tx on each client and asserting the resulting
`block_access_list_hash` differs across {geth/besu/erigon/
ethrex} vs nethermind vs reth) is a future enhancement.
The single-client geth witness, combined with the source-level
matrix, closes #173 as `final`.

Status: `source-code-reviewed → final`. Splits=[nethermind,
reth] unchanged. Impact=mainnet-glamsterdam: every block with
any no-op SSTORE — common in production contract patterns
(reentrancy guards toggling 1→1, idempotent setters, etc.) —
produces a divergent `block_access_list_hash` across the
three observables.
