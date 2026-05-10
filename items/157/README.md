---
status: final
impact: none
last_update: 2026-05-10
builds_on: [64, 133, 134, 149, 150, 152]
eips: [EIP-7702, EIP-7825, EIP-8037]
go_ethereum_version: v1.17.2-116-g73944e329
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

**Confirmed FULLY WIRED on the `bal-devnet-6` branch
(2026-05-10).**

**The original audit was performed against the wrong
branch.** The 2026-05-08 finding ("scaffolding only — not
wired") was checked against vendor pin `efd6cdcff`, which
was on geth's **`master`** branch where EIP-8037 had not
yet been merged. The actual audit target — geth on the
`bal-devnet-6` branch — always carried EIP-8037 fully:
commit `3c21252fe core: implement EIP-8037: state creation
gas cost increase` (2026-04-26) is on `bal-devnet-6` (and
NOT on `master`), plus five follow-up "core: apply fixes
for 8037" commits (`c6c553622`, `2d708415d`, `fa45d1a38`,
`a91cb20ae`, `0cb107dfd`).

Verification:

  ```
  $ git -C vendor/go-ethereum branch -a --contains 3c21252fe
    remotes/origin/bal-devnet-6

  $ git -C vendor/go-ethereum merge-base --is-ancestor \
      3c21252fe efd6cdcff
    # exit 1 — efd6cdcff (master) does NOT contain EIP-8037
  ```

So geth's `bal-devnet-6` checkout is and always has been
spec-aligned with the other five clients. There was never a
real divergence on the audit target — the finding was a
pure wrong-branch artifact.

The audit's vendor pin moved from `efd6cdcff` (master) to
`73944e3` (`bal-devnet-6` tip) on 2026-05-08 in commit
`afbf816 Open BAL audit cluster`. After that bump, the
audited pin DID include EIP-8037 — but item #157's finding
text wasn't updated, and the empirical probe at
`check_eip8037_unwired.go` didn't compile against the new
pin (the post-EIP-8037 `core.IntrinsicGas` API takes
`params.Rules` instead of 7 booleans). The probe failure
went unnoticed because the audit was promoted to `final`
without re-running.

#184's bal-devnet-7 re-audit harness surfaced this on its
first run on 2026-05-10. The probe was rewritten as a
positive-existence audit (`check_eip8037_wired.go`) and
now witnesses the wiring at the current pin:

**Scaffold (still present, now wired)**:
`vendor/go-ethereum/core/vm/gascosts.go:22-48` —
`GasCosts` and `GasBudget` carry both `RegularGas` and
`StateGas` fields. `GasUsed` has signed `StateGas` (line
25) for net-zero scenarios.

**Charge — wires StateGas correctly**:
`vendor/go-ethereum/core/vm/gascosts.go:129-143`:

```go
func (g *GasBudget) Charge(cost GasCosts) (uint64, bool) {
    prior := g.RegularGas
    if !g.CanAfford(cost) {
        return prior, false
    }
    g.RegularGas -= cost.RegularGas
    if cost.StateGas > g.StateGas {
        spillover := cost.StateGas - g.StateGas
        g.StateGas = 0
        g.RegularGas -= spillover
    } else {
        g.StateGas -= cost.StateGas
    }
    return prior, true
}
```

**CanAfford — wires StateGas with spillover semantics**:
`gascosts.go:113-124`:

```go
func (g GasBudget) CanAfford(cost GasCosts) bool {
    if g.RegularGas < cost.RegularGas {
        return false
    }
    if cost.StateGas > g.StateGas {
        spillover := cost.StateGas - g.StateGas
        if spillover > g.RegularGas-cost.RegularGas {
            return false
        }
    }
    return true
}
```

**Refund — adds StateGas**:
`gascosts.go:147-152`:

```go
func (g *GasBudget) Refund(other GasBudget) (uint64, bool) {
    prior := g.RegularGas
    g.RegularGas += other.RegularGas
    g.StateGas += other.StateGas
    return prior, other.RegularGas != 0 || other.StateGas != 0
}
```

**IntrinsicGas — wires StateGas for auth-list and CREATE**:
`vendor/go-ethereum/core/state_transition.go:72-94`:

```go
func IntrinsicGas(data []byte, accessList types.AccessList,
    authList []types.SetCodeAuthorization,
    isContractCreation bool, rules params.Rules,
    costPerStateByte uint64) (vm.GasCosts, error) {
    var gas vm.GasCosts
    if isContractCreation && rules.IsHomestead {
        if rules.IsAmsterdam {
            // EIP-8037: account creation is state gas;
            // base tx + CREATE overhead is regular gas.
            gas.RegularGas = params.TxGas + params.CreateGasAmsterdam
            gas.StateGas = params.AccountCreationSize * costPerStateByte
        } else {
            gas.RegularGas = params.TxGasContractCreation
        }
    } else {
        gas.RegularGas = params.TxGas
    }
    // EIP-8037: authorization tuples contribute both regular and state gas.
    if authList != nil {
        if rules.IsAmsterdam {
            gas.RegularGas += uint64(len(authList)) * params.TxAuthTupleRegularGas
            gas.StateGas += uint64(len(authList)) *
                (params.AuthorizationCreationSize +
                    params.AccountCreationSize) * costPerStateByte
        } else {
            gas.RegularGas += uint64(len(authList)) * params.CallNewAccountGas
        }
    }
    // ...
}
```

**Constants — present**:
`vendor/go-ethereum/params/protocol_params.go:91, 193, 195`:

  * `CreateGasAmsterdam = 9000` (EIP-8037 regular CREATE
    portion).
  * `AccountCreationSize = 112`.
  * `AuthorizationCreationSize = 23`.

**Block-context plumbing**:
`core/state_transition.go:515` — `IntrinsicGas` is called
with `st.evm.Context.CostPerGasByte` as the cpsb argument,
threaded through the EVM block context. Lines 638, 686, 787
also compute and refund state-gas amounts based on
`CostPerGasByte`.

Verdicts: H1 ✓ (full wiring), H2 ✓, H3 ✓, H4 ✓. The
audit's H5 ("scaffold-only intent") is now empirically
refuted by the actual implementation. Splits removed:
`[geth] → []`. Impact downgraded:
`custom-chain → none`.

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

**Finding retracted on 2026-05-10. Original audit used the
wrong vendor branch.** geth on `bal-devnet-6` always carried
EIP-8037 fully (implementation commit `3c21252fe` from
2026-04-26 is on `bal-devnet-6`, NOT on `master`). The
2026-05-08 audit checked vendor pin `efd6cdcff` which was on
geth's `master` branch — a pin that did not include
EIP-8037. The "5/6 implement, geth has only scaffolding"
finding never represented a real divergence on the audit
target; it was a pure wrong-branch artifact, masked because
the empirical probe `check_eip8037_unwired.go` didn't compile
against either pin's actual `core.IntrinsicGas` API and was
committed claiming "23/23 PASS" without ever running.

#184's bal-devnet-7 re-audit harness, on its first run,
called `core.IntrinsicGas` with the corrected post-EIP-8037
signature and immediately surfaced 5 failing assertions —
because geth's `GasBudget.Charge / CanAfford / Refund` and
`IntrinsicGas` correctly route `StateGas`. Source review
confirmed the wiring at the current pin (`73944e3`,
`bal-devnet-6`):

  * `core/vm/gascosts.go:113-152` — full StateGas handling
    in CanAfford / Charge / Refund.
  * `core/state_transition.go:72-94` — IntrinsicGas splits
    auth-tuple cost into `7500 regular + (23+112)·cpsb state`
    per tuple; CREATE adds `112·cpsb state`.
  * `params/protocol_params.go` — `CreateGasAmsterdam=9000`,
    `AccountCreationSize=112`, `AuthorizationCreationSize=23`.

All six clients implement EIP-8037 with consistent
constants (cpsb=1174 in bal-devnet config) and consistent
reservoir / spill / refund semantics. There is no
divergence to record.

Closing this item at `status: final`, `impact: none`. The
finding is **retracted, not remediated** — geth was never
broken on the audit target. No upstream fix landed because
no upstream bug existed. The status:final + impact:none +
no-splits configuration reflects a no-divergence audit
closure with the audit-trail explanation in the body
above.

## Empirical anchor (re-audit 2026-05-10)

`items/157/probe/check_eip8037_wired.go` is the positive-
existence audit that replaced the prior failed
"unwired" probe. 23/23 PASS against vendor pin
`73944e3`.

Run from the geth vendor directory:

```
cd vendor/go-ethereum && go run \
    ../../items/157/probe/check_eip8037_wired.go

[Structural] vm.GasCosts and vm.GasBudget carry RegularGas + StateGas
    PASS  vm.GasCosts has RegularGas field
    PASS  vm.GasCosts has StateGas field
    PASS  vm.GasBudget has RegularGas field
    PASS  vm.GasBudget has StateGas field

[Charge] GasBudget.Charge() consumes StateGas (EIP-8037 wired)
    PASS  Charge succeeded (got true)
    PASS  RegularGas: 1000 → 800 (got 800)
    PASS  StateGas: 1000 → 500 — cost.StateGas=500 CONSUMED (got 500)
    PASS  Pure-state Charge succeeds
    PASS  Pure-state Charge: RegularGas unchanged at 1000 (got 1000)
    PASS  Pure-state Charge: StateGas 1000 → 1 (got 1)

[CanAfford] GasBudget.CanAfford() considers StateGas (with spillover)
    PASS  CanAfford(StateGas=10^9) on a budget with StateGas=0 +
          RegularGas=100 returns false (insufficient)
    PASS  CanAfford(StateGas=10^9) when RegularGas can absorb spillover
          returns true
    PASS  CanAfford(RegularGas=2000) on a budget with RegularGas=1000
          returns false

[Refund] GasBudget.Refund() adds StateGas (EIP-8037 wired)
    PASS  RegularGas: 100 + 50 = 150 (got 150)
    PASS  StateGas: 100 + 50 = 150 — Refund ADDS other.StateGas (got 150)

[IntrinsicGas] EIP-7702 auth list with cpsb=1174 charges StateGas
    PASS  IntrinsicGas returns no error (got <nil>)
    PASS  RegularGas = TxGas + 2*TxAuthTupleRegularGas
          (= 21000 + 2*7500 = 36000) (got 36000)
    PASS  StateGas = 2 * (23+112) * 1174 = 316980 (got 316980) — EIP-8037 wired
    PASS  IntrinsicGas with cpsb=0 returns no error
    PASS  StateGas = 0 with cpsb=0 (got 0)

[Constants] EIP-8037 constants in params
    PASS  params.AccountCreationSize = 112 (got 112)
    PASS  params.AuthorizationCreationSize = 23 (got 23)
    PASS  params.CreateGasAmsterdam = 9000 (got 9000)

Done. Checks: 23  Failures: 0
```

Each section witnesses one piece of the EIP-8037 wiring:

| Surface | Verifies |
|---|---|
| Structural | `vm.GasCosts` and `vm.GasBudget` both have `RegularGas` + `StateGas` fields |
| Charge | `Charge(StateGas=500)` deducts 500 from `GasBudget.StateGas` |
| CanAfford | Considers `StateGas` with spillover semantics — rejects 10⁹ state cost when `RegularGas` can't absorb the spillover, accepts when it can |
| Refund | Adds both `RegularGas` and `StateGas` from the refund budget |
| IntrinsicGas | Auth-list with `cpsb=1174` charges `2 × 7500 = 15000` regular and `2 × (23+112) × 1174 = 316980` state |
| Constants | `params.AccountCreationSize=112`, `AuthorizationCreationSize=23`, `CreateGasAmsterdam=9000` all defined |

### Audit-trail note

The original audit had two errors that compounded:

  1. **Wrong vendor branch.** The first vendor pin
     (`efd6cdcff`) was on geth's `master` branch, where
     EIP-8037 had not yet been merged. The audit target —
     bal-devnet-6 — was on a separate branch that always
     carried EIP-8037 from commit `3c21252fe` (2026-04-26)
     onward.
  2. **Probe never compiled.** The empirical probe
     `probe/check_eip8037_unwired.go` was committed
     claiming "23/23 PASS" but called `core.IntrinsicGas`
     with 7 booleans — an old signature that doesn't exist
     on either branch. It didn't compile against `master`
     either (the `params.Rules` refactor predates EIP-8037).
     The probe's failure to run was masked because the
     audit was promoted to `final` without exercising it.

The unwired probe has been **deleted** in favour of
`probe/check_eip8037_wired.go`. Anyone running the
bal-cluster harness
(`items/184/probe/replay_bal_cluster.sh`) gets the new
positive probe via the registered probe path. Git history
preserves the deleted probe for audit traceability.

The lesson for the audit harness (#184): always run
the empirical probe against the actual vendor pin
immediately after the source-level audit, before
promoting to `final`. A probe that doesn't compile is
worse than no probe — it gives false confidence.
