---
status: source-code-reviewed
impact: contained
last_update: 2026-12-14
builds_on: [160]
eips: [EIP-7928]
splits: [besu, erigon, reth, ethrex, nethermind]
# main_md_summary: EIP-7928 Engine API (2026-12-13 re-audit): 6/6 use camelCase `blockAccessList` hex RLP (`0xc0` on empty V6 payloads), `-32602` on missing/null `blockAccessList` and `INVALID` on malformed RLP in `newPayloadV5`. New 1-vs-5 `contained` schema bug: `ethrex` `ExecutionPayloadBodyV2` uses `skip_serializing_if = "Option::is_none"`, omitting `"blockAccessList"` instead of `"blockAccessList": null` on pre-Amsterdam/pruned blocks. Other `contained` quirks: `besu` accepts unprefixed hex; `erigon`/`nethermind` accept unfork-gated 3-element EIP-8298 `CodeChange`; `reth` defers structural BAL checks to post-execution; `nethermind` replaced `[JsonRequired]` with `JsonIgnoreCondition.Never`.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 175: EIP-7928 Engine API integration — `engine_newPayloadV5` / `engine_getPayloadV6`

## Summary

EIP-7928 §"Engine API" extends the Engine API with four methods and two payload structures to thread the Block-Level Access List (BAL) between EL and CL:

  1. **`ExecutionPayloadV4`** extends `ExecutionPayloadV3` with
     `blockAccessList`: hex-encoded RLP bytes of the BAL (`"0xc0"` for an empty BAL).
  2. **`engine_newPayloadV5`** validates an `ExecutionPayloadV4`, computing `keccak256(blockAccessList)` for the header's `block_access_list_hash` and verifying the executed BAL matches. Returns `INVALID` on malformed BAL RLP or hash mismatch, and `-32602` (`Invalid params`) when `blockAccessList` is missing or `null`.
  3. **`engine_getPayloadV6`** builds a payload, returns `ExecutionPayloadV4`, and populates `blockAccessList` from the EL's recorder.
  4. **`engine_getPayloadBodiesByHashV2`** / **`engine_getPayloadBodiesByRangeV2`** return `ExecutionPayloadBodyV2` objects containing `transactions`, `withdrawals`, and `blockAccessList`. The `blockAccessList` field MUST be `null` for pre-Amsterdam blocks or pruned BALs.

**Historical May 2026 audit vs. 2026-12-13 re-audit:**
The May 2026 review (`impact: contained`, placeholder `splits: [reth]`) resolved an earlier false alarm about `reth` JSON casing (confirming `alloy` applies `#[serde(rename_all = "camelCase")]`), noted `nethermind` `[JsonRequired]` always-include on `ExecutionPayloadV4` and validation strictness differences, and left `ExecutionPayloadBodyV2` pre-Amsterdam/pruned handling and BAL retention as `TBD`.

Re-auditing all six clients at the **2026-12-13** pins (`reth` now paired with `evm2 v1.0.0`) resolves both `TBD` surfaces and updates drifted schemas:

  * **6/6 aligned on `ExecutionPayloadV4` / `engine_getPayloadV6` wire format:** All six emit camelCase `"blockAccessList"` with `"0x"`-prefixed RLP bytes, and `"0xc0"` for empty Amsterdam blocks. `nethermind` removed `[JsonRequired]` on `ExecutionPayloadV4.BlockAccessList`, replacing it with `[JsonIgnore(Condition = JsonIgnoreCondition.Never)]` + `_unboundFields` binding (`GetPayloadV6DirectResponse` always writes `"blockAccessList"`). `besu` refactored `EngineGetPayloadResultV6` to wrap `ExecutionPayloadV4` directly.
  * **New 1-vs-5 `contained` bug (`ethrex`) in `engine_getPayloadBodiesByHashV2` / `ByRangeV2`:** `geth`, `besu`, `erigon`, `reth`, and `nethermind` all serialize `"blockAccessList": null` on `ExecutionPayloadBodyV2` for pre-Amsterdam or pruned blocks. **`ethrex` omits the `"blockAccessList"` key completely** because `ExecutionPayloadBodyV2.block_access_list` carries `#[serde(skip_serializing_if = "Option::is_none", ...)]`.
  * **`engine_newPayloadV5` validation differences (`contained`, cross-referenced with `items/209/README.md`):** All six return `-32602` for missing/`null` `blockAccessList` and `INVALID` for malformed RLP (`"0x"` or bad RLP). Contained quirks remain in five clients: `besu` accepts unprefixed hex on `blockAccessList`; `erigon` and `nethermind` decode 3-element EIP-8298 `CodeChange` without a Bogota fork gate (`SYNCING` on orphan Amsterdam payloads); `reth` defers structural BAL checks (sorting, uniqueness, overlap, `index <= len(txs)+1`, empty `SlotChanges`) to post-execution hash mismatch (`SYNCING` on orphan payloads with RLP-valid but structurally invalid BALs); and `besu`/`erigon`/`ethrex` evaluate malformed BAL RLP before `-38005` fork checks.
  * **BAL retention (`HISTORY_PRUNE_EPOCHS = 14299`):** EIP-7928 updated the minimum retention window from weak subjectivity (`≈3533` epochs) to `HISTORY_PRUNE_EPOCHS` (`14299` epochs = `457,568` slots). `besu`, `reth`, and `nethermind` enforce `14299` epochs explicitly; `geth` isolates BALs in `ChainFreezerBALGroup` without automatic pruning; `erigon` prunes `kv.BlockAccessList` at `RetireToBlock + 1` and regenerates from history when available; `ethrex` persists BALs with no pruning implemented.

## Question

For each client at the 2026-12-13 pins:

  1. What is the JSON encoding of `blockAccessList` in `ExecutionPayloadV4` (`engine_getPayloadV6` / `engine_newPayloadV5`) and `ExecutionPayloadBodyV2` (`engine_getPayloadBodiesByHashV2` / `ByRangeV2`)?
  2. How are empty BALs (`0xc0`) and `null`/absent BALs serialized in both `ExecutionPayloadV4` and `ExecutionPayloadBodyV2` (especially for pre-Amsterdam and pruned blocks)?
  3. How does `engine_newPayloadV5` classify missing/`null` `blockAccessList`, non-hex/`0x`-prefix errors, malformed RLP (`"0x"` or invalid items), structural BAL errors, and hash mismatches (`-32602` vs. `INVALID` vs. `SYNCING` vs. `-38005`)?
  4. How is the EIP-7928 retention policy (`HISTORY_PRUNE_EPOCHS = 14299`) implemented and pruned?
  5. Are there any JSON field-name or schema mismatches that could break CL ↔ EL interoperability?

## Hypotheses

- **H1 (JSON schema & hex RLP):** All six clients use camelCase `blockAccessList` with `"0x"`-prefixed hex-encoded RLP bytes in `ExecutionPayloadV4` and `ExecutionPayloadBodyV2`.
- **H2 (Pre-Amsterdam & pruned `ExecutionPayloadBodyV2`):** Pre-Amsterdam and pruned blocks return `"blockAccessList": null` across all six clients; a `skip_serializing_if` or `omitempty` tag on `ExecutionPayloadBodyV2` would silently drop the key instead of emitting `null`.
- **H3 (`engine_newPayloadV5` error & validation ordering):** Clients agree on `-32602` for missing/`null` `blockAccessList` and `INVALID` for malformed RLP or BAL mismatch, but diverge on `0x`-prefix enforcement, fork-check ordering (`-38005`), experimental Bogota (`EIP-8298`) RLP acceptance, and pre-execution structural validation (`SYNCING` vs. `INVALID` on orphan payloads).
- **H4 (Retention policy):** Clients retain BALs for at least `HISTORY_PRUNE_EPOCHS` (`14299` epochs) or indefinitely, returning `null` once pruned.
- **H5 (Empty BAL encoding):** Empty Amsterdam blocks serialize `blockAccessList` as `"0xc0"` (`rlp.encode([])`) rather than `"0x"` or `null` on `engine_getPayloadV6`, while rejecting `"0x"` as `INVALID` in `engine_newPayloadV5`.

## Findings

Normative quotes from `vendor/EIPs/EIPS/eip-7928.md`:
- `:43`: *"The BAL is RLP-encoded as a list of `AccountChanges`. An empty block access list encodes as `0xc0`, i.e. `rlp.encode([])`."*
- `:283-297`: `ExecutionPayloadV4` extends `ExecutionPayloadV3` with `blockAccessList`; `engine_newPayloadV5` *"Returns `INVALID` if access list is malformed or doesn't match"*; `engine_getPayloadV6` returns `ExecutionPayloadV4`.
- `:312-317`: `engine_getPayloadBodiesByHashV2` / `engine_getPayloadBodiesByRangeV2` return `ExecutionPayloadBodyV2` objects; *"The `blockAccessList` field contains the RLP-encoded BAL or `null` for pre-Amsterdam blocks or when data has been pruned. The EL MUST keep BALs available via `engine_getPayloadBodiesBy*V2` for at least `HISTORY_PRUNE_EPOCHS` (14299 epochs), the retention window of block bodies..."*

### geth

- **JSON schema & `ExecutionPayloadV4`:** `vendor/go-ethereum/beacon/engine/types.go:111,128` (`ed_codec.go:37,88`) declares `BlockAccessList []byte \`json:"blockAccessList,omitempty"\`` overridden to `hexutil.Bytes`. `BlockToExecutableData` (`types.go:517-522`) RLP-encodes `block.AccessList()` (`"0xc0"` for empty Amsterdam BAL; omitted only if `nil`/empty slice, which does not occur for valid post-Amsterdam blocks).
- **`ExecutionPayloadBodyV2`:** `types.go:565-568` declares `BlockAccessList *hexutil.Bytes \`json:"blockAccessList"\`` (pointer, **no** `omitempty`). `getBodyV2` (`eth/catalyst/api.go:1463-1480`) encodes `block.AccessList()` when present (`"0xc0"` for empty) and leaves `nil` -> `"blockAccessList": null` when pre-Amsterdam or pruned, verified by `TestGetPayloadBodyV2BlockAccessList` (`eth/catalyst/api_test.go:1763-1806`).
- **`NewPayloadV5` & `GetPayloadV6`:** `NewPayloadV5` (`eth/catalyst/api.go:959-989`) checks `params.BlockAccessList == nil` -> `-32602` (`paramsErr("missing block access list post-amsterdam")`) and `checkFork` -> `-38005` (`UnsupportedFork`) **before** `newPayload` -> `payloadToBlock` -> `ExecutableDataToBlockWithTxs` -> `attachAccessList` (`types.go:371,483-492`). `attachAccessList` rejects `"0x"` or malformed RLP as `INVALID` (`latestValidHash: nil`, `api.go:1030-1065`), and `bal.Validate` (`core/types/bal/bal_encoding.go:82-325`) checks ordering, uniqueness, disjoint read/write sets, `index <= len(txs)+1`, and `ValidateSize`. `GetPayloadV6` (`api.go:597-609`) gates on `PayloadV4` and Amsterdam/BPO3–5/Bogota forks.
- **Retention policy:** `core/rawdb/ancient_scheme.go:41,54,66` places `ChainFreezerBALTable` (`"bals"`) in its own `ChainFreezerBALGroup` (`"bal"`), separate from `ChainFreezerBlockDataGroup`. `core/blockchain.go:803,3128` only truncates `ChainFreezerBlockDataGroup`; `ChainFreezerBALGroup` has no automatic pruning call, while `eradb` returns `nil, errOutOfBounds` for `ChainFreezerBALTable` (`chain_freezer.go:393-394`). `ReadAccessListRLP` (`accessors_chain.go:618-633`) returns `nil` when absent, surfacing as `null` in `BodyV2`.

### besu

- **JSON schema & `ExecutionPayloadV4`:** Refactored since May 2026: `EngineGetPayloadResultV6.java:27,37-41` delegates `getExecutionPayload()` to `ExecutionPayloadV4` (`ExecutionPayloadV4.java:31-88`), which declares `@JsonInclude(JsonInclude.Include.NON_NULL)` and `@JsonSetter("blockAccessList")` on `BlockAccessList`. `BesuJsonModule.java:62-63` registers `BlockAccessListJson.Serializer` (`BlockAccessListJson.java:36-50`, emitting `output.encoded().toHexString()` -> `"0xc0"` when empty) and `BlockAccessListJson.Deserializer` (`:62-68`).
- **`ExecutionPayloadBodyV2`:** `ExecutionPayloadBodiesV2.java:26-49` extends `ExecutionPayloadBodiesV1` (no `NON_NULL` include) with `@JsonGetter(value = "blockAccessList") public Bytes getBlockAccessList()`. Both `EngineGetPayloadBodiesByHashV2.java:40-47` and `EngineGetPayloadBodiesByRangeV2.java:42-47` pass `blockchain.getBlockAccessListRlp(blockHash).orElse(null)`. `BytesJson.Serializer` (`BytesJson.java:33-45`) writes `"0x..."`, while `null` serializes as `"blockAccessList": null` (`EngineGetPayloadBodiesByHashV2Test.java:101-133`).
- **`EngineNewPayloadV5` & `EngineGetPayloadV6`:** `EngineGetPayloadV6.java:69-76` throws `IllegalStateException` if `payload.blockAccessList()` is empty. `EngineNewPayloadV5.java:81-93,108-139` returns `-32602` (`INVALID_BLOCK_ACCESS_LIST_PARAMS`) for missing/`null` or non-hex `blockAccessList`, and `INVALID` (`latestValidHash: null`) for `RLPException` in `BlockAccessListJson.Deserializer` (strict `BytesValueRLPInput(..., false)` + `MainnetBlockAccessListValidator`). **Contained quirks:** `BlockAccessListJson.Deserializer` (`BlockAccessListJson.java:65-66`) uses `Bytes.fromHexString` without requiring `"0x"` prefix; Jackson deserialization of `ExecutionPayloadV4` fails with `INVALID` on malformed BAL RLP **before** `validateForkSupported` (`-38005`); and semantic `MainnetBlockAccessListValidator` checks are deferred on missing parent (`SYNCING`).
- **Retention policy:** `ChainPrunerConfiguration.java:31-45` explicitly defines `HISTORY_PRUNE_EPOCHS = 14299L`, `SLOTS_PER_EPOCH = 32L`, `HISTORY_PRUNE_BLOCKS = HISTORY_PRUNE_EPOCHS * SLOTS_PER_EPOCH` (`457,568`), used as default `chainPruningBalsRetained` (with `ChainPruningStrategy.NONE` by default; `ChainDataPruner.java:177-249` prunes via `updater.removeBlockAccessList(blockHash)` when `BAL` or `ALL` pruning mode is enabled).

### erigon

- **JSON schema & `ExecutionPayloadV4`:** `vendor/erigon/execution/engineapi/engine_types/jsonrpc.go:54` declares `BlockAccessList *hexutil.Bytes \`json:"blockAccessList,omitempty"\``. `ExecutionPayloadFromBlock` (`payload_conversion.go:64-71`) populates `&bal` from `block.BlockAccessListSidecar().Bytes()` (`0xc0` when empty). `blobs_bundle_fastjson.go:75-77` writes `ethjson.Data(s, "blockAccessList", *p.BlockAccessList)` whenever `p.BlockAccessList != nil`.
- **`ExecutionPayloadBodyV2`:** `jsonrpc.go:162-166` declares `BlockAccessList *hexutil.Bytes \`json:"blockAccessList" ethjson:"data"\`` (no `omitempty`), and `gen_executionpayloadbodyv2_json.go:32-36` explicitly writes `s.Field("blockAccessList").WriteNil()` (`null`) when `nil`, or `"0x..."` otherwise. `GetPayloadBodiesByHash` / `GetPayloadBodiesByRange` (`execution/execmodule/getters.go:293-310,340-357`) read `kv.BlockAccessList` and, if empty/pruned, call `regenerateBlockAccessList` (`:374-388` -> `bal/regenerator.go:84-94`), returning `nil` -> `"blockAccessList": null` for pre-Amsterdam blocks (`header.BlockAccessListHash == nil`) or `state.ErrPruned`.
- **`NewPayloadV5` & `GetPayloadV6`:** `engine_server.go:477-515` checks `req.BlockAccessList == nil` -> `-32602` (`"blockAccessList missing"`), then calls `DecodeBlockAccessListSidecarForBlock`, returning `INVALID` on decode error (`:483-489`) and `INVALID` on block-hash mismatch or `ValidateForBlock` failure (`:546-572`). **Contained quirks:** `execution/types/block_access_list.go:669-708` decodes 3-element EIP-8298 `CodeChange` without checking Bogota activation (`SYNCING` on orphan Amsterdam payloads, rejected later once parent is known), and malformed BAL RLP returns `INVALID` before `UnsupportedForkError` (`-38005`, `:508-515`). `GetPayloadV6` (`engine_api_methods.go:128-135`, `engine_server.go:835-914`) enforces `GloasVersion` / `IsAmsterdam`.
- **Retention policy:** `execution/stagedsync/stage_execute.go:676,717-730` prunes `kv.BlockAccessList` up to `blockPruneTo = s.RetireToBlock + 1` (snapshot retirement horizon); when pruned from MDBX, `GetPayloadBodiesBy*` attempts historical re-derivation via `balRegenerator` and returns `null` on `state.ErrPruned`.

### evm2

(`vendor/evm2` v1.0.0 is the EVM execution library and has no Engine API layer; Engine API handling lives in `vendor/reth`.)

- **JSON schema & `ExecutionPayloadV4`:** `vendor/reth/Cargo.lock:262-263,681-683` pins `alloy-rpc-types-engine = "2.8.0"` and `alloy-eip7928 = "0.4.13"`. `ExecutionPayloadV4` uses `#[serde(rename_all = "camelCase")]` with non-optional `block_access_list: Bytes` (`engine_api.rs:2515-2526`, `ethereum/node/tests/it/testing.rs:41`). `BuiltPayload::try_into_v6` (`crates/ethereum/engine-primitives/src/payload.rs:176-195`) requires `block_access_list` (`MissingBlockAccessList` error if absent) and converts via `ExecutionPayloadV4::from_block_unchecked_with_bal` (`0xc0` when empty).
- **`ExecutionPayloadBodyV2`:** `engine_api.rs:856-867,953-983,1040-1061` initializes `ExecutionPayloadBodyV2` with `block_access_list: None` and attaches `BalProvider::get_bals_by_hashes` results (`Vec<Option<Bytes>>`). `ExecutionPayloadBodyV2` serializes `None` as `"blockAccessList": null` and `Some(bytes)` as `"0x..."`, tested in `get_payload_bodies_by_hash_v2_returns_block_access_list_from_store` (`engine_api.rs:2298-2350`), `get_payload_bodies_by_range_v2_returns_block_access_lists_from_store` (`:2353-2401`), and `tests/e2e/restart.rs:295-315`.
- **`new_payload_v5` & `get_payload_v6`:** `validate_block_access_list_presence` (`crates/payload/primitives/src/lib.rs:285-322,610-616`) enforces `Some` for V5/V6 payloads (`NoBlockAccessListPostAmsterdam` -> `-32602`) and `None` for V1–V4 (`BlockAccessListNotSupported`), ordered before timestamp fork checks (`-38005`). In `payload_validator.rs:592-602`, `DecodedBal::from_rlp_bytes` rejects `"0x"` or malformed RLP as `INVALID` (`latestValidHash: null`) and `validate_gas_limit` rejects over-cap BALs pre-execution. **Contained quirks:** `payload_validator.rs` / `evm2::Bal::try_from` perform no pre-execution structural BAL checks (ordering, uniqueness, read/write overlap, empty `SlotChanges`, `index <= len(txs)+1`), deferring them to post-execution `BlockAccessListHashMismatch` (`SYNCING` on orphan structurally-invalid BALs); and invalid EIP-7702 bytecode in `code_changes` returns `latestValidHash: null` in parallel mode vs. `Some(parent_hash)` in sequential mode (`items/209/README.md`).
- **Retention policy:** `RocksDBBalStore` (`crates/storage/provider/src/bal/rocksdb.rs:2,49-76,201-206`) defaults `retention_distance` to `alloy_eip7928::BAL_RETENTION_PERIOD_SLOTS` (`14299 * 32 = 457,568`), optionally capped by `bodies_history` prune mode (`with_bodies_prune_mode`), and prunes via `persistence.rs:233-240`.

### ethrex

- **JSON schema & `ExecutionPayloadV4`:** `vendor/ethrex/crates/networking/rpc/types/payload.rs:20,65-70` declares `#[serde(rename_all = "camelCase")]` with `#[serde(skip_serializing_if = "Option::is_none", with = "serde_utils::block_access_list::rlp_str_opt", default)] pub block_access_list: Option<BlockAccessList>`. `serde_utils::block_access_list::rlp_str_opt` (`crates/common/serde_utils.rs:958-1005`) now strictly requires `"0x"` prefix (`strip_prefix("0x")`, `:976-978`) and serializes `Some(bal)` as `"0x" + hex(bal.encode_to_vec())` (`"0xc0"` on empty `GetPayloadV6Request` responses, `engine/payload.rs:1256-1260`).
- **`ExecutionPayloadBodyV2` — CONFIRMED `contained` 1-vs-5 BUG:** `crates/networking/rpc/types/payload.rs:1042-1053` declares:
  ```rust
  #[derive(Clone, Debug, Serialize, Deserialize)]
  #[serde(rename_all = "camelCase")]
  pub struct ExecutionPayloadBodyV2 {
      pub transactions: Vec<EncodedTransaction>,
      pub withdrawals: Option<Vec<Withdrawal>>,
      #[serde(
          skip_serializing_if = "Option::is_none",
          with = "serde_utils::block_access_list::rlp_str_opt",
          default
      )]
      pub block_access_list: Option<BlockAccessList>,
  }
  ```
  Unlike `withdrawals` (line 1046, which serializes `None` as `"withdrawals": null`), `block_access_list` has `skip_serializing_if = "Option::is_none"`. When `bal_for_block` (`engine/payload.rs:1358-1397`) returns `Ok(None)` — for **any pre-Amsterdam block** or **unavailable/pruned BAL** — `GetPayloadBodiesByHashV2Request` (`:1424-1438`) and `GetPayloadBodiesByRangeV2Request` (`:1477-1503`) **omit the `"blockAccessList"` key completely** instead of emitting `"blockAccessList": null`, violating EIP-7928:315.
- **`NewPayloadV5Request` & `GetPayloadV6Request`:** `NewPayloadV5Request::parse` (`engine/payload.rs:550-597`) extracts raw `blockAccessList` bytes: missing/`null`/non-`0x`/invalid-hex -> `-32602` (`RpcErr::WrongParam`), while undecodable RLP or `"0x"` sets `undecodable_bal = true` and returns `INVALID` (`"Failed to RLP decode BAL: ..."`, `latestValidHash: null`, `:641-651`) before `validate_execution_payload_v5` (`:1600-1608`) and fork checks (`-38005`). `BorrowedExecutionPayloadV5` (`types/payload.rs:464-500`) and fast-path `NewPayloadV5Parts` (`engine/payload.rs:778-817`) match the same semantics.
- **Retention policy:** BALs are persisted in RocksDB table `BLOCK_ACCESS_LISTS` (`crates/storage/api/tables.rs:124`, `store.rs:7484-7550`) with **no BAL pruning implemented**; `bal_for_block` (`engine/payload.rs:1364-1396`) also regenerates missing BALs from historical state if available and validates commitment (`matches_commitment`) before serving.

### nethermind

- **JSON schema & `ExecutionPayloadV4`:** Refactored since May 2026: `[JsonRequired]` was removed from `ExecutionPayloadV4.BlockAccessList` (`vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/Data/ExecutionPayloadV4.cs:271-272`), replaced by:
  ```csharp
  [JsonIgnore(Condition = JsonIgnoreCondition.Never)]
  public sealed override byte[]? BlockAccessList { get; set => field = Bind(value, PayloadFields.BlockAccessList); }
  ```
  `Bind(...)` (`ExecutionPayload.cs:89-106`) tracks missing/`null` fields via `_unboundFields`, and `GetPayloadV6Handler` (`Handlers/GetPayloadV6Handler.cs:26`) returns `GetPayloadV6DirectResponse` -> `GetPayloadDirectResponseWriter.WriteV6Async` (`Data/GetPayloadDirectResponseWriter.cs:134-140,171-186`), which always writes `"blockAccessList":` (`"0xc0"` for empty Amsterdam BAL; `"null"` if null).
- **`ExecutionPayloadBodyV2`:** `ExecutionPayloadBodyV2Result.cs:41-43` annotates `[JsonIgnore(Condition = JsonIgnoreCondition.Never)] public byte[]? BlockAccessList { get; set; }`, and `PayloadBodiesV2DirectResponse` -> `PayloadBodiesDirectResponseWriter.WriteBlockAccessList` (`PayloadBodiesV1DirectResponse.cs:200-220`) always writes `,"blockAccessList":null` when absent (pre-Amsterdam or pruned) and `"0x..."` when present.
- **`NewPayload` V5 & `GetPayloadV6`:** `IExecutionPayloadParams.cs:159-282` returns `-32602` (`ValidationResult.Fail` via `HasUnboundField` / `ValidateEngineApiVersionParams`) when `BlockAccessList` is omitted/`null` or non-hex, and `INVALID` (`ValidationResult.Invalid`, `latestValidHash: null`) for `"0x"` (`HasCompleteRlpListEnvelope` `:168-172`) or `RlpReaderException`. **Contained quirk:** `CodeChangeDecoder.cs:25-45` decodes 3-element EIP-8298 `CodeChange` without gating on Bogota, returning `SYNCING` on orphan Amsterdam `newPayloadV5` payloads (`TryDeferBlockAccessListDecode` only runs `BlockAccessListDecoder.Validate` when parent is unknown, `ExecutionPayloadV4.cs:134-187`; see `items/209/README.md`).
- **Retention policy:** `HistoryRetentionConstants.HistoryPruneEpochs = 14299` (`Nethermind.Core/HistoryRetentionConstants.cs:11`), wired to `MinBalRetentionEpochs` (`ChainSpecLoader.cs:117`, `00_Olympic.cs:26`) and `HistoryPruner` (`Nethermind.History/HistoryPruner.cs:158-165`), which prunes `BlockAccessListStore` (`DbNames.BlockAccessLists`) only beyond `HistoryPruneEpochs` (`457,568` blocks).

## Cross-reference table

| Surface | Spec (EIP-7928) | `geth` | `besu` | `erigon` | `evm2` / `reth` | `ethrex` | `nethermind` | Consensus Verdict |
|---|---|---|---|---|---|---|---|---|
| `ExecutionPayloadV4` JSON field | `blockAccessList` (camelCase) | ✓ (`types.go:111`) | ✓ (`ExecutionPayloadV4.java:69`) | ✓ (`jsonrpc.go:54`) | ✓ (`alloy-rpc-types-engine` `rename_all`) | ✓ (`payload.rs:20,70`) | ✓ (`ExecutionPayloadV4.cs:272`) | **6/6 aligned** |
| `blockAccessList` encoding | `"0x..."` hex of RLP | ✓ `hexutil.Bytes` | ✓ `BlockAccessListJson` (**no `0x` check**) | ✓ `hexutil.Bytes` | ✓ `alloy` `Bytes` | ✓ `rlp_str_opt` (strict `0x`) | ✓ `byte[]?` + `HexWriter` | **1-vs-5 `contained`** (`besu` unprefixed hex) |
| Empty Amsterdam BAL (`getPayloadV6`) | `"0xc0"` (`rlp.encode([])`) | ✓ `"0xc0"` | ✓ `"0xc0"` | ✓ `"0xc0"` | ✓ `"0xc0"` | ✓ `"0xc0"` | ✓ `"0xc0"` | **6/6 aligned** |
| `ExecutionPayloadV4` when `null` | (V4 always non-null post-Amsterdam) | omit (`omitempty`) | omit (`NON_NULL`) | omit (`omitempty`) | non-optional `Bytes` on V4 | omit (`skip_serializing_if`) | `"blockAccessList": null` (`JsonIgnoreCondition.Never`) | Operational (`nethermind` emits `null`) |
| `BodyV2` pre-Amsterdam / pruned BAL | `"blockAccessList": null` | ✓ `null` | ✓ `null` | ✓ `null` (regenerates if state kept) | ✓ `null` | **OMITS key** (`skip_serializing_if`) | ✓ `null` | **1-vs-5 `contained`** (`ethrex`) |
| `newPayloadV5` missing/`null` vs. bad RLP / `"0x"` | `-32602` / `INVALID` | `-32602` / `INVALID` | `-32602` / `INVALID` (before `-38005`) | `-32602` / `INVALID` (before `-38005`; 8298 leak) | `-32602` / `INVALID` (no pre-exec struct check) | `-32602` / `INVALID` (before `-38005`) | `-32602` / `INVALID` (8298 leak) | **Contained quirks** (`besu`, `erigon`, `reth`, `ethrex`, `nethermind`) |
| BAL retention (`HISTORY_PRUNE_EPOCHS`) | `>= 14299` epochs | `ChainFreezerBALGroup` (no auto-prune) | `14299` epochs (`ChainPrunerConfiguration`) | Prunes at `RetireToBlock+1` + regenerates | `BAL_RETENTION_PERIOD_SLOTS` (`14299*32`) | Infinite (no BAL prune + regenerates) | `14299` epochs (`HistoryPruner`) | **6/6 safe** (no premature drop) |

## Empirical tests

### Static schema probe (2026-12-13)

Updated `items/175/probe/check_engine_api_schema.py` to match the 2026-12-13 `besu` (`ExecutionPayloadV4.java`) and `nethermind` (`ExecutionPayloadV4.cs` C# `field` property) definitions and ran it against all six vendor trees:

```text
$ python3 items/175/probe/check_engine_api_schema.py
=== geth ===
  PASS  camelCase blockAccessList wire format at vendor/go-ethereum/beacon/engine/types.go:
  types.go:111: BlockAccessList []byte              `json:"blockAccessList,omitempty"`
  types.go:567: BlockAccessList *hexutil.Bytes `json:"blockAccessList"`

=== besu ===
  PASS  camelCase blockAccessList wire format at vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/parameters/ExecutionPayloadV4.java:
  ExecutionPayloadV4.java:69: @JsonSetter("blockAccessList")

=== erigon ===
  PASS  camelCase blockAccessList wire format at vendor/erigon/execution/engineapi/engine_types/jsonrpc.go:
  jsonrpc.go:54: BlockAccessList *hexutil.Bytes        `json:"blockAccessList,omitempty"`
  jsonrpc.go:165: BlockAccessList *hexutil.Bytes    `json:"blockAccessList" ethjson:"data"`

=== nethermind ===
  PASS  camelCase blockAccessList wire format at vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/Data/ExecutionPayloadV4.cs:
  ExecutionPayloadV4.cs:272: public sealed override byte[]? BlockAccessList { get; set => field = Bind(value, PayloadFields.BlockAccessList); }

=== ethrex ===
  PASS  camelCase blockAccessList wire format at vendor/ethrex/crates/networking/rpc/types/payload.rs:
  payload.rs:20: #[serde(rename_all = "camelCase")]
  payload.rs:421: #[serde(rename_all = "camelCase")]
  payload.rs:465: #[serde(rename_all = "camelCase")]

=== reth ===
  PASS  camelCase blockAccessList wire format at vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs:
  engine_api.rs:855: /// V2 includes the `block_access_list` field for EIP-7928 BAL support.
  engine_api.rs:962: block_access_list: None,
  engine_api.rs:974: let bals = self.get_block_access_lists_by_hashes(hashes).await?;

Done. Failures: 0
```

### Executable F-vectors

#### F1 — `engine_getPayloadBodiesByHashV2` / `ByRangeV2` on pre-Amsterdam or pruned block (`contained`, 1-vs-5)
- **Pre-state:** Node holds a canonical Cancun/Prague/Osaka block `B_pre` (number `N`, hash `H_pre`, `block_access_list_hash = null`) or an Amsterdam block whose stored BAL was pruned and parent state is unavailable.
- **Trigger:** JSON-RPC call `{"jsonrpc":"2.0","id":1,"method":"engine_getPayloadBodiesByHashV2","params":[["<H_pre>"]]}` (or `engine_getPayloadBodiesByRangeV2` at `[N, 1]`).
- **Per-client expected outcome:**
  - `geth`, `besu`, `erigon`, `reth`, `nethermind`: return `[{"transactions":[...],"withdrawals":[...],"blockAccessList":null}]`.
  - `ethrex`: `ExecutionPayloadBodyV2` has `#[serde(skip_serializing_if = "Option::is_none")]`, returning `[{"transactions":[...],"withdrawals":[...]}]` with `"blockAccessList"` key omitted.
- **Divergence claim:** Engine API JSON schema divergence (`contained` — breaks strict CL/consumer deserializers requiring the `"blockAccessList"` field in `ExecutionPayloadBodyV2`; no chain split).

#### F2 — `engine_newPayloadV5` happy path & empty Amsterdam BAL round-trip (`0xc0`) (`none` — 6/6 aligned)
- **Pre-state:** Amsterdam active; `engine_forkchoiceUpdatedV4` builds an empty-tx block with no state transitions (or custom chain without system calls) producing `blockAccessList = []`.
- **Trigger:** Call `engine_getPayloadV6(payloadId)`, inspect `executionPayload.blockAccessList`, and submit it back via `engine_newPayloadV5`.
- **Per-client expected outcome:** All six clients emit `"blockAccessList": "0xc0"` from `engine_getPayloadV6` and accept `VALID` on `engine_newPayloadV5`.
- **Divergence claim:** None.

#### F3 — `engine_newPayloadV5` with `"blockAccessList": "0x"` vs. `"blockAccessList": null` (`none` on headline rule)
- **Pre-state:** Amsterdam active; parent header known.
- **Trigger:** (a) Send `engine_newPayloadV5` with `"blockAccessList": null` (or key omitted); (b) send `engine_newPayloadV5` with `"blockAccessList": "0x"` and `blockHash` updated accordingly.
- **Per-client expected outcome:** All six clients return JSON-RPC error `-32602` for (a), and `{status: "INVALID", latestValidHash: null}` for (b).
- **Divergence claim:** None on canonical status/code.

#### F4 — `engine_newPayloadV5` with unprefixed hex `blockAccessList` (`"c0"`) (`contained`, 1-vs-5)
- **Pre-state:** Amsterdam active; valid empty-BAL payload except `blockAccessList` is serialized as `"c0"` instead of `"0xc0"`.
- **Trigger:** Submit via `engine_newPayloadV5`.
- **Per-client expected outcome:**
  - `geth`, `erigon`, `reth`, `ethrex` (`serde_utils.rs:976-978`), `nethermind`: reject with `-32602` (invalid hex / missing `0x` prefix).
  - `besu`: `BlockAccessListJson.Deserializer` (`Bytes.fromHexString`) accepts `"c0"` and processes the payload (`VALID`).
- **Divergence claim:** Contained Engine API input-validation leniency in `besu`.

#### F5 — `engine_newPayloadV5` orphan payload with 3-element EIP-8298 `CodeChange` or unsorted BAL (`contained`)
- **Pre-state:** Amsterdam active (Bogota/EIP-8298 inactive); parent hash `P` is unknown to the EL (orphan payload).
- **Trigger:** Submit `engine_newPayloadV5` with (a) `CodeChanges = [[1, 0x80, 0x1111...1111]]` (3-element EIP-8298 tuple) or (b) RLP-valid `BlockAccessList` with unsorted addresses and matching `blockHash`.
- **Per-client expected outcome:**
  - For (a): `geth`, `besu`, `reth`, `ethrex` return `INVALID` (`latestValidHash: null`); `erigon` and `nethermind` return `SYNCING` (rejecting once `P` is available).
  - For (b): `geth`, `besu`, `erigon`, `ethrex`, `nethermind` validate sorting pre-execution and return `INVALID`; `reth` defers structural validation to post-execution and returns `SYNCING` while `P` is missing.
- **Divergence claim:** Contained orphan-payload `SYNCING` vs. `INVALID` split; all six reject as `INVALID` once parent `P` is present.

## Conclusion

**Source-level re-verified 2026-12-14 against 2026-12-13 pins.** No consensus-level state-root divergence arises from the EIP-7928 Engine API layer itself (consensus BAL execution divergences live in `items/209/README.md` and related items), so `impact: contained` remains accurate, while the stale May 2026 placeholder `splits: [reth]` is replaced by `splits: [besu, erigon, reth, ethrex, nethermind]` to reflect the confirmed `contained` Engine API deviations on the current pins:

  1. **`ethrex` omits `"blockAccessList"` in `ExecutionPayloadBodyV2` (1-vs-5 `contained` bug):** `ExecutionPayloadBodyV2.block_access_list` carries `#[serde(skip_serializing_if = "Option::is_none")]`, omitting the key instead of emitting `"blockAccessList": null` for pre-Amsterdam or pruned blocks. The other five (`geth`, `besu`, `erigon`, `reth`, `nethermind`) emit `null` as specified by EIP-7928:315.
  2. **All 6 aligned on `ExecutionPayloadV4` / `engine_getPayloadV6` wire format:** CamelCase `blockAccessList`, `"0x"`-prefixed RLP hex, and `"0xc0"` for empty Amsterdam BALs. (`nethermind` replaced `[JsonRequired]` with `[JsonIgnore(Condition = JsonIgnoreCondition.Never)]`.)
  3. **Contained `engine_newPayloadV5` validation quirks:** All six return `-32602` on missing/`null` `blockAccessList` and `INVALID` on `"0x"` or malformed RLP, with `contained` edge differences in `besu` (unprefixed hex accepted; malformed RLP before `-38005`), `erigon`/`nethermind` (unfork-gated 3-element EIP-8298 `CodeChange` -> `SYNCING` on orphan), `ethrex` (`undecodable_bal` before `-38005`), and `reth` (defers structural BAL invariants to post-execution -> `SYNCING` on orphan).
  4. **Retention (`HISTORY_PRUNE_EPOCHS = 14299`):** `besu`, `reth`, and `nethermind` enforce `14299` epochs; `geth` and `ethrex` do not automatically prune BALs; `erigon` prunes `kv.BlockAccessList` at `RetireToBlock + 1` with historical re-derivation fallback.

Next step to advance from `source-code-reviewed` to `fuzzed`: execute `F1`–`F5` JSON-RPC payloads against live devnet/Hive instances of all six clients.
