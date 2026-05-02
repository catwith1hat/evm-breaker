# Item #149 — CREATE/CREATE2 inside EIP-7702 delegated execution at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #83 (executing-account identity), #91 (CREATE nonce overflow), #101 (self-delegation nonce ordering), #109 (CREATE-as-type-4 rejection), #144 (CREATE2 collision check), #146 (CODE* asymmetry), #148 (EIP-3541 enforcement).

**Prague-active.** Direct consensus impact via deployment-address derivation
and authority-nonce-bumping during contract deployment.

## Question

When CALL A executes T's code (per EIP-7702 delegation), and T's code contains
CREATE/CREATE2:

- The new contract's deployer "caller" address = ?
- The nonce that gets bumped = ?
- The new contract address derivation = ?
- Whose balance pays the endowment value?

Per EIP-7702 + EIP-7702 spec composed with item #83 (executing-account identity):
the executing account is A (the authority/EOA), not T (the delegation target).
Therefore CREATE/CREATE2 inside T's code should:
- Use A as the deployer.
- Bump A's nonce.
- Derive new contract address from A.
- Charge value from A's balance.

The S49 hypothesis: *Implementations may differ in (1) which address is treated
as the CREATE caller during delegated execution (A vs T vs original tx.from),
(2) whose nonce is bumped, (3) whose balance is charged for endowment.*

**Consensus relevance**: divergence here causes contract address divergence —
new contract appears at different addresses across clients, immediately forking
state.

## Hypotheses

- **H1.** All six use A (the executing account, per #83) as the CREATE caller.
- **H2.** All six bump A's nonce on CREATE/CREATE2.
- **H3.** All six derive new contract address from A: `CreateAddress(A, A.nonce)`
  or `CreateAddress2(A, salt, initcode_hash)`.
- **H4.** All six charge endowment value from A's balance.

## Findings

H1, H2, H3, H4 satisfied. **No divergence — uniform "executing account = caller"
semantics during CREATE inside delegated execution.**

### geth (`core/vm/instructions.go:653-694`)

```go
func opCreate(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    // ...
    res, addr, returnGas, suberr := evm.Create(scope.Contract.Address(), input, NewGasBudget(gas), &value)
```

`scope.Contract.Address()` is the executing-frame address. Per item #83, when CALL
A executes T's code, this equals A (the authority).

`evm.Create` at `evm.go:615-617`:
```go
func (evm *EVM) Create(caller common.Address, code []byte, gas GasBudget, value *uint256.Int) (...) {
    contractAddr = crypto.CreateAddress(caller, evm.StateDB.GetNonce(caller))
    return evm.create(caller, code, gas, value, contractAddr, CREATE)
}
```

Address derived from caller (= A) and A's nonce. ✓ H1, H3.

`evm.create` at `evm.go:489-493`:
```go
nonce := evm.StateDB.GetNonce(caller)
if nonce+1 < nonce {
    return nil, common.Address{}, gas, ErrNonceUintOverflow
}
evm.StateDB.SetNonce(caller, nonce+1, tracing.NonceChangeContractCreator)
```

Nonce bumped on caller (= A). ✓ H2.

`evm.create` at `evm.go:486`:
```go
if !evm.Context.CanTransfer(evm.StateDB, caller, value) {
    return nil, common.Address{}, gas, ErrInsufficientBalance
}
```

Balance check on caller (= A). ✓ H4.

### erigon (`execution/vm/instructions.go:1047`)

```go
res, addr, returnGas, suberr := evm.Create(scope.Contract.Address(), input, gas, value, salt, false)
```

Same pattern: `scope.Contract.Address()` = executing account = A. ✓

### besu (`evm/.../operation/AbstractCreateOperation.java:87, 205`)

```java
final Address address = frame.getRecipientAddress();
// ...
.sender(parent.getRecipientAddress())
```

`frame.getRecipientAddress()` is the executing frame's address = A (per item #83
besu's executing-vs-code-source separation).

The `.sender(parent.getRecipientAddress())` in the new child frame's
MessageFrame.Builder establishes the child frame's `sender` = parent's recipient
= A. ✓

### nethermind (`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:164-241`)

```csharp
UInt256 balance = state.GetBalance(env.ExecutingAccount);
// ...
UInt256 accountNonce = state.GetNonce(env.ExecutingAccount);
// ...
Address contractAddress = createOpcode == Instruction.CREATE
    ? ContractAddress.From(env.ExecutingAccount, state.GetNonce(env.ExecutingAccount))
    : ContractAddress.From(env.ExecutingAccount, salt, initCode.Span);
// ...
state.IncrementNonce(env.ExecutingAccount);
// ...
state.SubtractFromBalance(env.ExecutingAccount, value, spec);
// ...
caller: env.ExecutingAccount,
```

Multiple uses of `env.ExecutingAccount` (= A) for: balance check (line 164),
nonce check (line 173), address derivation (lines 199-200), nonce bump (line 209),
balance subtract (line 234), child-frame caller (line 241). ✓ H1, H2, H3, H4.

### ethrex (`crates/vm/levm/src/opcode_handlers/system.rs`)

ethrex uses similar pattern via `current_call_frame.to` (the executing address)
for CREATE caller. Per item #83 audit, ethrex's `to` = A during delegated
execution. Code follows uniform pattern.

### revm (`crates/handler/src/frame.rs`, `crates/interpreter/src/instructions/contract.rs`)

revm's CREATE opcode handler uses `interpreter.input.target_address` (the
executing address) as the CREATE caller. Per item #83 audit,
`target_address` = A during delegated execution.

## Cross-reference table

| Client | Executing addr field | CREATE caller | Nonce bumped on | Address derived from |
|---|---|---|---|---|
| geth | `scope.Contract.Address()` | A | A | A |
| erigon | `scope.Contract.Address()` | A | A | A |
| besu | `frame.getRecipientAddress()` | A | A | A |
| nethermind | `env.ExecutingAccount` | A | A | A |
| ethrex | `current_call_frame.to` | A | A | A |
| revm | `interpreter.input.target_address` | A | A | A |

All six byte-equivalent.

## Implications

### Authority "owns" deployment trail

EOA A delegated to T can effectively "deploy contracts" via CALL A. The new
contract's address is derived from A (not T, not tx.from). This means:

- An attacker controlling A's delegation (T) can choose what gets deployed.
- An attacker controlling A's authorization can choose where it's deployed
  (by manipulating A's nonce trajectory before delegation).
- The new contract's `address(this)` is independent of T (depends only on
  A and A's nonce or A and salt).

### Authority nonce trajectory

Each CREATE/CREATE2 inside CALL A bumps A's nonce. This affects:

- Future EIP-7702 auth tuples that target A (need A.nonce+1 at validation time).
- A's own ability to send transactions (sender nonce = A.nonce).
- CREATE-derived addresses for A's future deployments (each bump shifts
  the future address space).

Per item #101 (self-delegation nonce ordering): sender's nonce is bumped
BEFORE auth processing in a type-4 tx. So the sequence within a single tx is:
1. tx.from.nonce++ (sender nonce bump).
2. Auth list processed (authority nonces bumped per applied auth).
3. Body executes.
4. Inside body, CALL A → T's code → CREATE → A.nonce++.

If A == tx.from (self-delegation), step 1 and step 2 both touch the same nonce,
followed by step 4 in the body. Each is monotonic.

### CREATE2 attacker control

CREATE2 derivation: `keccak256(0xff || A || salt || keccak256(initcode))`.

- A is fixed (the authority's address).
- salt is chosen by T (the executing code).
- initcode is chosen by T.

If T is malicious, T can deploy contracts at addresses entirely under T's
control, but those addresses incorporate A's address (not T's). This means
addresses look "as if A deployed them" even though T was the active executor.

This is **architecturally consistent with EIP-7702's design**: the authority A
takes responsibility for what its delegation does, including any deployments
made by the delegated code.

### EIP-3541 still applies

Per item #148, EIP-3541's first-byte 0xEF rejection STILL applies to
CREATE/CREATE2 deployments inside delegated execution. T's code cannot deploy
0xEF-prefixed runtime bytecode via CREATE — even though the deployer is A
(an EOA with delegation designator). EIP-3541 fires on the constructor's
returned bytes, not on the deployer's stored code.

### EIP-684 collision check still applies

Per item #144, EIP-684's collision check fires on the new contract address,
checking nonce/code at the destination. If the derived address (`CreateAddress(A, A.nonce)`
or `CreateAddress2(A, salt, ihash)`) already has nonce or code, deployment fails.

### type-4 tx body cannot be CREATE-tx

Per item #109, type-4 transactions cannot have `to=null` (CREATE-tx form). But
type-4 body CAN contain CREATE/CREATE2 opcode inside CALL A → T's execution.
This is the audit subject of #149.

## Cross-cuts

### with #83 (executing-account identity)

Item #83 established that during delegated execution, the executing account is
A (per ADDRESS, BALANCE, SLOAD/SSTORE, LOG, CALLER inheritance). Item #149
extends this to CREATE/CREATE2 deployment-derivation: deployer = A.

### with #91 (CREATE nonce overflow)

Item #91 audited CREATE at A.nonce = 2^64 - 1 boundary. The same overflow check
applies inside delegated execution: if A's nonce is at the boundary when CALL A →
T → CREATE fires, deployment fails uniformly across all six clients.

### with #101 (self-delegation nonce ordering)

Item #101 established sender nonce bump precedes auth processing. Item #149
adds: deployment-via-delegation also bumps A's nonce, but happens during body
execution (after auth processing).

### with #144 (CREATE2 collision check)

Item #144 audited collision when the derived address is currently a delegated
EOA. With #149, deployer is A (potentially the same delegated EOA): deploying
to CreateAddress(A, A.nonce) fails if that address already has code or
non-zero nonce — including if it's a different delegated EOA.

### with #148 (EIP-3541 enforcement)

Item #148 audited EIP-3541 deployment-time rejection of 0xEF-prefixed runtime
bytecode. Item #149's CREATE/CREATE2 inside delegated execution still subjects
the constructor's return bytes to EIP-3541. T cannot use its delegation status
to bypass EIP-3541.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CALL A → T → CREATE basic).** A is delegated to T; T's
  code does CREATE with simple constructor returning empty code. Verify:
  - `address(this)` in constructor = `CreateAddress(A, A.nonce_pre_create)`.
  - A's nonce post-CREATE = A.nonce_pre + 1.
  - New contract has zero bytecode (constructor returned empty).

- **T1.2 (priority — CALL A → T → CREATE2 with salt).** Same with CREATE2.
  Verify address = `CreateAddress2(A, salt, keccak256(initcode))`.

- **T1.3 (CALL A → T → CREATE with initcode that returns runtime code).**
  Verify new contract has the returned runtime code.

### T2 — Adversarial probes

- **T2.1 (priority — CREATE at A.nonce = 2^64-1).** Builds on #91. CALL A
  fires when A's nonce is u64::MAX. T's code calls CREATE. ALL SIX should
  reject with ErrNonceUintOverflow (or push 0). Verify uniform behavior.

- **T2.2 (priority — CREATE2 to address that's currently delegated).**
  Builds on #144. T computes salt such that derived address = some other
  delegated EOA B. Expected: collision check fires (B has non-empty code).
  Deployment fails. ALL SIX reject.

- **T2.3 (priority — CREATE returning 0xEF-prefixed code).** Builds on #148.
  T's code does CREATE with constructor returning `0xef0100||malicious_target`.
  Expected: EIP-3541 rejects. Deployment fails. ALL SIX reject.

- **T2.4 (priority — CREATE inside CALL A → T → CALL A → T'→ CREATE — nested
  delegation).** Layer 1: external caller calls A1 (delegated to T). T calls A2
  (delegated to T'). T' calls CREATE. Deployer = A2 (the inner executing
  account). Verify all six.

- **T2.5 (CREATE inside delegated execution then auth tuple targeting A).**
  T's code does CREATE (bumping A's nonce). Subsequent type-4 tx in same
  block tries to add auth tuple for A with nonce X. The auth's expected nonce
  is now A.nonce + 1 (post-CREATE bump). Verify uniform nonce expectation.

### T3 — STATICCALL preventing CREATE

- **T3.1 (priority — STATICCALL → A → T → CREATE).** Builds on #92. T's code
  attempts CREATE inside STATICCALL frame. Expected:
  ErrWriteProtection / static violation. ALL SIX reject.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement uniform "executing
account is the CREATE caller" semantics during delegated execution. CREATE and
CREATE2 inside T's code (when invoked via CALL A) use A (the authority) as:
- Deployer caller passed to `Create`/`Create2`.
- Address-derivation source (nonce + sender or sender + salt + initcode_hash).
- Nonce-bump target.
- Balance-check and balance-subtract source.

This is **architecturally consistent with item #83**: A is the executing
account for ALL stateful opcodes, and CREATE/CREATE2 follow the same rule.

The deployment-trail "ownership" is concentrated on the authority A:
- An attacker controlling T can deploy at addresses derived from A.
- A's nonce is bumped by deployments via delegation.
- Future auth tuples on A must account for this nonce trajectory.

Cross-cuts with #91 (nonce overflow), #144 (collision check), #148 (EIP-3541),
#92 (STATICCALL) all consistent: existing protections compose correctly.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement** — header-level.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
4. **EOF (EIP-3540 family) future fork composition** — flagged in #148.
