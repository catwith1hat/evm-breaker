---
status: final
impact: none
last_update: 2026-05-08
builds_on: [99, 119]
eips: [EIP-7702, EIP-8037]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 133: EIP-7702 PER_AUTH_BASE_COST / PER_EMPTY_ACCOUNT_COST gas constants at Prague

## Summary

EIP-7702 type-4 transactions charge intrinsic gas per authorization
tuple via two interlocking constants:

- `PER_EMPTY_ACCOUNT_COST = 25000` — billed per tuple at intrinsic
  computation.
- `PER_AUTH_BASE_COST = 12500` — used to compute the refund: if the
  authority already exists in the trie, refund
  `PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST = 12500`.

A divergence in either constant or in the fork-gating between
EIP-7702 (Prague) and EIP-8037 (Amsterdam, which lowers
`PER_AUTH_BASE_COST` to 7500) would produce different intrinsic gas
or different refund amounts across clients on the same type-4 tx.

All six audited clients (Fusaka checkouts) implement the EIP-7702
constants identically at Prague, with consistent refund of 12500 per
existing authority. ethrex names its constant `PER_AUTH_BASE_COST`
but holds the EIP-8037 value 7500 in it (used only on the Amsterdam
branch); Prague refunds use a separately-named
`REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` constant — naming-only
quirk, behaviour is correct. Hypothesis disconfirmed.

## Question

Per EIP-7702:

- `PER_EMPTY_ACCOUNT_COST = 25000` is added to intrinsic gas for
  every entry in the `authorization_list`.
- `PER_AUTH_BASE_COST = 12500` is used in the refund formula. After
  processing each authorization, **if the authority already exists
  in the state trie**, the global refund counter is increased by
  `PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST = 12500`.

Net cost:

| Authority status | Intrinsic | Refund | Net |
|---|---|---|---|
| Does not exist (creating account) | 25000 | 0     | 25000 |
| Exists (just delegating)          | 25000 | 12500 | 12500 |

EIP-8037 (post-Prague Amsterdam fork) changes
`PER_AUTH_BASE_COST` to 7500 and reorganizes the auth charge into
"regular gas" + "state gas" buckets. **At Prague, EIP-7702 values
apply, not EIP-8037's.**

Implementations could differ on (1) the constant values, (2) the
fork-gating between EIP-7702 and EIP-8037, or (3) the "authority
exists" predicate that drives the refund — which inherits any
divergence from the EIP-161 empty-account audit (item #99).

Consensus relevance: a divergence in either constant or in the
fork-gate causes type-4 tx gas to differ across clients on the same
input, splitting the chain on any block containing such a tx.

## Hypotheses

- **H1.** All six have `PER_EMPTY_ACCOUNT_COST = 25000`.
- **H2.** All six have `PER_AUTH_BASE_COST = 12500` at Prague (the
  EIP-7702 value, not the EIP-8037 value 7500).
- **H3.** All six refund 12500 per existing-authority at Prague.
- **H4.** The EIP-7702 → EIP-8037 transition is fork-gated to
  Amsterdam in every client that has EIP-8037 plumbing.

## Findings

### geth

Constants at `params/protocol_params.go:37, 102`:

```go
CallNewAccountGas uint64 = 25000  // Paid for CALL when the destination address didn't exist prior.
TxAuthTupleGas    uint64 = 12500  // Per auth tuple code specified in EIP-7702
```

Intrinsic gas at `core/state_transition.go:113-115`
(in `IntrinsicGas`):

```go
if authList != nil {
    gas += uint64(len(authList)) * params.CallNewAccountGas   // 25000 per tuple
}
```

Refund on existing authority at `core/state_transition.go:654` (in
the EIP-7702 processing loop):

```go
st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)
// = 25000 - 12500 = 12500
```

geth reuses the legacy `CallNewAccountGas = 25000` constant
(originally introduced for EIP-2929's "call to new account"
charge); the value is numerically identical to EIP-7702's
`PER_EMPTY_ACCOUNT_COST`. No EIP-8037 constants present yet.
✓ H1, H2, H3.

### besu

`datatypes/.../CodeDelegation.java:28`:

```java
long PER_AUTH_BASE_COST = 12_500L;
```

Wired into `evm/.../gascalculator/PragueGasCalculator.java:51-64`:

```java
protected PragueGasCalculator(final int maxPrecompile) {
    super(maxPrecompile);
    this.existingAccountGasRefund = newAccountGasCost() - CodeDelegation.PER_AUTH_BASE_COST;
}

@Override
public long delegateCodeGasCost(final int delegateCodeListLength) {
    return newAccountGasCost() * delegateCodeListLength;
}

@Override
public long calculateDelegateCodeGasRefund(final long alreadyExistingAccounts) {
    return existingAccountGasRefund * alreadyExistingAccounts;
}
```

`newAccountGasCost()` (inherited from the base `GasCalculator`)
returns 25000. Refund = `25000 − 12500 = 12500` per existing
authority. The dispatch flow is documented in
`ethereum/core/.../mainnet/CodeDelegationProcessor.java:60` (the
EIP-7702 spec wording is repeated as a Javadoc bullet). No
EIP-8037 plumbing yet. ✓ H1, H2, H3.

### erigon

Constants at `execution/protocol/params/protocol.go:207-208, 222`:

```go
PerEmptyAccountCost     = 25000
PerAuthBaseCost         = 12500
// …
PerAuthBaseCostEIP8037  = 7_500
```

Intrinsic gas at `execution/protocol/mdgas/intrinsic_gas.go:246-277`:

```go
// Add the cost of authorizations
if args.IsEIP8037 {
    regularCost, overflow := math.SafeMul(args.AuthorizationsLen, params.PerAuthBaseCostEIP8037)
    // … += regularCost to RegularGas …
    authCost, overflow := math.SafeMul(params.StateBytesNewAccount+params.StateBytesAuthBase, args.CostPerStateByte)
    // … *= AuthorizationsLen, += to StateGas …
} else {
    authCost, overflow := math.SafeMul(args.AuthorizationsLen, params.PerEmptyAccountCost)
    // … += authCost to RegularGas …
}
```

Refund at `execution/protocol/txn_executor.go:798`:

```go
st.state.AddRefund(params.PerEmptyAccountCost - params.PerAuthBaseCost)
// = 25000 - 12500 = 12500
```

erigon explicitly carries both EIP-7702 (`PerAuthBaseCost = 12500`)
and EIP-8037 (`PerAuthBaseCostEIP8037 = 7500`) constants and
fork-gates between them on `args.IsEIP8037` (Amsterdam activation).
At Prague the EIP-7702 path runs and the values match. ✓ H1, H2,
H3, H4.

### revm

`crates/primitives/src/eip7702.rs:6, 9`:

```rust
pub const PER_AUTH_BASE_COST:    u64 = 12500;
pub const PER_EMPTY_ACCOUNT_COST: u64 = 25000;
```

Refund formula in
`crates/context/interface/src/cfg/gas_params.rs:299-303`:

```rust
// EIP-7702 PER_EMPTY_ACCOUNT_COST gas
//   eip7702::PER_EMPTY_ACCOUNT_COST - eip7702::PER_AUTH_BASE_COST
// (25000 - 12500 = 12500)
eip7702::PER_EMPTY_ACCOUNT_COST - eip7702::PER_AUTH_BASE_COST
```

Spec-wording comment in
`crates/handler/src/pre_execution.rs:286`:

```rust
// 7. Add `PER_EMPTY_ACCOUNT_COST - PER_AUTH_BASE_COST` gas to the
//    global refund counter if `authority` exists in the trie.
```

revm carries comments at `gas_params.rs:335` referring to the
EIP-8037 split (`regular: PER_AUTH_BASE_COST_REGULAR (7500)` +
state gas) but the constants for the EIP-7702 path stand at
12500 / 25000 — the cleanest naming of all six. ✓ H1, H2, H3.

### ethrex

Constants at `crates/vm/levm/src/constants.rs:90-93`:

```rust
pub const PER_AUTH_BASE_COST:                u64 = 7500;   // ⚠ EIP-8037 value, EIP-7702 name
pub const PER_EMPTY_ACCOUNT_COST:            u64 = 25000;  // EIP-7702
// EIP-7702: refund per existing authority (pre-Amsterdam)
pub const REFUND_AUTH_PER_EXISTING_ACCOUNT:  u64 = 12500;  // EIP-7702 refund
```

ethrex's constant `PER_AUTH_BASE_COST` carries the EIP-7702 spec
**name** but holds the EIP-8037 **value** (7500). The Prague refund
value (12500) is held in a separately-named constant
`REFUND_AUTH_PER_EXISTING_ACCOUNT`. This is a naming-only
maintenance concern; functional behaviour is correct because the
constant is only used on the EIP-8037 branch.

Intrinsic gas at `crates/vm/levm/src/utils.rs:515-532`:

```rust
if fork >= Fork::Amsterdam {
    // EIP-8037: per-auth regular cost is PER_AUTH_BASE_COST,
    //   state is 135 * COST_PER_STATE_BYTE
    let regular_auth_cost = PER_AUTH_BASE_COST.checked_mul(amount_of_auth_tuples)?;
    regular_gas = regular_gas.checked_add(regular_auth_cost).ok_or(OutOfGas)?;
    let state_auth_cost = STATE_GAS_AUTH_TOTAL.checked_mul(amount_of_auth_tuples)?;
    state_gas = state_gas.checked_add(state_auth_cost).ok_or(OutOfGas)?;
} else {
    let authorization_list_cost = PER_EMPTY_ACCOUNT_COST.checked_mul(amount_of_auth_tuples)?;
    regular_gas = regular_gas.checked_add(authorization_list_cost).ok_or(OutOfGas)?;
}
```

Pre-Amsterdam (Prague) path uses `PER_EMPTY_ACCOUNT_COST = 25000`
per tuple as intrinsic ✓ H1.

Refund at `crates/vm/levm/src/utils.rs:339-363`:

```rust
// 7. Refund if authority exists in the trie.
// EIP-8037 (Amsterdam+): return STATE_BYTES_PER_NEW_ACCOUNT * COST_PER_STATE_BYTE
// to the state gas reservoir (the new-account portion of the auth state charge).
// Pre-Amsterdam: add REFUND_AUTH_PER_EXISTING_ACCOUNT (12500) to global refund counter.
// NOTE: Uses `exists` (account_exists in EELS / Exist in geth), NOT `!is_empty()`.
// An account can exist in the trie but be empty (e.g., has non-empty storage root).
if authority_exists {
    if self.env.config.fork >= Fork::Amsterdam {
        // … state-gas reservoir adjustments for Amsterdam …
    } else {
        refunded_gas = refunded_gas
            .checked_add(REFUND_AUTH_PER_EXISTING_ACCOUNT)
            .ok_or(InternalError::Overflow)?;
    }
}
```

✓ H3 — Prague refunds 12500 to the global counter.
✓ H4 — Amsterdam dispatch uses the state-gas reservoir, gated on
`fork >= Fork::Amsterdam`.

### nethermind

`Nethermind.Core/GasCostOf.cs:35, 69`:

```csharp
public const long NewAccount      = 25000;
public const long PerAuthBaseCost = 12500; // eip-7702
```

Refund formula appears in
`Nethermind.Evm/.../EthereumGasPolicy.cs:244` (within the per-tx
gas accounting):

```csharp
codeInsertRefunds > 0
    ? 0
    : (GasCostOf.NewAccount - GasCostOf.PerAuthBaseCost) * codeInsertRefunds;
// = (25000 - 12500) * count = 12500 * count
```

Per-auth intrinsic charge of `GasCostOf.NewAccount * count =
25000 * count` is wired through `TransactionProcessor.ProcessDelegations`.
No EIP-8037 plumbing yet. ✓ H1, H2, H3.

## Cross-reference table

| Client | `PER_EMPTY_ACCOUNT_COST` | `PER_AUTH_BASE_COST` (EIP-7702) | EIP-8037 value carried | Refund @ Prague | Fork-gate |
|---|---|---|---|---|---|
| geth       | 25000 (`CallNewAccountGas`)              | 12500 (`TxAuthTupleGas`)         | not yet                              | 12500 | n/a |
| besu       | 25000 (`newAccountGasCost()`)            | 12500 (`CodeDelegation.PER_AUTH_BASE_COST`) | not yet                  | 12500 | n/a |
| erigon     | 25000 (`PerEmptyAccountCost`)            | 12500 (`PerAuthBaseCost`)        | 7500 (`PerAuthBaseCostEIP8037`)      | 12500 | `args.IsEIP8037` |
| revm       | 25000 (`PER_EMPTY_ACCOUNT_COST`)         | 12500 (`PER_AUTH_BASE_COST`)     | comments only at gas_params.rs:335   | 12500 | n/a (yet) |
| ethrex     | 25000 (`PER_EMPTY_ACCOUNT_COST`)         | n/a — Prague refund held in `REFUND_AUTH_PER_EXISTING_ACCOUNT = 12500` | 7500 (held in `PER_AUTH_BASE_COST` — EIP-7702 *name*, EIP-8037 *value*) | 12500 (via `REFUND_AUTH_PER_EXISTING_ACCOUNT`) | `fork >= Fork::Amsterdam` |
| nethermind | 25000 (`GasCostOf.NewAccount`)           | 12500 (`GasCostOf.PerAuthBaseCost`) | not yet                          | 12500 | n/a |

**Functional convergence**: all six charge 25000 per auth tuple at
Prague intrinsic and refund 12500 per existing authority. The
naming quirk in ethrex does **not** produce a consensus divergence
because the constant is only consulted on the Amsterdam branch.

### Cross-cut with item #99 (EIP-161 empty-account predicate)

The refund condition reads "if authority exists in the trie". Each
client uses its own "exists" predicate:

- geth: `st.state.Exist(authority)`.
- besu: `worldUpdater.get(authority) != null`.
- erigon: `state.Exist(authority)` (geth-shaped).
- revm: `journal.exists(authority)`.
- ethrex: `authority_exists` flag — comment at
  `utils.rs:343-344`: *"An account can exist in the trie but be
  empty (e.g., has non-empty storage root)."*
- nethermind: `worldState.AccountExists(authority)`.

Item #99 found a 3-vs-3 split on the EIP-161 empty-account
predicate for accounts with `codeHash = 0` (uninitialized) but
non-empty in some other dimension. Because the EIP-7702 refund
condition piggybacks on each client's "exists" predicate, the
**3-vs-3 divergence from #99 propagates here** as a divergent
refund decision: some clients treat the codeHash-0 account as
"exists → refund 12500", others as "doesn't exist → no refund".

In production this case rarely fires because mainnet accounts have
canonical `codeHash = keccak256("") = 0xc5d2…` for EOAs and a
real codeHash for contracts; an account with literally zero
`codeHash` is not reachable through normal mainnet activity. The
divergence is therefore inherited at the synthetic-state level
only. From the perspective of this audit (#133's gas-constant
verification), no own divergence — the constants and refund value
are uniform.

### Cross-cut with item #119 (EIP-7702 auth tuple sigHash)

Item #119 closed the auth-tuple sigHash audit: all six clients
produce identical `keccak256(0x05 || RLP([chain_id, address,
nonce]))`. This audit (#133) covers the gas-accounting layer that
fires *after* the auth tuple has been signed and decoded. The two
audits are independent; both pass with no divergence.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — type-4 tx with single auth, fresh authority)*.
  - **Pre-state:** Authority address is freshly generated (no prior
    nonce, balance, or code).
  - **Trigger:** Send a type-4 tx with one auth tuple naming this
    authority.
  - **Per-client expected outcome:** Intrinsic gas charged = 25000;
    refund = 0; net = 25000.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — type-4 tx with single auth, existing
  authority)*.
  - **Pre-state:** Authority address has a prior nonce/balance
    (canonical EOA, `codeHash = keccak256("")`).
  - **Trigger:** Send a type-4 tx with one auth tuple naming this
    authority.
  - **Per-client expected outcome:** Intrinsic gas charged = 25000;
    refund = 12500; net = 12500.
  - **Divergence claim:** none expected.

- **F1.3** *(type-4 tx with N=10 auths, mix of fresh and existing)*.
  Cumulative intrinsic gas = 250000; cumulative refund = 12500 ×
  (number of existing). All six should agree.

### F2 — Adversarial probes

- **F2.1** *(priority — codeHash-0 authority refund)*.
  - **Pre-state:** Authority address with `codeHash = 0x00…00`
    (literally zero, not `keccak256("")`) but non-zero storage
    root (e.g., produced by SELFDESTRUCT then prior storage write
    on a custom chain). Reachable only via synthetic state.
  - **Trigger:** Send a type-4 tx with one auth tuple naming this
    authority.
  - **Per-client expected outcome:** **3-vs-3 split inherited from
    item #99**: clients that treat codeHash-0 as "exists" refund
    12500; clients that treat it as "not yet existing" don't.
  - **Divergence claim:** indirect — the divergence belongs to
    #99, not this audit.

- **F2.2** *(very large auth list — N = 1000)*. Intrinsic gas = 25M
  ≈ block gas limit. All six should accept the call without
  overflow (geth uses `uint64` arithmetic; ethrex uses
  `checked_mul`/`checked_add`; erigon uses `math.SafeMul`/`SafeAdd`).

### F3 — Cross-fork transition (Prague → Amsterdam)

- **F3.1** *(priority — last Prague block)*. Type-4 tx with auth
  list at `header.timestamp = amsterdamTime - 12`. Uses the
  EIP-7702 constants (25000 / 12500). All six produce identical
  gas accounting.
- **F3.2** *(first Amsterdam block, same tx payload)*. Same tx at
  `header.timestamp = amsterdamTime`. Switches to the EIP-8037
  regular+state-gas split. Currently only erigon and ethrex have
  EIP-8037 plumbing implemented; the other four clients will need
  to add it before Amsterdam activation. Worth re-running this
  audit at that point.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients carry
the correct EIP-7702 gas constants at Prague:

- `PER_EMPTY_ACCOUNT_COST = 25000` per auth tuple at intrinsic.
- `PER_AUTH_BASE_COST = 12500` driving a refund of 12500 per
  existing authority.
- EIP-8037 plumbing is fork-gated to Amsterdam in the two clients
  (erigon, ethrex) that already carry it.

**Naming quirk (not a consensus issue)**: ethrex's constant
`PER_AUTH_BASE_COST` holds the EIP-8037 value 7500 — only used on
the Amsterdam branch. The Prague refund value 12500 lives in a
separately-named `REFUND_AUTH_PER_EXISTING_ACCOUNT`. Behaviour is
correct; readers may be confused by the spec-name-vs-spec-value
mismatch. Recommendation (cosmetic): rename to
`EIP_8037_PER_AUTH_BASE_COST` or similar.

**Inherited #99 cross-cut**: the EIP-7702 refund condition reads
"if authority exists in the trie", so it inherits whichever
"exists" predicate each client uses. Item #99 found a 3-vs-3 split
on the codeHash-0-but-non-empty edge case; that divergence
propagates here as a divergent refund decision on synthetic state
only. From this audit's standpoint (gas-constant verification), no
own divergence — patching #99 propagates the fix into this
surface for free.

No code changes warranted for the constant values themselves.
Priority fuzz targets F1.1 / F1.2 (single-auth fresh vs existing)
give the strongest gas-accounting verification; F2.1 (codeHash-0
authority) exercises the #99 cross-cut; F3.1 / F3.2 are deferred
until the four clients without EIP-8037 plumbing add it ahead of
the Amsterdam activation.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_auth_gas_constants.go`. The probe drives
geth's live `params.CallNewAccountGas`,
`params.TxAuthTupleGas`, and `core.IntrinsicGas` across
auth-list sizes 0..1000:

```
$ cd vendor/go-ethereum && go run \
    ../../items/133/probe/check_auth_gas_constants.go

[H1] CallNewAccountGas = 25000 (PER_EMPTY_ACCOUNT_COST)
[H2] TxAuthTupleGas = 12500 (PER_AUTH_BASE_COST)
[H3] refund constant = CallNewAccountGas - TxAuthTupleGas = 12500

[F1.x] IntrinsicGas across N = 0/1/2/10/100/1000 auths
  N=0   → 21000 (TxGas)
  N=1   → 46000 (TxGas + 25000)
  N=2   → 71000
  N=10  → 271000
  N=100 → 2_521_000
  N=1000 → 25_021_000

  Δ(N=2 - N=1) = 25000 (per-tuple delta verified)
  Δ(N=10 - N=1) = 9 × 25000
  Δ(N=1000 - N=100) = 900 × 25000

[F1.1, F1.2] net cost:
  fresh authority: 25000 (no refund)
  existing authority: 12500 (= 25000 - 12500 = TxAuthTupleGas)

[F2.2] N=1000 (= 25M intrinsic gas) — no overflow

[H4 cross-check] CallNewAccountGas != 7500
                 TxAuthTupleGas != 7500
                 (Prague uses 25000/12500, NOT Amsterdam's 7500)

[arithmetic] PER_EMPTY_ACCOUNT_COST = 2 × PER_AUTH_BASE_COST
             (25000 = 2 × 12500) — Prague identity

Done. Checks: 21  Failures: 0
```

Notable structural witnesses:

  * **Constant values** verified directly against geth's
    `params` package: `CallNewAccountGas = 25000` (=
    PER_EMPTY_ACCOUNT_COST), `TxAuthTupleGas = 12500` (=
    PER_AUTH_BASE_COST). Drift in either constant at vendor
    bumps breaks the probe immediately.
  * **`core.IntrinsicGas` formula verification**: 6 auth-list
    sizes × per-tuple delta verification empirically anchors
    the formula `gas += N × 25000`. The deltas
    `Δ(N=10 − N=1) = 9 × 25000` and `Δ(N=1000 − N=100) =
    900 × 25000` confirm linear scaling.
  * **Net cost identity**: at Prague, the existing-authority
    net cost (`CallNewAccountGas − refund`) equals
    `TxAuthTupleGas` exactly — i.e., 12500 in, 12500 out
    after refund. This is the spec-mandated "halving"
    incentive for delegating to an existing account.
  * **H4 negation**: empirically rules out any accidental
    use of EIP-8037's 7500 value in geth's Prague path —
    neither constant equals 7500.
  * **Prague identity**: `PER_EMPTY_ACCOUNT_COST = 2 ×
    PER_AUTH_BASE_COST` (25000 = 2 × 12500) — a structural
    relation that the EIP-7702 spec encodes.
  * **F2.2 no-overflow**: 1000-element auth list (= 25M
    intrinsic gas) computed cleanly with `uint64`
    arithmetic.

The probe drives live geth symbols: `params.CallNewAccountGas`,
`params.TxAuthTupleGas`, `params.TxGas`, `core.IntrinsicGas`,
`types.SetCodeAuthorization`. Drift in any of them breaks
the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 21 corner cases including a 6-point
auth-list-size sweep with delta verification. The other
five clients are source-code-reviewed via the cross-reference
table for constant values, intrinsic-gas formula, refund
formula, and EIP-8037 fork-gating (where present in
erigon and ethrex).

Cross-cuts items #99 (EIP-161 empty-account predicate),
#119 (EIP-7702 auth tuple sigHash). The #99 3-vs-3 split
on the codeHash-0-but-non-empty edge case propagates to
this surface as a divergent refund decision on synthetic
state — no own divergence in this audit.

ethrex's naming quirk (`PER_AUTH_BASE_COST = 7500` holding
the EIP-8037 value despite the EIP-7702 name) is a cosmetic
maintenance concern; behaviour is correct because the
constant is only consulted on the Amsterdam branch.
