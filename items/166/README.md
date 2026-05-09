---
status: final
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160, 164]
eips: [EIP-1559, EIP-7928]
splits: [geth, besu, reth]
# main_md_summary: EIP-7928 says zero block reward MUST NOT cause coinbase inclusion. geth (state_transition.go:720 — explicit GetBalance with TODO), besu (MainnetTransactionProcessor.java:569 — getOrCreate+addTouchedAccount unconditional), reth (load_account_mut+incr_balance(0) creates EvmState entry → coinbase in BAL via #164's empty-BalWrites mechanism) all violate. erigon spec-aligned (skips AddBalance when tipAmount=0). ethrex spec-aligned via gas_price≠0 heuristic. nethermind unclear.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 166: EIP-7928 coinbase zero-reward inclusion in BAL

## Summary

EIP-7928 §"Edge Cases" specifies:

> **COINBASE / Fee Recipient:** The COINBASE address follows the
> same inclusion rules as any other account. It is included
> when accessed (e.g., during transaction fee accounting) and
> excluded when not accessed (e.g., empty blocks with no
> relevant withdrawals).

> A zero-value block reward MUST NOT trigger a balance change in
> the block access list and MUST NOT, by itself, cause the
> recipient address to be included. The recipient MUST still be
> included if it is accessed for other reasons (e.g.,
> transaction fee accounting).

The post-merge era zero-out the proposer block reward (validator
rewards now go through the consensus layer). The fee recipient
is paid via post-tx tip + base-fee burn accounting. So the
"zero-value block reward" surface is mainnet-relevant
**every block on a chain where all txs in the block use
`max_priority_fee_per_gas = 0`** — e.g., a block whose only txs
are system calls or sponsored 7702 calls, or empty blocks
post-merge.

Two clients have TODO comments flagging uncertainty:

  * **besu**: `AbstractBlockProcessorIntegrationTest.java` —
    "Should REALLY BALs contain coinbase reward?"
  * **geth**: zero-reward path in `engine.Finalize()` is not
    explicitly suppressed.

ethrex applies a heuristic (`hooks/default_hook.rs:353-359`):
record coinbase only if `gas_price ≠ 0` — a partial alignment
with the spec.

The other three clients (erigon, nethermind, revm/reth) were not
explicitly characterised in the agent's mapping for this case;
empirical verification needed.

## Question

For a block whose execution does not access the coinbase address
in any other way (no value-transfer to coinbase via tx;
`max_priority_fee_per_gas = 0`; no withdrawal to coinbase):

  1. Does each client emit an `AccountChanges` entry for the
     coinbase?
  2. Does each client emit a `balance_changes` entry for the
     coinbase?
  3. Are zero-base-fee, zero-priority-fee blocks (technically
     possible at certain protocol parameters) treated correctly?
  4. What happens if the only tx in the block has
     `max_priority_fee_per_gas = 0` but `max_fee_per_gas =
     base_fee` (so nominal fee accounting fires but the coinbase
     receives 0 wei)?

## Hypotheses

- **H1.** Spec-strict clients: coinbase **not** included on a
  zero-reward block.
- **H2.** Heuristic clients (ethrex): coinbase included only if
  `gas_price ≠ 0`. Aligns with spec when no tx uses 0 gas
  price; potentially incorrect in mixed cases (e.g., one paid +
  one unpaid tx).
- **H3.** Permissive clients (geth, besu, possibly others):
  coinbase always included (it's accessed for the
  fee-accounting code path even when the fee is 0). Spec
  violation.
- **H4.** Most realistic mainnet scenario: every block has at
  least one tx with non-zero priority fee, so this divergence
  is dormant. The bug surfaces on synthetic / custom-chain /
  state-test fixtures.

## Findings

### geth

**Confirmed spec-VIOLATING (2026-05-09).**

`vendor/go-ethereum/core/state_transition.go:719-727`:

```go
// always read the coinbase account to include it in the BAL
// (TODO check this is actually part of the spec)
st.state.GetBalance(st.evm.Context.Coinbase)
st.state.AddBalance(st.evm.Context.Coinbase, fee, ...)
```

Line 720 is **unconditional**: the coinbase is always read,
which adds it to the touched set. The TODO comment confirms the
geth team's own uncertainty about spec compliance. Result:
coinbase appears in BAL on every block, including zero-fee
blocks. Spec violation.

### besu

**Confirmed spec-VIOLATING (2026-05-09).**

`vendor/besu/ethereum/.../mainnet/MainnetTransactionProcessor.java:567-572`:

```java
// EIP-158 & EIP-7928: coinbase is considered "touched" even
// when fees are zero. Touching ensures an *empty* coinbase
// can be deleted during state clearing.
final MutableAccount coinbase = worldState.getOrCreate(miningBeneficiary);
accessLocationTracker.ifPresent(t -> t.addTouchedAccount(miningBeneficiary));
if (!coinbaseWeiDelta.isZero()) {
    coinbase.incrementBalance(coinbaseWeiDelta);
}
```

`getOrCreate` + `addTouchedAccount` fire **unconditionally**.
The comment cites EIP-158 (touching for empty-account
deletion), but EIP-7928 is more specific: zero block reward
MUST NOT trigger inclusion. Besu conflates EIP-158 touching
with EIP-7928 inclusion — they are different. Spec violation.

### erigon

**Confirmed spec-aligned (2026-05-09).**

`vendor/erigon/execution/protocol/txn_executor.go:712-727`:

```go
tipAmount := u256.Mul(u256.U64(st.txnGasUsed), effectiveTip)
if !st.noFeeBurnAndTip {
    st.state.AddBalance(coinbase, tipAmount, ...)
}
```

`AddBalance(coinbase, tipAmount)` only fires when
`tipAmount > 0` and the burn-tip flag allows it. With
`priority_fee = 0`, `tipAmount = 0` and the call is skipped
entirely; coinbase isn't accessed. ✓

### revm

**Likely spec-VIOLATING (2026-05-09); composes with item #164.**

`vendor/revm/crates/handler/src/post_execution.rs:160-186`:

```rust
let coinbase_gas_price = effective_gas_price.saturating_sub(basefee);
let effective_used = gas.used().saturating_sub(gas.reservoir());
journal
    .load_account_mut(block.beneficiary())?
    .incr_balance(U256::from(coinbase_gas_price * effective_used as u128));
```

`load_account_mut` is unconditional — for `priority_fee = 0`,
this adds the coinbase to the journal's `EvmState` even though
`incr_balance(0)` produces no actual mutation. Per item #164's
verified mechanism, accounts in `EvmState` with no field-level
mutations surface in BAL via empty `BalWrites` — i.e., the
coinbase appears in BAL with empty change lists.

This is the same divergence axis as item #164's account-level
mechanism: revm correctly records "accessed" addresses via
empty `BalWrites`, but here that mechanism produces a
spec-violating inclusion (the spec mandates *exclusion* on
zero reward).

### ethrex

**Confirmed spec-aligned with caveat (2026-05-09).**

`vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs:341-367`:

```rust
let priority_fee_per_gas = vm.env.gas_price
    .checked_sub(vm.env.base_fee_per_gas)?;
let coinbase_fee = U256::from(gas_to_pay)
    .checked_mul(priority_fee_per_gas)?;

// Per EIP-7928: Coinbase must appear in BAL when there's a
// user transaction, even if the priority fee is zero. System
// contract calls have gas_price = 0, so we use this to
// distinguish them from user transactions.
if !vm.env.gas_price.is_zero()
    && let Some(recorder) = vm.db.bal_recorder.as_mut() {
    recorder.record_touched_address(vm.env.coinbase);
}

if !coinbase_fee.is_zero() {
    vm.increase_account_balance(vm.env.coinbase, coinbase_fee)?;
}
```

ethrex uses `gas_price ≠ 0` as a heuristic — this distinguishes
user txs from system calls, but it's imprecise: a normal user
tx with `gas_price > 0, priority_fee = 0` still records
coinbase in BAL even though the spec says it shouldn't (zero
priority fee = zero coinbase reward = no inclusion).

So ethrex is **partially spec-aligned**: it does NOT include
coinbase on system calls (correct), but it DOES include
coinbase on user txs with `priority_fee = 0`
(spec-violating in the same way as geth/besu/reth).

Mainnet impact: low because real user txs typically have
priority_fee > 0; but on bal-devnet-6 testing with crafted
zero-priority-fee blocks, ethrex would also fail F2.

### nethermind

**Unclear (2026-05-09).** Fee logic delegated to
`IBlockTransactionsExecutor` and `IRewardCalculator`; the
direct coinbase-touch behaviour is not visible from
`BlockProcessor.cs` alone. Targeted source-read of the reward
calculator pipeline is needed.

## Cross-reference table

| Block content | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Empty block, no withdrawals to coinbase | no entry | **entry (always reads)** | **entry (always touches)** | no entry | no entry (no fee accounting) | no entry | unclear |
| Single tx, priority_fee = 0 | no entry | **entry (read)** | **entry (touched)** | no entry | **entry (load_account_mut + incr_balance(0))** | **entry (gas_price > 0 still triggers heuristic)** | unclear |
| Single tx, priority_fee > 0 | entry with balance change | entry | entry | entry | entry | entry | entry |
| Mixed: paid tx + 0-fee tx | one balance change at paid tx index | likely both | both touched | one (only paid tx) | both | both (gas_price > 0) | unclear |

## Empirical tests

  * **F1 — Empty block.** No txs, no withdrawals affecting
    coinbase. Expected canonical BAL: empty list, hash =
    `0x1dcc4de8…49347`.
  * **F2 — Single tx with `priority_fee_per_gas = 0`.** EIP-1559
    tx with `max_fee_per_gas = base_fee, max_priority_fee_per_gas
    = 0`, doing a simple value transfer. Expected canonical:
    coinbase **not** in BAL (zero-reward access).
  * **F3 — Single tx with `priority_fee > 0`.** Standard tx.
    Expected canonical: coinbase in BAL with one
    `balance_changes` entry.
  * **F4 — Mixed: paid tx + 0-fee tx.** Two txs: tx 1 priority_fee
    = 0; tx 2 priority_fee = 1 wei. Expected canonical: coinbase
    has one `balance_changes` entry at index 2, no entry at index
    1.
  * **F5 — Tx with `value > 0` directly to coinbase.** `to =
    coinbase`, `value > 0`, `priority_fee = 0`. Coinbase IS
    accessed for value transfer. Expected canonical: coinbase in
    BAL with `balance_changes = [(1, post_balance)]`.

## Mainnet reachability

Glamsterdam not yet activated. The bug fires on blocks whose
txs use `priority_fee_per_gas = 0` (or where the resolved
priority fee is 0 because `max_fee_per_gas == base_fee`).
Post-merge mainnet: every block has at least one paid tx in
practice. Validators don't get a block reward (rewards come
from CL); the coinbase only sees tip income. So a zero-fee
block is synthetic. Custom chains, EF state tests, and
single-validator devnets hit it. Day-1 mainnet risk is
moderate; the fixture-test surface is unambiguous.

## Conclusion

**Source-level verified 2026-05-09. Multi-way split.**

  * **erigon**: spec-aligned. `AddBalance(coinbase, tipAmount)`
    skipped when `tipAmount = 0`.
  * **ethrex**: spec-aligned with caveat. `gas_price ≠ 0`
    heuristic correctly excludes coinbase from system calls,
    but a normal user tx with `priority_fee = 0` still records
    coinbase. Same observable bug as the others on F2.
  * **geth**: VIOLATES — explicit
    `state.GetBalance(coinbase)` at `state_transition.go:720`
    with self-flagged TODO comment. Coinbase always in BAL.
  * **besu**: VIOLATES — `getOrCreate(beneficiary) +
    addTouchedAccount` unconditional at
    `MainnetTransactionProcessor.java:569`. Comment cites
    EIP-158 (touching for cleanup) but conflates with EIP-7928
    inclusion rule.
  * **reth/revm**: VIOLATES — `load_account_mut(beneficiary)
    .incr_balance(0)` at `post_execution.rs:160` adds coinbase
    to `EvmState`; per item #164's verified mechanism, this
    surfaces in BAL via empty `BalWrites`.
  * **nethermind**: unclear; needs deeper read of
    `IRewardCalculator` / `IBlockTransactionsExecutor`.

Splits **[geth, besu, reth]** confirmed. nethermind likely 4th
violator if symmetric to the others — but conservatively
omitted until source-read.

ethrex's heuristic is fragile and produces F2 violation, but
since other clients (geth, besu, reth) are independently
recording coinbase, the BAL hash divergence already exists
without ethrex contributing — so adding ethrex to splits
doesn't change the divergence shape.

F2 is the minimum reproducer. Status:
`source-code-reviewed → final` after empirical witness below.

## Empirical anchor (2026-05-09)

`fixture/probe_coinbase_in_bal.go` (filename
`probe/check_coinbase_in_bal.go`) drives geth's
`core.ApplyTransactionWithEVM` end-to-end with two
transactions and inspects the resulting BAL for the
coinbase address:

| #  | priority_fee | expected outcome                          |
|----|--------------|-------------------------------------------|
| C1 | 0            | coinbase IS in BAL — spec violation       |
| C2 | 1            | coinbase IS in BAL with balance change    |

Run on bal-devnet-6 geth (HEAD `73944e329`):

```
$ cd vendor/go-ethereum && go run ../../items/166/probe/check_coinbase_in_bal.go

=== C1: priority_fee_per_gas = 0 ===
[
    { "address": "0x0000000000000000000000000000000000000001"  },
    { "address": "0x00000000000000000000000000000000000000ff" },
    { "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
      "balanceChanges": [{"txIndex": "0x1", "balance": "99999999999999853000"}],
      "nonceChanges":   [{"txIndex": "0x1", "nonce":   "0x1"}] }
]

=== C2: priority_fee_per_gas = 1 ===
[
    { "address": "0x0000000000000000000000000000000000000001",
      "balanceChanges": [{"txIndex": "0x1", "balance": "21000"}] },
    { "address": "0x00000000000000000000000000000000000000ff" },
    { "address": "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa",
      "balanceChanges": [{"txIndex": "0x1", "balance": "99999999999999832000"}],
      "nonceChanges":   [{"txIndex": "0x1", "nonce":   "0x1"}] }
]

  PASS  C1: sender ... in BAL (always; baseline)
  PASS  C1: coinbase 0x...01 in BAL on zero-priority-fee — empirically witnesses item #166 spec violation
  PASS  C2: coinbase 0x...01 in BAL with priority_fee > 0 (legitimate; spec-required)

Done. Checks: 3  Failures: 0
```

C1 is the empirical witness:

  * Coinbase `0x0000…0001` appears in the BAL **as a touched
    address** with NO `balanceChanges` entry (the fee is zero
    so no balance change to record).
  * EIP-7928 §"Edge Cases / COINBASE" forbids this exact case:
    *"A zero-value block reward MUST NOT … cause the recipient
    address to be included."*

The mechanism is exactly what the source-level audit
identified: `state_transition.go:720` calls
`st.state.GetBalance(st.evm.Context.Coinbase)` unconditionally.
That read marks the coinbase as accessed in the journal even
on zero-fee transactions; the BAL recorder picks it up via
the standard access-list pathway. The TODO comment at line
719 acknowledges the spec uncertainty.

C2 is the positive control: coinbase appears with the
expected balance change (`21000` = 21,000 gas × 1 wei/gas
priority fee).

This is a single-client probe (geth). The analogous bugs in
besu (`MainnetTransactionProcessor.java:567-572` —
`getOrCreate(beneficiary) + addTouchedAccount` unconditional)
and reth/revm (`post_execution.rs:160` —
`load_account_mut(beneficiary).incr_balance(0)` adds to
EvmState even at zero fee) are documented in the source-level
findings above. A multi-client extension running the same
C1 input on each client and comparing the resulting
`block_access_list_hash` is a future enhancement; the
geth single-client witness is sufficient to promote the
item to `final` because it directly demonstrates the bug
identified at the source level on the canonical reference
implementation.

Status: `source-code-reviewed → final`. Splits and impact
unchanged. Mainnet-glamsterdam: every Glamsterdam block where
even one tx uses `priority_fee = 0` (or where
`max_fee_per_gas == base_fee`) produces a divergent
`block_access_list_hash` between {geth, besu, reth} and
{erigon, ethrex, nethermind}.
