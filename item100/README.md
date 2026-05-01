# Item #100 — EIP-7702 auth tuple `chain_id == 0` (universal) (S1.4)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** items #82 (S1.1 7702 delegation cycles), #79 (S1.2 EXTCODE* on
delegated), #93 (S1.6 EIP-7623 floor cost on type-4).

## Question

EIP-7702 authorization tuple: `(chain_id, address, nonce, y_parity, r, s)`.
The `chain_id` field has special semantics:

- `chain_id != 0`: auth is valid only on the specific chain matching this ID.
- `chain_id == 0`: auth is valid on **any chain** ("universal" auth).

The S1.4 hypothesis: *"Implementation risk: a client treating 0 as
equality-only (`if auth.chain_id != current_chain reject`) incorrectly
rejects universal auths."*

A buggy client might code `if auth.chain_id != current { skip }` instead of
`if auth.chain_id != 0 && auth.chain_id != current { skip }`. This would
silently reject all universal auths, breaking cross-chain delegation use
cases.

## Hypotheses

- **H1.** All six clients implement the universal-chain pattern: skip iff
  `auth.chain_id != 0 && auth.chain_id != current_chain`.
- **H2.** All six accept auths with `chain_id == 0` regardless of current
  chain ID.
- **H3.** All six reject auths with `chain_id != 0 && chain_id != current`.
- **H4.** All six accept auths with `chain_id == current` (regardless of
  whether current happens to be 0).
- **H5 (chain_id > u64::MAX edge).** All six handle u256-range chain IDs.
- **H6.** Skip-on-mismatch is silent (continue to next auth tuple) rather
  than fail-the-tx.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via consistent
implementation patterns. **Hypothesis disconfirmed.**

### revm (`crates/handler/src/pre_execution.rs:230-233`)

```rust
let auth_chain_id = authorization.chain_id();
if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) {
    continue;
}
```

Universal-chain pattern: continue (skip this auth) iff `chain_id` is non-zero
AND mismatches current. Auth with `chain_id == 0` is accepted on any chain.
✓ H1, H2, H6.

### go-ethereum (`core/state_transition.go:612-617`)

```go
// validateAuthorization validates an EIP-7702 authorization against the state.
func (st *stateTransition) validateAuthorization(auth *types.SetCodeAuthorization) (authority common.Address, err error) {
    // Verify chain ID is null or equal to current chain ID.
    if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(st.evm.ChainConfig().ChainID) != 0 {
        return authority, ErrAuthorizationWrongChainID
    }
    // ...
}
```

Same pattern. **Comment at line 614** explicitly documents the semantics:
"Verify chain ID is null or equal to current chain ID." ✓ H1, H2.

Note: geth returns `ErrAuthorizationWrongChainID` rather than silently
continuing. The error is consumed by the auth-list processing loop which
treats it as "skip this auth" (per item #82's audit).

### erigon (`execution/protocol/txn_executor.go:736-740`)

```go
// 1. chainId check
if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
    log.Debug("invalid chainID, skipping", "chainId", auth.ChainID, "auth index", i)
    continue;
}
```

Universal-chain pattern. **Notable**: uses **string comparison**
(`chainID != auth.ChainID.String()`) instead of numeric. The local
`chainID` variable is the chain's ID converted to string. Both sides come
from the same encoding (canonical decimal string of uint256), so the
comparison is semantically equivalent to numeric. ✓ H1, H2, H6.

### besu (`ethereum/core/.../mainnet/CodeDelegationProcessor.java:94-102`)

```java
if (maybeChainId.isPresent()
    && !codeDelegation.chainId().equals(BigInteger.ZERO)
    && !maybeChainId.get().equals(codeDelegation.chainId())) {
    LOG.trace(
        "Invalid chain id for code delegation. Expected: {}, Actual: {}",
        maybeChainId.get(),
        codeDelegation.chainId());
    return;
}
```

Three-clause check: skip iff
1. Chain ID is provided (`maybeChainId.isPresent()`),
2. Auth chain ID is non-zero (`!codeDelegation.chainId().equals(ZERO)`),
3. Auth chain ID doesn't match current.

Slightly different structure (extra `isPresent()` clause for defensive
handling of unconfigured chain), but the universal-chain semantics match.
For a configured chain, the second and third clauses dominate — same as
other clients. ✓ H1, H2, H6.

### nethermind (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:361-365`)

```csharp
if (authorizationTuple.ChainId != 0 && SpecProvider.ChainId != authorizationTuple.ChainId)
{
    error = $"Chain id ({authorizationTuple.ChainId}) does not match.";
    return AuthorizationTupleResult.InvalidChainId;
}
```

Direct numeric comparison. Universal-chain pattern. ✓ H1, H2.

Note: returns `AuthorizationTupleResult.InvalidChainId` rather than
`continue`-ing. The result enum has explicit `InvalidChainId` value;
the calling auth-list loop converts this to "skip this auth" (per item
#82 audit).

### ethrex (`crates/vm/levm/src/utils.rs:285-294`)

```rust
for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
    let chain_id_not_equals_this_chain_id = auth_tuple.chain_id != self.env.chain_id;
    let chain_id_not_zero = !auth_tuple.chain_id.is_zero();

    // 1. Verify the chain id is either 0 or the chain's current ID.
    if chain_id_not_zero && chain_id_not_equals_this_chain_id {
        continue;
    }
    // ...
}
```

Most-readable form: explicitly named booleans. Universal-chain pattern. ✓
H1, H2, H6.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 universal-chain pattern | ✓ | ✓ | ✓ string-cmp | ✓ 3-clause | ✓ | ✓ |
| H2 chain_id==0 accepted | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 chain_id != 0 && != current rejected | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H4 chain_id == current accepted | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H5 u256-range chain IDs | ✓ U256 cmp | ✓ big.Int.CmpBig | ✓ uint256 → string | ✓ BigInteger.equals | ✓ UInt256 cmp | ✓ U256 cmp |
| H6 skip-not-fail | ✓ continue | ✓ err consumed by loop | ✓ continue | ✓ return (loop continues) | ✓ result enum | ✓ continue |

### Comparison-type idiom

| Client | Comparison type |
|---|---|
| revm | `U256` direct cmp |
| geth | `big.Int.CmpBig(big.Int)` (returns -1/0/1) |
| erigon | **String comparison** of canonical decimal strings |
| besu | `BigInteger.equals(BigInteger)` |
| nethermind | `UInt256 != UInt256` direct |
| ethrex | `U256` direct cmp |

5 clients use direct numeric comparison; erigon uses string comparison. All
6 produce the same observable behavior because the strings are canonical
decimal representations of the same numeric value.

## Fuzzing vectors

### T1 — Mainline universal-chain probes

- **T1.1 (canonical universal auth on mainnet).** Type-4 tx on chain ID 1
  (mainnet) with auth tuple having `chain_id = 0`. Expected: auth
  accepted, delegation applied. All six clients should agree.

- **T1.2 (canonical universal auth on Sepolia).** Same auth (with
  `chain_id = 0`) submitted on Sepolia (chain ID 11155111). Expected:
  same auth accepted on Sepolia. All six.

- **T1.3 (universal auth on synthetic chain ID 12345).** Same auth on a
  custom chain. Expected: accepted. All six.

- **T1.4 (chain-specific auth matching).** Auth with `chain_id = 1` on
  mainnet (chain ID 1). Expected: accepted (matches). All six.

### T2 — Adversarial probes

- **T2.1 (chain-specific auth not matching current).** Auth with
  `chain_id = 1` on Sepolia (chain ID 11155111). Expected: rejected
  (not universal, doesn't match). All six skip this auth.

- **T2.2 (priority — chain_id == 0 with all other auth fields valid on a
  chain that itself happens to have chain_id == 0).** Hypothetical: a chain
  configured with `chain_id = 0` (rare but valid per EIP-155 disabling
  replay protection). Auth with `chain_id = 0`. Both interpretations
  (universal or matches-current-zero) yield the same result: auth
  accepted. Verifies the universal-vs-equality logic produces the same
  behavior at this corner.

- **T2.3 (chain_id > u64::MAX).** Auth with `chain_id = 2^64` (just past
  u64 boundary). All six clients should compare correctly using their
  u256/BigInt types and reject (assuming current chain ID < 2^64).
  Verifies H5.

- **T2.4 (chain_id = u256::MAX).** Auth with `chain_id =
  0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF`.
  Should be rejected on any chain whose ID < u256::MAX (i.e., all real
  chains). All six.

- **T2.5 (auth list mixing universal + chain-specific).** Type-4 tx with
  3 auths: `[(chain_id=0), (chain_id=1), (chain_id=11155111)]`. On
  mainnet (chain 1): all three are processed (universal, matches,
  doesn't-match). The first two are accepted; the third skipped. All
  six should produce identical state changes.

### T3 — Erigon string-comparison robustness

- **T3.1 (priority — erigon string-cmp edge).** Probe whether erigon's
  `chainID != auth.ChainID.String()` could mis-compare due to
  string-encoding anomalies:
  - Leading zeros: `"01"` vs `"1"`. `String()` should produce canonical
    `"1"` for both. ✓
  - Whitespace: `String()` produces clean output, no whitespace.
  - Hex vs decimal: `String()` uses decimal. Both sides go through
    `.String()` so consistent.
  - Verify by feeding auths with chain_id values that have potentially
    confusing string representations and confirming erigon agrees with
    other clients.

### T4 — Auth-list interaction probes

- **T4.1 (chain_id mismatch + nonce mismatch — order of skip).** Auth
  with `chain_id = wrong` AND `nonce = wrong`. Should be skipped on
  chain_id check (first); the nonce check never fires. Verifies the
  chain_id check happens before nonce check in all clients.

- **T4.2 (universal auth + nonce reuse across chains).** Auth with
  `chain_id = 0, nonce = N` is signed by authority A. Submitted on
  chain X first → A's nonce becomes N+1. Then submitted on chain Y →
  A's nonce on chain Y is still 0 (independent state); auth is
  accepted on Y. Verifies that "universal" only applies to chain_id
  field, not nonce.

## Negative controls

- **N1 (chain-specific auth on its target chain).** Auth `chain_id = 1`
  on chain 1. Accepted. Trivial baseline.

- **N2 (auth list with all chain-specific entries matching current).**
  All entries have `chain_id = current`. All accepted.

- **N3 (auth list with all chain-specific entries NOT matching).** All
  entries have wrong chain_id. All skipped. Tx execution proceeds with
  no delegations applied.

- **N4 (empty auth list on type-4 tx).** Type-4 tx with no auths.
  Per spec, type-4 must have at least one auth. Tx-pool should reject
  this as malformed (separate validation, not the chain_id check).

## Priority fuzz targets

1. **T1.1 / T1.2 (universal auth on different chains)** — basic cross-
   chain validation that the universal semantics work. Reachability A.

2. **T3.1 (erigon string-cmp robustness)** — only erigon uses string
   comparison; verify it produces identical results to the numeric
   clients across various chain ID representations.

3. **T2.5 (mixed auth list)** — ensures the chain_id filter is per-auth
   (not all-or-none) and order-independent.

## Shared-code risk surface

- **revm and reth**: share `revm-handler::pre_execution::apply_auth_list`.
- **geth and erigon**: independent implementations. Geth uses big.Int
  numeric comparison, erigon uses string comparison.
- **besu**: BigInteger numeric. Independent.
- **nethermind**: UInt256 numeric. Independent.
- **ethrex**: U256 numeric. Independent.

The "universal-chain pattern" is enforced by **6 independent
implementations** (5 numeric + 1 string-based). The bug class proposed
by S1.4 (treating 0 as equality-only) would require a copy-paste error
in any single client's logic. None found.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly implement the
EIP-7702 universal-chain semantics: auth tuples with `chain_id == 0`
are accepted on any chain, while `chain_id != 0` is checked for exact
match. The proposed bug (treating 0 as equality-only) does not exist
in any of the six implementations.

The implementation diversity (5 numeric comparisons + 1 string
comparison + 3 distinct integer types: U256/uint256/UInt256/big.Int/
BigInteger) all converge on the same observable behavior across all
boundaries (chain_id ∈ {0, current, mismatch, > u64::MAX, u256::MAX}).

No code changes warranted. Priority fuzz targets T1.1, T3.1, T2.5
close the verification loop on the universal-chain semantics.

## Recommendations (out of scope)

1. **EIP-7702 spec**: explicitly mention that `chain_id = 0` is the
   "universal" sentinel. Currently implied by the spec but worth
   making explicit for future implementers.

2. **Erigon string-comparison consistency**: while semantically
   correct, the string-based comparison is structurally different from
   the other 5 clients. Consider switching to numeric comparison for
   defense-in-depth (avoids any future risk of canonical-string
   divergence). Cosmetic.

3. **EF state-test coverage**: include explicit `chain_id = 0` test
   vectors in the EIP-7702 suite to lock in the universal-chain
   semantics.
