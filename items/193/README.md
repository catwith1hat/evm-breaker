---
status: source-code-reviewed
impact: contained
last_update: 2026-12-13
builds_on: [112, 175]
eips: [EIP-2718, EIP-2930, EIP-4895, EIP-7702, EIP-7928]
splits: [geth, besu, erigon, ethrex, nethermind]
# main_md_summary: geth/erigon `rlp.Stream.Kind()` checks nested payload size against stale pre-header `listLimit`, causing `uint64` underflow in `Stream.List()` on `C2C20102`, but balanced `ListEnd()` + EOF checks contain all consensus txs/BALs/blocks (6-of-6 reject); geth `rlpgen` accepts wrong-kind empty `0x80`/`0xC0` for `nilList`/`nilString` (unused in consensus decoders); raw RLP `Header` optional-hash `0x80` accepted by besu/ethrex/nethermind vs rejected by geth/erigon/reth (contained post-merge)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 193: Loose RLP nested list-limit check (C2C20102) and wrong-kind empty decoding across all six clients

## Summary

We audited three RLP decoding strictness surfaces across all six Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) covering EIP-2718 typed transactions (legacy, EIP-2930 access lists, EIP-1559, EIP-4844, EIP-7702 authorization lists), EIP-7928 Block Access Lists (BALs), blocks/headers/withdrawals, and `engine_newPayload*` opaque byte decoding:

1. **Nested list-limit check & `uint64` underflow (`0xC2C20102`) — 2-vs-4 at `rlp.Stream`, 6-of-6 reject at consensus layer (`contained`)**: Both `geth` (`rlp/decode.go:1034-1050,824-827`) and `erigon` (`execution/rlp/decode.go:1202-1277,956-957`) snapshot `listLimit` in `Stream.Kind()` *before* consuming the nested item's `h`-byte header (`1 <= h <= 9`), then compare `size > listLimit` against the stale pre-header limit. On `0xC2C20102`, `Stream.Kind()` and `Stream.List()` succeed and subtract `size=2` from the updated outer limit `1`, underflowing the outer stack limit to `uint64(0xFFFFFFFFFFFFFFFF)` (`2^64 - 1`). However, because every consensus-layer decoder in both clients pairs every `List()` with `ListEnd()` (enforcing `limit == 0`), a mod-$2^{64}$ byte-accounting invariant guarantees that an underflowed enclosing list can never close cleanly on any finite input (`< 2^64 - 9` bytes). Live execution against `vendor/go-ethereum` (`items/193/probe/check_rlp_nested_list.go`, 46/46 checks) confirms `Stream.Kind()`/`Stream.List()` accept `C2C20102` and read past the declared outer boundary (`C2C20102C103`), while `rlp.DecodeBytes`, `Transaction.UnmarshalBinary` (types 0–4), `bal.BlockAccessList`, and `Block` all reject with `errNotAtEOL`, `ErrValueTooLarge`, `ErrExpectedList`, or `rlp.EOL`. `besu`, `reth`/`evm2`, `ethrex`, and `nethermind` all strictly bound nested lists before entry.
2. **Wrong-kind empty decoding in `rlpgen` (`0x80` for `nilList`, `0xC0` for `nilString`) — 1-vs-5 at codegen layer, 6-of-6 agree on consensus types (`contained`)**: `geth`'s `rlpgen` (`rlp/rlpgen/gen.go:503-547`) emits `else if size != 0 || kind != wantKind`, silently decoding `0x80` into `*uint64`/`*[]byte` tagged `rlp:"nilList"` as `&0`/`&[]byte{}` and `0xC0` into `*[]T` tagged `rlp:"nilString"` as `&[]T{}` (contrary to reflection `makeNilPtrDecoder` at `rlp/decode.go:506-519`, which errors). Live `geth` probe confirms the bug, but across all of `vendor/go-ethereum` the sole generated `-decoder` (`core/types/bal/bal_encoding_rlp_generated.go`) has no `rlp:"nil*"` pointer fields. All six clients reject `To = 0xC0` on types 0–2, reject both `0x80` and `0xC0` on types 3–4, and enforce strict list/string kinds on BAL fields.
3. **Raw RLP `Header` optional-hash `0x80` acceptance — 3-vs-3 (`besu`, `ethrex`, `nethermind` accept; `geth`, `erigon`, `reth` reject; `contained`)**: On a raw RLP-encoded block header, `besu` (`BlockHeader.java:346-350,413-417`) skips `withdrawalsRoot = 0x80` without advancing the cursor (so `blobGasUsed` consumes `0x80` as `0L`), `ethrex` (`block.rs:290-298` + `structs.rs:89-100`) swallows decode errors in `decode_optional_field` without advancing `payload` (so `0x80` in any optional `H256` slot falls through into the next optional `u64` slot), and `nethermind` (`HeaderDecoder.cs:78-80`) uses `DecodeKeccakOrNull()` on `ParentBeaconBlockRoot`, `RequestsHash`, and `BlockAccessListHash`. Contained post-merge because Engine API constructs headers from typed JSON and P2P/raw block import enforces fork-mandated non-null fields and block-hash matching.

Overall impact is **`contained`**: genuine library/P2P-level decoder divergences exist across five clients (`reth` is the only client strict on all three surfaces), but none can produce a consensus state-root, receipts-root, transactions-root, or BAL-root fork.

## Question

1. Does the stale `listLimit` bug in `go-ethereum`'s and `erigon`'s `rlp.Stream.Kind()` / `Stream.List()` allow any malformed nested-list input (such as `0xC2C20102` or a crafted EIP-2718 transaction, EIP-2930 access list, EIP-7702 authorization list, EIP-7928 BAL, or block/withdrawal) to decode cleanly without error in `geth` or `erigon` while being rejected by `besu`, `reth`/`evm2`, `ethrex`, or `nethermind`?
2. Does `go-ethereum`'s `rlpgen` wrong-kind empty pointer bug (`0x80` for `nilList` / `0xC0` for `nilString`) affect any consensus-decoded type, and do all six clients agree on empty-string (`0x80`) vs empty-list (`0xC0`) handling across transactions, BALs, and headers?
3. How do all six clients handle malformed nested RLP and trailing bytes on the `engine_newPayload*` opaque transaction and BAL paths?

## Hypotheses

- **H1 (Nested list overrun in `geth`/`erigon` `rlp.Stream`)**: Because `Stream.Kind()` checks `size > listLimit` before subtracting the nested item's header length `h`, `Stream.List()` underflows the enclosing list's remaining byte counter to `2^64 - d` (`1 <= d <= h <= 9`). Any consensus decoder that omits a matching `ListEnd()` (or treats early break / `io.EOF` as list end) could accept a malformed transaction, BAL, or block that the other four clients reject.
- **H2 (Mod-$2^{64}$ containment of `ListEnd()`)**: Conversely, if every consensus decoder in `geth` and `erigon` pairs every `List()` with `ListEnd()` and rejects trailing top-level bytes, the quantity `(bytes_read + sum(active stack limits)) mod 2^64` is invariant across every `willRead`/`List`/`ListEnd` transition, preventing any underflowed outer list from reaching `limit == 0` on inputs shorter than `2^64 - 9` bytes.
- **H3 (`rlpgen` wrong-kind empty acceptance)**: `rlpgen`'s `ptrOp.genDecode` diverges from reflection `makeNilPtrDecoder` by accepting `0x80` for `nilList` and `0xC0` for `nilString`; if any consensus type uses `rlpgen -decoder` with `rlp:"nil*"` tags, `geth` would split from the other five clients.
- **H4 (Optional-field wrong-kind empty in raw RLP headers)**: Clients that check for `0x80` or catch decode errors on optional 32-byte header hash fields without strict kind/length enforcement may decode non-canonical headers containing `0x80` in hash slots into valid in-memory `Header` structs, diverging from strict decoders on raw RLP header parsing.

## Findings

Canonical normative references checked in `vendor/EIPs/EIPS/`:
- `vendor/EIPs/EIPS/eip-2718.md:45-64`: typed transactions are `TransactionType || TransactionPayload` (where `TransactionType` is in `[0, 0x7f]` and `TransactionPayload` is an opaque byte array whose payload format is strictly defined per type).
- `vendor/EIPs/EIPS/eip-7928.md:107-170,213-220`: BALs are RLP-encoded lists of `[address, storage_changes, storage_reads, balance_changes, nonce_changes, code_changes]` with fixed positional list/scalar kinds and canonical `keccak256(rlp(block_access_list))` header commitment.

### geth

- **Surface 1 (Stale `listLimit` & `uint64` underflow — BUG confirmed live, contained at consensus layer)**:
  - `vendor/go-ethereum/rlp/decode.go:1034-1050`: `Stream.Kind()` snapshots `inList, listLimit := s.listLimit()` at `:1034`, then calls `s.readKind()` at `:1039` (which reads `h` header bytes via `s.readByte()`/`s.readUint()` -> `s.willRead()`, decrementing `s.stack[top]` from `L` to `L - h`). Line `:1045` checks `if inList && s.size > listLimit` against the **stale** `L` instead of `L - h`.
  - Note `vendor/go-ethereum/rlp/decode_test.go:113` only tests `C8C9...` (`size=9 > L=8`), missing the `L - h < size <= L` boundary (`C2C20102`, where `L=2, h=1, size=2`).
  - For nested strings (`C2820102`), `Kind()` wrongly succeeds, then `Bytes()`/`readFull()` calls `s.willRead(size)` (`decode.go:1177-1182`) against the updated `s.stack[top] = 1` and returns `ErrElemTooLarge`.
  - For nested lists (`C2C20102`, or 2-byte long header `F83AF83A...`), `Stream.List()` (`decode.go:824-827`) computes `s.stack[len(s.stack)-1] = limit - size` using the updated `limit = L - h < size`, **underflowing `uint64`** to `2^64 - d` (`0xFFFFFFFFFFFFFFFF` for `C2C20102`), then pushes `size` onto `s.stack`. After inner `ListEnd()` pops `size`, `MoreDataInList()` returns `true` and the outer list will consume trailing bytes (`C2C20102C103`).
  - **Why consensus decoding still rejects (mod-$2^{64}$ invariant)**: Define $I = \text{bytes\_read} + \sum \text{stack} \pmod{2^{64}}$. `willRead(n)` adds $n$ to $\text{bytes\_read}$ and subtracts $n$ from `stack[top]` ($\Delta I = 0$); `List()` subtracts `size` from enclosing `stack[top]` (even wrapping mod $2^{64}$) and pushes `size` ($\Delta I = 0$); `ListEnd()` requires `stack[top] == 0` and pops $0$ ($\Delta I = 0$). Therefore any balanced `List()`/`ListEnd()` pair returning `nil` must consume $\equiv S \pmod{2^{64}}$ bytes. Once an enclosing frame underflows to $2^{64}-d$ ($1 \le d \le 9$), it cannot return `0` on any input $< 2^{64}-9$ bytes: fixed structs (`makeStructDecoder` at `decode.go:430-450` always executes `s.ListEnd()` at `:449`, even after breaking on `f.optional` at `:442`) fail with `errNotAtEOL` (`"input list has too many elements"`); variable slices (`decodeSliceElems`) keep iterating past the declared boundary until hitting a type mismatch (`ErrExpectedList`, `rlp.EOL`) or EOF (`ErrValueTooLarge`).
  - Every `s.List()` caller in consensus paths (`rlp/decode.go`, `core/types/transaction.go:255-363`, `core/types/bal/bal_encoding.go`, `core/types/bal/bal_encoding_rlp_generated.go`, `core/types/block.go`) pairs every `List()` with `ListEnd()`, and `DecodeBytes` (`decode.go:154-174`) / `Transaction.UnmarshalBinary` (`transaction.go:255-345`) / `beacon/engine/types.go:286,332,488` enforce zero trailing bytes. Slice-based helpers `rlp.SplitList` / `rlp.CountValues` / `RawList.DecodeRLP` (`rlp/raw.go:81-99,381`) check `contentsize > uint64(len(buf))-tagsize` and strictly reject `C2C20102`.
- **Surface 2 (`rlpgen` wrong-kind empty pointer bug — BUG confirmed live, unused in consensus types)**:
  - Reflection `makeNilPtrDecoder` (`rlp/decode.go:506-519`) rejects `size == 0 && kind != nilKind` with `"wrong kind of empty value (got %v, want %v)"`.
  - `rlpgen`'s `ptrOp.genDecode` (`rlp/rlpgen/gen.go:503-547`, witnessed in `rlp/rlpgen/testdata/nil.out.txt:110-127,180-197,215-232,285-302`) emits `else if size != 0 || kind != wantKind` (`:528`), routing `0x80` (`String, size 0`) on `rlp:"nilList"` pointers into the non-nil decoder (`&uint64(0)`, `&[]byte{}`) and `0xC0` (`List, size 0`) on `rlp:"nilString"` slice pointers into `&[]T{}`.
  - Across all of `vendor/go-ethereum`, only five files carry `Code generated by rlpgen`: four (`gen_header_rlp.go`, `gen_log_rlp.go`, `gen_account_rlp.go`, `gen_withdrawal_rlp.go`) are encode-only; the sole `-decoder` file (`core/types/bal/bal_encoding_rlp_generated.go` for `AccountAccess`) has no `rlp:"nil*"` pointer fields (`*uint256.Int` uses `uint256Op`, rejecting `0xC0` with `ErrExpectedString`). All tx `To` fields (`LegacyTx`, `AccessListTx`, `DynamicFeeTx`) use reflection `rlp:"nil"`, rejecting `0xC0`; `BlobTx`/`SetCodeTx` use value `common.Address`, rejecting both `0x80` and `0xC0`.
- **Surface 3 (Raw RLP `Header` optional hashes — STRICT)**: `core/types/block.go:86-107` tags optional `*common.Hash` fields with `rlp:"optional"` (not `nil`), so `0x80` fails with `"input string too short for common.Hash"`.

### besu

- **Surface 1 (Nested list bounds — STRICT)**:
  - `vendor/besu/ethereum/rlp/src/main/java/org/hyperledger/besu/ethereum/rlp/BytesValueRLPInput.java:83-106`: `init()` verifies top-level exact length when `shouldFitInputSizeExactly == true` (the default of `RLP.input(bytes)` at `RLP.java:58-64`), immediately rejecting trailing bytes (`0xC2C20102` has outer item end `3 != size 4`).
  - `BytesValueRLPInput.java:548-561`: `enterList()` computes `listEnd = nextItem()` (`currentPayloadOffset + currentPayloadSize`, already accounting for inner header bytes) and checks both `if (listEnd > size)` (`:551`) and `if (depth > 1 && (listEnd > endOfListOffset[depth - 2]))` (`:557`, throwing `RLPException` `"list ends outside of enclosing list"`). `checkElt()` (`:274`) enforces scalar/nested bounds and `leaveList(false)` (`:600`) checks `currentItem < listEndOffset`.
  - Applied across `TransactionDecoder.java`, `FrontierTransactionDecoder.java`, `AccessListTransactionDecoder.java`, `CodeDelegationTransactionDecoder.java`, `BlockAccessListDecoder.java`, and Engine API Jackson deserializers (`TransactionJson.java:66`, `BlockAccessListJson.java:67` using `RLP.input(...)`).
- **Surface 2 (Tx.To & BAL kinds — STRICT)**: Optional `To` (`FrontierTransactionDecoder.java`, `AccessListTransactionDecoder.java`) reads bytes via `readBytes(...)` which checks `!isList()` (rejecting `0xC0`) and checks `length == 0` vs `20`; EIP-4844/7702 require 20-byte `Address` (`CodeDelegationTransactionDecoder.java`). `BlockAccessListDecoder.java` strictly uses `enterList()`/`leaveList()` and scalar readers for every field.
- **Surface 3 (Raw RLP `Header` `withdrawalsRoot = 0x80` — BUG, contained post-merge)**:
  - `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/BlockHeader.java:346-350` (and duplicate `readFrom` overload at `:413-417`):
    ```java
    final Hash withdrawalHashRoot =
        !(headerRlp.isEndOfCurrentList() || headerRlp.isZeroLengthString())
            ? Hash.wrap(headerRlp.readBytes32())
            : null;
    final Long blobGasUsed = !headerRlp.isEndOfCurrentList() ? headerRlp.readLongScalar() : null;
    ```
  - When the 17th field is `0x80`, `isZeroLengthString()` is `true`, so `withdrawalHashRoot` is set to `null` **without consuming `0x80`**. Line `:350` (`:417`) then reads that exact `0x80` byte as `blobGasUsed = 0L`, and `leaveList()` (`:360`) succeeds on a 17-field header `[..., baseFee, 0x80]`! Contained post-merge because Engine API constructs headers from JSON and P2P import enforces fork-mandated non-null `withdrawalsRoot` and block-hash checks.

### erigon

- **Surface 1 (Stale `listLimit` & `uint64` underflow — IDENTICAL BUG to `geth`, contained at consensus layer)**:
  - `vendor/erigon/execution/rlp/decode.go:1202-1277`: `Stream.Kind()` snapshots `inList, listLimit := s.listLimit()` at `:1202`, consumes `1` byte via `s.consume(1)` (`:1212`) or `s.readByte()` (`:1213`) plus length bytes in `s.readUint()` (`:1245,:1262`, decrementing `s.listRem` to `L - h`), then checks stale `if inList && size > listLimit` at `:1272`.
  - `vendor/erigon/execution/rlp/decode.go:956-957`: `Stream.List()` executes `s.stack = append(s.stack, s.listRem-size); s.listRem = size`, underflowing `s.listRem - size` to `2^64 - d` (`0xFFFFFFFFFFFFFFFF` on `C2C20102`), which `ListEnd()` restores at `:972`.
  - Like `geth`, `vendor/erigon/execution/rlp/decode_test.go:98` only tests `C8C9...`, missing `C2C20102`.
  - **Containment audit across all consensus `List()` callers**: Every consensus decoder pairs every `List()` with `ListEnd()` and enforces exact trailing-byte consumption: `UnmarshalTransactionFromBinary` (`execution/types/transaction_marshalling.go`), `LegacyTx`/`AccessListTx`/`DynamicFeeTx`/`BlobTx`/`SetCodeTx` (`execution/types/*_tx.go`, `authorization.go`), `DecodeBlockAccessListBytes` (`execution/types/block_access_list.go`, checking `stream.Kind() == io.EOF`), `Header`/`Block`/`Withdrawal`/`Receipt`/`Log` (`execution/types/block.go`, `withdrawal.go`, `receipt.go`, `log.go`), and `execution/engineapi/engine_server.go`. The same mod-$2^{64}$ invariant guarantees rejection of any nested list overrun. (Erigon's non-consensus P2P helper `decodeListResponseEnvelope` in `execution/p2p/message_listener.go:290-316` omits `ListEnd()` on the outer envelope, but explicitly enforces `envelopeSize == len(stream.Peek())` and `listSize == len(payload)`.) Slice-based `execution/rlp/parse.go:95` and `raw.go:149` check bounds strictly.
- **Surface 2 (Wrong-kind empty decoding — STRICT)**: Reflection `makeNilPtrDecoder` (`execution/rlp/decode.go:550-563`) rejects wrong-kind empty values; Erigon does not use `rlpgen` for consensus decoding. `DecodeOptionalAddress` (`execution/types/rlp_address.go:41-56`) accepts only `rlp.String && size == 0` as `nil` (rejecting `0xC0` via `s.Addr()` -> `ErrExpectedString`); `BlobTx` (`blob_tx.go:385-396`) and `SetCodeTx` (`set_code_tx.go:336-347`) reject empty `To`.
- **Surface 3 (Raw RLP `Header` optional hashes — STRICT)**: `execution/types/block.go:466,500,512,524` decodes `WithdrawalsHash`, `ParentBeaconBlockRoot`, `RequestsHash`, and `BlockAccessListHash` via `s.ReadBytes(hash[:])`, which requires an exact 32-byte string and rejects `0x80`.

### evm2

- **Surface 1 (Nested list bounds — STRICT via `alloy-rlp 0.3.16`)**:
  - Both `vendor/reth/Cargo.lock:548` and `vendor/evm2/Cargo.lock:348` pin `alloy-rlp = 0.3.16` (alongside `alloy-consensus = 2.8.0`/`2.7.0`, `alloy-eips = 2.8.0`/`2.7.0`, `alloy-eip7928 = 0.4.13`/`0.4.12`).
  - `alloy_rlp::Header::decode(&mut buf)` advances `buf` past the `h`-byte header *first*, then checks `payload_length <= buf.len()` against the post-header slice length. List decoders immediately isolate the child payload with `let (mut payload, rest) = buf.split_at(payload_length)` and require `payload.is_empty()` at list end (verified directly in `vendor/reth/crates/net/eth-wire-types/src/block_access_lists.rs:55-72`, which checks `item_length = header_length + item_header.payload_length; if item_length > item_start.len() { return Err(InputTooShort) }`). Thus no nested list or string can ever read outside its parent slice.
  - Consensus & Engine API paths enforce exact-buffer consumption: `TransactionSigned::decode_2718_exact` (`vendor/reth/crates/ethereum/evm/src/lib.rs:577`), `payload.try_into_block_with_sidecar` (`vendor/reth/crates/ethereum/payload/src/validator.rs:79`), `DecodedBal::from_rlp_bytes` (`vendor/reth/crates/rpc/rpc/src/validation.rs:575`, `vendor/reth/crates/engine/tree/src/tree/payload_validator.rs:593`), and `EthereumTxEnvelope::decode_2718_exact` in `vendor/evm2/crates/eest/src/tx.rs:229`.
- **Surface 2 (Wrong-kind empty decoding — STRICT)**: `alloy_primitives::TxKind` decodes `0x80` as `Create` and a 20-byte string as `Call(addr)`, rejecting `0xC0` with `UnexpectedList`; EIP-4844/7702 require 20-byte `Address`; `alloy-eip7928` BAL decoders enforce exact list vs string headers per field.
- **Surface 3 (Raw RLP `Header` optional hashes — STRICT)**: `alloy-consensus::Header` decodes optional `B256` fields only when remaining header list payload is non-empty and requires an exact 32-byte RLP string (`0xA0 || 32B`), rejecting `0x80` with `UnexpectedLength`. `reth`/`evm2` is the only client strict across all three audited surfaces.

### ethrex

- **Surface 1 (Nested list bounds — STRICT)**:
  - `vendor/ethrex/crates/common/rlp/decode.rs:371-443` (`decode_rlp_item`): for both short lists (`0xC0..=0xF7` at `:414-420`) and long lists (`0xF8..=0xFF` at `:421-441`), checks `data.len() < list_length + payload_length + 1` (accounting for the header bytes) and returns a strictly bounded sub-slice `&data[header_len..header_len + payload_length]`.
  - `Vec<T>` (`decode.rs:270-296`) and `structs::Decoder` (`crates/common/rlp/structs.rs:54-69,104-110`) decode strictly within `payload`, enforce `payload.is_empty()` in `finish()`, and `RLPDecode::decode` (`decode.rs:31-38`) enforces `remaining.is_empty()` at top level.
  - Applied across `Transaction::decode_canonical` (`crates/common/types/transaction.rs:3836-3866`), `BlockAccessList::decode` (`crates/common/types/block_access_list.rs:755-760`), and Engine API (`crates/networking/rpc/engine/payload.rs:584,796`).
- **Surface 2 (Tx.To & BAL kinds — STRICT)**: `TxKind::decode_unfinished` (`crates/common/types/transaction.rs:1068-1076`) requires an RLP string (`!is_list`, rejecting `0xC0`) of length `0` (`Create`) or `20` (`Call`); EIP-4844/7702 decode `Address` directly (rejecting `0x80` and `0xC0`); BAL decoding enforces list/scalar kinds per field.
- **Surface 3 (Raw RLP `Header` optional hashes — BUG, contained post-merge)**:
  - `vendor/ethrex/crates/common/types/block.rs:290-298` decodes nine optional fields (`base_fee_per_gas`, `withdrawals_root`, `blob_gas_used`, `excess_blob_gas`, `parent_beacon_block_root`, `requests_hash`, `block_access_list_hash`, `slot_number`, `burned_fees`) via `decoder.decode_optional_field()` before `decoder.finish()?` (`:328`).
  - `vendor/ethrex/crates/common/rlp/structs.rs:89-100`:
    ```rust
    pub fn decode_optional_field<T: RLPDecode>(self) -> (Option<T>, Self) {
        match <T as RLPDecode>::decode_unfinished(self.payload) {
            Ok((field, rest)) => (Some(field), Self { payload: rest, ..self }),
            Err(_) => (None, self),
        }
    }
    ```
  - Because `Err(_)` is swallowed without advancing `self.payload`, `0x80` in *any* optional `H256` slot (`withdrawals_root`, `parent_beacon_block_root`, `requests_hash`, `block_access_list_hash`) returns `None` and falls through to the next optional `u64` field (`blob_gas_used` or `slot_number` or `burned_fees`), which consumes `0x80` as `Some(0)` and passes `finish()`! Contained post-merge by Engine API JSON header construction and fork-required header field/hash validation.

### nethermind

- **Surface 1 (Nested list bounds — STRICT)**:
  - Nethermind's active RLP parser is `Nethermind.Serialization.FluentRlp/RlpReader.cs` (replacing legacy `RlpStream`/`ValueDecoderContext`).
  - `RlpReader.EnterSequence<TCanonicalChecks>` (`RlpReader.cs:397-433`) computes `start` past the header bytes (`position + 1` or `position + 1 + lenOfLen`), validates `(uint)(start + length) <= (uint)buffer.Length` (`:418,:428,:447`), and returns a **sub-span** `new RlpReader(buffer.Slice(start, length), depth)` (`:432`). No nested sequence or string can read past its enclosing span; `ExitSequence` (`:456-460`) enforces `!reader.HasNext`.
  - Top-level trailing-byte checks are enforced by `RlpDecoder.DecodeComplete` (`RlpDecoder.cs:163-168`), `Rlp.Decode` (`Rlp.cs:170-176`), `TxDecoder.cs:191,206`, `TxsDecoder.cs:47,52`, `BlockAccessListDecoder.cs:38,85,160`, and `ExecutionPayload.cs`.
- **Surface 2 (Tx.To & BAL kinds — STRICT)**: `DecodeAddressOrNull` (`RlpReaderExtensions.cs:455-456`) uses `TryReadEmptyBytes()` (matching only `0x80`, rejecting `0xC0`), while `SetCodeTxDecoder.cs` and `BlobTx` require a 20-byte address. `BlockAccessListDecoder.cs` and `AccountChangesDecoder.cs` enforce strict list/scalar prefixes.
- **Surface 3 (Raw RLP `Header` optional hashes — BUG on fields 20–22, contained post-merge)**:
  - `vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/HeaderDecoder.cs:74-83`: while `WithdrawalsRoot` (`:75`) calls `DecodeKeccak()` (rejecting `0x80`), lines `:78-80` call `DecodeKeccakOrNull()` for `ParentBeaconBlockRoot`, `RequestsHash`, and `BlockAccessListHash`, accepting `0x80` as `null` (whereas `geth`, `erigon`, and `reth` reject `0x80`). Contained post-merge by Engine API JSON header construction and fork-level non-null header validation + hash matching.

## Cross-reference table

| Surface | geth | besu | erigon | reth / evm2 | ethrex | nethermind | Consensus impact |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Low-level `C2C20102` inner list entry (`Stream.Kind`/`List`) | **Accepts** (`uint64` underflow; `rlp/decode.go:1034-1050,824-827`) | Rejects (`BytesValueRLPInput.java:557`) | **Accepts** (`uint64` underflow; `execution/rlp/decode.go:1202-1277,956-957`) | Rejects (`alloy-rlp 0.3.16` `split_at`) | Rejects (`rlp/decode.rs:416-439`) | Rejects (`RlpReader.cs:432` sub-span) | None (contained by `ListEnd()`) |
| `C2C20102` / over-length inner list on Tx (0–4), BAL, Block, Engine API | Rejects (live-tested; `errNotAtEOL` / `ErrValueTooLarge` / `ErrExpectedList`) | Rejects | Rejects (balanced `ListEnd()` + EOF) | Rejects | Rejects | Rejects | **6-of-6 agree** |
| `rlpgen` `nilList`/`nilString` wrong-kind empty (`0x80`/`0xC0`) | **Accepts** (`rlpgen/gen.go:528`; live-tested) | N/A | N/A (no `rlpgen` consensus decoders) | N/A | N/A | N/A | None (no consensus `rlpgen` `nil*` fields) |
| Consensus `Tx.To` (`0xC0` on types 0–2; `0x80`/`0xC0` on types 3–4) & BAL kinds | Rejects (live-tested) | Rejects | Rejects (`rlp_address.go:41-56`) | Rejects (`TxKind`) | Rejects (`transaction.rs:1068-1076`) | Rejects (`RlpReaderExtensions.cs:455-456`) | **6-of-6 agree** |
| Raw RLP `Header` 17th field `WithdrawalsHash = 0x80` | Rejects (live-tested) | **Accepts** as `withdrawalsRoot=null, blobGasUsed=0` (`BlockHeader.java:346-350`) | Rejects (`block.go:466`) | Rejects (`alloy-consensus`) | **Accepts** as `withdrawals_root=None, blob_gas_used=Some(0)` (`block.rs:291-292`) | Rejects (`HeaderDecoder.cs:75`) | Contained (post-merge Engine API JSON + fork/hash checks) |
| Raw RLP `Header` 20th field `ParentBeaconRoot = 0x80` | Rejects (live-tested) | Rejects (`readBytes32`) | Rejects (`block.go:500`) | Rejects (`alloy-consensus`) | **Accepts** as `parent_beacon=None, slot_number=Some(0)` (`block.rs:294-297`) | **Accepts** as `ParentBeaconBlockRoot=null` (`HeaderDecoder.cs:78`) | Contained (post-merge Engine API JSON + fork/hash checks) |

## Empirical tests

### Live probe against `vendor/go-ethereum`

We wrote and executed the standalone Go probe [check_rlp_nested_list.go](probe/check_rlp_nested_list.go) against `vendor/go-ethereum` (`go -C vendor/go-ethereum run ../../items/193/probe/check_rlp_nested_list.go`). **Transparency note**: only `geth` (`vendor/go-ethereum`) was executed live in this audit pass; the other five clients (`besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) were verified strictly by source-code inspection. Full 6-client runtime differential fuzzing remains pending.

Exact stdout from `go -C vendor/go-ethereum run ../../items/193/probe/check_rlp_nested_list.go`:

```text
=== [1] Low-level rlp.Stream stale listLimit & uint64 underflow ===
  PASS  C2C20102 outer s.List() (size=2 err=<nil>)
  PASS  C2C20102 inner s.Kind() FAILS TO REJECT (bug confirmed) (kind=List size=2 err=<nil> (expected ErrElemTooLarge))
  PASS  C2C20102 inner s.List() FAILS TO REJECT & underflows stack[0] (bug confirmed) (size=2 err=<nil>)
  PASS  C2C20102 inner elements + inner ListEnd() succeed (v1=1(<nil>) v2=2(<nil>) innerListEnd=<nil>)
  PASS  C2C20102 outer s.MoreDataInList() is TRUE after overrun (stack[0]==MaxUint64) (more=true)
  PASS  C2C20102 outer s.ListEnd() catches underflow as errNotAtEOL (NOT nil, NOT ErrElemTooLarge) (err=rlp: call of ListEnd not positioned at EOL)
  PASS  C2C20102C103 outer list reads PAST declared bound into trailing C103 (2ndListSize=1(<nil>) v3=3(<nil>) 2ndListEnd=<nil>)
  PASS  C2C20102C103 outer ListEnd() still fails (stack[0] = MaxUint64 - 2) (err=rlp: call of ListEnd not positioned at EOL)
  PASS  C2820102 inner s.Kind() FAILS TO REJECT string overrun (bug confirmed) (kind=String size=2 err=<nil>)
  PASS  C2820102 s.Bytes() caught by willRead() with ErrElemTooLarge (err=rlp: element is larger than containing list)
  PASS  F83AF83A... 2-byte long-header overrun passes Kind() & List() (underflows stack[0] to MaxUint64-1) (kind=List size=58 kindErr=<nil> listErr=<nil>)
  PASS  rlp.SplitList + CountValues (raw.go) strictly rejects C2C20102 (content=c201 rest=02 countErr=rlp: value size exceeds available input length)

=== [2] rlp.DecodeBytes on C2C20102 (structs, slices, arrays) ===
  PASS  rlp.DecodeBytes(C2C20102, &struct{Inner []uint64}) REJECTED (err=rlp: input list has too many elements for struct { Inner []uint64 })
  PASS  rlp.DecodeBytes(C2C20102, &[][]uint64) REJECTED (err=rlp: value size exceeds available input length)
  PASS  rlp.DecodeBytes(C2C20102, &[1][]uint64) REJECTED (err=rlp: input list has too many elements for [1][]uint64)

=== [3] EIP-2718 / Legacy / EIP-2930 / EIP-7702 Transactions & Engine API ===
  PASS  canonical type-1 AccessListTx round-trips (len=161)
  PASS  type-1 AccessList header shrunk by 1 (AccessTuple overruns AccessList) REJECTED by UnmarshalBinary (err=rlp: expected input list for types.AccessTuple, decoding into (types.AccessListTx).AccessList[1])
  PASS  type-1 AccessTuple header shrunk by 1 (StorageKeys overruns AccessTuple) REJECTED at ListEnd (errNotAtEOL) (err=rlp: input list has too many elements for types.AccessTuple, decoding into (types.AccessListTx).AccessList[0])
  PASS  type-2 DynamicFeeTx AccessList overrun REJECTED (err=rlp: expected input list for types.AccessTuple, decoding into (types.DynamicFeeTx).AccessList[1])
  PASS  type-3 BlobTx AccessList overrun REJECTED (err=rlp: expected input list for types.AccessTuple, decoding into (types.BlobTx).AccessList[1])
  PASS  canonical type-4 SetCodeTx round-trips (len=204)
  PASS  type-4 SetCodeTx AuthList header shrunk by 1 REJECTED by UnmarshalBinary (err=rlp: expected input list for types.SetCodeAuthorization, decoding into (types.SetCodeTx).AuthList[1])
  PASS  LegacyTx outer header shrunk by 1 (scalar S overruns) REJECTED with ErrElemTooLarge (err=rlp: element is larger than containing list)

=== [4] EIP-7928 BlockAccessList (rlpgen -decoder) ===
  PASS  canonical EIP-7928 BlockAccessList decodes cleanly (accounts=1 err=<nil> len=46)
  PASS  BAL outer header shrunk by 1 (AccountAccess overruns) REJECTED (err=rlp: value size exceeds available input length)
  PASS  BAL AccountAccess header shrunk by 1 (CodeChanges overruns AccountAccess) REJECTED at ListEnd (errNotAtEOL) (err=rlp: call of ListEnd not positioned at EOL)
  PASS  BAL StorageChanges header shrunk by 1 (SlotChanges overruns StorageChanges) REJECTED (err=rlp: end of list)
  PASS  BAL empty bytes (attachAccessList rlp.DecodeBytes path) REJECTED (err=EOF)

=== [5] Block, Header, and Withdrawal RLP decoding ===
  PASS  canonical Block with Withdrawal round-trips (len=537)
  PASS  Block with Withdrawals header shrunk by 1 REJECTED (err=rlp: value size exceeds available input length)
  PASS  Block outer extblock header shrunk by 1 (Withdrawals overruns extblock) REJECTED at ListEnd (err=rlp: input list has too many elements for types.extblock)

=== [6] Wrong-kind empty decoding: reflection vs rlpgen vs consensus types ===
  PASS  reflection: C180 into *uint64 `rlp:"nilList"` REJECTED (err=rlp: wrong kind of empty value (got String, want List) for *uint64, decoding into (struct { X *uint64 "rlp:\"nilList\"" }).X)
  PASS  reflection: C180 into *[]byte `rlp:"nilList"` REJECTED (err=rlp: wrong kind of empty value (got String, want List) for *[]uint8, decoding into (struct { X *[]uint8 "rlp:\"nilList\"" }).X)
  PASS  reflection: C1C0 into *[]uint64 `rlp:"nilString"` REJECTED (err=rlp: wrong kind of empty value (got List, want String) for *[]uint64, decoding into (struct { X *[]uint64 "rlp:\"nilString\"" }).X)
  PASS  reflection: C1C0 into *common.Address `rlp:"nil"` REJECTED (err=rlp: wrong kind of empty value (got List, want String) for *common.Address, decoding into (struct { To *common.Address "rlp:\"nil\"" }).To)
  PASS  rlpgen BUG: C180 into *uint64 `rlp:"nilList"` SILENTLY ACCEPTED as &uint64(0) (err=<nil> X=0x384c2c6b7ab0 (*X=0))
  PASS  rlpgen BUG: C180 into *[]byte `rlp:"nilList"` SILENTLY ACCEPTED as &[]byte{} (err=<nil> X_nonnil=true len=0)
  PASS  rlpgen BUG: C1C0 into *[]uint64 `rlp:"nilString"` SILENTLY ACCEPTED as &[]uint64{} (err=<nil> X_nonnil=true len=0)
  PASS  LegacyTx with To=0xC0 REJECTED (err=rlp: wrong kind of empty value (got List, want String) for *common.Address, decoding into (types.LegacyTx).To)
  PASS  DynamicFeeTx with To=0xC0 REJECTED (err=rlp: wrong kind of empty value (got List, want String) for *common.Address, decoding into (types.DynamicFeeTx).To)
  PASS  SetCodeTx with To=0x80 REJECTED (err=rlp: input string too short for common.Address, decoding into (types.SetCodeTx).To)
  PASS  SetCodeTx with To=0xC0 REJECTED (err=rlp: expected input string or byte for common.Address, decoding into (types.SetCodeTx).To)
  PASS  BAL (rlpgen -decoder) StorageChanges=0x80 REJECTED with ErrExpectedList (err=rlp: expected List)
  PASS  BAL (rlpgen -decoder) StorageReads[0]=0xC0 REJECTED with ErrExpectedString (err=rlp: expected String or Byte)
  PASS  Header with 17th field (WithdrawalsHash)=0x80 REJECTED by geth (err=rlp: input string too short for common.Hash, decoding into (types.Header).WithdrawalsHash)
  PASS  Header with 20th field (ParentBeaconRoot)=0x80 REJECTED by geth (err=rlp: input string too short for common.Hash, decoding into (types.Header).ParentBeaconRoot)

Done. Checks: 46  Failures: 0
```

### Executable F-vectors (for 6-client differential fuzzing backlog)

#### F1 — Raw nested list overrun (`0xC2C20102`) on low-level RLP stream vs full decode
- **Pre-state**: None (pure RLP parser differential test).
- **Trigger**: Raw bytes `0xc2c20102` (outer list declares 2-byte payload; inner list `0xc20102` is 3 bytes) and `0xc2c20102c103` (same with trailing `0xc103`). Decode at two layers: (a) streaming `enter_list -> enter_list -> read_u64 -> read_u64 -> leave_list` without outer `leave_list`; (b) full decode into `Vec<Vec<u64>>` / `struct { Inner []uint64 }`.
- **Per-client expected outcome**:
  - Layer (a): `geth` (live-confirmed) and `erigon` succeed on inner `List()`/`Uint64()`/`ListEnd()`, underflowing outer limit to `0xFFFFFFFFFFFFFFFF` and even reading `0xc103` on the second vector; `besu`, `reth`, `ethrex`, `nethermind` reject at inner list entry.
  - Layer (b): All 6 clients reject (`geth` live-confirmed: `ErrValueTooLarge` / `errNotAtEOL`; `erigon`, `besu`, `reth`, `ethrex`, `nethermind`: error).
- **Divergence claim**: Library-layer 2-vs-4 split (`geth`, `erigon`) on `Stream.Kind()`/`Stream.List()`; zero root divergence because consensus decoders close every list with `ListEnd()`.

#### F2 — EIP-2930 / EIP-1559 / EIP-7702 typed tx with over-length nested `AccessList` / `AuthList`
- **Pre-state**: Standard Prague state with funded EOA (`nonce = 1`, `balance = 10 ETH`) signing a valid type-1 (`AccessListTx`) or type-4 (`SetCodeTx`) transaction.
- **Trigger**: Take canonical `0x01 || RLP([chainId, nonce, gasPrice, gas, to, value, data, [[to, []]], v, r, s])` where `AccessList` is `0xd7d694<20B to>c0` (24 bytes; outer payload 23 bytes). Decrement the `AccessList` list header byte by 1 (`0xd7 -> 0xd6`) while keeping the outer tx list header accurate to the total byte length. Repeat for `AccessTuple` (`0xf7 -> 0xf6` with 1 storage key) and for type-4 `AuthList` (`0xf8 <len> -> 0xf8 <len-1>`). Submit via `engine_newPayloadV3`/`V4` `transactions` array and `eth_sendRawTransaction`.
- **Per-client expected outcome**: All 6 clients reject the opaque transaction (`geth` live-confirmed: `UnmarshalBinary` fails with `expected input list for types.AccessTuple` on `AccessList[1]` / `input list has too many elements` on `AccessTuple` / `expected input list for types.SetCodeAuthorization` on `AuthList[1]`; `erigon` fails identically via mod-$2^{64}$ `ListEnd()` / type mismatch; `besu`, `reth`, `ethrex`, `nethermind` reject at nested list header check).
- **Divergence claim**: No consensus divergence expected (6-of-6 reject `INVALID` payload); verifies containment of the `geth`/`erigon` `Stream.List()` underflow across all EIP-2718 transaction types.

#### F3 — EIP-7928 Block Access List (`rlpgen -decoder`) with over-length `AccountAccess` / `StorageChanges`
- **Pre-state**: Amsterdam/EIP-7928 state executing a block touching two accounts (`0xaa..aa`, `0xbb..bb`).
- **Trigger**: Encode canonical 2-account BAL `RLP([acct1, acct2])`. Variant A: decrement `acct1`'s outer list header by 1 byte so `code_changes` overruns `acct1` while `acct2` follows in the input buffer. Variant B: decrement `acct1.storage_changes` header by 1 byte so `slot_changes` overruns into `storage_reads`. Pass raw hex bytes as `blockAccessList` in `engine_newPayloadV5` / P2P `BlockAccessLists`.
- **Per-client expected outcome**: All 6 clients reject (`geth` live-confirmed: Variant A fails at `AccountAccess` `ListEnd()` with `call of ListEnd not positioned at EOL`; Variant B fails with `rlp: end of list`; `erigon` fails identically; `besu`, `reth`, `ethrex`, `nethermind` reject at nested list header check).
- **Divergence claim**: No BAL-root or payload-validity divergence expected (6-of-6 reject).

#### F4 — Wrong-kind empty `To` (`0xC0`) on types 0–2 and `To` (`0x80`/`0xC0`) on types 3–4
- **Pre-state**: Standard Prague state with funded EOA (`nonce = 0`).
- **Trigger**: (a) Legacy tx `RLP([0, 1, 21000, 0xc0, 0, 0x80, 27, 1, 1])` and type-2 tx `0x02 || RLP([1, 0, 1, 1, 21000, 0xc0, 0, 0x80, 0xc0, 0, 1, 1])`; (b) type-4 tx with `to = 0x80` and with `to = 0xc0`. Submit to `Transaction::UnmarshalBinary` / `engine_newPayloadV3`/`V4`.
- **Per-client expected outcome**: All 6 clients reject every variant (`geth` live-confirmed: `wrong kind of empty value (got List, want String)` on types 0/2; `input string too short` / `expected input string or byte` on type 4).
- **Divergence claim**: No consensus divergence expected (6-of-6 agree), confirming `rlpgen`'s `nilList`/`nilString` bug does not leak into transaction decoding.

#### F5 — Raw RLP 17-field `Header` with `withdrawalsRoot = 0x80`
- **Pre-state**: None (raw RLP block header decoding / P2P `BlockHeaders` message).
- **Trigger**: Take a valid 16-field London/Merge header (ending with `baseFeePerGas = 1`), strip the outer list header, append a single byte `0x80` as the 17th element, and re-wrap as an RLP list. Feed to each client's raw RLP `Header` decoder.
- **Per-client expected outcome**:
  - `geth` (live-confirmed), `erigon`, `reth`, `nethermind`: **REJECT** (32-byte hash expected, got 0-byte string).
  - `besu` (`BlockHeader.java:346-350`): **ACCEPTS**, decoding `withdrawalHashRoot = null, blobGasUsed = 0L`.
  - `ethrex` (`block.rs:291-292` + `structs.rs:89-100`): **ACCEPTS**, decoding `withdrawals_root = None, blob_gas_used = Some(0)`.
- **Divergence claim**: 2-vs-4 divergence (`besu`, `ethrex`) at the raw RLP `Header` decoder layer; contained on post-merge mainnet because Engine API uses typed JSON and P2P block import enforces Shanghai/Cancun non-null `withdrawalsRoot` and canonical header-hash equality.

#### F6 — Raw RLP 20-field `Header` with `parentBeaconBlockRoot = 0x80`
- **Pre-state**: None (raw RLP block header decoding / P2P `BlockHeaders` message).
- **Trigger**: Take a valid 19-field header containing `[..., baseFee=1, withdrawalsRoot=0x56e8..421, blobGasUsed=0, excessBlobGas=0]`, append `0x80` as the 20th element, and re-wrap as an RLP list. Feed to each client's raw RLP `Header` decoder.
- **Per-client expected outcome**:
  - `geth` (live-confirmed), `besu`, `erigon`, `reth`: **REJECT** (32-byte hash expected).
  - `nethermind` (`HeaderDecoder.cs:78`): **ACCEPTS**, decoding `ParentBeaconBlockRoot = null, SlotNumber = null`.
  - `ethrex` (`block.rs:294-297` + `structs.rs:89-100`): **ACCEPTS**, skipping three `Option<H256>` fields and decoding `slot_number = Some(0)`!
- **Divergence claim**: 3-way split at raw RLP `Header` decoding (`geth`/`besu`/`erigon`/`reth` reject; `nethermind` sets `null`; `ethrex` misparses `0x80` as `slot_number = Some(0)`). Contained post-merge by Engine API JSON header construction and Cancun/Prague fork header validation.

## Conclusion

The audit establishes **`impact: contained`** across all three RLP strictness surfaces:

1. **Nested list-limit check (`C2C20102`)**: Both `geth` and `erigon` have an identical off-by-header-size stale `listLimit` bug in `Stream.Kind()` that underflows the enclosing list counter to `2^64 - d` inside `Stream.List()`. Despite this real library bug (confirmed live on `vendor/go-ethereum`), our mod-$2^{64}$ invariant and exhaustive audit of every consensus `List()` call site confirm that all six clients reject malformed nested lists across EIP-2718 transactions (types 0–4), EIP-7928 BALs, blocks, withdrawals, and `engine_newPayload*` payloads. Fixing `Stream.Kind()` in both `geth` and `erigon` to re-read `s.listLimit()` *after* parsing the header eliminates the underflow hazard for future decoders that might omit `ListEnd()`.
2. **Wrong-kind empty decoding in `rlpgen`**: `geth`'s `rlpgen` (`ptrOp.genDecode`) genuinely accepts `0x80` for `nilList` and `0xC0` for `nilString` (confirmed live), contradicting reflection `makeNilPtrDecoder`, but zero consensus types in `vendor/go-ethereum` use `rlpgen -decoder` with `rlp:"nil*"` pointers. All six clients agree on `Tx.To` and BAL field kinds.
3. **Raw RLP `Header` optional-hash `0x80`**: `besu` (`withdrawalsRoot`), `ethrex` (all optional `H256` fields falling through into `u64` fields), and `nethermind` (`ParentBeaconBlockRoot`/`RequestsHash`/`BlockAccessListHash`) accept `0x80` in optional header hash slots where `geth`, `erigon`, and `reth` reject. This is contained post-merge by Engine API typed JSON and fork/hash validation, leaving `reth` as the sole client strict across every audited surface. Full 6-client differential execution of F1–F6 is queued to advance status beyond `source-code-reviewed`.
