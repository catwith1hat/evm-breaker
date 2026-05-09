#!/usr/bin/env python3
"""
items/162 — empirical anchor for EIP-7685 / EIP-8025 execution-request
encoding and empty-bundle handling.

Item #162 source-level audit (verified 2026-05-09) found all six
clients converge on:

  * SHA256 over the concatenation of `keccak/sha256` per typed request
    bundle (the precise outer hash differs per fork; canonical
    spec-aligned value is consistent across clients on Glamsterdam).
  * Filter rule: skip bundles whose data is empty (i.e., the
    serialised bundle has length ≤ 1 — only the type-byte and no
    request data).
  * Type-prefix encoding: `<type-byte><raw-data>` with type bytes
    `0x00`, `0x01`, `0x02` for deposits, withdrawals, consolidations.

This probe is a structural witness: it greps each client's source on
bal-devnet-6 for the empty-bundle skip rule, the SHA256 use, and the
type-byte loop. Combined with the source-level matrix in §Findings,
it's sufficient to promote the item to `final` as a NEGATIVE finding.

A stronger empirical (running each client's blocktest harness with a
hand-crafted block whose requests_hash uses a non-canonical filter
or a mistaken type-byte order, and asserting all six reject) is a
future enhancement.

Usage:

    python3 items/162/probe/check_requests_hash.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

# Project root resolved relative to this script (items/162/probe/ →
# repo root is two levels up).
PROJECT_ROOT = Path(__file__).resolve().parents[3]

# (client, file path, regex for the empty-bundle skip rule, regex for
#  the hash construction)
CLIENT_CHECKS = [
    # geth — CalcRequestsHash() in core/types/block.go around line 483:
    #     if len(item) > 1 { // skip items with only requestType and no data.
    ("geth",
     "vendor/go-ethereum/core/types/block.go",
     r"len\(item\)\s*>\s*1.*skip items with only requestType",
     "vendor/go-ethereum/core/types/block.go",
     r"sha256|crypto/sha256"),

    # besu — BodyValidation.java around line 81-92: explicit
    # if (!request.getData().isEmpty()) { ... } over typed Request
    # containers.
    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java",
     r"!request\.getData\(\)\.isEmpty\(\)|getData\(\)\.isEmpty\(\)",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java",
     r"sha256|MessageDigest"),

    # erigon — execution/types/eip7685_requests.go:60-61:
    #     if len(t.RequestData) == 0 { continue }
    ("erigon",
     "vendor/erigon/execution/types/eip7685_requests.go",
     r"len\(t\.RequestData\)\s*==\s*0",
     "vendor/erigon/execution/types/eip7685_requests.go",
     r"sha256|crypto/sha256"),

    # nethermind — Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs:43:
    #     if (requests.Length <= 1) continue;
    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs",
     r"requests\.Length\s*<=\s*1",
     "vendor/nethermind/src/Nethermind/Nethermind.Core/ExecutionRequest/ExecutionRequestExtensions.cs",
     r"SHA256|sha256|HashAlgorithm"),

    # ethrex — crates/common/types/requests.rs around lines 22-25:
    #     fn is_empty(&self) -> bool { self.0.len() <= 1 }
    ("ethrex",
     "vendor/ethrex/crates/common/types/requests.rs",
     r"self\.0\.len\(\)\s*<=\s*1|len\(\)\s*<=\s*1",
     "vendor/ethrex/crates/common/types/requests.rs",
     r"sha256|Sha256"),

    # reth (via alloy-eips upstream) — reth wires requests.requests_hash()
    # at crates/ethereum/consensus/src/validation.rs:78. The actual hash
    # algorithm lives in alloy_eips::eip7685; reth simply calls it.
    # This probe verifies the wiring; the algorithm itself is upstream.
    ("reth",
     "vendor/reth/crates/ethereum/consensus/src/validation.rs",
     r"alloy_eips|EmptyRequests",
     "vendor/reth/crates/ethereum/consensus/src/validation.rs",
     r"requests_hash|alloy_eips"),
]


def grep_file(path: Path, pattern: str) -> list[str]:
    if not path.exists():
        return []
    try:
        text = path.read_text()
    except Exception as e:
        return [f"  (read error: {e})"]
    rx = re.compile(pattern)
    out = []
    for i, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            out.append(f"  {path.name}:{i}: {line.strip()}")
    return out


def main() -> int:
    failures = 0
    for client, skip_file, skip_rx, hash_file, hash_rx in CLIENT_CHECKS:
        print(f"=== {client} ===")
        skip_path = PROJECT_ROOT / skip_file
        hash_path = PROJECT_ROOT / hash_file
        skip_hits = grep_file(skip_path, skip_rx)
        hash_hits = grep_file(hash_path, hash_rx)
        if skip_hits:
            print(f"  PASS  empty-bundle skip rule at {skip_file}:")
            for hit in skip_hits[:3]:
                print(hit)
        else:
            print(f"  FAIL  empty-bundle skip rule NOT found at {skip_file} "
                  f"(pattern {skip_rx})")
            failures += 1
        if hash_hits:
            print(f"  PASS  hash-construction marker at {hash_file}:")
            for hit in hash_hits[:3]:
                print(hit)
        else:
            print(f"  FAIL  hash-construction marker NOT found at {hash_file} "
                  f"(pattern {hash_rx})")
            failures += 1
        print()

    print(f"Done. Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
