#!/usr/bin/env python3
"""
items/191 — static cross-client source audit + deterministic logic-model probe
for unmerged v34.0.0 ethrex/main canonical-cache, FCU-lock, pre-commit
persistence, deep-reorg memoization, and eth_simulateV1 timestamp gaps.

What this probe verifies:
  1. Static source-pattern checks across all six pinned clients:
       - vendor/go-ethereum  (geth)
       - vendor/besu         (besu)
       - vendor/erigon       (erigon)
       - vendor/reth + evm2  (reth / evm2)
       - vendor/ethrex       (ethrex)
       - vendor/nethermind   (nethermind)
  2. Deterministic Python logic models of the three pure-arithmetic /
     state-machine defects in ethrex (no live client binary is executed;
     runtime differential fuzzing remains deferred per status:
     source-code-reviewed):
       - M1: CanonicalChainCache 4096-slot ring-buffer EMPTY_SLOT=u64::MAX
             collision (get(u64::MAX) == Some(0x00..00)) and BLOCKHASH guard.
       - M2: eth_simulateV1 unchecked u64 timestamp + 12 wraparound (release)
             vs panic (debug/release-fast) and fork-selection downgrade.
       - M3: LatestBlockHeaderCache::state_root_on_disk stale-memo state
             machine across install_overlay_for_reorg -> abort_reorg.

Run from repo root:

    python3 items/191/probe/check_ethrex_v34_gap.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parents[3]
U64_MAX = (1 << 64) - 1
ZERO_HASH = "0x" + "00" * 32


def grep_regex(rel_path: str, pattern: str, flags: int = 0) -> list[tuple[int, str]]:
    path = PROJECT_ROOT / rel_path
    if not path.is_file():
        return []
    text = path.read_text(encoding="utf-8", errors="ignore")
    rx = re.compile(pattern, flags)
    hits: list[tuple[int, str]] = []
    for lineno, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            hits.append((lineno, line.strip()[:140]))
    return hits


def grep_multiline(rel_path: str, pattern: str) -> tuple[int, str] | None:
    path = PROJECT_ROOT / rel_path
    if not path.is_file():
        return None
    text = path.read_text(encoding="utf-8", errors="ignore")
    m = re.search(pattern, text, flags=re.MULTILINE | re.DOTALL)
    if not m:
        return None
    lineno = text.count("\n", 0, m.start()) + 1
    snippet = " ".join(m.group(0).split())[:140]
    return (lineno, snippet)


def check_absent_in_fn(
    rel_path: str, fn_start_pattern: str, window_lines: int, forbidden_pattern: str
) -> tuple[bool, int | None]:
    path = PROJECT_ROOT / rel_path
    if not path.is_file():
        return (False, None)
    lines = path.read_text(encoding="utf-8", errors="ignore").splitlines()
    rx_start = re.compile(fn_start_pattern)
    rx_forbid = re.compile(forbidden_pattern)
    for idx, line in enumerate(lines):
        if rx_start.search(line):
            snippet = "\n".join(lines[idx : idx + window_lines])
            return (rx_forbid.search(snippet) is None, idx + 1)
    return (False, None)


# (client, rel_path, regex, multiline, description)
SOURCE_CHECKS: list[tuple[str, list[tuple[str, str, str, bool, str]]]] = [
    (
        "Surface 1: Canonical block hash cache sentinel (u64::MAX) & BLOCKHASH guard",
        [
            (
                "ethrex",
                "vendor/ethrex/crates/storage/canonical_cache.rs",
                r"const EMPTY_SLOT:\s*BlockNumber\s*=\s*BlockNumber::MAX;",
                False,
                "EMPTY_SLOT sentinel equals BlockNumber::MAX (u64::MAX)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/storage/canonical_cache.rs",
                r"pub\(crate\)\s+fn\s+get\(&self,\s*number:\s*BlockNumber\)\s*->\s*Option<BlockHash>\s*\{[^}]*\(slot\.0\s*==\s*number\)\.then_some\(slot\.1\)",
                True,
                "CanonicalChainCache::get omits number != EMPTY_SLOT guard (BUG)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/vm/levm/src/opcode_handlers/block.rs",
                r"block_number\s*<\s*vm\.env\.block_number",
                False,
                "LEVM BLOCKHASH guards block_number < vm.env.block_number (contained)",
            ),
            (
                "geth",
                "vendor/go-ethereum/core/headerchain.go",
                r"func \(hc \*HeaderChain\) GetCanonicalHash\(number uint64\) common\.Hash\s*\{\s*return rawdb\.ReadCanonicalHash",
                True,
                "Direct rawdb.ReadCanonicalHash (no sentinel slot array)",
            ),
            (
                "besu",
                "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/chain/DefaultBlockchain.java",
                r"public Optional<Hash> getBlockHashByNumber\(final long number\)",
                False,
                "Returns Optional<Hash> from blockchainStorage (no sentinel)",
            ),
            (
                "erigon",
                "vendor/erigon/db/rawdb/accessors_chain.go",
                r"func ReadCanonicalHash\(db kv\.Getter, number uint64\) \(common\.Hash, error\)",
                False,
                "Direct MDBX HeaderCanonical lookup (no sentinel)",
            ),
            (
                "reth/evm2",
                "vendor/reth/crates/chain-state/src/in_memory/blocks.rs",
                r"numbers:\s*BTreeMap<BlockNumber,\s*B256>",
                False,
                "InMemoryCanonicalBlocks uses BTreeMap<BlockNumber, B256> (no sentinel)",
            ),
            (
                "reth/evm2",
                "vendor/evm2/crates/evm2/src/interpreter/instructions/block.rs",
                r"block_env\(\)\.number\.checked_sub\(\*number\)",
                False,
                "evm2 BLOCKHASH guards window via checked_sub",
            ),
            (
                "nethermind",
                "vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BlockTree.cs",
                r"public BlockInfo\? FindCanonicalBlockInfo\(ulong blockNumber\)",
                False,
                "Returns nullable BlockInfo? from ChainLevelInfo (no sentinel)",
            ),
        ],
    ),
    (
        "Surface 2: Engine API FCU serialization & async cancellation safety",
        [
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store.rs",
                r"pub async fn forkchoice_update_locked_with_head\(\s*&self,\s*_guard:\s*&tokio::sync::MutexGuard<'_,\s*\(\)>",
                True,
                "Borrows &_guard instead of moving OwnedMutexGuard into blocking task (BUG)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store.rs",
                r"async fn forkchoice_update_inner_with\(.*?tokio::task::spawn_blocking\(move \|\|",
                True,
                "Detaches RocksDB FCU commit onto spawn_blocking without lock ownership (BUG)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/networking/rpc/rpc.rs",
                r"dispatch_authrpc_request_with_ingress\(&req,\s*service_context,\s*ingress_at\)\.await;",
                False,
                "Auth-RPC awaits FCU inline inside cancellable Axum HTTP handler",
            ),
            (
                "geth",
                "vendor/go-ethereum/eth/catalyst/api.go",
                r"api\.forkchoiceLock\.Lock\(\)\s*defer api\.forkchoiceLock\.Unlock\(\)",
                True,
                "Synchronous mutex held across SetCanonical on non-cancellable goroutine",
            ),
            (
                "besu",
                "vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/methods/OrderedExecutionJsonRpcMethod.java",
                r"case FORKCHOICE_UPDATED ->\s*sequencer\.forkchoiceUpdated",
                True,
                "Single-thread Vertx EngineCallSequencer (timeout does not release mid-write)",
            ),
            (
                "erigon",
                "vendor/erigon/execution/engineapi/engine_server.go",
                r"func \(e \*EngineServer\) forkchoiceUpdated\(.*?e\.lock\.Lock\(\)\s*defer e\.lock\.Unlock\(\)",
                True,
                "Synchronous sync.Mutex held across HandleForkChoice in forkchoiceUpdated",
            ),
            (
                "reth/evm2",
                "vendor/reth/crates/engine/tree/src/tree/mod.rs",
                r"BeaconEngineMessage::ForkchoiceUpdated\s*\{[^}]*\}\s*=>\s*\{.*?self\.on_forkchoice_updated\(state,\s*payload_attrs\)",
                True,
                "Single-actor EngineApiTreeHandler processes FCU synchronously off channel",
            ),
            (
                "nethermind",
                "vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/EngineRpcModule.Paris.cs",
                r"if \(await _locker\.WaitAsync\(LockTimeout\)\)",
                False,
                "SemaphoreSlim _locker + synchronous BlockTreeMutationLock around TryUpdateMainChain",
            ),
        ],
    ),
    (
        "Surface 3: BAL & witness persistence ordering vs block storage/commit",
        [
            (
                "ethrex",
                "vendor/ethrex/crates/blockchain/blockchain.rs",
                r"store_witness\(block_hash,\s*block_number,\s*w\)\?;.*?store_block_access_list_encoded\(block_hash,\s*encoded\).*?store_block_with_depth_and_parent_root\(",
                True,
                "Witness (+ destructive prune) & BAL committed to DB BEFORE block staging (BUG)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/networking/p2p/rlpx/connection/server.rs",
                r"No per-hash header lookup is needed to satisfy §100",
                False,
                "snap/2 GetBlockAccessLists serves BLOCK_ACCESS_LISTS without checking block existence",
            ),
            (
                "geth",
                "vendor/go-ethereum/core/rawdb/accessors_chain.go",
                r"func WriteBlock\(db ethdb\.KeyValueWriter, block \*types\.Block\).*?WriteBody.*?WriteHeader.*?WriteAccessList",
                True,
                "Header, body, and BAL written in one atomic ethdb.Batch",
            ),
            (
                "besu",
                "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/chain/DefaultBlockchain.java",
                r"updater\.putBlockHeader\(hash.*?updater\.putBlockBody\(hash.*?updater\.putBlockAccessList\(hash.*?updater\.commit\(\);",
                True,
                "Header, body, BAL, receipts committed in one atomic BlockchainStorage.Updater",
            ),
            (
                "erigon",
                "vendor/erigon/execution/execmodule/inserters.go",
                r"rawdb\.WriteHeader\(blockOverlay.*?rawdb\.WriteRawBodyIfNotExists\(blockOverlay.*?rawdb\.WriteBlockAccessListBytes\(blockOverlay",
                True,
                "Header, TD, body, and BAL written in same overlay/MDBX flush",
            ),
            (
                "reth/evm2",
                "vendor/reth/crates/storage/provider/src/bal/rocksdb.rs",
                r"fn insert\(&self,\s*block:\s*NumHash,\s*bal:\s*RawBal\)\s*->\s*ProviderResult<\(\)>\s*\{\s*self\.buffer\.write\(\)\.insert\(block,\s*bal\);",
                True,
                "BAL buffered in memory on insert; canonical flush before commit, prune after commit",
            ),
            (
                "nethermind",
                "vendor/nethermind/src/Nethermind/Nethermind.Blockchain/BlockTree.cs",
                r"if \(block is not null\) _headerStore\.InsertDeferred\(header\);.*?_blockStore\.InsertDeferred\(block\);\s*_balStore\.InsertFromBlockDeferred\(block\);",
                True,
                "FIFO deferred queue writes header -> body -> BAL in strict order",
            ),
        ],
    ),
    (
        "Surface 4: Deep-reorg stale head state-root memo & known overlay bugs",
        [
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store.rs",
                r"state_root_on_disk:\s*ArcSwapOption<H256>",
                False,
                "LatestBlockHeader caches state_root_on_disk (cleared only in update())",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store.rs",
                r"pub fn install_overlay_for_reorg\(.*?self\.trie_commits\.bump_epoch\(\);",
                True,
                "install_overlay_for_reorg swaps trie_cache + bumps trie_commits epoch",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store.rs",
                r"pub fn abort_reorg\(&self\).*?self\.trie_commits\.bump_epoch\(\);",
                True,
                "abort_reorg wipes trie_cache + bumps trie_commits epoch",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/storage/store_reorg_known_bugs_tests.rs",
                r"U1: known bug|U2: known bug|U4: known bug",
                False,
                "Corroborating #[ignore] known-bug tests U1/U2/U4 checked in on main",
            ),
        ],
    ),
    (
        "Surface 5: eth_simulateV1 timestamp + 12 overflow handling",
        [
            (
                "ethrex",
                "vendor/ethrex/crates/blockchain/simulate.rs",
                r"prev_timestamp\s*\+\s*SIMULATED_BLOCK_TIME",
                False,
                "Unchecked u64 addition in blockchain/simulate.rs (BUG: wraps/panics)",
            ),
            (
                "ethrex",
                "vendor/ethrex/crates/networking/rpc/eth/simulate.rs",
                r"prev_timestamp\s*(\+=|\+)\s*12",
                False,
                "Unchecked u64 addition in rpc/eth/simulate.rs (BUG: wraps/panics)",
            ),
            (
                "geth",
                "vendor/go-ethereum/internal/ethapi/simulate.go",
                r"t\s*:?=\s*prevTimestamp\s*\+\s*timestampIncrement",
                False,
                "Unchecked Go uint64 addition (BUG: silent wraparound, no panic)",
            ),
            (
                "besu",
                "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/transaction/BlockStateCalls.java",
                r"if \(timestamp <= currentTimestamp\)",
                False,
                "Signed long wrap caught by post-addition monotonicity check (rejects)",
            ),
            (
                "erigon",
                "vendor/erigon/rpc/jsonrpc/eth_simulation.go",
                r"math\.SafeAdd\(prev,\s*timestampIncrement\)",
                False,
                "Explicit math.SafeAdd overflow check -> invalidBlockTimestampError",
            ),
            (
                "reth/evm2",
                "vendor/reth/crates/rpc/rpc-eth-types/src/simulate.rs",
                r"prev_timestamp\.checked_add\(timestamp_increment\)",
                False,
                "Explicit checked_add -> EthSimulateError::BlockTimestampInvalid",
            ),
            (
                "nethermind",
                "vendor/nethermind/src/Nethermind/Nethermind.JsonRpc/Modules/Eth/SimulateTxExecutor.cs",
                r"lastBlockTime\s*>\s*ulong\.MaxValue\s*-\s*_secondsPerSlot",
                False,
                "Explicit overflow guard -> DefaultTimeOverflow (BlockTimestampNotIncreased)",
            ),
        ],
    ),
]


def run_negative_invalidation_checks() -> tuple[int, int]:
    """Verify install_overlay_for_reorg & abort_reorg omit latest_block_header memo clear."""
    print("=== Surface 4b: Missing LatestBlockHeader invalidation checks ===\n")
    total = 0
    failures = 0
    for fn_name, pat, win in [
        ("install_overlay_for_reorg", r"pub fn install_overlay_for_reorg\(", 40),
        ("abort_reorg", r"pub fn abort_reorg\(&self\)", 25),
    ]:
        total += 1
        absent, lineno = check_absent_in_fn(
            "vendor/ethrex/crates/storage/store.rs",
            pat,
            win,
            r"latest_block_header|state_root_on_disk|forget_synced",
        )
        if absent and lineno is not None:
            print(
                f"  CONFIRMED  ethrex  {fn_name} (store.rs:{lineno}) never clears "
                f"latest_block_header.state_root_on_disk or known_synced"
            )
        else:
            failures += 1
            print(f"  FAIL       ethrex  unexpectedly found invalidation in {fn_name}")
    # Also confirm [profile.release] in ethrex Cargo.toml does not set overflow-checks = true
    total += 1
    absent_oc, rel_line = check_absent_in_fn(
        "vendor/ethrex/Cargo.toml",
        r"^\[profile\.release\]",
        5,
        r"overflow-checks\s*=\s*true",
    )
    if absent_oc and rel_line is not None:
        print(
            f"  CONFIRMED  ethrex  Cargo.toml:{rel_line} [profile.release] omits "
            f"overflow-checks = true (release builds silently wrap u64 addition)"
        )
    else:
        failures += 1
        print("  FAIL       ethrex  [profile.release] check failed")
    print()
    return total, failures


def run_logic_models() -> tuple[int, int]:
    """Executable pure-Python models of deterministic ethrex bugs M1, M2, M3."""
    print("=== Deterministic Logic Models (pure Python, no live client execution) ===\n")
    total = 0
    failures = 0

    # --- Model M1: CanonicalChainCache ring buffer ---
    total += 1
    slots = [(U64_MAX, ZERO_HASH) for _ in range(4096)]

    def cache_get(number: int) -> str | None:
        slot_num, slot_hash = slots[number % 4096]
        return slot_hash if slot_num == number else None

    def cache_remove(number: int) -> None:
        idx = number % 4096
        if slots[idx][0] == number:
            slots[idx] = (U64_MAX, ZERO_HASH)

    fresh_hit = cache_get(U64_MAX)
    # Populate slot 4095 with block 4095, then remove it (e.g. reorg / invalidate)
    slots[4095 % 4096] = (4095, "0x" + "ab" * 32)
    occupied_hit = cache_get(U64_MAX)
    cache_remove(4095)
    after_remove_hit = cache_get(U64_MAX)
    # BLOCKHASH guard: block_number < vm.env.block_number for u64
    blockhash_can_reach = any(U64_MAX < head for head in (0, 1, 256, U64_MAX))

    if (
        fresh_hit == ZERO_HASH
        and occupied_hit is None
        and after_remove_hit == ZERO_HASH
        and not blockhash_can_reach
    ):
        print("  PASS  M1 (CanonicalChainCache): get(u64::MAX) == Some(0x00..00) on fresh cache")
        print(f"        slot = u64::MAX % 4096 = {U64_MAX % 4096}; after block 4095 fill -> None;")
        print("        after remove(4095) -> Some(0x00..00) again; EVM BLOCKHASH guard blocks u64::MAX.")
    else:
        failures += 1
        print("  FAIL  M1 unexpected result")
    print()

    # --- Model M2: eth_simulateV1 u64 timestamp + 12 overflow ---
    total += 1
    shanghai_ts = 1681338455
    prague_ts = 1746612311
    cases = [U64_MAX - 10, U64_MAX]
    wrapped_outputs = []
    for prev_ts in cases:
        raw_sum = prev_ts + 12
        overflows = raw_sum > U64_MAX
        wrapped = raw_sum & U64_MAX
        downgraded_below_shanghai = wrapped < shanghai_ts
        downgraded_below_prague = wrapped < prague_ts
        wrapped_outputs.append(
            (prev_ts, wrapped, overflows, downgraded_below_shanghai, downgraded_below_prague)
        )
    if all(o and ds and dp and w < p for p, w, o, ds, dp in wrapped_outputs):
        print("  PASS  M2 (simulate.rs timestamp + 12 overflow):")
        for prev_ts, wrapped, _, _, _ in wrapped_outputs:
            print(
                f"        prev={prev_ts:#x} -> release wraps to {wrapped} (< prev, pre-Shanghai); "
                f"debug/release-fast panics."
            )
    else:
        failures += 1
        print("  FAIL  M2 unexpected result")
    print()

    # --- Model M3: LatestBlockHeaderCache::state_root_on_disk stale memo ---
    total += 1
    disk_root = "R_36"
    head_root = "R_100"
    trie_layers = {"R_100"}
    latest_head_root = head_root
    state_root_on_disk_memo: str | None = None
    disk_state_root_memo: str | None = disk_root

    def ground_truth_has_state_root(root: str) -> bool:
        return root == disk_root or root in trie_layers

    def has_state_root_memoized(root: str) -> bool:
        nonlocal state_root_on_disk_memo
        if state_root_on_disk_memo == root:
            return True
        ok = ground_truth_has_state_root(root)
        if ok and latest_head_root == root:
            state_root_on_disk_memo = root
        return ok

    # Step 1: eth_syncing / RPC caches R_100
    before = has_state_root_memoized(head_root)
    # Step 2: install_overlay_for_reorg + abort_reorg wipe trie_layers and bump_epoch()
    trie_layers.clear()
    disk_state_root_memo = None  # bump_epoch() clears TrieCommits::disk_state_root
    # NOTE: latest_block_header.state_root_on_disk is NOT cleared!
    truth_after = ground_truth_has_state_root(head_root)
    memo_after = has_state_root_memoized(head_root)

    if before is True and truth_after is False and memo_after is True and disk_state_root_memo is None:
        print("  PASS  M3 (deep-reorg stale head state-root memo):")
        print("        before abort: ground_truth=True,  has_state_root_memoized=True")
        print("        after  abort: ground_truth=False, has_state_root_memoized=True (STALE!),")
        print("                      disk_state_root=None (properly cleared by bump_epoch).")
    else:
        failures += 1
        print("  FAIL  M3 unexpected result")
    print()

    return total, failures


def main() -> int:
    total = 0
    failures = 0

    for section_title, checks in SOURCE_CHECKS:
        print(f"=== {section_title} ===\n")
        for client, rel_path, pattern, multiline, desc in checks:
            total += 1
            if multiline:
                hit = grep_multiline(rel_path, pattern)
                if hit:
                    lineno, snippet = hit
                    print(f"  PASS  {client:10}  {desc}")
                    print(f"        {rel_path}:{lineno}: {snippet}")
                else:
                    failures += 1
                    print(f"  FAIL  {client:10}  {desc} NOT FOUND in {rel_path}")
            else:
                hits = grep_regex(rel_path, pattern)
                if hits:
                    lineno, snippet = hits[0]
                    print(f"  PASS  {client:10}  {desc}")
                    print(f"        {rel_path}:{lineno}: {snippet}")
                else:
                    failures += 1
                    print(f"  FAIL  {client:10}  {desc} NOT FOUND in {rel_path}")
        print()

    t_neg, f_neg = run_negative_invalidation_checks()
    total += t_neg
    failures += f_neg

    t_mod, f_mod = run_logic_models()
    total += t_mod
    failures += f_mod

    print("=== Summary ===")
    print(f"Total checks: {total}  Failures: {failures}")
    print("Split verdict:")
    print("  Surfaces 1-4 (canonical-cache sentinel, FCU-lock cancellation,")
    print("    pre-commit witness/BAL writes, deep-reorg stale state-root memo): 1-vs-5 (ethrex)")
    print("  Surface 5 (eth_simulateV1 u64 timestamp + 12 overflow):             2-vs-4 (ethrex, geth)")
    print("Overall impact: contained (no deterministic L1 EVM state-root split;")
    print("  severe local CL-EL cancellation/reorg-state & RPC/P2P hardening gaps).")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
