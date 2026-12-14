---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [160, 172, 173, 174, 175, 189]
eips: [EIP-161, EIP-2935, EIP-4788, EIP-4895, EIP-7002, EIP-7251, EIP-7702, EIP-7928, EIP-8037, EIP-8298]
splits: [geth, besu, ethrex, nethermind]
# main_md_summary: Parallel BAL state-root shortcuts skip change-free entries, causing a 4-vs-2 synthetic-state split (geth/besu/ethrex/nethermind reject valid EIP-161 empty-account touches vs erigon/reth accept); geth alone fails same-index A->B->A cancellation at index 0/N+1 (1-vs-5 synthetic-state); erigon/nethermind accept unfork-gated 3-element EIP-8298 CodeChange in Amsterdam RLP (contained).
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 209: EIP-7928 BAL strict RLP validation, byte caps at 200M gas, >65,535 account changes, and no-fallback parallel BAL parity

## Summary

We audited all six Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) at the 2026-12-13 Glamsterdam/Amsterdam pins against `vendor/EIPs/EIPS/eip-7928.md` across eight post-May-2026 Block Access List (BAL) validation, sizing, and no-fallback parallel-execution surfaces:

1. **No-fallback parallel BAL state-root EIP-161 empty-account skip — 4-vs-2 `synthetic-state` split (`splits: [geth, besu, ethrex, nethermind]`):** When parent state contains a pre-existing EIP-161 empty account `E` (`nonce=0, balance=0, codeHash=EMPTY, storageRoot=EMPTY_TRIE_HASH`) touched without state mutation (e.g., 0-value `CALL` to `E`), EIP-161 deletes `E` while its canonical BAL entry is change-free (`[E, [], [], [], [], []]`). Because `geth` (`ApplyBlockAccessList`), `besu` (`BalStateRootCommitter`), `ethrex` (`synthesize_bal_updates`), and `nethermind` (`ScopeBalApplier`) skip change-free BAL entries during parallel BAL state-root computation and have **no sequential fallback** on state-root mismatch, all four leave `E` in the trie and **reject the valid block**. Only `erigon` (`HasAmbiguousBaseAccount` -> `calcModeIncremental`) and `reth` (`SparseTrieStateRootJob::verified_sparse_outcome` -> `compute_serial`) detect the ambiguity/mismatch and **accept**. Live `geth` probe confirms `parRoot != seqRoot`.
2. **Same-index multi-commit `A -> B -> A` cancellation at index `0` or `N+1` (`evm2#727`-class) — 1-vs-5 `synthetic-state` split (`splits: [geth]`):** `besu`, `erigon`, `evm2`/`reth`, `ethrex`, and `nethermind` all cancel `A -> B -> A` round-trips across multiple system calls or withdrawals sharing index `0` or `N+1`. **`geth` alone fails to cancel**: `PreExecution` and `PostExecution` invoke separate `Prepare -> Finalise -> ConstructionBlockAccessList.Merge` cycles per sub-call; `finaliseAmsterdam` resets the journal (discarding baseline `A`), and `Merge` (`core/types/bal/bal.go:158-195`) blindly overwrites colliding `(slot, txIdx)` / `txIdx` entries with `A`, emitting spurious `[0, A]`/`[N+1, A]` changes instead of demoting to `storage_reads`/no-op. Confirmed live against `geth`'s `StateDB`.
3. **Unfork-gated 3-element EIP-8298 (`SETCODEFROM`) `CodeChange` in Amsterdam BAL RLP — 2-vs-4 `contained` split (`erigon`, `nethermind`):** `erigon` (`block_access_list.go:669-708`) and `nethermind` (`CodeChangeDecoder.cs:25-45`) unconditionally decode 3-element `[index, b"", <32B hash>]` tuples without gating on Bogota/EIP-8298, returning `SYNCING` on orphan Amsterdam `engine_newPayloadV5` where `geth`, `besu`, `reth`, and `ethrex` immediately return `INVALID` (`latestValidHash: null`). Contained once parent is known because Amsterdam execution never emits code adoption.
4. **Hardcoded BAL byte caps at 200M gas — 6-of-6 clean in consensus/RLP:** Erigon's old 10 MiB BAL cap is removed; no client enforces a hardcoded BAL byte cap in consensus decoding. Remaining transport/P2P cliffs are non-consensus: Engine HTTP is `128 MiB` in 5 clients vs `32 MiB` in `erigon` (~16 MiB raw hex); Engine WS is `32 MiB` in `geth` and `erigon`; P2P `eth/71`/`snap/2` caps messages at `10 MiB` (`geth`, `besu`, `erigon`, `reth`) or `16 MiB` RLPx (`ethrex`, `nethermind`). A maximal 200M-gas BAL (`100,000` items) measures ~3.15–7 MiB, below all Engine/P2P caps.
5. **`> 65,535` changes per account & integer widths — 6-of-6 clean on `u16` removal:** All six clients widened `BlockAccessIndex` to `uint32` (`u64` in `reth`/`evm2`) and allow `> 65,535` per-account changes (`nethermind` enforces `ChangesLimit = 83,336` at default 1B `MaxGasLimit`).
6. **Strict BAL RLP & `engine_newPayloadV5` error codes — 6-of-6 agree on headline rules (`contained` quirks):** All six enforce minimal-scalar RLP (rejecting 32-byte padded keys/values, `0x00`, omitted trailing fields, trailing outer bytes, empty `0x`), returning `-32602` for missing/`null` `blockAccessList` and `INVALID` (not `-32602`) for malformed RLP. Contained quirks: `reth` defers all structural BAL checks to post-execution hash comparison and splits `latestValidHash` (`null` parallel vs `parent_hash` sequential) on malformed EIP-7702 bytecode in `code_changes`; `besu` accepts unprefixed hex on `blockAccessList`; `besu`/`erigon`/`ethrex` return `INVALID` on malformed BAL RLP before `-38005` fork checks.
7. **Over-cap BAL (`bal_items > block_gas_limit / 2000`) — 6-of-6 strictly reject on canonical parallel and sequential paths:** Verified `ethrex` filters over-cap BALs to `None` (DoS guard forcing sequential replay) and still rejects post-execution via `validate_block_access_list_hash`. Contained gap: `geth`'s `ExecuteStatelessPayloadV5` skips `ValidateState` BAL checks (`stateless == true`); local builders in `geth`, `reth`, `ethrex` omit per-tx item budgeting.
8. **Reverted twin-code eviction (`ethrex#7579`), system-phase under-declaration (`ethrex#7122`), and EIP-7702 delegated target before balance/depth failure (`geth#35260`, `EIPs#11838`) — 6-of-6 aligned/fixed.**

Overall verdict: **`impact: synthetic-state`**, **`splits: [geth, besu, ethrex, nethermind]`**.

## Question

At the 2026-12-13 Amsterdam/Glamsterdam client pins (targeting Hoodi 200M gas), do all six execution clients agree on:
1. Absence of hardcoded BAL RLP byte-size caps that could reject valid 200M-gas blocks?
2. Handling `> 65,535` changes per account and `uint32` `BlockAccessIndex` widths without `u16` truncation?
3. Strict canonical BAL RLP decoding, structural invariants, and `engine_newPayloadV5` `INVALID` vs `-32602` error semantics?
4. Strict rejection of over-cap BALs (`bal_items > block_gas_limit / 2000`) across both parallel and sequential paths (including `ethrex` sequential fallback)?
5. Parallel-vs-sequential parity after sequential fallback removal in `besu`/`nethermind`/`geth` — specifically EIP-161 empty-account BAL state roots, reverted twin-code deployment eviction (`ethrex#7579`), pre/post-block system-phase under-declaration (`ethrex#7122`), same-index multi-commit `A -> B -> A` cancellation (`evm2#727`), and EIP-7702 delegated target BAL inclusion before balance/depth failure (`geth#35260`, `EIPs#11838`)?

## Hypotheses

- **H1 (Byte-size caps at 200M gas):** Some client still enforces a hardcoded 10 MiB BAL RLP byte limit in Engine API or RLP decoding, rejecting valid high-gas Hoodi blocks.
- **H2 (`u16` counter / index overflow):** Some client still uses `uint16`/`ushort` for `BlockAccessIndex` or per-account change counts, truncating or rejecting `> 65,535` entries.
- **H3 (Strict BAL RLP & fork-gating leaks):** Clients may diverge on 32-byte padded `uint256` keys/values, omitted trailing fields, empty `SlotChanges`, duplicates/overlaps, `index > len(txs)+1`, experimental Bogota extensions (EIP-8298 `CodeChange`), or `INVALID` vs `-32602` in `engine_newPayloadV5`.
- **H4 (Over-cap BAL sequential fallback bypass):** Filtering an over-cap BAL to fall back to sequential execution (e.g., `ethrex`) could accidentally accept an over-cap block if post-execution cap checks are skipped.
- **H5 (No-fallback parallel BAL state-root ambiguity):** Dropping sequential fallback on parallel BAL blocks causes clients whose BAL state-root applier skips change-free accounts to diverge on synthetic-state EIP-161 empty accounts touched without state diffs.
- **H6 (Twin-code eviction, system under-declaration, same-index `A -> B -> A`, EIP-7702 target order):** One or more clients remain unpatched on `ethrex#7579`, `ethrex#7122`, `evm2#727`, or `EIPs#11838`/`geth#35260`.

## Findings

Normative quotes from `vendor/EIPs/EIPS/eip-7928.md`:
- `:55`: `BlockAccessIndex = uint32  # Block access index (0 for pre-execution, 1..n for transactions, n+1 for post-execution)`.
- `:91`: *"All integer-typed fields (`StorageKey`, `StorageValue`, `Balance`, `Nonce` and `BlockAccessIndex`) MUST be RLP-encoded as unsigned integers in minimal big-endian form with no leading zero bytes... zero encodes as the empty byte string (`0x80`), storage key `1` encodes as `0x01`, and keys and values are never zero-padded to 32 bytes."*
- `:121-127`: `bal_items <= block_gas_limit // ITEM_COST`, `bal_items = storage_keys + addresses`, `ITEM_COST = 2000`.
- `:170` (`EIPs#11838`): *"The delegated address requires its own `access_cost` check before being accessed; if that gas check fails, the delegated address MUST NOT appear in the BAL. Otherwise both the original call target and the delegated address MUST appear in the BAL, including when the call subsequently fails its sender-balance (`sender_balance >= value`) or call-stack-depth check, since the delegation is resolved before those checks."*
- `:180-195`: Strictly sorted unique addresses, storage keys, and indices; disjoint `storage_changes` and `storage_reads`; every `SlotChanges` entry MUST contain at least one `StorageChange`.
- `:218, 235, 246, 257`: Writes/changes compare end-of-index value against immediately pre-index value; net-zero changes MUST NOT be recorded (unchanged storage writes appear in `storage_reads` unless written at another index).
- `:291, 415`: `engine_newPayloadV5` *"Returns `INVALID` if access list is malformed or doesn't match"*; indices *"MUST never be higher than `len(transactions) + 1`"*.

### geth

- **Surface 1 (Byte caps):** No BAL byte cap in consensus/RLP (`core/types/bal/bal_encoding.go:108-120`, `params/protocol_params.go:223` `BALItemCost = 2000`; EIP-7934 `MaxBlockSize = 8 MiB` at `core/block_validator.go:53-56` excludes BAL). Engine HTTP limit is `128 MiB` (`node/defaults.go:43`), **but** Engine WS omits `SetWebsocketReadLimit` (`node/rpcstack.go:352-366`), inheriting `wsDefaultReadLimit = 32 MiB` (`rpc/websocket.go:41`). P2P `eth/71` and `snap/2` enforce `maxMessageSize = 10 MiB` (`eth/protocols/eth/protocol.go:52`, `eth/protocols/snap/protocol.go:48`).
- **Surface 2 (`> 65,535` & widths):** Clean. `BlockAccessIndex` is `uint32` throughout (`bal.go:34-53`, `bal_encoding.go:148-223`, `bal_encoding_rlp_generated.go:119,178,211,244`); slices are unbounded. Minor 32-bit-host caveat: `int(last.BlockAccessIndex) > maxBALIndex` (`bal_encoding.go:191,290,302,314`, safe on 64-bit).
- **Surface 3 (Strict RLP & `NewPayloadV5`):** `bal_encoding_rlp_generated.go:78-271` uses `dec.ReadUint256`/`dec.Uint32`/`dec.Uint64`/`dec.ReadBytes`/`dec.ListEnd`, rejecting 32-byte padded scalars (`ErrCanonInt`), `0x00`, missing trailing fields (`rlp.EOL`), extra fields including 3-element EIP-8298 `CodeChange` (`errNotAtEOL`), trailing outer bytes (`ErrMoreThanOneValue`), and `0x` (`EOF`). `Validate()` (`bal_encoding.go:82-325`) enforces strict sorting/uniqueness, non-empty `SlotChanges` (`:182-184`), disjoint read/write sets (`:272-281`), `index <= blockTxCount + 1`, `len(NewCode) <= MaxCodeSizeAmsterdam` (`65536`, `:320`), and `ValidateSize`. `NewPayloadV5` (`eth/catalyst/api.go:959-989,1030-1065`; `beacon/engine/types.go:361-379,483-492`) checks `slotNumber == nil` and `checkFork` before decoding BAL, returning `-32602` for `BlockAccessList == nil` and `PayloadStatusV1{Status: "INVALID", LatestValidHash: nil}` for `"0x"` or malformed RLP.
- **Surface 4 (Over-cap BAL):** Enforced on both parallel and sequential canonical paths in `ValidateBody` (`core/block_validator.go:129`) and `ValidateState` (`:195`). **Stateless RPC gap (`contained`):** `ExecuteStatelessPayloadV5` (`eth/catalyst/witness.go:258-337` -> `core/stateless.go:71-77`) calls `ValidateState(..., stateless=true)`, returning early at `block_validator.go:166-168` before BAL hash/size validation.
- **Surface 5 (No-fallback parallel parity — CONFIRMED `synthetic-state` BUG):** `StateProcessor.Process` (`core/state_processor.go:69-74`) selects `processParallel` upfront with **no fallback** on error (`core/blockchain.go:2415-2428`). In `processParallel` (`core/state_processor_parallel.go:194-205`), `statedb.ApplyBlockAccessList` (`core/state/statedb_eip_7928.go:93-95`) skips `!entry.mutated()`:
  ```go
  if !entry.mutated() {
      continue
  }
  ```
  For a pre-existing EIP-161 empty account `E` touched by 0-value `CALL` (BAL `[E,[],[],[],[],[]]`), `ApplyBlockAccessList` leaves `E` in the trie, failing `ValidateState` (`block_validator.go:205`) with a state-root mismatch on a valid block.
- **Surface 6 (Twin-code eviction):** Immune. Code is stored per-`stateObject` (`core/state/state_object.go:592-603`), BAL/lookup maps are address-keyed, and `CodeDB` (`database_code.go:40-231`) is append-only.
- **Surface 7 (System-phase under-declaration):** Immune on canonical import (`processParallel:217-234,301-323` unconditionally replays `PreExecution`/`PostExecution` and verifies exact `local == *header.BlockAccessListHash` at `block_validator.go:192-194`).
- **Surface 8 (Same-index `A -> B -> A` — CONFIRMED `synthetic-state` BUG):** Within a single tx (`1..N`), `A -> B -> A` cancels cleanly. At index `0` (`PreExecution`, `state_processor.go:174-195,417-466`) and `N+1` (`PostExecution`, `:200-270,506-552`), each system call/withdrawal phase invokes a separate `Prepare -> Finalise -> ConstructionBlockAccessList.Merge`. `finaliseAmsterdam` (`core/state/statedb.go:909-976`) calls `s.clearInternal()` (wiping `journal` baselines), and `Merge` (`core/types/bal/bal.go:168-194`) blindly overwrites colliding `txIdx` entries (`existing[txIdx] = value; delete(acc.StorageReads, key)`), emitting spurious no-op `[0, A]`/`[N+1, A]` changes instead of cancelling.
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant (`geth#35260` merged). `makeCallVariantGasCallEIP8037` (`core/vm/operations_acl.go:505-519`) and `makeCallVariantGasCallEIP7702` (`:412-425`) call `recordDelegationAccess(evm, target)` (`:327-333`) immediately after the delegated target's `access_cost` check and **before** `evm.depth > 1024` and `CanTransfer` (`core/vm/evm.go:285-293,352-356,397,434`). Top-level EIP-2780 (`core/state_transition.go:1028-1055`) likewise gates `GetCode(target)` on `chargeRuntimeGas`.

### besu

- **Surface 1 (Byte caps):** No consensus BAL byte cap (`MainnetBlockValidator.java:201-208` 8 MiB EIP-7934 cap excludes BAL). Engine API defaults to `128 MiB` HTTP & Jackson `maxStringLength` (`JsonRpcConfiguration.java:43-52`, `BesuCommand.java:2115-2135`), though setting `--rpc-http-max-request-content-length` overrides both ports (`BesuCommand.java:2330-2333`). P2P enforces `10 MiB` (`RlpxConfiguration.java:28`, `DeFramer.java:133-151`, `EthServer.java:411-421`).
- **Surface 2 (`> 65,535` & widths):** Clean. `txIndex` is Java `long` decoded via 4-byte unsigned `readUnsignedIntScalar()` (`BlockAccessListDecoder.java:58-103`, `BytesValueRLPInput.java:353-356`) and encoded via `writeUnsignedInt` (`BlockAccessListEncoder.java:42-75`); `ArrayList`s have no `u16` limit.
- **Surface 3 (Strict RLP & `EngineNewPayloadV5`):** Strict canonical RLP (`lenient=false`, `shouldFitInputSizeExactly=true`, `BlockAccessListDecoder.java:41-115`), rejecting padded scalars, omitted/extra fields (including 3-element EIP-8298 `CodeChange`), trailing bytes, and `0x`. `MainnetBlockAccessListValidator.java:157,225-388` rejects empty `SlotChanges`, unsorted/duplicate entries, read+write overlap, and `txIndex > nbTransactions + 1`. `EngineNewPayloadV5.java:81-139` returns `-32602` (`INVALID_BLOCK_ACCESS_LIST_PARAMS`) for missing/`null`/non-hex and `INVALID` (`latestValidHash: null`) for `RLPException`. Contained quirks: `BlockAccessListJson.java:65-67` calls `Bytes.fromHexString` without requiring `"0x"` prefix; malformed BAL RLP returns `INVALID` before `validateForkSupported`; missing parent (`SYNCING`) defers semantic `MainnetBlockAccessListValidator` checks.
- **Surface 4 (Over-cap BAL):** `ITEM_COST = 2000L` (`AmsterdamGasCalculator.java:143,179-181`), `eip7928ItemCount()` (`BlockAccessList.java:81-88`). Enforced pre-execution (`MainnetBlockValidator.java:320-329`), post-execution on both parallel and sequential paths (`AbstractBlockProcessor.java:484-501`, `MainnetBlockAccessListValidator.java:94-119`), and during block building (`BlockAccessListItemBudgetTransactionSelector.java:62-78`).
- **Surface 5 (No-fallback parallel parity — CONFIRMED `synthetic-state` BUG):** Block-level sequential fallback is **dropped** when `isPerfectParallelizationEnabled() && blockAccessList.isPresent()` (default `true`): `MainnetParallelBlockProcessor.java:157-192` returns `shouldRerunSequentially() == false`. `BalStateRootCommitter.java:277-285` skips change-free entries:
  ```java
  for (final BlockAccessList.AccountChanges changes : accountLookup.accountChanges()) {
    if (changes.hasAnyChange()) {
      ...
    }
  }
  ```
  On a touched pre-existing EIP-161 empty account (`[E,[],[],[],[],[]]`), `BalStateRootCommitter` leaves `E` in the trie and throws `StateRootMismatchException` (`:133-135`), rejecting the valid block with no sequential rerun.
- **Surface 6 (Twin-code eviction):** Immune. Reverts in `StackedUpdater`, `JournaledUpdater`, and EVM v2 `TransactionJournalV2:255-261` are per-address; `BonsaiCodeCache` has no removal API; `CodeHashCodeStorageStrategy.removeFlatCode` (`:49-53`) is a no-op; `AccountHashCodeStorageStrategy` keys by `accountHash`.
- **Surface 7 (System-phase under-declaration):** Immune. Pre-exec (`AbstractBlockProcessor.java:207-237`) and post-exec (`:392-480`) always execute sequentially on live `worldState` into `blockAccessListBuilder`, checked via `balHash` at `:484-501`.
- **Surface 8 (Same-index `A -> B -> A`):** Fixed/clean. Index `0` and `N+1` use `sharedIndex = true` (`BlockAccessList.java:196-204`), capturing `indexStartAccounts` (`AccessLocationTracker.java:50,214-280`) and calling `removeChangesAt(txIndex)` (`BlockAccessList.java:224-265,440-448`) before re-applying net diffs.
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant in both EVM v1 (`AbstractCallOperation.java:236-292`) and EVM v2 (`AbstractCallOperationV2.java:235-286`): explicitly calls `accessList.get().addTouchedAccount(getTargetAddress(contractCode))` (`:250-263`) after `calculateCodeDelegationResolutionGas` passes and **before** `insufficientBalance` / `depth >= 1024` checks (`:276-292`). Top-level (`TopLevelTransactionSupport.java:123-147`) also gates target touch on `chargeAccountAccess`.

### erigon

- **Surface 1 (Byte caps):** Old 10 MiB BAL cap **removed** from BAL decoding/validation/Engine API (`execution/types/block_access_list.go`, `execution/engineapi/engine_server.go`). Remaining transport/wire caps: JSON-RPC HTTP/WS `MaxRequestContentLength = 32 MiB` (`rpc/http.go:49`, `rpc/websocket.go:53`, ~16 MiB raw hex payload+BAL), SSZ REST `64 MiB` (`sszrest_wire.go:35`), P2P `eth` `maxMessageSize = 10 MiB` (`p2p/protocols/eth/protocol.go:56`). EIP-7934 `MaxRlpBlockSize` (8 MiB) excludes BAL.
- **Surface 2 (`> 65,535` & widths):** Clean. All BAL indices are `uint32` (`block_access_list.go:220-244,544,584,624,677`); `VersionMap` uses `btree.Map[int, ...]` (`versionmap.go:150-167`); slices have no `u16` cap.
- **Surface 3 (Strict RLP & `NewPayloadV5` — CONFIRMED `contained` EIP-8298 leak):** Canonical minimal scalars (`s.ReadUint256`/`s.Uint64`/`s.Addr`/`s.Bytes`), exact trailing-byte checks, non-empty `SlotChanges`, strict sorting/uniqueness, `index <= len(txs)+1`, and read/write disjointness (`block_access_list.go:1239-1249`). **Unfork-gated EIP-8298 `CodeChange`:** `CodeChange.DecodeRLP` (`block_access_list.go:669-708`) accepts an optional 3rd 32-byte `CodeHash` field `[index, 0x80, hash]` without checking Bogota activation (`jump_table.go:106-130`), returning `SYNCING` on orphan Amsterdam `newPayloadV5` (rejected later during execution on known parent). In `NewPayloadV5` (`engine_server.go:477-572`), `BlockAccessList == nil` returns `-32602`, malformed RLP returns `INVALID` (nil RPC error) — ordered before `slotNumber == nil` (`-32602`) and `UnsupportedForkError` (`-38005`).
- **Surface 4 (Over-cap BAL):** `BalItemCost = 2000` (`block_access_list.go:189,1214-1226`) enforced streaming during decode (`blockAccessListDecodeBudget`), in `NewPayloadV5`, `InsertBlocks`, P2P fetcher, `builder/finish.go:81`, and post-execution `bal.Process` (`execution/bal/process.go:76-88,123`) on both multi-worker and 1-worker paths.
- **Surface 5 (Parallel BAL parity — IMMUNE on EIP-161 empty accounts):** `ExecV3` uses `parallelExecutor` + `VersionMap` with `BALDrivenCommitment = true` by default (`common/dbg/experiments.go:133`). Crucially, `computeBlockFromBAL` (`execution/stagedsync/committer.go:663-669`) invokes `vm.HasAmbiguousBaseAccount` (`execution/state/versionmap_access.go:296-314`):
  ```go
  if acc.Empty() && EIP161EmptyRemoval(eip161Enabled, isAura, addr) {
      return true, nil
  }
  ```
  When any BAL address is a pre-existing empty account in base state, Erigon automatically switches to `calcModeIncremental`, computing the state root from execution writes and **accepting** the valid block.
- **Surface 6 (Twin-code eviction):** Immune. `TransactionState` and `VersionMap` key code writes by `accounts.Address`; witness collector `recordCodeWrite` (`rpc/jsonrpc/debug_execution_witness.go:338-353`) guards against duplicate eviction.
- **Surface 7 (System-phase under-declaration):** Immune. Pre-block (`TxIndex = -1`, `execution/exec/txtask.go:489-521`) and post-block (`TxIndex = len(txs)`, `exec3_parallel.go:3438-3514` with `ts.StartAccessRecording()`) unconditionally record into `be.blockIO`, verified by `bal.Process` (`process.go:66-128`).
- **Surface 8 (Same-index `A -> B -> A`):** Immune. All pre-block syscalls share one `TransactionState`, and all post-block withdrawals + syscalls share one `TransactionState` (single `FinalizedWrites` per phase); `recordWriteStorage`/`applyWriteBalance`/`writeCode` cancel within-phase `A -> B -> A`.
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant. `makeCallVariantGasCallEIP7702` (`execution/vm/operations_acl.go:444-469`) checks `delegationGas` before loading `dd`; then `evm.call`/`CallCode`/`DelegateCall`/`StaticCall` (`execution/vm/evm.go:333,452,518,574`) calls `ResolveCode(addr, true)` -> `ts.getCode(dd)` (recording `dd` in `ts.reads.code` -> BAL) **before** `depth > 1024` and `CanTransfer`.

### evm2

`vendor/reth/Cargo.toml:452,463` and `Cargo.lock:3715-3755` pin `evm2 = "1.0.0"`, `alloy-eip7928 = "0.4.13"`, `alloy-rlp = "0.3.16"`.

- **Surface 1 (Byte caps):** No consensus BAL byte cap. Engine auth RPC allows `128 MiB` request / `750 MiB` response (`vendor/reth/crates/rpc/rpc-builder/src/auth.rs:302-318`); SSZ proxy allows `64 MiB` body (`engine_ssz_proxy.rs:72`). P2P `eth/71` & `snap/2` enforce `MAX_MESSAGE_SIZE = 10 MiB` (`eth-wire-types/src/message.rs:30`, `network/src/config.rs:286`) with no pre-truncation in `on_block_access_lists_request` (`eth_requests.rs:548-553`).
- **Surface 2 (`> 65,535` & widths):** Clean on `u16` (`BlockAccessIndex` wraps `u64`, `Vec<T>` change lists, zero `u16`). Because `u64` is wider than EIP-7928's `uint32`, an incoming BAL with `index > u32::MAX` decodes and rejects post-execution via `BlockAccessListHashMismatch` (`latestValidHash: Some(parent_hash)` instead of `null`).
- **Surface 3 (Strict RLP & `new_payload_v5`):** `alloy-rlp 0.3.16` enforces minimal-scalar `U256`/`u64`, exact 6-field `AccountChanges`, 2-element `CodeChange`, and zero trailing bytes. Missing `blockAccessList` returns `-32602` (`payload/primitives/src/lib.rs:599-644`); malformed RLP returns `INVALID` with `latestValidHash: null` (`payload_validator.rs:592-594`, `insert.rs:595-603`, except unknown parent returns `SYNCING` before decoding). **Contained asymmetries:** (a) Neither `reth` nor `evm2::Bal::try_from` (`vendor/evm2/crates/evm2/src/evm/bal/list.rs:212-220`, `account.rs:69-77`, `changes.rs:173-214`) validates ordering, uniqueness, read/write overlap, empty `SlotChanges`, or `index <= len(txs)+1` pre-execution — all caught post-execution via `BlockAccessListHashMismatch`; (b) invalid EIP-7702 bytecode in BAL `code_changes` returns `latestValidHash: null` in parallel mode (`bal/execute.rs:131-136`) vs `Some(parent_hash)` in sequential mode (`validate_post_execution`).
- **Surface 4 (Over-cap BAL):** Enforced via `validate_gas_limit` both pre-execution before the parallel/sequential split (`payload_validator.rs:596-602`) and post-execution on `built_bal` (`:1479-1483`), plus staged sync and Flashbots builder RPC. Local payload builder (`crates/ethereum/payload/src/lib.rs`, `crates/ethereum/evm/src/build.rs`) omits `validate_gas_limit`.
- **Surface 5 (Parallel BAL parity — IMMUNE on EIP-161 empty accounts):** Parallel execution is enabled by default (`payload_validator.rs:1209-1227`). Although `prewarm.rs:881-883` skips `!account_info.changes_state_root(account_changes)` when streaming BAL state to the sparse trie, `SparseTrieStateRootJob::verified_sparse_outcome` (`state_root_strategy/mod.rs:1137-1160`) detects any root mismatch against `block.header().state_root()` and calls `self.compute_serial(output)` from `output.state`, correctly deleting `E` and **accepting** the valid block.
- **Surface 6 (Twin-code eviction):** Immune. `State::rollback` (`vendor/evm2/crates/evm2/src/evm/state/mod.rs:891-910`) restores `entry.present` per address; `CacheDB::commit` (`db/cache.rs:177-179`) only inserts into `cache.contracts` (never removes).
- **Surface 7 (System-phase under-declaration):** Immune. `canonical_executor` (`bal/execute.rs:155-200`) attaches no read BAL, runs index `0` and `N+1` against real state into `bal_builder`, and checks `keccak256(rlp(built_bal))` before `state_root_job.finish` (`payload_validator.rs:828-859`).
- **Surface 8 (Same-index `A -> B -> A`, `evm2#727`):** Fixed in `vendor/evm2`. `BalChanges<T>` (`vendor/evm2/crates/evm2/src/evm/bal/changes.rs:152-157,258-302`, unit test `:382-400`) records `prior: Option<T::Value>` and pops reverted same-index entries across all four fields (`balance`, `nonce`, `code`, `storage`). Residual documented caveat (`list.rs:88-90`): same-index write followed by storage wipe is not retracted (unreachable for canonical system contracts post-EIP-6780).
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant. `load_acc_and_calc_gas` (`interpreter/instructions/system.rs:74-144`) gates `host.load_account(&delegated_address, true, skip_cold_load)` on warm/cold gas checks and loads `delegated_address` into `state.accounts` **before** `execute_call_message` (`evm/mod.rs:1834-1859`) checks `depth > 1024` and `state.transfer` (`OutOfFunds`). Top-level EIP-2780 (`ethereum/mod.rs:603-627`) likewise gates on gas.

### ethrex

- **Surface 1 (Byte caps):** No 10 MiB BAL cap in core/Engine API. Auth-RPC body limit is `128 MiB` (`crates/networking/rpc/rpc.rs:1620-1624,1738`), global RLP cap is `1 GiB` (`crates/common/rlp/decode.rs:16`), and EIP-7934 `8 MiB` (`constants.rs:83-85`) excludes BAL. P2P `eth/71`/`snap/2` uses devp2p `0xFFFFFF` (~16 MiB) frame/snappy limit (`rlpx/connection/codec.rs:30`, `rlpx/utils.rs:100`).
- **Surface 2 (`> 65,535` & widths):** Clean. Zero `u16` types in any BAL struct, recorder, validator, or guest path (`block_access_index: u32`, `Vec<T>` lists, `item_count: u64`, `crates/common/types/block_access_list.rs:51-225,444-452`).
- **Surface 3 (Strict RLP & `new_payload_v5`):** Strict canonical minimal-scalar `U256`/`u32`/`u64` (`rlp/decode.rs:192-204,535-553`), exact 6-field `AccountChanges` and 2-element `CodeChange` (`block_access_list.rs:375-397`, `rlp/structs.rs:104-110`), strict ordering/uniqueness, non-empty `SlotChange`, disjoint read/write sets (`block_access_list.rs:460-559`), `AMSTERDAM_MAX_CODE_SIZE = 65536` (`validation.rs:250-267`), and `index <= tx_count + 1` (`validation.rs:214-242,288-323`). Missing/`null`/invalid-hex `blockAccessList` -> `-32602`; undecodable RLP or `"0x"` -> `INVALID` (`latestValidHash: null`, `crates/networking/rpc/engine/payload.rs:550-651`). Contained quirk: `if self.undecodable_bal` (`:641`) runs before `slotNumber` (`-32602`) and fork (`-38005`) checks.
- **Surface 4 (Over-cap BAL — `41f50022e` verified SECURE):** `execute_block_pipeline` (`crates/blockchain/blockchain.rs:4604-4608`) filters an over-cap supplied BAL to `None` to force gas-bounded sequential fallback (preventing parallel-worker DoS):
  ```rust
  let bal = bal.filter(|bal| {
      is_amsterdam
          && validate_block_access_list_size(&block.header, &chain_config, bal).is_ok()
  });
  ```
  Post-execution, `blockchain.rs:5285-5301` calls `validate_block_access_list_hash` (`crates/common/validation.rs:272-345`) on `produced_bal`, **still rejecting** both genuinely over-cap blocks (`BlockAccessListSizeExceeded`, `:326-332`) and padded over-cap supplied BALs (`BlockAccessListHashMismatch`, `:334-342`). Parallel path also checks `validate_block_access_list_size` (`levm/mod.rs:12477-12478`).
- **Surface 5 (Parallel BAL parity — CONFIRMED `synthetic-state` BUG):** Under default parallel optimistic merkleization (`blockchain.rs:4844`: `merkleizes_synthesized_updates`), `synthesize_bal_updates` (`crates/common/types/block_access_list.rs:1844-1855`) drops change-free accounts:
  ```rust
  if account.balance_changes.is_empty()
      && account.nonce_changes.is_empty()
      && account.code_changes.is_empty()
      && account.storage_changes.is_empty()
  {
      continue;
  }
  ```
  `add_block_pipeline_inner` (`blockchain.rs:7853`) directly calls `validate_state_root(&block.header, account_updates_list.state_trie_hash)?` with **no fallback** in `add_block_pipeline_from_payload_with_telemetry` (`:7636-7650`), rejecting a valid block touching a pre-existing EIP-161 empty account.
- **Surface 6 (Twin-code eviction, `ethrex#7579`):** Fixed. `GeneralizedDatabase::bal_seeded_code_hashes` (`levm/src/db/gen_db.rs:162-165,412,1666-1671`) protects BAL-seeded code hashes from `evict_reverted_code`, and `update_account_bytecode` (`:2560-2566`) only journals `Entry::Vacant` insertions.
- **Surface 7 (System-phase under-declaration, `ethrex#7122`):** Fixed. Parallel execution shadow-records `pre_block_bal` (`0`) and `post_block_bal` (`N+1`) and enforces `validate_bal_pre_exec_index`, `validate_bal_withdrawal_index`, bidirectional `validate_bal_covers` (with cache backstop), 0-amount withdrawal presence, and `unread_storage_reads`/`unaccessed_pure_accounts` (`levm/mod.rs:12270-12468,13244-13453,14749-15214`).
- **Surface 8 (Same-index `A -> B -> A`):** Handled cleanly for storage, balance, and code (`BlockAccessListRecorder`, `block_access_list.rs:914-1063,1399-1428` preserves first-write baselines across same-index sub-calls and filters net-zero round-trips on both sequential and parallel shadow paths; `guest-program-v2` also handles all four fields via `index_start_at`).
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant. All four CALL handlers (`levm/src/opcode_handlers/system.rs:121-183,277,512,680,837`) call `record_bal_call_touch_split` (recording target + delegate if `gas_remaining >= delegation_check`) and `resolve_call_delegation_split` **before** `generic_call_inner` (`:1562-1606`) checks `sender_balance < value` (`OutOfFund`) and `depth > 1024` (`MaxDepth`).

### nethermind

- **Surface 1 (Byte caps):** No 10 MiB EL/Engine BAL cap. Engine API allows `128 MiB` JSON-RPC/WS (`SocketClient.cs:23`, `JsonRpcUrlCollection.cs:34,75`) and `64 MiB` SSZ-REST (`SszMiddleware.cs:58`); P2P RLPx uses `MaxSnappyLength = 16 MiB` (`SnappyParameters.cs:10`). Fixed RLP ceilings (`Eip7928Constants.cs:6-28`: `MaxAccounts = 1_000_000`, `MaxSlots = 1_000_000`, `MaxCodeSize = 1_000_000`) and `ChangesLimit = 83,336` at default 1B `MaxGasLimit` (`SlotChangesDecoder.cs:24`, `BlockBodyDecoder.cs:25-28`) comfortably exceed 200M-gas blocks (`<= 100,000` items, `<= 19,047` txs).
- **Surface 2 (`> 65,535` & widths):** `u16` limit **lifted**. All BAL indices are `uint` (`uint32`: `IIndexedChange.cs:8`, `BalanceChangeDecoder.cs:17`, `BlockAccessListValidationIndex.cs:38,514-515`), lane/item counts are `int`, and `BlockAccessListDecoderTests.cs:359-385` round-trips 65,537 changes on a single account.
- **Surface 3 (Strict RLP & `NewPayloadV5` — CONFIRMED `contained` EIP-8298 leak):** Canonical minimal scalars (`RlpReaderExtensions.cs:342-347`, `RlpReader.cs:274-279`), exact 6-field `AccountChanges`, non-empty `SlotChanges` (`SlotChangesDecoder.cs:38-41`), strict ordering/uniqueness, read+write disjointness (`AccountChangesDecoder.cs:68-71,124-131`), outer `CheckEnd()`, and `MaxDecodedAccessIndex <= txCount + 1` (`BlockValidator.cs:563-597`, deferred on orphan payloads returning `SYNCING`). **Unfork-gated EIP-8298 `CodeChange`:** `CodeChangeDecoder.cs:25-45` unconditionally accepts 3-element `[index, 0x80, <32B hash>]` with no `IsEip8298Enabled` check (BogotaDevnet2-only), returning `SYNCING` on orphan Amsterdam `newPayloadV5` (rejected later on known parent). Missing/`null`/invalid-hex -> `-32602` (`IExecutionPayloadParams.cs:243-282`); empty `0x` or `RlpReaderException` -> `PayloadStatusV1.Invalid(null, ...)` (`:168-184`).
- **Surface 4 (Over-cap BAL):** `Eip7928Constants.ExceedsItemLimit` (`itemCount > gasLimit / 2000`) enforced on Engine API (`IExecutionPayloadParams.cs:177-183`), pre- and post-execution `BlockValidator` (`BlockValidator.cs:184-206,525`) for both parallel and sequential paths, `BlockAccessListRecoveryStep.cs:62-66`, `FinalizedBlockAccessListProcessor.cs:58`, and block production (`BlockProcessor.cs:168-194`).
- **Surface 5 (No-fallback parallel parity — CONFIRMED `synthetic-state` BUG):** Sequential fallback for parallel BAL failures is **dropped** (`BlocksConfig.ParallelExecution = true` default; `BlockProcessor.cs:98-109,138-152` rethrows directly). Worker `i == 0` (`BlockProcessor.ParallelBlockValidationTransactionsExecutor.cs:199-215`) calls `StateProvider.ApplyBal` -> `ScopeBalApplier.cs:53`:
  ```csharp
  if (!accountChanges.HasStateChanges) continue;
  ```
  Skipping change-free entries retains a touched pre-existing EIP-161 empty account in the trie, failing `ValidateProcessedBlock` on state-root mismatch with no sequential fallback.
- **Surface 6 (Twin-code eviction):** Immune. `StateProvider.InsertCode` (`StateProvider.cs:193-217,571-587`) checks `alreadyStaged` before journaling and `RestoreCodeInserts` never deletes from `CodeDb`; `GuestWorldState.cs:547-561` likewise only journals first insertion.
- **Surface 7 (System-phase under-declaration):** Immune. Pre-exec (`0`) and post-exec (`N+1`) execute through `BlockAccessListBasedWorldState` + `TracedAccessWorldState` (`BlockAccessListManager.SystemContracts.cs:24-91`) with incremental & structural validation (`BlockAccessListManager.Validation.cs:43-44,549-573`).
- **Surface 8 (Same-index `A -> B -> A`):** Clean. Reuses one `BlockAccessListAtIndex` slice across all index `0` and all index `N+1` steps (`BlockAccessListManager.TxProcessorPool.cs:179-182`); intermediate `Commit()` calls preserve `PreTxBalance`/`PreTxCode`/`StorageSlot.PreTx` (`AccountChangesAtIndex.cs:237-265`, `BlockAccessListAtIndex.cs:126-174`).
- **Surface 9 (EIP-7702 delegated target before balance/depth failure):** Compliant. `EvmInstructions.Call.cs:210-279` (and zkEVM guest handler `:3335-3367`) checks `delegated` warm/cold access gas (`:212-219`), explicitly calls `state.AddAccountRead(delegated)` + `GetDelegatedCodeInfo` (`:237-246`), and only afterwards checks `CallDepth >= MaxCallDepth` and `HasAtLeast` (`:277-279`). Top-level (`TransactionProcessor.cs:1493-1515`) matches.

## Cross-reference table

| Surface | `geth` | `besu` | `erigon` | `evm2` / `reth` | `ethrex` | `nethermind` | Consensus Verdict |
|---|---|---|---|---|---|---|---|
| 1. Hardcoded BAL byte cap (EL / Engine / P2P) | None / 128M HTTP, **32M WS** / 10M P2P | None / 128M HTTP / 10M P2P | None (10M removed) / **32M HTTP+WS**, 64M SSZ / 10M P2P | None / 128M HTTP, 64M SSZ / 10M P2P | None / 128M HTTP / 16M P2P | None (1M acct/slot, 83k chg) / 128M HTTP / 16M P2P | **6/6 safe at 200M gas** (transport/P2P diffs operational) |
| 2. `> 65,535` changes/acct & `BlockAccessIndex` width | `uint32`, unbounded slice | `uint32` (in `long`), `ArrayList` | `uint32`, unbounded slice | `u64` (wider than spec `uint32`), `Vec` | `u32`, `Vec` | `uint` (`uint32`), `ChangesLimit=83,336` (1B gas) | **6/6 clean on `u16`** |
| 3a. Canonical minimal-scalar BAL RLP & field counts | Strict | Strict | Strict **except** 3-elem EIP-8298 `CodeChange` | Strict RLP (no pre-exec structural check) | Strict | Strict **except** 3-elem EIP-8298 `CodeChange` | **2-vs-4 `contained`** (`erigon`, `nethermind` orphan `SYNCING`) |
| 3b. `engine_newPayloadV5` malformed RLP vs `null` | `INVALID` / `-32602` | `INVALID` / `-32602` (unprefixed hex ok) | `INVALID` / `-32602` | `INVALID` / `-32602` (7702 `latestValidHash` split) | `INVALID` / `-32602` | `INVALID` / `-32602` | **6/6 agree on headline rule** (`contained` quirks) |
| 4. Over-cap BAL (`items > gas_limit / 2000`) | Rejects both paths (stateless RPC skips) | Rejects both paths (+ builder) | Rejects both paths (+ `builder/finish`) | Rejects both paths (builder omits) | Sequential fallback **still rejects** (builder omits) | Rejects both paths (+ builder) | **6/6 reject on canonical paths** |
| 5a. Parallel BAL EIP-161 empty-account touch (no fallback) | **REJECTS** (`!entry.mutated()`) | **REJECTS** (`!hasAnyChange()`) | **ACCEPTS** (`HasAmbiguousBaseAccount`) | **ACCEPTS** (`verified_sparse_outcome` serial fallback) | **REJECTS** (`synthesize_bal_updates`) | **REJECTS** (`!HasStateChanges`) | **4-vs-2 `synthetic-state` SPLIT** (`geth`, `besu`, `ethrex`, `nethermind`) |
| 5b. Reverted twin-code eviction (`ethrex#7579`) | Immune | Immune | Immune | Immune | Fixed (`bal_seeded_code_hashes`) | Immune | **6/6 aligned** |
| 5c. System-phase under-declaration (`ethrex#7122`) | Immune | Immune | Immune | Immune | Fixed (shadow BALs) | Immune | **6/6 aligned** |
| 5d. Same-index `A -> B -> A` at `0` / `N+1` (`evm2#727`) | **BUG** (`Finalise` + `Merge` emits `[idx, A]`) | Fixed (`sharedIndex` + `removeChangesAt`) | Immune (1 `TransactionState`/phase) | Fixed (`BalChanges.prior`) | Clean (`BlockAccessListRecorder`) | Clean (reused `BlockAccessListAtIndex`) | **1-vs-5 `synthetic-state` SPLIT** (`geth`) |
| 5e. EIP-7702 target in BAL before balance/depth fail (`EIPs#11838`) | Compliant (`geth#35260`) | Compliant (EVM v1 & v2) | Compliant (`ResolveCode`) | Compliant (`load_acc_and_calc_gas`) | Compliant (`record_bal_call_touch_split`) | Compliant (`AddAccountRead`) | **6/6 aligned** |

## Empirical tests

### Executable F-vectors

#### F1 — Parallel BAL state-root split on touched pre-existing EIP-161 empty account (`synthetic-state`, 4-vs-2)
- **Pre-state:** Amsterdam fork active. Genesis/parent state contains a pre-existing EIP-161 empty account `E = 0x0000...e161` (`nonce=0, balance=0, codeHash=EMPTY, storageRoot=EMPTY_TRIE_HASH`) persisted in the state trie, plus funded EOA `S` (`balance = 10 ETH, nonce = 0`).
- **Trigger:** Block with 1 tx from `S` calling `E` with `value = 0, data = 0x, gasLimit = 50_000`. Canonical post-state deletes `E` per EIP-161 (`state_root` reflects `E` absent); canonical BAL contains `[E, [], [], [], [], []]` (zero field changes) alongside `S` and `COINBASE`. Deliver via `engine_newPayloadV5` with default parallel BAL enabled.
- **Per-client expected outcome:**
  - `erigon`: `HasAmbiguousBaseAccount` detects `acc.Empty()` on `E` -> falls back to `calcModeIncremental` -> computes canonical root with `E` deleted -> **`VALID`**.
  - `reth`: BAL sparse-trie root mismatches header -> `verified_sparse_outcome` runs `compute_serial(output)` from `BundleState` -> computes canonical root with `E` deleted -> **`VALID`**.
  - `geth`, `besu`, `ethrex`, `nethermind`: BAL state-root applier skips change-free `E` -> retains `E` in trie -> state-root mismatch with no sequential fallback -> **`INVALID`**.
- **Divergence claim:** State-root validation split (`VALID` on `erigon`/`reth` vs `INVALID` on `geth`/`besu`/`ethrex`/`nethermind`).

#### F2 — Same-index multi-commit `A -> B -> A` at index `0` or `N+1` (`synthetic-state`, 1-vs-5)
- **Pre-state:** Amsterdam fork active. Synthetic pre-block system contract `H_0` (EIP-4788) writes slot `S = 0x0b` on `addr = X` (pre-block `S = 0x0a`); synthetic `H_1` (EIP-2935) writes `S = 0x0a` back to `X` (or at `N+1`, a withdrawal credits `1 ETH` to post-exec system contract `W` which transfers `1 ETH` back out during EIP-7002 call).
- **Trigger:** Empty-tx Amsterdam block (`block_access_index = 0` or `1`). Canonical BAL omits the net-zero `balance_changes` entry and records `S` in `storage_reads` (not `storage_changes`).
- **Per-client expected outcome:**
  - `besu`, `erigon`, `reth`, `ethrex`, `nethermind`: cancel `A -> B -> A` across same-index commits -> emit `S` in `storage_reads` only, no `balance_changes` -> **`VALID`**.
  - `geth`: separate `Finalise` + `Merge` cycles overwrite colliding entry with `A` -> emits spurious `storage_changes: [[S, [[0, 0x0a]]]]` and `balance_changes: [[N+1, A]]` -> `block_access_list_hash` mismatch -> **`INVALID`**.
- **Divergence claim:** `block_access_list_hash` split (`geth` disagrees with the canonical 5).

#### F3 — Unfork-gated 3-element EIP-8298 `CodeChange` in orphan Amsterdam `engine_newPayloadV5` (`contained`, 2-vs-4)
- **Pre-state:** Amsterdam fork active (EIP-8298 / Bogota inactive); parent block hash `P` is unknown to the EL (orphan payload).
- **Trigger:** `engine_newPayloadV5` carrying an otherwise well-formed BAL containing `CodeChanges = [[1, 0x80, 0x1111...1111]]` (3-element EIP-8298 adoption tuple) with `blockHash` matching `keccak256(raw_bal)`.
- **Per-client expected outcome:**
  - `geth`, `besu`, `reth`, `ethrex`: reject 3-element `CodeChange` during RLP decode -> **`INVALID` (`latestValidHash: null`)**.
  - `erigon`, `nethermind`: decode 3-element `CodeChange` cleanly without fork gate -> defer execution for missing parent -> **`SYNCING`** (later **`INVALID`** once parent `P` arrives).
- **Divergence claim:** Engine API orphan payload status split (`SYNCING` vs `INVALID`); contained on canonical chains once parent is available.

#### F4 — Over-cap BAL (`100,001` items at `200,000,000` gas) (`none` — 6-of-6 reject)
- **Pre-state:** Amsterdam fork active, `gas_limit = 200_000_000` (`max_items = 200_000_000 / 2000 = 100_000`).
- **Trigger:** `engine_newPayloadV5` with a structurally valid BAL containing `1` account + `100,000` distinct `storage_reads` (`100,001` items, ~3.15 MiB RLP).
- **Per-client expected outcome:** All six clients return **`INVALID`** (`geth`, `besu`, `erigon`, `reth`, `nethermind` reject pre-execution; `ethrex` drops the BAL to sequential fallback and rejects post-execution via `BlockAccessListHashMismatch` / `BlockAccessListSizeExceeded`).
- **Divergence claim:** None on canonical `engine_newPayloadV5` (verified `ethrex` fallback does not accept).

#### F5 — `> 65,535` per-account changes (`65,537` balance changes) (`none` — 6-of-6 accept)
- **Pre-state:** Amsterdam block on a high-gas-limit chain (`gas_limit = 800_000_000`, `65,535` simple transfers crediting one recipient `R`, plus pre/post index `0` and `65536`).
- **Trigger:** Canonical BAL containing `65,537` `BalanceChange` entries (`indices 0..65536`) under `R`.
- **Per-client expected outcome:** All six clients decode `uint32` indices `> 65,535`, retain all `65,537` entries (`< nethermind`'s `83,336` `ChangesLimit`), and accept **`VALID`**.
- **Divergence claim:** None (confirms `u16` limit removal across all six clients).

#### F6 — EIP-7702 delegated target on balance / call-depth failure (`none` — 6-of-6 aligned)
- **Pre-state:** Amsterdam fork active. `A` has EIP-7702 delegation `0xef0100 || T` (cold `T`). Caller `C` has `balance = 0`.
- **Trigger:** Tx 1 has `C` execute `CALL(gas=100_000, to=A, value=1 wei)` (sufficient gas for `A` + cold `T`, fails `sender_balance < value`); Tx 2 executes `CALL(gas=100_000, to=A, value=0)` at call depth `1024`; Tx 3 executes `CALL(gas=3100, to=A, value=0)` (passes `A`'s cold cost, OOG on `T`'s cold cost).
- **Per-client expected outcome:** All six clients include both `A` and `T` in the BAL for Tx 1 and Tx 2, and include `A` while excluding `T` for Tx 3 -> **`VALID`** across all 6.
- **Divergence claim:** None (`EIPs#11838` / `geth#35260` implemented uniformly).

### Live Verification Probe Output

Probe: [`items/209/probe/check_bal_strict_parallel.go`](probe/check_bal_strict_parallel.go), run via `cd vendor/go-ethereum && go run ../../items/209/probe/check_bal_strict_parallel.go`:

```text
=== 1. Strict BAL RLP decoding (canonical minimal scalars, field counts, EIP-8298 3-elem CodeChange) ===
  PASS  empty BAL 0xc0 decodes and matches EmptyBlockAccessListHash (err=<nil> hash=0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347)
  PASS  empty byte string 0x rejected by BAL RLP decoder (err=EOF)
  PASS  trailing byte after outer BAL list (0xc000) rejected (err=rlp: input contains more than one value)
  PASS  minimal-scalar storage key 0x01 accepted (err=<nil>)
  PASS  32-byte zero-padded storage_reads key rejected as non-canonical (err=rlp: non-canonical integer format)
  PASS  32-byte zero-padded storage_changes post_value rejected (err=rlp: non-canonical integer format)
  PASS  0x00 balance encoding rejected (zero must be 0x80) (err=rlp: non-canonical integer format)
  PASS  omitted trailing code_changes field rejected (err=rlp: end of list)
  PASS  extra 7th AccountChanges field rejected (err=rlp: call of ListEnd not positioned at EOL)
  PASS  3-element EIP-8298 CodeChange [idx, b"", hash] rejected by geth (err=rlp: call of ListEnd not positioned at EOL)
  PASS  block_access_index=65536 (> uint16::MAX) decoded as uint32 (err=<nil>)
  PASS  block_access_index=2^32 (> uint32::MAX) rejected (err=rlp: uint overflow)

=== 2. Structural BAL validation (duplicates, overlap, empty SlotChanges, index bounds, code size) ===
  PASS  duplicate accounts RLP-decodes before Validate() (err=<nil>)
  PASS  duplicate accounts rejected by Validate() (err=block access list accounts not in lexicographic order)
  PASS  unsorted accounts rejected by Validate() (err=block access list accounts not in lexicographic order)
  PASS  read+write overlap RLP-decodes before Validate() (err=<nil>)
  PASS  slot in both storage_reads and storage_changes rejected by Validate() (err=storage key reported in both read/write sets)
  PASS  empty SlotChanges RLP-decodes before Validate() (err=<nil>)
  PASS  empty SlotChanges [slot, []] rejected by Validate() (err=empty slot changes)
  PASS  block_access_index == len(txs)+1 (3 for 2 txs) accepted (err=<nil>)
  PASS  block_access_index > len(txs)+1 (3 for 1 tx) rejected (err=balance change index exceeds limit, index: 3, limit: 2)
  PASS  CodeChange at exact MaxCodeSizeAmsterdam (65536 B) accepted (err=<nil>)
  PASS  CodeChange at MaxCodeSizeAmsterdam+1 (65537 B) rejected (err=code change contained oversized code)

=== 3. >65,535 changes per account & 200M-gas item cap (block_gas_limit / 2000) ===
  PASS  65,537 balance changes on 1 account RLP-encodes (bytes=458033 err=<nil>)
  PASS  65,537 balance changes round-trip RLP decode without u16 truncation (decoded=65537 err=<nil>)
  PASS  65,537 balance changes passes Validate(200M, 65535) (err=<nil>)
  PASS  200M-gas exact cap (100,000 items: 1 acct + 99,999 32B reads) accepted (rlp_bytes=3300004 (3.15 MiB))
  PASS  200M-gas cap+1 (100,001 items) rejected by Validate() (err=block access list exceeds size constraint: items=100001, limit=100000 (block gas limit 200000000 / 2000))
  PASS  10 writes to 1 slot = 2 BAL items (passes gasLimit=4000, fails gasLimit=3999) (err_at_3999=block access list exceeds size constraint: items=2, limit=1 (block gas limit 3999 / 2000))

=== 4. CONFIRMED BUG #1: geth same-index multi-commit A->B->A fails to cancel (Finalise + Merge) ===
  PASS  intra-tx A->B->A cancels cleanly to storage_read with no balance_change (storageChanges=0 storageReads=1 balanceChanges=0)
  PASS  BUG CONFIRMED: StateDB Finalise()+Merge() emits spurious no-op [0, A] storage & balance entries (storageChanges=1 storageReads=0 balanceChanges=1)

=== 5. CONFIRMED BUG #2: parallel StateDB.ApplyBlockAccessList skips pre-existing EIP-161 empty account ===
  PASS  synthetic parent state contains persisted EIP-161 empty account (parentRoot=0x929ca7b2e75eb13a274aa59cfda7a6f8c6e4d15577dc450b364111161681d948)
  PASS  sequential execution deletes emptyAddr (EmptyRootHash) and emits change-free BAL [E,[],[],[],[],[]] (seqRoot=0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421)
  PASS  BUG CONFIRMED: parallel ApplyBlockAccessList skips !entry.mutated() -> retains emptyAddr -> state root mismatch (parRoot=0x929ca7b2e75eb13a274aa59cfda7a6f8c6e4d15577dc450b364111161681d948 != seqRoot=0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421)

SUMMARY: 34/34 checks passed, 0 failures
```

## Conclusion

Post-May-2026 BAL hardening closed the major mainnet-blocking gaps across all six clients: hardcoded 10 MiB consensus byte caps and `u16` per-account change limits are gone, minimal-scalar RLP and `gas_limit / 2000` over-cap rejection hold uniformly across canonical parallel and sequential paths (including `ethrex`'s DoS-guarded sequential fallback), and `ethrex#7579`, `ethrex#7122`, and `EIPs#11838`/`geth#35260` are resolved 6-of-6.

Two **`synthetic-state`** consensus divergences and one **`contained`** RLP fork-gating divergence remain live at the 2026-12-13 pins:
- **4-vs-2 `synthetic-state` split (`geth`, `besu`, `ethrex`, `nethermind`):** Dropping sequential fallback while skipping change-free BAL entries in parallel state-root computation causes all four clients to reject valid Amsterdam blocks that EIP-161-delete a pre-existing empty account via a change-free touch, whereas `erigon` (`HasAmbiguousBaseAccount`) and `reth` (`verified_sparse_outcome`) accept.
- **1-vs-5 `synthetic-state` split (`geth`):** `PreExecution` and `PostExecution` split index `0` and `N+1` across multiple `Finalise -> Merge` cycles whose `Merge` overwrites colliding keys without pre-phase baselines, failing to cancel `A -> B -> A` round-trips.
- **2-vs-4 `contained` split (`erigon`, `nethermind`):** Unfork-gated 3-element EIP-8298 `CodeChange` acceptance during Amsterdam RLP decoding returns `SYNCING` instead of `INVALID` on orphan payloads.

Status remains `source-code-reviewed` until F1–F6 are differentially executed across all six live client binaries.
