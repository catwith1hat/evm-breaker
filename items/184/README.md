---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [157, 158, 160, 161, 162, 164, 165, 166, 167, 168, 169, 170, 171, 172, 173, 174, 175, 176, 177, 178, 179, 180]
eips: [EIP-7928, EIP-8037]
splits: []
# main_md_summary: bal-devnet-7 re-audit harness — replays the 17-probe BAL audit cluster + EIP-8037 probes against the bal-devnet-7 vendor pins (planned ≈2026-05-15 per qu0b at ACDE #236). Tracks which of the 8 confirmed splits close after the new devnet's bug fixes land. Highest-leverage candidate: revm's missing `update_reads()` invocation, which would simultaneously close #164/#170 (reth half)/#176.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 184: bal-devnet-7 re-audit harness

## Summary

bal-devnet-7 is planned ≈2026-05-15 per qu0b at ACDE #236
(`ethereum/pm#2033`). Per the meeting notes, it's described
as "the last EL-only devnet" before the BAL audit cluster
graduates into the combined `glamsterdam-devnet-N` line. It
will pull:

  * **bal-devnet-3 perf optimisations** — performance
    improvements that don't affect consensus correctness.
  * **bal-devnet-6 fixes** — bug fixes for issues found in
    the bal-devnet-6 cycle (which is what items #164–#180
    audited).
  * **constant updates from `ethereum/EIPs#11616`** — spec
    clarifications that may change BAL canonicalisation
    edges.

This item is the **re-audit harness** for the existing
17-item BAL cluster (#160 + #164–#180) plus the four EIP-8037
items (#157–#162) once bal-devnet-7 vendor pins ship.
Mechanically it's a probe-replay job: re-run every existing
probe against the bal-devnet-7 branch tips and see which of
the 8 confirmed splits close.

The audit cluster's current divergence scoreboard
(per #160's "Final divergence scoreboard"):

| Client | Current bugs |
|---|---|
| reth/revm | 7 (#164, #165, #166, #170, #171, #173, #176) |
| nethermind | 3 (#165, #170, #173) |
| besu | 2 (#166, #167) |
| geth | 1 (#166) |
| ethrex | 0 (BAL) |
| erigon | 0 |

## Question

Once bal-devnet-7 vendor pins land:

  1. Which of the 8 confirmed splits close?
  2. Which existing probes still PASS / still FAIL?
  3. Is there a new constant-update divergence introduced by
     `ethereum/EIPs#11616` that wasn't a split in
     bal-devnet-6?
  4. Are there any new audit surfaces in the constant updates
     that warrant additional spawned items?

## Hypotheses

- **H1.** The shared revm root cause behind #164 / #170 (reth
  half) / #176 — `update_reads()` at `bal/account.rs:353`
  never invoked by `commit()` — is the highest-leverage
  bal-devnet-7 candidate. A single fix closes three audit
  items simultaneously. **Likely landed.**
- **H2.** The nethermind `IsFreeStorageReadAccount` predicate
  at `BlockAccessList.cs:624-629` is by-design (free reads
  for system-contract gas accounting). **Unlikely to close
  in bal-devnet-7** — needs an upstream policy change rather
  than a "fix".
- **H3.** Item #171 (reth post-exec index bump) is a
  one-line addition in
  `vendor/reth/crates/evm/evm/src/execute.rs:618` and the
  `eth_blockAccessList` RPC helper at `bal.rs:58`. **Likely
  landed.**
- **H4.** Item #173 (net-zero SSTORE filtering) for nethermind
  / reth is a deeper architectural fix in each client's BAL
  recorder. **Mixed**: reth's half may close with the
  same `update_reads()` fix; nethermind's per-index dedup
  ignoring pre-tx baseline is independent.
- **H5.** Items #165 (SELFDESTRUCT rules 2/3 for reth +
  nethermind), #166 (coinbase zero-reward in geth/besu/reth),
  #167 (besu preemptive auth) are independent fixes per
  client. **Mixed.**
- **H6.** Constant updates from `ethereum/EIPs#11616` may
  introduce new validation strictness that surfaces a
  new split (e.g. a reorder check that some clients enforce
  more strictly). Source-read needed once the PR lands.

## Findings

### geth

**Pre-bal-devnet-7 baseline.** Current pin is `bal-devnet-6`
at `v1.17.2-116-g73944e329`. Open splits: #166 (coinbase).
Re-audit pending bal-devnet-7 vendor pin.

### besu

**Pre-bal-devnet-7 baseline.** Open splits: #166, #167.
Re-audit pending vendor pin.

### erigon

**Pre-bal-devnet-7 baseline.** Open splits: none. Re-audit
will sanity-check that perf optimisations didn't introduce
regressions.

### revm

**Pre-bal-devnet-7 baseline.** Current pin: `v106-84-gab63aab0`
on `bal-devnet-6`. Open splits via revm root cause: #164,
#170 (reth half), #176. Plus #165, #173 (rules 2/3 from
post-hoc EvmState model). Re-audit pending vendor pin.

### ethrex

**Pre-bal-devnet-7 baseline.** Note: ethrex already pushed
a `bal-devnet-7` branch ahead of the other clients per
qu0b's ACDE #236 comment. May be slightly ahead of the rest
of the audit cohort. Open splits: 0 on BAL hash; #169 is a
state-side caveat composing with #60.

### nethermind

**Pre-bal-devnet-7 baseline.** Open splits: #165, #170, #173.
Re-audit pending vendor pin; #170's nethermind half is
likely to remain open as a by-design behaviour.

## Cross-reference table

| Item | Splits (pre-bal-devnet-7) | Likely close in bal-devnet-7 | Re-audit probe |
|---|---|---|---|
| #164 | reth | **likely** (root cause: `update_reads()`) | `items/164/probe/check_sload_storage_reads.go` |
| #165 | nethermind, reth | mixed | `items/165/probe/check_selfdestruct_bal.go` |
| #166 | geth, besu, reth | unknown (multi-way TODO) | `items/166/probe/check_coinbase_in_bal.go` |
| #167 | besu | unknown (besu-specific) | `items/167/probe/check_failed_auth_bal.go` |
| #170 | nethermind, reth | reth half **likely**, nethermind half **unlikely** (by-design) | `items/170/probe/check_system_contract_reads.go` |
| #171 | reth | **likely** (one-liner) | `items/171/probe/check_post_exec_index.go` |
| #173 | nethermind, reth | mixed | `items/173/probe/check_noop_sstore.go` |
| #176 | reth | **likely** (downstream of #164) | `items/176/probe/check_pre_exec_bal.go` |

The "likely close" column reflects today's hypothesis based
on the bug shape; bal-devnet-7 may surprise.

## Empirical tests

  * **F1 — Probe-replay sweep.** For each item in the
    cross-reference table above, replay its existing Go probe
    against the bal-devnet-7 vendor pin. Record PASS / FAIL.
  * **F2 — Source-level diff.** For each client, compare the
    bal-devnet-6 → bal-devnet-7 source diff in the BAL
    recording paths (`vendor/<client>/.../bal*` and the
    SELFDESTRUCT / coinbase / SLOTNUM / system-call paths).
    Surface any new audit-relevant changes.
  * **F3 — `ethereum/EIPs#11616` constant updates.** Read
    the merged constant updates and check whether any
    cross-cuts existing items (e.g. a new max-size constant
    that affects #172, or a new ordering constant that
    affects #160's canonicalisation).
  * **F4 — New surfaces.** Identify any new audit surfaces
    introduced by constant updates and spawn drafting stubs
    for each.

## Conclusion

**Drafting.** Operational tracking item. Cannot proceed until
bal-devnet-7 vendor pins are published — currently planned
≈2026-05-15 per qu0b at ACDE #236.

**Re-audit playbook (run when bal-devnet-7 lands):**

  1. **Refresh vendor pins** to bal-devnet-7 branch tips for
     each of the seven clients (six EL + revm crate).
  2. **Replay the 17 BAL probes + 4 EIP-8037 probes** —
     `find items/{157,158,159,161,162,164,...,180}/probe/
     -name 'check_*.go' -o -name 'check_*.py'` and run each
     against the new vendor pins. Record PASS / FAIL per item.
  3. **Inspect targeted source paths** per the
     cross-reference table for closure evidence:
     * `vendor/reth/crates/database/interface/src/bal.rs::commit()`
       for an `update_reads()` invocation (closes #164, #170
       reth half, #176).
     * `vendor/reth/crates/evm/evm/src/execute.rs:618` for a
       `bump_bal_index()` call before
       `apply_post_execution_changes()` (closes #171).
     * `vendor/nethermind/.../BlockAccessList.cs:624-629`
       for removal of `IsFreeStorageReadAccount` (closes #170
       nethermind half).
     * Same-shape inspection for #165, #166, #167, #173 per
       each item's "Fix anticipated" section (where present)
       or §Findings reference points.
  4. **Update each closed item's frontmatter**:
     * `splits: [...] → []` (or partial split removal).
     * `impact: mainnet-glamsterdam → none` when no splits
       remain.
     * `remediated: true`.
     * `last_update: <date of re-audit>`.
  5. **Refresh #160's "Final divergence scoreboard"** — the
     per-client bug counts.
  6. **Promote this item (#184)** to `final` once all
     re-audit work has been completed and the relevant items
     have been updated.

Until then, this item remains in `drafting` as a tracking
artifact.
