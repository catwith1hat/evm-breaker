---
status: final
impact: none
last_update: 2026-05-10
builds_on: [18]
eips: [EIP-8024]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 182: EIP-8024 DUPN / SWAPN / EXCHANGE opcodes

## Summary

EIP-8024 adds three new stack-manipulation instructions that
bypass the 16-item depth limit on the existing `DUP*` /
`SWAP*` families:

  * `DUPN`     (`0xe6`): one-byte immediate, duplicates `stack[top - n + 1]`.
  * `SWAPN`    (`0xe7`): one-byte immediate, swaps `stack[top - n]` with `stack[top]`.
  * `EXCHANGE` (`0xe8`): one-byte immediate encoding `(n, m)`, swaps `stack[top - n]` with `stack[top - m]`.

All three charge fixed 3 gas. The immediate is decoded via a
non-trivial bit pattern:

  * `DUPN` / `SWAPN`: reserved range `91 ≤ x ≤ 127` halts;
    otherwise `n = (x + 145) % 256`, yielding `n ∈ [17, 235]`.
  * `EXCHANGE`: reserved range `82 ≤ x ≤ 127` halts; otherwise
    `(n, m) = decode_pair(x)` with `n ∈ [1, 14]`, `m > n`,
    `n + m ≤ 30`.

PC-out-of-bounds: `code[pc + 1]` evaluates to `0` if beyond
the end (matching `PUSH` semantics). JUMPDEST analysis is
unchanged — if `code[i]` is one of these opcodes and
`code[i + 1] = 0x5b` (JUMPDEST), then `code[i + 1]` IS a
valid jump target.

## Question

  1. Does each client dispatch `0xe6` / `0xe7` / `0xe8` at fixed
     3 gas?
  2. Does each client halt on the reserved-range immediate
     values?
  3. Does each client's `decode_single` and `decode_pair`
     produce the spec-aligned values?
  4. Stack-depth checks: per-opcode underflow handling?
  5. PC-out-of-bounds: `code[pc + 1] = 0` when beyond
     end-of-code?
  6. JUMPDEST analysis: `0x5b` after one of these opcodes —
     valid jump target?
  7. Fork-gating: pre-Amsterdam refusal?

## Hypotheses

- **H1.** All six clients implement the three dispatches at
  fixed gas 3.
- **H2.** The non-trivial decode is a likely divergence vector —
  off-by-one or boundary errors at the reserved-range
  thresholds.
- **H3.** PC-out-of-bounds handling: clients that don't follow
  the "PUSH-style" semantic of returning 0 may diverge.
- **H4.** JUMPDEST analyzer divergence: a client that doesn't
  recognize `code[i+1] = 0x5b` after a DUPN as a valid
  JUMPDEST would reject otherwise-valid jumps.
- **H5.** EOF interaction: EIP-8024 lives in legacy bytecode;
  EOF has its own DUPN/SWAPN/EXCHANGE proposals.

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/go-ethereum/core/vm/opcodes.go:232-234`
    `DUPN = 0xe6`, `SWAPN = 0xe7`, `EXCHANGE = 0xe8`.
  * `vendor/go-ethereum/core/vm/eips.go:348-368`
    `enable8024()` registers all three at `GasFastestStep` (= 3
    per `gas.go:26`). Called only from
    `newAmsterdamInstructionSet()` at `jump_table.go:100`.
  * `vendor/go-ethereum/core/vm/instructions.go:995-1084`
    handlers for `opDupN`, `opSwapN`, `opExchange`. Each:
    - Reads `code[pc+1]`; if PC ≥ len(code), uses `x = 0` (lines
      1000-1003 / 1027-1031 / 1057-1061 — PUSH-style end-of-code
      semantics).
    - Reserved-range check `if x > 90 && x < 128 { return InvalidOpCode }`
      for DUPN/SWAPN; `if x > 81 && x < 128` for EXCHANGE.
    - `decodeSingle(x) = (int(x) + 145) % 256`
      (`instructions.go:966-972`).
    - `decodePair(x)`: `k = x ^ 143; q, r = k/16, k%16; if q < r
      return (q+1, r+1) else return (r+1, 29-q)`
      (`instructions.go:979-993`).

### besu

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/besu/evm/src/main/java/.../operation/DupNOperation.java`
    — opcode 0xe6, fixed cost
    `gasCalculator.getVeryLowTierGasCost()` (= 3L per
    `FrontierGasCalculator.java:64`,
    `VERY_LOW_TIER_GAS_COST = 3L`). Reads `code[pc+1]` with
    end-of-code → 0 (line 79). Reserved-range via lookup table
    `Eip8024Decoder.VALID_SINGLE[imm]` (false for 91-127).
  * `vendor/besu/evm/src/main/java/.../operation/SwapNOperation.java`
    and `ExchangeOperation.java` — same pattern.
  * `vendor/besu/evm/src/main/java/.../operation/Eip8024Decoder.java:95-150`
    — `initializeSingleDecodeTables()` populates
    `DECODE_SINGLE[x] = (x + 145) % 256` for valid x.
    `decodePairIntoTables()` implements the spec
    `k = x ^ 143; q, r = k/16, k%16; if q < r (q+1, r+1) else
    (r+1, 29-q)` formula.
  * `vendor/besu/evm/src/main/java/.../MainnetEVMs.java:1156-1158`
    registers all three operations only inside the Amsterdam
    setup. Fork-gated.

### erigon

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/erigon/execution/vm/opcodes.go:213-215`
    `DUPN = 0xe6`, `SWAPN = 0xe7`, `EXCHANGE = 0xe8`.
  * `vendor/erigon/execution/vm/eips.go:351-371`
    `enable8024()` registers at `GasFastestStep` (= 3).
  * `vendor/erigon/execution/vm/instructions.go:1387-1401`
    `decodeSingle` and `decodePair` — bit-for-bit identical to
    geth's implementation.
  * `vendor/erigon/execution/vm/instructions.go:1404-1482`
    handlers — same shape as geth (end-of-code → 0,
    reserved-range halt, decoded n / (n,m), stack-depth check).

### revm

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/revm/crates/interpreter/src/instructions/stack.rs:62-108`
    `dupn`, `swapn`, `exchange` handlers each begin with
    `check!(context.interpreter, AMSTERDAM)` and read the
    immediate via `context.interpreter.bytecode.read_u8()`.
  * `vendor/revm/crates/interpreter/src/instructions/stack.rs:110-130`
    `decode_single` and `decode_pair` — same formulas as
    geth/erigon, with `Option<usize>` returns. Reserved range
    `x > 90 && x < 128` for single; `x > 81 && x < 128` for
    pair (early-return None).
  * `vendor/revm/crates/interpreter/src/instructions.rs` — gas
    table sets `table[DUPN/SWAPN/EXCHANGE] = 3`.
  * Distinct halt reason:
    `InstructionResult::InvalidImmediateEncoding` (vs. the
    generic `InvalidOpcode` in other clients). Naming
    difference, same observable behavior.

### ethrex

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/ethrex/crates/vm/levm/src/opcodes.rs:176-178`
    opcode definitions; `:340-342` opcode-table entries;
    `:617-623` `build_opcode_table_amsterdam()` registers the
    three handlers.
  * `vendor/ethrex/crates/vm/levm/src/opcode_handlers/dup.rs:27-77`
    `OpDupNHandler` charges `gas_cost::DUPN` (= 3 at
    `gas_cost.rs:82`), reads `code[pc]` with `unwrap_or_default()`
    end-of-code → 0, reserved-range check
    `(0x5B..0x80).contains(&relative_offset)` (= [91, 127]),
    `relative_offset.wrapping_add(145)` decode.
  * `vendor/ethrex/crates/vm/levm/src/opcode_handlers/exchange.rs:30-163`
    `OpSwapNHandler` and `OpExchangeHandler`. EXCHANGE
    reserved range: `(0x52..0x80)` (= [82, 127]). Decode pair
    via XOR/divmod, identical formula.

### nethermind

**Confirmed spec-aligned (2026-05-10).**

  * `vendor/nethermind/src/Nethermind/Nethermind.Evm/Instruction.cs:162-164`
    `DUPN = 0xe6`, `SWAPN = 0xe7`, `EXCHANGE = 0xe8`.
  * `vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.cs:262-266`
    — lookup table only sets the three dispatch entries when
    `spec.IsEip8024Enabled`. Pre-Amsterdam, defaults to
    BadInstruction. Fork-gated.
  * `vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Stack.cs:959-1000`
    handlers charge `GasCostOf.VeryLow` (= 3).
  * `vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Stack.cs:1004-1060`
    `ReadEip8024ImmediateOrZero` (end-of-code → 0),
    `TryDecodeSingle` (formula `(imm + 145) & 0xFF` with
    reserved-range check `(uint)(imm - 0x5B) <= 0x24`,
    equivalent to `[91, 127]`),
    `TryDecodePair` (formula `k = imm ^ 0x8F; q = k >> 4; r =
    k & 0x0F`; reserved-range `(uint)(imm - 0x52) <= 0x2D`,
    equivalent to `[82, 127]`). Returns 1-indexed depth values
    via branchless mask arithmetic (matches spec semantically
    despite different encoding).

## Cross-reference table

| Surface | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Opcodes 0xe6/0xe7/0xe8 dispatch | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Fixed gas = 3 | required | ✓ GasFastestStep | ✓ VeryLowTier | ✓ GasFastestStep | ✓ GasCostOf.VeryLow | ✓ const | ✓ table value |
| End-of-code immediate → 0 | required | ✓ | ✓ | ✓ | ✓ | ✓ unwrap_or_default() | ✓ |
| Reserved-range halt: DUPN/SWAPN [91,127] | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Reserved-range halt: EXCHANGE [82,127] | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| `decode_single`: n = (x + 145) % 256 | required | ✓ | ✓ | ✓ | ✓ | ✓ wrapping_add | ✓ |
| `decode_pair`: k=x^143, formula | required | ✓ | ✓ | ✓ | ✓ branchless mask | ✓ | ✓ |
| Stack-depth halt | required | ✓ ErrStackUnderflow | ✓ UnderflowException | ✓ | ✓ | ✓ | ✓ |
| JUMPDEST after DUPN/SWAPN/EXCHANGE | unchanged analysis | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Fork-gating (pre-Amsterdam reject) | required | ✓ Amsterdam-only enable | ✓ Amsterdam ops | ✓ Amsterdam-only | ✓ spec.IsEip8024Enabled | ✓ build_opcode_table(fork) | ✓ check!(AMSTERDAM) |

## Empirical tests

  * **F1 — DUPN happy path.** Push 17 distinct values, then DUPN
    with imm=0x80 (decodes to n=17). Verify the duplicated value
    matches the 17th-from-top.
  * **F2 — DUPN reserved range.** DUPN imm=0x5b (the JUMPDEST
    byte, in the 91-127 reserved range). Expected: invalid-opcode
    halt before any storage write.
  * **F3 — EXCHANGE happy path.** Pre-stack [3, 2, 1], EXCHANGE
    imm=0x8e (decodes to (n=1, m=2)). Expected: swap top[1] and
    top[2] → [1, 3, 2].
  * **F4 — EXCHANGE reserved range.** EXCHANGE imm=0x52 (in the
    82-127 reserved range). Expected: invalid-opcode halt.
  * **F5 — JUMPDEST after DUPN.** Bytecode `60 04 56 e6 5b 60 01
    60 00 55 00`. JUMP target is position 4 (the 0x5b after the
    0xe6). Per spec, JUMPDEST analyzer treats position 4 as a
    valid JUMPDEST. Expected: JUMP succeeds, slot 0 = 1.
  * **F6 — Pre-Amsterdam dispatch.** Run F1 at Osaka; expect
    invalid-opcode failure.

## Conclusion

**Source-level verified 2026-05-10. No divergence found.**

All six clients implement EIP-8024 spec-aligned across all
surfaces (dispatch, gas, end-of-code immediate, reserved-range
halts, decoding, stack-depth check, JUMPDEST-analysis
interaction, fork-gating). The decode formulas match the spec
bit-for-bit; the reserved-range checks use the spec-mandated
boundaries. revm uses a distinct `InvalidImmediateEncoding`
halt reason vs. the generic `InvalidOpcode` elsewhere — naming
difference, same behavior.

Status: `drafting → final`. Impact: `none`. Item closed unless
a regression is introduced.

## Empirical anchor (2026-05-10)

`probe/check_dupn_swapn_exchange.go` drives geth via
`core.ApplyTransactionWithEVM` through six scenarios.

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/182/probe/check_dupn_swapn_exchange.go

=== C1: DUPN imm=0x80 — duplicates 17th stack item (n=17) ===
    PASS  slot 0 == 1 (the duplicated 17th-from-top value)

=== C2: DUPN imm=0x5b — reserved range (91-127), invalid opcode ===
    PASS  slot 0 == 0 (DUPN halted before SSTORE could run)

=== C3: EXCHANGE imm=0x8e — decodes to (n=1, m=2),
        swaps top[1] and top[2] ===
    PASS  slot[0] == 1 (top of stack, unchanged)
    PASS  slot[1] == 3 (post-swap: was 2, now 3)
    PASS  slot[2] == 2 (post-swap: was 3, now 2)

=== C4: EXCHANGE imm=0x52 — reserved range (82-127), invalid opcode ===
    PASS  slot 0 == 0 (EXCHANGE halted before SSTORE could run)

=== C5: JUMPDEST analysis — `e6 5b` sequence ===
    PASS  slot 0 == 1 (JUMP to position 4 succeeded
                       → 0x5b is a valid JUMPDEST per spec)

=== C6: DUPN at Osaka (pre-Amsterdam) — invalid opcode ===
    PASS  slot 0 == 0 (DUPN is invalid opcode pre-Amsterdam)

Done. Checks: 8  Failures: 0
```

8/8 PASS — geth's EIP-8024:

  * Dispatches `0xe6` (DUPN) and `0xe8` (EXCHANGE) at the
    correct stack semantics (C1, C3).
  * Halts on reserved-range immediates `0x5b` (DUPN) and
    `0x52` (EXCHANGE) (C2, C4).
  * Treats the `0x5b` after a `0xe6` as a valid JUMPDEST per
    spec (C5).
  * Refuses dispatch pre-Amsterdam (C6).

Per #182 §Findings, all six clients implement equivalent
semantics. Reproducing this end-to-end on each client requires
their test harness; future-enhancement multi-client extension.
