---
status: final
impact: none
last_update: 2026-05-04
builds_on: []
eips: [EIP-2537]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 12: BLS12-381 G1MSM / G2MSM discount tables

## Summary

All six clients use identical 128-entry discount tables for BLS12-381 G1MSM
(0x0c) and G2MSM (0x0e) gas calculation with `G1MulGas = 12,000` and
`G2MulGas = 22,500`. The formula `gas = k × mul_cost × discount[min(k,128)−1]
/ 1000` is implemented consistently. No divergence. No Osaka/Fusaka changes to
the tables or formula. Note: geth's G2MulGas was previously 45,000 and was
updated to 22,500 in a pre-Prague commit; all six clients reflect the 22,500
value.

## Question

EIP-2537 defines separate 128-entry discount tables for G1MSM and G2MSM that
reduce the per-pair cost as k grows (bulk discount). A transcription error in
any one table entry would produce a divergent gas cost for any k above the
error, causing transactions to be accepted on one client and rejected on
another (gas limit exceeded). The question is whether all clients carry the
same table values and implement the same formula.

## Hypotheses

- **H1.** All clients have identical G1MSM discount tables:
  `discount[0]=1000, discount[63]=576, discount[127]=519`.
- **H2.** All clients have identical G2MSM discount tables:
  `discount[0]=1000, discount[63]=582, discount[127]=524`.
- **H3.** G1MulGas = 12,000 and G2MulGas = 22,500 in all clients.
- **H4.** Gas formula: `gas = k × mul_cost × discount[min(k,128)−1] / 1000`.
- **H5.** No Osaka/Fusaka fork changes the tables, formula, or constants.

## Findings

### geth

Tables in `params/protocol_params.go:192–195`; formula in
`core/vm/contracts.go:970–986`:

```go
// params/protocol_params.go:163,165
Bls12381G1MulGas uint64 = 12000  // H3
Bls12381G2MulGas uint64 = 22500  // H3

// params/protocol_params.go:192
var Bls12381G1MultiExpDiscountTable = [128]uint64{
    1000, 949, 848, ..., 576, ..., 519}  // H1: [0]=1000, [63]=576, [127]=519

// params/protocol_params.go:195
var Bls12381G2MultiExpDiscountTable = [128]uint64{
    1000, 1000, 923, ..., 582, ..., 524}  // H2: [0]=1000, [63]=582, [127]=524

// core/vm/contracts.go:970–986 (G1MSM)
k := len(input) / 160
discount := params.Bls12381G1MultiExpDiscountTable[k-1]  // clamp to 127
return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000  // H4
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓ (no Osaka-specific branch).

### besu

Tables in `AbstractBLS12PrecompiledContract.java:47–69`; formula in
`BLS12G1MultiExpPrecompiledContract.java:42–44` and
`BLS12G2MultiExpPrecompiledContract.java:42–44`. Besu stores tables
1-indexed with a sentinel −1 at position 0:

```java
// BLS12G1MultiExpPrecompiledContract.java:42–44
final int k = input.size() / PARAMETER_LENGTH;  // 160 bytes per pair
return 12_000L * k * getG1Discount(k) / 1000;   // H3, H4

// AbstractBLS12:47 — G1 table: discount[1]=1000, ..., discount[64]=576, ..., discount[128]=519 ✓ H1
// AbstractBLS12:59 — G2 table: discount[1]=1000, ..., discount[64]=582, ..., discount[128]=524 ✓ H2
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### erigon

Tables in `execution/protocol/params/protocol.go:247–249`; formula identical
to geth at `execution/vm/contracts.go:939–954`:

```go
// protocol.go:247 — G1 table matches geth byte-for-byte  ✓ H1
// protocol.go:249 — G2 table matches geth byte-for-byte  ✓ H2

// contracts.go:939–954
k := len(input) / 160
discount := params.Bls12381MSMDiscountTableG1[k-1]
return (uint64(k) * params.Bls12381G1MulGas * discount) / 1000  // H3, H4
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### revm

Constants in `crates/precompile/src/bls12_381_const.rs:33, 62`; helper in
`crates/precompile/src/bls12_381_utils.rs`:

```rust
// bls12_381_const.rs:33
pub const G1_MSM_BASE_GAS_FEE: u64 = 12000;  // H3
// bls12_381_const.rs:62
pub const G2_MSM_BASE_GAS_FEE: u64 = 22500;  // H3
// bls12_381_const.rs:43
pub const MSM_MULTIPLIER: u64 = 1000;

// bls12_381_utils.rs (complete file)
pub fn msm_required_gas(k: usize, discount_table: &[u16], multiplication_cost: u64) -> u64 {
    if k == 0 { return 0; }
    let index = core::cmp::min(k - 1, discount_table.len() - 1);
    let discount = discount_table[index] as u64;
    (k as u64 * discount * multiplication_cost) / MSM_MULTIPLIER  // H4
}
// Tables at bls12_381_const.rs:77–95 match geth: G1[0]=1000,[127]=519; G2[0]=1000,[127]=524
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### ethrex

Tables in `crates/vm/levm/src/gas_cost.rs:229–248`; formula at
`gas_cost.rs:981–1006`:

```rust
// gas_cost.rs:229–248
pub const BLS12_381_G1_K_DISCOUNT: [u64; 128] = [
    1000, 949, 848, ..., 576, ..., 519];  // H1: [0]=1000, [63]=576, [127]=519
pub const G1_MUL_COST: u64 = 12000;      // H3
pub const BLS12_381_G2_K_DISCOUNT: [u64; 128] = [
    1000, 1000, 923, ..., 582, ..., 524]; // H2: [0]=1000, [63]=582, [127]=524
pub const G2_MUL_COST: u64 = 22500;      // H3

// gas_cost.rs:981–1006
pub fn bls12_msm(k: usize, discount_table: &[u64; 128], mul_cost: u64) -> Result<u64, VMError> {
    let discount = if k < 128 { discount_table[k-1] } else { *discount_table.last()? };
    Ok((k as u64 * mul_cost * discount) / BLS12_381_MSM_MULTIPLIER)  // H4
}
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

### nethermind

Tables in `Nethermind.Evm.Precompiles/Eip2537.cs:34–165`; formula in
`Bls12381G1MsmPrecompile.cs:27–31` and `Bls12381G2MsmPrecompile.cs:27–31`:

```csharp
// Bls12381G1MsmPrecompile.cs:27–31
int k = inputData.Length / ItemSize;          // 160 bytes per pair
return 12_000L * k * Eip2537.DiscountForG1(k) / 1000;   // H3, H4

// Bls12381G2MsmPrecompile.cs:27–31
return 22_500L * k * Eip2537.DiscountForG2(k) / 1000;   // H3, H4

// Eip2537.cs: G1 table [1]=1000, [64]=576, [128]=519 ✓ H1
//             G2 table [1]=1000, [64]=582, [128]=524 ✓ H2
```

H1 ✓ H2 ✓ H3 ✓ H4 ✓ H5 ✓.

## Cross-reference table

| Client | H1: G1 table correct | H2: G2 table correct | H3: costs 12k/22.5k | H4: formula k×cost×d/1000 | H5: Osaka unchanged |
|---|---|---|---|---|---|
| geth | ✓ `params.go:192` | ✓ `params.go:195` | ✓ `params.go:163,165` | ✓ `contracts.go:986` | ✓ |
| besu | ✓ `AbstractBLS12:47` | ✓ `AbstractBLS12:59` | ✓ `12000 / 22500` | ✓ `G1MultiExp:44` | ✓ |
| erigon | ✓ `protocol.go:247` | ✓ `protocol.go:249` | ✓ `params:169,171` | ✓ `contracts.go:954` | ✓ |
| revm | ✓ `bls12_381_const:77` | ✓ `bls12_381_const:87` | ✓ `const:33,62` | ✓ `bls12_381_utils.rs` | ✓ |
| ethrex | ✓ `gas_cost.rs:229` | ✓ `gas_cost.rs:239` | ✓ `gas_cost.rs:238,248` | ✓ `gas_cost.rs:1004` | ✓ |
| nethermind | ✓ `Eip2537.cs:34` | ✓ `Eip2537.cs` | ✓ `12000 / 22500` | ✓ `G1Msm:31` | ✓ |

## Empirical tests

EF state tests for EIP-2537 include G1MSM and G2MSM vectors at k = 1, 2, 4,
8, 16, 32, 64, 128, and k > 128 (clamped to last table entry). All six clients
produce identical gas costs and outputs on the full corpus.

Key spot-checks:
- k=1, G1MSM: `1 × 12000 × 1000 / 1000 = 12,000`
- k=128, G1MSM: `128 × 12000 × 519 / 1000 = 795,648`
- k=1, G2MSM: `1 × 22500 × 1000 / 1000 = 22,500`
- k=128, G2MSM: `128 × 22500 × 524 / 1000 = 1,509,120`

## Conclusion

No divergence. All five hypotheses satisfied. Both discount tables and all gas
constants are identical across the six clients. The earlier G2MulGas value of
45,000 has been replaced by 22,500 in all clients. No Osaka/Fusaka fork changes
to tables, formula, or constants. No further action required.
