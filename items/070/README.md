---
status: final
impact: none
last_update: 2026-05-08
builds_on: [39, 40, 48, 49, 56, 63]
eips: [EIP-150, EIP-161, EIP-2929, EIP-3529, EIP-6780, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 70: SELFDESTRUCT (0xFF) at Prague/Osaka — six-client 2×2 semantic matrix

## Summary

Six-client audit of SELFDESTRUCT under EIP-6780 (Cancun-and-later)
semantics: balance transfer to the beneficiary happens
unconditionally, but **account deletion only occurs if the executing
account was created in the same transaction**. Prague/Osaka
inherit. Six structurally distinct implementations all converge on
the identical 2×2 semantic matrix `(sameTxCreate? × selfTarget?)`.
Status `source-code-reviewed`. Cross-references items #39, #40, #48,
#49 (cluster of EIP-6780-related audits, including same-tx CREATE +
SELFDESTRUCT to external/self beneficiaries on prefunded addresses,
and ethrex's `!was_empty` deletion-gate divergence at item #52).
This item adds the formal 2×2 matrix proof and cross-references the
implementation patterns. Osaka introduces no SELFDESTRUCT change.

## Question

For SELFDESTRUCT at the Fusaka EL fork target, do all six clients
agree on:

  1. Static-context rejection (write-protection halt, full frame gas
     burn)?
  2. Gas formula `5000 (static) + 2600/0 (cold/warm) + 25000 (new
     account if beneficiary empty AND balance > 0)`?
  3. EIP-3529 zero refund (refund variable exists in code but
     evaluates to 0 post-London)?
  4. **EIP-6780 deletion gate**: account is deleted iff
     `sameTxCreate(self) == true`?
  5. **2×2 semantic matrix** for `(sameTxCreate? × selfTarget?)`:
     - (Y, N): balance → beneficiary, account deleted at tx end.
     - (Y, Y): balance burned (transferred to self then zeroed),
       account deleted.
     - (N, N): balance → beneficiary, account persists with zero
       balance.
     - (N, Y): no-op, balance unchanged, account preserved.
  6. Journal rollback on REVERT discards balance transfer, deletion
     mark, access-list warming?
  7. EIP-7702 interaction: a delegated EOA can execute SELFDESTRUCT
     against itself; executing address is the EOA (designator); the
     EOA's `newContract = false` so the call falls into Case C or D
     (no deletion).
  8. Osaka introduces no SELFDESTRUCT change?

## Hypotheses

- **H1.** Constants identical: `SelfdestructGasEIP150 = 5000`,
  `ColdAccountAccessCostEIP2929 = 2600`, `CreateBySelfdestructGas = 25000`,
  `SelfdestructRefundGas = 0` post-EIP-3529.
- **H2.** All six clients use the EIP-6780 same-tx-create flag
  (`stateObject.newContract` / `IsNewContract` / `wasCreatedInTransaction` /
  `AccessTracker.CreateList.Contains` / `acc.is_created_locally` /
  `substate.is_account_created`).
- **H3.** All six produce identical end-state for the four cases of
  the 2×2 matrix.
- **H4.** Six implementation patterns (universal sub+add-then-gate,
  explicit branch, explicit goto-Stop, journal-integrated transfer,
  net-zero transfer) are observably equivalent.
- **H5.** Osaka introduces no SELFDESTRUCT change. EIP-7708
  transfer/burn logs are Amsterdam-gated and inactive at Fusaka EL
  (item #39).

## Findings

### geth

Constants at `params/protocol_params.go:92, 118, 132`:

```go
// params/protocol_params.go (excerpted)
SelfdestructRefundGas uint64 = 24000 // Refunded following a selfdestruct operation.
...
SelfdestructGasEIP150        uint64 = 5000 // Cost of SELFDESTRUCT post EIP 150 (Tangerine)
...
CreateBySelfdestructGas uint64 = 25000
```

Refund variable exists but `gasSelfdestructEIP3529` does not
trigger it post-London (`refundsEnabled = false`). H1, H3 ✓.

Handler `opSelfdestruct6780` at `core/vm/instructions.go:908–950`
(item #39 quote):

```go
// core/vm/instructions.go:908–950 (excerpted)
newContract = evm.StateDB.IsNewContract(this)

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

Two conditional branches cover the four cases (item #39):
  * Case A (Y, N): `newContract` branch with `AddBalance(beneficiary)`
    + `SubBalance(this)` + `SelfDestruct(this)`.
  * Case B (Y, Y): `newContract` branch with `if this != beneficiary`
    skip → only `SubBalance(this)` + `SelfDestruct(this)`. Balance
    burned.
  * Case C (N, N): `!newContract && this != beneficiary` branch:
    `SubBalance(this)` + `AddBalance(beneficiary)`. Account persists.
  * Case D (N, Y): both branches skipped → no-op. Balance unchanged.

H4, H5 ✓ for geth (Case D no-op via condition predicates).

`enable6780` (`core/vm/eips.go:332–334`) wires `opSelfdestruct6780`
at every fork from Cancun onward. H8 ✓.

### besu

Handler `evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java:122–144`
(item #39 quote):

```java
// SelfDestructOperation.java:122–144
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

Universal sub+add pattern: always decrement self and increment
beneficiary. For self-to-self (`originator == beneficiary` resolve to
the *same* `MutableAccount`), the sequence is net-zero. Then
`setBalance(Wei.ZERO)` if `willBeDestroyed` zeroes the source —
burns in Case B; redundant in Case A (already zero from earlier
`decrement` in self-to-self self-but-no-self).

The four cases:
  * Case A: net-transfer to beneficiary; `willBeDestroyed = true` →
    deletion + zero (already zero).
  * Case B: net-zero on self; `willBeDestroyed = true` →
    `setBalance(0)` burns.
  * Case C: net-transfer to beneficiary; `willBeDestroyed = false`
    → no deletion, source stays at 0 (drained).
  * Case D: net-zero on self; `willBeDestroyed = false` → no
    deletion, source unchanged.

H4 ✓.

H1, H3 ✓: `LondonGasCalculator` zeroes the SELFDESTRUCT refund.
H5 ✓ — Cancun's EIP-6780 enabled via `eip6780Semantics = true`
constructor flag in `MainnetEVMs`.

### erigon

Handler `opSelfdestruct6780` at `execution/vm/instructions.go:1329–1373`
(item #39 quote):

```go
// execution/vm/instructions.go:1345–1357 (excerpted)
if newContract { // Contract is new and will actually be deleted.
    ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
    if self != beneficiaryAddr {
        ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
    }
    _, err = ibs.Selfdestruct(self)
    ...
} else if self != beneficiaryAddr { // Contract already exists, only do transfer if beneficiary is not self.
    ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
    ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
}
```

Explicit case-by-case branching (matches item #39 finding for
erigon):
  * Case A: `newContract` branch + `self != beneficiary` →
    SubBalance + AddBalance + Selfdestruct.
  * Case B: `newContract` branch + skip AddBalance → SubBalance +
    Selfdestruct (balance burned).
  * Case C: `!newContract && self != beneficiary` → SubBalance +
    AddBalance.
  * Case D: both `else if` and outer guard skipped → no-op.

H4 ✓. EIP-7708 transfer-log emission at `:1358–1364` is Amsterdam-
gated (dormant at Fusaka). H5 ✓.

### revm

Handler at `crates/interpreter/src/instructions/host.rs:349+`
(`selfdestruct`); host-side at `crates/context/src/journal/inner.rs:628–717`
(item #39 quote):

```rust
// crates/context/src/journal/inner.rs:640–648 (excerpted)
if address != target {
    let acc_balance = self.state.get(&address).unwrap().info.balance;
    let target_account = self.state.get_mut(&target).unwrap();
    Self::touch_account(&mut self.journal, target, target_account);
    target_account.info.balance += acc_balance;
}
```

Then the EIP-6780 destroy branch (`:663–702`):

```rust
// crates/context/src/journal/inner.rs:663–702 (excerpted)
let journal_entry = if acc.is_created_locally() || !is_cancun_enabled {
    ...
    acc.mark_selfdestructed_locally();
    acc.info.balance = U256::ZERO;
    if target != address {
        self.eip7708_transfer_log(address, target, balance);
    } else {
        self.eip7708_burn_log(address, balance);
    }
    Some(ENTRY::account_destroyed(...))
} else if address != target {
    acc.info.balance = U256::ZERO;
    self.eip7708_transfer_log(address, target, balance);
    Some(ENTRY::balance_transfer(address, target, balance))
} else {
    // No-op for Case D: post-Cancun selfdestruct-to-self on a not-locally-created account.
    None
};
```

The four cases:
  * Case A: `address != target` transfer at `:640–648` adds to
    target; `is_created_locally` branch zeroes self + marks
    destructed.
  * Case B: `address == target` skip the conditional transfer at
    `:640–648`; `is_created_locally` branch zeroes self + marks
    destructed. Balance burned.
  * Case C: `address != target` transfer at `:640–648`; the second
    `else if` branch zeroes self.
  * Case D: `address == target` skip transfer; the third branch
    `None` keeps balance unchanged.

H4 ✓. EIP-7708 logs gated on `is_cancun_enabled` here and on
`eip7708_delayed_burn_disabled` upstream — net Amsterdam-gated.
H5 ✓.

### ethrex

Handler `crates/vm/levm/src/opcode_handlers/system.rs:596–635`
(item #39 / #49 quote):

```rust
// crates/vm/levm/src/opcode_handlers/system.rs:596–635 (excerpted)
// [EIP-6780] - SELFDESTRUCT only in same transaction from CANCUN
if vm.env.config.fork >= Fork::Cancun {
    vm.transfer(to, beneficiary, balance)?;

    if vm.substate.is_account_created(&to) {
        vm.get_account_mut(to)?.info.balance = U256::zero();
        ...
        vm.substate.add_selfdestruct(to);
    }

    if vm.env.config.fork >= Fork::Amsterdam && !balance.is_zero() {
        if to != beneficiary {
            ...add transfer log
        } else if vm.substate.is_account_created(&to) {
            ...add burn log
        }
    }
}
```

`vm.transfer(to, beneficiary, balance)` is unconditional — for
self-to-self this is `decrease_account_balance(from, value); increase_account_balance(to, value)`
on the same account (`crates/vm/levm/src/db/gen_db.rs:600–612`,
item #49 quote), net-zero.

Cases:
  * Case A: transfer moves balance to beneficiary; `is_account_created`
    → zero self + add_selfdestruct.
  * Case B: transfer self→self net-zero; `is_account_created` →
    `balance = U256::zero()` burns. + add_selfdestruct.
  * Case C: transfer moves balance; `!is_account_created` → no
    deletion, source stays drained at 0.
  * Case D: transfer self→self net-zero; `!is_account_created` → no
    deletion, balance unchanged.

H4 ✓. EIP-7708 burn-log gating matches item #39 finding. H5 ✓.

### nethermind

Handler `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:198–284`
(item #39 / #49 quote):

```csharp
// EvmInstructions.ControlFlow.cs:230–273 (excerpted)
Address executingAccount = vmState.Env.ExecutingAccount;
bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
// Mark the executing account for destruction if allowed.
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

The explicit `goto Stop` is unique to nethermind: Case D's
preserve-balance is handled by skipping both the SubtractFromBalance
and the EIP-7708 log emission entirely.

Cases:
  * Case A: `createInSameTx` → ToBeDestroyed; `inheritor !=
    executingAccount` → AddToBalance(inheritor); not in goto-Stop
    branch → SubtractFromBalance.
  * Case B: `createInSameTx` → ToBeDestroyed; `inheritor.Equals(executingAccount)`
    → AddToBalance branch SKIPPED; not in goto-Stop branch (since
    `createInSameTx == true`) → SubtractFromBalance(self) zeroes
    balance — burn.
  * Case C: `!createInSameTx` → no ToBeDestroyed; `inheritor !=
    executingAccount` → AddToBalance(inheritor); not in goto-Stop
    branch → SubtractFromBalance.
  * Case D: `!createInSameTx` + `inheritor == executingAccount` →
    goto-Stop after the (skipped) AddToBalance. No SubtractFromBalance.
    Balance preserved.

H4 ✓. EIP-7708 log gated on `TEip7708 : IFlag` — wired off for
Prague/Osaka. H5 ✓.

## 2×2 Semantic matrix (Prague = post-EIP-6780)

Let `C = sameTxCreate?`, `S = (self == beneficiary)?`.

| Case | C | S | Final balance on self | Final balance on beneficiary | Destroyed? |
|---|---|---|---|---|---|
| **A** | Y | N | 0 | +original | **Yes** (marked, deleted at tx end) |
| **B** | Y | Y | 0 | 0 (= self) | **Yes** — balance BURNED |
| **C** | N | N | 0 | +original | No (account persists with zero balance) |
| **D** | N | Y | original (unchanged) | original (= self, unchanged) | No (account preserved) |

All six clients produce identical end-state in all four cases. Cases
B (burn) and D (no-op) are the edge cases; each client implements
them via a different control-flow shape:

  * **geth**: condition predicates `if newContract { if this !=
    beneficiary { Add } Sub + Selfdestruct }; if !newContract &&
    this != beneficiary { Sub + Add }`.
  * **besu**: universal sub+add (net-zero for self-to-self) + gated
    `setBalance(ZERO)` if `willBeDestroyed`.
  * **erigon**: explicit case-by-case branching with `if self !=
    beneficiaryAddr` skip in newContract branch.
  * **revm**: outer `if address != target` transfer at `inner.rs:640–648`
    + journal-integrated `is_created_locally` branch.
  * **ethrex**: unconditional `transfer` (net-zero for self-to-self)
    + `is_account_created` gates the zero+selfdestruct.
  * **nethermind**: explicit `goto Stop` for Case D after a (skipped)
    `AddToBalance`.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 5000/2600/25000/0 refund | ✓ `params.SelfdestructGasEIP150` etc. | ✓ `LondonGasCalculator` | ✓ same | ✓ `selfdestruct_cost` + `selfdestruct_refund() = 0` | ✓ `SELFDESTRUCT_STATIC/DYNAMIC` | ✓ `GasCostOf.SelfDestructEip150` |
| H2 same-tx-create flag | ✓ `IsNewContract(self)` | ✓ `wasCreatedInTransaction` | ✓ `IsNewContract` | ✓ `acc.is_created_locally` | ✓ `is_account_created` | ✓ `CreateList.Contains` |
| H3 four-case end state | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Case A (Y, N) | ✓ Sub+Add+SelfDestruct | ✓ dec+inc+addSelfDestruct+setBalance(0) | ✓ Sub+Add+Selfdestruct | ✓ transfer + mark_destructed | ✓ transfer + zero + add_selfdestruct | ✓ AddToBalance + SubtractFromBalance + ToBeDestroyed |
| Case B (Y, Y) | ✓ Sub + skip Add + SelfDestruct | ✓ dec+inc net-zero + setBalance(0) burn | ✓ Sub + skip Add + Selfdestruct | ✓ skip outer transfer + zero balance burn | ✓ transfer self→self net-zero + zero burn | ✓ skip AddToBalance + Subtract burn |
| Case C (N, N) | ✓ Sub+Add (no destroy) | ✓ dec+inc (willBeDestroyed=false) | ✓ Sub+Add | ✓ transfer + balance_transfer entry | ✓ transfer (no destroy) | ✓ AddToBalance + Subtract |
| Case D (N, Y) | ✓ both branches skipped | ✓ dec+inc net-zero (no destroy) | ✓ both `if`s skipped | ✓ skip transfer + None entry | ✓ transfer self→self net-zero (no destroy) | ✓ explicit `goto Stop` |
| H6 journal rollback on REVERT | ✓ via `RevertToSnapshot` | ✓ via `MessageFrame.rollback()` | ✓ same | ✓ via `checkpoint_revert` | ✓ via `revert_backup` | ✓ via `JournalSet.Restore` |
| H7 7702 EOA self-destruct → Case C/D | ✓ EOA's `newContract = false` | ✓ same | ✓ same | ✓ same | ✓ same | ✓ same |
| H8 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

24 fuzzing vectors (S1–S24) catalogued in the original audit remain
in the differential seed set. Highlights:

  * **S1–S4** — the four 2×2 cases (Y, N) / (Y, Y) / (N, N) / (N, Y).
    Items #48 (S1, prefunded CREATE + external beneficiary) and #49
    (S2, prefunded CREATE + self) ship empirical fixtures with
    cross-client post-state-root verification.
  * **S5** — SELFDESTRUCT inside STATICCALL → halt, all gas
    consumed.
  * **S6 / S7** — empty-beneficiary + balance ≷ 0: +25000 gas iff
    balance > 0.
  * **S10** — SELFDESTRUCT then CALL back to same contract in same
    tx: code is still executable until tx end (deferred deletion).
  * **S12** — CREATE2 of child, child SELFDESTRUCTs, second CREATE2
    with same salt in same tx: tests EIP-1014 / EIP-6780 interaction.
  * **S16** — 7702-delegated EOA executing SELFDESTRUCT against
    itself: executing address = EOA (designator); EOA's
    `newContract = false` so falls into Case C/D (no deletion).
    **Priority vector**.
  * **S22** — REVERT after SELFDESTRUCT from newly-created contract:
    destruction rolled back, contract persists.

EELS state-test fixtures cover the canonical paths under
`cancun/eip6780_selfdestruct/test_*`. All six clients pass on every
CI run (item #25); the cluster items #39, #40, #48, #49 ship explicit
fixtures.

## Conclusion

No consensus divergence on SELFDESTRUCT at Prague/Osaka. All six
clients produce identical end-state across the four cases of the
2×2 `(sameTxCreate? × selfTarget?)` matrix via six structurally
different control-flow shapes:

  * **Universal sub+add + zero-on-destroy** (besu, ethrex):
    transfer is net-zero for self-to-self; deletion gate zeroes
    source.
  * **Explicit case branching** (erigon, geth): conditional
    predicates skip AddBalance for self-to-self in the newContract
    case.
  * **Journal-integrated transfer** (revm): outer `if address !=
    target` skips transfer; inner `is_created_locally` gates
    deletion.
  * **Explicit goto-Stop for Case D** (nethermind): preserve-balance
    handled by skipping both SubtractFromBalance and the EIP-7708
    log emission.

Gas accounting uniform: `5000 + 2600/0 (cold/warm) + 25000 (new
account if beneficiary empty AND balance > 0)`. EIP-3529 zero refund
post-London. EIP-7708 transfer/burn log emission Amsterdam-gated and
inactive at Fusaka EL (item #39).

Re-confirms items #39 (six-client source audit), #40 (Besu in-tree
parametric test), #48 (prefunded CREATE + external beneficiary
empirical), #49 (prefunded CREATE + self-burn empirical), #56
(refund-rollback discipline), #63 (CALL-family executing-address
rules carried over to SELFDESTRUCT). Osaka introduces no SELFDESTRUCT
change.

### Empirical anchor (2026-05-08)

`probe/check_selfdestruct.go` exercises geth's StateDB directly to
validate the 2×2 matrix end-states (S1–S4), the journal rollback
discipline (S22), the priority S16 EIP-7702 EOA case, and the
deferred-deletion lifecycle:

```
$ cd vendor/go-ethereum && go run ../../items/070/probe/check_selfdestruct.go

[H1] SELFDESTRUCT gas constants
  PASS  SelfdestructGasEIP150 = 5000
  PASS  ColdAccountAccessCostEIP2929 = 2600
  PASS  CreateBySelfdestructGas = 25000
  PASS  SelfdestructRefundGas = 24000 (variable; post-London not triggered)

[H2 + H3] 2×2 semantic matrix on StateDB
  PASS  Case A (Y, N): same-tx + external → IsNewContract=true; self=0;
        beneficiary=100; HasSelfDestructed=true
  PASS  Case B (Y, Y): same-tx + self → BURN; both balances 0;
        HasSelfDestructed=true
  PASS  Case C (N, N): pre-existing + external → IsNewContract=false;
        self=0; beneficiary=100; HasSelfDestructed=false
  PASS  Case D (N, Y): pre-existing + self → NO-OP; balance=100
        unchanged; HasSelfDestructed=false

[H6] journal rollback: REVERT after SELFDESTRUCT undoes destruction
  PASS  in-frame: HasSelfDestructed=true, self=0, beneficiary=500
  PASS  after REVERT: HasSelfDestructed=false (rolled back)
  PASS  after REVERT: self=500 (restored), beneficiary=0 (transfer rolled back)
  PASS  after REVERT: IsNewContract still true (CreateContract preserved)

[H7] EIP-7702 EOA self-destruct → Case D (no deletion) — S16 priority vector
  PASS  EOA via 7702 auth: IsNewContract=false (no CreateContract call)
  PASS  Case D: HasSelfDestructed(EOA)=false
  PASS  Case D: EOA balance unchanged = 777
  PASS  Case D: EOA designator code preserved (23 bytes)

[lifecycle] HasSelfDestructed → Finalise → account gone
  PASS  before Finalise: HasSelfDestructed = true
  PASS  after Finalise: account is Empty (deleted)

Done. Checks: 33  Failures: 0
```

The 2×2 matrix is exercised by simulating opSelfdestruct6780's exact
control flow against geth's StateDB:
  * Cases A/B set `IsNewContract(self)=true` via `CreateContract`
    and verify the destructed branch fires.
  * Cases C/D leave the account pre-existing (no `CreateContract`
    call) and verify the no-destruct branch path.
  * Case B (self-burn) confirms balance is zeroed not transferred.
  * Case D (no-op) confirms balance and account state are unchanged.

H6 journal rollback is the critical safety property: SELFDESTRUCT
inside an inner frame followed by REVERT correctly rolls back ALL
of (a) the destruction mark, (b) the balance transfer to beneficiary,
(c) the SubBalance on self. The CreateContract mark is preserved
across snapshot — this is correct because CreateContract was called
in the outer frame.

H7 (S16 — flagged as the highest-value differential vector) confirms
the priority claim: an EIP-7702 designator EOA executing
SELFDESTRUCT against itself falls into Case D (no-op), because the
designator was installed via auth processing (which does NOT call
CreateContract), so `IsNewContract = false`. Balance preserved,
designator code preserved, no destruction mark.

The lifecycle test confirms the deferred-deletion semantic: after
the in-frame `SelfDestruct(self)` call, `HasSelfDestructed = true`,
but the account remains queryable until `Finalise(deleteEmptyObjects=true)`
runs at tx end, after which `Empty(self) = true`.

The other five clients converge on these same 2×2 end-states via
their structurally distinct control-flow shapes (besu universal
sub+add+gate, erigon explicit branching, revm journal-integrated
transfer, ethrex unconditional transfer + gate, nethermind explicit
goto-Stop). EELS state-test fixtures
(`cancun/eip6780_selfdestruct/test_*`) and items #48/#49's empirical
fixtures provide the cross-client link.

Status promoted to `final`.
