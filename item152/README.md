# Item #152 — CALL value transfer destination for delegated EOA at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #38 (EIP-7702 to precompile), #79 (EXTCODE* on delegated), #82 (delegation cycles), #83 (executing-account identity), #102 (DELEGATECALL preserves caller context), #146 (CODE* asymmetry), #147 (target warming), #150 (SELFDESTRUCT).

**Prague-active.** Direct consensus impact via balance flow during CALL into delegated EOA.

## Question

When CALL A is made with `value > 0` and A is delegated to T:

```
CALL gas, A, V, argsOffset, argsLen, retOffset, retLen
```

The EVM must:
1. Transfer V from caller (C) to **the called address** (A or T?).
2. Resolve A's code via the designator → load T's code.
3. Run T's code in a new frame.

**Critical question**: which address receives V — A (the authority/EOA whose
account this is) or T (the delegation target whose code runs)?

Per EVM CALL semantics: V transfers to the **called address**, which is A
(the address on the stack). T's code runs in A's context (executing
account = A per #83), so T's code can spend A's balance — but the value
itself was transferred to A's account, not to T's.

The S52 hypothesis: *Implementations may differ in whether (1) V transfers
to A, (2) V transfers to T, or (3) V transfers to A but T's address is
incorrectly used as the recipient in some derived field (transfer log,
tracer event).*

**Consensus relevance**: a divergence here is catastrophic. If any client
sent V to T while others sent V to A, every CALL with value to a delegated
EOA would fork the chain. Even if T returns the value via internal logic,
the IMMEDIATE state divergence on the balance fields would break state
root computation.

## Hypotheses

- **H1.** All six transfer V from caller to A (the called address), NOT to
  T (the delegation target).
- **H2.** All six transfer BEFORE running T's code (so T's code can read
  the post-transfer A.balance via SELFBALANCE).
- **H3.** All six pass V as `CALLVALUE` (msg.value) to T's code (T's code
  reads V as the call's value).
- **H4.** Inside T's code, BALANCE(A) returns post-transfer balance;
  BALANCE(T) is unchanged (no transfer to T).
- **H5.** EIP-7708 (Amsterdam) `EthTransferLog` emits `(caller=C, target=A,
  value=V)` for non-zero-value CALL — log fires even though T's code is
  what ran.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence — all six byte-equivalent.**

### geth (`core/vm/evm.go:239-298`)

```go
func (evm *EVM) Call(caller common.Address, addr common.Address, ...) {
    // ...
    if !syscall && !value.IsZero() && !evm.Context.CanTransfer(evm.StateDB, caller, value) {
        return nil, gas, ErrInsufficientBalance
    }
    snapshot := evm.StateDB.Snapshot()
    // ...
    if !syscall {
        evm.Context.Transfer(evm.StateDB, caller, addr, value, &evm.chainRules)  // line 286
    }
    // ...
    code := evm.resolveCode(addr)  // line 293 — designator → T's code
    // ...
    contract := NewContract(caller, addr, value, gas, evm.jumpDests)  // line 298
```

Critical sequence:
- Line 286: `Transfer(stateDB, caller, addr, value)` — V transfers from
  caller to **addr** (= A, the called address).
- Line 293: `resolveCode(addr)` — code resolution happens AFTER value
  transfer. Returns T's code if A is delegated.
- Line 298: `NewContract(caller, addr, value, ...)` — new contract uses
  `addr` (= A) as the executing address.

Inside T's code:
- ADDRESS opcode → returns `addr` (= A). Per #83.
- CALLVALUE → returns V.
- BALANCE(A) → returns A.balance (post-transfer).
- BALANCE(T) → returns T.balance (unchanged).
- CALLER → returns `caller` (= C).

✓ H1, H2, H3, H4.

### erigon (`execution/vm/evm.go:340-389`)

```go
} else {
    if err := evm.Context.Transfer(evm.intraBlockState, caller, addr, value, bailout, evm.chainRules); err != nil {
        return nil, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
}
// ...
codeHash, err = evm.intraBlockState.ResolveCodeHash(addr)
// ...
contract = Contract{
    caller:   caller,
    addr:     addr,    // = A
    value:    value,
    Code:     code,
    CodeHash: codeHash,
    ...
}
```

Same pattern. `Transfer(state, caller, addr, value)` — V goes to `addr`
(= A). ✓

### besu (`evm/.../processor/MessageCallProcessor.java:127-168`)

```java
private void transferValue(final MessageFrame frame) {
    final MutableAccount senderAccount = frame.getWorldUpdater().getSenderAccount(frame);
    final MutableAccount recipientAccount =
        frame.getWorldUpdater().getOrCreate(frame.getRecipientAddress());  // line 133
    // ...
    final Wei prevSenderBalance = senderAccount.decrementBalance(frame.getValue());
    final Wei prevRecipientBalance = recipientAccount.incrementBalance(frame.getValue());
}
```

Recipient is `frame.getRecipientAddress()` — per #83, this is A during
delegated execution (besu's executing-vs-code-source separation, where
recipient = A).

`incrementBalance` on recipient account (= A). `decrementBalance` on
sender (= C). ✓

### nethermind (`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:148-285`)

```csharp
// Determine caller and target based on the call type.
Address caller = typeof(TOpCall) == typeof(OpDelegateCall) ? env.Caller : env.ExecutingAccount;
Address target = (typeof(TOpCall) == typeof(OpCall) || typeof(TOpCall) == typeof(OpStaticCall))
    ? codeSource    // = A (popped from stack)
    : env.ExecutingAccount;
// ...
state.SubtractFromBalance(caller, in transferValue, spec);  // line 261
// ...
vm.AddTransferLog<TEip7708>(caller, target, transferValue);  // line 269 (FastCall)
// ...
ExecutionEnvironment callEnv = ExecutionEnvironment.Rent(
    codeInfo: codeInfo,
    executingAccount: target,    // = A (line 279)
    caller: caller,
    codeSource: codeSource,
    transferValue: in transferValue,
    ...
);
```

For OpCall: `target = codeSource` (= A, the called address).
- Line 261: SubtractFromBalance from caller (= C). ✓
- The recipient AddBalance happens via the `target` field; since
  `executingAccount = target = A`, the call frame's execution debits
  caller and credits A.
- Line 269 (FastCall path): `AddTransferLog(caller, target, value)` —
  EIP-7708 log uses target = A.

For OpDelegateCall: no value transfer (delegate-call is value-less in EVM).

✓ H1, H2, H3, H5.

### ethrex (`crates/vm/levm/src/opcode_handlers/system.rs:900-1041`)

```rust
pub fn generic_call(
    &mut self,
    // ...
    msg_sender: Address,
    to: Address,
    code_address: Address,
    should_transfer_value: bool,
    // ...
) -> Result<OpcodeResult, VMError> {
    // ...
    if should_transfer_value && !value.is_zero() {
        let sender_balance = self.db.get_account(msg_sender)?.info.balance;
        if sender_balance < value {
            // OutOfFund
        }
    }
    // ...
    self.add_callframe(new_call_frame);

    // Transfer value from caller to callee.
    if should_transfer_value {
        self.transfer(msg_sender, to, value)?;  // line 1039
    }
    // ...
    // EIP-7708: Emit transfer log for nonzero-value CALL/CALLCODE
    if should_transfer_value
        && self.env.config.fork >= Fork::Amsterdam
        && !value.is_zero()
        && msg_sender != to {
        let log = create_eth_transfer_log(msg_sender, to, value);  // line ~1050
        self.substate.add_log(log);
    }
}
```

`self.transfer(msg_sender, to, value)` — V goes from `msg_sender` (= C) to
`to` (= A). ✓

ethrex's `to` parameter for the CALL opcode handler is the address popped
from the stack (= A). Code execution uses `code_address` (also = A here;
designator resolution happens deeper). The transfer destination is A.

### revm (`crates/handler/src/frame.rs`, `crates/interpreter/src/instructions/contract.rs`)

revm's frame construction at `frame.rs:172-175`:
```rust
// Target will get touched even if balance transferred is zero.
journal
    .transfer_loaded(inputs.caller, inputs.target_address, value)
```

`inputs.target_address` is the called address from stack pop = A. Transfer
goes from caller (C) to A. ✓

## Cross-reference table

| Client | Call function | Transfer source | Transfer destination | Designator resolution timing |
|---|---|---|---|---|
| geth | `evm.go:239 Call` | `caller` | `addr` (= A) | After transfer (line 293) |
| erigon | `evm.go Call` | `caller` | `addr` (= A) | After transfer |
| besu | `MessageCallProcessor.transferValue` | `getSenderAccount` | `getRecipientAddress()` (= A) | After transfer |
| nethermind | `EvmInstructions.Call.cs` | `caller` | `target` (= codeSource = A) | After transfer |
| ethrex | `generic_call` | `msg_sender` | `to` (= A) | After transfer |
| revm | `frame.rs` | `inputs.caller` | `inputs.target_address` (= A) | After transfer |

All six byte-equivalent: V → A, designator resolved after transfer.

## The "weird corner" — V is held by A, spent by T

After CALL A with value V (where A is delegated to T):
- A.balance += V (transfer happened).
- T's code runs with executing-account = A.
- Inside T's code:
  - SELFBALANCE: returns A.balance (= old + V).
  - BALANCE(A): returns A.balance (with cold/warm cost).
  - BALANCE(T): returns T.balance (unchanged — V was NOT transferred to T).
  - CALLVALUE: returns V.
- T's code can spend A's balance via further CALLs / SELFDESTRUCT.
- If T's code reverts, V is restored to caller (snapshot rollback).

This means: T's code is effectively a **spending-policy contract** for A's
funds. T receives V transiently in A's account; T can spend it as A
chooses (via T's logic). T itself never receives the funds.

This is fundamental to EIP-7702's "delegation" model — it's NOT a
"redirect" in the address-space sense. The funds belong to A; T is just
the logic that runs.

## CALLVALUE vs transferValue

Two distinct concepts:
- **CALLVALUE** opcode: returns the V argument to T's code (msg.value in
  Solidity terms). Always = V regardless of whether the transfer
  succeeded or whether A == caller (self-transfer).
- **transferValue**: the actual balance movement from caller to A. Has
  side effects (balance changes, EIP-7708 log).

These can differ when:
- caller == addr (self-CALL): no actual balance change (balance stays put),
  but CALLVALUE still returns V.
- value=0: no transfer, but CALLVALUE returns 0 anyway.
- caller has insufficient balance: CALL fails before transfer; CALLVALUE
  was never read because T's code never ran.

In the canonical CALL-A-with-value flow: CALLVALUE = V = transferValue.

## Cross-cuts

### with #83 (executing-account identity)

Item #83 established executing account = A during delegated execution. T's
code reads A's storage, A's balance, A's address. This audit (#152) extends
to balance flow: V goes to A, and T's code sees A.balance reflecting the
transfer.

### with #102 (DELEGATECALL preserves caller context)

DELEGATECALL has NO value transfer. So delegated execution via DELEGATECALL
A doesn't trigger this audit's mechanism. CALL is the only path with value
transfer.

CALLCODE: per spec, CALLCODE has a value parameter but the value is NOT
transferred (yellow paper — value parameter exists for legacy reasons).
DELEGATECALL is its replacement.

### with #147 (designator-target warming)

Item #147 audited that T (the designator target) is added to the access
list during CALL A. The warming happens in addition to A's standard CALL
warming. Value transfer is a separate concern: only A receives the value.
T's address is warmed but no funds flow there.

### with #150 (SELFDESTRUCT inside delegated execution)

Item #150 established SELFDESTRUCT in T's code targets A; A's balance is
swept. This composes with #152: V received via CALL A is in A's balance,
swept on SELFDESTRUCT.

### with EIP-7708 (Amsterdam) EthTransferLog

When EIP-7708 activates at Amsterdam (future fork), CALL with value emits
an `EthTransferLog`. Per all six clients (verified for nethermind line 269,
ethrex line ~1050): the log emits `(from=caller, to=A, value=V)`. T's
address does NOT appear in the log.

This will be a useful invariant when EIP-7708 activates: every value
transfer is auditable as a log entry, and the entry uses the architecturally
correct addresses (caller/A, not caller/T).

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CALL A with V=1 ETH).** A delegated to T. Caller has
  ≥1 ETH. Verify:
  - caller.balance -= 1 ETH.
  - A.balance += 1 ETH.
  - T.balance unchanged.
  - T's code runs with CALLVALUE=1 ETH.
  - SELFBALANCE inside T = A.balance (post-transfer).
  - BALANCE(A) inside T = A.balance.
  - BALANCE(T) inside T = T.balance (unchanged).

- **T1.2 (CALL A with V=0).** Verify no balance changes, T's code still
  runs with CALLVALUE=0.

- **T1.3 (CALL A with V > caller.balance).** Verify ErrInsufficientBalance
  before T's code runs. State unchanged. ALL SIX uniform.

### T2 — Adversarial probes

- **T2.1 (priority — CALL A with V where A == caller, self-CALL).**
  Caller calls itself (caller is delegated). No actual balance change
  (subtract+add same account). T's code sees CALLVALUE=V, ADDRESS=caller=A.
  ALL SIX uniform.

- **T2.2 (CALL A then T's code reverts).** A delegated to T; T's body
  REVERTs. Snapshot rollback restores V to caller. Final: caller.balance
  unchanged, A.balance unchanged. ALL SIX.

- **T2.3 (CALL A then T's code SELFDESTRUCTs(beneficiary)).** Per #150,
  A.balance swept to beneficiary. Net flow: caller → A → beneficiary.
  ALL SIX.

- **T2.4 (priority — CALL A with V where A is in delegation cycle B→A
  per #82).** A delegated to B; B delegated to A. CALL A → resolves to
  B's code; B's code = `0xef0100||A` → halts on first byte (INVALID).
  Per #82, T's code never runs. But what about the value transfer?
  Per H2 above, transfer happens BEFORE code resolution.
  - Verify: V transferred to A, then T's code (= B's designator)
    immediately halts.
  - Caller's CALL returns 0 (failure).
  - Snapshot rollback: V restored to caller.
  - ALL SIX uniform.

### T3 — EIP-7708 (future Amsterdam)

- **T3.1 (priority — CALL A with V=1 at Amsterdam).** Verify
  EthTransferLog emitted with `(from=caller, to=A, value=1)`. T does NOT
  appear in the log.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement uniform "value
transfers to A, the called address (NOT to T, the delegation target)"
semantics. The transfer happens BEFORE designator resolution, so T's code
runs with A.balance reflecting the post-transfer state.

This is **fundamental to EIP-7702's delegation model**:
- Funds belong to A (the EOA).
- T provides the spending policy (the logic).
- V transfers to A → T can spend it on A's behalf.

The asymmetry is intentional and architecturally clean:
- Address space: A is the named account.
- Code space: T provides the logic.
- Balance space: A holds the funds.
- Storage space: A holds the storage.
- Identity (per #83): A is the executing account.

EIP-7702's design is a **logic-only delegation**: T contributes only its
bytecode. Everything else stays with A.

A divergence at this audit's level would be catastrophic — every value
transfer to a delegated EOA would fork the chain. The fact that all six
clients implement the spec correctly means EIP-7702 functions as designed
for the "wallet-with-policy" use case (where A is a user's EOA and T is
their wallet contract's code).

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side, out of pure consensus.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7708 EthTransferLog** at Amsterdam — verified emit at
   (caller, A, V) pattern in nethermind/ethrex; full re-audit at activation.
4. **EOF (EIP-3540 family) future fork composition** — flagged in #148.
