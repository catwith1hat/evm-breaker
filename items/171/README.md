---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
splits: [reth]
# main_md_summary: EIP-7928 §"BlockAccessIndex Assignment" requires post-execution system contract calls to use index n+1. Mapping of reth/revm flagged "no explicit BAL index bump after apply_post_execution_changes()". Hypothesis: post-exec EIP-7002 / EIP-7251 reads/writes get attributed to the last tx index n instead of n+1.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 171: EIP-7928 reth post-execution BAL index bump

## Summary

EIP-7928 §"BlockAccessIndex Assignment" requires:

> - `0` for **pre‑execution** system contract calls.
> - `1 … n` for transactions (in block order).
> - `n + 1` for **post‑execution** system contract calls.

And §"Edge Cases" pins this:

> - **Pre‑execution system contract calls:** All state changes
>   MUST use `block_access_index = 0`.
> - **Post‑execution system contract calls:** All state changes
>   MUST use `block_access_index = len(transactions) + 1`.

Five of six clients have an explicit index assignment for the
post-execution phase:

  * **geth**: `bal.go:176-177, state_processor.go:149` —
    `AddBlockFinalizeMutations(muts)` with `index = txCount + 1`.
  * **besu**: `BlockAccessListBuilder.java:163-175` —
    `createPostExecutionAccessLocationTracker(n)` with index
    `n + 1`.
  * **erigon**: `versionmap.go:502-503` —
    `blockAccessIndex(TxIndex) = TxIndex + 1`; post-exec
    `txIndex = n` ⇒ index `n + 1`.
  * **nethermind**: `BlockAccessListManager.cs:783` —
    `(uint)block.Transactions.Length + 1`.
  * **ethrex**: `backends/levm/mod.rs:342` —
    `set_bal_index(u32::try_from(block.body.transactions.len() +
    1).unwrap_or(u32::MAX))`.

The **reth/revm** mapping flagged a possible gap:

> POTENTIAL ISSUE: No explicit BAL index bump after
> `apply_post_execution_changes()` observed in reth code
> - `execute.rs:618` calls
>   `executor.apply_post_execution_changes()` but no subsequent
>   bump
> - `payload_validator.rs` does not show post-exec bump either
> This may indicate post-exec system contract calls either:
> (a) don't happen in current reth, (b) handled elsewhere, or
> (c) diverges from spec expectation.

If (c) holds, reth attributes the EIP-7002 / EIP-7251 dequeue
calls' state changes to **block_access_index = n** (the index
that was current after the last user tx) instead of **n + 1**.
Spec-violating; produces a different BAL than the other five.

If (a) or (b) — the post-exec calls happen via a different
code path that does set the index — the bug is closed. Source-
reading needed.

This is potentially a 1-vs-5 split on every Glamsterdam block
that has a post-execution system call (i.e., every block, since
EIP-7002 + EIP-7251 dequeue calls always run).

## Question

For a Glamsterdam block with `n` user transactions and at least
one post-execution system contract call (e.g., EIP-7002
withdrawal queue dequeue):

  1. Does reth's BAL recorder bump the
     `block_access_index` to `n + 1` before recording the
     post-exec system call's reads/writes?
  2. If not, what index do the post-exec entries get?
     `n` (last user tx) or `0` (pre-exec) or some other sentinel?
  3. Is the divergence consensus-visible (BAL hash differs from
     the canonical 5)?

## Hypotheses

- **H1.** geth, besu, erigon, nethermind, ethrex all assign
  index `n + 1` to post-execution system call entries, per spec.
- **H2.** reth/revm has no explicit bump after
  `apply_post_execution_changes()` (per the agent's mapping).
  Post-exec entries are recorded with the index that was
  current after the last user tx (= `n`), not `n + 1`.
- **H3.** The divergence is consensus-visible: BAL hashes differ
  on every Glamsterdam block with a post-exec system call.
- **H4.** Alternative: post-exec system calls in reth use a
  different code path (perhaps `BlockBuilder::finalize()` or
  the `BlockAssembler` integration) that DOES set the right
  index. Source-read at
  `vendor/reth/crates/evm/evm/src/execute.rs:618` and
  `vendor/reth/crates/ethereum/evm/src/build.rs:94-122` is
  needed.
- **H5.** Yet another alternative: reth's `EvmState`
  diff approach means each tx's state changes are committed
  with the index current at commit-time. If
  `apply_post_execution_changes()` runs the EVM with the BAL
  builder still pointing at `n`, post-exec entries get tagged
  with `n`. Direct empirical check via reth instrumentation.

## Findings

### Spec

EIP-7928 lines 192–198 (§"BlockAccessIndex Assignment").
EIP-7928 line 264–265 (§"Edge Cases").

### geth

`vendor/go-ethereum/core/state_processor.go:149` calls
`AddBlockFinalizeMutations(muts)` after the per-tx loop. Inside
`bal.go:176–177`, the index is set to `txCount + 1`. Spec-aligned.

### besu

`vendor/besu/.../BlockAccessListBuilder.java:169` —
`createPostExecutionAccessLocationTracker(n)` returns a tracker
with `blockAccessIndex = n + 1`. Spec-aligned.

### erigon

`vendor/erigon/execution/state/versionmap.go:502-503`:

```go
func (v Version) blockAccessIndex() uint32 {
    return uint32(v.TxIndex + 1)
}
```

Post-exec sets `TxIndex = n` ⇒ blockAccessIndex = `n + 1`.
Spec-aligned.

### revm

`vendor/reth/crates/evm/evm/src/execute.rs:618` calls
`executor.apply_post_execution_changes()`. The agent flagged
that **no subsequent BAL index bump is visible**. Specifically
the per-tx loop (lines 491, 1115) does:

```rust
// per tx i
bal_builder.bump_index();  // index = i + 1 after this
execute_transaction(tx);
bal_builder.commit(...);
```

After the loop, `bump_index` has been called `n` times (so the
builder's index = `n`). Then `apply_post_execution_changes()`
runs with no further bump, and any state changes from EIP-7002
/ EIP-7251 system calls inside it are recorded with index `n`,
not `n + 1`.

**Possible counter-evidence**: reth's
`BlockAssembler::assemble_block()` (line 510-512 of execute.rs)
or the `BlockBuilder::finalize()` path may set the index for
post-exec entries via a different mechanism. The agent's
mapping did not surface such a path; targeted source-read needed.

### ethrex

`vendor/ethrex/crates/vm/backends/levm/mod.rs:342`:

```rust
set_bal_index(u32::try_from(block.body.transactions.len() + 1)
    .unwrap_or(u32::MAX));
```

Spec-aligned.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockAccessListManager.cs:783`:

```csharp
uint newLastBalIndex = (uint)block.Transactions.Length + 1;
```

Spec-aligned.

## Cross-reference table

| Phase | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Pre-exec calls (EIP-2935, EIP-4788) | index 0 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| User tx i (1-indexed) | index i | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Post-exec calls (EIP-7002, EIP-7251) | index n+1 | ✓ | ✓ | ✓ | ✓ | ✓ | **? (gap flagged)** |

## Empirical tests

  * **F1 — Block with 1 user tx + 1 post-exec EIP-7002 dequeue.**
    The post-exec system call updates slots 0–3 of the EIP-7002
    contract. Per spec, those updates should appear with
    `block_access_index = 2` (= `1 + 1`). reth might emit them
    with index `1` instead (= the tx's index).
  * **F2 — Block with 0 user txs + 1 post-exec EIP-7002
    dequeue.** Edge case: `n = 0` so post-exec index should be
    `1`. With no per-tx bumps in reth's loop, the builder's
    index stays at 0 (set during pre-exec). So post-exec entries
    might be tagged `0` (pre-exec) instead of `1` (post-exec).
    Even more divergent.
  * **F3 — Block with system contract pre-exec changes only**
    (e.g., empty queues). All `block_access_index = 0` reads /
    writes. No expected divergence.
  * **F4 — Block with `n` user txs (varying) and post-exec
    dequeue.** Sweep `n ∈ {0, 1, 2, 5, 16}` and check every
    post-exec entry's index.

F2 is the clearest reproducer because the index difference is
maximal (0 vs 1). F4 stress-tests across `n`.

## Mainnet reachability

Glamsterdam not yet activated. Once active, the bug fires
on every block with non-empty post-execution dequeue queues —
common on mainnet since Pectra. Per H2, reth's BAL hash
differs from the canonical 5 on every such block.

## Conclusion

The agent's flagged ambiguity is the highest-confidence gap in
the BAL audit. The fix is straightforward (one explicit bump
between the per-tx loop and `apply_post_execution_changes()`)
but the omission is consensus-critical.

F2 is the minimum-viable reproducer. Source-reading at
`vendor/reth/crates/evm/evm/src/execute.rs:472-615` and
`vendor/reth/crates/ethereum/evm/src/build.rs:94-122` should
either confirm the gap (verifying H2) or surface the alternative
path (verifying H4).

This and item #168 are the two highest-priority BAL items for
empirical verification before Glamsterdam activation.
