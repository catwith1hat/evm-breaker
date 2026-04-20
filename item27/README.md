---
item: 27
title: EIP-7702 spec change (PR #9710) — ethrex skipped test
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 27. EIP-7702 spec change (PR #9710) — ethrex skipped test

**Status: Non-issue**

ethrex skips `test_set_code_to_non_empty_storage[fork_Prague-state_test-zero_nonce]` due to EIP-7702 spec change (PR #9710). However, this exact test variant does NOT exist in current fixtures — only `non_zero_nonce` variant exists. The skip is a no-op.

## Erigon re-audit note

**#25-27 EF state tests** — erigon `./build/bin/evm statetest` was used to verify #45b (BLOBBASEFEE) and #52 (empty-account) fixtures; both reproduced expected roots. (Bullet shared with items #25 and #26.)
