"""One-shot migration: itemN[suffix]/ → items/0NN[suffix]/.

Run from anywhere (the script locates the repo via its parent directory).

Steps:
  1. Build the rename map for top-level itemN[suffix]/ directories.
  2. mkdir -p items/, then `git mv` each entry to its 3-digit zero-padded
     slot under items/.
  3. Sweep tracked files for `\\bitem(\\d+)([a-z]*)/` (strict trailing
     slash — only path references match) and rewrite to `items/0NN[suffix]/`.

Pure renames in step 2 (no content changes), so git records them as
renames in the resulting commit. Step 3 rewrites in-place.

Use --dry-run first to inspect the plan without touching anything.

This script is intentionally one-shot. After the migration lands, it
should be removed in a follow-up commit.
"""

from __future__ import annotations

import argparse
import logging
import re
import subprocess
import sys
from pathlib import Path


logger = logging.getLogger(__name__)

ITEM_DIR_RE = re.compile(r"^item(\d+)([a-z]*)$")
PATH_REF_RE = re.compile(r"\bitem(\d+)([a-z]*)/")


def find_item_dirs(root: Path) -> list[tuple[Path, Path]]:
    """Discover top-level item directories and compute their target slots."""
    pairs: list[tuple[Path, Path]] = []
    for entry in root.iterdir():
        if not entry.is_dir():
            continue
        m = ITEM_DIR_RE.match(entry.name)
        if not m:
            continue
        num = int(m.group(1))
        suffix = m.group(2)
        dst = root / "items" / f"{num:03d}{suffix}"
        pairs.append((entry, dst))
    pairs.sort(key=lambda p: int(ITEM_DIR_RE.match(p[0].name).group(1)))  # type: ignore[union-attr]
    return pairs


def build_rewrite_map(pairs: list[tuple[Path, Path]]) -> dict[str, str]:
    """Map 'itemN[suffix]/' → 'items/0NN[suffix]/'."""
    return {f"{src.name}/": f"items/{dst.name}/" for src, dst in pairs}


def list_tracked(root: Path) -> list[Path]:
    out = subprocess.run(
        ["git", "-C", str(root), "ls-files"],
        capture_output=True, text=True, check=True,
    )
    return [root / line for line in out.stdout.splitlines() if line]


def rewrite_text(text: str, rmap: dict[str, str]) -> str:
    def repl(m: re.Match[str]) -> str:
        full = m.group(0)
        return rmap.get(full, full)
    return PATH_REF_RE.sub(repl, text)


def main() -> int:
    p = argparse.ArgumentParser()
    p.add_argument("--dry-run", action="store_true",
                   help="print what would change without touching files")
    args = p.parse_args()

    logging.basicConfig(level=logging.INFO, format="%(levelname)s: %(message)s")

    here = Path(__file__).resolve().parent
    root = here.parent

    if (root / "items").exists() and any((root / "items").iterdir()):
        logger.error("'items/' already exists and is non-empty at %s — aborting",
                     root / "items")
        return 1

    pairs = find_item_dirs(root)
    if not pairs:
        logger.error("no item directories found under %s", root)
        return 1
    logger.info("found %d item directories to rename", len(pairs))

    rmap = build_rewrite_map(pairs)

    if args.dry_run:
        logger.info("DRY RUN — first 5 renames:")
        for src, dst in pairs[:5]:
            logger.info("  %s/ → %s/", src.name, dst.relative_to(root))
        logger.info("  ... (%d more)", max(0, len(pairs) - 5))
    else:
        (root / "items").mkdir(exist_ok=True)
        for src, dst in pairs:
            subprocess.run(
                ["git", "-C", str(root), "mv",
                 str(src.relative_to(root)),
                 str(dst.relative_to(root))],
                check=True,
            )
        logger.info("renamed %d directories", len(pairs))

    logger.info("sweeping tracked files for path references")
    tracked = list_tracked(root)
    changed: list[Path] = []
    for f in tracked:
        if not f.is_file():
            continue
        try:
            text = f.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue  # binary
        new_text = rewrite_text(text, rmap)
        if new_text != text:
            changed.append(f)
            if not args.dry_run:
                f.write_text(new_text, encoding="utf-8")
    logger.info("%d files %srewritten", len(changed),
                "would be " if args.dry_run else "")
    if args.dry_run:
        for f in changed[:10]:
            logger.info("  %s", f.relative_to(root))
        if len(changed) > 10:
            logger.info("  ... (%d more)", len(changed) - 10)
    else:
        logger.info("done. Next: update Tier-A tooling, validate, commit.")

    return 0


if __name__ == "__main__":
    sys.exit(main())
