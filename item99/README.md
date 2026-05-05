# Item #99 — `codeHash == 0` in EIP-161 empty-account predicate (S8.2)

**Status:** **dormant-divergence-on-malformed-state** + 3-vs-3 split — audited 2026-04-30; reproduced 2026-05-02 (`fixture/`).

**Builds on:** item #54 (precompile-OOG empty-account case).

## Question

EIP-161 defines empty accounts:
> An account is considered empty when it has no code and zero nonce and zero
> balance.

The natural-trie encoding of "no code" is `codeHash = keccak("")`
(= `0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470`).

But the state-trie format `[nonce, balance, storageRoot, codeHash]` accepts
ANY 32-byte value for `codeHash`, including `0x000...000` (the zero hash).
This shouldn't occur in a well-formed Ethereum trie — but could arise from:

1. **Snap-sync recovery** that deserializes a malformed leaf (e.g., from a
   peer with a bug or attack).
2. **State-test fixtures** that explicitly set `codeHash = 0`.
3. **Future spec changes** or alternative state representations.

The S8.2 hypothesis: *"EIP-161 empty-account predicate tests `codeHash ∈
{keccak(""), 0}` — some clients test only `keccak("")`."*

If a client treats `codeHash = 0` as **non-empty** (because it doesn't
match `keccak("")`), an account with `(nonce=0, balance=0, codeHash=0)` would
NOT be cleared by EIP-161. Other clients that treat it as empty WOULD clear
it. The state-trie root diverges.

## Hypotheses

- **H1.** All six clients implement EIP-161's empty-account predicate
  somewhere (typically called `is_empty()`, `empty()`, `IsEmpty`, `isEmpty()`,
  or `IsDeadAccount`).
- **H2 (the divergence question).** When the predicate evaluates an account
  with `codeHash = 0`, does it consider the account empty?
- **H3 (impact on Finalise).** The empty-predicate is used at end-of-tx
  Finalise (`deleteEmptyObjects` flag) to clear touched-empty accounts. A
  divergence here directly affects the state-trie root.
- **H4 (impact on CALL targets).** The predicate is also used for CALL gas
  charging (`new account` cost when calling a non-existent address). A
  divergence here affects gas accounting.
- **H5 (besu's code-bytes vs codeHash-field approach).** Besu's `isEmpty()`
  uses `!hasCode()` which inspects the actual code bytes, not the codeHash
  field. This is structurally robust to codeHash anomalies.

## Findings

H1 satisfied. **H2 exposes a 3-vs-3 split** between clients that treat
`codeHash = 0` as empty (revm, erigon, besu) vs. clients that don't (geth,
nethermind, ethrex).

### revm — treats codeHash=0 as empty

`crates/state/src/account_info.rs:235-244`:
```rust
/// An account is empty if the following conditions are met.
/// - code hash is zero or set to the Keccak256 hash of the empty string `""`
/// - balance is zero
/// - nonce is zero
pub fn is_empty(&self) -> bool {
    let code_empty = self.is_empty_code_hash() || self.code_hash.is_zero();
    code_empty && self.balance.is_zero() && self.nonce == 0
}

pub fn is_empty_code_hash(&self) -> bool {
    self.code_hash == KECCAK_EMPTY
}
```

Explicitly `is_empty_code_hash() || self.code_hash.is_zero()`. The doc
comment at line 237 explicitly documents this: "code hash is **zero or**
set to the Keccak256 hash of the empty string". ✓ codeHash=0 → empty.

### geth — does NOT treat codeHash=0 as empty

`core/state/state_object.go:91-93`:
```go
// empty returns whether the account is considered empty.
func (s *stateObject) empty() bool {
    return s.data.Nonce == 0 && s.data.Balance.IsZero() && bytes.Equal(s.data.CodeHash, types.EmptyCodeHash.Bytes())
}
```

`bytes.Equal(codeHash, EmptyCodeHash.Bytes())` — strict byte-equality
against `keccak("")`. An account with `codeHash = 0x000...000` would fail
this check → considered NON-empty. ✗ codeHash=0 → not empty in geth.

### erigon — treats codeHash=0 as empty

`execution/types/accounts/account.go:583-585`:
```go
func (a *Account) IsEmptyCodeHash() bool {
    return a.CodeHash.IsEmpty()
}
```

`execution/types/accounts/key_types.go:179-181`:
```go
func (h CodeHash) IsEmpty() bool {
    return h == EmptyCodeHash || h == ZeroCodeHash || h == NilCodeHash
}
```

Explicitly tests **all three**: `EmptyCodeHash` (= keccak("")),
`ZeroCodeHash` (= 0x000...0), and `NilCodeHash` (= some other convention).
✓ codeHash=0 → empty in erigon.

### besu — implicitly treats codeHash=0 as empty (via `hasCode()` indirection)

`evm/src/main/java/.../account/AccountState.java:142-144`:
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

`getCode()` resolves the actual code bytes via the underlying KV store
(keyed by codeHash). For codeHash=0:
- The KV lookup at key `0x000...000` typically returns empty bytes (no
  entry exists).
- `getCode().isEmpty()` returns true.
- `!hasCode()` is true.
- `isEmpty()` returns true (assuming nonce=0 and balance=0). ✓

**Caveat**: this depends on the KV store NOT having a synthetic entry at
key `0x000...000`. In practice no chain has such an entry, so besu
treats codeHash=0 as empty. ✓ codeHash=0 → empty in besu.

The byte-bytes-not-codeHash approach is **structurally robust** to
codeHash anomalies — it uses the EVM's view of "code" (the actual bytes)
rather than the trie field.

### nethermind — does NOT treat codeHash=0 as empty

`src/Nethermind/Nethermind.Core/Account.cs:85` (class version):
```csharp
public bool IsEmpty => _codeHash is null && Balance.IsZero && Nonce.IsZero;
```

Tests `_codeHash is null` — Java/C# nullable-reference null check. An
account loaded from a trie with codeHash=0 has `_codeHash =
Hash256(0x000...000)` (a non-null Hash256 instance with value 0). The
`is null` check fails → IsEmpty false. ✗

`src/Nethermind/Nethermind.Core/Account.cs:140` (struct version):
```csharp
public bool IsEmpty => Balance.IsZero && Nonce.IsZero && CodeHash == Keccak.OfAnEmptyString.ValueHash256;
```

Strict equality against `keccak("")`. codeHash=0 → fails → not empty. ✗

`StateProvider.cs:91-95`:
```csharp
public bool IsDeadAccount(Address address)
{
    Account? account = GetThroughCache(address);
    return account?.IsEmpty ?? true;
}
```

Used in EIP-161 contexts (CALL gas, SELFDESTRUCT, CREATE). codeHash=0 →
account.IsEmpty = false → IsDeadAccount = false → account considered
alive.

### ethrex — does NOT treat codeHash=0 as empty

`crates/common/types/account.rs:377-380`:
```rust
impl AccountInfo {
    pub fn is_empty(&self) -> bool {
        self.balance.is_zero() && self.nonce == 0 && self.code_hash == *EMPTY_KECCACK_HASH
    }
}
```

Strict equality `self.code_hash == *EMPTY_KECCACK_HASH`. codeHash=0 →
fails → not empty. ✗

## Cross-reference table

| Client | `codeHash == 0` → empty? | Predicate pattern | Code reference |
|---|---|---|---|
| revm | ✓ YES | `is_empty_code_hash() OR code_hash.is_zero()` | `state/src/account_info.rs:241-244` |
| geth | ✗ NO | `bytes.Equal(codeHash, EmptyCodeHash.Bytes())` | `state/state_object.go:91-93` |
| erigon | ✓ YES | `CodeHash.IsEmpty()` (= EmptyCodeHash OR ZeroCodeHash OR NilCodeHash) | `accounts/key_types.go:179-181` |
| besu | ✓ YES (implicit, via `!hasCode()`) | `!getCode().isEmpty()` (code-bytes, not hash) | `account/AccountState.java:142-144` |
| nethermind | ✗ NO | Class: `_codeHash is null`; Struct: `CodeHash == keccak("")` | `Core/Account.cs:85, 140` |
| ethrex | ✗ NO | `code_hash == EMPTY_KECCACK_HASH` | `crates/common/types/account.rs:378-379` |

**3-vs-3 split**: revm + erigon + besu (treat as empty) vs geth + nethermind
+ ethrex (don't).

## Reachability and impact

### Natural reachability

`codeHash = 0` cannot occur from natural Ethereum execution. The Yellow
Paper specifies σ[a]_c (codeHash field) as the hash of the contract's
bytecode; for empty code, σ[a]_c = keccak(""). No transaction or
consensus rule produces codeHash = 0.

### Synthetic reachability

1. **State-test fixtures** (reachability D): an EF state test could
   explicitly set `codeHash = 0` in the pre-state. Behavior would
   diverge across clients.

2. **Snap-sync recovery** (reachability D, attack-driven): a malicious
   peer could serve a state-trie leaf with `codeHash = 0`. Honest
   clients should reject this leaf via root-hash verification (the
   leaf's RLP encoding affects the state root, which is checked against
   the block header). So in practice, the malformed leaf is rejected
   before `is_empty` is ever called.

3. **Custom genesis** (reachability D): a chainspec with a pre-allocated
   account having `codeHash = 0` in the genesis state. Plausible for
   testnets / synthetic chains.

### State-trie divergence scenario

Consider a custom-genesis chain where account A has
`(nonce=0, balance=0, codeHash=0, storageRoot=keccak(""))`.

Block N: tx 1 sends 1 wei to A then back, "touching" A. EIP-161 says
touched-empty accounts get cleared.
- **revm/erigon/besu**: A.is_empty() → true → A is cleared. State-trie
  root after block N: A removed.
- **geth/nethermind/ethrex**: A.is_empty() → false → A is NOT cleared.
  State-trie root after block N: A retained.

**State-trie root diverges.** Pure consensus fork at reachability D.

### Gas-cost divergence scenario

For CALL with value > 0 to address A where A has `(nonce=0, balance=0,
codeHash=0)`:
- EIP-161 gas: `if recipient is empty AND value > 0 → charge NEW_ACCOUNT
  cost (25000 gas)`.
- **revm/erigon/besu**: recipient.is_empty() → true → 25000 gas charged.
- **geth/nethermind/ethrex**: recipient.is_empty() → false → 25000 gas
  NOT charged.

Different gas accounting → different gas-used → different receipt root →
consensus fork.

## Fuzzing vectors

### T1 — Mainline detection

- **T1.1 (priority — codeHash=0 with zero balance/nonce, touched).**
  Pre-state: account A at `0xdead...` with `(nonce=0, balance=0,
  codeHash=0, storageRoot=keccak(""))`. Block N tx 1: `CALL(A, value=1)
  → CALL(A, value=0)` (sends 1 wei to A then has A send back).
  Expected per spec interpretation:
  - revm/erigon/besu: A.is_empty()=true post-tx → A cleared at end-of-tx
    Finalise. State-root excludes A.
  - geth/nethermind/ethrex: A.is_empty()=false → A retained. State-root
    includes A.
  - **3-vs-3 split**. Reachability D (custom genesis).

- **T1.2 (codeHash=0 with non-zero balance).** A has `(nonce=0,
  balance=100, codeHash=0)`. Per spec: balance > 0 means NOT empty
  regardless of codeHash interpretation. All six should agree.

- **T1.3 (codeHash=0 with non-zero nonce).** Similar to T1.2; nonce > 0
  means NOT empty. All six agree.

### T2 — Adversarial probes

- **T2.1 (priority — gas-cost divergence on CALL to codeHash=0 address).**
  Pre-state: A at `0xdead` with `(nonce=0, balance=0, codeHash=0)`. Tx:
  external EOA does `CALL(A, value=1, ...)`.
  - revm/erigon/besu: A is dead → 25000 NEW_ACCOUNT gas charged.
  - geth/nethermind/ethrex: A is alive → no NEW_ACCOUNT cost.
  - Different total gas → different post-tx state (sender's gas balance
    differs). Consensus fork. Reachability D.

- **T2.2 (CREATE2 collision with codeHash=0 account).**
  Pre-state: A at predictable CREATE2 address with `(nonce=0,
  balance=0, codeHash=0, storageRoot=keccak(""))`. Tx attempts CREATE2
  at A's address.
  - Per EIP-684 / 7610: CREATE2 fails if target has nonce > 0 OR
    codeHash != keccak(""). With codeHash=0, this check fails → CREATE2
    fails.
  - Wait — the EIP-684 check uses codeHash directly, not `is_empty()`.
    So all six clients should fail CREATE2 here uniformly.
  - But: revm/erigon/besu's `is_empty()` returns true for this account.
    Some implementations might first call `is_empty()` and skip the
    collision check if empty. This is item #62 / #81 territory; cross-
    cut audit needed.

- **T2.3 (SELFDESTRUCT to codeHash=0 beneficiary).** Per #88, beneficiary
  receives balance. The beneficiary's empty-status affects gas (NEW_ACCOUNT
  cost if dead-and-receiving-value).

### T3 — Snap-sync probes

- **T3.1 (synthetic snap-sync leaf with codeHash=0).** A peer serves a
  state-trie leaf with `codeHash=0` for an account. The receiving client
  computes the trie root and compares to the header. **If the malformed
  leaf is part of the canonical state, all clients computing the root
  should agree** (RLP encoding is uniform). The divergence would emerge
  on subsequent operations (Finalise, CALL gas) once the leaf is loaded
  into in-memory state.

## Negative controls

- **N1 (codeHash=keccak("")).** Standard empty-code. All six agree (empty).

- **N2 (codeHash=keccak(real_code)).** Account with code. All six agree
  (NOT empty).

- **N3 (real EOA with empty code).** Account with `(nonce>0,
  balance=0, codeHash=keccak(""))`. All six: NOT empty (nonce > 0).

- **N4 (newly-touched account with explicit zero codeHash via state test).**
  EF state-test sets `codeHash=0` explicitly. Tests the divergence directly.

## Priority fuzz targets

1. **T2.1 (gas-cost divergence on CALL to codeHash=0)** — most directly
   observable consensus fork. Reachability D (state test).

2. **T1.1 (state-trie clearance divergence)** — Finalise-time divergence
   producing different state-roots.

3. **T2.2 (CREATE2 collision interaction)** — cross-cut with items #62 / #81.

## Shared-code risk surface

- **revm and reth**: share `revm-state` empty-check. Single
  `is_empty_code_hash() || code_hash.is_zero()` impl.
- **geth and erigon**: independent. **Geth strict; erigon defensive.**
  Note: this is a divergence INSIDE the typically-aligned geth/erigon
  pair.
- **besu**: code-bytes-not-codeHash approach is unique. Robust by
  indirection.
- **nethermind, ethrex**: independently strict (only keccak("")).

The 3-vs-3 split is the audit's headline finding. **No client is
spec-incorrect** — EIP-161's "no code" is ambiguous on codeHash=0 vs
keccak("") interpretation. But the implementations have made different
choices, producing observable divergence on synthetic state.

## Conclusion

**Dormant divergence found.** 3-vs-3 split:

| Treats codeHash=0 as empty | Doesn't |
|---|---|
| revm, erigon, besu (implicit) | geth, nethermind, ethrex |

This is **dormant**: codeHash=0 cannot arise from natural Ethereum
execution, so mainnet state remains uniform across clients.

But the divergence is **reachable on synthetic state** (custom genesis,
state tests, snap-sync attack-leaves). State-trie root and gas accounting
both diverge.

**Spec ambiguity**: EIP-161 says "no code" but doesn't specify whether
this is the codeHash field or the actual code bytes. The implementations
have made different choices.

No code changes warranted unilaterally — the spec needs to clarify, and
all six clients should align afterward. Defensive recommendation:
**all clients should treat both `keccak("")` AND zero hash as empty**, to
match revm/erigon/besu and avoid synthetic-state divergence on
snap-sync recovery.

## Recommendations (out of scope)

1. **Spec clarification**: EIP-161 / Yellow Paper should explicitly
   define whether `codeHash = 0` is treated as empty.

2. **Geth / nethermind / ethrex defensive update**: add `||
   codeHash.is_zero()` to the empty predicate to match revm/erigon and
   converge on the defensive interpretation.

3. **Besu consistency check**: add a `codeHash` field check to defend
   against KV-store anomalies where a synthetic entry exists at
   `keys[0x000...000]`.

4. **EF state-test coverage**: add explicit codeHash=0 vectors to the
   standard suite. Currently, the test corpus uses canonical
   `keccak("")` exclusively.

5. **Snap-sync hardening**: clients receiving a state-trie leaf with
   anomalous codeHash values should validate against the canonical
   trie root before applying. (Standard practice; verify all six
   actually do this for codeHash=0 leaves.)

---

## Live reproduction (2026-05-02)

Fixtures at `fixture/` — `make all` runs everything.

| Program | What it proves | Command |
|---|---|---|
| `predicate_check.rs` | `revm AccountInfo::is_empty(code_hash=0)` → `true` | `cargo run --bin predicate_check` |
| `predicate_check_geth.go` | geth `stateObject.empty(codeHash=0)` → `false` | `go run predicate_check_geth.go` (from go-ethereum/) |
| `evm_run.rs` | Full SpuriousDragon state transition: TARGET.code_hash=0 touched via CALL, `is_empty=true` in revm post-state → EIP-161 Finalise deletes it; geth would retain | `cargo run --bin evm_run` |

**Key finding**: `InMemoryDB::insert_account_info` normalises `code_hash=0 → KECCAK_EMPTY` at lines 130-132 of `revm/crates/database/src/in_memory_db.rs`. A naive EVM test masks the divergence. `evm_run.rs` uses a `RawCodeHashDB` wrapper that bypasses this normalisation, preserving the anomalous codeHash=0 through EVM execution.

## Recheck 2026-05-04

Verified against **revm `bd898624`** / **reth `a60c3ee340`**.

**Status: UNPATCHED in revm.**

`AccountInfo::is_empty` at `revm/crates/state/src/account_info.rs:273-275` still explicitly treats `codeHash=0` as empty:

```rust
pub fn is_empty(&self) -> bool {
    let code_empty = self.is_empty_code_hash() || self.code_hash.is_zero();
    code_empty && self.balance.is_zero() && self.nonce == 0
}
```

The `|| self.code_hash.is_zero()` branch is unchanged — 3-vs-3 split (revm/erigon/besu permissive; geth/nethermind/reth strict) persists.
