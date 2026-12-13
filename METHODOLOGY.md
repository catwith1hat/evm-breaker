# Methodology — reproducing the evm-breaker cross-client audit

This file captures the **prompts** and **process** that drive the audit, so a fresh
operator (or a fresh agent session) can pick up where the trail stopped and produce
artifacts in the same shape as items #79–#86.

The audit itself is described in [AGENTS.md](./AGENTS.md). This file documents how the
work is *driven* — the prompt templates, the repository conventions they assume, and the
human-in-the-loop pacing.

---

## 0. Repository assumptions

Before any prompt fires, the working tree must contain:

- All six client trees as siblings of this file: `vendor/evm2/` (and `vendor/reth/`, replacing legacy `vendor/revm/`), `vendor/go-ethereum/`, `vendor/erigon/`,
  `vendor/besu/`, `vendor/nethermind/`, `vendor/ethrex/`.
- `WORKLOG.md` as the single index of items, with a `### Prioritization` section
  listing speculative items as `S<area>.<n>` (e.g. `S5.2`).
- `AGENTS.md` describing status vocabulary, reachability classes, F-vector format,
  surfaces checklist.
- One `itemN/` directory per finalized audit, each with a `README.md`.
- A loaded session memory: the agent should have read `WORKLOG.md` and skimmed the
  recent `itemN/README.md` files for current style before starting.

If any of those are missing, run the bootstrap prompt in §6 first.

---

## 1. The driver prompt (recurring loop)

The single highest-leverage prompt in this project is:

> **Continue with the next open highest priority item. Fully research it, and make
> notes, and git commit your findings.**

That's it. Issued verbatim, once per item, with no other parameters. It assumes the
agent will:

1. Read `WORKLOG.md` — specifically the `### Prioritization` section — to pick the
   next un-audited speculative item (the highest-numbered list entry without a
   trailing `→ item #N` reference).
2. Pick one such item (e.g. `S5.2 (EIP-4788 ring-buffer aliasing)`).
3. Allocate a fresh item number (the next integer after the last `### N. <title>` in
   WORKLOG.md).
4. Audit all six clients per the §3 audit template below.
5. Write `itemN/README.md` per the §4 README template.
6. Append a `### N. <title>` block to WORKLOG.md per the §5 stub template.
7. Update the prioritization line: `→ item #N (status)`.
8. Commit only `itemN/README.md` and `WORKLOG.md` with the message format in §7.

After commit, the agent stops and waits. No "do the next one too" — pacing is
human-controlled to allow review and to keep blast radius bounded.

### When to use

Whenever the prioritization list has an un-audited row. Items #79–#86 were each
produced by exactly one issuance of this prompt.

### When NOT to use

- When the prioritization list is empty / fully audited. In that case, use the
  scope-discovery prompt (§8) instead.
- When the user wants to override priority (use the explicit prompt §2).
- When fixing a defect in a previously committed item (use the rework prompt §9).

---

## 2. The explicit-scope prompt

When the user wants a specific scope rather than next-in-list:

> **Audit `<EIP / opcode / boundary>` across all six clients. Produce a
> `itemN/README.md` and a `WORKLOG.md` stub. Commit when done.**

Substitute the scope, e.g. "EIP-4788 beacon root ring-buffer aliasing" or "MCOPY
overlap semantics."

The agent will pick the next free `N` and follow the same template as §1.

---

## 3. The per-item audit template (what the agent does internally)

Every item follows this skeleton:

### 3.1 Surface enumeration

Read `AGENTS.md §1` ("surfaces checklist"). For the chosen scope, write down 5–10
*surfaces* — discrete points where two clients could differ. Examples:

- Constants: `HISTORY_BUFFER_LENGTH`, `SYSTEM_ADDRESS`, gas-cost numbers.
- Algorithms: padding direction, recovery-id check, ring-buffer arithmetic.
- Validation orderings: padding before vs after v-byte check.
- Encodings: little-endian vs big-endian, fixed-width vs variable-width.
- Edge cases: zero-length input, max-length input, boundary values.
- Error handling: tolerant vs strict on revert/halt/OOG.
- Gating: which fork the surface activates at, what header field gates it.

Cast each surface as a hypothesis `H1, H2, …` of the form "all six clients do X."

### 3.2 Per-client read

For each surface, open the relevant file in **all six** client trees. Quote the
relevant code with `file:line` anchors. The hit pattern to look for is **5-of-6
agreement with one dissenter** (per AGENTS.md §1 — items #45b, #52, #62 were found
this way).

Bash one-liners to navigate each tree quickly:

```bash
# Grep across one client's source for a constant or symbol
rg -n "BeaconRootsAddress" go-ethereum/

# Find the EIP-N implementation by file naming convention
fd -t f -e go -e rs -e java -e cs '4788|beacon_root|BeaconRoot' .
```

Use the `Read` and `Grep` tools (or `Agent` with `subagent_type=Explore` for
multi-round searches). Per the project's CLAUDE.md / AGENTS.md, **never** rely on
secondary sources (blog posts, summaries, EIP text alone). Always read source.

### 3.3 Cross-reference table

After per-client findings, summarize as a markdown table with columns =
`Hypothesis | evm2 | geth | erigon | besu | nethermind | ethrex`. A glance at the
table should reveal which surfaces agreed and which dissented.

### 3.4 Fuzzing vectors

Per `AGENTS.md §6`, every audit produces F-vectors that are **executable PoC
specifications**, not prose. Group them:

- `T1.x` — mainline positive controls (canonical probe of the surface)
- `T2.x` — adversarial probes (boundary, malformed, synthetic-genesis)
- `T3.x` — observability probes (gas costs, access lists, log emissions)
- `N1..N4` — negative controls (cases that must NOT trigger the surface)

Mark one or two as **priority** based on which vector is most likely to surface a
real-world fork.

### 3.5 Conclusion

End with: `Status:` (per AGENTS.md §3 vocabulary), reachability class (per AGENTS.md
§4), and `No code changes warranted.` (or specific changes if found).

---

## 4. README template (`itemN/README.md`)

Use the following layout, which is shared by items #79–#86:

```markdown
# Item #N — <one-line title> (S<x>.<y>)

**Status:** <status from AGENTS.md §3> — audited YYYY-MM-DD.

## Question

<2–3 paragraph framing of the EIP / opcode / boundary, the spec requirement, and
the divergence surface in plain language. Quote the spec where relevant.>

## Hypotheses

- H1: <hypothesis>
- H2: <hypothesis>
- ...

## Findings

<Summary statement: which hypotheses satisfied, which exposed divergence.>

### evm2
<file:line + quoted code + observation>

### go-ethereum
<file:line + quoted code + observation>

### erigon
### besu
### nethermind
### ethrex

## Cross-reference table

| Hypothesis | evm2 | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 ... | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| ... | | | | | | |

## Fuzzing vectors

### T1 — Mainline
- T1.1 (canonical probe). <pre-state, trigger, per-client expected outcome,
  divergence claim>
...

### T2 — Adversarial (priority)
- T2.1 (priority — <name>). ...

## Negative controls
- N1. ...

## Priority fuzz targets
1. <vector ID> — <why it's priority>

## Shared-code risk surface
<which clients share helpers; where genuine independence is>

## Conclusion
<verdict + whether code changes are warranted>
```

Length: 200–400 lines. Items #84 (transient storage, broad surface) ran 353 lines;
items #82 / #83 / #85 / #86 ran 240–350. Don't pad — terseness is a feature.

---

## 5. WORKLOG.md stub template

Append a new `### N. <title>` block immediately before the
`## Erigon v3.0.0-beta1-… full source re-audit` section:

```markdown
### N. <title> (speculative item S<x>.<y>)

**Status:** <status> — audited YYYY-MM-DD.
<one-paragraph synopsis: scope, audited surfaces, primary mechanism>
Hypotheses H1–HK (<H1 short>, <H2 short>, ...).
Finding: <one-paragraph dense summary with file:line refs for the most important
findings, structured as: hypotheses-satisfied list → key per-client mechanisms →
divergence-flagged-or-not statement → divergence-dormancy reasoning if dormant>.
<one-paragraph fuzzing summary: vector counts, priority targets, why each is
priority>.
See [itemN/README.md](itemN/README.md).
```

Then update the `### Prioritization` line for the audited speculative item:

```markdown
M. **S<x>.<y> (<short name>)** — <existing one-line> → item #N (<status-summary>)
```

The `→ item #N (...)` suffix marks the item as audited.

---

## 6. Bootstrap prompt (cold-session warmup)

If starting a fresh session with no agent memory of the project, prefix any work
with:

> **Read `AGENTS.md`, the prioritization list in `WORKLOG.md`, and the most recent
> 2–3 `itemN/README.md` files. Then summarize the project state in ≤150 words —
> what's the audit goal, which speculative items remain, and what status vocabulary
> is in play. Do not start auditing yet.**

This loads the right context before the §1 driver prompt fires. Without it, an
agent may write item READMEs in the wrong shape (no hypothesis enumeration, no
F-vectors, no cross-reference table).

---

## 7. Commit format

Each item commit:

```
Add item #N: <title at Prague>

Co-Authored-By: Claude Opus 4.7 <noreply@anthropic.com>
```

Stage **only** `itemN/README.md` and `WORKLOG.md`. Do not stage build artefacts,
the helper scripts, scratch files, untracked client trees, or `items/062/fixture/`.
The repo has many untracked directories that are intentional (forked client
checkouts, build outputs); a `git add -A` would pull them into history.

Verify before committing:

```bash
git status --short | head -5
# expected:
#  M WORKLOG.md
# A  itemN/README.md
# ?? <untracked stuff — leave alone>
```

---

## 8. Scope-discovery prompt (when prioritization is empty)

When the prioritization list has been fully audited, the next prompt is:

> **The current prioritization list is exhausted. Read the most recent 5 item
> READMEs and identify 3–5 new speculative items (audit scopes that could plausibly
> harbor consensus divergence). Write them as a new `S<x>.<y>` block in
> `WORKLOG.md`'s speculative items section, with a one-line probe description each.
> Do not start auditing — just propose. Commit the WORKLOG addition.**

This produces the next batch. The user reviews, may reorder, and then the §1
driver prompt resumes.

The taxonomy of `S<x>.<y>` prefixes used so far:
- `S1.x` — EIP-7702 delegation surfaces
- `S2.x` — SELFDESTRUCT semantics
- `S3.x` — transient storage
- `S4.x` — memory operations (MCOPY, etc.)
- `S5.x` — system contracts (EIP-4788, EIP-2935, EIP-7002, EIP-7251)
- `S6.x` — precompiles (ECRECOVER, MODEXP, BLS, KZG)
- `S7.x` — gas accounting / EIP-7623 floor
- `S8.x` — RPC / receipts / log surfaces

---

## 9. Rework prompt (defect found in committed item)

If a previously committed item has a flaw (missing client coverage, wrong
file:line, missed F-vector class):

> **Re-open `itemN/README.md`. The flaw is `<specific defect>`. Re-audit the
> affected surface(s) only — do not rewrite the unaffected sections. Update the
> README in place, update the WORKLOG stub if the verdict changed, and commit
> with subject `Fix item #N: <one-line description of the fix>`.**

Avoid the temptation to rewrite the whole item. Targeted fixes preserve git
history and reviewability.

---

## 10. Item-extraction prompt (legacy refactor)

Earlier in the project, items were inlined in `WORKLOG.md`. The migration to per-item
READMEs was driven by [`EXTRACT_ITEM_PROMPT.md`](./EXTRACT_ITEM_PROMPT.md), invoked via
[`extract_item_prompt.sh <N>`](./extract_item_prompt.sh) (which performs `<N>`
substitution and emits the prompt for piping into Claude / xclip). The bulk-driver
[`send_items.sh`](./send_items.sh) handled paged delivery into a `screen` session.

Both scripts are kept for reference. New items use the §1 driver prompt directly and
write to `itemN/README.md` from the start, so the extraction prompt is no longer the
primary path — but it remains the canonical recipe for any future cleanup of inlined
WORKLOG items.

---

## 11. Common failure modes

Observed in past sessions; avoid:

- **Hypothesis padding.** Inflating H-list with trivially-true hypotheses ("every
  client uses Ethereum") to look thorough. Each hypothesis must be a discriminator
  — something a buggy client could plausibly get wrong.
- **Missing the Erigon re-audit bullet.** New items don't need this section, but
  legacy WORKLOG items did. Don't re-introduce.
- **Quoting EIPs instead of code.** EIP text is not source. The audit's value is in
  reading the actual implementations.
- **Skipping besu or nethermind because Java/C# is harder to read.** These are the
  two most divergent clients in practice — items #45b, #52, #62 found dissenters
  here. Always read all six.
- **Conflating "no test failure" with "no divergence."** Per AGENTS.md §5: absence
  of failure is not evidence; the test may not exist.
- **Merging F-vectors with conclusion.** Keep §Fuzzing vectors strictly executable
  PoC specs (pre-state / trigger / per-client outcome / divergence claim). Prose
  belongs in §Findings.
- **Auto-staging untracked client directories.** `git add -A` pulls in `besu/`,
  `nethermind/`, etc. Always stage only `itemN/README.md` and `WORKLOG.md`.

---

## 12. Reproducibility checklist

After running the §1 driver prompt once, verify:

- [ ] `itemN/README.md` exists with all template sections.
- [ ] `WORKLOG.md` has a new `### N. <title>` stub before the Erigon re-audit
      heading.
- [ ] Prioritization line for the audited speculative item ends with
      `→ item #N (...)`.
- [ ] All six clients are referenced by file:line in the README.
- [ ] At least one cross-reference table is present.
- [ ] At least 6 F-vectors total across T1/T2/T3 + 2 negative controls.
- [ ] Status field uses one of the AGENTS.md §3 vocabulary terms.
- [ ] One commit, two files staged, message follows the §7 format.
- [ ] No untracked directories were added.

If any check fails, the §9 rework prompt is the right tool.
