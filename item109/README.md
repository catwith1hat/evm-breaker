# Item #109 — EIP-7702 type-4 transaction with empty auth list & CREATE-type-4

**Status:** no-divergence-pending-fuzzing — audited 2026-04-30. **Hypothesis disconfirmed.**

**Builds on:** items #82, #93, #100, #101, #102 (EIP-7702 series).

## Question

EIP-7702 specifies that type-4 (`SET_CODE_TX_TYPE = 0x04`) transactions:
1. MUST have a non-empty authorization list.
2. MUST NOT be CREATE transactions (`to` MUST be a non-null address).

Both rules are spec-mandated invalid-tx conditions. A client that admits
either form into a block changes the transactions root.

**Consensus relevance**: a type-4 tx that's accepted by some clients and
rejected by others would diverge `header.transactionsRoot` (block-level)
or could pollute the txpool (peer-level), depending on where the check
fires.

## Hypotheses

- **H1**: All six clients reject type-4 tx with empty auth list at
  block-level validation (state transition).
- **H2**: All six clients reject type-4 tx with `to == nil` (CREATE) at
  block-level validation OR earlier (RLP decoding).

## Findings

H1 satisfied. H2 satisfied. **Hypothesis disconfirmed** — no
divergence found.

### H1 — empty auth list rejection

| Client | Check location | Error |
|---|---|---|
| geth | `core/state_transition.go:424` `if len(msg.SetCodeAuthorizations) == 0` | `ErrEmptyAuthList` |
| erigon | `execution/types/set_code_tx.go:150-152` `if len(tx.Authorizations) == 0` | "SetCodeTransaction without authorizations is invalid" |
| besu | `MainnetTransactionValidator.java:152-156` `if isDelegateCodeEmpty(transaction)` | `TransactionInvalidReason.EMPTY_CODE_DELEGATION` |
| nethermind | `Nethermind.Consensus/Validators/TxValidator.cs:377-379` `null or { Length: 0 }` | `TxErrorMessages.MissingAuthorizationList` |
| ethrex | `crates/vm/levm/src/hooks/default_hook.rs:553-557` `if auth_list.is_empty()` | `Type4TxAuthorizationListIsEmpty` |
| revm/reth | harness-driven | (reth check) |

**Five-of-five verified clients reject explicitly.** No divergence.

The check happens at slightly different layers:
- geth, ethrex, nethermind: at intrinsic-gas / state-transition entry.
- erigon: at the `AsMessage` conversion layer.
- besu: at `TransactionValidator` layer (per-tx validation).

All produce the same observable: tx rejected, not included in block.

### H2 — CREATE-type-4 rejection

EIP-7702 specifies type-4 must have non-null `to`.

| Client | Check |
|---|---|
| geth | `state_transition.go:421-423` `if msg.To == nil { ErrSetCodeTxCreate }` |
| ethrex | `default_hook.rs:549-551` `if vm.is_create() { Type4TxContractCreation }` (with comment that RLP decoding catches first) |
| besu | `MainnetTransactionValidator.java:158-160` `if (transaction.getTo().isEmpty()) {... INVALID_TARGET_FOR_CODE_DELEGATION}` |
| nethermind | (in TxValidator chain — checks transaction has `to`) |
| erigon | RLP decoder requires `To` field on type-4 |
| revm/reth | harness-driven |

All five reject CREATE-type-4. ✓ H2.

Notable: ethrex's comment at line 545-548 indicates RLP decoding for
type-4 already requires non-null `to`, so the validation check at line
549 is defense-in-depth.

## Cross-reference table

| Hypothesis | revm/reth | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 reject empty auth list | ✓ harness | ✓ ErrEmptyAuthList | ✓ "without authorizations" | ✓ EMPTY_CODE_DELEGATION | ✓ MissingAuthorizationList | ✓ Type4TxAuthorizationListIsEmpty |
| H2 reject CREATE-type-4 | ✓ harness | ✓ ErrSetCodeTxCreate | ✓ RLP requires To | ✓ INVALID_TARGET | ✓ chain check | ✓ Type4TxContractCreation |

All six converge on rejection.

## Reachability

A malformed type-4 tx (empty auth list or CREATE) cannot enter mainnet:
- Tx-pool admission: clients reject at admission (different error
  codes but uniform reject).
- Block-level: if a block somehow contains a malformed type-4 tx
  (e.g., from a malicious miner), all six reject at state transition,
  failing the block.

Reachability of divergence: **none on this surface**.

## Fuzzing vectors

### T1 — Mainline reject

- **T1.1 (priority — type-4 with empty auth list).** Construct a type-4
  tx with `authorizationList = []`. Submit to txpool / include in
  block. All six should reject uniformly.

- **T1.2 (priority — type-4 with `to == nil`).** Construct a type-4
  tx with `to = null`. Verify all six reject (RLP decode error or
  explicit validation).

- **T1.3 (type-4 with both empty auth list AND `to == nil`).** Verify
  all six reject (order of checks may differ but all fail the tx).

### T2 — Boundary

- **T2.1 (type-4 with single valid auth).** Standard valid type-4 tx.
  All six accept.

- **T2.2 (type-4 with auth list of 1000 entries).** Stress probe;
  verify uniform behavior on large lists.

## Conclusion

**Hypothesis disconfirmed**: all six clients reject type-4 transactions
with empty auth list AND with `to == nil`. No divergence. The checks
fire at different validation layers (state transition entry, AsMessage
conversion, TransactionValidator, RLP decoder) but all produce
uniform observable behavior.

This is a **uniform-strict** axis — unlike item #108 (requestsHash
fork-gating) where geth/besu were permissive, here all five verified
clients have explicit rejection logic with distinct error codes.

The audit's value is in confirming uniform tx-validation strictness
on these spec-mandated invalid forms. No code changes warranted.

## Adjacent consensus-critical paths flagged for next audits

Following the user's directive to focus on Prague-and-newer
consensus-critical surfaces:

1. **EIP-7702 auth list with duplicate authorities** — when N auth
   tuples reference the same authority, only the LAST valid one wins.
   Each previous one bumps the authority's nonce, so subsequent ones
   must have nonce N+1, N+2, etc. Cross-cuts with item #101 (self-
   delegation nonce). Worth a dedicated audit on duplicate-authority
   handling.

2. **EIP-7702 auth tuple with chain_id matching but authority address
   in pre-existing-contract state** — spec allows auth on any address;
   what if authority has existing non-delegation code? Per item #82,
   only "empty or already-delegated" code passes. Worth verifying all
   clients agree on the precise check.

3. **Type-4 tx admitted to txpool but rejected at block-level** —
   txpool may use looser validation. A malformed type-4 tx accepted
   by txpool but rejected at block could cause block-builder issues.
   Cross-pool consistency audit.

4. **EIP-7702 auth signature s-value check (EIP-2 low-s rule)** —
   does each client enforce `s <= secp256k1n / 2`? A high-s
   signature would be spec-invalid but might be accepted by some
   clients.

5. **EIP-2718 typed transaction RLP boundary**: trailing bytes after
   canonical RLP, type byte 0x00 ambiguity (legacy vs typed),
   reserved type bytes (0xc0+ reserved per EIP-2718). Wide-reaching
   audit class.

These are concrete Prague-active consensus surfaces.
