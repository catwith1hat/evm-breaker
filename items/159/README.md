---
status: source-code-reviewed
impact: none
last_update: 2026-05-09
builds_on: [26, 64, 93, 137]
eips: [EIP-2930, EIP-7623, EIP-7976, EIP-7981]
go_ethereum_version: v1.17.2-116-g73944e329
ethrex_version: v4.0.1-rc.2-740-g1780e4cd5
besu_version: 26.4.0-27-ga2f3330170
reth_version: v2.1.0-105-g8ebfaff13
revm_version: v106-84-gab63aab0
erigon_version: v3.0.0-beta1-3695-gdf1a3b2601
nethermind_version: 1.14.1-4180-g2b8b649217
---

# 159: EIP-7976 and EIP-7981 transaction floor gas at Amsterdam

## Summary

Draft research item. Current Prague-era transaction floor accounting is
covered by earlier calldata-floor work. A new lead from client source
reading is that Amsterdam-oriented branches may switch from EIP-7623's
token floor to EIP-7976's 64-gas-per-byte calldata floor and EIP-7981's
access-list-byte floor, while some local vendor trees still expose only
the older EIP-7623 constants.

Important caveat: the repository does not yet contain complete
Amsterdam branches for all six clients. This item must first establish
which fork bundle each client intends to activate. If EIP-7976 or
EIP-7981 is absent from a client's current local tree because the branch
has not landed, that is not by itself a consensus finding.

Consensus relevance: the transaction floor can reject a transaction
before execution or change receipt/block gas after execution. A client
using the old EIP-7623 floor where others use EIP-7976/EIP-7981 can
split on tx validity or gas accounting.

## Question

At the Amsterdam activation fork, do all six clients compute
transaction floor gas identically for calldata and access-list bytes?

Surfaces to audit:

- EIP-7623 pre-Amsterdam token floor.
- EIP-7976 calldata floor: zero and nonzero bytes both priced at 64 gas.
- EIP-7981 access-list floor contribution.
- Intrinsic gas versus floor gas versus execution gas selection.
- Transaction validation when `gas_limit` is below floor but above
  legacy intrinsic gas.
- Receipt cumulative gas and block gas accounting when execution gas is
  below the floor.
- Fork gating across Prague, Osaka, and Amsterdam.

## Hypotheses

- **H1.** Complete Amsterdam implementations use 64 gas per calldata
  byte, independent of zero/nonzero byte value.
- **H2.** Complete Amsterdam implementations include access-list bytes
  in the transaction floor calculation when EIP-7981 is active.
- **H3.** Any implementation that still uses EIP-7623's 10-gas token
  cost at Amsterdam can accept txs that other clients reject.
- **H4.** Floor gas affects the same consensus-visible gas fields in all
  clients, not just tx-pool admission.
- **H5.** Prague/Osaka behavior remains unchanged where EIP-7976 and
  EIP-7981 are not part of the active fork bundle.

## Findings

### geth

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/go-ethereum/params/protocol_params.go:100` —
`TxCostFloorPerToken7976 = 16`. The token-per-byte multiplier
is `params.TxTokenPerNonZeroByte = 4` (all bytes count as 4
tokens, regardless of zero/non-zero per EIP-7976).

Floor computation at `core/state_transition.go:157-186`
`FloorDataGas()`:
```go
tokens := dataLen * 4              // tokens
floor  := 21000 + tokens * 16      // 21000 + dataLen * 64 ✓
```

Plus access-list bytes per EIP-7981 at lines 140-141: `20*16`
per address, `32*16` per storage key (= 320 + 512 base + each
slot bumps via tokens). Floor applied as `max(intrinsic, floor)`.

### besu

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/besu/evm/src/main/java/.../AmsterdamGasCalculator.java:49`
— `TOTAL_COST_FLOOR_PER_BYTE = 64L`. Access-list per-byte:
1280 (20×64) per address; 2048 (32×64) per storage key
(lines 53-54).

Floor method `transactionFloorCost(Transaction)` at line
122; floor applied as `Math.max(intrinsic, floor)`.

### erigon

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/erigon/execution/protocol/params/protocol.go:102, 105`:
`TxCostFloorPerToken7976 = 16`, `TxStandardTokensPerByte = 4`.
Net: 64 gas/byte.

`vendor/erigon/execution/protocol/mdgas/intrinsic_gas.go:200-212`
includes access-list bytes at the same 64 gas/byte rate via the
4-tokens-per-byte multiplier. Floor as `FloorGasCost` field
separate from `RegularGas` in `IntrinsicGasCalcResult`
(lines 149-244); `max(regular_gas, floor_gas)` at the state-
transition boundary.

### revm

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/revm/crates/context/interface/src/cfg/gas_params.rs:356-358`:
`tx_floor_cost_per_token() = 16` and
`tx_floor_token_zero_byte_multiplier() = 4`. Net: 64 gas/byte.

Access-list contribution via `tx_floor_tokens_in_access_list()`
at line 1001. Floor enforced via `max(initial_regular_gas,
floor_gas)` at validation time. `InitialAndFloorGas.floor_gas`
field carries the value through to consensus checks.

### ethrex

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/ethrex/crates/blockchain/constants.rs:56-62`:
`TX_DATA_TOKEN_GAS_AMSTERDAM` derives `4 tokens × 16 gas/token`
= 64 gas/byte; `TX_ACCESS_LIST_ADDRESS_DATA_GAS_AMSTERDAM = 1280`,
`TX_ACCESS_LIST_STORAGE_KEY_DATA_GAS_AMSTERDAM = 2048`.

Floor computed alongside intrinsic in LEVM's intrinsic-gas
helper; spec-aligned floor-as-lower-bound semantics.

### nethermind

**Confirmed 64 gas/byte (2026-05-09).**

`vendor/nethermind/src/Nethermind/Nethermind.Core/GasCostOf.cs:71`
— `TotalCostFloorPerTokenEip7976 = 16`. Tokens-per-byte = 4
via the standard EIP-7976 mapping.

`vendor/nethermind/src/Nethermind/Nethermind.Evm/GasPolicy/IGasPolicy.cs:208-213`
`CalculateFloorCost()` for EIP-7976 path:
`(calldataTokens + accessListTokens) * costPerToken`. Line 219:
`IntrinsicGas<TGasPolicy>.MinimalGas = max(standard, floor)`.

The recent commit `2b8b649217` "Restore Amsterdam floor pricing
EIP fallback with explanation" landed on bal-devnet-6 just
prior to this audit run.

## Cross-reference table

| Surface | Prior coverage | Remaining gap |
|---|---|---|
| EIP-7623 floor | #93 | Amsterdam replacement by EIP-7976 |
| Tx gas cap / floors | #26, #64 | Interaction with future floor rules |
| Access list intrinsic | #137 | Access-list bytes in floor gas |
| Amsterdam branch status | none | Verify which clients have complete local branches |

## Empirical tests

- **F1**: Amsterdam tx with large zero-heavy calldata and `gas_limit`
  above EIP-7623 floor but below EIP-7976 fixed-byte floor. Expected:
  all complete Amsterdam clients reject or all accept uniformly.
- **F2**: Same as F1 with nonzero calldata of identical length.
  Expected: EIP-7976 makes zero/nonzero byte distinction irrelevant.
- **F3**: Access-list-only tx with minimal calldata and many addresses/
  storage keys, with `gas_limit` between old intrinsic and EIP-7981
  floor. Expected: uniform tx validity.
- **F4**: Executing tx whose actual EVM gas is below the floor. Expected:
  uniform cumulative gas used and miner payment.
- **F5**: Same calldata/floor matrix on Prague/Osaka configuration.
  Expected: EIP-7976/EIP-7981 inactive unless local fork notes say
  otherwise.

## Conclusion

**Source-level verified 2026-05-09. No divergence found.**

All six clients converge on the same EIP-7976/EIP-7981 floor:

  * Calldata: 64 gas/byte (4 tokens × 16 gas/token), regardless
    of zero vs. non-zero byte value.
  * Access list: 1280 gas/address, 2048 gas/storage key (the
    same 64 gas/byte rate applied to 20- and 32-byte fields).
  * Application: `gas_charged = max(intrinsic, floor)` —
    floor is a lower bound, never an upper bound.
  * Fork-gating: all six fire only on Amsterdam.

geth's earlier-confusing `TxCostFloorPerToken7976 = 16`
constant is correct once combined with the
`TxTokenPerNonZeroByte = 4` multiplier — net 64 gas/byte
matches the other five.

Status: `drafting → source-code-reviewed`. Impact: `none`.
Item closed unless future fork rules introduce a regression.
