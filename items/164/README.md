---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [160]
eips: [EIP-2929, EIP-7928]
splits: [reth]
# main_md_summary: revm/reth records BAL via post-hoc EvmState delta capture; the other five clients instrument opcodes (BALANCE/EXTCODE*/CALL family) directly. Hypothesis: accessed-but-unchanged addresses produce a 1-vs-5 split.
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 164: EIP-7928 BAL recording model — post-hoc state-delta vs per-opcode instrumentation

## Summary

EIP-7928 §"Scope and Inclusion" mandates that the BAL include
addresses **even when no state change occurs** — explicitly:
targets of `BALANCE`, `EXTCODESIZE`, `EXTCODECOPY`,
`EXTCODEHASH`, `CALL`, `CALLCODE`, `DELEGATECALL`, `STATICCALL`
(even if they revert), the tx sender, the tx recipient (even on
zero-value transfers), `SELFDESTRUCT` beneficiaries, etc. The
inclusion test is "was the address read or touched", not "did
state change".

Five of the six audited clients implement this with **per-opcode
instrumentation**: every state-accessing opcode (or its gas
calculator) explicitly calls a recorder hook (`addTouchedAccount`,
`record_touched_address`, `MarkAddressAccess`,
`AddAccountRead`, etc.) that places an empty `AccountChanges`
entry into the BAL builder.

revm/reth uses a **fundamentally different model**: revm's
`EvmState` is a journal of mutations only, and BAL recording
happens at `commit()` time by iterating over `EvmState` and
calling `bal_builder.update_account()` for each **changed**
account
(`vendor/revm/crates/database/interface/src/bal.rs:198–212`).
There is no per-opcode recorder hook in revm. Read-only
accesses (e.g., a `STATICCALL` to a contract that does not
mutate state) are present in revm's `accessed_addresses` set
(EIP-2929 warm/cold tracking), but not necessarily in
`EvmState` deltas.

This produces a candidate **1-vs-5 split** on every block whose
execution trace contains accessed-but-unchanged addresses. The
hypothesis is that revm/reth omits those addresses from
`AccountChanges`, while the other five clients include them
with empty change lists. The header `block_access_list_hash`
would diverge bit-for-bit on any such block.

## Question

For every address that is read by a state-accessing opcode but
not mutated during a block:

  1. Is it included in revm/reth's `BlockAccessList`?
  2. Is it included in geth, besu, erigon, nethermind, ethrex's
     `BlockAccessList`?
  3. If revm/reth's recording flow is genuinely state-delta-only,
     does its `commit()` path detect the access list via
     `EvmState.touched()` flags, or does it skip
     untouched-but-accessed entries entirely?
  4. Does the divergence produce different
     `block_access_list_hash` values for the same valid block?

## Hypotheses

- **H1.** geth, besu, erigon, nethermind, ethrex all record
  accessed-but-unchanged addresses with empty change lists, per
  the EIP §"Scope and Inclusion" requirement.
- **H2.** revm/reth's post-hoc `commit()` over `EvmState`
  records only **changed** accounts, omitting accessed-but-
  unchanged addresses.
- **H3.** The divergence is observable on the simplest possible
  vector: a tx that performs a single `STATICCALL` to a contract
  whose code reads only memory (no state mutation), then halts.
  The 5 clients include both addresses; revm/reth includes only
  the sender (which mutates balance for the gas charge).
- **H4.** The divergence is consensus-visible: hashes diverge,
  block validation fork between revm/reth and the other five.
- **H5.** Revm/reth has alternative wiring (e.g., reth's
  `payload_validator.rs` or alloy's `Bal` adapter) that captures
  the EIP-2929 warm-set deltas and threads them into the BAL
  before `commit()`. If this exists, the divergence is closed.
  The mapping in this project (item #160) did not surface such
  wiring; verification by source-reading and empirical fixture
  is required.

## Findings

### geth

Recorder hooks are visible at the gas-calculation layer:

  * `core/vm/operations_acl.go:147–157` — BALANCE pre-state
    `AddAddressToAccessList` followed by recorder.
  * `core/vm/operations_acl.go:119–138` — EXTCODESIZE,
    EXTCODEHASH, EXTCODECOPY.
  * `core/vm/operations_acl.go:159–197` — CALL family.
  * `core/state_processor.go:123–135` — sender / recipient via
    `ApplyTransactionWithEVM` finalise.
  * `core/state/state_object.go:261–348` — per-account
    finalise captures Balance, Nonce, Code, Storage mutations
    and, via the access-list integration in `statedb.Finalise()`,
    surfaces accessed-but-unchanged addresses.

Every accessed address is added with empty change lists.

### besu

`vendor/besu/ethereum/core/src/main/java/.../mainnet/block/access/list/AccessLocationTracker.java`
is the recorder. Hooked from:

  * `AbstractOperation.java:102, 117, 133, 147` — BALANCE,
    EXTCODESIZE, EXTCODECOPY, EXTCODEHASH.
  * `SStoreOperation.java:137` — SLOAD/SSTORE.
  * `AbstractCallOperation.java:368` — CALL family.
  * `MainnetTransactionProcessor.java:229, 154` — sender,
    recipient.
  * `WithdrawalsProcessor.java:37` — withdrawal recipient.

Calls `addTouchedAccount` even when no state changes follow.

### erigon

`execution/state/intra_block_state.go:2308` — `MarkAddressAccess`
flag set by opcodes (BALANCE, CALL, SELFDESTRUCT, etc.). The
`AsBlockAccessList()` builder
(`execution/state/versionedio.go:1104–1185`) iterates the version
map plus the marker set.

Touch-only entries (no balance/nonce/code/storage change) are
emitted with empty change lists.

### revm

`vendor/revm/crates/database/interface/src/bal.rs:198–212`:

```rust
pub fn commit(&mut self, evm_state: EvmState) {
    if let Some(builder) = self.bal_builder.as_mut() {
        for (address, account) in &evm_state {
            // …
            builder.update_account(address, account, …);
        }
    }
    // …
}
```

The iteration is over `EvmState`, which is the **mutation
journal**. Accounts that were merely accessed (BALANCE, EXTCODE*,
STATICCALL target with no value transfer) flow through the
warm/cold access-list machinery in
`crates/handler/src/handler.rs` but **do not produce an
`EvmState` entry** unless something is written. The mapping in
item #160 found **no per-opcode hook** that would force-emit an
empty `AccountChanges`.

`vendor/reth/crates/ethereum/consensus/src/validation.rs:86–99`:

```rust
let block_access_list_hash = compute_block_access_list_hash(
    block_access_list.as_ref().unwrap_or(&default_bal),
);
if block_access_list_hash != block_bal_hash {
    return Err(ConsensusError::BlockAccessListHashMismatch(…))
}
```

Hash-only validation; no per-entry re-validation that would
catch missing accessed-but-unchanged addresses.

If H2 holds, revm/reth produces shorter BALs than the other five
clients on any block where any tx touches an address it does not
mutate.

### ethrex

`crates/vm/levm/src/opcode_handlers/environment.rs:67, 301, 330,
~380` — BALANCE, EXTCODESIZE, EXTCODECOPY, EXTCODEHASH all call
`record_touched_address(target)`. The recorder
(`crates/common/types/block_access_list.rs:739–780`) places empty
entries via the `touched_addresses: IndexSet<Address>` set.

### nethermind

`Nethermind.State/TracedAccessWorldState.cs:186–192` —
`AddAccountRead(address)` records an empty `AccountChanges` if
not already present. Called from the BALANCE / EXTCODE*
opcode handlers and from CALL, transfer, and selfdestruct paths.

## Cross-reference table

| Aspect | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|
| BALANCE target | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| EXTCODESIZE target | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| EXTCODEHASH target | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| EXTCODECOPY target | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| STATICCALL target (no mutation) | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| Zero-value CALL recipient (no mutation) | recorded | recorded | recorded | recorded | recorded | **only if mutation** |
| Recording mechanism | per-opcode hook | per-opcode hook (Tracker) | version-map + Mark | TracedAccessWorldState decorator | per-opcode hook | post-hoc `EvmState` diff |

## Empirical tests

  * **F1 — minimal STATICCALL probe.** Two-account genesis: sender
    A and contract C. C's bytecode is `STOP` (1 byte). A
    transaction `STATICCALL` from A to C with empty calldata,
    gas budget `30k`. Expected canonical BAL entries: A (sender,
    nonce + balance change), C (touched-only, empty changes),
    coinbase (block reward balance change). revm/reth: A and
    coinbase only — C absent.
  * **F2 — BALANCE probe.** Two-account genesis: sender A and
    target B (with positive balance, no other state). A executes
    `PUSH20 B; BALANCE; POP; STOP` via a one-shot `eth_call`-like
    fixture. Expected canonical BAL: A, B, coinbase. revm/reth:
    A, coinbase — B absent.
  * **F3 — EXTCODEHASH probe.** Like F2 but with `EXTCODEHASH`.
  * **F4 — Zero-value CALL probe.** Sender A calls B (contract
    that just returns) with `value=0`. Expected canonical: A, B,
    coinbase. revm/reth: A, coinbase — B absent.
  * **F5 — Negative control: F1 with a state-mutating callee.** C's
    bytecode is `PUSH1 1; PUSH1 0; SSTORE; STOP`. Now C **does**
    appear in revm's `EvmState`, and all six clients should
    agree.

The probes can be run as blockchain tests on bal-devnet-6 client
checkouts. If H2 holds, F1–F4 produce different
`block_access_list_hash` between revm/reth and the canonical 5;
F5 produces a single shared hash.

A simpler initial check: instrument revm's `commit()` path with a
debug printout of which addresses are seen, run the F1 fixture,
and observe whether C is in the iterator. If absent, H2 is
confirmed at the source-reading level without needing five
alternate clients to disagree.

## Mainnet reachability

Glamsterdam not yet activated. Once active, every block whose
execution touches an address it does not mutate — i.e., in
practice every non-trivial block, since most calls hit a
contract that does not end up mutating its own state on every
call (view-function queries, EXTCODE* probes, STATICCALL
sanity checks) — produces a different
`block_access_list_hash` between revm/reth and the canonical
5. Permanent chain split from day 1.

## Conclusion

Hypothesis stage. The cross-client source-reading clearly shows
revm/reth uses a different model from the other five, and the
EIP-7928 §Scope text explicitly mandates inclusion of
accessed-but-unchanged addresses. If revm/reth has no parallel
recorder that captures the EIP-2929 access list deltas (which
is what the item #160 mapping suggests — none was found), the
1-vs-5 split is real and will be confirmed by the F1 fixture.

Items #160 and #164 should be the first two BAL audits to
produce empirical fixtures, in that order. F1 is essentially the
minimum-viable BAL fixture: any mismatch on it forks every
non-trivial Glamsterdam block.
