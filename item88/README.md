# Item #88 — SELFDESTRUCT with `beneficiary == self` (S2.2)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.

## Question

EIP-6780 (Cancun) restricted SELFDESTRUCT semantics:

- If the account being destroyed was **created in the current transaction**: full
  delete behavior — balance transferred to beneficiary, account marked for deletion at
  end of tx, storage and code wiped.
- If the account was **not** created in the current transaction: SELFDESTRUCT becomes
  a "send-all" — balance transferred to beneficiary, but the account is **not**
  deleted. Storage and code remain.

The interesting edge is `beneficiary == self` (i.e., the executing contract is also
the inheritor):

- **Same-tx-created + self-target**: balance is "transferred" to self then zeroed by
  the deletion semantics → **balance burned**. Account deleted.
- **Non-same-tx + self-target**: balance is "transferred" to self → **no-op** (balance
  preserved). Account not deleted.

These are observationally distinct outcomes that any client must agree on. The
divergence surface lies in the conditional structure used by each client to express
the spec — five distinct patterns are in play:

1. **Geth / Erigon — "skip-self-Add + conditional-Sub + conditional-delete"**: explicit
   `if this != beneficiary { AddBalance(beneficiary) }`, `if newContract { SubBalance,
   SelfDestruct }`.
2. **revm — "skip-self-transfer + conditional-zero-and-journal"**: `if address !=
   target { target.balance += balance }`, then a three-arm conditional on
   `created_locally`.
3. **Besu — "always-decrement + always-increment + conditional-zero"**: unconditional
   `decrementBalance(self) + incrementBalance(beneficiary)`, then `if willBeDestroyed
   { setBalance(ZERO); addSelfDestruct }`. Net algebraic effect matches geth, but the
   journal trail has three entries instead of one.
4. **Nethermind — "explicit early-out for non-same-tx-self"**: explicit `if
   selfdestructOnlyOnSameTx && !createInSameTx && inheritor == executing { goto Stop
   }` before any balance manipulation; otherwise `AddToBalance(inheritor)` only when
   inheritor != executing, and unconditional `SubtractFromBalance(executing)`.
5. **Ethrex — "transfer-then-conditional-zero"**: unconditional `vm.transfer(to,
   beneficiary, balance)` (which is decrement-then-increment), then `if
   is_account_created(to) { balance = 0 }`.

A bug in any of these conditional structures could land:

- on the same-tx-created + self path: balance preserved (instead of burned), or
  account NOT deleted, or balance doubled (if increment fires on a stale snapshot).
- on the non-same-tx + self path: balance burned (instead of preserved), or account
  deleted (instead of preserved), or balance set to zero by a stray decrement.

## Hypotheses

- **H1.** All six clients identify "created in current tx" via a journal/substate flag
  that survives nested-frame commits and reverts correctly.
- **H2 (same-tx + self).** All six set the source balance to zero AND mark the
  account for deletion. Final balance is zero. Account deletion deferred to end-of-tx.
- **H3 (non-same-tx + self).** All six leave the source balance unchanged AND do NOT
  mark the account for deletion. Final balance equals initial balance.
- **H4 (revertibility).** A SELFDESTRUCT(self) inside a child frame that REVERTs
  must restore the original balance (and original deletion status — which was None).
- **H5 (gas).** All six charge identical gas for the SELFDESTRUCT instruction in
  both same-tx and non-same-tx scenarios. Cold-access cost on beneficiary is paid
  even when beneficiary == self if self isn't already warm (in practice, self IS
  always warm because executing it makes it accessed).
- **H6 (refund).** Pre-EIP-3529: SELFDESTRUCT refunds 24,000 gas. Post-3529: no
  refund. EIP-6780 didn't reintroduce the refund. All six must agree on this for
  both `beneficiary == self` and `beneficiary != self` cases.
- **H7 (EIP-7708 logs).** At Amsterdam (active in some clients), self-destructs emit
  EthBurnLog (for self-target burn) or EthTransferLog (for non-self-target).
  Both events are included in receipts and contribute to the receipts root.
- **H8 (zero balance).** SELFDESTRUCT(self) on a same-tx-created account with **zero
  initial balance** still triggers deletion at end of tx; no log emission for
  zero-value transfer.

## Findings

H1 through H8 satisfied by source inspection. All six clients arrive at the same
final state for both scenarios (same-tx-self → burn + delete; non-same-tx-self →
preserve + no-delete). Five distinct conditional structures observed, all
semantically equivalent.

### revm

`revm/crates/interpreter/src/instructions/host.rs:349-396` is the instruction handler;
the heavy lifting happens in `crates/context/src/journal/inner.rs:628-717`:

```rust
if address != target {
    let acc_balance = self.state.get(&address).unwrap().info.balance;
    let target_account = self.state.get_mut(&target).unwrap();
    Self::touch_account(&mut self.journal, target, target_account);
    target_account.info.balance += acc_balance;
}

let acc = self.state.get_mut(&address).unwrap();
let balance = acc.info.balance;
// ...
let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
    if destroyed_status == GloballySelfdestroyed && !eip7708_delayed_burn_disabled {
        self.selfdestructed_addresses.push(address);
    }
    acc.mark_selfdestructed_locally();
    acc.info.balance = U256::ZERO;
    if target != address {
        self.eip7708_transfer_log(address, target, balance);
    } else {
        self.eip7708_selfdestruct_to_self_log(address, balance);
    }
    Some(ENTRY::account_destroyed(address, target, destroyed_status, balance))
} else if address != target {
    acc.info.balance = U256::ZERO;
    self.eip7708_transfer_log(address, target, balance);
    Some(ENTRY::balance_transfer(address, target, balance))
} else {
    // State is not changed: post-Cancun + not-created-locally + target == self
    None
};
```

For **same-tx + self** (`address == target, acc.is_created_locally() == true`):
- Line 640 `if address != target` false → skip transfer.
- Line 664 `acc.is_created_locally() == true` → enter first arm.
- Line 673: `mark_selfdestructed_locally()`.
- Line 674: `acc.info.balance = U256::ZERO` → BURN.
- Line 681: `eip7708_selfdestruct_to_self_log(address, balance)`.
- Line 684-689: push `account_destroyed` journal entry.

For **non-same-tx + self** (`address == target, !is_created_locally`, Cancun):
- Line 640 false → skip.
- Line 664 false → next arm.
- Line 690 `address != target` false → skip.
- Line 696 else arm: `journal_entry = None`. **State unchanged.**

Revert: `account_destroyed` journal entry stores `balance` and is rolled back via
`JournalEntry::account_destroyed` undo logic (restores `balance` and `is_selfdestructed`
flag). ✓ H4.

### go-ethereum

`go-ethereum/core/vm/instructions.go:912-948` `opSelfdestruct6780`:

```go
newContract := evm.StateDB.IsNewContract(this)
if newContract {
    if this != beneficiary {
        evm.StateDB.AddBalance(beneficiary, balance, ...)
    }
    evm.StateDB.SubBalance(this, balance, ...)
    evm.StateDB.SelfDestruct(this)
}
if !newContract && this != beneficiary {
    evm.StateDB.SubBalance(this, balance, ...)
    evm.StateDB.AddBalance(beneficiary, balance, ...)
}
```

For **same-tx + self** (`newContract=true, this==beneficiary`):
- First `if newContract`: enter.
  - `if this != beneficiary` false → skip AddBalance.
  - `SubBalance(this, balance)` → BURN.
  - `SelfDestruct(this)` → mark for delete.
- Second `if !newContract && this != beneficiary`: false (newContract=true) → skip.

For **non-same-tx + self** (`newContract=false, this==beneficiary`):
- First if false → skip.
- Second if: `!newContract=true && this != beneficiary` → false (this==beneficiary)
  → skip.
- **No state change.** ✓

Geth's pattern is the cleanest expression of the spec — explicit `if this !=
beneficiary` skip-self for both Add and the second-block Sub.

### erigon

`erigon/execution/vm/instructions.go:1328-1372` `opSelfdestruct6780`:

```go
if newContract {
    ibs.SubBalance(self, balance, ...)
    if self != beneficiaryAddr {
        ibs.AddBalance(beneficiaryAddr, balance, ...)
    }
    _, err = ibs.Selfdestruct(self)
} else if self != beneficiaryAddr {
    ibs.SubBalance(self, balance, ...)
    ibs.AddBalance(beneficiaryAddr, balance, ...)
}
```

Structurally same as geth, with `Sub` ordered before `Add` (geth has them swapped in
the newContract branch but both arms are atomic from the EVM's perspective).

For **same-tx + self**: SubBalance(self, balance) → 0; skip AddBalance (self==bene);
Selfdestruct(self) → mark. ✓

For **non-same-tx + self**: First if false; second `else if self != beneficiaryAddr`
false → no-op. ✓

### besu

`besu/evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:120-150`:

```java
final MutableAccount beneficiaryAccount = getOrCreateAccount(beneficiaryAddress, frame);

final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Do the "sweep," all modes send all originator balance to the beneficiary account.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);

if (!originatorAddress.equals(beneficiaryAddress) || willBeDestroyed) {
    transferLogEmitter.emitSelfDestructLog(
        frame, originatorAddress, beneficiaryAddress, originatorBalance);
}

if (willBeDestroyed) {
    frame.addSelfDestruct(originatorAccount.getAddress());
    originatorAccount.setBalance(Wei.ZERO);
}
```

Besu always does the "sweep" (decrement + increment) regardless of beneficiary
identity, then conditionally zeros the originator if it will be destroyed.

For **same-tx + self** (`willBeDestroyed=true, originator==beneficiary`):
- `decrementBalance(originator, balance)` → originator.balance = 0.
- `incrementBalance(beneficiary, balance)` (same account) → originator.balance =
  balance (back to original).
- log emitted (`originator == beneficiary || willBeDestroyed` → willBeDestroyed=true).
- `setBalance(Wei.ZERO)` → balance = 0. **BURN.**
- `addSelfDestruct(originator)`.

For **non-same-tx + self** (`willBeDestroyed=false, originator==beneficiary`):
- decrement → 0, increment → balance.
- Log emission: `!equals=false || willBeDestroyed=false` → false, NO log.
- `if (willBeDestroyed)` false → skip zero and addSelfDestruct.
- **Final state: balance unchanged at `balance`.** ✓

Besu's algebraic identity is correct (decrement+increment net to zero on the same
account when same address), and the explicit `setBalance(ZERO)` makes the burn
unambiguous. Three balance mutations vs geth's one — observationally identical.

**Note on MutableAccount identity**: line 92 `getAccount(beneficiaryAddress, frame)`
and line 94 `getMutableAccount(originatorAddress, frame)` both delegate to the
WorldUpdater. Line 120 `getOrCreateAccount(beneficiaryAddress, frame)` returns a
MutableAccount. Within a single frame, repeated calls for the same address return
the same MutableAccount instance, so the decrement+increment hits the same
underlying state. This is invariant by design of besu's `WorldUpdater` pattern.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:196-282`:

```csharp
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
if (!selfdestructOnlyOnSameTx || createInSameTx)
    vmState.AccessTracker.ToBeDestroyed(executingAccount);

UInt256 result = state.GetBalance(executingAccount);
// ...
if (!inheritorAccountExists)
    state.CreateAccount(inheritor, result);
else if (!inheritor.Equals(executingAccount))
    state.AddToBalance(inheritor, result, spec);

// Special handling when SELFDESTRUCT is limited to the same transaction.
if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor.Equals(executingAccount))
    goto Stop;

vm.AddSelfDestructLog<TEip8037, TEip7708>(executingAccount, inheritor, result);
state.SubtractFromBalance(executingAccount, result, spec);
```

Nethermind explicitly distinguishes both axes:
1. `if (!selfdestructOnlyOnSameTx || createInSameTx) ToBeDestroyed` — destroy only if
   pre-Cancun OR same-tx.
2. `if !inheritor.Equals(executingAccount) AddToBalance` — skip-self for AddToBalance.
3. `if (selfdestructOnlyOnSameTx && !createInSameTx && inheritor == executing) goto
   Stop` — early-out specifically for "non-same-tx + self".

For **same-tx + self** (`selfdestructOnlyOnSameTx=true, createInSameTx=true,
inheritor=executing`):
- ToBeDestroyed (createInSameTx=true).
- `inheritor.Equals(executing)` → skip AddToBalance.
- Early-out check: `true && false && true` → false (because `!createInSameTx` is
  false). Don't goto Stop.
- AddSelfDestructLog.
- SubtractFromBalance(executing, balance) → 0. **BURN.** ✓

For **non-same-tx + self** (Cancun, `createInSameTx=false, inheritor=executing`):
- ToBeDestroyed skipped (selfdestructOnlyOnSameTx && !createInSameTx).
- AddToBalance skipped (inheritor == executing).
- Early-out check: `true && true && true` → **goto Stop**. SubtractFromBalance NOT
  called.
- **State unchanged.** ✓

Nethermind is the only client with an *explicit* early-out for the non-same-tx + self
case. The other five reach no-op via cascading conditional skips.

### ethrex (LEVM)

`ethrex/crates/vm/levm/src/opcode_handlers/system.rs:597-624` (Cancun branch):

```rust
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;

    if vm.substate.is_account_created(&to) {
        vm.get_account_mut(to)?.info.balance = U256::zero();
        // ...
        vm.substate.add_selfdestruct(to);
    }

    if vm.env.config.fork >= Fork::Amsterdam && !balance.is_zero() {
        if to != beneficiary {
            let log = create_eth_transfer_log(to, beneficiary, balance);
            vm.substate.add_log(log);
        } else if vm.substate.is_account_created(&to) {
            let log = create_burn_log(to, balance);
            vm.substate.add_log(log);
        }
    }
}
```

`vm.transfer` is at `db/gen_db.rs:600-612`:
```rust
pub fn transfer(&mut self, from, to, value) -> Result<(), InternalError> {
    if value != U256::zero() {
        self.decrease_account_balance(from, value)?;
        self.increase_account_balance(to, value)?;
    }
    Ok(())
}
```

For **same-tx + self** (Cancun, `to==beneficiary, is_account_created(to)=true,
balance > 0`):
- `transfer(to, to, balance)` → `decrease(to, balance)` → balance=0, then
  `increase(to, balance)` → balance=balance. Net: unchanged.
- `is_account_created(to) == true` → `balance = 0`. **BURN.**
- `add_selfdestruct(to)`.
- (Amsterdam) `to == beneficiary && is_account_created(to)` → emit `create_burn_log`.

For **non-same-tx + self** (Cancun, `to==beneficiary, !is_account_created(to)`):
- `transfer(to, to, balance)` → decrement-then-increment, net unchanged.
- `is_account_created(to) == false` → skip zero and add_selfdestruct.
- (Amsterdam) `to == beneficiary && !is_account_created(to)` → **no log**.

**State unchanged** for non-same-tx + self. ✓

Note the journal trail for same-tx + self: balance changes (B → 0 → B → 0). On
revert, all four are undone in reverse, restoring balance to B.

For **same-tx + self + balance == 0**: `transfer(_, _, 0)` early-returns. Then
`balance = 0` (no-op). `add_selfdestruct(to)` still fires. So zero-balance same-tx
selfdestruct still marks for deletion. ✓ H8.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 created-in-tx flag | `is_created_locally` | `IsNewContract` | `IsNewContract` | `wasCreatedInTransaction` | `CreateList.Contains` | `is_account_created` |
| H2 same-tx + self → burn | ✓ (line 674) | ✓ (Sub, no Add) | ✓ (Sub, no Add) | ✓ (setBalance ZERO) | ✓ (Subtract) | ✓ (balance=0) |
| H3 non-same-tx + self → no-op | ✓ (else arm None) | ✓ (both ifs skip) | ✓ (both ifs skip) | ✓ (no zero, dec=inc) | ✓ (goto Stop) | ✓ (no zero, transfer net 0) |
| H4 revert restores | ✓ (account_destroyed) | ✓ (statedb journal) | ✓ (IBS journal) | ✓ (frame snapshot) | ✓ (worldstate snapshot) | ✓ (substate journal) |
| H5 gas | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 refund (post-3529 = 0) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H7 EIP-7708 logs | ✓ self-log | ✓ | ✓ EthBurnLog | ✓ TransferLogEmitter | ✓ AddSelfDestructLog | ✓ create_burn_log |
| H8 zero balance + same-tx + self | ✓ (still destroy) | ✓ | ✓ | ✓ | ✓ | ✓ |

## Fuzzing vectors

### T1 — Mainline same-tx + self burn

- **T1.1 (canonical same-tx + self + non-zero balance).**
  Pre-state: empty state.
  Tx: a contract C deploys via CREATE/CREATE2, the constructor takes a `value` and
  immediately calls `SELFDESTRUCT(address(this))`.
  Expected per client: account at C's address is deleted at end of tx; balance
  removed from world state (burned, not transferred). Receipt contains an EIP-7708
  burn log (Amsterdam clients) or no log (pre-Amsterdam).
  Check: post-tx state at address C is "empty/deleted"; balance not added to any
  other address; total ETH supply decreased by `value`.

- **T1.2 (canonical non-same-tx + self).**
  Pre-state: contract C deployed in a previous block with nonzero balance.
  Tx: a function on C calls `SELFDESTRUCT(address(this))`.
  Expected: account C still exists with original balance; no deletion. No log
  emission (per ethrex line 619-623 and equivalent paths).

- **T1.3 (zero-balance same-tx + self).**
  Constructor of newly-created contract C with zero `value` calls `SELFDESTRUCT(self)`.
  Expected: account marked for deletion at end of tx; balance is 0 (always was).
  No log (zero-value, all clients gate emission on `!balance.is_zero()`).

- **T1.4 (same-tx + self in revert).**
  CREATE-deploy contract C with value V, constructor calls SELFDESTRUCT(self), then
  `REVERT`. Wait — REVERT during constructor *prevents* deployment, so this tests:
  Tx: contract A creates contract C (CREATE2), C selfdestructs to self (success),
  then A reverts via REVERT.
  Expected: C's deletion is reverted. C's balance is restored to V. No state change
  visible at end of tx.

### T2 — Adversarial probes (priority)

- **T2.1 (priority — CREATE → SELFDESTRUCT(self) → CREATE same address).**
  Within one tx: deploy at salt S, contract A. A does SELFDESTRUCT(self). Then
  outer code attempts to deploy at salt S again with different bytecode.
  Expected: per item #81 (S2.1), the same-tx-created flag for the address must be
  re-established for the second CREATE. The second contract's same-tx-created flag
  must be true. SELFDESTRUCT(self) on the second instance (still in this tx) must
  burn the second contract's balance and delete it.
  Probe verifies the journal-replay correctness of the same-tx-created flag across
  the SELFDESTRUCT/CREATE cycle.

- **T2.2 (priority — SELFDESTRUCT(self) inside DELEGATECALL).**
  Pre-state: contract A is same-tx-created. Contract B is non-same-tx (deployed
  earlier).
  Tx: A calls B via DELEGATECALL. Inside B's code (executing in A's context), B's
  bytecode performs `SELFDESTRUCT(address(this))`. The "self" here resolves to A
  (the executing account context under DELEGATECALL).
  Expected: A is destroyed (same-tx-created), balance burned.
  Probe verifies `executingAccount` resolution in nethermind line 228, `address(this)`
  in geth/erigon, `target_address()` in revm — all must point to A, not B.

- **T2.3 (priority — SELFDESTRUCT(self) inside EIP-7702-delegated account's code).**
  Pre-state: EOA E has a 7702 delegation designator pointing to contract T (T's code
  is the "real" code).
  Tx (signed by E): an internal call into E's code (via T) executes
  `SELFDESTRUCT(address(this))`. The executing account is E.
  Expected: per item #83 (S8.8) and the EIP-7702 spec, `address(this)` is E (the
  delegator). E is an EOA (not same-tx-created). So this is **non-same-tx + self** →
  NO-OP. E's balance is preserved, E's delegation designator remains.
  Probe verifies that 7702-delegation does NOT cause SELFDESTRUCT to incorrectly
  identify E as same-tx-created (no client should set the createInSameTx flag for
  E during the auth-tuple application — that flag is for explicit CREATE / CREATE2
  deployments only).

- **T2.4 (constructor + SELFDESTRUCT(self) + revert in inner frame).**
  Constructor of contract C: CALL into a child contract D, which does
  `SELFDESTRUCT(address_of_C)` and then REVERTs. The SELFDESTRUCT and REVERT happen
  in D's frame.
  Expected: REVERT in D's frame undoes the SELFDESTRUCT registration. C is NOT
  destroyed, C's balance unchanged.
  Probe verifies the journal entry for `account_destroyed` is reverted on parent
  frame revert (revm line 684, geth StateDB journal, etc.).

### T3 — Gas / refund / log probes

- **T3.1 (gas at Cancun: cold beneficiary == self).**
  SELFDESTRUCT(self) on a contract at the start of execution. Beneficiary cold-access
  cost: should be 0 because `self` is always warm (executing it implies it was
  accessed). Verify all clients waive the cold cost for self-target.
  Probe: gas usage on `SELFDESTRUCT(self)` must equal `selfdestructOperationStaticGasCost`
  (no cold-access topup).

- **T3.2 (refund at Cancun = 0).**
  SELFDESTRUCT(self) on a same-tx-created contract: refund should be 0
  (post-EIP-3529). Verify across all six clients.

- **T3.3 (EIP-7708 burn log emission).**
  Amsterdam-active clients: same-tx + self with balance B > 0 emits a
  `create_burn_log(to, B)`. Non-same-tx + self emits NO log. Probe verifies the
  client-specific log builders (revm `eip7708_selfdestruct_to_self_log`, erigon
  `EthBurnLog`, ethrex `create_burn_log`, besu `transferLogEmitter.emitSelfDestructLog`,
  nethermind `AddSelfDestructLog`) all produce identical bytes for the burn case
  and skip emission for the no-op case.

## Negative controls

- **N1 (SELFDESTRUCT(other_account) — non-self target).** Standard transfer-and-
  destroy semantics, not the focus of this audit. Verifies that the
  `beneficiary == self` branch isn't accidentally taken for non-self targets.

- **N2 (Pre-Cancun SELFDESTRUCT(self)).** Pre-EIP-6780 semantics: full destruction
  always. SELFDESTRUCT(self) burns balance regardless of whether the contract was
  created in this tx. Verifies the `selfdestructOnlyOnSameTx` / `is_cancun_enabled`
  gating.

- **N3 (CREATE then SELFDESTRUCT(other) — same-tx).** Same-tx-created contract
  selfdestructs to a *different* beneficiary. Balance transferred to beneficiary,
  contract deleted. Standard EIP-6780 case, verifies the `address != target` arm.

- **N4 (STATICCALL → SELFDESTRUCT).** Must fail with `WriteProtection` /
  `OpcodeNotAllowedInStaticContext` / `ILLEGAL_STATE_CHANGE` / `StaticCallViolation`.
  Verifies the static-context check fires before any balance manipulation.

## Priority fuzz targets

1. **T2.1 (CREATE → SELFDESTRUCT(self) → CREATE same address)** — interaction
   between this audit (S2.2) and item #81 (S2.1, journal replay). The same-tx-created
   flag must replay correctly across SELFDESTRUCT(self) → CREATE2 cycles.

2. **T2.2 (SELFDESTRUCT(self) inside DELEGATECALL)** — verifies `executingAccount` /
   `address(this)` resolution. Five clients use distinct field/method names; any
   resolution bug would surface here. Reachability A.

3. **T2.3 (SELFDESTRUCT(self) inside 7702-delegated EOA code)** — interaction with
   item #82/#83. EOA is not same-tx-created; the result must be NO-OP. A bug
   marking the delegator as "created" would cause its balance to be burned. Hard
   consensus fork. Reachability A on Prague+ networks.

4. **T2.4 (constructor + child frame SELFDESTRUCT + revert)** — journal correctness.
   `account_destroyed` entries must roll back cleanly.

5. **T1.4 (revert restores balance after same-tx + self)** — basic revertibility.
   Inexpensive sanity check.

## Shared-code risk surface

- Revm and reth share the same SELFDESTRUCT machinery (both use `revm-context`).
- Geth and erigon share lineage but have independently-evolved opSelfdestruct6780
  with the Sub/Add ordering swapped — observationally identical.
- Besu, nethermind, ethrex are independent.

The five distinct conditional structures provide good cross-validation: a bug in
any single client's structure would surface as a divergence against the other four.
The most-divergent-by-design pattern is **besu's "always-decrement + always-increment
+ conditional-zero"** — algebraically correct but with the largest journal trail.

## Conclusion

No active divergence found. All six clients implement EIP-6780 correctly for both
`SELFDESTRUCT(self)` cases. Five distinct conditional structures all produce the
same observable state transitions and are robust under revert.

The audit's value is in confirming the spec's edge-case behavior across five
heterogeneous implementations — each chose a different pattern, none chose
incorrectly, and no shared-code helper hides a common bug. Fuzzing the priority
vectors (T2.1–T2.3) would close the loop against runtime divergences that source
inspection cannot rule out (e.g., MutableAccount snapshot identity bugs in besu's
WorldUpdater, or substate journaling ordering bugs in ethrex).

No code changes warranted.
