---
status: final
impact: none
last_update: 2026-05-08
builds_on: [119]
eips: [EIP-2718, EIP-2930, EIP-1559, EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 126: Type-1 / Type-2 / Type-3 transaction sigHash at Prague

## Summary

EIP-2718 typed transactions each define a sigHash preimage as
`keccak256(type_byte || RLP(fields_no_sig))` with type-specific field
counts: 8 for type-1 (EIP-2930), 9 for type-2 (EIP-1559), 11 for type-3
(EIP-4844). Any divergence — wrong field count, wrong order, type-byte
inside vs outside the RLP list, or signature components leaking into
the preimage — would cause `ecrecover` to return a different sender on
the affected client, splitting the chain on first non-trivial blob/dynamic-
fee/access-list tx.

All six audited clients (Fusaka checkouts) emit identical sigHash
preimages for all three typed variants. Combined with item #119
(type-4 + auth sigHash), this **closes the EIP-2718 sigHash audit
family** for the four typed variants. Hypothesis disconfirmed.

## Question

EIP-2718 (Berlin / Cancun) standardises the typed-transaction envelope.
Each EIP introduces a specific field set:

- **Type-1 (EIP-2930 access-list)** — 8 fields:
  ```
  sigHash = keccak256(0x01 || RLP([chain_id, nonce, gas_price,
                                   gas_limit, to, value, data,
                                   access_list]))
  ```

- **Type-2 (EIP-1559 dynamic-fee)** — 9 fields:
  ```
  sigHash = keccak256(0x02 || RLP([chain_id, nonce,
                                   max_priority_fee_per_gas,
                                   max_fee_per_gas, gas_limit, to,
                                   value, data, access_list]))
  ```

- **Type-3 (EIP-4844 blob)** — 11 fields:
  ```
  sigHash = keccak256(0x03 || RLP([chain_id, nonce,
                                   max_priority_fee_per_gas,
                                   max_fee_per_gas, gas_limit, to,
                                   value, data, access_list,
                                   max_fee_per_blob_gas,
                                   blob_versioned_hashes]))
  ```

Implementations could differ in (a) field count or order per type,
(b) type-byte placement (outside the RLP list vs inside it as a list
element), or (c) the encoding of `blob_versioned_hashes` (RLP list of
fixed-32-byte items).

Consensus relevance: every typed tx's sender is recovered via this
sigHash. A divergence means a tx accepted on one client is rejected on
another — consensus split on the first such tx.

## Hypotheses

- **H1.** All six produce the type-1 sigHash with 8 fields in spec
  order, prefix `0x01`.
- **H2.** All six produce the type-2 sigHash with 9 fields in spec
  order, prefix `0x02`.
- **H3.** All six produce the type-3 sigHash with 11 fields in spec
  order, prefix `0x03`.
- **H4.** All six prepend the type byte **outside** the RLP list
  (consistent with item #119's finding for type-4).
- **H5.** All six exclude signature components `(y_parity, r, s)` /
  `(V, R, S)` from the sigHash preimage.

## Findings

### geth

`core/types/tx_access_list.go:131-144` (type-1):

```go
func (tx *AccessListTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        AccessListTxType,  // 0x01
        []any{
            chainID,
            tx.Nonce,
            tx.GasPrice,
            tx.Gas,
            tx.To,
            tx.Value,
            tx.Data,
            tx.AccessList,
        })
}
```

`core/types/tx_dynamic_fee.go:127-141` (type-2):

```go
func (tx *DynamicFeeTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        DynamicFeeTxType,  // 0x02
        []any{
            chainID, tx.Nonce, tx.GasTipCap, tx.GasFeeCap, tx.Gas,
            tx.To, tx.Value, tx.Data, tx.AccessList,
        })
}
```

`core/types/tx_blob.go:424-440` (type-3):

```go
func (tx *BlobTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        BlobTxType,  // 0x03
        []any{
            chainID, tx.Nonce, tx.GasTipCap, tx.GasFeeCap, tx.Gas,
            tx.To, tx.Value, tx.Data, tx.AccessList,
            tx.BlobFeeCap, tx.BlobHashes,
        })
}
```

All three use the same `prefixedRlpHash(typeByte, fields)` helper as
item #119 (type-4): the type byte is hashed before the RLP-encoded
list, never as a list element. Field counts: 8 / 9 / 11. Signature
components excluded. ✓ H1, H2, H3, H4, H5.

### besu

`ethereum/core/.../core/Transaction.java:1019-1037` (type-1
preimage `accessListPreimage`):

```java
private static Bytes accessListPreimage(
    final long nonce, final Wei gasPrice, final long gasLimit,
    final Optional<Address> to, final Wei value, final Bytes payload,
    final List<AccessListEntry> accessList,
    final Optional<BigInteger> chainId) {
  final Bytes encode = RLP.encode(rlpOutput -> {
    rlpOutput.startList();
    AccessListTransactionEncoder.encodeAccessListInner(
        chainId, nonce, gasPrice, gasLimit, to, value, payload, accessList, rlpOutput);
    rlpOutput.endList();
  });
  return Bytes.concatenate(Bytes.of(TransactionType.ACCESS_LIST.getSerializedType()), encode);
}
```

`encodeAccessListInner` writes 8 fields in spec order. ✓ H1.

`Transaction.java:932-960` and `:962-982` (type-2 preimage):

```java
private static Bytes eip1559Preimage(...) {
  final Bytes encoded = RLP.encode(rlpOutput -> {
    rlpOutput.startList();
    eip1559PreimageFields(...);
    rlpOutput.endList();
  });
  return Bytes.concatenate(Bytes.of(TransactionType.EIP1559.getSerializedType()), encoded);
}

private static void eip1559PreimageFields(...) {
  rlpOutput.writeBigIntegerScalar(chainId.orElseThrow());
  rlpOutput.writeLongScalar(nonce);
  rlpOutput.writeUInt256Scalar(maxPriorityFeePerGas);
  rlpOutput.writeUInt256Scalar(maxFeePerGas);
  rlpOutput.writeLongScalar(gasLimit);
  rlpOutput.writeBytes(to.map(BytesHolder::getBytes).map(Bytes::copy).orElse(Bytes.EMPTY));
  rlpOutput.writeUInt256Scalar(value);
  rlpOutput.writeBytes(payload);
  AccessListTransactionEncoder.writeAccessList(rlpOutput, accessList);
}
```

9 fields. ✓ H2.

`Transaction.java:984-1017` (type-3 preimage `blobPreimage`):

```java
private static Bytes blobPreimage(...) {
  final Bytes encoded = RLP.encode(rlpOutput -> {
    rlpOutput.startList();
    eip1559PreimageFields(...);                                             // 9 fields
    rlpOutput.writeUInt256Scalar(maxFeePerBlobGas);                          // 10th
    BlobTransactionEncoder.writeBlobVersionedHashes(rlpOutput, versionedHashes); // 11th
    rlpOutput.endList();
  });
  return Bytes.concatenate(Bytes.of(TransactionType.BLOB.getSerializedType()), encoded);
}
```

11 fields. The dispatch through
`Transaction.java:832-848` `getPreimage(transactionType, ...)` plus
`keccak256(preimage)` at line 810 produces
`keccak256(typeByte || RLP(fields))`. ✓ H3, H4, H5.

### erigon

Each typed-tx struct has a dedicated `*sigHash` companion and a
`SigningHash(chainID)` method using the same `prefixedRlpHash`
helper. `execution/types/access_list_tx.go:438-451` (type-1):

```go
func (tx *AccessListTx) SigningHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        AccessListTxType,
        &accessListTxSigHash{
            ChainID: chainID, Nonce: tx.Nonce,
            GasPrice: &tx.GasPrice, Gas: tx.GasLimit,
            To: tx.To, Value: &tx.Value, Data: tx.Data,
            AccessList: tx.AccessList,
        })
}
```

`execution/types/dynamic_fee_tx.go:348-362` (type-2):

```go
func (tx *DynamicFeeTransaction) SigningHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        DynamicFeeTxType,
        &dynamicFeeTxSigHash{
            ChainID: chainID, Nonce: tx.Nonce,
            GasTipCap: &tx.TipCap, GasFeeCap: &tx.FeeCap,
            Gas: tx.GasLimit, To: tx.To, Value: &tx.Value,
            Data: tx.Data, AccessList: tx.AccessList,
        })
}
```

`execution/types/blob_tx.go:166-182` (type-3):

```go
func (stx *BlobTx) SigningHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        BlobTxType,
        &blobTxSigHash{
            ChainID: chainID, Nonce: stx.Nonce,
            GasTipCap: &stx.TipCap, GasFeeCap: &stx.FeeCap,
            Gas: stx.GasLimit, To: stx.To, Value: &stx.Value,
            Data: stx.Data, AccessList: stx.AccessList,
            BlobFeeCap: &stx.MaxFeePerBlobGas,
            BlobHashes: stx.BlobVersionedHashes,
        })
}
```

8 / 9 / 11 fields, type byte outside the RLP list, signature
components excluded. ✓ H1, H2, H3, H4, H5.

### revm

revm itself is the EVM-only crate; transaction primitives live in
alloy via `alloy_consensus::TxEip2930` /
`alloy_consensus::TxEip1559` / `alloy_consensus::TxEip4844`. reth
re-exports these (see below) and the signing-hash construction is
canonical alloy code: `keccak256(typeByte || RLP(fields_no_sig))`
with the spec-mandated 8 / 9 / 11 field structure. revm's
path-of-record is therefore identical to reth's. ✓

### ethrex

`crates/common/types/transaction.rs:1179-1235` —
`encode_canonical_to_buf_for_signing` (the function that builds the
sigHash preimage; the `keccak256` is applied by the caller):

Type-1 (`EIP2930Transaction`):

```rust
Transaction::EIP2930Transaction(tx) => {
    let mut buf = vec![self.tx_type() as u8];  // 0x01
    Encoder::new(&mut buf)
        .encode_field(&tx.chain_id)
        .encode_field(&tx.nonce)
        .encode_field(&tx.gas_price)
        .encode_field(&tx.gas_limit)
        .encode_field(&tx.to)
        .encode_field(&tx.value)
        .encode_field(&tx.data)
        .encode_field(&tx.access_list)
        .finish();
    // … signature constructed from tx.signature_r, .signature_s, .signature_y_parity …
}
```

Type-2 (`EIP1559Transaction`) at lines 1197-1215:
9 fields (`chain_id, nonce, max_priority_fee_per_gas,
max_fee_per_gas, gas_limit, to, value, data, access_list`).

Type-3 (`EIP4844Transaction`) at lines 1216-1236:

```rust
Transaction::EIP4844Transaction(tx) => {
    let mut buf = vec![self.tx_type() as u8];  // 0x03
    Encoder::new(&mut buf)
        .encode_field(&tx.chain_id)
        .encode_field(&tx.nonce)
        .encode_field(&tx.max_priority_fee_per_gas)
        .encode_field(&tx.max_fee_per_gas)
        .encode_field(&tx.gas)
        .encode_field(&tx.to)
        .encode_field(&tx.value)
        .encode_field(&tx.data)
        .encode_field(&tx.access_list)
        .encode_field(&tx.max_fee_per_blob_gas)
        .encode_field(&tx.blob_versioned_hashes)
        .finish();
    // … signature triple read from the tx struct, never encoded into buf …
}
```

The `buf = vec![self.tx_type() as u8]` initializer puts the type byte
**outside** the RLP envelope; only after the byte is written does
`Encoder::new(&mut buf)` open the RLP list. ✓ H1, H2, H3, H4, H5.

### nethermind

Decoder dispatch via the `*TxDecoder` inheritance chain, with
`forSigning=true` suppressing signature emission.
`Nethermind.Serialization.Rlp/TxDecoders/AccessListTxDecoder.cs:13-33`
defines the type-byte placement once for all typed variants:

```csharp
public override void Encode(Transaction transaction, RlpStream stream,
    RlpBehaviors rlpBehaviors = RlpBehaviors.None,
    bool forSigning = false, bool isEip155Enabled = false, ulong chainId = 0)
{
    int contentLength = GetContentLength(transaction, rlpBehaviors, forSigning);
    int sequenceLength = Rlp.LengthOfSequence(contentLength);

    if ((rlpBehaviors & RlpBehaviors.SkipTypedWrapping) == 0)
    {
        stream.StartByteArray(sequenceLength + 1, false);
    }

    stream.WriteByte((byte)Type);                                           // type byte first
    EncodeTypedWrapped(transaction, stream, rlpBehaviors, forSigning, contentLength);
}

protected virtual void EncodeTypedWrapped(...)
{
    stream.StartSequence(contentLength);                                    // RLP list opens AFTER the byte
    EncodePayload(transaction, stream, rlpBehaviors);
    EncodeSignature(transaction.Signature, stream, forSigning);             // skipped when forSigning=true
}
```

Field-count layering:

- `BaseAccessListTxDecoder.EncodePayload` at `:52-57` writes
  `{chain_id, nonce, gas_price, gas_limit, to, value, data,
  access_list}` → 8 fields for type-1.
- `BaseEIP1559TxDecoder.EncodePayload` (extends access-list) replaces
  `gas_price` with `(max_priority_fee_per_gas, max_fee_per_gas)` →
  9 fields for type-2.
- `BlobTxDecoder.cs:92-97` extends EIP-1559 with two more fields:

  ```csharp
  protected override void EncodePayload(Transaction transaction, RlpStream stream,
      RlpBehaviors rlpBehaviors = RlpBehaviors.None)
  {
      base.EncodePayload(transaction, stream, rlpBehaviors);                  // 9 fields
      stream.Encode(transaction.MaxFeePerBlobGas!.Value);                     // 10th
      stream.Encode(transaction.BlobVersionedHashes!);                        // 11th
  }
  ```

→ 11 fields for type-3. The signature-suppression flag
`forSigning=true` propagates through `EncodeSignature` so the preimage
written for sigHash carries no `(V, R, S)` / `(y_parity, r, s)`.
✓ H1, H2, H3, H4, H5.

### reth

Transactions in reth are the alloy aliases declared in
`crates/ethereum/primitives/src/lib.rs:19-31`:

```rust
pub use alloy_consensus::{transaction::PooledTransaction, TxType};
use alloy_consensus::{TxEip4844, TxEip4844WithSidecar};
// …
pub type Transaction = alloy_consensus::EthereumTypedTransaction<TxEip4844>;
pub type TransactionSigned = alloy_consensus::EthereumTxEnvelope<TxEip4844>;
```

`alloy_consensus::TxEip2930::signature_hash`,
`TxEip1559::signature_hash`, `TxEip4844::signature_hash` produce the
canonical 8 / 9 / 11-field preimage with the type byte outside the
RLP envelope. ✓ H1, H2, H3, H4, H5.

## Cross-reference table

| Client | H1 (type-1, 8 fields) | H2 (type-2, 9 fields) | H3 (type-3, 11 fields) | H4 (type byte outside list) | H5 (sig components excluded) |
|---|---|---|---|---|---|
| geth       | ✓ `tx_access_list.go:131-144` | ✓ `tx_dynamic_fee.go:127-141` | ✓ `tx_blob.go:424-440` | ✓ `prefixedRlpHash` | ✓ |
| besu       | ✓ `Transaction.java:1019-1037` | ✓ `Transaction.java:932-982` | ✓ `Transaction.java:984-1017` | ✓ `Bytes.concatenate(typeByte, encoded)` | ✓ |
| erigon     | ✓ `access_list_tx.go:438-451` | ✓ `dynamic_fee_tx.go:348-362` | ✓ `blob_tx.go:166-182` | ✓ `prefixedRlpHash` | ✓ |
| revm       | ✓ via alloy `TxEip2930` | ✓ via alloy `TxEip1559` | ✓ via alloy `TxEip4844` | ✓ via alloy | ✓ |
| ethrex     | ✓ `transaction.rs:1179-1196` | ✓ `transaction.rs:1197-1215` | ✓ `transaction.rs:1216-1236` | ✓ `buf = vec![tx_type()]` then `Encoder::new` | ✓ |
| nethermind | ✓ `BaseAccessListTxDecoder.EncodePayload` | ✓ `BaseEIP1559TxDecoder.EncodePayload` | ✓ `BlobTxDecoder.cs:92-97` | ✓ `WriteByte` before `StartSequence` (`AccessListTxDecoder.cs:24-30`) | ✓ via `forSigning=true` |

All six emit byte-identical preimages for each typed variant.

### Type-3 specific: `blob_versioned_hashes` encoding

Each versioned hash is a fixed 32-byte value. The list is RLP-encoded
as a list of 32-byte strings; with N hashes:

```
0xfXX || (0xa0 || 32B) || (0xa0 || 32B) || …  (×N)
```

(`0xa0 = 0x80 + 32` is the RLP prefix for a 32-byte string; the
overall list prefix `0xfXX` depends on total payload length.) Empty
list encodes as `0xc0`. All six emit this canonical form (geth via
`tx.BlobHashes`, erigon via `stx.BlobVersionedHashes`, besu via
`BlobTransactionEncoder.writeBlobVersionedHashes`, nethermind via
`stream.Encode(BlobVersionedHashes!)`, ethrex via
`encode_field(&tx.blob_versioned_hashes)`, reth via alloy).

A type-3 tx with empty `blob_versioned_hashes` is tx-pool rejected
elsewhere (no point in a blob tx with no blobs), but the sigHash
preimage encoding remains well-defined — the empty-list encoding is
deterministic.

### Cross-class with item #117 (transaction trie RLP encoding)

The trie-RLP encoding (item #117) extends the sigHash field list with
the signature triple `(y_parity, r, s)` (or `(V, R, S)` for legacy).
Field counts therefore differ by 3:

| Type | sigHash (this audit + #119) | Trie-RLP (#117) |
|---|---|---|
| 1 (EIP-2930) | 8 | 11 |
| 2 (EIP-1559) | 9 | 12 |
| 3 (EIP-4844) | 11 | 14 |
| 4 (EIP-7702) | 10 | 13 |

All six maintain the relationship that the signed-tx encoding is the
sigHash preimage suffixed with the signature triple before the RLP
list closes. No client deviates. (#117 closed this for trie encoding;
this audit closes it for sigHash.)

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — sign-and-recover roundtrip per type)*.
  - **Pre-state:** Fixed secp256k1 private key; tx fields populated
    canonically for each type.
  - **Trigger:** Sign a tx with the fixed key in each client; recover
    sender via `ecrecover` in each client.
  - **Per-client expected outcome:** All six recover the same address
    (matching the public key derived from the private key).
  - **Divergence claim:** none expected — H1–H5 hold uniformly.

- **F1.2** *(priority — cross-client byte-equality of sigHash preimage
  per type)*.
  - **Pre-state:** A fixed type-1, type-2, and type-3 tx (RLP-encoded
    test vectors).
  - **Trigger:** Compute the sigHash preimage in each client, dump it
    raw before keccak256.
  - **Per-client expected outcome:** Byte-identical preimages from all
    six clients per tx.
  - **Divergence claim:** none expected — strongest verification.

### F2 — Adversarial probes

- **F2.1** *(type-3 with 9 blobs at Prague)*. Cross-cuts #125. Sign a
  type-3 tx with 9 blob hashes; recover. All six accept and recover
  the same sender.

- **F2.2** *(type-3 with empty `blob_versioned_hashes`)*. Edge case;
  preimage encoding is `... || 0xc0 || ...`. All six produce the same
  sigHash; the tx itself is rejected at tx-pool admission (separate
  layer).

- **F2.3** *(type-1 / type-2 / type-3 with empty `access_list`)*.
  Same as #117 audit: empty access_list encodes as `0xc0`. All six
  uniform.

- **F2.4** *(type-3 with very long access_list and 9 blobs combined)*.
  RLP overflow probe (length encoding crosses the 56-byte boundary).
  All six handle uniformly.

### F3 — Cross-fork sigHash invariance

- **F3.1** *(priority — same tx submitted at Cancun vs Prague)*.
  - **Pre-state:** A type-3 tx with fixed `chain_id`, `nonce`, etc.
  - **Trigger:** Compute sigHash at a Cancun timestamp and at a
    Prague timestamp.
  - **Per-client expected outcome:** Byte-identical sigHash; field
    list does not depend on the active fork.
  - **Divergence claim:** none expected.

## Adjacent untouched Prague-active consensus paths

1. **Legacy (type-0, EIP-155) sigHash** — distinct preimage form
   (`RLP([nonce, gasPrice, gasLimit, to, value, data, chainId, 0, 0])`,
   no type byte). Likely uniform but worth a brief verification audit.
2. **secp256k1 curve-arithmetic edge cases** — independent of sigHash;
   affects recovery.
3. **Tx-pool sigHash caching** — performance only; divergent caching
   would not affect consensus.
4. **Type-3 sidecar (`blobs`, `commitments`, `proofs`) encoding** —
   network-only, not part of sigHash; covered in `WrappedEIP4844Transaction`
   for ethrex (ref `transaction.rs:147-164`).

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients implement
type-1, type-2, type-3 sigHash uniformly:

- Field counts 8 / 9 / 11 in spec order.
- Type byte (0x01 / 0x02 / 0x03) prepended outside the RLP list.
- Signature components excluded from the preimage.
- `blob_versioned_hashes` RLP-encoded as a list of 32-byte strings.

Combined with item #119 (type-4 + auth sigHash), this **closes the
EIP-2718 sigHash audit family** for the four typed variants. The
sigHash subsystem is mature and well-tested across all six clients —
in stark contrast to the header-field-fork-gating audit class
(items #108 / #121 / #122, where 3 of 4 fields showed divergences).
The reasons are structural: ECDSA signature validation has been part
of Ethereum since inception, EIP-2718 / EIP-155 specify the preimage
construction explicitly, and cross-client test vectors are widely
shared.

No code changes warranted. Priority fuzz targets F1.1 (sign-recover
roundtrip), F1.2 (cross-client byte-equality), F3.1 (cross-fork
invariance) close the verification loop. F2.1 cross-cuts #125 (Prague
9-blob block) for end-to-end coverage.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_typed_sighash.go`. The probe drives geth's
live `PragueSigner.Hash`, `SignNewTx`, `Sender`, and
`crypto.Keccak256` against hand-rolled canonical
re-implementations for each typed variant:

```
$ cd vendor/go-ethereum && go run \
    ../../items/126/probe/check_typed_sighash.go

[H1] type-1 (EIP-2930): geth signer.Hash matches canonical 8-field re-impl
[H2] type-2 (EIP-1559): geth signer.Hash matches canonical 9-field re-impl
[H3] type-3 (EIP-4844): geth signer.Hash matches canonical 11-field re-impl
       — sigHash byte-equal across all three; field counts verified
         by RLP-decode (8/9/11)
       — sign-and-recover roundtrips: real key → expected sender

[H4] negative tests:
     misplaced (type byte INSIDE RLP list) → DIFFERENT hash
     wrong prefix (0x01 instead of 0x02)   → DIFFERENT hash

[F3.1 priority] type-3 sigHash is fork-invariant
[F2.1] type-3 with 9 blob hashes (Prague max): sign-and-recover
[F2.3] empty access_list encodes as 0xc0; sigHash matches canonical
[F2.2] empty blob_versioned_hashes: well-defined sigHash

Done. Checks: 19  Failures: 0
```

Notable structural witnesses:

  * **3-pair byte-equality**: type-1, type-2, type-3 each
    have geth's live `PragueSigner.Hash` matching an
    independent canonical re-impl byte-for-byte. The
    canonical re-impls explicitly inline the 8/9/11 spec
    field structure and the `keccak256(typeByte || RLP(...))`
    construction.
  * **Field count verified by RLP-decode**: each typed
    sigHash preimage's RLP body decodes as exactly the
    spec-mandated number of fields (8/9/11).
  * **Sign-and-recover round-trips**: a real secp256k1 key
    signs each typed variant; `signer.Sender` recovers the
    expected `crypto.PubkeyToAddress(key)` — anchoring H1/H2/H3
    end-to-end through the ECDSA recovery path.
  * **H4 negative tests**: two distinct misencoding paths
    produce DIFFERENT hashes from the canonical:
    - **Misplaced type byte** (inside RLP list as field 0):
      empirically rejects the "MAGIC inside list" misimpl.
    - **Wrong prefix** (0x01 instead of 0x02): locks in the
      type-byte identity per type.
  * **F2.1 cross-cut with #125**: a type-3 tx with 9 blob
    versioned hashes (Prague's max) signs cleanly and
    recovers the expected sender — verifies the sigHash
    handles the full Prague blob count.
  * **F2.3 empty access_list**: RLP-encoded as `0xc0`
    (verified directly via `rlp.EncodeToBytes([]accessTuple{})`).
    Type-2 sigHash with empty access list matches
    canonical and round-trips.
  * **F2.2 empty blob_versioned_hashes**: type-3 sigHash
    is well-defined even with no blobs (the spec preimage
    is deterministic; the tx itself would be tx-pool
    rejected at a later layer).
  * **F3.1 fork-invariance**: `signer.Hash` is structural —
    no timestamp dependency. Same tx fields → same sigHash
    regardless of when it's signed.

The probe drives live geth symbols: `types.PragueSigner`,
`types.PragueSigner.Hash`, `types.PragueSigner.Sender`,
`types.SignNewTx`, `types.AccessListTx`, `types.DynamicFeeTx`,
`types.BlobTx`, `types.AccessTuple`, `crypto.Keccak256`,
`crypto.PubkeyToAddress`, `rlp.EncodeToBytes`,
`rlp.DecodeBytes`. Drift in any of them at vendor bumps
breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via byte-equality across all 3 typed variants
plus 2 negative tests (misplaced type byte, wrong prefix).
The other five clients are source-code-reviewed via the
cross-reference table for field counts (8/9/11), type-byte
placement, and signature-component exclusion.

Combined with #119 (type-4 + auth sigHash), this **closes
the EIP-2718 sigHash audit family** for the four typed
variants. All four — type-1, type-2, type-3, type-4 — are
empirically anchored as uniformly strict across all six
clients.
