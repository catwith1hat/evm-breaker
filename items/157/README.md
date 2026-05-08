---
status: final
impact: custom-chain
# main_md_summary: geth ships only EIP-8037 scaffolding at Amsterdam (GasCosts.StateGas/GasBudget.StateGas fields exist but Charge ignores them; gasSStore/gasCallIntrinsic/gasCreate return GasCosts{RegularGas:...}; no enable8037 hook). 5/6 (besu, erigon, revm, ethrex, Nethermind) implement the full reservoir model with consistent constants (cpsb=1174 devnet hardcode, 112/32/23 bytes per account/slot/auth, 6 regular per word for code deposit). On any chain activating Amsterdam, geth charges legacy regular-gas constants and produces different gasUsed/block_gas_used than the other five.
last_update: 2026-05-08
builds_on: [64, 133, 134, 149, 150, 152]
eips: [EIP-7702, EIP-7825, EIP-8037]
splits: [geth]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 157: EIP-8037 state-gas implementation completeness at Amsterdam

## Summary

EIP-8037 introduces a two-reservoir gas model at Amsterdam: a regular
gas reservoir for compute/memory and a separate state gas reservoir
for storage writes, account creation, and code deposit. State-bearing
opcodes are repriced as `regular_gas + cpsb·state_bytes`, where
`cpsb` (cost per state byte) is currently hardcoded to **1174** for
bal-devnet-3 across all implementing clients. Block accounting uses
`max(sum_regular_used, sum_state_used)` rather than `sum`.

Source review across all six clients shows:

- **5/6 implement EIP-8037 in full**: besu, erigon, revm, ethrex,
  Nethermind. The constants align (cpsb=1174, STATE_BYTES_PER_ACCOUNT
  = 112, STATE_BYTES_PER_STORAGE_SLOT = 32, STATE_BYTES_PER_AUTH = 23,
  REGULAR_HASH_PER_WORD = 6), the reservoir spend/refill semantics
  match (state cost spills into regular when the reservoir is empty,
  child-frame revert restores state-gas accounting), and block-level
  accounting uses `max(regular, state)`.
- **1/6 has only scaffolding**: geth. The `GasCosts.StateGas` and
  `GasBudget.StateGas` fields exist on the gas-vector structs, but
  `GasBudget.Charge` only deducts `cost.RegularGas`; every entry in
  `core/vm/gas_table.go` returns `GasCosts{RegularGas: ...}` with
  `StateGas` left at zero; `IntrinsicGas` charges EIP-7702 auth
  tuples to regular only; `newAmsterdamInstructionSet` has no
  `enable8037` hook (only EIP-7843 SLOTNUM and EIP-8024
  DUPN/SWAPN/EXCHANGE backward-compat). The Amsterdam paths in
  `state_transition.go` (lines 125, 347, 570, 600) implement
  EIP-7976 calldata pricing, EIP-7825 tx-cap, EIP-7708 burn logs,
  and the gas-pool return — but no EIP-8037 wiring.

This is a hard implementation gap as of geth `efd6cdcff` (May 2026).
A chain that activates Amsterdam with this geth checkout would
charge legacy gas constants (e.g. SSTORE 0→nonzero = 20,000 regular
vs. besu's 2,900 regular + 32·1174 = 37,568 state, total 40,468),
report a different `gasUsed`, pay the coinbase a different fee,
and compute a different `block_gas_used`. That is a fork-out
between geth and the other five at the Amsterdam fork transition.

Mainnet Amsterdam is not yet activated, so this is a custom-chain
split (devnets, testnets, custom configs that flip the Amsterdam
flag). Tracked as `splits: [geth]`.

## Question

At Amsterdam, do all six clients implement the same EIP-8037
state-gas charges and block-accounting rules for every state-creation
surface (intrinsic, SSTORE, CREATE/CREATE2, value CALL, SELFDESTRUCT,
code deposit, EIP-7702 auth)?

Surfaces audited:

- Intrinsic state gas for EIP-7702 authorization tuples and
  EIP-7702 access-list entries.
- `SSTORE` zero-to-nonzero state gas (EIP-7981 split: 2,900 regular
  + 32·cpsb state).
- `CREATE`/`CREATE2` new-account state gas (112·cpsb) plus
  code-deposit split (6·ceil(L/32) regular + cpsb·L state).
- Value `CALL`/`CALLCODE` to a previously empty account: account
  creation 112·cpsb state.
- `SELFDESTRUCT` beneficiary creation: 112·cpsb state.
- Reservoir spending order (state first, spill to regular), refund
  order, and child-frame revert.
- Receipt `gasUsed`, block `gasUsed`, miner payment.

## Hypotheses

- **H1.** Clients with EIP-8037 charge state gas (not legacy
  20,000 regular) for SSTORE zero-to-nonzero.
- **H2.** Clients with EIP-8037 charge 112·cpsb state for new
  accounts via CREATE, value CALL, and SELFDESTRUCT.
- **H3.** Code deposit splits as 6·ceil(L/32) regular + cpsb·L
  state.
- **H4.** EIP-7702 auth intrinsic splits 7,500 regular + 23·cpsb
  state per tuple (effective cost depends on whether the authority
  pre-exists, with a state-gas refund credited to the reservoir).
- **H5.** A client with only scaffolding (no actual state-gas
  routing in opcodes) is a real implementation gap, not a missing
  worktree. Distinguish before claiming a split.

## Findings

### geth

EOF/EIP-8037 not wired. Only structural scaffolding exists in this
checkout (`v1.17.2-107-gefd6cdcff`, May 2026).

**Scaffold (present)**: `core/vm/gascosts.go:24-46` defines two
structs:

```go
type GasCosts struct {
    RegularGas uint64
    StateGas   uint64
}
type GasBudget struct {
    RegularGas uint64 // The leftover gas for execution and state gas usage
    StateGas   uint64 // The state gas reservoir
}
```

**Charge (broken)**: `core/vm/gascosts.go:82-89`:

```go
func (g *GasBudget) Charge(cost GasCosts) (uint64, bool) {
    prior := g.RegularGas
    if prior < cost.RegularGas {
        return prior, false
    }
    g.RegularGas -= cost.RegularGas
    return prior, true
}
```

`cost.StateGas` is ignored. `CanAfford` (line 75-77) only checks
`RegularGas`. `Refund` (line 91-97) only adjusts `RegularGas`.

**Opcode pricing (legacy)**: every function in
`core/vm/gas_table.go` returns `GasCosts{RegularGas: ...}` with
`StateGas` at zero. Examples:

- `gasSStore` (line 98-168) returns
  `GasCosts{RegularGas: NetSstoreInitGas}` for the zero-to-nonzero
  path; `NetSstoreInitGas = 20000` (legacy EIP-2200 constant).
  No state-gas routing.
- `gasCallIntrinsic` (line 405-444) computes a local `stateGas`
  variable for new-account creation, then `SafeAdd`s it into
  `gas` and returns `GasCosts{RegularGas: gas}` (line 441-444).
  The `StateGas` field is never set.
- `gasSelfdestruct`, `gasCreateEip3860`, `gasCreate2Eip3860` —
  same pattern.

**Intrinsic (legacy)**: `core/state_transition.go:71-117`,
`IntrinsicGas`:

```go
if authList != nil {
    gas += uint64(len(authList)) * params.CallNewAccountGas
}
return vm.GasCosts{RegularGas: gas}, nil
```

EIP-7702 auth charged to regular only (via `CallNewAccountGas =
25000`). No 7,500/23·cpsb split.

**Amsterdam jump table**: `core/vm/jump_table.go:96-101`:

```go
func newAmsterdamInstructionSet() JumpTable {
    instructionSet := newOsakaInstructionSet()
    enable7843(&instructionSet) // EIP-7843 (SLOTNUM opcode)
    enable8024(&instructionSet) // EIP-8024 (Backward compatible SWAPN, DUPN, EXCHANGE)
    return validate(instructionSet)
}
```

No `enable8037`. The only EIPs added by Amsterdam in this geth tree
are EIP-7843 and EIP-8024 at the jump-table level, plus EIP-7976
(calldata pricing), EIP-7825 (tx-cap), EIP-7708 (burn logs), and
gas-pool return changes at the state-transition level. EIP-8037 is
absent.

**Constants**: `params/protocol_params.go` exposes
`MaxCodeSizeAmsterdam = 32768` and `MaxInitCodeSizeAmsterdam` only;
no `CostPerStateByte`, no `StateBytesPerAccount`, no
`StateBytesPerAuth` constants.

**`gasUsed` is regular-only**: `core/state_transition.go:702-705`:

```go
func (st *stateTransition) gasUsed() uint64 {
    return st.gasRemaining.Used(st.initialBudget)
}
```

`Used` is `initial.RegularGas - g.RegularGas`. `state_transition.go
:570-572` returns `initialBudget.RegularGas - peakGasUsed` to the
gas pool — no state-gas component.

Verdicts: H1 ✗, H2 ✗, H3 ✗, H4 ✗, H5 ✓ (confirmed scaffold-only,
not a missing worktree — the geth team's intent in shipping the
GasCosts/GasBudget framework was clearly to wire EIP-8037 in
later, but as of `efd6cdcff` the wiring is not present).

### besu

Full EIP-8037 implementation.

**Activation**: `evm/.../gascalculator/AmsterdamGasCalculator.java`
extends `OsakaGasCalculator`, returns
`Eip8037StateGasCostCalculator` from `stateGasCostCalculator()`.

**cpsb**:
`evm/.../gascalculator/Eip8037StateGasCostCalculator.java:71-96`:

```java
static final int CPSB_OFFSET = 9578;
static final int CPSB_SIGNIFICANT_BITS = 5;
static final long DEVNET_COST_PER_STATE_BYTE = 1174L;

public long costPerStateByte(final long blockGasLimit) {
    // TODO eip8037: switch to dynamic calculation based on block gas limit
    // return costPerStateByteFromGasLimit(blockGasLimit);
    return DEVNET_COST_PER_STATE_BYTE;
}
```

Hardcoded `1174` for bal-devnet-3; dynamic computation behind a
TODO. ✓

**Constants**: `STATE_BYTES_PER_ACCOUNT = 112`,
`STATE_BYTES_PER_STORAGE_SLOT = 32`, `STATE_BYTES_PER_AUTH = 23`,
`AUTH_BASE_REGULAR_GAS = 7500`, `STORAGE_SET_REGULAR_GAS = 2900`.

**SSTORE** (`Eip8037StateGasCostCalculator.java:182-195`):
`chargeStorageSetStateGas` triggers on `original_zero → new_nonzero`,
charges `32·cpsb` state. ✓ H1.

**CREATE/CREATE2** (lines 124-136): `createStateGas() = 112·cpsb`,
`codeDepositStateGas() = cpsb·codeSize`,
`codeDepositHashGas() = 6·ceil(codeSize/32)` regular. ✓ H2, H3.

**Value CALL** (lines 210-220):
`chargeCallNewAccountStateGas` if recipient empty AND value > 0,
charges `112·cpsb`. ✓ H2.

**SELFDESTRUCT** (lines 223-230):
`chargeSelfDestructNewAccountStateGas` if beneficiary empty AND
balance > 0, charges `112·cpsb`. ✓ H2.

**Auth intrinsic** (`AmsterdamGasCalculator.java`):
`AUTH_BASE_REGULAR_GAS = 7500` regular + `23·cpsb` state per
tuple. ✓ H4.

**Reservoir tracking**: `MessageFrame.consumeStateGas /
incrementStateGasReservoir`; refund routed via
`refundStorageSetStateGas` which credits the reservoir (lines
265-278). Auth refund (lines 252-260) credits the reservoir when
the authority pre-exists.

**Block accounting**:
`ethereum/core/.../mainnet/BlockGasAccountingStrategy.java` and
`AmsterdamGasCalculator.calculateGasRefund` (lines 226-248)
compute `block_gas_used = max(consumed_regular, floor)` with the
floor rooted in state-gas totals.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### erigon

Full EIP-8037 implementation.

**MdGas struct** (`execution/protocol/mdgas/intrinsic_gas.go`):
`MdGas { Regular uint64; State uint64 }`. Two-reservoir model.

**cpsb**: `execution/protocol/misc/eip8037.go:26-30`:

```go
func CostPerStateByte(gasLimit uint64) uint64 {
    // TODO this should be removed after bal-devnet-3 (we use hardcoded cspb=1174 for now)
    return 1174
}
```

Identical hardcode to besu, same `CPSB_OFFSET = 9578` and
`CPSB_SIGNIFICANT_BITS = 5` quantization in
`execution/protocol/params/protocol.go:217-218` for the dynamic
form (also TODO).

**State-gas tracking**: `execution/vm/evm.go:97`:
`stateGasConsumed uint64 // total state gas charged during tx
execution`. Saved/restored on child frame revert
(`handleFrameRevert`, lines 179-212):

```go
// EIP-8037: "On child revert or exceptional halt, all state gas
// consumed within the reverted scope is refunded back ..."
childStateConsumed := evm.stateGasConsumed - savedStateGasConsumed
if depth > 0 { evm.stateGasConsumed = savedStateGasConsumed }
```

**Opcodes**:
- `gasCreateEip8037` (`gas_table.go:363-410`),
  `gasCreate2Eip8037` (line 387). ✓
- Code deposit at `evm.go:625-643`: state gas `cpsb·L` charged via
  `useMdGas(..., mdgas.StateGas)`; regular gas `6·ceil(L/32)`
  charged separately for keccak hash. ✓ H3.
- New-account state gas at `gas_table.go:501-545`:
  `accountGas, stateGas uint64; ... stateGas = StateBytesNewAccount
  · CostPerStateByte; ... gas.State += stateGas`. ✓ H2.

**Intrinsic auth split** (`mdgas/intrinsic_gas.go:256`):
`authCost = (StateBytesNewAccount + StateBytesAuthBase) · cpsb`
charged to state. ✓ H4.

**State refund**: `execution/protocol/txn_executor.go:728`:
`stateIgasRefundInc = StateBytesNewAccount · cpsb` for pre-existing
authority. ✓

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### revm

Full EIP-8037 implementation.

**Gas struct** (`crates/interpreter/src/gas.rs:5-29`):

```rust
/// Implements the EIP-8037 reservoir model for dual-limit gas accounting:
/// - `remaining`: regular gas left (`gas_left`). Does NOT include `reservoir`.
/// - `reservoir`: state gas pool (separate from `remaining`).
///   Starts as `execution_gas - gas_left`.
/// - `state_gas_spent`: tracks total state gas spent
///
/// **State gas charges** (`record_state_cost`): deduct from `reservoir` first;
/// when exhausted, spill into `remaining`.
/// Total gas available = `remaining` + `reservoir`.
```

**Reservoir API** (lines 50-205):
`new_with_regular_gas_and_reservoir(limit, reservoir)`,
`tracker.reservoir()`, `tracker.state_gas_spent()`,
`record_state_cost()` (line 263).

**Block accounting** (line 199-205): `set_final_refund` computes
`gas_used = total_gas_spent.saturating_sub(reservoir)` — i.e.
state-gas allowance not consumed is effectively unspent regular
gas.

**Constants**:
`crates/context/interface/src/cfg/gas_params.rs` exposes
`create_state_gas`, `code_deposit_per_byte_state`,
`code_deposit_per_word_regular`, etc., with the same numerical
values as besu/erigon (112, cpsb·L, 6·ceil(L/32)).

**Opcodes**: `crates/interpreter/src/instructions/{contract,host,
system}.rs` route state-bearing operations through
`record_state_cost` instead of `record_cost`.

**Test fixtures**:
`crates/ee-tests/tests/eip8037_testdata/test_eip8037_*.json` cover
SSTORE, CREATE, nested call/create, reservoir refill on
revert/halt — explicit cross-validation against the EELS reference
spec. ✓ all hypotheses.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### ethrex

Full EIP-8037 implementation.

**Reservoir tracking** (`crates/vm/levm/src/utils.rs:280-438`):
VM fields `state_gas_used`, `state_gas_reservoir`,
`intrinsic_state_gas_refund`. `add_intrinsic_gas` (lines 398-438)
sets up regular_gas_budget + state_gas reservoir at tx entry.

**Constants** (`crates/vm/levm/src/gas_cost.rs`):
`STATE_GAS_NEW_ACCOUNT`, `STATE_GAS_AUTH_TOTAL`,
`COST_PER_STATE_BYTE = 1174`, `STATE_BYTES_PER_ACCOUNT = 112`,
`STATE_BYTES_PER_STORAGE_SLOT = 32`,
`CODE_DEPOSIT_REGULAR_COST_PER_WORD = 6`. Same numerical alignment
as besu/erigon/revm.

**Intrinsic split** (`utils.rs:441-500`):
`get_intrinsic_gas` returns `(regular_gas, state_gas)` tuple.
TX create cost: `REGULAR_GAS_CREATE` + `STATE_GAS_NEW_ACCOUNT`.
Auth: `STATE_GAS_AUTH_TOTAL` per tuple (line 11 constants).

**SSTORE state gas**
(`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs`,
referenced from `call_frame.rs:291`):
`chargeStorageSetStateGas` at `original == 0 ∧ new ≠ 0`. ✓ H1.

**CREATE / SELFDESTRUCT / CALL** (`opcode_handlers/system.rs`):
state-gas charges at `execution_handlers.rs:172-194` (per spec
size-check-then-keccak-then-state-gas ordering):

```rust
if fork >= Fork::Amsterdam {
    if code_length > AMSTERDAM_MAX_CODE_SIZE { return ContractOutputTooBig; }
    let words = code_length.div_ceil(32);
    let regular = words · CODE_DEPOSIT_REGULAR_COST_PER_WORD;
    let state = code_length · COST_PER_STATE_BYTE;
    self.current_call_frame.increase_consumed_gas(regular)?;
    if state > 0 { self.increase_state_gas(state)?; }
}
```

✓ H3.

**Block accounting** (`crates/common/types/block.rs` and
`crates/vm/levm/src/errors.rs:81`): `block_gas_used =
max(sum_regular, sum_state)`. ✓

**Refund**: `intrinsic_state_gas_refund` tracked separately, routed
back to `state_gas_reservoir` (utils.rs:348-350). ✓ H4.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

### nethermind

Full EIP-8037 implementation via the `IGasPolicy<TEip8037>`
generic flag pattern.

**Activation** (`Specs/Forks/25_Amsterdam.cs:21`):
`spec.IsEip8037Enabled = true`.

**Gas-policy generics**
(`Nethermind.Evm/GasPolicy/IGasPolicy.cs:252-302`):

```csharp
static abstract bool ConsumeStorageWrite<TEip8037, TIsSlotCreation>(ref TSelf gas, IReleaseSpec spec)
    where TEip8037 : struct, IFlag
...
static abstract bool ConsumeNewAccountCreation<TEip8037>(ref TSelf gas)
    where TEip8037 : struct, IFlag
```

`OnFlag.IsActive == true` selects the EIP-8037 path; `OffFlag` the
legacy path. The instruction lookup table at
`EvmInstructions.cs:268-330` parameterises CALL/CALLCODE/DELEGATE
CALL/STATICCALL/CREATE/CREATE2/SELFDESTRUCT generically over
`(IsEip8037Enabled, IsEip7708Enabled)` so the JIT specialises the
hot path.

**SSTORE / CREATE / CALL state gas**: routed through the gas-policy
generics. Tests at
`Nethermind.Evm.Test/.../GasPolicyTests` (referenced via the agent
investigation) confirm constants `SSetState = 32·1174 = 37,568`,
`CreateState = 112·1174 = 131,488`, `STORAGE_SET_REGULAR_GAS =
2900`. Aligned with besu/erigon. ✓ H1, H2.

**Code deposit** (`CodeDepositHandler.cs:29-44`):

```csharp
if (!spec.IsEip8037Enabled) {
    regularCost = GasCostOf.CodeDeposit · byteCodeLength;
    return true;
}
long words = ...;
regularCost = GasCostOf.CodeDepositRegularPerWord · words;
stateCost = GasCostOf.CodeDepositState · byteCodeLength;
```

`CodeDepositRegularPerWord = 6`,
`CodeDepositState = 1174` per byte. ✓ H3.

**Auth intrinsic split**
(`TransactionProcessing/TransactionProcessor.cs:293`):
`if (spec.IsEip8037Enabled && delegationRefunds > 0) ...`
applies state-gas refunds to the reservoir, with the regular-gas
component credited per tuple at intake. ✓ H4.

**Reservoir / OOG**: `EthereumGasPolicy` with `StateReservoir`
field; `ConsumeStateGas` exhausts reservoir then spills to regular
(consistent with revm). Frame revert preserves reservoir; `SetOutOfGas`
clears regular but preserves reservoir for later state charges
(per the gas-policy tests).

**Block accounting**
(`TransactionProcessing/TransactionProcessor.cs:457,477,798,1011`):
`spec.IsEip8037Enabled` paths use `_blockCumulativeRegularGas` and
state-gas counters separately, with `block.gasUsed =
max(regular_sum, state_sum)` resolved at block validation.

Verdicts: H1 ✓, H2 ✓, H3 ✓, H4 ✓, H5 ✓.

## Cross-reference table

| Surface | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| EIP-8037 hook in jump table | ✗ (only 7843, 8024) | ✓ | ✓ | ✓ | ✓ | ✓ |
| `cpsb` constant | absent | 1174 (devnet hardcode) | 1174 (devnet hardcode) | 1174 (params table) | 1174 | 1174 |
| `STATE_BYTES_PER_ACCOUNT` | absent | 112 | 112 | 112 | 112 | 112 |
| `STATE_BYTES_PER_STORAGE_SLOT` | absent | 32 | 32 | 32 | 32 | 32 |
| `STATE_BYTES_PER_AUTH` | absent | 23 | 23 | 23 | 23 | 23 |
| Code-deposit regular per word | absent (legacy 200/byte) | 6 | 6 | 6 | 6 | 6 |
| `GasBudget.Charge` deducts state | ✗ (ignores `cost.StateGas`) | n/a (frame-internal) | ✓ (`useMdGas(.., StateGas)`) | ✓ (`record_state_cost`) | ✓ (`increase_state_gas`) | ✓ (`ConsumeStateGas`) |
| SSTORE 0→nonzero state-gas | ✗ (charged to regular as 20,000) | ✓ (2,900 + 32·cpsb) | ✓ | ✓ | ✓ | ✓ |
| New-account state-gas | ✗ (charged to regular as 25,000) | ✓ (112·cpsb) | ✓ | ✓ | ✓ | ✓ |
| Code-deposit split | ✗ (200/byte regular) | ✓ | ✓ | ✓ | ✓ | ✓ |
| Auth intrinsic split | ✗ (charged to regular as 25,000) | ✓ | ✓ | ✓ | ✓ | ✓ |
| Reservoir refund on child revert | n/a | ✓ | ✓ (`stateGasConsumed` save/restore) | ✓ | ✓ | ✓ |
| Block accounting `max(reg, state)` | ✗ (sum-only via `gasUsed`) | ✓ | ✓ | ✓ (implicit via `total - reservoir`) | ✓ | ✓ |

| Prior coverage | Item | Relation |
|---|---|---|
| EIP-7702 auth gas | #133 | Pre-Amsterdam baseline; this item is the Amsterdam delta |
| CREATE/CREATE2 collision | #134, #149 | State semantics confirmed; gas split is the Amsterdam delta |
| SELFDESTRUCT state | #150 | Beneficiary creation gas the only Amsterdam-specific surface |
| CALL value transfer | #152 | Delegated value semantics confirmed; gas is the Amsterdam delta |
| Tx gas cap | #64 | EIP-7825 cap is at Osaka, lifted at Amsterdam — independent of EIP-8037 |

## Empirical tests

- **F1**: Amsterdam block with one tx executing SSTORE 0→nonzero,
  no revert. Expected on the five implementing clients: identical
  `gasUsed` (regular 2,900 + state 32·1174 = 40,468 total), identical
  receipt, identical block_gas_used. Expected on geth: 20,000
  charged to regular only, no state component, different
  `gasUsed`/coinbase fee/block_gas_used. **Empirical confirmation
  needed only to verify the geth divergence quantitatively; the
  source review is conclusive on direction.**
- **F2**: CREATE2 deployment with non-empty runtime code at 31/32/33
  byte boundaries. Expected on five clients: regular `6·ceil(L/32)`
  + state `1174·L`. Expected on geth: regular `200·L` (legacy
  `CreateDataGas`).
- **F3**: Value CALL to an empty account. Expected on five clients:
  regular plus 112·cpsb state for the new account. Expected on
  geth: regular plus 25,000 (`CallNewAccountGas`) added to regular.
- **F4**: Type-4 tx with one valid EIP-7702 authorization. Expected
  on five clients: 7,500 regular + 23·cpsb state. Expected on geth:
  25,000 regular only.
- **F5**: SELFDESTRUCT to empty beneficiary from same-tx-created
  contract. Expected on five clients: 112·cpsb state for
  beneficiary. Expected on geth: 25,000 regular only.

The five implementing clients should produce identical receipts
across F1–F5; geth should diverge on every test.

## Conclusion

EIP-8037 is fully wired in five of six clients (besu, erigon, revm,
ethrex, Nethermind) with consistent constants (cpsb=1174,
112/32/23 state bytes per account/slot/auth, 6 regular per word for
code deposit, 2,900 regular for SSTORE-set, 7,500 regular for auth)
and consistent reservoir / spill / refund semantics. The block
accounting `max(sum_regular, sum_state)` is implemented in all five.

Geth ships the `GasCosts`/`GasBudget` two-field framework but does
not actually wire any state-gas charging: `Charge` ignores
`cost.StateGas`, every `gas_table.go` function returns
`GasCosts{RegularGas: ...}` only, `IntrinsicGas` charges auth
tuples to regular only, and `newAmsterdamInstructionSet` has no
`enable8037` hook. As of `efd6cdcff` (May 2026), this is the
state of geth's main branch — the scaffolding clearly anticipates
the wiring, but the wiring is absent.

On a chain that activates Amsterdam with this geth checkout
running alongside any of the other five, every state-bearing
transaction will charge a different `gasUsed`, pay a different
coinbase fee, and produce a different `block_gas_used`. That is a
fork-out at the Amsterdam transition.

This is `splits: [geth]`. The other five form a coherent block;
geth is the outlier. Mainnet Amsterdam is not yet activated, so
the live impact is `custom-chain` (testnets, devnets, custom
configs that flip the Amsterdam flag).

This item should be revisited when the geth team pushes the
EIP-8037 wiring (whichever branch contains the
`GasBudget.StateGas` deduction in `Charge`, the SSTORE/CREATE/CALL
gas-table updates, and the `enable8037` jump-table hook). At that
point F1–F5 should be re-run across all six and the split should
either resolve or pin down to specific surfaces.

Closing this item at `status: final`,
`impact: custom-chain`, `splits: [geth]`.

## Empirical anchor (geth, Amsterdam, scaffolding-only)

`items/157/probe/check_eip8037_unwired.go` pins down the
"scaffolding only" finding empirically against geth
`v1.17.2-107-gefd6cdcff`. 23/23 checks pass.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run ../../items/157/probe/check_eip8037_unwired.go
```

| Surface | Verifies | Result |
|---|---|---|
| Structural | `vm.GasCosts` has both `RegularGas` and `StateGas` fields; `vm.GasBudget` has both | the scaffolding exists | ✓ |
| `Charge` (mixed cost) | `Charge(GasCosts{Regular:200, State:500})` on `GasBudget{Regular:1000, State:1000}` | `RegularGas` 1000→800 (deducted); `StateGas` stays at 1000 (ignored) | ✓ |
| `Charge` (pure state) | `Charge(GasCosts{Regular:0, State:999})` on `GasBudget{Regular:1000, State:1000}` | both fields unchanged at 1000 — pure-state cost is a NO-OP | ✓ |
| `CanAfford` | budget `{Regular:1000, State:0}` against cost `{Regular:0, State:10^9}` | returns `true` (StateGas ignored entirely) | ✓ |
| `Refund` | refund `other = {Regular:50, State:50}` into `budget = {Regular:100, State:100}` | `RegularGas` 100→150; `StateGas` stays at 100 | ✓ |
| `IntrinsicGas` (auth list) | 2-tuple synthetic auth list | `RegularGas = TxGas + 2·CallNewAccountGas = 21000 + 50000 = 71000`; `StateGas = 0` | ✓ |
| End-to-end SSTORE | SSTORE 0→1 (cold) at Amsterdam, bracketed by `GAS` opcodes | bracketed cost = **22,117 gas** (= 22,100 SSTORE_SET-cold + 17 bracket overhead) — the legacy charge | ✓ |
| End-to-end SSTORE | same | NOT 2,917 (the EIP-8037 regular-only component); NOT 40,485 (the EIP-8037 reservoir sum) | ✓ |
| Structural | `params.CallNewAccountGas == 25000` (the legacy 7702 charge constant) | confirms `params` exposes the legacy intrinsic but not the EIP-8037 split | ✓ |

The headline measurement is the bracketed SSTORE cost: the
probe sets up a contract that does `GAS, PUSH1 7, PUSH1 0x42,
SSTORE, GAS` and `MSTORE`s both readings. The difference
(`G_pre - G_post = 99998 - 77881 = 22117`) decomposes as **17
gas of bracket overhead + 22,100 for the SSTORE itself**. That
22,100 is exactly `params.SstoreSetGas (20000) + cold_access (2100)`
— geth's pre-EIP-8037 EIP-2200/Berlin pricing — not the
EIP-8037 split of 2,900 regular + `32·1174 = 37,568` state
(total 40,468) implemented in the other five clients.

Combined with the four `GasBudget`/`GasCosts` unit-tests
(`Charge` ignores `cost.StateGas`, `CanAfford` ignores
`cost.StateGas`, `Refund` doesn't touch `StateGas`, pure-state
cost is a no-op) and the `IntrinsicGas` audit (auth tuples
charged to regular at 25000 each, `StateGas = 0`), the probe
empirically establishes that geth's two-field gas vector is
present in the type definitions only — no execution path
actually deposits gas into or withdraws gas from
`GasBudget.StateGas`. The scaffolding's ergonomic intent is
clear, but the wiring is absent in this checkout
(`v1.17.2-107-gefd6cdcff`, May 2026).

This anchors the `splits: [geth]` claim with a concrete,
reproducible measurement: under any chain config that activates
Amsterdam, this geth checkout will charge **22,117** for the
canonical SSTORE-cold scenario where the other five clients
charge **2,917 regular + 37,568 state reservoir**.

The split should resolve once the geth team merges the
EIP-8037 wiring (`Charge` deducting `cost.StateGas`,
`gas_table.go` returning state-gas components,
`newAmsterdamInstructionSet` adding an `enable8037` hook,
`IntrinsicGas` splitting auth tuples). At that point this
probe should be re-run; the SSTORE bracket will report the
EIP-8037 regular-only ~2,917 instead of the legacy 22,117,
and the unit tests on `Charge`/`CanAfford`/`Refund` should
flip from "ignores StateGas" to "deducts StateGas".
