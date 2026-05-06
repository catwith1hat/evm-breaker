---
status: final
impact: none
last_update: 2026-05-04
builds_on: [10, 25]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 27: EIP-7702 spec change (PR #9710) — ethrex skipped test

## Summary

ethrex's state-test runner has a skip entry for
`test_set_code_to_non_empty_storage[fork_Prague-state_test-zero_nonce]`,
citing EIP-7702 spec change EIPs PR #9710. The skip is a no-op: only the
`non_zero_nonce` fixture variant exists in the corpus; the `zero_nonce` variant
does not. No test is actually skipped; no divergence exists. Status unchanged
from the original audit.

## Question

Does ethrex's skip entry cause any actual test to be skipped, or does it name
a fixture variant that does not exist? Has the `zero_nonce` fixture been added
since the original audit?

## Hypotheses

- **H1.** The `zero_nonce` fixture variant does not exist in the current EF
  corpus, making the skip entry a no-op.
- **H2.** The skip remains as a precautionary entry for a possible future
  fixture addition, not a workaround for a current failure.
- **H3.** All existing `set_code_to_non_empty_storage` fixtures (`non_zero_nonce`
  only) pass in ethrex without being skipped.

## Findings

### geth

Reference corpus contains only the `non_zero_nonce` variant. The `zero_nonce`
variant does not exist. H1 ✓.

### besu

No comparable skip entry. EF tests pass normally. H1 ✓ H3 ✓.

### erigon

`./build/bin/evm statetest` used to verify EIP-7702 fixtures. No skip needed
for this variant. H1 ✓ H3 ✓.

### revm

No skip entry for this test variant. H1 ✓ H3 ✓.

### ethrex

`tooling/ef_tests/state/parser.rs:32–34`. The skip is in `SPECIFIC_IGNORED_TESTS`:

```rust
// parser.rs:32–34
// One .json can have multiple tests, sometimes we want to skip one of those.
pub const SPECIFIC_IGNORED_TESTS: [&str; 1] = [
    "test_set_code_to_non_empty_storage[fork_Prague-state_test-zero_nonce]",
    // Skip because EIP-7702 has changed. See https://github.com/ethereum/EIPs/pull/9710
];
```

Fixture directory
`tooling/ef_tests/state/vectors/state_tests/prague/eip7702_set_code_tx/`:

- **Present**: `test_set_code_to_non_empty_storage_non_zero_nonce.json` ✓
- **Absent**: no `zero_nonce` variant

The skip entry names a sub-test ID within a fixture file that does not exist.
The parser checks for this name at test extraction time — since the file is
absent, the check never matches. H1 ✓ H2 ✓ H3 ✓.

For Osaka/Fusaka: neither the Prague nor the Osaka corpus contains a
`zero_nonce` variant. If such a fixture is added in a future corpus update,
the skip would need review (remove if ethrex implements the updated spec, or
convert to a genuine fix).

### nethermind

No comparable skip entry. H1 ✓ H3 ✓.

## Cross-reference table

| Client | H1: zero_nonce fixture absent | H2: skip is precautionary | H3: non_zero_nonce passes |
|---|---|---|---|
| geth | ✓ corpus checked | n/a | ✓ |
| besu | ✓ | n/a | ✓ |
| erigon | ✓ | n/a | ✓ |
| revm | ✓ | n/a | ✓ |
| ethrex | ✓ `parser.rs:34` — no-op | ✓ defensive precaution | ✓ |
| nethermind | ✓ | n/a | ✓ |

## Empirical tests

Fixture search result:
- `test_set_code_to_non_empty_storage_non_zero_nonce.json` — present, passes.
- No `zero_nonce` variant found anywhere in the ethrex corpus checkout.

ethrex reports 51,728/51,728 passing for established forks (item #25),
consistent with no hidden skip covering a real test.

## Conclusion

No divergence. H1–H3 satisfied. The skip entry in `SPECIFIC_IGNORED_TESTS`
(`parser.rs:34`) matches zero actual tests in the current corpus. No action
required today. If the `zero_nonce` fixture is added in a future EF corpus
update, the skip should be reviewed and either removed or converted to a fix.
