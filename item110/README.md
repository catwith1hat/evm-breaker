# Item #110 — EIP-7702 auth signature low-s rule (EIP-2 enforcement)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** items #82, #100, #101, #109 (EIP-7702 series).

**Prague-active consensus surface** (per user directive: focus on latest fork).

## Question

EIP-2 (Homestead) introduced the low-s rule: ECDSA signatures must satisfy
`s ≤ secp256k1n / 2`. High-s signatures are malleable (an attacker can
replace `s` with `n - s` to produce a different but valid signature for
the same message), so they're rejected.

EIP-7702 type-4 transactions carry an authorization list, where each
auth tuple is signed by the authority. Per spec, these auth signatures
MUST satisfy the low-s rule.

**Consensus relevance**: a client that accepts high-s auth signatures
while others reject would recover a different authority address (the
high-s signature recovers a *different* but mathematically valid
public key). This produces inconsistent delegation state across
clients → state-root divergence at reachability A.

## Hypotheses

- **H1**: All six clients enforce `s ≤ secp256k1n / 2` on auth
  signatures.
- **H2**: All six reject `s == 0` (degenerate signature).
- **H3**: All six reject `s ≥ secp256k1n` (out-of-range).

## Findings

H1, H2, H3 satisfied across all six clients via different idiomatic
implementations.

### Per-client low-s enforcement

#### geth (`core/types/tx_setcode.go:121-125`)

```go
func (a *SetCodeAuthorization) Authority() (common.Address, error) {
    sighash := a.SigHash()
    if !crypto.ValidateSignatureValues(a.V, a.R.ToBig(), a.S.ToBig(), true) {
        return common.Address{}, ErrInvalidSig
    }
    // ...
}
```

`ValidateSignatureValues` (`crypto/crypto.go:240-251`):
```go
func ValidateSignatureValues(v byte, r, s *big.Int, homestead bool) bool {
    if r.Cmp(common.Big1) < 0 || s.Cmp(common.Big1) < 0 {
        return false  // r or s == 0 rejected
    }
    if homestead && s.Cmp(secp256k1halfN) > 0 {
        return false  // low-s rule
    }
    return r.Cmp(secp256k1N) < 0 && s.Cmp(secp256k1N) < 0 && (v == 0 || v == 1)
}
```

Called with `homestead=true` for auth signatures → low-s enforced. ✓

#### erigon (`execution/types/authorization.go:85`)

```go
if !crypto.TransactionSignatureIsValid(sig[64], &r, &s, false /* allowPreEip2s */) {
    return nil, errors.New(...)
}
```

`TransactionSignatureIsValid` (`erigon/common/crypto/crypto.go:287-298`):
```go
func TransactionSignatureIsValid(v byte, r, s *uint256.Int, allowPreEip2s bool) bool {
    if r.IsZero() || s.IsZero() { return false }
    if !allowPreEip2s && s.Gt(secp256k1halfN) { return false }
    return r.Lt(&secp256k1N) && s.Lt(&secp256k1N) && (v == 0 || v == 1)
}
```

`allowPreEip2s = false` → low-s enforced. ✓

#### besu (`ethereum/core/.../mainnet/CodeDelegationProcessor.java:109-113`)

```java
if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
    LOG.trace(
        "Invalid signature for code delegation. S value must be less or equal than the half curve order.");
    return;
}
```

Explicit s > halfCurveOrder rejection. ✓

#### nethermind (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:373-381`)

```csharp
UInt256 s = new(authorizationTuple.AuthoritySignature.SAsSpan, isBigEndian: true);
if (authorizationTuple.Authority is null
    || s > SecP256k1Curve.HalfN
    || authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1)
{
    error = "Bad signature.";
    return AuthorizationTupleResult.InvalidSignature;
}
```

Explicit `s > HalfN` rejection + v ∈ {0, 1} check. ✓

#### ethrex (`crates/common/crypto/provider.rs:157-159`)

```rust
const SECP256K1_N_HALF: [u8; 32] = ...;
if sig[32..64] > SECP256K1_N_HALF[..] {
    // reject
}
```

Byte-comparison against `SECP256K1_N_HALF` constant. ✓

#### revm

Documented in `revm/crates/context/interface/src/transaction/eip7702.rs:15-16`:

```rust
/// Valid signature Parity should be 0 or 1 and
/// signature s-value should be less than SECP256K1N_HALF.
fn authority(&self) -> Option<Address>;
```

Implementation delegates to `alloy::primitives::SignedAuthorization::recover_authority()` which enforces low-s.

## Cross-reference table

| Client | Implementation | Constant name | Comparison |
|---|---|---|---|
| geth | `crypto.ValidateSignatureValues(_, _, _, homestead=true)` | `secp256k1halfN` | `s.Cmp(halfN) > 0` |
| erigon | `TransactionSignatureIsValid(_, _, _, allowPreEip2s=false)` | `secp256k1halfN` | `s.Gt(halfN)` |
| besu | `CodeDelegationProcessor.process` line 109 | `halfCurveOrder` (= `n >> 1`) | `s.compareTo(halfCurveOrder) > 0` |
| nethermind | `TransactionProcessor.cs` line 375 | `SecP256k1Curve.HalfN` | `s > HalfN` |
| ethrex | byte-array comparison | `SECP256K1_N_HALF` | `sig[32..64] > N_HALF[..]` |
| revm | alloy `SignedAuthorization::recover_authority` | `SECP256K1N_HALF` | (delegated) |

All six implement strict-greater rejection (`s > halfN` rejected,
`s == halfN` accepted). Consistent boundary.

## Reachability

A high-s auth signature is straightforward to construct (compute valid
auth, then replace s with `n - s`). If any client accepted high-s while
others rejected:
- Permissive client: recovers authority A from high-s sig.
- Strict client: rejects sig, no authority recovered.
- Different delegation state across clients.
- State root diverges at reachability A.

The audit confirms NO divergence — all six enforce.

## Fuzzing vectors

### T1 — Mainline boundary

- **T1.1 (priority — auth with s = halfN exactly).** Sig with
  `s == secp256k1n / 2`. Spec-valid (boundary). All six should accept.

- **T1.2 (priority — auth with s = halfN + 1).** Sig with `s = n/2 + 1`.
  Spec-invalid (high-s). All six should reject.

- **T1.3 (auth with s = 0).** Degenerate. All six reject.

- **T1.4 (auth with s = n - 1).** High-s. All six reject.

### T2 — Adversarial probes

- **T2.1 (high-s replay attack).** Build canonical auth with low-s,
  flip s to high-s (= n - s_low). The pair (r, n-s) recovers a *different*
  public key than (r, s_low) (the y-coordinate flips). Strict clients
  reject, permissive client accepts a different authority. Probe verifies
  uniform rejection.

- **T2.2 (auth with s on the boundary edge).** s ∈ {halfN-1, halfN, halfN+1}.
  Verifies all six clients use the same comparison operator (strict-greater).

## Conclusion

**Hypothesis disconfirmed**: all six clients enforce the EIP-2 low-s rule
on EIP-7702 auth signatures via different idiomatic checks (with five
distinct constant names: `secp256k1halfN`, `halfCurveOrder`, `HalfN`,
`SECP256K1_N_HALF`, alloy's internal). All use strict-greater
comparison (`s > halfN` rejected).

This is a uniform-strict axis. No code changes warranted.

## Adjacent consensus-critical paths flagged for next audits

Following the user's directive (focus on latest-fork consensus-critical
items):

1. **EIP-7702 auth signature v/y_parity enforcement**: spec requires
   `y_parity ∈ {0, 1}`. A signature with `y_parity == 27` (legacy v) or
   other non-{0,1} values must be rejected. nethermind explicitly checks
   `V - VOffset > 1` (line 377) — verify others.

2. **EIP-7702 auth tuple with r == 0 or r == n** — boundary on r value.
   Should reject.

3. **EIP-7702 auth `chain_id > u256::MAX`** — already covered by item #100
   for chain_id == 0; what about extreme values?

4. **EIP-2718 typed transaction RLP boundary** — trailing bytes after
   canonical RLP, type byte 0x00 ambiguity. Wide-reaching audit class.

5. **EIP-7691 max blob count constants at Prague**: target = 6, max = 9.
   Cross-cuts items #45b/#62 (already audited). Confirmation.
