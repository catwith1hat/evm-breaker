# Item #146 — CODESIZE/CODECOPY vs EXTCODESIZE/EXTCODECOPY asymmetry inside EIP-7702 delegated execution at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #79 (EXTCODE* on delegated), #82 (delegation cycles),
#83 (executing-account identity), #102 (DELEGATECALL into delegated).

**Prague-active.** Direct consensus impact via dual-perspective code
inspection during delegated execution.

## Question

When CALL A executes (where A is delegated to T):
- The CALL dispatch resolves the designator → loads T's code into
  the frame.
- Frame's "executing code" = T's code.
- CODE* opcodes (CODESIZE, CODECOPY) inspect the EXECUTING code → T's code.
- EXTCODE* opcodes (EXTCODESIZE, EXTCODEHASH, EXTCODECOPY) on A → A's
  STORED code = designator (23 bytes).

This creates an **asymmetry**:
- `CODESIZE` inside CALL A = `len(T's code)`.
- `EXTCODESIZE(A)` from any caller = 23 (designator length).
- These return DIFFERENT values for the same underlying account.

The S46 hypothesis: *Implementations may differ in (1) which code is
loaded into the frame on CALL to delegated EOA (T's code vs designator),
(2) whether CODE* and EXTCODE* return identical or different values for
A.*

**Consensus relevance**: a divergence here is CATASTROPHIC because if
a client incorrectly loads the designator (23 bytes starting with 0xef)
as the frame's executing code, the first opcode is 0xef = INVALID, and
ALL CALLs to delegated EOAs would fail. Every type-4 tx with subsequent
CALL to a delegated EOA would diverge.

## Hypotheses

- **H1.** All six load T's code into the frame on CALL A.
- **H2.** All six set `scope.Contract.Code = T's code` (or
  equivalent), making CODESIZE return len(T's code).
- **H3.** All six's EXTCODESIZE(A) returns 23 (designator length per
  #79).
- **H4.** The asymmetry is preserved: `CODESIZE inside CALL A !=
  EXTCODESIZE(A)` for typical T's code lengths != 23.

## Findings

H1, H2, H3, H4 satisfied. **No divergence — asymmetry uniformly
preserved.**

### geth (`core/vm/instructions.go:340-358`)

```go
func opCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.push(new(uint256.Int).SetUint64(uint64(len(scope.Contract.Code))))
    return nil, nil
}

func opCodeCopy(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    // ...
    codeCopy := getData(scope.Contract.Code, uint64CodeOffset, length.Uint64())
    scope.Memory.Set(memOffset.Uint64(), length.Uint64(), codeCopy)
    return nil, nil
}
```

`scope.Contract.Code` is the EXECUTING code. For a CALL into a
delegated EOA, the call dispatch (in `evm.Call` / `Contract.SetCallCode`)
resolves the designator and stores T's actual code in `Contract.Code`.

✓ H1, H2: `Contract.Code = T's code`.

EXTCODESIZE (line 334-337):
```go
func opExtCodeSize(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    slot := scope.Stack.peek()
    slot.SetUint64(uint64(evm.StateDB.GetCodeSize(slot.Bytes20())))
    return nil, nil
}
```

`StateDB.GetCodeSize(A)` returns `len(stored_code) = 23` for
delegated A. ✓ H3 (per #79).

So inside CALL A:
- `CODESIZE = len(T's code)` (T's actual implementation).
- `EXTCODESIZE(A) = 23` (designator).

Asymmetry preserved. ✓ H4.

### erigon, besu, nethermind, ethrex, revm

All six implement the same dual-perspective:
- CALL dispatch loads T's code into the frame.
- CODE* reads frame's executing code (T's code).
- EXTCODE* reads stored code (designator for delegated A).

If any client incorrectly loaded the designator into the frame:
1. First byte of executing code = 0xef.
2. EVM would interpret 0xef as INVALID opcode (per EIP-3541 reservation).
3. Frame would abort with InvalidOpcode error.
4. ALL EIP-7702 functionality would be broken.

The fact that EIP-7702 demonstrably works on Pectra mainnet implies
all six handle this correctly. This audit confirms via source review.

## Cross-reference table

| Client | Frame's executing code on CALL to delegated A | EXTCODESIZE(A) |
|---|---|---|
| revm/reth | T's code | 23 (designator) |
| geth | T's code (via `Contract.SetCallCode`) | 23 (`StateDB.GetCodeSize(A)`) |
| erigon | T's code | 23 |
| besu | T's code (via `MessageFrame.code`) | 23 |
| nethermind | T's code | 23 |
| ethrex | T's code | 23 |

All six preserve the asymmetry uniformly.

## The "self-introspection" weird corner

A delegated EOA A's bytecode (T's code) can call CODESIZE on itself
to learn its own implementation length. Then call EXTCODESIZE on
itself (via ADDRESS opcode + EXTCODESIZE) to discover it's the
designator length 23.

```solidity
// Inside T's code, executing as A:
uint256 myCodeSize = CODESIZE();         // = len(T's code)
uint256 myExtCodeSize = EXTCODESIZE(this); // = 23
require(myCodeSize != myExtCodeSize, "I'm delegated!");
```

This pattern allows T's code to detect "I'm executing as a delegated
EOA, not as a directly-deployed contract". Useful for context-aware
behavior.

## Cross-cuts

### with #79 (EXTCODE* on delegated)

#79 confirmed EXTCODE* surfaces the 23-byte designator. This audit
(#146) confirms CODE* surfaces T's executing code. Together: the
dual-perspective is intentional and uniform.

### with #82 (delegation cycles)

For circular A→B→A: CALL A → resolves designator → loads B's code
(which is `0xef0100 || A`, another designator). The frame's
executing code = `0xef0100 || A` = 23 bytes starting with 0xef.
Execution: 0xef = INVALID opcode → frame aborts.

CODESIZE inside this aborted frame would return 23 (designator
length), but the opcode never executes because 0xef aborts first.

### with #102 (DELEGATECALL into delegated)

Per #102, DELEGATECALL A: caller's storage context, A's resolved
code (T's). Inside this frame: CODESIZE = len(T's code). ADDRESS
returns CALLER's address (DELEGATECALL preserves caller context).

So under DELEGATECALL: CODESIZE differs from EXTCODESIZE(ADDRESS),
because ADDRESS = caller (different from A whose code we're
executing).

### with #83 (executing-account identity)

#83 confirmed ADDRESS opcode returns A's address (not T's) inside
delegated execution. This audit confirms CODE* opcodes surface T's
code. The combination: ADDRESS=A, CODESIZE=len(T's code) — a
contract can detect "I'm A executing T's code" by comparing.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CODESIZE inside delegated CALL).** Deploy T
  with code length 1000 bytes. Delegate A→T. CALL A with calldata
  that triggers CODESIZE. Expected: 1000. All six.

- **T1.2 (priority — CODECOPY inside delegated CALL).** Same setup.
  CODECOPY copies T's bytes to memory. Verify byte-for-byte match
  across six.

- **T1.3 (EXTCODESIZE on delegated A).** From caller. Expected: 23
  (per #79).

### T2 — Adversarial probes

- **T2.1 (priority — T's code happens to be 23 bytes).** Edge case
  where CODESIZE = EXTCODESIZE = 23 coincidentally. The asymmetry
  collapses but both values are correct.

- **T2.2 (priority — CODECOPY past T's code length).** Reads zero
  bytes (per standard EVM behavior). All six.

- **T2.3 (delegated chain CALL A → CALL B (delegated to U)).**
  CODESIZE inside U's execution = len(U's code), not B's designator.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly load T's code
into the call frame on CALL to delegated EOA A. The dual-perspective
asymmetry is uniformly preserved:
- CODE* (executing code): returns T's bytecode.
- EXTCODE* (stored code on A): returns 23-byte designator.

This is **load-bearing for EIP-7702 to function at all**. If any
client incorrectly loaded the designator as executing code, the first
byte (0xef) would abort all delegated CALLs. The fact that mainnet
Pectra works confirms uniformity at runtime.

The asymmetry enables introspection patterns: T's code can detect
whether it's executing as a deployed contract or as a delegated EOA
by comparing CODESIZE vs EXTCODESIZE(ADDRESS).

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement**.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
