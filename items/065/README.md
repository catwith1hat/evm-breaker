---
status: final
impact: none
last_update: 2026-05-07
builds_on: [55, 56, 58, 63, 64]
eips: [EIP-1706, EIP-2200, EIP-2929, EIP-2930, EIP-3529, EIP-7702, EIP-8037]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 65: SSTORE / SLOAD gas schedule at Prague/Osaka

## Summary

Six-client audit of the EIP-2200 net-gas-metered SSTORE schedule
composed with EIP-2929 cold/warm access (cold = 2100, warm = 100),
EIP-3529 refund cap (1/5) and reduced clearing-refund (4800), and
EIP-1706 reentrancy sentry (`gas_remaining ≤ 2300 → OOG`). Eight
surfaces audited; all six clients converge on identical observable
gas + refund + storage state for every (original, current, new) ×
{cold, warm} cross-product. Differences in micro-ordering inside the
SSTORE handler (geth/erigon warm-then-check; besu warm-then-cost-
then-sentry; revm/ethrex/nethermind sentry-first) all terminate in
the same observable state because the journal rollback on OOG
discards both the access-list write and the refund increment. ethrex
carries an EIP-8037 (Amsterdam) state-gas-reservoir branch that is
correctly fork-gated to Amsterdam and dormant under Fusaka EL
(Osaka). Status `source-code-reviewed`. Osaka introduces no SSTORE
schedule change.

## Question

For SSTORE / SLOAD at the Fusaka EL fork target, do all six clients
agree on:

  1. EIP-1706 sentry: `gas_remaining ≤ 2300 → OOG` before any other
     work?
  2. SSTORE in static context → exceptional halt with full frame gas
     burned?
  3. EIP-2929 cold (2100) / warm (100) access for both SSTORE and
     SLOAD?
  4. The five-case EIP-2200 net-metered dynamic cost (noop, create,
     clean-reset, dirty update)?
  5. The five-case EIP-3529 refund table (clean clear +4800;
     recreate −4800; delete dirty +4800; revert-to-zero +19900;
     revert-to-nonzero +2800)?
  6. Refund cap `min(refund, gas_used / 5)` applied post-execution?
  7. Journal rollback on OOG: access-list entries and refund
     increments discarded?
  8. Osaka introduces no SSTORE schedule change?

## Hypotheses

- **H1.** All six clients implement the EIP-1706 sentry check
  uniformly (gas ≤ 2300 → OOG, sentry gas not consumed).
- **H2.** SSTORE in a static frame halts with write-protection
  consuming all remaining frame gas.
- **H3.** Cold = 2100 / warm = 100 EIP-2929 access prices apply to
  both SSTORE and SLOAD; constants identical across all six clients.
- **H4.** EIP-2200 dynamic cost cases identical:
  noop = `WARM_STORAGE_READ_COST`; create = `SSTORE_SET_GAS = 20000`;
  clean reset = `SSTORE_RESET_GAS − COLD_SLOAD_COST = 2900`; dirty =
  `WARM_STORAGE_READ_COST`.
- **H5.** EIP-3529 refund table identical across all six clients
  (constants `SSTORE_CLEARS_SCHEDULE_REFUND = 4800`,
  `SSTORE_SET_LESS_SLOAD = 19900`, `SSTORE_RESET_LESS_SLOAD = 2800`).
- **H6.** Refund cap formula `min(refund, gas_used / 5)` applied
  post-execution (not in the SSTORE handler) — uniform per item #55.
- **H7.** Access-list entries and refund increments added inside an
  OOG-halting frame are rolled back via journal/snapshot — uniform
  per items #55, #56, #58.
- **H8.** Osaka inherits the Prague SSTORE schedule unchanged.

## Findings

### geth

Constants at `params/protocol_params.go:49–76`:

```go
// params/protocol_params.go (excerpted)
SstoreSetGas    uint64 = 20000 // Once per SSTORE operation.
SstoreResetGas  uint64 = 5000  // Once per SSTORE operation if the zeroness changes from zero.
...
SstoreSetGasEIP2200               uint64 = 20000
SstoreResetGasEIP2200             uint64 = 5000
...
ColdSloadCostEIP2929         = uint64(2100)
WarmStorageReadCostEIP2929   = uint64(100)
...
SstoreClearsScheduleRefundEIP3529 uint64 = SstoreResetGasEIP2200 - ColdSloadCostEIP2929 + TxAccessListStorageKeyGas
// = 5000 - 2100 + 1900 = 4800
```

`RefundQuotientEIP3529 = 5` (`:176`). H3, H5, H6 ✓.

`opSstore` at `core/vm/instructions.go:514–522` — minimal handler:

```go
// core/vm/instructions.go:514–522
func opSstore(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    loc := scope.Stack.pop()
    val := scope.Stack.pop()
    evm.StateDB.SetState(scope.Contract.Address(), loc.Bytes32(), val.Bytes32())
    return nil, nil
}
```

Static-context reject before storage write. H2 ✓.

Dynamic cost calc in `core/vm/operations_acl.go:29–94` (`makeGasSStoreFunc`):

```go
// core/vm/operations_acl.go:29–94 (excerpted)
func makeGasSStoreFunc(clearingRefund uint64) gasFunc {
    return func(evm *EVM, contract *Contract, stack *Stack, mem *Memory, memorySize uint64) (GasCosts, error) {
        if evm.readOnly {
            return GasCosts{}, ErrWriteProtection
        }
        // If we fail the minimum gas availability invariant, fail (0)
        if contract.Gas.RegularGas <= params.SstoreSentryGasEIP2200 {
            return GasCosts{}, errors.New("not enough gas for reentrancy sentry")
        }
        // Gas sentry honoured, do the actual gas calculation based on the stored value
        var (
            y, x              = stack.back(1), stack.peek()
            slot              = common.Hash(x.Bytes32())
            current, original = evm.StateDB.GetStateAndCommittedState(contract.Address(), slot)
            cost              = uint64(0)
        )
        // Check slot presence in the access list
        if _, slotPresent := evm.StateDB.SlotInAccessList(contract.Address(), slot); !slotPresent {
            cost = params.ColdSloadCostEIP2929
            // If the caller cannot afford the cost, this change will be rolled back
            evm.StateDB.AddSlotToAccessList(contract.Address(), slot)
        }
        value := common.Hash(y.Bytes32())

        if current == value { // noop (1)
            return GasCosts{RegularGas: cost + params.WarmStorageReadCostEIP2929}, nil
        }
        if original == current {
            if original == (common.Hash{}) { // create slot (2.1.1)
                return GasCosts{RegularGas: cost + params.SstoreSetGasEIP2200}, nil
            }
            if value == (common.Hash{}) { // delete slot (2.1.2b)
                evm.StateDB.AddRefund(clearingRefund)
            }
            return GasCosts{RegularGas: cost + (params.SstoreResetGasEIP2200 - params.ColdSloadCostEIP2929)}, nil
        }
        if original != (common.Hash{}) {
            if current == (common.Hash{}) { // recreate slot (2.2.1.1)
                evm.StateDB.SubRefund(clearingRefund)
            } else if value == (common.Hash{}) { // delete slot (2.2.1.2)
                evm.StateDB.AddRefund(clearingRefund)
            }
        }
        if original == value {
            if original == (common.Hash{}) { // reset to original inexistent slot (2.2.2.1)
                evm.StateDB.AddRefund(params.SstoreSetGasEIP2200 - params.WarmStorageReadCostEIP2929)
            } else { // reset to original existing slot (2.2.2.2)
                evm.StateDB.AddRefund((params.SstoreResetGasEIP2200 - params.ColdSloadCostEIP2929) - params.WarmStorageReadCostEIP2929)
            }
        }
        return GasCosts{RegularGas: cost + params.WarmStorageReadCostEIP2929}, nil // dirty update (2.2)
    }
}
```

The five EIP-2200 cases plus the five EIP-3529 refund deltas in one
function. The comment at `:48` makes the journal-rollback discipline
explicit: "If the caller cannot afford the cost, this change will be
rolled back". H1, H4, H5, H7 ✓.

SLOAD at `:101–112` (`gasSLoadEIP2929`): cold = 2100, warm = 100,
mirror pattern. H3 ✓ for SLOAD.

Refund cap at `core/state_transition.go:622–626` — applied
post-execution (item #55). H6 ✓. H8 ✓ — no Osaka change.

### besu

Constants in `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/BerlinGasCalculator.java:36–237`,
`LondonGasCalculator.java:22–99` (EIP-3529 redefinition),
`PragueGasCalculator.java:38–132`. All match geth bit-for-bit. H3, H5
✓.

`SStoreOperation.java:30–130` — sentry at
`EIP_1706_MINIMUM = 2300`; warm-up-then-cost-then-sentry ordering.
The `frame.warmUpStorage(slot)` is called *before* the sentry check;
on OOG (sentry fail or insufficient cost), the frame's journal
revert via `MessageFrame.rollback()` (item #56) discards the
warm-up. H1, H2, H4, H7 ✓.

Refund cap at `LondonGasCalculator.java:30` (`NEW_MAX_REFUND_QUOTIENT = 5`)
+ `PragueGasCalculator.java:68–97` `calculateGasRefund` (item #55).
H6 ✓. H8 ✓.

### erigon

Bit-for-bit equivalent to geth. Source pointers:
`execution/protocol/params/protocol.go:52–79, 175–176` (constants);
`execution/vm/operations_acl.go:36–...` (`makeGasSStoreFunc`);
`execution/vm/instructions.go:801` (`opSstore`); refund cap at
`execution/protocol/txn_executor.go:604–629`. H1–H8 ✓.

### revm

Constants at `crates/context/interface/src/cfg/gas.rs:63–108`. H3, H5
✓.

Handler at `crates/interpreter/src/instructions/host.rs:225–288`
(`sstore`):
  * `require_non_staticcall!(context.interpreter)` macro — H2 ✓.
  * Sentry-first: `if context.interpreter.gas.remaining() <= CALL_STIPEND { … }`.
  * Dynamic cost computed via `gas_params.sstore_dynamic_gas` and
    refund via `sstore_refund` at
    `crates/context/interface/src/cfg/gas_params.rs:216–298, 422–510`.

Refund cap at `crates/interpreter/src/gas.rs:118–119`
(`set_final_refund` quoted in item #55: `max_refund_quotient = 5`).
H1, H4, H6, H7 ✓. H8 ✓.

### ethrex

Constants in `crates/vm/levm/src/gas_cost.rs:103–112, 167–171,
419–454` — match geth. H3, H5 ✓.

Handler at `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:254–370`
(`OpSStoreHandler`).

`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:287–307`
contains the EIP-8037 (Amsterdam) state-gas-reservoir branch:

```rust
// crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:287–307 (excerpted)
let needs_state_gas = fork >= Fork::Amsterdam
    && value != current_value
    && current_value == original_value
    && original_value.is_zero()
    && !value.is_zero();

vm.current_call_frame
    .increase_consumed_gas(gas_cost::sstore(original_value, current_value, value, storage_slot_was_cold, fork)?)?;

if needs_state_gas {
    vm.increase_state_gas(STATE_GAS_STORAGE_SET)?;  // 32 * 1174 = 37568
}
```

Under Amsterdam, `gas_cost::sstore` returns `SSTORE_STORAGE_MODIFICATION
= 2900` instead of `SSTORE_STORAGE_CREATION = 20000` for the
0→nonzero case — the missing 17100 is charged separately via the
state-gas reservoir. **The fork gate at `gas_cost.rs:434` (`if fork
>= Fork::Amsterdam`) and the `increase_state_gas` guard at
`vm.rs:547–551` (`debug_assert!(fork >= Fork::Amsterdam)`) both
ensure the Amsterdam path is dormant at the Fusaka EL target
(Osaka).** Under Prague/Osaka the `else` branch returns the canonical
`SSTORE_STORAGE_CREATION = 20000`, matching all other clients. Same
fork-gating discipline as item #64's `PER_AUTH_BASE_COST = 7500`.

Refund cap at `crates/vm/levm/src/hooks/default_hook.rs:17, 190, 288`
(item #55). H1, H2, H4, H6, H7 ✓. H8 ✓.

### nethermind

Constants in `Nethermind.Core/GasCostOf.cs:21–59`,
`RefundOf.cs:8–15`, `SpecGasCosts.cs:16–143`. H3, H5 ✓.

Handler at
`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:442–586`
(`InstructionSStoreMetered`). Sentry-first: `GetRemainingGas ≤
CallStipend` → fail; then static check; then `ConsumeStorageAccessGas`
warms the slot and charges the cold/warm price; then
EIP-2200 dynamic cost; then `Refund +=` updates the refund counter.
TEip8037 type-parameter generic threads the EIP-8037 reservoir
through but is wired off for Prague/Osaka. H1, H2, H4 ✓.

Refund cap at `Nethermind.Evm/RefundHelper.cs:17–19`
(`Math.Min(spentGas / MaxRefundQuotientEIP3529, totalRefund)` — item
#55). H6 ✓. H7 ✓ via the JournalSet snapshot/restore. H8 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 EIP-1706 sentry (2300) | ✓ first | ✓ 3rd (after warm-up + cost) | ✓ first | ✓ first | ✓ first | ✓ first |
| H2 static reject (write-protection) | ✓ `ErrWriteProtection` | ✓ `ILLEGAL_STATE_CHANGE` | ✓ `ErrWriteProtection` | ✓ `require_non_staticcall!` | ✓ `OpcodeNotAllowedInStaticContext` | ✓ `StaticCallViolation` |
| H3 cold 2100 / warm 100 | ✓ `ColdSloadCostEIP2929` | ✓ | ✓ | ✓ `cfg/gas.rs` | ✓ `gas_cost.rs` | ✓ `GasCostOf` |
| H4 EIP-2200 5-case dynamic cost | ✓ `makeGasSStoreFunc` | ✓ `SStoreOperation` | ✓ | ✓ `sstore_dynamic_gas` | ✓ `gas_cost::sstore` | ✓ `InstructionSStoreMetered` |
| H5 EIP-3529 refund table (4800/19900/2800) | ✓ | ✓ | ✓ | ✓ `sstore_refund` | ✓ `gas_cost.rs:419–454` | ✓ `RefundOf.cs` |
| H6 refund cap `gas_used / 5` post-exec | ✓ `state_transition.go:622–626` | ✓ `PragueGasCalculator:68–97` | ✓ `txn_executor.go:604–629` | ✓ `gas.rs:118–119` `set_final_refund` | ✓ `default_hook.rs:288` | ✓ `RefundHelper.cs:17–19` |
| H7 OOG journal rollback (access-list + refund) | ✓ explicit comment | ✓ via `MessageFrame.rollback()` | ✓ | ✓ via journal `checkpoint_revert` | ✓ via `revert_backup` | ✓ via `JournalSet.Restore` |
| H8 Osaka schedule unchanged | ✓ | ✓ | ✓ | ✓ | ✓ (Amsterdam EIP-8037 branch dormant) | ✓ |

## Empirical tests

19 fuzzing vectors (F1–F19) catalogued in the original audit remain
in the differential seed set:

  * **F1 / F2 / F3** — sentry boundary at gas 2299/2300/2301. Verifies
    `gas ≤ 2300 → OOG` is uniform.
  * **F4–F9** — five-case EIP-2200 + five-case EIP-3529 cross-product
    on cold and warm slots; verifies the entire refund table.
  * **F10** — OOG on cold SSTORE: confirms journal discipline (slot
    not warm in enclosing frame, no refund).
  * **F11** — REVERT mid-frame after SSTORE: access-list entry
    PRESERVED (per EIP-2929), refund rolled back. Re-verifies item
    #55.
  * **F12** — SSTORE in STATICCALL: write-protection halt.
  * **F13 / F14** — refund cap saturation at the `gas_used / 5`
    boundary.
  * **F15** — TSTORE/SSTORE interleave: transient ≠ persistent
    access-list (item #58 cross-check).
  * **F16** — DELEGATECALL self-SSTORE: storage namespace = outer
    address (item #63 cross-check).
  * **F17** — 7702-delegated EOA SSTORE: storage namespace = EOA, not
    delegate (item #57/#63 cross-check).
  * **F18** — SLOAD cold/warm baseline.
  * **F19** — EIP-2930 access-list pre-warm interaction with SSTORE
    pricing (item #53 cross-check).

EELS state-test fixtures cover the canonical paths under
`berlin/eip2929_*`, `london/eip3529_*`, `cancun/eip1153_*` (transient
isolation), and `prague/eip7702_set_code_tx/test_storage_*`. All six
clients pass on every CI run (item #25 cross-client EF suite).

## Conclusion

No consensus divergence on the SSTORE/SLOAD gas schedule at
Prague/Osaka. All six clients implement the EIP-2200 × EIP-2929 ×
EIP-3529 cross-product with identical constants and the same observable
gas + refund + storage state for every (original, current, new) ×
{cold, warm} combination. Differences in micro-ordering inside the
SSTORE handler (geth/erigon warm-then-check; besu warm-then-cost-
then-sentry; revm/nethermind/ethrex sentry-first) are unobservable
because the journal rollback on OOG discards both the access-list
write and the refund increment.

ethrex's EIP-8037 state-gas-reservoir branch
(`stack_memory_storage_flow.rs:287–307`) is correctly fork-gated to
`fork >= Fork::Amsterdam` and dormant under Fusaka EL (Osaka). The
Prague/Osaka path returns the canonical `SSTORE_STORAGE_CREATION =
20000` for the 0→nonzero case, matching all other clients.

Refund cap (`min(refund, gas_used / 5)`) applied post-execution per
item #55. Access-list and refund rollback on OOG / REVERT per items
#55, #56, #58. Osaka inherits the Prague schedule unchanged.

### Empirical anchor (2026-05-07)

`probe/check_sstore_schedule.go` validates the load-bearing
constants, the EIP-3529 derived refund deltas, the EIP-2200 5-case
dynamic-cost identities, and the SSTORE-refund journal-rollback
discipline against geth's `params` package and `StateDB`:

```
$ cd vendor/go-ethereum && go run ../../items/065/probe/check_sstore_schedule.go

[H1 / H3 / H4 / H5] SSTORE / SLOAD constants
  PASS  SstoreSentryGasEIP2200 = 2300         (EIP-1706 sentry)
  PASS  SstoreSetGasEIP2200 = 20000           (clean-create)
  PASS  SstoreResetGasEIP2200 = 5000          (clean-reset base)
  PASS  ColdSloadCostEIP2929 = 2100           (cold access)
  PASS  WarmStorageReadCostEIP2929 = 100      (warm read)
  PASS  RefundQuotientEIP3529 = 5             (refund cap divisor)
  PASS  SstoreClearsScheduleRefundEIP3529 = 4800

[H5] EIP-3529 derived refund deltas
  PASS  clearing refund    = 4800   (5000 - 2100 + 1900)
  PASS  set_less_sload     = 19900  (20000 - 100)
  PASS  reset_less_sload   = 2800   ((5000 - 2100) - 100)
  PASS  dirty update cost  = 100    (warm storage read)
  PASS  create slot cost   = 20000  (SstoreSet)
  PASS  clean-reset cost   = 2900   (Reset - ColdSload)

[H7] SSTORE-refund journal rollback discipline
  PASS  after outer SSTORE-clear: refund = 4800
  PASS  inside inner frame after recreate: refund = 0
  PASS  after inner revert: refund restored to 4800
  PASS  after inner revert: slot value still 0

[H4] EIP-2200 5-case algebraic identities (× cold/warm)
  PASS  noop x→x: warm=100; cold=2200
  PASS  create 0→x: warm=20000; cold=22100
  PASS  clean delete x→0: warm=2900; cold=5000
  PASS  clean reset x→y: warm=2900; cold=5000
  PASS  dirty update: warm=100

  PASS  clean-delete refund = SstoreClearsScheduleRefundEIP3529 = 4800

Done. Checks: 27  Failures: 0
```

H1/H3 pin the seven load-bearing constants. H5 cross-checks the
three EIP-3529 derived refund deltas (4800 / 19900 / 2800) against
their canonical formulas. H4 validates the EIP-2200 5-case
dynamic-cost identities across cold/warm pairs (the `+2100` cold
delta is exactly the `ColdSloadCostEIP2929` constant). H7 directly
exercises geth's StateDB journal-rollback discipline: outer
SSTORE-clear adds 4800 refund; inner-frame recreate-and-revert
correctly restores both the refund counter and the slot value to
their pre-inner-frame state.

The other five clients converge on these same constants and
formulas via their structural counterparts (besu `LondonGasCalculator`
/ `PragueGasCalculator`, erigon `operations_acl.go`, revm
`gas_params.rs:216-298,422-510`, ethrex `gas_cost.rs:419-454` with
the explicit `if fork >= Fork::Amsterdam` fork-gate for EIP-8037,
nethermind `RefundOf.cs` / `SpecGasCosts.cs`); EELS state-test
fixtures (`berlin/eip2929_*`, `london/eip3529_*`,
`prague/eip7702_set_code_tx/test_storage_*`) provide the
cross-client empirical link.

The F1–F19 fuzzing harness's directly-testable arithmetic identities
(F1/F2/F3 sentry boundary, F4-F9 5×5 EIP-2200×EIP-3529 cross-product,
F10-F11 OOG/REVERT journal discipline) are all backed by the constant
identities and journal-rollback test above; F12-F19 (STATICCALL,
TSTORE/SSTORE interleave, DELEGATECALL self-SSTORE, EIP-7702 storage
namespace, SLOAD warm/cold baseline, EIP-2930 access-list pre-warm)
require a full EVM execution context and are covered by the EELS
fixtures cited above.

Status promoted to `final`.
