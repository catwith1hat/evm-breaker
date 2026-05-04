# Item #122 — Block header `parentBeaconBlockRoot` fork-gating at Prague

**Status:** **code-level divergence confirmed; not exploitable via live consensus** (5-vs-1 split — besu uniquely permissive) — audited 2026-05-02; re-audited 2026-05-02 after live blockchain-test run; engine-API exploitability ruled out 2026-05-04.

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
(5/6 strict in practice).** H3 partially satisfied (5/6 strict in practice).
**Hypothesis H4 confirmed**: yet another distinct strictness split
than #108 and #121.

The initial code-level audit found a 4-vs-2 split (besu and nethermind
both permissive at the consensus-validator layer). Running the blockchain
test fixture (`fixture/test_parentBeaconBlockRoot_missing.json`) against
all six clients revealed that **nethermind's RLP decoder is strict** — it
enforces the exact expected field count for each fork, so a 19-field
Cancun header (missing `parentBeaconBlockRoot`) is rejected at decode
time before the consensus validator is reached. **Besu's decoder, by
contrast, treats post-EIP-1559 header fields as optional** (similar to
geth's `rlp:"optional"` tags), so it successfully decodes the 19-field
header with `parentBeaconBlockRoot = null` and imports the block silently.
The net result is a **5-vs-1 split**: only besu accepts the malformed
block on the standard wire-protocol path.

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

**Besu permissive on H2/H3** at both the RLP decode and protocol path.
Besu's block-header RLP decoder uses optional-field semantics for
post-EIP-1559 fields: a 19-field Cancun header is decoded with
`parentBeaconBlockRoot = Optional.empty()`, then the consensus validator
silently skips EIP-4788 via `.ifPresent(...)`. Same pattern as #108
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
= false` → silently skip the system call. No error. **Permissive at the
consensus-validator layer on H2.**

The engine API path (`PayloadAttributes.cs:211`) DOES validate:

```csharp
>= PayloadAttributesVersions.V3 when ParentBeaconBlockRoot is null =>
    $"{nameof(ParentBeaconBlockRoot)} must be provided",
```

Same engine-API-only pattern as besu.

**However**: nethermind's RLP block-header decoder is **strict** about
field counts. A 19-field Cancun header (missing `parentBeaconBlockRoot`)
fails to decode before the consensus validator is reached. This was
confirmed by running `Nethermind.Test.Runner --blockTest` against the
item122 fixture: **nethermind rejects the block** (PASS), but for
a different reason than geth/erigon/ethrex — at the deserialization
layer, not the validator layer.

Practical consequence: on the standard devp2p wire protocol path,
nethermind is effectively strict for H2/H3. The permissive `HeaderValidator`
gap only matters if `parentBeaconBlockRoot` arrives as null via a path
that bypasses RLP decoding (e.g., internal block construction or a future
engine-API bug that passes engine-level validation but not EL validation).

**Nethermind strict in practice (via RLP decoder), permissive at consensus
validator layer.** Different from #121 (withdrawalsRoot strict) and #108
(requestsHash strict).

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

| Client | H2 Cancun+ required | H3 pre-Cancun disallowed | Layer |
|---|---|---|---|
| revm/reth | ✓ harness | ✓ harness | consensus validator |
| geth | ✓ "header is missing beaconRoot" | ✓ "invalid parentBeaconRoot" | consensus validator |
| erigon | ✓ "missing parentBeaconBlockRoot" | ✓ "invalid parentBeaconBlockRoot before fork" | consensus validator |
| ethrex | ✓ ParentBeaconBlockRootNotPresent | ✓ ParentBeaconBlockRootPresent | consensus validator |
| nethermind | ✓ (strict RLP decoder rejects wrong field count) | ✓ (strict RLP decoder) | **RLP decode** (not consensus validator) |
| **besu** | **✗ NOT enforced** (optional-field RLP decoder + `.ifPresent(...)` skip) | **✗ NOT enforced** | permissive at both layers |

**Strictness tiers**:
- **Strict at consensus-validator layer** (4): geth, erigon, ethrex, revm/reth.
- **Strict via RLP decoder only** (1): nethermind.
- **Permissive at all layers** (1): besu.

## Cross-cut with prior audits in this class

| Field | Strict | Permissive |
|---|---|---|
| `requestsHash` (Prague) — #108 | erigon, nethermind | geth, besu, ethrex (partial) |
| `withdrawalsRoot` (Shanghai+) — #121 | geth, erigon, besu, nethermind, reth | ethrex |
| `parentBeaconBlockRoot` (Cancun+) — #122 | geth, erigon, ethrex, reth, nethermind¹ | besu |

**Per-client consistency profile**:

| Client | requestsHash | withdrawalsRoot | parentBeaconBlockRoot |
|---|---|---|---|
| revm/reth | ✓ | ✓ | ✓ |
| geth | ✗ permissive | ✓ strict | ✓ strict |
| erigon | ✓ strict | ✓ strict | ✓ strict |
| besu | ✗ permissive | ✓ strict | ✗ permissive |
| nethermind | ✓ strict | ✓ strict | ✓ strict¹ |
| ethrex | partial | ✗ permissive (H2) | ✓ strict |

¹ Nethermind's RLP block-header decoder enforces the exact field count
for each fork, so missing fields are caught at decode time. The consensus
`HeaderValidator` has no `ValidateParentBeaconBlockRoot` check, but this
is never reached on the standard wire path.

**Findings**:
- **erigon and reth are universally strict** across all three audited
  fields.
- **geth, besu, ethrex each have at least one permissive
  field** — but the permissive set differs per client.
- Nethermind is effectively strict across all three fields (RLP decoder
  covers the parentBeaconBlockRoot gap that the consensus validator misses).
- No two of the consensus-validator-permissive clients share the same
  permissive set:
  - geth: requestsHash only.
  - besu: requestsHash, parentBeaconBlockRoot.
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
   - Strict at consensus validator (geth, erigon, ethrex, reth): reject.
   - Strict via RLP decoder (nethermind): reject (wrong field count).
   - Permissive (besu): accept silently. The EIP-4788 system call is
     skipped — beacon root storage is NOT updated. Block hash differs
     from canonical → **5-vs-1 split** at reachability D.

2. **Pre-Cancun block with parentBeaconBlockRoot present**:
   - Strict at consensus validator (geth, erigon, ethrex, reth): reject.
   - Strict via RLP decoder (nethermind): reject (wrong field count).
   - Permissive (besu): accept silently. Block hash includes the malformed
     field → diverges from strict clients. **5-vs-1 split.**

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
  Synthetic block at Cancun/Prague timestamp with `parent_beacon_block_root
  = nil` (19-field RLP header, all fields through `excessBlobGas`).
  - **geth, erigon, ethrex, reth**: reject (consensus validator).
  - **nethermind**: reject (RLP decoder — wrong field count).
  - **besu**: ACCEPT. Optional-field RLP decoder sets field to null;
    consensus validator silently skips EIP-4788 via `.ifPresent(...)`.
    EIP-4788 system call NOT executed. **State divergence on subsequent block.**
  - **5-vs-1 split.** Reachability D plus state propagation. **Live-verified
    with blockchain test fixture** (`fixture/test_parentBeaconBlockRoot_missing.json`).

- **T2.2 (priority — pre-Cancun block with parentBeaconBlockRoot).**
  Synthetic.
  - **geth, erigon, ethrex, reth**: reject (consensus validator).
  - **nethermind**: reject (RLP decoder).
  - **besu**: ACCEPT.
  - **5-vs-1 split.** Reachability D.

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
  - Asymmetric: nethermind's consensus validator catches BlobGas-missing
    but not parentBeacon-missing; however the RLP decoder catches
    parentBeacon-missing before the validator is reached.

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
   5-vs-1 split. Reachability D plus state propagation impact. Already
   live-verified: `fixture/test_parentBeaconBlockRoot_missing.json` PASS
   on geth/erigon/ethrex/revme/nethermind, **FAIL** on besu.

2. **State propagation test**: Build chain where block N has
   `parentBeaconBlockRoot = nil` (accepted by besu only),
   then block N+1 reads beacon root storage. Verify state divergence
   manifests at block N+1's state root.

3. **Cross-class fuzz**: Combine missing
   `parentBeaconBlockRoot` + missing `requestsHash` + missing
   `withdrawalsRoot` in a single Prague block. Each client rejects
   on a different first-failing field — useful for verifying the
   error-detection ordering and rejecting at least one.

## Live reproduction via blockchain test runner (2026-05-02)

Fixture `fixture/test_parentBeaconBlockRoot_missing.json` — a Cancun block
whose RLP header has 19 fields (all through `excessBlobGas`,
`parentBeaconBlockRoot` intentionally omitted). All Cancun+ fields use
optional-field RLP semantics in clients that implement it (geth-style
`rlp:"optional"`), so the field decodes as null; clients without optional
semantics reject at the field-count check.

| Client | Runner | Result | Mechanism |
|---|---|---|---|
| geth | `build/bin/evm blocktest` | **PASS** | rejected — `"header is missing beaconRoot"` (consensus/beacon/consensus.go:268) |
| erigon | `build/bin/evm blocktest` | **PASS** | rejected — `"missing parentBeaconBlockRoot"` (protocol/misc/eip4844.go:82) |
| revme/reth | `revme blockchaintest` | **PASS** | rejected (consensus harness) |
| ethrex | `ef_tests/blockchain cargo test` | **PASS** | rejected — `ParentBeaconBlockRootNotPresent` (common/types/block.rs:207) |
| nethermind | `Nethermind.Test.Runner --blockTest` | **PASS** | rejected at RLP decode (strict field-count decoder, not consensus validator) |
| **besu** | `evmtool block-test` | **FAIL** | **accepted** — "Block 1 Failed to be rejected"; optional-field decoder sets field to null, `.ifPresent(...)` skips EIP-4788 silently |

## Conclusion

**Dormant divergence on H2/H3 fork-gating strictness for
`parentBeaconBlockRoot`** at Cancun+:

- **Strict at consensus-validator layer**: geth, erigon, ethrex, revm/reth.
- **Strict via RLP decoder (consensus validator gap)**: nethermind.
- **Permissive at all layers**: besu (uniquely).

In production (canonical CL → EL flow), no divergence because the CL
always produces correctly-fork-gated blocks. In synthetic / adversarial
scenarios, the strict clients and nethermind reject malformed blocks; besu
accepts them silently — the EIP-4788 system call is skipped, producing
**state divergence on subsequent blocks** (deeper than header-hash mismatch).

**Live-verified** (2026-05-02): blockchain test fixture run against all six
clients. Besu was the only client that accepted the malformed block; all
others rejected it (geth/erigon/ethrex/revme at the consensus validator,
nethermind at the RLP decoder).

**Cross-class observation**: The systematic header-field-fork-gating audit
class continues to yield divergences. Three fields audited (#108, #121,
#122) each produce a different strictness split. **No client is universally
strict across all three** at the consensus-validator layer except erigon
and reth. Nethermind is universally strict in practice (RLP decoder covers
the consensus-validator gap for parentBeaconBlockRoot). Each permissive
client author has different blind spots — there's no shared abstraction
forcing consistency.

**Recommendation**: each client should audit its header-field-fork-gating
checks for completeness. The strict pattern is: explicit `is_some/is_none`
check for every fork-introduced header field, gated by fork activation
timestamp. Besu is the only client where this gap remains uncovered at
all layers for `parentBeaconBlockRoot`.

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

2. **Nethermind note**: the `HeaderValidator` gap for `parentBeaconBlockRoot`
   is currently covered by the strict RLP decoder, so no state-level
   divergence is reachable on the standard wire path. Adding
   `ValidateParentBeaconBlockRoot` to `HeaderValidator.cs` would add
   defence-in-depth (covering paths that bypass RLP decoding, e.g.
   internal block construction).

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

---

## Defensive patch designs (2026-05-02)

The fixture (`fixture/test_parentBeaconBlockRoot_missing.json`) confirmed:
besu FAIL (accepts Cancun block missing `parentBeaconBlockRoot`); all other
five PASS. Below are concrete patch designs for besu and nethermind. Both
are defence-in-depth patches — they don't affect mainnet canonical blocks
(CL always produces correctly-formed blocks) but close the adversarial gap.

### besu

**Files to edit**:
1. `besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/headervalidationrules/ParentBeaconBlockRootRule.java` — **new file**
2. `besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/headervalidationrules/NoParentBeaconBlockRootRule.java` — **new file**
3. `besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockHeaderValidator.java` — add rules
4. `besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetProtocolSpecs.java` — wire rules

**New file 1** — `ParentBeaconBlockRootRule.java`:

```java
// Requires parentBeaconBlockRoot to be present (Cancun+).
public class ParentBeaconBlockRootRule implements DetachedBlockHeaderValidationRule {
  @Override
  public boolean validate(final BlockHeader header, final BlockHeader parent) {
    if (header.getParentBeaconBlockRoot().isEmpty()) {
      LOG.info("Invalid block header: missing parentBeaconBlockRoot at Cancun+");
      return false;
    }
    return true;
  }
}
```

**New file 2** — `NoParentBeaconBlockRootRule.java`:

```java
// Requires parentBeaconBlockRoot to be absent (pre-Cancun).
public class NoParentBeaconBlockRootRule implements DetachedBlockHeaderValidationRule {
  @Override
  public boolean validate(final BlockHeader header, final BlockHeader parent) {
    if (header.getParentBeaconBlockRoot().isPresent()) {
      LOG.info("Invalid block header: unexpected parentBeaconBlockRoot before Cancun");
      return false;
    }
    return true;
  }
}
```

**Wiring diff** in `MainnetBlockHeaderValidator.java`:

```diff
  public static BlockHeaderValidator.Builder noBlobBlockHeaderValidator(...) {
    return mergeBlockHeaderValidator(feeMarket, gasCalculator, gasLimitCalculator)
+       .addRule(new NoParentBeaconBlockRootRule())
        .addRule(new NoBlobRule());
  }

  public static BlockHeaderValidator.Builder blobAwareBlockHeaderValidator(...) {
    return mergeBlockHeaderValidator(feeMarket, gasCalculator, gasLimitCalculator)
+       .addRule(new ParentBeaconBlockRootRule())
        .addRule(new BlobGasValidationRule(gasCalculator, gasLimitCalculator));
  }
```

`noBlobBlockHeaderValidator` is used at Shanghai (pre-Cancun). Adding
`NoParentBeaconBlockRootRule` covers H3. `blobAwareBlockHeaderValidator`
is used at Cancun+. Adding `ParentBeaconBlockRootRule` covers H2.

**Regression risk**: zero on canonical mainnet — every post-merge block
received from a spec-compliant CL already has `parentBeaconBlockRoot`
at Cancun+ and lacks it pre-Cancun. The EF blockchain test suite has no
fixtures that intentionally omit `parentBeaconBlockRoot` at Cancun+.

**Tests to add**: mirror the existing `NoBlobRuleTest.java` pattern:
- Cancun block without `parentBeaconBlockRoot` → validation fails.
- Pre-Cancun block with `parentBeaconBlockRoot` → validation fails.
- Canonical blocks → validation passes.

---

### nethermind

**File to edit**:
`nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs`

**Add `ValidateParentBeaconBlockRoot` method** (parallel to
`ValidateRequestsHash` lines 108-129 and `ValidateBlobGasFields` lines
340-384):

```diff
+        protected virtual bool ValidateParentBeaconBlockRoot(
+            BlockHeader header, IReleaseSpec spec, ref string? error)
+        {
+            if (spec.IsEip4788Enabled)   // Cancun+: field REQUIRED
+            {
+                if (header.ParentBeaconBlockRoot is null)
+                {
+                    if (_logger.IsWarn) _logger.Warn("ParentBeaconBlockRoot field is not set.");
+                    error = BlockErrorMessages.MissingParentBeaconBlockRoot;
+                    return false;
+                }
+            }
+            else                         // pre-Cancun: field DISALLOWED
+            {
+                if (header.ParentBeaconBlockRoot is not null)
+                {
+                    if (_logger.IsWarn) _logger.Warn("ParentBeaconBlockRoot should not have value.");
+                    error = BlockErrorMessages.ParentBeaconBlockRootNotEnabled;
+                    return false;
+                }
+            }
+            return true;
+        }
```

**Wire into the validation chain** (add after `ValidateRequestsHash` at line 100):

```diff
                   && ValidateRequestsHash(header, spec, ref error)
+                  && ValidateParentBeaconBlockRoot(header, spec, ref error)
                   && ValidateBlockAccessListHash(header, spec, ref error)
```

**Add error messages** to `BlockErrorMessages.cs`:

```diff
+    public const string MissingParentBeaconBlockRoot = "ParentBeaconBlockRoot field is not set.";
+    public const string ParentBeaconBlockRootNotEnabled = "ParentBeaconBlockRoot field should not have value.";
```

**Regression risk**: same as besu — zero on canonical mainnet. The
`IsEip4788Enabled` flag matches the existing gate used by
`BeaconBlockRootHandler.cs:27` (`spec.IsBeaconBlockRootAvailable`
which is `spec.IsEip4788Enabled`).

**Tests to add**: parallel to `ValidateRequestsHashTests` — exercise both
Cancun+ missing and pre-Cancun present via `HeaderValidatorTests`.

---

## Why the divergence is not exploitable via the live consensus mechanism (2026-05-04)

The `engine_newPayloadV3` API takes `parentBeaconBlockRoot` as a **separate third parameter**, distinct from the `ExecutionPayloadV3` object. When a receiving EL processes the call, it:

1. Takes all fields from the payload object
2. Adds `parentBeaconBlockRoot` from the third parameter to the reconstructed block header
3. Computes `blockHash` from this **complete header** (including `parentBeaconBlockRoot`)
4. Compares the computed hash to `payload.blockHash`

A malicious proposer with a modified EL that omits `parentBeaconBlockRoot` from the header would produce a `blockHash` computed over a 19-field header. Receiving ELs receive `engine_newPayloadV3(payload, [], Y)` where `Y` is the real parent beacon root from the beacon chain. They rebuild the header with `Y` included and compute a hash over the 20-field header. This hash is structurally different from the 19-field hash — **all clients reject on hash mismatch**, before the fork-gating check is ever reached.

The block hash check is therefore an **implicit enforcement mechanism** for `parentBeaconBlockRoot` presence: any post-Cancun block header that omits the field produces a different hash, making it impossible to broadcast a block that passes the hash check with the field absent.

**The divergence exists and is confirmed** (besu lacks the H2 check in its protocol-level header validator). It is visible in blockchain tests (RLP import path) and in the code. It simply cannot propagate through the engine API on a live network. The practical implication is defence-in-depth: besu is one layer thinner than the other clients, but the engine API hash check compensates.
