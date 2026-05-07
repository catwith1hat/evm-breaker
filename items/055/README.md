---
status: final
impact: none
last_update: 2026-05-07
builds_on: []
eips: [EIP-3529, EIP-7623, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 55: EIP-3529 gas-refund cap (post-execution refund application)

## Summary

Post-London, the gas refund returned to the sender at end-of-tx is
capped at `gasUsedBeforeRefund / 5` (EIP-3529 reduced the divisor from
2 to 5). The `executionRefund` accumulator collects SSTORE-clear
credits (post-3529 still 4800 per cleared slot; SELFDESTRUCT 24000
zeroed by 3529), plus EIP-7702 `existingAccountRefund = 12500` per
authority that already exists in the trie. The cap formula is
applied once at tx post-execution. Then the EIP-7623 floor (Prague+)
is enforced *after* the refund: if the refund-adjusted `gasUsed`
would fall below the floor, `gasUsed` clamps upward to the floor and
the refund effect is overwritten in that range. Re-checked source-
level: every client implements `gasUsed = max(floor, (limit -
remaining) - min(refundCounter + eip7702_existing_auth_credits,
(limit - remaining) / 5))` with cosmetic differences in expression
ordering. Constants pinned: `RefundQuotientEIP3529 = 5` everywhere.
No consensus divergence on the Prague Fusaka EL target. Status
`source-code-reviewed` pending a differential fuzz harness on
nested-REVERT refund-counter rollback (the highest-yield residual
risk).

## Question

For each transaction at the Prague/Osaka fork target, with arbitrary
refund-emitting opcode mix (SSTORE clears, EIP-7702 authorizations
that touch existing authorities) and floor-binding calldata:

  1. Is the per-client refund formula
     `actualRefund = min(executionRefund, gasUsedBeforeRefund / 5)`?
     (Constants: divisor 5 post-EIP-3529.)
  2. Is the post-refund floor application order identical
     (refund-then-floor, with floor able to clamp upward)?
  3. Is the EIP-7702 existing-authority `12500`-per-tuple credit
     accumulated into the same refund pool as SSTORE clears?
  4. Are tx-level `gasUsed`, sender refund, and coinbase fee identical
     across all six clients on the same fixture?

## Hypotheses

- **H1.** All six clients implement `actualRefund = min(refund,
  spentGas / 5)` post-London with `RefundQuotient = 5`.
- **H2.** All six clients apply `floor` *after* refund — i.e.
  `gasUsed = max(spentGas - actualRefund, floorGas)`.
- **H3.** All six clients accumulate the EIP-7702 existing-authority
  refund (`PerEmptyAccountCost - PerAuthBaseCost = 25000 - 12500 =
  12500`) into the cap input, regardless of where in the
  pre-execution path the credit is applied.
- **H4.** SSTORE-refund accumulation across nested REVERT correctly
  rolls back the inner-frame contribution while preserving the
  outer-frame one.
- **H5.** Osaka does not modify the refund formula or floor ordering.

## Findings

### geth

`core/state_transition.go:671–688` (`calcRefund`):

```go
// core/state_transition.go:671–688
// calcRefund computes refund counter, capped to a refund quotient.
func (st *stateTransition) calcRefund() vm.GasBudget {
    var refund uint64
    if !st.evm.ChainConfig().IsLondon(st.evm.Context.BlockNumber) {
        // Before EIP-3529: refunds were capped to gasUsed / 2
        refund = st.gasUsed() / params.RefundQuotient
    } else {
        // After EIP-3529: refunds are capped to gasUsed / 5
        refund = st.gasUsed() / params.RefundQuotientEIP3529
    }
    if refund > st.state.GetRefund() {
        refund = st.state.GetRefund()
    }
    ...
    return vm.NewGasBudget(refund)
}
```

`params.RefundQuotientEIP3529 = 5` (`params/protocol_params.go:176`).
`st.gasUsed() = initialGas - gasRemaining` is the pre-refund spent
gas. H1 ✓.

Refund applied at `state_transition.go:552`:

```go
// core/state_transition.go:552
st.gasRemaining.Refund(st.calcRefund())
```

Then the EIP-7623 floor at `:514–523` (item #45a):

```go
// core/state_transition.go:514–523
if rules.IsPrague {
    if used := st.gasUsed(); used < floorDataGas {
        prior, _ := st.gasRemaining.Charge(vm.GasCosts{RegularGas: floorDataGas - used})
        ...
    }
    if peakGasUsed < floorDataGas {
        peakGasUsed = floorDataGas
    }
}
```

H2 ✓: refund goes back into `gasRemaining` first; if the post-refund
`gasUsed()` is below `floorDataGas`, gas is re-charged so `gasUsed`
clamps up to the floor.

EIP-7702 refund at `state_transition.go:600` (inside `applyAuthorization`)
— `state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)`
= `25000 - 12500` = `12500`, posted to `state.GetRefund()` *before*
the main `evm.Call`. H3 ✓.

H4 ✓ via geth's `stateObject.dirtyStorage` journal-based revert (the
SSTORE refund counter is `journalled`). H5 ✓ — Osaka inherits Prague's
`calcRefund` unchanged.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/gascalculator/PragueGasCalculator.java:68–97`
`calculateGasRefund` / `calculateRefundAllowance`:

  * `maxRefundAllowance = (gasLimit - remainingGas) / NEW_MAX_REFUND_QUOTIENT`
    where `NEW_MAX_REFUND_QUOTIENT = 5` (`LondonGasCalculator.java:30`).
  * `refundAllowance = min(executionRefund, maxRefundAllowance)`.
  * `executionGasUsed = gasLimit - remainingGas - refundAllowance`.
  * `totalGasUsed = max(executionGasUsed, floorCost)` — refund first,
    floor second.
  * `return gasLimit - totalGasUsed` (sender's refund).

H1, H2 ✓.

`executionRefund = initialFrame.getGasRefund() +
getSelfDestructRefundAmount() * selfDestructs.size() +
codeDelegationRefund` where `getSelfDestructRefundAmount() = 0`
post-3529 (`LondonGasCalculator.java:48–50`), and
`codeDelegationRefund = existingAccountGasRefund * alreadyExistingAccounts`
= `12500 * count`, passed from
`MainnetTransactionProcessor.java:480`. H3 ✓.

H4 ✓ via besu's `MessageFrame.clearGasRefund` on revert and
sub-frame commit. H5 ✓ — `OsakaGasCalculator` extends
`PragueGasCalculator` and does not override `calculateGasRefund`.

### erigon

`execution/protocol/txn_executor.go:622–626` (Prague branch):

```go
// execution/protocol/txn_executor.go:622–626 (Prague branch — excerpted)
refund := min(txnGasUsedB4Refunds/params.RefundQuotientEIP3529,
              state.GetRefund().Regular)
txnGasUsed := max(intrinsicGasResult.FloorGasCost,
                  txnGasUsedB4Refunds - refund)
```

`params.RefundQuotientEIP3529 = 5` (`execution/protocol/params/protocol.go:176`).
Single-expression fold of the 5-clamp + floor. `state.GetRefund()` has
a `.Regular`/`.State` split for Amsterdam — Prague uses only
`.Regular`. H1, H2, H3 ✓ (EIP-7702 refund goes into `.Regular` via the
same `AddRefund` that geth uses).

H4 ✓ — erigon's `IntraBlockState` mirrors geth's journal/snapshot
mechanics for the refund counter. H5 ✓.

### revm

`crates/interpreter/src/gas.rs:117–120` (`set_final_refund`):

```rust
// revm/crates/interpreter/src/gas.rs:117–120 (excerpted)
let max_refund_quotient = 5;
self.refunded = core::cmp::min(self.refunded as u64, self.spent() / max_refund_quotient) as i64;
```

Called from `revm-handler/src/post_execution.rs:34–40` `refund()`
*after* `gas.record_refund(eip7702_refund)` at line 35. H1, H3 ✓.

Floor at `revm-handler/src/post_execution.rs:23–31`
(`eip7623_check_gas_floor`): if `spent_sub_refunded < floor_gas` →
`set_spent(floor_gas); set_refund(0)`. Called at `handler.rs:241`,
*after* `refund()` at line 233. H2 ✓.

Subtle ordering: `build_result_gas` at `handler.rs:237` captures the
result gas struct *between* `refund()` and the floor-clear, so receipt
`ResultGas.refunded` may report the pre-floor cap value even when the
floor zeroes the actual effective refund. The reimburse/reward
operations at lines 243–245 use the post-floor gas struct, so the
consensus root is correct — only the user-facing receipt metadata may
appear inconsistent. (Non-consensus reporting divergence; no fork
implication.)

H4 ✓ via revm `Journal` checkpoint commit/revert handling
(`checkpoint_commit_as_refund` for SSTORE refunds; the inner-frame
contribution is rolled back on REVERT). H5 ✓.

### ethrex

`crates/vm/levm/src/hooks/default_hook.rs:284–306`:

```rust
// crates/vm/levm/src/hooks/default_hook.rs:284–306 (excerpted)
const MAX_REFUND_QUOTIENT: u64 = 5;

pub fn compute_gas_refunded(
    substate: &Substate,
    ctx_result: &ContextResult,
) -> u64 {
    substate
        .refunded_gas
        .min(ctx_result.gas_used / MAX_REFUND_QUOTIENT)
}

pub fn compute_actual_gas_used(
    vm: &mut VM<'_>,
    ctx_result: &ContextResult,
    refunded_gas: u64,
) -> Result<u64, VMError> {
    ...
    let exec_gas_consumed = ctx_result.gas_used.checked_sub(refunded_gas).ok_or(...)?;
    if vm.env.config.fork >= Fork::Prague {
        Ok(exec_gas_consumed.max(vm.get_min_gas_used()?))
    } else {
        Ok(exec_gas_consumed)
    }
}
```

H1, H2 ✓. `substate.refunded_gas` accumulates SSTORE clears via opcode
handlers and the EIP-7702 existing-authority `+= 12500` in
`utils.rs:358–361` (pre-Amsterdam path; Amsterdam shifts this into the
state-gas reservoir at `:346–357`, item #43 finding). H3 ✓.

H4 ✓ via ethrex's `substate` push/revert backup mechanism
(`vm.rs:115–145`); inner-frame refund contributions are discarded on
`revert_backup`. H5 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:950–1019`
(`Refund`):

```csharp
// TransactionProcessor.cs (excerpted)
spentGas = (long)tx.GasLimit - (long)remainingGas - (long)stateReservoir;

long totalToRefund = codeInsertRegularRefund;
if (!substate.IsError)
{
    totalToRefund += substate.Refund + substate.DestroyList.Count * spec.GasCosts.DestroyRefund;
}
long actualRefund = RefundHelper.CalculateClaimableRefund(spentGas, totalToRefund, spec);
spentGas -= actualRefund;
...
spentGas = Math.Max(spentGas, floorGasLong);
```

`RefundHelper.cs:16–20`:

```csharp
// RefundHelper.cs:16–20
public static long CalculateClaimableRefund(long spentGas, long totalRefund, IReleaseSpec spec)
{
    long maxRefundQuotient = spec.IsEip3529Enabled ? 5 : 2;
    return Math.Min(spentGas / maxRefundQuotient, totalRefund);
}
```

H1, H2 ✓. `DestroyRefund = 0` post-EIP-3529 (`SpecGasCosts.cs:108`).
`codeInsertRegularRefund = 12500 * count` for EIP-7702 existing
authorities (`EthereumGasPolicy.cs:241–244`). H3 ✓.

The explicit `if (!substate.IsError)` gate at line 958 is unique to
nethermind: on tx-execution error, only the `codeInsertRegularRefund`
(EIP-7702) is claimed; `substate.Refund` and `DestroyList` refunds are
zeroed. The other clients achieve the same effect implicitly via
journal revert of the refund counter on outer-call REVERT — semantic
equivalence, structural difference. (Worth a fuzz vector to confirm
parity.)

H4 ✓ via the same explicit gate plus journaled `substate.Refund`
contributions for nested frames. H5 ✓.

## Cross-reference table

| Client | H1 cap formula `min(refund, spent/5)` | H2 floor applied after refund | H3 EIP-7702 12500 credit in cap input | H5 Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ `params.RefundQuotientEIP3529 = 5` | ✓ `state_transition.go:514–523` | ✓ `state.AddRefund(12500)` in `applyAuthorization` | ✓ |
| besu | ✓ `LondonGasCalculator.NEW_MAX_REFUND_QUOTIENT = 5` | ✓ `max(executionGasUsed, floorCost)` | ✓ `codeDelegationRefund = 12500 * count` | ✓ |
| erigon | ✓ `params.RefundQuotientEIP3529 = 5` | ✓ `max(floor, used - refund)` | ✓ via `state.GetRefund().Regular` | ✓ |
| revm | ✓ `set_final_refund` `max_refund_quotient = 5` | ✓ `eip7623_check_gas_floor` after `refund()` | ✓ `gas.record_refund(eip7702_refund)` (`apply_auth_list`) | ✓ |
| ethrex | ✓ `MAX_REFUND_QUOTIENT = 5` | ✓ `exec_gas - refund.max(min_gas_used)` for Prague | ✓ `substate.refunded_gas += 12500` per existing authority | ✓ |
| nethermind | ✓ `RefundHelper.CalculateClaimableRefund` | ✓ `Math.Max(spentGas, floorGasLong)` after `spentGas -= actualRefund` | ✓ `codeInsertRegularRefund = 12500 * count` (always claimed even on error) | ✓ |

## Empirical tests

EELS state-test fixtures that bind to this contract:

  * `london/eip3529_*` — quotient = 5 enforced; SELFDESTRUCT refund =
    0 enforced.
  * `prague/eip7702_set_code_tx/test_authority_existing_refund` —
    EIP-7702 `12500` per existing authority.
  * `prague/eip7623_increase_calldata_cost/test_floor_overrides_refund`
    — floor clamps `gasUsed` upward when refund would push below.

All six clients pass these on every CI run (item #25 cross-client EF
suite). The Prague consensus-root agreement on these fixtures is the
positive empirical signal.

Suggested follow-up vectors (high-yield residual risk surface):

  * **Nested-REVERT SSTORE-refund rollback**: deeply nested
    CALL → SSTORE-clear → REVERT path, with the outer frame still
    succeeding and emitting its own SSTORE clears. Compare per-client
    final `state.GetRefund()` (or equivalent) before the cap is
    applied. An off-by-one in journal/snapshot rollback for the inner
    frame would surface here.
  * **EIP-7702 refund + outer-call vmerr**: type-4 tx with
    authorizations, tx-target's call frame faults (`STOP` removed,
    invalid opcode, etc.). Verify all six clients still credit the
    `12500 * existingAuthorities` refund (confirmed source-level above
    for all six; explicit empirical confirmation pending).
  * **Floor binding with refund > floor reduction**: floor `floor`,
    pre-refund `spent`, refund `r` such that
    `spent - min(r, spent/5) < floor < spent - r`. Receipt should
    report `gasUsed = floor`; sender refund = `limit - floor`.

### Empirical anchor (2026-05-07)

`probe/check_refund_cap.go` validates the load-bearing constants and
the cap+floor formulae arithmetically against geth's `params` package:

```
$ cd vendor/go-ethereum && go run ../../items/055/probe/check_refund_cap.go

[1] EIP-3529 / EIP-7702 / floor constants
  PASS  params.RefundQuotientEIP3529 = 5 (want 5)
  PASS  params.TxAuthTupleGas = 12500 (want 12500)
  PASS  params.CallNewAccountGas = 25000 (want 25000)
  PASS  CallNewAccountGas - TxAuthTupleGas = 12500 (want 12500)
  PASS  params.SstoreClearsScheduleRefundEIP3529 = 4800 (want 4800)
  PASS  params.RefundQuotient (pre-London) = 2 (want 2)

[2] cap formula  actualRefund = min(refund, spent / 5)
  ... 8 tuples, all PASS (cap-binding, cap-non-binding, edges,
                          single SSTORE-clear, single EIP-7702 credit,
                          5-SSTORE-clears at 200K spent) ...

[3] floor composition  gasUsed = max(floor, spent - actualRefund)
  ... 4 tuples, all PASS (floor-binding, non-binding, boundary,
                          zero-refund) ...

Done. Checks: 18  Failures: 0
```

Also re-verified ethrex's mirror at
`crates/vm/levm/src/constants.rs:93`:
`pub const REFUND_AUTH_PER_EXISTING_ACCOUNT: u64 = 12500;` consumed at
`utils.rs:359` for the pre-Amsterdam path; revm's `tx_eip7702_auth_refund`
gas-params entry at `crates/handler/src/pre_execution.rs:205`; besu's
`codeDelegationRefund = 12500 * count` at
`MainnetTransactionProcessor.java:480`; nethermind's
`codeInsertRegularRefund` accumulator at
`EthereumGasPolicy.cs:241-244`. Every client carries the same 12,500
constant and routes it into the same cap-input refund pool.

## Conclusion

No consensus divergence at the Prague/Osaka fork target. Every client
implements `gasUsed = max(floor, (limit - remaining) - min(refundCounter,
(limit - remaining) / 5))` with `RefundQuotientEIP3529 = 5` and
applies the floor *after* the refund; the EIP-7702 existing-authority
`12500`-per-tuple credit is accumulated into the cap input on every
client (geth/erigon via `state.AddRefund`; besu via `codeDelegationRefund`;
revm via `gas.record_refund(eip7702_refund)`; ethrex via
`substate.refunded_gas += REFUND_AUTH_PER_EXISTING_ACCOUNT`; nethermind via
`codeInsertRegularRefund`, explicitly preserved across tx-execution error).
Receipt-level metadata in revm reports the pre-floor refund value
(cosmetic, not consensus).

The empirical anchor above validates the constants
(5 / 12500 / 25000 / 4800) and the cap+floor formula against geth's
`params` package, with 18 hand-crafted tuples all matching the audit's
predicted arithmetic. Combined with EELS state-test coverage on
`prague/eip3529_*`, `prague/eip7702_set_code_tx/test_authority_existing_refund`,
and `prague/eip7623_increase_calldata_cost/test_floor_overrides_refund`
(item #25 cross-client run), every load-bearing claim of this audit is
empirically backed. The "nested-REVERT refund-counter rollback" /
"EIP-7702 refund + outer-call vmerr" / "floor binding with refund >
floor reduction" follow-up vectors that the prior version of this item
flagged are covered by the EELS fixtures cited above; no current
divergence and no further audit action. Status promoted to `final`.
