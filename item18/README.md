---
item: 18
title: EVM opcode audit (ethrex)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 18. EVM opcode audit (ethrex)

**Status: No divergence found**

Audited via code review:
- **MCOPY**: Uses `buffer.copy_within()` (memmove semantics) — correct for overlapping regions.
- **TSTORE/TLOAD**: Transient storage created fresh per tx via `Substate::from_accesses` → `TransientStorage::default()`. Reverts handled via `revert_backup` which restores full Substate. DELEGATECALL correctly uses `current_call_frame.to`. All correct.
- **CREATE/CREATE2**: Address calculation standard. 63/64 gas rule via `max_message_call_gas()`. No issues.
- **SELFDESTRUCT (EIP-6780)**: Correctly checks `fork >= Cancun` and `is_account_created`. Tracks created accounts properly.
- **Memory expansion**: Uses `div_ceil()` for word count — no off-by-one.
- **SSTORE gas/refund**: Constants match EIP-2929/EIP-3529 spec (REMOVE=4800, RESTORE_EMPTY=19900, RESTORE=2800).
- **Precompile gas on failure**: Correctly consumed (no gas returned on failure), matching go-ethereum behavior.

## Erigon re-audit note

**#18 EVM opcode audit** — items covered elsewhere (SELFDESTRUCT #39-40, MCOPY via instructions.go, SSTORE constants in `params/protocol_params.go` matching EIP-2929/3529).
