---
status: final
impact: none
last_update: 2026-05-08
builds_on: [110]
eips: [EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 111: EIP-7702 auth signature `y_parity ∈ {0, 1}` enforcement

## Summary

EIP-7702 spec mandates `y_parity ∈ {0, 1}` for auth tuple
ECDSA signatures. The auth-tuple signing scheme uses the
"parity" form (0 or 1, the y-coordinate parity of the
recovered public key), NOT the EIP-155-mixed `v = 27 + parity
+ 35 + 2*chain_id` form used for legacy txs and NOT the
plain `v = 27/28` form.

A client that accepts `y_parity ≥ 2` (or legacy `v = 27/28`)
recovers a different (or wrong) authority address than
strict clients → state-root divergence at reachability A.

**Hypothesis disconfirmed.** All six clients enforce
`y_parity ∈ {0, 1}` rejection on EIP-7702 auth signatures
via different idioms:

- **geth** `crypto/crypto.go:240-251` (called from
  `core/types/tx_setcode.go:123` for auth recovery):
  `ValidateSignatureValues` returns false unless
  `(v == 0 || v == 1)`.
- **besu** `crypto/algorithms/.../SECPSignature.java:75-86`:
  `SECPSignature.create` throws `IllegalArgumentException`
  if `recId != 0 && recId != 1`.
- **erigon** `execution/types/authorization.go:80-82`:
  explicit `if yParity > 1 → "invalid y parity value"`
  before signature reconstruction.
- **revm/reth**: alloy `SignedAuthorization`'s `Parity`
  type-system constraint plus `recover_authority`
  enforcement.
- **ethrex** `crates/vm/levm/src/utils.rs:217-219`: explicit
  `if auth_tuple.y_parity != U256::one() && auth_tuple.y_parity != U256::zero() → return None`.
- **nethermind** `Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:368`:
  explicit `authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1`
  rejection (where `VOffset = 27`, so this checks the
  v-encoded form `(V - 27) > 1` ≡ y_parity ∉ {0, 1}).

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: all six
implementations are unchanged. Osaka introduces no change to
EIP-7702 signature parity rules.

This is the second leg of the EIP-7702 auth-signature
validation triplet:

- s ≤ secp256k1n / 2 (item #110, low-s rule).
- y_parity ∈ {0, 1} (this item).
- 0 < r < secp256k1n (item #110 also covers r-validity via
  the same shared signature helpers).

Status `source-code-reviewed`, impact `none`. No reachable
divergence on this surface.

## Question

For EIP-7702 authorization-tuple ECDSA signature parity at
the Fusaka EL fork target, do all six clients agree on
rejecting `y_parity ∉ {0, 1}` — including:

1. `y_parity ≥ 2` (out-of-range)?
2. Legacy `v = 27/28` encoding (used in pre-EIP-1559
   tx-level signatures but not EIP-7702 auths)?
3. EIP-155 chain-id-mixed `v` values (`27 + parity + 35 +
   2*chain_id`, used in legacy chain-aware tx signatures
   but never for EIP-7702 auths)?

The audit also confirms the layering: where each client
performs the check (signature constructor, recovery
function, post-recovery validator).

## Hypotheses

- **H1.** All six clients enforce `y_parity ∈ {0, 1}` on
  EIP-7702 auth tuple signatures.
- **H2.** All six reject `y_parity = 27` (legacy v) on
  EIP-7702 auths.
- **H3.** All six reject `y_parity ≥ 2` (any out-of-range
  value).

## Findings

H1, H2, H3 satisfied across all six clients via different
idiomatic implementations.

### geth

`vendor/go-ethereum/crypto/crypto.go:240-251`:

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

The final return at line 250 enforces `(v == 0 || v == 1)`
explicitly. For EIP-7702 auths, this is called from
`go-ethereum/core/types/tx_setcode.go:123`:

```go
if !crypto.ValidateSignatureValues(a.V, a.R.ToBig(), a.S.ToBig(), true) {
    return common.Address{}, ErrInvalidSig
}
```

`a.V` is the auth tuple's parity field (a byte). Any value
≠ 0 or 1 (including 27, 28, or 100) returns false →
`ErrInvalidSig` propagates and the auth is skipped.

The doc comment at `crypto.go:239` notes "The v value is
assumed to be either 0 or 1" — this enforces the
assumption. ✓ H1, H2, H3.

### besu

`besu/crypto/algorithms/src/main/java/org/hyperledger/besu/crypto/SECPSignature.java:75-86`:

```java
public static SECPSignature create(
    final BigInteger r, final BigInteger s, final byte recId, final BigInteger curveOrder) {
    checkNotNull(r);
    checkNotNull(s);
    checkInBounds("r", r, curveOrder);
    checkInBounds("s", s, curveOrder);
    if (recId != 0 && recId != 1) {
        throw new IllegalArgumentException(
            "Invalid 'recId' value, should be 0 or 1 but got " + recId);
    }
    return new SECPSignature(r, s, recId);
}
```

`SECPSignature.create` is the constructor used to build all
ECDSA signatures (including EIP-7702 auth tuple signatures).
Lines 81-84 enforce `recId ∈ {0, 1}` strictly; an out-of-range
value throws `IllegalArgumentException` at construction
time, which propagates as a code-delegation rejection in
`MainnetTransactionValidator.java`'s `validateCodeDelegation`
path or in `CodeDelegationProcessor.processCodeDelegation`'s
authority-recovery path.

This is a stricter form than the geth/erigon helpers: it
fails fast at construction rather than at validation. The
`checkInBounds` helper at lines 88-99 also enforces
`r, s ∈ [1, curveOrder)` — so r=0 / s=0 / r≥n / s≥n are
caught here too, as defense-in-depth alongside item #110's
low-s checks. ✓ H1, H2, H3.

### erigon

`erigon/execution/types/authorization.go:68-100`:

```go
func RecoverSignerFromRLP(rlp []byte, yParity uint8, r uint256.Int, s uint256.Int) (*common.Address, error) {
    // ...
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

Two-stage check:

- Line 80-82: explicit `yParity > 1` rejection with error
  message "invalid y parity value: %d". This catches all
  out-of-range values directly (2, 3, 27, 28, 100).
- Line 85: defense-in-depth — `TransactionSignatureIsValid`
  at `erigon/common/crypto/crypto.go:287-298` also returns
  false unless `(v == 0 || v == 1)`.

The RLP decoder at `authorization.go:142-150` additionally
checks `yParity >= 1<<8` (rejects values ≥ 256) before
storing as a `uint8`, so values ≥ 256 are caught at the RLP
layer. ✓ H1, H2, H3.

### revm

revm uses alloy's `SignedAuthorization` type, whose
signature is a `PrimitiveSignature` with a `Parity` field.
The `Parity` type system constrains valid values; an
attempted construction of a `SignedAuthorization` with an
out-of-range parity is rejected at deserialization or
construction.

revm's `AuthorizationTr::authority()` documentation at
`crates/context/interface/src/transaction/eip7702.rs:14-16`
explicitly states:

> Valid signature Parity should be 0 or 1 and signature
> s-value should be less than SECP256K1N_HALF.

The implementation delegates to alloy's
`SignedAuthorization::recover_authority()` which enforces
this. Returns `None` on invalid parity → revm skips the
auth tuple. ✓ H1, H2, H3.

reth wires this revm via standard reuse pattern.

### ethrex

`ethrex/crates/vm/levm/src/utils.rs:205-238`:

```rust
pub fn eip7702_recover_address(
    auth_tuple: &AuthorizationTuple,
    crypto: &dyn ethrex_crypto::Crypto,
) -> Result<Option<Address>, VMError> {
    use ethrex_rlp::encode::RLPEncode;

    if auth_tuple.s_signature > *SECP256K1_ORDER_OVER2 || U256::zero() >= auth_tuple.s_signature {
        return Ok(None);
    }
    if auth_tuple.r_signature > *SECP256K1_ORDER || U256::zero() >= auth_tuple.r_signature {
        return Ok(None);
    }
    if auth_tuple.y_parity != U256::one() && auth_tuple.y_parity != U256::zero() {
        return Ok(None);
    }

    let mut rlp_buf = Vec::with_capacity(128);
    rlp_buf.push(MAGIC);
    (auth_tuple.chain_id, auth_tuple.address, auth_tuple.nonce).encode(&mut rlp_buf);
    let msg = crypto.keccak256(&rlp_buf);

    let y_parity: u8 =
        TryInto::<u8>::try_into(auth_tuple.y_parity).map_err(|_| InternalError::TypeConversion)?;

    let mut sig = [0u8; 65];
    sig[..32].copy_from_slice(&auth_tuple.r_signature.to_big_endian());
    sig[32..64].copy_from_slice(&auth_tuple.s_signature.to_big_endian());
    sig[64] = y_parity;

    match crypto.recover_signer(&sig, &msg) {
        Ok(address) => Ok(Some(address)),
        Err(_) => Ok(None),
    }
}
```

Line 217-219 explicitly checks
`auth_tuple.y_parity != U256::one() && auth_tuple.y_parity != U256::zero()`.
The `y_parity` field is typed as `U256` (matches the
EIP-7702 RLP wire format which permits any unsigned
integer), so values like 27, 28, 2, etc. are syntactically
representable; the explicit check at line 217 rejects them
all. ✓ H1, H2, H3.

The `Ok(None)` return is consumed by the auth-list
processing loop at `:304` which skips the tuple via
`let Some(authority_address) = eip7702_recover_address(...)? else { continue; };`.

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

The comment at line 367 ("V minus the offset can only be 1
or 0 since eip-155 does not apply to Setcode signatures")
documents that nethermind's internal signature
representation stores the parity as `V` with a
`VOffset = 27` shift; the auth-tuple parity is recovered
as `V - 27`, and the rejection condition `(V - 27) > 1`
catches all out-of-range values.

For y_parity = 0: stored as V = 27 → `27 - 27 = 0`,
`0 > 1` false → accepted. For y_parity = 1: V = 28 →
`28 - 27 = 1`, `1 > 1` false → accepted. For y_parity ≥ 2
(stored as V = 29+): `(V - 27) > 1` is true → rejected.
For legacy v = 27/28 directly in the auth-tuple field:
nethermind's parser would interpret this through the
same offset path, producing an effective parity that's
caught by the same `(V - 27) > 1` check. ✓ H1, H2, H3.

## Cross-reference table

| Hypothesis                                       | revm/reth                                           | geth                                                       | erigon                                                                            | besu                                                                              | nethermind                                                                                  | ethrex                                                                                        |
|--------------------------------------------------|------------------------------------------------------|-------------------------------------------------------------|------------------------------------------------------------------------------------|------------------------------------------------------------------------------------|---------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------|
| H1: enforce y_parity ∈ {0, 1}                     | ✓ alloy `Parity` constraint + `recover_authority`    | ✓ `crypto.go:250` `(v == 0 \|\| v == 1)` final return        | ✓ explicit `yParity > 1` at `authorization.go:80-82`                                | ✓ `SECPSignature.create` `if recId != 0 && recId != 1 → throw` at `:81-84`         | ✓ `(V - VOffset > 1)` at `TransactionProcessor.cs:368`                                       | ✓ `y_parity != U256::one() && y_parity != U256::zero() → return None` at `utils.rs:217-219`     |
| H2: reject y_parity == 27 (legacy v)             | ✓                                                    | ✓ caught by `(v == 0 \|\| v == 1)` since 27 ≠ 0,1            | ✓ `27 > 1` rejected                                                                | ✓ `recId = 27 ≠ 0,1` → throws                                                       | ✓ stored as V=54 → `(54 - 27) > 1` rejected                                                  | ✓ U256(27) ≠ 0/1 → `Ok(None)`                                                                  |
| H3: reject y_parity ≥ 2 (out-of-range)            | ✓                                                    | ✓ same                                                       | ✓ same                                                                              | ✓ same                                                                              | ✓ same                                                                                        | ✓ same                                                                                          |
| Layer of check                                   | type-system + `recover_authority`                    | post-recovery `ValidateSignatureValues`                      | pre-recovery + post-recovery (defense-in-depth)                                     | signature-construction (`SECPSignature.create`)                                    | post-recovery in `IsValidForExecution`                                                       | pre-recovery in `eip7702_recover_address`                                                       |

### Idiom summary

| Client       | Validation idiom                                                         | Enforcement layer                              |
|--------------|---------------------------------------------------------------------------|------------------------------------------------|
| geth         | shared helper `ValidateSignatureValues(v, r, s, homestead)`               | post-recovery, in `Authority()`                |
| besu         | constructor invariant `SECPSignature.create` throws on `recId ∉ {0, 1}`   | signature construction (fail-fast)              |
| erigon       | explicit `yParity > 1` check + helper `TransactionSignatureIsValid`       | pre-recovery + post-recovery (DiD)              |
| nethermind   | `(V - VOffset > 1)` form (V is internally offset-stored)                  | post-recovery in `IsValidForExecution`         |
| ethrex       | direct U256 equality check `!= 0 && != 1`                                 | pre-recovery in `eip7702_recover_address`       |
| revm/reth    | alloy `Parity` type system + `recover_authority`                          | type-system + recovery                         |

Six structurally distinct check forms, all converging on
the same observable behavior: reject y_parity ∉ {0, 1}.

## Empirical tests

### T1 — Mainline boundary

- **T1.1 (priority — auth with `y_parity = 0`).** Standard
  valid form. All six accept.
- **T1.2 (priority — auth with `y_parity = 1`).** Standard
  valid form. All six accept.
- **T1.3 (priority — auth with `y_parity = 2`).**
  Out-of-range. All six reject.
- **T1.4 (auth with `y_parity = 27`).** Legacy v encoding.
  Spec-invalid for EIP-7702. All six reject.
- **T1.5 (auth with `y_parity = 28`).** Legacy v encoding.
  All six reject.

### T2 — Adversarial probes

- **T2.1 (priority — auth with `y_parity = 255`).** Max
  byte value. All six reject (each via their respective
  idiom: geth's `(v == 0 || v == 1)` false, erigon's
  `255 > 1`, besu's `recId != 0,1` throw, etc.).
- **T2.2 (auth with `y_parity = 0` but signature otherwise
  invalid — high-s).** Composition probe with item #110.
  All six reject (low-s rule fires first or last
  depending on idiom; final result is rejection in either
  case).
- **T2.3 (auth with `y_parity = 0` and EIP-155-mixed v
  bytes injected at the RLP layer).** Spec-invalid wire
  encoding. RLP decoder catches this in erigon (`yParity >=
  1<<8` rejection at `authorization.go:147-149`); other
  clients constrain via type-system or wire-format check.

### N1 — Negative controls

- **N1.1 (canonical valid auth with y_parity = 0 OR 1).**
  All six accept.
- **N1.2 (legacy / type-2 / type-3 tx with EIP-155 v).**
  Non-7702 tx signatures use the standard EIP-155 v
  encoding; not the focus of this audit (EIP-7702 auth
  signatures explicitly differ from tx signatures in
  parity encoding).

## Conclusion

**Hypothesis disconfirmed.** All six clients enforce
`y_parity ∈ {0, 1}` on EIP-7702 auth signatures via six
structurally distinct idioms:

- **geth**: shared `ValidateSignatureValues` helper, final
  `(v == 0 || v == 1)` clause.
- **besu**: `SECPSignature.create` constructor invariant
  throwing `IllegalArgumentException` on `recId ∉ {0, 1}`.
- **erigon**: explicit pre-recovery `yParity > 1` check
  plus defense-in-depth via shared helper.
- **revm/reth**: alloy `Parity` type system constraint plus
  `recover_authority` enforcement.
- **ethrex**: direct U256 equality check `!= 0 && != 1`
  before recovery.
- **nethermind**: post-recovery `(V - VOffset > 1)` check
  (where VOffset = 27).

All six produce the same observable: invalid parity →
auth tuple skipped, no authority recovered. The recheck
against current checkouts confirms the prior conclusion:
implementations are unchanged. Osaka introduces no change
to EIP-7702 signature parity rules.

This completes the EIP-7702 auth-signature validation
triplet:

- s ≤ secp256k1n / 2 (item #110, low-s rule).
- y_parity ∈ {0, 1} (this item).
- 0 < r < secp256k1n (item #110 covers via shared signature
  helpers).

No code changes warranted. No reachable divergence on this
surface.

Recommendations for follow-up (out of scope):

1. **EF state-test coverage**: explicit malformed-parity
   vectors (y_parity = 2, 27, 255) in the EIP-7702 suite
   would lock in the strict enforcement across future
   client refactors.
2. **EIP-7702 spec clarity**: the spec mandates parity
   form (0 or 1) but doesn't explicitly enumerate the
   rejected forms (legacy v = 27/28, EIP-155 v). An
   explicit "Note: only y_parity ∈ {0, 1} is valid; EIP-155
   v encoding is not used" sentence would help future
   implementers.

### Adjacent Prague-active consensus paths still untouched

1. **Receipt `cumulativeGasUsed` accumulation across typed
   transactions** — must match across clients exactly.
   Receipt RLP encoding for type-3 blob txs and type-4
   set-code txs.
2. **EIP-2718 typed transaction RLP boundary**: trailing
   bytes after canonical RLP, type byte 0x00 ambiguity,
   reserved 0xc0+ rejection.
3. **EIP-7702 auth tuple processing order**: when N auth
   tuples have the same authority, the *last valid* auth
   wins — verifies all six clients process in list order
   and overwrite correctly.
4. **`block.gas_limit` validation at Prague**: max bound,
   parent-vs-child rate limit.
5. **EIP-7691 blob constants at Prague** (target = 6,
   max = 9) — already covered by #45b/#62 but worth a
   focused re-audit if not already.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_y_parity.go`. The probe sweeps the V field
across 13 boundary values and drives both
`crypto.ValidateSignatureValues` (the final-return
`(v == 0 || v == 1)` clause) and
`types.SetCodeAuthorization.Authority()` directly. It also
signs a real auth tuple with a fresh secp256k1 key and
mutates V to verify rejection.

```
$ cd vendor/go-ethereum && go run \
    ../../items/111/probe/check_y_parity.go

[boundary] crypto.ValidateSignatureValues
  v=0  → ACCEPT      v=1  → ACCEPT
  v=2,3,4,26    → REJECT
  v=27,28       → REJECT (legacy v form, pre-EIP-155)
  v=29,99,200   → REJECT
  v=254,255     → REJECT

[Authority] SetCodeAuthorization.Authority()
  V=0   → gate passes (err is NOT ErrInvalidSig)
  V=1   → gate passes
  V=2,3,4,26,27,28,29,99,200,254,255 → ErrInvalidSig

[real-key] real secp256k1 sign → mutate V
  canonical V (0 or 1) recovers expected signer
  V mutated to 2/27/28/100/255 → ErrInvalidSig
  V mutated to other parity (0↔1) → NOT ErrInvalidSig
                                     (gate passes; recovery
                                      yields wrong signer)

Done. Checks: 35  Failures: 0
```

Notable structural property witnessed: the V field on
`types.SetCodeAuthorization` is a `byte` (uint8), so the
RLP wire format already constrains it to [0, 255]. The
`(v == 0 || v == 1)` clause in `ValidateSignatureValues`
narrows it further to {0, 1}. Legacy v values (27/28),
which are valid for tx-level signatures but spec-invalid
for EIP-7702 auth signatures, are rejected uniformly.

The probe also demonstrates the *gate vs recovery*
distinction: mutating V from 0→1 (or 1→0) does NOT
produce `ErrInvalidSig` because the gate `(v == 0 || v == 1)`
still passes. The recovered address is wrong (or recovery
fails downstream), but the gate-layer error symbol is
specifically reserved for the parity-out-of-range case.

The six clients each use a structurally distinct idiom:
geth's shared `ValidateSignatureValues` helper, besu's
`SECPSignature.create` constructor invariant, erigon's
explicit `yParity > 1` pre-recovery check, nethermind's
`(V - VOffset > 1)` post-recovery check (with VOffset = 27),
ethrex's `y_parity != U256::one() && y_parity != U256::zero()`
direct comparison, and revm/reth's alloy `Parity` type
constraint. All converge on the same observable boundary.

Status promoted to `final`: the probe drives geth's live
`crypto.ValidateSignatureValues`, `types.SetCodeAuthorization.Authority`,
`types.SignSetCode`, and `types.ErrInvalidSig` —
regression-target-stable. Hypothesis-disconfirmed
(uniform-strict across all six). This completes the
EIP-7702 auth-signature validation triplet (s ≤ halfN
in #110, y_parity ∈ {0, 1} here, r-validity via the same
shared helpers in #110).
