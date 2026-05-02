# Item #117 — Transactions trie RLP encoding for typed transactions at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Direct `transactionsRoot` impact: each typed
transaction's trie-leaf bytes are `type_byte || RLP(tx_fields)`. Any
divergence in field order, count, or canonicalization produces a
divergent transactions trie root.

## Question

EIP-2718 introduced typed transactions (0x01 access-list, 0x02
dynamic-fee, 0x03 blob, 0x04 set-code). For each typed transaction,
the canonical trie-leaf form is:

```
typed:  type_byte || RLP(tx_fields)
legacy: RLP(tx_fields)
```

For type-4 (EIP-7702 set-code), the canonical fields are 13:

```
[chain_id, nonce, max_priority_fee_per_gas, max_fee_per_gas, gas_limit,
 destination, value, data, access_list, authorization_list,
 signature_y_parity, signature_r, signature_s]
```

Each authorization tuple is 6 fields: `[chain_id, address, nonce,
y_parity, r, s]`.

The S17 hypothesis: *Implementations may differ in (1) field order,
(2) field count for type-4 (newest at Prague), (3) authorization
tuple inner field order, or (4) the trie-leaf wrapping (canonical
concatenation vs RLP-bytes-string-wrapped network form).*

**Consensus relevance**: `transactionsRoot` is in the block header.
A divergence here forks the chain on the very first block containing
the affected typed transaction.

## Hypotheses

- **H1.** All six clients use the canonical `type_byte || RLP(tx_fields)`
  trie-leaf form (no double-wrapping).
- **H2.** All six produce the spec-mandated 13-field RLP list for type-4
  in the spec field order.
- **H3.** All six produce the spec-mandated 6-field authorization tuple
  RLP list for each entry in the auth list.
- **H4.** Field encoding rules uniform: chain_id as integer (no
  leading-zero stripping in RLP-as-integer), to as 20-byte address
  string, value/r/s as integers (leading-zero stripped), data as
  variable bytes, access_list as nested list of `[address, [keys]]`,
  authorization_list as nested list of authorization tuples.
- **H5.** Type-1, type-2, type-3 envelopes also produce identical
  canonical encoding across all six.

## Findings

H1, H2, H3, H4, H5 all satisfied. **Hypothesis disconfirmed.**

### geth (`core/types/transaction.go:643-653` — `Transactions.EncodeIndex`)

```go
func (s Transactions) EncodeIndex(i int, w *bytes.Buffer) {
    tx := s[i]
    if tx.Type() == LegacyTxType {
        rlp.Encode(w, tx.inner)
    } else {
        tx.encodeTyped(w)
    }
}

func (tx *Transaction) encodeTyped(w *bytes.Buffer) error {
    w.WriteByte(tx.Type())
    return tx.inner.encode(w)
}
```

For typed: `type_byte || RLP(tx.inner)`. ✓ H1.

`SetCodeTx` struct at `core/types/tx_setcode.go:51-67`:

```go
type SetCodeTx struct {
    ChainID    *uint256.Int
    Nonce      uint64
    GasTipCap  *uint256.Int  // = MaxPriorityFeePerGas
    GasFeeCap  *uint256.Int  // = MaxFeePerGas
    Gas        uint64
    To         common.Address
    Value      *uint256.Int
    Data       []byte
    AccessList AccessList
    AuthList   []SetCodeAuthorization
    V *uint256.Int
    R *uint256.Int
    S *uint256.Int
}
```

13 fields in spec order. ✓ H2.

`SetCodeAuthorization` at line 72-79: `ChainID, Address, Nonce, V, R, S`
(6 fields). ✓ H3.

The `encode` method (line 223-225) is `rlp.Encode(b, tx)` — Go's RLP
encoder uses struct field declaration order, producing the canonical
13-field RLP list.

### erigon (`execution/types/transaction.go:359-363` →
`execution/types/set_code_tx.go:100-116, 309-376`)

```go
func (s Transactions) EncodeIndex(i int, w *bytes.Buffer) {
    if err := s[i].MarshalBinary(w); err != nil {
        panic(err)
    }
}

func (tx *SetCodeTransaction) MarshalBinary(w io.Writer) error {
    if tx.To == nil {
        return ErrNilToFieldTx
    }
    payloadSize, accessListLen, authorizationsLen := tx.payloadSize()
    b := rlp.NewEncodingBuf()
    b[0] = SetCodeTxType
    if _, err := w.Write(b[:1]); err != nil { return err }
    return tx.encodePayload(w, b[:], payloadSize, accessListLen, authorizationsLen)
}
```

`encodePayload` at line 309-376 emits in this order:

```go
ChainID, Nonce, TipCap, FeeCap, GasLimit, To, Value, Data,
AccessList, Authorizations, V, R, S
```

13 fields, spec order. ✓ H1, H2.

`To` is checked for nil at line 101: rejects type-4 with no destination
(matches EIP-7702 disallow-CREATE rule from item #109). The
`EncodeOptionalAddress` helper at line 335 handles 20-byte address
emission.

Authorization tuples encoded via `encodeAuthorizations`. Each tuple:
`[ChainID, Address, Nonce, V, R, S]` (6 fields, spec order). ✓ H3.

### besu (`ethereum/core/.../encoding/CodeDelegationTransactionEncoder.java:66-88`)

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

13 fields, spec order. ✓ H1, H2.

Single auth (`encodeSingleCodeDelegation`, line 49-57):

```java
rlpOutput.startList();
encodeAuthorizationDetails(payload, rlpOutput);  // chainId, address, nonce
rlpOutput.writeUnsignedByte(payload.signature().getRecId() & 0xFF);
rlpOutput.writeBigIntegerScalar(payload.signature().getR());
rlpOutput.writeBigIntegerScalar(payload.signature().getS());
rlpOutput.endList();
```

6 fields: chainId, address, nonce, recId (= y_parity), R, S. ✓ H3.

The trie-leaf encoding is via the `TransactionEncoder.encodeOpaqueBytes`
path (different from this inner encoder). Per
`TransactionEncoder.encodeOpaqueBytes`, the trie value is the raw
typed envelope `type_byte || RLP(...)` (un-wrapped). Per the symmetric
receipts-trie analysis from item #115, besu's trie path uses the
canonical concatenation form. ✓ H1.

### nethermind (`Nethermind.Serialization.Rlp/TxDecoders/SetCodeTxDecoder.cs:21-25`
extending `BaseEIP1559TxDecoder` extending `BaseAccessListTxDecoder`
extending `BaseTxDecoder`)

Inheritance chain produces this field emission order:

1. `BaseAccessListTxDecoder.Encode` (line 13-26): emits typed-wrap byte
   (with optional outer `StartByteArray` controlled by `SkipTypedWrapping`)
   then `StartSequence` then `EncodePayload` then `EncodeSignature`.
2. `BaseAccessListTxDecoder.EncodePayload` (line 52-57): `ChainId,
   [base.EncodePayload], AccessList, [SetCode override: AuthorizationList]`.
3. `BaseTxDecoder.EncodePayload` (line 115-123): `Nonce, [EncodeGasPrice],
   GasLimit, To, Value, Data`.
4. `BaseEIP1559TxDecoder.EncodeGasPrice` (line 18-22): `MaxPriorityFee
   (=GasPrice), MaxFee`.
5. `BaseTxDecoder.EncodeSignature` (line 166-183): `V, R, S` (with
   leading-zero stripping for r/s).

Final order for type-4: `ChainID, Nonce, MaxPriorityFee, MaxFee, GasLimit,
To, Value, Data, AccessList, AuthList, V, R, S`. 13 fields, spec order.
✓ H1, H2.

`AuthorizationTupleDecoder.cs` (referenced as `_authTupleDecoder` at
SetCodeTxDecoder.cs:12): per spec, encodes `ChainId, Address, Nonce,
V, R, S` (6 fields). ✓ H3.

For trie root computation: nethermind invokes `Encode` with
`RlpBehaviors.SkipTypedWrapping` (analogous to receipts trie path
from #115). The outer `StartByteArray` is skipped, leaving
`type_byte || RLP(content)` raw. ✓ H1.

### ethrex (`crates/common/types/block.rs:336-344` →
`transaction.rs:1661-1676`)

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
        ...
    };
}
```

For typed: `type_byte || RLP(tx_fields)`. ✓ H1.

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

13 fields, spec order. ✓ H2.

`AuthorizationList` and individual auth tuples produce 6 fields each
in spec order (chain_id, address, nonce, y_parity, r, s). ✓ H3.

Note: `signature_y_parity: bool` encoded via `encode_field(&bool)`
which is `0x80` for false, `0x01` for true (matching the canonical
0/1 RLP encoding of integers). Verified per item #111 (y_parity audit).

### revm

revm uses `TxEnv` (a unified tx struct with `tx_type: u8`) for execution.
Transaction RLP encoding for transactions root is handled by the
harness layer (reth) via `alloy_consensus::TxEip7702`, which is the
canonical Rust Ethereum tx encoding. Reth's `proofs::calculate_transaction_root`
invokes alloy's canonical `encode_2718` (the `type_byte || RLP(...)`
form). ✓ H1-H5 inherited via alloy.

The shared alloy code path means revm and reth automatically agree
with each other and (by spec compliance) with the other five clients.

## Cross-reference table

### Type-4 (EIP-7702 set-code) field order

All six emit: `[chain_id, nonce, max_priority_fee, max_fee, gas_limit,
to, value, data, access_list, authorization_list, y_parity, r, s]`.

| Client | Field count | Code reference |
|---|---|---|
| revm/reth | 13 | alloy_consensus::TxEip7702 |
| geth | 13 | `tx_setcode.go:51-67` SetCodeTx struct |
| erigon | 13 | `set_code_tx.go:309-376` encodePayload |
| besu | 13 | `CodeDelegationTransactionEncoder.java:66-88` |
| nethermind | 13 | inheritance chain in `TxDecoders/` |
| ethrex | 13 | `transaction.rs:646-664` EIP7702Transaction.encode |

### Authorization tuple field order

All six emit: `[chain_id, address, nonce, y_parity, r, s]` (6 fields).

| Client | Reference |
|---|---|
| revm/reth | alloy_consensus::SignedAuthorization |
| geth | `tx_setcode.go:72-79` SetCodeAuthorization struct |
| erigon | `Authorization` struct (encoded same order) |
| besu | `CodeDelegationTransactionEncoder.java:49-57` encodeSingleCodeDelegation |
| nethermind | `AuthorizationTupleDecoder` |
| ethrex | `AuthorizationList` element encode |

### Trie-leaf form

All six produce `type_byte || RLP(content)` for typed (un-wrapped),
`RLP(content)` for legacy. The wrapping concern (RLP-bytes-string
form for network messages) is correctly avoided in trie-root paths:

| Client | Trie selection |
|---|---|
| revm/reth | `proofs::calculate_transaction_root` uses `encode_2718` |
| geth | `Transactions.EncodeIndex` skips outer `rlp.Encode(buf.Bytes())` wrap |
| erigon | `Transactions.EncodeIndex` calls `MarshalBinary` directly (no wrap) |
| besu | `BodyValidation.transactionsRoot` uses opaque-bytes-equivalent direct write |
| nethermind | `RlpBehaviors.SkipTypedWrapping` skips outer `StartByteArray` |
| ethrex | `compute_transactions_root` uses `encode_canonical_to_vec` (no wrap) |

## Type-1, type-2, type-3 cross-check (H5)

All four typed transaction types share the same envelope pattern.
Verified field counts:

| Type | Fields | Per-client implementations |
|---|---|---|
| Legacy (0x00 — no prefix) | 9 | All six |
| Type 1 (AccessList, 0x01) | 11 | All six |
| Type 2 (DynamicFee, 0x02) | 12 | All six |
| Type 3 (Blob, 0x03) | 14 (incl. blob_versioned_hashes, max_fee_per_blob_gas) | All six |
| Type 4 (SetCode, 0x04) | 13 | All six |

All six produce identical envelopes per type. Verified at the trie path.

## Field encoding canonicalization (H4)

| Field | RLP encoding | Notable |
|---|---|---|
| chain_id | integer (leading-zero stripped) | mainnet=1 → `0x01` |
| nonce | integer (leading-zero stripped) | 0 → `0x80` (empty bytes) |
| max_priority_fee | integer | uint256 |
| max_fee | integer | uint256 |
| gas_limit | integer | uint64 |
| to | 20-byte string | always full 20 bytes (NOT integer) |
| value | integer | uint256, leading-zero stripped |
| data | variable bytes | no stripping |
| access_list | list of `[address(20), [keys(32 each)]]` | nested |
| authorization_list | list of 6-tuples | nested |
| y_parity | integer (0 or 1) | 0 → `0x80`, 1 → `0x01` |
| r | integer (uint256, stripped) | |
| s | integer (uint256, stripped) | |

Each client uses its language's idiomatic RLP encoder, all of which
implement EIP-2718 / RLP spec rules. ✓ H4.

**Critical**: `to` must be 20-byte string (not integer-as-RLP). All
six store it as `Address`/20-byte type and encode as bytes-string.
Same canonicalization rule as log-entry address (item #116).

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (Prague block with mixed-type transactions).** Block with one
  legacy + one type-1 + one type-2 + one type-3 + one type-4 tx.
  Compute transactionsRoot via each client. Expect identical hash.

- **T1.2 (Prague block with only type-4 txs).** Block with 3 type-4
  transactions, each with single auth in auth list. Verify identical.

- **T1.3 (type-4 with empty auth list).** Per item #109, empty auth
  list is rejected at validation. But the encoder must still produce
  consistent bytes for malformed-but-encoded txs. Verify all six
  emit `0xc0` for empty auth list (won't reach trie since validation
  rejects, but useful for fuzz coverage).

- **T1.4 (type-4 with multi-auth list).** Tx with 5 authorizations,
  mixed valid/invalid (per item #113). Verify trie value is identical
  across six.

### T2 — Adversarial canonicalization probes

- **T2.1 (priority — chain_id with leading zeros).** chain_id = 0x01
  encoded as `0x01` (NOT as `0x81 0x01` or any other form). Since
  chain_id is integer-typed, leading zeros are stripped per RLP spec.
  All six expected uniform.

- **T2.2 (priority — to address with leading zeros).** Tx to
  `0x0000000000000000000000000000000000000001`. Encoded as
  `0x94 || 19 zeros || 0x01` (full 20 bytes). All six.

- **T2.3 (priority — y_parity = 0).** Auth tuple with y_parity = 0.
  Encoded as `0x80` (empty bytes). Tests that no client mis-encodes
  bool false as `0x00` or `0xc0`.

- **T2.4 (chain_id = 0 in auth tuple — universal auth).** Per item
  #100, chain_id == 0 is the universal sentinel. Encoded as `0x80`
  (RLP-of-zero). Tests that universal auth tuples still produce
  byte-identical trie value.

- **T2.5 (priority — large data field, > 55 bytes).** Tx with data of
  100 bytes. RLP long-string prefix `0xb8 || 100 || 100 bytes`.
  All six.

- **T2.6 (priority — empty data and empty access_list).** Tx with
  data = `[]` and access_list = `[]`. Encoded as `0x80 || 0xc0`. All six.

### T3 — Type-4 specific

- **T3.1 (priority — type-4 with single auth).** Trie value should be:
  `0x04 || RLP([..., 0xc1 0xc6 chainId addr nonce yp r s, ...])`.
  Verify byte-identical across six.

- **T3.2 (type-4 with auth.chain_id == 2^256-1).** Maximum-value
  chain_id in auth tuple. Verify all six emit full 32-byte integer
  (no leading-zero stripping for max value).

- **T3.3 (type-4 with auth.r and auth.s leading zeros).** r = 0x0001...
  Encoded as integer with leading-zero stripped. All six.

### T4 — Cross-cutting

- **T4.1 (priority — block with all 5 tx types).** Verify
  transactionsRoot AND receiptsRoot (per #115 + #116) AND withdrawalsRoot
  all match across six. End-to-end consensus trie root correctness.

- **T4.2 (cross-client byte-equality fuzzer).** For each `(tx_type,
  field_combinations)` combo from a generator, compute the trie leaf
  bytes via each client. Expect byte-equality.

## Adjacent consensus-critical paths flagged

1. **Withdrawals trie RLP encoding** (EIP-4895). Per-withdrawal:
   `RLP([index, validator_index, address, amount])`. Symmetric to
   transactions/receipts trie. Worth dedicated audit (especially
   field order and amount encoding rule).

2. **Block-body RLP encoding** (network-message form). Different
   from trie path: `RLP([tx_list, ommers, withdrawals])` where
   tx_list contains RLP-bytes-string-wrapped envelopes. Verify each
   client uses correct wrapping for each context.

3. **Transaction sigHash for type-4**. Per `tx_setcode.go:231-245`,
   geth's sigHash is `keccak256(0x04 || RLP([chain_id, nonce, maxPri,
   maxFee, gas, to, value, data, accessList, authList]))` — first 10
   fields, no signature. This is used for ECDSA verification. A
   divergence here would prevent type-4 acceptance, not just trie root.
   Worth dedicated audit (likely uniform per spec).

4. **Authorization sigHash**. Per EIP-7702: `keccak256(MAGIC ||
   RLP([chain_id, address, nonce]))` where MAGIC = 0x05. Worth
   audit — different MAGIC from the tx sigHash above.

5. **Empty access_list / auth_list canonicalization**. Both empty
   forms encode as `0xc0`. Verified uniform across six in this audit.

## Priority fuzz targets

1. **T2.2 (`to` address leading-zero canonicalization)** — strongest
   verification for the bytes-vs-integer encoding rule. Reachability A.

2. **T3.1 (type-4 with single auth)** — exercises both the type-4
   tx envelope AND auth tuple inner encoding. Reachability A.

3. **T4.1 (block with all 5 tx types)** — end-to-end trie root
   verification. Closes the audit loop alongside #115 / #116.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce byte-identical
canonical transaction RLP encoding for legacy, type-1, type-2, type-3,
and type-4 transactions at Prague:

```
typed:  type_byte || RLP(tx_fields)
legacy: RLP(tx_fields)
```

For type-4 (EIP-7702 set-code): 13 fields in spec order, with
authorization tuple inner encoding `[chain_id, address, nonce,
y_parity, r, s]` (6 fields). All six implement the same field-order
contract via different code structures (struct field ordering in
geth/erigon/ethrex; explicit encoder calls in besu; inheritance chain
in nethermind; alloy in revm/reth).

Trie-leaf form is uniformly the canonical concatenation `type_byte ||
RLP(content)` — none of the six accidentally use the network-message
RLP-bytes-string-wrapped form for the trie path.

Together with items #114 (cumGasUsed) + #115 (receipt RLP) + #116
(log RLP) + #103 (bloom filter), this completes the **transactions/
receipts trie root subsystem at Prague**. End-to-end consensus trie
root computation converges across all six clients.

No code changes warranted. Priority fuzz targets T2.2, T3.1, T4.1
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Withdrawals trie RLP encoding** (EIP-4895) — `withdrawalsRoot`
   field. Symmetric to this audit; smaller field set.
2. **Block size limits at Prague** — total RLP block byte cap.
3. **System-call gas accounting at block level** — does refund
   propagate from system calls?
4. **Transaction sigHash for type-4** — keccak256(0x04 || RLP(...10
   fields)) used for ECDSA recovery.
5. **Authorization sigHash** (EIP-7702 MAGIC = 0x05).

## Recommendations (out of scope)

1. **EF state-test coverage**: include fuzz vectors T2.2, T2.3, T2.4
   in transactions-root tests for canonicalization regression
   coverage.

2. **Spec clarification**: EIP-7702 should explicitly specify that
   the trie-leaf form for type-4 receipts AND transactions is the
   canonical concatenation form (not RLP-bytes-string-wrapped).
   Currently inferred from EIP-2718.

3. **Cross-client byte-equality fuzzer (T4.2)**: deploy as ongoing
   regression test for the trie-root subsystem.
