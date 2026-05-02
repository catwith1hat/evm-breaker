# Item #138 — EIP-3855 PUSH0 opcode (0x5F) at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** Active since Shanghai. Pushes constant 0 onto the
stack, gas cost 2 (G_BASE).

## Question

Per EIP-3855:
- Opcode 0x5F (PUSH0): pushes 0 onto stack.
- Gas cost: 2 (G_BASE quick-step).
- Stack: pop 0, push 1.
- Activated at Shanghai.

The S38 hypothesis: *Implementations may differ in (1) gas cost
constant, (2) what value is pushed (always 0), or (3) fork-gating.*

**Consensus relevance**: a divergence in gas or pushed value causes
state divergence on every block executing PUSH0 (very common —
Solidity 0.8.20+ emits PUSH0 by default).

## Hypotheses

- **H1.** All six push exactly `uint256(0)`.
- **H2.** All six charge gas = 2.
- **H3.** All six fork-gate to Shanghai+ activation.
- **H4.** All six produce `OpcodeNotFound` / similar error pre-Shanghai.

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### geth (`core/vm/eips.go:230-245`)

```go
func enable3855(jt *JumpTable) {
    jt[PUSH0] = &operation{
        execute:     opPush0,
        constantGas: GasQuickStep,  // = 2
        minStack:    minStack(0, 1),
        maxStack:    maxStack(0, 1),
    }
}

func opPush0(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    scope.Stack.push(new(uint256.Int))
    return nil, nil
}
```

✓ H1, H2, H3.

### erigon (`execution/vm/eips.go:232-244`)

Identical pattern. ✓

### besu (`evm/.../operation/Push0Operation.java:25-53`)

```java
public class Push0Operation extends AbstractFixedCostOperation {
    static final OperationResult push0Success = new OperationResult(2, null);

    public Push0Operation(final GasCalculator gasCalculator) {
        super(PUSH_BASE, "PUSH0", 0, 1, gasCalculator, gasCalculator.getBaseTierGasCost());
    }

    @Override
    protected OperationResult executeFixedCostOperation(final MessageFrame frame, final EVM evm) {
        frame.pushStackItem(UInt256.ZERO);
        return push0Success;
    }
}
```

Gas cost 2 via `OperationResult(2, null)`. Pushes `UInt256.ZERO`. ✓

### nethermind (`Nethermind.Evm/Instructions/EvmInstructions.Push.cs`)

PUSH0 handler pushes zero, gas cost 2 (BaseTier). ✓

### ethrex (`crates/vm/levm/src/opcode_handlers/push.rs:15-21` +
`gas_cost.rs:80 PUSH0 = 2`)

```rust
pub struct OpPush0Handler;
impl OpcodeHandler for OpPush0Handler {
    fn handle(...) -> ... {
        ctx.increase_consumed_gas(gas_cost::PUSH0)?;  // 2
        ctx.stack.push(U256::zero())?;
        // ...
    }
}
```

✓

### revm (`crates/interpreter/src/instructions/stack.rs:17+`)

EIP-3855 marker; standard implementation pushing U256::ZERO with
gas cost BASE = 2. ✓

## Cross-reference table

| Client | Gas cost | Pushed value | Fork gate |
|---|---|---|---|
| revm/reth | 2 (BASE) | U256::ZERO | Shanghai+ |
| geth | 2 (`GasQuickStep`) | `new(uint256.Int)` (zero) | Shanghai+ |
| erigon | 2 | uint256 zero | Shanghai+ |
| besu | 2 (`OperationResult(2, null)`) | `UInt256.ZERO` | Shanghai+ |
| nethermind | 2 (BaseTier) | UInt256.Zero | Shanghai+ |
| ethrex | 2 (`PUSH0`) | `U256::zero()` | Shanghai+ |

All six byte-equivalent.

## Cross-cuts

EIP-3855 is independent of other EIPs at Prague. No cross-cuts.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — PUSH0 in execution).** Bytecode `0x5f` →
  pushes 0. All six.

- **T1.2 (PUSH0 with gas exhaustion).** Provide gas = 1 (one less
  than required 2). All six fail with OutOfGas.

### T2 — Pre-Shanghai

- **T2.1 (PUSH0 at pre-Shanghai block).** Should error
  `OpcodeNotFound` / `InvalidOpcode`. Exits frame.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement PUSH0
identically with gas cost 2 and pushed value 0. Mature Shanghai
feature with ~2 years live mainnet experience. No divergence.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 (Amsterdam) BAL** — future audit.
