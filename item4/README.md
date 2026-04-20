---
item: 4
title: ECRecover v-validation
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 4. ECRecover v-validation

**Status: No divergence found**

All clients correctly validate v ∈ {27, 28} (or recId ∈ {0, 1}):
- go-ethereum: `allZero(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false)`
- besu: `SECPSignature.create()` throws on invalid recId, caught → empty return
- nethermind: explicit `v == 27 || v == 28` check
- ethrex: secp256k1 `RecoveryId::try_from()` validation

## Erigon re-audit note

**#4 ECRECOVER v-validation** — `contracts.go:325-354`. `bitutil.TestBytes(input[32:63])` rejects any high-byte in v; `TransactionSignatureIsValid(v, r, s, true)` validates `v ∈ {0,1}` (after `-27` offset) and r,s ∈ (0, N). Identical behavior to geth.
