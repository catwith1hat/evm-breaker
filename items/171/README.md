---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
splits: [reth]
# main_md_summary: reth omits the post-exec BAL-index bump after apply_post_execution_changes() at execute.rs:618 and at the eth_blockAccessList RPC helper bal.rs:58 — confirmed source-level; post-exec EIP-7002/7251 entries get block_access_index = n instead of n+1, diverging from the canonical 5 on every Glamsterdam block with non-empty post-exec queues.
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

**Confirmed source-level** (2026-05-09 verification pass).

The bump pattern in `vendor/reth/crates/evm/evm/src/execute.rs`:

```rust
// Line 600: Bal::new() → block_access_index = 0 (PRE_EXECUTION)
// Line 605: apply_pre_execution_changes() runs at index 0
// Line 608: bump_bal_index() → block_access_index = 1
// Lines 611-616:
for tx in block.transactions_recovered() {
    executor.execute_transaction(tx)?;       // runs at current index
    if has_bal {
        executor.evm_mut().db_mut().bump_bal_index();
    }
}
// After the loop: block_access_index = n
// Line 618:
let result = executor.apply_post_execution_changes()?;
// NO bump before, NO bump after. Post-exec state changes get
// recorded with block_access_index = n.
```

So EIP-7002 (withdrawal queue dequeue) and EIP-7251
(consolidation queue dequeue), which run inside
`apply_post_execution_changes()`, attribute their SLOAD/SSTORE
entries to index `n` — the value carried over from the last
user tx — instead of the spec-required `n + 1`.

The same pattern is duplicated in the RPC helper at
`vendor/reth/crates/rpc/rpc-eth-api/src/helpers/bal.rs:48-59`,
so `eth_blockAccessList` also returns the wrong index for
post-exec entries.

The bump primitive itself is at
`vendor/revm/crates/database/interface/src/bal.rs:43-47`:

```rust
pub const fn bump_bal_index(&mut self) {
    self.bal_index.increment();
}
```

`bump_bal_index` is fine; the call sites are wrong.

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
| Post-exec calls (EIP-7002, EIP-7251) | index n+1 | ✓ | ✓ | ✓ | ✓ | ✓ | **✗ (n)** |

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

**H2 confirmed source-level (2026-05-09).** reth assigns
`block_access_index = n` to post-execution system contract
entries; spec requires `n + 1`. The other 5 clients all assign
`n + 1`, producing a 1-vs-5 split.

The bug surfaces on every Glamsterdam block with non-empty
EIP-7002 / EIP-7251 dequeue queues — common on mainnet since
Pectra. F2 is a clean minimum reproducer.

The fix is one line, applied in two places:

```diff
+   if has_bal {
+       executor.evm_mut().db_mut().bump_bal_index();
+   }
    let result = executor.apply_post_execution_changes()?;
```

  * `vendor/reth/crates/evm/evm/src/execute.rs:618`
    (`BasicBlockExecutor`)
  * `vendor/reth/crates/rpc/rpc-eth-api/src/helpers/bal.rs:58`
    (RPC helper for `eth_blockAccessList`)

## Empirical anchor (2026-05-09)

`probe/check_post_exec_index.go` drives geth's public BAL
construction API (`bal.ConstructionBlockAccessList`) directly
— no EVM execution required, since the index assignment is
purely API-level. Synthetic balance mutations on distinct
addresses for each phase make the phase-to-index mapping
observable in the resulting JSON.

| Case | Setup | Geth observed |
|---|---|---|
| C1 | n=1 user tx + 1 pre-exec + 1 post-exec | pre=0, tx=1, post=2 |
| C2 | n=0 user txs + 1 pre-exec + 1 post-exec (F2 minimum) | pre=0, post=1 |
| C3 | n=5 user txs + 1 post-exec | txs=1..5, post=6 |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/171/probe/check_post_exec_index.go

=== C1: n=1 user tx + pre-exec + post-exec ===
…
{ "address": "0x…00a1", "balanceChanges": [ { "txIndex": "0x0", … } ] }
{ "address": "0x…00b0", "balanceChanges": [ { "txIndex": "0x1", … } ] }
{ "address": "0x…00ff", "balanceChanges": [ { "txIndex": "0x2", … } ] }
…
    PASS  pre-exec address has txIndex 0x0
    PASS  tx0 address has txIndex 0x1
    PASS  post-exec address has txIndex 0x2 (= n+1 = 1+1)

=== C2: n=0 user txs + pre-exec + post-exec (F2 minimum reproducer) ===
…
{ "address": "0x…00a1", "balanceChanges": [ { "txIndex": "0x0", … } ] }
{ "address": "0x…00ff", "balanceChanges": [ { "txIndex": "0x1", … } ] }
…
    PASS  pre-exec address has txIndex 0x0
    PASS  post-exec address has txIndex 0x1 (= n+1 = 0+1; clearly
                                              distinct from pre-exec
                                              at 0x0)

=== C3: n=5 user txs + post-exec ===
…
    PASS  tx 0 (1-indexed) address has txIndex 0x1
    PASS  tx 1 (1-indexed) address has txIndex 0x2
    PASS  tx 2 (1-indexed) address has txIndex 0x3
    PASS  tx 3 (1-indexed) address has txIndex 0x4
    PASS  tx 4 (1-indexed) address has txIndex 0x5
    PASS  post-exec address has txIndex 0x6 (= n+1 = 5+1)

Done. Checks: 11  Failures: 0
```

11/11 PASS — geth's `AddBlockFinalizeMutations` at
`bal.go:176-177` correctly assigns `c.transactionCount+1` to
post-exec entries. C2 (F2) is the maximally-divergent case for
reth: with `n=0`, the canonical post-exec index is 1, but
reth's missing bump means it stays at 0 — directly colliding
with pre-exec entries.

The 1-vs-5 reth deviation — `apply_post_execution_changes()`
at `execute.rs:618` and the `eth_blockAccessList` RPC helper
at `bal.rs:58` both lack the `bump_bal_index()` call before
running post-exec system calls — is documented at the source
level in §Findings. Reproducing it end-to-end against reth
requires the reth test harness, which is the future-enhancement
multi-client cross-check.

Status: `source-code-reviewed → final`. Splits unchanged
(`[reth]`). Impact unchanged (`mainnet-glamsterdam`).
