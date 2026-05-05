---
status: final
impact: none
last_update: 2026-05-05
builds_on: []
eips: [EIP-152]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 42: BLAKE2f malformed final-flag gas path

## Summary

EIP-152 specifies that BLAKE2F (precompile `0x09`) takes 213 bytes of input,
the last byte being a final-block flag that **must** be `0` or `1`. The
question is what happens when the input length is exactly 213 but the last
byte is some other value (e.g. `0xFF`): different clients quote different
gas costs at the precompile-interface layer (some return `0`, some return
`rounds * F_ROUND` and reject only inside `Run`), so on its face this looks
like a divergent-gas, divergent-receipt fork candidate. After re-checking
the call-site behaviour in current source: every client treats an
invalid-final-flag BLAKE2F call as a non-revert precompile failure, and
every client's call-site burns *all* forwarded gas on a non-revert
precompile failure — the precompile-interface gas quote does not become
observable. No consensus divergence. Osaka leaves BLAKE2F unchanged
(precompile registration `0x09 → blake2F{}` is identical at PRAGUE and
OSAKA).

## Question

For a call to BLAKE2F (`0x09`) with `len(input) == 213` and `input[212]
∉ {0, 1}`:

  1. What gas does the precompile-interface layer quote?
  2. What gas does the actual call-site charge against the parent frame?
  3. Are receipts (gas-used, status, return data) observably identical
     across all six clients?

A divergence in (3) would be consensus-grade. A divergence in (1) without a
matching divergence in (3) is a structural difference but not a fork.

## Hypotheses

- **H1.** Some clients quote `RequiredGas = 0` for the malformed input
  (besu, nethermind), while others compute `gas_used = rounds * F_ROUND`
  before validating the final flag (geth, erigon, revm, ethrex).
- **H2.** Regardless of the quoted cost, every client's call-site reports
  the BLAKE2F call as a non-revert precompile failure and consumes the
  *full forwarded gas* (no remaining gas returned to the parent frame).
- **H3.** Tx-level `gasUsed` is therefore identical across all six clients
  for the same malformed-input call.
- **H4.** Osaka does not change BLAKE2F's precompile registration, gas
  formula, or input validation.

## Findings

### geth

`core/vm/contracts.go:854–913` (`blake2F`):

```go
// core/vm/contracts.go:856–863
func (c *blake2F) RequiredGas(input []byte) uint64 {
    // If the input is malformed, we can't calculate the gas, return 0 and let the
    // actual call choke and fault.
    if len(input) != blake2FInputLength {
        return 0
    }
    return uint64(binary.BigEndian.Uint32(input[0:4]))
}
```

For a 213-byte input, `RequiredGas` returns `rounds` (4-byte BE prefix);
the final-flag byte is *not* checked at this layer. The validation lives in
`Run`:

```go
// core/vm/contracts.go:876–883
func (c *blake2F) Run(input []byte) ([]byte, error) {
    // Make sure the input is valid (correct length and final flag)
    if len(input) != blake2FInputLength {
        return nil, errBlake2FInvalidInputLength
    }
    if input[212] != blake2FNonFinalBlockBytes && input[212] != blake2FFinalBlockBytes {
        return nil, errBlake2FInvalidFinalFlag
    }
    ...
}
```

`RunPrecompiledContract` (`core/vm/contracts.go:265–282`) charges the quoted
cost first, then runs:

```go
// core/vm/contracts.go:265–282
func RunPrecompiledContract(stateDB StateDB, p PrecompiledContract, address common.Address, input []byte, gas GasBudget, logger *tracing.Hooks, rules params.Rules) (ret []byte, remaining GasBudget, err error) {
    gasCost := p.RequiredGas(input)
    prior, ok := gas.Charge(GasCosts{RegularGas: gasCost})
    if !ok {
        gas.Exhaust()
        return nil, gas, ErrOutOfGas
    }
    ...
    output, err := p.Run(input)
    return output, gas, err
}
```

When `Run` returns `errBlake2FInvalidFinalFlag` (a non-revert error),
`EVM.Call` (`core/vm/evm.go:317–323`) treats this as
`err != ErrExecutionReverted` and calls `gas.Exhaust()` — burning all
remaining call gas. So the observable behaviour is: full forwarded call gas
consumed, top-level `status = 0`. H1 ✓ (quotes `rounds`), H2 ✓.

Osaka precompile set (`core/vm/contracts.go:152–169`) registers the same
`blake2F{}` at `0x09`. H4 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/precompile/BLAKE2BFPrecompileContract.java:53–84`:

```java
// BLAKE2BFPrecompileContract.java:53–68
@Override
public long gasRequirement(final Bytes input) {
  if (input.size() != MESSAGE_LENGTH_BYTES) {
    // Input is malformed, we can't read the number of rounds.
    // Precompile can't be executed, so we set its price to 0.
    return 0L;
  }
  if ((input.get(212) & 0xFE) != 0) {
    // Input is malformed, F value can be only 0 or 1
    return 0L;
  }

  final byte[] roundsBytes = copyOfRange(input.toArrayUnsafe(), 0, 4);
  final BigInteger rounds = new BigInteger(1, roundsBytes);
  return rounds.longValueExact();
}
```

```java
// BLAKE2BFPrecompileContract.java:70–84
@Override
public PrecompileContractResult computePrecompile(
    final Bytes input, @NotNull final MessageFrame messageFrame) {
  if (input.size() != MESSAGE_LENGTH_BYTES) {
    return PrecompileContractResult.halt(
        null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
  }
  if ((input.get(212) & 0xFE) != 0) {
    return PrecompileContractResult.halt(
        null, Optional.of(ExceptionalHaltReason.PRECOMPILE_ERROR));
  }
  ...
}
```

H1 (other branch): besu quotes `0` when the final flag is invalid (the
`(input.get(212) & 0xFE) != 0` predicate). `computePrecompile` halts with
`PRECOMPILE_ERROR`, which `MessageCallProcessor` treats as a failed
precompile call — no remaining gas refund (consistent with all other
clients' "non-revert precompile error → burn all forwarded gas" semantic).
H2 ✓. The Osaka EVM builder in `MainnetEVMs` registers the same
`BLAKE2BFPrecompileContract` at `0x09`. H4 ✓.

### erigon

`execution/vm/contracts.go:826–885`:

```go
// execution/vm/contracts.go:828–835
func (c *blake2F) RequiredGas(input []byte) uint64 {
    // If the input is malformed, we can't calculate the gas, return 0 and let the
    // actual call choke and fault.
    if len(input) != blake2FInputLength {
        return 0
    }
    return uint64(binary.BigEndian.Uint32(input[0:4]))
}

...

// execution/vm/contracts.go:848–855
func (c *blake2F) Run(input []byte) ([]byte, error) {
    if len(input) != blake2FInputLength {
        return nil, errBlake2FInvalidInputLength
    }
    if input[212] != blake2FNonFinalBlockBytes && input[212] != blake2FFinalBlockBytes {
        return nil, errBlake2FInvalidFinalFlag
    }
    ...
}
```

Bit-for-bit identical to geth's logic; even the constants and error names
match. Erigon's `RunPrecompiledContract` (`execution/vm/contracts.go:304+`)
mirrors geth's pattern. H1 ✓ (quotes `rounds`), H2 ✓, H4 ✓ — Osaka
precompile set in the same file registers `&blake2F{}` at `0x09`.

### revm

`crates/precompile/src/blake2/mod.rs:85–134`:

```rust
// crates/precompile/src/blake2/mod.rs:85–102
pub fn run(input: &[u8], gas_limit: u64) -> EthPrecompileResult {
    if input.len() != INPUT_LENGTH {
        return Err(PrecompileHalt::Blake2WrongLength);
    }

    // Parse number of rounds (4 bytes)
    let rounds = u32::from_be_bytes(input[..4].try_into().unwrap());
    let gas_used = rounds as u64 * F_ROUND;
    if gas_used > gas_limit {
        return Err(PrecompileHalt::OutOfGas);
    }

    // Parse final block flag
    let f = match input[212] {
        0 => false,
        1 => true,
        _ => return Err(PrecompileHalt::Blake2WrongFinalIndicatorFlag),
    };
    ...
    Ok(EthPrecompileOutput::new(gas_used, out.into()))
}
```

revm's precompile contract is gas-limit-driven (not RequiredGas-driven):
the precompile is handed `gas_limit` (= forwarded call gas), it computes
`gas_used = rounds * F_ROUND`, refuses if it exceeds the limit, then
checks the final flag. On `Blake2WrongFinalIndicatorFlag` the result is
`PrecompileHalt::*`, which the call-site converts to
`InstructionResult::PrecompileError` and unwinds the frame **without**
returning remaining gas — same observable end-state. H1 ✓ (quotes
`rounds * F_ROUND` had it succeeded), H2 ✓.

The Osaka spec inherits Cancun's precompile set; revm's `Precompiles` map
registers `Blake2F` at `0x09` for both PRAGUE and OSAKA via
`Precompiles::new(PrecompileSpecId::from_spec_id(spec))`. H4 ✓.

### ethrex

`crates/vm/levm/src/precompiles.rs:863–904`:

```rust
// crates/vm/levm/src/precompiles.rs:863–904
pub fn blake2f(
    calldata: &Bytes,
    gas_remaining: &mut u64,
    _fork: Fork,
    crypto: &dyn Crypto,
) -> Result<Bytes, VMError> {
    if calldata.len() != 213 {
        return Err(PrecompileError::ParsingInputError.into());
    }

    let mut calldata = calldata.slice(0..213);

    let rounds = calldata.get_u32();

    let gas_cost = u64::from(rounds) * BLAKE2F_ROUND_COST;
    increase_precompile_consumed_gas(gas_cost, gas_remaining)?;

    ...

    let f = calldata.get_u8();
    if f != 0 && f != 1 {
        return Err(PrecompileError::ParsingInputError.into());
    }
    let f = f == 1;
    ...
}
```

ethrex deducts `rounds * BLAKE2F_ROUND_COST` from `gas_remaining` *before*
validating the final-flag byte (line 877–878). When the flag check fails
later (line 894–896) the function returns `PrecompileError::ParsingInputError`
which `handle_precompile_result` upstream classifies as an exceptional
revert (`gas_used = gas_limit`) — the partial gas deduction is overridden
by the full-call-gas burn at the call frame level. H1 ✓ (quotes
`rounds * BLAKE2F_ROUND_COST` partially), H2 ✓.

H4 ✓: precompile registration at `crates/vm/levm/src/precompiles.rs:140`
(BLAKE2F constant) is unchanged through Osaka; the table at line 320 maps
`0x09 → blake2f` for every fork ≥ Istanbul.

### nethermind

`src/Nethermind/Nethermind.Evm.Precompiles/Blake2FPrecompile.cs:39–80`:

```csharp
// Blake2FPrecompile.cs:39–52
public long DataGasCost(ReadOnlyMemory<byte> inputData, IReleaseSpec _)
{
    if (inputData.Length != RequiredInputLength)
        return 0;

    byte finalBlock = inputData.Span[212];

    if (finalBlock != 0 && finalBlock != 1)
        return 0;

    uint rounds = BinaryPrimitives.ReadUInt32BigEndian(inputData[..4].Span);

    return rounds;
}
```

```csharp
// Blake2FPrecompile.cs:54–80
public partial Result<byte[]> Run(ReadOnlyMemory<byte> inputData, IReleaseSpec _);

[MethodImpl(MethodImplOptions.AggressiveInlining)]
private static bool TryPrepareInput(
    ReadOnlyMemory<byte> inputData,
    out ReadOnlySpan<byte> inputSpan,
    out Result<byte[]> result)
{
    inputSpan = inputData.Span;

    if (inputData.Length != RequiredInputLength)
    {
        result = Errors.InvalidInputLength;
        return false;
    }

    byte finalBlock = inputSpan[212];

    if (finalBlock != 0 && finalBlock != 1)
    {
        result = Errors.InvalidFinalBlockFlag;
        return false;
    }

    result = default;
    return true;
}
```

H1 (other branch): nethermind's `DataGasCost` returns `0` when the final
flag is invalid (line 47), matching besu's behaviour. `Run` then returns
`Errors.InvalidFinalBlockFlag`, which `ExecutePrecompile` classifies as a
non-revert precompile error and consumes the full forwarded gas at the
call site. H2 ✓. Nethermind has no Osaka-specific override that changes
this precompile. H4 ✓.

## Cross-reference table

| Client | H1: quoted gas on invalid flag | H2: call-site burns full forwarded gas | H3: tx-level gasUsed | H4: Osaka unchanged |
|---|---|---|---|---|
| geth | `rounds` (final-flag not checked at quote layer) | ✓ `EVM.Call → gas.Exhaust()` on non-revert error | ✓ identical | ✓ |
| besu | `0` (final-flag checked in `gasRequirement`) | ✓ `MessageCallProcessor` halts via `PRECOMPILE_ERROR` | ✓ identical | ✓ |
| erigon | `rounds` (bit-for-bit identical to geth) | ✓ same as geth | ✓ identical | ✓ |
| revm | `rounds * F_ROUND` (computed before flag check inside `run`) | ✓ `PrecompileHalt::*` → no remaining-gas return | ✓ identical | ✓ |
| ethrex | `rounds * BLAKE2F_ROUND_COST` deducted before flag check; overridden by `gas_used = gas_limit` on error | ✓ `handle_precompile_result` exceptional revert | ✓ identical | ✓ |
| nethermind | `0` (final-flag checked in `DataGasCost`) | ✓ `Run` returns `InvalidFinalBlockFlag` → full gas burn | ✓ identical | ✓ |

## Empirical tests

State-test fixture for differential confirmation:

  * **Pre-state**: contract `C` deploys initcode that issues
    `STATICCALL(GAS, 0x09, in, 213, out, 64)` with `in` = 4 BE bytes of
    `rounds = 1000` || 64 zero bytes (h) || 128 zero bytes (m) || 16 zero
    bytes (t) || single byte `0xFF` (invalid flag). Forwarded call gas =
    `100000`.
  * **Expected on every client**: the inner CALL returns `0` (failure);
    the outer frame observes `gas_used = 100000` for the call (full burn
    of the forwarded gas); top-level tx receipt `status = 1` (the outer
    call still succeeds — only the precompile sub-call failed); receipts
    `cumulativeGasUsed` identical across all six clients.

EELS state tests under `prague/eip152_blake2f` cover the "invalid-input
length" case; the malformed-final-flag-with-correct-length case is covered
by the upstream EELS regression suite for blake2 (variants of
`test_invalid_blake2f_input` parameterized on `final_indicator`).

## Conclusion

No divergence. The clients fall into two structural camps for the
precompile-interface gas quote (geth/erigon/revm/ethrex compute and partly
charge `rounds`-derived gas; besu/nethermind quote `0`), but every client's
EVM frame layer treats an invalid-final-flag BLAKE2F call as a non-revert
precompile failure that consumes all forwarded gas. Tx-level `gasUsed`
therefore agrees. Osaka does not modify BLAKE2F's precompile registration
or gas formula. No further audit action.
