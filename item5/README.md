---
item: 5
title: P256VERIFY (EIP-7212 / RIP-7212)
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 5. P256VERIFY (EIP-7212 / RIP-7212)

**Status: Not applicable**

P256VERIFY (0x100) is L2-only in ethrex and absent from go-ethereum/reth Prague precompile sets. Not a divergence vector for L1.

## Erigon re-audit note

**#5 P256VERIFY** — `contracts.go:190-208` (`PrecompiledContractsPrague`) contains **no `p256Verify` entry**. P256VERIFY lives only in `PrecompiledContractsNapoli`/`Bhilai`/`Osaka` (addresses 0x01,0x00). Not a Prague-fork divergence vector.
