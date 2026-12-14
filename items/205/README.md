---
status: source-code-reviewed
impact: synthetic-state
last_update: 2026-12-13
builds_on: [145, 157, 158, 161, 167, 174, 179, 192]
eips: [EIP-2780, EIP-7702, EIP-7708, EIP-7928, EIP-8037, EIP-8038]
splits: [geth]
# main_md_summary: geth checks Empty(authority) instead of Exist(authority) for EIP-2780 NEW_ACCOUNT state gas on EIP-7702 authorizations, charging +183,600 state gas (or halting OOG) on synthetic empty-existing trie leaves where the other five clients charge 0
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 205: EIP-2780 runtime gas phase, deferred EIP-7702 authorization metering, and ACCOUNT_WRITE deduplication at Amsterdam

## Summary

We audited all six Ethereum execution clients at the 2026-12-13 Glamsterdam/Amsterdam pins across six EIP-2780 runtime-phase surfaces: (S1) pre-execution runtime out-of-gas (OOG) inclusion, delegation rollback, and EIP-7928 BAL exclusion; (S2) `ACCOUNT_WRITE` deduplication (`EIPs#11891`) and `AUTH_BASE` tracking; (S3) uncharged EIP-7702 state-gas refunds (`evm2#898`) and outer-frame LIFO spill repayment (`geth#35279`); (S4) Amsterdam `CREATE`/`CREATE2` pre-access check ordering (`evm2#366`, `besu#10930`); (S5) create-with-value intrinsic gas (`TX_VALUE_COST = 6,000` folding EIP-7708 transfer logs, `0` on `CREATE`) and calldata-floor anchoring; and (S6) top-level delegated-target cold-load gating (`skip_cold_load`).

All six clients converge on canonical post-EIP-161 mainnet state across S1–S6, with the historical regressions (`evm2#898`, `geth#35279`, `evm2#366`, `besu#10930`) fixed at the pinned revisions. However, we found a **1-vs-5 synthetic-state divergence** (`splits: [geth]`, `impact: synthetic-state`) on EIP-7702 authorization `NEW_ACCOUNT` metering: **geth** checks `st.state.Empty(authority)` (`core/state_transition.go:1221`) instead of `st.state.Exist(authority)` (which geth itself uses pre-Amsterdam at line 1185), whereas **besu**, **erigon**, **evm2/reth**, **ethrex**, and **nethermind** all check physical trie-leaf existence (`account_exists`). On synthetic state containing an EIP-161-empty-but-existing trie leaf (`nonce = 0`, `balance = 0`, `codeHash = EMPTY_HASH`), geth charges `+183,600` extra state gas — or halts with runtime OOG when `gas_limit` lies in `[67,006, 250,605]` — while the other five clients charge `0` for `NEW_ACCOUNT` and apply the delegation. Verified empirically against `vendor/go-ethereum` via `items/205/probe/check_eip2780_runtime_gas.go`.

## Question

At Amsterdam (`EIP-2780`, `EIP-8037`, `EIP-8038`, `EIP-7928`, `EIP-7708`, `EIP-7702`), do all six clients enforce identical consensus behavior across the pre-execution runtime gas phase, deferred EIP-7702 authorization metering, `ACCOUNT_WRITE` deduplication, LIFO state-gas spill repayment, `CREATE`/`CREATE2` pre-access ordering, create-with-value intrinsic gas, and top-level delegated-target cold-load gating — or does any client diverge in state root, receipt gas/status, block gas dimensions, or EIP-7928 BAL?

## Hypotheses

Per canonical `vendor/EIPs/EIPS/eip-2780.md`, `eip-8037.md`, `eip-8038.md`, and `eip-7928.md`:

- **H1 (S1 — Runtime OOG inclusion, delegation rollback, BAL exclusion)**: `eip-2780.md:90-92` mandates: *"Running out of gas during these runtime charges does **not** invalidate the transaction... the sender pays for all gas consumed, and all pre-execution state changes are reverted, including any EIP-7702 delegations. The included transaction still increments the sender's nonce and pays its gas fees."* Unreached authorities and `tx.to` (after auth OOG) must stay absent from BAL, and rolled-back delegations must emit no phantom BAL code or nonce writes. Hypothesis: a client may mis-reject as invalid, leak a phantom code write into BAL, touch `tx.to` eagerly, or diverge on `Empty` vs `Exist` for authority `NEW_ACCOUNT`.
- **H2 (S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE` tracking)**: `eip-2780.md:102-107` specifies per-authority charges applied at most once per authority: `NEW_ACCOUNT` (`120 × 1530 = 183,600` state gas) *"if the authority account does not already exist"*; `ACCOUNT_WRITE` (`9,000` execution gas) skipped iff the authority *"is `tx.sender` ... was written by a preceding valid authorization; [or] is `tx.to` of a value-bearing transaction"*; and `AUTH_BASE` (`23 × 1530 = 35,190` state gas) for net-new non-zero delegation bytes (clearing neither refunds nor re-enables; pre-delegated clear-then-reset pays `0`). Hypothesis: a client may erroneously exempt `tx.to` when `tx.value == 0` or mis-track repeated valid/invalid authorizations.
- **H3 (S3 — Uncharged state-gas refunds & LIFO spill repayment)**: Per `eip-2780.md:92-96` and `eip-8037.md`, pre-execution runtime OOG restores the initial reservoir and leaves `tx_state_gas = 0` without refunding uncharged state gas; once the first EVM frame enters, EIP-7702 auth state gas is locked in, while reversible top-level `CREATE` or empty-precompile-value `NEW_ACCOUNT` charges refill LIFO (spilled execution gas first, then reservoir), and on exceptional halt the repaid execution-gas spill must be burned rather than returned to the sender. Hypothesis: an outer-frame halt may bypass LIFO spill burning or over-credit the reservoir.
- **H4 (S4 — Amsterdam `CREATE`/`CREATE2` pre-access ordering)**: `eip-8037.md:148-152` and `eip-7928.md:104,155-156` require regular pre-state gas (`CREATE_ACCESS = 12,000` + memory + initcode words [+ keccak words]), then pre-access checks (`depth >= 1024`, `balance < value`, `nonce == 2^64-1` -> push `0` cleanly with no destination access, no BAL entry, no state gas), then destination load (recorded in BAL), then conditional `NEW_ACCOUNT` (`183,600`) before the 63/64 split (OOG halts parent with destination in BAL), then collision check. Hypothesis: a client may load/warm the destination or charge `NEW_ACCOUNT` before pre-access failure checks.
- **H5 (S5 — Create-with-value intrinsic gas & floor anchor)**: `eip-2780.md:59-77,143-145` sets intrinsic bases to `12,000` (self-transfer), `15,000` (non-self call, `value == 0`), `21,000` (non-self call, `value > 0`, with `TX_VALUE_COST = 6,000` folding the EIP-7708 transfer log), and `24,000` (`CREATE` with `value == 0` **or** `value > 0`), with `EXECUTION_PER_AUTH_BASE_COST = 7,816` (`101×16 + 3000 + 3000 + 200`) and calldata floor anchored on that decomposed base. Hypothesis: a client may charge `TX_VALUE_COST` or a separate `TRANSFER_LOG_COST` on value-bearing `CREATE` transactions.
- **H6 (S6 — Top-level delegated-target cold-load gate)**: `eip-2780.md:116,144` charges `COLD_ACCOUNT_ACCESS` (`3,000`) if cold or `WARM_ACCESS` (`100`) if warm before loading a delegated recipient's target code, keeping an unaffordable cold target out of BAL. Hypothesis: a client may eagerly load the delegation target into state/BAL prior to verifying execution gas.

## Findings

### geth

- **S1 — Runtime OOG & 1-vs-5 `Empty` vs `Exist` divergence (`splits: [geth]`)**: In `vendor/go-ethereum/core/state_transition.go:906-924`, `executeCall` increments `msg.From`'s nonce, takes `snapshot := st.state.Snapshot()`, runs `applyAuthorizations`, then `chargeCallRecipientEIP2780`. On failure of either, `st.state.RevertToSnapshot(snapshot)` undoes all pre-execution writes (`core/state/journal.go:569-575` restores `prevCode` via `crypto.Keccak256Hash(ch.prevCode)` and clears `journal.mutations` so `Finalise` emits zero phantom BAL code/nonce writes), and `haltTopFrame` (`:963-989`) calls `entryGas.ExitHalt()` to preserve the initial reservoir and zero `ExecutionGas`/`UsedStateGas`. `StateDB.Prepare` (`core/state/statedb.go:1572-1604`) warms EIP-2929 `accessList` without populating `stateAccessList`; BAL reads record lazily in `getStateObject`, leaving unreached authorities and `tx.to` out of BAL. **Divergence**: in `applyAuthorization`, geth uses `Exist` pre-Amsterdam (`:1185`) but switches to `Empty` at Amsterdam (`:1221-1223`):
  ```go
  // vendor/go-ethereum/core/state_transition.go:1215-1232
  hasValue := st.msg.Value != nil && !st.msg.Value.IsZero()
  if !track.written && authority != st.msg.From && (authority != st.to() || !hasValue) {
      cost.ExecutionGas += params.AccountWriteAmsterdam
      track.written = true
  }
  if st.state.Empty(authority) {
      cost.StateGas += params.AccountCreationSize * st.evm.Context.CostPerStateByte
  }
  if auth.Address != (common.Address{}) && !track.authBaseCovered {
      cost.StateGas += params.AuthorizationCreationSize * st.evm.Context.CostPerStateByte
      track.authBaseCovered = true
  }
  if !st.chargeRuntimeGas(cost) {
      return ErrOutOfGasRuntime
  }
  ```
  Because `stateObject.empty()` (`core/state/state_object.go:90-92`) tests `Nonce == 0 && Balance.IsZero() && CodeHash == EmptyCodeHash`, geth charges `183,600` state gas on a synthetic EIP-161-empty-but-existing trie leaf where the other five clients test leaf existence and charge `0`.
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**: Lines `:1194-1229` above track `authTracking{written, authBaseCovered}` per authority; `authority != st.to() || !hasValue` correctly charges `9,000` when `authority == tx.to` and `value == 0`, and exempts `tx.to` only when `value > 0`. `authBaseCovered` initializes to `curDelegated` on first valid sighting.
- **S3 — Reservoir & LIFO spill repayment (`geth#35279` fixed)**: `core/vm/gascosts.go:157-169,209-290` implements LIFO `RefundState` (`repay := min(s, g.Spilled)` to `ExecutionGas`, remainder to `StateGas`), child spill repayment in `Absorb` (`d := min(g.StateGas, g.Spilled)`), and `DrainExecution()`. Both `executeCreate` (`state_transition.go:886-900`) and `executeCall` (`:943-957`) refill reversible top-level `NEW_ACCOUNT` via `RefundState` on failure and then call `DrainExecution()` on non-revert halts (`vmerr != vm.ErrExecutionReverted`), burning repaid spill gas.
- **S4 — `CREATE`/`CREATE2` pre-access ordering**: `core/vm/instructions.go:635-734` and `core/vm/evm.go:484-496,550-567` invoke `chargeAccountCreation` after regular opcode gas (`CREATE_ACCESS = 12,000` + memory + initcode/keccak words). `createFramePreCheck` checks `evm.depth > 1024`, `!CanTransfer`, and `nonce+1 < nonce` *before* `evm.StateDB.Empty(contractAddr)` (BAL read) and `chargeState(183,600)` (before the 63/64 split). Pre-check failure clears the top stack slot to `0` and returns cleanly with no BAL entry; `chargeState` OOG returns `ErrOutOfGas`, halting the parent with `contractAddr` in BAL.
- **S5 — Intrinsic & floor base**: `state_transition.go:166-197,249-258` implements `intrinsicBaseGasEIP2780`: `12,000` (self), `24,000` (`CREATE`, `value == 0` or `> 0`, `0` value surcharge), `15,000` (call `value == 0`), `21,000` (call `value > 0`, `TX_VALUE_COST = 6,000`), and anchors `FloorDataGas` on `intrinsicBaseGasEIP2780`. (A stale comment at `core/eip2780_test.go:87` mentions `24,756`, but the asserted value is `24,000`.)
- **S6 — Top-level delegated target gate**: `state_transition.go:1039-1053` checks `AddressInAccessList(target)` and calls `chargeRuntimeGas(3000 or 100)` *before* `AddAddressToAccessList(target)` and `st.state.GetCode(target)`, keeping unaffordable targets out of BAL.

### besu

- **S1 — Runtime OOG & delegation rollback**: `MainnetTransactionProcessor.java:328-364,480-563,861-955` runs `CodeDelegationProcessor.process` on an uncommitted `deferredDelegationUpdater` child without touching `accessLocationTracker`. `chargeTopFrame` replays `chargeCodeDelegationAccesses` in tx order, recording `accessList.get().addTouchedAccount(access.authority())` before each authority's charges; on first OOG, replay terminates so unreached authorities and `to` stay out of BAL, `haltBeforeStart` halts the frame, and `deferredDelegationUpdater` is left uncommitted (`!prepCharges.halted()` at `:534`), emitting no phantom BAL writes in `AccessLocationTracker.createPartialBlockAccessView` (`AccessLocationTracker.java:160-185`). Authority existence uses `maybeExistingAccount.isPresent()` (`CodeDelegationProcessor.java:134,163`).
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**:
  ```java
  // vendor/besu/.../mainnet/CodeDelegationProcessor.java:81-88,149-163
  final Set<Address> writtenAccounts = new HashSet<>();
  writtenAccounts.add(transaction.getSender());
  if (!transaction.getValue().isZero()) {
    transaction.getTo().ifPresent(writtenAccounts::add);
  }
  ...
  final boolean accountWrite = writtenAccounts.add(authorizer);
  if (delegatedNow) { authBaseSettled.add(authorizer); }
  final boolean authBase = !codeDelegation.address().equals(Address.ZERO) && authBaseSettled.add(authorizer);
  ```
- **S3 — Reservoir & LIFO spill repayment**: `MainnetTransactionProcessor.java:491-495,552-562,840-852` records `StateCharge(amount, spilled)` per prep phase (`create`, `authorizations`, `recipient`), calls `advanceUndoMark()` and `resetStateGasSpilled()`, and on failure invokes `refundRolledBackStateGas` (burning `spilled` when `burnsAllGas` is true, and refunding `authorizations` only when `prepCharges.halted()`). Unaffordable charges measure as `StateCharge.NONE` so uncharged state gas is never refunded.
- **S4 — `CREATE`/`CREATE2` pre-access ordering (`besu#10930` fixed)**: Both `AbstractCreateOperation.java:71-149` and `AbstractCreateOperationV2.java:64-140` charge regular pre-state gas and check `insufficientBalance || maxDepthReached || invalidState` (including `Long.compareUnsigned(nonce, -1L) == 0`) *before* `generateTargetContractAddress`, BAL touch (`getAccount`), and `consumeStateGas(183,600)` (prior to 63/64 forwarding).
- **S5 — Intrinsic & floor base**: `AmsterdamGasCalculator.java:102-135,184-276,400-405` matches the exact EIP-2780 decomposition (`12,000` / `15,000` / `21,000` / `24,000` with `0` value surcharge on `CREATE`, `7,816` per auth) and floor anchor.
- **S6 — Top-level delegated target gate**: `MainnetTransactionProcessor.java:978-1003` fetches target code eagerly with `Optional.empty()` BAL tracker and no warming when `stateGasActive`; `TopLevelTransactionSupport.java:104-147` runs `chargeAccountAccess(frame, target)` (treating precompiles as warm) *before* `accessList.addTouchedAccount(target)`.

### erigon

- **S1 — Runtime OOG & delegation rollback**: `execution/protocol/txn_executor.go:532-574` snapshots `runtimeSnapshot := st.state.PushSnapshot()` before `verifyAuthorities` and `handleRuntimeCall`/`handleRuntimeCreate`. On `vm.ErrRuntimeOutOfGas`, `RevertToSnapshot` undoes applied delegations via `execution/state/journal.go:370-381` (`writeCodeCells` / `DelCode`, removing pending code/nonce writes while keeping read-set records for reached authorities), `HandleRuntimeFailure` (`runtime_gas.go:150-181`) preserves `runtimeGas.State` and burns `runtimeGas.Execution`, and unreached authorities / `tx.to` never call `MarkAddressAccess` (`Prepare` only warms EIP-2929 `accessList` and marks `coinbase`, `transaction_state.go:2470-2496`). Authority `NEW_ACCOUNT` checks `exists, err := st.state.Exist(authority)` (`txn_executor.go:800,805`).
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**:
  ```go
  // vendor/erigon/execution/protocol/txn_executor.go:739-744,804-826
  writtenAccounts := map[accounts.Address]struct{}{st.msg.From(): {}}
  if !st.msg.Value().IsZero() {
      writtenAccounts[st.msg.To()] = struct{}{}
  }
  ...
  if !exists && !consumeGas(&gasRemaining, &gasUsed, params.StateGasNewAccount, mdgas.StateGas, ...) {
      return gasRemaining, gasUsed, vm.ErrRuntimeOutOfGas
  }
  if _, written := writtenAccounts[authority]; !written {
      if !consumeGas(&gasRemaining, &gasUsed, params.AccountWriteCostEIP8038, mdgas.ExecutionGas, ...) {
          return gasRemaining, gasUsed, vm.ErrRuntimeOutOfGas
      }
      writtenAccounts[authority] = struct{}{}
  }
  ```
  `preTxDelegates` and `delegationSetFor` guard `StateGasAuthBase` (`35,190`), and `RecoverSigner` (`execution/types/authorization.go:73-76`) rejects `Nonce == math.MaxUint64` before `MarkAddressAccess`.
- **S3 — Reservoir & LIFO spill repayment**: `runtime_gas.go:33-57,122-134` and `mdgas/md_gas.go:92-132` separate `gasUsed.auth`, `gasUsed.topLevel`, and `gasUsed.frame`. `refillTopLevelState` refills only `gasUsed.topLevel` via LIFO `mdgas.Refill`, zeroing `Execution` on non-revert halt so spilled execution gas is burned while `gasUsed.auth` remains committed.
- **S4 — `CREATE`/`CREATE2` pre-access ordering**: `execution/vm/gas_table.go:451-503` validates `availableGas.Execution < gas.Execution`, then `prepareCreate` (`execution/vm/evm.go:645-685`) checks depth, balance, and nonce overflow *before* `MarkAddressAccess(address, false)`, `Empty(address)`, and setting `gas.State = params.StateGasNewAccount` (charged prior to 63/64 forwarding in `instructions.go:1115-1200`).
- **S5 — Intrinsic & floor base**: `mdgas/intrinsic_gas.go:113-132,302-306` uses `TxBaseEIP2780 = 12,000`, `CreateAccessEIP2780 = 12,000`, `ColdAccountAccessEIP2780 = 3,000`, `TxValueCostEIP2780 = 6,000`, `ExecutionPerAuthBaseCostEIP8038 = 7,816`, `0` value cost on `CREATE`, and anchors `FloorGasCost` on the decomposed base.
- **S6 — Top-level delegated target gate**: `runtime_gas.go:85-102` charges `ColdAccountAccessCostEIP8038` (`3,000`) or `WarmStorageReadCostEIP2929` (`100`) *before* `AddAddressToAccessList(delegatedTo)` and before `evm.Call` (`vm/evm.go:333`) invokes `ResolveCode` -> `readCode(ts, delegatedTo)` (which records `s.reads.SetCode` in `read_paths.go:679-702,1218-1223`, registering the target in BAL at `versionedio.go:2748-2753`).

### evm2

- **S1 — Runtime OOG & delegation rollback**: `vendor/reth/crates/ethereum/evm/src/executor.rs:3-97` delegates Amsterdam execution directly to `vendor/evm2`. In `crates/evm2/src/ethereum/eip7702.rs:145-225` and `ethereum/mod.rs:570-797`, `runtime_checkpoint` is taken before `apply_auth_list`; on `auth_oog`, `prepare_initial_frame` is skipped (leaving `tx.to` unloaded), `state.rollback(runtime_checkpoint, features)` (`evm/state/mod.rs:891-933`) restores `entry.present = previous` (so `BalWriter` diffs `original == present` and emits read-only BAL entries with zero code/nonce writes, `evm/bal/bal_context.rs:166-187`), and `execute_initial_frame` returns `runtime_oog_result(execution_gas_limit, reservoir)`. Authority `NEW_ACCOUNT` checks `let existed = account.exists() || account.is_touched()` (`eip7702.rs:274,361`).
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**: `eip7702.rs:318-391` seeds `RuntimeAuthCharges.written` with `caller` and (iff `!value.is_zero()`) `recipient`; `charged_delegation_bytes` + `delegated_before_tx` + `delegated_now` enforce single-charge `AUTH_BASE` across set/clear/re-set and pre-delegated sequences.
- **S3 — Uncharged state-gas refunds (`evm2#898` fixed) & LIFO spill**: `eip7702.rs:358-385` charges `tx_gas` only on accepted authorizations and on runtime OOG rebuilds a pristine `GasTracker::new_spent_with_reservoir(execution_gas_limit, reservoir)` (`ethereum/mod.rs:764-797`). Post-execution, `settle_initial_frame_gas` (`:736-750`) calls `merge_child_gas`, refills `charged_state_gas` (top-level `CREATE` / empty-recipient `NEW_ACCOUNT`, excluding durable auth state gas) via LIFO `refill_reservoir` (`interpreter/gas.rs:350-481`), and burns repaid execution gas via `tx_gas.spend_all()` when `result.stop.is_halt()`.
- **S4 — `CREATE`/`CREATE2` pre-access ordering (`evm2#366` fixed)**: `interpreter/instructions/system.rs:454-500` calls `create_preaccess_failure` (`interpreter/message.rs:189-205`: depth, balance, nested nonce `== u64::MAX`) *before* `load_account(&destination, false, false)` and `gas.spend_state(create_state_gas)` (prior to 63/64 split).
- **S5 — Intrinsic & floor base**: `ethereum/mod.rs:897-972` and `interpreter/gas.rs:62-133` compute exact EIP-2780 bases (`12,000` / `15,000` / `21,000` / `24,000` with `0` value on `CREATE`, `7,816` per auth) and anchor calldata floor on the decomposed base.
- **S6 — Top-level delegated target cold-load gate**:
  ```rust
  // vendor/evm2/crates/evm2/src/ethereum/mod.rs:612-625
  let cold_additional = host.version().gas_params.cold_account_additional_cost();
  if tx_gas.spend(u64::from(WARM_STORAGE_READ_COST)).is_err() {
      return Ok(halted(host));
  }
  let skip_cold_load = tx_gas.remaining() < cold_additional;
  let load = match Host::load_account(host, &delegated_address, true, skip_cold_load) {
      Ok(load) => load,
      Err(HostError::Halt(_)) => return Ok(halted(host)),
      Err(HostError::Execution(error)) => return Err(error.into()),
  };
  if load.is_cold && tx_gas.spend(cold_additional).is_err() {
      return Ok(halted(host));
  }
  ```
  `State::account_raw_with_skip` (`evm/state/mod.rs:608-633`) returns `LoadError::ColdLoadSkipped` without reading the DB or adding the target to the overlay/BAL.

### ethrex

- **S1 — Runtime OOG & delegation rollback**: `crates/vm/levm/src/hooks/default_hook.rs:156-298` enters the atomic prepare region (`vm.enter_prepare_region()`, `vm.rs:2354-2360`, checkpointing `state_journal` and `bal_recorder` after sender fee/nonce) before `eip7702_set_access_code` and top-level `CREATE`/value/delegation charges. On OOG, `vm.fail_prepare_region()` (`vm.rs:2371-2392`) rolls back `state_journal` and `bal_recorder.restore` (`common/types/block_access_list.rs:1506-1570`, truncating `code_changes`/`nonce_changes` while retaining `touched_addresses`), restores `state_gas_used`/`state_gas_reservoir`/`state_gas_spill`, and sets `pending_prep_oog = true`, skipping recipient load/transfer (`default_hook.rs:296-298`, `is_simple_transfer_fast_path` rejects `gas_remaining < 0` at `vm.rs:4178`) and halting via `run_execution` (`vm.rs:4207-4229`). Authority `NEW_ACCOUNT` checks `!authority_account.exists` (`utils.rs:982,1023`). (Note: on a synthetic storage-only empty `CREATE`-tx collision, `default_hook.rs:198-203` evaluates `NEW_ACCOUNT` before `execution_handlers.rs:152-178`'s collision check, matching geth/besu/erigon/evm2 and yielding identical consensus state, gas, and BAL to Nethermind's collision-first path.)
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**:
  ```rust
  // vendor/ethrex/crates/vm/levm/src/utils.rs:902-909,1023-1054
  if amsterdam {
      written_accounts.insert(self.env.origin);
      if !self.tx.value().is_zero() {
          written_accounts.insert(self.current_call_frame.to);
      }
  }
  ...
  if !authority_exists && self.increase_state_gas(self.state_gas_new_account).is_err() {
      self.fail_prepare_region(); return Ok(());
  }
  if !written_accounts.contains(&authority_address) { ... }
  if auth_tuple.address != Address::zero() {
      if !pre_delegated && !delegation_set_for.contains(&authority_address)
          && self.increase_state_gas(self.state_gas_auth_base).is_err() { ... }
      delegation_set_for.insert(authority_address);
  }
  ```
- **S3 — Reservoir & LIFO spill repayment**: `utils.rs:1103-1106` locks in auth state gas (`state_gas_used_at_entry = self.state_gas_used`, `frame_state_gas_spilled = 0`) so post-entry reverts/halts cannot refund auth state gas, while `fail_prepare_region` resets to `prep_baseline_*`. `refill_frame_state_gas` (`vm.rs:2294-2345`), `credit_state_gas_refund` (`:2165-2202`), `repay_state_gas_spill` (`:2241-2271`), and the empty-precompile halt branch (`vm.rs:4274-4282`) implement exact LIFO spill return and halt burn.
- **S4 — `CREATE`/`CREATE2` pre-access ordering**: `opcode_handlers/system.rs:960-1030,1233-1396` charges regular `gas_cost::create` / `create_2` (`CREATE_ACCESS_AMSTERDAM = 12,000` + memory + initcode/keccak words, `gas_cost.rs:702-751`), then runs `deployer_balance < value`, `new_depth > 1024`, `deployer_nonce == u64::MAX` (`:1306-1330`) *before* `add_accessed_address`, `bal_recorder.record_touched_address`, `is_empty()`, and `increase_state_gas(183,600)` (before 63/64 split).
- **S5 — Intrinsic & floor base**: `utils.rs:1196-1400` and `gas_cost.rs:214-262,318-343` (`recipient_regular_gas`) implement the exact EIP-2780 decomposition (`12,000` / `15,000` / `21,000` / `24,000`, `0` value on `CREATE`, `7,816` per auth) and shared floor anchor.
- **S6 — Top-level delegated target gate**: `default_hook.rs:223-233,265-279,296-298,994-1009` checks `is_address_accessed(&target)` and charges `100` or `3,000` *before* loading `target` or invoking `set_bytecode_and_code_address` / `record_touched_address(code_address)`.

### nethermind

- **S1 — Runtime OOG & delegation rollback**: `Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:459-511,1576-1583` snapshots `preExecutionSnapshot = WorldState.TakeSnapshot()` before `ProcessDelegations`. On OOG in `ProcessDelegations`, `loadRecipient` is `false` (skipping recipient warmup/read in `BuildExecutionEnvironment:1474-1482`); on OOG in delegation-target access (`:1502-1511`) or empty-recipient `NEW_ACCOUNT` (`:494-499`), `topFrameOutOfGas` triggers `WorldState.Restore(preExecutionSnapshot)` (invoking `BlockAccessListAtIndex.Restore` at `TracedAccessWorldState.cs:409-415` and `BlockAccessListAtIndex.cs:306-369`, reverting code/nonce writes while keeping reads), resets `gasAvailable = prePreparationGas`, and halts via `CompleteEip8037Halt`. `ExecuteSimpleTransfer` (`:605-664`) handles plain empty-recipient `NEW_ACCOUNT` OOG identically. Authority `NEW_ACCOUNT` checks `WorldState.AccountExists(authority)` (`:901,907`).
- **S2 — `ACCOUNT_WRITE` dedup & `AUTH_BASE`**:
  ```csharp
  // vendor/nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:887-925
  writtenAccounts = [with(Address.EqualityComparer), tx.SenderAddress!];
  if (!tx.ValueRef.IsZero && tx.To is not null) { writtenAccounts.Add(tx.To); }
  ...
  if (!accountExists && !TGasPolicy.TryConsumeStateGas(ref gasAvailable, TGasPolicy.GetNewAccountStateCost()))
      return false;
  if (writtenAccounts!.Add(authority)) { /* charge Eip8038Constants.AccountWrite (9,000) */ }
  if ((!clearsDelegation || hasDelegation) && delegationSetFor!.Add(authority) && !hasDelegation
      && !TGasPolicy.TryConsumeStateGas(ref gasAvailable, TGasPolicy.GetPerAuthBaseStateCost()))
      return false;
  ```
  Line 921 marks pre-delegated authorities settled even on an initial clear, matching `eip-2780.md:107`.
- **S3 — Reservoir & LIFO spill repayment**: `TransactionProcessor.cs:946-950` folds durable auth state gas via `FoldTopFrameStateGas` (`EthereumGasPolicy.cs:653-664`), clearing `StateGasSpill` so post-entry reverts/halts (`VirtualMachine.cs:1030-1033,1298-1310`, `CompleteEip8037Halt` at `TransactionProcessor.cs:1792-1825`) clamp refunds at `stateGasFloor` via `RefundStateGas` (`EthereumGasPolicy.cs:575-593`), restore `postIntrinsicStateReservoir`, and burn `Value` via `ClearExecutionGas`. Child merges call `RepayStateGasSpill` (`EthereumGasPolicy.cs:198-209`).
- **S4 — `CREATE`/`CREATE2` pre-access ordering**: `Instructions/EvmInstructions.Create.cs:178-348` charges regular pre-state gas (`Eip8038Constants.CreateAccess = 12,000`), then checks `CallDepth >= 1024`, `value > balance`, and `accountNonce >= ulong.MaxValue` *before* `GetContractAddress`, `WarmUp`, `IsDeadAccount`, and `TryConsumeCreateStateGas` (before 63/64 split).
- **S5 — Intrinsic & floor base**: `GasPolicy/EthereumGasPolicy.cs:809-841,875-910`, `IntrinsicGasCalculator.cs:81-103,160-167`, `Core/GasCostOf.cs:100-101`, and `Core/Eip8038Constants.cs:15-29` implement `12,000` / `15,000` / `21,000` / `24,000` (`0` value on `CREATE`), `PerAuthBaseExecution = 7,816` (`spec.IsEip8038Enabled`), and matching floor base.
- **S6 — Top-level delegated target gate**: `TransactionProcessor.cs:408-421,1493-1519` resolves `tx.to` with `followDelegation: !spec.IsEip8037Enabled`, then runs `TryConsumeAccountAccessGas` (`EthereumGasPolicy.cs:272-289`, precompiles warm) *before* `WorldState.AddAccountRead(delegationAddress)` and `GetDelegatedCodeInfo`.

## Cross-reference table

| Surface | Spec (`vendor/EIPs/EIPS/`) | geth | besu | erigon | evm2 (reth) | ethrex | nethermind | Verdict |
|---|---|---|---|---|---|---|---|---|
| **S1a** Runtime OOG inclusion, delegation rollback, BAL exclusion | `eip-2780.md:90-92`, `eip-7928.md` | `state_transition.go:912-924,963-989`, `journal.go:569-575` | `MainnetTransactionProcessor.java:328-360,534,861-955` | `txn_executor.go:532-574`, `journal.go:370-381` | `eip7702.rs:145-225`, `ethereum/mod.rs:764-797`, `state/mod.rs:891-933` | `default_hook.rs:161-298`, `vm.rs:2354-2392`, `block_access_list.rs:1506-1570` | `TransactionProcessor.cs:465-511,1576-1583`, `BlockAccessListAtIndex.cs:306-369` | **6/6 match** |
| **S1b** EIP-7702 authority `NEW_ACCOUNT` predicate (`Exist` vs `Empty`) | `eip-2780.md:102` (`not account_exists`) | **`Empty(authority)`** (`state_transition.go:1221`) | `isPresent()` (`CodeDelegationProcessor.java:134`) | `Exist(authority)` (`txn_executor.go:800,805`) | `exists() \|\| is_touched()` (`eip7702.rs:274,361`) | `authority_account.exists` (`utils.rs:982,1023`) | `AccountExists(authority)` (`TransactionProcessor.cs:901,907`) | **1-vs-5 split (`geth`, synthetic-state)** |
| **S2** `ACCOUNT_WRITE` dedup (`from`, `to` iff `value>0`, repeats) & `AUTH_BASE` | `eip-2780.md:103-107` (`EIPs#11891`) | `state_transition.go:1194-1232` | `CodeDelegationProcessor.java:81-88,149-163` | `txn_executor.go:739-744,808-826` | `eip7702.rs:318-391` | `utils.rs:894-909,1029-1054` | `TransactionProcessor.cs:883-926` | **6/6 match** |
| **S3** Uncharged auth refunds (`evm2#898`) & LIFO spill burn (`geth#35279`) | `eip-2780.md:92-96`, `eip-8037.md` | `gascosts.go:157-169,209-290`, `state_transition.go:886-900,943-957` | `MainnetTransactionProcessor.java:491-495,552-562,840-852` | `runtime_gas.go:33-57,122-134`, `mdgas/md_gas.go:92-132` | `ethereum/mod.rs:736-797`, `interpreter/gas.rs:350-481` | `utils.rs:1103-1106`, `vm.rs:2165-2392,4274-4282` | `TransactionProcessor.cs:946-950,1792-1825`, `EthereumGasPolicy.cs:198-209,575-664` | **6/6 match** |
| **S4** `CREATE`/`CREATE2` pre-access ordering (`evm2#366`, `besu#10930`) | `eip-8037.md:148-152`, `eip-7928.md:104,155-156` | `evm.go:484-496,550-567`, `instructions.go:635-734` | `AbstractCreateOperation.java:71-149`, `AbstractCreateOperationV2.java:64-140` | `gas_table.go:451-503`, `vm/evm.go:645-685` | `system.rs:454-500`, `message.rs:189-205` | `opcode_handlers/system.rs:960-1030,1306-1396` | `EvmInstructions.Create.cs:178-348` | **6/6 match** |
| **S5** Create-with-value intrinsic (`24,000`, `0` value) & floor base | `eip-2780.md:59-77,143-145` | `state_transition.go:166-197,249-258` | `AmsterdamGasCalculator.java:102-135,184-276` | `mdgas/intrinsic_gas.go:113-132,302-306` | `ethereum/mod.rs:897-972`, `interpreter/gas.rs:62-133` | `utils.rs:1196-1400`, `gas_cost.rs:318-343` | `EthereumGasPolicy.cs:809-841,875-910`, `Eip8038Constants.cs:15-29` | **6/6 match** |
| **S6** Top-level delegated-target cold-load gate (`skip_cold_load`) | `eip-2780.md:116,144`, `eip-7928.md:170` | `state_transition.go:1039-1053` | `MainnetTransactionProcessor.java:978-1003`, `TopLevelTransactionSupport.java:104-147` | `runtime_gas.go:85-102`, `read_paths.go:679-702,1218-1223` | `ethereum/mod.rs:606-626`, `evm/state/mod.rs:608-633` | `default_hook.rs:223-233,265-279,296-298` | `TransactionProcessor.cs:408-421,1493-1519` | **6/6 match** |

## Empirical tests

### Executable fuzzing vectors

#### `F1` — EIP-7702 authorization on synthetic EIP-161-empty-but-existing trie leaf (`splits: [geth]`)
- **Pre-state**: Amsterdam block (`cost_per_state_byte = 1530`, `chain_id = 1`, `base_fee = 1`). `S` (derived from key seed `10`): `balance = 10 ETH`, `nonce = 0`. `A_empty` (derived from key seed `11`): **present in the state trie** with `nonce = 0`, `balance = 0`, `codeHash = 0xc5d246...` (empty leaf retained from pre-EIP-161 or crafted state). `R = 0x...b0b0` (non-existent).
- **Trigger**: Type-4 tx from `S` to `R`, `value = 0`, `data = 0x`, `max_fee = 2`, `max_priority_fee = 1`, `gas_limit = 100,000` (Subcase A) or `300,000` (Subcase B), `authorization_list = [sign(A_empty, chain_id=1, address=0x...d001, nonce=0)]`. Intrinsic gas = `12,000 + 3,000 + 7,816 = 22,816`.
- **Per-client expected outcome**:
  - **besu, erigon, evm2/reth, ethrex, nethermind**: `Exist(A_empty) == true` -> `NEW_ACCOUNT = 0`, `ACCOUNT_WRITE = 9,000`, `AUTH_BASE = 35,190`. Both Subcase A and B **succeed** (`status = 1`), `tx_gas_used = 67,006`, `block_exec_gas = 31,816`, `block_state_gas = 35,190`, `A_empty.nonce = 1`, `A_empty.code = 0xef0100 || 0x...d001`.
  - **geth**: `Empty(A_empty) == true` -> charges `NEW_ACCOUNT = 183,600` (`total needed = 250,606`). Subcase A **halts runtime OOG** (`status = 0`, `tx_gas_used = 100,000`, `block_exec_gas = 100,000`, `block_state_gas = 0`, delegation rolled back, `R` absent from BAL). Subcase B succeeds with `tx_gas_used = 250,606`, `block_state_gas = 218,790` (`+183,600`).
- **Divergence claim**: State root (`A_empty` code/nonce in Subcase A; `S`/coinbase balances in both), receipts root (`status`, `cumulativeGasUsed`), block header (`gasUsed`), and BAL (`A_empty` writes and `R` presence in Subcase A) all diverge 1-vs-5 between geth and the other five clients.

#### `F2` — Pre-execution EIP-7702 runtime OOG delegation rollback & BAL exclusion
- **Pre-state**: `S` (`10 ETH`, `nonce = 0`); `A1` (`1 ETH`, `nonce = 5`, `code = 0xef0100 || 0x...d000`); `A2`, `A3`, `R` non-existent.
- **Trigger**: Type-4 tx from `S` to `R`, `value = 0`, `gas_limit = 48,448` (`intrinsic 38,448 + auth1 9,000 + 1,000`), `authorization_list = [sign(A1, 0x...d001, 5), sign(A2, 0x...d002, 0), sign(A3, 0x...d002, 0)]`.
- **Per-client expected outcome**: All 6 include tx as halt (`status = 0`, `tx_gas_used = 48,448`, `block_state_gas = 0`, `S.nonce = 1`), roll back `A1` to `nonce = 5` and original `codeHash` with zero BAL code/nonce writes, record `A1` and `A2` read-only in BAL, and omit `A3` and `R` from BAL.
- **Divergence claim**: None expected (6/6 convergence; guards against phantom BAL code writes or premature `tx.to` BAL recording).

#### `F3` — `ACCOUNT_WRITE` deduplication across `tx.from`, `tx.to` (`value == 0` vs `value > 0`), and repeated authorities
- **Pre-state**: `S` (`10 ETH`, `nonce = 0`), `To` (`1 ETH`, `nonce = 0`), `A` (`1 ETH`, `nonce = 0`), `Pre` (`1 ETH`, `nonce = 0`, `code = 0xef0100 || 0x...d000`).
- **Trigger**: Five Type-4 txs (`gas_limit = 500,000`): (a) auth `S` (`nonce = 1`); (b) auth `To` with `value = 0`; (c) auth `To` with `value = 1`; (d) three auths for `A` (`set d001`, `clear 0x0`, `set d002`); (e) two auths for `Pre` (`clear 0x0`, `set d002`).
- **Per-client expected outcome**: All 6 charge `ACCOUNT_WRITE` = `0` for (a) and (c), `9,000` for (b), `9,000` once for (d) and (e); `AUTH_BASE` = `35,190` once for (a)–(d) and `0` for (e).
- **Divergence claim**: None expected (6/6 convergence on `EIPs#11891`).

#### `F4` — Outer-frame LIFO spill burn on halt (`geth#35279`) & reservoir preservation on runtime OOG (`evm2#898`)
- **Pre-state**: `S` (`100 ETH`, `nonce = 0`).
- **Trigger**: (a) `CREATE` tx, `gas_limit = 300,000`, `data = 0x5f5ffd` (`PUSH0 PUSH0 REVERT`); (b) `CREATE` tx, `gas_limit = 300,000`, `data = 0xfe` (`INVALID`); (c) `CREATE` tx, `gas_limit = 16,877,216` (`reservoir = 100,000`), `data = 0xfe`; (d) Type-4 tx, `gas_limit = 16,877,216`, 80 distinct non-existent authorities (OOG at auth #72).
- **Per-client expected outcome**: All 6 produce: (a) `tx_gas_used = 24,192`, `state = 0`; (b) `tx_gas_used = 300,000`, `state = 0`; (c) and (d) `tx_gas_used = 16,777,216`, `reservoir_returned = 100,000`, `state = 0`, with all 71 prior delegations in (d) rolled back.
- **Divergence claim**: None expected (6/6 convergence).

#### `F5` — Amsterdam `CREATE` pre-access check ordering (`evm2#366`, `besu#10930`)
- **Pre-state**: `S` (`10 ETH`), `Factory` (`0x...fac1`, `balance = 0`, `nonce = 1`, `code = 0x6000600060fff05000` for Subcase A, `0x600060006000f05000` for Subcase B); `dest = rlp_create(Factory, 1)` non-existent.
- **Trigger**: Call `Factory` with `value = 0`, `gas_limit = 50,000`.
- **Per-client expected outcome**: All 6: Subcase A succeeds (`status = 1`, `CREATE` pushes `0`, `state = 0`, `dest` **absent** from BAL); Subcase B halts OOG (`status = 0`, `state = 0`, `dest` **present** in BAL).
- **Divergence claim**: None expected (6/6 convergence).

#### `F6` — Top-level delegated target cold-load gate (`skip_cold_load`)
- **Pre-state**: `S` (`10 ETH`), `To` (`0x...7702`, `nonce = 1`, `code = 0xef0100 || 0x...c01d`), `D` (`0x...c01d`, `code = 0x00`).
- **Trigger**: Call `To`, `value = 0`: (a) `gas_limit = 17,999` (cold, rem `2,999`); (b) `gas_limit = 18,000` (cold, rem `3,000`); (c) EIP-2930 access list `[D]`, `gas_limit = 19,279` (warm, rem `99`); (d) access list `[D]`, `gas_limit = 19,280` (warm, rem `100`).
- **Per-client expected outcome**: All 6 halt OOG with `D` **absent** from BAL in (a) and (c), and succeed with `D` **present** in BAL in (b) and (d).
- **Divergence claim**: None expected (6/6 convergence).

### Verification probe (`items/205/probe/check_eip2780_runtime_gas.go`)

Executed against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`):

```text
$ cd vendor/go-ethereum && go run ../../items/205/probe/check_eip2780_runtime_gas.go
PASS R1  runtime OOG rollback: included=true err=out of gas used=48448 block=(48448,0) auth1_code_restored=true auth1_bal_writes=(code:0,nonce:0) auth2_in_bal=true auth3_in_bal=false to_in_bal=false
PASS R1b synthetic-state 1-vs-5 split (Empty vs Exist on EIP-7702 authority): Exist=true Empty=true; gas=100000 -> geth=out of gas (5-client=success,used=67006,state=35190); gas=300000 -> geth_used=250606 geth_state=218790 (5-client_state=35190, delta=+183600)
PASS R2  ACCOUNT_WRITE dedup & AUTH_BASE: from=0 to(val=0)=+9000 to(val>0)=0 repeat(set/clear/set)=(+9000,+35190) predeleg(clear/set)=(+9000,0)
PASS R3  LIFO spill repayment & reservoir: create_revert_used=24192(state=0) create_halt_r0=300000(state=0) create_halt_r100k=16777216(reservoir_preserved=100000,state=0) auth_oog_r100k=16777216(71_rolled_back,state=0)
PASS R4  CREATE pre-access ordering: insuff_bal=(err:<nil>,dest_in_bal:false) post_access_oog=(err:out of gas,dest_in_bal:true)
PASS R5  intrinsic & floor base: self=12000 call(0)=15000 call(>0)=21000 create(0)=24000 create(>0)=24000
PASS R6  delegated target load gate: cold(2999)=OOG(tgt_in_bal:false) cold(3000)=OK(tgt_in_bal:true) warm(19180+99)=OOG(tgt_in_bal:false) warm(19180+100)=OK(tgt_in_bal:true)
ALL PROBE CHECKS PASSED
```

## Conclusion

Across the six audited EIP-2780 runtime-phase surfaces at the 2026-12-13 Glamsterdam/Amsterdam pins, **all six execution clients converge on canonical post-EIP-161 mainnet state** — including runtime OOG inclusion and rollback without phantom BAL code writes (S1a), `ACCOUNT_WRITE` deduplication and `AUTH_BASE` tracking (S2), LIFO spill burn and zero uncharged auth refunds (S3), `CREATE`/`CREATE2` pre-access check ordering (S4), `24,000` create-with-value intrinsic gas and floor anchoring (S5), and `skip_cold_load` delegated-target gating (S6).

One genuine **1-vs-5 consensus divergence** remains under `impact: synthetic-state` (`splits: [geth]`): in `vendor/go-ethereum/core/state_transition.go:1221`, geth gates the EIP-7702 authority `NEW_ACCOUNT` state-gas charge (`183,600`) on `st.state.Empty(authority)` rather than `!st.state.Exist(authority)` as specified by `eip-2780.md:102` and implemented by besu, erigon, evm2/reth, ethrex, and nethermind. Replacing `st.state.Empty(authority)` with `!st.state.Exist(authority)` at `core/state_transition.go:1221` aligns geth with both its own pre-Amsterdam branch (`:1185`) and the five other clients. Cross-client differential fuzzing of `F1`–`F6` is queued to advance this item from `source-code-reviewed` to `fuzzed`.
