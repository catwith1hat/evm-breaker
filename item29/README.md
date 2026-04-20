---
item: 29
title: Nethermind CALL 63/64 gas rule
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 29. Nethermind CALL 63/64 gas rule

**Status: No divergence found**

Nethermind `EvmInstructions.Call.cs:210`: `gasLimit = UInt256.Min((UInt256)(gasAvailable - gasAvailable / 64), gasLimit)`. Matches go-ethereum.

## Erigon re-audit note

**#29 CALL 63/64ths rule** — handled in `statelessGasCall` inside `execution/vm/gas_table.go`; standard `availableGas - availableGas/64`.
