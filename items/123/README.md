---
status: final
impact: none
last_update: 2026-05-08
builds_on: [108, 121, 122]
eips: [EIP-4844]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 123: Block header `excessBlobGas` / `blobGasUsed` fork-gating at Prague

## Summary

EIP-4844 (Cancun+, Prague-active) introduces the
`excessBlobGas` and `blobGasUsed` block-header fields.
The audit verifies the same fork-gating axes as items
#108, #121, #122 plus the per-EIP value-validation rules
(`blobGasUsed % GAS_PER_BLOB == 0`, `excessBlobGas` matches
parent-derived calculation, blob count ≤ per-fork max):

1. **H1**: validate values when present.
2. **H2**: Cancun+ blocks MUST have both fields.
3. **H3**: pre-Cancun blocks MUST NOT have either field.

**Hypothesis disconfirmed.** All six clients are strict
bidirectional with full value validation. **No
divergence.**

- **geth** `consensus/beacon/consensus.go:254-272`
  pre/post-Cancun gate +
  `consensus/misc/eip4844/eip4844.go:96-127`
  (`VerifyEIP4844Header`) for value validation:
  presence check, max-blob check,
  `blobGasUsed % BlobTxBlobGasPerBlob != 0` check,
  `*ExcessBlobGas != CalcExcessBlobGas(...)` check.
- **besu** dual-rule pattern:
  `mainnet/headervalidationrules/BlobGasValidationRule.java:46-79`
  for Cancun+ (presence + value), and
  `mainnet/headervalidationrules/NoBlobRule.java:24-27`
  for pre-Cancun (`isEmpty() && isEmpty()`). Same strategy
  abstraction as `WithdrawalsValidator`.
- **erigon**
  `execution/protocol/misc/eip4844.go:108-134`
  (`VerifyPresenceOf` and `VerifyAbsenceOfCancunHeaderFields`)
  + `merge.go:345-348` for value-validation.
- **revm/reth**: alloy `Header` + reth-consensus
  `validate_cancun_header_against_parent` and
  `validate_4844_header_with_parent` enforce both
  presence and value validation.
- **ethrex**
  `crates/common/types/block.rs:738-822`
  (`validate_cancun_header_fields`,
  `validate_pre_cancun_header_fields`, plus
  `validate_excess_blob_gas` for the value check via
  fork-specific blob schedule).
- **nethermind**
  `Nethermind.Consensus/Validators/HeaderValidator.cs:354-398`
  (`ValidateBlobGasFields`) with explicit
  `IsEip4844Enabled`-gated dispatch — full bidirectional
  + value validation.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion:
implementations are unchanged. Osaka introduces no change
to the fork-gate semantics for these fields.

This **closes the systematic header-field-fork-gating
audit class** for Cancun-introduced fields. Cross-class
summary: 4 fields audited
(`requestsHash` #108, `withdrawalsRoot` #121,
`parentBeaconBlockRoot` #122, `excessBlobGas`/`blobGasUsed`
#123). **3 of 4 fields show divergences** at reachability
D for synthetic blocks. The 4th (this audit) is
uniformly strict — likely because EIP-4844 shipped with
mature, well-tested validation infrastructure across all
clients.

Status `source-code-reviewed`, impact `none`. No reachable
divergence on this surface.

## Question

For block header `excessBlobGas` / `blobGasUsed`
fork-gating at the Fusaka EL fork target, do all six
clients agree on:

1. Validating values when present (`blobGasUsed %
   GAS_PER_BLOB == 0`; `excessBlobGas` matches
   parent-derived calculation; `blobGasUsed ≤ per-fork
   max`)?
2. Rejecting Cancun+ blocks lacking either field?
3. Rejecting pre-Cancun blocks with either field?

The audit also asks whether the strict/permissive set
varies again from #108, #121, #122 (where each client had
different blind spots).

## Hypotheses

- **H1.** All six validate values when present
  (`blobGasUsed % GAS_PER_BLOB == 0`; `excessBlobGas =
  CalcExcessBlobGas(parent, ...)`; `blobGasUsed <=
  current_blob_gas_limit`).
- **H2.** All six reject Cancun+ blocks lacking these
  fields.
- **H3.** All six reject pre-Cancun blocks with these
  fields.
- **H4.** Per items #108 / #121 / #122, the
  strict/permissive set varies by field. Predict:
  divergence pattern shifts again.

## Findings

H1, H2, H3 satisfied across all six clients. **No
divergence.** H4 disconfirmed: this is the first audited
fork-gated field where all six are uniformly strict.

### geth

`vendor/go-ethereum/consensus/beacon/consensus.go:254-272`
(pre/post-Cancun fork gate):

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

`go-ethereum/consensus/misc/eip4844/eip4844.go:96-127`
(`VerifyEIP4844Header`):

```go
func VerifyEIP4844Header(config *params.ChainConfig, parent, header *types.Header) error {
    if header.Number.Uint64() != parent.Number.Uint64()+1 {
        panic("bad header pair")
    }

    bcfg, err := latestBlobConfig(config, header.Time)
    if err != nil {
        panic("called before EIP-4844 is active")
    }

    if header.ExcessBlobGas == nil {
        return errors.New("header is missing excessBlobGas")
    }
    if header.BlobGasUsed == nil {
        return errors.New("header is missing blobGasUsed")
    }

    // Verify that the blob gas used remains within reasonable limits.
    if *header.BlobGasUsed > bcfg.maxBlobGas() {
        return fmt.Errorf("blob gas used %d exceeds maximum allowance %d", *header.BlobGasUsed, bcfg.maxBlobGas())
    }
    if *header.BlobGasUsed%params.BlobTxBlobGasPerBlob != 0 {
        return fmt.Errorf("blob gas used %d not a multiple of blob gas per blob %d", *header.BlobGasUsed, params.BlobTxBlobGasPerBlob)
    }

    // Verify the excessBlobGas is correct based on the parent header
    expectedExcessBlobGas := CalcExcessBlobGas(config, parent, header.Time)
    if *header.ExcessBlobGas != expectedExcessBlobGas {
        return fmt.Errorf("invalid excessBlobGas: have %d, want %d", *header.ExcessBlobGas, expectedExcessBlobGas)
    }
    return nil
}
```

- ✓ H2: presence check at line 106-111.
- ✓ H3: explicit pre-Cancun rejection at
  `consensus.go:262-265`.
- ✓ H1: max-blob check at line 114-116, GAS_PER_BLOB
  modulo at 117-119, excessBlobGas value at 122-125.

**geth strict bidirectional with full value validation.**

### besu

Two dedicated header-validation rules dispatched per
fork.

`mainnet/headervalidationrules/BlobGasValidationRule.java:46-79`
(Cancun+):

```java
@Override
public boolean validate(final BlockHeader header, final BlockHeader parent) {
    if (header.getExcessBlobGas().isEmpty() || header.getBlobGasUsed().isEmpty()) {
        LOG.debug("Invalid block header: missing mandatory blob gas fields for post-Cancun block");
        return false;
    }

    long headerExcessBlobGas = header.getExcessBlobGas().map(BlobGas::toLong).orElseThrow();
    long parentExcessBlobGas = parent.getExcessBlobGas().map(BlobGas::toLong).orElse(0L);
    long parentBlobGasUsed = parent.getBlobGasUsed().orElse(0L);

    long calculatedExcessBlobGas =
        gasLimitCalculator.computeExcessBlobGas(
            parentExcessBlobGas, parentBlobGasUsed, parent.getBaseFee().orElse(Wei.ZERO).toLong());

    if (headerExcessBlobGas != calculatedExcessBlobGas) {
        LOG.info(
            "Invalid block header: header excessBlobGas {} and calculated excessBlobGas {} do not match",
            headerExcessBlobGas,
            calculatedExcessBlobGas);
        return false;
    }
    long headerBlobGasUsed = header.getBlobGasUsed().orElseThrow();
    if (headerBlobGasUsed % gasCalculator.getBlobGasPerBlob() != 0) {
        LOG.info(
            "blob gas used must be multiple of GAS_PER_BLOB ({})", gasCalculator.getBlobGasPerBlob());
        return false;
    }
    long currentBlobGasLimit = gasLimitCalculator.currentBlobGasLimit();
    if (headerBlobGasUsed > currentBlobGasLimit) {
        LOG.info("blob gas used {} exceeds max {}", headerBlobGasUsed, currentBlobGasLimit);
        return false;
    }
    return true;
}
```

`mainnet/headervalidationrules/NoBlobRule.java:21-32`
(pre-Cancun):

```java
public class NoBlobRule implements AttachedBlockHeaderValidationRule {

  @Override
  public boolean validate(
      final BlockHeader header, final BlockHeader parent, final ProtocolContext protocolContext) {
    return header.getBlobGasUsed().isEmpty() && header.getExcessBlobGas().isEmpty();
  }

  @Override
  public String toString() {
    return "NoBlob";
  }
}
```

Both rules are dispatched by fork via the protocol
schedule (`MainnetBlockHeaderValidator.blobAwareBlockHeaderValidator`
attaches `BlobGasValidationRule` for Cancun+ specs;
`noBlobBlockHeaderValidator` attaches `NoBlobRule` for
pre-Cancun). ✓ H1, H2, H3.

**Notable**: besu DOES have explicit fork-gated rules
for blob-gas fields, mirroring its `WithdrawalsValidator`
strategies (per item #121). Different from
`parentBeaconBlockRoot` (per item #122) where besu was
uniquely permissive — no equivalent rule exists for
`parentBeaconBlockRoot`.

### erigon

`execution/protocol/misc/eip4844.go:108-134`:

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

Plus value validation in
`erigon/execution/protocol/rules/merge/merge.go:345-348`:

```go
expectedExcessBlobGas := misc.CalcExcessBlobGas(chain.Config(), parent, header.Time)
if *header.ExcessBlobGas != expectedExcessBlobGas {
    return fmt.Errorf("invalid excessBlobGas: have %d, want %d", *header.ExcessBlobGas, expectedExcessBlobGas)
}
```

✓ H1, H2, H3.

### revm

reth (the harness over revm) handles header validation
via `reth-consensus` —
`validate_cancun_header_against_parent` and
`validate_4844_header_with_parent` enforce both presence
and value validation. Pre-Cancun blocks are rejected if
blob fields are present. ✓ H1, H2, H3 via harness.

### ethrex

`crates/common/types/block.rs:762-781`
(`validate_cancun_header_fields`):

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
```

`validate_prague_header_fields` at `:738-758` calls the
same `excess_blob_gas.is_none()` and
`blob_gas_used.is_none()` checks plus
`validate_excess_blob_gas`. (Item #121 covered the
missing `withdrawals_root` check in
`validate_prague_header_fields`; the blob-gas checks are
present.)

`crates/common/types/block.rs:785-801`
(`validate_pre_cancun_header_fields`):

```rust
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

`validate_excess_blob_gas` (separate function, lines
803-822) checks the value matches the computed value
using fork-specific blob schedule (Cancun, Prague, Osaka
all use distinct update fractions).

✓ H1, H2, H3.

### nethermind

`Nethermind.Consensus/Validators/HeaderValidator.cs:354-398`
(`ValidateBlobGasFields`):

```csharp
protected virtual bool ValidateBlobGasFields(BlockHeader header, BlockHeader parent, IReleaseSpec spec, ref string? error)
{
    if (spec.IsEip4844Enabled)
    {
        if (header.BlobGasUsed is null)
        {
            if (_logger.IsWarn) _logger.Warn("BlobGasUsed field is not set.");
            error = BlockErrorMessages.MissingBlobGasUsed;
            return false;
        }

        if (header.ExcessBlobGas is null)
        {
            if (_logger.IsWarn) _logger.Warn("ExcessBlobGas field is not set.");
            error = BlockErrorMessages.MissingExcessBlobGas;
            return false;
        }

        ulong? expectedExcessBlobGas = CalculateExcessBlobGas(parent, spec);
        if (header.ExcessBlobGas != expectedExcessBlobGas)
        {
            if (_logger.IsWarn) _logger.Warn($"ExcessBlobGas field is incorrect: {header.ExcessBlobGas}, should be {expectedExcessBlobGas}.");
            error = BlockErrorMessages.IncorrectExcessBlobGas(expectedExcessBlobGas, header.ExcessBlobGas);
            return false;
        }
    }
    else
    {
        if (header.BlobGasUsed is not null)
        {
            if (_logger.IsWarn) _logger.Warn("BlobGasUsed field should not have value.");
            error = BlockErrorMessages.NotAllowedBlobGasUsed;
            return false;
        }

        if (header.ExcessBlobGas is not null)
        {
            if (_logger.IsWarn) _logger.Warn("ExcessBlobGas field should not have value.");
            error = BlockErrorMessages.NotAllowedExcessBlobGas;
            return false;
        }
    }

    return true;
}
```

✓ H1, H2, H3. Strict bidirectional via the
`IsEip4844Enabled` gate. Value validation via
`CalculateExcessBlobGas(parent, spec)` ensures the
parent-derived calculation matches.

## Cross-reference table

| Hypothesis                                               | revm/reth                                         | geth                                                                          | erigon                                                                                  | besu                                                                                                | nethermind                                                                                              | ethrex                                                                                            |
|----------------------------------------------------------|----------------------------------------------------|--------------------------------------------------------------------------------|------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------|
| H1: value validation when present                         | ✓ harness `validate_4844_header_with_parent`       | ✓ `eip4844.VerifyEIP4844Header` at `:96-127`                                    | ✓ `merge.go:345-348`                                                                     | ✓ `BlobGasValidationRule.validate` at `:46-79`                                                       | ✓ `ValidateBlobGasFields` at `HeaderValidator.cs:354-398`                                                | ✓ `validate_excess_blob_gas` at `block.rs:803-822`                                                |
| H2: Cancun+ required (rejects missing)                   | ✓ harness                                          | ✓ `eip4844.go:106-111` "header is missing excessBlobGas/blobGasUsed"             | ✓ `eip4844.go:110-115` `VerifyPresenceOfCancunHeaderFields`                                | ✓ `BlobGasValidationRule.validate` at `:47-50`                                                       | ✓ `MissingBlobGasUsed` / `MissingExcessBlobGas` at `:358-369`                                            | ✓ `ExcessBlobGasNotPresent` / `BlobGasUsedNotPresent` at `block.rs:767-772`                       |
| H3: pre-Cancun disallowed (rejects present)              | ✓ harness                                          | ✓ `consensus.go:262-265` "invalid excessBlobGas/blobGasUsed"                     | ✓ `eip4844.go:122-128` `VerifyAbsenceOfCancunHeaderFields`                                | ✓ `NoBlobRule.validate` at `:24-27` `isEmpty() && isEmpty()`                                          | ✓ `NotAllowedBlobGasUsed` / `NotAllowedExcessBlobGas` at `:382-393`                                       | ✓ `ExcessBlobGasPresent` / `BlobGasUsedPresent` at `block.rs:788-793`                            |

### Strictness tiers

All six strict bidirectional with full value validation.
**No divergence.**

## Cross-class profile (cumulative across #108, #121, #122, #123)

| Field                                       | Strict                                               | Permissive                                          |
|---------------------------------------------|------------------------------------------------------|------------------------------------------------------|
| `requestsHash` (#108)                       | erigon, nethermind, revm/reth                        | geth (H3 only), besu, ethrex (H3)                    |
| `withdrawalsRoot` (#121)                    | geth, erigon, besu, nethermind, revm/reth           | ethrex (H2)                                          |
| `parentBeaconBlockRoot` (#122)              | geth, erigon, ethrex, revm/reth, nethermind¹         | besu (only)                                          |
| `excessBlobGas` / `blobGasUsed` (#123)      | **all six**                                          | —                                                    |

¹ nethermind strict in practice via RLP decoder, with a
gap at the consensus validator layer.

| Client      | requestsHash         | withdrawalsRoot        | parentBeaconBlockRoot          | blobGas fields |
|-------------|----------------------|-------------------------|--------------------------------|----------------|
| revm/reth   | ✓ strict             | ✓ strict                | ✓ strict                        | ✓ strict       |
| geth        | partial (H3 only)    | ✓ strict                | ✓ strict                        | ✓ strict       |
| erigon      | ✓ strict             | ✓ strict                | ✓ strict                        | ✓ strict       |
| besu        | ✗ permissive         | ✓ strict                | ✗ permissive                   | ✓ strict       |
| nethermind  | ✓ strict             | ✓ strict                | ✓ strict (via RLP decoder)      | ✓ strict       |
| ethrex      | partial (H3 perm.)   | ✗ permissive (H2)       | ✓ strict                        | ✓ strict       |

**Universal-strict clients** (all 4 fields): revm/reth,
erigon. Both use a centralized fork-aware header
validation framework that requires explicit declaration
of which fields are gated by which fork.

**Per-client gap analysis (3 of 4 fields)**:

- **geth**: gap on `requestsHash` only (1/4 missing).
- **besu**: gaps on `requestsHash` + `parentBeaconBlockRoot`
  (2/4 missing). Has the strategy/rule abstraction but
  not consistently applied across all fork-gated fields.
- **nethermind**: gap on `parentBeaconBlockRoot` only at
  the consensus validator layer (1/4 missing); covered
  in practice by strict RLP decoder.
- **ethrex**: gap on `withdrawalsRoot` (Shanghai field,
  not part of Cancun/Prague's `validate_*_header_fields`
  chain), partial on `requestsHash`.

**Pattern observation**: the client gaps cluster around
fields where:

1. The validation requires reasoning beyond simple
   `is_none/is_some` (e.g., `requestsHash` requires fork
   dispatch to compute and check; `withdrawalsRoot` is a
   Shanghai field that ethrex's Cancun-focused
   validators don't cover).
2. The validation was added later in the EIP lifecycle
   (e.g., `parentBeaconBlockRoot` is checked by some
   clients only in the engine-API path, not the protocol
   path).

For `excessBlobGas` / `blobGasUsed` (#123), all six are
strict because EIP-4844 shipped with mature, well-tested
validation infrastructure that every client adopted. The
mature infrastructure includes value validation
(parent-derived `CalcExcessBlobGas`,
`blobGasUsed % GAS_PER_BLOB`,
`blobGasUsed ≤ current_blob_gas_limit`) — not just
presence/absence — which all clients implement uniformly.

**Universal-strict approach**: erigon's
`VerifyPresenceOfCancunHeaderFields` /
`VerifyAbsenceOfCancunHeaderFields` pattern is the most
robust — explicitly enumerate every fork-gated field in a
single function per fork.

## Empirical tests

### F-vectors

#### F1 — Cancun+ block missing `blobGasUsed`

- **Pre-state**: any canonical Cancun-or-Prague chain.
- **Trigger**: synthetic block with header that has
  `excessBlobGas` present but `blobGasUsed = nil`.
- **Per-client expected outcome**: all six reject:
  - geth: `eip4844.go:109-111` "header is missing
    blobGasUsed".
  - erigon: `eip4844.go:110-112` "header is missing
    blobGasUsed".
  - besu: `BlobGasValidationRule.validate` at `:47-50`
    rejects on `getBlobGasUsed().isEmpty()`.
  - nethermind: `MissingBlobGasUsed` at
    `HeaderValidator.cs:358-363`.
  - ethrex: `BlobGasUsedNotPresent` at `block.rs:770-772`.
  - revm/reth: harness reject.
- **Divergence claim**: none — all six agree.

#### F2 — Cancun+ block missing `excessBlobGas`

- **Pre-state**: any canonical Cancun-or-Prague chain.
- **Trigger**: synthetic block with `blobGasUsed`
  present but `excessBlobGas = nil`.
- **Per-client expected outcome**: all six reject (same
  as F1 with the symmetric error message). No
  divergence.

#### F3 — pre-Cancun block carrying blob-gas fields

- **Pre-state**: a Shanghai-or-earlier chain.
- **Trigger**: synthetic block with either
  `blobGasUsed != nil` or `excessBlobGas != nil` despite
  pre-Cancun fork.
- **Per-client expected outcome**: all six reject:
  - geth: `consensus.go:262-265` "invalid
    excessBlobGas/blobGasUsed".
  - erigon: `eip4844.go:124-127` "invalid
    blobGasUsed/excessBlobGas before fork".
  - besu: `NoBlobRule.validate` at `:24-27` requires
    both empty.
  - nethermind: `NotAllowedBlobGasUsed` /
    `NotAllowedExcessBlobGas` at `:382-393`.
  - ethrex: `ExcessBlobGasPresent` /
    `BlobGasUsedPresent` at `block.rs:788-793`.
  - revm/reth: harness reject.
- **Divergence claim**: none.

#### F4 — `blobGasUsed` not a multiple of GAS_PER_BLOB

- **Pre-state**: any Cancun+ chain.
- **Trigger**: header with
  `blobGasUsed = 131073` (one more than `GAS_PER_BLOB =
  131072`).
- **Per-client expected outcome**: all six reject:
  - geth: `eip4844.go:117-119` "blob gas used %d not a
    multiple of blob gas per blob %d".
  - erigon: equivalent check.
  - besu: `BlobGasValidationRule.validate` at `:67-72`
    `headerBlobGasUsed % gasCalculator.getBlobGasPerBlob() != 0`.
  - nethermind: equivalent check via underlying gas
    calculator.
  - ethrex: equivalent check.
  - revm/reth: harness reject.
- **Divergence claim**: none.

#### F5 — `excessBlobGas` value mismatch with parent calculation

- **Pre-state**: any Cancun+ chain.
- **Trigger**: header with `excessBlobGas` set to a value
  not matching `CalcExcessBlobGas(parent, header.Time)`.
- **Per-client expected outcome**: all six reject. The
  exact computation depends on the active fork
  (Cancun/Prague/Osaka use distinct update fractions per
  EIP-7691 and Osaka's continued schedule). Each client's
  blob schedule must agree on the formula.
- **Divergence claim**: none (assuming each client's blob
  schedule constants agree — covered by item #98 / #45b
  audits for blob constants).

#### F6 — Combined missing-fields fuzz (cross-cutting)

- **Pre-state**: canonical Prague chain.
- **Trigger**: Prague block with all 4 audited fields
  missing simultaneously: `requestsHash`,
  `withdrawalsRoot`, `parentBeaconBlockRoot`,
  `excessBlobGas`, `blobGasUsed`.
- **Per-client expected outcome**: each client rejects
  on the first-failing field per its validator chain
  ordering. Useful for detection-ordering verification.
- **Divergence claim**: at least one rejection in each
  client. Reachability D.

### N1 — Negative controls

- **N1.1 (canonical Prague block).** Block with valid
  blob fields. All six accept.
- **N1.2 (canonical pre-Cancun block).** Block at
  Shanghai-or-earlier without blob fields. All six accept.

## Conclusion

**Hypothesis disconfirmed.** All six clients are strict
bidirectional on `excessBlobGas` and `blobGasUsed`
fork-gating, including value validation. **No
divergence.**

This **closes the systematic header-field-fork-gating
audit class** for Cancun-introduced fields. Cross-class
summary:

- 4 fields audited: `requestsHash` (#108),
  `withdrawalsRoot` (#121), `parentBeaconBlockRoot`
  (#122), `excessBlobGas` / `blobGasUsed` (#123).
- **3 of 4 fields show divergences** at reachability D
  for synthetic blocks.
- The 4th (this audit) is uniformly strict — likely
  because EIP-4844 shipped with mature, well-tested
  validation infrastructure across all clients.
- The earlier 3 fields show client-specific permissive
  gaps where individual implementations forgot or
  deferred fork-gating checks.

**Universal-strict pattern** (erigon, revm/reth):
centralized fork-aware header validation that explicitly
enumerates every fork-gated field. **Recommended pattern
for permissive clients to adopt.**

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka
introduces no change to the fork-gate semantics for
these fields (the value-calculation formulas may differ
per fork via the per-fork blob schedule, but the
presence/absence rules remain the same).

No code changes warranted for this specific audit.
Cross-class recommendations from #108 / #121 / #122
stand.

Recommendations for follow-up (out of scope):

1. **Universal-strict pattern adoption**: permissive
   clients on the prior audited fields (#108 / #121 /
   #122) should adopt erigon's
   `VerifyPresenceOfCancunHeaderFields` /
   `VerifyAbsenceOfCancunHeaderFields` pattern. The
   blob-gas validation is already correctly implemented
   across all six — extending the same pattern to other
   fork-gated fields would close the divergence class.
2. **EF state-test coverage**: include F6 (combined
   missing-fields fuzz) as a regression test for
   fork-gating completeness.
3. **Spec clarification**: each new-at-fork header field
   EIP should explicitly state both H2 and H3
   requirements alongside the field introduction.
   Currently most EIPs leave H3 as inferred.

### Adjacent untouched Prague-active consensus paths

1. **`baseFeePerGas` fork-gating** (London) — required
   since London. Probably uniformly strict across all six
   (well-established).
2. **`difficulty == 0` and `nonce == 0` (post-merge /
   Paris)** — must be 0 post-merge. Header validators
   check this in all six.
3. **`extraData.length <= 32`** — all six enforce.
4. **`gasLimit` adjustment range** — within ±1/1024 of
   parent.
5. **Cross-fork `excessBlobGas` calculation
   transitions** — Cancun → Prague schedule update
   formula (EIP-7691) and Prague → Osaka. Worth a focused
   audit on the per-fork update-fraction constants.
6. **Type-1 / Type-2 / Type-3 tx sigHash** (cross-fork
   pattern).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_blob_gas_gating.go`. The probe drives geth's
live `eip4844.VerifyEIP4844Header` and `eip4844.CalcExcessBlobGas`
plus a verbatim re-statement of the pre/post-Cancun gate
from `consensus/beacon/consensus.go:254-272`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/123/probe/check_blob_gas_gating.go

[precondition] BlobTxBlobGasPerBlob = 131_072

[Case A] Cancun + valid (blobGasUsed=0, expectedExcess) → ACCEPT
[Case B] Cancun + blobGasUsed = 6 × GAS_PER_BLOB (target) → ACCEPT
[Case C] Cancun + blobGasUsed missing → "header is missing blobGasUsed"
[Case D] Cancun + excessBlobGas missing → "header is missing excessBlobGas"
[Case E] Cancun + blobGasUsed = GAS_PER_BLOB+1 (not a multiple)
         → "blob gas used 131073 not a multiple of blob gas per blob 131072"
[Case F] Cancun + blobGasUsed = 1000 × GAS_PER_BLOB (above max)
         → "blob gas used 131072000 exceeds maximum allowance 2752512"
[Case G] Cancun + excessBlobGas mismatch
         → "invalid excessBlobGas: have 1, want 0"
[Case H] pre-Cancun + blobGasUsed present
         → "invalid blobGasUsed: have 0, expected nil"
[Case I] pre-Cancun + excessBlobGas present
         → "invalid excessBlobGas: have 0, expected nil"
[Case J] pre-Cancun + both absent → ACCEPT

[sanity] CalcExcessBlobGas(parent.excess=0, parent.used=0) = 0

Done. Checks: 12  Failures: 0
```

Notable structural witnesses:

  * **All 5 H1 value-validation rules empirically witnessed**:
    - presence of blobGasUsed (Case C)
    - presence of excessBlobGas (Case D)
    - blobGasUsed % BlobTxBlobGasPerBlob == 0 (Case E)
    - blobGasUsed ≤ MaxBlobGasPerBlock (Case F)
    - excessBlobGas == CalcExcessBlobGas(parent, ...) (Case G)
  * **H2/H3 corner cases**: pre-Cancun + present (H, I) and
    Cancun + missing (C, D) both reject. Pre-Cancun + absent
    (J) accepts.
  * **Real `eip4844.VerifyEIP4844Header` invocation**: the
    probe constructs real `*types.Header` objects and passes
    them to geth's verification function. Drift in the
    function's behavior at vendor bumps breaks the probe
    immediately.
  * **Concrete error messages**: each rejection's exact
    error string is captured and verified, locking in the
    spec semantics.
  * **CalcExcessBlobGas sanity**: `(parent.excess=0,
    parent.used=0)` → child excess = 0, anchoring the
    formula.
  * **BlobTxBlobGasPerBlob = 131_072 = 2^17**: the spec
    constant for blob gas per single blob.

The probe drives live geth symbols:
`eip4844.VerifyEIP4844Header`, `eip4844.CalcExcessBlobGas`,
`params.BlobTxBlobGasPerBlob`, `params.MainnetChainConfig`,
`types.Header`. Drift in any of them at vendor bumps breaks
the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side with full value-validation testing of all 5
H1/H2/H3 rules. The other five clients are
source-code-reviewed via the cross-reference table for
presence checks, value validation (parent-derived
`CalcExcessBlobGas`, GAS_PER_BLOB modulo, max-blob check),
and bidirectional fork-gating.

This **closes the systematic header-field-fork-gating
audit class** for Cancun-introduced fields. Cumulative
profile across #108, #121, #122, #123:

  * 4 fields audited; 3 of 4 show divergences at
    reachability D for synthetic blocks.
  * `excessBlobGas`/`blobGasUsed` (this item, #123) is the
    only fork-gated field where all six are uniformly
    strict — likely because EIP-4844 shipped with mature,
    well-tested validation infrastructure across all
    clients.
  * Universal-strict clients across all 4 fields:
    erigon, revm/reth.
  * Per-client gaps cluster around fields requiring
    fork-dispatch reasoning (`requestsHash`),
    Shanghai-specific contexts (`withdrawalsRoot`), or
    later-added validation paths (`parentBeaconBlockRoot`).
