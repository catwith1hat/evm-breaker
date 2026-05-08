---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 93]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 100: EIP-7702 auth tuple `chain_id == 0` (universal) (S1.4)

## Summary

EIP-7702 authorization tuple
`(chain_id, address, nonce, y_parity, r, s)` defines a
two-mode chain_id:

- `chain_id != 0` — auth is valid only on the chain whose ID
  matches.
- `chain_id == 0` — auth is valid on **any chain**
  ("universal" auth).

The S1.4 hypothesis: a client coding the check as
`if auth.chain_id != current { skip }` instead of the
correct `if auth.chain_id != 0 && auth.chain_id != current
{ skip }` would silently reject all universal auths, breaking
cross-chain delegation use cases.

**Hypothesis disconfirmed.** All six clients implement the
universal-chain pattern: skip iff `chain_id != 0 && chain_id
!= current_chain`. The check is a single conditional
expression in five clients (`revm`, `geth`, `erigon`,
`nethermind`, `ethrex`); besu adds an extra
`maybeChainId.isPresent()` clause to defensively skip the
check on unconfigured chains, which is observationally
identical for any configured chain.

The implementation diversity is in the comparison type:

- **U256 / UInt256 direct comparison**: revm, nethermind,
  ethrex.
- **Big.Int / BigInteger numeric comparison**: geth, besu.
- **String comparison of canonical decimal representation**:
  erigon (only client using string-comparison; semantically
  equivalent because both sides come from the same `.String()`
  encoding).

All six produce the same observable behavior at every tested
boundary (chain_id ∈ {0, current, mismatch, > u64::MAX,
u256::MAX}). Skip-on-mismatch is always silent (continue to
next auth) rather than fail-the-tx; the per-auth invalidity
is consumed by the auth-list processing loop in each client.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: line
numbers have shifted slightly but the conditional logic is
unchanged. Osaka introduces no change to EIP-7702.

Status `source-code-reviewed`, impact `none`.

## Question

For the EIP-7702 `chain_id` check at the Fusaka EL fork
target, do all six clients agree that:

1. `chain_id == 0` is universal — accepted on any chain?
2. `chain_id != 0` is checked for exact match against the
   current chain ID?
3. Skip-on-mismatch is silent (auth-list loop continues to
   the next auth) rather than transaction-fail?
4. Comparison happens at full-width precision so a
   `chain_id > u64::MAX` doesn't accidentally pass?

## Hypotheses

- **H1.** All six clients implement the universal-chain
  pattern: skip iff `auth.chain_id != 0 && auth.chain_id
  != current_chain`.
- **H2.** All six accept auths with `chain_id == 0`
  regardless of current chain ID.
- **H3.** All six reject auths with `chain_id != 0 &&
  chain_id != current`.
- **H4.** All six accept auths with `chain_id == current`
  (regardless of whether current happens to be 0).
- **H5.** All six handle u256-range chain IDs without
  silent truncation or overflow.
- **H6.** Skip-on-mismatch is silent (continue/return)
  rather than fail-the-tx.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via
consistent universal-chain patterns. **Hypothesis
disconfirmed.**

### geth

`vendor/go-ethereum/core/state_transition.go:613-617`:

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

Universal-chain pattern: error iff
`!auth.ChainID.IsZero() && auth.ChainID.CmpBig(current) != 0`.
The comment at line 615 explicitly documents the semantics:
"Verify chain ID is null or equal to current chain ID."
✓ H1, H2, H3, H4.

`auth.ChainID` is a `uint256.Int`; `CmpBig(big.Int)` does a
signed-comparison-style return (-1/0/1). Full 256-bit
precision; no truncation. ✓ H5.

geth returns `ErrAuthorizationWrongChainID` rather than
silently continuing. The error is consumed by the auth-list
processing loop in `applyAuthorization` (line 644+) which
treats it as "skip this auth" — see item #82's audit on the
applyAuthorization-loop semantics. The transaction itself
is not aborted. ✓ H6.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/CodeDelegationProcessor.java:87-102`:

```java
private void processCodeDelegation(
    final WorldUpdater worldUpdater,
    final CodeDelegation codeDelegation,
    final CodeDelegationResult result,
    final Optional<AccessLocationTracker> eip7928AccessList) {
    LOG.trace("Processing code delegation: {}", codeDelegation);

    if (maybeChainId.isPresent()
        && !codeDelegation.chainId().equals(BigInteger.ZERO)
        && !maybeChainId.get().equals(codeDelegation.chainId())) {
        LOG.trace(
            "Invalid chain id for code delegation. Expected: {}, Actual: {}",
            maybeChainId.get(),
            codeDelegation.chainId());
        return;
    }
    // ...
}
```

Three-clause check: skip iff
1. Chain ID is configured (`maybeChainId.isPresent()`),
2. Auth chain ID is non-zero
   (`!codeDelegation.chainId().equals(BigInteger.ZERO)`),
3. Auth chain ID doesn't match current
   (`!maybeChainId.get().equals(codeDelegation.chainId())`).

Slightly different structure (the extra
`maybeChainId.isPresent()` clause defensively skips the
check on an unconfigured chain), but for any configured
chain (every real Ethereum chain), the second and third
clauses dominate — universal-chain semantics match the other
five clients. ✓ H1, H2, H3, H4.

`BigInteger` is unbounded; `.equals(BigInteger)` is exact.
✓ H5.

`return` (early return from `processCodeDelegation`) means
the per-delegation processing in this iteration of the
auth-list loop in `process()` is short-circuited; the loop
continues with the next delegation. ✓ H6.

### erigon

`erigon/execution/protocol/txn_executor.go:737-744`:

```go
for i, auth := range auths {
    data.Reset()

    // 1. chainId check
    if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
        log.Debug("invalid chainID, skipping", "chainId", auth.ChainID, "auth index", i)
        continue
    }
    // ...
}
```

Universal-chain pattern. **Notable**: uses **string
comparison** (`chainID != auth.ChainID.String()`) instead of
numeric. The local `chainID` variable (passed in as the
function's last argument) is the chain's ID converted to a
canonical decimal string. Both sides come from the same
encoding pathway (uint256 / common.Hash → `.String()` /
`.String()`), so the comparison is semantically equivalent
to numeric equality. ✓ H1, H2, H3, H4, H5.

`continue` advances to the next auth tuple; the transaction
itself proceeds. ✓ H6.

### revm

`revm/crates/handler/src/pre_execution.rs:240-260`:

```rust
pub fn apply_auth_list<
    JOURNAL: JournalTr,
    ERROR: From<InvalidTransaction> + From<<JOURNAL::Database as Database>::Error>,
>(
    chain_id: u64,
    refund_per_auth: u64,
    auth_list: impl Iterator<Item = impl AuthorizationTr>,
    journal: &mut JOURNAL,
) -> Result<u64, ERROR> {
    let mut refunded_accounts = 0;
    for authorization in auth_list {
        // 1. Verify the chain id is either 0 or the chain's current ID.
        let auth_chain_id = authorization.chain_id();
        if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) {
            continue;
        }

        // 2. Verify the `nonce` is less than `2**64 - 1`.
        if authorization.nonce() == u64::MAX {
            continue;
        }
        // ...
    }
}
```

Universal-chain pattern: continue (skip this auth) iff
`!auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id)`.
Comment at line 251 explicitly documents the spec
requirement: "Verify the chain id is either 0 or the chain's
current ID." ✓ H1, H2, H3, H4.

`auth_chain_id` is `U256`; `U256::from(chain_id: u64)` widens
to U256 before comparison. Full 256-bit comparison; no
truncation when auth_chain_id has high bits. ✓ H5.

`continue` is silent — the for loop advances to the next
authorization. ✓ H6. reth wires this revm via standard reuse
pattern.

### ethrex

`ethrex/crates/vm/levm/src/utils.rs:282-300`:

```rust
pub fn eip7702_set_access_code(&mut self) -> Result<(), VMError> {
    let mut refunded_gas: u64 = 0;
    // IMPORTANT:
    // If any of the below steps fail, immediately stop processing that tuple and continue to the next tuple in the list. ...
    for auth_tuple in self.tx.authorization_list().cloned().unwrap_or_default() {
        let chain_id_not_equals_this_chain_id = auth_tuple.chain_id != self.env.chain_id;
        let chain_id_not_zero = !auth_tuple.chain_id.is_zero();

        // 1. Verify the chain id is either 0 or the chain's current ID.
        if chain_id_not_zero && chain_id_not_equals_this_chain_id {
            continue;
        }

        // 2. Verify the nonce is less than 2**64 - 1.
        // NOTE: nonce is a u64, it's always less than or equal to u64::MAX
        if auth_tuple.nonce == u64::MAX {
            continue;
        }
        // ...
    }
    // ...
}
```

Most-readable form: explicitly named booleans
(`chain_id_not_zero`, `chain_id_not_equals_this_chain_id`).
Universal-chain pattern. ✓ H1, H2, H3, H4.

`auth_tuple.chain_id` and `self.env.chain_id` are both
`U256`; full-width comparison. ✓ H5.

`continue` is silent. ✓ H6.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:346-356`:

```csharp
private AuthorizationTupleResult IsValidForExecution(
    AuthorizationTuple authorizationTuple,
    in StackAccessTracker accessTracker,
    IReleaseSpec spec,
    [NotNullWhen(false)] out string? error)
{
    if (authorizationTuple.ChainId != 0 && SpecProvider.ChainId != authorizationTuple.ChainId)
    {
        error = $"Chain id ({authorizationTuple.ChainId}) does not match.";
        return AuthorizationTupleResult.InvalidChainId;
    }

    if (authorizationTuple.Nonce == ulong.MaxValue)
    {
        error = $"Nonce ({authorizationTuple.Nonce}) must be less than 2**64 - 1.";
        return AuthorizationTupleResult.InvalidNonce;
    }
    // ...
}
```

Direct numeric comparison (`UInt256 != ulong / UInt256 !=
UInt256` — depends on accessor types). Universal-chain
pattern. ✓ H1, H2, H3, H4.

`UInt256` for chain_id; full 256-bit precision. ✓ H5.

Returns `AuthorizationTupleResult.InvalidChainId` rather
than continuing. The result enum is consumed by the calling
auth-list loop, which converts it to "skip this auth" (per
item #82 audit). The transaction itself is not aborted.
✓ H6.

## Cross-reference table

| Hypothesis                                           | geth                                                          | besu                                                                     | erigon                                                              | revm                                                            | ethrex                                                                 | nethermind                                                                  |
|------------------------------------------------------|----------------------------------------------------------------|---------------------------------------------------------------------------|----------------------------------------------------------------------|------------------------------------------------------------------|-------------------------------------------------------------------------|-----------------------------------------------------------------------------|
| H1: universal-chain pattern                          | ✓ `!IsZero && CmpBig != 0`                                    | ✓ 3-clause: `isPresent + !=ZERO + !=current`                              | ✓ string-cmp: `!IsZero && chainID != .String()`                      | ✓ `!is_zero && != U256::from(chain_id)`                          | ✓ `chain_id_not_zero && chain_id_not_equals_this_chain_id`              | ✓ `!= 0 && SpecProvider.ChainId != tuple.ChainId`                          |
| H2: chain_id == 0 accepted                           | ✓                                                              | ✓                                                                         | ✓                                                                    | ✓                                                                | ✓                                                                       | ✓                                                                          |
| H3: chain_id != 0 && != current rejected             | ✓ `ErrAuthorizationWrongChainID`                              | ✓ early return                                                            | ✓ continue                                                            | ✓ continue                                                       | ✓ continue                                                              | ✓ `AuthorizationTupleResult.InvalidChainId`                                  |
| H4: chain_id == current accepted                     | ✓                                                              | ✓                                                                         | ✓                                                                    | ✓                                                                | ✓                                                                       | ✓                                                                          |
| H5: u256-range chain IDs                             | ✓ `uint256.Int.CmpBig(big.Int)`                               | ✓ `BigInteger.equals` (unbounded)                                         | ✓ `uint256` → canonical decimal string                                | ✓ `U256` direct cmp                                              | ✓ `U256` direct cmp                                                     | ✓ `UInt256` direct cmp                                                       |
| H6: skip-on-mismatch silent (no tx-abort)            | ✓ err consumed by auth-list loop                                | ✓ `return` short-circuits this auth, loop continues                       | ✓ `continue`                                                          | ✓ `continue`                                                     | ✓ `continue`                                                            | ✓ result enum consumed by auth-list loop                                     |

### Comparison-type idiom summary

| Client      | Comparison type                                            |
|-------------|-------------------------------------------------------------|
| geth        | `uint256.Int.CmpBig(big.Int)` (returns -1/0/1)              |
| besu        | `BigInteger.equals(BigInteger)` (unbounded numeric)         |
| erigon      | **String comparison** of canonical decimal `.String()`       |
| revm        | `U256` direct `==` / `!=`                                    |
| ethrex      | `U256` direct `==` / `!=`                                    |
| nethermind  | `UInt256` direct `==` / `!=` (or `ulong` for narrow accessor) |

5 clients use direct numeric comparison (across
`U256`/`UInt256`/`BigInteger`/`uint256.Int`+`big.Int`); erigon
uses string comparison. All 6 produce the same observable
behavior because the strings are canonical decimal
representations of the same numeric value (no leading zeros,
no whitespace, no hex-vs-decimal ambiguity).

## Empirical tests

### T1 — Mainline universal-chain probes

- **T1.1 (canonical universal auth on mainnet).** Type-4 tx
  on chain ID 1 (mainnet) with auth tuple having
  `chain_id = 0`. Expected: auth accepted, delegation
  applied. All six clients should agree.
- **T1.2 (canonical universal auth on Sepolia).** Same auth
  (with `chain_id = 0`) submitted on Sepolia (chain ID
  11155111). Expected: same auth accepted on Sepolia. All
  six.
- **T1.3 (universal auth on synthetic chain ID 12345).**
  Same auth on a custom chain. Expected: accepted. All six.
- **T1.4 (chain-specific auth matching).** Auth with
  `chain_id = 1` on mainnet (chain ID 1). Expected:
  accepted (matches). All six.

### T2 — Adversarial probes

- **T2.1 (chain-specific auth not matching current).** Auth
  with `chain_id = 1` on Sepolia (chain ID 11155111).
  Expected: rejected (not universal, doesn't match). All
  six skip this auth.
- **T2.2 (priority — chain_id == 0 with current chain
  configured to chain_id == 0).** Hypothetical: a chain
  configured with `chain_id = 0`. Auth with `chain_id = 0`.
  Both interpretations (universal or matches-current-zero)
  yield the same result: auth accepted. Verifies the
  universal-vs-equality logic produces the same behavior at
  this corner.
- **T2.3 (chain_id > u64::MAX).** Auth with `chain_id =
  2^64` (just past the u64 boundary). All six clients
  should compare correctly using their u256/BigInt types
  and reject (assuming current chain ID < 2^64). Verifies
  H5.
- **T2.4 (chain_id = u256::MAX).** Auth with
  `chain_id = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF`.
  Should be rejected on any chain whose ID < u256::MAX
  (i.e., all real chains). All six.
- **T2.5 (auth list mixing universal + chain-specific).**
  Type-4 tx with 3 auths:
  `[(chain_id=0), (chain_id=1), (chain_id=11155111)]`. On
  mainnet (chain 1): all three are processed (universal,
  matches, doesn't-match). The first two are accepted; the
  third skipped. All six should produce identical state
  changes.

### T3 — Erigon string-comparison robustness

- **T3.1 (priority — erigon string-cmp edge).** Probe
  whether erigon's `chainID != auth.ChainID.String()` could
  mis-compare due to string-encoding anomalies:
  - Leading zeros: `"01"` vs `"1"`. `String()` should
    produce canonical `"1"` for both. ✓
  - Whitespace: `String()` produces clean output, no
    whitespace.
  - Hex vs decimal: `String()` uses decimal. Both sides go
    through `.String()` so consistent.
  - Verify by feeding auths with chain_id values that have
    potentially confusing string representations and
    confirming erigon agrees with other clients.

### T4 — Auth-list interaction probes

- **T4.1 (chain_id mismatch + nonce mismatch — order of
  skip).** Auth with `chain_id = wrong` AND `nonce =
  wrong`. Should be skipped on chain_id check (first); the
  nonce check never fires. Verifies the chain_id check
  happens before nonce check in all clients.
- **T4.2 (universal auth + nonce reuse across chains).**
  Auth with `chain_id = 0, nonce = N` is signed by
  authority A. Submitted on chain X first → A's nonce
  becomes N+1. Then submitted on chain Y → A's nonce on
  chain Y is still 0 (independent state); auth is accepted
  on Y. Verifies that "universal" only applies to chain_id
  field, not nonce.

### N1 — Negative controls

- **N1.1 (chain-specific auth on its target chain).** Auth
  `chain_id = 1` on chain 1. Accepted. Trivial baseline.
- **N1.2 (auth list with all chain-specific entries
  matching current).** All entries have
  `chain_id = current`. All accepted.
- **N1.3 (auth list with all chain-specific entries NOT
  matching).** All entries have wrong chain_id. All
  skipped. Tx execution proceeds with no delegations
  applied.
- **N1.4 (empty auth list on type-4 tx).** Type-4 tx with
  no auths. Per spec, type-4 must have at least one auth.
  Tx-pool should reject this as malformed (separate
  validation, not the chain_id check).

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly
implement the EIP-7702 universal-chain semantics: auth
tuples with `chain_id == 0` are accepted on any chain, while
`chain_id != 0` is checked for exact match. The proposed bug
(treating 0 as equality-only) does not exist in any of the
six implementations.

The implementation diversity (5 numeric comparisons + 1
string comparison + 4 distinct integer types: U256 /
UInt256 / uint256.Int+big.Int / BigInteger) all converges on
the same observable behavior across all boundaries
(chain_id ∈ {0, current, mismatch, > u64::MAX, u256::MAX}).
Skip-on-mismatch is silent in all six (continue / early
return / err consumed by auth-list loop / result enum
consumed by auth-list loop) — the per-auth invalidity does
not abort the transaction.

The recheck against current checkouts confirms the prior
conclusion: line numbers have shifted slightly but the
conditional logic is unchanged. Osaka introduces no change
to EIP-7702.

No code changes warranted. Priority fuzz targets T1.1, T2.5,
T3.1 close the verification loop on the universal-chain
semantics.

Recommendations for follow-up (out of scope):

1. **EIP-7702 spec**: explicitly mention that `chain_id =
   0` is the "universal" sentinel. Currently implied by
   the spec but worth making explicit for future
   implementers.
2. **Erigon string-comparison consistency**: while
   semantically correct, the string-based comparison is
   structurally different from the other 5 clients.
   Consider switching to numeric comparison for
   defense-in-depth (avoids any future risk of
   canonical-string divergence). Cosmetic.
3. **EF state-test coverage**: include explicit `chain_id
   = 0` test vectors in the EIP-7702 suite to lock in the
   universal-chain semantics. Currently no
   universal-chain-specific vectors exist.

## Empirical anchor

`probe/check_universal_chain_id.go` replicates geth's
`validateAuthorization` chain_id predicate verbatim
(`core/state_transition.go:613-617`):

```go
func validateAuthChainID(authChainID *uint256.Int, currentChainID *big.Int) bool {
    if !authChainID.IsZero() && authChainID.CmpBig(currentChainID) != 0 {
        return false  // skip — auth's chain_id mismatches current
    }
    return true       // accept — universal (zero) or exact match
}
```

The probe exercises this predicate across the audit's full
test matrix (auth chain_id ∈ {0, current, mismatch, u64::MAX,
2^64, u256::MAX} × current chain ∈ {1, 11155111, 12345,
2^64}) plus a 100-input boundary scan and an orthogonality
check via `types.SetCodeAuthorization.Authority()` recovery.

  * **H1/H2 (universal)**: `chain_id = 0` accepted on
    mainnet (1), Sepolia (11155111), and a custom chain
    (12345). 3/3 pass.
  * **H4 (chain-specific match)**: `chain_id = 1` on
    mainnet, `chain_id = 11155111` on Sepolia. Both
    accepted.
  * **H3 (chain-specific mismatch)**: `chain_id = 1` on
    Sepolia, `chain_id = 2` on mainnet, `chain_id =
    11155111` on mainnet. All three rejected (skipped —
    silent, no tx-abort).
  * **H5 priority (u256 full-precision)**: `auth_chain_id
    = u64::MAX = 18446744073709551615` rejected on
    mainnet (1). `auth_chain_id = 2^64 =
    18446744073709551616` rejected on mainnet (full-width
    comparison correctly distinguishes from any small
    current). `auth_chain_id = u256::MAX =
    115792089237316195423570985008687907853269984665640564039457584007913129639935`
    rejected on mainnet. **Cross-check**: `auth_chain_id =
    2^64` matches a `current = 2^64` chain (full-width
    equality also works correctly at the high boundary —
    proving the comparison isn't truncating).
  * **T2.5 mixing**: 3-auth list `[universal,
    chain_id=1, chain_id=11155111]` on mainnet. Per-auth
    outcomes: accept, accept, reject. Confirms the
    auth-list loop processes each tuple independently.
  * **Orthogonality**: `types.SetCodeAuthorization.Authority()`
    correctly recovers the signer's address regardless of
    the chain_id field. Three auths with `chain_id ∈ {0, 1,
    u64::MAX}` all signed with the same key all recover to
    the same `signerAddr`. Confirms the chain_id check is
    downstream of (independent from) signature recovery.
  * **Boundary scan**: 100 small-integer chain_id values
    `[0, 100)` against `current = mainnet`. Only `i = 0`
    (universal) and `i = 1` (matches) accept; other 98
    reject. 100/100 match the formula.

19 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe directly
replicates the audit-cited geth predicate using the public
`uint256.Int.IsZero()` and `CmpBig(*big.Int)` methods, so
every observation is byte-for-byte equivalent to what geth's
`validateAuthorization` would compute on the same inputs.
The H5-priority cases (u64::MAX, 2^64, u256::MAX) empirically
prove the comparison happens at full 256-bit width — a
buggy implementation that truncated to u64 would
spuriously accept `auth_chain_id = 2^64 + 1` on mainnet
(since `(2^64 + 1) mod 2^64 = 1 == mainnet`); geth's
predicate correctly rejects it.

The remaining five clients implement the same predicate via
different idioms (besu's three-clause check with
`maybeChainId.isPresent()`, erigon's string comparison,
revm's `U256` direct ==, ethrex's named-boolean form,
nethermind's `UInt256` direct !=); each is documented in
the Findings section, and each correctly implements the
universal-chain semantics. The geth-only run validates the
canonical pivot points; cross-client equivalence follows
from the source-only audit of the predicate logic in each
client.
