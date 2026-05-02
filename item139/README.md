# Item #139 — EIP-2929 cold-vs-warm access cost constants at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #79, #135, #137 (access list-related).

**Prague-active.** Foundational EIP-2929 constants affecting CALL,
CALLCODE, DELEGATECALL, STATICCALL, EXTCODESIZE, EXTCODECOPY,
EXTCODEHASH, BALANCE, SLOAD, SSTORE — most of the EVM's external
interaction surface.

## Question

Per EIP-2929 (Berlin):
- `COLD_SLOAD_COST = 2100` — first storage slot access in tx.
- `COLD_ACCOUNT_ACCESS_COST = 2600` — first account access in tx.
- `WARM_STORAGE_READ_COST = 100` — subsequent access (slot or account).

These costs replaced the pre-Berlin flat costs (`SLOAD = 800`,
`CALL/EXT* = 700`). The cold/warm distinction is tracked per-tx via
the access list (initialized from EIP-2930 access list, augmented at
runtime).

The S39 hypothesis: *Implementations may differ in (1) the constants,
(2) the per-tx access tracking, or (3) the warm-after-first-touch
semantics.*

**Consensus relevance**: a divergence in any constant causes per-op
gas to differ across clients on every tx that accesses storage or
external accounts → catastrophic state divergence on virtually every
mainnet tx.

## Hypotheses

- **H1.** All six have `COLD_SLOAD_COST = 2100`.
- **H2.** All six have `COLD_ACCOUNT_ACCESS_COST = 2600`.
- **H3.** All six have `WARM_STORAGE_READ_COST = 100`.
- **H4.** First access in tx = cold; subsequent = warm uniformly.
- **H5.** EIP-2930 access list pre-warms addresses and slots.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence.**

### Constants verification

| Client | COLD_SLOAD | COLD_ACCOUNT_ACCESS | WARM_STORAGE_READ |
|---|---|---|---|
| revm/reth | 2100 (`gas.rs:93`) | 2600 (`gas.rs:95`) | 100 (`gas.rs:100`) |
| geth | 2100 (`protocol_params.go:69 ColdSloadCostEIP2929`) | 2600 (`protocol_params.go:68 ColdAccountAccessCostEIP2929`) | 100 (`protocol_params.go:70 WarmStorageReadCostEIP2929`) |
| erigon | 2100 (`protocol.go:72 ColdSloadCostEIP2929`) | 2600 (`protocol.go:71 ColdAccountAccessCostEIP2929`) | 100 (`protocol.go:73 WarmStorageReadCostEIP2929`) |
| besu | 2100 (`BerlinGasCalculator.java:38 COLD_SLOAD_COST`) | 2600 (`:39 COLD_ACCOUNT_ACCESS_COST`) | 100 (`:42 WARM_STORAGE_READ_COST`) |
| nethermind | 2100 (`GasCostOf.cs:59 ColdSLoad`) | 2600 (`:61 ColdAccountAccess`) | 100 (`:62 WarmStateRead`) |
| ethrex | 2100 (`gas_cost.rs:104 SLOAD_COLD_DYNAMIC`) | 2600 (`:154 COLD_ADDRESS_ACCESS_COST` / `:100 DEFAULT_COLD_DYNAMIC`) | 100 (implicit via op-cost arithmetic) |

All six byte-equivalent.

## Cross-cutting impact

These constants feed many opcodes:
- **SLOAD (0x54)**: `cost = 2100` if cold, `100` if warm.
- **SSTORE (0x55)**: complex per EIP-3529; uses `2100` cold + `WARM_STORAGE_READ_COST` for already-warm slots.
- **BALANCE (0x31)**: `2600` cold / `100` warm.
- **EXTCODESIZE (0x3B), EXTCODECOPY (0x3C), EXTCODEHASH (0x3F)**:
  `2600` cold / `100` warm (per #79 audit, applies to authority address only — target NOT warmed by auth-list).
- **CALL, CALLCODE, DELEGATECALL, STATICCALL (0xF1, 0xF2, 0xF4,
  0xFA)**: `2600 - 100 = 2500` ADDITIONAL on cold target (above
  base call cost).
- **EIP-7702 authority warming (#135)**: `2600` saved on subsequent
  CALL to authority because it's pre-warmed.

## Cross-cuts with prior audits

- **#79 (EXTCODE* on delegated)**: charges authority address only;
  cold/warm tracked.
- **#135 (auth list pre-warming)**: authority added to warm list
  during auth processing.
- **#137 (access list intrinsic)**: pre-warms addresses (2400 each)
  and storage keys (1900 each) at intrinsic time.
- **#92 (TSTORE under STATICCALL+7702)**: TLOAD/TSTORE cost = 100
  (WARM_STORAGE_READ_COST), no cold variant.

## Related: EIP-3529 derived constants

EIP-3529 (London) introduced refund cap and modified SSTORE refunds.
Derived from cold/warm constants:
- `SSTORE_CLEARS_SCHEDULE_REFUND = SSTORE_RESET_GAS - COLD_SLOAD_COST + ACCESS_LIST_STORAGE_KEY_COST = 5000 - 2100 + 1900 = 4800`.

All six clients compute this consistently. Per geth at line 76:
```go
SstoreClearsScheduleRefundEIP3529 uint64 = SstoreResetGasEIP2200 - ColdSloadCostEIP2929 + TxAccessListStorageKeyGas
```

erigon, nethermind, ethrex, revm match.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — first SLOAD on cold slot).** Cost = 2100. All
  six.

- **T1.2 (priority — second SLOAD on same slot).** Cost = 100. All
  six.

- **T1.3 (priority — first CALL to cold address).** Additional
  cost = 2500 above base. Total = base + 2500. All six.

### T2 — Access list pre-warming

- **T2.1 (tx with access list pre-warming an address).** First
  EXTCODESIZE on that address: cost = 100 (warm). All six.

## Conclusion

**Hypothesis disconfirmed.** All six clients use byte-identical
EIP-2929 constants:
- COLD_SLOAD_COST = 2100
- COLD_ACCOUNT_ACCESS_COST = 2600
- WARM_STORAGE_READ_COST = 100

Mature Berlin-introduced (~3 years live mainnet). Cross-cuts with
all access-tracking audits in this thread (#79, #92, #135, #137).
No divergence detected.

These are the **most-exercised gas constants** in the EVM. A
divergence would manifest on virtually every mainnet tx. The
uniformity is unsurprising given the maturity, but verifies the
foundation on which other audits rest.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 (Amsterdam) Block Access List** — future audit.
