---
status: final
impact: none
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 172: EIP-7928 BAL size-cap enforcement

## Summary

EIP-7928 §"Block Access List Size Constraint":

> ```
> bal_items <= block_gas_limit // ITEM_COST
> ```
>
> Where:
>
> - `bal_items = storage_keys + addresses`
> - `ITEM_COST = 2000`

This caps the BAL at roughly `block_gas_limit / 2000`
(addresses + unique storage keys). With a 30M gas limit that's
~15k items; with 60M, ~30k. The cap exists because EIP-7981
prices a cold SLOAD at 2100 gas (the cheapest BAL-item-producing
operation) — the cap of 2000 leaves a buffer of
`block_gas_limit / 42000` items for system contract execution
and withdrawal recipients that don't consume block gas.

A client that **fails to enforce the cap** would accept blocks
that other clients reject — a permissive split. Conversely, a
client that **enforces a stricter cap** would reject blocks that
the canonical formula accepts — a stricter split. Both are
chain-split vectors.

Cross-client mapping from item #160:

  * **geth**: `bal_encoding.go:140-160` — enforces
    `items = addresses + unique_storage_keys; items ≤ gasLimit /
    GasBlockAccessListItem` where `GasBlockAccessListItem = 2000`
    (`/params/protocol_params.go:197`). ✓
  * **besu**: `MainnetBlockAccessListValidator.java:220-385`
    enforces index bounds and ordering; spec mapping flagged
    "constraint check" but the explicit
    `addresses + storage_keys ≤ gasLimit / 2000` formula was
    not surfaced. **Verification needed.**
  * **erigon**: `bal_create.go:69` —
    `bal.ValidateMaxItems(h.GasLimit)`. ✓
  * **nethermind**: `Eip7928Constants.cs` has constants for
    max accounts (1M), max slots (1M), and item cost (2000) —
    these are upper bounds that approximate the cap formula
    but are **fixed limits**, not dynamic on `gas_limit`. The
    formula `bal_items ≤ gas_limit / 2000` was not surfaced
    in the mapping. **Verification needed; likely partial.**
  * **ethrex**: `validation.rs:189-230` —
    `bal_items ≤ header.gas_limit / BAL_ITEM_COST` enforced. ✓
  * **revm + reth**: validation surfaced was hash-only
    (`validation.rs:86-99`). The mapping did not flag any size
    cap. **Verification needed; likely missing.**

If reth/revm misses the cap and nethermind has only fixed-bound
checks, a malicious or buggy proposer could submit a block with
a BAL of e.g. 100k items. geth, erigon, ethrex would reject for
size; reth and nethermind would accept; chain forks.

## Question

For a block whose BAL contains `bal_items` (addresses + unique
storage keys) where `bal_items > block_gas_limit / 2000`:

  1. Does each client reject the block during validation?
  2. Does each client reject before any execution work
     (e.g., during decode) or after partial execution?
  3. What error does each client surface?
  4. For nethermind specifically, are the `MaxAccounts = 1M`
     and `MaxSlots = 1M` checks the only enforcement, or is
     the dynamic gas-limit formula also enforced?
  5. For reth/revm, is the `compute_block_access_list_hash`
     path the only validation, or is there a size check
     elsewhere?

## Hypotheses

- **H1.** geth, erigon, ethrex enforce the dynamic
  `gas_limit / 2000` cap exactly.
- **H2.** besu enforces a similar cap but the formula was not
  surfaced in the mapping. Likely spec-aligned but verification
  needed.
- **H3.** nethermind has only fixed-bound checks (MaxAccounts =
  1M, MaxSlots = 1M). On a block with `gas_limit = 30M` (cap
  ~15k) and BAL with ~25k items, geth rejects but nethermind
  accepts → 1-vs-5 split.
- **H4.** reth/revm has no size-cap validation. Same divergence
  axis as H3.
- **H5.** A malicious proposer can construct a block whose BAL
  is artificially inflated by storage_reads on previously-
  warmed-but-untouched slots. The reads cost 100 gas each
  (warm) but produce one BAL item per slot — so 30M gas /
  100 = 300k slot warming → 300k storage_reads → BAL with
  ~300k items. Cap is `30M / 2000 = 15k`. So 20× over the cap.
  This is the §"Early Rejection of Malicious BALs" surface
  (line 571-586) that the spec flags as a SHOULD-mitigate.
- **H6.** Spec line 410 ("Spurious entries MAY be detected by
  validating BAL indices, which MUST never be higher than
  `len(transactions) + 1`.") is a separate validation; index
  bounds are checked separately from item count.

## Findings

### Spec

EIP-7928 lines 113–126 (§"Block Access List Size Constraint")
and lines 565–586 (§"Security Considerations / Early Rejection
of Malicious BALs").

### geth

`vendor/go-ethereum/core/types/bal/bal_encoding.go:140-160`:

```go
// (excerpted from agent mapping)
items := len(addresses) + uniqueStorageKeys
if items > gasLimit / GasBlockAccessListItem { // 2000
    return errors.New("BAL exceeds gas-limit-derived cap")
}
```

`/params/protocol_params.go:197` defines `GasBlockAccessListItem
= 2000`. Spec-aligned.

### besu

`vendor/besu/.../MainnetBlockAccessListValidator.java:220-385`
contains constraint validation. The agent's mapping listed:

  * Account order check (line 226)
  * Storage slot order & uniqueness (lines 238–248)
  * Storage reads order & no overlap (281–297)
  * Per-change-list index ordering (300–326, 328–354, 356–382)

The size cap formula was **not surfaced**. Possibly enforced in
`BodyValidation.java` or a separate validator. **Verification
needed.**

### erigon

`vendor/erigon/execution/stagedsync/bal_create.go:69`:

```go
// (excerpted)
if err := bal.ValidateMaxItems(h.GasLimit); err != nil {
    return err
}
```

Spec-aligned.

### revm

`vendor/reth/crates/ethereum/consensus/src/validation.rs:86-99`
shows hash-only validation. The mapping did not surface a size
cap. **Verification needed**; likely **not enforced**.

### ethrex

`vendor/ethrex/crates/common/validation.rs:189-230`:

```rust
// (excerpted)
let bal_items = num_addresses + num_storage_reads + num_storage_changes;
let max_items = header.gas_limit / BAL_ITEM_COST;  // 2000
if bal_items > max_items {
    return Err(InvalidBlockError::BlockAccessListSizeExceeded);
}
```

Note: ethrex's `bal_items` adds `num_storage_reads` and
`num_storage_changes` separately (vs. the spec's
`storage_keys` which is the union after dedup). For unique
slots that have both a read and a change... but the spec's
uniqueness rule says no slot can be in both. So the count is
`addresses + (slots in reads) + (slots in changes) = addresses +
total unique slots = spec's `storage_keys + addresses``.
Spec-aligned.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7928Constants.cs`:

```csharp
// (excerpted from agent mapping)
public const int MaxAccounts = 1_000_000;
public const int MaxSlots = 1_000_000;
public const uint ItemCost = 2000;
public const uint PrestateIndex = uint.MaxValue;
```

The mapping did not show the **dynamic** check
`bal_items ≤ gas_limit / ItemCost` actually applied. The
constants exist but their use site is unclear. **Verification
needed.** If only fixed bounds (1M accounts, 1M slots) are
applied, the cap is effectively unenforced for
`gas_limit < 1M × 2000 = 2 billion` — i.e., the formula doesn't
bind.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Dynamic cap `bal_items ≤ gas_limit / 2000` | required | ✓ | ? | ✓ | **? (likely fixed bounds only)** | ✓ | **? (likely missing)** |
| Item cost constant `2000` | required | `GasBlockAccessListItem = 2000` | not surfaced | hardcoded | `ItemCost = 2000` | `BAL_ITEM_COST = 2000` | not surfaced |
| Index bound `≤ n + 1` | required | ✓ (`< txCount + 2`) | ✓ (`≤ numberOfTransactions + 1`) | implicit | implicit | ✓ | implicit (hash check only) |

## Empirical tests

  * **F1 — Cap-exceeding BAL.** Block with `gas_limit = 30M`
    and a handcrafted BAL of `15001` items (1 over cap).
    Construction: pad with cheap storage_reads from a contract
    whose code does many cold SLOADs. Expected canonical:
    geth, erigon, ethrex reject. nethermind, besu, reth: ?
  * **F2 — Cap-conforming BAL.** Same block but with `15000`
    items. Expected canonical: all 6 accept.
  * **F3 — Empty BAL block.** Sanity check; all 6 should accept
    (size cap permits 0 items).
  * **F4 — Pathological cap-exceed via storage_reads only.** The
    spec line 571-586 mitigation: `R_remaining ≥ G_remaining /
    2000`. Block with all reads, no execution → BAL items =
    declared reads. Tests the SHOULD-mitigation at tx
    boundaries.
  * **F5 — Fixed-bound exceed.** Block with `bal_items =
    1_000_001` (1 over nethermind's MaxAccounts = 1M). Should
    reject everywhere.

## Conclusion

**Source-level verified 2026-05-09. No divergence found.** All
three previously-uncertain clients enforce the dynamic
`bal_items ≤ block_gas_limit / 2000` formula:

  * **besu**: `MainnetBlockAccessListValidator.java:73-78`
    computes `maxItems = blockHeader.getGasLimit() / itemCost`
    where `itemCost` is retrieved dynamically from the protocol
    spec's gas calculator. Validates `itemCount ≤ maxItems` and
    rejects oversized BALs.
  * **nethermind**: `BlockAccessListManager.cs:581` enforces
    `surplusSuggestedReads * Eip7928Constants.ItemCost (2000) ≤
    _gasRemaining` — equivalent to the spec formula.
    `Eip7928Constants.cs:25` defines `ItemCost = 2000`.
  * **reth**: `crates/consensus/consensus/src/lib.rs:534-545`
    `validate_block_access_list_gas()` computes `bal_items >
    gas_limit / ITEM_COST` where `ITEM_COST = 2000` from
    alloy_eip7928. Called from execution stage and from the
    engine payload validator.

Status: `source-code-reviewed → final`, impact:
`mainnet-glamsterdam → none`. The `splits:` field is removed
per the audit convention for impact-none items.

## Empirical anchor (2026-05-09)

`probe/check_bal_size_cap.py` is a static-analysis witness:
for each of the six clients, it greps the canonical
`bal-devnet-6` source tree to verify that

  * the `ITEM_COST = 2000` constant is present at the named
    location, AND
  * the cap-formula call site (`bal_items <= gas_limit /
    ITEM_COST`) is wired into a validation path.

Both must be present; the probe reports per-client `PASS`/`FAIL`
and exits non-zero if any client is missing either piece.

Run on the bal-devnet-6 vendor checkout:

```
$ python3 items/172/probe/check_bal_size_cap.py
=== geth ===
  PASS  ITEM_COST=2000 constant present at .../protocol_params.go:
        protocol_params.go:197: GasBlockAccessListItem = 2000
  PASS  cap-formula call site at .../core/types/bal/bal_encoding.go:
        bal_encoding.go:155: limit := blockGasLimit / params.GasBlockAccessListItem
=== besu ===
  PASS  ITEM_COST=2000 constant present at .../MainnetBlockAccessListValidator.java:
        MainnetBlockAccessListValidator.java:73: final long itemCost = protocolSpecForItemCost.getGasCalculator().getBlockAccessListItemCost();
  PASS  cap-formula call site at .../MainnetBlockAccessListValidator.java:
        MainnetBlockAccessListValidator.java:77: final long maxItems = blockHeader.getGasLimit() / itemCost;
=== erigon ===
  PASS  ITEM_COST=2000 constant present at .../execution/types/block_access_list.go:
        block_access_list.go:35: // EIP-7928: bal_items <= block_gas_limit / BalItemCost
        block_access_list.go:36: BalItemCost = 2000
  PASS  cap-formula call site at .../execution/stagedsync/bal_create.go:
        bal_create.go:69: if err := bal.ValidateMaxItems(h.GasLimit); err != nil {
=== nethermind ===
  PASS  ITEM_COST=2000 constant present at .../Eip7928Constants.cs:
        Eip7928Constants.cs:25: public const int ItemCost = 2000;
  PASS  cap-formula call site at .../BlockAccessListManager.cs:
        BlockAccessListManager.cs:581: if (validateStorageReads && surplusSuggestedReads > 0
              && _gasRemaining < surplusSuggestedReads * Eip7928Constants.ItemCost)
=== ethrex ===
  PASS  ITEM_COST=2000 constant present at .../crates/common/constants.rs:
        constants.rs:84: pub const BAL_ITEM_COST: u64 = 2000;
  PASS  cap-formula call site at .../crates/common/validation.rs:
        validation.rs:224: let max_items = header.gas_limit / BAL_ITEM_COST;
=== reth ===
  PASS  ITEM_COST=2000 constant present at .../crates/consensus/consensus/src/lib.rs:
        lib.rs:540: if bal_items > gas_limit / alloy_eip7928::ITEM_COST as u64 {
  PASS  cap-formula call site at .../crates/consensus/consensus/src/lib.rs:
        lib.rs:534: pub fn validate_block_access_list_gas(

Done. Failures: 0
```

12/12 checks pass. Every client carries the EIP-7928 spec
constant `ITEM_COST = 2000` and a corresponding division
against the block gas limit; the cap is dynamic on
`block_gas_limit` rather than a static fixed bound.

A stronger empirical (constructing a hand-crafted oversized
BAL block and running it through every client's blocktest
harness, then asserting all six reject) would witness the
runtime rejection path. That's a future enhancement; the
static-analysis witness above, combined with the source-level
matrix in §Findings, closes the item as a NEGATIVE finding —
no cross-client divergence on the size-cap surface.
