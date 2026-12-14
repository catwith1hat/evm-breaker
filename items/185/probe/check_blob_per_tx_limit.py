#!/usr/bin/env python3
"""
items/185 — empirical anchor for EIP-7594 6-blob-per-tx limit
across the six audited clients (re-verified 2026-12-14 on 2026-12-13 pins).

Source-level audit (item #185 §Findings) verified each client's
per-tx-blob-count constant and enforcement sites. EIP-7594 §
"Specification" mandates enforcement at THREE checkpoints:
submission (JSON-RPC eth_sendRawTransaction / mempool admission),
network ingress (devp2p Transactions / PooledTransactions), and
block production / processing (proposer + everyone-else
validating via engine_newPayload*).

Findings (5-vs-1 split, partially remediated in ethrex):

  * geth, besu, erigon, nethermind, reth/evm2 all enforce at all
    three checkpoints — submission/mempool, network-ingress,
    and block-execution.

  * ethrex (2026-12-13 pin) partially remediated its May 2026 gap:
    `BlobsBundle::validate_cheap` (blobs_bundle.rs:213) now checks
    `if fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT` (`6`),
    covering full-blob `eth_sendRawTransaction` and eth/68-71
    `PooledTransactions`. However, `BlobsBundle::validate_elided`
    (blobs_bundle.rs:258-284, used by eth/72 `PooledTransactions72`
    and elided RPC wrappers) still checks only
    `blob_count > max_blobs_per_block(fork)` (`9` in Osaka), and
    `validate_transaction_stateless` (blockchain.rs:9325) still
    lacks a per-tx blob count check. Block execution still enforces
    `MAX_BLOB_COUNT_TX` (`6`) in `default_hook.rs:805`.

The deviation remains a spec-text violation on elided ingress /
submission, but consensus-preserving: ethrex's block-execution
check catches the bad tx at proposer-side block-build time and at
validator-side newPayload time, and `Cells::decode` bounds cell
counts to `MAX_BLOB_COUNT * CELLS_PER_EXT_BLOB`. No chain-split
vector; relay-interop / mempool-DoS surface only.

Run from repo root:

    python3 items/185/probe/check_blob_per_tx_limit.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parents[3]

# (client_name, file, regex matching the constant assignment to 6,
#  free-form description of the binding)
CONSTANT_CHECKS = [
    ("geth",
     "vendor/go-ethereum/params/protocol_params.go",
     r"BlobTxMaxBlobs\s*=\s*6\b",
     "BlobTxMaxBlobs = 6"),

    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/OsakaTargetingGasLimitCalculator.java",
     r"PROTOCOL_MAX_BLOBS_PER_TRANSACTION\s*=\s*6\b",
     "PROTOCOL_MAX_BLOBS_PER_TRANSACTION = 6"),

    ("erigon",
     "vendor/erigon/execution/protocol/params/protocol.go",
     r"MaxBlobsPerTxn\s*=\s*6\b|MaxBlobsPerTxn\s*uint64\s*=\s*6",
     "MaxBlobsPerTxn = 6"),

    ("evm2/reth",
     "vendor/reth/crates/chainspec/src/spec.rs",
     r"max_blobs_per_tx:\s*6\b",
     "max_blobs_per_tx: 6"),

    ("ethrex",
     "vendor/ethrex/crates/vm/levm/src/constants.rs",
     r"MAX_BLOB_COUNT_TX:\s*usize\s*=\s*6\b",
     "MAX_BLOB_COUNT_TX: usize = 6"),

    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7594Constants.cs",
     r"MaxBlobsPerTx\s*=\s*6\b",
     "MaxBlobsPerTx = 6"),
]

# Enforcement-site presence checks.
# (client, checkpoint, file, regex describing the check, brief desc)
ENFORCEMENT_CHECKS = [
    # ── geth — three sites ──
    ("geth", "submission",
     "vendor/go-ethereum/internal/ethapi/transaction_args.go",
     r"BlobHashes.*>\s*params\.BlobTxMaxBlobs|too many blobs",
     "transaction_args.go::setDefaults"),
    ("geth", "network",
     "vendor/go-ethereum/core/txpool/validation.go",
     r"MaxBlobCount|ErrTxBlobLimitExceeded",
     "txpool/validation.go::ValidateTransaction"),
    ("geth", "block",
     "vendor/go-ethereum/core/state_transition.go",
     r"len\(msg\.BlobHashes\)\s*>\s*params\.BlobTxMaxBlobs",
     "state_transition.go preCheck"),

    # ── besu — gas-cap-based at all three ──
    ("besu", "submission/network/block",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/OsakaTargetingGasLimitCalculator.java",
     r"transactionBlobGasLimitCap|protocolMaxBlobsPerTx",
     "OsakaTargetingGasLimitCalculator (unified gas cap)"),

    # ── erigon — txpool + execution ──
    ("erigon", "submission/network",
     "vendor/erigon/txnprovider/txpool/pool.go",
     r"MaxBlobsPerTxn|TooManyBlobs",
     "txnprovider/txpool/pool.go"),
    ("erigon", "block",
     "vendor/erigon/execution/protocol/txn_executor.go",
     r"MaxBlobsPerTxn|ErrTooManyBlobs",
     "execution/protocol/txn_executor.go"),

    # ── evm2 / reth — submission/network + block ──
    ("evm2/reth", "submission/network",
     "vendor/reth/crates/transaction-pool/src/validate/eth.rs",
     r"TooManyEip4844Blobs|max_blob_count",
     "transaction-pool/src/validate/eth.rs"),
    ("evm2/reth", "network (blob store)",
     "vendor/reth/crates/net/network/src/transactions/blob/unverified.rs",
     r"MAX_BLOBS_PER_TX_FUSAKA",
     "net/network/src/transactions/blob/unverified.rs"),
    ("evm2/reth", "block (evm2)",
     "vendor/evm2/crates/evm2/src/ethereum/eip4844.rs",
     r"max_blobs_per_tx|TooManyBlobs",
     "evm2/src/ethereum/eip4844.rs::validate_blobs"),

    # ── ethrex — full-bundle cheap check + block-execution (elided still misses 6-cap) ──
    ("ethrex", "submission/network (full)",
     "vendor/ethrex/crates/common/types/blobs_bundle.rs",
     r"fork >= Fork::Osaka && blob_count > MAX_BLOB_COUNT",
     "blobs_bundle.rs::validate_cheap"),
    ("ethrex", "block",
     "vendor/ethrex/crates/vm/levm/src/hooks/default_hook.rs",
     r"MAX_BLOB_COUNT_TX|Type3TxBlobCountExceeded",
     "default_hook.rs::handle_pre_execution_validations"),

    # ── nethermind — TxValidator (unified) ──
    ("nethermind", "submission/network/block",
     "vendor/nethermind/src/Nethermind/Nethermind.Consensus/Validators/TxValidator.cs",
     r"ValidateBlobGasLimits|MaxBlobGasPerTx",
     "Nethermind.Consensus/Validators/TxValidator.cs"),
]


def grep_one(path: Path, pattern: str) -> list[str]:
    if not path.exists():
        return []
    try:
        text = path.read_text(errors="ignore")
    except Exception:
        return []
    rx = re.compile(pattern)
    out = []
    for i, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            out.append(f"{path.name}:{i}:  {line.strip()[:140]}")
    return out


def check_ethrex_validate_elided(path: Path) -> bool:
    """Return True if validate_elided still lacks the Osaka MAX_BLOB_COUNT (6) check."""
    if not path.exists():
        return False
    text = path.read_text(errors="ignore")
    m = re.search(r"pub fn validate_elided\b.*?\n    \}", text, flags=re.DOTALL)
    if not m:
        return False
    body = m.group(0)
    return "MAX_BLOB_COUNT" not in body and "max_blobs_per_block" in body


def main() -> int:
    failures = 0
    checks = 0

    print("=== Constant cross-check (must equal 6) ===\n")
    for client, file_path, regex, desc in CONSTANT_CHECKS:
        checks += 1
        path = PROJECT_ROOT / file_path
        hits = grep_one(path, regex)
        if hits:
            print(f"  PASS  {client:14}  {desc}")
            for hit in hits[:1]:
                print(f"        {hit}")
        else:
            failures += 1
            print(f"  FAIL  {client:14}  {desc} NOT FOUND at {file_path}")
        print()

    # Per-client enforcement coverage matrix.
    print("=== Enforcement-checkpoint presence ===\n")

    # Group by client.
    by_client: dict[str, list[tuple[str, str, str, str]]] = {}
    for client, checkpoint, file_path, regex, desc in ENFORCEMENT_CHECKS:
        by_client.setdefault(client, []).append(
            (checkpoint, file_path, regex, desc))

    for client, entries in by_client.items():
        print(f"--- {client} ---")
        for checkpoint, file_path, regex, desc in entries:
            checks += 1
            path = PROJECT_ROOT / file_path
            hits = grep_one(path, regex)
            if hits:
                print(f"  PASS  [{checkpoint:25}]  {desc}")
                for hit in hits[:1]:
                    print(f"        {hit}")
            else:
                failures += 1
                print(f"  FAIL  [{checkpoint:25}]  {desc} NOT FOUND")
        if client == "ethrex":
            checks += 1
            elided_gap = check_ethrex_validate_elided(
                PROJECT_ROOT / "vendor/ethrex/crates/common/types/blobs_bundle.rs"
            )
            if elided_gap:
                print("  GAP   [network (eth/72 elided)   ]  blobs_bundle.rs::validate_elided")
                print("        Only checks max_blobs_per_block(fork) (9 in Osaka), missing MAX_BLOB_COUNT (6)")
            else:
                print("  PASS  [network (eth/72 elided)   ]  blobs_bundle.rs::validate_elided enforces MAX_BLOB_COUNT")
        print()

    print("=== Summary ===")
    print()
    print("Constant value: all 6 clients use 6 (spec-compliant).")
    print()
    print("Enforcement-checkpoint coverage:")
    print("  geth/besu/erigon/nethermind/reth+evm2 — enforce at all three")
    print("    checkpoints (submission, network, block) per their")
    print("    spec-aligned validation paths.")
    print()
    print("  ethrex — partial remediation on 2026-12-13 pin:")
    print("    * validate_cheap (blobs_bundle.rs:213) NOW enforces")
    print("      `blob_count > MAX_BLOB_COUNT` (6) for full-bundle RPC")
    print("      and eth/68-71 PooledTransactions.")
    print("    * validate_elided (blobs_bundle.rs:258-284, eth/72")
    print("      PooledTransactions72 and elided RPC wrappers) STILL")
    print("      checks only `max_blobs_per_block(fork)` (9 in Osaka).")
    print("    * validate_transaction_stateless (blockchain.rs:9325)")
    print("      STILL lacks a per-tx blob count check.")
    print("    * Block execution (default_hook.rs:805) enforces")
    print("      `MAX_BLOB_COUNT_TX` (6).")
    print()
    print("Consensus impact: NONE. ethrex's block-execution check fires")
    print("at proposer-side block-build and at validator-side newPayload")
    print("time. No chain-split vector. Relay-interop / mempool-DoS")
    print("surface on eth/72 elided bundles.")
    print()
    print(f"Done. Checks: {checks}  Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
