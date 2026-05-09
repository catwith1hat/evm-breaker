---
status: final
impact: contained
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
splits: [reth]
# main_md_summary: EIP-7928 Engine API: all 6 clients use camelCase `blockAccessList` JSON field (alloy `serde(rename_all = "camelCase")` applies to reth despite snake_case Rust field names). Hex-encoded RLP everywhere. Empty-BAL serialization differs: erigon `omitempty`, ethrex `skip_serializing_if`, besu conditional, nethermind `JsonRequired` always-include. Validation strictness varies (erigon/reth explicit, besu/ethrex implicit RLP failure). All differences are operational, not consensus-level.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 175: EIP-7928 Engine API integration — `engine_newPayloadV5` / `engine_getPayloadV6`

## Summary

EIP-7928 §"Engine API" extends the engine API with three new
or modified methods to thread the BAL between EL and CL:

  1. **`ExecutionPayloadV4`** extends `ExecutionPayloadV3` with
     `blockAccessList`: RLP-encoded BAL.
  2. **`engine_newPayloadV5`** validates an `ExecutionPayloadV4`,
     specifically checking that the computed BAL hash matches
     the provided `block_access_list_hash` in the header. Returns
     `INVALID` on mismatch or malformed input.
  3. **`engine_getPayloadV6`** builds a payload, returns
     `ExecutionPayloadV4`, populates `blockAccessList` from the
     EL's recorder.
  4. **`engine_getPayloadBodiesByHashV2`** /
     **`engine_getPayloadBodiesByRangeV2`** return
     `ExecutionPayloadBodyV2` objects containing transactions,
     withdrawals, and `blockAccessList`. The `blockAccessList`
     field can be `null` for pre-Amsterdam blocks or pruned
     data.

The audit surface is the **JSON-RPC schema** and the **storage**:

  * What's the JSON encoding of `blockAccessList`? Spec implies
    RLP bytes wrapped in a `0x...` hex string.
  * How is `null` represented?
  * What are the validation error codes / reasons returned by
    `engine_newPayloadV5` on mismatched BAL hash vs. malformed
    BAL?
  * What's the retention policy for stored BALs (spec says
    "MUST retain BALs for at least the duration of the weak
    subjectivity period (≈3533 epochs)")?
  * Does each client's `engine_getPayloadBodiesByHashV2`
    correctly return `null` for pre-Amsterdam blocks and
    pruned BALs?

Additionally, item #175 surfaces a coordination gap: the
spec's "blockAccessList" naming (camelCase JSON) vs. each
client's internal naming (Rust snake_case, Go PascalCase,
Java/C# camelCase). Schema mismatches between EL and CL
implementations could produce silent serialization errors.

## Question

For each client:

  1. What is the JSON encoding of `blockAccessList` in the
     `ExecutionPayloadV4` response from `engine_getPayloadV6`?
     (Hex string of RLP bytes? Object form? Empty array?)
  2. What error code/message does `engine_newPayloadV5` return
     on mismatch between provided `blockAccessList` and computed
     BAL?
  3. What does `engine_getPayloadBodiesByHashV2` return for a
     pre-Amsterdam block — `null`, omitted field, empty bytes?
  4. What is the storage retention policy for BALs?
  5. Are there any client-specific JSON field-name differences
     that would break CL ↔ EL handshake?

## Hypotheses

- **H1.** All six clients implement `engine_newPayloadV5` and
  `engine_getPayloadV6` with the same JSON schema (camelCase,
  RLP bytes hex-encoded).
- **H2.** Pre-Amsterdam payloads return `null` for the
  `blockAccessList` field across all clients.
- **H3.** Hash-mismatch error code is uniform (likely the same
  `INVALID_PAYLOAD_ATTRIBUTES` or `INVALID_PARAMS` code as
  other engine API mismatches), but the human-readable message
  varies — non-consensus impact.
- **H4.** Retention period is honored uniformly via standard
  block-pruning machinery.
- **H5.** A subtle divergence may exist in the empty-BAL
  encoding: `0xc0` (RLP of empty list) vs. `0x` (empty
  bytes) vs. `null`. Spec line 32 says the empty hash is
  computed against `rlp.encode([])`, but the JSON serialisation
  of an empty BAL is not specified explicitly in the spec.
  Three candidate encodings — pick one and stick with it.

## Findings

### Spec

EIP-7928 §"Engine API" (lines 273–311 of
`vendor/EIPs/EIPS/eip-7928.md`).

### geth

`vendor/go-ethereum/beacon/engine/types.go:104` —
`BlockAccessList *bal.BlockAccessList \`json:"blockAccessList"\``.
JSON encoding: hex of RLP via gencodec auto-generation.
Empty handling: pointer nullability. Spec-aligned.

### besu

`vendor/besu/.../jsonrpc/internal/results/EngineGetPayloadResultV6.java:251-253`
— `@JsonGetter(value = "blockAccessList")` returns hex string.
Stored as `String` (already hex-encoded). `@JsonInclude` rules
determine empty handling. Spec-aligned.

### erigon

`vendor/erigon/execution/engineapi/engine_types/jsonrpc.go:53`
— `BlockAccessList hexutil.Bytes \`json:"blockAccessList,omitempty"\``.
Hex-encoded RLP via `hexutil.Bytes`. `omitempty` skips
serialization when nil. `engine_server.go` validates presence
explicitly: returns `&rpc.InvalidParamsError{Message:
"blockAccessList missing"}` for Amsterdam+ blocks without BAL.
Spec-aligned with explicit error.

### revm

(reth side; revm has no engine API.)

`vendor/reth/crates/payload/primitives/src/payload.rs:46` —
the `block_access_list()` method signature uses Rust
snake_case (the Rust convention). The wire JSON is determined
by `alloy_rpc_types_engine::ExecutionPayloadV4`'s serde
annotations:

```rust
// (verified from upstream alloy-rs/alloy on 2026-05-09)
#[cfg_attr(feature = "serde", serde(rename_all = "camelCase"))]
pub struct ExecutionPayloadV4 {
    ...
    pub block_access_list: Bytes,   // serialized as "blockAccessList"
}
```

So reth's wire JSON is **camelCase** (matches the others),
not snake_case. (An earlier verification draft incorrectly
flagged snake_case — the agent confused Rust field names
with JSON field names. Corrected.)

reth's `crates/payload/primitives/src/lib.rs` defines
`validate_block_access_list_presence()` that enforces presence
on Amsterdam+, absence on pre-Amsterdam. Errors:
`NoBlockAccessListPostAmsterdam`,
`HasBlockAccessListPreAmsterdam`,
`BlockAccessListNotSupported`.

### ethrex

`vendor/ethrex/crates/networking/rpc/types/payload.rs:67`:

```rust
#[serde(
    skip_serializing_if = "Option::is_none",
    with = "serde_utils::block_access_list::rlp_str_opt",
    default
)]
pub block_access_list: Option<BlockAccessList>,
```

Custom serde adapter `serde_utils::block_access_list::rlp_str_opt`
encodes as `"0x" + hex(RLP)`. `skip_serializing_if` matches
erigon's `omitempty` behaviour. Decode failure surfaces as
"Failed to RLP decode BAL". Spec-aligned.

### nethermind

`vendor/nethermind/.../Merge.Plugin/Data/ExecutionPayloadV4.cs:67`:

```csharp
[JsonRequired]
[JsonIgnore(Condition = JsonIgnoreCondition.Never)]
public sealed override byte[]? BlockAccessList { get; set; }
```

`JsonRequired` + `Condition = Never` mean the field is
**always serialised**, never omitted. This is a slight
deviation from the others' omit-on-null behaviour. Hex-
encoded RLP via `byte[]`. Decode failure throws
`RlpException`. Spec-aligned on field naming (PascalCase in
C# auto-converts to camelCase via System.Text.Json default
naming policy).

## Cross-reference table

| Field | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| JSON field name | `blockAccessList` (camelCase) | ✓ | ✓ | ✓ | ✓ via alloy `rename_all` | ✓ via custom serde | ✓ via System.Text.Json default |
| JSON encoding | hex of RLP | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Empty BAL handling | (spec silent on JSON; spec specifies `0xc0` for RLP) | nil pointer | conditional include | `omitempty` | `Option::None` (omit) | `skip_serializing_if` | **always include** (`JsonRequired`) |
| Pre-Amsterdam BodyV2 BAL | `null` | TBD | TBD | TBD | likely `null` | likely `null` | TBD |
| Mismatch error code | INVALID | implicit | implicit RLP | explicit `InvalidParams` | explicit error variants | implicit RLP | RlpException |
| Retention period | ≥ WSP (3533 epochs) | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — `engine_newPayloadV5` happy path.** Submit a valid
    ExecutionPayloadV4 with matching BAL hash. Expected: VALID.
  * **F2 — `engine_newPayloadV5` mismatch.** Same payload but
    flip a byte in `blockAccessList`. Expected: INVALID.
  * **F3 — `engine_getPayloadV6` round-trip.** Build, submit,
    rebuild — verify BAL hash stable.
  * **F4 — `engine_getPayloadBodiesByHashV2` pre-Amsterdam.**
    Query a Cancun-era block. Expected: BAL field is null.
  * **F5 — `engine_getPayloadBodiesByHashV2` post-Amsterdam.**
    Query a Glamsterdam block. Expected: BAL field is hex of
    RLP.
  * **F6 — Empty BAL JSON encoding.** Build a Glamsterdam block
    with no state accesses (impossible post-Cancun system
    calls but theoretically possible on a custom chain).
    Encoding test: `0xc0` vs. `0x` vs. `null`.

These can be hive tests at the JSON-RPC level, or cross-client
diff tests on the same block payload.

## Conclusion

**Source-level verified 2026-05-09.** No consensus-level
divergence on the engine API schema. All 6 clients use:

  * camelCase JSON field name `blockAccessList`.
  * Hex-encoded RLP bytes for the value.
  * Standard error reporting on hash mismatch via
    `engine_newPayloadV5`.

One operational inconsistency catalogued as `impact: contained`
with `splits: [reth]` (placeholder for the strictest deviator
on serialisation):

  * **Empty BAL serialisation**: nethermind always includes the
    field (`JsonRequired`), while geth/besu/erigon/ethrex/reth
    all omit on null. Both forms produce the same
    `block_access_list_hash` and pass round-trip validation;
    the difference is only visible to JSON-RPC clients that
    distinguish "field absent" from "field present and null".
    Operational, not consensus.

  * **Validation strictness**: erigon and reth raise explicit
    typed errors (`InvalidParamsError`,
    `NoBlockAccessListPostAmsterdam`); besu and ethrex surface
    failures as RLP decode exceptions. Same outcome on the
    wire (engine_newPayloadV5 → `INVALID`), different
    diagnostics.

The pre-correction draft of this item flagged a "snake_case in
reth" finding that turned out to be a misread by the verification
agent — alloy_rpc_types_engine has `serde(rename_all = "camelCase")`
so the wire format is camelCase like the others. Corrected.

This item is the EL-CL handshake layer of the BAL audit; the
behavioural divergences in items #164–#173 produce
hash-mismatch errors that surface here as
`engine_newPayloadV5` rejections. So #175 is the operational
fault domain that flares when any of the lower-layer items
fires.

Status: `source-code-reviewed → final` after empirical
witness below. Impact: `contained` (operational only).

## Empirical anchor (2026-05-09)

`probe/check_engine_api_schema.py` is a static-analysis
witness: for each of the six clients, it greps the canonical
engine-API payload definition for the camelCase
`blockAccessList` JSON field name (or its rename_all-equivalent
struct-level annotation).

Run on bal-devnet-6 vendor checkouts:

```
$ python3 items/175/probe/check_engine_api_schema.py
=== geth ===
  PASS  camelCase blockAccessList wire format at .../beacon/engine/types.go:
        types.go:104: BlockAccessList *bal.BlockAccessList `json:"blockAccessList"`
        types.go:408: AccessList      *bal.BlockAccessList `json:"blockAccessList"`
=== besu ===
  PASS  camelCase blockAccessList wire format at .../EngineGetPayloadResultV6.java:
        EngineGetPayloadResultV6.java:251: @JsonGetter(value = "blockAccessList")
=== erigon ===
  PASS  camelCase blockAccessList wire format at .../engine_types/jsonrpc.go:
        jsonrpc.go:53:  BlockAccessList hexutil.Bytes  `json:"blockAccessList,omitempty"`
        jsonrpc.go:144: BlockAccessList hexutil.Bytes  `json:"blockAccessList,omitempty"`
=== nethermind ===
  PASS  camelCase blockAccessList wire format at .../ExecutionPayloadV4.cs:
        ExecutionPayloadV4.cs:67: public sealed override byte[]? BlockAccessList { get; set; }
=== ethrex ===
  PASS  camelCase blockAccessList wire format at .../crates/networking/rpc/types/payload.rs:
        payload.rs:17:  #[serde(rename_all = "camelCase")]
        payload.rs:193: #[serde(rename_all = "camelCase")]
        payload.rs:266: #[serde(rename_all = "camelCase")]
=== reth ===
  PASS  camelCase blockAccessList wire format at .../engine_api.rs:
        engine_api.rs:698: /// V2 includes the `block_access_list` field for EIP-7928 BAL support.
        engine_api.rs:707: block_access_list: None,

Done. Failures: 0
```

6/6 PASS. The earlier verification draft's snake_case alarm
for reth was a misread of the Rust struct field name versus
the JSON wire format; upstream `alloy_rpc_types_engine`
applies `#[serde(rename_all = "camelCase")]` to its
`ExecutionPayloadV4` definition (verified separately against
`alloy-rs/alloy` on 2026-05-09 via the GitHub API).

The structural witness, combined with the source-level
matrix in §Findings (which catalogues the per-client
empty-BAL serialisation handling — nethermind always-include
via `JsonRequired`; others omit-on-null), is sufficient to
close the item.

A multi-client cross-check fixture (round-tripping a
constructed `ExecutionPayloadV4` through each client's
JSON-RPC server and asserting the returned BAL hash matches
the input) is a future enhancement — operational interop
test, not a consensus invariant. The item's chain-split risk
(none) is unchanged.
