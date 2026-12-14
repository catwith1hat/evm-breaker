---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [23, 81, 117, 174, 183]
eips: [EIP-150, EIP-160, EIP-161, EIP-211, EIP-2929, EIP-3855, EIP-5656, EIP-6780, EIP-7002, EIP-7251, EIP-7702, EIP-7928, EIP-7939, EIP-8037, EIP-8038, EIP-8246]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 199: Erigon noMaterialize/calleeMemo/output-buffer/MULMOD/DeriveListRoot optimizations and Geth PGO-inlined interpreter

## Summary

We audited five H2-2026 execution-engine optimizations across `vendor/erigon` and `vendor/go-ethereum` and cross-checked every surface against all six Ethereum execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`, `ethrex`, `nethermind`) across Prague, Osaka, and Amsterdam:

1. **Erigon `calleeMemo`** (`execution/vm/interpreter.go:118-133`, `operations_acl.go:377-473`, `evm.go:326-348`, `execution/state/read_paths.go:247-265`): per-frame repeat-`CALL` target caching is guarded by `ReusesCallee(addr)` (which rejects any address with `Code`, `CreateContract`, `SelfDestruct`, or `Address` writes in `ts.writes`), `AddressInAccessList(addr)`, `!ok` (never caches EIP-7702 delegated targets), and unconditional `MarkAddressAccess` for EIP-7928 BAL. No stale-cache divergence occurs across same-tx `SELFDESTRUCT`, nested `CREATE2`, reverted warming, precompiles, or EIP-7702/BAL.
2. **Erigon per-depth output buffer reuse** (`execution/vm/evm.go:47-69,868`, `instructions.go:1428-1465`, `execution/state/transaction_state.go:539-551`): `outputs *[16][]byte` (`<= 256 KiB`) is depth-indexed so nested frames write disjoint slots, `slices.Clip` prevents caller `append` aliasing, `IDENTITY` (`0x04`) checks gas before mutating `*buf`, `CREATE` clones initcode output before `SetCode`, `TxOutputBuffer()` is one-shot per `ts.Prepare`, and EIP-7002/7251/8282 post-block syscalls explicitly `slices.Clone(res)`.
3. **Erigon parked-frame `CallContext` recycling × `MULMOD` reciprocal cache** (`execution/vm/interpreter.go:105-108,233-293`, `instructions.go:396-411`): `mulmodModulus`/`mulmodReciprocal` intentionally persist across `spareFrame`/`contextPool` reuse because the invariant `mulmodModulus[3] == 0 || mulmodReciprocal == uint256.Reciprocal(&mulmodModulus)` holds across all frames and forks (`z[3] == 0` exits before cache comparison; both fields update together).
4. **Erigon `VersionMap`/`noMaterialize` & `DeriveListRoot`** (`execution/state/transaction_state.go`, `journal.go`, `versionmap.go`, `execution/commitment/trie/list_root.go`): journal reversal, EIP-6780 vs EIP-8246 destruct/recreate semantics, and `VersionMap` read-set validation are consensus-sound on EVM paths (one internal non-EVM API quirk in `readStateForSet` is unreachable under `hasCreateCollision`). `DeriveListRoot` implements exact RLP integer order `1..min(size-1, 127), 0, 128..size-1` and handles embedded `<32`-byte trie nodes and `4 MiB` chunk boundaries cleanly.
5. **Geth PGO-inlined switch interpreter** (`core/vm/interpreter_gen.go`, `gen/opspec.go`, `genspec.go`, `interpreter.go`): codegen (`tierFor`) verifies invariance across every fork from Frontier through Bogota; all 5 fork-introduced `hotOps` carry explicit `rules.<Fork>` guards; zero fork-varying opcodes (`EXP`, `MCOPY`, `CLZ`, `SLOAD`, `SSTORE`, `BALANCE`, EIP-8037/8038 repriced ops) are hardcoded; `DUP1..16`/`SWAP1..16` bounds and EOF virtual `STOP` match the canonical table loop bit-for-bit, corroborated by our Go differential probe (`items/199/probe/check_erigon_geth_exec_opts.go`).

Verdict: **`impact: none`** — no consensus divergence found across the six clients.

## Question

Do any of Erigon's H2-2026 fast-path optimizations (`calleeMemo`, depth-indexed output buffer reuse, parked-frame `CallContext` recycling with `MULMOD` reciprocal caching, unified `noMaterialize`/`VersionMap`, or `DeriveListRoot`) or Geth's PGO-inlined switch interpreter (`interpreter_gen.go`) break cross-client consensus equivalence under Prague, Osaka, or Amsterdam — specifically across same-tx `SELFDESTRUCT`/`CREATE2`/revert invalidation windows, return-data aliasing, stack-limit boundaries, EOF virtual `STOP`, embedded `<32`-byte trie nodes, `>128`-item RLP index ordering, or fork-varying opcode gas schedules?

## Hypotheses

- **H1 (`calleeMemo` stale state/access)**: A repeated `CALL` to address `X` in the same frame might reuse a stale `calleeMemo` after (a) a nested same-tx `SELFDESTRUCT(X)`, (b) a nested `CREATE2` deploying code at previously codeless `X`, (c) a reverted nested call that warmed `X`, or (d) skip EIP-7928 BAL `MarkAddressAccess` / EIP-7702 delegation resolution.
- **H2 (Per-depth output buffer aliasing)**: Reusing `evm.outputs[depth]` (`<= 256 KiB`) or `txOutput` across `RETURN`, `REVERT`, `IDENTITY` (`0x04`), nested `STATICCALL -> RETURN`, `CREATE`, or post-block request syscalls could overwrite a caller's live `evm.returnData` slice before `RETURNDATACOPY` or corrupt system-call dequeues.
- **H3 (`CallContext` recycling × `MULMOD` cache)**: Parking a `CallContext` in `evm.spareFrame` or `contextPool` without zeroing `mulmodModulus`/`mulmodReciprocal` (or other frame fields) could cause a wrong 256-bit `MULMOD` result or cross-frame contamination.
- **H4 (`VersionMap`/`noMaterialize` & `DeriveListRoot`)**: Eliminating `stateObject` materialization could expose stale reads across destruct/recreate/revert boundaries, or `DeriveListRoot` could misorder RLP keys for `>128` items or misencode `<32`-byte embedded trie nodes / chunk boundaries.
- **H5 (Geth `interpreter_gen.go` fast switch)**: Folded `DUP1..16`/`SWAP1..16` cases, out-of-bounds `pc` virtual `STOP`, stale `res` on halts, or a fork-varying opcode (`EXP`, `PUSH0`, `MCOPY`, `CLZ`, EIP-8037/8038 repriced opcodes) could diverge from Geth's canonical jump-table loop (`execTraced`) or the other five clients.

## Findings

### geth

- **Dispatch gating (`vendor/go-ethereum/core/vm/interpreter.go:147-155`)**: `EVMInterpreter.Run` enters `evm.execUntraced(scope)` (`interpreter_gen.go:18`) only when `Config.Tracer == nil && len(Config.ExtraEips) == 0 && !evm.forceTableLoop`; any tracer or `ExtraEips` override routes to `execTraced` (the canonical jump-table loop).
- **Codegen fork-invariance enforcement (`core/vm/gen/opspec.go:55-78,170-196`, `core/vm/genspec.go:87-113`)**: `hotOps` contains 73 opcodes: 36 arithmetic/stack/memory/env/push ops, folded `DUP1..DUP16`, and folded `SWAP1..SWAP16`. `tierFor` inspects every fork returned by `vm.GenForks()` (`Frontier` through `Bogota`) and aborts codegen if any fork mutates `ConstantGas`, `MinStack`, `MaxStack`, `ExecuteFn`, `DynamicGasFn`, or `MemorySizeFn`, or removes an opcode. Only 5 fork-introduced ops are in `hotOps` — `RETURNDATASIZE` (`rules.IsByzantium`), `SHL`/`SHR`/`SAR` (`rules.IsConstantinople`), and `PUSH0` (`rules.IsShanghai`) — each guarded in `interpreter_gen.go` with an `if rules.<Fork>` check falling back to `opUndefined`. Non-monotonic fork configs are rejected up front by `ChainConfig.CheckConfigForkOrder` (`params/config.go:808`).
- **Fork-varying ops excluded from `hotOps`**: `EXP`, `MCOPY`, `CLZ` (EIP-7939, `eips.go:312`, `GasFastStep = 5`), `SLOAD`, `SSTORE`, `BALANCE`, `EXTCODE*`, `CALL*`, `CREATE*`, `SELFDESTRUCT`, `SLOTNUM`, and all EIP-8037/8038 repriced opcodes (`eips.go:387-410`; note EIP-7904 is not implemented at this pin) are absent from `hotOps` and dispatch via `default:` through the active fork's `table[op]` (`interpreter_gen.go:818-846`). `case RETURN:` (`interpreter_gen.go:797-817`) still meters dynamic memory expansion through `table[op]`.
- **Folded `DUP`/`SWAP` and EOF virtual `STOP`** (`core/vm/interpreter_gen.go:765-796,848-851`):
  ```go
  case DUP1, ..., DUP16:
      n := int(op-DUP1) + 1
      if sp < n {
          res, err = nil, &ErrStackUnderflow{stackLen: sp, required: n}
          break mainLoop
      } else if sp > 1023 {
          res, err = nil, &ErrStackOverflow{stackLen: sp, limit: 1023}
          break mainLoop
      }
      if !contract.Gas.ChargeExecutionOnly(3) { res, err = nil, ErrOutOfGas; break mainLoop }
      stack.dup(n); sp += 1
  case SWAP1, ..., SWAP16:
      n := int(op-SWAP1) + 1
      if sp < n+1 { res, err = nil, &ErrStackUnderflow{stackLen: sp, required: n + 1}; break mainLoop }
      if !contract.Gas.ChargeExecutionOnly(3) { res, err = nil, ErrOutOfGas; break mainLoop }
      stack.swap(n)
  ```
  `DUPn` enforces `sp >= n` and `sp <= 1023` (`maxDupStack(n) == 1023`), while `SWAPn` enforces `sp >= n+1` with no overflow check (net stack delta is 0). For out-of-bounds `pc >= uint64(len(c.Code))`, `contract.GetOp(pc)` (`core/vm/contract.go:114-119`) returns virtual `STOP` (`0x00`), which enters `default:`, invokes `opStop` returning `(nil, errStopToken)`, and `interpreter_gen.go:848-851` clears `err = nil` and returns `res` (`nil`). Every halting error branch explicitly sets `res = nil`, preventing stale return-data leakage after a preceding `CALL`/`DELEGATECALL`.
- **Baseline for Erigon surfaces**: Geth resolves callee code/delegation directly from `StateDB` without a per-frame `calleeMemo`, executes `IDENTITY` with fresh allocation, computes `MULMOD` statelessly via `uint256.Int.MulMod`, and derives tx/receipt roots via `types.DeriveSha(..., trie.NewStackTrie(nil))`.

### besu

- **Interpreter (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/EVM.java:315,556-850`)**: Besu's v2 interpreter splits `runToHaltV2Untraced` (inlining hot stack/ALU/push ops with locals `pc`/`gas`/`stackTop`) and `runToHaltV2Traced`, falling back to `executeOperationV2` for complex/fork-varying opcodes. Fork gates (`enableConstantinople`, `enableShanghai`, `enableOsaka`, `enableAmsterdam`) are checked explicitly, and `EXP` / `BALANCE` / `SLOAD` / `SSTORE` delegate to the fork's `GasCalculator`.
- **Callee lookup, output buffers, `MULMOD`, list roots**: `AbstractCallOperationV2.execute` (`evm/v2/operation/AbstractCallOperationV2.java:185`) queries world-state account/code and EIP-7702 delegation fresh on every call with no per-frame `calleeMemo`. `IDPrecompiledContract.computePrecompile` (`evm/precompile/IDPrecompiledContract.java:42-45`) returns `input.copy()` (immutable freshly copied `Bytes`). `MulModOperationV2.staticOperation` (`evm/v2/operation/MulModOperationV2.java:49-65`) is stateless. Block list roots (`ethereum/core/.../mainnet/BodyValidation.java:54-113`) build full Merkle-Patricia tries via `Util.getRootFromListOfBytes`.

### erigon

- **Surface 1 — `calleeMemo` (`vendor/erigon/execution/vm/interpreter.go:118-133,269,620`, `operations_acl.go:377-473`, `evm.go:297-348`, `execution/state/read_paths.go:247-265`)**:
  - Each `CallContext` holds a `callee calleeMemo` (`addr accounts.Address`, `code accounts.Code`, `off bool`), zeroed on frame release in `putCallContext` (`interpreter.go:269`) and disabled (`off = true`) whenever opcode/gas tracer hooks are active (`interpreter.go:620`, `vm_run_hooked_gen.go:39`). `accounts.Address{}` is `NilAddress` (`p == nil`), strictly distinct from `ZeroAddress` (`execution/types/accounts/key_types.go:29-34`), so `0x00..00` never falsely hits an uninitialized memo.
  - `makeCallVariantGasCallEIP7702` (`operations_acl.go:385-388`) and `TransactionState.ReusesCallee` (`execution/state/read_paths.go:247-265`) gate every cache hit:
    ```go
    // execution/vm/operations_acl.go:385-388
    repeat := callContext.callee.addr == addr && evm.intraBlockState.ReusesCallee(addr) && evm.intraBlockState.AddressInAccessList(addr)
    if !repeat {
        callContext.callee.addr, callContext.callee.code = accounts.Address{}, accounts.Code{}
    }
    // execution/state/read_paths.go:247-265
    func (ts *TransactionState) ReusesCallee(addr accounts.Address) bool {
        if ts.codeAccess != nil || dbg.TraceTransactionIO { return false }
        _, codeWritten := ts.writes.GetCode(addr)
        return !codeWritten && !ts.wroteAccountLifecycle(addr) // CreateContract || SelfDestruct || Address
    }
    ```
    When `callContext.callee.off` is `true` (active opcode/gas tracer), `operations_acl.go:470` skips populating `callee`, leaving `callee.addr` as `NilAddress` so `repeat` stays `false`.
  - **(a) Same-tx `SELFDESTRUCT`**: Under Prague+ (EIP-6780, where `gasCallEIP7702` runs), only contracts created in the same transaction can be destroyed (`opSelfdestruct6780`), which already logged `CreateContract`/`Address` (and `Selfdestruct` logs `SelfDestruct`), forcing `ReusesCallee(addr) == false`.
  - **(b) Nested `CREATE2` at codeless callee `X`**: `CREATE2` records `CreateContract`, `Address`, and `Code` writes for `X` (`ReusesCallee(X) == false`, clearing `callee.addr`/`callee.code`), and any intervening `CALL(Factory)` also replaces `callee.addr`. Precompile targets never populate `memo.code` (`memo.code.Hash.IsNil()` remains `true`), so `evm.go:326` still routes through `evm.precompile(addr)`.
  - **(c) Reverted nested warming**: Child frames use distinct `CallContext` instances, and `operations_acl.go:385` explicitly checks `AddressInAccessList(addr)`, which reflects journal rollback of reverted sub-calls.
  - **(d) BAL & EIP-7702**: `MarkAddressAccess(addr, false)` runs unconditionally in `statefulGasCall` (`gas_table.go:601,623`) and `evm.{call,CallCode,DelegateCall,StaticCall}` (`evm.go:347,459,525,581`). Delegated targets (`ok == true` from `GetDelegatedDesignation`) are never written into `calleeMemo` (`if !ok && !callContext.callee.off`, `operations_acl.go:470`), so EIP-7702 target warming and `ResolveCode` are never bypassed.
- **Surface 2 — Per-depth output buffer reuse (`execution/vm/evm.go:47-69,93-97,303-305,724-726,868`, `instructions.go:1428-1465`, `execution/state/transaction_state.go:539-551`, `execution/protocol/misc/eip{7002,7251,8282}.go`)**:
  - `evm.outputBuffer(depth, size)` (`instructions.go:1441-1453`) serves `evm.outputs[depth]` for `2 <= depth < 16` and `size <= 256 KiB` (`maxKeptCallOutput`), disabled when `Tracer.HasExitHook() || Tracer.HasOpcodeHook()`:
    ```go
    func (evm *EVM) outputBuffer(depth int, size uint64) *[]byte {
        if depth == 1 { return evm.txOutput }
        t := evm.config.Tracer
        if depth >= len(evm.outputs) || size > maxKeptCallOutput || t.HasExitHook() || t.HasOpcodeHook() {
            return nil
        }
        if evm.outputs == nil { evm.outputs = new([16][]byte) }
        return &evm.outputs[depth]
    }
    ```
    Every `RETURN`/`REVERT` returns `slices.Clip(*buf)` (`cap == len`), preventing a caller `append` from clobbering buffer capacity.
  - `evm.runPrecompile` (`evm.go:47-69`) uses `outputBuffer(evm.depth+1, len(input))` only for `*dataCopy` (`IDENTITY`, `0x04`) when `len(input) > 0`, and checks `gas.Execution < gasCost` *before* touching `*buf`.
  - In `CALL -> IDENTITY -> RETURNDATACOPY`: `IDENTITY` runs from caller depth `d` into `outputs[d+1]`, and `opCall` immediately updates `evm.returnData = ret` (or `nil` on precompile OOG without modifying `*buf`), matching EIP-211. In nested `STATICCALL -> RETURN`, depth `d+2` writes `outputs[d+2]` and depth `d+1` writes `outputs[d+1]` (disjoint slots). `evm.create` (`evm.go:868`) executes `slices.Clone(ret)` before `SetCode`.
  - Top-level `depth == 1` uses `ts.TxOutputBuffer()` (`transaction_state.go:539-551`), which is one-shot per `ts.Prepare()` (`txOutputFree` flips to `false` on first claim, preventing reuse across EIP-8141 multi-frame transactions). Post-block request syscalls (`eip7002.go:45`, `eip7251.go:45`, `eip8282.go:61,82`) run outside `Prepare` and explicitly `slices.Clone(res)`. (Non-consensus tracing caveat: `outputBuffer` returns `evm.txOutput` at `depth == 1` before checking tracer hooks, but consensus never retains prior tx return slices.)
- **Surface 3 — Parked-frame `CallContext` recycling × `MULMOD` cache (`execution/vm/interpreter.go:105-108,233-293`, `instructions.go:396-411`)**:
  - `putCallContext` parks one nested frame in `evm.spareFrame` (`depth > 1`) and returns others to `contextPool`; it clears `callee`, `Contract`, `Memory`, `Stack` metadata, and leaves `mulmodModulus`/`mulmodReciprocal` intact.
  - Soundness invariant (`instructions.go:396-411`): `mulmodModulus[3] == 0 || mulmodReciprocal == uint256.Reciprocal(&mulmodModulus)`:
    ```go
    if z[3] == 0 {
        z.MulMod(x, y, z)
        return pc, nil, nil
    }
    if *z != scope.mulmodModulus {
        if x.IsZero() || y.IsZero() { z.Clear(); return pc, nil, nil }
        scope.mulmodModulus, scope.mulmodReciprocal = *z, uint256.Reciprocal(z)
    }
    z.MulModWithReciprocal(x, y, z, &scope.mulmodReciprocal)
    ```
    Any `z[3] == 0` exits before inspecting `mulmodModulus`, so zero-initialized `mulmodModulus` can never match a live `z` reaching line 402. Both fields update atomically on miss; `uint256.Reciprocal` is pure and fork-independent, and each `CallContext` is owned by a single goroutine. `Contract.analysis` reuse is separately guarded by `!CodeHash.IsZero() && prevHash == CodeHash` (`interpreter.go:244`).
- **Surface 4 — `VersionMap`/`noMaterialize` & `DeriveListRoot`**:
  - `state.New` (`transaction_state.go:233-236`) unconditionally executes the versioned `noMaterialize` path. Journal undo (`execution/state/journal.go:312-422`) faithfully reverses `kindCreateObject`, `kindResetObject`, `kindSelfdestruct` (preserving `prevBalanceDeleted`/`prevIncarnation`), `kindCode` (even after net-zero elision), and `kindTouch` (preserving the RIPEMD-160 exception). `recordWriteBalance` (`transaction_state.go:2599-2606`) keeps `ValueDeleted` on post-`SELFDESTRUCT` same-tx credits so Prague/Osaka burns residual balance at `VersionMapView.GetAccount`, while Amsterdam uses `publishCreateDestructAsBalances` (`transaction_state.go:2178-2213`) for EIP-8246. `AccountLifecycleAt` (`versionmap.go:1310-1514`) runs under a single `e.mu.RLock`, and `ValidateReadSet` (`versionmap.go:2500-2600`) validates cross-tx wipes/revivals.
  - *Unreachable internal API quirk*: `readStateForSet` (`read_paths.go:1439-1445`) does not check `!s.wroteAccountLifecycle(addr)` before returning a cached `s.reads.GetStorage` hit (unlike `readCommittedState:1480-1484`), as documented in `create_over_storage_test.go:138-152`. This is unreachable via EVM execution because `SLOAD` requires executing inside `addr`'s code, which ensures `hasCreateCollision` (`evm.go:687-701`) aborts `CREATE`/`CREATE2` before `CreateAccount(addr, true)` runs.
  - `DeriveListRoot` (`execution/commitment/trie/list_root.go:64-188`, `hashbuilder.go:31-125`):
    ```go
    func listIndex(pos, size int) int {
        zeroPos := min(size-1, 127)
        switch {
        case pos < zeroPos:  return pos + 1
        case pos == zeroPos: return 0
        }
        return pos
    }
    ```
    This yields `1..zeroPos`, `0`, `zeroPos+1..size-1` — exact lexicographic RLP integer order for all `size >= 0`. Embedded `<32`-byte trie nodes (`list_root.go:137-154`, `hashbuilder.go:34-46,58-74,102-125`) distinguish `0xa0` (32-byte hash) from short RLP lists `0xc0..0xde`, `h.stack[0].hash()` hashes a `<32`-byte root, and chunk-boundary carry `keys[0], depths[0] = keys[n], depths[n]` (`list_root.go:159`) preserves branch depth across `4 MiB` chunks. (Erigon's generated `vm_run_gen.go` also uses `GasFastStep = 5` for `CLZ` at line 832, matching Geth and EIP-7939.)

### evm2

- **Interpreter (`vendor/evm2/crates/evm2/src/interpreter/dispatch/mod.rs:52-61,101-128`, `dispatch/tco.rs:43-131`)**: `evm2` monomorphizes a 256-entry dispatch table per `SpecId` at compile time, avoiding runtime fork-gate omissions across `EXP`, `PUSH0`, `MCOPY`, `CLZ`, and EIP-8037/8038 repricings.
- **Callee lookup, output buffers, `MULMOD`, list roots**: `execute_call` (`interpreter/instructions/system.rs:342-382`) resolves target account, code, and EIP-7702 delegation fresh on each call without a per-frame `calleeMemo`. `precompiles/identity.rs:20-24` returns a fresh `Bytes::copy_from_slice(input)` allocation. `instructions/arithmetic.rs:46-48` computes `mulmod` statelessly via `ruint::Uint::mul_mod`. Reth builds block roots (`vendor/reth/crates/ethereum/evm/src/build.rs:68,77`) via `alloy_consensus::proofs::calculate_{transaction,receipt}_root`.

### ethrex

- **Interpreter (`vendor/ethrex/crates/vm/levm/src/vm.rs:4291-4308`, `tco_dispatch.rs:78-80,3546-3920,4784-4970`)**: Nightly builds (`--features nightly-tco`) run `run_dispatch_tco` on Shanghai+ untraced non-validating execution with 256-entry fork-specialized tables (`TCO_TABLE_{SHANGHAI,CANCUN,OSAKA}`). `op_dup`/`op_swap` explicitly check stack depth (`sp_in_range(sp_bytes, DEPTH + 1, 1)` / `sp_bytes < -depth_bytes`), bytecode is padded with `BYTECODE_PADDING` (33 zero bytes = virtual `STOP`), `op_warm_account_query` (`tco_dispatch.rs:1869-1915`) and `op_sload` (`4107-4148`) handle only already-warm queries (bailing to canonical on cold accesses or observers), and `op_sstore` (`4397-4428`) checks `fork < Fork::Amsterdam` before taking the pre-Amsterdam warm path.
- **Callee lookup, output buffers, `MULMOD`, list roots**: `OpCallHandler` / `generic_call_inner` (`opcode_handlers/system.rs:276-440,1562-1615`) resolves EIP-7702 delegation and records BAL touches fresh on every call and clears `sub_return_data` before child execution. `precompiles.rs:963-995` (`identity`/`identity_with_output`) returns owned `Bytes` without cross-frame mutable buffer aliasing. `op_mulmod` (`tco_dispatch.rs:1245-1291`) is stateless. Block roots (`crates/common/types/block.rs:376-410`) use `Trie::compute_hash_from_unsorted_iter`.

### nethermind

- **Interpreter (`vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.Dispatch.std.cs:121-180`, `VirtualMachine.OpcodeHandlers.cs:100-330`)**: Uses function-pointer TCO dispatch over `STOP`-padded `CodeInfo.ExecutionCodeSpan`, building per-`IReleaseSpec` 256-entry handler tables with explicit spec flags (`SpecFlags.Eip160`, `SpecFlags.Eip2929`, `ShiftOpcodesEnabled`, `CLZEnabled`, `ReturnDataOpcodesEnabled`, `MCopyIncluded`, `IncludePush0Instruction`, `IsEip7843Enabled`).
- **Callee lookup, output buffers, `MULMOD`, list roots**: `CodeInfoRepository.GetCachedCodeInfo` (`Nethermind.Evm/CodeInfoRepository.cs:74-96,123-132`) always re-reads `_worldState.GetCodeHash(codeSource)` fresh; `CacheCodeInfoRepository._lastResolved` (`CacheCodeInfoRepository.cs:40-73`) is keyed strictly by that fresh `codeHash` (self-validating on any code change or revert, disabled under witness `NoopCodeCache`). `IdentityPrecompile.Run` (`Precompiles/IdentityPrecompile.cs:32`) returns a fresh `inputData.ToArray()`. `EvmInstructions.MulMod256` (`Instructions/EvmInstructions.Arith256.std.cs:18-19`) is stateless `UInt256.MultiplyMod`. `TxTrie`/`ReceiptTrie` (`Nethermind.State/Proofs/TxTrie.std.cs:39-42`, `ReceiptTrie.std.cs:45`, `IndexedTrieRoot.cs:16-18,71`) independently use the exact same `1..127, 0, 128..N` (`zeroPosition = Math.Min(_items.Length - 1, 127)`) prefix-free RLP key ordering as Erigon's `DeriveListRoot`.

## Cross-reference table

| Surface | geth | besu | erigon | evm2 / reth | ethrex | nethermind | Consensus match? |
|---|---|---|---|---|---|---|---|
| Callee lookup / memo | Fresh `StateDB` + 7702 resolve | Fresh world-state + 7702 resolve | Per-frame `calleeMemo` guarded by `ReusesCallee`, access-list, `!delegated`, unconditional BAL | Fresh host + 7702 resolve | Fresh DB + 7702 resolve + BAL recorder | Fresh `GetCodeHash`; `_lastResolved` keyed by `codeHash` | **Yes (6/6)** |
| Return / `IDENTITY` output buffer | Fresh slices | Immutable `Bytes.copy()` | Depth-indexed `outputs[2..15]` (`<=256 KiB`) + `slices.Clip` + `slices.Clone` on `CREATE`/syscalls + one-shot `txOutput` | Fresh `Bytes::copy_from_slice` | Owned `Bytes`, cleared `sub_return_data` | Fresh `inputData.ToArray()` | **Yes (6/6)** |
| `MULMOD` execution | Stateless `uint256.MulMod` | Stateless `MulModOperationV2` | Recycled `CallContext` caches `(mulmodModulus, mulmodReciprocal)` for `z[3]!=0` | Stateless `ruint::mul_mod` | Stateless `op_mulmod` | Stateless `UInt256.MultiplyMod` | **Yes (6/6)** |
| Intra-tx destruct / recreate / revert | Journaled `StateDB` | Stacked `WorldUpdater` | Unified `noMaterialize` + `journal` + `VersionMap` (`ValueDeleted` Prague/Osaka; EIP-8246 Amsterdam) | Journaled `EvmState` | `StateJournal` + `Substate` | `WorldState` snapshots | **Yes (6/6)** |
| Tx / receipt list trie root | `types.DeriveSha` + `StackTrie` | Full MPT (`BodyValidation`) | `DeriveListRoot` (`1..127, 0, 128..N`, embedded `<32B` `trieRef`, `4 MiB` chunks) | `alloy_consensus::proofs` | `Trie::compute_hash_from_unsorted_iter` | `IndexedTrieRoot` (`1..127, 0, 128..N`) | **Yes (6/6)** |
| Hot-loop interpreter dispatch | `interpreter_gen.go` (`hotOps` invariant across Frontier→Bogota; `ExtraEips`/tracer bypass) | `runToHaltV2Untraced` + `executeOperationV2` | `vm_run_gen.go` + `vm_run_hooked_gen.go` | Compile-time per-`SpecId` 256-entry TCO table | Per-fork 256-entry TCO table (`Shanghai`/`Cancun`/`Osaka`, warm-only state ops) | Per-`IReleaseSpec` 256-entry function-pointer table | **Yes (6/6)** |

## Empirical tests

### Candidate fuzzing vectors

- **F1 (`calleeMemo` invalidation across `CREATE2`, same-tx `SELFDESTRUCT`, reverted warm, and EIP-7702/BAL)**:
  - **Pre-state**: Prague & Amsterdam genesis with `Caller` (balance 10 ETH), `Driver` contract, `Factory` contract (deploys deterministic `CREATE2` target `X` returning `0x01`, or `SELFDESTRUCT`s `X`), and an EIP-7702 delegated EOA `D -> T`.
  - **Trigger**: Single tx calling `Driver` which executes: (1) `STATICCALL(X)` (empty `X`, primes `calleeMemo`), (2) `CALL(Factory)` deploying code at `X` via `CREATE2`, (3) `STATICCALL(X)` (must execute newly deployed code and return `0x01`), (4) `CALL(SubRevert)` that warms cold `Y` and reverts, followed by `STATICCALL(Y)` (must pay cold access cost), (5) `CALL(X)` triggering same-tx `SELFDESTRUCT` then `STATICCALL(X)`, (6) two consecutive `CALL(D)` calls (must resolve `T` and record BAL accesses for both `D` and `T` on Amsterdam).
  - **Per-client expected outcome**: All six clients return `0x01` in step 3, charge cold `2600` (Prague) / `3000` (Amsterdam) on `Y` in step 4, agree on `X`'s post-destruct execution/state in step 5, and emit identical BAL entries for `D` and `T` in step 6.
  - **Divergence claim**: None expected (`ReusesCallee`, `AddressInAccessList`, `!ok`, and `MarkAddressAccess` close all four paths in Erigon).

- **F2 (Per-depth output buffer aliasing on `CALL -> IDENTITY -> RETURNDATACOPY` and nested `STATICCALL -> RETURN`)**:
  - **Pre-state**: Prague genesis with `Caller`, `Outer`, `Inner` (returns 64 bytes `0xaa..aa`), and `CreateDriver` (returns 64-byte runtime bytecode `0xfe..fe` from `CREATE` initcode, then calls `IDENTITY` with 64 bytes `0xbb..bb`).
  - **Trigger**: (a) `Outer` executes `STATICCALL(Inner)` (depth `d+1` writes `0xaa..aa`), calls `STATICCALL(0x04, 0xbb..bb)` with insufficient gas (OOG — must clear `returnData` without corrupting buffer) and again with sufficient gas (must return `0xbb..bb` via `RETURNDATACOPY`); (b) `Outer` at depth `d` calls `Mid` (`d+1`) which calls `Inner` (`d+2` returning `0xaa..aa`), copies `RETURNDATACOPY` into memory, and returns `0xaa..aa || 0xcc..cc` to `Outer`; (c) `CreateDriver` deploys contract via `CREATE`, then immediately invokes `IDENTITY(0xbb..bb)` at the same child depth and checks `EXTCODECOPY` of the created contract.
  - **Per-client expected outcome**: All six clients yield identical `RETURNDATACOPY` bytes (`0xbb..bb`, `0xaa..aa || 0xcc..cc`), empty return data after OOG `IDENTITY`, and intact deployed code `0xfe..fe` (not overwritten with `0xbb..bb`).
  - **Divergence claim**: None expected (disjoint depth slots, pre-write OOG check, `slices.Clip`, and `slices.Clone` in `evm.create`).

- **F3 (Parked-frame `CallContext` recycling × `MULMOD` reciprocal cache)**:
  - **Pre-state**: Prague genesis with `Caller`, `A`, and `B` containing consecutive 256-bit `MULMOD` calls with distinct high-limb moduli (`m1 = 2^255 + 19`, `m2 = 2^255 + 21`, `a = b = 2^255 - 1`) and a zero-high-limb modulus (`m3 = 2^192 - 1`).
  - **Trigger**: `Caller` calls `A` (uses `m1`, exits and parks `CallContext` in Erigon's `evm.spareFrame`), then immediately calls `B` (pops parked `spareFrame`, executes `MULMOD(a, b, m2)` then `MULMOD(a, b, m3)` then `MULMOD(a, b, m1)`), returning all results.
  - **Per-client expected outcome**: All six clients return `(400, 484, ...)` with identical gas (`56` gas for the two-`MULMOD` probe sequence) and state root.
  - **Divergence claim**: None expected (invariant `mulmodModulus[3] == 0 || mulmodReciprocal == Reciprocal(mulmodModulus)` holds across recycled frames).

- **F4 (`VersionMap`/`noMaterialize` destruct/recreate/revert & EIP-6780 vs EIP-8246)**:
  - **Pre-state**: Prague (EIP-6780) and Amsterdam (EIP-8246) genesis with `Factory` (10 ETH) deploying `Target` via `CREATE2`.
  - **Trigger**: Single tx where `Factory`: (1) deploys `Target` with 1 ETH and sets slot 0 = `0x11`, (2) calls `Target` to `SELFDESTRUCT(Target)` (self-beneficiary) inside a subcall that *reverts* (slot 0 and 1 ETH must survive), (3) calls `Target` to `SELFDESTRUCT(Target)` without revert, then sends 1 wei to `Target` via `CALL` in the same tx.
  - **Per-client expected outcome**: On Prague, all six clients burn the self-destructed and post-destruct balance on `Target` (`balance == 0`, account deleted); on Amsterdam (EIP-8246), all six clients preserve the balance without burn.
  - **Divergence claim**: None expected (`journal.go` restores `prevBalanceDeleted`/`prevIncarnation` on revert; `recordWriteBalance` retains `ValueDeleted` on Prague/Osaka while `publishCreateDestructAsBalances` handles EIP-8246 on Amsterdam).

- **F5 (`DeriveListRoot` `>128`-item RLP index ordering & embedded `<32`-byte trie nodes)**:
  - **Pre-state**: Prague block containing `N ∈ {0, 1, 2, 16, 127, 128, 129, 255, 256, 300}` minimal transactions / receipts (including short receipts yielding `<32`-byte embedded RLP trie nodes and `>128` indices where `RLP(0) = 0x80` sorts between `RLP(127) = 0x7f` and `RLP(128) = 0x8180`).
  - **Trigger**: Compute `header.TxHash` and `header.ReceiptHash` across all six clients.
  - **Per-client expected outcome**: Identical `transactionsRoot` and `receiptsRoot` across all six clients for every `N`.
  - **Divergence claim**: None expected (`listIndex` ordering and `trieRef` `<32`-byte embedding match canonical MPT).

- **F6 (Geth `interpreter_gen.go` `DUP`/`SWAP` boundaries, EOF virtual `STOP`, and fork-varying opcodes)**:
  - **Pre-state**: Genesis across 10 forks (`Frontier`, `SpuriousDragon`, `Byzantium`, `Constantinople`, `Berlin`, `Shanghai`, `Cancun`, `Prague`, `Osaka`, `Amsterdam`) with target contracts covering `DUP1..16` (`sp ∈ {n-1, n, 1023, 1024}`), `SWAP1..16` (`sp ∈ {n, n+1, 1024}`), empty/fall-off/truncated-`PUSH` EOF bytecode, `CALL`-then-EOF, `DELEGATECALL`-then-invalid-`JUMPI`, and `EXP`/`RETURNDATASIZE`/`SHL`/`PUSH0`/`MCOPY`/`CLZ`/`BALANCE`/`SLOAD`/`SSTORE`.
  - **Trigger**: Execute each bytecode under both Geth `execUntraced` (`interpreter_gen.go`) and `execTraced` (canonical jump table), plus `Berlin + ExtraEips=[3855]`.
  - **Per-client expected outcome**: Zero divergence between Geth untraced/traced and all other five clients on return data, execution gas, EIP-8037 state gas, error/halt, and storage writes.
  - **Divergence claim**: None expected (all boundary checks and fork gates verified in code and probe).

### Verification probe output

Probe: `items/199/probe/check_erigon_geth_exec_opts.go`, executed via:
```bash
cd vendor/go-ethereum && go run ../../items/199/probe/check_erigon_geth_exec_opts.go
```

Exact output (exit code 0):
```text
=== 1. Geth interpreter_gen.go DUP1..DUP16 boundary stack checks (Prague, untraced vs traced) ===
PASS: all 64 DUP1..DUP16 boundary cases matched untraced==traced (underflow, min-valid, sp=1023->1024, sp=1024 overflow)
=== 2. Geth interpreter_gen.go SWAP1..SWAP16 boundary stack checks (Prague, untraced vs traced) ===
PASS: all 48 SWAP1..SWAP16 boundary cases matched untraced==traced (underflow, min-valid, full sp=1024)
=== 3. Geth EOF virtual STOP, truncated PUSH at EOF, and stale-res clearing ===
  empty-bytecode                     gasUsed=0      err=""                         retLen=0 slot0[31]=0x00 (untraced==traced)
  fall-off-end-sstore                gasUsed=22105  err=""                         retLen=0 slot0[31]=0x42 (untraced==traced)
  truncated-PUSH1-eof                gasUsed=3      err=""                         retLen=0 slot0[31]=0x00 (untraced==traced)
  truncated-PUSH32-eof               gasUsed=3      err=""                         retLen=0 slot0[31]=0x00 (untraced==traced)
  call-then-eof-virtual-stop         gasUsed=2638   err=""                         retLen=0 slot0[31]=0x00 (untraced==traced)
  delegatecall-then-invalid-jumpi    gasUsed=200000 err="invalid jump destination" retLen=0 slot0[31]=0x00 (untraced==traced)
=== 4. Fork-varying opcode gas & gating matrix (10 forks, untraced vs traced) ===
  Fork            | EXP     | RDSIZE    | SHL       | PUSH0     | MCOPY     | CLZ       | BALANCE  | SLOAD   
  ------------------------------------------------------------------------------------------------------
  Frontier        | 36g     | INVALID   | INVALID   | INVALID   | INVALID   | INVALID   | 23g      | 53g     
  SpuriousDragon  | 116g    | INVALID   | INVALID   | INVALID   | INVALID   | INVALID   | 403g     | 203g    
  Byzantium       | 116g    | 2g        | INVALID   | INVALID   | INVALID   | INVALID   | 403g     | 203g    
  Constantinople  | 116g    | 2g        | 9g        | INVALID   | INVALID   | INVALID   | 403g     | 203g    
  Berlin          | 116g    | 2g        | 9g        | INVALID   | INVALID   | INVALID   | 2603g    | 2103g   
  Shanghai        | 116g    | 2g        | 9g        | 2g        | INVALID   | INVALID   | 2603g    | 2103g   
  Cancun          | 116g    | 2g        | 9g        | 2g        | 18g       | INVALID   | 2603g    | 2103g   
  Prague          | 116g    | 2g        | 9g        | 2g        | 18g       | INVALID   | 2603g    | 2103g   
  Osaka           | 116g    | 2g        | 9g        | 2g        | 18g       | 23g       | 2603g    | 2103g   
  Amsterdam       | 116g    | 2g        | 9g        | 2g        | 18g       | 23g       | 3003g    | 2103g   
PASS: EIP-8038 repricing active on Amsterdam vs Prague (cold BALANCE 2603g->3003g, cold SLOAD 2103g->2103g) and untraced==traced across all 10 forks
PASS: SSTORE 0->1 untraced==traced (Prague exec=22106g state=0g; Amsterdam exec=110026g state=97920g)
PASS: Berlin + ExtraEips[3855] bypassed execUntraced and executed PUSH0 (gasUsed=2)
=== 5. High-limb 256-bit MULMOD reference vector (F3 sanity check) ===
PASS: MULMOD high-limb (z[3]!=0) returned (400, 484), gasUsed=56, hex=000000000000000000000000000000000000000000000000000000000000019000000000000000000000000000000000000000000000000000000000000001e4
=== 6. Erigon DeriveListRoot listIndex RLP-key order & embedded <32B nodes vs Geth StackTrie ===
PASS: Erigon listIndex order strictly lexicographic and root-identical to Geth types.DeriveSha for sizes {0,1,2,16,127,128,129,255,256,300}
ALL PROBE CHECKS PASSED
```

*(Note: running `go test` directly inside `vendor/erigon` was skipped in the offline sandbox because `vendor/erigon/go.mod` specifies `go 1.27.4` against local Go 1.26.10; all Erigon paths were audited directly from source and Erigon's `listIndex` / `<32`-byte node root derivation and `MULMOD` reference values were cross-checked in the probe above.)*

## Conclusion

All five H2-2026 execution-engine optimizations audited in `vendor/erigon` (`calleeMemo`, depth-indexed output buffer reuse, parked-frame `CallContext` recycling with `MULMOD` reciprocal caching, unified `noMaterialize`/`VersionMap`, and `DeriveListRoot`) and `vendor/go-ethereum` (`interpreter_gen.go` PGO-inlined switch) preserve strict consensus equivalence with `besu`, `evm2`/`reth`, `ethrex`, and `nethermind` across Prague, Osaka, and Amsterdam. Every subtle invalidation boundary (same-tx `SELFDESTRUCT`, nested `CREATE2`, reverted warming, EIP-7702/BAL tracking, precompile OOG, `CREATE` code cloning, post-block syscall cloning, `sp == 1023/1024`, EOF virtual `STOP`, and EIP-8037/8038 fork-varying gas) is guarded by explicit invariants. Status remains `source-code-reviewed` with `impact: none` pending full six-client differential execution of F1–F6.
