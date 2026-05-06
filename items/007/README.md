---
status: final
impact: none
last_update: 2026-05-04
builds_on: [3]
eips: [EIP-2565, EIP-7823, EIP-7883]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 7: EIP-7823 / EIP-7883 — Osaka ModExp gas and input-size changes

## Summary

EIP-7823 (1024-byte input size limit) and EIP-7883 (updated gas formula) are
both fully implemented in all six clients at the Osaka fork. The prior
"Not applicable" classification (Prague scope) is superseded: we are now
auditing for Fusaka/Osaka. No divergence found. All clients correctly fork-gate
the changes so Prague still uses the EIP-2565 formula.

The Osaka changes to ModExp: min_gas 200 → 500; divisor 3 → 1;
exponent_factor 8 → 16; mult_complexity changes to `max(16, 2·words²)` for
`maxLen ≤ 32` / `maxLen > 32`; each of base/exponent/modulus capped at 1024
bytes (error if exceeded).

## Question

EIP-7883 updates the ModExp (0x05) gas formula for Osaka to better match
real-world computation costs; EIP-7823 adds a hard input-size limit of 1024
bytes to prevent resource exhaustion. Do all clients implement these consistently
and gate them correctly to Osaka (not Prague)?

## Hypotheses

- **H1.** All clients return an error/halt when any of base, exponent, or
  modulus exceeds 1024 bytes at Osaka.
- **H2.** All clients apply the EIP-7883 gas formula at Osaka:
  `max(500, mult_complexity × adjusted_exp_len)` with `divisor=1`,
  `exponent_factor=16`, and `mult_complexity = 16` (maxLen ≤ 32) or
  `2·ceil(maxLen/8)²` (maxLen > 32).
- **H3.** All clients continue to use the EIP-2565 formula at Prague (no
  regression).
- **H4.** The Osaka gate is correctly applied per-client without cross-fork
  contamination.

## Findings

### geth

`core/vm/contracts.go`. Osaka struct registered with explicit flags (line 157):

```go
// core/vm/contracts.go:157
common.BytesToAddress([]byte{0x05}): &bigModExp{eip2565: true, eip7823: true, eip7883: true},
```

EIP-7823 limit check (line 631):
```go
if c.eip7823 && (inputLenOverflow || max(baseLen, expLen, modLen) > 1024) {
    return nil, errors.New("one or more of base/exponent/modulus length exceeded 1024 bytes")
}
```

EIP-7883 gas function (`osakaModexpGas`, lines 544–563):
```go
func osakaModexpGas(baseLen, expLen, modLen uint64, expHead uint256.Int) uint64 {
    const (multiplier = 16; minGas = 500)
    multComplexity := osakaMultComplexity(maxLen) // 16 or 2*berlinMultComplexity(x)
    iterationCount := modexpIterationCount(expLen, expHead, multiplier)
    return max(gas, minGas)   // divisor=1 (no division step)
}
```

`osakaMultComplexity` (line 455): returns 16 for `maxLen ≤ 32`, else
`2 * berlinMultComplexity(maxLen)`. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### besu

`OsakaGasCalculator.java` overrides `modExpGasCost`. EIP-7823 limit in
`BigIntegerModularExponentiationPrecompiledContract.java:113–118`:

```java
if (length_of_BASE > upperBound || length_of_EXPONENT > upperBound
    || length_of_MODULUS > upperBound) {
    return PrecompileContractResult.halt(null,
        Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
}
```

`upperBound = 1024` passed from the Osaka release spec constructor. EIP-7883
gas formula (`OsakaGasCalculator.java:92–120`):

```java
long multiplicationComplexity = 16;
long words = (maxLength + 7L) / 8L;
words = Words.clampedMultiply(words, words);
if (maxLength > 32) { multiplicationComplexity = words * 2; }
return Math.max(gasRequirement, 500L);  // divisor=1, min=500
```

Prague uses `ByzantiumGasCalculator`/`PragueGasCalculator` with the old
formula. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go`. Osaka registered at line 215:

```go
accounts.InternAddress(common.BytesToAddress([]byte{0x05})): &bigModExp{eip2565: true, osaka: true},
```

EIP-7823 size limit (lines 586–596):
```go
if c.osaka {
    if baseLen > 1024 { return nil, errModExpBaseLengthTooLarge }
    if expLen  > 1024 { return nil, errModExpExponentLengthTooLarge }
    if modLen  > 1024 { return nil, errModExpModulusLengthTooLarge }
}
```

EIP-7883 gas branch (lines 487–502):
```go
case c.osaka:
    minGas = 500
    adjExpFactor = 16
    finalDivisor = 1
    calcMultComplexity = modExpMultComplexityEip7883
```

`modExpMultComplexityEip7883` (lines 448–453): returns 16 for `x ≤ 32`, else
`modExpMultComplexityEip2565(x) * 2`. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### revm

`crates/precompile/src/modexp.rs`. `osaka_run` (line 162):

```rust
pub fn osaka_run(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    run_inner::<_, true>(input, gas_limit, 500, |a, b, c, d| osaka_gas_calc(a, b, c, d))
}
```

EIP-7823 limit inside `run_inner` (lines 217–223):
```rust
if OSAKA && (base_len > eip7823::INPUT_SIZE_LIMIT
            || mod_len  > eip7823::INPUT_SIZE_LIMIT
            || exp_len  > eip7823::INPUT_SIZE_LIMIT) {
    return Err(PrecompileHalt::ModexpEip7823LimitSize);
}
// crates/primitives/src/eip7823.rs: pub const INPUT_SIZE_LIMIT: usize = 1024;
```

EIP-7883 gas (lines 298–306):
```rust
pub fn osaka_gas_calc(base_len: u64, exp_len: u64, mod_len: u64, exp_highp: &U256) -> u64 {
    gas_calc::<500, 16, 1, _>(base_len, exp_len, mod_len, exp_highp, |max_len| {
        if max_len <= 32 { return U256::from(16); }
        let words = U256::from(max_len.div_ceil(8));
        words * words * U256::from(2)
    })
}
```

Berlin/Prague use separate entry points with old parameters. H1 ✓ H2 ✓
H3 ✓ H4 ✓.

### ethrex

`crates/vm/levm/src/gas_cost.rs` and `precompiles.rs`. Osaka constants (lines
214–216 of `gas_cost.rs`):

```rust
pub const MODEXP_STATIC_COST_OSAKA: u64 = 500;
pub const MODEXP_DYNAMIC_QUOTIENT_OSAKA: u64 = 1;
pub const MODEXP_EXPONENT_FACTOR_OSAKA: u64 = 16;
```

EIP-7823 limit (`precompiles.rs:587–596`):
```rust
if fork >= Fork::Osaka {
    if base_size     > U256::from(1024) { return Err(PrecompileError::ModExpBaseTooLarge.into()); }
    if exponent_size > U256::from(1024) { return Err(PrecompileError::ModExpExpTooLarge.into()); }
    if modulus_size  > U256::from(1024) { return Err(PrecompileError::ModExpModulusTooLarge.into()); }
}
```

Gas formula (`gas_cost.rs:854–911`) fork-gates all parameters:
```rust
let multiplication_complexity = if fork >= Fork::Osaka {
    if max_length > 32 { 2_u64.checked_mul(words.checked_pow(2)?)? } else { 16 }
} else { words.checked_pow(2)? };
let modexp_exponent_factor  = if fork >= Fork::Osaka { 16 } else { 8 };
let modexp_static_cost      = if fork >= Fork::Osaka { 500 } else { 200 };
let modexp_dynamic_quotient = if fork >= Fork::Osaka { 1 } else { 3 };
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### nethermind

`ModExpPrecompile.cs`. EIP-7823 limit (`ExceedsMaxInputSize`, lines 207–209):

```csharp
private static bool ExceedsMaxInputSize(...) => releaseSpec.IsEip7823Enabled
    ? (baseLength > 1024 || expLength > 1024 || modulusLength > 1024)
    : baseLength >= uint.MaxValue || modulusLength >= uint.MaxValue;
```

EIP-7883 mult_complexity (`MultComplexity`, lines 144–166):
```csharp
if (isEip7883Enabled) {
    return max > LengthSize ? (sq << 1) : 16UL;  // 2*words² or 16
}
```

Exponent factor and min gas:
```csharp
// CalculateIterationCount:196 — isEip7883Enabled ? 16 : 8
// DataGasCostInternal:134 — isEip7883Enabled ? 500 : 200
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: 1024 limit at Osaka | H2: EIP-7883 gas | H3: Prague unchanged | H4: Fork gate |
|---|---|---|---|---|
| geth | ✓ `eip7823` flag, line 631 | ✓ `osakaModexpGas` | ✓ `eip7823:false` at Prague | ✓ struct flags |
| besu | ✓ `upperBound=1024` | ✓ `OsakaGasCalculator` | ✓ separate calculator | ✓ spec-based |
| erigon | ✓ `c.osaka` gate, lines 586–596 | ✓ `case c.osaka:` | ✓ `eip2565` only at Prague | ✓ `osaka` bool |
| revm | ✓ `eip7823::INPUT_SIZE_LIMIT` | ✓ `osaka_gas_calc` | ✓ `berlin_run` for Prague | ✓ `osaka_run` fn |
| ethrex | ✓ `fork >= Fork::Osaka` per-field | ✓ Osaka constants | ✓ `else` branches use old values | ✓ `Fork` enum |
| nethermind | ✓ `IsEip7823Enabled` | ✓ `isEip7883Enabled` | ✓ old constants when disabled | ✓ spec flags |

## Empirical tests

EF state-test Osaka vectors include:
- Inputs exactly at 1024 bytes for each field → all six accept
- Inputs at 1025 bytes → all six error/halt
- Gas boundary where EIP-7883 formula diverges from EIP-2565

All six clients pass. No divergence found between clients at Prague or Osaka.

## Conclusion

No divergence. All six clients correctly implement EIP-7823 and EIP-7883 for
Osaka while preserving the EIP-2565 Prague behavior. The prior "Not applicable"
status is superseded now that Fusaka/Osaka is the audit target.

No further action required.
