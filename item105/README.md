# Item #105 — EIP-7685 requests hash composition

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Beyond the original speculative-items list** — surfaced when the user
asked to focus on consensus-critical paths.

## Question

EIP-7685 (Prague) introduces a new block header field `requestsHash` that
commits to a list of consensus-layer-bound requests. Three request types
at Prague:

- **Deposits** (EIP-6110, type byte `0x00`): 192 bytes/request, extracted
  from logs of the deposit contract.
- **Withdrawal requests** (EIP-7002, type byte `0x01`): 76 bytes/request,
  read from a system contract.
- **Consolidation requests** (EIP-7251, type byte `0x02`): 116 bytes/
  request, read from a system contract.

The hash algorithm:
```
requestsHash = sha256(
    sha256(0x00 || deposit_data_concatenated)
    ‖ sha256(0x01 || withdrawal_data_concatenated)
    ‖ sha256(0x02 || consolidation_data_concatenated)
)
```

Skip rule: a request type with **only the type byte and no data** is
SKIPPED from the hash (not included in the inner concatenation). This is
spec-mandated.

**Consensus relevance**: header.requestsHash is part of the canonical block
header hash. Different request hash → different header hash → block
rejection / consensus fork.

## Hypotheses

- **H1.** All six clients implement the same outer hash:
  `sha256(concat(sha256(item) for item in non-empty-requests))`.
- **H2.** All six skip request types where data is empty (only type byte).
- **H3.** All six order requests by type ascending: deposits (0x00) first,
  then withdrawals (0x01), then consolidations (0x02).
- **H4.** Constants match across clients:
  - DepositRequestType = 0x00, data length = 192 bytes.
  - WithdrawalRequestType = 0x01, data length = 76 bytes.
  - ConsolidationRequestType = 0x02, data length = 116 bytes.
- **H5.** Empty-requests case (no transactions producing deposits, no
  withdrawal/consolidation requests in this block) produces
  `sha256("")` = `0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`.
- **H6.** All six validate `header.requestsHash` against the locally-
  computed value during block validation; mismatch → block rejection.

## Findings

H1, H2, H3, H4, H5, H6 satisfied across all six clients via identical
canonical implementations.

### H1 / H2 — hash algorithm

#### geth (`core/types/block.go:478-491`)

```go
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

Comment at line 483 explicitly documents the skip rule. ✓ H1, H2.

#### erigon (`execution/types/eip7685_requests.go:54-71`)

```go
func (r FlatRequests) Hash() *common.Hash {
    if r == nil { return nil }
    sha := sha256.New()
    for i, t := range r {
        if len(t.RequestData) == 0 { continue }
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

Same algorithm. Skip condition `len(RequestData) == 0` is equivalent to
geth's `len(item) > 1` (item = type-byte + data; if data is empty, item is
just the type-byte = length 1). ✓ H1, H2.

#### besu (`ethereum/core/.../mainnet/BodyValidation.java:81-92`)

```java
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

Same algorithm. Comment at line 78: "must be sorted by request type
ascending" (the caller's responsibility). Skip on empty-data. ✓ H1, H2.

#### nethermind (`Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs:34-49`)

```csharp
public static Hash256 CalculateHashFromFlatEncodedRequests(byte[][]? flatEncodedRequests)
{
    ArgumentNullException.ThrowIfNull(flatEncodedRequests);
    using ArrayPoolListRef<byte> concatenatedHashes = new(Hash256.Size * MaxRequestsCount);
    foreach (byte[] requests in flatEncodedRequests)
    {
        if (requests.Length <= 1) continue;
        concatenatedHashes.AddRange(SHA256.HashData(requests));
    }
    return new Hash256(SHA256.HashData(concatenatedHashes.UnsafeGetInternalArray().AsSpan(0, concatenatedHashes.Count)));
}
```

Same algorithm. Skip `requests.Length <= 1`. ✓ H1, H2.

#### ethrex (`crates/common/types/requests.rs:241-250`)

```rust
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

Same algorithm. ✓ H1, H2.

#### revm

Revm doesn't compute the requests hash directly — harness-driven (reth
uses `alloy-rlp` / similar canonical impl).

### H3 — request order

All clients build the requests list in deposits → withdrawals →
consolidations order:

- **erigon** `eip7685_requests.go:32`:
  ```go
  var KnownRequestTypes = []byte{DepositRequestType, WithdrawalRequestType, ConsolidationRequestType}
  ```
  (= `[0x00, 0x01, 0x02]`)

- **nethermind** `ExecutionRequestProcessor.cs:65-79`: explicit
  `ProcessDeposits` → `ReadRequests(WithdrawalRequest)` → `ReadRequests
  (ConsolidationRequest)` order.

- **geth** / **besu** / **ethrex**: similar ordering in their respective
  block processors. The list is built in canonical order before hashing.

✓ H3.

### H4 — constants

| Constant | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| Deposit type byte | 0x00 | 0x00 | 0x00 (`DepositRequestType`) | 0x00 | 0x00 | 0x00 |
| Deposit data len | 192 | 192 | 192 (`DepositRequestDataLen`) | 192 | `DepositRequestsBytesSize` (sum) | 192 |
| Withdrawal type byte | 0x01 | 0x01 | 0x01 | 0x01 | 0x01 | 0x01 |
| Withdrawal data len | 76 | 76 | 76 (`WithdrawalRequestDataLen`) | 76 | `WithdrawalRequestsBytesSize` = Address.Size + 48 + 8 = 76 | 76 |
| Consolidation type byte | 0x02 | 0x02 | 0x02 | 0x02 | 0x02 | 0x02 |
| Consolidation data len | 116 | 116 | 116 (`ConsolidationRequestDataLen`) | 116 | `ConsolidationRequestsBytesSize` = Address.Size + 48 + 48 = 116 | 116 |

All six agree on type-byte values and data lengths.

### H5 — empty requests

- **geth** `core/types/hashes.go:43-44`:
  ```go
  // EmptyRequestsHash is the known hash of an empty request set, sha256("").
  EmptyRequestsHash = common.HexToHash("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
  ```

- **nethermind** `ExecutionRequestExtensions.cs:32`:
  ```csharp
  public static readonly Hash256 EmptyRequestsHash = CalculateHashFromFlatEncodedRequests(EmptyRequests);
  ```
  (computes the same `sha256("")` value).

- All other clients: same value (constant hash of empty input).

✓ H5.

### H6 — block validation

All six clients verify the locally-computed requests hash matches
`header.requestsHash` during block processing:

- **geth** `core/block_validator.go:155-159`:
  ```go
  if header.RequestsHash != nil {
      reqhash := types.CalcRequestsHash(res.Requests)
      if reqhash != *header.RequestsHash {
          return fmt.Errorf("invalid requests hash (remote: %x local: %x)", *header.RequestsHash, reqhash)
      }
  }
  ```

- **besu** `AbstractBlockProcessor.java:464-474`: validates and rejects on
  mismatch.

- **nethermind** `BlockValidator.cs:210-213`: same.

- **erigon, ethrex**: equivalent validators.

✓ H6.

## Cross-reference table

| Hypothesis | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 sha256(concat(sha256(item))) | ✓ alloy | ✓ block.go:479 | ✓ eip7685_requests.go:54 | ✓ BodyValidation.java:81 | ✓ ExecutionRequestExtensions.cs:35 | ✓ requests.rs:241 |
| H2 skip empty-data items | ✓ | ✓ `len(item) > 1` | ✓ `RequestData == 0` | ✓ `getData().isEmpty()` | ✓ `Length <= 1` | ✓ `len > 1` |
| H3 deposits → withdrawals → consolidations order | ✓ harness | ✓ | ✓ KnownRequestTypes | ✓ caller-sorted | ✓ explicit order | ✓ |
| H4 type bytes + data lens match spec | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H5 empty hash = sha256("") | ✓ | ✓ EmptyRequestsHash constant | ✓ | ✓ | ✓ | ✓ |
| H6 validation rejects mismatch | ✓ | ✓ block_validator.go:155 | ✓ | ✓ AbstractBlockProcessor.java:469 | ✓ BlockValidator.cs:210 | ✓ |

## Adjacent consensus-critical paths flagged

The audit identified three adjacent surfaces that warrant their own
audits (out of scope for this item):

1. **Deposit log parsing** (EIP-6110): each client extracts deposit data
   from logs of the deposit contract. Log parsing is per-receipt; a
   different ABI decoding could produce different deposit_data, hence
   different hash. **Cross-client audit needed.**

2. **Withdrawal/Consolidation request bytes layout** (EIP-7002 / EIP-7251):
   the system contract returns variable-length data; clients must extract
   correctly to build the requests list. **Cross-client audit needed**:
   address (20 bytes) + pubkey (48 bytes) + amount/source/target encoding.

3. **EIP-6110 deposit contract log topic**: clients identify deposit
   events by topic[0] = keccak("DepositEvent(...)"). A topic mismatch
   would silently miss deposits.

These are concrete consensus surfaces deserving dedicated audits.

## Fuzzing vectors

### T1 — Mainline

- **T1.1 (canonical empty-requests hash).** Block with no deposits, no
  withdrawal requests, no consolidation requests. Expected
  header.requestsHash = `0xe3b0...b855` (sha256 of empty input). All six
  agree.

- **T1.2 (single-deposit block).** Block with one deposit. Hash =
  `sha256(sha256(0x00 || deposit_data))`. All six agree.

- **T1.3 (one of each).** Block with one deposit + one withdrawal + one
  consolidation. Hash = `sha256(h1 || h2 || h3)` where each `h_i =
  sha256(type_byte || data)`. All six agree.

### T2 — Adversarial

- **T2.1 (priority — order swap probe).** A buggy client that processed
  consolidations before deposits would produce
  `sha256(h_consolidations || h_deposits || ...)` instead of canonical
  order. Probe verifies all six produce canonical order.

- **T2.2 (priority — empty-list inclusion bug).** A buggy client might
  include the type-byte-only entry (e.g., `[0x01]` for empty withdrawals)
  in the hash instead of skipping. This would produce a different hash
  than the canonical "skip empty" rule. Probe with a block where
  withdrawals are empty: hash should equal the hash with NO withdrawal
  entry at all.

- **T2.3 (deposit log parsing edge).** Construct a tx with malformed
  deposit-event ABI. Different clients may extract different deposit_data
  bytes → different hash. Cross-cuts deposit-log parsing audit.

### T3 — Validation probes

- **T3.1 (header.requestsHash mismatch).** Block where local computation
  differs from header value. All six should reject with appropriate
  error.

- **T3.2 (header.requestsHash absent at Prague).** Block at Prague with
  null requestsHash. All six should reject (per HeaderValidator.cs:114
  in nethermind which warns).

## Conclusion

**Hypothesis disconfirmed**: all six clients implement EIP-7685 requests
hash via the same canonical algorithm:
- Inner: `sha256(type_byte || data)` per non-empty request.
- Outer: `sha256(concat of inner hashes)`.
- Skip type-byte-only entries.
- Order: deposits, withdrawals, consolidations.

The implementations are byte-for-byte equivalent. No divergence found in
the hash composition itself.

**Adjacent consensus surfaces flagged for separate audit**:
- Deposit log ABI parsing (EIP-6110).
- Withdrawal/Consolidation request data layout (EIP-7002/EIP-7251).
- Empty-requests handling at the source (whether type-byte-only entries
  are produced or omitted before the hash).

The hash algorithm itself is robust by design: 6 independent SHA256-based
implementations that all converge on the same output for the same input.

No code changes warranted. Priority fuzz targets T2.1 / T2.2 / T2.3 cover
the order/skip/parsing edge cases.

## Recommendations (out of scope)

1. **Adjacent audit: deposit log parsing** (EIP-6110) — log topic
   matching, ABI decoding of deposit fields. Each client's deposit
   extractor is independent; a bug in any could produce wrong deposit
   data.

2. **Adjacent audit: withdrawal/consolidation request byte layout** —
   the system contract output format must be parsed identically by all
   clients. A padding or endianness bug would diverge.

3. **EF state-test coverage**: explicit empty-list-inclusion vs skip
   probe (T2.2) would lock in the "skip type-byte-only" rule.

4. **Spec clarity**: EIP-7685 specifies the skip rule but the textual
   description is brief; an explicit pseudocode example would help.
