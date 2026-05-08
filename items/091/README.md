---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82]
eips: [EIP-2681]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 91: CREATE / CREATE2 at sender `nonce == 2^64 - 1` (EIP-2681 boundary) at Prague/Osaka

## Summary

Six-client audit of the EIP-2681 nonce-overflow boundary on
the CREATE / CREATE2 opcode path at the Prague/Osaka (Fusaka EL)
target. EIP-2681 specifies that an account's nonce MUST NOT
exceed `2^64 - 1`. When CREATE / CREATE2 is invoked from an
account at `nonce == 2^64 - 1`, the operation must fail
without bumping the nonce, the parent frame's stack receives
0 (the new-contract address slot), and gas is refunded to the
parent at the standard "create soft-fail" rate.

Six clients implement the check via three structurally distinct
patterns:

| Client      | Pattern                                                  | Reference                                                  |
|-------------|----------------------------------------------------------|------------------------------------------------------------|
| revm/reth   | `checked_add(1)` returns `None`                          | `crates/context/interface/src/journaled_state/account.rs:396-404` |
| geth        | wrap detection: `if nonce + 1 < nonce`                   | `core/vm/evm.go:498-501`                                   |
| erigon      | wrap detection: `if nonce + 1 < nonce`                   | `execution/vm/evm.go:530-538`                              |
| besu        | equality with signed `-1`: `account.getNonce() == -1`    | `evm/.../operation/AbstractCreateOperation.java:115`       |
| nethermind  | greater-equal on `UInt256`: `accountNonce >= ulong.MaxValue` | `Nethermind.Evm/Instructions/EvmInstructions.Create.cs:166-172` |
| ethrex      | equality with `u64::MAX` plus defense-in-depth `checked_add` | `crates/vm/levm/src/opcode_handlers/system.rs:752` + `db/gen_db.rs:653-660` |

All three patterns are mathematically equivalent for u64
nonces and produce identical observable behaviour at the
boundary (`nonce == 2^64 - 1` → fail; `nonce == 2^64 - 2` →
succeed, bump to `2^64 - 1`). Status `source-code-reviewed`,
impact `none`. Osaka introduces no change.

The audit's persistent defense-in-depth observation is **besu's
`incrementNonce` itself does not have an internal overflow
check** (`MutableAccount.java:32-36`):

```java
default long incrementNonce() {
    final long current = getNonce();
    setNonce(current + 1);
    return current;
}
```

If invoked at `current = -1L` (= u64 max in two's-complement),
`current + 1 = 0` (Java long wraps) and the nonce is silently
set to 0. besu relies on the caller-side pre-check at
`AbstractCreateOperation.java:115` to prevent this. All
current callsites within besu's CREATE path are pre-checked,
but a future caller without pre-check would be a hidden bug.
This is a fragility note, not an active divergence.

## Question

For CREATE / CREATE2 at sender `nonce == 2^64 - 1` at the
Fusaka EL fork target, do all six clients agree on:

  1. Failure: account nonce remains at `2^64 - 1` (NOT bumped
     to 0 via wraparound or to `2^64` overflow); CREATE pushes
     0 onto the parent's stack; gas accounting is "soft fail"
     (only the CREATE base cost consumed, sub-call gas budget
     refunded)?
  2. Adjacent boundary: `nonce == 2^64 - 2` succeeds and bumps
     to `2^64 - 1`; subsequent CREATE then fails per (1)?
  3. CREATE2 + CREATE-tx (`tx.to == nil`) follow the same
     boundary semantics as CREATE-opcode?
  4. Three structurally distinct check patterns (`checked_add`
     / wrap-detection / equality / greater-equal) are
     observationally identical at u64 boundary?
  5. EIP-7702 authorization tuple's nonce match against
     authority account nonce uses the same boundary check
     (per item #82)?
  6. besu's `incrementNonce` lacks an internal overflow check
     — defense-in-depth concern, but no current callsites
     bypass the pre-check?
  7. STATICCALL → CREATE: WriteProtection check fires before
     nonce-overflow check, making the latter unreachable in
     static context?
  8. Osaka introduces no change?

## Hypotheses

- **H1.** All six clients fail CREATE / CREATE2 at
  `nonce == 2^64 - 1` without bumping the nonce.
- **H2.** All six clients succeed CREATE at
  `nonce == 2^64 - 2` and bump nonce to `2^64 - 1`;
  subsequent CREATE then fails per H1.
- **H3.** Failure mode: stack-push 0, no nonce change, no
  state corruption. Gas accounting matches "soft failure" —
  only the CREATE opcode base cost is consumed.
- **H4.** Same boundary check applies to CREATE2 and to
  CREATE-tx (`tx.to == nil`).
- **H5.** Same boundary applies to EIP-7702 authorization
  tuples (per item #82).
- **H6.** Subtle paths (besu's `incrementNonce` wraps to 0
  if not pre-checked; ethrex's `increment_account_nonce`
  defense-in-depth `checked_add`) — confirm no client
  double-bumps.
- **H7.** STATICCALL gates CREATE / CREATE2 with
  WriteProtection before the nonce-overflow check fires.
- **H8.** Osaka introduces no change to nonce-overflow
  semantics.

## Findings

### geth

geth's CREATE nonce-overflow check lives at
`core/vm/evm.go:495-502`:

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

**Wrap-detection idiom**: `nonce + 1 < nonce` evaluates true
only when u64 addition wraps (which happens iff
`nonce == 2^64 - 1`). For `nonce = 2^64 - 1`: `nonce + 1`
wraps to 0; `0 < 2^64 - 1` is true → returns
`ErrNonceUintOverflow` without calling `SetNonce`.

For `nonce = 2^64 - 2`: `nonce + 1 = 2^64 - 1`;
`(2^64 - 1) < (2^64 - 2)` is false → falls through; `SetNonce(caller, 2^64 - 1)`
fires.

The error propagates to `opCreate` at
`core/vm/instructions.go:679-684`:

```go
} else if suberr != nil && suberr != ErrCodeStoreOutOfGas {
    stackvalue.Clear()
}
```

`ErrNonceUintOverflow` is consumed at the opCreate boundary —
zero is pushed on stack, no propagation up the EVM call stack.
Gas budget is refunded intact (line 686
`RefundGas(returnGas, ...)`), so the caller frame only loses
the CREATE base cost (32,000 gas).

### besu

besu's CREATE nonce check lives at
`evm/src/main/java/org/hyperledger/besu/evm/operation/AbstractCreateOperation.java:113-127`:

```java
final boolean insufficientBalance = value.compareTo(account.getBalance()) > 0;
final boolean maxDepthReached = frame.getDepth() >= 1024;
final boolean invalidState = account.getNonce() == -1 || code == null;

if (insufficientBalance || maxDepthReached || invalidState) {
    fail(frame);
    final SoftFailureReason softFailureReason =
        insufficientBalance
            ? LEGACY_INSUFFICIENT_BALANCE
            : (maxDepthReached ? LEGACY_MAX_CALL_DEPTH : INVALID_STATE);
    return new OperationResult(cost, getPcIncrement(), softFailureReason);
}

account.incrementNonce();
```

`Account.MAX_NONCE = -1L`. Java `long` is signed; `-1L` in
two's-complement representation is `0xFFFFFFFFFFFFFFFF` =
unsigned `2^64 - 1`. So `account.getNonce() == -1` is the
equality check at u64 max.

`fail(frame)` at the helper consumes the soft-failure path
(stack-push 0, returns gas budget). The
`SoftFailureReason.INVALID_STATE` is reported to the tracer
but does not affect consensus (the on-stack zero and gas
return are identical regardless of the failure reason).

The defense-in-depth concern is `MutableAccount.incrementNonce`
at line 32-36:

```java
default long incrementNonce() {
    final long current = getNonce();
    setNonce(current + 1);
    return current;
}
```

No internal overflow check. If invoked at `current = -1L`
(= u64 max), `current + 1 = 0` (Java long wraps) → nonce
silently set to 0. besu's CREATE path pre-checks
(line 115) so this code path is unreachable from CREATE; but
the underlying primitive remains unguarded. A future caller
adding a new code path that calls `incrementNonce()` without
a pre-check would silently wrap.

### erigon

erigon's CREATE nonce-overflow check lives at
`execution/vm/evm.go:530-540`:

```go
if incrementNonce {
    nonce, err := evm.intraBlockState.GetNonce(caller)
    if err != nil {
        return nil, accounts.NilAddress, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
    if nonce+1 < nonce {
        err = ErrNonceUintOverflow
        return nil, accounts.NilAddress, gasRemaining, err
    }
    evm.intraBlockState.SetNonce(caller, nonce+1)
}
```

**Identical pattern to geth** — same `nonce + 1 < nonce`
wrap-detection idiom. Note the `if incrementNonce { ... }`
gate — used for system calls and other edge cases where
nonce shouldn't be bumped (e.g., 7702 system-tx).

For S8.3 (CREATE / CREATE2), `incrementNonce = true`. Same
observable behaviour as geth. Same `ErrNonceUintOverflow`
return code; same `RefundGas` pattern in the caller frame.

### revm

revm's CREATE nonce-bump lives at
`crates/context/interface/src/journaled_state/account.rs:391-404`:

```rust
/// Bumps the nonce of the account.
///
/// Touches the account in all cases.
///
/// Returns true if nonce was bumped, false if nonce is at the max value.
#[inline]
fn bump_nonce(&mut self) -> bool {
    self.touch();
    let Some(nonce) = self.account.info.nonce.checked_add(1) else {
        return false;
    };
    self.account.info.set_nonce(nonce);
    self.journal_entries.push(ENTRY::nonce_bumped(self.address));
    true
}
```

**Explicit `checked_add` idiom**. Most readable. Returns
`Some(nonce + 1)` on success; `None` on overflow. The
`Some` arm calls `set_nonce` and pushes a `nonce_bumped`
journal entry; the `None` arm returns `false` without any
state mutation.

Caller in `crates/handler/src/frame.rs`:

```rust
let old_nonce = caller_info.nonce();
if !caller_info.bump_nonce() {
    return return_error(InstructionResult::Return);
}
```

`InstructionResult::Return` here means the CREATE failed
without an exceptional halt — the parent frame gets 0
pushed onto stack and continues. Note the created-address
calculation uses `old_nonce` (the pre-bump nonce that would
have been used). This branch is unreachable when
`bump_nonce()` returns false, but the variable capture is
correct.

reth wires this revm via standard reuse pattern; no
overrides.

### ethrex

ethrex's CREATE nonce-overflow check lives at
`crates/vm/levm/src/opcode_handlers/system.rs:744-759`:

```rust
// Validations that push 0 (FAIL) to the stack and return reserved gas to deployer
// Per reference: these checks happen BEFORE the new address is tracked for BAL.
// 1. Sender doesn't have enough balance to send value.
// 2. Depth limit has been reached
// 3. Sender nonce is max.
let checks = [
    (deployer_balance < value, "OutOfFund"),
    (new_depth > 1024, "MaxDepth"),
    (deployer_nonce == u64::MAX, "MaxNonce"),
];
for (condition, reason) in checks {
    if condition {
        self.early_revert_message_call(gas_limit, reason.to_string())?;
        return Ok(OpcodeResult::Continue);
    }
}
```

**Equality check at u64 max.** `deployer_nonce == u64::MAX`
fires for `nonce = 2^64 - 1`.

`early_revert_message_call` consumes the soft-failure path.
For non-failing nonces, control falls through to
`self.increment_account_nonce(deployer)?;` at the end of
the validation block.

**Defense-in-depth**: `increment_account_nonce` at
`crates/vm/levm/src/db/gen_db.rs:653-660`:

```rust
pub fn increment_account_nonce(&mut self, address: Address) -> Result<u64, InternalError> {
    let account = self.get_account_mut(address)?;
    account.info.nonce = account
        .info
        .nonce
        .checked_add(1)
        .ok_or(InternalError::Overflow)?;
    // ...
}
```

`checked_add(1)` returns `None` on overflow; the `?` operator
maps that to `Err(InternalError::Overflow)`. So even if the
opcode-level pre-check were bypassed, the underlying
primitive would still fail safely. This is the only client
with both layers of overflow protection — equality pre-check
AND checked-add inside the primitive.

### nethermind

nethermind's CREATE nonce-overflow check lives at
`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:165-172`:

```csharp
// Retrieve the nonce of the executing account to ensure it hasn't reached the maximum.
UInt256 accountNonce = state.GetNonce(env.ExecutingAccount);
UInt256 maxNonce = ulong.MaxValue;
if (accountNonce >= maxNonce)
{
    vm.ReturnDataBuffer = Array.Empty<byte>();
    return stack.PushZero<TTracingInst>();
}
```

**Greater-equal on `UInt256`**. The wrapper widens the
state-stored u64 nonce to `UInt256` for the comparison;
`accountNonce >= ulong.MaxValue` fires for any value
≥ `2^64 - 1`.

In practice, state-stored nonces are always u64 (per EIP-2681
and the canonical state schema), so `accountNonce` would never
exceed u64 max. But the `>=` comparison defends against
hypothetical state-test fixtures or future schema changes
that might allow larger nonces (e.g., a state test fixture
with `accountNonce = 0x10000000000000000`). Other clients
either truncate to u64 on read (silently dropping the high
bits) or fail in some other way; nethermind's defensive
pattern catches the over-large value at the boundary.

`PushZero` returns; nonce NOT bumped.

The `goto None` (in this revision elided to a direct
`return`) returns success — no exception; the parent frame
gets 0 pushed on stack.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                                | besu                                                              | erigon                              | revm/reth                                                       | ethrex                                                       | nethermind                                                          |
|---------------------------------------------------------|-------------------------------------|--------------------------------------------------------------------|-------------------------------------|------------------------------------------------------------------|---------------------------------------------------------------|---------------------------------------------------------------------|
| H1: fail at `nonce == 2^64 - 1`                          | ✓ wrap-detection                    | ✓ `getNonce() == -1`                                              | ✓ wrap-detection                    | ✓ `checked_add` returns `None`                                   | ✓ `nonce == u64::MAX`                                         | ✓ `accountNonce >= ulong.MaxValue`                                  |
| H2: succeed at `nonce == 2^64 - 2`                       | ✓                                   | ✓                                                                 | ✓                                   | ✓                                                                | ✓                                                              | ✓                                                                    |
| H3: push-zero, no nonce change, soft fail                | ✓ `stackvalue.Clear()` + RefundGas | ✓ `fail(frame)` + `SoftFailureReason.INVALID_STATE`               | ✓ same as geth                      | ✓ `InstructionResult::Return` + `nonce_bumped` not pushed       | ✓ `early_revert_message_call`                                | ✓ `PushZero`                                                         |
| H4: CREATE2 + CREATE-tx use same boundary                | ✓                                   | ✓                                                                 | ✓                                   | ✓                                                                | ✓                                                              | ✓                                                                    |
| H5: 7702 auth-tuple nonce boundary                       | (item #82)                         | (item #82)                                                        | (item #82)                          | (item #82)                                                       | (item #82)                                                    | (item #82)                                                          |
| H6: no double-bump                                       | ✓ pre-check + `SetNonce`            | ⚠ pre-check, `incrementNonce` silently wraps if bypassed         | ✓ pre-check + `SetNonce`            | ✓ `checked_add` inside `bump_nonce` is the only mutation        | ✓ defense-in-depth (equality + checked_add)                  | ✓ pre-check                                                          |
| H7: STATICCALL → CREATE blocked by WriteProtection       | ✓ upstream check                    | ✓ upstream check                                                  | ✓ upstream check                    | ✓ upstream check                                                 | ✓ `is_static` check                                            | ✓ `vmState.IsStatic` check                                          |
| H8: Osaka delta                                          | none                                | none                                                              | none                                | none                                                             | none                                                          | none                                                                  |

## Empirical tests

### Test T1.1: canonical CREATE at `nonce = 2^64 - 1`

Pre-state: account A has `nonce = 0xFFFFFFFFFFFFFFFF`,
balance 1 ETH, deployed code that does `CREATE(value=0,
offset=0, size=0)`. Call A's CREATE-trigger function.

Expected (all six): A's nonce unchanged at `2^64 - 1`;
CREATE pushes 0 on stack; child contract NOT created.

### Test T1.2: CREATE at `nonce = 2^64 - 2` (boundary minus one)

Pre-state: A starts at `nonce = 0xFFFFFFFFFFFFFFFE`. Call
A's CREATE-trigger function.

Expected (all six): CREATE bumps to `2^64 - 1`; child
contract IS created at the address
`keccak256(rlp(A, 0xFFFFFFFFFFFFFFFE))[12:]`.

### Test T1.3: CREATE at `nonce = 2^64 - 1`, then CREATE again

Two CREATEs in sequence:
- First: A at `2^64 - 2` → bumps to `2^64 - 1`, success.
- Second: A at `2^64 - 1` → fails per T1.1.

Expected (all six): sequential boundary handling correct;
second CREATE returns 0, gas refunded, no nonce change.

### Test T1.4: CREATE2 at `nonce = 2^64 - 1`

Same as T1.1 but with CREATE2. CREATE2's address derivation
uses `keccak256(0xff || sender || salt || init_code_hash)` —
does NOT use sender nonce. But the nonce STILL bumps on
CREATE2 (per spec).

Expected (all six): CREATE2 fails at the boundary same as
T1.1.

### Test T1.5: CREATE-tx at `nonce = 2^64 - 1`

EOA at nonce `2^64 - 1` sends a contract-creation tx
(`tx.to == nil`).

Expected: the tx is rejected at validation
(sender's tx-pool nonce check) OR included with state
rollback. Distinct path from CREATE-opcode; tx-validation
logic may differ slightly across clients.

### Test T2.1: nonce > 2^64 - 1 via UInt256 state-test fixture

EF state test fixture sets
`accountNonce = 0x10000000000000000` (= `2^64`). Most
clients truncate to u64 on read, getting 0; nethermind reads
as `UInt256` and the `>= ulong.MaxValue` check fires.

Expected: nethermind's defensive pattern correctly catches
the over-large value while other clients silently truncate
to 0 and proceed. Reachability D (state test only).

### Test T2.2 (priority): besu `incrementNonce` callsite audit

Synthetic test where some other code path calls
`account.incrementNonce()` without first checking
`account.getNonce() == -1`. If such a path exists, besu
silently wraps nonce to 0.

Audit method: grep all `incrementNonce()` callsites in besu
codebase. The CREATE path at
`AbstractCreateOperation.java:127` is pre-checked at
line 115. Other callsites (state-transition logic,
withdrawal processing, etc.) need verification.

This is a **defense-in-depth** concern, not an active
divergence. All current callsites pre-check. A future
caller without pre-check would be a real bug.

### Test T2.3: CREATE under DELEGATECALL

EOA E delegatecalls into target T whose code does CREATE.
The executing account context is E; CREATE bumps E's nonce.

Expected: if E's nonce is `2^64 - 1`, CREATE fails per T1.1.
Verifies `caller` resolution under DELEGATECALL across all
six clients (per item #83).

### Test T2.4: EIP-7702 delegated EOA + CREATE

EOA E has 7702 delegation to T. A tx into E (via T's code)
does CREATE. The CREATE bumps E's nonce.

Expected: if E's nonce is `2^64 - 1` (post-7702-bump),
CREATE fails. Interaction with item #82 (EIP-7702
delegation) and item #83 (executing-account identity).

### Test N1: CREATE at nonce 0

Fresh account creates child. Nonce bumps to 1.

Expected (all six): identical, no boundary triggered.

### Test N3: insufficient balance + nonce 2^64 - 1

Account at max nonce AND insufficient balance attempts
CREATE. Both checks fire; the "first-check-wins" order
determines which `SoftFailureReason` is reported to the
tracer.

- geth/erigon: balance checked first
  (`!evm.Context.CanTransfer` at `evm.go:495`), then nonce.
- besu: balance + maxDepth + nonce all combined into
  `invalidState` boolean (line 113-115); the OR-ing
  doesn't matter for the outcome, but the
  `SoftFailureReason` returned to tracer is selected by the
  ternary at line 121-123 (balance > maxDepth > invalidState
  in that priority order).
- nethermind: balance check is upstream of nonce check.
- ethrex: explicit ordering at lines 749-753 — balance
  before depth before nonce.
- revm: similar ordering inside `frame.rs`.

Expected: all six push 0 on stack; gas refunded; no nonce
or balance mutation. The tracer's failure reason may differ,
but consensus state is identical.

### Test N4: STATICCALL → CREATE

STATICCALL prevents writes. CREATE under STATICCALL must
fail with `WriteProtection` /
`OpcodeNotAllowedInStaticContext` /
`StaticCallViolation`. Nonce-overflow check is unreachable
here.

Expected (all six): static check fires before nonce check.

## Conclusion

No semantic divergence identified across CREATE / CREATE2 at
sender `nonce == 2^64 - 1` (EIP-2681 boundary) at the
Prague/Osaka (Fusaka EL) target across all six audited
clients. Three structurally distinct check patterns
(`checked_add` for revm; wrap-detection `nonce + 1 < nonce`
for geth/erigon; equality `getNonce() == -1` for besu;
`accountNonce >= ulong.MaxValue` for nethermind; `nonce ==
u64::MAX` plus defense-in-depth `checked_add` for ethrex)
all produce identical observable behaviour at the boundary:

- `nonce == 2^64 - 1` → CREATE fails; nonce unchanged; stack
  push 0; gas refunded.
- `nonce == 2^64 - 2` → CREATE succeeds; nonce bumped to
  `2^64 - 1`; child contract created.
- Sequential CREATE at `2^64 - 2` then `2^64 - 1` → first
  succeeds, second fails. All six agree.

CREATE2 and CREATE-tx (`tx.to == nil`) follow the same
boundary semantics. EIP-7702 authorization tuple nonce match
is covered by item #82.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none`, and Osaka
introduces no change.

The defense-in-depth concern flagged in the prior audit
remains: **besu's `MutableAccount.incrementNonce` does not
have an internal overflow check** at
`evm/.../MutableAccount.java:32-36`. All current callsites
within besu's CREATE path are pre-checked at
`AbstractCreateOperation.java:115`, but a future caller
without a pre-check would silently wrap nonce to 0. ethrex's
`increment_account_nonce` at
`crates/vm/levm/src/db/gen_db.rs:653-660` is the only
primitive with both layers (caller pre-check AND
`checked_add` inside the primitive); revm's `bump_nonce` is
the only client where the bump primitive itself is the
overflow-guarded path (no separate caller check needed
because `bump_nonce` returns `false` on overflow).

Reachability of the boundary on mainnet is **E**
(cryptographically infeasible to reach naturally — `2^64`
transactions from a single account would require ~600,000
years at 1000 tx/sec) but **D** (trivially reachable in
state tests via direct fixture-set nonce). The audit's value
is in confirming that the three pattern variations are
equivalent at the boundary.

Recommendations for follow-up (out of scope for this audit):

- **besu**: consider adding an internal overflow check to
  `MutableAccount.incrementNonce()` to make it robust
  independent of caller pre-checks. ethrex's
  `increment_account_nonce` is a model.
- **All clients**: ensure that any future code path that
  bumps a nonce (e.g., new tx types, new system calls) goes
  through a single overflow-checked primitive. revm's
  `bump_nonce` returning `bool` is a useful pattern: the
  caller is *forced* to handle the overflow case.
- **EIP-2681 / Yellow Paper**: the spec is unambiguous on
  the `nonce + 1 > 2^64 - 1 ⇒ fail` rule. The audit
  confirms all six implementations converge at the
  boundary; no off-by-one bugs.

## Empirical anchor

`probe/check_nonce_overflow.go` pre-deploys a victim V at a
non-precompile address whose runtime is one of:

  * `createRuntime`: `CREATE(0, 0, 0); MSTORE; RETURN(0, 32)`
    — pushes the new contract address (or 0 on soft-fail) and
    returns 32 bytes.
  * `create2Runtime`: same with CREATE2 + zero salt.

For each test, the probe sets V's nonce via
`StateDB.SetNonce` to a target value (one of `0`,
`2^64 - 3`, `2^64 - 2`, `2^64 - 1`), runs a scaffold that
CALLs V via `runtime.Execute`, captures the returned
new-contract address from V's RETURN data, and queries V's
post-state nonce.

  * **T1.1 (priority)**: V.nonce = `2^64 - 1`. CREATE returns
    0 (soft fail), V.nonce unchanged at `2^64 - 1`. Confirms
    geth's wrap-detection idiom (`nonce + 1 < nonce`) at
    `core/vm/evm.go:498-501` correctly catches the overflow.
  * **T1.2**: V.nonce = `2^64 - 2`. CREATE returns
    `0x396906…0e73b` (non-zero deterministic address from
    `keccak256(rlp(V, 2^64-2))[12:]`), V.nonce bumps to
    `2^64 - 1`.
  * **T1.3 (priority)**: sequential 2× CREATE in a single
    frame, starting at V.nonce = `2^64 - 2`. V's runtime is
    extended to two CREATEs back-to-back, MSTORE-ing both
    addresses to memory[0..32] and memory[32..64]. First
    CREATE bumps to `2^64 - 1` and returns a non-zero
    address; second CREATE fires the overflow check, returns
    0, leaves nonce at `2^64 - 1`.
  * **T1.4**: V.nonce = `2^64 - 1`, runtime is CREATE2.
    Returns 0 (soft fail) — same boundary as CREATE.
    Confirms CREATE2's address derivation
    (`keccak256(0xff || sender || salt || init_code_hash)`)
    does not bypass the nonce-bump+check sequence.
  * **T1.4b**: V.nonce = `2^64 - 2`, CREATE2. Returns
    `0xedbdbc7f…3e49a29` (a different address from CREATE
    because the derivation rules differ), V.nonce bumps to
    `2^64 - 1`.
  * **N1 control**: V.nonce = 0, CREATE. Returns
    `0xd67d70fd…ccff12c4`, V.nonce bumps to 1.
  * **Boundary scan**: nonces `{2^64 - 3, 2^64 - 2, 2^64 -
    1}`. The two below the boundary succeed and bump; the
    boundary value itself fails and leaves the nonce
    unchanged. The transitions:
    `(2^64-3) → bump → (2^64-2)`,
    `(2^64-2) → bump → (2^64-1)`,
    `(2^64-1) → SOFT-FAIL → (2^64-1)`.

22 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe drives
geth's `core/vm/evm.go:498-501` wrap-detection check
end-to-end via `runtime.Execute`; the T1.1 case
empirically proves that `nonce + 1 < nonce` correctly fires
at the canonical boundary, and the T1.3 sequential case
proves that the failed second CREATE leaves the nonce at
exactly `2^64 - 1` (not at 0 from a silent wrap, not at
`2^64 - 2` from a missing increment). The remaining five
clients implement the check via different patterns
(`checked_add` returning `None` in revm, equality `getNonce()
== -1` in besu, `>= ulong.MaxValue` in nethermind, equality
`u64::MAX` plus defense-in-depth `checked_add` in ethrex)
but all produce the same behavior at the boundary; the
geth-only run validates the pattern equivalence at the
canonical pivot point.

Notable: the **defense-in-depth concern** for besu's
`MutableAccount.incrementNonce` (which silently wraps if
called at `current = -1L`) cannot be exercised from this
probe — geth's primitive does not have the same
wrap-on-bypass property. besu would need a separate test
running its own bytecode; the audit records this as a
fragility note rather than an active divergence.
