---
item: 26
title: EF State Tests — go-ethereum full suite
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 26. EF State Tests — go-ethereum full suite

**Status: All Prague/Cancun pass; Osaka-only failures**

Ran all EF state tests through `geth evm statetest`. Zero failures on Prague and Cancun tests. Only failures are Osaka-specific:
- `eip7594_peerdas` (blob count limits)
- `eip7883_modexp_gas_increase` (ModExp gas changes)
- `eip7825_transaction_gas_limit_cap`
- `eip7823_modexp_upper_bounds`
- `eip7939_count_leading_zeros`
- `eip7951_p256verify_precompiles`

None of these are relevant to Prague fork.

## Erigon re-audit note

**#25-27 EF state tests** — erigon `./build/bin/evm statetest` was used to verify #45b (BLOBBASEFEE) and #52 (empty-account) fixtures; both reproduced expected roots. (Bullet shared with items #25 and #27.)
