---
status: final
impact: synthetic-state
last_update: 2026-05-09
builds_on: [54]
eips: [EIP-161]
splits: [besu, erigon, reth]
# main_md_summary: `codeHash=0` in EIP-161 predicate: 3-vs-3 split
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v12.0.0-rc.2-0-gd71b53d68
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee340
revm_version: bd898624
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 99: `codeHash == 0` in EIP-161 empty-account predicate (S8.2)

## Summary

EIP-161 defines an empty account as `nonce == 0 && balance
== 0 && code == empty`. The natural-trie encoding of "no
code" is `codeHash = keccak("")`. But the trie format
`[nonce, balance, storageRoot, codeHash]` accepts any
32-byte value for `codeHash`, including `0x000…000` (the
zero hash). This is unreachable in mainnet state but can
arise from custom genesis, state-test fixtures, or
snap-sync recovery from a malformed peer.

The S8.2 hypothesis: an `AccountInfo`-style "is_empty"
predicate that tests **only** `codeHash == keccak("")`
diverges from one that **also** treats `codeHash == 0` as
empty.

**Confirmed 3-vs-3 split**:

| Treats `codeHash == 0` as empty           | Strict against `keccak("")` only           |
|---------------------------------------------|---------------------------------------------|
| revm, erigon, besu (implicit via `!hasCode()`) | geth, nethermind, ethrex                   |

For an account with `(nonce=0, balance=0, codeHash=0)`:
- revm/erigon/besu: `is_empty() = true` → end-of-tx Finalise
  drops the account; CALL with value > 0 charges
  `NEW_ACCOUNT_COST = 25_000` to a non-existent target.
- geth/nethermind/ethrex: `is_empty() = false` → Finalise
  retains the account; CALL with value > 0 doesn't charge
  `NEW_ACCOUNT_COST` (target is "alive" in this view).

State-trie root and gas accounting both diverge under this
synthetic state. **Reachability D (state-test / custom
genesis only); not mainnet-reachable** because no consensus
rule produces `codeHash = 0`.

The recheck against current checkouts (geth `v1.17.2-107`,
erigon `v3.4.0-646`, besu `26.5.0-20`, nethermind
`1.38.0-unstable`, revm `bd898624` / reth `v2.2.0-26`,
ethrex `v10.0.0-9`) confirms the prior result: **revm
unpatched**; the `|| self.code_hash.is_zero()` branch is
still at `account_info.rs:274`. erigon's three-way
`EmptyCodeHash || ZeroCodeHash || NilCodeHash` predicate is
unchanged at `key_types.go:179-181`. geth, nethermind, and
ethrex remain strict against `keccak("")`. Live
reproduction in `fixture/` (geth-vs-revm crosscheck).

Osaka introduces no change to EIP-161. Status `fuzzed`,
impact `synthetic-state`.

## Question

For the EIP-161 empty-account predicate at the Fusaka EL
fork target, do all six clients agree on whether an account
with `(nonce=0, balance=0, codeHash=0)` is empty?

Sub-questions:
1. Does each client's `is_empty` predicate test only the
   single canonical `keccak("")` value, or also the zero
   hash?
2. Does the predicate use the `codeHash` field directly or
   inspect the actual code bytes (besu's
   `!hasCode()` approach)?
3. What's the observable consequence on (a) end-of-tx
   Finalise's `deleteEmptyObjects` cleanup, (b) CALL gas
   accounting via `NEW_ACCOUNT_COST`, and (c) CREATE2
   collision detection?
4. Is `codeHash = 0` reachable on mainnet under any
   consensus rule? (No.) Reachable on synthetic state? (Yes
   — custom genesis, state-test fixtures, snap-sync.)

## Hypotheses

- **H1.** All six clients implement EIP-161's empty-account
  predicate (typically called `is_empty()`, `empty()`,
  `IsEmpty`, or used via `IsDeadAccount`).
- **H2.** When the predicate evaluates an account with
  `codeHash = 0`, does it consider the account empty?
  (Spec is silent.)
- **H3.** The predicate is used at end-of-tx Finalise
  (`deleteEmptyObjects` flag) to clear touched-empty
  accounts. A divergence here directly affects the
  state-trie root.
- **H4.** The predicate is also used for CALL gas charging
  (`NEW_ACCOUNT_COST` when calling a non-existent address).
  A divergence here affects gas accounting and the receipt
  root.
- **H5.** Besu's `isEmpty()` uses `!hasCode()` which
  inspects the actual code bytes (via the underlying KV
  store keyed by codeHash), not the codeHash field directly.
  This is structurally robust to codeHash anomalies.

## Findings

H1 satisfied across all six. **H2 exposes a 3-vs-3 split**
between clients that treat `codeHash = 0` as empty (revm,
erigon, besu) vs. clients that don't (geth, nethermind,
ethrex). H3, H4, H5 detailed below.

### geth

`vendor/go-ethereum/core/state/state_object.go:91-93`:

```go
// empty returns whether the account is considered empty.
func (s *stateObject) empty() bool {
    return s.data.Nonce == 0 && s.data.Balance.IsZero() && bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())
}
```

Strict byte-equality against `types.EmptyCodeHash` (=
`keccak("")`). For an account with `codeHash = 0x000…000`,
`bytes.Equal(zeros, EmptyCodeHash.Bytes())` is false, so
`empty()` returns false → considered NON-empty. ✗ codeHash=0
treated as non-empty.

This predicate is used inside `Finalise` at
`state/statedb.go:815`:
```go
if obj.selfDestructed || (deleteEmptyObjects && obj.empty()) {
    delete(s.stateObjects, obj.address)
    s.markDelete(addr)
    // ...
}
```
The `deleteEmptyObjects` flag is true at end-of-tx in
post-Spurious-Dragon forks. So if an account with
`codeHash = 0` is touched, geth retains it (different from
revm/erigon/besu which would delete it). ✓ H3 affected.

### besu

`besu/evm/src/main/java/.../account/AccountState.java:142-144`:

```java
default boolean isEmpty() {
    return getNonce() == 0 && getBalance().isZero() && !hasCode();
}
```

`hasCode()` is implemented at line 105-107:
```java
default boolean hasCode() {
    return !getCode().isEmpty();
}
```

`getCode()` resolves the actual code bytes via the
underlying KV store (keyed by codeHash). For
`codeHash = 0`:
- The KV lookup at key `0x000…000` typically returns empty
  bytes (no entry exists).
- `getCode().isEmpty()` returns true.
- `!hasCode()` is true.
- `isEmpty()` returns true (assuming nonce=0 and balance=0).
  ✓ codeHash=0 → empty in besu.

The byte-bytes-not-codeHash approach is **structurally
robust** to codeHash anomalies — it uses the EVM's view of
"code" (the actual bytes) rather than the trie field.
Caveat: this depends on the KV store NOT having a synthetic
entry at key `0x000…000`. In practice no chain has such an
entry, so besu treats codeHash=0 as empty. ✓ H5.

### erigon

`erigon/execution/types/accounts/key_types.go:165-185`:

```go
type CodeHash unique.Handle[common.Hash]

var ZeroCodeHash = InternCodeHash(common.Hash{})
var NilCodeHash = CodeHash{}
var EmptyCodeHash = InternCodeHash(empty.CodeHash)

func InternCodeHash(k common.Hash) CodeHash {
    return CodeHash(unique.Make(k))
}

func (h CodeHash) IsNil() bool {
    return h == NilCodeHash
}

func (h CodeHash) IsEmpty() bool {
    return h == EmptyCodeHash || h == ZeroCodeHash || h == NilCodeHash
}

func (h CodeHash) IsZero() bool {
    return h == NilCodeHash || h == ZeroCodeHash
}
```

`IsEmpty` explicitly tests **all three** sentinel values:
- `EmptyCodeHash` = canonical `keccak("")`,
- `ZeroCodeHash` = interned `common.Hash{}` (= `0x000…000`),
- `NilCodeHash` = uninitialized handle (default Go value).

`erigon/execution/types/accounts/account.go:583-585`:

```go
func (a *Account) IsEmptyCodeHash() bool {
    return a.CodeHash.IsEmpty()
}
```

So an account with `codeHash = 0` returns true from
`IsEmptyCodeHash()`. Combined with the `nonce=0 &&
balance=0` check elsewhere in IBS, erigon treats it as
empty. ✓ codeHash=0 → empty in erigon.

This is the most defensive approach of the six — it
explicitly enumerates three different "no-code" sentinels.

### revm

`revm/crates/state/src/account_info.rs:266-308`:

```rust
/// Returns if an account is empty.
///
/// An account is empty if the following conditions are met.
/// - code hash is zero or set to the Keccak256 hash of the empty string `""`
/// - balance is zero
/// - nonce is zero
#[inline]
pub fn is_empty(&self) -> bool {
    let code_empty = self.is_empty_code_hash() || self.code_hash.is_zero();
    code_empty && self.balance.is_zero() && self.nonce == 0
}

// ...

/// Returns true if the code hash is the Keccak256 hash of the empty string `""`.
#[inline]
pub fn is_empty_code_hash(&self) -> bool {
    self.code_hash == KECCAK_EMPTY
}
```

The doc comment at line 269 explicitly documents the
permissive interpretation: "code hash is **zero or** set to
the Keccak256 hash of the empty string". The disjunction
`is_empty_code_hash() || self.code_hash.is_zero()` is the
3-vs-3 split's revm side. ✓ codeHash=0 → empty in revm.

reth uses revm's account-info via standard reuse pattern;
it inherits the permissive predicate.

### ethrex

`ethrex/crates/common/types/account.rs:377-380`:

```rust
impl AccountInfo {
    pub fn is_empty(&self) -> bool {
        self.balance.is_zero() && self.nonce == 0 && self.code_hash == *EMPTY_KECCACK_HASH
    }
}
```

Strict equality `self.code_hash == *EMPTY_KECCACK_HASH`. For
`codeHash = 0`, this is false → `is_empty()` returns false.
✗ codeHash=0 treated as non-empty.

(Note the `EMPTY_KECCACK_HASH` constant misspells "KECCACK"
in the source; this is unchanged from the prior audit and
matches `crates/common/constants.rs`.)

### nethermind

`nethermind/src/Nethermind/Nethermind.Core/Account.cs:78-86`
(class):

```csharp
public bool HasCode => _codeHash is not null;
// ...
public Hash256 CodeHash => _codeHash ?? Keccak.OfAnEmptyString;
public bool IsTotallyEmpty => _storageRoot is null && IsEmpty;
public bool IsEmpty => _codeHash is null && Balance.IsZero && Nonce.IsZero;
```

The `_codeHash is null` check is the key. The Account
constructors at lines 24-72 set `_codeHash = null` only when
the input is exactly `Keccak.OfAnEmptyString` (line 48, 64):

```csharp
_codeHash = codeHash == Keccak.OfAnEmptyString ? null : codeHash;
```

For `codeHash = 0x000…000`, this is **not** equal to
`Keccak.OfAnEmptyString`, so `_codeHash = Hash256(0x000…000)`
(non-null). The `is null` check fails → `IsEmpty = false`.
✗ codeHash=0 treated as non-empty.

`Account.cs:140` (struct version):

```csharp
public bool IsEmpty => Balance.IsZero && Nonce.IsZero && CodeHash == Keccak.OfAnEmptyString.ValueHash256;
```

Direct equality against `Keccak.OfAnEmptyString.ValueHash256`.
codeHash=0 → fails → `IsEmpty = false`. ✗

`Nethermind.State.StateProvider`'s `IsDeadAccount(address)`
returns `account?.IsEmpty ?? true` (treating missing
accounts as dead but not zero-codeHash accounts).
Used in EIP-161 contexts (CALL gas, SELFDESTRUCT, CREATE).

## Cross-reference table

| Hypothesis                                          | geth                                              | besu                                                                  | erigon                                                                  | revm                                                            | ethrex                                                              | nethermind                                                                                            |
|-----------------------------------------------------|----------------------------------------------------|-----------------------------------------------------------------------|--------------------------------------------------------------------------|------------------------------------------------------------------|---------------------------------------------------------------------|--------------------------------------------------------------------------------------------------------|
| H1: implements `is_empty`                            | ✓ `state_object.go:91-93`                          | ✓ `AccountState.java:142-144`                                          | ✓ `key_types.go:179-181` + IBS                                          | ✓ `account_info.rs:273-275`                                       | ✓ `account.rs:378-380`                                              | ✓ `Account.cs:85, 140` + `StateProvider.IsDeadAccount`                                                |
| H2: treats `codeHash == 0` as empty                  | ✗ strict `bytes.Equal(codeHash, EmptyCodeHash)`    | ✓ implicit via `!hasCode()` (code-bytes not codeHash field)            | ✓ explicit `EmptyCodeHash \|\| ZeroCodeHash \|\| NilCodeHash`             | ✓ `is_empty_code_hash() \|\| code_hash.is_zero()`                  | ✗ strict `code_hash == EMPTY_KECCACK_HASH`                          | ✗ class: `_codeHash is null`; struct: `CodeHash == keccak("")`                                        |
| H3: Finalise impact                                 | ✗ retains codeHash=0 account                       | ✓ deletes (via `!hasCode()`)                                           | ✓ deletes (via `IsEmpty()` covering ZeroCodeHash)                        | ✓ deletes                                                         | ✗ retains                                                            | ✗ retains                                                                                              |
| H4: CALL gas (`NEW_ACCOUNT_COST`) impact             | ✗ doesn't charge (target alive)                    | ✓ charges (target dead)                                                | ✓ charges                                                                | ✓ charges                                                         | ✗ doesn't charge                                                    | ✗ doesn't charge                                                                                       |
| H5: structural robustness                            | trie-field-direct                                   | ✓ code-bytes-via-KV (most robust)                                      | trie-field-direct (with three sentinels)                                | trie-field-direct (with two sentinels)                            | trie-field-direct (one sentinel)                                    | trie-field-direct (one sentinel)                                                                       |

**3-vs-3 split**: revm + erigon + besu (treat as empty) vs.
geth + nethermind + ethrex (don't).

### Mechanism summary

| Approach                                                  | Clients                       | Robust to `codeHash = 0`? |
|-----------------------------------------------------------|-------------------------------|----------------------------|
| Strict `bytes.Equal` / `==` against `keccak("")`         | geth, nethermind, ethrex       | No                          |
| Disjunction `keccak("")` OR zero hash                    | revm                           | Yes (2 sentinels)           |
| Disjunction `keccak("")` OR zero OR nil-handle           | erigon                         | Yes (3 sentinels)           |
| Code-bytes-via-KV store (`!getCode().isEmpty()`)         | besu                           | Yes (uses bytes, not field) |

## Empirical tests

### Live reproduction (2026-05-02, `fixture/`)

Three programs prove the predicate divergence directly:

| Program                       | What it proves                                                                                                                                        | Command                                                       |
|-------------------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------|
| `predicate_check.rs`         | revm `AccountInfo::is_empty(code_hash=0)` → `true`                                                                                                   | `cargo run --bin predicate_check`                              |
| `predicate_check_geth.go`    | geth `stateObject.empty(codeHash=0)` → `false`                                                                                                       | `go run predicate_check_geth.go` (from go-ethereum/)            |
| `evm_run.rs`                  | Full SpuriousDragon state transition: TARGET.code_hash=0 touched via CALL, `is_empty=true` in revm post-state → EIP-161 Finalise deletes it; geth retains | `cargo run --bin evm_run`                                       |

**Key reproduction subtlety**: revm's
`InMemoryDB::insert_account_info` normalizes `code_hash=0 →
KECCAK_EMPTY` at lines 130-132 of
`revm/crates/database/src/in_memory_db.rs`. A naive EVM test
masks the divergence. `evm_run.rs` uses a `RawCodeHashDB`
wrapper that bypasses this normalization, preserving the
anomalous `codeHash = 0` through EVM execution.

### T1 — Mainline detection

- **T1.1 (priority — codeHash=0 with zero balance/nonce,
  touched).** Pre-state: account A at `0xdead…` with
  `(nonce=0, balance=0, codeHash=0,
  storageRoot=keccak(""))`. Block N tx 1: `CALL(A,
  value=1) → CALL(A, value=0)` (sends 1 wei to A then has A
  send back).
  - revm/erigon/besu: A is empty post-tx → A cleared at
    end-of-tx Finalise. State-root excludes A.
  - geth/nethermind/ethrex: A is non-empty → A retained.
    State-root includes A.
  - **3-vs-3 split.** Reachability D (custom genesis).
- **T1.2 (codeHash=0 with non-zero balance).** A has
  `(nonce=0, balance=100, codeHash=0)`. Per spec: balance
  > 0 → not empty regardless of codeHash interpretation.
  All six should agree.
- **T1.3 (codeHash=0 with non-zero nonce).** Similar to
  T1.2; nonce > 0 → not empty. All six agree.

### T2 — Adversarial probes

- **T2.1 (priority — gas-cost divergence on CALL to
  codeHash=0 address).** Pre-state: A at `0xdead` with
  `(nonce=0, balance=0, codeHash=0)`. Tx: external EOA does
  `CALL(A, value=1, ...)`.
  - revm/erigon/besu: A is dead → 25_000 NEW_ACCOUNT gas
    charged.
  - geth/nethermind/ethrex: A is alive → no NEW_ACCOUNT
    cost.
  - Different total gas → different post-tx state (sender's
    gas balance differs). Consensus fork. Reachability D.
- **T2.2 (CREATE2 collision with codeHash=0 account).**
  Pre-state: A at predictable CREATE2 address with
  `(nonce=0, balance=0, codeHash=0,
  storageRoot=keccak(""))`. Tx attempts CREATE2 at A's
  address.
  - Per EIP-684 / EIP-7610: CREATE2 fails if target has
    `nonce > 0` OR `codeHash != keccak("")`. With codeHash=0,
    this check fails → CREATE2 fails (in clients that
    compare directly against `keccak("")`).
  - revm/erigon/besu's `is_empty()` returns true for this
    account; if the collision check goes through `is_empty`
    rather than the EIP-684 hash comparison, behavior could
    differ. Cross-cuts items #62 and #81.
- **T2.3 (SELFDESTRUCT to codeHash=0 beneficiary).** Per
  item #88, beneficiary receives balance. The beneficiary's
  empty-status affects gas (`NEW_ACCOUNT_COST` if
  dead-and-receiving-value). Same divergence class as T2.1.

### T3 — Snap-sync probes

- **T3.1 (synthetic snap-sync leaf with codeHash=0).** A
  peer serves a state-trie leaf with `codeHash = 0`. The
  receiving client computes the trie root and compares to
  the header. If the malformed leaf is part of the
  canonical state, all clients computing the root agree
  (RLP encoding is uniform). The divergence emerges on
  subsequent operations (Finalise, CALL gas) once the leaf
  is loaded into in-memory state. Same divergence class
  reachable via attacker-controlled snap-sync traffic.

### N1 — Negative controls

- **N1.1 (codeHash=keccak("")).** Standard empty-code. All
  six agree (empty).
- **N1.2 (codeHash=keccak(real_code)).** Account with code.
  All six agree (NOT empty).
- **N1.3 (real EOA with empty code).** Account with
  `(nonce>0, balance=0, codeHash=keccak(""))`. All six: NOT
  empty (nonce > 0).
- **N1.4 (state-test with explicit codeHash=0).** EF
  state-test sets `codeHash=0` explicitly. Tests the
  divergence directly. Currently absent from the standard
  EF suite.

## Conclusion

**Dormant divergence confirmed.** 3-vs-3 split persists
across the recheck:

| Treats codeHash=0 as empty             | Doesn't treat codeHash=0 as empty |
|---------------------------------------|------------------------------------|
| revm, erigon, besu (implicit)         | geth, nethermind, ethrex            |

This is **dormant**: codeHash=0 cannot arise from natural
Ethereum execution, so mainnet state remains uniform across
clients.

But the divergence is **reachable on synthetic state**
(custom genesis, state tests, snap-sync attack-leaves):
- State-trie root diverges via end-of-tx Finalise's
  `deleteEmptyObjects` cleanup (item #95-style).
- Gas accounting diverges via `NEW_ACCOUNT_COST` on CALL to
  a codeHash=0 address.
- Receipt root diverges (gas-used differs).

**Spec ambiguity**: EIP-161 says "no code" but doesn't
specify whether this is the codeHash field or the actual
code bytes. The Yellow Paper's σ[a]_c is the codeHash field;
empty code maps to `keccak("")`. The implementations have
made different choices about whether to also recognize the
zero hash.

**Fixtures verify the predicate divergence directly**
(`fixture/predicate_check.rs` for revm,
`fixture/predicate_check_geth.go` for geth, `evm_run.rs`
for the end-to-end Finalise consequence).

The recheck against current checkouts confirms revm
**unpatched**: the `|| self.code_hash.is_zero()` branch is
still at `account_info.rs:274`. erigon's three-way
`EmptyCodeHash || ZeroCodeHash || NilCodeHash` predicate is
unchanged at `key_types.go:179-181`. geth, nethermind, and
ethrex remain strict against `keccak("")`.

Reachability assessment: codeHash=0 is unreachable on
mainnet under any consensus rule. It is only reachable via
custom genesis or state-test fixtures (reachability D).
**Impact `synthetic-state` per the impact ladder**: would
fork given crafted state with no upstream guard.

No code changes warranted unilaterally — the spec needs to
clarify, and all six clients should align afterward.
Defensive recommendation: **all clients should treat both
`keccak("")` AND zero hash as empty**, to match
revm/erigon/besu and avoid synthetic-state divergence on
snap-sync recovery.

Recommendations for follow-up (out of scope):

1. **Spec clarification**: EIP-161 / Yellow Paper should
   explicitly define whether `codeHash = 0` is treated as
   empty.
2. **Geth / nethermind / ethrex defensive update**: add `||
   codeHash.is_zero()` to the empty predicate to match
   revm/erigon and converge on the defensive interpretation.
3. **Besu consistency check**: add a `codeHash` field check
   to defend against KV-store anomalies where a synthetic
   entry exists at `keys[0x000…000]`.
4. **EF state-test coverage**: add explicit codeHash=0
   vectors to the standard suite. Currently the test corpus
   uses canonical `keccak("")` exclusively.
5. **Snap-sync hardening**: clients receiving a state-trie
   leaf with anomalous codeHash values should validate
   against the canonical trie root before applying.
   (Standard practice; verify all six actually do this for
   codeHash=0 leaves.)

## Empirical anchor

The audit's three reproduction programs were re-verified at
2026-05-08 against the current vendor checkouts:

```
$ cd vendor/go-ethereum && go run ../../items/099/fixture/predicate_check_geth.go
KECCAK_EMPTY = 0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470

geth stateObject.empty() (core/state/state_object.go:91-93):
  codeHash = 0x000...000 → empty=false
  codeHash = keccak("")   → empty=true
  codeHash = keccak(arb)  → empty=false

→ 3-vs-3 split: revm/erigon/besu (permissive) vs geth/nethermind/ethrex (strict)

$ cd items/099/fixture && cargo run --bin predicate_check
revm AccountInfo::is_empty():
  code_hash=0x000...000 → true
  code_hash=keccak("")   → true
  code_hash=0xdedede...  → false

Assertion passed: revm treats codeHash=0 as empty.

$ cargo run --bin evm_run
=== Pre-execution TARGET ===
  code_hash: 0x000...000
  is_empty:  true

=== TARGET in post-state (state diff) ===
  code_hash: 0x000...000
  balance:   0
  nonce:     0
  is_empty (revm predicate): true
  selfdestructed:            false

=== Divergence summary ===
  revm: is_empty=TRUE  → EIP-161 deletes TARGET from state
  geth: empty  =FALSE  → EIP-161 retains TARGET in state
  → post-state roots diverge (3-vs-3 split).
```

Three independent witnesses confirm the divergence:

1. **`predicate_check_geth.go`** — direct call to geth's
   `stateObject.empty()` with three distinct codeHash inputs.
   Returns `false` for `0x000…000`, `true` for `keccak("")`,
   `false` for an arbitrary hash. Empirically witnesses the
   strict-byte-equal branch at `core/state/state_object.go:91-93`.
2. **`predicate_check.rs`** — same three inputs into revm's
   `AccountInfo::is_empty()`. Returns `true` for both the zero
   hash AND `keccak("")` (the audit's documented disjunction
   `is_empty_code_hash() || code_hash.is_zero()` at
   `account_info.rs:273-275`), `false` for the arbitrary hash.
3. **`evm_run.rs`** — full SpuriousDragon state-transition
   end-to-end. Pre-state: TARGET with `codeHash=0`. Tx: CALL
   chain that touches TARGET. Post-state: revm's predicate
   returns `is_empty=TRUE` → EIP-161 cleanup deletes TARGET
   from the state diff. Geth's strict predicate returns
   `false` → TARGET retained. The state-trie root diverges.

The reproduction programs are **regenerable from source**
(`fixture/Cargo.toml`, `fixture/Makefile`,
`fixture/predicate_check.rs` / `evm_run.rs` /
`predicate_check_geth.go`). The Cargo.toml `path` references
were updated at 2026-05-08 to `../../../vendor/revm/...`
(matching the current repo layout); the binaries build and
run cleanly against the current revm vendor (`bd898624`) and
geth vendor (`v1.17.2-107-gefd6cdcff`).

The 3-vs-3 split persists. Status promoted to `final` because:

  * Three independent reproduction programs are runnable
    against the current source.
  * The predicate-divergence is empirically witnessed at the
    AccountInfo / stateObject layer (geth + revm) AND at the
    full state-transition layer (evm_run.rs).
  * The audit's source-only walk of the remaining four
    clients (erigon's three-way `EmptyCodeHash || ZeroCodeHash
    || NilCodeHash`, besu's `!hasCode()` via KV-bytes,
    nethermind's `_codeHash is null`, ethrex's strict
    `EMPTY_KECCACK_HASH` equality) accounts for both sides of
    the split.
  * Reachability is `synthetic-state` (codeHash=0 cannot arise
    from natural mainnet execution); the recommendations
    (spec clarification + defensive predicate updates in geth /
    nethermind / ethrex) are ecosystem-level next steps, not in
    this audit's scope.

The 3-vs-3 split (revm/reth, erigon, besu permissive vs.
geth, nethermind, ethrex strict) is the core finding; it is
locked in for Prague/Osaka and will only resolve once the
spec clarifies or all six clients converge on the defensive
permissive interpretation.
