---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [105, 106, 107]
eips: [EIP-7685]
splits: [besu, geth]
# main_md_summary: T2.2 pre-Prague-disallow of `requestsHash` still missing in geth/besu (ethrex H3 and besu H2 closed; 2-vs-4 split, unreachable post-Pectra)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 108: Block header `requestsHash` fork-gating validation

## Summary

EIP-7685 (`vendor/EIPs/EIPS/eip-7685.md`) introduces the Prague block-header field `requestsHash` (the SHA-256 commitment over non-empty execution requests, or `sha256("") = 0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` when empty), which is REQUIRED from Prague onwards and DISALLOWED pre-Prague. This audit checks whether all six clients enforce:

1. **H1 — Hash matches when present**: computed `requestsHash` matches the header field.
2. **H2 — Prague+ MUST have `requestsHash`**: a Prague-or-later block omitting `requestsHash` is rejected.
3. **H3 — Pre-Prague MUST NOT have `requestsHash`**: a pre-Prague block carrying `requestsHash` is rejected.

### Historical May 2026 baseline vs. 2026-12-13 pins

- **May 2026 (`revm` pin)**: **T2.1 (H2)** had just closed across all six clients after geth added `else if res.Requests != nil` at `core/block_validator.go`. **T2.2 (H3)** was open in `geth` (no Prague fork-gating in `consensus/beacon/consensus.go`), `besu` (`AbstractBlockProcessor` gated on `maybeRequests.isPresent()`), and `ethrex` (`validate_requests_hash` returned `Ok(())` early pre-Prague); front matter recorded `splits: [besu, geth]`.
- **2026-12-13 (`evm2` v1.0.0 pins)**:
  - **T2.1 (H2: Prague+ requires `requestsHash`) remains closed** across all six clients, and **besu** hardened H2 explicitly by adding `RequestsHashPresentValidationRule` to `MainnetBlockHeaderValidator.requestsAwareBlockHeaderValidator` and an explicit `optionalRequestsHash.isEmpty()` check in `AbstractBlockProcessor`.
  - **ethrex closed its H3 gap**: `validate_block_pre_execution` now invokes `validate_cancun_header_fields` / `validate_pre_cancun_header_fields`, which explicitly reject `header.requests_hash.is_some()` with `InvalidBlockHeaderError::RequestsHashPresent`.
  - **T2.2 (H3: pre-Prague disallows `requestsHash`) remains a live 2-vs-4 split (`splits: [besu, geth]`)**:
    - **Strict bidirectional (4)**: `erigon` (`merge.go:378-385`, `ethash/rules.go:247-249`), `reth` (`EthBeaconConsensus::validate_header` at `crates/ethereum/consensus/src/lib.rs:240-246`, backed by `evm2`), `ethrex` (`validate_block_pre_execution` at `crates/common/validation.rs:46-59` + `crates/common/types/block.rs:966-1049`), and `nethermind` (`HeaderValidator.cs:165-186`).
    - **Permissive on H3 (2)**: `geth` still has zero `RequestsHash` references in `consensus/beacon/consensus.go:244-290` (so a pre-Prague block with `RequestsHash = sha256("")` matches `types.CalcRequestsHash(nil)` in `core/block_validator.go:175-179` and is accepted); `besu` still has no pre-Prague `NoRequestsHashRule` in `MainnetBlockHeaderValidator` and skips the `requestsHash` block in `AbstractBlockProcessor.java:439-461` whenever `maybeRequests` is empty (accepting a pre-Prague block with any `requestsHash`).

On post-Pectra mainnet, T2.2 is **not mainnet-reachable** because no pre-Prague EL slots are produced anymore. The divergence remains reachable only via synthetic Cancun/pre-Prague state fixtures or custom pre-Prague chains (`impact: synthetic-state`).

## Question

For block-header `requestsHash` fork-gating under Prague and later forks, do all six clients agree on:

1. **H1**: The hash matches the computed hash when the field is present (per item #105)?
2. **H2 — Prague+ required**: A Prague-or-later block without `requestsHash` is rejected?
3. **H3 — Pre-Prague disallowed**: A pre-Prague block carrying `requestsHash` is rejected?

## Hypotheses

- **H1.** All six clients validate that `requestsHash` matches the computed hash when the field is present.
- **H2.** All six clients enforce REQUIRED-at-Prague-and-after (reject a Prague+ block without `requestsHash`).
- **H3.** All six clients enforce DISALLOWED-pre-Prague (reject a pre-Prague block with `requestsHash`).

## Findings

H1 and H2 are satisfied across all six clients on the 2026-12-13 pins. H3 is satisfied across four clients (`erigon`, `reth`/`evm2`, `ethrex`, `nethermind`); `geth` and `besu` remain permissive on the pre-Prague-disallow direction (a 2-vs-4 split).

### geth

`vendor/go-ethereum/core/block_validator.go:174-182`:

```go
	// Validate the parsed requests match the expected header value.
	if header.RequestsHash != nil {
		reqhash := types.CalcRequestsHash(res.Requests)
		if reqhash != *header.RequestsHash {
			return fmt.Errorf("invalid requests hash (remote: %x local: %x)", *header.RequestsHash, reqhash)
		}
	} else if res.Requests != nil {
		return errors.New("block has requests before prague fork")
	}
```

And in `vendor/go-ethereum/core/state_processor.go:200-228` (`PostExecution`):

```go
	// Read requests if Prague is enabled.
	if rules.IsPrague {
		requests = [][]byte{}
		// EIP-6110 / EIP-7002 / EIP-7251 ...
	}
```

- **H1**: `header.RequestsHash != nil` checks `types.CalcRequestsHash(res.Requests) == *header.RequestsHash`. ✓
- **H2**: Because `PostExecution` initializes `requests = [][]byte{}` (non-nil) whenever `rules.IsPrague` is true, a Prague+ block missing `header.RequestsHash` hits `else if res.Requests != nil` (`block_validator.go:180-182`) and is rejected during `ValidateState`. (Note: detached header-only validation does not check `RequestsHash`, so H2 is enforced post-execution rather than at the header layer.) ✓
- **H3**: `vendor/go-ethereum/consensus/beacon/consensus.go:244-289` validates fork-gated presence/absence for Shanghai (`WithdrawalsHash`), Cancun (`ExcessBlobGas`, `BlobGasUsed`, `ParentBeaconRoot`), and Amsterdam (`BlockAccessListHash`, `SlotNumber`), but still **omits Prague (`RequestsHash`)** — `grep -rn RequestsHash vendor/go-ethereum/consensus/` returns zero matches. Pre-Prague, `PostExecution` leaves `res.Requests == nil`, and `types.CalcRequestsHash(nil)` returns `types.EmptyRequestsHash` (`sha256("") = 0xe3b0…b855`). Therefore, for T2.2 (a pre-Prague block carrying `RequestsHash = sha256("")`), branch 1 (`header.RequestsHash != nil`) fires and succeeds, **accepting** the invalid block. (An arbitrary non-empty hash fails value comparison in branch 1, not gating.) ✗

### besu

At the 2026-12-13 pin, Besu closed its H2 gap in both the header validator and block processor, but H3 remains open.

1. **Header validator (`MainnetBlockHeaderValidator.java` + `RequestsHashPresentValidationRule.java`)**:

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockHeaderValidator.java:129-159`:

```java
  public static BlockHeaderValidator.Builder noBlobBlockHeaderValidator(...) {
    return mergeBlockHeaderValidator(feeMarket, gasCalculator, gasLimitCalculator)
        .addRule(new NoBlobRule());
  }

  public static BlockHeaderValidator.Builder blobAwareBlockHeaderValidator(...) {
    return mergeBlockHeaderValidator(feeMarket, gasCalculator, gasLimitCalculator)
        .addRule(new BlobGasValidationRule(gasCalculator, gasLimitCalculator));
  }

  public static BlockHeaderValidator.Builder requestsAwareBlockHeaderValidator(...) {
    return blobAwareBlockHeaderValidator(feeMarket, gasCalculator, gasLimitCalculator)
        .addRule(new RequestsHashPresentValidationRule());
  }
```

And `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/headervalidationrules/RequestsHashPresentValidationRule.java:35-43`:

```java
  @Override
  public boolean validate(final BlockHeader header, final BlockHeader parent) {
    if (header.getRequestsHash().isEmpty()) {
      LOG.info(
          "Invalid block header: requestsHash field is required from Prague onwards but is missing");
      return false;
    }
    return true;
  }
```

2. **Block processor (`AbstractBlockProcessor.java:439-461`)**:

```java
      final var optionalRequestsHash = blockHeader.getRequestsHash();
      if (maybeRequests.isPresent()) {
        if (optionalRequestsHash.isEmpty()) {
          final String errorMessage =
              "Block has execution requests but header is missing the requestsHash field";
          LOG.error(errorMessage);
          resetWorldStateOnFailure(worldState);
          return new BlockProcessingResult(Optional.empty(), errorMessage);
        }
        final List<Request> requests = maybeRequests.get();
        final Hash headerRequestsHash = optionalRequestsHash.get();
        Hash calculatedRequestHash = BodyValidation.requestsHash(requests);
        if (!calculatedRequestHash.equals(headerRequestsHash)) {
          ...
          return new BlockProcessingResult(Optional.empty(), errorMessage);
        }
      }
```

- **H1**: `BodyValidation.requestsHash(requests).equals(headerRequestsHash)` validates the hash when `maybeRequests.isPresent()`. ✓
- **H2**: Now explicitly enforced at both the header layer (`RequestsHashPresentValidationRule` wired via `MainnetProtocolSpecs.java:944-945`) and the processor layer (`AbstractBlockProcessor.java:441-447`). ✓
- **H3**: Still **not enforced**. Pre-Prague specs in `MainnetProtocolSpecs.java:752,843` use `noBlobBlockHeaderValidator` and `blobAwareBlockHeaderValidator`, neither of which has a `NoRequestsHashRule` (unlike `NoBlobRule`). Pre-Prague, `protocolSpec.getRequestProcessorCoordinator()` is absent, so `maybeRequests` is `Optional.empty()` and `AbstractBlockProcessor.java:440` (`if (maybeRequests.isPresent())`) skips `optionalRequestsHash` altogether. Thus Besu accepts a pre-Prague block carrying `requestsHash` (both `sha256("")` and any arbitrary 32-byte hash). ✗

### erigon

`vendor/erigon/execution/protocol/rules/merge/merge.go:378-385`:

```go
	// Verify existence / non-existence of requestsHash
	prague := config.IsPrague(header.Time)
	if prague && header.RequestsHash == nil {
		return errors.New("missing requestsHash")
	}
	if !prague && header.RequestsHash != nil {
		return rules.ErrUnexpectedRequests
	}
```

And pre-merge PoW headers in `vendor/erigon/execution/protocol/rules/ethash/rules.go:247-249`:

```go
	if header.RequestsHash != nil {
		return rules.ErrUnexpectedRequests
	}
```

And post-execution hash verification in `vendor/erigon/execution/protocol/rules/merge/merge.go:271-276`:

```go
		if header.RequestsHash != nil {
			rh := rs.Hash()
			if *header.RequestsHash != *rh {
				return nil, fmt.Errorf("error: invalid requests root hash in header, expected: %v, got:%v", header.RequestsHash, rh)
			}
		}
```

- **H1**: Verified in `merge.go:271-276`. ✓
- **H2**: Prague+ with `RequestsHash == nil` returns `"missing requestsHash"` (`merge.go:380-382`). ✓
- **H3**: Pre-Prague with `RequestsHash != nil` returns `rules.ErrUnexpectedRequests` (`merge.go:383-385`, `ethash/rules.go:247-249`). ✓

### evm2

`reth` replaced `revm` with `alloy-rs/evm2` (`v1.0.0`). `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs` and `execution.rs` execute transactions and EIP-6110/7002/7251/8282 request collection, returning `EthPostExecutionOutput { requests, ... }`, while block-header fork-gating validation is performed by `reth`'s `EthBeaconConsensus`.

`vendor/reth/crates/ethereum/consensus/src/lib.rs:240-246` (`EthBeaconConsensus::validate_header`):

```rust
        if self.chain_spec.is_prague_active_at_timestamp(header.timestamp()) {
            if header.requests_hash().is_none() {
                return Err(ConsensusError::RequestsHashMissing)
            }
        } else if header.requests_hash().is_some() {
            return Err(ConsensusError::RequestsHashUnexpected)
        }
```

And post-execution verification in `vendor/reth/crates/ethereum/consensus/src/validation.rs:124-135`:

```rust
    // Validate that the header requests hash matches the calculated requests hash
    if chain_spec.is_prague_active_at_timestamp(block.header().timestamp()) {
        let Some(header_requests_hash) = block.header().requests_hash() else {
            return Err(ConsensusError::RequestsHashMissing)
        };
        let requests_hash = result.requests.requests_hash();
        if !skip_requests_hash_check && requests_hash != header_requests_hash {
            return Err(ConsensusError::BodyRequestsHashDiff(
                GotExpected::new(requests_hash, header_requests_hash).into(),
            ))
        }
    }
```

(In `evm2`'s standalone EEST test runner at `vendor/evm2/crates/eest/src/blockchaintest/execute.rs:777-792`, `if spec.enables(SpecId::PRAGUE)` checks `header.requests_hash != Some(computed)`, covering H1/H2 for Prague+ test vectors; full client header gating is in `reth`.)

- **H1**: Verified in `validation.rs:129-134` (`BodyRequestsHashDiff`). ✓
- **H2**: Prague+ with `requests_hash().is_none()` returns `ConsensusError::RequestsHashMissing` (`lib.rs:241-243`, `validation.rs:126-128`). ✓
- **H3**: Pre-Prague with `requests_hash().is_some()` returns `ConsensusError::RequestsHashUnexpected` (`lib.rs:244-246`). ✓

### ethrex

At the 2026-12-13 pin, ethrex is **strict bidirectional** because `validate_block_pre_execution` (`vendor/ethrex/crates/common/validation.rs:28-59`) runs on both sequential and pipelined block execution (`vendor/ethrex/crates/blockchain/blockchain.rs:4493,4584`, `vendor/ethrex/crates/guest-program/src/common/execution.rs:123`) and enforces fork-specific header field presence/absence:

`vendor/ethrex/crates/common/validation.rs:46-59`:

```rust
    if chain_config.is_prague_activated(block.header.timestamp) {
        validate_prague_header_fields(&block.header, parent_header, chain_config)?;
        ...
    } else if chain_config.is_cancun_activated(block.header.timestamp) {
        validate_cancun_header_fields(&block.header, parent_header, chain_config)?;
        ...
    } else {
        validate_pre_cancun_header_fields(&block.header)?;
    }
```

In `vendor/ethrex/crates/common/types/block.rs:966-968` (`validate_prague_header_fields`), `1018-1020` (`validate_cancun_header_fields`), and `1047-1049` (`validate_pre_cancun_header_fields`):

```rust
    // validate_prague_header_fields (line 966-968):
    if header.requests_hash.is_none() {
        return Err(InvalidBlockHeaderError::RequestsHashNotPresent);
    }

    // validate_cancun_header_fields (line 1018-1020) and
    // validate_pre_cancun_header_fields (line 1047-1049):
    if header.requests_hash.is_some() {
        return Err(InvalidBlockHeaderError::RequestsHashPresent);
    }
```

Post-execution `validate_requests_hash` (`vendor/ethrex/crates/common/validation.rs:131-152`) still returns `Ok(())` when `!chain_config.is_prague_activated(header.timestamp)` and checks `requests_hash == computed_requests_hash` at Prague+.

- **H1**: Verified in `validation.rs:140-149`. ✓
- **H2**: Verified in `types/block.rs:966-968` (`RequestsHashNotPresent`) and `validation.rs:142-149` (`RequestsHashMismatch`). ✓
- **H3**: **Now enforced** via `validate_cancun_header_fields` (`types/block.rs:1018-1020`) and `validate_pre_cancun_header_fields` (`types/block.rs:1047-1049`), both returning `InvalidBlockHeaderError::RequestsHashPresent`. ✓

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs:111,165-186`:

```csharp
        protected virtual bool ValidateRequestsHash(BlockHeader header, IReleaseSpec spec, ref string? error)
        {
            if (spec.RequestsEnabled)
            {
                if (header.RequestsHash is null)
                {
                    if (_logger.IsWarn) _logger.Warn("RequestsHash field is not set.");
                    error = BlockErrorMessages.MissingRequests;
                    return false;
                }
            }
            else
            {
                if (header.RequestsHash is not null)
                {
                    if (_logger.IsWarn) _logger.Warn("RequestsHash field should not have value.");
                    error = BlockErrorMessages.RequestsNotEnabled;
                    return false;
                }
            }
            return true;
        }
```

And post-execution comparison in `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/BlockValidator.cs:279-283`:

```csharp
        if (processedBlock.Header.RequestsHash != suggestedBlock.Header.RequestsHash)
        {
            if (logger.IsWarn) logger.Warn($"- requests root : expected {suggestedBlock.Header.RequestsHash}, got {processedBlock.Header.RequestsHash}");
            error ??= BlockErrorMessages.InvalidRequestsHash(suggestedBlock.Header.RequestsHash, processedBlock.Header.RequestsHash);
        }
```

- **H1**: Verified in `BlockValidator.cs:279-283`. ✓
- **H2**: `spec.RequestsEnabled && header.RequestsHash is null` returns `false` with `BlockErrorMessages.MissingRequests`. ✓
- **H3**: `!spec.RequestsEnabled && header.RequestsHash is not null` returns `false` with `BlockErrorMessages.RequestsNotEnabled`. ✓

## Cross-reference table

| Hypothesis | geth | besu | erigon | evm2 (`reth`) | ethrex | nethermind |
|---|---|---|---|---|---|---|
| **H1**: hash matches when present | ✓ `block_validator.go:175-179` | ✓ `AbstractBlockProcessor.java:448-460` | ✓ `merge.go:271-276` | ✓ `validation.rs:125-135` | ✓ `validation.rs:131-152` | ✓ `BlockValidator.cs:279-283` |
| **H2**: Prague+ required | ✓ `block_validator.go:180-182` (`res.Requests != nil`) | ✓ `RequestsHashPresentValidationRule` + `AbstractBlockProcessor.java:441-447` | ✓ `merge.go:380-382` (`"missing requestsHash"`) | ✓ `lib.rs:240-243` (`RequestsHashMissing`) | ✓ `types/block.rs:966-968` (`RequestsHashNotPresent`) | ✓ `HeaderValidator.cs:167-175` (`MissingRequests`) |
| **H3**: pre-Prague disallowed | **✗ absent from `consensus/beacon/consensus.go:244-289`; `CalcRequestsHash(nil) == sha256("")` passes `block_validator.go:175-179`** | **✗ no `NoRequestsHashRule`; `AbstractBlockProcessor.java:440` skips when `maybeRequests.isEmpty()`** | ✓ `merge.go:383-385`, `ethash/rules.go:247-249` (`ErrUnexpectedRequests`) | ✓ `lib.rs:244-246` (`RequestsHashUnexpected`) | ✓ `types/block.rs:1018-1020,1047-1049` (`RequestsHashPresent`) | ✓ `HeaderValidator.cs:176-184` (`RequestsNotEnabled`) |

## Empirical tests

### Executable PoC vectors

- **F1 (T2.2 — Cancun block carrying canonical empty `requestsHash = sha256("")`)**:
  - **Pre-state**: Empty world state (`pre: {}`); Cancun genesis at `timestamp = 0`, `gasLimit = 0x43b5fc0`, `baseFeePerGas = 0x07`, 20-field header (`requestsHash` absent).
  - **Trigger**: Block 1 (`number = 1`, `timestamp = 1`, Cancun active, Prague inactive) with empty `transactions`, empty `withdrawals`, and a **21-field RLP header** carrying `requestsHash = 0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855` (`sha256("")`, `items/108/fixture/test_requestsHash_fork_gating.json`, case `item108_T2_2_cancun_unexpected_requestsHash`).
  - **Per-client expected outcome**:
    - `erigon`: REJECT (`rules.ErrUnexpectedRequests` at `merge.go:383-385`).
    - `reth`/`evm2`: REJECT (`ConsensusError::RequestsHashUnexpected` at `reth/crates/ethereum/consensus/src/lib.rs:244-246`).
    - `ethrex`: REJECT (`InvalidBlockHeaderError::RequestsHashPresent` at `types/block.rs:1018-1020`).
    - `nethermind`: REJECT (`BlockErrorMessages.RequestsNotEnabled` at `HeaderValidator.cs:178-183`).
    - `geth`: ACCEPT (`consensus/beacon/consensus.go` does not check `RequestsHash`; `ValidateState` computes `types.CalcRequestsHash(nil) == sha256("")` and matches `header.RequestsHash`).
    - `besu`: ACCEPT (`MainnetBlockHeaderValidator` has no `NoRequestsHashRule`; `AbstractBlockProcessor` skips `requestsHash` check because `maybeRequests.isEmpty()`).
  - **Divergence claim**: Chain head / block acceptance diverges (2-vs-4 split: `geth` and `besu` advance canonical head to Block 1; `erigon`, `reth`, `ethrex`, `nethermind` reject Block 1).

- **F2 (T2.2b — Cancun block carrying non-empty arbitrary `requestsHash`)**:
  - **Pre-state & Trigger**: Same as F1, except Block 1's 21-field header sets `requestsHash = 0xdeadbeef00000000000000000000000000000000000000000000000000000000`.
  - **Per-client expected outcome**:
    - `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`: REJECT at header validation (pre-Prague field unexpected).
    - `geth`: REJECT in `ValidateState` (`invalid requests hash`, value mismatch against `CalcRequestsHash(nil) = sha256("")` — caught incidentally, not by fork-gating).
    - `besu`: ACCEPT (`maybeRequests.isEmpty()` skips hash comparison and no pre-Prague header rule exists).
  - **Divergence claim**: `besu` alone accepts (1-vs-5 split).

- **F3 (T2.1 control — Prague block missing `requestsHash`)**:
  - **Pre-state & Trigger**: Prague genesis (`timestamp = 0`); Block 1 (`number = 1`, `timestamp = 1`, Prague active) with a **20-field RLP header** omitting `requestsHash` (`items/108/fixture/test_requestsHash_fork_gating.json`, case `item108_T2_1_prague_missing_requestsHash`).
  - **Per-client expected outcome**: All six clients REJECT (`geth`: `"block has requests before prague fork"` in `block_validator.go:181`; `besu`: `RequestsHashPresentValidationRule` + `AbstractBlockProcessor.java:441-447`; `erigon`: `"missing requestsHash"`; `reth`/`evm2`: `RequestsHashMissing`; `ethrex`: `RequestsHashNotPresent`; `nethermind`: `MissingRequests`).
  - **Divergence claim**: None (uniform rejection).

### Historical May 2026 fixture run and 2026-12-14 Go probe

- **May 2026 live fixture (`items/108/fixture/test_requestsHash_fork_gating.json`)**: T2.1 was uniformly rejected by all 6 runners; T2.2 was rejected by `erigon`, `nethermind`, and `revme`, and accepted by `geth`, `besu`, and `ethrex` (before `ethrex` added `validate_cancun_header_fields` / `validate_pre_cancun_header_fields` checks on `requests_hash`).
- **2026-12-14 Go probe (`items/108/probe/check_requests_hash_gating.go`)**: Re-verified against `vendor/go-ethereum` `v1.17.11-40-gd8087aba2` (inlining `block_validator.go:175-182` and `erigon`'s `merge.go:378-385`, driving live `types.CalcRequestsHash` and `types.EmptyRequestsHash`):

```text
$ cd vendor/go-ethereum && go run ../../items/108/probe/check_requests_hash_gating.go

[precondition] types.EmptyRequestsHash = sha256("")
  PASS  EmptyRequestsHash = e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855
  PASS  CalcRequestsHash(nil) = EmptyRequestsHash
  PASS  CalcRequestsHash([][]byte{}) = EmptyRequestsHash

[Case A] Prague block, requestsHash = sha256(""), execution produced no requests
  PASS  geth: ACCEPT (branch 1 — hash matches)
  PASS  erigon: ACCEPT (Prague + present)

[Case A'] Prague block with 1 deposit; matching requestsHash
  PASS  geth: ACCEPT (branch 1 — hash matches deposit)
  PASS  erigon: ACCEPT (Prague + present)

[Case A''] Prague block, requestsHash WRONG (mismatch with computed)
  PASS  geth: REJECT (branch 1 — hash mismatch)

[Case B / H2] Prague block; requestsHash ABSENT; execution produced 1 request
  PASS  geth: REJECT (branch 2 — "block has requests before prague fork")
  PASS  erigon: REJECT (Prague + absent → "missing requestsHash")

[Case B'] Prague block; requestsHash ABSENT; res.Requests = [][]byte{} (non-nil empty)
  PASS  geth: REJECT — "block has requests before prague fork" (non-nil res.Requests triggers branch 2)
  PASS  erigon: REJECT — "missing requestsHash"

[Case C / N1.2] Pre-Prague block; requestsHash absent; res.Requests=nil — canonical
  PASS  geth: ACCEPT (both branches skipped)
  PASS  erigon: ACCEPT (pre-Prague + absent)

[Case D / T2.2 priority] Pre-Prague block; requestsHash = sha256(""); res.Requests = nil
  PASS  geth: ACCEPT — branch 1 fires; sha256("") matches sha256("") (H3 GAP)
  PASS  erigon: REJECT — ErrUnexpectedRequests (H3 enforced)

[Case D'] Pre-Prague block; requestsHash = arbitrary 0xdead…
  PASS  geth: REJECT (branch 1 — value mismatch, NOT a gating check)
  PASS  erigon: REJECT — ErrUnexpectedRequests (H3 enforced)

[Case D''] Pre-Prague block; requestsHash = CalcRequestsHash([][]byte{}); res.Requests=nil
  PASS  geth: ACCEPT — H3 gap also fires for [][]byte{}
  PASS  erigon: REJECT — ErrUnexpectedRequests

[source absence] Header validator omits Prague fork-gating
  NOTE  vendor/go-ethereum/consensus/beacon/consensus.go:244-290
        validates Shanghai/Cancun/Amsterdam fork-gated header fields
        but contains zero references to `RequestsHash` —
        confirmed by `grep -rn RequestsHash vendor/go-ethereum/consensus/`
        returning no matches at 2026-12-14.

Done. Checks: 20  Failures: 0
```

## Conclusion

On the **2026-12-13** client pins:

1. **T2.1 (H2: Prague+ required `requestsHash`) is closed across all six clients**: `besu` joined the strict set at both the header layer (`RequestsHashPresentValidationRule`) and processor layer (`AbstractBlockProcessor.java:441-447`), matching `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`, and `geth` (`block_validator.go:180-182`).
2. **T2.2 (H3: pre-Prague disallowed `requestsHash`) remains an active 2-vs-4 split (`splits: [besu, geth]`)**:
   - **ethrex** remediated its May 2026 H3 gap via `validate_block_pre_execution` (`validate_cancun_header_fields` / `validate_pre_cancun_header_fields` returning `InvalidBlockHeaderError::RequestsHashPresent`), joining `erigon`, `reth`/`evm2`, and `nethermind` as strict bidirectional validators.
   - **geth** still omits `RequestsHash` from `consensus/beacon/consensus.go:244-289`, accepting pre-Prague blocks carrying `RequestsHash = sha256("")`.
   - **besu** still lacks a pre-Prague `NoRequestsHashRule` and skips `optionalRequestsHash` in `AbstractBlockProcessor.java:440` when `maybeRequests.isEmpty()`, accepting pre-Prague blocks carrying any `requestsHash`.
3. **Impact**: `synthetic-state` — post-Pectra mainnet produces no pre-Prague EL slots, so T2.2 has no canonical mainnet trigger, but remains live on crafted Cancun/pre-Prague fixtures or custom pre-Prague chains.
