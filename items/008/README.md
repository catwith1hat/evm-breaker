---
status: final
impact: none
last_update: 2026-05-07
builds_on: [129, 130, 131, 132]
eips: [EIP-2537, EIP-7951]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 8: Precompile input length handling

## Summary

The fixed-length BLS12-381 precompiles (G1_ADD, G2_ADD,
MAP_FP_TO_G1, MAP_FP2_TO_G2) and the secp256r1 P256VERIFY
precompile (EIP-7951) require **exact** input lengths per spec:
256 bytes for G1_ADD, 512 for G2_ADD, 64 for MAP_FP_TO_G1, 128
for MAP_FP2_TO_G2, and 160 for P256VERIFY. The MSM and
PAIRING_CHECK precompiles require multiple-of-pair-size with
non-empty input (`k ≥ 1`). A divergence on any length predicate
(undersized → fail vs accept; oversized → fail vs silently
truncate) would cause a precompile call to succeed on one
client and fail on another.

All six audited clients (Fusaka checkouts) implement strict
exact-length checking. Five clients use a direct comparison;
besu uses an indirect mechanism (a `+1`-byte memory cap that
forwards exactly one extra byte to the gnark JNI shim, which
then rejects strictly with "invalid input length"). The besu
test vectors at `g1_add.csv` confirm both undersized (255 byte)
and oversized (257 byte) inputs are rejected. Hypothesis
disconfirmed.

## Question

Per EIP-2537 and EIP-7951, the Prague-active precompiles have
the following input-length contracts:

| Precompile | Address | Required input |
|---|---|---|
| BLS12_G1ADD       | 0x0b | exactly 256 bytes |
| BLS12_G1MSM       | 0x0c | non-zero multiple of 160 |
| BLS12_G2ADD       | 0x0d | exactly 512 bytes |
| BLS12_G2MSM       | 0x0e | non-zero multiple of 288 |
| BLS12_PAIRING     | 0x0f | non-zero multiple of 384 |
| BLS12_MAP_FP_TO_G1  | 0x10 | exactly 64 bytes |
| BLS12_MAP_FP2_TO_G2 | 0x11 | exactly 128 bytes |
| P256VERIFY (EIP-7951) | 0x100 | exactly 160 bytes |

Implementations could differ on:

- **Undersized** input (length less than required): all clients
  must reject (the precompile cannot decode incomplete points).
- **Oversized** input (length greater than required): clients
  could either reject (strict) or silently truncate (lenient).
  A divergence here would split state on any block where a
  contract calls a precompile with extra trailing bytes.
- **Wrong-multiple** input for variable-length precompiles
  (e.g., 161 bytes to G1_MSM): all clients must reject.

The research question covers (a) strict exact-length checking
on fixed-length precompiles, (b) modular checking for
variable-length precompiles, and (c) the negative case
(neither lenient nor over-strict).

Consensus relevance: a divergence in oversize handling would
allow an attacker to deploy a contract that uses
`staticcall(precompile, ptr, n)` with `n > required`. On a
divergent client the call would succeed (or fail) where
others would fail (or succeed) — splitting the chain on every
block executing such a contract. Reachability mainnet-everyone.

## Hypotheses

- **H1.** All six reject undersized input for fixed-length
  BLS12-381 / P256VERIFY precompiles.
- **H2.** All six reject oversized input for the same
  precompiles.
- **H3.** All six reject non-multiple input for variable-length
  precompiles (MSM, PAIRING).
- **H4.** All six reject empty input (`k = 0`) for variable-
  length precompiles.

## Findings

### geth

`core/vm/contracts.go:938-940` (G1_ADD example):

```go
if len(input) != 256 {
    return nil, errBLS12381InvalidInputLength
}
```

The same `len(input) != N` check appears at lines 994 (G1_MSM
empty/non-multiple), 1042 (G2_ADD `!= 512`), 1099 (G2_MSM),
1152 (PAIRING_CHECK), 1303 (MAP_FP_TO_G1 `!= 64`), and 1336
(MAP_FP2_TO_G2 `!= 128`). P256VERIFY at line 1440-1444:

```go
const p256VerifyInputLength = 160
if len(input) != p256VerifyInputLength {
    // Input length is invalid
    return nil, nil
}
```

Direct exact-equality check across the board. ✓ H1, H2, H3, H4.

### besu

`evm/.../precompile/AbstractBLS12PrecompiledContract.java:87-91`:

```java
AbstractBLS12PrecompiledContract(final String name, final byte operationId, final int inputLen) {
    this.name = name;
    this.operationId = operationId;
    this.inputLimit = inputLen + 1;       // memory cap, NOT a strict length check
}
```

Note the `+ 1`: the cap is one byte beyond the canonical input
length. The actual call to the gnark JNI at lines 159-168:

```java
final int inputSize = Math.min(inputLimit, input.size());
final int errorNo =
    LibGnarkEIP2537.eip2537_perform_operation(
        operationId,
        input.slice(0, inputSize).toArrayUnsafe(),
        inputSize,
        result, o_len, error, err_len);
```

The mechanism is subtle but correct:

| `input.size()` | `inputSize` (`= min(inputLen + 1, …)`) | gnark sees |
|---|---|---|
| `inputLen − k` (undersized) | `inputLen − k`            | wrong size → rejects |
| `inputLen` (exact)          | `inputLen`                | correct → accepts |
| `inputLen + k` (oversized)  | `inputLen + 1` (capped)   | wrong size → rejects |

The `+ 1` cap means *any* oversized input is forwarded as
exactly `inputLen + 1` bytes to the gnark library, which then
rejects with "invalid input length for G1 addition" (or
equivalent). The truncation isn't a *silent* acceptance — it's
a memory-bounding optimization that still preserves strict
length semantics by always presenting gnark with a
length-mismatched buffer.

Test confirmation at
`evm/src/test/resources/.../precompile/g1_add.csv`:

```
input_hexlen=510 (=255 bytes)  → revertReason "invalid input parameters, invalid input length for G1 addition"
input_hexlen=512 (=256 bytes)  → success
input_hexlen=514 (=257 bytes)  → revertReason "invalid input parameters, invalid input length for G1 addition"
```

Both 255-byte and 257-byte inputs are rejected — strict
exact-equality. ✓ H1, H2.

For variable-length precompiles (MSM, PAIRING), the
constructor uses
`Integer.MAX_VALUE / PARAMETER_LENGTH * PARAMETER_LENGTH` as
the inputLimit (rounded down to a multiple), and the gnark JNI
validates `inputSize % PARAMETER_LENGTH == 0` and `inputSize >
0` internally. ✓ H3, H4.

### erigon

Mirrors geth's pattern. From `execution/vm/contracts.go`:

- Line 910: `if len(input) != 256 { return nil, errBLS12381InvalidInputLength }` (G1_ADD).
- Line 962: `if len(input) == 0 || len(input)%160 != 0 { return nil, errBLS12381InvalidInputLength }` (G1_MSM).
- Line 1013: `len(input) != 512` (G2_ADD).
- Line 1271: `len(input) != 64` (MAP_FP_TO_G1).
- Line 1304: `len(input) != 128` (MAP_FP2_TO_G2).
- Line 1365: `if len(input) != p256VerifyInputLength { return nil, nil }` (P256VERIFY, where `p256VerifyInputLength = 160`).

Same exact-equality pattern as geth. ✓ H1, H2, H3, H4.

### revm

`crates/precompile/src/bls12_381_const.rs:141-167` defines the
length constants:

```rust
/// G1_ADD_INPUT_LENGTH specifies the number of bytes that the input to G1ADD
pub const G1_ADD_INPUT_LENGTH: usize = 2 * PADDED_G1_LENGTH;       // 2 * 128 = 256
// …
pub const G2_ADD_INPUT_LENGTH: usize = 2 * PADDED_G2_LENGTH;       // 2 * 256 = 512
// PADDED_FP_LENGTH = 64, PADDED_FP2_LENGTH = 128 used by MAP_FP / MAP_FP2.
```

Each precompile entry point validates strictly. From
`crates/precompile/src/bls12_381/g1_add.rs:21-27`:

```rust
pub fn g1_add(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    if G1_ADD_BASE_GAS_FEE > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }

    if input.len() != G1_ADD_INPUT_LENGTH {
        return Err(PrecompileHalt::Bls12381G1AddInputLength);
    }
    // …
}
```

`map_fp_to_g1`, `map_fp2_to_g2`, `g2_add`, etc. each carry a
matching `input.len() != …_INPUT_LENGTH` guard. PAIRING_CHECK
at `crates/precompile/src/bls12_381/pairing.rs:40` checks
`input_len == 0 || !input_len.is_multiple_of(PAIRING_INPUT_LENGTH)`.
✓ H1, H2, H3, H4.

### ethrex

Length constants at
`crates/vm/levm/src/precompiles.rs:35-36`:

```rust
const BLS12_381_FP2_VALID_INPUT_LENGTH: usize = 128;
const BLS12_381_FP_VALID_INPUT_LENGTH: usize = 64;
```

Strict equality checks at line 1409 (`bls12_map_fp_to_g1`) and
line 1441 (`bls12_map_fp2_to_g2`):

```rust
if calldata.len() != BLS12_381_FP_VALID_INPUT_LENGTH {
    return Err(PrecompileError::ParsingInputError.into());
}
// …
if calldata.len() != BLS12_381_FP2_VALID_INPUT_LENGTH {
    return Err(PrecompileError::ParsingInputError.into());
}
```

Other precompiles have specific length predicates: P256VERIFY
at line 1001 (`if calldata.len() != 160`); KZG point
evaluation at line 869 (`!= 213`); MODEXP-related at line 929
(`!= 192`); G1_ADD/G2_ADD use `split_first_chunk::<128>` /
`<256>` which fails on insufficient bytes and the trailing-bytes
check `if !calldata.is_empty()`. PAIRING_CHECK and MSM
precompiles (covered in items #129, #130, #131) check
`is_empty() || !is_multiple_of(...)` at the entry. ✓ H1, H2,
H3, H4.

### nethermind

Per-precompile `ValidateInputLength` static helpers — one per
precompile class. Examples:

- `Bls12381G1AddPrecompile.cs:29`:
  `inputData.Length == 2 * Eip2537.LenG1`.
- `Bls12381G2AddPrecompile.cs:29`:
  `inputData.Length == 2 * Eip2537.LenG2`.
- `Bls12381Fp2ToG2Precompile.cs:29`:
  `inputData.Length == 2 * Eip2537.LenFp`.
- `Bls12381G1MsmPrecompile.cs:35`: `Length > 0 && Length % …`
  (multiple-of-pair-size).
- `Bls12381PairingCheckPrecompile.cs:31`:
  `Length != 0 && Length % PairSize == 0`.
- `SecP256r1Precompile.cs:29` (P256VERIFY):
  `inputData.Length == 160 ? inputData : ReadOnlyMemory<byte>.Empty;`
  — wrong length yields empty input → call returns empty (failure).

Each `Run` method's first action is to call `ValidateInputLength`
and short-circuit with `Errors.InvalidInputLength` (or
equivalent) on mismatch. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Strict undersize reject | Strict oversize reject | Mechanism |
|---|---|---|---|
| geth       | ✓ `len(input) != N`                          | ✓ same predicate                            | direct equality at each precompile entry |
| besu       | ✓ via JNI gnark (`inputSize < required`)     | ✓ via JNI gnark (`+1`-byte cap forwards `inputLen+1` for any oversize → gnark rejects) | indirect: Java-side `min(inputLen+1, size)` cap + JNI strict validation |
| erigon     | ✓ `len(input) != N`                          | ✓ same predicate                            | geth-shaped per-precompile guard |
| revm       | ✓ `input.len() != …_INPUT_LENGTH`            | ✓ same predicate                            | direct equality with named constants |
| ethrex     | ✓ `calldata.len() != …_VALID_INPUT_LENGTH`   | ✓ same predicate                            | direct equality + `split_first_chunk` for chunk-based decoders |
| nethermind | ✓ per-precompile `ValidateInputLength` static helper (`Length == required`) | ✓ same                                  | per-class static helper invoked at `Run` entry |

Variable-length precompiles (MSM, PAIRING_CHECK):

| Client | Empty-input reject | Non-multiple reject |
|---|---|---|
| geth       | `len(input) == 0`    | `len(input) % 160 != 0` (G1MSM) etc. |
| besu       | via JNI gnark         | via JNI gnark |
| erigon     | `len(input) == 0`    | `len(input) % 160 != 0` |
| revm       | `input_len == 0`     | `!is_multiple_of(PAIRING_INPUT_LENGTH)` |
| ethrex     | `calldata.is_empty()`| `!is_multiple_of(...)` |
| nethermind | `Length != 0`        | `Length % PairSize == 0` |

All six implement strict length predicates uniformly.

### Note on besu's `+1` mechanism

The constructor at `AbstractBLS12PrecompiledContract.java:87-91`
sets `inputLimit = inputLen + 1`. This is a deliberate
design — the +1 ensures that the JNI shim sees a length
mismatch for any oversized input without having to forward an
unbounded byte buffer (memory-bounding for adversarial
inputs). Since the gnark JNI shim validates the length
strictly internally, the result is identical to a direct
`size != required` check at the Java level.

The besu test fixture at
`evm/src/test/resources/.../precompile/g1_add.csv` lists test
vectors at exactly the boundary lengths (255 / 256 / 257
bytes); the test framework
`BLS12G1AddPrecompiledContractTest:65-80` verifies that
255-byte and 257-byte inputs both produce a revert with
message containing `"invalid input length for G1 addition"`,
and 256-byte canonical inputs succeed. This empirically
confirms strict length-equality for the BLS12 family in besu.

### Cross-cuts

- **Item #129 (G1_ADD/G2_ADD)**: closed without divergence;
  this audit confirms the input-length predicates that
  underpin those audits' admission gate.
- **Item #130 (PAIRING_CHECK)**: closed without divergence;
  the variable-length predicate `Length != 0 && Length %
  PairSize == 0` is uniform across all six.
- **Item #131 (MAP_FP_TO_G1 / MAP_FP2_TO_G2)**: closed without
  divergence (with ethrex's documented zero-Fp2 workaround);
  the 64-byte / 128-byte exact-length predicates are uniform.
- **Item #132 (MSM gas discount table)**: closed without
  divergence; the multiple-of-pair-size predicate is uniform.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(canonical 256-byte G1_ADD input)*. All six accept.
- **F1.2** *(canonical 160-byte P256VERIFY input)*. All six
  accept (subject to signature validity).

### F2 — Adversarial probes

- **F2.1** *(priority — 255-byte G1_ADD input)*.
  - **Pre-state:** None.
  - **Trigger:** Call BLS12_G1ADD with 255 bytes of calldata.
  - **Per-client expected outcome:** All six return failure
    (geth: `errBLS12381InvalidInputLength`; besu:
    `setRevertReason("invalid input length for G1 addition")`;
    erigon: same as geth; revm:
    `Bls12381G1AddInputLength`; ethrex:
    `ParsingInputError`; nethermind:
    `InvalidInputLength`).
  - **Divergence claim:** none expected.

- **F2.2** *(priority — 257-byte G1_ADD input)*. Same outcome
  as F2.1 — all six reject. besu's `+1` cap mechanism is the
  one tested most directly here: the gnark JNI sees 257 bytes
  (the cap) and rejects with the strict-length error.

- **F2.3** *(empty-input PAIRING_CHECK)*. All six reject
  (`k = 0`). Cross-cut with item #130's audit (closed without
  divergence).

- **F2.4** *(non-multiple-of-160 input to G1_MSM, e.g. 161
  bytes)*. All six reject.

- **F2.5** *(159-byte and 161-byte P256VERIFY input)*. All six
  reject (return empty / failure).

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients
implement strict exact-length checking for the fixed-length
BLS12-381 and P256VERIFY precompiles, and strict
non-empty-multiple checking for the variable-length BLS12-381
precompiles (MSM, PAIRING_CHECK).

Five clients (geth, erigon, revm, ethrex, nethermind) use
direct length comparisons at the Java-equivalent layer; besu
uses an indirect mechanism — a `+1`-byte memory cap that
forwards exactly one extra byte to the gnark JNI shim, which
then rejects strictly with "invalid input length". The besu
test fixture at `g1_add.csv` empirically confirms that both
255-byte and 257-byte inputs are rejected.

No code changes warranted. F2.1 / F2.2 (255-byte and 257-byte
G1_ADD probes) are the most direct verification targets;
besu's `+1` mechanism is exercised most cleanly by the
oversize case (F2.2). F2.3 / F2.4 cover the variable-length
precompile predicates (cross-cuts with items #129, #130, #131,
#132 — already closed).

This audit is the focused record of input-length validation
across all BLS12-381 / P256VERIFY precompiles. The broader
cross-client audits of the individual operations live in
items #129 (G1/G2 ADD), #130 (PAIRING_CHECK), #131 (MAP_FP /
MAP_FP2), and #132 (MSM gas discount table). Together they
verify the full Prague-active precompile surface is uniform
across all six clients.

Code citations re-verified against current Fusaka checkouts on
2026-05-07: geth `core/vm/contracts.go:938-939` (G1_ADD strict
equality), besu
`AbstractBLS12PrecompiledContract.java:90` (`inputLimit = inputLen
+ 1`), erigon `execution/vm/contracts.go:910` (G1_ADD), revm
`bls12_381/g1_add.rs:25` + `bls12_381_const.rs:141-145`, ethrex
`crates/vm/levm/src/precompiles.rs:35-36,1409,1441`, nethermind
`Bls12381G1AddPrecompile.cs:29` (`ValidateInputLength`). besu test
fixture at `evm/src/test/resources/.../precompile/g1_add.csv`
still present with the 255/256/257-byte boundary cases. No
regressions; status promoted to `final`.
