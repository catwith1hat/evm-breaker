---
status: source-code-reviewed
impact: none
last_update: 2026-05-06
builds_on: [59]
eips: [EIP-2935, EIP-7709]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 71: BLOCKHASH (0x40) at Prague/Osaka — six-client number-decoding equivalence

## Summary

Six-client audit of BLOCKHASH at Prague/Osaka. Static gas 20, fixed
256-block lookback window (`[currentBlock − 256, currentBlock − 1]`),
returns zero for any number outside that window or that doesn't fit
in `u64`/`long`. **Five distinct u256-to-native squashing strategies**
are observably equivalent: geth/erigon `Uint64WithOverflow`, revm
`checked_sub`, ethrex `u64::try_from + take_if`, nethermind
clamp-to-`long.MaxValue`, besu trim-leading-zeros + `MAX_BLOCK_ARG_SIZE = 8`.
EIP-2935 (8192-slot history-storage contract at
`0x0000F90827F1C53a10cb7A02335B175320002935`, item #59) is a
**parallel** access path usable via CALL but does NOT modify the
BLOCKHASH opcode at Prague/Osaka — a future fork (EIP-7709) is
expected to replace the opcode with a direct SLOAD against the
contract. Status `source-code-reviewed`. Osaka inherits Prague's
BLOCKHASH unchanged.

## Question

For BLOCKHASH at the Fusaka EL fork target, do all six clients agree
on:

  1. Static gas = 20?
  2. Lookback window `[max(0, C − 256), C − 1]` (inclusive on both
     sides)?
  3. Five zero-return cases:
     - Requested == current (self-reference);
     - Requested > current (future);
     - Requested < current − 256 (too old);
     - Requested doesn't fit in `u64`/`long`;
     - `currentBlock < 256` lower-bound clamp (no negative wrap)?
  4. EIP-2935 history-storage contract is a parallel CALL-accessible
     path, NOT an opcode modification at Prague/Osaka?
  5. Cross-path parity: BLOCKHASH(n) for n in window must equal
     SLOAD on slot `(n % 8192)` of the history contract?
  6. Osaka introduces no BLOCKHASH change?

## Hypotheses

- **H1.** All six clients use static gas = 20 (`GasExtStep` /
  `BlockhashGas` / `BLOCKHASH_OPERATION_GAS_COST` /
  `GasCostOf.BlockHash` / `gas::BLOCKHASH`).
- **H2.** All six clients implement lookback = 256 inclusive on
  both sides; `currentBlock < 256` clamps the lower bound to 0
  without wrap-around.
- **H3.** All five u256-to-native squashing strategies are
  algebraically equivalent on the full `u256 → {in-window,
  out-of-window, overflow}` decision tree.
- **H4.** EIP-2935 history-storage contract is a separate
  CALL-accessible 8192-slot ring buffer — does NOT modify the
  BLOCKHASH opcode at Prague/Osaka.
- **H5.** BLOCKHASH and history-contract SLOAD agree on the same
  `n % 8192` slot for n in the BLOCKHASH window.
- **H6.** Osaka inherits Prague's BLOCKHASH unchanged.

## Findings

### geth

`opBlockhash` at `core/vm/instructions.go:422–450`:

```go
// core/vm/instructions.go:422–450
func opBlockhash(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    num := scope.Stack.peek()
    num64, overflow := num.Uint64WithOverflow()
    if overflow {
        num.Clear()
        return nil, nil
    }

    var upper, lower uint64
    upper = evm.Context.BlockNumber.Uint64()
    if upper < 257 {
        lower = 0
    } else {
        lower = upper - 256
    }
    if num64 >= lower && num64 < upper {
        res := evm.Context.GetHash(num64)
        if witness := evm.StateDB.Witness(); witness != nil {
            witness.AddBlockHash(num64)
        }
        if tracer := evm.Config.Tracer; tracer != nil && tracer.OnBlockHashRead != nil {
            tracer.OnBlockHashRead(num64, res)
        }
        num.SetBytes(res[:])
    } else {
        num.Clear()
    }
    return nil, nil
}
```

`Uint64WithOverflow` returns `(u64, overflow_flag)`; on overflow,
clear the stack value and return zero. `upper < 257` clamp avoids
underflow in `upper − 256`. Window is `[lower, upper)` (= `[max(0,
C − 256), C − 1]` inclusive). H2, H3 ✓.

Gas at `core/vm/jump_table.go:517–522`: `BLOCKHASH:
constantGas: GasExtStep, minStack: minStack(1,1)`. `GasExtStep` =
`20` at `core/vm/gas.go:31`. H1 ✓.

H4 ✓: EIP-2935 system call is wired in `core/state_processor.go:272–300`
(`ProcessParentBlockHash`, item #59 finding) — runs at block-start,
writes to slot `(parent_block_number % 8191)` of the history
contract. The opcode does not consult that contract.

H5 ✓ via the cross-path parity invariant. H6 ✓ — Osaka inherits
Prague's `opBlockhash` unchanged.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/BlockHashOperation.java`
(full file, ~70 lines): gas check first; pop and `trimLeadingZeros()`;
reject if `blockArg.size() > 8` → push `Hash.ZERO`; else
`blockArg.toLong() → soughtBlock`; three-way zero check
`soughtBlock < 0 || >= currentBlockNumber || < (current −
getLookback())`; else `blockHashLookup.apply(frame, soughtBlock)`.

`BlockHashLookup.getLookback() = 256` (default).
`MAX_BLOCK_ARG_SIZE = 8` (after `trimLeadingZeros`, anything > 8
bytes overflows `long`). Gas constant
`BLOCKHASH_OPERATION_GAS_COST = 20`.

`soughtBlock = -2^63` for `n = u64::MAX` (signed `toLong` wrap):
`< 0` catches it → zero. H1, H2, H3 ✓.

H4 ✓: EIP-2935 system call wired in
`PraguePreExecutionProcessor.java:59–76` (item #59); opcode does not
read it. H5, H6 ✓.

### erigon

Mirror of geth. `opBlockhash` at `execution/vm/instructions.go:672–699`
structurally identical (uses `params.BlockHashOldWindow = 256`
instead of hard-coded 256; no witness/tracer hook). Gas = `GasExtStep`
in `gas_table.go`.

H1, H2, H3 ✓. EIP-2935 implemented as a **direct state write**
(`execution/protocol/misc/eip2935.go:29–50`, item #59 finding) —
bypasses the predeploy bytecode but writes the same slot. The
opcode does not consult it. H4, H5, H6 ✓.

### revm

`crates/interpreter/src/instructions/host.rs:163–192` (`blockhash`):

```rust
// crates/interpreter/src/instructions/host.rs:163–192 (excerpted)
pub fn blockhash<IT: ITy, H: Host + ?Sized>(context: Ictx<'_, H, IT>) -> Result {
    popn_top!([], requested, context.interpreter);
    let block_number = context.host.block_number();
    let requested_block = *requested;
    let Some(diff) = block_number.checked_sub(requested_block) else {
        // Requested block is in the future or current.
        *requested = U256::ZERO;
        return Ok(());
    };
    let diff = diff.as_limbs()[0];
    if diff == 0 || diff > BLOCK_HASH_HISTORY {
        *requested = U256::ZERO;
    } else {
        let hash = context.host.block_hash(requested_block.as_limbs()[0]);
        *requested = hash.into_u256();
    }
    Ok(())
}
```

`checked_sub` returns `None` if `requested > block_number` (covers
both "future block" and "u256 overflow into the upper bits"). The
`diff == 0` short-circuits self-reference. `diff > BLOCK_HASH_HISTORY
(= 256)` catches "too old". The `diff` is taken from the lowest u64
limb of the U256 result — safe because `diff <= 256` at this point.
H1, H2, H3 ✓.

EIP-2935 is wired via the system-call architecture
(`crates/handler/src/system_call.rs`, item #59); opcode does not
consult it. H4, H5, H6 ✓.

### ethrex

Handler `crates/vm/levm/src/opcode_handlers/block.rs:29–62`
(`OpBlockHashHandler::eval`):

```rust
// crates/vm/levm/src/opcode_handlers/block.rs:29–62 (excerpted)
let env = &vm.env;
let block_number = env.block_number;

let n = vm.current_call_frame.stack.pop1()?;
let block_number_requested = u64::try_from(n)
    .ok()
    .take_if(|&n| n < block_number && block_number - n <= 256);

if let Some(block_number_requested) = block_number_requested {
    let block_hash = vm.db.store.get_block_hash(block_number_requested)?;
    let mut be = block_hash.0;
    be.reverse();
    vm.current_call_frame.stack.push(U256::from_little_endian(&be))?;
} else {
    vm.current_call_frame.stack.push_zero()?;
}
```

`u64::try_from(n)` returns `Err` if `n` doesn't fit; `take_if`
short-circuits to `None` if either `n >= block_number` (self or
future) or `block_number − n > 256` (too old). H1, H2, H3 ✓.

H4, H5, H6 ✓ — system call EIP-2935 path is in
`process_block_hash_history` at `crates/vm/backends/levm/mod.rs:1962`
(item #59); opcode is independent.

### nethermind

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:773–807`
(`InstructionBlockHash`):

```csharp
// EvmInstructions.Environment.cs:773–807 (paraphrased)
TGasPolicy.Consume(ref gas, GasCostOf.BlockHash);

if (!stack.PopUInt256(out UInt256 a)) goto StackUnderflow;

long number = a > long.MaxValue ? long.MaxValue : (long)a;
Hash256 blockHash;
if (number >= header.Number) blockHash = null;
else blockHash = vm.BlockHashProvider.GetBlockhash(header, number, vm.Spec);

stack.Push32Bytes(blockHash?.Bytes ?? Hash256.Zero.Bytes);
```

Clamp `a > long.MaxValue ? long.MaxValue : (long)a` ensures
`number >= header.Number` always when `a` is huge. The `GetBlockhash`
provider returns `null` for out-of-window requests, which translates
to push `Hash256.Zero`. H1, H2, H3 ✓.

EIP-2935 implemented as a **direct state write** at
`BlockhashStore.cs:21–32` (item #59); opcode is independent. H4,
H5, H6 ✓.

## u256 → native squashing — observational equivalence proof

Let `n` be the u256 stack value and `C` the current block number.

| Client | If `n > u64::MAX` | If `u64::MAX ≥ n ≥ C` | If `C − 256 ≤ n < C` | If `n < C − 256` |
|---|---|---|---|---|
| geth | `overflow=true` → clear → **zero** | `num64 ≥ upper` → else → **zero** | **hash** | `num64 < lower` → else → **zero** |
| erigon | same | same | **hash** | same |
| besu | `blockArg.size() > 8` → **zero** | `soughtBlock ≥ currentBlockNumber` → **zero** | **hash** | `soughtBlock < current − 256` → **zero** |
| nethermind | `a > long.MaxValue` → clamp → `≥ header.Number` → **zero** | `number ≥ header.Number` → **zero** | `GetBlockhash` returns hash → **hash** | `GetBlockhash` returns null → **zero** |
| revm | `checked_sub(C, n)` = None → **zero** | `diff == 0` or `diff > 256` → **zero** | `diff ∈ [1..256]` → **hash** | `diff > 256` → **zero** |
| ethrex | `u64::try_from` = Err → take_if None → **zero** | `n < block_number` false → **zero** | `n < block_number && diff ≤ 256` → **hash** | `diff > 256` → **zero** |

**Edge case: `n = u64::MAX`**. Realistic `C ≪ 2^63`. All six return
zero; besu's signed-`toLong` interprets `u64::MAX` as `-1` →
`< 0` catches → zero.

**Edge case: `n = 2^63`**. besu's `toLong` returns `long.MinValue` →
`< 0` → zero. nethermind clamps to `long.MaxValue` → ≥ header → zero.
Others also produce zero by their respective predicates.

**Edge case: `currentBlock < 256`**. Lower bound clamps to 0 in
every client (geth's explicit `if upper < 257 { lower = 0 }`;
besu/nethermind/ethrex/revm naturally via subtract-and-compare
without underflow).

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 static gas 20 | ✓ `GasExtStep` | ✓ `BLOCKHASH_OPERATION_GAS_COST` | ✓ `GasExtStep` | ✓ `gas::BLOCKHASH` | ✓ `BLOCKHASH: u64 = 20` | ✓ `GasCostOf.BlockHash = 20` |
| H2 lookback 256 inclusive | ✓ `[lower, upper)` w/ `lower = max(0, C−256)` | ✓ `BlockHashLookup.getLookback() = 256` | ✓ `params.BlockHashOldWindow` | ✓ `BLOCK_HASH_HISTORY = 256` | ✓ `block_number - n <= 256` | ✓ via `GetBlockhash` provider |
| H3 u256 overflow → zero | ✓ `Uint64WithOverflow` | ✓ `MAX_BLOCK_ARG_SIZE = 8` | ✓ same as geth | ✓ `checked_sub` None | ✓ `u64::try_from` Err | ✓ clamp to `long.MaxValue` |
| H4 EIP-2935 parallel CALL path (not opcode mod) | ✓ system call in state-processor; opcode unchanged | ✓ `PraguePreExecutionProcessor` system call; opcode unchanged | ✓ direct state write; opcode unchanged | ✓ system call via handler; opcode unchanged | ✓ `process_block_hash_history`; opcode unchanged | ✓ `BlockhashStore` direct write; opcode unchanged |
| H5 cross-path parity (BLOCKHASH = SLOAD on history slot) | ✓ both reflect same parent hash | ✓ | ✓ | ✓ | ✓ | ✓ |
| H6 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

Catalogued differential vectors from the original audit
(happy-path H1–H4; zero-boundary Z1–Z9; overflow O1–O6; gas G1–G3;
contextual C1–C5; cross-path X1–X3; priority P1–P3) all remain in the
seed set. Highlights:

  * **H2** — BLOCKHASH(`current − 256`) exactly: must return hash
    (256 is **inclusive** in all clients).
  * **Z3** — BLOCKHASH(`current − 257`): zero (just outside window).
  * **Z4** — BLOCKHASH(`current − 8191`) inside EIP-2935 history but
    outside opcode window: opcode → zero; CALL to history contract
    slot `((C−8191) % 8192)` → real hash. Asymmetry is intentional
    Prague behaviour.
  * **O3** — BLOCKHASH(`2^63`) at realistic `C`: exercises besu's
    signed-`toLong` negative path; all six return zero.
  * **O6** — BLOCKHASH(`2^255`) at `C = 10`: exercises nethermind's
    `a > long.MaxValue` clamp.
  * **P1** — `n = u64::MAX` with `C = u64::MAX − 10`: would expose a
    client that does `requested ≤ current + 256` arithmetic with
    wrap-around. All six use the subtract-and-compare formulation;
    none wrap.
  * **P2** — `currentBlock = 256, requested = 0`: boundary between
    in-window and out-of-window when `C` equals the lookback exactly.
    All six return hash (inclusive at `C − 256`).
  * **X1** — at block `C`, `BLOCKHASH(C − 1)` and SLOAD slot
    `((C−1) % 8191)` of the history contract must return the same
    32 bytes.

EELS state-test fixtures cover the canonical paths under
`vm/blockhash/test_*` and `prague/eip2935_block_history/test_*`.
All six clients pass on every CI run (item #25).

## Conclusion

No consensus divergence on BLOCKHASH at Prague/Osaka. Static gas 20,
lookback 256 inclusive, five distinct u256-to-native squashing
strategies (geth/erigon `Uint64WithOverflow`, revm `checked_sub`,
ethrex `u64::try_from + take_if`, nethermind clamp-to-`long.MaxValue`,
besu trim+`size > 8` reject) all observably equivalent on the full
`u256 → {in-window, out-of-window, overflow}` decision tree.

EIP-2935 (8192-slot history-storage contract, item #59) is a
**parallel CALL-accessible path**, not an opcode modification at
Prague/Osaka. A future fork (EIP-7709) is expected to replace the
opcode with a direct SLOAD against the contract; that's not
Prague/Osaka. Cross-path parity (`BLOCKHASH(n) ≡ SLOAD(history,
(n % 8192))` for n in the 256-window) is a consensus invariant and
holds because both paths reflect the same underlying block header
hash.

Re-confirms item #59 (system-contract EIP-2935 wiring). Osaka
inherits Prague's BLOCKHASH unchanged. Status remains
`source-code-reviewed` pending the H1–P3 fuzzing harness; no current
divergence and no further audit action.
