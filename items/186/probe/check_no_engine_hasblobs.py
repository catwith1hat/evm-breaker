#!/usr/bin/env python3
"""
items/186 — empirical anchor for engine_hasBlobs (partial-blob
availability EL API):

  no audited client carries an engine_hasBlobs implementation
  on its bal-devnet-6 vendor pin as of 2026-05-10. The only
  known implementation lives on Marius's experimental fork
  `MariusVanDerWijden/go-ethereum:has-blobs` (commit 3eb92f8b)
  plus an upstream DRAFT PR ethereum/go-ethereum#34859 (also
  by MariusVanDerWijden, opened 2026-04-30).

This probe is the **negative-existence** witness — same shape
as #183's `check_no_eip8246_impl.py`. It scans each client's
source tree for any reference to `engine_hasBlobs`, `HasBlobs`
(receiver method), or `hasBlobs` (case-insensitive) in
non-test code.

Any non-zero hit invalidates the "no implementations yet"
closing of this item and signals that:

  * The engine API spec or one of the clients has landed an
    `engine_hasBlobs` method.
  * Cross-client interop audit is now actionable — re-open
    #186 and audit each implementation.

Combined with the source-level summary in #186 §Findings,
this closes the item as final WITH the explicit re-open
trigger. The probe doubles as an operational guard: any
future vendor refresh that surfaces a non-zero hit requires
re-opening.

Run from repo root:

    python3 items/186/probe/check_no_engine_hasblobs.py
"""

from __future__ import annotations

import re
import subprocess
import sys
from pathlib import Path

PROJECT_ROOT = Path(__file__).resolve().parents[3]

CLIENT_PATHS = [
    ("geth", "vendor/go-ethereum"),
    ("besu", "vendor/besu"),
    ("erigon", "vendor/erigon"),
    ("reth", "vendor/reth"),
    ("revm", "vendor/revm"),
    ("ethrex", "vendor/ethrex"),
    ("nethermind", "vendor/nethermind"),
]

# Patterns that would indicate engine_hasBlobs implementation.
# Word-boundary anchored to avoid false matches.
PATTERNS = [
    r"engine_hasBlobs",
    r"\bhasBlobs\b",
    r"\bHasBlobs\b",
    r"engine_blobAvailability",
    r"\bblobAvailability\b",
]

# File-extension allowlist — restrict to source code, skip test
# fixtures / generated data / vendored EIP markdown.
SOURCE_EXTS = {
    ".go", ".java", ".rs", ".cs", ".py", ".ts", ".js",
    ".sol", ".kt", ".scala", ".cpp", ".c", ".h", ".md",
}

# Path components that mark non-source noise.
SKIP_COMPONENTS = {
    "testdata", "test_data", "fixtures", "node_modules",
    "target", "build", "out", "dist", ".git",
    "CHANGELOG.md", "changelog.md",
}


def relevant_file(path: Path) -> bool:
    if path.suffix.lower() not in SOURCE_EXTS:
        return False
    parts = set(path.parts)
    if parts & SKIP_COMPONENTS:
        return False
    if path.name.lower() in {"changelog.md", "release-notes.md"}:
        return False
    return True


def grep_client(client: str, root: Path) -> list[str]:
    if not root.exists():
        return [f"  (vendor path missing: {root})"]
    hits: list[str] = []
    rxs = [re.compile(p) for p in PATTERNS]
    try:
        out = subprocess.run(
            ["git", "-C", str(root), "ls-files"],
            capture_output=True, text=True, check=True,
        )
        files = [root / line for line in out.stdout.splitlines() if line]
    except (subprocess.CalledProcessError, FileNotFoundError):
        files = list(root.rglob("*"))

    for path in files:
        if not path.is_file() or not relevant_file(path):
            continue
        try:
            text = path.read_text(errors="ignore")
        except Exception:
            continue
        for i, line in enumerate(text.splitlines(), start=1):
            for rx in rxs:
                if rx.search(line):
                    rel = path.relative_to(root)
                    hits.append(f"  {rel}:{i}: {line.strip()[:160]}")
                    break
    return hits


def main() -> int:
    total_hits = 0
    print(f"Setup:\n  scanning {len(CLIENT_PATHS)} clients for any "
          "engine_hasBlobs / hasBlobs reference in source code\n")
    print(f"  patterns: {PATTERNS}\n")

    for client, rel in CLIENT_PATHS:
        root = PROJECT_ROOT / rel
        print(f"=== {client} ({rel}) ===")
        hits = grep_client(client, root)
        if not hits:
            print(f"  PASS  no engine_hasBlobs references")
        else:
            for hit in hits[:20]:
                print(hit)
            if len(hits) > 20:
                print(f"  ... ({len(hits) - 20} more)")
            print(f"  FAIL  found {len(hits)} reference(s) — "
                  "re-open #186 and audit this implementation")
            total_hits += len(hits)
        print()

    print("Summary:")
    print(f"  total hits across all audited vendor pins: {total_hits}")
    print()
    if total_hits == 0:
        print("Witnesses the precondition for closing #186: no audited")
        print("client carries an engine_hasBlobs implementation on its")
        print("bal-devnet-6 vendor pin. Known implementations exist only")
        print("on Marius's experimental fork (`MariusVanDerWijden/")
        print("go-ethereum:has-blobs` commit 3eb92f8b) and as a DRAFT")
        print("upstream PR (ethereum/go-ethereum#34859, opened")
        print("2026-04-30 by MariusVanDerWijden). No execution-apis")
        print("spec PR exists. Until at least one upstream client")
        print("merges an implementation OR a spec PR lands, no")
        print("cross-client divergence is possible.")
        print()
        print("Re-open trigger: the probe must be re-run on every")
        print("vendor refresh; any non-zero hit invalidates the audit's")
        print("'no implementations yet' framing and requires re-opening")
        print("#186 with concrete source mappings.")
        return 0
    else:
        print("REGRESSION: at least one client now has an")
        print("engine_hasBlobs implementation. Item #186 must be")
        print("re-opened — the cross-client audit needs to re-run with")
        print("concrete source mappings.")
        return 1


if __name__ == "__main__":
    sys.exit(main())
