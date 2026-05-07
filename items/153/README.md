---
status: final
impact: none
main_md_summary: All six clients are uniform across ECRECOVER, EIP-7702 authority, and tx-sender recovery. Besu's native ECRECOVER lacks an in-tree recId gate but the underlying libsecp256k1 JNI shim enforces recId in {0,1} itself, so there is no consensus divergence.
last_update: 2026-05-07
builds_on: [4, 33, 85, 110, 111, 119, 126, 128, 143]
eips: [EIP-2, EIP-155, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 153: secp256k1 recovery backend edge cases at Prague

## Summary

Prior items covered ECRECOVER padding (#4, #33, #85), tx signature
validity rules (#119, #126, #128), and EIP-7702 authorization
recovery semantics (#110, #111, #143). The remaining gap is the raw
secp256k1 recovery backend surface: native and fallback libraries can
expose subtly different behavior for inputs that are mathematically
recoverable but EIP-invalid (e.g. `v ∈ {29, 30}` mapping to
libsecp256k1 `recid ∈ {2, 3}`, or unusual byte values that survive
the 31-zero upper-bytes gate).

Source-level review of all six clients shows that ECRECOVER `v`,
EIP-7702 authority, and tx-sender recovery surfaces are uniform with
one apparent exception: Besu's
`ECRECPrecompiledContract.computeK1Native` path passes
`safeInput.get(63) - V_BASE` to `LibSecp256k1JNI.ecrecover` with no
explicit `recId ∈ {0, 1}` guard, while every other recovery callsite
in the repo (including Besu's `computeDefault` path) does enforce
that range.

A direct probe of Besu's bundled JNI shim
(`probe/Probe.java` in this item) resolves the open question: the
upstream `besu-native-secp256k1` shim itself rejects every
`recId ∉ {0, 1}` with `STATUS_ERROR` and the diagnostic
`"recoveryId N must be either 0 or 1"`. Both Besu paths therefore
agree with the other five clients on every `v` value, and the
absent Java-side guard at `computeK1Native` is defensive-only.

## Question

Do all six clients reject the same secp256k1 edge cases across
ECRECOVER, EIP-7702 authorization recovery, and transaction sender
recovery — and does Besu's native ECRECOVER backend agree with its
default backend?

## Hypotheses

- **H1.** All six ECRECOVER paths return empty for `v` outside
  `{27, 28}`. Besu's native JNI path is the highest-priority check
  because the explicit `recId in {0,1}` guard is absent.
- **H2.** All six reject `r == 0`, `s == 0`, `r >= n`, `s >= n` at
  every consensus recovery callsite.
- **H3.** ECRECOVER accepts high-`s` signatures uniformly, while tx
  signatures and EIP-7702 auth signatures reject high-`s` uniformly
  (low-s rule, EIP-2).
- **H4.** Recovery failures are non-mutating: invalid EIP-7702 auth
  tuples are skipped without warming the authority or changing state.
- **H5.** Native vs fallback build configuration does not change any
  consensus-visible accept/reject decision.

## Findings

### geth

ECRECOVER (`core/vm/contracts.go:291-320`, `(c *ecrecover) Run`):
strict gate via `bitutil.TestBytes(input[32:63])` for upper-31-byte
zero check, then `crypto.ValidateSignatureValues(v, r, s, false)` with
`v := input[63] - 27`. `ValidateSignatureValues` lives at
`crypto/crypto.go:240-251` and enforces

```
r >= 1, s >= 1
r < secp256k1N, s < secp256k1N
v == 0 || v == 1
homestead → s <= secp256k1halfN  (low-s)
```

The ECRECOVER call passes `homestead=false`, so high-`s` is accepted
at the precompile (matches H3).

EIP-7702 authority recovery
(`core/types/tx_setcode.go:121-142`, `Authority`): same
`ValidateSignatureValues` helper but with `homestead=true`, so r/s
bounds, `v ∈ {0, 1}`, and low-s are all enforced. Recovery failure
returns `(common.Address{}, ErrInvalidSig)` and the caller skips the
tuple without state mutation.

Tx sender recovery uses the same `crypto.Ecrecover` against the
chain-rule-specific signer; legacy tx EIP-155 `v` normalization is
handled in `Sender`/`Hash` derivations covered in items #128 and
#119.

Backend: `crypto/signify_cgo` (libsecp256k1 vendored at
`crypto/secp256k1/libsecp256k1/`) and `crypto/signify_nocgo`
(`btcec`-based). Both return `error` on out-of-range recid; geth
masks the error to `nil, nil` (empty output) at the precompile, so
the backend choice cannot diverge consensus output.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### besu

ECRECOVER:
`evm/src/main/java/org/hyperledger/besu/evm/precompile/ECRECPrecompiledContract.java`.
Two backend paths dispatched at `:119`:

```java
if (signatureAlgorithm.isNative() && isK1PrecompileSpecificNativeAvailable()) {
    resultBytes = computeK1Native(safeInput);
} else {
    resultBytes = computeDefault(safeInput);
}
```

- Both paths share the upper-31-byte zero gate at `:88`
  (`safeInput.slice(32, 31).isZero() == false → return empty`).
- `computeDefault` (`:168-196`) constructs a `SECPSignature` via
  `signatureAlgorithm.createSignature(r, s, (byte) recId)`, which
  routes to
  `crypto/algorithms/.../SECPSignature.java:75-85`:
  ```java
  if (recId != 0 && recId != 1) {
      throw new IllegalArgumentException(
          "Invalid 'recId' value, should be 0 or 1 but got " + recId);
  }
  ```
  The catch at `ECRECPrecompiledContract:193-195` swallows that and
  returns `Bytes.EMPTY`. So the default path enforces `recId ∈ {0, 1}`.
- `computeK1Native` (`:149-166`) does **not** gate `recId`:
  ```java
  final int recId = safeInput.get(63) - V_BASE;          // V_BASE = 27
  final byte[] sigBytes = safeInput.slice(64, 64).toArrayUnsafe();
  final LibSecp256k1JNI.ECRecoverResult ecres =
      LibSecp256k1JNI.ecrecover(messageHash.toArrayUnsafe(), sigBytes, recId);
  if (!(ecres.status() == 0) || ecres.publicKey().isEmpty()) {
      return Bytes.EMPTY;
  } else { ... }
  ```
  The recovered byte is widened to int via Java's signed-byte
  arithmetic. For `input[63] ∈ {29, 30}`, `recId ∈ {2, 3}` — both
  are valid libsecp256k1 `recid` values that
  `secp256k1_ecdsa_recover` will accept and recover non-canonical
  pubkeys for. The shim's source lives in the
  `besu-native-secp256k1` Maven artifact (gradle coordinates
  `org.hyperledger.besu:secp256k1:1.5.0`), not in this repo, so
  the question of whether the shim adds its own range check has to
  be answered empirically — see `probe/Probe.java` and `probe/run.sh`
  in this item.

  The probe loads the bundled `LibSecp256k1JNI` directly from
  besu's gradle cache, primes the curve library so the shim's
  `NEEDED libsecp256k1.so.2` resolves, takes a known-good signature
  from besu's own `ECRECPrecompiledContractTest` parameter set
  (vector at line 49–50, `v = 0x1b`, expected
  `0x0c65a9d9ffc02c7c99e36e32ce0f950c7804ceda`), and sweeps `recId`
  over `{-128, -28, -27, -1, 0, 1, 2, 3, 4, 5, 27, 28, 100, 255,
  Integer.MAX_VALUE, Integer.MIN_VALUE}`. Result: every `recId`
  value outside `{0, 1}` returns `status = STATUS_ERROR` with
  `error = "recoveryId N must be either 0 or 1"`; only
  `recId = 0` and `recId = 1` succeed. Verbatim probe output is in
  `Findings → besu` below the Java-side review.

  Conclusion: the shim enforces `recId ∈ {0, 1}` itself, so
  Besu's native and default ECRECOVER paths agree on every `v`,
  and there is no consensus divergence. The missing Java-side
  guard at `computeK1Native` is defensive-only — worth surfacing
  upstream because consensus correctness should not rely on a
  dependency-internal range check, but not a bug today.

EIP-7702 authority recovery: `CodeDelegation.authorizer()`
(`ethereum/core/.../CodeDelegation.java:121-130`) explicitly gates
`recId ∈ {0, 1}`:
```java
if (signature.getRecId() > 1 || signature.getRecId() < 0) {
    return Optional.empty();
}
```
`CodeDelegationProcessor.processCodeDelegation`
(`ethereum/core/.../CodeDelegationProcessor.java:104-119`) further
rejects `nonce == 2^64-1` and `s > halfCurveOrder` (low-s) before
calling `authorizer()`, then skips the tuple on `Optional.empty()`
without warming. Matches H3, H4.

Tx sender recovery: `MainnetTransactionValidator.java:361-367`
checks `disallowSignatureMalleability && s > halfCurveOrder` for
post-Homestead transactions.

Probe output (verbatim, after building Besu so the shim is in
`~/.gradle/caches`; identical on x86-64 / glibc-2.40 / OpenJDK 21):

```
recId        status   verdict   publicKey/error
------       ------   -------   ---------------
-128         2        ERROR     "recoveryId -128 must be either 0 or 1"
-28          2        ERROR     "recoveryId -28 must be either 0 or 1"
-27          2        ERROR     "recoveryId -27 must be either 0 or 1"
-1           2        ERROR     "recoveryId -1 must be either 0 or 1"
0            0        SUCCESS   0x5e2e0dbe...62f → 0x0c65a9d9ffc02c7c99e36e32ce0f950c7804ceda
1            0        SUCCESS   0xf9f507f9...bb0 → 0x9fe39a719b8991ecb82b5c3148be313acfd0610d
2            2        ERROR     "recoveryId 2 must be either 0 or 1"
3            2        ERROR     "recoveryId 3 must be either 0 or 1"
4            2        ERROR     "recoveryId 4 must be either 0 or 1"
5            2        ERROR     "recoveryId 5 must be either 0 or 1"
27           2        ERROR     "recoveryId 27 must be either 0 or 1"
28           2        ERROR     "recoveryId 28 must be either 0 or 1"
100          2        ERROR     "recoveryId 100 must be either 0 or 1"
255          2        ERROR     "recoveryId 255 must be either 0 or 1"
2147483647   2        ERROR     "recoveryId 2147483647 must be either 0 or 1"
-2147483648  2        ERROR     "recoveryId -2147483648 must be either 0 or 1"
```

`recId = 0` recovers the address documented in besu's own test
fixture; `recId = 1` recovers a different mathematically-valid
public key (the precompile only ever passes 0 or 1 because
`v ∈ {27, 28}` is gated upstream of `computeK1Native` for
non-native, but not for native — yet the shim still enforces this
itself). Every other `recId` is rejected at the JNI boundary.

Verdicts: H1 ✓ (defensive-only missing Java-side guard, JNI gate
intact), H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### erigon

ECRECOVER (`execution/vm/contracts.go:325-354`, `(c *ecrecover) Run`):
mirrors geth's structure with the project's own
`crypto.TransactionSignatureIsValid`
(`common/crypto/crypto.go:287-298`):
```go
if r.IsZero() || s.IsZero() { return false }
if !allowPreEip2s && s.Gt(secp256k1halfN) { return false }
return r.Lt(&secp256k1N) && s.Lt(&secp256k1N) && (v == 0 || v == 1)
```
The precompile passes `allowPreEip2s=true`, so high-s is accepted at
ECRECOVER. EIP-7702 authority and tx-sender callsites (covered in
#143, #128) call the same helper with `allowPreEip2s=false`, which
enforces low-s.

Backend: erigon links to the same Go libsecp256k1 wrapper as geth.
Behavioral parity with geth is therefore expected for in-range
inputs; out-of-range inputs are pre-rejected by the helper, so the
backend never sees `recid ∉ {0, 1}`.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### revm

ECRECOVER (`crates/precompile/src/secp256k1.rs:35-56`,
`ec_recover_run`): explicit byte-level gate before any backend call:
```rust
if !(input[32..63].iter().all(|&b| b == 0) && matches!(input[63], 27 | 28)) {
    return Ok(EthPrecompileOutput::new(ECRECOVER_BASE, Bytes::new()));
}
let recid = input[63] - 27;     // recid ∈ {0, 1}
let res = crypto().secp256k1_ecrecover(&sig.0, recid, &msg.0).ok();
```
The match arm `27 | 28` rejects everything outside `{27, 28}` before
the `recid` byte is constructed. r/s bounds are enforced by the
underlying recover routine (rejects on failure → `None` → empty
output). High-s is accepted at ECRECOVER (no half-N check on this
path).

Backend: same module dispatches between `bitcoin_secp256k1` (cfg
feature `secp256k1`) and `k256` based on Cargo features
(`crates/precompile/src/secp256k1.rs:65-72`). Both backends are
called only with `recid ∈ {0, 1}` thanks to the upstream gate, so
H5 holds for ECRECOVER irrespective of feature selection.

EIP-7702 authority recovery: revm delegates to alloy via
`crates/context/interface/src/transaction/alloy_types.rs:20-23`:
```rust
impl AuthorizationTr for SignedAuthorization {
    fn authority(&self) -> Option<Address> {
        self.recover_authority().ok()
    }
    ...
}
```
`recover_authority` lives in the upstream `alloy-eip7702` crate and
enforces `s` low-half-order, `r/s` bounds, and `y_parity ∈ {0, 1}`
per EIP-7702; failure → `None`, which
`crates/handler/src/pre_execution.rs:264-265` turns into a skipped
tuple with no journal mutation. Matches H3, H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### ethrex

ECRECOVER (`crates/vm/levm/src/precompiles.rs:456-504`, `ecrecover`):
explicit value match on the v-word before backend dispatch:
```rust
let recid_byte: u8 = match u8::try_from(u256_from_big_endian(raw_v)) {
    Ok(27) => 0,
    Ok(28) => 1,
    _ => return Ok(Bytes::new()),
};
...
let pk_hash = match crypto.secp256k1_ecrecover(&sig, recid_byte, &msg_hash) {
    Ok(h) => h,
    Err(_) => return Ok(Bytes::new()),
};
```
Treats the v-word as a U256, so any non-zero upper byte makes the
`u8::try_from` fail and falls through to empty. Backend invoked with
`recid_byte ∈ {0, 1}` only.

EIP-7702 authority recovery
(`crates/vm/levm/src/utils.rs:205-238`, `eip7702_recover_address`):
```rust
if auth_tuple.s_signature > *SECP256K1_ORDER_OVER2
    || U256::zero() >= auth_tuple.s_signature { return Ok(None); }
if auth_tuple.r_signature > *SECP256K1_ORDER
    || U256::zero() >= auth_tuple.r_signature { return Ok(None); }
if auth_tuple.y_parity != U256::one() && auth_tuple.y_parity != U256::zero()
    { return Ok(None); }
```
Enforces low-s, r/s upper bound, and `y_parity ∈ {0, 1}` strictly,
matching H2/H3. Caller at
`crates/vm/levm/src/utils.rs:304` skips the tuple on `None` without
warming or state mutation, matching H4.

Backend: ethrex's `Crypto` trait
(`crates/crypto/src/lib.rs`) dispatches to `k256` via the
`secp256k1_ecrecover` provider. No alternate backend in tree.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### nethermind

ECRECOVER:
`src/Nethermind/Nethermind.Evm.Precompiles/ECRecoverPrecompile.cs:57-74`:
```csharp
ReadOnlySpan<byte> vBytes = inputDataSpan.Slice(32, 32);
if (!Bytes.AreEqual(_zero31, vBytes[..31])) return Empty;
byte v = vBytes[31];
if (v != 27 && v != 28) return Empty;
...
byte recoveryId = Signature.GetRecoveryId(v);
return Recover(signature, recoveryId, message);
```
Explicit `v ∈ {27, 28}` check; `recoveryId` is `v - 27` so always
`∈ {0, 1}` by the time `Recover` runs.

The `Recover` partial method
(`src/Nethermind/Nethermind.Evm.Precompiles/std/ECRecoverPrecompile.cs:16-34`)
delegates to `EthereumEcdsa.RecoverAddressRaw`, which uses
Nethermind's libsecp256k1 binding. Out-of-range r/s or recovery
failure surfaces as an empty result.

EIP-7702 authority recovery: covered in #143; uses Nethermind's
`AuthorizationTuple` validation which enforces r/s bounds, low-s,
and `y_parity ∈ {0, 1}` before the `EthereumEcdsa` recovery call.

Tx sender recovery: shares `EthereumEcdsa.RecoverAddress` with the
EIP-2 low-s gate enforced upstream in the transaction validator
(prior items).

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

## Cross-reference table

| Surface              | geth    | besu                                | erigon  | revm    | ethrex  | nethermind |
|----------------------|---------|-------------------------------------|---------|---------|---------|------------|
| ECRECOVER `v` gate   | strict  | strict (Java-default + JNI in native, no Java gate in native) | strict  | strict  | strict  | strict     |
| ECRECOVER r/s bounds | strict  | strict                              | strict  | strict  | strict  | strict     |
| ECRECOVER high-s     | accept  | accept                              | accept  | accept  | accept  | accept     |
| Tx low-s             | reject  | reject                              | reject  | reject  | reject  | reject     |
| Auth low-s           | reject  | reject                              | reject  | reject  | reject  | reject     |
| Auth `y_parity` gate | strict  | strict                              | strict  | strict  | strict  | strict     |
| Auth failure         | skip    | skip                                | skip    | skip    | skip    | skip       |

Besu's native ECRECOVER path lacks an explicit Java-side
`recId ∈ {0, 1}` check, but the underlying JNI shim enforces the
same range itself (probe in `probe/Probe.java`), so the effective
behavior matches the other five clients. The missing guard is
defensive-only.

| Surface | Prior coverage | Remaining gap |
|---|---|---|
| ECRECOVER `v` validation | #4, #33, #85 | Besu native vs default backend parity (this item) |
| EIP-7702 low-s | #110, #111, #143 | All callsites confirmed in source above |
| Typed tx sigHash | #119, #126 | Curve recovery confirmed strict above |
| Legacy tx sigHash | #128 | EIP-155 v normalization upstream of recovery |

## Empirical tests

- **F1** (run): JNI-direct sweep of `recId` against
  `LibSecp256k1JNI.ecrecover`. See `probe/Probe.java` and
  `probe/run.sh`. Result: every `recId ∉ {0, 1}` is rejected at
  the JNI boundary with `STATUS_ERROR` and a diagnostic string;
  the `recId = 0` case recovers the address documented in besu's
  own `ECRECPrecompiledContractTest` fixture. Confirms H1/H5 for
  Besu native.
- **F2** (not run, low priority): ECRECOVER with `s = n − s_low`
  high-s variant. Expected: all six recover an address (high-s
  accepted at ECRECOVER per H3). Source review already confirms
  uniform behavior; empirical confirmation would only repeat the
  existing #110/#111 ECRECOVER fixtures.
- **F3** (not run, low priority): EIP-7702 auth tuple with high-s.
  Expected: all six skip the tuple, no authority warming, no
  state change. Already covered by #143 fixtures.
- **F4** (not run, low priority): Legacy and typed tx signatures
  at `r/s` boundaries `{0, 1, n − 1, n}`. Expected: identical
  admit/reject decision across all six. Already covered by #128.

## Conclusion

All six clients are uniform on every recovery surface examined,
matching H1 through H5.

Besu's `ECRECPrecompiledContract` is internally asymmetric in
defensive structure: the default (Bouncy Castle) backend rejects
`recId ∉ {0, 1}` via `SECPSignature.create`, while the native
(libsecp256k1 JNI) backend passes the raw `safeInput.get(63) - 27`
integer through to `LibSecp256k1JNI.ecrecover` with no in-tree
gate. The empirical probe in `probe/Probe.java` shows the upstream
`besu-native-secp256k1` shim enforces `recId ∈ {0, 1}` itself with
explicit error strings, so both Besu paths agree on every `v`
value and there is no consensus divergence with the other five
clients.

Note for upstream: the missing Java-side guard at
`computeK1Native` is defensive-only today but worth surfacing,
because consensus correctness should not depend on a
dependency-internal range check. A one-line `if (recId < 0 ||
recId > 1) return Bytes.EMPTY;` would mirror the
`computeDefault` invariant and harden the precompile against any
future shim version that softens its own gate.

Closing the item at `status: final`, `impact: none`.
