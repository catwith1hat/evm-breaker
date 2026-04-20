---
item: 10
title: EIP-7702 set-code transaction handling
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 10. EIP-7702 set-code transaction handling

**Status: No divergence found**

Compared go-ethereum and ethrex implementations in detail:
- Intrinsic gas: both charge `len(authList) * 25000` (PER_AUTH_BASE_COST).
- Authorization processing: both validate chain_id, nonce overflow, ecrecover, empty/delegated code check, nonce match, then set code and increment nonce.
- Refund for existing accounts: go-ethereum uses `Exist()` (true if account in trie), ethrex uses `!is_empty()` (true if nonce>0 or balance>0 or code). Both give same result for practical cases (non-existent = no refund, existing = refund).
- 63/64ths gas rule: both subtract total call costs (including cold access + delegation target cold) before applying the rule. Order of operations matches.

## Erigon re-audit note

**#10 EIP-7702 set-code tx** — `execution/types/authorization.go`: `RecoverSigner` guards `ath.Nonce == math.MaxUint64`; `RecoverSignerFromRLP` rejects `yParity > 1` and uses `TransactionSignatureIsValid(sig[64], &r, &s, false)` (allowPreEip2s=false, so s > N/2 rejected). `execution/protocol/txn_executor.go::verifyAuthorities` (lines ~720-817) validates chainID (0 = wildcard), recovers signer, checks empty-or-delegated code, nonce match, refunds `PerEmptyAccountCost - PerAuthBaseCost` on `Exist()`, SetCode (or reset), SetNonce(+1). Matches geth semantics.
