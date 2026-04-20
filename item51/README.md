---
item: 51
title: EXP opcode gas calculation
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 51. EXP opcode gas calculation

**Status: Closed — no fork. All 5 clients compute `byte_length(0) = 0` → EXP gas = 10 for zero exponent; leading-zero handling converges via `bitLen/8` (or the `log2floor/8+1` equivalent for non-zero).**

#### Source-level audit — zero-exponent edge
- **go-ethereum** `core/vm/gas_table.go:361`: `expByteLen = (stack.BitLen() + 7) / 8`. `big.Int.BitLen()` returns 0 for zero → expByteLen=0 → gas=10.
- **besu** `evm/.../operation/ExpOperation.java:57`: `numBytes = (power.bitLength() + 7) / 8`. Tuweni `Bytes.bitLength()` returns 0 for all-zero → numBytes=0 → gas = `50 * 0 + 10 = 10`.
- **reth/revm** `revm-interpreter/src/gas/calc.rs:91-93`: explicit `if power.is_zero() { Some(EXP) }` → gas=10 directly, no byte_length computed for zero case.
- **ethrex** `crates/vm/levm/src/gas_cost.rs:250-263`: `exponent.bits()` (primitive_types `U256::bits()` returns 0 for zero) `+ 7 / 8 = 0`. Gas = `EXP_STATIC + 50*0 = 10`.
- **nethermind** `Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:289-294`: `CountLeadingZeros() >> 3 == 32` for zero exponent — short-circuits to `PushOne` without charging the byte-multiplied cost; only the fixed 10-gas `GasCostOf.Exp` (line 279) applies.

#### Empirical verification — state test `exp_gas_zero_exponent.json`
Contract `0x...c0de` with bytecode `6000 600b 0a 5f 55 00` (PUSH1 0, PUSH1 11, EXP, PUSH0, SSTORE, STOP). Simple tx calls it.

geth result: gas used = 43,118 = 21,000 (intrinsic) + 3+3+10+2+22,100+0 (PUSH1, PUSH1, EXP=10 ✓, PUSH0, SSTORE, STOP). Post-state root `0x06d79f85…b7eb3`, storage[0] = 1 (= 11^0).

The `EXP=10` charge is directly observable in the gas accounting: any client charging 60 for the zero-exponent case would fail the post-state root match because the coinbase fee balance (= gasUsed × priority_fee) would be 150 units larger.

Source audits show all 5 clients cannot reach the `byte_length=1` branch for zero input; therefore the state root will match. Not pursued further.

#### Non-zero edge equivalence
Each client uses one of the equivalent formulas:
- `(bitLen + 7) / 8` (geth, besu, ethrex)
- `log2floor(power) / 8 + 1` (revm) — equivalent for non-zero
- `32 - (CountLeadingZeros / 8)` (nethermind) — also equivalent

For any given `power != 0`, all three produce the same byte count. No fork.

## Files

- `exp_gas_zero_exponent.json` — EF state test fixture; calls a `PUSH1 0; PUSH1 11; EXP; PUSH0; SSTORE; STOP` contract and verifies EXP costs 10 gas

## Erigon re-audit note

**#51 EXP zero-exponent gas** — `gas_table.go:411-422` (frontier) and `:424-435` (EIP-160 / current): `expByteLen = BitLenToByteLen(exponent.BitLen())`. For zero, `BitLen()=0 → byteLen=0 → gas = params.ExpGas + 0 = 10`. Matches the other 5 clients.
