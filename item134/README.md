# Item #134 — EIP-3860 initcode size limit and word gas cost at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Prague-active.** EIP-3860 introduced at Shanghai; still active at
Prague. Direct consensus impact via tx admission rejection (oversized
initcode rejected) and CREATE/CREATE2 opcode gas cost.

## Question

Per EIP-3860:
- `MAX_INITCODE_SIZE = 2 * MAX_CODE_SIZE = 2 * 24576 = 49152` bytes.
- `INITCODE_WORD_COST = 2` gas per 32-byte word of initcode.

The check fires:
1. **Tx admission**: contract-creation tx (`to == nil`) with
   `data.length > 49152` → reject.
2. **CREATE / CREATE2 opcode**: initcode size on stack > 49152 → revert.
3. **Gas accounting**: `numWords(initcode) * 2` added to intrinsic gas
   (for tx) and to opcode gas (for CREATE/CREATE2).

The S34 hypothesis: *Implementations may differ in (1) the constants,
(2) fork-gating (Shanghai+ activation), or (3) where the check fires
(tx admission vs opcode dispatch).*

**Consensus relevance**: oversized initcode admission allows blocks
containing such txs to be accepted by permissive clients while
rejected by strict clients → consensus split.

## Hypotheses

- **H1.** All six have `MAX_INITCODE_SIZE = 49152`.
- **H2.** All six have `INITCODE_WORD_COST = 2`.
- **H3.** All six fork-gate to Shanghai+ activation.
- **H4.** All six enforce at both tx admission AND CREATE/CREATE2
  opcode.
- **H5.** All six use `numWords = ceil(len / 32)` for the gas formula.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence.**

### geth (`params/protocol_params.go:47, 138-141` +
`core/state_transition.go:101-107, 505` + `core/vm/common.go:28-39`)

Constants:
```go
InitCodeWordGas    uint64 = 2  // line 47
MaxCodeSize             = 24576  // line 138
MaxInitCodeSize         = 2 * MaxCodeSize  // line 139 = 49152
```

Tx admission (state_transition.go:505):
```go
if err := vm.CheckMaxInitCodeSize(&rules, uint64(len(msg.Data))); err != nil {
    return ...
}
```

CheckMaxInitCodeSize (vm/common.go:28-39):
```go
func CheckMaxInitCodeSize(rules *params.Rules, size uint64) error {
    if rules.IsAmsterdam {
        if size > params.MaxInitCodeSizeAmsterdam { return error }
    } else if rules.IsShanghai {
        if size > params.MaxInitCodeSize { return error }
    }
}
```

Intrinsic gas (state_transition.go:101-107):
```go
if isContractCreation && isEIP3860 {
    lenWords := toWordSize(dataLen)
    gas += lenWords * params.InitCodeWordGas  // 2 per word
}
```

CREATE/CREATE2 opcode (vm/gas_table.go:324, 343): same
`CheckMaxInitCodeSize` invocation. ✓ H1, H2, H3, H4, H5.

### erigon (`execution/protocol/params/protocol.go:50, 141-143` +
`execution/vm/common.go:116-122`)

Same constants:
```go
InitCodeWordGas    uint64 = 2
MaxInitCodeSize           = 2 * MaxCodeSize  // = 49152
MaxInitCodeSizeAmsterdam  = 2 * MaxCodeSizeAmsterdam  // EIP-7954
```

`CheckMaxInitCodeSize(size, eip3860, eip7954)`: dispatches based on
fork flags. ✓ H1-H5.

### besu (`evm/.../EvmSpecVersion.java:105-132` +
`gascalculator/ShanghaiGasCalculator.java:22, 45`)

```java
int MAX_INITCODE_SIZE_SHANGHAI = 0xC000;  // = 49152
private static final long INIT_CODE_COST = 2L;  // per word

@Override
public long initcodeCost(final int initCodeLength) {
    return numWords(initCodeLength) * INIT_CODE_COST;
}
```

The size limit is per-fork in `EvmSpecVersion`. The gas cost is
per-fork in `ShanghaiGasCalculator`. Tx admission and CREATE opcode
both invoke these. ✓ H1, H2, H3, H4, H5.

### nethermind (`Nethermind.Core/Specs/IReleaseSpecExtensions.cs:15` +
`GasCostOf.cs:57` + `EvmInstructions.Create.cs:118` +
`TransactionProcessor.cs:460`)

```csharp
public long MaxInitCodeSize => 2 * spec.MaxCodeSize;  // = 49152
public const long InitCodeWord = 2;  // per-word gas
```

Tx admission (TransactionProcessor.cs:460):
```csharp
TraceLogInvalidTx(tx, $"CREATE_TRANSACTION_SIZE_EXCEEDS_MAX_INIT_CODE_SIZE {tx.DataLength} > {spec.MaxInitCodeSize}");
```

CREATE opcode (EvmInstructions.Create.cs:118):
```csharp
if (initCodeLength > spec.MaxInitCodeSize) { return error }
```

✓ H1, H2, H3, H4, H5.

### ethrex (`crates/vm/levm/src/constants.rs:30-43` +
usage in opcode/tx admission)

```rust
pub const MAX_CODE_SIZE: u64 = 0x6000;  // = 24576
pub const INIT_CODE_MAX_SIZE: usize = 49152;  // EIP-3860
pub const AMSTERDAM_MAX_CODE_SIZE: u64 = 0x8000;
pub const AMSTERDAM_INIT_CODE_MAX_SIZE: usize = 2 * AMSTERDAM_MAX_CODE_SIZE as usize;
// ...
pub const INIT_CODE_WORD_COST: U256 = U256([2, 0, 0, 0]);
```

ethrex separately defines Shanghai/Amsterdam constants. ✓ H1-H5.

### revm (`crates/primitives/src/eip3860.rs:10` +
`crates/primitives/src/eip7907.rs:8`)

```rust
// eip3860.rs:
pub const MAX_INITCODE_SIZE: usize = 2 * eip170::MAX_CODE_SIZE;  // = 49152

// eip7907.rs:
pub const MAX_INITCODE_SIZE: usize = 0x12000;  // = 73728 (future fork)
```

revm has both EIP-3860 (Shanghai/Prague) and EIP-7907 (future)
constants. Per-fork dispatch selects correctly. ✓ H1-H5.

## Cross-reference table

| Client | Constant location | Value | Per-word cost |
|---|---|---|---|
| revm/reth | `eip3860::MAX_INITCODE_SIZE` | 49152 | 2 |
| geth | `params.MaxInitCodeSize = 2 * MaxCodeSize` | 49152 | 2 |
| erigon | `params.MaxInitCodeSize` | 49152 | 2 |
| besu | `EvmSpecVersion.MAX_INITCODE_SIZE_SHANGHAI = 0xC000` | 49152 | 2 |
| nethermind | `spec.MaxInitCodeSize = 2 * spec.MaxCodeSize` | 49152 | 2 |
| ethrex | `INIT_CODE_MAX_SIZE = 49152` | 49152 | 2 |

All six byte-equivalent. ✓

## Cross-cuts with #93 (EIP-7623 floor on type-4 calldata)

EIP-7623 (Prague) floor cost calculation includes calldata data
tokens. For contract-creation transactions, the calldata IS the
initcode. So:
- EIP-3860: charges `2 * numWords(initcode)` for initcode-as-data.
- EIP-7623: charges floor based on tokens (zero/non-zero) per byte.

These two costs apply IN ADDITION to base intrinsic (21000 +
calldata bytes). All six clients sum correctly.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — contract-creation tx with 49151 bytes initcode).**
  Just under the limit. All six accept.

- **T1.2 (priority — contract-creation tx with 49153 bytes initcode).**
  One over the limit. All six reject with MaxInitCodeSizeExceeded.

- **T1.3 (CREATE opcode with size = 49152 on stack).** At limit;
  accept. CREATE2 same.

- **T1.4 (CREATE opcode with size = 49153).** Over limit; revert.

### T2 — Adversarial probes

- **T2.1 (gas exhaustion at exact word count).** Initcode of
  N words consumes exactly `N * 2` gas. Provide gas one less; OOG.

- **T2.2 (size = 0).** Empty initcode (CREATE without code). All six
  accept; no gas charge.

- **T2.3 (size = 32).** One word; gas = 2.

- **T2.4 (size = 33).** One word + 1 byte → `numWords = 2` →
  gas = 4. All six match.

## Adjacent consensus-critical paths flagged

1. **EIP-7954 (Amsterdam) MaxCodeSize/MaxInitCodeSize increase**:
   future fork. Verify all six dispatch correctly when activated.

2. **EIP-7907 (revm-only?)**: future proposal. Currently only
   present in revm's constants. Other clients may add when EIP
   advances.

3. **CREATE/CREATE2 with truncated calldata**: edge case where
   stack-supplied length is larger than memory contains. Different
   from this audit (about size limit) but worth checking.

## Priority fuzz targets

1. **T1.2 (49153 bytes — just over limit)** — strongest
   verification of H1.

2. **T2.4 (33 bytes → 2 words → 4 gas)** — verifies word-rounding
   uniform.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement EIP-3860
uniformly:
- `MAX_INITCODE_SIZE = 49152` constant.
- `INITCODE_WORD_COST = 2` per-word gas.
- Fork-gated to Shanghai+ activation.
- Enforced at both tx admission AND CREATE/CREATE2 opcode.
- `numWords = ceil(len/32)` rounding uniform.

This is a mature, well-tested feature (Shanghai-introduced, ~2
years live on mainnet at Prague timing). No divergences detected.

No code changes warranted. EIP-3860 is included in the BLS-style
"mature subsystem" pattern — uniformly implemented because:
1. Single global constant (49152), no per-fork variation through Prague.
2. Single per-word gas (2), no per-fork variation.
3. Test vectors widely shared since Shanghai.

## Adjacent untouched Prague-active consensus paths

1. **EIP-2935 history storage layout** — system call output already
   audited (#90, #120); contract storage layout is contract-side, not
   EL-side.
2. **EIP-7251 consolidation request fee escalation** — contract-side.
3. **Tx-pool blob admission cap** — proposer-side.
4. **secp256k1 curve edge cases** — out of pure consensus.

## Recommendations (out of scope)

1. **EF state-test coverage**: T1.2 (49153 boundary) likely already
   covered. T2.4 (word-rounding edge) worth verifying.

2. **No client changes needed**: this is a uniform, well-tested
   feature.
