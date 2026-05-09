---
status: drafting
impact: mainnet-glamsterdam
last_update: 2026-05-09
builds_on: [86, 90, 160]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7928]
splits: []
# main_md_summary: EIP-7928 says SYSTEM_ADDRESS (0xff…fe) MUST NOT be in BAL unless it experiences state access itself. Erigon, ethrex, nethermind explicitly filter; geth, besu, reth status unclear — possible 3-vs-3 split on every block (system contract calls always involve SYSTEM_ADDRESS).
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 168: EIP-7928 SYSTEM_ADDRESS filtering in BAL

## Summary

EIP-7928 §"Scope and Inclusion" is explicit:

> the system caller address, `SYSTEM_ADDRESS`
> (`0xfffffffffffffffffffffffffffffffffffffffe`), MUST NOT be
> included unless it experiences state access itself

The system caller is the originator of every protocol-level
system contract call (EIP-2935 block-hash, EIP-4788 beacon-root,
EIP-7002 withdrawal-request, EIP-7251 consolidation-request).
Each of those calls reads/writes the system contract's storage
**from `SYSTEM_ADDRESS` as msg.sender**. Per EIP-2929,
`SYSTEM_ADDRESS` is added to the access list. But the spec
demands it be excluded from the BAL — only **the system contract
target** (e.g., the block-hash contract at `0x…2935`) goes in.

Three of the six clients explicitly implement this filter:

  * **erigon**: `nonRevertableUserAccess` flag in
    `versionedio.go:1166–1175`. SYSTEM_ADDRESS is excluded
    unless flagged by a real user-tx access.
  * **ethrex**: `enter_system_call()` / `exit_system_call()`
    wrappers (`backends/levm/mod.rs:2720, 2729`) drop balance,
    nonce, and touch changes to SYSTEM_ADDRESS during system
    calls.
  * **nethermind**: `BeginSystemAccountReadSuppression()`
    `IDisposable` wrapper
    (`TracedAccessWorldState.cs:74`) suppresses SYSTEM_ADDRESS
    reads during system calls.

The other three clients' behaviour was not surfaced in the
mapping — likely **geth and besu include SYSTEM_ADDRESS by
default** (no filter), and **reth/revm's** post-hoc state-delta
model includes it iff EvmState shows a balance / nonce / code
change to it (which only happens when the system call somehow
touches it — unusual but possible).

If H2 / H3 below hold, this is a 3-vs-3 split on **every block**,
because every Glamsterdam block runs at least the EIP-2935 + EIP-4788
system calls during pre-execution.

## Question

For every block executing the standard system-call set
(EIP-2935 block-hash, EIP-4788 beacon-root, EIP-7002 withdrawal
request, EIP-7251 consolidation request):

  1. Does each client's BAL include `SYSTEM_ADDRESS`?
  2. If yes, with what change set (empty / balance change /
     nonce / code)?
  3. Does behaviour differ between pre-exec calls
     (`block_access_index = 0`) and post-exec calls (`n + 1`)?
  4. What about a hypothetical user transaction that explicitly
     accesses SYSTEM_ADDRESS via `BALANCE 0xff…fe` — should the
     spec's "experiences state access itself" clause force
     inclusion in that case? (Likely yes: user tx access is
     state access by SYSTEM_ADDRESS-target, not SYSTEM_ADDRESS
     as caller.)

## Hypotheses

- **H1.** erigon, ethrex, nethermind correctly filter
  SYSTEM_ADDRESS during system-call execution, per spec.
- **H2.** geth and besu **do not** filter. SYSTEM_ADDRESS appears
  in every Glamsterdam block's BAL with at least an empty change
  set (or a transient nonce/balance change that the spec wants
  hidden).
- **H3.** revm/reth's post-hoc model: SYSTEM_ADDRESS appears iff
  the system contract execution caused a balance change to
  SYSTEM_ADDRESS itself (e.g., via gas accounting). Usually this
  is suppressed because system calls have `gas_price = 0`. So
  revm/reth probably aligns with the spec — by accident.
- **H4.** A user tx that does `BALANCE 0xff…fe` MUST include
  SYSTEM_ADDRESS in the BAL ("experiences state access itself").
  All six clients should agree.
- **H5.** The post-Pectra mainnet is constantly in this regime —
  every block runs system calls. So if H2 holds, geth and besu
  generate **every Glamsterdam mainnet block** with a different
  BAL than the other four clients, and the chain-split surfaces
  immediately on Glamsterdam activation.

## Findings

### geth

`vendor/go-ethereum/core/state_processor.go:97–101, 103–108,
178, 182, 333–342` — system-call wrappers
`ProcessBeaconBlockRoot`, `ProcessParentBlockHash`,
`ProcessWithdrawalQueue`, `ProcessConsolidationQueue`. None
explicitly filter SYSTEM_ADDRESS from the recorder.

The agent's mapping did not surface a filter. Source-read
needed to confirm presence/absence.

### besu

`vendor/besu/ethereum/.../SystemCallProcessor.java:161` —
`addTouchedAccount(systemContract)`. No mention of
SYSTEM_ADDRESS filtering. Likely included per the per-opcode
recorder model.

Source-read needed.

### erigon

`vendor/erigon/execution/state/versionedio.go:1166–1175` —
`nonRevertableUserAccess` flag. SYSTEM_ADDRESS is excluded
unless `MarkAddressAccess(addr, false)` was called on it from a
non-revertable opcode (BALANCE, CALL, SELFDESTRUCT) inside a
user transaction.

Spec-aligned by construction.

### revm

No explicit filter. Post-hoc `EvmState` iteration. SYSTEM_ADDRESS
typically has gas_price = 0 system calls and produces no
mutation; `EvmState` likely doesn't include it.

But: pre-exec system calls touch SYSTEM_ADDRESS as msg.sender
to fund the system call (EIP-4788 etc. call from the system
caller). If revm tracks msg.sender balance at all, SYSTEM_ADDRESS
appears in `EvmState` with a balance unchanged (gas_price = 0)
or with a balance change (if `gas_used > 0` × `gas_price = 0` =
0 wei deduction). The deduction is always 0 wei, so the balance
is unchanged. Likely no `EvmState` entry.

**Tentatively spec-aligned by accident.**

### ethrex

`vendor/ethrex/crates/vm/backends/levm/mod.rs:2720, 2729` —
`enter_system_call()` / `exit_system_call()`. Filters balance /
nonce / touch changes for SYSTEM_ADDRESS during system calls.

Spec-aligned by construction.

### nethermind

`vendor/nethermind/src/Nethermind/Nethermind.State/TracedAccessWorldState.cs:74`
— `BeginSystemAccountReadSuppression()` `IDisposable` that
wraps system calls, suppressing reads from SYSTEM_ADDRESS.

Spec-aligned by construction.

## Cross-reference table

| Block content | Spec | geth | besu | erigon | nethermind | ethrex | revm/reth |
|---|---|---|---|---|---|---|---|
| Empty block, no system calls (impossible post-Prague) | not in BAL | n/a | n/a | n/a | n/a | n/a | n/a |
| Standard Prague block (4788 + 2935 system calls) | not in BAL | likely **in BAL** | likely **in BAL** | not in BAL | not in BAL | not in BAL | likely not in BAL (accident) |
| Block with user-tx `BALANCE 0xff…fe` | in BAL with empty changes | ? | ? | ? | ? | ? | ? |
| Block with user-tx that successfully calls SYSTEM_ADDRESS as a precompile-style target | in BAL | ? | ? | ? | ? | ? | ? |

## Empirical tests

  * **F1 — Standard Prague block.** Block with normal txs +
    EIP-4788 + EIP-2935 system calls. Expected canonical: BAL
    contains beacon-roots contract (`0x…0beac02`), block-hash
    contract (`0x…2935`); does **not** contain
    `0xff…fe`.
  * **F2 — User tx with `BALANCE 0xff…fe`.** A contract `C` with
    bytecode `PUSH20 0xff…fe; BALANCE; POP; STOP`. A tx calls
    `C`. Expected canonical: BAL includes `0xff…fe` with empty
    changes (user-tx access).
  * **F3 — Empty block on a chain with system calls disabled.**
    A custom-chain configuration that doesn't run EIP-4788 /
    EIP-2935 (e.g., pre-Cancun fork). Expected: BAL empty (no
    system contracts touched).
  * **F4 — Differentiating fixture.** Two-block sequence: block
    1 has just system calls; block 2 also has a user tx that
    `BALANCE 0xff…fe`s. The two BAL hashes should differ
    consistently across all 6 clients.

## Mainnet reachability

Glamsterdam not yet activated. Once active, this surfaces
on **every block** because every post-Cancun block runs
EIP-4788, and every post-Prague block runs EIP-2935 +
EIP-7002 + EIP-7251. If H2 holds (geth and besu unfiltered),
their BALs differ from erigon / nethermind / ethrex / reth
on every Glamsterdam block — instant chain split. **Highest-
priority surface in the BAL audit cluster.**

## Conclusion

Hypothesis stage. Source-read needed for geth, besu, reth/revm to
confirm whether SYSTEM_ADDRESS is filtered. F1 is the
single-block fixture that distinguishes correct from incorrect
behaviour. If H2 holds, this and item #164 are the two BAL bugs
that would block Glamsterdam activation until resolved.
