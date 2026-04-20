---
item: 43
title: EIP-7702 invalid authorization tuples are skipped, not transaction-invalid
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 43. EIP-7702 invalid authorization tuples are skipped, not transaction-invalid

**Status: No divergence found**

Reviewed the state-dependent authorization-processing rule from EIP-7702: malformed or state-invalid authorization tuples should be ignored individually, while the containing transaction still executes.

All five clients follow the same model:
- **go-ethereum**: `state_transition.go` validates each authorization in `applyAuthorization`, and explicitly ignores errors when iterating the auth list.
- **besu**: `CodeDelegationProcessor.processCodeDelegation` returns early on invalid chain ID, nonce, signature, existing non-delegated code, or nonce mismatch, then continues with later tuples.
- **reth/revm**: `revm-handler` `apply_auth_list` uses `continue` for wrong chain ID, nonce overflow, bad signature recovery, non-delegated code, and nonce mismatch.
- **ethrex**: `VM::eip7702_set_access_code` uses `continue` for every invalid-tuple condition and documents the intended "stop processing that tuple and continue to the next" behavior inline.
- **nethermind**: `TransactionProcessor.ProcessDelegations` calls `IsValidForExecution`, logs invalid tuples, and skips them without invalidating the transaction.

Related sanity check:
- The separate transaction-level rule that a **type-4 transaction must have a non-empty authorization list** is also enforced consistently in execution/well-formedness validation, not just txpool admission.

Conclusion:
- The "bad authorization tuple invalidates whole transaction" hypothesis is closed.
- Any remaining EIP-7702 transaction-validation lead will have to be narrower than tuple-skip semantics.

## Erigon re-audit note

**#43 EIP-7702 invalid auth tuples are skipped** — `verifyAuthorities` uses `continue` for each tuple-level invalidation (sig, nonce, chainID, code); the tx itself remains valid as long as `authorization_list` is non-empty.
