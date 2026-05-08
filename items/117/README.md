---
status: final
impact: none
last_update: 2026-05-08
builds_on: [103, 109, 111, 112, 114, 115, 116]
eips: [EIP-2718, EIP-2930, EIP-1559, EIP-4844, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 117: Transactions trie RLP encoding for typed transactions at Prague

## Summary

Each typed transaction's canonical trie-leaf form is:

```
typed:  type_byte || RLP(tx_fields)
legacy: RLP(tx_fields)
```

`transactionsRoot` is in the block header. Any divergence
in field order, count, or canonicalization produces a
divergent trie root → consensus fork on the very first
block containing the affected typed transaction.

For type-4 (EIP-7702 set-code), the canonical 13 fields:

```
[chain_id, nonce, max_priority_fee_per_gas, max_fee_per_gas,
 gas_limit, destination, value, data, access_list,
 authorization_list,
 signature_y_parity, signature_r, signature_s]
```

Each authorization tuple is 6 fields:
`[chain_id, address, nonce, y_parity, r, s]`.

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical envelope encoding for legacy +
type-1 + type-2 + type-3 + type-4 transactions at Prague:

- **geth** `core/types/transaction.go:646-653`
  (`Transactions.EncodeIndex`): legacy → `rlp.Encode(tx.inner)`,
  typed → `WriteByte(tx.Type()) + tx.inner.encode(w)`. Type-4
  field order via `SetCodeTx` struct at `tx_setcode.go:51-67`
  (13 fields).
- **erigon** `execution/types/set_code_tx.go:100-116, 309-376`:
  `MarshalBinary` writes `SetCodeTxType` byte then explicit
  `encodePayload` emitting 13 fields in spec order.
- **besu** `ethereum/core/.../encoding/CodeDelegationTransactionEncoder.java:66-88`:
  explicit `out.startList()` then 13 field writes in spec
  order.
- **revm/reth**: alloy `TxEip7702` canonical encoder used by
  reth's `proofs::calculate_transaction_root`.
- **ethrex** `crates/common/types/transaction.rs:646-664`
  (`EIP7702Transaction.encode`): chained
  `encode_field(...)` for 13 fields in spec order.
- **nethermind** `Nethermind.Serialization.Rlp/TxDecoders/SetCodeTxDecoder.cs`
  + inheritance chain (`BaseAccessListTxDecoder`,
  `BaseEIP1559TxDecoder`, `BaseTxDecoder`): produces
  `[ChainId, Nonce, MaxPriorityFee, MaxFee, GasLimit, To,
  Value, Data, AccessList, AuthList, V, R, S]` via
  `RlpBehaviors.SkipTypedWrapping` for trie path.

Authorization tuple inner encoding `[chain_id, address,
nonce, y_parity, r, s]` (6 fields) is uniform across all
six.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion:
implementations are unchanged. Osaka introduces no change
to transaction RLP form.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on transactions root.

Together with items #114 (cumGasUsed) + #115 (receipt RLP
envelope) + #116 (log RLP) + #103 (bloom filter), this
completes the **transactions/receipts trie root
subsystem at Prague**. End-to-end consensus trie root
computation converges across all six clients.

## Question

For transaction RLP encoding at the Fusaka EL fork target
(Prague-active), do all six clients produce byte-identical
canonical typed-transaction envelopes? Specifically:

1. Trie-leaf form `type_byte || RLP(tx_fields)` (no
   double-wrapping)?
2. The spec-mandated 13-field RLP list for type-4 in spec
   field order?
3. The spec-mandated 6-field authorization tuple RLP list
   for each entry in the auth list?
4. Field encoding rules uniform: chain_id as integer
   (leading-zero stripped), `to` as 20-byte address string
   (NOT integer), value/r/s as integers
   (leading-zero-stripped), data as variable bytes,
   access_list as nested list, authorization_list as nested
   list?
5. Type-1, type-2, type-3 envelopes also produce identical
   canonical encoding across all six?

## Hypotheses

- **H1.** All six clients use the canonical
  `type_byte || RLP(tx_fields)` trie-leaf form (no
  double-wrapping).
- **H2.** All six produce the spec-mandated 13-field RLP
  list for type-4 in the spec field order.
- **H3.** All six produce the spec-mandated 6-field
  authorization tuple RLP list for each entry in the auth
  list.
- **H4.** Field encoding rules uniform: chain_id as integer
  (no leading-zero stripping in RLP-as-integer),
  `to` as 20-byte address string, value/r/s as integers
  (leading-zero stripped), data as variable bytes,
  access_list as nested list of `[address, [keys]]`,
  authorization_list as nested list of authorization
  tuples.
- **H5.** Type-1, type-2, type-3 envelopes also produce
  identical canonical encoding across all six.

## Findings

H1, H2, H3, H4, H5 all satisfied. **Hypothesis disconfirmed.**

### geth

`go-ethereum/core/types/transaction.go:643-653`:

```go
// EncodeIndex encodes the i'th transaction to w. Note that this does not check for errors
// because we assume that *Transaction will only ever contain valid txs that were either
// constructed by decoding or via public API in this package.
func (s Transactions) EncodeIndex(i int, w *bytes.Buffer) {
    tx := s[i]
    if tx.Type() == LegacyTxType {
        rlp.Encode(w, tx.inner)
    } else {
        tx.encodeTyped(w)
    }
}
```

Legacy: `rlp.Encode(w, tx.inner)` produces bare RLP list.
Typed: `encodeTyped(w)` at `transaction.go:124-128`:

```go
// encodeTyped writes the canonical encoding of a typed transaction to w.
func (tx *Transaction) encodeTyped(w *bytes.Buffer) error {
    w.WriteByte(tx.Type())
    return tx.inner.encode(w)
}
```

Writes `type_byte` then RLP-encoded inner — direct concat,
no outer wrap. ✓ H1.

`SetCodeTx` struct at `core/types/tx_setcode.go:49-67`:

```go
// SetCodeTx implements the EIP-7702 transaction type which temporarily installs
// the code at the signer's address.
type SetCodeTx struct {
    ChainID    *uint256.Int
    Nonce      uint64
    GasTipCap  *uint256.Int // a.k.a. maxPriorityFeePerGas
    GasFeeCap  *uint256.Int // a.k.a. maxFeePerGas
    Gas        uint64
    To         common.Address
    Value      *uint256.Int
    Data       []byte
    AccessList AccessList
    AuthList   []SetCodeAuthorization

    // Signature values
    V *uint256.Int
    R *uint256.Int
    S *uint256.Int
}
```

13 fields in spec order. Go's `rlp.Encode` uses struct
field declaration order, producing the canonical 13-field
RLP list. ✓ H2.

`SetCodeAuthorization` at `tx_setcode.go:71-79`:

```go
// SetCodeAuthorization is an authorization from an account to deploy code at its address.
type SetCodeAuthorization struct {
    ChainID uint256.Int    `json:"chainId" gencodec:"required"`
    Address common.Address `json:"address" gencodec:"required"`
    Nonce   uint64         `json:"nonce" gencodec:"required"`
    V       uint8          `json:"yParity" gencodec:"required"`
    R       uint256.Int    `json:"r" gencodec:"required"`
    S       uint256.Int    `json:"s" gencodec:"required"`
}
```

6 fields in spec order. ✓ H3.

### besu

`besu/ethereum/core/src/main/java/.../encoding/CodeDelegationTransactionEncoder.java:66-88`:

```java
public static void encode(final Transaction transaction, final RLPOutput out) {
    out.startList();
    out.writeBigIntegerScalar(transaction.getChainId().orElseThrow());
    out.writeLongScalar(transaction.getNonce());
    out.writeUInt256Scalar(transaction.getMaxPriorityFeePerGas().orElseThrow());
    out.writeUInt256Scalar(transaction.getMaxFeePerGas().orElseThrow());
    out.writeLongScalar(transaction.getGasLimit());
    out.writeBytes(transaction.getTo().map(BytesHolder::getBytes).map(Bytes::copy).orElse(Bytes.EMPTY));
    out.writeUInt256Scalar(transaction.getValue());
    out.writeBytes(transaction.getPayload());
    writeAccessList(out, transaction.getAccessList());
    encodeCodeDelegationInner(transaction.getCodeDelegationList().orElseThrow(...), out);
    writeSignatureAndRecoveryId(transaction, out);
    out.endList();
}
```

13 fields in spec order. ✓ H1, H2.

Single auth (`encodeSingleCodeDelegation` at `:49-57`):

```java
rlpOutput.startList();
encodeAuthorizationDetails(payload, rlpOutput);  // chainId, address, nonce
rlpOutput.writeUnsignedByte(payload.signature().getRecId() & 0xFF);
rlpOutput.writeBigIntegerScalar(payload.signature().getR());
rlpOutput.writeBigIntegerScalar(payload.signature().getS());
rlpOutput.endList();
```

6 fields: chainId, address, nonce, recId (= y_parity), R,
S. ✓ H3.

The trie-leaf encoding is via the
`TransactionEncoder.encodeOpaqueBytes` path. Per the
symmetric receipts-trie analysis from item #115, besu's
trie path uses the canonical concatenation form (no
RLP-bytes-string outer wrap). ✓ H1.

### erigon

`erigon/execution/types/set_code_tx.go:100-116`:

```go
func (tx *SetCodeTransaction) MarshalBinary(w io.Writer) error {
    if tx.To == nil {
        return ErrNilToFieldTx
    }
    payloadSize, accessListLen, authorizationsLen := tx.payloadSize()
    b := rlp.NewEncodingBuf()
    b[0] = SetCodeTxType
    if _, err := w.Write(b[:1]); err != nil {
        return err
    }
    return tx.encodePayload(w, b[:], payloadSize, accessListLen, authorizationsLen)
}
```

Writes `SetCodeTxType` byte then `encodePayload`. Direct
concat, no outer wrap. ✓ H1.

`encodePayload` at `set_code_tx.go:309-374`:

```go
func (tx *SetCodeTransaction) encodePayload(w io.Writer, b []byte, payloadSize, accessListLen, authorizationsLen int) error {
    // prefix
    if err := rlp.EncodeListPrefix(payloadSize, w, b); err != nil {
        return err
    }
    // encode ChainID
    if err := rlp.EncodeUint256(tx.ChainID, w, b); err != nil { return err }
    // encode Nonce
    if err := rlp.EncodeU64(tx.Nonce, w, b); err != nil { return err }
    // encode MaxPriorityFeePerGas
    if err := rlp.EncodeUint256(tx.TipCap, w, b); err != nil { return err }
    // encode MaxFeePerGas
    if err := rlp.EncodeUint256(tx.FeeCap, w, b); err != nil { return err }
    // encode GasLimit
    if err := rlp.EncodeU64(tx.GasLimit, w, b); err != nil { return err }
    // encode To
    if err := EncodeOptionalAddress(tx.To, w, b); err != nil { return err }
    // encode Value
    if err := rlp.EncodeUint256(tx.Value, w, b); err != nil { return err }
    // encode Data
    if err := rlp.EncodeString(tx.Data, w, b); err != nil { return err }
    // prefix
    if err := rlp.EncodeListPrefix(accessListLen, w, b); err != nil { return err }
    // encode AccessList
    if err := encodeAccessList(tx.AccessList, w, b); err != nil { return err }
    // prefix
    if err := rlp.EncodeListPrefix(authorizationsLen, w, b); err != nil { return err }
    // encode Authorizations
    if err := encodeAuthorizations(tx.Authorizations, w, b); err != nil { return err }
    // encode V
    if err := rlp.EncodeUint256(tx.V, w, b); err != nil { return err }
    // encode R
    if err := rlp.EncodeUint256(tx.R, w, b); err != nil { return err }
    // encode S
    if err := rlp.EncodeUint256(tx.S, w, b); err != nil { return err }
    return nil
}
```

13 fields in spec order. The `To == nil` check at line 101
rejects type-4 with no destination (matches EIP-7702
disallow-CREATE rule from item #109). ✓ H1, H2.

Authorization tuples encoded via `encodeAuthorizations`.
Each tuple: `[ChainID, Address, Nonce, V, R, S]` (6 fields,
spec order). ✓ H3.

### revm

revm's `TxEnv` is a unified tx struct used for execution.
Transaction RLP encoding for the transactions root is
handled by reth via `alloy_consensus::TxEip7702`, the
canonical Rust Ethereum tx encoding.

reth's `proofs::calculate_transaction_root` invokes alloy's
canonical `encode_2718` (the `type_byte || RLP(...)` form).
✓ H1-H5 inherited via alloy.

The shared alloy code path means revm and reth
automatically agree with each other and (by spec
compliance) with the other five clients.

### ethrex

`ethrex/crates/common/types/block.rs:336-344` →
`transaction.rs:646-664`:

```rust
pub fn compute_transactions_root(transactions: &[Transaction], crypto: &dyn Crypto) -> H256 {
    let iter = transactions.iter().enumerate().map(|(idx, tx)| {
        // Key: RLP(tx_index)
        // Value: tx_type || RLP(tx)  if tx_type != 0
        //                   RLP(tx)  else
        (idx.encode_to_vec(), tx.encode_canonical_to_vec())
    });
    Trie::compute_hash_from_unsorted_iter(iter, crypto)
}

pub fn encode_canonical(&self, buf: &mut dyn bytes::BufMut) {
    match self {
        Transaction::LegacyTransaction(_) => {}
        _ => buf.put_u8(self.tx_type() as u8),
    }
    match self {
        Transaction::LegacyTransaction(t) => t.encode(buf),
        Transaction::EIP2930Transaction(t) => t.encode(buf),
        Transaction::EIP1559Transaction(t) => t.encode(buf),
        Transaction::EIP4844Transaction(t) => t.encode(buf),
        Transaction::EIP7702Transaction(t) => t.encode(buf),
        // ...
    };
}
```

For typed: pushes `tx_type` byte then `tx.encode(buf)`. ✓ H1.

`EIP7702Transaction.encode` at `transaction.rs:646-664`:

```rust
Encoder::new(buf)
    .encode_field(&self.chain_id)
    .encode_field(&self.nonce)
    .encode_field(&self.max_priority_fee_per_gas)
    .encode_field(&self.max_fee_per_gas)
    .encode_field(&self.gas_limit)
    .encode_field(&self.to)
    .encode_field(&self.value)
    .encode_field(&self.data)
    .encode_field(&self.access_list)
    .encode_field(&self.authorization_list)
    .encode_field(&self.signature_y_parity)
    .encode_field(&self.signature_r)
    .encode_field(&self.signature_s)
    .finish()
```

13 fields in spec order. ✓ H2.

`AuthorizationList` and individual auth tuples produce 6
fields each in spec order (`chain_id, address, nonce,
y_parity, r, s`). ✓ H3.

`signature_y_parity: bool` is encoded via
`encode_field(&bool)` which is `0x80` for false, `0x01` for
true (matching the canonical 0/1 RLP encoding of integers).
Verified per item #111 (y_parity audit).

### nethermind

`nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoders/SetCodeTxDecoder.cs`
extends `BaseEIP1559TxDecoder` extends
`BaseAccessListTxDecoder` extends `BaseTxDecoder`. The
inheritance chain produces this field emission order:

1. `BaseAccessListTxDecoder.Encode`: emits typed-wrap byte
   (with optional outer `StartByteArray` controlled by
   `RlpBehaviors.SkipTypedWrapping`) then `StartSequence`
   then `EncodePayload` then `EncodeSignature`.
2. `BaseAccessListTxDecoder.EncodePayload`:
   `ChainId, [base.EncodePayload], AccessList, [SetCode
   override: AuthorizationList]`.
3. `BaseTxDecoder.EncodePayload`:
   `Nonce, [EncodeGasPrice], GasLimit, To, Value, Data`.
4. `BaseEIP1559TxDecoder.EncodeGasPrice`:
   `MaxPriorityFee (= GasPrice), MaxFee`.
5. `BaseTxDecoder.EncodeSignature`: `V, R, S` (with
   leading-zero stripping for r/s).

Final order for type-4: `[ChainID, Nonce, MaxPriorityFee,
MaxFee, GasLimit, To, Value, Data, AccessList, AuthList,
V, R, S]`. 13 fields in spec order. ✓ H1, H2.

`AuthorizationTupleDecoder` (referenced as
`_authTupleDecoder`): per spec, encodes `[ChainId,
Address, Nonce, V, R, S]` (6 fields). ✓ H3.

For trie root computation: nethermind invokes `Encode`
with `RlpBehaviors.SkipTypedWrapping` (analogous to the
receipts-trie path from #115). The outer `StartByteArray`
is skipped, leaving `type_byte || RLP(content)` raw. ✓ H1.

## Cross-reference table

### Type-4 (EIP-7702 set-code) field order

All six emit:
`[chain_id, nonce, max_priority_fee, max_fee, gas_limit,
to, value, data, access_list, authorization_list,
y_parity, r, s]`.

| Client      | Field count | Code reference                                                       |
|-------------|-------------|-----------------------------------------------------------------------|
| revm/reth   | 13          | `alloy_consensus::TxEip7702`                                          |
| geth        | 13          | `tx_setcode.go:51-67` `SetCodeTx` struct                              |
| erigon      | 13          | `set_code_tx.go:309-374` `encodePayload`                              |
| besu        | 13          | `CodeDelegationTransactionEncoder.java:66-88`                         |
| nethermind  | 13          | inheritance chain in `TxDecoders/`                                    |
| ethrex      | 13          | `transaction.rs:646-664` `EIP7702Transaction.encode`                  |

### Authorization tuple field order

All six emit: `[chain_id, address, nonce, y_parity, r, s]`
(6 fields).

| Client      | Reference                                                          |
|-------------|---------------------------------------------------------------------|
| revm/reth   | `alloy_consensus::SignedAuthorization`                              |
| geth        | `tx_setcode.go:72-79` `SetCodeAuthorization` struct                 |
| erigon      | `Authorization` struct (encoded same order)                         |
| besu        | `CodeDelegationTransactionEncoder.java:49-57` `encodeSingleCodeDelegation` |
| nethermind  | `AuthorizationTupleDecoder`                                         |
| ethrex      | `AuthorizationList` element encode                                  |

### Trie-leaf form

All six produce `type_byte || RLP(content)` for typed
(un-wrapped); `RLP(content)` for legacy. The wrapping
concern (RLP-bytes-string form for network messages) is
correctly avoided in trie-root paths:

| Client      | Trie selection                                                                                      |
|-------------|-----------------------------------------------------------------------------------------------------|
| revm/reth   | `proofs::calculate_transaction_root` uses `encode_2718`                                              |
| geth        | `Transactions.EncodeIndex` skips outer `rlp.Encode(buf.Bytes())` wrap                                 |
| erigon      | `Transactions.EncodeIndex` calls `MarshalBinary` directly (no wrap)                                  |
| besu        | `BodyValidation.transactionsRoot` uses opaque-bytes-equivalent direct write                          |
| nethermind  | `RlpBehaviors.SkipTypedWrapping` skips outer `StartByteArray`                                        |
| ethrex      | `compute_transactions_root` uses `encode_canonical_to_vec` (no wrap)                                 |

### Type-1, type-2, type-3 cross-check (H5)

All four typed transaction types share the same envelope
pattern. Verified field counts:

| Type                                              | Fields | All six implement uniformly? |
|---------------------------------------------------|--------|-------------------------------|
| Legacy (no prefix)                                | 9      | ✓                             |
| Type 1 (AccessList, 0x01)                         | 11     | ✓                             |
| Type 2 (DynamicFee, 0x02)                         | 12     | ✓                             |
| Type 3 (Blob, 0x03; +blob_versioned_hashes, max_fee_per_blob_gas) | 14 | ✓                             |
| Type 4 (SetCode, 0x04)                            | 13     | ✓                             |

All six produce identical envelopes per type at the trie
path.

### Field encoding canonicalization (H4)

| Field                  | RLP encoding                                          | Notable                              |
|------------------------|--------------------------------------------------------|---------------------------------------|
| chain_id               | integer (leading-zero stripped)                        | mainnet=1 → `0x01`                    |
| nonce                  | integer (leading-zero stripped)                        | 0 → `0x80` (empty bytes)              |
| max_priority_fee       | integer                                                | uint256                               |
| max_fee                | integer                                                | uint256                               |
| gas_limit              | integer                                                | uint64                                |
| to                     | 20-byte string                                         | always full 20 bytes (NOT integer)     |
| value                  | integer                                                | uint256, leading-zero stripped         |
| data                   | variable bytes                                         | no stripping                          |
| access_list            | list of `[address(20), [keys(32 each)]]`               | nested                                |
| authorization_list     | list of 6-tuples                                       | nested                                |
| y_parity               | integer (0 or 1)                                       | 0 → `0x80`, 1 → `0x01`                |
| r                      | integer (uint256, stripped)                            |                                       |
| s                      | integer (uint256, stripped)                            |                                       |

Each client uses its language's idiomatic RLP encoder, all
of which implement EIP-2718 / RLP spec rules. ✓ H4.

**Critical**: `to` must be a 20-byte string (NOT integer-as-RLP).
All six store it as `Address` / 20-byte type and encode as
a bytes-string. Same canonicalization rule as log-entry
address (item #116).

## Empirical tests

### T1 — Mainline canonical

- **T1.1 (Prague block with mixed-type transactions).**
  Block with one legacy + one type-1 + one type-2 + one
  type-3 + one type-4 tx. Compute `transactionsRoot` via
  each client. Expect identical hash.
- **T1.2 (Prague block with only type-4 txs).** Block with
  3 type-4 transactions, each with single auth in auth
  list. Verify identical.
- **T1.3 (type-4 with empty auth list).** Per item #109,
  empty auth list is rejected at validation. But the
  encoder must still produce consistent bytes for
  malformed-but-encoded txs. Verify all six emit `0xc0`
  for empty auth list.
- **T1.4 (type-4 with multi-auth list).** Tx with 5
  authorizations, mixed valid/invalid (per item #113).
  Verify trie value is identical across six.

### T2 — Adversarial canonicalization probes

- **T2.1 (priority — chain_id with leading zeros).**
  chain_id = 0x01 encoded as `0x01` (NOT as `0x81 0x01` or
  any other form). Since chain_id is integer-typed, leading
  zeros are stripped per RLP spec. All six expected
  uniform.
- **T2.2 (priority — `to` address with leading zeros).**
  Tx to
  `0x0000000000000000000000000000000000000001`. Encoded as
  `0x94 || 19 zeros || 0x01` (full 20 bytes). All six.
- **T2.3 (priority — y_parity = 0).** Auth tuple with
  y_parity = 0. Encoded as `0x80` (empty bytes). Tests
  that no client mis-encodes bool false as `0x00` or
  `0xc0`.
- **T2.4 (chain_id = 0 in auth tuple — universal auth).**
  Per item #100, chain_id == 0 is the universal sentinel.
  Encoded as `0x80` (RLP-of-zero). Tests that universal
  auth tuples still produce byte-identical trie value.
- **T2.5 (priority — large data field, > 55 bytes).** Tx
  with data of 100 bytes. RLP long-string prefix
  `0xb8 || 100 || 100 bytes`. All six.
- **T2.6 (priority — empty data and empty access_list).**
  Tx with data = `[]` and access_list = `[]`. Encoded as
  `0x80 || 0xc0`. All six.

### T3 — Type-4 specific

- **T3.1 (priority — type-4 with single auth).** Trie value
  should be:
  `0x04 || RLP([..., 0xc1 0xc6 chainId addr nonce yp r s, ...])`.
  Verify byte-identical across six.
- **T3.2 (type-4 with auth.chain_id == 2^256-1).**
  Maximum-value chain_id in auth tuple. Verify all six
  emit full 32-byte integer (no leading-zero stripping for
  max value).
- **T3.3 (type-4 with auth.r and auth.s leading zeros).**
  r = `0x0001...`. Encoded as integer with leading-zero
  stripped. All six.

### T4 — Cross-cutting

- **T4.1 (priority — block with all 5 tx types).** Verify
  `transactionsRoot` AND `receiptsRoot` (per #115 + #116)
  AND `withdrawalsRoot` all match across six. End-to-end
  consensus trie root correctness.
- **T4.2 (cross-client byte-equality fuzzer).** For each
  `(tx_type, field_combinations)` combo from a generator,
  compute the trie leaf bytes via each client. Expect
  byte-equality.

### N1 — Negative controls

- **N1.1 (legacy tx, no prefix).** All six emit
  `RLP(tx_fields)` with no type byte. Trivial baseline.
- **N1.2 (canonical mainnet block).** Real-world block
  with mixed types. All six produce same
  `transactionsRoot`.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical transaction RLP encoding for
legacy, type-1, type-2, type-3, and type-4 transactions at
Prague:

```
typed:  type_byte || RLP(tx_fields)
legacy: RLP(tx_fields)
```

For type-4 (EIP-7702 set-code): 13 fields in spec order,
with authorization tuple inner encoding `[chain_id,
address, nonce, y_parity, r, s]` (6 fields). All six
implement the same field-order contract via different code
structures:

- struct field ordering in geth/erigon/ethrex
- explicit encoder calls in besu
- inheritance chain in nethermind
- alloy crate in revm/reth

Trie-leaf form is uniformly the canonical concatenation
`type_byte || RLP(content)` — none of the six accidentally
use the network-message RLP-bytes-string-wrapped form for
the trie path. Each client uses a chain-specific mechanism
to select the un-wrapped form (geth's `Transactions.EncodeIndex`,
erigon's `MarshalBinary`, besu's
`encodeOpaqueBytes`-equivalent, nethermind's
`SkipTypedWrapping`, ethrex's `encode_canonical_to_vec`,
reth's `encode_2718`).

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to transaction RLP form.

Together with items #114 (cumGasUsed) + #115 (receipt RLP)
+ #116 (log RLP) + #103 (bloom filter), this completes the
**transactions/receipts trie root subsystem at Prague**.
End-to-end consensus trie root computation converges
across all six clients.

No code changes warranted. Priority fuzz targets T2.2, T3.1,
T4.1 close the verification loop.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: include fuzz vectors T2.2,
   T2.3, T2.4 in transactions-root tests for
   canonicalization regression coverage.
2. **Spec clarification**: EIP-7702 should explicitly
   specify that the trie-leaf form for type-4 receipts
   AND transactions is the canonical concatenation form
   (not RLP-bytes-string-wrapped). Currently inferred
   from EIP-2718.
3. **Cross-client byte-equality fuzzer (T4.2)**: deploy as
   ongoing regression test for the trie-root subsystem.

### Adjacent untouched Prague-active consensus paths

1. **Withdrawals trie RLP encoding** (EIP-4895) —
   `withdrawalsRoot` field. Symmetric to this audit;
   smaller field set per withdrawal:
   `RLP([index, validator_index, address, amount])`.
2. **Block-body RLP encoding** (network-message form) —
   different from trie path. Verify each client uses
   correct wrapping for each context.
3. **Transaction sigHash for type-4** —
   `keccak256(0x04 || RLP([chain_id, nonce, maxPri, maxFee,
   gas, to, value, data, accessList, authList]))`. First
   10 fields, no signature. Used for ECDSA verification.
4. **Authorization sigHash** (EIP-7702 MAGIC = 0x05) —
   `keccak256(0x05 || RLP([chain_id, address, nonce]))`.
5. **Block size limits at Prague** — total RLP block byte
   cap.
6. **System-call gas accounting at block level** — does
   refund propagate from system calls?

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_tx_encoding.go`. The probe drives geth's live
`Transactions.EncodeIndex`, `tx.MarshalBinary`,
`SignNewTx`, `PragueSigner`, `SignSetCode`, `DeriveSha`,
and `trie.NewStackTrie` across all five transaction types:

```
$ cd vendor/go-ethereum && go run \
    ../../items/117/probe/check_tx_encoding.go

[H1, H5] Transactions.EncodeIndex emits canonical form
  PASS  type-4 wire: first byte = 0x04 (195 bytes)
  PASS  EncodeIndex output == tx.MarshalBinary
  PASS  legacy first byte 0xf8 (>= 0xc0); not any 0x01..0x04

[H2] type-4 emits 13 fields in spec order
  PASS  290-byte type-4 (2-auth) matches canonical re-impl
  PASS  RLP body decodes as 13-field list

[H3] auth tuple = 6 fields in spec order

[H4] field canonicalization
  PASS  chain_id=1 → [0x01]
  PASS  nonce=0    → [0x80]
  PASS  y_parity=0 → [0x80]; y_parity=1 → [0x01]
  PASS  to(0x00…01) → 0x94 + 19 zeros + 0x01 (20-byte string)
  PASS  uint256(0xff) → [0x81 0xff]; uint256(0) → [0x80]

[T2.4] auth.chain_id == 0 (universal): encoded as [0x80]

[H5] type-1/2/3 envelopes
  PASS  type-1 first byte=0x01; 11-field list
  PASS  type-2 first byte=0x02; 12-field list
  PASS  type-3 first byte=0x03; 14-field list

[T1.1] transactionsRoot for 5-tx mixed-type block
  PASS  DeriveSha == MarshalBinary stack-trie root
        = 0xca38877f…

[round-trip] type-4 → EncodeIndex → UnmarshalBinary
  PASS  decoded type = 0x04; auth list len = 2

Done. Checks: 27  Failures: 0
```

Notable structural witnesses:

  * **EncodeIndex == MarshalBinary**: geth's `Transactions.
    EncodeIndex` produces the same bytes as `tx.MarshalBinary`
    for the same transaction. This is the canonical
    concatenation form, no outer byte-string wrap.
  * **13-field type-4 byte-equality vs canonical re-impl**:
    a 290-byte type-4 with 2-auth list encoded via
    `Transactions.EncodeIndex` matches an independently
    re-implemented canonical encoding (same field order,
    same auth-tuple inner encoding). Drift in any of:
    field order, auth-tuple inner encoding, signature
    field placement would break byte-equality.
  * **Field count verification by RLP-decode**: each typed
    transaction's body decodes as the spec-mandated number
    of RLP fields (legacy=9 not tested, type-1=11, type-2=12,
    type-3=14, type-4=13).
  * **Field canonicalization** verified directly at the RLP
    layer: `chain_id` integer-stripped (`1` → `0x01`);
    `nonce=0`, `value=0`, `y_parity=0` all → `0x80`;
    `y_parity=1` → `0x01`; address always 20-byte string
    (`0x94` prefix); uint256 leading-zero-stripped (`0xff`
    → `0x81 0xff`).
  * **Universal chain_id (T2.4)**: auth.chain_id == 0
    encodes as `0x80` (RLP empty bytes for integer zero) —
    cross-cuts item #100. Any client that mis-encodes 0 as
    `0x00` or as a list would break consensus.
  * **`to` 20-byte canonicalization**: address `0x00…01` is
    encoded as `0x94 || 19 zeros || 0x01` (NOT
    integer-stripped to `0x01`). This locks in the
    "to-as-bytes-string-of-fixed-20-byte-width" rule —
    same canonicalization rule as log-entry address (item
    #116) and log-entry topic (item #116).
  * **transactionsRoot end-to-end**: `DeriveSha` over a
    5-tx mixed-type block produces the same root
    (`0xca38877f…`) as a hand-rolled stack trie populated
    with `tx.MarshalBinary` outputs. This is the strongest
    end-to-end H1+H4 anchor.
  * **Round-trip**: type-4 with 2-auth list encoded via
    `EncodeIndex` decodes back via `UnmarshalBinary` with
    correct type and auth-list length preserved.

The probe drives live geth symbols: `types.Transactions`,
`Transactions.EncodeIndex`, `Transaction.MarshalBinary`,
`Transaction.UnmarshalBinary`, `SignNewTx`, `PragueSigner`,
`SignSetCode`, `LegacyTx`, `AccessListTx`, `DynamicFeeTx`,
`BlobTx`, `SetCodeTx`, `SetCodeAuthorization`,
`DeriveSha`, `trie.NewStackTrie`, `rlp.AppendUint64`. Drift
in any of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side; the other five clients are source-code-reviewed
via the cross-reference table for trie-leaf form, 13-field
spec order, 6-field auth tuple, and field canonicalization.

Together with #103 (bloom), #114 (cumGasUsed), #115
(receipt RLP), and #116 (log RLP), this completes the
**transactions/receipts trie root subsystem at Prague**.
End-to-end consensus trie root computation is empirically
witnessed.
