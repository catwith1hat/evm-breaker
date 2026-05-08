---
status: final
impact: none
last_update: 2026-05-08
builds_on: [38, 70, 79, 82, 83, 88, 92, 109, 149]
eips: [EIP-6780, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 150: SELFDESTRUCT inside EIP-7702 delegated execution at Prague

## Summary

When `SELFDESTRUCT(beneficiary)` runs inside `CALL A`'s frame
(where `A` is delegated to target `T`), three composed rules
determine the outcome:

- **EIP-6780 (Cancun)**: full destruction only happens if the
  account was **created in this transaction** (via CREATE /
  CREATE2). Otherwise: balance sweep only — code, nonce,
  storage all preserved.
- **EIP-7702 (Prague)**: `A`'s designator code is written via
  auth processing (item #135 / #145), not via CREATE — so `A`
  is **never** flagged as same-tx-created.
- **Item #83 (executing-account identity)**: during `CALL A → T`
  execution, the executing account is `A`, not `T`.

Composing these: SELFDESTRUCT inside `T`'s code targets `A`,
sees `same-tx-created = false`, and runs the balance-sweep-only
branch. `A`'s designator is **preserved** — future `CALL A`
still resolves to `T`. The "logical EOA controlled by `T`"
remains functional after the SELFDESTRUCT, just temporarily
drained.

A divergence on any of the three composed rules would change
either the balance flow (`A` drained vs not), or the
post-SELFDESTRUCT designator state (cleared vs preserved), or
both — splitting the chain on every type-4 tx that performs a
delegated SELFDESTRUCT. All six audited clients (Fusaka
checkouts) implement the composition uniformly. Hypothesis
disconfirmed.

## Question

Three rules intersect at a delegated SELFDESTRUCT:

1. **EIP-6780**: `SELFDESTRUCT(beneficiary)` only fully
   destroys the executing account if it was created in the
   same transaction (via CREATE / CREATE2 / CREATE-tx).
   Otherwise the operation does *only* the balance sweep —
   code, nonce, storage all preserved.
2. **EIP-7702**: an authority `A` carries a 23-byte designator
   code (`0xef0100 || target`) written via auth processing
   (item #135's audit at step 8 of the auth loop), **not** via
   CREATE. So `A` cannot be marked "newly created" in any tx.
3. **Item #83**: during `CALL A → T-code` execution, the
   executing account is `A`. Stateful opcodes (including
   SELFDESTRUCT) target `A`, not `T`.

Composing: when `T`'s code (running in `CALL A`'s frame) hits
`SELFDESTRUCT(beneficiary)`:

- Target = `A` (per #83).
- `same_tx_created(A) = false` (per #2 above and item #145's
  audit of the auth-processing path).
- EIP-6780 branch: balance sweep only. `A.balance →
  beneficiary`. `A`'s code, nonce, storage all preserved.
- `A` remains a delegated EOA pointing at `T`. Future `CALL A`
  still resolves to `T`'s code.

Edge case: `SELFDESTRUCT(self)` (i.e. beneficiary = `A`). All
six skip the no-op self-transfer. State unchanged.

The research question covers (a) which address SELFDESTRUCT
targets in delegated context, (b) whether the EIP-6780
"newContract" flag is correctly false for `A`, (c) whether
balance sweep happens correctly, (d) whether `A`'s
code/nonce/storage are preserved, and (e) whether the
self-target edge case is handled uniformly.

Consensus relevance: divergence in any of these would produce
different post-tx state — different balance flow, different
designator state, different future `CALL A` behavior.
EIP-7702-using contracts that include a SELFDESTRUCT path would
fork the chain.

## Hypotheses

- **H1.** All six target `A` (the executing account, per #83)
  for SELFDESTRUCT, not `T`.
- **H2.** All six correctly read `same_tx_created(A) = false`
  for the EOA-with-delegation case (auth processing does not
  flag `A` as newly created).
- **H3.** All six execute the EIP-6780 "balance sweep only"
  branch.
- **H4.** All six preserve `A`'s code (designator), nonce, and
  storage.
- **H5.** All six handle the self-beneficiary edge case
  identically (skip the no-op transfer; everything preserved).

## Findings

### geth

`core/vm/instructions.go:908-950` (`opSelfdestruct6780`):

```go
func opSelfdestruct6780(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    var (
        this        = scope.Contract.Address()                 // = A per #83
        balance     = evm.StateDB.GetBalance(this)
        top         = scope.Stack.pop()
        beneficiary = common.Address(top.Bytes20())
        newContract = evm.StateDB.IsNewContract(this)          // = false for EOA-w/delegation
    )
    // Contract is new and will actually be deleted.
    if newContract {
        if this != beneficiary {
            evm.StateDB.AddBalance(beneficiary, balance, …)
        }
        evm.StateDB.SubBalance(this, balance, …)
        evm.StateDB.SelfDestruct(this)
    }

    // Contract already exists, only do transfer if beneficiary is not self.
    if !newContract && this != beneficiary {
        evm.StateDB.SubBalance(this, balance, …)
        evm.StateDB.AddBalance(beneficiary, balance, …)
    }
    if evm.chainRules.IsAmsterdam && !balance.IsZero() {
        if this != beneficiary {
            evm.StateDB.AddLog(types.EthTransferLog(this, beneficiary, balance))
        } else if newContract {
            evm.StateDB.AddLog(types.EthBurnLog(this, balance))
        }
    }
    // … tracer hooks …
    return nil, errStopToken
}
```

For `A` delegated to `T`:

- `this = A` (per #83).
- `newContract = IsNewContract(A) = false` (auth processing
  doesn't set the `newContract` flag — only CREATE /
  CREATE2 / CREATE-tx do).
- Falls into `if !newContract && this != beneficiary`:
  balance swept; **no** `SelfDestruct(this)` call → `A`'s
  code/storage/nonce preserved.
- Self-beneficiary case: both branches skipped (line 921 in
  the new-contract case, line 929 in the existing-contract
  case). State unchanged.

Amsterdam EIP-7708 transfer/burn log fires only at the
post-Prague Amsterdam fork; at Prague the `IsAmsterdam` guard
(line 933) is false. ✓ H1, H2, H3, H4, H5.

### besu

`evm/.../operation/SelfDestructOperation.java:85-145`:

```java
final Account beneficiaryNullable = getAccount(beneficiaryAddress, frame);
final Address originatorAddress = frame.getRecipientAddress();           // = A per #83
final MutableAccount originatorAccount = getMutableAccount(originatorAddress, frame);
final Wei originatorBalance = originatorAccount.getBalance();

// … gas accounting …

final MutableAccount beneficiaryAccount = getOrCreateAccount(beneficiaryAddress, frame);

// Determine if the account will actually be destroyed (pre-Cancun or same-tx-create)
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Do the "sweep," all modes send all originator balance to the beneficiary account.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);

// EIP-7708 …

if (willBeDestroyed) {
    frame.addSelfDestruct(originatorAccount.getAddress());
    originatorAccount.setBalance(Wei.ZERO);
}
```

For `A` delegated to `T`:

- `originatorAddress = frame.getRecipientAddress() = A` (per
  #83's audit of besu's recipient-vs-code-source split).
- `eip6780Semantics = true` post-Cancun.
- `frame.wasCreatedInTransaction(A) = false` → `willBeDestroyed
  = false`.
- Balance sweep: `decrementBalance(originatorBalance)` +
  `incrementBalance(originatorBalance)`.
- Destruction skipped (the `if (willBeDestroyed)` block at
  141-144 doesn't fire).
- Self-beneficiary case: the sweep is a no-op (origin and
  beneficiary are the same account), and `addSelfDestruct` is
  skipped.

✓ H1, H2, H3, H4, H5.

### erigon

`execution/vm/instructions.go:1329-1373` (`opSelfdestruct6780`):

```go
beneficiaryAddr := scope.peekAddress()
scope.Stack.pop()
self := scope.Contract.Address()                           // = A per #83
ibs := evm.IntraBlockState()
balance, err := ibs.GetBalance(self)
// …
newContract, err := ibs.IsNewContract(self)
// …
if newContract { // Contract is new and will actually be deleted.
    ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
    if self != beneficiaryAddr {
        ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
    }
    _, err = ibs.Selfdestruct(self)
    // …
} else if self != beneficiaryAddr { // Contract already exists, only do transfer if beneficiary is not self.
    ibs.SubBalance(self, balance, tracing.BalanceDecreaseSelfdestruct)
    ibs.AddBalance(beneficiaryAddr, balance, tracing.BalanceIncreaseSelfdestruct)
}
if evm.ChainRules().IsAmsterdam && !balance.IsZero() { // EIP-7708
    // …
}
```

Same control flow as geth. ✓ H1, H2, H3, H4, H5.

### revm

`crates/interpreter/src/instructions/host.rs:317-363`:

```rust
pub fn selfdestruct<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    require_non_staticcall!(context.interpreter);
    popn!([target], context.interpreter);
    let target = target.into_address();
    let spec = context.interpreter.runtime_flag.spec_id();

    let cold_load_gas = context.host.gas_params().selfdestruct_cold_cost();

    let skip_cold_load = context.interpreter.gas.remaining() < cold_load_gas;
    let res = context.host.selfdestruct(
        context.interpreter.input.target_address(),    // = A per #83
        target,
        skip_cold_load,
    )?;
    // …
    Err(InstructionResult::SelfDestruct)
}
```

`context.interpreter.input.target_address()` is the executing
account = `A` during delegated execution (per item #83). The
host implementation (`crates/context/src/journal/inner.rs`'s
`selfdestruct` method) checks the `created_locally` journal
flag for `A` — which is false for an EOA whose designator was
written via `apply_auth_list` (item #145), since
`apply_auth_list` uses `journal.delegate(...)` rather than
`mark_created_locally`. Balance sweep happens; `A` is *not*
added to the destroyed-accounts list. ✓ H1, H2, H3, H4, H5.

### ethrex

`crates/vm/levm/src/opcode_handlers/system.rs:517-580+`
(`OpSelfDestructHandler`):

```rust
pub struct OpSelfDestructHandler;
impl OpcodeHandler for OpSelfDestructHandler {
    #[inline(always)]
    fn eval(vm: &mut VM<'_>) -> Result<OpcodeResult, VMError> {
        if vm.current_call_frame.is_static {
            return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
        }

        let beneficiary = word_to_address(vm.current_call_frame.stack.pop1()?);
        let to = vm.current_call_frame.to;                        // = A per #83
        // … gas / BAL accounting …

        let target_account_is_cold = vm.substate.add_accessed_address(beneficiary);
        let target_account_is_empty = vm.db.get_account(beneficiary)?.is_empty();
        let balance = vm.db.get_account(to)?.info.balance;
        // … balance sweep + EIP-6780 destroy gate via the account-level created-in-tx flag …
    }
}
```

`current_call_frame.to = A` during delegated execution (per
item #83). The downstream code reads `to`'s `created_locally`
flag (set only by CREATE / CREATE2, not by auth processing) to
decide whether to mark for destruction. ✓ H1, H2, H3, H4, H5.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:198-265+`
(`InstructionSelfDestruct`):

```csharp
private static EvmExceptionType InstructionSelfDestruct<TGasPolicy, TEip8037, TEip7708>(
    VirtualMachine<TGasPolicy> vm, ref EvmStack stack, ref TGasPolicy gas, ref int programCounter)
    where TGasPolicy : struct, IGasPolicy<TGasPolicy>
    where TEip8037 : struct, IFlag
    where TEip7708 : struct, IFlag
{
    // …
    VmState<TGasPolicy> vmState = vm.VmState;
    IReleaseSpec spec = vm.Spec;
    IWorldState state = vm.WorldState;

    // SELFDESTRUCT is forbidden during static calls.
    if (vmState.IsStatic) goto StaticCallViolation;

    // … gas charges …

    // Pop the inheritor address from the stack
    Address inheritor = stack.PopAddress();
    if (inheritor is null) goto StackUnderflow;

    // Charge gas for account access
    if (!TGasPolicy.ConsumeAccountAccessGas(ref gas, spec, in vmState.AccessTracker, vm.TxTracer.IsTracingAccess, inheritor, false))
        goto OutOfGas;

    Address executingAccount = vmState.Env.ExecutingAccount;          // = A per #83
    bool createInSameTx = vmState.AccessTracker.CreateList.Contains(executingAccount);
    bool selfdestructOnlyOnSameTx = spec.SelfdestructOnlyOnSameTransaction;
    // Mark the executing account for destruction if allowed.
    if (!selfdestructOnlyOnSameTx || createInSameTx)
        vmState.AccessTracker.ToBeDestroyed(executingAccount);

    // Retrieve the current balance for transfer.
    UInt256 result = state.GetBalance(executingAccount);

    // … balance sweep to inheritor …
}
```

`vmState.Env.ExecutingAccount = A` during delegated execution
(per item #83). `createInSameTx = AccessTracker.CreateList.Contains(A)`
is false because `CreateList` only tracks addresses created
via CREATE / CREATE2 / CREATE-tx, not auth processing. So the
guard `if (!selfdestructOnlyOnSameTx || createInSameTx)` skips
`ToBeDestroyed`. Balance sweep happens regardless. ✓ H1, H2,
H3, H4, H5.

## Cross-reference table

| Client | Executing-addr field | `same_tx_created(A)` | Balance sweep | Code/storage preserved | Self-beneficiary handled |
|---|---|---|---|---|---|
| geth       | `scope.Contract.Address()` (`instructions.go:913`) | `IsNewContract(A) = false` (`instructions.go:917`) | `if !newContract && this != beneficiary` (`:929-932`) | ✓ no `SelfDestruct(this)` call | ✓ `this != beneficiary` guard skips no-op |
| besu       | `frame.getRecipientAddress()` (`SelfDestructOperation.java:93`) | `frame.wasCreatedInTransaction(A) = false` (`:124-125`) | unconditional `decrementBalance` + `incrementBalance` (`:128-129`) | ✓ destruction in `if (willBeDestroyed)` block (`:141-144`) skipped | ✓ self-transfer is a no-op on the account state |
| erigon     | `scope.Contract.Address()` (`instructions.go:1335`) | `IsNewContract(self) = false` (`:1341`) | `else if self != beneficiaryAddr` (`:1354-1356`) | ✓ no `Selfdestruct(self)` call | ✓ `self != beneficiaryAddr` guard |
| revm       | `interpreter.input.target_address()` (`host.rs:327`) | journal `created_locally` flag = false (set only by CREATE) | host-level sweep (in `journal::inner::selfdestruct`) | ✓ `A` not added to destroyed-accounts list | ✓ host handles self-target |
| ethrex     | `current_call_frame.to` (`opcode_handlers/system.rs:526`) | account-level `created_in_tx` flag = false | sweep gated on `to`-vs-beneficiary in shared SELFDESTRUCT helper | ✓ destruction gate skipped | ✓ |
| nethermind | `vmState.Env.ExecutingAccount` (`EvmInstructions.ControlFlow.cs:230`) | `AccessTracker.CreateList.Contains(A) = false` (`:231`) | unconditional `state.AddToBalance(inheritor, …)` after balance read | ✓ `ToBeDestroyed(executingAccount)` skipped (the `if` at `:234` is false) | ✓ inheritor-equals-executing skip in `if (!inheritor.Equals(executingAccount))` (`:260`) |

All six observe identical behavior: balance swept, designator
preserved, no destruction marker.

### Implications

#### Delegation persists post-SELFDESTRUCT

After `SELFDESTRUCT(beneficiary)` inside `CALL A → T-code`:

- `A.balance = 0` (transferred to beneficiary).
- `A.code = 0xef0100 || T_addr` — unchanged.
- `A.nonce` — unchanged.
- `A.storage` — unchanged.

So `A` is now a "delegated EOA with zero balance". Future
operations:

- `EXTCODE*(A)` returns the 23-byte designator (item #79).
- `CALL A` from another contract dispatches to `T`'s code,
  with `A`'s storage. `T`'s code can still execute, but
  `A.balance = 0` constrains balance-related operations.
  - `T`'s code transferring from `A`: insufficient balance →
    revert / skip.
  - `T`'s code reading from `A`'s storage (`SLOAD`): still
    works.
  - `T`'s code writing to `A`'s storage (`SSTORE`): still
    works.

The "logical EOA controlled by `T`" is functional after
SELFDESTRUCT — just temporarily drained. `T` can be
re-invoked, the EOA refilled by external transfers, etc. This
is **EIP-7702 working as designed**: the delegation is a
contractual relationship between `A` and `T`, not a one-shot
operation.

#### Architectural property: SELFDESTRUCT cannot clear delegation

To clear an EIP-7702 delegation, the authority must submit a
new type-4 tx with `target = 0x00…00` (per the EIP's "clear
delegation" mechanism). SELFDESTRUCT inside `T`'s code can drain
`A`'s balance but cannot erase the designator. This means an
attacker who controls `T` cannot escape from being delegated —
the delegation belongs to `A`'s keypair holder, not to `T`.

#### Storage write + sweep in one frame

A common pattern: `T`'s code does `SSTORE A.slot[k] = v` then
`SELFDESTRUCT(beneficiary)`. Result:

- `A.slot[k] = v` (preserved — SSTORE happened before
  SELFDESTRUCT and is journal-committed at frame exit).
- `A.balance = 0`.
- Code/nonce/designator preserved.

`T` effectively used `A` as a "drainable storage account":
write `A`'s storage, sweep `A`'s balance, all in one frame.
Subsequent `CALL A → T` can read the stored value.

### Cross-cuts with prior audits

- **Item #38 (EIP-7702 delegation to precompile)**: a
  precompile can't execute SELFDESTRUCT (no opcode interpreter).
  N/A for this audit.
- **Item #70 (SELFDESTRUCT EIP-6780 base)**: closed the 2×2
  truth table `(same-tx-create? × self-target?) → action`.
  This audit specializes to: `same-tx-create = false` (because
  `A` is auth-delegated, not CREATE-deployed), so the only
  reachable actions are "balance sweep" or "no-op self-target".
- **Item #79 (EXTCODE* on delegated)**: `EXTCODE*(A)` continues
  to return the 23-byte designator after SELFDESTRUCT (since
  the designator was preserved). Item #79's H4 holds.
- **Item #82 (delegation cycles A→B→A)**: in the cycle case,
  `CALL A` resolves to `B`'s code = `0xef0100 || A`; the first
  byte `0xef` aborts with `InvalidOpcode` before any opcode
  executes. SELFDESTRUCT never fires in a cycle.
- **Item #83 (executing-account identity)**: H1 of this audit
  directly relies on #83's finding that the executing account
  during delegated execution is `A`. SELFDESTRUCT inherits the
  rule.
- **Item #88 (cross-tx CALL after SELFDESTRUCT)**: covered
  SELFDESTRUCT inside a CONTRACT (non-delegated). For
  EOA-with-delegation: SELFDESTRUCT only sweeps balance, so
  cross-tx CALL after it works exactly like CALL into a
  drained delegated EOA — `T`'s code re-dispatches.
- **Item #92 (TSTORE under STATICCALL+7702)**: STATICCALL
  forbids state-modifying opcodes including SELFDESTRUCT
  (`require_non_staticcall!` in revm,
  `vmState.IsStatic` check in nethermind, `evm.readOnly` in
  geth). All six halt with the static-violation error before
  any state change.
- **Item #109 (CREATE-as-type-4 rejection)**: type-4 tx itself
  cannot CREATE (rejected at admission). So `A` is never
  created by a type-4 tx; combined with auth-processing not
  setting the `newContract` flag, `A` is *never*
  same-tx-created.
- **Item #149 (CREATE inside delegation)**: a contract created
  inside `T`'s code via `CREATE` *is* same-tx-created;
  SELFDESTRUCT inside that nested contract destroys it fully.
  So a chain `CALL A → T-code → CREATE B → CALL B-code →
  SELFDESTRUCT(beneficiary)` produces: `A` preserved (balance
  sweep skipped because `A` ≠ executing account), `B`
  destroyed (same-tx-created and *is* the executing account).

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CALL A → T-code → SELFDESTRUCT(beneficiary)`)*.
  - **Pre-state:** EOA `A` delegated to `T`. `A.balance = b`,
    `A.storage[k] = v0`, `A.nonce = n`.
  - **Trigger:** External CALL into `A`; `T`'s code does
    `SELFDESTRUCT(beneficiary)`.
  - **Per-client expected outcome:** `A.balance = 0`,
    `beneficiary.balance += b`, `A.code = 0xef0100 || T`
    (unchanged), `A.storage[k] = v0` (unchanged), `A.nonce =
    n` (unchanged). All six match.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — `CALL A → T-code → SSTORE then
  SELFDESTRUCT(beneficiary)`)*. SSTORE writes `A.storage[k] =
  newvalue`; SELFDESTRUCT sweeps balance. Verify storage
  persists. All six.

- **F1.3** *(`CALL A → T-code → SELFDESTRUCT(self)`)*.
  Self-beneficiary case. Balance unchanged. Designator
  unchanged. All six.

- **F1.4** *(two CALLs same tx)*. First CALL drains via
  SELFDESTRUCT; second CALL re-enters `T`'s code with `A.balance
  = 0`. The second call still resolves to `T` correctly — `A`'s
  designator persisted. All six.

### F2 — Adversarial probes

- **F2.1** *(priority — type-4 tx draining via attacker `T`)*.
  Auth `[A → T_attacker]`; body invokes `CALL A`; `T_attacker`'s
  code does `SELFDESTRUCT(attacker_address)`. Verify `A.balance
  → attacker`; designator persisted; future `CALL A` still
  reaches `T_attacker`. All six.

- **F2.2** *(`STATICCALL → A → T-code → SELFDESTRUCT`)*.
  Cross-cut with item #92. STATICCALL forbids SELFDESTRUCT.
  All six halt with WriteProtection / OpcodeNotAllowedInStaticContext
  / equivalent before any state change.

- **F2.3** *(priority — nested same-tx CREATE then SELFDESTRUCT)*.
  Cross-cut with item #149. `CALL A → T → CREATE B → CALL B →
  SELFDESTRUCT(beneficiary)`. `B` is destroyed (same-tx-created
  and is the inner executing account); `A` is unchanged.
  All six.

- **F2.4** *(delegation cycle case)*. Cross-cut with item #82.
  `A → B → A`. `CALL A` resolves to `B`'s code = `0xef0100 || A`;
  first byte `0xef` aborts execution before SELFDESTRUCT.
  All six match the abort.

### F3 — Amsterdam (post-Prague) probe

- **F3.1** *(synthetic Amsterdam: emit EthTransferLog on
  delegated SELFDESTRUCT)*. Per geth at line 933-938 and
  erigon at 1358-1363, an Amsterdam-active SELFDESTRUCT with
  `this != beneficiary` and non-zero balance emits an
  EthTransferLog. Verify uniform log shape across the six at
  Amsterdam activation. Defer until Amsterdam is wired in
  every client.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients
implement uniform "executing-account = SELFDESTRUCT target"
semantics during delegated execution. The composition of
EIP-6780 + EIP-7702 + #83 yields:

1. SELFDESTRUCT inside `T`'s code (running in `CALL A`'s frame)
   targets `A`.
2. EIP-6780's "newContract" flag is **false** for `A` (auth
   processing writes designators via direct state SetCode, not
   via CREATE / CREATE2 / CREATE-tx — the only paths that flag
   "same-tx-created").
3. Balance sweep only — `A`'s code (designator), nonce, and
   storage are preserved.
4. `A` remains "delegated to `T`" post-SELFDESTRUCT — future
   `CALL A` still resolves to `T`'s code.
5. The self-beneficiary case (`SELFDESTRUCT(self)`) is a no-op
   on every client.

**Architecturally important**: SELFDESTRUCT cannot CLEAR an
EIP-7702 delegation. To clear, the authority must submit a new
type-4 tx with `target = 0x00…00`. Attackers controlling `T`
can drain `A`'s balance but cannot erase the contractual
delegation. This is a desirable property: the delegation
belongs to `A`'s keypair holder.

Cross-cuts with #38 (precompile target), #70 (EIP-6780 base),
#79 (EXTCODE* on delegated), #82 (cycles), #83
(executing-account identity), #88 (post-SELFDESTRUCT CALL),
#92 (STATICCALL gate), #109 (type-4 CREATE rejection), and
#149 (CREATE inside delegation) all consistent. Existing
protections compose correctly — no EIP-7702-specific check is
needed because the underlying SELFDESTRUCT primitive does the
right thing when fed the executing-account address.

No code changes warranted. F1.1 (canonical balance sweep
preserving designator) is the simplest verification target.
F2.1 (attacker drains via delegated SELFDESTRUCT) is the
strongest end-to-end test of the architectural property —
confirming the delegation persists despite a hostile target.

## Empirical anchor (geth, Prague, runtime)

`items/150/probe/check_selfdestruct_delegated.go` exercises six
scenarios against geth `v1.17.2-107-gefd6cdcff`. 29/29 checks
pass.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/150/probe/check_selfdestruct_delegated.go
```

| # | Scenario | Verifies | Result |
|---|---|---|---|
| F1.1 | `CALL A → T → SELFDESTRUCT(b)`; pre-state: `A.balance=1000`, `A.storage[0x42]=0xCAFEBABE`, `A.nonce=1` | H1–H4: `A.balance→0`, `b.balance→1000`, designator preserved (23 bytes), nonce preserved, storage preserved, T.balance untouched | ✓ |
| F1.2 | `CALL A → T → SSTORE(0x07, 0x99); SELFDESTRUCT(b)`; `A.balance=500` | sweep happens **and** the SSTORE in the same frame is committed: `A.storage[0x07]=0x99`, designator preserved | ✓ |
| F1.3 | `CALL A → T → SELFDESTRUCT(self)` (`ADDRESS; FF`); `A.balance=777` | H5: pure no-op — balance, code, nonce all unchanged | ✓ |
| F1.4 | two CALLs same outer frame: `CALL A; CALL A` where T does `SSTORE(counter+=1); SELFDESTRUCT(b)` each time; `A.balance=100` | designator persisted across the first SELFDESTRUCT — second CALL still resolves to T's code: `A.storage[0xAB]=2`, `b.balance=100` (sweep + 0), `A.balance=0`, designator preserved | ✓ |
| F2.2 | `STATICCALL → A → T → SELFDESTRUCT(b)` | write protection fires; **no state change**: `A.balance=2000` (unchanged), `b.balance=0`, designator preserved | ✓ |
| Sanity-6780 | direct (non-delegated) `CALL C → SELFDESTRUCT(b)` on a pre-existing 22-byte contract C | EIP-6780 base mechanism: balance sweep, **code preserved** (C is not same-tx-created) — proves the `!newContract` branch is what's hit in F1.1 too | ✓ |

The headline is F1.1 + F1.4 read together:

* F1.1 confirms a single `CALL A → T → SELFDESTRUCT(b)` sweeps
  `A.balance` to `b` while preserving everything else about `A`
  (designator, nonce, storage). This holds against the
  geth's `opSelfdestruct6780` `!newContract && this != beneficiary`
  branch at `core/vm/instructions.go:929-932` reviewed in
  *Findings*.

* F1.4 confirms the *architectural property* of the audit:
  SELFDESTRUCT cannot clear an EIP-7702 delegation. Two
  consecutive `CALL A`s land on T both times — `A.storage[0xAB]`
  reads `2` after the second call, proving the designator was
  resolved on both. The first sweep transferred 100 to the
  beneficiary; the second swept 0 (already drained).

F1.3 (self-target) verifies geth's combined `if !newContract &&
this != beneficiary` skip — both branches no-op when
`beneficiary == A`. F2.2 verifies the static-call gate
(`evm.readOnly` check at `instructions.go:910`) fires before
any state change. The Sanity-6780 check anchors the underlying
EIP-6780 mechanism: a pre-existing contract behaves the same
way as the delegated `A` because both have `IsNewContract = false`.

H1–H5 confirmed empirically in geth. The source-level review
covers besu (`SelfDestructOperation.java:124-144`), erigon
(`instructions.go:1335-1373`), revm
(`instructions/host.rs:317-363`), ethrex (`opcode_handlers/system.rs:517-580`),
and nethermind (`EvmInstructions.ControlFlow.cs:198-265`) — all
six implement the same composition of EIP-6780 +
executing-account-identity (#83) + non-flagging of auth-written
designators.
