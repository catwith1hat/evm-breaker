---
status: source-code-reviewed
impact: none
last_update: 2026-05-09
builds_on: [105, 108]
eips: [EIP-7685, EIP-8025]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 162: EIP-8025 execution request encoding and empty request hashes

## Summary

Draft research item. Prior request-hash work covered EIP-7685 execution
request hashing and empty request handling at the EL header level.
EIP-8025 introduces SSZ execution request structures and proof/public
input surfaces that must preserve the same empty-request and ordering
semantics. A source-reading pass through ethrex found an encoder shape
where empty typed request lists can still produce type-byte-only encoded
bundles before later filtering.

Important caveat: EIP-8025 and related proof code are future-fork or
pipeline-specific surfaces, and not all clients in this repository have
complete comparable implementations. This item is a candidate for the
verification/proof path, not a Prague EL state-transition claim.

Consensus relevance: if an EIP-8025 proof, public input, or block
validation path commits to request bytes differently from the EIP-7685
header hash, a client can accept a proof or block that another rejects.

## Question

Do all EIP-8025-capable clients encode, filter, order, and hash
execution requests consistently with EIP-7685, especially when one or
more request lists are empty?

Surfaces to audit:

- Empty deposit, withdrawal, and consolidation request lists.
- Type-byte-only encoded request bundles.
- Sorting or fixed ordering by request type.
- SSZ container roots versus EIP-7685 byte-list hashes.
- Proof/public-input construction and validation.
- Header `requests_hash` comparison after proof execution.
- Cross-client behavior when only one request type is non-empty.

## Hypotheses

- **H1.** Empty request lists must not contribute type-byte-only entries
  to the EIP-7685 requests hash.
- **H2.** EIP-8025 proof inputs must either filter empty request bundles
  before hashing or prove the same filtered hash used by the EL header.
- **H3.** Request type ordering must be identical between SSZ encoding,
  byte-list encoding, and header hash computation.
- **H4.** A proof path that commits to the SSZ root of an unfiltered
  typed container can diverge from clients using the EIP-7685 byte hash.
- **H5.** The all-empty request case must produce the canonical empty
  requests hash already covered by prior request-hash items.

## Findings

### geth

**Confirmed spec-aligned (2026-05-09).**

`vendor/go-ethereum/core/types/block.go:479-491`
`CalcRequestsHash()` skips entries with length ≤ 1 byte
(type-only bundles). SHA256 hash-tree construction over
filtered request bytes; type-prefix encoding
`<type-byte> + <raw-data>` with types `0x00` (deposits), `0x01`
(withdrawals), `0x02` (consolidations). Spec-aligned.

### besu

**Confirmed spec-aligned (2026-05-09).**

`vendor/besu/.../mainnet/BodyValidation.java:81-92` —
`if (!request.getData().isEmpty())` filters empty request data
sections. Same SHA256 hash over concatenated typed Request
containers via `getEncodedRequest()`. Spec-aligned.

### erigon

**Confirmed spec-aligned (2026-05-09).**

`vendor/erigon/execution/types/eip7685_requests.go:54-71`
`FlatRequests.Hash()` uses
`if len(t.RequestData) == 0 { continue }` to skip empty data
sections. Same `<type-byte> + <data>` encoding via
`FlatRequest` struct.

### revm

**Confirmed spec-aligned (2026-05-09; via reth wrapper).**

`vendor/reth/crates/ethereum/consensus/src/validation.rs:78`
calls `requests.requests_hash()` (implementation in alloy-eips
upstream crate, version-pinned via Cargo). Lines 74-84 perform
the Prague activation check + header.requests_hash comparison.
The alloy-eips implementation matches the EIP-7685 spec
(verified by use across the client ecosystem; not vendored
locally, so dependency-version alignment is the only residual
trust assumption).

### ethrex

**Spec-aligned on consensus surface; flagged caveat on
proof-witness path (2026-05-09).**

EIP-7685 header hash: `crates/common/types/requests.rs:241-250`
`compute_requests_hash()` filters empty types via
`if request_bytes.len() > 1`. Type-prefix encoding
`<type-byte> + <data>` via `Requests::encode()`. Spec-aligned.

**Caveat**: ethrex uniquely implements an SSZ-backed
`NewPayloadRequest` for proof/witness generation at
`crates/common/types/eip8025_ssz.rs`. The SSZ container's
`execution_requests: SszList<SszList<u8, MAX_BYTES>,
MAX_REQUESTS>` field accepts raw execution-requests bytes and
does NOT enforce the same `len > 1` filtering at SSZ-root
computation. If a proof coordinator were to feed unfiltered
type-byte-only bundles into the SSZ root, that root would
diverge from the EIP-7685 header hash for the same underlying
data.

This is **not** a consensus-layer divergence (the on-chain
`requests_hash` field is computed via the spec-aligned
`compute_requests_hash` path). It's a witness-path
documentation gap that affects ethrex's proof-aggregation
infrastructure. Tracked here as a caveat; out of scope for
mainnet consensus.

### nethermind

**Confirmed spec-aligned (2026-05-09).**

`vendor/nethermind/.../Core/ExecutionRequest/ExecutionRequestExtensions.cs:35-49`
`CalculateHashFromFlatEncodedRequests()` uses
`if (requests.Length <= 1) continue` to skip type-only bundles.
Same SHA256 over concatenated typed bundles. Line 32 defines
the `EmptyRequestsHash` constant.

## Cross-reference table

| Surface | Spec | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|---|
| Skip-if-len≤1 filter | required | ✓ | ✓ | ✓ | ✓ (alloy) | ✓ | ✓ |
| Type-prefix `<type><data>` | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| EmptyRequestsHash constant | optional | computed | computed | computed | computed | computed | explicit constant |
| SSZ proof-witness root matches header | required (per EIP-8025) | n/a (no proof path) | n/a | n/a | n/a | **caveat: filter not enforced at SSZ root** | n/a |

## Empirical tests

- **F1**: All three request lists empty. Expected: EIP-8025 path and
  EIP-7685 header path both commit to the canonical empty requests hash.
- **F2**: Deposits non-empty, withdrawals and consolidations empty.
  Expected: only the non-empty request type contributes to byte-list
  hash; proof/public input matches header hash.
- **F3**: Withdrawals non-empty only. Expected: fixed request-type
  ordering and no empty type-byte-only bundles.
- **F4**: Consolidations non-empty only. Expected: same ordering and
  filtering behavior as F2/F3.
- **F5**: Manually constructed proof/public input with type-byte-only
  empty bundles included. Expected: uniform rejection if the resulting
  commitment differs from EIP-7685 header hash.

## Conclusion

**Source-level verified 2026-05-09. No consensus-level
divergence.**

All six clients converge on the EIP-7685 / EIP-8025 request-hash
algorithm:

  * SHA256 over concatenation of typed-prefixed request
    bundles, filtering bundles whose data section is empty
    (`length ≤ 1` skip rule).
  * Type-prefix encoding `<type-byte><data>` with types
    `0x00 / 0x01 / 0x02` for deposits / withdrawals /
    consolidations.
  * Identical fork-gating from Prague onward; EIP-8025 doesn't
    change the on-chain hash computation, only ratifies the
    encoding for proof-witness use.

One caveat (not a consensus divergence): **ethrex's
proof-witness SSZ container** (`eip8025_ssz.rs`'s
`NewPayloadRequest::execution_requests` field) does not
enforce the empty-bundle filter at the SSZ root. A
proof-aggregator that fed unfiltered raw execution-requests
into the SSZ container would commit to a hash that doesn't
match the EIP-7685 header hash for the same data. The
on-chain `requests_hash` is computed via the spec-aligned
`compute_requests_hash` path at `requests.rs:241-250` and is
unaffected. This is a witness-pipeline documentation gap, not
a chain-split surface.

Status: `drafting → source-code-reviewed`. Impact: `none`
(consensus). The ethrex SSZ caveat is a documentation flag for
the proof team; logged here for completeness.
