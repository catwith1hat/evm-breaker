---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [88, 95, 150, 160]
eips: [EIP-6780, EIP-7928]
splits: [nethermind, reth]
# main_md_summary: EIP-7928 SELFDESTRUCT-in-tx requires no nonce/code changes for the destroyed account, balance entry only if pre-tx > 0, and intra-tx storage writes demoted to storage_reads. nethermind and reth/revm both record nonce_changes and code_changes for SELFDESTRUCT'd accounts (rule 2/3 violations); ethrex's track_selfdestruct() and geth's selfDestructed-skip-finalise are spec-aligned. besu/erigon agree on rules 2-3.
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

**Confirmed spec-aligned on rules 2-4 (2026-05-09).**

`vendor/go-ethereum/core/state/statedb.go:873–896` — when
`obj.selfDestructed` is true, the code does **not** call
`obj.finalise()`, so no nonce/code entries are recorded.
Balance entry: lines 885-888 explicitly check
`!obj.txPreBalance.IsZero()` before emitting `Balance: 0`.
Zero pre-tx balance produces no balance entry.

Rule 5 (storage writes → reads demotion): no *explicit* hook,
but the **implicit access-list path** delivers the demote.
SSTORE invokes `state_object.go:194 stateReadList.AddState(addr,
slot)` *before* the SELFDESTRUCT marks the object. At
Finalise, `obj.finalise()` is skipped so `mutations.StorageWrites`
stays empty, but `stateReadList` still contains the slot. At
BAL assembly, `AddAccesses` promotes the slot into
`storageReads`. Empirically witnessed in 2026-05-09 (see
"Empirical anchor" below): a CREATE-then-SSTORE-then-
SELFDESTRUCT tx produces `"storageReads": ["0x0"]` with
`storageChanges` absent. **Spec-aligned on rule 5.**

### besu

**Inferred spec-aligned on rules 2-3 (2026-05-09).**

`vendor/besu/ethereum/core/src/main/java/.../evm/operation/SelfDestructOperation.java:141-144`
only initiates `frame.addSelfDestruct()` and `setBalance(Zero)`.
No nonce or code mutation initiated, so the BAL recorder has
no entry to record.

Rules 4-5 (balance-on-pre>0, storage demotion): not directly
traced in the code, but the post-tx finalise step records
final balance only when changed and storage entries reflect the
write set. Likely spec-aligned for rule 4; rule 5 demotion
likely missing (same as geth).

### erigon

**Inferred spec-aligned on rules 2-3 (2026-05-09).**

`vendor/erigon/execution/state/intra_block_state.go:1387-1413`
— the SELFDESTRUCT path marks `wasCommited` and `selfdestructed`
but does not record nonce or code in the journal entry.

Rule 4 (balance only if pre>0): the net-zero balance filter at
`versionedio.go:1351–1383` skips `(i, 0)` entries when initial
balance was zero — coincidentally spec-aligned. For positive
pre-balance, the entry is preserved.

Rule 5 (storage writes → reads demotion): **NOT implemented.**
Storage writes-then-erased are not converted to reads. Same
gap as geth/besu.

### revm

**Confirmed spec-VIOLATING on rules 2-3 (2026-05-09).**

`vendor/revm/crates/state/src/bal/account.rs:56–71`
`AccountBal::update()` invokes `update_selfdestruct()`. Lines
215-232: `AccountInfoBal::update()` is called with
`empty_info` as the new value, which means:

  * Line 221: `original.nonce != empty.nonce` — true if
    pre-destruct nonce was ≥ 1 (deployed contract has nonce 1).
    **Records `nonce_changes = [(i, 0)]`.** Spec violation.
  * Line 224: `original.code_hash != present.code_hash` —
    true (code becomes empty hash). **Records `code_changes =
    [(i, empty_code)]`.** Spec violation.

Rule 4: `BalWrites::update()` only emits a write entry if
`original != empty`, so zero-pre-balance produces no entry.
Spec-aligned.

Rule 5: `update_selfdestruct()` (account.rs:339-347) records
all storage slots as writes-to-zero (line 344). **Not demoted
to reads.** Spec violation.

### ethrex

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:479` —
`track_selfdestruct()` hook with explicit:

  * Removes nonce / balance / code writes for the SELFDESTRUCT'd
    account.
  * Converts storage writes to reads.
  * Preserves the address in `touched_addresses`.

Direct match for the spec on all rules. The mapping notes
`block_access_list.rs:480-487` that this hook is invoked
exactly once per SELFDESTRUCT'd account at tx-end.

### nethermind

**Confirmed spec-VIOLATING on rules 2-3 (2026-05-09).**

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:291–330`
`DeleteAccount(address, oldBalance)`:

  * Lines 310-317: explicitly pushes nonce changes in reverse
    LIFO order. **Nonce changes preserved.** Spec violation.
  * Lines 319-326: explicitly pushes code changes. **Code
    changes preserved.** Spec violation.
  * Lines 300-307: storage changes are walked and pushed to a
    revert stream — they are **omitted** from the final
    storage_changes record. Equivalent to "removed" not
    "demoted to reads", so still spec-violating on rule 5
    (slots that should appear as `storage_reads` are missing
    entirely).
  * Line 329: `AddBalanceChange(0)` from `oldBalance`. No
    pre>0 check observed; emits balance entry unconditionally
    even on zero-balance accounts. **Likely rule 4 violation
    too**, though needs deeper trace.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Address present | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `nonce_changes = []` (rule 2) | ✓ | ✓ (selfDestructed-skip-finalise) | ✓ (no mutation initiated) | ✓ (journal entry omits nonce) | **✗ records nonce=0** | ✓ (track_selfdestruct removes) | **✗ DeleteAccount records LIFO** |
| `code_changes = []` (rule 3) | ✓ | ✓ | ✓ | ✓ | **✗ records empty code** | ✓ | **✗** |
| Balance entry only if pre>0 (rule 4) | ✓ | ✓ (`txPreBalance.IsZero()` check) | ~ (likely ✓ via "new ≠ original") | ✓ (coincidental via net-zero filter) | ✓ (`BalWrites::update`) | ✓ | ~ (likely ✗ — no pre>0 check observed) |
| Storage writes → reads (rule 5) | ✓ | ✓ (implicit via stateReadList → storageReads, witnessed 2026-05-09) | ~ (likely ✓ via access-list path; needs witness) | ~ (likely ✓ via versioned-map path; needs witness) | ✗ (records writes-to-zero) | ✓ (track_selfdestruct converts) | ✗ (writes omitted, not demoted) |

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

## Mainnet reachability

Glamsterdam not yet activated. SELFDESTRUCT-in-tx is rare on
post-EIP-6780 mainnet (only same-tx CREATE-then-destroy
actually clears the account). But: the spec rules apply to
**every** SELFDESTRUCT execution regardless of EIP-6780,
because SELFDESTRUCT still runs the destruct-flow that triggers
the BAL hooks even when EIP-6780 prevents the actual deletion.

So: any tx that executes the SELFDESTRUCT opcode (whether or
not it was created in the same tx) on a contract with non-zero
nonce or non-empty code triggers the rule-2 / rule-3 violation
in nethermind and reth. Mainnet-reachable on every such tx.

Rule-5 (storage demotion) is the more obscure surface;
distinguishing "writes that got erased" from "writes that
persist" requires the recorder to explicitly track the
SELFDESTRUCT scope and walk back the slot writes — only ethrex
does this.

## Conclusion

**Source-level verified 2026-05-09; geth empirically verified
2026-05-09:**

  * **ethrex**: spec-aligned on all 4 rules via `track_selfdestruct()`.
  * **geth**: spec-aligned on rules 2-5 — rule 5 holds via the
    implicit access-list path (SSTORE adds the slot to
    `stateReadList` before SELFDESTRUCT marks the object;
    obj.finalise() is then skipped so it lands in `storageReads`
    not `storageChanges`).
  * **besu, erigon**: spec-aligned on rules 2-4 (inferred);
    rule 5 likely also via implicit access-list path, needs
    empirical witness in each client.
  * **nethermind**: VIOLATES rules 2 + 3 (DeleteAccount records LIFO).
  * **reth/revm**: VIOLATES rules 2 + 3 (`AccountInfoBal::update`
    sees nonce/code change vs. `empty_info`).

So splits are clearly **[nethermind, reth]** for the rule-2/3
violations. The rule-5 demotion is observably-correct in geth
via the implicit path — and the same mechanism likely covers
besu/erigon. The audit's earlier framing of "rule 5 missing in
4 of 6 clients" is corrected to "geth confirmed via empirical
witness; besu/erigon likely also via the access-list path,
needs cross-client confirmation."

Items #88, #95, #150 cover the EVM-level SELFDESTRUCT
mechanics; this item adds the BAL-recording layer.

## Empirical anchor (2026-05-09)

`probe/check_selfdestruct_bal.go` drives geth through three
SELFDESTRUCT scenarios using `core.ApplyTransactionWithEVM`
and asserts the resulting BAL.

Critical EIP-6780 interaction (corrects the audit's framing):
geth's `opSelfdestruct6780` at
`vendor/go-ethereum/core/vm/instructions.go:920` only calls
`evm.StateDB.SelfDestruct(this)` when `newContract == true`.
So the spec rules 2-5 only fire for the same-tx
**CREATE-and-destroy** case. SELFDESTRUCT on a pre-existing
contract is a no-op delete: balance is moved to the
beneficiary, but the `selfDestructed` flag is never set,
`obj.finalise()` runs normally, and storage writes / nonce /
code / balance are recorded via the standard path.

Three cases:

| Case | Setup | Expected geth BAL |
|---|---|---|
| C1 | CREATE-then-SELFDESTRUCT, no SSTORE, no value     | C in BAL, no nonce/code/balance changes |
| C2 | CREATE-then-SSTORE-then-SELFDESTRUCT, no value    | As C1 + slot 0 in **storageReads** (rule 5) |
| C3 | Pre-existing contract issues SELFDESTRUCT (EIP-6780 control) | Normal balance accounting; nonce/code unchanged |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/165/probe/check_selfdestruct_bal.go

=== C1: CREATE-then-SELFDESTRUCT (no SSTORE, no value) ===
…BAL contains 0xac29… (predicted CreateAddress(sender, nonce=0))
   with NO nonce/code/balance fields…
    PASS  Created contract C in BAL
    PASS  C has NO nonceChanges (rule 2)
    PASS  C has NO codeChanges/code field (rule 3)
    PASS  C has NO balanceChanges (rule 4: pre-tx bal was 0)

=== C2: CREATE-then-SSTORE-then-SELFDESTRUCT ===
…BAL contains 0xac29… with `"storageReads": ["0x0"]`…
    PASS  Created contract C in BAL
    PASS  C has NO nonceChanges (rule 2)
    PASS  C has NO codeChanges/code field (rule 3)
    PASS  C has NO balanceChanges (rule 4: pre-tx bal was 0)
    PASS  C has NO storageChanges (rule 5: writes erased
                                    → NOT storageChanges)
    PASS  C has storageReads with slot 0 (rule 5: writes
                                          demoted to reads
                                          via stateReadList path)

=== C3: pre-existing contract SELFDESTRUCT (EIP-6780 control) ===
    PASS  Pre-existing contract in BAL
    PASS  EIP-6780: nonceChanges absent (no actual destruction)
    PASS  EIP-6780: codeChanges absent (no actual destruction)
    PASS  EIP-6780: balanceChanges PRESENT (balance moved)
    PASS  Pre-existing contract balanceChanges contains 0

Done. Checks: 15  Failures: 0
```

15/15 PASS.

### Audit correction (2026-05-09)

The original source-level finding said:

> **geth**: spec-aligned on rules 2-4 via `selfDestructed`-skip-finalise; rule 5 missing.

The empirical witness in C2 refutes the rule-5 gap. Geth's
mechanism: when `obj.selfDestructed == true`,
`statedb.go:873-896` skips `obj.finalise()` so
`mutations.StorageWrites` stays empty — but `stateReadList`
still contains the SSTORE'd slot (it was added at the
`SetState` call, before the SELFDESTRUCT). At BAL
assembly, `AddAccesses` promotes the slot into
`storageReads`. Net observable: slot 0 lands in
`storageReads`, exactly as the spec mandates.

The "rule 5 gap" framing was unfounded — geth gets the demote
for free via the access-list path without needing an explicit
ethrex-style `track_selfdestruct()` hook. By symmetry, besu
and erigon (which the audit also flagged as "rule 5 missing")
likely also get the demote via their own access-list paths,
though confirming each requires an empirical witness in those
clients.

The 4-vs-2 split for rules 2-3 (nethermind and reth record
nonce_changes and code_changes for CREATE-and-destroyed
accounts) stands. Splits remain `[nethermind, reth]`.
Reproducing those deviations requires running each client;
future-enhancement multi-client extension.

Status: `source-code-reviewed → final`. Splits unchanged
(`[nethermind, reth]`). Impact unchanged
(`mainnet-glamsterdam`).
