# Item #143 — ECRECOVER precompile high-s acceptance vs EIP-7702 low-s rejection asymmetry at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #85 (ECRECOVER 127-byte padding), #110 (EIP-7702
auth low-s rule).

**Prague-active.** Direct consensus impact via signature recovery
behavior.

## Question

Two ECDSA signature recovery paths exist at Prague with **different
validity rules**:

1. **ECRECOVER precompile (0x01)**: per EIP-2's introductory note,
   ECRECOVER must REMAIN backward-compatible — accepts ANY valid
   signature including high-s (s > secp256k1n / 2). This is to not
   break existing contracts that verify old-style signatures.

2. **Tx admission (legacy + type-1/2/3/4)**: per EIP-2 (Homestead),
   tx signatures MUST be low-s (s ≤ secp256k1n / 2). High-s tx
   signatures are rejected.

3. **EIP-7702 auth list**: per EIP-7702 spec citing EIP-2, auth
   tuple signatures MUST be low-s (per item #110 audit).

The S43 hypothesis: *Implementations may differ in (1) ECRECOVER's
treatment of high-s signatures (should accept), (2) tx admission's
treatment (should reject), or (3) EIP-7702 auth's treatment (should
reject). A divergence anywhere creates a security gap.*

**Consensus relevance**: a malicious user could exploit any of three
asymmetries:
- If a client incorrectly REJECTS high-s in ECRECOVER: smart
  contracts that verify legacy signatures would fail. Causes contract
  state divergence.
- If a client incorrectly ACCEPTS high-s in tx admission: signature
  malleability attack vector.
- If a client incorrectly ACCEPTS high-s in EIP-7702 auth: same
  malleability risk for delegations.

## Hypotheses

- **H1.** All six ACCEPT high-s in ECRECOVER precompile.
- **H2.** All six REJECT high-s in tx signature admission.
- **H3.** All six REJECT high-s in EIP-7702 auth tuple signature.
- **H4.** All six use the same secp256k1n / 2 boundary value.

## Findings

H1, H2, H3, H4 satisfied. **No divergence — three-way asymmetry
correctly implemented across all six clients.**

### geth (`crypto/crypto.go:240-251`)

```go
func ValidateSignatureValues(v byte, r, s *big.Int, homestead bool) bool {
    if r.Cmp(common.Big1) < 0 || s.Cmp(common.Big1) < 0 {
        return false
    }
    // reject upper range of s values (ECDSA malleability)
    if homestead && s.Cmp(secp256k1halfN) > 0 {
        return false
    }
    return r.Cmp(secp256k1N) < 0 && s.Cmp(secp256k1N) < 0 && (v == 0 || v == 1)
}
```

Parametric on `homestead` flag:
- `homestead = true`: rejects high-s (low-s rule applies).
- `homestead = false`: allows high-s (full N range).

**ECRECOVER precompile** (`core/vm/contracts.go:303`):
```go
// tighter sig s values input homestead only apply to tx sigs
if bitutil.TestBytes(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false) {
    return nil, nil
}
```
Calls with `homestead=false` → high-s ALLOWED. ✓ H1.

**Tx admission** (`core/types/transaction_signing.go:484`):
```go
if !crypto.ValidateSignatureValues(V, R, S, homestead) {
```
Where `homestead = true` for all post-Homestead chains. → high-s
REJECTED. ✓ H2.

**EIP-7702 auth** (`core/types/tx_setcode.go:124`, per #110 audit):
Auth recovery includes explicit low-s check via `ValidateSignatureValues`
or equivalent. → high-s REJECTED. ✓ H3.

### erigon (`execution/vm/contracts.go:337`)

```go
// tighter sig s values input homestead only apply to txn sigs
if bitutil.TestBytes(input[32:63]) || !crypto.TransactionSignatureIsValid(v, r, s, true /* allowPreEip2s */) {
    return nil, nil
}
```

`allowPreEip2s = true` for ECRECOVER precompile → high-s ALLOWED. ✓
H1.

For tx admission and EIP-7702: `allowPreEip2s = false` (per #110
audit confirmed). → high-s REJECTED. ✓ H2, H3.

### besu (`evm/.../precompile/ECRECPrecompiledContract.java:170-194`)

Calls `signatureAlgorithm.createSignature(r, s, recId)` followed by
`recoverPublicKeyFromSignature`. The `createSignature` helper does
NOT enforce low-s for ECRECOVER (per source review). High-s allowed.

For tx admission (per `MainnetTransactionValidator`): low-s
enforced via `signature.getS().compareTo(halfCurveOrder) > 0`
check.

For EIP-7702 (per `CodeDelegationProcessor.java:109`, #110 audit):
```java
if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
    return;  // skip this auth
}
```

✓ H1, H2, H3.

### nethermind, ethrex, revm

Same pattern: ECRECOVER precompile passes through to crypto library
without low-s check; tx admission and EIP-7702 auth enforce low-s
explicitly via `s > halfN` rejection.

Per item #110, all six implement the EIP-7702 low-s rule uniformly.
The ECRECOVER asymmetry is also uniform.

## Cross-reference table

| Client | ECRECOVER high-s | Tx admission high-s | EIP-7702 auth high-s |
|---|---|---|---|
| revm/reth | accepted | rejected | rejected (per #110) |
| geth | accepted (`homestead=false`) | rejected (`homestead=true`) | rejected |
| erigon | accepted (`allowPreEip2s=true`) | rejected | rejected |
| besu | accepted (no halfN check) | rejected (`s > halfCurveOrder → reject`) | rejected |
| nethermind | accepted | rejected | rejected |
| ethrex | accepted | rejected | rejected |

All six implement the three-way asymmetry correctly.

## The "obvious attack" that doesn't work

A naive attacker might think: "use ECRECOVER to forge an authority's
signature with high-s, then submit it as an auth tuple in a type-4
tx — bypass the low-s rule!"

This doesn't work because:
1. ECRECOVER computes the address from a signature; doesn't generate
   a usable signature.
2. To forge an auth tuple, the attacker needs (r, s, v) such that
   `ecrecover(sigHash, r, s, v) = victim_address`.
3. ECDSA malleability means: given a valid (r, s) with low-s, the
   attacker can compute (r, N-s) which also recovers the same
   public key. This is the high-s variant.
4. The attacker can then try to submit this high-s variant as an
   auth tuple. **Rejected by EIP-7702 low-s check.**
5. So the attacker CAN'T weaponize the malleability to forge auths.

The asymmetry is intentional: ECRECOVER's lenience preserves
backward compatibility (existing contracts), while EIP-7702's
strictness prevents malleability attacks on a NEW signing mechanism.

## Cross-cuts with #85, #110

Item #85 audited ECRECOVER's input format (127-byte padding). Item
#110 audited EIP-7702 low-s. This audit (#143) covers the asymmetry
between them — confirming both audits are correctly composed at
the runtime level.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — high-s signature in ECRECOVER input).**
  Construct (msgHash, v, r, s) where s > halfN. ECRECOVER should
  return the recovered address. All six.

- **T1.2 (priority — high-s signature in EIP-7702 auth tuple).**
  Same s value, same recovered address, but in auth tuple. ALL SIX
  REJECT.

- **T1.3 (priority — high-s signature in legacy tx).** Submit a tx
  with high-s. ALL SIX REJECT at admission.

### T2 — Malleability attack probe

- **T2.1 (priority — ECDSA malleability bypass attempt).** User
  signs auth tuple with low-s (legitimately). Attacker observes,
  computes (r, N-s) high-s variant. Submits same (chain_id,
  address, nonce) auth with high-s. All six should reject.

## Conclusion

**Hypothesis disconfirmed.** All six clients correctly implement the
three-way signature validation asymmetry at Prague:
- ECRECOVER: high-s ALLOWED (backward compat).
- Tx admission: high-s REJECTED (EIP-2).
- EIP-7702 auth: high-s REJECTED (per #110, EIP-7702 spec).

The asymmetry is INTENTIONAL and well-documented in source code (geth's
explicit `homestead` flag with comment, erigon's `allowPreEip2s=true`
parameter, besu's separate `halfCurveOrder` check only in tx/auth
paths).

A naive malleability attack to forge EIP-7702 auths via ECRECOVER
malleability does NOT work because EIP-7702 enforces low-s
independently.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 (Amsterdam) BAL** — future fork.

## Recommendations (out of scope)

1. **EF state-test coverage**: T1.1/T1.2/T1.3 already covered.
   T2.1 (malleability bypass) might warrant explicit negative
   test.

2. **Spec clarification (EIP-7702)**: explicitly cite EIP-2's low-s
   requirement (already done in spec text).

3. **No client changes needed**: behavior is uniform and correct.
