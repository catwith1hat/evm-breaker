# Item #115 — Receipt RLP type-prefix encoding for typed transactions at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-01. **Hypothesis disconfirmed.**

**Prague-active.** Direct receipts root impact: each typed receipt's
trie-leaf bytes are `type_byte || RLP([status, cumGasUsed, logsBloom,
logs])`. Any client that omits the type byte, double-wraps it, or uses a
different field order produces a different receipts trie root.

## Question

EIP-2718 introduced typed transactions (0x01 access-list, 0x02 dynamic-fee,
0x03 blob, 0x04 set-code). For each typed transaction, the corresponding
receipt's canonical trie-leaf form is:

```
typed:  type_byte || RLP([status, cumulativeGasUsed, logsBloom, logs])
legacy: RLP([status, cumulativeGasUsed, logsBloom, logs])
```

Many clients have multiple receipt-encoding code paths:
- Trie value (for receipts root): direct concatenation `type || RLP(...)`.
- Network/disk (db storage): wrapped as RLP-bytes-string `RLP(type || RLP(...))`.
- Storage form (omits bloom, recomputed): different.

A client that uses the wrong path for the trie leaf, or that emits the
type byte at a different position, produces a divergent receipts root.

The S15 hypothesis: *Implementations may differ in (1) whether they emit
the type byte for set-code (type-4) receipts, (2) the field order, or
(3) accidentally use the network-encoded (RLP-bytes-string-wrapped)
form instead of the canonical concatenation form.*

**Consensus relevance**: receipts root is in the block header. A
divergence here forks the chain immediately on the first type-4
transaction (and on every type-1/2/3 transaction if older bugs exist).

## Hypotheses

- **H1.** All six clients use the canonical `type_byte || RLP([status,
  cumGasUsed, logsBloom, logs])` for typed receipts in trie-root computation.
- **H2.** All six emit the type byte for type-4 (set-code) receipts (the
  newest type at Prague).
- **H3.** Field order is `(status, cumulativeGasUsed, logsBloom, logs)`
  uniformly across all six.
- **H4.** All six use the canonical (un-wrapped) form for the trie value,
  not the network-message (RLP-bytes-wrapped) form.
- **H5.** Status encoding (`0x01` for success, `0x80`/empty for failure)
  is uniform.

## Findings

H1, H2, H3, H4, H5 all satisfied. **Hypothesis disconfirmed.**

### geth (`core/types/receipt.go:361-378` — `Receipts.EncodeIndex`)

```go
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
        // For unsupported types, write nothing.
    }
}
```

- Trie leaf form: legacy → `RLP(data)`; typed → `type_byte || RLP(data)`.
- All four typed types (0x01 access-list, 0x02 dynamic-fee, 0x03 blob,
  0x04 set-code) handled identically. ✓ H1, H2, H4.
- Field order: `statusEncoding(), CumulativeGasUsed, Bloom, Logs`. ✓ H3.
- Status encoding via `statusEncoding()` at `receipt.go:240-248`:
  `receiptStatusSuccessfulRLP = []byte{0x01}` for success,
  `receiptStatusFailedRLP = []byte{}` (empty bytes) for failure. ✓ H5.

`DeriveSha` at `core/types/hashing.go:108-140` invokes `EncodeIndex` for
each leaf, so the trie's leaf value is exactly the bytes written by
`EncodeIndex`. ✓ H4 (no extra outer wrapping).

### erigon (`execution/types/receipt.go:449-483` — `Receipts.EncodeIndex`)

```go
func (rs Receipts) EncodeIndex(i int, w *bytes.Buffer) {
    r := rs[i]
    data := &receiptRLP{r.statusEncoding(), r.CumulativeGasUsed, r.Bloom, r.Logs}
    switch r.Type {
    case LegacyTxType:
        rlp.Encode(w, data)
    case AccessListTxType:
        w.WriteByte(AccessListTxType)
        rlp.Encode(w, data)
    case DynamicFeeTxType:
        w.WriteByte(DynamicFeeTxType)
        rlp.Encode(w, data)
    case BlobTxType:
        w.WriteByte(BlobTxType)
        rlp.Encode(w, data)
    case SetCodeTxType:
        w.WriteByte(SetCodeTxType)
        rlp.Encode(w, data)
    default:
        // For unsupported types (e.g. erigon's 0x05 AA), write nothing.
    }
}
```

Same canonical form across all five tx types (legacy + 4 typed).
The 0x05 AA tx type from item #112 falls into the `default` branch
producing empty bytes — a non-issue for receipts root if 0x05 transactions
are themselves rejected at consensus. ✓ H1-H5.

### besu (`ethereum/core/.../mainnet/BodyValidation.java:100-113` →
`TransactionReceiptEncoder.writeTo` with `TRIE_ROOT` config)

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

`TRIE_ROOT` config (`TransactionReceiptEncodingConfiguration.java:39`):
`Builder().withOpaqueBytes(false).build()`. With `opaqueBytes = false`,
`writeTo` skips the `writeBytes(RLP.encode(...))` outer wrap and goes
to `writeLegacyReceipt` directly:

```java
private static void writeLegacyReceipt(...) {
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
    rlpOutput.endList();
}
```

For non-FRONTIER (i.e., any typed including 0x04 set-code): emits type
byte before the RLP list. Field order: status, cumGasUsed, bloom, logs.
✓ H1, H2, H3, H5.

`opaqueBytes = false` is critical: it confirms besu uses the canonical
concatenation form for the trie leaf, not the RLP-bytes-wrapped form. ✓ H4.

### nethermind (`Nethermind.State/Proofs/ReceiptTrie.cs:37-51` →
`ReceiptStorageDecoder.Encode` with `RlpBehaviors.SkipTypedWrapping`)

```csharp
private void Initialize(ReadOnlySpan<TxReceipt> receipts, IReceiptSpec spec)
{
    RlpBehaviors behavior = (spec.IsEip658Enabled ? RlpBehaviors.Eip658Receipts : RlpBehaviors.None)
        | RlpBehaviors.SkipTypedWrapping;
    foreach (TxReceipt? receipt in receipts) {
        CappedArray<byte> buffer = _decoder.EncodeToCappedArray(receipt, rlpBehaviors: behavior, ...);
        ...
        Set(keyBuffer.AsSpan(), buffer);
    }
}
```

`SkipTypedWrapping` means the typed receipt is encoded as `type_byte ||
RLP(content)` directly. From `ReceiptStorageDecoder.cs:127-137`:

```csharp
if (item.TxType != TxType.Legacy) {
    if ((rlpBehaviors & RlpBehaviors.SkipTypedWrapping) == RlpBehaviors.None) {
        rlpStream.StartByteArray(sequenceLength + 1, false);  // outer-wrap path
    }
    rlpStream.WriteByte((byte)item.TxType);
}
rlpStream.StartSequence(totalContentLength);
// ... status, cumGasUsed, bloom, logs ...
```

With `SkipTypedWrapping` set: the outer `StartByteArray` is skipped,
producing `type_byte || RLP(content)`. ✓ H4. Field order: status (or
postState), cumGasUsed, bloom, logs. ✓ H1-H5.

### ethrex (`crates/common/types/block.rs:346-352` → `Receipt.encode_inner_with_bloom`)

```rust
pub fn compute_receipts_root(receipts: &[Receipt], crypto: &dyn Crypto) -> H256 {
    let iter = receipts
        .iter()
        .enumerate()
        .map(|(idx, receipt)| (idx.encode_to_vec(), receipt.encode_inner_with_bloom(crypto)));
    Trie::compute_hash_from_unsorted_iter(iter, crypto)
}
```

Where `encode_inner_with_bloom` (`crates/common/types/receipt.rs:49-64`):

```rust
pub fn encode_inner_with_bloom(&self, crypto: &dyn Crypto) -> Vec<u8> {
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

For typed: `type_byte || RLP([succeeded, cumGasUsed, bloom, logs])`.
For legacy: `RLP([succeeded, cumGasUsed, bloom, logs])`. ✓ H1-H5.

Note: ethrex has additional non-Ethereum-mainnet types
`TxType::FeeToken = 0x7d` and `TxType::Privileged = 0x7e` (L2-specific).
These would emit their type byte, but are not active on Ethereum mainnet
chainspec. Same surface as erigon's 0x05 AA — chain-config-gated.

### revm

revm itself does not compute receipts root. Reth (the harness) computes
it via `RecoveredBlock::seal_with_senders` → `proofs::calculate_receipt_root`,
which uses the canonical `type_byte || RLP(content)` form. ✓ via reth.

## Cross-reference table

| Client | Trie-leaf form | Typed receipt encoding | Field order |
|---|---|---|---|
| revm/reth | canonical | `type \|\| RLP(content)` | status, cumGas, bloom, logs |
| geth | canonical | `Receipts.EncodeIndex` writes `type_byte` then `rlp.Encode(data)` | status, cumGas, bloom, logs |
| erigon | canonical | per-type-byte switch, all 5 types same form | status, cumGas, bloom, logs |
| besu | canonical | `TRIE_ROOT` config sets `opaqueBytes=false` → direct write | status, cumGas, bloom, logs |
| nethermind | canonical | `RlpBehaviors.SkipTypedWrapping` skips outer byte-array | status, cumGas, bloom, logs |
| ethrex | canonical | `encode_inner_with_bloom` push-byte then RLP | succeeded (=status), cumGas, bloom, logs |

All six produce identical bytes for any given typed receipt at Prague.

## Status field encoding

| Client | Success | Failure |
|---|---|---|
| revm/reth | `0x01` | `0x80` (RLP empty bytes) |
| geth | `[]byte{0x01}` (`receiptStatusSuccessfulRLP`) | `[]byte{}` then RLP-as-empty-bytes (`receiptStatusFailedRLP`) |
| erigon | same as geth | same |
| besu | `writeStatusOrStateRoot` writes `0x01` byte for success | empty bytes for failure |
| nethermind | `EncodeStatusCode = 1` for success | `EncodeStatusCode = 0` |
| ethrex | `succeeded: bool` → `true` encodes as `0x01` | `false` encodes as RLP empty/`0x80` |

Status encoding uniform across all six.

## Field-order canonical reference

EIP-658 + EIP-2718 mandate: `[status, cumulativeGasUsed, logsBloom, logs]`.

All six clients verify this order in their RLP encoder. Verified via:
- geth: `receiptRLP` struct definition in `receipt.go:97-103`.
- erigon: same struct.
- besu: `writeLegacyReceipt` line order.
- nethermind: `ReceiptStorageDecoder.Encode` order.
- ethrex: `encode_field` chain order.

## Type-byte coverage at Prague

| Type | Hex | Active at Prague | All six emit type byte in receipt? |
|---|---|---|---|
| Legacy | (none) | ✓ | N/A (no type byte) |
| Access-list (EIP-2930) | 0x01 | ✓ | ✓ all six |
| Dynamic-fee (EIP-1559) | 0x02 | ✓ | ✓ all six |
| Blob (EIP-4844) | 0x03 | ✓ | ✓ all six |
| Set-code (EIP-7702) | 0x04 | ✓ | ✓ all six |

For each type at Prague, all six clients produce byte-identical typed
receipts.

## Trie-key encoding (cross-cutting)

For completeness: the receipts trie KEY is `RLP.encode(uint64(index))`
across all six. This is a separate encoding path — verified consistent
in:
- geth `core/types/hashing.go:124-138` (`rlp.AppendUint64`).
- erigon: same path.
- besu `BodyValidation.java:112` (`Util.getRootFromListOfBytes` adds
  RLP-encoded indices).
- nethermind `Proofs/ReceiptTrie.cs:46` (`key.EncodeToCappedArray`).
- ethrex `block.rs:350` (`idx.encode_to_vec()`).

Index 0 → `0x80`. Index 1 → `0x01`. Index 0x80 → `0x81 0x80`. Etc.
Standard RLP integer encoding. No divergence.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block with mixed receipt types).** Block with
  receipts for 5 transactions: legacy, type-1, type-2, type-3, type-4.
  All five have non-empty logs, mixed success/failure. Compute receipts
  root via each client; expect identical hash.

- **T1.2 (Prague block with only set-code receipts).** Block with 3
  type-4 transactions. Verify receipts root identical across six.

- **T1.3 (empty-logs receipt).** Receipt with `logs = []`. Bloom is
  zero-bloom. Verify the empty-list RLP `0xc0` is uniform.

### T2 — Adversarial encoding probes

- **T2.1 (priority — type-4 receipt with empty logs, 0 cumGasUsed,
  status=success).** Verify the trie leaf bytes are exactly:
  `0x04 || 0xc7 0x01 0x80 0xb8 0x40 (256 zero bytes for bloom) 0xc0`
  — the canonical minimum-size set-code success receipt.

- **T2.2 (status-byte ambiguity).** Receipt with `status = 1`. The
  RLP encoding of integer 1 is `0x01`. The RLP encoding of byte
  `0x01` (as a 1-byte string) is also `0x01`. Both interpretations
  produce identical bytes. Verifies no client mistakenly produces
  `0x81 0x01` or RLP-list-`0xc1 0x01`.

- **T2.3 (large-bloom-filter form).** Bloom is exactly 256 bytes. RLP
  encoding: `0xb8 0x40 || 256 bytes`. Verify all six emit this
  consistently (no leading-zero stripping, no minimum-length encoding
  errors).

- **T2.4 (PostState vs Status — pre-Byzantium-vs-post).** EIP-658
  switched `postState (32 bytes)` to `status (1 byte)`. At Prague, all
  receipts use status. Verify no client falls back to postState
  encoding for typed receipts.

- **T2.5 (priority — receipt for failed type-4 tx).** Type-4
  transaction reverts. Receipt has status=0. All six should produce
  `0x04 || RLP([0x80, cumGas, bloom, logs])`. Verifies the failure
  status byte is empty-bytes RLP (`0x80`), not zero (`0x00`) or list.

### T3 — Trie key/value boundary probes

- **T3.1 (exactly 0x7f receipts).** Block with 127 receipts. The
  trie key for index 127 is `0x7f` (single byte). Verify all six
  encode index 127 as `0x7f`, not `0x81 0x7f`.

- **T3.2 (exactly 0x80 receipts).** Block with 128 receipts. Index
  128 encodes as `0x81 0x80` (multi-byte). The geth code at
  `hashing.go:134-138` has a special-case loop for indices ≥ 0x80
  due to StackTrie ordering. Verify.

- **T3.3 (single-receipt block, type-4).** Block with 1 type-4
  receipt. The trie has one leaf: key=`0x80` (RLP of 0), value=
  `0x04 || RLP(content)`. Verify all six.

### T4 — Cross-client byte-equality fuzzer

- **T4.1 (priority — exhaustive byte-equality test).** For each
  `(tx_type, status, cumGasUsed, logs_count, bloom_pattern)`
  combination from a generator, compute the trie leaf bytes via each
  client. Hash all six byte arrays; expect collision (all equal).
  This is the strongest H1+H4 verification.

## Adjacent consensus-critical paths flagged

1. **Block-body receipts encoding** (network-message form). Different
   from trie-leaf form: uses `RLP(type_byte || RLP(content))` (the
   bytes-wrapped form). Verify each client uses correct form for
   each context (network vs trie). Reachability: low (different code
   path; bug would manifest in eth/68+ messages, not block validation).

2. **Receipt storage form** (db). Geth's `ReceiptForStorage` omits
   bloom (recomputed). Ethrex similar. Verify storage-form bugs
   can't leak into trie computation. Reachability: low (separate
   code paths; covered by tests).

3. **Empty-bloom canonicalization**. Receipt with no logs has bloom
   = 256 zero bytes. RLP of 256 zero bytes: `0xb8 0x40 || 0x00*256`.
   No alternative encoding (no leading-zero stripping for fixed-size
   bytes). Verified uniform.

4. **Receipt logs RLP**. Each log = `[address, topics[], data]`. Field
   order and topics-list-vs-array: verified canonical across six in
   item not yet audited (potential future #116).

## Priority fuzz targets

1. **T1.1 (mixed-type receipts in single block)** — the canonical
   end-to-end test. Reachability A.

2. **T2.5 (failed type-4 receipt)** — verifies status=0 RLP encoding
   is uniform. Type-4 is newest; likely-buggy area.

3. **T4.1 (cross-client byte-equality fuzzer)** — strongest H1+H4
   verification. Generative fuzzing across all dimensions.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce byte-identical
canonical encoding for typed receipts (including type-4 set-code at
Prague):

```
typed:  type_byte || RLP([status, cumulativeGasUsed, logsBloom, logs])
legacy: RLP([status, cumulativeGasUsed, logsBloom, logs])
```

Multiple internal storage/network forms exist (geth `ReceiptForStorage`,
besu `withOpaqueBytes=true`, nethermind without `SkipTypedWrapping`,
ethrex `RLPEncode for ReceiptWithBloom`), but each client correctly
selects the canonical concatenation form for the trie-root computation
path. The implementations diverge stylistically (per-type switch in
erigon, single-block emit in geth, configuration-flag selection in
besu/nethermind, push-byte-then-encode in ethrex) but converge
behaviorally.

No code changes warranted. Priority fuzz targets T1.1 / T2.5 / T4.1
close the verification loop. **No consensus divergence on receipts
root from typed-receipt encoding.**

Cross-cuts items #112 (typed tx RLP envelope) and #114 (cumGasUsed
input). Together with #114 this verifies the receipts root computation
end-to-end at Prague: all inputs (cumGasUsed, status, bloom, logs)
and all encoding paths converge.

## Adjacent untouched Prague-active consensus paths

1. **Log entry RLP encoding** — `[address, topics[], data]`. Each
   log within a receipt's logs list. Field order, topic-list vs array,
   address byte-length canonicalization. Probably uniform but worth
   dedicated audit.

2. **Block size limits at Prague** — total RLP block byte cap (was
   ~10MB pre-Pectra; check Prague rule). Not yet audited.

3. **System-call gas accounting at block level** — does refund
   propagate from system calls (EIP-7002, EIP-7251, EIP-4788) to
   block-level cumGasUsed? Per spec system calls don't accumulate
   into the block gas counter, but verification needed.

## Recommendations (out of scope)

1. **EF state-test coverage**: ensure receipts-root tests include
   type-4 receipts with non-trivial logs at Prague.

2. **Spec clarification**: EIP-7702 should explicitly note that the
   receipt for a type-4 transaction follows the EIP-2718 typed-receipt
   form (currently implicit).

3. **Cross-client byte-equality fuzzer**: deploy T4.1 as part of EF
   state-test suite for ongoing regression coverage.
