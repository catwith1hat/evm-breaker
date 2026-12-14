---
status: source-code-reviewed
impact: custom-chain
last_update: 2026-12-14
builds_on: [52, 59]
eips: [EIP-4895, EIP-161, EIP-7002, EIP-7251]
splits: [ethrex]
# main_md_summary: ethrex amount == 0 skip in LEVM::process_withdrawals composes with #52 !was_empty guard; forks on zero-amount withdrawal to pre-existing empty account (post-block ordering converged across all 6)
go_ethereum_version: v1.17.11-40-gd8087aba2
ethrex_version: v33.0.0-149-g7d85e3fe8
besu_version: main-rel-v26.12.0-1-g2e4ba6ee8a
reth_version: v2.12.1-116-g633973fb04
evm2_version: v1.0.0
erigon_version: v3.8.3-1605-gdc2e58c41e
nethermind_version: 2.4.0-preview-g73e998f1ba
---

# 60: EIP-4895 beacon-chain push withdrawals — cross-client audit

## Summary

Shanghai's EIP-4895 applies beacon-chain withdrawals at block-close:
for each `(Index, Validator, Address, Amount)` in
`block.body.withdrawals`, credit `Address` with `Amount × 10^9` wei.
The header carries a `withdrawals_root` MPT root keyed by
`RLP(uint(index))`. At Prague and Osaka, the post-block phase also runs
EIP-7002 (withdrawal-request queue) and EIP-7251 (consolidation-request
queue) system calls.

Re-verified on the **2026-12-13** six-client pins (where `reth` replaced
`bluealloy/revm` with `alloy-rs/evm2` v1.0.0):

1. **Constants, RLP, and `withdrawals_root` match across all six
   clients**: `10^9 Gwei→Wei`, the 4-field withdrawal RLP
   `[Index, Validator, Address, Amount]`, and the `withdrawals_root`
   MPT formula match across all six implementations.
2. **May 2026 post-block ordering split (F1) is RESOLVED**: In May
   2026, `geth` and `ethrex` applied withdrawals **after** EIP-7002/7251
   system calls while `besu`, `erigon`, `revm`/`reth`, and `nethermind`
   applied withdrawals **before** them. On the 2026-12-13 pins, both
   `geth` (`PostExecution` in `core/state_processor.go:200-270`) and
   `ethrex` (`LEVM::execute_block`, `LEVM::execute_block_pipeline`,
   `payload.rs`, `simulate.rs`) moved withdrawals **before** the
   request system calls, and `evm2` (`apply_post_execution_changes` in
   `crates/evm2/src/block/ethereum/mod.rs:311-358`) likewise executes
   withdrawals first. All six clients now agree on withdrawals-first
   post-block ordering.
3. **ethrex `amount == 0` skip + item #52 EIP-161 bug (F2) REMAINS
   ACTIVE**: In May 2026, `ethrex` filtered withdrawals with
   `.filter(|w| w.amount > 0)` at two sites (`levm/mod.rs:1877, 2109`).
   On `v33.0.0-149-g7d85e3fe8`, the pre-warm path is gone, and
   `LEVM::process_withdrawals`
   (`crates/vm/backends/levm/mod.rs:19221-19255`) replaced the filter
   with an explicit early `continue` for `withdrawal.amount == 0` that
   only performs an immutable `db.get_account(address)` read for
   stateless witness presence and never calls `db.get_account_mut`.
   Combined with the `gen_db.rs:2142-2143, 2344-2345` `!was_empty` guard
   from item #52, all `LEVM` execution paths leave a pre-existing empty
   account in the trie on an `amount = 0` withdrawal, whereas the five
   canonical clients (`geth`, `besu`, `erigon`, `evm2`/`reth`,
   `nethermind`) — and notably `ethrex`'s own new `guest-program-v2`
   stateless prover — delete it per EIP-161.

Canonical Prague/Osaka mainnet has no empty accounts (pruned since
Spurious Dragon and again at the Merge), so the remaining `ethrex` split
is `impact: custom-chain`.

## Question

For each block at the Prague/Osaka fork target containing
`body.withdrawals` and triggering Prague's EIP-7002 / EIP-7251 system
calls:

  1. Do all six clients use the same `Gwei → Wei` conversion (multiply
     by `10^9`) without overflow?
  2. Do all six produce the same 4-field Withdrawal RLP and
     `withdrawals_root` MPT?
  3. Do all six agree on post-block ordering between EIP-4895
     withdrawals and EIP-7002/7251 system calls?
  4. For an `amount = 0` withdrawal to a pre-existing empty account, do
     all six delete the account at end-of-block per EIP-161?
  5. Does Osaka introduce any change to the post-block withdrawal
     processing or the system-call ordering?

## Hypotheses

- **H1.** Gwei→Wei conversion is `amount × 10^9` in `u256` /
  `BigInteger` / `u128` arithmetic on every client; no overflow path
  for the `u64::MAX × 10^9 ≈ 1.84e28 < 2^128` ceiling.
- **H2.** Withdrawal RLP is the 4-field list
  `[Index, Validator, Address, Amount]` on every client.
- **H3.** `withdrawals_root` is the standard MPT root keyed by
  `RLP(uint(i))` with values `RLP(withdrawal)`.
- **H4.** Post-block ordering between EIP-4895 withdrawals and
  EIP-7002/7251 system calls has converged on withdrawals-first across
  all six clients on the 2026-12-13 pins (resolving the May 2026
  `geth`/`ethrex` withdrawals-last split).
- **H5.** For `amount > 0` to a pre-existing empty account, the credit
  makes the account non-empty → kept. For `amount = 0` to a
  pre-existing empty account, EIP-161 cleanup deletes it. Five clients
  (`geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind`) implement
  this; **ethrex `LEVM::process_withdrawals` skips `get_account_mut`
  on `amount == 0` and `gen_db.rs` retains the `!was_empty` guard
  (item #52)** — diverging on this case across all `LEVM` paths.
- **H6.** Osaka inherits Prague's post-block withdrawal processing and
  ordering unchanged.

## Findings

### geth

`core/state_processor.go:200-270` (`PostExecution` and
`ProcessWithdrawals`):

- **Ordering (H4 ✓ — changed since May 2026):** In May 2026,
  `consensus/beacon/consensus.go` (`Beacon.Finalize`) credited
  withdrawals after `PostExecution` system calls. On
  `v1.17.11-40-gd8087aba2`, `Beacon.Finalize`
  (`consensus/beacon/consensus.go:343-347`) no longer processes
  withdrawals; instead, `PostExecution`
  (`core/state_processor.go:209-228`) explicitly runs
  `ProcessWithdrawals` (`:211`, commented `// Withdrawals are applied
  before the system calls`) **before** `ParseDepositLogs`,
  `ProcessWithdrawalQueue` (EIP-7002), and `ProcessConsolidationQueue`
  (EIP-7251).
- **Gwei→Wei (H1 ✓):** `ProcessWithdrawals`
  (`core/state_processor.go:256-270`) converts each `w.Amount` via
  `new(uint256.Int).SetUint64(w.Amount)` multiplied by
  `uint256.NewInt(params.GWei)` (`1_000_000_000`).
- **Zero-amount empty-account cleanup (H5 ✓):** Every withdrawal,
  including `w.Amount == 0`, calls
  `evm.StateDB.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)`
  (`core/state_processor.go:264`). In `core/state/statedb.go:460-466`,
  `AddBalance` calls `s.getOrNewStateObject(addr)` and
  `stateObject.AddBalance(amount)`
  (`core/state/state_object.go:485-495`), which on `amount.IsZero()`
  checks `if s.empty() { s.touch() }`. `ProcessWithdrawals` then calls
  `evm.StateDB.Finalise(rules)` (`core/state_processor.go:266`), where
  `StateDB.Finalise` (`core/state/statedb.go:831-875`) deletes any
  account in `s.journal.mutations` with `rules.IsEIP158 && obj.empty()`
  (`:850-852`).
- **RLP & `withdrawals_root` (H2, H3 ✓):**
  `core/types/withdrawal.go:32-63` encodes `[Index, Validator, Address,
  Amount]`; header root uses `types.DeriveSha(Withdrawals, trie)`.
- **Osaka (H6 ✓):** `PostExecution` gates `ProcessWithdrawals` on
  `rules.IsShanghai`; Osaka inherits Prague's ordering unchanged.

### besu

- **Gwei→Wei (H1 ✓):**
  `datatypes/src/main/java/org/hyperledger/besu/datatypes/GWei.java:38, 117-119`
  computes `getAsBigInteger().multiply(GWEI_TO_WEI_MULTIPLIER)` where
  `GWEI_TO_WEI_MULTIPLIER = BigInteger.valueOf(1_000_000_000L)`.
- **RLP & `withdrawals_root` (H2, H3 ✓):**
  `ethereum/core/src/main/java/org/hyperledger/besu/ethereum/core/encoding/WithdrawalEncoder.java:25-32`
  RLP-encodes `[index, validatorIndex, address, amount]`;
  `ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java:68-73`
  computes `withdrawalsRoot` via
  `Util.getRootFromListOfBytes(bytesList)`.
- **Ordering (H4 ✓):**
  `ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:398-437`
  executes `WithdrawalsProcessor.processWithdrawals` (`:404`) **before**
  `RequestProcessorCoordinator.process` (`:428`) — withdrawals **first**.
- **Zero-amount empty-account cleanup (H5 ✓):**
  `ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/WithdrawalsProcessor.java:28-48`
  iterates all withdrawals with no amount filter, calling
  `withdrawalsUpdater.getOrCreate(withdrawal.getAddress())` and
  `account.incrementBalance(withdrawal.getAmount().getAsWei())` (`:35-36`),
  then `withdrawalsUpdater.clearAccountsThatAreEmpty()` (`:41`), which
  in `evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:150-153`
  deletes every touched account satisfying `Account::isEmpty`.
- **Osaka (H6 ✓):** Unchanged across Prague and Osaka.

### erigon

- **Gwei→Wei (H1 ✓):**
  `execution/protocol/rules/merge/merge.go:190-195` (`Merge.Finalize`)
  computes `new(uint256.Int).Mul(uint256.NewInt(uint64(w.Amount)), uint256.NewInt(common.GWei))`
  and calls `state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal)`.
- **RLP & `withdrawals_root` (H2, H3 ✓):**
  `execution/types/withdrawal.go:53-79, 128-130` encodes
  `[Index, Validator, Address, Amount]`;
  `execution/types/block.go:678, 1149` computes `DeriveSha(Withdrawals)`.
- **Ordering (H4 ✓):**
  `execution/protocol/rules/merge/merge.go:184-265` applies withdrawals
  (`:184-197`) **before** `ParseDepositLogs`,
  `DequeueWithdrawalRequests7002`, and `DequeueConsolidationRequests7251`
  (`:226-250`) — withdrawals **first**.
- **Zero-amount empty-account cleanup (H5 ✓):** No `amount > 0` filter;
  `TransactionState.AddBalance`
  (`execution/state/transaction_state.go:1046-1051`) calls
  `ts.TouchAccount(addr)` (`:1078-1110`) when `amount.IsZero()`, and
  `encodeExistingEmptyRemovals` (`:2232-2281`) emits
  `writes.SetEmptyRemoval(addr, ts.Version())` when
  `bal.IsZero() && nonce == 0 && codeHash.IsEmpty()`.
- **Osaka (H6 ✓):** Unchanged across Prague and Osaka.

### evm2

`reth` v2.12.1-116-g633973fb04 delegates block execution to
`alloy-rs/evm2` v1.0.0 (`vendor/reth/crates/ethereum/evm/src/executor.rs:61, 464`).

- **Ordering (H4 ✓):** `EthBlockExecutor::apply_post_execution_changes`
  (`vendor/evm2/crates/evm2/src/block/ethereum/mod.rs:311-369`) parses
  receipt deposit logs (`:323-324`), calls
  `post_block_balance_state_changes` (`:337-348`) for rewards and
  withdrawals, and then runs `post_execution_system_call_state_changes`
  (`:350-357`) for EIP-7002/7251 — withdrawals **first** (matching the
  spec and all other five clients).
- **Gwei→Wei & zero-amount empty-account cleanup (H1, H5 ✓):**
  `post_block_balance_state_changes`
  (`vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:541-577`)
  accumulates `withdrawal.amount_wei()` per recipient into
  `balance_increments: AddressMap<U256>`, then calls
  `apply_balance_increments` (`:581-611`):
  ```rust
  // vendor/evm2/crates/evm2/src/block/ethereum/execution.rs:591-608
  let original = evm.read_account_info(&address).map_err(map_database_error)?;
  let current =
      if eip161 && increment.is_zero() && original.as_ref().is_none_or(AccountInfo::is_empty)
      {
          // The increment only touches the account, which EIP-161 removes when empty.
          None
      } else {
          let mut current = original.clone().unwrap_or_else(AccountInfo::empty);
          current.balance = current.balance.saturating_add(increment);
          Some(current)
      };
  if original == current {
      let Ok(()) = evm.overlay_db_mut().account_read(address, original.as_ref());
      continue;
  }
  changes.push((address, original, current));
  ```
  When `original` is `Some(empty_account)` and `increment` is `0` with
  `eip161` enabled (`SpecId::SPURIOUS_DRAGON`), `current` becomes `None`,
  `original != current`, and `commit_state_changes` (`:482-502`)
  deletes the pre-existing empty account. This behavior is also
  explicitly unit-tested in
  `vendor/reth/crates/ethereum/evm/src/execution.rs:310-356`
  (`zero_withdrawals_apply_eip161_state_clearing`).
- **RLP & `withdrawals_root` (H2, H3 ✓):** `reth` uses
  `alloy_consensus::proofs::calculate_withdrawals_root`
  (`vendor/reth/crates/consensus/common/src/validation.rs:59, 119`,
  `vendor/reth/crates/ethereum/evm/src/build.rs:90`).
- **Osaka (H6 ✓):** `apply_post_execution_changes` gates withdrawals on
  `SpecId::SHANGHAI`; Osaka inherits unchanged.

### ethrex

- **Ordering (H4 ✓ — changed since May 2026):** In May 2026, `ethrex`
  applied withdrawals **after** request system calls (`"Order must match
  geth"`). On `v33.0.0-149-g7d85e3fe8`, all `LEVM` execution paths now
  apply `process_withdrawals` **before** `extract_all_requests_levm` /
  `extract_requests`:
  - `LEVM::execute_block`
    (`crates/vm/backends/levm/mod.rs:12129-12164`, explicitly noting
    `"Withdrawals are applied BEFORE the request system calls..."`).
  - `LEVM::execute_block_pipeline`
    (`crates/vm/backends/levm/mod.rs:12368-12384`).
  - `PayloadBuilder::apply_body` / `build_payload_inner`
    (`crates/blockchain/payload.rs:2659-2666, 2756-2757, 2794-2803`).
  - `BlockSimulator` (`crates/blockchain/simulate.rs:941-951`).
- **Gwei→Wei, RLP & `withdrawals_root` (H1, H2, H3 ✓):**
  `crates/common/types/constants.rs:7` sets `GWEI_TO_WEI = 1_000_000_000`;
  `u128::from(withdrawal.amount) * u128::from(GWEI_TO_WEI)` cannot
  overflow (`u64::MAX × 10^9 < 2^128`).
  `crates/common/types/block.rs:512-529, 589-625` implements 4-field
  `Withdrawal` RLP and `compute_withdrawals_root`.
- **Zero-amount empty-account cleanup (H5 ✗ — STILL DIVERGENT):**
  In May 2026, `ethrex` had two `.filter(|withdrawal| withdrawal.amount > 0)`
  sites (`levm/mod.rs:1877, 2109`). On `v33.0.0-149-g7d85e3fe8`, the
  pre-warm helper is gone, and `LEVM::process_withdrawals`
  (`crates/vm/backends/levm/mod.rs:19221-19255`) now reads:
  ```rust
  // crates/vm/backends/levm/mod.rs:19221-19255
  pub fn process_withdrawals(
      db: &mut GeneralizedDatabase,
      withdrawals: &[Withdrawal],
  ) -> Result<(), EvmError> {
      // For every withdrawal we increment the target account's balance
      for withdrawal in withdrawals {
          let address = withdrawal.address;
          // A zero withdrawal changes nothing, but the spec still reads its recipient
          // (`create_ether`), so a stateless witness has to carry that account's
          // proof. Reading it here is what makes a witness that leaves the proof out
          // fail, as `validation_state_unchanged_account_read` requires; without the
          // read the block validates against an incomplete witness.
          if withdrawal.amount == 0 {
              db.get_account(address).map_err(|_| {
                  EvmError::DB(format!("Withdrawal account {address} could not be read"))
              })?;
              continue;
          }
          let increment = u128::from(withdrawal.amount) * u128::from(GWEI_TO_WEI);
          let account = db
              .get_account_mut(address)
              .map_err(|_| EvmError::DB(format!("Withdrawal account {address} not found")))?;

          let initial_balance = account.info.balance;
          account.info.balance += increment.into();
          let new_balance = account.info.balance;

          // Record balance change for BAL (EIP-7928)
          if let Some(recorder) = db.bal_recorder_mut() {
              recorder.set_initial_balance(address, initial_balance);
              recorder.record_balance_change(address, new_balance);
          }
      }
      Ok(())
  }
  ```
  All `LEVM` callers — `execute_block` (`levm/mod.rs:12155`),
  `execute_block_pipeline` (`levm/mod.rs:12374`), `execute_up_to`
  (`crates/vm/backends/levm/tracing.rs:89`), `BlockSimulator`
  (`crates/blockchain/simulate.rs:942`), and `PayloadBuilder`
  (`crates/blockchain/payload.rs:2802`) — route through this function
  (comments at `levm/mod.rs:12411, 12437` also assume this `amount > 0`
  behavior). For `withdrawal.amount == 0`, `process_withdrawals` only
  calls immutable `db.get_account(address)` (`gen_db.rs:1642-1644`),
  never `db.get_account_mut(address)` (`gen_db.rs:1648-1657`, which calls
  `acc.mark_modified()`), and `continue`s. Furthermore, even if
  `get_account_mut` were called, `gen_db.rs:2142-2143`
  (`get_state_transitions`) and `gen_db.rs:2344-2345`
  (`get_state_transitions_tx`) still carry item #52's `!was_empty`
  guard:
  ```rust
  // crates/vm/levm/src/db/gen_db.rs:2142-2143 (and :2344-2345)
  let was_empty = initial_state_account.is_empty();
  let removed = new_state_account.is_empty() && !was_empty;
  ```
  Consequently, a zero-amount withdrawal to a pre-existing empty
  account leaves that empty account in the trie across all `LEVM`
  execution paths, whereas all five other clients delete it.
  **Internal ethrex note:** `ethrex`'s new `guest-program-v2` stateless
  zkVM prover (`crates/guest-program-v2/crates/stateless/src/execution.rs:313-328`)
  implements its own `process_withdrawals` calling `state.create_ether`
  → `state.modify` (`crates/guest-program-v2/crates/evm/src/state.rs:1145-1148`),
  which checks `if *account == *empty { self.destroy_storage(address);
  self.set_account(address, None); }` — aligning with the canonical five
  and diverging from `ethrex`'s own `LEVM` engine.
- **Osaka (H6 ✓):** Unchanged across Prague and Osaka.

### nethermind

- **Gwei→Wei (H1 ✓):**
  `src/Nethermind/Nethermind.Core/Withdrawal.cs:34, 37`:
  `AmountInWei => AmountInGwei * 1.GWei` in `UInt256`.
- **RLP & `withdrawals_root` (H2, H3 ✓):**
  `WithdrawalDecoder.cs:33-49` encodes `[Index, ValidatorIndex, Address,
  AmountInGwei]`;
  `src/Nethermind/Nethermind.State/Proofs/WithdrawalTrie.cs:27-40`
  inserts `Set(Rlp.Encode(key++, keyBuffer), _codec.Encode(withdrawal))`.
- **Ordering (H4 ✓):**
  `src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:310-316`
  runs `_systemContractHandler.ProcessWithdrawals(block, spec)` (`:310`),
  `CommitState(spec)` (`:314`, with explicit comment `:312-313` that
  system transactions run with `Eip158Enabled=false` so withdrawal
  empties must be committed first), then
  `_systemContractHandler.ProcessExecutionRequests(...)` (`:316`) —
  withdrawals **first**.
- **Zero-amount empty-account cleanup (H5 ✓):**
  `src/Nethermind/Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:26-47`
  calls `_stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address,
  withdrawal.AmountInWei, spec)` for every withdrawal (`:42`). In
  `src/Nethermind/Nethermind.State/StateProvider.cs:633-646, 302-321`,
  if the account exists and `balanceChange.IsZero` with
  `releaseSpec.IsEip158Enabled`, `SetNewBalance` checks
  `if (touched.IsEmpty) PushTouch(address, touched, releaseSpec, true);`,
  and `Commit` → `CommitChanges` (`:676, 843-852`) calls
  `SetState(change.Address, null)` when `removeEmptyAccounts && account.IsEmpty`.
- **Osaka (H6 ✓):** Unchanged across Prague and Osaka.

## Cross-reference table

| Aspect | geth | besu | erigon | evm2 | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 Gwei→Wei `× 10^9` | ✓ `u256.Mul(GWei)` | ✓ `BigInt × 1_000_000_000` | ✓ `uint256.Mul(GWei)` | ✓ `amount_wei()` | ✓ `u128 × GWEI_TO_WEI` | ✓ `UInt256 × 1.GWei` |
| H2 RLP layout | ✓ 4-field `[Idx, Val, Addr, Amt]` | ✓ | ✓ | ✓ (via `reth`) | ✓ | ✓ |
| H3 `withdrawals_root` MPT | ✓ `DeriveSha` | ✓ `getRootFromListOfBytes` | ✓ `DeriveSha` | ✓ (via `reth` `calculate_withdrawals_root`) | ✓ `compute_withdrawals_root` | ✓ `WithdrawalTrie` |
| H4 ordering withdrawals vs requests | FIRST (moved into `PostExecution` before 7002/7251) | FIRST | FIRST | FIRST | FIRST (changed in `execute_block` / `pipeline` / `payload` / `simulate`) | FIRST (`CommitState` between) |
| H5 `amount=0` to pre-existing empty deletes | ✓ `AddBalance(0)` touch + `Finalise` | ✓ `clearAccountsThatAreEmpty` | ✓ `TouchAccount` + `SetEmptyRemoval` | ✓ `apply_balance_increments` → `None` | ✗ `LEVM` `amount == 0` early `continue` + `!was_empty` guard (`guest-program-v2` deletes) | ✓ `PushTouch` + `CommitChanges` `SetState(null)` |
| H6 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

EELS state-test fixtures exercise canonical paths:

  * `shanghai/eip4895_withdrawals/test_use_value_in_*` — withdrawal
    crediting non-zero amount to fresh / existing accounts; all six
    pass with identical post-state.
  * `shanghai/eip4895_withdrawals/test_zero_amount_withdrawal` —
    `amount = 0` to a non-existent address; expected post-state has
    no entry (canonical five via create/touch-then-delete; ethrex
    `LEVM` via immutable read + `continue`).
  * `shanghai/eip4895_withdrawals/test_max_withdrawals_per_block` —
    16 withdrawals; verifies `withdrawals_root` MPT-key encoding
    boundary at index `0x10`.

### F-vectors

- **F1 — Post-block ordering observability (CONVERGED on 2026-12-13;
  no longer splits)**:
  - **Pre-state**: Custom genesis with non-canonical predeploy bytecode
    at `0x00000961ef480eb55e80d19ad83579a64c007002` (EIP-7002) that
    executes `SELFBALANCE PUSH0 SSTORE STOP`.
  - **Trigger**: Prague/Osaka block containing a withdrawal `{index: 0,
    validatorIndex: 0, address: 0x00000961ef480eb55e80d19ad83579a64c007002,
    amount: 1_000_000_000}` (1 ETH).
  - **Per-client expected outcome**: In May 2026, `geth` and `ethrex`
    observed pre-withdrawal balance (`0`) while `besu`, `erigon`,
    `revm`/`reth`, and `nethermind` observed `1 ETH`. On 2026-12-13,
    **all six clients** (`geth`, `besu`, `erigon`, `evm2`/`reth`,
    `ethrex`, `nethermind`) apply withdrawals before EIP-7002, so all
    six store `1e18`.
  - **Divergence claim**: None on 2026-12-13 (historic May 2026 split
    eliminated).

- **F2 — ethrex empty-account persistence via zero-amount withdrawal
  (ACTIVE — item #52 surface)**:
  - **Pre-state**: Custom genesis / EF state-test pre-alloc containing
    a pre-existing empty account at `0xaaaa00000000000000000000000000000000aaaa`
    (`nonce = 0`, `balance = 0`, `code = 0x`, `storage = {}`).
  - **Trigger**: Prague/Osaka empty-tx block with a single withdrawal
    `{index: 0, validatorIndex: 0, address: 0xaaaa00000000000000000000000000000000aaaa,
    amount: 0}`.
  - **Per-client expected outcome**:
    - `geth`, `besu`, `erigon`, `evm2`/`reth`, `nethermind` (and
      `ethrex` `guest-program-v2`): touch/increment by `0`, trigger
      EIP-161 empty-account cleanup, and **delete** the account from
      the state trie (`postStateRoot = EmptyRootHash` if it was the
      sole account).
    - `ethrex` (`LEVM` — `execute_block`, `execute_block_pipeline`,
      `PayloadBuilder`, `BlockSimulator`, `tracing`): hits
      `if withdrawal.amount == 0 { db.get_account(address)?; continue; }`
      (`crates/vm/backends/levm/mod.rs:19233-19238`) and even if
      mutated is blocked by `removed = new_state_account.is_empty() &&
      !was_empty` (`crates/vm/levm/src/db/gen_db.rs:2142-2143`), so
      the empty account **persists** in the state trie.
  - **Divergence claim**: `stateRoot` differs (`ethrex` LEVM vs. 5
    canonical clients + `ethrex` `guest-program-v2`).

- **F3 — `amount = 0` to nonexistent address**:
  - **Pre-state**: Empty state; target `0xdead000000000000000000000000000000000001`
    absent.
  - **Trigger**: Withdrawal `{index: 0, validatorIndex: 0, address:
    0xdead...0001, amount: 0}`.
  - **Per-client expected outcome**: All six clients leave the account
    absent (`geth`/`besu`/`erigon`/`evm2`/`nethermind` via
    touch/create-then-EIP-161-drop; `ethrex` `LEVM` via `continue`).
  - **Divergence claim**: None.

- **F4 — Duplicate-address withdrawals (zero + non-zero)**:
  - **Pre-state**: Empty state; target `0xc0ffee0000000000000000000000000000000001`
    absent.
  - **Trigger**: Two withdrawals in the same block to `0xc0ffee...0001`:
    entry 0 with `amount: 0`, entry 1 with `amount: 42`.
  - **Per-client expected outcome**: All six credit `42 × 10^9` wei
    (`0x9c7652400`) and retain the account (`ethrex`'s `amount == 0`
    skip only skips entry 0 and processes entry 1).
  - **Divergence claim**: None.

- **F5 — 16-entry withdrawal MPT-key boundary**:
  - **Pre-state**: Empty state.
  - **Trigger**: 16 withdrawals with indices `0..15` (`0x00`..`0x0f`)
    and list keys `0..15` (plus 17-entry key `0x10` boundary in
    `probe/check_withdrawals.go`). Note: `withdrawals_root` is keyed by
    list position `i` (`0..15` uses `RLP(0..15)`, where `RLP(0) = 0x80`
    and `RLP(15) = 0x0f`, while a 16th/17th element at index `16` =
    `0x10` transitions within single-byte RLP `0x00..0x7f`; comparing
    15-entry vs 16-entry roots verifies the last leaf participates).
  - **Per-client expected outcome**: All six compute identical
    `withdrawals_root`.
  - **Divergence claim**: None.

### Empirical anchor (2026-12-14)

Running the May 2026 probe `items/060/probe/check_withdrawals.go`
unmodified against `vendor/go-ethereum` (`v1.17.11-40-gd8087aba2`)
initially failed to compile because `StateDB.Finalise` changed from
`Finalise(bool)` to `Finalise(params.Rules)`:

```
$ cd vendor/go-ethereum && go run ../../items/060/probe/check_withdrawals.go
# command-line-arguments
../../items/060/probe/check_withdrawals.go:159:14: cannot use true (untyped bool constant) as params.Rules value in argument to s.Finalise
../../items/060/probe/check_withdrawals.go:181:14: cannot use true (untyped bool constant) as params.Rules value in argument to s.Finalise
../../items/060/probe/check_withdrawals.go:206:14: cannot use true (untyped bool constant) as params.Rules value in argument to s.Finalise
```

After updating `items/060/probe/check_withdrawals.go` to pass
`params.Rules{IsEIP158: true}` and adding an explicit **F2** geth
reference check (seeding a pre-existing empty account under
`IsEIP158: false`, applying `AddBalance(addr, 0)` +
`Finalise(params.Rules{IsEIP158: true})`, and verifying deletion back to
`EmptyRootHash`), all 14 checks pass:

```
$ cd vendor/go-ethereum && go run ../../items/060/probe/check_withdrawals.go
[H1] Gwei→Wei conversion: amount × 10^9 in u256, no overflow up to u64::MAX
  PASS params.GWei = 1000000000
  PASS  amount=0 gwei → 0x0 wei
  PASS  amount=1 gwei → 0x3b9aca00 wei
  PASS  amount=32 gwei → 0x773594000 wei
  PASS  amount=32000000000 gwei → 0x1bc16d674ec80000 wei
  PASS  amount=18446744073709551615 gwei → 0x3b9ac9ffffffffffc4653600 wei
  PASS  u64::MAX × 10^9 < 2^128 (= 0x3b9ac9ffffffffffc4653600 wei)

[H3 + F5] withdrawals_root via DeriveSha vs reference MPT, 0x0f→0x10 boundary
  PASS  16-entry withdrawals_root: DeriveSha == reference MPT
         0xa65a67418954d61f8785e9f083873a7c820997d11e2b7f060e6f4d917e7b69a5
  PASS  16-entry root != 15-entry root (0x10 RLP-key entry contributes)
  PASS  empty withdrawals → EmptyRootHash

[F3] amount=0 withdrawal to nonexistent address — no trie entry after Finalise
  PASS  amount=0 to nonexistent: account remains absent (Empty=true)

[F4] duplicate address: zero-amount then non-zero-amount — non-zero credit applied
  PASS  duplicate (0, 42 gwei) → balance = 0x9c7652400 wei (= 42 × 10^9)

[F5'] amount>0 to pre-existing empty account — account retained after Finalise
  PASS  amount=1 gwei to empty: balance=0x3b9aca00 wei, retained

[F2] amount=0 withdrawal to pre-existing empty account — deleted on geth (EIP-161)
  PASS  amount=0 to pre-existing empty: deleted (Exist=false, postRoot=EmptyRootHash)

Done. Checks: 14  Failures: 0
```

## Conclusion

No forking divergence under canonical Prague/Osaka mainnet traffic.
All six clients agree on the `10^9` Gwei→Wei conversion, the 4-field
withdrawal RLP, the `withdrawals_root` MPT formula, and — as of the
2026-12-13 pins — **withdrawals-first post-block ordering** before
EIP-7002/7251 system calls (eliminating the historic May 2026 `geth` /
`ethrex` withdrawals-last split).

One custom-chain divergence remains active (`impact: custom-chain`,
`splits: [ethrex]`): `ethrex`'s `LEVM::process_withdrawals`
(`crates/vm/backends/levm/mod.rs:19233-19238`) short-circuits on
`withdrawal.amount == 0` with an immutable `db.get_account(address)`
read and `continue`, composing with the `gen_db.rs:2142-2143, 2344-2345`
`!was_empty` guard from item #52. Across all `LEVM` execution paths
(`execute_block`, `execute_block_pipeline`, `PayloadBuilder`,
`BlockSimulator`, `tracing`), a zero-amount withdrawal targeting a
pre-existing empty account leaves it in the state trie, whereas `geth`,
`besu`, `erigon`, `evm2`/`reth`, `nethermind` (and `ethrex`'s own
`guest-program-v2` stateless zkVM prover) delete it per EIP-161.
