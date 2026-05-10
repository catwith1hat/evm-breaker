---
status: final
impact: none
last_update: 2026-05-10
builds_on: [160, 165]
eips: [EIP-684, EIP-1014, EIP-7928]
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
The would-be contract is NOT created; no init code runs. The
collision-check requires reading the target's nonce/code, which
is a state read. Spec: the would-be address must appear in BAL
via the access-list / read-list path with empty change set.

## Question

For a tx that issues `CREATE2` to address `T` where `T` already
has non-empty code (collision):

  1. Is `T` present in the BAL `AccountChanges`?
  2. Are `T`'s nonce/code shown as unchanged (no entries)?
  3. If init code partially executed before the collision was
     detected, would any of its SSTOREs leak into BAL?
     (Spec/implementations: collision is detected BEFORE init
     code runs.)
  4. Is the sender's value transfer rolled back, leaving no
     balance entry for `T`?
  5. Does CREATE-via-sender-nonce-collision behave the same?

## Hypotheses

- **H1.** Collision detection happens BEFORE init code execution
  in all six clients (per the standard EIP-684 implementation).
- **H2.** The would-be target `T` is read (nonce + code) to
  detect the collision; this access lands in BAL via the
  access-list / read-list path. Spec-aligned across all clients.
- **H3.** Value transfer to `T` is rolled back on collision; no
  balance entry for `T`.
- **H4.** revm/reth: post-hoc state-delta recorder may or may not
  capture the read-only nonce/code check. **Possible 5-vs-1 split.**

## Findings

### geth

**Confirmed spec-aligned (2026-05-10).**

`vendor/go-ethereum/core/vm/evm.go:509-574` — CREATE/CREATE2 path:

  * Line 554: `evm.StateDB.AddAddressToAccessList(address)` —
    target unconditionally added to access list BEFORE collision
    check.
  * Lines 561-573: collision check via `evm.StateDB.GetNonce(address)`
    and `evm.StateDB.GetCodeHash(address)`.
  * On collision: returns at line 573 — init code never runs.
  * Value transfer (line 604) happens post-collision-check —
    never executed on collision.

### besu

**Confirmed spec-aligned (2026-05-10).**

`vendor/besu/evm/src/main/java/org/hyperledger/besu/evm/processor/ContractCreationProcessor.java:139-148`:

  * Line 139: `getOrCreate(contractAddress)` — invokes the
    WorldUpdater, loads the account, marks access via
    EIP-2929 warm-up.
  * Line 140: `frame.getEip7928AccessList().ifPresent(t ->
    t.addTouchedAccount(contractAddress))` — explicit BAL touch.
  * Line 141: `accountExists(contract)` — reads
    `contract.getNonce()`, `contract.getCode()`,
    `contract.isStorageEmpty()`.
  * Lines 145-146: collision causes `ILLEGAL_STATE_CHANGE` halt
    BEFORE init code runs (line 154 only on success).

### erigon

**Confirmed spec-aligned (2026-05-10).**

`vendor/erigon/execution/vm/evm.go:640-704`:

  * Line 640: `evm.intraBlockState.MarkAddressAccess(address,
    false)` — target marked accessed BEFORE collision check.
  * Lines 647-659: explicit reads of `GetCodeHash(address)`,
    `GetNonce(address)`, `HasStorage(address)`.
  * On collision: return at line 672 — init code never runs.
  * Value transfer (line 682) post-collision-check.

### revm

**Confirmed spec-aligned (2026-05-10).**

The audit team initially suspected H4 (5-vs-1 reth deviation),
but the source is dispositive against:

`vendor/revm/crates/context/src/journal/inner.rs:567-629`:

  * Line 318 (precondition to `create_account_checkpoint`):
    `journal.load_account(created_address)` — explicitly loads
    the would-be target's account, journaled via
    `Self::touch_account()` at line 604.
  * Lines 585-588: collision check reads
    `target_acc.info.code_hash` and `target_acc.info.nonce`.
  * On collision: line 586 reverts the journal — init code
    never runs.
  * Value transfer (lines 611-623): only on success.

The collision-check load DOES enter the journal (and thus
`EvmState`), so the post-hoc recorder captures it. revm
correctly emits an empty-`BalWrites` entry for the would-be
target. Same mechanism as #164 C3's account-level inclusion
(which is already confirmed spec-aligned for revm).

### ethrex

**Confirmed spec-aligned (2026-05-10).**

`vendor/ethrex/crates/vm/levm/src/execution_handlers.rs:121-154`:

  * Lines 127-129: `recorder.record_touched_address(new_contract_address)`
    — **explicit BAL touch BEFORE collision check**. Most
    direct EIP-7928 integration of any client.
  * Lines 131-139: `get_account_mut(new_contract_address)` +
    `create_would_collide()` check.
  * On collision: revert at line 133-139 — init code never
    runs.
  * Value transfer (line 143): only on success.

### nethermind

**Confirmed spec-aligned (2026-05-10).**

`vendor/nethermind/src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Create.cs:202-209`:

  * Line 190: warm-up of the would-be target via EIP-2929
    machinery.
  * Line 204: `state.IsNonZeroAccount(contractAddress, out
    bool accountExists)` — reads nonce/code synchronously
    via the world state (which routes the read through
    `TracedAccessWorldState` for BAL recording).
  * On collision: line 206 — gas refunded, stack pushed zero,
    init code never runs.
  * Value transfer (line 219): post-collision-success.

## Cross-reference table

| Aspect | spec | geth | besu | erigon | nethermind | ethrex | reth/revm |
|---|---|---|---|---|---|---|---|
| Would-be target T in BAL | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| T has empty change set on collision | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Sender balance unchanged (value rollback) | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| No leaked init-code storage writes for T | required | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Recording mechanism | explicit AddAddressToAccessList | explicit addTouchedAccount | explicit MarkAddressAccess | implicit via TracedAccessWorldState | explicit record_touched_address | implicit via journal touch |

**Minor architectural note**: sender-nonce increment timing varies
on collision. geth/erigon/nethermind bump sender nonce BEFORE
collision check (so nonce is incremented even on collision); besu/
revm bump as part of create-account (post-check, so nonce stays
on collision). EIP-684 doesn't mandate either — both are
spec-compliant. Affects sender's BAL entry shape (nonceChanges
present vs. absent for the failed-create tx) but not consensus.

## Empirical tests

  * **F1 — CREATE2 collision with simple bytecode.** Pre-state:
    `T = CREATE2(sender, salt, init_code)` already has code.
    Tx: contract C issues CREATE2 with same `(salt, init_code)`.
    Expected: tx succeeds at top level (CREATE returns 0); `T`
    in BAL with empty change set; sender balance decreased only
    by gas + base CREATE costs.
  * **F2 — CREATE2 collision with init code that would write
    storage.** Init code: `PUSH1 1; PUSH1 0; SSTORE; STOP`.
    Expected: init code never runs; `T` in BAL with NO storage
    entries (rule 5-style demote not applicable — there's nothing
    to demote because no SSTORE happened).
  * **F3 — CREATE-via-sender-nonce collision.** Reset sender
    nonce to a value where the CREATE address collides with a
    pre-existing contract. Same expected outcome shape as F1.
  * **F4 — Successful CREATE (negative control).** Same shape
    but no collision; verify normal-path BAL emits nonce/code
    changes for the new contract.

## Conclusion

**Source-level verified 2026-05-10. No divergence found.**

All six clients implement EIP-684 collision detection correctly:

  1. Collision-check loads the would-be target's nonce/code
     synchronously, routing through the access-list /
     read-list / journal-touch path that populates the BAL.
  2. Collision is detected BEFORE init code runs — no leaked
     storage writes from a partially-executed constructor.
  3. Value transfer is rolled back on collision — no balance
     entry for the failed target.
  4. The would-be target appears in BAL with empty change
     set, matching the spec.

Critically, **revm/reth shows no deviation** here despite the
team's initial H4 suspicion: revm's `journal.load_account()` is
called explicitly at line 318 of `inner.rs` before the collision
check, journaling the access into `EvmState`. The post-hoc BAL
recorder picks it up via the empty-`BalWrites` mechanism that
#164 already confirmed works at the account level.

## Empirical anchor (2026-05-10)

`probe/check_create2_collision_bal.go` drives geth via
`core.ApplyTransactionWithEVM` with two scenarios:

| Case | Setup | Expected |
|---|---|---|
| C1 | Pre-existing code at `T = CREATE2(caller, salt, init)` | T in BAL with empty change set; T's existing code preserved |
| C2 | No pre-existing code at T (negative control) | T in BAL with `code` and `nonceChanges` fields |

Run:

```
$ cd vendor/go-ethereum && go run \
    ../../items/179/probe/check_create2_collision_bal.go

Setup:
  caller    = 0x…c0de (issues CREATE2)
  salt      = 0x000…0dead
  predicted = 0xd8e2f1f4…  (CREATE2(caller, salt, init_code))

=== C1: CREATE2 collision (predicted target has pre-existing code) ===
    pre-state: predicted address has 5 bytes of code
…BAL contains predicted address with bare body only:
  { "address": "0xd8e2f1f4…" }
…
    PASS  predicted target T in BAL
          (spec: collision-check read should surface T)
    PASS  T has NO new codeChanges (init code never ran)
    PASS  T has NO new nonceChanges from the failed CREATE2
    PASS  T has NO storageChanges (init never executed SSTORE)
    PASS  T has NO balanceChanges (no value transfer succeeded)
    PASS  post-state: predicted address still has its original
          code (5 bytes pre, 5 bytes post)

=== C2: successful CREATE2 (negative control, no pre-existing code) ===
…BAL contains the new contract with code + nonceChanges…
    PASS  newly-created contract IN BAL
    PASS  newly-created contract HAS code field
          (successful deploy emits codeChanges)
    PASS  newly-created contract HAS nonceChanges
          (EIP-161 starts new contract at nonce=1)

Done. Checks: 9  Failures: 0
```

9/9 PASS:

  * **C1 (collision)**: T appears in BAL with empty change set —
    the access-list path captured the collision-check load. T's
    pre-existing code is unchanged in state (init code never
    ran). No leaked storage / balance / nonce changes.
  * **C2 (success)**: T appears in BAL with `code` and
    `nonceChanges` — confirms the negative control: the same
    BAL recording machinery emits non-empty change sets when
    the CREATE2 succeeds.

Mechanism: at `core/vm/evm.go:554` the target is unconditionally
added to the access list BEFORE the collision check at lines
561-573. The access-list path populates the BAL read-list
synchronously.

Per #179 §Findings, all six clients route the collision-check
load through equivalent access-list / journal-touch paths.

Status: `source-code-reviewed → final`. Impact: `none`
unchanged. Item closed unless a regression is introduced.
