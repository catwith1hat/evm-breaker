# Item #69 — EXP (0x0A) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the EXP opcode at Prague: gas formula `10 + 50·byteLen(exp) + 0` (no memory), where `byteLen(exp)` is the minimum number of bytes needed to represent the exponent unsigned. Six different bit-twiddling idioms across clients, all mathematically equivalent. Verified uniform.

EXP has been stable since Spurious Dragon (EIP-160 raised `ExpByte` from 10 to 50 in 2016); no Prague changes. It is included here because (a) the per-byte gas calculation uses five different primitives across clients (`BitLen`, `bitLength`, `bitlength()`, `bits()`, `log2floor`, `CountLeadingZeros`), and any off-by-one among those would shift the gas cost by 50, which is observable; (b) it's one of the few opcodes that charges a stack-data-dependent variable amount without touching memory.

## Surfaces audited

1. **Stack pop order.** Top to bottom: `exponent, base` (i.e. base pushed first, exp pushed last, exp on top). Pre-EVM convention: `base EXP exponent` ⇒ stack `[base, exp]`. All six clients read `exp` from the top.
2. **Base gas 10.** Charged at dispatch time (geth/erigon via `constantGas: params.ExpGas`, revm via `Instruction::new(arithmetic::exp, 10)`) OR at the top of the handler (nethermind `Consume(ref gas, GasCostOf.Exp)` before pop; besu via `expOperationGasCost(numBytes) = byte*numBytes + 10` combined; ethrex `EXP_STATIC + byte_cost`).
3. **Per-byte gas 50 (`ExpByte` Spurious-Dragon value).** Multiplied by `byteLen(exp)` where `byteLen` is unsigned minimum-byte-count. All six clients: name is `ExpByteEIP158`/`ExpByteEIP160`/`ExpByteEip160`/`EXP_DYNAMIC_BASE`/`EXP_OPERATION_BYTE_GAS_COST` but value is 50.
4. **`byteLen(0) == 0` convention.** When exponent is zero, `byteLen` is 0, so no per-byte gas is charged. All six clients handle this — geth via `BitLen()==0 ⇒ 0/8==0`, besu via `bitLength()==0`, nethermind via explicit `leadingZeros==32 ⇒ early-return`, revm via `power.is_zero() ⇒ return 0` from `exp_cost`, ethrex via `bits()==0`.
5. **Byte-count formula equivalence.** Five different formulations, all equivalent:
   - geth: `(x.BitLen() + 7) / 8`
   - erigon: `BitLenToByteLen(x.BitLen())` (helper that does `(bitlen + 7) / 8`)
   - besu: `(power.bitLength() + 7) / 8`
   - nethermind: `expSize = 32 - (exponent.CountLeadingZeros() >> 3)`
   - revm: `log2floor(power) / 8 + 1` (for non-zero)
   - ethrex: `(exponent.bits() + 7) / 8`
6. **Gas charge order.** Some clients charge base first then word cost; others combine. Observationally equivalent at the frame level.
7. **Exponentiation semantics.** `result = base^exp mod 2^256`. All six use modular exponentiation. Besu explicitly converts to `BigInteger.modPow` with `MOD_BASE = 2^256`; geth/erigon use `uint256.Exp`; nethermind uses `UInt256.Exp`; revm uses `U256::pow`; ethrex uses `overflowing_pow`.
8. **Stack delta.** −1 (two pops, one push, reusing the exp slot for the result in geth/erigon/revm via `peek`/`popn_top`).
9. **No memory, no state, no access-list, no EIP-7702 interaction.** Pure arithmetic opcode.

## Per-client constants (uniform)

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Base gas | `params.ExpGas = 10` | `10` (at Instruction::new) | `params.ExpGas = 10` | `GasCostOf.Exp = 10` | `EXP_OPERATION_BASE_GAS_COST = 10` | `EXP_STATIC = 10` |
| Per-byte gas | `params.ExpByteEIP158 = 50` | `gas_params[exp_byte_gas] = 50` | `params.ExpByteEIP160 = 50` | `GasCostOf.ExpByteEip160 = 50` | `EXP_OPERATION_BYTE_GAS_COST = 50` | `EXP_DYNAMIC_BASE = 50` |
| Byte-count primitive | `uint256.BitLen()` + `(b+7)/8` | `U256::log2floor(x)/8+1` | `common.BitLenToByteLen(BitLen())` | `CountLeadingZeros()>>3` then `32 - lz` | `Bytes.bitLength()` + `(b+7)/8` | `U256::bits()` + `(b+7)/8` |

Source pointers:

- **geth:** `core/vm/instructions.go:72` (`opExp`: `pop+peek`, `exponent.Exp(&base, exponent)`), `core/vm/gas_table.go:360` (`gasExpEIP158`: `expByteLen = (BitLen+7)/8`, `gas = expByteLen*50 + 10`, `SafeAdd`), `core/vm/jump_table.go:344` (jump-table entry: `constantGas: params.ExpGas`, `dynamicGas: gasExpEIP158` — the Frontier/EIP158 variant is selected by fork at jump-table construction), `params/protocol_params.go:81` (`ExpGas = 10`, `ExpByteEIP158 = 50`).
- **erigon:** `execution/vm/instructions.go:116` (`opExp`), `execution/vm/gas_table.go:424` (`gasExpEIP160`: identical to geth — difference is only the constant name `ExpByteEIP160`), `execution/vm/jump_table.go:275` (`instructionSet[EXP].dynamicGas = gasExpEIP160` via fork-selector override), `execution/protocol/params/protocol.go:86,121` (`ExpGas = 10`, `ExpByteEIP160 = 50`).
- **besu:** `evm/src/main/java/org/hyperledger/besu/evm/operation/ExpOperation.java` full file (pops `number, power`, computes `numBytes = (power.bitLength()+7)/8`, calls `expOperationGasCost(numBytes)`, checks gas, computes `numBI.modPow(powBI, 2^256)`, pushes result left-trimmed to 32 bytes), `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/FrontierGasCalculator.java:425` (`expOperationGasCost(numBytes) = expOperationByteGasCost() * numBytes + 10`), `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/SpuriousDragonGasCalculator.java:27,87` (overrides `EXP_OPERATION_BYTE_GAS_COST = 50`, returned via `expOperationByteGasCost()`).
- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Math2Param.cs:274` (`InstructionExp`: charge `GasCostOf.Exp` first via `Consume`, then pop `a, exponent`, compute `leadingZeros = CountLeadingZeros() >> 3`, if `==32` push 1 (0^x=0 or anything^0=1 — both represented this way? actually no, x^0=1, 0^0=1, but what about 5^0? — see branches below), else compute `expSize = 32 - leadingZeros`, consume word cost `ExpByteCost * expSize`, then branch on base: `a.IsZero ⇒ push 0`, `a.IsOne ⇒ push 1`, else full `UInt256.Exp(a, exponent)`), `src/Nethermind/Nethermind.Core/GasCostOf.cs:36-38` (`Exp = 10`, `ExpByte = 10`, `ExpByteEip160 = 50`), `src/Nethermind/Nethermind.Core/Specs/SpecGasCosts.cs:92` (`ExpByteCost = UseExpDDosProtection ? ExpByteEip160 : ExpByte` — Prague uses `ExpByteEip160 = 50`).
- **revm:** `crates/interpreter/src/instructions/arithmetic.rs:78` (`exp`: `popn_top!([op1], op2)` — `op2` = top = exponent, `op1` = base; `gas!(exp_cost(*op2))`; `*op2 = op1.pow(*op2)` stores base^exp in the old exponent slot), `crates/interpreter/src/instructions.rs` (`Instruction::new(arithmetic::exp, 10)` attaches base 10 at dispatch), `crates/context/interface/src/cfg/gas_params.rs:329` (`exp_cost(power)`: early-return 0 if `power.is_zero()`, else `exp_byte_gas * (log2floor(power)/8 + 1)` with `saturating_mul`), same file:200 (Frontier default `exp_byte_gas = 10`), same file:251 (Spurious-Dragon spec sets `exp_byte_gas = 50`).
- **ethrex:** `crates/vm/levm/src/opcode_handlers/arithmetic.rs:222` (`OpExpHandler`: pops `[base, exp]`, calls `gas_cost::exp(exp)`, then `base.overflowing_pow(exp)`, push result), `crates/vm/levm/src/gas_cost.rs:25-26,250` (`EXP_STATIC = 10`, `EXP_DYNAMIC_BASE = 50`; `exp(exponent)` computes `byte_size = (exponent.bits() + 7) / 8`, returns `EXP_STATIC + EXP_DYNAMIC_BASE * byte_size`).

## Byte-count formula equivalence proof

For non-zero exponent `e` with bit length `b = BitLen(e)`:
- **geth/erigon/besu/ethrex:** `⌈b/8⌉ = (b + 7) / 8` (integer division).
- **revm:** `⌊log2(e)⌋ / 8 + 1 = (b - 1) / 8 + 1` (integer division; because `log2floor(e) = b - 1` for `e > 0`).
- **nethermind:** `expSize = 32 − ⌊lz/8⌋` where `lz = 256 − b`. So `expSize = 32 − ⌊(256 − b) / 8⌋`.

Goal: show all three equal.

For `b` in `[1, 256]`: let `q = (b - 1) / 8` (integer), so `b - 1 = 8q + r` with `r ∈ [0, 7]`, i.e., `b = 8q + r + 1`.

- revm: `(b-1)/8 + 1 = q + 1`.
- geth: `(b+7)/8 = (8q + r + 8) / 8 = q + 1 + r/8 = q + 1` (since `r < 8`).
- nethermind: `32 − ⌊(256 − b)/8⌋ = 32 − ⌊(256 − 8q − r − 1)/8⌋ = 32 − ⌊(255 − 8q − r)/8⌋`. Let `255 − 8q − r = 8(31 − q) + (7 − r)` (since `31·8 + 7 = 255`). So `⌊(255 − 8q − r)/8⌋ = 31 − q` (when `7 − r ∈ [0, 7]`, which holds). Thus `expSize = 32 − (31 − q) = q + 1`. ✓

For `b = 0` (exponent is zero): geth/besu/ethrex produce `7/8 = 0` → 0 word cost. revm short-circuits `power.is_zero()` → 0. Nethermind's `lz = 256`, `⌊256/8⌋ = 32`, triggers the early-return branch pushing 1 without any word-cost charge (gas = 10 only). All six produce identical gas: 10.

All three formulations are equivalent. ✓

## Ordering differences (observationally equivalent)

| Step | geth / erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- |
| (a) Dispatch base 10 | attached constantGas | NOT dispatch — included in `expOperationGasCost` | `Consume(Exp)` at handler top | attached at Instruction::new | NOT dispatch — included in `gas_cost::exp` |
| (b) Pop stack | pop+peek | pop+pop | pop+pop | popn_top ([base], exp) | pop array [base, exp] |
| (c) Compute byteLen | in gas func | after pop | after pop via CLZ | via `log2floor` | via `bits()` |
| (d) Word cost charged | in gas func (SafeAdd with base) | in expOperationGasCost | after byteLen via `Consume(ExpByteCost*expSize)` | via `exp_cost` saturating_mul | in `gas_cost::exp` checked_add |
| (e) Gas check | dynamicGas return | `remainingGas < cost` | Consume auto-OOG | gas! macro | increase_consumed_gas |
| (f) pow | after gas | after gas | branch on 0/1/other after gas | `op1.pow(*op2)` after gas | `overflowing_pow` after gas |

The only ordering wrinkle worth flagging: **nethermind charges base 10 BEFORE the stack-underflow check** (charges `Exp = 10` at the top, then pops; if pop fails with underflow, the 10 has already been consumed). geth/erigon/besu/revm/ethrex check underflow first via dispatch-time stack check or popn_top's length precheck. Under standard OOG-consumes-all-gas semantics this is identical at the frame level. If the frame has exactly 9 gas, all six halt regardless; if the frame has exactly 10 gas and the stack has 1 item, nethermind consumes 10 then halts with 0, others halt with 10 remaining of the frame's gas — but because the halt consumes all remaining gas in both cases, still equivalent at the transaction level.

Wait — actually "underflow consumes all remaining gas" is the standard EVM semantics, so it doesn't matter whether nethermind charges 10 before the underflow or not. Gas remaining on a failed halt is 0 in every client. Same exit state.

## Edge cases to fuzz

- **E1.** `0^0` = 1 (EVM convention). All six must agree. `a.IsZero` path in nethermind pushes 0 — but wait, `a = 0` and `exp = 0`: the code enters the `leadingZeros == 32` branch FIRST (exponent is zero), pushes 1, skips the base check. ✓ Geth's `uint256.Exp(0, 0) = 1` by library convention. Besu's `BigInteger.ZERO.modPow(BigInteger.ZERO, 2^256) = 1`. Revm's `U256::ZERO.pow(U256::ZERO) = 1`. Ethrex's `U256::ZERO.overflowing_pow(U256::ZERO) = (1, false)`.
- **E2.** `0^1` = 0. Nethermind: exp=1, leadingZeros=255, lz>>3=31, expSize=1, charges 50 word cost; then a.IsZero path pushes 0. ✓
- **E3.** `1^(any)` = 1. Nethermind has an explicit `a.IsOne` branch that short-circuits without computing the full `UInt256.Exp`. Others compute it directly. Same result.
- **E4.** `2^255` = `0x80000000…00`. Expected; tests that modular reduction works correctly.
- **E5.** `2^256` = 0. This is a key overflow case — result should be 0 (wraps to zero). All six must use `mod 2^256` semantics.
- **E6.** `(2^256 − 1)^(2^256 − 1)` — max-max case, exercises the largest possible exponent byte length = 32, so gas = `10 + 50·32 = 1610`.
- **E7.** Exponent with only a single set bit at position 255 (value = 2^255). bitlen = 256, byteLen = 32. Gas 1610.
- **E8.** Exponent with only a single set bit at position 0 (value = 1). bitlen = 1, byteLen = 1. Gas = 10 + 50 = 60.
- **E9.** Exponent with top byte all-zero but byte 30 non-zero (e.g., `0x00ff00…00`). bitlen = 248, byteLen = 31. Gas = 10 + 50·31 = 1560. Exercises the `32 − lz/8` branch around byte boundary.
- **E10.** Stack underflow with 0 gas — halt, 0 remaining.
- **E11.** Stack underflow with exactly 10 gas — nethermind consumes 10 first then halts; others halt leaving 10. Because halt-consumes-all-gas applies everywhere, same exit.
- **E12.** EXP inside STATICCALL — allowed (no state mutation).
- **E13.** EXP inside CREATE init-code — normal.
- **E14.** EXP with exact gas `10 + 50·byteLen` — passes.
- **E15.** EXP with gas `10 + 50·byteLen − 1` — OOG.
- **E16.** `a^b` where `a = 2^128`, `b = 2` → `a^b = 2^256 = 0` modulo `2^256`. Byte length of exp = 1, gas = 60.
- **E17.** `a^b` where `a = 2`, `b = 256` → `2^256 = 0`. Byte length of exp = 2 (b = 0x0100), gas = 10 + 100 = 110.
- **E18.** `a = 3, b = 0xff` → `3^255 mod 2^256`. Byte length = 1, gas = 60. Test modular reduction on small base.

Priority fuzzing vectors: **E5** (2^256 wrap), **E9** (byte-boundary byteLen), **E11** (underflow + base-gas-before-pop divergence surface in nethermind).

## Historical notes

- EIP-160 (Spurious Dragon, 2016) raised `ExpByte` from 10 to 50.
- No subsequent change; at Prague the formula is `10 + 50·byteLen(exp)`.
- Byzantium/Constantinople/Berlin/Shanghai/Cancun all left EXP untouched.

## Conclusion

EXP is a narrow, uniform surface. All six clients agree on the `10 + 50·byteLen(exp)` formula and on the `byteLen(0) = 0` edge case. Five syntactically different byte-count formulas (`(BitLen+7)/8`, `BitLenToByteLen`, `bitLength+7)/8`, `log2floor/8+1`, `32-CLZ/8`, `bits+7)/8`) are all mathematically equivalent — proof above. No new divergence identified.

Nethermind's base-charge-before-pop is the only ordering wrinkle; under the halt-consumes-all-gas invariant it is observationally identical to the other clients. Fuzzing priority is low-medium beyond existing state-test coverage; E5 and E9 are worth targeted exercise because they probe the modular-wrap and byte-boundary paths.
