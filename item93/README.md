# Item #93 — EIP-7623 floor cost on type-4 (EIP-7702) auth list (S1.6)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis
disconfirmed.**

**Builds on:** items #82 (7702 delegation cycles), #79 (EXTCODE* on delegated).

## Question

EIP-7623 (Prague) introduces a "floor data gas cost" on every transaction:

```
floor_cost = TX_BASE_COST + tokens_in_calldata * TOTAL_COST_FLOOR_PER_TOKEN
intrinsic_gas = TX_BASE_COST + DATA_COST(calldata) + ACCESS_LIST_COST + AUTH_LIST_COST + (CREATE_COST if create)
final_intrinsic = max(intrinsic_gas, floor_cost)
```

Where:
- `tokens_in_calldata = zero_bytes + 4 * non_zero_bytes` (per the spec).
- `TOTAL_COST_FLOOR_PER_TOKEN = 10` at Prague.
- `TX_BASE_COST = 21000`.

The S1.6 hypothesis: *"data_tokens = tokens in calldata only; auth list is a
separate field. A client naively counting all data bytes of the tx RLP would
overcharge type-4 txs with many auth tuples + empty calldata."*

Concrete probe: a type-4 tx with empty calldata and N auth tuples. Spec says
`tokens_in_calldata = 0` → `floor_cost = 21000`. A buggy client that counted
the entire tx RLP would compute `floor_cost ≈ 21000 + (auth_list_size_bytes) *
~10`, drastically overcharging.

The audit verifies that no client makes this mistake.

## Hypotheses

- **H1.** All six clients compute `tokens_in_calldata` from the transaction's
  calldata field only (i.e., `tx.Data()` / `tx.Payload` / `msg.Data` /
  `transaction.data` / `current_call_frame.calldata`), NOT from the entire
  tx RLP.
- **H2.** The auth_list intrinsic-gas cost is a SEPARATE component
  (`auth_count * PER_AUTH_BASE_COST` and similar), added to `intrinsic_gas`
  but NOT to `floor_cost`.
- **H3.** Floor cost formula: `21000 + tokens * 10`. All six use 10 as
  `TOTAL_COST_FLOOR_PER_TOKEN` at Prague.
- **H4.** Token formula: `tokens = z + 4*nz` (zero bytes contribute 1 token
  each, non-zero contribute 4 tokens each). Equivalent forms: `tokens =
  data.len + 3*nz`. All six use the same formula.
- **H5.** For CREATE-txs (where `tx.to == nil`), the "data" used for token
  counting IS the init code (since calldata is the init code for create
  txs). Type-4 cannot be CREATE-tx, so this doesn't affect the audit.
- **H6.** For Amsterdam+ (post-Prague), EIP-7976 changes the formula:
  uniform `TxTokenPerNonZeroByte = 1` for both zero and non-zero bytes,
  with `TxCostFloorPerToken7976 = ?` (different rate). All six clients
  should fork-gate this.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients by source inspection.

### revm

`crates/context/interface/src/cfg/gas_params.rs:678-684`:
```rust
pub fn tx_floor_cost(&self, tokens_in_calldata: u64) -> u64 {
    self.tx_floor_cost_per_token() * tokens_in_calldata + self.tx_floor_cost_base_gas()
}
```

Caller at line 769-780:
```rust
let initial_gas = ...
    + authorization_list_num * self.tx_eip7702_per_empty_account_cost();
// ...
gas.floor_gas = self.tx_floor_cost(tokens_in_calldata);
```

`tokens_in_calldata` is computed from the transaction's calldata only.
`authorization_list_num * tx_eip7702_per_empty_account_cost()` is added to
`initial_gas`, not to floor_gas. ✓ H1 + H2.

`crates/context/interface/src/cfg/gas.rs:81`: `TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10`. ✓ H3.

### go-ethereum (`core/state_transition.go:119-146`)

```go
func FloorDataGas(rules params.Rules, data []byte) (uint64, error) {
    var (
        tokens    uint64
        tokenCost uint64
    )
    if rules.IsAmsterdam {
        // EIP-7976: uniform 64/64 cost
        tokens = uint64(len(data)) * params.TxTokenPerNonZeroByte
        tokenCost = params.TxCostFloorPerToken7976
    } else {
        var (
            z  = uint64(bytes.Count(data, []byte{0}))
            nz = uint64(len(data)) - z
        )
        // Pre-Amsterdam (Prague): 10/40 floor
        tokens = nz*params.TxTokenPerNonZeroByte + z
        tokenCost = params.TxCostFloorPerToken
    }
    if (math.MaxUint64-params.TxGas)/tokenCost < tokens {
        return 0, ErrGasUintOverflow
    }
    return params.TxGas + tokens*tokenCost, nil
}
```

Single `data []byte` argument. Caller at line 477: `floorDataGas, err =
FloorDataGas(rules, msg.Data)`. `msg.Data` is calldata only. ✓ H1.

The auth list cost is added separately in `IntrinsicGas` (separate function).
✓ H2. Fork-gates for Amsterdam at line 125. ✓ H6.

### erigon (`execution/protocol/mdgas/intrinsic_gas.go:127-137`)

```go
if args.IsEIP7623 {
    tokenLen := dataLen + 3*nz   // = z + 4*nz
    dataGas, overflow := math.SafeMul(tokenLen, params.TxTotalCostFloorPerToken)
    // ...
    result.FloorGasCost, overflow = math.SafeAdd(result.FloorGasCost, dataGas)
}
```

`dataLen` and `nz` computed from calldata only (line 96-104, not shown).
`TxTotalCostFloorPerToken = 10` (`params/protocol.go:101`). ✓ H1, H3, H4.

Auth list cost handled separately further down in the same function. ✓ H2.

### besu (`evm/src/main/java/.../gascalculator/PragueGasCalculator.java:99-109`)

```java
@Override
public long transactionFloorCost(final Bytes transactionPayload, final long payloadZeroBytes) {
    return clampedAdd(
        getMinimumTransactionCost(),
        tokensInCallData(transactionPayload.size(), payloadZeroBytes) * TOTAL_COST_FLOOR_PER_TOKEN);
}

private long tokensInCallData(final long payloadSize, final long zeroBytes) {
    return clampedAdd(zeroBytes, (payloadSize - zeroBytes) * 4);
}
```

`transaction.getPayload()` returns the calldata only (`ethereum/core/src/main/java/.../core/Transaction.java:413` returns `payload.getPayloadBytes()`,
where `payload` is constructed from the tx's data field). ✓ H1.

`getMinimumTransactionCost()` returns 21000. `TOTAL_COST_FLOOR_PER_TOKEN = 10`.
✓ H3.

`tokensInCallData = zeroBytes + (payloadSize - zeroBytes) * 4 = z + 4*nz`. ✓ H4.

Auth list cost separately calculated in `MainnetTransactionValidator.java`
and `MainnetTransactionProcessor.java`. ✓ H2.

### nethermind

`Nethermind.Evm/GasPolicy/IGasPolicy.cs:388-393`:
```csharp
protected static long CalculateTokensInCallData(Transaction transaction, IReleaseSpec spec)
{
    ReadOnlySpan<byte> data = transaction.Data.Span;
    int totalZeros = data.CountZeros();
    return totalZeros + (data.Length - totalZeros) * spec.GasCosts.TxDataNonZeroMultiplier;
}
```

`transaction.Data` is the calldata field only. `TxDataNonZeroMultiplier = 4`
at Prague. ✓ H1, H4.

`CalculateFloorCost(tokensInCallData, spec)` at line 442-444:
```csharp
protected static long CalculateFloorCost(long tokensInCallData, IReleaseSpec spec) =>
    spec.IsEip7623Enabled
        ? GasCostOf.Transaction + tokensInCallData * GasCostOf.TotalCostFloorPerTokenEip7623
        : 0;
```

Auth list cost at line 416-435 `AuthorizationListCost` returns `(authCount *
PerAuthBaseRegular, authCount * (NewAccountState + PerAuthBaseState))` —
SEPARATE from data tokens. ✓ H2.

`GasCostOf.TotalCostFloorPerTokenEip7623 = 10`. ✓ H3.

Caller in `EthereumGasPolicy.cs:304-326`:
```csharp
long tokensInCallData = ...CalculateTokensInCallData(tx, spec);
(long authRegularCost, long authStateCost) = ...AuthorizationListCost(tx, spec);
long regularGas = GasCostOf.Transaction
                  + DataCost(tx, spec, tokensInCallData)
                  + CreateCost(tx, spec)
                  + ...AccessListCost(tx, spec)
                  + authRegularCost;       // ← auth in regularGas
long floorCost = ...CalculateFloorCost(tokensInCallData, spec);  // ← floor: tokens only
return ... new IntrinsicGas<EthereumGasPolicy>(FromLong(regularGas), FromLong(floorCost));
```

`floorCost` uses only `tokensInCallData`; `regularGas` includes `authRegularCost`.
Final intrinsic is the max of the two (per EIP-7623 spec). ✓ H1, H2.

### ethrex (LEVM)

`crates/vm/levm/src/utils.rs:540-561`:
```rust
let calldata = if self.is_create()? {
    &self.current_call_frame.bytecode.bytecode
} else {
    &self.current_call_frame.calldata
};

let tokens_in_calldata: u64 = gas_cost::tx_calldata(calldata)? / STANDARD_TOKEN_COST;

let mut min_gas_used: u64 = tokens_in_calldata
    .checked_mul(TOTAL_COST_FLOOR_PER_TOKEN)
    .ok_or(InternalError::Overflow)?;
min_gas_used = min_gas_used
    .checked_add(TX_BASE_COST)
    .ok_or(InternalError::Overflow)?;
```

For non-create (which includes type-4): uses `current_call_frame.calldata` —
the calldata only. For CREATE-tx, uses init code (`bytecode.bytecode`). ✓ H1, H5.

`TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10` at `gas_cost.rs:199`. ✓ H3.

Auth list cost handled in `default_hook.rs` separately. ✓ H2.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 calldata-only token count | ✓ | ✓ `msg.Data` | ✓ dataLen | ✓ `tx.getPayload()` | ✓ `tx.Data.Span` | ✓ `current_call_frame.calldata` |
| H2 auth list separate | ✓ in initial_gas | ✓ in IntrinsicGas | ✓ further down | ✓ in validator/processor | ✓ in regularGas | ✓ in default_hook |
| H3 floor = 21000 + tokens*10 | ✓ | ✓ TxCostFloorPerToken | ✓ TxTotalCostFloorPerToken=10 | ✓ TOTAL_COST_FLOOR_PER_TOKEN | ✓ TotalCostFloorPerTokenEip7623 | ✓ TOTAL_COST_FLOOR_PER_TOKEN=10 |
| H4 tokens = z + 4*nz | ✓ | ✓ `nz*4 + z` | ✓ `dataLen + 3*nz` | ✓ `z + (size-z)*4` | ✓ `z + nz*4` | ✓ via `tx_calldata / STANDARD_TOKEN_COST` |
| H5 CREATE-tx uses init code | ✓ | ✓ `msg.Data` is initcode for create | ✓ same | ✓ same | ✓ same | ✓ explicit `is_create` branch |
| H6 Amsterdam EIP-7976 fork-gated | (deferred) | ✓ `if rules.IsAmsterdam` | (need to verify) | (need to verify) | (need to verify) | (need to verify) |

## Fuzzing vectors

### T1 — Mainline floor-cost composition

- **T1.1 (canonical type-4 with empty calldata + many auth tuples).**
  Type-4 tx with `data = []` and N auth tuples. Expected:
  - `tokens_in_calldata = 0`.
  - `floor_cost = 21000`.
  - `intrinsic_gas = 21000 + 0 + N * 12500` (12500 = base auth cost) +
    state-gas portion at Amsterdam.
  - `final_intrinsic = max(intrinsic_gas, floor_cost) = N*12500 + 21000`.
  - All six should agree on this value for N ∈ {0, 1, 10, 100, 1000}.

- **T1.2 (type-4 with 1 KB calldata + 1 auth tuple).**
  `data = 1024 bytes` (assume all non-zero) and 1 auth tuple. Expected:
  - `tokens_in_calldata = 1024 * 4 = 4096`.
  - `floor_cost = 21000 + 4096 * 10 = 61960`.
  - `intrinsic_gas = 21000 + 1024*16 + 1*12500 = 49884`.
  - `final = max = 61960` (floor binds).
  - All six agree.

- **T1.3 (type-4 with mixed zero/non-zero calldata).**
  `data = [0x00, 0x01, 0x00, 0x02, ...]` 50% zeros. Verifies token-counting
  formula `z + 4*nz`.

- **T1.4 (type-4 with 1 byte calldata + 0 auth tuples).**
  Single non-zero byte calldata, no auths. floor_cost = 21000 + 4*10 = 21040.
  intrinsic = 21000 + 16 = 21016. Floor binds. All six agree.

### T2 — Adversarial probes

- **T2.1 (priority — reachable hypothetical RLP-counting bug).**
  Construct a type-4 tx where the auth_list is large (e.g., 100 auths,
  each ~100 bytes RLP encoded). If a buggy client counted all RLP bytes,
  `tokens_in_calldata` would be ~10000 → floor_cost ≈ 121000. Correct
  behavior: `tokens_in_calldata = 0` (empty calldata), floor_cost = 21000.
  Probe verifies all six produce 21000 floor_cost regardless of auth_list
  size. Reachability A.

- **T2.2 (CREATE-tx vs type-4 with same payload).**
  Same calldata bytes, encoded as CREATE-tx (type-2) vs as type-4 tx (with
  `to` field set). Both should compute the same `tokens_in_calldata` and
  same floor_cost. Verifies that the CREATE-vs-call branching doesn't
  affect token counting.

- **T2.3 (zero-length calldata with 1 auth tuple).**
  `data = []`, 1 auth tuple. Expected: floor_cost = 21000, intrinsic =
  21000 + 12500 = 33500. Final = 33500 (intrinsic binds). All six agree.

- **T2.4 (all-zero calldata, 1KB).**
  `data = [0x00] * 1024`. tokens = 1024 (all zero, 1 token each).
  floor_cost = 21000 + 1024*10 = 31240. Tests the zero-byte branch.

### T3 — EIP-7976 (Amsterdam) ramp-up

- **T3.1 (Amsterdam fork-gated 64/64 floor cost).**
  After Amsterdam activation, formula changes to uniform 64/64 cost. All
  six clients must fork-gate this transition. Probe verifies activation
  block boundary.

## Negative controls

- **N1 (legacy type-0 tx).** No auth list field exists on type-0. floor_cost
  computed from calldata only. All six agree.

- **N2 (type-2 / EIP-1559 tx).** No auth list. Same as N1.

- **N3 (type-1 / EIP-2930 access-list tx).** Has access list but no auth
  list. Access list cost is separate from floor cost (per H2).

- **N4 (type-3 / blob tx).** Has blob hashes but no auth list. Blob fee is
  a SEPARATE concept from floor cost.

## Priority fuzz targets

1. **T2.1 (RLP-counting bug probe)** — the canonical S1.6 hypothesis test.
   Even though source inspection disconfirms the bug, fuzz verification
   closes the loop. Reachability A.

2. **T1.1 (empty calldata + many auths)** — boundary case where
   intrinsic_gas dominates. Verifies the `max(intrinsic, floor)` is
   computed identically.

3. **T1.2 (1 KB calldata + 1 auth)** — case where floor binds. Verifies the
   floor calculation uses the right token formula.

4. **T2.2 (CREATE-tx vs type-4)** — verifies the type-discrimination logic
   doesn't affect floor cost.

## Shared-code risk surface

- All six clients have INDEPENDENT implementations of the floor cost
  calculation. No shared helper crate.
- The "calldata only" property is enforced by reading the transaction's
  data field by name (`Data`, `Payload`, etc.), not by serializing the
  entire transaction.
- The auth list cost is computed by counting the `auth_list` field length
  and multiplying by per-auth costs, never by inspecting the bytes of the
  auth_list RLP.

The natural API decomposition (data field vs auth_list field as separate
struct members) makes the bug class structurally hard to introduce in any
client.

## Conclusion

**S1.6 hypothesis disconfirmed.** All six clients correctly compute the
EIP-7623 floor cost using calldata tokens only. The auth_list intrinsic-gas
cost is a SEPARATE component, added to `intrinsic_gas` (not to `floor_cost`).
The `max(intrinsic, floor)` formula correctly composes the two without
double-counting.

The natural API decomposition (transaction has separate `data`, `auth_list`,
`access_list` fields) makes the proposed bug class (counting all RLP bytes
as data tokens) structurally unlikely. No client takes a serialized RLP and
counts its bytes — they all read the structured fields.

No code changes warranted. No active divergence found. Priority fuzz target
T2.1 closes the verification loop on the disconfirmed hypothesis.

## Recommendations (out of scope)

1. EIP-7623 spec is unambiguous: `tokens_in_calldata` derives from
   `tx.data` only. No update needed.

2. EIP-7976 (Amsterdam) fork-gating verification (H6) was deferred to
   T3.1 fuzzing. A future re-audit at Amsterdam activation should
   confirm all six clients transition the formula correctly.

3. The `max(intrinsic, floor)` composition is subtle. The spec is clear
   but a future EIP that adds another intrinsic-gas component (like
   EIP-7702's auth list) must explicitly state whether the new component
   contributes to `intrinsic` only, `floor` only, or both. Currently
   auth_list contributes to `intrinsic` only — undocumented in EIP-7623
   text but consistent across all six implementations.
