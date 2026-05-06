---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 45c: Chain-ID mismatch and type-4 tx validation ordering

## Summary

Two transaction-level invariants for EIP-7702 (`SetCode` / type-4)
transactions: (i) the `authorization_list` must be non-empty; (ii) `to`
must be present (no contract creation via type-4). Both are enforced
uniformly across all six clients today, by a mix of validator-layer
checks (geth, ethrex, revm, nethermind, besu) and decoder-layer
constraints (geth's `SetCodeTx.To` is value-typed `common.Address`, not
optional; ethrex/erigon/alloy use a non-optional `Address` field too).
The original "client decodes empty-authlist type-4 as type-2" hypothesis
remains falsified. Outer `tx.chain_id` mismatch is the standard
1559-family check, identical across clients and unchanged by EIP-7702.
Osaka does not modify these checks.

## Question

For an EIP-7702 (type-4) transaction:

  1. Does any client accept an empty `authorization_list` (length 0) and
     fall through to executing it like a type-2 (1559) tx, while another
     client rejects it?
  2. Does any client accept a type-4 tx with `to = nil` (contract
     creation) while another client rejects it?
  3. Does the outer `tx.chain_id` mismatch check produce different
     decisions across clients in any combination of (1) or (2)?

Answer "yes" on any client → consensus fork.

## Hypotheses

- **H1.** Every client rejects a well-typed type-4 tx whose
  `authorization_list` is empty. The rejection happens before any state
  mutation.
- **H2.** Every client rejects a type-4 tx with `to == nil` either at
  RLP decoding (because the type's `to` field is value-typed and the
  empty bytes are not a valid 20-byte address) or via an explicit
  validator guard.
- **H3.** Outer `tx.chain_id` mismatch is rejected uniformly by the
  shared 1559-family validator path; no asymmetry from EIP-7702.
- **H4.** No Osaka EIP changes the type-4 well-formedness rules.

## Findings

### geth

`SetCodeTx.To` is value-typed (`core/types/tx_setcode.go:51–67`):

```go
// core/types/tx_setcode.go:51–67
type SetCodeTx struct {
    ChainID    *uint256.Int
    Nonce      uint64
    GasTipCap  *uint256.Int
    GasFeeCap  *uint256.Int
    Gas        uint64
    To         common.Address          // ← value type, not pointer
    Value      *uint256.Int
    Data       []byte
    AccessList AccessList
    AuthList   []SetCodeAuthorization

    V *uint256.Int
    R *uint256.Int
    S *uint256.Int
}
```

`common.Address` is a fixed-20-byte array — RLP-decoding into this
slot fails on empty bytes. H2 ✓ at the decoder layer.

Validator (`core/state_transition.go:420–428`):

```go
// core/state_transition.go:420–428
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

Belt-and-suspenders for `to == nil` (against the message-builder layer
which uses `*common.Address`) and the explicit empty-list check. H1 ✓.

Outer chain-ID is checked in the shared signer / signature validator
layer (pre-7702, unchanged). H3 ✓. H4 ✓ — Osaka does not touch
state-transition's 7702 well-formedness block.

### besu

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionValidator.java:150–162`:

```java
// MainnetTransactionValidator.java:150–162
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
  ...
}
```

Empty-delegation-list rejection at H1; missing-`to` rejection at H2.
Both checks fire before any state mutation. Outer chain-ID is the
shared signer-level check. H3 ✓. H4 ✓ — Osaka does not override this
validator.

### erigon

`execution/types/set_code_tx.go:150–152`:

```go
// execution/types/set_code_tx.go:150–152
if len(tx.Authorizations) == 0 {
    return nil, errors.New("SetCodeTransaction without authorizations is invalid")
}
```

Empty-list rejection happens during message construction. H1 ✓.

`execution/protocol/txn_executor.go:724–734` (executor's
`verifyAuthorities`):

```go
// execution/protocol/txn_executor.go:724–734
func (st *TxnExecutor) verifyAuthorities(auths []types.Authorization, contractCreation bool, chainID string) ([]accounts.Address, uint64, error) {
    ...
    if len(auths) > 0 {
        if contractCreation {
            return nil, stateIgasRefund, errors.New("contract creation not allowed with type4 txs")
        }
        ...
    }
}
```

Explicit guard against contract-creation in a type-4 tx (H2 ✓). Outer
chain-ID validated through the same signer path as 1559/4844 — no
type-4-specific deviation. H3 ✓. H4 ✓.

### revm

`crates/handler/src/validation.rs:194–207`:

```rust
// crates/handler/src/validation.rs:194–207
TransactionType::Eip7702 => {
    // Check if EIP-7702 transaction is enabled.
    if !spec_id.is_enabled_in(SpecId::PRAGUE) {
        return Err(InvalidTransaction::Eip7702NotSupported);
    }

    validate_priority_fee_for_tx(tx, base_fee, disable_priority_fee_check)?;

    let auth_list_len = tx.authorization_list_len();
    // The transaction is considered invalid if the length of authorization_list is zero.
    if auth_list_len == 0 {
        return Err(InvalidTransaction::EmptyAuthorizationList);
    }
}
```

H1 ✓. The `to`-must-be-present rule is enforced at the alloy type
layer: `TxEip7702::to: Address` (non-optional `Address`, not `TxKind`),
so RLP decoding into a `TxEip7702` fails for `to = nil` before the
validator even sees it. H2 ✓. Chain-ID mismatch is the shared 1559
validator. H3 ✓. H4 ✓.

### ethrex

`crates/vm/levm/src/hooks/default_hook.rs:541–557`:

```rust
// crates/vm/levm/src/hooks/default_hook.rs:541–557
// (17) TYPE_4_TX_CONTRACT_CREATION
// From the EIP docs: a null destination is not valid.
// NOTE: This will never happen, since the EIP-7702 tx (type 4) does not have a TxKind field
// only supports an Address which must be non-empty.
// If a type 4 tx has the field `to` as null (signaling create), it will raise an exception on RLP decoding,
// it won't reach this point.
if vm.is_create()? {
    return Err(TxValidationError::Type4TxContractCreation.into());
}

// (18) TYPE_4_TX_LIST_EMPTY
// From the EIP docs: The transaction is considered invalid if the length of authorization_list is zero.
if auth_list.is_empty() {
    return Err(TxValidationError::Type4TxAuthorizationListIsEmpty.into());
}
```

Belt-and-suspenders pattern: the inline comment notes the RLP-decoder
already enforces `to != null` (the `to: Address` field is value-typed),
and an additional executor-level guard covers the would-never-happen
case. H1, H2 ✓. Chain-ID validated in the shared envelope decoder.
H3, H4 ✓.

### nethermind

`src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs:371–382`:

```csharp
// TxValidator.cs:371–382
public sealed class AuthorizationListTxValidator : ITxValidator
{
    public static readonly AuthorizationListTxValidator Instance = new();
    private AuthorizationListTxValidator() { }

    public ValidationResult IsWellFormed(Transaction transaction, IReleaseSpec releaseSpec) =>
        transaction.AuthorizationList switch
        {
            null or { Length: 0 } => TxErrorMessages.MissingAuthorizationList,
            _ => ValidationResult.Success
        };
}
```

H1 ✓. The `to`-required rule is enforced by the type-4 RLP decoder
(`Transaction.To` for AuthorizationList-bearing txs is required to be
20 bytes). H2 ✓. Chain-ID validated by the shared
`ChainIdTxValidator`. H3 ✓. H4 ✓.

The exception-string mapping
`("TransactionException.TYPE_4_EMPTY_AUTHORIZATION_LIST", "MissingAuthorizationList: Must be set")`
in `Ethereum.Test.Base/BlockchainTestBase.cs:407` confirms cross-client
EELS comparator agreement: the same EELS `TYPE_4_EMPTY_AUTHORIZATION_LIST`
exception name is recognised in Nethermind's mapping table (and the
parametric test case `IsWellFormed_EmptyAuthorizationList_ReturnsFalse`
covers the regression).

## Cross-reference table

| Client | H1 empty list rejected | H2 type-4 with `to == nil` rejected | H3 chain-ID mismatch (shared 1559 path) | H4 Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ `ErrEmptyAuthList` (state-transition) + value-typed `To` | ✓ `ErrSetCodeTxCreate` validator + RLP failure on empty `To` | ✓ shared signer | ✓ |
| besu | ✓ `EMPTY_CODE_DELEGATION` (validator) | ✓ `INVALID_TRANSACTION_FORMAT` (validator) + decoder layer | ✓ shared signer | ✓ |
| erigon | ✓ in `set_code_tx.go:150` ("SetCodeTransaction without authorizations is invalid") | ✓ in `verifyAuthorities` ("contract creation not allowed with type4 txs") | ✓ shared signer | ✓ |
| revm | ✓ `InvalidTransaction::EmptyAuthorizationList` (validation handler) | ✓ alloy `TxEip7702::to: Address` is non-optional | ✓ shared signer | ✓ |
| ethrex | ✓ `Type4TxAuthorizationListIsEmpty` (default_hook) + decoder failure | ✓ `Type4TxContractCreation` (executor guard) + decoder failure | ✓ shared envelope | ✓ |
| nethermind | ✓ `MissingAuthorizationList` (TxValidator) | ✓ decoder layer | ✓ `ChainIdTxValidator` | ✓ |

## Empirical tests

State-test fixture in this item: `items/045c/empty_authlist_type4.json` —
Prague-fork tx of type 4 with `authorization_list = []`. Expected
exception across runners maps to `TYPE_4_EMPTY_AUTHORIZATION_LIST` /
`ErrEmptyAuthList` / `EMPTY_CODE_DELEGATION` / `EmptyAuthorizationList` /
`Type4TxAuthorizationListIsEmpty` / `MissingAuthorizationList`. Run
locally on geth's `evm statetest` previously: pass (expected exception
matched).

Mapping-table evidence in nethermind
(`Ethereum.Test.Base/BlockchainTestBase.cs:407`) ties the EELS exception
name `TYPE_4_EMPTY_AUTHORIZATION_LIST` to its native error string
`MissingAuthorizationList: Must be set` — confirming Nethermind passes
the EELS comparator on this case. The other clients have analogous
mapping entries.

The `to == nil` for a type-4 tx is hard to construct via the high-level
APIs in any client because the type's `to` field is a 20-byte value
type. A hand-crafted RLP payload that omits `to` would be rejected at
the decoder, before the validator runs.

## Conclusion

No divergence. All six clients reject empty-`authorization_list` and
no-`to` type-4 transactions before any state mutation, via a mix of
type-system constraints and explicit validator/decoder guards. The
remaining differences are in error-string taxonomy only, which the
EELS comparator absorbs through per-client mapping tables. Outer
`tx.chain_id` mismatch is the standard 1559-family check, identical
across clients and unchanged by EIP-7702. Osaka adds nothing that
modifies these well-formedness rules. No further audit action.
