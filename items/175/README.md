---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-7928]
splits: []
# main_md_summary: EIP-7928 §"Engine API" extends ExecutionPayload with a `blockAccessList` field, defines `engine_newPayloadV5` validating it and `engine_getPayloadV6` building it. Cross-client RPC schema audit needed: types, JSON encoding (hex strings vs. RLP-bytes), null handling for pre-Amsterdam payloads, retrieval methods (`engine_getPayloadBodiesByHashV2`).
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

TODO: read `eth/protocols/engine/types.go` (or equivalent) for
`ExecutionPayloadV4` definition. Look at
`eth/protocols/engine/handlers.go` for `engine_newPayloadV5`
implementation.

### besu

TODO: `consensus/.../EngineNewPayloadV5.java` and adjacent.

### erigon

TODO.

### revm

reth-side: `crates/rpc/rpc-engine-api/src/types.rs` for
ExecutionPayloadV4. revm itself doesn't have an engine API.

### ethrex

TODO:
`vendor/ethrex/crates/networking/rpc/engine/payload.rs` and
adjacent.

### nethermind

TODO.

## Cross-reference table

| Field | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| JSON encoding | hex of RLP | TBD | TBD | TBD | TBD | TBD | TBD |
| Empty BAL encoding | `0xc0` (RLP `[]`) | TBD | TBD | TBD | TBD | TBD | TBD |
| Pre-Amsterdam BodyV2 BAL | `null` | TBD | TBD | TBD | TBD | TBD | TBD |
| Mismatch error code | INVALID | TBD | TBD | TBD | TBD | TBD | TBD |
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

## Mainnet reachability

Glamsterdam not yet activated. Engine API is the EL-CL
interface; any schema divergence breaks block production / sync
between mismatched EL-CL pairs. Post-activation, this
divergence is mainnet-reachable for every block built or
validated by an EL whose schema doesn't match the consuming CL.

## Conclusion

Drafting; needs source-read across all 6 clients' engine API
implementations. The most likely divergences are at the JSON-
encoding boundary (empty BAL representation) and the pre-
Amsterdam null handling.

This item is the EL-CL handshake layer of the BAL audit; the
behavioural divergences in items #164–#173 produce
hash-mismatch errors that surface here as
`engine_newPayloadV5` rejections. So #175 is the operational
fault domain that flares when any of the lower-layer items
fires.
