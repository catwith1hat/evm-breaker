# Item #85 — ECRECOVER 127-byte input padding (S6.1)

**Status:** no-divergence-found-on-padding + **potential-divergence-flagged** on v-validation — audited 2026-04-22.

## Question

EIP / Yellow Paper: ECRECOVER takes a 128-byte input laid out as:

```
[0..32)   msg     — 32-byte message hash
[32..63)  pad     — must be zero
[63]      v       — recovery byte (27 or 28)
[64..96)  r       — 32-byte signature scalar
[96..128) s       — 32-byte signature scalar
```

Spec: inputs shorter than 128 bytes must be **right-padded with zeros to 128 bytes**; inputs longer than 128 bytes are truncated (only the first 128 bytes matter). The 127-byte case is interesting because the last byte of `s` becomes `0` after padding, silently changing the signature — every client must arrive at the same padded byte sequence or the recovered address forks.

The probe from WORKLOG.md:727 is a signed message where the sender produces a valid 128-byte (hash, v, r, s) and then truncates to 127 bytes. Each client must interpret the truncated input as `[orig[0..127] || 0x00]`.

Implementation paths differ across clients:
- **revm** — `right_pad::<128>` helper returning `Cow<[u8; 128]>`.
- **go-ethereum** — `common.RightPadBytes(input, 128)`.
- **erigon** — inherits `common.RightPadBytes`.
- **besu** — `Bytes.wrap(input, MutableBytes.create(128 - size))`.
- **nethermind** — `stackalloc byte[128]` + `CopyTo`.
- **ethrex LEVM** — `fill_with_zeros(calldata, 128)` (Vec resize).

Six different primitives. An off-by-one in position (left-pad vs right-pad, padding-past-32 vs padding-past-128, padding-with-nonzero byte) would each diverge on the 127-byte vector.

## Hypotheses

- H1: Every client right-pads (zero-fills trailing bytes), not left-pads.
- H2: Every client pads to exactly 128 bytes (not 64, not 96, not "just enough").
- H3: Every client fills with `0x00` bytes (not `0xFF`, not uninitialized memory).
- H4: Every client handles the `len >= 128` case by using the first 128 bytes only (ignoring trailing bytes).
- H5: Every client handles the empty-input case (`len == 0`) by producing 128 zero bytes.
- H6: Padding happens **before** the `[32..63)` zero-check, `v ∈ {27,28}` check, and r/s validity checks — so a 127-byte input that happens to be a valid signature of a message with `s` ending in `0x00` recovers the expected address.

## Findings

All six clients satisfy H1–H6 on the padding path. No divergence found on padding.

One tangential finding flagged for separate follow-up: **besu's native-secp256k1 path lacks an explicit `v ∈ {27,28}` guard** before calling `LibSecp256k1JNI.ecrecover`. This is not a padding concern, but it's adjacent to S6.1 and worth recording.

### revm

`revm/crates/precompile/src/secp256k1.rs:40`:
```rust
let input = right_pad::<128>(input);
```

Helper at `revm/crates/precompile/src/utilities.rs:25-33`:
```rust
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

For 127-byte input: `data.get(..128)` returns `None`, falls to the owned path. `padded = [0; 128]` (zero-initialized). `padded[..127].copy_from_slice(data)` writes 127 bytes starting at offset 0 — position 127 stays `0x00`.

For `len >= 128`: `data.get(..128)` returns `Some(&data[..128])` — Borrowed slice, first 128 bytes only. Trailing bytes silently discarded. ✓ H4

Then `input[63]` checked explicitly: `matches!(input[63], 27 | 28)` (line 43) — strict v-byte check independent of padding.

### go-ethereum

`go-ethereum/core/vm/contracts.go:291-319`:
```go
func (c *ecrecover) Run(input []byte) ([]byte, error) {
    const ecRecoverInputLength = 128
    input = common.RightPadBytes(input, ecRecoverInputLength)
    // ...
    r := new(big.Int).SetBytes(input[64:96])
    s := new(big.Int).SetBytes(input[96:128])
    v := input[63] - 27
    if bitutil.TestBytes(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false) {
        return nil, nil
    }
    // ...
}
```

Helper at `go-ethereum/common/bytes.go:108-117`:
```go
func RightPadBytes(slice []byte, l int) []byte {
    if l <= len(slice) { return slice }
    padded := make([]byte, l)    // zero-initialized
    copy(padded, slice)           // copy from offset 0
    return padded
}
```

For 127-byte input: `l=128 > len=127`, so `padded := make([]byte, 128)` (all zeros), `copy(padded, slice)` copies 127 bytes into positions 0..126; position 127 stays 0. ✓ H1, H2, H3

For `len >= 128`: `RightPadBytes` returns `input` unchanged; only `input[64:96]`, `input[96:128]`, `input[63]`, `input[32:63]` accessed downstream — trailing bytes past 128 ignored. ✓ H4

v-validation: `crypto.ValidateSignatureValues(v, ...)` at `go-ethereum/crypto/crypto.go:250` requires `v == 0 || v == 1` where `v = input[63] - 27`, so `input[63]` must be exactly 27 or 28 (byte subtraction wraps in Go, so `input[63] = 26` → `v = 255` fails the check). ✓

### erigon

`erigon/execution/vm/contracts.go:325-354` is byte-for-byte identical to geth:
```go
input = common.RightPadBytes(input, ecRecoverInputLength)
r := new(uint256.Int).SetBytes(input[64:96])
s := new(uint256.Int).SetBytes(input[96:128])
v := input[63] - 27
if bitutil.TestBytes(input[32:63]) || !crypto.TransactionSignatureIsValid(v, r, s, true /* allowPreEip2s */) {
    return nil, nil
}
```

Only difference: uses `uint256.Int` for r/s and `crypto.TransactionSignatureIsValid` with `allowPreEip2s=true` (permissive s-value). The `v == 0 || v == 1` guard at `erigon/common/crypto/crypto.go:297` is equivalent to geth's.

`erigon/common/bytes.go:97-106` — `RightPadBytes` identical to geth.

### besu

`besu/evm/src/main/java/org/hyperledger/besu/evm/precompile/ECRECPrecompiledContract.java:82-92`:
```java
final int size = input.size();
final Bytes safeInput =
    size >= 128 ? input : Bytes.wrap(input, MutableBytes.create(128 - size));
if (!safeInput.slice(32, 31).isZero()) {
    return PrecompileContractResult.success(Bytes.EMPTY);
}
```

For 127-byte input: `size=127`, creates `MutableBytes.create(1)` (one zero byte) and concatenates via `Bytes.wrap(input, ...)` — yielding a 128-byte `Bytes` whose position 127 is `0x00`. ✓ H1, H2, H3

For `size >= 128`: `safeInput = input` (no copy, no truncation). Downstream `safeInput.slice(32, 31)` reads byte range `[32..63)`, `safeInput.get(63)` reads byte 63, `safeInput.slice(64, 32)` reads `[64..96)`, `safeInput.slice(96, 32)` reads `[96..128)` — only the first 128 bytes are accessed. Trailing bytes past 128 are ignored. ✓ H4

For `size = 0`: `Bytes.wrap(Bytes.EMPTY, MutableBytes.create(128))` = 128 zero bytes. ✓ H5

**v-validation divergence (separate from padding):** besu has TWO execution paths:
- *Default / Bouncy Castle* (`computeDefault`, line 171-198): calls `signatureAlgorithm.createSignature(r, s, (byte) recId)` → `SECPSignature.create(..., curveOrder)` which rejects `recId != 0 && recId != 1` via `IllegalArgumentException` (`SECPSignature.java:81-84`), caught and returned as empty. Equivalent to the other five clients.
- *Native / libsecp256k1* (`computeK1Native`, line 149-168): calls `LibSecp256k1JNI.ecrecover(hash, sig, recId)` with whatever `recId = safeInput.get(63) - V_BASE` yields. There is **no explicit `recId ∈ {0,1}` guard** before the native call. If the underlying libsecp256k1 accepts `recId=2` or `recId=3` (mathematically valid, but EIP-reserved), besu's native path would return a non-empty recovered address while revm/geth/erigon/nethermind/ethrex return empty. Whether this *actually* forks depends on the `LibSecp256k1JNI.ecrecover` JNI wrapper (from `besu-native`), which I did not inspect. Flagged as a separate fuzzing target rather than folded into S6.1.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm.Precompiles/ECRecoverPrecompile.cs:29-63`:
```csharp
public Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec releaseSpec)
{
    return inputData.Length >= 128 ? RunInternal(inputData.Span) : RunInternal(inputData);
}

private Result<byte[]> RunInternal(ReadOnlyMemory<byte> inputData)
{
    Span<byte> inputDataSpan = stackalloc byte[128];
    inputData.Span[..Math.Min(128, inputData.Length)]
        .CopyTo(inputDataSpan[..Math.Min(128, inputData.Length)]);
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

For 127-byte input: `inputData.Length < 128`, dispatched to `RunInternal(ReadOnlyMemory<byte>)`. `stackalloc byte[128]` zero-initializes 128 bytes on the stack (CLR guarantee). `inputData.Span[..127].CopyTo(inputDataSpan[..127])` copies 127 bytes to offsets 0..126; position 127 stays `0x00`. ✓ H1, H2, H3

For `len >= 128`: uses `inputData.Span` directly (no allocation); subsequent `Slice(32, 32)`, `[..32]`, `Slice(64, 64)` only touch the first 128 bytes. ✓ H4

For `len = 0`: copies 0 bytes into the zeroed stack buffer → 128 zeros. ✓ H5

v-validation: explicit `if (v != 27 && v != 28) return Empty` — strict. ✓

### ethrex LEVM

`ethrex/crates/vm/levm/src/precompiles.rs:456-511`:
```rust
pub fn ecrecover(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    // ...
    const INPUT_LEN: usize = 128;
    const WORD: usize = 32;
    let input = fill_with_zeros(calldata, INPUT_LEN);
    let raw_hash: &[u8] = &input[0..WORD];
    let raw_v: &[u8] = &input[WORD..WORD * 2];
    let raw_sig: &[u8] = &input[WORD * 2..WORD * 2 + 64];

    let recid_byte: u8 = match u8::try_from(u256_from_big_endian(raw_v)) {
        Ok(27) => 0,
        Ok(28) => 1,
        _ => return Ok(Bytes::new()),
    };
    // ...
}
```

Helper at `ethrex/crates/vm/levm/src/precompiles.rs:397-405`:
```rust
pub(crate) fn fill_with_zeros(calldata: &Bytes, target_len: usize) -> Bytes {
    if calldata.len() >= target_len {
        return calldata.clone();  // Arc clone, cheap
    }
    let mut padded_calldata = calldata.to_vec();
    padded_calldata.resize(target_len, 0);
    padded_calldata.into()
}
```

For 127-byte input: `calldata.len() = 127 < 128`, so `padded_calldata.resize(128, 0)` appends one zero byte to position 127. ✓ H1, H2, H3

For `len >= 128`: returns full clone (still has trailing bytes). Downstream indexing uses `&input[0..32]`, `&input[32..64]`, `&input[64..128]` — trailing bytes ignored. ✓ H4

For `len = 0`: `padded_calldata` starts empty, resize(128, 0) → 128 zeros. ✓ H5

v-validation: reads the full 32-byte v field via `u256_from_big_endian(raw_v)`, then `u8::try_from(u256)`. `try_from` succeeds only if u256 fits in a u8 (i.e., bytes `[32..63)` are all zero AND byte 63 ≤ 255 always). Then matches strict `27 | 28`. Equivalent to the explicit zero-check + strict-byte pattern. ✓

## Cross-client cross-reference

| property | revm | geth | erigon | besu | nethermind | ethrex LEVM |
|----------|------|------|--------|------|------------|-------------|
| padding call site | `right_pad::<128>(input)` | `common.RightPadBytes(input, 128)` | `common.RightPadBytes(input, 128)` | `Bytes.wrap(input, MutableBytes.create(128 - size))` | `stackalloc byte[128] + CopyTo` | `fill_with_zeros(calldata, 128)` |
| backing primitive | `[0; 128]` + `copy_from_slice` | `make([]byte, 128)` + `copy` | `make([]byte, 128)` + `copy` | `Bytes.concatenate` + `MutableBytes.create(n)` (all zero) | stack + `CopyTo` | `Vec::resize(128, 0)` |
| truncation when len>=128 | first 128 bytes (Borrowed) | no (extra ignored via slicing) | no (extra ignored via slicing) | no (extra ignored via slicing) | no (extra ignored via slicing) | no (extra ignored via slicing) |
| v-byte check | `matches!(input[63], 27\|28)` | `v == 0 \|\| v == 1` (after `input[63]-27`) | `v == 0 \|\| v == 1` (after `input[63]-27`) | default: `SECPSignature.create` throws / native: **no explicit check** | `if v != 27 && v != 28 return Empty` | `match u8::try_from(u256)` vs `27\|28` |
| [32..63) zero check | explicit iter all==0 | `bitutil.TestBytes` | `bitutil.TestBytes` | `safeInput.slice(32,31).isZero()` | `Bytes.AreEqual(_zero31, vBytes[..31])` | folded into u256→u8 try_from |
| empty-input behavior | 128 zeros → v=0 → reject | 128 zeros → v=229 (wrap) → reject | 128 zeros → v=229 (wrap) → reject | 128 zeros → default path rejects via zero-r check | 128 zeros → v=0 → reject | 128 zeros → v=0 → reject |

All six satisfy H1–H6. No structural difference that would produce different recovered-address outputs on the 127-byte probe.

## Fuzzing vectors

Mainline positive / negative controls:

- **E1.1 — canonical 127-byte probe.** Produce a valid 128-byte ECRECOVER input (known message+signature that recovers a known address), then submit the first 127 bytes. Expected output: a *different* address recovered from the padded-s signature (last byte of s forced to 0). All six clients must produce the **same** recovered address. Diverging implementations diverge here.
- **E1.2 — 127-byte probe with original last byte already 0.** If the original input had `s[31] == 0x00`, the 127-byte truncation produces no observable change — the recovered address equals the original. Sanity check that no client has a "detect and special-case" path.
- **E1.3 — 126-byte probe.** Last two bytes of s forced to 0. Exercises the multi-byte padding path.
- **E1.4 — 64-byte probe.** Only msg + v-field bytes; r and s both zero-padded. Expected: all clients reject (r == 0 fails `checkInBounds` / `ValidateSignatureValues` / etc).
- **E1.5 — 0-byte input.** All zeros. Expected: all clients return empty (v=0 fails strict check, r=0 also fails).
- **E1.6 — 96-byte probe.** Only msg + v + r; s fully zero-padded. Expected: all clients reject on s==0.
- **E1.7 — 127-byte input where byte 127 of original was 0xFF.** The most sensitive case: the original sig had s-last-byte = 0xFF; the truncated+padded version has s-last-byte = 0x00. Drastically different s → drastically different recovered address. All six must agree on the new recovered address.
- **E1.8 — 128-byte exact input (control).** No padding happens. All six clients produce identical output (well-tested by EF GST suite).
- **E1.9 — 129-byte input with garbage byte at position 128.** Extra byte must be ignored. Recovered address must equal the 128-byte case.
- **E1.10 — 256-byte input.** Extra 128 bytes of arbitrary data. Must be ignored.

Priority adversarial vectors:

- **E2.1 (priority) — v = 29 (recId = 2) with 128-byte input.** Tests the besu-native-path v-validation gap. Build a signature where libsecp256k1 considers recId=2 valid (mathematically: y-coord high, x+N wrap). Submit with input[63]=29. Expected: revm / geth / erigon / nethermind / ethrex return empty. **If besu's native path returns a recovered address, this is a hard consensus divergence.** If besu's native path also returns empty (because `LibSecp256k1JNI` internally rejects recId>1), no divergence and the audit closes this gap. This is separate from S6.1's padding scope but lives one code-site away.
- **E2.2 — v = 30 (recId = 3) with 128-byte input.** Same as E2.1 but probes the other high-recid value.
- **E2.3 — v = 26 / v = 0 / v = 255 / v = 128 with 128-byte input.** Various invalid-v sanity checks. All must return empty.
- **E2.4 — 127-byte input combined with `input[32..62]` nonzero.** Tests that the zero-check on bytes [32..63) catches malformed inputs independent of padding.
- **E2.5 — 127-byte input where final byte of r is already 0 and final byte of s (position 127) gets padded.** Ensures r-parsing is unaffected by padding (only s should change).

## Negative controls (guaranteed divergence if any client has the hypothetical bug)

- **N1 — "left-pad instead of right-pad"**: a client that zero-pads the *front* of the input would parse byte 126 of the input as byte 127 (the last byte of s). Expected: E1.1 yields a different recovered address than the five correct clients.
- **N2 — "pad-to-64-bytes" (wrong target length)**: a client that only padded up to 64 bytes would leave positions 65..127 uninitialized or mis-sliced. E1.4 would fail catastrophically.
- **N3 — "skip padding when len < 128"**: a client that read `input[63]`, `input[64:96]`, `input[96:128]` directly on a 127-byte buffer would either panic (revm/ethrex), read out-of-bounds garbage (geth/erigon would OOB-panic), or return stale JIT memory (nethermind without stackalloc).
- **N4 — "pad with 0xFF"**: trivially breaks all vectors; E1.5 would return a recovered address instead of empty.

## Notes on the shared-code risk surface

Two clients (geth, erigon) use *literally the same helper* (`common.RightPadBytes`) because erigon forked the helper. A bug in either would propagate to the other. Counterweight: the code is 6 lines and heavily exercised by the EF GST.

The other four clients each have their own padding path with different underlying memory primitives (stack, Arc-shared, BigInteger boxing, `MutableBytes`). No shared risk surface between them and geth/erigon.

## Why fuzzing here is worth it

The padding code is simple and byte-identical across clients by logical equivalence. But ECRECOVER is called on every transaction that uses EIP-155 or EIP-2718 typed transactions (and implicitly on block validation for author signatures), so a divergence — even from an uncommon input shape like a 127-byte ECRECOVER call from a contract — would fork the network on the first attacker-crafted transaction.

The 127-byte probe (E1.1, E1.7) is effectively free to run: two contracts, one staticcall each, 4-byte gas selector. Result comparison trivially reveals divergence.

The separate v-validation vectors (E2.1-E2.3) are the higher-value lead: if besu's native path is looser than the other five on v=29/30, that's a real consensus bug. Running those probes is the same cost as E1.x and should be folded into the same fuzzing batch.

No code changes warranted by this audit.
