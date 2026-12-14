---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [157, 160, 164, 173, 192]
eips: [EIP-2780, EIP-7928, EIP-7981, EIP-8037, EIP-8038]
splits: [geth]
# main_md_summary: EIP-8038/EIP-2780 Amsterdam gas constants and cold SSTORE BAL gate are 6-of-6 convergent; geth splits 1-of-6 on EIP-7702 authority new-account state gas (`Empty` vs `Exist`), charging +183,600 state gas on a pre-existing EIP-161-empty authority leaf
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 207: EIP-8038 Amsterdam gas schedule constants and cold SSTORE gas-before-read BAL gate

## Summary

Across all six Ethereum execution clients at the 2026-12-13 Amsterdam pins, every frozen EIP-8038, EIP-2780, EIP-8037, and EIP-7981 gas constant on live consensus paths — including `TX_BASE_COST` (12,000), `TX_VALUE_COST` (6,000; 0 on `CREATE` txs and self-transfers; `TRANSFER_LOG_COST` fully removed), `ACCOUNT_WRITE` (9,000), `COLD_ACCOUNT_ACCESS` (3,000), `COLD_STORAGE_ACCESS` (2,100), `WARM_ACCESS` (100), `EXTCODESIZE`/`EXTCODECOPY` warm/cold (+100 extra `WARM_ACCESS` -> 200 / 3,100) vs `BALANCE`/`EXTCODEHASH` (100 / 3,000), `STORAGE_WRITE` (10,000), `CREATE_ACCESS` (12,000), `CALL_VALUE` (11,300), `STORAGE_CLEAR_REFUND` (11,616), `ACCESS_LIST_ADDRESS_COST` (2,900 + 1,280 EIP-7981 = 4,180), `ACCESS_LIST_STORAGE_KEY_COST` (2,000 + 2,048 EIP-7981 = 4,048), `EXECUTION_PER_AUTH_BASE_COST` (7,816 intrinsic; 0 state), and the EIP-7623/7976 floor anchor — is **6-of-6 source-text convergent**, with no devnet-7 vs devnet-8 constant drift on live execution paths.

Similarly, the cold `SSTORE` gas-before-read EIP-7928 Block Access List (BAL) gate (`EIPs#11854` / `eip-7928.md:158,174-176`) is **6-of-6 convergent**: all six clients verify both `gas_left > 2,300` (`GAS_CALL_STIPEND`) and `gas_left >= access_cost` (`2,100` cold / `100` warm) before reading the storage slot or recording any BAL `storage_reads` entry. Because frozen `eip-8038.md:46` keeps `COLD_STORAGE_ACCESS = 2,100 <= 2,300`, the `(2,300, COLD_STORAGE_ACCESS)` window is empty on canonical Amsterdam, while the pre-read check cleanly excludes slots on `<= 2,300` OOG and records `storage_reads` (without `storage_changes`) when `SSTORE` passes the gate (`> 2,300`) and subsequently halts OOG on `STORAGE_WRITE` (10,000) or `GAS_STORAGE_SET` (97,920).

One **1-of-6 `synthetic-state` divergence** was found in the EIP-2780 runtime EIP-7702 authorization new-account state-gas check (`STATE_BYTES_PER_NEW_ACCOUNT * CPSB = 183,600`): `besu`, `erigon`, `evm2`/`reth`, `ethrex`, and `nethermind` check trie existence (`Exist` / `AccountExists` / `isPresent`), whereas `geth` (`vendor/go-ethereum/core/state_transition.go:1221`) checks EIP-161 emptiness (`st.state.Empty(authority)`). Against a synthetic pre-state containing an explicit EIP-161-empty trie leaf (`balance=0, nonce=0, code=""`) as an EIP-7702 authority, `geth` charges an extra `183,600` state gas (halting with runtime OOG at tight gas limits and diverging `gasUsed`, `state_gas`, coinbase fee, and state root even with ample gas).

## Question

At the frozen 2026-12-13 Amsterdam EL specifications (`eip-8038.md`, `eip-2780.md`, `eip-8037.md`, `eip-7928.md`, `eip-7981.md`):

1. Do all six clients implement identical values and charging rules for every Amsterdam gas schedule constant — including EIP-2780 transaction decomposition, EIP-8038 account/storage access and write constants, `EXTCODESIZE`/`EXTCODECOPY` warm/cold asymmetry, `STORAGE_CLEAR_REFUND`, EIP-2930 + EIP-7981 access-list costs, EIP-7702 intrinsic (`EXECUTION_PER_AUTH_BASE_COST`) and runtime charges, and the EIP-7623/7976 floor anchor — without devnet-7/devnet-8 drift?
2. Do all six clients enforce the cold `SSTORE` gas-before-read BAL gate (`eip-7928.md:174-176`) so that an unaffordable cold `SSTORE` halts OOG without leaking the slot into the EIP-7928 Block Access List?

## Hypotheses

- **H1 (Devnet-7 / Devnet-8 constant drift):** Rapid repricing between devnet-7 and frozen devnet-8 (`COLD_STORAGE_ACCESS` 3,000 -> 2,100; `ACCESS_LIST_STORAGE_KEY_COST` 2,900 -> 2,000; `ACCOUNT_WRITE` 8,000 -> 9,000; `TX_VALUE_COST` dropped from `CREATE` txs; `TRANSFER_LOG_COST` folded and removed; `EXECUTION_PER_AUTH_BASE_COST` 7,500 / 16,816 -> 7,816; `STORAGE_CLEAR_REFUND` -> 11,616) may have left a stale constant in one client's gas table, intrinsic calculator, or secondary execution engine (e.g., Besu v2, Ethrex TCO, evm2 JIT).
- **H2 (`EXTCODESIZE` / `EXTCODECOPY` warm/cold asymmetry):** Under `eip-8038.md:107-116`, `EXTCODESIZE` and `EXTCODECOPY` charge an extra `WARM_ACCESS` (100) for loading bytecode (200 warm / 3,100 cold) while `BALANCE` and `EXTCODEHASH` charge 100 warm / 3,000 cold. A client could omit the +100 surcharge on either the warm or cold path or in an alternate interpreter.
- **H3 (Cold `SSTORE` BAL leak on pre-read OOG):** Per `eip-7928.md:176`, *"Before this read, the frame MUST cover the storage slot's `access_cost` and MUST also satisfy the `GAS_CALL_STIPEND` sentry (`gas_left > GAS_CALL_STIPEND`)... If `SSTORE` fails this check, the storage slot MUST NOT appear in `storage_reads` or `storage_changes`."* A client that reads current/original storage before checking affordability (or warms into the BAL directly) would diverge on `block_access_list_hash`.
- **H4 (EIP-2780 runtime authority existence predicate):** Under `eip-2780.md:102`, *"if the authority account does not already exist, charge `STATE_BYTES_PER_NEW_ACCOUNT × CPSB` in state gas for the new account leaf."* Because `eip-8037.md:140` describes existence via EIP-161 non-emptiness while EELS uses `account_exists` (trie-leaf presence), clients may split between `Empty` and `Exist` on a synthetic pre-existing empty authority leaf.

## Findings

Canonical normative anchors read directly from `vendor/EIPs/EIPS/`:

- `vendor/EIPs/EIPS/eip-8038.md:45-53`: `COLD_ACCOUNT_ACCESS = 3,000`, `COLD_STORAGE_ACCESS = 2,100`, `WARM_ACCESS = 100`, `ACCOUNT_WRITE = 9,000`, `STORAGE_WRITE = 10,000`, `CREATE_ACCESS = 12,000`, `STORAGE_CLEAR_REFUND = 11,616`, `ACCESS_LIST_STORAGE_KEY_COST = 2,000`, `ACCESS_LIST_ADDRESS_COST = 2,900`; `eip-8038.md:71-73` makes `COLD_STORAGE_ACCESS` the total cold access cost on `SSTORE` (not `COLD + WARM`); `CALL_VALUE = 11,300` (`ACCOUNT_WRITE + CALL_STIPEND`); `EXTCODESIZE`/`EXTCODECOPY` add one `WARM_ACCESS` (100) for code load.
- `vendor/EIPs/EIPS/eip-2780.md:100-118,124-143`: `TX_BASE_COST = 12,000`, `TX_VALUE_COST = 6,000` (omitted on self-transfers and contract creations; `TRANSFER_LOG_COST` folded into `TX_VALUE_COST`), `CREATE_ACCESS = 12,000`, `EXECUTION_PER_AUTH_BASE_COST = 7,816` intrinsic (0 state), runtime per-authority charges (`183,600` state if non-existent, `9,000` `ACCOUNT_WRITE` on first write exempting `tx.sender`, prior written auths, and value-bearing `tx.to`, and `35,190` state for net-new delegation bytes), and EIP-7623/7976 floor base replaced by the EIP-2780 decomposed base.
- `vendor/EIPs/EIPS/eip-7928.md:158,174-176`: `SSTORE` requires `access_cost` and `gas_left > GAS_CALL_STIPEND` before the implicit storage read, excluding the slot from `storage_reads` and `storage_changes` on failure.

### geth

- **Constants & intrinsic/floor gas (`vendor/go-ethereum/params/protocol_params.go:107-125,225-228`, `core/state_transition.go:75-245`):**
  All frozen constants match spec verbatim: `ExecutionPerAuthBaseCost = 7816` (`:107`), `TxBaseCost2780 = 12000` (`:110`), `TxValueCost2780 = 6000` (`:111`), `ColdAccountAccessAmsterdam = 3000` (`:114`), `WarmAccountAccessAmsterdam = 100` (`:115`), `AccountWriteAmsterdam = 9000` (`:116`), `CallValueTransferAmsterdam = 11300` (`:117`), `ColdStorageAccessAmsterdam = 2100` (`:118`), `WarmStorageAccessAmsterdam = 100` (`:119`), `StorageWriteAmsterdam = 10000` (`:120`), `StorageClearRefundAmsterdam = 11616` (`:121`), `CreateAccessAmsterdam = 12000` (`:122`), `TxAccessListAddressGasAmsterdam = 2900` (`:123`), `TxAccessListStorageKeyGasAmsterdam = 2000` (`:124`), `AccountCreationSize * CostPerStateByte = 120 * 1530 = 183600`, `StorageCreationSize * CostPerStateByte = 64 * 1530 = 97920`, `AuthorizationCreationSize * CostPerStateByte = 23 * 1530 = 35190` (`:225-228`). `IntrinsicGas` adds EIP-7981 surcharges (`20 * 64 = 1280` per address -> `4180`; `32 * 64 = 2048` per key -> `4048`), omits `TxValueCost2780` on `CREATE` and self-transfers, and `FloorDataGas` anchors on the EIP-2780 decomposed base.
- **Opcodes (`vendor/go-ethereum/core/vm/eips.go:385-412`, `operations_acl.go:171,218,240-310`):**
  `EXTCODESIZE` and `EXTCODECOPY` charge `WarmAccountAccessAmsterdam` (100) constant gas + dynamic `WarmAccountAccessAmsterdam` (100) / `ColdAccountAccessAmsterdam` (3,000) -> **200 warm / 3,100 cold**; `BALANCE` and `EXTCODEHASH` charge **100 warm / 3,000 cold**; `CALL`/`CALLCODE` charge `CallValueTransferAmsterdam` (11,300); `CREATE`/`CREATE2` charge `CreateAccessAmsterdam` (12,000).
- **Cold `SSTORE` BAL gate (`vendor/go-ethereum/core/vm/gas_table.go:680-725`):**
  `gasSStore8037And8038` checks `contract.Gas.ExecutionGas <= params.SstoreSentryGasEIP2200` (`:685`), looks up warmth via `SlotInAccessList` (`:695`), sets `access = 2100` if cold (`:697`), checks `if contract.Gas.ExecutionGas < access` (`:700-702`) **before** `AddSlotToAccessList` (`:704`) and **before** `GetStateAndCommittedState` (`:709`, which emits `stateAccessList.StorageRead` at `core/state/state_object.go:184-188`).
- **Divergence — EIP-7702 authority `Empty()` vs `Exist()` (`vendor/go-ethereum/core/state_transition.go:1184-1232`):**
  Pre-Amsterdam (`:1185`) checks `if st.state.Exist(authority)`. Under Amsterdam (`:1221`), however:
  ```go
  // Durable state growth of the new account
  if st.state.Empty(authority) {
      cost.StateGas += params.AccountCreationSize * st.evm.Context.CostPerStateByte
  }
  ```
  In `core/state/statedb.go:325-334`, `Exist` returns `s.getStateObject(addr) != nil`, whereas `Empty` returns `so == nil || so.empty()`. On a synthetic pre-state with an explicit EIP-161-empty trie leaf (`balance=0, nonce=0, code=""`), `Exist` is `true` while `Empty` is `true`, causing `geth` alone to charge `+183,600` state gas. (For `tx.to` at `:1034` and `executeCreate` at `:863`, `st.state.Empty` matches all five peers.)

### besu

- **Constants & intrinsic/floor gas (`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/gascalculator/AmsterdamGasCalculator.java:52-135,230-335`):**
  `TX_BASE = 12_000L` (`:113`), `TX_VALUE_COST = 6_000L` (`:125`, omitted on self-transfers and creates), `COLD_ACCOUNT_ACCESS = 3_000L` (`:68`), `COLD_STORAGE_ACCESS = 2_100L` (`:71`), `ACCOUNT_WRITE = 9_000L` (`:74`), `ACCESS_LIST_ADDRESS_COST = 2_900L` + `ACCESS_LIST_ADDRESS_FLOOR_COST = 1_280L` = `4_180L` (`:60,80`), `ACCESS_LIST_STORAGE_KEY_COST = 2_000L` + `ACCESS_LIST_STORAGE_KEY_FLOOR_COST = 2_048L` = `4_048L` (`:62,83`), `STORAGE_WRITE = 10_000L` (`:91`), `STORAGE_CLEAR_REFUND = (10_000 + 2_100) * 4800 / 5000 = 11_616L` (`:94-95`), `CREATE_ACCESS = 12_000L` (`:102`), `CALL_VALUE = ACCOUNT_WRITE + 2_300 = 11_300L`, `EXECUTION_PER_AUTH_BASE_COST = 101*16 + 3000 + 3000 + 200 = 7_816L` (`:133-134`).
  *Dead-code hygiene note (non-consensus):* `Eip8037StateGasCostCalculator.java:35,41` retains unused draft constants `STORAGE_SET_EXECUTION_GAS = 2_900L` and `AUTH_BASE_EXECUTION_GAS = 7_500L` that are unreachable on live paths.
- **Opcodes (both v1 and v2 interpreters):**
  `AmsterdamGasCalculator.java:316,325` adds `+100` (`WARM_STORAGE_READ_COST`) to `extCodeSizeOperationGasCost` and `extCodeCopyOperationGasCost`, giving **200 warm / 3,100 cold** on both v1 (`ExtCodeSizeOperation.java`, `ExtCodeCopyOperation.java`) and v2 (`ExtCodeSizeOperationV2.java`, `ExtCodeCopyOperationV2.java`), while `BALANCE`/`EXTCODEHASH` charge **100 warm / 3,000 cold**.
- **Cold `SSTORE` BAL gate (`SStoreOperation.java:90-108`, `SStoreOperationV2.java:84-106`):**
  Both v1 and v2 check `remainingGas <= minimumGasRemaining` (2,300), compute `accessCost = getWarmStorageReadCost() + (slotIsWarm ? 0L : getSStoreColdAccessGasCost())` (`100 + 2000 = 2100` cold, `100` warm), and return `INSUFFICIENT_GAS` if `remainingGas < accessCost` **before** calling `getStorageValue(...)` (`AbstractOperation.java:173-181` / `AbstractOperationV2.java:215-223`), which is where the slot is recorded into the EIP-7928 BAL (`accessList.addSlotAccessForAccount`).
- **EIP-7702 authority existence (`vendor/besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/CodeDelegationProcessor.java:124-135,161-163`):**
  Uses `maybeExistingAccount = Optional.ofNullable(worldUpdater.get(authorizer))` and `authorityAlreadyExists = maybeExistingAccount.isPresent()` (trie existence, returning `true` for a pre-existing empty account via `AbstractWorldUpdater.get`, charging 0 state gas), while `TopLevelTransactionSupport.java:129` uses `recipient == null || recipient.isEmpty()` for `tx.to`.

### erigon

- **Constants & intrinsic/floor gas (`vendor/erigon/execution/protocol/params/protocol.go:226-261`, `execution/protocol/mdgas/intrinsic_gas.go:100-340`):**
  `ColdAccountAccessCostEIP8038 = 3000` (`:241`), `ColdStorageAccessCostEIP8038 = 2100` (`:242`), `AccountWriteCostEIP8038 = 9000` (`:243`), `StorageWriteCostEIP8038 = 10000` (`:244`), `CallValueTransferGasEIP8038 = 11300` (`:245`), `CreateAccessEIP8038 = 12000` (`:246`), `SstoreClearsScheduleRefundEIP8038 = 11616` (`:247`), `TxAccessListAddressGasEIP8038 = 2900` (`:248`), `TxAccessListStorageKeyGasEIP8038 = 2000` (`:249`), `ExtCodeWarmAccessGasEIP8038 = 200` (`:250`), `ExecutionPerAuthBaseCostEIP8038 = 7816` (`:252`), `TxBaseEIP2780 = 12_000` (`:258`), `TxValueCostEIP2780 = 6_000` (`:259`), `StateGasNewAccount = 183_600` (`:233`), `StateGasPerStorageSet = 97_920` (`:234`), `StateGasAuthBase = 35_190` (`:235`). `intrinsic_gas.go` applies EIP-7981 access-list data costs (`+1280` / `+2048`), omits `TxValueCostEIP2780` on creates/self-transfers, and anchors `FloorDataGas` on the EIP-2780 base.
  *Dead-code hygiene note:* `protocol.go:254` defines unused `PerAuthExecutionCostEIP8038 = 16816`; the live path uses `ExecutionPerAuthBaseCostEIP8038 = 7816`.
- **Opcodes (`vendor/erigon/execution/vm/eips.go:320-383`, `jump_table.go:126-127`):**
  `enable8038` overwrites `enable8037`'s `CREATE`/`CREATE2` constant gas from 9,000 to `CreateAccessEIP8038` (12,000), sets `EXTCODESIZE` and `EXTCODECOPY` constant gas to `ExtCodeWarmAccessGasEIP8038` (200) with cold dynamic delta `ColdAccountAccessCostEIP8038 - WarmStorageReadCostEIP2929 = 2900` -> **200 warm / 3,100 cold**, while `BALANCE`/`EXTCODEHASH` pay **100 warm / 3,000 cold**.
- **Cold `SSTORE` BAL gate (`vendor/erigon/execution/vm/operations_acl.go:87-148`):**
  Checks `scopeGas.Execution <= params.SstoreSentryGasEIP2200` (`:87`), resolves warmth via `SlotKnownWarm` / `SlotInAccessList` (`:117-120`), sets `access = 2100` if cold (`:123`), checks `if scopeGas.Execution < access { return ..., ErrOutOfGas }` (`:125-127`) **before** `AddSlotToAccessList` (`:129`) and **before** `ts.GetState` (`:138`) / `GetCommittedState` (`:148`, which emit BAL storage reads in `execution/state/transaction_state.go:983-1008`).
- **EIP-7702 authority existence (`vendor/erigon/execution/protocol/txn_executor.go:800-807`):**
  Calls `exists, err := st.state.Exist(authority)` and charges `params.StateGasNewAccount` only `if !exists` (trie existence), while `runtime_gas.go:69,112` uses `ts.Empty(destination)` for `tx.to` and create target.

### evm2

(`vendor/reth` delegates all consensus EVM and intrinsic gas constants directly to `vendor/evm2`; `grep` across `vendor/reth/crates/{ethereum,evm,consensus}` confirms zero hardcoded consensus overrides.)

- **Constants & intrinsic/floor gas (`vendor/evm2/crates/evm2/src/interpreter/gas.rs:1-260`, `version/gas_params.rs:580-625`, `ethereum/mod.rs:897-972`):**
  Amsterdam `gas_params` verifies verbatim at `gas_params.rs:600-624`: `TxBaseStipend = 12_000`, `TxValueCost = 6_000` (omitted on creates and self-transfers at `ethereum/mod.rs:962-970`), `Create = 12_000`, `WarmStorageReadCost = 100`, `ColdStorageCost = 2_000` (added to `SstoreStatic = 100` -> 2,100 total), `cold_account_additional_cost = 2_900` (+ 100 -> 3,000 total), `TransferValueCost = 11_300`, `SstoreSetWithoutLoadCost = 10_000`, `SstoreClearingSlotRefund = 11_616`, `TxEip7702PerEmptyAccountCost = 7_816`, `SstoreSetState = 64 * 1530 = 97_920`, `TxEip7702PerAuthState = 23 * 1530 = 35_190`, `new_account_state_gas = 120 * 1530 = 183_600`, `TxAccessListAddressCost = 2900 + 1280 = 4_180`, `TxAccessListStorageKeyCost = 2000 + 2048 = 4_048`, and `intrinsic_and_floor_gas` anchors the floor on `eip2780_base`.
- **Opcodes (`vendor/evm2/crates/evm2/src/version/mod.rs:854-855`, `interpreter/instructions/env.rs`):**
  Amsterdam sets `EXTCODESIZE` and `EXTCODECOPY` static gas to `2 * WARM_STORAGE_READ_COST = 200` (+ 2,900 cold -> **200 warm / 3,100 cold**), while `BALANCE`/`EXTCODEHASH` stay at 100 static (+ 2,900 cold -> **100 warm / 3,000 cold**).
- **Cold `SSTORE` BAL gate (both interpreter & JIT — `interpreter/instructions/host.rs:62-80`, `crates/jit/builtins/src/lib.rs:454-467`, `evm/state/storage.rs:197-229`):**
  Both paths check `gas.remaining() <= CallStipend (2300)`, deduct `SstoreStatic (100)`, compute `skip_cold_load = EIP2929 && gas.remaining() < ColdStorageCost (2000)`, and pass `skip_cold_load` into `host.sstore(...)` -> `into_slot_inner(...)`, which returns `Err(LoadError::ColdLoadSkipped)` (`InstrStop::OutOfGas`) **before** `read_unloaded_slot` or inserting the slot into the overlay/BAL.
- **EIP-7702 authority existence (`vendor/evm2/crates/evm2/src/ethereum/eip7702.rs:274,372`, `evm/state/account.rs:398`):**
  Computes `let existed = account.exists() || account.is_touched();` where `exists()` checks `self.tracked.present.is_some()` (trie existence, returning `true` for a pre-existing empty account), while `ethereum/mod.rs:590` uses `account.get().is_none_or(AccountInfo::is_empty)` for `tx.to`.

### ethrex

- **Constants & intrinsic/floor gas (`vendor/ethrex/crates/vm/levm/src/gas_cost.rs:195-295,880-925`, `utils.rs:1220-1580`):**
  Live Amsterdam constants match spec verbatim: `TX_BASE_COST_AMSTERDAM = 12_000`, `TX_VALUE_COST_AMSTERDAM = 6_000` (0 on creates/self-transfers), `ACCOUNT_WRITE_AMSTERDAM = 9_000`, `COLD_ACCOUNT_ACCESS_AMSTERDAM = 3_000`, `COLD_STORAGE_ACCESS_AMSTERDAM = 2_100`, `WARM_STORAGE_READ_COST = 100`, `STORAGE_WRITE_AMSTERDAM = 10_000`, `CREATE_ACCESS_AMSTERDAM = 12_000`, `CALL_VALUE_AMSTERDAM = 11_300`, `STORAGE_CLEAR_REFUND_AMSTERDAM = 11_616`, `ACCESS_LIST_ADDRESS_COST_AMSTERDAM = 2_900` (+ 1,280 EIP-7981 = 4,180), `ACCESS_LIST_STORAGE_KEY_COST_AMSTERDAM = 2_000` (+ 2,048 EIP-7981 = 4,048), `EXECUTION_PER_AUTH_BASE_COST = 7_816`.
  *Stale-comment hygiene note:* `gas_cost.rs:273,291,784` carry outdated comments mentioning draft values `3000`/`2900`/`8000`; actual constant definitions at `:215,221,224` are the frozen `2100`/`2000`/`9000`.
- **Opcodes (both standard & TCO dispatch — `gas_cost.rs:883-888,916-920`, `tco_dispatch.rs:1880-1881,5015`):**
  `extcodesize` and `extcodecopy` add `+100` under `>= Fork::Amsterdam` -> **200 warm / 3,100 cold** in both dispatchers; `BALANCE`/`EXTCODEHASH` pay **100 warm / 3,000 cold**.
- **Cold `SSTORE` BAL gate (`opcode_handlers/stack_memory_storage_flow.rs:367-387`, `tco_dispatch.rs:4409`):**
  The TCO `SSTORE` fast path is explicitly guarded to `< Fork::Amsterdam` (`tco_dispatch.rs:4409`), so Amsterdam always executes `OpSStoreHandler`. Lines `:375-386` peek warmth via read-only `vm.is_storage_slot_accessed(&to, &key)` (no DB read, no BAL recording), compute `access_cost` (`2100` cold / `100` warm), and call `vm.current_call_frame.check_gas(access_cost.max(sstore_stipend_floor))?` (`max(access_cost, 2301)`) **before** reading storage or recording BAL reads.
- **EIP-7702 authority existence (`vendor/ethrex/crates/vm/levm/src/utils.rs:982,1020-1027`):**
  Explicitly documents and enforces trie existence: `// Uses exists (EELS account_exists), NOT !is_empty()` -> `if !authority_exists && self.increase_state_gas(self.state_gas_new_account).is_err()`, while `hooks/default_hook.rs:198,207` uses `.is_empty()` for `created_addr` and `tx.to`.

### nethermind

- **Constants & intrinsic/floor gas (`vendor/nethermind/src/Nethermind/Nethermind.Core/Eip8038Constants.cs:15-29`, `GasCostOf.cs`, `RefundOf.cs:16`, `Nethermind.Specs/Forks/25_Amsterdam.cs`, `Nethermind.Evm/IntrinsicGasCalculator.cs:1-168`):**
  `ColdAccountAccess = 3000` (`:15`), `WarmAccess = 100` (`:16`), `ColdStorageAccess = 2100` (`:17`), `AccountWrite = 9000` (`:18`), `StorageWrite = 10000` (`:19`), `CallValue = 11300` (`:22`), `CreateAccess = 12000` (`:23`), `AccessListAddressCost = 2900` (`:24`, + 1,280 EIP-7981 in `IntrinsicGasCalculator.cs`), `AccessListStorageKeyCost = 2000` (`:25`, + 2,048 EIP-7981), `PerAuthBaseExecution = 7816` (`:26`), `GasCostOf.TransactionEip2780 = 12000`, `TxValueCost = 6000` (omitted on creates/self-transfers), `RefundOf.StorageClearEip8038 = 11616`, and floor gas anchored on the EIP-2780 decomposed base.
- **Opcodes (`Nethermind.Evm/Instructions/EvmInstructions.CodeCopy.cs:274,369`, `Environment.cs`):**
  `EXTCODESIZE` (`:274`) and `EXTCODECOPY` (`:369`) charge an extra `WarmAccess` (100) under `Eip8038` -> **200 warm / 3,100 cold**; `BALANCE`/`EXTCODEHASH` charge **100 warm / 3,000 cold**.
- **Cold `SSTORE` BAL gate (`Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:578-611`, `GasPolicy/EthereumGasPolicy.cs:398-416`):**
  Checks `GetRemainingGas(in gas) <= GasCostOf.CallStipend` (`:578`), then calls `TryConsumeStorageAccessGas<Eip2929, Eip8038>` (`:599`, warming only in-memory `StackAccessTracker` and deducting `2100` cold / `100` warm) and jumps `goto OutOfGas` **before** `vm.WorldState.Get(in storageCell, out currentValue)` (`:611`, where `TracedAccessWorldState.cs:143` records `AddStorageReadUnchecked` in the BAL).
- **EIP-7702 authority existence (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:901,907`):**
  Checks `bool accountExists = WorldState.AccountExists(authority)` and charges `GetNewAccountStateCost()` only `if (!accountExists ...)` (trie existence), while `:496,607` use `WorldState.IsDeadAccount(tx.To)` for `tx.to`.

## Cross-reference table

### 1. Frozen Amsterdam gas schedule constants (6-of-6 convergent on live paths)

| Parameter / Surface | Frozen Spec | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
| :--- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `TX_BASE_COST` (EIP-2780) | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 |
| `TX_VALUE_COST` (call / create / self) | 6,000 / 0 / 0 | 6,000 / 0 / 0 | 6,000 / 0 / 0 | 6,000 / 0 / 0 | 6,000 / 0 / 0 | 6,000 / 0 / 0 | 6,000 / 0 / 0 |
| `TRANSFER_LOG_COST` separate term | Removed | Removed | Removed | Removed | Removed | Removed | Removed |
| `ACCOUNT_WRITE` | 9,000 | 9,000 | 9,000 | 9,000 | 9,000 | 9,000 | 9,000 |
| `COLD_ACCOUNT_ACCESS` | 3,000 | 3,000 | 3,000 | 3,000 | 3,000 | 3,000 | 3,000 |
| `COLD_STORAGE_ACCESS` (total `SSTORE` cold access) | 2,100 | 2,100 | 2,100 | 2,100 | 2,100 | 2,100 | 2,100 |
| `WARM_ACCESS` (`BALANCE` / `EXTCODEHASH` / `SSTORE`) | 100 | 100 | 100 | 100 | 100 | 100 | 100 |
| `EXTCODESIZE` / `EXTCODECOPY` (warm / cold) | 200 / 3,100 | 200 / 3,100 | 200 / 3,100 | 200 / 3,100 | 200 / 3,100 | 200 / 3,100 | 200 / 3,100 |
| `STORAGE_WRITE` (charge & clean-restore refund) | 10,000 | 10,000 | 10,000 | 10,000 | 10,000 | 10,000 | 10,000 |
| `CREATE_ACCESS` (`CREATE`, `CREATE2`, create tx) | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 | 12,000 |
| `CALL_VALUE` (`CALL`, `CALLCODE`) | 11,300 | 11,300 | 11,300 | 11,300 | 11,300 | 11,300 | 11,300 |
| `STORAGE_CLEAR_REFUND` | 11,616 | 11,616 | 11,616 | 11,616 | 11,616 | 11,616 | 11,616 |
| `ACCESS_LIST_ADDRESS_COST` (access + EIP-7981) | 2,900 + 1,280 | 4,180 / 0s | 4,180 / 0s | 4,180 / 0s | 4,180 / 0s | 4,180 / 0s | 4,180 / 0s |
| `ACCESS_LIST_STORAGE_KEY_COST` (access + EIP-7981) | 2,000 + 2,048 | 4,048 / 0s | 4,048 / 0s | 4,048 / 0s | 4,048 / 0s | 4,048 / 0s | 4,048 / 0s |
| `EXECUTION_PER_AUTH_BASE_COST` (intrinsic) | 7,816 / 0s | 7,816 / 0s | 7,816 / 0s | 7,816 / 0s | 7,816 / 0s | 7,816 / 0s | 7,816 / 0s |
| Auth runtime state gas (new acct / net-new deleg) | 183,600 / 35,190 | 183,600 / 35,190 | 183,600 / 35,190 | 183,600 / 35,190 | 183,600 / 35,190 | 183,600 / 35,190 | 183,600 / 35,190 |
| `FloorDataGas` base anchor | EIP-2780 base | EIP-2780 base | EIP-2780 base | EIP-2780 base | EIP-2780 base | EIP-2780 base | EIP-2780 base |

### 2. Cold `SSTORE` BAL gate & EIP-7702 authority existence check

| Surface | Spec | geth | besu | erigon | evm2 / reth | ethrex | nethermind |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| Cold `SSTORE` gas-before-read BAL gate (`EIPs#11854`) | Gate `gas > 2300 && gas >= access` pre-read | `gas_table.go:685,700` (excl. from BAL) | `SStoreOperation{,V2}:90,103` (excl.) | `operations_acl.go:87,125` (excl.) | `host.rs:62,74` & JIT `lib.rs:454` (excl.) | `stack_memory_storage_flow.rs:385` (excl.) | `EvmInstructions.Storage.cs:578,599` (excl.) |
| EIP-7702 authority new-account state-gas predicate | `account_exists` (EELS) / non-existent (`eip-2780.md:102`) | **`Empty(authority)`** (`state_transition.go:1221`) — **SPLITS** | `maybeExistingAccount.isPresent()` (`CodeDelegationProcessor.java:134`) | `Exist(authority)` (`txn_executor.go:800`) | `exists() \|\| is_touched()` (`eip7702.rs:274`) | `authority_account.exists` (`utils.rs:982,1023`) | `AccountExists(authority)` (`TransactionProcessor.cs:901`) |

## Empirical tests

### Probe execution (`items/207/probe/check_eip8038_constants_sstore.go`)

Executed against `vendor/go-ethereum` via:

```sh
cd vendor/go-ethereum && go run ../../items/207/probe/check_eip8038_constants_sstore.go
```

Verbatim output:

```text
=== Surface 1: Amsterdam EIP-8038 / EIP-2780 / EIP-8037 constants ===
  PASS  TxBaseCost2780 (got=12000 want=12000)
  PASS  TxValueCost2780 (got=6000 want=6000)
  PASS  AccountWriteAmsterdam (got=9000 want=9000)
  PASS  ColdAccountAccessAmsterdam (got=3000 want=3000)
  PASS  ColdStorageAccessAmsterdam (got=2100 want=2100)
  PASS  WarmAccountAccessAmsterdam (got=100 want=100)
  PASS  WarmStorageAccessAmsterdam (got=100 want=100)
  PASS  StorageWriteAmsterdam (got=10000 want=10000)
  PASS  CreateAccessAmsterdam (got=12000 want=12000)
  PASS  CallValueTransferAmsterdam (got=11300 want=11300)
  PASS  CallStipend (got=2300 want=2300)
  PASS  SstoreSentryGasEIP2200 (got=2300 want=2300)
  PASS  StorageClearRefundAmsterdam (got=11616 want=11616)
  PASS  TxAccessListAddressGasAmsterdam (got=2900 want=2900)
  PASS  TxAccessListStorageKeyGasAmsterdam (got=2000 want=2000)
  PASS  ExecutionPerAuthBaseCost (got=7816 want=7816)
  PASS  AccountCreationStateGas (120*1530) (got=183600 want=183600)
  PASS  StorageCreationStateGas (64*1530) (got=97920 want=97920)
  PASS  AuthCreationStateGas (23*1530) (got=35190 want=35190)

=== Surface 2: Amsterdam IntrinsicGas & FloorDataGas decomposition ===
  PASS  self-transfer intrinsic=12000 floor=12000 (intrinsic=12000 floor=12000)
  PASS  zero-value call intrinsic=15000 floor=15000 (intrinsic=15000 floor=15000)
  PASS  value call intrinsic=21000 floor=21000 (intrinsic=21000 floor=21000)
  PASS  CREATE tx value=0 vs value>0 both intrinsic=24000 floor=24000 (val0=24000 val1=24000 floor=24000)
  PASS  access-list + EIP-7981 data surcharge intrinsic=23228 floor=18328 (intrinsic=23228 floor=18328)
  PASS  EIP-7702 1-auth intrinsic=22816 floor=15000 (intrinsic=22816 floor=15000)

=== Surface 3: Live Amsterdam EVM opcode gas metering ===
  PASS  EXTCODESIZE cold=3100 warm=200 (costs=[3100 200] err=<nil>)
  PASS  EXTCODECOPY(len=0) cold=3100 warm=200 (costs=[3100 200] err=<nil>)
  PASS  BALANCE cold=3000 warm=100 (costs=[3000 100] err=<nil>)
  PASS  EXTCODEHASH cold=3000 warm=100 (costs=[3000 100] err=<nil>)
  PASS  SSTORE cold noop=2100, create=12100+97920s, clear=12100 refund=11616 (opCosts=[2100 12100 12100] usedGas=127622 impliedRefund=11616)
  PASS  CALL value=1 to cold existing EOA opCost=14300 (3000+11300) (costs=[14300] usedGas=27018)
  PASS  CREATE empty initcode exec=12000 state=183600 totalUsedGas=210608 (opCost=[12000] usedGas=210608)

=== Surface 4: Cold SSTORE gas-before-read EIP-7928 BAL gate ===
  PASS  cold SSTORE at gas_left=2300 -> OOG, excluded from BAL reads & writes (entryGas=2300 success=false inReads=false inWrites=false)
  PASS  cold SSTORE at gas_left=2301 -> passes gate, in BAL StorageReads, OOG on write (entryGas=2301 success=false inReads=true inWrites=false)
  PASS  cold SSTORE at gas_left=20000 -> passes exec, OOG on state spill, in BAL StorageReads (entryGas=20000 success=false inReads=true inWrites=false)
  PASS  cold SSTORE at gas_left=200000 -> succeeds, in BAL StorageWrites (not Reads) (entryGas=200000 success=true inReads=false inWrites=true)

=== Surface 5: Synthetic-state EIP-7702 authority Empty() vs Exist() split ===
  PASS  synthetic pre-state has Exist(auth)==true AND Empty(auth)==true (Exist=true Empty=true)
  PASS  geth at tight gas=67006 halts runtime OOG on Empty(auth) (5 peers succeed) (err=out of gas usedGas=67006 authCodeLen=0)
  PASS  geth at ample gas=500000 charges 250606 (+183600 state gas vs 67006 in 5 peers) (err=<nil> usedGas=250606 delta=183600 authCodeLen=23)

SUMMARY: 39 checks, 0 failures
```

### Executable F-vectors

#### F1: EIP-7702 authority on pre-existing EIP-161-empty account (`Empty` vs `Exist` split)

- **Pre-state:** Amsterdam fork active (`baseFee = 1 gwei` or `0`, `costPerStateByte = 1,530`). Account `S` (`0x10..10`): balance `10 ETH`, nonce `0`. Account `R` (`0x70..70`): balance `1 wei`, nonce `0`. Account `A` (address of secp256k1 privkey `0x11..11`): **present in the state trie as an EIP-161-empty leaf** (`balance = 0`, `nonce = 0`, `codeHash = keccak256("")`, `storageRoot = emptyRoot`).
- **Trigger:** EIP-7702 Type-4 transaction from `S` to `R`, `value = 0`, `data = 0x`, `authorizationList = [SignSetCode(key_A, chainId, address=0x60..60, nonce=0)]`:
  - Subcase F1a: `gasLimit = 67,006` (`15,000` base+to + `7,816` auth intrinsic + `9,000` `ACCOUNT_WRITE` + `35,190` `AUTH_BASE` state).
  - Subcase F1b: `gasLimit = 500,000`.
- **Per-client expected outcome:**
  - `besu`, `erigon`, `reth` (`evm2`), `ethrex`, `nethermind`: `Exist(A) == true` -> 0 new-account state gas. F1a succeeds (`gasUsed = 67,006`, `A` gets delegation code `0xef0100 || 0x60..60` and `nonce = 1`). F1b succeeds with `gasUsed = 67,006` (`tx_state_gas = 35,190`).
  - `geth`: `st.state.Empty(A) == true` (`core/state_transition.go:1221`) -> charges `+183,600` new-account state gas. F1a halts with runtime OOG (`status = 0`, `gasUsed = 67,006`, delegation reverted, `A.nonce = 0`, `A.code = 0x`). F1b succeeds with `gasUsed = 250,606` (`tx_state_gas = 218,790`).
- **Divergence claim:** State root (F1a: `A` code/nonce; F1b: sender/coinbase balance when `gasPrice > 0`), receipts root (`status` in F1a; `cumulativeGasUsed` in F1b), block header `gasUsed` (F1b), and EIP-7928 `block_access_list_hash` (F1a: `A` nonce/code changes absent in `geth`).

#### F2: Cold `SSTORE` gas-before-read BAL gate at `2,300` vs `2,301` gas

- **Pre-state:** Amsterdam fork active. `S`: `10 ETH`. Caller `C`: bytecode forwarding `G` gas via `CALL(G, T, 0, 0, 0, 0, 0)` and returning success bit. Callee `T`: `0x600160425500` (`PUSH1 1; PUSH1 0x42; SSTORE; STOP`; `6` gas before `SSTORE`), slot `0x42 = 0`.
- **Trigger:** Two txs (`from = S`, `to = C`, `gasLimit = 1,000,000`):
  - F2a: `G = 2,306` (`SSTORE` entry `gas_left = 2,300`).
  - F2b: `G = 2,307` (`SSTORE` entry `gas_left = 2,301`).
- **Per-client expected outcome:** All six clients halt callee `T` with OOG in both F2a and F2b; in F2a, slot `0x42` is **excluded** from `BAL[T].storage_reads` and `BAL[T].storage_changes`; in F2b, slot `0x42` is **included** in `BAL[T].storage_reads` and excluded from `BAL[T].storage_changes`.
- **Divergence claim:** None expected (6-of-6 convergent on `block_access_list_hash`, state root, and receipts root; differential fuzzing target to confirm runtime equivalence across Besu v1/v2, evm2 interpreter/JIT, and Ethrex standard/TCO).

#### F3: Full Amsterdam constant regression vector (`EXTCODESIZE`/`EXTCODECOPY`/`SSTORE`/`CALL`/`CREATE`/access-list/floor)

- **Pre-state:** Amsterdam fork active. `S`: `10 ETH`. Contract `K` executing cold+warm `EXTCODESIZE`, `EXTCODECOPY(0)`, `BALANCE`, `EXTCODEHASH` against `P` (`code = 0x00`), cold `SSTORE` noop (`0->0`), create (`0->1`), clear (`1->0`), `CALL` with `1 wei` to cold EOA, and `CREATE` with empty initcode.
- **Trigger:** Sequence covering: (a) self-transfer (`val = 1`), (b) zero-val distinct call, (c) value distinct call, (d) create tx `val = 0` vs `val = 1`, (e) access-list tx (1 addr, 1 key) at exact `gasLimit = 23,228` and floor boundary, (f) call to `K` (`gasLimit = 1,000,000`).
- **Per-client expected outcome:** All six clients produce identical `gasUsed`, refund (`11,616`), state-gas usage (`97,920` for slot + `183,600` for `CREATE`), and post-state/receipts/BAL roots.
- **Divergence claim:** None expected (6-of-6 source-text convergent; confirms zero residual devnet-7/devnet-8 drift at runtime across all secondary engines).

#### F4: Custom-chain probe (`COLD_STORAGE_ACCESS = 3,000 > GAS_CALL_STIPEND = 2,300`)

- **Pre-state:** Custom Amsterdam-like fork with `COLD_STORAGE_ACCESS` raised to `3,000` (above the `2,300` stipend); otherwise identical to F2.
- **Trigger:** F2 callee invoked with `G = 2,506` (`SSTORE` entry `gas_left = 2,500`, inside `(2,300, 3,000)`).
- **Per-client expected outcome:** All six clients pass the `> 2,300` sentry, fail the pre-read cold access check (`2,500 < 3,000`), halt OOG, and exclude slot `0x42` from `BAL[T].storage_reads`.
- **Divergence claim:** None expected (directly exercises the `EIPs#11854` check when `COLD_STORAGE_ACCESS > 2,300`).

## Conclusion

Source-code review across all six execution clients and empirical verification against `vendor/go-ethereum` (`39/39` probe checks passing) establish:

1. **6-of-6 convergence on all frozen EIP-8038 / EIP-2780 / EIP-8037 / EIP-7981 Amsterdam gas constants** on every live execution path — including `TX_BASE_COST` (12,000), `TX_VALUE_COST` (6,000; 0 on creates/self-transfers; `TRANSFER_LOG_COST` removed), `EXTCODESIZE`/`EXTCODECOPY` (200 warm / 3,100 cold) vs `BALANCE`/`EXTCODEHASH` (100 / 3,000), `COLD_STORAGE_ACCESS` (2,100 total on `SSTORE`), `STORAGE_WRITE` (10,000), `STORAGE_CLEAR_REFUND` (11,616), `CREATE_ACCESS` (12,000), `CALL_VALUE` (11,300), access-list + EIP-7981 surcharges (4,180 / 4,048), and `EXECUTION_PER_AUTH_BASE_COST` (7,816). Only non-consensus dead constants/comments remain in `besu` (`Eip8037StateGasCostCalculator.java:35,41`), `erigon` (`protocol.go:254`), and `ethrex` (`gas_cost.rs:273,291,784`).
2. **6-of-6 convergence on the cold `SSTORE` gas-before-read BAL gate (`EIPs#11854`):** every client — including Besu v2, evm2 JIT, and Ethrex (which bypasses TCO for Amsterdam `SSTORE`) — verifies both `gas_left > 2,300` and `gas_left >= access_cost` before loading storage or writing to the EIP-7928 BAL.
3. **1-of-6 `synthetic-state` split in `geth` (`splits: [geth]`):** `vendor/go-ethereum/core/state_transition.go:1221` gates EIP-7702 authority new-account state gas (`183,600`) on `st.state.Empty(authority)` rather than `!st.state.Exist(authority)` used by the other five clients (`besu`, `erigon`, `reth`/`evm2`, `ethrex`, `nethermind`) and by `geth`'s own pre-Amsterdam branch (`:1185`). Because EIP-161 prevents empty trie leaves from being created on post-Spurious-Dragon mainnet, the divergence is classified `impact: synthetic-state`; changing `:1221` to `!st.state.Exist(authority)` aligns all six clients with EELS `account_exists`. Differential multi-client execution of `F1`–`F4` remains in the fuzzing backlog to advance status beyond `source-code-reviewed`.
