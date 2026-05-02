# Item #150 — SELFDESTRUCT inside EIP-7702 delegated execution at Prague

**Status:** no-divergence-pending-fuzzing — audited 2026-05-02. **Hypothesis disconfirmed.** **Cross-cut audit.**

**Builds on:** items #38 (EIP-7702 delegation to precompile), #70 (SELFDESTRUCT EIP-6780 base), #79 (EXTCODE* on delegated), #82 (delegation cycles), #83 (executing-account identity), #88 (cross-tx CALL after SELFDESTRUCT).

**Prague-active.** Direct consensus impact via balance flow + persistence of designator code post-SELFDESTRUCT.

## Question

Compose:
- EIP-6780 (Cancun): SELFDESTRUCT only fully destroys an account if it was
  CREATED in the same transaction. Otherwise, only balance sweep (transfer to
  beneficiary).
- EIP-7702 (Prague): authority A's account has a 23-byte designator code
  (`0xef0100||target`) written via auth processing.
- Item #83: during CALL A → T's code execution, the executing account is A,
  not T.

Question: when T's code (running inside CALL A's frame) executes
SELFDESTRUCT(beneficiary), what happens?

Per spec composition:
- A is NOT same-tx-created (it's an EOA/account that existed before this tx,
  or even if A was first observed in this tx via auth processing, the auth
  processing does NOT mark A as "newly created" per EIP-6780 semantics —
  the `newContract` flag is set only by CREATE/CREATE2 opcode and CREATE-tx).
- Therefore SELFDESTRUCT inside T's code executes the "balance sweep only"
  branch.
- A's code (the designator), nonce, storage are PRESERVED.

The S50 hypothesis: *Implementations may differ in (1) whether the
SELFDESTRUCT operation in delegated context targets A or T, (2) whether the
EIP-6780 "newContract" flag is correctly read for A (must be false), (3)
whether A's designator code is preserved post-SELFDESTRUCT.*

**Consensus relevance**: a divergence here causes:
- Different balance flows (A drained vs not).
- Different post-tx state (A still has designator vs A wiped).
- Future CALL A behavior diverges (resolves to T vs returns empty).

## Hypotheses

- **H1.** All six target A (the executing account, per #83) for SELFDESTRUCT,
  not T.
- **H2.** All six correctly read `newContract = IsNewContract(A) = false` for
  EOA-with-delegation case (A was not created in this tx via CREATE/CREATE2).
- **H3.** All six execute "balance sweep only" branch, transferring A's
  balance to beneficiary.
- **H4.** All six preserve A's code (designator), storage, and nonce.
- **H5.** All six leave A still observable as "delegated to T" after the
  SELFDESTRUCT — future CALL A still resolves to T.

## Findings

H1, H2, H3, H4, H5 satisfied. **No divergence — uniform "balance sweep,
preserve A" semantics.**

### geth (`core/vm/instructions.go:912-954`)

```go
func opSelfdestruct6780(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    var (
        this        = scope.Contract.Address()  // = A per #83
        balance     = evm.StateDB.GetBalance(this)
        top         = scope.Stack.pop()
        beneficiary = common.Address(top.Bytes20())
        newContract = evm.StateDB.IsNewContract(this)  // = false for EOA-w/delegation
    )
    // Contract is new and will actually be deleted.
    if newContract {
        if this != beneficiary {
            evm.StateDB.AddBalance(beneficiary, balance, ...)
        }
        evm.StateDB.SubBalance(this, balance, ...)
        evm.StateDB.SelfDestruct(this)
    }

    // Contract already exists, only do transfer if beneficiary is not self.
    if !newContract && this != beneficiary {
        evm.StateDB.SubBalance(this, balance, ...)
        evm.StateDB.AddBalance(beneficiary, balance, ...)
    }
    // ... EIP-7708 burn log ...
    return nil, errStopToken
}
```

For A delegated to T:
- `this = A` (✓ H1, per #83).
- `newContract = IsNewContract(A) = false` (✓ H2, EOA created in prior tx).
- Falls into `if !newContract && this != beneficiary`: balance swept (✓ H3).
- `SelfDestruct(this)` NOT called → A's code/storage/nonce preserved (✓ H4).
- A's designator unchanged → CALL A still resolves to T (✓ H5).

### erigon (`execution/vm/instructions.go:1328-1372`)

```go
func opSelfdestruct6780(...) {
    self := scope.Contract.Address()  // = A per #83
    balance, _ := ibs.GetBalance(self)
    newContract, _ := ibs.IsNewContract(self)
    if newContract {
        ibs.SubBalance(self, balance, ...)
        if self != beneficiaryAddr {
            ibs.AddBalance(beneficiaryAddr, balance, ...)
        }
        _, _ = ibs.Selfdestruct(self)
    } else if self != beneficiaryAddr {
        ibs.SubBalance(self, balance, ...)
        ibs.AddBalance(beneficiaryAddr, balance, ...)
    }
```

Identical pattern. ✓

### besu (`evm/.../operation/SelfDestructOperation.java:93-144`)

```java
final Address originatorAddress = frame.getRecipientAddress();  // = A per #83
final MutableAccount originatorAccount = getMutableAccount(originatorAddress, frame);
final Wei originatorBalance = originatorAccount.getBalance();
// ...
final boolean willBeDestroyed =
    !eip6780Semantics || frame.wasCreatedInTransaction(originatorAccount.getAddress());

// Balance sweep: ALWAYS runs.
originatorAccount.decrementBalance(originatorBalance);
beneficiaryAccount.incrementBalance(originatorBalance);

if (willBeDestroyed) {
    frame.addSelfDestruct(originatorAccount.getAddress());
    originatorAccount.setBalance(Wei.ZERO);
}
```

For A: `wasCreatedInTransaction(A) = false` → `willBeDestroyed = false`.
Balance swept; A NOT marked for destruction. ✓

### nethermind, ethrex, revm

Same pattern: query "newContract"/"createdInThisTransaction" flag for the
executing account A; flag is false; balance sweep only; A preserved.

## Cross-reference table

| Client | Executing addr | newContract flag | Balance flow | A.code preserved |
|---|---|---|---|---|
| geth | `scope.Contract.Address()` (=A) | `IsNewContract(A)=false` | A → beneficiary | ✓ |
| erigon | `scope.Contract.Address()` (=A) | `IsNewContract(self)=false` | A → beneficiary | ✓ |
| besu | `frame.getRecipientAddress()` (=A) | `wasCreatedInTransaction(A)=false` | A → beneficiary | ✓ |
| nethermind | `env.ExecutingAccount` (=A) | `WasCreatedInThisTransaction(A)=false` | A → beneficiary | ✓ |
| ethrex | `current_call_frame.to` (=A) | account-level flag = false | A → beneficiary | ✓ |
| revm | `interpreter.input.target_address` (=A) | journal `created` flag = false | A → beneficiary | ✓ |

All six byte-equivalent.

## The "weird corner" — delegation persists post-SELFDESTRUCT

After SELFDESTRUCT(beneficiary) inside CALL A → T's code:
- A.balance = 0 (transferred to beneficiary).
- A.code = `0xef0100||T_addr` (UNCHANGED — designator persists).
- A.nonce = unchanged.
- A.storage = unchanged.

So A is now a "delegated EOA with zero balance". Future operations:
- EXTCODE* on A: returns 23-byte designator (per #79).
- CALL A from another contract: dispatches to T's code, with A's storage.
  T's code can still execute, but A.balance is 0.
  - If T's code does TRANSFER from A: insufficient balance → revert/skip.
  - If T's code does SLOAD from A's storage: still works (storage preserved).
  - If T's code does SSTORE to A's storage: still works.

This means the "logical EOA controlled by T" is still functional after a
SELFDESTRUCT, just temporarily drained. T can be re-invoked, refilled by
external transfers, etc.

This is **EIP-7702 working as designed** — the delegation is a contractual
relationship between A and T, not a one-shot operation.

## SELFDESTRUCT(self) edge case

If T's code does SELFDESTRUCT(A) (i.e., `this == beneficiary`):
- All six: balance sweep is skipped (transfer-to-self = no-op).
- A.balance unchanged.
- A.code/storage/nonce preserved.
- Net effect: SELFDESTRUCT(self) inside delegated execution is a CONTRACT-FRAME
  HALT only — no state changes to A.

Per geth `instructions.go:933 if !newContract && this != beneficiary`: the
balance transfer is GATED on `this != beneficiary`. When equal, no transfer.
Same pattern in all six.

EIP-7708 burn log (Amsterdam fork only) does NOT fire here either — per geth
`instructions.go:937-942 if evm.chainRules.IsAmsterdam && !balance.IsZero() &&
this != beneficiary` (transfer log) `else if newContract` (burn log). At
Prague (pre-Amsterdam), no log emitted.

## Compose with intra-frame storage

When T's code does:
1. SSTORE A.slot[0] = 0x42.
2. SELFDESTRUCT(beneficiary).
3. Frame halts.

Result:
- A.slot[0] = 0x42 (PRESERVED — SSTORE happened before SELFDESTRUCT and
  is journal-committed at frame exit).
- A.balance = 0.
- A.code/nonce/designator preserved.

T effectively used A as a "drainable storage account": writes A's storage,
sweeps A's balance to beneficiary in single frame. Reuse of A: subsequent
CALL A → T still works, T can read the stored value.

## Cross-cuts

### with #38 (EIP-7702 delegation to precompile)

Item #38: A delegated to a precompile address. CALL A → precompile dispatch
(no T's code, just precompile logic). SELFDESTRUCT inside a precompile is
not possible (precompiles don't have arbitrary opcode logic). N/A for #150.

### with #70 (SELFDESTRUCT EIP-6780 base)

Item #70 audited the 2×2 truth table: `(sameTxCreate? × selfTarget?) → action`.
For A-as-EOA-with-delegation: sameTxCreate = false. So actions are:
- selfTarget = false: balance sweep, no destroy. ✓ (this audit's mainline)
- selfTarget = true: no-op. ✓ (this audit's edge case)

### with #79 (EXTCODE* on delegated)

Item #79: EXTCODE* on A returns the 23-byte designator. After
SELFDESTRUCT(beneficiary) inside delegated execution, A's code is unchanged →
EXTCODE* still returns the designator. Designator persistence verified.

### with #82 (delegation cycles)

Item #82: A→B→A cycle. A delegated to B, B delegated to A. CALL A resolves
to B's stored code = `0xef0100||A` = 0xEF byte → INVALID opcode. So in cycle
case, T's code halts immediately on first byte; SELFDESTRUCT never executes.

For non-cycle delegation (A → T where T is a contract): SELFDESTRUCT in T's
code targets A (per this audit).

### with #83 (executing-account identity)

This audit's H1 directly relies on #83's finding: executing account during
delegated execution = A. SELFDESTRUCT inherits this rule.

### with #88 (cross-tx CALL after SELFDESTRUCT)

Item #88 covers SELFDESTRUCT in a CONTRACT (non-delegated). For
EOA-with-delegation: SELFDESTRUCT only sweeps balance (per this audit), so
cross-tx CALL after SELFDESTRUCT works exactly like CALL into a drained
delegated EOA — T's code re-dispatches.

This ALSO means: an attacker who controls T cannot "destroy" the delegation —
T can only drain A's balance, not erase the designator. To clear the
delegation, A's owner (the EOA's keypair holder) must submit another
type-4 tx with target=0x0 to clear the auth.

### with #109 (CREATE-as-type-4)

Item #109: type-4 txs cannot do CREATE. So inside a type-4 tx, CALL A → T's
code can do CREATE (per #149) but A's account is NOT created by the type-4
tx. Therefore SELFDESTRUCT in T's code does NOT mark A as destroyed.

## Fuzzing vectors

### T1 — Mainline canonical

- **T1.1 (priority — CALL A → T → SELFDESTRUCT(beneficiary)).** Standard
  case. Verify: A.balance → beneficiary; A.code = designator unchanged;
  A.storage unchanged; A.nonce unchanged.

- **T1.2 (priority — CALL A → T → SELFDESTRUCT(self/A)).** Self-target.
  Verify: A.balance unchanged; everything preserved.

- **T1.3 (CALL A → T → SSTORE then SELFDESTRUCT(beneficiary)).** Combine
  storage write with balance sweep. Verify storage persists.

- **T1.4 (Two CALLs: first CALL A → T → SELFDESTRUCT(b); second CALL A → T).**
  Verify second CALL still resolves to T's code; A.balance is 0; T can
  execute (limited by zero balance).

### T2 — Adversarial probes

- **T2.1 (priority — type-4 tx with auth A→T, body CALL A → T → SELFDESTRUCT(attacker)).**
  Drain A via T's logic. Verify A's designator persists; future blocks can
  CALL A → T again.

- **T2.2 (CALL A → T → SELFDESTRUCT during STATICCALL).** Per #92, STATICCALL
  prevents state writes; SELFDESTRUCT also forbidden. Verify all six halt
  with WriteProtection.

- **T2.3 (CALL A → T → CREATE → CALL new_C → SELFDESTRUCT(beneficiary)).**
  new_C is same-tx-created. SELFDESTRUCT inside new_C → full destroy.
  Verify only new_C destroyed, A preserved.

- **T2.4 (priority — CALL A → T → SELFDESTRUCT(A) when A is in cycle).**
  Already covered by #82 — execution halts on first byte (0xEF) before
  reaching SELFDESTRUCT. SELFDESTRUCT never fires.

### T3 — EIP-7708 (Amsterdam) future probe

- **T3.1 (synthetic Amsterdam: CALL A → T → SELFDESTRUCT(beneficiary) emit
  EthTransferLog).** Verify uniform log shape across all six at Amsterdam
  activation.

## Conclusion

**Hypothesis disconfirmed.** All six clients implement uniform
"executing-account = SELFDESTRUCT target" semantics during delegated
execution. The composition of EIP-6780 + EIP-7702 + #83 yields:

1. SELFDESTRUCT in T's code targets A (the authority/executing account).
2. EIP-6780 `newContract` flag is FALSE for A (EOA-with-delegation, never
   marked as same-tx-created via CREATE/CREATE2).
3. Balance sweep only — A's code (designator), nonce, storage preserved.
4. A remains "delegated to T" post-SELFDESTRUCT — future CALL A still
   resolves to T's code.

**Architecturally important**: SELFDESTRUCT cannot CLEAR an EIP-7702
delegation. To clear, the authority must submit a new type-4 tx with
target=0x0 (per item #28/#43). Attackers with control of T can DRAIN A's
balance but cannot erase the delegation contractual relationship.

This is a desirable property: the delegation belongs to A's keypair holder,
not to T. T can only act within the scope authorized by A.

No code changes warranted.

## Adjacent untouched Prague-active consensus paths

1. **EIP-3675 difficulty=0 nonce=0 ommers-empty enforcement** — header-level.
2. **Tx-pool blob admission cap** — proposer-side.
3. **secp256k1 curve edge cases** — out of pure consensus.
4. **EIP-7708 EthTransferLog** — Amsterdam-active future fork; verify
   uniform composition with delegated execution at activation.
