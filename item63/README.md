# Item #63 — CALL / CALLCODE / DELEGATECALL / STATICCALL at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the four message-call opcodes at Prague. Every surface that could shift a gas cost, mutate access-list state differently, or diverge on observable outcome was compared line-for-line across geth / erigon / besu / nethermind / ethrex / revm-reth.

## Surfaces audited

1. Static-context value-transfer rejection (`CALL` with `value ≠ 0` while `readOnly`).
2. `CALLCODE` exemption from the above (value is nominal, no balance moves).
3. `DELEGATECALL` / `STATICCALL` value semantics (apparent value inherited / forced zero).
4. Value-transfer gas (`CallValueTransferGas = 9000`).
5. New-account surcharge (`CallNewAccountGas = 25 000`) — applies to `CALL` only, and only when value is transferred post-Spurious Dragon (EIP-161 empty-account definition).
6. EIP-2929 warm/cold target access (warm 100 / cold 2600; additional-cold 2500 when the access-list base warm already paid).
7. **EIP-7702 delegation resolution**: when target code begins `0xef0100`, the delegated address is warmed (warm 100 / cold 2600) and its bytecode substituted into the child frame.
8. EIP-150 `63/64` gas forwarding ceiling.
9. `CallStipend = 2300` added to forwarded gas iff value is transferred.
10. Memory-expansion charge (input + output windows).
11. Depth-1024 soft failure (frame returns `0` on stack, does *not* consume forwarded gas).
12. Caller balance check vs `transferValue` (same soft-failure semantics).
13. Snapshot / journal discipline on child-frame revert (access-list entries created in the opcode must survive if the CHILD reverts, and must revert if the CURRENT frame exceptionally halts after having created them).
14. EIP-3541 reject `0xEF`-prefixed *code*, but **not** applied to call targets — only creation.
15. EIP-8037 (Amsterdam) state-gas reservoir interaction with `CallNewAccountGas`. Gated: post-Prague this is dormant.
16. EIP-7907 (Osaka) large-contract access surcharge on the *target code*. Gated: post-Prague this is dormant.

Result: no single surface produced a 5-of-6-vs-1 split under the Prague fork gate. The audit **does** expose ordering differences between clients, but every ordering path terminates in the same observable state owing to access-list journaling.

## Per-client order of operations (CALL)

| Step | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| static+value reject | last (in `opCall` post-gas) | first | first | first | first (subclass `execute`) | first |
| cold target warm (+2500) | early | after value+memory | early | after value+memory | inside `staticCost` | via `eip7702_get_code` |
| delegation warm (+100/+2600) | after target warm | after target warm | after stateless/stateful | after target warm | inside `calculateCodeDelegationResolutionGas` | inside `eip7702_get_code` |
| value cost (+9000) | via `gasCall` | first explicit charge | inside stateless | after static-check | inside `staticCost` | inside `gas_cost::call` |
| new-account (+25 000) | via `gasCall` (Empty+value) | return-early path inside `load_account_delegated` | inside stateful | `chargesNewAccount` (IsDead+value) | inside `callOpCost` | inside `gas_cost::call` |
| memory expansion | `callGas` | `resize_memory` | stateless | `UpdateMemoryCost` | `memoryExpansionGasCost` | before `gas_cost::call` |
| 63/64 + stipend | `callGas` | `call_stipend_reduction` | at end | at end | `gasAvailableForChildCall` | inside `gas_cost::call` |
| depth / balance | pre-frame-enter | pre-frame-enter | pre-frame-enter | pre-frame-enter (soft fail) | pre-frame-enter | pre-frame-enter |

**File anchors.** geth `core/vm/operations_acl.go:254-312` + `core/vm/gas_table.go:380-414` + `core/vm/instructions.go:740-865`. revm `crates/interpreter/src/instructions/contract.rs:119-280` + `.../call_helpers.rs:53-186` + `crates/context/src/journal/inner.rs:741-775`. erigon `execution/vm/operations_acl.go:319-436` + `execution/vm/gas_table.go:437-552` + `execution/vm/instructions.go:1087-1167`. nethermind `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Call.cs:100-325`. besu `evm/.../operation/CallOperation.java:90-96` + `AbstractCallOperation.java:182-300` + `gascalculator/PragueGasCalculator.java:112-131`. ethrex `crates/vm/levm/src/opcode_handlers/system.rs:30-444` + `crates/vm/levm/src/utils.rs:249-278`.

## Static-context value-transfer — rejection point is observably identical

All six clients reject `CALL(value ≠ 0)` inside a `readOnly` frame as an **exceptional halt** (geth `ErrWriteProtection`, revm `CallNotAllowedInsideStatic`, erigon `ErrWriteProtection`, nethermind `StaticCallViolation`, besu `ILLEGAL_STATE_CHANGE`, ethrex `OpcodeNotAllowedInStaticContext`). Exceptional halt consumes the child frame's entire remaining gas in all six. `CALLCODE` is exempt in all six (geth/erigon condition is the opcode not being `CALLCODE`; revm/ethrex/besu place the check on the `CALL` handler only; nethermind's `typeof(TOpCall) != typeof(OpCallCode)` guard is explicit).

### Ordering does not leak state

geth is the only client that warms the cold target **before** the static-value check. On a rejected static-context CALL with cold target:

- geth: journal adds target to access list → charges 2500 → charges 9000 → opCall inspects `readOnly && !value.IsZero()` → `ErrWriteProtection`.
- revm / erigon / nethermind / besu / ethrex: reject first, no warming.

When `ErrWriteProtection` fires, the halting frame's journal is reverted — the access-list entry added by the opcode is rolled back. The parent (STATICCALL'ing) frame sees the child-frame gas burned and zero on the stack. No divergence in observable state.

## EIP-7702 delegation resolution

Single-hop resolution everywhere:

- geth: `types.ParseDelegation(stateDB.GetCode(addr))` returns `(ok, delegateAddr)`; if `ok` the delegate is warmed once via the access-list helper.
- revm `journal/inner.rs:762-772`: `Bytecode::eip7702_address` extracts the 20-byte suffix; `load_account_optional` is called once on that address.
- erigon `vm.GetDelegatedDesignation(addr)`: pattern match on `0xef0100`, warm once.
- nethermind `CodeInfoRepository.TryGetDelegation`: single pattern match, warm once via `ConsumeAccountAccessGas`.
- besu `CodeDelegationHelper.getTargetAddress`: single resolution, warm once via `frame.warmUpAddress`.
- ethrex `get_authorized_address_from_code`: single extraction, warm once via `accrued_substate.add_accessed_address`.

No client recurses into a chain of delegations. Consistent with EIP-7702 spec §"Delegation designation (single-hop)".

Prague-specific cost breakdown:
- Target cold 2600 / warm 100 (uniform).
- Delegate cold 2600 / warm 100 (uniform).
- Applies to `CALL`, `CALLCODE`, `DELEGATECALL`, `STATICCALL` in all six clients — delegation is on the *code source*, not a property of the opcode variant.

## New-account surcharge

All six apply `CallNewAccountGas = 25 000` **only** when: (a) opcode is `CALL`, (b) `value > 0`, (c) target is "empty" per EIP-161 post-Spurious Dragon. Empty-account definitions:

- geth `core/state/statedb.go:Empty`: `nonce == 0 && balance == 0 && code == emptyHash`.
- revm `Account::is_empty`: nonce 0, balance 0, code_hash empty.
- erigon `intraBlockState.Empty`: identical.
- nethermind `WorldState.IsDeadAccount`: nonce 0, balance 0, code empty (distinct from `!AccountExists`; pre-Spurious uses `!AccountExists`).
- besu `Account.isEmpty`: same triple.
- ethrex `address_is_empty`: same triple.

No divergence.

## Call stipend

All six add `2300` to the forwarded `gas_limit` when value is transferred, **after** the 63/64 reduction, and consume it from the parent only if the child actually uses it (child-frame accounting, uniform).

## Depth + balance soft failure

All six treat depth≥1024 and `balance < value` as **soft failure**: forwarded gas (including stipend) is refunded to parent, zero pushed on stack, no exceptional halt. geth `core/vm/evm.go:Call`, revm `context/src/handler/call.rs:pre_call_check`, erigon `execution/vm/evm.go:Call`, nethermind inline at `EvmInstructions.Call.cs:228-256`, besu `AbstractCallOperation.java:282-296`, ethrex `generic_call` → `handle_insufficient_balance`. Uniform.

## Journal / snapshot discipline on child revert

A child-frame `REVERT` must retain access-list entries created by opcodes **inside the child** per EIP-2929. All six clients implement this via a separate access-list journal that is NOT reverted on child `REVERT` (only on child exceptional halt). Uniform — verified cross-client at item #44.

## EIP-8037 and EIP-7907 under Prague

Both EIPs are present in code but gated behind `fork >= Amsterdam` / `spec.IsEip7907Enabled`. Under Prague the branches are dead. Several clients (ethrex, nethermind) have the state-gas interaction plumbed but guarded. No observable effect in Prague execution.

## Fuzzing vectors

All vectors target Prague. "Pre-state" lists only non-zero fields. Every F-vector's claim is **no divergence** — these exist to verify the audit.

### F1 — static-context `CALL(value=1)` with cold target

**Pre-state.** EOA `0xAA…` → contract `C1` (runs STATICCALL into `C2`). `C2` contains a single `CALL(gas=100000, to=0xBB…, value=1, …)`. `0xBB…` has no code, no balance, no nonce. Tx access-list: [] (target cold).

**Trigger.** Transaction from EOA → `C1`.

**Per-client expected outcome.** `C2`'s CALL exceptionally halts the `C2` frame. All six consume the `C2` forwarded gas, push 0 on `C1`'s stack, and C1 continues. No state change.

**Divergence claim.** None — verifies the ordering difference in geth's access-list warming is not observable.

### F2 — `CALL(value=0)` to cold target with tight gas

**Pre-state.** EOA → `C1`. `C1` performs `CALL(gas=2800, to=0xBB, value=0, …)`. `0xBB` is cold, no code.

**Trigger.** Tx. Gas calibrated so: cold-access (2600) + base fits; no value cost; 63/64 still leaves non-zero.

**Per-client expected outcome.** Call succeeds, child frame enters with tiny gas, returns immediately (empty code), OK. Exact `gasLeft` identical across all six.

**Divergence claim.** None — verifies cold-access bookkeeping is uniform.

### F3 — `CALL` to EIP-7702 delegated account, cold delegate

**Pre-state.** `0xDD` has code `0xef0100 || 0xEE20Bytes` (EOA with 7702 delegation designator). `0xEE` has runnable code. `0xDD` is warm (in access list), `0xEE` is cold.

**Trigger.** `C1` performs `CALL(gas=200000, to=0xDD, value=0, …)`.

**Per-client expected outcome.** All six charge 100 (warm target) + 2600 (cold delegate) = 2700 extra beyond the regular call base; execute `0xEE`'s bytecode with `0xDD` as executingAccount. Post-state identical.

**Divergence claim.** None — verifies uniform EIP-7702 single-hop resolution across all four call variants.

### F4 — `STATICCALL` to EIP-7702 delegate; delegate writes

**Pre-state.** `0xDD` → delegates to `0xEE`. `0xEE` contains `SSTORE`.

**Trigger.** `C1` does `STATICCALL(gas, to=0xDD)`. Child runs in STATIC; `SSTORE` attempts.

**Per-client expected outcome.** Child frame exceptional halt (ErrWriteProtection / equivalent). All gas consumed. `0xDD`'s storage unchanged. Access-list state: `0xDD` warm, `0xEE` warm (both retained — warming via opcode survives the child's exceptional halt only if the warming happened in the PARENT, which it did for the call-opcode warming; the SSTORE's access-list entries added INSIDE the child are reverted).

**Divergence claim.** None — this vector verifies access-list retention across the access-list-vs-frame-revert boundary is uniform.

### F5 — `CALL(value=1)` where `balance < value`

**Pre-state.** `C1` balance = 0. `C1` does `CALL(gas=50000, to=0xBB, value=1, …)`.

**Trigger.** Tx.

**Per-client expected outcome.** All six: soft failure — target warmed, `CallValueTransferGas` charged (9000), `CallStipend` refunded because child not entered (`handle_insufficient_balance`), push 0, continue. Exact `gasLeft` identical.

**Divergence claim.** None — verifies the gas accounting for the soft-failure path is uniform. Key subtlety: the 9000 is charged before the balance check in all six.

### F6 — new-account surcharge on `CALL(value)` to empty cold target

**Pre-state.** `0xBB` — no code, no nonce, no balance (pristine). Cold.

**Trigger.** `C1` does `CALL(gas=200000, to=0xBB, value=1, …)`.

**Per-client expected outcome.** All six: cold-access 2600 + value 9000 + new-account 25 000 = 36 600 base surcharge, plus 63/64 reduction, plus 2300 stipend. `0xBB` becomes funded account (balance=1, nonce=0). Exact gas and resulting state identical.

**Divergence claim.** None — verifies `CallNewAccountGas` triggering conditions are uniform.

### F7 — `DELEGATECALL` propagating apparent value

**Pre-state.** `C1` entered with `CALLVALUE=42`. `C1` does `DELEGATECALL(gas, to=C2, …)`. `C2` reads `CALLVALUE` and stores it.

**Trigger.** Tx with `value=42` into `C1`.

**Per-client expected outcome.** All six: `C2`'s `CALLVALUE` reads 42 (apparent-value propagation). `C2`'s `CALLER` reads the EOA (not `C1`). No balance transfer. `C2`'s storage gets 42.

**Divergence claim.** None — verifies DELEGATECALL apparent-value semantics uniform.

### F8 — `CALLCODE(value=1)` inside STATIC context

**Pre-state.** As F1, but child `C2` uses `CALLCODE` instead of `CALL`.

**Trigger.** Tx.

**Per-client expected outcome.** All six: CALLCODE is **not** rejected in STATIC context (no balance moves — value is nominal only, used to populate `CALLVALUE` of the callee running in `C2`'s context). Charge proceeds as `CALL(value=1)`. `C2`'s balance unchanged.

**Divergence claim.** None — verifies `CALLCODE` exemption is consistent across all six.

### F9 — CALL to precompile (cold / warm)

**Pre-state.** Access list does not include `0x0000…01` (ecrecover). `C1` calls ecrecover with valid input.

**Trigger.** Tx.

**Per-client expected outcome.** All six: precompile accounts are warm-listed per EIP-2929 txn access list (warm 100). Ecrecover returns recovered address. Gas usage identical.

**Divergence claim.** None — verifies precompile warm-listing at Prague is uniform.

### F10 — `CALL` at exactly `gas = 2600` to cold target (Berlin edge)

**Pre-state.** `C1` reaches CALL with `gasRemaining = 2600`. Target cold, no value.

**Trigger.** Tx.

**Per-client expected outcome.** All six: cold-access charge 2600 succeeds, leaving 0. 63/64 rule sends 0 gas to child. Child enters with 0 gas, immediately halts (OOG on first op, or returns empty if empty code). Uniform.

**Divergence claim.** None — tests the `skip_cold_load` boundary in revm (`additional_cold_cost` threshold) against other clients' equivalent logic.

### F11 — `CALL` to self with value (no balance change, still charge)

**Pre-state.** `C1` balance 100. `C1` does `CALL(gas, to=C1, value=10, …)`.

**Trigger.** Tx.

**Per-client expected outcome.** Self-CALL is **not** special-cased. Charge 9000 value + 100 warm (self is txn-warm). Child `C1` enters with `CALLVALUE=10` but `C1`'s net balance unchanged. No `CallNewAccountGas` (self is not empty).

**Divergence claim.** None — verifies no self-call optimization skews the cost.

### F12 — `CALL` to target whose code is exactly `0xEF0100…` (not a full 23-byte delegation)

**Pre-state.** `0xDD` has code `0xef0100` (3 bytes only — malformed delegation stub).

**Trigger.** `C1` does `CALL(gas, to=0xDD, value=0, …)`.

**Per-client expected outcome.** `code_has_delegation` must return `false` for code shorter than 23 bytes in all six. Child frame executes the 3-byte snippet (INVALID opcode or similar). No delegation cost charged.

**Divergence claim.** None — verifies the length-23 guard is uniform. geth `types.ParseDelegation`, revm `Bytecode::eip7702_address`, erigon `GetDelegatedDesignation`, nethermind `TryGetDelegation`, besu `CodeDelegationHelper.hasCodeDelegation`, ethrex `code_has_delegation`.

## No D-class finding this item

Every ordering difference between clients either terminates in the same observable state (access-list journaling neutralises warming-vs-check order) or is gated on a post-Prague spec (EIP-8037, EIP-7907). The EIP-7702 delegation resolution is source-text-equivalent across all six once renamed variables are reconciled.

**Re-confirms:** nothing prior.
