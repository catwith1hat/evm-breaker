---
status: final
impact: none
last_update: 2026-05-08
builds_on: [112, 114]
eips: [EIP-658, EIP-2718, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 115: Receipt RLP type-prefix encoding for typed transactions at Prague

## Summary

Each typed receipt's canonical trie-leaf form is:

```
typed:  type_byte || RLP([status, cumulativeGasUsed, logsBloom, logs])
legacy: RLP([status, cumulativeGasUsed, logsBloom, logs])
```

The receipts trie root is part of the block header. Any
client that omits the type byte, double-wraps it (uses the
network/byte-string-wrapped form instead of the
concatenation form), or uses a different field order
produces a different receipts trie root → consensus fork
on every typed transaction.

Several receipt-encoding contexts coexist in each codebase:

- **Trie-leaf form** (for receipts root): direct
  concatenation `type || RLP(...)`.
- **Network/disk form**: wrapped as RLP-bytes-string
  `RLP(type || RLP(...))`.
- **Storage form** (db): omits bloom, recomputed.

A bug that uses the wrong path for the trie leaf, or that
emits the type byte at a different position, would diverge
the receipts root.

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical trie-leaf encoding for typed
receipts (including type-4 set-code at Prague). Each client
selects the canonical concatenation form via a different
mechanism:

- **geth** `core/types/receipt.go:362-378` — `Receipts.EncodeIndex`
  writes `r.Type` byte then `rlp.Encode(data)` for typed.
  Direct concat. ✓
- **erigon** `execution/types/receipt.go:450-484` — same
  pattern, per-type `WriteByte(...)` then
  `rlp.Encode(data)` switch.
- **besu** `ethereum/core/.../mainnet/BodyValidation.java`
  → `TransactionReceiptEncoder.writeTo` with
  `TransactionReceiptEncodingConfiguration.TRIE_ROOT`.
  `TRIE_ROOT` = `withOpaqueBytes(false)` at `:39-40`,
  causing `writeLegacyReceipt` to emit `type_byte || RLP([
  status, cumGas, bloom, logs ])` directly (no outer byte-
  string wrap).
- **nethermind** `Nethermind.State/Proofs/ReceiptTrie.cs`
  uses `RlpBehaviors.SkipTypedWrapping`. Encoder at
  `ReceiptStorageDecoder.cs:122-130` skips the
  `StartByteArray` outer-wrap when this flag is set,
  producing `type_byte || RLP(content)`.
- **ethrex** `crates/common/types/receipt.rs:49-64` —
  `encode_inner_with_bloom` pushes `tx_type as u8` then
  RLP-encodes `(succeeded, cumulative_gas_used, bloom,
  logs)`.
- **revm/reth** — reth's
  `proofs::calculate_receipt_root` uses the canonical
  concatenation form.

Field order is uniform across all six:
`(status, cumulativeGasUsed, logsBloom, logs)`. Status
encoding: `0x01` for success, RLP-empty (`0x80` /
`[]byte{}`) for failure.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: all six
implementations are unchanged. Osaka introduces no change
to receipt encoding.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on receipts root from typed-receipt encoding.

This audit cross-cuts items #112 (typed tx RLP envelope)
and #114 (cumGasUsed input). Together they verify the
receipts root computation end-to-end at Prague: all inputs
(cumGasUsed, status, bloom, logs) and all encoding paths
converge.

## Question

For receipt RLP encoding at the Fusaka EL fork target
(Prague-active), do all six clients produce byte-identical
typed-receipt encodings? Specifically:

1. The canonical `type_byte || RLP([status, cumGasUsed,
   bloom, logs])` form for typed receipts in trie-leaf
   computation?
2. The type byte emitted for type-4 (EIP-7702 set-code)
   receipts (the newest type at Prague)?
3. Field order `(status, cumulativeGasUsed, logsBloom,
   logs)`?
4. The un-wrapped (concatenation) form for the trie value,
   not the network-message (RLP-bytes-wrapped) form?
5. Status encoding (`0x01` for success, RLP-empty for
   failure)?

## Hypotheses

- **H1.** All six clients use the canonical
  `type_byte || RLP([status, cumGasUsed, logsBloom, logs])`
  for typed receipts in trie-root computation.
- **H2.** All six emit the type byte for type-4 (set-code)
  receipts.
- **H3.** Field order is `(status, cumulativeGasUsed,
  logsBloom, logs)` uniformly across all six.
- **H4.** All six use the canonical (un-wrapped) form for
  the trie value, not the network-message
  (RLP-bytes-wrapped) form.
- **H5.** Status encoding (`0x01` for success, `0x80` /
  empty for failure) is uniform.

## Findings

H1, H2, H3, H4, H5 all satisfied. **Hypothesis disconfirmed.**

### geth

`go-ethereum/core/types/receipt.go:91-95, 362-378`:

```go
// receiptRLP is the consensus encoding of a receipt.
type receiptRLP struct {
    PostStateOrStatus []byte
    CumulativeGasUsed uint64
    Bloom             Bloom
    Logs              []*Log
}

// ...

// EncodeIndex encodes the i'th receipt to w.
func (rs Receipts) EncodeIndex(i int, w *bytes.Buffer) {
    r := rs[i]
    data := &receiptRLP{r.statusEncoding(), r.CumulativeGasUsed, r.Bloom, r.Logs}
    if r.Type == LegacyTxType {
        rlp.Encode(w, data)
        return
    }
    w.WriteByte(r.Type)
    switch r.Type {
    case AccessListTxType, DynamicFeeTxType, BlobTxType, SetCodeTxType:
        rlp.Encode(w, data)
    default:
        // For unsupported types, write nothing. Since this is for
        // DeriveSha, the error will be caught matching the derived hash
        // to the block.
    }
}
```

- Trie leaf form: legacy → `RLP(data)`; typed →
  `type_byte || RLP(data)`. ✓ H1, H4.
- All four typed types (`AccessListTxType` = 0x01,
  `DynamicFeeTxType` = 0x02, `BlobTxType` = 0x03,
  `SetCodeTxType` = 0x04) handled identically. ✓ H2.
- Field order: `statusEncoding(), CumulativeGasUsed, Bloom,
  Logs` (the `receiptRLP` struct's field order). ✓ H3.
- `receiptStatusSuccessfulRLP = []byte{0x01}` at line 39;
  `receiptStatusFailedRLP = []byte{}` at line 38. ✓ H5.

`DeriveSha` at `core/types/hashing.go:108-140` invokes
`EncodeIndex` for each leaf, so the trie's leaf value is
exactly the bytes written by `EncodeIndex`. ✓ H4 (no extra
outer wrapping).

### besu

`besu/ethereum/core/src/main/java/.../mainnet/BodyValidation.java:100-113`:

```java
public static Hash receiptsRoot(final List<TransactionReceipt> receipts) {
    final ArrayList<Bytes> bytesList = new ArrayList<>(receipts.size());
    receipts.forEach(receipt ->
        bytesList.add(RLP.encode(rlpOutput ->
            TransactionReceiptEncoder.writeTo(receipt, rlpOutput,
                TransactionReceiptEncodingConfiguration.TRIE_ROOT))));
    return Util.getRootFromListOfBytes(bytesList);
}
```

`TRIE_ROOT` configuration at
`TransactionReceiptEncodingConfiguration.java:39-40`:

```java
public static final TransactionReceiptEncodingConfiguration TRIE_ROOT =
    new Builder().withOpaqueBytes(false).build();
```

`withOpaqueBytes(false)` causes `writeTo` at
`TransactionReceiptEncoder.java:75-86` to skip the outer
byte-string wrap and call `writeLegacyReceipt` directly:

```java
if (shouldEncodeOpaqueBytes(receipt, options)) {
    rlpOutput.writeBytes(RLP.encode(out -> writeLegacyReceipt(receipt, out, options)));
    return;
}
writeLegacyReceipt(receipt, rlpOutput, options);
```

`writeLegacyReceipt` at `:103-121`:

```java
private static void writeLegacyReceipt(
    final TransactionReceipt receipt,
    final RLPOutput rlpOutput,
    final TransactionReceiptEncodingConfiguration options) {
    if (!receipt.getTransactionType().equals(TransactionType.FRONTIER)) {
        rlpOutput.writeByte(receipt.getTransactionType().getSerializedType());
    }
    rlpOutput.startList();
    writeStatusOrStateRoot(receipt, rlpOutput);
    rlpOutput.writeLongScalar(receipt.getCumulativeGasUsed());
    if (options.isWithBloomFilter()) {
        rlpOutput.writeBytes(receipt.getBloomFilter().getBytes());
    }
    writeLogs(receipt, rlpOutput, options);
    if (options.isWithRevertReason() && receipt.getRevertReason().isPresent()) {
        rlpOutput.writeBytes(receipt.getRevertReason().get());
    }
    rlpOutput.endList();
}
```

For non-FRONTIER (i.e., any typed including 0x04 set-code):
emits `type_byte || RLP-list-of-fields`. Field order:
status, cumGasUsed, bloom, logs. ✓ H1, H2, H3, H5.

`opaqueBytes = false` is critical: confirms besu uses the
canonical concatenation form for the trie leaf, not the
RLP-bytes-wrapped form. ✓ H4.

### erigon

`erigon/execution/types/receipt.go:450-484`:

```go
// EncodeIndex encodes the i'th receipt to w.
func (rs Receipts) EncodeIndex(i int, w *bytes.Buffer) {
    r := rs[i]
    data := &receiptRLP{r.statusEncoding(), r.CumulativeGasUsed, r.Bloom, r.Logs}
    switch r.Type {
    case LegacyTxType:
        if err := rlp.Encode(w, data); err != nil {
            panic(err)
        }
    case AccessListTxType:
        //nolint:errcheck
        w.WriteByte(AccessListTxType)
        if err := rlp.Encode(w, data); err != nil {
            panic(err)
        }
    case DynamicFeeTxType:
        w.WriteByte(DynamicFeeTxType)
        if err := rlp.Encode(w, data); err != nil {
            panic(err)
        }
    case BlobTxType:
        w.WriteByte(BlobTxType)
        if err := rlp.Encode(w, data); err != nil {
            panic(err)
        }
    case SetCodeTxType:
        w.WriteByte(SetCodeTxType)
        if err := rlp.Encode(w, data); err != nil {
            panic(err)
        }
    default:
        // For unsupported types, write nothing. Since this is for
        // DeriveSha, the error will be caught matching the derived hash
        // to the block.
    }
}
```

Same canonical form across all five tx types (legacy + 4
typed). The `0x05 AccountAbstractionTxType` from item #112
falls into the `default` branch producing empty bytes — a
non-issue for receipts root if 0x05 transactions are
themselves rejected at consensus (per item #112's
`AllowAA = false` default). ✓ H1-H5.

### revm

revm itself does not compute receipts root. reth (the
harness) computes it via the canonical
`type_byte || RLP(content)` form using alloy's receipt
encoder. ✓ via reth.

### ethrex

`ethrex/crates/common/types/receipt.rs:49-64`:

```rust
pub fn encode_inner_with_bloom(&self, crypto: &dyn Crypto) -> Vec<u8> {
    // Bloom is already 256 bytes, so we preallocate at least that much plus some,
    // to avoid multiple small allocations.
    let mut encode_buf = Vec::with_capacity(512);
    if self.tx_type != TxType::Legacy {
        encode_buf.push(self.tx_type as u8);
    }
    let bloom = bloom_from_logs(&self.logs, crypto);
    Encoder::new(&mut encode_buf)
        .encode_field(&self.succeeded)
        .encode_field(&self.cumulative_gas_used)
        .encode_field(&bloom)
        .encode_field(&self.logs)
        .finish();
    encode_buf
}
```

Called from `compute_receipts_root` at
`crates/common/types/block.rs:346-352`:

```rust
pub fn compute_receipts_root(receipts: &[Receipt], crypto: &dyn Crypto) -> H256 {
    let iter = receipts
        .iter()
        .enumerate()
        .map(|(idx, receipt)| (idx.encode_to_vec(), receipt.encode_inner_with_bloom(crypto)));
    Trie::compute_hash_from_unsorted_iter(iter, crypto)
}
```

For typed: `type_byte || RLP([succeeded, cumGasUsed, bloom,
logs])`. For legacy: `RLP([succeeded, cumGasUsed, bloom,
logs])`. Field order: succeeded (= status), cumGasUsed,
bloom, logs. ✓ H1-H5.

ethrex defines additional non-Ethereum-mainnet types
`TxType::FeeToken = 0x7d` and `TxType::Privileged = 0x7e`
(L2-specific, per item #112). Those would also emit their
type byte but are not active on Ethereum mainnet
chainspec.

### nethermind

`nethermind/src/Nethermind/Nethermind.State/Proofs/ReceiptTrie.cs:37-51`
uses `RlpBehaviors.SkipTypedWrapping`:

```csharp
private void Initialize(ReadOnlySpan<TxReceipt> receipts, IReceiptSpec spec)
{
    RlpBehaviors behavior = (spec.IsEip658Enabled ? RlpBehaviors.Eip658Receipts : RlpBehaviors.None)
        | RlpBehaviors.SkipTypedWrapping;
    foreach (TxReceipt? receipt in receipts) {
        CappedArray<byte> buffer = _decoder.EncodeToCappedArray(receipt, rlpBehaviors: behavior, ...);
        // ...
        Set(keyBuffer.AsSpan(), buffer);
    }
}
```

Encoder at
`Nethermind.Serialization.Rlp/ReceiptStorageDecoder.cs:115-140`:

```csharp
(int totalContentLength, int logsLength) = GetContentLength(item, rlpBehaviors);
int sequenceLength = Rlp.LengthOfSequence(totalContentLength);

bool isStorage = (rlpBehaviors & RlpBehaviors.Storage) != 0;
bool isEip658receipts = (rlpBehaviors & RlpBehaviors.Eip658Receipts) == RlpBehaviors.Eip658Receipts;

if (item.TxType != TxType.Legacy)
{
    if ((rlpBehaviors & RlpBehaviors.SkipTypedWrapping) == RlpBehaviors.None)
    {
        rlpStream.StartByteArray(sequenceLength + 1, false);
    }

    rlpStream.WriteByte((byte)item.TxType);
}

rlpStream.StartSequence(totalContentLength);
if (isEip658receipts)
{
    rlpStream.Encode(item.StatusCode);
}
else
{
    rlpStream.Encode(item.PostTransactionState);
}
// ...
```

With `SkipTypedWrapping` set: the outer `StartByteArray`
at line 126 is skipped, producing
`type_byte || RLP(content)`. ✓ H4.

Field order: status (or postState), cumGasUsed, bloom, logs.
✓ H1-H5.

## Cross-reference table

| Hypothesis                                                  | revm/reth                                | geth                                                              | erigon                                                                  | besu                                                                                              | nethermind                                                                                                | ethrex                                                                                              |
|-------------------------------------------------------------|-------------------------------------------|--------------------------------------------------------------------|-------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------|
| H1: canonical `type_byte \|\| RLP([status, cumGas, bloom, logs])` | ✓ alloy                                   | ✓ `Receipts.EncodeIndex` at `receipt.go:362-378`                    | ✓ per-type switch at `receipt.go:450-484`                                | ✓ `TRIE_ROOT` config + `writeLegacyReceipt`                                                        | ✓ `RlpBehaviors.SkipTypedWrapping` skips outer `StartByteArray`                                            | ✓ `encode_inner_with_bloom` push-byte then RLP                                                      |
| H2: type byte for type-4 set-code                            | ✓                                         | ✓ `SetCodeTxType` in switch at `:371`                               | ✓ `case SetCodeTxType` at `:474`                                          | ✓ via non-FRONTIER `getSerializedType`                                                              | ✓ via `(byte)item.TxType` at `:129`                                                                         | ✓ `encode_buf.push(self.tx_type as u8)` at `:54`                                                    |
| H3: field order (status, cumGas, bloom, logs)                | ✓                                         | ✓ `receiptRLP` struct order                                          | ✓ `receiptRLP` struct order                                                | ✓ `writeLegacyReceipt` line order                                                                   | ✓ encoder line order                                                                                        | ✓ `encode_field` chain order                                                                          |
| H4: canonical (un-wrapped) trie form, not bytes-wrapped       | ✓ canonical                               | ✓ `Receipts.EncodeIndex` writes directly to buffer                  | ✓ same                                                                   | ✓ `withOpaqueBytes(false)` for `TRIE_ROOT`                                                          | ✓ `SkipTypedWrapping` skips outer wrap                                                                       | ✓ direct `Vec<u8>` push                                                                              |
| H5: status `0x01` success / RLP-empty failure                 | ✓ alloy                                   | ✓ `receiptStatusSuccessfulRLP = [0x01]` / `Failed = []byte{}`       | ✓ same as geth                                                            | ✓ `writeStatusOrStateRoot`: writes 0x01 byte for success, empty for failure                          | ✓ `EncodeStatusCode = 1` success / `0` failure                                                              | ✓ `succeeded: bool` → `true` encodes as `0x01`                                                       |

### Type-byte coverage at Prague

| Type                       | Hex   | Active at Prague | All six emit type byte in receipt? |
|----------------------------|-------|------------------|-------------------------------------|
| Legacy                     | (none) | ✓                | N/A (no type byte)                  |
| Access-list (EIP-2930)     | 0x01  | ✓                | ✓ all six                           |
| Dynamic-fee (EIP-1559)     | 0x02  | ✓                | ✓ all six                           |
| Blob (EIP-4844)            | 0x03  | ✓                | ✓ all six                           |
| Set-code (EIP-7702)        | 0x04  | ✓                | ✓ all six                           |

### Status-field encoding summary

| Client       | Success                                              | Failure                                                         |
|--------------|-------------------------------------------------------|------------------------------------------------------------------|
| revm/reth    | `0x01`                                                | `0x80` (RLP empty bytes)                                          |
| geth         | `[]byte{0x01}` (`receiptStatusSuccessfulRLP`)          | `[]byte{}` then RLP-as-empty-bytes (`receiptStatusFailedRLP`)     |
| erigon       | same as geth                                          | same                                                              |
| besu         | `writeStatusOrStateRoot` writes `0x01` byte           | empty bytes                                                       |
| nethermind   | `EncodeStatusCode = 1`                                | `EncodeStatusCode = 0`                                            |
| ethrex       | `succeeded: true` encodes `0x01`                      | `succeeded: false` encodes RLP empty / `0x80`                     |

### Trie-key encoding

For completeness: the receipts trie KEY is
`RLP.encode(uint64(index))` across all six. Standard RLP
integer encoding (index 0 → `0x80`, index 1 → `0x01`,
index 0x80 → `0x81 0x80`, etc.). No divergence:

- geth `core/types/hashing.go:124-138` (`rlp.AppendUint64`).
- erigon: same.
- besu `BodyValidation.java:112` (`Util.getRootFromListOfBytes`
  RLP-encodes indices).
- nethermind `Proofs/ReceiptTrie.cs:46`
  (`key.EncodeToCappedArray`).
- ethrex `block.rs:350` (`idx.encode_to_vec()`).

## Empirical tests

### T1 — Mainline canonical

- **T1.1 (canonical Prague block with mixed receipt
  types).** Block with receipts for 5 transactions:
  legacy, type-1, type-2, type-3, type-4. All five have
  non-empty logs, mixed success/failure. Compute receipts
  root via each client; expect identical hash.
- **T1.2 (Prague block with only set-code receipts).**
  Block with 3 type-4 transactions. Verify receipts root
  identical across six.
- **T1.3 (empty-logs receipt).** Receipt with `logs = []`.
  Bloom is zero-bloom. Verify the empty-list RLP `0xc0`
  is uniform.

### T2 — Adversarial encoding probes

- **T2.1 (priority — type-4 receipt with empty logs, 0
  cumGasUsed, status=success).** Verify the trie leaf
  bytes are exactly:
  `0x04 || 0xc7 0x01 0x80 0xb8 0x40 (256 zero bytes for bloom) 0xc0`
  — the canonical minimum-size set-code success receipt.
- **T2.2 (status-byte ambiguity).** Receipt with
  `status = 1`. The RLP encoding of integer 1 is `0x01`.
  The RLP encoding of byte `0x01` (as a 1-byte string) is
  also `0x01`. Both interpretations produce identical
  bytes. Verifies no client mistakenly produces `0x81 0x01`
  or RLP-list-`0xc1 0x01`.
- **T2.3 (large-bloom-filter form).** Bloom is exactly 256
  bytes. RLP encoding: `0xb8 0x40 || 256 bytes`. Verify
  all six emit this consistently (no leading-zero
  stripping, no minimum-length encoding errors).
- **T2.4 (PostState vs Status — pre-Byzantium-vs-post).**
  EIP-658 switched `postState (32 bytes)` to
  `status (1 byte)`. At Prague, all receipts use status.
  Verify no client falls back to postState encoding for
  typed receipts.
- **T2.5 (priority — receipt for failed type-4 tx).**
  Type-4 transaction reverts. Receipt has status=0. All
  six should produce
  `0x04 || RLP([0x80, cumGas, bloom, logs])`. Verifies the
  failure status byte is empty-bytes RLP (`0x80`), not zero
  (`0x00`) or list.

### T3 — Trie key/value boundary probes

- **T3.1 (exactly 0x7f receipts).** Block with 127
  receipts. The trie key for index 127 is `0x7f` (single
  byte). Verify all six encode index 127 as `0x7f`, not
  `0x81 0x7f`.
- **T3.2 (exactly 0x80 receipts).** Block with 128
  receipts. Index 128 encodes as `0x81 0x80` (multi-byte).
  geth's `hashing.go:134-138` has a special-case loop for
  indices ≥ 0x80 due to StackTrie ordering.
- **T3.3 (single-receipt block, type-4).** Block with 1
  type-4 receipt. Trie has one leaf: key=`0x80` (RLP of
  0), value=`0x04 || RLP(content)`. Verify all six.

### T4 — Cross-client byte-equality fuzzer

- **T4.1 (priority — exhaustive byte-equality test).**
  For each `(tx_type, status, cumGasUsed, logs_count,
  bloom_pattern)` combination from a generator, compute
  the trie leaf bytes via each client. Hash all six byte
  arrays; expect collision (all equal). This is the
  strongest H1 + H4 verification.

### N1 — Negative controls

- **N1.1 (legacy receipts only).** All five typed clients
  emit `RLP([status, cumGas, bloom, logs])` with no type
  byte. Receipts root identical to a hypothetical
  pre-EIP-2718 client.
- **N1.2 (eth/68 receipts wire format).** Network-message
  form uses the byte-string-wrapped form
  (`RLP(type_byte || RLP(content))`). Different code path;
  not the trie-root path. Not the focus of this audit.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce
byte-identical canonical encoding for typed receipts
(including type-4 set-code at Prague):

```
typed:  type_byte || RLP([status, cumulativeGasUsed, logsBloom, logs])
legacy: RLP([status, cumulativeGasUsed, logsBloom, logs])
```

Multiple internal storage/network forms exist (geth's
`ReceiptForStorage`, besu's `withOpaqueBytes(true)`,
nethermind without `SkipTypedWrapping`, ethrex's
`RLPEncode for ReceiptWithBloom`), but each client
correctly selects the canonical concatenation form for the
trie-root computation path:

- geth: `Receipts.EncodeIndex` uses `WriteByte(r.Type)`
  followed by `rlp.Encode(data)` directly into the buffer.
- besu: `TRIE_ROOT = withOpaqueBytes(false)` selects the
  un-wrapped path.
- erigon: per-type switch with explicit
  `WriteByte(...)` then `rlp.Encode(data)`.
- nethermind: `RlpBehaviors.SkipTypedWrapping` flag
  bypasses the outer `StartByteArray`.
- ethrex: `encode_inner_with_bloom` pushes the type byte
  then RLP-encodes the four fields.
- revm/reth: alloy's canonical implementation.

Field order is uniform: `(status, cumulativeGasUsed,
logsBloom, logs)`. Status encoding uniform: `0x01` success,
RLP-empty (`0x80`) failure.

The implementations diverge stylistically (per-type switch
in erigon, single-block emit in geth, configuration-flag
selection in besu/nethermind, push-byte-then-encode in
ethrex) but converge behaviorally.

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to receipt encoding.

No code changes warranted. No reachable divergence on
receipts root from typed-receipt encoding.

Cross-cuts items #112 (typed tx RLP envelope) and #114
(cumGasUsed input). Together with #114 this verifies the
receipts root computation end-to-end at Prague: all inputs
(cumGasUsed, status, bloom, logs) and all encoding paths
converge.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: ensure receipts-root tests
   include type-4 receipts with non-trivial logs at
   Prague.
2. **Spec clarification**: EIP-7702 should explicitly note
   that the receipt for a type-4 transaction follows the
   EIP-2718 typed-receipt form (currently implicit).
3. **Cross-client byte-equality fuzzer**: deploy T4.1 as
   part of EF state-test suite for ongoing regression
   coverage.

### Adjacent untouched Prague-active consensus paths

1. **Log entry RLP encoding** — `[address, topics[],
   data]`. Each log within a receipt's logs list. Field
   order, topic-list vs array, address byte-length
   canonicalization. Probably uniform but worth a
   dedicated audit.
2. **Block size limits at Prague** — total RLP block byte
   cap. Not yet audited.
3. **System-call gas accounting at block level** — does
   refund propagate from system calls (EIP-7002, EIP-7251,
   EIP-4788) to block-level cumGasUsed? Per spec system
   calls don't accumulate into the block gas counter, but
   verification needed.
4. **Block-body receipts encoding** (network-message form,
   `eth/68+`). Different from trie-leaf form: uses
   `RLP(type_byte || RLP(content))`. Verify each client
   uses the correct form for each context (network vs
   trie). Reachability low (different code path; bug would
   manifest in eth/68+ messages, not block validation).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_receipt_encoding.go`. The probe drives geth's
live `Receipts.EncodeIndex`, `types.CreateBloom`,
`types.DeriveSha`, `trie.NewStackTrie`, and `rlp.AppendUint64`
across all 5 receipt types and both status outcomes:

```
$ cd vendor/go-ethereum && go run \
    ../../items/115/probe/check_receipt_encoding.go

[H1, H4] EncodeIndex bytes match canonical re-impl across all types/statuses
  PASS  legacy/0x01/0x02/0x03/0x04 × success/failure
        (10 pairs, all byte-identical to canonical re-impl)

[H2] type byte at offset 0 for typed; legacy starts with RLP list prefix
  PASS  type-1..type-4 each have correct type byte at offset 0
  PASS  legacy first byte is 0xf9 (>= 0xc0 RLP list prefix)

[H3] field order: status, cumulativeGasUsed, bloom, logs
  PASS  RLP-decode succeeds; fields 0..3 are status, cumGas, bloom, logs

[H5] status: 0x01 success / RLP-empty (0x80) failure
  PASS  success → []byte{0x01}; failure → []byte{}; rlp([]byte{}) = [0x80]

[T2.1 priority] canonical minimum-size type-4 success receipt
  PASS  266 bytes: 04 f9 01 06 01 80 b9 01 00 (256 zero-bloom) c0
        — matches hand-computed expected exactly

[T1.1] DeriveSha receipts root for mixed-type block (5 receipts: legacy
       + access-list + dynamic-fee + blob + set-code, mixed status)
  PASS  root = 0xaad0f3e8…; canonical re-impl produces identical root

[T2.5 priority] failed type-4 receipt: status field = []byte{} (0x80)
  PASS  cumGas pass-through correct

[T3.3] trie key for index 0 = 0x80 (RLP of 0)
  PASS  rlp(0)=80, rlp(1)=01, rlp(127)=7f, rlp(128)=8180

[T2.3] bloom is exactly 256 bytes; RLP prefix b9 01 00 || 256 bytes
  PASS  len(Bloom)=256; rlp(zero-bloom) = 259 bytes starting with b9 01 00

Done. Checks: 35  Failures: 0
```

Notable structural witnesses:

  * **Byte-equality** of geth's `Receipts.EncodeIndex` vs an
    independent canonical re-implementation
    (`canonReceiptBytes`) across all 5 receipt types × both
    status outcomes (10 pairs, all match). This is the
    strongest H1 + H4 verification: any divergence in the
    inner struct order, the type-byte placement, or the
    inner-vs-outer RLP wrapping would break byte-equality.
  * **Minimum-size type-4 success receipt** (T2.1 priority)
    has a hand-computed canonical form (266 bytes:
    `04 f9 01 06 01 80 b9 01 00 (256 zero-bloom-bytes) c0`)
    that matches geth's output exactly. This locks in:
    - Type byte at offset 0 (`0x04`).
    - RLP list prefix `f9 01 06` (262-byte payload).
    - Status `0x01` (1-byte RLP integer).
    - cumGas `0x80` (RLP-empty for zero).
    - Bloom `b9 01 00 ...` (256-byte string with long prefix).
    - Empty logs `0xc0`.
  * **Receipts trie root cross-check** for a 5-receipt
    mixed-type block. Geth's `DeriveSha` produces the same
    root as a hand-rolled stack-trie population using the
    canonical re-impl bytes — empirically anchoring the
    end-to-end receipts-root computation.
  * **Trie key encoding boundaries** (T3.3): `rlp(0)=80`,
    `rlp(1)=01`, `rlp(127)=7f`, `rlp(128)=8180` — verified
    via `rlp.AppendUint64` matching the audit's expected
    values.
  * **Failed receipt status discrimination** (T2.5): an
    explicit verification that `status=0` produces
    `[]byte{}` (RLP `0x80`), not `0x00` or a list.

The probe drives live geth symbols: `types.Receipt`,
`types.Receipts.EncodeIndex`, `types.CreateBloom`,
`types.Log`, `types.Bloom`, `types.DeriveSha`,
`types.LegacyTxType`/`AccessListTxType`/`DynamicFeeTxType`/
`BlobTxType`/`SetCodeTxType`, `types.ReceiptStatusSuccessful`,
`trie.NewStackTrie`, `rlp.AppendUint64`, `rlp.EncodeToBytes`,
`rlp.DecodeBytes`. Drift in any of them at vendor bumps
breaks the probe. Status promoted to `final`.

Hypothesis-disconfirmed (uniform-strict across all six
clients) anchored on the geth side; the other five clients
are source-code-reviewed via the cross-reference table for
type-byte placement, field order, un-wrapped form, and
status encoding.
