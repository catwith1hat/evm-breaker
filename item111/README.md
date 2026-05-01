# Item #111 — EIP-7702 auth signature y_parity ∈ {0,1} enforcement

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** item #110 (low-s rule). **Prague-active consensus surface.**

## Question

EIP-7702 spec mandates `y_parity ∈ {0, 1}` for auth signatures (no
EIP-155-style `v = 27/28` or chain_id-mixed values). A signature with
`y_parity == 27` (legacy v) or any value > 1 must be rejected.

**Consensus relevance**: same as low-s — a permissive client recovers a
different (or wrong) authority address than strict clients →
state-root divergence at reachability A.

## Findings

All six clients enforce y_parity ∈ {0, 1}:

- **geth** (`crypto/crypto.go:240-251`): `ValidateSignatureValues`
  returns false if `(v == 0 || v == 1)` is false. Called from
  `tx_setcode.go:123` for auth recovery.
- **erigon** (`execution/types/authorization.go:80-82`): explicit
  `if yParity > 1 { return nil, errors.New("invalid y parity value") }`.
- **besu** (`crypto/algorithms/.../AbstractSECP256.java`): signature
  recovery enforces v ∈ {0, 1} internally. CodeDelegation signature
  field is parsed with strict v validation.
- **nethermind** (`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:377`):
  explicit `authorizationTuple.AuthoritySignature.V - Signature.VOffset > 1`
  rejection (where VOffset = 27, so this checks `(V - 27) > 1` ≡
  v ∉ {27, 28} ≡ y_parity ∉ {0, 1}).
- **ethrex** (`crates/vm/levm/src/utils.rs:217-218`): explicit
  `if auth_tuple.y_parity != U256::one() && auth_tuple.y_parity != U256::zero()`
  rejection.
- **revm** via alloy `SignedAuthorization::recover_authority()`:
  alloy's parity field is typed as `Parity` (enum {Eip155, NonEip155,
  Parity}) constrained to valid values.

All six reject y_parity ∉ {0, 1}.

## Conclusion

**Hypothesis disconfirmed**. All six clients enforce y_parity ∈ {0, 1}
on EIP-7702 auth signatures via different idioms. No divergence.

This completes the EIP-7702 auth signature validation triplet:
- s ≤ secp256k1n / 2 (item #110)
- y_parity ∈ {0, 1} (this item)
- 0 < r < secp256k1n (uniform across all clients via signature
  validation; not separately audited as it's standard ECDSA).

## Adjacent Prague-active consensus paths still untouched

1. **Receipt `cumulativeGasUsed` accumulation across typed transactions**
   — must match across clients exactly. Receipt RLP encoding for type-3
   blob txs and type-4 set-code txs.

2. **EIP-2718 typed transaction RLP boundary**: trailing bytes after
   canonical RLP, type byte 0x00 ambiguity, reserved 0xc0+ rejection.

3. **EIP-7702 auth tuple processing order**: when N auth tuples have
   the same authority, the *last valid* auth wins — verifies all six
   clients process in list order and overwrite correctly.

4. **`block.gas_limit` validation at Prague**: max bound, parent-vs-
   child rate limit.

5. **EIP-7691 blob constants at Prague** (target=6, max=9) — already
   covered by #45b/#62 but worth a focused re-audit if not already.
