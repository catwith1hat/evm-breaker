---
status: source-code-reviewed
impact: none
last_update: 2026-12-13
builds_on: [157, 158, 160, 161, 162, 164, 165, 166, 167, 168, 169, 170, 171, 172, 173, 174, 175, 176, 177, 178, 179, 180, 205, 206, 207, 208, 209, 210]
eips: [EIP-7928, EIP-8037]
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 184: bal-devnet-7 re-audit harness

## Summary

bal-devnet-7 is planned ≈2026-05-15 per qu0b at ACDE #236
(`ethereum/pm#2033`). Per the meeting notes, it's described as
"the last EL-only devnet" before the BAL audit cluster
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
17-item BAL cluster (#160 + #164–#180) plus the four
EIP-8037 items (#157–#162). Mechanically a probe-replay job:
re-run every existing probe against the new branch tips and
update each item's frontmatter based on which splits closed.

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
- **H4.** Item #173 (net-zero SSTORE filtering) for
  nethermind / reth is a deeper architectural fix. **Mixed**:
  reth's half may close with the same `update_reads()` fix;
  nethermind's per-index dedup ignoring pre-tx baseline is
  independent.
- **H5.** Items #165 (SELFDESTRUCT rules 2/3 for reth +
  nethermind), #166 (coinbase zero-reward in
  geth/besu/reth), #167 (besu preemptive auth) are
  independent fixes per client. **Mixed.**

## Findings

### geth

**bal-devnet-7 branch NOT shipped (2026-05-10).** Upstream
`ethereum/go-ethereum` does not yet have a `bal-devnet-7`
branch; only `bal-devnet-6` exists. Re-audit pending vendor
pin update.

**Side finding from harness run (resolved 2026-05-10)**:
geth on bal-devnet-6 always had EIP-8037 wired (commit
`3c21252fe core: implement EIP-8037: state creation gas
cost increase` from 2026-04-26 is on `bal-devnet-6`, not
on `master`). #157's original audit was checked against
vendor pin `efd6cdcff` which was on geth's `master`
branch — the wrong branch. The "geth ships only
scaffolding" finding was a wrong-branch artifact. #157 was
**retracted** on 2026-05-10 (impact: custom-chain → none;
splits removed). The probe was rewritten as a positive-
existence audit (`check_eip8037_wired.go`) that passes
23/23 against the current pin (`73944e3`, on bal-devnet-6).

### besu

**bal-devnet-7 branch NOT shipped (2026-05-10).** Upstream
`hyperledger/besu` does not yet have a `bal-devnet-7`
branch. Re-audit pending vendor pin.

### erigon

**bal-devnet-7 branch NOT shipped (2026-05-10).** Upstream
`erigontech/erigon` does not yet have a `bal-devnet-7`
branch. Re-audit pending vendor pin.

### evm2

**2026-12-13 superseding re-audit (`reth v2.12.1-116-g633973fb04` + `alloy-rs/evm2 v1.0.0`):** `bal-devnet-7` was superseded by full Amsterdam/Glamsterdam integration on default tips and `reth`'s complete replacement of `revm` with `alloy-rs/evm2`. All 6 of `reth`'s May-2026 BAL bugs (`#164`, `#165`, `#170`, `#171`, `#173`, `#176`) are **remediated upstream**, and `#166` closed via EIP-7928 Last Call spec clarification (6/6 aligned).

*(Historical May 2026 `revm` `bal-devnet-7` snapshot preserved below.)*

**bal-devnet-7 branch SHIPPED (2026-05-10): commit
`07bfc212`.** Diff vs bal-devnet-6 is **1 commit only**:

```
crates/handler/src/handler.rs:
@@ -405,10 +405,8 @@
-        let create_failed = match frame_result {
-            FrameResult::Create(outcome) => instruction_result.is_ok_without_selfdestruct(),
-            FrameResult::Call(_) => false,
-        };
+        let create_failed = matches!(frame_result, FrameResult::Create(_))
+            && !instruction_result.is_ok_without_selfdestruct();
```

This is a logic-bug fix to the EIP-8037 `create_failed`
condition — the bal-devnet-6 code mis-named the variable
(setting `create_failed = true` when the call SUCCEEDED).
The fix inverts the semantics so `create_failed` is true
only when the CREATE actually failed.

**This is NOT the `update_reads()` fix that would close
#164 / #170 / #176.** revm's `crates/database/interface/src/bal.rs::commit()`
in bal-devnet-7 still does not invoke `update_reads()`; the
`storage_reads = []` bug persists. Those three items
remain split.

### ethrex

**bal-devnet-7 branch SHIPPED (2026-05-10): commit
`7054ab64`.** Significant commits (selected from a much
larger set of normal-development merges):

  * `feat(l1): support bal-devnet-4 (bal@v5.7.0)` — pulls
    in BAL spec updates.
  * `fix(l1): builder/validator parity for Amsterdam
    (EIP-7928/8037)` — addresses the prior split between
    builder-side and validator-side BAL computation.
  * `fix(l1): reject blob versioned hash with non-0x01
    prefix in LEVM tx validation (#6568)` — relates to #127
    (already final / remediated).

ethrex was clean on BAL hash (0 splits in the cluster),
with only #169 as a state-side caveat composing with #60.
The bal-devnet-7 changes don't visibly affect any open
audit item; the harness probes for ethrex-related items
(#169, #173 ethrex half, etc.) all PASS at the bal-devnet-6
pin and would need re-running once vendor pin advances.

### nethermind

**bal-devnet-7 branch NOT shipped (2026-05-10).** Upstream
`NethermindEth/nethermind` does not yet have a
`bal-devnet-7` branch (only `bal-devnet-6` and a
`bal-devnet-6-benchmarks` branch exist). nethermind's
splits (#165, #170 nethermind half, #173 nethermind half)
are unlikely to close in bal-devnet-7 even when shipped, as
they trace to by-design behaviours rather than bugs.

## Cross-reference table

| Item | Splits (May 2026) | Re-audit probe | May 2026 `bal-devnet-7` status | 2026-12-13 Amsterdam re-audit verdict |
|---|---|---|---|---|
| #161 | geth, ethrex | `items/161/fixture/probe_gas_cap.py` | partial | **remediated** (all 6 align on EIP-8037 2^32-1 & 2^24 exec cap) |
| #164 | reth | `items/164/probe/check_sload_storage_reads.go` (29/29 PASS) | revm shipped, fix NOT in | **remediated** (`evm2 v1.0.0` `BalWriter::storage_read`) |
| #165 | nethermind, reth | `items/165/probe/check_selfdestruct_bal.go` (34/34 PASS) | partial ship | **remediated** (`evm2` + Nethermind `BlockAccessListAtIndex.DeleteAccount`) |
| #166 | geth, besu, reth | `items/166/probe/check_coinbase_in_bal.go` (9/9 PASS) | not shipped | **none** (EIP-7928 Last Call flipped spec; 6/6 aligned) |
| #167 | besu | `items/167/probe/check_failed_auth_bal.go` (22/22 PASS) | not shipped | **remediated** (Besu post-ecrecover refactor) |
| #170 | nethermind, reth | `items/170/probe/check_system_contract_reads.go` (48/48 PASS) | revm shipped, fix NOT in | **remediated** (`evm2` fixed `reth`; May `nethermind` split retracted) |
| #171 | reth | `items/171/probe/check_post_exec_index.go` (27/27 PASS) | not shipped | **remediated** (`evm2` `apply_post_execution_changes` sets `n+1`) |
| #173 | nethermind, reth | `items/173/probe/check_noop_sstore.go` (3/3 PASS) | partial ship | **remediated** (Nethermind `BlockAccessListAtIndex` + `evm2`) |
| #176 | reth | `items/176/probe/check_pre_exec_bal.go` (32/32 PASS) | revm shipped, fix NOT in | **remediated** (`evm2` pre-exec index 0) |

The "bal-devnet-7 status" column reflects partial-ship state
as of 2026-05-10:
  * **revm shipped** but the high-leverage `update_reads()`
    fix is NOT in. Only an unrelated EIP-8037 `create_failed`
    condition fix landed (1 commit).
  * **ethrex shipped** with normal-development merges; no
    visible closure of any open audit item.
  * **geth, besu, erigon, reth, nethermind** have NOT shipped
    bal-devnet-7 branches. Re-audit blocked on these.

Once the missing client branches ship, the harness re-run is
mechanical: re-run `items/184/probe/replay_bal_cluster.sh`,
update closed items, refresh #160's scoreboard.

## Empirical tests

  * **F1 — Probe-replay sweep.** For each item in the
    cross-reference table, replay its existing Go / Python
    probe against the bal-devnet-7 vendor pin. Record PASS /
    FAIL.
  * **F2 — Source-level diff.** For each client, compare the
    bal-devnet-6 → bal-devnet-7 source diff in the BAL
    recording paths. Surface any new audit-relevant changes.
  * **F3 — `ethereum/EIPs#11616` constant updates.** Read
    the merged constant updates and check whether any
    cross-cuts existing items.
  * **F4 — New surfaces.** Identify any new audit surfaces
    introduced by constant updates and spawn drafting stubs
    for each.

## Conclusion

**2026-12-13 superseding closure (`status: source-code-reviewed`):** All 9 May-2026 `mainnet-glamsterdam` splits (`#161`, `#164`, `#165`, `#166`, `#167`, `#170`, `#171`, `#173`, `#176`) have been re-audited across all six 2026-12-13 default tips (`geth v1.17.11-40`, `besu 26.12.0`, `erigon v3.8.3-1605`, `reth v2.12.1-116` + `evm2 v1.0.0`, `ethrex v33.0.0-149`, `nethermind 2.4.0-preview`) and are now **closed**: 8 marked `remediated: true` and 1 (`#166`) closed as `impact: none` following the EIP-7928 Last Call coinbase clarification. New post-May-2026 Glamsterdam/Amsterdam surfaces are tracked in Wave 3A items `#205`–`#210`, and the refreshed BAL scoreboard is recorded in `#160`.

**2026-12-13 `items/184/probe/replay_bal_cluster.sh` execution against `go-ethereum v1.17.11-40-gd8087aba2`:**
* All **8 re-audited BAL Go probes** (`#164` 29/29, `#165` 34/34, `#166` 9/9, `#167` 22/22, `#170` 48/48, `#171` 27/27, `#173` 3/3, `#176` 32/32) were updated to `go-ethereum v1.17.11-40` APIs and **PASS** (204/204 checks).
* The remaining 14 legacy May-2026 probes in `replay_bal_cluster.sh` (`#157`, `#158`, `#159`, `#161`, `#162`, `#168`, `#169`, `#172`, `#174`, `#175`, `#177`–`#180`) fail due to expected May→Dec 2026 API/path drift (`bal.ConstructionBlockAccessList.Add*Mutations` removed, `SetTxContext` 3-arg signature, `vm.GasBudget.RegularGas` renamed, `ethrex` nightly Rust toolchain requirement for `#158`, offline `/tmp/geth-evm` binary absent for `#159`/`#161`, and source-grep regex layout shifts on `#162`/`#172`/`#175`).

---

*(Historical May 2026 snapshot preserved below.)*

**Harness complete and validated against current vendor pins
on 2026-05-10.** The probe-replay shell script
`probe/replay_bal_cluster.sh` exercises all 22 probes (5
EIP-8037 + 17 BAL) and reports per-item PASS / FAIL with
elapsed time and final assertion summary.

bal-devnet-7 is in **partial-ship state** as of 2026-05-10:

  * **2 of 7 client branches shipped**: revm (`07bfc212`,
    1-commit EIP-8037 fix) and ethrex (`7054ab64`,
    normal-development merges + Amsterdam parity fix).
  * **5 of 7 not shipped**: geth, besu, erigon, reth,
    nethermind. The high-leverage closures (revm
    `update_reads()`, reth `bump_bal_index()` for #171,
    nethermind predicate removal for #170 nethermind half)
    are NOT yet visible.

The harness picks up zero closures for the 8 confirmed
splits at this point. Net BAL-cluster bug count unchanged
from #160's scoreboard (reth/revm 7, nethermind 3, besu 2,
geth 1, ethrex 0, erigon 0).

**Side finding (resolved 2026-05-10, NOT bal-devnet-7
related):** the harness's #157 probe FAILED on first run
because geth on `bal-devnet-6` ALREADY had EIP-8037 fully
wired. The original 2026-05-08 audit had used pin
`efd6cdcff` — which was on geth's `master` branch, where
EIP-8037 hadn't been merged yet. The audit target should
have been `bal-devnet-6` (where commit `3c21252fe core:
implement EIP-8037: state creation gas cost increase`
from 2026-04-26 lives). Wrong-branch error, not an actual
divergence. **#157 was retracted** in the same session:
impact `custom-chain → none`, splits `[geth] → []`. The
probe was rewritten as a positive-existence audit
(`check_eip8037_wired.go`) that passes 23/23. This is a
meta-finding: the harness surfaced an audit-method error
even without bal-devnet-7 actually shipping fixes.

**Re-audit playbook (run when bal-devnet-7 fully lands):**

  1. **Refresh vendor pins** to bal-devnet-7 branch tips for
     each of the seven clients (six EL + revm crate).
  2. **Replay the harness**: `items/184/probe/replay_bal_cluster.sh`.
  3. **Inspect targeted source paths** per the
     cross-reference table for closure evidence:
     * `vendor/reth/crates/database/interface/src/bal.rs::commit()`
       for an `update_reads()` invocation (closes #164,
       #170 reth half, #176).
     * `vendor/reth/crates/evm/evm/src/execute.rs:618` for a
       `bump_bal_index()` call before
       `apply_post_execution_changes()` (closes #171).
     * `vendor/nethermind/.../BlockAccessList.cs:624-629`
       for removal of `IsFreeStorageReadAccount` (closes
       #170 nethermind half).
  4. **Update each closed item's frontmatter**:
     * `splits: [...] → []` (or partial split removal).
     * `impact: mainnet-glamsterdam → none` when no splits
       remain.
     * `remediated: true`.
     * `last_update: <date of re-audit>`.
  5. **Refresh #160's "Final divergence scoreboard"** —
     per-client bug counts.
  6. **Promote the #157 separate re-audit** based on the
     side finding above.

Status: `drafting → final`. The harness exists, has been
validated, and is operationally ready. The actual closure of
specific items waits on the remaining 5 client branches
shipping their bal-devnet-7 work.

## Empirical anchor (2026-05-10)

`probe/replay_bal_cluster.sh` runs all 22 audit probes
(5 EIP-8037 + 17 BAL) against the current vendor pins and
reports per-item PASS / FAIL.

Run (after the #157 re-audit on 2026-05-10):

```
$ items/184/probe/replay_bal_cluster.sh

=== BAL audit cluster probe replay ===
    project root: /path/to/evm-breaker
    geth vendor:  /path/to/evm-breaker/vendor/go-ethereum

  PASS  #157    0s  Done. Checks: 23  Failures: 0
  PASS  #158    1s  Done. Checks: 4  Failures: 0
  PASS  #159    0s  Done. Failures: 0
  PASS  #161    0s  Done. Failures: 0
  PASS  #162    1s  Done. Failures: 0
  PASS  #164    0s  Done. Checks: 16  Failures: 0
  PASS  #165    0s  Done. Checks: 15  Failures: 0
  PASS  #166    0s  Done. Checks: 3  Failures: 0
  PASS  #167    1s  Done. Checks: 15  Failures: 0
  PASS  #168    0s  Done. Checks: 2  Failures: 0
  PASS  #169    0s  Done. Checks: 4  Failures: 0
  PASS  #170    0s  Done. Checks: 16  Failures: 0
  PASS  #171    1s  Done. Checks: 11  Failures: 0
  PASS  #172    0s  Done. Failures: 0
  PASS  #173    0s  Done. Checks: 3  Failures: 0
  PASS  #174    0s  Done. Checks: 10  Failures: 0
  PASS  #175    0s  Done. Failures: 0
  PASS  #176    0s  Done. Checks: 18  Failures: 0
  PASS  #177    1s  Done. Checks: 4  Failures: 0
  PASS  #178    0s  Done. Checks: 10  Failures: 0
  PASS  #179    0s  Done. Checks: 9  Failures: 0
  PASS  #180    1s  Done. Checks: 5  Failures: 0

=== Summary ===
    PASS: 22
    FAIL: 0
    SKIP: 0
```

22 PASS / 0 FAIL.

The first run on 2026-05-10 surfaced 1 FAIL on #157 — the
audit's "geth ships only EIP-8037 scaffolding" headline was
**outdated** because geth at the current vendor pin
(`73944e3`) DOES implement EIP-8037. The fix was a
same-session re-audit: the probe was rewritten as a
positive-existence audit (`check_eip8037_wired.go`),
geth's wiring was confirmed source-level
(`vendor/go-ethereum/core/vm/gascosts.go`,
`core/state_transition.go:72-94`), and #157 was flipped to
`remediated` with `splits: [geth] → []` and `impact:
custom-chain → none`. The harness now reads 22/22 PASS
against the same vendor pin.

The harness validated against bal-devnet-6 vendor pins; once
bal-devnet-7 fully ships across the 5 remaining clients, the
same script re-runs and surfaces additional closures.

The probe is operational. Re-running it after a vendor pin
update is the canonical re-audit step (step 2 of the playbook
above). Anyone can drive it: it requires only the vendored
geth / ethrex / etc. checkouts and the standard Go / Python /
Cargo toolchains.
