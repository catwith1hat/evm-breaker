# Item #71 — BLOCKHASH (0x40) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of BLOCKHASH under Prague semantics. The opcode remains unchanged at Prague: a fixed 256-block lookback window, static gas 20, returns zero for any block number outside `[currentBlock-256, currentBlock-1]`. EIP-2935 (the 8192-slot history-storage contract at `0x0000F90827F1C53a10cb7A02335B175320002935`) is a **parallel** access path usable via CALL; it does **not** modify the BLOCKHASH opcode's window at Prague. (A future hard fork — Osaka/Amsterdam — will replace the opcode's implementation to read from that contract; at Prague, BLOCKHASH still uses the legacy 256-hash array exposed by the host.)

All six implementations agree on the zero-return cases and hash path. The interesting divergence risk is in how each client handles a stack value that exceeds `u64::MAX` — geth/erigon branch on the `Uint64WithOverflow()` flag, revm uses `checked_sub` then saturating cast, ethrex uses a `u64::try_from` + `take_if` closure, nethermind clamps to `long.MaxValue`, besu rejects any decoded byte-string longer than 8 bytes. Five different encodings of "if the requested number doesn't fit in a long, return zero", all producing identical observable state.

## Surfaces audited

1. **Stack shape.** 1 input (block number, u256), 1 output (hash or zero, 32 bytes big-endian).
2. **Static gas 20.** `GasExtStep` / `BlockhashGas` / `BLOCKHASH_OPERATION_GAS_COST` / `GasCostOf.BlockHash` / `gas_cost::BLOCKHASH`. Same constant since Frontier.
3. **Stack underflow.** All six clients reject with the same error class as other stack ops.
4. **Gas check.** All six check `remaining >= 20` before execution; on insufficient gas, frame halts consuming remaining (all-gas-burn).
5. **Requested-number decoding.** Top-of-stack is a 256-bit unsigned integer. Each client converts to a native integer with overflow/saturation rules (see below).
6. **Lookback window (256 blocks).** If the requested number is within `[currentBlock - 256, currentBlock - 1]` (inclusive on both sides), push the hash; otherwise push zero.
7. **Zero-return cases.** Five distinct zero-return triggers, all of which must produce the same result:
   - Requested number == current block number (self-reference). Not an error — pushes zero.
   - Requested number > current block number (future). Pushes zero.
   - Requested number < current block number − 256 (too old). Pushes zero.
   - Requested number does not fit in u64 / long. Pushes zero.
   - `currentBlock < 256` lower-bound clamp: only blocks in `[0, currentBlock-1]` are valid (no negative-number wrap-around).
8. **Hash retrieval.** When inside the window, the client calls a host-provided `GetHash(num)` / `block_hash(num)` / `get_block_hash(num)` / `GetBlockhash(currentHeader, num, spec)` / `BlockHashLookup.apply(frame, num)`. Returns a 32-byte keccak of the historical block's RLP header.
9. **Tracing hooks.** geth emits `OnBlockHashRead` + `stateless witness` AddBlockHash; nethermind emits `ReportBlockHash`; others have no dedicated hook. Tracing is observationally irrelevant for consensus.
10. **EIP-2935 at Prague.** All six clients run the system-contract history-insertion logic at block-start (writing `parent.hash` to slot `(parent_block_number % 8192)` of `0x0000F90827F1C53a10cb7A02335B175320002935`). This happens *before* transactions execute. User contracts can read from that slot via CALL. But BLOCKHASH opcode itself does not touch the contract at Prague.
11. **Frame exit.** Returns to pc+1; frame continues.

## Per-client constants

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Static gas | `params.BlockhashGas = 20` | `gas::BLOCKHASH = 20` (implicit via `GAS_EXT_STEP`) | `params.BlockhashGas = 20` | `GasCostOf.BlockHash = 20` | `BLOCKHASH_OPERATION_GAS_COST = 20` | `BLOCKHASH: u64 = 20` |
| Lookback window | hard-coded `256` | `BLOCK_HASH_HISTORY = 256` | `params.BlockHashOldWindow = 256` | checked via provider | `BlockHashLookup.getLookback() = 256` | `LAST_AVAILABLE_BLOCK_LIMIT = 256` |
| Max encoded-arg bytes | via `Uint64WithOverflow` | via `as_u64_saturated` + `checked_sub` | via `Uint64WithOverflow` | clamped to `long.MaxValue` | explicit `MAX_BLOCK_ARG_SIZE = 8` | via `u64::try_from` |

Source pointers:

- **geth:** `core/vm/instructions.go:431-459` (`opBlockhash`: peek; `Uint64WithOverflow` — if overflow, clear stack and return; compute `upper = block_number`; `lower = upper<257 ? 0 : upper-256`; if `num64 in [lower, upper)` → `GetHash(num64)` + `witness.AddBlockHash` + `tracer.OnBlockHashRead` + `num.SetBytes(res[:])`, else `num.Clear()`). Gas table `jump_table.go`: 20.
- **erigon:** `execution/vm/instructions.go:672-699` (`opBlockhash`, structurally identical to geth; uses `params.BlockHashOldWindow` instead of hard-coded 256; no witness hook; no tracer hook). Gas: `GasExtStep` in `gas_table.go`.
- **besu:** `evm/src/main/java/org/hyperledger/besu/evm/operation/BlockHashOperation.java` full file. Gas check first (line 44); pop + `trimLeadingZeros()` (49); reject if `blockArg.size() > 8` → push `Hash.ZERO` (50-53); `blockArg.toLong()` → `soughtBlock` (55); three-way zero check `soughtBlock < 0 || >= currentBlockNumber || < (current - getLookback())` (62-64); else `blockHashLookup.apply(frame, soughtBlock)` (67). Default `BlockHashLookup.getLookback() = 256` (in `BlockHashLookup.java`).
- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Environment.cs:773-807` (`InstructionBlockHash`). Consume gas first (778); pop `UInt256 a` (781); clamp to `long` (line 784: `long number = a > long.MaxValue ? long.MaxValue : (long)a`); if `number >= header.Number` set `blockHash = null` (788-789); else delegate to `vm.BlockHashProvider.GetBlockhash(header, number, vm.Spec)` (790); push bytes or zero-32 (793); tracer hook (796-799). The actual lookback check happens inside the provider (returns null if out-of-range).
- **revm:** `crates/interpreter/src/instructions/host.rs:163-192` (`blockhash`: peek; `checked_sub(block_number, requested)` — if None (requested > current), set zero and return (171-174); cast diff to u64 (saturated); `diff == 0` → zero (179-182); `diff <= BLOCK_HASH_HISTORY (256)` → `host.block_hash(requested_u64)` + be-bytes (184-188); else zero (189-191)). Gas table: 20.
- **ethrex:** `crates/vm/levm/src/opcode_handlers/block.rs:29-62` (`OpBlockHashHandler::eval`). Charge 20 (33-34); pop; `u64::try_from(n).ok().take_if(|&mut n| n < env.block_number && env.block_number - n <= 256)` returns Some only if in window (43-48); else push zero (56-57); Some branch → `db.store.get_block_hash(block_number)` → reverse-to-big-endian → push (50-55).

## Observational-equivalence proof (number decoding)

All five encodings of "squash u256 → u64 with out-of-range → zero-return" are observationally equivalent. Let `n` be the u256 stack value and `C` the current block number.

| Client | If `n > u64::MAX` | If `u64::MAX >= n >= C` | If `C - 256 <= n < C` | If `n < C - 256` |
| --- | --- | --- | --- | --- |
| geth | `overflow=true` → clear → **zero** | no overflow, `num64 >= upper` → else branch → **zero** | **hash** | else → **zero** |
| erigon | same as geth | same | same | same |
| besu | `blockArg.size() > 8` → **zero** | `soughtBlock >= currentBlockNumber` → **zero** | **hash** | `soughtBlock < current - 256` → **zero** |
| nethermind | `number = long.MaxValue` → `>= header.Number` → `blockHash=null` → **zero** | `number >= header.Number` → **zero** | `GetBlockhash` returns hash for window → **hash** | `GetBlockhash` returns null → **zero** |
| revm | `checked_sub(C, n)` = None (since n > u64 > C) → **zero** | `diff == 0` or `diff > 256` → **zero** | `diff in [1..256]` → **hash** | `diff > 256` → **zero** |
| ethrex | `u64::try_from` = Err → `take_if` short-circuits → **zero** | `n < block_number` = false → **zero** | `n < block_number && diff <= 256` → **hash** | `diff > 256` → **zero** |

**Edge case: `n == u64::MAX` exactly.** geth/erigon use `Uint64WithOverflow` which returns `(u64::MAX, false)` — no overflow flag. So `num64 = u64::MAX`; then `num64 >= upper (=C)` is true for any realistic C → else → zero. revm: `checked_sub(C, n)` = None (since n >> C for any realistic C) → zero. ethrex: `try_from` succeeds → `take_if` → `n < block_number` false → zero. besu: `blockArg.size()` after trimming is exactly 8 → not `> 8` → proceeds → `toLong() = u64::MAX` interpreted as **signed** long = −1 → `soughtBlock < 0` → zero. nethermind: `a > long.MaxValue` true → clamped to `long.MaxValue` → `>= header.Number` → zero. **All six return zero.**

**Edge case: `n == 2^63` (just above `long.MaxValue`).** geth/erigon: fits in u64 → `num64 = 2^63`; if C is realistic (< 2^63), `num64 >= C` → zero. revm: `checked_sub(C, n)` = None → zero. ethrex: fits in u64 → `n < C` false → zero. besu: `blockArg.size() == 8` (not trimmed) → proceed → `toLong() = -2^63` → negative → zero. nethermind: `a > long.MaxValue` true → clamp → ≥ header → zero. **All six return zero.** The fact that besu's signed `toLong()` makes `2^63` appear negative is benign, because the negative check catches it.

**Edge case: `currentBlockNumber < 256`.** `upper = C`, `lower = 0` (geth/erigon), or `current - 256` underflows to a large number in unsigned arithmetic — but besu and nethermind and ethrex compute `current - lookback` only when needed. Specifically: ethrex uses `block_number - block_number_requested <= 256`, which is only computed when `block_number_requested < block_number` (no underflow). besu uses `soughtBlock < (currentBlockNumber - getLookback())`, which for `currentBlockNumber < 256` (e.g. 100) computes a negative long (−156), and the check becomes "requested < -156" which is always false for non-negative requested → window is `[0, currentBlockNumber-1]`. revm computes `diff = C - requested` via `checked_sub`, which is None if `requested > C`, else a positive u64 — `diff <= 256` naturally bounds the window. **All six produce the same window** `[max(0, C-256), C-1]` for low C.

## Per-client divergence tests

These are the variations most likely to expose a consensus bug if someone were to introduce one. All six currently pass; changes in this area must preserve these behaviors.

| Probe | geth | erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| `n = C`     | 0 | 0 | 0 | 0 | 0 (via `diff == 0` short-circuit) | 0 |
| `n = C - 1` | hash(C-1) | same | same | same | same | same |
| `n = C - 256` | hash(C-256) | same | same | same | same (diff=256 → `<= 256`) | same (diff=256 → `<= 256`) |
| `n = C - 257` | 0 | 0 | 0 | 0 | 0 | 0 |
| `n = C + 1` | 0 | 0 | 0 | 0 | 0 (checked_sub None) | 0 |
| `n = 0, C < 256` | hash(0) if C > 0 else 0 | same | same | same | same | same |
| `n = 2^64` | 0 (overflow flag) | 0 | 0 (size > 8) | 0 (clamp) | 0 (checked_sub None) | 0 (try_from Err) |
| `n = 2^256 - 1` | 0 | 0 | 0 | 0 | 0 | 0 |

## EIP-2935 at Prague — parallel path, not opcode modification

Block-processing hook (all six clients): at the start of each block, the parent block's hash is written to slot `(parent_block_number % 8192)` of the **history storage contract** at address `0x0000F90827F1C53a10cb7A02335B175320002935`. This is done via a system call with sender `0xffff...fffe` (system address), no gas charged from any EOA.

**But BLOCKHASH opcode is unchanged at Prague.** All six clients still implement BLOCKHASH as "return `hashes[n]` if `n in [C-256, C-1]` else zero", reading from the host's historical-hash cache, not from the contract storage. A post-Prague fork (Osaka/Amsterdam/7709) is expected to replace BLOCKHASH with a direct SLOAD against the history contract, but that's not Prague.

**Consequence for consensus testing:** BLOCKHASH(n) for `n in [C-256, C-1]` and a CALL into the history contract reading slot `(n % 8192)` must produce the same 32-byte result at Prague — because both paths reflect the same underlying block's header hash. A divergence there would be a client bug. For `n in [C-8192, C-257]` (outside the 256 window but inside the 8192 history), BLOCKHASH returns zero while the contract returns the actual hash. This is intentional.

## Fuzzing vectors

The vectors below exercise each zero-return branch and each decoding path. Gas metering is uniform, so no gas-divergence probes are needed beyond the standard out-of-gas edge cases.

### Happy-path hash reads
- **H1.** Standard BLOCKHASH of `current - 1` at block `C = 10_000_000`. Must return the parent hash. All six.
- **H2.** BLOCKHASH of `current - 256` exactly (bottom of window). Must return hash. Check that 256 is *inclusive* in all clients.
- **H3.** BLOCKHASH of `current - 128` (middle of window). Basic sanity.
- **H4.** Two sequential BLOCKHASH calls for the same block number. Must return the same hash each time; no per-call caching state leak.

### Zero-return boundary
- **Z1.** BLOCKHASH of `current` (self-reference). Must return zero.
- **Z2.** BLOCKHASH of `current + 1` (future block). Zero.
- **Z3.** BLOCKHASH of `current - 257` (just outside window). Zero.
- **Z4.** BLOCKHASH of `current - 8191` (inside EIP-2935 history, outside opcode window). Zero from opcode. Paired with a CALL to the history contract slot to confirm the contract returns non-zero.
- **Z5.** BLOCKHASH at block 0 (genesis as current, no parent). All probes zero.
- **Z6.** BLOCKHASH at block 1: probe `n=0` → hash(0), `n=1` → zero (self), `n=2` → zero.
- **Z7.** BLOCKHASH at block 255: probe `n=0` → hash(0) (in window), `n=255` → zero.
- **Z8.** BLOCKHASH at block 256: probe `n=0` → hash(0) (still in window — the `current - 256` entry), `n=256` → zero.
- **Z9.** BLOCKHASH at block 257: probe `n=0` → zero (just outside); `n=1` → hash(1) (bottom of window).

### u64 overflow path (the most likely divergence surface)
- **O1.** BLOCKHASH(2^64). Zero.
- **O2.** BLOCKHASH(2^64 - 1). Zero.
- **O3.** BLOCKHASH(2^63). Zero. (Exercises besu's signed-toLong negative case.)
- **O4.** BLOCKHASH(2^63 + 1). Zero.
- **O5.** BLOCKHASH(2^256 - 1). Zero.
- **O6.** BLOCKHASH with `current_block = 10` and requested = `2^255`. Zero. (Exercises nethermind's `a > long.MaxValue` clamp; would incorrectly wrap in a client that cast u256 directly.)

### Gas edge cases
- **G1.** Gas exactly 20 before execution. Must succeed, 0 gas remaining after.
- **G2.** Gas exactly 19. Must fail with OOG, frame halts burning all.
- **G3.** Gas 20, stack empty. Must fail with underflow — but does the client charge gas first or check underflow first? Revm charges gas first (since there's no dynamic component), geth charges via jump-table machinery. The observable outcome is identical (frame halts all-gas-burn).

### Contextual probes
- **C1.** BLOCKHASH from CREATE init-code (the newly-created contract reading parent block hash). Must return hash(parent).
- **C2.** BLOCKHASH from within a DELEGATECALL'd frame (executing address is caller's, but BLOCKHASH has no address dependency).
- **C3.** BLOCKHASH from within a STATICCALL'd frame. Must succeed (BLOCKHASH is read-only).
- **C4.** BLOCKHASH after several CALL/RETURN cycles — confirm no frame-state pollution of the block-hash cache.
- **C5.** BLOCKHASH inside a frame that is about to REVERT — the pushed hash goes into discarded memory, but the gas is still consumed. Confirm parent frame sees correct gas deduction.

### EIP-2935 parity (cross-path)
- **X1.** At block `C`, call `BLOCKHASH(C - 1)` and also SLOAD slot `((C-1) % 8192)` of the history contract. Both must return the same 32 bytes.
- **X2.** BLOCKHASH at a block where the parent was recently inserted by the system contract at block-start. The two paths must agree.
- **X3.** At block `C = 10_000`, call `BLOCKHASH(C - 500)` (outside 256 window). Must return zero. Call history contract slot `((C-500) % 8192)` — must return the real hash. Asymmetry is correct Prague behavior.

### Priority (highest bug-yield)
- **P1.** A block number equal to `u64::MAX` on the stack with `currentBlock = u64::MAX - 10`. Would expose a client that does `requested <= current + 256` arithmetic with wrap-around instead of `current - requested <= 256`. All six use the subtract-and-compare formulation (geth via `upper - 256`, revm via `checked_sub`, besu via `current - lookback`, etc.), so none wrap. But this is the exact pattern that'd show up under hypothetical sloppy refactoring.
- **P2.** `currentBlock = 256, requested = 0`. Boundary between "in window" and "out of window" when C equals the lookback exactly. All six: in window (inclusive at C-256). A client computing `lower = current - 256 + 1 = 1` would incorrectly exclude 0.
- **P3.** `n = 2^64` with `currentBlock = 2^64 - 1`. Would expose a client that computes `current - requested` after casting requested to u64 (giving `u64::MAX - 0 = u64::MAX`, in-window!). All six check overflow *before* cast, so they return zero correctly.

## Summary

No divergence expected. All six clients implement identical semantics via five distinct decoding strategies for the u256 stack value; each strategy is observationally equivalent on the full `u256 → {in-window, out-of-window, overflow}` decision tree. The opcode is semantically unchanged at Prague (EIP-2935 is a parallel system-contract path, not an opcode modification). Priority fuzzing vectors are **O3** (besu's signed-long negative path on `n=2^63`), **P1** (u64::MAX near block u64::MAX edge), and **X1-X3** (EIP-2935 cross-path parity).
