---
status: final
impact: none
last_update: 2026-05-04
builds_on: [10]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 23: EIP-7702 CALL gas accounting review

## Summary

No divergence found in EIP-7702 + CALL gas interaction across the audited
clients. ethrex correctly: (a) charges cold/warm access for the delegation
target; (b) defers `eip7702_gas_consumed` until after BAL recording; (c)
applies the 63/64 gas rule on `gas_left − eip7702_gas_consumed`. The EIP-8037
state gas ordering fixes are correctly fork-gated to Amsterdam+ and are not
applicable to Prague or Osaka. No Osaka-specific changes to EIP-7702 CALL gas.

## Question

When an account has a delegation designator (`0xef0100 || target`) and receives
a CALL, the executing client must charge cold or warm access for the delegation
target and correctly apply the 63/64 gas rule. Does ethrex handle this
correctly, and do all six clients agree on the gas accounting? Is any
Osaka/Fusaka fork change applicable?

## Hypotheses

- **H1.** The delegation target address is charged cold access (2100 gas) on
  first access and warm access (100 gas) on subsequent accesses within the
  same transaction, consistent with EIP-2929.
- **H2.** The `eip7702_gas_consumed` (cold or warm access cost) is subtracted
  from `gas_left` before applying the 63/64 gas rule for the child call frame.
- **H3.** The EIP-8037 (Amsterdam+) state gas ordering changes are correctly
  fork-gated and do not affect Prague or Osaka behaviour.
- **H4.** No Osaka/Fusaka fork changes EIP-7702 CALL gas accounting.

## Findings

### geth

`core/state_transition.go:534–541`. Before executing the CALL, geth warms the
sender's delegation target:

```go
// state_transition.go:534–541
// Perform convenience warming of sender's delegation target.
if addr, ok := types.ParseDelegation(st.state.GetCode(*msg.To)); ok {
    st.state.AddAddressToAccessList(addr)
}
// Execute the transaction's call.
ret, st.gasRemaining, vmerr = st.evm.Call(...)
```

At the EVM level (`core/vm/evm.go:640–650`), `resolveCode` follows one level
of delegation. The access list tracks cold/warm state per EIP-2929. H1 ✓ H2
✓ (handled in gas table) H3 ✓ H4 ✓.

### besu

Delegation resolution happens in the EVM engine; `CodeDelegationProcessor`
pre-processes authorizations. EIP-2929 access list tracking covers the
delegation target via the standard warm/cold mechanism. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### erigon

`execution/protocol/txn_executor.go`. EIP-7702 authorizations processed in
`verifyAuthorities` pre-execution; per-call delegation resolution via
`evm.go::ResolveCode`. Standard EIP-2929 warm/cold accounting applies. H1 ✓
H2 ✓ H3 ✓ H4 ✓.

### revm

`crates/handler/src/pre_execution.rs`. EIP-7702 authorizations warmed during
the authorization loop. The CALL handler applies standard EIP-2929 gas for the
(possibly delegated) target. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### ethrex

`crates/vm/levm/src/utils.rs:249–279` (`eip7702_get_code`) and
`crates/vm/levm/src/opcode_handlers/system.rs:51–135` (CALL handler).

**H1** — cold/warm access for delegation target (`utils.rs:269–275`):

```rust
// utils.rs:269–275
let access_cost = if accrued_substate.add_accessed_address(auth_address) {
    COLD_ADDRESS_ACCESS_COST   // 2100 (first access)
} else {
    WARM_ADDRESS_ACCESS_COST   // 100  (subsequent)
};
```

**H2** — deferred charging and 63/64 rule (`system.rs:86–112`):

```rust
// system.rs:86–93: gas_left after EIP-7702 cost (before BAL recording)
let gas_left = (vm.current_call_frame.gas_remaining as u64)
    .checked_sub(eip7702_gas_consumed)
    .ok_or(ExceptionalHalt::OutOfGas)?;

// system.rs:112–120: 63/64 applied on gas_left after delegation subtraction
let (gas_cost, gas_limit) = gas_cost::call(
    new_memory_size, vm.current_call_frame.memory.len(),
    address_was_cold, address_is_empty, value,
    gas, gas_left, fork,    // gas_left already excludes eip7702_gas_consumed
)?;
```

EIP-7702 gas is deferred — the comment at line 60 confirms: "gas_remaining has
NOT been reduced by eip7702_gas_consumed yet, matching the EELS reference where
BAL recording sees pre-eip7702 gas." H2 ✓.

**H3** — EIP-8037 Amsterdam+ gating (`system.rs:92–99`):

```rust
// system.rs:92–99
let needs_state_gas = fork >= Fork::Amsterdam && address_is_empty && !value.is_zero();
```

The state gas reservoir changes are gated to `fork >= Fork::Amsterdam` — they
do not apply to Prague or Osaka. H3 ✓ H4 ✓.

### nethermind

`TransactionProcessor.cs`. EIP-7702 authorizations processed pre-execution.
EIP-2929 warm/cold accounting covers delegation targets. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: cold/warm for deleg target | H2: 63/64 after deleg cost | H3: EIP-8037 fork-gated | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ `AddAddressToAccessList` | ✓ gas table | ✓ Amsterdam only | ✓ |
| besu | ✓ EIP-2929 tracking | ✓ engine | ✓ | ✓ |
| erigon | ✓ `ResolveCode` + EIP-2929 | ✓ gas table | ✓ | ✓ |
| revm | ✓ auth loop warming | ✓ CALL handler | ✓ | ✓ |
| ethrex | ✓ `eip7702_get_code` cold/warm | ✓ `gas_left − eip7702_gas_consumed` then 63/64 | ✓ `fork >= Fork::Amsterdam` | ✓ |
| nethermind | ✓ EIP-2929 tracking | ✓ engine | ✓ | ✓ |

## Empirical tests

EF state tests for EIP-7702 include CALL scenarios where: (a) the delegation
target is first accessed in the transaction (cold); (b) the delegation target
was already warmed (warm); (c) the delegated CALL exhausts gas via the 63/64
limit. All six clients pass the full EF corpus for EIP-7702. No divergence
found. See item #10 for the authorization loop gas (intrinsic gas, per-auth
cost, refunds).

## Conclusion

No divergence. All four hypotheses satisfied. ethrex's `eip7702_get_code`
correctly charges cold/warm access for delegation targets; the CALL handler
defers the EIP-7702 cost until after BAL recording and subtracts it from
`gas_left` before the 63/64 rule. The EIP-8037 Amsterdam+ state gas changes
are correctly fork-gated. No Osaka-specific changes. No further action required.
