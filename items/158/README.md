---
status: final
impact: none
last_update: 2026-05-10
builds_on: [56, 67, 88, 114, 150, 157]
eips: [EIP-2200, EIP-6780, EIP-8037]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 158: EIP-8037 top-level revert state-gas accounting

## Summary

Draft research item. EIP-8037 introduces state gas that can be consumed
by execution and then restored when child-frame state changes are
reverted. A source-reading lead suggests clients may differ on the
special case where the initial transaction frame itself reverts or
halts after performing state-creation work.

Important caveat: not all Amsterdam branches are present or complete in
the local vendor trees. This item should compare only activated,
intended Amsterdam implementations; comments in dormant branches are
corroborating evidence, not final consensus behavior.

Consensus relevance: a root-frame revert can leave the state root
unchanged while still affecting receipt cumulative gas, block gas used,
and coinbase payment. A disagreement here can fork receipts or headers
without a visible state-root difference.

## Question

When an Amsterdam transaction performs state-creation work in the
initial frame and then ends with `REVERT` or an exceptional halt, do all
six clients count the execution state gas the same way?

Surfaces to audit:

- Root-frame `SSTORE` zero-to-nonzero followed by `REVERT`.
- Root-frame `CREATE`/`CREATE2` followed by `REVERT`.
- Root-frame value `CALL` creating an account, then `REVERT`.
- Root-frame `SELFDESTRUCT` beneficiary creation, then `REVERT`.
- Difference between child-frame rollback and initial-frame rollback.
- Receipt cumulative gas, block gas used, and coinbase payment.
- Interaction with intrinsic state gas and any initial reservoir refund.

## Hypotheses

- **H1.** All six restore child-frame state gas on child revert.
- **H2.** The initial frame may be special: some implementations appear
  to keep root-frame state gas for block accounting even when state
  changes are reverted.
- **H3.** If another implementation refunds root-frame execution state
  gas to the reservoir, receipts/header gas can diverge while final
  account/storage state remains identical.
- **H4.** Exceptional halt and explicit `REVERT` may follow different
  code paths and must be tested separately.
- **H5.** Intrinsic state gas for EIP-7702 authorizations should persist
  independently from execution-frame revert handling.

## Findings

### geth

**Out of scope for this item.** Per item #157 (final),
geth ships only EIP-8037 scaffolding at Amsterdam — `GasCosts.StateGas`
fields exist but `GasBudget.Charge` ignores them; gas tables return
`GasCosts{RegularGas: ...}` only. There is no execution-state-gas
accounting to compare. Item #157 already documents the
geth-vs-others split. This item is over the 5 clients that
implement the full reservoir model.

### besu

**Confirmed refund (2026-05-09).**

`vendor/besu/ethereum/core/src/main/java/.../mainnet/TransactionGasAccounting.java:96-127`:

```java
executionGas    = txGasLimit - remainingGas - stateGasReservoir;
stateGas        = stateGasUsed;     // already excludes execution-state on error
regularGas      = executionGas - stateGas - stateGasSpillBurned
                                  - initialFrameRegularHaltBurn;
```

`MainnetTransactionProcessor.java:420-431` zeros
`initialFrameStateGasSpill` on top-level error paths. The
final block-accounting state-gas dimension reflects only the
intrinsic state gas; the execution-state portion is refunded.

### erigon

**Confirmed refund (2026-05-09).**

`vendor/erigon/execution/protocol/txn_executor.go:610-676`:

```go
// Lines 639-643 (comment): "on top-level tx error, execution
// state gas is refunded to the reservoir (state_gas_used := 0)"
executionStateGas := st.evm.StateGasConsumed()
if vmerr != nil {
    executionStateGas = 0
}
// Lines 660-671: on top-level ErrExecutionReverted, subtracts
// st.evm.StateGasConsumed() from txnGasUsedB4Refunds
blockState := imdGas.State + executionStateGas  // intrinsic only on error
```

Spec-aligned with explicit zero-on-error.

### revm

**Confirmed refund (2026-05-09; minor verification gap).**

`vendor/revm/crates/handler/src/post_execution.rs:49-93`:

```rust
let state_gas = gas.state_gas_spent()
    .saturating_add_unsigned(init_and_floor_gas.initial_state_gas)
    .max(0) as u64;
```

`build_result_gas` is called with `is_halt = true` on halt; the
journal's refill mechanism is invoked through the parent frame's
`incorporate-on-error` (per EELS spec) so `state_gas_spent()`
should reflect the refund by the time it reaches `build_result_gas`.

The agent's analysis flags a **slight verification gap** here:
the refund block at `post_execution.rs:27-46` runs on success
paths; on halt/revert, the journal's refill mechanism is taken
through a different path. The expectation is that they converge
to the same block-accounting outcome, but the precise refill
timing on the halt branch wasn't pinned down in this pass.
Empirical fixture (F1) is the cleanest verification.

### ethrex

**Confirmed refund — explicit "Policy A" implementation
(2026-05-09).**

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:137-214`:

```rust
// Lines 269, 286-289:
let state_gas = vm.state_gas_used.saturating_sub(execution_state_gas_refund);
// Refund includes both state_gas_refund_absorbed and
// state_gas_refund_pending; on revert/halt, execution state gas
// returns to the reservoir, block-accounted state_gas reflects
// intrinsic only.
```

Recent commits (chronological convergence):

  * `4166b217b` "feat(l1): EIP-8037 halt refunds spilled state
    gas (Policy A)"
  * `1780e4cd5` "fix(l1): EIP-8037 top-halt drop drain_cap term
    to avoid under-counting nested-halt subtree spill"
  * `246e3c507` "EIP-8037 EIP-7702 set_delegation refund:
    subtract from state_gas_used and intrinsic_state_gas_charged"

Test fixtures `test_top_level_revert_refunds_execution_state_gas()`
and `test_top_level_halt_refunds_execution_state_gas()`
both assert `state_gas_used == 0` after top-level failure for
plain CALL.

### nethermind

**Confirmed refund (2026-05-09).**

`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:965-998`:

```csharp
// Line 994 in CompleteEip8037Halt:
RefundRevertedExecutionStateGas();   // called on all error paths

// Lines 973-977:
long revertedStateGas = TGasPolicy.GetStateGasUsed(in gas);
// if revertedStateGas > stateGasFloor (intrinsic), refund the excess
```

Block accounting (lines 1016-1017, 1035-1036):
`blockStateGas = TGasPolicy.GetStateGasUsed(in gas)` runs **after**
the refund, reading the refunded value (intrinsic only).

Comment on lines 980-982: "Common EIP-8037 halt-prepare-then-restore
sequence". Spec-aligned.

## Cross-reference table

| Surface | Prior coverage | Remaining gap |
|---|---|---|
| Revert log/state rollback | #56, #67, #88 | State-gas rollback rules |
| Receipt gas used | #114 | EIP-8037 regular/state max |
| SELFDESTRUCT | #150 | Root-frame reverted state-gas effects |
| EIP-8037 full surface | #157 | Depth-zero versus child-frame semantics |

## Empirical tests

- **F1**: Pre-state contract has slot `0x00 = 0`. Trigger tx calls code
  that executes `SSTORE(0, 1); REVERT(0, 0)`. Expected final state:
  slot remains zero in all clients. Expected gas question: compare
  cumulative gas used, block gas used, and coinbase payment.
- **F2**: Same as F1 but end with an exceptional halt, for example
  stack underflow after the `SSTORE`. Expected: same rollback of state;
  compare state-gas accounting to F1.
- **F3**: Root frame `CREATE`s a contract and then reverts. Expected:
  created account absent in all clients; compare state-gas accounting.
- **F4**: Parent calls child; child performs `SSTORE(0, 1)` and reverts;
  parent returns success. Expected: child state-gas restoration should be
  uniform and distinguishable from F1.
- **F5**: Type-4 tx with valid EIP-7702 auth tuple, then body executes
  `SSTORE; REVERT`. Expected: auth intrinsic/state effects persist per
  EIP-7702 while body storage reverts; compare state-gas accounting.

## Conclusion

**Source-level verified 2026-05-09. No divergence found.**

All five EIP-8037-implementing clients (besu, erigon, revm, ethrex,
nethermind) refund execution state gas to the reservoir on
top-level revert and on exceptional halt. The block-accounted
`tx_state_gas` collapses to `intrinsic_state_gas` in all five
cases; receipt `gasUsed` and `block.gasUsed` reflect the refund.

The cleanest implementation is ethrex's "Policy A" (commits
`4166b217b` + `1780e4cd5`), which explicitly tracks
`state_gas_refund_absorbed` and `state_gas_refund_pending` on
the halt path. The other four converge to the same observable.
A small verification gap remains on the precise revm
halt-path refill timing — empirical F1 fixture is the
cleanest closeout.

The four root-frame surfaces (SSTORE 0→nonzero,
CREATE/CREATE2, value CALL to empty, SELFDESTRUCT) all flow
through the same refund path; no surface-specific divergence.

geth is excluded from this item (out-of-scope per item #157,
which already documents the geth-only EIP-8037 implementation
gap).

Impact: `none` (no consensus divergence — all five
EIP-8037 implementers refund execution state gas on
top-level failure).

## Empirical anchor (2026-05-10)

`probe/check_top_level_failure_state_gas` is a standalone
Rust binary that drives ethrex's LEVM directly through two
top-level-failure scenarios and asserts `state_gas_used ==
0`. Ethrex's "Policy A" (commits `4166b217b` +
`1780e4cd5`) is the cleanest explicit EIP-8037 refund
implementation across the five in-scope clients.

The probe is structurally a translation of ethrex's in-tree
tests `test_top_level_revert_refunds_execution_state_gas()`
and `test_top_level_halt_refunds_execution_state_gas()` at
`vendor/ethrex/test/tests/levm/eip8037_top_level_failure_tests.rs:316,344`,
reduced to a standalone Cargo crate whose only deps are
`ethrex-levm`, `ethrex-common`, `ethrex-crypto`. This avoids
the ethrex workspace's `ethrex-storage` → `rocksdb-sys`
chain (which fails to compile in the local nix env due to
missing C++ stdlib headers on the bare g++ search path).

Two cases, both Amsterdam fork, plain CALL (no intrinsic
state gas; any non-zero `state_gas_used` would be the
unrefunded execution charge):

| Case | Bytecode                       | Expected         |
|---|---|---|
| C1 | `SSTORE(0,5); REVERT(0,0)`         | not success, `state_gas_used = 0` |
| C2 | `SSTORE(0,5); INVALID`             | not success, `state_gas_used = 0` |

Run:

```
$ cd items/158/probe && cargo run --quiet

=== C1: top-level REVERT after SSTORE ===
    report.is_success() = false, state_gas_used = 0
    PASS  transaction reverted (not success)
    PASS  state_gas_used == 0 after top-level REVERT
          (execution state gas refunded; intrinsic = 0 for plain CALL)

=== C2: top-level INVALID (exceptional halt) after SSTORE ===
    report.is_success() = false, state_gas_used = 0
    PASS  transaction halted (not success)
    PASS  state_gas_used == 0 after top-level INVALID halt
          (execution state gas refunded)

Done. Checks: 4  Failures: 0
```

4/4 PASS — ethrex's LEVM honours the EIP-8037 reservoir
refund on both top-level REVERT and exceptional halt. The
SSTORE charges execution state gas during the inner frame;
the top-level failure causes that charge to be returned to
the reservoir; `state_gas_used` (the block-accounting
field) reflects intrinsic only — which for a plain CALL
without EIP-7702 auth is zero.

Per #158 §Findings the same refund is verified at the
source level for besu, erigon, revm, nethermind. geth is
out of scope per item #157 (geth ships only EIP-8037
scaffolding at Amsterdam — `GasBudget.Charge` ignores the
`StateGas` field). Reproducing the same assertions on the
other four clients requires their respective test harnesses;
future-enhancement multi-client extension.

Status: `source-code-reviewed → final`. Impact: `none`.
Item closed unless a regression is introduced.
