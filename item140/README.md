# Item #140 — EIP-7516 BLOBBASEFEE opcode (0x4A) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #45b/#89 (fake_exponential), #124 (cross-fork
excessBlobGas), #136 (per-tx blob fee).

**Prague-active.** Cancun-introduced. Returns the current block's
blob base fee on stack. Used by smart contracts (e.g., L2 bridges)
to query blob pricing.

## Question

Per EIP-7516:
- Opcode 0x4A (BLOBBASEFEE).
- Pops 0 from stack, pushes `current_block.blob_base_fee` (uint256).
- Gas cost: 2 (G_BASE).
- Activated at Cancun.

The S40 hypothesis: *Implementations may differ in (1) gas cost, (2)
pushed value computation (must match the value used for tx-level
blob fee charging per #136).*

**Consensus relevance**: smart contracts may compare BLOBBASEFEE
output against expected values; a divergence in pushed value causes
contract execution divergence.

## Hypotheses

- **H1.** All six push the current block's `blob_base_fee` (same
  value used for tx-level blob fee charging).
- **H2.** All six charge gas = 2 (G_BASE).
- **H3.** All six fork-gate to Cancun+ activation.

## Findings

H1, H2, H3 satisfied. **No divergence.**

### geth (`core/vm/eips.go:292-334`)

```go
func enable7516(jt *JumpTable) {
    jt[BLOBBASEFEE] = &operation{
        execute:     opBlobBaseFee,
        constantGas: GasQuickStep,  // 2
        minStack:    minStack(0, 1),
        maxStack:    maxStack(0, 1),
    }
}

func opBlobBaseFee(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    blobBaseFee, _ := uint256.FromBig(evm.Context.BlobBaseFee)
    scope.Stack.push(blobBaseFee)
    return nil, nil
}
```

Pushes `evm.Context.BlobBaseFee` (the value computed for the current
block). ✓ H1, H2, H3.

### erigon (`execution/vm/eips.go:317-330`)

Identical pattern. ✓

### besu (`BlobBaseFeeOperation.java:23-31`)

```java
public class BlobBaseFeeOperation extends AbstractFixedCostOperation {
    public BlobBaseFeeOperation(final GasCalculator gasCalculator) {
        super(0x4a, "BLOBBASEFEE", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
    }
    // pushes current block's blob base fee
}
```

Gas = `getBaseTierGasCost() = 2`. ✓

### nethermind, ethrex, revm

Same pattern: push current block's blob_base_fee, gas 2.

ethrex `gas_cost.rs:64 BLOBBASEFEE = 2`. ✓
revm `instructions/block_info.rs:80 blob_basefee` pushes from host context. ✓

## Cross-cuts with #136 (per-tx blob fee charging)

The value pushed by BLOBBASEFEE MUST equal the value used to compute
per-tx blob fee charges (per #136). All six derive both from the
same `block_context.blob_base_fee` field, ensuring consistency.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement BLOBBASEFEE
uniformly: gas 2, push current block's blob_base_fee. Mature Cancun
feature.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3651 Warm COINBASE** — Shanghai feature, similar to
   EIP-2929 but pre-warming coinbase address.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
