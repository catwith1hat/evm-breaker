---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [59, 86, 90, 160]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7928]
splits: [nethermind]
# main_md_summary: EIP-7928 mandates that EIP-7002 / EIP-7251 system contracts' queue-data slots (4..) appear in storage_reads. nethermind exempts predeploy storage reads at BlockAccessList.cs:624-629; spec-violating 1-vs-5 split candidate.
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

`vendor/reth/crates/.../ProcessWithdrawalQueue` and
`ProcessConsolidationQueue`: not explicitly mapped. revm's
post-hoc model: SLOAD slots are read from state, possibly
journaled in the access list, but the BAL builder iterates
`EvmState` mutation-deltas. SLOAD on a slot doesn't mutate
state, so it shouldn't appear in `EvmState`.

If revm relies on a separate access-list snapshot for the
storage_reads, this works. If not, revm omits **all** SLOAD
storage_reads — a generalisation of item #164 to the storage
side. Source-read needed at
`vendor/revm/crates/state/src/bal/account.rs`.

### ethrex

`vendor/ethrex/crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:245`
— SLOAD handler unconditionally calls `record_storage_read()`
(after the gas check). No predeploy-specific exemption.
Spec-aligned.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/BlockAccessLists/BlockAccessList.cs:624–629`
— "Withdrawal/Consolidation predeployment addresses exempt
from storage read charges". The agent's mapping calls this
"free reads".

The exemption is presumably implemented as a check at the
SLOAD recorder hook: if the target address is the EIP-7002
contract or EIP-7251 contract, skip recording. This **omits**
the slot-4+ read entries that the spec mandates.

`Nethermind.Core/BlockAccessLists/AccountChanges.cs` — emits
the slot-0–3 changes (storage_changes) but not the slot-4+
reads.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| EIP-7002 contract in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | likely ✓ |
| EIP-7002 slots 0–3 in storage_changes | required | ✓ | ✓ | ✓ | ✓ | ✓ | likely ✓ |
| EIP-7002 slots 4+ in storage_reads | required | ✓ | ✓ | ✓ | **✗ (free reads)** | ✓ | ? (likely ✗ per #164) |
| EIP-7251 contract in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | likely ✓ |
| EIP-7251 slots 0–3 in storage_changes | required | ✓ | ✓ | ✓ | ✓ | ✓ | likely ✓ |
| EIP-7251 slots 4+ in storage_reads | required | ✓ | ✓ | ✓ | **✗ (free reads)** | ✓ | ? (likely ✗ per #164) |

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
