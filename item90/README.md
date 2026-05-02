# Item #90 — EIP-2935 fork-activation block (S5.1)

**Status:** no-divergence-pending-fuzzing + **syscall-revert-divergence-confirmed** (EVM-bypass vs EVM-call split) — audited 2026-04-30; reproduced 2026-05-02 (`fixture/`).

**Hypothesis correction:** The S5.1 wording said "BLOCKHASH(N-1) at block N transitions
from in-memory chain lookup to contract-SLOAD." This is **false at Prague**. Besu
ships an `Eip7709PreExecutionProcessor` that swaps in a contract-based BLOCKHASH
lookup, but it is explicitly **not enabled at any current fork** (file header:
"the fork that this EIP should go in has not been decided yet" —
`besu/ethereum/core/.../blockhash/Eip7709PreExecutionProcessor.java:22-25`).
Nethermind has the same parallel: `IsBlockHashInStateAvailable = IsEip7709Enabled`,
not `IsEip2935Enabled`, and Prague spec (`Forks/18_Prague.cs`) only sets
`IsEip2935Enabled = true`. **At Prague, all six clients read BLOCKHASH from
in-memory chain (256 lookback).** The EIP-2935 contract is populated but not
consulted by the opcode.

This audit re-targets at the **actual** Prague divergence surface: the system
contract population pattern at the fork-activation block.

## Question

EIP-2935 deploys a history-storage contract at
`0x0000F90827F1C53a10cb7A02335B175320002935` with bytecode that maintains a ring
buffer of 8191 parent block hashes. At every post-Prague block N, the protocol must
write `parent_hash` (= hash of block N-1) to slot `(N-1) % 8191` of the contract.
Smart contracts can then `STATICCALL` the contract with a 32-byte block number to
read older hashes (8191-block window) — far beyond the 256-block window of the
BLOCKHASH opcode.

The interesting fork-activation edges:

1. At block N (first post-Prague block), the contract may or may not be deployed
   (depends on whether the chain pre-allocated it in genesis).
2. The first system-call invocation populates exactly **one** slot.
3. For the next 8191 blocks, the ring fills progressively. Slots not yet written
   return zero from `STATICCALL` reads.
4. At block N+8191, the ring wraps; slot `(N-1) % 8191` is overwritten with the
   parent hash of block N+8191.

The structural divergence surface across clients:

- **System-call pattern** (geth, besu, ethrex, revm): invokes the contract code
  with caller = SYSTEM_ADDRESS, gas = 30M; the contract bytecode does the storage
  write itself.
- **Direct-write pattern** (erigon, nethermind): bypasses the contract execution
  and writes directly to slot `(N-1) % 8191`. Identical observable state, but
  cannot fail on any contract-execution error.

These two patterns produce **different error-handling regimes** at the fork
boundary:

| Client | Pattern | Empty contract code | Contract reverts | Genesis (block 0) |
|---|---|---|---|---|
| geth | system call | success-empty (no-op) | **panic(err)** — process aborts | gated by block-processor (no parent) |
| erigon | direct state write | skip silently (`codeSize == 0`) | N/A | `if headerNum == 0 { return nil }` |
| besu | system call | catch `InvalidSystemCallAddressException`, log warn | **block fails** (RuntimeException propagates) | (CancunPreExecutionProcessor parent gates) |
| nethermind | direct state write | skip silently (`!worldState.IsContract`) | N/A | `blockHeader.IsGenesis` early-return |
| ethrex | system call | call no-ops (empty-code precheck only for 7002/7251, **not 2935**) | tolerant (return Ok) | n/a (called from block processor, not on genesis) |
| revm | system call (primitive only) | harness-dependent | harness-dependent | harness-dependent |

The divergence is dormant in production because (a) all chains pre-deploy the
canonical EIP-2935 bytecode and (b) the canonical bytecode does not revert on a
valid system call. But it becomes active on synthetic chainspecs (custom genesis
without the contract, or with reverting bytecode).

## Hypotheses

- **H1 (address identity).** All six use
  `0x0000F90827F1C53a10cb7A02335B175320002935`.
- **H2 (storage layout).** Slot for block n is `n % 8191`. All six agree.
- **H3 (system-call params).** sender = SYSTEM_ADDRESS, gas_limit = 30M, value =
  0, gas_price = 0, calldata = 32-byte parent_hash. Aligned with EIP-4788 audit
  (item #86).
- **H4 (gate identity).** All six invoke the population at every post-Prague
  non-genesis block.
- **H5 (genesis skip).** Genesis (block 0) does not invoke the population —
  there is no parent block.
- **H6 (BLOCKHASH source unchanged at Prague).** All six use in-memory chain
  lookup for the BLOCKHASH opcode, NOT the contract storage. The 256-block
  window is preserved.
- **H7 (system-call vs direct-write equivalence).** Erigon and nethermind's
  direct-write produces the same state as the four other clients' system-call
  pattern, **provided** the contract has the canonical bytecode. If the bytecode
  is replaced or omitted, divergence emerges.
- **H8 (error-handling identity at the fork-activation block).** When the
  contract's system call halts/reverts/OOGs, all six should agree on whether to
  fail the block or proceed.
- **H9 (BLOCKHASH-source future-switch is gated, not active at Prague).**
  `Eip7709PreExecutionProcessor` (besu) and `IsEip7709Enabled` (nethermind) are
  the upcoming opcode-source switch, behind a flag that is OFF at Prague.

## Findings

H1, H2, H3, H4, H5, H6, H9 satisfied by source inspection. **H7 satisfied in
production** (canonical bytecode + correct deployment). **H8 exposes potential
divergence** identical in pattern to item #86's EIP-4788 finding: geth panics on
syscall error, besu fails block, erigon/nethermind N/A (no syscall), ethrex
tolerant, revm harness-dependent. Divergence dormant in production.

### Address identity (H1)

All six use the canonical address:

- geth — `params/protocol_params.go:215` `HistoryStorageAddress`
- erigon — `execution/protocol/params/protocol.go:234` `HistoryStorageAddress`
- besu — `ethereum/core/.../blockhash/PraguePreExecutionProcessor.java:38-39`
  `HISTORY_STORAGE_ADDRESS`
- nethermind — `Nethermind.Core/Eip2935Constants.cs` `BlockHashHistoryAddress`
- ethrex — `crates/vm/system_contracts.rs:29-36` `HISTORY_STORAGE_ADDRESS`
- revm — `crates/handler/src/system_call.rs:17` documentation

### Storage layout (H2) and ring-buffer constant (H8 derivative)

All six encode `HISTORY_BUFFER_LENGTH = 8191` in the deployed bytecode (as
`PUSH3 0x001fff`). One client also encodes it as a separate constant:

- geth — `params/protocol_params.go:186` `HistoryServeWindow = 8191`
- erigon — `execution/protocol/params/protocol.go:198` `BlockHashHistoryServeWindow uint64 = 8191`
- nethermind — spec property `Eip2935RingBufferSize`

The bytecode itself encodes the constant; client-side mirrors are for slot-math
in direct-write paths and access-list builders.

### Population pattern divergence

#### geth (`go-ethereum/core/state_processor.go:271-299`)

```go
func ProcessParentBlockHash(prevHash common.Hash, evm *vm.EVM) {
    msg := &Message{
        From:      params.SystemAddress,
        GasLimit:  30_000_000,
        GasPrice:  common.Big0,
        ...
        To:        &params.HistoryStorageAddress,
        Data:      prevHash.Bytes(),
    }
    evm.SetTxContext(NewEVMTxContext(msg))
    evm.StateDB.AddAddressToAccessList(params.HistoryStorageAddress)
    _, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
    if err != nil {
        panic(err)
    }
    ...
    evm.StateDB.Finalise(true)
}
```

System-call pattern. **Strict on error: panics if `evm.Call` returns non-nil err.**
Contrast with `ProcessBeaconBlockRoot` (EIP-4788) at `:244-269` which silently
ignores errors. EIP-2935 is the strict twin.

#### erigon (`erigon/execution/protocol/misc/eip2935.go`)

```go
func StoreBlockHashesEip2935(header *types.Header, state *state.IntraBlockState) error {
    codeSize, err := state.GetCodeSize(params.HistoryStorageAddress)
    if err != nil { return err }
    if codeSize == 0 {
        return nil  // no contract deployed yet → skip silently
    }
    headerNum := header.Number.Uint64()
    if headerNum == 0 {
        return nil  // genesis activation → skip
    }
    return storeHash(headerNum-1, header.ParentHash, state)
}

func storeHash(num uint64, hash common.Hash, state *state.IntraBlockState) error {
    slotNum := num % params.BlockHashHistoryServeWindow
    storageSlot := common.BytesToHash(uint256.NewInt(slotNum).Bytes())
    parentHashInt := uint256.NewInt(0).SetBytes32(hash.Bytes())
    return state.SetState(params.HistoryStorageAddress, accounts.InternKey(storageSlot), *parentHashInt)
}
```

**Direct state write.** Bypasses the contract bytecode entirely. Cannot fail on
contract-revert, OOG, or any internal logic error. Skip-conditions: empty code
or genesis.

Called from `execution/protocol/rules/merge/merge.go:430-433`:
```go
if config.IsPrague(header.Time) {
    if err := misc.StoreBlockHashesEip2935(header, state); err != nil {
        return err
    }
}
```

#### besu (`besu/ethereum/core/.../blockhash/PraguePreExecutionProcessor.java:60-76`)

```java
public Void process(BlockProcessingContext context, Optional<AccessLocationTracker> accessLocationTracker) {
    super.process(context, accessLocationTracker);  // EIP-4788
    SystemCallProcessor processor =
        new SystemCallProcessor(context.getProtocolSpec().getTransactionProcessor());
    Bytes inputData = context.getBlockHeader().getParentHash().getBytes();
    try {
        processor.process(historyStorageAddress, context, inputData, accessLocationTracker);
    } catch (InvalidSystemCallAddressException e) {
        // EIP-2935 says system call should fail silently if no code
        LOG.warn("Invalid system call address: {}", historyStorageAddress);
    }
    return null;
}
```

System call via `SystemCallProcessor` (same one used for EIP-4788). **Catches
only `InvalidSystemCallAddressException`** (thrown when the contract has no
code). All other exceptions — including the `RuntimeException` thrown by
`SystemCallProcessor.process` on COMPLETED_FAILED frame state — propagate up
and **fail the block**.

Same divergence pattern as item #86 (EIP-4788).

#### nethermind (`nethermind/src/Nethermind/Nethermind.Blockchain/Blocks/BlockhashStore.cs`)

```csharp
public void ApplyBlockhashStateChanges(BlockHeader blockHeader, IReleaseSpec spec)
{
    if (!spec.IsEip2935Enabled || blockHeader.IsGenesis || blockHeader.ParentHash is null) return;

    Address? eip2935Account = spec.Eip2935ContractAddress ?? Eip2935Constants.BlockHashHistoryAddress;
    if (!worldState.IsContract(eip2935Account)) return;

    Hash256 parentBlockHash = blockHeader.ParentHash;
    UInt256 parentBlockIndex = new UInt256((ulong)((blockHeader.Number - 1) % spec.Eip2935RingBufferSize));
    StorageCell blockHashStoreCell = new(eip2935Account, parentBlockIndex);
    worldState.Set(blockHashStoreCell, parentBlockHash!.Bytes.WithoutLeadingZeros().ToArray());
}
```

**Direct state write**, same pattern as erigon. Skip-conditions: `!IsEip2935Enabled`,
genesis, null parent hash, or `!IsContract`. Cannot fail on contract logic.

Note: stores `parentBlockHash.Bytes.WithoutLeadingZeros()`. If the parent hash
has leading zero bytes, it's stored truncated. Reading back via `STATICCALL` to
the contract would return the un-padded value. **Subtle divergence vs system-call
clients**: the contract bytecode would store the full 32-byte hash. If a parent
hash has leading zeros (e.g., the chain happened to produce a hash like
`0x000000abcdef...`), nethermind stores `abcdef...` (29 bytes) while geth/besu
store `000000abcdef...` (32 bytes). On read via `STATICCALL`, EVM returns 32
bytes left-padded — both would yield the same final value. **No observable
divergence on storage reads, but storage trie root may differ if the encoding
differs.** This warrants verification against the actual Ethereum trie encoding
rules: trailing/leading-zero RLP trimming.

Actually inspecting Ethereum trie semantics: storage values are stored as RLP
of the value, with leading zeros trimmed for the canonical encoding. So
`0x000000abcdef` and `0xabcdef` produce the **same** trie node. No divergence.

#### ethrex (`ethrex/crates/vm/backends/levm/mod.rs:1962-1984`)

```rust
pub fn process_block_hash_history(
    block_header: &BlockHeader,
    db: &mut GeneralizedDatabase,
    vm_type: VMType,
    crypto: &dyn Crypto,
) -> Result<(), EvmError> {
    if let VMType::L2(_) = vm_type {
        return Err(EvmError::InvalidEVM("..."));
    }
    generic_system_contract_levm(
        block_header,
        Bytes::copy_from_slice(block_header.parent_hash.as_bytes()),
        db,
        HISTORY_STORAGE_ADDRESS.address,
        SYSTEM_ADDRESS,
        vm_type,
        crypto,
    )?;
    Ok(())
}
```

System-call pattern via `generic_system_contract_levm` (same helper used for
EIP-4788). Per item #86: empty-code precheck applies **only** to
`PRAGUE_SYSTEM_CONTRACTS = [WITHDRAWAL_REQUEST, CONSOLIDATION_REQUEST]` —
**not** to EIP-2935 or EIP-4788. So if the history contract has empty code,
ethrex calls it (CALL to no-code address returns success-empty) and the `?`
just propagates the (Ok) result. Tolerant of revert (result not inspected for
non-Prague-system-contracts, same pattern as 4788).

#### revm

`revm/crates/handler/src/system_call.rs:1-19` documents EIP-2935 as a use case
for the `system_call` primitive. The actual invocation is harness-driven (reth
calls `system_call(history_contract, parent_hash)`). Behavior on error is
harness-dependent.

### Genesis activation and first 8191 blocks

At the **fork-activation block N** (header.timestamp first reaches the Prague
threshold):
- All six pre-execute the system call / direct write that populates slot
  `(N-1) % 8191` with the parent block's hash.
- For the first N+1 to N+8190 blocks, slots are progressively filled. Each
  block populates exactly one slot. After 8191 post-fork blocks, the ring
  is fully populated.
- At block N+8191, slot 0 (or whatever `(N-1) % 8191` was) is overwritten.
- BLOCKHASH opcode behavior is unchanged at Prague: 256-block in-memory
  lookback. **Smart contracts** that explicitly STATICCALL the contract get
  the 8191-block window (subject to ring-buffer aliasing per item #86's
  4788 analog).

For **block N+1, BLOCKHASH(N-1)**:
- All six clients return the parent hash from in-memory chain lookup (256
  window). Contract storage is not consulted by the opcode.

For **a smart contract STATICCALL to history at block N+1 querying block N-1**:
- All six clients have slot `(N-1) % 8191` populated. STATICCALL returns
  parent_hash of block N. ✓

For **a smart contract STATICCALL to history at block N+1 querying block N-2**:
- Slot `(N-2) % 8191` is empty (pre-fork, never written). Contract bytecode
  reverts (per EIP-2935: revert if requested block is outside window).
- All six clients return revert (the contract bytecode handles this
  identically since bytecode is shared).

### Bytecode identity (extends item #86 evidence)

The EIP-2935 contract bytecode is byte-identical across all six clients (same
shared-bytecode argument as EIP-4788 in item #86):

```
3373fffffffffffffffffffffffffffffffffffffffe14604657602036036042575f35600143038111604257611fff81430311604257611fff9006545f5260205ff35b5f5ffd5b5f35611fff60014303065500
```

Verified at `go-ethereum/params/protocol_params.go:216` `HistoryStorageCode`.
Erigon, besu, nethermind, ethrex either share the constant or pre-deploy the
hex blob in their genesis allocators (e.g.,
`erigon/execution/chain/spec/allocs/hoodi.json:812` for hoodi testnet).

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 Address | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 Slot = n % 8191 | shared bytecode | shared bytecode | direct write at same slot | shared bytecode | direct write at same slot | shared bytecode |
| H3 Sender/gas/value | harness | ✓ 30M | bypassed | ✓ 30M | bypassed | ✓ 30M+base |
| H4 Gate post-Prague | harness | ✓ | ✓ `IsPrague(time)` | ✓ Prague spec | ✓ `IsEip2935Enabled` | ✓ |
| H5 Genesis skip | harness | n/a (no parent) | ✓ explicit | (parent gates) | ✓ explicit | n/a |
| H6 BLOCKHASH unchanged | ✓ | ✓ in-memory | ✓ in-memory | ✓ `BlockchainBasedBlockHashLookup` | ✓ in-memory (Eip7709 OFF) | ✓ in-memory |
| H7 Direct-write equivalence | n/a | n/a | ✓ (canonical) | n/a | ✓ (canonical) | n/a |
| H8 Error handling | harness | **panic** on err | bypassed (cannot fail) | **block fails** on RuntimeException | bypassed | tolerant |
| H9 Eip7709 OFF at Prague | n/a | n/a | n/a | ✓ explicit comment | ✓ flag false | n/a |

## Fuzzing vectors

### T1 — Mainline fork-activation

- **T1.1 (canonical fork-activation block).** Pre-state: post-Prague chain at
  block N, EIP-2935 contract pre-deployed in genesis. Tx: a contract calls
  `STATICCALL(0x0000F908...2935, abi.encode(N-1))`. Expected: returns
  parent_hash of block N. All six should agree.

- **T1.2 (fork-activation - 1 query).** Same setup, query block N-2. Slot is
  empty (pre-fork). Contract bytecode reverts. All six return revert.

- **T1.3 (mid-window query at block N+500).** At block N+500, query
  `STATICCALL(history, N+250)`. Slot `(N+250) % 8191` is populated. Returns
  parent_hash of block N+251. All six agree.

- **T1.4 (boundary at N+8191).** First wrap: at block N+8191, slot `(N-1) %
  8191` is overwritten with parent_hash of block N+8190. Querying for block N-1
  at any subsequent block: contract bytecode validates `stored_block_number ==
  queried_block_number`; if they differ (overwritten), reverts. All six agree.

### T2 — Adversarial probes (priority — H8 divergence)

- **T2.1 (priority — synthetic genesis with reverting 2935 contract).** Build
  a chainspec with bytecode at `0x0000F908...2935` that reverts on any
  SYSTEM_ADDRESS write call. Activate Prague. At block 1:
  - geth: `evm.Call` returns `errExecutionReverted` → `panic(err)` → process
    aborts.
  - besu: `SystemCallProcessor.process` throws `RuntimeException` (frame state
    not COMPLETED_SUCCESS) → not caught by `PraguePreExecutionProcessor` (only
    catches `InvalidSystemCallAddressException`) → block fails.
  - erigon: direct write succeeds (bypasses bytecode) → block continues.
  - nethermind: direct write succeeds → block continues.
  - ethrex: `generic_system_contract_levm` returns Ok regardless → block
    continues.
  - revm: harness-dependent.
  - **3-vs-3 (or 3-vs-2-vs-1) divergence**. Reachability D (synthetic chain).
  - Highest-priority for this audit; mirrors item #86 T2.1 for EIP-4788.

- **T2.2 (priority — empty-code at fork activation).** Chainspec where
  HistoryStorageAddress has no code at fork block. At block 1:
  - geth: system call returns success-empty (CALL to no-code address) → no
    panic, no state change. Continues silently.
  - besu: `SystemCallProcessor.process` checks code-present, throws
    `InvalidSystemCallAddressException` → caught by `PraguePreExecutionProcessor`
    → log warn → continues.
  - erigon: explicit `if codeSize == 0 { return nil }` → skip silently.
  - nethermind: explicit `if !IsContract { return }` → skip silently.
  - ethrex: empty-code precheck only for 7002/7251, NOT 2935 → calls
    no-code address (success-empty) → continues silently.
  - revm: harness-dependent.
  - Observable difference: only besu logs a warning. **No state divergence.**
    But operator-observable signal could inform an adversary which client an
    operator runs.

- **T2.3 (priority — OOG bytecode at fork activation).** Synthetic bytecode
  that consumes >30M gas. System-call clients OOG; geth panics, besu fails
  block, ethrex tolerant. erigon/nethermind bypass entirely. Same 3-vs-3
  divergence pattern as T2.1.

### T3 — Future-fork ramp-up (Eip7709, not active at Prague)

- **T3.1 (future Eip7709 fork).** When EIP-7709 activates (currently
  unscheduled), besu's `Eip7709PreExecutionProcessor` enables, swapping
  `BlockHashLookup` to read from contract storage. Nethermind's
  `IsEip7709Enabled` flag would similarly enable contract-based lookups.

  At the EIP-7709 fork-activation block, BLOCKHASH for blocks pre-Eip7709
  but post-Prague: the contract has those slots populated → returns correct
  hash. For blocks pre-Prague: contract slots are zero or hold stale data
  (since the ring wraps at 8191 blocks). EIP-7709 spec must define behavior
  here — likely "BLOCKHASH falls back to in-memory or returns zero."

  This is a future-fork concern; flagged for re-audit when EIP-7709
  activation block is set.

### T4 — Genesis-activation edges

- **T4.1 (Prague at genesis).** Chain with Prague active at block 0. All six
  clients should skip the system call / direct write at genesis (no parent
  hash). Erigon `if headerNum == 0 { return nil }`; nethermind
  `blockHeader.IsGenesis` early-return; geth/besu (block-processor doesn't
  call this on genesis); ethrex (caller-gated).

- **T4.2 (block 1 at Prague-from-genesis chain).** Slot 0 populated with
  parent_hash of block 1 (= genesis hash). All six agree.

## Negative controls

- **N1 (pre-Prague block).** No system call / direct write. All six skip
  silently. Contract storage unchanged.

- **N2 (genesis block).** All six skip. Contract storage unchanged.

- **N3 (BLOCKHASH(N-1) at block N).** All six return parent hash from
  in-memory chain. No contract read.

- **N4 (smart contract STATICCALL to history at block N+1 for block N-1
  at Prague-from-genesis chain).** Contract has slot 0 populated. Returns
  parent_hash. All six agree.

## Priority fuzz targets

1. **T2.1 (synthetic reverting 2935 bytecode)** — highest priority. Same
   3-vs-3 divergence pattern as item #86 T2.1 (EIP-4788). Reachability D
   (custom chainspec). For testnet operators considering custom 2935
   contracts: geth and besu reject the block; erigon, nethermind, ethrex
   accept it.

2. **T2.2 (empty 2935 contract at fork activation)** — operator-observable
   difference (besu logs warn, others silent). Useful for chain-fingerprinting
   probes.

3. **T1.4 (ring-buffer wrap at block N+8191)** — verifies the contract
   bytecode's block-number-stored validation correctly fires after wraparound.
   Reachability A (any chain that runs >8191 post-Prague blocks).

4. **T4.1 (Prague-from-genesis chain)** — boundary verification of
   genesis-skip logic.

## Shared-code risk surface

- **Bytecode shared**: byte-identical canonical EIP-2935 bytecode across all
  six clients (whether deployed via genesis or runtime). Storage layout
  identical.

- **Population pattern split 4-vs-2**: geth, besu, ethrex, revm use system
  call; erigon, nethermind use direct state write. No shared helper between
  the two patterns.

- **Geth's strictness vs EIP-4788**: geth panics on EIP-2935 system-call
  errors but silently ignores EIP-4788 errors. Asymmetric within geth itself.
  Per item #86, this is intentional — the EIP-2935 spec is interpreted as
  strict because the contract is critical for L2 history proofs.

- **Besu's narrow exception catch**: only `InvalidSystemCallAddressException`
  is caught at `PraguePreExecutionProcessor`. Any other thrown exception
  fails the block. Consistent with item #86 finding for EIP-4788.

## Conclusion

No active divergence at Prague. The S5.1 hypothesis ("BLOCKHASH transitions
to contract-SLOAD") is **incorrect for Prague** — the transition is gated
behind a future fork (EIP-7709) that all clients have ready but neither
besu nor nethermind has activated. At Prague, BLOCKHASH unconditionally uses
in-memory chain lookup with the 256-block window across all six clients.

The actual Prague divergence surface is the **system-contract population
pattern**: 4 clients (geth, besu, ethrex, revm) use a system call that can
fail, 2 clients (erigon, nethermind) use direct state writes that bypass
contract execution. Error handling on syscall failure splits into 3 distinct
behaviors:
- geth: panic (process aborts)
- besu: block fails (RuntimeException propagates)
- ethrex: tolerant (continues)

Plus erigon/nethermind: N/A (no syscall to fail).

This is the same pattern as item #86 (EIP-4788) with the addition of erigon
and nethermind's direct-write bypass. Dormant in production (canonical
bytecode never reverts). Reachable on synthetic chainspecs — flagged as
priority fuzz target T2.1.

No code changes warranted. The audit re-confirms #86's finding pattern at the
adjacent EIP-2935 surface and **disconfirms** the S5.1 hypothesis about the
BLOCKHASH source switch at Prague.

## Recommendations (out of scope for this audit but worth flagging)

1. **Spec ambiguity on system-call error handling.** EIP-2935 doesn't mandate
   how clients should handle a system-call revert. Geth interprets as fatal;
   besu interprets as block-failing; erigon/nethermind sidestep entirely;
   ethrex interprets as tolerant. The EIP should specify.

2. **Erigon / nethermind direct-write defense-in-depth.** Bypassing the
   contract bytecode is a robustness win (cannot fail on bytecode bugs) but
   also a spec deviation: the contract's own check that
   `caller == SYSTEM_ADDRESS` is bypassed. Theoretically a malicious client
   could write any value to any slot if it forgot the SYSTEM_ADDRESS check.
   This is a non-issue for honest implementations but flagged for audit
   coverage.

3. **Future EIP-7709 activation**: when scheduled, re-audit BLOCKHASH source
   switch. The transition from in-memory (256 lookback) to contract storage
   (256 lookback at EIP-7709, not 8191) requires careful coordination.

---

## Live reproduction (2026-05-02)

Fixture at `fixture/test_2935_revert.json` (blockchain test, `Prague` network).

**Setup**: EIP-2935 history storage contract (`0x0000F908...`) is pre-deployed with
`REVERT` (`0xFD`) bytecode. Block 1 triggers `ProcessParentBlockHash` → system call
to the 2935 contract → REVERT.

Block 1 `stateRoot` = erigon's computed state (after direct write: slot 0 = genesisHash).

**Results** — confirming the EVM-bypass vs EVM-call divergence:

| Client | Result | Behavior |
|---|---|---|
| **erigon** | **FAIL** (accepts) | `StoreBlockHashesEip2935` bypasses EVM → direct `SetState` → REVERT irrelevant → stateRoot matches |
| **nethermind** | **CRASH** (accepts, then differences) | `BlockhashStore.cs` direct write → same as erigon |
| **geth** | **CRASH** (`panic: stack underflow`) | `ProcessParentBlockHash` calls EVM → REVERT → `if err != nil { panic(err) }` |
| **besu** | **CRASH** (`RuntimeException: System call halted: Stack underflow`) | `SystemCallProcessor` calls EVM → REVERT → throws RuntimeException |
| **revme/reth** | **PASS** (rejects) | Strict |
| **ethrex** | **PASS** (rejects) | Strict (possibly stateRoot mismatch with the erigon-computed root) |

**Key finding**: The divergence splits along the EVM-bypass vs EVM-call axis:
- Erigon and nethermind **bypass the EVM** for EIP-2935 → REVERT bytecode is irrelevant → they silently write to storage and produce the correct state
- Geth and besu **call the EVM** → REVERT propagates → geth panics; besu throws
- Revme/reth and ethrex are strict and reject

**Reachability**: synthetic Prague chain where the EIP-2935 contract is replaced with reverting bytecode. Not reachable on canonical mainnet (canonical bytecode cannot revert on SYSTEM_ADDRESS calls).
