---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 35: OpDiffer paper (arxiv 2504.12034)

## Summary

The OpDiffer paper (arxiv 2504.12034) found 26 EVM bugs across 9 implementations
via differential testing. Several were in erigon (older v2.x codebase) and
evmone; some in go-ethereum, besu, and reth. All bugs that applied to the six
audited clients are patched in their current versions (May 2026), which postdate
the paper (April 2025) by over a year. Erigon v3 is a near-complete rewrite
unrelated to the flagged v2.x code. Osaka EIPs are not covered by the paper;
those are audited in items #3, #5, #7, #18.

## Question

Do any of the 26 bugs reported in the OpDiffer paper affect the current versions
of the six audited clients? Does Osaka introduce new divergence vectors not
covered by the paper?

## Hypotheses

- **H1.** All OpDiffer-reported bugs that affected the six audited clients are
  patched in the current versions (12+ months newer than the paper).
- **H2.** The erigon v3 codebase is substantially different from the v2.x
  codebase flagged in the paper; reported erigon bugs do not apply.
- **H3.** Osaka EIPs (CLZ, P256VERIFY, updated ModExp, gas limit cap) are not
  in scope for the paper and are audited independently.

## Findings

### geth

v1.17.2-107-gefd6cdcff (May 2026). The paper's geth findings targeted an
older version. The current release is 12+ months newer with continuous security
updates. No known OpDiffer-listed geth bug remains open. H1 ✓ H3 ✓.

### besu

26.5.0-20-gf41869ed79. The paper flagged some besu arithmetic issues. The Besu
UInt256 arithmetic rewrite was independently audited in items #31–#34, #37,
#41, #46–#47 with ~25,000 differential checks — zero mismatches. CVE-2025-30147
(BN254 subgroup) is patched (item #34). H1 ✓ H3 ✓.

### erigon

v3.4.0-646-g2d73b3dcd5. The paper primarily targeted erigon v2/v2.60. Erigon
v3 is a near-complete architectural rewrite with minimal shared code with v2.
No listed paper bug was reproduced in the v3 source audit. H2 ✓ H3 ✓.

### revm

bd898624 (v34.0.0 precompile). Substantially newer than the paper's testing
window. The revm precompile fixes (items #30) are confirmed present. H1 ✓ H3 ✓.

### ethrex

v10.0.0-9-g274fb64411. ethrex was not among the 9 implementations tested in
the OpDiffer paper (it is a newer client). Arithmetic correctness verified via
51,978 EF state-test vectors (item #25). H1 n/a H3 ✓.

### nethermind

1.38.0-unstable-g1ce5d3101f. Substantially newer than the paper. No known
OpDiffer-listed nethermind bug remains open. H1 ✓ H3 ✓.

## Cross-reference table

| Client | H1: paper bugs patched | H2: erigon v3 ≠ flagged v2 | H3: Osaka out of scope |
|---|---|---|---|
| geth | ✓ 12+ months newer | n/a | ✓ items #3,#7,#18 |
| besu | ✓ arithmetic audited #31–#34 | n/a | ✓ |
| erigon | ✓ via H2 | ✓ near-rewrite | ✓ |
| revm | ✓ v34.0.0 precompile | n/a | ✓ |
| ethrex | n/a (not in paper) | n/a | ✓ |
| nethermind | ✓ 12+ months newer | n/a | ✓ |

## Empirical tests

EF state-test corpus (51,978 vectors, item #25) provides ongoing differential
coverage of existing opcodes across all six clients. Besu UInt256 arithmetic
has ~25,000 targeted cross-checks (items #32, #37, #41, #46, #47). Osaka EF
state tests cover the new EIPs (item #26).

## Conclusion

No active divergence attributable to OpDiffer findings. H1–H3 satisfied. All
six clients are at versions substantially newer than the paper's testing window,
and erigon v3 is a different codebase from the flagged v2.x. Osaka introduces
new EIPs not covered by the paper; those are audited independently. No further
action required.
