---
status: final
impact: none
last_update: 2026-05-05
builds_on: [39, 40, 48]
eips: [EIP-6780]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 49: EIP-6780 same-tx CREATE + SELFDESTRUCT, self-beneficiary

## Summary

Sister item to #48 (external beneficiary) and to #39/#40 (six-client
source audit + Besu in-tree tests). Item #49 is the **self-beneficiary**
variant: an EF state-test fixture
(`items/049/selfdestruct_self_beneficiary.json`) that deploys initcode at
a prefunded future contract address (balance 100 wei), where the
initcode is `ADDRESS; SELFDESTRUCT` — i.e. the contract self-destructs
*to itself*. Per EIP-6780 same-tx-create semantics, the account is
removed end-of-tx and the prefunded balance is **burned** (no
beneficiary receives it; total ETH supply decreases by 100 wei). All six
clients reach the same end-of-tx state along cosmetically different
implementations (no-op self-decrement-then-self-increment + final
zero-set on geth/besu/erigon/ethrex; explicit self-skip + zero-set on
revm/nethermind). Re-checked source-level against the current six client
trees plus geth empirical execution; no divergence; Osaka unchanged.

## Question

Given a tx that does `CREATE` at a prefunded address `A`
(balance 100 wei, empty code, nonce 0) whose initcode is
`ADDRESS; SELFDESTRUCT` (so beneficiary == originator):

  1. Does every client take the EIP-6780 same-tx-create branch?
  2. Does every client correctly **burn** (destroy) the prefunded
     balance — i.e. final balance at `A` is 0 *and* no other account
     received the 100 wei?
  3. Does every client remove `A` end-of-tx?
  4. Does the post-state root match across all six clients?
  5. Are there any cosmetic differences (e.g. balance double-add,
     ordering bugs) that could nonetheless hold algebraically?

## Hypotheses

- **H1.** All six clients detect the same-tx-create marker on `A`,
  triggering the EIP-6780 destruction branch.
- **H2.** Self-beneficiary case: some clients short-circuit the
  balance transfer with an `address != target` guard (revm, nethermind,
  geth, erigon); others perform a no-op self-decrement-then-self-increment
  on the same account object before zeroing (besu, ethrex). Both yield
  the same final state.
- **H3.** Final balance at `A` is 0 (set explicitly to zero before
  end-of-tx removal); no other account is credited.
- **H4.** Post-state root matches in every client.
- **H5.** Osaka does not modify `opSelfdestruct6780` or the EIP-7708
  burn-log gating that is relevant at Amsterdam (which is not yet
  active at Osaka).

## Findings

### geth

`core/vm/instructions.go:908–950` (`opSelfdestruct6780`):

```go
// core/vm/instructions.go:908–950 (excerpted)
newContract = evm.StateDB.IsNewContract(this)
)
// Contract is new and will actually be deleted.
if newContract {
    if this != beneficiary { // Skip no-op transfer when self-destructing to self.
        evm.StateDB.AddBalance(beneficiary, balance, ...)
    }
    evm.StateDB.SubBalance(this, balance, ...)
    evm.StateDB.SelfDestruct(this)
}
```

Explicit `if this != beneficiary` guard skips the AddBalance for the
self case (`:921`); SubBalance still zeroes the source. Net result:
balance burned. H1, H2 (skip variant), H3 ✓.

EIP-7708 burn-log gating at `:933–938`:

```go
// core/vm/instructions.go:933–938
if evm.chainRules.IsAmsterdam && !balance.IsZero() {
    if this != beneficiary {
        evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
    } else if newContract {
        evm.StateDB.AddLog(types.EthBurnLog(this, balance))
    }
}
```

`IsAmsterdam` is false at the active Fusaka EL (Osaka), so no burn log
is emitted; this matches every other client (item #39).

Empirical: geth `evm statetest --dump` against
`selfdestruct_self_beneficiary.json` produces post-state root
`0xa4a813f677d0a158f8adc59ecb6bc12574c6ada314aad0064be9a4e8d9a0d49e`.
Dump shows only 2 accounts (coinbase + sender); `A` with its 100 wei
is gone; no third account credited. Universe-level ETH supply
decreased by 100 wei. H4 ✓.

H5 ✓ — `opSelfdestruct6780` is the Cancun-and-later handler
(`enable6780` in `core/vm/eips.go:332–334`); Osaka inherits it.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:120–144`:

```java
// SelfDestructOperation.java:120–144 (excerpted)
final MutableAccount beneficiaryAccount = getOrCreateAccount(beneficiaryAddress, frame);
...
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Do the "sweep," all modes send all originator balance to the beneficiary account.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);
...
if (willBeDestroyed) {
  frame.addSelfDestruct(originatorAccount.getAddress());
  originatorAccount.setBalance(Wei.ZERO);
}
```

For the self-beneficiary case, `getOrCreateAccount(beneficiaryAddress)`
and `getMutableAccount(originatorAddress)` return the *same*
`MutableAccount` instance (same world updater, same address). The
sequence `decrementBalance(100); incrementBalance(100)` on the same
object is a net no-op (intermediate goes 100 → 0 → 100). Then
`willBeDestroyed = true` (because `wasCreatedInTransaction` is true) →
`setBalance(Wei.ZERO)` finalises. `addSelfDestruct` queues the
deletion. H1, H2 (no-op-then-zero variant), H3 ✓.

H4 confirmed source-level identical to geth's end-state. H5 ✓.

### erigon

`execution/vm/instructions.go:1329–1373` (`opSelfdestruct6780`):

```go
// execution/vm/instructions.go:1345–1353
if newContract { // Contract is new and will actually be deleted.
    ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
    if self != beneficiaryAddr {
        ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
    }
    _, err = ibs.Selfdestruct(self)
    ...
}
```

Same `self != beneficiaryAddr` guard pattern as geth (mirror function
in erigon's instruction set). For the self case: `SubBalance(self, 100)`
zeroes the balance; the AddBalance is skipped; `Selfdestruct(self)`
queues deletion. H1, H2 (skip variant), H3 ✓. Osaka inherits Cancun's
opcode. H5 ✓.

### revm

`crates/context/src/journal/inner.rs:628–717` (`selfdestruct`):

```rust
// crates/context/src/journal/inner.rs:640–648
if address != target {
    // Both accounts are loaded before this point, `address` as we execute its contract.
    // and `target` at the beginning of the function.
    let acc_balance = self.state.get(&address).unwrap().info.balance;

    let target_account = self.state.get_mut(&target).unwrap();
    Self::touch_account(&mut self.journal, target, target_account);
    target_account.info.balance += acc_balance;
}
```

Explicit `address != target` guard skips the credit-to-target step
when self-targeted (line 640). Then the EIP-6780 destroy branch
(`:663–689`) zeroes the source balance and marks for removal:

```rust
// crates/context/src/journal/inner.rs:663–689
let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
    ...
    acc.mark_selfdestructed_locally();
    acc.info.balance = U256::ZERO;
    if target != address {
        self.eip7708_transfer_log(address, target, balance);
    } else {
        self.eip7708_burn_log(address, balance);
    }
    ...
};
```

EIP-7708 burn-log path is gated by `is_cancun_enabled` here — but the
emit-or-suppress decision uses `target == address` to choose
`eip7708_burn_log` vs `eip7708_transfer_log`. The `eip7708_transfer_log`
helper itself is no-op on pre-Amsterdam forks (revm gates the actual
log emission inside the helper based on `cfg.eip7708_*` flags). H1, H2
(skip variant), H3 ✓.

H5 ✓ — Osaka inherits Cancun's `selfdestruct`.

### ethrex

`crates/vm/levm/src/opcode_handlers/system.rs:596–611`:

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:596–611
// [EIP-6780] - SELFDESTRUCT only in same transaction from CANCUN
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;

    if vm.substate.is_account_created(&to) {
        // If target is the same as the contract calling, Ether will be burnt.
        vm.get_account_mut(to)?.info.balance = U256::zero();
        ...
        vm.substate.add_selfdestruct(to);
    }
    ...
}
```

`vm.transfer(to, beneficiary, balance)` is unconditional. For the
self case (`to == beneficiary`), `transfer`
(`crates/vm/levm/src/db/gen_db.rs:600–612`) does
`decrease_account_balance(from, value)` followed by
`increase_account_balance(to, value)` on the *same* account — net
no-op (intermediate 100 → 0 → 100). The inner branch then sets
`get_account_mut(to)?.info.balance = U256::zero()` unconditionally,
forcing 0. `add_selfdestruct(to)` queues removal. The inline comment
"If target is the same as the contract calling, Ether will be burnt."
explicitly documents the burn semantic. H1, H2 (no-op-then-zero
variant), H3 ✓. H5 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:230–273`:

```csharp
// EvmInstructions.ControlFlow.cs:230–273 (excerpted)
Address executingAccount = vmState.Env.ExecutingAccount;
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
if (!selfdestructOnlyOnSameTx || createInSameTx)
    vmState.AccessTracker.ToBeDestroyed(executingAccount);
...
if (!inheritorAccountExists)
{
    state.CreateAccount(inheritor, result);
}
else if (!inheritor.Equals(executingAccount))
{
    state.AddToBalance(inheritor, result, spec);
}

if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
    goto Stop;

vm.AddSelfDestructLog<TEip8037, TEip7708>(executingAccount, inheritor, result);

state.SubtractFromBalance(executingAccount, result, spec);
```

For the self-beneficiary same-tx-create case:

  * `createInSameTx == true` → `ToBeDestroyed(executingAccount)`.
  * `inheritorAccountExists` is true (the account exists with 100 wei).
  * `inheritor.Equals(executingAccount)` is true → the
    `AddToBalance(inheritor, result, spec)` branch is **skipped**
    (line 260's `else if (!inheritor.Equals(executingAccount))`).
  * `selfdestructOnlyOnSameTx && !createInSameTx && …` is false (since
    `createInSameTx == true`) → does *not* `goto Stop`.
  * `SubtractFromBalance(executingAccount, result, spec)` zeroes the
    source.

Net result: balance burned, account marked for removal. H1, H2 (skip
variant), H3 ✓. Osaka unchanged. H5 ✓.

The earlier worklog concern ("nethermind's `ApplyBalanceChanges` could
order differently for self-to-self") is addressed: nethermind's
self-inheritor path skips the AddToBalance entirely, avoiding any
ordering hazard.

## Cross-reference table

| Client | H1 same-tx flag detected | H2 self-beneficiary path | H3 final source balance = 0 | H4 post-state root | H5 Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `IsNewContract` | skip (explicit `this != beneficiary` guard) | ✓ `SubBalance(this, 100)` | ✓ `0xa4a813f6…d49e` (empirical) | ✓ |
| besu | ✓ `wasCreatedInTransaction` | no-op-then-zero (same `MutableAccount` instance) | ✓ `setBalance(Wei.ZERO)` | ✓ source-equiv to geth | ✓ |
| erigon | ✓ `IsNewContract` | skip (`self != beneficiaryAddr`) | ✓ `SubBalance(self, 100)` | ✓ source-equiv | ✓ |
| revm | ✓ `acc.is_created_locally` | skip (`if address != target`) + EIP-7708 burn-log branch when relevant | ✓ `acc.info.balance = U256::ZERO` | ✓ source-equiv | ✓ |
| ethrex | ✓ `is_account_created` | no-op-then-zero (`transfer` on same account + explicit `balance = U256::zero()`) | ✓ unconditional zero-set | ✓ source-equiv | ✓ |
| nethermind | ✓ `CreateList.Contains` | skip (`!inheritor.Equals(executingAccount)`) | ✓ `SubtractFromBalance` | ✓ source-equiv | ✓ |

## Empirical tests

State-test fixture: `items/049/selfdestruct_self_beneficiary.json`.

  * Pre-state: target `0x6295ee1b4f6dd65047762f924ecd367c17eabf8f`
    (sender + nonce 0) seeded with 100 wei / empty code / nonce 0.
  * Tx: CREATE with initcode `0x30ff` (`ADDRESS; SELFDESTRUCT`), so
    beneficiary equals the freshly-created contract address.
  * Expected post-state root (Prague):
    `0xa4a813f677d0a158f8adc59ecb6bc12574c6ada314aad0064be9a4e8d9a0d49e`.

Empirical results:

  * **geth** (`evm statetest --dump`): post-state root matches the
    fixture's expected hash; dump shows only coinbase + sender; the
    100-wei target is gone; no third account credited (confirmed
    universe-level supply decrease).
  * **besu / nethermind / reth / erigon / ethrex**: source-level
    analysis above confirms identical end-state semantics, with the
    explicit-skip vs no-op-then-zero distinction noted. Functionally
    subsumed by item #39 (six-client source audit) and item #40 (Besu
    in-tree parametric test that exercises `originator == beneficiary`).

Differential vector seed: this fixture is the canonical EIP-6780
self-burn test for the differential fuzzer.

## Conclusion

No divergence. All six clients implement EIP-6780 same-tx-create +
SELFDESTRUCT-to-self correctly, burning the prefunded balance and
removing the contract end-of-tx. Two structural patterns converge on
the same end-state:

  * **Skip variant** (geth, erigon, revm, nethermind): explicit
    `address != beneficiary` (or equivalent) guard skips the
    AddBalance to the beneficiary, so only the source is zeroed.
  * **No-op-then-zero variant** (besu, ethrex): a self-decrement
    immediately followed by a self-increment is a net no-op on the
    same account object, then a final `setBalance(0)` /
    `balance = U256::zero()` enforces the burn.

Both paths are algebraically equivalent and produce the same
post-state. EIP-7708 burn-log emission is Amsterdam-gated and inactive
at the current Fusaka EL target. Osaka adds no change to
`opSelfdestruct6780` or the burn-log paths. This item, together with
#39, #40, #48, closes the EIP-6780 audit cluster; the fixture remains a
useful CTF-style differential vector seed.
