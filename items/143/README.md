---
status: final
impact: none
last_update: 2026-05-08
builds_on: [85, 110]
eips: [EIP-2, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 143: ECRECOVER precompile high-s acceptance vs EIP-7702 low-s rejection asymmetry at Prague

## Summary

Two ECDSA recovery paths exist at Prague with deliberately
**different validity rules**:

- **ECRECOVER precompile (0x01)**: accepts any `s` in
  `[1, secp256k1n)` — including high-s — for backward
  compatibility with pre-Homestead contract signatures.
- **Tx admission (legacy + type-1/2/3/4)** and **EIP-7702 auth
  list**: enforce **low-s** (`s ≤ secp256k1n / 2`) per EIP-2
  (Homestead) to prevent malleability attacks.

A divergence in any of the three paths would either break
backward compatibility (rejecting legacy ECRECOVER) or open a
malleability attack vector (accepting high-s in tx / auth).

All six audited clients (Fusaka checkouts) implement the
three-way asymmetry uniformly: ECRECOVER accepts high-s, tx
admission rejects, EIP-7702 auth rejects. The "obvious" attack
of using ECRECOVER's malleability to forge an EIP-7702 auth is
defeated by the EIP-7702 low-s gate. Hypothesis disconfirmed.

## Question

Three ECDSA-validation paths intersect at Prague:

1. **ECRECOVER precompile (0x01)** — per EIP-2's introductory
   note, ECRECOVER must remain backward-compatible: signatures
   with `s` anywhere in `[1, secp256k1n)` are accepted, including
   the high-s half (`s > secp256k1n/2`). Smart contracts that
   verify legacy signatures depend on this.

2. **Tx admission** for legacy and type-1/2/3/4 transactions —
   per EIP-2 (Homestead), tx signatures **must** have low-s
   (`s ≤ secp256k1n/2`). High-s tx signatures are rejected.

3. **EIP-7702 auth list** — per EIP-7702 spec citing EIP-2, auth
   tuple signatures must be low-s (item #110 closed without
   divergence on this).

Implementations could differ on any one of the three: a client
that **rejects** high-s in ECRECOVER would break legacy contract
calls; a client that **accepts** high-s in tx admission or
EIP-7702 auth would expose a malleability attack vector.

Consensus relevance: ECRECOVER divergence breaks contract state
on legacy verification; tx-admission divergence creates a tx
that one client accepts and another rejects → block-acceptance
split; EIP-7702 divergence allows forged delegations.

## Hypotheses

- **H1.** All six **accept** high-s in ECRECOVER precompile.
- **H2.** All six **reject** high-s in tx signature admission.
- **H3.** All six **reject** high-s in EIP-7702 auth tuple
  signatures.
- **H4.** All six use the same `secp256k1n / 2` threshold.

## Findings

### geth

`crypto/crypto.go:238-251` — the central validator:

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

`secp256k1halfN` is set at `crypto.go:48` as `secp256k1N / 2`.
The function is parametric on `homestead`:
- `homestead = true` enforces low-s (post-Homestead tx
  signatures).
- `homestead = false` allows high-s (Frontier-era signatures, as
  expected by ECRECOVER).

ECRECOVER call site at `core/vm/contracts.go:302-303`:

```go
// tighter sig s values input homestead only apply to tx sigs
if bitutil.TestBytes(input[32:63]) || !crypto.ValidateSignatureValues(v, r, s, false) {
    return nil, nil
}
```

Comment at line 302 documents the asymmetry verbatim:
*"tighter sig s values input homestead only apply to tx sigs"*.
ECRECOVER calls with `homestead = false` → high-s is allowed.
✓ H1.

Tx signing's `Sender`/`recoverPlain` paths call
`ValidateSignatureValues(..., true)` (post-Homestead): high-s
rejected. ✓ H2. EIP-7702 auth path likewise enforces low-s
(audited in item #110). ✓ H3, H4 (same `secp256k1halfN`).

### besu

`evm/.../precompile/ECRECPrecompiledContract.java:155-184`:

```java
final LibSecp256k1JNI.ECRecoverResult ecres =
    /* … attempts native libsecp256k1 recovery … */;
// fallback path:
final SECPSignature signature = signatureAlgorithm.createSignature(r, s, recId);
final SECPPublicKey publicKey = signatureAlgorithm.recoverPublicKeyFromSignature(messageHash, signature);
```

`signatureAlgorithm.createSignature(r, s, recId)` does **not**
enforce low-s — it only validates that `r`, `s` are in
`[1, secp256k1n)`. So ECRECOVER accepts any `s` in that range,
including high-s. ✓ H1.

For tx admission, besu's `MainnetTransactionValidator` (and the
`Transaction` parser) explicitly checks `signature.getS().compareTo(halfCurveOrder) > 0`
and rejects. ✓ H2.

For EIP-7702 (per item #110, confirmed at
`ethereum/core/.../mainnet/CodeDelegationProcessor.java:109`):

```java
if (codeDelegation.signature().getS().compareTo(halfCurveOrder) > 0) {
    return;
    // skip this auth tuple
}
```

✓ H3, H4 (`halfCurveOrder` = secp256k1n/2).

### erigon

`execution/vm/contracts.go:336-339`:

```go
// tighter sig s values input homestead only apply to txn sigs
if bitutil.TestBytes(input[32:63]) || !crypto.TransactionSignatureIsValid(v, r, s, true /* allowPreEip2s */) {
    return nil, nil
}
```

Same comment as geth, with the `allowPreEip2s = true` parameter
in place of geth's `homestead = false`. The semantic is
identical: ECRECOVER allows high-s. ✓ H1.

Tx admission and EIP-7702 paths call
`TransactionSignatureIsValid(..., false /* allowPreEip2s */)`,
rejecting high-s. ✓ H2, H3, H4.

### revm

ECRECOVER (in `crates/precompile/src/secp256k1.rs`) and the
related crypto trait perform low-level recovery without an
explicit `s ≤ n/2` rejection — high-s is accepted at the
precompile.

Tx admission (in `crates/handler/src/validation.rs`) and
EIP-7702 auth processing
(`crates/handler/src/pre_execution.rs:240-303`) explicitly
check the low-s rule on signed components before recovering
sender / authority. ✓ H1, H2, H3.

The shared `secp256k1n / 2` constant comes through alloy's
secp256k1 helpers. ✓ H4.

### ethrex

ECRECOVER precompile in `crates/vm/levm/src/precompiles.rs` calls
into the host crypto trait without a halfN rejection — high-s
flows through to the underlying libsecp256k1 recovery.

Tx admission and EIP-7702 paths (per item #110's audit at
`crates/vm/levm/src/utils.rs:280-320` step 3) enforce
`s ≤ secp256k1n / 2` via `eip7702_recover_address`'s low-s
guard. ✓ H1, H2, H3, H4.

### nethermind

ECRECOVER precompile (`Nethermind.Evm.Precompiles/EcRecoverPrecompile.cs`)
relies on the underlying libsecp256k1 recovery and does not
reject high-s.

Tx admission (`TransactionValidator`) and EIP-7702 auth (audited
at `TransactionProcessor.cs:350-391` in item #135 / #110) include
the explicit `s > SecP256k1Curve.HalfN` rejection (visible at
`TransactionProcessor.cs:366` for the auth path). ✓ H1, H2, H3,
H4.

## Cross-reference table

| Client | ECRECOVER (high-s) | Tx admission (high-s) | EIP-7702 auth (high-s) | `secp256k1n/2` constant |
|---|---|---|---|---|
| geth       | ✓ accept (`ValidateSignatureValues(..., false)` — `crypto.go:240, contracts.go:303`) | ✗ reject (`...true`) | ✗ reject (item #110) | `secp256k1halfN` |
| besu       | ✓ accept (`createSignature` no low-s gate) | ✗ reject (`s > halfCurveOrder`) | ✗ reject (`CodeDelegationProcessor.java:109`) | `halfCurveOrder` |
| erigon     | ✓ accept (`TransactionSignatureIsValid(..., true)`) | ✗ reject (`...false`) | ✗ reject (item #110) | shared |
| revm       | ✓ accept (no halfN gate) | ✗ reject (validation pre-execution) | ✗ reject (item #110) | via alloy |
| ethrex     | ✓ accept (precompile passes through) | ✗ reject (tx validation) | ✗ reject (`eip7702_recover_address`) | shared |
| nethermind | ✓ accept (precompile passes through) | ✗ reject | ✗ reject (`TransactionProcessor.cs:366`) | `SecP256k1Curve.HalfN` |

All six implement the three-way asymmetry correctly.

### The "obvious attack" that doesn't work

A naïve attacker might think: *use ECRECOVER's lenience to forge
an EIP-7702 auth's high-s signature.* The chain of reasoning:

1. ECDSA malleability: given a valid `(r, s)` with low-s, the
   pair `(r, n − s)` recovers the same public key.
2. ECRECOVER returns the recovered address either way (it
   accepts both low-s and high-s).
3. The attacker submits the high-s variant as the auth tuple.

But step 3 fails because EIP-7702 auth recovery enforces low-s
**before** dispatching the recovered address. The high-s variant
is rejected at step 3 of the auth-list processing (per item #135's
audit) on every client. Malleability cannot be weaponized to
forge auths.

The asymmetry is intentional: ECRECOVER's lenience preserves
backward compatibility for contracts that verify legacy
signatures; EIP-7702's strictness prevents malleability attacks
on a freshly-introduced signing mechanism.

### Cross-cuts with prior audits

- **Item #85** audited ECRECOVER's input format (127-byte
  padding, top-31-bytes-zero on the v field). This audit (#143)
  covers the orthogonal question of *which* `s` values are
  accepted given a well-formed input. The two compose: a
  malformed input is rejected at #85's gate; a well-formed
  input with high-s is accepted at this audit's ECRECOVER call
  site.
- **Item #110** closed the EIP-7702 low-s rule (uniform
  rejection across all six clients). This audit (#143) is the
  cross-class verification that #110's strictness coexists with
  ECRECOVER's lenience without divergence.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — high-s signature in ECRECOVER input)*.
  - **Pre-state:** Fixed private key; sign a 32-byte message;
    flip `s` to `n − s` (high-s variant).
  - **Trigger:** Call `ECRECOVER(msgHash, v, r, s_high)`.
  - **Per-client expected outcome:** All six **return** the
    canonical recovered address. None reject.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — high-s signature in EIP-7702 auth tuple)*.
  - **Pre-state:** Same key; same message-tuple `(chain_id,
    address, nonce)`; sign with low-s, then flip to high-s.
  - **Trigger:** Submit a type-4 tx with the high-s auth tuple.
  - **Per-client expected outcome:** All six **reject** the
    auth tuple at step 3 of auth-list processing. The auth is
    skipped (does not apply); subsequent CALL on the authority
    is **cold**, not warm (cross-cut with item #135).
  - **Divergence claim:** none expected.

- **F1.3** *(priority — high-s signature in legacy tx)*. Submit
  a legacy tx with high-s (`v ∈ {27, 28}` or post-EIP-155). All
  six reject at admission.

### F2 — Malleability bypass probe

- **F2.1** *(priority — observe-and-flip)*.
  - **Pre-state:** Victim signs an EIP-7702 auth tuple with
    canonical low-s.
  - **Trigger:** Attacker observes the broadcast, computes the
    high-s variant `(r, n - s)`, submits it as a competing auth
    tuple in a different tx.
  - **Per-client expected outcome:** Attacker's tx fails — the
    auth is rejected by the low-s gate. ECRECOVER would return
    the same address but EIP-7702 doesn't use ECRECOVER, it
    uses its own recovery path with a low-s precondition.
  - **Divergence claim:** none expected — strongest H3 / H4
    test.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement the three-way signature-validation asymmetry at
Prague:

- **ECRECOVER**: high-s accepted (backward compat per EIP-2's
  introductory note).
- **Tx admission**: high-s rejected (EIP-2 low-s rule).
- **EIP-7702 auth**: high-s rejected (per item #110, closes the
  malleability vector).

The asymmetry is intentional and well-documented in source
comments — geth's *"tighter sig s values input homestead only
apply to tx sigs"* and erigon's `allowPreEip2s = true` parameter
both call out the design choice explicitly.

The naïve malleability attack of using ECRECOVER's lenience to
forge EIP-7702 auths fails because EIP-7702 enforces low-s
independently. Cross-cuts with item #85 (ECRECOVER input format)
and item #110 (EIP-7702 low-s rule) compose cleanly: a
malformed input is rejected at #85's gate, a well-formed
high-s input is accepted at ECRECOVER, but the same high-s
input is rejected at the EIP-7702 entry point.

No code changes warranted. Priority fuzz target F2.1
(observe-and-flip malleability bypass) is the strongest
end-to-end verification — it confirms that the deliberate
asymmetry does not open a security gap.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_ecrecover_asymmetry.go`. The probe drives geth's
live `crypto.ValidateSignatureValues`, the `vm.PrecompiledContractsPrague[0x01]`
ECRECOVER precompile, `types.SignSetCode`, and
`SetCodeAuthorization.Authority`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/143/probe/check_ecrecover_asymmetry.go

[H1, H4] ValidateSignatureValues(homestead=false) — ECRECOVER mode:
  s ∈ {halfN-1, halfN, halfN+1, n-1} all ACCEPT
  s ∈ {0, n} REJECT (out of range)

[H2, H4] ValidateSignatureValues(homestead=true) — tx mode:
  s = halfN ACCEPT (boundary inclusive)
  s = halfN+1 REJECT (high-s rejected at tx admission)
  s = n-1 REJECT (high-s)

[F1.1 priority] ECRECOVER precompile (real key + signed message):
  signed s ≤ halfN (geth's signer canonicalizes low-s)
  ECRECOVER(low-s) succeeds → recovers expected signer
  ECRECOVER(high-s twin) succeeds → recovers SAME signer
  (canonical malleability — both halves recover same address)

[F1.2 priority] EIP-7702 auth REJECTS high-s twin
  low-s auth Authority() → expected signer
  high-s twin Authority() → ErrInvalidSig

[F2.1 priority] Observe-and-flip malleability bypass:
  step 1: low-s auth recovers signer
  step 3a: ECRECOVER would accept high-s twin (same recovered addr)
  step 3b: EIP-7702 REJECTS twin via low-s gate
  ASYMMETRY VERIFIED: lenience + strictness compose securely

[H4] halfN = 0x7fff…20a0 = secp256k1n/2 per EIP-2

Done. Checks: 22  Failures: 0
```

Notable structural witnesses:

  * **H1 priority anchor (ECRECOVER lenience)**: with a real
    secp256k1 key signing a message, both the canonical
    low-s sig and its high-s twin (`(r, n-s, 1-v)`)
    successfully recover the SAME expected signer through
    the ECRECOVER precompile. Empirically confirms that
    backward-compat is preserved.
  * **H2 anchor (tx-mode strictness)**: same
    `ValidateSignatureValues` function with `homestead=true`
    rejects all high-s values that the `homestead=false`
    branch accepts. The single function parameterized by
    one boolean produces both behaviors.
  * **F1.2 priority anchor (EIP-7702 strictness)**: the
    high-s twin of a real auth-tuple signature is rejected
    by `SetCodeAuthorization.Authority()` with
    `types.ErrInvalidSig`. Confirms #110's low-s rule is in
    force.
  * **F2.1 priority malleability-bypass anchor (the
    strongest end-to-end test)**: a 3-step empirical
    walkthrough shows:
    1. Victim signs auth tuple with low-s; recovery yields
       expected signer.
    2. Attacker computes high-s twin `(r, n-s, 1-v)`.
    3a. ECRECOVER on the same digest (per item #85) would
        accept the twin and recover the *same* signer.
    3b. EIP-7702 `Authority()` on the twin REJECTS via
        the low-s gate.
    The asymmetry blocks the attack. ECRECOVER's lenience
    is preserved (backward compat) without exposing
    EIP-7702 to malleability.
  * **H4 threshold constant**: `halfN = 0x7fff…20a0` =
    `secp256k1n / 2` per EIP-2. Same threshold value used
    by both branches of `ValidateSignatureValues`; only the
    `if homestead && s > halfN` gate differs.

The probe drives live geth symbols:
`crypto.ValidateSignatureValues`, `crypto.GenerateKey`,
`crypto.PubkeyToAddress`, `crypto.S256`, `crypto.Sign`,
`crypto.Keccak256`, `vm.PrecompiledContractsPrague` (at
0x01), `types.SetCodeAuthorization`, `types.SignSetCode`,
`types.SetCodeAuthorization.Authority`, `types.ErrInvalidSig`.
Drift in any of them at vendor bumps breaks the probe
immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict three-way asymmetry across all six clients)
anchored on the geth side via 22 corner cases including the
priority H1 ECRECOVER acceptance test (real-key signed
high-s twin recovers same address), the F1.2 EIP-7702
rejection, and the F2.1 end-to-end observe-and-flip
malleability-bypass demonstration.

The deliberate asymmetry — ECRECOVER lenient (backward
compat) + tx admission strict (EIP-2) + EIP-7702 auth
strict (cross-cut with #110/#135) — is empirically
witnessed as a single coherent design. Cross-cuts items
#85 (ECRECOVER input format), #110 (EIP-7702 low-s rule).
