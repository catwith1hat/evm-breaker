# Self-prompt: extract one WORKLOG.md item into its own directory

**Usage.** Replace `<N>` with the item number (e.g. `58`, `45a`). Run once per item.

---

Refactor WORKLOG.md item **#<N>** out of the monolithic log into its own directory. Work in `the repository root`.

## 1. Locate the item's content

- Find the item's heading in WORKLOG.md (`### <N>. <title>` or `### Item #<N>`).
- Find the item's end: either the next `### ` at the same depth or a `---` separator or the next `## ` section.
- Find any **Erigon-specific bullet** in the "Erigon v3.0.0-beta1-3506-gc17602c771 full source re-audit" section (lines ~1328+). Bullets are grouped by decade (`### Items #<X>–#<Y>`) — locate the bullet that mentions `#<N>`.
- Find any references to item #<N> elsewhere in WORKLOG.md (search `#<N>`, `item<N>`, `item #<N>`). These must be rewritten into links to the new directory so cross-references survive. The `## Divergences Observed` entries (D1–D7) cite source items as `(from #<N>)`; rewrite those too.

## 2. Gather associated source files

- Check if `item<N>/` already exists at the repo root. If so, treat it as the target directory (do not clobber — integrate).
- Check `test-vectors/` for files that look related (naming pattern or grep for `item<N>` / keywords from the item title).
- Grep the repo root for any untracked directories/files whose name contains `<N>` or a keyword from the item title (e.g. `ethrex_test*.json` for ethrex items, `verify_fork/` for confirmed forks).
- If the item references an external harness like "see `item<N>/src/bin/...`" inline, treat those paths as canonical and verify they exist.

## 3. Create the item directory and README.md

- `mkdir -p item<N>/` if needed.
- Write `item<N>/README.md` containing:
  - **YAML-ish header** with: item number, one-line title, status (`confirmed-forking` | `no-divergence` | `open` | `deferred`), date audited, client coverage list.
  - The full original body of the item from WORKLOG.md (per-client table, follow-ups, everything).
  - **An `## Erigon re-audit note` section** at the bottom containing the Erigon bullet extracted in step 1. If the bullet is empty/trivial ("matches geth"), still record it verbatim so the provenance is preserved.
  - Rewrite any `(see #X)` / `(cross-checks candidate #X.Y)` cross-references into relative links like `(see [item<X>/README.md](../item<X>/README.md))` — but only for items that already have their own directory; leave textual references to un-migrated items as-is.
  - If source files were moved in, add a `## Files` section listing each with a one-line purpose.
  - **If the body duplicates content from WORKLOG.md's `## Common Infrastructure & Conventions` section** (runner commands, client architectural-pattern summaries, EIP-definition boilerplate), trim that to a one-line reference: "follows standard audit convention (see WORKLOG.md §Common)". Keep the invariant truth in one place.

## 4. Move source files (not copy)

- Use `git mv` when files are tracked; If untracked, use plain `mv` and add to git commit. This preserves history where it exists.
- Do NOT move files that belong to other items — be conservative and leave a file in place if its ownership is ambiguous. Flag ambiguous files in the final report instead of guessing.

## 5. Update WORKLOG.md

- Replace the original item body (from `### <N>. …` to the next `### ` / `---` / `## `) with a **stub** of exactly this shape:

  ```
  ### <N>. <original title>

  **Status:** <confirmed-forking | no-divergence | open | deferred> — audited <YYYY-MM-DD>.
  <line 1: structural difference between clients being probed — what makes this interesting>
  <line 2: specific hypothesis / failure mode that would produce a fork>
  <line 3: what was checked and the outcome>
  See [item<N>/README.md](item<N>/README.md).
  ```

- Keep the `---` separator that followed the original item; don't collapse section boundaries.
- In the "Erigon full source re-audit" section, **remove** the bullet for item <N>. If removing the bullet empties an `### Items #X–#Y` subsection, leave an explicit `(all items migrated to per-item READMEs)` placeholder so the heading structure is preserved.
- Rewrite any in-WORKLOG cross-references to item <N> into `[item<N>](item<N>/README.md)` links.

## 6. Verification

- `grep -n "^### <N>\." WORKLOG.md` must return exactly one line (the stub).
- `ls item<N>/` must show `README.md` and any moved source files.
- `grep -c "#<N>" WORKLOG.md` before vs after — the count should drop only by the expected amount (item body + Erigon bullet + migrated cross-references).
- `git status` should show the moves as renames, not add/delete pairs, for tracked files.
- Do NOT run any builds, tests, or network operations — this is a pure refactor.


## 6. Git commit

Create a git commit with the changes.

## 7. Report

Report back in ≤150 words:
- Path of new `item<N>/README.md` and any source files moved.
- Status field chosen and why.
- Any ambiguous files left behind (step 4 flags).
- Any cross-references rewritten (step 5 last bullet).
- Line-count delta for WORKLOG.md.

**Do NOT start the next item.** Stop after one item so I can review before the next iteration.

