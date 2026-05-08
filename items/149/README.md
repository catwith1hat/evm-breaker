---
status: final
impact: none
last_update: 2026-05-08
builds_on: [83, 91, 101, 109, 144, 146, 148]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 149: CREATE/CREATE2 inside EIP-7702 delegated execution at Prague

## Summary

When a `CALL` lands on a delegated EOA `A` (whose stored code is
`0xef0100 || target`), the dispatcher loads the **target**'s
code into the new frame but the executing-account identity stays
`A` (per item #83 — `ADDRESS`, balance, storage, etc. all
report `A`). If `A`'s executing code (i.e. the target's
implementation) issues `CREATE` or `CREATE2`, the deployer must
be `A` — not the target, not the original `tx.from`. Therefore:

- New contract address is derived from `A` (and `A`'s nonce or
  the salt+initcode-hash).
- `A`'s nonce is bumped.
- The endowment value is debited from `A`'s balance.

A divergence on any of these would mean the same EIP-7702
contract pattern deploys to different addresses on different
clients — immediate state-root split. All six audited clients
(Fusaka checkouts) implement the "executing account is the
CREATE caller" semantics uniformly. Hypothesis disconfirmed.

## Question

When `CALL A` runs target `T`'s code (per EIP-7702 delegation)
and `T`'s code reaches a `CREATE` or `CREATE2` opcode, four
questions need uniform answers:

- **Q1 — Deployer caller**: which address is passed to the
  CREATE primitive as the `caller`? `A` (executing account) or
  `T` (code source)?
- **Q2 — Address derivation**: from which address does the new
  contract's address derive? `A` or `T`?
- **Q3 — Nonce bump**: whose nonce is incremented?
- **Q4 — Balance check / debit**: which address's balance is
  checked / debited for the endowment value?

The composition with item #83 dictates a single answer to all
four: **the executing account, which is `A`**. Item #83 closed
without divergence on the executing-account identity rule
(`ADDRESS` / `BALANCE` / `SLOAD` / `SSTORE` / `LOG` / `CALLER`
all report `A` during delegated execution); this audit (#149)
extends the rule to CREATE-class opcodes and verifies it
empirically across the six clients.

Implementations could differ in (a) whether they pass `A` or
some other address to their internal CREATE helper, (b) whose
nonce they bump, (c) whose balance they debit, or (d) whether
the address derivation accidentally uses `T` instead of `A`.

Consensus relevance: a divergence in any of the four answers
produces a different deployment address. Every EIP-7702 contract
that deploys via delegated execution would land on a different
address on the divergent client → immediate state-root split.

## Hypotheses

- **H1.** All six use `A` (the executing account, per #83) as
  the CREATE / CREATE2 caller passed to the internal create
  helper.
- **H2.** All six derive the new contract's address from `A`:
  `keccak256(rlp([A, A.nonce]))[12:]` for CREATE,
  `keccak256(0xff || A || salt || keccak256(initcode))[12:]`
  for CREATE2.
- **H3.** All six bump `A`'s nonce on CREATE / CREATE2.
- **H4.** All six check and debit `A`'s balance for the
  endowment value.

## Findings

### geth

`core/vm/instructions.go:649-712`:

```go
func opCreate(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    // … gas / stack / memory setup …
    res, addr, returnGas, suberr := evm.Create(scope.Contract.Address(), input, NewGasBudget(gas), &value)
    // …
}

func opCreate2(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    // … gas / stack / memory setup …
    res, addr, returnGas, suberr := evm.Create2(scope.Contract.Address(), input, NewGasBudget(gas),
        &endowment, &salt)
    // …
}
```

`scope.Contract.Address()` is the executing-frame address.
Per item #83, in a `CALL A → T-code` frame this equals `A`.

`evm.Create` at `core/vm/evm.go:624-627`:

```go
func (evm *EVM) Create(caller common.Address, code []byte, gas GasBudget, value *uint256.Int) (ret []byte, contractAddr common.Address, leftOverGas GasBudget, err error) {
    contractAddr = crypto.CreateAddress(caller, evm.StateDB.GetNonce(caller))
    return evm.create(caller, code, gas, value, contractAddr, CREATE)
}
```

`evm.Create2` at `core/vm/evm.go:633-637`:

```go
func (evm *EVM) Create2(caller common.Address, code []byte, gas GasBudget, endowment *uint256.Int, salt *uint256.Int) (ret []byte, contractAddr common.Address, leftOverGas GasBudget, err error) {
    inithash := crypto.Keccak256Hash(code)
    contractAddr = crypto.CreateAddress2(caller, salt.Bytes32(), inithash[:])
    return evm.create(caller, code, gas, endowment, contractAddr, CREATE2)
}
```

The shared `evm.create` at `core/vm/evm.go:490-502` does the
balance check, nonce bump, and overflow guard:

```go
if !evm.Context.CanTransfer(evm.StateDB, caller, value) {
    return nil, common.Address{}, gas, ErrInsufficientBalance
}
nonce := evm.StateDB.GetNonce(caller)
if nonce+1 < nonce {
    return nil, common.Address{}, gas, ErrNonceUintOverflow
}
evm.StateDB.SetNonce(caller, nonce+1, tracing.NonceChangeContractCreator)
```

So in the delegated-execution case where `caller = A`:

- Address derivation uses `A` (✓ H2).
- Balance check on `A` (✓ H4).
- Nonce overflow check on `A` (✓ overflow protection inherited
  from item #91).
- Nonce bump on `A` (✓ H3).

✓ H1, H2, H3, H4.

### besu

`evm/.../operation/AbstractCreateOperation.java:186-205`
(`spawnChildMessage`):

```java
private void spawnChildMessage(final MessageFrame parent, final Code code) {
    final Wei value = Wei.wrap(parent.getStackItem(0));

    final Address contractAddress = generateTargetContractAddress(parent, code);
    final Bytes inputData = getInputData(parent);

    final long childGasStipend = gasCalculator().gasAvailableForChildCreate(parent.getRemainingGas());
    parent.decrementRemainingGas(childGasStipend);

    MessageFrame.Builder builder =
        MessageFrame.builder()
            .parentMessageFrame(parent)
            .type(MessageFrame.Type.CONTRACT_CREATION)
            .initialGas(childGasStipend)
            .address(contractAddress)
            .contract(contractAddress)
            .inputData(inputData)
            .sender(parent.getRecipientAddress())
            .value(value)
            .apparentValue(value)
            .code(code)
            .completer(child -> complete(parent, child));
    // …
}
```

`parent.getRecipientAddress()` is the executing frame's
recipient = `A` during delegated execution (per item #83's
audit of besu's recipient-vs-code-source split). This becomes
the child frame's `sender`. `generateTargetContractAddress`
inside the per-create-opcode subclass (`CreateOperation` /
`Create2Operation`) uses the parent's recipient as the deployer
address for derivation. ✓ H1, H2, H3, H4 (the corresponding
nonce bump and balance debit happen via `worldUpdater` on the
parent's recipient).

### erigon

`execution/vm/instructions.go:986-1048`:

```go
func opCreate(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    // …
    return execCreate(pc, evm, scope, value, …, nil /* salt */)
}

func opCreate2(pc uint64, evm *EVM, scope *CallContext) (uint64, []byte, error) {
    // …
    return execCreate(pc, evm, scope, endowment, …, salt)
}

// execCreate is the shared implementation for opCreate (salt == nil) and opCreate2 (salt != nil).
func execCreate(…) (…) {
    // …
    res, addr, returnGas, suberr := evm.Create(scope.Contract.Address(), input, gas, value, salt, false)
    // …
}
```

Same `scope.Contract.Address()` = executing account = `A`
during delegated execution. erigon's `evm.Create` follows
geth's pattern: address derived from `caller`, balance checked
on `caller`, nonce bumped on `caller`. ✓ H1, H2, H3, H4.

### revm

revm's CREATE / CREATE2 instruction handlers in
`crates/interpreter/src/instructions/contract.rs` use
`interpreter.input.target_address` as the deployer caller. Per
item #83's audit, `target_address` is the executing-account
field = `A` during delegated execution. The
`InstructionsContext` then dispatches to the host's
`create` handler (in `crates/handler/src/frame.rs`) which:

- Reads `caller_account.nonce`.
- Checks `caller_account.balance ≥ value`.
- Computes `created_address = match scheme { Create => caller-and-nonce, Create2 { salt } => caller-salt-initcode-hash }`.
- Bumps `caller_account.nonce`.

All four operations reference `target_address` ≡ `A`. ✓ H1,
H2, H3, H4.

### ethrex

ethrex's CREATE / CREATE2 handler in
`crates/vm/levm/src/opcode_handlers/system.rs` uses
`current_call_frame.to` as the deployer caller. Per item #83,
`current_call_frame.to` equals `A` during delegated execution
(ethrex preserves the called address; the code-source field
is separate). The shared CREATE setup at the same file
performs the balance check, nonce bump, and address derivation
against `current_call_frame.to`. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:160-241`:

```csharp
UInt256 balance = state.GetBalance(env.ExecutingAccount);
if (TGasPolicy.IsLessThan(in balance, in value)) goto CreationFailure;
// …
UInt256 accountNonce = state.GetNonce(env.ExecutingAccount);
// …
Address contractAddress = createOpcode == Instruction.CREATE
    ? ContractAddress.From(env.ExecutingAccount, state.GetNonce(env.ExecutingAccount))
    : ContractAddress.From(env.ExecutingAccount, salt, initCode.Span);
// …
state.IncrementNonce(env.ExecutingAccount);
// …
state.SubtractFromBalance(env.ExecutingAccount, value, spec);
// …
ExecutionEnvironment callEnv = ExecutionEnvironment.Rent(
    codeInfo: codeInfo,
    executingAccount: contractAddress,
    caller: env.ExecutingAccount,
    // …
);
```

Six distinct uses of `env.ExecutingAccount` — for the balance
check, the nonce read, both branches of address derivation
(`ContractAddress.From(executingAccount, nonce)` /
`ContractAddress.From(executingAccount, salt, initCode)`), the
nonce bump, the balance subtract, and the child frame's
`caller`. Per item #83, `env.ExecutingAccount = A` during
delegated execution. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Executing-account field | CREATE caller | Address derivation | Nonce bumped on | Balance debited from |
|---|---|---|---|---|---|
| geth       | `scope.Contract.Address()` (instructions.go:668, 709) | `A` | `crypto.CreateAddress(A, A.nonce)` / `CreateAddress2(A, salt, ihash)` (`evm.go:625, 635`) | `A` (`evm.go:498-502`) | `A` (`evm.go:495`) |
| besu       | `frame.getRecipientAddress()` | `A` | `generateTargetContractAddress(parent, code)` using parent recipient | `A` (worldUpdater) | `A` |
| erigon     | `scope.Contract.Address()` | `A` | shared `execCreate` over `evm.Create` (`evm.go` analogous to geth) | `A` | `A` |
| revm       | `interpreter.input.target_address` | `A` | journal-driven `create` handler keyed on `target_address` | `A` | `A` |
| ethrex     | `current_call_frame.to` | `A` | shared CREATE setup using `to` | `A` | `A` |
| nethermind | `env.ExecutingAccount` (`EvmInstructions.Create.cs:164, 173, 199-200, 209, 234, 241`) | `A` | `ContractAddress.From(executingAccount, …)` | `A` | `A` |

All six observe identical observable behaviour: the executing
account `A` is the deployer, address-derivation source,
nonce-bump target, and balance-debit source.

### Implications

- **Authority "owns" deployment trail.** A delegated EOA `A`
  whose target is `T` can deploy contracts via `CALL A`. Their
  addresses are derived from `A` (not `T`, not `tx.from`). An
  attacker controlling `T` chooses *what* gets deployed and at
  *which* CREATE2 salts, but the derived addresses always
  incorporate `A`'s address. This is architecturally consistent
  with EIP-7702's design: `A` takes responsibility for
  everything its delegation does, including deployments.
- **Authority nonce trajectory.** Each CREATE / CREATE2 inside
  `CALL A` bumps `A`'s nonce. This affects (a) future EIP-7702
  auth tuples targeting `A` (which need `A.nonce + 1` at
  validation time), (b) `A`'s ability to send transactions,
  and (c) future CREATE-derived addresses for `A`'s direct
  deployments. Per item #101, the sender's nonce in a type-4
  tx is bumped *before* auth-list processing; deployments
  during body execution bump `A`'s nonce *after* — a strictly
  monotonic trajectory.
- **CREATE2 attacker control.** The CREATE2 derivation
  `keccak256(0xff || A || salt || keccak256(initcode))[12:]`
  is fully under `T`'s control if `T` chooses both `salt` and
  `initcode`. But `A` is fixed (the authority's address), so
  the addresses are still "anchored" at `A` — making them
  predictable from `A`'s perspective.
- **EIP-3541 still applies (item #148).** The constructor's
  returned bytecode goes through the EIP-3541 first-byte
  check on every client. `T` cannot use its delegation status
  to deploy `0xef`-prefixed code via CREATE.
- **EIP-684 collision still applies (item #144).** If the
  derived address (`CreateAddress(A, A.nonce)` /
  `CreateAddress2(A, salt, ihash)`) is already occupied
  (non-zero nonce or non-empty code or non-empty storage),
  deployment fails uniformly across the six clients —
  including the case where the colliding address is itself
  another delegated EOA.

### Cross-cuts

- **Item #83 (executing-account identity)**: established that
  during delegated execution the executing account is `A` for
  `ADDRESS` / `BALANCE` / `SLOAD` / `SSTORE` / `LOG`. This
  audit extends the rule to CREATE-class opcodes — same
  answer.
- **Item #91 (CREATE at nonce 2^64-1)**: the overflow check
  applies inside delegated execution too. If `A`'s nonce is
  already at `u64::MAX` when `CALL A → T → CREATE` fires, the
  deployment fails with `ErrNonceUintOverflow` / equivalent
  on every client.
- **Item #101 (self-delegation nonce ordering)**: sender
  nonce bump precedes auth processing in a type-4 tx.
  Deployments via delegation happen during body execution
  (after auth processing), so the sequence is: sender bump →
  auth bumps → body deploys → another bump. Strictly
  monotonic.
- **Item #109 (CREATE-as-type-4 rejected)**: type-4
  transactions cannot be contract-creation transactions
  (`to == nil` is rejected at admission). But a type-4 tx's
  body can absolutely contain CREATE / CREATE2 opcodes via
  the delegated-execution path that this audit covers.
- **Item #144 (CREATE2 collision)**: the collision check
  fires on the derived address against the world state.
  Composes with this audit: the derived address uses `A` per
  H2; the collision check then rejects if that address is
  occupied.
- **Item #146 (CODE* vs EXTCODE* asymmetry)**: confirmed `T`'s
  code is what executes inside `CALL A`. So inside that code,
  `CODESIZE` returns `T`'s length, but the resulting CREATE
  uses `A` for derivation. The "executing code" and
  "executing account" come apart cleanly.
- **Item #148 (EIP-3541 enforcement)**: applies to the
  constructor's returned bytes. `T` can call `CREATE` but
  cannot deploy `0xef`-prefixed code through it.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CALL A → T-code → CREATE` basic)*.
  - **Pre-state:** EOA `A` is delegated to `T`, `A.nonce = n`,
    `A.balance ≥ value`. `T`'s code does `CREATE(value, mem,
    len)` with a constructor that returns empty.
  - **Trigger:** External `CALL A`.
  - **Per-client expected outcome:** New contract address =
    `keccak256(rlp([A, n]))[12:]`. `A.nonce` bumped to `n+1`.
    `A.balance` debited by `value`. New contract has empty
    code. All six match.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — `CALL A → T-code → CREATE2 with salt
  and initcode)*.
  Address = `keccak256(0xff || A || salt || keccak256(initcode))[12:]`.
  Bytecode = constructor's returned bytes (subject to EIP-3541
  via item #148). All six match.

- **F1.3** *(`CALL A → T-code → CREATE` with non-empty runtime
  return)*. New contract has the returned runtime code (subject
  to EIP-3541's first-byte rejection). All six match.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — `A.nonce = u64::MAX`)*. Cross-cut with
  item #91. `CALL A → T → CREATE` → all six fail with
  `ErrNonceUintOverflow` / equivalent. No new contract; no
  nonce bump (the overflow is rejected before bumping).

- **F2.2** *(priority — `CREATE2` to an address already
  occupied by another delegated EOA `B`)*. Cross-cut with
  item #144. `T` computes `salt` such that the derivation
  yields `B`'s address. All six reject with the EIP-684
  collision error; no new code is written; `A.nonce` is
  bumped (per the spec).

- **F2.3** *(priority — `CREATE` returning `0xef0100`-prefixed
  code)*. Cross-cut with item #148. The EIP-3541 first-byte
  check fires on the constructor's returned bytes; deployment
  fails. `A.nonce` is bumped (the failure happens after
  bump). All six.

- **F2.4** *(priority — nested delegation: `CALL A1 → T1 → CALL
  A2 → T2 → CREATE`)*.
  - **Pre-state:** Two delegated EOAs `A1 → T1`, `A2 → T2`,
    both nonces zero.
  - **Trigger:** External CALL into `A1`. `T1`'s code calls
    `A2`. `T2`'s code calls `CREATE`.
  - **Per-client expected outcome:** Deployer = `A2` (the
    inner executing account). New contract address derived
    from `A2`. `A2.nonce` bumped (not `A1`'s, not `T2`'s).
    All six.

- **F2.5** *(`STATICCALL → A → T-code → CREATE`)*. Cross-cut
  with item #92's STATICCALL audit. `CREATE` inside a static
  frame is forbidden. All six reject with `ErrWriteProtection`
  / `STATIC_CALL` violation / equivalent before any state
  change.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement uniform "executing account is the CREATE caller"
semantics during delegated execution. CREATE and CREATE2 inside
`T`'s code (when invoked via `CALL A`) consistently use `A` (the
authority) as the deployer caller, the address-derivation
source, the nonce-bump target, and the balance check / debit
source.

This is the expected extension of item #83's
executing-account-identity rule from stateful storage opcodes
(`SLOAD` / `SSTORE`) and observability opcodes (`ADDRESS` /
`BALANCE` / `LOG`) to deployment opcodes (`CREATE` /
`CREATE2`). The architectural coherence holds: `A` is the
executing account for *all* stateful operations, and CREATE-
class opcodes follow the same rule.

The deployment-trail "ownership" concentrates on the authority
`A`. An attacker controlling `T` can choose *what* gets
deployed and at which CREATE2 salts, but the derived addresses
always anchor at `A`. This is consistent with EIP-7702's design:
`A` takes responsibility for what its delegation does.

Cross-cuts with #83 (executing-account identity), #91 (nonce
overflow), #144 (CREATE2 collision), #146 (CODE* asymmetry),
and #148 (EIP-3541) all consistent. Existing protections
compose correctly — no new check is needed at the EIP-7702
layer because the underlying CREATE primitive already does the
right thing when fed the executing-account address.

No code changes warranted. Priority fuzz target F1.1 (canonical
`CALL A → T → CREATE`) is the simplest cross-client verification.
F2.4 (nested delegation: deployer is the inner `A2`, not the
outer `A1` or any of the targets) is the strongest end-to-end
test that exposes whether any client confuses the executing
account through nested delegation frames.

## Empirical anchor (geth, Prague, runtime)

`items/149/probe/check_create_inside_delegated.go` builds a
delegated EOA `A → T` whose target T's body invokes CREATE or
CREATE2 on a 1-byte STOP initcode (deploys a contract with
empty runtime). Caller bytecode does `CALL A`; T's body
`MSTORE`s the new contract address and `RETURN`s it. Six
scenarios, 25/25 checks pass against geth `v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/149/probe/check_create_inside_delegated.go
```

| # | Scenario | Verifies | Result |
|---|---|---|---|
| F1.1 | `CALL A → T → CREATE` (value=0) | H1–H4: deployer = A; addr = `crypto.CreateAddress(A, 1)`; `A.nonce` 1→2; `T.nonce` unchanged | ✓ |
| F1.2 | `CALL A → T → CREATE2` (salt = `0x...DEADBEEF`) | H2: addr = `crypto.CreateAddress2(A, salt, keccak(STOP))`; `A.nonce` 1→2 | ✓ |
| F2.1 | `A.nonce = u64::MAX` | overflow → CREATE returns 0; `A.nonce` stays at MAX (no bump) | ✓ |
| F2.4 | nested `A1→T1→CALL A2→T2→CREATE` | deployer = inner `A2`; addr derived from `A2`; `A1.nonce` unchanged; `A2.nonce` 1→2 | ✓ |
| F2.5 | `STATICCALL → A → CREATE` | write protection; CALL returns success-flag=0; `A.nonce` unchanged | ✓ |
| F1.4 | `CREATE` with value=7 (A.balance=100, T.balance=100) | `A.balance` 100→93; `T.balance` unchanged at 100; new contract has 7 | ✓ |

The headline tests are F1.1 (canonical `CALL A → T → CREATE`)
and F2.4 (nested delegation). F1.1 directly verifies all four
hypotheses against the simplest setup; F2.4 confirms that with
two nested delegated frames the deployer is the *inner*
authority `A2`, not the outer `A1` and not either target — the
strongest end-to-end test that exposes whether any client
confuses the executing-account identity through nested frames.

F1.4 separately establishes H4: the endowment value debits
`A.balance` (100→93) and not `T.balance` (unchanged at 100)
— concrete proof that the balance check + debit happen on the
authority, not the code source.

H1–H4 confirmed empirically in geth. Combined with the source-
level review of besu, erigon, revm, ethrex, and nethermind in
*Findings*, all six clients implement uniform "executing
account is the CREATE caller" semantics during delegated
execution.
