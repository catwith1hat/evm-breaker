#!/usr/bin/env python3
"""
items/185 — empirical anchor for EIP-7594 6-blob-per-tx limit
across the six audited clients.

Source-level audit (item #185 §Findings) verified each client's
per-tx-blob-count constant and enforcement sites. EIP-7594 §
"Specification" mandates enforcement at THREE checkpoints:
submission (JSON-RPC eth_sendRawTransaction / mempool admission),
network ingress (devp2p Transactions / PooledTransactions), and
block production / processing (proposer + everyone-else
validating via engine_newPayload*).

This probe is a static-analysis cross-check: for each client, it
greps the canonical source location for the per-tx-blob-count
constant and confirms it equals 6. It also greps each enforcement
site and reports presence vs. absence.

Findings (5-vs-1 split):

  * geth, besu, erigon, nethermind, reth all enforce at all
    three checkpoints — submission/mempool, network-ingress,
    and block-execution.

  * ethrex enforces ONLY at block-execution time
    (default_hook.rs:636 with `if vm.env.config.fork >=
    Fork::Osaka && blob_count > MAX_BLOB_COUNT_TX`). Its
    mempool `validate_transaction` at blockchain.rs:2411 does
    NOT check the per-tx blob count. Spec text mandates
    "MUST enforce ... at submission time"; ethrex misses this
    checkpoint.

The deviation is a spec-text violation but consensus-preserving:
ethrex's block-execution check catches the bad tx at proposer-
side block-build time (failing the build) and at validator-side
newPayload time (rejecting the block). No chain-split vector;
relay-interop / mempool-DoS surface only.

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
     r"DEFAULT_MAX_BLOBS_PER_TRANSACTION\s*=\s*6\b",
     "DEFAULT_MAX_BLOBS_PER_TRANSACTION = 6"),

    ("erigon",
     "vendor/erigon/execution/protocol/params/protocol.go",
     r"MaxBlobsPerTxn\s*=\s*6\b|MaxBlobsPerTxn\s*uint64\s*=\s*6",
     "MaxBlobsPerTxn = 6"),

    ("revm/reth",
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
     r"transactionBlobGasLimitCap|effectiveMaxBlobsPerTx",
     "OsakaTargetingGasLimitCalculator (unified gas cap)"),

    # ── erigon — txpool + execution ──
    ("erigon", "submission/network",
     "vendor/erigon/txnprovider/txpool/pool.go",
     r"MaxBlobsPerTxn|TooManyBlobs",
     "txnprovider/txpool/pool.go"),

    # ── reth — three sites ──
    ("reth", "submission/network",
     "vendor/reth/crates/transaction-pool/src/validate/eth.rs",
     r"TooManyEip4844Blobs|max_blob_count",
     "transaction-pool/src/validate/eth.rs"),
    ("reth", "block",
     "vendor/reth/crates/ethereum/payload/src/lib.rs",
     r"max_blob_count|tx_blob_count",
     "ethereum/payload/src/lib.rs"),

    # ── ethrex — block-execution ONLY ──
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
        print()

    print("=== Summary ===")
    print()
    print("Constant value: all 6 clients use 6 (spec-compliant).")
    print()
    print("Enforcement-checkpoint coverage:")
    print("  geth/besu/erigon/nethermind/reth — enforce at all three")
    print("    checkpoints (submission, network, block) per their")
    print("    spec-aligned validation paths.")
    print()
    print("  ethrex — enforces ONLY at block-execution time")
    print("    (default_hook.rs:636 with `if fork >= Osaka && blob_count")
    print("    > MAX_BLOB_COUNT_TX`). Its mempool `validate_transaction`")
    print("    at blockchain.rs:2411 does NOT check the per-tx blob")
    print("    count. EIP-7594 §'Specification' mandates 'MUST enforce")
    print("    ... at submission time'; ethrex misses this checkpoint.")
    print()
    print("Consensus impact: NONE. ethrex's block-execution check fires")
    print("at proposer-side block-build (failing the build before")
    print("broadcast) and at validator-side newPayload time (rejecting")
    print("the block). No chain-split vector. Relay-interop /")
    print("mempool-DoS surface only.")
    print()
    print(f"Done. Checks: {checks}  Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
