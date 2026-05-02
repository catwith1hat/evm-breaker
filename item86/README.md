# Item #86 — EIP-4788 beacon root ring-buffer aliasing (S5.2)

**Status:** no-divergence on ring-buffer aliasing + **halt-handling-divergence-confirmed** (3-vs-2 split: geth/erigon/ethrex tolerant; besu/reth strict) — audited 2026-04-22; reproduced 2026-05-02 (`fixture/`).

## Question

EIP-4788 exposes the parent beacon block root to the EVM via a system contract at
`0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02` (`BEACON_ROOTS_ADDRESS`). At the start of every
post-Cancun block the protocol performs a **system call** from `SYSTEM_ADDRESS =
0xfffffffffffffffffffffffffffffffffffffffe` to that contract with `gas_limit = 30,000,000`,
`value = 0`, `gas_price = 0`, and `calldata = header.parent_beacon_block_root` (32 bytes).

The contract bytecode (byte-identical across all six clients, see §Bytecode identity below)
maintains two ring-buffer slots indexed by `timestamp % HISTORY_BUFFER_LENGTH` with
`HISTORY_BUFFER_LENGTH = 8191 = 0x1FFF`:

- `slot(t) = t % 8191` — the timestamp slot (stores `timestamp`)
- `slot(t) + 8191` — the beacon-root slot (stores `parent_beacon_block_root`)

The dual-path bytecode dispatches on `CALLER`:
- `CALLER == SYSTEM_ADDRESS` → write path: stores `timestamp` at `slot(t)` and
  `parent_beacon_block_root` at `slot(t) + 8191`.
- `CALLER != SYSTEM_ADDRESS` (user path) → reads the 32-byte input as a timestamp query,
  verifies `sload(t % 8191) == t`, returns `sload(t % 8191 + 8191)`; reverts on any other
  failure (e.g., input-length not 32, stored timestamp mismatch).

The probe from WORKLOG.md:722: a query at `t + 8191 × t_slot` aliases to the same slot and
returns the overwritten beacon_root. Any staleness / reset / arithmetic bug in ring-buffer
management — in the contract bytecode **or** in the client-side system-call harness — forks
the chain. Because the contract bytecode is spec-deployed (literal constructor code in
genesis / activation), the realistic divergence surface is in the *harness*:

1. Address identity (do all clients call the same address?)
2. Sender identity (does SYSTEM_ADDRESS really get set as the caller?)
3. Gas limit identity (does everyone grant exactly 30M?)
4. Calldata identity (does everyone pass the 32-byte parent_beacon_block_root unmodified?)
5. Value / gas_price identity (zero?)
6. Gate identity (activated at the right fork for the right headers?)
7. Error-handling identity — **key divergence surface**: what happens if the call halts /
   reverts / OOGs? Tolerant vs. fatal?
8. Ring-buffer constant identity (does anyone hard-code `HISTORY_BUFFER_LENGTH` separately
   and get it wrong?)

## Hypotheses

- H1: **Bytecode identity.** All six clients deploy byte-identical EIP-4788 contract code.
- H2: **Address identity.** All six use `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`.
- H3: **Sender identity.** All six set `origin = SYSTEM_ADDRESS = 0xff...fe`.
- H4: **Gas limit identity.** All six grant exactly 30,000,000 gas.
- H5: **Data identity.** All six pass the raw 32-byte parent_beacon_block_root; no length
  prefix, no padding mutation.
- H6: **Gate identity.** All six invoke the system call iff (a) the block is post-Cancun,
  (b) the block is non-genesis, (c) `header.parent_beacon_block_root` is present.
- H7: **Error-handling identity.** When the system call halts or reverts, all six clients
  agree on whether to (a) silently ignore, (b) log-and-continue, or (c) fail the block.
- H8: **Ring-buffer constant identity.** `HISTORY_BUFFER_LENGTH = 8191` is encoded only in
  the deployed bytecode (as `62001fff` PUSH3 opcodes), not as a separate client-side
  constant that could drift.

## Findings

**H1, H2, H3, H4, H5, H6, H8 all satisfied.** H7 exposes a **potential divergence** on
halt/revert that is dormant today because the deployed bytecode cannot halt/revert on a
valid SYSTEM_ADDRESS call with 32-byte calldata, but would trigger a hard fork if any
pathological state ever arose (contract self-destructed / code replaced / gas schedule
changed).

### Bytecode identity (H1)

Every client carries the exact same hex blob for the deployed runtime code:

```
3373fffffffffffffffffffffffffffffffffffffffe14604d57602036146024575f5ffd5b5f35801560495762001fff810690815414603c575f5ffd5b62001fff01545f5260205ff35b5f5ffd5b62001fff42064281555f359062001fff015500
```

Verified via cross-repo grep for the substring `3373fffffffffffffffffffffffffffffffffffffffe14604d57`:
- revm — `crates/handler/src/system_call.rs` doc + test vectors
- go-ethereum — `params/protocol_params.go:212` `BeaconRootsCode`
- erigon — `execution/chain/params/protocol.go` (same constant)
- besu — `ethereum/referencetests/.../BeaconRootsTest.java` fixtures; the contract is
  pre-deployed into genesis for all post-Cancun networks
- nethermind — `Nethermind.Specs` genesis builders; hard-coded in the chain spec
- ethrex — `crates/vm/system_contracts.rs` constant

`62001fff` appears twice in the bytecode (two `PUSH3 0x001fff` opcodes = 8191), encoding
`HISTORY_BUFFER_LENGTH` directly in opcodes. Ring-buffer aliasing arithmetic is therefore
entirely an artifact of this shared bytecode, not of any divergent client code path.

### Address identity (H2)

All six clients use `0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02`:

- revm — `crates/handler/src/system_call.rs:12` documentation; the primitive
  `SystemCallTx::new_system_tx_with_caller(…, to: BEACON_ROOTS_ADDRESS, …)` in the harness
- go-ethereum — `params/protocol_params.go:211`:
  ```go
  BeaconRootsAddress = common.HexToAddress("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02")
  ```
- erigon — `execution/protocol/params/protocol.go` mirror constant
- besu — `ethereum/core/.../blockhash/CancunPreExecutionProcessor.java:34`:
  ```java
  Address BEACON_ROOTS_ADDRESS = Address.fromHexString("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02");
  ```
- nethermind — `src/Nethermind/Nethermind.Core/Eip4788Constants.cs:9-16`:
  ```csharp
  public static readonly Address BeaconRootsAddress =
      new("0x000F3df6D732807Ef1319fB7B8bB8522d0Beac02");
  ```
- ethrex — `crates/vm/system_contracts.rs:20-27` `BEACON_ROOTS_ADDRESS`

### Sender, gas, value, data, gas_price identity (H3–H5)

All six clients build the system-call transaction with the **same** parameters:

| Client | Sender | Gas Limit | Value | Gas Price | Data | File |
|---|---|---|---|---|---|---|
| revm | `SYSTEM_ADDRESS` | 30,000,000 | 0 | 0 | 32 B | `crates/handler/src/system_call.rs:1-327` |
| geth | `params.SystemAddress` | 30,000,000 | 0 | 0 | 32 B | `core/state_processor.go:244-269` |
| erigon | `params.SystemAddress` | `SysCallGasLimit = 30_000_000` | 0 | 0 | 32 B | `execution/protocol/misc/eip4788.go:27-40`; `execution/protocol/block_exec.go:58,233-290` |
| besu | `SystemCallProcessor.SYSTEM_ADDRESS` | `SYSTEM_CALL_GAS_LIMIT = 30_000_000L` | 0 | 0 | 32 B | `ethereum/core/.../systemcall/SystemCallProcessor.java:40-126` |
| nethermind | `Address.SystemUser` | `GasLimit = 30_000_000L` | 0 | 0 | 32 B | `src/Nethermind/Nethermind.Blockchain/BeaconBlockRoot/BeaconBlockRootHandler.cs:1-81` |
| ethrex | `SYSTEM_ADDRESS` | `SYS_CALL_GAS_LIMIT + TX_BASE_COST` | 0 | 0 | 32 B | `crates/vm/backends/levm/mod.rs:1934-1960,2104-2192` |

Data in every case is `header.parent_beacon_block_root.bytes()` — the raw 32-byte hash,
no length prefix, no padding, no mutation.

**Subtle note on ethrex** — it pre-adds `TX_BASE_COST` to the gas limit so that the 30M is
usable **by the EVM after intrinsic-gas deduction**, matching the other clients'
effective budget. Semantically equivalent.

### Gate identity (H6)

All six clients gate on `(post-Cancun) && (!is_genesis) && (parent_beacon_block_root is
present)`:

- revm — harness decision; primitive exposes no gating logic
- geth — `core/state_processor.go:244` called from `Process` iff
  `chainConfig.IsCancun(header.Time) && header.ParentBeaconRoot != nil`
- erigon — `execution/protocol/rules/merge/merge.go:425-434`:
  ```go
  if config.IsCancun(header.Time) && header.ParentBeaconBlockRoot != nil {
      misc.ApplyBeaconRootEip4788(...)
  }
  ```
- besu — `CancunPreExecutionProcessor.process()` invoked from `MainnetProtocolSpec`
  Cancun branch; only runs if `beaconRootsAddress != null` and the beacon root is set
- nethermind — `BeaconBlockRootHandler.BeaconRootsAccessList` / `StoreBeaconRoot` gate
  explicitly:
  ```csharp
  bool canInsertBeaconRoot = spec.IsBeaconBlockRootAvailable
                             && !header.IsGenesis
                             && header.ParentBeaconBlockRoot is not null;
  ```
- ethrex — `beacon_root_contract_call()` returns error if
  `block_header.parent_beacon_block_root` is `None`, but the caller only invokes it at
  Cancun+

### Error-handling surface (H7) — **potential divergence**

This is the only surface where clients differ materially.

- **revm** — primitive-only; the harness calling `system_call` chooses what to do with
  the result. Neutral from this audit's perspective.
- **go-ethereum** — `core/state_processor.go:244-269` `ProcessBeaconBlockRoot`:
  ```go
  _, _, _ = evm.Call(msg.From, *msg.To, msg.Data, vm.NewGasBudget(30_000_000), common.U2560)
  ```
  The return values (including error) are **silently ignored**. Contrast with
  `ProcessParentBlockHash` (EIP-2935) at `:271-299` which `panic(err)` on error — EIP-4788
  is explicitly tolerant.
- **erigon** — `execution/protocol/misc/eip4788.go:27-40`:
  ```go
  _, err := syscall(...)
  if err != nil {
      log.Warn("Failed to apply EIP-4788 ...", "err", err)
  }
  ```
  Logs and **continues** — block processing proceeds.
- **besu** — `ethereum/core/.../systemcall/SystemCallProcessor.java:40-126`:
  ```java
  if (frame.getState() == MessageFrame.State.COMPLETED_SUCCESS) {
      // commit, return
  }
  // else:
  throw new RuntimeException(errorMessage);
  ```
  And `CancunPreExecutionProcessor.java:1-65`:
  ```java
  try { processor.process(BEACON_ROOTS_ADDRESS, context, ...); }
  catch (InvalidSystemCallAddressException e) {
      LOG.warn("Invalid system call address: {}", BEACON_ROOTS_ADDRESS);
  }
  ```
  **Only `InvalidSystemCallAddressException` is caught.** Any other thrown exception —
  including the `RuntimeException` from `SystemCallProcessor.process` on halt/revert —
  propagates up and **fails the block**. This is strict.
- **nethermind** — `BeaconBlockRootHandler.cs:1-81` `StoreBeaconRoot`:
  ```csharp
  processor.Execute(transaction, tracer);
  ```
  The return value is not inspected. If the execute call throws, it bubbles; but on
  success or internal revert, processing continues. Tolerant-by-omission.
- **ethrex** — `crates/vm/backends/levm/mod.rs:1934-1960` `beacon_root_contract_call`:
  ```rust
  generic_system_contract_levm(...)?;
  Ok(())  // report.result not inspected for 4788
  ```
  `generic_system_contract_levm` returns `Ok` whether or not the contract reverted
  (contrast with 7002/7251 handling at lines 2007-2013 which match on `report.result`
  and return `EvmError::SystemContractCallFailed` on `Revert`). EIP-4788 specifically is
  **tolerant of revert**.

#### Divergence dormancy

On any valid block header with `parent_beacon_block_root` set, the deployed bytecode
cannot halt or revert:

- CALLER == SYSTEM_ADDRESS (non-match → jumps to `pc=0x4d` write branch).
- Write branch: `CALLDATASIZE` is 32, matching the bytecode's implicit expectation; the
  two SSTOREs have ample gas within 30M.
- No OOG possible: two SSTOREs at most cost `22,100 × 2 = 44,200` gas (worst case
  cold+net-new writes), well below 30M.

Therefore the four tolerant-vs-strict clients agree on all realistic mainnet headers.
But the divergence is a latent fork if:
- The contract code is ever replaced (hard fork or `SELFDESTRUCT` + `CREATE2` — neither
  possible under current spec because the contract doesn't self-destruct, but a future
  EIP could re-deploy with different semantics).
- The gas schedule changes in a way that pushes SSTORE cost past 30M (requires a
  separate hard fork — implausible).
- An EL implementation bug ever surfaces an exception inside the bytecode executor
  (JIT bug, memory corruption, etc.) — then besu fails the block while the others don't.

This is a **dormant consensus crack**. Real.

### Ring-buffer constant identity (H8)

`HISTORY_BUFFER_LENGTH = 8191` is encoded:

- **In the shared bytecode:** two `PUSH3 0x001fff` opcodes. No client parses these out.
- **In nethermind only (client-side):** `BeaconBlockRootHandler.cs` replicates the ring-buffer
  slot math in its **access-list builder** (not in the system call itself), computing
  `timestamp % 8191` and `timestamp % 8191 + 8191` as access-list keys. If the constant
  drifted from 8191, nethermind's access list would under-cover storage slots, leaving
  both an observable fork on any transaction that reads from these slots at the
  exact timestamp boundary where cold/warm access costs differ.

  Inspected: constant is `HistoryBufferLength = 8191`. Matches bytecode.
- No other client re-encodes the constant.

### Access list identity

All six clients include `BEACON_ROOTS_ADDRESS` in the access list for the system call:

- geth — `evm.StateDB.AddAddressToAccessList(params.BeaconRootsAddress)` explicit at
  `core/state_processor.go`
- erigon — done inside `SysCallContract` via normal access-list semantics
- besu — `SystemCallProcessor.process` uses an `accessLocationTracker` that records the
  contract address
- nethermind — `AccessList.Builder.AddAddress(eip4788ContractAddress)` explicit in
  `BeaconBlockRootHandler.BeaconRootsAccessList`
- ethrex — `BlockAccessListRecorder` tracks the access inside the system-call frame
- revm — neutral (primitive)

No divergence here.

### Structural aside — EIP-2935 lineage (not part of S5.2 but adjacent)

While auditing the system-call plumbing I noticed that **erigon** handles EIP-2935 (history
storage contract, activated at Prague) by **direct state write** rather than via a system
call:

`erigon/execution/protocol/rules/merge/merge.go:431-434`:
```go
if config.IsPrague(header.Time) {
    StoreBlockHashesEip2935(header, state)  // direct state write
}
```

Other clients (geth, besu, nethermind, ethrex) use the same system-call pattern for 2935
as for 4788. The outcome is identical because 2935's contract is also trivial and
deterministic, but structurally erigon is the odd one out.

This is tangential to S5.2 and recorded here only as a navigation hint for future
system-call audits.

## Cross-reference table

| Hypothesis | revm | geth | erigon | besu | nethermind | ethrex |
|---|---|---|---|---|---|---|
| H1 Bytecode identity | ✓ | ✓ | ✓ | ✓ (genesis) | ✓ (genesis) | ✓ |
| H2 Address identity | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H3 Sender SYSTEM_ADDRESS | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H4 Gas = 30M | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ (+base) |
| H5 Data = 32-byte root | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 Gate = Cancun+root | n/a | ✓ | ✓ | ✓ | ✓ | ✓ |
| H7 Halt/revert handling | harness | ignored | logged | **RuntimeException → block fails** | not inspected | not inspected (4788 only) |
| H8 HISTORY_BUFFER_LENGTH = 8191 | bytecode | bytecode | bytecode | bytecode | bytecode + client-constant | bytecode |

## Fuzzing vectors

### T1 — Mainline ring-buffer aliasing

- **T1.1 (canonical aliasing probe).** Build a chain where block `N` has timestamp
  `t_N` and block `M` has timestamp `t_M = t_N + 8191 × k` for integer `k ≥ 1`.
  Contract-read query at block `M+1` for timestamp `t_N` must revert (because slot
  `t_N % 8191` now holds `t_M`, not `t_N` — the stored-timestamp check fails). Contract-read
  query at block `M+1` for timestamp `t_M` must return `beacon_root(t_M)` (the most recent
  overwrite). Divergence would be: client returns stale `beacon_root(t_N)` at slot
  `t_N % 8191 + 8191` despite the overwrite.

- **T1.2 (boundary-straddling probe).** Timestamps `t = 8190`, `8191`, `8192`, `16381`,
  `16382`, `16383`. The mod arithmetic flips `slot` at `t = 8191` (→ slot 0) and
  `t = 16382` (→ slot 0 again). Cross-boundary aliasing must match.

- **T1.3 (uninitialized-slot probe).** At genesis+1 (the first post-Cancun block), all
  ring-buffer slots are zero. A contract-read query for any timestamp `t < block.timestamp`
  other than the immediately preceding block must revert (no stored timestamp matches).
  Diverges if any client returns zero-bytes instead of reverting for unwritten slots.

- **T1.4 (exact boundary query).** Contract-read query for `t == block.timestamp` at the
  current block must revert (the system call writes *after* the block's timestamp is
  set, but the public query path checks strict timestamp match — `sload(t % 8191) == t`
  holds only for *past* blocks' timestamps). Diverges if any client's contract-read path
  reads half-updated state mid-block.

### T2 — Harness error-handling probes (priority — targets H7 divergence)

- **T2.1 (priority — dormant besu halt-on-revert).** Synthetic fixture: modify genesis to
  deploy a *buggy* beacon-root contract that reverts on its system-call path. At the first
  post-Cancun block, besu fails the block (`RuntimeException` from `SystemCallProcessor`,
  not caught by `CancunPreExecutionProcessor`), while geth / erigon / nethermind / ethrex
  proceed and produce a valid block. Pure fork. Requires a non-standard genesis, so it's
  not a mainnet concern today, but it's a concern for testnets / devnets / forkid-sharing
  networks (e.g., OP Stack variants that could hypothetically modify the contract).

- **T2.2 (empty-contract probe).** Deploy an *empty* (zero-bytecode) beacon-root contract
  at `0x000F...ac02`. On the first post-Cancun block:
  - geth — EVM returns success with empty output; block proceeds.
  - erigon — same; logs nothing.
  - besu — `SystemCallProcessor.process` checks `maybeContract.getCode().isEmpty()`
    → throws `InvalidSystemCallAddressException` → caught by `CancunPreExecutionProcessor`
    → logs warning → block proceeds.
  - nethermind — `BeaconRootsAccessList` short-circuits on `!stateProvider.AccountExists(...)`,
    but account-exists is not same as code-present. If account exists with empty code,
    proceeds with silent no-op call.
  - ethrex — `generic_system_contract_levm` has an empty-code check gated on
    `PRAGUE_SYSTEM_CONTRACTS` only (7002/7251), **not** 4788. Empty 4788 code → call
    succeeds with no-op.
  - Divergence: besu logs warning (observable in reth-comparable log stream); others are
    silent. No *consensus* fork (block is still valid), but an operator-observable
    behavior difference that could inform an attacker about which client an op is running.

- **T2.3 (OOG probe — synthetic).** Modify genesis to deploy a bytecode that consumes
  >30M gas. On the first post-Cancun block, the call OOGs. Same divergence as T2.1:
  besu fails block, others tolerate.

### T3 — Access-list probes

- **T3.1 (post-call access list).** After block processing, the access list for the first
  transaction in the block must include `BEACON_ROOTS_ADDRESS` as pre-warmed (cold-access
  cost = 100 not 2600). Diverges if nethermind's `AccessList.Builder` or equivalents in
  other clients fail to pre-warm. Observable via a probe transaction that does
  `EXTCODESIZE 0x000F...ac02` as its first instruction — gas differs 100 vs 2600.

- **T3.2 (access-list slot-level warming).** The slots `timestamp % 8191` and
  `timestamp % 8191 + 8191` are written by the system call. Post-call, a user transaction
  doing `SLOAD` at these slots should pay warm SSTORE access costs, not cold. Test matrix:
  `timestamp ∈ {genesis+1, 8191 boundary, 16382 boundary}`.

## Negative controls

- **N1.** Use `parent_beacon_block_root = 0x00...00`. All six must still perform the
  system call with 32 zero bytes as calldata; write zero to the ring-buffer slot.
- **N2.** Pre-Cancun block with `parent_beacon_block_root == nil`. No system call
  issued. Any client that makes a call would diverge immediately (observable by probing
  the ring-buffer slots).
- **N3.** Genesis block. All clients skip the 4788 system call (genesis has no parent
  beacon root). Nethermind's `!header.IsGenesis` gate is the explicit version.
- **N4.** Pre-Cancun block with `parent_beacon_block_root` erroneously set (malformed
  header). Header validation must reject the header before 4788 executes. Not a 4788
  concern per se, but orthogonal to this audit.

## Priority fuzz targets

1. **T2.1 (besu halt-on-revert)** — synthetic dormant fork. Not a mainnet concern but a
   real fork for any testnet that modifies the 4788 contract. Highest-priority to encode
   into differential fuzz suites because it's the only *code-path-observable* divergence
   in this audit.
2. **T1.1 / T1.2 (ring-buffer aliasing)** — mainline aliasing correctness. Cheap to
   generate (just drive timestamps forward by 8191) and exercises the shared bytecode on
   every client identically. No divergence expected (shared bytecode) but good insurance
   against JIT / precompile / state-trie aliasing bugs.
3. **T3.1 / T3.2 (access-list warming)** — gas-accounting probe. Observable in any
   transaction-level differential fuzz run that includes `SLOAD`/`EXTCODESIZE` against
   the beacon-roots address.

## Shared-code risk surface

- revm and ethrex LEVM are independently implemented (different system-call frame
  builders).
- geth and erigon share `params.SystemAddress` constant but have independent
  `ProcessBeaconBlockRoot` vs `ApplyBeaconRootEip4788` functions.
- besu and nethermind independent of everyone.
- The contract bytecode itself is the only truly shared code — and because it's deployed
  as state (not executed as client-side Go/Rust/Java/C#), a divergence would require all
  clients to agree on EVM semantics, which is exactly what the Ethereum consensus suite
  already tests extensively.

## Conclusion

No active divergence found. One dormant cross-client behavior difference (besu
RuntimeException on system-call halt/revert, vs. tolerant handling in the other
implementations) is worth tracking because it's the only exception-path mismatch in the
EIP-4788 plumbing. Ring-buffer aliasing semantics are defined entirely by the shared
contract bytecode and therefore cannot diverge by code construction — any divergence
would have to originate in the EVM executor itself, which is covered by the general EVM
differential-test coverage.

No code changes warranted.

---

## Live reproduction (2026-05-02)

Fixture at `fixture/test_4788_revert.json` (blockchain test, `Cancun` network).

**Setup**: The EIP-4788 beacon root contract (`0x000F3df...`) is pre-deployed with
`REVERT` (`0xFD`) bytecode in the genesis. Block 1 is a minimal Cancun block with
no transactions — the 4788 system call fires on every Cancun+ block.

**Results** (3-vs-2 split, different from initial 1-vs-5 prediction):

| Client | Result | Behavior |
|---|---|---|
| **geth** | **FAIL** (accepts) | `_, _, _ = evm.Call(...)` — error silently discarded |
| **erigon** | **FAIL** (accepts) | `log.Warn()` + continues |
| **ethrex** | **FAIL** (accepts) | `report.result` not inspected for 4788 |
| **revme/reth** | **PASS** (rejects) | reth harness is strict — rejects block |
| **besu** | **CRASHES** | `RuntimeException` from `SystemCallProcessor.java:185` propagates through `AbstractBlockProcessor` and crashes the `evmtool block-test` runner |

The initial audit predicted besu-only strict (1-vs-5). Live testing revealed that
revme/reth's harness is also strict (reth fails blocks when the 4788 system call reverts).

**Root cause** (geth side): `ProcessBeaconBlockRoot` at `state_processor.go:244-269`
explicitly uses `_, _, _ = evm.Call(...)`, discarding the error return. This is
documented in a comment ("EIP-4788 is explicitly tolerant"). The analogous
`ProcessParentBlockHash` (EIP-2935) at `:271-299` panics on error, creating
an asymmetry between the two system-call handlers.
