---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [190, 192]
eips: [EIP-145, EIP-160, EIP-161, EIP-211, EIP-1052, EIP-1153, EIP-1985, EIP-2200, EIP-2929, EIP-3529, EIP-3855, EIP-5656, EIP-7516, EIP-7825, EIP-7928, EIP-7939, EIP-8037, EIP-8038]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 197: ethrex LEVM pure-Rust TCO interpreter, deferred i64 gas, and fused superinstructions

## Summary

We audited `ethrex`'s pure-Rust tail-call-optimized (`become` + `extern "rust-preserve-none"`)
LEVM interpreter in `vendor/ethrex/crates/vm/levm/src/tco_dispatch.rs` — enabled by default via
`default = ["nightly-tco"]` — against canonical LEVM (`vm.rs`, `opcode_handlers/`) and the other
five Ethereum execution clients (`geth`, `besu`, `erigon`, `reth`/`evm2`, `nethermind`). Across
all four audit surfaces — deferred signed `i64` gas checkpointing, 37 fused Solidity/Yul
superinstruction paths, zero-bailout fast paths (`EXP`, `LOG0..4`, `SELFBALANCE`, `BALANCE`,
`EXTCODESIZE`, `EXTCODEHASH`, `KECCAK256` 64-byte memo, `SLOAD`/`SSTORE`, `TLOAD`/`TSTORE`,
`RETURN`/`REVERT`), and the `[MaybeUninit<U256>; 1024]` stack, zero-loop `PUSH3..32`, and cached
raw pointers — we found **no consensus divergence** (`impact: none`). Every observable side
effect, jump, and frame exit checkpoints `gas_rem >= 0`; pre-Shanghai execution never enters TCO;
Amsterdam/EIP-8038 repricings and EIP-7928 BAL observers are enforced or bailed to canonical
handlers; and every in-chain memory reallocation immediately refreshes `calldata_ptr`.

## Question

Does `ethrex`'s default-enabled `nightly-tco` interpreter (`tco_dispatch.rs`) diverge from
canonical LEVM or the other five execution clients (`geth`, `besu`, `erigon`, `evm2`/`reth`,
`nethermind`) on any transaction from an identical pre-state across Paris, Shanghai, Cancun,
Prague, Osaka, or Amsterdam — specifically through:

1. **Deferred signed `i64` gas accounting**: unchecked debt crossing zero mid-superinstruction,
   missing flushes before observable side effects (`MSTORE`, `LOG`, `SSTORE`, `TSTORE`, `GAS`,
   `REVERT`, `RETURN`, `STOP`, `CALL`/`CREATE` bailout), or `initial_gas > i64::MAX`.
2. **Fused Solidity/Yul superinstructions**: intermediate stack overflow (`sp == 1024`) vs
   underflow, intermediate gas exhaustion, fork-gating (`PUSH0` pre-Shanghai, `CLZ`, `MCOPY`,
   `TLOAD`/`TSTORE`, `BLOBBASEFEE`, Amsterdam opcodes), mid-sequence `JUMPDEST` targets, or EOF
   bytecode truncation.
3. **Zero-bailout TCO fast paths**: `EXP` EIP-160 pricing/edge math, `LOG0..4` static-call and
   revert rollback, `SELFBALANCE`/`BALANCE`/`EXTCODESIZE`/`EXTCODEHASH` (Amsterdam EIP-8038 warm
   `200` gas, EIP-161 empty-account `0` hash, EIP-7928 BAL hooks), `KECCAK256` thread-local
   `keccak64` memo collisions, and inline `SLOAD`/`SSTORE`/`TLOAD`/`TSTORE`.
4. **Low-level memory/stack representation**: `[MaybeUninit<U256>; 1024]` initialization
   invariants, zero-loop `op_push::<3..=32>` over 33-byte STOP padding, and stale
   `cached_base`/`calldata_ptr`/`jumpdests_ptr`/`db_ptr` pointers across memory resize or nested
   calls.

## Hypotheses

- **H1 (Deferred `i64` gas leak or wrap):** A branchless cheap opcode or fused superinstruction
  lets `gas_rem: i64` go negative without checkpointing before an observable side effect
  (`MSTORE`, `LOG`, `SSTORE`, `REVERT`, `RETURN`, `GAS`, `STOP`), wraps `i64::MIN`, or accepts
  `initial_gas > i64::MAX` as a negative initial budget.
- **H2 (Superinstruction semantic mismatch):** One of the 37 fused superinstructions (e.g.,
  `60 80 60 40 52` Solidity prologue, 6-op bitmask `60 01 60 01 60 k 1B 03 16`,
  `DUP1+PUSH4+EQ+PUSH2+JUMPI`, `PUSH0+CALLDATALOAD+PUSH1 0xE0+SHR`, `PUSH0+PUSH0+REVERT`,
  `SWAP1+POP+JUMP`, `POP+POP+JUMP`) mischecks peak intermediate stack depth (`<= 1024`), inverts
  operand order, fires pre-Shanghai on `PUSH0`, corrupts mid-sequence `JUMPDEST` targets, or
  reads past bytecode EOF.
- **H3 (Zero-bailout fast-path consensus bug):** An in-chain fast path skips static-context checks
  (`LOG`, `SSTORE`, `TSTORE`), charges `100` instead of Amsterdam EIP-8038's `200` for warm
  `EXTCODESIZE`, returns `EMPTY_KECCAK_HASH` instead of `0` on EIP-161 empty accounts in
  `EXTCODEHASH`, omits EIP-7928 BAL read/write/touch recording, misprices `EXP`, or collides in
  the thread-local `keccak64` memo.
- **H4 (Pointer/stack UB or stale cache):** Reallocating the shared backing `Vec<u8>` during
  in-chain memory growth (`MLOAD`/`MSTORE`/`MSTORE8`/prologue) or across nested calls leaves
  `cached_base`, `calldata_ptr` (for `CallData::CallerMemory`), `jumpdests_ptr`, or
  `cached_to_account`/`last_slot_ptr` dangling, or `op_push::<3..=32>` reads past padded bytecode.

## Findings

### geth

`go-ethereum` dispatches untraced execution via a generated switch loop `execUntraced`
(`vendor/go-ethereum/core/vm/interpreter_gen.go:18`) with **eager unsigned `uint64` gas
accounting** in `GasBudget.ChargeExecutionOnly` (`vendor/go-ethereum/core/vm/gascosts.go:48,86-93`),
checking `g.ExecutionGas < r` before every opcode. There are no multi-opcode superinstructions or
deferred gas debts. Fork gating is explicit per instruction (e.g., `if rules.IsShanghai` on
`PUSH0` at `interpreter_gen.go:626`), and `params.MaxGasLimit = 0x7fffffffffffffff`
(`vendor/go-ethereum/params/protocol_params.go:28`) caps block gas at `i64::MAX` per EIP-1985.
`opExtCodeHash` returns `0` for EIP-161 empty accounts
(`vendor/go-ethereum/core/vm/instructions.go:391-409`), and Amsterdam EIP-8038 `EXTCODESIZE` warm
access (`200` total) is charged via `gasExtCodeSize8038`
(`vendor/go-ethereum/core/vm/operations_acl.go:212-230`).

### besu

`besu` runs an untraced bytecode loop `runToHaltV2Untraced`
(`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/EVM.java:576`) with compile-time
`STACK_TOP_BIASES` (`EVM.java:157,587-588`) and **eager signed `long` gas deduction** per opcode
via `MessageFrame.decrementRemainingGas`
(`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/frame/MessageFrame.java:411`,
`EVM.java:540,971`), halting immediately with `INSUFFICIENT_GAS` when `remainingGas < cost`. No
multi-op superinstructions or deferred gas exist; `PUSH0` is explicitly gated by `enableShanghai`
(`EVM.java:194,740`). `ExtCodeHashOperation` pushes `Bytes32.ZERO` when
`account == null || account.isEmpty()`
(`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/operation/ExtCodeHashOperation.java:66`),
and `AmsterdamGasCalculator.getExtCodeSizeOperationGasCost()` adds the EIP-8038 extra
`WARM_STORAGE_READ_COST`
(`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/gascalculator/AmsterdamGasCalculator.java:314-318`).

### erigon

`erigon` dispatches through a generated fast loop `run`
(`vendor/erigon/execution/vm/vm_run_gen.go:15`) with an inline `gasLeft uint64` checked before
every opcode. Its only peephole optimization skips the target `JUMPDEST` directly after a valid
`JUMP`/`JUMPI` while clamping `skip := min(gasLeft, params.JumpdestGas) / params.JumpdestGas`
(`vm_run_gen.go:159-161,187-189`) so `gasLeft == 0` never underflows and instead faults on
`JUMPDEST`. `PUSH0` is fork-gated via `if jt[PUSH0].constantGas != 0` (`vm_run_gen.go:335`).
`opExtCodeHash` returns `0` on `ibs.Empty(address)`
(`vendor/erigon/execution/vm/instructions.go:731-754`), `ExtCodeWarmAccessGasEIP8038` prices warm
`EXTCODESIZE` at `200` (`vendor/erigon/execution/vm/eips.go:379-380`), and a 2-slot per-frame
memo `frameSlots` (`vendor/erigon/execution/vm/interpreter.go:141-188`) caches `SLOAD` results
invalidated via `ReadStamp()`.

### evm2

`reth` executes transactions via `alloy-rs/evm2` (`vendor/reth/crates/evm/evm/src/lib.rs:1-160`).
Like `ethrex`, `evm2` uses a tail-call-threaded dispatcher
(`vendor/evm2/crates/evm2/src/interpreter/dispatch/tco.rs:47-130`), an aligned
`[MaybeUninit<Word>; 1024]` stack (`StackBacking` at
`vendor/evm2/crates/evm2/src/interpreter/stack.rs:25`), and 33-byte trailing `STOP` padding
(`const PADDING: usize = 33` at `vendor/evm2/crates/evm2/src/bytecode/analysis.rs:162-174`).
Unlike `ethrex`, `evm2` performs **eager unsigned `u64` gas checking** on every instruction
(`RemainingGas::spend` at `vendor/evm2/crates/evm2/src/interpreter/gas.rs:518-527`) and does not
perform runtime multi-opcode superinstruction fusion in the interpreter. `extcodehash` returns
`Word::ZERO` when `account.is_empty`
(`vendor/evm2/crates/evm2/src/interpreter/instructions/env.rs:119-122`), and Amsterdam EIP-8038
sets `EXTCODESIZE: WARM_STORAGE_READ_COST + WARM_STORAGE_READ_COST` (`200`) in the fork gas table
(`vendor/evm2/crates/evm2/src/version/mod.rs:854`).

### ethrex

`ethrex`'s pure-Rust TCO dispatcher (`vendor/ethrex/crates/vm/levm/src/tco_dispatch.rs:1-5114`) is
enabled by default via `default = ["nightly-tco"]` (`vendor/ethrex/crates/vm/levm/Cargo.toml:29`)
on `x86_64` and `aarch64` non-zkVM builds (`vendor/ethrex/crates/vm/levm/src/lib.rs:1-27,121-127`).
Line-by-line review of all four surfaces found no divergence:

1. **Activation & fork gating (`vm.rs:4291-4308`, `tco_dispatch.rs:4784-4970`):**
   - `VM::run_execution` enters `run_dispatch_tco()` **only** when
     `!opcode_tracer.active && !validation_observer.active && !debug_enabled && self.env.config.fork >= Fork::Shanghai`
     (`vendor/ethrex/crates/vm/levm/src/vm.rs:4291-4304`). Pre-Shanghai forks (`Fork::Paris` and
     earlier) always route to `run_dispatch_fast()`, so `PUSH0` (`0x5F`, introduced at Shanghai per
     `vendor/EIPs/EIPS/eip-3855.md:36`: *"The instruction `PUSH0` is introduced at `0x5f` ... The
     cost of this instruction is 2 gas"*) and every `PUSH0` fusion are unreachable pre-Shanghai.
   - `build_table<FORK_TIER, CANCEL_MODE>` (`tco_dispatch.rs:4784-4970`) generates 9 static 2 KiB
     dispatch tables (`FORK_SHANGHAI`, `FORK_CANCUN`, `FORK_OSAKA` × 3 cancel modes). `BLOBBASEFEE`
     (`0x4A`), `TLOAD` (`0x5C`), `TSTORE` (`0x5D`), and `MCOPY` (`0x5E`) require
     `FORK_TIER >= FORK_CANCUN`; `CLZ` (`0x1E`) requires `FORK_TIER >= FORK_OSAKA`. All
     Amsterdam/Hegota opcodes (`SLOTNUM 0x4B`, `DUPN/SWAPN/EXCHANGE 0xE6..0xE8`, `APPROVE 0xAA`,
     `0xB0..0xB4`) stay at `op_cold_sync` and fall back to canonical `opcode_table`.

2. **Deferred signed `i64` gas checkpointing & `initial_gas > i64::MAX`:**
   - Pure stack/ALU/env/in-bounds-`MLOAD`/`JUMPDEST` ops subtract static costs from `gas_rem: i64`
     without branching.
   - Every observable side effect, control-flow edge, memory grow, dynamic-cost op, and exit
     checkpoints `gas_rem >= cost` or `new_gas >= 0` **before** mutating state or returning:
     `op_stop` (`:826`), `op_cold_sync` (`:845`), `op_cancelled` (`:872,877`), `DIV/SDIV/MOD/SMOD`
     (`:969`), `ADDMOD` (`:1230`), `MULMOD` (`:1256`), `EXP` (`:1308`), `SELFBALANCE` (`:1843`),
     `op_warm_account_query` (`:1885`), `MLOAD` grow (`:2158`), `MSTORE`/`MSTORE8` in-bounds & grow
     (`:2201,2233,2283,2315`), `MCOPY`/`CALLDATACOPY`/`CODECOPY`/`RETURNDATACOPY`
     (`:2364,2385,2420,2438,2487,2505,2551,2567`), `GAS` (`:2736`), `PUSH0+PUSH0+REVERT` (`:2786`),
     `PUSH0+MSTORE` (`:2862`), `PUSH0+REVERT` (`:2934`), `PUSH1+MSTORE` (`:3003`), Solidity
     prologue warm & cold (`:3232,3333`), `KECCAK256` (`:3982,4011`), `SLOAD` (`:4073,4117`),
     `SSTORE` (`:4244,4406`), `TLOAD` (`:4461`), `TSTORE` (`:4535`), `LOG0..4` (`:4663,4697`),
     `RETURN`/`REVERT` (`:4739`), and every `JUMP`/`JUMPI`/fused jump (`jump_valid_dest!`
     `:377,417,470`, `cmp_jump_fusion!` `:189,220,252,283`).
   - If deferred debt drops `gas_rem < 0` and a later pure op bails cold (e.g., stack underflow),
     `op_cold_sync` returns `TcoExit::OutOfGas` (`:845-848`); any exceptional halt burns all frame
     gas and reverts state identically across clients, while `STOP`/`RETURN`/`REVERT` all require
     `gas_rem >= 0` before returning unused gas.
   - Because every taken jump checkpoints `gas_rem >= 0`, negative debt can only accumulate along
     straight-line code (`<= 49,152 × 5 = 245,760 << 2^63`), making `i64` wraparound impossible.
   - For `initial_gas > i64::MAX`, `CallFrame::new`
     (`vendor/ethrex/crates/vm/levm/src/call_frame.rs:1200`) stores `gas_limit as i64` (negative),
     and `VM::add_intrinsic_gas` (`vendor/ethrex/crates/vm/levm/src/utils.rs:1119-1121`) calls
     `CallFrame::increase_consumed_gas` (`call_frame.rs:1246-1260`), immediately rejecting
     `self.gas_remaining < 0` with `TxValidationError::IntrinsicGasTooLow` before `run_dispatch_tco`
     is entered. Consensus also caps block gas at `2^63 - 1` (EIP-1985) and tx gas at `2^24` on
     Osaka (EIP-7825, `constants.rs:91`) / `u32::MAX` on Amsterdam (EIP-8037, `constants.rs:104`).

3. **37 fused superinstruction paths (`tco_dispatch.rs`):**
   Every lookahead fusion operates on Shanghai+ opcodes at runtime without rewriting bytecode, so
   jumping into a mid-sequence `JUMPDEST` is inherently safe, and `BYTECODE_PADDING = 33` trailing
   `STOP` bytes (`vendor/ethrex/crates/common/types/account.rs:139`) keep every lookahead read
   (`<= ip + 20`) in bounds at EOF. Key fused families verified:

   | Superinstruction family | Gas | Stack guard (`depth`) | Anchor (`tco_dispatch.rs`) |
   | --- | --- | --- | --- |
   | `PUSH1 0x80; PUSH1 0x40; MSTORE` (`60 80 60 40 52`) | `18` cold (`0->96B`) / `9` warm (`>=96B`) | `d <= 1022` (peak `+2`) | `:3223-3246,3323-3352` |
   | `PUSH1 1; PUSH1 1; PUSH1 k; SHL; SUB; AND` (6-op mask) | `18` | `sp_in_range(1, 3)` (`1 <= d <= 1021`) | `:3247-3268` |
   | `DUP1; PUSH4 imm; EQ; PUSH2 dest; JUMPI` (+`JUMPDEST`) | `22` (`+1` taken) | `1 <= d <= 1022` (peak `+2`) | `:3565-3667` |
   | `PUSH0; PUSH0; REVERT` / `PUSH0; REVERT` (`size == 0`) | `4` / `2` (checkpointed) | `d <= 1022` / `1 <= d <= 1023` | `:2782-2791,2932-2939` |
   | `PUSH0; CALLDATALOAD` (+`PUSH1 0xE0; SHR`) | `5` / `11` (`cd_len == 0 \|\| >= 4`) | `d <= 1023` / `d <= 1022` | `:2879-2929` |
   | `CALLDATALOAD; PUSH1 0xE0; SHR` | `9` (`rem == 0 \|\| rem >= 4`) | `1 <= d <= 1023` | `:1787-1823` |
   | `EQ`/`LT`/`GT` + `[ISZERO;]` `PUSH1/2; JUMPI` | `16` / `19` (`+1` taken) | `d >= 2` (net `-1` before push) | `:169-302` |
   | `ISZERO; PUSH1/2; JUMPI` / `POP; POP; JUMP` | `16` / `12` (`+1` taken) | `d >= 1` / `d >= 3` | `:1383-1431,2077-2114` |
   | `SWAP1; POP[; JUMP]` / `SWAP1; JUMP` / `DUP2; SWAP1` | `5`/`13`/`11`/`6` (`$on_commit` on jump) | `d >= 2` / `d >= 2` / `2 <= d <= 1023` | `:3702-3724,3748-3832` |
   | `PUSH0/1` + `MLOAD`/`MSTORE`/`ALU`/`JUMP`/`JUMPI`/`DUP` | Exact sum (checkpointed on `MSTORE`/jump) | Peak `<= 1024` checked | `:2780-3313` |

4. **Zero-bailout fast paths (`EXP`, `LOG0..4`, account queries, `KECCAK256`, `SLOAD`/`SSTORE`, `TLOAD`/`TSTORE`):**
   - `op_exp` (`:1293-1318`): charges `10 + 50 * ((exp.bits() + 7) >> 3)`, matching
     `vendor/EIPs/EIPS/eip-160.md:20` (*"10 + 50 per byte in the exponent"*, active on all
     Shanghai+ forks), and checkpoints `gas_rem >= cost` before `wrapping_pow`.
   - `op_log<0..=4>` (`:4644-4727`): requires `!is_static && !tracer.active`, checks
     `sp_bytes <= -((2 + N) * 32)`, ignores offset when `len == 0`, requires
     `off, len <= u32::MAX && off + len <= mem.len()`, and checkpoints `gas_rem >= 375 + 375*N + 8*len`
     before `substate.add_log` (rolled back identically on revert).
   - `op_selfbalance` (`:1833-1867`) & `op_warm_account_query` (`:1869-1976`): gated by
     `!tco_cache.has_account_observers`, where
     `has_account_observers = db.bal_recorder.is_some() || db.tx_reads.is_some() || db.accessed_accounts.is_some()`
     (`vm.rs:1150-1151`), so BAL-active or witness runs unconditionally bail to canonical handlers.
     `EXTCODESIZE` charges `tco_cache.warm_extcodesize_cost = gas_cost::extcodesize(false, fork)`
     (`:5015`, `gas_cost.rs:872-889`), adding `WARM_ADDRESS_ACCESS_COST` (`100`) on Amsterdam for a
     `200` warm total — matching `vendor/EIPs/EIPS/eip-8038.md:127` (*"Besides the current access
     costs, `EXTCODESIZE` and `EXTCODECOPY` are charged an additional `WARM_ACCESS`"*).
     `EXTCODEHASH` checks `info.is_empty()` (`:1930`, matching `account.rs:532-534` and
     `types/account.rs:1133-1135`) and pushes `0` on EIP-161 empty accounts per
     `vendor/EIPs/EIPS/eip-1052.md:28` (*"In case the account does not exist or is empty (as defined
     by EIP-161) `0` is pushed to the stack"*).
   - `op_keccak256` (`:3954-4031`) & `hash_memo::keccak64`
     (`vendor/ethrex/crates/vm/levm/src/hash_memo.rs:152-207`): gated by `is_native_keccak`; the
     256-entry direct-mapped TLS cache verifies both non-zero `tag = mix(input) | 1` and exact
     64-byte equality `entry.input == *input`, preventing collisions and zero-slot aliasing.
   - `op_sload` (`:4034-4148`) & `op_sstore` (`:4151-4429`): `op_sload` reads fork-parameterized
     `cold_sload_cost = gas_cost::cold_storage_access_cost(fork)` (`:5020`, `gas_cost.rs:274-280`,
     `2100` through Amsterdam per `eip-8038.md:46`) and records `bal_recorder.record_storage_read`
     (`:4089-4091`). `op_sstore` explicitly gates `fork < Fork::Amsterdam` (`:4409`) so Amsterdam
     EIP-8037/8038 state-gas `SSTORE` bails to canonical handlers; pre-Amsterdam implements all 11
     EIP-2200/3529 gas/refund transitions and records BAL reads/writes (`:4317-4335`).
     `op_tload`/`op_tstore` (`:4433-4620`) mirror `TransientStorage`'s 8-entry inline cache with
     `transient_journal_epoch` deduplication and bail to `op_tstore_slow` on checkpointed/overflow
     writes.

5. **`[MaybeUninit<U256>; 1024]` stack, zero-loop `op_push::<3..=32>`, and cached pointers:**
   - `AlignedStackValues([MaybeUninit<U256>; 1024])` (`call_frame.rs:27-28`) grows downward
     (`sp_bytes = (offset - 1024) * 32`); uninitialized slots are written only via
     `MaybeUninit::write` / `store_u64_uninit`, never read before write.
   - Zero-loop `op_push::<3..=32>` (`:3440-3543`) decodes immediates via overlapping unaligned
     big-endian `u64` loads with exact bit-shifts; `BYTECODE_PADDING = 33` keeps all reads in
     bounds and zero-padded at EOF.
   - All 4 in-chain `mem.resize_prerounded(...)` sites (`:2169,2244,2326,3336`) immediately call
     `refresh_shared_calldata_ptr(vm, mem.cached_base)` (`:706-714`) to repair
     `CallData::CallerMemory` pointers on backing `Vec<u8>` reallocation. The outer driver loop
     refreshes `cached_base`, `calldata_ptr`, `jumpdests_ptr` (clamped by `max_jd_bytes` at
     `:5008-5018`), and `db_ptr` before every chain entry, and `TcoChainCleanupGuard::drop`
     (`:5027-5034`) wipes all raw pointers on every exit or unwind.

### nethermind

`nethermind` uses a C# `delegate*` function-pointer tail-call dispatcher
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.Dispatch.cs:23-27,96-100`) with
**eager unsigned `ulong` gas consumption** via `EthereumGasPolicy.TryConsume`
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:110,146-151`). On
canonical mainnet execution it performs narrow jump-target peepholes (`FusedPush2HaltGas` at
`VirtualMachine.Dispatch.cs:90-93` attributing partial halt gas) and `EXTCODESIZE+ISZERO`, while
its 64K paired-opcode table (`PairHandlers` at
`vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.FusedPairs.zkevm.cs:87`) is
compiled only for zkEVM builds. `PUSH0` is fork-gated via `spec.IncludePush0Instruction`
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.OpcodeHandlers.cs:274`),
`InstructionExtCodeHash` returns `0` on empty accounts
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:634-662`),
and EIP-8038 adds the extra warm access cost to `EXTCODESIZE`
(`vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:368-390`).

## Cross-reference table

| Surface | geth | besu | erigon | evm2 (`reth`) | ethrex (`tco_dispatch`) | nethermind | Consensus match? |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Dispatch architecture | Generated switch (`execUntraced`) | Bytecode switch (`runToHaltV2Untraced`) | Generated switch (`run`) | Rust tail-call (`dispatch/tco.rs`) | Rust tail-call (`become` + `preserve-none`) | C# `delegate*` tail-call | Yes |
| Gas representation & check | Eager `uint64` (`GasBudget`) | Eager signed `long` | Eager `uint64` (`gasLeft`) | Eager `u64` (`RemainingGas::spend`) | Deferred `i64`; checked at every side effect/jump/exit | Eager `ulong` (`EthereumGasPolicy`) | Yes |
| `initial_gas > i64::MAX` | Capped (`MaxGasLimit = 2^63-1`) | Signed `long` cap | `uint64` + block cap | `u64` + EIP-1985/7825/8037 cap | Rejected in `add_intrinsic_gas` before TCO (`i64` < 0) | `long` tx gas + block cap | Yes |
| Multi-op superinstructions | None | None | `JUMP`/`JUMPI`+`JUMPDEST` | None (interpreter) | 37 runtime lookahead fusions (Shanghai+ only) | `PUSH2`+jump, `EXTCODESIZE+ISZERO` (64K zkEVM-only) | Yes |
| `PUSH0` pre-Shanghai gate | `rules.IsShanghai` | `enableShanghai` | `jt[PUSH0].constantGas != 0` | Fork jump table | TCO entered only for `fork >= Fork::Shanghai` | `spec.IncludePush0Instruction` | Yes |
| `EXTCODESIZE` warm (Amsterdam) | `200` (`gasExtCodeSize8038`) | `200` (`AmsterdamGasCalculator`) | `200` (`ExtCodeWarmAccessGasEIP8038`) | `200` (`version/mod.rs:854`) | `200` (`warm_extcodesize_cost`, BAL bails cold) | `200` (`Eip8038.IsActive`) | Yes |
| `EXTCODEHASH` EIP-161 empty | `0` (`instructions.go:391`) | `0` (`ExtCodeHashOperation:66`) | `0` (`instructions.go:731`) | `0` (`env.rs:121`) | `0` (`info.is_empty()` at `:1930`) | `0` (`EvmInstructions.Environment.cs:634`) | Yes |
| Bytecode padding & stack | Explicit bounds / `Stack` | Explicit bounds / `ArrayStack` | Explicit bounds / `Stack` | 33-byte `STOP` / `[MaybeUninit; 1024]` | 33-byte `STOP` / `[MaybeUninit; 1024]` | Padded code / ref `EvmStack` | Yes |

## Empirical tests

### Verification probe (`items/197/probe/check_ethrex_tco.py`)

We wrote and ran a pure-Python verification probe (`items/197/probe/check_ethrex_tco.py`) that
verifies 58 source-level invariants across all six client trees, exhaustively checks `sp_in_range`
across all stack depths and extremes (`5,145` cases), exhaustively checks zero-loop
`op_push::<3..=32>` against canonical big-endian padding (`555` cases), differentially simulates
ethrex TCO's deferred `i64` gas and all 37 fused superinstructions against a step-by-step
canonical EVM model across tight gas boundaries, stack depths `0..=1024`, EOF truncations, partial
calldata (`0..=36` B), invalid jumpdests, and all `k ∈ 0..=255` (`3,170` executions), and verifies
`EXP`, 14-case `SSTORE` gas/refunds, `keccak64` memo collision/zero-input safety, and straight-line
`i64` debt bounds (`275` assertions).

Exact command and output:

```text
$ python3 items/197/probe/check_ethrex_tco.py
[PASS] Source invariants & 6-client anchors verified (58 assertions)
[PASS] sp_in_range exhaustive proof across all depths & extremes (5145 cases)
[PASS] Zero-loop op_push::<3..=32> exact & EOF-truncated parity (555 cases)
[PASS] Differential superinstruction & deferred-gas suite (3170 executions, 0 divergences)
[PASS] Fast-path EXP, SSTORE (14 cases), keccak64 memo, and i64 debt bounds (275 assertions)

ALL CHECKS PASSED (9203 total verifications, 0 divergences found)
```

### Fuzzing vectors (differential execution queue)

#### F1 — Deferred `i64` gas crossing zero mid-superinstruction before observable exits
- **Pre-state**: Prague/Osaka fork. Contract `C1` deployed with bytecode `5F 5F FD`
  (`PUSH0; PUSH0; REVERT`) and `C2` with `60 80 60 40 52 5A 5F 52 60 20 5F F3` (prologue + `GAS` +
  return). EOA `A` holds 1 ETH.
- **Trigger**: Call `C1` with execution gas stipends `{0, 1, 2, 3, 4, 5}` (tx gas =
  `21000 + stipend`); call `C2` with execution gas stipends `{17, 18, 19, 20, 29, 30}`.
- **Per-client expected outcome**: On `C1`, all six clients halt with `OutOfGas` (burning full
  stipend) for stipends `0..=3` and cleanly `REVERT` returning `0` unused gas at stipend `4` and
  `1` unused gas at stipend `5`. On `C2`, all six clients `OutOfGas` at stipend `17` (before
  writing `0x80` to memory), pass the prologue at `18` (`op_prologue_mstore80_grow` checkpoints
  `>= 18`), and return identical `GAS` words when stipend covers the full sequence.
- **Divergence claim**: None expected; verifies `ethrex` deferred `gas_rem < 0` checkpoints on
  `REVERT`, prologue memory grow, `GAS`, and `RETURN` match eager clients' state and receipt roots.

#### F2 — Pre-Shanghai `PUSH0` fork-gating & fusion non-activation
- **Pre-state**: Paris (pre-Shanghai) fork vs Shanghai fork. Contract `C` has bytecode `5F 5F FD`
  (`PUSH0; PUSH0; REVERT`) and `5F 35 60 E0 1C 00` (`PUSH0; CALLDATALOAD; PUSH1 0xE0; SHR; STOP`).
- **Trigger**: Execute tx calling `C` with `calldata = 0xa9059cbb` and gas `50_000` under Paris,
  then under Shanghai.
- **Per-client expected outcome**: Under Paris, all six clients reject `0x5F` as `InvalidOpcode`
  (burning all execution gas, receipt `status = 0`); `ethrex` bypasses `run_dispatch_tco` via
  `fork >= Fork::Shanghai` (`vm.rs:4295`). Under Shanghai, all six clients cleanly `REVERT`
  (returning unused gas) or `STOP` with selector `0xa9059cbb`.
- **Divergence claim**: None expected; confirms no `PUSH0` superinstruction leaks pre-Shanghai in
  `ethrex`.

#### F3 — Peak stack depth (`1021..=1024`), 6-op bitmask, selector dispatch, and EOF truncation
- **Pre-state**: Osaka fork. Three contracts: `C_mask` pushes 1021 or 1022 ones then executes
  `60 01 60 01 60 A0 1B 03 16 00` (`PUSH1 1; PUSH1 1; PUSH1 160; SHL; SUB; AND; STOP`); `C_sel`
  pushes 1022 or 1023 items then executes `80 63 A9 05 9C BB 14 61 04 10 57 00`
  (`DUP1; PUSH4; EQ; PUSH2; JUMPI`); `C_eof` ends mid-immediate with `7F AA BB CC` (`PUSH32`
  truncated to 3 bytes).
- **Trigger**: Call each contract with gas `100_000`.
- **Per-client expected outcome**: All six clients succeed on `C_mask` at depth `1021` (peak
  `1024`) and halt with `StackOverflow` at depth `1022` (peak `1025`); succeed on `C_sel` at depth
  `1022` and halt with `StackOverflow` at `1023`; zero-pad `C_eof`'s `PUSH32` to `0xaabbcc00..00`
  and execute implicit `STOP`.
- **Divergence claim**: None expected; verifies `sp_in_range` peak-growth guards and 33-byte
  `BYTECODE_PADDING` zero-loop `PUSH` parity across all six clients.

#### F4 — Zero-bailout `EXP`, `LOG0..4` static-call/rollback, and `KECCAK256` 64-byte memo
- **Pre-state**: Osaka fork. Caller `C_caller` invokes `C_log` (`60 20 5F A1 00`) via
  `STATICCALL`, then via `CALL` inside a reverting subcall. `C_hash` hashes two distinct 64-byte
  preimages whose `hash_memo::mix(input) & 0xFF` collide plus `0x00 * 64` first (testing non-zero
  `tag | 1`), and executes `EXP(0, 0)`, `EXP(2, 256)`, and `EXP(3, 2^256 - 1)`.
- **Trigger**: Call `C_caller` and `C_hash` with gas `500_000`.
- **Per-client expected outcome**: All six clients halt `STATICCALL` with `WriteInStaticContext`,
  discard logs from the reverting `CALL` (empty `logsBloom`/receipt logs), return exact Keccak-256
  digests without memo aliasing (including for all-zero 64-byte input), and return `1`, `0`, and
  `3^(2^256-1) mod 2^256` with identical EIP-160 gas (`10`, `110`, `1610`).
- **Divergence claim**: None expected; validates `op_log` static/rollback safety, `op_exp` EIP-160
  cost, and `keccak64` memo exact-match semantics.

#### F5 — Amsterdam EIP-8038 warm `EXTCODESIZE` (`200` gas), `EXTCODEHASH` EIP-161 empty, and BAL
- **Pre-state**: Amsterdam fork with EIP-7928 BAL enabled. Pre-warmed target `T_code` (10 bytes
  code), pre-warmed EIP-161 empty account `T_empty` (nonce `0`, balance `0`, `EMPTY_KECCAK_HASH`),
  and pre-warmed EOA `T_eoa` (nonce `1`, balance `0`, empty code). Contract `C` executes
  `EXTCODESIZE(T_code)`, `EXTCODEHASH(T_empty)`, and `EXTCODEHASH(T_eoa)`, measuring `GAS`
  before/after each.
- **Trigger**: Call `C` with an EIP-2930 access list pre-warming `[T_code, T_empty, T_eoa]` and
  gas `100_000`.
- **Per-client expected outcome**: All six clients charge `200` gas for warm `EXTCODESIZE(T_code)`
  (EIP-8038), return `0` for `EXTCODEHASH(T_empty)` and
  `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470` for `EXTCODEHASH(T_eoa)`, and
  record all three addresses in the block access list (`ethrex` bails out of
  `op_warm_account_query` whenever `has_account_observers` is true).
- **Divergence claim**: None expected; confirms Amsterdam EIP-8038 pricing, EIP-161 empty
  handling, and EIP-7928 BAL completeness.

#### F6 — Shared `CallData::CallerMemory` pointer refresh on reallocation & `initial_gas > i64::MAX`
- **Pre-state**: Osaka fork. Parent `P` writes `0xdeadbeef` at memory `[0..32]` and `CALL`s child
  `C` passing calldata `[0..32]` (creating `CallData::CallerMemory` backed by the shared `Memory`
  buffer in `ethrex`). Child `C` triggers memory growth via `MSTORE(0x10000, 1)` (forcing backing
  `Vec<u8>` reallocation) and immediately executes `PUSH0; CALLDATALOAD` and
  `CALLDATACOPY(0, 0, 32)` inside the same TCO chain. Separately, construct a synthetic tx with
  `gas_limit = 2^63` (`0x8000_0000_0000_0000`).
- **Trigger**: Execute `P` with gas `500_000`; submit the `2^63` tx at tx-validation boundary.
- **Per-client expected outcome**: In `P -> C`, all six clients read `0xdeadbeef...` after child
  memory reallocation (in `ethrex`, `op_mstore_grow` invokes `refresh_shared_calldata_ptr`
  immediately after `resize_prerounded`). For `gas_limit = 2^63`, all six clients reject the
  transaction prior to EVM execution (block/tx gas cap and `ethrex` `IntrinsicGasTooLow`).
- **Divergence claim**: None expected; verifies shared-buffer pointer provenance refresh and
  `i64::MAX` gas containment.

## Conclusion

Source-code review across all six execution clients and `9,203` automated probe checks found **no
consensus divergence** (`impact: none`) in `ethrex`'s default-enabled `nightly-tco` interpreter
(`tco_dispatch.rs`). Its deferred signed `i64` gas model checkpoints before every observable side
effect, jump, and exit; its 37 fused superinstructions preserve exact stack-depth, operand-order,
fork-gating, and EOF-padding semantics; its zero-bailout fast paths respect Amsterdam EIP-8038
costs, EIP-161 emptiness, static-call restrictions, and EIP-7928 BAL recording; and every in-chain
memory resize or frame boundary refreshes or clears all cached raw pointers. Differential execution
of vectors `F1–F6` against the six client binaries remains queued to advance this item from
`source-code-reviewed` to `fuzzed`.
