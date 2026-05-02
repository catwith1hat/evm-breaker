# Item #126 — Type-1 / Type-2 / Type-3 transaction sigHash at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** item #119 (type-4 + auth sigHash). **Closes the
EIP-2718 sigHash audit family** for all 4 typed tx variants
(0x01/0x02/0x03/0x04) plus legacy (0x00).

**Prague-active.** Direct ECDSA recovery impact: a sigHash mismatch
prevents `ecrecover` from returning the spec-correct sender,
preventing tx admission. Each typed tx uses
`keccak256(type_byte || RLP(fields_no_sig))` where the field list
varies per type.

## Question

EIP-2718 (Berlin / Cancun) standardizes the typed transaction
envelope, and each EIP introduces a specific field set:

- **Type-1 (EIP-2930 access-list)**:
  ```
  sigHash = keccak256(0x01 || RLP([chain_id, nonce, gas_price,
                                    gas_limit, to, value, data,
                                    access_list]))
  ```
  (8 fields, no signature components)

- **Type-2 (EIP-1559 dynamic-fee)**:
  ```
  sigHash = keccak256(0x02 || RLP([chain_id, nonce,
                                    max_priority_fee_per_gas,
                                    max_fee_per_gas, gas_limit, to,
                                    value, data, access_list]))
  ```
  (9 fields)

- **Type-3 (EIP-4844 blob)**:
  ```
  sigHash = keccak256(0x03 || RLP([chain_id, nonce,
                                    max_priority_fee_per_gas,
                                    max_fee_per_gas, gas_limit, to,
                                    value, data, access_list,
                                    max_fee_per_blob_gas,
                                    blob_versioned_hashes]))
  ```
  (11 fields)

The S26 hypothesis: *Implementations may differ in (1) field count
or order per type, (2) the type-byte placement (outside RLP list
vs inside), or (3) the encoding of signature-relevant fields like
`blob_versioned_hashes` (list of fixed-32-byte values).*

**Consensus relevance**: every typed tx's sender is recovered via
this sigHash. A divergence means a tx accepted on one client is
rejected on another → consensus split.

## Hypotheses

- **H1.** All six produce type-1 sigHash with 8 fields in spec
  order, prefix=0x01.
- **H2.** All six produce type-2 sigHash with 9 fields in spec
  order, prefix=0x02.
- **H3.** All six produce type-3 sigHash with 11 fields in spec
  order, prefix=0x03.
- **H4.** All six prepend the type byte **outside** the RLP list
  (consistent with #119 finding for type-4 and EIP-2718 spec).
- **H5.** All six exclude signature components `(y_parity, r, s)`
  from the sigHash preimage.

## Findings

H1, H2, H3, H4, H5 satisfied. **Hypothesis disconfirmed.**

### geth (`core/types/tx_access_list.go:131-144`,
`tx_dynamic_fee.go:127-141`, `tx_blob.go:424-440`)

Type-1:
```go
func (tx *AccessListTx) sigHash(chainID *big.Int) common.Hash {
    return prefixedRlpHash(
        AccessListTxType,  // 0x01
        []any{
            chainID, tx.Nonce, tx.GasPrice, tx.Gas,
            tx.To, tx.Value, tx.Data, tx.AccessList,
        })
}
```

Type-2:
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

Type-3:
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

Uses the same `prefixedRlpHash(prefix, x)` helper as #119, which
emits `keccak256(prefix_byte || RLP(x))`. Field counts: 8/9/11. ✓
H1, H2, H3, H4, H5.

### erigon (`execution/types/access_list_tx.go:438+`,
`dynamic_fee_tx.go:348-362`, `blob_tx.go:166-182`)

Same pattern as geth via `prefixedRlpHash`. Each tx type has a
dedicated `sigHash` struct (`accessListTxSigHash`,
`dynamicFeeTxSigHash`, `blobTxSigHash`) with the spec-mandated
fields:

```go
// blob_tx.go (type-3):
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

✓ H1, H2, H3, H4, H5.

### besu (`ethereum/core/.../core/Transaction.java:` —
`accessListPreimage:1021-1039`, `eip1559Preimage:934-984`,
`blobPreimage:986-1019`)

Type-1 (`accessListPreimage`):
```java
private static Bytes accessListPreimage(...) {
    final Bytes encode = RLP.encode(rlpOutput -> {
        rlpOutput.startList();
        AccessListTransactionEncoder.encodeAccessListInner(
            chainId, nonce, gasPrice, gasLimit, to, value, payload, accessList, rlpOutput);
        rlpOutput.endList();
    });
    return Bytes.concatenate(Bytes.of(TransactionType.ACCESS_LIST.getSerializedType()), encode);
}
```

`encodeAccessListInner` writes 8 fields (chainId, nonce, gasPrice,
gasLimit, to, value, payload, accessList) in spec order. ✓ H1.

Type-2 (`eip1559Preimage` → `eip1559PreimageFields:964-984`):
```java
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

Type-3 (`blobPreimage:986-1019`):
```java
private static Bytes blobPreimage(...) {
    final Bytes encoded = RLP.encode(rlpOutput -> {
        rlpOutput.startList();
        eip1559PreimageFields(...);  // 9 fields
        rlpOutput.writeUInt256Scalar(maxFeePerBlobGas);  // 10th
        BlobTransactionEncoder.writeBlobVersionedHashes(rlpOutput, versionedHashes);  // 11th
        rlpOutput.endList();
    });
    return Bytes.concatenate(Bytes.of(TransactionType.BLOB.getSerializedType()), encoded);
}
```

11 fields. ✓ H3.

All three preimages return `Bytes.concatenate(typeByte, encoded)`
then `keccak256(preimage)` at line 812. ✓ H4.

### nethermind (inheritance chain at `TxDecoders/`)

The decoder dispatch chain produces sigHash via `EncodeTx(stream,
tx, SkipTypedWrapping, forSigning=true)`:

- Type-1 (`AccessListTxDecoder`): 8 fields via
  `BaseAccessListTxDecoder.EncodePayload`.
- Type-2 (`EIP1559TxDecoder` extends `BaseEIP1559TxDecoder` extends
  `BaseAccessListTxDecoder`): 9 fields.
- Type-3 (`BlobTxDecoder.cs:92-97` extends `BaseEIP1559TxDecoder`):
  ```csharp
  protected override void EncodePayload(Transaction transaction, RlpStream stream, RlpBehaviors rlpBehaviors = RlpBehaviors.None)
  {
      base.EncodePayload(transaction, stream, rlpBehaviors);  // 9 fields
      stream.Encode(transaction.MaxFeePerBlobGas!.Value);     // 10th
      stream.Encode(transaction.BlobVersionedHashes!);        // 11th
  }
  ```

`EncodePayload` plus type byte writing in
`BaseAccessListTxDecoder.Encode:24` produces
`type_byte || RLP(fields)`. Signature emission gated by
`forSigning=true` flag (per #119). ✓ H1, H2, H3, H4, H5.

The type byte placement at line 24:
```csharp
stream.WriteByte((byte)Type);
EncodeTypedWrapped(transaction, stream, rlpBehaviors, forSigning, contentLength);
```

is **outside** the StartSequence (which starts inside
`EncodeTypedWrapped`). ✓ H4.

### ethrex (`crates/common/types/transaction.rs:1179-1235`)

Type-1 (lines 1179-1196):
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
    // ... build signature ...
}
```

8 fields. ✓ H1.

Type-2 (lines 1197-1215): 9 fields. ✓ H2.

Type-3 (lines 1216-1236):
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
    // ...
}
```

11 fields. ✓ H3.

The harness then computes `keccak256(buf)` where `buf` starts with
the type byte followed by RLP-encoded fields. ✓ H4, H5.

### revm/reth

revm uses `TxEnv` for execution; sigHash is computed at the harness
layer (reth) via alloy's `TxEip2930::signature_hash`,
`TxEip1559::signature_hash`, `TxEip4844::signature_hash`. The alloy
implementations follow the canonical 8/9/11 field structure. ✓ via
harness.

## Cross-reference table

### Field counts

| Type | Spec | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|---|
| Type-1 | 8 | 8 | 8 | 8 | 8 | 8 | 8 |
| Type-2 | 9 | 9 | 9 | 9 | 9 | 9 | 9 |
| Type-3 | 11 | 11 | 11 | 11 | 11 | 11 | 11 |

### Type-byte placement

All six emit `type_byte || RLP(fields)` (byte outside list), not
`RLP([type_byte, ...fields])` (byte as list element). Same as #119
finding for type-4. ✓ H4.

### Signature components excluded

All six exclude `(y_parity, r, s)` / `(V, R, S)` from the sigHash
preimage. ✓ H5.

## Type-3 specific: `blob_versioned_hashes` encoding

Each versioned hash is exactly 32 bytes. The list is encoded as
RLP list of 32-byte strings. All six emit:

```
RLP([0xa0||hash1, 0xa0||hash2, ...]) → 0xfXX || (0xa0 || 32B) || (0xa0 || 32B) || ...
```

Where `0xa0 = 0x80 + 32` is the RLP prefix for 32-byte string.

For empty `blob_versioned_hashes`: encoded as `0xc0` (empty list).
A type-3 tx with empty blob list should be tx-pool rejected (no
blobs = no point in type-3) but the encoding is still valid.

## Cross-class with #117 (transaction trie RLP encoding)

The sigHash computation differs from the trie encoding:
- **Trie encoding** (#117): includes `(y_parity, r, s)` as the last
  3 fields → 11/12/14/13 fields for type-1/2/3/4.
- **sigHash** (this audit + #119): excludes signature components
  → 8/9/11/10 fields for type-1/2/3/4.

The same field list (chainId, nonce, ...) appears in both, with the
sigHash stopping just before the signature. All six maintain this
relationship correctly.

## Cross-cuts with #110, #111 (signature validation)

Once sigHash is computed, ECDSA recovery uses:
- Low-s rule (#110): all six enforce `s ≤ secp256k1n/2`.
- y_parity ∈ {0, 1} (#111): all six reject `y_parity > 1`.

These checks happen at the recovery step, not at sigHash computation.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — sign and recover roundtrip per type).** For
  each type ∈ {1, 2, 3}, sign a tx with a known key, recover sender
  via each client. All six should agree on the recovered address.

- **T1.2 (priority — sigHash byte-equality across clients per type).**
  For a fixed tx of each type, dump sigHash from each of the six
  clients. Expect byte-identical 32-byte hashes.

### T2 — Adversarial probes

- **T2.1 (type-3 with 9 blobs at Prague).** Cross-cut with #125
  (max blobs). Sign and verify recovery works at the new max.

- **T2.2 (type-3 with empty blob_versioned_hashes).** Edge case;
  sigHash should still compute deterministically.

- **T2.3 (type-1/2/3 with empty access_list).** Same as #117 audit.

- **T2.4 (type-3 with very long access_list and blob list combined).**
  RLP overflow probe.

### T3 — Cross-fork sigHash consistency

- **T3.1 (priority — same tx submitted at Cancun vs Prague).** A
  type-3 tx with chain_id, nonce, etc. at Cancun timestamp produces
  sigHash X. The same tx at Prague timestamp produces the SAME
  sigHash (since the field list doesn't depend on fork). All six
  should preserve sigHash across fork boundary for the same tx.

## Adjacent consensus-critical paths flagged

1. **Legacy tx sigHash with EIP-155** — different preimage:
   `RLP([nonce, gasPrice, gasLimit, to, value, data, chainId, 0, 0])`
   without type byte. All six should be uniform. Worth a brief
   verification audit if not yet covered.

2. **secp256k1 curve-arithmetic edge cases** — independent of
   sigHash, affects recovery.

3. **Tx-pool sigHash caching** — each client caches sender per
   txhash. Divergent caching would only affect performance, not
   consensus.

## Priority fuzz targets

1. **T1.2 (cross-client byte-equality for each type)** — strongest
   verification. Reachability A.

2. **T1.1 (sign-recover roundtrip)** — end-to-end including ECDSA.

3. **T2.1 (type-3 with 9 blobs)** — Prague-specific cross-cut with
   #125.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement type-1,
type-2, type-3 sigHash uniformly:

- Field counts: 8/9/11 matching EIP-2930/EIP-1559/EIP-4844 spec.
- Field order matches spec across all six.
- Type byte (0x01/0x02/0x03) prepended outside the RLP list.
- Signature components excluded.

Combined with **#119 (type-4 + auth sigHash)** and the legacy
EIP-155 sigHash (which is the original Ethereum signing form), this
**closes the EIP-2718 sigHash audit family** for all transaction
types.

**Cross-class observation**: No divergence found in the sigHash
audit family (#119 + #126 + future legacy). This is in stark
contrast to the header-field-fork-gating audit class (#108 / #121 /
#122 — 3 of 4 fields showed divergences). The sigHash subsystem is
mature and well-tested across all clients because:
1. ECDSA signature validation has been part of Ethereum since
   inception.
2. EIP-2718 / EIP-155 explicitly specify the preimage construction.
3. Test vectors are widely shared.

In contrast, fork-gated header field validation requires per-fork
implementation choices, and gaps emerge as new fields are added late
in EIP cycles.

No code changes warranted. Priority fuzz targets T1.1, T1.2 close
the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Legacy tx sigHash with EIP-155** — different preimage form;
   well-established, likely uniform.
2. **secp256k1 curve-arithmetic edge cases**.
3. **Tx-pool blob admission cap at Prague** — proposer-side issue.
4. **Blob KZG commitment count check** — sidecar validation.
5. **Block size limit at Osaka** (out of Prague scope).

## Recommendations (out of scope)

1. **EF state-test coverage**: T1.2 (cross-client sigHash byte-
   equality) for each type as ongoing regression test. The current
   suite probably has roundtrip tests but explicit byte-equality
   tests catch encoding-level subtle bugs.

2. **Spec consolidation (EIP-2718)**: re-emphasize the type-byte
   placement is **outside** the RLP list. Currently mostly inferred
   from per-EIP wording.

3. **Cross-client sigHash fuzzer**: T1.2 + T2.x as generative tests
   for ongoing regression coverage.
