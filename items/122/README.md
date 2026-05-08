---
status: final
impact: synthetic-state
last_update: 2026-05-08
builds_on: [108, 121]
eips: [EIP-4788]
splits: [besu]
# main_md_summary: `parentBeaconBlockRoot` absent from header: besu lacks fork-gating check; silently skips EIP-4788, state diverges on subsequent blocks
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 122: Block header `parentBeaconBlockRoot` fork-gating at Prague

## Summary

EIP-4788 (Cancun+, Prague-active) requires the
`parentBeaconBlockRoot` block-header field; it seeds the
EIP-4788 system call that updates the beacon-roots
storage contract. The audit verifies the same fork-gating
axes as items #108 (`requestsHash`) and #121
(`withdrawalsRoot`):

1. **H1**: validation of value when present. EIP-4788
   makes the value opaque (set by CL); no value check at
   EL.
2. **H2**: Cancun+ blocks MUST have
   `parentBeaconBlockRoot`.
3. **H3**: pre-Cancun blocks MUST NOT have
   `parentBeaconBlockRoot`.

A permissive client accepts malformed blocks that strict
clients reject. For `parentBeaconBlockRoot`, the
permissive case has a deeper consequence than just
header-hash mismatch: the EIP-4788 system call is silently
skipped, so the beacon-roots storage contract is NOT
updated — producing **state divergence on subsequent
blocks** that read the storage.

**5-vs-1 dormant divergence on H2/H3 — besu uniquely
permissive on the protocol path**:

- **Strict at consensus-validator layer** (4): geth
  `consensus/beacon/consensus.go:254-272`, erigon via
  `VerifyPresenceOf/AbsenceOfCancunHeaderFields` at
  `eip4844.go:108-134`, ethrex
  `validate_cancun_header_fields` /
  `validate_pre_cancun_header_fields` at
  `block.rs:762-801`, revm/reth via reth-consensus.
- **Strict via RLP decoder only** (1): nethermind. The
  `HeaderValidator` lacks a
  `ValidateParentBeaconBlockRoot` method (only validates
  blob-gas, requests-hash, block-access-list-hash); the
  consensus-validator gap is covered in practice because
  the block-header RLP decoder enforces the exact
  per-fork field count, so a 19-field Cancun header
  (missing `parentBeaconBlockRoot`) fails at decode time
  before reaching the validator.
- **Permissive at all layers** (1): besu. The
  `CancunPreExecutionProcessor.process` at
  `CancunPreExecutionProcessor.java:36-45` uses
  `.ifPresent(...)` to silently skip EIP-4788 when
  `parentBeaconBlockRoot` is absent. The block-header
  RLP decoder treats post-EIP-1559 fields as optional, so
  a 19-field Cancun header decodes with
  `parentBeaconBlockRoot = Optional.empty()` instead of
  rejecting at decode time. The engine API
  (`EngineNewPayloadV3.validateParameters`) does check
  presence for V3+ requests but the protocol path
  (devp2p block import) does not.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result. Blockchain-
test fixture `fixture/test_parentBeaconBlockRoot_missing.json`
(2026-05-02 run) reproduces the divergence: only besu
accepts the malformed Cancun block; the other 5 reject
(4 at consensus validator, 1 at RLP decoder).

**Engine-API non-exploitability**: the `engine_newPayloadV3`
API takes `parentBeaconBlockRoot` as a separate third
parameter (distinct from `ExecutionPayloadV3`). Receiving
ELs construct the block header by combining the payload
fields with this third parameter, then verify
`payload.blockHash` matches the computed hash over the
complete header. A malicious proposer who omits
`parentBeaconBlockRoot` from the header would produce a
`blockHash` over a 19-field header; receiving ELs always
reconstruct the 20-field header (with the third-parameter
beacon root) before hashing, so the computed hash never
matches. **All clients reject on hash mismatch BEFORE the
fork-gating check fires.**

The block-hash check is therefore an **implicit
enforcement mechanism** for `parentBeaconBlockRoot`
presence on the engine-API path: any post-Cancun block
header that omits the field produces a different hash,
making it impossible to broadcast a block that passes the
hash check with the field absent.

The divergence exists and is confirmed (besu lacks the H2
check in its protocol-level header validator). It is
visible via blockchain-test imports (RLP path) and in the
code. It cannot propagate through the engine API on a
live network. Status `fuzzed`, impact `synthetic-state`
— would fork given crafted state with no upstream guard,
but unreachable through canonical CL/engine-API on
mainnet.

## Question

For block header `parentBeaconBlockRoot` fork-gating at
the Fusaka EL fork target, do all six clients agree on:

1. No value validation at the EL (the value is opaque,
   set by CL)?
2. Rejecting Cancun+ blocks lacking
   `parentBeaconBlockRoot`?
3. Rejecting pre-Cancun blocks with
   `parentBeaconBlockRoot` present?

## Hypotheses

- **H1.** All six accept any `parentBeaconBlockRoot`
  value when present (no value validation at EL).
- **H2.** All six reject Cancun+ blocks lacking
  `parentBeaconBlockRoot`.
- **H3.** All six reject pre-Cancun blocks with
  `parentBeaconBlockRoot`.
- **H4.** Per items #108 / #121, the strict/permissive
  set varies by field. Predict: this audit reveals a
  different split.

## Findings

H1 satisfied (no value validation at EL). **H2 partially
satisfied (5/6 strict in practice)**, **H3 partially
satisfied (5/6 strict in practice)**. H4 confirmed.

### geth

`vendor/go-ethereum/consensus/beacon/consensus.go:254-272`:

```go
// Verify the existence / non-existence of cancun-specific header fields
cancun := chain.Config().IsCancun(header.Number, header.Time)
if !cancun {
    switch {
    case header.ExcessBlobGas != nil:
        return fmt.Errorf("invalid excessBlobGas: have %d, expected nil", *header.ExcessBlobGas)
    case header.BlobGasUsed != nil:
        return fmt.Errorf("invalid blobGasUsed: have %d, expected nil", *header.BlobGasUsed)
    case header.ParentBeaconRoot != nil:
        return fmt.Errorf("invalid parentBeaconRoot, have %#x, expected nil", *header.ParentBeaconRoot)
    }
} else {
    if header.ParentBeaconRoot == nil {
        return errors.New("header is missing beaconRoot")
    }
    if err := eip4844.VerifyEIP4844Header(chain.Config(), parent, header); err != nil {
        return err
    }
}
```

- ✓ H2 (Cancun+ required): line 266-268 explicit check.
- ✓ H3 (pre-Cancun disallowed): line 262-263.

**geth strict bidirectional** at the beacon engine
header validator.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/blockhash/CancunPreExecutionProcessor.java:36-45`:

```java
@Override
public Void process(
    final BlockProcessingContext context,
    final Optional<AccessLocationTracker> accessLocationTracker) {
  ProcessableBlockHeader currentBlockHeader = context.getBlockHeader();
  currentBlockHeader
      .getParentBeaconBlockRoot()
      .ifPresent(beaconRoot -> process(context, beaconRoot, accessLocationTracker));
  return null;
}
```

**Permissive.** Uses `.ifPresent(...)` — silently skips
if `parentBeaconBlockRoot` is absent. No error raised.

The engine API path
(`EngineNewPayloadV3.validateParameters` at
`EngineNewPayloadV3.java`) DOES validate
`parentBeaconBlockRoot` presence for V3+ requests:

```java
} else if (maybeBeaconBlockRootParam.isEmpty()) {
    return ValidationResult.invalid(
        RpcErrorType.INVALID_PARENT_BEACON_BLOCK_ROOT_PARAMS,
        "Missing parent beacon block root field");
}
```

But this is engine-API-specific. For mainnet block import
via the protocol path (header validator → block
processor), besu does NOT enforce H2 / H3 at the
block-validation level.

**besu permissive on H2/H3** at both the RLP decode and
protocol path. besu's block-header RLP decoder uses
optional-field semantics for post-EIP-1559 fields: a
19-field Cancun header is decoded with
`parentBeaconBlockRoot = Optional.empty()`, then the
consensus validator silently skips EIP-4788 via
`.ifPresent(...)`. Same pattern as #108 (requestsHash).
Different from #121 (withdrawalsRoot strict).

### erigon

`erigon/execution/protocol/misc/eip4844.go:108-134`:

```go
// VerifyPresenceOfCancunHeaderFields checks that the fields introduced in Cancun (EIP-4844, EIP-4788) are present.
func VerifyPresenceOfCancunHeaderFields(header *types.Header) error {
    if header.BlobGasUsed == nil {
        return errors.New("header is missing blobGasUsed")
    }
    if header.ExcessBlobGas == nil {
        return errors.New("header is missing excessBlobGas")
    }
    if header.ParentBeaconBlockRoot == nil {
        return errors.New("header is missing parentBeaconBlockRoot")
    }
    return nil
}

// VerifyAbsenceOfCancunHeaderFields checks that the header doesn't have any fields added in Cancun (EIP-4844, EIP-4788).
func VerifyAbsenceOfCancunHeaderFields(header *types.Header) error {
    if header.BlobGasUsed != nil {
        return fmt.Errorf("invalid blobGasUsed before fork: have %v, expected 'nil'", header.BlobGasUsed)
    }
    if header.ExcessBlobGas != nil {
        return fmt.Errorf("invalid excessBlobGas before fork: have %v, expected 'nil'", header.ExcessBlobGas)
    }
    if header.ParentBeaconBlockRoot != nil {
        return fmt.Errorf("invalid parentBeaconBlockRoot before fork: have %v, expected 'nil'", header.ParentBeaconBlockRoot)
    }
    return nil
}
```

Invoked from `merge.go:339-344`:

```go
if !chain.Config().IsCancun(header.Time) {
    return misc.VerifyAbsenceOfCancunHeaderFields(header)
}
if err := misc.VerifyPresenceOfCancunHeaderFields(header); err != nil {
    return err
}
```

- ✓ H2 + H3.

**erigon strict bidirectional.**

### revm

reth (the harness over revm) handles header validation
via `reth-consensus`. Cancun required-field checks
include `parentBeaconBlockRoot`. ✓ H1, H2, H3 via reth.

### ethrex

`ethrex/crates/common/types/block.rs:762-801`:

```rust
pub fn validate_cancun_header_fields(
    header: &BlockHeader,
    parent_header: &BlockHeader,
    chain_config: &ChainConfig,
) -> Result<(), InvalidBlockHeaderError> {
    if header.excess_blob_gas.is_none() {
        return Err(InvalidBlockHeaderError::ExcessBlobGasNotPresent);
    }
    if header.blob_gas_used.is_none() {
        return Err(InvalidBlockHeaderError::BlobGasUsedNotPresent);
    }
    validate_excess_blob_gas(header, parent_header, chain_config)?;
    if header.parent_beacon_block_root.is_none() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootNotPresent);
    }
    if header.requests_hash.is_some() {
        return Err(InvalidBlockHeaderError::RequestsHashPresent);
    }
    Ok(())
}

/// Validates that only the required field are present for a pre Cancun block
/// Also validates excess_blob_gas value against parent's header
pub fn validate_pre_cancun_header_fields(
    header: &BlockHeader,
) -> Result<(), InvalidBlockHeaderError> {
    if header.excess_blob_gas.is_some() {
        return Err(InvalidBlockHeaderError::ExcessBlobGasPresent);
    }
    if header.blob_gas_used.is_some() {
        return Err(InvalidBlockHeaderError::BlobGasUsedPresent);
    }
    if header.parent_beacon_block_root.is_some() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootPresent);
    }
    if header.requests_hash.is_some() {
        return Err(InvalidBlockHeaderError::RequestsHashPresent);
    }
    Ok(())
}
```

`validate_prague_header_fields` at `:738-758` calls the
same `parent_beacon_block_root.is_none()` check (item
#121 covered the missing `withdrawals_root` check in this
function; the `parent_beacon_block_root` check is
present).

- ✓ H2: explicit
  `parent_beacon_block_root.is_none() → error`.
- ✓ H3: explicit
  `parent_beacon_block_root.is_some() → error` in
  `validate_pre_cancun_header_fields`.

**ethrex strict bidirectional** for
`parentBeaconBlockRoot`. (Different from #121 where
ethrex was permissive on `withdrawals_root` because that
field is Shanghai-specific and not covered by these
fork-gated header validators.)

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs`:

`HeaderValidator` has explicit fork-gated checks for:

- `ValidateBlobGasFields` — strict on `BlobGasUsed` and
  `ExcessBlobGas` for EIP-4844.
- `ValidateBlockAccessListHash` — strict for EIP-7928.
- `ValidateRequestsHash` (per item #108) — strict for
  EIP-7685.
- **NO `ValidateParentBeaconBlockRoot`** — no
  presence/absence check at the consensus validator
  layer.

`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:22-33`:

```csharp
public (Address? toAddress, AccessList? accessList) BeaconRootsAccessList(Block block, IReleaseSpec spec, bool includeStorageCells = false)
{
    const int HistoryBufferLength = 8191;

    BlockHeader? header = block.Header;
    bool canInsertBeaconRoot = spec.IsBeaconBlockRootAvailable
                              && !header.IsGenesis
                              && header.ParentBeaconBlockRoot is not null;

    Address? eip4788ContractAddress = canInsertBeaconRoot ?
        spec.Eip4788ContractAddress ?? Eip4788Constants.BeaconRootsAddress :
        null;

    if (eip4788ContractAddress is null || !stateProvider.AccountExists(eip4788ContractAddress))
    {
        return (null, null);
    }
    // ...
}
```

If `ParentBeaconBlockRoot is null` at Cancun+,
`canInsertBeaconRoot = false` → silently skip the system
call. No error raised. **Permissive at the
consensus-validator layer on H2.**

**However**: nethermind's RLP block-header decoder is
**strict** about field counts. A 19-field Cancun header
(missing `parentBeaconBlockRoot`) fails to decode before
the consensus validator is reached. Confirmed by running
`Nethermind.Test.Runner --blockTest` against the item122
fixture: nethermind rejects the block (PASS), but at the
deserialization layer rather than the validator layer.

The engine-API path (`PayloadAttributes.cs`) DOES
validate:

```csharp
>= PayloadAttributesVersions.V3 when ParentBeaconBlockRoot is null =>
    $"{nameof(ParentBeaconBlockRoot)} must be provided",
```

Same engine-API-only pattern as besu.

**nethermind strict in practice (via RLP decoder),
permissive at consensus validator layer.**

## Cross-reference table

| Hypothesis                                                      | revm/reth                              | geth                                                                         | erigon                                                                                  | ethrex                                                                                                              | nethermind                                                                                              | besu                                                                                          |
|-----------------------------------------------------------------|-----------------------------------------|------------------------------------------------------------------------------|------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------|
| H1: no EL value validation                                       | ✓                                       | ✓                                                                            | ✓                                                                                        | ✓                                                                                                                    | ✓                                                                                                       | ✓                                                                                              |
| H2: Cancun+ required                                             | ✓ reth-consensus                        | ✓ `consensus.go:266-268` "header is missing beaconRoot"                       | ✓ `eip4844.go:116-118` "missing parentBeaconBlockRoot"                                   | ✓ `block.rs:774-776` `ParentBeaconBlockRootNotPresent`                                                              | ✓ via strict RLP decoder (consensus validator gap; decoder rejects 19-field Cancun header)               | **✗ NOT enforced** (`.ifPresent(...)` skip + optional-field RLP decoder)                       |
| H3: pre-Cancun disallowed                                        | ✓                                       | ✓ `consensus.go:262-263` "invalid parentBeaconRoot"                            | ✓ `eip4844.go:130-132` "invalid parentBeaconBlockRoot before fork"                       | ✓ `block.rs:794-796` `ParentBeaconBlockRootPresent`                                                                 | ✓ via strict RLP decoder                                                                                | **✗ NOT enforced** (decoder + validator both silent)                                            |
| Layer of strict enforcement (where applicable)                   | consensus validator                     | consensus validator                                                          | consensus validator                                                                       | consensus validator                                                                                                  | RLP decoder (only)                                                                                       | none                                                                                           |

### Strictness tiers

| Tier                                                | Clients                                    |
|-----------------------------------------------------|---------------------------------------------|
| Strict at consensus-validator layer                 | geth, erigon, ethrex, revm/reth             |
| Strict via RLP decoder only (validator gap)         | nethermind                                  |
| Permissive at all layers                             | besu                                        |

### Cross-class consistency profile (#108, #121, #122)

| Field                           | Strict                                               | Permissive                                          |
|---------------------------------|------------------------------------------------------|------------------------------------------------------|
| `requestsHash` (#108)           | erigon, nethermind, revm/reth                        | geth (H3), besu, ethrex (H3)                         |
| `withdrawalsRoot` (#121)        | geth, erigon, besu, nethermind, revm/reth           | ethrex (H2)                                          |
| `parentBeaconBlockRoot` (#122)  | geth, erigon, ethrex, revm/reth, nethermind¹         | besu (only)                                          |

¹ nethermind strict in practice via RLP decoder, with a
gap at the consensus validator layer.

| Client      | requestsHash         | withdrawalsRoot        | parentBeaconBlockRoot          |
|-------------|----------------------|-------------------------|--------------------------------|
| revm/reth   | ✓ strict             | ✓ strict                | ✓ strict                        |
| geth        | partial (H3 only)    | ✓ strict                | ✓ strict                        |
| erigon      | ✓ strict             | ✓ strict                | ✓ strict                        |
| besu        | ✗ permissive         | ✓ strict                | ✗ permissive                   |
| nethermind  | ✓ strict             | ✓ strict                | ✓ strict (via RLP decoder)      |
| ethrex      | partial (H3 perm.)   | ✗ permissive (H2)       | ✓ strict                        |

**Findings**:

- **erigon and revm/reth are universally strict** across
  all three audited fields.
- **geth, besu, ethrex each have at least one permissive
  field** — but the permissive set differs per client.
- **nethermind is effectively strict across all three
  fields** (RLP decoder covers the parentBeaconBlockRoot
  gap that the consensus validator misses).
- No two of the consensus-validator-permissive clients
  share the same permissive set. This is a
  per-implementation-choice pattern — each client author
  has different blind spots; there's no shared
  abstraction forcing consistency.

## Empirical tests

### Live reproduction (2026-05-02, `fixture/`)

Fixture `fixture/test_parentBeaconBlockRoot_missing.json`
— a Cancun block whose RLP header has 19 fields (all
through `excessBlobGas`, `parentBeaconBlockRoot`
intentionally omitted). All Cancun+ fields use
optional-field RLP semantics in clients that implement it
(geth-style `rlp:"optional"`), so the field decodes as
null; clients without optional semantics reject at the
field-count check.

| Client      | Runner                            | Result    | Mechanism                                                                                                  |
|-------------|------------------------------------|-----------|-------------------------------------------------------------------------------------------------------------|
| geth        | `build/bin/evm blocktest`         | **PASS**  | rejected — `"header is missing beaconRoot"` (`consensus/beacon/consensus.go:266-268`)                       |
| erigon      | `build/bin/evm blocktest`         | **PASS**  | rejected — `"missing parentBeaconBlockRoot"` (`protocol/misc/eip4844.go:116-118`)                            |
| revme/reth  | `revme blockchaintest`            | **PASS**  | rejected (consensus harness)                                                                                |
| ethrex      | `ef_tests/blockchain cargo test`  | **PASS**  | rejected — `ParentBeaconBlockRootNotPresent` (`common/types/block.rs:774-776`)                              |
| nethermind  | `Nethermind.Test.Runner --blockTest` | **PASS** | rejected at RLP decode (strict field-count decoder, not consensus validator)                                 |
| **besu**    | `evmtool block-test`              | **FAIL**  | **accepted** — "Block 1 Failed to be rejected"; optional-field decoder sets field to null, `.ifPresent(...)` skips EIP-4788 silently |

### F-vectors

#### F1 — Cancun+ block missing `parentBeaconBlockRoot` (RLP-import path)

- **Pre-state**: any canonical Cancun-or-Prague chain at
  the relevant fork timestamp.
- **Trigger**: synthetic block with 19-field RLP header
  (all fields up through `excessBlobGas`,
  `parentBeaconBlockRoot` intentionally omitted).
- **Per-client expected outcome**:
  - geth: reject —
    `consensus/beacon/consensus.go:266-268` "header is
    missing beaconRoot".
  - erigon: reject —
    `eip4844.go:116-118` "missing
    parentBeaconBlockRoot".
  - besu: **accept** — optional-field RLP decoder sets
    field to `Optional.empty()`;
    `CancunPreExecutionProcessor` skips EIP-4788 via
    `.ifPresent(...)`. EIP-4788 system call NOT
    executed — beacon-roots storage NOT updated.
  - nethermind: reject (RLP decoder — wrong field count).
  - ethrex: reject —
    `block.rs:774-776` `ParentBeaconBlockRootNotPresent`.
  - revm/reth: reject (consensus harness).
- **Divergence claim**: 5-vs-1 split. Header hash for the
  synthetic 19-field-header block computed by besu
  matches the proposer's; the other 5 reject. Plus
  state-propagation impact: on besu, the EIP-4788
  beacon-roots storage is NOT updated for this block, so
  any subsequent block reading the storage observes
  unexpected state. Reachability D (state-test or
  attacker-controlled synthetic block).

#### F2 — pre-Cancun block carrying `parentBeaconBlockRoot`

- **Pre-state**: a Shanghai-or-earlier chain at the
  relevant timestamp.
- **Trigger**: synthetic block with header that includes
  `parentBeaconBlockRoot` despite pre-Cancun fork.
- **Per-client expected outcome**:
  - geth: reject —
    `consensus.go:262-263` "invalid parentBeaconRoot".
  - erigon: reject —
    `eip4844.go:130-132` "invalid parentBeaconBlockRoot
    before fork".
  - besu: **accept**.
  - nethermind: reject (RLP decoder — wrong field count
    for pre-Cancun fork).
  - ethrex: reject —
    `validate_pre_cancun_header_fields` at
    `block.rs:794-796`
    `ParentBeaconBlockRootPresent`.
  - revm/reth: reject.
- **Divergence claim**: 5-vs-1 split. Reachability D;
  pre-Cancun scenarios are not relevant to current
  mainnet but matter for chain-replay / state-test
  fixtures.

#### F3 — State propagation across a permissive-accepted block

- **Pre-state**: Cancun+ chain, beacon-roots storage
  contract pre-deployed.
- **Trigger sequence**:
  1. Block N: F1's malformed block with
     `parentBeaconBlockRoot = nil`. besu accepts; others
     reject.
  2. Block N+1 (canonical): a contract reads beacon-root
     storage for the slot of block N.
- **Per-client expected outcome**:
  - On besu: storage at the relevant slot is **stale**
    (was not updated for block N because EIP-4788 was
    skipped). Contract reads the prior block's value.
  - On strict clients: block N was rejected, so block N+1
    cannot be on the same chain.
- **Divergence claim**: state-divergence on subsequent
  blocks. **Deeper than header-hash mismatch** —
  propagates into smart-contract state observable by
  any contract reading the beacon-roots contract. This is
  the unique consequence of the parentBeaconBlockRoot gap
  vs. the requestsHash / withdrawalsRoot gaps.

## Conclusion

**Dormant divergence on H2/H3 fork-gating strictness for
`parentBeaconBlockRoot`** at Cancun+:

- **Strict at consensus-validator layer**: geth, erigon,
  ethrex, revm/reth.
- **Strict via RLP decoder (consensus validator gap)**:
  nethermind.
- **Permissive at all layers**: besu (uniquely).

In production (canonical CL → EL flow), no divergence
because the CL always produces correctly-fork-gated
blocks. In synthetic / adversarial scenarios, the strict
clients and nethermind reject malformed blocks; besu
accepts them silently — the EIP-4788 system call is
skipped, producing **state divergence on subsequent
blocks** (deeper than header-hash mismatch).

Live-verified (2026-05-02) via blockchain test fixture
run against all six clients. Besu was the only client
that accepted the malformed block; all others rejected
(geth/erigon/ethrex/revme at the consensus validator,
nethermind at the RLP decoder).

**Engine-API non-exploitability**: the
`engine_newPayloadV3` API takes
`parentBeaconBlockRoot` as a separate third parameter,
distinct from `ExecutionPayloadV3`. Receiving ELs
construct the block header by combining the payload
fields with this third parameter, then verify
`payload.blockHash` matches the computed hash over the
complete header. A malicious proposer who omits
`parentBeaconBlockRoot` from the header would produce a
`blockHash` over a 19-field header; receiving ELs always
reconstruct the 20-field header (with the third-parameter
beacon root) before hashing, so the computed hash never
matches. **All clients reject on hash mismatch BEFORE the
fork-gating check fires.**

The block-hash check is therefore an **implicit
enforcement mechanism** for `parentBeaconBlockRoot`
presence on the engine-API path: any post-Cancun block
header that omits the field produces a different hash,
making it impossible to broadcast a block that passes the
hash check with the field absent.

The divergence exists and is confirmed (besu lacks the H2
check in its protocol-level header validator). It is
visible via blockchain-test imports (RLP path) and in the
code. It cannot propagate through the engine API on a
live network. The practical implication is
defence-in-depth: besu is one layer thinner than the
other clients, but the engine-API hash check
compensates.

**Cross-class observation**: items #108, #121, #122 each
produce a different strictness split. No client is
universally strict across all three at the
consensus-validator layer except erigon and revm/reth.
Nethermind is universally strict in practice (RLP decoder
covers the consensus-validator gap for
`parentBeaconBlockRoot`). Each permissive client author
has different blind spots — there's no shared abstraction
forcing consistency.

The recheck against current checkouts confirms the prior
result: implementations are unchanged. besu's
`CancunPreExecutionProcessor.process` `.ifPresent(...)`
skip remains; nethermind's `HeaderValidator` still lacks
a `ValidateParentBeaconBlockRoot` method (the gap is only
covered by the RLP decoder).

Reachability: **D (state test) or B (custom Cancun-era
chain)**. Per the impact ladder: `synthetic-state` —
would fork given crafted state with no upstream guard,
but unreachable through canonical CL/engine-API on
mainnet.

Recommendations for follow-up (out of scope):

1. **Besu defensive update**: add explicit
   `ParentBeaconBlockRootRule` (Cancun+ required) and
   `NoParentBeaconBlockRootRule` (pre-Cancun disallowed)
   to `headervalidationrules/`, wire into
   `MainnetBlockHeaderValidator.noBlobBlockHeaderValidator`
   (Shanghai pre-Cancun) and `blobAwareBlockHeaderValidator`
   (Cancun+). Defence-in-depth — closes the
   protocol-path gap and is symmetric to the existing
   `WithdrawalsValidator` strategies.
2. **Nethermind defensive update**: add
   `ValidateParentBeaconBlockRoot` to `HeaderValidator.cs`
   (parallel to `ValidateRequestsHash` and
   `ValidateBlobGasFields`). Currently the
   consensus-validator gap is covered by the strict RLP
   decoder, so no state-level divergence is reachable on
   the standard wire path; adding the validator-layer
   check would add defence-in-depth (covering paths that
   bypass RLP decoding, e.g., internal block construction
   or future engine-API edits).
3. **EF state-test coverage**: add explicit fork-gating
   vectors for `parentBeaconBlockRoot` at Cancun+ and
   pre-Cancun to the standard suite.
4. **Systematic header-field-fork-gating audit suite**:
   the recurring pattern across #108, #121, #122
   strongly suggests a generative test that for each
   new-at-fork-X header field tests:
   - At fork X: required (block missing → reject).
   - Pre-fork X: disallowed (block having → reject).
5. **Cross-client consistency check**: compare each
   client's set of fork-gated header-field validations.
   Identify gaps. Submit defensive PRs to permissive
   clients.

### Adjacent untouched Prague-active consensus paths

1. **`excessBlobGas` and `blobGasUsed` (Cancun fields)
   fork-gating** — verified strict in all six per the
   code fragments observed (`ValidateBlobGasFields` in
   nethermind, `VerifyPresenceOfCancunHeaderFields` in
   erigon, geth's explicit check). Probably no
   divergence here, but worth a brief verification audit.
2. **`baseFeePerGas` (London field)** — required at all
   post-London forks. Probably uniform strict (it's been
   around long enough).
3. **`difficulty` and `nonce` requirements at PoS** —
   must be `0` post-merge.
4. **Block size limits at Prague** — total RLP block byte
   cap.
5. **Type-1/2/3 tx sigHash** (cross-fork pattern).
6. **secp256k1 curve-arithmetic edge cases**.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_beacon_root_gating.go`. The probe drives
geth's verbatim header-validator gate from
`consensus/beacon/consensus.go:254-272` and cross-cuts
item #120 by invoking `core.ProcessBeaconBlockRoot` with
arbitrary 32-byte values:

```
$ cd vendor/go-ethereum && go run \
    ../../items/122/probe/check_beacon_root_gating.go

[Case A / H1] Cancun + present (any 32-byte value)
  PASS  ACCEPT 0xdeadbeef…  (no value validation at EL)
  PASS  ACCEPT 0xff…ff       (arbitrary value)
  PASS  ACCEPT all-zero hash (no minimum-value restriction)

[Case B / H2] Cancun + absent → "header is missing beaconRoot"
[Case C / H3] pre-Cancun + present → "invalid parentBeaconRoot"
[Case D / N1.2] pre-Cancun + absent → ACCEPT

[H1 explicit] core.ProcessBeaconBlockRoot accepts 4 arbitrary
              32-byte values (0xdeadbeef…, 0xfeedface…, 0x00…00,
              0xff…ff) without panic — confirms no EL value
              validation, the value is opaque to EL

[source absence]
  besu's CancunPreExecutionProcessor.java:36-45 uses
  .getParentBeaconBlockRoot().ifPresent(...) — silent skip
  on absent (no else-arm)
  nethermind's HeaderValidator lacks ValidateParentBeaconBlockRoot
  — strict RLP decoder covers the gap

Done. Checks: 10  Failures: 0
```

Notable structural witnesses:

  * **Verbatim gate** of geth's header-validator block from
    `consensus/beacon/consensus.go:254-272` (the
    Cancun-specific portion). Geth strict bidirectional —
    rejects "header is missing beaconRoot" at H2 and
    "invalid parentBeaconRoot" at H3.
  * **H1 anchor**: 3 different 32-byte values (deadbeef,
    feedface-zero, zero-hash) all pass the gate. The EL
    never validates the value's content — opaque, set by
    CL. This locks in H1.
  * **Cross-cut with #120 (system call)**: 4 different
    32-byte values (deadbeef, feedface, all-zero, all-0xff)
    are passed to `core.ProcessBeaconBlockRoot` against a
    real `state.StateDB` with a STOP stub at
    `params.BeaconRootsAddress` — all succeed without
    panic. Confirms the system call accepts any 32-byte
    value (the EL doesn't validate beacon root content).
  * **Source-absence cross-references**:
    - **Besu's permissive gap**: `.ifPresent(...)` skip in
      `CancunPreExecutionProcessor.process` at
      `CancunPreExecutionProcessor.java:36-45` — no
      else-arm, silent EIP-4788 skip when
      `parentBeaconBlockRoot` is absent. Different from
      #121 (besu strict) and same as #108 (besu permissive).
      Per-field implementation choice.
    - **Nethermind's RLP-decoder coverage**: the consensus
      validator lacks `ValidateParentBeaconBlockRoot`, but
      the strict RLP decoder rejects 19-field Cancun
      headers at decode time before the validator is
      reached.
    - **Engine API non-exploitability**:
      `engine_newPayloadV3` takes `parentBeaconBlockRoot`
      as a third parameter; receiving ELs reconstruct the
      20-field header before hashing, so any proposer
      omitting the field produces a `blockHash` mismatch
      that fires before the fork-gating check.

The probe drives live geth symbols:
`core.ProcessBeaconBlockRoot`, `core.CanTransfer`,
`core.Transfer`, `vm.NewEVM`, `vm.BlockContext`,
`vm.Config`, `state.New`, `state.StateDB.SetCode`,
`params.BeaconRootsAddress`, `params.MainnetChainConfig`,
`tracing.CodeChangeUnspecified`. Drift in any of them at
vendor bumps breaks the probe.

Status promoted to `final`. The 5-vs-1 split persists at
the source-absence level (besu permissive at all layers;
nethermind strict via RLP decoder only); geth's strict
bidirectional behavior is empirically witnessed
end-to-end across all 4 corner cases plus cross-cut H1
verification with the system-call path. Reachability
remains `synthetic-state` — engine-API non-exploitability
holds because `parentBeaconBlockRoot` is a third
parameter to V3+ payloads that receiving ELs reconstruct
into the header before hash verification.

Cross-class observation: items #108, #121, #122 each
produce a different strictness split:
  * `requestsHash`: geth (H3-only), besu, ethrex (H3) permissive
  * `withdrawalsRoot`: ethrex (H2) permissive
  * `parentBeaconBlockRoot`: besu permissive at all layers
  * Universally strict at consensus-validator: erigon, revm/reth.
  * Universally strict in practice: + nethermind (RLP decoder
    covers parentBeaconBlockRoot gap).
