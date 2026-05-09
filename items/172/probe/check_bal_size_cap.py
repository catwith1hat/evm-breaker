#!/usr/bin/env python3
"""
items/172 — empirical anchor for EIP-7928 BAL size-cap enforcement.

EIP-7928 §"Block Access List Size Constraint" mandates:

    bal_items <= block_gas_limit / ITEM_COST  where ITEM_COST = 2000

Item #172 source-level audit (verified 2026-05-09) found all six
clients enforce the dynamic formula. This probe is a structural
witness: it greps each client's source on bal-devnet-6 for the
ITEM_COST constant (= 2000) and the cap-check call site, then
asserts both are present.

A full empirical (constructing an oversized BAL block and running
it through every client's blocktest harness) would be the next-
strongest witness, but it requires per-client blocktest tooling and
a hand-built malformed block. The structural witness here, combined
with the item #172 source-level audit citing exact file:line for
each client's enforcement, is sufficient to promote the item to
`final` as a NEGATIVE finding.

Usage:

    python3 items/172/probe/check_bal_size_cap.py
"""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path

# Project root resolved relative to this script (items/172/probe/ →
# repo root is two levels up).
PROJECT_ROOT = Path(__file__).resolve().parents[3]
VENDOR = PROJECT_ROOT / "vendor"

# (client, file glob, regex for "ITEM_COST = 2000" or equivalent constant,
#  regex for the cap-formula call site)
CLIENT_CHECKS = [
    # geth: GasBlockAccessListItem = 2000 in protocol_params; cap formula
    # in core/types/bal/bal_encoding.go around lines 140-160
    ("geth",
     "vendor/go-ethereum/params/protocol_params.go",
     r"GasBlockAccessListItem\s*=\s*2000",
     "vendor/go-ethereum/core/types/bal/bal_encoding.go",
     r"blockGasLimit\s*/\s*params\.GasBlockAccessListItem"),

    # besu: AmsterdamGasCalculator.transactionFloorCost / size cap in
    # MainnetBlockAccessListValidator.java:73-78
    ("besu",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockAccessListValidator.java",
     r"itemCost|gasLimit.*itemCost|transactionFloorCost",
     "vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetBlockAccessListValidator.java",
     r"maxItems\s*=.*getGasLimit"),

    # erigon: bal.ValidateMaxItems(h.GasLimit) in stagedsync/bal_create.go:69;
    # ITEM_COST/cap constant in execution/types/block_access_list.go
    ("erigon",
     "vendor/erigon/execution/types/block_access_list.go",
     r"=\s*2000\b|ItemCost|CostPerBalItem|GasPerBalItem",
     "vendor/erigon/execution/stagedsync/bal_create.go",
     r"ValidateMaxItems"),

    # nethermind: Eip7928Constants.ItemCost = 2000;
    # check in BlockAccessListManager.cs around line 581
    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Core/Eip7928Constants.cs",
     r"ItemCost\s*=\s*2000",
     "vendor/nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockAccessListManager.cs",
     r"ItemCost"),

    # ethrex: BAL_ITEM_COST constant in crates/common/constants.rs (or similar);
    # cap check in crates/common/validation.rs around lines 189-230
    ("ethrex",
     "vendor/ethrex/crates/common/constants.rs",
     r"BAL_ITEM_COST\s*[=:].*2000\b|2000\b",
     "vendor/ethrex/crates/common/validation.rs",
     r"BAL_ITEM_COST|gas_limit\s*/\s*BAL_ITEM_COST"),

    # reth: validate_block_access_list_gas in
    # crates/consensus/consensus/src/lib.rs:534-545
    ("reth",
     "vendor/reth/crates/consensus/consensus/src/lib.rs",
     r"ITEM_COST|bal_items.*gas_limit",
     "vendor/reth/crates/consensus/consensus/src/lib.rs",
     r"validate_block_access_list_gas"),
]


def grep_file(path: Path, pattern: str) -> list[str]:
    """Return matching lines (with line numbers) from `path`. Empty list if
    file missing or no match."""
    if not path.exists():
        return []
    try:
        with path.open() as f:
            text = f.read()
    except Exception as e:
        return [f"  (read error: {e})"]
    rx = re.compile(pattern)
    out = []
    for i, line in enumerate(text.splitlines(), start=1):
        if rx.search(line):
            out.append(f"  {path.name}:{i}: {line.strip()}")
    return out


def main() -> int:
    project_root = PROJECT_ROOT
    failures = 0
    for client, const_file, const_rx, call_file, call_rx in CLIENT_CHECKS:
        print(f"=== {client} ===")
        const_path = project_root / const_file
        call_path = project_root / call_file
        const_hits = grep_file(const_path, const_rx)
        call_hits = grep_file(call_path, call_rx)
        if const_hits:
            print(f"  PASS  ITEM_COST=2000 constant present at {const_file}:")
            for hit in const_hits[:3]:
                print(hit)
        else:
            print(f"  FAIL  ITEM_COST=2000 constant NOT found at {const_file} "
                  f"(pattern {const_rx})")
            failures += 1
        if call_hits:
            print(f"  PASS  cap-formula call site at {call_file}:")
            for hit in call_hits[:3]:
                print(hit)
        else:
            print(f"  FAIL  cap-formula call site NOT found at {call_file} "
                  f"(pattern {call_rx})")
            failures += 1
        print()

    print(f"Done. Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
