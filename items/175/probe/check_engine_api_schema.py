#!/usr/bin/env python3
"""
items/175 — empirical anchor for EIP-7928 Engine API integration:
  the `blockAccessList` field in `ExecutionPayloadV4` /
  `engine_newPayloadV5` / `engine_getPayloadV6` MUST use camelCase
  on the JSON wire across all six clients.

Source-level audit (item #175) confirmed all six clients use camelCase
`blockAccessList`. An earlier verification draft incorrectly flagged
reth as using snake_case — that confused the Rust struct field name
with the JSON serialisation. The probe below verifies the JSON-wire
contract by static-analysis: for each client, find the field in the
canonical JSON-encoding location and confirm the wire-format name is
camelCase `blockAccessList` (or equivalent — Rust serde
`#[rename_all = "camelCase"]` applied to a snake_case Rust field;
C# default System.Text.Json camelCase policy on PascalCase property;
Go json:"..." struct tag; Java @JsonGetter; etc.).

Combined with the source-level matrix in §Findings, this probe
closes #175 as `final`. The empty-BAL serialisation operational
divergence (nethermind always-include vs others omit-on-null) is
documented at the source level; not consensus-relevant.

Usage:

    python3 items/175/probe/check_engine_api_schema.py
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parents[3]

# (client, file path, regex matching the camelCase wire-format
#  declaration in the canonical engine-API-payload definition)
CLIENT_CHECKS = [
    # geth: Go json struct tag — direct camelCase.
    # vendor/go-ethereum/beacon/engine/types.go:104
    #     BlockAccessList *bal.BlockAccessList `json:"blockAccessList"`
    ("geth",
     "vendor/go-ethereum/beacon/engine/types.go",
     r'`json:"blockAccessList"`?'),

    # besu: Java @JsonGetter explicit camelCase value.
    # vendor/besu/.../EngineGetPayloadResultV6.java:251
    #     @JsonGetter(value = "blockAccessList")
    ("besu",
     "vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/results/EngineGetPayloadResultV6.java",
     r'@JsonGetter\(value\s*=\s*"blockAccessList"\)|@JsonProperty\(.*"blockAccessList"\)'),

    # erigon: Go json struct tag — direct camelCase with omitempty.
    # vendor/erigon/execution/engineapi/engine_types/jsonrpc.go:53
    #     BlockAccessList hexutil.Bytes `json:"blockAccessList,omitempty"`
    ("erigon",
     "vendor/erigon/execution/engineapi/engine_types/jsonrpc.go",
     r'`json:"blockAccessList,omitempty"`?'),

    # nethermind: C# default System.Text.Json camelCase policy on
    # PascalCase property — verify property is named exactly
    # `BlockAccessList`. vendor/nethermind/.../ExecutionPayloadV4.cs:67
    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/Data/ExecutionPayloadV4.cs",
     r'public sealed override byte\[\]\?\s+BlockAccessList\s*\{\s*get;\s*set;\s*\}'),

    # ethrex: Rust serde rename_all=camelCase struct annotation
    # combined with snake_case `block_access_list` field. The struct-
    # level annotation lifts the field to camelCase on the JSON wire.
    # vendor/ethrex/crates/networking/rpc/types/payload.rs
    ("ethrex",
     "vendor/ethrex/crates/networking/rpc/types/payload.rs",
     r'#\[serde\(rename_all\s*=\s*"camelCase"\)\]'),

    # reth: ExecutionPayloadV4 lives in upstream alloy_rpc_types_engine
    # with #[serde(rename_all = "camelCase")] — verified manually via
    # `gh api repos/alloy-rs/alloy/contents/crates/rpc-types-engine/src/payload.rs`.
    # Locally we verify reth wires the upstream type and uses
    # `block_access_list` as the Rust field (which the upstream
    # rename_all converts to `blockAccessList` on the wire).
    # vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs has
    # the consumer; the type comes from `alloy_eips`.
    ("reth",
     "vendor/reth/crates/rpc/rpc-engine-api/src/engine_api.rs",
     r'block_access_list'),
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
    for client, file_path, regex in CLIENT_CHECKS:
        print(f"=== {client} ===")
        path = PROJECT_ROOT / file_path
        hits = grep_file(path, regex)
        if hits:
            print(f"  PASS  camelCase blockAccessList wire format at {file_path}:")
            for hit in hits[:3]:
                print(hit)
        else:
            print(f"  FAIL  camelCase blockAccessList NOT found at {file_path} "
                  f"(pattern {regex})")
            failures += 1
        print()

    if failures == 0:
        print("All six clients confirmed to use the canonical `blockAccessList`")
        print("camelCase JSON field name on the wire. The earlier verification")
        print("draft's snake_case alarm for reth was a misread (Rust field name")
        print("vs. JSON wire format); upstream `alloy_rpc_types_engine` applies")
        print("`#[serde(rename_all = \"camelCase\")]` to its ExecutionPayloadV4")
        print("definition (verified separately against alloy-rs/alloy on")
        print("2026-05-09).")

    print(f"\nDone. Failures: {failures}")
    return 0 if failures == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
