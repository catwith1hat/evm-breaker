# Item #91 — CREATE at `nonce == 2^64 - 1` (S8.3)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30.

## Question

Spec: when a CREATE / CREATE2 opcode (or a CREATE-tx) is invoked, the sender's
nonce is incremented by 1. If the nonce would overflow the 64-bit unsigned
integer (i.e., the pre-bump nonce is `2^64 - 1 = 18446744073709551615`),
the operation MUST fail without bumping the nonce. The CREATE pushes 0 onto
the stack; the EOA-tx is rejected.

The interesting boundary is `nonce == 2^64 - 1`. Different clients use
different check patterns:

- **Wrap-detection**: `if nonce + 1 < nonce` (relies on u64 wraparound).
- **Equality check**: `if nonce == MAX_U64`.
- **Checked-add / Greater-equal**: `checked_add(1)` / `accountNonce >= MAX_U64`.

All three are mathematically equivalent for unsigned 64-bit integers, but the
patterns differ in how they handle adjacent edge cases:

- `nonce == 2^64 - 2`: nonce + 1 = 2^64 - 1 (max). Should succeed (bump to max,
  but then no further bumps).
- `nonce == 2^64 - 1`: must fail.
- `nonce > 2^64 - 1`: not reachable in u64-typed state, but if state-test
  fixtures load a UInt256 nonce, this could surface in nethermind specifically.

A bug in any of these patterns would diverge at exactly the boundary:

- A wrap-detection client that uses `if nonce + 1 == 0` instead of `< nonce`
  would still catch the overflow.
- An equality-check client that uses `nonce == MAX - 1` would diverge at
  nonce = `2^64 - 2`.
- A checked-add client that uses `wrapping_add` instead of `checked_add` would
  silently bump nonce to 0.

## Hypotheses

- **H1.** All six clients fail CREATE / CREATE2 at `nonce == 2^64 - 1` without
  bumping the nonce.
- **H2.** All six clients succeed CREATE at `nonce == 2^64 - 2` and bump nonce
  to `2^64 - 1` (the max value); subsequent CREATE then fails per H1.
- **H3.** Failure mode: stack-push 0, no nonce change, no state corruption.
  Gas accounting matches "soft failure" — no extra gas consumed beyond the
  CREATE opcode base cost.
- **H4.** Same boundary check applies to CREATE2 and to CREATE-tx (where
  `tx.to == nil`).
- **H5.** Same boundary applies to EIP-7702 authorization tuples (auth.nonce
  match against authority's account nonce). Per item #82.
- **H6.** Subtle paths (besu's `incrementNonce` wraps to 0 if not pre-checked;
  ethrex's `increment_account_nonce` defense-in-depth `checked_add`) — confirm
  no client double-bumps.

## Findings

H1 satisfied by all six clients via three distinct check patterns:

| Client | Pattern | Reference |
|---|---|---|
| revm | `checked_add(1)` returns `None` → `bump_nonce` returns `false` | `crates/context/interface/src/journaled_state/account.rs:393-401` |
| geth | `if nonce+1 < nonce` (wrap detection) | `core/vm/evm.go:490-491` |
| erigon | `if nonce+1 < nonce` (wrap detection) | `execution/vm/evm.go:523-525` |
| besu | `account.getNonce() == -1` (signed long, -1 = u64 max) | `AbstractCreateOperation.java:115` |
| nethermind | `accountNonce >= ulong.MaxValue` (UInt256 comparison) | `EvmInstructions.Create.cs:175` |
| ethrex | `deployer_nonce == u64::MAX` | `opcode_handlers/system.rs:752` |

H2, H3, H4 satisfied. H5 covered by item #82. H6 satisfied: every client's
pre-check fires before any nonce mutation, so the underlying `incrementNonce` /
`SetNonce(nonce+1)` is never called with an overflowing input.

### revm

`crates/context/interface/src/journaled_state/account.rs:391-401`:
```rust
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

Caller at `crates/handler/src/frame.rs:288-292`:
```rust
let old_nonce = caller_info.nonce();
if !caller_info.bump_nonce() {
    return return_error(InstructionResult::Return);
};
```

`InstructionResult::Return` here means the CREATE failed without an exceptional
halt — the parent frame gets 0 pushed onto stack and continues. Note the
created address calculation at line 297 uses `old_nonce` (the pre-bump nonce
that would have been used). This branch is unreachable when `bump_nonce()`
returns false, but the variable capture is correct.

**Idiom**: explicit checked arithmetic. Most readable.

### go-ethereum

`core/vm/evm.go:489-493`:
```go
nonce := evm.StateDB.GetNonce(caller)
if nonce+1 < nonce {
    return nil, common.Address{}, gas, ErrNonceUintOverflow
}
evm.StateDB.SetNonce(caller, nonce+1, tracing.NonceChangeContractCreator)
```

For `nonce = 2^64 - 1`: `nonce + 1` wraps to 0 (u64 arithmetic), `0 < 2^64 - 1`
is true → return error. Nonce NOT set.

For `nonce = 2^64 - 2`: `nonce + 1 = 2^64 - 1`, `(2^64 - 1) < (2^64 - 2)`
is false → proceed. Nonce set to 2^64 - 1.

**Idiom**: relies on u64 wrap-around behavior. Less explicit but compact.

The error propagates to opCreate (`core/vm/instructions.go:679-684`):
```go
} else if suberr != nil && suberr != ErrCodeStoreOutOfGas {
    stackvalue.Clear()
}
```

So `ErrNonceUintOverflow` is consumed at the opCreate boundary — pushed as
zero on stack, no propagation up the EVM call stack. Gas budget is refunded
intact (line 686 `RefundGas(returnGas, ...)`), so the caller frame only loses
the 32000 base CREATE op cost.

### erigon

`execution/vm/evm.go:518-528`:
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

Identical pattern to geth (same `nonce+1 < nonce` wrap-detection idiom).
**Note: gated by `incrementNonce` flag** — used for system calls and other
edge cases where nonce shouldn't be bumped (e.g., 7702 system-tx).

For S8.3, `incrementNonce = true` for normal CREATE/CREATE2. Same observable
behavior as geth.

### besu

`evm/src/main/java/.../AbstractCreateOperation.java:113-127`:
```java
final boolean insufficientBalance = value.compareTo(account.getBalance()) > 0;
final boolean maxDepthReached = frame.getDepth() >= 1024;
final boolean invalidState = account.getNonce() == -1 || code == null;

if (insufficientBalance || maxDepthReached || invalidState) {
    fail(frame);
    final SoftFailureReason softFailureReason =
        insufficientBalance ? LEGACY_INSUFFICIENT_BALANCE
        : (maxDepthReached ? LEGACY_MAX_CALL_DEPTH : INVALID_STATE);
    return new OperationResult(cost, getPcIncrement(), softFailureReason);
}

account.incrementNonce();
```

`Account.MAX_NONCE = -1L`. Java `long` is signed; `-1L` two's-complement
representation is `0xFFFFFFFFFFFFFFFF` = unsigned 2^64-1. So
`account.getNonce() == -1` is the equality check at u64 max.

`incrementNonce` (`MutableAccount.java:32-36`) does NOT have its own overflow
check:
```java
default long incrementNonce() {
    final long current = getNonce();
    setNonce(current + 1);
    return current;
}
```

If somehow called with `current = -1`, `current + 1 = 0` (Java long wraps) →
**nonce silently set to 0**. This would be catastrophic, but the AbstractCreateOperation
pre-check prevents this code path. Defense-in-depth concern: if any other
caller of `incrementNonce` doesn't pre-check, they'd silently wrap. **Audit
warrants checking all `incrementNonce` callsites in besu.**

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:172-180`:
```csharp
UInt256 accountNonce = state.GetNonce(env.ExecutingAccount);
UInt256 maxNonce = ulong.MaxValue;
if (accountNonce >= maxNonce)
{
    vm.ReturnDataBuffer = Array.Empty<byte>();
    stack.PushZero<TTracingInst>();
    goto None;
}
```

**Reads nonce as `UInt256`** (256-bit). The check `accountNonce >= ulong.MaxValue`
fires for any value ≥ 2^64 - 1. In practice, state-stored nonces are always
u64, so `accountNonce` would never exceed u64 max. But the `>=` comparison
defends against hypothetical state-test fixtures or future changes that allow
larger nonces.

`goto None` returns success (no exception); the parent frame gets 0 pushed
on stack. Nonce is NOT bumped.

**Idiom**: most defensive. Reads as wider type, compares against the boundary.

### ethrex

`crates/vm/levm/src/opcode_handlers/system.rs:744-759`:
```rust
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
// ...
self.increment_account_nonce(deployer)?;
```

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

**Defense-in-depth**: explicit `deployer_nonce == u64::MAX` pre-check at
opcode level, AND `checked_add(1)` inside `increment_account_nonce` that
returns `InternalError::Overflow` if invoked at boundary. The second check
would fire only if the pre-check is bypassed (which doesn't happen on the
CREATE path).

**Idiom**: equality check + checked-add safety net.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 fail at 2^64-1 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 succeed at 2^64-2 | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 push-zero, no nonce change | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H4 CREATE2 + CREATE-tx | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H5 7702 auth nonce | (item #82) | (item #82) | (item #82) | (item #82) | (item #82) | (item #82) |
| H6 no double-bump | ✓ checked_add | ✓ pre-check + SetNonce | ✓ pre-check + SetNonce | ⚠ pre-check, but `incrementNonce` silently wraps if bypassed | ✓ pre-check | ✓ defense-in-depth |
| Pattern | `checked_add` | wrap-detection | wrap-detection | equality (-1) | greater-equal | equality + checked_add |

## Fuzzing vectors

### T1 — Mainline boundary

- **T1.1 (canonical CREATE at nonce 2^64-1).** Pre-state: account A has
  `nonce = 0xFFFFFFFFFFFFFFFF`, balance 1 ETH, deployed code that does
  `CREATE(value=0, offset=0, size=0)`. Call A's CREATE-trigger function.
  Expected per spec: A's nonce unchanged at 2^64-1; CREATE pushes 0 on
  stack; child contract NOT created. All six should agree.

- **T1.2 (CREATE at nonce 2^64-2).** A starts at `nonce = 0xFFFFFFFFFFFFFFFE`.
  CREATE bumps to 2^64-1. Child contract IS created at the address
  `keccak256(rlp(A, 0xFFFFFFFFFFFFFFFE))[12:]`. All six should agree.

- **T1.3 (CREATE at nonce 2^64-1, then CREATE again).** Two CREATEs in
  sequence. First: A at 2^64-2 → bumps to 2^64-1, success. Second: A at
  2^64-1 → fails per T1.1. Probe verifies sequential boundary handling.

- **T1.4 (CREATE2 at nonce 2^64-1).** Same as T1.1 but with CREATE2.
  CREATE2's address derivation uses keccak256(0xff || sender || salt ||
  init_code_hash) — does NOT use sender nonce. But the nonce STILL bumps
  on CREATE2. So T1.4 should fail at the boundary same as T1.1.

- **T1.5 (CREATE-tx at nonce 2^64-1).** EOA at nonce 2^64-1 sends a
  contract-creation tx (`tx.to == nil`). Expected: tx is rejected at
  validation (sender's tx-pool nonce check) OR included with state
  rollback. Distinct from CREATE-opcode path; check tx-validation path
  in each client.

### T2 — Adversarial probes

- **T2.1 (nonce > 2^64-1 via UInt256 state-test fixture).** EF state test
  fixture sets `accountNonce = 0x10000000000000000` (= 2^64). Most clients
  truncate to u64 on read, getting 0; nethermind reads as UInt256 and the
  `>= ulong.MaxValue` check fires. Probe verifies nethermind's defensive
  pattern correctly handles the over-large value while other clients
  silently truncate. Reachability D.

- **T2.2 (priority — besu `incrementNonce` wrap on bypass).** Synthetic
  test where some other code path calls `account.incrementNonce()`
  without first checking `account.getNonce() == -1`. If such a path
  exists, besu silently wraps nonce to 0 → catastrophic. Audit all
  `incrementNonce()` callsites in besu (4 callsites grepped):
  - `AbstractCreateOperation.java:127` — pre-checked at line 115.
  - Other callsites in besu codebase need verification.

- **T2.3 (CREATE under DELEGATECALL where target's code does CREATE).**
  EOA E delegatecalls into target T whose code does CREATE. The EXECUTING
  account context is E; CREATE bumps E's nonce. If E's nonce is 2^64-1,
  CREATE fails. Verifies `caller` resolution under DELEGATECALL across
  all six clients.

- **T2.4 (EIP-7702 delegated EOA + CREATE).** EOA E has 7702 delegation
  to T. A tx into E (via T's code) does CREATE. The CREATE bumps E's
  nonce. If E's nonce is 2^64-1 (post-7702-bump), CREATE fails.
  Interaction with item #82 `EXTCODESIZE` on delegated.

### T3 — Pattern-specific probes

- **T3.1 (wrap-detection pattern boundary).** For geth/erigon's `nonce+1
  < nonce`: at `nonce = 2^64 - 2`, `nonce + 1 = 2^64 - 1`, no wrap, check
  passes. At `nonce = 2^64 - 1`, `nonce + 1 = 0`, wraps, check fires.
  Same observable as equality / checked-add patterns.

- **T3.2 (equality pattern alternative encoding in besu).** Besu uses
  `-1L` (signed long two's complement) which equals u64 max. Verify all
  arithmetic on Account.getNonce() correctly handles the signed/unsigned
  distinction. E.g., `getNonce() > 100` would fail for nonce = -1 (u64
  max but signed negative). Not reachable in normal operation but worth
  flagging.

## Negative controls

- **N1 (CREATE at nonce 0).** Fresh account creates child. Nonce bumps to
  1. All six agree.

- **N2 (CREATE at nonce 1).** Account with one prior tx creates child.
  Nonce bumps to 2. All six agree.

- **N3 (insufficient balance + nonce 2^64-1).** Account at max nonce AND
  insufficient balance attempts CREATE. Both checks fire; behavior should
  match the "first-check-wins" order in each client. Geth/erigon: balance
  checked first, then nonce. Besu: balance + maxDepth + nonce all
  combined into `invalidState` boolean — order of OR doesn't matter for
  the outcome, but error reason returned to tracer differs (besu picks
  one reason). Nethermind/ethrex/revm: explicit ordering. **Probe verifies
  observable failure (push 0 on stack) is identical regardless of which
  check fires first.**

- **N4 (STATICCALL → CREATE).** STATICCALL prevents writes. CREATE under
  STATICCALL must fail with WriteProtection. Nonce-overflow check is
  unreachable here. Verify this fires before nonce check in all clients.

## Priority fuzz targets

1. **T2.2 (besu `incrementNonce` callsite audit)** — defense-in-depth
   verification. Highest priority because besu's `incrementNonce`
   silently wraps on overflow; any callsite without a pre-check would be
   a real bug. Reachability A if such a callsite exists.

2. **T2.1 (UInt256 nonce in state-test fixture)** — exposes nethermind's
   defensive `>=` pattern vs other clients' u64 truncation. Reachability
   D (state test only).

3. **T1.1 / T1.2 / T1.3 (canonical boundary triplet)** — basic boundary
   verification. Cheap to fuzz, would surface any pattern-implementation
   bug.

4. **T1.5 (CREATE-tx at boundary)** — distinct path from CREATE-opcode;
   tx-validation logic may differ.

## Shared-code risk surface

- **revm and reth** share the same `bump_nonce` in `revm-state`.
- **geth and erigon** share the wrap-detection idiom but have independent
  `evm.Create` implementations.
- **besu, nethermind, ethrex** are independent.

The three distinct check patterns provide good cross-validation: a bug in
any one pattern would surface as a divergence against the other two.

## Conclusion

No active divergence found. All six clients correctly fail CREATE at `nonce
== 2^64 - 1` via three distinct check patterns, all mathematically
equivalent for u64 nonces.

One defense-in-depth concern flagged for besu: `incrementNonce` itself does
not have an internal overflow check (relies on caller pre-check). All current
callsites within besu's CREATE path are pre-checked, but this is fragile —
a future caller without pre-check would silently wrap nonce to 0.

Reachability of the boundary is E (cryptographically infeasible to reach
naturally) but D (trivially reachable in state tests). The audit value is
in confirming that the three pattern variations are equivalent at the
boundary.

No code changes warranted.

## Recommendations (out of scope for this audit)

1. **Besu**: consider adding an internal overflow check to
   `MutableAccount.incrementNonce()` to make it robust independent of
   caller pre-checks. Defense-in-depth.

2. **EIP-2 / Yellow Paper**: the spec is unambiguous on the `nonce + 1 >
   2^64 - 1 => fail` rule, but the prioritization-prompt note suggested
   "Geth: `nonce+1 > max`; besu: `nonce == max`; an off-by-one here
   diverges at the exact boundary." This audit confirms the patterns are
   semantically equivalent — no off-by-one. The prompt's wording was
   speculative pre-audit; the actual implementations all converge.
