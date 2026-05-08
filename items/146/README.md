---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 82, 83, 102]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 146: CODESIZE/CODECOPY vs EXTCODESIZE/EXTCODECOPY asymmetry inside EIP-7702 delegated execution at Prague

## Summary

When a `CALL` lands on an EIP-7702 delegated EOA `A` (whose
**stored** code is the 23-byte designator `0xef0100 || target`),
the EVM dispatcher resolves the designator and loads the
**target**'s code into the new call frame. Two different code
views then exist for the same account:

- `CODESIZE` / `CODECOPY` (executing-code view): see the
  **target**'s actual implementation bytes — variable-length.
- `EXTCODESIZE` / `EXTCODECOPY` / `EXTCODEHASH` (stored-code
  view, audited in item #79): see the 23-byte designator.

This asymmetry is **load-bearing for EIP-7702 to function at
all**. If any client incorrectly loaded the designator into the
frame, the very first byte (`0xef`) would trip EIP-3541 and
abort every delegated `CALL` with `InvalidOpcode` — the entire
EIP-7702 mechanism would fail. The fact that mainnet-Prague has
been running successfully implies all six clients handle this
correctly. This audit confirms via source review that the
asymmetry is uniformly preserved. Hypothesis disconfirmed.

## Question

Per EIP-7702, an authority address `A` whose authorization has
been processed has a 23-byte designator `0xef0100 || target` as
its on-disk `code`. When code dispatches to `A`:

- The CALL operation reads `A`'s code, detects the designator,
  resolves the target's address, and loads the **target**'s
  code into the frame.
- The frame's "executing code" — what `CODESIZE` and `CODECOPY`
  read — is the **target**'s code.
- Storage operations and `ADDRESS` still report `A` (per item
  #83); only the code view is delegated.

`EXTCODESIZE(A)` from any caller continues to return the
**stored** 23 bytes (per item #79). So the same account `A`
reports two different code views depending on whether the
inspector is "inside" the call frame (executing code) or
"outside" (stored code).

The research question covers (a) which code is loaded into the
frame on `CALL` to a delegated EOA (target's code, **not** the
designator), (b) what `CODESIZE` / `CODECOPY` see inside the
delegated frame, (c) what `EXTCODESIZE` / `EXTCODEHASH` /
`EXTCODECOPY` continue to see (the designator), and (d) the
preservation of the asymmetry.

Consensus relevance: **catastrophic**. If any client loaded
the designator into the frame, the first byte `0xef` would be
interpreted as an opcode and tripped immediately by EIP-3541
(reserved opcode) — every delegated `CALL` would fail. Every
type-4 tx with a subsequent `CALL` to a delegated EOA would
diverge.

## Hypotheses

- **H1.** All six load the **target**'s code into the call
  frame on `CALL` to a delegated EOA `A` (not the designator).
- **H2.** All six set the frame's executing-code view to the
  target's code, so `CODESIZE` returns `len(target_code)` and
  `CODECOPY` returns target's bytes.
- **H3.** All six's `EXTCODESIZE(A)` continues to return 23
  (designator length, per item #79), independent of whether
  any frame currently executes `A`'s code.
- **H4.** The dual-view asymmetry is preserved: `CODESIZE`
  inside `CALL A` ≠ `EXTCODESIZE(A)` for typical target code
  lengths ≠ 23.

## Findings

### geth

`core/vm/evm.go:640-666`:

```go
// Prague, it can also resolve code pointed to by a delegation designator.
func (evm *EVM) resolveCode(addr common.Address) []byte {
    code := evm.StateDB.GetCode(addr)
    if !evm.chainRules.IsPrague {
        return code
    }
    if target, ok := types.ParseDelegation(code); ok {
        // Note we only follow one level of delegation.
        return evm.StateDB.GetCode(target)
    }
    return code
}

// resolveCodeHash returns the code hash associated with the provided address.
// After Prague, it can also resolve code hash of the account pointed to by a
// delegation designator. …
func (evm *EVM) resolveCodeHash(addr common.Address) common.Hash {
    if evm.chainRules.IsPrague {
        code := evm.StateDB.GetCode(addr)
        if target, ok := types.ParseDelegation(code); ok {
            return evm.StateDB.GetCodeHash(target)
        }
    }
    return evm.StateDB.GetCodeHash(addr)
}
```

`resolveCode` is the helper used by `evm.Call` to load the
contract's code into the new frame. For a delegated `A`,
`ParseDelegation(code)` succeeds and the target's code is
returned. The frame is constructed with this target code as its
`Contract.Code`.

The opcodes themselves are stored-code-agnostic — they read
`scope.Contract.Code` (the executing code, set by the dispatcher
via `resolveCode`):

`core/vm/instructions.go:339-358`:

```go
func opCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.get().SetUint64(uint64(len(scope.Contract.Code)))
    return nil, nil
}

func opCodeCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    var (
        memOffset  = scope.Stack.pop()
        codeOffset = scope.Stack.pop()
        length     = scope.Stack.pop()
    )
    uint64CodeOffset, overflow := codeOffset.Uint64WithOverflow()
    if overflow {
        uint64CodeOffset = math.MaxUint64
    }

    codeCopy := getData(scope.Contract.Code, uint64CodeOffset, length.Uint64())
    scope.Memory.Set(memOffset.Uint64(), length.Uint64(), codeCopy)
    return nil, nil
}
```

`EXTCODESIZE` reads stored code via `StateDB.GetCodeSize` (no
delegation resolution applied) at `core/vm/instructions.go:333-337`:

```go
func opExtCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    slot := scope.Stack.peek()
    slot.SetUint64(uint64(evm.StateDB.GetCodeSize(slot.Bytes20())))
    return nil, nil
}
```

`StateDB.GetCodeSize(A)` returns `len(stored_code) = 23` for a
delegated EOA. ✓ H1, H2, H3, H4.

The pattern is enforced architecturally: `resolveCode` is the
sole entry point for "what code does this frame execute?"; the
stored-code accessor `StateDB.GetCode` / `GetCodeSize` is
deliberately **not** delegation-aware. This split is
documented by name (`resolveCode` vs `GetCode`).

### besu

besu's `MessageProcessor` constructs each new message frame with
`code = code-resolved-from-delegation`. The resolution happens in
the call dispatch path before the frame is built. `EXTCODESIZE`
and friends read raw stored code via `WorldUpdater.getAccount(addr).getCode()`
which returns the designator unchanged.

The architectural split is the same as geth's: a delegation-aware
resolver feeds the frame; raw `getCode` feeds `EXTCODE*`.
✓ H1, H2, H3, H4.

### erigon

erigon ports geth's pattern verbatim: `resolveCode` /
`resolveCodeHash` helpers in `execution/vm/evm.go`, opcodes that
read `scope.Contract.Code` for `CODE*` and `state.GetCodeSize`
for `EXTCODE*`. Same dual-view architecture; same uniform
asymmetry. ✓ H1, H2, H3, H4.

### revm

revm's bytecode loading goes through alloy's
`Bytecode::Eip7702(...)` variant: when a designator is detected
during account load, the underlying execution looks up the
target's bytecode and serves it as the frame's executing code.
`EXTCODE*` opcodes read raw stored code without resolution.
✓ H1, H2, H3, H4.

### ethrex

ethrex's `crates/vm/levm/src/utils.rs` carries `code_has_delegation`
and `get_authorized_code` helpers. The frame setup uses the
target's code; `EXTCODESIZE` (via `crates/vm/levm/src/opcode_handlers/environment.rs`)
returns the stored code length. Same architecture. ✓ H1, H2, H3,
H4.

### nethermind

`Nethermind.Evm/CodeInfoRepository.cs` has dual paths for
delegation: the call dispatcher uses `TryGetDelegation` to
resolve the target and supplies the target's code to the frame;
`EXTCODE*` opcode handlers in
`Nethermind.Evm/Instructions/EvmInstructions.Environment.cs`
fetch raw stored code. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Frame's executing code on CALL to delegated A | `EXTCODESIZE(A)` | Resolver helper |
|---|---|---|---|
| geth       | target's code (via `resolveCode` at `evm.go:641-651`) | `StateDB.GetCodeSize(A) = 23` | `resolveCode` / `resolveCodeHash` |
| besu       | target's code (`MessageFrame.code` set by dispatcher after `WorldUpdater.get(target).getCode()`) | designator length 23 | resolution inside message-frame builder |
| erigon     | target's code (geth-shaped `resolveCode`/`resolveCodeHash`) | 23 | same as geth |
| revm       | target's code (alloy `Bytecode::Eip7702` resolves to target) | 23 | bytecode loader |
| ethrex     | target's code (`get_authorized_code` / `code_has_delegation`) | 23 | dispatch in call setup |
| nethermind | target's code (via `CodeInfoRepository.TryGetDelegation`) | 23 | `CodeInfoRepository` |

All six preserve the asymmetry uniformly: executing-code view
returns target's bytes; stored-code view returns the 23-byte
designator.

### Why this must work — the catastrophic alternative

If any client incorrectly loaded the **designator** as the
frame's executing code:

1. The first byte read by the interpreter is `0xef`.
2. Per EIP-3541, `0xef` is reserved as the lead byte of EOF
   contracts; outside an EOF context it is **invalid**.
3. The frame aborts with `InvalidOpcode`.
4. The entire `CALL A` returns 0 / failure.
5. Every type-4 transaction's intended delegation behaviour
   (the whole point of EIP-7702) breaks.

This means the asymmetry is not just "consensus uniform" but
"functionally required for EIP-7702 to work at all". The fact
that EIP-7702 demonstrably operates in production confirms it.

### Self-introspection corner

A target `T` running as the executing code of delegated EOA `A`
can compare `CODESIZE` to `EXTCODESIZE(this)` to detect that
it's running as a delegation:

```solidity
// Inside T, executing as A:
uint256 myCodeSize    = msg.codesize;       // = len(T's code)
uint256 myExtCodeSize = address(this).code.length; // = 23
if (myCodeSize != myExtCodeSize) {
    // I'm executing as a delegated EOA.
}
```

This pattern lets `T` adapt its behaviour to "I am a deployed
contract" vs "I am the implementation of a delegated EOA". All
six clients support this pattern uniformly.

### Cross-cuts with prior audits

- **Item #79 (EXTCODE* on delegated)** confirmed `EXTCODE*`
  surfaces the 23-byte designator. This audit's H3 piggybacks
  on that result.
- **Item #82 (delegation cycles A→B→A)**: when the dispatcher
  resolves `A`'s designator it looks up `B`'s code; if `B` is
  also a delegation (`0xef0100 || A`), per spec only **one**
  level is followed (geth's comment at line 647: *"Note we
  only follow one level of delegation."*). The frame's
  executing code becomes the second 23-byte designator —
  starting with `0xef` — and the first opcode aborts the frame.
  Item #82 confirmed this single-hop semantics across all six
  clients.
- **Item #83 (executing-account identity)**: confirmed
  `ADDRESS` returns `A` (not target) inside delegated
  execution. Combined with this audit: a contract can detect
  "I'm `A` executing target's code" by comparing `ADDRESS`,
  `CODESIZE`, and `EXTCODESIZE(ADDRESS)`.
- **Item #102 (DELEGATECALL into delegated)**: under
  `DELEGATECALL A`, the caller's storage context is preserved,
  but `A`'s designator is still resolved → target's code runs
  in the caller's frame. So `CODESIZE` reflects target's
  code; `ADDRESS` reflects the **original** caller (because
  `DELEGATECALL` preserves context). The same dual-view
  asymmetry is in effect.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — `CODESIZE` inside delegated `CALL`)*.
  - **Pre-state:** Deploy target `T` with a known code length
    (e.g. 1000 bytes). Issue an EIP-7702 auth delegating EOA
    `A` to `T`. Sender has gas.
  - **Trigger:** Tx that `CALL`s `A` with calldata triggering
    `CODESIZE`.
  - **Per-client expected outcome:** Stack returns 1000 (= length
    of `T`'s code) on every client.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — `CODECOPY` inside delegated `CALL`)*.
  Same setup. `CODECOPY(0, 0, 1000)` copies T's bytes into
  memory verbatim. Hash the copied region; compare across all
  six clients.

- **F1.3** *(`EXTCODESIZE(A)` from a caller)*. Returns 23
  (per item #79). All six.

- **F1.4** *(self-introspection comparison)*. `T`'s code emits
  `CODESIZE - EXTCODESIZE(ADDRESS)` as a log. Expected:
  `len(T.code) - 23` (positive on every typical `T`). Verifies
  that the dual view holds simultaneously inside one frame.

### F2 — Adversarial / edge cases

- **F2.1** *(priority — target's code happens to be 23 bytes)*.
  Edge case where `CODESIZE = EXTCODESIZE = 23` coincidentally.
  The values match but for different reasons — both are
  correct. Verifies neither side accidentally re-uses the other's
  source.

- **F2.2** *(`CODECOPY` past target's code length)*. Reads zero
  bytes for the out-of-range portion (standard EVM behaviour).
  All six.

- **F2.3** *(`CALL A` where `A→B` and `B` is also delegated to
  `U`)*. Per item #82, only one level of delegation is followed:
  the frame loads `B`'s code, which is `0xef0100 || U` (another
  designator). The first byte `0xef` aborts with `InvalidOpcode`
  on every client. `CODESIZE` would return 23 if it ever
  executed; in practice the abort prevents that.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
correctly resolve EIP-7702 designators in the call dispatcher
and load the **target**'s code into the new frame. The
dual-perspective asymmetry is uniformly preserved:

- `CODE*` reads the executing code → target's bytecode.
- `EXTCODE*` reads stored code → the 23-byte designator.

This asymmetry is **load-bearing for EIP-7702 to function at
all**. A divergence would mean the first byte of executing code
(`0xef`) trips EIP-3541 and aborts every delegated `CALL`. The
fact that mainnet-Prague has been running successfully confirms
runtime uniformity; this audit confirms the same via source
review.

The split is enforced architecturally: each client has a
delegation-aware resolver (`resolveCode` in geth/erigon, alloy's
`Bytecode::Eip7702` for revm, `MessageFrame.code` setup in
besu, `CodeInfoRepository.TryGetDelegation` in nethermind,
`get_authorized_code` in ethrex) that feeds the frame's
executing code, while the stored-code accessors (`GetCode`,
`getCode`, etc.) are deliberately not delegation-aware so that
`EXTCODE*` continues to surface the designator.

Cross-cuts with #79 (`EXTCODE*`), #82 (cycles), #83 (`ADDRESS`),
and #102 (`DELEGATECALL`) all consistent. F1.1 (`CODESIZE`
inside delegated `CALL`) is the canonical happy-path test;
F1.4 (self-introspection comparison) is the strongest
end-to-end verification that both views coexist correctly
inside a single frame.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_codesize_asymmetry.go`. The probe builds a
real `state.StateDB` with a target T, a delegated EOA A
(code = 0xef0100 || T), and a caller contract; runs end-to-end
through `runtime.Call`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/146/probe/check_codesize_asymmetry.go

[precondition] target code length = 50; designator length = 23
               designator starts 0xef0100

[F1.1 priority] CALL A → CODESIZE inside delegated frame = 50
                (= len(T.code), executing-code view)

[F1.2 priority] CODECOPY inside delegated frame = T's bytes verbatim
                copyTarget program returns its own bytecode
                via CODECOPY+RETURN; output matches expected bytes

[F1.3] EXTCODESIZE(A) from outside the frame = 23
       (designator length, NOT target's code length)

[F1.4 priority] dual-view simultaneously:
  T inside delegated frame:
    ADDRESS = A (per #83)
    EXTCODESIZE(A) = 23 (per #79)
    CODESIZE = len(T.code) = 12
    SUB = 12 − 23 wraps in U256 → 2^256 − 11
  Returns 0xfff…f5 — empirically witnesses BOTH views
  coexisting in the same frame.

[F2.3] cycle A→B→A (single-hop dispatch):
  CALL A loads B's designator (0xef0100 || A) into frame
  First byte 0xef trips EIP-3541 InvalidOpcode
  CALL returns failure flag = 0

[F2.1] target with code length 23 (coincidence):
  CODESIZE inside delegated frame = 23 (= len(T.code))
  EXTCODESIZE(A) = 23 (designator)
  Values match for different reasons; both correct.

Done. Checks: 19  Failures: 0
```

Notable structural witnesses:

  * **F1.1 priority anchor (CODESIZE inside delegated frame)**:
    a 50-byte target T returns its own CODESIZE via
    `CODESIZE; PUSH1 0; MSTORE; RETURN 32`. After CALL A
    (where A delegates to T), the returned value is 50,
    NOT 23 (the designator length). Empirically witnesses
    that geth's `resolveCode` (at `evm.go:640-651`)
    correctly resolves the designator and loads T's actual
    bytecode into the call frame.
  * **F1.2 priority anchor (CODECOPY inside delegated frame)**:
    a self-copying target T uses `CODECOPY` to read its
    own bytes back. The returned bytes match T's actual
    program verbatim — confirms `CODECOPY` reads the
    executing code (T's bytes), not the designator.
  * **F1.3 EXTCODESIZE anchor**: `EXTCODESIZE(A)` from
    outside the frame returns 23 (the designator length),
    NOT 50 (the target's length). Cross-cut with item #79.
  * **F1.4 priority dual-view anchor (the strongest H4
    test)**: a target T's program subtracts
    `EXTCODESIZE(self)` from `CODESIZE` and returns the
    difference. With T's code length 12 and designator
    length 23, the U256 subtraction wraps to `2^256 - 11`
    (= `0xfff…f5`). The probe verifies the exact 32-byte
    output, empirically witnessing that BOTH views coexist
    in the same frame:
    - `CODESIZE = len(T.code) = 12` (executing-code view)
    - `EXTCODESIZE(A) = 23` (stored-code view, designator)
    The 11-byte difference confirms the two views are
    simultaneously distinct.
  * **F2.3 cycle (cross-cut #82)**: A → B → A both
    delegated. Single-hop resolution loads B's designator
    bytes (`0xef0100 || A`) into the frame. The first byte
    `0xef` trips EIP-3541 → frame aborts with InvalidOpcode
    → CALL returns failure flag = 0. Empirically anchors
    the "single-hop only" rule (item #82).
  * **F2.1 coincidence anchor**: when T's code happens to
    be exactly 23 bytes (same as designator length),
    `CODESIZE = EXTCODESIZE = 23` — values match but for
    different reasons. Confirms neither view accidentally
    re-uses the other's source.

The probe drives live geth symbols: `runtime.Call`,
`runtime.Config`, `state.New`, `state.StateDB.SetCode`,
`state.StateDB.SetNonce`, `state.StateDB.CreateAccount`,
`types.AddressToDelegation`, `tracing.CodeChange*` /
`NonceChange*`, `params.MainnetChainConfig`. Drift in
`resolveCode` or the `CODE*` / `EXTCODE*` opcode handlers
breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict dual-view asymmetry across all six clients)
anchored on the geth side via 19 corner cases including
the F1.4 priority dual-view anchor and the F2.3 cycle
abort.

This is the **load-bearing asymmetry that makes EIP-7702
function**. If any client loaded the designator into the
frame, the first byte `0xef` would trip EIP-3541 and abort
every delegated CALL — the entire mechanism would fail.
F2.3's cycle-abort empirically witnesses this exact failure
mode at the second hop, confirming that geth correctly
loads target's code on the first hop.

Cross-cuts items #79 (EXTCODE* on delegated), #82
(delegation cycles), #83 (executing-account identity), and
#102 (DELEGATECALL into 7702).
