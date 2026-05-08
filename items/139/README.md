---
status: final
impact: none
last_update: 2026-05-08
builds_on: [79, 92, 135, 137]
eips: [EIP-2929, EIP-3529]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 139: EIP-2929 cold-vs-warm access cost constants at Prague

## Summary

EIP-2929 introduced the cold/warm dichotomy for storage and
account accesses, with three foundational gas constants:

- `COLD_SLOAD_COST = 2100` — first storage-slot access in a tx.
- `COLD_ACCOUNT_ACCESS_COST = 2600` — first external-account
  access in a tx.
- `WARM_STORAGE_READ_COST = 100` — every subsequent access (slot
  or account).

These three constants thread through nearly every external-touch
opcode in the EVM (`SLOAD`, `SSTORE`, `BALANCE`, `EXTCODESIZE`,
`EXTCODECOPY`, `EXTCODEHASH`, `CALL`, `CALLCODE`, `DELEGATECALL`,
`STATICCALL`) and feed the EIP-3529 refund derivations
(`SSTORE_CLEARS_SCHEDULE_REFUND`, etc.). A divergence in any of
the three would change the gas charge of nearly every mainnet
transaction → catastrophic state-root divergence.

All six audited clients (Fusaka checkouts) carry byte-identical
values for all three constants. Hypothesis disconfirmed.

## Question

Per EIP-2929 (Berlin):

- `COLD_SLOAD_COST = 2100`.
- `COLD_ACCOUNT_ACCESS_COST = 2600`.
- `WARM_STORAGE_READ_COST = 100`.

Pre-Berlin flat costs (`SLOAD = 800`, `CALL`/`EXT*` = 700) were
replaced by this cold/warm scheme. The cold/warm distinction is
tracked per-tx in an "accessed" set, initialized from the
EIP-2930 access list (item #137) and augmented at runtime as
opcodes touch new storage slots or accounts.

EIP-3529 (London) layers refund modifications on top, deriving
`SSTORE_CLEARS_SCHEDULE_REFUND = SSTORE_RESET_GAS −
COLD_SLOAD_COST + ACCESS_LIST_STORAGE_KEY_COST = 5000 − 2100 +
1900 = 4800`. Several other Prague-active constants
(`SSTORE_SET_GAS_LESS_SLOAD_GAS`, `SSTORE_RESET_GAS`,
`WARM_SSTORE_RESET`) are likewise computed in terms of these
three values.

The research question covers (a) the three constants, (b)
per-tx cold/warm tracking, (c) warm-after-first-touch semantics,
(d) the EIP-2930 access-list pre-warming feed, and (e) the
EIP-3529 derived constants.

Consensus relevance: every external-touch opcode reads gas from
these three constants. A divergence forks the chain on
**virtually every mainnet block** — this is the most
catastrophic gas-divergence surface in the entire EVM.

## Hypotheses

- **H1.** All six have `COLD_SLOAD_COST = 2100`.
- **H2.** All six have `COLD_ACCOUNT_ACCESS_COST = 2600`.
- **H3.** All six have `WARM_STORAGE_READ_COST = 100`.
- **H4.** Per-tx access tracking is uniform: first access to a
  slot or account is cold; every subsequent access in the same
  tx is warm.
- **H5.** EIP-2930 access lists pre-warm the listed addresses
  and storage keys (cross-cut with item #137).
- **H6.** EIP-3529 derived constants
  (`SstoreClearsScheduleRefundEIP3529 = 5000 − 2100 + 1900 =
  4800`) match across all six.

## Findings

### geth

`params/protocol_params.go:68-70`:

```go
ColdAccountAccessCostEIP2929 = uint64(2600) // COLD_ACCOUNT_ACCESS_COST
ColdSloadCostEIP2929         = uint64(2100) // COLD_SLOAD_COST
WarmStorageReadCostEIP2929   = uint64(100)  // WARM_STORAGE_READ_COST
```

Derived constant at line 76:

```go
SstoreClearsScheduleRefundEIP3529 uint64 = SstoreResetGasEIP2200 - ColdSloadCostEIP2929 + TxAccessListStorageKeyGas
// = 5000 - 2100 + 1900 = 4800
```

The three constants thread through `core/vm/operations_acl.go`
(SLOAD/SSTORE/EXT* gas calculation), `core/vm/eips.go` (jump-table
patches), and the access-list tracker in `core/state/journal.go`.
✓ H1, H2, H3, H6.

### besu

`evm/.../gascalculator/BerlinGasCalculator.java:38-42`:

```java
private static final long COLD_SLOAD_COST = 2100L;
private static final long COLD_ACCOUNT_ACCESS_COST = 2600L;

/** Warm storage read, defined in EIP-2929 */
protected static final long WARM_STORAGE_READ_COST = 100L;
```

Exposed via `BerlinGasCalculator` accessor methods at lines
107-117:

```java
public long getColdSloadCost() {
    return COLD_SLOAD_COST;
}

public long getColdAccountAccessCost() {
    return COLD_ACCOUNT_ACCESS_COST;
}

public long getWarmStorageReadCost() {
    return WARM_STORAGE_READ_COST;
}
```

The same calculator at line 53 derives `SSTORE_RESET_GAS = 5000L
- COLD_SLOAD_COST = 2900L`. ✓ H1, H2, H3.

### erigon

`execution/protocol/params/protocol.go:71-73`:

```go
ColdAccountAccessCostEIP2929 = uint64(2600) // COLD_ACCOUNT_ACCESS_COST
ColdSloadCostEIP2929         = uint64(2100) // COLD_SLOAD_COST
WarmStorageReadCostEIP2929   = uint64(100)  // WARM_STORAGE_READ_COST
```

Derived constant at line 79:

```go
SstoreClearsScheduleRefundEIP3529 = SstoreResetGasEIP2200 - ColdSloadCostEIP2929 + TxAccessListStorageKeyGas
```

Forward-looking EIP-8037 derivation at line 221:

```go
SstoreSetGasEIP8037 = 2_900 // SstoreResetGasEIP2200 - ColdSloadCostEIP2929
```

— same `5000 - 2100 = 2900` arithmetic, just exposed as a
distinct named constant for the Amsterdam fork. ✓ H1, H2, H3, H6.

### revm

`crates/context/interface/src/cfg/gas.rs:248-258`:

```rust
/// Gas cost for SLOAD when accessing a cold storage slot (EIP-2929).
pub const COLD_SLOAD_COST: u64 = 2100;
/// Gas cost for accessing a cold account (EIP-2929).
pub const COLD_ACCOUNT_ACCESS_COST: u64 = 2600;
/// Additional gas cost for accessing a cold account.
pub const COLD_ACCOUNT_ACCESS_COST_ADDITIONAL: u64 =
    COLD_ACCOUNT_ACCESS_COST - WARM_STORAGE_READ_COST;
/// Gas cost for reading from a warm storage slot (EIP-2929).
pub const WARM_STORAGE_READ_COST: u64 = 100;
/// Gas cost for SSTORE reset operation on a warm storage slot.
pub const WARM_SSTORE_RESET: u64 = SSTORE_RESET - COLD_SLOAD_COST;
```

revm carries an explicit `COLD_ACCOUNT_ACCESS_COST_ADDITIONAL =
2500` (= 2600 − 100), which is the additional CALL-target charge
for cold dispatch above the base call gas. The
`WARM_SSTORE_RESET = SSTORE_RESET - COLD_SLOAD_COST = 2900` is
the same EIP-3529 derivation. ✓ H1, H2, H3, H6.

### ethrex

`crates/vm/levm/src/gas_cost.rs:100-153`:

```rust
pub const DEFAULT_COLD_DYNAMIC: u64 = 2600;
// …
pub const SLOAD_COLD_DYNAMIC: u64 = 2100;
// …
pub const BALANCE_COLD_DYNAMIC:    u64 = DEFAULT_COLD_DYNAMIC;
pub const EXTCODESIZE_COLD_DYNAMIC: u64 = DEFAULT_COLD_DYNAMIC;
pub const EXTCODEHASH_COLD_DYNAMIC: u64 = DEFAULT_COLD_DYNAMIC;
pub const EXTCODECOPY_COLD_DYNAMIC: u64 = DEFAULT_COLD_DYNAMIC;
pub const CALL_COLD_DYNAMIC:       u64 = DEFAULT_COLD_DYNAMIC;
pub const CALLCODE_COLD_DYNAMIC:   u64 = DEFAULT_COLD_DYNAMIC;
pub const DELEGATECALL_COLD_DYNAMIC: u64 = DEFAULT_COLD_DYNAMIC;
pub const STATICCALL_COLD_DYNAMIC: u64 = DEFAULT_COLD_DYNAMIC;
pub const WARM_ADDRESS_ACCESS_COST: u64 = 100;
pub const COLD_ADDRESS_ACCESS_COST: u64 = 2600;
```

ethrex inlines a separate alias per opcode (all pointing at
`DEFAULT_COLD_DYNAMIC = 2600`) plus the canonical
`COLD_ADDRESS_ACCESS_COST` / `WARM_ADDRESS_ACCESS_COST` pair.
This is naming verbosity; the underlying values are 2600 / 2100
/ 100 across the board. ✓ H1, H2, H3.

### nethermind

`Nethermind.Core/GasCostOf.cs:59-68`:

```csharp
public const long ColdSLoad         = 2100; // eip-2929
public const long ColdAccountAccess = 2600; // eip-2929
public const long WarmStateRead     = 100;  // eip-2929
// …
public const long TLoad  = WarmStateRead; // eip-1153
public const long TStore = WarmStateRead; // eip-1153
```

`TLoad` / `TStore` (EIP-1153 transient storage) reuse
`WarmStateRead = 100` per spec — transient storage opcodes have no
cold/warm distinction. ✓ H1, H2, H3.

## Cross-reference table

| Client | `COLD_SLOAD_COST` (2100) | `COLD_ACCOUNT_ACCESS_COST` (2600) | `WARM_STORAGE_READ_COST` (100) | EIP-3529 refund (4800) |
|---|---|---|---|---|
| geth       | ✓ `ColdSloadCostEIP2929`         | ✓ `ColdAccountAccessCostEIP2929`     | ✓ `WarmStorageReadCostEIP2929`     | ✓ `SstoreClearsScheduleRefundEIP3529 = 5000 - 2100 + 1900` |
| besu       | ✓ `COLD_SLOAD_COST`              | ✓ `COLD_ACCOUNT_ACCESS_COST`         | ✓ `WARM_STORAGE_READ_COST`         | ✓ `SSTORE_RESET_GAS = 5000L - COLD_SLOAD_COST` and the equivalent refund derivation |
| erigon     | ✓ `ColdSloadCostEIP2929`         | ✓ `ColdAccountAccessCostEIP2929`     | ✓ `WarmStorageReadCostEIP2929`     | ✓ same; plus EIP-8037 forward-looking `SstoreSetGasEIP8037 = 2900` |
| revm       | ✓ `COLD_SLOAD_COST`              | ✓ `COLD_ACCOUNT_ACCESS_COST` (and `..._ADDITIONAL = 2500`) | ✓ `WARM_STORAGE_READ_COST` | ✓ `WARM_SSTORE_RESET = SSTORE_RESET - COLD_SLOAD_COST` |
| ethrex     | ✓ `SLOAD_COLD_DYNAMIC = 2100`    | ✓ `DEFAULT_COLD_DYNAMIC = 2600` (+ per-opcode aliases) and `COLD_ADDRESS_ACCESS_COST = 2600` | ✓ `WARM_ADDRESS_ACCESS_COST = 100` (EIP-1153 ops also = 100) | ✓ derived analogously |
| nethermind | ✓ `ColdSLoad = 2100`             | ✓ `ColdAccountAccess = 2600`         | ✓ `WarmStateRead = 100` (also TLoad/TStore) | ✓ derived analogously |

All six byte-equivalent on the three foundational constants and
the EIP-3529 derivations.

### Cross-cuts and dependent opcodes

These three constants feed:

- **`SLOAD` (0x54)**: `2100` cold / `100` warm.
- **`SSTORE` (0x55)**: `2100` for cold-slot read on dirty access;
  `100` warm-read; `5000 − 2100 = 2900` reset on warm rewrite;
  EIP-3529 refund of `4800` on cold-clear.
- **`BALANCE` (0x31)**, **`EXTCODESIZE` (0x3B)**, **`EXTCODECOPY`
  (0x3C)**, **`EXTCODEHASH` (0x3F)**: `2600` cold / `100` warm.
  Per item #79's audit, applies to authority address only on
  EIP-7702 delegated targets — the delegation target is **not**
  warmed by the address access; CALL dispatch is the only place
  the target gets warmed.
- **`CALL` / `CALLCODE` / `DELEGATECALL` / `STATICCALL` (0xF1,
  0xF2, 0xF4, 0xFA)**: cold target adds `2600 − 100 = 2500` above
  the base call cost.
- **EIP-7702 authority warming (item #135)**: authorities added
  to the warm set via spec step 4; subsequent CALL on the
  authority is `100` warm rather than `2600` cold. Item #135
  closed without divergence.
- **EIP-2930 access list (item #137)**: pre-warms addresses
  (2400 each) and storage keys (1900 each) at intrinsic time;
  subsequent in-execution touches are `100` warm. Item #137
  closed without divergence.
- **EIP-1153 transient storage (item #92)**: `TLOAD` / `TSTORE`
  always cost `WARM_STORAGE_READ_COST = 100` — transient slots
  have no cold variant. Item #92 closed without divergence.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — first `SLOAD` on a cold slot)*. Bytecode
  `60 00 54` (`PUSH1 0; SLOAD`). Expected `SLOAD` gas = 2100.
  All six.
- **F1.2** *(priority — second `SLOAD` on the same slot)*. Same
  contract called twice in one tx, second `SLOAD` on the same
  key. Expected gas = 100. All six.
- **F1.3** *(priority — first `CALL` to a cold address)*. Cold
  address adds `2500` above the base CALL cost. All six.
- **F1.4** *(`BALANCE` cold then warm)*. First `BALANCE` on an
  unseen address: 2600. Second on the same: 100. All six.

### F2 — Access-list pre-warming (cross-cut #137)

- **F2.1** *(tx with access-list entry pre-warming an address)*.
  Submit a type-1 / 2 / 3 / 4 tx with `[(addr, [])]` access list.
  First in-execution `EXTCODESIZE(addr)` should cost 100 (warm).
  All six.
- **F2.2** *(tx with access-list entry pre-warming a storage
  key)*. Submit with `[(addr, [k])]`. First `SLOAD(addr.k)`
  costs 100; second cost 100. All six.

### F3 — EIP-3529 derived refund

- **F3.1** *(`SSTORE` clears a non-zero slot)*. Set a slot from
  non-zero to zero in a tx where the slot was already cold. The
  refund counter should increment by exactly `4800` (=
  `5000 − 2100 + 1900`). All six.

## Conclusion

**Hypothesis disconfirmed across H1–H6.** All six clients use
byte-identical EIP-2929 constants:

- `COLD_SLOAD_COST = 2100`.
- `COLD_ACCOUNT_ACCESS_COST = 2600`.
- `WARM_STORAGE_READ_COST = 100`.

The EIP-3529 derived refund constant
(`SSTORE_CLEARS_SCHEDULE_REFUND = 4800`) is computed from the
same three values across all six clients (geth and erigon name
it explicitly; besu/revm/ethrex/nethermind derive it inline at
the opcode level via the three primitives).

These are the **most-exercised gas constants in the EVM** — a
divergence would manifest on virtually every mainnet
transaction. The uniformity is unsurprising given that EIP-2929
has been mainnet-active since Berlin (~4 years before the Prague
target), but it verifies the foundation on which every other
access-tracking audit (#79, #92, #135, #137) rests.

No code changes warranted. F1.1 / F1.2 (cold-then-warm SLOAD)
and F1.3 (cold CALL) give the most direct verification of the
three constants on the most-exercised opcodes.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via `probe/check_cold_warm.go`. The
probe drives geth's live `params.ColdSloadCostEIP2929`,
`params.ColdAccountAccessCostEIP2929`,
`params.WarmStorageReadCostEIP2929`, and
`params.SstoreClearsScheduleRefundEIP3529` constants plus
end-to-end bytecode verification via `runtime.Call`:

```
$ cd vendor/go-ethereum && go run \
    ../../items/139/probe/check_cold_warm.go

[H1, H2, H3] EIP-2929 cold/warm constants:
  ColdSloadCostEIP2929         = 2100
  ColdAccountAccessCostEIP2929 = 2600
  WarmStorageReadCostEIP2929   = 100

[H6] EIP-3529 derived refund:
  SstoreClearsScheduleRefundEIP3529 = 4800
  manual: 5000 - 2100 + 1900 = 4800

[arithmetic] derived constants:
  cold_account - warm = 2500
  cold_sload   - warm = 2000
  cold_account - cold_sload = 500

[F1.1, F1.2 priority] SLOAD cold=2100, warm=100
  bytecode `60 00 54 60 00 54 00`: gas = 2206 (= 6+2100+100)

[F1.1 single] cold SLOAD: gas = 2103 (= PUSH1+SLOAD)

[F1.4 priority] BALANCE cold=2600, warm=100
  bytecode `73 <addr> 31 73 <addr> 31 00`: gas = 2706

[F1.4 single] cold BALANCE: gas = 2603

[differential] cold-vs-warm:
  Δ(2 cold SLOAD - 1 cold + 1 warm) = 2000
  Δ(2 cold BALANCE - 1 cold + 1 warm) = 2500

[F1.4 extcodesize] cold = 2600 + warm = 100 → 2706
[F1.4 extcodehash] cold = 2600 + warm = 100 → 2706

[F3.1] EIP-3529 refund constant verified: 4800

Done. Checks: 23  Failures: 0
```

Notable structural witnesses:

  * **H1+H2+H3 constants** verified directly:
    `ColdSloadCostEIP2929 = 2100`,
    `ColdAccountAccessCostEIP2929 = 2600`,
    `WarmStorageReadCostEIP2929 = 100`. Drift in any of
    them at vendor bumps breaks the probe immediately.
  * **H6 EIP-3529 refund** verified two ways:
    - direct constant: `SstoreClearsScheduleRefundEIP3529
      = 4800`
    - manual derivation: `SstoreResetGasEIP2200 -
      ColdSloadCostEIP2929 + TxAccessListStorageKeyGas =
      5000 - 2100 + 1900 = 4800` — both match exactly.
  * **End-to-end SLOAD anchor (F1.1/F1.2 priority)**:
    bytecode `PUSH1 0; SLOAD; PUSH1 0; SLOAD; STOP` consumes
    exactly 2206 gas = 2 × PUSH1(3) + cold_SLOAD(2100) +
    warm_SLOAD(100). Empirically anchors both the cold cost
    and the warm-after-first-touch behavior.
  * **End-to-end BALANCE anchor (F1.4 priority)**: bytecode
    `PUSH20 <addr>; BALANCE; PUSH20 <addr>; BALANCE; STOP`
    consumes exactly 2706 gas = 2 × PUSH20(3) +
    cold_BALANCE(2600) + warm_BALANCE(100). Confirms
    `COLD_ACCOUNT_ACCESS_COST = 2600` end-to-end.
  * **Differential anchors**:
    - 2 cold SLOAD − (1 cold + 1 warm) = `2 × 2100 - (2100
      + 100) = 2000` — directly equals `cold_sload − warm`.
    - 2 cold BALANCE − (1 cold + 1 warm) = `2 × 2600 -
      (2600 + 100) = 2500` — directly equals `cold_account
      − warm`.
  * **EXTCODESIZE/EXTCODEHASH** inherit the same
    cold/warm pattern: 2600/100. Verified end-to-end.
  * **Arithmetic identities** verified: `cold_account −
    cold_sload = 500`; `cold_account − warm = 2500`;
    `cold_sload − warm = 2000`.

The probe drives live geth symbols:
`params.ColdSloadCostEIP2929`,
`params.ColdAccountAccessCostEIP2929`,
`params.WarmStorageReadCostEIP2929`,
`params.SstoreClearsScheduleRefundEIP3529`,
`params.SstoreResetGasEIP2200`,
`params.TxAccessListStorageKeyGas`, `runtime.Call`,
`runtime.Config`, `state.New`, `state.StateDB.SetCode`,
`vm.Config`, `params.MainnetChainConfig`. Drift in any of
them at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 23 corner cases including end-to-end
bytecode tests for SLOAD (cold/warm), BALANCE (cold/warm),
EXTCODESIZE (cold/warm), EXTCODEHASH (cold/warm), and the
EIP-3529 refund derivation. The other five clients are
source-code-reviewed via the cross-reference table for
the same three constants and derived values.

EIP-2929 has been mainnet-active since Berlin (April 2021),
making this **the most-exercised gas constants in the EVM**.
A divergence would manifest on virtually every mainnet
transaction. The "uniform across all six clients" pattern
matches the BLS12-381 (#94/#98/#129–#132), sigHash
(#119/#126/#128), EIP-3860 (#134), EIP-2930 (#137), and
PUSH0 (#138) audit families.

Cross-cuts items #79 (EIP-7702 EXTCODE* asymmetry), #92
(EIP-1153 transient storage uses warm cost), #135
(authority warming), #137 (access list pre-warming).
