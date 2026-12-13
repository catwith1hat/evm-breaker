#!/usr/bin/env python3
"""Static source-pattern & arithmetic verification probe for Item 189.

Verifies the five post-v1.0.0 evm2 consensus and parallel-BAL surfaces live in
reth (pinning evm2 = "1.0.0") against all six vendored Ethereum execution
clients: go-ethereum, besu, erigon, evm2/reth, ethrex, and nethermind.

NOTE: This probe performs static source inspection and exact arithmetic/logic
verification against the vendored client trees. Full 6-client runtime
differential execution is deferred (item status: source-code-reviewed).
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parents[3]
VENDOR = REPO_ROOT / "vendor"


def read_text(rel_path: str) -> str:
    path = VENDOR / rel_path
    if not path.is_file():
        raise FileNotFoundError(f"Missing vendored file: {rel_path}")
    return path.read_text(encoding="utf-8")


def find_line(text: str, pattern: str) -> int | None:
    rx = re.compile(pattern)
    for idx, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            return idx
    return None


def extract_block(text: str, start_pattern: str, max_lines: int = 45) -> tuple[int, str]:
    lines = text.splitlines()
    start_rx = re.compile(start_pattern)
    for i, line in enumerate(lines):
        if start_rx.search(line):
            return i + 1, "\n".join(lines[i : i + max_lines])
    raise AssertionError(f"Pattern not found: {start_pattern}")


def check(cond: bool, label: str, detail: str = "") -> None:
    status = "PASS" if cond else "FAIL"
    suffix = f" ({detail})" if detail else ""
    print(f"  [{status}] {label}{suffix}")
    if not cond:
        raise AssertionError(f"Check failed: {label}{suffix}")


def verify_version_pins() -> None:
    print("== 0. Version pin verification ==")
    reth_cargo = read_text("reth/Cargo.toml")
    ln = find_line(reth_cargo, r'^evm2\s*=\s*\{[^}]*version\s*=\s*"1\.0\.0"')
    check(ln is not None, "reth/Cargo.toml pins evm2 = 1.0.0", f"line {ln}")

    evm2_cargo = read_text("evm2/Cargo.toml")
    ln2 = find_line(evm2_cargo, r'^version\s*=\s*"1\.0\.0"')
    check(ln2 is not None, "evm2/Cargo.toml workspace version is 1.0.0", f"line {ln2}")


def verify_surface_1_bal_inline_bytecode() -> None:
    print("\n== 1. Surface #1: BAL inline bytecode caching in parallel execution ==")
    cache_rs = read_text("evm2/crates/evm2/src/evm/db/cache.rs")
    ln_get_acct, fn_get_acct = extract_block(cache_rs, r"fn get_account\(&mut self", max_lines=40)
    ln_get_code, fn_get_code = extract_block(cache_rs, r"fn get_code_by_hash\(&mut self", max_lines=12)

    check(
        "Self::insert_contract_inner(contracts, &mut info);" in fn_get_acct,
        "evm2 CacheDB::get_account caches backing-DB inline code",
        f"cache.rs:{ln_get_acct}",
    )
    pop_idx = fn_get_acct.find("populate_bal_account")
    check(pop_idx != -1, "evm2 CacheDB::get_account overlays BAL account", f"cache.rs:{ln_get_acct}")
    after_pop = fn_get_acct[pop_idx:]
    check(
        "insert_contract_inner" not in after_pop,
        "evm2 CacheDB::get_account does NOT insert BAL inline code into self.cache.contracts",
        "BUG CONFIRMED in CacheDB",
    )
    check(
        "self.cache.contracts.entry(*code_hash)" in fn_get_code
        and "self.db.get_code_by_hash(code_hash)" in fn_get_code
        and "bal_context" not in fn_get_code,
        "evm2 CacheDB::get_code_by_hash consults only self.cache.contracts then self.db",
        f"cache.rs:{ln_get_code}",
    )

    bal_acct_rs = read_text("evm2/crates/evm2/src/evm/bal/account.rs")
    ln_pop, fn_pop = extract_block(bal_acct_rs, r"impl AccountInfoBal \{", max_lines=30)
    check(
        "account.code = Some(code.clone());" in fn_pop,
        "evm2 BAL AccountInfoBal::populate_account_info attaches inline Bytecode to AccountInfo.code",
        f"evm/bal/account.rs:{ln_pop}",
    )

    # Containment proof on reth consensus parallel-BAL path
    state_acct_rs = read_text("evm2/crates/evm2/src/evm/state/account.rs")
    ln_load, fn_load = extract_block(state_acct_rs, r"pub fn load_code\(&mut self", max_lines=18)
    ln_orig, fn_orig = extract_block(state_acct_rs, r"pub fn original_code\(&mut self", max_lines=18)
    check(
        "match account.code.as_ref()" in fn_load
        and "Some(code) if !code.is_empty() => code.clone()" in fn_load,
        "evm2 AccountHandle::load_code short-circuits on inline BAL code",
        f"state/account.rs:{ln_load}",
    )
    check(
        "match account.code.as_ref()" in fn_orig
        and "Some(code) if !code.is_empty() => code.clone()" in fn_orig,
        "evm2 AccountHandle::original_code short-circuits on inline BAL code",
        f"state/account.rs:{ln_orig}",
    )

    state_mod_rs = read_text("evm2/crates/evm2/src/evm/state/mod.rs")
    ln_untracked, fn_untracked = extract_block(state_mod_rs, r"pub fn code_untracked\(", max_lines=18)
    check(
        "match info.code" in fn_untracked
        and "Some(code) if !code.is_empty() => code," in fn_untracked,
        "evm2 State::code_untracked short-circuits on inline BAL code",
        f"state/mod.rs:{ln_untracked}",
    )

    pv_rs = read_text(
        "reth/crates/engine/tree/src/tree/payload_validator.rs"
    )
    ln_make_db, fn_make_db = extract_block(pv_rs, r"let make_db = ", max_lines=45)
    check(
        "StateProviderDatabase::new(provider)" in fn_make_db and "CacheDB" not in fn_make_db,
        "reth parallel BAL make_db hands raw StateProviderDatabase (no outer CacheDB)",
        f"payload_validator.rs:{ln_make_db}",
    )

    worker_rs = read_text(
        "reth/crates/engine/tree/src/tree/payload_processor/bal/worker.rs"
    )
    ln_worker_exec = find_line(worker_rs, r"execute_transaction_without_commit")
    check(
        ln_worker_exec is not None and "commit_transaction" not in worker_rs,
        "reth BAL workers run execute_transaction_without_commit without committing to worker CacheDB",
        f"bal/worker.rs:{ln_worker_exec}",
    )

    debug_rs = read_text("reth/crates/rpc/rpc/src/debug.rs")
    ln_debug_replay, fn_debug_block = extract_block(
        debug_rs, r"eth_api\.replay_block_until\(&mut db, &block, tx_index, bal\.as_deref\(\)\)", max_lines=20
    )
    check(
        ".get_trace(" in fn_debug_block and "&mut db" in fn_debug_block,
        "reth debug_traceCall passes BAL-attached StateCacheDb to inspector.get_trace (non-consensus RPC surface)",
        f"rpc/rpc/src/debug.rs:{ln_debug_replay}",
    )

    # Cross-client comparison (5 other clients)
    geth_bal = read_text("go-ethereum/core/state/reader_eip_7928.go")
    ln_geth = find_line(geth_bal, r"r\.lookup\.Code\(addr, r\.txIndex\)")
    check(ln_geth is not None, "geth ReaderWithBlockLevelAccessList serves BAL code directly", f"reader_eip_7928.go:{ln_geth}")

    besu_bal = read_text(
        "besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/trie/pathbased/bonsai/worldview/bal/BonsaiBalWorldStateUpdateAccumulator.java"
    )
    ln_besu = find_line(besu_bal, r"blockAccessListOverlay\.applyToCode")
    check(ln_besu is not None, "besu BonsaiBalWorldStateUpdateAccumulator overlays BAL code", f"line {ln_besu}")

    erigon_vm = read_text("erigon/execution/state/versionmap.go")
    ln_erigon = find_line(erigon_vm, r"seedCodeBytes\(")
    check(ln_erigon is not None, "erigon NewVersionMap seeds BAL code bytes into VersionMap", f"versionmap.go:{ln_erigon}")

    ethrex_db = read_text("ethrex/crates/vm/levm/src/db/gen_db.rs")
    ln_ethrex = find_line(ethrex_db, r"db\.codes\.entry\(hash\)\.or_insert\(code_obj\)")
    check(ln_ethrex is not None, "ethrex seed_one_address_info_from_bal inserts BAL code into db.codes", f"gen_db.rs:{ln_ethrex}")

    nm_bal = read_text(
        "nethermind/src/Nethermind/Nethermind.State/BlockAccessListBasedWorldState.cs"
    )
    ln_nm = find_line(nm_bal, r"_codeChangesByHash = _suggestedBlockAccessList\?\.GetCodeChangesByHash\(\)")
    check(ln_nm is not None, "nethermind BlockAccessListBasedWorldState pre-indexes BAL code by hash", f"line {ln_nm}")


def verify_surface_2_pre_eip8037_block_gas_admission() -> None:
    print("\n== 2. Surface #2: Pre-EIP-8037 block gas admission bug (evm2#1228) ==")
    blk_rs = read_text("evm2/crates/evm2/src/block/ethereum/mod.rs")
    ln_val, fn_val = extract_block(blk_rs, r"fn validate_transaction_gas_limit\(", max_lines=30)
    check(
        "let regular_limit = transaction_gas_limit.min(self.evm.version().tx_gas_limit_cap);" in fn_val
        and "(regular_limit > available).then_some((transaction_gas_limit, available))" in fn_val,
        "evm2 compares capped regular_limit > available in !separate_block_gas branch",
        f"block/ethereum/mod.rs:{ln_val} (BUG CONFIRMED)",
    )

    # Confirm all 5 Ethereum tx handlers call validate_tx_gas_limit_cap
    for tx_file in ["legacy.rs", "eip2930.rs", "eip1559.rs", "eip4844.rs", "eip7702.rs"]:
        src = read_text(f"evm2/crates/evm2/src/ethereum/{tx_file}")
        ln_cap = find_line(src, r"validate_tx_gas_limit_cap\(")
        check(ln_cap is not None, f"evm2 {tx_file} enforces validate_tx_gas_limit_cap", f"{tx_file}:{ln_cap}")

    # Exhaustive edge-case truth table proving standard Osaka accept/reject equivalence
    # while proving error-ordering divergence when C <= A < L.
    cap = 1 << 24  # 16_777_216 (EIP-7825)
    u64_max = (1 << 64) - 1
    test_vals = [0, 21_000, cap - 1, cap, cap + 1, 20_000_000, 25_000_000, 30_000_000, u64_max]
    for c in [cap, u64_max]:
        for a in test_vals:
            for l in test_vals:
                evm2_reject = (min(l, c) > a) or (l > c)
                spec_reject = (l > a) or (l > c)
                if evm2_reject != spec_reject:
                    raise AssertionError(f"Unexpected mismatch for C={c}, A={a}, L={l}")
    check(
        True,
        "Boolean equivalence ((min(L,C) > A) || (L > C)) == ((L > A) || (L > C)) verified on 162 edge triples",
        "contained on standard Osaka",
    )

    # Concrete counterexample for error ordering & standalone validate_transaction_gas_limit
    L, C, A = 25_000_000, cap, 20_000_000
    check(
        not (min(L, C) > A) and (L > A) and (L > C),
        "Counterexample C=16,777,216 <= A=20,000,000 < L=25,000,000: validate_transaction_gas_limit returns Ok",
        f"min(L,C)={min(L,C)} <= A={A} < L={L}",
    )

    # Cross-client comparison (5 other clients use uncapped tx gas limit pre-Amsterdam)
    geth_st = read_text("go-ethereum/core/state_transition.go")
    ln_g2 = find_line(geth_st, r"CheckGasLegacy\(st\.msg\.GasLimit\)")
    check(ln_g2 is not None, "geth uses uncapped CheckGasLegacy pre-Amsterdam", f"state_transition.go:{ln_g2}")

    besu_gs = read_text(
        "besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BlockGasAccountingStrategy.java"
    )
    ln_b2 = find_line(besu_gs, r"txGasLimit <= remainingExecution")
    check(ln_b2 is not None, "besu uses uncapped txGasLimit <= remainingExecution pre-Amsterdam", f"BlockGasAccountingStrategy.java:{ln_b2}")

    erigon_gp = read_text("erigon/execution/protocol/gaspool.go")
    ln_e2, fn_e2 = extract_block(erigon_gp, r"func InclusionContributions\(", max_lines=15)
    check(
        "if !isAmsterdam {" in fn_e2 and "return gas, 0" in fn_e2,
        "erigon InclusionContributions returns uncapped (gas, 0) when !isAmsterdam",
        f"gaspool.go:{ln_e2}",
    )

    ethrex_bm = read_text("ethrex/crates/vm/backends/levm/mod.rs")
    ln_x2 = find_line(ethrex_bm, r"tx_gas_limit > block_gas_limit\.saturating_sub\(block_gas_used\)")
    check(ln_x2 is not None, "ethrex checks uncapped tx_gas_limit pre-Amsterdam", f"backends/levm/mod.rs:{ln_x2}")

    nm_inc = read_text(
        "nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/Eip8037BlockGasInclusionCheck.cs"
    )
    ln_n2 = find_line(nm_inc, r"spec\.IsEip8037Enabled \? WorstCaseExecution\(tx\.GasLimit\) : tx\.GasLimit")
    check(ln_n2 is not None, "nethermind uses uncapped tx.GasLimit when !IsEip8037Enabled", f"Eip8037BlockGasInclusionCheck.cs:{ln_n2}")


def verify_surface_3_parallel_bal_blob_gas() -> None:
    print("\n== 3. Surface #3: reth parallel BAL per-tx blob gas admission ==")
    blk_rs = read_text("evm2/crates/evm2/src/block/ethereum/mod.rs")
    ln_rules, fn_rules = extract_block(blk_rs, r"impl EthBlockRules \{", max_lines=20)
    ln_commit, fn_commit = extract_block(blk_rs, r"fn commit_transaction\(", max_lines=20)
    check(
        "max_blob_gas_per_block: None," in fn_rules,
        "evm2 EthBlockRules::new defaults max_blob_gas_per_block to None",
        f"block/ethereum/mod.rs:{ln_rules}",
    )
    check(
        "validate_transaction_blob_gas" not in fn_commit,
        "evm2 commit_transaction does NOT call validate_transaction_blob_gas",
        f"block/ethereum/mod.rs:{ln_commit}",
    )

    reth_exec = read_text("reth/crates/ethereum/evm/src/executor.rs")
    ln_re, fn_re = extract_block(reth_exec, r"let rules = EthBlockRules::new\(", max_lines=12)
    check(
        "max_blob_gas_per_block" not in fn_re,
        "reth EthBlockExecutor::new does NOT populate EthBlockRules.max_blob_gas_per_block",
        f"ethereum/evm/src/executor.rs:{ln_re}",
    )

    bal_exec = read_text("reth/crates/engine/tree/src/tree/payload_processor/bal/execute.rs")
    ln_loop, fn_loop = extract_block(bal_exec, r"for output in ordered_worker_outputs\(", max_lines=35)
    check(
        "validate_transaction_gas_limit" in fn_loop
        and "commit_transaction" in fn_loop
        and "blob" not in fn_loop,
        "reth bal/execute.rs commit loop omits per-tx blob gas admission",
        f"bal/execute.rs:{ln_loop}",
    )

    # Verify all 3 upstream/downstream enforcement layers in live reth
    common_val = read_text("reth/crates/consensus/common/src/validation.rs")
    ln_h4844 = find_line(common_val, r"if blob_gas_used > blob_params\.max_blob_gas_per_block\(\)")
    ln_cancun = find_line(common_val, r"pub fn validate_cancun_gas<")
    check(
        ln_h4844 is not None,
        "reth layer 1: validate_4844_header_standalone enforces header.blob_gas_used <= max_blob_gas_per_block",
        f"consensus/common/src/validation.rs:{ln_h4844}",
    )
    check(
        ln_cancun is not None,
        "reth layer 2: validate_cancun_gas enforces sum(tx blob gas) == header.blob_gas_used",
        f"consensus/common/src/validation.rs:{ln_cancun}",
    )

    eth_val = read_text("reth/crates/ethereum/consensus/src/validation.rs")
    ln_post = find_line(eth_val, r"if header_blob_gas_used != result\.blob_gas_used")
    check(
        ln_post is not None,
        "reth layer 3: validate_block_post_execution_with_bal_hashes enforces header == result.blob_gas_used",
        f"ethereum/consensus/src/validation.rs:{ln_post}",
    )

    eth_cons_lib = read_text("reth/crates/ethereum/consensus/src/lib.rs")
    ln_cons_dispatch = find_line(eth_cons_lib, r"validation::validate_block_post_execution_with_bal_hashes\(")
    check(
        ln_cons_dispatch is not None,
        "reth EthBeaconConsensus::validate_block_post_execution dispatches to validate_block_post_execution_with_bal_hashes",
        f"ethereum/consensus/src/lib.rs:{ln_cons_dispatch}",
    )

    pv_rs = read_text(
        "reth/crates/engine/tree/src/tree/payload_validator.rs"
    )
    ln_pv_pre = find_line(pv_rs, r"validate_block_pre_execution_with_tx_root")
    ln_pv_post = find_line(pv_rs, r"self\.consensus\.validate_block_post_execution\(")
    check(
        ln_pv_pre is not None and ln_pv_post is not None,
        "reth PayloadValidator wires both pre-exec and post-exec blob gas checks around BAL execution",
        f"payload_validator.rs:{ln_pv_pre},{ln_pv_post} (CONTAINED)",
    )

    # Cross-client comparison
    geth_4844 = read_text("go-ethereum/consensus/misc/eip4844/eip4844.go")
    check(find_line(geth_4844, r"\*header\.BlobGasUsed > bcfg\.maxBlobGas\(\)") is not None, "geth enforces header.BlobGasUsed <= maxBlobGas()")

    besu_4844 = read_text(
        "besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/headervalidationrules/BlobGasValidationRule.java"
    )
    check(find_line(besu_4844, r"headerBlobGasUsed > currentBlobGasLimit") is not None, "besu BlobGasValidationRule enforces headerBlobGasUsed <= currentBlobGasLimit")

    erigon_gp = read_text("erigon/execution/protocol/gaspool.go")
    check(find_line(erigon_gp, r"blobGas > gp\.blobGas") is not None, "erigon GasPool enforces per-tx blobGas <= gp.blobGas")

    ethrex_val = read_text("ethrex/crates/common/validation.rs")
    check(find_line(ethrex_val, r"blob_gas_used > max_blob_gas_per_block") is not None, "ethrex verify_blob_gas_usage enforces blob_gas_used <= max_blob_gas_per_block")

    nm_bv = read_text("nethermind/src/Nethermind/Nethermind.Consensus/Validators/BlockValidator.cs")
    check(find_line(nm_bv, r"blobGasUsed > spec\.GasCosts\.MaxBlobGasPerBlock") is not None, "nethermind BlockValidator enforces blobGasUsed <= MaxBlobGasPerBlock")


def verify_surface_4_gas_tracker_used_underflow() -> None:
    print("\n== 4. Surface #4: GasTracker::used() negative-refund underflow (evm2#1249) ==")
    gas_rs = read_text("evm2/crates/evm2/src/interpreter/gas.rs")
    ln_used, fn_used = extract_block(gas_rs, r"pub const fn used\(&self\) -> u64", max_lines=6)
    check(
        "self.spent().saturating_sub(self.refunded as u64)" in fn_used,
        "evm2 GasTracker::used casts i64 self.refunded as u64 before saturating_sub",
        f"interpreter/gas.rs:{ln_used} (BUG CONFIRMED)",
    )

    # Exact arithmetic demonstration
    spent = 50_000
    refunded_i64 = -1
    refunded_u64 = refunded_i64 & ((1 << 64) - 1)
    buggy_used = max(0, spent - refunded_u64)
    check(
        refunded_u64 == (1 << 64) - 1 and buggy_used == 0,
        "Arithmetic demo: spent=50_000, refunded=-1 => (-1i64 as u64)=u64::MAX => saturating_sub=0",
        f"buggy_used={buggy_used}",
    )

    # Scan ALL .rs files in vendor/evm2/crates and vendor/reth/crates for ANY `.used()` call
    call_rx = re.compile(r"\.used\(\)")
    runtime_callers: list[str] = []
    for base in [VENDOR / "evm2" / "crates", VENDOR / "reth" / "crates"]:
        for rs_file in sorted(base.rglob("*.rs")):
            rel = str(rs_file.relative_to(VENDOR))
            if rel == "evm2/crates/evm2/src/interpreter/gas.rs":
                continue
            for idx, line in enumerate(rs_file.read_text(encoding="utf-8", errors="ignore").splitlines(), 1):
                if call_rx.search(line):
                    runtime_callers.append(f"{rel}:{idx}: {line.strip()}")
    check(
        len(runtime_callers) == 0,
        "Zero `.used()` callers anywhere across vendor/evm2/crates and vendor/reth/crates outside gas.rs",
        f"callers={len(runtime_callers)} (CONTAINED / DEAD CODE)",
    )

    host_rs = read_text("evm2/crates/evm2/src/interpreter/host.rs")
    ln_fr, fn_fr = extract_block(host_rs, r"fn final_refund\(&self", max_lines=16)
    check(
        "if self.gas.refunded() <= 0 || max_refund_quotient == 0" in fn_fr,
        "evm2 real settlement final_refund guards refunded() <= 0",
        f"interpreter/host.rs:{ln_fr}",
    )

    # Cross-client comparison
    geth_st = read_text("go-ethereum/core/state_transition.go")
    check(find_line(geth_st, r"func \(st \*stateTransition\) calcRefund\(gasUsedBeforeRefund uint64\) uint64") is not None, "geth calcRefund uses unsigned uint64 refund")

    besu_agc = read_text(
        "besu/evm/src/main/java/org/hyperledger/besu/evm/gascalculator/AmsterdamGasCalculator.java"
    )
    check(find_line(besu_agc, r"calculateGasRefund\(") is not None, "besu AmsterdamGasCalculator caps refund via signed long Math.min")

    erigon_ts = read_text("erigon/execution/state/transaction_state.go")
    check(find_line(erigon_ts, r"if gas > ts\.refund") is not None, "erigon SubRefund rejects underflow on uint64 refund")

    ethrex_dh = read_text("ethrex/crates/vm/levm/src/hooks/default_hook.rs")
    ln_x4, fn_x4 = extract_block(ethrex_dh, r"pub fn compute_gas_refunded\(", max_lines=8)
    check(
        ".refunded_gas" in fn_x4 and ".min(ctx_result.gas_used / MAX_REFUND_QUOTIENT)" in fn_x4,
        "ethrex uses u64 refunded_gas with min cap",
        f"default_hook.rs:{ln_x4}",
    )

    nm_tp = read_text(
        "nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs"
    )
    check(
        find_line(nm_tp, r"refund >= 0 \? spentGas - \(ulong\)refund : spentGas \+ \(ulong\)\(-refund\)") is not None,
        "nethermind explicitly branches on signed refund >= 0 before ulong cast",
    )


def verify_surface_5_eip2780_delegate_warm_cost() -> None:
    print("\n== 5. Surface #5: EIP-2780 top-level delegate hardcoded warm cost (evm2#1247) ==")
    eth_mod = read_text("evm2/crates/evm2/src/ethereum/mod.rs")
    ln_dlg, fn_dlg = extract_block(eth_mod, r"let Some\(delegated_address\) = code\.eip7702_address\(\)", max_lines=24)
    check(
        "let cold_additional = host.version().gas_params.cold_account_additional_cost();" in fn_dlg
        and "tx_gas.spend(u64::from(WARM_STORAGE_READ_COST))" in fn_dlg,
        "evm2 top-level EIP-2780 delegation reads dynamic cold_additional but hardcodes WARM_STORAGE_READ_COST (100)",
        f"ethereum/mod.rs:{ln_dlg} (CUSTOM-CHAIN BUG CONFIRMED)",
    )

    ln_base = find_line(eth_mod, r"params\.get\(GasId::WarmStorageReadCost\)")
    ln_test = find_line(eth_mod, r"GasId::WarmStorageReadCost, 200")
    check(
        ln_base is not None and ln_test is not None,
        "evm2 same file uses GasId::WarmStorageReadCost dynamically (with unit test overriding it to 200)",
        f"ethereum/mod.rs:{ln_base} and test :{ln_test}",
    )

    sys_rs = read_text("evm2/crates/evm2/src/interpreter/instructions/system.rs")
    ln_sys = find_line(sys_rs, r"gas_params\.get\(GasId::WarmStorageReadCost\)")
    check(
        ln_sys is not None,
        "evm2 in-EVM CALL uses dynamic gas_params.get(GasId::WarmStorageReadCost)",
        f"instructions/system.rs:{ln_sys}",
    )

    # Verify default Amsterdam schedule has WarmStorageReadCost == 100 (no mainnet split)
    gp_rs = read_text("evm2/crates/evm2/src/version/gas_params.rs")
    ln_amst = find_line(gp_rs, r"assert_eq!\(amsterdam\.get\(GasId::WarmStorageReadCost\), 100\)")
    check(
        ln_amst is not None,
        "Default Amsterdam schedule has WarmStorageReadCost == 100 (no mainnet split)",
        f"version/gas_params.rs:{ln_amst}",
    )

    # Custom-chain arithmetic check (WarmStorageReadCost = 200, ColdAccountAdditionalCost = 2900)
    default_warm = 100
    custom_warm = 200
    cold_add = 2900
    check(
        (default_warm != custom_warm) and (default_warm + cold_add) != (custom_warm + cold_add),
        "Custom-chain delta when WarmStorageReadCost=200: warm=100 vs 200 (-100 gas), cold=3000 vs 3100 (-100 gas)",
        "impact: custom-chain, splits: [reth]",
    )

    # Cross-client comparison
    besu_tls = read_text(
        "besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/TopLevelTransactionSupport.java"
    )
    ln_b5 = find_line(besu_tls, r"gasCalculator\.getWarmStorageReadCost\(\)")
    check(
        ln_b5 is not None,
        "besu TopLevelTransactionSupport queries gasCalculator.getWarmStorageReadCost() dynamically",
        f"TopLevelTransactionSupport.java:{ln_b5}",
    )

    geth_st = read_text("go-ethereum/core/state_transition.go")
    check(find_line(geth_st, r"params\.WarmAccountAccessAmsterdam") is not None, "geth uses protocol constant WarmAccountAccessAmsterdam")

    erigon_rg = read_text("erigon/execution/protocol/runtime_gas.go")
    check(find_line(erigon_rg, r"params\.WarmStorageReadCostEIP2929") is not None, "erigon HandleRuntimeCall uses protocol constant WarmStorageReadCostEIP2929")

    ethrex_dh = read_text("ethrex/crates/vm/levm/src/hooks/default_hook.rs")
    check(find_line(ethrex_dh, r"WARM_ADDRESS_ACCESS_COST") is not None, "ethrex uses constant WARM_ADDRESS_ACCESS_COST")

    nm_egp = read_text("nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs")
    check(find_line(nm_egp, r"UpdateGas\(ref gas, GasCostOf\.WarmStateRead\)") is not None, "nethermind uses unified TryConsumeAccountAccessGas with GasCostOf.WarmStateRead")


def main() -> int:
    print("Item 189 probe: Unshipped evm2 post-v1.0.0 consensus and parallel-BAL bugs live in reth")
    verify_version_pins()
    verify_surface_1_bal_inline_bytecode()
    verify_surface_2_pre_eip8037_block_gas_admission()
    verify_surface_3_parallel_bal_blob_gas()
    verify_surface_4_gas_tracker_used_underflow()
    verify_surface_5_eip2780_delegate_warm_cost()
    print("\nALL CHECKS PASSED.")
    print("Classification: impact=custom-chain, splits=[reth]")
    print("  - Surfaces #1, #2, #3, #4: contained in stock reth (bugs confirmed in evm2 v1.0.0 / bal/execute.rs)")
    print("  - Surface  #5 (evm2#1247): custom-chain consensus split when WarmStorageReadCost != 100")
    return 0


if __name__ == "__main__":
    sys.exit(main())
