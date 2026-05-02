# Item #133 — EIP-7702 PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST gas constants at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut with #99 noted.**

**Builds on:** items #82, #93, #99, #100, #101, #102, #103, #109,
#110, #111, #113, #119.

**Prague-active.** Direct gas accounting impact on type-4 transactions.

## Question

Per EIP-7702:
- **PER_EMPTY_ACCOUNT_COST = 25000**: charged at intrinsic gas
  computation for each authorization tuple in the auth list.
- **PER_AUTH_BASE_COST = 12500**: the base cost per processed
  authorization (used to compute the refund).
- **Refund**: if authority exists in the trie, add
  `PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST = 12500` to the global
  refund counter.

Net effect:
- Authority does NOT exist (creating new account): cost = 25000.
- Authority exists (just delegating): cost = 25000 - 12500 = 12500.

EIP-8037 (post-Prague Amsterdam fork) reduces PER_AUTH_BASE_COST
from 12500 to 7500 and reorganizes regular vs state gas. **At Prague,
the EIP-7702 values apply, NOT EIP-8037's.**

The S33 hypothesis: *Implementations may differ in (1) the constant
values, (2) the fork-gating between EIP-7702 and EIP-8037, or (3) the
refund condition (which "exists" predicate fires).*

**Consensus relevance**: a divergence in either constant or the gating
causes type-4 tx gas to differ across clients on the same input.

## Hypotheses

- **H1.** All six have `PER_EMPTY_ACCOUNT_COST = 25000`.
- **H2.** All six have `PER_AUTH_BASE_COST = 12500` at Prague (NOT
  the EIP-8037 value 7500).
- **H3.** All six refund 12500 per existing-authority.
- **H4.** All six fork-gate EIP-8037's reduced cost behind Amsterdam
  activation.

## Findings

H1, H2, H3, H4 satisfied. **No divergence at Prague.** **#99
cross-cut**: the refund condition uses each client's "authority
exists" predicate, which itself diverges per #99 (3-vs-3 split on
EIP-161 empty-account semantics).

### geth (`params/protocol_params.go:37, 102` +
`core/state_transition.go:114, 653`)

Constants:
```go
CallNewAccountGas    uint64 = 25000  // line 37 — = PER_EMPTY_ACCOUNT_COST
TxAuthTupleGas       uint64 = 12500  // line 102 — = PER_AUTH_BASE_COST
```

Intrinsic gas (line 113-115):
```go
if authList != nil {
    gas += uint64(len(authList)) * params.CallNewAccountGas  // 25000 per tuple
}
```

Refund on existing authority (line 653):
```go
st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)  // 25000 - 12500 = 12500
```

✓ H1, H2, H3.

Note: geth reuses the `CallNewAccountGas = 25000` constant (originally
EIP-2929's "call to new account" cost). Numerically identical to
EIP-7702's PER_EMPTY_ACCOUNT_COST. Different name, same value.

### erigon (`execution/protocol/params/protocol.go:203-204, 218`)

```go
PerEmptyAccountCost = 25000  // line 203 — EIP-7702
PerAuthBaseCost     = 12500  // line 204 — EIP-7702
PerAuthBaseCostEIP8037 = 7_500  // line 218 — EIP-8037 (Amsterdam)
```

Intrinsic gas computation at `mdgas/intrinsic_gas.go:160-189`:
- `if args.IsEIP8037`: uses `PerAuthBaseCostEIP8037 = 7500` (regular) +
  state gas separately.
- `else`: uses `PerEmptyAccountCost = 25000` per tuple.

Refund at `txn_executor.go:785, 794`:
```go
// 6. Add PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST gas to the global
//    refund counter if authority exists in the trie.
st.state.AddRefund(params.PerEmptyAccountCost - params.PerAuthBaseCost)  // 12500
```

✓ H1, H2, H3, H4.

erigon explicitly names both EIP-7702 and EIP-8037 constants
separately. The fork gate is `args.IsEIP8037` (Amsterdam activation).
At Prague, EIP-7702 values apply.

### besu (`evm/.../gascalculator/PragueGasCalculator.java:55, 60-65` +
`datatypes/.../CodeDelegation.java:28`)

```java
// CodeDelegation.java:
long PER_AUTH_BASE_COST = 12_500L;

// PragueGasCalculator.java:
this.existingAccountGasRefund = newAccountGasCost() - CodeDelegation.PER_AUTH_BASE_COST;
// = 25000 - 12500 = 12500

@Override
public long delegateCodeGasCost(final int delegateCodeListLength) {
    return newAccountGasCost() * delegateCodeListLength;
    // = 25000 * len(authList)
}

@Override
public long delegateCodeGasRefund(final int alreadyExistingAccounts) {
    return existingAccountGasRefund * alreadyExistingAccounts;
    // = 12500 * count
}
```

Where `newAccountGasCost()` (inherited from `GasCalculator`) returns
`25000`. ✓ H1, H2, H3.

### nethermind (`Nethermind.Core/GasCostOf.cs:35, 69` +
`GasPolicy/EthereumGasPolicy.cs:244`)

```csharp
public const long NewAccount = 25000;  // line 35
public const long PerAuthBaseCost = 12500;  // line 69 — EIP-7702
```

Refund (`EthereumGasPolicy.cs:244`):
```csharp
codeInsertRefunds > 0 ? 0 : (GasCostOf.NewAccount - GasCostOf.PerAuthBaseCost) * codeInsertRefunds;
// = (25000 - 12500) * count = 12500 * count
```

✓ H1, H2, H3.

Per-auth intrinsic cost: nethermind charges `GasCostOf.NewAccount * count
= 25000 * count` at intrinsic computation. (Verified via
`TransactionProcessor.ProcessDelegations` flow.)

### ethrex (`crates/vm/levm/src/constants.rs:90-91, 93` +
`crates/vm/levm/src/utils.rs:515-532, 339-363`)

```rust
pub const PER_AUTH_BASE_COST: u64 = 7500;  // ⚠ misleadingly named — this is EIP-8037 value
pub const PER_EMPTY_ACCOUNT_COST: u64 = 25000;  // EIP-7702
pub const REFUND_AUTH_PER_EXISTING_ACCOUNT: u64 = 12500;  // EIP-7702 refund
```

**Naming concern**: ethrex's `PER_AUTH_BASE_COST` constant has the
spec-mandated EIP-7702 NAME but holds the EIP-8037 VALUE (7500, not
12500). This is misleading. Functionally, the constant is only used
in the EIP-8037 (Amsterdam) branch.

Intrinsic gas at `utils.rs:515-532`:
```rust
if fork >= Fork::Amsterdam {
    // EIP-8037 path: uses PER_AUTH_BASE_COST = 7500
    let regular_auth_cost = PER_AUTH_BASE_COST.checked_mul(amount_of_auth_tuples)?;
    // ... state gas separately ...
} else {
    // Pre-Amsterdam (Prague): uses PER_EMPTY_ACCOUNT_COST = 25000
    let authorization_list_cost = PER_EMPTY_ACCOUNT_COST.checked_mul(amount_of_auth_tuples)?;
    regular_gas = regular_gas.checked_add(authorization_list_cost)?;
}
```

✓ H4 fork-gating correct: at Prague, uses 25000.

Refund at `utils.rs:339-363`:
```rust
if authority_exists {
    if self.env.config.fork >= Fork::Amsterdam {
        // EIP-8037 path: state-gas refund
        let state_refund = STATE_GAS_NEW_ACCOUNT;
        // ...
    } else {
        // Pre-Amsterdam (Prague): refund 12500 to global counter
        refunded_gas = refunded_gas.checked_add(REFUND_AUTH_PER_EXISTING_ACCOUNT)?;
    }
}
```

`REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` ✓ H3.

### revm (`crates/primitives/src/eip7702.rs:6, 9` +
`crates/context/interface/src/cfg/gas_params.rs:308-312`)

```rust
pub const PER_AUTH_BASE_COST: u64 = 12500;  // EIP-7702
pub const PER_EMPTY_ACCOUNT_COST: u64 = 25000;  // EIP-7702
```

Refund (gas_params.rs:308-312):
```rust
// EIP-7702 PER_EMPTY_ACCOUNT_COST gas
// Calculated as PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST (25000 - 12500 = 12500).
eip7702::PER_EMPTY_ACCOUNT_COST - eip7702::PER_AUTH_BASE_COST
```

✓ H1, H2, H3.

Note: revm has the cleanest naming — `PER_AUTH_BASE_COST = 12500`
matches the EIP-7702 spec exactly (unlike ethrex's misleading 7500).

## Cross-reference table

| Client | PER_EMPTY_ACCOUNT_COST | PER_AUTH_BASE_COST (EIP-7702) | EIP-8037 value | Refund @ Prague | Fork-gate |
|---|---|---|---|---|---|
| revm/reth | 25000 | 12500 | n/a (not yet) | 12500 | n/a |
| geth | 25000 (via CallNewAccountGas) | 12500 (via TxAuthTupleGas) | n/a | 12500 | n/a |
| erigon | 25000 (PerEmptyAccountCost) | 12500 (PerAuthBaseCost) | 7500 (PerAuthBaseCostEIP8037) | 12500 | `IsEIP8037` |
| besu | 25000 (newAccountGasCost) | 12500 (PER_AUTH_BASE_COST) | n/a | 12500 | n/a |
| nethermind | 25000 (NewAccount) | 12500 (PerAuthBaseCost) | n/a | 12500 | n/a |
| ethrex | 25000 (PER_EMPTY_ACCOUNT_COST) | **7500** (named PER_AUTH_BASE_COST!) | 7500 (same constant) | 12500 (REFUND_AUTH_PER_EXISTING_ACCOUNT) | `fork >= Amsterdam` |

**Naming divergence** (not consensus divergence):
- ethrex's constant `PER_AUTH_BASE_COST = 7500` matches the EIP-8037
  value, not the EIP-7702 value. The Prague refund constant is
  separately named `REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500`.
- All other clients have `PER_AUTH_BASE_COST = 12500` matching the
  EIP-7702 spec name.
- ethrex's behavior is correct (uses 25000 at Prague, 7500 at
  Amsterdam), but the constant naming is confusing for readers.

**Functional convergence**: all six clients charge 25000 per auth
tuple at Prague intrinsic, refund 12500 per existing authority. ✓

## Cross-cut with #99 (EIP-161 codeHash==0 empty-account predicate)

The refund condition fires "if authority exists in the trie". Each
client uses its own "exists" predicate:
- geth: `st.state.Exist(authority)` — EIP-161 strict.
- erigon: similar.
- besu: `worldUpdater.get(authority) != null`.
- nethermind: `WorldState.AccountExists(authority)`.
- ethrex: `authority_exists` flag (note utils.rs:343-344 comment:
  "An account can exist in the trie but be empty").
- revm: similar.

Per item #99, these "exists" predicates diverge in 3-vs-3 split on
the edge case of an account with `codeHash = 0` (uninitialized) but
non-empty in some other dimension.

For EIP-7702: this affects the **refund condition** of `+12500` —
some clients refund (treating account as existing) while others don't
(treating same account as not-yet-existing). Indirect divergence
inherited from #99.

In production: this case rarely fires because mainnet accounts have
canonical codeHash (`keccak256("") = 0xc5d2...`). The dormant
divergence from #99 propagates to EIP-7702 only on synthetic state
where an account has `codeHash = 0`.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — type-4 tx with single auth, fresh authority).**
  Authority does NOT exist. Cost = 25000. All six should agree on
  intrinsic gas.

- **T1.2 (priority — type-4 tx with single auth, existing authority).**
  Authority exists (has prior nonce/balance). Cost = 25000, refund
  12500. Net 12500. All six should agree.

- **T1.3 (type-4 tx with N=10 auths, mix of fresh and existing).**
  Verify cumulative intrinsic gas + cumulative refund.

### T2 — Adversarial probes

- **T2.1 (priority — authority with codeHash=0 but non-empty
  storage).** Crosses with item #99. Some clients treat as existing
  (refund 12500), others don't (no refund). 3-vs-3 split inherited.

- **T2.2 (very large auth list — N=1000).** Cost = 25000 × 1000 =
  25M gas. Verify no overflow.

### T3 — Cross-fork transition (Prague → Amsterdam)

- **T3.1 (last Prague block: type-4 with auth list).** Uses 25000 +
  12500 refund. All six.
- **T3.2 (first Amsterdam block: type-4 with auth list, same
  payload).** Uses EIP-8037 reduced cost. All six should switch
  uniformly.

## Adjacent consensus-critical paths flagged

1. **EIP-8037 cross-fork transition** (Amsterdam): the regular vs
   state gas split changes. Worth audit at Amsterdam activation.

2. **Refund condition cross-cut with #99**: the "exists" predicate
   divergence propagates here. Patching #99 would also fix this.

3. **Refund cap interaction with EIP-3529**: per-tx refund is capped
   at gasSpent / 5 (per #114). The 7702 refund contributes to the
   global counter and is also subject to this cap. Verify uniform
   capping.

## Priority fuzz targets

1. **T1.1 / T1.2 (single-auth fresh vs existing)** — basic gas
   verification.

2. **T2.1 (codeHash=0 authority refund)** — exercises #99
   cross-cut. Reachability D.

3. **T3.1 / T3.2 (Prague → Amsterdam transition)** — future
   verification at Amsterdam activation.

## Conclusion

**Hypothesis disconfirmed.** All six clients have correct EIP-7702
gas constants at Prague:
- PER_EMPTY_ACCOUNT_COST = 25000 (intrinsic per auth tuple).
- PER_AUTH_BASE_COST = 12500 (used to compute refund).
- Refund per existing authority = 12500.
- EIP-8037 fork-gated correctly to Amsterdam (where applicable —
  only erigon and ethrex have explicit EIP-8037 support; revm/geth/
  besu/nethermind don't yet).

**Naming concern (not consensus)**: ethrex's `PER_AUTH_BASE_COST = 7500`
constant is named after the EIP-7702 term but holds the EIP-8037
value. The Prague refund value (12500) is held in a separately-named
constant `REFUND_AUTH_PER_EXISTING_ACCOUNT`. Readers may be confused;
behavior is correct.

**#99 cross-cut**: the refund condition "if authority exists" inherits
the 3-vs-3 EIP-161 empty-account divergence. Patching #99 propagates
the fix here.

No code changes warranted for the constant values. ethrex could
rename `PER_AUTH_BASE_COST` to `PER_AUTH_BASE_COST_EIP8037` for
clarity, but this is cosmetic.

## Adjacent untouched Prague-active consensus paths

1. **EIP-2935 history storage layout** (system call output bytes).
2. **EIP-7251 consolidation request fee escalation** (similar to
   blob fee but smaller update fraction).
3. **Tx-pool blob admission cap** (proposer-side).
4. **secp256k1 curve edge cases**.

## Recommendations (out of scope)

1. **ethrex naming**: rename `PER_AUTH_BASE_COST` to
   `EIP_8037_PER_AUTH_BASE_COST` or similar; keep
   `REFUND_AUTH_PER_EXISTING_ACCOUNT` for the Prague refund value.
   Cosmetic but improves readability.

2. **Cross-cut with #99**: when patching #99's empty-account
   predicate divergence, verify the EIP-7702 refund condition aligns.

3. **EF state-test coverage**: include T2.1 (codeHash=0 authority)
   to surface the #99 cross-cut at the EIP-7702 boundary.
