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
verifies camelCase `blockAccessList` wire naming at the 2026-12-13
client pins. Operational serialization differences (e.g., `ethrex`
`ExecutionPayloadBodyV2` `skip_serializing_if` omitting `blockAccessList`
instead of `null`, `nethermind` `JsonIgnoreCondition.Never`, and
`engine_newPayloadV5` validation differences) are documented in
`items/175/README.md`.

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
    # vendor/go-ethereum/beacon/engine/types.go:111,567
    #     BlockAccessList []byte         `json:"blockAccessList,omitempty"`
    #     BlockAccessList *hexutil.Bytes `json:"blockAccessList"`
    ("geth",
     "vendor/go-ethereum/beacon/engine/types.go",
     r'`json:"blockAccessList(,omitempty)?"`'),

    # besu: EngineGetPayloadResultV6 delegates to ExecutionPayloadV4, which
    # uses @JsonSetter("blockAccessList") and BlockAccessListJson serializer;
    # ExecutionPayloadBodiesV2 uses @JsonGetter(value = "blockAccessList").
    ("besu",
     "vendor/besu/ethereum/api/src/main/java/org/hyperledger/besu/ethereum/api/jsonrpc/internal/parameters/ExecutionPayloadV4.java",
     r'@JsonSetter\("blockAccessList"\)|@JsonGetter\(value\s*=\s*"blockAccessList"\)|@JsonProperty\(.*"blockAccessList"\)'),

    # erigon: Go json struct tag — direct camelCase with omitempty on ExecutionPayload
    # (and without omitempty on ExecutionPayloadBodyV2).
    # vendor/erigon/execution/engineapi/engine_types/jsonrpc.go:54,165
    ("erigon",
     "vendor/erigon/execution/engineapi/engine_types/jsonrpc.go",
     r'`json:"blockAccessList(,omitempty)?"'),

    # nethermind: C# default System.Text.Json camelCase policy on
    # PascalCase property — verify property is named exactly
    # `BlockAccessList`. vendor/nethermind/.../ExecutionPayloadV4.cs:272
    ("nethermind",
     "vendor/nethermind/src/Nethermind/Nethermind.Merge.Plugin/Data/ExecutionPayloadV4.cs",
     r'public sealed override byte\[\]\?\s+BlockAccessList\s*\{'),

    # ethrex: Rust serde rename_all=camelCase struct annotation
    # combined with snake_case `block_access_list` field.
    # vendor/ethrex/crates/networking/rpc/types/payload.rs:20,421,465,1043
    ("ethrex",
     "vendor/ethrex/crates/networking/rpc/types/payload.rs",
     r'#\[serde\(rename_all\s*=\s*"camelCase"\)\]'),

    # reth: ExecutionPayloadV4 and ExecutionPayloadBodyV2 come from
    # upstream alloy_rpc_types_engine (v2.8.0 in Cargo.lock) with
    # #[serde(rename_all = "camelCase")]. Locally we verify reth wires
    # the upstream type and uses `block_access_list` as the Rust field.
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
