---
item: 42
title: BLAKE2f malformed final-flag gas path
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 42. BLAKE2f malformed final-flag gas path

**Status: No consensus divergence found**

Investigated the EIP-152 edge case where the 213-byte input length is correct, but the final flag byte is neither `0` nor `1`.

Initial implementation split:
- **go-ethereum**, **reth/revm**, and **ethrex** all parse `rounds`, derive gas from `rounds`, and only then reject an invalid final flag.
- **besu** and **nethermind** return precompile gas `0` at the precompile-interface layer when the final flag is invalid.

Why this looked promising:
- On its face, malformed BLAKE2f input appeared to produce different quoted gas costs before execution.
- If one client charged only the quoted precompile gas and another burned the full forwarded call gas on failure, a malformed `CALL`/`STATICCALL` to `0x09` could fork execution.

Call-site review closed the lead:
- **go-ethereum**: `RunPrecompiledContract` deducts the quoted cost, but `EVM.Call` zeroes all remaining gas on any non-`ErrExecutionReverted` failure.
- **reth/revm**: `blake2.rs` computes `gas_used` before final-flag validation, but `PrecompileError` becomes `InstructionResult::PrecompileError`, and frame unwinding does **not** return remaining gas for that result.
- **ethrex**: the precompile charges `rounds * BLAKE2F_ROUND_COST` before final-flag validation, but `handle_precompile_result` treats any precompile error as an exceptional revert with `gas_used = gas_limit`, i.e. all forwarded gas is burned.
- **nethermind**: even though `DataGasCost` is `0` for invalid final flags, `ExecutePrecompile` sets the child frame to out-of-gas-style failure for nested precompile errors, consuming the full forwarded gas.
- **besu**: `gasRequirement()` returns `0`, but `computePrecompile()` halts with `PRECOMPILE_ERROR`, and `MessageCallProcessor` treats that as a failed precompile call with no gas refund.

Conclusion:
- The precompile-interface gas quote differs, but the observable EVM behavior converges: an invalid-final-flag BLAKE2f call fails and burns the full supplied call gas.
- This is therefore **not** a live consensus fork candidate.

## Erigon re-audit note

**#42 BLAKE2f malformed final flag** — `contracts.go:828-835` `RequiredGas` returns `0` for wrong length (not the rounds-derived cost); `Run` at `contracts.go:848-855` rejects invalid length with `errBlake2FInvalidInputLength` and invalid final flag byte (not 0 or 1) with `errBlake2FInvalidFinalFlag`. Call-site (`RunPrecompiledContract` / EVM.Call) burns all forwarded gas on any non-revert precompile error. Same observable behavior as all other clients.
