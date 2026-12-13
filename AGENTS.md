# evm-breaker — cross-client consensus audit

Goal: find a **divergence** — a transaction which, when executed from an identical pre-state across the six Ethereum execution clients in this directory, yields a post-state where at least one client disagrees with the rest. Fork target is Prague (re-audit continues into Osaka surfaces).

Clients audited:

* go-ethereum (geth) — `./vendor/go-ethereum`
* erigon — `./vendor/erigon`
* besu — `./vendor/besu`
* nethermind — `./vendor/nethermind`
* ethrex (LEVM) — `./vendor/ethrex`
* reth / evm2 — `./vendor/reth`, `./vendor/evm2` (`reth` replaced `./vendor/revm` with `alloy-rs/evm2`; `./vendor/revm` is retained for historical reference)

Reference material checked into the tree:

* `forks/` — per-fork narrative specs scoped to this audit (currently
  `forks/fusaka.md`). Read before auditing anything fork-gated to confirm
  what's actually live under the target fork.
* `vendor/EIPs/` — full clone of the `ethereum/EIPs` repository. The canonical
  EIP text for any reference (e.g. `vendor/EIPs/EIPS/eip-4844.md`) is here, not
  fetched from the network. Cite this when an item's `eips:` field names
  the EIP — quote the spec's own normative wording rather than blog
  paraphrases.

---

## Workflow

Work proceeds as a sequence of numbered **items** logged in `WORKLOG.md`. Each item is an audit *scope*, not a *bug* — an item produces zero or more findings.

### 1. Per-item method: surfaces checklist

Pick a scope (an EIP, opcode, boundary, or pipeline stage). Enumerate every **surface** that could diverge between clients: constants, algorithms, orderings, validation points, encodings, edge cases, gas formulas, config gating. Item #62 enumerated 14 surfaces for CREATE/CREATE2; item #61 enumerated 9 for blob mechanics.

For each surface, read the corresponding code in **all six** clients and compare directly. The hit pattern is **5-of-6 agreement with one dissenter** — this is how items #45b, #52, and #62 were found.

### 2. Output artifacts

- `items/NNN[suffix]/README.md` — detailed audit conforming to the structure prescribed
  by `driver/recheck_and_reformat.item-prompt` and enforced by
  `driver/item_presubmit.sh` (run as a pre-commit hook on any staged item
  README). Layout, in order:
  1. **Front matter** as Jekyll-style YAML at the top of the file (between
     two `---` fences, before the H1) so GitHub renders it as a metadata
     table. Required keys: `status`, `impact`, `last_update` (ISO 8601),
     `builds_on` (list of item numbers), `eips` (list of `EIP-<n>`),
     `splits` (list of clients — required iff `impact != none`),
     `go_ethereum_version`, `ethrex_version`, `besu_version`, `reth_version`,
     `evm2_version` (required for items with `last_update >= 2026-12-13` or
     using `### evm2`; omitted on legacy pre-evm2 items), `erigon_version`,
     `nethermind_version`. Versions are sourced verbatim from
     `driver/get_versions.sh`, which encodes per-client quirks (erigon/reth/
     ethrex/revm release-branch tags, nethermind's `Directory.Build.props`)
     that `git describe` mishandles.
  2. **H1**: `# <designation>: <description>`.
  3. **H2 ladder, in order**: `## Summary` → `## Question` → `## Hypotheses`
     → `## Findings` → `## Cross-reference table` → `## Empirical tests` →
     `## Mainnet reachability` (only when `impact` is `mainnet-*`; omitted
     otherwise) → `## Conclusion`.
  4. Under `## Findings`, **H3 client subsections in order**: `### geth`,
     `### besu`, `### erigon`, `### evm2` (legacy items with
     `last_update < 2026-12-13` may use `### revm`), `### ethrex`,
     `### nethermind`. Short codebase names only — no filenames or other
     parenthetical detail in the heading itself.
- `WORKLOG.md` stub — one block per item: status + 1-line finding + line-refs + F-vector count, linking to the item README.

An item is never inlined in `WORKLOG.md`. Depth goes in `items/NNN[suffix]/README.md`.

`driver/run_all_items.py <session> <window>` drives the recheck loop:
iterates every `items/NNN[suffix]/` directory, waits for the screen-bound agent
to go idle, sends the rendered prompt, repeats. See `driver/` for the
primitives (`ScreenSession`, `wait_for_idle`, `send_prompt`, `iter_items`).

### 3. Status and impact

Two orthogonal front-matter enums, jointly replacing the old
`divergence-confirmed` / `no-divergence-pending-fuzzing` / etc. vocabulary.

**`status`** — workflow ladder, advances forward only:
- `drafting` — stub only.
- `hypotheses-formed` — `## Question` and `## Hypotheses` sections written.
- `source-code-reviewed` — per-client `## Findings` populated for all six.
- `fuzzed` — `## Empirical tests` section carries actual differential
  execution results (not just suggested vectors).
- `final` — conclusion reached, no more work expected.

**`impact`** — exploitability ladder; `none` and any non-`unknown` value
together replace the old terminal verdicts.
- `unknown` — not yet determined (early `status` items).
- `none` — confirmed no divergence in any layer.
- `contained` — divergence in EVM/state code but caught by an upstream
  layer (newPayload validation, RLP decoding, tx-pool admission) before
  it can produce a state-root mismatch.
- `synthetic-state` — would fork given crafted state; no upstream guard.
  Includes the old class-E (cryptographic-break-required) cases since
  those are practically only reachable via crafted state.
- `custom-chain` — exists but only triggerable on a custom chain
  configuration, or on mainnet only at thresholds unreachable given
  realistic capital. (e.g. #45b's revm `fake_exponential` u128 overflow:
  ~10 ETH blob spam or 32 ETH proposer threshold.)
- `mainnet-proposer` — mainnet-reachable, but only by a block proposer.
  Subsumes the old class-C consensus-path cases.
- `mainnet-everyone` — mainnet-reachable by any tx sender. Subsumes the
  old class-A and class-B cases.
- `mainnet-glamsterdam` — mainnet-reachable on canonical traffic once
  Glamsterdam activates.

When `impact ∈ {mainnet-proposer, mainnet-everyone, mainnet-glamsterdam}`,
the README must include a `## Mainnet reachability` section justifying the
classification; when not, the heading must be omitted entirely (presubmit
enforces both directions).

When `impact != none`, the front matter must also include a YAML-comment
line `# main_md_summary: <text>` containing a one-line summary of the
divergence in the shape of the main README.md's Findings-table "Finding"
column. The leading `#` makes it a YAML comment so GitHub's
metadata-table renderer skips it; the presubmit parses it directly.
Forbidden when `impact: none`.

When `impact != none`, the front matter must include a `splits:` list
naming the **clients** (use `reth`, not the codebase name `evm2` or legacy
`revm`) that would follow a divergent path away from correct mainnet
behaviour. They don't all have to follow the same divergent path — just
split off. So `splits: [besu, reth]` describes a 2-vs-4 split;
`splits: [erigon]` is 1-vs-5. Valid entries: `geth`, `besu`, `erigon`,
`reth`, `ethrex`, `nethermind`. The field must be omitted when
`impact: none`; for `impact: unknown` an empty list `[]` is acceptable when
the splitters aren't yet identified. (Note that this is the only place where
`reth` rather than `evm2` is used: H3 client subsections under `## Findings`
use `evm2` — or `revm` on pre-2026-12-13 items — because the EVM-level logic
lives in `vendor/evm2`; `splits:` talks consensus, which is at the client
level.)

An optional `remediated: true` flag in the front matter marks an item
whose divergence has been fixed upstream and the audit's role is closed.
The presubmit accepts the field if absent; if present, the only allowed
value is `true`.

Cross-references to prior items live in `builds_on:` (front matter), not
prose. The relevant EIPs go in `eips:`.

### 4. Evidence hierarchy

- **Primary**: source read directly from the client's tree. Never rely on summaries, blog posts, or spec quotes alone.
- **Corroborating**: test-skip lists (`expected_failures.yaml`, `skip_test`, blockchaintest runner skips), code comments referencing EIPs, EELS / consensus-spec cross-refs, commit messages.
- **Not accepted**: absence of test failures (the test may not exist), lack of prior bug reports (we're looking for what others missed).

Claims like "bit-for-bit equal" refer to **source-text equivalence**, not runtime equivalence. Runtime equivalence requires fuzzing.

### 5. Fuzzing vector format

F-vectors live in the `## Empirical tests` section of the item README.
Each F-vector must be an **executable PoC specification**, not a sentence:

- **Pre-state**: accounts, balances, nonces, storage, code (genesis pre-alloc or tx-sequence reaching it).
- **Trigger**: the tx (or block) that activates the surface. Concrete bytes where possible.
- **Per-client expected outcome**: what each of the six clients does (success / revert / halt / specific gas cost / specific state delta).
- **Divergence claim**: which roots differ (state / receipts / requests / withdrawals) and why.

Vectors are numbered `F1`, `F2`, … within their item README.

### 6. Anti-patterns

Seen and avoid:

- Reading a config-gated code path as live under the audited fork (e.g. Osaka constants in a Prague audit). Always check the spec / fork gate.
- Claiming "bit-for-bit comparison" for what is source-text reading.
- Missing transitive asymmetry: all six callers look identical, but a shared helper's behaviour differs per client.
- Conflating "skipped test" with "acknowledged divergence" — a skip may be test-infra breakage, not a spec gap. Cross-check the comment and the test's own annotations.
- Over-relying on inline comments. They rot. Verify against current code.
- Treating an F-vector as closure. It is not — fuzzing must actually run.

### 7. Fuzzing pipeline (decoupled)

Source audit produces **candidates**, not findings. A separate verification loop consumes the F-vector queue and closes each hypothesis by differential execution across the six clients, advancing the item from `status: source-code-reviewed` to `status: fuzzed` and resolving `impact` from `unknown` to a concrete value (§3). Without this loop, the audit accumulates unverified hypotheses and the false-positive rate stays unknown.

Every item's F-vectors are part of the fuzzing backlog until each vector is resolved.
