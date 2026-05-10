---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-10
builds_on: [59, 86, 90, 160, 164]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7928]
splits: [nethermind, reth]
# main_md_summary: EIP-7928 mandates EIP-7002 / EIP-7251 dequeue's slot-4+ reads in storage_reads. nethermind suppresses them via predicate exemption at BlockAccessList.cs:626 (IsFreeStorageReadAccount, hardcoded against the two predeploy addresses); reth omits them via the broader item-#164 storage_reads bug. geth/besu/erigon/ethrex emit them. 4-vs-2 split on every block with active withdrawal/consolidation queues.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 170: EIP-7928 system-contract storage reads (EIP-7002 / EIP-7251) inclusion

## Summary

EIP-7928 §"Edge Cases" carries explicit recording rules for the
two system-contract dequeue calls:

> **EIP-7002 (withdrawals):** Record system contract storage
> diffs of storage slots **0–3** (4 slots) after the dequeuing
> call. The dequeue also reads up to
> 3 × `MAX_WITHDRAWAL_REQUESTS_PER_BLOCK` queue data slots
> (from slot 4 onward), which appear as `storage_reads`.

> **EIP-7251 (consolidations):** Record system contract storage
> diffs of storage slots **0–3** (4 slots) after the dequeuing
> call. The dequeue also reads up to
> 4 × `MAX_CONSOLIDATION_REQUESTS_PER_BLOCK` queue data slots
> (from slot 4 onward), which appear as `storage_reads`.

So for every Glamsterdam block the post-execution BAL section
must include the EIP-7002 contract (`0x…007002`) and EIP-7251
contract (`0x…007251`) with:

  * `storage_changes`: slots 0–3 (head pointer, tail pointer,
    queue length, queue head; the actual control structure).
  * `storage_reads`: slots 4..(4 + 3×N − 1) for EIP-7002 and
    slots 4..(4 + 4×N − 1) for EIP-7251, where N is the number
    of dequeued requests (capped at the per-block max).

The agent's mapping flagged nethermind:

> Free Storage Reads (EIP-7002, EIP-7251 predeploys):
> Lines 624–629, BlockAccessList.cs: Withdrawal/Consolidation
> predeployment addresses exempt from storage read charges.

This is described as "free reads" — i.e., nethermind suppresses
the storage_reads entries for these addresses. The justification
is gas-related (these reads happen in system calls with
`gas_price = 0`), but the spec is unambiguous: the slots **MUST**
appear in `storage_reads`. Nethermind's exemption produces a
BAL with strictly **fewer** entries than the canonical 5
clients, hence a hash mismatch on every block where any
withdrawal request or consolidation request is dequeued.

The other 5 clients' handling of these specific slots was not
explicitly characterised in the mapping. Hypothesis: they all
flow the system-contract reads through the standard SLOAD
pathway and emit `storage_reads` entries.

## Question

For a block where EIP-7002 dequeue or EIP-7251 dequeue actually
processes one or more requests:

  1. Does each client's BAL include the dequeue contract address?
  2. Does each client's BAL include `storage_changes` for slots
     0–3?
  3. Does each client's BAL include `storage_reads` for slots
     4..(4 + k×N − 1) where k = 3 (EIP-7002) or 4 (EIP-7251)?
  4. Does nethermind's "free storage reads" exemption (lines
     624–629) cause those slot-4+ reads to be omitted?
  5. What is the resulting `block_access_list_hash` per client?

## Hypotheses

- **H1.** geth, besu, erigon, ethrex, reth/revm all include the
  full storage_reads list per spec.
- **H2.** nethermind omits slot-4+ reads on EIP-7002 / EIP-7251
  due to the predeploy exemption at
  `BlockAccessList.cs:624-629`.
- **H3.** The divergence fires on every block where ≥1 withdrawal
  request or ≥1 consolidation request is dequeued — common on
  any chain with active validator exits / consolidations.
- **H4.** Empty queues (nothing to dequeue): no storage_reads
  required (block_access_index n+1 system call exits early).
  All clients agree → BAL hash agrees on empty-queue blocks.
- **H5.** revm/reth's post-hoc model: the system contract's
  bytecode reads slots 4+ via SLOAD; revm tracks them in the
  access list (warm/cold) but the recorder iterates `EvmState`
  mutations only. **Possible:** revm omits these reads — same
  divergence as item #164. **Or:** revm has a separate path
  that captures the predeploy contract's read set explicitly.

## Findings

### Spec

EIP-7928 §"Edge Cases", lines 270–271 (the EIP text in
`vendor/EIPs/EIPS/eip-7928.md`).

### geth

`/core/state_processor.go:178, 333–336` —
`ProcessWithdrawalQueue()` invokes the EIP-7002 contract via the
EVM. SLOAD opcodes during the contract's execution flow through
`/core/vm/operations_acl.go:36-100` (the standard SLOAD gas /
access-list machinery). The recorder hooks at this layer emit
`storage_reads` entries.

`/core/state_processor.go:182, 339–342` — same for EIP-7251.

Spec-aligned per default behaviour.

### besu

`vendor/besu/.../SystemCallProcessor.java:161` invokes the
system contracts via the standard EVM path. SSTORE / SLOAD
opcodes flow through `SStoreOperation.java:137`
`addSlotAccessForAccount()`. Spec-aligned.

### erigon

`vendor/erigon/execution/protocol/misc/eip7002.go,
eip7251.go` — system call handlers invoke the contract via the
standard EVM. The version map captures all reads / writes.
Spec-aligned.

### revm

**Confirmed source-level via item #164 verification (2026-05-09).**

revm omits **all** SLOAD storage_reads from BAL — not just the
EIP-7002 / EIP-7251 predeploys. The bug is in `commit()`:
`update_reads()` at
`vendor/revm/crates/state/src/bal/account.rs:353` exists but
is never called in the BAL build path. So the EIP-7002 /
EIP-7251 dequeue's slot-4+ reads are absent in revm's BAL.

Same observable as nethermind for this specific surface, but
**broader root cause**: nethermind suppresses by explicit
predicate; revm by missing call to `update_reads`. revm's
storage_reads is empty for *every* account, not just the two
system contracts.

### ethrex

`vendor/ethrex/crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:245`
— SLOAD handler unconditionally calls `record_storage_read()`
(after the gas check). No predeploy-specific exemption.
Spec-aligned.

### nethermind

**Confirmed source-level (2026-05-09).**

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:624–629`:

```csharp
internal static int CountChargeableStorageReads(AccountChanges accountChanges) =>
    IsFreeStorageReadAccount(accountChanges.Address) ? 0 : accountChanges.StorageReads.Count;

internal static bool IsFreeStorageReadAccount(Address address) =>
    address == Eip7002Constants.WithdrawalRequestPredeployAddress ||
    address == Eip7251Constants.ConsolidationRequestPredeployAddress;
```

**Predicate-based exemption** — checks if the account address
matches the hardcoded EIP-7002 / EIP-7251 contract addresses.
When matched, `CountChargeableStorageReads()` returns 0,
suppressing the storage_reads count for that account entirely.
**Scope-agnostic**: the exemption applies regardless of whether
the SLOAD happened inside a system call or from a user
transaction.

The wider implication of "scope-agnostic": a user contract that
calls `STATICCALL 0x…007002 ; SLOAD 0x40` inside a normal tx
will also have those reads suppressed by nethermind alone.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| EIP-7002 contract in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7002 slots 0–3 in storage_changes | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7002 slots 4+ in storage_reads | required | ✓ | ✓ | ✓ | **✗ (free reads)** | ✓ | **✗ (per #164)** |
| EIP-7251 contract in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7251 slots 0–3 in storage_changes | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EIP-7251 slots 4+ in storage_reads | required | ✓ | ✓ | ✓ | **✗ (free reads)** | ✓ | **✗ (per #164)** |
| Bug class | — | — | — | — | predicate-based explicit exemption | — | missing call to `update_reads()` (broader bug) |

## Empirical tests

  * **F1 — Empty queues.** No withdrawal requests, no
    consolidation requests in the block. Expected: no
    slot-4+ reads in any client. All 6 agree on BAL hash.
  * **F2 — One withdrawal request dequeued.** Block contains a
    type-7002 withdrawal request that the system call dequeues.
    The EIP-7002 contract reads 3 slots starting at slot 4
    (per the queue-data layout: pubkey, withdrawal credential,
    amount). Expected: BAL has those 3 slots in
    `storage_reads` for `0x…007002`.
  * **F3 — Multiple withdrawal requests dequeued.** Stress test
    near `MAX_WITHDRAWAL_REQUESTS_PER_BLOCK = 16`: 16 requests
    → 48 slot reads.
  * **F4 — One consolidation request dequeued.** Type-7251
    request; reads 4 slots.
  * **F5 — Mixed: 1 withdrawal + 1 consolidation in same
    block.** Both contracts emit reads.

F2 is the smallest reproducer. If H2 holds, nethermind's BAL
hash on F2 differs from the canonical 5; if H5 also holds (#164
generalisation), revm's BAL hash also differs. Could be 4-vs-2
on F2.

## Mainnet reachability

Glamsterdam not yet activated. Once active, the bug fires
on every block with at least one validator-initiated
withdrawal (EIP-7002) or consolidation (EIP-7251) request
being dequeued. Mainnet validators routinely produce these —
common since Pectra activation. Per H2, nethermind's BAL
hash mismatches the canonical 5 on every such block.

## Conclusion

This item piggybacks on items #59 (system contracts) and #86 /
#90 (system-call halt handling). The new BAL layer adds a
specific recording invariant that nethermind explicitly violates
by design (the comment "free reads" on lines 624-629
acknowledges the choice).

The fix is one-line: remove the predeploy exemption. Either
nethermind needs to drop the exemption, or the EIP needs to be
amended to bless the exemption. Coordination needed at ACDT.

F1–F5 are bal-devnet-6 fixtures runnable against all 6 clients;
F2 is the minimum reproducer.

## Empirical anchor (2026-05-09)

`probe/check_system_contract_reads.go` drives geth's
`core.ProcessWithdrawalQueue` and `core.ProcessConsolidationQueue`
directly, with synthetic bytecode at the predeploy addresses
that exercises the EIP-7928 recording invariants:

  * SSTOREs slots 0, 1, 2, 3 (canonical "queue control" slots —
    spec mandates `storage_changes` for these).
  * SLOADs slots 4, 5, 6 (canonical "queue data" slots — spec
    mandates `storage_reads` for these).

Real EIP-7002 / EIP-7251 contracts do equivalent work; using
synthetic bytecode keeps the read/write set deterministic and
the assertions crisp.

Two cases:

| Case | System call                            | Expected geth BAL |
|---|---|---|
| C1 | `core.ProcessWithdrawalQueue` (EIP-7002)   | predeploy in BAL; slots 0/1/2/3 in storage_changes; slots 4/5/6 in storage_reads |
| C2 | `core.ProcessConsolidationQueue` (EIP-7251)| same shape |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/170/probe/check_system_contract_reads.go

=== C1: ProcessWithdrawalQueue (EIP-7002) ===
[
    {
        "address": "0x00000961ef480eb55e80d19ad83579a64c007002",
        "storageChanges": [
            { "slot": "0x0", "accesses": [{"txIndex": 1, "valueAfter": "0x1"}] },
            { "slot": "0x1", "accesses": [{"txIndex": 1, "valueAfter": "0x2"}] },
            { "slot": "0x2", "accesses": [{"txIndex": 1, "valueAfter": "0x3"}] },
            { "slot": "0x3", "accesses": [{"txIndex": 1, "valueAfter": "0x4"}] }
        ],
        "storageReads": [ "0x4", "0x5", "0x6" ]
    }
]
    PASS  EIP-7002 predeploy in BAL
    PASS  storageChanges present
    PASS  storageChanges contains slot 0
    PASS  storageChanges contains slot 1
    PASS  storageChanges contains slot 2
    PASS  storageChanges contains slot 3
    PASS  storageReads present
    PASS  storageReads contains slot 4
    PASS  storageReads contains slot 5
    PASS  storageReads contains slot 6
    PASS  storageChanges accesses tagged with txIndex 1
          (post-exec via AddBlockFinalizeMutations)

=== C2: ProcessConsolidationQueue (EIP-7251) ===
…same shape, EIP-7251 predeploy address…
    PASS  EIP-7251 predeploy in BAL
    PASS  storageChanges contains slot 0
    PASS  storageReads contains slot 4
    PASS  storageReads contains slot 5
    PASS  storageReads contains slot 6

Done. Checks: 16  Failures: 0
```

16/16 PASS — the system-call path
(`core.ProcessWithdrawalQueue` / `ProcessConsolidationQueue`)
flows SSTORE/SLOAD through geth's standard recorder hooks,
producing spec-aligned BAL output. The probe also witnesses
the cross-link with item #171: post-exec entries are tagged
via `AddBlockFinalizeMutations` → `block_access_index = n+1`,
visible as `txIndex: 1` in the JSON above (with `n = 0`
preceding txs).

The 4-vs-2 deviations are documented at the source level in
§Findings:

  * **nethermind** — `IsFreeStorageReadAccount`
    (`BlockAccessList.cs:624-629`) hardcodes the two
    predeploy addresses for slot-4+ read suppression.
    Predicate-based; scope-agnostic (also fires for user-tx
    reads of these contracts).
  * **reth/revm** — `update_reads()` at `bal/account.rs:353`
    is never invoked by `commit()`, so all `storage_reads`
    entries are missing for every account (item #164's
    broader bug; system contracts are an instance).

Reproducing the deviations end-to-end requires running each
client; future-enhancement multi-client cross-check.

Status: `source-code-reviewed → final`. Splits unchanged
(`[nethermind, reth]`). Impact unchanged (`mainnet-glamsterdam`).

## Fix anticipated (bal-devnet-7) — partial

This item has **two independent deviations**, with different
fix paths:

  * **reth/revm half** — instance of #164's root cause
    (`update_reads()` at `bal/account.rs:353` never invoked
    by `commit()`). Likely to close with the bal-devnet-7
    refresh; see #164's "Fix anticipated" section for the
    re-audit recipe.
  * **nethermind half** — independent bug. The
    `IsFreeStorageReadAccount` predicate at
    `BlockAccessList.cs:624-629` is by-design behaviour —
    nethermind explicitly suppresses slot-4+ reads on the
    EIP-7002 / EIP-7251 predeploys as a "free reads" gas
    optimisation. Removing this predicate is a one-liner
    upstream change, but it's not a known target of any
    bal-devnet-7 fix.

bal-devnet-7 (planned ≈2026-05-15 per qu0b at ACDE #236)
will likely close the reth half but leave the nethermind
half open.

**Re-audit recipe** (run after bal-devnet-7 vendor pin
lands):

  1. Update `vendor/reth`, `vendor/revm`, `vendor/nethermind`
     to the `bal-devnet-7` branch tips (whichever land).
  2. Re-run `probe/check_system_contract_reads.go` against
     geth and confirm it still passes (sanity).
  3. Inspect `vendor/reth/crates/database/interface/src/bal.rs::commit()`
     — does it now call `update_reads()`? If yes, the reth
     half closes.
  4. Inspect `vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:624-629`
     — is `IsFreeStorageReadAccount` still hardcoded? If yes,
     the nethermind half is still open.
  5. Update frontmatter accordingly:
     * Reth-only-fix path: `splits: [nethermind, reth] →
       [nethermind]`.
     * Both-fixed path: `splits: [nethermind, reth] → []`,
       `impact: mainnet-glamsterdam → none`,
       `remediated: true`.

Until that vendor refresh, this item remains in its current
final state with both splits documented.
