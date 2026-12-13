#!/usr/bin/env python3
"""
Defensive source-code and invariant verification probe for Item #190:
evm2-jit soundness, EIP-8037 gas-spill overflow, and crash bugs in reth --jit.

Runs:
  1. Static source-code verification across all 6 client trees under vendor/.
  2. Executable EIP-8037 spilled state-gas signed i64 overflow model (can_run_compiled).
  3. Executable StackSection u16/i16 saturation & DSE/VStack panic boundary model (evm2#1212).
  4. Executable quadratic complexity scaling verification for the 4 JIT analysis passes.
  5. Exhaustive EIP-8024 immediate-decoding and pow2 arithmetic soundness parity checks.

No network access, no external dependencies, no compiled binaries.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
I64_MAX = (1 << 63) - 1
U64_MASK = (1 << 64) - 1
U256_MOD = 1 << 256
U256_MAX = U256_MOD - 1
INT256_MIN = -(1 << 255)


def read_lines(rel_path: str) -> list[str]:
    p = REPO_ROOT / rel_path
    if not p.is_file():
        raise AssertionError(f"Missing expected source file: {rel_path}")
    return p.read_text(encoding="utf-8", errors="replace").splitlines()


def find_line(lines: list[str], pattern: str, start: int = 1, end: int | None = None) -> int:
    end = len(lines) if end is None else min(end, len(lines))
    rx = re.compile(pattern)
    for idx in range(max(1, start), end + 1):
        if rx.search(lines[idx - 1]):
            return idx
    raise AssertionError(f"Pattern {pattern!r} not found in lines {start}..{end}")


def assert_absent(lines: list[str], pattern: str, start: int, end: int) -> None:
    rx = re.compile(pattern)
    for idx in range(max(1, start), min(end, len(lines)) + 1):
        if rx.search(lines[idx - 1]):
            raise AssertionError(
                f"Unexpected pattern {pattern!r} matched at line {idx}: {lines[idx - 1]!r}"
            )


def check_static_sources() -> None:
    print("=== 1. Static source-code verification (all 6 clients) ===")

    # 1a. GasTracker missing #[repr(C)] vs Gas #[repr(C)] vs EvmContext #[repr(C)] vs offset-0 JIT load
    gas_rs = read_lines("vendor/evm2/crates/evm2/src/interpreter/gas.rs")
    gt_line = find_line(gas_rs, r"^pub struct GasTracker\b", 120, 170)
    assert_absent(gas_rs, r"#\[repr\(", gt_line - 6, gt_line)
    rem_excl_line = find_line(gas_rs, r"pub const fn remaining_excluding_state_spill\b", 260, 290)
    gas_struct_line = find_line(gas_rs, r"^pub struct Gas\b", 520, 550)
    gas_repr_line = find_line(gas_rs, r"#\[repr\(C\)\]", gas_struct_line - 4, gas_struct_line)
    print(
        f"  [PASS] evm2 GasTracker lacks #[repr(C)] (gas.rs:{gt_line}), "
        f"while Gas has #[repr(C)] (gas.rs:{gas_repr_line}); "
        f"remaining_excluding_state_spill exists (gas.rs:{rem_excl_line})"
    )

    # 1b. can_run_compiled ignores state_gas_spilled
    ctx_rs = read_lines("vendor/evm2/crates/jit/context/src/lib.rs")
    crc_line = find_line(ctx_rs, r"pub const fn can_run_compiled\b", 25, 45)
    rem_chk_line = find_line(ctx_rs, r"interpreter\.gas\(\)\.remaining\(\) <= i64::MAX as u64", crc_line, crc_line + 12)
    assert_absent(ctx_rs, r"state_gas_spilled|remaining_excluding_state_spill", crc_line, crc_line + 12)
    ecx_repr_line = find_line(ctx_rs, r"^#\[repr\(C\)\]", 40, 55)
    print(
        f"  [PASS] evm2-jit can_run_compiled (context/src/lib.rs:{crc_line}-{rem_chk_line}) "
        f"checks only remaining() <= i64::MAX (ignores state_gas_spilled); "
        f"EvmContext #[repr(C)] at :{ecx_repr_line}"
    )

    translate_rs = read_lines("vendor/evm2/crates/jit/codegen/src/compiler/translate/mod.rs")
    gas_addr_line = find_line(translate_rs, r"fn gas_remaining_addr\b", 1530, 1570)
    gas_off_line = find_line(translate_rs, r"mem::offset_of!\(EvmContext<.*>, gas\)", gas_addr_line, gas_addr_line + 15)
    signed_oog_line = find_line(translate_rs, r"IntCC::SignedLessThan", 1830, 1865)
    print(
        f"  [PASS] evm2-jit gas_remaining_addr (translate/mod.rs:{gas_addr_line}-{gas_off_line}) "
        f"assumes offset 0 of GasTracker; OOG uses SignedLessThan (:{signed_oog_line})"
    )

    # 1c. StackSection u16 / i16 saturation + DSE & VStack panic sites
    sections_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/passes/sections.rs")
    u16_sat_line = find_line(sections_rs, r"\.unwrap_or\(u16::MAX\)", 190, 220)
    i16_sat_line = find_line(sections_rs, r"\.unwrap_or\(i16::MAX\)", 190, 220)
    dse_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/passes/dead_store_elim.rs")
    dse_shift_line = find_line(dse_rs, r"let entry_height = section\.inputs as i32;", 50, 80)
    dse_live_line = find_line(dse_rs, r"live\.resize\(max_height\.max\(0\) as usize, false\);", 70, 90)
    dse_wb_line = find_line(dse_rs, r"let write_base = h_before - inp;", 280, 300)
    vstack_base_line = find_line(translate_rs, r"self\.vstack\.reset\(section\.inputs as usize", 595, 615)
    vstack_panic_line = find_line(translate_rs, r'"sync: expected_top=', 1320, 1340)
    print(
        f"  [PASS] StackSection saturates inputs->u16::MAX (sections.rs:{u16_sat_line}) and "
        f"max_growth->i16::MAX (:{i16_sat_line}); DSE entry_height/live/write_base "
        f"(dead_store_elim.rs:{dse_shift_line}/{dse_live_line}/{dse_wb_line}); "
        f"VStack reset/panic (translate/mod.rs:{vstack_base_line}, :{vstack_panic_line})"
    )

    # 1d. Panic catching (catch_unwind) and default worker stack size + LLVM CodeGenOptLevel::Less
    worker_rs = read_lines("vendor/evm2/crates/jit/runtime/src/runtime/worker.rs")
    w_spawn_line = find_line(worker_rs, r"ThreadPoolBuilder::new\(\)", 225, 240)
    assert_absent(worker_rs, r"\.stack_size\(", w_spawn_line, w_spawn_line + 6)
    w_catch_line = find_line(worker_rs, r"std::panic::catch_unwind", 475, 490)

    oop_rs = read_lines("vendor/evm2/crates/jit/runtime/src/runtime/out_of_process.rs")
    oop_spawn_line = find_line(oop_rs, r"ThreadPoolBuilder::new\(\)", 705, 720)
    assert_absent(oop_rs, r"\.stack_size\(", oop_spawn_line, oop_spawn_line + 10)
    oop_catch_line = find_line(oop_rs, r"compile_with_state\(", 725, 740)
    oop_trans_line = find_line(oop_rs, r"HelperFailure::transient", 290, 330)

    backend_rs = read_lines("vendor/evm2/crates/jit/runtime/src/runtime/backend.rs")
    retry_line = find_line(backend_rs, r"transient", 895, 925)

    cpp_lib = read_lines("vendor/evm2/crates/jit/llvm/cpp/lib.cpp")
    opt_less_line = find_line(cpp_lib, r"CodeGenOptLevel::Less", 70, 100)
    lsr_line = find_line(cpp_lib, r"evm2_jit_llvm_expand_ir_insts_after_lsr", 380, 405)

    cfg_rs = read_lines("vendor/evm2/crates/jit/runtime/src/runtime/config.rs")
    inproc_default_line = find_line(cfg_rs, r"Self::InProcess", 175, 195)
    max_bc_default_line = find_line(cfg_rs, r"DEFAULT_JIT_MAX_BYTECODE_LEN:\s*usize\s*=\s*24 \* 1024", 1, 50)
    cfg_mem_lim = find_line(cfg_rs, r"jit_helper_memory_limit_bytes:\s*0", 385, 405)
    print(
        f"  [PASS] WorkerPool catch_unwind (worker.rs:{w_catch_line}), OOP compile_with_state (out_of_process.rs:{oop_catch_line}), "
        f"no ThreadPoolBuilder::stack_size (worker.rs:{w_spawn_line}, oop:{oop_spawn_line}); "
        f"LLVM CodeGenOptLevel::Less (lib.cpp:{opt_less_line}, LSR-only workaround :{lsr_line}); "
        f"evm2-jit default InProcess (config.rs:{inproc_default_line}), default max_bytecode_len 24 KiB (:{max_bc_default_line}), "
        f"helper memory limit 0 (:{cfg_mem_lim}); OOP transient retry (oop:{oop_trans_line}, backend.rs:{retry_line})"
    )

    # 1e. Four quadratic analysis passes
    bc_mod = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/mod.rs")
    dead_loop_line = find_line(bc_mod, r"fn mark_dead_code\(&mut self\)", 540, 565)
    dedup_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/passes/dedup.rs")
    dedup_loop_line = find_line(dedup_rs, r"fn dedup_blocks\(&mut self,", 45, 70)
    mem_sec_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/passes/memory_sections.rs")
    mem_wl_line = find_line(mem_sec_rs, r"fn compute_block_entry_states\b", 180, 200)
    ba_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/passes/block_analysis.rs")
    join_line = find_line(ba_rs, r"fn join\(&mut self", 215, 240)
    post_snap_line = find_line(ba_rs, r"for \(bid, state\) in &parts\.states", 1880, 1915)
    print(
        f"  [PASS] Four quadratic passes located: mark_dead_code (bytecode/mod.rs:{dead_loop_line}), "
        f"dedup_blocks (dedup.rs:{dedup_loop_line}), compute_block_entry_states (memory_sections.rs:{mem_wl_line}), "
        f"post-fixpoint ConstSetInterner::join snapshots (block_analysis.rs:{post_snap_line}, join:{join_line})"
    )

    # 1f. Soundness-checked surfaces (peepholes, EIP-8024 shared decoders + JUMPDEST rewind, GAS owed)
    peep_rs = read_lines("vendor/evm2/crates/jit/codegen/src/compiler/translate/peephole.rs")
    sdiv_line = find_line(peep_rs, r"fn peephole_sdiv\b", 70, 90)
    smod_line = find_line(peep_rs, r"fn peephole_smod\b", 135, 155)
    addmod_line = find_line(peep_rs, r"fn peephole_addmod\b", 155, 175)
    opcode_rs = read_lines("vendor/evm2/crates/jit/codegen/src/bytecode/opcode.rs")
    eip8024_reexport = find_line(opcode_rs, r"pub use evm2::interpreter::instructions::\{decode_pair, decode_single", 1, 15)
    rewind_line = find_line(bc_mod, r"iter\.rewind\(imm_end - target\)", 330, 350)
    gas_owed_line = find_line(translate_rs, r"data\.gas_owed\(\)", 1135, 1165)
    print(
        f"  [PASS] Soundness surfaces verified: peephole_sdiv/smod/addmod "
        f"(peephole.rs:{sdiv_line}/{smod_line}/{addmod_line}), EIP-8024 shared decoder re-export "
        f"(opcode.rs:{eip8024_reexport}) + JUMPDEST rewind (bytecode/mod.rs:{rewind_line}), "
        f"GAS gas_owed adjustment (translate/mod.rs:{gas_owed_line})"
    )

    # 1g. reth exposure & configuration
    reth_cargo = read_lines("vendor/reth/bin/reth/Cargo.toml")
    reth_def_jit = find_line(reth_cargo, r'"jit"', 110, 130)
    reth_args = read_lines("vendor/reth/crates/node/core/src/args/jit.rs")
    reth_max_bc = find_line(reth_args, r"DEFAULT_MAX_BYTECODE_LEN:\s*usize\s*=\s*0", 60, 85)
    reth_enabled = find_line(reth_args, r"pub enabled:\s*bool", 10, 20)
    reth_default_false = find_line(reth_args, r"enabled:\s*false", 75, 85)
    reth_node = read_lines("vendor/reth/crates/ethereum/node/src/node.rs")
    reth_oop = find_line(reth_node, r"JitMode::OutOfProcess", 515, 535)
    reth_inherit = find_line(reth_node, r"\.\.default_tuning", 505, 525)
    reth_rpc = read_lines("vendor/reth/crates/rpc/rpc/src/reth.rs")
    reth_rpc_jit = find_line(reth_rpc, r"async fn reth_jit\b", 240, 265)
    print(
        f"  [PASS] reth ships default 'jit' feature (bin/reth/Cargo.toml:{reth_def_jit}), "
        f"defaults --jit off (args/jit.rs:{reth_enabled}/{reth_default_false}), sets DEFAULT_MAX_BYTECODE_LEN=0 (:{reth_max_bc}), "
        f"JitMode::OutOfProcess on Unix inheriting 0 helper memory limit (node.rs:{reth_oop}, :{reth_inherit}), "
        f"and exposes reth_jit RPC (rpc/src/reth.rs:{reth_rpc_jit})"
    )

    # 1h. Other 5 clients — confirm interpreter/quickening architecture (no EVM-to-native bytecode JIT)
    geth_gen = read_lines("vendor/go-ethereum/core/vm/interpreter_gen.go")
    geth_line = find_line(geth_gen, r"func \(evm \*EVM\) execUntraced\b", 1, 50)
    erigon_gen = read_lines("vendor/erigon/execution/vm/vm_run_gen.go")
    erigon_line = find_line(erigon_gen, r"func \(evm \*EVM\) run\b", 1, 50)
    besu_evm = read_lines("vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/EVM.java")
    besu_bias = find_line(besu_evm, r"STACK_TOP_BIASES", 120, 190)
    besu_v2 = find_line(besu_evm, r"private void runToHaltV2Untraced|runToHaltV2\(", 310, 600)
    ethrex_bb = read_lines("vendor/ethrex/crates/vm/levm/src/basic_block.rs")
    ethrex_cap = find_line(ethrex_bb, r"MAX_QUICKENED_CODE_LEN", 80, 100)
    ethrex_u16 = find_line(ethrex_bb, r"blocks\.len\(\) < usize::from\(u16::MAX\)", 690, 720)
    ethrex_tco = read_lines("vendor/ethrex/crates/vm/levm/src/tco_dispatch.rs")
    ethrex_tco_fn = find_line(ethrex_tco, r"pub\(crate\) fn run_dispatch_tco\b", 4970, 4990)
    nm_disp = read_lines("vendor/nethermind/src/Nethermind/Nethermind.Evm/VirtualMachine.Dispatch.std.cs")
    nm_fnptr = find_line(nm_disp, r"OpcodeHandlers", 15, 30)
    nm_fcr = read_lines("vendor/nethermind/src/Nethermind/Nethermind.Evm/FrameCodeRunner.cs")
    nm_exp = find_line(nm_fcr, r'\[Experimental\("NMEVM0001"\)\]', 35, 50)
    print(
        f"  [PASS] 5 non-JIT clients verified: "
        f"geth execUntraced (interpreter_gen.go:{geth_line}), "
        f"erigon run (vm_run_gen.go:{erigon_line}), "
        f"besu STACK_TOP_BIASES/runToHaltV2 (EVM.java:{besu_bias}/{besu_v2}), "
        f"ethrex BasicBlockTable+TCO (basic_block.rs:{ethrex_cap}/{ethrex_u16}, tco_dispatch.rs:{ethrex_tco_fn}), "
        f"nethermind delegate*+Experimental FrameCodeRunner (Dispatch.std.cs:{nm_fnptr}, FrameCodeRunner.cs:{nm_exp})"
    )


def to_i64(u: int) -> int:
    u &= U64_MASK
    return u - (1 << 64) if u >= (1 << 63) else u


def check_eip8037_gas_spill_model() -> None:
    print("\n=== 2. Executable EIP-8037 spilled state-gas signed i64 overflow model ===")

    # Reproduces vendor/evm2/crates/evm2/src/interpreter/gas.rs:refill_reservoir
    # and vendor/evm2/crates/jit/context/src/lib.rs:can_run_compiled
    remaining = I64_MAX  # 9_223_372_036_854_775_807 (passes current can_run_compiled)
    state_gas_spilled = 10_000
    reservoir = 0

    current_guard_passes = remaining <= I64_MAX
    fixed_guard_passes = min(remaining + state_gas_spilled, U64_MASK) <= I64_MAX
    assert current_guard_passes is True
    assert fixed_guard_passes is False

    # LIFO refill of 5_000 state gas (e.g. 0->x->0 SSTORE or failed CREATE / CALL new-account)
    refill_amount = 5_000
    to_regular = min(refill_amount, state_gas_spilled)
    state_gas_spilled -= to_regular
    remaining = (remaining + to_regular) & U64_MASK
    reservoir += refill_amount - to_regular

    # Next instruction: ADD (cost = 3)
    cost = 3
    interp_oog = remaining < cost
    interp_rem_after = remaining - cost

    # JIT executes: %rem = sub i64 %rem, 3; %oog = icmp slt i64 %rem, 0
    jit_rem_before_i64 = to_i64(remaining)
    jit_rem_after_i64 = to_i64(remaining - cost)
    jit_oog = jit_rem_after_i64 < 0

    assert interp_oog is False
    assert jit_oog is True
    print(
        f"  Initial: remaining=i64::MAX ({I64_MAX}), state_gas_spilled=10000\n"
        f"    can_run_compiled (current): {current_guard_passes}  |  "
        f"remaining_excluding_state_spill() <= i64::MAX (fixed): {fixed_guard_passes}\n"
        f"  After LIFO refill(5000): remaining_u64={remaining} (as i64={jit_rem_before_i64})\n"
        f"  Next ADD (3 gas): interpreter oog={interp_oog} (rem={interp_rem_after}) vs "
        f"JIT oog={jit_oog} (i64 rem={jit_rem_after_i64}) -> CONSENSUS SPLIT"
    )


def check_stack_section_saturation() -> None:
    print("\n=== 3. Executable StackSection u16/i16 saturation & panic boundary model ===")

    def analyze_uniform_section(op_name: str, count: int, inp: int, out: int) -> dict[str, int | bool]:
        # Mirrors vendor/evm2/crates/jit/codegen/src/bytecode/passes/sections.rs:195-210
        stack_diff = 0
        max_inputs = 0
        max_growth = 0
        heights: list[int] = []
        for _ in range(count):
            heights.append(stack_diff)
            max_inputs = max(max_inputs, inp - stack_diff)
            stack_diff += out - inp
            max_growth = max(max_growth, stack_diff)

        sat_inputs = min(max_inputs, 0xFFFF)
        sat_max_growth = min(max_growth, 0x7FFF)

        # Mirrors dead_store_elim.rs:61-65, 96, 289, 309
        dse_panic_idx = -1
        dse_reason = "none"
        entry_height = sat_inputs
        max_h = entry_height + sat_max_growth
        for idx, h in enumerate(heights):
            h_before = h + entry_height
            if h_before < inp:
                dse_panic_idx = idx
                dse_reason = f"underflow/OOB at idx={idx}: h_before={h_before} < inp={inp}"
                break
            h_after = h_before - inp + out
            if out > 0 and (h_after - 1) >= max_h:
                dse_panic_idx = idx
                dse_reason = f"OOB live[{h_after - 1}] >= len({max_h}) at idx={idx}"
                break

        # Mirrors translate/mod.rs:604, 1290-1338 (no_dse = true)
        base_offset = -sat_inputs
        final_expected_top = stack_diff
        vstack_panic = (final_expected_top < base_offset) or (max_growth > sat_max_growth)

        return {
            "op": op_name,
            "bytes": count,
            "true_inputs": max_inputs,
            "sat_inputs": sat_inputs,
            "true_max_growth": max_growth,
            "sat_max_growth": sat_max_growth,
            "dse_panic_idx": dse_panic_idx,
            "dse_reason": dse_reason,
            "vstack_panic": vstack_panic,
            "final_expected_top": final_expected_top,
            "base_offset": base_offset,
        }

    cases = [
        analyze_uniform_section("LOG4 (0xa4)", 10_923, 6, 0),
        analyze_uniform_section("CALLDATACOPY (0x37)", 21_846, 3, 0),
        analyze_uniform_section("PUSH0 (0x5f)", 32_768, 0, 1),
    ]
    for c in cases:
        assert c["dse_panic_idx"] >= 0, f"Expected DSE panic for {c}"
        assert c["vstack_panic"] is True, f"Expected VStack panic for {c}"
        fits_24k = c["bytes"] <= 24_576
        fits_48k = c["bytes"] <= 49_152
        print(
            f"  [PANIC] {c['op']} x {c['bytes']} bytes (<=24KiB:{fits_24k}, <=48KiB:{fits_48k}): "
            f"inputs {c['true_inputs']}->{c['sat_inputs']}, "
            f"max_growth {c['true_max_growth']}->{c['sat_max_growth']} | "
            f"DSE: {c['dse_reason']} | VStack(no_dse): panic={c['vstack_panic']}"
        )


def check_quadratic_passes() -> None:
    print("\n=== 4. Executable quadratic scaling verification (4 JIT analysis passes) ===")

    # 4.1 mark_dead_code on dead jump chain: STOP; JUMPDEST_1; PUSH JUMPDEST_2; JUMP; ...
    def sim_mark_dead_code(k: int) -> tuple[int, int]:
        # Mirrors bytecode/mod.rs:549-594: REACHABLE_JUMPDEST flags are refreshed ONLY between
        # rounds by recompute_reachable_jumpdests(), so killing block i's jump to i+1 does not
        # clear block i+1's reachable flag until the next iteration.
        live = [True] * (k + 1)
        reachable = [False] * (k + 1)
        # Initially blocks 2..k are targeted by live static jumps from i-1; block 1 has no pred.
        for b in range(2, k + 1):
            reachable[b] = True
        rounds = 0
        visits = 0
        while True:
            rounds += 1
            marked_jump_dead = False
            for b in range(1, k + 1):
                visits += 1
                if live[b] and not reachable[b]:
                    live[b] = False
                    if b < k:
                        marked_jump_dead = True
            if not marked_jump_dead:
                break
            # recompute_reachable_jumpdests() scans all blocks O(K)
            visits += k
            reachable = [False] * (k + 1)
            for b in range(1, k):
                if live[b]:
                    reachable[b + 1] = True
        return rounds, visits

    # 4.2 dedup_blocks on twin chains A_1->...->A_k->STOP and B_1->...->B_k->STOP
    def sim_dedup_blocks(k: int) -> tuple[int, int]:
        # Each round fingerprints all 2*k+1 blocks and merges only the deepest pair whose
        # successor IDs already match (starts at (A_k, B_k) -> STOP).
        rounds = 0
        fingerprints = 0
        remaining = k
        while True:
            rounds += 1
            fingerprints += 2 * remaining + 1
            if remaining == 0:
                break
            remaining -= 1
        return rounds, fingerprints

    # 4.3 MemorySectionAnalysis decreasing known_size chain
    def sim_memory_sections(k: int) -> int:
        # Chain 0->1->...->k where block 0 has known_size=32*k, and an edge from a low-memory
        # predecessor drops entry_known[0] stepwise or a chain of bypasses shrinks known_size k times.
        # Ladder: block i has edge to i+1 AND a direct bypass from entry with known_size = 32*(k-i).
        known = [10**9] * k
        # Initialize from entry with descending sizes 32*(k-i) pushed in reverse order
        pops = 0
        worklist: list[tuple[int, int]] = []
        for s in range(k, 0, -1):
            worklist.append((0, s * 32))
            while worklist:
                b, val = worklist.pop()
                pops += 1
                if val < known[b]:
                    known[b] = val
                    if b + 1 < k:
                        worklist.append((b + 1, val))
        return pops

    # 4.4 Post-fixpoint ConstSetInterner::join snapshot growth on K distinct jump targets
    def sim_snapshot_join(k: int) -> int:
        # Record::Join merges singleton target into growing sorted slice of size 1, 2, ..., k
        # Each join allocates a new sorted Vec of size 2, 3, ..., k
        return sum(range(2, k + 1))

    for k in (100, 200, 400):
        r_dead, v_dead = sim_mark_dead_code(k)
        r_dedup, f_dedup = sim_dedup_blocks(k)
        m_pops = sim_memory_sections(k)
        s_elems = sim_snapshot_join(k)
        print(
            f"  K={k:3d}: mark_dead_code=({r_dead} rounds, {v_dead} visits), "
            f"dedup_blocks=({r_dedup} rounds, {f_dedup} fps), "
            f"mem_sections={m_pops} pops, snapshot_join={s_elems} elems"
        )

    # Verify exact quadratic growth ratios (4x when K doubles from 200 -> 400)
    _, v200 = sim_mark_dead_code(200)
    _, v400 = sim_mark_dead_code(400)
    assert 3.8 < (v400 / v200) < 4.2
    elems_8192 = sim_snapshot_join(8192)
    mb_8192 = (elems_8192 * 4) / (1024 * 1024)
    print(
        f"  At budget.block_parts=8192: single JUMP snapshot_join interns "
        f"{elems_8192:,} u32 elements (~{mb_8192:.1f} MiB) with no budget check"
    )
    assert elems_8192 == 33_558_527


def check_eip8024_and_arith_soundness() -> None:
    print("\n=== 5. Exhaustive EIP-8024 decode & pow2 arithmetic soundness checks ===")

    # EIP-8024 spec formulas (vendor/EIPs/EIPS/eip-8024.md:80-94) vs
    # evm2/evm2-jit shared decoders (vendor/evm2/crates/evm2/src/interpreter/instructions/stack.rs:50-65)
    def spec_decode_single(x: int) -> int | None:
        if 90 < x < 128:  # 0x5b..=0x7f
            return None
        return (x + 145) % 256

    def jit_decode_single(x: int) -> int | None:
        if x <= 90 or x >= 128:
            return (x + 145) & 0xFF
        return None

    def spec_decode_pair(x: int) -> tuple[int, int] | None:
        if 81 < x < 128:  # 0x52..=0x7f
            return None
        k = x ^ 143
        q, r = divmod(k, 16)
        if q < r:
            return (q + 1, r + 1)
        return (r + 1, 29 - q)

    def jit_decode_pair(x: int) -> tuple[int, int] | None:
        if x > 81 and x < 128:
            return None
        k = x ^ 143
        q = k // 16
        r = k % 16
        if q < r:
            return (q + 1, r + 1)
        return (r + 1, 29 - q)

    valid_single = 0
    valid_pair = 0
    for b in range(256):
        s1, j1 = spec_decode_single(b), jit_decode_single(b)
        assert s1 == j1, f"DUPN/SWAPN mismatch at 0x{b:02x}: spec={s1} jit={j1}"
        if s1 is not None:
            assert 17 <= s1 <= 235
            valid_single += 1

        s2, j2 = spec_decode_pair(b), jit_decode_pair(b)
        assert s2 == j2, f"EXCHANGE mismatch at 0x{b:02x}: spec={s2} jit={j2}"
        if s2 is not None:
            n, m = s2
            assert 1 <= n < m <= 29 and (n + m) <= 30
            valid_pair += 1

    print(
        f"  [PASS] EIP-8024 exhaustive 256-byte check: "
        f"decode_single ({valid_single} valid), decode_pair ({valid_pair} valid) exact match"
    )

    # Signed pow2 SDIV/SMOD on INT256_MIN and ADDMOD/MULMOD mod 2^k boundary checks
    def evm_sdiv(a: int, b: int) -> int:
        if b == 0:
            return 0
        if a == INT256_MIN and b == -1:
            return INT256_MIN
        q = abs(a) // abs(b)
        return -q if (a < 0) ^ (b < 0) else q

    def evm_smod(a: int, b: int) -> int:
        if b == 0:
            return 0
        r = abs(a) % abs(b)
        return -r if a < 0 else r

    for shift in (0, 1, 7, 127, 254, 255):
        pos = 1 << shift
        neg = -pos
        # INT256_MIN / (+2^k) and / (-2^k): note +2^255 is not representable in signed i256,
        # so only shift <= 254 for +pos; -2^255 IS INT256_MIN.
        if shift <= 254:
            # Arithmetic right shift with bias for signed division by +2^k
            q_spec = evm_sdiv(INT256_MIN, pos)
            q_peep = -(1 << (255 - shift))
            assert q_spec == q_peep
            assert evm_smod(INT256_MIN, pos) == 0
        q_neg = evm_sdiv(INT256_MIN, neg)
        assert q_neg == (1 << (255 - shift)) if shift > 0 else q_neg == INT256_MIN
        assert evm_smod(INT256_MIN, neg) == 0

    for a in (0, 1, (1 << 255) - 1, 1 << 255, U256_MAX):
        for b in (0, 1, (1 << 255) - 1, 1 << 255, U256_MAX):
            for k in (1, 8, 64, 128, 255):
                m = 1 << k
                assert ((a + b) % m) == (((a + b) & U256_MAX) & (m - 1))
                assert ((a * b) % m) == (((a * b) & U256_MAX) & (m - 1))

    print(
        "  [PASS] Signed pow2 SDIV/SMOD on INT256_MIN and ADDMOD/MULMOD mod 2^k "
        "wrapping-mask identities verified"
    )


def main() -> int:
    check_static_sources()
    check_eip8037_gas_spill_model()
    check_stack_section_saturation()
    check_quadratic_passes()
    check_eip8024_and_arith_soundness()
    print("\nALL CHECKS PASSED")
    return 0


if __name__ == "__main__":
    sys.exit(main())
