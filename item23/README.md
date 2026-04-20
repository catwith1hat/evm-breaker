---
item: 23
title: EIP-7702 gas accounting review
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 23. EIP-7702 gas accounting review

**Status: No divergence found (Prague)**

Reviewed ethrex's EIP-7702 + CALL interaction (`system.rs`, `utils.rs`):
- `eip7702_get_code` correctly charges cold/warm access for delegation target
- `calculate_cost_and_gas_limit_call` correctly applies 63/64 rule after subtracting all costs including delegation access
- EIP-7702 refund accumulation fixed (commit 6fa776f4e7, #6037)
- Recent EIP-8037 state gas ordering fixes (#6389, #6447) are Amsterdam-only, not applicable to Prague

## Erigon re-audit note

**#23 EIP-7702 + CALL gas accounting** — `txn_executor.go::verifyAuthorities` runs pre-execution; per-call delegation resolution handled by EVM's `ResolveCode` in `evm.go`. No refund double-counting observed.
