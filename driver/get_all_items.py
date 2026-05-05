"""Iterate over all work-item directories (item<N>[suffix]) in a project root."""

from __future__ import annotations

import re
from dataclasses import dataclass
from pathlib import Path
from typing import Iterator


ITEM_PATTERN = re.compile(r"^item(\d+)([a-z]*)$")


@dataclass(frozen=True, order=True)
class Item:
    """A work item directory. Ordered naturally by (number, suffix)."""
    number: int
    suffix: str
    path: Path

    @property
    def name(self) -> str:
        return self.path.name


def iter_items(root: Path | str) -> Iterator[Item]:
    """Yield every `item<N>[suffix]` directory directly under `root`.

    Yielded in numeric+lexicographic order, so item9 < item10 < item45 <
    item45a < item45b. Non-directories and unrelated entries are skipped.
    """
    root = Path(root)
    matched: list[Item] = []
    for entry in root.iterdir():
        if not entry.is_dir():
            continue
        m = ITEM_PATTERN.match(entry.name)
        if not m:
            continue
        matched.append(Item(number=int(m.group(1)), suffix=m.group(2), path=entry))
    matched.sort()
    yield from matched
