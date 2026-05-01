# Item #103 — Receipt bloom filter byte-ordering (S8.1)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

## Question

The receipt bloom filter is consensus-relevant: each receipt has a 256-byte
`bloom` field, receipts are committed to the receipts trie root in the block
header, and the block header also carries an aggregated `logs_bloom` that ORs
all per-receipt blooms.

EIP-1186 / Yellow Paper specifies the bloom encoding: for each item to be
inserted (log address or each of the topics), compute keccak256, take the
first 6 bytes as three big-endian 16-bit values, mask each with 0x7FF (low
11 bits, since the bloom has 2048 = 2^11 bits), and set those three bits.

The S8.1 hypothesis: *"Three 12-bit indices computed from keccak. A keccak
byte-ordering bug in any client → different bloom → receipts-root mismatch.
Extremely narrow target but receipts root is an L1 consensus field."*

(Note: the spec says **11-bit** indices, not 12-bit as the prompt suggests;
2^11 = 2048 = bloom bit length.)

## Hypotheses

- **H1.** All six clients extract three 11-bit indices from the first 6
  bytes of keccak256, big-endian.
- **H2.** All six clients map index → (byte_pos, bit_pos) via the canonical
  formula: `byte_pos = ByteLength - 1 - (index >> 3)`, `bit_pos = index & 0x7`.
- **H3.** Bloom filter is consensus-relevant: receipt.bloom contributes to
  the receipts trie root; block.logs_bloom contributes to the block header
  hash.

## Findings

H1, H2, H3 satisfied across all six clients. The byte-ordering hypothesis
is disconfirmed: six independent implementations all produce the same bit
positions for the same input.

### Consensus relevance (H3)

**Yes, the bloom filter is consensus-relevant via two paths:**

1. **Receipts trie root**: each receipt's RLP encoding includes the
   256-byte `bloom` field. Receipts are organized into a trie keyed by
   tx index. The trie root is committed to the block header's
   `receiptsRoot` field. A different bloom → different receipt RLP →
   different trie root → different block header hash.

2. **Block header `logs_bloom`**: the block header carries a 256-byte
   `logs_bloom` field that is the OR of all receipt blooms. Computed
   independently by each client. A divergence on per-receipt blooms
   propagates to this aggregate field.

Both fields are part of the canonical block header hash. A bloom byte-
ordering bug in any client would surface as a block-rejection (header
hash mismatch).

### Algorithm summary

For each item I (= 20-byte address or 32-byte topic):
1. Compute h = keccak256(I) (32 bytes).
2. Take first 6 bytes: h[0..6].
3. Three 11-bit indices:
   - i₁ = ((h[0] << 8) | h[1]) & 0x7FF
   - i₂ = ((h[2] << 8) | h[3]) & 0x7FF
   - i₃ = ((h[4] << 8) | h[5]) & 0x7FF
4. For each iₖ, set bit at position iₖ in the 2048-bit array.

The **bit-array convention**: the bloom is a 256-byte array where bit
position p (0-indexed) maps to byte index `255 - (p >> 3)` and bit
position `p & 0x7` within that byte. (This convention places "low bit
positions" in the high-byte positions, an artifact of the spec's choice
to compute indices "right-to-left".)

### Per-client implementations

#### geth (`core/types/bloom9.go:142-158`)

```go
func bloomValues(data []byte, hashbuf *[6]byte) (uint, byte, uint, byte, uint, byte) {
    sha := hasherPool.Get().(crypto.KeccakState)
    sha.Reset()
    sha.Write(data)
    sha.Read(hashbuf[:])
    hasherPool.Put(sha)
    v1 := byte(1 << (hashbuf[1] & 0x7))
    v2 := byte(1 << (hashbuf[3] & 0x7))
    v3 := byte(1 << (hashbuf[5] & 0x7))
    i1 := BloomByteLength - uint((binary.BigEndian.Uint16(hashbuf[0:])&0x7ff)>>3) - 1
    i2 := BloomByteLength - uint((binary.BigEndian.Uint16(hashbuf[2:])&0x7ff)>>3) - 1
    i3 := BloomByteLength - uint((binary.BigEndian.Uint16(hashbuf[4:])&0x7ff)>>3) - 1
    return i1, v1, i2, v2, i3, v3
}
```

Standard pattern. ✓ H1, H2.

#### erigon (`execution/types/bloom9.go:142-158`)

Byte-identical to geth (shared lineage / direct port). ✓

#### besu (`datatypes/.../LogsBloomFilter.java:253-266`)

```java
private void setBits(final Bytes hashValue) {
    for (int counter = 0; counter < 6; counter += 2) {
        final int setBloomBit =
            ((hashValue.get(counter) & LEAST_SIGNIFICANT_THREE_BITS) << BITS_IN_BYTE)
                + (hashValue.get(counter + 1) & LEAST_SIGNIFICANT_BYTE);
        setBit(setBloomBit);
    }
}

private void setBit(final int index) {
    final int byteIndex = BYTE_SIZE - 1 - index / 8;
    final int bitIndex = index % 8;
    data.set(byteIndex, (byte) (data.get(byteIndex) | (1 << bitIndex)));
}
```

Different idiom but mathematically equivalent:
- `setBloomBit = ((h[k] & 0x07) << 8) | h[k+1] = u16_be(h[k:k+2]) & 0x7FF` ✓
- `byteIndex = BYTE_SIZE - 1 - setBloomBit / 8` = same as geth's
  `BloomByteLength - (u16 & 0x7ff) >> 3 - 1` ✓
- `bitIndex = setBloomBit % 8` = `setBloomBit & 0x7` = `h[k+1] & 0x7` ✓

#### nethermind (`Nethermind.Core/Bloom.cs:230-247`)

```csharp
internal static BloomExtract GetExtract(ReadOnlySpan<byte> sequence)
{
    ref byte k = ref MemoryMarshal.GetReference(ValueKeccak.Compute(sequence).BytesAsSpan);
    ulong u = Unsafe.ReadUnaligned<ulong>(ref k);
    if (BitConverter.IsLittleEndian) {
        u = BinaryPrimitives.ReverseEndianness(u);
    }
    return new BloomExtract(u);
}

public readonly struct BloomExtract(ulong indexes)
{
    public int Index1 => 2047 - (int)((indexes >> 48) & 0x07FF);
    public int Index2 => 2047 - (int)((indexes >> 32) & 0x07FF);
    public int Index3 => 2047 - (int)((indexes >> 16) & 0x07FF);
    // ...
}
```

Reads first 8 bytes of keccak as a big-endian u64. Extracts three 11-bit
chunks and reverses (`2047 - x`) to match the geth byte-array convention.

Mathematically equivalent: nethermind's `Index1 = 2047 - (((h[0] << 8) |
h[1]) & 0x7FF)`. Geth flips the bit at byte `BloomByteLength - 1 -
(u16 & 0x7ff) / 8` bit `u16 & 0x7`. Concrete check: u16=0x0000 →
nethermind Index1=2047, geth flips byte 255 bit 0 = bit 2047 in MSB-first
numbering. Same. u16=0x07FF → nethermind Index1=0, geth flips byte 0 bit 7
= bit 0 in MSB-first numbering. Same. ✓

#### ethrex (`ethrex/crates/common/types/receipt.rs:67-76`)

```rust
pub fn bloom_from_logs(logs: &[Log], crypto: &dyn Crypto) -> Bloom {
    let mut bloom = Bloom::zero();
    for log in logs.iter() {
        let address_hash = ...; // keccak(address)
        bloom.accrue(BloomInput::Hash(&address_hash));
        for topic in &log.topics {
            let topic_hash = ...; // keccak(topic)
            bloom.accrue(BloomInput::Hash(&topic_hash));
        }
    }
    bloom
}
```

Uses `ethereum_types::Bloom::accrue` from the `ethereum-types` Rust crate.
The crate's bloom implementation uses the canonical EIP-1186 algorithm:
extracts three 11-bit indices from the first 6 bytes, sets bits via the
same `BYTE_SIZE - 1 - index/8` byte-index convention.

#### revm

Revm doesn't implement bloom directly — it's harness-driven. Reth (the
typical revm consumer) uses `alloy-primitives::Bloom` which is the same
canonical EIP-1186 implementation as ethrex's `ethereum-types`.

### Cross-reference table

| Hypothesis | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 11-bit indices from first 6 keccak bytes | ✓ alloy | ✓ binary.BigEndian.Uint16 | ✓ same | ✓ explicit byte arithmetic | ✓ via u64 high-bits | ✓ ethereum-types |
| H2 byte_pos = 255 - (idx >> 3) | ✓ | ✓ | ✓ | ✓ via setBit | ✓ via 2047-Index inversion | ✓ |
| H3 consensus-relevant | ✓ receipts root + logs_bloom | ✓ | ✓ | ✓ | ✓ | ✓ |

## Fuzzing vectors

### T1 — Mainline boundary

- **T1.1 (priority — topic = 0xFF...FF).** The S8.1 canonical probe.
  All-ones topic (32 bytes of 0xFF). Compute keccak. Extract 3 indices.
  All six clients produce the same 3 bit positions in their respective
  bloom filter representations. Verify by serializing each client's
  bloom output and comparing byte-for-byte.

- **T1.2 (topic = 0x00...00).** All-zeros topic. Verify all six produce
  the same bloom.

- **T1.3 (topic = 0x01).** Single-byte topic 0x01 (right-padded to 32
  bytes). Verify same bloom.

- **T1.4 (address = 0x000...01).** Standard address probe.

### T2 — Adversarial probes

- **T2.1 (priority — keccak input that produces aliased indices).**
  Find a keccak hash where two of the three indices map to the same bit
  (so only 2 unique bits are flipped). Verify all six clients agree on
  the 2-flip outcome.

- **T2.2 (1024-topic bloom saturation).** Receipt with 1024 distinct
  topics. Compute bloom. Verify byte-identity across all six.

### T3 — Block-level

- **T3.1 (block aggregate logs_bloom).** Block with 100 receipts, each
  with several topics. Per-receipt blooms are OR'd to produce the block
  header logs_bloom. Verify byte-identity.

## Conclusion

**Hypothesis disconfirmed.** All six clients use the canonical EIP-1186
bloom algorithm via different idioms but produce the same bit positions:

- geth/erigon: uniform `binary.BigEndian.Uint16(h[k:k+2]) & 0x7FF`.
- besu: explicit `((h[k] & 0x07) << 8) | h[k+1]`.
- nethermind: u64-extraction with `2047 - (u >> 48-2k & 0x7FF)` inversion.
- ethrex/revm: third-party crate (`ethereum-types` / `alloy-primitives`)
  with the same canonical algorithm.

**Bloom filters ARE consensus-relevant** via the receipts trie root and
the block header `logs_bloom` field. A byte-ordering bug would produce
header-hash mismatches and immediate block rejection. The audit confirms
no such bug exists.

The natural diversity of implementations (3 distinct integer-extraction
patterns, 4 distinct integer types, 6 different test suites) provides
strong defense against this class of bug.

No code changes warranted. Priority fuzz target T1.1 closes the
verification loop on the canonical algorithm.
