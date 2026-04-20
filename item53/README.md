---
item: 53
title: Access list gas (EIP-2929/EIP-2930)
status: no-divergence
date_audited: 2026-04-20
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 53. Access list gas (EIP-2929/EIP-2930)

**Status: Closed (2026-04-20) — no consensus fork found on standard inputs. Several non-forking prewarm-scope and error-type candidates recorded for followup.**

Spec: each access-list entry costs `TxAccessListAddressGas = 2400` per address + `TxAccessListStorageKeyGas = 1900` per storage key; duplicates are charged at the intrinsic level, and entries are pre-warmed (deduped) into the warm address / slot sets before execution begins.

#### Per-client audit (source-reviewed 2026-04-20)

| Client | Intrinsic gas formula | Prewarm invocation | Constants | Notes |
|---|---|---|---|---|
| go-ethereum | `core/state_transition.go:109-112` — `len*2400 + storageKeys*1900`, per-entry | `core/state/statedb.go:1342-1371` `Prepare()` seeds sender, tx.to (if set), precompiles, AL entries, coinbase (Shanghai+); authorities added in `state_transition.go:579` | `params/protocol_params.go:97-98` = 2400/1900 | Baseline reference. |
| erigon | `execution/protocol/mdgas/intrinsic_gas.go:139-157` — `SafeMul` per-entry, overflow-safe | `execution/state/intra_block_state.go:2185-2234` `Prepare()` adds sender, dst, precompiles, AL entries, coinbase (Shanghai+), authorities (Prague+), **and delegation-designation target of dst** if present | `protocol.go:99-100` = 2400/1900 | Delegation-target prewarm mirrors geth behavior. |
| besu | `evm/.../BerlinGasCalculator.java:44-89` — `2400*addr + 1900*slot`, per-entry | `MainnetTransactionProcessor.java:238-307` builds `HashSet<Address>` + `HashMultimap<Address,Bytes32>` from AL + code-delegators + `miningBeneficiary` (if warmCoinbase) | `ACCESS_LIST_ADDRESS_COST=2400`, `ACCESS_LIST_STORAGE_COST=1900` | Uses `miningBeneficiary` (PoA-aware) instead of raw block coinbase. |
| reth | `crates/transaction-pool/src/validate/eth.rs:1388-1422` delegates to `revm_interpreter::gas::calculate_initial_tx_gas(spec, input, is_create, addr_count, storage_count, auth_count)` | revm handler (not reth) performs AL/precompile/coinbase/authority prewarm | revm-interpreter v34.0.0 (`Cargo.lock:10558-10559`) | Prewarm scope lives in revm internals; needs revm-side verification. |
| ethrex | `crates/vm/levm/src/utils.rs:489-502` — loops AL, `checked_add(2400)` per addr + `checked_add(1900)` per key | `crates/vm/levm/src/vm.rs:767-814` `Substate::initialize` seeds origin, coinbase (Shanghai+), precompiles `1..=SIZE_PRECOMPILES_*` by fork, P256 (Osaka+), then AL contents into `FxHashSet` | `gas_cost.rs:185-186` = 2400/1900 | Precompile range is fork-keyed constant, not derived from EVM registry. **No delegation-target prewarm in `initialize`.** |
| nethermind | `src/Nethermind/Nethermind.Evm/GasPolicy/IGasPolicy.cs:395-414` — `addressesCount*2400 + storageKeysCount*1900` | `StackAccessTracker.cs:43-56` `WarmUp()` (called from `TransactionProcessor.cs:675-678` when `UseTxAccessLists`), then `AddCoinbaseToTxAccessList` (Shanghai+) | `GasCostOf.cs:65-66` = 2400/1900 | Throws `InvalidDataException` at intrinsic time when tx carries AL pre-Berlin. |

All six clients apply identical constants and the spec's per-entry gas formula (duplicates counted at gas level, deduped at prewarm-set level). No consensus-level divergence found on standard inputs.

#### Followup candidates (investigated 2026-04-20)

1. **ethrex prewarm scope vs delegation target (7702)** — **RESOLVED, no fork.** `Substate::initialize` does not itself walk the delegation, but `prepare_execution` (`hooks/default_hook.rs:30-128`) calls `validate_type_4_tx → eip7702_set_access_code` (line 559 → `vm.rs:287+`) which applies authorizations, then `set_bytecode_and_code_address` (line 125 → `default_hook.rs:669-704`) which calls `eip7702_get_code` (`utils.rs:249-278`). At `utils.rs:269`, `accrued_substate.add_accessed_address(auth_address)` warms the post-authorization delegation target before EVM execution. Cross-checked:
   - geth: `state_transition.go:504` `ParseDelegation(GetCode(*msg.To))` + `AddAddressToAccessList` after `applyAuthorization`
   - erigon: `verifyAuthorizations` (`txn_executor.go:720-816`) SetCode's authority; subsequent `Prepare` (line 583) reads `GetDelegatedDesignation(dst)` (`intra_block_state.go:2219-2227`) on the post-auth state
   - nethermind: `ProcessDelegations` (`TransactionProcessor.cs:217,312-339`) applies delegations; `BuildExecutionEnvironment` (line 649) calls `GetCachedCodeInfo` which returns `delegationAddress`, then `accessTracker.WarmUp(delegationAddress)` at line 670
   - besu: `CodeDelegationProcessor.process` (`MainnetTransactionProcessor.java:278-286`) applies delegations and fills `accessedDelegatorAddresses` into `eip2930WarmAddressList`; `processCodeFromAccount → delegationTargetCode` (line 743-754) additionally warms `tx.to`'s delegation target before frame build
   - All 5 non-revm clients converge on *post-authorization* warming.
2. **ethrex fork-keyed precompile range** — **RESOLVED, no fork.** `crates/vm/levm/src/precompiles.rs:27-29` defines `SIZE_PRECOMPILES_PRE_CANCUN=9`, `SIZE_PRECOMPILES_CANCUN=10`, `SIZE_PRECOMPILES_PRAGUE=17`. The `1..=17` range covers 0x01 (ecrecover) through 0x11 (BLS12_PAIRING_CHECK), matching the EIP-2537 Prague set; the `1..=10` pre-Prague Cancun range matches kzg_point_eval at 0x0a. Osaka adds P256 at 0x100 via an explicit extra `insert` (`vm.rs:797`).
3. **reth/revm prewarm parity** — **RESOLVED (2026-04-20), no fork.** External fetch of revm at commit `36319796` (matching reth's pinned `revm=36.0.0`/`revm-interpreter=34.0.0` in `reth/Cargo.toml:435-442`) confirmed the prewarm surface at `revm-handler/src/pre_execution.rs:17-64` `load_accounts`:
   - Precompiles: `journal.warm_precompiles(precompiles.warm_addresses().collect())` at line 37, re-seeded on every `precompiles_changed || empty_warmed_precompiles` (spec bumps).
   - Coinbase: `context.journal_mut().warm_coinbase_account(coinbase)` at line 45 gated on `spec.is_enabled_in(SpecId::SHANGHAI)` — matches EIP-3651.
   - Access list: lines 49-61 iterate non-Legacy `tx.access_list()` entries and call `journal.warm_access_list(map)` with per-address `HashSet<StorageKey>` aggregates.
   - Sender / tx.to / authorities / delegation target: NOT prewarmed by `load_accounts`. Instead handled via first-access `journal.load_account_with_code_mut(...)` during `validate_against_state_and_deduct_caller` (sender at `pre_execution.rs:173`), `apply_auth_list` (authorities at `pre_execution.rs:248`, `authority_acc.delegate(...)` at line 277 applies the delegation designation), and the main call frame's target load (tx.to warming). This is semantically equivalent to geth/besu/erigon/nethermind/ethrex explicit prewarm of the same set: the lazy-first-access in revm still charges WARM_READ on every subsequent access because the first load records it as accessed in the journal.
   - Critically, revm's `apply_auth_list` applies delegation designations to authority accounts **before** the call frame loads `tx.to`, so when tx.to's bytecode is resolved revm sees the post-authorization delegation target — matching the other 5 clients' post-auth-warming semantics established under candidate 1.

Net result: all six clients' EIP-2929/EIP-2930/EIP-3651/EIP-7702 prewarm scopes converge on the same accessed-address set by end of `load_accounts`/`Prepare`/`initialize`/`ProcessDelegations` + first-frame entry. No consensus fork candidate for item #53.
4. **nethermind pre-Berlin AL rejection path** — Already a D-class error-type divergence; non-forking. No change.
5. **besu `miningBeneficiary` vs `coinbase`** — Not fork-relevant on mainnet PoS (the proposer fee recipient IS the block coinbase post-merge). Noted for PoA-chain coverage; no further action.
6. **erigon per-entry overflow-safe `SafeMul`** — Not reachable under block gas limits; noted only.

Net result: items (1), (2), and (3) all closed — (1) and (2) as false alarms, (3) via external revm fetch (commit 36319796) confirming prewarm parity with the other 5 clients. Item #53 is fully audited.

## Erigon re-audit note

**#53 Access list gas (EIP-2929/2930)** — `execution/protocol/mdgas/intrinsic_gas.go` iterates access list and charges `AccessListAddressCost = 2400` per address + `AccessListStorageKeyCost = 1900` per slot without dedup (spec: per-entry, not per-unique). Matches all 5 other clients.
