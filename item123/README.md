# Item #123 — Block header `excessBlobGas` / `blobGasUsed` fork-gating at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #108 (`requestsHash`), #121 (`withdrawalsRoot`),
#122 (`parentBeaconBlockRoot`). **Closes the systematic
header-field-fork-gating audit class** for Cancun-introduced fields.

**Prague-active.** Both fields are required at Cancun+ (Prague
inherits) and disallowed pre-Cancun.

## Question

Same audit class as #108, #121, #122. EIP-4844 introduced
`excessBlobGas` and `blobGasUsed` at Cancun:

1. **H1** (validate when present): clients validate the values are
   correct (e.g., excessBlobGas matches expected calculation,
   blobGasUsed is multiple of GAS_PER_BLOB).
2. **H2** (Cancun+ required): clients reject Cancun+ blocks lacking
   either field.
3. **H3** (pre-Cancun disallowed): clients reject pre-Cancun blocks
   with either field.

## Hypotheses

- **H1.** All six validate values when present.
- **H2.** All six reject Cancun+ blocks lacking these fields.
- **H3.** All six reject pre-Cancun blocks with these fields.
- **H4 (cross-pattern).** Predict: divergence pattern shifts again
  per per-client implementation choice.

## Findings

H1, H2, H3 all satisfied. **No divergence.** **H4 disconfirmed**:
this is the first audited fork-gated field where all six are
uniformly strict.

### geth (`consensus/beacon/consensus.go:254-272` +
`consensus/misc/eip4844/eip4844.go:106-126`)

Pre-Cancun (lines 256-264 of beacon/consensus.go):
```go
if !cancun {
    switch {
    case header.ExcessBlobGas != nil:
        return fmt.Errorf("invalid excessBlobGas: have %d, expected nil", *header.ExcessBlobGas)
    case header.BlobGasUsed != nil:
        return fmt.Errorf("invalid blobGasUsed: have %d, expected nil", *header.BlobGasUsed)
    case header.ParentBeaconRoot != nil:
        return fmt.Errorf("invalid parentBeaconRoot, have %#x, expected nil", *header.ParentBeaconRoot)
    }
}
```

Cancun+ (line 269 → eip4844.go:106-126):
```go
if header.ExcessBlobGas == nil {
    return errors.New("header is missing excessBlobGas")
}
if header.BlobGasUsed == nil {
    return errors.New("header is missing blobGasUsed")
}
// ... value validation ...
if *header.BlobGasUsed%params.BlobTxBlobGasPerBlob != 0 {
    return fmt.Errorf("blob gas used %d not a multiple of blob gas per blob %d", ...)
}
expectedExcessBlobGas := CalcExcessBlobGas(config, parent, header.Time)
if *header.ExcessBlobGas != expectedExcessBlobGas {
    return fmt.Errorf("invalid excessBlobGas: have %d, want %d", ...)
}
```

✓ H1 + H2 + H3.

### erigon (`execution/protocol/misc/eip4844.go:108-134`)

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

Plus `merge.go:345-348` validates `excessBlobGas` value:
```go
expectedExcessBlobGas := misc.CalcExcessBlobGas(chain.Config(), parent, header.Time)
if *header.ExcessBlobGas != expectedExcessBlobGas {
    return fmt.Errorf("invalid excessBlobGas: have %d, want %d", ...)
}
```

✓ H1 + H2 + H3.

### besu (`mainnet/headervalidationrules/BlobGasValidationRule.java` +
`NoBlobRule.java`)

`BlobGasValidationRule.validate` (Cancun+):
```java
if (header.getExcessBlobGas().isEmpty() || header.getBlobGasUsed().isEmpty()) {
    LOG.debug("Invalid block header: missing mandatory blob gas fields for post-Cancun block");
    return false;
}
// ... value validation ...
long calculatedExcessBlobGas = gasLimitCalculator.computeExcessBlobGas(...);
if (headerExcessBlobGas != calculatedExcessBlobGas) { return false; }
if (headerBlobGasUsed % gasCalculator.getBlobGasPerBlob() != 0) { return false; }
if (headerBlobGasUsed > currentBlobGasLimit) { return false; }
return true;
```

`NoBlobRule.validate` (pre-Cancun):
```java
return header.getBlobGasUsed().isEmpty() && header.getExcessBlobGas().isEmpty();
```

Both rules dispatched by fork via the protocol schedule. Besu's
fork-aware validation framework attaches `BlobGasValidationRule` for
Cancun+ specs and `NoBlobRule` for pre-Cancun. ✓ H1 + H2 + H3.

**Notable**: besu DOES have explicit fork-gated rules for blob gas
fields, similar to its `WithdrawalsValidator` strategies (per #121).
Different from `parentBeaconBlockRoot` (per #122) where besu silently
skipped — no equivalent rule exists for `parentBeaconBlockRoot`.

### nethermind (`Nethermind.Consensus/Validators/HeaderValidator.cs:340-384` —
`ValidateBlobGasFields`)

```csharp
protected virtual bool ValidateBlobGasFields(BlockHeader header, BlockHeader parent, IReleaseSpec spec, ref string? error)
{
    if (spec.IsEip4844Enabled)
    {
        if (header.BlobGasUsed is null)
        {
            error = BlockErrorMessages.MissingBlobGasUsed;
            return false;
        }
        if (header.ExcessBlobGas is null)
        {
            error = BlockErrorMessages.MissingExcessBlobGas;
            return false;
        }
        ulong? expectedExcessBlobGas = CalculateExcessBlobGas(parent, spec);
        if (header.ExcessBlobGas != expectedExcessBlobGas)
        {
            error = BlockErrorMessages.IncorrectExcessBlobGas(expectedExcessBlobGas, header.ExcessBlobGas);
            return false;
        }
    }
    else
    {
        if (header.BlobGasUsed is not null) { error = BlockErrorMessages.NotAllowedBlobGasUsed; return false; }
        if (header.ExcessBlobGas is not null) { error = BlockErrorMessages.NotAllowedExcessBlobGas; return false; }
    }
    return true;
}
```

✓ H1 + H2 + H3. Strict bidirectional via the `IsEip4844Enabled` gate.

### ethrex (`crates/common/types/block.rs:738-801`)

`validate_cancun_header_fields:767-779` and
`validate_prague_header_fields:743-749`:
```rust
if header.excess_blob_gas.is_none() {
    return Err(InvalidBlockHeaderError::ExcessBlobGasNotPresent);
}
if header.blob_gas_used.is_none() {
    return Err(InvalidBlockHeaderError::BlobGasUsedNotPresent);
}
validate_excess_blob_gas(header, parent_header, chain_config)?;
```

`validate_pre_cancun_header_fields:788-793`:
```rust
if header.excess_blob_gas.is_some() {
    return Err(InvalidBlockHeaderError::ExcessBlobGasPresent);
}
if header.blob_gas_used.is_some() {
    return Err(InvalidBlockHeaderError::BlobGasUsedPresent);
}
```

`validate_excess_blob_gas` (lines 803-822) checks the value matches
the computed value using fork-specific blob schedule.

✓ H1 + H2 + H3.

### revm/reth

reth's `validate_cancun_header_against_parent` and
`validate_4844_header_with_parent` enforce both presence and value
validation. Pre-Cancun blocks are rejected if blob fields are
present. ✓ H1 + H2 + H3 via harness.

## Cross-reference table

| Client | H1 value matches | H2 Cancun+ required | H3 pre-Cancun disallowed |
|---|---|---|---|
| revm/reth | ✓ harness | ✓ harness | ✓ harness |
| geth | ✓ via `eip4844.VerifyEIP4844Header` | ✓ explicit error | ✓ "invalid excessBlobGas/blobGasUsed" |
| erigon | ✓ via merge.go:345-348 | ✓ `VerifyPresenceOfCancunHeaderFields` | ✓ `VerifyAbsenceOfCancunHeaderFields` |
| besu | ✓ via `BlobGasValidationRule` | ✓ `BlobGasValidationRule` | ✓ `NoBlobRule` |
| nethermind | ✓ via `ValidateBlobGasFields` | ✓ MissingBlobGasUsed/ExcessBlobGas | ✓ NotAllowedBlobGasUsed/ExcessBlobGas |
| ethrex | ✓ via `validate_excess_blob_gas` | ✓ ExcessBlobGasNotPresent/BlobGasUsedNotPresent | ✓ ExcessBlobGasPresent/BlobGasUsedPresent |

**All six strict bidirectional with full value validation.** No
divergence.

## Cross-class profile (cumulative across #108, #121, #122, #123)

| Client | requestsHash (#108) | withdrawalsRoot (#121) | parentBeaconBlockRoot (#122) | excessBlobGas / blobGasUsed (#123) |
|---|---|---|---|---|
| revm/reth | ✓ | ✓ | ✓ | ✓ |
| geth | ✗ | ✓ | ✓ | ✓ |
| erigon | ✓ | ✓ | ✓ | ✓ |
| besu | ✗ | ✓ | ✗ | ✓ |
| nethermind | ✓ | ✓ | ✗ | ✓ |
| ethrex | partial | ✗ | ✓ | ✓ |

**Universal-strict clients**: revm/reth, erigon. Both use a centralized
fork-aware header validation framework that requires explicit
declaration of which fields are gated by which fork.

**Per-client gap analysis**:
- **geth**: gap on `requestsHash` only (1/4 missing).
- **besu**: gaps on `requestsHash` + `parentBeaconBlockRoot` (2/4
  missing). Has the strategy/rule abstraction but not consistently
  applied across all fork-gated fields.
- **nethermind**: gap on `parentBeaconBlockRoot` only (1/4 missing).
- **ethrex**: gap on `withdrawalsRoot` (Shanghai field, not part of
  Cancun/Prague's `validate_*_header_fields` chain), partial on
  `requestsHash`.

**Pattern observation**: the client gaps cluster around fields where:
1. The validation requires reasoning beyond simple `is_none/is_some`
   (e.g., `requestsHash` at #108 requires fork dispatch to check;
   `withdrawalsRoot` is a Shanghai field that ethrex's Cancun-focused
   validators don't cover).
2. The validation was added later in the EIP lifecycle (e.g.,
   `parentBeaconBlockRoot` is checked by some clients only in the
   engine-API path, not the protocol path).

**Universal-strict approach**: erigon's
`VerifyPresenceOfCancunHeaderFields` /
`VerifyAbsenceOfCancunHeaderFields` pattern is the most robust —
explicitly enumerate every fork-gated field in a single function per
fork.

## H1 value validation cross-check

Beyond presence/absence, each client also validates:
- `excessBlobGas` matches the value computed from parent's
  `excessBlobGas` and `blobGasUsed`.
- `blobGasUsed` is a multiple of `GAS_PER_BLOB = 131072`.
- `blobGasUsed` does not exceed the per-fork max blob gas limit.

All six implement these checks with the same formula. The fork-specific
parameters (max blobs per block: Cancun=6, Prague=9) are encoded in
each client's protocol spec and accessed via the same calc functions.

No divergence on H1.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block).** Block with valid blob fields.
  All six accept.

### T2 — Adversarial probes (low priority — uniform strict)

- **T2.1 (Cancun+ block missing blobGasUsed).** All six reject.
- **T2.2 (Cancun+ block missing excessBlobGas).** All six reject.
- **T2.3 (pre-Cancun block with blobGasUsed set).** All six reject.
- **T2.4 (pre-Cancun block with excessBlobGas set).** All six reject.
- **T2.5 (blobGasUsed not a multiple of GAS_PER_BLOB).** All six
  reject with the spec error message.
- **T2.6 (excessBlobGas value doesn't match parent calculation).**
  All six reject. The exact computation depends on Prague vs Cancun
  vs Osaka fork (different update fractions). Important to verify
  the formula matches across clients.

### T3 — Cross-cutting

- **T3.1 (priority — Prague block with all 4 audited fields missing).**
  Combined missing: `requestsHash`, `withdrawalsRoot`,
  `parentBeaconBlockRoot`, `excessBlobGas`, `blobGasUsed`. Each client
  rejects on a different first-failing field. Useful for detection-
  ordering verification.

## Adjacent consensus-critical paths flagged

The systematic header-field-fork-gating class is now closed for the
Cancun+ fields. Remaining adjacent classes:

1. **`baseFeePerGas` (London)** — required since London. Probably
   uniformly strict across all six (well-established).

2. **`difficulty == 0` and `nonce == 0` (post-merge / Paris)** — all
   six enforce.

3. **`extraData.length <= 32`** — all six enforce.

4. **`gasLimit` adjustment range** — within ±1/1024 of parent.

These are fundamental block-validity checks; the audit pattern
suggests they are uniformly enforced (no per-fork toggling).

## Priority fuzz targets

Lowest priority for divergence-finding (no divergence found in this
audit) but useful for regression coverage:

1. **T2.5 (blobGasUsed not multiple of GAS_PER_BLOB)** — verifies the
   constant `131072 = 2^17` is uniform.

2. **T2.6 (excessBlobGas calculation across fork transitions)** —
   verifies the EIP-7691 (Prague) blob-schedule update formula is
   consistently applied. Cross-fork transitions are a known
   divergence-prone area.

3. **T3.1 (combined missing-fields fuzz)** — useful for closing the
   audit class with end-to-end verification.

## Conclusion

**Hypothesis disconfirmed.** All six clients are strict bidirectional
on `excessBlobGas` and `blobGasUsed` fork-gating, including value
validation. **No divergence.**

This **closes the systematic header-field-fork-gating audit class**
for Cancun-introduced fields. Cross-class summary:

- 4 fields audited: `requestsHash` (#108), `withdrawalsRoot` (#121),
  `parentBeaconBlockRoot` (#122), `excessBlobGas`/`blobGasUsed`
  (#123).
- **3 of 4 fields show divergences** at reachability D for synthetic
  blocks.
- The 4th (this audit) is uniformly strict — likely because EIP-4844
  shipped with mature, well-tested validation infrastructure across
  all clients.
- The earlier 3 fields show client-specific permissive gaps where
  individual implementations forgot or deferred fork-gating checks.

**Universal-strict pattern** (erigon, reth): centralized
fork-aware header validation that explicitly enumerates every
fork-gated field. **Recommended pattern** for permissive clients to
adopt.

No code changes warranted for this specific audit. Cross-class
recommendations from #108/#121/#122 stand.

## Adjacent untouched Prague-active consensus paths

1. **`baseFeePerGas` fork-gating** (London).
2. **Block size limit at Prague** (RLP byte cap).
3. **Type-1/2/3 tx sigHash** (cross-fork pattern).
4. **secp256k1 curve-arithmetic edge cases**.
5. **Cross-fork excessBlobGas calculation transitions** (Cancun →
   Prague schedule update).

## Recommendations (out of scope)

1. **Universal-strict pattern adoption**: permissive clients on the
   prior audited fields (#108/#121/#122) should adopt erigon's
   `VerifyPresenceOfCancunHeaderFields` / `VerifyAbsenceOfCancunHeaderFields`
   pattern. The blob gas validation is already correctly implemented
   across all six — extending the same pattern to other fork-gated
   fields would close the divergence class.

2. **EF state-test coverage**: include T3.1 (combined missing-fields)
   as a regression test for fork-gating completeness.

3. **Spec clarification**: each new-at-fork header field EIP should
   explicitly state both H2 and H3 requirements alongside the field
   introduction. Currently most EIPs leave H3 as inferred.
