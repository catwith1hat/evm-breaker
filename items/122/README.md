---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-14
builds_on: [108, 121]
eips: [EIP-4788]
splits: [besu]
# main_md_summary: `parentBeaconBlockRoot` absent from header: besu still lacks fork-gating check (nethermind closed its validator gap on 2026-12-13 pins); besu silently skips EIP-4788, state diverges on subsequent blocks
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 122: Block header `parentBeaconBlockRoot` fork-gating at Prague

## Summary

EIP-4788 (Cancun+, Prague-active; `vendor/EIPs/EIPS/eip-4788.md:46-80, 238-247`) specifies:

> "Beginning at the execution timestamp `FORK_TIMESTAMP`, execution clients **MUST** extend the header schema with an additional field: the `parent_beacon_block_root`. ... When verifying a block, execution clients **MUST** ensure the root value in the block header matches the one provided by the consensus client."
>
> "At the start of processing any execution block where `block.timestamp >= FORK_TIMESTAMP` (i.e. before processing any transactions), call `BEACON_ROOTS_ADDRESS` as `SYSTEM_ADDRESS` with the 32-byte input of `header.parent_beacon_block_root`, a gas limit of `30_000_000`, and `0` value."

The audit verifies the same fork-gating axes as items #108 (`requestsHash`) and #121 (`withdrawalsRoot`):

1. **H1**: validation of value when present. EIP-4788 treats the value as opaque at the EL (set by CL); no EL content check beyond genesis `0x0`.
2. **H2**: Cancun+ blocks MUST have `parentBeaconBlockRoot`.
3. **H3**: pre-Cancun blocks MUST NOT have `parentBeaconBlockRoot`.

A permissive client accepts malformed blocks that strict clients reject. For `parentBeaconBlockRoot`, the permissive case has a deeper consequence than header-hash mismatch alone: the EIP-4788 system call is silently skipped, so the beacon-roots storage contract is NOT updated — producing **state divergence on subsequent blocks** that read the storage.

**2026-12-14 re-verification summary — still active 5-vs-1 divergence (`splits: [besu]`)**:

- **Strict at consensus-validator layer (5)**:
  - `geth` (`vendor/go-ethereum/consensus/beacon/consensus.go:253-270`, `consensus/ethash/consensus.go:282-283`)
  - `erigon` (`vendor/erigon/execution/protocol/misc/eip4844.go:129-154`, called from `merge.go:371-376` and `ethash/rules.go:234-236`)
  - `reth` / `evm2` (`vendor/reth/crates/ethereum/consensus/src/lib.rs:223-238` + `vendor/reth/crates/consensus/common/src/validation.rs:246-254`; H2 also independently enforced at pre-execution in `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:272-294` via `BlockValidationError::MissingParentBeaconBlockRoot`)
  - `ethrex` (`vendor/ethrex/crates/common/types/block.rs:963-965, 1015-1017, 1044-1046`, dispatched from `vendor/ethrex/crates/common/validation.rs:46-59`; H2 also guarded in LEVM `crates/vm/backends/levm/mod.rs:19270-19272`)
  - `nethermind` (**remediated validator gap since May 2026**): added `ValidateParentBeaconBlockRoot` in `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs:110, 145-163`, while `HeaderDecoder.cs:74-81` transitioned to `if (fields.HasNext)` optional-field RLP decoding.
- **Permissive at all protocol/RLP layers (1)**: `besu`.
  - Although Besu added `RequestsHashPresentValidationRule` (Prague) and `SlotNumberPresentValidationRule` (Amsterdam) in `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockHeaderValidator.java:145-159`, it STILL has no `parentBeaconBlockRoot` presence/absence rule in `MainnetBlockHeaderValidator` or `MainnetProtocolSpecs`.
  - `BlockHeader.java:353-354, 420-421` still uses optional-field RLP decoding (`parentBeaconBlockRoot = !headerRlp.isEndOfCurrentList() ? headerRlp.readBytes32() : null`), and `CancunPreExecutionProcessor.process` (`CancunPreExecutionProcessor.java:36-41`, inherited by `PraguePreExecutionProcessor.java:58`) still uses `.getParentBeaconBlockRoot().ifPresent(...)` to silently skip EIP-4788 when `parentBeaconBlockRoot` is absent.

**Historical May 2026 context**: On the May 2026 pins (`geth v1.17.2-107`, `erigon v3.4.0-646`, `besu 26.5.0-20`, `nethermind 1.38.0-unstable`, `revm bd898624` / `reth v2.2.0-26`, `ethrex v10.0.0-9`), the split was already 5-vs-1 (`besu` permissive), with `nethermind` rejecting only at the strict field-count RLP decoder rather than in `HeaderValidator`. A live blockchain-test run against `items/122/fixture/test_parentBeaconBlockRoot_missing.json` (2026-05-02) confirmed only `besu` accepted the malformed 19-field Cancun block. On the 2026-12-13 pins, `nethermind` upgraded to full validator-layer strictness, `reth` migrated from `revm` to `evm2 v1.0.0` (which enforces H2 inside `evm2` itself as well as H2/H3 in `reth-ethereum-consensus`), and `besu` remains uniquely permissive.

**Engine-API non-exploitability**: `engine_newPayloadV3` (and V4+) takes `parentBeaconBlockRoot` as a separate third parameter outside `ExecutionPayloadV3`. Receiving ELs construct the header by combining payload fields with this parameter, then verify `payload.blockHash` matches the hash over the complete header (`vendor/go-ethereum/beacon/engine/types.go:462`, `vendor/besu/.../EngineNewPayloadV3.java:97-111, 146`, `vendor/nethermind/.../ExecutionPayloadV3.cs:49`, `vendor/reth/crates/ethereum/evm/src/lib.rs:562`). Any proposer omitting `parentBeaconBlockRoot` produces a 19-field header hash that never matches the EL's reconstructed 20-field header hash, so all clients reject on hash mismatch before fork-gating runs. Impact therefore remains `synthetic-state`.

## Question

For block header `parentBeaconBlockRoot` fork-gating across Cancun+ / Prague / Osaka EL fork targets, do all six clients agree on:

1. No value validation at the EL (the value is opaque, set by CL)?
2. Rejecting Cancun+ blocks lacking `parentBeaconBlockRoot`?
3. Rejecting pre-Cancun blocks with `parentBeaconBlockRoot` present?

## Hypotheses

- **H1.** All six accept any `parentBeaconBlockRoot` value when present (no value validation at EL, aside from Cancun genesis `0x0`).
- **H2.** All six reject Cancun+ blocks lacking `parentBeaconBlockRoot`.
- **H3.** All six reject pre-Cancun blocks with `parentBeaconBlockRoot`.
- **H4.** Per items #108 / #121, the strict/permissive set varies by field. Predict: this audit reveals a different split.

## Findings

H1 satisfied (no value validation at EL). **H2 partially satisfied (5/6 strict)**, **H3 partially satisfied (5/6 strict)**. H4 confirmed: `besu` remains the sole permissive client on `parentBeaconBlockRoot`.

### geth

`vendor/go-ethereum/consensus/beacon/consensus.go:252-270`:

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

- `vendor/go-ethereum/core/types/block.go:98` and `gen_header_rlp.go`: `ParentBeaconRoot *common.Hash` carries `rlp:"optional"`, so RLP decode yields `nil` when omitted; the consensus header validator rejects it.
- `vendor/go-ethereum/consensus/ethash/consensus.go:282-283` and `consensus/clique/clique.go:309-310` also reject `header.ParentBeaconRoot != nil` pre-Cancun.
- `vendor/go-ethereum/core/state_processor.go:399-431`: `ProcessBeaconBlockRoot(beaconRoot common.Hash, evm *vm.EVM, blockAccessList *bal.ConstructionBlockAccessList)` (note: gained the 3rd `blockAccessList` parameter in Amsterdam/EIP-7928 since May 2026) forwards `beaconRoot[:]` directly as calldata with no content validation (H1).
- ✓ H2 (Cancun+ required): `consensus/beacon/consensus.go:264-266`.
- ✓ H3 (pre-Cancun disallowed): `consensus/beacon/consensus.go:260-261`.

**geth strict bidirectional** at the beacon engine header validator.

### besu

`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/blockhash/CancunPreExecutionProcessor.java:32-41` (inherited by `PraguePreExecutionProcessor.java:32, 58`):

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

**Still permissive on the 2026-12-13 pin.** Uses `.ifPresent(...)` — silently skips EIP-4788 if `parentBeaconBlockRoot` is absent. No error raised.

RLP header decoding in `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/BlockHeader.java:353-354` (and `420-421`) reads post-EIP-1559 trailing fields optionally:

```java
    final Bytes32 parentBeaconBlockRoot =
        !headerRlp.isEndOfCurrentList() ? headerRlp.readBytes32() : null;
```

So a 19-field Cancun header decodes cleanly with `getParentBeaconBlockRoot() == Optional.empty()`.

In `vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockHeaderValidator.java:108-159` and `MainnetProtocolSpecs.java:687, 752, 843, 944-945, 1188-1189`:

- `noBlobBlockHeaderValidator` (Shanghai, `MainnetBlockHeaderValidator.java:129-135`) adds only `NoBlobRule` (`header.getBlobGasUsed().isEmpty() && header.getExcessBlobGas().isEmpty()`, `NoBlobRule.java:26`), with no `parentBeaconBlockRoot` absence check (`mergeBlockHeaderValidator` for Paris lacks even `NoBlobRule`).
- `blobAwareBlockHeaderValidator` (Cancun, `:137-143`) adds only `BlobGasValidationRule` (`excessBlobGas`/`blobGasUsed` presence & calculation, `BlobGasValidationRule.java:47-50`), with no `parentBeaconBlockRoot` presence check.
- `requestsAwareBlockHeaderValidator` (Prague/Osaka, `:145-151`) adds `RequestsHashPresentValidationRule` (added since May 2026), and `slotNumberAwareBlockHeaderValidator` (Amsterdam, `:153-159`) adds `SlotNumberPresentValidationRule`, yet neither checks `parentBeaconBlockRoot`.

The Engine API path (`vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/methods/engine/EngineNewPayloadV3.java:97-107, 146`) requires parameter index 2 (`parentBeaconBlockRootParameter`) via `requestContext.getRequiredParameter(2, Bytes32.class, FAIL_ON_UNKNOWN_BUT_NULL)` and injects it into `.parentBeaconBlockRoot(...)` before block-hash verification.

**besu remains permissive on H2/H3** at both RLP decode and protocol header validation — same pattern as May 2026, even though Besu added `RequestsHashPresentValidationRule` and `SlotNumberPresentValidationRule` in the interim.

### erigon

`vendor/erigon/execution/protocol/misc/eip4844.go:128-154`:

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

Invoked from `vendor/erigon/execution/protocol/rules/merge/merge.go:371-376`:

```go
	if !config.IsCancun(header.Time) {
		return misc.VerifyAbsenceOfCancunHeaderFields(header)
	}
	if err := misc.VerifyCancunHeaderFields(config, parent, header); err != nil {
		return err
	}
```

(`VerifyCancunHeaderFields` calls `VerifyPresenceOfCancunHeaderFields` at `eip4844.go:111`; `ethash/rules.go:234-236` also calls `VerifyAbsenceOfCancunHeaderFields`.) RLP decoding (`vendor/erigon/execution/types/block.go:492-502`) reads optional trailing fields (`if !s.MoreDataInList() { h.ParentBeaconBlockRoot = nil; return s.ListEnd() }`), so enforcement is at the consensus validator.

- ✓ H2 + H3.

**erigon strict bidirectional.**

### evm2

`reth` replaced `bluealloy/revm` with `alloy-rs/evm2` (`v1.0.0`). Both layers enforce strict validation:

1. **EVM / block-execution layer (`vendor/evm2`)**:
   `vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:272-294` (`pre_execution_system_call_state_changes`, invoked by `EthBlockExecutor::apply_pre_execution_changes` at `vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:479-487`):

   ```rust
   if spec_id.enables(SpecId::CANCUN) {
       let parent_beacon_block_root = system_calls
           .parent_beacon_block_root
           .ok_or(BlockValidationError::MissingParentBeaconBlockRoot)?;

       if block_number == 0 {
           if !parent_beacon_block_root.is_zero() {
               return Err(BlockValidationError::CancunGenesisParentBeaconBlockRootNotZero {
                   parent_beacon_block_root,
               }
               .into());
           }
       } else {
           let _ = execute_system_call(
               evm,
               block_state,
               stream_state,
               on_state_update,
               BEACON_ROOTS_ADDRESS,
               parent_beacon_block_root.0.into(),
           )?;
       }
   }
   ```

   Unlike `revm` (which delegated header presence checks to the harness) or `besu`'s `.ifPresent(...)` skip, `evm2` itself explicitly errors with `BlockValidationError::MissingParentBeaconBlockRoot` if `parent_beacon_block_root` is `None` at Cancun+ (H2). When present on non-genesis blocks, any 32-byte value is passed through to `BEACON_ROOTS_ADDRESS` (H1). Note that `evm2`'s standalone `eest` blockchain-test harness (`vendor/evm2/crates/eest/src/blockchaintest/execute.rs:592-594`) runs `executor.apply_pre_execution_changes()`, so missing `parent_beacon_block_root` at Cancun+ is rejected even in standalone `evm2` test execution; `eest`'s `validate_block_header` (`execute.rs:970-1014`) does not check H3 pre-Cancun `parent_beacon_block_root`, which is enforced by `reth` consensus below.

2. **Consensus-validator layer (`vendor/reth`)**:
   `vendor/reth/crates/ethereum/consensus/src/lib.rs:223-238`:

   ```rust
   // Ensures that EIP-4844 fields are valid once cancun is active.
   if self.chain_spec.is_cancun_active_at_timestamp(header.timestamp()) {
       if !self.skip_blob_gas_used_check {
           validate_4844_header_standalone(
               header,
               self.chain_spec
                   .blob_params_at_timestamp(header.timestamp())
                   .unwrap_or_else(BlobParams::cancun),
           )?;
       }
   } else if header.blob_gas_used().is_some() {
       return Err(ConsensusError::BlobGasUsedUnexpected)
   } else if header.excess_blob_gas().is_some() {
       return Err(ConsensusError::ExcessBlobGasUnexpected)
   } else if header.parent_beacon_block_root().is_some() {
       return Err(ConsensusError::ParentBeaconBlockRootUnexpected)
   }
   ```

   And `validate_4844_header_standalone` in `vendor/reth/crates/consensus/common/src/validation.rs:246-254`:

   ```rust
   pub fn validate_4844_header_standalone<H: BlockHeader>(
       header: &H,
       blob_params: BlobParams,
   ) -> Result<(), ConsensusError> {
       let blob_gas_used = header.blob_gas_used().ok_or(ConsensusError::BlobGasUsedMissing)?;

       if header.parent_beacon_block_root().is_none() {
           return Err(ConsensusError::ParentBeaconBlockRootMissing)
       }
   ```

   (`skip_blob_gas_used_check` defaults to `false` in `EthBeaconConsensus::new` at `lib.rs:66`; `vendor/reth/crates/ethereum/evm/src/lib.rs:562` forwards `payload.sidecar.parent_beacon_block_root()` to `evm2`.)

- ✓ H1, H2 (`reth` consensus + `evm2` pre-execution), H3 (`reth` consensus).

**reth / evm2 strict bidirectional.**

### ethrex

`vendor/ethrex/crates/common/validation.rs:46-59` dispatches per-fork header validation in `validate_block_pre_execution`:
- Prague+: `validate_prague_header_fields` (`vendor/ethrex/crates/common/types/block.rs:950-999`)
- Cancun: `validate_cancun_header_fields` (`vendor/ethrex/crates/common/types/block.rs:1003-1031`)
- Pre-Cancun: `validate_pre_cancun_header_fields` (`vendor/ethrex/crates/common/types/block.rs:1035-1060`)

From `vendor/ethrex/crates/common/types/block.rs:963-965, 1015-1017, 1044-1046`:

```rust
// In validate_prague_header_fields (line 963-965) and validate_cancun_header_fields (line 1015-1017):
    if header.parent_beacon_block_root.is_none() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootNotPresent);
    }

// In validate_pre_cancun_header_fields (line 1044-1046):
    if header.parent_beacon_block_root.is_some() {
        return Err(InvalidBlockHeaderError::ParentBeaconBlockRootPresent);
    }
```

Additionally, LEVM's `beacon_root_contract_call` (`vendor/ethrex/crates/vm/backends/levm/mod.rs:19270-19272`) independently guards H2 with `.ok_or_else(|| EvmError::Header("parent_beacon_block_root field is missing".to_string()))?`.

- ✓ H2: explicit `parent_beacon_block_root.is_none() → ParentBeaconBlockRootNotPresent`.
- ✓ H3: explicit `parent_beacon_block_root.is_some() → ParentBeaconBlockRootPresent`.

**ethrex strict bidirectional** for `parentBeaconBlockRoot`.

### nethermind

**Changed since May 2026 — consensus-validator gap remediated.**

In May 2026 (`1.38.0-unstable`), `HeaderValidator.cs` lacked `ValidateParentBeaconBlockRoot`, and Nethermind rejected 19-field Cancun headers only because its RLP header decoder enforced per-fork field counts.

On the 2026-12-13 pin (`2.4.0-preview-g73e998f1ba`):
1. `vendor/nethermind/src/Nethermind/Nethermind.Serialization.Rlp/HeaderDecoder.cs:74-81` now decodes trailing header fields optionally via `if (fields.HasNext)`:
   ```csharp
   if (fields.HasNext) blockHeader.BaseFeePerGas = fields.DecodeUInt256<TCanonicalChecks>();
   if (fields.HasNext) blockHeader.WithdrawalsRoot = fields.DecodeKeccak();
   if (fields.HasNext) blockHeader.BlobGasUsed = fields.DecodeULong<TCanonicalChecks>();
   if (fields.HasNext) blockHeader.ExcessBlobGas = fields.DecodeULong<TCanonicalChecks>();
   if (fields.HasNext) blockHeader.ParentBeaconBlockRoot = fields.DecodeKeccakOrNull();
   if (fields.HasNext) blockHeader.RequestsHash = fields.DecodeKeccakOrNull();
   if (fields.HasNext) blockHeader.BlockAccessListHash = fields.DecodeKeccakOrNull();
   if (fields.HasNext) blockHeader.SlotNumber = fields.DecodeULong<TCanonicalChecks>();
   ```
2. `vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/HeaderValidator.cs:110, 145-163` now explicitly invokes `ValidateParentBeaconBlockRoot(header, spec, ref error)`:
   ```csharp
   protected virtual bool ValidateParentBeaconBlockRoot(BlockHeader header, IReleaseSpec spec, ref string? error)
   {
       if (spec.IsBeaconBlockRootAvailable)
       {
           if (header.ParentBeaconBlockRoot is null)
           {
               if (_logger.IsWarn) _logger.Warn("ParentBeaconBlockRoot field is not set.");
               error = BlockErrorMessages.MissingParentBeaconBlockRoot;
               return false;
           }
       }
       else if (header.ParentBeaconBlockRoot is not null)
       {
           if (_logger.IsWarn) _logger.Warn("ParentBeaconBlockRoot field should not have value.");
           error = BlockErrorMessages.ParentBeaconBlockRootNotEnabled;
           return false;
       }
       return true;
   }
   ```
3. `vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:28-30` retains its defensive `header.ParentBeaconBlockRoot is not null` guard, which is now unreachable with `null` on validated Cancun+ blocks.
4. Engine API (`vendor/nethermind/src/Nethermind/Nethermind.Consensus/Producers/PayloadAttributes.cs:340` and `Nethermind.Merge.Plugin/Data/ExecutionPayloadV3.cs:49`) also validates/assigns `ParentBeaconBlockRoot`.

- ✓ H2 (Cancun+ required): `HeaderValidator.cs:147-154`.
- ✓ H3 (pre-Cancun disallowed): `HeaderValidator.cs:156-161`.

**nethermind is now strict bidirectional at the consensus-validator layer.**

## Cross-reference table

| Hypothesis                                    | reth / evm2                                                                                                     | geth                                                                  | erigon                                                                 | ethrex                                                                               | nethermind                                                          | besu                                                                                  |
|-----------------------------------------------|-----------------------------------------------------------------------------------------------------------------|-----------------------------------------------------------------------|------------------------------------------------------------------------|--------------------------------------------------------------------------------------|---------------------------------------------------------------------|---------------------------------------------------------------------------------------|
| H1: no EL value validation                    | ✓                                                                                                               | ✓                                                                     | ✓                                                                      | ✓                                                                                    | ✓                                                                   | ✓                                                                                     |
| H2: Cancun+ required                          | ✓ `reth` `validation.rs:252-254` (`ParentBeaconBlockRootMissing`) + `evm2` `execution.rs:273-275`              | ✓ `consensus.go:264-266` (`header is missing beaconRoot`)            | ✓ `eip4844.go:136-138` (`header is missing parentBeaconBlockRoot`)     | ✓ `block.rs:963-965, 1015-1017` (`ParentBeaconBlockRootNotPresent`)                  | ✓ `HeaderValidator.cs:147-154` (`MissingParentBeaconBlockRoot`)     | **✗ NOT enforced** (`.ifPresent(...)` skip + optional-field RLP decoder)              |
| H3: pre-Cancun disallowed                     | ✓ `reth` `lib.rs:236-238` (`ParentBeaconBlockRootUnexpected`)                                                   | ✓ `consensus.go:260-261` (`invalid parentBeaconRoot`)                | ✓ `eip4844.go:150-152` (`invalid parentBeaconBlockRoot before fork`)   | ✓ `block.rs:1044-1046` (`ParentBeaconBlockRootPresent`)                              | ✓ `HeaderValidator.cs:156-161` (`ParentBeaconBlockRootNotEnabled`)  | **✗ NOT enforced** (no `parentBeaconBlockRoot` absence check in validator or decoder) |
| Layer of strict enforcement (where applicable)| consensus validator (`reth`) + pre-execution (`evm2` H2)                                                        | consensus validator                                                   | consensus validator                                                    | consensus validator (+ LEVM H2 guard)                                                | consensus validator (upgraded from RLP-only in May 2026)            | none                                                                                  |

### Strictness tiers (2026-12-13 pins)

| Tier                                | Clients                                      |
|-------------------------------------|----------------------------------------------|
| Strict at consensus-validator layer | geth, erigon, ethrex, reth / evm2, nethermind|
| Permissive at all layers            | besu                                         |

## Empirical tests

### Live fixture reproduction (historical May 2026 run, `items/122/fixture/`)

Fixture `items/122/fixture/test_parentBeaconBlockRoot_missing.json` (generated by `items/122/fixture/gen_fixture.py`, verified importable with `python3` on 2026-12-14) — a Cancun block whose RLP header has 19 fields (all through `excessBlobGas`, `parentBeaconBlockRoot` intentionally omitted). On the 2026-05-02 six-client runner execution:

| Client     | Runner                               | Result   | May 2026 mechanism (2026-12-13 status note)                                                                               |
|------------|--------------------------------------|----------|---------------------------------------------------------------------------------------------------------------------------|
| geth       | `build/bin/evm blocktest`            | **PASS** | rejected — `"header is missing beaconRoot"` (unchanged at `consensus/beacon/consensus.go:264-266`)                        |
| erigon     | `build/bin/evm blocktest`            | **PASS** | rejected — `"header is missing parentBeaconBlockRoot"` (unchanged at `protocol/misc/eip4844.go:136-138`)                  |
| revme/reth | `revme blockchaintest`               | **PASS** | rejected (2026-12-13: `reth` `validate_4844_header_standalone` and `evm2` `MissingParentBeaconBlockRoot` both reject)    |
| ethrex     | `ef_tests/blockchain cargo test`     | **PASS** | rejected — `ParentBeaconBlockRootNotPresent` (unchanged at `common/types/block.rs:1015-1017`)                             |
| nethermind | `Nethermind.Test.Runner --blockTest` | **PASS** | May 2026 rejected at RLP decode; 2026-12-13 rejects at `HeaderValidator.ValidateParentBeaconBlockRoot`                    |
| **besu**   | `evmtool block-test`                 | **FAIL** | **accepted** — optional-field decoder sets `null`, `.ifPresent(...)` skips EIP-4788 silently (unchanged on 2026-12-13)    |

### Go probe against `vendor/go-ethereum` (2026-12-14 run)

Running the May 2026 `items/122/probe/check_beacon_root_gating.go` unmodified against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`) initially failed compilation because EIP-7928 added a third `*bal.ConstructionBlockAccessList` parameter to `core.ProcessBeaconBlockRoot` (`vendor/go-ethereum/core/state_processor.go:399`):

```
# command-line-arguments
../../items/122/probe/check_beacon_root_gating.go:170:45: not enough arguments in call to core.ProcessBeaconBlockRoot
	have (common.Hash, *vm.EVM)
	want (common.Hash, *vm.EVM, *bal.ConstructionBlockAccessList)
```

After updating the call site in `items/122/probe/check_beacon_root_gating.go:170` to pass `nil` (valid for the probe's pre-Amsterdam `PragueTime = 0` chain config, where `evm.GetRules().IsAmsterdam` is `false`), `cd vendor/go-ethereum && go run ../../items/122/probe/check_beacon_root_gating.go` passed 10/10 checks:

```
[Case A / H1] Cancun + parentBeaconBlockRoot present (any 32-byte value)
  PASS  ACCEPT (any value passes — H1: no EL value validation)
  PASS  ACCEPT for arbitrary 32-byte value (no value-set restriction)
  PASS  ACCEPT for all-zero 32-byte value (no value-set restriction)

[Case B / H2] Cancun + parentBeaconBlockRoot absent → "header is missing beaconRoot"
  PASS  REJECT "header is missing beaconRoot" (got: header is missing beaconRoot)

[Case C / H3] pre-Cancun + parentBeaconBlockRoot present → "invalid parentBeaconRoot"
  PASS  REJECT "invalid parentBeaconRoot" (got: invalid parentBeaconRoot, have 0xdeadbeef00000000000000000000000000000000000000000000000000000000, expected nil)

[Case D / N1.2] pre-Cancun + parentBeaconBlockRoot absent → ACCEPT
  PASS  ACCEPT (canonical pre-Cancun)

[H1 explicit] core.ProcessBeaconBlockRoot accepts any 32-byte value (no EL validation)
  PASS  ProcessBeaconBlockRoot accepts root[0] = 0xdeadbeef… without panic
  PASS  ProcessBeaconBlockRoot accepts root[1] = 0xfeedface… without panic
  PASS  ProcessBeaconBlockRoot accepts root[2] = 0x00000000… without panic
  PASS  ProcessBeaconBlockRoot accepts root[3] = 0xffffffff… without panic

Done. Checks: 10  Failures: 0
```

### F-vectors

#### F1 — Cancun+ block missing `parentBeaconBlockRoot` (RLP-import path)

- **Pre-state**: any canonical Cancun-or-Prague chain at the relevant fork timestamp.
- **Trigger**: synthetic block with 19-field RLP header (all fields up through `excessBlobGas`, `parentBeaconBlockRoot` intentionally omitted — concrete RLP in `items/122/fixture/test_parentBeaconBlockRoot_missing.json`).
- **Per-client expected outcome**:
  - geth: reject — `consensus/beacon/consensus.go:264-266` `"header is missing beaconRoot"`.
  - erigon: reject — `execution/protocol/misc/eip4844.go:136-138` `"header is missing parentBeaconBlockRoot"`.
  - besu: **accept** — optional-field RLP decoder sets field to `Optional.empty()`; `CancunPreExecutionProcessor` skips EIP-4788 via `.ifPresent(...)`. EIP-4788 system call NOT executed — beacon-roots storage NOT updated.
  - nethermind: reject — `HeaderValidator.cs:147-154` `BlockErrorMessages.MissingParentBeaconBlockRoot`.
  - ethrex: reject — `common/types/block.rs:963-965, 1015-1017` `ParentBeaconBlockRootNotPresent`.
  - reth / evm2: reject — `reth` `validation.rs:252-254` `ParentBeaconBlockRootMissing` (and `evm2` `execution.rs:273-275` `MissingParentBeaconBlockRoot`).
- **Divergence claim**: 5-vs-1 split (`splits: [besu]`). Header hash for the synthetic 19-field-header block computed by besu matches the proposer's; the other 5 reject. On besu, the EIP-4788 beacon-roots storage is NOT updated for this block, so subsequent blocks reading the storage observe stale state.

#### F2 — pre-Cancun block carrying `parentBeaconBlockRoot`

- **Pre-state**: a Paris-or-Shanghai chain at the relevant timestamp.
- **Trigger**: synthetic block with header that includes `parentBeaconBlockRoot` despite pre-Cancun fork (at Paris, `mergeBlockHeaderValidator` does not run `NoBlobRule`; at Shanghai, `NoBlobRule` catches non-empty blob fields if populated, but no rule checks `parentBeaconBlockRoot`).
- **Per-client expected outcome**:
  - geth: reject — `consensus/beacon/consensus.go:260-261` `"invalid parentBeaconRoot"`.
  - erigon: reject — `execution/protocol/misc/eip4844.go:150-152` `"invalid parentBeaconBlockRoot before fork"`.
  - besu: **accept** (if blob fields do not trigger `NoBlobRule`, e.g., Paris).
  - nethermind: reject — `HeaderValidator.cs:156-161` `BlockErrorMessages.ParentBeaconBlockRootNotEnabled`.
  - ethrex: reject — `common/types/block.rs:1044-1046` `ParentBeaconBlockRootPresent`.
  - reth / evm2: reject — `reth` `lib.rs:236-238` `ParentBeaconBlockRootUnexpected`.
- **Divergence claim**: 5-vs-1 split on synthetic pre-Cancun blocks.

#### F3 — State propagation across a permissive-accepted block

- **Pre-state**: Cancun+ chain, beacon-roots storage contract (`0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`) pre-deployed.
- **Trigger sequence**:
  1. Block N: F1's malformed block omitting `parentBeaconBlockRoot`. `besu` accepts; the other 5 reject.
  2. Block N+1 (canonical): a contract reads beacon-root storage for the timestamp slot of block N.
- **Per-client expected outcome**:
  - On besu: storage at `block_N.timestamp % 8191` and `+ 8191` is **stale** (was not updated for block N because EIP-4788 was skipped). Contract reads a prior block's value or zero.
  - On strict clients: block N was rejected, so block N+1 cannot be built on the same chain.
- **Divergence claim**: state-root divergence on subsequent blocks observable by any contract reading the EIP-4788 beacon-roots contract.

## Conclusion

**Active dormant 5-vs-1 divergence (`splits: [besu]`) confirmed on 2026-12-13 client pins.**

- **Strict at consensus-validator layer (5)**: `geth`, `erigon`, `ethrex`, `reth` / `evm2`, and `nethermind` (which closed its May 2026 validator gap by adding `HeaderValidator.ValidateParentBeaconBlockRoot`).
- **Permissive at all layers (1)**: `besu` (uniquely). Even after adding `RequestsHashPresentValidationRule` and `SlotNumberPresentValidationRule` in `MainnetBlockHeaderValidator.java`, `besu` still has no presence/absence rule for `parentBeaconBlockRoot` and still skips EIP-4788 silently via `.ifPresent(...)` in `CancunPreExecutionProcessor.java:36-41`.

In canonical CL → EL flow (`engine_newPayloadV3`+), `parentBeaconBlockRoot` is passed as a separate RPC parameter and reconstructed into the 20-field header by every EL before `blockHash` verification, so a malformed block omitting the field fails the hash check before fork-gating runs. The bug therefore cannot propagate through canonical Engine API traffic on mainnet and remains classified as `synthetic-state` (reachable via RLP block import / blockchain-test fixtures / custom synthetic blocks), where `besu`'s silent EIP-4788 skip produces state divergence on subsequent blocks.
