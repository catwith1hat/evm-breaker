# Item #68 — KECCAK256 (0x20) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of the KECCAK256 opcode (0x20, formerly SHA3) at Prague: gas formula `30 + 6·ceil(len/32) + memory_expansion`, stack pop ordering `(offset, len)`, `len == 0` fast-path semantics, memory read with implicit zero-pad past current memory size, output hash pushed as 32-byte big-endian `uint256`, and ordering of word-cost vs memory-cost gas charge. Uniform across all six clients; no new divergence identified.

KECCAK256 is a pure memory-reading arithmetic opcode — it does not touch the state tree, has no cold/warm access-list interaction, no EIP-7702 semantics, no static-context rejection. It is however foundational: it is the primitive behind CREATE2 address derivation (keccak256(0xff ‖ sender ‖ salt ‖ keccak256(init_code))), EIP-1052 EXTCODEHASH result, EIP-2929 access-list trie key hashing (off-opcode), and storage-slot key derivation in Solidity. A divergence in the base or word gas constants, or in the ceiling-word rounding, or in how `len == 0` is treated, would break every one of those downstream users.

## Surfaces audited

1. **Stack pop order.** Top to bottom: `offset, len`. Result replaces the top slot (all six clients pop or peek accordingly).
2. **Gas formula.** `30 (base) + 6·ceil(len/32) (word cost) + memory_expansion(offset, len)`. The base cost is charged at dispatch time (instruction-table constantGas / static cost) and the dynamic cost adds the word+memory terms.
3. **Word-count rounding.** `ceil(len/32)` — `(len + 31) / 32` in geth/erigon/besu, `len.div_ceil(32)` in revm, `Div32Ceiling(len)` in nethermind, `len.div_ceil(WORD)` in ethrex. All agree.
4. **`len == 0` memory-expansion fast-path.** When `len == 0`, memory is NOT expanded even if `offset` would otherwise require expansion (spec: zero-length memory access is a no-op). All six clients implement this: geth `calcMemSize64WithUint` early-returns 0, besu `Memory.calculateNewActiveWords` early-returns `activeWords`, nethermind `CalculateMemoryCost` early-returns 0 on `length.IsZero`, revm `keccak256` skips `resize_memory!` inside the `len == 0` arm, ethrex `calculate_memory_size` returns 0 when `size == 0`.
5. **`len == 0` hash result.** Return value must be `KECCAK_EMPTY` (`c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`). geth/erigon/besu/nethermind/ethrex compute it through the hasher each time (with empty data). revm short-circuits directly to the constant `primitives::KECCAK_EMPTY` without calling the hasher — optimization only, result identical.
6. **Memory read shape.** Reads exactly `len` bytes starting at `offset`. For a successful call, gas has already paid for the memory expansion, so the read never sees uninitialized memory — the expansion step zero-filled the new bytes.
7. **Ordering of word cost vs memory cost.** geth: `memoryGasCost` then wordGas, combined via SafeAdd. erigon: same. besu: `copyWordsToMemoryGasCost` computes `baseCost + wordCost + memoryCost`, single atomic charge. nethermind: charges `Sha3 + Sha3Word * ceil(len/32)` FIRST (out-of-gas check), THEN `UpdateMemoryCost` (second out-of-gas check). revm: `gas!(keccak256_cost(len))` (word only — no base!) THEN `resize_memory!` (memory expansion). ethrex: single combined `gas_cost::keccak256(new_size, current_size, len)` via `copy_behavior(…, KECCAK25_DYNAMIC_BASE, KECCAK25_STATIC)`. Observational equivalence via total-gas-check invariant — item #63 / #65 argument.
8. **Base gas charging mechanism.** geth/erigon: attached in `jump_table` as `constantGas: params.Keccak256Gas`. besu: included in `copyWordsToMemoryGasCost(baseGasCost=30, …)`. nethermind: inline `GasCostOf.Sha3 = 30`. revm: attached at instruction-table construction as `Instruction::new(system::keccak256, gas::KECCAK256)` where `KECCAK256 = 30`. ethrex: inside `copy_behavior` as `static_cost = 30`. All charge 30 exactly once per opcode dispatch.
9. **Output encoding.** 256-bit hash pushed big-endian. geth `size.SetBytes(hasherBuf[:])`, erigon `size.SetBytes(hasherBuf[:])`, besu `pushStackItem(keccak256(bytes))` (Tuweni Bytes32), nethermind `Push32Bytes<TTracingInst>(in keccak)`, revm `*top = hash.into()`, ethrex `push(u256_from_big_endian(&keccak256(...)))`. All produce identical numeric values.

## Per-client constants (uniform)

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Base gas | `params.Keccak256Gas = 30` | `gas::KECCAK256 = 30` | `params.Keccak256Gas = 30` | `GasCostOf.Sha3 = 30` | `KECCAK256_OPERATION_BASE_GAS_COST = 30` | `KECCAK25_STATIC = 30` |
| Per-word gas | `params.Keccak256WordGas = 6` | `gas::KECCAK256WORD = 6` | `params.Keccak256WordGas = 6` | `GasCostOf.Sha3Word = 6` | `KECCAK256_OPERATION_WORD_GAS_COST = 6` | `KECCAK25_DYNAMIC_BASE = 6` |
| Word-ceil fn | `toWordSize((x+31)/32)` | `num_words(x) = x.div_ceil(32)` | `ToWordSize` | `Div32Ceiling(in b)` | `numWords(x) = ceil(x/32)` | `.div_ceil(WORD)` |

Source pointers:

- **geth:** `core/vm/instructions.go:233` (`opKeccak256` pops offset + peeks size, fills size slot with hash), `core/vm/gas_table.go:256` (`gasKeccak256`: memory cost + `params.Keccak256WordGas * toWordSize(size)` added via SafeAdd, overflow-checked), `core/vm/memory_table.go:19` (`memoryKeccak256` via `calcMemSize64(stack.Back(0), stack.Back(1))`), `core/vm/common.go:38` (`calcMemSize64WithUint` early-returns 0 on `length64 == 0`), `core/vm/jump_table.go:423` (`constantGas: params.Keccak256Gas`, `dynamicGas: gasKeccak256`, `memorySize: memoryKeccak256`, 2 pops 1 push), `params/protocol_params.go:43` (`Keccak256Gas = 30`, `Keccak256WordGas = 6`).
- **erigon:** `execution/vm/instructions.go:360` (`opKeccak256`, identical to geth with `FastKeccak` hasher), `execution/vm/gas_table.go:263` (`gasKeccak256`), `execution/vm/jump_table.go:475` (jump-table entry).
- **besu:** `evm/src/main/java/org/hyperledger/besu/evm/operation/Keccak256Operation.java` full file (pops from/length, calls `keccak256OperationGasCost`, checks gas, reads memory, pushes hash), `evm/src/main/java/org/hyperledger/besu/evm/gascalculator/FrontierGasCalculator.java:489` (`keccak256OperationGasCost` delegates to `copyWordsToMemoryGasCost(frame, 30, 6, offset, length)`), same file:537 (`copyWordsToMemoryGasCost` = `wordCost*numWords(length) + baseGasCost + memoryExpansionGasCost`), same file:394 (`memoryExpansionGasCost`: `post - pre` where both are `memoryCost(activeWords)` — quadratic), `evm/src/main/java/org/hyperledger/besu/evm/frame/Memory.java:96` (`calculateNewActiveWords` early-returns `activeWords` on `numBytes == 0`).
- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Crypto.cs` full file (`InstructionKeccak256`: pops two UInt256s, charges static+word gas, then `UpdateMemoryCost`, then `KeccakCache.ComputeTo`, then `Push32Bytes`), `src/Nethermind/Nethermind.Core/GasCostOf.cs:49-50` (`Sha3 = 30`, `Sha3Word = 6`), `src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:182` (`UpdateMemoryCost` delegates to `Memory.CalculateMemoryCost`), `src/Nethermind/Nethermind.Evm/EvmPooledMemory.cs:255` (`CalculateMemoryCost` early-returns 0 on `length.IsZero`).
- **revm:** `crates/interpreter/src/instructions/system.rs:17` (`keccak256`: `popn_top!([offset], top, …)`, `as_usize_or_fail!` for len, `gas!(keccak256_cost(len))`, `len == 0 ⇒ KECCAK_EMPTY` short-circuit, else `resize_memory!` + `primitives::keccak256(memory.slice_len(from, len))`, `*top = hash.into()`), `crates/interpreter/src/instructions.rs:165` (`Instruction::new(system::keccak256, gas::KECCAK256)` attaches the base 30), `crates/context/interface/src/cfg/gas.rs:49-52` (`KECCAK256 = 30`, `KECCAK256WORD = 6`), `crates/context/interface/src/cfg/gas_params.rs:520` (`keccak256_cost(len)` = `KECCAK256WORD * num_words(len)`, saturating_mul).
- **ethrex:** `crates/vm/levm/src/opcode_handlers/keccak.rs` full file (`OpKeccak256Handler`: pops `[offset, len]`, calls `calculate_memory_size(offset, len)`, `increase_consumed_gas(gas_cost::keccak256(…))`, `memory.load_range(offset, len)`, `crypto.keccak256(…)`, push), `crates/vm/levm/src/gas_cost.rs:42-43` (`KECCAK25_STATIC = 30`, `KECCAK25_DYNAMIC_BASE = 6`), same file:342 (`keccak256` delegates to `copy_behavior(new_size, current_size, size, DYNAMIC_BASE, STATIC)`), `crates/vm/levm/src/memory.rs:349` (`calculate_memory_size` returns 0 when `size == 0`).

## Ordering differences (observationally equivalent)

| Step | geth / erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- |
| (a) Pop `offset` | pop | pop | pop | pop (array) | pop (array) |
| (b) Read `len` | peek (reuse slot for result) | pop | pop | top (mutable ref) | pop (array) |
| (c) Memory-size calc | separate `memoryKeccak256` fn | inside `copyWordsToMemoryGasCost` | `UpdateMemoryCost` | `resize_memory!` | `calculate_memory_size` |
| (d) Base 30 charged | at dispatch (constantGas) | inside copyWordsToMemoryGasCost | inline | at dispatch (Instruction::new) | inside copy_behavior |
| (e) Word cost charged | inside dynamicGas | inside copyWordsToMemoryGasCost | BEFORE memory cost | via `keccak256_cost` BEFORE `resize_memory!` | inside copy_behavior |
| (f) Memory cost charged | inside dynamicGas (SafeAdd) | inside copyWordsToMemoryGasCost | AFTER word cost (separate check) | inside `resize_memory!` AFTER word cost | inside copy_behavior |
| (g) Hash computation | after all gas charged | after gas charged | after all gas charged | `len==0` short-circuits to `KECCAK_EMPTY` | after gas charged |

**Note A (nethermind split charge):** nethermind is the only client that splits word-cost and memory-cost into two separate gas-policy calls with two OOG checks. If the word cost alone exceeds remaining gas, memory cost is never computed. Under a single total gas budget this is observationally equivalent to the other clients' combined single-charge behavior: in both cases the frame halts consuming all gas, and no state was touched before.

**Note B (revm split charge):** revm similarly charges word cost (`gas!(keccak256_cost)`) before `resize_memory!`. Same equivalence argument.

**Note C (revm `len == 0` short-circuit):** revm returns the `KECCAK_EMPTY` constant without calling the hasher. `keccak256("") == KECCAK_EMPTY = c5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470` is a cryptographic identity, so the short-circuit produces the same result as actually running the hasher. Recorded as a bypass path that must remain correct across any hasher change.

**Note D (geth/erigon stack peek):** geth and erigon use `pop(), peek()` to avoid allocating a second slot for the result — the length slot is reused to hold the hash after it has served its gas-computation purpose. Besu, nethermind, revm (via `popn_top`), and ethrex do a clean pop-then-push. Equivalent stack state at exit.

## Stack/state semantics

- Two stack items in, one out — delta −1.
- Stack-underflow check is managed at dispatch (geth/erigon/nethermind/revm) or the first `popStackItem()` call (besu). ethrex uses `pop()?` returning an error for underflow.
- No state read, no state write, no logs, no access-list mutation.
- Never fails except on: stack underflow, OOG, memory overflow (`offset + len` > `2^64`).
- No static-context rejection (pure read of memory, doesn't count as state change).

## Hasher backends

All six clients use Keccak-256 variant (NIST SHA-3 padding but with 0x01 instead of 0x06):

- geth/erigon: `crypto.NewKeccakState()` / `keccak.NewFastKeccak()` — `golang.org/x/crypto/sha3` with Ethereum padding, wrapped per-interpreter (reused across opcodes via `Reset()`).
- besu: `org.hyperledger.besu.crypto.Hash.keccak256` → tuweni-crypto wrapping Bouncy Castle.
- nethermind: `KeccakCache.ComputeTo` with an LRU cache for frequently-seen preimages.
- revm: `primitives::keccak256` from alloy-primitives (via `tiny-keccak`).
- ethrex: `vm.crypto.keccak256` abstract trait — standard implementation uses `tiny-keccak`.

All produce identical 32-byte digests for identical inputs. A divergence here would be catastrophic (would propagate to trie root, log bloom, CREATE2 addresses, signatures) and has been extensively tested by the Ethereum Foundation test suite. Not re-audited at this level; cross-referenced only.

## EIP-7702 and state-tree interaction

KECCAK256 is pure memory-only; EIP-7702 has zero impact. There is no access-list warm-up and no delegation resolution. The opcode is identical pre- and post-Prague.

The CREATE2 address-derivation formula `address = keccak256(0xff ‖ sender ‖ salt ‖ keccak256(init_code))[12:]` depends on KECCAK256 being correct; item #62 (CREATE/CREATE2) audited that derivation separately.

## Fuzzing vectors

F1. `offset = 0, len = 0` — base cost 30, no memory expansion, hash = KECCAK_EMPTY. Exercises revm's short-circuit path.
F2. `offset = 0, len = 32` — base 30 + word 6 + memory_cost(32) = 30 + 6 + 3 = 39 (memory cost for 1 word is 3).
F3. `offset = 0, len = 33` — base 30 + word 6·2 + memory_cost(64) = 30 + 12 + 6 = 48 (ceiling up to 2 words for both word count and memory).
F4. `offset = 0xFFFFFFFFFFFFFFFF, len = 0` — OOG/overflow: `len == 0` should make memory expansion a no-op regardless of offset. All six clients should charge only the base 30 and return KECCAK_EMPTY. **Divergence hunt: does any client reject the offset even when len=0?** (Geth's `calcMemSize64WithUint` explicitly documents this; besu's `Memory.calculateNewActiveWords` does likewise; verify others.)
F5. `offset = 0, len = 2^32` — massive word count, should OOG via overflow check before even computing memory cost. Tests overflow-safety in all six `SafeMul` / `saturating_mul` / `clampedMultiply` calls.
F6. `offset = 2^63, len = 2^63` — clampedAdd overflow in besu, SafeAdd overflow in geth, checked_add in ethrex, saturating_mul in revm.
F7. Hash pre-image with non-aligned length (`len = 65`) — exercises `ceil(65/32) = 3` word cost and 3-word memory expansion.
F8. `offset = 32, len = 32` — memory_cost(64) - memory_cost(32) = 6 - 3 = 3 incremental (when memory already has 32 bytes, this is 0 incremental).
F9. KECCAK256 after MSTORE — verifies that bytes written by MSTORE are visible to KECCAK256's memory read (same call frame, no caching anomaly).
F10. KECCAK256 reading past current memory — exercises zero-pad: memory expansion was paid for, bytes past previous size should read as zero. Hash should match `keccak256(prefix ‖ zeros(len - prefix_len))`.
F11. KECCAK256 inside STATICCALL — should succeed (no state mutation).
F12. KECCAK256 inside CREATE init-code — memory-expansion gas interacts with sub-call's own gas budget; verify init-code's memory doesn't leak to parent.
F13. Two sequential KECCAK256 with identical input — second call charges the same gas (no memoization in consensus), produces the same hash. Tests that hashing state (if any) is reset between calls. Nethermind's `KeccakCache` is an internal cache, must produce identical results.
F14. Stack underflow: one item on stack — halt with underflow. Gas: nethermind/revm/ethrex charge base before underflow check; geth/erigon/besu check underflow first. Observationally equivalent (halt, all gas gone).
F15. KECCAK256 with `offset + len` just below `2^64` boundary — clampedAdd in besu, explicit overflow check in geth/erigon, saturating in revm, checked in ethrex. All must agree on the boundary case.
F16. Empty memory, KECCAK256 0..0 (len=0) — hash is KECCAK_EMPTY. Covered by F1; listed separately to verify no spurious memory allocation occurs.
F17. Gas exactly 30 (just base) with len=0, offset=0 — passes, returns KECCAK_EMPTY.
F18. Gas exactly 29 with len=0 — OOG on base charge. All six should halt with exactly the same (zero) gas remaining.
F19. 7702-delegation frame with KECCAK256 — opcode behavior unchanged; executing address is irrelevant (no state touched).
F20. Post-MCOPY hash — MCOPY writes to memory, then KECCAK256 reads it. Exercises that MCOPY's memory expansion was properly journaled and visible.
F21. KECCAK256 after RETURNDATACOPY — ensures return-data copy writes are visible.
F22. Preimage exactly matching a well-known hash (e.g., `keccak256(abi.encode(0))`) — cross-check against Solidity reference values.
F23. `len = 1, offset = 0` with memory containing `0x80` at position 0 — should produce `keccak256([0x80])` = `2ed0c18...`. Tests byte-exact hashing.

Priority vectors for cross-client differential fuzzing: **F4** (len=0 vs huge offset), **F5/F6** (overflow paths), **F15** (boundary case), **F14** (underflow + base-gas-charge ordering).

## Historical notes

- EIP-1052 (Byzantium): added EXTCODEHASH. Did not change KECCAK256 gas.
- EIP-2565 (Berlin): reduced MODEXP precompile gas. No KECCAK256 change.
- EIP-7907 (Prague candidate, not yet active): no KECCAK256 change proposed.
- Keccak-256 is NOT the same as SHA3-256; it uses the original Keccak padding (0x01) rather than NIST SHA-3 padding (0x06). This was fixed at contract-call time; all six clients use the Keccak-variant hasher.

## Conclusion

KECCAK256 is a narrow, uniform surface. All six clients agree on the gas constants (30 base, 6/word), the ceiling-word arithmetic, the `len == 0` memory fast-path, the hasher output, and the big-endian 32-byte push. Two minor structural differences (nethermind splitting word/memory into two gas charges; revm short-circuiting `len == 0` to `KECCAK_EMPTY` without hashing) are observationally equivalent to the canonical behavior. No new divergence identified. Priority is low for re-fuzzing beyond the existing EF state-test suite.
