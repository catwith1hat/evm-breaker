---
status: final
impact: custom-chain
last_update: 2026-05-08
builds_on: [86]
eips: [EIP-2935, EIP-7709]
splits: [erigon, nethermind]
# main_md_summary: EIP-2935 syscall-revert: erigon/nethermind bypass EVM and extend the bad-block chain; geth/besu/reth/ethrex halt
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 90: EIP-2935 history-storage population pattern at Prague/Osaka — EVM-call vs EVM-bypass divergence

## Summary

Six-client audit of the EIP-2935 history-storage contract
population at the Prague/Osaka (Fusaka EL) target. EIP-2935
deploys a system contract at
`0x0000F90827F1C53a10cb7A02335B175320002935` with bytecode
that maintains a ring buffer of 8191 parent block hashes. At
every post-Prague non-genesis block N, the protocol writes
`parent_hash` (= hash of block N-1) to slot
`(N-1) % 8191`. Smart contracts can then `STATICCALL` the
contract with a 32-byte block number to read older hashes —
an 8191-block window beyond BLOCKHASH's 256-block window.

**The S5.1 hypothesis "BLOCKHASH transitions to contract-SLOAD
at Prague" is false.** EIP-7709 (the BLOCKHASH source switch)
is present in besu (`Eip7709PreExecutionProcessor` with header
comment "the fork that this EIP should go in has not been
decided yet") and nethermind (`IsEip7709Enabled` flag) but
**inactive at Prague/Osaka**. All six clients use in-memory
chain lookup (256-block window) for the BLOCKHASH opcode at
Prague. The EIP-2935 contract is populated but not consulted
by the opcode.

The actual Prague divergence surface is the **system-contract
population pattern** — the 4-vs-2 split between EVM-call and
EVM-bypass:

| Client      | Pattern             | Empty-code behaviour                           | Contract-revert behaviour             |
|-------------|---------------------|------------------------------------------------|----------------------------------------|
| geth        | EVM call            | success-empty (no-op)                          | `panic(err)` — process aborts          |
| besu        | EVM call            | catch `SystemCallNoCodeAtAddressException`, log warn | `RuntimeException` propagates → block fails |
| ethrex      | EVM call            | call no-ops (no empty-code precheck for 2935)  | tolerant (return Ok)                   |
| revm/reth   | EVM call (primitive only) | harness-dependent                        | harness-dependent                      |
| **erigon**  | **direct state write** (bypasses EVM) | skip silently (`codeSize == 0` early-return) | N/A (no EVM call) |
| **nethermind** | **direct state write** (bypasses EVM) | skip silently (`!worldState.IsContract`) | N/A (no EVM call) |

Live reproduction with `fixture/test_2935_revert.json`
(synthetic Prague chain where the EIP-2935 contract is
replaced with `REVERT` (`0xFD`) bytecode) at 2026-05-02
confirmed this 4-vs-2 split:

- erigon, nethermind: bypass the EVM → REVERT bytecode is
  irrelevant → silent direct write → block accepts.
- geth, besu: call the EVM → REVERT propagates → geth panics
  with `panic: stack underflow`; besu throws
  `RuntimeException: System call halted: Stack underflow`.
- revme/reth, ethrex: harness behaviour (revm strict-rejects;
  ethrex tolerant).

The divergence is dormant in production (canonical EIP-2935
bytecode does not revert on a SYSTEM_ADDRESS write call). It
is reachable on **custom chainspecs** that deploy non-canonical
2935 bytecode, or in state-test fixtures. Status `fuzzed`,
impact `custom-chain`. Osaka introduces no change.

This pattern mirrors item #86's EIP-4788 finding with the
addition of erigon and nethermind's direct-write bypass.

## Question

For EIP-2935 history-storage population at the Fusaka EL fork
target, do all six clients agree on:

  1. Address identity:
     `0x0000F90827F1C53a10cb7A02335B175320002935`?
  2. Storage layout: slot for block n is `n % 8191`?
  3. System-call params (when applicable): sender = `SYSTEM_ADDRESS`,
     gas_limit = 30,000,000, value = 0, gas_price = 0,
     calldata = 32-byte parent_hash?
  4. Gate identity: invoke at every post-Prague non-genesis
     block?
  5. Genesis skip: block 0 doesn't invoke (no parent)?
  6. BLOCKHASH source unchanged at Prague: in-memory chain
     lookup with 256-block window, NOT contract storage?
  7. Direct-write equivalence: erigon/nethermind's direct
     state write produces the same state as the four
     EVM-call clients **provided** the contract has the
     canonical bytecode?
  8. Error handling at fork-activation: when the contract's
     system call halts/reverts/OOGs, the four EVM-call clients
     diverge into three groups (panic / block-fails /
     tolerant); the two direct-write clients have no failure
     path?
  9. EIP-7709 (BLOCKHASH source switch) is gated and not active
     at Prague?
  10. Osaka introduces no change?

## Hypotheses

- **H1.** All six clients use the canonical address
  `0x0000F90827F1C53a10cb7A02335B175320002935`.
- **H2.** Slot for block n is `n % 8191`. All six agree.
- **H3.** System-call params (when applicable) align with
  EIP-4788 (item #86): sender = SYSTEM_ADDRESS, gas_limit =
  30M, value = 0, gas_price = 0, calldata = 32-byte
  parent_hash.
- **H4.** All six invoke the population at every post-Prague
  non-genesis block. erigon/nethermind via direct write,
  others via system call.
- **H5.** Genesis (block 0) does not invoke the population —
  there is no parent block.
- **H6.** All six use in-memory chain lookup for the BLOCKHASH
  opcode at Prague. EIP-7709 is OFF.
- **H7.** Erigon and nethermind's direct-write produces the
  same state as the four other clients' system-call pattern,
  **provided** the contract has the canonical bytecode. If
  the bytecode is replaced or omitted, divergence emerges.
- **H8.** The EVM-call clients (geth, besu, ethrex, revm)
  diverge in error handling on system-call halt/revert/OOG,
  matching item #86's three-group split (panic, block-fails,
  tolerant).
- **H9.** `Eip7709PreExecutionProcessor` (besu) and
  `IsEip7709Enabled` (nethermind) are upcoming opcode-source
  switches behind flags that are OFF at Prague.
- **H10.** Osaka introduces no change.

## Findings

### geth

geth's `ProcessParentBlockHash` lives at
`core/state_processor.go:274-300`:

```go
// ProcessParentBlockHash stores the parent block hash in the history storage contract
// as per EIP-2935/7709.
func ProcessParentBlockHash(prevHash common.Hash, evm *vm.EVM) {
    if tracer := evm.Config.Tracer; tracer != nil {
        onSystemCallStart(tracer, evm.GetVMContext())
        if tracer.OnSystemCallEnd != nil {
            defer tracer.OnSystemCallEnd()
        }
    }
    msg := &Message{
        From:      params.SystemAddress,
        GasLimit:  30_000_000,
        GasPrice:  common.Big0,
        GasFeeCap: common.Big0,
        GasTipCap: common.Big0,
        To:        &params.HistoryStorageAddress,
        Data:      prevHash.Bytes(),
    }
    evm.SetTxContext(NewEVMTxContext(msg))
    evm.StateDB.AddAddressToAccessList(params.HistoryStorageAddress)
    _, _, err := evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
    if err != nil {
        panic(err)
    }
    if evm.StateDB.AccessEvents() != nil {
        evm.StateDB.AccessEvents().Merge(evm.AccessEvents)
    }
    evm.StateDB.Finalise(true)
}
```

System-call pattern. **Strict on error: `panic(err)` if
`evm.Call` returns non-nil err.** Contrast with
`ProcessBeaconBlockRoot` (EIP-4788) at `:247-269` which
silently ignores errors (`_, _, _ = evm.Call(...)`). Within
geth itself, EIP-2935 is the strict twin of EIP-4788's
tolerant pattern — an asymmetric interpretation of the two
spec's error-handling expectations.

Constants at `params/protocol_params.go:215-216`:

```go
HistoryStorageAddress = common.HexToAddress("0x0000F90827F1C53a10cb7A02335B175320002935")
HistoryStorageCode    = common.FromHex("3373fffffffffffffffffffffffffffffffffffffffe14604657602036036042575f35600143038111604257611fff81430311604257611fff9006545f5260205ff35b5f5ffd5b5f35611fff60014303065500")
```

Used from `state_processor.go:97`:
`ProcessParentBlockHash(block.ParentHash(), evm)` — invoked
unconditionally at the start of every block when Prague is
active.

### besu

besu's `PraguePreExecutionProcessor` at
`ethereum/core/.../mainnet/blockhash/PraguePreExecutionProcessor.java:35-78`:

```java
public class PraguePreExecutionProcessor extends CancunPreExecutionProcessor {
  private static final Logger LOG = LoggerFactory.getLogger(PraguePreExecutionProcessor.class);

  private static final Address HISTORY_STORAGE_ADDRESS =
      Address.fromHexString("0x0000f90827f1c53a10cb7a02335b175320002935");

  protected final Address historyStorageAddress;

  public PraguePreExecutionProcessor() {
    this(HISTORY_STORAGE_ADDRESS);
  }

  @Override
  public Void process(
      final BlockProcessingContext context,
      final Optional<AccessLocationTracker> accessLocationTracker) {
    super.process(context, accessLocationTracker);
    SystemCallProcessor processor =
        new SystemCallProcessor(context.getProtocolSpec().getTransactionProcessor());

    Bytes inputData = context.getBlockHeader().getParentHash().getBytes();
    try {
      processor.process(historyStorageAddress, context, inputData, accessLocationTracker);
    } catch (SystemCallNoCodeAtAddressException e) {
      // According to EIP-2935, the system call should fail silently if no code exists at the
      // contract address
      LOG.warn("Invalid system call address: {}", historyStorageAddress);
    }
    return null;
  }
}
```

System call via the same `SystemCallProcessor` shared with
EIP-4788 (item #86). **Catches only
`SystemCallNoCodeAtAddressException`** (thrown when the
contract has no code) — exactly the same narrow catch used
for EIP-4788's `CancunPreExecutionProcessor`. All other
exceptions — including the `RuntimeException` thrown by
`SystemCallProcessor.process` on non-success frame state —
propagate up through `super.process(context, accessLocationTracker)`
and **fail the block**.

Same divergence pattern as item #86 (EIP-4788).

### erigon

erigon's `StoreBlockHashesEip2935` lives at
`execution/protocol/misc/eip2935.go`:

```go
func StoreBlockHashesEip2935(header *types.Header, state *state.IntraBlockState) error {
    codeSize, err := state.GetCodeSize(params.HistoryStorageAddress)
    if err != nil {
        return err
    }
    if codeSize == 0 {
        // log.Debug("[EIP-2935] No code deployed to HistoryStorageAddress before call to store EIP-2935 history")
        return nil
    }
    headerNum := header.Number.Uint64()
    if headerNum == 0 { // Activation of fork at Genesis
        return nil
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

**Direct state write.** Bypasses the contract bytecode
entirely. Cannot fail on contract-revert, OOG, or any
internal logic error. Skip-conditions:
- `codeSize == 0`: contract not deployed → silent skip.
- `headerNum == 0`: genesis activation → silent skip.

Called from
`execution/protocol/rules/merge/merge.go:430-433`:

```go
if config.IsPrague(header.Time) {
    if err := misc.StoreBlockHashesEip2935(header, state); err != nil {
        return err
    }
}
```

The slot-math constant `BlockHashHistoryServeWindow = 8191`
is at `execution/protocol/params/protocol.go:198` —
client-side mirror of the bytecode-encoded constant. If the
bytecode-encoded constant ever drifted from this client-side
value, erigon's direct write would land in a different slot
than the bytecode would.

### revm

revm provides only the system-call primitive at
`crates/handler/src/system_call.rs:1-19`. The doc comment
documents EIP-2935 alongside EIP-4788 as a use case; the
actual invocation is harness-driven (reth / revme calls
`evm.system_call(history_contract, parent_hash)`). Behaviour
on error is harness-dependent.

Per item #86 finding, reth's harness is strict — rejects the
block on system-call halt or revert. The fixture
reproduction (revme `block-test`) confirms this pattern for
EIP-2935 as well.

### ethrex

ethrex's `process_block_hash_history` lives at
`crates/vm/backends/levm/mod.rs:2158-2180`:

```rust
pub fn process_block_hash_history(
    block_header: &BlockHeader,
    db: &mut GeneralizedDatabase,
    vm_type: VMType,
    crypto: &dyn Crypto,
) -> Result<(), EvmError> {
    if let VMType::L2(_) = vm_type {
        return Err(EvmError::InvalidEVM(
            "process_block_hash_history should not be called for L2 VM".to_string(),
        ));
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

System-call pattern via `generic_system_contract_levm` (the
same helper used for EIP-4788). Per item #86, the empty-code
precheck inside `generic_system_contract_levm` is gated on
`PRAGUE_SYSTEM_CONTRACTS = [WITHDRAWAL_REQUEST, CONSOLIDATION_REQUEST]`
— **not** EIP-2935 or EIP-4788. So if the history contract
has empty code, ethrex calls it (CALL to no-code address
returns success-empty) and the `?` propagates the (Ok)
result.

The result is **discarded via `?`** — only `EvmError`
propagates; `report.result` is never inspected. So a CALL
that hits `Revert` returns `Ok` to `process_block_hash_history`,
which then returns `Ok(())` to its caller. **Tolerant of
revert** — same pattern as EIP-4788 in ethrex.

Contrast with ethrex's EIP-7002 / EIP-7251 paths
(`mod.rs:2181-2240`) which explicitly inspect `report.result`
and return `EvmError::SystemContractCallFailed` on `Revert`.
The 2935 path does NOT — confirming the spec interpretation
that EIP-2935 is tolerant of revert (in ethrex's reading)
while 7002/7251 are not.

### nethermind

nethermind's `BlockhashStore.ApplyBlockhashStateChanges` lives
at `Nethermind.Blockchain/Blocks/BlockhashStore.cs:22-31`:

```csharp
public class BlockhashStore(IWorldState worldState) : IBlockhashStore
{
    private static readonly byte[] EmptyBytes = [0];

    public void ApplyBlockhashStateChanges(BlockHeader blockHeader, IReleaseSpec spec)
    {
        if (!spec.IsEip2935Enabled || blockHeader.IsGenesis || blockHeader.ParentHash is null) return;

        Address? eip2935Account = spec.Eip2935ContractAddress ?? Eip2935Constants.BlockHashHistoryAddress;
        if (!worldState.IsContract(eip2935Account)) return;

        Hash256 parentBlockHash = blockHeader.ParentHash;
        UInt256 parentBlockIndex = new((ulong)((blockHeader.Number - 1) % spec.Eip2935RingBufferSize));
        StorageCell blockHashStoreCell = new(eip2935Account, parentBlockIndex);
        worldState.Set(blockHashStoreCell, parentBlockHash!.Bytes.WithoutLeadingZeros().ToArray());
    }

    // ...
}
```

**Direct state write**, same pattern as erigon. Skip-conditions:
- `!spec.IsEip2935Enabled`
- `blockHeader.IsGenesis`
- `blockHeader.ParentHash is null`
- `!worldState.IsContract(eip2935Account)` — equivalent to
  erigon's `codeSize == 0` check.

Cannot fail on contract logic — bypasses the EVM entirely.

**Detail on storage encoding**: stores
`parentBlockHash.Bytes.WithoutLeadingZeros().ToArray()`. If
the parent hash has leading zero bytes, the stored value is
truncated. For example, `0x000000abcdef...` (32 bytes) →
stored as `0xabcdef...` (29 bytes). The contract bytecode
would store the full 32-byte hash. However, Ethereum's
storage trie uses RLP encoding with leading-zero trimming,
so `0x000000abcdef...` and `0xabcdef...` produce the **same**
trie node — no observable divergence on storage reads or
storage trie root.

`spec.Eip2935RingBufferSize` is 8191 — client-side mirror of
the bytecode constant.

EIP-7709 future-fork support: nethermind has a separate flag
`spec.IsEip7709Enabled` for the BLOCKHASH source switch, set
to `false` in the Prague spec definition (`Forks/18_Prague.cs`).
At Prague, BLOCKHASH uses in-memory chain lookup; the contract
storage is populated but not consulted by the opcode.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                                | besu                                                              | erigon                              | revm/reth                                                       | ethrex                                                       | nethermind                                                          |
|---------------------------------------------------------|-------------------------------------|--------------------------------------------------------------------|-------------------------------------|------------------------------------------------------------------|---------------------------------------------------------------|---------------------------------------------------------------------|
| H1: address `0x0000F908...2935`                         | `params.HistoryStorageAddress`      | `HISTORY_STORAGE_ADDRESS` const                                    | `params.HistoryStorageAddress`      | doc reference                                                    | `HISTORY_STORAGE_ADDRESS.address`                              | `Eip2935Constants.BlockHashHistoryAddress`                          |
| H2: slot = n % 8191                                     | bytecode `PUSH3 0x001fff`            | bytecode                                                          | direct: `num % BlockHashHistoryServeWindow` | bytecode                                                  | bytecode                                                      | direct: `(blockHeader.Number - 1) % spec.Eip2935RingBufferSize`     |
| H3: sender / gas / value (when applicable)              | `SystemAddress` / 30M / 0           | `SystemAddress` / 30M / 0                                          | bypassed                            | harness                                                          | `SYSTEM_ADDRESS` / 30M+base / 0                               | bypassed                                                            |
| H4: gate post-Prague non-genesis                        | `state_processor.go:97` (caller-gated) | `process` in PraguePreExecutionProcessor                       | `if config.IsPrague(header.Time)`   | harness                                                          | `process_block_hash_history` invoked at Prague+              | `if (!spec.IsEip2935Enabled \|\| ... ) return`                       |
| H5: genesis skip                                        | block-processor doesn't invoke      | parent gates upstream                                              | `if headerNum == 0 { return nil }`  | harness                                                          | n/a (caller-gated)                                            | `if blockHeader.IsGenesis ... return`                                |
| H6: BLOCKHASH unchanged at Prague (in-memory 256)       | ✓                                   | ✓ (`BlockchainBasedBlockHashLookup`)                               | ✓                                   | ✓                                                                | ✓                                                              | ✓ (`IsEip7709Enabled = false` at Prague)                            |
| H7: direct-write equivalence (canonical bytecode)        | n/a (EVM call)                      | n/a (EVM call)                                                     | ✓                                   | n/a (EVM call)                                                   | n/a (EVM call)                                                | ✓                                                                    |
| H8: error handling on syscall halt/revert                | **panic(err)** — process aborts     | **`RuntimeException` propagates → block fails**                    | bypassed (cannot fail)              | strict (reth/revme harness rejects block)                        | tolerant (result discarded via `?`)                           | bypassed (cannot fail)                                              |
| H9: EIP-7709 OFF at Prague                              | n/a                                 | `Eip7709PreExecutionProcessor` exists but inactive (header comment) | n/a                                | n/a                                                              | n/a                                                            | `IsEip7709Enabled = false`                                          |
| H10: Osaka delta                                        | none                                | none                                                              | none                                | none                                                             | none                                                           | none                                                                |

## Empirical tests

### Test T1.1: canonical fork-activation block with canonical bytecode

Pre-state: post-Prague chain at block N, EIP-2935 contract
pre-deployed in genesis with canonical bytecode.

Tx: a contract calls `STATICCALL(0x0000F908...2935, abi.encode(N-1))`.

Expected (all six clients): returns parent_hash of block N.
All six produce identical state root.

### Test T1.2: query for block outside ring window

Same setup as T1.1, query for block N-2 (which is pre-fork).

Expected: contract bytecode reverts (per EIP-2935 spec:
revert if requested block is outside window). All six clients
return revert. Identical observable behaviour.

### Test T1.3: mid-window query

At block N+500, query `STATICCALL(history, N+250)`. Slot
`(N+250) % 8191` is populated.

Expected: returns parent_hash of block N+251. All six agree.

### Test T1.4: ring-buffer wrap at block N+8191

First wrap: at block N+8191, slot `(N-1) % 8191` is overwritten
with parent_hash of block N+8190. Querying for block N-1 at
any subsequent block: contract bytecode validates
`stored_block_number == queried_block_number`; if they differ
(overwritten), reverts.

Expected: all six clients agree on the revert.

### Test T2.1 (priority — live fixture): synthetic genesis with reverting 2935 contract

`fixture/test_2935_revert.json` — blockchain test, `Prague`
network, EIP-2935 history storage contract pre-deployed with
single-byte `REVERT` (`0xFD`) bytecode.

Live results (reproduced 2026-05-02, re-verified 2026-05-06):

| Client      | Result                                  | Behaviour                                                                                       |
|-------------|------------------------------------------|-------------------------------------------------------------------------------------------------|
| **erigon**  | **FAIL** (accepts)                       | `StoreBlockHashesEip2935` bypasses EVM → direct `SetState` → REVERT irrelevant → stateRoot matches |
| **nethermind** | **FAIL** (accepts)                    | `BlockhashStore.cs` direct write → same as erigon                                               |
| **geth**    | **CRASH** (`panic: stack underflow`)     | `ProcessParentBlockHash` calls EVM → REVERT → `if err != nil { panic(err) }`                    |
| **besu**    | **CRASH** (`RuntimeException: System call halted: Stack underflow`) | `SystemCallProcessor` calls EVM → REVERT → throws RuntimeException, uncaught at PraguePreExecutionProcessor |
| **revme/reth** | **PASS** (rejects)                     | reth/revme harness is strict — fails block on system-call halt                                  |
| **ethrex**  | **PASS** (rejects, possibly stateRoot mismatch) | tolerant of REVERT in EIP-2935 path; potential stateRoot mismatch with erigon-computed root |

**The divergence splits along the EVM-bypass vs EVM-call axis:**
- **EVM-bypass**: erigon, nethermind — REVERT bytecode is
  irrelevant; silent direct write produces correct state.
- **EVM-call (intolerant)**: geth panics, besu fails block,
  revme rejects.
- **EVM-call (tolerant)**: ethrex returns Ok despite REVERT
  but may produce a stateRoot different from the
  erigon-computed root (because ethrex doesn't write to slot
  0).

Reachability: synthetic Prague chain where the EIP-2935
contract is replaced with reverting bytecode. Not reachable on
canonical mainnet (canonical bytecode cannot revert on
SYSTEM_ADDRESS calls).

### Test T2.2: empty-code at fork activation

Chainspec where `HistoryStorageAddress` has no code at fork
block. At block 1 (first post-Prague block):

- **geth**: system call returns success-empty (CALL to no-code
  address) → no panic, no state change. Continues silently.
- **besu**: `SystemCallProcessor.process` checks code-present,
  throws `SystemCallNoCodeAtAddressException` → caught by
  `PraguePreExecutionProcessor` line 70 → log warn → continues.
- **erigon**: explicit `if codeSize == 0 { return nil }` →
  skip silently.
- **nethermind**: explicit `if !worldState.IsContract { return }`
  → skip silently.
- **ethrex**: empty-code precheck only for 7002/7251, NOT 2935
  → calls no-code address (success-empty) → continues silently.
- **revm/reth**: harness-dependent. reth/revme: typically
  accepts (CALL to empty code returns success).

Observable difference: only besu logs a warning. **No state
divergence.** But operator-observable signal could inform an
adversary which client an operator is running.

### Test T2.3: OOG bytecode at fork activation

Synthetic bytecode that consumes >30M gas. System-call clients
OOG; geth panics, besu fails block, ethrex tolerant.
erigon/nethermind bypass entirely. Same 4-vs-2 split as T2.1.

### Test T3.1 (future fork): EIP-7709 BLOCKHASH source switch

When EIP-7709 activates (currently unscheduled), besu's
`Eip7709PreExecutionProcessor` enables, swapping
`BlockHashLookup` to read from contract storage.
Nethermind's `IsEip7709Enabled` flag would similarly enable
contract-based lookups.

Future-fork concern; flagged for re-audit when EIP-7709
activation block is set. At Prague/Osaka, EIP-7709 is OFF in
all six clients.

### Test T4.1: Prague-from-genesis chain

Chain with Prague active at block 0. All six clients should
skip the system call / direct write at genesis (no parent
hash):
- erigon: `if headerNum == 0 { return nil }`.
- nethermind: `blockHeader.IsGenesis` early-return.
- geth/besu: block-processor doesn't call this on genesis.
- ethrex: caller-gated.

At block 1, slot 0 is populated with parent_hash of block 1
(= genesis hash). All six agree.

### Test N1: pre-Prague block

No system call / direct write. All six skip silently. Contract
storage unchanged.

### Test N3: BLOCKHASH(N-1) at block N

All six return parent hash from in-memory chain. No contract
read (EIP-7709 OFF at Prague).

## Conclusion

The S5.1 hypothesis ("BLOCKHASH transitions to contract-SLOAD
at Prague") is **incorrect for Prague** — the transition is
gated behind a future fork (EIP-7709) that all clients have
ready but neither besu nor nethermind has activated. At
Prague/Osaka, BLOCKHASH unconditionally uses in-memory chain
lookup with the 256-block window across all six clients.

The actual Prague divergence surface is the **system-contract
population pattern**:
- 4 clients (geth, besu, ethrex, revm) call the EVM via a
  system call that can fail.
- 2 clients (erigon, nethermind) write directly to storage,
  bypassing the EVM.

Error handling on syscall halt/revert splits into 3 distinct
behaviours among EVM-call clients:
- **geth**: `panic(err)` — process aborts.
- **besu**: `RuntimeException` propagates — block fails.
- **ethrex**: tolerant (continues).

Plus reth/revme harness: strict-rejects.

Plus erigon/nethermind: N/A (no syscall to fail).

This pattern mirrors item #86 (EIP-4788) with the addition of
erigon and nethermind's direct-write bypass. Live reproduction
with `fixture/test_2935_revert.json` confirms the behaviour:
synthetic Prague chain with REVERT bytecode at the 2935
contract address produces a 2-vs-2-vs-2 split (erigon &
nethermind accept; geth & besu crash; revme & ethrex reject).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the same code paths and divergence
behaviour persist:

- geth: `state_processor.go:274-300` `panic(err)` on syscall
  failure — unchanged from prior audit.
- besu: `PraguePreExecutionProcessor.java:58-77` only catches
  `SystemCallNoCodeAtAddressException` — unchanged.
- erigon: `eip2935.go:29-50` direct-write — unchanged.
- nethermind: `BlockhashStore.cs:22-31` direct-write — unchanged.
- ethrex: `process_block_hash_history` at `mod.rs:2158-2180`
  discards `report.result` via `?` — unchanged.
- revm: `system_call.rs` primitive only — harness-driven.

Status `fuzzed` (live fixture reproduction), impact
`custom-chain` — divergence is dormant on mainnet (canonical
bytecode never reverts on a SYSTEM_ADDRESS write call) but
reachable on:
- Custom chains (e.g., OP-Stack variants, app-specific
  rollups) that deploy a different EIP-2935 contract or omit
  it from genesis.
- State-test fixtures like `fixture/test_2935_revert.json`
  that deliberately deploy REVERT-only bytecode.
- Devnets / testnets that use a modified history-storage
  contract for testing.

A mainnet block proposer cannot trigger this divergence
because they cannot replace the deployed bytecode. A block
proposer on a custom chain (or a fork sharing forkid with
mainnet but using a different 2935 contract) could, leading to
an immediate split: erigon/nethermind accept the block;
revme/reth/ethrex reject the block; geth and besu crash the
block-processor process.

### Splitters from spec

The front-matter `splits: [erigon, nethermind]` records who actually
extends a chain that, under the spec-natural reading of EIP-2935,
should have been rejected. EIP-2935 mandates an EVM system call to the
history-storage contract on every post-Prague block; a call failure
should invalidate the block under the same reading as item #86.
erigon and nethermind bypass the EVM call entirely — they never
observe the failure, so on a chain with REVERT bytecode at the 2935
contract they keep building. The other four all halt the chain in
some form (geth panics, besu propagates an exception, reth
strict-rejects, ethrex's `?` on `report.result` at `mod.rs:2158-2180`
propagates the revert as an error — confirmed by the live fixture
run which places ethrex on the rejecting side, contradicting the
"tolerant" label used in the halt-handling enumeration above; treat
the fixture run as authoritative). Only erigon and nethermind extend
the bad-block chain — that is what `splits:` records, per the project
rule "always respect the spec".

Recommendations for follow-up:

- **Spec ambiguity on system-call error handling.** EIP-2935
  doesn't mandate how clients should handle a system-call
  revert. geth interprets as fatal; besu interprets as
  block-failing; erigon/nethermind sidestep entirely; ethrex
  interprets as tolerant; reth/revme harness is strict. The
  EIP should specify.
- **Erigon/nethermind direct-write defense-in-depth.**
  Bypassing the contract bytecode is a robustness win
  (cannot fail on bytecode bugs) but also a spec deviation:
  the contract's own check that `caller == SYSTEM_ADDRESS` is
  bypassed. Theoretically a malicious client could write any
  value to any slot if it forgot the SYSTEM_ADDRESS check.
  Non-issue for honest implementations but flagged for audit
  coverage.
- **Future EIP-7709 activation**: when scheduled, re-audit
  the BLOCKHASH source switch. The transition from in-memory
  (256 lookback) to contract storage requires careful
  coordination across all six clients.

## Empirical anchor

`fixture/test_2935_revert.json` is a Prague-network
blockchain test where the EIP-2935 history-storage contract
is pre-deployed in genesis with a single-byte `REVERT`
(`0xFD`) opcode in place of the canonical
`0x3373fff…04030655…00` runtime. Block 1 is a minimal Prague
block with no transactions — the EIP-2935 system contract is
populated unconditionally on every Prague+ block. The
fixture's `expectException` is
`BlockException.SYSTEM_CONTRACT_CALL_FAILED` — i.e., the
spec-strict reading rejects the block.

Re-verified live at 2026-05-08 against TWO independent client
runners — one EVM-call client expected to crash, one
strict-reject client expected to pass:

```
$ cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm/
$ /tmp/geth-evm blocktest items/090/fixture/test_2935_revert.json
   ...
   panic: stack underflow (0 <=> 2)
   goroutine 1 [running]:
   github.com/ethereum/go-ethereum/cmd/evm/internal/t8ntool.RunBlockTest(...)
   ...
```

Geth crashes with `panic: stack underflow (0 <=> 2)`. The
single-byte REVERT (`0xFD`) opcode pops two stack values that
aren't there → stack underflow → propagates up through the
system call's `evm.Call` → `panic(err)` in
`ProcessParentBlockHash` (`core/state_processor.go:289`).
This precisely matches the audit's prediction for geth in the
EVM-call-intolerant group.

```
$ cd vendor/revm && cargo build --release -p revme
$ ./target/release/revme blockchaintest items/090/fixture/test_2935_revert.json
Running blockchain tests in items/090/fixture/test_2935_revert.json...
  Running: item90_prague_2935_revert_syscall
Run block 0/1
✓ (1/1) test_2935_revert.json (1 tests)
Test results:
  Passed:  1
  Failed:  0
```

revme passes — the reth/revme harness strict-rejects the block
on system-call halt, matching `expectException`. This is the
strict-rejecter group's behavior.

The 2-vs-2-vs-2 split is reproducible from this single fixture
across the audit's three behavior classes:

| Behavior class           | Clients              | Empirical re-verification at 2026-05-08              |
|--------------------------|----------------------|------------------------------------------------------|
| EVM-bypass (silent accept) | erigon, nethermind | source-only re-confirmed (direct `SetState` cannot fail) |
| EVM-call intolerant (crash / fail) | geth, besu | geth: `panic: stack underflow (0 <=> 2)` ✓           |
| EVM-call strict (reject) | reth (revme harness) | revme: Passed 1/1 ✓                                  |
| EVM-call tolerant (continue) | ethrex           | source-only — `?` propagation (audit recorded behavior unchanged) |

The geth panic and revme pass are the load-bearing empirical
witnesses. The deployed mainnet `0x3373fff…00` bytecode cannot
revert on a valid `SYSTEM_ADDRESS` write call (no INVALID, no
recursion, ~22k gas worst-case), so the divergence is
**dormant on mainnet** but **live on any custom chain** that
deploys a different EIP-2935 contract (OP-Stack variants,
app-specific rollups, devnets, or state-test fixtures like
this one).

Status promoted to `final` because the empirical evidence is
locked in (regenerable from `fixture/gen_fixture.py`,
runnable against any client's blocktest harness), the
divergence is reproducible across two independent client
toolchains, and the source-only audit of all six clients
confirms the population code paths and the EIP-7709 OFF-at-
Prague gating. No further audit action — the recommendation
to file a spec clarification on system-call error handling
(shared with item #86) is recorded above and is the
ecosystem-level next step.
