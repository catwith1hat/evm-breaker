---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 38: EIP-7702 delegation to a precompile address

## Summary

Investigate whether an EOA carrying an EIP-7702 delegation designation
(`0xef0100 || target`) pointing at a precompile address (`0x01..0x11`,
`0x0100..0x01FF`, …) causes any client to route the call into the native
precompile through the delegation-following code path. All six clients agree:
**delegation does not promote the call to a native precompile**. Each client
keys precompile dispatch on the *original call target* (the EOA, or the
`bytecode_address`), not on the address yielded by following the 7702
designation. After delegation following, the bytecode resolved is the
delegation target's *state code*, which is empty for native precompiles, so
the call returns successfully with empty output. Re-confirmed against the
current Fusaka source trees; Osaka adds new precompiles via the L2 range and
EIP-7939 (CLZ) but does not alter the 7702 dispatch logic.

## Question

Given an EOA `E` whose state code is the EIP-7702 delegation designator
`0xef0100 || P` where `P ∈ {precompile addresses}`, what does each client do
when a call arrives at `E`?

  * Does it execute precompile `P` natively (divergence-grade if any client
    does this and another does not)?
  * Does it run an empty-bytecode call (no-op success)?
  * Does it crash, halt, or fail validation upstream?

## Hypotheses

- **H1.** Top-level transaction whose `to` is the delegated EOA: precompile
  dispatch keys on `to == E` only, not on the resolved delegation target
  `P`. No precompile is invoked.
- **H2.** `CALL`/`STATICCALL`/`DELEGATECALL`/`CALLCODE` from a contract to
  the delegated EOA: same — dispatch keys on the call instruction's target,
  not the 7702 follow-through.
- **H3.** After dispatch falls through, code is loaded by following the 7702
  designation to `P` and reading `P`'s state code. Precompile addresses
  carry no state code, so the call runs zero-byte bytecode and returns
  success with empty output (modulo gas).
- **H4.** No Osaka/Fusaka change re-keys precompile dispatch onto the
  resolved 7702 target.

## Findings

### geth

`core/vm/evm.go:267` (top-level `Call`):

```go
// core/vm/evm.go:267–313
p, isPrecompile := evm.precompile(addr)
if !evm.StateDB.Exist(addr) { ... }
...
if isPrecompile {
    ret, gas, err = RunPrecompiledContract(evm.StateDB, p, addr, input, gas, ...)
} else {
    code := evm.resolveCode(addr)
    if len(code) == 0 {
        ret, err = nil, nil   // gas unchanged
    } else {
        contract := NewContract(caller, addr, value, gas, evm.jumpDests)
        ...
        contract.SetCallCode(evm.resolveCodeHash(addr), code)
        ret, err = evm.Run(contract, input, false)
    }
}
```

Identical structure for `CallCode` (`:361`), `DelegateCall` (`:404`) and
`StaticCall` (`:456`): `evm.precompile(addr)` is called *before*
`resolveCode(addr)` and is keyed on the original `addr`. `resolveCode` is
the only place delegation following happens:

```go
// core/vm/evm.go:639–651
func (evm *EVM) resolveCode(addr common.Address) []byte {
    code := evm.StateDB.GetCode(addr)
    if !evm.chainRules.IsPrague {
        return code
    }
    if target, ok := types.ParseDelegation(code); ok {
        // Note we only follow one level of delegation.
        return evm.StateDB.GetCode(target)
    }
    return code
}
```

So delegating `E → P`: `evm.precompile(E) == (nil, false)` (E is an EOA,
not a precompile), then `resolveCode(E) → GetCode(P) == []` (precompiles
have no state code), then the `len(code) == 0` branch returns `nil, nil`
without running any code. H1, H2, H3 ✓.

Osaka instruction set (`core/vm/jump_table.go:103–107`) inherits Prague +
EIP-7939 (CLZ); precompile dispatch and `resolveCode` are untouched. H4 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/worldstate/CodeDelegationHelper.java:83–127`
contains the explicit short-circuit: when the 7702 target address is a
precompile, return `EMPTY_CODE`:

```java
// CodeDelegationHelper.java:105–127
private static Code processTargetCode(
    final WorldUpdater worldUpdater,
    final Predicate<Address> isPrecompile,
    final Address targetAddress,
    final Optional<? extends Eip7928AccessList> eip7928AccessList) {
  if (targetAddress == null) {
    return EMPTY_CODE;
  }

  final Account targetAccount = worldUpdater.get(targetAddress);
  eip7928AccessList.ifPresent(t -> t.addTouchedAccount(targetAddress));

  if (targetAccount == null || isPrecompile.test(targetAddress)) {
    return EMPTY_CODE;                     // ← explicit precompile short-circuit
  }

  if (targetAccount.getCodeCache() != null) {
    return targetAccount.getOrCreateCachedCode();
  }

  return targetAccount.getOrCreateCachedCode();
}
```

Two distinct mechanisms therefore both prevent native precompile execution
through 7702 in besu: (a) the precompile dispatch happens on the original
call target before delegation-following is even consulted; and (b) even if
delegation-following is reached and the target *is* a precompile, this
helper explicitly substitutes `EMPTY_CODE` rather than the native precompile.
H1, H2, H3 ✓ (with belt-and-suspenders behaviour on top of H1/H2). H4 ✓ —
no Osaka changes to this file.

### erigon

`execution/vm/evm.go:278–285`: precompile dispatch happens *before*
`ResolveCode`:

```go
// execution/vm/evm.go:278–285
p, isPrecompile := evm.precompile(addr)
var code []byte
if !isPrecompile {
    code, err = evm.intraBlockState.ResolveCode(addr)
    if err != nil {
        return nil, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
}
```

`ResolveCode` (`execution/state/intra_block_state.go:803–817`) is the only
delegation-following site:

```go
// execution/state/intra_block_state.go:803–817
func (sdb *IntraBlockState) ResolveCode(addr accounts.Address) ([]byte, error) {
    code, err := sdb.getCode(addr, false)
    // eip-7702
    if delegation, ok := types.ParseDelegation(code); ok {
        return sdb.getCode(delegation, false)
    }
    if err != nil {
        return nil, err
    }
    return code, nil
}
```

Same shape as geth: `precompile(addr)` keys on the original `addr`;
delegation-following only ever reads state code. H1, H2, H3 ✓. Osaka
inherits Prague + EIP-7939 only. H4 ✓.

### revm

Two-stage architecture: the call-instruction handler (and the top-level
transaction handler) populates `CallInputs.bytecode_address = target_address`
and bundles the resolved bytecode into `known_bytecode`. Precompile dispatch
then keys on `bytecode_address`, *not* on whatever address the delegation
followed to.

`crates/handler/src/execution.rs:21–50` (top-level tx):

```rust
// crates/handler/src/execution.rs:21–50
TxKind::Call(target_address) => {
    let account = &journal.load_account_with_code(target_address)?.info;

    let known_bytecode = if let Some(delegated_address) =
        account.code.as_ref().and_then(Bytecode::eip7702_address)
    {
        let account = &journal.load_account_with_code(delegated_address)?.info;
        (account.code_hash(), account.code.clone().unwrap_or_default())
    } else {
        (account.code_hash(), account.code.clone().unwrap_or_default())
    };
    Ok(FrameInput::Call(Box::new(CallInputs {
        ...
        target_address,
        bytecode_address: target_address,        // ← original target, not delegated
        known_bytecode,
        ...
    })))
}
```

`crates/interpreter/src/instructions/contract.rs:129–168` (CALL opcode), and
the analogous CALLCODE/DELEGATECALL/STATICCALL builders at `:174–`/`:209–`/
`:235–`/`:273–`, all set `bytecode_address: to` — `to` is the address popped
from the stack, the original call target.

`crates/handler/src/precompile_provider.rs:139–146`:

```rust
// crates/handler/src/precompile_provider.rs:139–146
fn run(
    &mut self,
    context: &mut CTX,
    inputs: &CallInputs,
) -> Result<Option<InterpreterResult>, String> {
    let Some(precompile) = self.precompiles.get(&inputs.bytecode_address) else {
        return Ok(None);
    };
    ...
}
```

So a call to delegated EOA `E → P`: `bytecode_address = E`,
`precompiles.get(&E) == None`, fall through to bytecode execution with
`known_bytecode = code(P) = empty`. H1, H2, H3 ✓. Osaka does not introduce a
delegation re-keying. H4 ✓.

### ethrex

`crates/vm/levm/src/utils.rs:249–278` (`eip7702_get_code`) returns a tuple
where `code_address` is the delegation target when the account is delegated:

```rust
// crates/vm/levm/src/utils.rs:249–278
pub fn eip7702_get_code(
    db: &mut GeneralizedDatabase,
    accrued_substate: &mut Substate,
    address: Address,
) -> Result<(bool, u64, Address, Code), VMError> {
    let bytecode = db.get_account_code(address)?;

    if !code_has_delegation(&bytecode.bytecode)? {
        return Ok((false, 0, address, bytecode.clone()));
    }

    let auth_address = get_authorized_address_from_code(&bytecode.bytecode)?;
    ...
    let authorized_bytecode = db.get_account_code(auth_address)?.clone();
    Ok((true, access_cost, auth_address, authorized_bytecode))
}
```

The call dispatch in `crates/vm/levm/src/opcode_handlers/system.rs:938–940`
contains an **explicit guard** that prevents precompile execution when the
call landed via 7702 delegation, even though `code_address` may be a
precompile address:

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:938–940
if precompiles::is_precompile(&code_address, self.env.config.fork, self.vm_type)
    && !is_delegation_7702
{
    ...                                      // execute native precompile
}
```

Top-level transactions go through `crates/vm/levm/src/vm.rs:621–642`, which
checks `self.current_call_frame.to` (the original target, not a 7702-resolved
address):

```rust
// crates/vm/levm/src/vm.rs:621–642
if precompiles::is_precompile(
    &self.current_call_frame.to,
    self.env.config.fork,
    self.vm_type,
) {
    ...
    let result = Self::execute_precompile(
        call_frame.code_address, ...
    );
    return result;
}
```

For a top-level tx whose `to` is the delegated EOA, `to` is the EOA address,
not a precompile, so `is_precompile(to)` is false and the path falls through
to interpreter execution with the (empty) delegated bytecode. For nested
calls, the explicit `&& !is_delegation_7702` clause is the load-bearing
check: even if the call address resolves to a precompile via 7702, native
precompile execution is suppressed. H1, H2, H3 ✓. H4 ✓.

### nethermind

`src/Nethermind/Nethermind.Blockchain/PrecompileCachedCodeInfoRepository.cs:27–36`
fast-paths precompile lookups, but only when the `codeSource` (original call
target) is itself a precompile:

```csharp
// PrecompileCachedCodeInfoRepository.cs:27–36
public CodeInfo GetCachedCodeInfo(Address codeSource, bool followDelegation, IReleaseSpec vmSpec,
    out Address? delegationAddress)
{
    if (vmSpec.IsPrecompile(codeSource) && _cachedPrecompile.TryGetValue(codeSource, out CodeInfo cachedCodeInfo))
    {
        delegationAddress = null;
        return cachedCodeInfo;
    }
    return baseCodeInfoRepository.GetCachedCodeInfo(codeSource, followDelegation, vmSpec, out delegationAddress);
}
```

The base repository
(`src/Nethermind/Nethermind.Evm/CodeInfoRepository.cs:43–63`) follows the
same discipline: precompile fast-path keyed on `codeSource`, then delegation
following into `InternalGetCodeInfo(delegationAddress, vmSpec)` which
returns *bytecode*, not a wrapped precompile:

```csharp
// CodeInfoRepository.cs:43–63
public CodeInfo GetCachedCodeInfo(Address codeSource, bool followDelegation, IReleaseSpec vmSpec, out Address? delegationAddress)
{
    delegationAddress = null;
    if (vmSpec.IsPrecompile(codeSource))
    {
        _worldState.AddAccountRead(codeSource);
        return _localPrecompiles[codeSource];
    }

    CodeInfo codeInfo = InternalGetCodeInfo(codeSource, vmSpec);

    if (!codeInfo.IsEmpty && ICodeInfoRepository.TryGetDelegatedAddress(codeInfo.CodeSpan, out delegationAddress))
    {
        if (followDelegation)
        {
            codeInfo = InternalGetCodeInfo(delegationAddress, vmSpec);
        }
    }

    return codeInfo;
}
```

For delegated `E → P`: `IsPrecompile(E)` is false; the code at `E` is the
designator; delegation-following calls `InternalGetCodeInfo(P, vmSpec)` which
reads `_worldState.GetCodeHash(P)` — empty for precompiles — and returns
`CodeInfo.Empty`. The call therefore runs no opcode and returns
successfully. H1, H2, H3 ✓. Nethermind has no Osaka-specific change to this
plumbing. H4 ✓.

## Cross-reference table

| Client | H1 top-level dispatch | H2 nested CALL dispatch | H3 follow-through resolves to empty code | H4 Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ `precompile(addr)` keyed on original `addr` | ✓ same path for CALL/CALLCODE/DELEGATECALL/STATICCALL | ✓ `resolveCode → GetCode(target)` empty for precompiles | ✓ |
| besu | ✓ precompile dispatch on original target | ✓ same | ✓ + explicit `EMPTY_CODE` short-circuit in `processTargetCode` | ✓ |
| erigon | ✓ `precompile(addr)` before `ResolveCode(addr)` | ✓ same | ✓ `ResolveCode` follows once, returns `getCode(delegation)` (empty for precompiles) | ✓ |
| revm | ✓ `bytecode_address = target_address` | ✓ all CALL builders set `bytecode_address: to` | ✓ `known_bytecode` filled from delegated account's state code (empty) | ✓ |
| ethrex | ✓ `to` checked against precompile set | ✓ explicit `&& !is_delegation_7702` guard | ✓ `eip7702_get_code` reads `auth_address` state code (empty) | ✓ |
| nethermind | ✓ `IsPrecompile(codeSource)` keyed on original | ✓ same path through `CodeInfoRepository` | ✓ `InternalGetCodeInfo(delegationAddress)` returns empty code | ✓ |

## Empirical tests

The following two-tx state-test fixture would surface any client that
violated the dispatch contract:

  * Pre-state: account `A = 0x1111…` is an EOA with state code
    `0xef0100 || 0x0000…0001` (a 7702 designator pointing at the
    `ECRECOVER` precompile). Account `S` is a sender EOA with sufficient
    balance.
  * Tx 1 (top-level): `to = A`, `data = <ECRECOVER input>`,
    `gas_limit = 100_000`, `value = 0`. **Expected on all six clients:**
    success, empty output, only intrinsic gas + cold-account access cost
    (no `ECRECOVER_BASE_GAS = 3000`, no signature recovery).
  * Tx 2 (contract-mediated): a deployed contract at `C` does
    `CALL(GAS, A, 0, in, insz, out, outsz)`. Expected: callee runs zero
    bytecode and returns success with empty output. The CALL gas cost is
    the standard 100 (warm) / 2600 (cold) plus the 7702 access cost for
    the delegation target — not the precompile execution cost.

Each client's existing EIP-7702 conformance suite (besu
`CodeDelegationHelperTest.java`, geth EELS-derived state tests, ethrex
`crates/vm/levm/src/utils.rs` unit tests, revm ee-tests, erigon staged-sync
diff harness) already exercises delegation to non-precompile addresses; the
explicit precompile-target case is covered by EELS state-tests under
`prague/eip7702_set_code_tx`.

## Conclusion

No divergence. Across all six clients, EIP-7702 delegation never promotes a
call to native precompile execution: precompile dispatch is invariably keyed
on the *original* call target, and the only path that follows a 7702
designation does so to fetch state bytecode (which is empty for any
precompile address). Two clients (besu, ethrex) carry an explicit
belt-and-suspenders guard on top of this; the other four (geth, erigon, revm,
nethermind) achieve the same outcome structurally by virtue of dispatch
ordering. Osaka introduces no change that touches this contract. No further
action.
