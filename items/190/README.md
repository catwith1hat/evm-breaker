---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-13
builds_on: [65, 133, 182, 184]
eips: [EIP-170, EIP-3860, EIP-8024, EIP-8037]
splits: [reth]
# main_md_summary: evm2-jit (v1.0.0, opt-in via reth --jit, default-off) has two consensus-soundness defects (GasTracker lacks #[repr(C)] despite offset-0 JIT loads; can_run_compiled omits EIP-8037 state_gas_spilled, overflowing the signed i64 gas counter into spurious OOG when remaining+spilled > i64::MAX on custom-chain gas limits/GasParams) plus compile-time DoS/crash surfaces (StackSection u16/i16 saturation panics in 10.67 KiB code, caught via catch_unwind in reth; LLVM MachineBlockPlacement 2 MiB worker stack overflow SIGSEGV/SIGABRT, isolated to helper by reth's Unix OutOfProcess mode unless EVM2_JIT_MODE=in-process; four uncapped quadratic analysis passes). The other 5 clients ship no EVM-to-native bytecode JIT.
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 190: evm2-jit soundness, EIP-8037 gas-spill overflow, and crash bugs in reth --jit

## Summary

`reth` ships `evm2-jit` (`v1.0.0`, an LLVM-backed EVM-to-native compiler) compiled into its default binary (`bin/reth/Cargo.toml:119`), gated behind the opt-in `--jit` CLI flag (`enabled: false` by default at `crates/node/core/src/args/jit.rs:13,80`, also runtime-toggleable via `reth_jit` RPC at `crates/rpc/rpc/src/reth.rs:246-264`). None of the other five clients (`geth`, `besu`, `erigon`, `ethrex`, `nethermind`) ship a per-contract EVM-to-native bytecode JIT.

Auditing six surfaces of `vendor/evm2/crates/jit/` and its `vendor/reth` integration yields **two consensus-soundness defects** and **three compile-time crash / DoS surfaces**, while confirming that arithmetic peepholes, constant folding, memory sections, `GAS` accounting, and EIP-8024 (`DUPN`/`SWAPN`/`EXCHANGE`) translation match the interpreter:

1. **EIP-8037 spilled state-gas signed `i64` overflow (`can_run_compiled`) + missing `#[repr(C)]` on `GasTracker`:** `can_run_compiled` (`jit/context/src/lib.rs:35-37`) checks only `interpreter.gas().remaining() <= i64::MAX as u64`, ignoring `state_gas_spilled` (even though `GasTracker::remaining_excluding_state_spill()` already exists at `evm2/src/interpreter/gas.rs:274-276`). When a frame enters compiled code with `remaining <= i64::MAX` and `remaining + state_gas_spilled > i64::MAX`, an EIP-8037 LIFO refill pushes `remaining >= 2^63` (negative as `i64`), causing JIT `icmp slt i64 %rem, 0` (`translate/mod.rs:1839`) to halt with spurious `OutOfGas` while the interpreter (`u64`) succeeds. Separately, `GasTracker` (`gas.rs:136`) lacks `#[repr(C)]` despite `Gas` (`gas.rs:532`) and `EvmContext` (`context/src/lib.rs:47`) relying on `remaining` being at offset 0 for direct JIT loads/stores (`translate/mod.rs:1547-1556`).
2. **`StackSection::inputs` (`u16`) & `max_growth` (`i16`) saturation panics (`evm2#1212`):** `sections.rs:205-206` truncates `i32` accumulators to `u16::MAX` (`65,535`) and `i16::MAX` (`32,767`). Both limits are directly reachable in valid bytecode (`10,923 × LOG4` = `10.67 KiB < 24 KiB` EIP-170; `21,846 × CALLDATACOPY` = `21.33 KiB`; `32,768 × PUSH0` = `32 KiB < 48 KiB` EIP-3860 initcode, admitted because `reth` overrides `DEFAULT_MAX_BYTECODE_LEN = 0` unlimited at `args/jit.rs:72`). This panics in `dead_store_elim.rs:62,76,289,309` (default) and `translate/mod.rs:604,1327-1337` (`no_dse`). `reth --jit` catches panics via `std::panic::catch_unwind` (`worker.rs:481`, `out_of_process.rs:732`) and falls back to the interpreter, whereas direct `EvmCompiler::jit` callers crash.
3. **LLVM `MachineBlockPlacement` 2 MiB worker stack-overflow abort (`evm2#1194` / TOB-4):** `llvm/cpp/lib.cpp:84` compiles with `CodeGenOptLevel::Less` (`-O1`) with no block-placement depth cap, and worker pools (`worker.rs:230`, `out_of_process.rs:709`) omit `.stack_size(...)` (leaving 2 MiB worker stacks). Crafted CFGs trigger uncatchable `SIGSEGV`/`SIGABRT`. `evm2-jit` defaults to `JitMode::InProcess` (`config.rs:195`, aborting the host process); `reth` overrides this to `JitMode::OutOfProcess` on Unix (`node.rs:523`), isolating crashes to the single shared helper process — except under `EVM2_JIT_MODE=in-process` or non-Unix (`node.rs:544-545`), and with `2×` transient retries (`backend.rs:902-911`) that abort all concurrent compilation jobs on each helper crash.
4. **Four uncapped quadratic analysis passes:** `mark_dead_code` (`bytecode/mod.rs:549`), `dedup_blocks` (`dedup.rs:54`), `MemorySectionAnalysis::compute_block_entry_states` (`memory_sections.rs:188`), and post-fixpoint `ConstSetInterner::join` snapshot recording (`block_analysis.rs:1890,223`, allocating ~128 MiB on a single jump at `budget.block_parts = 8,192`) run without iteration/memory budgets while `reth` inherits `jit_helper_memory_limit_bytes: 0` (`config.rs:395`, `node.rs:515`).

**Impact is `custom-chain`** (`splits: [reth]`): `--jit` is default-off in `reth`, canonical mainnet caps tx gas far below `i64::MAX` (EIP-7825 `2^24` / EIP-8037 `2^32 - 1`), and `reth --jit` on Unix isolates panics (`catch_unwind`) and LLVM signals (`OutOfProcess`). A state-root consensus split requires custom-chain gas limits (`> i64::MAX`) or custom `GasParams` (`CallStipend > TransferValueCost`) under `--jit` (or compiler layout randomization on `GasTracker`), and main-process aborts require opt-in `EVM2_JIT_MODE=in-process`, non-Unix `--jit`, or direct `evm2-jit` embedding.

## Question

Does `evm2-jit v1.0.0` (as integrated into `reth --jit`) harbor intra-client JIT-vs-interpreter consensus divergences or uncontained crash/DoS vectors across EIP-8037 gas accounting, stack/memory/dead-code analysis, LLVM codegen, and EIP-8024 opcodes, and how does this compilation surface compare to the other five Ethereum execution clients?

## Hypotheses

- **H1 (EIP-8037 gas-spill & `GasTracker` layout):** `can_run_compiled` fails to account for `state_gas_spilled` returning to `remaining` via EIP-8037 LIFO refills, overflowing the JIT's signed `i64` gas counter into spurious `OutOfGas`; additionally, `GasTracker` lacks `#[repr(C)]` despite offset-0 JIT pointer arithmetic.
- **H2 (`StackSection` `u16`/`i16` saturation panics, `evm2#1212`):** `StackSection::inputs` (`u16`) and `max_growth` (`i16`) saturate on valid EIP-170 / EIP-3860 bytecode, triggering compile-time panics in DSE and `VStack` translation; check whether `reth` catches panics on both sync and async paths.
- **H3 (LLVM `MachineBlockPlacement` stack overflow, `evm2#1194`):** Deep/diamond EVM CFGs overflow default 2 MiB worker stacks inside LLVM `-O1` codegen, aborting in-process compilers or crashing `reth --jit`'s shared out-of-process helper.
- **H4 (Quadratic JIT analysis passes):** Four analysis passes (`mark_dead_code`, `dedup_blocks`, `memory_sections`, and post-fixpoint jump-snapshot joining) exhibit uncapped `O(N²)` time/memory scaling.
- **H5 (JIT translation soundness):** Constant folding, pow2 `SDIV`/`SMOD`/`ADDMOD`/`MULMOD` peepholes, `MLOAD`/memory-section tracking across `MCOPY`/`CALLDATACOPY`/child `CALL`, `GAS` section owed-gas adjustment, and EIP-8024 (`DUPN`/`SWAPN`/`EXCHANGE`) decoding/JUMPDEST handling may diverge between JIT and interpreter.
- **H6 (Cross-client JIT surface):** Compare JIT/compilation exposure in `geth`, `besu`, `erigon`, `ethrex`, and `nethermind` against `reth --jit`.

## Findings

### geth

No EVM-to-native bytecode JIT. `geth` executes bytecode exclusively through an interpreter: a code-generated fast-path untraced switch loop `func (evm *EVM) execUntraced` (`vendor/go-ethereum/core/vm/interpreter_gen.go:18-100`, structured to aid Go PGO inlining) with fallback to the jump-table loop in `vendor/go-ethereum/core/vm/interpreter.go`. There is no per-contract CFG/DSE/LLVM compilation pipeline and no dual-engine consensus-split or compiler-crash surface (H1–H5 N/A; H6 ✓).

### besu

No EVM-to-native bytecode JIT. `besu` runs a pure Java bytecode interpreter in `vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/EVM.java:313-360` (`runToHalt`) and the V2 untraced fast loop `runToHaltV2Untraced` (`EVM.java:580-765`). `STACK_TOP_BIASES` (`EVM.java:157-184`) and local `sp`/`pc`/`gas` caching are tuned so HotSpot JVM's C2 JIT optimizes Besu's fixed Java dispatch method once — never per-contract EVM bytecode. EIP-8024 opcodes (`0xe6`–`0xe8`) dispatch directly to static interpreter handlers at `EVM.java:943-954`. No dual-engine or per-contract compiler DoS surface (H1–H5 N/A; H6 ✓).

### erigon

No EVM-to-native bytecode JIT. `erigon` executes EVM bytecode via a code-generated fast-path switch loop `func (evm *EVM) run` (`vendor/erigon/execution/vm/vm_run_gen.go:15-100`, using `mdgas.MdGas` for EIP-8037 multi-dimensional gas) and the jump-table interpreter in `vendor/erigon/execution/vm/interpreter.go`. No per-contract native compiler, no `StackSection` saturation, and no LLVM backend (H1–H5 N/A; H6 ✓).

### evm2

`vendor/evm2/crates/jit/` (`v1.0.0`, integrated into `vendor/reth`) is the sole per-contract EVM-to-native LLVM JIT across the six clients.

**1. H1 CONFIRMED — EIP-8037 spilled state-gas overflow + missing `#[repr(C)]` on `GasTracker`:**
- **Missing `#[repr(C)]`:** `EvmContext` (`vendor/evm2/crates/jit/context/src/lib.rs:47-53`) is `#[repr(C)]` with `pub gas: Gas` first, and `Gas` (`vendor/evm2/crates/evm2/src/interpreter/gas.rs:532-536`) is `#[repr(C)] // Puts tracker, and so .remaining, first.` wrapping `tracker: GasTracker`. However, `GasTracker` itself (`gas.rs:136-157`, six 8-byte fields: `remaining`, `gas_limit`, `reservoir`, `state_gas_spent`, `state_gas_spilled`, `refunded`) has **no `#[repr(C)]`** (uses default `#[repr(Rust)]`). Yet `gas_remaining_addr()` (`vendor/evm2/crates/jit/codegen/src/compiler/translate/mod.rs:1547-1556`) reads/writes `i64` directly at `mem::offset_of!(EvmContext<'_, '_, '_>, gas)` (offset 0) with no compile-time `offset_of!(GasTracker, remaining) == 0` guard. Under `-Z randomize-layout` or any rustc layout change, JIT code silently decrements the wrong field, causing instant intra-client divergence.
- **Spilled state-gas overflow:** `can_run_compiled` (`jit/context/src/lib.rs:35-37`) checks only:
  ```rust
  pub const fn can_run_compiled<T: EvmTypesHost>(interpreter: &Interpreter<'_, '_, T>) -> bool {
      interpreter.gas().remaining() <= i64::MAX as u64
  }
  ```
  It omits `state_gas_spilled`, even though `GasTracker::remaining_excluding_state_spill()` (`gas.rs:274-276`) computes `self.remaining.saturating_add(self.state_gas_spilled)`. Compiled code checks OOG via signed `IntCC::SignedLessThan` (`icmp slt i64 %rem, 0` at `translate/mod.rs:1839,1852`), whereas interpreter `GasTracker::spend` / `RemainingGas::spend` (`gas.rs:326,521`) uses unsigned `u64` (`remaining < cost`). Whenever a frame enters JIT with `remaining <= i64::MAX` and `remaining + state_gas_spilled > i64::MAX` (via direct `EvmCompilerFn::call_with_interpreter`, `Interpreter::set_gas`, or `__revmc_builtin_host_instruction` at `builtins/src/lib.rs:525` copying `ecx.gas = ecx.interpreter().gas()` without re-checking `can_run_compiled`), a subsequent EIP-8037 LIFO refill (`refill_reservoir` on 0→x→0 `SSTORE` at `builtins/src/lib.rs:477`, failed `CREATE` at `:749`, failed `CALL` new-account at `:861`, or `absorb_returned_reservoir` inside `merge_child_gas` at `:744,:859`) returns `min(amount, state_gas_spilled)` into `ecx.gas.remaining`, pushing `remaining >= 2^63` (negative as `i64`). The next compiled gas check halts with spurious `InstrStop::OutOfGas` while the interpreter succeeds. *Mainnet bound:* standard `Evm::run_interpreter` initializes each frame with `state_gas_spilled = 0` (`runtime.rs:140`), `TransferValueCost >= CallStipend` keeps `remaining + state_gas_spilled` monotonically non-increasing under standard `GasParams`, and mainnet caps tx gas at EIP-7825 `2^24` / EIP-8037 `TX_MAX_TOTAL_GAS_LIMIT = 2^32 - 1 << i64::MAX`. Thus the divergence is reachable only on custom-chain configs (`gas_limit > i64::MAX` or `CallStipend > TransferValueCost`) or direct `evm2-jit-context` embedders.

**2. H2 CONFIRMED — `StackSection` `u16`/`i16` saturation panics (`evm2#1212`), caught in `reth`:**
- `StackSectionAnalysis::section` (`vendor/evm2/crates/jit/codegen/src/bytecode/passes/sections.rs:205-206`) clamps `i32` accumulators via `.try_into().unwrap_or(u16::MAX)` (`inputs: u16`, max `65,535`) and `.try_into().unwrap_or(i16::MAX)` (`max_growth: i16`, max `32,767`).
- Reachable inside EIP-170 24 KiB runtime code: `10,923 × LOG4` (`0xa4`, 1 byte, `stack_io = (6, 0)`, does not end a section) occupies **`10,923` bytes (`10.67 KiB`)** and yields `inputs = 65,538 -> 65,535`; `21,846 × CALLDATACOPY` (`0x37`, `stack_io = (3, 0)`, valid even in `STATICCALL`) occupies **`21,846` bytes (`21.33 KiB`)** and yields `65,538 -> 65,535`. Additionally, `32,768 × PUSH0` (`32 KiB < 48 KiB` EIP-3860 initcode) yields `max_growth = 32,768 -> 32,767` and is admitted by `reth` because `JitArgs::DEFAULT_MAX_BYTECODE_LEN = 0` (`vendor/reth/crates/node/core/src/args/jit.rs:72`, overriding `evm2-jit`'s 24 KiB cap at `config.rs:17`).
- **Two compile-time panic sites:** (a) Default (DSE enabled): `dead_store_elim.rs:62-76` shifts heights by `entry_height = section.inputs as i32` (`65,535`) and shrinks `live` to `max_height = entry_height + section.max_growth as i32`; on `10,923 × LOG4`, the reverse loop hits `idx = 10,922` with `h_before = 3 < inp = 6`, panicking at `generic_transfer` (`dead_store_elim.rs:289` `h_before - inp` underflow in debug / `:309` `live.set(usize::MAX - 2, true)` OOB in release); on `32,768 × PUSH0`, `live.resize(32767, false)` truncates `live` and `generic_transfer` panics OOB at `live.set(32767, false)` (`:292`). (b) With `no_dse = true`: `translate/mod.rs:604` resets `VStack` to `base = -65535`, and `sync_virtual_stack_diff` (`translate/mod.rs:1290,1327-1337`) explicitly `panic!("sync: expected_top=-65538 < base=-65535...")`.
- **Panic containment:** Both `WorkerPool` (`worker.rs:481`, handling async AND sync `compile_jit_sync` jobs) and the out-of-process helper (`out_of_process.rs:732` calling `compile_with_state`) wrap compilation in `std::panic::catch_unwind`, converting panics into `Err("compilation panicked: ...")` and falling back cleanly to the interpreter. Direct `EvmCompiler::jit` callers (e.g. `evm2-cli`) have no `catch_unwind` and crash.

**3. H3 CONFIRMED — LLVM `MachineBlockPlacement` stack-overflow abort (`evm2#1194` / TOB-4):**
- `vendor/evm2/crates/jit/llvm/cpp/lib.cpp:84` passes `CodeGenOptLevel::Less` (`-O1`, which runs LLVM's `MachineBlockPlacement`) with no CFG/block-placement depth guard; `lib.cpp:392-405` patches only LSR wide-division expansion.
- Neither `WorkerPool` (`worker.rs:230-245`) nor the helper pool (`out_of_process.rs:709-715`) calls `ThreadPoolBuilder::stack_size(...)`, leaving worker threads on Rust's default **2 MiB** stack. Deep acyclic/diamond `JUMPDEST; PUSH; JUMPI` CFGs overflow the C++ stack → `SIGSEGV`/`SIGABRT`, uncatchable by `catch_unwind`.
- **Host vs helper impact:** `evm2-jit`'s `RuntimeConfig::default()` selects `JitMode::InProcess` (`config.rs:195`), where `SIGSEGV`/`SIGABRT` **aborts the entire host process**. `reth` overrides this to `JitMode::OutOfProcess` on Unix (`vendor/reth/crates/ethereum/node/src/node.rs:523`, helper entry at `bin/reth/src/main.rs:34`), containing the signal to the helper child process — **unless** overridden via `EVM2_JIT_MODE=in-process` (`runtime/mod.rs:170`) or run on non-Unix (`node.rs:544-545`), where the `reth` node itself aborts. Even in `OutOfProcess` mode, all workers share one `HelperProcess` (`out_of_process.rs:110`), and helper death returns `HelperFailure::transient` (`out_of_process.rs:291,320`), causing `backend.rs:902-911` to retry each crashing `code_hash` **twice** before marking `Failed`, killing all concurrent in-flight compilations on each respawn.

**4. H4 CONFIRMED — Four uncapped quadratic analysis passes:**
1. `mark_dead_code()` (`bytecode/mod.rs:549-594`): fixpoint loop refreshing `REACHABLE_JUMPDEST` only *between* rounds (`:555`), so a dead jump chain `STOP; JUMPDEST_1; PUSH JUMPDEST_2; JUMP; ...` peels 1 link per pass (`K` rounds, `Θ(K²)` visits, no cap).
2. `dedup_blocks()` (`passes/dedup.rs:54-67`): fixpoint loop calling `dedup_blocks_once()` + `refresh_cfg()` (which re-runs `mark_dead_code()`) per round; two parallel chains `A_1→...→A_k→STOP` and `B_1→...→B_k→STOP` merge 1 pair per pass (`Θ(K²)` fingerprints, up to `Θ(K³)` with `mark_dead_code`, no cap).
3. `MemorySectionAnalysis::compute_block_entry_states()` (`passes/memory_sections.rs:188-214`): unbounded worklist propagating monotonically decreasing `known_size = min(entry, pred)` (`O(B·E) = O(N²)` pops on decreasing-size ladders, plus `O(D·T)` rescanning all `dynamic_jump_targets` on each shrink).
4. Post-fixpoint jump-snapshot joining (`passes/block_analysis.rs:1890-1905`, `ConstSetInterner::join` at `:223-263`): iterates every `(bid, state)` in `parts.states` (up to `budget.parts = 131,072`, `budget.block_parts = 8,192`) with **no budget check**; a `JUMP` reached by `K` distinct-target contexts allocates sorted slices of sizes `2, 3, ..., K` (`K(K+1)/2 - 1 = 33,558,527` `u32` elements ≈ **128.0 MiB** at `K = 8,192` for a single jump). In `reth --jit`, `jit_timeout = 5s` (`config.rs:394`) bounds CPU per helper crash, but `reth` inherits `jit_helper_memory_limit_bytes: 0` (`config.rs:395`, `node.rs:515`), leaving helper RAM unbounded.

**5. H5 REFUTED (sound on audited surfaces) — Core translation, peepholes, memory sections, GAS, EIP-8024:**
- `const_fold.rs` and `peephole.rs:78,141,161,184,215` handle `0, 1, -1, INT256_MIN, ±2^k` accurately on `SDIV`/`SMOD` (using LLVM `srem` for signed modulo), exact bitmasking `(a+b)&(m-1)` / `(a*b)&(m-1)` for pow2 `ADDMOD`/`MULMOD` (valid since `2^k | 2^256`), and sound `EXP` pow2 thresholds.
- `MemWords` (`block_analysis.rs:308-453`) and `memory_sections.rs` accurately invalidate/track `MSTORE`, `MSTORE8`, `CODECOPY`, `CALLDATACOPY`, `RETURNDATACOPY`, `MCOPY`, `EXTCODECOPY`, and child `*CALL*` (each child frame owns a separate `Memory` buffer at `runtime.rs:141`, and `*CALL*` ends sections via `ends_sections()` at `bytecode/mod.rs:1215-1241`). (Minor latent note: `InstFlags::HOST` returns `[None, None]` in `const_memory_accesses` at `bytecode/mod.rs:781`, relevant only to custom host opcodes outside base Ethereum.)
- `sections.rs` / `translate/mod.rs:1147`: `SSTORE`/`CREATE`/`CREATE2` are `FULLY_DYNAMIC` (base gas 0), preserving EIP-2200 sentry (`<= 2300`) and EIP-2929 cold-load ordering; `GAS` adds back `data.gas_owed()` (`:1147`), and saturated gas sections (`GasSection::SATURATED`) are rejected before codegen (`bytecode/mod.rs:611-615`).
- EIP-8024 (`DUPN`/`SWAPN`/`EXCHANGE`): `opcode.rs:8` directly re-exports `evm2::interpreter::instructions::{decode_single, decode_pair}` (`stack.rs:50-65`), matching EIP-8024's `(x + 145) % 256` and `k = x ^ 143` formulas identically; `bytecode/mod.rs:338-342` rewinds `OpcodesIter` whenever an invalid immediate desynchronizes into a valid `JUMPDEST`, and `build_dynamic_jump_table` (`translate/mod.rs:2116`) filters by `is_valid_jump`.

**6. `reth` exposure (`vendor/reth`):** `"jit"` is a default Cargo feature (`bin/reth/Cargo.toml:119`), `--jit` defaults to `false` (`args/jit.rs:13,80`), `DEFAULT_MAX_BYTECODE_LEN = 0` (`:72`), `JitMode::OutOfProcess` on Unix (`node.rs:523`), enabled on consensus payload validation (`payload_validator.rs:1095`), payload building (`ethereum/payload/src/lib.rs:205`), and `re-execute` (`re_execute.rs:145`), and disabled on prewarm workers (`txpool_prewarm/worker.rs:236`, `prewarm.rs:817`).

### ethrex

No LLVM/native EVM bytecode JIT. LEVM uses a linear single-pass `BasicBlockTable` quickening cache (`vendor/ethrex/crates/vm/levm/src/basic_block.rs:90,439-495`, capped at `MAX_QUICKENED_CODE_LEN = 65_536` bytes and `MAX_GLOBAL_CACHE_BYTES = 256 MiB` at `:82`, with explicit guards `MAX_BLOCK_GAS = 60_000`, `MAX_STACK_BOUND = 250` at `:572-573`, and `blocks.len() < usize::from(u16::MAX)` at `:701` so `u16`/`u8` casts can never saturate or panic) plus an opt-in nightly tail-call-threaded dispatch loop `run_dispatch_tco` (`vendor/ethrex/crates/vm/levm/src/tco_dispatch.rs:4979-5061`). Both canonical LEVM and TCO share the same `i64` `gas_remaining` representation (`:5048`), avoiding `evm2-jit`'s `u64`-vs-`i64` engine mismatch. No quadratic analysis passes or native codegen crashes (H1–H5 N/A; H6 ✓).

### nethermind

No shipped EVM-to-native bytecode JIT. `nethermind` dispatches opcodes through a C# function-pointer (`delegate*`) tail-call threaded interpreter in `vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.Dispatch.std.cs:21` and `VirtualMachine.cs:2106-2142`, compiled once at the C# opcode-handler level by .NET RyuJIT (not per-contract EVM bytecode). `FrameCodeRunner<TGasPolicy>` (`vendor/nethermind/src/Nethermind/Nethermind.Evm/FrameCodeRunner.cs:43-80`) is marked `[Experimental("NMEVM0001")]` and has no production JIT implementation shipped in the repository (only test runners in `Nethermind.Evm.Test`). (H1–H5 N/A; H6 ✓).

## Cross-reference table

| Surface | geth | besu | erigon | evm2 (`reth --jit`) | ethrex | nethermind |
|---|---|---|---|---|---|---|
| Per-contract EVM native JIT | None (`execUntraced` switch) | None (Java loop + JVM C2) | None (`run` switch) | **Yes — LLVM (`evm2-jit v1.0.0`, opt-in `--jit`)** | None (`BasicBlockTable` + opt-in TCO) | None (`delegate*` + RyuJIT; experimental hook only) |
| H1: `GasTracker` `#[repr(C)]` & EIP-8037 spill `i64` check | N/A | N/A | N/A | **BUG** (`gas.rs:136` no `#[repr(C)]`; `context/src/lib.rs:36` ignores `state_gas_spilled`) | N/A (uniform `i64`) | N/A |
| H2: `StackSection` `u16`/`i16` saturation panics | N/A | N/A | N/A | **BUG** (`sections.rs:205-206`, DSE `:289/:292`, VStack `:1327`; caught via `catch_unwind` in `reth`) | Guarded (`MAX_STACK_BOUND = 250`, `basic_block.rs:573,701`) | N/A |
| H3: LLVM `MachineBlockPlacement` stack overflow | N/A | N/A | N/A | **BUG** (`lib.cpp:84`, 2 MiB workers; `InProcess` aborts host; `reth` Unix uses `OutOfProcess`, `2×` retry kills shared helper) | N/A | N/A |
| H4: Quadratic compile-time passes | N/A | N/A | N/A | **BUG** (4 passes: `mark_dead_code`, `dedup_blocks`, `memory_sections`, `ConstSetInterner::join` ~128 MiB; `reth` helper RAM limit `0`) | Single linear `O(N)` pass | N/A |
| H5: Arith / mem / `GAS` / EIP-8024 JIT parity | N/A | N/A | N/A | **Sound** (`peephole.rs`, `memory_sections.rs`, `gas_owed`, shared `decode_single`/`decode_pair` + `iter.rewind`) | N/A | N/A |
| Default mainnet consensus risk | None | None | None | **Custom-chain / opt-in `--jit` only** (mainnet tx gas `<< i64::MAX`, `--jit` default-off) | None | None |

## Empirical tests

### F-vectors

#### F1 — EIP-8037 spilled state-gas signed `i64` overflow in `can_run_compiled`
- **Pre-state:** Custom-chain Amsterdam (EIP-8037) genesis with gas limit `> i64::MAX` (or direct `Interpreter::set_gas` harness / custom `GasParams` with `CallStipend > TransferValueCost`). Contract `C` at `0x1000` with slot `0` initially `0`, bytecode executing `0 -> 1 -> 0` `SSTORE` (triggering `refill_reservoir`) followed by `PUSH1 1 PUSH1 2 ADD PUSH1 0 MSTORE PUSH1 32 PUSH1 0 RETURN`, warmed to `jit_hot_threshold = 8` calls so `C` runs JIT-compiled. Frame enters `C` with `remaining = 0x7fff_ffff_ffff_ffff` (`i64::MAX`) and `state_gas_spilled = 10_000`.
- **Trigger:** Call `C` on Amsterdam with `reth --jit` vs `reth` (interpreter) and the other 5 clients.
- **Per-client expected outcome:** `geth`, `besu`, `erigon`, `ethrex`, `nethermind`, and `reth` (interpreter) execute `refill_reservoir(5000)` -> `remaining = 2^63 + 4999` (unsigned `u64`), execute `ADD` (`remaining = 2^63 + 4996`), and return `0x...03`. **`reth --jit`** passes `can_run_compiled` (`remaining <= i64::MAX`), executes the builtin refill (`remaining = 0x8000_0000_0000_1387`, negative as `i64 = -9223372036854770809`), and halts at the next compiled gas check (`icmp slt i64 %rem, 0`) with **spurious `OutOfGas`**, reverting state and consuming all gas.
- **Divergence claim:** State root and receipts root diverge (`status = 0`, reverted storage/return data on `reth --jit` vs `status = 1` on all other clients and interpreter `reth`). Fix: check `interpreter.gas().remaining_excluding_state_spill() <= i64::MAX as u64`.

#### F2 — `GasTracker` missing `#[repr(C)]` layout-reordering divergence
- **Pre-state:** `reth --jit` binary built with `-Z randomize-layout` (or future rustc field reordering placing any of `gas_limit`/`reservoir`/`state_gas_spent`/`state_gas_spilled`/`refunded` before `remaining` in `GasTracker`). Contract `C` (`PUSH1 1 PUSH1 2 ADD STOP`) compiled via JIT.
- **Trigger:** Any call to `C` with `gas = 100_000`.
- **Per-client expected outcome:** All 5 non-JIT clients and interpreter `reth` decrement `GasTracker.remaining` by `9` and succeed. Reordered `reth --jit` loads/decrements offset 0 of `EvmContext.gas` (the wrong field — e.g. `refunded = 0`, immediately `< 0` after subtracting `9`), halting with spurious `OutOfGas` or returning corrupt gas used.
- **Divergence claim:** Receipts root (`cumulativeGasUsed`, tx status) and state root (gas refund to sender) diverge. Fix: add `#[repr(C)]` to `GasTracker` and `const { assert!(offset_of!(GasTracker, remaining) == 0) }`.

#### F3 — `StackSection` `u16` / `i16` saturation panics (`evm2#1212`)
- **Pre-state:** Contract `C1` with `10,923` consecutive `LOG4` (`0xa4`) bytes (`10.67 KiB <= 24 KiB` EIP-170); `C2` with `21,846` consecutive `CALLDATACOPY` (`0x37`, `21.33 KiB <= 24 KiB`); initcode `C3` with `32,768` consecutive `PUSH0` (`0x5f`, `32 KiB <= 48 KiB` EIP-3860).
- **Trigger:** Invoke each contract `>= 8` times (`jit_hot_threshold`) under `reth --jit` (and under `evm2-cli` / direct `EvmCompiler::jit`), both default (DSE on) and `no_dse = true`.
- **Per-client expected outcome:** All 5 other clients halt immediately on stack underflow/overflow on opcode #1 (`C1`/`C2`) or #1025 (`C3`) with zero compilation overhead. On `reth --jit`, `StackSection` saturates (`inputs: 65538 -> 65535` on `C1`/`C2`; `max_growth: 32768 -> 32767` on `C3`), panicking in `dead_store_elim.rs:289/309/292` (default) or `translate/mod.rs:1327` (`no_dse`); `reth` catches the panic via `catch_unwind` (`worker.rs:481`, `out_of_process.rs:732`) and falls back to the interpreter (consensus preserved, JIT compilation wasted). Direct `EvmCompiler::jit` callers abort via uncaught panic.
- **Divergence claim:** No state-root split in `reth --jit` (contained by `catch_unwind`); panic/crash DoS in direct `evm2-jit` embedders.

#### F4 — LLVM `MachineBlockPlacement` stack overflow (`evm2#1194` / TOB-4)
- **Pre-state:** Distinct deployed contracts `D_1..D_m` (`<= 24 KiB` each) encoding deep acyclic / diamond `JUMPDEST; PUSH2 <next>; JUMPI` chains that trigger deep recursion in LLVM `-O1` `MachineBlockPlacement` on a 2 MiB worker stack.
- **Trigger:** Invoke each `D_i` `>= 8` times on `reth --jit` (Unix `OutOfProcess` default vs `EVM2_JIT_MODE=in-process` / non-Unix / direct `evm2-jit` default `InProcess`).
- **Per-client expected outcome:** Non-JIT clients execute normally in microseconds. `InProcess` `evm2-jit` / `reth --jit` with `EVM2_JIT_MODE=in-process` suffers an uncatchable `SIGSEGV`/`SIGABRT`, killing the node process. Unix `reth --jit` (`OutOfProcess`) survives via helper respawn, but each distinct `D_i` crashes the shared helper **twice** (`backend.rs:902-911`), aborting all concurrent benign compilations.
- **Divergence claim:** Availability / crash-DoS asymmetry (`InProcess` node crash; `OutOfProcess` shared-helper churn); no state-root mismatch if node stays alive.

#### F5 — Four quadratic analysis passes CPU/RAM DoS
- **Pre-state:** Four valid `<= 24 KiB` contracts targeting (a) `mark_dead_code` (`STOP` + dead chain of `~4,000` `JUMPDEST; PUSH2 next; JUMP`), (b) `dedup_blocks` (two parallel `~2,000`-block jump chains), (c) `memory_sections` (decreasing-known-size ladder), and (d) post-fixpoint jump-snapshot joining (`JUMP` reached by `K = 8,192` distinct jump-target contexts).
- **Trigger:** Hit `jit_hot_threshold = 8` on `reth --jit` (`jit_helper_memory_limit_bytes = 0`).
- **Per-client expected outcome:** Non-JIT clients run in `O(1)`–`O(N)` time/memory. `reth --jit` helper spikes CPU to `jit_timeout = 5s` (triggering SIGKILL + shared-helper restart) and allocates ~128 MiB per jump in (d) with no helper memory cap.
- **Divergence claim:** Resource-exhaustion / helper-churn DoS on `reth --jit` only; no state-root divergence.

#### F6 — Differential JIT soundness regression suite (arithmetic, memory, `GAS`, EIP-8024)
- **Pre-state:** Contract exercising: `SDIV`/`SMOD` on `(INT256_MIN, ±2^k)` and `(INT256_MIN, -1)`; `ADDMOD`/`MULMOD` on `(U256::MAX, U256::MAX, 2^k)`; `MLOAD` after `MCOPY`/`CALLDATACOPY`/child `CALL`; `GAS` inside multi-op sections; EIP-8024 `DUPN`/`SWAPN`/`EXCHANGE` across all 256 immediate bytes including `0xe6 0x5b` (`JUMPDEST` inside invalid immediate) and EOF-truncated immediate.
- **Trigger:** Execute under `reth --jit` (after warming) vs interpreter `reth` and the other 5 clients on Amsterdam.
- **Per-client expected outcome:** All 6 clients and both `reth` engines agree bit-for-bit on stack results, gas remaining, and `InvalidImmediateEncoding` halts.
- **Divergence claim:** None expected (source-verified sound; differential execution deferred to fuzzing stage).

### Verification probe output

Ran text-only verification probe [check_evm2_jit_soundness.py](probe/check_evm2_jit_soundness.py) (`python3 items/190/probe/check_evm2_jit_soundness.py`, exit code `0`). Transparency: static checks read all six client source trees directly; boundary models execute in Python rather than live 6-client EVM binaries (full 6-client runtime differential execution is deferred, keeping `status: source-code-reviewed`).

```text
=== 1. Static source-code verification (all 6 clients) ===
  [PASS] evm2 GasTracker lacks #[repr(C)] (gas.rs:136), while Gas has #[repr(C)] (gas.rs:532); remaining_excluding_state_spill exists (gas.rs:274)
  [PASS] evm2-jit can_run_compiled (context/src/lib.rs:35-36) checks only remaining() <= i64::MAX (ignores state_gas_spilled); EvmContext #[repr(C)] at :47
  [PASS] evm2-jit gas_remaining_addr (translate/mod.rs:1547-1548) assumes offset 0 of GasTracker; OOG uses SignedLessThan (:1839)
  [PASS] StackSection saturates inputs->u16::MAX (sections.rs:205) and max_growth->i16::MAX (:206); DSE entry_height/live/write_base (dead_store_elim.rs:62/76/289); VStack reset/panic (translate/mod.rs:604, :1328)
  [PASS] WorkerPool catch_unwind (worker.rs:481), OOP compile_with_state (out_of_process.rs:732), no ThreadPoolBuilder::stack_size (worker.rs:230, oop:709); LLVM CodeGenOptLevel::Less (lib.cpp:84, LSR-only workaround :392); evm2-jit default InProcess (config.rs:195), default max_bytecode_len 24 KiB (:17), helper memory limit 0 (:395); OOP transient retry (oop:291, backend.rs:902)
  [PASS] Four quadratic passes located: mark_dead_code (bytecode/mod.rs:549), dedup_blocks (dedup.rs:54), compute_block_entry_states (memory_sections.rs:188), post-fixpoint ConstSetInterner::join snapshots (block_analysis.rs:1890, join:223)
  [PASS] Soundness surfaces verified: peephole_sdiv/smod/addmod (peephole.rs:78/141/161), EIP-8024 shared decoder re-export (opcode.rs:8) + JUMPDEST rewind (bytecode/mod.rs:341), GAS gas_owed adjustment (translate/mod.rs:1147)
  [PASS] reth ships default 'jit' feature (bin/reth/Cargo.toml:119), defaults --jit off (args/jit.rs:13/80), sets DEFAULT_MAX_BYTECODE_LEN=0 (:72), JitMode::OutOfProcess on Unix inheriting 0 helper memory limit (node.rs:523, :515), and exposes reth_jit RPC (rpc/src/reth.rs:246)
  [PASS] 5 non-JIT clients verified: geth execUntraced (interpreter_gen.go:18), erigon run (vm_run_gen.go:15), besu STACK_TOP_BIASES/runToHaltV2 (EVM.java:157/315), ethrex BasicBlockTable+TCO (basic_block.rs:90/701, tco_dispatch.rs:4979), nethermind delegate*+Experimental FrameCodeRunner (Dispatch.std.cs:21, FrameCodeRunner.cs:43)

=== 2. Executable EIP-8037 spilled state-gas signed i64 overflow model ===
  Initial: remaining=i64::MAX (9223372036854775807), state_gas_spilled=10000
    can_run_compiled (current): True  |  remaining_excluding_state_spill() <= i64::MAX (fixed): False
  After LIFO refill(5000): remaining_u64=9223372036854780807 (as i64=-9223372036854770809)
  Next ADD (3 gas): interpreter oog=False (rem=9223372036854780804) vs JIT oog=True (i64 rem=-9223372036854770812) -> CONSENSUS SPLIT

=== 3. Executable StackSection u16/i16 saturation & panic boundary model ===
  [PANIC] LOG4 (0xa4) x 10923 bytes (<=24KiB:True, <=48KiB:True): inputs 65538->65535, max_growth 0->0 | DSE: underflow/OOB at idx=10922: h_before=3 < inp=6 | VStack(no_dse): panic=True
  [PANIC] CALLDATACOPY (0x37) x 21846 bytes (<=24KiB:True, <=48KiB:True): inputs 65538->65535, max_growth 0->0 | DSE: underflow/OOB at idx=21845: h_before=0 < inp=3 | VStack(no_dse): panic=True
  [PANIC] PUSH0 (0x5f) x 32768 bytes (<=24KiB:False, <=48KiB:True): inputs 0->0, max_growth 32768->32767 | DSE: OOB live[32767] >= len(32767) at idx=32767 | VStack(no_dse): panic=True

=== 4. Executable quadratic scaling verification (4 JIT analysis passes) ===
  K=100: mark_dead_code=(100 rounds, 19900 visits), dedup_blocks=(101 rounds, 10201 fps), mem_sections=10000 pops, snapshot_join=5049 elems
  K=200: mark_dead_code=(200 rounds, 79800 visits), dedup_blocks=(201 rounds, 40401 fps), mem_sections=40000 pops, snapshot_join=20099 elems
  K=400: mark_dead_code=(400 rounds, 319600 visits), dedup_blocks=(401 rounds, 160801 fps), mem_sections=160000 pops, snapshot_join=80199 elems
  At budget.block_parts=8192: single JUMP snapshot_join interns 33,558,527 u32 elements (~128.0 MiB) with no budget check

=== 5. Exhaustive EIP-8024 decode & pow2 arithmetic soundness checks ===
  [PASS] EIP-8024 exhaustive 256-byte check: decode_single (219 valid), decode_pair (210 valid) exact match
  [PASS] Signed pow2 SDIV/SMOD on INT256_MIN and ADDMOD/MULMOD mod 2^k wrapping-mask identities verified

ALL CHECKS PASSED
```

## Conclusion

Source-code review across all six execution clients confirms that `evm2-jit v1.0.0` (exposed in `reth` via the opt-in `--jit` flag, default-off) is the only per-contract EVM-to-native compiler surface, and contains two concrete consensus-soundness defects (`can_run_compiled` ignoring EIP-8037 `state_gas_spilled` and `GasTracker` lacking `#[repr(C)]`) alongside three compile-time crash/DoS bugs (`StackSection` `u16`/`i16` saturation panics, LLVM `MachineBlockPlacement` 2 MiB worker stack overflows, and four uncapped quadratic analysis passes). Meanwhile, core arithmetic peepholes, memory-section tracking, `GAS` section accounting, and EIP-8024 opcodes are source-verified sound against the interpreter.

Because `--jit` is default-off in `reth`, mainnet tx gas caps (`<= 2^32 - 1`) prevent `remaining + state_gas_spilled > i64::MAX` on canonical blocks, and `reth --jit` on Unix isolates panics (`catch_unwind`) and LLVM signals (`JitMode::OutOfProcess`), the item is classified as `impact: custom-chain` with `splits: [reth]`. Recommended upstream fixes in `evm2` and `reth`:
1. Add `#[repr(C)]` + compile-time `offset_of!(GasTracker, remaining) == 0` assertion on `GasTracker`, and switch `can_run_compiled` to `interpreter.gas().remaining_excluding_state_spill() <= i64::MAX as u64` (plus re-check after `__revmc_builtin_host_instruction`).
2. Widen `StackSection::{inputs, max_growth}` to `u32`/`i32` (or bail out of compilation before DSE/codegen on saturation, mirroring `GasSection::SATURATED`).
3. Enforce a helper bytecode length cap, `jit_helper_memory_limit_bytes`, larger worker `.stack_size(...)`, CFG/block-placement complexity caps, and iteration/allocation budgets on `mark_dead_code`, `dedup_blocks`, `memory_sections`, and post-fixpoint `ConstSetInterner::join`.
