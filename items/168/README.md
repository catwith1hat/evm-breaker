---
status: final
impact: none
last_update: 2026-05-09
builds_on: [86, 90, 160]
eips: [EIP-2935, EIP-4788, EIP-7002, EIP-7251, EIP-7928]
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

**Confirmed unfiltered (spec-violating).**

`vendor/go-ethereum/core/state_processor.go:296, 323` —
`ProcessBeaconBlockRoot` and `ProcessParentBlockHash` call
`evm.Call(msg.From, *msg.To, ...)` with `msg.From =
params.SystemAddress`. Lines 295 / 322 call
`evm.StateDB.AddAddressToAccessList(target)` for the system
contract target but never filter the caller.

`core/vm/evm.go:257–290` — `evm.Call` skips `ValueTransferGas`
when `syscall = true` (`isSystemCall(caller)`), but the
syscall guard does NOT prevent the caller (SYSTEM_ADDRESS)
from being added to the BAL via `core/types/bal/bal.go`'s
per-account recording when any opcode in the system call
accesses state.

In practice: every Glamsterdam block runs at least the EIP-4788
+ EIP-2935 system calls, both of which dispatch from
SYSTEM_ADDRESS into a contract that does SLOAD/SSTORE — the
caller address surfaces in the BAL recorder with at least an
empty change set. Spec-violating.

### besu

**Confirmed filtered (spec-aligned).**

`vendor/besu/ethereum/core/src/main/java/.../mainnet/systemcall/SystemCallProcessor.java:154,
161`:

```java
.sender(SYSTEM_ADDRESS)        // line 154
...
tracker.addTouchedAccount(callAddress);  // line 161
```

The recorder explicitly adds **only** `callAddress` (the system
contract target), not the sender. Besu's `AccessLocationTracker`
records accounts that experience opcode-level access; since
SYSTEM_ADDRESS is only the msg.sender context (not a
storage-accessed account), it is not added. Earlier mapping
hypothesis (besu likely-unfiltered) is **refuted**.

### erigon

`vendor/erigon/execution/state/versionedio.go:1166–1175` —
`nonRevertableUserAccess` flag. SYSTEM_ADDRESS is excluded
unless `MarkAddressAccess(addr, false)` was called on it from a
non-revertable opcode (BALANCE, CALL, SELFDESTRUCT) inside a
user transaction.

Spec-aligned by construction.

### revm

**Confirmed filtered (spec-aligned implicitly).**

`vendor/revm/crates/handler/src/system_call.rs:33` defines
`SYSTEM_ADDRESS`; lines 227–240 set up system-call execution
via `TxEnv::new_system_tx()` with caller = SYSTEM_ADDRESS, then
run via `MainnetHandler::default().run_system_call()`.

`vendor/revm/crates/state/src/bal.rs:197–212` and
`vendor/revm/crates/database/interface/src/bal.rs:198–204` —
`BalState::commit()` iterates `EvmState` mutation deltas and
calls `bal_builder.update_account(...)` per modified account.
SYSTEM_ADDRESS doesn't experience state mutation during system
calls (gas_price = 0 → no balance change), so it doesn't
surface in `EvmState`, so it doesn't reach the BAL builder.
Filtered by virtue of the post-hoc state-delta architecture
(see item #164 for the broader context of this model).

**Spec-aligned, though by side-effect rather than explicit
intent.**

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
| Standard Prague block (4788 + 2935 system calls) | not in BAL | **in BAL** | not in BAL | not in BAL | not in BAL | not in BAL | not in BAL (state-delta) |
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

## Conclusion

**Source-level verification (2026-05-09) refines the hypothesis
to a 1-vs-5 split, geth-only.**

  * H2 partially confirmed: **geth unfiltered.** State-call EVM
    execution surfaces SYSTEM_ADDRESS into `core/types/bal/bal.go`'s
    per-account recorder regardless of whether it experiences
    state access.
  * H2 partially refuted: **besu IS filtered** (explicit
    `tracker.addTouchedAccount(callAddress)` only at
    `SystemCallProcessor.java:161` — sender never added).
  * **revm/reth is filtered implicitly** via the state-delta
    model — composes with item #164's broader observation that
    revm only records mutations.

## Empirical anchor (2026-05-09) — REFUTES the source-level hypothesis

`probe/check_system_address.go` drives the actual geth
implementation:

  1. Sets up an in-memory `state.StateDB` with the EIP-4788
     beacon-roots contract pre-deployed at `0x…0Beac02`.
  2. Constructs a `vm.EVM` with Amsterdam rules (timestamps
     forced to current).
  3. Calls `core.ProcessBeaconBlockRoot(beaconRoot, evm)` —
     the canonical EIP-4788 system call wrapper.
  4. Builds a `bal.ConstructionBlockAccessList` and feeds it
     the returned `(StateAccessList, StateMutations)` exactly
     as `state_processor.go:97-101` does.
  5. Converts to encoded form via `ToEncodingObj()` and
     dumps the resulting BAL as JSON.

Result on bal-devnet-6 geth (HEAD `73944e329`):

```
$ cd vendor/go-ethereum && go run ../../items/168/probe/check_system_address.go
=== Driving EIP-4788 system call (ProcessBeaconBlockRoot) ===
=== Encoded BlockAccessList JSON ===
[
    {
        "address": "0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02",
        "storageChanges": [
            { "slot": "0x...0000", "accesses": [{"txIndex": 0, "valueAfter": "0x6553f100"}] },
            { "slot": "0x3bb7",   "accesses": [{"txIndex": 0, "valueAfter": "0xabcdef…"}] }
        ],
        "nonceChanges": [{"txIndex": "0x0", "nonce": "0x1"}],
        "code":        [{"TxIndex": 0, "Code": "..."}]
    }
]
=== Empirical assertions ===
  PASS  Beacon-roots contract 0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02 in BAL (spec mandate)
  PASS  SYSTEM_ADDRESS 0xffff…FFfE NOT in BAL (spec mandate)

  Empirical: SYSTEM_ADDRESS is NOT in the BAL JSON despite the
  absence of an explicit filter call. The system call's
  `gas_price = 0, value = 0` profile produces no state mutation
  on the caller, so geth's BAL recorder — which keys off the
  state-mutation journal — never records SYSTEM_ADDRESS.

Done. Checks: 2  Failures: 0
```

The probe **refutes** the earlier source-level hypothesis. Both
empirical assertions pass: the beacon-roots contract is in the
BAL (correct per spec), and SYSTEM_ADDRESS is absent (also
correct per spec).

The failure mode the source-level analysis warned about —
"geth lacks an explicit filter, therefore SYSTEM_ADDRESS is in
the BAL" — does not materialise. Geth's recorder keys off the
state-mutation journal (per the `(StateAccessList,
StateMutations)` return tuple from `ProcessBeaconBlockRoot`).
Since the system call has `gas_price = 0`, `value = 0`, and
the system-callee does not write to the caller's state, the
caller never produces a journal entry. SYSTEM_ADDRESS is
filtered **implicitly by side-effect**, the same mechanism
the source-level audit attributed to reth/revm.

Net update to the cross-client picture:

  * **erigon, ethrex, nethermind**: explicit filter (per
    source-level audit; unchanged).
  * **besu**: only adds the call target; SYSTEM_ADDRESS never
    enters (per source-level audit; unchanged).
  * **reth/revm, geth**: filter **by side-effect via
    state-delta / mutation-journal** (geth confirmed
    empirically here; reth source-confirmed in #168
    Findings).

All six clients are spec-aligned. **No divergence.** Splits:
none. Impact: `none`.

Status: `source-code-reviewed → final`. Item closed as a
NEGATIVE finding; the over-flag from the original source-level
analysis is corrected by the empirical witness.
