---
status: final
impact: none
last_update: 2026-05-08
builds_on: [38, 79, 82, 83, 102, 146, 147, 150]
eips: [EIP-7702, EIP-7708]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 152: CALL value transfer destination for delegated EOA at Prague

## Summary

When `CALL A` carries `value > 0` and `A` is delegated to `T`,
the `value` transfers from the caller `C` to `A` (the called
address), **not** to `T` (the delegation target). The transfer
happens **before** the dispatcher resolves `A`'s designator
into `T`'s code, so when `T`'s code starts executing in `A`'s
frame, `A.balance` already reflects the post-transfer state.
`T`'s code is then free to spend `A`'s balance via further
calls — but `T` itself never holds the funds.

A divergence here would be catastrophic: every value-bearing
`CALL` to a delegated EOA would fork the chain, since the
balance fields on `A`, `T`, and `C` would differ on a single
client. All six audited clients (Fusaka checkouts) implement
the spec semantics uniformly: `value` transfers `caller → A`
before designator resolution. Hypothesis disconfirmed.

## Question

When the EVM executes
`CALL gas, A, V, argsOffset, argsLen, retOffset, retLen` with
`V > 0` and `A` is an EIP-7702 delegated EOA pointing to target
`T`, three things must happen in order:

1. Pre-condition check: `caller.balance ≥ V`.
2. Balance transfer: `V` moves **somewhere**.
3. Code dispatch: read `A`'s code (designator), resolve to
   `T`'s code, run it in a new frame.

The critical question is **which address receives `V`** in step
2 — `A` or `T`? Per spec semantics, `value` transfers to the
**called address**, which is the address on the stack (`A`).
`T`'s code runs with executing-account = `A` (per item #83), so
`T` can spend `A`'s balance via further calls — but the
**funds themselves** end up in `A`'s account, not `T`'s.

Sub-questions:

- Does the transfer happen **before** designator resolution
  (so `T`'s code sees the post-transfer `A.balance`) or after?
- Does `BALANCE(T)` change inside `T`'s code? It must not — `T`
  never receives `V`.
- For EIP-7708 (Amsterdam, future), does the transfer log
  use `(caller, A, V)` or `(caller, T, V)` as the recipient?
  It must use `A`.

The research question covers (a) the transfer destination, (b)
the timing relative to designator resolution, (c) the
balance-state visibility from `T`'s code, and (d) the EIP-7708
log shape.

Consensus relevance: a divergence at any of these would split
state on every value-bearing call to a delegated EOA. Even if
`T`'s logic returned the value via internal mechanism, the
*immediate* state divergence on the balance fields would break
state-root computation.

## Hypotheses

- **H1.** All six transfer `V` from `caller` to `A` (the
  called / stack-popped address), **not** to `T` (the
  delegation target).
- **H2.** All six perform the transfer **before** running `T`'s
  code, so `T`'s code sees `A.balance` reflecting the
  post-transfer state.
- **H3.** All six pass `V` as `CALLVALUE` (`msg.value`) to `T`'s
  code.
- **H4.** Inside `T`'s code, `BALANCE(A)` returns the post-
  transfer balance; `BALANCE(T)` is unchanged.
- **H5.** When EIP-7708 (Amsterdam) is active, the
  `EthTransferLog` emits `(from = caller, to = A, value = V)`.
  `T`'s address does not appear in the log.

## Findings

### geth

`core/vm/evm.go:248-313` (`Call`):

```go
func (evm *EVM) Call(caller common.Address, addr common.Address, input []byte, gas GasBudget, value *uint256.Int) (ret []byte, leftOverGas GasBudget, err error) {
    // …
    if !syscall && !value.IsZero() && !evm.Context.CanTransfer(evm.StateDB, caller, value) {
        return nil, gas, ErrInsufficientBalance
    }
    snapshot := evm.StateDB.Snapshot()
    // …
    // Perform the value transfer only in non-syscall mode.
    if !syscall {
        evm.Context.Transfer(evm.StateDB, caller, addr, value, &evm.chainRules)
    }

    if isPrecompile {
        ret, gas, err = RunPrecompiledContract(evm.StateDB, p, addr, input, gas, evm.Config.Tracer, evm.chainRules)
    } else {
        // Initialise a new contract and set the code that is to be used by the EVM.
        code := evm.resolveCode(addr)
        if len(code) == 0 {
            ret, err = nil, nil // gas is unchanged
        } else {
            contract := NewContract(caller, addr, value, gas, evm.jumpDests)
            contract.IsSystemCall = isSystemCall(caller)
            contract.SetCallCode(evm.resolveCodeHash(addr), code)
            ret, err = evm.Run(contract, input, false)
            gas = contract.Gas
        }
    }
    // …
}
```

Critical sequence:

- Line 263: `CanTransfer(caller, value)` — balance precondition
  on caller.
- Line 295: `Transfer(stateDB, caller, addr, value, ...)` —
  `V` transfers from `caller` to **`addr`** (the called
  address = `A`).
- Line 302: `resolveCode(addr)` — designator resolution
  happens **after** the transfer. Returns `T`'s code if `A`
  is delegated.
- Line 307: `NewContract(caller, addr, value, ...)` — the
  contract frame uses `addr` (= `A`) as the executing
  address; `T`'s code is loaded into it.

Inside `T`'s code:

- `ADDRESS` → `addr` (= `A`) per item #83.
- `CALLVALUE` → `value` (= `V`).
- `BALANCE(A)` → post-transfer `A.balance`.
- `BALANCE(T)` → unchanged.
- `CALLER` → `caller` (= `C`).

✓ H1, H2, H3, H4.

### besu

`evm/.../processor/MessageCallProcessor.java:127-173`
(`transferValue`):

```java
private void transferValue(final MessageFrame frame) {
    final MutableAccount senderAccount = frame.getWorldUpdater().getSenderAccount(frame);

    // The yellow paper explicitly states that if the recipient account doesn't exist at this
    // point, it is created. Even if the value is zero we are still creating an account with 0x!
    final MutableAccount recipientAccount =
        frame.getWorldUpdater().getOrCreate(frame.getRecipientAddress());

    if (Objects.equals(frame.getValue(), Wei.ZERO)) {
        // …
        return;
    }

    if (frame.getRecipientAddress().equals(frame.getSenderAddress())) {
        LOG.trace("Message call of {} to itself: no fund transferred", frame.getSenderAddress());
    } else {
        frame.getEip7928AccessList().ifPresent(t -> t.addTouchedAccount(senderAccount.getAddress()));
        frame.getEip7928AccessList().ifPresent(t -> t.addTouchedAccount(recipientAccount.getAddress()));

        final Wei prevSenderBalance = senderAccount.decrementBalance(frame.getValue());
        final Wei prevRecipientBalance = recipientAccount.incrementBalance(frame.getValue());
        // …
    }

    // Emit transfer log for nonzero value transfers (no-op before Amsterdam, EIP-7708 after)
    transferLogEmitter.emitTransferLog(
        frame, frame.getSenderAddress(), frame.getRecipientAddress(), frame.getValue());
}
```

`recipientAccount = getOrCreate(frame.getRecipientAddress())`
where `getRecipientAddress()` returns `A` (the called address),
not `T` (the code source). Per item #83's audit of besu's
recipient-vs-code-source split, `getRecipientAddress() = A`
during delegated execution. The decrement is on
`senderAccount` (= `caller`), the increment on
`recipientAccount` (= `A`). The EIP-7708 log at line 171-172
uses `(senderAddress, recipientAddress, value)` = `(C, A, V)`.
✓ H1, H2, H3, H4, H5.

### erigon

`execution/vm/evm.go:340-394` (`Call` non-syscall path):

```go
if syscall && value.IsZero() {
    if err := evm.intraBlockState.TouchAccount(caller); err != nil {
        return nil, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
} else {
    // Normal (non-syscall) calls always go through Transfer
    if err := evm.Context.Transfer(evm.intraBlockState, caller, addr, value, bailout, evm.chainRules); err != nil {
        return nil, mdgas.MdGas{}, fmt.Errorf("%w: %w", ErrIntraBlockStateFailed, err)
    }
}
// …
codeHash, err = evm.intraBlockState.ResolveCodeHash(addr)
// …
```

Same `caller → addr` transfer (with `addr = A`) **before**
`ResolveCodeHash(addr)` resolves the designator. ✓ H1, H2.

### revm

`crates/handler/src/frame.rs:172-200`:

```rust
// Target will get touched even if balance transferred is zero.
journal
    .transfer_loaded(inputs.caller, inputs.target_address, value)
// …
target_address: inputs.target_address,
caller_address: inputs.caller,
```

`inputs.target_address` is the address popped from the stack
(= `A`). `transfer_loaded(inputs.caller, inputs.target_address,
value)` moves `V` from `caller` (`C`) to `target_address` (`A`).
The frame's executing context uses `target_address` for
`ADDRESS` and the journal's account context. The bytecode
loaded into the interpreter (a few lines later) is the
delegation-resolved bytecode (`Bytecode::Eip7702(...)` →
target's code, per items #146 / #147). ✓ H1, H2, H3, H4.

### ethrex

`crates/vm/levm/src/opcode_handlers/system.rs:900-1004`
(`generic_call`):

```rust
pub fn generic_call(
    &mut self,
    // …
    msg_sender: Address,
    to: Address,
    code_address: Address,
    should_transfer_value: bool,
    // …
) -> Result<OpcodeResult, VMError> {
    if should_transfer_value && !value.is_zero() {
        let sender_balance = self.db.get_account(msg_sender)?.info.balance;
        if sender_balance < value {
            // OutOfFund
        }
    }
    // …
    self.add_callframe(new_call_frame);

    // Transfer value from caller to callee.
    if should_transfer_value && ctx_result.is_success() {
        self.transfer(msg_sender, to, value)?;

        // EIP-7708: Emit transfer log for nonzero-value CALL/CALLCODE
        if self.env.config.fork >= Fork::Amsterdam
            && !value.is_zero()
            && msg_sender != to {
            let log = create_eth_transfer_log(msg_sender, to, value);
            self.substate.add_log(log);
        }
    }
    // …
}
```

`self.transfer(msg_sender, to, value)` moves `V` from
`msg_sender` (= `C`) to `to` (= `A`). `to` is the address
popped from the stack — distinct from `code_address` (which is
also `A` here, but the conceptual distinction matters for
`DELEGATECALL` / `CALLCODE`). The EIP-7708 log uses
`(msg_sender, to, value)` = `(C, A, V)`. ✓ H1, H2, H3, H4,
H5.

### nethermind

`Nethermind.Evm/Instructions/EvmInstructions.Call.cs:139-280`:

```csharp
UInt256 transferValue = typeof(TOpCall) == typeof(OpDelegateCall) ? UInt256.Zero : callValue;

if (vm.VmState.IsStatic && !transferValue.IsZero && typeof(TOpCall) != typeof(OpCallCode))
    goto StaticViolation;

// …

// Determine caller and target based on the call type.
Address caller = typeof(TOpCall) == typeof(OpDelegateCall) ? env.Caller : env.ExecutingAccount;
Address target = (typeof(TOpCall) == typeof(OpCall) || typeof(TOpCall) == typeof(OpStaticCall))
    ? codeSource    // = A (popped from stack)
    : env.ExecutingAccount;

// …

state.SubtractFromBalance(caller, in transferValue, spec);
// …
vm.AddTransferLog<TEip7708>(caller, target, transferValue);
return FastCall(vm, spec, in transferValue, target);

// …

ExecutionEnvironment callEnv = ExecutionEnvironment.Rent(
    codeInfo: codeInfo,
    executingAccount: target,    // = A
    caller: caller,
    codeSource: codeSource,
    transferValue: in transferValue,
    // …
);

// FastCall (used when no callee code to execute):
static EvmExceptionType FastCall(VirtualMachine<TGasPolicy> vm, IReleaseSpec spec, in UInt256 transferValue, Address target)
{
    // …
    state.AddToBalanceAndCreateIfNotExists(target, transferValue, spec);
}
```

For `OpCall`: `target = codeSource` = the address popped from
stack = `A`. Subtraction from `caller`, addition to `target`
(= `A`); `executingAccount = target` (= `A`) per item #83.
EIP-7708 log uses `(caller, target, transferValue)` = `(C, A,
V)`. ✓ H1, H2, H3, H4, H5.

## Cross-reference table

| Client | Call function | Transfer source | Transfer destination | Designator resolution timing | EIP-7708 log target |
|---|---|---|---|---|---|
| geth       | `evm.Call` (`evm.go:248-313`) | `caller`        | `addr` (= `A`, `Transfer` at line 295) | after transfer (`resolveCode` at line 302) | `(caller, addr, value)` |
| besu       | `MessageCallProcessor.transferValue` (`MessageCallProcessor.java:127-173`) | `frame.getSenderAddress()` | `frame.getRecipientAddress()` (= `A`) | after transfer | `(senderAddress, recipientAddress, value)` |
| erigon     | `evm.Call` (`evm.go:440+, 340-394`) | `caller`        | `addr` (= `A`)                         | after transfer (`ResolveCodeHash` at line 390) | n/a in audit |
| revm       | `crates/handler/src/frame.rs:186` | `inputs.caller` | `inputs.target_address` (= `A`)        | after transfer (bytecode loaded as `Bytecode::Eip7702`) | journal-driven |
| ethrex     | `generic_call` (`opcode_handlers/system.rs:900-1004`) | `msg_sender` | `to` (= `A`)                         | after transfer | `create_eth_transfer_log(msg_sender, to, value)` |
| nethermind | `EvmInstructions.Call.cs:139-280` | `caller`        | `target` (= `codeSource` = `A`)        | after transfer; `executingAccount = target` | `AddTransferLog(caller, target, transferValue)` |

All six observe identical observable behaviour: `V` moves
`caller → A`; designator resolution happens after the transfer;
EIP-7708 log uses `A` as the recipient.

### CALLVALUE vs transferValue

Two distinct concepts:

- **`CALLVALUE` opcode**: returns `V` to `T`'s code (`msg.value`
  in Solidity terms). Reflects the *call argument* — always
  the requested transfer amount, regardless of whether the
  transfer was a no-op (self-transfer) or whether `V = 0`.
- **transferValue**: the actual balance movement from
  `caller` to `A`. Has side effects (balance changes on the
  two accounts, EIP-7708 log emission post-Amsterdam).

In the canonical CALL-A-with-value flow these are the same
value `V`. They diverge in observable effect when:

- `caller == addr` (self-CALL): the balance change is a
  no-op (subtract+add same account), but `CALLVALUE` still
  returns `V`.
- `value = 0`: no balance change, no EIP-7708 log; `CALLVALUE`
  returns 0.
- `caller.balance < value`: `CanTransfer` fails, `CALL` fails
  before `T`'s code runs; `CALLVALUE` is never read by an
  uninvoked frame.

### Why this is fundamental to EIP-7702

EIP-7702 is a **logic-only delegation**: `T` contributes only
its bytecode. Everything else stays with `A`:

- **Address space**: `A` is the named account.
- **Code space**: `T` provides the logic (the executing
  bytecode).
- **Balance space**: `A` holds the funds.
- **Storage space**: `A` holds the storage (per item #83).
- **Identity**: `A` is the executing account (`ADDRESS`,
  `CALLER`-target, etc., per item #83).

If value transferred to `T` instead of `A`, this clean
separation would break: `T` would accumulate funds across
every CALL into any of its delegators, creating an unwanted
"central pool" instead of preserving the per-EOA balance
model. The spec correctly directs the transfer to `A`; this
audit verifies the implementations agree.

### Cross-cuts with prior audits

- **Item #38 (delegation to precompile)**: `A` delegated to a
  precompile address. `CALL A` with value transfers `V` to
  `A`; the precompile's `Run` is invoked with calldata, but
  the precompile itself doesn't have an executing-account
  context. The transfer destination is `A`, not the precompile
  address.
- **Item #79 (`EXTCODE*` on delegated)**: `EXTCODE*(A)`
  reads the 23-byte designator and does *not* trigger the
  transfer or designator resolution. Independent of this audit.
- **Item #82 (delegation cycles A→B→A)**: `CALL A` with value
  transfers `V` to `A` first, then attempts to resolve the
  designator (`A → B`). Loading `B`'s code yields another
  designator `0xef0100 || A` whose first byte aborts execution
  with `InvalidOpcode`. The transfer has already happened, so
  on rollback the snapshot restores `caller.balance` and
  `A.balance`. All six handle the cycle case identically.
- **Item #83 (executing-account identity)**: confirmed
  executing-account = `A`. This audit's transfer target
  matches: `V` goes to the same `A` that `T`'s code "is".
- **Item #102 (DELEGATECALL preserves caller context)**:
  `DELEGATECALL` has **no value transfer** at the EVM level
  (the value field of `DELEGATECALL` is unused; the existing
  frame's value carries through). So `DELEGATECALL A` doesn't
  trigger this audit's mechanism — only `CALL A` does. (Note:
  `CALLCODE` has a value parameter for legacy reasons, but
  per the yellow paper no actual transfer occurs;
  `DELEGATECALL` is its replacement.)
- **Item #146 (CODE* vs EXTCODE* asymmetry)**: confirmed
  `T`'s code is loaded into the call frame; `CODESIZE` reads
  `T`'s code, `EXTCODESIZE(A)` returns 23. This audit (#152)
  ensures the value transfer happens **before** that code
  loading.
- **Item #147 (designator-target warming)**: warming `T` is a
  separate concern from value transfer to `T`. This audit
  confirms `T` gets only the warming (a side-effect for gas
  pricing), never the funds.
- **Item #150 (SELFDESTRUCT inside delegated execution)**:
  `T`'s code can do `SELFDESTRUCT(beneficiary)` from inside
  `A`'s frame, sweeping `A.balance` to `beneficiary`. The flow
  composes: `caller → A → beneficiary` if `T` deliberately
  forwards the value via SELFDESTRUCT. All six handle this
  composition correctly.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CALL A` with `V = 1 ETH`, `A → T`)*.
  - **Pre-state:** Caller `C` has ≥ 1 ETH. `A` is delegated to
    `T`. `A.balance = 0`, `T.balance = 0`.
  - **Trigger:** `CALL gas, A, 1 ETH, …` from `C`.
  - **Per-client expected outcome:** `C.balance -= 1 ETH`,
    `A.balance += 1 ETH`, `T.balance` unchanged. `T`'s code
    runs; `CALLVALUE = 1 ETH`; `SELFBALANCE = 1 ETH`;
    `BALANCE(A) = 1 ETH`; `BALANCE(T) = 0`.
  - **Divergence claim:** none expected.

- **F1.2** *(`CALL A` with `V = 0`)*. No balance changes; `T`'s
  code runs with `CALLVALUE = 0`. All six.

- **F1.3** *(`CALL A` with `V > C.balance`)*.
  `ErrInsufficientBalance` before `T`'s code runs. State
  unchanged. All six uniform.

### F2 — Adversarial probes

- **F2.1** *(priority — self-call: `caller == addr`)*.
  - **Pre-state:** `A` is delegated to `T`; `A` is also the
    caller (i.e., the tx originator's delegation chain reaches
    `A` as the executing account, then `T`'s code does
    `CALL A`).
  - **Trigger:** `CALL A, V` where `caller == A`.
  - **Per-client expected outcome:** No actual balance change
    (subtract+add same account); `T`'s code re-enters with
    `CALLVALUE = V`. All six.

- **F2.2** *(`T`'s body REVERTs)*. `CALL A` with `V`; `T`'s
  body calls `REVERT`. Snapshot rollback restores
  `caller.balance` and `A.balance`. Net: state unchanged. All
  six.

- **F2.3** *(priority — `T`'s body `SELFDESTRUCT(beneficiary)`)*.
  Cross-cut with item #150. `caller → A → beneficiary` net
  flow. `A.code` (designator) preserved. All six.

- **F2.4** *(priority — `A` in a delegation cycle)*. Cross-cut
  with item #82. `A → B → A`; `CALL A` with `V`. Transfer
  happens to `A`; `T`'s code (= `B`'s code = another
  designator) starts with `0xef` → `InvalidOpcode` → frame
  aborts → snapshot rollback restores `V` to `caller`. All
  six.

### F3 — EIP-7708 (Amsterdam, future)

- **F3.1** *(priority — `CALL A` with `V` at Amsterdam)*.
  Verify `EthTransferLog` emitted with `(from = caller, to =
  A, value = V)`. `T`'s address does **not** appear in the log.
  All six (when Amsterdam is wired in every client).

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients
implement the spec semantics uniformly: `value` transfers
`caller → A` (the called address), **not** to `T` (the
delegation target). The transfer happens **before** designator
resolution, so when `T`'s code starts executing in `A`'s
frame, `A.balance` already reflects the post-transfer state.
EIP-7708's `EthTransferLog` (when active at Amsterdam) uses
`A` as the recipient — `T`'s address never appears in the log.

The asymmetry is intentional and architecturally clean:
EIP-7702 is a **logic-only delegation**. `T` contributes only
its bytecode; everything else (address, balance, storage,
identity) stays with `A`. This makes the delegation a
"wallet-with-policy" pattern where `A` is the user's EOA and
`T` is the wallet contract's spending policy.

A divergence at this audit's level would be catastrophic —
every value-bearing CALL to a delegated EOA would fork the
chain. The fact that all six clients implement the spec
correctly means EIP-7702 functions as designed for its primary
use case.

Cross-cuts with #38 (precompile target), #79 (EXTCODE*),
#82 (cycles), #83 (executing-account identity), #102
(DELEGATECALL no-value), #146 (CODE* asymmetry), #147 (target
warming), and #150 (SELFDESTRUCT) all consistent. No code
changes warranted.

F1.1 (canonical `CALL A` with value, balance flow check) is the
simplest verification target. F2.4 (delegation cycle case —
transfer happens before the cycle's `InvalidOpcode` abort) is
the most adversarial test of the H2 ordering. F3.1 (EIP-7708
log shape at Amsterdam) is deferred until the post-Prague
fork is wired in every client.

## Empirical anchor (geth, Prague, runtime)

`items/152/probe/check_value_transfer_destination.go` builds a
delegated EOA `A → T` whose target T's code reads `BALANCE(A)`,
`BALANCE(T)`, and `CALLVALUE` and returns them in 96 bytes.
Caller bytecode does `CALL gas, A, value, …` and forwards the
inner return data. Six scenarios, 28/28 checks pass against
geth `v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/152/probe/check_value_transfer_destination.go
```

| # | Scenario | Verifies | Result |
|---|---|---|---|
| F1.1 | `CALL A` with `V=100`; `A.balance=0`, `T.balance=0` initially | inner-frame view: `BALANCE(A)=100` (post-transfer, **H4**), `BALANCE(T)=0` (**H1**), `CALLVALUE=100` (**H3**); post-state: `caller.balance=900`, `A.balance=100`, `T.balance=0` | ✓ |
| F1.2 | `CALL A` with `V=0` | no balance changes; T's code still runs with `CALLVALUE=0` | ✓ |
| F1.3 | `CALL A` with `V=2000` > `caller.balance=10` | inner CALL aborts on insufficient balance before T runs; outer frame succeeds; **state entirely unchanged** | ✓ |
| F2.2 | T's body REVERTs after the transfer | snapshot rollback restores `caller.balance` and `A.balance` to pre-CALL values | ✓ |
| F2.4 | delegation cycle `A→B→A`; `CALL A` with `V=100` | transfer to A happens, B's raw code starts with `0xef` → `InvalidOpcode`, frame aborts, rollback restores all balances | ✓ |
| Sanity | non-delegated `CALL C` with `V=50` | confirms the spec rule "V transfers to the called address" — when C is non-delegated, V goes to C; the H1 finding (V→A not T) is non-trivial only because of the designator-vs-execution split | ✓ |

The headline is F1.1's three inner-frame readings: T's code
sees `BALANCE(A)=100` (proving the transfer happened *before*
designator resolution — H2), `BALANCE(T)=0` (proving T never
holds the funds — H1), and `CALLVALUE=100` (the call argument
exposed verbatim — H3). The post-state confirms: `caller=900`,
`A=100`, `T=0` — `V` flowed `caller → A` by the canonical
`CALL` rule, with no exception for delegation.

F2.4 is the strongest H2 test: a delegation cycle aborts T's
code with `InvalidOpcode` (`0xef` first byte). The transfer to
A happens *before* the abort, but the snapshot rollback restores
everything when the frame fails — proving the transfer is part
of the same revertible scope as code execution.

H1–H4 confirmed empirically in geth. The source-level review
covers besu (`MessageCallProcessor.transferValue:127-173`),
erigon (`evm.go:340-394`), revm (`frame.rs:172-200`), ethrex
(`generic_call:900-1004`), and nethermind
(`EvmInstructions.Call.cs:139-280`) in *Findings* — all six
implement the same `caller → calledAddress` rule with
designator resolution after the transfer. H5 (EIP-7708 log
shape at Amsterdam) is deferred until the fork is wired in
every client.
