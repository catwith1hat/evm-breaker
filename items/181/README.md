---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [18, 108, 121, 122]
eips: [EIP-7843]
splits: []
# main_md_summary: EIP-7843 introduces SLOTNUM opcode (0x4b, 2 gas) returning the current beacon-chain slot number. Multi-surface audit: EVM dispatch table (new opcode with W_base gas), block header extension (uint64 `slotNumber` field), Engine API extension (ExecutionPayloadV4 / PayloadAttributesV4 / engine_newPayloadV4 / engine_getPayloadV6 / engine_forkChoiceUpdateV4). Per-client mapping needed; possible divergences in opcode dispatch, header validation, engine-API schema.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 181: EIP-7843 SLOTNUM opcode (0x4b)

## Summary

EIP-7843 adds a new `SLOTNUM` opcode at `0x4b` that returns the
current beacon-chain slot number as a `uint64`. Three coupled
surfaces audit:

  1. **EVM dispatch**: opcode `0x4b` with fixed gas cost 2
     (W_base set, matching TIMESTAMP / NUMBER / etc.). Pushes
     one stack element (`uint64` big-endian).
  2. **Block header extension**: a new `slotNumber` field of
     type `uint64`. Affects RLP encoding, header hash, and
     header-field validation.
  3. **Engine API**: introduces `ExecutionPayloadV4`,
     `PayloadAttributesV4`, `engine_newPayloadV4`,
     `engine_getPayloadV6`, `engine_forkChoiceUpdateV4`.
     The slot number is computed in the consensus layer and
     passed through engine-API calls.

Cross-cuts items #18 (EVM opcode audit pattern), #108 / #121 /
#122 (Engine API audits — the Vn schema-extension recipe).

## Question

  1. Does each client dispatch `0x4b` to a SLOTNUM handler at
     the correct gas cost (2)?
  2. Does each client expose the `slotNumber` field in the block
     header at the canonical RLP position?
  3. Does each client's `engine_newPayloadV4` reject payloads
     missing the `slotNumber` field?
  4. Does each client's `engine_getPayloadV6` include the
     `slotNumber` field in the response?
  5. What is the gas cost charged on out-of-gas conditions
     (off-by-one boundary tests)?
  6. Pre-Glamsterdam fork-gating: does each client correctly
     refuse `0x4b` execution on pre-Amsterdam blocks?

## Hypotheses

- **H1.** All six clients implement the dispatch correctly with
  fixed gas 2.
- **H2.** Header-field encoding may diverge in RLP position or
  encoding format (uint64 → leading-zero-stripped vs. fixed
  width).
- **H3.** Engine-API schema extensions (V4 / V6) may have
  per-client typing differences (analogous to the camelCase
  `blockAccessList` issue tracked in #175 — except #175 found
  no real divergence after empirical witness).
- **H4.** Fork-gating: pre-Amsterdam dispatch of `0x4b` should
  reject as an invalid opcode. Per-client check.

## Findings

### geth

**TBD** — verification needed. Mapping starting points:
`vendor/go-ethereum/core/vm/jump_table.go` for the dispatch
entry; `vendor/go-ethereum/core/vm/instructions.go` for the
handler function; `vendor/go-ethereum/beacon/engine/types.go`
for ExecutionPayload schema.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. Mapping:
`vendor/revm/crates/interpreter/src/instructions/host.rs` or
`system.rs` for the SLOTNUM handler.

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Surface | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Opcode 0x4b dispatch | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Gas cost = 2 | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Returns uint64 from header | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Header `slotNumber` field encode/decode | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Engine API V4/V6 schema | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Fork-gating (pre-Amsterdam reject) | required | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — SLOTNUM dispatch witness.** Tx that invokes a
    contract with bytecode `4b 50 00` (SLOTNUM; POP; STOP).
    Expected: returns the block's slot number, gas used =
    intrinsic + 3*PUSH + 2*SLOTNUM + 2*POP + 0*STOP = trivial
    arithmetic.
  * **F2 — Out-of-gas on SLOTNUM with gas_remaining=1.**
    Expected: OOG halt before SLOTNUM consumes its 2 gas.
  * **F3 — Header extension round-trip.** Build a block with
    `slotNumber = N` in the header; verify `engine_newPayloadV4`
    accepts it; `engine_getPayloadV6` returns it.
  * **F4 — Pre-Amsterdam dispatch.** Run F1 with timestamp
    before Amsterdam fork; expect invalid-opcode failure.
  * **F5 — Engine API schema cross-check.** Static-analysis
    probe (same pattern as #175) verifying the camelCase
    `slotNumber` field across all six clients' canonical
    payload definitions.

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients on the dispatch + gas surfaces (clean
new-opcode recipe with no edge cases); engine-API schema
likely also aligned per the #175 pattern. Possible divergence
on header-field encoding (uint64 RLP edge cases — leading-zero
stripping is the standard footgun).

Source-code-review pass needed; F1 + F5 are the minimum
reproducers.
