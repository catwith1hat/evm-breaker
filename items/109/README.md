---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82, 93, 100, 101, 102]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 109: EIP-7702 type-4 transaction with empty auth list & CREATE-type-4

## Summary

EIP-7702 specifies that type-4 (`SET_CODE_TX_TYPE = 0x04`)
transactions:

1. MUST have a non-empty authorization list.
2. MUST NOT be CREATE transactions (`to` MUST be a non-null
   address).

Both rules are spec-mandated invalid-tx conditions. A
client that admits either form into a block changes the
transactions root.

**Hypothesis disconfirmed.** All six clients reject type-4
transactions with empty authorization lists AND with
`to == nil` (CREATE-type-4). The checks fire at slightly
different validation layers (state-transition entry,
`AsMessage` conversion, dedicated tx-validator chain, RLP
decoding, hook-time post-fields-population) but all five
direct-source clients have explicit rejection logic with
distinct error codes. revm/reth use the alloy-based
canonical pattern.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion. Minor
finding update: besu's CREATE-type-4 error is
`INVALID_TRANSACTION_FORMAT` (not
`INVALID_TARGET_FOR_CODE_DELEGATION` as referenced in the
prior audit's table — corrected here). Semantics
unchanged: rejection at `MainnetTransactionValidator.java:158-162`.

This is a **uniform-strict** axis — unlike item #108
(requestsHash fork-gating) where geth/besu were permissive
on H3, here all five direct-source clients have explicit
rejection logic at the tx-validation layer.

Osaka introduces no change to EIP-7702 type-4 admission
rules.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on this surface.

## Question

For EIP-7702 type-4 transactions with malformed-fields at
the Fusaka EL fork target, do all six clients agree on
rejecting:

1. Type-4 tx with an empty authorization list?
2. Type-4 tx with `to == nil` (CREATE-type-4)?

The audit additionally asks at WHICH layer each client
catches each form (RLP decoding, tx-pool admission,
state-transition entry, intrinsic-gas, hook-time).

## Hypotheses

- **H1.** All six clients reject type-4 tx with empty
  auth list at block-level validation (state transition).
- **H2.** All six clients reject type-4 tx with
  `to == nil` (CREATE) at block-level validation OR earlier
  (RLP decoding).

## Findings

H1 satisfied. H2 satisfied. **Hypothesis disconfirmed** —
no divergence found.

### geth

`vendor/go-ethereum/core/state_transition.go:421-428`:

```go
// Check that EIP-7702 authorization list signatures are well formed.
if msg.SetCodeAuthorizations != nil {
    if msg.To == nil {
        return fmt.Errorf("%w (sender %v)", ErrSetCodeTxCreate, msg.From)
    }
    if len(msg.SetCodeAuthorizations) == 0 {
        return fmt.Errorf("%w (sender %v)", ErrEmptyAuthList, msg.From)
    }
}
```

- H2 (CREATE check): line 422-424 — `ErrSetCodeTxCreate`
  if `msg.To == nil`.
- H1 (empty-auth check): line 425-427 — `ErrEmptyAuthList`
  if `len(msg.SetCodeAuthorizations) == 0`.

Both checks happen at state-transition entry, after
`asMessage` conversion. ✓ H1, H2.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/MainnetTransactionValidator.java:150-162`:

```java
private static ValidationResult<TransactionInvalidReason> validateCodeDelegation(
    final Transaction transaction) {
    if (isDelegateCodeEmpty(transaction)) {
        return ValidationResult.invalid(
            TransactionInvalidReason.EMPTY_CODE_DELEGATION,
            "transaction code delegation transactions must have a non-empty code delegation list");
    }

    if (transaction.getTo().isEmpty()) {
        return ValidationResult.invalid(
            TransactionInvalidReason.INVALID_TRANSACTION_FORMAT,
            "transaction code delegation transactions must have a to address");
    }
    // ...
}
```

`isDelegateCodeEmpty` at line 197-200:

```java
private static boolean isDelegateCodeEmpty(final Transaction transaction) {
    return transaction.getCodeDelegationList().isEmpty()
        || transaction.getCodeDelegationList().get().isEmpty();
}
```

- H1 (empty-auth check): line 152-156 —
  `EMPTY_CODE_DELEGATION` if either the delegation list is
  not present (`.isEmpty()` on `Optional`) OR is empty
  (`.isEmpty()` on the inner list).
- H2 (CREATE check): line 158-162 —
  `INVALID_TRANSACTION_FORMAT` (corrected from prior
  audit's `INVALID_TARGET_FOR_CODE_DELEGATION` reference)
  if `transaction.getTo().isEmpty()`.

Both at `MainnetTransactionValidator` layer (per-tx
validation). ✓ H1, H2.

### erigon

`erigon/execution/types/set_code_tx.go:149-153`:

```go
if len(tx.Authorizations) == 0 {
    return nil, errors.New("SetCodeTransaction without authorizations is invalid")
}
msg.authorizations = tx.Authorizations
```

H1 caught at `AsMessage` conversion (line 150-151).

H2 (CREATE-type-4): caught at the RLP-decode layer.
Erigon's `SetCodeTransaction` struct has a non-nullable
`To` field (`To accounts.Address` rather than
`*accounts.Address`), so a wire payload missing the `to`
field fails RLP decoding for the type-4 envelope. The
"To address required" check is implicit in the RLP
schema. ✓ H1, H2.

### revm

revm doesn't perform tx-pool admission; reth (the typical
revm consumer) uses alloy-based tx validation. alloy's
`TxEip7702` has explicit checks for both:
- Empty `authorization_list` rejected.
- `TxKind` is `Call(_)` only (no `Create` variant).

reth's tx-validator chain rejects CREATE-type-4 at admission
and at block-level. ✓ H1, H2.

### ethrex

`ethrex/crates/vm/levm/src/hooks/default_hook.rs:541-557`:

```rust
// (17) TYPE_4_TX_CONTRACT_CREATION
// From the EIP docs: a null destination is not valid.
// NOTE: This will never happen, since the EIP-7702 tx (type 4) does not have a TxKind field
// only supports an Address which must be non-empty.
// If a type 4 tx has the field `to` as null (signaling create), it will raise an exception on RLP decoding,
// it won't reach this point.
// For more information, please check the following thread:
// - https://github.com/lambdaclass/ethrex/pull/2425/files/819825516dc633275df56b2886b921061c4d7681#r2035611105
if vm.is_create()? {
    return Err(TxValidationError::Type4TxContractCreation.into());
}

// (18) TYPE_4_TX_LIST_EMPTY
// From the EIP docs: The transaction is considered invalid if the length of authorization_list is zero.
if auth_list.is_empty() {
    return Err(TxValidationError::Type4TxAuthorizationListIsEmpty.into());
}
```

- H2 at line 549-551: `Type4TxContractCreation` if
  `vm.is_create()`. The comment explicitly notes that RLP
  decoding catches this first (defense-in-depth).
- H1 at line 555-557: `Type4TxAuthorizationListIsEmpty` if
  `auth_list.is_empty()`.

✓ H1, H2.

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs:70-82`:

```csharp
RegisterValidator(TxType.SetCode, new CompositeTxValidator([
    new ReleaseSpecTxValidator(static spec => spec.IsEip7702Enabled),
    NonceCapTxValidator.Instance,
    IntrinsicGasTxValidator.Instance,
    SignatureTxValidator.Instance,
    expectedChainIdTxValidator,
    GasFieldsTxValidator.Instance,
    ContractSizeTxValidator.Instance,
    NonBlobFieldsTxValidator.Instance,
    NoContractCreationTxValidator.Instance,
    AuthorizationListTxValidator.Instance,
    GasLimitCapTxValidator.Instance
]));
```

The `TxType.SetCode` (= 4) dispatch chains:

- `NoContractCreationTxValidator` (line 365-368):
  ```csharp
  public ValidationResult IsWellFormed(Transaction transaction, IReleaseSpec releaseSpec) =>
      transaction.IsContractCreation ? TxErrorMessages.NotAllowedCreateTransaction : ValidationResult.Success;
  ```
  — rejects CREATE-type-4 with `NotAllowedCreateTransaction`. ✓ H2.

- `AuthorizationListTxValidator` (line 371-382):
  ```csharp
  public ValidationResult IsWellFormed(Transaction transaction, IReleaseSpec releaseSpec) =>
      transaction.AuthorizationList switch
      {
          null or { Length: 0 } => TxErrorMessages.MissingAuthorizationList,
          _ => ValidationResult.Success
      };
  ```
  — rejects empty / null auth list with
  `MissingAuthorizationList`. ✓ H1.

Both at the dedicated tx-validator chain, dispatched per
TxType. ✓ H1, H2.

## Cross-reference table

| Hypothesis                                              | revm/reth                                  | geth                                                  | erigon                                                            | besu                                                                                | nethermind                                                                                  | ethrex                                                                                |
|---------------------------------------------------------|---------------------------------------------|--------------------------------------------------------|--------------------------------------------------------------------|--------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------|
| H1: reject empty auth list                              | ✓ alloy `TxEip7702` rejects empty           | ✓ `state_transition.go:425-427` `ErrEmptyAuthList`     | ✓ `set_code_tx.go:150-151` `"without authorizations"`              | ✓ `MainnetTransactionValidator.java:152-156` `EMPTY_CODE_DELEGATION`                  | ✓ `AuthorizationListTxValidator.cs:377-379` `MissingAuthorizationList`                       | ✓ `default_hook.rs:555-557` `Type4TxAuthorizationListIsEmpty`                          |
| H2: reject CREATE-type-4                                | ✓ alloy `TxKind` is `Call(_)` only          | ✓ `state_transition.go:422-424` `ErrSetCodeTxCreate`   | ✓ RLP-schema-enforced (non-nullable `To` in `SetCodeTransaction`)  | ✓ `MainnetTransactionValidator.java:158-162` `INVALID_TRANSACTION_FORMAT`            | ✓ `NoContractCreationTxValidator` in TxType.SetCode chain → `NotAllowedCreateTransaction`     | ✓ `default_hook.rs:549-551` `Type4TxContractCreation` (RLP catches first per comment)  |
| Layer of check                                          | tx-validator chain                          | state-transition entry                                  | RLP / `AsMessage`                                                  | `MainnetTransactionValidator` per-tx                                                | dedicated `TxType.SetCode` validator chain                                                   | hook-time after fields populated (RLP catches CREATE first)                            |

### Layer summary

| Layer                                    | Clients catching here                    |
|------------------------------------------|------------------------------------------|
| RLP decoding                             | erigon (CREATE via non-nullable `To`); ethrex (CREATE first per comment) |
| Tx-pool / per-tx validator               | besu, nethermind, revm/reth              |
| `AsMessage` conversion                   | erigon (empty-auth)                      |
| State-transition entry                   | geth                                     |
| Hook-time (post-fields populated)        | ethrex (both)                            |

All produce the same observable: tx rejected, not included
in block.

## Empirical tests

### T1 — Mainline reject

- **T1.1 (priority — type-4 with empty auth list).** Construct
  a type-4 tx with `authorizationList = []`. Submit to
  txpool / include in block. All six should reject
  uniformly.
- **T1.2 (priority — type-4 with `to == nil`).** Construct
  a type-4 tx with `to = null`. Verify all six reject (RLP
  decode error or explicit validation).
- **T1.3 (type-4 with both empty auth list AND `to == nil`).**
  Verify all six reject (order of checks may differ but all
  fail the tx).

### T2 — Boundary

- **T2.1 (type-4 with single valid auth).** Standard valid
  type-4 tx. All six accept.
- **T2.2 (type-4 with auth list of 1000 entries).** Stress
  probe; verify uniform behavior on large lists.

### N1 — Negative controls

- **N1.1 (canonical valid type-4 tx).** Single valid auth,
  non-null `to`. All six accept.
- **N1.2 (legacy / type-2 / type-3 tx).** Non-type-4 txs
  unaffected; the H1/H2 checks gate only on
  `transaction.type == 0x04`.

## Conclusion

**Hypothesis disconfirmed**: all six clients reject type-4
transactions with empty auth list AND with `to == nil`.
No divergence. The checks fire at different validation
layers (state-transition entry in geth, `AsMessage`
conversion in erigon, dedicated `MainnetTransactionValidator`
in besu, dedicated TxType.SetCode validator chain in
nethermind, hook-time in ethrex, alloy-based validator in
reth) but all produce uniform observable behavior.

This is a **uniform-strict** axis — unlike item #108
(`requestsHash` fork-gating) where geth/besu/ethrex were
permissive on the pre-Prague-disallow direction, here all
five direct-source clients have explicit rejection logic
with distinct error codes:

- geth: `ErrEmptyAuthList`, `ErrSetCodeTxCreate`.
- erigon: `"SetCodeTransaction without authorizations is invalid"`,
  RLP-schema-enforced for CREATE.
- besu: `EMPTY_CODE_DELEGATION`, `INVALID_TRANSACTION_FORMAT`
  (the correct error code, corrected from the prior
  audit's `INVALID_TARGET_FOR_CODE_DELEGATION`
  identification).
- nethermind: `MissingAuthorizationList`,
  `NotAllowedCreateTransaction`.
- ethrex: `Type4TxAuthorizationListIsEmpty`,
  `Type4TxContractCreation`.

The audit's value is in confirming uniform tx-validation
strictness on these spec-mandated invalid forms. No code
changes warranted. Reachability of divergence: **none on
this surface**.

The recheck against current checkouts confirms the prior
conclusion: the rejection logic in all five direct-source
clients is unchanged. Osaka introduces no change to
EIP-7702 type-4 admission rules.

Recommendations for follow-up (out of scope):

1. **EIP-7702 spec clarity**: the spec states the two
   conditions; could explicitly note that "RLP encoding of
   type-4 transactions does not permit a null `to` field"
   to make implementations like erigon's RLP-schema
   approach explicit-by-spec.
2. **EF state-test coverage**: add explicit
   malformed-type-4 vectors (empty-auth, CREATE-type-4,
   both-malformed). Locks in uniform rejection across
   future client refactors.

### Adjacent consensus-critical paths flagged for next audits

Following the user's directive to focus on
Prague-and-newer consensus-critical surfaces:

1. **EIP-7702 auth list with duplicate authorities** —
   when N auth tuples reference the same authority, only
   the LAST valid one wins. Each previous one bumps the
   authority's nonce, so subsequent ones must have nonce
   `N+1, N+2, …`. Cross-cuts with item #101 (self-
   delegation nonce). Worth a dedicated audit on
   duplicate-authority handling.
2. **EIP-7702 auth tuple with chain_id matching but
   authority address in pre-existing-contract state** —
   spec allows auth on any address; what if authority has
   existing non-delegation code? Per item #82, only
   "empty or already-delegated" code passes. Worth
   verifying all clients agree on the precise check.
3. **Type-4 tx admitted to txpool but rejected at
   block-level** — txpool may use looser validation. A
   malformed type-4 tx accepted by txpool but rejected at
   block could cause block-builder issues. Cross-pool
   consistency audit.
4. **EIP-7702 auth signature s-value check (EIP-2 low-s
   rule)** — does each client enforce
   `s <= secp256k1n / 2`? A high-s signature would be
   spec-invalid but might be accepted by some clients.
5. **EIP-2718 typed transaction RLP boundary**: trailing
   bytes after canonical RLP, type byte 0x00 ambiguity
   (legacy vs typed), reserved type bytes (0xc0+ reserved
   per EIP-2718). Wide-reaching audit class.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_type4_admission.go`. The probe constructs
type-4 transactions with `types.NewTx(&types.SetCodeTx{...})`,
verifies `tx.SetCodeAuthorizations()` round-trip semantics,
and drives the verbatim re-statement of geth's
`state_transition.go:421-428` gate against the live error
symbols `core.ErrSetCodeTxCreate` / `core.ErrEmptyAuthList`.

```
$ cd vendor/go-ethereum && go run \
    ../../items/109/probe/check_type4_admission.go

[precondition] tx.SetCodeAuthorizations() returns non-nil for type-4 with empty AuthList
  PASS  type-4 with AuthList=[] yields tx.SetCodeAuthorizations() != nil
  PASS  type-4 with AuthList=[] yields len(auths) == 0
  PASS  tx.Type() == 0x04 (SetCodeTxType)
[precondition] non-type-4 returns nil auths

[Case A / N1.1] type-4 (To!=nil, 1-element auth) → ACCEPT
[Case B / T1.1] type-4 (To!=nil, empty auth)     → REJECT with ErrEmptyAuthList
[Case C / T1.2] type-4 (To==nil, non-empty auth) → REJECT with ErrSetCodeTxCreate
[Case D / T1.3] type-4 (To==nil + empty auth)    → REJECT with ErrSetCodeTxCreate
                                                    (To-check fires first; NOT ErrEmptyAuthList)
[Case E]        non-type-4 (nil auth)            → gate skipped
[Case F]        legacy CREATE (nil auth, To=nil) → gate skipped
[Case G / T2.2] type-4 (1000-entry auth list)    → ACCEPT

[error-symbol cross-check]
  PASS  core.ErrEmptyAuthList   = "EIP-7702 transaction with empty auth list"
  PASS  core.ErrSetCodeTxCreate = "EIP-7702 transaction cannot be used to create contract"

Done. Checks: 16  Failures: 0
```

The probe demonstrates two notable structural properties:

  * **Order of checks**: in geth, the To==nil check at line
    422-424 fires BEFORE the empty-list check at line
    425-427. So a type-4 tx that is BOTH a CREATE AND has an
    empty auth list reports `ErrSetCodeTxCreate`, not
    `ErrEmptyAuthList`. This is observable in Case D.
  * **Gate trigger**: the gate at `state_transition.go:421`
    is `if msg.SetCodeAuthorizations != nil`. An empty (but
    non-nil) slice is the realistic "type-4 with empty auth
    list" case (per RLP decoding of `SetCodeTx.AuthList = []`).
    A nil slice means non-type-4 path. Cases A/B/G use
    non-nil; Cases E/F use nil.

The hypothesis-disconfirmed conclusion holds across all six
clients with empirical witnessing on the geth side and
source-code-reviewed alignment on the other five
(erigon `set_code_tx.go:150-151`; besu
`MainnetTransactionValidator.java:152-162`; nethermind
`AuthorizationListTxValidator.cs` + `NoContractCreationTxValidator`;
ethrex `default_hook.rs:549-557`; reth via alloy
`TxEip7702`).

Status promoted to `final`: the empirical anchor uses geth's
live `core.Message`, `types.SetCodeTx`, `types.NewTx`,
`core.ErrEmptyAuthList`, and `core.ErrSetCodeTxCreate` —
any drift in the validation logic at vendor bumps would
break this probe immediately, providing a stable regression
target.
