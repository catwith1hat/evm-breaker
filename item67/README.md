# Item #67 — LOG0 / LOG1 / LOG2 / LOG3 / LOG4 at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the LOG-family opcodes (0xA0–0xA4) at Prague: gas formula `375 + n·375 + 8·len + memory_expansion`, static-context rejection, stack pop ordering (`offset, len, topic_1, …, topic_n`), memory read, log-record construction, and frame-level journal rollback on OOG/REVERT. The log-bloom derivation is covered at block-assembly level (brief cross-reference only, since it is not opcode-level).

EIP-7702 adds no new semantics here — LOG always uses the **executing** contract's address (via `contract.Address()` / `frame.getRecipientAddress()` / `input.target_address()` / `env.ExecutingAccount`); for an EIP-7702 delegation call the executing address is the designator account, not the delegate, same as for SSTORE. Verified in all six clients below.

## Surfaces audited

1. **Static-context rejection.** LOG* inside a static frame halts with `ErrWriteProtection` / `IllegalStateChange` / `StaticCallViolation` / `OpcodeNotAllowedInStaticContext` / `halt_static_call_violation`. Consumes all remaining gas (or 0 gas for the LOG itself in besu — the halting-frame bookkeeping takes care of the rest).
2. **Stack pop order.** Top to bottom: `offset, len, topic_1, …, topic_n`. Order matters for underflow-pattern matching but not for semantics of a successful execution.
3. **Gas formula.** `LogGas = 375` base + `n · LogTopicGas (375)` per topic + `LogDataGas (8)` per byte of data + quadratic memory expansion for `[offset, offset+len)`.
4. **Static context vs. gas check ordering.** Static rejection may happen before OR after the stack pop / gas computation — observationally equivalent because both error kinds halt the frame.
5. **Memory read.** Reads `len` bytes starting at `offset`, zero-padded past current memory size (memory was expanded during gas costing).
6. **Log record shape.** `Log { address: current_contract, topics: [topic_1 … topic_n], data: memory[offset..offset+len] }`, each topic is a 32-byte left-padded `H256`/`Bytes32`.
7. **Log append.** Appended to the per-frame log list (journaled) and rolled back on REVERT or exceptional halt.
8. **Journal rollback on OOG after log emission.** A LOG* that succeeds, followed by an opcode that OOGs in the same frame, rolls back the emitted log. Same snapshot pattern as access-list entries in item #66.
9. **Revert via REVERT opcode.** REVERT rolls back all state changes including logs; the log list is truncated to the pre-frame snapshot.
10. **EIP-7702 executing-address semantics.** For a frame whose recipient is a 7702-delegated account (designator `0xef0100‖X`), the LOG* uses the designator account address as the log's `address`, NOT `X`. This is because the frame's `recipient` / `target` / `env.ExecutingAccount` is set to the designator account when CALL follows the designator (item #63 semantics).

## Per-client constants (uniform)

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Base gas per LOG* | `params.LogGas = 375` | `gas::LOG = 375` | `params.LogGas = 375` | `GasCostOf.Log = 375` | `LOG_OPERATION_BASE_GAS_COST = 375` | `LOGN_STATIC = 375` |
| Per-topic gas | `params.LogTopicGas = 375` | `gas::LOGTOPIC = 375` | `params.LogTopicGas = 375` | `GasCostOf.LogTopic = 375` | `LOG_OPERATION_TOPIC_GAS_COST = 375` | `LOGN_DYNAMIC_BASE = 375` |
| Per-byte gas | `params.LogDataGas = 8` | `gas::LOGDATA = 8` | `params.LogDataGas = 8` | `GasCostOf.LogData = 8` | `LOG_OPERATION_DATA_BYTE_GAS_COST = 8` | `LOGN_DYNAMIC_BYTE_BASE = 8` |

Source pointers:

- **geth**: `core/vm/gas_table.go:226-254` (`makeGasLog`), `core/vm/instructions.go:932-957` (`makeLog`), `params/protocol_params.go:40,82,86`
- **erigon**: `execution/vm/gas_table.go:237-257`, `execution/vm/instructions.go:1474-1499`, `execution/protocol/params/protocol.go:45,87,91`
- **besu**: `evm/operation/LogOperation.java:42-73`, `evm/gascalculator/FrontierGasCalculator.java:100-107,462-471`
- **nethermind**: `Nethermind.Evm/Instructions/EvmInstructions.Stack.cs:726-773` (`InstructionLog<TGasPolicy, TOpCount>`), `Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:269-273` (`ConsumeLogEmission`), `Nethermind.Core/GasCostOf.cs:46-48`
- **revm**: `crates/interpreter/src/instructions/host.rs:316-347` (`log<const N>`), `crates/context/interface/src/cfg/gas_params.rs:514-518` (`log_cost`), `crates/context/interface/src/cfg/gas.rs:44-48`
- **ethrex/LEVM**: `crates/vm/levm/src/opcode_handlers/logging.rs:18-55` (`OpLogHandler<const N>`), `crates/vm/levm/src/gas_cost.rs:85-87,356-385` (`log`)

## Ordering table

| Step | geth | erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| a. static-context reject | first (before any pop/gas) | first | after popping offset+len | first | first (`require_non_staticcall!`) | first |
| b. pop `offset` | gas func peeks Back(0), exec fn pops | same | `popStackItem` | `PopUInt256` | `popn!` | `stack.pop`(2) |
| c. pop `len` | gas func peeks Back(1), exec fn pops | same | `popStackItem` | `PopUInt256` | (combined with b) | (combined) |
| d. memory expansion cost | inside gas func | inside | inside `logOperationGasCost` | explicit `UpdateMemoryCost` | inside `resize_memory!` | inside `gas_cost::log` |
| e. `LogGas + n·LogTopicGas + 8·len` | inside gas func | inside | inside `logOperationGasCost` | `ConsumeLogEmission(topicsCount, dataSize)` | inside `log_cost` | inside `gas_cost::log` |
| f. gas-available check | interpreter after gas func | same | `frame.getRemainingGas() < cost` | `UpdateGas` boolean | `gas!` macro | `increase_consumed_gas` |
| g. pop topics | inside exec fn, after gas charged | same | AFTER cost check | AFTER ConsumeLogEmission | AFTER `gas!` + `resize_memory!` | **BEFORE** gas charge |
| h. memory read | `Memory.GetCopy(mStart, mSize)` | same | `frame.readMemory` | `Memory.TryLoad` | `memory.slice_len(offset, len)` | `memory.load_range(offset, len)` |
| i. build log | `&types.Log{…}` | `&types.Log{…}` | `new Log(address, data, topics)` | `new LogEntry(…)` | `Log { address, data: LogData::new(topics, data) }` | `Log { address, topics, data }` |
| j. commit log | `StateDB.AddLog(log)` | `IntraBlockState.AddLog(log)` | `frame.addLog(log)` | `vm.AddLog(logEntry)` | `host.log(log)` | `tracer.log + substate.add_log(log)` |

### ethrex topic-pop-before-gas-charge (observational)

ethrex pops all `N` topics from the stack **before** charging gas (`logging.rs:28` is `pop::<N>()?` before `increase_consumed_gas` at line 38). The other five clients charge gas first, then pop topics (or pop before static check but still charge gas before topic pops — see besu/geth).

This is observationally equivalent for terminating executions because:
- If the stack has `< N + 2` items, ethrex halts with `StackUnderflow` without charging gas; all other clients would also fail — either the same underflow (besu/nethermind/revm pop offset+len first, then fail on topics) or OOG on insufficient gas (if enough stack for offset+len). In all cases the frame halts consuming all remaining gas.
- If the stack has `≥ N + 2` items but insufficient gas, ethrex pops topics then OOGs on `increase_consumed_gas`; the pops are irrelevant because the frame halts.

Therefore no observable divergence, but noted as a minor ordering difference worth a fuzzing vector.

### besu static-check vs. stack-pop ordering

Besu's LogOperation pops `dataLocation` and `numBytes` (`LogOperation.java:49-50`) **before** checking `frame.isStatic()` (line 52). If the call is static AND the stack has fewer than 2 items, besu throws the stack-underflow on the pop, not the static violation. Other clients check static first (before any pop).

Again, observationally equivalent — both halt the frame.

## Log-record address semantics

Per opcode, the LOG record's `address` field is the currently-executing contract, NOT the original `tx.to`:

- **geth** `instructions.go:947`: `Address: scope.Contract.Address()` — in a DELEGATECALL sub-frame this is the *caller's* address (the outer contract), per DELEGATECALL semantics. For a 7702-delegation call, the recipient is the designator account.
- **erigon** `instructions.go:1489`: `Address: scope.Contract.Address().Value()` — identical.
- **besu** `LogOperation.java:61`: `frame.getRecipientAddress()` — same semantics: recipient is the executing account (designator for 7702).
- **nethermind** `EvmInstructions.Stack.cs:759`: `vmState.Env.ExecutingAccount` — same.
- **revm** `host.rs:341`: `context.interpreter.input.target_address()` — same.
- **ethrex** `logging.rs:46`: `vm.current_call_frame.to` — same.

All six land on the same address in all call types (CALL/CALLCODE/DELEGATECALL/STATICCALL-for-LOG-inside-static-is-rejected/7702-delegation).

## Journal rollback

All six clients wrap LOG emission inside the frame's journal snapshot. On REVERT or exceptional halt (OOG, underflow, write-protection), the log list is truncated to the pre-frame length. Specifically:

- **geth/erigon**: `StateDB.AddLog` appends to `s.logs[thash]`; `journal.append(addLogChange{txhash: thash})` records the append; revert replays the journal in reverse and pops logs.
- **besu**: `frame.addLog` appends to the `MessageFrame`'s log list; `frame.revert()` / parent-frame propagation discards the child frame's logs.
- **nethermind**: `vm.AddLog` into the tx substate's log list; `TxSubstate.Restore(snapshot)` truncates on revert.
- **revm**: `host.log` appends to `Host::logs()`; `JournaledState::checkpoint_revert` truncates via stored snapshot length.
- **ethrex**: `substate.add_log` appends to `substate.logs`; `Substate::rollback` restores the length saved at frame entry.

Uniform semantics.

## Bloom filter derivation (block-level, brief)

Not an opcode surface, but closely related — the block header's `logsBloom` is the OR of all receipt blooms. Each receipt's bloom is computed from its logs via:

```
for each log L in receipt:
  for each item in [L.address, L.topic_1, …, L.topic_N]:
    h = keccak256(item)  (32 bytes)
    for i in [0, 2, 4]:
      bit_index = (((h[i] & 0x07) << 8) | h[i+1]) mod 2048   # low 11 bits
      bloom[2047 − bit_index] |= 1
```

Source pointers for reference in later items (#?):

- **geth**: `core/types/bloom9.go:104-165` — `CreateBloom(receipt)`, `bloomValues`, `BloomLookup`.
- **erigon**: same shape in `core/types/bloom9.go` (erigon forked from geth; has identical constants).
- **besu**: `ethereum/core/src/main/java/org/hyperledger/besu/datatypes/LogsBloomFilter.java` (builder applies 3 bit flips per item).
- **nethermind**: `Nethermind.Core/Bloom.cs` — `Add(LogEntry)` computes per-item hash and flips bits.
- **revm**: bloom computation lives in reth / alloy, not in revm itself — revm only produces `Log` records.
- **ethrex**: `crates/common/types/receipt.rs` / `crates/common/types/log_filter.rs`.

Because the bloom is purely a function of `(address, topics[])` of each log, and all six clients produce identical `(address, topics[])` from LOG*, the block-level bloom is consensus-uniform. Audited at receipt level in item #? (pending).

## Notable observations

- **Nethermind allocates a `Hash256[topicsCount]` per LOG*.** For LOG0 this is a zero-length array; for LOG4 it's a 4-element array of `Hash256` (32 bytes each). Not a correctness concern, but a potential allocation hot-path. Other clients use stack-local buffers.
- **revm uses `LogData::new(topics, data)` which `.expect("LogData should have <=4 topics")`** (`host.rs:343`). The expectation is guaranteed by `const N` being 0–4 at each monomorphization; no runtime failure mode.
- **besu uses `ImmutableList.builder` for topics** (`LogOperation.java:65-69`); other clients use raw arrays/vectors. Not consensus-relevant.
- **ethrex calls `vm.tracer.log(&log)` BEFORE `substate.add_log(log)`** (`logging.rs:50-51`). The tracer hook fires before the log is journalled. Other clients fire tracing hooks after commit, but this is a tracer-only observable, not a consensus observable.
- **geth's `BlockNumber` field on `types.Log` is non-consensus** (set from `interpreter.evm.Context.BlockNumber`). It's stripped during consensus-relevant encoding (RLP). erigon mirrors this. Other clients don't populate it at opcode time.
- **LOG in test frameworks:** the Ethereum Foundation tests provide a `logs` field in the post-state; divergence would typically be caught there, so item #67 is defensively audited rather than speculative.

## Differential fuzzing vectors

1. **F1 — LOG0 with empty data.** `LOG0(0, 0)`: gas = 375, memory unchanged, emits `Log{address, [], []}`.
2. **F2 — LOG0 with 32-byte data, no prior memory.** `LOG0(0, 32)`: gas = 375 + 8·32 + memory_expansion(0→32) = 375 + 256 + 3 = 634. Emits 32 zero bytes.
3. **F3 — LOG4 at gas boundary.** `LOG4(offset, len, t1..t4)` with `gas_remaining = 375 + 4·375 + 8·len + memory_expansion − 1`: frame OOGs without emitting log. Parent frame's log list unchanged.
4. **F4 — LOG inside STATICCALL.** STATICCALL into a contract that calls `LOG1(0, 0, 0x…)`: halts with write-protection violation, parent STATICCALL receives 0-success but no log.
5. **F5 — LOG in sub-frame, parent REVERTs.** Nested CALL emits `LOG1`, returns success, then caller REVERTs: outer tx's receipt has NO log (full rollback).
6. **F6 — LOG in sub-frame, sub REVERTs.** Nested CALL emits `LOG1`, then inner frame REVERTs: inner log discarded, outer sees 0 return and no log.
7. **F7 — LOG with `offset + len` overflow.** `LOG0(2^63, 2^63)`: all six must produce `ErrGasUintOverflow` / `OutOfGas` on the memory expansion calculation.
8. **F8 — LOG inside DELEGATECALL.** Delegated frame emits LOG with `address = caller` (the OUTER contract), not the delegate's address.
9. **F9 — LOG inside 7702-delegated frame.** Frame invoked via CALL to a 7702-delegated account. LOG's `address` is the designator account (the account carrying the delegation), NOT the delegate's address.
10. **F10 — topic truncation / left-pad.** `PUSH1 0xff; LOG1(0, 0)`: topic_1 should be `0x00…00ff` (left-padded to 32 bytes), NOT `0xff00…00`.
11. **F11 — stack underflow on topics.** `LOG3` with only 4 items on stack: halts with `StackUnderflow` (ethrex) or `OutOfGas` (other clients) after pop-from-empty. Parent frame sees halt, no log, all remaining gas consumed.
12. **F12 — memory expansion edge.** `LOG0(0, 32)` then `LOG0(32, 32)`: second LOG expands memory by another 32 bytes (expansion from 32→64), charging the incremental expansion cost, not the full expansion-from-zero cost.
13. **F13 — max topics (LOG4) with max data (32KB).** `LOG4(0, 32768, …)`: gas = 375 + 4·375 + 8·32768 + memory_expansion. Verify all six agree on overflow-free arithmetic up to this scale.
14. **F14 — log after SSTORE.** `SSTORE(slot, val); LOG0(0, 0); SSTORE(slot, old_val)`: on SSTORE#2 dirty-update path, confirm the LOG between them is journalled with the same snapshot depth.
15. **F15 — log inside a CREATE frame.** CREATE runs initcode that emits `LOG0`: the log's `address` is the CREATE-target address (the new contract), not the deployer.
16. **F16 — log inside a CREATE2 frame.** Same as F15 but with `address = keccak256(0xff || deployer || salt || keccak256(initcode))[12:]`.
17. **F17 — log from a system-call frame.** Prague system calls (EIP-2935 history-storage, EIP-7002 withdrawals, EIP-7251 consolidations, EIP-4788 beacon-root) run with `origin = SYSTEM_ADDRESS = 0xfffe`. If the target system contract emits a LOG, the log's `address` is the system-contract's address, not `SYSTEM_ADDRESS`. (Currently none of the four do.)
18. **F18 — bloom filter inclusion.** After F1 / F2, the receipt bloom should have exactly 3 bits set for each of `address`, `topic_1`, …, `topic_N` (up to 3·(1+N) bits, with possible collisions). Verify all six produce the same bloom bytes.
19. **F19 — LOG gas equals specification formula.** Exhaustive small grid: `n ∈ {0..4}, len ∈ {0, 1, 31, 32, 33, 63, 64, 65}`: every client must produce `375 + n·375 + 8·len + memory_expansion(len)` for the same initial memory state.

## Prior items overlap

- Item #23: transient storage — uses the same journal snapshot mechanism for rollback.
- Item #63: CALL-family — establishes the executing-address rules that LOG inherits.
- Item #64: transaction pre-execution — sets up the initial substate into which logs are appended.
- Item #66: EXTCODE*/BALANCE at Prague — adjacent account-introspection family, same journal rollback argument.

## Conclusion

No consensus-level divergence detected on LOG0–LOG4 at Prague. All six clients agree on constants (375/375/8), gas formula, stack ordering, static-context rejection, the `(address, topics, data)` record shape, and journal rollback semantics. Status: `no-divergence-pending-fuzzing`. Fuzzing priorities: F4 (static-context rejection), F8 (DELEGATECALL address), F9 (7702-delegation address), F10 (topic left-pad), F18 (bloom derivation cross-check).
