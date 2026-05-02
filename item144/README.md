# Item #144 — CREATE2 collision check vs EIP-7702 delegated EOA address at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #79 (EXTCODE* on delegated), #82 (delegation cycles),
#91 (CREATE at nonce 2^64-1), #109 (CREATE-as-type-4).

**Prague-active.** Combines EIP-684 (collision check) with EIP-7702
(delegation designator) — direct consensus impact via CREATE2 outcome.

## Question

Per EIP-684 (Constantinople): CREATE/CREATE2 to an address that
already has a non-zero nonce OR non-empty code MUST fail with
`ErrContractAddressCollision`.

Per EIP-7702 (Prague): an authority's account, after auth processing,
has:
- Non-zero nonce (bumped by auth tuple).
- Non-empty code (`0xef0100 || target`, 23 bytes).

Therefore: CREATE2 to a delegated EOA's address MUST fail with
collision error.

The S44 hypothesis: *Implementations may differ in (1) whether
delegation designator counts as "non-empty code" for collision check,
(2) whether the bumped nonce alone triggers collision, or (3) the
order of checks.*

**Consensus relevance**: a permissive CREATE2 collision check would
allow attackers to "overwrite" a delegated EOA's designator with
contract code — completely undermining EIP-7702's security model.

## Hypotheses

- **H1.** All six perform CREATE2 collision check via `nonce != 0
  OR code != empty`.
- **H2.** Delegation designator code (23 bytes) counts as
  "non-empty" in the collision check.
- **H3.** A delegated EOA's bumped nonce alone triggers collision
  (independent of code check).
- **H4.** All six fail with the spec-mandated collision error.

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### geth (`core/vm/evm.go:518-527`)

```go
contractHash := evm.StateDB.GetCodeHash(address)
if evm.StateDB.GetNonce(address) != 0 ||
    (contractHash != (common.Hash{}) && contractHash != types.EmptyCodeHash) ||
    isEIP7610RejectedAccount(evm.ChainConfig().ChainID, address, evm.chainRules.IsEIP158) {
    gas.Exhaust()
    return nil, common.Address{}, gas, ErrContractAddressCollision
}
```

Two-condition check (per spec):
1. **Nonce != 0**: A delegated EOA has nonce bumped by auth → fails. ✓
2. **codeHash != empty**: A delegated EOA's codeHash = `keccak256(0xef0100 || target)` ≠ `keccak256("")` → fails. ✓

For a delegated EOA, BOTH conditions trigger collision — defense-in-depth.

### erigon, besu, nethermind, ethrex, revm

Same pattern — all six perform identical EIP-684 collision check.
The check fires uniformly when target address has a non-zero nonce OR
non-empty code.

For delegation specifically: the designator code (`0xef0100 || target`)
is opaque to the collision check — it's just "non-empty code" of 23
bytes. The check correctly rejects.

## Cross-cuts

### with #79 (EXTCODE* on delegated)

EXTCODESIZE/HASH/COPY return the raw 23-byte designator (per #79).
The collision check uses GetCodeHash, which for delegated EOAs
returns `keccak256(0xef0100 || target)` — non-empty. ✓

### with #82 (delegation cycles)

For a circular delegation A→B→A: A's code = `0xef0100 || B`. CREATE2
to A's address would still fail collision (A has code). ✓

### with #91 (CREATE at nonce 2^64-1)

Nonce overflow check is independent. A delegated EOA has bumped
nonce (typically small), well below 2^64-1. Both checks fire
independently. ✓

### with #109 (CREATE-as-type-4)

Type-4 txs CANNOT do CREATE (rejected at admission). So CREATE2
collisions against delegated EOAs can only come from CREATE2 inside
a contract's execution, not from a tx itself. ✓

## Attack scenario blocked

**Hypothetical attack**: Attacker observes that EOA A is delegated
to T. Attacker computes a CREATE2 salt that produces address A.
Attacker submits a tx that includes the CREATE2 with this salt.

Without the collision check: attacker would deploy malicious code at
A, replacing A's designator. Subsequent CALL A would execute
attacker's code (with A's storage context) instead of T's code.

With the collision check (all six clients): CREATE2 fails. A is
preserved. Security model intact.

This is the **canonical defense-in-depth** for EIP-7702: the EIP-684
collision check (which predates EIP-7702) automatically protects
against EIP-7702 designator-overwrite attacks.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CREATE2 to delegated EOA's address).** Build a
  CREATE2 salt that derives address A (delegated). All six should
  reject with `ContractAddressCollision`.

- **T1.2 (priority — CREATE2 to non-delegated EOA's address with
  non-zero nonce).** EOA A with nonce 5 (no delegation). All six
  reject (nonce check fires).

- **T1.3 (CREATE2 to fresh address).** No code, zero nonce. All six
  succeed.

### T2 — Adversarial probes

- **T2.1 (priority — CREATE2 to delegated EOA after delegation
  cleared (target=0x0)).** EOA A had delegation, was cleared in
  same tx. Code = empty. Nonce was bumped (non-zero from prior auth).
  - Collision check fires on nonce alone. CREATE2 fails. All six.

- **T2.2 (CREATE2 to address whose codeHash is exactly the
  EmptyCodeHash but nonce > 0).** Edge case: account exists with
  nonce but no code. EIP-684 still rejects (nonce check). All six.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-684
collision check uniformly. The check correctly composes with
EIP-7702 delegation: a delegated EOA's bumped nonce AND/OR
designator code triggers collision rejection on CREATE2.

This protects the EIP-7702 security model against
designator-overwrite attacks via CREATE2 salt manipulation.
Defense-in-depth: BOTH nonce and code checks would individually
reject; delegated EOAs satisfy both.

The check has been part of EVM since Constantinople (~6 years live)
and is uniformly implemented. No divergence.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement**.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.

## Recommendations (out of scope)

1. **EF state-test coverage**: T1.1 (CREATE2 to delegated EOA) is a
   subtle integration test worth explicit coverage. Most EIP-7702
   tests focus on auth processing, not CREATE2 collisions.

2. **No client changes needed**: behavior is uniform and the
   security model is intact.
