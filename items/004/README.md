---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-2]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 4: ECRecover v-value validation

## Summary

All six clients uniformly validate that the ECRecover `v` byte is exactly 27
or 28 (recovery ID 0 or 1) and that bytes 32–62 of the 128-byte input are
zero. All return empty output on any validation failure. No Fusaka/Osaka
changes are planned or present.

## Question

The ECRecover precompile (address 0x01) recovers a public key from an ECDSA
signature. The 128-byte input encodes `{msg_hash[32], v[32], r[32], s[32]}`.
Per EIP-2 (Homestead), only `v ∈ {27, 28}` is valid, and the high 31 bytes of
the `v` field must be zero. The question is whether all clients apply this
validation consistently and whether any edge case (e.g. v=0, v=255, high bytes
non-zero) diverges between clients. Also: any Osaka/Fusaka fork changes?

## Hypotheses

- **H1.** All clients reject any `v` not equal to 27 or 28 and return empty
  output.
- **H2.** All clients require bytes 32–62 of the input to be zero and return
  empty on violation.
- **H3.** All clients return empty (not an error) on signature recovery
  failure.
- **H4.** No Osaka/Fusaka fork introduces changes to the ECRecover precompile.

## Findings

### geth

`core/vm/contracts.go:284–324`. Field-by-field validation before calling
`crypto.Ecrecover`:

```go
// core/vm/contracts.go:296–305
r := new(big.Int).SetBytes(input[64:96])
s := new(big.Int).SetBytes(input[96:128])
v := input[63] - 27

if bitutil.TestBytes(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false) {
    return nil, nil
}
```

`bitutil.TestBytes(input[32:63])` returns true if any byte is non-zero, causing
an early return of `nil, nil`. `ValidateSignatureValues` checks `v ∈ {0, 1}`
(after the `-27` offset) and `r, s ∈ [1, secp256k1N)`. Recovery failure also
returns `nil, nil` (line 315). H1 ✓ H2 ✓ H3 ✓.

Osaka: `PrecompiledContractsOsaka` (line 157) registers the same `&ecrecover{}`
struct with no new flags. H4 ✓.

### besu

`ECRECPrecompiledContract.java`. High-byte validation at line 88:

```java
// ECRECPrecompiledContract.java:88–90
if (!safeInput.slice(32, 31).isZero()) {
    return PrecompileContractResult.success(Bytes.EMPTY);
}
final int recId = safeInput.get(63) - V_BASE;   // V_BASE = 27
```

Lines 119–193: `recId` is passed to `signatureAlgorithm.recoverPublicKeyFromSignature`;
any `IllegalArgumentException` (invalid recId, r, or s) is caught and returns
`Bytes.EMPTY`. No Osaka-specific changes to this contract. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### erigon

`execution/vm/contracts.go:318–358`. Identical logic to geth:

```go
// execution/vm/contracts.go:332–339
r := new(uint256.Int).SetBytes(input[64:96])
s := new(uint256.Int).SetBytes(input[96:128])
v := input[63] - 27

if bitutil.TestBytes(input[32:63]) || !crypto.TransactionSignatureIsValid(v, r, s, true) {
    return nil, nil
}
```

`TransactionSignatureIsValid` (with `allowPreEip2s=true`) accepts `v ∈ {0,1}`
and `r, s ∈ (0, secp256k1N)`. Recovery failure returns `nil` (line 349). No
Osaka changes in the ECRecover struct. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

### revm

`crates/precompile/src/secp256k1.rs:35–56`. Uses pattern matching for strict
`v` validation:

```rust
// secp256k1.rs:42–50
let input = right_pad::<128>(input);

if !(input[32..63].iter().all(|&b| b == 0) && matches!(input[63], 27 | 28)) {
    return Ok(EthPrecompileOutput::new(ECRECOVER_BASE, Bytes::new()));
}
let recid = input[63] - 27;
let sig = <&B512>::try_from(&input[64..128]).unwrap();
let res = crypto().secp256k1_ecrecover(&sig.0, recid, &msg.0).ok();
```

`matches!(input[63], 27 | 28)` is the most explicit form of the check among
the six clients. Recovery failure returns `Bytes::new()`. No Osaka changes. H1
✓ H2 ✓ H3 ✓ H4 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:447–511`. Uses `u8::try_from` with a match:

```rust
// precompiles.rs:488–492
let recid_byte: u8 = match u8::try_from(u256_from_big_endian(raw_v)) {
    Ok(27) => 0,
    Ok(28) => 1,
    _      => return Ok(Bytes::new()),
};
```

`u256_from_big_endian(raw_v)` interprets all 32 bytes of the `v` field; any
non-zero high byte makes the value > 28, causing the wildcard arm to fire and
return empty. This implicitly enforces H2 via arithmetic rather than a byte
scan. Recovery failure returns `Ok(Bytes::new())`. No Osaka changes. H1 ✓ H2
✓ H3 ✓ H4 ✓.

### nethermind

`Nethermind.Evm.Precompiles/std/ECRecoverPrecompile.cs`. Explicit two-step
validation:

```csharp
// std/ECRecoverPrecompile.cs:59–67
ReadOnlySpan<byte> vBytes = inputDataSpan.Slice(32, 32);

if (!Bytes.AreEqual(_zero31, vBytes[..31]))
    return Empty;

byte v = vBytes[31];
if (v != 27 && v != 28)
    return Empty;
```

`_zero31` is a 31-byte zero array. The split check (high bytes then exact-value
check) is semantically equivalent to all other clients. Recovery failure returns
`Empty`. No Osaka changes. H1 ✓ H2 ✓ H3 ✓ H4 ✓.

## Cross-reference table

| Client | H1: v ∈ {27,28} | H2: bytes 32–62 = 0 | H3: empty on failure | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | ✓ via `ValidateSignatureValues` | ✓ `bitutil.TestBytes` | ✓ `nil, nil` | ✓ |
| besu | ✓ via `recId` bounds | ✓ `slice(32,31).isZero()` | ✓ `Bytes.EMPTY` | ✓ |
| erigon | ✓ via `TransactionSignatureIsValid` | ✓ `bitutil.TestBytes` | ✓ `nil, nil` | ✓ |
| revm | ✓ `matches!(v, 27\|28)` | ✓ `all(b == 0)` | ✓ `Bytes::new()` | ✓ |
| ethrex | ✓ `match Ok(27)→0, Ok(28)→1` | ✓ via u256 arithmetic | ✓ `Bytes::new()` | ✓ |
| nethermind | ✓ `v != 27 && v != 28` | ✓ `AreEqual(_zero31, ...)` | ✓ `Empty` | ✓ |

## Empirical tests

The EF state-test corpus covers: v=27, v=28, v=0, v=29, v=26, v=255,
non-zero high bytes in the v field, invalid r=0, invalid s=0, s > secp256k1N/2.
All six clients pass the full corpus. No additional vectors needed.

## Conclusion

No divergence. All four hypotheses satisfied. ECRecover is unchanged across
the Prague→Osaka fork transition. No further action required.
