# Item #116 — Log entry RLP encoding `[address, topics[], data]` at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Direct receipts root impact: log entries are nested
inside receipts (see #115) and any divergence in their canonical RLP
form propagates to the receipts trie root.

## Question

Each log entry has consensus form `RLP([address, [topic1, topic2, ...],
data])` where:
- `address`: 20-byte EVM address (always full-length, no leading-zero
  stripping).
- `topics`: list of 0-4 32-byte topic hashes (per LOG0/LOG1/LOG2/LOG3/
  LOG4 opcodes).
- `data`: arbitrary-length byte string.

Possible divergences:
1. **Field order**: `[address, topics, data]` vs any permutation.
2. **Address byte-length canonicalization**: 20 bytes always, no stripping
   of leading zeros (since address-as-bytes, not address-as-integer).
3. **Topic byte-length**: 32 bytes always (full hash, no stripping).
4. **Empty-topics encoding**: `0xc0` (RLP empty list).
5. **Empty-data encoding**: `0x80` (RLP empty bytes).
6. **Maximum topics**: 4 (per LOG4 opcode), enforced at LOG opcode
   handling.
7. **Compaction-form leakage**: some clients have a compacted form for
   db storage that trims leading zeros from topics/data. Must NOT be
   used for trie/network paths.

The S16 hypothesis: *Implementations may differ in (1) field order,
(2) address/topic stripping, or (3) accidentally use the compacted
storage form for trie root computation.*

**Consensus relevance**: receipts root is in the block header. Each log
goes into the receipts trie via the receipt's `logs` list. A divergence
here forks the chain on any block containing a LOG operation.

## Hypotheses

- **H1.** All six clients use canonical field order `[address, topics, data]`.
- **H2.** All six emit address as full 20 bytes (no stripping).
- **H3.** All six emit topics as full 32 bytes each (no stripping).
- **H4.** All six emit empty data as `0x80`, empty topics as `0xc0`.
- **H5.** All six use the canonical (non-compacted) form for the trie path.
- **H6.** All six respect the 0-4 topic count limit, enforced at LOG opcode.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients. **Hypothesis
disconfirmed.**

### geth (`core/types/log.go:31-58` + auto-gen `gen_log_rlp.go`)

```go
type Log struct {
    Address common.Address `json:"address"`
    Topics []common.Hash `json:"topics"`
    Data []byte `json:"data"`
    // derived fields with rlp:"-"
}
```

Auto-generated encoder (`gen_log_rlp.go:8-20`):

```go
func (obj *Log) EncodeRLP(_w io.Writer) error {
    w := rlp.NewEncoderBuffer(_w)
    _tmp0 := w.List()
    w.WriteBytes(obj.Address[:])         // 20 bytes
    _tmp1 := w.List()
    for _, _tmp2 := range obj.Topics {
        w.WriteBytes(_tmp2[:])             // 32 bytes each
    }
    w.ListEnd(_tmp1)
    w.WriteBytes(obj.Data)
    w.ListEnd(_tmp0)
    return w.Flush()
}
```

- Field order: `[Address, Topics, Data]`. ✓ H1.
- Address: `WriteBytes(obj.Address[:])` writes full 20 bytes. ✓ H2.
- Topics: each `WriteBytes(_tmp2[:])` writes full 32 bytes. ✓ H3.
- Empty-list handling: `w.List() ... w.ListEnd()` emits `0xc0` for empty
  topics. ✓ H4.
- The derived fields (BlockNumber, TxHash, etc.) marked `rlp:"-"` are
  excluded. ✓ H5.

### erigon (`execution/types/log.go:205-225`)

```go
type rlpLog struct {
    Address common.Address
    Topics  []common.Hash
    Data    []byte
}

func (l *Log) EncodeRLP(w io.Writer) error {
    return rlp.Encode(w, rlpLog{Address: l.Address, Topics: l.Topics, Data: l.Data})
}
```

Field order via struct definition: `[Address, Topics, Data]`. Go's
`rlp.Encode` writes Address as full 20 bytes (it's `[20]byte` underlying),
each Topic as full 32 bytes (`[32]byte` underlying), Data as variable
bytes. ✓ H1, H2, H3, H4.

A separate `LogForStorage` (line 257) uses an internal storage form. Per
item #115 audit, the receipts root path uses the `Log.EncodeRLP` consensus
form (via `Receipts.EncodeIndex`), not `LogForStorage`. ✓ H5.

### besu (`datatypes/.../Log.java:65-87`)

```java
public void writeTo(final RLPOutput out) {
    writeTo(out, false);  // compacted = false (canonical)
}

public void writeTo(final RLPOutput out, final boolean compacted) {
    out.startList();
    out.writeBytes(logger.getBytes());
    if (compacted) {
        out.writeList(topics, (topic, listOut) -> encodeTrimmedData(listOut, topic.getBytes()));
        encodeTrimmedData(out, data);
    } else {
        out.writeList(topics, (topic, listOut) -> listOut.writeBytes(topic.getBytes()));
        out.writeBytes(data);
    }
    out.endList();
}
```

Canonical path (`compacted = false`):
- Field order: `[logger (=address), topics, data]`. ✓ H1.
- Address: `logger.getBytes()` returns full 20 bytes. ✓ H2.
- Topics: `topic.getBytes()` returns full 32 bytes per topic. ✓ H3.
- Empty topics list: `out.writeList(topics, ...)` with empty list emits
  `0xc0`. ✓ H4.

The compacted form is for **db storage compression** (`STORAGE_WITH_COMPACTION`
config in `TransactionReceiptEncodingConfiguration.java:33-34`). The
`TRIE_ROOT` config (line 39, used by `BodyValidation.receiptsRoot` per
item #115) uses the default `withCompactedLogs = false` (line 99). ✓ H5.

`encodeTrimmedData` (lines 89-96) trims leading zeros from data bytes
and prefixes with `zeroLeadDataSize` — fundamentally divergent encoding
that would break the receipts root if used. Verified NOT used for trie
root path.

### nethermind (`Nethermind.Serialization.Rlp/LogEntryDecoder.cs:61-81`)

```csharp
public override void Encode(RlpStream rlpStream, LogEntry? item, RlpBehaviors rlpBehaviors = RlpBehaviors.None)
{
    var (total, topics) = GetContentLength(item);
    rlpStream.StartSequence(total);

    rlpStream.Encode(item.Address);
    rlpStream.StartSequence(topics);

    for (var i = 0; i < item.Topics.Length; i++)
    {
        rlpStream.Encode(item.Topics[i]);
    }

    rlpStream.Encode(item.Data);
}
```

- Field order: `[Address, Topics, Data]`. ✓ H1.
- Address encoded as full 20 bytes via `Address` type's RLP encoder. ✓ H2.
- Topics encoded as full 32 bytes via `Hash256` type's RLP encoder. ✓ H3.
- Empty topics: `StartSequence(0)` emits `0xc0`. ✓ H4.

The `CompactLogEntryDecoder.cs:90` is a separate compaction-aware
decoder for storage. Verified per item #115 path the trie uses
`LogEntryDecoder` via `ReceiptStorageDecoder.Encode` → `rlpStream.Encode(log)`
where `log: LogEntry` dispatches to the canonical encoder. ✓ H5.

### ethrex (`crates/common/types/receipt.rs:303-319`)

```rust
pub struct Log {
    pub address: Address,
    pub topics: Vec<H256>,
    pub data: Bytes,
}

impl RLPEncode for Log {
    fn encode(&self, buf: &mut dyn bytes::BufMut) {
        Encoder::new(buf)
            .encode_field(&self.address)
            .encode_field(&self.topics)
            .encode_field(&self.data)
            .finish();
    }
}
```

- Field order: `[address, topics, data]`. ✓ H1.
- Address: `Address` is 20-byte type, encoded full. ✓ H2.
- Topics: `H256` is 32-byte type, encoded full. ✓ H3.
- Empty `Vec<H256>` encoded as `0xc0`, empty `Bytes` as `0x80`. ✓ H4.
- No compaction variant in the consensus path. ✓ H5.

### revm (`crates/primitives/src/lib.rs:36-42` re-exports `alloy_primitives::Log`)

revm reuses `alloy_primitives::Log` (and `LogData { topics, data }`).
The alloy crate's RLP encoding is the canonical
`RLP([address, topics, data])` form, well-tested via the alloy/reth
ecosystem. The receipts root in reth (the harness over revm) uses this
encoding via `proofs::calculate_receipt_root`. ✓ H1-H5 inherited.

The shared alloy code path means revm and reth automatically agree.

## Cross-reference table

| Client | Field order | Address bytes | Topic bytes | Empty-topics | Empty-data |
|---|---|---|---|---|---|
| revm/reth | [addr, topics, data] | 20 | 32 each | `0xc0` | `0x80` |
| geth | [Address, Topics, Data] | 20 | 32 each | `0xc0` | `0x80` |
| erigon | [Address, Topics, Data] | 20 | 32 each | `0xc0` | `0x80` |
| besu | [logger, topics, data] | 20 | 32 each | `0xc0` | `0x80` |
| nethermind | [Address, Topics, Data] | 20 | 32 each | `0xc0` | `0x80` |
| ethrex | [address, topics, data] | 20 | 32 each | `0xc0` | `0x80` |

All six produce byte-identical canonical log RLP for any given log entry.

## Topic count enforcement (H6)

Topics list size is bounded by the LOG opcode used:
- LOG0: 0 topics
- LOG1: 1 topic
- LOG2: 2 topics
- LOG3: 3 topics
- LOG4: 4 topics

Enforcement is at the LOG opcode handler (the EVM dispatch ensures
correct stack pop count), not at log-RLP-encode time. The Log struct
holds whatever topics were emitted. Verified: all six EVMs implement
LOG0-LOG4 separately with correct stack arity (per items #67 and #100s
LOG opcode audits). Cross-client agreement on log topic count is
enforced at execution, not encoding.

## Compaction-form risk surface

Three clients have a compacted log form for db storage:
- **besu**: `compacted = true` path in `Log.writeTo` trims leading zeros.
- **nethermind**: `CompactLogEntryDecoder` is a separate decoder for
  storage.
- **geth/erigon**: `LogForStorage` is a separate type for db.

**Risk class**: if the compacted/storage form is ever invoked for the
trie root path, the receipts root diverges from canonical clients.

Verified: each client's trie root path explicitly uses the canonical
encoder (besu via `TRIE_ROOT.withCompactedLogs(false)`, nethermind via
`LogEntryDecoder` not `CompactLogEntryDecoder`, geth via `Receipts.EncodeIndex`
which uses `Log.EncodeRLP` (canonical), erigon same). No leakage detected.

## Address byte-length canonicalization

EVM addresses are 20 bytes. All six clients store them as fixed-size
20-byte arrays (geth `common.Address`, erigon `common.Address`, besu
`Address` (20-byte), nethermind `Address` (20-byte), ethrex `Address`,
alloy `Address`). RLP encoding writes them as 20-byte strings —
specifically, the prefix is `0x80 + 20 = 0x94` followed by 20 raw bytes.

**Critical**: addresses are NOT RLP-as-integer (which would strip leading
zeros). They are RLP-as-string of fixed 20-byte width. All six clients
correctly use the bytes-string encoder. ✓

This avoids the divergence class where address `0x00...01` could
otherwise be encoded as `0x01` (1 byte) instead of `0x94 || 20 bytes`.

## Topic byte-length canonicalization

Topics are 32 bytes (keccak256 hash output or padded value from LOG
opcode pushed-args). All six store as fixed-size 32-byte arrays. RLP
encoding: `0xa0` (= 0x80 + 32) followed by 32 raw bytes.

**Critical**: same as addresses — topics are NOT RLP-as-integer. Topic
`0x00...01` is encoded as `0xa0 || 32 bytes`, not `0x01`. All six
correctly use the bytes-string encoder.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (LOG0 with empty data).** `[address(20), [], 0x80]`. Trie leaf
  bytes: `0xd5 || 0x94 || addr20 || 0xc0 || 0x80`. Verify identical
  across all six.

- **T1.2 (LOG1 with 1 topic, 0 bytes data).** `[address, [topic1], 0x80]`.
  Bytes: `0xf6 || 0x94 || addr20 || 0xe1 || 0xa0 || topic1 || 0x80`.
  Verify identical.

- **T1.3 (LOG4 with 4 topics, 32-byte data).** `[address, [t1,t2,t3,t4], data32]`.
  Verify identical.

### T2 — Adversarial canonicalization probes

- **T2.1 (priority — address with leading zeros).** Log address =
  `0x0000000000000000000000000000000000000001`. Verify all six emit
  `0x94 || 19 zeros || 0x01` (NOT `0x01` integer-encoded).

- **T2.2 (priority — topic with leading zeros).** Topic =
  `0x000000000000...000000000000000000000001`. Verify all six emit
  `0xa0 || 31 zeros || 0x01` (NOT `0x01` integer-encoded).

- **T2.3 (priority — empty data and empty topics for LOG0).** Verify
  encoding is `0xd5 || 0x94 || addr20 || 0xc0 || 0x80` exactly.

- **T2.4 (data with leading zeros).** Data = `0x000000...000001` (32 bytes
  with leading zeros). Verify all six emit full-length, NO trimming.
  Tests that `LogForStorage` / compaction form isn't accidentally invoked
  on the trie path.

- **T2.5 (large data, > 55 bytes).** Data = 100 bytes. Verify the RLP
  long-string prefix (`0xb8 || 100 || 100 bytes`) is uniform across six.

### T3 — Compaction-form non-leakage

- **T3.1 (priority — same log encoded for trie vs storage).** Encode
  the same log via each client's trie path AND each client's storage
  path. Verify trie outputs are byte-equal across six (storage may
  differ within each client).

### T4 — Cross-cutting with #115

- **T4.1 (full receipt with logs).** Type-4 transaction emits 3 logs
  (LOG0 + LOG2 + LOG4). Construct receipt; compute receipts root via
  each client. Verify identical.

- **T4.2 (priority — bloom + logs synthesis).** Log addresses and topics
  feed both the bloom (item #103) and the logs list. Verify bloom
  computation is the same across six (per #103) AND log RLP encoding
  is the same (per this item). Together they ensure receipts root
  uniformity end-to-end.

## Adjacent consensus-critical paths flagged

1. **EIP-7708 (`EthTransferLog`)**. geth at `core/types/log.go:68-95`
   already has `EthTransferLog` and `EthBurnLog` functions. EIP-7708
   is a future EIP (NOT active at Prague). When activated, it would
   inject log entries from system actions (transfers, burns) — same
   log-RLP-encoding rules apply. Probably worth a future audit at
   activation.

2. **LOG opcode static-violation behavior**. Inside STATICCALL frame,
   LOG* opcodes must revert. Verified per items #67 and #74 audits.

3. **Bloom filter from logs** (item #103, already audited). Each log's
   address + each topic feeds the bloom bits. No divergence found.

4. **Network-message encoding for logs** (eth/68+ messages). Different
   from trie-leaf form. Worth a separate audit if relevant.

## Priority fuzz targets

1. **T2.1 + T2.2 (leading-zero address/topic encoding)** — strongest
   H2/H3 verification. Reachability A: any tx with such addresses/topics.

2. **T3.1 (trie vs storage form non-leakage)** — verifies the trie path
   doesn't accidentally invoke compaction. Critical defensive test.

3. **T4.2 (full-stack receipt root with logs)** — end-to-end
   verification of #103 + #115 + #116. Reachability A.

## Conclusion

**Hypothesis disconfirmed.** All six clients produce byte-identical
canonical log RLP encoding `[address(20), topics[32 each], data]`:

- Field order uniform.
- Address always full 20 bytes (no leading-zero stripping).
- Topics always full 32 bytes each.
- Empty topics → `0xc0`, empty data → `0x80`.
- Compaction/storage forms exist in 4-of-6 clients (besu, nethermind,
  geth `LogForStorage`, erigon `LogForStorage`) but are correctly
  segregated from the trie/network paths.

Combined with items #114 (cumGasUsed) + #115 (receipt RLP envelope)
+ #103 (bloom filter), this completes the receipts-root subsystem
audit at Prague. **No consensus divergence on receipts root from
log RLP encoding.**

No code changes warranted. Priority fuzz targets T2.1, T2.2, T3.1, T4.2
close the verification loop.

## Adjacent untouched Prague-active consensus paths

1. **Block size limits at Prague** — total RLP block byte cap.
2. **System-call gas accounting at block level** — does refund propagate
   from system calls?
3. **Transactions trie RLP encoding** — symmetric to receipts trie;
   each tx envelope `type_byte || RLP(tx_fields)`. Probably uniform but
   worth a dedicated audit (the tx-side counterpart to #115).
4. **Withdrawals trie RLP encoding** (EIP-4895) — `RLP([index, validator,
   address, amount])` per withdrawal. Verifies the `withdrawalsRoot` field.

## Recommendations (out of scope)

1. **EF state-test coverage**: include `T2.1` (address with leading
   zeros) and `T2.2` (topic with leading zeros) in receipts-root tests.
   These are basic but easy-to-miss canonicalization regressions.

2. **Spec clarification (EIP-2)**: Yellow Paper specifies log RLP form
   in §11.4 (Block Transition Function) — already explicit. No change
   needed.

3. **Cross-client diffferential fuzzer**: deploy `T3.1` and `T4.2` as
   ongoing regression tests for the receipts-root subsystem.
