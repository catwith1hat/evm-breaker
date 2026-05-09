---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-1559, EIP-7928]
splits: []
# main_md_summary: EIP-7928 explicitly says zero block reward MUST NOT trigger a balance_changes entry. geth and besu have TODOs flagging spec ambiguity; ethrex uses gas_price ≠ 0 heuristic. Multi-way divergence likely on zero-fee blocks (e.g., empty blocks, system-only txs).
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 166: EIP-7928 coinbase zero-reward inclusion in BAL

## Summary

EIP-7928 §"Edge Cases" specifies:

> **COINBASE / Fee Recipient:** The COINBASE address follows the
> same inclusion rules as any other account. It is included
> when accessed (e.g., during transaction fee accounting) and
> excluded when not accessed (e.g., empty blocks with no
> relevant withdrawals).

> A zero-value block reward MUST NOT trigger a balance change in
> the block access list and MUST NOT, by itself, cause the
> recipient address to be included. The recipient MUST still be
> included if it is accessed for other reasons (e.g.,
> transaction fee accounting).

The post-merge era zero-out the proposer block reward (validator
rewards now go through the consensus layer). The fee recipient
is paid via post-tx tip + base-fee burn accounting. So the
"zero-value block reward" surface is mainnet-relevant
**every block on a chain where all txs in the block use
`max_priority_fee_per_gas = 0`** — e.g., a block whose only txs
are system calls or sponsored 7702 calls, or empty blocks
post-merge.

Two clients have TODO comments flagging uncertainty:

  * **besu**: `AbstractBlockProcessorIntegrationTest.java` —
    "Should REALLY BALs contain coinbase reward?"
  * **geth**: zero-reward path in `engine.Finalize()` is not
    explicitly suppressed.

ethrex applies a heuristic (`hooks/default_hook.rs:353-359`):
record coinbase only if `gas_price ≠ 0` — a partial alignment
with the spec.

The other three clients (erigon, nethermind, revm/reth) were not
explicitly characterised in the agent's mapping for this case;
empirical verification needed.

## Question

For a block whose execution does not access the coinbase address
in any other way (no value-transfer to coinbase via tx;
`max_priority_fee_per_gas = 0`; no withdrawal to coinbase):

  1. Does each client emit an `AccountChanges` entry for the
     coinbase?
  2. Does each client emit a `balance_changes` entry for the
     coinbase?
  3. Are zero-base-fee, zero-priority-fee blocks (technically
     possible at certain protocol parameters) treated correctly?
  4. What happens if the only tx in the block has
     `max_priority_fee_per_gas = 0` but `max_fee_per_gas =
     base_fee` (so nominal fee accounting fires but the coinbase
     receives 0 wei)?

## Hypotheses

- **H1.** Spec-strict clients: coinbase **not** included on a
  zero-reward block.
- **H2.** Heuristic clients (ethrex): coinbase included only if
  `gas_price ≠ 0`. Aligns with spec when no tx uses 0 gas
  price; potentially incorrect in mixed cases (e.g., one paid +
  one unpaid tx).
- **H3.** Permissive clients (geth, besu, possibly others):
  coinbase always included (it's accessed for the
  fee-accounting code path even when the fee is 0). Spec
  violation.
- **H4.** Most realistic mainnet scenario: every block has at
  least one tx with non-zero priority fee, so this divergence
  is dormant. The bug surfaces on synthetic / custom-chain /
  state-test fixtures.

## Findings

### geth

`vendor/go-ethereum/core/state_processor.go:146` →
`engine.Finalize()` does block reward + withdrawals. Coinbase
balance change goes through the per-tx fee accounting in
`ApplyTransactionWithEVM`. Mapping flags this as a TODO: spec
says zero block reward must NOT trigger a balance change, but
geth's per-tx fee accounting touches the coinbase regardless.

Source-reading needed at `state_object.go:263–264` to determine
whether a no-op balance change emits an entry.

### besu

`vendor/besu/ethereum/.../AbstractBlockProcessorIntegrationTest.java`
TODO comment: "Should REALLY BALs contain coinbase reward?"
indicates the team itself is unsure. The recorder records via
`MainnetTransactionProcessor.java:570 addTouchedAccount(coinbase)`,
which fires once per tx regardless of reward magnitude.

Per `AccessLocationTracker.java:131–132`, the balance entry is
only recorded if `newBalance != originalBalance`. So:

  * Tx with `priority_fee > 0`: coinbase balance changes →
    entry recorded.
  * Tx with `priority_fee = 0`: coinbase balance unchanged →
    entry **not** recorded — but the address itself is still in
    BAL via the touched-account hook.

This is **partially spec-aligned** (no balance change entry) but
**not fully** (address still present even though spec says it
shouldn't be unless accessed for other reasons; a 0-fee
fee-accounting access likely doesn't qualify).

### erigon

Mapping: not explicitly characterised. Source-reading needed at
the `protocol/block_exec.go:239–248` system-call path and the
post-tx fee accounting.

### revm

Mapping: not explicitly characterised. The `commit()` flow is
post-hoc state-delta, so a zero-balance-change coinbase produces
no `EvmState` entry. Likely **spec-aligned by accident** — same
as item #164's broader divergence.

### ethrex

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:353–359`:

```rust
// (excerpted from agent mapping)
// Coinbase touched only if gas_price ≠ 0
```

This is a **heuristic** that aligns with the spec for the
common case but may misbehave when mixed (paid + unpaid tx in
same block) or when a tx has `max_priority_fee_per_gas > 0` but
the actual `priority_fee_per_gas` resolves to 0 (e.g., when
`max_fee_per_gas == base_fee`).

### nethermind

Mapping: `BlockAccessList.cs:624–629` exempts certain system
contract storage reads but the coinbase case is not visible.
Source-read needed.

## Cross-reference table

| Block content | Spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Empty block, no withdrawals to coinbase | no entry | ? | likely entry (touched) | ? | ? | no entry | likely no entry |
| Single tx, priority_fee = 0 | no balance change; address only if "accessed" | ? | address-only | ? | ? | no entry (gas_price = 0 heuristic) | likely no entry |
| Single tx, priority_fee > 0 | entry with balance change | entry | entry | entry | entry | entry | entry |
| Mixed: paid tx + 0-fee tx | one balance change for paid tx; address present | ? | one balance change, address present | ? | ? | one balance change (paid tx triggers gas_price ≠ 0) | one balance change |

## Empirical tests

  * **F1 — Empty block.** No txs, no withdrawals affecting
    coinbase. Expected canonical BAL: empty list, hash =
    `0x1dcc4de8…49347`.
  * **F2 — Single tx with `priority_fee_per_gas = 0`.** EIP-1559
    tx with `max_fee_per_gas = base_fee, max_priority_fee_per_gas
    = 0`, doing a simple value transfer. Expected canonical:
    coinbase **not** in BAL (zero-reward access).
  * **F3 — Single tx with `priority_fee > 0`.** Standard tx.
    Expected canonical: coinbase in BAL with one
    `balance_changes` entry.
  * **F4 — Mixed: paid tx + 0-fee tx.** Two txs: tx 1 priority_fee
    = 0; tx 2 priority_fee = 1 wei. Expected canonical: coinbase
    has one `balance_changes` entry at index 2, no entry at index
    1.
  * **F5 — Tx with `value > 0` directly to coinbase.** `to =
    coinbase`, `value > 0`, `priority_fee = 0`. Coinbase IS
    accessed for value transfer. Expected canonical: coinbase in
    BAL with `balance_changes = [(1, post_balance)]`.

## Mainnet reachability

Glamsterdam not yet activated. The bug fires on blocks whose
txs use `priority_fee_per_gas = 0` (or where the resolved
priority fee is 0 because `max_fee_per_gas == base_fee`).
Post-merge mainnet: every block has at least one paid tx in
practice. Validators don't get a block reward (rewards come
from CL); the coinbase only sees tip income. So a zero-fee
block is synthetic. Custom chains, EF state tests, and
single-validator devnets hit it. Day-1 mainnet risk is
moderate; the fixture-test surface is unambiguous.

## Conclusion

Spec ambiguity made concrete by client TODOs (geth, besu). The
heuristic in ethrex (`gas_price ≠ 0`) is a partial but fragile
alignment. F2 is the minimum fixture: any client that emits a
coinbase entry on a zero-priority-fee block fails the spec.

Closed by: source-read across all six clients to characterise
the `engine.Finalize()` / per-tx fee accounting → BAL
recording flow, plus F1–F5 empirical fixtures.
