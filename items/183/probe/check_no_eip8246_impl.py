#!/usr/bin/env python3
"""
items/183 — empirical anchor for EIP-8246 (remove SELFDESTRUCT burn):
  no client has shipped an implementation as of 2026-05-10.

EIP-8246 is at draft status, dated 2026-05-01, and was proposed for
Glamsterdam inclusion at ACDE #236 on 2026-05-07. None of the six
audited clients carries any EIP-8246-specific code path on the
current bal-devnet-6 branches.

This probe is the **negative-existence** witness: for each client,
grep the entire source tree (excluding test fixtures, EIPs vendor
directory, and lock files) for any reference to "EIP-8246" or
"8246" (in source-code contexts). Any hit would invalidate the
"no implementations yet" closing of this item.

If this probe ever returns a non-zero exit, item #183 must be
re-opened: a real implementation has landed somewhere and the
cross-client audit needs to re-run with concrete source mappings.

Combined with the source-level summary in #183 §Findings, this
closes the item as final WITH the explicit re-open trigger.

Run from repo root:

    python3 items/183/probe/check_no_eip8246_impl.py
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

# Patterns that would indicate EIP-8246-specific code. Plain "8246"
# alone is too noisy (block numbers, hex constants etc.); we scope
# to identifier-like contexts.
PATTERNS = [
    r"EIP[-_ ]?8246",
    r"eip[-_ ]?8246",
    r"Eip8246",
    r"\b8246\b.*[Ss]elf[Dd]estruct",  # contextual mention
    r"[Ss]elf[Dd]estruct.*\b8246\b",
]

# File-extension allowlist — restrict to source code, skip test
# fixtures / generated data / vendored EIP markdown.
SOURCE_EXTS = {
    ".go", ".java", ".rs", ".cs", ".py", ".ts", ".js",
    ".sol", ".kt", ".scala", ".cpp", ".c", ".h",
}

# Path components that mark non-source noise.
SKIP_COMPONENTS = {
    "testdata", "test_data", "fixtures", "node_modules",
    "target", "build", "out", "dist", ".git",
}


def relevant_file(path: Path) -> bool:
    if path.suffix.lower() not in SOURCE_EXTS:
        return False
    parts = set(path.parts)
    if parts & SKIP_COMPONENTS:
        return False
    return True


def grep_client(client: str, root: Path) -> list[str]:
    """Return file:line:matched-text for every hit in this client."""
    if not root.exists():
        return [f"  (vendor path missing: {root})"]
    hits: list[str] = []
    rxs = [re.compile(p) for p in PATTERNS]
    # Use git ls-files when available — much faster than walking the
    # whole tree.
    try:
        out = subprocess.run(
            ["git", "-C", str(root), "ls-files"],
            capture_output=True, text=True, check=True,
        )
        files = [root / line for line in out.stdout.splitlines() if line]
    except (subprocess.CalledProcessError, FileNotFoundError):
        # Fallback: walk filesystem.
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
          "EIP-8246 reference in source code\n")
    print(f"  patterns: {PATTERNS}\n")

    for client, rel in CLIENT_PATHS:
        root = PROJECT_ROOT / rel
        print(f"=== {client} ({rel}) ===")
        hits = grep_client(client, root)
        if not hits:
            print(f"  PASS  no EIP-8246 references")
        else:
            for hit in hits[:20]:
                print(hit)
            if len(hits) > 20:
                print(f"  ... ({len(hits) - 20} more)")
            print(f"  FAIL  found {len(hits)} reference(s) — "
                  f"re-open #183 and audit this implementation")
            total_hits += len(hits)
        print()

    print("Summary:")
    print(f"  total hits across all clients: {total_hits}")
    print()
    if total_hits == 0:
        print("Witnesses the precondition for closing #183: no client")
        print("has implemented EIP-8246 yet. The EIP is at draft status,")
        print("dated 2026-05-01, proposed for Glamsterdam inclusion at")
        print("ACDE #236 on 2026-05-07. Until at least one client lands")
        print("an implementation, no cross-client divergence exists.")
        print()
        print("Re-open trigger: this probe must be re-run on every")
        print("vendor refresh; any non-zero hit invalidates the audit's")
        print("'no divergence' framing and requires re-opening #183.")
        return 0
    else:
        print("REGRESSION: at least one client has implemented EIP-8246.")
        print("Item #183 must be re-opened — the cross-client audit")
        print("needs to re-run with concrete source mappings.")
        return 1


if __name__ == "__main__":
    sys.exit(main())
