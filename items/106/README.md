---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [105]
eips: [EIP-6110, EIP-7685]
splits: [geth, ethrex]
# main_md_summary: EIP-6110 deposit log ABI offset/size validation: geth blind-extracts (5v1); ethrex ignores high 28 bytes of offset/size words (4v2)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 106: EIP-6110 deposit log ABI parsing

## Summary

EIP-6110 (Prague, unchanged in Osaka and Amsterdam) extracts validator-deposit data from logs of the deposit contract (mainnet: `0x00000000219ab540356cbb839cbe05303d7705fa`, `vendor/EIPs/EIPS/eip-6110.md:46`). Each tx with a log emitted by this contract where `topics[0] == keccak256("DepositEvent(bytes,bytes,bytes,bytes,bytes)")` (`0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`) produces a 192-byte deposit request (`pubkey(48) || withdrawal_credentials(32) || amount(8) || signature(96) || index(8)`) feeding into the EIP-7685 requests hash (item #105).

The canonical log data payload is **576 bytes** ABI-encoded as five dynamic `bytes` fields (`vendor/EIPs/EIPS/eip-6110.md:84-120`):

```
positional offsets   = 5 * 32 = 160 bytes (= 160, 256, 320, 384, 512 as 256-bit uints)
pubkey:                32 length (= 48) + 64 padded data (= 48 + 16 pad)
withdrawal_credentials:32 length (= 32) + 32 data
amount:                32 length (= 8) + 32 padded data (= 8 + 24 pad)
signature:             32 length (= 96) + 96 data
index:                 32 length (= 8) + 32 padded data (= 8 + 24 pad)
                       ---------
total: 576 bytes
```

EIP-6110's normative `is_valid_deposit_event_data` specification (`vendor/EIPs/EIPS/eip-6110.md:84-120`) parses all five 32-byte offset words and all five 32-byte length words as unsigned 256-bit big-endian integers (`int.from_bytes(..., byteorder='big', signed=False)`) and asserts exact equality with `{160, 256, 320, 384, 512}` and `{48, 32, 8, 96, 8}`, rejecting the block if any word deviates.

### Historical May 2026 baseline vs. 2026-12-13 re-verification

In the May 2026 audit (`geth v1.17.2-107`, `besu 26.5.0-20`, `erigon v3.4.0-646`, `reth v2.2.0-26` / `revm bd898624`, `ethrex v10.0.0-9`, `nethermind 1.38.0-unstable`), this item identified a **5-vs-1** dormant divergence (`splits: [geth]`, `impact: synthetic-state`): `geth` only checked `len(data) == 576` and blindly copied fixed offsets, while `besu`, `erigon`, `reth`, `ethrex`, and `nethermind` were classified as strict.

Re-verifying all six clients at the **2026-12-13** pins (`reth` now running `alloy-rs/evm2 v1.0.0`) reveals two major changes and expands `splits` from `[geth]` to **`[geth, ethrex]`**:

1. **`geth` remains unpatched (5-vs-1 split on all offset/size checks).** `DepositLogToRequest` at `vendor/go-ethereum/core/types/deposit.go:28-64` still validates only `len(data) != 576` and blind-copies from fixed byte positions, accepting arbitrary offsets and length prefixes.
2. **`ethrex` LEVM only validates the lower 4 bytes (`[28..32]`) of each 32-byte offset/size word (new 4-vs-2 split).** In `vendor/ethrex/crates/common/types/requests.rs:166-206`, `Deposit::from_abi_byte_array` slices `offset[U32_TAIL..]` and `size[U32_TAIL..]` where `U32_TAIL = 28`, completely ignoring the upper 28 bytes `[0..28]` of all five offset words and all five length words. Any 576-byte deposit log with non-zero high bytes in an offset or size word (e.g., `data[0] = 0x01`, representing `offset[0] = 2^248 + 160`) is **accepted** by both `geth` and `ethrex` LEVM, and **rejected** by `besu`, `erigon`, `evm2`/`reth`, and `nethermind` (as well as `ethrex`'s own separate `guest-program-v2` stateless guest, which uses full-word `word_is`).
3. **`reth`/`evm2` and `nethermind` are now explicitly strict on full 32-byte words and field ordering.**
   - `reth` delegates block request parsing to `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:335-378`, which validates every 32-byte word with `U256::from_be_slice`.
   - `nethermind` refactored `DecodeDepositRequest` away from generic `_abiEncoder.Decode` (which previously risked accepting reordered ABI blocks) to explicit full-word validation in `ValidateDepositEventLayout` / `ValidateDepositEventWord` (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:246-274`), complete with unit tests including `OffsetHighBitsSet` (`ExecutionProcessorTests.cs:366`).

| Validation strictness | Clients (2026-12-13) | Behavior on malformed 576-byte `DepositEvent` |
|---|---|---|
| Full 32-byte strict | `besu`, `erigon`, `reth` (`evm2`), `nethermind` | Reject block on any deviation in length (576), 256-bit offsets `{160,256,320,384,512}`, or 256-bit sizes `{48,32,8,96,8}` |
| Low-32-bit partial strict | `ethrex` (LEVM node path) | Rejects low-32-bit mismatches (T2.1), **accepts** non-zero upper 28 bytes `[0..28]` in any offset or size word (4-vs-2 split with `geth`) |
| Length-only permissive | `geth` | Validates `len == 576` only; blind-copies fixed slices, **accepting** both low-bit and high-bit offset/size violations (5-vs-1 split) |

Mainnet reachability remains **none** (`impact: synthetic-state`): the mainnet deposit contract address is fixed and its verified bytecode emits canonical ABI-encoded logs with zero high bytes. Triggering either the 5-vs-1 or 4-vs-2 fork requires a synthetic state test or custom chain with a modified deposit contract.

## Question

For EIP-6110 deposit log ABI parsing at the Prague/Osaka/Amsterdam EL fork targets, do all six clients agree on:

1. Topic and address identification (`log.address == DEPOSIT_CONTRACT_ADDRESS` and `topics[0] == DEPOSIT_EVENT_SIGNATURE_HASH`)?
2. Length validation (exact 576 bytes)?
3. Field size validation (full 256-bit big-endian words equal to pubkey=48, credentials=32, amount=8, signature=96, index=8)?
4. **ABI offset validation** (full 256-bit big-endian words equal to canonical `{160, 256, 320, 384, 512}`, including upper 28 zero bytes)?
5. Output ordering (`pubkey || credentials || amount || signature || index`)?
6. Byte-order preservation for `amount` and `index` (little-endian `uint64`) and tolerance of non-zero trailing padding bytes?

## Hypotheses

- **H1.** All six clients identify deposit logs by `log.address == DEPOSIT_CONTRACT_ADDRESS` and `topics[0] == 0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`.
- **H2.** All six validate log data length `== 576` before parsing.
- **H3.** All six validate all 5 field sizes (`{48, 32, 8, 96, 8}`) as full 256-bit words.
- **H4 (the divergence question).** Do all clients validate all 5 ABI offset words (`{160, 256, 320, 384, 512}`) as full 256-bit words?
  - **H4a (low 32 bits / positional offsets & sizes):** Does any client skip offset/size validation altogether?
  - **H4b (upper 28 bytes of 256-bit words):** Does any client truncate offset/size words to 32 bits when validating?
- **H5.** All six produce `pubkey || withdrawal_credentials || amount || signature || index` in canonical order.
- **H6.** All six preserve raw little-endian bytes for `amount[8]` and `index[8]`, and ignore trailing ABI padding bytes.

## Findings

H1, H2, H5, and H6 hold across all six clients at the 2026-12-13 pins. **H3 and H4 expose two overlapping divergences:**
- **H4a (5-vs-1 split):** `geth` validates `len(data) == 576` only and performs blind fixed-slice extraction, ignoring all offset words and all size words.
- **H3/H4b (4-vs-2 split):** `ethrex` LEVM checks only the trailing 4 bytes (`[28..32]`) of each 32-byte offset word and each 32-byte size word, silently accepting non-zero upper 28 bytes `[0..28]` that `besu`, `erigon`, `evm2`/`reth`, and `nethermind` all reject.

### geth

`vendor/go-ethereum/core/state_processor.go:217, 554-573` and `vendor/go-ethereum/core/types/deposit.go:23-64`:

```go
// core/state_processor.go:558-573
func ParseDepositLogs(requests *[][]byte, logs []*types.Log, config *params.ChainConfig) error {
	deposits := make([]byte, 1) // note: first byte is 0x00 (== deposit request type)
	for _, log := range logs {
		if log.Address == config.DepositContractAddress && len(log.Topics) > 0 && log.Topics[0] == depositTopic {
			request, err := types.DepositLogToRequest(log.Data)
			if err != nil {
				return fmt.Errorf("unable to parse deposit data: %v", err)
			}
			deposits = append(deposits, request...)
		}
	}
	if len(deposits) > 1 {
		*requests = append(*requests, deposits)
	}
	return nil
}
```

```go
// core/types/deposit.go:28-64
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
	b := 32*5 + 32
	copy(request[pubkeyOffset:], data[b:b+48])
	b += 48 + 16 + 32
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

**2026-12-13 verification: unchanged from May 2026.**
- Validates `len(data) == 576` only (`deposit.go:29`).
- Does NOT inspect any of the 5 ABI offset words (`data[0:160]`) or any of the 5 field size words (`160`, `256`, `320`, `384`, `512`).
- Fails both **H3** and **H4** (both H4a and H4b). Any 576-byte payload from `DepositContractAddress` with matching `depositTopic` is accepted, extracting bytes from hardcoded canonical positions.

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/requests/DepositRequestProcessor.java:33-72`, `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/encoding/DepositLogDecoder.java:54-139`, and `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:419-437`:

```java
// DepositLogDecoder.java:77-138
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

private static void validateFieldOffset(
    final Bytes data, final int position, final int expectedOffset, final String fieldName) {
  BigInteger offset = data.slice(position, LENGTH_FIELD_SIZE).toBigInteger();
  if (!offset.equals(BigInteger.valueOf(expectedOffset))) {
    throw new InvalidDepositLogLayoutException(
        String.format(
            "Invalid %s offset: expected %d, but got %d", fieldName, expectedOffset, offset));
  }
}

private static void validateFieldSize(
    final Bytes data, final int offset, final int expectedSize, final String fieldName) {
  BigInteger size = data.slice(offset, LENGTH_FIELD_SIZE).toBigInteger();
  if (!size.equals(BigInteger.valueOf(expectedSize))) {
    throw new InvalidDepositLogLayoutException(
        String.format("Invalid %s size: expected %d, but got %d", fieldName, expectedSize, size));
  }
}
```

**2026-12-13 verification: strict, unchanged.**
- `validateLogLength` checks `data.size() != 576`.
- `validateOffsets` and `validateSizes` convert the full 32-byte slice (`LENGTH_FIELD_SIZE = 32`) via `.toBigInteger()` and compare against `{160, 256, 320, 384, 512}` and `{48, 32, 8, 96, 8}`. Non-zero upper bytes in any word cause `BigInteger` inequality and throw `InvalidDepositLogLayoutException`, caught by `AbstractBlockProcessor` (`AbstractBlockProcessor.java:433-437`) to fail block processing.
- Satisfies H1–H6.

### erigon

`vendor/erigon/execution/protocol/misc/eip6110.go:31-139`, called from `vendor/erigon/execution/protocol/rules/merge/merge.go:226-236`:

```go
// execution/protocol/misc/eip6110.go:64-117
var ErrInvalidDepositLog = errors.New("invalid deposit log: unsupported data layout")

func validateDepositLog(data []byte) error {
	if len(data) != DepositLogLen {
		return ErrInvalidDepositLog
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
		return ErrInvalidDepositLog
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
		return ErrInvalidDepositLog
	}
	return nil
}
```

**2026-12-13 verification: strict (`InvalidDepositLogErr` renamed to `ErrInvalidDepositLog`).**
- `validateDepositLog` checks `len(data) == 576`, parses all 5 offsets and all 5 sizes as full 256-bit `uint256` values via `SetBytes`, and compares with `CmpUint64`.
- `unpackDepositLog` then invokes `DepositABI.UnpackIntoInterface(&du, "DepositEvent", data)` (where `execution/abi/unpack.go:268-309` slices `output[begin : begin+length]` without requiring zero trailing padding) and concatenates `Pubkey || WithdrawalCredentials || Amount || Signature || Index`.
- Any failure returns an error to `merge.go:231-233`, rejecting the block. Satisfies H1–H6.

### evm2

`reth` replaced `revm` with `alloy-rs/evm2` (`v1.0.0`); `vendor/reth/crates/ethereum/evm/src/executor.rs` delegates block execution to `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:324` -> `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:40-57, 311-378`:

```rust
// vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:53-57, 358-378
const DEPOSIT_EVENT_FIELDS: [(usize, usize); 5] =
    [(160, 48), (256, 32), (320, 8), (384, 96), (512, 8)];
const DEPOSIT_EVENT_LENGTH: usize = 576;

fn extract_deposit_data(data: &[u8], out: &mut Vec<u8>) -> Result<(), String> {
    if data.len() != DEPOSIT_EVENT_LENGTH {
        return Err("invalid deposit event data length".to_string());
    }
    let word = |offset: usize| U256::from_be_slice(&data[offset..offset + 32]);
    for (index, (offset, _)) in DEPOSIT_EVENT_FIELDS.into_iter().enumerate() {
        if word(index * 32) != U256::from(offset) {
            return Err(alloc::format!("invalid offset for deposit field {index}"));
        }
    }
    out.reserve(DEPOSIT_BYTES_SIZE);
    for (index, (offset, size)) in DEPOSIT_EVENT_FIELDS.into_iter().enumerate() {
        if word(offset) != U256::from(size) {
            return Err(alloc::format!("invalid size for deposit field {index}"));
        }
        out.extend_from_slice(&data[offset + 32..offset + 32 + size]);
    }
    Ok(())
}
```

**2026-12-13 verification: strict, self-contained in `evm2`.**
- Checks `log.address == deposit_contract_address && log.topics().first() == Some(&DEPOSIT_EVENT_SIGNATURE_HASH)` (`execution.rs:345-346`).
- Checks `data.len() == 576` and compares every 32-byte offset and size word as a full `U256::from_be_slice`.
- `rejects_non_canonical_deposits` (`execution.rs:695-708`) verifies `BlockExecutionError::Validation(BlockValidationError::DepositRequestDecode(_))` on length, offset, and size errors. Satisfies H1–H6.

### ethrex

`vendor/ethrex/crates/common/types/requests.rs:99-118, 149-256`, called by LEVM block execution at `vendor/ethrex/crates/vm/backends/levm/mod.rs:13077, 19700-19722`:

```rust
// vendor/ethrex/crates/common/types/requests.rs:166-206
        const WORD: usize = 32;
        const U32_TAIL: usize = WORD - 4;

        const PUB_KEY_OFFSET: u32 = 160;
        const WITHDRAWAL_CREDENTIALS_OFFSET: u32 = 256;
        const AMOUNT_OFFSET: u32 = 320;
        const SIGNATURE_OFFSET: u32 = 384;
        const INDEX_OFFSET: u32 = 512;
        ...
        // Validate Offsets & Sizes
        for (i, (expected_offset, expected_size)) in OFFSETS.into_iter().zip(SIZES).enumerate() {
            let offset = fixed_bytes::<WORD>(data, i * WORD)?;
            let size = fixed_bytes::<WORD>(data, expected_offset as usize)?;
            if offset[U32_TAIL..] != expected_offset.to_be_bytes()
                || size[U32_TAIL..] != expected_size.to_be_bytes()
            {
                return None;
            }
        }
```

**2026-12-13 verification: partial-strict outlier (ignores upper 28 bytes of all 10 words).**
- `Deposit::from_abi_byte_array` checks `data.len() == 576` (line 150) and returns `None` (`EvmError::InvalidDepositRequest` -> `ChainError::InvalidBlock`, `crates/blockchain/error.rs:47`) when `offset[28..32]` or `size[28..32]` differs from canonical `{160, 256, 320, 384, 512}` / `{48, 32, 8, 96, 8}`.
- **Bug (H3 / H4b):** `U32_TAIL` is `WORD - 4 = 28`, so `offset[U32_TAIL..]` and `size[U32_TAIL..]` compare **only the last 4 bytes** of each 32-byte word and never verify `offset[..28] == [0u8; 28]` or `size[..28] == [0u8; 28]`.
- Consequently, if any of the 5 offset words or 5 size words has non-zero high bytes in `[0..28]` (e.g., `data[0] = 0x01`, encoding `offset[0] = 2^248 + 160`), `ethrex` LEVM **accepts** the deposit log and extracts the fields from canonical positions, diverging from `besu`, `erigon`, `evm2`/`reth`, and `nethermind` (all of which reject).
- Notably, `ethrex`'s own separate stateless guest implementation (`vendor/ethrex/crates/guest-program-v2/crates/stateless/src/requests.rs:64-71, 254-277`) validates all 32 bytes via `word_is` (`high.iter().all(|byte| *byte == 0)`) and explicitly tests `bad[offset] = 1` in `every_deviation_from_the_layout_is_refused`, contradicting LEVM's production path in `crates/common/types/requests.rs`.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/ExecutionRequests/ExecutionRequestsProcessor.cs:194-280`:

```csharp
// ExecutionRequestsProcessor.cs:234-280
private static void DecodeDepositRequest(Block block, LogEntry log, Span<byte> buffer)
{
    ValidateDepositEventLayout(block, log.Data);
    int offset = 0;

    CopyDepositEventField(log.Data, DepositEventPubkeyOffset, ExecutionRequestExtensions.PublicKeySize, buffer, ref offset);
    CopyDepositEventField(log.Data, DepositEventWithdrawalCredentialsOffset, ExecutionRequestExtensions.WithdrawalCredentialsSize, buffer, ref offset);
    CopyDepositEventField(log.Data, DepositEventAmountOffset, ExecutionRequestExtensions.AmountSize, buffer, ref offset);
    CopyDepositEventField(log.Data, DepositEventSignatureOffset, ExecutionRequestExtensions.SignatureSize, buffer, ref offset);
    CopyDepositEventField(log.Data, DepositEventIndexOffset, ExecutionRequestExtensions.IndexSize, buffer, ref offset);
}

private static void ValidateDepositEventLayout(Block block, byte[] data)
{
    if (data.Length != DepositEventDataLength)
    {
        throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout($"Deposit event data length does not match, expected {DepositEventDataLength}, got {data.Length}."));
    }

    ValidateDepositEventWord(block, data, 0 * AbiWordSize, DepositEventPubkeyOffset, "pubkey offset");
    ValidateDepositEventWord(block, data, 1 * AbiWordSize, DepositEventWithdrawalCredentialsOffset, "withdrawal credentials offset");
    ValidateDepositEventWord(block, data, 2 * AbiWordSize, DepositEventAmountOffset, "amount offset");
    ValidateDepositEventWord(block, data, 3 * AbiWordSize, DepositEventSignatureOffset, "signature offset");
    ValidateDepositEventWord(block, data, 4 * AbiWordSize, DepositEventIndexOffset, "index offset");

    ValidateDepositEventWord(block, data, DepositEventPubkeyOffset, ExecutionRequestExtensions.PublicKeySize, "pubkey size");
    ValidateDepositEventWord(block, data, DepositEventWithdrawalCredentialsOffset, ExecutionRequestExtensions.WithdrawalCredentialsSize, "withdrawal credentials size");
    ValidateDepositEventWord(block, data, DepositEventAmountOffset, ExecutionRequestExtensions.AmountSize, "amount size");
    ValidateDepositEventWord(block, data, DepositEventSignatureOffset, ExecutionRequestExtensions.SignatureSize, "signature size");
    ValidateDepositEventWord(block, data, DepositEventIndexOffset, ExecutionRequestExtensions.IndexSize, "index size");
}

private static void ValidateDepositEventWord(Block block, byte[] data, int dataOffset, int expectedValue, string name)
{
    ReadOnlySpan<byte> word = data.AsSpan(dataOffset, AbiWordSize);
    if (!word.Slice(0, AbiWordSize - sizeof(uint)).IsZero()
        || BinaryPrimitives.ReadUInt32BigEndian(word.Slice(AbiWordSize - sizeof(uint), sizeof(uint))) != (uint)expectedValue)
    {
        throw new InvalidBlockException(block, BlockErrorMessages.InvalidDepositEventLayout($"Deposit event {name} does not match, expected {expectedValue}, got {new UInt256(word, isBigEndian: true)}."));
    }
}
```

**2026-12-13 verification: refactored and strictly spec-aligned.**
- Nethermind replaced its May 2026 `_abiEncoder.Decode(AbiEncodingStyle.None, ...)` call with explicit canonical layout checks (`ValidateDepositEventLayout` + `ValidateDepositEventWord`), specifically to reject non-canonical shapes like swapped field blocks (`SwappedPubkeyAndCredentialsBlocks`, `SwappedAmountAndSignatureBlocks`) that generic ABI decoders accept.
- `ValidateDepositEventWord` explicitly checks that the upper 28 bytes are zero (`word.Slice(0, AbiWordSize - sizeof(uint)).IsZero()`) and the lower 4 bytes match `expectedValue`, tested by `DepositEventLayoutMutation.OffsetHighBitsSet` in `vendor/nethermind/src/Nethermind/Nethermind.Consensus.Test/ExecutionProcessorTests.cs:284-377`.
- Rejects non-canonical logs with `InvalidBlockException`. Satisfies H1–H6.

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1: topic/address match | ✓ `ParseDepositLogs` (`state_processor.go:561`) | ✓ `isDepositEvent` (`DepositRequestProcessor.java:67`) | ✓ `ParseDepositLogs` (`eip6110.go:127`) | ✓ `parse_deposit_requests_from_receipts` (`execution.rs:345`) | ✓ `from_deposit_receipts` (`requests.rs:107-111`) | ✓ `ProcessDeposits` (`ExecutionRequestsProcessor.cs:211`) |
| H2: length == 576 check | ✓ `deposit.go:29` | ✓ `validateLogLength` (`DepositLogDecoder.java:92`) | ✓ `eip6110.go:67` | ✓ `execution.rs:361` | ✓ `requests.rs:150` | ✓ `ExecutionRequestsProcessor.cs:248` |
| H3: full 256-bit field sizes `{48,32,8,96,8}` | **✗ NOT validated** | ✓ `validateSizes` (`toBigInteger`) | ✓ `uint256.SetBytes` (`eip6110.go:84-96`) | ✓ `U256::from_be_slice` (`execution.rs:372`) | **✗ low 32 bits only (`U32_TAIL..` ignores `[0..28]`)** | ✓ `ValidateDepositEventWord` (`IsZero` + `uint32`) |
| H4a: ABI offset low bits `{160,256,320,384,512}` | **✗ NOT validated** | ✓ `validateOffsets` (`toBigInteger`) | ✓ `uint256.SetBytes` (`eip6110.go:70-82`) | ✓ `U256::from_be_slice` (`execution.rs:366`) | ✓ `offset[28..32]` checked (`requests.rs:201`) | ✓ `ValidateDepositEventWord` (`ExecutionRequestsProcessor.cs:253-257`) |
| H4b: ABI offset upper 28 zero bytes (`[0..28]`) | **✗ NOT validated** | ✓ `toBigInteger` checks all 32 bytes | ✓ `uint256.SetBytes` checks all 32 bytes | ✓ `U256::from_be_slice` checks all 32 bytes | **✗ NOT validated (`offset[..28]` ignored)** | ✓ `word.Slice(0, 28).IsZero()` (`ExecutionRequestsProcessor.cs:269`) |
| H5: output order `pubkey\|\|creds\|\|amount\|\|sig\|\|index` | ✓ `deposit.go:44-63` | ✓ `DepositLogDecoder.java:89` | ✓ `eip6110.go:109-114` | ✓ `execution.rs:375` | ✓ `requests.rs:236-251` | ✓ `ExecutionRequestsProcessor.cs:239-243` |
| H6: LE byte preservation & non-zero padding tolerated | ✓ raw `copy` | ✓ `slice` | ✓ `DepositABI` + slice | ✓ `extend_from_slice` | ✓ `from_le_bytes` / `to_le_bytes` | ✓ `CopyDepositEventField` |

### Strictness summary

| Strictness | Clients (2026-12-13) | Behavior on malformed 576-byte deposit log |
|---|---|---|
| Full 256-bit strict | `besu`, `erigon`, `reth` (`evm2`), `nethermind` | Reject block (`InvalidDepositLogLayoutException` / `ErrInvalidDepositLog` / `DepositRequestDecode` / `InvalidBlockException`) |
| Partial 32-bit strict | `ethrex` (LEVM) | Rejects low-32-bit offset/size errors; **accepts** non-zero bytes `[0..28]` in any offset or size word |
| Length-only permissive | `geth` | Accepts any 576-byte payload; silently extracts fixed canonical slices |

## Empirical tests

### Re-run of existing `items/106/fixture/` probes (2026-12-14)

The existing `fixture/` scripts (`make_logs.py`, `erigon_check.go`, `ethrex_check.rs`, inlining the May 2026 parsers) were re-executed and confirmed unchanged source logic in `geth` and `erigon`, and confirmed `ethrex`'s low-32-bit rejection of T2.1 (`offset[0] = 192`):

```
$ python3 items/106/fixture/make_logs.py
Difference (bytes 0-31 only):
  canonical offset[0] = 160
  malformed offset[0] = 192
What geth reads from the malformed log (blind extraction at b=192):
  pubkey: 010101...01 (== PUBKEY: True)
Divergence:
  geth:   ACCEPTS malformed log (no offset check), extracts correct data
  erigon/besu/ethrex: REJECT (offset[0]=192 != expected 160)

$ go run items/106/fixture/erigon_check.go
  geth:   canonical -> <nil> (len=192), malformed -> <nil> (len=192), results identical: true
  erigon: canonical -> <nil>, malformed -> invalid deposit log: unsupported data layout

$ cargo run --manifest-path items/106/fixture/Cargo.toml --bin ethrex_check
  geth:   malformed -> OK (192 bytes): 0101...
  ethrex: malformed -> None (rejected: offset[0]=192 != 160)
```

In addition, an inline Python check against `ethrex`'s exact `offset[U32_TAIL..]` (`[28..32]`) predicate on `canonical_log.bin` mutated with `data[0] = 0x01` (`offset[0] = 0x0100...00a0`) verified that `ethrex`'s LEVM check returns `True` (accepts) while full 256-bit word comparison returns `False` (rejects). (Compiled Rust binaries were cleaned after testing via `cargo clean`.)

Note: Full multi-client block-level execution of F1–F3 against live node binaries has not yet been executed in a differential harness (`status: source-code-reviewed`).

### Executable F-vectors

#### F1 — Non-canonical ABI offset low bits with canonical field data (5-vs-1 split: `geth`)

- **Pre-state**: Prague-activated (or Osaka/Amsterdam) custom chain where `DEPOSIT_CONTRACT_ADDRESS` (`0x00000000219ab540356cbb839cbe05303d7705fa`) holds bytecode emitting `DepositEvent` (`topics[0] = 0x649bbc62d0e31342afea4e5cd82d4049e7e1ee912fc0889aa790803be39038c5`) with a custom 576-byte payload; sender account funded with `10^18` wei.
- **Trigger**: Transaction calling the deposit contract, which executes `LOG1` with `topics[0] = 0x649bbc62...38c5` and 576 bytes of data matching `fixture/malformed_log.bin`:
  - `[0:32]` = `0x00000000000000000000000000000000000000000000000000000000000000c0` (`192`, non-canonical; spec requires `160`)
  - `[32:160]` = canonical offsets `{256, 320, 384, 512}`
  - `[160:576]` = canonical length words `{48, 32, 8, 96, 8}` and fields (`pubkey = 0x01*48`, `creds = 0x02*32`, `amount = 0x0040597307000000`, `sig = 0x03*96`, `index = 0x0700000000000000`).
- **Per-client expected outcome**:
  - `geth`: Accepts block; `DepositLogToRequest` ignores `data[0:32]` and extracts 192-byte deposit request.
  - `besu`: Rejects block (`InvalidDepositLogLayoutException: Invalid pubKey offset: expected 160, but got 192`).
  - `erigon`: Rejects block (`ErrInvalidDepositLog`).
  - `reth` (`evm2`): Rejects block (`BlockValidationError::DepositRequestDecode("invalid offset for deposit field 0")`).
  - `ethrex`: Rejects block (`EvmError::InvalidDepositRequest` -> `ChainError::InvalidBlock`, since low 4 bytes `0x000000c0 != 0x000000a0`).
  - `nethermind`: Rejects block (`InvalidBlockException`).
- **Divergence claim**: Block acceptance fork (5 reject vs. `geth` accepts) and differing `header.requestsHash`.

#### F2 — Shifted field layout / invalid size word with `len == 576` (5-vs-1 split: `geth`)

- **Pre-state**: Same as F1.
- **Trigger**: Transaction emitting a 576-byte `DepositEvent` where either:
  - **(F2a)** fields are packed in swapped order (e.g., `withdrawal_credentials` at offset `160` and `pubkey` at offset `224`, with offsets `[224, 160, 320, 384, 512]`), or
  - **(F2b)** offsets are canonical `{160, 256, 320, 384, 512}` but `pubkey_size` at `[160:192]` is `64` instead of `48`.
- **Per-client expected outcome**:
  - `geth`: Accepts block; blind-extracts 48 bytes from `[192:240]` and 32 bytes from `[288:320]` (in F2a, extracting `withdrawal_credentials` + padding as `pubkey`, corrupting `deposit_request_data`).
  - `besu`, `erigon`, `reth` (`evm2`), `ethrex`, `nethermind`: All 5 reject the block.
- **Divergence claim**: Block acceptance fork and corrupted `deposit_request_data` -> `header.requestsHash` mismatch in `geth` vs. invalid block in the other 5.

#### F3 — High-28-bytes-polluted offset or size word (4-vs-2 split: `geth` + `ethrex`)

- **Pre-state**: Same as F1.
- **Trigger**: Transaction emitting a 576-byte `DepositEvent` derived from `fixture/canonical_log.bin` with byte `data[0]` flipped from `0x00` to `0x01` (or any non-zero byte in `[0..28]` of any of the 5 offset words or 5 size words):
  - `[0:32]` = `0x01000000000000000000000000000000000000000000000000000000000000a0` (`2^248 + 160`; trailing 4 bytes `[28..32]` are `0x000000a0 = 160`)
  - `[32:576]` = identical to `fixture/canonical_log.bin`.
- **Per-client expected outcome**:
  - `geth`: Accepts block; `DepositLogToRequest` skips `[0:32]` and emits the 192-byte deposit request into `requestsHash`.
  - `ethrex` (LEVM): Accepts block; `Deposit::from_abi_byte_array` only checks `offset[28..32] == 160u32.to_be_bytes()`, ignores `data[0] = 0x01`, and emits the 192-byte deposit request into `requestsHash`. (Note: `ethrex`'s `guest-program-v2` stateless verifier rejects via `word_is`, diverging from its own LEVM node.)
  - `besu`: Rejects block (`InvalidDepositLogLayoutException` via `BigInteger` comparison).
  - `erigon`: Rejects block (`ErrInvalidDepositLog` via `uint256.SetBytes`).
  - `reth` (`evm2`): Rejects block (`BlockValidationError::DepositRequestDecode` via `U256::from_be_slice`).
  - `nethermind`: Rejects block (`InvalidBlockException` via `!word.Slice(0, 28).IsZero()`).
- **Divergence claim**: **4-vs-2 consensus fork** (`geth` and `ethrex` accept the block with non-empty deposit request in `header.requestsHash`; `besu`, `erigon`, `reth`/`evm2`, and `nethermind` reject the block as invalid).

### Additional coverage matrix (T1 / T3 / N1)

- **T1.1 (canonical valid deposit log)**: Canonical 576-byte payload; all six produce identical 192-byte `deposit_request_data`.
- **T2.4 (length != 576)**: 575 or 577 bytes; all six reject.
- **T3.1 / T3.2 (zero / 0xFF data with non-zero trailing padding)**: All six tolerate non-zero ABI padding bytes after `pubkey`, `amount`, and `index`.
- **N1.1–N1.3 (no deposit logs / wrong emitter address / wrong `topics[0]`)**: All six skip and produce empty deposits.

## Conclusion

**Two overlapping dormant divergences confirmed (`impact: synthetic-state`, `splits: [geth, ethrex]`):**

1. **`geth` (`core/types/deposit.go:28-64`)** still validates only `len(data) == 576` and blind-copies from fixed offsets without checking any ABI offset or size words (**5-vs-1 split** against `besu`, `erigon`, `reth`/`evm2`, `ethrex`, and `nethermind` on F1/F2).
2. **`ethrex` (`crates/common/types/requests.rs:166-206`)** validates only the trailing 4 bytes (`[28..32]`) of each 32-byte offset word and each 32-byte size word, ignoring the upper 28 bytes `[0..28]`. On any 576-byte log with non-zero high bytes in an offset or size word (F3), both `geth` and `ethrex` accept the block while `besu`, `erigon`, `reth`/`evm2`, and `nethermind` reject it (**4-vs-2 split**).
3. **`reth` (`evm2 v1.0.0`)** and **`nethermind`** are both fully strict on the 2026-12-13 pins: `evm2::block::ethereum::execution::extract_deposit_data` checks all 32 bytes via `U256::from_be_slice`, and `nethermind`'s refactored `ValidateDepositEventWord` checks all 32 bytes directly without relying on a generic ABI decoder.

Mainnet reachability remains **none** (`synthetic-state`) because mainnet's deposit contract is fixed and verified to emit canonical ABI layouts with zero high bytes. Full differential block execution of F1–F3 across all six clients remains pending (`status: source-code-reviewed`).
