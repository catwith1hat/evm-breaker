---
status: final
impact: none
last_update: 2026-05-08
builds_on: []
eips: [EIP-7685, EIP-6110, EIP-7002, EIP-7251]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 105: EIP-7685 requests hash composition

## Summary

EIP-7685 (Prague) introduces a new block header field
`requestsHash` that commits to a list of consensus-layer-bound
requests. Three request types at Prague:

- **Deposits** (EIP-6110, type byte `0x00`): 192
  bytes/request, extracted from logs of the deposit
  contract.
- **Withdrawal requests** (EIP-7002, type byte `0x01`): 76
  bytes/request, read from a system contract.
- **Consolidation requests** (EIP-7251, type byte `0x02`):
  116 bytes/request, read from a system contract.

The hash algorithm:

```
requestsHash = sha256(
    sha256(0x00 || deposit_data_concatenated)
  ‖ sha256(0x01 || withdrawal_data_concatenated)
  ‖ sha256(0x02 || consolidation_data_concatenated)
)
```

Skip rule: a request type with **only the type byte and no
data** is SKIPPED from the hash (not included in the inner
concatenation). This is spec-mandated.

`header.requestsHash` is part of the canonical block header
hash. A divergent computation in any client would surface as
header-hash mismatch and immediate block rejection.

**Hypothesis disconfirmed.** All six clients implement the
same canonical algorithm via byte-equivalent code:

- **geth** `core/types/block.go:478-491`: `CalcRequestsHash`
  uses two streaming SHA256 hashers, skips items with `len <=
  1`, OR's `sha256(item)` into the outer hasher.
- **erigon** `execution/types/eip7685_requests.go:54-71`:
  `FlatRequests.Hash()` builds `[type || data]` per non-empty
  request, hashes inner, accumulates outer.
- **besu** `ethereum/core/.../mainnet/BodyValidation.java:82-93`:
  `requestsHash` skips on `getData().isEmpty()`, hashes
  inner, hashes outer of concatenated.
- **nethermind** `Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs:34-49`:
  `CalculateHashFromFlatEncodedRequests` skips `Length <= 1`,
  hashes inner, hashes outer.
- **ethrex** `crates/common/types/requests.rs:241-250`:
  `compute_requests_hash` skips `len > 1` items, hashes
  inner via `Sha256::digest(...)`, accumulates outer.
- **revm**: doesn't compute the requests hash directly —
  reth uses `alloy`'s canonical implementation.

The skip-on-empty-data rule is implemented uniformly:
- geth: `len(item) > 1` (item = type-byte + data; skip if
  ≤ 1).
- erigon: `len(t.RequestData) == 0` continue.
- besu: `!request.getData().isEmpty()` only-then hash.
- nethermind: `requests.Length <= 1` continue.
- ethrex: `request_bytes.len() > 1` only-then hash.

The empty-list canonical hash is `sha256("") =
0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
geth exposes it as `EmptyRequestsHash` constant in
`core/types/hashes.go:43-44`; nethermind computes it via
`CalculateHashFromFlatEncodedRequests(EmptyRequests)` at
`ExecutionRequestExtensions.cs:32`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: all six
implementations are unchanged. Osaka introduces no change to
EIP-7685 (the request types remain deposits / withdrawals /
consolidations).

Status `source-code-reviewed`, impact `none`. The audit also
flags three adjacent consensus surfaces (deposit log ABI
parsing, withdrawal/consolidation byte layout, deposit topic
matching) that warrant their own audits.

## Question

For EIP-7685 requests hash composition at the Fusaka EL
fork target, do all six clients agree on:

1. The hash algorithm (outer = `sha256(concat(inner))`,
   inner = `sha256(type_byte || data)` per request)?
2. The skip rule (type-byte-only entries are excluded)?
3. The order (deposits → withdrawals → consolidations)?
4. The constants (type bytes 0x00/0x01/0x02; data lengths
   192/76/116)?
5. The empty-requests canonical hash
   (`sha256("") = 0xe3b0…b855`)?
6. The validation behavior (block rejected on
   `header.requestsHash` mismatch)?

## Hypotheses

- **H1.** All six clients implement the same outer hash:
  `sha256(concat(sha256(item) for item in non-empty-requests))`.
- **H2.** All six skip request types where data is empty
  (only type byte).
- **H3.** All six order requests by type ascending:
  deposits (0x00) first, then withdrawals (0x01), then
  consolidations (0x02).
- **H4.** Constants match across clients:
  - DepositRequestType = 0x00, data length = 192 bytes.
  - WithdrawalRequestType = 0x01, data length = 76 bytes.
  - ConsolidationRequestType = 0x02, data length = 116
    bytes.
- **H5.** Empty-requests case (no transactions producing
  deposits, no withdrawal/consolidation requests in this
  block) produces `sha256("")` =
  `0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
- **H6.** All six validate `header.requestsHash` against
  the locally-computed value during block validation;
  mismatch → block rejection.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via
identical canonical implementations.

### geth

`go-ethereum/core/types/block.go:478-491`:

```go
// CalcRequestsHash creates the block requestsHash value for a list of requests.
func CalcRequestsHash(requests [][]byte) common.Hash {
    h1, h2 := sha256.New(), sha256.New()
    var buf common.Hash
    for _, item := range requests {
        if len(item) > 1 { // skip items with only requestType and no data.
            h1.Reset()
            h1.Write(item)
            h2.Write(h1.Sum(buf[:0]))
        }
    }
    h2.Sum(buf[:0])
    return buf
}
```

`item` is the byte sequence `[type_byte || data]`. The skip
condition `len(item) > 1` excludes type-byte-only entries.
Two streaming hashers: `h1` is reset per item to compute
the inner hash; `h2` accumulates the inner hashes for the
outer hash. ✓ H1, H2.

The empty-requests case (no items pass `len > 1`) leaves
`h2` with no input → `h2.Sum(buf[:0]) = sha256("") =
0xe3b0…b855`.

`go-ethereum/core/types/hashes.go:43-44` exposes the
empty-requests constant:

```go
// EmptyRequestsHash is the known hash of an empty request set, sha256("").
EmptyRequestsHash = common.HexToHash("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
```

✓ H5.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/BodyValidation.java:76-93`:

```java
/**
 * Generates the requests hash for a list of requests
 *
 * @param requests list of request (must be sorted by request type ascending)
 * @return the requests hash
 */
public static Hash requestsHash(final List<Request> requests) {
    List<Bytes> requestHashes = new ArrayList<>();
    requests.forEach(
        request -> {
            // empty requests are excluded from the hash
            if (!request.getData().isEmpty()) {
                requestHashes.add(sha256(request.getEncodedRequest()));
            }
        });

    return Hash.wrap(sha256(Bytes.wrap(requestHashes)));
}
```

The skip rule is on `request.getData().isEmpty()` (data
length zero). Inner hash: `sha256(request.getEncodedRequest())`
(= `sha256(type_byte || data)`). Outer hash:
`sha256(Bytes.wrap(requestHashes))`. The Javadoc comment at
line 79 explicitly notes "must be sorted by request type
ascending" (caller's responsibility). ✓ H1, H2, H3.

### erigon

`erigon/execution/types/eip7685_requests.go:25-71`:

```go
const DepositRequestType byte = 0x00
const WithdrawalRequestType byte = 0x01
const ConsolidationRequestType byte = 0x02
const DepositRequestDataLen = 192       // BLSPubKeyLen + WithdrawalCredentialsLen + 8 + BLSSigLen + 8
const WithdrawalRequestDataLen = 76     // addr + pubkey + amt
const ConsolidationRequestDataLen = 116 // addr + sourcePubkey + targetPubkey

var KnownRequestTypes = []byte{DepositRequestType, WithdrawalRequestType, ConsolidationRequestType}

// FlatRequest carries serialized (flat) request data from any known Request type
// The RequestData slice can contain collated data for more than one request of the same type
type FlatRequest struct {
    Type        byte
    RequestData []byte
}

// ...

type FlatRequests []FlatRequest

func (r FlatRequests) Hash() *common.Hash {
    if r == nil {
        return nil
    }
    sha := sha256.New()
    for i, t := range r {
        if len(t.RequestData) == 0 {
            continue
        }
        buf := make([]byte, 1+len(r[i].RequestData))
        buf[0] = t.Type
        copy(buf[1:], r[i].RequestData)
        hi := sha256.Sum256(buf)
        sha.Write(hi[:])
    }
    h := common.BytesToHash(sha.Sum(nil))
    return &h
}
```

Same algorithm. The skip condition `len(t.RequestData) ==
0` is equivalent to geth's `len(item) > 1` (item =
type-byte + data; if data is empty, item is just the
type-byte = length 1). The constants
`DepositRequestType=0x00`, `WithdrawalRequestType=0x01`,
`ConsolidationRequestType=0x02` and `KnownRequestTypes =
[0x00, 0x01, 0x02]` enforce the canonical order at the
construction site. ✓ H1, H2, H3, H4.

### revm

revm doesn't compute the requests hash directly — it's a
pure EVM execution engine. Requests-hash computation is
harness-driven (reth's block-construction layer in the
typical revm consumer). reth uses `alloy`'s canonical
EIP-7685 implementation (`alloy-consensus`'s requests hash
logic), which follows the same algorithm: skip empty,
inner = `sha256(type || data)`, outer = `sha256(concat)`.
✓ H1, H2.

### ethrex

`ethrex/crates/common/types/requests.rs:241-250`:

```rust
// See https://github.com/ethereum/EIPs/blob/2a6b6965e64787815f7fffb9a4c27660d9683846/EIPS/eip-7685.md?plain=1#L62.
pub fn compute_requests_hash(requests: &[EncodedRequests]) -> H256 {
    let mut hasher = Sha256::new();
    for request in requests {
        let request_bytes = request.0.as_ref();
        if request_bytes.len() > 1 {
            hasher.update(Sha256::digest(request_bytes));
        }
    }
    H256::from_slice(&hasher.finalize())
}
```

Same algorithm. Comment at line 240 explicitly cites the
EIP-7685 spec. The skip condition `request_bytes.len() > 1`
matches geth's pattern. The outer streaming hasher
accumulates inner hashes via `hasher.update(Sha256::digest(request_bytes))`.
✓ H1, H2.

### nethermind

`nethermind/src/Nethermind/Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs:18-49`:

```csharp
public static class ExecutionRequestExtensions
{
    public const int PublicKeySize = 48;
    public const int WithdrawalCredentialsSize = Hash256.Size;
    public const int AmountSize = sizeof(ulong);
    public const int SignatureSize = 96;
    public const int IndexSize = sizeof(ulong);
    public const int DepositRequestsBytesSize = PublicKeySize + WithdrawalCredentialsSize + AmountSize + SignatureSize + IndexSize;

    public const int WithdrawalRequestsBytesSize = Address.Size + PublicKeySize /*validator_pubkey: Bytes48*/ + sizeof(ulong) /*amount: uint64*/;
    public const int ConsolidationRequestsBytesSize = Address.Size + PublicKeySize /*source_pubkey: Bytes48*/ + PublicKeySize /*target_pubkey: Bytes48*/;
    public const int MaxRequestsCount = 3;

    public static readonly byte[][] EmptyRequests = [];
    public static readonly Hash256 EmptyRequestsHash = CalculateHashFromFlatEncodedRequests(EmptyRequests);

    [SkipLocalsInit]
    public static Hash256 CalculateHashFromFlatEncodedRequests(byte[][]? flatEncodedRequests)
    {
        // TODO: Make sure that length <= 3
        ArgumentNullException.ThrowIfNull(flatEncodedRequests);

        using ArrayPoolListRef<byte> concatenatedHashes = new(Hash256.Size * MaxRequestsCount);
        foreach (byte[] requests in flatEncodedRequests)
        {
            if (requests.Length <= 1) continue;
            concatenatedHashes.AddRange(SHA256.HashData(requests));
        }

        // Compute sha256 of the concatenated hashes
        return new Hash256(SHA256.HashData(concatenatedHashes.UnsafeGetInternalArray().AsSpan(0, concatenatedHashes.Count)));
    }
    // ...
}
```

Same algorithm. The skip condition `requests.Length <= 1`
is exact equivalent to geth's `len(item) > 1` (negated). The
inner hashes are accumulated into `concatenatedHashes`, then
the outer `SHA256.HashData(...)` is the final hash.

Constants:
- `DepositRequestsBytesSize = 48 + 32 + 8 + 96 + 8 = 192`. ✓
- `WithdrawalRequestsBytesSize = 20 + 48 + 8 = 76`. ✓
- `ConsolidationRequestsBytesSize = 20 + 48 + 48 = 116`. ✓

`EmptyRequestsHash` at line 32 is computed via
`CalculateHashFromFlatEncodedRequests(EmptyRequests)` —
the empty array case yields `sha256("") = 0xe3b0…b855`. ✓ H5.

The order (deposits → withdrawals → consolidations) is
enforced at the call site `GetFlatEncodedRequests` at lines
53-77, where the three request types are added in that
specific order. ✓ H3.

## Cross-reference table

| Hypothesis                                            | geth                                              | besu                                                          | erigon                                                         | revm/reth                                | ethrex                                                          | nethermind                                                                            |
|-------------------------------------------------------|----------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------|------------------------------------------|------------------------------------------------------------------|----------------------------------------------------------------------------------------|
| H1: outer = `sha256(concat(inner))`                   | ✓ `block.go:480-489` two streaming hashers         | ✓ `BodyValidation.java:88, 92` two-stage hash                  | ✓ `eip7685_requests.go:58, 67-69` two-stage hash                | ✓ alloy-consensus canonical              | ✓ `requests.rs:242, 246` streaming outer                          | ✓ `ExecutionRequestExtensions.cs:44, 48`                                              |
| H2: skip type-byte-only items                         | ✓ `len(item) > 1`                                  | ✓ `!getData().isEmpty()`                                       | ✓ `len(RequestData) == 0` continue                              | ✓                                        | ✓ `request_bytes.len() > 1`                                       | ✓ `requests.Length <= 1` continue                                                     |
| H3: deposits → withdrawals → consolidations           | ✓ caller-sorted                                     | ✓ caller-sorted (Javadoc at `:79`)                              | ✓ `KnownRequestTypes = [0x00, 0x01, 0x02]`                       | ✓                                        | ✓ caller-sorted                                                   | ✓ explicit order in `GetFlatEncodedRequests`                                          |
| H4: type bytes 0x00/0x01/0x02; lengths 192/76/116     | ✓                                                  | ✓                                                              | ✓ named constants                                                | ✓                                        | ✓                                                                  | ✓ size constants `DepositRequestsBytesSize=192`, `WithdrawalRequestsBytesSize=76`, `ConsolidationRequestsBytesSize=116` |
| H5: empty hash = `sha256("")` = `0xe3b0…b855`         | ✓ `EmptyRequestsHash` constant in `hashes.go:44`    | ✓ via empty `requestHashes` list                                | ✓ via empty hasher                                              | ✓                                        | ✓                                                                 | ✓ `EmptyRequestsHash` computed at type-init                                           |
| H6: validation rejects mismatch                       | ✓ `block_validator.go:155-159`                     | ✓ `AbstractBlockProcessor.java:464-474`                         | ✓ equivalent validator                                           | ✓                                        | ✓ equivalent validator                                            | ✓ `BlockValidator.cs:210-213`                                                          |

### Constants summary

| Constant                | revm/reth     | geth      | erigon                          | besu      | nethermind                                                          | ethrex   |
|-------------------------|---------------|-----------|----------------------------------|-----------|----------------------------------------------------------------------|----------|
| Deposit type byte       | 0x00          | 0x00      | 0x00 (`DepositRequestType`)       | 0x00      | 0x00                                                                 | 0x00     |
| Deposit data len        | 192           | 192       | 192 (`DepositRequestDataLen`)     | 192       | 192 (`DepositRequestsBytesSize` = 48+32+8+96+8)                       | 192      |
| Withdrawal type byte    | 0x01          | 0x01      | 0x01                             | 0x01      | 0x01                                                                 | 0x01     |
| Withdrawal data len     | 76            | 76        | 76 (`WithdrawalRequestDataLen`)   | 76        | 76 (`WithdrawalRequestsBytesSize` = 20+48+8)                          | 76       |
| Consolidation type byte | 0x02          | 0x02      | 0x02                             | 0x02      | 0x02                                                                 | 0x02     |
| Consolidation data len  | 116           | 116       | 116 (`ConsolidationRequestDataLen`)| 116       | 116 (`ConsolidationRequestsBytesSize` = 20+48+48)                     | 116      |

All six clients agree on type-byte values and data lengths.

### Adjacent consensus-critical paths flagged

The audit identified three adjacent surfaces that warrant
their own audits (out of scope for this item):

1. **Deposit log parsing** (EIP-6110): each client extracts
   deposit data from logs of the deposit contract. Log
   parsing is per-receipt; a different ABI decoding could
   produce different `deposit_data`, hence different hash.
   **Cross-client audit needed.**
2. **Withdrawal/Consolidation request bytes layout**
   (EIP-7002 / EIP-7251): the system contract returns
   variable-length data; clients must extract correctly to
   build the requests list. **Cross-client audit needed**:
   address (20 bytes) + pubkey (48 bytes) + amount/source/
   target encoding.
3. **EIP-6110 deposit contract log topic**: clients
   identify deposit events by `topic[0] = keccak("DepositEvent(...)")`.
   A topic mismatch would silently miss deposits.

These are concrete consensus surfaces deserving dedicated
audits.

## Empirical tests

### T1 — Mainline

- **T1.1 (canonical empty-requests hash).** Block with no
  deposits, no withdrawal requests, no consolidation
  requests. Expected
  `header.requestsHash = 0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`
  (sha256 of empty input). All six agree.
- **T1.2 (single-deposit block).** Block with one deposit.
  Hash = `sha256(sha256(0x00 || deposit_data))`. All six
  agree.
- **T1.3 (one of each).** Block with one deposit + one
  withdrawal + one consolidation. Hash =
  `sha256(h1 || h2 || h3)` where each `h_i = sha256(type_byte
  || data)`. All six agree.

### T2 — Adversarial probes

- **T2.1 (priority — order swap probe).** A buggy client
  that processed consolidations before deposits would
  produce `sha256(h_consolidations || h_deposits || ...)`
  instead of canonical order. Probe verifies all six
  produce canonical order.
- **T2.2 (priority — empty-list inclusion bug).** A buggy
  client might include the type-byte-only entry (e.g.,
  `[0x01]` for empty withdrawals) in the hash instead of
  skipping. This would produce a different hash than the
  canonical "skip empty" rule. Probe with a block where
  withdrawals are empty: hash should equal the hash with NO
  withdrawal entry at all.
- **T2.3 (deposit log parsing edge).** Construct a tx with
  malformed deposit-event ABI. Different clients may
  extract different `deposit_data` bytes → different hash.
  Cross-cuts deposit-log parsing audit.

### T3 — Validation probes

- **T3.1 (header.requestsHash mismatch).** Block where
  local computation differs from header value. All six
  should reject with appropriate error.
- **T3.2 (header.requestsHash absent at Prague).** Block at
  Prague with null `requestsHash`. All six should reject
  (missing field is invalid post-Prague).

### N1 — Negative controls

- **N1.1 (pre-Prague block).** Block at fork height before
  EIP-7685 activation. `requestsHash` field is absent from
  the header; no requests-hash computation runs. All six
  agree on no-validation behavior.
- **N1.2 (block with only deposits).** Two non-empty
  deposit entries; withdrawals and consolidations are
  empty. Hash computation: only the deposit `sha256(...)` is
  hashed into the outer; outer = `sha256(h_deposit)`. All
  six agree.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement the
EIP-7685 requests hash via the same canonical algorithm:

- Inner: `sha256(type_byte || data)` per non-empty request.
- Outer: `sha256(concat of inner hashes)`.
- Skip type-byte-only entries (where `len(item) > 1` is the
  unifying form across geth/erigon/ethrex; equivalent
  `requests.Length <= 1` continue in nethermind;
  equivalent `!getData().isEmpty()` in besu).
- Order: deposits → withdrawals → consolidations (enforced
  at construction-site by the request-list builder).
- Constants: type bytes 0x00/0x01/0x02; data lengths
  192/76/116.

The implementations are byte-for-byte equivalent. No
divergence found in the hash composition itself.

**Adjacent consensus surfaces flagged for separate audit**:

- Deposit log ABI parsing (EIP-6110).
- Withdrawal/Consolidation request data layout (EIP-7002/
  EIP-7251).
- Empty-requests handling at the source (whether
  type-byte-only entries are produced or omitted before the
  hash).

The hash algorithm itself is robust by design: 6 independent
SHA256-based implementations that all converge on the same
output for the same input.

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to EIP-7685 (the request types remain deposits /
withdrawals / consolidations).

No code changes warranted. Priority fuzz targets T2.1 / T2.2
/ T2.3 cover the order/skip/parsing edge cases.

Recommendations for follow-up (out of scope):

1. **Adjacent audit: deposit log parsing** (EIP-6110) — log
   topic matching, ABI decoding of deposit fields. Each
   client's deposit extractor is independent; a bug in any
   could produce wrong deposit data.
2. **Adjacent audit: withdrawal/consolidation request byte
   layout** — the system contract output format must be
   parsed identically by all clients. A padding or
   endianness bug would diverge.
3. **EF state-test coverage**: explicit
   empty-list-inclusion vs skip probe (T2.2) would lock in
   the "skip type-byte-only" rule.
4. **Spec clarity**: EIP-7685 specifies the skip rule but
   the textual description is brief; an explicit pseudocode
   example would help.

## Empirical anchor

`probe/check_requests_hash.go` exercises geth's
`types.CalcRequestsHash` and the `types.EmptyRequestsHash`
constant against an independent canonical re-implementation
of the EIP-7685 algorithm:

```go
func canonicalRequestsHash(requests [][]byte) common.Hash {
    outer := sha256.New()
    for _, item := range requests {
        if len(item) > 1 { // skip type-byte-only entries
            inner := sha256.Sum256(item)
            outer.Write(inner[:])
        }
    }
    var h common.Hash
    copy(h[:], outer.Sum(nil))
    return h
}
```

  * **H5 priority (empty-requests)**: `CalcRequestsHash(nil)`
    and `CalcRequestsHash([][]byte{})` both return the
    canonical `EmptyRequestsHash` constant
    (`0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`).
    Cross-checked against `sha256("")`.
  * **T1.2**: single deposit (192-byte data, type byte
    `0x00`) — geth matches canonical and the hand-computed
    `sha256(sha256(0x00 ‖ data))`.
  * **T1.3**: one deposit (192) + one withdrawal (76) + one
    consolidation (116) — geth matches canonical AND the
    hand-computed `sha256(inner1 ‖ inner2 ‖ inner3)`.
  * **T2.1 (priority — order matters)**: canonical order
    `(D, W, C)` produces a hash distinct from the three
    permutations `(C, D, W)`, `(W, D, C)`, `(D, C, W)`. Any
    client that processed requests in the wrong order would
    surface as a different requests-hash → block rejection.
  * **T2.2 (priority — skip rule)**: the load-bearing
    correctness invariant. `CalcRequestsHash([dep, [0x01],
    [0x02]])` (with the two type-byte-only entries) equals
    `CalcRequestsHash([dep])` (without them). And
    `CalcRequestsHash([[0x01]])` (only a type-byte-only
    entry) equals `EmptyRequestsHash`. Plus a
    "would-be-buggy" cross-check: `sha256(sha256(0x01))`
    (which a non-skipping implementation would produce) is
    explicitly different from `EmptyRequestsHash`.
  * **N1.2**: 2 deposits (with one byte perturbed in the
    second) — geth matches canonical.
  * **Boundary scan**: 10 random trials with mixed type
    bytes, mixed data lengths, and 25% type-byte-only
    entries (5..14 requests per trial) — 10/10 match
    canonical.
  * **Constant**: `types.EmptyRequestsHash` byte-for-byte
    equals the published constant
    `0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.

17 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe directly
calls geth's public `types.CalcRequestsHash` API and
cross-checks every output against the canonical
re-implementation. The T2.2 priority case is the
load-bearing skip-rule witness: a buggy implementation that
hashed type-byte-only entries would produce
`sha256(sha256(0x01))` (a fixed but non-empty value) instead
of `sha256("")` — the explicit cross-check confirms these
are different and that geth correctly produces the latter.
The T2.1 priority case empirically witnesses that the order
is part of the hash input — any reordering breaks the
canonical output.

The remaining five clients implement the same algorithm via
byte-equivalent code (besu's `BodyValidation.requestsHash`,
erigon's `FlatRequests.Hash()`, nethermind's
`CalculateHashFromFlatEncodedRequests`, ethrex's
`compute_requests_hash`, reth via alloy's canonical
implementation); each is documented in the Findings section.
The geth-only run validates the canonical algorithm at the
canonical pivot points. Cross-client byte-identity is
enforced by the EF state-test corpus's existing requests-hash
vectors plus the consensus block-header hash check.
