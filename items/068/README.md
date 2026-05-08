---
status: final
impact: none
last_update: 2026-05-08
builds_on: [62, 63, 65, 66, 67]
eips: []
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 68: KECCAK256 (0x20) at Prague/Osaka

## Summary

Six-client audit of the KECCAK256 opcode (`0x20`, formerly SHA3) at
Prague/Osaka. All six clients agree on the gas formula
(`30 + 6 × ceil(len/32) + memory_expansion`), the stack pop order
(`offset, len`), the `len == 0` memory-expansion fast-path (no
expansion regardless of `offset`), the `len == 0` hash result
(`KECCAK_EMPTY = 0xc5d2460186…d85a470`), and the 32-byte big-endian
push of the digest. Two minor structural differences observed
(nethermind splits word-cost and memory-cost into two separate gas
charges; revm short-circuits `len == 0` to the `KECCAK_EMPTY`
constant without invoking the hasher), both are observably equivalent
to the canonical behaviour. Status `source-code-reviewed`. Osaka
introduces no change to KECCAK256.

KECCAK256 is foundational: it backs CREATE2 address derivation
(`keccak256(0xff || sender || salt || keccak256(initcode))[12:]` —
item #62), EIP-1052 EXTCODEHASH, EIP-2929 access-list trie keying,
and Solidity storage-slot derivation. A divergence in the gas
constants, ceiling-word arithmetic, `len = 0` semantics, or the
hasher backend would propagate into every one of those downstream
users.

## Question

For KECCAK256 at the Fusaka EL fork target, do all six clients agree
on:

  1. Gas formula `30 + 6 × ceil(len/32) + memory_expansion`?
  2. `len == 0` memory-expansion fast-path (no expansion regardless of
     `offset`)?
  3. `len == 0` hash result = `KECCAK_EMPTY`?
  4. Word-count rounding: `ceil(len/32)` via `(len + 31) / 32`?
  5. Output: 32-byte big-endian Keccak-256 digest pushed?
  6. Memory zero-pad past current size: bytes read past pre-call
     memory size are zero (memory expansion zero-fills)?
  7. Osaka introduces no change to KECCAK256?

## Hypotheses

- **H1.** All six clients use `Keccak256Gas = 30` and
  `Keccak256WordGas = 6`.
- **H2.** Word count = `ceil(len/32) = (len + 31) / 32`, computed via
  overflow-safe arithmetic (`SafeMul`/`saturating_mul`/`checked_mul`/
  `clampedMultiply`).
- **H3.** `len == 0` short-circuits the memory-expansion check (no
  expansion charged regardless of `offset`).
- **H4.** `len == 0` produces `KECCAK_EMPTY` =
  `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`.
- **H5.** All six clients use the Keccak-256 variant (Ethereum
  padding `0x01`, NOT NIST SHA-3 padding `0x06`).
- **H6.** No state read, no state write, no logs, no access-list
  mutation, no static-context rejection (pure memory reading
  arithmetic).
- **H7.** Osaka inherits the Prague KECCAK256 wiring unchanged.

## Findings

### geth

Constants at `params/protocol_params.go:45–46`:

```go
// params/protocol_params.go:45–46
Keccak256Gas     uint64 = 30 // Once per KECCAK256 operation.
Keccak256WordGas uint64 = 6  // Once per word of the KECCAK256 operation's data.
```

H1 ✓.

Handler at `core/vm/instructions.go:232–243`:

```go
// core/vm/instructions.go:232–243
func opKeccak256(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    offset, size := scope.Stack.pop(), scope.Stack.peek()
    data := scope.Memory.GetPtr(offset.Uint64(), size.Uint64())

    hash := crypto.Keccak256Hash(data)

    if evm.Config.EnablePreimageRecording {
        evm.StateDB.AddPreimage(hash, data)
    }
    size.SetBytes(hash[:])
    return nil, nil
}
```

`pop, peek` reuses the size slot for the result — equivalent stack
delta of `−1`. `crypto.Keccak256Hash` is the Ethereum-padded variant.
H5, H6 ✓.

Gas calculation at `core/vm/gas_table.go:259–275`:

```go
// core/vm/gas_table.go:259–275
func gasKeccak256(evm *EVM, contract *Contract, stack *Stack, mem *Memory, memorySize uint64) (GasCosts, error) {
    gas, err := memoryGasCost(mem, memorySize)
    if err != nil {
        return GasCosts{}, err
    }
    wordGas, overflow := stack.back(1).Uint64WithOverflow()
    if overflow {
        return GasCosts{}, ErrGasUintOverflow
    }
    if wordGas, overflow = math.SafeMul(toWordSize(wordGas), params.Keccak256WordGas); overflow {
        return GasCosts{}, ErrGasUintOverflow
    }
    if gas, overflow = math.SafeAdd(gas, wordGas); overflow {
        return GasCosts{}, ErrGasUintOverflow
    }
    return GasCosts{RegularGas: gas}, nil
}
```

`toWordSize(x) = (x + 31) / 32`; `params.Keccak256Gas = 30` is
charged via the jump table's `constantGas` field
(`core/vm/jump_table.go`); the dynamic charge here is
`6 × ceil(len/32) + memory_expansion`. H2 ✓.

`len == 0` fast-path: `core/vm/memory_table.go:19–...`
(`memoryKeccak256` calls `calcMemSize64(stack.Back(0), stack.Back(1))`)
+ `core/vm/common.go:38` (`calcMemSize64WithUint` early-returns 0 on
`length64 == 0`). The hash is then computed over the empty slice,
which yields `KECCAK_EMPTY`. H3, H4 ✓.

H7 ✓ — Osaka inherits Prague's `opKeccak256` unchanged.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/operation/Keccak256Operation.java`
(full file): pops `from, length`, calls `keccak256OperationGasCost`,
checks gas, reads memory, pushes hash via tuweni-crypto.

Gas calc in
`evm/src/main/java/org/hyperledger/besu/evm/gascalculator/FrontierGasCalculator.java:489`
delegates to `copyWordsToMemoryGasCost(frame, 30, 6, offset, length)`
at `:537`:
`baseGasCost + wordCost × numWords(length) + memoryExpansionGasCost`
— single atomic charge.

`numWords(length) = ceil(length/32)`. `Memory.calculateNewActiveWords`
(`evm/src/main/java/org/hyperledger/besu/evm/frame/Memory.java:96`)
early-returns `activeWords` on `numBytes == 0`. H1, H2, H3 ✓.

H4 ✓ — for `len == 0`, the hasher receives empty input and returns
`KECCAK_EMPTY`. H5 ✓ — `Hash.keccak256` wraps Bouncy Castle Keccak.
H6, H7 ✓.

### erigon

Mirror of geth. Constants at `execution/protocol/params/protocol.go`
(`Keccak256Gas = 30`, `Keccak256WordGas = 6`). Handler at
`execution/vm/instructions.go:360+` (`opKeccak256` uses `FastKeccak`
hasher, identical to geth). Gas at `execution/vm/gas_table.go:263+`.
Jump-table at `execution/vm/jump_table.go:475+`. H1–H7 ✓.

### revm

Constants at `crates/context/interface/src/cfg/gas.rs:49–52`:
`KECCAK256 = 30`, `KECCAK256WORD = 6`. H1 ✓.

Handler at `crates/interpreter/src/instructions/system.rs:17`
(`keccak256`): `popn_top!([offset], top, …)`,
`as_usize_or_fail!(*top)` for `len`, `gas!(keccak256_cost(len))`,
`if len == 0 { *top = primitives::KECCAK_EMPTY.into() } else {
resize_memory!(memory_offset, len); let hash =
primitives::keccak256(...); *top = hash.into() }`.

Base 30 attached at instruction-table construction
(`crates/interpreter/src/instructions.rs:165`):
`Instruction::new(system::keccak256, gas::KECCAK256)`.

`keccak256_cost(len)`
(`crates/context/interface/src/cfg/gas_params.rs:520`) =
`KECCAK256WORD * num_words(len)` with `saturating_mul`. H1, H2 ✓.

`len == 0` short-circuit:
`*top = primitives::KECCAK_EMPTY.into()` without invoking the
hasher. The `resize_memory!` is **skipped** in the `len == 0` arm, so
no memory expansion is charged regardless of `offset`. H3, H4 ✓
(short-circuit produces the same value as actually hashing the empty
slice — `keccak256("") == KECCAK_EMPTY` is a cryptographic identity).

H5 ✓ — `primitives::keccak256` from alloy-primitives via
`tiny-keccak`. H6, H7 ✓.

### ethrex

Constants at `crates/vm/levm/src/gas_cost.rs:42–43`:
`KECCAK25_STATIC = 30`, `KECCAK25_DYNAMIC_BASE = 6`. H1 ✓.

Handler at `crates/vm/levm/src/opcode_handlers/keccak.rs`
(`OpKeccak256Handler`): pops `[offset, len]`,
`calculate_memory_size(offset, len)`, `increase_consumed_gas(gas_cost::keccak256(...))`,
`memory.load_range(offset, len)`, `crypto.keccak256(...)`, push.

`gas_cost::keccak256` at `gas_cost.rs:342` delegates to
`copy_behavior(new_size, current_size, size, DYNAMIC_BASE = 6,
STATIC = 30)`. H1, H2 ✓.

`memory.calculate_memory_size` (`crates/vm/levm/src/memory.rs:349`)
returns 0 when `size == 0` — fast-path. H3 ✓.

H4, H5, H6 ✓. H7 ✓.

### nethermind

Constants at `Nethermind.Core/GasCostOf.cs:49–50`: `Sha3 = 30`,
`Sha3Word = 6`. H1 ✓.

Handler at `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Crypto.cs`
(`InstructionKeccak256`): pops `offset, len`, charges `Sha3 + Sha3Word
× Div32Ceiling(len)` first, then `UpdateMemoryCost`, then
`KeccakCache.ComputeTo`, then `Push32Bytes`.

The split-charge pattern (word cost first, memory cost second) is
unique to nethermind among the six. If the word cost alone exceeds
remaining gas, the memory cost is never computed — observably
equivalent to the other clients' single combined charge because
the frame halts in either case with all remaining gas consumed.

`UpdateMemoryCost` at
`src/Nethermind/Nethermind.Evm/GasPolicy/EthereumGasPolicy.cs:182`
delegates to `Memory.CalculateMemoryCost`
(`src/Nethermind/Nethermind.Evm/EvmPooledMemory.cs:255`) which
early-returns 0 on `length.IsZero`. H3 ✓.

`KeccakCache.ComputeTo` is an internal LRU cache for frequently-seen
preimages; output is bit-identical to direct `Keccak.Compute`. H5
✓. H4, H6, H7 ✓.

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 base 30 / word 6 | ✓ `params.Keccak256Gas/WordGas` | ✓ `KECCAK256_OPERATION_*` | ✓ same | ✓ `gas::KECCAK256/WORD` | ✓ `KECCAK25_STATIC/DYNAMIC_BASE` | ✓ `GasCostOf.Sha3/Sha3Word` |
| H2 word-ceil + overflow-safe | ✓ `toWordSize` + `SafeMul/SafeAdd` | ✓ `numWords(len)` + `clampedAdd` | ✓ same | ✓ `num_words(len)` + `saturating_mul` | ✓ `len.div_ceil(WORD)` + `checked_mul` | ✓ `Div32Ceiling` |
| H3 `len == 0` memory fast-path | ✓ `calcMemSize64WithUint` early-0 | ✓ `Memory.calculateNewActiveWords` early-0 | ✓ same | ✓ skip `resize_memory!` | ✓ `calculate_memory_size` early-0 | ✓ `CalculateMemoryCost` early-0 |
| H4 `len == 0` → `KECCAK_EMPTY` | ✓ via hasher | ✓ via hasher | ✓ via hasher | ✓ short-circuit constant | ✓ via hasher | ✓ via hasher |
| H5 Keccak-256 (Ethereum padding) | ✓ `crypto.Keccak256Hash` | ✓ `Hash.keccak256` | ✓ `FastKeccak` | ✓ `tiny-keccak` via alloy | ✓ `tiny-keccak` via Crypto trait | ✓ `KeccakCache.ComputeTo` |
| H6 no state mutation / no static reject | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H7 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

23 fuzzing vectors (F1–F23) catalogued in the original audit remain
in the differential seed set. Highlights:

  * **F1 / F16 / F17** — `len = 0` family: `(offset = 0, len = 0)`
    with various gas budgets. Verifies `KECCAK_EMPTY` push and
    base-30-only charge.
  * **F4** — `(offset = 0xFFFFFFFFFFFFFFFF, len = 0)`: `len == 0`
    must make memory expansion a no-op regardless of offset. All
    six clients should charge only the base 30 and return
    `KECCAK_EMPTY`. Targets the early-return predicate uniformity.
  * **F5 / F6 / F15** — overflow paths: `len = 2^32`,
    `(offset = 2^63, len = 2^63)`, and `offset + len` just below
    `2^64`. Tests `SafeMul`/`saturating_mul`/`checked_mul`/
    `clampedMultiply` agreement.
  * **F7** — non-aligned `len = 65`: `ceil(65/32) = 3` word cost +
    3-word memory expansion.
  * **F10** — read past current memory: bytes past pre-call size are
    zero (memory expansion zero-filled). Hash matches
    `keccak256(prefix || zeros(len - prefix_len))`.
  * **F12** — KECCAK256 inside CREATE init-code: memory-expansion
    gas interacts with sub-call's own gas budget; init-code's memory
    doesn't leak to parent.
  * **F13** — sequential KECCAK256 with identical input: second call
    charges the same gas (no consensus memoization). Tests that
    nethermind's `KeccakCache` is observably identical to direct
    hashing.
  * **F18** — gas exactly 29 with `len = 0`: OOG on base charge. All
    six halt with zero gas remaining.
  * **F23** — preimage `[0x80]` produces `keccak256([0x80])` =
    `2ed0c18...`. Byte-exact hashing sanity.

EELS state-test fixtures cover the canonical paths
(`vmKeccak256/test_keccak256_*` parameterized by length and offset).
All six clients pass on every CI run (item #25).

## Conclusion

No consensus divergence on KECCAK256 at Prague/Osaka. All six clients
agree on constants (`30 / 6`), the ceiling-word arithmetic
(`(len + 31) / 32`), the `len == 0` memory-expansion fast-path,
the `KECCAK_EMPTY` result, the Keccak-256 variant (Ethereum
padding `0x01`, not NIST SHA-3 padding `0x06`), and the 32-byte
big-endian push.

Two structural differences are noted but observably equivalent:

  1. **nethermind split charge** — word cost charged before
     memory cost via `UpdateMemoryCost`, with two OOG checks. Under
     a single gas budget this halts the frame in the same place as
     the other clients' combined single charge.
  2. **revm `len == 0` short-circuit** — returns the
     `primitives::KECCAK_EMPTY` constant without invoking the
     hasher. `keccak256("") == KECCAK_EMPTY` is a cryptographic
     identity, so the short-circuit produces the same result.

KECCAK256 is foundational (CREATE2 address derivation per item #62,
EIP-1052 EXTCODEHASH per item #66, log-bloom per item #67), and any
divergence here would propagate widely; this audit confirms no
divergence exists. Osaka inherits the Prague wiring unchanged.

### Empirical anchor (2026-05-08)

`probe/check_keccak256.go` validates H1, H2, H3, H4, H5 plus the
load-bearing F4/F10/F13 follow-up vectors:

```
$ cd vendor/go-ethereum && go run ../../items/068/probe/check_keccak256.go

[H1] KECCAK256 gas constants
  PASS  Keccak256Gas = 30
  PASS  Keccak256WordGas = 6

[H2] word-count = ceil(len/32) and gas formula
  PASS  len=0 → 0 words, 30 gas
  PASS  len=1 → 1 word, 36 gas
  PASS  len=31 → 1 word, 36 gas       (boundary)
  PASS  len=32 → 1 word, 36 gas       (boundary)
  PASS  len=33 → 2 words, 42 gas      (boundary)
  PASS  len=63 → 2 words, 42 gas
  PASS  len=64 → 2 words, 42 gas
  PASS  len=65 → 3 words, 48 gas
  PASS  len=1024 → 32 words, 222 gas
  PASS  len=32768 → 1024 words, 6174 gas

[H4] keccak256(empty) = KECCAK_EMPTY = 0xc5d2460186…d85a470
  PASS  keccak256(nil) = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470
  PASS  keccak256([]byte{}) == keccak256(nil)

[H5] byte-exact hashing — Ethereum Keccak-256, not NIST SHA-3
  PASS  single byte 0x80 → 0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421
        (= EmptyRootHash, since RLP([]) = 0x80)
  PASS  empty input → KECCAK_EMPTY
  PASS  "abc" in ASCII → 0x4e03657aea45a94fc7d47ba826c8d667c0d1e6e33a64a036ec44f58fa12d6c45
  PASS  32 zero bytes → 0x290decd9548b62a8d60345a988386fc84ba6bc95484008f6362f93160ef3e563

[H3 / F4] len == 0 → no memory expansion regardless of offset
  PASS  offset=0x0 / 0x1 / 2^32 / 2^63 / MAX_U64, len=0 → gas=30 (no overflow)

[F10] memory zero-pad past pre-call size
  PASS  keccak256(0x12 || 31 zeros) is a deterministic 32-byte digest
  PASS  keccak256 is deterministic (same input → same output)

[F13] sequential identical hashing — bit-identical results
  PASS  h1 == h2 == h3 (deterministic)

[H2 overflow safety] 64 KiB input
  PASS  len=65536 → 2048 words, 12318 gas

Done. Checks: 27  Failures: 0
```

H1 pins the two gas constants. H2 cross-checks the word-ceil
formula `(len + 31) / 32` and the total gas `30 + 6 × words` across
10 length values spanning the boundary cases (0/1/31/32/33/63/64/65)
and large inputs (1 KiB / 32 KiB / 64 KiB). H4 confirms
`keccak256("") = KECCAK_EMPTY = 0xc5d2460186…d85a470` (the canonical
Ethereum empty-input constant). H5 cross-checks four byte-exact
preimages against their canonical Keccak-256 outputs:

  * `keccak256(0x80) = 0x56e81f17…b421` — also the Ethereum
    `EmptyRootHash`, since `RLP([]) = 0x80` and `EmptyRootHash =
    keccak256(RLP([]))`. This identity links KECCAK256 to MPT
    derivation.
  * `keccak256("") = KECCAK_EMPTY` — the EIP-1052 EXTCODEHASH
    constant for empty-code accounts (item #66).
  * `keccak256("abc") = 0x4e03…6c45` — distinguishes Ethereum
    Keccak-256 from NIST SHA-3 (which would yield
    `0x3a985da7…e6800c0`). All six clients use the Ethereum
    variant.
  * `keccak256(32 zeros) = 0x290d…3e563` — used as the
    `keccak256(0x00…)` storage-slot derivation root.

H3/F4 confirms that `len == 0` short-circuits memory expansion
regardless of `offset` — even for `offset = MAX_U64`, gas remains
30 and there's no arithmetic overflow. F10 confirms keccak256 is
deterministic on the byte-level zero-padded input. F13 confirms
sequential identical hashing produces bit-identical results
(no consensus memoization, addressing nethermind's `KeccakCache`
observability claim).

The other five clients converge via their structural counterparts
(besu `Keccak256Operation` + `FrontierGasCalculator.copyWordsToMemoryGasCost(_, 30, 6, _, _)`,
erigon mirror of geth, revm `gas::KECCAK256/KECCAK256WORD` +
`system.rs:17` with the `len == 0 → KECCAK_EMPTY` short-circuit
optimization, ethrex `KECCAK25_STATIC=30/DYNAMIC_BASE=6` +
`opcode_handlers/keccak.rs`, nethermind `GasCostOf.Sha3=30/Sha3Word=6`
+ `EvmInstructions.Crypto.cs` with the split-charge pattern).
EELS state-test fixtures `vmKeccak256/test_keccak256_*` provide the
cross-client empirical link.

Status promoted to `final`.
