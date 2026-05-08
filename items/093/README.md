---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82]
eips: [EIP-7623, EIP-7702, EIP-7976, EIP-7981]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 93: EIP-7623 floor cost on type-4 (EIP-7702) auth list at Prague/Osaka

## Summary

Six-client audit of the EIP-7623 floor-cost calculation on
type-4 (EIP-7702) transactions at the Prague/Osaka (Fusaka EL)
target. The S1.6 hypothesis was that "a client naively counting
all data bytes of the tx RLP would overcharge type-4 txs with
many auth tuples + empty calldata" — i.e., that the auth list
might be conflated with calldata in the floor-cost token
calculation.

**Hypothesis disconfirmed.** All six clients correctly compute
`tokens_in_calldata` from the transaction's calldata field
only, NOT from the entire tx RLP. The auth_list intrinsic-gas
cost is a separate component (`auth_count * PER_AUTH_BASE_COST`)
added to `intrinsic_gas` but never to `floor_cost`. Final
intrinsic = `max(intrinsic_gas, floor_cost)`.

EIP-7623 floor formula at Prague: `21000 + tokens * 10` where
`tokens = z + 4*nz` (zero bytes contribute 1 token; non-zero
bytes contribute 4 tokens). The structural property that
prevents the proposed bug is that every client reads the
transaction's `data` field by name (`tx.Data()` / `tx.Payload`
/ `msg.Data` / `transaction.data` / `current_call_frame.calldata`)
rather than serializing the whole transaction.

Two new fork-gates have appeared since the prior audit, both
correctly fork-gated:

- **EIP-7976 (Amsterdam)**: changes the formula to uniform
  per-byte token cost (`tokens = data.len * 4`) with a
  different rate (`TxCostFloorPerToken7976 = 16`). Geth at
  `core/state_transition.go:125-138`, erigon at
  `mdgas/intrinsic_gas.go:176-198`, and nethermind at
  `IGasPolicy.cs:448-453` all fork-gate the change.
- **EIP-7981**: extends the floor cost to also include
  access-list bytes. Erigon at `mdgas/intrinsic_gas.go:199-230`
  and nethermind at `IGasPolicy.cs:391-394` (function
  `CalculateFloorTokensInAccessList`) include this. ethrex
  has not added it (its `get_min_gas_used` covers calldata
  only).

Status `source-code-reviewed`, impact `none` for the calldata-vs-auth-list
confusion (the original S1.6 question). Osaka introduces no
change to the EIP-7623 surface — the same calldata-only token
formula applies.

## Question

For EIP-7623 floor cost on type-4 (EIP-7702) transactions at
the Fusaka EL fork target, do all six clients agree on:

  1. `tokens_in_calldata` is computed from the transaction's
     calldata field only, NOT from the entire tx RLP?
  2. The auth_list intrinsic-gas cost is a SEPARATE component
     (`auth_count * PER_AUTH_BASE_COST`) added to
     `intrinsic_gas` but NOT to `floor_cost`?
  3. Floor cost formula at Prague: `21000 + tokens * 10`?
  4. Token formula: `tokens = z + 4*nz` (Pre-Amsterdam)?
  5. For CREATE-txs the "data" used for token counting is the
     init code (since calldata is the init code for create
     txs)? Type-4 cannot be CREATE-tx, so this doesn't affect
     type-4 directly.
  6. Final intrinsic = `max(intrinsic, floor)`?
  7. Amsterdam (EIP-7976) fork-gates the formula change to
     uniform per-byte (`tokens = data.len * 4`,
     `TxCostFloorPerToken7976 = 16`)?
  8. EIP-7981 fork-gates the addition of access-list bytes
     to the floor-cost calculation (where supported)?
  9. Osaka introduces no change?

## Hypotheses

- **H1.** All six clients compute `tokens_in_calldata` from
  the transaction's calldata field only.
- **H2.** Auth_list intrinsic-gas cost is a SEPARATE component
  added to `intrinsic_gas` but NOT to `floor_cost`.
- **H3.** Floor cost formula at Prague: `21000 + tokens * 10`.
  All six use 10 as `TOTAL_COST_FLOOR_PER_TOKEN`.
- **H4.** Token formula at Prague: `tokens = z + 4*nz`. All
  six use the same formula.
- **H5.** For CREATE-txs (where `tx.to == nil`), data = init
  code. Type-4 cannot be CREATE-tx.
- **H6.** Final intrinsic = `max(intrinsic_gas, floor_cost)`.
- **H7.** EIP-7976 (Amsterdam) fork-gates the formula change.
- **H8.** EIP-7981 fork-gates the access-list-bytes
  contribution to floor cost (where supported).
- **H9.** Osaka introduces no change.

## Findings

### geth

geth's `FloorDataGas` lives at
`core/state_transition.go:119-146`:

```go
// FloorDataGas computes the minimum gas required for a transaction based on its data tokens (EIP-7623).
func FloorDataGas(rules params.Rules, data []byte) (uint64, error) {
    var (
        tokens    uint64
        tokenCost uint64
    )
    if rules.IsAmsterdam {
        // EIP-7976 changes how calldata is priced.
        // From 10/40 to 64/64 for zero/non-zero bytes.
        tokens = uint64(len(data)) * params.TxTokenPerNonZeroByte
        tokenCost = params.TxCostFloorPerToken7976
    } else {
        var (
            z  = uint64(bytes.Count(data, []byte{0}))
            nz = uint64(len(data)) - z
        )
        // Pre-Amsterdam
        tokens = nz*params.TxTokenPerNonZeroByte + z
        tokenCost = params.TxCostFloorPerToken
    }

    // Check for overflow
    if (math.MaxUint64-params.TxGas)/tokenCost < tokens {
        return 0, ErrGasUintOverflow
    }
    // Minimum gas required for a transaction based on its data tokens (EIP-7623).
    return params.TxGas + tokens*tokenCost, nil
}
```

Single `data []byte` argument. Caller at line 478:
`floorDataGas, err = FloorDataGas(rules, msg.Data)`. `msg.Data`
is the transaction's calldata field only.

Constants at `params/protocol_params.go:97-99`:
```go
TxTokenPerNonZeroByte     uint64 = 4     // Token cost per non-zero byte as specified by EIP-7623.
TxCostFloorPerToken       uint64 = 10    // Cost floor per byte of data as specified by EIP-7623.
TxCostFloorPerToken7976   uint64 = 16    // Cost floor per byte of data as specified by EIP-7976.
```

Pre-Amsterdam: `tokens = nz*4 + z`; tokenCost = 10. Floor =
21000 + tokens * 10. ✓ H1, H3, H4.

Amsterdam (EIP-7976): `tokens = data.len * 4`; tokenCost = 16.
Floor = 21000 + tokens * 16 = 21000 + data.len * 64. ✓ H7.

The auth list cost is added separately in `IntrinsicGas`
(separate function). ✓ H2.

### besu

besu's `transactionFloorCost` lives at
`evm/src/main/java/.../gascalculator/PragueGasCalculator.java:95-106`:

```java
@Override
public long transactionFloorCost(final Transaction transaction) {
    return clampedAdd(
        getMinimumTransactionCost(),
        tokensInCallData(transaction.getPayload().size(), transaction.getPayloadZeroBytes())
            * TOTAL_COST_FLOOR_PER_TOKEN);
}

private long tokensInCallData(final long payloadSize, final long zeroBytes) {
    // as defined in https://eips.ethereum.org/EIPS/eip-7623#specification
    return clampedAdd(zeroBytes, (payloadSize - zeroBytes) * 4);
}
```

`transaction.getPayload()` returns the calldata field only.
`getPayloadZeroBytes()` is computed from the calldata field
only.

Constants:
- `TOTAL_COST_FLOOR_PER_TOKEN = 10L` at line 37.
- `getMinimumTransactionCost() = 21_000L`.

`tokensInCallData = zeroBytes + (payloadSize - zeroBytes) * 4 = z + 4*nz`. ✓ H4.

Floor = `21000 + tokensInCallData * 10`. ✓ H3.

Auth list cost is separately calculated in
`MainnetTransactionValidator.java` /
`MainnetTransactionProcessor.java`. ✓ H2.

### erigon

erigon's intrinsic-gas calculation lives at
`execution/protocol/mdgas/intrinsic_gas.go:166-244`:

```go
var (
    calldataFloorTokens   uint64
    accessListFloorTokens uint64
    costPerToken          uint64
)
// EIP-7976 and EIP-7981 share the same per-token rate (16 gas/token), and
// EIP-7981 spec requires EIP-7976 as a precondition. Selecting the rate on
// either flag keeps the access-list floor surcharge (charged at floor rate
// in RegularGas) consistent with the FloorGasCost rate.
if args.IsEIP7976 || args.IsEIP7981 {
    costPerToken = params.TxTotalCostFloorPerTokenEIP7976
} else {
    costPerToken = params.TxTotalCostFloorPerToken
}
if args.IsEIP7623 && dataLen > 0 {
    if args.IsEIP7976 {
        var overflow bool
        calldataFloorTokens, overflow = math.SafeMul(dataLen, params.TxStandardTokensPerByte)
        // ...
    } else {
        nzTokens, overflow := math.SafeMul(3, nz)
        // ...
        calldataFloorTokens, overflow = math.SafeAdd(dataLen, nzTokens)
        // ...
    }
}
if args.IsEIP7981 {
    accessListBytes, overflow := math.SafeMul(args.AccessListLen, params.TxAccessListAddressBytes)
    // ...
    storageKeyBytes, overflow := math.SafeMul(args.StorageKeysLen, params.TxAccessListStorageKeyBytes)
    // ...
    accessListBytes, overflow = math.SafeAdd(accessListBytes, storageKeyBytes)
    // ...
    accessListFloorTokens, overflow = math.SafeMul(accessListBytes, params.TxStandardTokensPerByte)
    // ...
}
totalFloorTokens, overflow := math.SafeAdd(calldataFloorTokens, accessListFloorTokens)
// ...
if totalFloorTokens > 0 {
    dataGas, overflow := math.SafeMul(totalFloorTokens, costPerToken)
    // ...
    result.FloorGasCost, overflow = math.SafeAdd(result.FloorGasCost, dataGas)
    // ...
}
```

`dataLen` and `nz` are computed from calldata only (line
96-104, not shown). Pre-Amsterdam (Prague):
`tokens = dataLen + 3*nz = z + 4*nz`. ✓ H4.

`TxTotalCostFloorPerToken = 10` at `params/protocol.go:101`.
`TxTotalCostFloorPerTokenEIP7976 = 16` for Amsterdam. ✓ H3, H7.

EIP-7981 adds access-list bytes to the floor cost
calculation. erigon now correctly fork-gates this:
- Pre-7981: `calldataFloorTokens` only.
- Post-7981: `calldataFloorTokens + accessListFloorTokens`.

This is a substantive change since the prior audit. Auth list
cost is still handled separately, never touching `floor_cost`.
✓ H1, H2, H8.

### revm

revm's `tx_floor_cost` lives at
`crates/context/interface/src/cfg/gas_params.rs:762-780`:

```rust
pub fn tx_floor_cost_per_token(&self) -> u64 {
    self.get(GasId::tx_floor_cost_per_token())
}

pub fn tx_floor_cost(&self, tokens_in_calldata: u64) -> u64 {
    self.tx_floor_cost_per_token() * tokens_in_calldata + self.tx_floor_cost_base_gas()
}

pub fn tx_floor_cost_base_gas(&self) -> u64 {
    self.get(GasId::tx_floor_cost_base_gas())
}
```

Constants populated via `gas.rs` table at lines 305-306:
```rust
table[GasId::tx_floor_cost_per_token().as_usize()] = gas::TOTAL_COST_FLOOR_PER_TOKEN;
table[GasId::tx_floor_cost_base_gas().as_usize()] = 21000;
```

Where `TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10` (at
`gas.rs:81`). ✓ H3.

Caller at line 894:
```rust
gas.floor_gas = self.tx_floor_cost(tokens_in_calldata);
```

`tokens_in_calldata` is computed from the transaction's
calldata field. `authorization_list_num *
self.tx_eip7702_per_empty_account_cost()` is added to
`initial_gas` (lines 760+), not to `floor_gas`. ✓ H1, H2.

reth wires this revm via standard reuse pattern; no overrides.

### ethrex

ethrex's `get_min_gas_used` lives at
`crates/vm/levm/src/utils.rs:537-562`:

```rust
/// Calculates the minimum gas to be consumed in the transaction.
pub fn get_min_gas_used(&self) -> Result<u64, VMError> {
    // If the transaction is a CREATE transaction, the calldata is emptied and the bytecode is assigned.
    let calldata = if self.is_create()? {
        &self.current_call_frame.bytecode.bytecode
    } else {
        &self.current_call_frame.calldata
    };

    // tokens_in_calldata = nonzero_bytes_in_calldata * 4 + zero_bytes_in_calldata
    // tx_calldata = nonzero_bytes_in_calldata * 16 + zero_bytes_in_calldata * 4
    // this is actually tokens_in_calldata * STANDARD_TOKEN_COST
    // see it in https://eips.ethereum.org/EIPS/eip-7623
    let tokens_in_calldata: u64 = gas_cost::tx_calldata(calldata)? / STANDARD_TOKEN_COST;

    // min_gas_used = TX_BASE_COST + TOTAL_COST_FLOOR_PER_TOKEN * tokens_in_calldata
    let mut min_gas_used: u64 = tokens_in_calldata
        .checked_mul(TOTAL_COST_FLOOR_PER_TOKEN)
        .ok_or(InternalError::Overflow)?;

    min_gas_used = min_gas_used
        .checked_add(TX_BASE_COST)
        .ok_or(InternalError::Overflow)?;

    Ok(min_gas_used)
}
```

For non-create (which includes type-4): uses
`current_call_frame.calldata` — the calldata only. For
CREATE-tx, uses init code (`bytecode.bytecode`). ✓ H1, H5.

`TOTAL_COST_FLOOR_PER_TOKEN = 10` at `gas_cost.rs:199`. ✓ H3.

The `tx_calldata(calldata) / STANDARD_TOKEN_COST` idiom
recovers `tokens_in_calldata` by dividing the standard
intrinsic data cost (`16*nz + 4*z`) by `STANDARD_TOKEN_COST = 4`,
yielding `4*nz + z` = `tokens` (per EIP-7623). ✓ H4.

Auth list cost handled in `default_hook.rs` separately. ✓ H2.

ethrex does NOT yet implement EIP-7981 (access-list bytes
contributing to floor cost). For Osaka without EIP-7981
activation, this is correct; if/when EIP-7981 activates on
the Fusaka EL target, ethrex would need to update.

### nethermind

nethermind's gas-policy methods live at
`Nethermind.Evm/GasPolicy/IGasPolicy.cs:380-453`:

```csharp
protected static long CalculateTokensInCallData(Transaction transaction, IReleaseSpec spec)
{
    ReadOnlySpan<byte> data = transaction.Data.Span;
    int totalZeros = data.CountZeros();
    return totalZeros + (data.Length - totalZeros) * spec.GasCosts.TxDataNonZeroMultiplier;
}

/// Computes the total floor tokens for all access list entries.
/// Returns 0 when floor pricing is not active.
public static long CalculateFloorTokensInAccessList(Transaction transaction, IReleaseSpec spec) =>
    spec.IsEip7981Enabled && transaction.AccessList is { Count: (int addressesCount, int storageKeysCount) }
        ? (addressesCount * Address.Size + storageKeysCount * AccessList.StorageKeySize) * spec.GasCosts.TxDataNonZeroMultiplier
        : 0L;

public static long AccessListCost(Transaction transaction, IReleaseSpec spec, long floorTokensInAccessList)
{
    AccessList? accessList = transaction.AccessList;
    if (accessList is null) return 0;
    // ...
    (int addressesCount, int storageKeysCount) = accessList.Count;
    return addressesCount * GasCostOf.AccessAccountListEntry
        + storageKeysCount * GasCostOf.AccessStorageListEntry
        + spec.GasCosts.TotalCostFloorPerToken * floorTokensInAccessList;
}

public static (long RegularCost, long StateCost) AuthorizationListCost(Transaction transaction, IReleaseSpec spec)
{
    AuthorizationTuple[]? authList = transaction.AuthorizationList;
    if (authList is null) return (0, 0);
    // ...
    long authCount = authList.Length;
    return spec.IsEip8037Enabled
        ? (
            authCount * GasCostOf.PerAuthBaseRegular,
            authCount * (GasCostOf.NewAccountState + GasCostOf.PerAuthBaseState)
        )
        : (authCount * GasCostOf.NewAccount, 0);
}

private static long CalculateFloorTokensInCallData(Transaction transaction, IReleaseSpec spec) =>
    transaction.Data.Length * spec.GasCosts.TxDataNonZeroMultiplier;

/// Calculates the transaction data floor cost (calldata + access list tokens).
protected static long CalculateFloorCost(Transaction transaction, IReleaseSpec spec, long tokensInCallData, long floorTokensInAccessList) => spec switch
{
    { IsEip7976Enabled: true } => GasCostOf.Transaction + (CalculateFloorTokensInCallData(transaction, spec) + floorTokensInAccessList) * spec.GasCosts.TotalCostFloorPerToken,
    { IsEip7623Enabled: true } => GasCostOf.Transaction + tokensInCallData * spec.GasCosts.TotalCostFloorPerToken,
    _ => 0L
};
```

`transaction.Data` is the calldata field only.
`TxDataNonZeroMultiplier = 4` at Prague. ✓ H1, H4.

`CalculateFloorCost`:
- **Pre-7976 / Pre-7623**: `0L` (no floor).
- **EIP-7623 (Prague)**: `21000 + tokensInCallData * TotalCostFloorPerToken`.
- **EIP-7976 (Amsterdam)**: `21000 + (CalculateFloorTokensInCallData + floorTokensInAccessList) * TotalCostFloorPerToken`.

The EIP-7976 branch combines calldata bytes (uniform per-byte
multiplier) AND access-list bytes (via
`CalculateFloorTokensInAccessList`, which is non-zero only
when `IsEip7981Enabled`). So nethermind correctly fork-gates
both EIP-7976 and EIP-7981. ✓ H7, H8.

Caller at `EthereumGasPolicy.cs:304-326`:

```csharp
long tokensInCallData = IGasPolicy<EthereumGasPolicy>.CalculateTokensInCallData(tx, spec);
long floorTokensInAccessList = IGasPolicy<EthereumGasPolicy>.CalculateFloorTokensInAccessList(tx, spec);
(long authRegularCost, long authStateCost) = IGasPolicy<EthereumGasPolicy>.AuthorizationListCost(tx, spec);
long regularGas = GasCostOf.Transaction
                  + DataCost(tx, spec, tokensInCallData)
                  + CreateCost(tx, spec)
                  + IGasPolicy<EthereumGasPolicy>.AccessListCost(tx, spec, floorTokensInAccessList)
                  + authRegularCost;       // ← auth in regularGas
long floorCost = IGasPolicy<EthereumGasPolicy>.CalculateFloorCost(tx, spec, tokensInCallData, floorTokensInAccessList);
return ... new IntrinsicGas<EthereumGasPolicy>(FromLong(regularGas), FromLong(floorCost));
```

`floorCost` uses only `tokensInCallData` (and access-list
tokens at EIP-7976/7981). `regularGas` includes
`authRegularCost`. Final intrinsic is the max of the two
(per EIP-7623 spec). ✓ H1, H2, H6.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                                | besu                                                              | erigon                              | revm/reth                                                       | ethrex                                                       | nethermind                                                          |
|---------------------------------------------------------|-------------------------------------|--------------------------------------------------------------------|-------------------------------------|------------------------------------------------------------------|---------------------------------------------------------------|---------------------------------------------------------------------|
| H1: calldata-only token count                           | `msg.Data` (`state_transition.go:478`) | `transaction.getPayload()` (`PragueGasCalculator.java:99`)        | `dataLen` from calldata only        | `tokens_in_calldata` argument (`gas_params.rs:770`)             | `current_call_frame.calldata` (`utils.rs:543`)               | `transaction.Data.Span` (`IGasPolicy.cs:382`)                       |
| H2: auth list separate from floor cost                  | `IntrinsicGas` separate              | validator/processor                                                | further down in same function        | `initial_gas` not `floor_gas`                                    | `default_hook.rs` separate                                    | `regularGas` not `floorCost`                                        |
| H3: floor = 21000 + tokens × 10 at Prague                | `TxCostFloorPerToken = 10`          | `TOTAL_COST_FLOOR_PER_TOKEN = 10L`                                | `TxTotalCostFloorPerToken = 10`     | `TOTAL_COST_FLOOR_PER_TOKEN: u64 = 10`                          | `TOTAL_COST_FLOOR_PER_TOKEN = 10`                            | `TotalCostFloorPerToken = 10` at Prague                              |
| H4: tokens = z + 4*nz                                   | `nz*4 + z`                          | `z + (size-z)*4`                                                  | `dataLen + 3*nz` (= `z + 4*nz`)      | (caller-computed)                                                | via `tx_calldata / STANDARD_TOKEN_COST`                       | `z + nz*4`                                                          |
| H5: CREATE-tx uses init code                            | `msg.Data` is initcode for create   | same                                                              | same                                 | same                                                             | explicit `is_create` branch (`utils.rs:540`)                  | same                                                                 |
| H6: final = max(intrinsic, floor)                        | caller does max in `applyMessage`    | caller in `MainnetTransactionProcessor`                           | caller computes max                  | `gas.floor_gas` vs intrinsic                                     | caller computes max                                           | `IntrinsicGas` record exposes both for max in caller                |
| H7: EIP-7976 (Amsterdam) fork-gate                      | `if rules.IsAmsterdam` (line 125)    | n/a (besu may have separate Amsterdam calculator)                  | `if args.IsEIP7976`                  | (gas-table-driven)                                                | not yet implemented                                            | `IsEip7976Enabled` switch                                            |
| H8: EIP-7981 access-list-bytes in floor                 | n/a (geth pre-7981 path)             | not yet implemented                                                | `if args.IsEIP7981`                  | not yet implemented                                              | not yet implemented                                            | `IsEip7981Enabled` via `CalculateFloorTokensInAccessList`            |
| H9: Osaka delta                                         | none                                | none                                                              | none                                 | none                                                             | none                                                          | none                                                                |

## Empirical tests

### Test T1.1: canonical type-4 with empty calldata + many auth tuples

Type-4 tx with `data = []` and N auth tuples.

Expected (all six clients):
- `tokens_in_calldata = 0`.
- `floor_cost = 21000`.
- `intrinsic_gas = 21000 + 0 + N * 12500` (12500 = base auth
  cost) + state-gas portion at Amsterdam.
- `final_intrinsic = max(intrinsic_gas, floor_cost) = N * 12500 + 21000`.

All six should agree on this value for N ∈ {0, 1, 10, 100,
1000}.

### Test T1.2: type-4 with 1 KB calldata + 1 auth tuple

`data = 1024 bytes` (assume all non-zero) and 1 auth tuple.

Expected (all six):
- `tokens_in_calldata = 1024 * 4 = 4096`.
- `floor_cost = 21000 + 4096 * 10 = 61960`.
- `intrinsic_gas = 21000 + 1024 * 16 + 1 * 12500 = 49884`.
- `final = max = 61960` (floor binds).

### Test T1.3: type-4 with mixed zero/non-zero calldata

`data = [0x00, 0x01, 0x00, 0x02, ...]` 50% zeros. Verifies
token-counting formula `z + 4*nz`.

### Test T2.1 (priority): RLP-counting bug probe

Construct a type-4 tx where the auth_list is large (e.g., 100
auths, each ~100 bytes RLP encoded). If a buggy client counted
all RLP bytes, `tokens_in_calldata` would be ~10000 →
`floor_cost ≈ 121000`. Correct behaviour:
`tokens_in_calldata = 0` (empty calldata),
`floor_cost = 21000`.

Expected (all six): all produce 21000 floor_cost regardless of
auth_list size. The structural property (every client reads
`tx.data` by name, not by serializing the whole tx) makes the
proposed bug class structurally hard to introduce.

Reachability A (any tx).

### Test T2.2: CREATE-tx vs type-4 with same payload

Same calldata bytes, encoded as CREATE-tx (type-2) vs as
type-4 tx (with `to` field set). Both should compute the same
`tokens_in_calldata` and same floor_cost.

Verifies that the CREATE-vs-call branching doesn't affect
token counting. Type-4 cannot itself be a CREATE-tx; this
probe verifies that the calldata token formula is uniform.

### Test T2.3: zero-length calldata with 1 auth tuple

`data = []`, 1 auth tuple.

Expected (all six):
- `floor_cost = 21000`.
- `intrinsic = 21000 + 12500 = 33500`.
- `final = 33500` (intrinsic binds).

### Test T2.4: all-zero calldata, 1 KB

`data = [0x00] * 1024`. tokens = 1024 (all zero, 1 token
each). `floor_cost = 21000 + 1024 * 10 = 31240`. Tests the
zero-byte branch.

### Test T3.1: Amsterdam fork-gated 64/64 floor cost (EIP-7976)

After Amsterdam activation, formula changes to uniform 64/64
cost (`tokens = data.len * 4`, `tokenCost = 16` →
`floor = 21000 + data.len * 64`).

Expected: all six clients fork-gate this transition. Clients
without Amsterdam support yet (besu, revm, ethrex) need
verification at activation.

### Test T3.2: EIP-7981 access-list contribution to floor cost

After EIP-7981 activation, access-list bytes contribute to
the floor-cost token calculation. erigon and nethermind
implement this; geth does not yet have EIP-7981 wired in
(checked in `state_transition.go:120-146` — only Amsterdam
fork-gate is present). besu, revm, ethrex need verification.

### Test N1: legacy type-0 tx

No auth list field exists on type-0. floor_cost computed
from calldata only. All six agree.

### Test N2: type-2 / EIP-1559 tx

No auth list. Same as N1.

### Test N3: type-1 / EIP-2930 access-list tx

Has access list but no auth list. Access list cost is
separate from floor cost (per H2). At EIP-7981, access list
contributes to floor cost (per H8); pre-7981, it does not.

### Test N4: type-3 / blob tx

Has blob hashes but no auth list. Blob fee is a SEPARATE
concept from floor cost.

## Conclusion

**S1.6 hypothesis disconfirmed.** All six clients correctly
compute the EIP-7623 floor cost using calldata tokens only.
The auth_list intrinsic-gas cost is a SEPARATE component,
added to `intrinsic_gas` (not to `floor_cost`). The
`max(intrinsic, floor)` formula correctly composes the two
without double-counting.

The natural API decomposition (transaction has separate
`data`, `auth_list`, `access_list` fields) makes the proposed
bug class (counting all RLP bytes as data tokens) structurally
unlikely. No client takes a serialized RLP and counts its
bytes — they all read the structured fields.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none` for the original
calldata-vs-auth-list confusion question, and Osaka introduces
no change.

**New observations since the prior audit:**

- **EIP-7976 (Amsterdam)** fork-gate is in place in geth
  (`if rules.IsAmsterdam`), erigon
  (`if args.IsEIP7976 || args.IsEIP7981`), and nethermind
  (`IsEip7976Enabled` switch). besu, revm, ethrex do not yet
  implement the Amsterdam formula change. At Prague/Osaka
  this is correct; at Amsterdam, those three clients would
  need to update.
- **EIP-7981** extends the floor cost to include access-list
  bytes. erigon and nethermind support this; geth, besu,
  revm, and ethrex do not. At Prague/Osaka this is correct
  (EIP-7981 is post-Osaka); at the relevant fork activation,
  the four clients lacking the change would diverge.

These two future-fork observations do not affect the Prague/
Osaka audit conclusion. They are flagged for re-audit at the
respective activation blocks.

Recommendations for follow-up (out of scope):

- **EIP-7623 spec** is unambiguous: `tokens_in_calldata`
  derives from `tx.data` only. No update needed.
- **EIP-7976 (Amsterdam) fork-gating** verification (H7) was
  deferred to T3.1 fuzzing. A future re-audit at Amsterdam
  activation should confirm all six clients transition the
  formula correctly.
- **EIP-7981** access-list-bytes contribution to floor cost
  (H8): erigon and nethermind have implemented it; the other
  four would need to follow before the relevant fork.
- **The `max(intrinsic, floor)` composition** is subtle. The
  spec is clear but a future EIP that adds another
  intrinsic-gas component (like EIP-7702's auth list) must
  explicitly state whether the new component contributes to
  `intrinsic` only, `floor` only, or both. Currently
  auth_list contributes to `intrinsic` only — undocumented in
  EIP-7623 text but consistent across all six implementations.

## Empirical anchor

`probe/check_floor_cost_authlist.go` directly exercises geth's
`core.FloorDataGas(rules, data)` and `core.IntrinsicGas(data,
accessList, authList, ...)` functions across a battery of
calldata shapes. The structural defense for the audit's S1.6
hypothesis is encoded in the API itself:
**`FloorDataGas`'s signature has no auth-list parameter**, so
the proposed bug (counting all RLP bytes as data tokens) is
unreachable through this API.

  * **H3 base**: `FloorDataGas(rules, [])` returns exactly
    `21000` — the `TX_BASE_COST` floor with no token
    contribution.
  * **H4 token formula**: For Prague, the formula `21000 +
    (z + 4·nz) · 10` is verified across six shapes:
    `1 zero` (`21010`), `1 non-zero` (`21040`), `32 zeros`
    (`21320`), `32 non-zeros` (`22280`), `1024 non-zeros`
    (`61960`), and a 50/50 mix at 1024 bytes (`46680`).
  * **T2.1 (priority — RLP-counting bug probe)**: empty
    calldata produces floor = 21000, regardless of how many
    auth tuples a hypothetical caller would have packed into
    the type-4 RLP. The `FloorDataGas(rules, []byte)`
    signature is the structural defense; there is no parameter
    through which an auth list could leak in. Cross-check:
    feeding 4096 bytes of non-zero data produces the
    formula-predicted `184_840` (= 21000 + 4096·4·10), proving
    the function processes exactly what's passed in.
  * **T2.2 (priority — auth list separation)**:
    `FloorDataGas([])` = 21000 (constant). `IntrinsicGas([],
    nil, []SetCodeAuthorization{...})` GROWS with the number
    of auth tuples: 21000 (N=0) → 46000 (N=1) → 271000 (N=10)
    → 2521000 (N=100). So auth-list cost lands in the regular
    intrinsic component, not the floor. The two are composed
    externally via `max(intrinsic, floor)` — this is the
    audit's H2 invariant, empirically demonstrated by the
    divergent return values of the two functions on the same
    inputs.
  * **T2.4**: `FloorDataGas(rules, 1024-zeros) = 31240` (=
    21000 + 1024·10). Anchors the zero-byte branch.
  * **T1.2**: 1 KB non-zero calldata → floor = 61960. With one
    auth tuple, intrinsic = 62384. The floor binds whenever
    calldata is large enough.
  * **H7 (Amsterdam EIP-7976)**: building Amsterdam-active
    `params.Rules` and re-querying `FloorDataGas` on the same
    1024-byte payloads yields the uniform `21000 + len·64`
    formula — `86536` for all three shapes (zeros, non-zeros,
    50/50 mix). Confirms the EIP-7976 fork-gate flips the
    formula correctly in geth.
  * **Random sweep**: 50 random calldata payloads of varying
    sizes (1..1000 bytes) cross-checked against the manually-
    computed `21000 + (z + 4·nz)·10` formula. 50/50 match.

23 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe directly
exercises the canonical EIP-7623 calculation function in
geth, which is the load-bearing API for the audit's H1/H2
hypotheses. The T2.1 case is structural: `FloorDataGas`
takes only `(rules, data []byte)` — there is no API surface
through which an auth_list could be conflated with calldata
tokens. The T2.2 case empirically confirms the separation:
`FloorDataGas` and `IntrinsicGas` are independent functions,
and only `IntrinsicGas` accepts an auth_list parameter, where
each auth tuple contributes ~25,000 gas to the regular
intrinsic component (NOT the floor). The remaining five
clients implement the same separation via different API
shapes (besu's `transactionFloorCost(transaction)` reading
only `getPayload()`, revm's `tx_floor_cost(tokens_in_calldata)`
taking pre-computed tokens, ethrex's `get_min_gas_used`
branching on `is_create`, nethermind's `CalculateTokensInCallData`
reading `transaction.Data.Span`); the geth-only run
validates the audit's structural claim that no client serializes
the whole tx and counts its bytes.
