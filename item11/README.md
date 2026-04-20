---
item: 11
title: EIP-7623 floor data gas
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 11. EIP-7623 floor data gas

**Status: No divergence found**

Formula: `floor = 21000 + tokens * 10` where `tokens = calldata_cost / 4`.
Constants and post-execution floor enforcement match between go-ethereum (`state_transition.go:515-523`) and ethrex (`default_hook.rs:224-238`).

## Erigon re-audit note

**#11 EIP-7623 floor data gas** — `execution/protocol/mdgas/intrinsic_gas.go:127-137`: `tokenLen = dataLen + 3*nz` (equivalent to `zeroes + 4*nonzero`), `dataGas = tokenLen * TxTotalCostFloorPerToken`. Admission at `txn_executor.go:537` compares gas_limit against `max(intrinsic, FloorGasCost)`. Post-execution application at `txn_executor.go:621/625/640`: `max(FloorGasCost, txnGasUsedB4Refunds - refund)`. Constants match EIP-7623 spec.
