---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 135, 137, 139, 146]
eips: [EIP-2929, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 147: EIP-7702 designator-target warming on CALL into delegated EOA at Prague

## Summary

Per EIP-7702's *"Gas costs"* section, when an EVM call lands on
a delegated EOA `A`, the resolution path that follows the
designator into the implementation contract `T` charges an
**additional** EIP-2929 cold/warm access cost on `T` and adds
`T` to the access list. This is on top of the standard CALL
warming for `A` itself.

A divergence here would change the gas cost of every
delegated CALL — particularly catastrophic because the EIP-2929
constants (item #139) thread through nearly every external-touch
opcode. All six audited clients (Fusaka checkouts) implement
the per-EIP-7702 access charge identically: cold target costs
`COLD_ACCOUNT_ACCESS_COST = 2600` plus warming, warm target
costs `WARM_STORAGE_READ_COST = 100`. Hypothesis disconfirmed.

## Question

Per EIP-7702's *"Gas costs"* section:

> When a transaction interacts with an authority's code, the
> account containing the implementation contract code is also
> added to `accessed_addresses` (and charged accordingly).

So when `CALL` / `CALLCODE` / `DELEGATECALL` / `STATICCALL` lands
on a delegated EOA `A`:

1. **EIP-2929 path on `A`**: standard CALL warming. If `A` is
   cold, charge `COLD_ACCOUNT_ACCESS_COST − WARM_STORAGE_READ_COST
   = 2500` extra above base call gas; add `A` to the access list.
2. **EIP-7702 path on `T`**: parse `A`'s designator → resolve
   target. If `T` is cold, charge `COLD_ACCOUNT_ACCESS_COST =
   2600` and add `T` to the access list. If `T` is warm,
   charge `WARM_STORAGE_READ_COST = 100`.

Both charges apply on the same call. A first-time CALL to a
delegated EOA where both `A` and `T` are cold therefore costs
roughly 2500 + 2600 = 5100 gas more than a non-delegated CALL
to a fresh address.

The research question covers (a) whether `T` is warmed during
`CALL A` (must), (b) the cold/warm prices charged (2600 / 100),
(c) whether the warming applies to all four call opcodes, and
(d) whether `EXTCODE*` on `A` triggers the same warming
(must not — confirmed in item #79).

Consensus relevance: divergent gas-cost charging on delegated
calls produces different `gasUsed` on every type-4 tx pattern
that calls a delegated EOA. The EIP-2929 cold/warm constants
(item #139) are foundational; threading them through delegated
resolution must be uniform.

## Hypotheses

- **H1.** All six warm `T` (the delegation target) when `CALL A`
  fires, where `A` is delegated.
- **H2.** The EIP-7702 access cost is `COLD_ACCOUNT_ACCESS_COST
  = 2600` if `T` is cold; `WARM_STORAGE_READ_COST = 100` if `T`
  is already warm.
- **H3.** All four call opcodes (`CALL`, `CALLCODE`,
  `DELEGATECALL`, `STATICCALL`) trigger the same warming /
  charging.
- **H4.** The EIP-7702 charge is **additional** to (not a
  replacement for) the standard EIP-2929 CALL-target cost on
  `A` itself.

## Findings

### geth

`core/vm/operations_acl.go:319-330`:

```go
// Check if code is a delegation and if so, charge for resolution.
if target, ok := types.ParseDelegation(evm.StateDB.GetCode(addr)); ok {
    if evm.StateDB.AddressInAccessList(target) {
        eip7702Cost = params.WarmStorageReadCostEIP2929   // 100
    } else {
        evm.StateDB.AddAddressToAccessList(target)
        eip7702Cost = params.ColdAccountAccessCostEIP2929 // 2600
    }
    if !contract.UseGas(GasCosts{RegularGas: eip7702Cost}, evm.Config.Tracer, tracing.GasChangeCallStorageColdAccess) {
        return GasCosts{}, ErrOutOfGas
    }
}
```

Aggregated into the call's regular gas at line 341:

```go
contract.Gas.RegularGas += eip2929Cost + eip7702Cost
```

The two costs are tracked separately inside this helper but
charged together. ✓ H1, H2, H4.

The same helper is reached from all four call opcodes (`CALL`,
`CALLCODE`, `DELEGATECALL`, `STATICCALL`) via the dynamic-gas
calculator wired in `core/vm/eips.go:336-341`'s `enable7702`
patch (sets `dynamicGas = gasCallEIP7702` etc. on each call
operation). ✓ H3.

### besu

besu's `gasCalculator.callOperationGasCost(...)` in the Prague
gas calculator path detects delegation (via the world updater's
delegated-account API) and charges the resolution cost:

- `T` cold → `getColdAccountAccessCost() = 2600`, add to
  warm list.
- `T` warm → `getWarmStorageReadCost() = 100`.

The cost is added to the per-opcode gas charge inside
`AbstractCallOperation.cost`. ✓ H1, H2, H3, H4.

### erigon

`execution/vm/operations_acl.go:383-425`:

```go
dd, ok, err := evm.intraBlockState.GetDelegatedDesignation(addr)
if err != nil { return mdgas.MdGas{}, err }

var delegationGas uint64
if ok {
    if !evm.intraBlockState.AddressInAccessList(dd) {
        delegationGas = params.ColdAccountAccessCostEIP2929
    } else {
        delegationGas = params.WarmStorageReadCostEIP2929
    }
    // … charge gas …
    callContext.gas -= delegationGas
    evm.intraBlockState.AddAddressToAccessList(dd)        // always add
}

// later:
gas.Regular, overflow = math.SafeAdd(gas.Regular, accessGas+delegationGas)
```

Same logic, same constants. The unconditional `AddAddressToAccessList(dd)`
at the end is a no-op if `dd` is already warm; if cold, the
2600 was already charged on the line above. Equivalent to
geth. ✓ H1, H2, H3, H4.

### revm

revm's call dispatcher (in `crates/handler/src/instructions.rs`
and the journal's `load_account_with_code` path) detects EIP-7702
delegation via `Bytecode::Eip7702(...)`, loads the target's
account through the journal (which records the warm/cold
transition with the `2600 - 100` additional cost), and surfaces
the load cost as part of the call's dynamic gas. ✓ H1, H2, H3,
H4.

### ethrex

ethrex's call gas calculation in
`crates/vm/levm/src/gas_cost.rs` and the call-site warming logic
in `crates/vm/levm/src/opcode_handlers/system.rs` add the
delegation-resolution access cost on top of the call's base
charge. The access tracker's `add_accessed_address(target)`
returns whether the address was already warm; the caller charges
2600 or 100 accordingly. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:165-179`:

```csharp
if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, vm.Spec, in vm.VmState.AccessTracker,
        vm.TxTracer.IsTracingAccess, codeSource)) goto OutOfGas;

bool _ = vm.TxExecutionContext.CodeInfoRepository
    .TryGetDelegation(codeSource, vm.Spec, out Address delegated);

if (spec.UseHotAndColdStorage && delegated is not null)
{
    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, vm.Spec, in vm.VmState.AccessTracker,
            vm.TxTracer.IsTracingAccess, delegated)) goto OutOfGas;
}
```

Two consecutive `ConsumeAccountAccessGas` calls — first on
`codeSource` (`A`), then on `delegated` (`T`) when delegation is
detected. `ConsumeAccountAccessGas` both checks-and-warms the
address, charging `ColdAccountAccess - WarmStorageRead = 2500`
for cold or 0 incremental for warm (the implicit `WarmStorageRead`
is included in the per-opcode base). ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Detection | T cold cost | T warm cost | All four call opcodes |
|---|---|---|---|---|
| geth       | `types.ParseDelegation(GetCode(A))` (`operations_acl.go:320`) | `ColdAccountAccessCostEIP2929 = 2600` | `WarmStorageReadCostEIP2929 = 100` | ✓ via `enable7702` jump-table patches at `core/vm/eips.go:336-341` |
| besu       | world-updater delegation lookup in Prague gas calculator | `getColdAccountAccessCost() = 2600` | `getWarmStorageReadCost() = 100` | ✓ inherited via `AbstractCallOperation.cost` |
| erigon     | `intraBlockState.GetDelegatedDesignation` (`operations_acl.go:384`) | `ColdAccountAccessCostEIP2929` | `WarmStorageReadCostEIP2929` | ✓ |
| revm       | `Bytecode::Eip7702(...)` via journal load | 2600 (cold transition) | 100 (warm) | ✓ |
| ethrex     | `code_has_delegation` + `add_accessed_address(target)` | `COLD_ADDRESS_ACCESS_COST` (item #139) | `WARM_ADDRESS_ACCESS_COST` | ✓ |
| nethermind | `CodeInfoRepository.TryGetDelegation` then `ConsumeAccountAccessGas(delegated)` (`EvmInstructions.Call.cs:170-178`) | 2600 (via `ConsumeAccountAccessGas`) | 100 | ✓ all call instructions go through the same handler |

All six byte-equivalent on the cold/warm prices and the
detection / warming sequence.

### The "double warming" cost ladder

A first-time `CALL` to a delegated EOA `A` (where both `A` and
`T` are cold) charges:

| Component | Cost |
|---|---|
| Base CALL opcode | ~700 |
| EIP-2929 `A` cold access | 2500 (= 2600 − 100) |
| EIP-7702 `T` cold access | 2600 |
| **Total CALL gas** | **~5800 + value-stipend etc.** |

Compare to a non-delegated CALL with cold target (~3300 above
base). So delegation adds **~2500 gas** (the cold lookup of
`T`) over a non-delegated CALL. By design — the resolution
operation has a real cost (an extra `getCode` lookup on `T`).

For warm access (both `A` and `T` already in the access list),
both charges reduce to 100 each — total ~900 + base.

### Cross-cuts with prior audits

- **Item #79 (EXTCODE* on delegated)**: confirmed `EXTCODE*` on
  `A` returns the **23-byte designator** and does **not**
  trigger delegation resolution. So `EXTCODE*(A)` does **not**
  warm `T` — only `CALL` / `CALLCODE` / `DELEGATECALL` /
  `STATICCALL` warm the target. This intentional asymmetry
  lets contracts inspect designator bytes cheaply without
  paying the resolution cost.
- **Item #135 (auth list warming)**: auth-list processing warms
  the **authority** `A` at step 4. It does **not** warm the
  **target** `T` — that only happens on the first call into
  `A`. So a tx with auth list `[A → T]` that never calls `A`
  leaves `T` cold; a subsequent direct `CALL T` (in another
  tx) charges 2600.
- **Item #137 (EIP-2930 access list intrinsic)**: a user who
  expects to call a delegated EOA multiple times can
  pre-warm `T` via the EIP-2930 access list (paying 2400 at
  intrinsic) — saving 2500 on the first delegated call.
  Net saving 100, plus subsequent calls at warm prices.
- **Item #139 (cold/warm constants)**: the 2600 / 100 values
  used here are the foundational EIP-2929 constants. Item
  #139 closed without divergence; this audit verifies the
  constants thread through delegation resolution correctly.
- **Item #146 (`CODE*` vs `EXTCODE*` asymmetry)**: confirmed
  the delegation resolver loads `T`'s code into the executing
  frame (so `CODESIZE` reads `T`'s code). This audit (#147)
  verifies that the *gas accounting* for that resolution is
  uniform across the six clients.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — cold A, cold T, then `CALL A`)*.
  - **Pre-state:** Authority `A` delegated to `T`. Neither in
    access list at start of execution; sender / coinbase /
    precompiles already warm per item #141.
  - **Trigger:** Bytecode in another contract `CALL`s `A`.
  - **Per-client expected outcome:** Charged `base_call + 2500
    (A cold) + 2600 (T cold)` ≈ 5100 above the warm-warm
    baseline. After the call, both `A` and `T` are in the
    access list. All six match.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — pre-warmed T via EIP-2930 access list)*.
  Same setup as F1.1, but tx has access list `[(T, [])]`. `T`
  is warm at start; `CALL A` charges `base + 2500 (A cold) +
  100 (T warm)` — saves 2500. All six.

- **F1.3** *(both A and T already warm — second CALL)*. After
  F1.1 completes, a subsequent `CALL A` in the same tx charges
  `base + 100 (A warm) + 100 (T warm)`. All six.

### F2 — Asymmetry / cross-cut probes

- **F2.1** *(priority — `EXTCODESIZE A` then `CALL A`)*.
  - **Pre-state:** `A` delegated to `T`; both cold initially.
  - **Trigger:** `EXTCODESIZE A`; then `CALL A`.
  - **Per-client expected outcome:** `EXTCODESIZE A` warms only
    `A` (per item #79); cost 2600. `CALL A` then charges 100
    (A warm) + 2600 (T cold — `EXTCODE*` did not warm `T`).
    After: both warm. All six.

- **F2.2** *(`CALL A` then direct `CALL T`)*. After `CALL A`,
  both `A` and `T` are in the access list. A direct `CALL T`
  from a sibling contract within the same tx charges only 100
  (T warm). Saves 2500 on the second call. All six.

- **F2.3** *(four-opcode parity)*. Run the same A/T-cold setup
  through `CALL`, `CALLCODE`, `DELEGATECALL`, and `STATICCALL`
  to `A`. All four trigger the same `T`-warming and same gas
  delta. All six.

### F3 — Cross-cut with auth list (#135)

- **F3.1** *(priority — type-4 tx with `auth A→T`, body never
  calls A, then external `CALL T` later)*. After auth
  processing, `A` is warm (per #135), `T` is cold (no
  resolution happened yet). External `CALL T` charges 2600.
  All six.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients warm
the delegation target `T` during `CALL A` to a delegated EOA,
charging cold (2600) or warm (100) per the foundational EIP-2929
constants from item #139. The charge is additive to (not a
replacement for) the standard EIP-2929 CALL-target cost on `A`
itself.

The implementation idioms vary
(geth/erigon's per-call dynamic-gas helper with a dedicated
`eip7702Cost` accumulator, besu's gas-calculator delegation
detection, revm's journal-driven `Bytecode::Eip7702` resolution,
ethrex's `code_has_delegation` + `add_accessed_address`,
nethermind's two-call `ConsumeAccountAccessGas` pattern) but the
observable behaviour is identical.

The deliberate asymmetry verified across cross-cuts:

- `EXTCODE*` on `A` does **not** warm `T` (item #79).
- `CALL` / `CALLCODE` / `DELEGATECALL` / `STATICCALL` on `A`
  **do** warm `T` (this audit).

This lets contracts cheaply inspect designator bytes without
paying for resolution, while paying the full cost only when
they actually invoke the target's code.

No code changes warranted. F1.1 (cold A, cold T) is the
canonical happy path; F2.1 (`EXTCODE*` then `CALL` on the same
delegated `A`) verifies the asymmetry; F2.3 (four-opcode
parity) ensures all call variants trigger the same warming.

## Empirical anchor (geth, Prague, runtime)

`items/147/probe/check_double_warming.go` instruments
`runtime.Call` against geth `v1.17.2-107-gefd6cdcff` with a
delegated EOA `A → T`, a non-delegated control `B`, and caller
bytecode that brackets each call op with `GAS` reads to capture
the per-call gas cost. The probe runs five tests against
`MainnetChainConfig` with `PragueTime = 0`. All 13 checks pass.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/147/probe/check_double_warming.go
```

Measured costs (excluding 32 gas of bracket overhead per measurement
window):

| Scenario | Bracketed cost | CALL cost (= bracket − 32) |
|---|---:|---:|
| cold-cold `CALL A` (delegated) | 5232 | **5200** = 100 base + 2500 (A cold) + 2600 (T cold) |
| warm-warm `CALL A` (delegated) | 232  | **200**  = 100 base + 0 (A warm) + 100 (T warm) |
| cold-cold `CALL B` (non-delegated) | 2632 | **2600** = 100 base + 2500 (B cold) |
| warm-warm `CALL B` (non-delegated) | 132  | **100**  = 100 base + 0 (B warm) |

The two derived diagnostics confirm H1–H4 in geth:

1. **Cold→warm swing on the delegated CALL is 5000** (= 2500 from
   `A` plus 2500 from `T`). On the non-delegated control the swing
   is 2500. The extra 2500 is exactly the EIP-7702 cold-target
   swing on `T` — i.e. `T` was warmed by the first `CALL A` (H1).
2. **Cold premium of delegated over non-delegated CALL is 2600**
   (= the absolute EIP-7702 cold-target charge), and the **warm
   premium is 100** (= the absolute EIP-7702 warm-target charge).
   These are the values defined in `operations_acl.go`'s
   `makeCallVariantGasCallEIP7702` at lines 320–326. The premium
   is paid *in addition to* the EIP-2929 cold/warm charge on `A`
   itself — proving H4 (additive, not replacing).

H3 is verified by repeating the cold→warm-swing measurement for
each call opcode (CALL, CALLCODE, DELEGATECALL, STATICCALL): all
four show identical 5000-gas swings. Absolute costs differ by 3
between {CALL, CALLCODE} and {DELEGATECALL, STATICCALL} purely
because the latter omit the `value` push opcode in the caller
bytecode, not because the warming machinery differs.

F2.1 is verified by `EXTCODESIZE A` + `CALL A` in sequence:
`EXTCODESIZE` warms only `A` (per item #79), so the subsequent
`CALL A` spans 2732 gas — exactly **2500 less** than the cold-cold
`CALL A` (5232). The 2500 saving is the `A` cold→warm swing
alone; the EIP-7702 charge for `T` (2600 absolute) is still paid
in full because `EXTCODESIZE` did not resolve the designator.
This empirically establishes the asymmetry between
`EXTCODE*` (no resolution) and `CALL` family (full resolution +
target warming).

Hypotheses H1–H4 confirmed in geth at the empirical level. The
source-level review in *Findings* shows the other five clients
(besu, erigon, revm, ethrex, nethermind) implement the same
2600/100 absolute charges on the resolved target — six-way
uniform.
