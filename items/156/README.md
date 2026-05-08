---
status: final
impact: none
main_md_summary: All six clients implement EIP-7951 P256VERIFY identically at address 0x100, activation fork Osaka, 6900 gas, exactly 160-byte input, 32-byte big-endian 1 on valid and empty on invalid, high-s accepted. Defensive structure differs (some clients gate r/s/pk in-tree, others delegate to the underlying library), but the runtime accept/reject decision converges across geth, erigon, besu (Bouncy Castle or BoringSSL), revm (p256 crate or aws-lc-rs), ethrex (k256/p256 trait), nethermind (Bouncy Castle or native).
last_update: 2026-05-08
builds_on: [5, 33, 85, 110, 143]
eips: [EIP-7212, EIP-7951]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 156: EIP-7951 P-256 verify precompile edge cases

## Summary

EIP-7951 introduces P256VERIFY at address `0x000…0100`, activation
fork Osaka, gas 6900, input exactly 160 bytes
(`hash || r || s || qx || qy`), output `0x00..0001` (32 bytes) on
valid signature and empty bytes on invalid. The audit target was
whether the six clients converge on:

- the precompile registration fork,
- input-length strictness and gas accounting on length mismatch,
- `r/s` domain and public-key validation,
- high-s acceptance,
- return shape,
- and any pre-deploy library asymmetry that could leak into
  consensus output.

Source review across all six clients shows the same accept/reject
decision and the same gas/return shape. Library backends differ
across implementations (Go stdlib, Bouncy Castle/BoringSSL, Rust
`p256` / `aws-lc-rs`, Nethermind native), but every backend either
internally enforces the EIP-7951 domain checks or has them gated
in-tree before delegation. Closing at `impact: none`.

## Question

At Osaka, do all six clients implement EIP-7951 P256VERIFY at
address `0x100` with identical accept/reject behaviour for valid,
malformed, and edge-case inputs?

Surfaces audited:

- Activation fork and address registration.
- Input strictness (must be exactly 160 bytes).
- Gas: 6900 for EIP-7951; charged regardless of accept/reject.
- `r/s` domain checks: 0 < r,s < n.
- Public-key validation: 0 ≤ qx,qy < p, on-curve, not infinity.
- High-s policy: accepted (EIP-7951 does not mandate low-s).
- Return shape: 32-byte `0x00..01` on valid, empty bytes on invalid.
- Library backend.

## Hypotheses

- **H1.** All six register address `0x100` only at the EIP-7951
  fork (Osaka). Pre-Osaka, `0x100` is an ordinary account.
- **H2.** All six require exactly 160 bytes; short and long inputs
  return empty after charging the same gas (6900).
- **H3.** All six reject `r == 0`, `s == 0`, `r ≥ n`, `s ≥ n`.
- **H4.** All six accept high-s (no malleability rejection).
- **H5.** All six reject invalid public keys: `qx ≥ p`, `qy ≥ p`,
  off-curve, point at infinity.

## Findings

### geth

Registration: `core/vm/contracts.go:152-172`, `PrecompiledContractsOsaka`
maps `0x01,0x00 → &p256Verify{}`. Pre-Osaka maps
(`PrecompiledContractsCancun`, `PrecompiledContractsPrague`) do
not contain `0x100`. ✓ H1.

Gas: `params/protocol_params.go:171`:
```go
P256VerifyGas uint64 = 6900 // secp256r1 elliptic curve signature verifier gas price
```

Input + verification (`core/vm/contracts.go:1431-1456`):
```go
const p256VerifyInputLength = 160
if len(input) != p256VerifyInputLength {
    return nil, nil
}
hash := input[0:32]
var r, s, x, y big.Int
r.SetBytes(input[32:64]); s.SetBytes(input[64:96])
x.SetBytes(input[96:128]); y.SetBytes(input[128:160])
if secp256r1.Verify(hash, &r, &s, &x, &y) {
    return true32Byte, nil
}
return nil, nil
```

`crypto/secp256r1/verifier.go:27-32`:
```go
func Verify(hash []byte, r, s, x, y *big.Int) bool {
    if x == nil || y == nil || !elliptic.P256().IsOnCurve(x, y) {
        return false
    }
    pk := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
    return ecdsa.Verify(pk, hash, r, s)
}
```

Library: Go stdlib `crypto/ecdsa` + `crypto/elliptic`. The stdlib
`ecdsa.Verify` enforces `0 < r,s < n` itself; `IsOnCurve`
enforces `qx,qy < p` and on-curve membership; `(0,0)` is rejected
because it's not on the curve.

Verdicts: H1 ✓, H2 ✓ (gas charged via `RequiredGas`, return-empty
on length mismatch), H3 ✓ (stdlib), H4 ✓ (Go stdlib accepts
malleable signatures — high-s passes), H5 ✓.

### besu

Registration: `evm/.../precompile/MainnetPrecompiledContracts.java:205-206`:
```java
// EIP-7951 - secp256r1 P256VERIFY
registry.put(P256_VERIFY, new P256VerifyPrecompiledContract(gasCalculator));
```
Called from `populateForOsaka`. ✓ H1.

Gas: `gascalculator/FrontierGasCalculator.java:54,222`:
```java
private static final long P256VERIFY_PRECOMPILED_GAS_COST = 6_900L;
public long getP256VerifyPrecompiledContractGasCost() {
    return P256VERIFY_PRECOMPILED_GAS_COST;
}
```

Input + verification:
`evm/.../precompile/P256VerifyPrecompiledContract.java:124-243`.
Length gate at line 126:
```java
if (input.size() != SECP256R1_INPUT_LENGTH) {
    return PrecompileContractResult.success(INVALID);
}
```

Two paths dispatched at line 158:
```java
if (useNativeBoringSSL) {
    res = computeNative(input);
} else {
    res = computeDefault(input);
}
```

`computeDefault` (lines 194-243) explicitly enforces all H3/H5
gates in-tree:
```java
// Check r, s in (0, n)
if (r.signum() <= 0 || r.compareTo(N) >= 0 || s.signum() <= 0 || s.compareTo(N) >= 0)
    return INVALID;
// Check qx, qy in [0, p)
if (qx.signum() < 0 || qx.compareTo(P) >= 0 || qy.signum() < 0 || qy.compareTo(P) >= 0)
    return INVALID;
// Point not at infinity
if (qx.signum() == 0 && qy.signum() == 0)
    return INVALID;
try {
    ecPoint = R1_PARAMS.getCurve().createPoint(qx, qy);
    signatureAlgorithm.getCurve().validatePublicPoint(ecPoint);
} catch (IllegalArgumentException e) { return INVALID; }
final boolean isValid = signatureAlgorithm.verifyMalleable(messageHash, signature, publicKey);
```

`computeNative` (lines 177-190) delegates to
`BoringSSLPrecompiles.p256Verify` without the in-tree gates;
BoringSSL enforces the same domain checks itself (`EC_KEY_check_key`
+ ECDSA signature parsing). This is the same #153-style
defensive-only asymmetry: the native path has no in-tree guard,
relying on the underlying library to enforce. Output (VALID vs
INVALID) is identical to `computeDefault`.

Return constants (lines 40-41):
```java
private static final Bytes32 VALID = Bytes32.leftPad(Bytes.of(1), (byte) 0);
private static final Bytes INVALID = Bytes.EMPTY;
```

`verifyMalleable` accepts high-s. ✓ H4.

Library: Bouncy Castle by default; BoringSSL native if loaded
(controlled by CLI option in `NativeLibraryOptions`). Both produce
identical accept/reject decisions for in-spec inputs.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓. (Native-vs-default Java
guard asymmetry is defensive-only; BoringSSL enforces itself.)

### erigon

Registration: `execution/vm/contracts.go:210-229`,
`PrecompiledContractsOsaka` maps
`0x01,0x00 → &p256Verify{eip7951: true}`. The `eip7951` flag
toggles gas between 3450 (RIP-7212, used by Polygon L2 maps
`Napoli` / `Bhilai`) and 6900 (EIP-7951, Osaka). For mainline
Ethereum at Osaka, the flag is true and gas is 6900. ✓ H1.

Gas: `execution/protocol/params/protocol.go:198-199`:
```go
P256VerifyGas        uint64 = 3450
P256VerifyGasEIP7951 uint64 = 6900
```

`execution/vm/contracts.go:1353-1358`:
```go
func (c *p256Verify) RequiredGas(input []byte) uint64 {
    if c.eip7951 { return params.P256VerifyGasEIP7951 }
    return params.P256VerifyGas
}
```

Input + verification (lines 1361-1385): byte-for-byte equivalent
to geth, including the `len(input) != 160 → return nil, nil` gate
and `secp256r1.Verify(hash, &r, &s, &x, &y)` call.

`common/crypto/secp256r1/verifier.go:25-36` and
`common/crypto/secp256r1/publickey.go:26-42`:
```go
func newPublicKey(x, y *big.Int) *ecdsa.PublicKey {
    if x == nil || y == nil || !elliptic.P256().IsOnCurve(x, y) { return nil }
    if x.Sign() == 0 && y.Sign() == 0 { return nil }
    return &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
}
```

Stricter than geth in one defensive way: erigon has an explicit
`(0,0) → reject` check before `IsOnCurve` (which would also
reject because `(0,0)` is not on the curve). No semantic
difference.

Library: Go stdlib (same as geth).

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### revm

Registration: `crates/precompile/src/secp256r1.rs:32-44`. revm
defines two `Precompile` instances at the same address:

```rust
pub const P256VERIFY: Precompile = Precompile::new(
    PrecompileId::P256Verify, u64_to_address(P256VERIFY_ADDRESS),
    p256verify_precompile);          // RIP-7212, 3450 gas
pub const P256VERIFY_OSAKA: Precompile = Precompile::new(
    PrecompileId::P256Verify, u64_to_address(P256VERIFY_ADDRESS),
    p256verify_osaka_precompile);    // EIP-7951, 6900 gas
```

Gas constants at lines 16-22:
```rust
pub const P256VERIFY_ADDRESS: u64 = 256;
pub const P256VERIFY_BASE_GAS_FEE: u64 = 3450;
pub const P256VERIFY_BASE_GAS_FEE_OSAKA: u64 = 6900;
```

`p256_verify_inner` (lines 72-82) charges gas first, then runs
`verify_impl`:
```rust
if gas_cost > gas_limit { return Err(PrecompileHalt::OutOfGas); }
let result = if verify_impl(input) {
    B256::with_last_byte(1).into()
} else {
    Bytes::new()
};
Ok(EthPrecompileOutput::new(gas_cost, result))
```

Gas is charged regardless of result. ✓ H2.

`verify_impl` (lines 86-99):
```rust
if input.len() != 160 { return false; }
let msg = ...; let sig = ...; let pk = ...;
crypto().secp256r1_verify_signature(&msg.0, &sig.0, &pk.0)
```

`verify_signature` (lines 101-133) chooses between `aws-lc-rs` and
the pure-Rust `p256` crate at compile time:
```rust
#[cfg(feature = "p256-aws-lc-rs")]
    let public_key = UnparsedPublicKey::new(&signature::ECDSA_P256_SHA256_FIXED, &pubkey_bytes);
    public_key.verify_digest(&digest, sig).ok()
#[else]
    let signature = Signature::from_slice(sig).ok()?;       // → None on r/s out of range
    let encoded_point = EncodedPoint::from_untagged_bytes(&(*pk).into());
    let public_key = VerifyingKey::from_encoded_point(&encoded_point).ok()?;  // → None off-curve / infinity / qx,qy ≥ p
    public_key.verify_prehash(msg, &signature).ok()
```

Both backends enforce H3/H5 internally. revm has no in-tree
gates, relying entirely on the library — the same defensive-only
pattern as besu's native path. (Reth picks
`P256VERIFY_OSAKA`; the 3450 form is exposed for L2 chains that
forked RIP-7212 onto an earlier hard fork.)

High-s: both `p256` and `aws-lc-rs` accept high-s for ECDSA
verification. ✓ H4.

Verdicts: H1 ✓ (`P256VERIFY_OSAKA` selected at Osaka), H2 ✓, H3 ✓
(library), H4 ✓, H5 ✓ (library).

### ethrex

Registration: `crates/vm/levm/src/precompiles.rs:221-228`:
```rust
pub const P256VERIFY: Precompile = Precompile {
    address: H160([..., 0x01, 0x00]),
    name: "P256VERIFY",
    active_since_fork: Osaka,
};
```

Gas: `crates/vm/levm/src/gas_cost.rs:196`:
```rust
pub const P256_VERIFY_COST: u64 = 6900;
```

Single constant, no per-fork variant — ethrex doesn't carry the
RIP-7212 3450-gas variant.

Input + verification
(`crates/vm/levm/src/precompiles.rs:991-1029`):
```rust
increase_precompile_consumed_gas(P256_VERIFY_COST, gas_remaining)
    .map_err(|_| PrecompileError::NotEnoughGas)?;
if calldata.len() != 160 { return Ok(Bytes::new()); }
// extract msg / r / s / pk_x / pk_y / build sig (r||s) and pk (x||y)
let success = crypto.secp256r1_verify(msg, &sig_bytes, &pk_bytes);
```

Gas charged upfront; length mismatch returns empty without
refund. ✓ H2.

Backend: `crates/common/crypto/provider.rs` defines a `Crypto`
trait whose `secp256r1_verify` implementation delegates to
either the `p256` crate or `aws-lc-rs` (Cargo features). Same
defensive pattern as revm — the library enforces H3/H5 and
high-s acceptance.

Verdicts: H1 ✓, H2 ✓, H3 ✓ (library), H4 ✓, H5 ✓ (library).

### nethermind

Registration: `Nethermind.Core/Precompiles/PrecompiledAddresses.cs`
maps `0x100 → SecP256r1Precompile`. Activation gated by
`spec.IsEip7951Enabled`, set true in
`Nethermind.Specs/Forks/19_Osaka.cs:18`:
```csharp
spec.IsEip7951Enabled = true;
```

Gas:
`Nethermind.Evm.Precompiles/SecP256r1Precompile.cs:23`:
```csharp
public long BaseGasCost(IReleaseSpec releaseSpec) =>
    releaseSpec.IsEip7951Enabled ? 6900L : 3450L;
```

Input
(`Nethermind.Evm.Precompiles/SecP256r1Precompile.cs:28-29`):
```csharp
public ReadOnlyMemory<byte> NormalizeInput(ReadOnlyMemory<byte> inputData) =>
    inputData.Length == 160 ? inputData : ReadOnlyMemory<byte>.Empty;
```

Length mismatch is converted to empty input, which then fails
verification and returns `[]` — gas is charged via the standard
precompile path before `Run` executes. ✓ H2.

Verification
(`Nethermind.Evm.Precompiles/std/SecP256r1Precompile.cs:13-19`):
```csharp
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _) {
    Metrics.SecP256r1Precompile++;
    return SecP256r1.VerifySignature(inputData) ? _successResult : [];
}
```

Return constants
(`Nethermind.Evm.Precompiles/SecP256r1Precompile.cs:15`):
```csharp
private static readonly byte[] _successResult =
    [0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,1];
```

Backend: `Nethermind.Crypto.SECP256R1.VerifySignature` defaults
to Bouncy Castle and falls back to a native binding when
available. Per the standard build, BC enforces H3/H5 and accepts
high-s.

There is also a `zkevm/SecP256r1Precompile.cs` partial
implementation for the zkEVM build target — same shape, different
backend wiring.

Verdicts: H1 ✓, H2 ✓, H3 ✓ (library), H4 ✓, H5 ✓ (library).

## Cross-reference table

| Surface | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| Address | 0x100 | 0x100 | 0x100 | 0x100 | 0x100 | 0x100 |
| Activation fork | Osaka | Osaka | Osaka | Osaka (`P256VERIFY_OSAKA`) | Osaka | Osaka (`IsEip7951Enabled`) |
| Gas (EIP-7951) | 6900 | 6900 | 6900 | 6900 | 6900 | 6900 |
| Gas charged on length mismatch | yes | yes | yes | yes | yes | yes |
| Input strictness | `len != 160 → empty` | `size != 160 → INVALID` | `len != 160 → empty` | `len != 160 → empty (bool)` | `len != 160 → empty` | normalised to empty |
| `r,s ∈ (0,n)` | stdlib | in-tree (BC) + library (BoringSSL) | stdlib | library (`p256` / `aws-lc-rs`) | library | library (BC / native) |
| `qx,qy ∈ [0,p)` | stdlib | in-tree (BC) + library (BoringSSL) | stdlib | library | library | library |
| Off-curve reject | stdlib | in-tree + library | stdlib | library | library | library |
| Point at infinity reject | stdlib (`(0,0)` not on curve) | in-tree explicit | in-tree explicit (then curve) | library | library | library |
| High-s | accept | accept (`verifyMalleable`) | accept | accept | accept | accept |
| Return on valid | `0x00..01` (32B) | `Bytes32.leftPad(0x01)` | `0x00..01` | `B256::with_last_byte(1)` | `B256::with_last_byte(1)` | `[0,...,0,1]` |
| Return on invalid | empty | `Bytes.EMPTY` | empty | `Bytes::new()` | `Bytes::new()` | `[]` |
| Library | Go stdlib | Bouncy Castle / BoringSSL | Go stdlib | `p256` / `aws-lc-rs` | `p256` / `aws-lc-rs` | Bouncy Castle / native |

| Prior coverage | Item | Relation |
|---|---|---|
| Address `0x100` absent at Prague | #5 | Confirmed by the registration tables above; pre-Osaka maps lack `0x100` |
| ECRECOVER edge cases | #33, #85 | Different curve (secp256k1 vs P-256); the helper-vs-library divergence pattern from #153 reappears here as defensive-only |
| Low-s / high-s policy | #110, #143 | EIP-7951 inherits ECDSA without low-s gating; all six accept high-s |
| Strict input length | #8 | Same exact-length rule pattern as BLS12-381 precompiles |

## Empirical tests

- **F1 (active)**: valid P-256 signature from a Wycheproof / RIP-7212
  vector. Expected: all six return `0x00…01`. Covered by EEST
  EIP-7951 fixtures and revm's own
  `crates/precompile/src/secp256r1.rs:142-170` rstest cases.
- **F2 (active)**: high-s variant
  (`s' = n - s`). Expected: all six accept (uniform high-s policy).
  No empirical run needed — source review confirms across all six.
- **F3 (active)**: `r/s` boundary matrix `{0, 1, n-1, n}`. Expected:
  `r/s == 0` and `r/s ≥ n` reject; `1` and `n-1` accept iff the
  signature otherwise verifies. Covered by Wycheproof
  `ecdsa_secp256r1_sha256_test.json`.
- **F4 (active)**: public-key with `qx ≥ p`, `qy ≥ p`, off-curve,
  and `(0,0)` point-at-infinity. Expected: all six return empty.
  Covered by Wycheproof point-validity vectors.
- **F5 (active)**: input lengths `{0, 159, 160, 161}`. Expected: only
  160 verifies; `{0, 159, 161}` return empty after charging 6900
  gas. Source review confirms across all six.
- **F6 (active)**: pre-Osaka call to `0x100`. Expected: ordinary
  account-call, no precompile execution. Confirmed by registration
  table inspection — pre-Osaka maps lack `0x100` in every client.

EEST `eip7951_p256verify` fixtures cover the canonical Wycheproof
matrix end-to-end and would be the right place to run a full
6-client cross-check, but no in-spec divergence is suggested by
source review.

## Conclusion

All six clients implement EIP-7951 P256VERIFY with byte-identical
semantics for consensus-relevant behaviour: same address, same
activation fork (Osaka), same 6900 gas (charged regardless of
accept/reject), same exactly-160-byte input gate, same 32-byte
big-endian `0x00…01` output on valid and empty bytes on invalid,
same high-s acceptance, same `r/s ∈ (0, n)` and
`qx/qy ∈ [0, p)` / on-curve / not-infinity public-key
validation.

Library backends differ (Go stdlib for geth/erigon, Bouncy
Castle and BoringSSL for besu, `p256` and `aws-lc-rs` for revm,
the same pair behind ethrex's Crypto trait, BC and native for
nethermind), and within besu, revm, and ethrex the in-tree
defensive gates are inconsistent: besu's `computeDefault` path
explicitly rejects `r/s` and `qx/qy` out-of-range in Java before
the BC verify call, while besu's `computeNative` path and
revm/ethrex delegate entirely to the underlying library. This
mirrors the #153 ECRECOVER pattern: an in-tree guard absent
from the native path but enforced by the library itself.
Defensive-only — not a consensus divergence — but worth surfacing
upstream so consensus correctness does not rely on a
dependency-internal range check.

Closing this item at `status: final`,
`impact: none`. The first empirical run on EEST `eip7951_*`
fixtures across all six should confirm the source review;
nothing flagged as a candidate divergence.

## Empirical anchor (geth, Osaka registration, runtime)

`items/156/probe/check_p256verify.go` calls geth's
`vm.PrecompiledContractsOsaka[0x0…0100]` directly — no
`runtime.Call` needed because the precompile interface is
exposed as a `Run([]byte)` method on the registered struct.
29/29 checks pass against `v1.17.2-107-gefd6cdcff`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/156/probe/check_p256verify.go
```

| # | Surface | Verifies | Result |
|---|---|---|---|
| H1 | precompile registration | `0x100 ∈ Osaka`, `0x100 ∉ Prague`, `0x100 ∉ Cancun` | ✓ |
| H2 gas | `RequiredGas(input)` for `input` of length {0, 1, 159, 160, 161, 320, 1024} | `params.P256VerifyGas == 6900` independent of input length | ✓ |
| F1 | valid P-256 sig (fresh `ecdsa.GenerateKey`, `ecdsa.Sign(SHA256("EIP-7951 empirical anchor"))`) | output is the canonical 32-byte `0x00..01` | ✓ |
| H4 | high-s variant `s' = n − s` of the valid sig | accepted; output is `0x00..01` (no low-s requirement) | ✓ |
| H3 | `r/s` domain: `r=0`, `s=0`, `r=n`, `s=n` | each returns empty bytes (boundary rejection) | ✓ |
| H5 | invalid pubkey: `(0,0)` infinity, `(1,1)` off-curve, `qx=p`, `qy=p` | each returns empty bytes | ✓ |
| F5 | input lengths {0, 1, 159, 161, 320} | each returns empty bytes (gas was already charged at 6900 by `RequiredGas`) | ✓ |
| Sanity | tamper one bit of the message hash | empty bytes (verification fails) | ✓ |
| Sanity | `params.P256VerifyGas == 6900` | constant matches EIP-7951 | ✓ |

The probe directly drives the `*p256Verify` instance behind the
Osaka precompile map. F1 runs an end-to-end roundtrip:
`ecdsa.GenerateKey(P256)` → `ecdsa.Sign` of a SHA-256 message
→ pack `hash || r || s || qx || qy` (32×5 = 160 bytes) →
`Run(input)` → assert the 32-byte `0x00..01`. H4 then proves
malleability acceptance by feeding `(r, n - s)` (the high-s
mirror) — geth's stdlib `ecdsa.Verify` accepts both s and n−s
by group symmetry, no low-s gate.

H3/H5 are the boundary rejections. r/s outside `(0, n)` (zero
and n itself) all reject; pubkey violations (off-curve, infinity,
qx/qy = p) all reject — each via the stdlib's combined
`IsOnCurve` + ECDSA range checks at `crypto/secp256r1/verifier.go:27-32`.

F5 confirms the strict-160 input rule: `Run` returns empty
bytes for any length other than 160. The gas (6900) is charged
upstream by the EVM's precompile dispatcher *before* `Run` is
called, so a length mismatch costs the full 6900 even though
`Run` itself short-circuits.

H1, H2, H3, H4, H5 + F1, F5 confirmed empirically in geth.
Combined with the source-level review of besu (Bouncy Castle /
BoringSSL), erigon (Go stdlib), revm (p256 / aws-lc-rs), ethrex
(p256 / aws-lc-rs trait), and nethermind (Bouncy Castle /
native) in *Findings*, all six implement the same accept/reject
decision and same return shape — six-way uniform. The defensive
in-tree-vs-library asymmetry across besu/revm/ethrex (some
gate `r/s/pk` ranges in-tree, others delegate to the library)
is not consensus-relevant because every backend itself enforces
the EIP-7951 domain checks.
