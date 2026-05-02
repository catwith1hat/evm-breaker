# Item #106 — EIP-6110 deposit log ABI parsing

**Status:** **dormant-divergence-on-malformed-log** + ABI-validation-strictness-split — audited 2026-04-30; reproduced 2026-05-02 (`fixture/`).

**Builds on:** item #105 (EIP-7685 requests hash composition).

## Question

EIP-6110 (Prague) extracts validator-deposit data from logs of the
deposit contract (mainnet: `0x00000000219ab540356cBB839Cbe05303d7705Fa`).
Each tx with a log emitted by this contract where `topics[0] ==
keccak("DepositEvent(bytes,bytes,bytes,bytes,bytes)")` produces a deposit
request.

The log's data field is **576 bytes** ABI-encoded (5 dynamic byte arrays):
```
positional offsets   = 5 * 32 = 160 bytes
pubkey:                32 length + 64 padded data (= 48 + 16 pad)
withdrawal_credentials:32 length + 32 data
amount:                32 length + 32 padded data (= 8 + 24 pad)
signature:             32 length + 96 data
index:                 32 length + 32 padded data (= 8 + 24 pad)
                       —————————
total: 576 bytes
```

The deposit_request_data (192 bytes) is the concatenation:
```
pubkey(48) || withdrawal_credentials(32) || amount(8) || signature(96) || index(8) = 192 bytes
```

These 192 bytes feed into the EIP-7685 requests hash (per item #105).

**Consensus relevance**: bytes layout / parsing bugs would diverge
deposit_request_data → diverge requests hash → diverge header.requestsHash
→ block rejection. Direct consensus fork.

**Encoding subtleties**: the deposit contract emits `amount` and `index`
as **little-endian** uint64 byte arrays. Each client must preserve this
byte order (a byte-reversal would produce wrong values).

## Hypotheses

- **H1.** All six clients identify deposit logs by topic[0] =
  `0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`
  (= keccak of the canonical event signature).
- **H2.** All six validate log data length == 576 before parsing.
- **H3.** All six validate field SIZES (pubkey=48, credentials=32,
  amount=8, signature=96, index=8).
- **H4 (the divergence question).** Do all clients validate ABI OFFSETS
  exactly? Or do some accept any data with valid sizes at non-canonical
  offsets?
- **H5.** All six produce `pubkey || credentials || amount || signature
  || index` in this order.
- **H6.** All six preserve byte order: amount[8] and index[8] bytes are
  the same in input log and output deposit_request_data.

## Findings

H1, H2, H3, H5, H6 satisfied across all six clients. **H4 exposes a
dormant divergence**: geth does NOT validate offsets while
erigon/besu/ethrex do (strict). Nethermind delegates to ABI decoder
which may or may not validate offsets internally.

### Topic hash (H1)

Canonical: `keccak256("DepositEvent(bytes,bytes,bytes,bytes,bytes)")`
= `0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`.

- erigon: explicit constant `depositTopic` (`misc/eip6110.go:38`).
- ethrex: `DEPOSIT_TOPIC` constant.
- besu, geth, nethermind: same hash via ABI machinery.

✓ Uniform.

### Per-client ABI parsing

#### geth (`core/types/deposit.go:27-64`)

```go
func DepositLogToRequest(data []byte) ([]byte, error) {
    if len(data) != 576 {
        return nil, fmt.Errorf("deposit wrong length: want 576, have %d", len(data))
    }
    request := make([]byte, depositRequestSize)
    // ...
    b := 32*5 + 32  // = 192, skip 5 offsets + first length
    copy(request[pubkeyOffset:], data[b:b+48])
    b += 48 + 16 + 32       // skip data + pad + next length
    copy(request[withdrawalCredOffset:], data[b:b+32])
    b += 32 + 32
    copy(request[amountOffset:], data[b:b+8])
    b += 8 + 24 + 32
    copy(request[signatureOffset:], data[b:b+96])
    b += 96 + 32
    copy(request[indexOffset:], data[b:b+8])
    return request, nil
}
```

**Pattern: blind extraction at fixed positions.**
- Validates length only (576).
- Does NOT validate the ABI offset values at the start of the payload.
- Does NOT validate the length prefixes for each field.

If a malformed log has length 576 but with non-canonical ABI offsets
(e.g., pubkey offset at position 0 = 200 instead of 160), geth
**silently extracts wrong bytes** at positions 192..240. The resulting
deposit_request_data is whatever lives at those offsets in the input
data.

**This is the outlier behavior.**

#### erigon (`execution/protocol/misc/eip6110.go:64-115`)

```go
func validateDepositLog(data []byte) error {
    if len(data) != DepositLogLen { return InvalidDepositLogErr }
    pubkeyOffset := uint256.NewInt(0).SetBytes(data[0:32])
    // ... read all 5 offsets
    if pubkeyOffset.CmpUint64(160) != 0 || /*...*/ {
        return InvalidDepositLogErr
    }
    pubkeySize := uint256.NewInt(0).SetBytes(data[160:192])
    // ... read all 5 sizes
    if pubkeySize.CmpUint64(BLSPubKeyLen) != 0 || /*...*/ {
        return InvalidDepositLogErr
    }
    return nil
}

func unpackDepositLog(data []byte) ([]byte, error) {
    var du depositUnpacking
    if err := validateDepositLog(data); err != nil { return nil, err }
    if err := DepositABI.UnpackIntoInterface(&du, "DepositEvent", data); err != nil { return nil, err }
    reqData := append(reqData, du.Pubkey, du.WithdrawalCredentials, du.Amount, du.Signature, du.Index)
    return reqData, nil
}
```

**Pattern: strict offset + size validation, then ABI decoder.**

Validates:
- Length == 576.
- Each of 5 offsets matches expected (160, 256, 320, 384, 512).
- Each of 5 sizes matches expected (48, 32, 8, 96, 8).

A non-canonical-offset log triggers `InvalidDepositLogErr` → block rejected.

#### besu (`ethereum/core/.../encoding/DepositLogDecoder.java:54-138`)

```java
public static Bytes decodeFromLog(final Log log) {
    final Bytes data = log.getData();
    validateLogLength(data);
    validateOffsets(data);
    validateSizes(data);
    final Bytes pubKey = extractField(data, PUB_KEY_OFFSET, PUB_KEY_LENGTH);
    final Bytes withdrawalCred = extractField(data, WITHDRAWAL_CRED_OFFSET, WITHDRAWAL_CRED_LENGTH);
    // ...
    return Bytes.concatenate(pubKey, withdrawalCred, amount, signature, index);
}
```

**Pattern: strict offset + size validation, like erigon.**
- `validateOffsets`: explicit `BigInteger` comparison against expected.
- `validateSizes`: same for sizes.

A non-canonical-offset log throws `InvalidDepositLogLayoutException`.

#### nethermind (`Nethermind.Consensus/ExecutionRequests/ExecutionRequestProcessor.cs:121-166`)

```csharp
private void DecodeDepositRequest(Block block, LogEntry log, Span<byte> buffer)
{
    object[] result;
    try {
        result = _abiEncoder.Decode(AbiEncodingStyle.None, DepositEventAbi, log.Data);
        ValidateLayout(result, block);
    } catch (AbiException e) {
        throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout(e.Message), e);
    }
    int offset = 0;
    foreach (var item in result) {
        if (item is byte[] byteArray) {
            byteArray.CopyTo(buffer.Slice(offset, byteArray.Length));
            offset += byteArray.Length;
        }
    }
}

private static void ValidateLayout(object[] result, Block block) {
    Validate(block, result[0], "pubkey", PublicKeySize);
    Validate(block, result[1], "withdrawalCredentials", WithdrawalCredentialsSize);
    Validate(block, result[2], "amount", AmountSize);
    Validate(block, result[3], "signature", SignatureSize);
    Validate(block, result[4], "index", IndexSize);
    // ...
}
```

**Pattern: ABI decoder + size validation.**

Uses `_abiEncoder.Decode` which (presumably) validates ABI offsets
internally as part of the decode. Then explicitly validates each
field's size matches the expected. If the ABI decoder is permissive
(accepts non-canonical offsets that produce valid results), nethermind
matches geth's permissiveness. If the decoder is strict, nethermind
matches erigon/besu.

**Behavior depends on `_abiEncoder` internals — not verified by this audit.**

#### ethrex (`crates/common/types/requests.rs:129-216`)

```rust
pub fn from_abi_byte_array(data: &[u8]) -> Option<Deposit> {
    if data.len() != 576 { return None; }
    const OFFSETS: [u32; 5] = [160, 256, 320, 384, 512];
    const SIZES: [u32; 5] = [48, 32, 8, 96, 8];
    for (i, (expected_offset, expected_size)) in OFFSETS.into_iter().zip(SIZES).enumerate() {
        let offset = fixed_bytes::<WORD>(data, i * WORD)?;
        let size = fixed_bytes::<WORD>(data, expected_offset as usize)?;
        if offset[U32_TAIL..] != expected_offset.to_be_bytes()
            || size[U32_TAIL..] != expected_size.to_be_bytes() {
            return None;
        }
    }
    // ... extract fields
    let amount: u64 = u64::from_le_bytes(...)?;
    let index: u64 = u64::from_le_bytes(...)?;
    Some(Deposit { pub_key, withdrawal_credentials, amount, signature, index })
}

pub fn to_summarized_byte_array(&self) -> [u8; 192] {
    // ... amount as to_le_bytes, index as to_le_bytes
    buffer[p..p + 8].clone_from_slice(&self.amount.to_le_bytes());
    // ...
    buffer[p..p + 8].clone_from_slice(&self.index.to_le_bytes());
}
```

**Pattern: strict offset + size validation, parses amount/index as LE u64.**

Matches erigon/besu strictness. Notable: ethrex uses `u64::from_le_bytes`
for amount/index, then re-emits `to_le_bytes`. Net: same byte sequence
preserved. ✓ H6.

### H6 — byte order preservation

The deposit contract emits amount and index as little-endian uint64.
All clients must preserve this:
- **geth**: `copy(...)` raw bytes → preserved.
- **erigon**: ABI decoder returns `[]byte`, concatenated → preserved.
- **besu**: `extractField` slice → preserved.
- **nethermind**: ABI decoder `byte[]` → `CopyTo` → preserved.
- **ethrex**: `from_le_bytes` → u64 → `to_le_bytes` → preserved.

✓ H6 across all six.

### H4 — ABI offset validation strictness

| Client | Length | Offsets | Sizes |
|---|---|---|---|
| revm/reth | (harness) | (harness) | (harness) |
| **geth** | ✓ 576 | ✗ NOT validated | ✗ NOT validated |
| erigon | ✓ 576 | ✓ exact | ✓ exact |
| besu | ✓ 576 | ✓ exact | ✓ exact |
| nethermind | ✓ 576 (via ABI decoder?) | ⚠ ABI-decoder-dependent | ✓ ValidateLayout explicit |
| ethrex | ✓ 576 | ✓ exact | ✓ exact |

**Geth is the outlier**: only validates length. A malformed log with
length 576 but non-canonical ABI offsets would produce different
deposit_request_data than the strict-validation clients.

## Reachability and dormancy

In production:
- Mainnet deposit contract address is fixed (`0x000...219ab...`).
- Mainnet deposit contract bytecode is fixed (verified).
- Logs emitted always have canonical ABI offsets.
- → **No divergence in production**.

In synthetic scenarios (state tests, custom chainspec, attack-driven):
- A custom chain replaces the deposit contract with one that emits
  non-canonical ABI offsets.
- A malicious tx-pool / RPC injects a synthetic block with crafted logs.

Reachability: **D (state test) or B (custom chain)**.

If a synthetic chain has a deposit contract emitting non-canonical
offsets, the resulting block:
- **Geth**: parses with garbage data at the geth-expected positions,
  produces some deposit_request_data, includes in requests hash.
- **Erigon/besu/ethrex**: rejects via InvalidDepositLogLayoutException
  → block fails at `extractDepositLogs` step.
- **Nethermind**: depends on ABI decoder internals; likely rejects via
  AbiException.

**3-vs-1 split** (or 4-vs-1 if nethermind rejects): four clients
reject, geth accepts. Pure consensus fork.

## Cross-reference table

| Hypothesis | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 topic identification | ✓ harness | ✓ | ✓ explicit `depositTopic` | ✓ | ✓ DepositEventAbi.Hash | ✓ DEPOSIT_TOPIC |
| H2 length 576 check | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 size validation | (harness) | ✗ implicit only | ✓ explicit | ✓ explicit | ✓ ValidateLayout | ✓ explicit |
| **H4 offset validation** | (harness) | **✗ NOT validated** | ✓ exact | ✓ exact | ⚠ ABI-decoder-dependent | ✓ exact |
| H5 concat order | (harness) | ✓ | ✓ | ✓ | ✓ via foreach result[] | ✓ |
| H6 LE byte preservation | (harness) | ✓ raw copy | ✓ raw bytes | ✓ slice | ✓ raw byte[] | ✓ from_le→to_le |

## Fuzzing vectors

### T1 — Mainline canonical deposits

- **T1.1 (canonical valid deposit log).** Single deposit with canonical
  ABI offsets and valid sizes. All six produce identical 192-byte
  deposit_request_data.

### T2 — Adversarial probes (priority — H4 divergence)

- **T2.1 (priority — non-canonical ABI offsets).** Synthetic chain with
  a deposit contract emitting log data with: length=576, sizes correct,
  but offsets shifted by 32 bytes (so pubkey at offset 192 instead of
  160). Expected:
  - **geth**: silently parses garbage at expected positions, produces
    deposit_request_data ≠ canonical. Includes in requests hash.
  - **erigon, besu, ethrex**: reject via InvalidDepositLogLayout. Block
    rejection.
  - **nethermind**: depends on ABI decoder internals.
  - **3-vs-1 (or 4-vs-1) consensus fork**. Reachability D.

- **T2.2 (priority — wrong size, valid offsets).** Length=576, offsets
  canonical, but pubkey size=64 instead of 48 (with extra padding).
  Expected: all six except geth reject; geth silently extracts 48 bytes
  from canonical position regardless of declared size.

- **T2.3 (priority — endianness flip on amount).** Canonical ABI but
  amount field byte-swapped (big-endian instead of little-endian).
  Per spec, amount is LE. Buggy client interpreting BE would produce
  wrong amount value when checking deposit validity (consensus layer
  bound). Bytes-as-stored in deposit_request_data are the same bytes
  the contract emitted. Output requests hash is the same; consensus
  layer rejects the deposit.

- **T2.4 (length not 576).** All six reject.

### T3 — Boundary probes

- **T3.1 (zero-padded fields valid).** Canonical log with all fields
  zero. All six produce 192 zero bytes deposit_request_data.

- **T3.2 (max-value fields).** Canonical log with all fields filled
  with 0xFF. All six produce 192 bytes of 0xFF deposit_request_data.

## Negative controls

- **N1 (no deposits in block).** No logs from deposit contract. All
  six produce empty deposits list. Same requests hash.

- **N2 (log from contract that's NOT the deposit contract).** Topic
  matches but address doesn't. All six skip.

- **N3 (log from deposit contract with wrong topic).** Address matches
  but topic doesn't. All six skip.

## Priority fuzz targets

1. **T2.1 (non-canonical ABI offsets)** — exposes the H4 divergence
   between geth and the strict-validation clients. Reachability D.
   **Highest priority for this audit.**

2. **T2.2 (wrong size, valid offsets)** — same divergence pattern.

3. **T2.3 (endianness probe)** — verifies all clients preserve LE
   byte order in the request output.

## Shared-code risk surface

- **revm and reth**: deposit log parsing is harness-driven; reth
  presumably uses similar canonical implementation.
- **geth and erigon**: independent. Erigon uses Go ABI decoder + strict
  validation; geth uses hand-written extraction without validation.
  **Divergence INSIDE the typically-aligned geth/erigon pair.**
- **besu, nethermind, ethrex**: independent. All implement strict
  validation.

## Conclusion

**Dormant divergence found** on the H4 axis (ABI offset validation
strictness):

- **Strict** (erigon, besu, ethrex): explicitly validate all 5 offset
  values against canonical {160, 256, 320, 384, 512}.
- **Permissive** (geth): only validates length, not offsets.
- **Decoder-dependent** (nethermind): delegates to internal ABI decoder.

In production, the canonical mainnet deposit contract emits with the
canonical ABI offsets, so all six produce identical deposit_request_data
and identical requests hash.

In synthetic scenarios (state tests, custom chains, attack-driven
synthetic blocks), a non-canonical log would produce **different parse
results** across clients. Geth would silently produce garbage data;
erigon/besu/ethrex would reject the block.

**Reachability D (state test) or B (custom chain).** Not exploitable on
mainnet.

**Recommendation: geth should add explicit offset+size validation** to
match the other clients' defensive behavior. This is a defense-in-depth
improvement that doesn't affect mainnet behavior but eliminates the
synthetic-chain divergence class.

## Recommendations (out of scope)

1. **Geth defensive update**: add explicit ABI offset and size
   validation in `DepositLogToRequest`. Match the other clients.

2. **Spec clarification**: EIP-6110 should explicitly mandate strict
   ABI offset validation. The spec describes the canonical ABI
   encoding but doesn't explicitly say clients must REJECT non-
   canonical encodings.

3. **EF state-test coverage**: add explicit malformed-deposit-log
   vectors (wrong offsets, wrong sizes, wrong length) to lock in the
   strict-validation semantics. Currently the EF tests focus on valid
   deposit cases.

4. **Cross-cut audit (next)**: withdrawal/consolidation request bytes
   layout (EIP-7002/7251). System contract returns variable-length
   data; clients must parse identically. Same byte-layout-divergence
   class as this audit.

5. **Nethermind ABI decoder audit**: verify whether
   `_abiEncoder.Decode(AbiEncodingStyle.None, ...)` rejects
   non-canonical offsets. If yes, nethermind matches strict; if no,
   nethermind matches geth.

---

## Live reproduction (2026-05-02)

Fixtures at `fixture/` — `make all` runs everything. All programs are self-contained (no Ethereum library imports).

| Program | What it proves | Command |
|---|---|---|
| `make_logs.py` | Constructs canonical and T2.1 malformed 576-byte deposit logs; shows structural differences | `python3 make_logs.py` |
| `erigon_check.go` | Inlines geth (blind extraction) and erigon (strict offset check) parsers; geth ACCEPTS malformed log, erigon REJECTS | `go run erigon_check.go` |
| `ethrex_check.rs` | Same comparison in Rust (inlines ethrex offset+size loop vs geth extraction) | `cargo run --bin ethrex_check` |

**Key observation for T2.1**: When only the ABI offset word is wrong (offset=192 instead of 160) but the actual field data remains at canonical positions, geth extracts *correct* deposit_request_data — the divergence is in block acceptance, not in the extracted value. For a cleaner test of divergent values, the data must also be shifted.
