# Item #112 — EIP-2718 typed transaction RLP boundary at Prague

**Status:** **non-finding on mainnet** (chainspec-gated) — initially flagged 2026-04-30, re-audited 2026-05-02.

**Prague-active consensus surface.** Direct transactions root impact.

## Question

EIP-2718 spec: a typed transaction starts with a single-byte type
prefix in the range `[0x00, 0x7f]`, followed by the RLP-encoded
transaction body. Type prefix `>= 0xc0` (RLP list-start byte) is
reserved for legacy. Type 0x00 is reserved.

At Prague, valid type prefixes are:
- 0x00 (legacy embedded — but actually legacy txs don't use 0x00 prefix; the byte is the start of RLP list)
- 0x01 AccessList (EIP-2930)
- 0x02 DynamicFee (EIP-1559)
- 0x03 Blob (EIP-4844)
- 0x04 SetCode (EIP-7702)

Higher type bytes (0x05–0x7f) are NOT assigned at Prague. Reserved for
future EIPs.

**Consensus relevance**: a tx with reserved type byte accepted by some
client but rejected by others diverges the transactions root.

## Findings

### Type prefix dispatch

| Client | Valid types at Prague | Reject path | Trailing bytes? |
|---|---|---|---|
| geth (`core/types/transaction.go:201-220`) | 0x01–0x04 | default → ErrTxTypeNotSupported | Strict (rlp.DecodeBytes) |
| **erigon** (`execution/types/transaction.go:215-243`) | 0x01–0x04 + **0x05 (AA)** | else → ErrTxTypeNotSupported | Strict |
| besu | 0x01–0x04 | TransactionDecoder dispatch | Strict |
| nethermind | 0x01–0x04 | TxDecoder dispatch | Strict |
| ethrex | 0x01–0x04 | TxType match | Strict |
| revm/reth | 0x01–0x04 | alloy TxEnvelope dispatch | Strict |

### **Potential divergence: erigon `AccountAbstractionTxType = 0x05`**

Erigon accepts type 0x05 (`AccountAbstractionTransaction`) at line 235
of `execution/types/transaction.go`. This is RIP-7560 (Account
Abstraction) which is **NOT active on Ethereum mainnet at Prague**.

If a tx with type 0x05 is included in a block:
- erigon parses it as an AccountAbstractionTransaction.
- geth/besu/nethermind/ethrex reject it with TxTypeNotSupported.
- Block validation diverges: erigon accepts, others reject.

**Reachability**: gated by erigon's chain config. On Ethereum mainnet,
`AccountAbstractionTxType` is presumably disabled. On Polygon (which
uses erigon), it's enabled.

For Prague-mainnet specifically: if erigon's mainnet config DOES gate
type 0x05 to fail at Prague, no divergence. If not, **dormant
divergence at reachability D**.

This warrants verification against erigon's mainnet chainspec.

### Trailing bytes

All six use strict RLP decoders that reject trailing bytes after the
canonical RLP encoding:
- geth: `rlp.DecodeBytes` strict.
- erigon: `rlp.NewStreamFromPool` + `DecodeRLP` followed by stream
  position check.
- besu/nethermind/ethrex: standard library RLP with strict mode.

A tx with trailing bytes after canonical RLP would be rejected by all
six. ✓

### Type byte 0x00

All clients dispatch 0x00 to "no case match" → `ErrTxTypeNotSupported`
or equivalent. ✓

But geth's UnmarshalBinary line 181: `if len(b) > 0 && b[0] > 0x7f` — for
b[0] = 0x00, this is FALSE → goes to typed decode path → switch with no
0x00 case → default → ErrTxTypeNotSupported. ✓

A legacy tx (RLP-list) starts with `>= 0xc0` byte, so b[0] > 0x7f and
hits the legacy branch. ✓

Boundary: b[0] = 0xc0 (just a 0-element list?) — unlikely to be a valid
legacy tx but might pass length checks. Strict RLP would catch
malformations.

## Conclusion

**Primary finding: erigon supports `AccountAbstractionTxType = 0x05`**
which other clients don't. On Prague mainnet, this is a dormant
divergence if erigon's chainspec doesn't gate type 0x05 to fail.

Other axes: all six reject reserved type bytes 0x05+ (except erigon's
0x05), reject trailing bytes, dispatch type byte 0x00 to error. Uniform
elsewhere.

## Re-audit findings (2026-05-02)

Chainspec verification confirmed the divergence is **not active on Ethereum
mainnet**. Erigon gates type 0x05 via `AllowAA bool` (default `false`):

- **CLI flag**: `--aa` with `Value: false` (`cmd/utils/flags.go:846-851`).
- **Txpool**: `pool.go:937-939` — if `txn.TxType() == AccountAbstractionTxType && !p.cfg.AllowAA` → returns `TypeNotActivated`.
- **Block execution**: `execution/exec/txtask.go:509-512` — returns `errors.New("account abstraction transactions are not allowed")` when `!chainConfig.AllowAA`.
- **Test configs**: `rpc/jsonrpc/testdata/eth_config/mainnet_prague_scheduled_*.json` explicitly set `"AllowAA": false`.

**Parsing divergence still exists at the RLP layer**: erigon's `UnmarshalTransactionFromBinary` dispatches type 0x05 to `AccountAbstractionTransaction{}.DecodeRLP`; geth's `UnmarshalBinary` returns `ErrTxTypeNotSupported` immediately without reaching the decode logic. This is verified by `fixture/aa_tx_parse.go`.

**Residual risk**: operators running erigon with `--aa` on custom chains can include type 0x05 txs that geth/besu/nethermind/ethrex/reth cannot import. This is by design for Polygon zkEVM and similar chains — not a mainnet concern.

**Status update**: downgraded from *potential-divergence* to *non-finding on mainnet*.

## Adjacent untouched Prague-active paths

1. **Receipt cumulativeGasUsed accumulation across types** (still
   untouched).
2. **Block size limits at Prague** — total RLP-encoded block size cap.
3. **EIP-7702 auth tuple processing order** — last-valid-wins
   semantics with multiple auths from same authority.
