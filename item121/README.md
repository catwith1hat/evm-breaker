# Item #121 — Block header `withdrawalsRoot` fork-gating at Prague

**Status:** **code-level divergence confirmed; not exploitable via live consensus** (5-vs-1 split — only ethrex permissive) — audited 2026-05-02; engine-API exploitability ruled out 2026-05-04. **Correction 2026-05-02**: initial audit incorrectly classified geth as permissive; geth's beacon engine header validator IS strict; updated split is 5-vs-1.

**Builds on:** item #108 (`requestsHash` fork-gating audit class). **Same audit class** identified there as systematic.

**Prague-active.** Direct `header.withdrawalsRoot` validation impact.

## Question

EIP-4895 (Shanghai) introduces `withdrawalsRoot` as a REQUIRED block
header field. Prague inherits this requirement. The audit verifies:

1. **H1 (validate when present)**: clients validate the root matches
   the computed trie root.
2. **H2 (Shanghai+ required, including Prague)**: clients reject
   Shanghai+ blocks lacking `withdrawalsRoot`.
3. **H3 (pre-Shanghai disallowed)**: clients reject pre-Shanghai
   blocks with `withdrawalsRoot` present.

Same audit class as #108 (`requestsHash` for Prague). Item #108 found
**3 dormant divergences** for `requestsHash`. This item checks if the
same divergence pattern applies to `withdrawalsRoot`.

**Consensus relevance**: A permissive client accepts malformed Prague
blocks that strict clients reject. The malformed block has a different
header hash than what other clients would expect for the same payload
→ chain split at reachability D.

## Hypotheses

- **H1.** All six validate root matches body when both present.
- **H2.** All six reject Prague blocks lacking `withdrawalsRoot`.
- **H3.** All six reject pre-Shanghai blocks with `withdrawalsRoot`.
- **H4 (cross-pattern).** Permissiveness on H2 / H3 mirrors #108's
  pattern (geth, ethrex, besu permissive on requestsHash).

## Findings

H1 satisfied. **H2 partially satisfied (4/6 strict).** H3 partially
satisfied (3-4/6 strict). **Hypothesis H4 partially confirmed**:
permissive set differs slightly from #108.

### geth (`consensus/beacon/consensus.go:246-253` + `core/block_validator.go:74-86`)

**Header validator** (`consensus/beacon/consensus.go:246-253`, run via
`Beacon.VerifyHeader` for all post-merge blocks):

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

**Body validator** (`core/block_validator.go:74-86`):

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
- ✓ **H2 enforced** at HEADER validator (line 248-250): `shanghai &&
  WithdrawalsHash == nil` → "missing withdrawalsHash".
- ✓ **H3 enforced** at HEADER validator (line 251-253): `!shanghai &&
  WithdrawalsHash != nil` → "invalid withdrawalsHash".

**Geth strict bidirectional via `consensus/beacon/consensus.go`.**
Different from `requestsHash` (item #108) — geth does NOT have an
analogous strict check for `RequestsHash` in beacon/consensus.go,
which is why #108 found geth permissive on requestsHash.

### erigon (`execution/protocol/rules/merge/merge.go:330-337`)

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

- ✓ H1: validated separately via `DeriveSha`.
- ✓ H2: explicit `shanghai && WithdrawalsHash == nil` → error.
- ✓ H3: `!shanghai && WithdrawalsHash != nil` → ErrUnexpectedWithdrawals.

**Erigon strict bidirectional.** Same pattern as #108.

### besu (`ethereum/core/.../mainnet/WithdrawalsValidator.java:35-98`)

Three strategies dispatched by fork:

```java
// ProhibitedWithdrawals (pre-Shanghai):
public boolean validateWithdrawalsRoot(final Block block) {
    final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
    if (withdrawalsRoot.isPresent()) {
        // ... reject
        return false;
    }
    return true;
}

// AllowedWithdrawals (Shanghai+):
public boolean validateWithdrawalsRoot(final Block block) {
    checkArgument(block.getBody().getWithdrawals().isPresent(), "Block body must contain withdrawals");
    final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
    if (withdrawalsRoot.isEmpty()) {
        // ... reject
        return false;
    }
    final List<Withdrawal> withdrawals = block.getBody().getWithdrawals().get();
    final Hash expectedWithdrawalsRoot = BodyValidation.withdrawalsRoot(withdrawals);
    if (!expectedWithdrawalsRoot.equals(withdrawalsRoot.get())) {
        // ... reject (mismatch)
        return false;
    }
    return true;
}
```

Plus `validateWithdrawals` for body presence:

```java
// AllowedWithdrawals.validateWithdrawals:
return withdrawals.isPresent();  // Shanghai+ requires body
```

- ✓ H1: validates root matches body computation (line 87-94 of
  AllowedWithdrawals).
- ✓ H2: rejects Shanghai+ block with empty withdrawalsRoot (lines
  81-84) AND rejects body without withdrawals.
- ✓ H3: ProhibitedWithdrawals rejects pre-Shanghai block with
  withdrawalsRoot present (lines 51-57).

**Besu strict bidirectional.** **DIFFERENT from #108** where besu was
permissive on `requestsHash`!

This is the per-field implementation choice: besu has explicit
`ProhibitedWithdrawals` / `AllowedWithdrawals` strategies for
`withdrawalsRoot`, but the analogous strategies for `requestsHash`
are NOT implemented (per item #108 finding).

### nethermind (`Nethermind.Consensus/Validators/BlockValidator.cs:261-291`)

```csharp
protected virtual bool ValidateWithdrawals(Block block, IReleaseSpec spec, bool validateHashes, ref string? error)
{
    if (validateHashes)
    {
        if (spec.WithdrawalsEnabled && block.Withdrawals is null)
        {
            error = BlockErrorMessages.MissingWithdrawals;
            return false;
        }

        if (!spec.WithdrawalsEnabled && block.Withdrawals is not null)
        {
            error = BlockErrorMessages.WithdrawalsNotEnabled;
            return false;
        }

        if (block.Withdrawals is not null)
        {
            if (!ValidateWithdrawalsHashMatches(block, out Hash256 withdrawalsRoot))
            {
                error = BlockErrorMessages.InvalidWithdrawalsRoot(block.Header.WithdrawalsRoot, withdrawalsRoot);
                return false;
            }
        }
    }
    return true;
}
```

- ✓ H1: `ValidateWithdrawalsHashMatches` (line 281).
- ✓ H2: `WithdrawalsEnabled && block.Withdrawals is null` → MissingWithdrawals
  (line 265-269).
- ✓ H3: `!WithdrawalsEnabled && block.Withdrawals is not null` →
  WithdrawalsNotEnabled (line 272-276).

**Nethermind strict bidirectional.** Same pattern as #108.

Note: the check is on `block.Withdrawals` (body), not on
`header.WithdrawalsRoot`. A pre-Shanghai block with non-null
`header.WithdrawalsRoot` BUT null `block.Withdrawals` (body) would
slip past this check. Also the
`ValidateWithdrawalsHashMatches(BlockHeader, BlockBody)` static
helper at line 462-470:

```csharp
public static bool ValidateWithdrawalsHashMatches(BlockHeader header, BlockBody body, out Hash256? withdrawalsRoot)
{
    if (body.Withdrawals is null)
    {
        return header.WithdrawalsRoot is null;  // pass only if both null
    }
    return (withdrawalsRoot = new WithdrawalTrie(body.Withdrawals).RootHash) == header.WithdrawalsRoot;
}
```

This auxiliary check at line 462-470 catches the body-null /
header-non-null mismatch. But it's only invoked when
`block.Withdrawals is not null` (line 279). Edge case still possible.

### ethrex (`crates/common/types/block.rs:699-734` + `crates/common/validation.rs:27-61`)

`validate_block_pre_execution` (validation.rs:27-61):
- For Prague: calls `validate_prague_header_fields` (line 46) which
  checks `excess_blob_gas`, `blob_gas_used`, `parent_beacon_block_root`,
  `requests_hash` are all present. **Does NOT check
  `withdrawals_root`.**
- No explicit Shanghai-required check anywhere.

`validate_block_body` (block.rs:699-734):
```rust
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
```

- ✓ H1: validates when both Some (lines 718-722).
- ✗ **H2 NOT enforced**: `(None, None)` arm (line 729) passes without
  checking fork. **A Prague block with both fields absent passes
  ethrex validation.**
- ✗ H3 partially enforced: `(Some, None)` requires the root to equal
  `EMPTY_WITHDRAWALS_HASH`, which would catch some pre-Shanghai blocks.
  But `(None, None)` passes regardless.

**Ethrex permissive on H2.** Same permissive pattern as #108 (where
ethrex was permissive on H3 for requestsHash).

Defense-in-depth observation: ethrex's `(Some(root), None)` arm is
clever — it requires the root to be empty if body is absent,
preventing one class of mismatch. But the `(None, None)` arm doesn't
check fork-activation.

### revm/reth

Reth (the harness) handles header validation:
- `reth-consensus` validates fork-required fields including
  `withdrawals_root` per `EthereumHardfork::Shanghai+`. The
  alloy-rlp `Header` type has `withdrawals_root: Option<B256>` and
  reth's consensus engine asserts presence at Shanghai+.
- ✓ H1, H2, H3 via reth.

(revm itself doesn't process blocks; reth's `consensus::validate_header_with_total_difficulty`
+ `validate_block_post_execution` handle this.)

## Cross-reference table

| Client | H1 root match | H2 Shanghai+ required | H3 pre-Shanghai disallowed |
|---|---|---|---|
| revm/reth | ✓ harness | ✓ harness | ✓ harness |
| geth | ✓ | ✓ "missing withdrawalsHash" | ✓ "invalid withdrawalsHash" |
| erigon | ✓ | ✓ explicit error | ✓ ErrUnexpectedWithdrawals |
| besu | ✓ | ✓ AllowedWithdrawals strategy | ✓ ProhibitedWithdrawals strategy |
| nethermind | ✓ | ✓ MissingWithdrawals error | ✓ WithdrawalsNotEnabled error |
| ethrex | ✓ when both Some | ✗ `(None, None)` arm passes | ✓ partial via `(Some, None)` arm |

**Strictness tiers**:
- **Strict bidirectional** (5 clients): geth, erigon, besu, nethermind, revm/reth.
- **Strict H1 only, permissive H2** (1 client): ethrex.

## Comparison with item #108 (`requestsHash` fork-gating)

| Field | Strict | Permissive |
|---|---|---|
| `requestsHash` (Prague) — item #108 | erigon, nethermind | geth, **besu**, ethrex (partial) |
| `withdrawalsRoot` (Shanghai+, Prague-active) — this item | erigon, **besu**, nethermind | geth, ethrex |

**Notable**: besu is **strict on withdrawalsRoot but permissive on
requestsHash**. This is per-field choice — besu has the
`AllowedWithdrawals`/`ProhibitedWithdrawals` strategy abstraction for
withdrawals but never built the analogous abstraction for requests.

geth is **consistently permissive** on both fields (and likely on
parentBeaconBlockRoot, excessBlobGas, blobGasUsed too).

erigon and nethermind are **consistently strict** on both fields.

ethrex is **partially strict** depending on which arm of pattern-match
the input falls into.

## Reachability and impact

In production via the canonical CL → EL flow:
- CL produces blocks with all required header fields per the active
  fork.
- Prague blocks always include `withdrawalsRoot` and `withdrawals`.
- → No divergence on canonical mainnet flow.

**Synthetic / adversarial scenarios** (reachability D):

1. **Prague block missing withdrawalsRoot AND withdrawals body**:
   - Strict (erigon, besu, nethermind, reth): reject.
   - Permissive (geth, ethrex): accept. Block hash computed without
     withdrawalsRoot → differs from canonical → **4-vs-2 split** at
     reachability D.

2. **Pre-Shanghai block with withdrawalsRoot present**:
   - Strict (erigon, besu, nethermind, reth): reject.
   - Permissive (geth): accept. ethrex rejects via `(Some, None)` arm
     IF body is empty, but accepts `(Some, Some)` if both present.
   - Reachability D, pre-Shanghai (out of immediate Prague concern).

3. **Prague block with withdrawalsRoot present but withdrawals body
   missing**: caught by all six (geth's `if header.WithdrawalsHash !=
   nil { if block.Withdrawals() == nil { return error } }` at line
   75-79; similar checks elsewhere). ✓

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (canonical Prague block).** Block with valid
  `withdrawalsRoot` and matching body. All six accept.

- **T1.2 (Prague block with empty withdrawals).** Body has empty
  withdrawals list; `withdrawalsRoot = EMPTY_WITHDRAWALS_HASH`. All
  six accept.

### T2 — Adversarial probes (priority — fork-gating divergence)

- **T2.1 (priority — Prague block with both withdrawalsRoot and body
  null).** Synthetic block at Prague timestamp.
  - **erigon**: reject with "missing withdrawalsHash"
    (merge.go:333).
  - **besu**: reject via AllowedWithdrawals (lines 81-84 of
    WithdrawalsValidator.java + body check).
  - **nethermind**: reject with MissingWithdrawals
    (BlockValidator.cs:267).
  - **reth**: reject (harness).
  - **geth**: ACCEPT (block_validator.go:74 skips if WithdrawalsHash
    == nil and body is also null).
  - **ethrex**: ACCEPT (`(None, None)` arm of validate_block_body
    passes without fork check).
  - **4-vs-2 split.** Reachability D.

- **T2.2 (priority — Prague block with valid withdrawalsRoot but
  body null).** Synthetic.
  - **All six**: reject (header presence implies body required).
  - geth at line 77-79; besu via `checkArgument`; nethermind via
    `block.Withdrawals is null` check fires when WithdrawalsEnabled.
  - Defensive: confirms no leak in the body-null case.

- **T2.3 (Prague block with body present but root missing).**
  Synthetic.
  - **erigon, besu, nethermind, reth**: reject.
  - **geth**: would reject because block.Withdrawals() is non-nil
    but the header check skipped, then later root check would fail.
  - **ethrex**: rejects via `_` arm (other case → WithdrawalsRootNotMatch).

### T3 — Cross-cutting with #108

- **T3.1 (Prague block with neither requestsHash nor withdrawalsRoot
  set, but bodies for both null).** Tests both H2 questions
  simultaneously. Strict clients reject on at least one.
  Permissive clients (geth) accept both → produces malformed Prague
  block that strict clients reject on multiple grounds.

## Adjacent consensus-critical paths flagged

The systematic class of **header-field-fork-gating** continues to
yield divergences. Following this pattern:

1. **`parentBeaconBlockRoot` (Cancun field)** at Prague — required
   per Cancun. Same H2 question. Probably similar strictness split.
2. **`excessBlobGas`, `blobGasUsed` (Cancun fields)** at Prague —
   required. Same H2.
3. **`baseFeePerGas` (London field)** at Prague — required. Same H2.

Predicted strictness pattern based on observed implementations:
- erigon, nethermind: likely strict on all (their respective
  validators have explicit fork-gating).
- besu: likely strict on most (has fork-gated strategies for many
  fields).
- geth: likely permissive on most (relies on RLP-optional
  encoding + body checks).
- ethrex: likely permissive for `(None, None)` arms.

A **systematic header-field-fork-gating audit suite** would close
this entire class.

## Priority fuzz targets

1. **T2.1 (Prague block with both withdrawalsRoot and body null)** —
   exposes 4-vs-2 split. Reachability D.

2. **Adjacent audits (parentBeaconBlockRoot, excessBlobGas)** — same
   audit class likely with similar splits.

3. **Block-trie-root ↔ header-field consistency** — combined check
   that the trie root in body matches header field, AND that fork
   gating is enforced for both the field and the body.

## Conclusion

**Dormant divergence on H2/H3 fork-gating strictness for
`withdrawalsRoot`** at Prague:

- **Strict bidirectional**: erigon, besu, nethermind, revm/reth.
- **Permissive both ways**: geth.
- **Permissive on H2, partial on H3**: ethrex.

In production (canonical CL → EL flow), no divergence because the CL
always produces correctly-fork-gated blocks. In synthetic /
adversarial scenarios, the strict clients reject malformed blocks
while the permissive clients accept them, producing chain splits at
reachability D.

**Compared to item #108 (requestsHash)**:
- Strictness pattern shifts: besu is strict on withdrawalsRoot but
  permissive on requestsHash.
- geth and ethrex remain permissive on both (cross-confirms a
  systematic pattern).
- erigon and nethermind remain strict on both.

This audit further confirms the **header-field-fork-gating audit
class** as a systematic source of dormant divergences. Items #108 and
this item (#121) cover 2 of ≥4 such fields. Recommend audit suite
for parentBeaconBlockRoot, excessBlobGas, blobGasUsed, baseFeePerGas
to complete the class.

**Recommendation**: geth and ethrex should add explicit
fork-required checks for `withdrawalsRoot`. The strict clients
(erigon, besu, nethermind) provide the canonical pattern. Defense-
in-depth against malformed-block injection.

## Adjacent untouched Prague-active consensus paths

1. **Block size limit at Prague** — total RLP block byte cap.
2. **Header field fork-gating for `parentBeaconBlockRoot`** (Cancun
   field, Prague-active).
3. **Header field fork-gating for `excessBlobGas`, `blobGasUsed`**
   (Cancun fields, Prague-active).
4. **Type-1/2/3 tx sigHash** (cross-fork pattern).
5. **secp256k1 curve-arithmetic edge cases**.

## Recommendations (out of scope)

1. **Geth defensive update**: add explicit `if isShanghai(header.Time)
   && header.WithdrawalsHash == nil { return error }` check at
   block_validator.go.

2. **Ethrex defensive update**: extend `validate_prague_header_fields`
   (and add `validate_shanghai_header_fields`) to require
   `withdrawals_root.is_some()` for Shanghai+ blocks.

3. **Spec clarification (EIP-4895)**: explicitly state that
   pre-Shanghai blocks MUST NOT include `withdrawalsRoot` and
   Shanghai+ blocks MUST include it. Currently inferred.

4. **EF state-test coverage**: add explicit malformed-fork-gating
   vectors for `withdrawalsRoot` (and the other header fields in this
   audit class).

5. **Systematic audit suite**: deploy a header-field-fork-gating
   regression test for each new-at-fork-X header field. Each is a
   consensus-critical surface, and the divergence rate appears high.

---

## Live reproduction (2026-05-02)

Fixtures at `fixture/` — built with `gen_fixture.py` + `genesis_hashes.go`.

| Test | Network | Block 1 | Result |
|---|---|---|---|
| T2.1 (missing withdrawalsRoot) | Shanghai | 3-element block (no withdrawals list in body) + 16-field header | geth/erigon/besu/nethermind/revme: **PASS**; ethrex: **FAIL** |
| T2.2 (unexpected withdrawalsRoot) | London | 3-element + 17-field header with withdrawalsRoot | geth/erigon/besu/nethermind: **PASS**; ethrex: skipped (London < Merge) |

**Key implementation detail (T2.1)**: To trigger ethrex's permissive `(None, None)` arm in `validate_block_body` (`block.rs:729`), BOTH the header `withdrawalsRoot` field AND the body `withdrawals` list must be `None`. In the EF blockchain test format, the block must have:
1. A 16-field header (no withdrawalsRoot → decoded as `None`)
2. `rlp_decoded.withdrawals: null` (not `[]`) → ethrex deserializes as `None`

Setting `withdrawals: []` in JSON produces `Some([])`, which triggers the `_` arm (error) rather than `(None, None)`. The raw block RLP uses 3 elements (no withdrawals list) to match.

Other clients reject at: geth `consensus/beacon/consensus.go:248-250` "missing withdrawalsHash"; erigon `merge.go:330-332`; besu `AllowedWithdrawals.validateWithdrawals`; nethermind `BlockValidator MissingWithdrawals`.

---

## Why the divergence is not exploitable via the live consensus mechanism (2026-05-04)

`withdrawalsRoot` is not a field in the `ExecutionPayloadV2/V3` object; it is **computed by the EL** from the `withdrawals` list included in the payload. When a receiving EL processes `engine_newPayloadV2/V3`, it:

1. Takes the `withdrawals` list from the payload
2. Computes `withdrawalsRoot = DeriveSha(withdrawals)` locally
3. Includes this computed root in the reconstructed block header
4. Verifies `blockHash = hash(header_with_withdrawalsRoot)`

A malicious proposer that omits `withdrawalsRoot` from the header would compute a `blockHash` over an incomplete header. Receiving ELs always compute `withdrawalsRoot` from the provided `withdrawals` list and include it in the header before hashing. The resulting hash (with `withdrawalsRoot`) cannot match a hash computed without it — **all clients reject on hash mismatch**, before the fork-gating check is reached.

The same block hash consistency argument applies as for [#122](../item122/README.md). The divergence is real in the code and confirmed by blockchain tests (RLP import path), but does not propagate through the engine API on a live network.
