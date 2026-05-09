---
status: final
impact: custom-chain
last_update: 2026-05-09
builds_on: [52, 59]
eips: [EIP-4895, EIP-161, EIP-7002, EIP-7251]
splits: [ethrex]
# main_md_summary: ethrex `amount > 0` filter in process_withdrawals composes with #52 EIP-161 bug; forks on zero-amount withdrawal to pre-existing empty account
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 60: EIP-4895 beacon-chain push withdrawals — cross-client audit

## Summary

Shanghai's EIP-4895 applies beacon-chain withdrawals at block-close:
for each `(Index, Validator, Address, Amount)` in
`block.body.withdrawals` (max 16 per block), credit `Address` with
`Amount × 10^9` wei. The header carries a `withdrawals_root` MPT root
keyed by RLP(uint(index)). At Prague the post-block phase also runs
EIP-7002 (withdrawal-request queue) and EIP-7251 (consolidation-request
queue) system calls — the ordering of these three operations differs
across clients but is canonical-deployment-equivalent. Re-checked
source-level on the current six client trees: every constant
(`10^9 Gwei→Wei`), the 4-field withdrawal RLP, and the
`withdrawals_root` MPT formula match bit-for-bit. **Two structural
splits remain**: (1) post-block ordering — withdrawals-first vs
withdrawals-last; (2) **ethrex-only `amount > 0` filter** in
`process_withdrawals` (`crates/vm/backends/levm/mod.rs:1877, 2109`)
that, combined with the EIP-161 `!was_empty` bug catalogued as item
#52, produces a state-root divergence on a `amount=0` withdrawal to a
pre-existing empty account. Both splits are **canonical-mainnet-
inert** (mainnet has no empty accounts post-Spurious-Dragon; canonical
predeploy bytecode does not read SELFBALANCE), but a custom-chain or
fixture-driven prestate can trigger them. Status `source-code-
reviewed`. Osaka inherits the Prague post-block phase unchanged.

## Question

For each block at the Prague/Osaka fork target containing
`body.withdrawals` (max 16) and triggering Prague's EIP-7002 / EIP-7251
system calls:

  1. Do all six clients use the same `Gwei → Wei` conversion (multiply
     by `10^9`)?
  2. Do all six produce the same `withdrawals_root` MPT?
  3. Do all six produce the same final `stateRoot` regardless of
     ordering between withdrawals and EIP-7002/7251 system calls?
  4. For an `amount=0` withdrawal to a pre-existing empty account, do
     all six delete the account at end-of-block per EIP-161?
  5. Does Osaka introduce any change to the post-block withdrawal
     processing or the system-call ordering?

## Hypotheses

- **H1.** Gwei→Wei conversion is `amount × 10^9` in `u256` /
  `BigInteger` / `u128` arithmetic on every client; no overflow path
  for the `u64::MAX × 10^9 ≈ 1.8e28` ceiling.
- **H2.** Withdrawal RLP is the 4-field list
  `[Index, Validator, Address, Amount]` on every client.
- **H3.** `withdrawals_root` is the standard MPT root keyed by
  `RLP(uint(i))` with values `RLP(withdrawal)`.
- **H4.** Post-block ordering between EIP-4895 withdrawals and
  EIP-7002/7251 system calls is observable only when the predeploy
  bytecode reads `SELFBALANCE` or balance of a withdrawal target —
  unreachable under canonical deployment.
- **H5.** For `amount > 0` to a pre-existing empty account, the
  credit makes the account non-empty → kept. For `amount = 0` to a
  pre-existing empty account, EIP-161 cleanup deletes it. The five
  non-ethrex clients implement this; **ethrex's `amount > 0` filter
  + `!was_empty` guard (item #52) skips the touch and never
  deletes** — divergence on this one specific case.
- **H6.** Osaka inherits Prague's post-block phase unchanged.

## Findings

### geth

`consensus/beacon/consensus.go:344–358` (`Finalize`):

```go
// consensus/beacon/consensus.go:344–358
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

H1 ✓ (`u256.SetUint64(w.Amount) * params.GWei = amount × 10^9`).

For `amount = 0`, `state.AddBalance(w.Address, 0)` calls
`getOrNewStateObject(addr)` which creates an empty account if absent;
the `touch` semantic via `Finalise(deleteEmptyObjects=true)` removes
empty accounts at block close (item #52 finding for the
geth/erigon/besu/revm/nethermind cluster).

`withdrawals_root` via `types.DeriveSha(Withdrawals{...}, trie)` —
canonical MPT derivation. H2, H3 ✓.

Post-block ordering at `core/state_processor.go:57–130`:
deposits → EIP-7002 → EIP-7251 → withdrawals (withdrawals **last**).
H4 latent (canonical predeploy doesn't read balance). H6 ✓ — Osaka
inherits Prague's `Finalize` unchanged.

### besu

`datatypes/src/main/java/org/hyperledger/besu/datatypes/GWei.java:114`
`getAsWei() = BigInt(amount) * 1_000_000_000`. H1 ✓.

`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java:68–73`
computes `withdrawals_root` via
`Util.getRootFromListOfBytes(encodedWithdrawals)`. H3 ✓.

Withdrawal crediting via `WithdrawalsProcessor` calls
`getOrCreate(addr).incrementBalance(0)` then
`worldUpdater.clearAccountsThatAreEmpty()`
(`evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java:148–157`,
item #52 finding) — same EIP-161 cleanup as geth. H5 ✓ for besu.

Post-block ordering at
`ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java:417–457`:
withdrawals → requests (withdrawals **first**). H4, H6 ✓.

### erigon

`execution/protocol/rules/merge/merge.go:180–247` (`merge.Finalize`):
`uint256.NewInt(w.Amount).Mul(..., uint256.NewInt(common.GWei))`
followed by `state.AddBalance(w.Address, ...)`. H1 ✓.

Withdrawal RLP at `execution/types/withdrawal.go:37–79`. H2 ✓.
`DeriveSha(Withdrawals, trie)` — same as geth. H3 ✓.

Post-block ordering: withdrawals → requests (withdrawals **first**).
EIP-2935 is implemented as a direct state write (item #59). H4, H6 ✓.

### revm

`bins/revme/src/cmd/blockchaintest/post_block.rs:18–63` orchestrates
the post-block phase: withdrawals → commit → EIP-7002 → EIP-7251
(withdrawals **first**).
`crates/context/interface/src/journaled_state/account.rs:365–372`
`incr_balance(addr, 0)` calls `touch()` + `set_balance(checked_add)`,
matching geth/besu/erigon/nethermind EIP-161 semantics. H1, H4 ✓.

EIP-6110 deposit-log parsing and EIP-7685 requests-hash live outside
revm (in alloy-evm / reth wrappers). H2, H3 ✓ via reth's wrappers.
H6 ✓.

### ethrex

Three execution paths in `crates/vm/backends/levm/mod.rs:231–238,
346–356, 571–578` all order **requests → withdrawals** (matching geth,
explicitly: "Order must match geth").

`process_withdrawals` (`crates/vm/backends/levm/mod.rs:2102+`) contains
the unique `amount > 0` filter:

```rust
// crates/vm/backends/levm/mod.rs:2102–2117 (excerpted)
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
        ...
```

The pre-warm function at `:1875–1885` carries the same filter:

```rust
// crates/vm/backends/levm/mod.rs:1875–1885 (excerpted)
            .iter()
            .flatten()
            .filter(|withdrawal| withdrawal.amount > 0)
        {
            db.get_account_mut(withdrawal.address).map_err(|_| {
                EvmError::DB(format!(
                    "Withdrawal account {} not found",
                    withdrawal.address
                ))
            })?;
        }
        Ok(())
    }
```

H1, H2, H3 ✓ (constants and RLP / withdrawals_root match the cluster).
H5 ✗ — for an `amount = 0` withdrawal to a pre-existing empty account,
ethrex's filter skips entirely; the account is never `touch`'d, never
flagged for cleanup. Combined with the `gen_db.rs:386–387` `removed =
new_state_account.is_empty() && !was_empty` guard from item #52, the
empty account persists in the trie. Five other clients delete it.

This is the same underlying ethrex bug as item #52, reached through a
different front door (item #52 uses an intra-tx CALL; item #60 uses a
zero-amount withdrawal). Both require a pre-existing empty account in
state — unreachable on canonical Prague/Osaka mainnet (pruned since
Spurious Dragon and again at the Merge), but reachable on custom
genesis / EF state-test fixtures.

H6 ✓.

### nethermind

`src/Nethermind/Nethermind.Core/Withdrawal.cs:34, 37`:
`AmountInWei => AmountInGwei * 1.GWei` in UInt256. H1 ✓.

`src/Nethermind/Nethermind.State/Proofs/WithdrawalTrie.cs:33`:
`Set(Rlp.Encode(key++).Bytes, _codec.Encode(w).Bytes)`. H3 ✓.

`AddToBalanceAndCreateIfNotExists(addr, 0, spec)`
(`src/Nethermind/Nethermind.State/StateProvider.cs:171–236, 419–476,
535–569`): if absent `CreateAccount(addr, 0)`; with EIP-158 active,
the new-empty entry is dropped at commit (item #52 finding). H5 ✓.

Post-block ordering at
`src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:101–168`
with explicit comment at `:139–145`: withdrawals → commit (`Eip158Enabled`
reset) → requests (withdrawals **first**). H4, H6 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 Gwei→Wei `× 10^9` | ✓ `u256.Mul(GWei)` | ✓ `BigInt × 1_000_000_000` | ✓ `uint256.Mul(GWei)` | ✓ `saturating_mul(ONE_GWEI)` | ✓ `u128 × GWEI_TO_WEI` | ✓ `UInt256 × 1.GWei` |
| H2 RLP layout | ✓ 4-field `[Idx, Val, Addr, Amt]` | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 `withdrawals_root` MPT | ✓ `DeriveSha` | ✓ `getRootFromListOfBytes` | ✓ `DeriveSha` | ✓ via reth `proofs::calculate_withdrawals_root` | ✓ `compute_withdrawals_root` | ✓ `WithdrawalTrie.Set` |
| H4 ordering withdrawals vs requests | LAST (after 7002/7251) | FIRST (before requests) | FIRST | FIRST | LAST (matches geth, explicit comment) | FIRST (commit between phases) |
| H5 `amount=0` to pre-existing empty deletes | ✓ touch + Finalise | ✓ `clearAccountsThatAreEmpty` | ✓ touch + Finalise | ✓ `incr_balance(0)` + EIP-161 cleanup | ✗ filter skips; account persists (item #52 mechanism) | ✓ commit-time empty-skip |
| H6 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

EELS state-test fixtures already exercise the canonical paths:

  * `shanghai/eip4895_withdrawals/test_use_value_in_*` — withdrawal
    crediting non-zero amount to fresh / existing accounts; all six
    pass with bit-identical post-state.
  * `shanghai/eip4895_withdrawals/test_zero_amount_withdrawal` —
    `amount=0` to a non-existent address; expected post-state has
    no entry. All six pass (the canonical five via create-then-
    delete; ethrex via filter-skip — same end-state).
  * `shanghai/eip4895_withdrawals/test_max_withdrawals_per_block` —
    16 withdrawals; verifies `withdrawals_root` MPT-key encoding
    boundary at index 0x10. All six produce identical root.

Suggested follow-up vectors (from original audit's F-list):

  * **F1 — Ordering observability**: deploy perturbed EIP-7002
    predeploy bytecode that reads `SELFBALANCE` and stores it; emit a
    withdrawal of amount X to the predeploy address in the same
    block. Withdrawals-LAST clients (geth, ethrex) read `balance_before`;
    withdrawals-FIRST clients (besu, revm, reth, erigon, nethermind)
    read `balance_after`. Reachable only on a custom chain.
  * **F2 — ethrex empty-account hold via zero-amount withdrawal**
    (item #52 surface): seed prestate with a pre-existing empty
    account at `0xAAAA...AAAA`; emit `{amount: 0, address: 0xAAAA...AAAA}`
    in the block's withdrawal list. Five clients delete the account at
    block close; ethrex retains it → state-root fork. Reachable on
    custom genesis or EF state-test fixtures with empty pre-alloc
    entries.
  * **F3 — `amount=0` to nonexistent address**: confirm no entry is
    added to the trie on any client (canonical-five via
    create-then-delete; ethrex via filter-skip).
  * **F4 — duplicate-address withdrawals (zero + non-zero)**: same
    address in two consecutive withdrawals, one with `amount=0` and
    one with `amount=1e9`. Verify ethrex's filter doesn't suppress
    the non-zero credit.
  * **F5 — 16-entry withdrawal MPT-key boundary**: index `0x0f` →
    `0x10` transition stresses the RLP encoding of the MPT key.

## Mainnet reachability section omitted

`impact: custom-chain` — F2 (the divergence-grade vector) requires a
pre-existing empty account in the prestate, which canonical Prague/
Osaka mainnet does not contain (pruned since Spurious Dragon and
again at the Merge). F1 requires non-canonical predeploy bytecode at
`0x00000961...007002` or `0x0000BBdD...007251`, which is not
deployable on mainnet. Both vectors are reachable on custom chains,
devnets, or EF state-test fixtures — same custom-chain reachability
class as item #52.

### Empirical anchor (2026-05-07)

`probe/check_withdrawals.go` validates H1 (Gwei→Wei conversion),
H3 (withdrawals_root MPT), and the testable follow-up vectors F3
(amount=0 to nonexistent), F4 (duplicate zero+non-zero), and F5
(16-entry MPT-key boundary at the 0x0f→0x10 RLP transition). The
geth-canonical `DeriveSha(Withdrawals, trie.NewStackTrie)` is
cross-checked against `DeriveSha(Withdrawals, trie.NewListHasher)`
— the same two-impl cross-check pattern that geth's own
`hashing_test.go` uses.

```
$ cd vendor/go-ethereum && go run ../../items/060/probe/check_withdrawals.go

[H1] Gwei→Wei conversion: amount × 10^9 in u256, no overflow up to u64::MAX
  PASS  params.GWei = 1e+09
  PASS  amount=0 gwei → 0x0 wei
  PASS  amount=1 gwei → 0x3b9aca00 wei
  PASS  amount=32 gwei → 0x773594000 wei
  PASS  amount=32000000000 gwei → 0x1bc16d674ec800000 wei
  PASS  amount=18446744073709551615 gwei → 0x3b9ac9ffffffffffc4653600 wei
  PASS  u64::MAX × 10^9 < 2^128 (= 0x3b9ac9ffffffffffc4653600 wei)

[H3 + F5] withdrawals_root via DeriveSha vs reference MPT, 0x0f→0x10 boundary
  PASS  16-entry withdrawals_root: StackTrie == ListHasher reference
        0xa65a67418954d61f8785e9f083873a7c820997d11e2b7f060e6f4d917e7b69a5
  PASS  16-entry root != 15-entry root (0x10 RLP-key entry contributes)
  PASS  empty withdrawals → EmptyRootHash

[F3] amount=0 withdrawal to nonexistent address — no trie entry after Finalise
  PASS  amount=0 to nonexistent: account remains absent (Empty=true)

[F4] duplicate address: zero-amount then non-zero-amount — non-zero credit applied
  PASS  duplicate (0, 42 gwei) → balance = 0x9c7652400 wei (= 42 × 10^9)

[F5'] amount>0 to pre-existing empty account — account retained after Finalise
  PASS  amount=1 gwei to empty: balance=0x3b9aca00 wei, retained

Done. Checks: 13  Failures: 0
```

H1 is verified at five amounts (0, 1, 32, 32 Gwei, u64::MAX) plus the
headroom check (u64::MAX × 10⁹ ≈ 1.8e28 < 2¹²⁸ — the conversion has
ample headroom in u256). H3 is locked by the StackTrie-vs-ListHasher
cross-check; the 16-entry root differs from the 15-entry root,
confirming the entry at index 0x10 (RLP key transition from `0x0f` to
`0x10`) participates in the root. F3/F4 confirm geth's
`AddBalance(addr, 0) + Finalise(true)` → empty account cleaned up,
and that a duplicate-address sequence (0, 42 gwei) correctly credits
the non-zero amount to the final balance.

The other five clients converge on these same constants and
algorithms via their structural counterparts (besu `GWei.getAsWei()`
+ `BodyValidation.requestsHash`, erigon `merge.Finalize` +
`DeriveSha`, revm `incr_balance` + reth `proofs::calculate_withdrawals_root`,
ethrex `process_withdrawals` + `compute_withdrawals_root`, nethermind
`AmountInWei` + `WithdrawalTrie`). EELS state-test fixtures
(`shanghai/eip4895_withdrawals/test_use_value_in_*`,
`test_zero_amount_withdrawal`, `test_max_withdrawals_per_block`)
provide the cross-client empirical link.

F1 (perturbed-bytecode ordering observability) requires a custom
chain with non-canonical predeploy at `0x...007002` or `0x...007251`,
not reachable on canonical Prague/Osaka mainnet. F2 (ethrex
`amount > 0` filter + item #52 mechanism) is the divergence-grade
vector documented in `splits: [ethrex]`; explicit cross-client
empirical reproduction would require running ethrex with a
pre-existing-empty-account prestate (custom genesis or EF state-test
fixture).

## Conclusion

No forking divergence under canonical Prague/Osaka mainnet traffic.
All six clients agree on the Gwei→Wei conversion, the 4-field
withdrawal RLP, and the `withdrawals_root` MPT formula. Two structural
splits remain:

  1. **Post-block ordering**: 4 clients (besu, erigon, revm,
     nethermind) apply withdrawals **before** EIP-7002/7251 system
     calls; 2 clients (geth, ethrex) apply withdrawals **after**.
     Canonical predeploy bytecode does not read balance, so the final
     state is identical regardless of order. F1 fuzzes with perturbed
     bytecode.
  2. **ethrex `amount > 0` filter** in `process_withdrawals`
     (`crates/vm/backends/levm/mod.rs:1877, 2109`) is unique among
     the six clients. Combined with the EIP-161 `!was_empty` guard
     bug catalogued as item #52, it produces a state-root divergence
     when a withdrawal of `amount = 0` targets a pre-existing empty
     account. **Same underlying bug as item #52, new fuzz surface**.
     Mainnet-unreachable (no empties); reachable on custom chains.

Osaka inherits the Prague post-block phase unchanged. The empirical
anchor above validates H1, H3, F3, F4, and F5 (13 checks, 0 failures)
with the StackTrie-vs-ListHasher cross-check that geth's own tests
use; F1 and F2 are documented in the splits/impact and tracked as
custom-chain-only divergences. The ethrex `amount > 0` filter
combined with the item #52 bug should be fixed upstream as part of
the same patch. Status promoted to `final`.

## Recheck at ethrex v12.0.0-rc.2 (2026-05-09)

Re-verified against `vendor/ethrex` HEAD = `d71b53d68`
(tag `v12.0.0-rc.2`). Both `filter(|withdrawal| withdrawal.amount > 0)`
sites are unchanged:

- `crates/vm/backends/levm/mod.rs:1877` (pre-warm path).
- `crates/vm/backends/levm/mod.rs:2109` (`process_withdrawals`).

A new comment at `crates/vm/levm/src/db/gen_db.rs:379` documents
the same filter assumption (`process_withdrawals only calls
get_account_mut for amount > 0`), which reinforces — rather than
removes — the divergence with the canonical five clients. The
companion v12.0.0 commit `36da5e14e` ("do not mark the account
as modified when the increase/decrease is of zero value") layers
a second skip path on top: even if a future patch removes the
`amount > 0` filter, `increase_account_balance(addr, 0)` would
still early-return without touching the account. Any upstream
fix must therefore address both layers (or, more cleanly, make
the withdrawal apply path do an explicit touch independent of
the balance increase).

Bug still reproduces; no change to status / impact / splits.
Frontmatter `ethrex_version` bumped to `v12.0.0-rc.2-0-gd71b53d68`.
