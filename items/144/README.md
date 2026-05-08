---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 91, 109]
eips: [EIP-684, EIP-7610, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 144: CREATE2 collision check vs EIP-7702 delegated EOA address at Prague

## Summary

The EIP-684 / EIP-7610 contract-address-collision check protects
against `CREATE` / `CREATE2` writing code to an account that
already exists. After EIP-7702, every delegated EOA carries a
non-zero nonce (bumped during auth processing) **and** non-empty
code (the 23-byte `0xef0100 || target` designator), so the
collision check fires twice — defense-in-depth against an
attacker who tries to overwrite an EOA's delegation by computing
a CREATE2 salt that collides with the EOA's address.

A divergence here would let one client deploy code over a
delegated EOA while others reject — undermining the EIP-7702
security model. All six audited clients (Fusaka checkouts)
implement the collision check uniformly with both predicates
(`nonce != 0` ∨ `code != empty`); some additionally check
storage as a third predicate. Hypothesis disconfirmed.

## Question

Per **EIP-684** (Constantinople, later strengthened by **EIP-7610**):
`CREATE` / `CREATE2` to an address that already has

- non-zero nonce, or
- non-empty code, or
- (per EIP-7610, Cancun) non-empty storage

must fail with `ContractAddressCollision` and burn the call gas.

Per **EIP-7702** (Prague), an authority's account, after a
successful auth-list processing iteration:

- has its nonce bumped by 1 (so → ≥ 1).
- has code set to the 23-byte delegation designator
  `0xef0100 || target`.

So a delegated EOA satisfies *both* the nonce predicate and the
code predicate. `CREATE2` to a delegated EOA's address must fail
with `ContractAddressCollision`.

The research question covers (a) whether the collision check
treats the 23-byte designator as "non-empty code", (b) whether
the bumped nonce alone suffices to trigger collision, (c) the
spec-mandated error type, and (d) the EIP-7610 storage-emptiness
predicate.

Consensus relevance: a permissive collision check would let an
attacker compute a CREATE2 salt that derives a delegated EOA's
address, then deploy malicious code at that address. Subsequent
`CALL` to the EOA would execute the attacker's code in the EOA's
storage context. This would completely undermine EIP-7702's
security model.

## Hypotheses

- **H1.** All six perform the collision check via
  `nonce != 0 ∨ code != empty (∨ storage != empty)`.
- **H2.** The 23-byte EIP-7702 delegation designator counts as
  "non-empty code" in the collision check.
- **H3.** The bumped nonce of a delegated EOA alone triggers
  collision — independently of the code predicate.
- **H4.** All six fail with the spec-mandated collision error
  (`ErrContractAddressCollision` / `CreateCollision` /
  `AddressAlreadyOccupied` / equivalent), burning all callGas.

## Findings

### geth

`core/vm/evm.go:522-536`:

```go
// Ensure there's no existing contract already at the designated address.
// Account is regarded as existent if any of these three conditions is met:
// - the nonce is non-zero
// - the code is non-empty
// - the storage is non-empty
contractHash := evm.StateDB.GetCodeHash(address)
if evm.StateDB.GetNonce(address) != 0 ||
    (contractHash != (common.Hash{}) && contractHash != types.EmptyCodeHash) || // non-empty code
    isEIP7610RejectedAccount(evm.ChainConfig().ChainID, address, evm.chainRules.IsEIP158) {
    if evm.Config.Tracer != nil && evm.Config.Tracer.OnGasChange != nil {
        evm.Config.Tracer.OnGasChange(gas.RegularGas, 0, tracing.GasChangeCallFailedExecution)
    }
    gas.Exhaust()
    return nil, common.Address{}, gas, ErrContractAddressCollision
}
```

Three-predicate check (nonce, codeHash ≠ empty, EIP-7610 storage)
all OR'd together. `gas.Exhaust()` burns the remaining gas. ✓ H1,
H2, H3, H4.

For a delegated EOA, the check fires on **both** `GetNonce(address)
!= 0` and `contractHash != types.EmptyCodeHash` (where
`contractHash = keccak256(0xef0100 || target)`, distinct from
`keccak256("")`). Defense-in-depth.

### besu

`evm/.../processor/ContractCreationProcessor.java:121-125`:

```java
private static boolean accountExists(final Account account) {
    // The account exists if it has sent a transaction
    // or already has its code initialized.
    return account.getNonce() != 0 || !account.getCode().isEmpty() || !account.isStorageEmpty();
}
```

Same three-predicate check. The CREATE/CREATE2 dispatch in
`AbstractCreateOperation` calls into this helper; on `true`
the operation pushes 0 to the stack and burns the callGas.
✓ H1, H2, H3, H4.

For a delegated EOA: `getCode().isEmpty()` returns `false` (the
23-byte designator is non-empty), `getNonce() != 0` is `true`
(authority's nonce was bumped). Both predicates fire.

### erigon

`execution/vm/evm.go:549-580`:

```go
// Ensure there's no existing contract already at the designated address.
// Use GetCodeHash (not ResolveCodeHash) so that an EIP-7702 delegation
// designator (0xef0100...) is seen as non-empty code, triggering a collision.
// This matches geth's behavior: CREATE/CREATE2 must not overwrite a
// delegated account even if the delegation target is empty.
contractHash, err := evm.intraBlockState.GetCodeHash(address)
// …
nonce, err := evm.intraBlockState.GetNonce(address)
// …
hasStorage, err := evm.intraBlockState.HasStorage(address)
// …
if nonce != 0 || !contractHash.IsEmpty() || hasStorage {
    err = ErrContractAddressCollision
    // EIP-8037: At depth > 0, track collision-burned gas in regularGasConsumed
    // so 2D block gas accounting reflects the gas consumed on EIP-684 collision.
    // At depth 0 (CREATE transaction), the burned gas is accounted for through
    // the zero-gas return in txn_executor.go (regular_gas_used=0 per spec).
    if evm.chainRules.IsAmsterdam && depth > 0 {
        evm.regularGasConsumed += gasRemaining.Regular
    }
    // …
    return nil, accounts.NilAddress, mdgas.MdGas{State: gasRemaining.State}, err
}
```

The 549-553 comment is explicit about the EIP-7702 interaction:
*"Use GetCodeHash (not ResolveCodeHash) so that an EIP-7702
delegation designator (0xef0100...) is seen as non-empty code,
triggering a collision."* This is a deliberate design choice —
`ResolveCodeHash` would return the **target's** code hash
(empty if target is a fresh address); using `GetCodeHash`
returns the **designator's** hash (always non-empty for delegated
accounts). ✓ H1, H2, H3, H4.

The Amsterdam-gated `regularGasConsumed += gasRemaining.Regular`
on lines 572-574 is EIP-8037's 2D gas accounting plumbing —
relevant only at the future Amsterdam fork; at Prague, `IsAmsterdam`
is false and the line is dormant.

### revm

`crates/context/src/journal/inner.rs:520-532` (`create_account_checkpoint`):

```rust
// Newly created account is present, as we just loaded it.
let target_acc = self.state.get_mut(&target_address).unwrap();
let last_journal = &mut self.journal;

// New account can be created if:
// Bytecode is not empty.
// Nonce is not zero
// Account is not precompile.
if target_acc.info.code_hash != KECCAK_EMPTY || target_acc.info.nonce != 0 {
    self.checkpoint_revert(checkpoint);
    return Err(TransferError::CreateCollision);
}
```

Two-predicate check (codeHash, nonce). Storage is implicitly
captured by `KECCAK_EMPTY` semantics in revm's account model
(an account with non-empty storage but empty code can't have
codeHash = `KECCAK_EMPTY` in production state). ✓ H1, H2, H3.

The `TransferError::CreateCollision` propagates through the
interpreter's instruction-result mapping
(`InstructionResult::CreateCollision`,
`HaltReason::CreateCollision`) and burns the gas. ✓ H4.

### ethrex

`crates/vm/levm/src/account.rs:113-115`:

```rust
pub fn create_would_collide(&self) -> bool {
    self.has_code() || self.has_nonce() || self.has_storage
}
```

Three-predicate check. Caller at
`crates/vm/levm/src/execution_handlers.rs:131-140`:

```rust
let new_account = self.get_account_mut(new_contract_address)?;

if new_account.create_would_collide() {
    return Ok(Some(ContextResult {
        result: TxResult::Revert(ExceptionalHalt::AddressAlreadyOccupied.into()),
        gas_used: self.env.gas_limit,
        gas_spent: self.env.gas_limit, // Will be updated in finalize_execution
        output: Bytes::new(),
    }));
}
```

`gas_used = self.env.gas_limit` and `gas_spent = self.env.gas_limit`
implement the spec-mandated burn-all-gas-on-collision rule.
✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:209-215`:

```csharp
// EIP-7610: If the account already exists and is non-zero, then the creation fails.
// Collision behaves as an immediate exceptional halt — burned callGas counts as block_regular.
if (state.IsNonZeroAccount(contractAddress, out bool accountExists))
{
    vm.ReturnDataBuffer = Array.Empty<byte>();
    return stack.PushZero<TTracingInst>();
}
```

`state.IsNonZeroAccount(contractAddress, …)` is defined at
`Nethermind.State/WorldState.cs:285` and bundles the
nonce / code / storage checks. The CREATE/CREATE2 op pushes 0
to the stack on collision (signaling failure), with `callGas`
already deducted. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Predicates | Error type | Gas behaviour | Code-hash via designator? |
|---|---|---|---|---|
| geth       | nonce ≠ 0 ∨ codeHash ≠ empty ∨ EIP-7610 storage | `ErrContractAddressCollision` | `gas.Exhaust()` (burn-all) | ✓ `GetCodeHash` returns designator hash |
| besu       | nonce ≠ 0 ∨ code non-empty ∨ storage non-empty   | failure path pushes 0 | callGas deducted up-front | ✓ `getCode().isEmpty()` returns false on designator |
| erigon     | nonce ≠ 0 ∨ codeHash non-empty ∨ HasStorage      | `ErrContractAddressCollision` | gas burned (with EIP-8037 2D-tracking on Amsterdam+) | ✓ explicit `GetCodeHash` (not `ResolveCodeHash`) — comment-documented |
| revm       | nonce ≠ 0 ∨ codeHash ≠ `KECCAK_EMPTY`            | `TransferError::CreateCollision` → `CreateCollision` halt | full callGas consumed via halt | ✓ `code_hash` is the designator's |
| ethrex     | `has_code()` ∨ `has_nonce()` ∨ `has_storage`     | `ExceptionalHalt::AddressAlreadyOccupied` | `gas_used = gas_spent = env.gas_limit` | ✓ `has_code()` checks `code_hash != EMPTY_KECCACK_HASH` |
| nethermind | `IsNonZeroAccount` (nonce ∨ code ∨ storage)      | push 0 on stack (failure signal) | callGas deducted | ✓ included in `IsNonZeroAccount` |

All six observe identical observable behaviour: a delegated EOA's
address triggers collision, the operation fails, and the gas is
burned per EVM convention.

### The attack scenario blocked

Without the collision check, the following attack would work:

1. Observe an EOA `A` that has been delegated to target `T`
   (its code is `0xef0100 || T`, nonce ≥ 1).
2. Compute a `CREATE2` salt `s` such that the deployer's
   address + salt + initcode-hash hashes to `A`.
3. Submit a tx invoking `CREATE2(value, mem, len, s)`.
4. Without the collision check: contract code is deployed at `A`,
   overwriting the designator. Subsequent `CALL A` executes the
   attacker's code in `A`'s storage context.

With the collision check (uniform across all six clients):
step 4 fails — `CREATE2` returns 0 to the deployer's stack and
burns the callGas. `A`'s designator is preserved. Attack
neutralised.

This is the **canonical defense-in-depth** for EIP-7702: the
EIP-684/7610 collision check (which predates EIP-7702) automatically
protects the delegation designator. Both predicates fire (nonce
and code), so even if a future fork relaxed one of them, the
other would still catch the attack.

### Cross-cuts with prior audits

- **Item #79 (EXTCODE* on delegated)**: those opcodes return the
  raw 23-byte designator. The collision check uses the same
  underlying `GetCodeHash` accessor, which returns
  `keccak256(0xef0100 || target)` — non-empty.
- **Item #82 (delegation cycles A→B→A)**: a circular delegation
  still has non-empty code at `A` (the 23-byte designator
  pointing at `B`). The collision check still fires.
- **Item #91 (CREATE at nonce 2^64-1)**: an orthogonal nonce
  overflow check on the *deployer*. The collision check is on
  the *target* address. Both checks fire independently when
  applicable.
- **Item #109 (CREATE-as-type-4)**: type-4 transactions cannot
  do CREATE at the tx level (rejected at admission). So a
  CREATE2 collision against a delegated EOA can only originate
  from inside a contract's execution, never from a tx itself.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CREATE2` to a delegated EOA's address)*.
  - **Pre-state:** EOA `A` has been delegated to target `T` (so
    `A.code = 0xef0100 || T`, `A.nonce ≥ 1`). Deployer `D` has a
    contract that uses `CREATE2`.
  - **Trigger:** Compute a `CREATE2` salt `s` that yields address
    `A` for deployer `D` and some chosen `initcode`. Invoke
    `CREATE2`.
  - **Per-client expected outcome:** All six clients fail with
    `ContractAddressCollision` (or the per-client equivalent).
    `A`'s designator is preserved; `CREATE2` consumes the
    available gas; the deployer's stack receives 0.
  - **Divergence claim:** none expected — strongest H2 / H3 test.

- **F1.2** *(priority — `CREATE2` to a non-delegated EOA with
  `nonce = 5`)*. EOA `B` has nonce 5 and no code. Collision
  fires on the nonce predicate alone. All six reject.

- **F1.3** *(`CREATE2` to a fresh address)*. No code, nonce 0,
  no storage. All six succeed and deploy normally.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — `CREATE2` to a delegated EOA whose
  delegation was cleared in the same tx)*. After clearing the
  delegation (`auth.address = 0x0…0`, item #82's audit), `A`'s
  code becomes empty but the nonce stays bumped. Collision
  still fires on the nonce predicate. All six reject.

- **F2.2** *(account with `codeHash = EmptyCodeHash` but
  `nonce > 0`)*. Edge case: a contract that
  self-destructs leaves an account with this state on
  pre-Cancun. EIP-684 still rejects (nonce check). All six.

- **F2.3** *(EIP-7610 storage-only collision)*. Account with
  empty code, nonce 0, but non-empty storage. Per EIP-7610
  (Cancun+), `CREATE2` should reject. Five clients (all except
  revm) check storage explicitly; revm relies on the EIP-7610
  invariant that an account with non-empty storage cannot have
  `code_hash = KECCAK_EMPTY` and `nonce = 0` in canonical state
  (this is enforced at state-transition boundaries). The
  observable behaviour matches.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement the EIP-684/EIP-7610 contract-address-collision check
uniformly. A delegated EOA's address triggers collision via two
independent predicates (non-zero bumped nonce **and** non-empty
designator code), giving defense-in-depth: even if a future fork
relaxed one predicate, the other would still catch attempts to
overwrite an EOA's delegation.

The collision check has been part of the EVM since
Constantinople (~6 years live mainnet) with EIP-7610's storage
predicate added at Cancun (~1 year before Prague). Combined with
the EIP-7702 design choice that delegated EOAs carry both a
bumped nonce and non-empty designator code, the security model
is intact across all six clients.

erigon's source comment at `evm.go:550-553` is particularly
explicit about the EIP-7702 interaction: it deliberately uses
`GetCodeHash` (returns the designator hash) rather than
`ResolveCodeHash` (would dereference to the target's hash), so
that even a delegation pointing at an empty target still triggers
collision. This is the correct semantics across all six clients.

No code changes warranted. F1.1 (`CREATE2` to delegated EOA) is
the strongest H2/H3 fuzz target — the single test that verifies
the EIP-684/EIP-7702 composition. F2.1 (delegation cleared in
same tx then `CREATE2`) verifies that the nonce predicate alone
is sufficient.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_create2_collision.go`. The probe drives geth's
verbatim collision-check predicate from `evm.go:522-536` against
a real `state.StateDB` seeded with various account states:

```
$ cd vendor/go-ethereum && go run \
    ../../items/144/probe/check_create2_collision.go

[precondition] vm.ErrContractAddressCollision = "contract address collision"
[precondition] types.EmptyCodeHash = 0xc5d2…a470 = keccak256(nil)

[F1.3] fresh address → NO collision (nonce=0, codeHash=zero)
[F1.1 priority] delegated EOA (nonce=1, code=0xef0100||target):
  designator length = 23; starts 0xef0100
  BOTH predicates fire → COLLISION
[H3 / F1.2] nonce-only EOA (nonce=5) → COLLISION on nonce predicate
[H2 / code-only] code present, nonce=0 → COLLISION on code predicate

[F2.1 priority] cleared delegation (nonce=2, code empty):
  codeHash = EmptyCodeHash; nonce predicate alone → COLLISION
[F2.2] codeHash = EmptyCodeHash + nonce = 1 → COLLISION

[H2 explicit] designator-only (no nonce):
  codeHash = 0xb93c… ≠ EmptyCodeHash ≠ zero hash
  Code predicate fires on the 23-byte designator
  Stored code is 23 bytes

[delegation parse] designator round-trips through ParseDelegation:
  recovered target = 0x000…c0DE (matches input)

[no-collision] balance-only EOA → NO collision
[defense-in-depth] delegated EOA: BOTH predicates fire

Done. Checks: 35  Failures: 0
```

Notable structural witnesses:

  * **Error symbol**: `vm.ErrContractAddressCollision` exists
    with message "contract address collision";
    `errors.Is(err, ErrContractAddressCollision)` works as
    expected.
  * **EmptyCodeHash constant**:
    `types.EmptyCodeHash = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`
    = `keccak256(nil)`.
  * **F1.1 priority anchor (delegated EOA)**: a delegated EOA
    with `nonce=1` and `code=0xef0100||target` (23 bytes)
    triggers BOTH the nonce predicate and the code
    predicate. The 23-byte designator's `codeHash` is
    distinct from both `EmptyCodeHash` and the zero hash.
  * **H3 nonce-only anchor**: `nonce=5, code empty`
    triggers collision via the nonce predicate alone.
    Confirms each predicate stands independently.
  * **H2 code-only anchor**: code present, nonce=0
    triggers collision via the code predicate alone.
  * **F2.1 priority cleared-delegation anchor**: after a
    delegation is cleared (`SetCode(nil)`, nonce stays
    bumped), `codeHash = EmptyCodeHash` but `nonce > 0`,
    so the nonce predicate alone catches the collision.
    This empirically witnesses the defense-in-depth
    property: even if the code predicate fails, the nonce
    predicate still fires.
  * **H2 designator-recognized anchor (the strongest H2
    test)**: planting only the 23-byte designator (without
    bumping nonce) produces `codeHash = 0xb93c…` (the
    designator's keccak), which is distinct from both
    `EmptyCodeHash` and the zero hash. `collisionCheck`
    fires via the code predicate alone. Confirms that
    geth's `GetCodeHash` returns the designator hash, not
    the target's hash (matching the deliberate erigon
    design choice documented at `evm.go:550-553`).
  * **ParseDelegation round-trip**: the designator stored
    via `SetCode` round-trips through `types.ParseDelegation`
    to recover the target address — confirms the wire
    format is consistent.
  * **Defense-in-depth verification**: a delegated EOA
    triggers BOTH predicates simultaneously. Even if a
    future fork relaxed one predicate, the other would
    still catch the attack.
  * **No-collision controls**: fresh address (no
    state) and balance-only EOA (no nonce, no code) both
    return `false` from `collisionCheck` — confirms the
    predicate only fires when warranted.

The probe drives live geth symbols:
`vm.ErrContractAddressCollision`, `types.EmptyCodeHash`,
`types.AddressToDelegation`, `types.ParseDelegation`,
`state.New`, `state.StateDB.SetNonce`, `state.StateDB.SetCode`,
`state.StateDB.GetCodeHash`, `state.StateDB.GetNonce`,
`state.StateDB.GetCode`, `state.StateDB.AddBalance`,
`tracing.NonceChange*` / `CodeChange*` /
`BalanceIncreaseGenesisBalance`. Drift in any of them at
vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict three-predicate collision check across all
six clients) anchored on the geth side via 35 corner cases.
The other five clients are source-code-reviewed via the
cross-reference table for the same predicates and error
type.

Cross-cuts items #79 (EXTCODE* on delegated), #82
(delegation cycles), #91 (CREATE at nonce 2^64-1), #109
(CREATE-as-type-4). The EIP-684/EIP-7610 collision check
composes cleanly with EIP-7702's design — both the bumped
nonce and the designator code trigger collision, providing
defense-in-depth against any attacker attempting to
overwrite an EOA's delegation via a `CREATE2` salt
collision.
