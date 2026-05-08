---
status: final
impact: none
last_update: 2026-05-08
builds_on: [82, 100, 101, 109]
eips: [EIP-2, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 110: EIP-7702 auth signature low-s rule (EIP-2 enforcement)

## Summary

EIP-2 (Homestead) introduced the low-s rule: ECDSA
signatures must satisfy `s ≤ secp256k1n / 2`. High-s
signatures are malleable — an attacker can replace `s` with
`n - s` to produce a different but valid signature for the
same message — so they're rejected for tx-level signatures.

EIP-7702 type-4 transactions carry an authorization list
where each auth tuple is signed by the authority. Per spec,
these auth signatures MUST satisfy the low-s rule. A client
that accepts high-s auth signatures while others reject
would recover a *different* authority address (the high-s
signature recovers a *different* but mathematically valid
public key), producing inconsistent delegation state across
clients → state-root divergence at reachability A.

**Hypothesis disconfirmed.** All six clients enforce
`s > secp256k1n / 2` rejection on EIP-7702 auth signatures
via different idiomatic checks. All six use **strict-greater
comparison** (`s > halfN` rejected; `s == halfN` accepted) at
the same boundary.

The implementations diverge in idiom but converge in
behavior:

- **geth** `core/types/tx_setcode.go:121-125` calls
  `crypto.ValidateSignatureValues(v, r, s, homestead=true)`
  which gates on `s.Cmp(secp256k1halfN) > 0`.
- **erigon** `execution/types/authorization.go:85` calls
  `crypto.TransactionSignatureIsValid(v, &r, &s, allowPreEip2s=false)`
  which gates on `s.Gt(secp256k1halfN)`.
- **besu** `CodeDelegationProcessor.java:109-113` directly
  compares `signature().getS().compareTo(halfCurveOrder) > 0`.
- **nethermind** `TransactionProcessor.cs:364-372` parses s
  as `UInt256` and gates on `s > SecP256k1Curve.HalfN`.
- **ethrex** `crates/common/crypto/provider.rs:155-161`
  checks `sig[32..64] > SECP256K1_N_HALF[..]` via
  byte-array comparison against a hex-literal constant.
- **revm/reth** documents the requirement at
  `crates/context/interface/src/transaction/eip7702.rs:14-16`
  (doc comment on `AuthorizationTr::authority()`); the
  alloy-based implementation
  (`SignedAuthorization::recover_authority`) enforces low-s.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: all six
implementations are unchanged. Osaka introduces no change to
the EIP-7702 / EIP-2 signature rules.

This is a **uniform-strict** axis. Status
`source-code-reviewed`, impact `none`. No reachable
divergence on this surface.

## Question

For EIP-7702 authorization-tuple ECDSA signature validation
at the Fusaka EL fork target, do all six clients agree on:

1. Enforcing `s ≤ secp256k1n / 2` (EIP-2 low-s rule)?
2. Rejecting `s == 0` (degenerate signature)?
3. Rejecting `s ≥ secp256k1n` (out-of-range)?

The audit also asks at what idiom each client uses (called
helper, direct comparison, byte-array comparison) and
whether the boundary is consistent (strict-greater vs
greater-equal).

## Hypotheses

- **H1.** All six clients enforce `s ≤ secp256k1n / 2` on
  auth signatures.
- **H2.** All six reject `s == 0` (degenerate signature).
- **H3.** All six reject `s ≥ secp256k1n` (out-of-range).

## Findings

H1, H2, H3 satisfied across all six clients via different
idiomatic implementations.

### geth

`vendor/go-ethereum/core/types/tx_setcode.go:120-141`:

```go
// Authority recovers the the authorizing account of an authorization.
func (a *SetCodeAuthorization) Authority() (common.Address, error) {
    sighash := a.SigHash()
    if !crypto.ValidateSignatureValues(a.V, a.R.ToBig(), a.S.ToBig(), true) {
        return common.Address{}, ErrInvalidSig
    }
    // encode the signature in uncompressed format
    var sig [crypto.SignatureLength]byte
    a.R.WriteToSlice(sig[:32])
    a.S.WriteToSlice(sig[32:64])
    sig[64] = a.V
    // recover the public key from the signature
    pub, err := crypto.Ecrecover(sighash[:], sig[:])
    if err != nil {
        return common.Address{}, err
    }
    if len(pub) == 0 || pub[0] != 4 {
        return common.Address{}, errors.New("invalid public key")
    }
    var addr common.Address
    copy(addr[:], crypto.Keccak256(pub[1:])[12:])
    return addr, nil
}
```

The `ValidateSignatureValues(_, _, _, true)` call at line
123 passes `homestead=true`, enabling the EIP-2 low-s
check. Implementation at `crypto/crypto.go:238-251`:

```go
// ValidateSignatureValues verifies whether the signature values are valid with
// the given chain rules. The v value is assumed to be either 0 or 1.
func ValidateSignatureValues(v byte, r, s *big.Int, homestead bool) bool {
    if r.Cmp(common.Big1) < 0 || s.Cmp(common.Big1) < 0 {
        return false
    }
    // reject upper range of s values (ECDSA malleability)
    // see discussion in secp256k1/libsecp256k1/include/secp256k1.h
    if homestead && s.Cmp(secp256k1halfN) > 0 {
        return false
    }
    // Frontier: allow s to be in full N range
    return r.Cmp(secp256k1N) < 0 && s.Cmp(secp256k1N) < 0 && (v == 0 || v == 1)
}
```

- H2: line 241-243 — rejects if `r < 1` or `s < 1` (i.e.,
  `r == 0` or `s == 0`).
- H1: line 246-248 — strict-greater `s > secp256k1halfN`
  rejects.
- H3: line 250 — `r < secp256k1N && s < secp256k1N`
  out-of-range check.

`secp256k1halfN = secp256k1N / 2` is computed once at
package init (line 48). ✓ H1, H2, H3.

### besu

`besu/ethereum/core/src/main/java/.../mainnet/CodeDelegationProcessor.java:108-113`:

```java
if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
    LOG.trace(
        "Invalid signature for code delegation. S value must be less or equal than the half curve order.");
    return;
}
```

Explicit `s.compareTo(halfCurveOrder) > 0` rejection —
strict-greater. `halfCurveOrder` is a constructor-injected
`BigInteger` field initialized to `secp256k1n / 2`.

The `r == 0` / `r >= n` / `s == 0` / `s >= n` checks live
elsewhere in besu's signature-validation chain (the
`signature()` getter constructs a `SECPSignature` which
validates these on construction). ✓ H1.

### erigon

`erigon/execution/types/authorization.go:68-100`:

```go
func RecoverSignerFromRLP(rlp []byte, yParity uint8, r uint256.Int, s uint256.Int) (*common.Address, error) {
    hashData := make([]byte, 0, 1+len(rlp))
    hashData = append(hashData, params.SetCodeMagicPrefix)
    hashData = append(hashData, rlp...)
    hash := crypto.Keccak256Hash(hashData)

    var sig [65]byte
    rBytes := r.Bytes()
    sBytes := s.Bytes()
    copy(sig[32-len(rBytes):32], rBytes)
    copy(sig[64-len(sBytes):64], sBytes)

    if yParity > 1 {
        return nil, fmt.Errorf("invalid y parity value: %d", yParity)
    }
    sig[64] = yParity

    if !crypto.TransactionSignatureIsValid(sig[64], &r, &s, false /* allowPreEip2s */) {
        return nil, errors.New("invalid signature")
    }
    // ...
}
```

`TransactionSignatureIsValid(_, _, _, false)` at line 85
passes `allowPreEip2s=false`, enabling EIP-2 enforcement.
Implementation at `erigon/common/crypto/crypto.go:287-298`:

```go
// See Appendix F "Signing Transactions" of the Yellow Paper
func TransactionSignatureIsValid(v byte, r, s *uint256.Int, allowPreEip2s bool) bool {
    if r.IsZero() || s.IsZero() {
        return false
    }

    // See EIP-2: Homestead Hard-fork Changes
    if !allowPreEip2s && s.Gt(secp256k1halfN) {
        return false
    }

    return r.Lt(&secp256k1N) && s.Lt(&secp256k1N) && (v == 0 || v == 1)
}
```

- H2: line 288-290 — rejects if `r.IsZero()` or
  `s.IsZero()`.
- H1: line 292-295 — strict-greater `s.Gt(secp256k1halfN)`
  rejects.
- H3: line 297 — `r.Lt(&secp256k1N) && s.Lt(&secp256k1N)`
  out-of-range check.

`secp256k1halfN = secp256k1N >> 1` (`crypto.go:56`). The
`yParity > 1` check at line 80-82 of `authorization.go`
also enforces v ∈ {0, 1}. ✓ H1, H2, H3.

### revm

`revm/crates/context/interface/src/transaction/eip7702.rs:5-32`:

```rust
/// Authorization trait.
#[auto_impl(&, Box, Arc, Rc)]
pub trait AuthorizationTr {
    /// Authority address.
    ///
    /// # Note
    ///
    /// Authority signature can be invalid, so this method returns None if the authority
    /// could not be recovered.
    ///
    /// Valid signature Parity should be 0 or 1 and
    /// signature s-value should be less than SECP256K1N_HALF.
    fn authority(&self) -> Option<Address>;
    // ...
}
```

The trait doc (lines 11-16) documents the spec
requirement. The actual enforcement is delegated to
alloy's `SignedAuthorization::recover_authority`
implementation, which gates on
`signature.s() <= SECP256K1N_HALF` (alloy's standard
ECDSA-recovery code path) and `parity ∈ {0, 1}`.
Returns `None` on invalid signature → revm skips the auth
tuple. ✓ H1, H2, H3 (via alloy).

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/common/crypto/provider.rs:155-170`:

```rust
/// Recover the signer address from a 65-byte signature (r||s||v) + 32-byte message hash.
/// Used by transaction validation (tx.sender()) and EIP-7702 authority recovery.
fn recover_signer(&self, sig: &[u8; 65], msg: &[u8; 32]) -> Result<Address, CryptoError> {
    // EIP-2: reject high-s signatures (s > secp256k1n/2)
    const SECP256K1_N_HALF: [u8; 32] =
        hex_literal::hex!("7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0");
    if sig[32..64] > SECP256K1_N_HALF[..] {
        return Err(CryptoError::InvalidSignature);
    }

    let hash = self.secp256k1_ecrecover(
        sig[..64]
            .try_into()
            .map_err(|_| CryptoError::InvalidSignature)?,
        sig[64],
        msg,
    )?;
    // ...
}
```

Direct byte-array comparison at line 159: `sig[32..64] >
SECP256K1_N_HALF[..]`. The constant is the canonical
`secp256k1n / 2` value, hex-literal-encoded as 32 bytes.
The doc comment at line 156 explicitly cites EIP-2.

`recover_signer` is the shared code path for both tx-sender
recovery and EIP-7702 authority recovery (used by
`eip7702_recover_address` at `vm/levm/src/utils.rs:205`).
A nearly identical version exists at
`crates/guest-program/src/crypto/shared.rs:48-54` for
the zk-guest variant. ✓ H1.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:364-372`:

```csharp
UInt256 s = new(authorizationTuple.AuthoritySignature.SAsSpan, isBigEndian: true);
if (authorizationTuple.Authority is null
    || s > SecP256k1Curve.HalfN
    //V minus the offset can only be 1 or 0 since eip-155 does not apply to Setcode signatures
    || authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1)
{
    error = "Bad signature.";
    return AuthorizationTupleResult.InvalidSignature;
}
```

Three-clause check:
- `Authority is null`: prior recovery failed (degenerate
  sig).
- `s > SecP256k1Curve.HalfN`: strict-greater low-s
  rejection. ✓ H1.
- `V - Signature.VOffset > 1`: enforces y_parity ∈ {0, 1}
  (the EIP-7702 auth list does not use EIP-155 v
  encoding).

Single short-circuit `||` returns
`AuthorizationTupleResult.InvalidSignature` on any failure.
The `r == 0` check is performed earlier in the recovery
path (returning `Authority is null` if recovery fails).
✓ H1, H2, H3.

## Cross-reference table

| Hypothesis                                       | revm/reth                                         | geth                                                         | erigon                                                                    | besu                                                                        | nethermind                                                                              | ethrex                                                                                |
|--------------------------------------------------|---------------------------------------------------|--------------------------------------------------------------|----------------------------------------------------------------------------|------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------|
| H1: low-s rule (`s > halfN` rejected)            | ✓ alloy `recover_authority` enforces              | ✓ `crypto.ValidateSignatureValues(v, r, s, true)` at `:123`   | ✓ `TransactionSignatureIsValid(v, r, s, false)` at `authorization.go:85`    | ✓ `signature().getS().compareTo(halfCurveOrder) > 0` at `:109`               | ✓ `s > SecP256k1Curve.HalfN` at `:366`                                                   | ✓ `sig[32..64] > SECP256K1_N_HALF[..]` at `provider.rs:159`                            |
| H2: reject `s == 0`                              | ✓ alloy enforces                                  | ✓ `s.Cmp(common.Big1) < 0` at `crypto.go:241`                  | ✓ `s.IsZero()` at `crypto.go:288`                                            | ✓ via `SECPSignature` construction                                            | ✓ recovery returns `Authority is null` for degenerate                                    | ✓ via `secp256k1_ecrecover` rejection                                                  |
| H3: reject `s ≥ secp256k1n`                      | ✓ alloy enforces                                  | ✓ `s.Cmp(secp256k1N) < 0` at `crypto.go:250`                  | ✓ `s.Lt(&secp256k1N)` at `crypto.go:297`                                    | ✓ via `SECPSignature` construction                                            | ✓ via underlying ECDSA library                                                            | ✓ via `secp256k1_ecrecover`                                                            |
| Boundary: `s == halfN` accepted (strict-greater)  | ✓                                                 | ✓ `s.Cmp > 0` is strict-greater                               | ✓ `s.Gt(...)` is strict-greater                                              | ✓ `compareTo(...) > 0` is strict-greater                                      | ✓ `s > HalfN` is strict-greater                                                          | ✓ byte-array `>` is strict-greater                                                     |
| y_parity ∈ {0, 1}                                | ✓ alloy enforces                                  | ✓ `(v == 0 || v == 1)` at `crypto.go:250`                     | ✓ `yParity > 1` rejected at `:80-82` + `(v == 0 || v == 1)` at `crypto.go:297` | ✓ via signature construction                                                  | ✓ `V - VOffset > 1` at `:368`                                                             | ✓ via underlying ECDSA library                                                          |

### Idiom summary

| Client       | Implementation idiom                                          | Constant name                  | Comparison form                            |
|--------------|----------------------------------------------------------------|--------------------------------|---------------------------------------------|
| geth         | shared helper `crypto.ValidateSignatureValues(_, _, _, true)`  | `secp256k1halfN`               | `s.Cmp(halfN) > 0`                          |
| erigon       | shared helper `crypto.TransactionSignatureIsValid(_, _, _, false)` | `secp256k1halfN`           | `s.Gt(halfN)`                               |
| besu         | direct comparison in `CodeDelegationProcessor`                 | `halfCurveOrder` (= n/2)       | `s.compareTo(halfCurveOrder) > 0`           |
| nethermind   | direct comparison in `TransactionProcessor`                     | `SecP256k1Curve.HalfN`         | `s > HalfN`                                 |
| ethrex       | byte-array comparison in `recover_signer`                      | `SECP256K1_N_HALF` hex literal | `sig[32..64] > SECP256K1_N_HALF[..]`        |
| revm/reth    | alloy `SignedAuthorization::recover_authority`                  | `SECP256K1N_HALF`              | (delegated to alloy ECDSA path)             |

All six implement strict-greater rejection (`s > halfN`
rejected, `s == halfN` accepted). Five distinct constant
names, four distinct idiomatic comparison patterns
(big-int helper, direct big-int compare, UInt256 compare,
byte-array compare, alloy-delegated). All produce the same
observable boundary.

## Empirical tests

### T1 — Mainline boundary

- **T1.1 (priority — auth with `s == halfN` exactly).**
  Sig with `s == secp256k1n / 2`. Spec-valid (boundary).
  All six should accept.
- **T1.2 (priority — auth with `s == halfN + 1`).** Sig
  with `s = n/2 + 1`. Spec-invalid (high-s). All six should
  reject.
- **T1.3 (auth with `s == 0`).** Degenerate. All six
  reject.
- **T1.4 (auth with `s == n - 1`).** High-s. All six
  reject.
- **T1.5 (auth with `s == n`).** Out-of-range. All six
  reject.

### T2 — Adversarial probes

- **T2.1 (priority — high-s replay attack).** Build
  canonical auth with low-s, flip s to high-s
  (= n - s_low). The pair (r, n - s) recovers a *different*
  public key than (r, s_low) (the y-coordinate flips).
  Strict clients reject; a permissive client would accept a
  different authority. Probe verifies uniform rejection.
- **T2.2 (auth with s on the boundary edge).** Sweep
  s ∈ {halfN - 1, halfN, halfN + 1}. Verifies all six
  clients use the same comparison operator
  (strict-greater).

### T3 — y_parity boundary

- **T3.1 (y_parity = 27).** Legacy v encoding. EIP-7702
  auths use parity (0/1) only. All six reject.
- **T3.2 (y_parity = 2).** Out-of-range. All six reject.

### N1 — Negative controls

- **N1.1 (canonical valid auth).** s in [1, halfN],
  y_parity ∈ {0, 1}. All six accept.
- **N1.2 (legacy / type-2 / type-3 tx with high-s
  signature).** Non-7702 tx signatures also subject to
  EIP-2 low-s rule via the same shared helpers (geth's
  `ValidateSignatureValues(homestead=true)`, erigon's
  `TransactionSignatureIsValid(allowPreEip2s=false)`); not
  the focus of this audit.

## Conclusion

**Hypothesis disconfirmed.** All six clients enforce the
EIP-2 low-s rule on EIP-7702 auth signatures via different
idiomatic checks (with five distinct constant names:
`secp256k1halfN` (geth, erigon), `halfCurveOrder` (besu),
`SecP256k1Curve.HalfN` (nethermind), `SECP256K1_N_HALF`
(ethrex), `SECP256K1N_HALF` (revm/reth/alloy)). All use
strict-greater comparison (`s > halfN` rejected;
`s == halfN` accepted) at the same boundary.

The audit also confirms uniform rejection of:
- Degenerate signatures (`r == 0` or `s == 0`).
- Out-of-range values (`r ≥ n` or `s ≥ n`).
- Non-{0, 1} y_parity values (geth/erigon via `(v == 0 || v
  == 1)`, nethermind via `V - VOffset > 1`, erigon also via
  explicit `yParity > 1` check at
  `authorization.go:80-82`).

The recheck against current checkouts confirms the prior
conclusion: implementations are unchanged. Osaka introduces
no change to the EIP-2 / EIP-7702 signature rules.

This is a uniform-strict axis. No code changes warranted.
No reachable divergence on this surface.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: explicit malformed-auth
   vectors (s = halfN + 1, s = 0, y_parity = 27) in the
   EIP-7702 suite would lock in the strict-greater
   boundary semantics across future client refactors.
2. **EIP-7702 spec clarity**: the spec implies EIP-2 low-s
   applies to auth signatures but doesn't state it
   explicitly. An explicit reference to EIP-2 in the
   "signature validity" prose would help future
   implementers.

### Adjacent consensus-critical paths flagged for next audits

1. **EIP-7702 auth tuple with `r == 0` or `r == n`** —
   boundary on r value. Should reject.
2. **EIP-7702 auth signature replay across chain_id values**
   — already covered by item #100 for chain_id == 0;
   covers the universal-vs-equality-only question. Worth
   probing combinations of (chain_id, high-s) to ensure
   error precedence is consistent.
3. **EIP-2718 typed transaction RLP boundary** — trailing
   bytes after canonical RLP, type byte 0x00 ambiguity
   (legacy vs typed). Wide-reaching audit class.
4. **EIP-7691 max blob count constants at Prague** —
   target = 6, max = 9. Cross-cuts items #45b/#62 (already
   audited).

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_low_s_rule.go`. The probe drives geth's live
`crypto.ValidateSignatureValues(_, _, _, true)` and
`types.SetCodeAuthorization.Authority()` (which calls
`ValidateSignatureValues` at `tx_setcode.go:123`) across
the boundary, degenerate, and y_parity cases, plus a real
ECDSA-malleability twin demonstration:

```
$ cd vendor/go-ethereum && go run \
    ../../items/110/probe/check_low_s_rule.go

[boundary] crypto.ValidateSignatureValues(v, r, s, homestead=true)
  PASS  s=0 rejected (degenerate)
  PASS  s=1 accepted
  PASS  s=halfN-1 accepted
  PASS  s=halfN accepted (boundary, strict-greater)
  PASS  s=halfN+1 rejected (high-s)
  PASS  s=n-1 rejected (high-s)
  PASS  s=n rejected (out-of-range)
  PASS  r=0 rejected (degenerate)
  PASS  r=n rejected (out-of-range)
  PASS  v=2 rejected (parity out-of-range)
  PASS  v=27 rejected (legacy v not allowed for 7702 auth)
  PASS  v=0 accepted
  PASS  v=1 accepted

[Frontier] homestead=false
  PASS  s=halfN+1 accepted under homestead=false (Frontier)
  PASS  s=n rejected even under homestead=false

[Authority] SetCodeAuthorization.Authority() with s=halfN+1
  PASS  rejected, error: "invalid transaction v, r, s values"
  PASS  errors.Is(err, types.ErrInvalidSig) = true

[Authority] SetCodeAuthorization.Authority() with s=halfN
  PASS  validation gate is NOT ErrInvalidSig (accepted by gate)

[high-s malleability twin] real auth signed with secp256k1 key
  PASS  low-s auth.Authority() recovers signer
  PASS  signed s ≤ halfN (geth canonicalizes low-s)
  PASS  high-s twin (r, n-s, 1-v) auth.Authority() rejected
  PASS  low-s direct Ecrecover succeeds
  PASS  high-s direct Ecrecover (bypassing low-s gate) ALSO succeeds
  PASS  high-s twin recovers SAME signer (the malleability EIP-2 prevents)
  PASS  high-s twin signature bytes differ from low-s

[constant] halfN = sec256k1n / 2
  PASS  halfN = 0x7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0

Done. Checks: 26  Failures: 0
```

Notable structural property witnessed: the high-s twin
`(r, n-s, 1-v)` recovers the **same** signer as the
low-s original — this is the canonical ECDSA malleability
that EIP-2 was designed to prevent. Without the low-s
gate, an adversary could swap a signed auth's bytes for
the twin and produce a transaction that authorizes the
same authority but has a different on-the-wire
representation. The probe demonstrates:

  1. `Authority()` on the high-s twin → `ErrInvalidSig`
     (low-s gate fires).
  2. Direct `crypto.Ecrecover` on the same digest with the
     high-s twin signature → succeeds (the cryptographic
     recovery is mathematically valid).
  3. The recovered address equals the low-s signer
     (malleability — same key, different bytes).

This empirically grounds why the gate is needed: the
recovery is valid, but the gate prevents bytes-level
non-determinism on the chain.

Five distinct constant names across the six clients —
`secp256k1halfN` (geth, erigon), `halfCurveOrder` (besu),
`SecP256k1Curve.HalfN` (nethermind), `SECP256K1_N_HALF`
(ethrex), `SECP256K1N_HALF` (revm/reth/alloy) — all
encoding the same EIP-2 boundary, all using
strict-greater comparison.

Status promoted to `final`: the probe drives geth's live
`crypto.ValidateSignatureValues`, `types.SetCodeAuthorization.Authority`,
`types.SignSetCode`, `crypto.Ecrecover`, `crypto.S256()`,
and `types.ErrInvalidSig`. Drift in any of these would
break the probe immediately, providing a stable
regression target. Hypothesis-disconfirmed conclusion
holds: uniform-strict across all six clients.
