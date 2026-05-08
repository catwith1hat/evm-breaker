---
status: final
impact: none
last_update: 2026-05-08
builds_on: [93, 133, 135]
eips: [EIP-2929, EIP-2930]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 137: EIP-2930 access list intrinsic gas cost at Prague

## Summary

EIP-2930 adds two intrinsic-gas constants for access-list entries:

- `ACCESS_LIST_ADDRESS_COST = 2400` per address.
- `ACCESS_LIST_STORAGE_KEY_COST = 1900` per storage key.

Each typed transaction (type-1 / 2 / 3 / 4) carrying an access list
adds `2400 · num_addresses + 1900 · num_storage_keys` to its
intrinsic gas charge, in exchange for pre-warming those entries
under the EIP-2929 access-tracking rules. Any divergence in the
two constants — or in the iteration that flattens
addresses-with-storage-keys into the cost formula — produces
different intrinsic gas across clients on the same tx, splitting
the chain on every typed tx with an access list.

All six audited clients (Fusaka checkouts) carry byte-identical
constants and apply the formula identically at the intrinsic-gas
step. Hypothesis disconfirmed.

## Question

Per EIP-2930 (Berlin):

```
tx_access_list_gas =
    ACCESS_LIST_ADDRESS_COST     · num_addresses
  + ACCESS_LIST_STORAGE_KEY_COST · num_storage_keys
```

with `ACCESS_LIST_ADDRESS_COST = 2400` and
`ACCESS_LIST_STORAGE_KEY_COST = 1900`. The cost is added to the
transaction's intrinsic gas; the access-list entries pre-warm the
addresses and storage slots so subsequent EIP-2929 cold-access
charges (2600 / 2100) are avoided in execution.

EIP-2930 access lists are admissible in **every** typed tx variant:

- **Type-1 (EIP-2930)** — the original access-list type; carries
  only an access list.
- **Type-2 (EIP-1559)** — adds dynamic-fee fields plus the access
  list.
- **Type-3 (EIP-4844)** — blob tx with access list.
- **Type-4 (EIP-7702)** — set-code tx with access list **and**
  authorization list (gas-charged separately per #133).

The research question covers (a) the two constant values, (b)
when the cost applies (intrinsic vs first-touch), (c) whether the
nested `(address → keys[])` iteration counts each storage key
once, and (d) overflow handling for very large access lists.

Consensus relevance: a divergence in either constant produces
different intrinsic gas → different gas refund (or out-of-gas)
post-tx → state-root divergence on every typed tx with an access
list.

## Hypotheses

- **H1.** All six have `ACCESS_LIST_ADDRESS_COST = 2400`.
- **H2.** All six have `ACCESS_LIST_STORAGE_KEY_COST = 1900`.
- **H3.** All six charge the cost at intrinsic-gas time (not at
  first touch).
- **H4.** All six iterate the access list's nested
  `(address, [keys])` structure correctly: `2400 + 1900 · len(keys)`
  per address entry, summed across all entries.

## Findings

### geth

Constants at `params/protocol_params.go:100-101`:

```go
TxAccessListAddressGas    uint64 = 2400  // Per address specified in EIP 2930 access list
TxAccessListStorageKeyGas uint64 = 1900  // Per storage key specified in EIP 2930 access list
```

Intrinsic gas at `core/state_transition.go:109-112` (in
`IntrinsicGas`):

```go
if accessList != nil {
    gas += uint64(len(accessList)) * params.TxAccessListAddressGas
    gas += uint64(accessList.StorageKeys()) * params.TxAccessListStorageKeyGas
}
```

`accessList.StorageKeys()` is the helper that flattens nested
`(address, [keys])` entries into a single storage-key total. Plain
`uint64` multiplication; overflow at this width is not reachable
under canonical inputs (the access list is bounded by tx-size
limits long before `2^64 / 2400` addresses fit). ✓ H1, H2, H3, H4.

### besu

Constants at
`evm/.../gascalculator/BerlinGasCalculator.java:44, 47`:

```java
private static final long ACCESS_LIST_ADDRESS_COST = 2400L;
// …
protected static final long ACCESS_LIST_STORAGE_COST = 1900L;
```

Formula at `BerlinGasCalculator.java:87-90`:

```java
@Override
public long accessListGasCost(final int addresses, final int storageSlots) {
    return ACCESS_LIST_ADDRESS_COST * addresses + (ACCESS_LIST_STORAGE_COST * storageSlots);
}
```

Inherited unchanged through every later fork's `GasCalculator`
(Cancun, Prague, Amsterdam) — the constants and formula don't
change post-Berlin. ✓ H1, H2, H3, H4.

### erigon

Constants at `execution/protocol/params/protocol.go:99-100`:

```go
TxAccessListAddressGas    uint64 = 2400 // Per address specified in EIP 2930 access list
TxAccessListStorageKeyGas uint64 = 1900 // Per storage key specified in EIP 2930 access list
```

Intrinsic gas at `execution/protocol/mdgas/intrinsic_gas.go:129-147`:

```go
if args.AccessListLen > 0 {
    product, overflow := math.SafeMul(args.AccessListLen, params.TxAccessListAddressGas)
    if overflow {
        return IntrinsicGasCalcResult{}, true
    }
    result.RegularGas, overflow = math.SafeAdd(result.RegularGas, product)
    if overflow {
        return IntrinsicGasCalcResult{}, true
    }

    product, overflow = math.SafeMul(args.StorageKeysLen, params.TxAccessListStorageKeyGas)
    if overflow {
        return IntrinsicGasCalcResult{}, true
    }
    result.RegularGas, overflow = math.SafeAdd(result.RegularGas, product)
    if overflow {
        return IntrinsicGasCalcResult{}, true
    }
}
```

Unlike geth, erigon uses explicit `math.SafeMul` /
`math.SafeAdd` overflow checks at every step. ✓ H1, H2, H3, H4.

### revm

Constants at `crates/context/interface/src/cfg/gas.rs:244, 246`:

```rust
pub const ACCESS_LIST_ADDRESS:     u64 = 2400;
// …
pub const ACCESS_LIST_STORAGE_KEY: u64 = 1900;
```

Wired into the gas-params table at
`crates/context/interface/src/cfg/gas_params.rs:277-279`:

```rust
table[GasId::tx_access_list_address_cost().as_usize()] = gas::ACCESS_LIST_ADDRESS;
table[GasId::tx_access_list_storage_key_cost().as_usize()] =
    gas::ACCESS_LIST_STORAGE_KEY;
```

Doc-comment example at `gas_params.rs:804`:

```rust
// assert_eq!(cost, 2 * 2400 + 5 * 1900); // 2 * ACCESS_LIST_ADDRESS + 5 * ACCESS_LIST_STORAGE_KEY
```

The access-list iteration sums `2400 · addresses + 1900 · keys`
through the gas-params table accessor. ✓ H1, H2, H3, H4.

### ethrex

Constants at `crates/vm/levm/src/gas_cost.rs:185-186`:

```rust
pub const ACCESS_LIST_STORAGE_KEY_COST: u64 = 1900;
pub const ACCESS_LIST_ADDRESS_COST:     u64 = 2400;
```

Iteration at `crates/vm/levm/src/utils.rs:489-502`:

```rust
// Access List Cost
let mut access_lists_cost: u64 = 0;
for (_, keys) in self.tx.access_list() {
    access_lists_cost = access_lists_cost
        .checked_add(ACCESS_LIST_ADDRESS_COST)
        .ok_or(OutOfGas)?;
    for _ in keys {
        access_lists_cost = access_lists_cost
            .checked_add(ACCESS_LIST_STORAGE_KEY_COST)
            .ok_or(OutOfGas)?;
    }
}

regular_gas = regular_gas.checked_add(access_lists_cost).ok_or(OutOfGas)?;
```

Unrolled per-address and per-key with `checked_add` overflow
checks. Functionally equivalent to `2400 · addresses + 1900 · keys`
but iteration-based. ✓ H1, H2, H3, H4.

### nethermind

Constants at `Nethermind.Core/GasCostOf.cs:65-66`:

```csharp
public const long AccessAccountListEntry = 2400; // eip-2930
public const long AccessStorageListEntry = 1900; // eip-2930
```

Formula at `Nethermind.Evm/GasPolicy/IGasPolicy.cs:396-410`
(`AccessListCost`):

```csharp
public static long AccessListCost(Transaction transaction, IReleaseSpec spec, long floorTokensInAccessList)
{
    AccessList? accessList = transaction.AccessList;
    if (accessList is null) return 0;

    if (!spec.UseTxAccessLists)
    {
        ThrowInvalidDataException(spec);
    }

    (int addressesCount, int storageKeysCount) = accessList.Count;
    return addressesCount * GasCostOf.AccessAccountListEntry
        + storageKeysCount * GasCostOf.AccessStorageListEntry
        + spec.GasCosts.TotalCostFloorPerToken * floorTokensInAccessList;
}
```

Note nethermind's API folds the **EIP-7623 floor token
contribution from the access-list bytes** (`floorTokensInAccessList ·
TotalCostFloorPerToken`) into the same return value. This is a
nethermind-specific convenience — the EIP-2930 charge proper is
still `addresses · 2400 + storageKeys · 1900`; the EIP-7623 floor
contribution is computed independently from the access-list RLP
bytes (cross-cut with item #93). The arithmetic is correct: the
two charges sum into the intrinsic gas, just inside one helper
rather than two. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | `ACCESS_LIST_ADDRESS_COST` | `ACCESS_LIST_STORAGE_KEY_COST` | Where charged | Iteration | Overflow check |
|---|---|---|---|---|---|
| geth       | 2400 (`TxAccessListAddressGas`)         | 1900 (`TxAccessListStorageKeyGas`)         | intrinsic at `state_transition.go:109-112` | flat: `len * 2400 + StorageKeys() * 1900` | none (uint64 wide enough for canonical inputs) |
| besu       | 2400 (`ACCESS_LIST_ADDRESS_COST`)       | 1900 (`ACCESS_LIST_STORAGE_COST`)          | intrinsic via `accessListGasCost` (`BerlinGasCalculator.java:87-90`) | helper takes pre-counted `(addresses, storageSlots)` | type-checked `long` arithmetic |
| erigon     | 2400 (`TxAccessListAddressGas`)         | 1900 (`TxAccessListStorageKeyGas`)         | intrinsic at `intrinsic_gas.go:129-147` | flat: pre-counted lengths × constants | explicit `math.SafeMul` / `SafeAdd` |
| revm       | 2400 (`ACCESS_LIST_ADDRESS`)            | 1900 (`ACCESS_LIST_STORAGE_KEY`)           | intrinsic via gas-params table | gas-params table sum | U64 with checked arithmetic |
| ethrex     | 2400 (`ACCESS_LIST_ADDRESS_COST`)       | 1900 (`ACCESS_LIST_STORAGE_KEY_COST`)      | intrinsic at `utils.rs:489-502` | nested per-address/per-key loop | `checked_add` returning `OutOfGas` |
| nethermind | 2400 (`AccessAccountListEntry`)         | 1900 (`AccessStorageListEntry`)            | intrinsic via `IGasPolicy.AccessListCost` | flat: pre-counted `(addresses, storageKeys)` (folds EIP-7623 floor) | `long` arithmetic |

All six byte-equivalent on the constants and the per-address +
per-key formula. The iteration pattern varies (flat
pre-count × constant vs nested loop) but produces the same total.

### Cross-cuts

- **Item #93 (EIP-7623 floor cost on type-4 calldata)**: the
  EIP-7623 floor is computed from calldata tokens; access-list
  bytes contribute *as RLP-encoded tx data* to the floor token
  count, not via the EIP-2930 address+storage charges. nethermind
  folds both into one `AccessListCost` helper (line 409); the
  other five compute them separately. Algebraic outcome is
  identical — both audits independently confirmed.
- **Item #133 (EIP-7702 PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST)**:
  type-4 txs charge access-list intrinsic (this audit) **plus**
  `PER_EMPTY_ACCOUNT_COST · len(authList)` (item #133). The two
  charges are independent; the access list pre-warms addresses
  via EIP-2929, the auth list pre-warms authorities via EIP-7702
  step 4 (item #135). No interaction.
- **Item #135 (EIP-7702 authority warming)**: type-4 txs warm
  access-list addresses **at intrinsic-gas time** (via this
  audit's mechanism) **and** warm auth-list authorities **at
  step-4 of auth-list processing** (via item #135's mechanism).
  Independent paths.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — type-2 tx with 1 address + 5 keys)*.
  - **Pre-state:** Sender with sufficient balance; type-2 tx
    skeleton.
  - **Trigger:** Tx access list `[(addr, [k1, k2, k3, k4, k5])]`.
  - **Per-client expected outcome:** Intrinsic adder = `2400 + 5 ·
    1900 = 11 900`. All six clients produce identical intrinsic
    gas.
  - **Divergence claim:** none expected.

- **F1.2** *(type-3 tx with 10 addresses × 50 keys total)*.
  Intrinsic adder = `10 · 2400 + 50 · 1900 = 24 000 + 95 000 =
  119 000`. All six.

- **F1.3** *(type-1 tx with empty access list `[]`)*. Intrinsic
  adder = 0. All six.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — large access list)*.
  - **Pre-state:** Sender with large balance.
  - **Trigger:** Type-2 tx with 1000 addresses × 100 storage
    keys each (= 100 000 total keys).
  - **Per-client expected outcome:** Intrinsic adder = `1000 ·
    2400 + 100 000 · 1900 = 2 400 000 + 190 000 000 = 192 400 000`
    gas — well within u64 / `long`. All six accept.
  - **Divergence claim:** none expected.

- **F2.2** *(type-1 tx with one address, zero keys)*. Adder =
  `2400 + 0 = 2400`. All six. Edge case: an address with no keys
  still costs the per-address constant.

- **F2.3** *(type-1 tx with same address listed twice with
  different keys)*. Per spec, both entries count — there's no
  deduplication at intrinsic-gas time. Each `(address, keys)`
  tuple pays `2400 + 1900 · len(keys)`. The duplicated address
  is double-warmed (idempotent in the EIP-2929 access set, so the
  second warming is a no-op for execution-time gas).

### F3 — Cross-tx-type parity

- **F3.1** *(same access list across type-1 / 2 / 3 / 4)*. Build
  an identical access list and submit it in each typed tx
  variant. The EIP-2930 intrinsic adder is identical across all
  four types — the type byte changes but the access-list cost
  does not. All six clients produce the same EIP-2930 charge for
  the same access list across all four typed variants.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients carry
byte-identical EIP-2930 constants (2400 / 1900) and apply the
formula `2400 · addresses + 1900 · storage_keys` at the
intrinsic-gas step. The iteration shape varies (flat pre-counted
lengths × constants vs nested loop with `checked_add`) but the
total is identical.

EIP-2930 has been mainnet-active since Berlin (April 2021, ~4
years before the Prague target), so this is a mature subsystem
with widely-shared test vectors. nethermind folds the EIP-7623
floor-token contribution from access-list bytes into the same
`AccessListCost` helper — a cosmetic packaging difference, not a
divergence; the underlying EIP-2930 and EIP-7623 charges remain
algebraically separate.

Cross-cuts with #93 (EIP-7623 floor), #133 (EIP-7702 auth-list
gas), and #135 (authority warming) confirm that the EIP-2930
access-list cost composes cleanly with the other Prague-active
intrinsic-gas additions. No code changes warranted. F1.1 (1
address + 5 keys, 11 900 gas) gives the simplest cross-client
verification target; F2.3 (duplicate address with different keys)
exercises the no-deduplication-at-intrinsic-time rule.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_access_list_gas.go`.
The probe drives geth's live `params.TxAccessListAddressGas`,
`params.TxAccessListStorageKeyGas`, `types.AccessList.StorageKeys`,
and `core.IntrinsicGas` across boundary access-list shapes:

```
$ cd vendor/go-ethereum && go run \
    ../../items/137/probe/check_access_list_gas.go

[H1, H2] TxAccessListAddressGas=2400; TxAccessListStorageKeyGas=1900

[F1.3] empty access list → 0 adder (= 21000 TxGas only)
[F1.1 priority] 1 address + 5 keys → +11_900 (= 1×2400 + 5×1900)
[F1.2] 10 addresses × 5 keys → +119_000 (= 24_000 + 95_000)
[F2.2] 1 address + 0 keys → +2400 (per-address always charged)
[F2.3 priority] same address twice (no dedup) → 2 addresses charged
[F2.1 priority] 1000 addresses × 100 keys = 100_000 keys
                → +192_400_000 (= 2_400_000 + 190_000_000)

[H4 deltas]
  Δ(add 1 key)  = 1900
  Δ(add 1 addr) = 2400

[F3.1] IntrinsicGas is tx-type-agnostic (same access list →
       same gas regardless of wrapping type)

[identity] empty list and nil list both = 21000 (baseline)
[arithmetic] address cost - storage cost = 500

Done. Checks: 23  Failures: 0
```

Notable structural witnesses:

  * **H1 + H2 constants** verified directly against geth's
    `params` package: `TxAccessListAddressGas = 2400`,
    `TxAccessListStorageKeyGas = 1900`. Drift in either
    constant breaks the probe immediately.
  * **F1.1 priority anchor** (1 address + 5 keys → 11_900):
    canonical example matches the audit's spec-example
    formula exactly.
  * **F1.2 anchor** (10 addresses × 5 keys = 119_000):
    multi-row scaling verified.
  * **F2.1 stress** (1000 addresses × 100 keys = 192_400_000
    gas): no-overflow for large access lists; uint64 arithmetic
    handles canonical inputs without saturation.
  * **F2.2 per-address-always-charged**: 1 address with 0
    keys still costs 2400 — confirms the `(address, [])`
    entry is not free.
  * **F2.3 priority no-dedup**: same address listed twice
    with different keys is charged twice (2 × 2400 + 5 ×
    1900 = 14_300 adder). Empirically anchors the
    no-deduplication-at-intrinsic-time rule. The dedup
    happens only at EIP-2929 access-set semantics
    (idempotent re-warming), not at the gas charge.
  * **H4 delta verification**: `Δ(adding 1 key) = 1900` and
    `Δ(adding 1 address) = 2400` empirically witness the
    per-component contributions.
  * **`AccessList.StorageKeys()` flattening verified** at
    every shape: 0, 5, 50, 100_000.
  * **F3.1 tx-type agnosticism**: `IntrinsicGas` signature
    has no tx-type parameter — same access list →
    same gas regardless of which typed wrapper carries it.
  * **Identity**: nil and empty access lists both give
    21000 = TxGas baseline.
  * **Arithmetic identity**: `address_cost − storage_key_cost
    = 500` (a known cross-fork constant).

The probe drives live geth symbols:
`params.TxAccessListAddressGas`,
`params.TxAccessListStorageKeyGas`, `params.TxGas`,
`types.AccessList`, `types.AccessTuple`,
`types.AccessList.StorageKeys`, `core.IntrinsicGas`,
`common.HexToAddress`, `common.BigToAddress`. Drift in any
of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 23 corner cases including the no-dedup F2.3
anchor and the 1000×100 stress test. The other five
clients are source-code-reviewed via the cross-reference
table for constants, formula, and iteration shape.

EIP-2930 has been mainnet-active since Berlin (April 2021),
so this is a mature subsystem with widely-shared test
vectors. The "uniform across all six clients" pattern
matches the BLS12-381 (#94/#98/#129–#132), sigHash
(#119/#126/#128), and EIP-3860 (#134) audit families.
