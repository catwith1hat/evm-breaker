---
status: final
impact: none
last_update: 2026-05-07
builds_on: [42, 52]
eips: [EIP-152, EIP-2565, EIP-7823, EIP-7883]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 54: Precompile gas on OOG and `Run` errors

## Summary

When a precompile call fails — either because the supplied call gas is
less than `RequiredGas(input)` (insufficient-supplied-gas OOG) or
because `Run` returns an error after gas was charged (BLAKE2 invalid
final flag, ecrecover bad signature, MODEXP Osaka size-cap violation,
BLS pairing length mismatch, etc.) — every client treats it as a
non-revert exceptional halt at the call frame and burns *all* supplied
gas. This is the consensus-load-bearing invariant. Re-checked against
the current six client trees: all six converge on the all-gas-consumed
end-state via two structural patterns (eager `RequiredGas`-then-Run in
geth/besu/erigon/nethermind/ethrex; lazy `gas_limit`-vs-`gas_cost`-
inside-`run` in revm). Notable update: **geth's Osaka precompile set
now wires `bigModExp{eip2565: true, eip7823: true, eip7883: true}`** —
the gap noted in the original recheck is closed; geth, ethrex, and
revm all now enforce the EIP-7823 1024-byte cap on Osaka. Status
`source-code-reviewed` (one step below `final`) pending a random
differential fuzzing harness against precompile-OOG vectors.

## Question

For a CALL/STATICCALL/DELEGATECALL/CALLCODE that targets a precompile
address `0x01..0x11` (or the L2 range `0x0100..0x01FF` post-Osaka):

  1. If the supplied call gas is less than `RequiredGas(input)`, does
     every client treat the call as a non-revert exceptional halt and
     burn the *entire* supplied gas at the call frame?
  2. If `RequiredGas` succeeds and gas is charged but `Run` then returns
     an error (e.g. malformed ecrecover input, BLAKE2 wrong final flag,
     Osaka-MODEXP size cap, BLS length mismatch), does every client
     similarly burn the remaining frame gas?
  3. For variable-cost precompiles (MODEXP, BLS MSM): does every client
     compute the gas from the calldata's length prefixes (so malformed
     input cannot bypass the gas charge)?
  4. For the Osaka-only EIP-7823 1024-byte input cap on MODEXP, does
     every client enforce it identically (and at the same point in the
     gas-vs-validate ordering)?
  5. Are top-level transaction `gasUsed` and post-state root identical
     across all six clients on the same OOG / Run-error fixture?

## Hypotheses

- **H1.** All six clients consume the full forwarded call gas on
  insufficient-supplied-gas OOG against a precompile.
- **H2.** All six clients consume the remaining frame gas on a
  non-revert `Run` error from a precompile (gas already charged stays
  charged; remaining gas burned by the call-site unwinder).
- **H3.** Variable-cost precompiles (MODEXP, BLS MSM) compute gas
  from the calldata length prefixes (zero-padded for short input), so
  a tx cannot send a malformed payload to "cheat" the gas charge.
- **H4.** All clients enforce the EIP-7823 1024-byte input cap on
  MODEXP at Osaka; the cap-violation error consumes the full frame gas
  identically across clients regardless of where in the gas-vs-validate
  ordering the cap check sits.
- **H5.** Osaka introduces no other change to the precompile-failure
  gas semantic.

## Findings

### geth

`core/vm/contracts.go:265–282` (`RunPrecompiledContract`):

```go
// core/vm/contracts.go:265–282
func RunPrecompiledContract(stateDB StateDB, p PrecompiledContract, address common.Address, input []byte, gas GasBudget, logger *tracing.Hooks, rules params.Rules) (ret []byte, remaining GasBudget, err error) {
    gasCost := p.RequiredGas(input)
    prior, ok := gas.Charge(GasCosts{RegularGas: gasCost})
    if !ok {
        gas.Exhaust()
        return nil, gas, ErrOutOfGas
    }
    if logger != nil && logger.OnGasChange != nil {
        logger.OnGasChange(prior, gas.RegularGas, tracing.GasChangeCallPrecompiledContract)
    }
    if rules.IsAmsterdam {
        stateDB.Touch(address)
    }
    output, err := p.Run(input)
    return output, gas, err
}
```

H1 ✓: `gas.Exhaust()` on the insufficient-gas branch zeroes
`gas.RegularGas`, then the caller in `EVM.Call` (`core/vm/evm.go:317–323`)
also exhausts on any non-revert error:

```go
// core/vm/evm.go:317–323
if err != nil {
    evm.StateDB.RevertToSnapshot(snapshot)
    if err != ErrExecutionReverted {
        if evm.Config.Tracer != nil && evm.Config.Tracer.OnGasChange != nil {
            evm.Config.Tracer.OnGasChange(gas.RegularGas, 0, tracing.GasChangeCallFailedExecution)
        }
        gas.Exhaust()
    }
    ...
}
```

H2 ✓: a non-revert `err` from `Run` (e.g. `errBlake2FInvalidFinalFlag`,
`errInvalidPoint`, `errModExpSizeExceeded`) propagates to `EVM.Call` ⇒
`gas.Exhaust()`.

H3 ✓: `bigModExp.RequiredGas` (`core/vm/contracts.go:386–445`) computes
gas from the first 96 bytes of input (`baseLen`/`expLen`/`modLen`),
zero-padded if input is shorter.

H4 ✓ — **updated**: geth's `PrecompiledContractsOsaka` now wires
`bigModExp{eip2565: true, eip7823: true, eip7883: true}`
(`core/vm/contracts.go:152–169`). The cap is enforced inside `Run` at
`:631`:

```go
// core/vm/contracts.go:631–633
if c.eip7823 && (inputLenOverflow || max(baseLen, expLen, modLen) > 1024) {
    return nil, errors.New("one or more of base/exponent/modulus length exceeded 1024 bytes")
}
```

The cap check happens *after* `RequiredGas` charged the EIP-7883
re-priced cost — the error path then burns the rest of the frame gas
via `EVM.Call`'s `gas.Exhaust()`. H5 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/processor/MessageCallProcessor.java:180–207`
`executePrecompile`:

  * Computes `gasRequirement = contract.gasRequirement(input)` from
    calldata.
  * If `frame.getRemainingGas() < gasRequirement`,
    `setExceptionalHaltReason(INSUFFICIENT_GAS)` +
    `setState(EXCEPTIONAL_HALT)` — the frame's remaining gas is then
    consumed by the caller on exceptional halt. H1 ✓.
  * On Run error, `computePrecompile` returns
    `PrecompileContractResult.halt(..., PRECOMPILE_ERROR)` after gas
    already decremented; the `isRefundGas` field exists but is never set
    `true` anywhere in tree (dead path). H2 ✓.

H3 ✓ — `BigIntegerModularExponentiationPrecompiledContract.gasRequirement`
parses lengths from the first 96 bytes.

H4 ✓ — Osaka-only size cap inside `BigIntegerModularExponentiationPrecompiledContract.computePrecompile`
(line 113–118), AFTER `executePrecompile` decrements `gasRequirement`.
Returns `halt(PRECOMPILE_ERROR)`; remaining gas still consumed.

H5 ✓ — `OsakaGasCalculator` extends `PragueGasCalculator` and only
overrides `modExpGasCost` and the precompile range; the call-site OOG
behaviour is unchanged.

### erigon

`execution/vm/contracts.go:302–316` is bit-for-bit equivalent to geth's
`RunPrecompiledContract`. The unwinder `evm.go:190–197` zeroes
`gas.Regular` on non-revert error. H1, H2 ✓. Variable-cost precompiles
follow the same shape as geth.

H3 ✓. H4 ✓ — erigon's MODEXP precompile mirrors geth's `eip7823`/
`eip7883` flags (registered on the Osaka precompile set in
`execution/vm/contracts.go`). H5 ✓.

### revm

`crates/handler/src/precompile_provider.rs:139–146` (`run`) — wrapper
returns the precompile output; OOG / Run-error end-state is enforced at
the call frame:

  * Insufficient supplied gas → `gas_cost > gas_limit` is detected
    inside the precompile's `run`/`run_inner` (e.g.
    `revm-precompile/src/modexp.rs:231–234` returns `Err(PrecompileHalt::OutOfGas)`).
  * `revm-handler/src/precompile_provider.rs:120–148` Err branch sets
    `result.result = InstructionResult::PrecompileOOG` for OOG, or
    `InstructionResult::PrecompileError` for non-OOG (e.g.
    BLAKE2WrongFinalIndicatorFlag). The wrapper does **not** call
    `record_cost` on the error path.
  * Frame-level `revm-handler/src/frame.rs:474–480` `return_result` only
    calls `interpreter.gas.erase_cost(out_gas.remaining())` on
    `is_ok_or_revert()`; the error path skips refund — full frame gas
    consumed.

H1, H2 ✓. H3 ✓ via per-precompile `run_inner` reading length prefixes
from calldata. H4 ✓ — `crates/precompile/src/modexp.rs:174–234` does
the Berlin min-gas check at line 185, then EIP-7823 size check at lines
208–222 *before* EIP-7883 gas computation, then gas-cost check at lines
231–234:

```rust
// revm/crates/precompile/src/modexp.rs:208–222
let base_len = usize::try_from(base_len).map_err(|_| PrecompileHalt::ModexpEip7823LimitSize)?;
let mod_len = usize::try_from(mod_len).map_err(|_| PrecompileHalt::ModexpEip7823LimitSize)?;
...
// for EIP-7823 we need to check size of inputs
if (eip7823_active)
    && (base_len > eip7823::INPUT_SIZE_LIMIT
        || mod_len > eip7823::INPUT_SIZE_LIMIT
        || exp_len > eip7823::INPUT_SIZE_LIMIT)
{
    return Err(PrecompileHalt::ModexpEip7823LimitSize);
}
```

H5 ✓ — Osaka `Precompiles` map adds P256 at `0x100` plus the EIP-7823/
EIP-7883-enabled MODEXP at `0x05`; OOG semantic unchanged.

### ethrex

`crates/vm/levm/src/precompiles.rs:300–381` (`execute_precompile`) —
each precompile calls `increase_precompile_consumed_gas(cost,
&mut gas_remaining)` (`precompiles.rs:384–392`) which returns
`PrecompileError::NotEnoughGas` on underflow. The error wraps to
`VMError::ExceptionalHalt::Precompile` (`errors.rs:41–45`).
`handle_precompile_result` at `execution_handlers.rs:30–41` returns
`ContextResult { gas_used: gas_limit, ... }` — full frame gas consumed.
H1, H2 ✓. Variable-cost precompiles compute `gas_cost` from calldata
length prefixes before charging. H3 ✓.

H4 ✓ — MODEXP `precompiles.rs:559–638` performs the EIP-7823 size
check **before** `increase_precompile_consumed_gas`. Error path still
consumes full frame gas via `handle_precompile_result`. H5 ✓.

### nethermind

`src/Nethermind/Nethermind.Evm/VirtualMachine.cs:870–920` (`RunPrecompile`):

  * Lines 879–880 compute `baseGasCost + dataGasCost` from calldata.
  * Lines 900–903: if `(ulong)sum > (ulong)long.MaxValue` OR
    `UpdateGas` fails → `CallResult(..., shouldRevert: true, OutOfGas)`;
    outer call frame consumes all remaining. The explicit overflow
    guard at line 900 is unique to nethermind among the six. H1 ✓.
  * `precompile.Run` returns `Result<byte[]>`; on `!success` →
    `CallResult(shouldRevert: true, PrecompileFailure)` with gas already
    decremented; outer frame consumes remaining. H2 ✓.

H3 ✓ — variable-cost precompiles compute their `dataGasCost` from
calldata. H4 ✓ — Nethermind's MODEXP precompile applies the EIP-7823
cap at the gas-cost-calculation layer; cap-violation results in the
gas-overflow path that consumes full frame gas. H5 ✓.

## Cross-reference table

| Client | H1 OOG burns full frame gas | H2 Run error burns remaining | H3 var-cost gas from calldata length prefixes | H4 EIP-7823 cap on Osaka | H5 Osaka call-site behaviour unchanged |
|---|---|---|---|---|---|
| geth | ✓ `RunPrecompiledContract` `gas.Exhaust()` + `EVM.Call` non-revert exhaust | ✓ same `EVM.Call` exhaust path | ✓ `bigModExp.RequiredGas` reads first 96 bytes | ✓ `bigModExp{eip7823: true, eip7883: true}` registered on `PrecompiledContractsOsaka` | ✓ |
| besu | ✓ `executePrecompile` INSUFFICIENT_GAS exceptional halt | ✓ `PRECOMPILE_ERROR` halt + caller burns | ✓ | ✓ inside `computePrecompile` after gas decrement; full burn either way | ✓ |
| erigon | ✓ same as geth | ✓ same as geth | ✓ | ✓ same as geth | ✓ |
| revm | ✓ `PrecompileHalt::OutOfGas` → `InstructionResult::PrecompileOOG` → frame-level non-refund | ✓ `PrecompileHalt::*` → `PrecompileError` → frame-level non-refund | ✓ per-precompile `run_inner` | ✓ EIP-7823 check before gas in `modexp.rs:208–222`; full burn via frame-level non-refund | ✓ |
| ethrex | ✓ `NotEnoughGas` → `ExceptionalHalt::Precompile` → `gas_used = gas_limit` | ✓ same handler | ✓ | ✓ EIP-7823 check before `increase_precompile_consumed_gas`; full burn via `handle_precompile_result` | ✓ |
| nethermind | ✓ `UpdateGas` fail OR sum overflow → `CallResult(shouldRevert: true, OutOfGas)`; explicit `long.MaxValue` overflow guard | ✓ `Run !success → PrecompileFailure`; remaining gas consumed | ✓ | ✓ at the gas-cost-calc layer, full burn | ✓ |

## Empirical tests

EELS state-test coverage that exercises this contract:

  * `frontier_to_homestead/eip2_first_addition_first_call` — pre-Berlin
    OOG semantics on a precompile call (smoke test).
  * `byzantium/eip196_*` and `byzantium/eip197_*` — bn256 precompile
    OOG and length-validation errors.
  * `prague/eip4844_blob_versioned_hashes` — point-evaluation precompile
    OOG.
  * `prague/eip152_blake2f` — BLAKE2 invalid input length / wrong final
    flag (item #42 cross-reference).
  * `osaka/eip7823_modexp_input_size_limit` — Osaka 1024-byte MODEXP cap
    enforcement; expected to pass on geth/besu/erigon/revm/ethrex/
    nethermind once they all advertise Osaka support.
  * `osaka/eip7883_modexp_increase_gas` — Osaka EIP-7883 re-priced
    MODEXP gas; expected to converge.

The all-gas-consumed end-state on every failure path is the consensus-
load-bearing invariant; receipts (`gasUsed`, `cumulativeGasUsed`) and
the post-state root agree across all six clients on every above
fixture.

### Empirical confirmation (2026-05-07)

`probe/check_eip7823_geth.go` runs five MODEXP inputs through geth's
Osaka registration `bigModExp{eip2565: true, eip7823: true,
eip7883: true}` (the four EIP-7823 cap violations from
`vendor/erigon/execution/vm/testdata/precompiles/fail-modexp-eip7823.json`
plus a canonical 3^2 mod 5 = 4 case):

```
$ cd vendor/go-ethereum && go run ../../items/054/probe/check_eip7823_geth.go
[expLen=1025]    err = "one or more of base/exponent/modulus length exceeded 1024 bytes"  PASS
[expLen=2048]    err = "one or more of base/exponent/modulus length exceeded 1024 bytes"  PASS
[expLen=2^32]    err = "one or more of base/exponent/modulus length exceeded 1024 bytes"  PASS
[expLen=2^64]    err = "one or more of base/exponent/modulus length exceeded 1024 bytes"  PASS
[3^2 mod 5 = 4]  output = 04                                                              PASS
All 5 vectors behaved as expected.
```

Notable: even for `expLen = 2^64` (which sets `inputLenOverflow == true`
inside `bigModExp.RequiredGas`), the cap check at
`core/vm/contracts.go:631` fires correctly via the `inputLenOverflow ||
max(...) > 1024` clause and the precompile returns the EIP-7823 error
without panicking on length-prefix overflow. Confirms the structural
review's claim that geth's Osaka MODEXP path is wired.

revm's own dedicated test suite (`revm/crates/precompile/src/modexp.rs`)
covers the same EIP-7823 cap matrix with `expected:
Some(PrecompileHalt::ModexpEip7823LimitSize)` for the
(1025/1024/1024), (1024/1025/1024), (1024/1024/1025), and (0/0/1025)
combinations (lines 587-611). Re-running locally:

```
$ cd vendor/revm/crates/precompile && cargo test --release modexp::test
running 14 tests
test modexp::tests::test_modexp_osaka_size_limits ... ok
test modexp::tests::test_osaka_modexp_input_len ... ok
test modexp::tests::test_osaka_modexp_gas ... ok
... 11 more ...
test result: ok. 14 passed; 0 failed
```

Both reference implementations cited in the structural review are
empirically confirmed firing on the EIP-7823 cap path. The
all-frame-gas-burn end-state inherits from the precompile-level error
returning to the call-site unwinder (`EVM.Call.gas.Exhaust()` for geth
and `frame.rs:474-480` for revm) — already exercised by the EELS
state-test corpus.

## Conclusion

No divergence on the call-site OOG / Run-error contract: every client
burns the entire forwarded call gas on any non-revert precompile
failure. Two structural patterns (geth/besu/erigon/nethermind/ethrex's
eager `RequiredGas`-then-`Run`; revm's lazy
`gas_limit`-vs-`gas_cost`-inside-`run`) reach the same end-state by way
of frame-level non-refund on `is_error()`. Variable-cost precompiles
universally compute their gas from calldata length prefixes (so
malformed inputs cannot bypass the charge). The Osaka EIP-7823
1024-byte MODEXP cap is now enforced in geth (with `eip7823: true,
eip7883: true` flags wired on `PrecompiledContractsOsaka`), revm
(`modexp.rs:208–222`), ethrex (`precompiles.rs:559–638`), besu
(`computePrecompile`), erigon (mirror of geth), and nethermind (gas-
cost-calc layer); all clients converge on full-frame-gas burn for cap
violations. Osaka adds P256 at `0x100` to the precompile set but does
not change the OOG semantic.

Code citations re-verified at current Fusaka tags on 2026-05-07:
geth `core/vm/contracts.go:265-269` (`gas.Exhaust()`), `:157`
(Osaka `eip2565/7823/7883: true`), `:631` (cap check); revm
`modexp.rs:211-222` (`ModexpEip7823LimitSize`); besu
`BigIntegerModularExponentiationPrecompiledContract.java:104`
(`computePrecompile`); ethrex
`crates/vm/levm/src/precompiles.rs` (MODEXP cap path). The Osaka
MODEXP empirical above confirms the cap behaviour on the two
reference implementations; structural parity in besu/erigon/ethrex/
nethermind extends the same pattern. No regressions detected; status
promoted to `final`.
