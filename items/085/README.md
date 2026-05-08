---
status: final
impact: none
last_update: 2026-05-08
builds_on: [33]
eips: [EIP-2]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 85: ECRECOVER 127-byte input padding and v-byte validation at Prague/Osaka

## Summary

Six-client audit of the ECRECOVER precompile (address `0x01`)
input-padding and v-byte validation paths under
shorter-than-128-byte calldata at the Prague/Osaka (Fusaka EL)
target. Spec: ECRECOVER takes a 128-byte input layout
`[msg(32) | pad(31) | v(1) | r(32) | s(32)]`. Inputs shorter
than 128 bytes must be **right-padded with zeros** to 128
bytes; inputs longer than 128 bytes are truncated (only the
first 128 bytes matter). The 127-byte case is the canonical
adversarial probe: the last byte of `s` becomes `0` after
padding, silently changing the signature. Every client must
arrive at the same padded byte sequence.

Six structurally distinct padding primitives, all
observationally equivalent:

| Client      | Primitive                                                              | Backing memory                            |
|-------------|------------------------------------------------------------------------|-------------------------------------------|
| revm/reth   | `right_pad::<128>(input)` returning `Cow<[u8; 128]>`                   | `[0u8; 128]` + `copy_from_slice`          |
| geth        | `common.RightPadBytes(input, 128)`                                     | `make([]byte, 128)` + `copy`              |
| erigon      | `common.RightPadBytes(input, 128)` (forked helper, byte-identical)     | `make([]byte, 128)` + `copy`              |
| besu        | `Bytes.wrap(input, MutableBytes.create(128 - size))` concatenation     | tuweni `Bytes` + `MutableBytes`           |
| nethermind  | `stackalloc byte[128]` + `Span.CopyTo`                                 | CLR-zeroed stack buffer                   |
| ethrex      | `fill_with_zeros(calldata, 128)` via `Vec::resize(128, 0)`             | heap `Vec<u8>`                            |

All six right-pad with zero bytes, pad to exactly 128 bytes,
and ignore trailing bytes for `len > 128`. v-byte validation
is uniformly strict (`v ∈ {27, 28}` after the `[32..63)` zero
check) across five of six clients. besu's *default* (Bouncy
Castle) path is equivalent — rejects via `SECPSignature.create`
throwing `IllegalArgumentException` on `recId ∉ {0, 1}`. besu's
*native* (libsecp256k1 JNI) path at
`ECRECPrecompiledContract.java:150-166` does NOT have an
explicit `recId ∈ {0, 1}` guard before the JNI call — the v-byte
validation depends on `LibSecp256k1JNI.ecrecover`'s rejection
behaviour for `recId = 2 || 3`, which is not visible from the
besu repo. This is the same finding as the prior audit and
remains flagged as an out-of-band fuzzing target rather than a
padding-related concern.

Status `source-code-reviewed`, impact `none` for the padding
surface. Osaka introduces no change.

## Question

For the ECRECOVER precompile at the Fusaka EL fork target, do
all six clients agree on:

  1. Inputs `< 128` bytes are right-padded with zero bytes to
     exactly 128 bytes (NOT left-padded, NOT padded to a
     different length, NOT padded with non-zero filler)?
  2. Inputs `>= 128` bytes are truncated to the first 128 bytes
     for parsing (trailing bytes ignored)?
  3. Empty input (`len == 0`) produces 128 zero bytes ⇒ all
     fields zero ⇒ rejected via the v-byte check?
  4. v-byte validation: `input[32..63]` must be all zeros AND
     `input[63] ∈ {27, 28}` (strict)?
  5. The 127-byte probe (a valid 128-byte signature truncated
     to 127 bytes) produces the **same** recovered address (or
     the same empty result) across all six clients?
  6. Padding happens BEFORE the zero-check / v-check /
     signature-validity checks?
  7. Osaka introduces no change to ECRECOVER input semantics?

## Hypotheses

- **H1.** Every client right-pads (zero-fills trailing bytes),
  not left-pads. The 127-byte input has byte 127 set to zero
  after padding.
- **H2.** Every client pads to exactly 128 bytes (not 64, not
  96, not "just enough for the field accessed").
- **H3.** Every client fills with `0x00` bytes (not `0xFF`,
  not uninitialized memory).
- **H4.** Every client handles `len >= 128` by using only the
  first 128 bytes (slicing or `Cow::Borrowed`-then-truncate).
- **H5.** Every client handles empty input (`len == 0`) by
  producing 128 zero bytes — which then fail the v-byte check
  (`v == 0` is not in `{27, 28}`).
- **H6.** Every client performs padding BEFORE the zero-check
  and v-byte check, so the validation operates on the padded
  bytes.
- **H7.** v-byte validation rejects `v ∉ {27, 28}` strictly
  in all six. besu's *default* (Bouncy Castle) path rejects via
  `SECPSignature.create(...)` throwing on recId ∉ {0, 1};
  besu's *native* path lacks an explicit guard, with v-byte
  validation effectively delegated to the libsecp256k1 JNI
  wrapper.
- **H8.** Osaka introduces no change.

## Findings

### geth

geth's ECRECOVER precompile is in
`core/vm/contracts.go:285-320`:

```go
type ecrecover struct{}

func (c *ecrecover) RequiredGas(input []byte) uint64 {
    return params.EcrecoverGas
}

func (c *ecrecover) Run(input []byte) ([]byte, error) {
    const ecRecoverInputLength = 128

    input = common.RightPadBytes(input, ecRecoverInputLength)
    // "input" is (hash, v, r, s), each 32 bytes
    // but for ecrecover we want (r, s, v)

    r := new(big.Int).SetBytes(input[64:96])
    s := new(big.Int).SetBytes(input[96:128])
    v := input[63] - 27

    // tighter sig s values input homestead only apply to tx sigs
    if bitutil.TestBytes(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false) {
        return nil, nil
    }
    var sig [65]byte
    copy(sig[:], input[64:128])
    sig[64] = v
    pubKey, err := crypto.Ecrecover(input[:32], sig[:])
    if err != nil {
        return nil, nil
    }

    return common.LeftPadBytes(crypto.Keccak256(pubKey[1:])[12:], 32), nil
}
```

Padding helper at `common/bytes.go:107-117`:

```go
// RightPadBytes zero-pads slice to the right up to length l.
func RightPadBytes(slice []byte, l int) []byte {
    if l <= len(slice) {
        return slice
    }

    padded := make([]byte, l)
    copy(padded, slice)

    return padded
}
```

For 127-byte input: `l = 128, len = 127`, so
`padded := make([]byte, 128)` (Go zero-initializes) then
`copy(padded, slice)` writes 127 bytes at offsets 0..126.
Position 127 stays zero. ✓ H1, H2, H3.

For `len >= 128`: `l <= len(slice)` → returns input unchanged.
Subsequent slicing `input[64:96]`, `input[96:128]`,
`input[63]`, `input[32:63]` operates only on the first 128
bytes; trailing bytes never accessed. ✓ H4.

v-byte validation: `v := input[63] - 27` (Go byte subtraction
wraps modulo 256). `crypto.ValidateSignatureValues(v, r, s, false)`
at `crypto/crypto.go` requires `v ∈ {0, 1}` — equivalent to
`input[63] ∈ {27, 28}`. `bitutil.TestBytes(input[32:63])`
returns true if any of the 31 bytes is non-zero ⇒ rejected. ✓
H4, H7.

### besu

besu's ECRECOVER precompile in
`evm/src/main/java/org/hyperledger/besu/evm/precompile/ECRECPrecompiledContract.java`
has TWO execution paths gated by `signatureAlgorithm.isNative() && isK1PrecompileSpecificNativeAvailable()`:

```java
// ECRECPrecompiledContract.java:79-133 (computePrecompile)
public PrecompileContractResult computePrecompile(
    final Bytes input, @NotNull final MessageFrame messageFrame) {
    final int size = input.size();
    final Bytes safeInput =
        size >= 128 ? input : Bytes.wrap(input, MutableBytes.create(128 - size));
    // Note that the Yellow Paper defines v as the next 32 bytes (so 32..63). Yet, v is a simple
    // byte in ECDSARECOVER and the Yellow Paper is not very clear on this mismatch, but it appears
    // it is simply the last byte of those 32 bytes that needs to be used. It does appear we need
    // to check the rest of the bytes are zero though.
    if (!safeInput.slice(32, 31).isZero()) {
        return PrecompileContractResult.success(Bytes.EMPTY);
    }

    // ... cache lookup ...

    Bytes resultBytes;
    if (signatureAlgorithm.isNative() && isK1PrecompileSpecificNativeAvailable()) {
        resultBytes = computeK1Native(safeInput);
    } else {
        resultBytes = computeDefault(safeInput);
    }
    // ... cache store ...
    return res.cachedResult();
}
```

Padding at line 82-83: `Bytes.wrap(input, MutableBytes.create(128 - size))`
concatenates the input with a zero-filled `MutableBytes` of size
`128 - size` — yielding a 128-byte `Bytes` with positions
`size..127` zero. For 127-byte input: `MutableBytes.create(1)`
is one zero byte; the wrapped `Bytes` has byte 127 = 0.

For `size >= 128`: `safeInput = input` (no copy). Subsequent
`safeInput.slice(32, 31)`, `safeInput.get(63)`,
`safeInput.slice(64, 64)`, `safeInput.slice(96, 32)` all read
within the first 128 bytes; trailing bytes ignored. ✓ H4.

For `size = 0`: `MutableBytes.create(128)` is 128 zero bytes;
`Bytes.wrap(Bytes.EMPTY, ...)` produces 128-byte all-zero. ✓
H5.

Default (Bouncy Castle) path at lines 168-196:

```java
private Bytes computeDefault(final Bytes safeInput) {
    try {
        final Bytes32 messageHash = Bytes32.wrap(safeInput, 0);
        final int recId = safeInput.get(63) - V_BASE;
        final BigInteger r = safeInput.slice(64, 32).toUnsignedBigInteger();
        final BigInteger s = safeInput.slice(96, 32).toUnsignedBigInteger();

        final SECPSignature signature;
        signature = signatureAlgorithm.createSignature(r, s, (byte) recId);
        // SECPSignature.create rejects recId != 0 && recId != 1 via IllegalArgumentException

        final Optional<SECPPublicKey> recovered =
            signatureAlgorithm.recoverPublicKeyFromSignature(messageHash, signature);
        if (recovered.isEmpty()) {
            return Bytes.EMPTY;
        } else {
            // ... keccak hash + slice + return ...
        }
    } catch (final IllegalArgumentException e) {
        return Bytes.EMPTY;
    }
}
```

The `signatureAlgorithm.createSignature(r, s, (byte) recId)`
call inside `try` throws `IllegalArgumentException` when
`recId != 0 && recId != 1`; the `catch` returns `Bytes.EMPTY`.
Equivalent to the strict-v check in the other five clients.

Native (libsecp256k1) path at lines 149-166:

```java
private Bytes computeK1Native(final Bytes safeInput) {
    final Bytes32 messageHash = Bytes32.wrap(safeInput, 0);
    final int recId = safeInput.get(63) - V_BASE;
    final byte[] sigBytes = safeInput.slice(64, 64).toArrayUnsafe();

    final LibSecp256k1JNI.ECRecoverResult ecres =
        LibSecp256k1JNI.ecrecover(messageHash.toArrayUnsafe(), sigBytes, recId);

    if (!(ecres.status() == 0) || ecres.publicKey().isEmpty()) {
        return Bytes.EMPTY;
    } else {
        // ... keccak hash + slice + return ...
    }
}
```

There is **no explicit `recId ∈ {0, 1}` guard** before the JNI
call. `recId = safeInput.get(63) - V_BASE = input[63] - 27`,
which can be any signed-byte value. The behaviour on
`recId ∉ {0, 1}` is determined by `LibSecp256k1JNI.ecrecover`.
If the JNI wrapper internally rejects (returning `status != 0`),
besu's native path is equivalent to the default path; if it
returns a recovered key, besu's native path diverges from the
other five clients.

The `[32..63)` zero check at line 88 still fires before either
compute path — so reaching `computeK1Native` with
`recId ∉ {0, 1}` requires `input[63] ∉ {27, 28}` AND the
preceding 31 bytes all zero. Inputs satisfying both
constraints (e.g., `input[63] = 0x1D` for v=29) are
straightforward to construct.

This is the same finding flagged in the prior audit. It
remains an out-of-band fuzzing target rather than a
padding-related divergence.

### erigon

erigon's ECRECOVER precompile in
`execution/vm/contracts.go:319-354` is byte-for-byte identical
to geth's, with `uint256.Int` substituted for `big.Int` and
`crypto.TransactionSignatureIsValid` (with `allowPreEip2s=true`)
substituted for `crypto.ValidateSignatureValues(... false)`:

```go
type ecrecover struct{}

func (c *ecrecover) RequiredGas(input []byte) uint64 {
    return params.EcrecoverGas
}

func (c *ecrecover) Run(input []byte) ([]byte, error) {
    const ecRecoverInputLength = 128

    input = common.RightPadBytes(input, ecRecoverInputLength)
    // "input" is (hash, v, r, s), each 32 bytes

    r := new(uint256.Int).SetBytes(input[64:96])
    s := new(uint256.Int).SetBytes(input[96:128])
    v := input[63] - 27

    // tighter sig s values input homestead only apply to txn sigs
    if bitutil.TestBytes(input[32:63]) || !crypto.TransactionSignatureIsValid(v, r, s, true /* allowPreEip2s */) {
        return nil, nil
    }
    var sig [65]byte
    copy(sig[:], input[64:128])
    sig[64] = v
    pubKey, err := crypto.Ecrecover(input[:32], sig[:])
    if err != nil {
        return nil, nil
    }

    return common.LeftPadBytes(crypto.Keccak256(pubKey[1:])[12:], 32), nil
}
```

Padding helper at `erigon/common/bytes.go:97-106` is identical
to geth's: `make([]byte, l)` (Go zero-init) and
`copy(padded, slice)`.

The `allowPreEip2s` parameter relaxes the EIP-2 high-s
rejection (allows s > N/2) — relevant for legacy transaction
signature recovery but not for the padding audit. v-byte
semantics are identical.

### revm

revm's ECRECOVER precompile is in
`crates/precompile/src/secp256k1.rs:35-56`:

```rust
pub fn ec_recover_run(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    const ECRECOVER_BASE: u64 = 3_000;

    if ECRECOVER_BASE > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }

    let input = right_pad::<128>(input);

    // `v` must be a 32-byte big-endian integer equal to 27 or 28.
    if !(input[32..63].iter().all(|&b| b == 0) && matches!(input[63], 27 | 28)) {
        return Ok(EthPrecompileOutput::new(ECRECOVER_BASE, Bytes::new()));
    }

    let msg = <&B256>::try_from(&input[0..32]).unwrap();
    let recid = input[63] - 27;
    let sig = <&B512>::try_from(&input[64..128]).unwrap();

    let res = crypto().secp256k1_ecrecover(&sig.0, recid, &msg.0).ok();
    let out = res.map(|o| o.to_vec().into()).unwrap_or_default();
    Ok(EthPrecompileOutput::new(ECRECOVER_BASE, out))
}
```

Padding helper at `crates/precompile/src/utilities.rs:25-33`:

```rust
/// Right-pads the given slice with zeroes until `LEN`.
///
/// Returns the first `LEN` bytes if it does not need padding.
#[inline]
pub fn right_pad<const LEN: usize>(data: &[u8]) -> Cow<'_, [u8; LEN]> {
    if let Some(data) = data.get(..LEN) {
        Cow::Borrowed(data.try_into().unwrap())
    } else {
        let mut padded = [0; LEN];
        padded[..data.len()].copy_from_slice(data);
        Cow::Owned(padded)
    }
}
```

Two branches:
- `data.get(..LEN)`: returns `Some(&data[..LEN])` if
  `data.len() >= LEN`, else `None`. For `len >= 128`:
  `Cow::Borrowed` slice of the first 128 bytes — trailing
  bytes silently discarded. ✓ H4.
- For `len < 128`: `Cow::Owned([0u8; 128])` then
  `padded[..data.len()].copy_from_slice(data)` writes
  `data.len()` bytes starting at offset 0; positions
  `data.len()..128` stay zero. ✓ H1, H2, H3.

For 127-byte input: `data.get(..128)` returns `None`; falls to
the owned path; `padded[..127].copy_from_slice(&data)` writes
127 bytes; position 127 stays zero.

For empty input: `padded[..0].copy_from_slice(&[])` is a
no-op; all 128 bytes are zero. ✓ H5.

v-byte validation: combined predicate
`input[32..63].iter().all(|&b| b == 0) && matches!(input[63], 27 | 28)`
— strict zero check on the 31 leading v-field bytes plus
strict equality on byte 63. ✓ H4, H6.

reth wires this revm via the standard reuse pattern; no
overrides.

### ethrex

ethrex's ECRECOVER precompile is in
`crates/vm/levm/src/precompiles.rs:456-505`:

```rust
/// ## ECRECOVER precompile.
/// Elliptic curve digital signature algorithm (ECDSA) public key recovery function.
///
/// Input is 128 bytes (padded with zeros if shorter):
///   [0..32)  : keccak-256 hash (message digest)
///   [32..64) : v (27 or 28)
///   [64..128): r||s (64 bytes)
///
/// Returns the recovered address.
pub fn ecrecover(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    use crate::gas_cost::ECRECOVER_COST;

    increase_precompile_consumed_gas(ECRECOVER_COST, gas_remaining)?;

    const INPUT_LEN: usize = 128;
    const WORD: usize = 32;

    let input = fill_with_zeros(calldata, INPUT_LEN);

    // ... raw_hash = &input[0..32], raw_v = &input[32..64], raw_sig = &input[64..128]

    // EVM expects v ∈ {27, 28}. Anything else is invalid → empty return.
    let recid_byte: u8 = match u8::try_from(u256_from_big_endian(raw_v)) {
        Ok(27) => 0,
        Ok(28) => 1,
        _ => return Ok(Bytes::new()),
    };

    let msg_hash: [u8; 32] = raw_hash.try_into().map_err(|_| InternalError::TypeConversion)?;
    let sig: [u8; 64] = raw_sig.try_into().map_err(|_| InternalError::TypeConversion)?;

    let pk_hash = match crypto.secp256k1_ecrecover(&sig, recid_byte, &msg_hash) {
        Ok(h) => h,
        Err(_) => return Ok(Bytes::new()),
    };

    // ... return as 32-byte address ...
}
```

Padding helper at `crates/vm/levm/src/precompiles.rs:397-405`:

```rust
/// Pads the calldata with zeros up to a target length. If the calldata is already
/// more than `target_len`, the excess bytes are kept.
#[inline(always)]
pub(crate) fn fill_with_zeros(calldata: &Bytes, target_len: usize) -> Bytes {
    if calldata.len() >= target_len {
        // this clone is cheap (Arc)
        return calldata.clone();
    }
    let mut padded_calldata = calldata.to_vec();
    padded_calldata.resize(target_len, 0);
    padded_calldata.into()
}
```

For 127-byte input: `calldata.len() = 127 < 128`,
`padded_calldata = calldata.to_vec()` (length 127),
`padded_calldata.resize(128, 0)` appends one zero byte at
position 127. ✓ H1, H2, H3.

For `len >= 128`: returns full clone (still has trailing
bytes). Downstream indexing uses fixed slices
(`&input[0..32]`, `&input[32..64]`, `&input[64..128]`) — only
the first 128 bytes are accessed. Trailing bytes ignored. ✓
H4.

For empty input: `padded_calldata` starts empty,
resize(128, 0) → 128 zeros. ✓ H5.

v-byte validation: reads the full 32-byte v field via
`u256_from_big_endian(raw_v)`, then `u8::try_from(u256)`.
`try_from` succeeds only if u256 fits in a u8, which by
construction requires bytes `[32..63)` to be all zero AND byte
63 to be valid. Then matches strict `27 | 28`; any other value
returns empty. Equivalent to revm's combined predicate. ✓ H4,
H6, H7.

### nethermind

nethermind's ECRECOVER precompile is in
`Nethermind.Evm.Precompiles/ECRecoverPrecompile.cs:40-74`:

```csharp
public Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec releaseSpec)
{
    Metrics.ECRecoverPrecompile++;
    return inputData.Length >= 128 ? RunInternal(inputData.Span) : RunInternal(inputData);
}

private Result<byte[]> RunInternal(ReadOnlyMemory<byte> inputData)
{
    Span<byte> inputDataSpan = stackalloc byte[InputLength];
    inputData.Span[..Math.Min(InputLength, inputData.Length)]
        .CopyTo(inputDataSpan[..Math.Min(InputLength, inputData.Length)]);

    return RunInternal(inputDataSpan);
}

private Result<byte[]> RunInternal(ReadOnlySpan<byte> inputDataSpan)
{
    ReadOnlySpan<byte> vBytes = inputDataSpan.Slice(32, 32);

    if (!Bytes.AreEqual(_zero31, vBytes[..31]))
        return Empty;

    byte v = vBytes[31];

    if (v != 27 && v != 28)
        return Empty;

    ReadOnlySpan<byte> message = inputDataSpan[..32];
    ReadOnlySpan<byte> signature = inputDataSpan.Slice(64, 64);
    byte recoveryId = Signature.GetRecoveryId(v);

    return Recover(signature, recoveryId, message);
}
```

Padding via `stackalloc byte[128]` at line 50 — the CLR
guarantees `stackalloc` returns zero-initialized memory for
managed code. Subsequent `CopyTo` writes the input bytes
starting at offset 0; positions `inputData.Length..128` stay
zero.

For 127-byte input: `Math.Min(128, 127) = 127`,
`inputData.Span[..127].CopyTo(inputDataSpan[..127])` — 127
bytes copied; position 127 stays zero. ✓ H1, H2, H3.

For `len >= 128`: dispatched to
`RunInternal(ReadOnlySpan<byte>)` directly with `inputData.Span`
(no allocation, no copy); subsequent `Slice(32, 32)`, `[..32]`,
`Slice(64, 64)` only touch the first 128 bytes. ✓ H4.

For `len = 0`: copies 0 bytes into the zeroed stack buffer →
128 zeros. ✓ H5.

v-byte validation: explicit
`if (!Bytes.AreEqual(_zero31, vBytes[..31])) return Empty;`
followed by `if (v != 27 && v != 28) return Empty;` — strict.
✓ H4, H6, H7.

## Cross-reference table

Hypotheses on rows; clients on columns. Cell shows the verified-equivalent finding.

| Hypothesis                                              | geth                              | besu                                                              | erigon                            | revm                                                  | ethrex                                                  | nethermind                                                  |
|---------------------------------------------------------|-----------------------------------|--------------------------------------------------------------------|-----------------------------------|--------------------------------------------------------|----------------------------------------------------------|-------------------------------------------------------------|
| H1: right-pad (zero-fill trailing bytes)                | `RightPadBytes` (Go zero-init + `copy`) | `Bytes.wrap(input, MutableBytes.create(128-size))`              | same as geth                      | `right_pad::<128>` → `[0; 128]` + `copy_from_slice`   | `fill_with_zeros` → `Vec::resize(target, 0)`             | `stackalloc byte[128]` (CLR-zeroed) + `CopyTo`              |
| H2: pad to exactly 128 bytes                            | `ecRecoverInputLength = 128`      | `MutableBytes.create(128 - size)`                                 | same                              | `right_pad::<128>` const generic                       | `INPUT_LEN: usize = 128`                                  | `InputLength = 128`                                          |
| H3: fill with `0x00`                                    | `make([]byte, l)` Go zero-init    | `MutableBytes.create(n)` zero-init                                | same                              | `[0; LEN]` Rust zero-init                              | `Vec::resize(target, 0)` explicit zero filler            | CLR `stackalloc` zero-init                                  |
| H4: `len >= 128` truncates to first 128                 | `if l <= len(slice) { return slice }` + slicing | `size >= 128 ? input : ...` + slicing                       | same                              | `Cow::Borrowed(&data[..LEN])`                          | `clone()` + `&input[0..32]` etc.                          | dispatched to span-only path; slicing                       |
| H5: empty input → 128 zeros → reject                    | v=229 (wrap), fails `ValidateSignatureValues` | safeInput is 128 zeros, recId=-27 → throws → empty            | same as geth                       | v=0, fails `matches!(v, 27 \| 28)`                     | `u8::try_from(0_u256) = Ok(0)`, no `27 \| 28` match → empty | v=0, `if (v != 27 && v != 28)` → empty                       |
| H6: padding before checks                               | line 294 (pad) before line 303 (checks) | line 82-83 (pad) before line 88 (zero check)                  | same                              | line 42 (pad) before line 45 (checks)                  | line 469 (pad) before line 488 (v check)                  | inputDataSpan computed before slicing                       |
| H7: strict v ∈ {27, 28}                                 | `crypto.ValidateSignatureValues(v=input[63]-27, r, s, false)` requires v ∈ {0, 1} | default: `SECPSignature.create` throws on recId ∉ {0, 1} / native: **no explicit guard, libsecp256k1-dependent** | same as geth (`TransactionSignatureIsValid`) | `matches!(input[63], 27 \| 28)`                       | `match u8::try_from(u256) { Ok(27) \| Ok(28) }`           | explicit `if (v != 27 && v != 28) return Empty`              |
| H8: Osaka delta                                         | none                              | none                                                              | none                              | none                                                  | none                                                      | none                                                         |

## Empirical tests

### Test E1.1 (priority): canonical 127-byte probe

Pre-state: have a known signed message with 128-byte ECRECOVER
input that recovers a known address `A`. Truncate the input to
the first 127 bytes (drop byte 127, the last byte of `s`).

Tx: external EOA sends data containing the truncated 127-byte
ECRECOVER calldata via STATICCALL to address `0x01`.

Expected (all six clients): each client's STATICCALL returns
either:
- A 32-byte recovered address — the same value across all six
  clients. The recovered address is *not* `A` (because the
  truncation changed the s value) but is whatever the
  padded-with-zero-byte signature recovers to.
- An empty result if the recovered signature happens to be
  invalid for some reason (e.g., r/s out of range, malleable s
  rejected by the EIP-2 check).

The six clients must agree on which case fires.

### Test E1.2: 127-byte probe with original last byte already 0

If the original input had `s[31] == 0x00`, the 127-byte
truncation produces no observable change — the recovered
address equals the original. Sanity check that no client has a
"detect and special-case" path.

### Test E1.4: 64-byte probe

Only msg + v field bytes; r and s both zero-padded.

Expected (all six): r == 0 fails the signature-validity check;
empty result.

### Test E1.5: 0-byte input

All zeros after padding.

Expected (all six):
- geth/erigon: `v = 0 - 27 = 229` (byte wrap),
  `ValidateSignatureValues(229, 0, 0, false)` fails because v
  is not in {0, 1} ⇒ empty.
- besu (default): `recId = -27`, `SECPSignature.create` throws
  ⇒ empty.
- besu (native): `recId = -27`, `LibSecp256k1JNI.ecrecover(0,
  zero_sig, -27)` likely returns failed status ⇒ empty.
- revm: `matches!(input[63] = 0, 27 | 28)` is false ⇒ empty.
- ethrex: `u8::try_from(0_u256) = Ok(0)`, doesn't match `27 |
  28` ⇒ empty.
- nethermind: `v = 0`, `if (v != 27 && v != 28) return Empty`.

All six produce empty result.

### Test E1.7 (priority): 127-byte input where original byte 127 was 0xFF

The most sensitive case: the original signature had
`s[31] = 0xFF`; the truncated+padded version has
`s[31] = 0x00`. Drastically different `s` value → drastically
different recovered address.

All six must agree on the new recovered address. A client that
left-padded (instead of right-padded) would parse `s` from a
different offset and recover a different address.

### Test E1.9: 129-byte input

Extra byte at position 128 (any value).

Expected (all six): recovered address must equal the 128-byte
case (the extra byte is silently ignored).

### Test E1.10: 256-byte input

Extra 128 bytes of arbitrary data after position 128.

Expected (all six): same as 128-byte case.

### Test E2.1 (priority): v = 29 with 128-byte input

Build a signature where libsecp256k1 considers `recId = 2`
mathematically valid (y-coord high, x+N wrap). Submit with
`input[63] = 29`.

Expected:
- revm / geth / erigon / nethermind / ethrex: empty (strict v
  check rejects).
- besu default path: empty (`SECPSignature.create` throws on
  recId = 2).
- besu native path: depends on `LibSecp256k1JNI.ecrecover`'s
  behaviour for recId = 2.

If the besu native path returns a recovered address while the
other five return empty, this is a hard consensus divergence.
If besu native also returns empty (because the JNI wrapper
internally rejects recId > 1), no divergence.

This test exercises the besu-native v-validation gap. It is
**out of scope for the padding audit** but worth pinning to
the same fuzzing batch.

### Test E2.4: 127-byte input with non-zero `[32..62]`

Modify any of the `[32..62]` field bytes of an
otherwise-valid 127-byte input to be non-zero.

Expected (all six): empty result. The zero-check on
`input[32..63]` (besu line 88, geth `bitutil.TestBytes`,
nethermind explicit `Bytes.AreEqual(_zero31, ...)`, revm
`input[32..63].iter().all`, ethrex via `u256→u8 try_from`)
catches this regardless of the position 63 byte.

## Conclusion

No semantic divergence identified across ECRECOVER input
padding at the Prague/Osaka (Fusaka EL) target across all six
audited clients. Every client right-pads with zero bytes to
exactly 128 bytes, ignores trailing bytes for `len > 128`, and
performs the `[32..63)` zero-check and v-byte validation on
the padded buffer. Six structurally distinct padding primitives
(Go `make` + `copy`, tuweni `Bytes.wrap` + `MutableBytes.create`,
Rust `[0; LEN]` + `copy_from_slice`, Rust `Vec::resize(N, 0)`,
CLR `stackalloc`) all produce identical observable behaviour
on the 127-byte adversarial probe.

v-byte validation is uniformly strict in five of six clients
(`v == 27 || v == 28` after the `[32..63)` zero check). besu's
default Bouncy Castle path is equivalent (rejects via
`SECPSignature.create` throwing on `recId != 0 && recId != 1`).
besu's native libsecp256k1 path
(`computeK1Native` at `ECRECPrecompiledContract.java:150-166`)
does NOT have an explicit `recId ∈ {0, 1}` guard before the
JNI call — its correctness depends on
`LibSecp256k1JNI.ecrecover`'s behaviour for `recId = 2 || 3`.
This is the same finding as the prior audit and remains
flagged as an out-of-band fuzzing target rather than a
padding-related concern.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`, ethrex
`v10.0.0-9`) confirms the source-only audit conclusion: status
remains `source-code-reviewed`, impact `none` for the padding
surface, and Osaka introduces no change to ECRECOVER input
semantics.

Priority fuzzing probes:

- **`E1.1`** — canonical 127-byte probe with original byte 127
  non-zero. All six clients must agree on the recovered
  address (or empty result) of the padded signature.
- **`E1.7`** — 127-byte input where original byte 127 was
  0xFF. Sharpest probe — left-padding clients would recover
  from a different `s` offset.
- **`E2.1`/`E2.2`** — `v = 29` and `v = 30` with 128-byte
  input. Tests besu's native-path v-validation gap. If besu's
  native path recovers an address while the other five return
  empty, this is a hard consensus divergence requiring
  immediate code fix in besu.
- **`E2.4`** — 127-byte input with non-zero `[32..62]`. Tests
  the zero-check fires regardless of padding.

Two clients (geth and erigon) share the *exact same* helper
`common.RightPadBytes` because erigon forked the helper. A bug
in either would propagate to the other; counterweight is that
the helper is 6 lines and exercised by every EF GST run.

## Empirical anchor

`probe/check_ecrecover_padding.go` builds a deterministic
ECRECOVER input by signing a 32-byte message hash (chosen so
that the resulting signature has `s[31] = 0x06`, non-zero) with
a fixed private key, then exercises the priority test cases
through geth's ECRECOVER precompile (`STATICCALL` to address
`0x01`).

  * **Setup**: `priv = HexToECDSA("ac09…ff80")`,
    `signerAddr = 0xf39fd6e5…b92266`, `msgHash = [0×31, 0x01]`,
    `sig = (r, s, v_raw=1)` where `s[31] = 0x06`. The canonical
    128-byte ECRECOVER input is
    `[hash(32) | zeros(31) | v=28 | r(32) | s(32)]`.
  * **Sanity**: full 128-byte input recovers `signerAddr`
    exactly, with bytes [0..12] = zeros (left-padding from the
    20-byte address).
  * **E1.1 (priority)**: 127-byte truncation drops `s[31] =
    0x06`. Right-padding makes the new `s[31] = 0x00`, which
    yields a different-but-deterministic recovered address
    `0x472e0a88…d68c7c`. **Cross-check**: explicitly reconstruct
    "full 128 bytes with `s[31]` patched to 0" and confirm geth
    recovers the exact same address as the truncated case —
    proving zero-fill right-padding is what's happening (not
    left-padding, not some other tail behavior).
  * **E1.5**: 0-byte input → 32 zero bytes returned. The
    all-zero padded buffer fails the v-byte check
    (`input[63] = 0` after `-27` wraps to `229`, not in
    `{0, 1}`).
  * **E1.7 (priority)**: explicit cross-check that the
    full-128 recovery (= `signerAddr`) and the 127-byte
    truncation recovery (= `0x472e0a88…`) are different. Sharp
    detector — a left-padding bug would surface here as a
    completely different recovered address.
  * **E1.9**: 129-byte input → recovers `signerAddr` (the
    extra byte at position 128 is ignored).
  * **E1.10**: 256-byte input with 128 bytes of pseudo-random
    junk past position 128 → still recovers `signerAddr`.
  * **E2.4**: 128-byte input with `input[40] = 0x01` (a
    non-zero byte in the `[32..63)` v-prefix region) → empty
    result. The zero-check fires before signature validation.
  * **E2.1**: `v = 29` → empty (strict rejection).
  * **E2.2**: `v = 26` → empty (just below the `{27, 28}`
    range — strict rejection in both directions).
  * **E1.4**: 64-byte input → empty (r = s = 0 after padding,
    fails the signature-validity check).

13 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The E1.1 cross-check
(truncated 127-byte input recovers the SAME address as the
explicitly-zero-tailed 128-byte input) is the load-bearing
empirical validation for H1 (right-pad with zero bytes): a
client that left-padded would parse the v/r/s fields from a
shifted offset and recover an entirely different address. The
E1.7 case proves the truncation IS observable (full ≠
truncated), so the cross-check has teeth. The remaining five
clients implement the padding via different primitives
(tuweni `Bytes.wrap` in besu, Rust `right_pad::<128>` /
`Vec::resize` in revm/ethrex, CLR `stackalloc byte[128]` in
nethermind, `common.RightPadBytes` in erigon — same source
fork as geth) but each produces the same byte sequence on the
127-byte adversarial probe. The geth-only run validates the
padding invariant for the audit's whole H1/H2/H3/H4 cluster;
besu's native-path v-validation gap (H7) remains an out-of-band
fuzzing target documented in the Findings.
