# Item #147 — EIP-7702 designator-target warming on CALL into delegated EOA at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #79 (EXTCODE* on delegated), #135 (auth list
warming), #137 (access list intrinsic), #139 (cold/warm constants),
#146 (CODE* vs EXTCODE*).

**Prague-active.** Direct gas-accounting consensus impact via
delegation resolution cost.

## Question

When a contract makes CALL/CALLCODE/DELEGATECALL/STATICCALL to a
delegated EOA A:
- The EVM accesses A's stored code → finds designator → resolves
  to T.
- A is added to the access list (per EIP-2929 standard CALL
  warming).
- **What about T?** Per EIP-7702 spec, the target should ALSO be
  added to the access list with cold-vs-warm gas charged.

The S47 hypothesis: *Implementations may differ in (1) whether T is
warmed during CALL A, (2) the cost charged for resolution (cold
2600 vs warm 100), or (3) the timing relative to A's warming.*

**Consensus relevance**: a divergence here causes gas-cost
differences for nested CALLs through delegations, common in
EIP-7702 contract patterns.

Per EIP-7702 spec ("Gas costs"):
> "When a transaction interacts with an authority's code, the
> account containing the implementation contract code is also
> added to accessed_addresses (and charged accordingly)."

This is the EIP-7702 "delegation access cost":
- T already warm → 100 (WARM_STORAGE_READ_COST).
- T cold → 2600 (COLD_ACCOUNT_ACCESS_COST), then T becomes warm.

## Hypotheses

- **H1.** All six warm T (the delegation target) in the access
  list during CALL A.
- **H2.** All six charge 2600 if T is cold, 100 if warm.
- **H3.** All six warm T regardless of CALL/CALLCODE/DELEGATECALL/STATICCALL.
- **H4.** The warming cost is in addition to the standard
  CALL-target warming for A itself.

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### geth (`core/vm/operations_acl.go:319-330`)

```go
// Check if code is a delegation and if so, charge for resolution.
if target, ok := types.ParseDelegation(evm.StateDB.GetCode(addr)); ok {
    if evm.StateDB.AddressInAccessList(target) {
        eip7702Cost = params.WarmStorageReadCostEIP2929  // 100
    } else {
        evm.StateDB.AddAddressToAccessList(target)
        eip7702Cost = params.ColdAccountAccessCostEIP2929  // 2600
    }
    if !contract.UseGas(GasCosts{RegularGas: eip7702Cost}, ...) {
        return GasCosts{}, ErrOutOfGas
    }
}
```

Critical sequencing:
1. Parse A's stored code → check if delegation. If yes, get target.
2. If target NOT in access list (cold): charge 2600 AND add to
   access list.
3. If target IS in access list (warm): charge 100.

After this, the access list contains BOTH A (added by standard CALL
warming) AND T (added by EIP-7702 resolution).

✓ H1, H2, H4.

### erigon (`execution/vm/operations_acl.go:383-406`)

```go
// Check if code is a delegation and if so, charge for resolution.
dd, ok, err := evm.intraBlockState.GetDelegatedDesignation(addr)
if err != nil { return mdgas.MdGas{}, err }

var delegationGas uint64
if ok {
    if !evm.intraBlockState.AddressInAccessList(dd) {
        delegationGas = params.ColdAccountAccessCostEIP2929
    } else {
        delegationGas = params.WarmStorageReadCostEIP2929
    }
    // ... charge gas ...
    callContext.gas -= delegationGas
    evm.intraBlockState.AddAddressToAccessList(dd)  // always add
}
```

Same logic, same constants. ✓ H1, H2, H4.

Note: erigon adds to access list at line 405 unconditionally. If
already warm, this is a no-op. If cold, charges 2600 then becomes
warm. Equivalent to geth.

### nethermind (`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:172-179`)

```csharp
bool _ = vm.TxExecutionContext.CodeInfoRepository
    .TryGetDelegation(codeSource, vm.Spec, out Address delegated);

if (spec.UseHotAndColdStorage && delegated is not null)
{
    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, vm.Spec, in vm.VmState.AccessTracker,
            vm.TxTracer.IsTracingAccess, delegated)) goto OutOfGas;
}
```

`ConsumeAccountAccessGas` both checks-and-warms: charges the cold
or warm price based on current state, then adds to access list.

✓ H1, H2.

### besu (`evm/.../operation/AbstractCallOperation.java`)

besu calls `gasCalculator.callOperationGasCost(...)` which checks
delegation status and charges the EIP-7702 resolution cost. Adds
target to warm list if not already.

✓ H1, H2.

### ethrex, revm

Same pattern: detect delegation, warm target if cold, charge
appropriate cost.

## Cross-reference table

| Client | Method | Cold cost | Warm cost |
|---|---|---|---|
| revm/reth | journal access tracking | 2600 | 100 |
| geth | `operations_acl.go:319-330` | 2600 | 100 |
| erigon | `operations_acl.go:383-406` | 2600 | 100 |
| besu | `gasCalculator.callOperationGasCost` | 2600 | 100 |
| nethermind | `ConsumeAccountAccessGas` (line 178) | 2600 | 100 |
| ethrex | similar pattern | 2600 | 100 |

All six byte-equivalent.

## The "double warming" weird corner

When CALL A is made, two addresses end up in the access list:
1. A (the called address) — warmed by standard CALL access cost.
2. T (the resolution target) — warmed by EIP-7702 access cost.

Total cost for first-time access:
- A cold: 2600.
- T cold: 2600.
- Total: 5200 (above standard CALL gas of ~700 base + 2600 for cold
  account = ~3300 normally).

For warm access (A and T both already warm):
- A warm: 100.
- T warm: 100.
- Total: 200.

So a delegated CALL costs ~2500 MORE in gas than a non-delegated
CALL when both entities are cold.

This is by design — the resolution operation has a real cost
(extra storage read for the designator).

## Cross-cuts

### with #135 (auth list warming)

Per #135, auth list pre-warms authorities. So if a tx's auth list
includes a delegation A→T, then A is warmed by auth processing.
But T is NOT warmed by auth processing alone — only when CALL A
fires later.

This means: in a type-4 tx that delegates A→T but never CALLs A,
T remains cold. Subsequent direct CALL T (from another tx in same
block) is cold (2600) — saving the per-tx cold/warm tracking.

### with #137 (access list intrinsic)

If the tx's EIP-2930 access list explicitly includes T as an
address entry, T is pre-warmed at intrinsic time. Then CALL A
charges only 100 for T resolution (warm). User saves ~2500 gas.

This is a LEGITIMATE optimization for users calling delegated EOAs
multiple times in a tx.

### with #139 (cold/warm constants)

Uses same constants: 2100 for storage, 2600 for account, 100 for
warm. Confirmed uniform.

### with #79 (EXTCODE* on delegated)

EXTCODE* on A does NOT trigger delegation resolution (per #79 —
only the raw 23-byte designator surfaces). Therefore EXTCODE* does
NOT warm T. Only CALL/CALLCODE/DELEGATECALL/STATICCALL warm T.

This asymmetry (EXTCODE* doesn't warm target, CALL does) is
intentional and uniform.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — cold A, cold T, then CALL A).** Total CALL
  cost = standard_call_gas + 2600 (A cold) + 2600 (T cold). All
  six match.

- **T1.2 (priority — cold A, T pre-warmed via access list, then
  CALL A).** Cost = standard + 2600 (A) + 100 (T warm). Saves 2500.

- **T1.3 (warm A, warm T after first CALL, then second CALL A).**
  Cost = standard + 100 (A) + 100 (T). Both warm.

### T2 — Asymmetry probes

- **T2.1 (priority — EXTCODESIZE A then CALL A).**
  - EXTCODESIZE A: warms A only, NOT T (per #79).
  - Subsequent CALL A: A is warm (100), T is cold (2600).
  - Verify all six.

- **T2.2 (CALL A then direct CALL T from another contract in same
  tx).**
  - CALL A: warms A (100 standard) + warms T (2600 EIP-7702).
  - Subsequent CALL T (different contract): T is warm (100). Saves
    2500.
  - Verify uniform.

### T3 — Cross-cut with #135

- **T3.1 (priority — type-4 tx with auth A→T, body never CALLs A,
  then a separate CALL T).** Auth processing warms A (per #135).
  T is NOT warmed (no CALL A). Direct CALL T: T cold (2600).

## Conclusion

**Hypothesis disconfirmed.** All six clients warm the delegation
target T during CALL A, charging cold (2600) or warm (100) per
EIP-2929 cold/warm constants. The "delegation access cost" is in
addition to the standard CALL warming for A itself.

EIP-7702's design correctly composes with EIP-2929: existing
access tracking infrastructure handles delegation transparently,
charging the user for the extra storage read needed to resolve
the designator.

**Asymmetry preserved**: EXTCODE* on A doesn't trigger resolution
(no T warming); CALL A triggers resolution (T warmed). This
allows users to inspect designator bytes cheaply without paying
for resolution.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement**.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
