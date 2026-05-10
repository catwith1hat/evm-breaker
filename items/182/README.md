---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [18]
eips: [EIP-8024]
splits: []
# main_md_summary: EIP-8024 introduces three new stack-manipulation opcodes — DUPN (0xe6), SWAPN (0xe7), EXCHANGE (0xe8) — that lift the 16-item limit on DUP/SWAP. Each carries a 1-byte immediate decoded via a non-trivial bit pattern with reserved-range halts. Per-client mapping needed for dispatch, immediate decoding, stack-depth checks, JUMPDEST analysis, and PC-out-of-bounds handling.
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

  * `DUPN` / `SWAPN`: reserved range `90 < x < 128` halts with
    exceptional failure; otherwise `n = (x + 145) % 256`,
    yielding `n ∈ [17, 235]`.
  * `EXCHANGE`: reserved range `81 < x < 128` halts; otherwise
    `(n, m) = decode_pair(x)` with `n ∈ [1, 14]`, `m > n`.

PC-out-of-bounds: `code[pc + 1]` evaluates to `0` if beyond
the end (matching `PUSH` semantics). JUMPDEST analysis is
unchanged — if `code[i]` is one of these opcodes and
`code[i + 1] = 0x5b` (JUMPDEST), then `code[i + 1]` IS a
valid jump target.

This is a clean new-opcode audit recipe (see #18 for the
pattern), with three per-opcode decoders that have non-trivial
boundary cases.

## Question

  1. Does each client dispatch `0xe6` / `0xe7` / `0xe8` to the
     correct handlers at fixed 3 gas?
  2. Does each client correctly halt on the reserved-range
     immediate values (`90 < x < 128` for DUPN/SWAPN,
     `81 < x < 128` for EXCHANGE)?
  3. Does each client's `decode_single` and `decode_pair`
     produce the spec-aligned `n` / `(n, m)` pair?
  4. Stack-depth checks: `n > len(stack)` halts (DUPN);
     `n + 1 > len(stack)` halts (SWAPN); `m + 1 > len(stack)`
     halts (EXCHANGE). Per-client.
  5. PC-out-of-bounds: `code[pc + 1]` returns 0 when beyond
     end-of-code. Decoded as `n = (0 + 145) % 256 = 145`,
     which is in the valid range — so a final-byte
     DUPN/SWAPN attempts to access stack item 145, almost
     certainly OOG-halts. Per-client.
  6. JUMPDEST analysis: a `DUPN` / `SWAPN` / `EXCHANGE`
     immediately followed by `0x5b` — does the analyzer
     correctly identify the `0x5b` as a JUMPDEST?
  7. Fork-gating: does each client refuse these opcodes on
     pre-Amsterdam blocks?

## Hypotheses

- **H1.** All six clients implement the three dispatches with
  fixed gas 3.
- **H2.** The non-trivial decode (`(x + 145) % 256` and the
  XOR/divmod pair encoding) is a likely divergence vector —
  off-by-one or boundary errors at `x = 90` (DUPN/SWAPN
  threshold) or `x = 81` (EXCHANGE threshold) or `x = 128`
  (other side of the reserved range).
- **H3.** PC-out-of-bounds handling: clients that don't follow
  the "PUSH-style" semantic of returning 0 may diverge here.
  Some clients might treat end-of-code DUPN as a STOP rather
  than as DUPN-with-immediate=0.
- **H4.** JUMPDEST analyzer divergence: a client that doesn't
  recognize `code[i+1] = 0x5b` after a DUPN as a valid
  JUMPDEST would reject otherwise-valid jumps. Easy
  cross-client probe.
- **H5.** EOF interaction: EIP-8024 lives in legacy bytecode;
  EOF has its own DUPN/SWAPN/EXCHANGE proposals. Verify the
  EIP-8024 implementation doesn't conflict with deactivated
  EOF code paths.

## Findings

### geth

**TBD** — verification needed. Mapping starting points:
`vendor/go-ethereum/core/vm/jump_table.go` for the three
new dispatch entries; `vendor/go-ethereum/core/vm/instructions.go`
for the handlers; `vendor/go-ethereum/core/vm/analysis.go`
for JUMPDEST analyzer.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. Mapping:
`vendor/revm/crates/interpreter/src/instructions/stack.rs`
or `bitwise.rs`. revm has prior EOF DUPN/SWAPN code; verify
the EIP-8024 path doesn't reuse stale logic.

### ethrex

**TBD** — verification needed. Mapping:
`vendor/ethrex/crates/vm/levm/src/opcode_handlers/stack.rs`.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| DUPN dispatch (0xe6) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| SWAPN dispatch (0xe7) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| EXCHANGE dispatch (0xe8) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Fixed gas = 3 (all three) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Reserved-range halt: DUPN/SWAPN x ∈ (90, 128) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Reserved-range halt: EXCHANGE x ∈ (81, 128) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| `decode_single`: n = (x + 145) % 256 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| `decode_pair`: (n, m) from XOR/divmod | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Stack-depth halt | required | TBD | TBD | TBD | TBD | TBD | TBD |
| PC-out-of-bounds: `code[pc+1] = 0` | required | TBD | TBD | TBD | TBD | TBD | TBD |
| JUMPDEST analysis post-DUPN | required | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — DUPN happy path.** Push 30 items on stack via
    PUSH1 ops, then DUPN with `x = 0` (decodes to `n = 145`,
    out of range — OOG-halts) and DUPN with `x = 0x80`
    (decodes to `n = 17`, valid). Verify the duplicated
    value matches `stack[top - 17 + 1]`.
  * **F2 — Reserved-range halt.** Run DUPN with `x = 91`
    (in the reserved range). Expected: exceptional halt.
  * **F3 — Boundary cases.** DUPN with `x = 90` (last valid
    in lower range), `x = 128` (first valid in upper range),
    `x = 0`, `x = 255`.
  * **F4 — End-of-code DUPN.** Bytecode ends with `0xe6`
    (DUPN with no immediate). Expected: `code[pc+1] = 0` →
    decode to `n = 145` → likely OOG-halt because stack
    isn't 145 deep. Verify no panic / no garbage decoding.
  * **F5 — JUMPDEST after DUPN.** Bytecode `0xe6 0x5b 0x56`
    (DUPN; JUMPDEST; JUMP) — push the JUMPDEST offset onto
    stack and JUMP to it. Verify the JUMP succeeds (the
    `0x5b` after `0xe6` is a valid JUMPDEST).
  * **F6 — EXCHANGE pair decoding.** Test all valid `(n, m)`
    pairs across the 81-byte range; verify decoded pairs
    match the spec table.

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients on the dispatch + gas surfaces;
possible divergence on the immediate-decoding boundary
cases (`x = 90` / `x = 81` / `x = 128` thresholds) and
PC-out-of-bounds semantics.

Source-code-review pass needed; F2 (reserved-range halt)
and F4 (end-of-code) are the most likely divergence
catchers.
