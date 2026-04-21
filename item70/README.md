# Item #70 — SELFDESTRUCT (0xFF) at Prague (post-EIP-6780)

**Status:** no-divergence-pending-fuzzing — audited 2026-04-21.

Six-client audit of SELFDESTRUCT under EIP-6780 semantics (active since Cancun, therefore also Prague): balance transfer to beneficiary happens unconditionally, but account deletion only occurs if the executing account was CREATED in the same transaction. Six implementations, six structurally different ways of arriving at the same 2×2 semantic matrix `(sameTxCreate? × selfTarget?)`.

This is the Ethereum opcode with the greatest gap between "simple spec" and "complex implementation": the spec is a 2×2 truth table, but each client encodes it with different control flow, and the self-to-self balance-burn edge case trips up naive implementations. All six currently agree.

## Surfaces audited

1. **Static-context rejection.** SELFDESTRUCT inside a STATICCALL frame halts with `ErrWriteProtection` / `ILLEGAL_STATE_CHANGE` / `StaticCallViolation` / `OpcodeNotAllowedInStaticContext` / frame-level halt, consuming all remaining gas.
2. **Stack pop order.** One item: the 160-bit beneficiary address (top 96 bits masked off).
3. **Base gas 5000.** `SelfdestructGasEIP150` — same constant since Tangerine Whistle.
4. **Cold/warm beneficiary access.** EIP-2929 cold-access cost 2600 / warm 0 (constant is `ColdAccountAccessCostEIP2929`). Precompiles are always warm.
5. **New-account creation gas 25000.** `CreateBySelfdestructGas` — charged iff beneficiary is **empty** (EIP-161 empty: nonce=0, balance=0, code=empty, i.e. account effectively non-existent) AND **the executing contract's balance is non-zero** (so a positive transfer would create the account). Not charged if beneficiary exists but has zero balance, and not charged if balance-to-transfer is zero.
6. **Refund suppression post-EIP-3529.** The 24000 refund (`SelfdestructRefundGas`) is zero at Prague. geth's `refundsEnabled=false` path; revm's `selfdestruct_refund()` returns 0 in post-London specs; ethrex/besu/nethermind don't charge the refund.
7. **EIP-6780 deletion gate.** Deletion happens iff the executing account was created in the same transaction. All six clients track this via a "created-in-tx" bit: geth's `stateObject.newContract`, erigon's `IsNewContract`, besu's `frame.wasCreatedInTransaction`, nethermind's `AccessTracker.CreateList.Contains`, revm's `acc.is_created_locally`, ethrex's `substate.is_account_created`.
8. **Balance transfer semantics (4-case matrix).**
   - **newContract + self != beneficiary:** balance → beneficiary, account deleted, balance zero.
   - **newContract + self == beneficiary:** balance BURNED (transferred to self, then zeroed by deletion). Net: balance destroyed.
   - **!newContract + self != beneficiary:** balance → beneficiary, account persists with zero balance.
   - **!newContract + self == beneficiary:** no-op. Balance stays on self (implementation detail: clients arrange `net-zero sub+add` or explicit skip).
9. **Journal rollback on REVERT.** All destructive effects — balance transfer, deletion mark, access-list warming — are recorded on the journal and rolled back on REVERT. Six clients use snapshot-based journaling.
10. **Frame exit.** Opcode halts the frame with a STOP-like status (no return data).
11. **Deletion timing.** Account is marked for destruction but not actually removed from state until end-of-transaction cleanup. SELFDESTRUCT followed by CALL back to the same contract in the same tx: code is still executable until transaction end.

## Per-client constants (uniform)

| Constant | geth | revm | erigon | nethermind | besu | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| Static gas | `params.SelfdestructGasEIP150 = 5000` | `selfdestruct_gas_cost` in gas table | same | `GasCostOf.SelfDestructEip150 = 5000` | `FRONTIER... = 5000` | `SELFDESTRUCT_STATIC = 5000` |
| Cold account access | `params.ColdAccountAccessCostEIP2929 = 2600` | `cold_account_additional_cost` | same | `GasCostOf.ColdAccountAccess = 2600` | `getColdAccountAccessCost = 2600` | `COLD_ADDRESS_ACCESS_COST = 2600` |
| New-account gas | `params.CreateBySelfdestructGas = 25000` | via `selfdestruct_cost(true, ...)` | same | `ConsumeNewAccountCreation` | via `selfDestructOperationGasCost` | `SELFDESTRUCT_DYNAMIC = 25000` |
| Refund (post-3529) | 0 (refundsEnabled=false) | 0 (`selfdestruct_refund()`) | 0 | 0 | 0 | 0 (`SELFDESTRUCT_REFUND` exists but unused post-London) |

Source pointers:

- **geth:** `core/vm/instructions.go:909` (`opSelfdestruct6780`: static check, pop beneficiary, GetBalance, SubBalance(self), AddBalance(beneficiary), `SelfDestruct6780(self)`, halt with `errStopToken`). `core/vm/instructions.go:890` (pre-6780 variant `opSelfdestruct` kept for non-Cancun forks). `core/vm/eips.go:316` (`enable6780`: swaps the jump-table entry to use `opSelfdestruct6780` + `gasSelfdestructEIP3529`). `core/vm/operations_acl.go:224` (`makeSelfdestructGasFn`: cold-access 2600 if not in access list, +25000 if beneficiary empty AND balance non-zero, refund skipped when `refundsEnabled=false`). `core/state/statedb.go:512` (`SelfDestruct6780`: if `stateObject.newContract` delegate to `SelfDestruct`, else return balance without modification — this is the gate).
- **erigon:** `execution/vm/instructions.go:1328` (`opSelfdestruct6780`: static check, pop, GetBalance, `IsNewContract(self)` check, branch on `newContract`: if newContract → SubBalance + AddBalance-if-different + Selfdestruct; else if `self != beneficiary` → SubBalance + AddBalance; else no-op. Line 1357 adds an Amsterdam-only EIP-7708 transfer log — dormant at Prague). `execution/vm/eips.go:314` (jump-table swap at Cancun fork).
- **besu:** `evm/src/main/java/org/hyperledger/besu/evm/operation/SelfDestructOperation.java` full file. Static check first (line 75), pop beneficiary, warm-up-and-get-access-cost (82), compute `staticCost = baseCost + beneficiaryAccessCost` (86), gas check (88), compute full `cost = selfDestructOperationGasCost(beneficiary, balance)` which includes +25000 if beneficiary-is-empty-and-balance-nonzero (97), gas check (102), `willBeDestroyed = !eip6780Semantics || wasCreatedInTransaction(originator)` (124), decrement/increment balance universally (128-129), `addSelfDestruct` + `setBalance(ZERO)` only if `willBeDestroyed` (141-144). The `EIP-8037 chargeSelfDestructNewAccountStateGas` hook (106-117) is a Prague-no-op (Amsterdam-only). The `EIP-7708 transferLogEmitter.emitSelfDestructLog` (131-136) is also dormant (`NOOP` emitter).
- **nethermind:** `src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:196` (`InstructionSelfDestruct<TGasPolicy, TEip8037, TEip7708>`). Static check (209), consume base gas via `ConsumeSelfDestructGas` (215), pop beneficiary (220), consume account-access gas via `ConsumeAccountAccessGas` (225), compute `createInSameTx = AccessTracker.CreateList.Contains(executingAccount)` (229), mark ToBeDestroyed if allowed (232-233), GetBalance (236), determine `chargesNewAccount` based on inheritor state (243-247), consume new-account gas via `ConsumeNewAccountCreation<TEip8037>` (249), CreateAccount-or-AddToBalance-or-no-op (254-261), SPECIAL CASE: `selfdestructOnlyOnSameTx && !createInSameTx && inheritor == executingAccount` → early-return Stop without subtracting (264-266) — this preserves balance on self in Case D, SubtractFromBalance otherwise (271).
- **revm:** `crates/interpreter/src/instructions/host.rs:349` (`selfdestruct`: `require_non_staticcall!`, pop target, compute `selfdestruct_cold_cost`, defensive-skip-if-insufficient, call `host.selfdestruct(address, target, skip_cold_load)`, charge `selfdestruct_cost(had_value && !target_exists, is_cold)`, record refund only if `!previously_destroyed`, halt). `crates/context/src/journal/inner.rs:628` (the host-side `selfdestruct`: load beneficiary account (with cold check), if `address != target` transfer balance, determine destroyed_status, gate on `acc.is_created_locally() || !cancun_enabled` → mark destructed + zero balance, else leave intact). `crates/context/interface/src/cfg/gas.rs` (constants).
- **ethrex:** `crates/vm/levm/src/opcode_handlers/system.rs:517` (`OpSelfDestructHandler`). Static check (521), pop beneficiary (525), compute cold/empty/balance flags (528-530), charge via `gas_cost::selfdestruct(cold, empty, balance, fork)` (574-579 for pre-Amsterdam path which includes Prague), BAL recording (dormant at Prague since `bal_recorder` is None). Then at line 597: if `fork >= Cancun` → `vm.transfer(to, beneficiary, balance)`, if `is_account_created(to)` → zero balance + add to selfdestruct set; else (pre-Cancun) → `increase_account_balance(beneficiary, balance)` + zero + add-to-selfdestruct (legacy path). `crates/vm/levm/src/gas_cost.rs:95-97,566-599` (constants and `selfdestruct_base`/`selfdestruct` fns).

## 2×2 Semantic Matrix (Prague = post-6780)

Let `C = newContract?` (created in same tx), `S = (self == beneficiary)?`.

| Case | C | S | Final balance on self | Final balance on beneficiary | Destroyed? |
| --- | :-: | :-: | --- | --- | :-: |
| A | Y | N | 0 | +original | Yes (marked, deleted at tx end) |
| B | Y | Y | 0 | 0 (= self) | Yes — balance BURNED |
| C | N | N | 0 | +original | No (account persists with zero balance) |
| D | N | Y | original (unchanged) | original (= self, unchanged) | No (account preserved intact) |

All six clients produce identical final state in all four cases. Case B (burn on newContract self-destruct to self) and Case D (no-op on non-newContract self-destruct to self) are the edge cases; each client implements them via slightly different control flow, but the state transition matches.

## Implementation comparison (Case-by-Case)

| Step | geth | erigon | besu | nethermind | revm | ethrex |
| --- | --- | --- | --- | --- | --- | --- |
| A (Y, N) | SubBalance(self)→0 + AddBalance(bene)+bal + SelfDestruct6780→SelfDestruct→marked | SubBalance + AddBalance-if-diff + Selfdestruct→marked | decrementBalance(self) + incrementBalance(bene) + addSelfDestruct + setBalance(self, 0) | SubtractFromBalance + AddToBalance + ToBeDestroyed | transfer inside journal + mark_selfdestructed + zero balance | transfer(to, bene, bal) + zero self + add_selfdestruct |
| B (Y, Y) | Sub→0 + Add→bal + SelfDestruct→zero | Sub(self) + SKIP AddBalance + Selfdestruct→marked | dec(self)→0 + inc(self)→bal + setBalance(0) → final 0 | ToBeDestroyed + SKIP AddToBalance(self) + log + SubtractFromBalance→0 | transfer is SKIPPED (address == target) + `balance=U256::ZERO` in mark path | transfer(to, to, bal) net-zero + zero self + add_selfdestruct |
| C (N, N) | Sub + Add + SelfDestruct6780 → returns without change | Sub + Add (no Selfdestruct, since !newContract) | dec(self) + inc(bene) — no addSelfDestruct (willBeDestroyed=false) | AddToBalance(bene) + SubtractFromBalance(self) | transfer inside journal, `is_created_locally=false` → no destruct | transfer(to, bene, bal), no zero/destruct (not `is_account_created`) |
| D (N, Y) | Sub→0 + Add→bal + SelfDestruct6780 returns unchanged → net bal | SKIP both branches | dec + inc (net bal) — no addSelfDestruct | Early-return Stop (no sub, no add, no destroy) | transfer SKIPPED (address == target), `is_created_locally=false` → no destruct, balance untouched | transfer(to, to, bal) net-zero |

All 24 cells produce identical state. The structural differences are in how self-to-self and non-newContract cases are arranged to avoid spurious balance changes:

- **geth/besu:** always Sub+Add (for self-to-self the net is zero); destroy-zeroing only if destroyed.
- **erigon:** explicit branching on self==bene to skip AddBalance in the newContract case (Case B preserves the Sub).
- **nethermind:** explicit Case-D early-return goto-Stop to avoid any balance change.
- **revm:** `if address != target` guard skips the transfer entirely for self-to-self.
- **ethrex:** transfer() is net-zero for self-to-self; subsequent zeroing is gated on `is_account_created`.

## Gas accounting

Total gas = **5000 (static) + cold/warm (2600 / 0) + new-account (25000 if bene empty & balance > 0)**. No memory. No word cost. No refund (post-EIP-3529).

Edge: If the beneficiary is a precompile (addresses 0x01..0x13 at Prague including 0x11=BLS12-381-G1-ADD through 0x13), it is pre-warmed at transaction start (per EIP-2929), so cold cost is 0.

Edge: If beneficiary equals self, `AddressInAccessList(self)` is always true (the executing account is auto-warmed on entry to its frame), so cold cost is 0.

## Access-list warming effects

SELFDESTRUCT warms the beneficiary address (EIP-2929). Even on OOG after warm-up, the warming persists (journaled as addressChange) and is rolled back only on REVERT of the frame. Subsequent EXTCODESIZE/BALANCE/etc. on the same beneficiary in the same frame pay warm cost.

## Fuzzing vectors

S1. Case A: contract created in same tx, SELFDESTRUCT to different address. Expected: balance transferred, marked destructed, beneficiary warms, gas = 5000 + cold/warm.
S2. Case B: contract created in same tx, SELFDESTRUCT to self. Expected: balance burned (zeroed), marked destructed.
S3. Case C: pre-existing contract, SELFDESTRUCT to different address. Expected: balance transferred, contract PERSISTS with zero balance.
S4. Case D: pre-existing contract, SELFDESTRUCT to self. Expected: no-op, balance unchanged, contract persists.
S5. SELFDESTRUCT inside STATICCALL — halt, all gas consumed.
S6. SELFDESTRUCT with empty beneficiary and contract has balance > 0 — +25000 charge. Beneficiary created with balance.
S7. SELFDESTRUCT with empty beneficiary and contract has 0 balance — NO +25000 charge. Beneficiary remains empty.
S8. SELFDESTRUCT with existing beneficiary (non-empty) — no +25000 regardless of balance.
S9. SELFDESTRUCT with beneficiary == precompile (e.g., 0x04 IDENTITY) — precompile's "balance" becomes positive, which is observable via BALANCE opcode, but precompile behavior unchanged. Pre-warmed.
S10. SELFDESTRUCT followed by CALL back to same contract in same tx — CALL sees code intact (deletion is deferred to end-of-tx). If Case A/B (newContract), storage is cleared at end of tx. If Case C/D, storage intact forever.
S11. Contract that CREATE2s a child, then the child SELFDESTRUCTs in same tx (Case A for child). Child deleted, balance transferred. Parent unaffected.
S12. Contract that CREATE2s a child, then the child SELFDESTRUCTs, then a SECOND CREATE2 with same salt in same tx. EIP-1014/6780 interaction: since the child was deleted in same tx, does the second CREATE2 succeed? Important: EIP-6780 says the account is only deleted at tx end, but CREATE2 inside the same tx may see the destroyed account's storage cleared or not. Check cross-client parity.
S13. REVERT after SELFDESTRUCT — entire destructive effect rolled back.
S14. Multiple SELFDESTRUCTs in same tx from different contracts to same beneficiary — each triggers its own cold/warm warming; only the first pays cold for the beneficiary; subsequent SELFDESTRUCTs pay warm.
S15. SELFDESTRUCT from a contract NOT created in same tx, to beneficiary that is a 7702-delegated EOA. Beneficiary cost: warm (EOAs pre-warmed for tx sender/receiver; delegated EOAs are accessed normally). Verify cross-client.
S16. SELFDESTRUCT from a 7702-delegated executing account — executing address IS the designator account, NOT the delegate. Marking for destruction applies to the designator (= EOA). Consensus-critical: delegated EOA can trigger its own deletion via 7702 route. **Priority fuzzing vector.**
S17. SELFDESTRUCT followed by SELFDESTRUCT — the second call sees the already-marked-destructed state. `previously_destroyed` path in revm: no second refund (refunds are 0 anyway at Prague).
S18. Gas exactly 5000 with warm beneficiary, no new-account: passes.
S19. Gas 5000 with cold beneficiary: OOG at 5000 (needs 5000 + 2600 = 7600).
S20. Gas 5000 + 2600 + 25000 − 1 with empty beneficiary + balance: OOG.
S21. SELFDESTRUCT of a contract whose code begins with `0xef` — check that SELFDESTRUCT succeeds (not rejected as EIP-3541 would reject for contract creation). SELFDESTRUCT is unrelated to EOF/3541; should work normally.
S22. REVERT mid-transaction after SELFDESTRUCT from newly-created contract — the destruction is rolled back, the contract persists. Journal-level test.
S23. Two nested frames both SELFDESTRUCT different contracts to same beneficiary — second warming is free; both deletions journaled.
S24. SELFDESTRUCT by a contract that was just created via CREATE (not CREATE2) in same tx — same Case A semantics. Verify `newContract` flag is set by CREATE too.

Priority vectors: **S2** (self-burn Case B), **S4** (no-op Case D), **S12** (CREATE2-after-destruct interaction), **S16** (7702 executing-address), **S22** (REVERT rollback of destruction).

## Historical notes

- Frontier–Tangerine Whistle: 0 gas, no cold/warm. Effectively free.
- Tangerine Whistle (EIP-150): SELFDESTRUCT gas raised to 5000.
- Spurious Dragon (EIP-161): empty-account clearing rules.
- Berlin (EIP-2929): cold/warm access cost 2600/0 for beneficiary.
- London (EIP-3529): SELFDESTRUCT refund REMOVED (was 24000 pre-London). Refund variable still exists in code but evaluates to 0 at Prague.
- Cancun (EIP-6780): deletion only if same-tx-creation — THE key Prague semantic.
- Prague: no further SELFDESTRUCT changes. EIP-7702 adds indirect complication: a 7702-delegated EOA can execute SELFDESTRUCT against itself (because the designator account is the executing account); the EOA's "newContract" bit is false by definition, so this falls into Case C/D (balance transfer, no deletion). Verify in S16.

## Conclusion

SELFDESTRUCT is the opcode with the widest gap between spec simplicity and implementation complexity. The six clients use substantially different control structures (explicit 2×2 branching in erigon/ethrex, universal sub+add-then-gate in geth/besu, explicit no-op goto-Stop in nethermind, integrated journal in revm), but arrive at the same final state across all four semantic cases. Gas accounting uniform: 5000 + cold/warm + 25000-if-new. No refund at Prague. No new divergence identified. Priority for differential fuzzing is medium-high given the 2×2 case matrix × cold/warm × new-account × REVERT interaction space, with S16 (7702 executing-address self-destruct) as a specific high-value target.
