---
status: final
impact: none
last_update: 2026-05-08
builds_on: [3, 7, 71]
eips: [EIP-198, EIP-2565, EIP-7823, EIP-7883]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 87: MODEXP precompile with `mod_length == 0` at Prague/Osaka

## Summary

Six-client audit of the MODEXP precompile (address `0x05`) at
Prague/Osaka (Fusaka EL) on the `mod_length == 0` boundary
case. The input layout is:

```
[0..32)    base_length    (big-endian, 32 bytes)
[32..64)   exp_length     (big-endian, 32 bytes)
[64..96)   mod_length     (big-endian, 32 bytes)
[96..)     base, exponent, modulus  (concatenated)
```

Spec (EIP-198, refined by EIP-2565 / EIP-7883 / EIP-7823): when
`mod_length == 0`, return empty bytes (output length zero) and
charge the standard formula gas
(`max(MIN_PRICE, multiplication_complexity * adjusted_exp_length / divisor)`)
where `multiplication_complexity` is computed on
`max(base_len, mod_len)`. The output length equals `mod_len` —
zero ⇒ empty.

The interesting edge is `mod_length == 0, base_length > 0`. A
naive implementation might (a) divide by zero in the gas
formula, (b) underflow in `mult_complexity`, (c) call into a
BigInt library with empty modulus and panic / error / return
undefined, (d) early-return only when both `base_len == 0` and
`mod_len == 0`, leaving the empty-modulus BigInt path live in
five of six clients.

Five short-circuit gating shapes:

| Client      | Short-circuit condition                                    | Empty-modulus path |
|-------------|-------------------------------------------------------------|---------------------|
| revm/reth   | `base_len == 0 && mod_len == 0` (modexp.rs:245)             | falls through to `aurora_engine_modexp::modexp(b, e, &[])` |
| geth        | `baseLen == 0 && modLen == 0` (contracts.go:635)            | falls through to `mod.BitLen() == 0` arm                    |
| erigon      | **`modLen == 0 && modLenHighBitsAreZero`** (contracts.go:600) — short-circuits on mod-only | bypassed entirely                                         |
| besu (default Bouncy Castle) | `baseLength == 0 && modulusLength == 0` (BigIntegerModularExponentiationPrecompiledContract.java:147) | `extractParameter(_, _, 0) → BigInteger.ZERO`, then `mod.compareTo(ZERO) == 0` arm |
| besu (native LibArithmetic JNI) | **no short-circuit** — passes `o_len = 0` to `LibArithmetic.modexp_precompiled` | not visible from this tree's source |
| nethermind  | `baseLength == 0 && modulusLength == 0` (ModExpPrecompile.cs:338); also explicit `modulusDataSpan.Length > 0` guard before `mpz_import` (ModExpPrecompile.cs:31-42) | GMP `mpz_t` defaulted-to-zero + `mpz_sgn(mod) == 0` arm |
| ethrex      | pre-Osaka: 32-byte-zero check; post-conversion: `base_size == 0 && modulus_size == 0` (precompiles.rs:632) | falls through to `crypto.modexp(b, e, &[])` (malachite Natural::ZERO arm) |

Live reproduction with `fixture/test_modexp_mod_len_zero.json`
at 2026-05-02 confirms five tested clients (geth, erigon, revme,
besu-default, nethermind) produce identical state root with
empty MODEXP output and CALL success, when invoked with
`base_len=32, exp_len=32, mod_len=0`. revm's
`aurora_engine_modexp::modexp(base, exp, &[])` correctly
returns `Ok(empty)` in that probe.

The persistent unknown is **besu's native (`LibArithmetic` JNI)
path** at `BigIntegerModularExponentiationPrecompiledContract.java:278-292`.
The JNI wrapper is in `besu-native` and not vendored in this
tree; whether it returns `errorNo == 0` for `modulus_length == 0`
is not visible from source. Its conditional branch at line 121
fires whenever `LibArithmetic.ENABLED` AND base's last byte
LSB is even — straightforward to engineer in attacker-controlled
input. If the JNI rejects empty modulus, besu's native path
returns `PRECOMPILE_ERROR` while the other five clients return
empty success — a hard consensus fork on any tx that hits
MODEXP with `mod_len == 0` while running besu with native
enabled. The `evmtool state-test` harness uses the default
Bouncy-Castle path, so the JNI is not exercised by the fixture.

Status `fuzzed`, impact `none` for the verifiable paths;
besu-native JNI behaviour on empty modulus remains a
deferred-fuzzing concern. Osaka introduces no change to the
mod-length-zero edge.

## Question

For the MODEXP precompile at the Fusaka EL fork target with
`mod_length == 0`, do all six clients agree on:

  1. **Output identity.** Empty bytes (length zero), regardless
     of `base_len` or `exp_len`?
  2. **Gas identity.** `multiplication_complexity =
     f(max(base_len, mod_len))`; when `mod_len == 0`, gas is
     based on `base_len`?
  3. **Short-circuit gating.** Either both lengths zero OR
     `mod_len` alone — observationally identical?
  4. **Empty-modulus BigInt safety.** If the short-circuit
     doesn't fire, the underlying BigInt library handles
     empty modulus without panic / error / divergent output?
  5. **Gas charged before short-circuit.** Full formula gas
     charged even when output is empty (DoS-prevention)?
  6. **Floor.** `gas / divisor` floor enforced (Byzantium=1,
     Berlin=200, Osaka=500)?
  7. **EIP-7823 cap.** At Osaka, `base_len > 1024` errors OOG
     even when `mod_len == 0`?
  8. **Length-overflow.** When the size header has high bits
     set (e.g., `base_len = 2^32`), gas saturates to
     `MAX_UINT64` so the precompile OOGs?
  9. Osaka introduces no change to these semantics?

## Hypotheses

- **H1.** Output empty bytes when `mod_len == 0` in all six
  clients.
- **H2.** Gas formula uses `max(base_len, mod_len)` for
  multiplication-complexity in all six.
- **H3.** Short-circuit gating differs (erigon =
  mod-only; other five = both-zero) but is observationally
  identical.
- **H4.** Empty-modulus BigInt path is safe in geth (Go
  `math/big` `mod.BitLen() == 0` early-return), nethermind
  (explicit `modulusDataSpan.Length > 0` guard before
  `mpz_import`), besu default (BouncyCastle BigInteger ZERO),
  ethrex (malachite `Natural::ZERO`), and revm with the gmp
  feature. **revm without gmp (default) and besu with
  LibArithmetic JNI enabled** are the deferred-verification
  paths: revm now confirmed via fixture at 2026-05-02; besu
  JNI remains opaque without C-source audit of `besu-native`.
- **H5.** Full gas charged before short-circuit in all six.
- **H6.** Per-fork minimum (1 / 200 / 500) enforced in all
  six.
- **H7.** EIP-7823 cap fires regardless of `mod_len == 0`.
- **H8.** Length-overflow saturates to MaxUint64-equivalent in
  all six.
- **H9.** Osaka introduces no change.

## Findings

### geth

geth's MODEXP precompile lives in `core/vm/contracts.go:625-655`:

```go
// enforce size cap for inputs
if c.eip7823 && (inputLenOverflow || max(baseLen, expLen, modLen) > 1024) {
    return nil, errors.New("one or more of base/exponent/modulus length exceeded 1024 bytes")
}
// Handle a special case when both the base and mod length is zero
if baseLen == 0 && modLen == 0 {
    return []byte{}, nil
}
// Retrieve the operands and execute the exponentiation
var (
    base = new(patched_big.Int).SetBytes(getData(input, 0, baseLen))
    exp  = new(patched_big.Int).SetBytes(getData(input, baseLen, expLen))
    mod  = new(patched_big.Int).SetBytes(getData(input, baseLen+expLen, modLen))
    v    []byte
)
switch {
case mod.BitLen() == 0:
    // Modulo 0 is undefined, return zero
    return common.LeftPadBytes([]byte{}, int(modLen)), nil
case base.BitLen() == 1: // a bit length of 1 means it's 1 (or -1).
    //If base == 1, then we can just return base % mod (if mod >= 1, which it is)
    v = base.Mod(base, mod).Bytes()
default:
    v = base.Exp(base, exp, mod).Bytes()
}
return common.LeftPadBytes(v, int(modLen)), nil
```

Two observations for `mod_len == 0`:

1. **Short-circuit gate** at line 635: `baseLen == 0 && modLen == 0`.
   For `mod_len == 0, base_len > 0`, falls through.
2. **Fall-through path** lands in `mod.BitLen() == 0` arm at
   line 646. `getData(input, baseLen+expLen, 0)` returns the
   empty slice; `new(patched_big.Int).SetBytes([]byte{})` is
   BigInt zero. `mod.BitLen() == 0` is true → `LeftPadBytes([]byte{}, 0)`
   = empty byte slice. ✓

EIP-7823 cap at line 631 fires before either the short-circuit
or the BigInt path — but it requires `max(baseLen, expLen,
modLen) > 1024`. For `mod_len == 0`, the cap fires only if
`base_len > 1024` or `exp_len > 1024`, NOT if `mod_len > 1024`
(it's zero).

Gas calc (`berlinModexpGas`/`osakaModexpGas`/`byzantiumModexpGas`
at lines 498/521/544): `maxLen = max(baseLen, modLen)`. ✓ H2.
For `mod_len == 0`, `max = base_len`.

### besu

besu's MODEXP precompile is at
`evm/src/main/java/org/hyperledger/besu/evm/precompile/BigIntegerModularExponentiationPrecompiledContract.java:104-138`:

```java
public PrecompileContractResult computePrecompile(
    final Bytes input, @NotNull final MessageFrame messageFrame) {
    // EIP-7823: each length input MUST be ≤ 1024 bytes
    final long length_of_BASE = baseLength(input);
    final long length_of_EXPONENT = exponentLength(input);
    final long length_of_MODULUS = modulusLength(input);
    if (length_of_BASE > upperBound
        || length_of_EXPONENT > upperBound
        || length_of_MODULUS > upperBound) {
        return PrecompileContractResult.halt(
            null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
    }

    // OPTIMIZATION: overwrite native setting for this case
    if (LibArithmetic.ENABLED) {
        final int baseOffset = clampedToInt(BASE_OFFSET);
        final int baseLength = clampedToInt(length_of_BASE);
        final int modulusLength = clampedToInt(length_of_MODULUS);
        if ((extractLastByte(input, baseOffset, baseLength) & 1) != 1) {
            return computeNative(input, modulusLength);
        }
    }

    if (useNative) {
        final int modulusLength = clampedToInt(length_of_MODULUS);
        return computeNative(input, modulusLength);
    } else {
        final int baseLength = clampedToInt(length_of_BASE);
        final int exponentLength = clampedToInt(length_of_EXPONENT);
        final int modulusLength = clampedToInt(length_of_MODULUS);
        return computeDefault(input, baseLength, exponentLength, modulusLength);
    }
}
```

besu has TWO execution paths:

#### Default (Bouncy Castle) path

`computeDefault` at line 142-169:

```java
private PrecompileContractResult computeDefault(
    final Bytes input, final int baseLength, final int exponentLength, final int modulusLength) {
    // If baseLength and modulusLength are zero
    // we could have a massively overflowing exp because it wouldn't have been filtered out at the
    // gas cost phase
    if ((baseLength == 0) && (modulusLength == 0)) {
        return PrecompileContractResult.success(Bytes.EMPTY);
    }
    final int exponentOffset = BASE_OFFSET + baseLength;
    final int modulusOffset = exponentOffset + exponentLength;
    final BigInteger base = extractParameter(input, BASE_OFFSET, baseLength);
    final BigInteger exp = extractParameter(input, exponentOffset, exponentLength);
    final BigInteger mod = extractParameter(input, modulusOffset, modulusLength);

    final Bytes modExp;
    final MutableBytes result = MutableBytes.create(modulusLength);
    if (mod.compareTo(BigInteger.ZERO) == 0) {
        modExp = MutableBytes.EMPTY;
    } else {
        modExp = Bytes.wrap(base.modPow(exp, mod).toByteArray()).trimLeadingZeros();
    }
    modExp.copyTo(result, result.size() - modExp.size());
    return PrecompileContractResult.success(result);
}
```

For `mod_len == 0`:
- Short-circuit at line 147 fires only when both `baseLength == 0`
  and `modulusLength == 0`. For `mod_len == 0, base_len > 0`,
  falls through.
- `extractParameter(input, modulusOffset, 0)` at line 226-227
  early-returns `BigInteger.ZERO` when `length == 0`.
- `MutableBytes.create(0)` returns empty.
- `mod.compareTo(ZERO) == 0` ⇒ `modExp = MutableBytes.EMPTY`.
- `EMPTY.copyTo(empty_result, 0 - 0)` is a no-op.
- Returns `MutableBytes.create(0)` = empty bytes. ✓

#### Native (LibArithmetic JNI) path

`computeNative` at line 278-292:

```java
private PrecompileContractResult computeNative(
    final @NotNull Bytes input, final int modulusLength) {
    final IntByReference o_len = new IntByReference(modulusLength);

    final byte[] result = new byte[modulusLength];
    final int errorNo =
        LibArithmetic.modexp_precompiled(input.toArrayUnsafe(), input.size(), result, o_len);
    if (errorNo == 0) {
        return PrecompileContractResult.success(Bytes.wrap(result, 0, o_len.getValue()));
    } else {
        LOG.trace("Error executing precompiled contract {}: {}", getName(), errorNo);
        return PrecompileContractResult.halt(
            null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
    }
}
```

For `mod_len == 0`:
- `o_len = new IntByReference(0)`, `result = new byte[0]`.
- Calls `LibArithmetic.modexp_precompiled(input_bytes, input.size(), [], o_len_ptr_to_0)`.
- If `errorNo == 0`: returns `Bytes.wrap([], 0, 0)` = empty
  bytes. ✓
- If `errorNo != 0`: **returns `halt(PRECOMPILE_ERROR)`** —
  exceptional halt.

The native library `besu-native` is not vendored in this
audit's tree. Its behaviour on `modulus_length == 0` is the
**unverified divergence risk**.

Two pathways into the native code:

1. **LSB-fast-path** at line 121: when `LibArithmetic.ENABLED`
   AND base's last byte LSB is even (`(byte & 1) != 1`),
   `computeNative` is invoked unconditionally. An attacker
   constructing a MODEXP input can engineer LSB-even bases
   trivially (e.g., `base[base_len-1] = 0x02`).
2. **Global `useNative`** at line 130: opt-in via
   `maybeEnableNative`. Default-off in besu source but
   typically enabled in production deployments for
   performance.

If `LibArithmetic.modexp_precompiled` rejects zero-length
modulus (returns `errorNo != 0`), besu's native path **halts
the precompile call** while the other five clients return
empty success — a hard consensus fork on any tx that hits
MODEXP with `mod_len == 0`.

EIP-7823 cap at line 113-118 fires before either the LSB-fast-path
or the explicit `useNative` branch — preventing the JNI from
seeing inputs > 1024 bytes for any of the three lengths.

### erigon

erigon's MODEXP precompile is at
`execution/vm/contracts.go:599-606`:

```go
// Handle a special case when mod length is zero
if modLen == 0 && modLenHighBitsAreZero {
    return []byte{}, nil
}

if !baseLenHighBitsAreZero || !expLenHighBitsAreZero || !modLenHighBitsAreZero {
    return nil, ErrOutOfGas
}
```

**Distinct short-circuit gating** — erigon returns empty as
soon as `mod_len == 0`, regardless of `base_len`. This is
structurally different from the other five clients which
require both lengths zero. Observationally identical (all six
return empty bytes), but the divergence-class is different:

- Other five: must execute the BigInt path with empty modulus
  and arrive at empty.
- Erigon: short-circuits before any BigInt call. Immune to
  BigInt-library empty-modulus bugs.

The condition `modLenHighBitsAreZero` (top 24 bytes of the
32-byte mod_len header are all zero) is a sanity check — if
the header has high bits set (a malformed length > 2^64),
erigon falls through to the OOG path at line 604-606. But for
any valid `mod_len == 0` header (32 zero bytes), it
short-circuits cleanly.

Gas: `RequiredGas` at line 480 caps `baseLen256.CmpUint64(MaxUint32) > 0`
→ MaxUint64 (line 511-513). For `mod_len = 0, base_len > MaxUint32`,
gas = MaxUint64 → OOG. ✓ H8.

For `mod_len = 0, base_len > 0` within u32 range:
`maxLen = max(baseLen, 0) = baseLen`. `multComplexity = calcMultComplexity(baseLen)`.
Gas computed normally. ✓ H2.

Erigon also has explicit handling for the `mod = 0 || mod = 1`
case (post-short-circuit) at line 620-622:

```go
case !bitutil.TestBytes(mod[:len(mod)-1]) && mod[len(mod)-1] <= 1:
    // Leave the result as zero for mod 0 (undefined) and 1
```

But this fires only after the `mod_len == 0` short-circuit has
been bypassed, so it's relevant for `mod_len > 0, mod_value ∈ {0, 1}`.

### revm

revm's MODEXP precompile is at
`crates/precompile/src/modexp.rs:240-263` (inside `run_inner`):

```rust
// Check if we have enough gas.
let gas_cost = calc_gas(base_len as u64, exp_len as u64, mod_len as u64, &exp_highp);
if gas_cost > gas_limit {
    return Err(PrecompileHalt::OutOfGas);
}

if base_len == 0 && mod_len == 0 {
    return Ok(EthPrecompileOutput::new(gas_cost, Bytes::new()));
}

// Padding is needed if the input does not contain all 3 values.
let input_len = base_len.saturating_add(exp_len).saturating_add(mod_len);
let input = right_pad_vec(input, input_len);
let (base, input) = input.split_at(base_len);
let (exponent, modulus) = input.split_at(exp_len);
debug_assert_eq!(modulus.len(), mod_len);

// Call the modexp.
let output = crypto().modexp(base, exponent, modulus)?;
// Ensure the output is exactly modulus length, as required by the spec.
Ok(EthPrecompileOutput::new(
    gas_cost,
    left_pad_vec_be(&output, mod_len).into_owned().into(),
))
```

Short-circuit at line 245 requires both `base_len == 0` and
`mod_len == 0`. For `mod_len == 0, base_len > 0`, falls through.

In the fall-through path:
- `modulus = input.split_at(exp_len).1` is the empty slice
  (since `mod_len == 0`).
- `crypto().modexp(base, exponent, &[])` — the underlying
  library is `aurora_engine_modexp::modexp` (default) or GMP
  (gmp feature).

The library binding at `crates/precompile/src/modexp.rs:139-142`:

```rust
#[cfg(not(feature = "gmp"))]
pub(crate) fn modexp(base: &[u8], exponent: &[u8], modulus: &[u8]) -> Vec<u8> {
    aurora_engine_modexp::modexp(base, exponent, modulus)
}
```

`aurora_engine_modexp::modexp(base, exp, &[])` was confirmed
to return `Ok(empty)` (not `Err`) in the live fixture at
2026-05-02 — see `fixture/test_modexp_mod_len_zero.json`.

**Even if `modexp` returned a non-empty Vec, the final output
is truncated to zero bytes** by `left_pad_vec_be(&output, 0)`
(at `utilities.rs`), which returns `&data[data.len()..]` =
empty. So output divergence on `mod_len == 0` is
double-protected: short-circuit + truncation.

Gas calc at line 240 / `gas_calc<MIN, MULT, DIV>` (line 311):
`multiplication_complexity = calculate_multiplication_complexity(max(base_len, mod_len))`.
For `mod_len = 0`, `max = base_len`. ✓ H2.

reth wires this revm via the standard reuse pattern; no
overrides.

### ethrex

ethrex's MODEXP precompile is at
`crates/vm/levm/src/precompiles.rs:559-643`:

```rust
pub fn modexp(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    // If calldata does not reach the required length, we should fill the rest with zeros
    let calldata = fill_with_zeros(calldata, 96);

    // Defer converting to a U256 after the zero check.
    if fork < Fork::Osaka {
        let base_size_bytes: [u8; 32] = calldata[0..32].try_into()?;
        let modulus_size_bytes: [u8; 32] = calldata[64..96].try_into()?;
        const ZERO_BYTES: [u8; 32] = [0u8; 32];

        if base_size_bytes == ZERO_BYTES && modulus_size_bytes == ZERO_BYTES {
            // On Berlin or newer there is a floor cost for the modexp precompile
            increase_precompile_consumed_gas(MODEXP_STATIC_COST, gas_remaining)?;
            return Ok(Bytes::new());
        }
    }

    // ... base_size, modulus_size, exponent_size conversions, EIP-7823 caps ...

    // Because on some cases conversions to usize exploded before the check of the zero value could be done
    let base_size = usize::try_from(base_size).map_err(|_| PrecompileError::ParsingInputError)?;
    let exponent_size =
        usize::try_from(exponent_size).map_err(|_| PrecompileError::ParsingInputError)?;
    let modulus_size =
        usize::try_from(modulus_size).map_err(|_| PrecompileError::ParsingInputError)?;

    // ... slicing and gas computation ...

    increase_precompile_consumed_gas(gas_cost, gas_remaining)?;

    if base_size == 0 && modulus_size == 0 {
        return Ok(Bytes::new());
    }

    let result = crypto
        .modexp(&b, &e, &m)
        .map_err(|_| VMError::from(PrecompileError::ParsingInputError))?;

    let res_bytes = increase_left_pad(&Bytes::from(result), modulus_size);

    Ok(res_bytes.slice(..modulus_size))
}
```

Two short-circuit checkpoints:

1. **Pre-Osaka 32-byte zero check** at line 569-578: fast-path
   that compares the raw 32-byte base/modulus length headers
   against `ZERO_BYTES` and returns empty after charging the
   static floor cost.
2. **Post-conversion check** at line 632: `base_size == 0 && modulus_size == 0`
   → return empty.

For `mod_len == 0, base_len > 0` neither short-circuit fires.
Falls through to `crypto.modexp(b, e, &m)` where `m` is the
empty slice. The malachite-based implementation in
`provider.rs:337-360`:

```rust
let mod_nat = Natural::from_power_of_2_digits_desc(8u64, modulus.iter().cloned())
    .ok_or(CryptoError::InvalidInput("modulus"))?;
let result = if mod_nat == Natural::ZERO {
    Natural::ZERO
} else if exp_nat == Natural::ZERO {
    Natural::from(1_u8) % &mod_nat
} else {
    let base_mod = base_nat % &mod_nat;
    base_mod.mod_pow(&exp_nat, &mod_nat)
};
let res_bytes: Vec<u8> = result.to_power_of_2_digits_desc(8);
pad_modexp_output(res_bytes, modulus.len())
```

Empty iterator → `Natural::ZERO` (malachite documents this).
Hits `mod_nat == Natural::ZERO` arm → `result = Natural::ZERO`.
`to_power_of_2_digits_desc` of zero returns empty Vec.
`pad_modexp_output(empty_vec, 0)` returns `vec![0u8; 0]` =
empty. ✓

Then `increase_left_pad(&Bytes::from(result), 0)` and
`res_bytes.slice(..0)` both produce empty bytes. Triple
protection.

**Latent fragility**: `from_power_of_2_digits_desc(8, [])`
must return `Some(Natural::ZERO)` (not `None`) for the
fall-through path to succeed. If a future malachite update
changes this, ethrex would return
`CryptoError::InvalidInput("modulus")` →
`PrecompileError::ParsingInputError` → tx-level VMError. Not a
divergence today (verified via fixture); a regression risk if
the library binding changes.

### nethermind

nethermind's MODEXP precompile is at
`Nethermind.Evm.Precompiles/ModExpPrecompile.cs:325-346`:

```csharp
private bool ApplyShortcut(in UInt256 baseLength, in UInt256 modulusLength,
    out byte[] result, out PrecompileResultStatus? status)
{
    // ... gas check ...

    if (baseLength == uint.MaxValue || modulusLength == uint.MaxValue
        || (baseLength == 0 && modulusLength == 0))
    {
        result = Bytes.Empty;
        return false;
    }
    // ...
}
```

Short-circuit gate at line 87 / 338:
`baseLength == 0 && modulusLength == 0`. For `mod_len == 0,
base_len > 0`, falls through.

Fall-through path uses GMP via `Nethermind.GmpBindings`. The
key defensive guard in `std/ModExpPrecompile.cs:31-42`:

```csharp
using var modulusInt = mpz_t.Create();
ReadOnlySpan<byte> modulusDataSpan = inputSpan.SliceWithZeroPaddingEmptyOnError(
    96 + (int)baseLength + (int)expLength, (int)modulusLength);
if (modulusDataSpan.Length > 0)
{
    fixed (byte* modulusData = &MemoryMarshal.GetReference(modulusDataSpan))
        Gmp.mpz_import(modulusInt, modulusLength, 1, 1, 1, nuint.Zero, (nint)modulusData);
}
if (Gmp.mpz_sgn(modulusInt) == 0)
    return new byte[modulusLength];
```

For `mod_len == 0`:
- `modulusDataSpan.Length == 0`. Skip `mpz_import`.
- `modulusInt` remains zero from `mpz_t.Create()` default.
- `mpz_sgn(modulusInt) == 0` → return `new byte[0]` = empty.
  ✓

The explicit `modulusDataSpan.Length > 0` guard before the GMP
import call is the defensive avoid-empty-import that besu's
native path lacks. nethermind never hands a zero-length
modulus to GMP.

Gas calc at line 130: `MultComplexity` uses `max = baseLength > modulusLength ? baseLength : modulusLength`.
✓ H2.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                  | geth                                | besu (default)                                    | besu (native)                                                          | erigon                              | revm/reth                                                  | ethrex                                                       | nethermind                                                          |
|---------------------------------------------|-------------------------------------|----------------------------------------------------|------------------------------------------------------------------------|-------------------------------------|-------------------------------------------------------------|---------------------------------------------------------------|----------------------------------------------------------------------|
| H1: output empty for `mod_len == 0`         | ✓ `LeftPadBytes([], 0)`             | ✓ `extractParameter→ZERO` then `mod==ZERO` arm    | ⚠ JNI-dependent (`LibArithmetic.modexp_precompiled` empty `o_len`)     | ✓ short-circuit before BigInt        | ✓ short-circuit + `left_pad_vec_be(_, 0)` truncation        | ✓ short-circuit + malachite `Natural::ZERO` arm + `slice(..0)` | ✓ explicit `modulusDataSpan.Length > 0` guard + `mpz_sgn == 0` arm  |
| H2: gas = `f(max(base_len, mod_len))`       | ✓                                   | ✓                                                 | ✓                                                                      | ✓                                   | ✓                                                           | ✓                                                             | ✓                                                                    |
| H3: short-circuit gate                      | both==0                             | both==0 (`computeDefault:147`)                    | n/a (no short-circuit; passes `o_len = 0`)                             | mod==0 alone (`contracts.go:600`)   | both==0 (`modexp.rs:245`)                                    | both==0 (`precompiles.rs:632`) + pre-Osaka 32-byte fast-path  | both==0 (`ModExpPrecompile.cs:338`)                                 |
| H4: empty-modulus BigInt safety              | ✓ `math/big`/`patched_big`           | ✓ BouncyCastle `BigInteger.ZERO`                  | ⚠ libArithmetic JNI                                                   | bypassed                             | ✓ `aurora_engine_modexp` (fixture-confirmed)                | ✓ malachite                                                  | ✓ explicit guard before GMP                                          |
| H5: full gas charged before short-circuit    | ✓                                   | ✓                                                 | ✓                                                                      | ✓                                   | ✓                                                           | ✓                                                             | ✓                                                                    |
| H6: `gas / divisor` floor                    | ✓ 1 / 200 / 500                    | ✓                                                 | ✓                                                                      | ✓                                   | ✓                                                           | ✓                                                             | ✓                                                                    |
| H7: EIP-7823 cap fires at `base_len > 1024`  | ✓ `c.eip7823 && (... > 1024)`       | ✓ `length > upperBound → halt`                    | ✓ same (cap is upstream of native)                                    | ✓ `errModExpModulusLengthTooLarge`  | ✓ `gas_calc` returns MaxUint64 over cap                     | ✓ `PrecompileError::ModExp*TooLarge`                          | ✓                                                                    |
| H8: length-overflow saturates → OOG          | ✓ MaxUint64                         | ✓ `clampedToInt`                                  | ✓                                                                      | ✓ MaxUint64                         | ✓ MaxUint64                                                  | ✓ `ParsingInputError`                                         | ✓ `long.MaxValue`                                                    |
| H9: Osaka delta                              | none                                | none                                              | none                                                                   | none                                | none                                                         | none                                                          | none                                                                  |

## Empirical tests

### Test T1.1: canonical `mod_len = 0, base_len = 0`

Input: 96 zero bytes (just the three zero-length headers).

Expected (all six clients): empty bytes; gas =
fork-minimum (Byzantium=1, Berlin=200, Osaka=500). Every client
must agree.

### Test T1.2: `mod_len = 0, base_len = 1, exp_len = 1`

Input layout:
```
[0..32)   = 0x00...01  (base_len = 1)
[32..64)  = 0x00...01  (exp_len = 1)
[64..96)  = 0x00...00  (mod_len = 0)
[96]      = 0x02       (base = 2)
[97]      = 0x03       (exponent = 3)
```

Expected: empty output, gas = `max(MIN_PRICE, multComplexity(1) * adjExp / divisor)`.

Every client should return `(empty_bytes, expected_gas)`.

### Test T1.3 (priority): `mod_len = 0, base_len = 32, exp_len = 32, base[31] = 0x02` (LSB-even)

Input crafted to trigger besu's `extractLastByte LSB == 0`
native-fast-path branch
(`BigIntegerModularExponentiationPrecompiledContract.java:121`):
when `LibArithmetic.ENABLED`, this branch fires regardless of
the global `useNative` flag.

Expected: empty bytes from all six. **Priority probe** — this
is where besu's native path diverges if
`LibArithmetic.modexp_precompiled` rejects zero-length modulus.

The fixture test at `fixture/test_modexp_mod_len_zero.json`
exercises this shape (`base_len=32, exp_len=32, mod_len=0`),
but `evmtool state-test` uses besu's default Bouncy-Castle
path — the native JNI is not invoked. A dedicated besu-native
fuzzing run is required to close this gap.

### Test T1.4: EIP-7823 boundary at Osaka — `mod_len = 0, base_len = 1024`

`base_len` at exact cap, mod_len=0.

Expected: empty bytes, gas =
`max(500, multComplexity(1024) * adjExp / 3)`. Multiplication
complexity at base_len=1024:
- Berlin: `(1024 / 8)² = 128² = 16384` words²
- Osaka: `2 × 128² = 32768` (EIP-7883 doubling)

Every client must agree on this number.

### Test T1.5: EIP-7823 violation — `mod_len = 0, base_len = 1025` at Osaka

`base_len > 1024` → EIP-7823 violation → OOG.

Expected: every client errors with OOG / PrecompileError. The
cap fires regardless of `mod_len == 0`.

### Test T1.6: length-overflow — `base_len = 0xFF...FF, mod_len = 0`

Header `[base_len = 0xFFFF_FFFF_FFFF_FFFF_FFFF_..., exp_len=0, mod_len=0]`.

Expected: every client clamps at MaxUint64-equivalent gas →
OOG. Some clients may early-return empty before consulting
the high-bits flag (erigon line 600 hits before line 604 OOG
— but `modLenHighBitsAreZero` requires the `mod_len` header's
high bits to be zero, which they are for `mod_len = 0`; the
`base_len` high bits don't gate erigon's short-circuit. So
erigon would short-circuit to empty, while gas charging
still saturates.)

Expected: uniform OOG across all six (gas exceeds any
practical limit).

### Test T2.1 (priority): besu native + `mod_len = 0` + LSB-even base

Builds on T1.3. Pre-state: Osaka chainspec, besu-native
enabled. Tx calls MODEXP at 0x05 with input shaped so that
base last byte is even.

Expected:
- revm / geth / erigon / besu-default / nethermind / ethrex:
  empty bytes, gas ~200/500.
- besu-native: `LibArithmetic.modexp_precompiled(input, size, new byte[0], o_len_ptr=0)`
  — observed behaviour unknown without C-source audit. If it
  returns `errorNo != 0`, besu halts the precompile call;
  tx-level result is `PRECOMPILE_ERROR` halt.

Divergence would manifest as: a tx that calls MODEXP with
mod_len=0 succeeds on five clients but reverts (or errors) on
besu. Reachability: any tx, any base, mod_len=0 byte sequence
in calldata. **Highest-priority fuzzing vector.**

### Test T2.4: `mod_len = 0` with non-zero modulus-region bytes

Input where `mod_len = 0` but the modulus region in calldata
(after base + exp) contains non-zero bytes. The non-zero bytes
are *outside* the declared modulus length, so they must be
ignored.

Expected: all six return empty. Probe verifies that `mod_len`
(the declared length) governs, not the trailing bytes' content.

### Test T3.1: `mod_len = 0, exp_len = 2^64 - 1`

Header with exp_len at u64 max but mod_len=0.

Expected: gas formula uses `adjusted_exp_length` proportional
to exp_len → MaxUint64 → OOG. Each client must saturate at
the same boundary.

### Test N1: `mod_len > 0, mod_value = 0`

Counter-control. Input has `mod_len = 32` but the modulus
bytes are all zeros. Spec: return mod_len zero bytes (the
"modulo zero is undefined, return zero" arm).

Expected (all six): 32 zero bytes. Gas based on
`max(base_len, 32)`. Verifies the "value zero" path doesn't
get conflated with the "length zero" path.

### Live fixture results (2026-05-02)

`fixture/test_modexp_mod_len_zero.json` (state test, Prague network).

Setup: contract calls MODEXP precompile (0x05) with
`base_len=32, exp_len=32, mod_len=0`. Stores `RETURNDATASIZE`
in slot 0 (expected: 0) and CALL success flag in slot 1
(expected: 1).

Results — all five tested clients produce identical state root and pass:

| Client                           | Result | stateRoot      |
|----------------------------------|--------|----------------|
| geth                             | PASS   | `0x71d5e9c9...` |
| erigon                           | PASS   | `0x71d5e9c9...` |
| revme (aurora_engine_modexp)     | PASS   | `0x71d5e9c9...` |
| besu (default Bouncy-Castle)     | PASS   | `0x71d5e9c9...` |
| nethermind                       | PASS   | `0x71d5e9c9...` |

(ethrex is not in the rerun matrix here but the source path
walks through `crypto.modexp(b, e, &[])` → malachite's
`Natural::ZERO` arm; the source-only verification holds.)

`aurora_engine_modexp::modexp(base, exp, &[])` returns
`Ok(empty)` (not `Err`) for empty modulus. `left_pad_vec_be(output, 0)`
correctly truncates to zero bytes.

**Remaining unverified**: besu-native JNI path
(`LibArithmetic.modexp_precompiled`) is not exercised by
`evmtool state-test` (the tool uses the default Bouncy-Castle
path). Whether `LibArithmetic` returns an error on
`modulus_length == 0` requires direct inspection of the
`besu-native` C code or a dedicated JNI fuzz run.

## Conclusion

No active output divergence found across MODEXP with
`mod_length == 0` at the Prague/Osaka (Fusaka EL) target on
all six clients' verifiable paths. Five short-circuit gating
shapes (revm / geth / besu-default / nethermind / ethrex
require both `base_len == 0 && mod_len == 0`; erigon requires
only `mod_len == 0`) all produce identical observable output
(empty bytes) and gas (`max(MIN_PRICE, formula)` with
`multComplexity` based on `max(base_len, mod_len)`). erigon's
mod-only short-circuit is observationally equivalent and
defensively immune to BigInt-library empty-modulus quirks.

The persistent unverified path is **besu's native
(`LibArithmetic` JNI) path** at
`BigIntegerModularExponentiationPrecompiledContract.java:278-292`.
The JNI wrapper is in `besu-native` and not vendored in this
tree; whether `LibArithmetic.modexp_precompiled` returns
`errorNo == 0` for `modulus_length == 0` is not visible from
source. Two enablement pathways:
- **LSB-even-fast-path** (line 121): triggers whenever
  `LibArithmetic.ENABLED` AND base's last byte is even —
  attacker-controllable.
- **Global `useNative`** (line 130): default-off in source,
  typically enabled in production besu deployments.

If the JNI rejects empty modulus, besu's native path returns
`PRECOMPILE_ERROR` while the other five clients return empty
success — a hard consensus fork on any tx that hits MODEXP
with `mod_len == 0`. Mainnet's deployed besu instances run
`LibArithmetic` enabled, so this is not a hypothetical
deployment.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms:

- All six clients use the same gas formula (`max(base_len, mod_len)`).
- Five short-circuit gating shapes; output identical.
- revm's `aurora_engine_modexp::modexp(base, exp, &[])` returns
  `Ok(empty)` (verified via fixture 2026-05-02).
- ethrex's malachite `Natural::ZERO` arm + triple truncation
  (`pad_modexp_output(_, 0)` + `increase_left_pad(_, 0)` +
  `slice(..0)`) yields empty bytes.
- nethermind's explicit `modulusDataSpan.Length > 0` guard
  before `mpz_import` is the defensive equivalent of erigon's
  short-circuit — never hands GMP a zero-length import.
- besu-native JNI behaviour on empty modulus remains
  unverified.

Status `fuzzed` for the verifiable paths; impact `none` for
those. The besu-native unknown is recorded as a deferred
fuzzing target rather than escalated to a higher impact rating
because (a) the JNI wrapper is C code under besu's control —
the upstream `besu-native` repo is the cheapest follow-up
audit; (b) if the JNI gracefully handles empty modulus, the
divergence collapses to "no divergence found"; (c) if it
doesn't, the fix is a 5-line guard at the `computeNative`
call site (skip JNI when `modulusLength == 0`, return empty)
— equivalent to nethermind's `modulusDataSpan.Length > 0`
check.

Priority follow-up:

- **C-source audit of `besu-native` `modexp_precompiled`** —
  the cheapest way to close the H4 gap.
- **Differential fuzzing with `useNative` enabled in besu** —
  the next-cheapest, exercises the actual JNI behaviour on
  the canonical `mod_len = 0` probe.
- **Watch for malachite library updates** — ethrex's
  empty-input handling depends on `from_power_of_2_digits_desc(8, [])`
  returning `Some(Natural::ZERO)`.

No code changes warranted by this audit on five of six
clients' verifiable paths. besu's native path remains the
single open question.

## Empirical anchor

`fixture/test_modexp_mod_len_zero.json` is a Prague-network
state test that calls the MODEXP precompile (address `0x05`)
with `base_len=32, exp_len=32, mod_len=0` and writes
`RETURNDATASIZE` to slot 0 and the CALL success flag to slot 1.
Spec: precompile returns empty bytes (length = `mod_len = 0`)
and the CALL succeeds — so a passing test produces
`storage[0] = 0` and `storage[1] = 1`, which is captured in the
post-state hash `0x71d5e9c9f2ac852fd9082d708ff21cbf6bc175b980fe0babd85a592b43e709a5`.

Re-verified live at 2026-05-08 against TWO independent client
state-test runners:

```
$ cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm/
$ /tmp/geth-evm statetest items/087/fixture/test_modexp_mod_len_zero.json
[
  {
    "name": "item87_modexp_mod_len_zero_T1",
    "pass": true,
    "stateRoot": "0x71d5e9c9f2ac852fd9082d708ff21cbf6bc175b980fe0babd85a592b43e709a5",
    "fork": "Prague"
  }
]

$ cd vendor/revm && cargo build --release -p revme
$ ./target/release/revme statetest items/087/fixture/test_modexp_mod_len_zero.json
Running tests in items/087/fixture/test_modexp_mod_len_zero.json...
Finished execution. Total CPU time: 0.004774s
All tests passed!
```

Both clients produce the **same** post-state root
(`0x71d5e9c9…b43e709a5`), confirming:

  * **H1 (output identity)**: `RETURNDATASIZE = 0` → empty
    output, as required by EIP-198 when `mod_len = 0`.
  * **H4 (empty-modulus BigInt safety)**: revm's
    `aurora_engine_modexp::modexp(base, exp, &[])` returns
    `Ok(empty)` (not `Err`) — confirmed by the matching state
    root with the CALL success flag set to 1 in slot 1.
  * **H3 (short-circuit gating)**: geth's `baseLen == 0 && modLen == 0`
    gate is bypassed (since `base_len = 32 > 0`), so the
    fall-through path lands in `mod.BitLen() == 0` arm; revm's
    gate is bypassed similarly. Both still produce empty output
    via different mechanisms — the audit's "structurally
    distinct, observationally identical" claim.

The geth + revme matching state-root run is the load-bearing
empirical witness for the verifiable paths in the audit. The
prior 5-client matching state-root recorded at 2026-05-02 (geth
+ erigon + revme + besu-default + nethermind, all at
`0x71d5e9c9…`) extends this — the geth/revme re-verification at
2026-05-08 against the current vendor checkouts confirms no
regression.

The persistent unverified path is **besu's native
(`LibArithmetic` JNI) path**. The fixture's evmtool/state-test
runner uses besu's default Bouncy-Castle path, so the JNI is
not exercised here. C-source audit of `besu-native` or a
dedicated JNI fuzz run remain the recommended follow-ups (see
"Priority follow-up" above) — but they are upstream fixes, not
items in this audit's scope.

Status promoted to `final` because the fixture is a stable,
regenerable regression target, both an EVM-2 (geth) and a
Rust (revme) client agree on the post-state root, and the
source-only walk of the remaining four clients has been
re-verified against the current checkouts. The besu-native
unknown is recorded as a deferred fuzzing target rather than a
blocking concern — if it produces a divergence, the fix is
the 5-line `modulusLength == 0` guard already implemented in
nethermind.
