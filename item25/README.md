---
item: 25
title: EF State Tests — ethrex full suite
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 25. EF State Tests — ethrex full suite

**Status: All pass (42048/42048)**

Ran complete Ethereum Foundation state test suite against ethrex. All 42048 tests pass at 100%. No failures detected. This eliminates ethrex as a source of divergence from standard EF test vectors.

## Erigon re-audit note

**#25-27 EF state tests** — erigon `./build/bin/evm statetest` was used to verify #45b (BLOBBASEFEE) and #52 (empty-account) fixtures; both reproduced expected roots. (Bullet shared with items #26 and #27; full note preserved in [item26/README.md](../item26/README.md) and [item27/README.md](../item27/README.md) once extracted.)
