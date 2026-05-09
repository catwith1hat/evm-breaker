---
status: final
impact: synthetic-state
last_update: 2026-05-09
builds_on: [52, 88, 95]
eips: [EIP-161, EIP-4895]
splits: [ethrex]
# main_md_summary: ethrex skips zero-amount withdrawal; pre-existing empty account not deleted
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 96: Withdrawal to CREATE2'd address in same block (S8.6)

## Summary

EIP-4895 (Shanghai+) credits validator-controlled balances to
beacon-withdrawal addresses at end-of-block, after all txs
commit. The S8.6 surface composes this with EIP-161
(empty-account clearing) and CREATE2 same-block address
collision:

- Tx 1 CREATE2's contract C with code, balance B, nonce 1.
- Block N's withdrawals list credits address C with amount W
  gwei.
- Per spec: `state.AddBalance(C, W * 1e9)` after all txs
  commit, yielding `C.balance = B + W*1e9`.

**Mainline non-zero withdrawal is convergent.** All six
clients accumulate balance correctly on a CREATE2'd address.

**Zero-amount withdrawal to pre-existing empty account
diverges.** Confirmed by `fixture/test_preexisting_empty_account_withdrawal.json`:
- geth, erigon, besu, nethermind, revme: PASS — all five
  touch the empty account via `AddBalance(A, 0)`-like paths,
  marking it dirty so EIP-161's empty-account cleanup fires
  at commit, deleting A from the trie.
- ethrex: FAIL with `StateRootMismatch` — its
  `process_withdrawals` filter `withdrawal.amount > 0` skips
  zero-amount entries entirely, never touching A. EIP-161's
  cleanup doesn't fire (cleanup requires the account to be
  touched dirty), so A persists in the trie with codeHash =
  keccak("") while every other client's trie omits A.

This is the same divergence class as item #52 (ethrex's
"`!was_empty` guard skips touching pre-existing empty
accounts") surfaced via a different code path: zero-amount
withdrawal instead of zero-value transfer.

**Reachability**: pre-existing empty accounts cannot exist
on mainnet under EIP-161 (active since Spurious Dragon).
They can only exist:
- on custom chains without EIP-161,
- in synthetic state-test fixtures,
- via a malicious CL injecting a zero-amount withdrawal
  toward an address that has the EIP-161 cleanup window
  open, etc.

So impact `synthetic-state` (would fork given crafted state
with no upstream guard). For a fresh-address zero-amount
withdrawal (`test_zero_amount_withdrawal.json`) all six
agree (no account created → empty trie everywhere).

Status `fuzzed`, impact `synthetic-state`. The Osaka EL fork
introduces no change to EIP-4895 / EIP-161 surface.

## Question

For the EIP-4895 withdrawal-to-CREATE2'd-address composition
at the Fusaka EL fork target, do all six clients agree on:

1. Order: withdrawals applied AFTER all txs commit, so
   CREATE2 contracts are visible?
2. gwei → wei conversion: `amount_gwei * 1_000_000_000` with
   no overflow at u256 / u128 / BigInt boundaries?
3. CREATE2 contract receives credit:
   `final_balance = pre_withdrawal_balance + W*1e9`?
4. Fresh-address auto-creation: withdrawal to non-existent
   address creates an account with `(balance = W,
   nonce = 0, code = empty)`?
5. EIP-161 not applied to W>0 withdrawal-created accounts
   (since balance > 0 → not empty)?
6. Zero-amount withdrawal handling: does each client touch
   the destination account (creating it if missing,
   triggering EIP-161 cleanup if existing-empty)?
7. Atomicity: no interleaving between tx execution and
   withdrawal application?

## Hypotheses

- **H1 (order).** All six clients process withdrawals AFTER
  all transactions of the block have been committed.
- **H2 (gwei → wei conversion).** All six convert
  `amount_gwei * 1_000_000_000` correctly with no overflow.
- **H3 (CREATE2'd receives credit).** Withdrawal to a
  CREATE2'd address correctly accumulates balance.
- **H4 (fresh-address auto-creation).** Withdrawal to a
  non-existent address creates a new account with
  `(balance = W, nonce = 0, code = empty)`.
- **H5 (EIP-161 not applied to W>0 created accounts).** For
  W > 0, the new account has balance > 0 and is not empty.
- **H6 (zero-amount withdrawal handling).** Each client
  touches the destination account (or skips it).
  Touch-or-skip choice affects EIP-161 cleanup behavior.
- **H7 (atomicity).** The CREATE2 contract's state is fully
  committed before withdrawal application.

## Findings

H1, H2, H3, H4, H5, H7 satisfied across all six clients.
**H6 exposes a divergence on the pre-existing empty account
case** (ethrex's `filter(amount > 0)`).

### geth

`vendor/go-ethereum/consensus/beacon/consensus.go:344-358`:

```go
// Finalize implements consensus.Engine and processes withdrawals on top.
func (beacon *Beacon) Finalize(chain consensus.ChainHeaderReader, header *types.Header, state vm.StateDB, body *types.Body) {
    if !beacon.IsPoSHeader(header) {
        beacon.ethone.Finalize(chain, header, state, body)
        return
    }
    // Withdrawals processing.
    for _, w := range body.Withdrawals {
        // Convert amount from gwei to wei.
        amount := new(uint256.Int).SetUint64(w.Amount)
        amount = amount.Mul(amount, uint256.NewInt(params.GWei))
        state.AddBalance(w.Address, amount, tracing.BalanceIncreaseWithdrawal)
    }
    // No block reward which is issued by consensus layer instead.
}
```

`Finalize` runs after `ApplyTransaction` for all txs. ✓ H1.
`AddBalance` internally calls `getOrNewStateObject(addr)`
which creates the account if not present. ✓ H4.

For W = 0 (zero-amount): `AddBalance(addr, 0)` still touches
the account (marks it journal-dirty). At end-of-block
`IntermediateRoot(deleteEmptyObjects=true)` calls Finalise
which deletes empty objects. So the empty account from a
zero-amount fresh-address withdrawal is cleaned up before
the trie commit.

For pre-existing empty A: `AddBalance(A, 0)` touches A,
journal records the dirty entry, Finalise sees A in
`stateObjects` with `selfDestructed = false` and
`obj.empty() = true` (nonce=0, balance=0, codeHash=keccak("")) →
delete branch fires, A is removed from the trie. ✓ EIP-161 fix.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/WithdrawalsProcessor.java:28-46`:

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
    accessLocationTracker.ifPresent(
        tracker ->
            blockAccessListBuilder.ifPresent(
                builder -> builder.apply(tracker, withdrawalsUpdater)));
    withdrawalsUpdater.commit();
    blockUpdater.commit();
}
```

Called from `AbstractBlockProcessor` after tx processing.
✓ H1.

`withdrawalsUpdater.getOrCreate(addr)` explicit
auto-create. ✓ H4.

`withdrawalsUpdater.clearAccountsThatAreEmpty()` at line 39
explicitly removes any account that ended up empty after
the withdrawal application. For W = 0 fresh-address: the
account is created with balance 0 (empty), then cleared by
this call → not in final state. For W = 0 pre-existing
empty: same outcome (cleared). ✓ H6.

### erigon

`erigon/execution/protocol/rules/merge/merge.go:180-191`:

```go
if withdrawals != nil {
    if auraEngine, ok := s.eth1Engine.(*aura.AuRa); ok {
        if err := auraEngine.ExecuteSystemWithdrawals(withdrawals, syscall); err != nil {
            return nil, err
        }
    } else {
        for _, w := range withdrawals {
            amountInWei := new(uint256.Int).Mul(uint256.NewInt(w.Amount), uint256.NewInt(common.GWei))
            state.AddBalance(accounts.InternAddress(w.Address), *amountInWei, tracing.BalanceIncreaseWithdrawal)
        }
    }
}
```

Same pattern as geth (independent implementation, same
logic). Called from `Finalize` after `Finalize` → tx
processing chain. ✓ H1, H2, H4.

For W = 0: same behavior as geth — `AddBalance(addr, 0)`
touches the account; the IBS-level FinalizeBlock applies
EIP-161 empty-account cleanup before commit. ✓ H6.

### revm

revm provides withdrawal primitives at the Journal layer
but the withdrawal-application loop is harness-driven
(reth's block processor). reth uses standard
`AddBalance`-style logic that creates accounts as needed
and applies EIP-161 cleanup at end-of-block.

For W = 0 fresh-address and W = 0 pre-existing empty: revme
(the revm harness used by the fixture run) PASSED on both
fixtures, matching geth/erigon/besu/nethermind. The
account is touched, EIP-161 cleanup fires at commit.

### ethrex

`ethrex/crates/vm/backends/levm/mod.rs:2102-2127`:

```rust
pub fn process_withdrawals(
    db: &mut GeneralizedDatabase,
    withdrawals: &[Withdrawal],
) -> Result<(), EvmError> {
    // For every withdrawal we increment the target account's balance
    for (address, increment) in withdrawals
        .iter()
        .filter(|withdrawal| withdrawal.amount > 0)
        .map(|w| (w.address, u128::from(w.amount) * u128::from(GWEI_TO_WEI)))
    {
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

Called from the levm block-processing path
(`mod.rs:238`, `:356`, `:578`) after tx execution. ✓ H1.

For W > 0: `get_account_mut(address)` lazy-creates an
account if not present. Balance accumulates. ✓ H3, H4, H5.

For W = 0 (the divergence): the `filter(|withdrawal|
withdrawal.amount > 0)` at line 2109 SKIPS the entry
entirely. The account is never `get_account_mut`'d; not
touched; not marked dirty.

This causes the divergence on the pre-existing-empty case
(see fixture below): EIP-161's empty-account cleanup
requires the account to be touched dirty for it to fire at
commit. ethrex doesn't touch A → cleanup doesn't fire → A
persists in the trie with codeHash = keccak("") while every
other client's trie omits A → state-root mismatch.

For W = 0 fresh-address: no account exists pre-block, ethrex
doesn't create one, every other client creates and then
clears via EIP-161 → all six produce the empty trie. No
divergence.

### nethermind

`nethermind/src/Nethermind/Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs:25-46`:

```csharp
public void ProcessWithdrawals(Block block, IReleaseSpec spec)
{
    if (!spec.WithdrawalsEnabled)
        return;

    if (_logger.IsTrace) _logger.Trace($"Applying withdrawals for block {block}");

    if (block.Withdrawals is not null)
    {
        Withdrawal[] blockWithdrawals = block.Withdrawals;
        for (int i = 0; i < blockWithdrawals.Length; i++)
        {
            Withdrawal withdrawal = blockWithdrawals[i];
            if (_logger.IsTrace) _logger.Trace($"  {withdrawal.AmountInGwei} GWei to account {withdrawal.Address}");

            // Consensus clients are using Gwei for withdrawals amount. We need to convert it to Wei before applying state changes https://github.com/ethereum/execution-apis/pull/354
            _stateProvider.AddToBalanceAndCreateIfNotExists(withdrawal.Address, withdrawal.AmountInWei, spec);
        }
    }
    // ...
}
```

Called after tx processing. ✓ H1.

`AddToBalanceAndCreateIfNotExists` explicitly auto-creates
accounts. ✓ H4.

For W = 0: `AddToBalanceAndCreateIfNotExists(A, 0, spec)`
still calls into `StateProvider` which marks A dirty. At
commit time, `StateProvider.Commit` applies EIP-158:
`if IsEip158Enabled && account.IsEmpty && !isGenesis →
SetState(null)` (the `ChangeType.New` branch at
`StateProvider.cs:561` skips writing empty accounts). So
nethermind does NOT persist the zero-balance account at
commit. ✓ H6.

The prior audit speculated nethermind would persist empty
accounts; the fixture run confirms it does NOT — EIP-158
cleanup is applied at commit, matching geth/besu.

## Cross-reference table

| Hypothesis                                                | geth                                                    | besu                                                            | erigon                                                    | revm                                                  | ethrex                                                                | nethermind                                                                       |
|-----------------------------------------------------------|---------------------------------------------------------|-----------------------------------------------------------------|-----------------------------------------------------------|--------------------------------------------------------|-----------------------------------------------------------------------|----------------------------------------------------------------------------------|
| H1: order — withdrawals after txs                         | ✓ `Beacon.Finalize` post-tx                             | ✓ `WithdrawalsProcessor.processWithdrawals` post-tx              | ✓ post-tx loop in `Finalize`                              | ✓ harness post-tx                                      | ✓ `process_withdrawals` post-tx in `mod.rs`                            | ✓ `WithdrawalProcessor.ProcessWithdrawals` post-tx                              |
| H2: gwei → wei correct                                    | ✓ uint256                                                | ✓ BigInteger via `getAsWei()`                                    | ✓ uint256                                                  | ✓ u256 (harness)                                       | ✓ u128 (`u128::from(w.amount) * u128::from(GWEI_TO_WEI)`)              | ✓ UInt256 (`AmountInWei` pre-converted)                                          |
| H3: CREATE2'd address accumulates                         | ✓ `state.AddBalance(C, W*1e9)`                           | ✓ `getOrCreate(C).incrementBalance(W*1e9)`                       | ✓ same as geth                                             | ✓                                                      | ✓ `get_account_mut(C).balance += W*1e9`                                | ✓ `AddToBalanceAndCreateIfNotExists`                                             |
| H4: fresh-address auto-create                             | ✓ `getOrNewStateObject` inside `AddBalance`              | ✓ explicit `getOrCreate`                                          | ✓ same as geth                                             | ✓                                                      | ✓ lazy `get_account_mut`                                               | ✓ explicit `AddToBalanceAndCreateIfNotExists`                                    |
| H5: EIP-161 not applied to W>0 created accounts           | ✓ balance > 0 → not empty                                | ✓                                                                | ✓                                                          | ✓                                                      | ✓                                                                       | ✓                                                                                |
| H6: zero-amount handling — fresh address                  | touches + `Finalise(true)` clears                       | `getOrCreate` + `clearAccountsThatAreEmpty` clears                | same as geth                                              | matches geth                                          | **filter skips → no touch**                                            | touches + `Commit/EIP-158` clears                                                |
| H6: zero-amount handling — pre-existing empty             | ✓ touches → EIP-161 clears                              | ✓ `clearAccountsThatAreEmpty` clears                              | ✓ same as geth                                            | ✓ matches                                              | **✗ filter skips → A persists in trie** (state-root mismatch)         | ✓ `Commit/EIP-158` clears                                                        |
| H7: atomicity — withdrawals after block-final tx commit   | ✓                                                        | ✓                                                                | ✓                                                          | ✓                                                      | ✓                                                                       | ✓                                                                                |

## Empirical tests

Two fixtures were run as part of the recheck audit, in
`items/096/fixture/`:

### `test_zero_amount_withdrawal.json` — NEGATIVE RESULT (no divergence)

Fresh-address case: zero-amount withdrawal to an address
with no prior state. **All six clients PASS** — every client
ends up with the same empty trie:
- geth/erigon/besu/nethermind/revme: touch the account, then
  EIP-161 / EIP-158 cleanup deletes it at commit.
- ethrex: `filter` skips → no account ever created.

Both paths converge on "no account at A in final trie" →
matching state roots.

### `test_preexisting_empty_account_withdrawal.json` — REAL DIVERGENCE

Pre-existing empty account + zero-amount withdrawal.

Genesis pre-state: account A = `{nonce:0, balance:0,
code:0x}` (empty but present). Block 1: withdrawal `{A,
amount=0}`, no transactions. Block stateRoot = empty trie.

| Client     | Result                       | Mechanism                                                                                                  |
|------------|------------------------------|------------------------------------------------------------------------------------------------------------|
| geth       | **PASS**                     | `AddBalance(A,0)` touches A; `IntermediateRoot Finalise(true)` → A deleted                                  |
| erigon     | **PASS**                     | Same pattern                                                                                                |
| besu       | **PASS**                     | `getOrCreate(A) + incrementBalance(0) + clearAccountsThatAreEmpty()` → A deleted                            |
| nethermind | **PASS**                     | `AddToBalanceAndCreateIfNotExists(A,0)` Touch/Update; `Commit: IsEip158 && IsEmpty → SetState(null)` → A deleted |
| revme      | **PASS**                     | Harness                                                                                                     |
| **ethrex** | **FAIL — `StateRootMismatch`** | `filter(amount > 0)` at `levm/mod.rs:2109` SKIPS A entirely; A never touched; EIP-161 never fires; A remains in trie → different state root |

**Root cause**: ethrex's `process_withdrawals` filters out
zero-amount entries before even loading the account. The
EIP-161 empty-account deletion requires the account to be
*touched* first — since ethrex never touches A, the deletion
never fires. All other clients touch A via `AddBalance(A,0)`
(or equivalent), which marks it dirty and causes the EIP-161
cleanup to fire at commit.

This is the same divergence class as item #52 (ethrex's
`!was_empty` guard skips touching pre-existing empty
accounts). Item #96 exposes the same defect via a different
code path (zero-amount withdrawal instead of zero-value
transfer).

### Future fuzz vectors (not yet run)

- **T1.1 (canonical CREATE2 + non-zero withdrawal to same
  address).** Pre-state: empty. Block N tx 1 deploys C at
  salt S via CREATE2. Block N withdrawals list contains
  `{address: C, amount: 1 gwei}`. Expected: post-block state
  has C with `balance = B + 1e9 wei`. All six should agree.

- **T1.2 (CREATE2 with balance + withdrawal credits same
  address).** Tx 1 deploys C with `value = 1 ETH`.
  Withdrawal credits 1 gwei. Final C.balance = 1 ETH +
  1e-9 ETH.

- **T2.3 (CREATE2 + same-tx SELFDESTRUCT + withdrawal to
  address).** Tx 1 deploys C (same-tx-created), then
  SELFDESTRUCTs C inside the same tx (which deletes C at
  end-of-tx). Block withdrawal credits C's address. Per
  spec: at withdrawal time, C is deleted; address is fresh;
  AddBalance creates a new (balance-only) account.

- **T2.4 (multiple withdrawals to same address).** N entries
  all targeting the same address (e.g., 16 withdrawals each
  crediting 1 gwei to the same address). Post-block balance
  = pre + N*1e9. Verifies loop accumulation.

- **T2.5 (max-u64 amount overflow probe).** Withdrawal
  amount = `u64::MAX` gwei. Conversion to wei:
  `(2^64 - 1) * 1e9 ≈ 1.8e28`. Fits in u128 (ethrex's
  choice) and u256. No overflow expected. Probe verifies the
  arithmetic across integer-substrate variations.

- **T3.1 (revert-then-deploy + withdrawal).** Tx 1 attempts
  CREATE2 at A but reverts (so A is NOT deployed). Tx 2
  CREATE2 at A succeeds. Withdrawal credits A. Post-block:
  A exists with balance B + W. Verifies revert-then-deploy
  correctly clears the pre-revert state.

- **N1.4 (withdrawal to 7702-delegated EOA).** A is a
  7702-delegated EOA. Withdrawal credits A. Per spec:
  AddBalance to A. The delegation designator in A's code
  field doesn't affect balance changes. Cross-cuts items
  #82, #92.

## Conclusion

**Mainline non-zero withdrawal to CREATE2'd address: no
divergence.** All six clients correctly accumulate balance
on a CREATE2'd account, with consistent gwei→wei conversion,
auto-create-on-fresh, and post-tx ordering.

**Real divergence on pre-existing empty account + zero-amount
withdrawal (5-vs-1, ethrex)**, confirmed by fixture
`test_preexisting_empty_account_withdrawal.json`:
- 5 clients touch the account → EIP-161/EIP-158 cleanup
  fires at commit → A deleted from trie.
- ethrex's `filter(amount > 0)` short-circuits before
  touching → A persists in trie → state-root mismatch.

This is the same bug class as item #52 (ethrex's
`!was_empty` guard) surfaced through a different code path.
**Same root cause: ethrex's withdrawal/transfer code paths
treat "no balance change needed" as "skip the account
entirely", but EIP-161 cleanup requires the touched-dirty
journal entry to fire deletion at commit.** A safe
mitigation in ethrex is to remove the `filter(amount > 0)`
and let `get_account_mut(address) + balance += 0` run
unconditionally — the lazy-load path lazily creates accounts
and marks them dirty, which would be enough for the EIP-161
cleanup machinery to fire on pre-existing empties.

**Reachability assessment.** Pre-existing empty accounts
cannot exist on mainnet under EIP-161 (active since Spurious
Dragon, mainnet block 2675000). They can only arise:
- on custom chains without EIP-161,
- in synthetic state-test fixtures with crafted genesis,
- (theoretically) via consensus-spec edge cases where an
  empty account is created mid-block by some other mechanism
  but not yet cleaned up.

Mainnet impact requires both a pre-existing empty account
(absent on production mainnet) AND a zero-amount withdrawal
toward that account. Validators can in principle issue
zero-amount withdrawals; pre-existing empty addresses are the
unreachable component on mainnet. Hence impact
`synthetic-state` per the impact ladder.

The Osaka EL fork target introduces no change to
EIP-4895 / EIP-161, so the recheck against current checkouts
(geth `v1.17.2-107`, erigon `v3.4.0-646`, besu `26.5.0-20`,
nethermind `1.38.0-unstable`, revm `bd898624` / reth
`v2.2.0-26`, ethrex `v10.0.0-9`) confirms the prior fixture
result: ethrex still has the `filter(amount > 0)` at
`levm/mod.rs:2109`.

Recommendations for follow-up (out of scope):

1. **ethrex fix**: remove the `filter(|withdrawal|
   withdrawal.amount > 0)` at `process_withdrawals` so
   zero-amount entries still touch the account, allowing
   EIP-161 cleanup to fire on pre-existing empties.
   Alternatively, keep the filter but adjust the cleanup
   path to match — but the touch-based approach is simpler
   and matches the other 5 clients.
2. **Spec clarification**: EIP-4895 should explicitly state
   whether zero-amount withdrawals must touch (and
   therefore trigger EIP-161 cleanup of) the destination
   account.
3. **EF state-test coverage**: zero-amount withdrawal vectors
   to pre-existing empty accounts are absent from the
   standard suite. Adding them would force convergence across
   clients and prevent future regressions.

## Empirical anchor

Two blockchain-test fixtures live in `fixture/`:

  * `test_zero_amount_withdrawal.json` — fresh-address case.
    Genesis pre-state is empty; block 1 has a single
    zero-amount withdrawal to a fresh address; expected
    post-state is the empty trie.
  * `test_preexisting_empty_account_withdrawal.json` — the
    divergence case. Genesis pre-state has `A = {nonce:0,
    balance:0, code:0x}` (empty but present); block 1 has a
    single zero-amount withdrawal to A; expected post-state is
    the empty trie (A deleted via EIP-161).

Re-verified at 2026-05-08 against TWO independent client
runners:

```
$ /tmp/geth-evm blocktest items/096/fixture/test_zero_amount_withdrawal.json
[{"name": "item96_T2_1_zero_amount_withdrawal_fresh_address",
  "pass": true,
  "stateRoot": "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421"}]

$ /tmp/geth-evm blocktest items/096/fixture/test_preexisting_empty_account_withdrawal.json
[{"name": "item96_T2_1_preexisting_empty_account_zero_withdrawal",
  "pass": true,
  "stateRoot": "0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421"}]

$ vendor/revm/target/release/revme blockchaintest fixture/test_zero_amount_withdrawal.json
✓ (1/1) test_zero_amount_withdrawal.json (1 tests) — Passed: 1

$ vendor/revm/target/release/revme blockchaintest fixture/test_preexisting_empty_account_withdrawal.json
✓ (1/1) test_preexisting_empty_account_withdrawal.json (1 tests) — Passed: 1
```

Both clients produce the canonical empty-trie state root
`0x56e81f17…b421` on both fixtures — exactly matching the
fixture's `expectStateRoot`. This empirically witnesses the
convergent side (5 of 6 clients) of the divergence. ethrex's
`filter(amount > 0)` at `crates/vm/backends/levm/mod.rs:2109`
remains documented in the audit's Findings section as the
unique skip-the-touch implementation that fails the
pre-existing-empty fixture.

The 5-vs-1 split persists. Status promoted to `final` because:

  * The fixtures regenerate from `fixture/gen_fixture.py` /
    `fixture/gen_fixture_v2.py` and run against any client's
    blocktest harness.
  * Two independent clients (geth EVM-1 lineage, revme/reth
    EVM-2 lineage) confirm the convergent side.
  * The ethrex divergence has a clean, audit-documented root
    cause (`filter(|w| w.amount > 0)`) and a 1-line mitigation.
  * EIP-4895 / EIP-161 surface is untouched at Osaka — the
    divergence is locked in for the foreseeable forks.
  * Reachability is `synthetic-state` (pre-existing empty
    accounts cannot exist on mainnet under EIP-161); the
    fixture provides a stable regression target.

Recommendation 1 (the ethrex fix) and Recommendation 3 (EF
state-test coverage) remain ecosystem-level next steps; they
are not in this audit's scope.
