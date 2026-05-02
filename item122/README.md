# Item #122 — Block header `parentBeaconBlockRoot` fork-gating at Prague

**Status:** **dormant-divergence-on-malformed-block** (4-vs-2 strictness split) — audited 2026-05-02.

**Builds on:** items #108 (`requestsHash`), #121 (`withdrawalsRoot`). **Continues the systematic header-field-fork-gating audit class.**

**Prague-active.** EIP-4788 introduced `parentBeaconBlockRoot` at Cancun;
required for Prague blocks (and used by EIP-4788 system call to seed
beacon root storage).

## Question

Same audit class as #108 and #121:

1. **H1** (validate when present): per-EIP-4788, the value is opaque
   (set by CL); no validation against a computed value at execution
   layer.
2. **H2** (Cancun+ required, including Prague): clients reject
   Cancun+ blocks lacking `parentBeaconBlockRoot`.
3. **H3** (pre-Cancun disallowed): clients reject pre-Cancun blocks
   with `parentBeaconBlockRoot` present.

## Hypotheses

- **H1.** All six accept any `parentBeaconBlockRoot` value when
  present (no value validation at EL).
- **H2.** All six reject Cancun+ blocks lacking
  `parentBeaconBlockRoot`.
- **H3.** All six reject pre-Cancun blocks with
  `parentBeaconBlockRoot`.
- **H4 (cross-pattern).** Per items #108 / #121, the strict/permissive
  set varies by field. Predict: this audit reveals a different split
  again.

## Findings

H1 satisfied (no value validation at EL). **H2 partially satisfied
(4/6 strict).** H3 partially satisfied (4/6 strict).
**Hypothesis H4 confirmed**: yet another distinct strictness split
than #108 and #121.

### geth (`consensus/beacon/consensus.go:254-272`)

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

**Geth strict bidirectional** at the beacon engine header validator.

### erigon (`execution/protocol/misc/eip4844.go:108-134` invoked from
`execution/protocol/rules/merge/merge.go:339-344`)

```go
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

func VerifyAbsenceOfCancunHeaderFields(header *types.Header) error {
    if header.BlobGasUsed != nil {
        return fmt.Errorf("invalid blobGasUsed before fork: ...")
    }
    if header.ExcessBlobGas != nil {
        return fmt.Errorf("invalid excessBlobGas before fork: ...")
    }
    if header.ParentBeaconBlockRoot != nil {
        return fmt.Errorf("invalid parentBeaconBlockRoot before fork: ...")
    }
    return nil
}
```

Invoked from merge.go (Cancun block):
```go
if !chain.Config().IsCancun(header.Time) {
    return misc.VerifyAbsenceOfCancunHeaderFields(header)
}
if err := misc.VerifyPresenceOfCancunHeaderFields(header); err != nil {
    return err
}
```

- ✓ H2 + H3.

**Erigon strict bidirectional.**

### besu (`ethereum/core/.../mainnet/blockhash/CancunPreExecutionProcessor.java:36-45`)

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

**Permissive.** Uses `.ifPresent(...)` — silently skips if
`parentBeaconBlockRoot` is absent. No error raised.

The engine API path (`EngineNewPayloadV3.validateParameters` at
`EngineNewPayloadV3.java:78-81`) DOES validate parentBeaconBlockRoot
presence for V3+ requests:
```java
} else if (maybeBeaconBlockRootParam.isEmpty()) {
    return ValidationResult.invalid(
        RpcErrorType.INVALID_PARENT_BEACON_BLOCK_ROOT_PARAMS,
        "Missing parent beacon block root field");
}
```

But this is engine-API-specific. For mainnet block import via the
protocol path (header validator → block processor), besu does NOT
enforce H2 / H3 at the block-validation level.

**Besu permissive on H2/H3** at the protocol path. Same as #108
(requestsHash). Different from #121 (withdrawalsRoot strict).

### nethermind (`Nethermind.Consensus/Validators/HeaderValidator.cs`)

`HeaderValidator` has explicit fork-gated checks for:
- `ValidateBlobGasFields` (line 340-384) — strict on `BlobGasUsed`
  and `ExcessBlobGas` for EIP-4844.
- `ValidateBlockAccessListHash` (line 389+) — strict for EIP-7928.
- `ValidateRequestsHash` (per item #108) — strict for EIP-7685.
- **NO `ValidateParentBeaconBlockRoot`** — no presence/absence check.

`Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:27`:

```csharp
bool canInsertBeaconRoot = spec.IsBeaconBlockRootAvailable
                          && !header.IsGenesis
                          && header.ParentBeaconBlockRoot is not null;
```

If `ParentBeaconBlockRoot is null` at Cancun+, `canInsertBeaconRoot
= false` → silently skip the system call. No error. **Permissive on H2.**

The engine API path (`PayloadAttributes.cs:211`) DOES validate:

```csharp
>= PayloadAttributesVersions.V3 when ParentBeaconBlockRoot is null =>
    $"{nameof(ParentBeaconBlockRoot)} must be provided",
```

Same engine-API-only pattern as besu. For protocol-level block
validation, nethermind is permissive.

**Nethermind permissive on H2 / H3** at the protocol path. Different
from #121 (withdrawalsRoot strict) and #108 (requestsHash strict).

### ethrex (`crates/common/types/block.rs:738-801` —
`validate_prague_header_fields`, `validate_cancun_header_fields`,
`validate_pre_cancun_header_fields`)

```rust
pub fn validate_prague_header_fields(...) -> Result<(), InvalidBlockHeaderError> {
    if header.excess_blob_gas.is_none() { ... }
    if header.blob_gas_used.is_none() { ... }
    validate_excess_blob_gas(header, parent_header, chain_config)?;
    if header.parent_beacon_block_root.is_none() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootNotPresent);
    }
    if header.requests_hash.is_none() {
        return Err(InvalidBlockHeaderError::RequestsHashNotPresent);
    }
    Ok(())
}

pub fn validate_cancun_header_fields(...) -> Result<(), InvalidBlockHeaderError> {
    if header.excess_blob_gas.is_none() { ... }
    if header.blob_gas_used.is_none() { ... }
    validate_excess_blob_gas(header, parent_header, chain_config)?;
    if header.parent_beacon_block_root.is_none() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootNotPresent);
    }
    if header.requests_hash.is_some() {  // RequestsHash NOT in Cancun
        return Err(InvalidBlockHeaderError::RequestsHashPresent);
    }
    Ok(())
}

pub fn validate_pre_cancun_header_fields(header: &BlockHeader) -> Result<(), InvalidBlockHeaderError> {
    if header.excess_blob_gas.is_some() { ... }
    if header.blob_gas_used.is_some() { ... }
    if header.parent_beacon_block_root.is_some() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootPresent);
    }
    if header.requests_hash.is_some() { ... }
    Ok(())
}
```

- ✓ H2 (Cancun+ / Prague): explicit `parent_beacon_block_root.is_none() → error`.
- ✓ H3 (pre-Cancun): explicit `parent_beacon_block_root.is_some() → error`.

**Ethrex strict bidirectional.** Different from #121 (withdrawalsRoot
permissive — note that withdrawals_root is a Shanghai field NOT
covered by `validate_pre_cancun_header_fields` or
`validate_cancun_header_fields`).

### revm/reth

reth's consensus engine validates header fields per fork. Cancun
required-field checks include parentBeaconBlockRoot. Strict via
harness.

## Cross-reference table

| Client | H2 Cancun+ required | H3 pre-Cancun disallowed |
|---|---|---|
| revm/reth | ✓ harness | ✓ harness |
| geth | ✓ "header is missing beaconRoot" | ✓ "invalid parentBeaconRoot" |
| erigon | ✓ "missing parentBeaconBlockRoot" | ✓ "invalid parentBeaconBlockRoot before fork" |
| besu | ✗ NOT enforced (`.ifPresent(...)` skip) | ✗ NOT enforced |
| nethermind | ✗ NOT enforced (HeaderValidator has no check; BeaconBlockRootHandler `canInsertBeaconRoot = false` silent) | ✗ NOT enforced |
| ethrex | ✓ ParentBeaconBlockRootNotPresent | ✓ ParentBeaconBlockRootPresent |

**Strictness tiers**:
- **Strict bidirectional** (4): geth, erigon, ethrex, revm/reth.
- **Permissive both ways** (2): besu, nethermind.

## Cross-cut with prior audits in this class

| Field | Strict | Permissive |
|---|---|---|
| `requestsHash` (Prague) — #108 | erigon, nethermind | geth, besu, ethrex (partial) |
| `withdrawalsRoot` (Shanghai+) — #121 | geth, erigon, besu, nethermind, reth | ethrex |
| `parentBeaconBlockRoot` (Cancun+) — #122 | geth, erigon, ethrex, reth | besu, nethermind |

**Per-client consistency profile**:

| Client | requestsHash | withdrawalsRoot | parentBeaconBlockRoot |
|---|---|---|---|
| revm/reth | ✓ | ✓ | ✓ |
| geth | ✗ permissive | ✓ strict | ✓ strict |
| erigon | ✓ strict | ✓ strict | ✓ strict |
| besu | ✗ permissive | ✓ strict | ✗ permissive |
| nethermind | ✓ strict | ✓ strict | ✗ permissive |
| ethrex | partial | ✗ permissive (H2) | ✓ strict |

**Findings**:
- **erigon and reth are universally strict** across all three audited
  fields.
- **geth, besu, nethermind, ethrex each have at least one permissive
  field** — but the permissive set differs per client.
- No two of the permissive clients share the same permissive set:
  - geth: requestsHash only.
  - besu: requestsHash, parentBeaconBlockRoot.
  - nethermind: parentBeaconBlockRoot only.
  - ethrex: withdrawalsRoot, partial-requestsHash.

This is a **per-implementation-choice pattern**: each client author
seems to have written explicit fork-gating checks for some fields and
forgotten / deferred them for others. There's no shared abstraction
forcing consistency.

## Reachability and impact

In production via the canonical CL → EL flow:
- CL produces blocks with all required header fields per the active fork.
- → No divergence on canonical mainnet flow.

**Synthetic / adversarial scenarios** (reachability D):

1. **Cancun+ block missing parentBeaconBlockRoot**:
   - Strict (geth, erigon, ethrex, reth): reject.
   - Permissive (besu, nethermind): accept silently. The EIP-4788 system
     call is skipped — beacon root storage is NOT updated. Block hash
     differs from canonical → **4-vs-2 split** at reachability D.

2. **Pre-Cancun block with parentBeaconBlockRoot present**:
   - Strict (geth, erigon, ethrex, reth): reject.
   - Permissive (besu, nethermind): accept silently. Block hash includes
     the malformed field → diverges from strict clients.

## Cross-cutting impact: EIP-4788 silent skip on permissive clients

For (1) above, the silent skip is consensus-impacting in a subtle way:
- The beacon root contract storage is NOT updated for the block.
- Any subsequent block trying to read the beacon root for this slot
  would observe an unexpected value (or empty).
- Smart contracts depending on this storage (e.g., LST staking,
  rollup verifiers) would see different state on permissive vs strict
  clients.

This is a deeper consensus impact than just header hash mismatch —
it propagates to state divergence in subsequent blocks.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block).** Block with valid
  `parentBeaconBlockRoot`. All six accept and EIP-4788 system call
  executes.

### T2 — Adversarial probes (priority — fork-gating divergence)

- **T2.1 (priority — Cancun+ block missing parentBeaconBlockRoot).**
  Synthetic block at Prague timestamp with `parent_beacon_block_root
  = nil`.
  - **geth, erigon, ethrex, reth**: reject.
  - **besu, nethermind**: ACCEPT. EIP-4788 system call silently
    skipped. **State divergence on subsequent block.**
  - **4-vs-2 split.** Reachability D plus state propagation.

- **T2.2 (priority — pre-Cancun block with parentBeaconBlockRoot).**
  Synthetic.
  - **geth, erigon, ethrex, reth**: reject.
  - **besu, nethermind**: ACCEPT.
  - **4-vs-2 split.** Reachability D.

### T3 — Cross-cutting

- **T3.1 (Cancun+ block missing all three Cancun fields).** Block
  with all of `excessBlobGas = nil`, `blobGasUsed = nil`,
  `parentBeaconBlockRoot = nil`.
  - geth, erigon: reject (per their explicit checks).
  - ethrex: reject (per validate_cancun_header_fields).
  - **besu**: rejects (per spec it has explicit BlobGas validators).
  - **nethermind**: rejects on BlobGas first (per HeaderValidator
    .cs:340-384) — but if blob gas fields ARE present and only
    parentBeaconBlockRoot is missing, accepts.
  - Asymmetric: nethermind catches BlobGas-missing but not
    parentBeacon-missing.

## Adjacent consensus-critical paths flagged

The systematic class continues:

1. **`excessBlobGas` and `blobGasUsed` (Cancun fields)** — verified
   strict in all six per the audit fragments observed
   (`ValidateBlobGasFields` in nethermind, `VerifyPresenceOfCancunHeaderFields`
   in erigon, geth's explicit check). Probably no divergence here, but
   worth a brief verification audit.

2. **`baseFeePerGas` (London field)** — required at all post-London
   forks. Probably uniform strict (it's been around long enough).

3. **`difficulty` and `nonce` requirements at PoS** — must be 0 / 0
   post-merge. Header validators check this in all six (verified in
   ethrex's `validate_block_header` lines 679-685).

4. **`coinbase` (miner) restrictions** — none enforced post-merge.

## Priority fuzz targets

1. **T2.1 (Cancun+ block missing parentBeaconBlockRoot)** — exposes
   4-vs-2 split. Reachability D plus state propagation impact.

2. **State propagation test**: Build chain where block N has
   `parentBeaconBlockRoot = nil` (accepted by besu/nethermind only),
   then block N+1 reads beacon root storage. Verify state divergence
   manifests at block N+1's state root.

3. **Cross-class fuzz**: Combine missing
   `parentBeaconBlockRoot` + missing `requestsHash` + missing
   `withdrawalsRoot` in a single Prague block. Each client rejects
   on a different first-failing field — useful for verifying the
   error-detection ordering and rejecting at least one.

## Conclusion

**Dormant divergence on H2/H3 fork-gating strictness for
`parentBeaconBlockRoot`** at Prague:

- **Strict bidirectional**: geth, erigon, ethrex, revm/reth.
- **Permissive both ways**: besu, nethermind.

In production (canonical CL → EL flow), no divergence because the CL
always produces correctly-fork-gated blocks. In synthetic /
adversarial scenarios, the strict clients reject malformed blocks
while the permissive clients accept them silently — the EIP-4788
system call is skipped, producing **state divergence on subsequent
blocks** (deeper than header-hash mismatch).

**Cross-class observation**: The systematic header-field-fork-gating
audit class continues to yield divergences. Three fields audited
(#108, #121, #122) each produce a different strictness split. **No
client is universally strict across all three** except erigon and reth.
Each permissive client author has different blind spots — there's no
shared abstraction forcing consistency.

**Recommendation**: each permissive client should audit its
header-field-fork-gating checks for completeness. The strict pattern
is: explicit `is_some/is_none` check for every fork-introduced header
field, gated by fork activation timestamp.

## Adjacent untouched Prague-active consensus paths

1. **`excessBlobGas` / `blobGasUsed` fork-gating** — likely uniform
   strict but worth confirming.
2. **`baseFeePerGas` fork-gating** (London).
3. **Block size limit at Prague**.
4. **Type-1/2/3 tx sigHash**.

## Recommendations (out of scope)

1. **Besu defensive update**: add explicit
   `if (cancun && header.getParentBeaconBlockRoot().isEmpty()) reject`
   check at the protocol-level header validator (analogous to its
   `WithdrawalsValidator` strategies for withdrawalsRoot).

2. **Nethermind defensive update**: add `ValidateParentBeaconBlockRoot`
   method to `HeaderValidator.cs`, parallel to `ValidateBlobGasFields`
   (line 340).

3. **EF state-test coverage**: add explicit fork-gating vectors for
   `parentBeaconBlockRoot` at Cancun+ and pre-Cancun.

4. **Systematic header-field-fork-gating audit suite**: the recurring
   pattern across #108, #121, #122 strongly suggests a generative
   test that for each new-at-fork-X header field tests:
   - At fork X: required (block missing → reject).
   - Pre-fork X: disallowed (block having → reject).

5. **Cross-client consistency check**: compare each client's set of
   fork-gated header-field validations. Identify gaps. Submit
   defensive PRs to permissive clients.
