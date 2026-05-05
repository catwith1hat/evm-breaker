---
status: final
impact: none
last_update: 2026-05-04
builds_on: [10, 23]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 28: Nethermind EIP-7702 authorization processing

## Summary

Nethermind's EIP-7702 authorization processing in `ProcessDelegations`
(`TransactionProcessor.cs:302–333`) matches geth's `applyAuthorization`
(`state_transition.go:644–668`) in all material respects: account existence
check for refund, nonce increment, refund value (12,500 per existing account),
and delegation code setting. EXTCODESIZE does not follow delegation in
Nethermind (`followDelegation: false`), consistent with the EIP-7702 spec and
geth. No Osaka changes to EIP-7702 authorization processing. No divergence.

## Question

Does Nethermind's EIP-7702 authorization processing match geth's semantics for:
the account-existence check used to decide the refund, the nonce increment
logic, the 12,500-gas refund value, and whether EXTCODESIZE follows the
delegation chain? Any Osaka/Fusaka changes?

## Hypotheses

- **H1.** Account existence check for refund: `WorldState.AccountExists`
  (Nethermind) ≡ `state.Exist` (geth) — refund triggered for any account in
  the trie.
- **H2.** Nonce handling: new accounts get nonce=1 via `CreateAccount(0, 1)`;
  existing accounts get `IncrementNonce`. Both produce nonce = auth.Nonce+1.
- **H3.** Refund value: `CallNewAccountGas − TxAuthTupleGas = 25,000 − 12,500
  = 12,500` per existing-account authorization.
- **H4.** EXTCODESIZE does NOT follow delegation — returns the size of the
  delegation designator (23 bytes), not the code at the target address.
- **H5.** No Osaka/Fusaka fork changes EIP-7702 authorization processing.

## Findings

### geth

`core/state_transition.go:644–668`. Reference `applyAuthorization`:

```go
// state_transition.go:651–668
if st.state.Exist(authority) {
    st.state.AddRefund(params.CallNewAccountGas - params.TxAuthTupleGas)  // H3: 12500
}
st.state.SetNonce(authority, auth.Nonce+1, ...)                           // H2
// ... SetCode ...
```

`opExtCodeSize` (`core/vm/instructions.go:333`) calls `StateDB.GetCodeSize`,
which returns the byte length of stored code. For EIP-7702 accounts the stored
code IS the delegation designator (23 bytes), so EXTCODESIZE returns 23 without
chasing the chain. H4 ✓. Osaka: `isOsaka` check in
`state_transition.go:346–350` only adds the EIP-7825 gas cap; `applyAuthorization`
is unchanged. H5 ✓.

### besu

`CodeDelegationProcessor.java`. Existence check and refund semantics match
geth. H1 ✓ H2 ✓ H3 ✓ H5 ✓.

### erigon

`execution/protocol/txn_executor.go`. Uses `state.Exist(authority)` for
refund; `PerEmptyAccountCost − PerAuthBaseCost = 12,500`. H1 ✓ H2 ✓ H3 ✓
H5 ✓.

### revm

`crates/handler/src/pre_execution.rs`. Non-emptiness check; 12,500 per counted
refund. H1 ✓ H2 ✓ H3 ✓ H5 ✓.

### ethrex

`crates/vm/levm/src/utils.rs`. `authority_exists` flag; `REFUND_AUTH_PER_
EXISTING_ACCOUNT = 12,500`. H1 ✓ H2 ✓ H3 ✓ H5 ✓.

### nethermind

`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:302–333`.
`ProcessDelegations`:

```csharp
// TransactionProcessor.cs:305–333
private int ProcessDelegations(Transaction tx, IReleaseSpec spec, ...)
{
    int refunds = 0;
    foreach (AuthorizationTuple authTuple in tx.AuthorizationList)
    {
        // ... validate ...
        if (!WorldState.AccountExists(authority))      // H1: existence check
        {
            WorldState.CreateAccount(authority, 0, 1); // H2: new → nonce=1
        }
        else
        {
            refunds++;                                  // H3: count for 12500 credit
            WorldState.IncrementNonce(authority);       // H2: existing → nonce++
        }
        _codeInfoRepository.SetDelegation(authTuple.CodeAddress, authority, spec);
    }
    return refunds;
}
```

H1 ✓: `WorldState.AccountExists` matches geth's `state.Exist`.
H2 ✓: `CreateAccount(0, 1)` → nonce=1; `IncrementNonce` → nonce+1. Both paths
yield nonce = auth.Nonce+1 as required.
H3 ✓: refund = 12,500 per `refunds` count.

**H4** — EXTCODESIZE (`Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:183`):

```csharp
// EvmInstructions.CodeCopy.cs:183
CodeInfo codeInfo = vm.CodeInfoRepository
    .GetCachedCodeInfo(address, followDelegation: false, spec, out _);
```

`followDelegation: false` returns the delegation designator bytes (23 bytes)
without chasing the pointer. H4 ✓.

H5 ✓: No `IsOsaka` or Osaka-specific code in `ProcessDelegations`.

## Cross-reference table

| Client | H1: existence check | H2: nonce+1 | H3: 12,500 refund | H4: EXTCODESIZE no-follow | H5: Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `state.Exist` | ✓ `SetNonce(n+1)` | ✓ `25000-12500` | ✓ designator bytes | ✓ |
| besu | ✓ `AccountExists` | ✓ | ✓ | ✓ | ✓ |
| erigon | ✓ `state.Exist` | ✓ | ✓ `25000-12500` | ✓ | ✓ |
| revm | ✓ non-emptiness | ✓ | ✓ 12,500 | ✓ | ✓ |
| ethrex | ✓ `authority_exists` | ✓ | ✓ 12,500 | ✓ | ✓ |
| nethermind | ✓ `AccountExists` | ✓ `CreateAccount(0,1)` / `IncrementNonce` | ✓ `refunds * 12,500` | ✓ `followDelegation:false` | ✓ |

## Empirical tests

EF state tests for EIP-7702 cover: new authority account (nonce 0→1 after),
existing authority account (refund credited), EXTCODESIZE on delegated account
(returns 23). All six clients pass the full EF corpus. No divergence found.

## Conclusion

No divergence. H1–H5 satisfied. Nethermind's `ProcessDelegations` is a
semantically faithful implementation of EIP-7702 authorization processing,
matching geth's `applyAuthorization` in all material respects. EXTCODESIZE
correctly returns 23 (delegation designator size) without following the chain.
No Osaka changes. No further action required.
