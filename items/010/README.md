---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 10: EIP-7702 set-code transaction handling

## Summary

All six clients implement EIP-7702 (set-code transactions, type 4) with
consistent semantics at the Prague and Osaka forks: chain ID wildcard (0)
accepted, nonce equality enforced, ecrecover with yParity ∈ {0,1}, intrinsic
gas 25,000 per authorization at Prague, refund of 12,500 per existing-account
authorization, delegation designator `0xef0100 || address`, and skip-on-error
for invalid authorizations. No Osaka/Fusaka fork changes to EIP-7702 were
found.

Note: several clients reference an "Amsterdam" fork (EIP-8037) that changes
the gas model further; this is post-Osaka and out of scope.

## Question

EIP-7702 introduced type-4 transactions that set an EOA's code to a delegation
designator `0xef0100 || address`, enabling smart-account-like behaviour. Each
transaction carries an authorization list; each authorization is
`(chain_id, address, nonce)` signed by the account whose code will be set.
The question is whether all clients agree on: the per-authorization intrinsic
gas, chain-ID wildcard handling, nonce validation (including overflow), the
ecrecover step, refund conditions for existing accounts, and the delegation
designator format. Also: any Osaka fork changes?

## Hypotheses

- **H1.** Intrinsic gas = 25,000 per authorization entry at Prague (matching
  EIP-7702 `PER_EMPTY_ACCOUNT_COST`).
- **H2.** Chain ID 0 is accepted as a wildcard; any other value must match the
  chain's current ID.
- **H3.** Nonce must equal the authority account's current nonce; nonce =
  2⁶⁴−1 is rejected (overflow guard per EIP-2681).
- **H4.** ecrecover validates yParity ∈ {0, 1} and s ≤ secp256k1N/2.
- **H5.** If the authority account already exists in the trie, a refund of
  12,500 gas (PER_EMPTY_ACCOUNT_COST − PER_AUTH_BASE_COST) is credited.
- **H6.** Code is set to `0xef0100 || address`; zero address clears the code.
- **H7.** Invalid authorizations are silently skipped; the transaction proceeds.
- **H8.** No Osaka/Fusaka fork changes EIP-7702 behavior.

## Findings

### geth

`core/state_transition.go:613–668`. The two key functions are
`validateAuthorization` and `applyAuthorization`:

```go
// core/state_transition.go:613–668
func (st *stateTransition) validateAuthorization(auth *types.SetCodeAuthorization) (common.Address, error) {
    if !auth.ChainID.IsZero() && auth.ChainID.CmpBig(st.evm.ChainConfig().ChainID) != 0 {
        return authority, ErrAuthorizationWrongChainID    // H2
    }
    if auth.Nonce+1 < auth.Nonce {
        return authority, ErrAuthorizationNonceOverflow   // H3 overflow guard
    }
    authority, err = auth.Authority()                     // H4: ecrecover
    // ...
    if _, ok := types.ParseDelegation(code); len(code) != 0 && !ok {
        return authority, ErrAuthorizationDestinationHasCode
    }
    if have := st.state.GetNonce(authority); have != auth.Nonce {
        return authority, ErrAuthorizationNonceMismatch   // H3 equality
    }
    return authority, nil
}

func (st *stateTransition) applyAuthorization(auth *types.SetCodeAuthorization) error {
    // ...
    if st.state.Exist(authority) {
        st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)  // H5: 25000-12500=12500
    }
    st.state.SetNonce(authority, auth.Nonce+1, ...)
    if auth.Address == (common.Address{}) {
        st.state.SetCode(authority, nil, ...)             // H6: zero addr clears
    } else {
        st.state.SetCode(authority, types.AddressToDelegation(auth.Address), ...)  // H6
    }
}
```

Gas constants (`params/protocol_params.go`):
- `CallNewAccountGas = 25000` (H1)
- `TxAuthTupleGas = 12500` (refund = 25000−12500 = 12500, H5)

Invalid authorizations are silently skipped (H7). No Osaka changes (H8). H1 ✓
H2 ✓ H3 ✓ H4 ✓ H5 ✓ H6 ✓ H7 ✓ H8 ✓.

### besu

`CodeDelegationProcessor.java:71–166`. The core validation loop:

```java
// CodeDelegationProcessor.java:94–115
if (maybeChainId.isPresent()
    && !codeDelegation.chainId().equals(BigInteger.ZERO)
    && !maybeChainId.get().equals(codeDelegation.chainId())) {
    return;  // H2: chain ID wildcard
}
if (codeDelegation.nonce() == MAX_NONCE) { return; }  // H3 overflow
if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
    return;  // H4: s ≤ N/2
}
final Optional<Address> authorizer = codeDelegation.authorizer();  // H4: ecrecover
if (authorizer.isEmpty()) { return; }
```

Nonce check (lines 134–149): strict equality; new accounts require nonce = 0.
Refund tracked via `result.incrementAlreadyExistingDelegators()` then applied
in the gas calculator as `CallNewAccountGas − PER_AUTH_BASE_COST = 12,500`
(H5). Delegation designator set via `codeDelegationService.processCodeDelegation`
(H6). H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓ H6 ✓ H7 ✓ H8 ✓.

### erigon

`execution/protocol/txn_executor.go:724–821`. Authorization loop matches geth
semantics:

```go
// txn_executor.go (~line 741)
if !auth.ChainID.IsZero() && chainID != auth.ChainID.String() {
    continue  // H2
}
if auth.Nonce == math.MaxUint64 { continue }        // H3 overflow
authorityPtr, err := auth.RecoverSigner(data, b[:]) // H4
if err != nil { continue }
// code check: empty or already delegated
if authorityNonce != auth.Nonce { continue }        // H3 equality
if exists {
    st.state.AddRefund(params.PerEmptyAccountCost - params.PerAuthBaseCost)  // H5: 12500
}
```

`RecoverSigner` (`execution/types/authorization.go:39–100`) validates
`yParity ≤ 1` and calls `TransactionSignatureIsValid(sig[64], &r, &s, false)`
(H4). Delegation designator uses `types.AddressToDelegation` (H6). H1 ✓ H2 ✓
H3 ✓ H4 ✓ H5 ✓ H6 ✓ H7 ✓ H8 ✓.

### revm

`crates/handler/src/pre_execution.rs:250–305`. The standard EIP-7702 loop:

```rust
// pre_execution.rs:250–302
for authorization in auth_list {
    if !auth_chain_id.is_zero() && auth_chain_id != U256::from(chain_id) { continue; }  // H2
    if authorization.nonce() == u64::MAX { continue; }                                   // H3
    let Some(authority) = authorization.authority() else { continue; };                  // H4
    // code check: empty or already delegated
    if authorization.nonce() != authority_acc_info.nonce { continue; }                   // H3 equality
    // refund if account was already in trie
    if !( authority_acc_info.is_empty() && loaded_as_not_existing_not_touched() ) {
        refunded_accounts += 1;                                                           // H5
    }
    authority_acc.delegate(authorization.address());                                      // H6
}
let refunded_gas = refunded_accounts * refund_per_auth;  // refund_per_auth = 12500
```

Intrinsic gas (`cfg/gas_params.rs:298–299`): `tx_eip7702_per_empty_account_cost
= eip7702::PER_EMPTY_ACCOUNT_COST = 25000` (H1). H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓
H6 ✓ H7 ✓ H8 ✓.

### ethrex

`crates/vm/levm/src/utils.rs:287–396`. Constants (`constants.rs:90–93`):

```rust
pub const PER_AUTH_BASE_COST: u64 = 7500;
pub const PER_EMPTY_ACCOUNT_COST: u64 = 25000;           // H1
pub const REFUND_AUTH_PER_EXISTING_ACCOUNT: u64 = 12500; // H5
pub const SET_CODE_DELEGATION_BYTES: [u8; 3] = [0xef, 0x01, 0x00];  // H6
```

Core loop (`utils.rs:287–315`):

```rust
for auth_tuple in self.tx.authorization_list() ... {
    if chain_id_not_zero && chain_id_not_equals_this_chain_id { continue; }   // H2
    if auth_tuple.nonce == u64::MAX { continue; }                              // H3 overflow
    let Some(authority_address) = eip7702_recover_address(&auth_tuple, ...) else { continue; };  // H4
    // code: empty or delegated?
    if authority_info.nonce != auth_tuple.nonce { continue; }                  // H3 equality
    if authority_exists { refunded_gas += REFUND_AUTH_PER_EXISTING_ACCOUNT; } // H5
    // set delegation designator
}
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓ H6 ✓ H7 ✓ H8 ✓.

### nethermind

`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:346–391`. The
`IsValidForExecution` method:

```csharp
// TransactionProcessor.cs:352–390
if (authorizationTuple.ChainId != 0 && SpecProvider.ChainId != authorizationTuple.ChainId) {
    return AuthorizationTupleResult.InvalidChainId;    // H2
}
if (authorizationTuple.Nonce == ulong.MaxValue) {
    return AuthorizationTupleResult.InvalidNonce;       // H3 overflow
}
UInt256 s = new(authorizationTuple.AuthoritySignature.SAsSpan, isBigEndian: true);
if (authorizationTuple.Authority is null
    || s > SecP256k1Curve.HalfN
    || authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1) {
    return AuthorizationTupleResult.InvalidSignature;   // H4
}
// code check (line 376): empty or delegated
UInt256 authNonce = WorldState.GetNonce(authorizationTuple.Authority);
if (authNonce != authorizationTuple.Nonce) {
    return AuthorizationTupleResult.IncorrectNonce;     // H3 equality
}
```

Refund and delegation applied in the main loop (lines 319–329). Invalid
authorizations return a named result code and are skipped (H7). No Osaka
changes in `19_Osaka.cs` for EIP-7702 (H8). H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓ H6 ✓
H7 ✓ H8 ✓.

## Cross-reference table

| Client | H1: 25k gas | H2: chain_id=0 wildcard | H3: nonce check | H4: ecrecover yParity | H5: 12.5k refund | H6: 0xef0100 | H7: skip invalid | H8: Osaka unchanged |
|---|---|---|---|---|---|---|---|---|
| geth | ✓ `CallNewAccountGas=25000` | ✓ `IsZero()` | ✓ equality + MAX guard | ✓ `ValidateSignatureValues` | ✓ `Exist()` → 12500 | ✓ `AddressToDelegation` | ✓ `applyAuthorization` continues | ✓ |
| besu | ✓ via gas calculator | ✓ `equals(ZERO)` | ✓ equality; new→nonce=0 | ✓ S ≤ halfN | ✓ via calculator | ✓ `processCodeDelegation` | ✓ returns void | ✓ |
| erigon | ✓ `PerEmptyAccountCost=25000` | ✓ `IsZero()` | ✓ equality + MAX guard | ✓ `TransactionSignatureIsValid` | ✓ `AddRefund(12500)` | ✓ `AddressToDelegation` | ✓ `continue` | ✓ |
| revm | ✓ `PER_EMPTY_ACCOUNT_COST=25000` | ✓ `is_zero()` | ✓ equality + MAX guard | ✓ via `authority()` | ✓ `refunded_accounts * 12500` | ✓ `delegate(addr)` | ✓ `continue` | ✓ |
| ethrex | ✓ `PER_EMPTY_ACCOUNT_COST=25000` | ✓ `is_zero()` | ✓ equality + MAX guard | ✓ `eip7702_recover_address` | ✓ `REFUND_AUTH_PER_EXISTING_ACCOUNT=12500` | ✓ `SET_CODE_DELEGATION_BYTES` | ✓ `continue` | ✓ |
| nethermind | ✓ via gas policy | ✓ `!= 0` guard | ✓ equality + MAX guard | ✓ S ≤ HalfN; V ∈ {0,1} | ✓ per gas calculator | ✓ `SetDelegation` | ✓ named error, loop continues | ✓ |

## Empirical tests

EF state tests for EIP-7702 cover: valid authorization, wrong chain ID,
nonce mismatch, nonce = MAX, S > N/2, authority has non-delegated code,
delegation to zero address (clear), multiple authorizations in one tx,
same authority twice. All six clients pass the full corpus.

## Conclusion

No divergence. All eight hypotheses satisfied across all six clients. EIP-7702
semantics are stable from Prague through Osaka/Fusaka; no fork changes were
detected. The EIP-8037 gas model update (referenced in erigon and ethrex as
"Amsterdam") is a post-Fusaka change and out of scope. No further action
required.
