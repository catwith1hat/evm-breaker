---
item: 36
title: Arithmetic edge case comparison — geth vs ethrex
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 36. Arithmetic edge case comparison: geth vs ethrex

**Status: No divergence — 16+ test cases all match**

Ran comprehensive arithmetic tests through both geth `evm run` and ethrex `runner`:
- MULMOD: all width paths (64-bit, 128-bit, 192-bit, 256-bit moduli), including modulus = MAX_U256
- ADDMOD: same width paths
- SDIV: -2^255 / -1 = -2^255 (truncated), operands near min/max signed values
- SMOD: similar edge cases
- EXP: boundary exponents

All produced identical storage results between geth and ethrex.

## Files

- `ethrex_test.json` — EF state test fixture: MULMOD/ADDMOD width path tests
- `ethrex_test2.json` — EF state test fixture: SDIV/SMOD signed edge cases
- `ethrex_test3.json` — EF state test fixture: EXP boundary exponents

## Erigon re-audit note

**#36 Arithmetic edges (MULMOD/ADDMOD/SDIV/SMOD/EXP)** — `instructions.go` opcode handlers use `uint256.Int.MulMod`, `AddMod`, `SDiv`, `SMod`, `Exp` from holiman/uint256 with explicit overflow handling. Same library that revm uses via alloy — no novel arithmetic code.
