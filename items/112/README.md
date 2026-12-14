---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: []
eips: [EIP-2718, EIP-7702, EIP-8141]
splits: [erigon, ethrex, nethermind]
# main_md_summary: erigon, ethrex, and nethermind parse EIP-8141 tx type 0x06 (fork-gated off on mainnet/Prague/Osaka/Amsterdam); ethrex also parses 0x7d/0x7e for L2 (erigon 0x05 AA removed) — custom-chain extensions
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 112: EIP-2718 typed transaction RLP boundary at Prague

## Summary

EIP-2718 (`vendor/EIPs/EIPS/eip-2718.md:29-35, 71-73`) specifies that a typed
transaction starts with a single-byte `TransactionType` prefix in `[0, 0x7f]`
followed by `TransactionPayload`, while legacy transactions start with a byte in
`[0xc0, 0xfe]` (`0xff` is reserved as an extension sentinel). Type `0x00` is not
assigned as a typed envelope; legacy transactions are bare RLP lists.

At Prague (and Osaka / Amsterdam), the standardized Ethereum mainnet type
prefixes are:

- `0x01` AccessList (EIP-2930)
- `0x02` DynamicFee (EIP-1559)
- `0x03` Blob (EIP-4844)
- `0x04` SetCode (EIP-7702)

Higher type bytes (`0x05`–`0x7f`) are NOT live on Ethereum mainnet at Prague,
Osaka, or Amsterdam. In particular, EIP-8141 (`vendor/EIPs/EIPS/eip-8141.md:36`)
proposes `FRAME_TX_TYPE = 0x06`. A transaction with a reserved or unscheduled
type byte accepted by some clients but rejected by others diverges at the
parser layer and, if enabled on a custom chain, diverges the block/transactions
root.

**Historical context (May 2026 pins):** On the May 2026 checkouts, `impact` was
`custom-chain` with `splits: [erigon, ethrex]`: `erigon` parsed `0x05 =
AccountAbstractionTxType` (RIP-7560 / Polygon zkEVM, gated off on mainnet by
`chainConfig.AllowAA = false` / `--aa`), `ethrex` parsed `0x7d` (`FeeToken`) and
`0x7e` (`Privileged`) unconditionally (and decoded `0x00` in the non-list path as
`LegacyTransaction`), while `geth`, `besu`, `nethermind`, and `revm`/`reth`
accepted only `[0x01, 0x04]`.

**2026-12-13 re-verification across all six clients (`reth` migrated to
`evm2` v1.0.0):** The parser-layer divergence remains active, but the active
splitter set shifted from `[erigon, ethrex]` to **`[erigon, ethrex,
nethermind]`** due to three major upstream changes:

1. **Erigon removed `0x05` (`AccountAbstractionTxType` / `--aa`), and added
   `0x06` (`FrameTxType`, EIP-8141) plus `RegisterTxType`:** `0x05` is now
   rejected at parse time across all 6 clients (unless externally registered via
   `RegisterTxType`). `0x06` parses unconditionally at `UnmarshalTransactionFromBinary`,
   and is gated at txpool and execution by `rules.IsBogota` (`bogotaTime`, off on
   mainnet, Prague, Osaka, and Amsterdam).
2. **Nethermind added `0x06` (`TxType.FrameTx`, EIP-8141):** `TxDecoder` now
   registers `FrameTxDecoder` for type `0x06`, shifting `nethermind` into the
   splitter set. Txpool, validator, and processor gate `0x06` behind
   `spec.IsEip8141Enabled` (`Eip8141TransitionTimestamp` / `Eip8141Prototype`, off
   on mainnet, Prague, Osaka, Amsterdam, and even `Bogota`).
3. **Ethrex added `0x06` (`Frame`, EIP-8141), closed `0x00` envelope acceptance,
   and gated `0x7d`/`0x7e` on L1:** `ethrex` now parses `[0x01..0x04]`, `0x06`
   (`Frame`), `0x7d` (`FeeToken`), and `0x7e` (`Privileged`); `EnvelopeTxType`
   now explicitly rejects `0x00` (`decode_unfinished` and `decode_canonical`); L1
   mempool, payload builder, and block import (`validate_l1_transaction_types`)
   reject `0x7d`/`0x7e` via `is_l2_only()`; and `0x06` is gated behind
   `Fork::Hegota` (`hegota_time`, off on mainnet, Prague, Osaka, and Amsterdam).
   (Minor `decode_canonical` detail: `*tx_type < 0x7f` omits `0x7f`, which still
   fails inside `LegacyTransaction::decode`.)
4. **`geth`, `besu`, and `reth`/`evm2`** strictly accept only `[0x01, 0x04]` +
   legacy, rejecting `0x00`, `0x05`, `0x06`, `0x7d`, `0x7e`, and `0x7f` at parse
   time.

**Mainnet impact: none.** On Ethereum mainnet (Prague, Osaka, BPO1/BPO2, and
Amsterdam), all six clients reject `0x05`, `0x06`, `0x7d`, and `0x7e` before state
transition (`geth`, `besu`, `reth` at decode; `erigon`, `ethrex`, `nethermind`
via fork/L1 gates).

**Custom-chain impact:** Parser-layer divergence exists unconditionally for
`0x06` (`erigon`, `ethrex`, `nethermind` parse vs `geth`, `besu`, `reth` reject)
and `0x7d`/`0x7e` (`ethrex` parses vs the other 5 reject). Execution-layer
divergence occurs on EIP-8141 devnets/custom chains (where fork-gating names
also differ: `bogotaTime` in erigon, `hegota_time`/`bogotaTime` in ethrex,
`eip8141TransitionTimestamp` in nethermind) and on ethrex L2 chains (`0x7d`/`0x7e`).

## Question

For EIP-2718 typed transaction parsing across Prague, Osaka, and Amsterdam on the
2026-12-13 client pins, do all six clients agree on:

1. Accepting standardized type bytes `[0x01, 0x04]` (the four Prague/Osaka/Amsterdam tx types)?
2. Rejecting reserved/unscheduled type bytes `[0x05, 0x7f]` — specifically `0x05` (historical AA), `0x06` (EIP-8141 FrameTx), and `0x7d`/`0x7e` (ethrex L2)?
3. Rejecting type byte `0x00` as a typed envelope?
4. Rejecting trailing bytes after canonical RLP?
5. Dispatching `[0x80, 0xff]` legacy bytes correctly (`>= 0xc0` starts an RLP list, indicating a legacy tx)?

The audit also records where each client gates non-mainnet or upcoming tx types
(fork timestamp, L1/L2 mode, or runtime registry).

## Hypotheses

- **H1.** All six clients accept the four standardized mainnet types `[0x01, 0x04]`.
- **H2.** All six reject unscheduled/reserved type bytes `[0x05, 0x7f]` — including `0x05`, `0x06` (EIP-8141), and `0x7d`/`0x7e` — at the parsing or admission/execution layer on Ethereum mainnet.
- **H3.** All six reject type byte `0x00` in typed-envelope paths.
- **H4.** All six reject trailing bytes after canonical RLP.
- **H5.** All six dispatch `>= 0xc0` bytes to the legacy RLP decoder.

## Findings

H1, H3, H4, and H5 are satisfied across all six clients on the 2026-12-13 pins
(notably, `ethrex` closed its historical May 2026 `0x00`-in-typed-envelope
gap). **H2 exposes active parser-layer and custom-chain divergence** on
`0x06` (`erigon`, `ethrex`, `nethermind`) and `0x7d`/`0x7e` (`ethrex`), while
`0x05` AA support in `erigon` has been removed upstream.

### geth

`vendor/go-ethereum/core/types/transaction.go:37, 50-54, 185-243`:

```go
// UnmarshalBinary decodes the canonical encoding of transactions.
// It supports legacy RLP transactions and EIP-2718 typed transactions.
func (tx *Transaction) UnmarshalBinary(b []byte) error {
	if len(b) > 0 && b[0] > 0x7f {
		// It's a legacy transaction.
		var data LegacyTx
		if err := rlp.DecodeBytes(b, &data); err != nil {
			return err
		}
		if err := validateDecoded(&data); err != nil {
			return err
		}
		tx.setDecoded(&data, uint64(len(b)))
		return nil
	}
	// It's an EIP-2718 typed transaction envelope.
	inner, err := tx.decodeTyped(b)
	if err != nil {
		return err
	}
	tx.setDecoded(inner, uint64(len(b)))
	return nil
}

// decodeTyped decodes a typed transaction from the canonical format.
func (tx *Transaction) decodeTyped(b []byte) (TxData, error) {
	if len(b) <= 1 {
		return nil, errShortTypedTx
	}
	var inner TxData
	switch b[0] {
	case AccessListTxType:
		inner = new(AccessListTx)
	case DynamicFeeTxType:
		inner = new(DynamicFeeTx)
	case BlobTxType:
		inner = new(BlobTx)
	case SetCodeTxType:
		inner = new(SetCodeTx)
	default:
		return nil, ErrTxTypeNotSupported
	}
	if err := inner.decode(b[1:]); err != nil {
		return nil, err
	}
	if err := validateDecoded(inner); err != nil {
		return nil, err
	}
	return inner, nil
}
```

- `b[0] > 0x7f` at line 186 dispatches legacy txs (with `rlp.DecodeBytes` rejecting trailing bytes).
- The `switch b[0]` at lines 213-224 covers exactly `0x01`–`0x04`; `0x00`, `0x05`, `0x06` (EIP-8141), `0x7d`, `0x7e`, and `0x7f` all return `ErrTxTypeNotSupported`.
- `validateDecoded` (lines 234-243) enforces `BitLen() <= 256` on `v, r, s` and non-legacy `chainID`.

✓ H1, H2, H3, H4, H5.

### besu

`vendor/besu/datatypes/src/main/java/org/hyperledger/besu/datatypes/TransactionType.java:22-33, 42-77, 122-128` and `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/encoding/TransactionDecoder.java:37-44, 75-163, 209-232`:

```java
public enum TransactionType {
  FRONTIER(0xf8, 0x00),
  ACCESS_LIST(0x01),
  EIP1559(0x02),
  BLOB(0x03),
  DELEGATE_CODE(0x04);
```

- `TransactionType` defines only `FRONTIER`, `ACCESS_LIST (0x01)`, `EIP1559 (0x02)`, `BLOB (0x03)`, and `DELEGATE_CODE (0x04)` — no `0x05`, `0x06`, `0x7d`, or `0x7e`.
- `TransactionDecoder.TRANSACTION_DECODERS` (`lines 37-43`) maps `FRONTIER`, `ACCESS_LIST`, `EIP1559`, `BLOB`, and `getDecoder` (`lines 213-216`) handles `DELEGATE_CODE`.
- Any unassigned byte (`0x00`, `0x05`, `0x06`, `0x7d`, `0x7e`, `0x7f`) returns `Optional.empty()` from `TransactionType.fromOpaque` (`lines 122-128`). In `decodeTransaction` (`lines 104-106`) it throws `IllegalArgumentException("Unsupported transaction type")`; in `decodeOpaqueBytes` (`lines 148-163`), `EncodingContext.BLOCK_BODY` rejects wrapped typed txs (`lines 158-161`) and non-block contexts fall through to `decodeRLP`, where `!rlpInput.nextIsList()` routes `< 0xc0` back into `decodeTransaction` to throw `"Unsupported transaction type"`.
- Note on legacy mapping (`TransactionType.java:43, 67-71`): `transactionTypeByOpaqueByte` populates `[0xc0, 0xfd]` (`i < Byte.toUnsignedInt(MAX_LEGACY_TX_OPAQUE_BYTE)` with `0xfe`); `0xfe` and `0xff` fall through `fromOpaque` to `decodeRLP`, where `0xfe` enters `FrontierTransactionDecoder` and `0xff` is rejected by `RLPDecodingHelpers.Kind.of`.
- `BytesValueRLPInput` (`vendor/besu/ethereum/rlp/src/main/java/org/hyperledger/besu/ethereum/rlp/BytesValueRLPInput.java:60-106`) defaults to `shouldFitExactly = true`, throwing `RLPException` on trailing bytes.

✓ H1, H2, H3, H4, H5.

### erigon

**Changes since May 2026:** Erigon **removed** `AccountAbstractionTxType` (`0x05`) and `--aa` / `AllowAA` completely, and **added** EIP-8141 `FrameTxType = 6` (`0x06`) plus an external `RegisterTxType` registry (`vendor/erigon/execution/types/tx_registry.go`).

`vendor/erigon/execution/types/transaction.go:51-58, 244-292`:

```go
const (
	LegacyTxType = iota
	AccessListTxType
	DynamicFeeTxType
	BlobTxType
	SetCodeTxType
	FrameTxType = 6
)

func UnmarshalTransactionFromBinary(data []byte, blobTxnsAreWrappedWithBlobs bool) (Transaction, error) {
	if len(data) <= 1 {
		return nil, fmt.Errorf("short input: %v", len(data))
	}
	if data[0] >= 0x80 {
		return DecodeTransaction(data)
	}
	s := rlp.NewBytesStream(data[1:])
	defer rlp.PutStream(s)
	var t Transaction
	switch data[0] {
	case AccessListTxType:
		t = &AccessListTx{}
	case DynamicFeeTxType:
		t = &DynamicFeeTransaction{}
	case BlobTxType:
		if blobTxnsAreWrappedWithBlobs {
			t = &BlobTxWrapper{}
		} else {
			t = &BlobTx{}
		}
	case SetCodeTxType:
		t = &SetCodeTransaction{}
	case FrameTxType:
		t = &FrameTransaction{}
		if blobTxnsAreWrappedWithBlobs {
			// ... FrameTxWrapper if wrapped
		}
	default:
		if spec, ok := registeredTxType(data[0]); ok {
			t = spec.New()
			break
		}
		return nil, ErrTxTypeNotSupported
	}
	if err := t.DecodeRLP(s); err != nil {
		return nil, err
	}
	if s.Remaining() != 0 {
		return nil, errTrailingBytes
	}
	return t, nil
}
```

- **Standard types `[0x01, 0x04]`**: accepted.
- **`0x05` (historical AA)**: removed; now hits `default` -> `ErrTxTypeNotSupported`.
- **`0x06` (`FrameTxType`, EIP-8141)**: **unconditionally parsed** by `UnmarshalTransactionFromBinary` (`lines 267-277`) and `DecodeTransaction` / `DecodeWrappedTransaction`.
- **`RegisterTxType` (`tx_registry.go:56-74`)**: allows external embedders to register extra type bytes in `[0x00, 0x7f]` not colliding with built-in types; in upstream Erigon, only tests call `RegisterTxType`.
- **Fork gating for `0x06`**:
  - Txpool (`vendor/erigon/txnprovider/txpool/frame_transactions.go:164-167`): `validateFrame` returns `txpoolcfg.TypeNotActivated` when `!p.isBogota()`.
  - Execution / block import: `FrameTransaction.AsMessage` (`vendor/erigon/execution/types/frame_transaction.go:554-556`) returns `ErrTxTypeNotSupported` when `!rules.IsBogota`, and `executeFrameTransaction` (`vendor/erigon/execution/protocol/frame_transaction.go:42-44`) returns `types.ErrTxTypeNotSupported` when `!rules.IsBogota || rules.IsAura`.
  - Mainnet (`vendor/erigon/execution/chain/spec/chainspecs/mainnet.json:1-52`): configures up to `osakaTime`, `bpo1Time`, and `bpo2Time`; `bogotaTime` is unset (`IsBogota == false` on mainnet, Prague, Osaka, and Amsterdam).
- **Other axes**: `0x00` hits `default` -> `ErrTxTypeNotSupported`; `data[0] >= 0x80` dispatches to `DecodeTransaction(data)` (with `DecodeRLPTransaction` rejecting wrapped bytes `>= 0x80` via `ErrInvalidTxType` at `transaction.go:187-189`); `s.Remaining() != 0` returns `errTrailingBytes` (`line 289`).

✓ H1, H3, H4, H5. ⚠ H2 — parser-layer accept of `0x06` (`FrameTxType`), gated by `IsBogota` (`bogotaTime`) at txpool and execution.

### evm2

`reth` replaced `revm` with `alloy-rs/evm2` v1.0.0 (`vendor/evm2`).

- **Parser layer (`vendor/reth`)**: `vendor/reth/crates/ethereum/primitives/src/lib.rs:19-31` defines `TransactionSigned = alloy_consensus::EthereumTxEnvelope<TxEip4844>` and `PooledTransactionVariant = alloy_consensus::EthereumTxEnvelope<TxEip4844WithSidecar<BlobTransactionSidecarVariant>>`. Block execution (`vendor/reth/crates/ethereum/evm/src/lib.rs:577`), RPC submission (`vendor/reth/crates/rpc/rpc-eth-types/src/utils.rs:55`), and txpool (`vendor/reth/crates/transaction-pool/src/traits.rs:1507`) all decode via `Decodable2718::decode_2718_exact`, which accepts only legacy (`>= 0xc0` list) and `[0x01, 0x04]` (`Eip2930`, `Eip1559`, `Eip4844`, `Eip7702`), rejecting `0x00`, `0x05`, `0x06`, `0x7d`, `0x7e`, `0x7f`, and trailing bytes.
- **Execution layer (`vendor/evm2`)**: `vendor/evm2/crates/evm2/src/ethereum/mod.rs:41-52` defines `TxEnvelope` with the exact five variants (`Legacy`, `Eip2930`, `Eip1559`, `Eip4844`, `Eip7702`), and `ethereum_tx_registry(spec_id)` (`lines 226-280`) registers handlers only for type bytes `0..=4` (invoked by `RethEvmFactory::tx_registry` in `vendor/reth/crates/ethereum/evm/src/factory.rs:423-428`). Unregistered type bytes yield `HandlerError::UnsupportedTransactionType(u8)` (`vendor/evm2/crates/evm2/src/evm/registry.rs:32-34`).

✓ H1, H2, H3, H4, H5.

### ethrex

`vendor/ethrex/crates/common/types/transaction.rs:350-439, 806-849, 1006-1048, 2801-2851, 3836-3866`:

```rust
#[derive(Clone, Copy, Debug, PartialEq, Eq, Default)]
pub enum TxType {
    #[default]
    Legacy = 0x00,
    EIP2930 = 0x01,
    EIP1559 = 0x02,
    EIP4844 = 0x03,
    EIP7702 = 0x04,
    Frame = 0x06,
    FeeToken = 0x7d,
    Privileged = 0x7e,
}
```

- **Parser layer**:
  - `TxType` and `EnvelopeTxType` accept `[0x01, 0x04]` PLUS **`0x06` (`Frame`, EIP-8141)**, **`0x7d` (`FeeToken`)**, and **`0x7e` (`Privileged`)**.
  - **Improvement since May 2026 (`0x00` fix):** `EnvelopeTxType::from_type_byte` (`lines 844-848, 2820-2831`) now **explicitly rejects `0x00`** across `P2PTransaction::decode_unfinished` (`line 407`), `Transaction::decode_unfinished` (`line 1019`), and `Transaction::decode_canonical` (`line 3845`).
  - **Boundary note on `0x7f` in `decode_canonical` (`line 3840`):** `Some(tx_type) if *tx_type < 0x7f =>` uses strict `< 0x7f` instead of `<= 0x7f`, so byte `0x7f` falls into `LegacyTransaction::decode(bytes)` (which still fails at RLP list decoding because `0x7f < 0xc0`, rather than `"Invalid transaction type: 127"`).
  - Trailing bytes are rejected by `ethrex_rlp` (`RLPDecode::decode`).
- **Fork and L1/L2 gating**:
  - **L2 types `0x7d` (`FeeToken`) and `0x7e` (`Privileged`)**: now explicitly rejected on `BlockchainType::L1` via `TxType::is_l2_only()` (`lines 2840-2850`) at mempool admission (`vendor/ethrex/crates/blockchain/blockchain.rs:9335-9337`, `MempoolError::L2OnlyTransactionType`), block import (`validate_l1_transaction_types` at `blockchain.rs:4428-4440`, called at `4494, 4585`, returning `InvalidBlockError::UnsupportedTransactionType`), and payload building (`vendor/ethrex/crates/blockchain/payload.rs:3080-3086`).
  - **EIP-8141 `0x06` (`Frame`)**: gated behind **`Fork::Hegota`** (`hegota_time`, also accepting `hezeTime`/`bogotaTime` aliases in `genesis.rs`) at mempool admission (`blockchain.rs:9366-9368`, `MempoolError::FrameTxPreFork`) and execution (`vendor/ethrex/crates/vm/levm/src/vm.rs:2873-2877`, `TxValidationError::FrameTxPreFork`).
  - Mainnet (`vendor/ethrex/cmd/ethrex/networks/mainnet/genesis.json:1-57`): sets up to `osakaTime`, `bpo1Time`, and `bpo2Time`; `hegotaTime` is unset (`Fork::Hegota` inactive on mainnet, Prague, Osaka, and Amsterdam).

✓ H1, H3, H4, H5. ⚠ H2 — parser-layer accept of `0x06` (`Frame`, gated by `Fork::Hegota`) and `0x7d`/`0x7e` (`FeeToken`/`Privileged`, gated on L1 by `is_l2_only()`).

### nethermind

**Change since May 2026:** Nethermind **added EIP-8141 `TxType.FrameTx = 6` (`0x06`)**, shifting Nethermind from strict `[0x01, 0x04]` parsing into the splitter set at the parser/custom-chain layer.

`vendor/nethermind/src/Nethermind/Nethermind.Core/TxType.cs:6-14` and `vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoder.cs:108-209`:

```csharp
public enum TxType : byte
{
    Legacy = 0,
    AccessList = 1,
    EIP1559 = 2,
    Blob = 3,
    SetCode = 4,
    FrameTx = 6,
}
```

```csharp
RegisterDecoder(TxType.Legacy, new LegacyTxDecoder(factory));
RegisterDecoder(TxType.AccessList, new AccessListTxDecoder(factory));
RegisterDecoder(TxType.EIP1559, new EIP1559TxDecoder(factory));
RegisterDecoder(TxType.Blob, new BlobTxDecoder(factory));
RegisterDecoder(TxType.SetCode, new SetCodeTxDecoder(factory));
RegisterDecoder(TxType.FrameTx, new FrameTxDecoder(factory));
```

- **Parser layer**: `TxDecoder` registers `Legacy`, `AccessList (0x01)`, `EIP1559 (0x02)`, `Blob (0x03)`, `SetCode (0x04)`, and **`FrameTx (0x06)`**. Unregistered type bytes (`0x05`, `0x7d`, `0x7e`, `0x7f`) throw `RlpReaderException("Unknown transaction type ...")` in `GetDecoder` (`TxDecoder.cs:142-145`). Type `0x00` inside an envelope throws `RlpReaderException` via `ThrowIfLegacy` (`TxDecoder.cs:126-136, 183, 200`). Trailing bytes are rejected by `reader.CheckEnd()` / `payload.CheckEnd()` (`TxDecoder.cs:191, 206`). When `skipTypedWrapping` is set, `first >= 0x80` (`first > Transaction.MaxTxType`) routes to `TxType.Legacy` (`TxDecoder.cs:174-178`).
- **Fork gating for `0x06` (`FrameTx`)**:
  - Mempool (`vendor/nethermind/src/Nethermind/Nethermind.TxPool/Filters/NotSupportedTxFilter.cs:37-42`): rejects `tx.SupportsFrames` with `AcceptTxResult.NotSupportedTxType` when `!_specProvider.GetCurrentHeadSpec().IsEip8141Enabled`.
  - Validator (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs:89-98`): `TxType.FrameTx` composite validator starts with `new ReleaseSpecTxValidator(static spec => spec.IsEip8141Enabled)`.
  - Execution (`vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:281-290` & `TransactionProcessorBase.FrameTx.cs:113-116`): `ExecuteFrameTx` rejects when `!spec.IsEip8141Enabled` (`MalformedTransaction`).
  - Spec config (`vendor/nethermind/src/Nethermind/Nethermind.Specs/ChainSpecStyle/ChainSpecBasedSpecProvider.cs:348`, `Forks/25_Amsterdam.cs`, `Forks/26_Bogota.cs`, `Forks/Eip8141Prototype.cs`): `IsEip8141Enabled` is controlled by `Eip8141TransitionTimestamp` (or `Eip8141Prototype` / `FramesDevnet1` specs). Neither mainnet (`foundation.json`), Prague, Osaka, Amsterdam, nor even `Bogota.cs` (`26_Bogota.cs:8-13`) enables `IsEip8141Enabled`.

✓ H1, H3, H4, H5. ⚠ H2 — parser-layer accept of `0x06` (`FrameTx`), gated by `spec.IsEip8141Enabled` at mempool, validator, and execution.

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1: accept `[0x01, 0x04]` | ✓ `transaction.go:213-221` | ✓ `TRANSACTION_DECODERS` + `DELEGATE_CODE` | ✓ `transaction.go:255-266` | ✓ `EthereumTxEnvelope` + `ethereum_tx_registry` | ✓ `EnvelopeTxType` (`0x01..0x04`) | ✓ `TxDecoder.cs:114-118` |
| H2: reject `[0x05, 0x7f]` on mainnet | ✓ `ErrTxTypeNotSupported` | ✓ `Unsupported transaction type` | ⚠ parses `0x06` (`FrameTxType`); `0x05` AA removed; `0x06` gated by `IsBogota` (`false` on mainnet/Amsterdam) | ✓ `decode_2718_exact` / `UnsupportedTransactionType` | ⚠ parses `0x06` (`Frame`, gated by `Fork::Hegota`) + `0x7d`/`0x7e` (rejected on L1 via `is_l2_only()`) | ⚠ parses `0x06` (`FrameTx`); gated by `IsEip8141Enabled` (`false` on mainnet/Amsterdam/Bogota) |
| H3: reject `0x00` envelope | ✓ `decodeTyped -> default` | ✓ `fromOpaque(0x00)` empty | ✓ `default -> ErrTxTypeNotSupported` | ✓ `decode_2718_exact` rejects | ✓ `EnvelopeTxType::from_type_byte` rejects `0x00` | ✓ `ThrowIfLegacy` (`TxDecoder.cs:126-136`) |
| H4: reject trailing bytes | ✓ `rlp.DecodeBytes` strict | ✓ `BytesValueRLPInput` `shouldFitExactly` | ✓ `s.Remaining() != 0` (`errTrailingBytes`) | ✓ `decode_2718_exact` strict | ✓ `RLPDecode::decode` strict | ✓ `reader.CheckEnd()` / `payload.CheckEnd()` |
| H5: `>= 0xc0` to legacy | ✓ `b[0] > 0x7f` | ✓ `fromOpaque` + `!nextIsList()` | ✓ `data[0] >= 0x80 -> DecodeTransaction` | ✓ `decode_2718_exact` | ✓ `is_list` / fallback in `decode_canonical` | ✓ `first >= 0xc0` (or `> 0x7f` unwrapped) |

### Non-mainnet type-byte support summary (2026-12-13)

| Client | Extra type bytes parsed | Gating mechanism | Mainnet (Prague/Osaka/Amsterdam) impact |
|---|---|---|---|
| geth | none | n/a | none |
| besu | none | n/a | none |
| erigon | `0x06` (`FrameTxType`, EIP-8141); plus `RegisterTxType` hook | `rules.IsBogota` (`bogotaTime`, and `!rules.IsAura`); `0x05` AA removed | none on mainnet (`bogotaTime` unset) |
| evm2 / reth | none | n/a | none |
| ethrex | `0x06` (`Frame`, EIP-8141), `0x7d` (`FeeToken`), `0x7e` (`Privileged`) | `0x06`: `Fork::Hegota` (`hegota_time`); `0x7d`/`0x7e`: `is_l2_only()` rejected on `BlockchainType::L1` | none on mainnet (`hegota_time` unset; L1 mode active) |
| nethermind | `0x06` (`FrameTx`, EIP-8141) | `spec.IsEip8141Enabled` (`Eip8141TransitionTimestamp` / `Eip8141Prototype`) | none on mainnet (`IsEip8141Enabled = false`) |

## Empirical tests

### Live Go probe runs (2026-12-14 against `vendor/go-ethereum` `v1.17.11-40-gd8087aba2`)

1. **`items/112/probe/check_2718_dispatch.go`** (`cd vendor/go-ethereum && go run ../../items/112/probe/check_2718_dispatch.go`):
   - **Result:** `Done. Checks: 31  Failures: 0`
   - Confirms `geth` `v1.17.11-40-gd8087aba2` round-trips `[0x01, 0x04]`, rejects all tested reserved bytes (`0x00, 0x05, 0x06, 0x10, 0x7c, 0x7d, 0x7e, 0x7f`) with `types.ErrTxTypeNotSupported`, routes `b[0] in {0x80, 0xb7, 0xc0, 0xc1, 0xff}` to the legacy RLP decoder, rejects trailing bytes (`0xaa`), and rejects short inputs (`len <= 1`).
2. **`items/112/fixture/aa_tx_parse.go`** (`cd vendor/go-ethereum && go run ../../items/112/fixture/aa_tx_parse.go`):
   - **Result:** `geth` returns `ERROR — transaction type not supported` for `0x05` (`39` bytes). Note: the fixture's printed explanatory text for `erigon` reflects the historical May 2026 `AccountAbstractionTxType` (`0x05`) pin; on the 2026-12-13 pin, `erigon` removed `0x05` and instead dispatches `0x06` (`FrameTxType`).

### Fuzzing vectors

#### F1 — EIP-8141 FrameTx (`0x06`) parser-layer split and devnet fork-gate asymmetry

- **Pre-state:** Two-chain comparison: (A) canonical Ethereum mainnet genesis at Prague/Osaka/Amsterdam (`bogotaTime = null`, `hegota_time = None`, `Eip8141TransitionTimestamp = null`); (B) custom EIP-8141 devnet enabling `0x06` (`bogotaTime = 0` / `hegota_time = 0` / `eip8141TransitionTimestamp = 0`).
- **Trigger:** Canonical EIP-2718 bytes `0x06 || rlp([chain_id, nonce_keys?, nonce, sender, frames, signatures, fees, blob_versioned_hashes])` (matching a valid FrameTx envelope) submitted via block body (`engine_newPayload*`) or RLP decoder (`UnmarshalBinary` / `decode_2718_exact` / `decode_canonical`).
- **Per-client expected outcome:**
  - *Mainnet (Prague/Osaka/Amsterdam):* `geth`, `besu`, `reth` reject at parse time (`ErrTxTypeNotSupported` / `Unsupported transaction type` / decode error). `erigon`, `ethrex`, `nethermind` **parse** `0x06` at decode time, then reject at txpool/block validation (`ErrTxTypeNotSupported` / `FrameTxPreFork` / `MalformedTransaction`). All six reject the block.
  - *Custom EIP-8141 devnet:* `erigon`, `ethrex`, and `nethermind` parse and execute `0x06` (with different fork config keys: `bogotaTime`, `hegota_time`, `eip8141TransitionTimestamp`), whereas `geth`, `besu`, and `reth` reject `0x06` at parse time (`INVALID` payload / tx decode failure).
- **Divergence claim:** At the standalone parser layer, 3-vs-3 split (`[erigon, ethrex, nethermind]` vs `[geth, besu, reth]`). On an EIP-8141-enabled custom chain, `stateRoot`, `transactionsRoot`, and `receiptsRoot` diverge because `[erigon, ethrex, nethermind]` accept and execute the block while `[geth, besu, reth]` fail to decode it.

#### F2 — Ethrex L2 transaction types (`0x7d` FeeToken, `0x7e` Privileged)

- **Pre-state:** (A) Ethereum mainnet `BlockchainType::L1`; (B) custom L2 chain configuration.
- **Trigger:** Canonical EIP-2718 bytes `0x7d || rlp(...)` or `0x7e || rlp(...)`.
- **Per-client expected outcome:**
  - *L1 mainnet:* `ethrex` decodes `0x7d`/`0x7e` at `Transaction::decode_canonical`, then rejects both at `validate_l1_transaction_types` (`UnsupportedTransactionType`) and `validate_transaction_stateless` (`L2OnlyTransactionType`). The other five clients reject at parse time.
  - *Custom L2 chain:* `ethrex` parses and executes `0x7d`/`0x7e`; the other five clients reject at parse time.
- **Divergence claim:** Parser-layer 1-vs-5 split (`ethrex` vs all others); execution-layer divergence on L2/non-L1 configurations (`transactionsRoot` / `stateRoot`).

#### F3 — Historical Erigon `0x05` AA & EIP-2718 `0x00` envelope remediation checks

- **Pre-state:** Canonical mainnet genesis at Prague/Osaka/Amsterdam.
- **Trigger:** (a) `0x05 || rlp(...)` (historical `AccountAbstractionTxType`); (b) `0x00 || rlp(LegacyTx)` (typed-`0x00` envelope).
- **Per-client expected outcome:**
  - *(a) `0x05`:* All six clients now reject at parse time (since `erigon` removed `AccountAbstractionTxType`).
  - *(b) `0x00`:* All six clients now reject at typed-envelope decode (`ethrex` fixed this via `EnvelopeTxType::from_type_byte`).
- **Divergence claim:** None (`status` convergence across all six clients on `0x05` and `0x00`).

### Test-matrix summary (T1–T3, N1)

- **T1.1–T1.3 (canonical `0x01..0x04` and legacy `>= 0xc0`):** All six accept.
- **T2.1 (`0x05`):** All six reject at parse time on 2026-12-13 pins (remediated in `erigon`).
- **T2.2 (`0x06` EIP-8141 FrameTx):** `erigon`, `ethrex`, `nethermind` parse and gate by `IsBogota` / `Fork::Hegota` / `IsEip8141Enabled`; `geth`, `besu`, `reth` reject at parse time.
- **T2.3 (`0x7d` / `0x7e`):** `ethrex` parses and gates on L1 via `is_l2_only()`; the other five reject at parse time.
- **T2.4 (`0x07`–`0x7c`, `0x7f`):** All six reject (`ethrex` `decode_canonical` sends `0x7f` into `LegacyTransaction::decode`, which still fails at RLP list decoding).
- **T2.5 (`0x00` envelope):** All six reject.
- **T2.6 (trailing bytes after canonical RLP):** All six reject.
- **T3.1–T3.2 (`0xc0`, `0xff` boundary) & N1.1–N1.2 (canonical controls):** All six handle consistently via legacy / RLP error paths.

## Conclusion

Re-verification against the **2026-12-13** client pins confirms that item #112
remains an active **`custom-chain`** divergence, with the splitter set shifted
from `[erigon, ethrex]` (May 2026) to **`[erigon, ethrex, nethermind]`**:

1. **Upstream remediation of May 2026 sub-cases:**
   - `erigon` completely removed `AccountAbstractionTxType` (`0x05`) and `--aa` / `AllowAA`.
   - `ethrex` fixed `0x00`-in-typed-envelope acceptance via `EnvelopeTxType::from_type_byte` and added explicit L1 rejection (`is_l2_only()` / `validate_l1_transaction_types`) for `0x7d` and `0x7e`.
2. **New EIP-8141 (`0x06`) parser-layer and custom-chain split:**
   - `erigon`, `ethrex`, and `nethermind` now parse EIP-2718 type `0x06` (`FrameTx`) unconditionally at the decode layer, while `geth`, `besu`, and `reth`/`evm2` reject `0x06` at parse time.
   - All three `0x06`-parsing clients gate execution/mempool off on Ethereum mainnet (Prague, Osaka, BPO1/BPO2, and Amsterdam), using divergent fork gates (`IsBogota` in `erigon`, `Fork::Hegota` in `ethrex`, `IsEip8141Enabled` — not even bundled in `Bogota.cs` — in `nethermind`).
3. **No mainnet impact:** All six clients reject `0x05`, `0x06`, `0x7d`, and `0x7e` on canonical Ethereum mainnet configurations. Divergence triggers only at the standalone parser layer or on custom/devnet/L2 chain configurations.
4. **Live probe anchor:** `items/112/probe/check_2718_dispatch.go` passed `31/31` checks against `vendor/go-ethereum` `v1.17.11-40-gd8087aba2`.
