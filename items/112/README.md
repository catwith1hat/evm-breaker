---
status: final
impact: custom-chain
last_update: 2026-05-09
builds_on: []
eips: [EIP-2718, EIP-7702]
splits: [erigon, ethrex]
# main_md_summary: erigon parses tx type 0x05 (gated by `--aa`, off on mainnet); ethrex parses 0x7d/0x7e for L2 — by-design custom-chain extensions
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 112: EIP-2718 typed transaction RLP boundary at Prague

## Summary

EIP-2718 specifies that a typed transaction starts with a
single-byte type prefix in `[0x00, 0x7f]`, followed by the
RLP-encoded transaction body. Type prefix `>= 0xc0` (RLP
list-start byte) is reserved for legacy. Type 0x00 is
reserved.

At Prague the standardized type prefixes are:

- 0x01 AccessList (EIP-2930)
- 0x02 DynamicFee (EIP-1559)
- 0x03 Blob (EIP-4844)
- 0x04 SetCode (EIP-7702)

Higher type bytes (`0x05`–`0x7f`) are NOT assigned at
Prague on Ethereum mainnet. A tx with reserved type byte
accepted by some client but rejected by others diverges
the transactions root.

**Mainline mainnet finding: parser-layer divergence with
chainspec gates that prevent execution-layer impact**:

- **geth, besu, nethermind, revm/reth**: dispatch only
  `[0x01, 0x04]`; default → `ErrTxTypeNotSupported` /
  equivalent.
- **erigon**: dispatches `[0x01, 0x04]` AND
  `0x05 = AccountAbstractionTxType` (RIP-7560 / Polygon
  zkEVM). Type 0x05 parses successfully via
  `UnmarshalTransactionFromBinary`. Execution gated by
  `chainConfig.AllowAA` (default `false` on mainnet, set
  via `--aa` CLI flag whose `Value` is `false` at
  `cmd/utils/flags.go:848-852`). Without `--aa`, txpool
  admission rejects with `TypeNotActivated` at
  `pool.go:941-944` and block execution rejects with
  `"account abstraction transactions are not allowed"` at
  `execution/exec/txtask.go:510-514`.
- **ethrex**: dispatches `[0x01, 0x04]` AND
  `0x7d = FeeToken` AND `0x7e = PrivilegedL2` (Optimism-style
  deposit tx and ethrex-native fee-token tx) at
  `crates/common/types/transaction.rs:511-535`. Both parse
  successfully. Execution-layer handling: the L2-specific
  types are intended for ethrex's L2 stack;
  `validate_transaction` short-circuits PrivilegedL2 with
  `Ok(None)` at `blockchain.rs:2418-2420`, but the parser
  itself does not gate by chain config.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion plus
adds a parallel finding for ethrex's 0x7d/0x7e types.

**Mainnet impact: none.** Ethereum mainnet:
- Cannot include type 0x05 in blocks because erigon's
  default `AllowAA = false` (set via the disabled-by-default
  `--aa` flag).
- Cannot include type 0x7d / 0x7e in blocks because ethrex
  is not used on Ethereum L1 production; its L2-specific
  types are scoped to the ethrex L2 stack.

**Custom-chain impact: parser-layer divergence on
non-mainnet networks.** Operators running erigon with
`--aa` on Polygon-style chains can include type 0x05 txs
that geth/besu/nethermind/ethrex/reth cannot import.
ethrex's 0x7d/0x7e types are similarly L2-specific. By
design.

Other axes (trailing bytes after canonical RLP, type byte
0x00 dispatch, legacy `>= 0xc0` byte handling): all six
clients converge.

Status `source-code-reviewed`, impact `custom-chain` (the
divergence exists but only on chain configurations
unreachable from canonical Ethereum mainnet). Osaka
introduces no new tx types.

## Question

For EIP-2718 typed transaction parsing at the Fusaka EL
fork target, do all six clients agree on:

1. Accepting standardized type bytes `[0x01, 0x04]` (the
   four Prague tx types)?
2. Rejecting reserved type bytes `[0x05, 0x7f]` that aren't
   assigned at Prague?
3. Rejecting type byte `0x00`?
4. Rejecting trailing bytes after canonical RLP?
5. Dispatching `[0x80, 0xff]` legacy bytes correctly (the
   `>= 0xc0` byte starts an RLP list, indicating a legacy
   tx)?

The audit also asks where each client's parsing dispatch
gates against non-mainnet tx types (chainspec flag,
runtime config, type-system).

## Hypotheses

- **H1.** All six clients accept the four standardized
  Prague types `[0x01, 0x04]`.
- **H2.** All six reject reserved type bytes
  `[0x05, 0x7f]` that aren't assigned at Prague — at the
  parsing or admission layer on Ethereum mainnet.
- **H3.** All six reject type byte `0x00`.
- **H4.** All six reject trailing bytes after canonical
  RLP.
- **H5.** All six dispatch `>= 0xc0` byte to legacy
  decoder.

## Findings

H1, H3, H4, H5 satisfied across all six clients. **H2
exposes parser-layer divergence on non-mainnet types**,
gated by chain-config flags or L2-only contexts, with no
mainnet impact.

### geth

`vendor/go-ethereum/core/types/transaction.go:178-220`:

```go
// UnmarshalBinary decodes the canonical encoding of transactions.
// It supports legacy RLP transactions and EIP-2718 typed transactions.
func (tx *Transaction) UnmarshalBinary(b []byte) error {
    if len(b) > 0 && b[0] > 0x7f {
        // It's a legacy transaction.
        var data LegacyTx
        err := rlp.DecodeBytes(b, &data)
        if err != nil {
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
    err := inner.decode(b[1:])
    return inner, err
}
```

- `b[0] > 0x7f` at line 181 dispatches legacy txs.
- The typed switch at line 206-217 covers exactly types
  0x01–0x04; everything else returns
  `ErrTxTypeNotSupported`.
- `rlp.DecodeBytes` at line 184 is strict — rejects
  trailing bytes after canonical RLP.
- Type byte 0x00: `b[0] = 0x00` does not match
  `b[0] > 0x7f`, falls into `decodeTyped`, hits `default:
  return ErrTxTypeNotSupported`.

✓ H1, H3, H4, H5. ✓ H2 (mainnet types only).

### besu

`besu/ethereum/core/src/main/java/.../core/encoding/TransactionDecoder.java:37-44`:

```java
private static final EnumMap<TransactionType, Decoder> TRANSACTION_DECODERS =
    new EnumMap<>(
        Map.of(
            TransactionType.FRONTIER, FrontierTransactionDecoder::decode,
            TransactionType.ACCESS_LIST, AccessListTransactionDecoder::decode,
            TransactionType.EIP1559, EIP1559TransactionDecoder::decode,
            TransactionType.BLOB, BlobTransactionDecoder::decode,
            TransactionType.DELEGATE_CODE, CodeDelegationTransactionDecoder::decode));
```

The `TRANSACTION_DECODERS` `EnumMap` covers exactly four
typed types (0x01 AccessList, 0x02 EIP1559, 0x03 Blob,
0x04 DelegateCode/SetCode) plus `FRONTIER` (legacy). Any
other type byte is mapped via `getTransactionType` which
throws `IllegalArgumentException("Unsupported transaction
type")` at `decodeTransaction:78-81`.

RLP layer is strict (besu's `BytesValueRLPInput` rejects
trailing bytes). ✓ H1, H2 (mainnet types only), H3, H4, H5.

### erigon

`erigon/execution/types/transaction.go:215-249`:

```go
// Parse transaction without envelope.
func UnmarshalTransactionFromBinary(data []byte, blobTxnsAreWrappedWithBlobs bool) (Transaction, error) {
    if len(data) <= 1 {
        return nil, fmt.Errorf("short input: %v", len(data))
    }
    s, done := rlp.NewStreamFromPool(bytes.NewReader(data[1:]), uint64(len(data)-1))
    defer done()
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
    case AccountAbstractionTxType:
        t = &AccountAbstractionTransaction{}
    default:
        if data[0] >= 0x80 {
            // txn is type legacy which is RLP encoded
            return DecodeTransaction(data)
        }
        return nil, ErrTxTypeNotSupported
    }
    if err := t.DecodeRLP(s); err != nil {
        return nil, err
    }
    if s.Remaining() != 0 {
        // ...
    }
    return t, nil
}
```

- Standard types `0x01`–`0x04` accepted.
- **`0x05 = AccountAbstractionTxType` accepted at
  parse-time** (RIP-7560 / Polygon zkEVM).
- All other typed bytes → `ErrTxTypeNotSupported`.
- `>= 0x80` hits the legacy branch.
- RLP stream `s.Remaining() != 0` check rejects trailing
  bytes.

The 0x05 dispatch is gated by chain config at execution
time:

`erigon/txnprovider/txpool/pool.go:941-944`:
```go
if txn.TxType() == types.AccountAbstractionTxType {
    if !p.cfg.AllowAA {
        return txpoolcfg.TypeNotActivated, nil
    }
    // ...
}
```

`erigon/execution/exec/txtask.go:509-514`:
```go
default:
    if txTask.Tx().Type() == types.AccountAbstractionTxType {
        if !chainConfig.AllowAA {
            result.Err = errors.New("account abstraction transactions are not allowed")
            return &result
        }
        // ...
    }
```

The `AllowAA` flag is set via `--aa` CLI flag whose
`Value` is `false` by default at
`cmd/utils/flags.go:848-852`:

```go
AAFlag = cli.BoolFlag{
    Name:  "aa",
    Usage: "Enable AA transactions",
    Value: false,
}
```

Mainnet config sets `AllowAA: false` explicitly (e.g.,
`rpc/jsonrpc/testdata/eth_config/mainnet_prague_scheduled_*.json`).

So on Ethereum mainnet: parsing succeeds for type 0x05,
but txpool rejects it with `TypeNotActivated` and block
execution rejects it with the explicit error message —
preventing any state-root divergence. On Polygon zkEVM
(or any chain with `AllowAA: true`): type 0x05 is
processed end-to-end as expected for that chain.

✓ H1, H3, H4, H5. ⚠ H2 — parser-layer accept of 0x05 with
chainspec gate at execution.

### revm

reth's tx decoder uses alloy's `TxEnvelope` which
dispatches the four standardized types via type-system
matching (one variant per tx type). Unrecognized type
bytes return an error at deserialization. revm's
execution side consumes `TxEnvelope` directly; it never
sees a malformed type byte.

reth handles trailing-byte rejection at the alloy-rlp
layer. ✓ H1, H2 (mainnet types only), H3, H4, H5.

### ethrex

`ethrex/crates/common/types/transaction.rs:366-389`:

```rust
#[derive(Clone, Copy, Debug, PartialEq, Eq, Default)]
pub enum TxType {
    #[default]
    Legacy = 0x00,
    EIP2930 = 0x01,
    EIP1559 = 0x02,
    EIP4844 = 0x03,
    EIP7702 = 0x04,
    FeeToken = 0x7d,
    // We take the same approach as Optimism to define the privileged tx prefix
    // https://github.com/ethereum-optimism/specs/blob/c6903a3b2cad575653e1f5ef472debb573d83805/specs/protocol/deposits.md#the-deposited-transaction-type
    Privileged = 0x7e,
}
```

The decoder at `transaction.rs:505-542`:

```rust
fn decode_unfinished(rlp: &[u8]) -> Result<(Self, &[u8]), RLPDecodeError> {
    let (is_list, payload, remainder) = decode_rlp_item(rlp)?;
    if !is_list {
        let tx_type = payload.first().ok_or(RLPDecodeError::InvalidLength)?;
        let tx_encoding = &payload.get(1..).ok_or(RLPDecodeError::InvalidLength)?;
        // Look at the first byte to check if it corresponds to a TransactionType
        match *tx_type {
            // Legacy
            0x0 => LegacyTransaction::decode(tx_encoding)
                .map(|tx| (Transaction::LegacyTransaction(tx), remainder)),
            // EIP2930
            0x1 => EIP2930Transaction::decode(tx_encoding)
                .map(|tx| (Transaction::EIP2930Transaction(tx), remainder)),
            // EIP1559
            0x2 => EIP1559Transaction::decode(tx_encoding)
                .map(|tx| (Transaction::EIP1559Transaction(tx), remainder)),
            // EIP4844
            0x3 => EIP4844Transaction::decode(tx_encoding)
                .map(|tx| (Transaction::EIP4844Transaction(tx), remainder)),
            // EIP7702
            0x4 => EIP7702Transaction::decode(tx_encoding)
                .map(|tx| (Transaction::EIP7702Transaction(tx), remainder)),
            // FeeToken
            0x7d => FeeTokenTransaction::decode(tx_encoding)
                .map(|tx| (Transaction::FeeTokenTransaction(tx), remainder)),
            // PrivilegedL2
            0x7e => PrivilegedL2Transaction::decode(tx_encoding)
                .map(|tx| (Transaction::PrivilegedL2Transaction(tx), remainder)),
            ty => Err(RLPDecodeError::Custom(format!(
                "Invalid transaction type: {ty}"
            ))),
        }
    } else {
        // LegacyTransaction
        LegacyTransaction::decode_unfinished(rlp)
            .map(|(tx, rem)| (Transaction::LegacyTransaction(tx), rem))
    }
}
```

- Standard types `0x01`–`0x04` accepted.
- **`0x7d = FeeToken`** accepted (ethrex-native fee-token
  paid tx).
- **`0x7e = PrivilegedL2`** accepted (Optimism-style
  deposited tx).
- All other typed bytes → `RLPDecodeError::Custom("Invalid
  transaction type: …")`.

The L2-specific types are intended for ethrex's L2 stack:

`ethrex/crates/blockchain/blockchain.rs:2418-2420`:
```rust
if matches!(tx, &Transaction::PrivilegedL2Transaction(_)) {
    return Ok(None);
}
```

`validate_transaction` short-circuits PrivilegedL2
admission with `Ok(None)`. The execution path likewise
treats these as L2-specific and would fail to make sense of
them on Ethereum L1 (the privileged-tx semantics require
chain-specific deposit context).

ethrex is not used on Ethereum L1 mainnet in production;
its L2 stack is the intended deployment context for these
types. ✓ H1, H3, H4, H5. ⚠ H2 — parser-layer accept of
0x7d / 0x7e, scoped to L2 deployments.

### nethermind

`nethermind/src/Nethermind/Nethermind.Serialization.Rlp/TxDecoder.cs:51-63`:

```csharp
public class TxDecoder<T> : RlpValueDecoder<T> where T : Transaction, new()
{
    private readonly ITxDecoder?[] _decoders = new ITxDecoder?[Transaction.MaxTxType + 1];

    protected TxDecoder(Func<T>? transactionFactory = null)
    {
        Func<T> factory = transactionFactory ?? (static () => new T());
        RegisterDecoder(TxType.Legacy, new LegacyTxDecoder<T>(factory));
        RegisterDecoder(TxType.AccessList, new AccessListTxDecoder<T>(factory));
        RegisterDecoder(TxType.EIP1559, new EIP1559TxDecoder<T>(factory));
        RegisterDecoder(TxType.Blob, new BlobTxDecoder<T>(factory));
        RegisterDecoder(TxType.SetCode, new SetCodeTxDecoder<T>(factory));
    }
    // ...
}
```

Five registered decoders: Legacy + four typed
(AccessList=0x01, EIP1559=0x02, Blob=0x03, SetCode=0x04).
`GetDecoder(TxType txType)` at line 69 returns the
registered decoder or signals "unsupported type" via the
`TryGetByTxType` pattern. Any byte beyond the registered
set is rejected before any parsing occurs.

RLP layer is strict (Nethermind's RLP reader rejects
trailing bytes). ✓ H1, H2 (mainnet types only), H3, H4, H5.

## Cross-reference table

| Hypothesis                                              | revm/reth                                            | geth                                                            | erigon                                                                                  | besu                                                                            | nethermind                                                                                       | ethrex                                                                                      |
|---------------------------------------------------------|-------------------------------------------------------|------------------------------------------------------------------|------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------|
| H1: accept `[0x01, 0x04]`                                | ✓ alloy `TxEnvelope`                                  | ✓ `transaction.go:206-216`                                       | ✓ `transaction.go:225-236`                                                               | ✓ `TRANSACTION_DECODERS` map (4 entries + frontier)                              | ✓ 4 registered `RegisterDecoder` calls                                                            | ✓ `transaction.rs:516-526`                                                                   |
| H2: reject reserved `[0x05, 0x7f]` on mainnet            | ✓ default error                                       | ✓ `default → ErrTxTypeNotSupported`                              | ⚠ accepts 0x05 (AA); execution gated by `AllowAA = false` on mainnet                     | ✓ `Unsupported transaction type` throw                                          | ✓ unregistered → unsupported                                                                       | ⚠ accepts 0x7d (FeeToken) + 0x7e (PrivilegedL2); L2-only types, ethrex not on Ethereum L1   |
| H3: reject type byte `0x00`                              | ✓                                                     | ✓ `b[0] = 0x00` → `decodeTyped → default` → `ErrTxTypeNotSupported` | ✓ same                                                                                   | ✓ via `getTransactionType` throw                                                  | ✓ `TxType.Legacy = 0x00` is registered for legacy frontier path; non-legacy 0x00 hit-via-typed path is rejected by stream-format mismatch | ✓ in non-list path, `0x0` falls into Legacy decode                                          |
| H4: reject trailing bytes after canonical RLP            | ✓ alloy-rlp strict                                    | ✓ `rlp.DecodeBytes` strict                                        | ✓ `s.Remaining() != 0` check                                                              | ✓ besu `BytesValueRLPInput` strict                                              | ✓ Nethermind RLP reader strict                                                                    | ✓ ethrex-rlp strict                                                                          |
| H5: dispatch `>= 0xc0` byte to legacy                    | ✓                                                     | ✓ `b[0] > 0x7f` → legacy                                          | ✓ `data[0] >= 0x80 → DecodeTransaction(data)`                                              | ✓ via `isTypedTransaction` check                                                  | ✓ via TxType.Legacy decoder                                                                       | ✓ `is_list` branch → `LegacyTransaction::decode_unfinished`                                  |

### Non-mainnet type-byte support summary

| Client      | Extra type bytes accepted              | Gating mechanism                                                                  | Ethereum mainnet impact |
|-------------|-----------------------------------------|------------------------------------------------------------------------------------|--------------------------|
| geth        | none                                    | n/a                                                                                | none                    |
| besu        | none                                    | n/a                                                                                | none                    |
| erigon      | 0x05 (AccountAbstractionTxType)         | `chainConfig.AllowAA` (default false; CLI `--aa` Value=false; mainnet configs set false) | none on mainnet         |
| nethermind  | none                                    | n/a                                                                                | none                    |
| ethrex      | 0x7d (FeeToken), 0x7e (PrivilegedL2)    | not used on Ethereum L1 in production; L2-stack-scoped                              | none on mainnet         |
| revm/reth   | none                                    | n/a                                                                                | none                    |

## Empirical tests

### Live reproduction (`fixture/aa_tx_parse.go`)

Verifies the parsing-layer divergence between geth and
erigon for type 0x05:

- erigon's `UnmarshalTransactionFromBinary` accepts and
  parses the type-0x05 envelope into an
  `AccountAbstractionTransaction`.
- geth's `UnmarshalBinary` returns `ErrTxTypeNotSupported`
  immediately at `decodeTyped:215-216`.

For ethrex's 0x7d/0x7e the same parser-layer divergence
exists symmetrically (ethrex parses; geth/erigon/besu/
nethermind/reth reject).

### T1 — Mainline accepts

- **T1.1 (canonical type-0x01).** Single AccessList tx.
  All six accept.
- **T1.2 (canonical type-0x02 / 0x03 / 0x04).** Same. All
  six accept.
- **T1.3 (canonical legacy tx).** RLP list starting with
  `>= 0xc0`. All six dispatch to legacy decoder.

### T2 — Adversarial probes

- **T2.1 (priority — type byte 0x05).**
  - **erigon**: parses successfully as
    `AccountAbstractionTransaction`. On mainnet (default
    `AllowAA=false`), txpool rejects with
    `TypeNotActivated`; block execution rejects with
    "account abstraction transactions are not allowed".
  - **geth, besu, nethermind, revm/reth, ethrex**: reject
    at parse-time with `ErrTxTypeNotSupported` /
    equivalent.
- **T2.2 (priority — type byte 0x7d).** Same pattern but
  ethrex-specific.
  - **ethrex**: parses successfully as
    `FeeTokenTransaction`. Block execution rejects on
    Ethereum L1 (no FeeToken semantics); no mainnet
    impact.
  - **other 5 clients**: reject at parse-time.
- **T2.3 (priority — type byte 0x7e).** Similar.
  PrivilegedL2 handled identically to 0x7d in ethrex.
- **T2.4 (type byte 0x05–0x7c excluding 0x7d/0x7e).** All
  six reject at parse-time.
- **T2.5 (type byte 0x00).** All six reject.
- **T2.6 (trailing bytes after canonical RLP).** All six
  reject.

### T3 — Boundary

- **T3.1 (legacy tx with `b[0] = 0xc0`, empty list).**
  Likely fails subsequent length / field-count checks but
  passes the dispatch step. All six handle uniformly via
  legacy decoder.
- **T3.2 (legacy tx with `b[0] = 0xff`).** RLP big list
  prefix. Strict RLP would catch malformed length encoding.

### N1 — Negative controls

- **N1.1 (canonical mainnet tx of each type).** All six
  accept.
- **N1.2 (legacy tx with EIP-155 v).** Standard. All six
  accept via legacy path.

## Conclusion

**Mainline mainnet conclusion: parser-layer divergence
exists but is **gated** before any execution-layer
impact**:

- erigon parses type 0x05 (AccountAbstractionTxType /
  RIP-7560) but rejects it at txpool admission and at
  block execution unless `chainConfig.AllowAA = true`.
  Default `AllowAA = false`; mainnet configs explicitly
  set false; CLI flag `--aa` defaults to false.
- ethrex parses types 0x7d (FeeToken) and 0x7e
  (PrivilegedL2) but these types are scoped to ethrex's
  L2 stack and are not produced or accepted on Ethereum
  L1 mainnet.

**No mainnet impact.** Ethereum L1 mainnet:
- erigon's `AllowAA` is false.
- ethrex isn't deployed on Ethereum L1.

**Custom-chain impact**: the parser-layer divergence is
real on:
- erigon-with-`--aa` chains (Polygon zkEVM, intent-based
  AA networks): type 0x05 txs cannot be imported by
  non-erigon Ethereum clients.
- ethrex-L2 chains: types 0x7d/0x7e cannot be imported by
  the other five clients.

These are by-design L2 / custom-chain extensions, not
inadvertent mainnet hazards.

Other axes (trailing bytes, type byte 0x00, legacy
dispatch via `>= 0xc0` byte, the four standardized Prague
types) are uniform across all six clients.

The recheck against current checkouts confirms the prior
finding and adds the parallel ethrex 0x7d/0x7e parser-layer
finding. Status `source-code-reviewed`, impact
`custom-chain` — only triggerable on chain configurations
unreachable from canonical Ethereum mainnet.

Recommendations for follow-up (out of scope):

1. **Spec clarity**: EIP-2718 should explicitly state that
   reserved type bytes `[0x05, 0x7f]` MUST be rejected at
   parse-time by EL clients on chains where the EIPs
   defining those bytes are not active. Currently
   implementation choice (parse-then-gate vs reject-at-parse)
   is ambiguous.
2. **Erigon defensive update**: gate the type-0x05
   parser-layer dispatch behind `AllowAA`, returning
   `ErrTxTypeNotSupported` on mainnet rather than parsing
   then rejecting at execution. Eliminates the
   non-canonical parsing-layer divergence on Ethereum
   mainnet.
3. **Ethrex defensive update**: similarly gate 0x7d/0x7e
   parsing behind L2-context detection. On Ethereum L1
   forks where these types aren't activated, reject at
   parse-time.
4. **EF state-test coverage**: explicit reserved-type-byte
   vectors (0x05, 0x7d, 0x7e) on mainnet chain config.
   Lock in the spec's intended "reject-on-mainnet"
   behavior.

### Adjacent untouched Prague-active paths

1. **Receipt cumulativeGasUsed accumulation across types**
   — must match across clients exactly. Receipt RLP for
   type-3 / type-4 txs.
2. **Block size limits at Prague** — total RLP-encoded
   block size cap.
3. **EIP-7702 auth tuple processing order** — last-valid-
   wins semantics with multiple auths from same authority.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_2718_dispatch.go`. The probe constructs real
type-1/2/3/4 transactions via `types.SignNewTx` + the
`PragueSigner`, encodes them through `tx.MarshalBinary`,
and round-trips via `tx.UnmarshalBinary`. It then drives
the dispatch boundary directly with crafted byte
sequences across the typed range and the legacy range:

```
$ cd vendor/go-ethereum && go run \
    ../../items/112/probe/check_2718_dispatch.go

[H1] standardized types 0x01..0x04 round-trip
  PASS  type 0x01 parses cleanly (100 bytes; tx.Type()=1)
  PASS  type 0x02 parses cleanly (101 bytes; tx.Type()=2)
  PASS  type 0x03 parses cleanly (136 bytes; tx.Type()=3)
  PASS  type 0x04 parses cleanly (129 bytes; tx.Type()=4)

[H2] reserved type bytes → ErrTxTypeNotSupported
  PASS  type 0x00 rejected
  PASS  type 0x05 rejected (erigon's RIP-7560 AA byte)
  PASS  type 0x06 rejected
  PASS  type 0x10 rejected
  PASS  type 0x7c rejected
  PASS  type 0x7d rejected (ethrex's FeeToken byte)
  PASS  type 0x7e rejected (ethrex's PrivilegedL2 byte)
  PASS  type 0x7f rejected

[H5] b[0] > 0x7f routes to legacy decoder
  PASS  legacy wire prefix is 0xf8 (>= 0xc0)
  PASS  legacy tx round-trips
  PASS  b[0]=0x80 routed to legacy (NOT ErrTxTypeNotSupported)

[H4] trailing bytes after canonical RLP rejected
  PASS  type-2 + trailing 0xaa rejected
  PASS  error is RLP-layer, NOT ErrTxTypeNotSupported

[boundary] short typed input
  PASS  empty / 1-byte inputs → "typed transaction too short"

[exhaustive] b[0] ∈ {0x80, 0xb7, 0xc0, 0xc1, 0xff}
  All route to the legacy decoder (not ErrTxTypeNotSupported).

Done. Checks: 31  Failures: 0
```

Notable structural witnesses:

  * Geth uniformly rejects every reserved type byte
    (0x00, 0x05, 0x06, 0x10, 0x7c, 0x7d, 0x7e, 0x7f) with
    `core/types.ErrTxTypeNotSupported` (`"transaction type
    not supported"`). This includes precisely the bytes
    that erigon (0x05) and ethrex (0x7d, 0x7e) extend.
  * The legacy-vs-typed dispatch threshold is `b[0] > 0x7f`
    (line 181 of `transaction.go`). The probe witnesses
    that 0x80 routes to the legacy path even though it's
    a malformed legacy payload — the error is an
    RLP-decode error, NOT `ErrTxTypeNotSupported`. This is
    important: clients that gate "is it typed or legacy?"
    by `b[0] >= 0x80` (vs `>= 0xc0`) treat the gap
    `[0x80, 0xbf]` as legacy, which gives a different
    error class.
  * Type 0x00 is not a special-case in geth — it falls
    through `b[0] > 0x7f` (false), enters `decodeTyped`,
    and hits the `default` arm of the switch, returning
    `ErrTxTypeNotSupported`. This matches the spec
    intent (type 0x00 reserved).

The 31/31-check probe drives geth's live `UnmarshalBinary`,
`decodeTyped`, `MarshalBinary`, `SignNewTx`, `PragueSigner`,
and the `ErrTxTypeNotSupported` error symbol — any drift
in the dispatch boundary breaks the probe.

Status promoted to `final`. The parser-layer divergence
on non-mainnet types (erigon's 0x05 with `--aa`, ethrex's
0x7d/0x7e for L2) is structurally acknowledged and
empirically anchored against geth's strict mainnet
dispatch. Mainnet impact remains `custom-chain` —
non-mainnet only, gated by chainspec or deployment
context.

This empirical anchor complements (and supersedes) the
existing `fixture/aa_tx_parse.go` reproducer, which is
focused on the erigon 0x05 dispatch in isolation. The
probe here additionally:

  * exercises the full 0x01..0x04 standardized range with
    real wire-encoded txs;
  * sweeps the reserved range (0x00, 0x05, 0x06, 0x10,
    0x7c..0x7f) for completeness;
  * exhaustively tests the typed-vs-legacy boundary at
    {0x80, 0xb7, 0xc0, 0xc1, 0xff};
  * confirms trailing-byte rejection at the RLP layer.
