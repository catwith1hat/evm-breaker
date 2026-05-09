---
status: drafting
impact: unknown
last_update: 2026-05-09
builds_on: [88, 95, 150, 160]
eips: [EIP-6780, EIP-7928]
splits: []
# main_md_summary: EIP-7928 SELFDESTRUCT-in-tx semantics: 5 clients implement different mechanics for the spec's edge cases (storage_writes → storage_reads, balance to 0 only if pre>0, no nonce/code change). Multi-way divergence likely.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 165: EIP-7928 SELFDESTRUCT-in-tx BAL semantics

## Summary

EIP-7928 §"Edge Cases" carries a precise normative paragraph for
SELFDESTRUCT inside a transaction:

> **SELFDESTRUCT (in-transaction):** Accounts destroyed within a
> transaction MUST be included in `AccountChanges` without nonce or
> code changes. However, if the account had a positive balance
> pre-transaction, the balance change to zero MUST be recorded.
> Storage keys within the self-destructed contracts that were
> modified or read MUST be included as a `storage_reads` entry.

So for a SELFDESTRUCT'd contract `C` in tx `i`:

  1. Record `C` in `AccountChanges`.
  2. Record `nonce_changes = []` for `C`. Even though SELFDESTRUCT
     follows EIP-6780 (which only deletes if same-tx CREATE), the
     spec wants no nonce change recorded.
  3. Record `code_changes = []`. Same logic.
  4. Record `balance_changes = [(i, 0)]` if and only if `C`'s
     pre-tx balance was non-zero.
  5. **Storage writes that occurred during the tx are demoted to
     `storage_reads`** (the writes are reverted by the
     self-destruct — they "appeared then vanished", and the
     spec's audit model says we still expose the access).

The five non-revm clients implement this with five different
mechanisms. Source-reading suggests at least three different
behavioural shapes:

  * **ethrex**: explicit `track_selfdestruct()` hook
    (`hooks/default_hook.rs:479`) that walks the recorder and
    *removes* nonce/balance/code writes, *converts* storage
    writes to reads. Direct match for the spec.
  * **nethermind**: `DeleteAccount` hook
    (`BlockAccessList.cs:291–330`) walks the change stream LIFO,
    records all prior nonce/code/storage changes (which then need
    post-hoc filtering — unclear from the mapping whether the
    final output strips them).
  * **erigon**: SELFDESTRUCT funnels through
    `state/intra_block_state.go` `MarkAddressAccess(beneficiary)`
    plus a `SetBalance(self, 0)` write — but the version-map
    based recorder doesn't have an explicit "demote writes to
    reads" pass. The net-zero balance filter
    (`versionedio.go:1351–1383`) may incidentally suppress the
    `(i, 0)` entry on accounts that already had zero balance.
  * **geth**: `state/state_object.go` SELFDESTRUCT handler;
    `statedb.go:885–889` records the zero-balance entry **only
    if `txPreBalance > 0`** — i.e., correctly aligned with the
    spec on the balance branch. Storage writes vs reads handling
    not characterised in the mapping.
  * **besu**: no explicit SELFDESTRUCT BAL hook
    (`AccessLocationTracker.java`); relies on generic balance
    change detection. **Likely missing the storage-writes →
    storage-reads conversion.**
  * **revm/reth**: `update_selfdestruct()`
    (`vendor/revm/crates/state/src/bal/account.rs:56–71`) —
    handler exists; mapping did not surface the precise behaviour
    on storage writes.

This is a multi-way divergence-suspect surface. Empirical fixtures
needed.

## Question

For a transaction that SELFDESTRUCTs a contract `C`:

  1. Is `C` present in `AccountChanges`?
  2. Are `nonce_changes` and `code_changes` empty for `C`?
  3. Is `balance_changes = [(i, 0)]` present iff pre-tx balance
     was positive?
  4. Are intra-tx storage writes to `C` (which the
     SELFDESTRUCT erases) emitted in `storage_reads` rather than
     `storage_changes`?
  5. Are intra-tx storage reads from `C` emitted in
     `storage_reads`?

## Hypotheses

- **H1.** ethrex matches the spec exactly via
  `track_selfdestruct()`. Verifiable from source.
- **H2.** geth matches the spec on the balance branch (zero only
  if pre>0). Storage writes-to-reads conversion is not visible
  in the mapping; needs verification.
- **H3.** besu does **not** convert storage writes to reads on
  SELFDESTRUCT — the recorder has no SELFDESTRUCT-specific
  hook. Storage entries from the (now-discarded) writes leak
  into `storage_changes`.
- **H4.** nethermind's `DeleteAccount` LIFO walk records prior
  changes; without a downstream filter that strips them, the BAL
  emitted has nonce/code change entries the spec forbids.
- **H5.** erigon's net-zero balance filter coincidentally hides
  the spec-mandated `(i, 0)` balance change on a SELFDESTRUCT
  whose target had **zero** pre-tx balance and gained then
  destructed — but the spec only requires the zero-balance entry
  if pre-tx was positive, so the filter accidentally aligns.
- **H6.** revm/reth's `update_selfdestruct()` is the unknown.
  Source-read needed to determine whether it implements the
  storage-writes→reads conversion.
- **H7.** EIP-6780 (same-tx CREATE-then-SELFDESTRUCT actually
  deletes) interacts: an account created and destroyed in the
  same tx is **deleted** from state. The spec says nonce/code
  changes MUST NOT be recorded in any SELFDESTRUCT case; this
  matches the EIP-6780 outcome on the create-then-destroy path.

## Findings

### geth

`vendor/go-ethereum/core/state/statedb.go:885–889`:

```go
// (excerpted from agent's mapping report)
// SELFDESTRUCT zero-balance entry recorded only if txPreBalance > 0.
```

Spec-aligned on balance. Storage-writes-to-reads conversion not
visible in the mapping. **Verification gap.**

### besu

`vendor/besu/ethereum/core/src/main/java/.../AccessLocationTracker.java`
has no SELFDESTRUCT hook. Generic balance-change detection
(line 131–132) records final balance only when `new ≠ original`.

For an account that received transfers earlier in the tx and
then was SELFDESTRUCT'd, the balance flow is:
`pre-tx → received → 0` → final ≠ pre, so a balance change is
recorded — but to value `0`, which is correct. **Spec-aligned on
balance** for the positive-pre-tx case.

For nonce/code: the SELFDESTRUCT'd account has its nonce zeroed
by `state.commit()`. If the recorder picks up that change, it
will emit a `nonce_changes` entry. **Probably non-spec.**

For storage: the SELFDESTRUCT'd account's storage is wiped. The
recorder's per-slot dedup rule (`BlockAccessList.java:331`)
removes a slot from `slotReads` if a write fires later — but the
opposite (write that gets erased) is not handled. **Probably
non-spec.**

### erigon

SELFDESTRUCT funnels through state-version writes; the
`AsBlockAccessList()` builder
(`vendor/erigon/execution/state/versionedio.go:1104–1185`) sees
the resulting `(balance=0, nonce=0, code=empty)` write set.

Net-zero balance filter
(`vendor/erigon/execution/state/versionedio.go:1351–1383`) skips
`(i, 0)` entries when initial balance was zero — coincidentally
spec-aligned. For positive pre-balance, the entry is preserved.

Storage writes followed by SELFDESTRUCT: the version map has
both the write and the post-destruct zero. The
`removeStorageRead()` call
(`vendor/erigon/execution/state/versionedio.go:1421–1424`)
guarantees no slot is in both lists, but does not convert
write-then-erased into reads. **Probably non-spec.**

### revm

`vendor/revm/crates/state/src/bal/account.rs:56–71`
`AccountBal::update()` calls `update_selfdestruct()` for
selfdestructed accounts. The agent's mapping did not surface
the body of `update_selfdestruct()`. Source-read needed.

### ethrex

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:479` —
`track_selfdestruct()` hook with explicit:

  * Removes nonce / balance / code writes for the SELFDESTRUCT'd
    account.
  * Converts storage writes to reads.
  * Preserves the address in `touched_addresses`.

Direct match for the spec. The mapping also notes (block_access
_list.rs:480-487) that this hook is invoked exactly once per
SELFDESTRUCT'd account at tx-end.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:291–330`:

```
DeleteAccount(address, oldBalance):
    walks change stream LIFO, records all prior storage,
    nonce, code changes, then AddBalanceChange to 0.
```

This **records** prior changes rather than removing them. If the
final output isn't filtered, the spec's "no nonce or code
changes" requirement is violated. Verification needed to see
whether `BuildSortedAccountChanges()` strips them.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Address present | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ? |
| `nonce_changes = []` | ✓ | ? | likely no | likely no | ? | ✓ | ? |
| `code_changes = []` | ✓ | ? | likely no | likely no | ? | ✓ | ? |
| Balance entry only if pre>0 | ✓ | ✓ | likely ✓ | ✓ (coincidental) | ? | ✓ | ? |
| Storage writes → reads | ✓ | ? | likely no | likely no | ? | ✓ | ? |

`?` = mapping incomplete; needs source-reading or empirical test.

## Empirical tests

  * **F1 — Plain SELFDESTRUCT, positive balance.** Pre-state: A
    funded; C funded with 1 ETH, no code. Tx: C
    self-destructs to A. Expected canonical BAL for C: balance
    changes `[(1, 0)]`, no nonce/code/storage entries.
  * **F2 — SELFDESTRUCT after intra-tx storage write.** Pre-state:
    C with code `PUSH1 1; PUSH1 0; SSTORE; PUSH20 A; SELFDESTRUCT`.
    Expected: C present, **slot 0 in storage_reads** (write
    demoted), no balance change if pre-tx was 0, no nonce/code
    changes.
  * **F3 — Same-tx CREATE-then-SELFDESTRUCT (EIP-6780).** Tx
    deploys C with constructor that immediately self-destructs.
    Per EIP-6780 the account **is** deleted. Per EIP-7928 the
    account is in `AccountChanges` with no nonce/code changes
    and (since pre-tx balance = 0) no balance change. Storage
    writes inside the constructor demote to `storage_reads`.
  * **F4 — SELFDESTRUCT to self (`beneficiary == self`).** Per
    EIP-6780 + previous audit (item #88) this is an
    arithmetic-corner case. BAL semantics: still record C with
    balance change `(i, 0)` if pre-tx > 0.
  * **F5 — Multiple SELFDESTRUCTs of same account in same block.**
    Pre-state: C with positive balance. Tx 1 sends value to C
    (touches but no destruct). Tx 2 self-destructs C. The BAL
    must merge entries from both txs.

The fixtures sit on bal-devnet-6 client checkouts; expected
output computed against ethrex (which the source-read suggests is
spec-aligned) and verified against geth.

## Conclusion

Multi-way divergence-suspect surface; the spec's "storage writes
demoted to storage_reads" rule is unusual and only ethrex's
implementation visibly handles it. Items #88, #95, #150 in this
audit already cover same-tx SELFDESTRUCT mechanics in the EVM —
this item adds the BAL-recording layer.

If F2 produces five distinct
`block_access_list_hash` values, the BAL design has a serious
implementation-readiness problem that would block Glamsterdam
activation.
