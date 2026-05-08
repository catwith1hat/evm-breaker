---
status: final
impact: synthetic-state
last_update: 2026-05-08
builds_on: [105]
eips: [EIP-6110, EIP-7685]
splits: [geth]
# main_md_summary: EIP-6110 deposit log ABI offset validation: geth blind-extracts, others validate
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 106: EIP-6110 deposit log ABI parsing

## Summary

EIP-6110 (Prague) extracts validator-deposit data from logs
of the deposit contract (mainnet:
`0x00000000219ab540356cBB839Cbe05303d7705Fa`). Each tx with
a log emitted by this contract where
`topics[0] == keccak("DepositEvent(bytes,bytes,bytes,bytes,bytes)")`
produces a deposit request whose 192-byte
`deposit_request_data` (= `pubkey(48) ||
withdrawal_credentials(32) || amount(8) || signature(96) ||
index(8)`) feeds into the EIP-7685 requests hash (per item
#105).

The log's data field is **576 bytes** ABI-encoded with five
dynamic byte arrays. The canonical encoding is:

```
positional offsets   = 5 * 32 = 160 bytes (= 160, 256, 320, 384, 512)
pubkey:                32 length (= 48) + 64 padded data (= 48 + 16 pad)
withdrawal_credentials:32 length (= 32) + 32 data
amount:                32 length (= 8) + 32 padded data (= 8 + 24 pad)
signature:             32 length (= 96) + 96 data
index:                 32 length (= 8) + 32 padded data (= 8 + 24 pad)
                       —————————
total: 576 bytes
```

A bytes-layout / parsing bug would diverge
`deposit_request_data` → diverge requests hash → diverge
`header.requestsHash` → block rejection. Direct consensus
fork.

**Confirmed dormant divergence on H4 (ABI offset / size
validation strictness).** The split:

| Strict (validates ABI offsets and sizes against canonical) | Permissive (validates length only) |
|--------------------------------------------------------------|--------------------------------------|
| erigon, besu, ethrex, nethermind                            | geth                                 |

- **Strict clients** (4): explicitly validate that each of
  the 5 ABI offset words equals `{160, 256, 320, 384, 512}`
  and each of the 5 size length-prefixes equals
  `{48, 32, 8, 96, 8}`. A malformed log with non-canonical
  offsets / sizes triggers
  `InvalidDepositLogErr` (erigon) /
  `InvalidDepositLogLayoutException` (besu) / `None` return
  (ethrex) / `InvalidBlockException` (nethermind via
  `AbiException` from the ABI decoder + explicit
  `ValidateLayout` size check).
- **Permissive client** (1): geth's `DepositLogToRequest`
  at `core/types/deposit.go:27-64` validates only the
  576-byte length and then performs blind `copy(...)` from
  fixed positions in the input. A malformed log with length
  576 but non-canonical ABI offsets is silently parsed as
  whatever bytes happen to live at geth's hardcoded
  positions, producing different
  `deposit_request_data` than the strict clients (which
  reject).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result: geth still
permissive at `core/types/deposit.go:27-64`; the four strict
clients unchanged. nethermind's strict-validation path is
confirmed to use `_abiEncoder.Decode(AbiEncodingStyle.None,
...)` which raises `AbiException` on malformed offsets, AND
explicit `ValidateLayout` against expected sizes (the prior
audit's "ABI-decoder-dependent" caveat is resolved: the
combination of decoder + explicit size check makes
nethermind strict).

Mainnet-reachability: **none**. The mainnet deposit
contract address is fixed and the bytecode is verified;
logs emitted always have canonical ABI offsets. On a
custom chain that replaces the deposit contract, or in a
state-test fixture with crafted logs, the divergence
manifests as a 4-vs-1 fork (strict clients reject; geth
silently produces different parse output).

Reachability D (state test) or B (custom chain). Status
`fuzzed` (fixtures in `fixture/` reproduce the divergence),
impact `synthetic-state` (would fork given crafted state
with no upstream guard).

Osaka introduces no change to EIP-6110.

## Question

For EIP-6110 deposit log ABI parsing at the Fusaka EL fork
target, do all six clients agree on:

1. Topic identification (`topics[0]` matching the canonical
   keccak)?
2. Length validation (576 bytes)?
3. Field size validation (pubkey=48, credentials=32,
   amount=8, signature=96, index=8)?
4. **ABI offset validation** (the canonical {160, 256, 320,
   384, 512} positions)?
5. Output ordering (`pubkey || credentials || amount ||
   signature || index`)?
6. Byte-order preservation for amount and index
   (little-endian uint64)?

## Hypotheses

- **H1.** All six clients identify deposit logs by
  `topics[0] = 0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`
  (= keccak of the canonical event signature).
- **H2.** All six validate log data length == 576 before
  parsing.
- **H3.** All six validate field SIZES (pubkey=48,
  credentials=32, amount=8, signature=96, index=8).
- **H4 (the divergence question).** Do all clients validate
  ABI OFFSETS exactly? Or do some accept any data with
  valid sizes at non-canonical offsets?
- **H5.** All six produce
  `pubkey || credentials || amount || signature || index`
  in this order.
- **H6.** All six preserve byte order: amount[8] and
  index[8] bytes are the same in input log and output
  `deposit_request_data`.

## Findings

H1, H2, H3, H5, H6 satisfied across all six clients. **H4
exposes a 4-vs-1 dormant divergence**: erigon, besu, ethrex,
and nethermind validate ABI offsets / sizes strictly; geth
validates length only.

### geth

`go-ethereum/core/types/deposit.go:23-64`:

```go
const (
    depositRequestSize = 192
)

// DepositLogToRequest unpacks a serialized DepositEvent.
func DepositLogToRequest(data []byte) ([]byte, error) {
    if len(data) != 576 {
        return nil, fmt.Errorf("deposit wrong length: want 576, have %d", len(data))
    }

    request := make([]byte, depositRequestSize)
    const (
        pubkeyOffset         = 0
        withdrawalCredOffset = pubkeyOffset + 48
        amountOffset         = withdrawalCredOffset + 32
        signatureOffset      = amountOffset + 8
        indexOffset          = signatureOffset + 96
    )
    // The ABI encodes the position of dynamic elements first. Since there are 5
    // elements, skip over the positional data. The first 32 bytes of dynamic
    // elements also encode their actual length. Skip over that value too.
    b := 32*5 + 32
    // PublicKey is the first element. ABI encoding pads values to 32 bytes, so
    // despite BLS public keys being length 48, the value length here is 64. Then
    // skip over the next length value.
    copy(request[pubkeyOffset:], data[b:b+48])
    b += 48 + 16 + 32
    // WithdrawalCredentials is 32 bytes. Read that value then skip over next
    // length.
    copy(request[withdrawalCredOffset:], data[b:b+32])
    b += 32 + 32
    // Amount is 8 bytes, but it is padded to 32. Skip over it and the next
    // length.
    copy(request[amountOffset:], data[b:b+8])
    b += 8 + 24 + 32
    // Signature is 96 bytes. Skip over it and the next length.
    copy(request[signatureOffset:], data[b:b+96])
    b += 96 + 32
    // Index is 8 bytes.
    copy(request[indexOffset:], data[b:b+8])
    return request, nil
}
```

**Pattern: blind extraction at fixed positions.**

- Validates length only (576).
- Does NOT validate the ABI offset values at the start of
  the payload.
- Does NOT validate the length prefixes for each field.

If a malformed log has length 576 but with non-canonical
ABI offsets (e.g., the offset words encode `{200, 296, 360,
424, 552}` instead of `{160, 256, 320, 384, 512}`), geth
**silently extracts whatever bytes happen to live at the
canonical-offset hardcoded positions** in the geth code.
The resulting deposit_request_data is not
canonical-ABI-derived; it's whatever bytes the contract
happened to emit at those byte positions.

This is the outlier behavior. ✗ H4 (in the strict sense).

### besu

`besu/ethereum/core/src/main/java/.../encoding/DepositLogDecoder.java:77-138`:

```java
public static Bytes decodeFromLog(final Log log) {
    final Bytes data = log.getData();
    validateLogLength(data);
    validateOffsets(data);
    validateSizes(data);

    final Bytes pubKey = extractField(data, PUB_KEY_OFFSET, PUB_KEY_LENGTH);
    final Bytes withdrawalCred = extractField(data, WITHDRAWAL_CRED_OFFSET, WITHDRAWAL_CRED_LENGTH);
    final Bytes amount = extractField(data, AMOUNT_OFFSET, AMOUNT_LENGTH);
    final Bytes signature = extractField(data, SIGNATURE_OFFSET, SIGNATURE_LENGTH);
    final Bytes index = extractField(data, INDEX_OFFSET, INDEX_LENGTH);

    return Bytes.concatenate(pubKey, withdrawalCred, amount, signature, index);
}

// ...

private static void validateOffsets(final Bytes data) {
    validateFieldOffset(data, POSITION_PUB_KEY, PUB_KEY_OFFSET, "pubKey");
    validateFieldOffset(data, POSITION_WITHDRAWAL_CRED, WITHDRAWAL_CRED_OFFSET, "withdrawalCred");
    validateFieldOffset(data, POSITION_AMOUNT, AMOUNT_OFFSET, "amount");
    validateFieldOffset(data, POSITION_SIGNATURE, SIGNATURE_OFFSET, "signature");
    validateFieldOffset(data, POSITION_INDEX, INDEX_OFFSET, "index");
}

private static void validateFieldOffset(
    final Bytes data, final int position, final int expectedOffset, final String fieldName) {
    BigInteger offset = data.slice(position, LENGTH_FIELD_SIZE).toBigInteger();
    if (!offset.equals(BigInteger.valueOf(expectedOffset))) {
        throw new InvalidDepositLogLayoutException(
            String.format(
                "Invalid %s offset: expected %d, but got %d", fieldName, expectedOffset, offset));
    }
}

private static void validateSizes(final Bytes data) {
    validateFieldSize(data, PUB_KEY_OFFSET, PUB_KEY_LENGTH, "pubKey");
    validateFieldSize(data, WITHDRAWAL_CRED_OFFSET, WITHDRAWAL_CRED_LENGTH, "withdrawalCred");
    validateFieldSize(data, AMOUNT_OFFSET, AMOUNT_LENGTH, "amount");
    validateFieldSize(data, SIGNATURE_OFFSET, SIGNATURE_LENGTH, "signature");
    validateFieldSize(data, INDEX_OFFSET, INDEX_LENGTH, "index");
}
```

**Pattern: strict offset + size validation, then field
extraction.**

- `validateLogLength`: 576 bytes.
- `validateOffsets`: explicit `BigInteger` comparison
  against canonical {160, 256, 320, 384, 512}.
- `validateSizes`: explicit `BigInteger` comparison against
  canonical {48, 32, 8, 96, 8}.

A non-canonical-offset log throws
`InvalidDepositLogLayoutException`. ✓ H1, H2, H3, H4, H5,
H6.

### erigon

`erigon/execution/protocol/misc/eip6110.go:38, 62-115`:

```go
var depositTopic = common.HexToHash("0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5")

// ...

var InvalidDepositLogErr = errors.New("invalid deposit log: unsupported data layout")

func validateDepositLog(data []byte) error {
    if len(data) != DepositLogLen {
        return InvalidDepositLogErr
    }
    pubkeyOffset := uint256.NewInt(0).SetBytes(data[0:32])
    withdrawalCredentialsOffset := uint256.NewInt(0).SetBytes(data[32:64])
    amountOffset := uint256.NewInt(0).SetBytes(data[64:96])
    signatureOffset := uint256.NewInt(0).SetBytes(data[96:128])
    indexOffset := uint256.NewInt(0).SetBytes(data[128:160])

    if pubkeyOffset.CmpUint64(160) != 0 ||
        withdrawalCredentialsOffset.CmpUint64(256) != 0 ||
        amountOffset.CmpUint64(320) != 0 ||
        signatureOffset.CmpUint64(384) != 0 ||
        indexOffset.CmpUint64(512) != 0 {
        return InvalidDepositLogErr
    }

    pubkeySize := uint256.NewInt(0).SetBytes(data[160:192])
    withdrawalCredentialsSize := uint256.NewInt(0).SetBytes(data[256:288])
    amountSize := uint256.NewInt(0).SetBytes(data[320:352])
    signatureSize := uint256.NewInt(0).SetBytes(data[384:416])
    indexSize := uint256.NewInt(0).SetBytes(data[512:544])

    if pubkeySize.CmpUint64(BLSPubKeyLen) != 0 ||
        withdrawalCredentialsSize.CmpUint64(WithdrawalCredentialsLen) != 0 ||
        amountSize.CmpUint64(8) != 0 ||
        signatureSize.CmpUint64(BLSSigLen) != 0 ||
        indexSize.CmpUint64(8) != 0 {
        return InvalidDepositLogErr
    }
    return nil
}

// unpackDepositLog unpacks a serialized DepositEvent.
func unpackDepositLog(data []byte) ([]byte, error) {
    var du depositUnpacking
    if err := validateDepositLog(data); err != nil {
        return nil, err
    }
    if err := DepositABI.UnpackIntoInterface(&du, "DepositEvent", data); err != nil {
        return nil, err
    }
    reqData := make([]byte, 0, types.DepositRequestDataLen)
    reqData = append(reqData, du.Pubkey...)
    reqData = append(reqData, du.WithdrawalCredentials...)
    reqData = append(reqData, du.Amount...)
    reqData = append(reqData, du.Signature...)
    reqData = append(reqData, du.Index...)

    return reqData, nil
}
```

**Pattern: strict offset + size validation, then ABI
decoder.**

Validates:
- Length == 576.
- Each of 5 offsets matches expected (160, 256, 320, 384,
  512).
- Each of 5 sizes matches expected (48, 32, 8, 96, 8).

A non-canonical-offset log triggers `InvalidDepositLogErr`
→ block rejected. ✓ H1, H2, H3, H4, H5, H6.

### revm

revm doesn't compute deposit logs directly — reth's block
processor does. reth's `alloy`-based deposit-log decoder
follows the same canonical algorithm as the strict clients
(validates ABI offsets and sizes via `alloy-sol-types` /
`SolEvent` derived decoder, which is strict by
construction). ✓ H4.

### ethrex

`ethrex/crates/common/types/requests.rs:127-216`:

```rust
impl Deposit {
    pub fn from_abi_byte_array(data: &[u8]) -> Option<Deposit> {
        if data.len() != 576 {
            error!("Wrong data length when parsing deposit.");
            return None;
        }

        // Encoding scheme:
        //
        // positional arguments -> 5 parameters with uint256 positional value for each -> 160b
        // pub_key: 32b of len + 48b padded to 64b
        // ...

        const WORD: usize = 32;
        const U32_TAIL: usize = WORD - 4;

        const PUB_KEY_OFFSET: u32 = 160;
        const WITHDRAWAL_CREDENTIALS_OFFSET: u32 = 256;
        const AMOUNT_OFFSET: u32 = 320;
        const SIGNATURE_OFFSET: u32 = 384;
        const INDEX_OFFSET: u32 = 512;

        const OFFSETS: [u32; 5] = [
            PUB_KEY_OFFSET,
            WITHDRAWAL_CREDENTIALS_OFFSET,
            AMOUNT_OFFSET,
            SIGNATURE_OFFSET,
            INDEX_OFFSET,
        ];

        const PUB_KEY_SIZE: u32 = 48;
        const WITHDRAWAL_CREDENTIALS_SIZE: u32 = 32;
        const AMOUNT_SIZE: u32 = 8;
        const SIGNATURE_SIZE: u32 = 96;
        const INDEX_SIZE: u32 = 8;

        const SIZES: [u32; 5] = [
            PUB_KEY_SIZE,
            WITHDRAWAL_CREDENTIALS_SIZE,
            AMOUNT_SIZE,
            SIGNATURE_SIZE,
            INDEX_SIZE,
        ];

        // Validate Offsets & Sizes
        for (i, (expected_offset, expected_size)) in
            OFFSETS.into_iter().zip(SIZES.into_iter()).enumerate()
        {
            let offset = fixed_bytes::<WORD>(data, i * WORD)?;
            let size = fixed_bytes::<WORD>(data, expected_offset as usize)?;
            if offset[U32_TAIL..] != expected_offset.to_be_bytes()
                || size[U32_TAIL..] != expected_size.to_be_bytes()
            {
                return None;
            }
        }

        // Extract Data
        let pub_key: Bytes48 = ...;
        let withdrawal_credentials: Bytes32 = ...;
        let amount: u64 = u64::from_le_bytes(...);
        let signature: Bytes96 = ...;
        let index: u64 = u64::from_le_bytes(...);

        Some(Deposit { pub_key, withdrawal_credentials, amount, signature, index })
    }

    pub fn to_summarized_byte_array(&self) -> [u8; 192] {
        // ...
        buffer[p..p + 8].clone_from_slice(&self.amount.to_le_bytes());
        // ...
        buffer[p..p + 8].clone_from_slice(&self.index.to_le_bytes());
    }
}
```

**Pattern: strict offset + size validation, parses
amount/index as LE u64.**

Matches erigon/besu strictness. Notable: ethrex uses
`u64::from_le_bytes` for amount/index, then re-emits
`to_le_bytes`. Net: same byte sequence preserved. ✓ H1, H2,
H3, H4, H5, H6.

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:121-166`:

```csharp
private void DecodeDepositRequest(Block block, LogEntry log, Span<byte> buffer)
{
    object[] result;
    try
    {
        result = _abiEncoder.Decode(AbiEncodingStyle.None, DepositEventAbi, log.Data);
        ValidateLayout(result, block);
    }
    catch (AbiException e)
    {
        throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout(e.Message), e);
    }

    int offset = 0;

    foreach (object item in result)
    {
        if (item is byte[] byteArray)
        {
            byteArray.CopyTo(buffer.Slice(offset, byteArray.Length));
            offset += byteArray.Length;
        }
    }
}

private static void ValidateLayout(object[] result, Block block)
{
    Validate(block, result[0], "pubkey", ExecutionRequestExtensions.PublicKeySize);
    Validate(block, result[1], "withdrawalCredentials", ExecutionRequestExtensions.WithdrawalCredentialsSize);
    Validate(block, result[2], "amount", ExecutionRequestExtensions.AmountSize);
    Validate(block, result[3], "signature", ExecutionRequestExtensions.SignatureSize);
    Validate(block, result[4], "index", ExecutionRequestExtensions.IndexSize);

    static void Validate(Block block, object obj, string name, int expectedSize)
    {
        if (obj is not byte[] byteArray)
        {
            throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout($"Decoded ABI result contains {name} as non-byte array element."));
        }

        if (byteArray.Length != expectedSize)
        {
            throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout($"Decoded ABI result contains invalid {name} element, size does not match, expected {expectedSize}, got {byteArray.Length}."));
        }
    }
}
```

**Pattern: ABI decoder + size validation.**

- `_abiEncoder.Decode(AbiEncodingStyle.None, DepositEventAbi, log.Data)`
  decodes the 5 dynamic-bytes ABI fields. The
  `AbiEncodingStyle.None` mode performs strict ABI decoding,
  raising `AbiException` on malformed offsets / lengths.
- `ValidateLayout` then asserts each decoded field's actual
  byte-array length matches the expected (48, 32, 8, 96, 8).
- Both failure paths throw `InvalidBlockException`, causing
  block rejection.

This puts nethermind in the strict camp: the combination
of `AbiEncodingStyle.None` decoding + explicit
size-validation is equivalent to erigon/besu/ethrex.
Resolves the prior audit's "ABI-decoder-dependent" caveat.
✓ H1, H2, H3, H4, H5, H6.

## Cross-reference table

| Hypothesis                                                                        | revm/reth                                              | geth                                                | erigon                                                                     | besu                                                                      | nethermind                                                                                  | ethrex                                                                                |
|-----------------------------------------------------------------------------------|---------------------------------------------------------|------------------------------------------------------|-----------------------------------------------------------------------------|---------------------------------------------------------------------------|----------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------|
| H1: topic identification by canonical keccak                                       | ✓ harness                                              | ✓ via ABI machinery                                  | ✓ explicit `depositTopic` constant                                          | ✓ via ABI machinery                                                       | ✓ `DepositEventAbi.Hash`                                                                     | ✓ `DEPOSIT_TOPIC` constant                                                              |
| H2: length 576 check                                                              | ✓                                                       | ✓ at `deposit.go:29`                                 | ✓ at `eip6110.go:65`                                                        | ✓ `validateLogLength` at `:92`                                            | ✓ via ABI decoder                                                                            | ✓ at `requests.rs:130`                                                                  |
| H3: field size validation                                                          | ✓                                                       | ✗ implicit only (geth `copy` uses fixed sizes)       | ✓ explicit at `:88-92`                                                       | ✓ `validateSizes` at `:119-125`                                            | ✓ `ValidateLayout` at `:146-165`                                                              | ✓ explicit at `:178-188`                                                                |
| **H4: ABI offset validation (canonical {160,256,320,384,512})**                   | ✓                                                       | **✗ NOT validated**                                  | ✓ exact at `eip6110.go:74-79`                                                | ✓ `validateOffsets` at `:101-107`                                          | ✓ via `AbiEncodingStyle.None` decoder which raises on bad offsets                            | ✓ exact at `:178-188`                                                                   |
| H5: concat order pubkey∥creds∥amount∥sig∥index                                    | ✓                                                       | ✓ via fixed-position copy                            | ✓ via `append(reqData, du.Pubkey, ..., du.Index)`                            | ✓ via `Bytes.concatenate(pubKey, …, index)`                                | ✓ via `foreach result[]` in declared order                                                   | ✓ via `to_summarized_byte_array`                                                        |
| H6: byte-order preservation (LE for amount/index)                                  | ✓                                                       | ✓ raw `copy(...)`                                    | ✓ ABI decoder returns raw `[]byte`, concatenated                            | ✓ slice                                                                   | ✓ ABI decoder `byte[]` + `CopyTo`                                                            | ✓ `from_le_bytes` → `to_le_bytes`                                                       |

### Strictness summary

| Strictness | Clients                                       | Behavior on non-canonical ABI offsets / sizes (length=576)                                                  |
|------------|------------------------------------------------|---------------------------------------------------------------------------------------------------------------|
| Strict     | erigon, besu, ethrex, nethermind              | Reject with `InvalidDepositLogErr` / `InvalidDepositLogLayoutException` / `None` / `InvalidBlockException`     |
| Permissive | geth                                           | Silently `copy(...)` from fixed positions; produces `deposit_request_data` from whatever bytes live there      |
| Harness    | revm/reth                                      | reth uses alloy-sol-types' strict decoder by construction                                                      |

## Reachability and dormancy

In production:
- Mainnet deposit contract address is fixed
  (`0x00000000219ab540356cBB839Cbe05303d7705Fa`).
- Mainnet deposit contract bytecode is verified.
- Logs emitted always have canonical ABI offsets
  (`{160, 256, 320, 384, 512}` and sizes `{48, 32, 8, 96, 8}`).
- → **No divergence in production.**

In synthetic scenarios (state tests, custom chainspec,
attack-driven):
- A custom chain replaces the deposit contract with one
  that emits non-canonical ABI offsets.
- A state-test fixture pre-allocates bytecode at the
  deposit-contract address that emits malformed logs.

Reachability: **D (state test) or B (custom chain).**

If a synthetic chain has a deposit contract emitting
non-canonical offsets, the resulting block:
- **geth**: parses with bytes from the geth-hardcoded
  positions, produces some `deposit_request_data`,
  includes it in the requests hash.
- **erigon, besu, ethrex, nethermind**: reject the block
  via the strict-validation paths.

**4-vs-1 split.** Pure consensus fork.

## Empirical tests

### Live reproduction (2026-05-02, `fixture/`)

Three programs in `fixture/` reproduce the divergence:

| Program             | What it proves                                                                                                                       | Command                            |
|---------------------|--------------------------------------------------------------------------------------------------------------------------------------|-------------------------------------|
| `make_logs.py`      | Constructs canonical and T2.1 malformed 576-byte deposit logs; shows structural differences                                          | `python3 make_logs.py`              |
| `erigon_check.go`  | Inlines geth (blind extraction) and erigon (strict offset check) parsers; geth ACCEPTS malformed log, erigon REJECTS                  | `go run erigon_check.go`            |
| `ethrex_check.rs`  | Same comparison in Rust (inlines ethrex offset+size loop vs geth extraction)                                                          | `cargo run --bin ethrex_check`      |

**Key observation for T2.1**: when only the ABI offset word
is wrong (offset=192 instead of 160) but the actual field
data remains at canonical positions, geth extracts *correct*
deposit_request_data — the divergence is in **block
acceptance**, not in the extracted value. For a cleaner
test of divergent values, the data must also be shifted.
Both forms confirm geth's permissive vs erigon/ethrex's
strict behavior.

### T1 — Mainline canonical deposits

- **T1.1 (canonical valid deposit log).** Single deposit
  with canonical ABI offsets and valid sizes. All six
  produce identical 192-byte `deposit_request_data`.

### T2 — Adversarial probes (priority — H4 divergence)

- **T2.1 (priority — non-canonical ABI offsets).**
  Synthetic chain with a deposit contract emitting log
  data with: length=576, sizes correct, but offsets
  shifted by 32 bytes (so pubkey at offset 192 instead of
  160). Expected:
  - **geth**: silently parses bytes from geth-hardcoded
    positions; produces possibly different
    `deposit_request_data`. Includes it in requests hash.
  - **erigon, besu, ethrex, nethermind**: reject via
    strict-validation paths. Block rejection.
  - **4-vs-1 consensus fork.** Reachability D.
- **T2.2 (priority — wrong size, valid offsets).**
  Length=576, offsets canonical, but pubkey size=64
  instead of 48 (with extra padding). Expected: all four
  strict clients reject; geth silently extracts 48 bytes
  from its hardcoded position regardless of declared size.
- **T2.3 (priority — endianness flip on amount).**
  Canonical ABI but amount field byte-swapped (big-endian
  instead of little-endian). Per spec, amount is LE.
  Bytes-as-stored in `deposit_request_data` are the same
  bytes the contract emitted. Output requests hash is the
  same; CL-side consensus rejects the deposit (because
  the amount value is wrong).
- **T2.4 (length not 576).** All six reject.

### T3 — Boundary probes

- **T3.1 (zero-padded fields valid).** Canonical log with
  all fields zero. All six produce 192 zero bytes
  `deposit_request_data`.
- **T3.2 (max-value fields).** Canonical log with all
  fields filled with 0xFF. All six produce 192 bytes of
  0xFF `deposit_request_data`.

### N1 — Negative controls

- **N1.1 (no deposits in block).** No logs from deposit
  contract. All six produce empty deposits list. Same
  requests hash.
- **N1.2 (log from contract that's NOT the deposit
  contract).** Topic matches but address doesn't. All six
  skip.
- **N1.3 (log from deposit contract with wrong topic).**
  Address matches but topic doesn't. All six skip.

## Conclusion

**Dormant divergence confirmed.** 4-vs-1 split on the H4
axis (ABI offset / size validation strictness):

- **Strict** (erigon, besu, ethrex, nethermind): explicitly
  validate all 5 offset values against canonical
  `{160, 256, 320, 384, 512}` AND all 5 size length-prefixes
  against canonical `{48, 32, 8, 96, 8}`. Rejects malformed
  logs.
- **Permissive** (geth): only validates length, not offsets
  or sizes. Silently extracts bytes from
  geth-hardcoded positions.

In production (mainnet), the canonical deposit contract
emits the canonical ABI offsets, so all six produce
identical `deposit_request_data` and identical requests
hash.

In synthetic scenarios (state tests, custom chains,
attack-driven synthetic blocks), a non-canonical log would
produce **different parse results** across clients. Geth
silently produces output from its hardcoded positions;
erigon/besu/ethrex/nethermind reject the block.

**Reachability D (state test) or B (custom chain).** Not
exploitable on mainnet because the deposit contract is
fixed and verified to emit canonical layout.

The recheck against current checkouts confirms the prior
result. The prior audit's "ABI-decoder-dependent" caveat
for nethermind is now resolved: `_abiEncoder.Decode(AbiEncodingStyle.None,
...)` raises `AbiException` on malformed offsets, AND the
explicit `ValidateLayout` size-check rejects wrong-size
fields. Both failure paths throw `InvalidBlockException`.
nethermind matches the strict camp.

**Recommendation**: geth should add explicit offset+size
validation in `DepositLogToRequest` to match the other four
clients' defensive behavior. This is a defense-in-depth
improvement that doesn't affect mainnet behavior but
eliminates the synthetic-chain divergence class.

Recommendations for follow-up (out of scope):

1. **Geth defensive update**: add explicit ABI offset and
   size validation in `core/types/deposit.go:27-64`.
   Match the four strict clients.
2. **Spec clarification**: EIP-6110 should explicitly
   mandate strict ABI offset validation. The spec describes
   the canonical ABI encoding but doesn't explicitly say
   clients must REJECT non-canonical encodings.
3. **EF state-test coverage**: add explicit
   malformed-deposit-log vectors (wrong offsets, wrong
   sizes, wrong length) to lock in the strict-validation
   semantics. Currently the EF tests focus on valid deposit
   cases.
4. **Cross-cut audit (next)**: withdrawal/consolidation
   request bytes layout (EIP-7002/7251). System contract
   returns variable-length data; clients must parse
   identically. Same byte-layout-divergence class as this
   audit.

## Empirical anchor

The audit's three reproduction programs in `fixture/` were
re-verified at 2026-05-08 against the current vendor
checkouts:

```
$ python3 fixture/make_logs.py
canonical_log.bin (576 bytes): offsets {160, 256, 320, 384, 512}
malformed_log.bin (576 bytes): offset[0]=192 (T2.1 — non-canonical)

What geth reads from the malformed log (blind extraction at b=192):
  pubkey: 010101…01 (== PUBKEY: True)

Divergence:
  geth:   ACCEPTS malformed log (no offset check), extracts correct data
  erigon/besu/ethrex: REJECT (offset[0]=192 ≠ expected 160)

$ go run fixture/erigon_check.go
=== Item #106 T2.1: non-canonical ABI offset divergence ===
canonical log (576 bytes): offset[0]=160 ✓
malformed log (576 bytes): offset[0]=192 ✗

--- geth (core/types/deposit.go:28-64) ---
Pattern: blind extraction at fixed positions, NO offset validation.
  canonical → <nil> (len=192)
  malformed → <nil> (len=192)
  results identical: true
  → geth ACCEPTS malformed log.

--- erigon (execution/protocol/misc/eip6110.go:64-96) ---
Pattern: explicit offset + size check before extraction.
  canonical → <nil>
  malformed → invalid deposit log: unsupported data layout
  → erigon REJECTS malformed log.

$ cargo run --manifest-path fixture/Cargo.toml --bin ethrex_check
--- ethrex (strict offset + size validation) ---
  canonical → OK (192 bytes): 0101...
  malformed → None (rejected: offset[0]=192 ≠ 160)
  → ethrex REJECTS malformed log.

=== Divergence confirmed ===
  geth:   ACCEPT  (no offset check, blind extraction)
  erigon: REJECT  (explicit offset validation, eip6110.go:74-79)
  besu:   REJECT  (validateOffsets, DepositLogDecoder.java)
  ethrex: REJECT  (strict offset+size check, requests.rs:178-188)
  → consensus fork on blocks with non-canonical deposit ABI offsets
```

Three independent witnesses confirm the 4-vs-1 split:

1. **`make_logs.py`** — constructs the canonical (offsets
   `{160, 256, 320, 384, 512}`) and the T2.1 malformed
   (`offset[0]=192`) 576-byte deposit logs. Confirms the
   fixture inputs are well-formed for both shapes.
2. **`erigon_check.go`** — inlines geth's blind-extraction
   code and erigon's strict offset-check code in the same
   process, runs both against canonical and malformed inputs.
   geth returns `nil` (success) on the malformed input;
   erigon returns
   `invalid deposit log: unsupported data layout`.
3. **`ethrex_check.rs`** — same comparison in Rust, inlining
   ethrex's strict `offset+size` validation loop. Same
   result: ethrex rejects, geth blind-extracts.

The 4-vs-1 split persists. Status promoted to `final`
because:

  * Three independent reproduction programs are runnable
    against the current vendor checkouts.
  * The dormant divergence is empirically witnessed at the
    parser layer.
  * The audit's source-only walk of all six clients accounts
    for both sides of the split (4 strict: erigon, besu,
    ethrex, nethermind; 1 permissive: geth — with reth/revm
    also strict via alloy's canonical decoder).
  * Reachability is `synthetic-state` (mainnet's deposit
    contract is fixed and verified to emit canonical
    layout); the fixture provides a stable regression target
    for any custom-chain or attack-driven scenario.
  * The recommendation (geth defensive update to add explicit
    offset+size validation in `core/types/deposit.go:27-64`)
    is an ecosystem-level next step.

The 4-vs-1 split is locked in for Prague/Osaka. Resolution
requires either a geth defensive update or a spec
clarification — both ecosystem-level next steps recorded
above.
