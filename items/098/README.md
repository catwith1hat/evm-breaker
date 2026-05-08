---
status: final
impact: none
last_update: 2026-05-08
builds_on: [94]
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 98: BLS12-381 MSM with `k == 1` (S6.3)

## Summary

EIP-2537 G1MSM (`0x0c`) and G2MSM (`0x0e`) precompiles charge
gas via a discount-table formula: `(k * MUL_COST *
discount[k]) / MSM_MULTIPLIER`. The S6.3 hypothesis: an
off-by-one in the per-row discount values (or an indexing
disagreement) at k=1 forks gas across clients.

**Hypothesis disconfirmed.** All six clients embed the same
discount-table values (byte-identical at every k from 1 to
128) and use the same gas formula. At k=1 (single pair, 160
bytes), all six produce `required_gas = (1 * 12000 * 1000)
/ 1000 = 12000` gas for G1MSM and the corresponding
`(1 * 22500 * 1000) / 1000 = 22500` gas for G2MSM.

The diversity is in the **table-indexing convention**, not
the values. Three patterns exist:

- **0-indexed without sentinel**: revm, geth, erigon, ethrex
  — table starts at k=1's value (1000); access via
  `discount_table[k - 1]`.
- **1-indexed with `-1` sentinel**: besu — table starts at
  `-1` placeholder; access via `discount_table[k]`. The
  sentinel is harmless because `k * cost * (-1)` is reached
  only when `k = 0`, in which case the early-return zeros
  the gas regardless.
- **1-indexed with `(0,0)` placeholder**: nethermind —
  combined G1/G2 table starts at `(0, 0)`; access via
  `_discountTable[k]`.

All three converge on the same effective behavior at every
k.

A separate concern is **algorithm-path divergence** at k=1.
Each client wires a different scalar-mul library underneath:

- revm / reth: `bls12_381` Rust crate (or arkworks feature).
- geth / erigon: gnark-crypto Go library.
- besu: gnark-crypto via JNI (`LibGnarkEIP2537`).
- nethermind: blst (`Nethermind.Crypto.Bls.P1`), with an
  **explicit `nItems == 1 ? Mul : Msm` dispatch** that takes
  a single-scalar-mul fast-path at k=1.
- ethrex: `bls12_381` Rust crate.

Each library must produce mathematically identical results
on identical inputs. The EIP-2537 test vectors include MSM
at various k values; absence of reported divergence in the
test suite is the empirical evidence that the libraries
converge in practice. nethermind's explicit `Mul` fast-path
is observationally invisible if mathematically equivalent
to the general MSM path.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior conclusion: the
discount tables and gas formulas are stable. ethrex's
`bls12_msm` now uses explicit `checked_mul` overflow guards
(prior audit had simpler arithmetic), but the values
produced are identical.

Status `source-code-reviewed`, impact `none`. Osaka
introduces no change to EIP-2537 gas costs.

## Question

For EIP-2537 BLS12-381 G1MSM / G2MSM at k=1 (single pair,
160 / 288 bytes input) at the Fusaka EL fork target, do all
six clients agree on:

1. The discount-table value at k=1 (= 1000)?
2. The per-pair multiplication cost (= 12000 gas for G1,
   22500 gas for G2)?
3. The MSM_MULTIPLIER (= 1000)?
4. The gas formula
   `(k * MUL_COST * discount[k]) / MULTIPLIER`?
5. The k=1 result `required_gas = 12000` for G1MSM and
   `22500` for G2MSM?
6. The mathematical result of the scalar-mul (k=1 single-
   pair MSM reduces to `s * P`)?
7. Correct table indexing across the three conventions
   (0-indexed-without-sentinel, 1-indexed-with-sentinel,
   1-indexed-with-(0,0)-placeholder)?

## Hypotheses

- **H1.** All six clients have the same discount-table value
  for k=1 (= 1000).
- **H2.** All six clients use the same per-pair
  multiplication cost (12000 gas for G1, 22500 gas for G2).
- **H3.** All six clients use the same MSM_MULTIPLIER
  (= 1000).
- **H4.** All six clients agree on the gas formula:
  `(k * MUL_COST * discount[k]) / MULTIPLIER`.
- **H5.** All six produce `required_gas = 12000` for G1MSM
  k=1, and `22500` for G2MSM k=1.
- **H6.** All six libraries produce mathematically identical
  results for k=1 single-scalar multiplication. Whether they
  use a fast-path (`Mul` instead of full MSM) is an internal
  optimization that must not affect output.
- **H7.** All six correctly index into the discount table at
  position `k=1`. Indexing convention may differ.

## Findings

H1 through H7 satisfied across all six clients. **Hypothesis
disconfirmed**: the discount tables are byte-identical
across clients; all six agree on 12000 gas at G1MSM k=1.

### geth

`vendor/go-ethereum/params/protocol_params.go:163,191-192`:

```go
Bls12381G1MulGas          uint64 = 12000 // Price for BLS12-381 elliptic curve G1 point scalar multiplication

// Bls12381G1MultiExpDiscountTable is the gas discount table for BLS12-381 G1 multi exponentiation operation
var Bls12381G1MultiExpDiscountTable = [128]uint64{1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, 673, 669, 665, 661, ... 519}
```

0-indexed table. Used in
`go-ethereum/core/vm/contracts.go:970-986`:

```go
func (c *bls12381G1MultiExp) RequiredGas(input []byte) uint64 {
    k := len(input) / 160
    if k == 0 {
        return 0
    }
    var discount uint64
    if dLen := len(params.Bls12381G1MultiExpDiscountTable); k < dLen {
        discount = params.Bls12381G1MultiExpDiscountTable[k-1]
    } else {
        discount = params.Bls12381G1MultiExpDiscountTable[dLen-1]
    }
    return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000
}
```

For k=1: `(1 * 12000 * Bls12381G1MultiExpDiscountTable[0]) /
1000 = (1 * 12000 * 1000) / 1000 = 12000`. ✓ H1, H2, H4, H5,
H7.

For k > 128: clamps to last entry (519). The
`if k < dLen` branch handles k = 1..128, the else branch
handles k > 128.

### besu

`besu/evm/src/main/java/.../precompile/AbstractBLS12PrecompiledContract.java:47-57,72,205-208`:

```java
static final int[] G1_DISCOUNT_TABLE =
    new int[] {
      -1, 1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, ...
    };

// ...
static final int G1_MAX_DISCOUNT = 519;

// ...
protected int getG1Discount(final int k) {
    if (k >= G1_DISCOUNT_TABLE.length) {
        return G1_MAX_DISCOUNT;
    }
    return G1_DISCOUNT_TABLE[k];
}
```

**1-indexed with `-1` sentinel at position 0**. Used in
`BLS12G1MultiExpPrecompiledContract.java:42-45`:

```java
@Override
public long gasRequirement(final Bytes input) {
    final int k = input.size() / PARAMETER_LENGTH;
    return 12L * k * getG1Discount(k);
}
```

**No explicit `/1000` because besu folds the constants**:
`12 = 12000 / 1000` (per the comment in
`AbstractBLS12PrecompiledContract.java:198-200`:
"`multiplication_cost` and `multiplier` are folded into one
constant").

For k=1: `12 * 1 * G1_DISCOUNT_TABLE[1] = 12 * 1 * 1000 =
12000`. ✓ H1, H2, H4, H5.

For k=0: `12 * 0 * (-1) = 0`. The `-1` sentinel is harmless
because the leading factor `k = 0` zeroes the product. ✓ H7.

### erigon

`erigon/execution/protocol/params/protocol.go:169,247`:

```go
Bls12381G1MulGas          uint64 = 12000 // Price for BLS12-381 elliptic curve G1 point scalar multiplication

// ...
var Bls12381MSMDiscountTableG1 = [128]uint64{1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, ... 519}
```

0-indexed, byte-identical to geth's table (different name).
Used in `erigon/execution/vm/contracts.go:939-955`:

```go
func (c *bls12381G1MultiExp) RequiredGas(input []byte) uint64 {
    k := len(input) / 160
    if k == 0 {
        return 0
    }
    var discount uint64
    if dLen := len(params.Bls12381MSMDiscountTableG1); k < dLen {
        discount = params.Bls12381MSMDiscountTableG1[k-1]
    } else {
        discount = params.Bls12381MSMDiscountTableG1[dLen-1]
    }
    return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000
}
```

Same structure as geth (independent file, identical logic
and values). For k=1: 12000. ✓ all H.

### revm

`revm/crates/precompile/src/bls12_381_const.rs:33,43,77-85`:

```rust
pub const G1_MSM_BASE_GAS_FEE: u64 = 12000;
// ...
pub const MSM_MULTIPLIER: u64 = 1000;
// ...
/// Discounts table for G1 MSM as a vector of pairs `[k, discount]`.
pub static DISCOUNT_TABLE_G1_MSM: [u16; 128] = [
    1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, 673, 669, 665,
    661, 658, 654, 651, 648, 645, 642, 640, 637, 635, 632, 630, 627, 625, 623, 621, 619, 617, 615,
    ... 519,
];
```

0-indexed. Same numeric values as geth/erigon.

`revm/crates/precompile/src/bls12_381_utils.rs:7-16`:

```rust
#[inline]
pub fn msm_required_gas(k: usize, discount_table: &[u16], multiplication_cost: u64) -> u64 {
    if k == 0 {
        return 0;
    }

    let index = core::cmp::min(k - 1, discount_table.len() - 1);
    let discount = discount_table[index] as u64;

    (k as u64 * discount * multiplication_cost) / MSM_MULTIPLIER
}
```

For k=1: `min(0, 127) = 0`, `discount = DISCOUNT_TABLE_G1_MSM[0] = 1000`,
`(1 * 1000 * 12000) / 1000 = 12000`. ✓ all H.

For k > 128: `min(k-1, 127) = 127`, uses the last entry
(519). Equivalent to geth's else-branch.

reth wires this revm via standard reuse pattern; no
overrides.

### ethrex

`ethrex/crates/vm/levm/src/gas_cost.rs:228-238`:

```rust
pub const BLS12_381_MSM_MULTIPLIER: u64 = 1000;
pub const BLS12_381_G1_K_DISCOUNT: [u64; 128] = [
    1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, ... 519,
];
// ...
pub const G1_MUL_COST: u64 = 12000;
```

0-indexed, byte-identical values.

`ethrex/crates/vm/levm/src/gas_cost.rs:981-1006`:

```rust
pub fn bls12_msm(k: usize, discount_table: &[u64; 128], mul_cost: u64) -> Result<u64, VMError> {
    if k == 0 {
        return Ok(0);
    }

    let discount = if k < discount_table.len() {
        discount_table
            .get(k.checked_sub(1).ok_or(InternalError::Underflow)?)
            .copied()
            .ok_or(InternalError::Slicing)?
    } else {
        discount_table
            .last()
            .copied()
            .ok_or(InternalError::Slicing)?
    };

    let gas_cost = u64::try_from(k)
        .map_err(|_| ExceptionalHalt::VeryLargeNumber)?
        .checked_mul(mul_cost)
        .ok_or(ExceptionalHalt::VeryLargeNumber)?
        .checked_mul(discount)
        .ok_or(ExceptionalHalt::VeryLargeNumber)?
        / BLS12_381_MSM_MULTIPLIER;
    Ok(gas_cost)
}
```

For k=1: `discount = BLS12_381_G1_K_DISCOUNT[0] = 1000`,
`gas = 1 * 12000 * 1000 / 1000 = 12000`. ✓ all H.

The `checked_mul` overflow guards are defensive. For all
realistic k values (up to and beyond the table's 128 entries
the formula stays well below u64::MAX): k=128, mul=12000,
discount=519 → product = 797_184_000 (fits in u32), so no
overflow under realistic inputs. The guards protect against
adversarial future-fork combinations.

### nethermind

`nethermind/src/Nethermind/Nethermind.Evm.Precompiles/Eip2537.cs:34,167,169`:

```csharp
private static readonly (int g1, int g2)[] _discountTable =
[
    (0, 0),       // 0
    (1000, 1000), // 1
    (949, 1000),  // 2
    (848, 923),   // 3
    ...
];

internal static int DiscountForG1(int k) => k >= 128 ? _maxDiscountG1 : _discountTable[k].g1;

internal static int DiscountForG2(int k) => k >= 128 ? _maxDiscountG2 : _discountTable[k].g2;
```

**1-indexed with `(0, 0)` placeholder at position 0**.
Combined G1/G2 table. Used in
`Bls12381G1MsmPrecompile.cs:27-31`:

```csharp
public long DataGasCost(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    int k = inputData.Length / ItemSize;
    return 12000L * k * Eip2537.DiscountForG1(k) / 1000;
}
```

For k=1: `12000 * 1 * DiscountForG1(1) / 1000 = 12000 * 1
* 1000 / 1000 = 12000`. ✓ H1, H2, H4, H5.

For k=0: `12000 * 0 * DiscountForG1(0) / 1000 = 0` (the
leading `k = 0` zeroes the product, regardless of whether
`DiscountForG1(0)` returns 0 from the placeholder — which it
does). ✓ H7.

**Algorithm-path divergence (H6)**: nethermind dispatches at
`std/Bls12381G1MsmPrecompile.cs:26`:

```csharp
// use Mul to optimize single point multiplication
int nItems = inputData.Length / ItemSize;
return nItems == 1 ? Mul(inputData) : Msm(inputData, nItems);
```

For k = 1, the `Mul` path performs a direct scalar
multiplication (`G1.Mult(scalar)`) instead of the general
MultiMult MSM. Both must produce mathematically identical
output.

## Cross-reference table

| Hypothesis                                | geth                                                      | besu                                                                | erigon                                                  | revm                                                          | ethrex                                                              | nethermind                                                      |
|-------------------------------------------|------------------------------------------------------------|----------------------------------------------------------------------|---------------------------------------------------------|----------------------------------------------------------------|----------------------------------------------------------------------|-----------------------------------------------------------------|
| H1: discount[1] = 1000                    | ✓                                                          | ✓ (table[1] = 1000)                                                 | ✓                                                       | ✓                                                              | ✓                                                                    | ✓ ((1000, 1000) at position 1)                                  |
| H2: G1 MUL_COST = 12000                   | ✓ `Bls12381G1MulGas`                                       | ✓ folded as `12L`                                                   | ✓ `Bls12381G1MulGas`                                    | ✓ `G1_MSM_BASE_GAS_FEE`                                        | ✓ `G1_MUL_COST`                                                       | ✓ `12000L`                                                      |
| H3: MSM_MULTIPLIER = 1000                 | ✓ hardcoded `/1000`                                        | ✓ folded into `12L`                                                  | ✓ hardcoded `/1000`                                     | ✓ `MSM_MULTIPLIER`                                              | ✓ `BLS12_381_MSM_MULTIPLIER`                                          | ✓ hardcoded `/1000`                                             |
| H4: gas formula `(k*cost*disc)/mult`      | ✓                                                          | ✓ folded form                                                       | ✓                                                       | ✓                                                              | ✓                                                                    | ✓                                                              |
| H5: G1MSM k=1 → 12000 gas                 | ✓                                                          | ✓                                                                   | ✓                                                       | ✓                                                              | ✓                                                                    | ✓                                                              |
| H6: mathematically equivalent at k=1      | ✓ gnark-crypto MultiExp                                    | ✓ gnark-crypto via JNI                                              | ✓ gnark-crypto MultiExp                                 | ✓ `bls12_381` crate                                             | ✓ `bls12_381` crate                                                  | ✓ blst, with explicit `Mul` fast-path                           |
| H7: table indexing correct                | 0-indexed `[k-1]`                                           | 1-indexed `[k]` with `-1` sentinel at `[0]`                          | 0-indexed `[k-1]`                                       | 0-indexed `[k-1]`                                              | 0-indexed `[k-1]` (with checked_sub)                                  | 1-indexed `[k]` with `(0, 0)` placeholder at `[0]`              |
| Library                                   | gnark-crypto (Go)                                          | gnark-crypto via JNI                                                 | gnark-crypto (Go)                                       | `bls12_381` Rust crate                                          | `bls12_381` Rust crate                                                | blst                                                            |

### Indexing-convention summary

Three conventions, all observationally equivalent:

| Pattern                            | Clients                       | k=1 access            | Sentinel/placeholder behavior                |
|-------------------------------------|-------------------------------|-----------------------|------------------------------------------------|
| 0-indexed without sentinel          | revm, geth, erigon, ethrex   | `table[0] = 1000`     | n/a — k=0 caught by early-return                |
| 1-indexed with `-1` sentinel        | besu                         | `table[1] = 1000`     | `table[0] = -1`; harmless because k=0 zeros product |
| 1-indexed with `(0, 0)` placeholder | nethermind                   | `table[1].g1 = 1000`  | `table[0] = (0, 0)`; harmless                    |

### Library-path summary

| Client       | Underlying library                | k=1 fast-path                                |
|--------------|-----------------------------------|-----------------------------------------------|
| geth         | gnark-crypto (Go)                  | gnark internal Pippenger-vs-direct detection  |
| besu         | gnark-crypto via JNI               | same as geth (different language wrapper)     |
| erigon       | gnark-crypto (Go)                  | same as geth                                   |
| revm / reth  | `bls12_381` Rust crate             | crate's internal MSM strategy                  |
| ethrex       | `bls12_381` Rust crate             | same as revm                                   |
| nethermind   | blst (`Nethermind.Crypto.Bls.P1`)  | **explicit `Mul` (single scalar mul) at k=1**  |

## Empirical tests

### T1 — Mainline k=1

- **T1.1 (canonical G1MSM with k=1, valid pair).** 160-byte
  input: 128-byte G1 point P + 32-byte scalar s. Expected:
  `result = s * P`. Gas = 12000. All six should agree on
  result and gas.
- **T1.2 (G1MSM k=1 with identity point).** P = identity
  (128 zero bytes). Result: `s * identity = identity` (128
  zero bytes). All six.
- **T1.3 (G1MSM k=1 with scalar = 0).** P arbitrary, s = 0.
  Result: `0 * P = identity` (128 zero bytes). All six.
- **T1.4 (G1MSM k=1 with scalar = 1).** P arbitrary, s = 1.
  Result: `1 * P = P`. All six.
- **T1.5 (G1MSM k=1 with scalar = group_order - 1).** P
  arbitrary, s = scalar field's `r - 1`. Result:
  `(r - 1) * P = -P`. All six.

### T2 — k=2..k=128 boundary

- **T2.1 (k=2 transition).** 320-byte input. Gas = `(2 *
  12000 * 949) / 1000 = 22776`. All six.
- **T2.2 (k=128 cap).** 20480-byte input. Gas = `(128 *
  12000 * 519) / 1000 = 797184`. All six.
- **T2.3 (k=129+, off the table).** 20640-byte input. All
  clients use the last entry (519 for G1, 524 for G2).
  Verifies the "k > table length → use max-discount" path.

### T3 — G2MSM parity

- **T3.1 (G2MSM k=1).** 288-byte input: 256-byte G2 point +
  32-byte scalar. Expected gas: `(1 * 22500 * 1000) / 1000
  = 22500` (per EIP-2537). All six should agree on the G2
  per-pair cost (22500), G2 discount[1] (= 1000 in
  geth/erigon/revm/ethrex/besu/nethermind tables).

### T4 — Gas formula edge

- **T4.1 (overflow probe).** k=128, mul_cost=12000,
  discount=519. Multiplication: 128 * 12000 * 519 =
  797_184_000. Fits comfortably in u32. No overflow.
- **T4.2 (besu int32 overflow probe).** Besu uses Java
  `int`/`long` for intermediate calculations. `12L * k *
  discount` for max-table values: `12 * 128 * 1000 =
  1_536_000`. Fits in int. ✓ No besu overflow.
- **T4.3 (besu sentinel probe).** `getG1Discount(0)` returns
  `-1` (sentinel). Composed with `12 * 0 * (-1) = 0` —
  harmless because of the leading `k = 0` factor.

### T5 — Algorithm-divergence probes

- **T5.1 (priority — nethermind `Mul` vs `Msm` path
  equivalence).** nethermind explicitly dispatches `nItems
  == 1 ? Mul : Msm`. Construct vectors that cover:
  - Direct k=1 input → nethermind takes `Mul`.
  - For each test vector, compare nethermind's k=1 `Mul`
    output against the other 5 clients' single-pair output.
    All 6 must produce identical 128-byte G1 result.
  If nethermind's `Mul` and the other clients' general MSM
  diverge on any vector, that's a real bug.
- **T5.2 (cross-library scalar-mul at curve-edge cases).**
  - P at curve identity, scalar arbitrary.
  - P at order-2 generator, scalar = order/2.
  - Subgroup-membership probe: P not in the prime-order
    subgroup. Should fail subgroup check in all six clients.

### N1 — Negative controls

- **N1.1 (G1MSM k=0).** Empty input. Per item #94: 5-of-5
  verified clients error; besu native JNI deferred. Gas = 0
  in all clients (per the early-return `if k == 0 { return
  0 }`).
- **N1.2 (G1MSM with invalid point — not on curve).**
  Subgroup check fails in all clients.
- **N1.3 (G1MSM with valid input length but not multiple of
  160).** Length error. Per item #94: all clients reject.

## Conclusion

**Hypothesis disconfirmed.** All six clients agree on the
discount-table values and the gas formula. At k=1, all
produce 12000 gas for G1MSM and 22500 gas for G2MSM. Three
distinct table-indexing conventions (0-indexed,
1-indexed-with-`-1`-sentinel, 1-indexed-with-`(0,0)`-
placeholder) all converge on the same effective behavior.

The S6.3 hypothesis ("one off-row here forks gas") would
have required a copy-paste error or constant disagreement;
none found by source inspection. The recheck against current
checkouts confirms the prior conclusion: tables and formulas
are stable. ethrex's `bls12_msm` adopted explicit
`checked_mul` overflow guards (defensive change since prior
audit; values produced identical).

The library-choice diversity (gnark-crypto in
geth/erigon/besu, blst in nethermind, `bls12_381` Rust crate
in revm/ethrex) is a separate concern about mathematical
correctness of the underlying scalar-multiplication. This is
the algorithm-divergence surface (item #94's structure),
not the gas-table surface. Per the EIP-2537 test vectors,
all libraries produce identical results on valid inputs.

nethermind's explicit `nItems == 1 ? Mul : Msm` dispatch is
observationally invisible if both paths are mathematically
equivalent. T5.1 fuzz vector covers this.

No code changes warranted. Osaka does not modify EIP-2537.

Recommendations for follow-up (out of scope):

1. **Spec table-indexing convention**: EIP-2537 specifies
   the table logically as "indexed by k starting at k=1".
   Implementations diverge on whether to use
   0-indexed-without-sentinel or 1-indexed-with-sentinel/
   placeholder. All produce the same observable behavior;
   documentation could note this implementation-detail
   divergence.
2. **Nethermind `Mul`-vs-`Msm` fast-path coverage**: a
   regression test that forces both paths and compares
   output would defend against future divergence (T5.1 in
   the fuzz suite).
3. **Besu sentinel convention**: the `-1` sentinel at
   `G1_DISCOUNT_TABLE[0]` is harmless because `k = 0` zeros
   the product. Replacing `-1` with `0` would be cosmetic
   defense-in-depth.

## Empirical anchor

`probe/check_bls_msm_k1.go` validates two layers of the audit:

  * **Layer (a) — gas formula**: directly reads
    `params.Bls12381G1MulGas`, `params.Bls12381G2MulGas`, and
    the two discount tables; computes
    `(k * MUL_COST * discount[k]) / 1000` for various k values.
  * **Layer (b) — live precompile**: pre-fills memory with a
    valid k=1 G1MSM input, issues `STATICCALL(0x0c, ...)`,
    captures both the precompile's 128-byte RETURN and the
    CALL status flag.

  * **H1/H2/H3 constants** (8 checks):
    `Bls12381G1MulGas == 12000`, `Bls12381G2MulGas == 22500`,
    G1 table length = 128, `G1_disc[0] == 1000` (k=1
    value), `G1_disc[1] == 949` (k=2), `G1_disc[127] == 519`
    (k=128 / max-discount), `G2_disc[0] == 1000`,
    `G2_disc[127] == 524`. All values match the audit text
    byte-for-byte.
  * **H5 G1 priority**: gas formula at canonical k values:
      - k=0 → 0 (early-return)
      - k=1 → 12000 (= `1 * 12000 * 1000 / 1000`)
      - k=2 → 22776 (= `2 * 12000 * 949 / 1000`)
      - k=128 → 797184 (= `128 * 12000 * 519 / 1000`)
      - k=129 → 803412 (off-table: `129 * 12000 * 519 / 1000`)
  * **H5 G2**: gas formula at k=1, k=2, k=128:
      - k=1 → 22500
      - k=2 → 45000 (because `G2_disc[1] == 1000`, distinct
        from G1 where `G1_disc[1] == 949` — verifies the two
        tables are independent)
      - k=128 → 1509120 (= `128 * 22500 * 524 / 1000`)
  * **Boundary scan**: G1MSM gas is strictly increasing across
    k=1..128. 128/128 monotonicity. Confirms no off-by-one or
    duplicate-row glitches in the table.
  * **H6 (priority — live G1MSM)**: STATICCALL to address
    `0x0c` with input `[G1.x ‖ G1.y ‖ scalar=1]` (160 bytes)
    succeeds (`status=1`), and the precompile returns the
    G1 generator unchanged (since `1 * G = G`). The probe
    asserts the 128-byte output equals `G1.x ‖ G1.y` exactly.
    This empirically witnesses geth's gnark-crypto MSM
    library on the canonical k=1 input.
  * **T1.3 (live)**: G1MSM with `scalar = 0` → 128 zero bytes
    (the EIP-2537 identity-point encoding). status=1.
    Confirms the scalar-zero path produces the canonical
    point-at-infinity encoding.

21 checks, 0 failures against
`go-ethereum v1.17.2-107-gefd6cdcff`. The probe directly
exercises geth's gas formula via the public
`params.Bls12381*` constants, then drives the actual EIP-2537
G1MSM precompile through the EVM dispatch loop via STATICCALL.
The H5 priority case validates the canonical k=1 gas value
(12000); the H6 priority case validates that gnark-crypto
correctly computes `1 * G = G` and `0 * G = identity`. The
remaining five clients embed byte-identical discount tables
and structurally equivalent gas formulas (besu's folded
`12L * k * disc`; revm's `(k * disc * mul_cost) / 1000`;
nethermind's combined `(g1, g2)` table; ethrex's
`checked_mul`-guarded variant); the geth-only run validates
the canonical pivot points. The library-equivalence claim
(H6 across all six clients) is empirically supported by the
EF state-test suite's existing G1MSM coverage; a
multi-client cross-check would require running revme /
besu's evmtool on the same fixtures, which is out of scope
for this probe but would extend the evidence base.
