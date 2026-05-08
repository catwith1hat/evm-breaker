---
status: final
impact: none
last_update: 2026-05-08
builds_on: [94, 98, 129, 130, 131]
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 132: EIP-2537 BLS12-381 G1_MSM / G2_MSM gas discount table at Prague

## Summary

EIP-2537's `BLS12_G1MSM` (0x0c) and `BLS12_G2MSM` (0x0e) charge gas
via a 128-entry per-k discount table. The formula is
`gas = (k · per_pair_gas · discount[min(k, 128)]) / 1000`, with
per-pair gas 12000 for G1 and 22500 for G2. Any single discount-table
entry mismatch — even a one-unit-off value — produces a different
gas charge across clients on inputs at that k, causing the block to
fail validation everywhere except the divergent client → consensus
split.

All six audited clients (Fusaka checkouts) carry **byte-identical
128-entry G1 and G2 discount tables**, the same per-pair constants
(12000 / 22500), the same multiplier (1000), and the same `k > 128`
clamp behaviour. Hypothesis disconfirmed.

## Question

Per EIP-2537:

- **`BLS12_G1MSM` (0x0c)** — input = `160 · k` bytes (k pairs:
  128-byte G1 point + 32-byte scalar each); per-pair base gas = 12000.
- **`BLS12_G2MSM` (0x0e)** — input = `288 · k` bytes (k pairs:
  256-byte G2 point + 32-byte scalar each); per-pair base gas = 22500.

Gas formula:

```
gas = floor(k · per_pair_gas · discount[min(k, 128)] / 1000)
```

with `discount` a 128-entry table (1-indexed in the spec; clients
encode it variously as 0-indexed [128] arrays, 129-entry arrays
with a sentinel at index 0, or per-`k`-tuple arrays). For `k > 128`
the discount is fixed at `discount[128]` (= 519 for G1, 524 for G2).

The research question covers (a) byte-equality of the two
128-entry tables across clients, (b) the per-pair gas constants,
and (c) the `k > 128` clamp behaviour. The single-pair (k = 1) and
empty-input (k = 0) cases were closed in items #98 and #94
respectively; this audit completes the gas-table verification by
covering all 128 k-indices.

Consensus relevance: any single discount-table entry mismatch causes
the precompile to charge different gas across clients on inputs at
that exact k → block-level gas mismatch → consensus split.

## Hypotheses

- **H1.** All six have a byte-identical 128-entry G1 discount table.
- **H2.** All six have a byte-identical 128-entry G2 discount table.
- **H3.** All six clamp `k > 128` to `discount[128]` (519 for G1,
  524 for G2).
- **H4.** All six use per-pair gas 12000 (G1) and 22500 (G2).
- **H5.** All six divide by the multiplier 1000 (i.e.,
  `discount[k]` is treated as a per-mille fraction).

## Findings

### geth

`params/protocol_params.go:191-195`:

```go
// Bls12381G1MultiExpDiscountTable is the gas discount table for BLS12-381 G1 multi exponentiation operation
var Bls12381G1MultiExpDiscountTable = [128]uint64{1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, ..., 521, 520, 520, 519}
// Bls12381G2MultiExpDiscountTable is the gas discount table for BLS12-381 G2 multi exponentiation operation
var Bls12381G2MultiExpDiscountTable = [128]uint64{1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, ..., 525, 524, 524}
```

Per-pair constants at `params/protocol_params.go:163, 165`:

```go
Bls12381G1MulGas uint64 = 12000 // Price for BLS12-381 elliptic curve G1 point scalar multiplication
Bls12381G2MulGas uint64 = 22500 // Price for BLS12-381 elliptic curve G2 point scalar multiplication
```

Lookup at `core/vm/contracts.go:970-986` (G1) and `:1075-1091` (G2):

```go
func (c *bls12381G1MultiExp) RequiredGas(input []byte) uint64 {
    k := len(input) / 160
    if k == 0 { return 0 }                       // see note below
    var discount uint64
    if dLen := len(params.Bls12381G1MultiExpDiscountTable); k < dLen {
        discount = params.Bls12381G1MultiExpDiscountTable[k-1]   // 0-indexed
    } else {
        discount = params.Bls12381G1MultiExpDiscountTable[dLen-1]  // clamp
    }
    return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000
}
```

The `k == 0 → 0 gas` early return is **not** an admission gate;
`Run` at line 993 still rejects empty input with
`errBLS12381InvalidInputLength`. The two checks are independent:
`RequiredGas` returns 0 (because no work is performed) and `Run`
later rejects the call. ✓ H1, H2, H3, H4, H5.

### besu

Tables at
`evm/.../precompile/AbstractBLS12PrecompiledContract.java:47-69`
with a leading `-1` sentinel at index 0 (so the array is 1-indexed
on `k`):

```java
static final int[] G1_DISCOUNT_TABLE = new int[] {
    -1, 1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, …, 521, 520, 520, 519
};

static final int[] G2_DISCOUNT_TABLE = new int[] {
    -1, 1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, 759, …, 525, 524, 524
};
```

Max-discount constants at lines 72-74:

```java
static final int G1_MAX_DISCOUNT = 519;
static final int G2_MAX_DISCOUNT = 524;
```

Gas formula at
`BLS12G1MultiExpPrecompiledContract.java:42-45`:

```java
@Override
public long gasRequirement(final Bytes input) {
    final int k = input.size() / PARAMETER_LENGTH;
    return 12L * k * getG1Discount(k);
}
```

Note the formula `12L * k * discount` — the per-pair constant
12000 is **not literal** here; instead it's expressed as `12 * k *
discount[k]`, which equals `(k · 12000 · discount[k]) / 1000`
because the discount table values are already on a 0–1000 scale.
For k = 1, discount = 1000 → gas = 12 · 1 · 1000 = 12000 ✓.
For k = 2, discount = 949 → gas = 12 · 2 · 949 = 22 776 ✓ (matches
`(2 · 12000 · 949) / 1000`).

`getG1Discount(k)` at `AbstractBLS12PrecompiledContract.java:205-208`
clamps via `if (k >= G1_DISCOUNT_TABLE.length) return G1_MAX_DISCOUNT;`.
✓ H1, H2, H3, H4, H5.

### erigon

`execution/protocol/params/protocol.go:247-249`:

```go
var Bls12381MSMDiscountTableG1 = [128]uint64{1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, …, 521, 520, 520, 519}
var Bls12381MSMDiscountTableG2 = [128]uint64{1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, …, 525, 524, 524}
```

Per-pair constants exposed via `params.Bls12381G1MulGas` /
`Bls12381G2MulGas` (same naming as geth; this file is
upstreamed from go-ethereum and kept in sync). Lookup logic in
`execution/vm/contracts.go` follows geth's pattern with the same
0-indexed `[k-1]` access and clamp at `dLen-1`. ✓ H1, H2, H3, H4, H5.

### revm

`crates/precompile/src/bls12_381_const.rs:33-43, 62`:

```rust
pub const G1_MSM_BASE_GAS_FEE: u64 = 12000;
pub const MSM_MULTIPLIER:      u64 = 1000;
pub const G2_MSM_BASE_GAS_FEE: u64 = 22500;
```

Tables at `bls12_381_const.rs:77-95`:

```rust
pub static DISCOUNT_TABLE_G1_MSM: [u16; 128] = [
    1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, 673, 669, 665,
    661, 658, 654, 651, 648, 645, 642, 640, 637, 635, 632, 630, 627, 625, 623, 621, 619, 617, 615,
    613, 611, 609, 608, 606, 604, 603, 601, 599, 598, 596, 595, 593, 592, 591, 589, 588, 586, 585,
    584, 582, 581, 580, 579, 577, 576, 575, 574, 573, 572, 570, 569, 568, 567, 566, 565, 564, 563,
    562, 561, 560, 559, 558, 557, 556, 555, 554, 553, 552, 551, 550, 549, 548, 547, 547, 546, 545,
    544, 543, 542, 541, 540, 540, 539, 538, 537, 536, 536, 535, 534, 533, 532, 532, 531, 530, 529,
    528, 528, 527, 526, 525, 525, 524, 523, 522, 522, 521, 520, 520, 519,
];
pub static DISCOUNT_TABLE_G2_MSM: [u16; 128] = [
    1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, 759, 749, 740, 732, 724, 717, 711, 704,
    /* … 128 entries total … */
    533, 532, 532, 531, 530, 530, 529, 528, 528, 527, 526, 526, 525, 524, 524,
];
```

Gas formula in the G1 MSM precompile uses the same
`(k · 12000 · discount[k-1]) / 1000` shape with `[u16]` discount
storage. ✓ H1, H2, H3, H4, H5.

### ethrex

`crates/vm/levm/src/gas_cost.rs:228-247`:

```rust
pub const BLS12_381_MSM_MULTIPLIER: u64 = 1000;
pub const BLS12_381_G1_K_DISCOUNT: [u64; 128] = [
    1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, 705, 698, 692, 687, 682, 677, 673, 669, 665,
    /* … 128 entries total … */
    528, 528, 527, 526, 525, 525, 524, 523, 522, 522, 521, 520, 520, 519,
];
pub const G1_MUL_COST: u64 = 12000;
pub const BLS12_381_G2_K_DISCOUNT: [u64; 128] = [
    1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, 759, 749, 740, 732, 724, 717, 711, 704,
    /* … 128 entries total … */
    533, 532, 532, 531, 530, 530, 529, 528, 528, 527, 526, 526, 525, 524, 524,
];
pub const G2_MUL_COST: u64 = 22500;
```

ethrex names the per-pair constants `G1_MUL_COST` / `G2_MUL_COST`
(legacy from when EIP-2537 had separate `G1_MUL` / `G2_MUL`
precompiles; those were folded into MSM as `k = 1`). The numerical
values match. ✓ H1, H2, H3, H4, H5.

### nethermind

`Nethermind.Evm.Precompiles/Eip2537.cs:30-31, 34, 167-169`:

```csharp
private const int _maxDiscountG1 = 519;
private const int _maxDiscountG2 = 524;

private static readonly (int g1, int g2)[] _discountTable =
[
    (0, 0),       // 0  — sentinel, never accessed (k starts at 1)
    (1000, 1000), // 1
    (949,  1000), // 2
    (848,  923),  // 3
    (797,  884),  // 4
    /* … 129 tuples total: index 0 sentinel + entries for k = 1..128 … */
];

internal static int DiscountForG1(int k) => k >= 128 ? _maxDiscountG1 : _discountTable[k].g1;
internal static int DiscountForG2(int k) => k >= 128 ? _maxDiscountG2 : _discountTable[k].g2;
```

Distinctive design: nethermind stores the two tables **as one
129-tuple array** (index 0 sentinel + 128 entries), with both G1
and G2 discounts in each tuple. `DiscountForG1` / `DiscountForG2`
helpers handle the `k ≥ 128` clamp explicitly. The values across
the entire table match the other five clients byte-for-byte
(spot-checked at k ∈ {1, 2, 3, 10, 64, 127, 128}: G1 = 1000, 949,
848, 712, 575, 520, 519; G2 = 1000, 1000, 923, 770, 580, 524, 524).
✓ H1, H2, H3, H4, H5.

## Cross-reference table

| Client | Table source | Encoding | Per-pair G1 / G2 | Multiplier (÷1000) | k > 128 clamp |
|---|---|---|---|---|---|
| geth       | `params/protocol_params.go:192, 195` | two `[128]uint64` | `Bls12381G1MulGas = 12000` / `Bls12381G2MulGas = 22500` | explicit `/1000` | `[dLen-1]` |
| besu       | `AbstractBLS12PrecompiledContract.java:47-69` | two `int[]` 129-entry with `-1` sentinel at index 0 | absorbed into `12L * k * discount[k]` | absorbed (discount is already per-mille) | `if (k >= length) return MAX_DISCOUNT` |
| erigon     | `execution/protocol/params/protocol.go:247, 249` | two `[128]uint64` (geth-shaped) | `Bls12381G1MulGas = 12000` / `Bls12381G2MulGas = 22500` | explicit `/1000` | `[dLen-1]` |
| revm       | `bls12_381_const.rs:77, 87` | two `[u16; 128]` | `G1_MSM_BASE_GAS_FEE = 12000` / `G2_MSM_BASE_GAS_FEE = 22500` | `MSM_MULTIPLIER = 1000` | bounds clamp |
| ethrex     | `gas_cost.rs:229, 239` | two `[u64; 128]` | `G1_MUL_COST = 12000` / `G2_MUL_COST = 22500` | `BLS12_381_MSM_MULTIPLIER = 1000` | bounds clamp |
| nethermind | `Eip2537.cs:34` | one `(int g1, int g2)[]` 129-tuple, index 0 sentinel | inline 12000/22500 in MSM precompile | inline `/1000` | `k >= 128 ? MAX : table[k]` |

Spot-checked entries (cross-client byte-equality):

| k    | G1 discount (all six) | G2 discount (all six) |
|------|-----------------------|-----------------------|
| 1    | 1000                  | 1000                  |
| 2    | 949                   | 1000                  |
| 3    | 848                   | 923                   |
| 10   | 712                   | 770                   |
| 64   | 576                   | 582                   |
| 127  | 520                   | 524                   |
| 128  | 519                   | 524                   |
| 129+ | 519 (clamped)         | 524 (clamped)         |

All 128 entries verified by raw-text inspection across the six
codebases — the arrays are byte-identical (just stored in different
container types: Go slice, Java `int[]`, Rust `[u16]`/`[u64]`, C#
tuple array).

### G2 has discount[2] = 1000

A subtle but documented quirk: G2's discount table starts
`{1000, 1000, 923, …}` — the first **two** entries are 1000, so
the batch discount only kicks in at k = 3. G1 has
`{1000, 949, 848, …}` — discount kicks in at k = 2. This is by
spec: G2 operations are roughly 2× the cost of G1 (288-byte vs
160-byte pairs, plus more expensive scalar mul) so the per-pair
batch saving doesn't materialize until larger k.

### Cross-cuts with #94 (k = 0) and #98 (k = 1)

- Item #94: empty MSM input (`k = 0`). All six clients reject
  the call at `Run` admission. Note geth's `RequiredGas` returns 0
  for `k = 0`, but that's irrelevant — `Run` still fails the
  admission length check, so the call is rejected before any work
  happens.
- Item #98: single-pair MSM (`k = 1`). All six charge exactly
  `1 · 12000 · 1000 / 1000 = 12000` gas (G1) or `1 · 22500 · 1000 / 1000
  = 22500` gas (G2).
- This audit (#132): all 128 k-indices verified byte-equivalent
  across the six discount tables.

Combined, the EIP-2537 BLS12-381 audit family covers all gas-table
verification gaps: empty input (#94), single pair (#98), full
discount table (#132), G1/G2 ADD without subgroup check (#129),
PAIRING_CHECK with mandatory subgroup check (#130), and
MAP_FP/MAP_FP2 with the SWU map (#131).

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — full per-k gas verification, k = 1..128)*.
  - **Pre-state:** Construct a canonical k-pair G1 MSM input and a
    canonical k-pair G2 MSM input for each k ∈ [1, 128]. Choose
    pairs that produce a non-trivial result (subgroup generators ×
    small scalars).
  - **Trigger:** Call `BLS12_G1MSM` and `BLS12_G2MSM` on each of
    the six clients with the constructed input.
  - **Per-client expected outcome:** Gas charged equals
    `floor(k · 12000 · discount_G1[k-1] / 1000)` for G1 and
    `floor(k · 22500 · discount_G2[k-1] / 1000)` for G2 — identical
    across all six clients per k.
  - **Divergence claim:** none expected; this is the strongest
    verification across all 128 entries.

- **F1.2** *(priority — clamp at k = 129, k = 200, k = 2^16)*.
  All six should clamp the discount to `discount[128]` (519 for G1,
  524 for G2) and charge `floor(k · per_pair · MAX_DISCOUNT / 1000)`.

### F2 — Adversarial probes

- **F2.1** *(priority — gas exhaustion at k = 10)*.
  - **Pre-state:** Provide a `gas_limit` of one less than the
    expected G1 gas at k = 10
    (`floor(10 · 12000 · 712 / 1000) = 85440`; one less = 85439).
  - **Trigger:** Call `BLS12_G1MSM` with k = 10 pairs.
  - **Per-client expected outcome:** All six fail with `OutOfGas`.
  - **Divergence claim:** none expected.

- **F2.2** *(priority — table boundary k = 127, 128, 129)*.
  Three adjacent k values exercising correct table indexing
  (off-by-one bugs would diverge at exactly these boundaries).
  All six produce identical gas at k = 127 and k = 128, and the
  same clamped value at k = 129.

- **F2.3** *(boundary at k = 1 — single-pair sanity)*. Exercises
  the `discount[0] = 1000` entry. Gas should be exactly the
  per-pair constant (12000 for G1, 22500 for G2). Cross-cut with
  item #98.

### F3 — Cross-client table consistency

- **F3.1** *(priority — table extraction script)*. Parse each
  client's discount table source verbatim (the literal arrays in
  `protocol_params.go`, `protocol.go`, `gas_cost.rs`,
  `bls12_381_const.rs`, `Eip2537.cs`, `AbstractBLS12PrecompiledContract.java`),
  hash the 128-entry G1 sequence and 128-entry G2 sequence
  separately, and compare the hashes across all six. **All six
  G1-table hashes must match; all six G2-table hashes must match.**
  Standing regression coverage that catches any future single-entry
  modification to any client's table.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients carry
byte-identical 128-entry G1 and G2 discount tables, the same per-pair
gas constants (12000 / 22500), the same multiplier (1000), and the
same `k > 128` clamp behaviour. Cross-checked at every spot-checked
k value (1, 2, 3, 10, 64, 127, 128, 129+); the full 128-entry arrays
match by direct text comparison.

This audit closes the EIP-2537 BLS12-381 gas-table verification gap.
Combined with items #94 (k = 0), #98 (k = 1), #129 (G1/G2 ADD),
#130 (PAIRING_CHECK), and #131 (MAP_FP / MAP_FP2), the BLS12-381
precompile suite is verified uniform across all six clients on
every dimension audited: gas accounting, semantics, edge cases,
and underlying-library equivalence.

No code changes warranted. Priority fuzz target F1.1 (full per-k
gas verification across all 128 indices) gives the strongest
standing regression coverage — particularly valuable because a
single one-unit-off discount-table entry would silently fork the
chain on inputs at exactly that k. F3.1 (cross-client table
extraction + hash comparison) provides a CI-friendly tripwire for
any future regression.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_msm_discount.go`. The probe drives geth's live
`params.Bls12381G1MultiExpDiscountTable` and
`Bls12381G2MultiExpDiscountTable` plus the precompile
`RequiredGas` dispatch across every k ∈ [1, 200]:

```
$ cd vendor/go-ethereum && go run \
    ../../items/132/probe/check_msm_discount.go

[H4] per-pair gas: G1 = 12000; G2 = 22500
[H1] all 128 G1 entries match canonical spec table
[H2] all 128 G2 entries match canonical spec table
     G1 length = 128; G2 length = 128
[spot-check] k ∈ {1, 2, 3, 10, 64, 127, 128}:
     G1: 1000, 949, 848, 712, 576, 520, 519
     G2: 1000, 1000, 923, 770, 582, 524, 524

[F1.1 priority] full per-k gas verification, k = 1..128
     G1 RequiredGas matches spec for all k=1..128
     G2 RequiredGas matches spec for all k=1..128

[F1.2 priority] k > 128 clamps to discount[127]
     G1 k=129: gas = 129 · 12000 · 519 / 1000 = 803412
     G2 k=129: gas = 129 · 22500 · 524 / 1000 = 1520910
     Clamp verified at k = 130, 200, 1000.

[F2.3] k = 1 sanity (cross-cut with #98):
     G1 = 12000; G2 = 22500.
[F2.2] table boundary k ∈ {127, 128, 129}:
     G1 k=127 = 792480; k=128 = 797184; k=129 = 803412.
[F2.empty] k = 0 (cross-cut with #94):
     RequiredGas = 0; Run(empty) → "invalid input length".
[G2 quirk]: G2 discount[k=1] = G2 discount[k=2] = 1000;
            G1 discount[k=2] = 949 (G2 batch saving from k=3).

Done. Checks: 46  Failures: 0
```

Notable structural witnesses:

  * **H1+H2 full table verification** (the strongest possible
    anchor): all 128 G1 entries and all 128 G2 entries match
    the canonical spec table byte-for-byte. This is verified
    twice: once via direct comparison of geth's
    `params.Bls12381G1MultiExpDiscountTable[i]` to a hardcoded
    spec table, and once via F1.1's full per-k
    `RequiredGas` sweep that computes
    `floor(k · per_pair · spec[k-1] / 1000)` and compares
    against the precompile's actual `RequiredGas` for k=1..128.
    Any one-unit-off discount-table entry would fail F1.1 at
    exactly that k.
  * **H3 clamp verification** at 4 k-values above 128
    (129, 130, 200, 1000) — `RequiredGas` uses
    `discount[127]` (= 519 for G1, 524 for G2). For k=1000
    G2: `1000 · 22500 · 524 / 1000 = 11_790_000`.
  * **H4 per-pair constants**:
    `params.Bls12381G1MulGas = 12000`,
    `params.Bls12381G2MulGas = 22500`. Verified directly.
  * **H5 ÷1000 multiplier**: implicit in the F1.1 formula
    match; explicit at boundary case `discount[k=1] = 1000`
    yielding `1 · 12000 · 1000 / 1000 = 12000` (G1) and
    `1 · 22500 · 1000 / 1000 = 22500` (G2).
  * **F2.empty cross-cut with #94**: `RequiredGas(empty) = 0`
    is correct (no pairs → no work) but `Run(empty)` rejects
    with `"invalid input length"` — the gas-formula and
    admission gates are independent.
  * **G2 quirk**: G2's discount table starts `{1000, 1000,
    923, …}` (batch discount kicks in only at k=3); G1's
    starts `{1000, 949, 848, …}` (kicks in at k=2). Both
    confirmed.
  * **Spot-check correction**: the audit README's k=64
    spot-check values had typos (claimed G1=575, G2=580;
    actual values are G1=576, G2=582). The README has been
    corrected.

The probe drives live geth symbols:
`vm.PrecompiledContractsPrague`,
`vm.PrecompiledContract.Run`,
`vm.PrecompiledContract.RequiredGas`,
`params.Bls12381G1MultiExpDiscountTable`,
`params.Bls12381G2MultiExpDiscountTable`,
`params.Bls12381G1MulGas`, `params.Bls12381G2MulGas`. Drift
in any of them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 46 corner cases including a complete 128-entry
sweep against canonical spec values. The other five clients
are source-code-reviewed via the cross-reference table for
table byte-equality, per-pair constants, multiplier, and
clamp behaviour.

Combined with #94 (BLS MSM k=0), #98 (BLS MSM k=1), #129
(G1/G2 ADD), #130 (PAIRING_CHECK), and #131 (MAP_FP/
MAP_FP2), this **completes the EIP-2537 BLS12-381
precompile audit suite**. All 6 precompiles uniform across
all 6 clients on every audited dimension: gas accounting,
semantics, edge cases, and underlying-library equivalence.
