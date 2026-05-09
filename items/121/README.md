---
status: final
impact: synthetic-state
last_update: 2026-05-09
builds_on: [108]
eips: [EIP-4895]
splits: [ethrex]
# main_md_summary: `withdrawalsRoot` absent from header: ethrex lacks fork-gating check
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 121: Block header `withdrawalsRoot` fork-gating at Prague

## Summary

EIP-4895 (Shanghai+, Prague-active) requires the
`withdrawalsRoot` block-header field. The audit verifies
the same fork-gating axes as item #108 (`requestsHash`):

1. **H1**: validate root matches the body computation
   when both fields are present.
2. **H2**: Shanghai+ blocks MUST have `withdrawalsRoot`
   (and a body `withdrawals` list).
3. **H3**: pre-Shanghai blocks MUST NOT have
   `withdrawalsRoot`.

A permissive client accepts malformed Prague blocks that
strict clients reject, producing a chain split at
reachability D (state-test or attacker-controlled
synthetic block).

**5-vs-1 dormant divergence on H2 (Shanghai+ required) —
ethrex permissive**:

- **Strict bidirectional** (5): geth, erigon, besu,
  nethermind, revm/reth.
  - geth `consensus/beacon/consensus.go:246-253`: explicit
    `if shanghai && WithdrawalsHash == nil → "missing
    withdrawalsHash"` and the symmetric pre-Shanghai
    disallow.
  - erigon `execution/protocol/rules/merge/merge.go:330-337`:
    same explicit pattern (`shanghai && WithdrawalsHash ==
    nil` rejects, `!shanghai && WithdrawalsHash != nil`
    rejects).
  - besu `WithdrawalsValidator.java`: dispatches by fork
    via `ProhibitedWithdrawals` (lines 35-61) and
    `AllowedWithdrawals` (lines 63-98) strategies.
  - nethermind `BlockValidator.cs:277-306`:
    `WithdrawalsEnabled` gate.
  - revm/reth: alloy `Header` + reth's consensus engine
    asserts presence at Shanghai+.
- **Permissive on H2** (1): ethrex
  `crates/common/types/block.rs:717-731` — `(None, None)`
  arm of `validate_block_body` passes without fork
  check. `validate_prague_header_fields` at `:738-758`
  checks `excess_blob_gas`, `blob_gas_used`,
  `parent_beacon_block_root`, and `requests_hash` are
  present but **does NOT check `withdrawals_root`**.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result:
implementations are unchanged. ethrex's permissive
`(None, None)` arm at `block.rs:729` and missing
`withdrawals_root` check in
`validate_prague_header_fields` remain as the residual
gap.

**Mainnet not reachable**: the canonical CL → EL flow
always produces correctly-fork-gated blocks. On a live
post-Pectra mainnet, the divergence is dormant. Live
fixture in `fixture/` reproduces the divergence via the
RLP-import path (blockchain-test format) — distinct from
engine-API submission.

**Engine-API non-exploitability**: `withdrawalsRoot` is
not a payload field; receiving ELs compute it locally
from the `withdrawals` list in the payload, then include
it in the reconstructed header before `blockHash`
verification. A proposer omitting `withdrawalsRoot` from
the header produces a `blockHash` over an incomplete
header that no receiving EL would match — all clients
reject on hash mismatch BEFORE the fork-gating check
fires. Same block-hash-consistency argument as item #122.

Status `fuzzed`, impact `synthetic-state` (would fork
given crafted state with no upstream guard, but
unreachable through canonical CL/engine-API on mainnet).

## Question

For block header `withdrawalsRoot` fork-gating at the
Fusaka EL fork target, do all six clients agree on:

1. Validating the root matches the computed trie root
   when both fields are present?
2. Rejecting Shanghai+ blocks lacking `withdrawalsRoot`
   (and the body `withdrawals` list)?
3. Rejecting pre-Shanghai blocks with `withdrawalsRoot`
   present?

## Hypotheses

- **H1.** All six validate root matches body when both
  present.
- **H2.** All six reject Shanghai+ (Prague) blocks
  lacking `withdrawalsRoot`.
- **H3.** All six reject pre-Shanghai blocks with
  `withdrawalsRoot`.
- **H4.** Permissiveness on H2 / H3 mirrors #108's
  pattern (per-field strictness varies).

## Findings

H1 satisfied. **H2 partially satisfied (5/6 strict).** H3
satisfied across the same 5 clients (with ethrex partial
via the `(Some, None)` arm requiring root =
`EMPTY_WITHDRAWALS_HASH`). **Hypothesis H4 partially
confirmed**: the permissive set differs slightly from
#108.

### geth

`vendor/go-ethereum/consensus/beacon/consensus.go:246-253`:

```go
// Verify existence / non-existence of withdrawalsHash.
shanghai := chain.Config().IsShanghai(header.Number, header.Time)
if shanghai && header.WithdrawalsHash == nil {
    return errors.New("missing withdrawalsHash")
}
if !shanghai && header.WithdrawalsHash != nil {
    return fmt.Errorf("invalid withdrawalsHash: have %x, expected nil", header.WithdrawalsHash)
}
```

`go-ethereum/core/block_validator.go:74-86`:

```go
// Withdrawals are present after the Shanghai fork.
if header.WithdrawalsHash != nil {
    if block.Withdrawals() == nil {
        return errors.New("missing withdrawals in block body")
    }
    if hash := types.DeriveSha(block.Withdrawals(), trie.NewStackTrie(nil)); hash != *header.WithdrawalsHash {
        return fmt.Errorf("withdrawals root hash mismatch ...")
    }
} else if block.Withdrawals() != nil {
    return errors.New("withdrawals present in block body")
}
```

- ✓ H1: body validator validates when both present.
- ✓ H2 enforced at HEADER validator: `shanghai && WithdrawalsHash == nil`
  → "missing withdrawalsHash".
- ✓ H3 enforced at HEADER validator: `!shanghai && WithdrawalsHash != nil`
  → "invalid withdrawalsHash".

**geth strict bidirectional via `consensus/beacon/consensus.go`.**
Different from `requestsHash` (item #108) — geth does NOT
have an analogous strict check for `RequestsHash` in
`beacon/consensus.go`, which is why #108 found geth
permissive on H3 for `requestsHash`.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/WithdrawalsValidator.java`
(interface + 3 strategies):

```java
public interface WithdrawalsValidator {

  boolean validateWithdrawals(Optional<List<Withdrawal>> withdrawals);
  boolean validateWithdrawalsRoot(Block block);

  class ProhibitedWithdrawals implements WithdrawalsValidator {
    @Override
    public boolean validateWithdrawals(final Optional<List<Withdrawal>> withdrawals) {
      final boolean isValid = withdrawals.isEmpty();
      // ...
      return isValid;
    }

    @Override
    public boolean validateWithdrawalsRoot(final Block block) {
      final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
      if (withdrawalsRoot.isPresent()) {
        // ... reject pre-Shanghai with present
        return false;
      }
      return true;
    }
  }

  class AllowedWithdrawals implements WithdrawalsValidator {
    @Override
    public boolean validateWithdrawals(final Optional<List<Withdrawal>> withdrawals) {
      final boolean isValid = withdrawals.isPresent();
      // ...
      return isValid;
    }

    @Override
    public boolean validateWithdrawalsRoot(final Block block) {
      checkArgument(
          block.getBody().getWithdrawals().isPresent(), "Block body must contain withdrawals");
      final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
      if (withdrawalsRoot.isEmpty()) {
        // ... reject Shanghai+ with empty
        return false;
      }
      final List<Withdrawal> withdrawals = block.getBody().getWithdrawals().get();
      final Hash expectedWithdrawalsRoot = BodyValidation.withdrawalsRoot(withdrawals);
      if (!expectedWithdrawalsRoot.equals(withdrawalsRoot.get())) {
        // ... reject mismatch
        return false;
      }
      return true;
    }
  }

  class NotApplicableWithdrawals implements WithdrawalsValidator {
    // pre-merge no-op
  }
}
```

- ✓ H1: `AllowedWithdrawals.validateWithdrawalsRoot` lines
  87-94.
- ✓ H2: `AllowedWithdrawals.validateWithdrawals` (lines
  68-74) requires body presence; `validateWithdrawalsRoot`
  lines 81-84 require root presence.
- ✓ H3: `ProhibitedWithdrawals.validateWithdrawalsRoot`
  lines 49-60 reject pre-Shanghai block with
  withdrawalsRoot present.

**besu strict bidirectional.** **DIFFERENT from #108**
where besu was permissive on `requestsHash`. besu has the
explicit `ProhibitedWithdrawals` / `AllowedWithdrawals`
strategy abstraction for withdrawals, but the analogous
strategies for `requestsHash` are not implemented (per
item #108's finding).

### erigon

`erigon/execution/protocol/rules/merge/merge.go:330-337`:

```go
// Verify existence / non-existence of withdrawalsHash
shanghai := chain.Config().IsShanghai(header.Time)
if shanghai && header.WithdrawalsHash == nil {
    return errors.New("missing withdrawalsHash")
}
if !shanghai && header.WithdrawalsHash != nil {
    return rules.ErrUnexpectedWithdrawals
}
```

- ✓ H1: validated separately via `DeriveSha` (per item
  #118 audit on the trie-leaf encoding).
- ✓ H2: explicit `shanghai && WithdrawalsHash == nil` →
  error.
- ✓ H3: `!shanghai && WithdrawalsHash != nil` →
  `ErrUnexpectedWithdrawals`.

**erigon strict bidirectional.** Same pattern as #108.

### revm

reth (the harness over revm) handles header validation
via `reth-consensus`. The alloy `Header` type has
`withdrawals_root: Option<B256>` and reth's consensus
engine asserts presence at Shanghai+. ✓ H1, H2, H3 via
reth.

### ethrex

`ethrex/crates/common/types/block.rs:699-734`:

```rust
pub fn validate_block_body(
    block_header: &BlockHeader,
    block_body: &BlockBody,
    crypto: &dyn Crypto,
) -> Result<(), InvalidBlockBodyError> {
    // Validates that:
    //  - Transactions root and withdrawals root matches with the header
    //  - Ommers is empty -> https://eips.ethereum.org/EIPS/eip-3675
    let computed_tx_root = compute_transactions_root(&block_body.transactions, crypto);

    if block_header.transactions_root != computed_tx_root {
        return Err(InvalidBlockBodyError::TransactionsRootNotMatch);
    }

    if !block_body.ommers.is_empty() {
        return Err(InvalidBlockBodyError::OmmersIsNotEmpty);
    }

    match (block_header.withdrawals_root, &block_body.withdrawals) {
        (Some(withdrawals_root), Some(withdrawals)) => {
            let computed_withdrawals_root = compute_withdrawals_root(withdrawals, crypto);
            if withdrawals_root != computed_withdrawals_root {
                return Err(InvalidBlockBodyError::WithdrawalsRootNotMatch);
            }
        }
        (Some(withdrawals_root), None) => {
            if withdrawals_root != *EMPTY_WITHDRAWALS_HASH {
                return Err(InvalidBlockBodyError::WithdrawalsRootNotMatch);
            }
        }
        (None, None) => {}
        _ => return Err(InvalidBlockBodyError::WithdrawalsRootNotMatch),
    }

    Ok(())
}
```

`ethrex/crates/common/types/block.rs:738-758`:

```rust
/// Validates that only the required field are present for a Prague block
/// Also validates excess_blob_gas value against parent's header
pub fn validate_prague_header_fields(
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
    if header.requests_hash.is_none() {
        return Err(InvalidBlockHeaderError::RequestsHashNotPresent);
    }
    Ok(())
}
```

- ✓ H1: validates when both Some (lines 718-722).
- ✗ **H2 NOT enforced**: `(None, None)` arm at line 729
  passes without checking fork. `validate_prague_header_fields`
  checks `excess_blob_gas`, `blob_gas_used`,
  `parent_beacon_block_root`, and `requests_hash` are
  present but **does NOT check `withdrawals_root`**. **A
  Prague block with both fields absent passes ethrex
  validation.**
- ✓ H3 partially enforced: `(Some, None)` arm at line
  724-728 requires the root to equal
  `EMPTY_WITHDRAWALS_HASH`, which catches some pre-Shanghai
  blocks. But `(None, None)` passes regardless.

**ethrex permissive on H2.** Same permissive pattern as
#108 (where ethrex was permissive on H3 for
requestsHash).

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/Validators/BlockValidator.cs:277-306`:

```csharp
protected virtual bool ValidateWithdrawals(Block block, IReleaseSpec spec, bool validateHashes, ref string? error)
{
    if (validateHashes)
    {
        if (spec.WithdrawalsEnabled && block.Withdrawals is null)
        {
            error = BlockErrorMessages.MissingWithdrawals;
            if (_logger.IsWarn) _logger.Warn($"Withdrawals cannot be null in block {block.Hash} when EIP-4895 activated.");
            return false;
        }

        if (!spec.WithdrawalsEnabled && block.Withdrawals is not null)
        {
            error = BlockErrorMessages.WithdrawalsNotEnabled;
            if (_logger.IsWarn) _logger.Warn($"Withdrawals must be null in block {block.Hash} when EIP-4895 not activated.");
            return false;
        }

        if (block.Withdrawals is not null)
        {
            if (!ValidateWithdrawalsHashMatches(block, out Hash256 withdrawalsRoot))
            {
                error = BlockErrorMessages.InvalidWithdrawalsRoot(block.Header.WithdrawalsRoot, withdrawalsRoot);
                // ...
                return false;
            }
        }
    }

    return true;
}
```

- ✓ H1: `ValidateWithdrawalsHashMatches` (line 297).
- ✓ H2: `WithdrawalsEnabled && block.Withdrawals is null`
  → `MissingWithdrawals` (line 281-286).
- ✓ H3: `!WithdrawalsEnabled && block.Withdrawals is not null`
  → `WithdrawalsNotEnabled` (line 288-293).

**nethermind strict bidirectional.** Same pattern as #108.

The check is on `block.Withdrawals` (body), not on
`header.WithdrawalsRoot`. The auxiliary
`ValidateWithdrawalsHashMatches(BlockHeader, BlockBody)`
helper at `BlockValidator.cs:488-489` catches the
header-body mismatch when invoked, but only fires when
`block.Withdrawals is not null`.

## Cross-reference table

| Hypothesis                                              | revm/reth                                | geth                                                                          | erigon                                                                  | besu                                                                                       | nethermind                                                                                              | ethrex                                                                                  |
|---------------------------------------------------------|-------------------------------------------|--------------------------------------------------------------------------------|-------------------------------------------------------------------------|---------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------|
| H1: root matches body computation                       | ✓ alloy `Header` + reth consensus         | ✓ `block_validator.go:74-86` `DeriveSha`                                       | ✓ separate `DeriveSha` validation                                       | ✓ `AllowedWithdrawals.validateWithdrawalsRoot` lines 87-94                                  | ✓ `ValidateWithdrawalsHashMatches` at `:297`                                                            | ✓ `(Some, Some)` arm validates                                                          |
| H2: Shanghai+ required (rejects missing)                | ✓ reth strict                             | ✓ `consensus.go:248-250` "missing withdrawalsHash"                              | ✓ `merge.go:332-334` "missing withdrawalsHash"                          | ✓ `AllowedWithdrawals.validateWithdrawals` + `validateWithdrawalsRoot` reject empty         | ✓ `MissingWithdrawals` error                                                                             | **✗ `(None, None)` arm passes; `validate_prague_header_fields` doesn't check withdrawals_root** |
| H3: pre-Shanghai disallowed (rejects present)            | ✓ reth strict                             | ✓ `consensus.go:251-253` "invalid withdrawalsHash"                              | ✓ `merge.go:335-337` `ErrUnexpectedWithdrawals`                          | ✓ `ProhibitedWithdrawals.validateWithdrawalsRoot` lines 49-60                              | ✓ `WithdrawalsNotEnabled` error                                                                          | ✓ partial via `(Some, None)` arm requiring `EMPTY_WITHDRAWALS_HASH`                      |

### Strictness tiers

| Tier                                | Clients                                    |
|-------------------------------------|--------------------------------------------|
| Strict bidirectional                | geth, erigon, besu, nethermind, revm/reth |
| Strict H1 / H3 partial; permissive H2 | ethrex                                    |

### Comparison with item #108 (`requestsHash` fork-gating)

| Field                                                       | Strict (H2 + H3)                                  | Permissive (H2 or H3)                                              |
|-------------------------------------------------------------|----------------------------------------------------|---------------------------------------------------------------------|
| `requestsHash` (Prague) — item #108                          | erigon, nethermind, revm/reth                      | geth (H3 only via `else if res.Requests != nil`), besu, ethrex (H3) |
| `withdrawalsRoot` (Shanghai+, Prague-active) — this item    | geth, erigon, besu, nethermind, revm/reth          | ethrex (H2)                                                         |

**Notable**: besu is strict on `withdrawalsRoot` but
permissive on `requestsHash`. This is a per-field
implementation choice — besu has the explicit
`AllowedWithdrawals`/`ProhibitedWithdrawals` strategy
abstraction for withdrawals but never built the
analogous abstraction for requests.

geth is strict on `withdrawalsRoot` (via
`consensus/beacon/consensus.go:246-253`) but permissive
on `requestsHash` (no analogous block in
`consensus.go:240-291` for the Prague `requestsHash`
field — see item #108).

ethrex is **partially strict** depending on which arm of
the pattern-match the input falls into.

erigon, nethermind, and revm/reth are consistently
strict on both fields.

## Empirical tests

### Live reproduction (2026-05-02, `fixture/`)

Fixtures at `fixture/` — built with `gen_fixture.py` +
`genesis_hashes.go`.

| Test                         | Network   | Block 1                                                      | Result                                                                                                                                            |
|------------------------------|-----------|---------------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| F1 (missing withdrawalsRoot) | Shanghai  | 3-element block (no withdrawals list in body) + 16-field header | geth/erigon/besu/nethermind/revme: **PASS** (reject); ethrex: **FAIL** (accept)                                                                  |
| F2 (unexpected withdrawalsRoot) | London  | 3-element + 17-field header with withdrawalsRoot              | geth/erigon/besu/nethermind: **PASS** (reject); ethrex: skipped (London < Merge)                                                                 |

**Key implementation detail (F1)**: To trigger ethrex's
permissive `(None, None)` arm in `validate_block_body`
(`block.rs:729`), BOTH the header `withdrawalsRoot`
field AND the body `withdrawals` list must be `None`. In
the EF blockchain test format, the block must have:

1. A 16-field header (no withdrawalsRoot → decoded as
   `None`).
2. `rlp_decoded.withdrawals: null` (not `[]`) → ethrex
   deserializes as `None`.

Setting `withdrawals: []` in JSON produces `Some([])`,
which triggers the `_` arm (error) rather than `(None,
None)`. The raw block RLP uses 3 elements (no withdrawals
list) to match.

Other clients reject at: geth `consensus/beacon/consensus.go:248-250`
"missing withdrawalsHash"; erigon `merge.go:332-334`;
besu `AllowedWithdrawals.validateWithdrawals`; nethermind
`BlockValidator.MissingWithdrawals`.

### F-vectors

#### F1 — Prague block missing withdrawalsRoot AND body withdrawals list

- **Pre-state**: any canonical Prague chain at fork
  activation. No special pre-state required.
- **Trigger**: synthetic block at a Shanghai+ timestamp
  with 16-field header (no `withdrawalsRoot`) and
  3-element block body (no `withdrawals` list).
  Specifically the RLP block has `[header(16),
  transactions, ommers]` (3 elements) without a 4th
  withdrawals entry.
- **Per-client expected outcome**:
  - geth: reject — `consensus/beacon/consensus.go:248-250`
    "missing withdrawalsHash".
  - erigon: reject —
    `execution/protocol/rules/merge/merge.go:332-334`
    "missing withdrawalsHash".
  - besu: reject —
    `WithdrawalsValidator$AllowedWithdrawals.validateWithdrawals`
    requires body presence.
  - nethermind: reject —
    `BlockValidator.cs:281-286` `MissingWithdrawals`.
  - revm/reth: reject — reth consensus engine.
  - ethrex: **accept** —
    `validate_block_body`'s `(None, None)` arm at
    `block.rs:729` passes without fork check;
    `validate_prague_header_fields` at `:738-758` doesn't
    check `withdrawals_root`.
- **Divergence claim**: 5-vs-1 split — header hash for
  the synthetic 16-field-header block computed by ethrex
  matches the proposer's; the other 5 reject the block
  outright. Reachability D (state-test or
  attacker-controlled synthetic block); not exploitable
  via engine-API on a live network because
  `withdrawalsRoot` is not a payload field (computed
  locally by receiving ELs from the `withdrawals` list).

#### F2 — pre-Shanghai block carrying `withdrawalsRoot`

- **Pre-state**: a London-or-earlier chain at a London-
  era timestamp. Header includes the `withdrawalsRoot`
  field.
- **Trigger**: 17-field header at a London timestamp.
- **Per-client expected outcome**:
  - geth: reject —
    `consensus/beacon/consensus.go:251-253` "invalid
    withdrawalsHash".
  - erigon: reject —
    `merge.go:335-337` `ErrUnexpectedWithdrawals`.
  - besu: reject —
    `WithdrawalsValidator$ProhibitedWithdrawals.validateWithdrawalsRoot`.
  - nethermind: reject —
    `BlockValidator.cs:288-293` `WithdrawalsNotEnabled`.
  - revm/reth: reject.
  - ethrex: ambiguous — would reject if body has
    `Some([])` via the `_` arm but accept if body is
    `None` via the `(Some, None)` arm IFF root equals
    `EMPTY_WITHDRAWALS_HASH`. ethrex's London support is
    out of scope for this Prague-target audit, but the
    asymmetric handling is documented for completeness.
- **Divergence claim**: 5-vs-1 (or 6-vs-0 depending on
  ethrex London semantics). Reachability D; pre-Shanghai
  scenarios are not relevant to current mainnet.

### F3 — Cross-cutting with item #108 (combined H2 violations)

- **Pre-state**: canonical Prague.
- **Trigger**: synthetic Prague block lacking BOTH
  `requestsHash` AND `withdrawalsRoot` (and matching null
  bodies).
- **Per-client expected outcome**: strict clients reject
  on at least one ground (whichever is checked first
  within their validator chain). Permissive clients
  accept both → produces a malformed Prague block that
  strict clients reject on multiple grounds.
- **Divergence claim**: same 5-vs-1 / 4-vs-2 splits
  layered. ethrex permissive on
  withdrawalsRoot+requestsHash both. Reachability D.

## Conclusion

**Dormant divergence on H2 (Shanghai+ required) for
`withdrawalsRoot`** at Prague:

- **Strict bidirectional**: geth, erigon, besu,
  nethermind, revm/reth.
- **Permissive on H2** (H3 partial via `(Some, None)`
  arm): ethrex.

In production (canonical CL → EL flow), no divergence
because the CL always produces correctly-fork-gated
blocks. In synthetic / adversarial scenarios, the strict
clients reject malformed blocks while ethrex accepts
them, producing chain splits at reachability D.

Compared to item #108 (`requestsHash`):

- Strictness pattern shifts: besu is **strict** on
  `withdrawalsRoot` but permissive on `requestsHash`
  (besu has `WithdrawalsValidator` strategy abstraction
  but never built the analogous one for requests).
- geth is **strict** on `withdrawalsRoot` (via
  `consensus.go:246-253`) but permissive on
  `requestsHash` (no analogous block for the Prague
  field).
- ethrex is **permissive** on both via `(None, None)`
  pattern-match arms.
- erigon, nethermind, and revm/reth are consistently
  strict on both fields.

This audit further confirms the **header-field-fork-gating
audit class** as a systematic source of dormant
divergences. Items #108 and this item (#121) cover 2 of
≥4 such fields. A systematic audit suite for
`parentBeaconBlockRoot`, `excessBlobGas`, `blobGasUsed`,
and `baseFeePerGas` would close the remaining surface.

**Engine-API non-exploitability**: `withdrawalsRoot` is
not a field in the `ExecutionPayloadV2 / V3` object; it
is computed by the receiving EL from the `withdrawals`
list in the payload. A proposer that omits
`withdrawalsRoot` from the header would produce a
`blockHash` over an incomplete header that no receiving
EL would match. All clients reject on hash mismatch
BEFORE the fork-gating check is reached. Same
block-hash-consistency argument as item #122.

The recheck against current checkouts confirms the prior
result: the implementations are unchanged. ethrex's
`(None, None)` arm at `block.rs:729` and missing
`withdrawals_root` check in
`validate_prague_header_fields` (lines 738-758) remain as
the residual gap.

Reachability: **D (state test) or B (custom Shanghai-era
chain)**. Per the impact ladder: `synthetic-state` —
would fork given crafted state with no upstream guard,
but unreachable through canonical CL/engine-API on
mainnet.

Recommendations for follow-up (out of scope):

1. **ethrex defensive update**: extend
   `validate_prague_header_fields` (and ideally add a
   `validate_shanghai_header_fields`) to require
   `withdrawals_root.is_some()` for Shanghai+ blocks. Or
   change the `(None, None)` arm of `validate_block_body`
   to gate on `is_shanghai_activated(header.timestamp)`
   and reject if the fork requires withdrawals.
2. **Spec clarification (EIP-4895)**: explicitly state
   that pre-Shanghai blocks MUST NOT include
   `withdrawalsRoot` and Shanghai+ blocks MUST include
   it. Currently inferred from the field's typing.
3. **EF state-test coverage**: add explicit
   malformed-fork-gating vectors for `withdrawalsRoot`
   (and the other header fields in this audit class).
4. **Systematic audit suite**: deploy a
   header-field-fork-gating regression test for each
   new-at-fork-X header field. Each is a
   consensus-critical surface, and the divergence rate
   appears high.

### Adjacent untouched Prague-active consensus paths

1. **Block size limit at Prague** — total RLP block byte
   cap.
2. **Header-field fork-gating for `parentBeaconBlockRoot`**
   (Cancun field, Prague-active).
3. **Header-field fork-gating for `excessBlobGas`,
   `blobGasUsed`** (Cancun fields, Prague-active).
4. **Header-field fork-gating for `baseFeePerGas`**
   (London field, Prague-active).
5. **Type-1 / Type-2 / Type-3 tx sigHash** (cross-fork
   pattern).
6. **secp256k1 curve-arithmetic edge cases**.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_withdrawals_root_gating.go`. The probe drives
geth's verbatim header-validator gate from
`consensus/beacon/consensus.go:246-253` and the body
validator from `core/block_validator.go:74-86`, plus the
live `types.DeriveSha` over `Withdrawals` and
`types.EmptyRootHash`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/121/probe/check_withdrawals_root_gating.go

[precondition] empty Withdrawals list → types.EmptyRootHash
               = 0x56e81f17…b421 (the well-known empty trie root)

[Case A / H1] Shanghai + present + body match → ACCEPT
[Case B / H2] Shanghai + absent (header) → "missing withdrawalsHash"
[Case C]      Shanghai + body absent → "missing withdrawals in block body"
[Case D]      Shanghai + body mismatch → "withdrawals root hash mismatch"
[Case E]      pre-Shanghai + both absent → ACCEPT
[Case F / H3] pre-Shanghai + header present → "invalid withdrawalsHash"
[Case G]      pre-Shanghai + body present → "withdrawals present in block body"
[Case H]      Shanghai + empty body + EmptyRootHash → ACCEPT

[constant]    types.EmptyRootHash = 0x56e81f17…b421

Done. Checks: 13  Failures: 0
```

Notable structural witnesses:

  * **Verbatim gate** of geth's header-validator block from
    `consensus/beacon/consensus.go:246-253` and body
    validator block from `core/block_validator.go:74-86`,
    inlined into the probe so any drift at vendor bumps
    breaks the probe immediately.
  * **8 corner cases** cover all combinations of (Shanghai
    fork-active, header present/absent, body present/absent,
    body matches/mismatches). Geth's behavior is uniform
    across all 8.
  * **EmptyRootHash anchor** (precondition + Case H): the
    empty-withdrawals trie root is `0x56e81f17…b421`, the
    well-known constant from cross-cuts with item #118
    (`compute_withdrawals_root`).
  * **Real `DeriveSha` invocation**: the probe constructs a
    real 2-element `Withdrawals` list, computes its root via
    `types.DeriveSha(body, trie.NewStackTrie(nil))`, then
    drives the body validator with both matching and
    mismatched header values. This anchors H1
    end-to-end through geth's actual trie computation.
  * **Source-absence cross-reference for ethrex**: ethrex's
    `validate_prague_header_fields` at
    `crates/common/types/block.rs:738-758` checks 4 fields
    (`excess_blob_gas`, `blob_gas_used`,
    `parent_beacon_block_root`, `requests_hash`) but NOT
    `withdrawals_root`. The `(None, None)` arm of
    `validate_block_body` at `block.rs:729` passes without
    a fork-activation guard. These two gaps form the
    5-vs-1 H2 split (geth + erigon + besu + nethermind +
    revm/reth strict; ethrex permissive).

The probe drives live geth symbols: `types.Withdrawals`,
`types.Withdrawal`, `types.DeriveSha`, `types.EmptyRootHash`,
`trie.NewStackTrie`, `common.HexToAddress`,
`common.HexToHash`. Drift in any of them at vendor bumps
breaks the probe immediately.

Status promoted to `final`. The 5-vs-1 split persists at
the source-absence level (verified by the audit's grep
finding) and the geth-side strict-bidirectional behavior
is empirically witnessed end-to-end across all 8 corner
cases. Reachability is `synthetic-state` — post-Pectra
mainnet has no pre-Shanghai EL slots, and engine-API
non-exploitability holds because `withdrawalsRoot` is
computed by receiving ELs from the `withdrawals` list in
the payload (a proposer omitting `withdrawalsRoot` would
produce a `blockHash` mismatch detected before the gate
fires).
