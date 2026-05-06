---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-2929, EIP-2930, EIP-3651, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 53: Access list gas + prewarm scope (EIP-2929 / EIP-2930)

## Summary

EIP-2930 access lists charge `TxAccessListAddressGas = 2400` per address
+ `TxAccessListStorageKeyGas = 1900` per storage key at the intrinsic-
gas layer (duplicates counted), and pre-warm the listed addresses /
slots into the EIP-2929 warm sets before execution begins. The audit
question is whether every client (a) charges the same intrinsic gas
formula on the same inputs and (b) ends up with the *same accessed-
address set* by the start of frame execution, including the implicit
warming of sender, tx.to, precompiles, coinbase (Shanghai+ EIP-3651),
EIP-7702 authorities, and the EIP-7702-resolved delegation target of
tx.to. Re-checked source-level: all six clients use identical constants
(`2400`/`1900`), apply the per-entry intrinsic formula, and converge on
the same accessed-address set by the time the first opcode executes.
Three structurally distinct mechanisms (eager `Prepare`, eager
`initialize`, and revm's lazy first-access) all reach the same
end-state. No divergence; Osaka inherits the EIP-2929/2930/3651/7702
prewarm contract unchanged.

## Question

For an arbitrary type-1/2/3/4 transaction with an access list:

  1. Does each client compute the same intrinsic gas
     `TxBase + 4*z + 16*nz + 2400*addr + 1900*key (+ 25000*authList)
     (+ 32000+initcode for create)`?
  2. Does each client end up with the same set of warm addresses /
     slots by the start of frame execution? Specifically the union of:
     {access-list contents, sender, tx.to, precompiles, Shanghai-
     coinbase, post-7702 authorities, post-7702 delegation target of
     tx.to}?
  3. Are the per-fork constants identical (Berlin: 2400/1900 stays;
     Shanghai EIP-3651 adds coinbase; Prague EIP-7702 adds authorities;
     Osaka adds nothing new for this contract)?

## Hypotheses

- **H1.** All six clients use `TxAccessListAddressGas = 2400` and
  `TxAccessListStorageKeyGas = 1900` for the per-entry intrinsic
  charge.
- **H2.** Intrinsic gas formula is per-entry (no de-duplication at the
  gas layer; duplicates count); but the warm set is per-unique
  (deduplication happens during prewarm into the warm address/slot
  sets).
- **H3.** All six clients warm the EIP-3651 coinbase address from
  Shanghai onward.
- **H4.** All six clients warm EIP-7702 authority addresses (every
  authorization in the type-4 tx) and the *post-authorization*
  delegation target of `tx.to` if `tx.to` carries a 7702 designator.
- **H5.** revm's lazy "first-access warming" yields the same warm set
  as the other five clients' eager prewarm, because the first load of
  any of these addresses during pre-execution still records it as
  warm in the journal (so subsequent accesses charge the warm cost).
- **H6.** Osaka introduces no EIP that changes EIP-2929 cost or
  prewarm scope.

## Findings

### geth

`core/state_transition.go:109–112`:

```go
// core/state_transition.go:109–112
if accessList != nil {
    gas += uint64(len(accessList)) * params.TxAccessListAddressGas
    gas += uint64(accessList.StorageKeys()) * params.TxAccessListStorageKeyGas
}
```

`params/protocol_params.go:100–101`:

```go
// params/protocol_params.go:100–101
TxAccessListAddressGas    uint64 = 2400  // Per address specified in EIP 2930 access list
TxAccessListStorageKeyGas uint64 = 1900  // Per storage key specified in EIP 2930 access list
```

H1, H2 ✓. Prewarm at `core/state/statedb.go:1407–1440`:

```go
// core/state/statedb.go:1407–1440
func (s *StateDB) Prepare(rules params.Rules, sender, coinbase common.Address, dst *common.Address, precompiles []common.Address, list types.AccessList) {
    if rules.IsEIP2929 && rules.IsEIP4762 {
        panic("eip2929 and eip4762 are both activated")
    }
    if rules.IsEIP2929 {
        al := newAccessList()
        s.accessList = al

        al.AddAddress(sender)
        if dst != nil {
            al.AddAddress(*dst)
        }
        for _, addr := range precompiles {
            al.AddAddress(addr)
        }
        for _, el := range list {
            al.AddAddress(el.Address)
            for _, key := range el.StorageKeys {
                al.AddSlot(el.Address, key)
            }
        }
        if rules.IsShanghai { // EIP-3651: warm coinbase
            al.AddAddress(coinbase)
        }
    }
    s.transientStorage = newTransientStorage()
    if rules.IsAmsterdam {
        s.stateReadList = bal.NewStateAccessList()
    }
}
```

Sender, dst, precompiles, AL entries, Shanghai-coinbase all warmed. H3
✓. Authority warming and delegation-target warming occur later in
`core/state_transition.go`:

  * Authorities: `state_transition.go:633` `st.state.AddAddressToAccessList(authority)`
    inside `validateAuthorization` — invoked unconditionally even when
    the authorization is rejected (intentional per EIP-7702 §6).
  * tx.to delegation target: `state_transition.go:539–541`
    `if addr, ok := types.ParseDelegation(st.state.GetCode(*msg.To)); ok {
    st.state.AddAddressToAccessList(addr) }` — runs *after*
    `applyAuthorization`, so it sees the post-authorization delegation
    target.

H4 ✓. Osaka inherits Prague's prewarm scope unchanged. H6 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/gascalculator/BerlinGasCalculator.java:44–89`
defines `ACCESS_LIST_ADDRESS_COST = 2400` and `ACCESS_LIST_STORAGE_COST
= 1900`; intrinsic computation iterates each AL entry and sums per-
entry. H1, H2 ✓.

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/MainnetTransactionProcessor.java:238–307`
builds `HashSet<Address>` (warm addresses) + `HashMultimap<Address,
Bytes32>` (warm slots) from:
  * AL contents,
  * code-delegation targets (`accessedDelegatorAddresses`),
  * `miningBeneficiary` if `warmCoinbase` (EIP-3651, Shanghai+).

`processCodeFromAccount` (line 743–754) additionally walks `tx.to`'s
delegation designator and warms the post-authorization target before
the call frame is built. H3, H4 ✓. `OsakaGasCalculator` extends
`PragueGasCalculator` unchanged for AL costs / prewarm. H6 ✓.

### erigon

`execution/protocol/mdgas/intrinsic_gas.go:139–157` iterates the AL,
charging `SafeMul`-protected `2400` per address and `1900` per storage
key. Constants `protocol.go:99–100` are 2400/1900. H1, H2 ✓.

Prewarm at `execution/state/intra_block_state.go:2185–2234` (`Prepare`):

  * sender, dst, precompiles, AL entries — same shape as geth.
  * Shanghai-coinbase via `AddAddressToAccessList(coinbase)`. H3 ✓.
  * Authorities via `verifyAuthorities` (`txn_executor.go:720–816`),
    which `MarkAddressAccess(authority)` for every authority including
    rejected ones (BAL recording).
  * **Delegation-target warming**: `Prepare` at
    `intra_block_state.go:2219–2227` reads `GetDelegatedDesignation(dst)`
    on the post-authorization state and warms the resolved target.
    H4 ✓.

H6 ✓.

### revm

Lazy-first-access warming in `crates/handler/src/pre_execution.rs`:

```rust
// crates/handler/src/pre_execution.rs:17–64 (load_accounts, excerpted)
journal.warm_precompiles(precompiles.warm_addresses().collect());
...
context.journal_mut().warm_coinbase_account(coinbase);  // gated on SpecId::SHANGHAI
...
// access list: iterate non-Legacy tx.access_list() entries
journal.warm_access_list(map);  // per-address HashSet<StorageKey> aggregates
```

Sender / tx.to / authorities / delegation-target are NOT prewarmed by
`load_accounts`; they are warmed via first-access during:

  * Sender: `validate_against_state_and_deduct_caller`
    (`pre_execution.rs:173`) — `journal.load_account_with_code_mut(sender)`.
  * Authorities: `apply_auth_list` (`pre_execution.rs:248`) —
    `journal.load_account_with_code_mut(authority)`.
  * Delegation designation applied at `pre_execution.rs:277`
    `authority_acc.delegate(authorization.address())` — runs **before**
    the call frame loads `tx.to`, so the resolved bytecode is the
    post-authorization delegation target.
  * tx.to and its delegated bytecode: warmed by the main call frame's
    target load.

The lazy-first-access still records the address as warm in the journal,
so every subsequent access charges the WARM read cost. By the time the
first opcode in the call frame executes, the warm set is identical to
what geth/besu/erigon/nethermind/ethrex eagerly computed. H1, H2, H3,
H4, H5 ✓. Constants come from `revm-context-interface`'s `GasParams`
defaults. H6 ✓.

### ethrex

`crates/vm/levm/src/utils.rs:489–502` charges the per-entry intrinsic
gas: `checked_add(2400)` per address + `checked_add(1900)` per key.
Constants in `gas_cost.rs:185–186` = 2400 / 1900. H1, H2 ✓.

`crates/vm/levm/src/vm.rs:767–814` (`Substate::initialize`) warms:

  * `origin` (sender),
  * coinbase (Shanghai+),
  * precompiles `1..=SIZE_PRECOMPILES_*` keyed by fork
    (`precompiles.rs:27–29`: `PRE_CANCUN=9, CANCUN=10, PRAGUE=17`),
  * P256 (Osaka+) via an extra `insert` at `vm.rs:797`,
  * AL contents into `FxHashSet`. H3 ✓.

EIP-7702 authority warming + delegation-target warming happens during
`prepare_execution` (`hooks/default_hook.rs:30–128`):

  * `validate_type_4_tx → eip7702_set_access_code` (line 559 →
    `vm.rs:287+`) applies authorizations and adds each authority to
    `accrued_substate.add_accessed_address` (utils.rs:313 in the
    per-tuple loop).
  * `set_bytecode_and_code_address` (line 125 → `default_hook.rs:669–704`)
    calls `eip7702_get_code` (`utils.rs:249–278`); at line 269
    `accrued_substate.add_accessed_address(auth_address)` warms the
    post-authorization delegation target before EVM execution.

H4 ✓. Osaka adds P256 to the precompile set but no other prewarm
change. H6 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/GasPolicy/IGasPolicy.cs:395–414` charges
`addressesCount * 2400 + storageKeysCount * 1900` (per-entry, with
duplicates counted). Constants `GasCostOf.cs:65–66` = 2400/1900. H1,
H2 ✓.

`src/Nethermind/Nethermind.Evm/StackAccessTracker.cs:43–56` `WarmUp()`
called from `TransactionProcessor.cs:675–678` when `UseTxAccessLists`
seeds the access list, plus `AddCoinbaseToTxAccessList` (Shanghai+ for
EIP-3651). H3 ✓.

EIP-7702 authority warming via `ProcessDelegations` at
`TransactionProcessor.cs:217,312–339`. Delegation-target warming via
`BuildExecutionEnvironment` (line 649) calling `GetCachedCodeInfo` which
returns the `delegationAddress`, then `accessTracker.WarmUp(delegationAddress)`
at line 670. Note: nethermind throws `InvalidDataException` at intrinsic
time when a tx carries an AL pre-Berlin (D-class error-type divergence;
non-forking).

H4 ✓. H6 ✓.

## Cross-reference table

| Client | H1 constants 2400/1900 | H2 per-entry intrinsic + dedup at warm-set | H3 EIP-3651 coinbase warm | H4 7702 authority + delegation-target warm | H5 lazy vs eager prewarm yields same warm set | H6 Osaka unchanged |
|---|---|---|---|---|---|---|
| geth | ✓ `params.TxAccessListAddressGas`/`TxAccessListStorageKeyGas` | ✓ | ✓ in `Prepare` | ✓ `AddAddressToAccessList(authority)` + `ParseDelegation(dst)` post-auth | n/a (eager) | ✓ |
| besu | ✓ `ACCESS_LIST_ADDRESS_COST`/`STORAGE_COST` in `BerlinGasCalculator` | ✓ | ✓ via `miningBeneficiary` | ✓ `accessedDelegatorAddresses` + `processCodeFromAccount` | n/a (eager) | ✓ |
| erigon | ✓ `protocol.go:99–100` | ✓ | ✓ in `Prepare` | ✓ `MarkAddressAccess(authority)` + `GetDelegatedDesignation(dst)` post-auth | n/a (eager) | ✓ |
| revm | ✓ via `GasParams` defaults | ✓ via `warm_access_list` | ✓ `warm_coinbase_account` gated on Shanghai | ✓ `apply_auth_list` warms authority + applies delegation before tx.to load | ✓ first-access journal record | ✓ |
| ethrex | ✓ `gas_cost.rs:185–186` | ✓ | ✓ in `Substate::initialize` | ✓ `eip7702_set_access_code` warms each authority + `eip7702_get_code` warms post-auth target | n/a (eager) | ✓ |
| nethermind | ✓ `GasCostOf.cs:65–66` | ✓ | ✓ via `AddCoinbaseToTxAccessList` | ✓ `ProcessDelegations` + `WarmUp(delegationAddress)` in `BuildExecutionEnvironment` | n/a (eager) | ✓ |

## Empirical tests

Standard EELS state-test suite under
`prague/eip2930_*` and `cancun/eip3651_*` covers:

  * Per-entry intrinsic (single-address AL, multi-address AL, AL with
    storage keys, AL with duplicate addresses → duplicates counted at
    intrinsic).
  * Warm-coinbase post-Shanghai: `BALANCE`/`EXTCODESIZE` on coinbase
    charges 100 (warm) instead of 2600 (cold).
  * Warm-precompile from inception of EIP-2929: `BALANCE` on `0x01`
    charges 100.

EIP-7702 prewarm coverage:

  * `prague/eip7702_set_code_tx/test_intrinsic_gas` — exercises both
    valid and invalid authorizations to confirm authorities are warmed
    even on rejection.
  * `prague/eip7702_set_code_tx/test_delegation_warm` — exercises the
    post-authorization delegation-target warming when tx.to carries a
    7702 designator.

All six clients pass these on every CI run (item #25 cross-client EF
suite, item #43 7702 skip semantics).

## Conclusion

No divergence. All six clients use identical EIP-2929/2930 constants
(2400/1900), the same per-entry intrinsic formula, and converge on the
same accessed-address set by the start of frame execution. Five clients
do this via eager prewarm in `Prepare` / `initialize` / `WarmUp`; revm
does it via lazy first-access during `load_accounts` →
`validate_against_state_and_deduct_caller` → `apply_auth_list` → main
call frame entry — both yield the same warm set when the first opcode
runs. EIP-3651 coinbase warming and EIP-7702 authority + delegation-
target warming are uniformly applied. Osaka adds no EIP that changes
this contract (Osaka adds P256 to the precompile set, which simply
joins the warmed-precompiles list). No further audit action.
