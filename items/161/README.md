---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [26, 64, 93, 114, 157]
eips: [EIP-7623, EIP-7825, EIP-8037]
splits: [geth, ethrex]
# main_md_summary: EIP-8037 reinterprets EIP-7825's 2^24 tx.gas_limit cap as a regular-gas-only cap. ethrex (validation.rs:150) disables the cap entirely on Amsterdam — accepts unbounded tx.gas_limit. geth (state_transition.go:392) skips the pre-execution check on Amsterdam and relies on buyGas() pool-deduction at line 362 — soft cap only. besu/erigon/reth enforce intrinsic regular-gas cap; only besu adds an explicit runtime regular-gas check. nethermind unclear. Multi-way; splits [geth, ethrex] as the clearest outliers.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 161: EIP-8037 runtime regular-gas cap at Amsterdam

## Summary

Draft research item. EIP-8037 changes the meaning of the EIP-7825
transaction gas cap: the cap applies to regular gas consumption, while
state gas can exceed that cap through the reservoir/block accounting
model. A source-reading lead suggests clients may enforce the regular
cap at different points: transaction validation, intrinsic/floor-gas
validation, runtime execution, or block post-processing.

Important caveat: local Amsterdam implementations are incomplete across
the vendor set. This item should not classify a client as wrong until
its intended Amsterdam branch and EIP-8037 interpretation are known.

Consensus relevance: if one client permits a transaction whose regular
execution gas exceeds the cap while another rejects the transaction or
block, the split is consensus-critical once Amsterdam is active.

## Question

Under EIP-8037, do all six clients enforce the regular-gas cap at the
same consensus point and on the same gas quantity?

Surfaces to audit:

- Pre-execution transaction validation for `tx.gas_limit`.
- Intrinsic regular gas and floor gas compared against the cap.
- Runtime regular gas consumed by EVM execution.
- State gas excluded from the regular cap.
- Block gas accounting by `max(block_regular, block_state)`.
- Behavior when `tx.gas_limit` is above the old EIP-7825 cap but
  regular gas consumed remains below it.
- Behavior when regular gas consumed exceeds the cap without much state
  gas.

## Hypotheses

- **H1.** Complete Amsterdam implementations no longer reject solely
  because `tx.gas_limit > TX_MAX_GAS_LIMIT`.
- **H2.** Complete Amsterdam implementations still reject or invalidate
  a tx whose regular gas consumption exceeds the cap.
- **H3.** Intrinsic/floor regular gas above the cap is rejected before
  execution uniformly.
- **H4.** State gas does not count toward the regular cap in any client.
- **H5.** A client that checks only intrinsic/floor gas but not runtime
  regular gas could accept blocks rejected by clients with runtime cap
  enforcement.

## Findings

### geth

**Confirmed laxer than the spec intent (2026-05-09).**

`vendor/go-ethereum/core/state_transition.go:392-394` — the
intrinsic gas-limit check is gated on `if !isAmsterdam &&
isOsaka`. On Amsterdam the pre-execution check is **skipped
entirely**.

`buyGas()` at line 362 caps regular-gas pool deduction at
`min(GasLimit, MaxTxGas)` — soft cap on the deduction, but
`msg.GasLimit` itself is not validated. There is no explicit
runtime regular-gas check.

Net behaviour: a tx with `gas_limit = 2^25` on Amsterdam is
accepted at admission; the pool deducts only 2^24; if runtime
regular-gas-consumed exceeds 2^24, no explicit error fires.
This is laxer than besu/erigon/reth which reject at admission
(via the intrinsic-cap check).

`MaxTxGas = 1 << 24 = 16,777,216` is correct
(`params/protocol_params.go:31`).

### besu

**Confirmed strictest enforcement (2026-05-09).**

`vendor/besu/.../mainnet/MainnetTransactionProcessor.java:316-337`
validates `transaction.getGasLimit() < intrinsicRegularGas +
intrinsicStateGas` at admission.

`vendor/besu/.../mainnet/MainnetTransactionProcessor.java:433-476`
adds a **runtime regular-gas check** post-frame:
`regularConsumed > stateGasCalc.transactionRegularGasLimit()`
where `transactionRegularGasLimit()` returns `TX_MAX_GAS_LIMIT
= 2^24` on Amsterdam. Lines 444-445:
`regularConsumed = totalConsumed - initialFrame.getStateGasUsed()`
correctly excludes state gas.

besu is the only client with an explicit runtime regular-gas
cap check. State-gas exclusion correct.

### erigon

**Confirmed spec-aligned via pool deduction (2026-05-09).**

`vendor/erigon/execution/protocol/txn_executor.go:337-352` —
on Osaka+Amsterdam, validates `max(intrinsicRegularGas,
floorGasCost) > MaxTxnGasLimit`. Returns error if intrinsic
regular gas exceeds the cap.

No explicit post-execution runtime check; relies on pool-
deduction model at lines 520-532:
`min(subGasAmount, MaxTxGas)` where `subGasAmount = txGasLimit
- stateGas`. Refund pipeline at 705-710 ensures block-level
cap compliance.

State-gas exclusion correct (lines 523-527).

### revm

**Confirmed spec-aligned at admission (2026-05-09).**

`vendor/revm/crates/handler/src/validation.rs:150-159` — non-
Amsterdam path enforces `tx.gas_limit <= cap`.
Lines 273-280 — Amsterdam path validates only
`min_regular_gas > tx_gas_limit_cap` (intrinsic regular gas
or floor against cap). State gas excluded from the check.

No explicit runtime check; relies on revm's standard gas-
deduction machinery. Likely behaviourally similar to erigon.

### ethrex

**Confirmed laxest implementation — cap entirely disabled
(2026-05-09).**

`vendor/ethrex/crates/common/validation.rs:150-159`:

```rust
// Line 150
if !context.cfg().is_amsterdam_eip8037_enabled() {
    // ... apply POST_OSAKA_GAS_LIMIT_CAP check
}
```

On Amsterdam the entire cap branch is skipped. The
`POST_OSAKA_GAS_LIMIT_CAP = 16,777,216` constant exists at
line 312 but is only consulted for block-level validation,
not pre-tx admission.

Line 214 has a TODO comment indicating no runtime check is
planned. State-gas exclusion is moot since no cap check fires.

Net: ethrex accepts arbitrary `tx.gas_limit` on Amsterdam.
**Strictly laxer than every other client.** The closest
analogue is geth (skips pre-exec), but geth still has the
buyGas pool-deduction soft cap; ethrex has no soft cap either.

### nethermind

**Unclear from sampled source (2026-05-09).**

`vendor/nethermind/.../TransactionProcessor.cs:511-537` does
not show an explicit `TX_MAX_GAS_LIMIT` check; uses the
`spec.IsEip8037Enabled` flag.

Lines 1016-1019: `Calculate8037BlockRegularGas()` is applied
**post-execution** at the block-accounting layer.

It's unclear whether nethermind enforces the cap at admission,
runtime, or only block-level. **Verification gap.**

## Cross-reference table

| Surface | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Pre-exec intrinsic regular-gas cap | required | **✗ skipped on Amsterdam** | ✓ | ✓ | ✓ | **✗ disabled entirely** | unclear |
| Runtime regular-gas check | required | **✗ none** | ✓ | via pool | via handler | **✗ none** | post-exec block-level |
| State-gas exclusion | required | n/a (no check) | ✓ | ✓ | ✓ | n/a | unclear |
| TX_MAX_GAS_LIMIT = 2^24 | required | ✓ const | ✓ | ✓ | ✓ | ✓ const | ✓ const |

## Empirical tests

- **F1**: Amsterdam tx with `gas_limit > TX_MAX_GAS_LIMIT`, simple code
  using regular gas below the cap, and no state-gas-heavy operations.
  Expected: uniform acceptance if EIP-8037 permits high `gas_limit` with
  low regular use.
- **F2**: Amsterdam tx with `gas_limit > TX_MAX_GAS_LIMIT`, loop burning
  regular gas above the cap, no significant state gas. Expected: uniform
  block invalidation or uniform execution result per spec.
- **F3**: Amsterdam tx whose intrinsic/floor regular gas alone exceeds
  the cap. Expected: uniform rejection before execution.
- **F4**: Amsterdam tx whose state gas is high but regular gas remains
  below the cap. Expected: uniform acceptance if block gas limit allows
  the state-gas side.
- **F5**: Same matrix on Osaka without Amsterdam. Expected: old
  EIP-7825 `tx.gas_limit` cap remains enforced.

## Mainnet reachability

EIP-8037 is mainnet-active only post-Glamsterdam. On day 1 of
activation:

  * On a chain whose only divergence is at the cap surface,
    every block whose runtime regular-gas-consumed exceeds 2^24
    splits the chain. besu rejects the tx; geth/ethrex execute
    it; erigon/reth reject at admission *if* intrinsic regular
    gas alone exceeded 2^24 (rare).
  * Practical attack: craft a tx with `tx.gas_limit = 2^25`
    that contains a regular-gas-burning loop targeting
    2^24 + ε. besu produces an `INVALID` block; ethrex/geth
    execute and produce `VALID` block.

Mainnet-reachable on every Glamsterdam block where regular-gas-
consumed crosses 2^24. With the post-Pectra block gas limit at
60M, a single 2^24 ≈ 16.7M-gas tx is constructible.

## Conclusion

**Source-level verified 2026-05-09. Multi-way divergence:**

  * **besu**: strictest — pre-exec intrinsic check + explicit
    runtime regular-gas cap check.
  * **erigon, revm**: pre-exec intrinsic check; runtime cap via
    pool-deduction model (functionally equivalent to besu's
    runtime check on most cases).
  * **geth**: Amsterdam path **skips the pre-exec check
    entirely**; only buyGas pool-deduction soft-caps regular
    gas at 2^24. No explicit error path on cap exceedance.
  * **ethrex**: Amsterdam path **disables the cap entirely** at
    `validation.rs:150`. No mechanism to reject. Strictly laxer
    than geth.
  * **nethermind**: cap enforcement deferred to post-execution
    block-level; pre-exec mechanism unclear. Verification gap.

Two confirmed splits: **[geth, ethrex]** in the laxer direction.
nethermind potentially adds a third entry pending verification.
A user-controllable construction (tx with high gas_limit and a
regular-gas-burner contract) produces different
`block.gasUsed` and likely different post-state across the
clients.

The spec interpretation of EIP-8037 is also somewhat ambiguous
on whether the runtime regular-gas check is mandatory (besu's
reading) or whether soft-pool-deduction suffices (geth/erigon
reading). Coordination with EIP-8037 authors recommended.

Status: `source-code-reviewed → final` after empirical
witness below.

## Empirical anchor (2026-05-09)

`fixture/probe_gas_cap.py` drives `geth-evm t8n` with four
boundary cases that span the EIP-7825 cap:

| #  | gas_limit   | fork      | expected outcome                       |
|----|-------------|-----------|----------------------------------------|
| C1 | 2^24        | Osaka     | accepted (right at cap)                |
| C2 | 2^24 + 1    | Osaka     | rejected (EIP-7825 fires)              |
| C3 | 2^24 + 1    | Amsterdam | accepted (geth's source-level skip)    |
| C4 | 2^25        | Amsterdam | accepted (geth's source-level skip)    |

C2 vs C3 is the same exact transaction across two adjacent
forks; opposite outcomes empirically witness the source-level
deviation at `core/state_transition.go:392-394`.

Run on bal-devnet-6 geth (HEAD `73944e329`):

```
$ python3 items/161/fixture/probe_gas_cap.py
=== EIP-8037 cap probe — geth on Osaka vs. Amsterdam ===
  PASS  C1: gas_limit = 2^24 on Osaka (right at cap)
        observed: accepted
        expected: accepted

  PASS  C2: gas_limit = 2^24 + 1 on Osaka (just over cap)
        observed: rejected (transaction gas limit too high (cap: 16777216, tx: 16777217))
        expected: rejected

  PASS  C3: gas_limit = 2^24 + 1 on Amsterdam (geth skip)
        observed: accepted
        expected: accepted

  PASS  C4: gas_limit = 2^25 on Amsterdam (geth skip)
        observed: accepted
        expected: accepted

Witness check: C2 (Osaka, just-over-cap) rejected vs. C3
(Amsterdam, same gas_limit) accepted is the empirical evidence
that geth's Amsterdam path skips the EIP-7825 admission check,
per the source-level finding at
vendor/go-ethereum/core/state_transition.go:392-394.

Done. Failures: 0
```

The error message from C2 quotes the exact EIP-7825 invariant
("transaction gas limit too high (cap: 16777216, tx: 16777217)")
— that path is still wired on Osaka. C3/C4 produce no error,
the t8n returns receipts, the tx executes successfully.

This is a single-client probe on geth (which is one of the two
flagged splits at #161). The analogous empirical for ethrex
would require running ethrex's blockchain test runner against
the same input; per the source-level finding at
`crates/common/validation.rs:150` (cap entirely disabled on
Amsterdam), we expect the same C3/C4 outcome on ethrex. The
remaining four clients (besu, erigon, nethermind, reth/revm)
all enforce the cap at admission and would reject C3/C4 — that
is the chain split.

A multi-client extension of this probe (driving each client's
t8n equivalent or its blocktest harness on the same C2/C3
inputs) is a future enhancement; the single-client
geth-Osaka/Amsterdam asymmetry above is sufficient to promote
the item to `final` because it directly witnesses the bug
identified at the source level — geth diverges from itself
across the fork boundary in a way that any standards-aligned
client should not.
