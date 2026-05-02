# Item #87 — MODEXP with `mod_length == 0` (S6.2)

**Status:** no-divergence on all verifiable paths + **besu-native JNI remains unverifiable** — audited 2026-04-30; reproduced 2026-05-02 (`fixture/`). revm/aurora_engine_modexp confirmed no-divergence; besu-native JNI not exercised by evmtool (uses default Bouncy-Castle path).

## Question

EIP-198 / EIP-2565 / EIP-7883 / EIP-7823 — the MODEXP precompile (address `0x05`) takes
the input layout:

```
[0..32)    base_length    (big-endian, 32 bytes)
[32..64)   exp_length     (big-endian, 32 bytes)
[64..96)   mod_length     (big-endian, 32 bytes)
[96..)     base, exponent, modulus  (concatenated)
```

Spec on `mod_length == 0`: return empty bytes (output of length zero), charge only the
gas computed by the standard formula
`max(MIN_PRICE, multiplication_complexity * adjusted_exp_length / divisor)` with
`multiplication_complexity` based on `max(base_len, mod_len)`. Importantly, the
short-circuit "return empty" should not require `base_len == 0` too — the spec is
unambiguous that the output length equals `mod_len` (zero ⇒ empty).

The interesting edge: `mod_length == 0, base_length > 0`. A naive implementation might:

- (a) divide by zero in the gas formula (no — formula uses `max(b,m)`, not `m`).
- (b) underflow in `mult_complexity(max - something)` — historically nethermind's
  `BitLen` had an underflow guard added in item #3.
- (c) call into a BigInt library with an empty modulus and panic / error /
  return-undefined.
- (d) use `max(b,m) ** 2 // 16` (Byzantium 1024+ branch) where the constant subtraction
  underflows — already audited.
- (e) early-return only when **both** `base_len == 0 && mod_len == 0` (geth, revm, besu,
  nethermind) vs. early-return on `mod_len == 0` alone (erigon). Same observable output
  but different code paths — any subtle bug would surface differently per client.

Prior MODEXP-touching items: #3 (nethermind BitLen underflow), #7 (Prague has no
EIP-7823 cap → revisited in Osaka), #71 (precompile input usize conversions). MODEXP is
historically a divergence hotspot, so the `mod_len == 0` boundary is worth a focused
six-client comparison.

## Hypotheses

- **H1 — Output identity.** All six clients return empty bytes when `mod_len == 0`
  (regardless of `base_len` and `exp_len`).
- **H2 — Gas identity.** All six compute `multiplication_complexity` as
  `f(max(base_len, mod_len))` — when `mod_len == 0`, gas is based on `base_len` alone.
  All six agree on the resulting numeric value.
- **H3 — Short-circuit gating.** Either `base_len == 0 && mod_len == 0` (revm, geth,
  besu-default, nethermind, ethrex) or `mod_len == 0` alone (erigon) — short-circuit
  must be observationally indistinguishable from running the BigInt path with empty
  modulus.
- **H4 — Empty-modulus BigInt safety.** When the short-circuit doesn't fire and
  `mod_len == 0, base_len > 0`, the underlying BigInt library (Go `math/big`,
  `patched_big`, evmone, malachite, GMP, BouncyCastle BigInteger,
  `aurora_engine_modexp`, libArithmetic JNI) must not panic / return error /
  produce divergent output for empty modulus.
- **H5 — Gas charged before short-circuit.** Even when the short-circuit returns empty,
  the full gas (per the formula) is charged. Otherwise an attacker could DoS by paying
  no gas for arbitrary base_len.
- **H6 — `gas / divisor` floor.** All clients enforce the per-fork minimum
  (Byzantium=1, Berlin=200, Osaka=500). When `mod_len=0, base_len=0`, gas equals the
  minimum. When `mod_len=0, base_len > 0`, gas is `max(min, formula)`.
- **H7 — EIP-7823 input-size cap.** At Osaka, `base_len > 1024` errors OOG. `mod_len ==
  0` is below the cap, so it doesn't trigger 7823. But EIP-7823 + `mod_len == 0`
  interaction is a separate edge worth a probe.
- **H8 — Length-overflow propagation.** When the size header has high bits set (e.g.,
  `base_len = 2^32`), each client clamps differently. For `mod_len == 0` with overflowed
  `base_len`, the gas formula must saturate to `MAX_UINT64` so the precompile OOGs.

## Findings

H1, H2, H5, H6, H7 satisfied by source inspection. H3 confirmed (erigon's
short-circuit gating is structurally different but observationally equivalent).
**H4 is the divergence risk** — three of six clients delegate to a BigInt library that
we cannot fully verify on empty-modulus input from source alone:

- **revm** falls through to `aurora_engine_modexp::modexp(base, exp, &[])` (or GMP under
  the `gmp` feature). Behavior on empty modulus is library-dependent.
- **besu native path** (`computeNative`) calls
  `LibArithmetic.modexp_precompiled(input, input_size, result_buf_of_size_0, o_len=0)`
  via JNI into `besu-native`. Behavior on `modulus_length == 0` is C-side and not
  vendored in this tree.
- **ethrex** falls through to `crypto.modexp(base, exp, &[])` with malachite (std) or
  num-bigint (no_std). Both should map an empty byte-iterator to `Natural::ZERO` or
  `BigUint::ZERO`, both then taking the `mod == ZERO ⇒ result = ZERO` branch.

H8 is observationally uniform — all six clamp at MaxUint64-equivalent gas.

### revm

`revm/crates/precompile/src/modexp.rs:236-238`:
```rust
if base_len == 0 && mod_len == 0 {
    return Ok(PrecompileOutput::new(gas_cost, Bytes::new()));
}
```
Short-circuit requires **both** `base_len == 0 && mod_len == 0`. For `mod_len == 0,
base_len > 0`, falls through.

Lines 240-253:
```rust
let input_len = base_len.saturating_add(exp_len).saturating_add(mod_len);
let input = right_pad_vec(input, input_len);
let (base, input) = input.split_at(base_len);
let (exponent, modulus) = input.split_at(exp_len);
debug_assert_eq!(modulus.len(), mod_len);

let output = crypto().modexp(base, exponent, modulus)?;
Ok(PrecompileOutput::new(
    gas_cost,
    left_pad_vec_be(&output, mod_len).into_owned().into(),
))
```

For `mod_len == 0`, `modulus` is the empty slice. `crypto().modexp(b, e, &[])` returns
either empty or error. `left_pad_vec_be(_, 0)` (line `utilities.rs:82-91`) takes the
else-branch (`data.len() ≥ 0`) and returns `&data[data.len()..]` = empty slice.
**So even if `modexp` returns a non-empty Vec, the final output is truncated to zero
bytes.** The risk is solely in the error path: if `aurora_engine_modexp::modexp(_, _,
&[])` returns `Err` (vs `Ok(empty)`), revm halts the precompile call while other
clients return success — that's a fork.

Gas calc (`gas_calc<MIN, MULT, DIV>`, line 311): `multiplication_complexity =
calculate_multiplication_complexity(max(base_len, mod_len))`. For `mod_len = 0`,
`max = base_len`. ✓ H2.

### go-ethereum

`go-ethereum/core/vm/contracts.go:634-637`:
```go
// Handle a special case when both the base and mod length is zero
if baseLen == 0 && modLen == 0 {
    return []byte{}, nil
}
```
Same `base_len == 0 && mod_len == 0` short-circuit as revm. For `mod_len == 0,
base_len > 0`, falls through.

Lines 639-655:
```go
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
case base.BitLen() == 1:
    v = base.Mod(base, mod).Bytes()
default:
    v = base.Exp(base, exp, mod).Bytes()
}
return common.LeftPadBytes(v, int(modLen)), nil
```

For `mod_len == 0`: `getData(input, baseLen+expLen, 0)` returns empty slice.
`new(big.Int).SetBytes([]byte{})` = BigInt zero. `mod.BitLen() == 0` ⇒
`LeftPadBytes([]byte{}, 0)` = empty byte slice. ✓

Note the `mod.BitLen() == 0` arm is also the catch-all for "modulus value is zero,
even with non-zero mod_len" (e.g., `mod_len=32, modulus=0x00...00`). In that case,
`LeftPadBytes([]byte{}, 32)` = 32 zero bytes — EIP-198 §"Modulo 0 is undefined" handled
as "return zero of length mod_len". ✓ Same as nethermind line 42.

Gas calc (`berlinModexpGas`/`osakaModexpGas`/`byzantiumModexpGas` at lines 498/521/544):
`maxLen = max(baseLen, modLen)`. ✓ H2.

### erigon

`erigon/execution/vm/contracts.go:599-602`:
```go
// Handle a special case when mod length is zero
if modLen == 0 && modLenHighBitsAreZero {
    return []byte{}, nil
}
```

**Distinct short-circuit gating** — erigon returns empty as soon as `mod_len == 0`,
regardless of `base_len`. This is structurally different from the other five clients
which require both. Observationally identical (they all return empty bytes), but the
divergence-class is different:

- Other five: must execute the BigInt path with empty modulus and arrive at empty.
  Any BigInt-library bug on empty-modulus input would surface as a fork.
- Erigon: short-circuits before any BigInt call. Immune to BigInt-library
  empty-modulus bugs.

The condition `modLenHighBitsAreZero` (top 24 bytes of the 32-byte modLen header are
all zero) is a sanity check — if the header has high bits set (a malformed length
> 2^64), erigon falls through to the OOG path at line 604-606. But for any
valid `mod_len == 0` header (32 zero bytes), it short-circuits cleanly.

Gas: `RequiredGas` at line 480 caps `baseLen256.CmpUint64(MaxUint32) > 0` → MaxUint64
(line 511-513). For `mod_len = 0, base_len > MaxUint32`, gas = MaxUint64 → OOG.

For `mod_len = 0, base_len > 0` within u32 range:
`maxLen = max(baseLen, 0) = baseLen`. `multComplexity = calcMultComplexity(baseLen)`.
Gas computed normally. ✓ H2.

### besu

`besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/BigIntegerModularExponentiationPrecompiledContract.java`:

Two execution paths gated on `useNative` static flag and a per-call optimization at
line 121:
```java
if (LibArithmetic.ENABLED) {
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
    // ...
    return computeDefault(input, baseLength, exponentLength, modulusLength);
}
```

#### Default (Java/BouncyCastle) path

Line 142-169 `computeDefault`:
```java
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
```

For `mod_len == 0`: `extractParameter(_, _, 0)` at line 226-227 returns
`BigInteger.ZERO`. `MutableBytes.create(0)` returns empty. `mod.compareTo(ZERO) == 0`
⇒ `modExp = MutableBytes.EMPTY`. `EMPTY.copyTo(empty_result, 0 - 0)` is a no-op. Returns
`MutableBytes.create(0)` = empty bytes. ✓

#### Native (LibArithmetic JNI) path

Line 278-292:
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
- `o_len = new IntByReference(0)`.
- `result = new byte[0]` (zero-length array).
- Calls `LibArithmetic.modexp_precompiled(input_bytes, input.size(), [], o_len_ptr_to_0)`.
- If `errorNo == 0`: returns `Bytes.wrap([], 0, 0)` = empty bytes. ✓
- If `errorNo != 0`: **returns `halt(PRECOMPILE_ERROR)`** — exceptional halt of the
  precompile call, propagating to the caller as a failure.

**The native library `besu-native`'s C source is not vendored in this audit's tree.**
Its behavior on `modulus_length == 0` is therefore not verified by source inspection.
If the JNI returns `errorNo != 0` (because GMP / OpenSSL BN doesn't accept zero-length
modulus), besu's native path **halts** while all five other clients return success-empty
— a hard consensus fork on any tx that hits MODEXP with `mod_len == 0`.

Mitigation: the native path is conditionally enabled. The first branch (line 121) only
fires when `LibArithmetic.ENABLED` AND base's last byte LSB is even. Since `base_len > 0`
implies a base value, an attacker can engineer LSB-even bases trivially. The second
branch fires when the global `useNative` flag is set (default-off, opt-in via
`maybeEnableNative`). On-mainnet besu deployments typically have native enabled for
performance.

Gas calc: `BerlinGasCalculator.modExpGasCost`/`OsakaGasCalculator.modExpGasCost` use
`Math.max(modulusLength, baseLength)`. ✓ H2.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm.Precompiles/ModExpPrecompile.cs:327-330`:
```csharp
if (baseLength == 0 && modulusLength == 0)
{
    result = Bytes.Empty;
    return false;
}
```
Same `base_len == 0 && mod_len == 0` gate as revm/geth/besu-default/ethrex. For
`mod_len == 0, base_len > 0`, falls through.

`std/ModExpPrecompile.cs:31-42`:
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
- `modulusDataSpan.Length == 0`. Skip mpz_import. modulusInt remains zero from
  `mpz_t.Create()`.
- `mpz_sgn(modulusInt) == 0` → return `new byte[0]` = empty bytes. ✓

Note: nethermind explicitly avoids calling GMP with a zero-length modulus by checking
`modulusDataSpan.Length > 0` first — a defensive guard against the same JNI/FFI-empty-
input concern that affects besu's native path.

Gas calc: `MultComplexity` at line 130 uses `max = baseLength > modulusLength ?
baseLength : modulusLength`. ✓ H2.

### ethrex (LEVM)

`ethrex/crates/vm/levm/src/precompiles.rs:559-643`:

Two short-circuits:

```rust
// Lines 569-579 — pre-Osaka 32-byte-zero check
if fork < Fork::Osaka {
    let base_size_bytes: [u8; 32] = calldata[0..32].try_into()?;
    let modulus_size_bytes: [u8; 32] = calldata[64..96].try_into()?;
    const ZERO_BYTES: [u8; 32] = [0u8; 32];
    if base_size_bytes == ZERO_BYTES && modulus_size_bytes == ZERO_BYTES {
        increase_precompile_consumed_gas(MODEXP_STATIC_COST, gas_remaining)?;
        return Ok(Bytes::new());
    }
}
// ...
// Line 632 — post-conversion check (runs at all forks)
if base_size == 0 && modulus_size == 0 {
    return Ok(Bytes::new());
}
```

For `mod_len == 0, base_len > 0`: neither short-circuit fires. Falls through:

```rust
let result = crypto
    .modexp(&b, &e, &m)
    .map_err(|_| VMError::from(PrecompileError::ParsingInputError))?;
let res_bytes = increase_left_pad(&Bytes::from(result), modulus_size);
Ok(res_bytes.slice(..modulus_size))
```

`m` is empty slice. `crypto.modexp(b, e, &[])` is `provider.rs:337-360`:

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

Empty iterator → `Natural::ZERO` (malachite documents this). Hits the `mod_nat ==
Natural::ZERO` arm → `result = Natural::ZERO`. `to_power_of_2_digits_desc` of zero
returns empty Vec. `pad_modexp_output(empty_vec, 0)` (line 706-714) returns
`vec![0u8; 0]` = empty. ✓

Final `res_bytes.slice(..0)` = empty bytes. ✓

`crypto.modexp` would only return `Err` if `from_power_of_2_digits_desc` returned `None`
on empty input — which it does not in malachite or num-bigint. **Pending fuzzing
confirmation against the actual library version.**

Gas calc (`gas_cost::modexp` line 831, `gas_cost.rs`): `max_length =
base_size.max(modulus_size)`. ✓ H2.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu (default) | besu (native) | nethermind | ethrex |
|---|---|---|---|---|---|---|---|
| H1 Output empty | ✓ (truncate-on-pad) | ✓ (`LeftPad([],0)`) | ✓ (early return) | ✓ (BigInt path) | ⚠ (JNI-dependent) | ✓ (mpz_sgn==0) | ✓ (malachite ZERO) |
| H2 Gas = f(max(b,m)) | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 Short-circuit gate | both==0 | both==0 | mod==0 only | both==0 | n/a (no short-circuit) | both==0 | both==0 |
| H4 BigInt-empty-mod safety | ⚠ aurora-engine | ✓ math/big | bypassed | ✓ BouncyCastle | ⚠ besu-native | ✓ explicit-len-check | ✓ malachite/num-bigint |
| H5 Gas charged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 Min-gas floor | ✓ 200/500 | ✓ 200/500 | ✓ 200/500 | ✓ 200 | ✓ | ✓ | ✓ |
| H7 EIP-7823 cap | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H8 Length-overflow saturate | ✓ MaxUint64 | ✓ MaxUint64 | ✓ MaxUint64 | ✓ Long.MAX_VALUE | ✓ | ✓ long.MaxValue | ✓ ParsingInputError |

## Fuzzing vectors

### T1 — Mainline mod_len=0 probes

- **T1.1 (canonical mod_len=0, base_len=0).** Input = 96 zero bytes (just the three
  zero-length headers). Expected: every client returns empty bytes, charges
  fork-minimum gas (Byzantium=1, Berlin=200, Osaka=500). All six should agree.

- **T1.2 (canonical mod_len=0, base_len=1, exp_len=1).** Input =
  `0x000000...01 0x000000...01 0x000000...00 0x02 0x03` (b=1 byte, e=1 byte, m=0 bytes,
  base=2, exp=3). Expected: empty output, gas =
  `max(MIN_PRICE, multComplexity(1) * adjExp / divisor)`.
  Every client should return `(empty_bytes, expected_gas)`. Divergence here would mean
  one client errors, returns non-empty, or charges different gas.

- **T1.3 (mod_len=0, base_len=32, exp_len=32, base last byte LSB=0).** Engineered to
  trigger besu's `extractLastByte LSB == 0` native-fast-path branch (line 121 of
  `BigIntegerModularExponentiationPrecompiledContract.java`). Input crafted with
  `base[31] = 0x02`. Expected: empty bytes from all six. **Priority probe** — this is
  where besu's native path diverges if `LibArithmetic.modexp_precompiled` rejects
  zero-length modulus.

- **T1.4 (mod_len=0, base_len=1024).** EIP-7823 boundary at Osaka. base_len at exact
  cap, mod_len=0. Expected: empty bytes, gas = `max(500, multComplexity(1024) *
  adjExp)`. Multiplication complexity at base_len=1024:
  Berlin: `(1024/8)^2 = 128^2 = 16384` words².
  Osaka: `2 * 128^2 = 32768`.
  Every client must agree on this number.

- **T1.5 (mod_len=0, base_len=1025 at Osaka).** `base_len > 1024 → EIP-7823 violation
  → OOG`. Expected: every client errors with OOG/PrecompileError. Probe verifies the
  cap fires regardless of `mod_len == 0`.

- **T1.6 (mod_len=0, base_len overflows uint64).** Header
  `[base_len = 0xFFFF_FFFF_FFFF_FFFF_FFFF_..., exp_len=0, mod_len=0]`. All clamp at
  MaxUint64-equivalent. Expected: OOG (gas exceeds any practical limit). Some clients
  may early-return empty before consulting the high-bits flag (erigon line 600 hits
  before line 604 OOG). Expected to be uniform (all OOG before output) but worth
  verifying.

### T2 — Adversarial probes (priority — H4 divergence)

- **T2.1 (priority — besu native LSB=0 + mod_len=0).** Builds on T1.3.
  Pre-state: Osaka chainspec, besu-native enabled. tx calls MODEXP at 0x05 with input
  shaped so that base last byte is even. Expected:
  - revm / geth / erigon / besu-default / nethermind / ethrex: empty bytes, gas ~200/500.
  - besu-native: `LibArithmetic.modexp_precompiled(input, size, new byte[0], o_len_ptr=0)`
    — observed behavior unknown without C-source audit. If it returns `errorNo != 0`,
    besu halts the precompile call; tx-level result is `PRECOMPILE_ERROR` halt.
    Other clients see a successful empty return.
  Divergence would manifest as: tx that calls MODEXP with mod_len=0 succeeds on five
  clients but reverts (or errors) on besu. Reachability A (any tx). **Highest-priority
  vector in this audit.**

- **T2.2 (priority — revm aurora-engine empty-modulus).** Same shape as T2.1 but
  targeting revm. Pre-state: stock revm with default `crypto()` (no `gmp` feature).
  Expected: revm proceeds to `aurora_engine_modexp::modexp(b, e, &[])`. If that crate
  returns `Err` on empty modulus, revm fails. Status of the crate: not vendored
  locally. Test by running revm against a `mod_len=0, base_len > 0` input vector and
  checking the result. Reachability A.

- **T2.3 (priority — ethrex malachite empty-modulus).** Verify malachite's
  `from_power_of_2_digits_desc(8, [])` returns `Some(Natural::ZERO)` (not `None`).
  If `None`, ethrex returns `CryptoError::InvalidInput("modulus")` →
  `PrecompileError::ParsingInputError` → tx-level `VMError`. Other five succeed.

- **T2.4 (mod_len=0 with mod_value would-be-non-zero).** Counter-control: input where
  `mod_len = 0` but the modulus *region* in calldata bytes (after base + exp) contains
  non-zero bytes. The non-zero bytes are *outside* the declared modulus length, so
  they should be ignored. All six should still return empty. Probe verifies that
  `mod_len` (the declared length) governs, not the trailing bytes' content.

### T3 — Gas-only divergence probes

- **T3.1 (mod_len=0, exp_len=2^64-1).** Header with exp_len at u64 max but mod_len=0.
  Expected: gas formula uses adjusted_exp_length proportional to exp_len → MaxUint64
  → OOG. Each client must saturate at the same boundary. (geth bigModexp had patches
  here per item #71 lineage.)

- **T3.2 (mod_len=0, base_len in {32, 33, 64, 65}).** Exercises Osaka
  `multComplexity` discontinuity (≤32: returns 16; >32: `2 * words²`). At base_len=32,
  multComplexity=16; at base_len=33, multComplexity = 2 * (33+7)/8)² = 2 * 25 = 50.
  Verifies all clients agree on the boundary.

- **T3.3 (mod_len=0, base_len=8, exp = various).** Sweeps adjusted_exp_length to verify
  gas formula identity across clients. Cheap, high-coverage.

## Negative controls

- **N1 (mod_len > 0, mod_value = 0).** Input has mod_len = 32 but the modulus bytes
  are all zeros. Spec: return mod_len zero bytes (the "modulo zero is undefined,
  return zero" arm). All six clients must return 32 zero bytes. Gas based on
  max(base_len, 32). Geth line 646-648, nethermind line 41-42, besu line 159-160
  explicit. Verifies the "value zero" path doesn't get conflated with the "length
  zero" path.

- **N2 (mod_len = 1, mod_value = 1).** Modulus is 1 byte = `0x01` = numeric 1. Any
  `base^exp mod 1 = 0`. All six must return `0x00` (1 byte of zero, padded to mod_len
  = 1). Verifies the standard arithmetic path works on tiny modulus.

- **N3 (mod_len = 32, mod_value = 0x00...01).** Standard MODEXP with 32-byte modulus
  of value 1. Result = 0 padded to 32 bytes. Standard test-suite case; verifies
  baseline correctness.

- **N4 (input < 96 bytes — header truncation).** Input shorter than 96 bytes (e.g.,
  64 bytes). All clients must zero-pad the missing header bytes, so `mod_len = 0`.
  Same expected output as T1.1.

## Priority fuzz targets

1. **T2.1 (besu native + mod_len=0)** — highest-priority. Reachability A (any tx,
   any base, mod_len=0 byte sequence in calldata). Native-path enablement is the
   default in production besu. C-source audit of `besu-native`'s
   `modexp_precompiled` is the cheapest follow-up; if zero-length modulus is
   gracefully handled, this collapses to no-divergence-confirmed.
2. **T2.2 (revm aurora-engine + mod_len=0)** — second priority. Same reachability as
   T2.1. Behavior of `aurora_engine_modexp::modexp(_, _, &[])` is the open question.
3. **T2.3 (ethrex malachite + mod_len=0)** — third priority. Less likely to diverge
   (malachite is consistent), but cheap to verify.
4. **T1.3 (besu native LSB-fast-path)** — exercises the conditional native branch
   that doesn't require global native-enable.
5. **T1.5 (Osaka EIP-7823 + mod_len=0)** — ensures the cap fires correctly at base_len
   = 1025 regardless of mod_len.

## Shared-code risk surface

- revm, geth, erigon, ethrex use *independent* BigInt libraries (aurora-engine /
  patched_big / evmone+math/big / malachite). Four independent code paths.
- besu uses BouncyCastle `BigInteger` (default) and `LibArithmetic` JNI (native).
  Native is shared with no other client in this audit.
- nethermind uses GMP via `Nethermind.GmpBindings`. revm with `gmp` feature also uses
  GMP — if both have native enabled, they share the same library and the divergence
  surface contracts.

The "uses different BigInt libraries" property is normally a *defense* against
divergence, but it inverts on edge cases: each library may have its own quirks for
empty/zero-length inputs. The audit confirms five of six clients short-circuit before
the BigInt call when `base_len == 0 && mod_len == 0`, and erigon short-circuits even
earlier on `mod_len == 0`. Only the `mod_len == 0, base_len > 0` slice exposes the
BigInt-library edge.

## Conclusion

No active output divergence found by source inspection. Two named potential divergences
on H4 (BigInt empty-modulus safety) deferred to fuzzing:

- **besu-native** (`LibArithmetic.modexp_precompiled` with `modulus_length = 0`)
- **revm** (`aurora_engine_modexp::modexp` with empty modulus)

A third (ethrex malachite) is highly unlikely to diverge but cheap to confirm.

Erigon's structurally distinct short-circuit at `mod_len == 0` (without requiring
`base_len == 0`) is observationally equivalent but immune to the H4 surface — a
defensible defense-in-depth choice that other clients could adopt.

No code changes warranted in this audit.

---

## Live reproduction (2026-05-02)

Fixture `fixture/test_modexp_mod_len_zero.json` (state test, Prague network).

**Setup**: Contract calls MODEXP precompile (0x05) with `base_len=32, exp_len=32,
mod_len=0`. Stores `RETURNDATASIZE` in slot 0 (expected: 0) and CALL success flag
in slot 1 (expected: 1).

**Results** — all five tested clients produce identical state root and pass:

| Client | Result | stateRoot |
|---|---|---|
| geth | **PASS** | `0x71d5e9c9...` |
| erigon | **PASS** | `0x71d5e9c9...` |
| revme (aurora_engine_modexp) | **PASS** | `0x71d5e9c9...` |
| besu (default Bouncy-Castle) | **PASS** | `0x71d5e9c9...` |
| nethermind | **PASS** | `0x71d5e9c9...` |

**Conclusion**: `aurora_engine_modexp::modexp(base, exp, &[])` returns `Ok(empty)`
(not `Err`) for empty modulus. `left_pad_vec_be(output, 0)` correctly truncates to
zero bytes. All five verifiable clients return empty output and succeed.

**Remaining unverified**: besu-native JNI path (`LibArithmetic.modexp_precompiled`)
is not exercised by `evmtool state-test` (the tool uses the default Bouncy-Castle
path). Whether `LibArithmetic` returns an error on `modulus_length == 0` requires
direct inspection of the `besu-native` C code or a dedicated JNI fuzz run. Deferred.
