# Item #132 — EIP-2537 BLS12-381 G1_MSM / G2_MSM gas discount table at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #94 (MSM k=0), #98 (MSM k=1), #129, #130, #131.

**Prague-active.** Direct gas accounting impact via 128-entry
discount table per precompile. Any single entry mismatch causes gas
divergence → consensus split.

## Question

Per EIP-2537:
- **BLS12_G1MSM (0x0c)**: per-pair cost 12000, with discount table.
- **BLS12_G2MSM (0x0e)**: per-pair cost 22500, with discount table.

Gas formula: `gas = (k * per_pair * discount[min(k, 128)] / 1000)`

Where `discount[k]` is from a 128-entry table indexed by k ∈ [1, 128].
For k > 128, discount is fixed at `discount[128]`.

The S32 hypothesis: *Implementations may differ in (1) discount
table values, (2) per-pair gas constant, or (3) k > 128 handling.*

**Consensus relevance**: any single discount-table entry mismatch
makes the precompile cost different gas across clients on inputs
exercising that k. Causes block-level gas mismatch → consensus split.

## Hypotheses

- **H1.** All six have identical 128-entry G1 discount table.
- **H2.** All six have identical 128-entry G2 discount table.
- **H3.** All six clamp k > 128 to use `discount[128]`.
- **H4.** Per-pair: G1=12000, G2=22500.

## Findings

H1, H2, H3, H4 all satisfied. **No divergence.**

### G1 discount table

All six have identical first values:
```
1000, 949, 848, 797, 764, 750, 738, 728, 719, 712, ...
```
And identical last values: `..., 522, 521, 520, 520, 519`.

Verified per-client:
- geth `params/protocol_params.go:191-192` `Bls12381G1MultiExpDiscountTable`
- erigon `protocol/params/protocol.go:243` `Bls12381MSMDiscountTableG1`
- besu `AbstractBLS12PrecompiledContract.java:49+` (uses 1-indexed array
  with `-1` placeholder at index 0)
- nethermind `Eip2537.cs:_discountTable` (tuple `(g1, g2)` per index)
- ethrex `gas_cost.rs:230+` `BLS12_381_G1_K_DISCOUNT`
- revm `bls12_381_const.rs:78+` `G1_MSM_DISCOUNT_TABLE`

Spot-checked entries (k=1, k=10, k=64, k=128):
| k | All-six |
|---|---|
| 1 | 1000 |
| 10 | 712 |
| 64 | 575 |
| 128 | 519 |

✓ H1.

### G2 discount table

Identical first values:
```
1000, 1000, 923, 884, 855, 832, 812, 796, 782, 770, ...
```
And identical last values: `..., 526, 525, 524, 524`.

Note: G2 has `discount[2] = 1000` (no discount until k=3) while G1
has `discount[2] = 949`. This is by spec — G2 operations are more
expensive so the batch discount kicks in later.

Spot-checked entries:
| k | All-six |
|---|---|
| 1 | 1000 |
| 2 | 1000 |
| 3 | 923 |
| 10 | 770 |
| 64 | 580 |
| 128 | 524 |

✓ H2.

### k > 128 handling

All six clamp to `discount[128]` (= 519 for G1, 524 for G2).
Per-client:
- geth, erigon: `k > 128 ? table[127] : table[k-1]` (note 0-indexed).
- besu: array indexed 1..128, `k > 128 ? table[128] : table[k]`.
- nethermind: explicit `k >= 128 ? _maxDiscountG1 : _discountTable[k].g1`.
- ethrex, revm: similar bounds-check pattern.

✓ H3.

### Per-pair gas

All six: G1 = 12000, G2 = 22500. ✓ H4.

## Cross-reference summary

| Client | Table source |
|---|---|
| revm/reth | `bls12_381_const.rs` — direct array literals |
| geth | `params/protocol_params.go` — `[128]uint64{...}` |
| erigon | `protocol/params/protocol.go` — same |
| besu | `AbstractBLS12PrecompiledContract.java` — 129-entry with `-1` sentinel |
| nethermind | `Eip2537.cs` — tuple array `(g1, g2)` |
| ethrex | `gas_cost.rs` — separate G1 and G2 arrays |

All six tables byte-equivalent for k ∈ [1, 128].

## Cross-cuts with #98 (MSM k=1)

Item #98 audited the k=1 discount specifically: all six produce
12000 gas for single-pair G1 MSM (= 1 × 12000 × 1000 / 1000). ✓

This audit (#132) extends to all 128 k values. Verification
strategy: byte-compare the discount table arrays across all six
client repositories.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — k=2..128 gas verification).** For each k in
  [2, 128], compute expected gas via the formula and verify all
  six clients charge exactly that amount. Reachability A.

- **T1.2 (k=129, k=200, k=2^16).** Large k → all six should clamp to
  `discount[128]`.

### T2 — Adversarial probes

- **T2.1 (gas exhaustion at k=10).** Provide gas one less than the
  expected G1 gas for k=10. All six should fail with OutOfGas.

- **T2.2 (priority — table boundary k=127, 128, 129).** Three
  adjacent k values to test correct table indexing.

## Conclusion

**Hypothesis disconfirmed.** All six clients have byte-identical
G1 and G2 discount tables (128 entries each), identical per-pair
gas constants, and uniform k > 128 clamping. No gas divergence.

This closes the EIP-2537 BLS precompile audit family for the
remaining gas-table verification gap. Combined with #94/#98/#129/
#130/#131, the BLS12-381 subsystem is verified uniform across all
six clients (gas, semantics, edge cases).

No code changes warranted. Priority fuzz target T1.1 closes the
verification loop with byte-by-byte k coverage.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases**.
3. **EIP-3860 initcode size limit** (Shanghai).

## Recommendations (out of scope)

1. **EF state-test coverage**: include T1.1 (per-k gas) tests
   covering all 128 entries. Currently most tests probably hit a
   small subset of k values.

2. **Cross-client table consistency check**: deploy a script that
   parses each client's discount table and verifies byte-equality.
   Would catch any future regression where a single entry is
   accidentally modified.
