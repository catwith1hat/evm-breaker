---
status: final
impact: none
last_update: 2026-05-08
builds_on: [55, 56, 58, 63, 65, 66]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 67: LOG0 / LOG1 / LOG2 / LOG3 / LOG4 at Prague/Osaka

## Summary

Six-client audit of the LOG-family opcodes (`0xA0–0xA4`) at
Prague/Osaka. All six clients agree on the gas formula
(`375 + n × 375 + 8 × len + memory_expansion`), the static-context
rejection (write-protection halt), the `(address, topics, data)`
log-record shape, and journal-rollback semantics on REVERT /
exceptional halt. Constants identical bit-for-bit:
`LogGas = 375`, `LogTopicGas = 375`, `LogDataGas = 8`. The log's
`address` field is uniformly the **executing** account
(`scope.Contract.Address()` / `frame.getRecipientAddress()` /
`vmState.Env.ExecutingAccount` / `interpreter.input.target_address()`
/ `vm.current_call_frame.to`), which under DELEGATECALL is the
caller's address and under EIP-7702 delegation is the designator
account (NOT the delegate). Two micro-ordering differences observed
(ethrex pops topics before charging gas; besu pops `offset`/`len`
before checking static), both observably equivalent because the frame
halts in either case. Status `source-code-reviewed`. Osaka introduces
no change to the LOG family.

## Question

For LOG0–LOG4 at the Fusaka EL fork target, do all six clients agree
on:

  1. Gas formula `LogGas + n × LogTopicGas + len × LogDataGas + memory_expansion`?
  2. Static-context rejection: LOG* inside a static frame halts with
     write-protection consuming all remaining gas?
  3. Log record shape: `Log { address: executing, topics: [...], data: memory[offset..offset+len] }`
     with each topic left-padded to 32 bytes?
  4. EIP-7702 / DELEGATECALL semantics: log's `address` is the
     executing account (designator under 7702; caller under
     DELEGATECALL)?
  5. Journal rollback: log discarded on REVERT / exceptional halt
     after emission?
  6. Bloom filter derivation (block-level): bit-for-bit consensus on
     `(address, topics)` → 2048-bit bloom?

## Hypotheses

- **H1.** All six clients use `LogGas = 375`, `LogTopicGas = 375`,
  `LogDataGas = 8`.
- **H2.** Static-context rejection fires in every client; halt kind
  is one of `ErrWriteProtection` / `ILLEGAL_STATE_CHANGE` /
  `OpcodeNotAllowedInStaticContext` / `StaticCallViolation`; full
  frame gas burned.
- **H3.** Log address = executing-account address; topics
  left-padded to 32 bytes; data is `memory[offset..offset+len]`
  zero-padded past current memory size (memory expanded during
  gas charging).
- **H4.** EIP-7702-delegation call: log address = designator
  account (item #63 cross-reference). DELEGATECALL: log address =
  caller's address.
- **H5.** All six clients journal log emissions; REVERT or
  exceptional halt discards logs added in the failing frame.
- **H6.** Bloom is a function only of `(address, topics)` — uniform
  derivation by every client (or by reth/alloy outside revm).
- **H7.** Osaka introduces no change to LOG* gas, formula, or
  semantics.

## Findings

### geth

Constants at `params/protocol_params.go:42, 84, 88`:

```go
// params/protocol_params.go:42, 84, 88
LogDataGas            uint64 = 8     // Per byte in a LOG* operation's data.
...
LogGas                uint64 = 375   // Per LOG* operation.
...
LogTopicGas           uint64 = 375
```

H1 ✓.

`makeLog` at `core/vm/instructions.go:1077–1099`:

```go
// core/vm/instructions.go:1077–1099
func makeLog(size int) executionFunc {
    return func(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
        if evm.readOnly {
            return nil, ErrWriteProtection
        }
        topics := make([]common.Hash, size)
        stack := scope.Stack
        mStart, mSize := stack.pop(), stack.pop()
        for i := 0; i < size; i++ {
            addr := stack.pop()
            topics[i] = addr.Bytes32()
        }

        d := scope.Memory.GetCopy(mStart.Uint64(), mSize.Uint64())
        evm.StateDB.AddLog(&types.Log{
            Address: scope.Contract.Address(),
            Topics:  topics,
            Data:    d,
        })

        return nil, nil
    }
}
```

Static-reject first; topics left-padded via `addr.Bytes32()`; address
= `scope.Contract.Address()` (executing). H2, H3, H4 ✓.

`makeGasLog` at `core/vm/gas_table.go:229–256`:

```go
// core/vm/gas_table.go:229–256 (excerpted)
func makeGasLog(n uint64) gasFunc {
    return func(evm *EVM, contract *Contract, stack *Stack, mem *Memory, memorySize uint64) (GasCosts, error) {
        requestedSize, overflow := stack.back(1).Uint64WithOverflow()
        if overflow {
            return GasCosts{}, ErrGasUintOverflow
        }

        gas, err := memoryGasCost(mem, memorySize)
        ...

        if gas, overflow = math.SafeAdd(gas, params.LogGas); overflow {
            return GasCosts{}, ErrGasUintOverflow
        }
        if gas, overflow = math.SafeAdd(gas, n*params.LogTopicGas); overflow {
            return GasCosts{}, ErrGasUintOverflow
        }

        var memorySizeGas uint64
        if memorySizeGas, overflow = math.SafeMul(requestedSize, params.LogDataGas); overflow {
            return GasCosts{}, ErrGasUintOverflow
        }
        ...
    }
}
```

`base + n × topicGas + len × dataGas + memory_expansion` with
overflow-checked arithmetic. H1, H3 ✓.

H5 ✓ via `StateDB.AddLog → journal.append(addLogChange{txhash})` →
revert pops on `RevertToSnapshot`. H6 ✓ via
`core/types/bloom9.go:104–165` (`CreateBloom`). H7 ✓.

### besu

Constants in `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/FrontierGasCalculator.java:100–107, 462–471`:
`LOG_OPERATION_BASE_GAS_COST = 375`, `LOG_OPERATION_TOPIC_GAS_COST =
375`, `LOG_OPERATION_DATA_BYTE_GAS_COST = 8`.

`evm/src/main/java/org/hyperledger/besu/evm/operation/LogOperation.java:42–73`:

  * `:49–50` pop `dataLocation, numBytes` *before* checking
    `frame.isStatic()` at `:52`. If the call is static AND the stack
    has fewer than 2 items, besu throws `StackUnderflow` instead of
    `ILLEGAL_STATE_CHANGE`. Both halt the frame; observably
    equivalent.
  * `:61` `address = frame.getRecipientAddress()` — executing-account
    semantics. H3, H4 ✓.
  * `:65–69` topics built via `ImmutableList.builder` and left-padded
    to 32 bytes.

H1, H2, H5 ✓. H6 ✓ via `LogsBloomFilter` builder. H7 ✓.

### erigon

Mirror of geth. `execution/protocol/params/protocol.go:45, 87, 91`
constants. `execution/vm/instructions.go:1474–1499` `makeLog` is
bit-equivalent to geth (uses `IntraBlockState.AddLog`). H1–H7 ✓.

### revm

Constants at `crates/context/interface/src/cfg/gas.rs:44–48`:
`gas::LOG = 375`, `gas::LOGTOPIC = 375`, `gas::LOGDATA = 8`. H1 ✓.

`crates/interpreter/src/instructions/host.rs:316–347` (`log<const N>`):
  * `require_non_staticcall!(context.interpreter)` — H2 ✓ first.
  * `popn!([offset, len], context.interpreter)` then loop over
    `N` topics via `popn_top!`.
  * `log_cost(N as u64, len as u64)` charged via `gas!` macro
    (`crates/context/interface/src/cfg/gas_params.rs:514–518`).
  * `address: context.interpreter.input.target_address()` — H3, H4 ✓.
  * `LogData::new(topics, data).expect("LogData should have <=4 topics")`
    — guaranteed by `const N` being 0..4 at each monomorphization;
    no runtime failure mode.
  * `host.log(log)` appends to `Host::logs()`.

H5 ✓ via journal `checkpoint_revert` truncation. H6 ✓ — bloom lives
in alloy/reth outside revm; consensus-equivalent. H7 ✓.

### ethrex

Constants in `crates/vm/levm/src/gas_cost.rs:85–87, 356–385`:
`LOGN_STATIC = 375`, `LOGN_DYNAMIC_BASE = 375`,
`LOGN_DYNAMIC_BYTE_BASE = 8`. H1 ✓.

`crates/vm/levm/src/opcode_handlers/logging.rs:18–55` (`OpLogHandler<const N>`):
  * Pops all `N` topics from stack **before** charging gas
    (`logging.rs:28` is `pop::<N>()?` before `increase_consumed_gas`
    at `:38`). Other clients charge gas first. Observably equivalent
    because if the stack is short, ethrex halts with `StackUnderflow`
    without charging gas; if the stack is sufficient but gas is
    insufficient, ethrex pops topics then OOGs and the frame halts —
    pops irrelevant.
  * `:46` `address = vm.current_call_frame.to` — H3, H4 ✓.
  * `:50–51` `vm.tracer.log(&log)` then `substate.add_log(log)` —
    tracer hook fires before the log is journalled (non-consensus).

H2 ✓ (static-reject before gas in the EXTCODE* style). H5 ✓ via
`Substate::rollback` (item #56 finding). H6 ✓ via
`crates/common/types/receipt.rs`. H7 ✓.

### nethermind

Constants in `Nethermind.Core/GasCostOf.cs:46–48`: `Log = 375`,
`LogTopic = 375`, `LogData = 8`. H1 ✓.

`Nethermind.Evm/Instructions/EvmInstructions.Stack.cs:726–773`
(`InstructionLog<TGasPolicy, TOpCount>`):
  * Static-reject first (`if (vmState.IsStatic) return StaticCallViolation`).
  * `PopUInt256(out offset, out len)` then `PopAddress` for each topic.
  * `ConsumeLogEmission(topicsCount, dataSize)` at
    `Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:269–273` charges
    `LogGas + n × LogTopic + len × LogData + memory_expansion`.
  * `:759` `vmState.Env.ExecutingAccount` — H3, H4 ✓.
  * Allocates `Hash256[topicsCount]` per LOG (LOG0 = empty array).

H2, H5 ✓. H6 ✓ via `Nethermind.Core/Bloom.cs`. H7 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 `LogGas = 375`, `LogTopicGas = 375`, `LogDataGas = 8` | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 static-reject (write-protection) | ✓ first | ✓ after offset+len pop | ✓ first | ✓ `require_non_staticcall!` | ✓ first | ✓ first |
| H3 log shape `(executing, topics, data)` + topic left-pad | ✓ `addr.Bytes32()` | ✓ `ImmutableList` builder | ✓ | ✓ `LogData::new` | ✓ `Log { address, topics, data }` | ✓ `new LogEntry` |
| H4 7702/DELEGATECALL → executing-account address | ✓ `scope.Contract.Address()` | ✓ `frame.getRecipientAddress()` | ✓ `scope.Contract.Address().Value()` | ✓ `interpreter.input.target_address()` | ✓ `vm.current_call_frame.to` | ✓ `vmState.Env.ExecutingAccount` |
| H5 journal rollback on OOG/REVERT | ✓ `addLogChange` | ✓ `MessageFrame.rollback()` | ✓ same as geth | ✓ `checkpoint_revert` truncate | ✓ `Substate::rollback` | ✓ `JournalSet.Restore` |
| H6 bloom from `(address, topics)` only | ✓ `bloom9.go:104–165` | ✓ `LogsBloomFilter` | ✓ same as geth | n/a (bloom in alloy/reth) | ✓ `crates/common/types/receipt.rs` | ✓ `Nethermind.Core/Bloom.cs` |
| H7 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

19 fuzzing vectors (F1–F19) catalogued in the original audit remain
in the differential seed set:

  * **F1 / F2** — LOG0 with empty / 32-byte data. Verifies base +
    data + memory expansion arithmetic.
  * **F3** — LOG4 at gas boundary (`gas_remaining = formula − 1`).
    Verifies frame OOGs, log NOT emitted, parent log list unchanged.
  * **F4** — LOG inside STATICCALL → write-protection halt; outer
    call sees `0` return and no log.
  * **F5 / F6** — log inside sub-frame, parent / sub REVERTs.
    Verifies journal truncation depth.
  * **F8** — LOG inside DELEGATECALL: address = caller's outer
    contract.
  * **F9** — LOG inside 7702-delegated frame: address = designator
    account (NOT delegate). Item #63 cross-check.
  * **F10** — topic left-pad: `PUSH1 0xff; LOG1` should produce
    topic `0x00…00ff` (left-padded), not `0xff00…00`.
  * **F11** — stack underflow on topics (LOG3 with only 4 items):
    halts with `StackUnderflow` (ethrex) or `OutOfGas` (other
    clients) — observably equivalent.
  * **F13** — max topics + max data (LOG4 with 32 KB): verifies
    overflow-free arithmetic up to that scale.
  * **F15 / F16** — log inside CREATE / CREATE2 frame: address =
    new contract address (not deployer).
  * **F17** — log from a Prague system-call frame (none of the four
    canonical ones currently emit logs, so this is a future-fork
    sanity check).
  * **F18** — bloom inclusion: each `(address, topic)` flips 3 bits;
    verify all six produce the same bloom bytes.

EELS state-test fixtures cover the canonical paths (`LOG0` through
`LOG4` parameterized by `n` topics, `len` data); all six clients pass
on every CI run (item #25).

## Conclusion

No consensus divergence on LOG0–LOG4 at Prague/Osaka. All six clients
agree on constants (`375 / 375 / 8`), gas formula, stack ordering,
static-context rejection, the `(address, topics, data)` record shape,
the journal-rollback discipline, and the bloom-filter derivation. The
log's `address` field is uniformly the executing-account address —
under DELEGATECALL this is the caller's outer contract; under EIP-7702
delegation this is the designator account (NOT the delegate),
matching the call-family semantics from item #63.

Two micro-ordering differences are noted (ethrex pops topics before
charging gas at `logging.rs:28, :38`; besu pops `offset, len` before
checking `frame.isStatic()` at `LogOperation.java:49–52`), both
observably equivalent because the halting frame discards stack and
memory state in either case. Osaka inherits the Prague LOG family
unchanged.

### Empirical anchor (2026-05-08)

`probe/check_log_family.go` validates H1 (3 constants), H2 (gas
formula across 10 (n_topics, data_len) tuples), H3 (log record shape
with topic left-pad), H5 (journal rollback on REVERT), and H6 (bloom
derivation):

```
$ cd vendor/go-ethereum && go run ../../items/067/probe/check_log_family.go

[H1] LOG family gas constants
  PASS  LogGas = 375
  PASS  LogTopicGas = 375
  PASS  LogDataGas = 8

[H2] gas formula = LogGas + n × LogTopicGas + len × LogDataGas
  PASS  LOG0 len=0 → 375        LOG0 len=32 → 631
  PASS  LOG1 len=0 → 750        LOG1 len=32 → 1006
  PASS  LOG2 len=64 → 1637      LOG3 len=128 → 2524
  PASS  LOG4 len=0 → 1875       LOG4 len=32 → 2131
  PASS  LOG4 len=1024 → 10067   LOG4 len=32768 → 264019

[H3] log record shape: address + topics (left-padded) + data
  PASS  topic 0xff left-padded: byte[31]=0xff, byte[0]=0x00
  PASS  after AddLog: Logs() length = 1
  PASS  log address = executing-account address
  PASS  log has 2 topics
  PASS  log topic[0] = left-padded 0xff
  PASS  log data preserved

[H5] journal rollback: log emitted inside reverted frame discarded
  PASS  after outer log: Logs() length = 1
  PASS  inside inner frame: Logs() length = 2
  PASS  after inner revert: Logs() length = 1 (inner discarded)
  PASS  after inner revert: surviving log is the OUTER

[H6] bloom filter from (address, topics)
  PASS  CreateBloom == AddWithBuffer(addr) | AddWithBuffer(topic)
  PASS  bloom is independent of log data
  PASS  different topic → different bloom (almost surely)
  PASS  empty logs → zero bloom

[H2 oversize] LOG4 with 32 KiB data — gas = 264019, no overflow

Done. Checks: 28  Failures: 0
```

H1 pins the three gas constants. H2 cross-checks the formula
`375 + n×375 + len×8` across 10 tuples spanning empty LOG0, all four
topic counts (0/1/2/3/4), data sizes from 0 to 32 KiB (which fits in
u64 without overflow at 264 019). H3 validates the topic left-padding
(bytes32 of `0xff` is `0x00…00ff`, not `0xff00…00`) and confirms
`StateDB.AddLog` preserves the (address, topics, data) tuple. H5
exercises journal rollback: outer-frame log persists; inner-frame log
emitted inside snapshot is correctly discarded on `RevertToSnapshot`,
with the outer log surviving. H6 cross-checks `CreateBloom` against
the manual `AddWithBuffer` reference, confirms bloom is independent
of log data, distinct topics produce distinct blooms, and empty
receipts produce the zero bloom.

The other five clients converge via their structural counterparts
(besu `FrontierGasCalculator` constants + `LogOperation.java`, erigon
mirror of geth, revm `gas::LOG/LOGTOPIC/LOGDATA` + `host.rs:316-347`,
ethrex `gas_cost.rs:85-87` + `logging.rs`, nethermind `GasCostOf.cs`
+ `EvmInstructions.Stack.cs`). EELS state-test fixtures cover the
canonical paths under `LOG0` through `LOG4` parameterized by `n` and
`len`; all six clients pass on every CI run (item #25).

Status promoted to `final`.
