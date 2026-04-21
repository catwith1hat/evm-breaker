# Item #65 — SSTORE / SLOAD gas schedule at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the EIP-2200 net-gas-metered SSTORE gas schedule at Prague, composed with EIP-2929 cold/warm access, EIP-3529 refund cap (`1/5`) and reduced clearing-refund (4800), and EIP-1706 reentrancy sentry (`gas_remaining ≤ 2300 → OOG`). Also covers SLOAD access pricing for completeness.

## Surfaces audited

1. **EIP-1706 / EIP-2200 sentry gas.** Before any other work, if `gas_remaining ≤ CALL_STIPEND = 2300` → halt the frame with OOG (reentrancy sentry, not consumed).
2. **Static-context rejection.** SSTORE inside a static frame halts with `ErrWriteProtection` / `OpcodeNotAllowedInStaticContext` / `ILLEGAL_STATE_CHANGE` / `StaticCallViolation` — consuming all remaining gas in the halting frame.
3. **EIP-2929 cold/warm SSTORE access.** If `(address, slot)` not in `accessed_storage_keys`, charge `COLD_SLOAD_COST = 2100` in addition to the dynamic case cost, and add the slot to the access list. Otherwise no additional charge (warm).
4. **EIP-2200 net-metered dynamic cost** (on top of cold adder):
   - `new == current` (noop): `WARM_STORAGE_READ_COST = 100` (SLOAD_GAS).
   - `original == current ∧ original == 0 ∧ new ≠ 0` (create): `SSTORE_SET_GAS = 20000`.
   - `original == current ∧ original ≠ 0` (clean reset): `SSTORE_RESET_GAS − COLD_SLOAD_COST = 5000 − 2100 = 2900`.
   - `original ≠ current` (dirty update): `WARM_STORAGE_READ_COST = 100`.
5. **EIP-3529 refund accounting** at London+ (Prague inherits):
   - `original == current ∧ new == 0 ∧ original ≠ 0` (clean clear): `+SSTORE_CLEARS_SCHEDULE = SSTORE_RESET − COLD_SLOAD + ACCESS_LIST_STORAGE_KEY = 2900 + 1900 = 4800`.
   - `original ≠ current ∧ original ≠ 0 ∧ current == 0` (recreate slot): `−4800`.
   - `original ≠ current ∧ original ≠ 0 ∧ new == 0` (delete dirty slot): `+4800`.
   - `original ≠ current ∧ new == original ∧ original == 0` (revert to zero): `+SSTORE_SET − SLOAD = 20000 − 100 = 19900`.
   - `original ≠ current ∧ new == original ∧ original ≠ 0` (revert to non-zero): `+SSTORE_RESET − COLD_SLOAD − SLOAD = 2900 − 100 = 2800`.
6. **EIP-3529 refund cap.** `refund = min(substate.refund, gas_used / 5)` applied in `state_transition` / `finalizeTx` / `calculateGasRefund` / `default_hook::compute_gas_refunded` / `refund_gas`.
7. **SLOAD access.** Cold = 2100, warm = 100 (EIP-2929).
8. **Journal rollback on exceptional halt.** If the frame OOGs after the access-list slot has been added, the snapshot-based journal reverts the access-list entry (same pattern as item #63 CALL ordering).

## Per-client constants

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| `SSTORE_SET_GAS` | 20000 | 20000 | 20000 | 20000 | 20000 | 20000 |
| `SSTORE_RESET_GAS` (pre-Berlin base) | 5000 | 5000 | 5000 | 5000 | 5000 | 5000 |
| `COLD_SLOAD_COST` | 2100 | 2100 | 2100 | 2100 | 2100 | 2100 |
| `WARM_STORAGE_READ_COST` | 100 | 100 | 100 | 100 | 100 | 100 |
| `CALL_STIPEND` (sentry) | 2300 | 2300 | 2300 | 2300 | 2300 | 2300 |
| `SSTORE_CLEARS_SCHEDULE_REFUND` (EIP-3529) | 4800 | 4800 | 4800 | 4800 | 4800 | 4800 |
| `REFUND_QUOTIENT` (EIP-3529) | 5 | 5 | 5 | 5 | 5 | 5 |
| `SSTORE_SET_LESS_SLOAD` (revert-to-zero) | 19900 | 19900 | 19900 | 19900 | 19900 | 19900 |
| `SSTORE_RESET_LESS_SLOAD` (revert-to-nonzero) | 2800 | 2800 | 2800 | 2800 | 2800 | 2800 |

All canonical constants agree across all six clients.

**Source pointers.**
- geth: `params/protocol_params.go:61-79,168-169`; `core/vm/operations_acl.go:29-92` (`makeGasSStoreFunc`); `core/vm/instructions.go:526-534` (`opSstore`); `core/state_transition.go:622-625` (refund cap).
- erigon: `execution/protocol/params/protocol.go:52-79,175-176`; `execution/vm/operations_acl.go:36-...` (`makeGasSStoreFunc`); `execution/vm/instructions.go:801` (`opSstore`); `execution/protocol/txn_executor.go:604-629` (refund cap).
- revm: `crates/context/interface/src/cfg/gas.rs:63-108` (constants); `crates/interpreter/src/instructions/host.rs:225-288` (`sstore`); `crates/context/interface/src/cfg/gas_params.rs:216-298,422-510` (net-metered case + refund table via `sstore_dynamic_gas` / `sstore_refund`); `crates/interpreter/src/gas.rs:118-119` (refund cap).
- besu: `evm/.../gascalculator/BerlinGasCalculator.java:36-237`; `LondonGasCalculator.java:22-99` (EIP-3529 redefinition); `PragueGasCalculator.java:38-132`; `SStoreOperation.java:30-130` (sentry at `EIP_1706_MINIMUM = 2300`; warm-up-then-cost ordering).
- nethermind: `Nethermind.Core/GasCostOf.cs:21-59`; `RefundOf.cs:8-15`; `SpecGasCosts.cs:16-143`; `RefundHelper.cs:12-19`; `Instructions/EvmInstructions.Storage.cs:442-586` (`InstructionSStoreMetered`).
- ethrex: `crates/vm/levm/src/gas_cost.rs:103-112,167-171,419-454`; `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:254-370` (`OpSStoreHandler`); `crates/vm/levm/src/hooks/default_hook.rs:17,190,288` (refund cap).

## Ordering of warm-up, cost check, refund, and storage write

All six clients converge on the same observable gas schedule even though the micro-ordering inside the SSTORE handler differs. Summary (normalized to EIP-2200 + EIP-2929 + EIP-3529 = Prague):

| Step | geth / erigon | revm | besu | nethermind | ethrex |
| --- | --- | --- | --- | --- | --- |
| (a) sentry check `gas ≤ 2300` | first | first | 3rd (after warm-up + cost-compute) | first (`GetRemainingGas ≤ CallStipend`) | first |
| (b) static-context reject | first (in `opSstore`) | first (`require_non_staticcall`) | 2nd (before cost) | first (`IsStatic`) | first |
| (c) pop stack | in handler | in handler | in handler | in handler | in handler |
| (d) warm/cold branch: add to access list | 2nd | 2nd (`sstore_skip_cold_load`) | 2nd (`frame.warmUpStorage`) | via `ConsumeStorageAccessGas` | via `access_storage_slot_for_sstore` |
| (e) compute dynamic case cost | 3rd | 3rd | 2nd (pre-sentry-fail) | 3rd | 3rd |
| (f) check `gas ≥ cost` / deduct | 4th (caller-side `UseGas`) | 4th (`gas!` macro) | 4th (`remainingGas < cost`) | 4th (`UpdateGas`) | 4th (`increase_consumed_gas`) |
| (g) refund update | in-handler (`AddRefund`) | in-handler (`record_refund`) | in-handler (`incrementGasRefund`) | in-handler (`Refund +=`) | in-handler (`substate.refunded_gas`) |
| (h) write storage | in-handler (`SetState`) | host trait (already done in (d) via `sstore_skip_cold_load`) | in-handler (`setStorageValue`) | in-handler (`WorldState.Set`) | in-handler (`update_account_storage`) |

The only non-trivial ordering nuance is besu: it performs `warmUpStorage` **before** the sentry check, whereas the other five check the sentry first. But besu then defers the cold-access charge to `calculateStorageCost + coldCost` and gates both on `remainingGas < cost` before decrementing gas. On OOG, the handling frame halts and its journal snapshot (taken at frame entry) is rolled back — the access-list entry added by `warmUpStorage` is discarded. **Observationally equivalent.**

Same argument applies to geth/erigon: `makeGasSStoreFunc` adds the slot to the access list before checking whether the caller can afford the cost, and adds the refund in-handler before gas is deducted. The comment at `operations_acl.go:45` spells this out: "*If the caller cannot afford the cost, this change will be rolled back.*" The journal rollback on OOG discards both the access-list write and the refund increment.

## Notable observation — ethrex state-gas reservoir (EIP-8037)

ethrex carries an EIP-8037 (Amsterdam) code path in `crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:287-307`:

```rust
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

Under Amsterdam, `gas_cost::sstore` returns `SSTORE_STORAGE_MODIFICATION = 2900` instead of `SSTORE_STORAGE_CREATION = 20000` for the 0→nonzero case — the missing 17100 is charged separately via the state-gas reservoir (which can spill into `gas_remaining`). The fork gate at `gas_cost.rs:434` (`if fork >= Fork::Amsterdam`) and the `increase_state_gas` guard at `vm.rs:547-551` (`debug_assert!(fork >= Fork::Amsterdam)`) both ensure the Amsterdam path is dormant at Prague.

**Similar structure to item #64's `PER_AUTH_BASE_COST = 7500`.** Reachable only under a hypothetical fork-gate inversion (D-class). The `gas_cost::sstore` Prague branch (`fork < Amsterdam`) returns the canonical `SSTORE_STORAGE_CREATION = 20000`, matching all other clients.

The other five clients do not implement EIP-8037 (besu carries it behind the Amsterdam gate: `SStoreOperation.java:114-119` calls `stateGasCostCalculator().chargeStorageSetStateGas` which is a no-op before Amsterdam; nethermind has `TEip8037` type-parameter generic, wired off for Prague).

## Refund-cap ordering

Refund cap `min(refund, gas_used / 5)` is applied post-execution in `state_transition` / equivalent, not in the SSTORE handler. All six clients agree:

- geth: `core/state_transition.go:620-626` — `gas_used = gasLimit - remaining`; `refund = min(totalRefund, gasUsed / RefundQuotient)`; then `RefundGas(refund)`.
- erigon: `txn_executor.go:604-629` — same formula; note erigon splits `GetRefund().Total()` vs `GetRefund().Regular` for the EIP-7928 block-access-list path but uses the same cap.
- revm: `crates/interpreter/src/gas.rs:118-119` — `refunded = min(refunded, spent / 5)` before the refund is returned to sender.
- besu: `AmsterdamGasCalculator.java:188` / `PragueGasCalculator.java:95` / `FrontierGasCalculator.java:589` — `maxRefundAllowance = totalConsumed / getMaxRefundQuotient()`; `London+` overrides the quotient to 5.
- nethermind: `RefundHelper.cs:17-19` — `Math.Min(spentGas / MaxRefundQuotientEIP3529, totalRefund)`.
- ethrex: `hooks/default_hook.rs:190-288` — `refund.min(gas_used / MAX_REFUND_QUOTIENT)`.

## SLOAD dynamic cost

Minor companion surface: SLOAD at Prague charges `COLD_SLOAD_COST = 2100` on first touch (and adds the slot to the access list) or `WARM_STORAGE_READ_COST = 100` on subsequent access. All six clients agree. SLOAD static cost is 0 across the board (the whole fee is in the dynamic/access-list branch).

## Fuzzing vectors

### F1 — sentry boundary: `gas_remaining = 2301` at SSTORE (warm slot, noop)

**Pre-state.** Address A storage slot K = `1`. Gas remaining at SSTORE start = 2301.
**Bytecode.** Push 1, push K, SSTORE.
**Expected.** All six clients pass the sentry (`2301 > 2300`), charge warm noop cost = 100. Remaining = 2201. No storage write.
**Divergence claim.** None.

### F2 — sentry boundary: `gas_remaining = 2300` exact

**Pre-state.** Same as F1.
**Expected.** All six halt with OOG (`gas ≤ 2300` → sentry). No storage write, no access-list add in geth/erigon (the sentry is the very first check).
**Divergence claim.** None — pure sentry boundary test.

### F3 — cold access with tight gas: `gas_remaining = 2299`

**Pre-state.** Slot K cold, storage empty. Gas = 2299.
**Expected.** All six OOG on sentry (`2299 ≤ 2300`). Slot K is NOT added to access list.
**Divergence claim.** None.

### F4 — cold SSTORE 0 → 0 (noop create)

**Pre-state.** Slot K cold, value = 0.
**Bytecode.** Push 0, push K, SSTORE.
**Expected.** Cold access cost 2100 + warm noop 100 = 2200. No refund. Slot is warmed. No storage write (new == current == 0).
**Divergence claim.** None.

### F5 — cold SSTORE 0 → 1 (create)

**Pre-state.** Slot K cold, value = 0. Gas = 30000.
**Expected.** Cold 2100 + create 20000 = 22100. No refund. Slot K is now warm. Storage K = 1.
**Divergence claim.** None.

### F6 — cold SSTORE 1 → 0 (clean clear, refund=4800)

**Pre-state.** Slot K cold, value = 1 (committed). Gas = 30000.
**Expected.** Cold 2100 + clean-reset (5000-2100) = 2100 + 2900 = 5000. Refund +4800. Storage K = 0.
**Divergence claim.** None.

### F7 — warm SSTORE 1 → 0 → 1 (recreate, refund -4800 + 2800 revert-to-nonzero)

**Pre-state.** Slot K cold (original=1). Sequence: SSTORE(K,0); SSTORE(K,1).
**Expected.**
- First SSTORE: cold-access 2100 + reset 2900 = 5000; refund += 4800.
- Second SSTORE: warm, dirty update (original=1, current=0, value=1); cost 100; refund adjustments:
  - original ≠ 0, current == 0, original ≠ current: refund -= 4800.
  - original == value, original ≠ 0: refund += 2800 (revert-to-nonzero).
- Net refund = 4800 - 4800 + 2800 = 2800.
**Divergence claim.** None — tests the three-way refund rollback and reversal refund in one transaction.

### F8 — warm SSTORE 0 → 1 → 0 (create then clear, refund = 19900 revert-to-zero)

**Pre-state.** Slot K cold (original=0). Sequence: SSTORE(K,1); SSTORE(K,0).
**Expected.**
- First SSTORE: cold 2100 + create 20000 = 22100; no refund.
- Second SSTORE: warm, dirty update (original=0, current=1, value=0); cost 100; refund += 19900 (revert to original=0, SSTORE_SET - SLOAD).
- Net refund = 19900.
**Divergence claim.** None — exercises revert-to-zero refund.

### F9 — warm SSTORE 0 → 1 → 2 → 0 (dirty clear, refund +4800)

**Pre-state.** Slot K cold (original=0). Sequence: SSTORE(K,1); SSTORE(K,2); SSTORE(K,0).
**Expected.**
- First: cold 2100 + create 20000 = 22100. No refund.
- Second: warm dirty 100. Refund changes: original=0 → not in the `localOriginalValue != 0` branch; revert-to-original check: original=0, new=2, original ≠ new → no revert refund. Net refund delta = 0.
- Third: warm dirty 100. Refund changes: original=0 → no +/-4800. Revert-to-original: new=0=original → `refund += 19900`. Net refund delta = +19900.
**Divergence claim.** None — tests three-step dirty transition that ends at original.

### F10 — OOG on cold SSTORE (journal rollback of access list)

**Pre-state.** Slot K cold, value = 0. Gas = 22099 (one less than needed for 22100 cold create).
**Expected.** All six halt with OOG. Frame journal is rolled back: slot K is NOT warm in the enclosing frame's access list. No refund. No storage write.
**Divergence claim.** None — but tests journal discipline. If one client forgot to roll back the access-list entry, subsequent SSTORE/SLOAD to the same slot in the enclosing frame would incorrectly pay warm cost. This is the ordering concern from item #63 restated for storage.

### F11 — REVERT mid-frame after SSTORE (access list preserved, refund rolled back)

**Pre-state.** Slot K cold, value = 1. Outer call, inner call does SSTORE(K,0) then REVERT.
**Expected.**
- Inner frame: cold 2100 + reset 2900 = 5000; refund += 4800.
- REVERT: storage write rolled back; refund += 4800 also rolled back; **access-list entry PRESERVED** (per EIP-2929).
- Outer frame: subsequent SSTORE(K, *) pays WARM cost.
**Divergence claim.** None — but re-verifies access-list-on-REVERT policy from item #55 for storage slots.

### F12 — SSTORE in STATICCALL frame

**Pre-state.** STATICCALL into a contract that SSTOREs.
**Expected.** All six halt the static frame with `ErrWriteProtection` / `OpcodeNotAllowedInStaticContext` / `ILLEGAL_STATE_CHANGE` / `StaticCallViolation`. Outer call receives status=0.
**Divergence claim.** None.

### F13 — refund cap saturation (many clears in small gas)

**Pre-state.** Tx with gas_limit = 40000. Transfer txs 21000 base + ~12000 execution that triggers 100000 refund.
**Expected.** refund capped at `gas_used / 5 = ~6600`; residual 93400 refund discarded.
**Divergence claim.** None — tests the cap formula and that all six apply the 1/5 quotient (not 1/2).

### F14 — refund cap at EIP-3529 boundary exact

**Pre-state.** gas_used = 100000, raw refund = 20000.
**Expected.** All six: capped refund = min(20000, 100000/5) = min(20000, 20000) = 20000. Full refund granted.
**Divergence claim.** None — tests integer truncation direction of the cap.

### F15 — warm SSTORE during a TSTORE/SSTORE interleave

**Pre-state.** Sequence: TSTORE(K,1); SSTORE(K,1). TSTORE must not warm persistent slot K.
**Expected.**
- TSTORE: transient storage unaffected by access list (item #58).
- SSTORE: cold 2100 + create 20000 = 22100; slot K was NOT warm.
**Divergence claim.** None — re-verifies item #58's assertion that transient ≠ persistent for access-list purposes.

### F16 — self-SSTORE via DELEGATECALL (storage belongs to outer, not delegate)

**Pre-state.** Outer contract A with slot K = 0. A DELEGATECALLs into B; B executes SSTORE(K, 1).
**Expected.** Storage write goes to A (the delegatecall's `recipientAddress`). Access-list entry is `(A, K)`. All six clients uniform.
**Divergence claim.** None — re-verifies DELEGATECALL storage-target semantics from item #63.

### F17 — SSTORE on 7702-delegated account's storage slot

**Pre-state.** EOA E has `0xef0100||D` delegation. Someone CALLs E; E's frame SSTOREs slot K.
**Expected.** Storage write goes to E, not D (the code runs under E's storage namespace via 7702 semantics). Access list entry `(E, K)`.
**Divergence claim.** None — exercise of item #10/item #63 cross-check.

### F18 — SLOAD cold/warm pricing

**Pre-state.** Slot K cold, value = 0.
**Bytecode.** SLOAD(K) twice.
**Expected.** First SLOAD: 2100 (cold). Second: 100 (warm). All six uniform.
**Divergence claim.** None — companion baseline for #15/#16.

### F19 — SSTORE with access-list pre-warm via tx access list (EIP-2930)

**Pre-state.** Tx is 0x01 with access-list `[(A, [K])]`. A has slot K = 1. Bytecode: SSTORE(K, 0).
**Expected.** Slot K is warm at SSTORE time. Cost = 2900 (clean reset, no cold adder). Refund +4800.
**Divergence claim.** None — tests intrinsic access-list interaction with SSTORE pricing.

## No D-class finding this item

All six clients converge on identical SSTORE gas + refund semantics at Prague for every case in the EIP-2200 state machine × EIP-2929 cold/warm cross-product. The only per-client implementation variability is the micro-ordering of sentry-check / warm-up / cost-deduct / refund-update within the handler, all of which end with identical observable state due to journal rollback on OOG.

ethrex's dormant EIP-8037 state-gas reservoir is the only noteworthy finding, but it is fork-gated identically to item #64's dormant `PER_AUTH_BASE_COST = 7500` and has the same D-class reachability (requires a fork-gate bug to activate at Prague).

**Re-confirms:**
- Item #55 (access-list journaling on REVERT vs exceptional halt) extended to storage slots.
- Item #58 (transient storage does not warm persistent storage access list).
- Item #63 (DELEGATECALL / 7702 storage namespace).
- Item #64 (dormant Amsterdam constants in ethrex).
