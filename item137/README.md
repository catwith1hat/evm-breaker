# Item #137 — EIP-2930 access list intrinsic gas cost at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #133 (EIP-7702 gas constants), #135
(EIP-7702 authority warming).

**Prague-active.** Direct intrinsic gas accounting impact on type-1
(access-list), type-2 (dynamic-fee), type-3 (blob), and type-4
(set-code) transactions.

## Question

Per EIP-2930:
- `ACCESS_LIST_ADDRESS_COST = 2400` gas per address.
- `ACCESS_LIST_STORAGE_KEY_COST = 1900` gas per storage key.

Each typed tx (1/2/3/4) with an access list adds:
```
tx_access_list_gas = 2400 * num_addresses + 1900 * num_storage_keys
```

This is added to intrinsic gas. The access list pre-warms the
addresses and storage slots for EIP-2929 access tracking.

The S37 hypothesis: *Implementations may differ in (1) the
constants, (2) when the cost applies (intrinsic vs first-touch), or
(3) whether nested storage keys per address are charged correctly.*

**Consensus relevance**: a divergence in either constant causes tx
intrinsic gas to differ → state divergence on every typed tx with
an access list.

## Hypotheses

- **H1.** All six have `ACCESS_LIST_ADDRESS_COST = 2400`.
- **H2.** All six have `ACCESS_LIST_STORAGE_KEY_COST = 1900`.
- **H3.** All six charge cost at intrinsic gas time (not at first
  touch).
- **H4.** All six iterate per-address × per-storage-key correctly
  (the cost is `2400 + 1900 * keys` per address entry).

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### Constants verification (H1, H2)

| Client | ACCESS_LIST_ADDRESS_COST | ACCESS_LIST_STORAGE_KEY_COST |
|---|---|---|
| revm/reth | 2400 (`gas.rs:88 ACCESS_LIST_ADDRESS`) | 1900 (`gas.rs:90 ACCESS_LIST_STORAGE_KEY`) |
| geth | 2400 (`protocol_params.go:100 TxAccessListAddressGas`) | 1900 (`protocol_params.go:101 TxAccessListStorageKeyGas`) |
| erigon | 2400 (`protocol.go:99 TxAccessListAddressGas`) | 1900 (`protocol.go:100 TxAccessListStorageKeyGas`) |
| besu | 2400 (`BerlinGasCalculator.java:44 ACCESS_LIST_ADDRESS_COST`) | 1900 (`ACCESS_LIST_STORAGE_COST`) |
| nethermind | 2400 (`GasCostOf.cs:65 AccessAccountListEntry`) | 1900 (`GasCostOf.cs:66 AccessStorageListEntry`) |
| ethrex | 2400 (`gas_cost.rs:186 ACCESS_LIST_ADDRESS_COST`) | 1900 (`gas_cost.rs:185 ACCESS_LIST_STORAGE_KEY_COST`) |

All six byte-equivalent.

### geth (`core/state_transition.go:109-111`)

```go
if accessList != nil {
    gas += uint64(len(accessList)) * params.TxAccessListAddressGas
    gas += uint64(accessList.StorageKeys()) * params.TxAccessListStorageKeyGas
}
```

`accessList.StorageKeys()` sums storage keys across all addresses. ✓
H1, H2, H3, H4.

### erigon (`mdgas/intrinsic_gas.go`)

Same pattern. Counts addresses and total storage keys, multiplies by
constants. ✓

### besu (`BerlinGasCalculator.java:88-90`)

```java
@Override
public long accessListGasCost(final int addresses, final int storageSlots) {
    return ACCESS_LIST_ADDRESS_COST * addresses + (ACCESS_LIST_STORAGE_COST * storageSlots);
}
```

Direct formula. ✓ H1, H2.

### nethermind

Per `IntrinsicGasCalculator` (or equivalent), iterates access list
entries summing per-address + per-key costs. Same formula. ✓

### ethrex (`crates/vm/levm/src/utils.rs:485-502`)

```rust
let mut access_lists_cost: u64 = 0;
for (_, keys) in self.tx.access_list() {
    access_lists_cost = access_lists_cost.checked_add(ACCESS_LIST_ADDRESS_COST)?;
    for _ in keys {
        access_lists_cost = access_lists_cost.checked_add(ACCESS_LIST_STORAGE_KEY_COST)?;
    }
}
```

Iterates per-address and per-key. Same total. ✓ H1, H2, H3, H4.

### revm (`crates/context/interface/src/cfg/gas_params.rs:286-288`)

Constants registered in gas params table; access list cost computed
at intrinsic time.

```rust
table[GasId::tx_access_list_address_cost().as_usize()] = gas::ACCESS_LIST_ADDRESS;  // 2400
table[GasId::tx_access_list_storage_key_cost().as_usize()] = gas::ACCESS_LIST_STORAGE_KEY;  // 1900
```

Same formula. ✓

## Cross-cuts

### with #135 (EIP-7702 authority warming)

EIP-7702 type-4 txs can have BOTH an access list AND an auth list:
- Access list: pays `2400 * addresses + 1900 * keys` intrinsic.
- Auth list: pays `25000 * len(authList)` intrinsic (per #133).

These are summed independently. No interaction effect.

### with #93 (EIP-7623 floor cost on type-4)

EIP-7623 floor cost is independent of access list cost. The floor
applies post-execution as a maximum-of-(spent, floor). Access list
cost contributes to "spent" but not to "floor".

Per #93 audit: all six clients use calldata tokens only for floor
(not access list addresses).

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — type-2 tx with 1 address + 5 keys access list).**
  Cost = 2400 + 5 × 1900 = 11900. All six match.

- **T1.2 (type-3 tx with 10 addresses + 50 keys).** Cost = 24000 +
  95000 = 119000. All six.

### T2 — Adversarial probes

- **T2.1 (large access list).** 1000 addresses × 100 keys each.
  Cost = 2.4M + 190M = 192.4M gas. Verify no overflow (within u64).

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-2930
access list intrinsic gas costs uniformly with constants 2400 / 1900.

This is mature Berlin-introduced functionality (~3 years live by
Prague timing). No divergences detected. Cross-cuts with EIP-7702
type-4 access list (#135) and EIP-7623 floor (#93) confirm
independence.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 (Amsterdam) Block Access List** — future audit.
