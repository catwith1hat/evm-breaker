---
status: final
impact: none
last_update: 2026-05-08
builds_on: []
eips: [EIP-3860, EIP-7954]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 134: EIP-3860 initcode size limit and word gas cost at Prague

## Summary

EIP-3860 (Shanghai) caps initcode at `MAX_INITCODE_SIZE = 2 ·
MAX_CODE_SIZE = 49152` bytes and meters it at
`INITCODE_WORD_COST = 2` gas per 32-byte word. The check fires
both at (1) tx admission for contract-creation txs and (2) the
`CREATE` / `CREATE2` opcodes. Any divergence in the constant or
the fork-gating produces a block-acceptance split.

All six audited clients (Fusaka checkouts) implement the
constants and the rounding rule (`numWords = ceil(len / 32)`)
identically. EIP-3860 has been live on mainnet since Shanghai
(March 2023, ~2 years before the Prague target), so this is a
mature subsystem with widely-shared test vectors. Hypothesis
disconfirmed.

## Question

Per EIP-3860 (Shanghai):

- `MAX_INITCODE_SIZE = 2 · MAX_CODE_SIZE = 2 · 24576 = 49152`
  bytes.
- `INITCODE_WORD_COST = 2` gas per 32-byte word.

The check fires at three places:

1. **Tx admission** — a contract-creation tx (`to == nil`) with
   `data.length > 49152` is rejected.
2. **`CREATE` / `CREATE2` opcodes** — initcode size on stack
   exceeding 49152 reverts the inner call.
3. **Gas accounting** — `numWords(initcode) * 2` is added to
   intrinsic gas (for tx) and to opcode gas (for `CREATE` /
   `CREATE2`).

EIP-7954 (Amsterdam, post-Prague) bumps `MAX_CODE_SIZE` to
32768 and `MAX_INITCODE_SIZE` to 65536. **At Prague the EIP-3860
values apply, not EIP-7954's**; this audit focuses on the Prague
path with notes on the EIP-7954 dispatch.

The research question covers (a) the constant value, (b) the
Shanghai+ fork-gating, (c) where the check fires (admission vs
opcode dispatch), and (d) the `numWords = ceil(len / 32)`
rounding rule for the word-gas charge.

Consensus relevance: oversized initcode admission would let
permissive clients accept blocks containing such txs while strict
clients reject them → block-acceptance split. The word-gas charge
divergence would produce different intrinsic gas across clients
on the same tx → consensus split.

## Hypotheses

- **H1.** All six have `MAX_INITCODE_SIZE = 49152` at Prague.
- **H2.** All six have `INITCODE_WORD_COST = 2` per-word gas.
- **H3.** All six fork-gate the limit on Shanghai+ activation
  and dispatch to a larger limit on EIP-7954 (Amsterdam) where
  plumbed.
- **H4.** All six enforce at both **tx admission** and the
  `CREATE` / `CREATE2` opcodes.
- **H5.** All six round word count via `numWords =
  ceil(len / 32)` (`(len + 31) >> 5`).

## Findings

### geth

Constants at `params/protocol_params.go:47, 138-141`:

```go
InitCodeWordGas          uint64 = 2     // Once per word of the init code when creating a contract.
MaxCodeSize                     = 24576 // Maximum bytecode to permit for a contract
MaxInitCodeSize                 = 2 * MaxCodeSize          // = 49152
MaxCodeSizeAmsterdam            = 32768                    // Amsterdam (EIP-7954)
MaxInitCodeSizeAmsterdam        = 2 * MaxCodeSizeAmsterdam // = 65536
```

Tx admission at `core/state_transition.go:506`:

```go
if err := vm.CheckMaxInitCodeSize(&rules, uint64(len(msg.Data))); err != nil {
    return ...
}
```

`CheckMaxInitCodeSize` at `core/vm/common.go:28-39`:

```go
func CheckMaxInitCodeSize(rules *params.Rules, size uint64) error {
    if rules.IsAmsterdam {
        if size > params.MaxInitCodeSizeAmsterdam {
            return fmt.Errorf("%w: code size %v limit %v", ErrMaxInitCodeSizeExceeded, size, params.MaxInitCodeSizeAmsterdam)
        }
    } else if rules.IsShanghai {
        if size > params.MaxInitCodeSize {
            return fmt.Errorf("%w: code size %v limit %v", ErrMaxInitCodeSizeExceeded, size, params.MaxInitCodeSize)
        }
    }
    return nil
}
```

Intrinsic gas at `core/state_transition.go:101-107`:

```go
if isContractCreation && isEIP3860 {
    lenWords := toWordSize(dataLen)
    if (math.MaxUint64-gas)/params.InitCodeWordGas < lenWords {
        return vm.GasCosts{}, ErrGasUintOverflow
    }
    gas += lenWords * params.InitCodeWordGas
}
```

`toWordSize` at `core/vm/common.go:110-111` rounds up to a 32-byte
boundary. The `CREATE` / `CREATE2` opcode dispatch path goes
through the same `CheckMaxInitCodeSize` helper. ✓ H1, H2, H3,
H4, H5.

### besu

Limit constants at `evm/.../EvmSpecVersion.java:105, 111`:

```java
int MAX_INITCODE_SIZE_SHANGHAI  = 0xC000;  // = 49152
int MAX_INITCODE_SIZE_AMSTERDAM = 0x10000; // = 65536
```

These are wired per-fork in the `EvmSpecVersion` enum entries
(e.g. `Limits.MAX_INITCODE_SIZE_SHANGHAI` for Shanghai/Cancun/
Prague at lines 56-71, `Limits.MAX_INITCODE_SIZE_AMSTERDAM` from
the Amsterdam-class forks onward at lines 76-97).

Word-gas at
`evm/.../gascalculator/ShanghaiGasCalculator.java:22, 44-46`:

```java
private static final long INIT_CODE_COST = 2L;

@Override
public long initcodeCost(final int initCodeLength) {
    return numWords(initCodeLength) * INIT_CODE_COST;
}
```

`numWords` is the inherited `(length + 31) >> 5`. The size limit
is enforced at both tx admission (the create-tx code path) and
inside the `CREATE` / `CREATE2` opcode handlers. ✓ H1, H2, H3,
H4, H5.

### erigon

Constants at `execution/protocol/params/protocol.go:50, 145-147`:

```go
InitCodeWordGas          uint64 = 2
MaxInitCodeSize                 = 2 * MaxCodeSize          // = 49152
MaxInitCodeSizeAmsterdam        = 2 * MaxCodeSizeAmsterdam // EIP-7954: = 65536
```

Limit check at `execution/vm/common.go:115-129`:

```go
// See EIP-3860 & EIP-7954
func CheckMaxInitCodeSize(size uint64, eip3860, eip7954 bool) error {
    var maxSize uint64
    if eip7954 {
        maxSize = params.MaxInitCodeSizeAmsterdam
    } else if eip3860 {
        maxSize = params.MaxInitCodeSize
    } else {
        return nil
    }
    if size > maxSize {
        return fmt.Errorf("%w: size %v limit %v", ErrMaxInitCodeSizeExceeded, size, maxSize)
    }
    return nil
}
```

Same fork-gate ladder as geth (no EIP-7954 → fall through to
EIP-3860 → no EIP-3860 → no check). ✓ H1, H2, H3, H4, H5.

### revm

Constant at `crates/primitives/src/eip3860.rs:7-10`:

```rust
/// EIP-3860: Limit and meter initcode
//
/// Limit of maximum initcode size is `2 * eip170::MAX_CODE_SIZE`.
pub const MAX_INITCODE_SIZE: usize = 2 * eip170::MAX_CODE_SIZE;
```

Tx admission at `crates/handler/src/validation.rs:221-227`:

```rust
// EIP-3860: Limit and meter initcode. Still valid with EIP-7907 and increase of initcode size.
if spec_id.is_enabled_in(SpecId::SHANGHAI)
    && tx.kind().is_create()
    && tx.input().len() > context.cfg().max_initcode_size()
{
    return Err(InvalidTransaction::CreateInitCodeSizeLimit);
}
```

revm carries three EIP-numbered constants for the initcode-size
ladder:

- `crates/primitives/src/eip3860.rs:10` — `MAX_INITCODE_SIZE = 2 * eip170::MAX_CODE_SIZE = 49152` (Shanghai).
- `crates/primitives/src/eip7954.rs:9` — `MAX_INITCODE_SIZE = 0x10000 = 65536` (Amsterdam, matches the four other clients with EIP-7954 plumbing).
- `crates/primitives/src/eip7907.rs:8` — `MAX_INITCODE_SIZE = 0x12000 = 73728` (a separate post-Amsterdam proposal; not currently wired to any production fork in the other five clients).

The active limit at any timestamp is selected by
`context.cfg().max_initcode_size()`, which dispatches based on
the active spec. At Prague this returns 49152. ✓ H1, H2, H3,
H4, H5.

### ethrex

Constants at `crates/vm/levm/src/constants.rs:30-43`:

```rust
pub const MAX_CODE_SIZE: u64 = 0x6000;            // 24576
pub const INIT_CODE_MAX_SIZE: usize = 49152;      // EIP-3860
pub const AMSTERDAM_MAX_CODE_SIZE: u64 = 0x8000;  // 32768
pub const AMSTERDAM_INIT_CODE_MAX_SIZE: usize = 2 * AMSTERDAM_MAX_CODE_SIZE as usize; // 65536
// …
pub const INIT_CODE_WORD_COST: U256 = U256([2, 0, 0, 0]);
```

Word-gas constant duplicated for `u64` use at
`crates/vm/levm/src/gas_cost.rs:160`:

```rust
pub const INIT_CODE_WORD_COST: u64 = 2;
```

Tx admission at `crates/vm/levm/src/hooks/default_hook.rs:442-456`:

```rust
pub fn validate_init_code_size(vm: &mut VM<'_>) -> Result<(), VMError> {
    // [EIP-3860] - INITCODE_SIZE_EXCEEDED
    // [EIP-7954] - Amsterdam increases the limit
    let code_size = vm.current_call_frame.calldata.len();
    let max_size = if vm.env.config.fork >= Fork::Amsterdam {
        AMSTERDAM_INIT_CODE_MAX_SIZE
    } else {
        INIT_CODE_MAX_SIZE
    };
    if code_size > max_size && vm.env.config.fork >= Fork::Shanghai {
        return Err(TxValidationError::InitcodeSizeExceeded {
            max_size,
            actual_size: code_size,
        }.into());
    }
    Ok(())
}
```

`CREATE` / `CREATE2` opcode at
`crates/vm/levm/src/opcode_handlers/system.rs:680-689`:

```rust
// [EIP-3860] / [EIP-7954] - Cant exceed init code max size
let init_code_max = if self.env.config.fork >= Fork::Amsterdam {
    AMSTERDAM_INIT_CODE_MAX_SIZE
} else {
    INIT_CODE_MAX_SIZE
};
if code_size_in_memory > init_code_max && self.env.config.fork >= Fork::Shanghai {
    return Err(ExceptionalHalt::OutOfGas.into());
}
```

Both paths use the same fork-gated dispatch. ✓ H1, H2, H3, H4, H5.

### nethermind

Per-word gas at `Nethermind.Core/GasCostOf.cs:57`:

```csharp
public const long InitCodeWord = 2; // eip-3860 gas per word cost for init code size
```

Limit at `Nethermind.Core/Specs/IReleaseSpecExtensions.cs:15`:

```csharp
public long MaxInitCodeSize => 2 * spec.MaxCodeSize;
```

(Following the spec relationship `MAX_INITCODE_SIZE = 2 ·
MAX_CODE_SIZE` — when `MaxCodeSize` is the Shanghai/Cancun/Prague
value 24576, the limit is 49152; when EIP-7954 ships, bumping
`MaxCodeSize` to 32768, the limit becomes 65536 automatically.)

Tx admission at
`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:449-453`:

```csharp
if (tx.IsAboveInitCode(spec))
{
    TraceLogInvalidTx(tx, $"CREATE_TRANSACTION_SIZE_EXCEEDS_MAX_INIT_CODE_SIZE {tx.DataLength} > {spec.MaxInitCodeSize}");
    return TransactionResult.TransactionSizeOverMaxInitCodeSize;
}
```

`CREATE` / `CREATE2` opcode at
`Nethermind.Evm/Instructions/EvmInstructions.Create.cs:112-124`:

```csharp
// EIP-3860: Limit the maximum size of the initialization code.
bool isEip3860 = spec.IsEip3860Enabled;
if (isEip3860)
{
    if (initCodeLength > spec.MaxInitCodeSize)
    {
        if (TEip8037.IsActive)
        {
            if (!TGasPolicy.UpdateGas(ref gas, GasCostOf.CreateState))
                goto OutOfGas;
        }
        goto OutOfGas;
    }
}
```

Note the EIP-8037 sliver at line 118-122: when EIP-8037
(Amsterdam) is active and the limit is exceeded, an additional
`CreateState` charge is recorded before falling through to
`OutOfGas`. The size check itself remains the same. ✓ H1, H2,
H3, H4, H5.

## Cross-reference table

| Client | H1 (49152) | H2 (per-word 2) | H3 (Shanghai+ gate) | H4 (admission + opcode) | H5 (`numWords = ⌈len/32⌉`) | Amsterdam plumbing |
|---|---|---|---|---|---|---|
| geth       | ✓ `MaxInitCodeSize = 2*MaxCodeSize = 49152` | ✓ `InitCodeWordGas = 2` | ✓ `rules.IsShanghai` / `rules.IsAmsterdam` ladder | ✓ `CheckMaxInitCodeSize` shared by both | ✓ `toWordSize` | `MaxInitCodeSizeAmsterdam = 65536` |
| besu       | ✓ `MAX_INITCODE_SIZE_SHANGHAI = 0xC000` | ✓ `INIT_CODE_COST = 2L` | ✓ per-fork in `EvmSpecVersion` | ✓ tx + `CREATE`/`CREATE2` paths | ✓ `numWords` (`(n+31) >> 5`) | `MAX_INITCODE_SIZE_AMSTERDAM = 0x10000` |
| erigon     | ✓ `MaxInitCodeSize = 49152` | ✓ `InitCodeWordGas = 2` | ✓ `eip3860 / eip7954` ladder in `CheckMaxInitCodeSize` | ✓ same helper at admission + opcode | ✓ same `toWordSize` | `MaxInitCodeSizeAmsterdam = 65536` |
| revm       | ✓ `eip3860::MAX_INITCODE_SIZE = 49152` | ✓ via `numWords * 2` | ✓ `spec_id.is_enabled_in(SpecId::SHANGHAI)` | ✓ tx + opcode dispatch | ✓ shared word-rounding | `eip7954::MAX_INITCODE_SIZE = 0x10000`; also separate `eip7907::MAX_INITCODE_SIZE = 0x12000` for an unrelated proposal |
| ethrex     | ✓ `INIT_CODE_MAX_SIZE = 49152` | ✓ `INIT_CODE_WORD_COST = 2` | ✓ `fork >= Fork::Shanghai` + `Fork::Amsterdam` | ✓ `validate_init_code_size` at admission, `CREATE`/`CREATE2` at opcode | ✓ shared word-rounding | `AMSTERDAM_INIT_CODE_MAX_SIZE = 65536` |
| nethermind | ✓ `spec.MaxInitCodeSize = 2 * spec.MaxCodeSize` | ✓ `GasCostOf.InitCodeWord = 2` | ✓ `spec.IsEip3860Enabled` | ✓ `TransactionProcessor` + `EvmInstructions.Create` | ✓ shared word-rounding | bumped via `spec.MaxCodeSize` post-Amsterdam |

All six are byte-equivalent at Prague:
- Limit: 49152 bytes.
- Word gas: 2 per 32-byte word, with `numWords = ⌈len / 32⌉` rounding.

### Cross-cut with item #93 (EIP-7623 floor on type-4 calldata)

For contract-creation transactions the calldata IS the initcode.
Two charges apply in addition to the standard intrinsic
(21000 + tokens-gas):

1. **EIP-3860 (this audit)**: `2 * numWords(initcode)`.
2. **EIP-7623 (item #93)**: floor cost based on calldata tokens
   (zero/non-zero per byte).

All six clients sum these correctly; the audits are independent
and both pass with no own divergence.

### Note on the EIP-7907 reference in revm

revm's `crates/primitives/src/eip7907.rs:8` defines
`MAX_INITCODE_SIZE = 0x12000 = 73728`, which corresponds to a
separate post-Amsterdam initcode-size proposal. **None of the
other five clients carry this constant**, and no production fork
is currently wired to it. This is not a divergence at Prague —
revm's active limit at Prague (and at Amsterdam) is selected by
the spec dispatcher and matches the other five (49152 / 65536
respectively). The `eip7907.rs` constant is forward-looking
plumbing that will only matter once that EIP advances and is
ratified into a fork.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — contract-creation tx with 49151 bytes of
  initcode)*. Just under the limit. All six **accept** the tx
  and charge `intrinsic + 2 * ⌈49151 / 32⌉ = intrinsic + 2 *
  1536 = intrinsic + 3072` word-gas.
- **F1.2** *(priority — contract-creation tx with 49153 bytes of
  initcode)*. One over the limit. All six **reject** with
  `MaxInitCodeSizeExceeded` / `CreateInitCodeSizeLimit` /
  `InitcodeSizeExceeded` / `TransactionSizeOverMaxInitCodeSize`
  (per-client error names).
- **F1.3** *(`CREATE` / `CREATE2` opcode with stack size = 49152)*.
  At limit; accept (after the gas charge). All six.
- **F1.4** *(`CREATE` / `CREATE2` with stack size = 49153)*.
  Over limit; revert / `OutOfGas`. All six.

### F2 — Adversarial probes

- **F2.1** *(priority — gas exhaustion at exact word count)*.
  Initcode of N words consumes exactly `N * 2` word-gas (in
  addition to base intrinsic). Provide a `gas_limit` of one less
  than total intrinsic; all six fail with `OutOfGas`.

- **F2.2** *(size = 0)*. Empty initcode (`CREATE` without code
  in memory). All six accept; word-gas charge is `0 * 2 = 0`.

- **F2.3** *(size = 32)*. Exactly one word; word-gas = 2.

- **F2.4** *(priority — size = 33, off-by-one rounding)*.
  - **Pre-state:** Contract-creation tx with 33 bytes of
    initcode.
  - **Trigger:** Compute intrinsic gas in each client.
  - **Per-client expected outcome:** `numWords = ⌈33 / 32⌉ = 2`,
    word-gas = 4. All six match.
  - **Divergence claim:** none expected; verifies the rounding
    rule is uniform.

### F3 — Cross-fork transition (Prague → Amsterdam)

- **F3.1** *(last Prague block, 49153-byte initcode)*. Reject
  (exceeds Shanghai-era 49152). All six.
- **F3.2** *(first Amsterdam block, 49153-byte initcode)*.
  **Accept** (within Amsterdam-era 65536). All six clients with
  EIP-7954 plumbing dispatch to the larger limit; defer test
  until EIP-7954 ships in production for any client missing the
  plumbing today.
- **F3.3** *(first Amsterdam block, 65537-byte initcode)*.
  Reject (exceeds Amsterdam-era 65536). All six.

## Conclusion

**Hypothesis disconfirmed across H1–H5.** All six clients
implement EIP-3860 uniformly at Prague:

- `MAX_INITCODE_SIZE = 49152` bytes.
- `INITCODE_WORD_COST = 2` gas per 32-byte word, with `numWords =
  ⌈len / 32⌉` rounding.
- Fork-gated to Shanghai+ (with the Amsterdam-era EIP-7954 bump
  to 65536 already plumbed in every client).
- Enforced at both tx admission and the `CREATE` / `CREATE2`
  opcodes via shared helpers per client.

EIP-3860 has been mainnet-active since Shanghai (March 2023, ~2
years before the Prague target), so this is a mature subsystem
with widely-shared test vectors. The "uniform across all six
clients" pattern matches the BLS12-381 (#94, #98, #129–#132) and
sigHash (#119, #126, #128) audit families: a feature that
shipped with explicit test coverage and stable spec wording stays
uniformly implemented.

revm carries an additional `eip7907::MAX_INITCODE_SIZE = 0x12000`
constant for a separate post-Amsterdam proposal not present in
the other five clients; this is forward-looking plumbing, not a
production divergence.

No code changes warranted. Priority fuzz targets F1.2 (49153
boundary) and F2.4 (size = 33, off-by-one rounding) close the
verification loop on the limit and the word-rounding rule. F3.x
defer until the Amsterdam transition.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_initcode.go`. The
probe drives geth's live `params.MaxInitCodeSize`,
`params.MaxInitCodeSizeAmsterdam`, `params.InitCodeWordGas`,
`vm.CheckMaxInitCodeSize`, and `core.IntrinsicGas`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/134/probe/check_initcode.go

[H1] params.MaxInitCodeSize = 49152 (= 2 × 24576)
[H2] params.InitCodeWordGas = 2
[Amsterdam plumbing] MaxCodeSizeAmsterdam = 32768; MaxInitCodeSizeAmsterdam = 65536

[F1.1] 49151 bytes (under) → ACCEPT
[F1.2 priority] 49153 bytes (over) → REJECT "max initcode size exceeded"
[F1.3] 49152 bytes (= limit) → ACCEPT
[pre-Shanghai] 100M bytes → ACCEPT (no enforcement before Shanghai)

[F2.x] core.IntrinsicGas word-gas verification:
  empty initcode = TxGasContractCreation = 53000
  32 zero bytes (1 word) = 53130 (= 53000 + 32×4 + 1×2)
  33 zero bytes (2 words) = 53136  ← off-by-one anchor (F2.4)
  delta(65 - 64) = 6 (1 zero-byte + 1 word)
  49152 bytes = 252680 (numWords=1536)

[H5] numWords = ⌈len / 32⌉ — verified across 9 lengths
       {31, 32, 33, 63, 64, 65, 95, 96, 97}
       Each rounds correctly: 1 → 1 → 2 → 2 → 2 → 3 → 3 → 3 → 4

[F2.2] size=0 → 53000 (no word-gas)

[boundary] CheckMaxInitCodeSize at 49150/49151/49152/49153:
            ACCEPT/ACCEPT/ACCEPT/REJECT

[error-type] error wraps vm.ErrMaxInitCodeSizeExceeded sentinel

Done. Checks: 33  Failures: 0
```

Notable structural witnesses:

  * **H1 + H2 constants** verified directly against geth's
    `params` package: `MaxInitCodeSize = 49152` (= `2 ×
    MaxCodeSize` = 2 × 24576), `InitCodeWordGas = 2`. Drift
    in either constant at vendor bumps breaks the probe.
  * **Amsterdam plumbing** verified: `MaxInitCodeSizeAmsterdam
    = 65536` = `2 × MaxCodeSizeAmsterdam` (= 32768). geth
    already carries the EIP-7954 constants for the
    Amsterdam transition.
  * **F1.2 priority boundary**: 49153 bytes rejected with
    `"max initcode size exceeded: code size 49153 limit
    49152"` — the exact spec-mandated boundary message. The
    sentinel `vm.ErrMaxInitCodeSizeExceeded` is wrapped via
    `errors.Is`.
  * **H5 word-rounding sweep**: 9 lengths around the word
    boundaries (31/32/33, 63/64/65, 95/96/97) verify the
    `⌈len / 32⌉` rule. The `delta(65 − 64) = 6` test isolates
    the contribution as 1 zero-byte gas (4) + 1 extra word
    (2) — empirically anchors the rounding at the boundary.
  * **F2.4 priority off-by-one**: 33 bytes → 2 words; word-gas
    = 4. Confirms the rounding rule fires correctly at the
    most error-prone boundary.
  * **Pre-Shanghai non-enforcement**: 100M-byte initcode is
    ACCEPTED before Shanghai — `CheckMaxInitCodeSize`
    returns `nil` for non-Shanghai rules (the limit is
    fork-gated, not always-on).
  * **`core.IntrinsicGas` end-to-end verification**: 5
    initcode lengths (0/32/33/64/65/49152) all produce gas
    values matching the formula `TxGasContractCreation +
    len × TxDataZeroGas + ⌈len/32⌉ × InitCodeWordGas`. At
    49152 bytes (the limit): `53000 + 49152×4 + 1536×2 =
    252680`.

The probe drives live geth symbols:
`params.MaxCodeSize`, `params.MaxInitCodeSize`,
`params.MaxCodeSizeAmsterdam`,
`params.MaxInitCodeSizeAmsterdam`, `params.InitCodeWordGas`,
`params.TxGasContractCreation`, `params.TxDataZeroGas`,
`vm.CheckMaxInitCodeSize`, `vm.ErrMaxInitCodeSizeExceeded`,
`core.IntrinsicGas`, `params.MainnetChainConfig`,
`params.ChainConfig.Rules`. Drift in any of them at vendor
bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 33 corner cases including the 49153 boundary
and the 9-length word-rounding sweep. The other five
clients are source-code-reviewed via the cross-reference
table for constant values, fork-gating ladder
(Shanghai/Amsterdam), enforcement points (admission +
opcode), and the `numWords = ⌈len/32⌉` rounding rule.

EIP-3860 has been mainnet-active since Shanghai (March
2023), making this a mature subsystem with widely-shared
test vectors. The "uniform across all six clients" pattern
matches the BLS12-381 (#94/#98/#129–#132) and sigHash
(#119/#126/#128) audit families.
