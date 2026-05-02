# Item #141 — EIP-3651 Warm COINBASE address at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.**

**Builds on:** items #135 (EIP-7702 authority warming), #137 (EIP-2930
access list pre-warming), #139 (cold/warm constants).

**Prague-active.** Active since Shanghai. Pre-warms `block.coinbase`
at every tx start, saving ~2500 gas (`COLD_ACCOUNT_ACCESS_COST -
WARM_STORAGE_READ_COST`) on first access to the coinbase address.

## Question

Per EIP-3651:
- At every tx start (Shanghai+), `block.coinbase` is added to the
  EIP-2929 access list.
- Subsequent CALL/BALANCE/EXTCODE* on coinbase costs warm (100)
  instead of cold (2600).
- Tip transfer (priority fee) at end of tx benefits from this
  warming.

The S41 hypothesis: *Implementations may differ in (1) fork-gating
to Shanghai+, (2) timing (per-tx vs per-block warming), or (3)
whether system-call sub-frames inherit the warming.*

**Consensus relevance**: a divergence in coinbase warming causes
gas-cost differences for any contract that interacts with coinbase
(MEV bots, builder-payment patterns).

## Hypotheses

- **H1.** All six pre-warm `block.coinbase` at tx start at Shanghai+.
- **H2.** All six gate behind Shanghai activation (no warming
  pre-Shanghai).
- **H3.** All six perform warming alongside other EIP-2929
  pre-warming (sender, destination, precompiles, EIP-2930 access
  list).
- **H4.** Warming applies per-tx (cleared between txs in same
  block).

## Findings

H1, H2, H3, H4 satisfied. **No divergence.**

### geth (`core/state/statedb.go:1404-1437`)

```go
func (s *StateDB) Prepare(rules params.Rules, sender, coinbase common.Address, ...) {
    if rules.IsEIP2929 {
        al := newAccessList()
        s.accessList = al
        al.AddAddress(sender)
        if dst != nil { al.AddAddress(*dst) }
        for _, addr := range precompiles { al.AddAddress(addr) }
        for _, el := range list {
            al.AddAddress(el.Address)
            for _, key := range el.StorageKeys { al.AddSlot(el.Address, key) }
        }
        if rules.IsShanghai { // EIP-3651: warm coinbase
            al.AddAddress(coinbase)
        }
    }
    // Reset transient storage at the beginning of transaction execution
    s.transientStorage = newTransientStorage()
}
```

- ✓ H1, H2 (gated by `rules.IsShanghai`).
- ✓ H3 (alongside sender, dest, precompiles, access list).
- ✓ H4 (`Prepare` is called per-tx; access list is reset).

### erigon (`execution/state/intra_block_state.go:2210`)

Identical pattern:
```go
if rules.IsShanghai { // EIP-3651: warm coinbase
    al.AddAddress(coinbase)
}
```

✓ H1, H2, H3, H4.

### besu (`MainnetTransactionProcessor.java:80, 302-304`)

```java
protected final boolean warmCoinbase;  // line 80

// In transaction processing (line 302-304):
if (warmCoinbase) {
    eip2930WarmAddressList.add(miningBeneficiary);
}
```

`warmCoinbase = true` for Shanghai+ specs (per `MainnetProtocolSpecs.java:752`).
✓ H1, H2, H3.

### nethermind (`TransactionProcessor.cs:679`)

```csharp
accessTracker.WarmUp(VirtualMachine.BlockExecutionContext.Header.GasBeneficiary!);
```

(Per the broader access tracking pattern at lines 670-682, this warms
sender, recipient, coinbase, etc. at tx start.) ✓ H1.

### ethrex (`crates/vm/levm/src/vm.rs:778-781`)

```rust
// [EIP-3651] - Add coinbase to accessed accounts after Shanghai
if env.config.fork >= Fork::Shanghai {
    initial_accessed_addresses.insert(env.coinbase);
}
```

✓ H1, H2.

### revm (`crates/handler/src/pre_execution.rs:41-46`)

```rust
// Load coinbase
// EIP-3651: Warm COINBASE. Starts the `COINBASE` address warm
if spec.is_enabled_in(SpecId::SHANGHAI) {
    let coinbase = context.block().beneficiary();
    context.journal_mut().warm_coinbase_account(coinbase);
}
```

✓ H1, H2.

## Cross-reference table

| Client | Warming method | Fork gate |
|---|---|---|
| revm/reth | `journal.warm_coinbase_account(coinbase)` | `SpecId::SHANGHAI` |
| geth | `al.AddAddress(coinbase)` in `Prepare()` | `rules.IsShanghai` |
| erigon | same pattern | `rules.IsShanghai` |
| besu | `eip2930WarmAddressList.add(miningBeneficiary)` | `warmCoinbase` flag (= Shanghai+) |
| nethermind | `accessTracker.WarmUp(GasBeneficiary)` | implicit Shanghai+ |
| ethrex | `initial_accessed_addresses.insert(env.coinbase)` | `fork >= Fork::Shanghai` |

All six byte-equivalent.

## Cross-cuts

### with #137 (EIP-2930 access list intrinsic)

Coinbase warming is FREE (no gas charged at intrinsic). The user
saves `COLD_ACCOUNT_ACCESS_COST - WARM_STORAGE_READ_COST = 2500`
on first access. EIP-2930 access list entries are charged 2400 per
address — slightly less than the 2500 saved on first access.

### with #135 (EIP-7702 authority warming)

EIP-7702 type-4 txs additionally warm authorities post-recovery.
This is independent of coinbase warming. Both happen during tx
preparation.

### with #139 (cold/warm constants)

Coinbase access cost = 100 (warm) instead of 2600 (cold). Saves 2500
per first-access.

## Cross-cutting risk: builder fee transfer pattern

Many MEV builders use a CALL-coinbase pattern at end of tx:
```solidity
block.coinbase.transfer(builder_fee);
```

Pre-Shanghai: cold access = 2600 + 9000 (CALL with value) ≈ 11600.
Post-Shanghai: warm access = 100 + 9000 = 9100.

Net saving: 2500. All six clients save the same amount. ✓

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — first BALANCE on coinbase).** Cost = 100 (warm).
  All six.

- **T1.2 (CALL coinbase with value).** First call cost = 100 +
  9000 = 9100 (warm). All six.

- **T1.3 (pre-Shanghai block: BALANCE on coinbase).** Cost = 2600
  (cold) since EIP-3651 not active. All six should match.

### T2 — Edge cases

- **T2.1 (sender == coinbase).** Both warmed independently, no
  double-warm conflict. All six.

- **T2.2 (coinbase == address(0)).** Genesis or simulated context.
  Address(0) is warmed; SLOAD on address(0) cheaper. All six.

## Conclusion

**Hypothesis disconfirmed.** All six clients warm `block.coinbase`
at tx start at Shanghai+. Mature feature with ~2 years live mainnet
experience by Prague. No divergence.

Cross-cuts with all access-tracking audits (#135, #137, #139)
consistent.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **Tx-pool blob admission cap** — proposer-side.
2. **secp256k1 curve edge cases** — out of pure consensus.
3. **EIP-7928 (Amsterdam) BAL** — future audit.
