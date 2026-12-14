---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [108]
eips: [EIP-4895]
splits: [ethrex]
# main_md_summary: `withdrawalsRoot` fork-gating: ethrex lacks Shanghai+ presence and pre-Shanghai absence header checks
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 121: Block header `withdrawalsRoot` fork-gating at Prague

## Summary

EIP-4895 (Shanghai+, Prague-active; `vendor/EIPs/EIPS/eip-4895.md`) extends the execution payload header with `withdrawalsRoot` (`withdrawals_root`) and the execution payload body with `withdrawals` starting at Shanghai (`FORK_TIMESTAMP`). This audit evaluates three axes (paralleling item #108 on `requestsHash`):

1. **H1**: validate that `withdrawalsRoot` matches the Merkle-Patricia trie root of `withdrawals` when both fields are present.
2. **H2**: Shanghai+ blocks MUST include `withdrawalsRoot` (and a body `withdrawals` list).
3. **H3**: pre-Shanghai blocks MUST NOT include `withdrawalsRoot` (or a body `withdrawals` list).

**Historical May 2026 finding vs 2026-12-13 re-verification**:
In May 2026 (against `revm` and May 2026 client pins), five clients (geth, besu, erigon, revm/reth, nethermind) were strict bidirectional, while `ethrex` was permissive on H2 (`(None, None)` in `validate_block_body` and missing `withdrawals_root` check in `validate_prague_header_fields`) and only partially guarded H3 via a `(Some, None)` arm that still accepted `EMPTY_WITHDRAWALS_HASH`.

Re-verification against the **2026-12-13** client pins (where `reth` replaced `revm` with `alloy-rs/evm2` `v1.0.0`) confirms that **the 5-vs-1 divergence persists with `splits: [ethrex]`**:

- **Strict bidirectional (5)**:
  - **geth** (`vendor/go-ethereum/consensus/beacon/consensus.go:244-251`, `core/block_validator.go:76-87`): unchanged strict header and body checks; pre-merge engines (`ethash`, `clique`) also reject `WithdrawalsHash != nil`.
  - **besu** (`WithdrawalsValidator.java:35-98`, `MainnetBlockBodyValidator.java:327-340`, `MainnetProtocolSpecs.java:751`): unchanged strict `ProhibitedWithdrawals` / `AllowedWithdrawals` strategy dispatch.
  - **erigon** (`execution/protocol/rules/merge/merge.go:362-369`, `execution/types/block.go:660-684`): unchanged strict header and body checks; `ethash` also rejects `WithdrawalsHash != nil`.
  - **reth / evm2** (`vendor/reth/crates/ethereum/consensus/src/lib.rs:211-220`, `vendor/reth/crates/consensus/common/src/validation.rs:55-68,215-222`): `evm2` (`v1.0.0`) delegates header/body consensus checks to `reth`, which strictly enforces H1, H2, and H3 at both header and body validation.
  - **nethermind** (`Validators/HeaderValidator.cs:107,122-143`, `Validators/BlockValidator.cs:321-345`): strengthened since May 2026 — in addition to unconditional body presence checks in `BlockValidator`, Nethermind now also enforces `ValidateWithdrawalsRoot` directly inside `HeaderValidator`.
- **Permissive on H2 and H3 (1)**: **ethrex** (`crates/common/types/block.rs:834-1059`, `crates/common/validation.rs:28-60`):
  - *Partial upstream fix*: `ethrex` removed the permissive `(Some(withdrawals_root), None)` arm in `validate_block_body` (`block.rs:909-922`), so a header carrying `EMPTY_WITHDRAWALS_HASH` with an omitted body `withdrawals` field is now rejected.
  - *Unfixed H2 gap*: `validate_block_body` (`block.rs:920`) still has `(None, None) => {}` with no Shanghai fork check, and **none** of `validate_block_header` (`:834-888`), `validate_pre_cancun_header_fields` (`:1035-1059`), `validate_cancun_header_fields` (`:1003-1031`), or `validate_prague_header_fields` (`:950-999`) checks `header.withdrawals_root`. Consequently, a Shanghai (pre-Cancun) block with a 16-field header (`withdrawals_root: None`) and 3-element body (`withdrawals: None`) still passes `ethrex` while all 5 other clients reject it.
  - *Unfixed H3 gap*: a pre-Shanghai (Paris) block carrying matching `(Some(root), Some(withdrawals))` still passes `validate_pre_cancun_header_fields` and `validate_block_body`, and `LEVM::process_withdrawals` (`crates/vm/backends/levm/mod.rs:12154-12156`) executes any body `withdrawals` without checking `is_shanghai_activated`.

**Impact**: `synthetic-state`. Unreachable on canonical mainnet traffic: post-Shanghai mainnet produces correctly fork-gated blocks via CL/Engine API, and `withdrawalsRoot` is not an Engine API payload field — receiving ELs compute it locally from `payload.withdrawals` before verifying `blockHash`, while Engine API payload validation rejects missing/unexpected `withdrawals`.

## Question

For block header `withdrawalsRoot` fork-gating at the Prague/Fusaka EL fork target, do all six clients agree on:

1. Validating the root matches the computed trie root when both fields are present?
2. Rejecting Shanghai+ blocks lacking `withdrawalsRoot` (and the body `withdrawals` list)?
3. Rejecting pre-Shanghai blocks with `withdrawalsRoot` (and/or `withdrawals`) present?

## Hypotheses

- **H1.** All six validate root matches body when both present.
- **H2.** All six reject Shanghai+ blocks lacking `withdrawalsRoot`.
- **H3.** All six reject pre-Shanghai blocks with `withdrawalsRoot`.
- **H4.** Permissiveness on H2 / H3 mirrors item #108's pattern (per-field strictness varies).

## Findings

H1 is satisfied across all six clients. **H2 and H3 split 5-vs-1 (`splits: [ethrex]`)**: geth, besu, erigon, reth/evm2, and nethermind enforce bidirectional presence/absence, while ethrex lacks `is_shanghai_activated` header/body gating on `withdrawals_root`. **H4 is partially confirmed**: the permissive set differs from item #108 (`requestsHash`), because geth and besu strictly gate `withdrawalsRoot` whereas ethrex remains permissive on both fields.

### geth

Checked at `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`).

`vendor/go-ethereum/consensus/beacon/consensus.go:244-251`:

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

Pre-merge engines also reject `header.WithdrawalsHash != nil`:
- `vendor/go-ethereum/consensus/ethash/consensus.go:266-272`
- `vendor/go-ethereum/consensus/clique/clique.go:296-299`

`vendor/go-ethereum/core/block_validator.go:75-87`:

```go
	// Withdrawals are present after the Shanghai fork.
	if header.WithdrawalsHash != nil {
		// Withdrawals list must be present in body after Shanghai.
		if block.Withdrawals() == nil {
			return errors.New("missing withdrawals in block body")
		}
		if hash := block.DeriveWithdrawalsHash(trie.NewStackTrie(nil)); hash != *header.WithdrawalsHash {
			return fmt.Errorf("withdrawals root hash mismatch (header value %x, calculated %x)", *header.WithdrawalsHash, hash)
		}
	} else if block.Withdrawals() != nil {
		// Withdrawals are not allowed prior to Shanghai fork
		return errors.New("withdrawals present in block body")
	}
```

- H1: `core/block_validator.go:81-83` verifies `DeriveWithdrawalsHash` matches `*header.WithdrawalsHash`.
- H2: `consensus/beacon/consensus.go:246-248` rejects missing `WithdrawalsHash` at Shanghai+; `core/block_validator.go:78-80` rejects missing body withdrawals.
- H3: `consensus/beacon/consensus.go:249-251` rejects non-nil `WithdrawalsHash` pre-Shanghai; `core/block_validator.go:84-87` rejects body withdrawals when `WithdrawalsHash == nil`.

**geth is strict bidirectional.** Unchanged in behaviour from May 2026 (line numbers shifted slightly due to Amsterdam header-field additions at lines 273-288).

### besu

Checked at `vendor/besu` (`main-rel-v26.12.0-1-g2e4ba6ee8a`).

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/ProtocolSpecBuilder.java:82-83` defaults `withdrawalsValidator` to `new WithdrawalsValidator.ProhibitedWithdrawals()`, and `MainnetProtocolSpecs.java:751` sets `.withdrawalsValidator(new WithdrawalsValidator.AllowedWithdrawals())` starting at `shanghaiDefinition`.

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/WithdrawalsValidator.java:35-98`:

```java
  class ProhibitedWithdrawals implements WithdrawalsValidator {
    @Override
    public boolean validateWithdrawals(final Optional<List<Withdrawal>> withdrawals) {
      final boolean isValid = withdrawals.isEmpty();
      ...
      return isValid;
    }

    @Override
    public boolean validateWithdrawalsRoot(final Block block) {
      final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
      if (withdrawalsRoot.isPresent()) {
        ...
        return false;
      }
      return true;
    }
  }

  class AllowedWithdrawals implements WithdrawalsValidator {
    @Override
    public boolean validateWithdrawals(final Optional<List<Withdrawal>> withdrawals) {
      final boolean isValid = withdrawals.isPresent();
      ...
      return isValid;
    }

    @Override
    public boolean validateWithdrawalsRoot(final Block block) {
      checkArgument(
          block.getBody().getWithdrawals().isPresent(), "Block body must contain withdrawals");
      final Optional<Hash> withdrawalsRoot = block.getHeader().getWithdrawalsRoot();
      if (withdrawalsRoot.isEmpty()) {
        ...
        return false;
      }
      final List<Withdrawal> withdrawals = block.getBody().getWithdrawals().get();
      final Hash expectedWithdrawalsRoot = BodyValidation.withdrawalsRoot(withdrawals);
      if (!expectedWithdrawalsRoot.equals(withdrawalsRoot.get())) {
        ...
        return false;
      }
      return true;
    }
  }
```

Invoked by `MainnetBlockBodyValidator.java:152,327-340`. (`MainnetBlockHeaderValidator.java` does not check `withdrawalsRoot`; Besu checks it during body validation.)

- H1: `AllowedWithdrawals.validateWithdrawalsRoot` (`:86-94`).
- H2: `AllowedWithdrawals.validateWithdrawals` (`:68-74`) and `validateWithdrawalsRoot` (`:80-84`).
- H3: `ProhibitedWithdrawals.validateWithdrawals` (`:40-47`) and `validateWithdrawalsRoot` (`:50-60`).

**besu is strict bidirectional.** Unchanged from May 2026.

### erigon

Checked at `vendor/erigon` (`v3.8.3-1605-gdc2e58c41e`).

`vendor/erigon/execution/protocol/rules/merge/merge.go:362-369`:

```go
	// Verify existence / non-existence of withdrawalsHash
	shanghai := config.IsShanghai(header.Time)
	if shanghai && header.WithdrawalsHash == nil {
		return errors.New("missing withdrawalsHash")
	}
	if !shanghai && header.WithdrawalsHash != nil {
		return rules.ErrUnexpectedWithdrawals
	}
```

Pre-merge `ethash` also rejects `header.WithdrawalsHash != nil` at `vendor/erigon/execution/protocol/rules/ethash/rules.go:243-245` (`rules.ErrUnexpectedWithdrawals`).

Body-against-header matching in `vendor/erigon/execution/types/block.go:669-681`:

```go
	if h.WithdrawalsHash == nil {
		if b.Withdrawals != nil {
			return errors.New("body has unexpected withdrawals")
		}
	} else {
		if b.Withdrawals == nil {
			return errors.New("body is missing withdrawals")
		}

		if hash := DeriveSha(Withdrawals(b.Withdrawals)); hash != *h.WithdrawalsHash {
			return fmt.Errorf("body has invalid withdrawals hash: have %x, exp: %x", hash, h.WithdrawalsHash)
		}
	}
```

- H1: `Body.MatchesHeader` (`execution/types/block.go:678-680`).
- H2: `merge.VerifyHeaderWithParent` (`merge.go:364-366`) and `Body.MatchesHeader` (`:674-676`).
- H3: `merge.VerifyHeaderWithParent` (`merge.go:367-369`), `ethash/rules.go:243-245`, and `Body.MatchesHeader` (`:669-672`).

**erigon is strict bidirectional.** Unchanged in behaviour from May 2026.

### evm2

Checked at `vendor/evm2` (`v1.0.0`) and `vendor/reth` (`v2.12.1-116-g633973fb04`, where `Cargo.toml:452` wires `evm2 = "1.0.0"` in place of `revm`).

`evm2` is a pure EVM execution engine; its EEST blockchain-test runner explicitly delegates header-field and withdrawals-root validation to consensus-level block validation (`vendor/evm2/crates/eest/src/blockchaintest/runner.rs:155-164` skips `shanghai/eip4895_withdrawals/withdrawals/withdrawals_root.json` and `shanghai/eip4895_withdrawals/test_withdrawals_root.json`).

In `reth`, `EthBeaconConsensus::validate_header` (`vendor/reth/crates/ethereum/consensus/src/lib.rs:211-220`) enforces header fork-gating unconditionally across pre-merge and post-merge blocks:

```rust
        // EIP-4895: Beacon chain push withdrawals as operations
        if self.chain_spec.is_shanghai_active_at_timestamp(header.timestamp()) &&
            header.withdrawals_root().is_none()
        {
            return Err(ConsensusError::WithdrawalsRootMissing)
        } else if !self.chain_spec.is_shanghai_active_at_timestamp(header.timestamp()) &&
            header.withdrawals_root().is_some()
        {
            return Err(ConsensusError::WithdrawalsRootUnexpected)
        }
```

Body validation in `vendor/reth/crates/consensus/common/src/validation.rs:55-68,215-222`:
- `post_merge_hardfork_fields` (`:216-222`) calls `validate_shanghai_withdrawals(block)` when `is_shanghai_active_at_timestamp(block.timestamp())` is true, and returns `Err(ConsensusError::BodyWithdrawalsUnexpected)` if `block.body().withdrawals().is_some()` pre-Shanghai.
- `validate_shanghai_withdrawals` (`:55-68`) requires `block.body().withdrawals()` (`BodyWithdrawalsMissing`) and `block.withdrawals_root()` (`WithdrawalsRootMissing`), and verifies `calculate_withdrawals_root(withdrawals) == *header_withdrawals_root` (`BodyWithdrawalsRootDiff`).
- (`validate_body_against_header` at `:119-131` has a `(None, None) => {}` arm for pre-Shanghai headers, guarded by `EthBeaconConsensus::validate_header` and `post_merge_hardfork_fields`.)

- H1: `validate_shanghai_withdrawals` (`validation.rs:59-66`) and `validate_body_against_header` (`:120-126`).
- H2: `EthBeaconConsensus::validate_header` (`lib.rs:212-215`) and `validate_shanghai_withdrawals` (`validation.rs:58-61`).
- H3: `EthBeaconConsensus::validate_header` (`lib.rs:216-219`) and `post_merge_hardfork_fields` (`validation.rs:218-222`).

**reth / evm2 is strict bidirectional.** Unchanged in consensus behaviour after migrating from `revm` to `evm2`.

### ethrex

Checked at `vendor/ethrex` (`v33.0.0-149-g7d85e3fe8`).

`vendor/ethrex/crates/common/types/block.rs:909-922` (`validate_block_body`):

```rust
    match (block_header.withdrawals_root, &block_body.withdrawals) {
        (Some(withdrawals_root), Some(withdrawals)) => {
            let computed_withdrawals_root = compute_withdrawals_root(withdrawals, crypto);
            if withdrawals_root != computed_withdrawals_root {
                return Err(InvalidBlockBodyError::WithdrawalsRootNotMatch);
            }
        }
        // Post-Shanghai, the withdrawals field must be present in the body even when
        // empty. A body that omits it is malformed, regardless of the header's
        // withdrawals_root — geth ("missing withdrawals in block body"), reth,
        // nethermind, erigon and besu all reject this shape.
        (None, None) => {}
        _ => return Err(InvalidBlockBodyError::WithdrawalsRootNotMatch),
    }
```

**Change since May 2026**: `ethrex` removed the old `(Some(withdrawals_root), None)` arm that previously accepted `EMPTY_WITHDRAWALS_HASH` when `body.withdrawals` was `None` (now tested in `test_validate_block_body_rejects_missing_withdrawals_field` at `block.rs:1510-1551`, with trusted-history helper `normalize_legacy_withdrawals` at `:938-946`).

**Residual gaps still present on 2026-12-13**:

1. **`validate_block_body` (`block.rs:920`)**: `(None, None) => {}` still accepts blocks missing both `withdrawals_root` and `withdrawals` without checking `is_shanghai_activated`.
2. **`validate_block_pre_execution` (`vendor/ethrex/crates/common/validation.rs:35,46-59`) and header validators (`block.rs:834-1059`)**:
   - `validate_block_header` (`:834-888`) checks neither `withdrawals_root` nor fork activation.
   - `validate_pre_cancun_header_fields` (`:1035-1059`) checks absence of `excess_blob_gas`, `blob_gas_used`, `parent_beacon_block_root`, `requests_hash`, `block_access_list_hash`, `slot_number`, and `burned_fees` — **does NOT check `withdrawals_root`**.
   - `validate_cancun_header_fields` (`:1003-1031`) and `validate_prague_header_fields` (`:950-999`) also **do NOT check `withdrawals_root`**.
   - Note on RLP vs struct decoding: in RLP (`BlockHeader::decode_unfinished` at `block.rs:290-299`), fields are positional, so omitting `withdrawals_root` at Cancun/Prague prevents decoding subsequent Cancun/Prague fields (falling back to `ExcessBlobGasNotPresent`); however, at **Shanghai (pre-Cancun)**, a 16-field header (`withdrawals_root: None`) + 3-element body (`withdrawals: None`) passes `validate_pre_cancun_header_fields` and `validate_block_body` cleanly.
3. **Pre-Shanghai H3 (`(Some, Some)`)**: at a pre-Shanghai (Paris) timestamp, a block with matching `(Some(root), Some(withdrawals))` (e.g., `Some(EMPTY_WITHDRAWALS_HASH)` and `Some(vec![])`) passes `validate_pre_cancun_header_fields` (which never forbids `withdrawals_root`) and `validate_block_body`, and `LEVM::process_withdrawals` (`crates/vm/backends/levm/mod.rs:12154-12156`) executes `block.body.withdrawals` without checking `is_shanghai_activated`.
4. **Engine API**: `validate_execution_payload_v2` / `validate_execution_payload_cancun_fields` (`crates/networking/rpc/engine/payload.rs:1546-1574`) reject missing `withdrawals` at Shanghai+, and `validate_execution_payload_v1` (`:1531-1544`) rejects `withdrawals` pre-Shanghai, so the gap is not reachable via Engine API.

- H1: `validate_block_body` `(Some, Some)` arm (`block.rs:910-915`).
- H2: **permissive** — `(None, None)` at `block.rs:920` and missing `withdrawals_root` check in `validate_pre_cancun_header_fields` / `validate_cancun_header_fields` / `validate_prague_header_fields`.
- H3: **permissive on `(Some, Some)`** — pre-Shanghai `(Some, None)` is now rejected at `block.rs:921`, but `(Some, Some)` with a matching root passes header/body validation and executes `process_withdrawals`.

**ethrex remains permissive (splitter on H2 and H3).**

### nethermind

Checked at `vendor/nethermind` (`2.4.0-preview-g73e998f1ba`).

**Strengthened since May 2026**: Nethermind now validates `withdrawalsRoot` in **both** `HeaderValidator.cs` (for orphaned, header-only, and full block validation) and `BlockValidator.cs` (unconditionally for presence regardless of `validateHashes`).

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs:107,122-143`:

```csharp
        protected virtual bool ValidateWithdrawalsRoot(BlockHeader header, IReleaseSpec spec, ref string? error)
        {
            if (spec.WithdrawalsEnabled)
            {
                if (header.WithdrawalsRoot is null)
                {
                    if (_logger.IsWarn) _logger.Warn("WithdrawalsRoot field is not set.");
                    error = BlockErrorMessages.MissingWithdrawalsRoot;
                    return false;
                }
            }
            else
            {
                if (header.WithdrawalsRoot is not null)
                {
                    if (_logger.IsWarn) _logger.Warn("WithdrawalsRoot field should not have value.");
                    error = BlockErrorMessages.WithdrawalsRootNotEnabled;
                    return false;
                }
            }
            return true;
        }
```

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/BlockValidator.cs:321-345`:

```csharp
    protected virtual bool ValidateWithdrawals(Block block, IReleaseSpec spec, bool validateHashes, ref string? error)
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

        if (validateHashes && block.Withdrawals is not null && !ValidateWithdrawalsHashMatches(block, out Hash256 withdrawalsRoot))
        {
            error = BlockErrorMessages.InvalidWithdrawalsRoot(block.Header.WithdrawalsRoot, withdrawalsRoot);
            if (_logger.IsWarn) _logger.Warn($"Withdrawals root hash mismatch in block {block.ToString(Block.Format.FullHashAndNumber)}: expected {block.Header.WithdrawalsRoot}, got {withdrawalsRoot}");
            return false;
        }

        return true;
    }
```

- H1: `ValidateWithdrawalsHashMatches` (`BlockValidator.cs:337,627-638`).
- H2: `HeaderValidator.ValidateWithdrawalsRoot` (`HeaderValidator.cs:124-132`) and `BlockValidator.ValidateWithdrawals` (`BlockValidator.cs:323-328`).
- H3: `HeaderValidator.ValidateWithdrawalsRoot` (`HeaderValidator.cs:135-141`) and `BlockValidator.ValidateWithdrawals` (`BlockValidator.cs:330-335`).

**nethermind is strict bidirectional (header + body).**

## Cross-reference table

| Hypothesis | geth | besu | erigon | reth / evm2 | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1: root matches body computation | ✓ `block_validator.go:81-83` | ✓ `AllowedWithdrawals.validateWithdrawalsRoot:86-94` | ✓ `block.go:678-680` | ✓ `validation.rs:59-66` | ✓ `block.rs:910-915` | ✓ `BlockValidator.cs:337,630-638` |
| H2: Shanghai+ required (rejects missing) | ✓ `consensus.go:246-248` & `block_validator.go:78-80` | ✓ `AllowedWithdrawals` `:68-84` | ✓ `merge.go:364-366` & `block.go:674-676` | ✓ `lib.rs:212-215` & `validation.rs:58-61` | **✗ `(None, None)` at `block.rs:920`; absent in header validators** | ✓ `HeaderValidator.cs:124-132` & `BlockValidator.cs:323-328` |
| H3: pre-Shanghai disallowed (rejects present) | ✓ `consensus.go:249-251` & `block_validator.go:84-87` | ✓ `ProhibitedWithdrawals` `:40-60` | ✓ `merge.go:367-369` & `ethash/rules.go:243-245` | ✓ `lib.rs:216-219` & `validation.rs:218-222` | **✗ `(Some, Some)` passes `validate_pre_cancun_header_fields` & `validate_block_body`** (`(Some, None)` fixed) | ✓ `HeaderValidator.cs:135-141` & `BlockValidator.cs:330-335` |

### Strictness tiers

| Tier | Clients |
|---|---|
| Strict bidirectional | geth, besu, erigon, reth / evm2, nethermind |
| Strict H1; permissive H2 (`(None, None)`) and H3 (`(Some, Some)`) | ethrex |

### Comparison with item #108 (`requestsHash` fork-gating)

| Field | Strict (H2 + H3) | Permissive (H2 or H3) |
|---|---|---|
| `requestsHash` (Prague) — item #108 | erigon, nethermind, reth/evm2 | geth, besu, ethrex |
| `withdrawalsRoot` (Shanghai+, Prague-active) — this item | geth, besu, erigon, reth/evm2, nethermind | ethrex |

## Empirical tests

### Live reproduction (historical May 2026 fixture at `items/121/fixture/`)

Fixtures at `items/121/fixture/` (`gen_fixture.py`, `genesis_hashes.go`, `test_withdrawalsRoot_fork_gating.json`):

| Test | Network | Block 1 | May 2026 Result |
|---|---|---|---|
| F1 (`item121_T2_1_shanghai_missing_withdrawalsRoot`) | Shanghai | 3-element block (no withdrawals list in body) + 16-field header | geth/erigon/besu/nethermind/revme: **PASS** (reject); ethrex: **FAIL** (accept) |
| F2 (`item121_T2_2_london_unexpected_withdrawalsRoot`) | London | 3-element + 17-field header with `withdrawalsRoot` | geth/erigon/besu/nethermind: **PASS** (reject); ethrex: skipped (London < Merge) |

**Key implementation detail (F1)**: To trigger ethrex's permissive `(None, None)` arm in `validate_block_body` (`block.rs:920`), BOTH the header `withdrawals_root` field AND the body `withdrawals` list must be `None` (16-field header + 3-element RLP block, `rlp_decoded.withdrawals: null`).

### Go probe re-run (2026-12-14 against `vendor/go-ethereum` `v1.17.11-40-gd8087aba2`)

Ran `items/121/probe/check_withdrawals_root_gating.go` from `vendor/go-ethereum`:

```text
$ cd vendor/go-ethereum && go run ../../items/121/probe/check_withdrawals_root_gating.go

[precondition] empty Withdrawals list → EmptyRootHash
  PASS  DeriveSha([]) = EmptyRootHash (got 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421)

[Case A / H1] Shanghai + WithdrawalsHash present + body matches
  PASS  header gate ACCEPT (root present at Shanghai)
  PASS  body gate ACCEPT (root matches)

[Case B / H2] Shanghai + WithdrawalsHash absent in header
  PASS  header gate REJECT "missing withdrawalsHash" (got: missing withdrawalsHash)

[Case C] Shanghai + WithdrawalsHash present + body absent
  PASS  body gate REJECT "missing withdrawals in block body" (got: missing withdrawals in block body)

[Case D] Shanghai + WithdrawalsHash present + body mismatch
  PASS  body gate REJECT "withdrawals root hash mismatch" (...)

[Case E / N1.2] pre-Shanghai + WithdrawalsHash absent + body absent
  PASS  header gate ACCEPT
  PASS  body gate ACCEPT

[Case F / H3] pre-Shanghai + WithdrawalsHash present in header
  PASS  header gate REJECT "invalid withdrawalsHash" (...)

[Case G] pre-Shanghai + body present (header absent)
  PASS  body gate REJECT "withdrawals present in block body" (got: withdrawals present in block body)

[Case H] Shanghai + empty body + EmptyRootHash header
  PASS  header gate ACCEPT (EmptyRootHash valid presence)
  PASS  body gate ACCEPT (empty body matches EmptyRootHash)

[constant] types.EmptyRootHash byte-for-byte
  PASS  EmptyRootHash = 0x56e81f17…b421

Done. Checks: 13  Failures: 0
```

(Note: the probe's informational comments still reference May 2026 line numbers `consensus.go:246-253`, `block_validator.go:74-86`, and `block.rs:729,738-758`; the live 2026-12-13 source lines are `consensus.go:244-251`, `block_validator.go:75-87`, and `block.rs:909-922,950-1059`.)

### F-vectors

#### F1 — Shanghai block missing `withdrawalsRoot` AND body `withdrawals` list

- **Pre-state**: canonical Shanghai (pre-Cancun) chain at fork activation.
- **Trigger**: synthetic block at a Shanghai (pre-Cancun) timestamp with 16-field header (no `withdrawalsRoot`, decoded as `None`) and 3-element block body `[header(16), transactions, ommers]` (no `withdrawals` entry, decoded as `None`).
- **Per-client expected outcome**:
  - geth: reject — `consensus/beacon/consensus.go:246-248` `"missing withdrawalsHash"`.
  - besu: reject — `WithdrawalsValidator$AllowedWithdrawals.validateWithdrawals` (`WithdrawalsValidator.java:68-74`).
  - erigon: reject — `execution/protocol/rules/merge/merge.go:364-366` `"missing withdrawalsHash"`.
  - reth / evm2: reject — `EthBeaconConsensus::validate_header` (`lib.rs:212-215`) `WithdrawalsRootMissing`.
  - nethermind: reject — `HeaderValidator.cs:126-131` `MissingWithdrawalsRoot` / `BlockValidator.cs:323-328` `MissingWithdrawals`.
  - ethrex: **accept** — `validate_pre_cancun_header_fields` (`block.rs:1035-1059`) does not check `withdrawals_root`, and `validate_block_body`'s `(None, None)` arm (`block.rs:920`) passes without fork check.
- **Divergence claim**: 5-vs-1 split (`splits: [ethrex]`). Reachability: `synthetic-state` (RLP/block-import or state-test; not reachable via Engine API because `validate_execution_payload_v2` requires `withdrawals` and receiving ELs compute `withdrawalsRoot` locally).

#### F2 — pre-Shanghai (Paris) block carrying `withdrawalsRoot` AND matching `withdrawals`

- **Pre-state**: a Paris (post-Merge, pre-Shanghai) chain at a pre-Shanghai timestamp.
- **Trigger**: 17-field header carrying `withdrawalsRoot = EMPTY_WITHDRAWALS_HASH` (`0x56e81f17...b421`) and 4-element body `[header(17), [], [], []]` (`withdrawals: Some([])`).
- **Per-client expected outcome**:
  - geth: reject — `consensus/beacon/consensus.go:249-251` `"invalid withdrawalsHash"`.
  - besu: reject — `WithdrawalsValidator$ProhibitedWithdrawals.validateWithdrawals` / `validateWithdrawalsRoot`.
  - erigon: reject — `execution/protocol/rules/merge/merge.go:367-369` `ErrUnexpectedWithdrawals`.
  - reth / evm2: reject — `EthBeaconConsensus::validate_header` (`lib.rs:216-219`) `WithdrawalsRootUnexpected`.
  - nethermind: reject — `HeaderValidator.cs:135-141` `WithdrawalsRootNotEnabled` / `BlockValidator.cs:330-335` `WithdrawalsNotEnabled`.
  - ethrex: **accept** — `validate_pre_cancun_header_fields` (`block.rs:1035-1059`) does not forbid `withdrawals_root`, `validate_block_body` (`block.rs:910-915`) matches `EMPTY_WITHDRAWALS_HASH`, and `LEVM::process_withdrawals` (`levm/mod.rs:12154-12156`) runs without checking `is_shanghai_activated`.
- **Divergence claim**: 5-vs-1 split (`splits: [ethrex]`). Note: unlike May 2026, a 3-element body (`withdrawals: None`) with `withdrawalsRoot = EMPTY_WITHDRAWALS_HASH` (`(Some, None)`) is now rejected by ethrex too (`block.rs:921`). Reachability: `synthetic-state` (pre-Shanghai fork timestamp).

#### F3 — Cross-cutting with item #108 (combined H2 violations)

- **Pre-state**: canonical Prague.
- **Trigger**: synthetic Prague block object lacking both `requestsHash` and `withdrawalsRoot` (with `withdrawals: None`).
- **Per-client expected outcome**: strict clients reject; on decoded RLP headers `ethrex` rejects at `validate_prague_header_fields` (`ExcessBlobGasNotPresent`) because RLP positional decoding shifts/omits Cancun+ fields when `withdrawals_root` is absent, whereas on in-memory/struct inputs `validate_prague_header_fields` still omits any `withdrawals_root` check.
- **Divergence claim**: layered with F1 (`Shanghai`) and item #108 (`requestsHash`). Reachability: `synthetic-state`.

## Conclusion

**The 5-vs-1 consensus divergence (`splits: [ethrex]`) remains active on the 2026-12-13 client pins.**

- **geth, besu, erigon, reth/evm2, and nethermind** strictly enforce EIP-4895 `withdrawalsRoot` and `withdrawals` fork-gating bidirectionally (H1, H2, H3). Notably, **nethermind** strengthened its checks since May 2026 by adding `HeaderValidator.ValidateWithdrawalsRoot` alongside `BlockValidator.ValidateWithdrawals`, and **reth** migrated from `revm` to `evm2` `v1.0.0` while retaining strict `EthBeaconConsensus` checks.
- **ethrex** fixed the May 2026 `(Some(*EMPTY_WITHDRAWALS_HASH), None)` body loophole in `validate_block_body` (`block.rs:909-922`), **but still lacks any `is_shanghai_activated` fork-gating check on `withdrawals_root`**:
  - `(None, None)` at `block.rs:920` and the header field validators (`validate_pre_cancun_header_fields`, `validate_cancun_header_fields`, `validate_prague_header_fields` at `block.rs:950-1059`) still allow a Shanghai (pre-Cancun) block missing both `withdrawals_root` and `withdrawals` (F1 / H2).
  - Pre-Shanghai (Paris) blocks with matching `(Some, Some)` `withdrawals_root` and `withdrawals` still pass header/body validation and execute `process_withdrawals` (F2 / H3).

**Impact remains `synthetic-state`**: on live post-Pectra/Fusaka mainnet, canonical CL → EL Engine API flows validate `withdrawals` per payload version and compute `withdrawalsRoot` locally before `blockHash` verification, so the divergence is only reachable via crafted synthetic/RLP block imports or state-test fixtures.
