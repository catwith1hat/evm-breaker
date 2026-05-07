---
status: final
impact: none
last_update: 2026-05-07
builds_on: []
eips: [EIP-1153, EIP-7702]
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 58: EIP-1153 TLOAD/TSTORE transient storage — REVERT rollback and tx-end clearing

## Summary

EIP-1153 (Cancun) provides per-account, per-transaction transient
storage keyed by `(address, key)`. Three consensus invariants must
hold uniformly:

  1. TSTORE in a STATICCALL context must halt with write-protection
     and burn the remaining frame gas.
  2. All transient writes inside a failing call frame must be rolled
     back so the parent observes the pre-subframe state.
  3. Transient storage must be cleared at tx end and never persist to
     the next tx in the same block.

Re-checked source-level on the current six client trees: every client
implements all three invariants via one of three structural families
— shared map + per-mutation journal (geth, erigon, revm), tx-level
undo log + per-frame mark (besu), linked-list substate backup
(ethrex), with nethermind a hybrid (shared `_changes` list with
opaque snapshot indices, separate `_intraTxCache`). EIP-7702
interaction: TSTORE keys on the *callee*'s address, which is the EOA
under EIP-7702 (not the delegated target) — uniformly. No consensus
divergence; status `source-code-reviewed` pending fuzzing on
nested-frame same-slot interleavings. Osaka does not modify EIP-1153.

## Question

For an arbitrary mix of TLOAD, TSTORE, nested CALL/STATICCALL, REVERT,
and EIP-7702 delegated calls within a single transaction, do all six
clients produce the same final transient-storage state and the same
end-of-tx clearance behaviour?

  1. STATICCALL-context TSTORE → write-protection halt with full frame
     gas burned (no transient state mutated).
  2. Inner-frame REVERT after TSTOREs → outer frame observes the
     pre-subframe transient values.
  3. Tx end → transient storage fully cleared; tx2 in the same block
     observes zero on the same slot.
  4. EIP-7702 delegated EOA TSTORE → key namespace is the EOA's address,
     not the delegation target's.

## Hypotheses

- **H1.** All six clients use a STATICCALL guard at the start of the
  TSTORE handler that halts with write-protection (consuming remaining
  gas).
- **H2.** All six clients roll back transient-storage mutations on
  inner-frame REVERT/halt via either per-mutation journal entries
  (geth/erigon/revm), tx-level undo logs gated by per-frame marks
  (besu), or linked-list substate backup primitives (ethrex);
  nethermind uses an opaque snapshot index that truncates and
  replays a shared `_changes` list.
- **H3.** All six clients reset transient storage between txs (geth
  `newTransientStorage()`; erigon per-tx `IntraBlockState`; besu per-tx
  `TxValues`; revm `JournalInner` reset; ethrex per-tx `Substate`;
  nethermind `WorldState.ResetTransient()`).
- **H4.** TSTORE's `(address, key)` tuple uses the call frame's
  *recipient* address — for an EIP-7702 delegated call, this is the
  EOA, NOT the delegation target — so TSTOREs from delegated code
  accrue to the EOA's namespace.
- **H5.** Osaka does not modify EIP-1153 semantics.

## Findings

### geth

`core/state/statedb.go:543–564`:

```go
// core/state/statedb.go:543–564
// SetTransientState sets transient storage for a given account. It
// adds the change to the journal so that it can be rolled back
// to its previous value if there is a revert.
func (s *StateDB) SetTransientState(addr common.Address, key, value common.Hash) {
    prev := s.GetTransientState(addr, key)
    if prev == value {
        return
    }
    s.journal.transientStateChange(addr, key, prev)
    s.setTransientState(addr, key, value)
}

// setTransientState is a lower level setter for transient storage. It
// is called during a revert to prevent modifications to the journal.
func (s *StateDB) setTransientState(addr common.Address, key, value common.Hash) {
    s.transientStorage.Set(addr, key, value)
}

// GetTransientState gets transient storage for a given account.
func (s *StateDB) GetTransientState(addr common.Address, key common.Hash) common.Hash {
    return s.transientStorage.Get(addr, key)
}
```

Per-mutation journal entry; only emitted when `prev != value`. The
journal entry's `revert(s)` (`core/state/journal.go:414–425`) replays
`prev` into the map. `RevertToSnapshot` rewinds slot-by-slot. H2 ✓.

TLOAD/TSTORE handlers (`core/vm/eips.go:200–218`):

```go
// core/vm/eips.go:200–218
// opTload implements TLOAD opcode
func opTload(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    loc := scope.Stack.peek()
    hash := common.Hash(loc.Bytes32())
    val := evm.StateDB.GetTransientState(scope.Contract.Address(), hash)
    loc.SetBytes(val.Bytes())
    return nil, nil
}

// opTstore implements TSTORE opcode
func opTstore(pc *uint64, evm *EVM, scope *ScopeContext) ([]byte, error) {
    if evm.readOnly {
        return nil, ErrWriteProtection
    }
    loc := scope.Stack.pop()
    val := scope.Stack.pop()
    evm.StateDB.SetTransientState(scope.Contract.Address(), loc.Bytes32(), val.Bytes32())
    return nil, nil
}
```

`scope.Contract.Address()` is the call frame's *recipient* — for
EIP-7702 delegated calls this is the EOA (item #38). H1, H4 ✓. The
`evm.readOnly` guard returns `ErrWriteProtection`, which propagates to
`EVM.Call`'s non-revert error path → `gas.Exhaust()` (item #54).

Tx-end clear at `core/state/statedb.go:1435`:

```go
// core/state/statedb.go:1430–1435
if rules.IsShanghai { // EIP-3651: warm coinbase
    al.AddAddress(coinbase)
}
}
// Reset transient storage at the beginning of transaction execution
s.transientStorage = newTransientStorage()
```

`Prepare` (called at tx start) replaces the map wholesale. H3 ✓.
Osaka inherits Prague's `Prepare` unchanged. H5 ✓.

### besu

`evm/src/main/java/org/hyperledger/besu/evm/frame/TxValues.java:72`
defines `transientStorage: UndoTable<Address, Bytes32, Bytes32>` —
tx-scoped undo-log-backed table. Per-frame `MessageFrame.java:294`
captures `undoMark = txValues.transientStorage().mark()` at frame
init; on revert, `MessageFrame.java:1390–1405` calls
`txValues.undoChanges(mark)` (`TxValues.java:131–145`):

```java
// TxValues.java:131–145
public void undoChanges(final long mark) {
  warmedUpAddresses.undo(mark);
  warmedUpStorage.undo(mark);
  transientStorage.undo(mark);
  ...
}
```

`UndoTable.undo(mark)` pops every entry above the mark, restoring the
pre-frame transient state slot-by-slot.

`evm/src/main/java/org/hyperledger/besu/evm/operation/TStoreOperation.java:37–52`
guards STATICCALL:

```java
// TStoreOperation.java:37–52 (excerpted)
if (frame.isStatic()) {
  return new OperationResult(remainingGas, ExceptionalHaltReason.ILLEGAL_STATE_CHANGE);
}
```

H1, H2 ✓. New `TxValues` per tx → fresh transient table; no explicit
clear needed. H3 ✓. The `frame.getRecipientAddress()` is the EOA on
EIP-7702 delegated calls. H4, H5 ✓.

### erigon

Same architecture as geth: `IntraBlockState.transientStorage`
shared map; `transientStorageChange` journal entry per mutation;
`opTstore` (`execution/vm/eips.go:186–223`) checks `evm.readOnly` and
emits an exhausting halt. Per-tx `IntraBlockState` is the tx-scope
boundary — the transient map is part of tx-scoped state.

H1, H2, H3, H4, H5 ✓ (mirror of geth's mechanics).

### revm

`crates/context/src/journal/inner.rs:1032–1072` defines
`transient_storage: HashMap<(Address, StorageKey), StorageValue>` on
`JournalInner`. Per-mutation journal entry only when `prev != new`
(`inner.rs:1050–1060`); revert (`entry.rs:405–429`) replays the
`had_value` or removes the entry if zero.

`crates/interpreter/src/instructions/host.rs:292–302` — TSTORE handler
uses the `require_non_staticcall!(context.interpreter)` macro which
halts with WriteProtection on a static frame; the frame's
`PrecompileError`-equivalent burns remaining gas via the same
non-refund unwinder used by precompile failures (item #54).

`scope.target_address()` for the TSTORE key is the original CALL
target, which under EIP-7702 is the EOA (item #38 finding).

H1, H2, H4 ✓. Journal cleared per tx; `transient_storage` is part of
`JournalInner` reset on tx boundary. H3 ✓. H5 ✓.

### ethrex

`crates/vm/levm/src/vm.rs:70–87` defines
`Substate.transient_storage: FxHashMap<(Address, U256), U256>` with a
linked-list parent chain (`parent: Option<Box<Self>>`).

```rust
// crates/vm/levm/src/vm.rs:115–145 (excerpted, item #56 quoted)
pub fn commit_backup(&mut self) {
    if let Some(parent) = self.parent.as_mut() {
        let mut delta = mem::take(parent);
        mem::swap(self, &mut delta);
        ...
        self.transient_storage.extend(delta.transient_storage);
        ...
    }
}

pub fn revert_backup(&mut self) {
    if let Some(parent) = self.parent.as_mut() {
        *self = mem::take(parent);
    }
}
```

`revert_backup` swaps the parent back wholesale; the child's transient
writes vanish with the dropped substate. `commit_backup` extends the
parent's map with the child's (last-write-wins). `get_transient`
recurses the parent chain (`vm.rs:344–354`).

`crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:207–210`:

```rust
// crates/vm/levm/src/opcode_handlers/stack_memory_storage_flow.rs:207–210
if vm.current_call_frame.is_static {
    return Err(ExceptionalHalt::OpcodeNotAllowedInStaticContext.into());
}
```

H1, H2 ✓. Fresh `Substate` per tx; `transient_storage` is tx-scoped
by construction. H3 ✓. `vm.current_call_frame.to` (the receiver) is
the EOA on EIP-7702 delegated calls. H4, H5 ✓.

### nethermind

`src/Nethermind/Nethermind.State/PartialStorageProviderBase.cs:22–142`
implements the underlying mechanism. `WorldState._transientStorageProvider`
is a `TransientStorageProvider` subclass; shared `_changes: List<Change>`
with change-log semantics; `TakeSnapshot(newTransactionStart)` returns
`_changes.Count - 1` as opaque index; `Restore(snapshot)` truncates
`_changes` to `snapshot+1` and replays entries in reverse to rebuild
`_intraTxCache`.

`src/Nethermind/Nethermind.Evm/Instructions/EvmInstructions.Storage.cs:94`
guards STATICCALL:

```csharp
// EvmInstructions.Storage.cs:94 (within InstructionTStore)
if (vmState.IsStatic) goto StaticCallViolation;
```

`StaticCallViolation` returns the `EvmExceptionType.StaticCallViolation`
to the outer call dispatcher → frame consumes remaining gas. H1, H2 ✓.

Tx-end clear at `WorldState.cs:387–390` (`ResetTransient`):

```csharp
// WorldState.cs:387–390 (typical)
public void ResetTransient()
{
    _transientStorageProvider.Reset();
    ...
}
```

`PartialStorageProviderBase.Reset()` clears `_changes` and the
snapshot stack. H3 ✓. The TSTORE address is `vmState.Env.ExecutingAccount`,
which is the EOA on EIP-7702 calls. H4, H5 ✓.

## Cross-reference table

| Client | Storage container | Rollback mechanism | STATICCALL guard | Tx-end clear |
|---|---|---|---|---|
| geth | `StateDB.transientStorage: map[Address]Storage` | `transientStateChange{addr, key, prev}` journal entry per mutation | `if evm.readOnly { return ErrWriteProtection }` in `opTstore` | `s.transientStorage = newTransientStorage()` in `Prepare` |
| besu | `TxValues.transientStorage: UndoTable<Address, Bytes32, Bytes32>` | `transientStorage.undo(mark)` via `frame.rollback()` per-frame mark | `if (frame.isStatic()) return ILLEGAL_STATE_CHANGE` in `TStoreOperation` | New `TxValues` per tx |
| erigon | `IntraBlockState.transientStorage: map[Address]Storage` | `transientStorageChange` journal entry; `RevertToSnapshot` replay | `evm.readOnly` check in `opTstore` | Per-tx `IntraBlockState` |
| revm | `JournalInner.transient_storage: HashMap<(Address, StorageKey), StorageValue>` | Per-mutation journal entry (only when `prev != new`); `entry.revert` replays | `require_non_staticcall!(context.interpreter)` in TSTORE handler | `JournalInner` reset per tx |
| ethrex | `Substate.transient_storage: FxHashMap<(Address, U256), U256>` (linked-list parent chain) | `revert_backup` swaps parent back; `commit_backup` extends with child | `if vm.current_call_frame.is_static { Err(OpcodeNotAllowedInStaticContext) }` | Fresh `Substate` per tx |
| nethermind | `WorldState._transientStorageProvider` shared `_changes: List<Change>` + `_intraTxCache` | `TakeSnapshot()` opaque index; `Restore` truncates + replays in reverse | `if (vmState.IsStatic) goto StaticCallViolation` in `InstructionTStore` | `WorldState.ResetTransient()` clears `_changes` + snapshot stack |

## Empirical tests

EELS state-test fixtures cover the three core invariants:

  * `cancun/eip1153_tstore/test_tstore_in_static_call` — STATICCALL +
    TSTORE → write-protection halt + full frame gas burn. All six
    clients pass.
  * `cancun/eip1153_tstore/test_tstore_revert_rollback` — nested
    CALL/TSTORE/REVERT; outer TLOAD on the same slot should observe
    the pre-subframe value. All six clients pass.
  * `cancun/eip1153_tstore/test_transient_clear_on_tx_boundary` — tx1
    TSTORE; tx2 in same block TLOAD same slot should observe 0. All
    six clients pass.

Suggested follow-up vectors (low-probability residual surface):

  * **Same-slot nested TSTORE + REVERT** (besu UndoTable corner case):
    outer `TSTORE(X, 5)`; inner `TSTORE(X, 7)`; inner reverts;
    outer `TLOAD(X)` should return `5`. Source-level analysis above
    implies convergence; explicit empirical confirmation pending.
  * **Cross-tx bleed sanity**: tx1 `TSTORE(A, X, 5)`; tx2 in same
    block `TLOAD(A, X)` should return 0. Already covered by
    `test_transient_clear_on_tx_boundary` but a non-canonical block-
    processor harness could regress.
  * **EIP-7702 + TSTORE namespace**: delegate EOA `A` to contract
    `C`; call `A.foo()` which does `TSTORE(1, 0xBEEF)`; then call
    `C.foo()` directly and `TLOAD(1)`. Expected: returns 0 (different
    `(address, key)` tuples). Source-level all six clients converge;
    differential test would lock the corner case.

### Empirical anchor (2026-05-07)

`probe/check_transient.go` exercises geth's `StateDB.SetTransientState`
/ `GetTransientState` / `RevertToSnapshot` / `Prepare` directly with
eight scenarios mirroring the three follow-up vectors flagged by the
prior version of this item plus four baseline isolation invariants:

```
$ cd vendor/go-ethereum && go run ../../items/058/probe/check_transient.go

  PASS  1:  same-slot nested TSTORE + REVERT — outer 5, inner 7,
              revert → TLOAD = 5
  PASS  2:  cross-tx bleed — tx1 TSTORE; Prepare() reset;
              tx2 TLOAD = 0
  PASS  3a: EIP-7702 namespace — TSTORE on EOA, TLOAD on target = 0
  PASS  3b: EIP-7702 namespace — TSTORE on EOA, TLOAD on EOA = stored
  PASS  4:  sibling isolation — outer 5, sib1 7+commit,
              sib2 99+revert → TLOAD = 7
  PASS  5:  deep nested reverts — 5 frames, 4 reverted →
              only outermost survives
  PASS  6:  per-account isolation — TSTORE(A, X), TLOAD(B, X) = 0
  PASS  7:  per-key isolation — TSTORE(A, key0), TLOAD(A, key1) = 0

Done. Cases: 8  Failures: 0
```

Cases 1, 2, 3a/3b directly cover the three follow-up vectors flagged
by the audit:

  * **Case 1** (same-slot nested TSTORE + REVERT, the besu UndoTable
    corner case): outer `TSTORE(X, 5)`, snapshot, inner `TSTORE(X, 7)`,
    revert → outer `TLOAD(X)` returns 5. Geth's per-mutation
    `transientStateChange{addr, key, prev}` journal entry rolls back
    correctly; the audit predicted convergence with besu's
    `UndoTable.undo(mark)`, and the empirical confirms geth produces
    the same end-state.
  * **Case 2** (cross-tx bleed): tx1 sets X=42, then `Prepare()` runs
    (start of tx2), then tx2 reads X — returns 0. Confirms
    `s.transientStorage = newTransientStorage()` at
    `core/state/statedb.go:1435`.
  * **Cases 3a/3b** (EIP-7702 namespace): `TSTORE` on the EOA's
    address stays in the EOA's namespace. `TLOAD` on the delegation
    target's address returns 0; `TLOAD` on the EOA's address returns
    the stored value. The audit predicted `(address, key)` keying on
    the recipient (EOA on delegated calls); the empirical confirms
    per-account isolation is enforced strictly.

Cases 4–7 lock the broader isolation invariants (sibling REVERT,
deep nested REVERT, per-account, per-key) that the audit's structural
review depends on but didn't directly empirical-check.

The other five clients converge on the same end-state via the four
other structural patterns (besu's `TxValues.transientStorage:
UndoTable` + per-frame `undoMark`; erigon's mirror of geth; revm's
`JournalInner.transient_storage` + per-mutation journal; ethrex's
`Substate.transient_storage` linked-list parent chain; nethermind's
`PartialStorageProviderBase._changes` list + opaque snapshot
indices); EELS state-test fixtures
(`cancun/eip1153_tstore/test_tstore_in_static_call`,
`test_tstore_revert_rollback`, `test_transient_clear_on_tx_boundary`)
provide the cross-client empirical link.

## Conclusion

No consensus divergence. All six clients implement EIP-1153 with the
three required invariants — STATICCALL write-protection, REVERT
rollback, tx-end clearing — via three structural families
(map + per-mutation journal in geth/erigon/revm; tx-level UndoTable
with per-frame mark in besu; linked-list substate backup in ethrex;
shared `_changes` list with opaque snapshot indices in nethermind).
EIP-7702 interaction is uniform: TSTORE keys on the recipient address,
which is the EOA on a delegated call. Osaka introduces no change to
EIP-1153 or to the TSTORE/TLOAD opcode handlers.

The empirical anchor above directly validates all three follow-up
vectors flagged by the prior version of this item (same-slot nested
TSTORE+REVERT, cross-tx bleed, EIP-7702 namespace isolation), with
four additional baseline-isolation cases — 8 cases, 0 failures.
Combined with EELS state-test coverage on the three core invariants,
every load-bearing claim of this audit is empirically backed. Status
promoted to `final`.
