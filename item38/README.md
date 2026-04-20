---
item: 38
title: EIP-7702 delegation to precompile address
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 38. EIP-7702 delegation to precompile address

**Status: No divergence found**

Investigated whether delegating an EOA to a precompile address (e.g. `0x01`..`0x11`) causes any client to execute the native precompile through delegation instead of treating it as ordinary code lookup.

All five clients align on the same effective behavior: **delegation does NOT turn the target into a precompile call**. Instead, the delegation mechanism resolves code from state, and precompile targets have no state bytecode, so execution behaves like an empty-code call.

Per-client notes:
- **go-ethereum**: `EVM.Call` checks `precompile(addr)` on the original call target before delegation resolution. `resolveCode` follows one level of delegation via `StateDB.GetCode(target)`, so delegating to a precompile address yields empty code, not native precompile execution.
- **besu**: `CodeDelegationHelper.processTargetCode` explicitly returns `EMPTY_CODE` when the delegation target is a precompile.
- **reth / revm**: `load_account_delegated` loads delegated bytecode into `known_bytecode`, but precompile dispatch in `PrecompileProvider::run` keys on `inputs.bytecode_address`, which remains the original call target, not the delegated address.
- **ethrex**: `eip7702_get_code` fetches delegated account code from the database. Precompile execution is only entered when `current_call_frame.to` is itself a precompile address, so delegating to a precompile does not invoke native precompile handling.
- **nethermind**: `PrecompileCachedCodeInfoRepository` only returns precompile code when the original `codeSource` is a precompile. Delegation-following goes through world-state code lookup, so a delegated precompile target resolves to empty code.

Conclusion: **no fork here**. A delegated account pointing at a precompile address does not execute the precompile on any of the five clients reviewed.

## Erigon re-audit note

**#38 EIP-7702 delegation to precompile** — `execution/vm/evm.go:279-286`: `p, isPrecompile := evm.precompile(addr)` runs **before** any `ResolveCode(addr)` delegation follow. So delegating an EOA to `0x01..0x11` resolves to empty code (precompiles have no state bytecode) and does **not** invoke the native precompile. Matches geth/besu/reth/nethermind/ethrex behavior. Confirmed: no fork.
