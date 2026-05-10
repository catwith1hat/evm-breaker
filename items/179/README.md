---
status: drafting
impact: unknown
last_update: 2026-05-10
builds_on: [160, 165]
eips: [EIP-684, EIP-1014, EIP-7928]
splits: []
# main_md_summary: EIP-684 (and CREATE2 by extension) makes a CREATE collision (target address has nonce > 0 or non-empty code) fail the deployment. The new contract is NOT created. Question: does the BAL still record the would-be address as touched, since the EVM did read its existing nonce/code? And does the failed-init storage/balance flow correctly? Per-client behaviour unverified. Spawned from #160's adjacent-surface review.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 179: EIP-7928 CREATE / CREATE2 collision BAL recording

## Summary

EIP-684 (and EIP-1014's CREATE2) requires that deploying to an
address with non-zero nonce OR non-empty code fails the CREATE.
The would-be contract is NOT created; no init code runs (or
init-code reverts before any state changes).

This composes with EIP-7928's recording requirements:

  * The CREATE opcode handler must read the would-be target's
    nonce / code to detect the collision — those are state reads.
  * Per spec, the would-be address should appear in BAL via the
    access-list / read-list path.
  * Sender's nonce gets bumped (regular CREATE side-effect).
  * Value transferred to the new address is rolled back on
    collision.

Two failure modes worth distinguishing:

  * **CREATE2 collision**: deterministic address; deploy fails
    because target already has state.
  * **CREATE collision via sender-nonce conflict**: extremely
    rare on mainnet but theoretically possible.

The audit yield concentrates on:

  1. Does the would-be address enter the BAL?
  2. If sender sent value with the failed CREATE, does the BAL
    show the value rollback (sender's balance unchanged)?
  3. Does any inner-frame state from a partially-executed init
     code surface as `storage_reads` (per the #165-style
     write-erased-but-read-recorded path)?

## Question

For a tx that issues `CREATE2` to address `T` where `T` already
has non-empty code (collision):

  1. Is `T` present in the BAL `AccountChanges`?
  2. Are `T`'s nonce/code shown as unchanged (no entries)?
  3. If init code partially executed before the collision was
     detected, would any of its SSTOREs leak into BAL?
     (Spec/implementations: collision is detected BEFORE init
     code runs, so this is a non-issue — but worth confirming.)
  4. Is the sender's value transfer rolled back, leaving no
     balance entry for `T`?
  5. Does CREATE-via-sender-nonce-collision behave the same?

## Hypotheses

- **H1.** Collision detection happens BEFORE init code execution
  in all six clients (per the standard EIP-684 implementation).
  Init-code state is never partially applied.
- **H2.** The would-be target `T` is read (nonce + code) to
  detect the collision; this access lands in BAL via the
  access-list / read-list path. Spec-aligned across all clients.
- **H3.** Value transfer to `T` is rolled back on collision; no
  balance entry for `T`. Sender's balance unchanged (modulo
  intrinsic + 32000 CREATE base cost charged to sender).
- **H4.** revm/reth: the post-hoc state-delta recorder may or
  may not capture the read-only nonce/code check. If `EvmState`
  doesn't get a "Loaded" entry for `T`, then `T` is omitted from
  BAL. **Possible 5-vs-1 split.** Same root cause as #164's
  account-level surface.
- **H5.** CREATE2 address is computed deterministically from
  `(sender, salt, init_code)`; the target address calculation
  itself isn't a state access. The state access happens when the
  EVM checks `T`'s pre-state. If a client computes the address
  but never reads `T`'s state (e.g., via a fast-path in the
  collision check), `T` might be absent from BAL.

## Findings

### geth

**TBD** — verification needed. Mapping: `vendor/go-ethereum/core/vm/evm.go`
`Create2()` and the underlying `create()` helper at the
collision-check site. Look for `evm.StateDB.GetNonce(targetAddr)`
or `.GetCodeHash(targetAddr)` calls before the `if !isAlive
{...} else { ErrContractAddressCollision }` branch.

### besu

**TBD** — verification needed.

### erigon

**TBD** — verification needed.

### revm

**TBD** — verification needed. Open question: whether the
collision check loads the would-be target into `EvmState`.

### ethrex

**TBD** — verification needed.

### nethermind

**TBD** — verification needed.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Would-be target `T` in BAL | required (read) | TBD | TBD | TBD | TBD | TBD | TBD |
| `T` has empty change set (no nonce/code/storage changes) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| Sender balance unchanged (value rollback) | required | TBD | TBD | TBD | TBD | TBD | TBD |
| No leaked init-code storage writes for `T` | required | TBD | TBD | TBD | TBD | TBD | TBD |

## Empirical tests

  * **F1 — CREATE2 collision with simple bytecode.** Pre-state:
    `T = CREATE2(sender, salt, init_code)` already has code.
    Tx: contract C issues CREATE2 with same `(salt, init_code)`.
    Expected canonical: tx succeeds at top level (CREATE returns
    0); `T` in BAL with empty change set; sender balance
    decreased only by gas + base CREATE costs.
  * **F2 — CREATE2 collision with init code that would write
    storage.** Init code: `PUSH1 1; PUSH1 0; SSTORE; STOP`.
    Expected canonical: init code never runs because collision
    is detected first; `T` in BAL with NO storage entries.
  * **F3 — CREATE-via-sender-nonce collision.** Reset sender
    nonce to a value where the CREATE address collides with a
    pre-existing contract. Same expected outcome shape as F1.
  * **F4 — Successful CREATE (negative control).** Same shape
    but no collision; verify normal-path BAL emits nonce/code
    changes for the new contract.

F1 is the minimum reproducer.

## Conclusion

**Drafting.** Hypothesis stub. Likely outcome: spec-aligned
across all six clients on the read-side (collision check reads
target's nonce/code → access-list path populates BAL), with a
possible reth/revm deviation on the account-level inclusion
front per the same #164 root cause.

Source-code-review pass needed; the key question is whether
each client's CREATE2 collision-check codepath calls
`getStateObject(target)` (or equivalent) — and whether reth's
post-hoc `EvmState` capture sees that load.
