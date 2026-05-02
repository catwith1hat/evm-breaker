# Item #96 — Withdrawal to CREATE2'd address in same block (S8.6)

**Status:** no-divergence-on-mainline + **divergence-confirmed** on zero-amount withdrawal to pre-existing empty account (ethrex-only, 5-vs-1) — audited 2026-04-30; re-audited 2026-05-02 with fixtures.

**Builds on:** items #88 (S2.2 SELFDESTRUCT semantics), #95 (S8.7 cross-tx state).

## Question

Composition surface across the EIP-4895 (Shanghai) / EIP-161 specs:

- EIP-4895 introduced beacon withdrawals: validator-controlled balance credits
  applied at the end of every block (post-tx-execution, pre-block-commit). Each
  withdrawal has a `(validator_index, withdrawal_index, address, amount_gwei)`
  tuple. Effect: `state.AddBalance(address, amount_gwei * 1e9)`.
- EIP-161 defines empty accounts: `nonce == 0 && balance == 0 && code == empty`.
  Empty accounts touched by a transaction are cleared at end-of-tx.

The S8.6 surface: contract C is CREATE2'd by tx 1 in block N (with code, balance
B, nonce 1). Block N's withdrawals list includes a withdrawal of amount W gwei
to C's address. Per spec: at block commit, C.balance = B + W*1e9 wei.

Subtle interactions:
1. **Order of operations**: withdrawal processing must happen AFTER all txs
   commit, otherwise the CREATE2 contract isn't visible.
2. **Account creation for fresh addresses**: if no contract exists at the
   withdrawal address, the AddBalance must implicitly create an account.
3. **EIP-161 mid-block clearing**: does the empty-account-clearing rule apply
   to fresh accounts created by withdrawals? Spec is ambiguous.
4. **Zero-amount withdrawals**: edge case where `amount_gwei == 0`. Should the
   account be touched / created at all?

## Hypotheses

- **H1 (order of operations).** All six clients process withdrawals AFTER all
  transactions of the block have been committed. CREATE2 contracts are visible
  to the withdrawal-application loop.
- **H2 (gwei → wei conversion).** All six convert `amount_gwei * 1_000_000_000`
  via the same arithmetic. No overflow at u256 / u128 / BigInt boundaries.
- **H3 (CREATE2'd account receives credit).** Withdrawal to a CREATE2'd
  address correctly accumulates balance: `final_balance = pre_withdrawal_balance + W`.
- **H4 (fresh-address auto-creation).** Withdrawal to an address with no prior
  state record creates a new account with `(balance = W, nonce = 0, code =
  empty, codeHash = keccak(""))`.
- **H5 (EIP-161 not applied to withdrawal-created accounts).** Fresh accounts
  created by withdrawals with `W > 0` are NOT empty (balance > 0) and survive
  block commit.
- **H6 (zero-amount handling).** Zero-amount withdrawals (`W == 0`) may or may
  not touch the destination account. Spec is silent.
- **H7 (CREATE2 + withdrawal-to-same-address atomicity).** No interleaving:
  the CREATE2 contract's state is fully committed before withdrawal application.

## Findings

H1, H2, H3, H4, H5, H7 satisfied across all six clients. **H6 exposes
potential divergence** on zero-amount withdrawals — a rare but reachable edge.

### H1 — order of operations

#### geth (`consensus/beacon/consensus.go:345-358`)

```go
func (beacon *Beacon) Finalize(chain consensus.ChainHeaderReader, header *types.Header, state vm.StateDB, body *types.Body) {
    // ... (PoS check)
    // Withdrawals processing.
    for _, w := range body.Withdrawals {
        amount := new(uint256.Int).SetUint64(w.Amount)
        amount = amount.Mul(amount, uint256.NewInt(params.GWei))
        state.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)
    }
}
```

`Finalize` is called after `ApplyTransaction` for all txs. CREATE2 contracts
from any tx are committed to state before the withdrawal loop runs. ✓ H1.

#### erigon (`execution/protocol/rules/merge/merge.go:180-191`)

```go
if withdrawals != nil {
    if auraEngine, ok := s.eth1Engine.(*aura.AuRa); ok {
        // ... AuRa-specific path
    } else {
        for _, w := range withdrawals {
            amountInWei := new(uint256.Int).Mul(uint256.NewInt(w.Amount), uint256.NewInt(common.GWei))
            state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal)
        }
    }
}
```

Same `AddBalance` pattern as geth. Called after tx loop. ✓ H1, H2.

#### besu (`ethereum/core/.../mainnet/WithdrawalsProcessor.java:28-46`)

```java
public void processWithdrawals(
    final List<Withdrawal> withdrawals,
    final WorldUpdater blockUpdater,
    final Optional<AccessLocationTracker> accessLocationTracker,
    final Optional<BlockAccessListBuilder> blockAccessListBuilder) {
    final WorldUpdater withdrawalsUpdater = blockUpdater.updater();
    for (final Withdrawal withdrawal : withdrawals) {
        final MutableAccount account = withdrawalsUpdater.getOrCreate(withdrawal.getAddress());
        account.incrementBalance(withdrawal.getAmount().getAsWei());
        accessLocationTracker.ifPresent(t -> t.addTouchedAccount(account.getAddress()));
    }
    withdrawalsUpdater.clearAccountsThatAreEmpty();
    accessLocationTracker.ifPresent(...);
    withdrawalsUpdater.commit();
    blockUpdater.commit();
}
```

Called from `AbstractBlockProcessor.java:423` AFTER tx processing. Uses a
nested updater that commits to the block updater. ✓ H1.

**Notable**: line 39 `withdrawalsUpdater.clearAccountsThatAreEmpty()` — explicit
EIP-161-style clearing AFTER withdrawal application. This is the empty-account
clearing surface.

#### nethermind (`Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:25-46`)

```csharp
public void ProcessWithdrawals(Block block, IReleaseSpec spec)
{
    if (!spec.WithdrawalsEnabled) return;
    if (block.Withdrawals is not null)
    {
        Withdrawal[] blockWithdrawals = block.Withdrawals;
        for (int i = 0; i < blockWithdrawals.Length; i++)
        {
            Withdrawal withdrawal = blockWithdrawals[i];
            _stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address, withdrawal.AmountInWei, spec);
        }
    }
}
```

Called after tx processing. Uses explicit `AddToBalanceAndCreateIfNotExists`
which auto-creates accounts. ✓ H1, H4.

**No empty-account clearing after withdrawals** in nethermind. Empty accounts
created by zero-amount withdrawals would persist.

#### ethrex (`crates/vm/backends/levm/mod.rs:1906-1931`)

```rust
pub fn process_withdrawals(
    db: &mut GeneralizedDatabase,
    withdrawals: &[Withdrawal],
) -> Result<(), EvmError> {
    for (address, increment) in withdrawals
        .iter()
        .filter(|withdrawal| withdrawal.amount > 0)  // ← skip zero-amount
        .map(|w| (w.address, u128::from(w.amount) * u128::from(GWEI_TO_WEI)))
    {
        let account = db
            .get_account_mut(address)
            .map_err(|_| EvmError::DB(format!("Withdrawal account {address} not found")))?;
        let initial_balance = account.info.balance;
        account.info.balance += increment.into();
        // ...
    }
    Ok(())
}
```

Called from `payload.rs:475-511` after tx execution. ✓ H1.

**Distinct features:**
1. **Line 1913: `filter(|withdrawal| withdrawal.amount > 0)`** — skips
   zero-amount withdrawals entirely. No account creation, no balance
   touch. **This is the H6 divergence surface.**
2. **Line 1916-1918: `get_account_mut` with map_err on failure** — but
   `get_account_mut` (`db/gen_db.rs:195-199`) uses `load_account` which
   lazy-creates default accounts. Error path is for genuine DB errors,
   not missing addresses. ✓ H4.

#### revm

Revm provides primitives via `system_call.rs` but the withdrawal application
is harness-driven (reth's block processor). Reth uses standard
`AddBalance`-style logic that creates accounts as needed.

### H2 — gwei → wei conversion

All six convert via `amount_gwei * 1_000_000_000`:
- geth: `amount.Mul(amount, uint256.NewInt(params.GWei))` (uint256).
- erigon: `new(uint256.Int).Mul(uint256.NewInt(w.Amount), uint256.NewInt(common.GWei))`.
- besu: `withdrawal.getAmount().getAsWei()` (BigInteger).
- nethermind: `withdrawal.AmountInWei` (UInt256, stored pre-converted).
- ethrex: `u128::from(w.amount) * u128::from(GWEI_TO_WEI)`. **Uses u128**.
- revm: harness-driven, typically u256.

**Subtle: ethrex uses u128 for the conversion.** Max u64 amount × 1e9 =
`(2^64 - 1) * 1e9` ≈ 1.8e28. Fits in u128 (max ≈ 3.4e38). No overflow concern
for any realistic validator balance. ✓ H2.

### H3 — CREATE2 contract receives credit

For `tx 1: CREATE2 → C with code, balance B`, then `withdrawal: address=C,
amount=W`:

- geth/erigon: `state.AddBalance(C, W*1e9)` → C.balance = B + W*1e9. The
  state object for C exists (committed by tx 1 Finalise), is loaded by
  AddBalance, and balance is incremented.
- besu: `withdrawalsUpdater.getOrCreate(C)` returns the existing C (since
  block updater has it from tx 1 commit). `incrementBalance(W*1e9 wei)`.
- nethermind: `AddToBalanceAndCreateIfNotExists(C, W*1e9)` adds without
  creating (C exists).
- ethrex: `db.get_account_mut(C)` returns C's account; `account.info.balance
  += increment`.

All six produce identical post-block state for C. ✓ H3.

### H4 — fresh-address auto-creation

For a withdrawal to a fresh address A (no prior state):

- geth: `state.AddBalance(A, W)`. AddBalance internally calls
  `getOrNewStateObject(A)` which creates A if not present.
- erigon: same pattern via IBS.
- besu: `getOrCreate(A)` explicit — creates A.
- nethermind: `AddToBalanceAndCreateIfNotExists` explicit.
- ethrex: `get_account_mut(A)` lazy-creates via `load_account`.

All six auto-create the account when it doesn't exist. ✓ H4.

### H5 — EIP-161 vs withdrawal-created accounts

For W > 0: account is created with balance > 0, so NOT empty per EIP-161
(empty requires `nonce == 0 && balance == 0 && code == empty`). ✓ H5
preserved.

For W == 0: account would be empty if created. H6 below.

### H6 — zero-amount withdrawal (potential divergence)

Behavior on `withdrawal.amount = 0`:

| Client | Behavior | Resulting state |
|---|---|---|
| geth | `state.AddBalance(A, 0)` — touches account | Account created (empty); persists post-Finalise unless Finalise's `deleteEmptyObjects` clears it. Geth's beacon `Finalize` calls happen at block end (state commit), not per-tx Finalise. **Empty account may persist.** |
| erigon | same as geth | Same behavior. |
| besu | `getOrCreate(A) + incrementBalance(0)` then `clearAccountsThatAreEmpty()` (line 39) | Account created (empty), then **explicitly cleared**. No persistence. |
| nethermind | `AddToBalanceAndCreateIfNotExists(A, 0)` — creates with balance 0 | **Empty account persists** (no post-withdrawal clearing). |
| ethrex | `filter(amount > 0)` skips | **Account NOT touched at all**. |
| revm | harness-driven | reth typically creates if non-zero |

**Three distinct outcomes for zero-amount withdrawals:**
- besu / ethrex: no empty-account in final state (besu via clearing,
  ethrex via skip).
- nethermind: empty-account persists.
- geth / erigon: depends on Finalise timing — if `deleteEmptyObjects` is true
  at block-end, empty account would be cleared; otherwise persists.

**Reachability D** (state test only — real validators don't issue 0-amount
withdrawals, but the spec doesn't forbid them).

If a malformed/synthetic block contains a 0-amount withdrawal to a fresh
address, the state-trie would differ:
- besu / ethrex: no account at A.
- nethermind: empty account at A (with codeHash = keccak("")).

**This is a state-root-divergence vector for zero-amount withdrawals.**

### H7 — atomicity

Withdrawals are processed in a single loop after all txs. There's no
interleaving with tx execution. CREATE2 in tx 1 is fully committed before
the withdrawal loop runs (per the `Finalise` / state-commit order).

A subtle concern: does any client persist tx-level dirty state into the
withdrawal phase? Looking at the order:
1. tx 1 executes, `state.Finalise(true)` called at end of tx (clears empty
   accounts created by tx 1).
2. tx 2 executes, similar.
3. ... all txs done.
4. Withdrawals applied (AddBalance loop).
5. Block-final state commit.

No interleaving. ✓ H7.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 order: withdrawals after txs | ✓ harness | ✓ Finalize | ✓ post-tx loop | ✓ AbstractBlockProcessor | ✓ ProcessWithdrawals | ✓ apply_withdrawals |
| H2 gwei → wei correct | ✓ u256 | ✓ uint256 | ✓ uint256 | ✓ BigInteger | ✓ UInt256 | ✓ u128 |
| H3 CREATE2 + W → balance accumulates | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H4 fresh-address auto-create | ✓ | ✓ getOrNewStateObject | ✓ | ✓ getOrCreate | ✓ AddToBalanceAndCreateIfNotExists | ✓ lazy load_account |
| H5 EIP-161 not applied (W>0) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 zero-amount handling | depends on harness | touches account | touches account | clears empty | persists empty | skips entirely |
| H7 atomicity (post-tx commit) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Fuzzing vectors

### T1 — Mainline CREATE2 + non-zero withdrawal

- **T1.1 (canonical CREATE2 + withdrawal to same address).** Pre-state:
  empty. Block N tx 1 deploys C at salt S via CREATE2 (so address is
  computable). Block N withdrawals list contains `{address: C, amount: 1
  gwei}`. Expected: post-block state has C with `balance = B + 1e9 wei`.
  All six clients should agree.

- **T1.2 (CREATE2 with balance + withdrawal credits same address).**
  Tx 1 deploys C with `value = 1 ETH`. Withdrawal credits 1 gwei (=1e9 wei
  = 1e-9 ETH) to C. Final C.balance = 1 ETH + 1e-9 ETH. All six agree.

- **T1.3 (multiple txs CREATE2 to same address with revert in between).**
  Tx 1 CREATE2 + REVERT → C not deployed. Tx 2 CREATE2 + commit → C
  deployed. Withdrawal to C. Post-block: C exists with balance = B + W.
  Tests cross-tx state isolation.

### T2 — Adversarial probes

- **T2.1 (priority — zero-amount withdrawal to fresh address).**
  Pre-state: empty. No tx in block. Withdrawals list:
  `{address: 0xdead, amount: 0}`. Post-block:
  - **geth / erigon**: AddBalance(0xdead, 0). Account touched. Whether
    persists depends on Finalise's `deleteEmptyObjects`.
  - **besu**: `getOrCreate` then `clearAccountsThatAreEmpty` → no account
    persists.
  - **nethermind**: `AddToBalanceAndCreateIfNotExists` creates empty
    account → persists.
  - **ethrex**: filter skips → no touch, no creation.
  - **revm**: harness-driven.
  - **State-trie divergence**: nethermind has account at 0xdead with
    codeHash = keccak(""); besu / ethrex / others have no account.
  - Reachability D (state test). Highest priority adversarial vector.

- **T2.2 (priority — zero-amount withdrawal to CREATE2-existing address).**
  Tx 1 deploys C. Withdrawal `{C, 0}`. Should be a no-op for balance, but
  may "touch" C. C has code (not empty), so EIP-161 clearing doesn't fire
  even in besu's `clearAccountsThatAreEmpty` (which checks
  `nonce==0 && balance==0 && code==empty`). All six should preserve C
  intact. Verify equal post-block C state.

- **T2.3 (CREATE2 + same-block SELFDESTRUCT + withdrawal to address).**
  Tx 1 deploys C (same-tx-created), tx 2 calls C.selfdestruct (inside
  tx 1, which deletes C at end of tx 1). Withdrawal credits C's address.
  Per spec: at withdrawal time, C is deleted; address is fresh; AddBalance
  creates a new (balance-only) account. All six should agree on new
  account state.

- **T2.4 (multiple withdrawals to same address).** Withdrawals list has
  N entries all with same address (e.g., 16 withdrawals each crediting
  1 gwei to the same address). Post-block balance = pre + N*1e9. Probe
  verifies the loop correctly accumulates.

- **T2.5 (max-u64 amount overflow probe).** Withdrawal amount =
  `u64::MAX` gwei. Conversion to wei: `(2^64 - 1) * 1e9 ≈ 1.8e28`. Fits
  in u128 (ethrex's choice) and u256. No overflow expected. Probe
  verifies the conversion arithmetic.

### T3 — Order-of-operations probes

- **T3.1 (CREATE2 in tx 2 + withdrawal targets address from tx 1's revert).**
  Tx 1 attempts CREATE2 at A but reverts (so A is NOT deployed). Tx 2
  CREATE2 at A succeeds. Withdrawal credits A. Post-block: A exists with
  balance = B + W. Verifies revert-then-deploy correctly clears the
  pre-revert state.

- **T3.2 (transfer to address + withdrawal to same).** Tx 1 transfers V
  to address A (no contract). End-of-block withdrawal credits A with W.
  Post-block: A.balance = V + W. Standard composition.

## Negative controls

- **N1 (no withdrawals in block).** Block has 0 withdrawals. Withdrawal
  loop is empty. State unchanged by withdrawal phase. Trivial baseline.

- **N2 (withdrawal to existing EOA).** Pre-state: A exists with balance B
  (no code). Withdrawal credits A with W. Post: A.balance = B + W. Standard
  case.

- **N3 (multiple txs + multiple withdrawals).** Realistic block with mixed
  txs and withdrawals. Verifies end-to-end correctness.

- **N4 (withdrawal to address with 7702 delegation designator).** A is a
  7702-delegated EOA. Withdrawal credits A. Per spec: AddBalance to A.
  The delegation designator in A's code field doesn't affect balance
  changes. Post: A.balance = B + W, designator intact. Cross-cuts items
  #82, #92.

## Priority fuzz targets

1. **T2.1 (zero-amount withdrawal to fresh address)** — exposes the H6
   divergence. State-trie root differs across clients. Reachability D.

2. **T2.3 (CREATE2 + same-tx SELFDESTRUCT + withdrawal to deleted address)**
   — verifies cross-cut with item #88. The selfdestructed address is
   fresh at withdrawal time; AddBalance should create a new (balance-only)
   account.

3. **T1.1 (canonical CREATE2 + withdrawal)** — basic verification.

4. **T2.5 (max-amount overflow probe)** — verifies arithmetic across
   integer-substrate variations.

## Shared-code risk surface

- **revm and reth**: share withdrawal primitives via reth's block processor.
- **geth and erigon**: independent implementations of the same
  AddBalance pattern. Both use `state.AddBalance(addr, amount, ...)`
  via their respective StateDB / IBS abstractions.
- **besu, nethermind, ethrex**: independent. Three distinct strategies
  for the empty-account question:
  - besu: clear-after.
  - nethermind: persist-empty.
  - ethrex: skip-zero-amount.

The "five distinct empty-account strategies" surface is the most
divergence-prone. For non-zero withdrawals, all converge.

## Conclusion

No active divergence on the mainline S8.6 case (CREATE2 + non-zero
withdrawal): all six clients correctly accumulate balance on the CREATE2'd
account.

**Potential divergence on zero-amount withdrawals to fresh addresses (H6)**:
- besu / ethrex: no empty-account in final state.
- nethermind: empty-account persists.
- geth / erigon: depends on Finalise's `deleteEmptyObjects` at block-end
  (likely true for Spurious Dragon+, so empty-account would be cleared).
- revm: harness-driven.

If the empty-account is cleared in geth/erigon, the divergence is
nethermind-vs-others: nethermind retains the empty account, others don't.
This produces a state-trie root mismatch on zero-amount-withdrawal blocks.

**Reachability**: validators do not issue zero-amount withdrawals on
mainnet. But the consensus spec doesn't forbid them, and a state-test
fixture or adversarial-CL synthetic block could trigger this. Reachability
D (state test) or B (synthetic CL).

No code changes warranted in the mainline path. **Recommend nethermind add
post-withdrawal empty-account clearing** to match besu's pattern, OR
**recommend the spec explicitly mandate zero-amount handling**.

## Recommendations (out of scope)

1. **Spec clarification**: EIP-4895 should explicitly define behavior for
   `amount_gwei == 0` withdrawals (skip vs touch vs create-and-clear).

2. **Nethermind defensive clearing**: add `clearEmptyAccounts()` after
   the withdrawal loop, matching besu's pattern. Defense-in-depth against
   the H6 divergence.

3. **Ethrex zero-amount handling**: the `filter(amount > 0)` is
   spec-permissible but inconsistent with besu's
   "create-then-clear" approach. If the spec is amended to mandate "create
   then clear" semantics, ethrex would need to remove the filter.

4. **EF state-test coverage**: zero-amount withdrawal vectors are absent
   from the standard suite. Adding them would force convergence across
   clients.

---

## Live reproduction (2026-05-02)

Two fixtures in `fixture/`:

### test_zero_amount_withdrawal.json — NEGATIVE RESULT (no divergence)
Fresh-address case: zero-amount withdrawal to an address with no prior state.
**All six clients PASS** — the README's original analysis of nethermind was
incomplete. Nethermind's `StateProvider.Commit` applies EIP-158 at commit time:
`if IsEip158Enabled && account.IsEmpty && !isGenesis → SetState(null)`. The
`ChangeType.New` branch (`StateProvider.cs:561`) explicitly skips writing empty
accounts when EIP-158 is active. So nethermind does NOT persist the zero-balance
account. All clients converge on the empty state root.

### test_preexisting_empty_account_withdrawal.json — REAL DIVERGENCE
Pre-existing empty account + zero-amount withdrawal.

Genesis pre-state: account A = {nonce:0, balance:0, code:0x} (empty but present).
Block 1: withdrawal {A, amount=0}, no transactions. Block stateRoot = empty trie.

| Client | Result | Mechanism |
|---|---|---|
| geth | **PASS** | `AddBalance(A,0)` touches A; `IntermediateRoot Finalise(true)` → A deleted |
| erigon | **PASS** | Same pattern |
| besu | **PASS** | `getOrCreate(A)+incrementBalance(0)+clearAccountsThatAreEmpty()` → A deleted |
| nethermind | **PASS** | `AddToBalance(A,0)` Touch/Update; `Commit: IsEip158&&IsEmpty → SetState(null)` → A deleted |
| revme | **PASS** | harness |
| **ethrex** | **FAIL** — `StateRootMismatch` | `filter(amount > 0)` at `levm/mod.rs:1913` SKIPS A entirely; A never touched; EIP-161 never fires; A remains in trie → different state root |

**Root cause**: ethrex's `process_withdrawals` filters out zero-amount entries
before even loading the account. The EIP-161 empty-account deletion requires the
account to be *touched* first — since ethrex never touches A, the deletion never
fires. All other clients touch A via `AddBalance(A,0)` (or equivalent), which
marks it dirty and causes the EIP-161 cleanup to fire at commit.

**Cross-cut with item #52**: this is the same ethrex `!was_empty` guard divergence
class surfaced via a different code path. Item #52 exposed ethrex retaining
pre-existing empty accounts after transactions; item #96 exposes the same via
zero-amount withdrawals.
