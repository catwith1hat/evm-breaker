"""One-shot migration: <client>/ → vendor/<client>/ for vendored submodules.

Run from anywhere; the script locates the repo via its parent directory.

Steps:
  1. `git mv` each submodule into vendor/. Updates .gitmodules and the
     index entries automatically.
  2. Sweep markdown files: rewrite path-shaped references inside
     `single-backtick` code spans only. The regex handles three forms:
       <client>/...        →  vendor/<client>/...
       ./<client>(/...)?   →  ./vendor/<client>(/...)?
       ../<client>(/...)?  →  ../vendor/<client>(/...)?
     Bare `<client>` (no slash, no relative prefix) is left alone (those
     are name labels, not paths). A negative lookbehind for `vendor/`
     keeps the sweep idempotent.

Non-markdown path references (Cargo.toml `path = "..."` deps, shell
`$ROOT/<client>`, source `"../../<client>/..."` literals) are NOT swept
automatically because comments and string-literal labels in code files
collide with prose. The expected list (~12 hits across 4 files) is
hand-edited by the caller after running this script.

Likewise, code-block (triple-backtick) content in markdown is NOT swept
automatically — the few cases where a path appears in a code block are
hand-edited.

This script is one-shot. Delete in a follow-up commit after the move.
"""

from __future__ import annotations

import argparse
import logging
import re
import subprocess
import sys
from pathlib import Path


logger = logging.getLogger(__name__)

CLIENTS: tuple[str, ...] = (
    "besu", "erigon", "ethrex", "go-ethereum",
    "nethermind", "reth", "revm", "EIPs",
)

_CLIENTS_ALT = "|".join(CLIENTS)

# Anchored at the START of the span content (with optional leading
# whitespace). Two alternatives:
#   variant A: ./client or ../client  (relative path; the path-tail beyond
#              the client name is not captured — `\b` terminates the match).
#   variant B: client/                 (bare client at span start, with `/`
#              following — captured via lookahead to leave the slash in
#              place).
# Crucially, this only matches when the client name starts the span, so
# Java/CLR-package paths like `org/hyperledger/besu/evm/Foo.java` (where
# `besu` appears mid-path as a package directory, not as the submodule
# root) are NOT touched.
_INNER_RE = re.compile(
    r"^(\s*)"
    r"(?:"
    r"((?:\.\.?/)+)\b(" + _CLIENTS_ALT + r")(?=\b)"
    r"|"
    r"\b(" + _CLIENTS_ALT + r")(?=/)"
    r")"
)

_SPAN_RE = re.compile(r"`([^`]+)`")


def _inner_repl(m: re.Match[str]) -> str:
    leading = m.group(1)
    if m.group(2) is not None:  # variant A: ./client or ../client
        return f"{leading}{m.group(2)}vendor/{m.group(3)}"
    else:  # variant B: client/
        return f"{leading}vendor/{m.group(4)}"


def rewrite_md(text: str) -> str:
    """Rewrite client path references inside single-backtick spans only.

    Only the start of each span content is considered (with optional
    leading whitespace). Mid-span occurrences (e.g. Java package paths)
    are left alone.
    """
    def span_repl(m: re.Match[str]) -> str:
        content = m.group(1)
        new_content, n = _INNER_RE.subn(_inner_repl, content, count=1)
        return f"`{new_content}`" if n else m.group(0)
    return _SPAN_RE.sub(span_repl, text)


def list_tracked(root: Path) -> list[Path]:
    out = subprocess.run(
        ["git", "-C", str(root), "ls-files"],
        capture_output=True, text=True, check=True,
    )
    return [root / line for line in out.stdout.splitlines() if line]


def main() -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--dry-run", action="store_true",
                   help="print what would change without touching files")
    args = p.parse_args()

    logging.basicConfig(level=logging.INFO, format="%(levelname)s: %(message)s")

    here = Path(__file__).resolve().parent
    root = here.parent

    if (root / "vendor").exists() and any((root / "vendor").iterdir()):
        logger.error("'vendor/' already exists and is non-empty at %s — aborting",
                     root / "vendor")
        return 1

    missing = [c for c in CLIENTS if not (root / c).is_dir()]
    if missing:
        logger.error("missing top-level dirs: %s", missing)
        return 1

    logger.info("planning to move %d submodules into vendor/", len(CLIENTS))
    if args.dry_run:
        for c in CLIENTS:
            logger.info("DRY RUN: git mv %s vendor/%s", c, c)
    else:
        (root / "vendor").mkdir(exist_ok=True)
        for c in CLIENTS:
            subprocess.run(
                ["git", "-C", str(root), "mv", c, f"vendor/{c}"],
                check=True,
            )
        logger.info("moved %d submodules", len(CLIENTS))

    logger.info("sweeping markdown files (inside-backticks only)")
    md_changed: list[Path] = []
    for f in list_tracked(root):
        if not f.is_file() or f.suffix != ".md":
            continue
        try:
            text = f.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue
        new_text = rewrite_md(text)
        if new_text != text:
            md_changed.append(f)
            if not args.dry_run:
                f.write_text(new_text, encoding="utf-8")

    logger.info("%d markdown files %srewritten",
                len(md_changed), "would be " if args.dry_run else "")

    if args.dry_run:
        for f in md_changed[:10]:
            logger.info("  md   %s", f.relative_to(root))
        if len(md_changed) > 10:
            logger.info("  ... (%d more)", len(md_changed) - 10)
    else:
        logger.info(
            "done. Next: hand-edit non-md path references "
            "(driver/get_versions.sh, items/017/test-vectors/src/main.rs, "
            "items/094/probe/run.sh, items/099/fixture/Cargo.toml, plus the "
            "code-block in items/017/README.md), then run "
            "`git submodule sync` and `git submodule update --init`, "
            "validate, commit."
        )

    return 0


if __name__ == "__main__":
    sys.exit(main())
