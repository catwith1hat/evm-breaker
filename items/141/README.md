---
status: final
impact: none
last_update: 2026-05-08
builds_on: [135, 137, 139]
eips: [EIP-2929, EIP-3651]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v10.0.0-9-g274fb64411
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 141: EIP-3651 Warm COINBASE address at Prague

## Summary

EIP-3651 adds `block.coinbase` to the EIP-2929 access list at the
start of every transaction (Shanghai+). The first in-execution
touch of the coinbase address is therefore charged
`WARM_STORAGE_READ_COST = 100` (item #139) instead of the
pre-Shanghai `COLD_ACCOUNT_ACCESS_COST = 2600` — a saving of 2500
gas on the typical end-of-tx tip-transfer (`block.coinbase.transfer(builder_fee)`).

A divergence in the fork-gating, or in *whether* the coinbase is
seeded into the access list, would split state on every contract
that reads or calls the coinbase address. All six audited clients
(Fusaka checkouts) seed `coinbase` into the per-tx access list
identically, gated on Shanghai+. Hypothesis disconfirmed.

## Question

Per EIP-3651 (Shanghai):

- At every tx start (Shanghai+), `block.coinbase` is added to the
  EIP-2929 `accessed_addresses` set.
- Subsequent `BALANCE` / `CALL` / `EXTCODESIZE` /
  `EXTCODECOPY` / `EXTCODEHASH` on the coinbase costs
  `WARM_STORAGE_READ_COST = 100` instead of
  `COLD_ACCOUNT_ACCESS_COST = 2600`.
- The tip transfer at the end of the tx (priority fee → coinbase)
  benefits from the warming.

The check happens **per-tx** (not per-block), alongside the
EIP-2929 seeding of sender, destination, precompiles, and the
EIP-2930 access-list contents (#137). It is **gas-free** at
intrinsic time — no charge is added for the warming itself.

The research question covers (a) Shanghai+ fork-gating, (b)
per-tx vs per-block timing, (c) seeding alongside the other
EIP-2929 / EIP-2930 / EIP-7702 prewarm sources, and (d) the
2500-gas saving on first-access in execution.

Consensus relevance: a divergence — either pre-Shanghai
accidentally warming, or post-Shanghai accidentally not warming —
splits state on every block whose txs touch coinbase. MEV
builders make this very common in production.

## Hypotheses

- **H1.** All six pre-warm `block.coinbase` at tx start when
  Shanghai+ is active.
- **H2.** All six skip the warming pre-Shanghai (no accidental
  back-port).
- **H3.** All six perform the warming alongside other EIP-2929
  per-tx pre-warming (sender, destination, precompiles,
  EIP-2930 access list, EIP-7702 authorities — cross-cuts with
  #135 and #137).
- **H4.** The warming is per-tx scoped (cleared between txs in
  the same block), as defined by EIP-2929.

## Findings

### geth

`core/state/statedb.go:1404-1432` (`Prepare`):

```go
// - Add precompiles to access list (2929)
// - Add the contents of the optional tx access list (2930)
//
// Potential EIPs:
// - Reset access list (Berlin)
// - Add coinbase to access list (EIP-3651)
// - Reset transient storage (EIP-1153)
func (s *StateDB) Prepare(rules params.Rules, sender, coinbase common.Address, dst *common.Address, precompiles []common.Address, list types.AccessList) {
    if rules.IsEIP2929 && rules.IsEIP4762 {
        panic("eip2929 and eip4762 are both activated")
    }
    if rules.IsEIP2929 {
        // Clear out any leftover from previous executions
        al := newAccessList()
        s.accessList = al

        al.AddAddress(sender)
        if dst != nil {
            al.AddAddress(*dst)
        }
        for _, addr := range precompiles {
            al.AddAddress(addr)
        }
        for _, el := range list {
            al.AddAddress(el.Address)
            for _, key := range el.StorageKeys {
                al.AddSlot(el.Address, key)
            }
        }
        if rules.IsShanghai { // EIP-3651: warm coinbase
            al.AddAddress(coinbase)
        }
    }
    // …
}
```

`Prepare` is called **once per tx** (not per block). The fresh
`newAccessList()` at the top of the EIP-2929 block clears any
leftover from previous txs, and the Shanghai-gated
`al.AddAddress(coinbase)` at the bottom seeds the coinbase into
the new list. ✓ H1, H2, H3, H4.

### besu

`ethereum/core/.../mainnet/MainnetTransactionProcessor.java:80, 302-304`:

```java
protected final boolean warmCoinbase;

// … in transaction processing:
if (warmCoinbase) {
    eip2930WarmAddressList.add(miningBeneficiary);
}
```

The `warmCoinbase` flag is wired through the constructor (line 95)
and the builder (line 799), set to `true` in Shanghai+ protocol
specs (`MainnetProtocolSpecs.java`) and `false` (line 195) for
pre-Shanghai. The warming runs alongside the EIP-2930 access-list
seeding inside the same per-tx loop (`eip2930WarmAddressList`).
✓ H1, H2, H3, H4.

### erigon

`execution/state/intra_block_state.go:2186-2218` (`Prepare`):

```go
func (sdb *IntraBlockState) Prepare(rules *chain.Rules, sender, coinbase accounts.Address, dst accounts.Address,
    precompiles []accounts.Address, list types.AccessList, authorities []accounts.Address) error {
    // … debug trace …
    if rules.IsBerlin {
        sdb.accessList.Reset()                     // clear leftover
        al := &sdb.accessList

        al.AddAddress(sender)
        if !dst.IsNil() { al.AddAddress(dst) }
        for _, addr := range precompiles { al.AddAddress(addr) }
        for _, el := range list {
            address := accounts.InternAddress(el.Address)
            al.AddAddress(address)
            for _, key := range el.StorageKeys {
                al.AddSlot(address, accounts.InternKey(key))
            }
        }
        if rules.IsShanghai { // EIP-3651: warm coinbase
            al.AddAddress(coinbase)
        }
    }
    if rules.IsPrague {
        for _, addr := range authorities {
            sdb.AddAddressToAccessList(addr)
        }
    }
    // …
}
```

erigon shares the same control flow as geth (which it ports), with
the Prague-gated `for _, addr := range authorities` block adding
the EIP-7702 authorities (cross-cut with item #135 — that audit
covered the warming inside the auth-list processing path; here
they're pre-seeded into the access list at `Prepare` time as
well). ✓ H1, H2, H3, H4.

### revm

`crates/handler/src/pre_execution.rs:42-47`:

```rust
// Load coinbase
// EIP-3651: Warm COINBASE. Starts the `COINBASE` address warm
if spec.is_enabled_in(SpecId::SHANGHAI) {
    let coinbase = context.block().beneficiary();
    context.journal_mut().warm_coinbase_account(coinbase);
}
```

Just above (lines 35-39) the journal is reset for the new tx and
precompiles re-warmed; just below (lines 50-54) the EIP-2930
access list is loaded into the journal. The coinbase warming
happens between those two — same per-tx phase, same fork-gate.
✓ H1, H2, H3, H4.

### ethrex

`crates/vm/levm/src/vm.rs:770-781`:

```rust
let mut initial_accessed_addresses = FxHashSet::default();
let mut initial_accessed_storage_slots: FxHashMap<Address, FxHashSet<H256>> = FxHashMap::default();

// Add Tx sender to accessed accounts
initial_accessed_addresses.insert(env.origin);

// [EIP-3651] - Add coinbase to accessed accounts after Shanghai
if env.config.fork >= Fork::Shanghai {
    initial_accessed_addresses.insert(env.coinbase);
}

// Add precompiled contracts addresses to accessed accounts.
// …
```

The `initial_accessed_addresses` set is freshly default-constructed
per tx, so the warming is per-tx scoped. The Shanghai+ gate
`env.config.fork >= Fork::Shanghai` is the standard fork
predicate. Sender is added at line 776, coinbase at line 780,
precompiles at lines 783+. ✓ H1, H2, H3, H4.

### nethermind

`Nethermind.Evm/TransactionProcessing/TransactionProcessor.cs:690-700`:

```csharp
if (spec.UseHotAndColdStorage)
{
    if (spec.UseTxAccessLists)
        accessTracker.WarmUp(tx.AccessList); // eip-2930

    if (spec.AddCoinbaseToTxAccessList)
        accessTracker.WarmUp(VirtualMachine.BlockExecutionContext.Header.GasBeneficiary!);

    accessTracker.WarmUp(recipient);
    accessTracker.WarmUp(tx.SenderAddress!);
}
```

`spec.AddCoinbaseToTxAccessList` is defined at
`Nethermind.Core/Specs/IReleaseSpecExtensions.cs:25` as
`spec.IsEip3651Enabled`, which `Forks/16_Shanghai.cs:11` sets
to `true` (`spec.IsEip3651Enabled = true;`). Pre-Shanghai forks
return `false`, so the warming skips. ✓ H1, H2, H3, H4.

## Cross-reference table

| Client | Warming primitive | Fork gate | Per-tx scope | Pre-Shanghai behaviour |
|---|---|---|---|---|
| geth       | `al.AddAddress(coinbase)` (`statedb.go:1431`)                                  | `rules.IsShanghai`              | `newAccessList()` per `Prepare()` call | Shanghai gate skips; no warming |
| besu       | `eip2930WarmAddressList.add(miningBeneficiary)` (`MainnetTransactionProcessor.java:303`) | `warmCoinbase` field, set per protocol-spec | per-tx in tx-processing loop | `warmCoinbase = false` in pre-Shanghai specs |
| erigon     | `al.AddAddress(coinbase)` (`intra_block_state.go:2212`)                        | `rules.IsShanghai`              | `accessList.Reset()` per `Prepare()` | gate skips |
| revm       | `journal.warm_coinbase_account(coinbase)` (`pre_execution.rs:46`)              | `spec.is_enabled_in(SpecId::SHANGHAI)` | journal reset per tx | gate skips |
| ethrex     | `initial_accessed_addresses.insert(env.coinbase)` (`vm.rs:780`)                | `env.config.fork >= Fork::Shanghai` | freshly built per tx | gate skips |
| nethermind | `accessTracker.WarmUp(GasBeneficiary)` (`TransactionProcessor.cs:696`)         | `spec.AddCoinbaseToTxAccessList` (= `IsEip3651Enabled`) | per-tx access-tracker reset | `IsEip3651Enabled = false` pre-Shanghai |

All six observe identical observable behaviour: at Shanghai+,
`block.coinbase` is in the per-tx access list at the start of tx
execution; pre-Shanghai it isn't.

### Cross-cuts with prior audits

- **Item #137 (EIP-2930 access-list intrinsic gas)**: the
  EIP-3651 warming does **not** consume the per-address 2400 gas
  charged for EIP-2930 entries — coinbase is warmed for free as
  a Shanghai-protocol-mandated seed, parallel to sender /
  destination / precompiles.
- **Item #135 (EIP-7702 authority warming)**: EIP-7702 type-4
  txs additionally warm authorities post-recovery (step 4 of the
  spec). At `Prepare` time, the authorities are also pre-seeded
  into the access list (geth/erigon/revm/ethrex/nethermind/besu
  all do this — see `intra_block_state.go:2215-2218` for
  erigon). Independent of coinbase warming; both happen during
  per-tx preparation.
- **Item #139 (EIP-2929 cold/warm constants)**: the EIP-3651
  saving is exactly
  `COLD_ACCOUNT_ACCESS_COST − WARM_STORAGE_READ_COST = 2600 −
  100 = 2500` per first-access. The two audits compose: this
  one verifies the warming happens; #139 verifies the dollar
  amount of the saving.

### Builder fee-transfer pattern

Many MEV builders end txs with `block.coinbase.transfer(fee)`.

| Era | First-access cost on coinbase | CALL-with-value base | Total |
|---|---|---|---|
| Pre-Shanghai (cold) | 2600 | ~9000 (CALL incl. positive-value stipend etc.) | ≈ 11 600 |
| Shanghai+ (warm)    | 100  | ~9000                                          | ≈ 9 100 |

Net saving: 2500 per tx. All six clients save the same amount.

## Empirical tests

### F1 — Mainline canonical

- **F1.1** *(priority — first `BALANCE` on coinbase at Shanghai+)*.
  - **Pre-state:** Block built with a known coinbase address.
  - **Trigger:** Bytecode `<coinbase> BALANCE`.
  - **Per-client expected outcome:** Gas charged for `BALANCE`
    = 100 (warm); on every client the access list contains the
    coinbase entry from the start of tx execution.
  - **Divergence claim:** none expected.

- **F1.2** *(priority — `CALL` to coinbase with value)*. First
  `CALL` to coinbase with non-zero value: warm address access
  (100) + base CALL gas (9000-ish for value transfer) ≈ 9100.
  All six match.

- **F1.3** *(`EXTCODESIZE` / `EXTCODEHASH` / `EXTCODECOPY` on
  coinbase)*. All warm-cost (100). All six.

### F2 — Pre-Shanghai

- **F2.1** *(priority — first `BALANCE` on coinbase pre-Shanghai)*.
  - **Pre-state:** Chain configured so Shanghai is inactive at
    the block timestamp.
  - **Trigger:** Bytecode `<coinbase> BALANCE`.
  - **Per-client expected outcome:** Gas charged = 2600 (cold);
    coinbase is **not** in the per-tx access list. All six.
  - **Divergence claim:** none expected — verifies the
    fork-gate.

### F3 — Edge cases

- **F3.1** *(`sender == coinbase`)*. Both are seeded into the
  access list independently (set semantics — re-add is a no-op).
  No double-warm conflict; first `BALANCE` from inside execution
  costs 100. All six.

- **F3.2** *(`coinbase == address(0)`)*. The zero-address is a
  legal coinbase value (e.g. test setups, simulated payload
  builds). It still gets warmed; subsequent
  `EXTCODESIZE(address(0))` costs 100. All six.

- **F3.3** *(per-tx scoping across two txs in the same block)*.
  Two txs `T1, T2` in one block. After `T1` ends, the access
  list is cleared; `T2` begins with a fresh list that re-warms
  coinbase. Verifies H4. All six.

## Conclusion

**Hypothesis disconfirmed across H1–H4.** All six clients seed
`block.coinbase` into the per-tx EIP-2929 access list at
Shanghai+, alongside the other Berlin/Shanghai/Prague pre-warming
sources (sender, destination, precompiles, EIP-2930 access list,
EIP-7702 authorities). The fork-gating idioms vary
(`rules.IsShanghai`, `spec.is_enabled_in(SpecId::SHANGHAI)`,
`fork >= Fork::Shanghai`, `spec.IsEip3651Enabled`,
`warmCoinbase` flag) but the observable behaviour is identical.

EIP-3651 has been mainnet-active since Shanghai (March 2023, ~2
years before the Prague target) and is exercised on most blocks
(MEV builder fee-transfer pattern). Cross-cuts with #135
(authority warming), #137 (access list intrinsic), and #139
(cold/warm constants) are all consistent.

No code changes warranted. F1.1 (warm `BALANCE`) and F2.1
(pre-Shanghai cold `BALANCE`) give the simplest verification —
the 2500-gas delta between the two is the entire EIP-3651 effect.
F3.3 (per-tx scoping) verifies the access list is correctly
cleared between txs in the same block.

## Empirical anchor

Re-verified at 2026-05-08 against `vendor/go-ethereum`
`v1.17.2-107-gefd6cdcff` via
`probe/check_warm_coinbase.go`. The probe drives geth's
live `runtime.Call` with bytecode that exercises COINBASE +
external-touch opcodes:

```
$ cd vendor/go-ethereum && go run \
    ../../items/141/probe/check_warm_coinbase.go

[F1.1 priority] Shanghai+ COINBASE; BALANCE = 102 gas
                (= 2 COINBASE + 100 warm BALANCE)
[F2.1 priority] pre-Shanghai COINBASE; BALANCE = 2602 gas
                (= 2 COINBASE + 2600 cold BALANCE)
[Δ saving] 2602 - 102 = 2500 = ColdAccount(2600) - Warm(100)

[F1.2] CALL to coinbase: pre-Shanghai vs Shanghai delta = 2500

[F1.3] EXTCODESIZE on coinbase: warm 102 / cold 2602
[F1.3'] EXTCODEHASH on coinbase: warm 102 / cold 2602

[F3.1] sender == coinbase: warm = 102 (set semantics; both seed
                              the same address; idempotent re-add)
[F3.2] coinbase = address(0) (with non-zero sender):
       Shanghai = 102 (warm); pre-Shanghai = 2602 (cold)

[2× BALANCE same tx] Shanghai 2× COINBASE+BALANCE = 204
                     pre-Shanghai = 2704 (cold then warm)
                     delta = 2500

[arithmetic] saving = ColdAccount(2600) − Warm(100) = 2500

Done. Checks: 22  Failures: 0
```

Notable structural witnesses:

  * **F1.1 priority anchor**: Shanghai+ COINBASE; BALANCE
    consumes 102 gas (= 2 + 100). Since the canonical
    cold-BALANCE cost is 2600, the warming saves exactly
    2500 gas on the first touch.
  * **F2.1 priority pre-Shanghai control**: same bytecode
    consumes 2602 gas (= 2 + 2600) with Shanghai/Cancun/
    Prague/Osaka all set to far-future. Confirms the
    fork-gating skip works — coinbase is NOT warmed.
  * **Δ = 2500 anchor**: Shanghai vs pre-Shanghai delta is
    exactly 2500 = `ColdAccountAccessCostEIP2929 -
    WarmStorageReadCostEIP2929`. Verified algebraically
    against the EIP-2929 constants from item #139.
  * **F1.2 CALL anchor**: CALL to coinbase reproduces the
    same 2500-gas delta. The cold-vs-warm address access
    cost on the CALL target is the same constant.
  * **F1.3 / F1.3' EXTCODE* anchors**: `EXTCODESIZE` and
    `EXTCODEHASH` on coinbase both follow the warm/cold
    pattern (102 / 2602) — confirms EIP-3651's warming
    applies to all account-access opcodes uniformly.
  * **F3.1 set semantics**: `sender == coinbase` still
    yields warm BALANCE (102) — re-adding the same address
    to the access list is idempotent.
  * **F3.2 zero-coinbase**: `coinbase = address(0)` (with a
    non-zero sender so address(0) isn't warmed via sender
    seeding) is warmed at Shanghai+ (102) and not warmed
    pre-Shanghai (2602). Confirms the warming applies even
    to the zero address.
  * **Same-tx 2× BALANCE**: at Shanghai, both BALANCEs are
    warm (= 200 gas total); pre-Shanghai, the first is cold
    and the second is warm (= 2700 gas). The 2500-gas delta
    is exactly the EIP-3651 saving on the first touch.
  * **Arithmetic identity** with #139: saving =
    `params.ColdAccountAccessCostEIP2929 -
    params.WarmStorageReadCostEIP2929 = 2500` — directly
    from the constants verified in item #139.

The probe drives live geth symbols: `runtime.Call`,
`runtime.Config.Coinbase`, `runtime.Config.Origin`,
`state.New`, `state.StateDB.SetCode`, `vm.Config`,
`params.MainnetChainConfig`, `params.ColdAccountAccessCostEIP2929`,
`params.WarmStorageReadCostEIP2929`. Drift in any of them
at vendor bumps breaks the probe immediately.

Status promoted to `final`. Hypothesis-disconfirmed
(uniform-strict across all six clients) anchored on the
geth side via 22 corner cases including the priority
F1.1/F2.1 differential anchor (the entire EIP-3651 effect
= 2500 gas), F1.2 CALL anchor, F1.3/F1.3' EXTCODE*
anchors, and the F3.2 zero-coinbase edge case.

EIP-3651 has been mainnet-active since Shanghai (March
2023) and is exercised on most blocks (MEV builder
fee-transfer pattern). Cross-cuts items #135 (authority
warming), #137 (access list intrinsic), and #139 (cold/warm
constants).
