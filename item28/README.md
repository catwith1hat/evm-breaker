---
item: 28
title: Nethermind EIP-7702 authorization processing
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 28. Nethermind EIP-7702 authorization processing

**Status: No divergence found**

Nethermind's `TransactionProcessor.cs:328-339` matches go-ethereum's `state_transition.go:590-615`:
- Both use account existence check for refund (`AccountExists` / `Exist`)
- Both set nonce correctly (Nethermind: `IncrementNonce` for existing, `CreateAccount(0, 1)` for new)
- Refund value: `CallNewAccountGas - TxAuthTupleGas = 25000 - 12500 = 12500`
- Nethermind EXTCODESIZE does NOT follow delegation (`followDelegation: false`), consistent with spec

## Erigon re-audit note

**#28 Nethermind EIP-7702 authorization** — nethermind-specific; for erigon the `verifyAuthorities` refund logic uses `state.Exist(authority)` to decide between crediting `PerEmptyAccountCost - PerAuthBaseCost` (existing) vs zero (fresh), matching geth.
