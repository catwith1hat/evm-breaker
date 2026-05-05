# Item #62 — CREATE / CREATE2 contract creation at Prague

**Status:** divergence-confirmed — audited 2026-04-21; re-audited 2026-04-22 after go-ethereum pull.

Six-client audit of the contract-creation pipeline at the Prague hard fork (CREATE / CREATE2 opcodes and tx-to-nil initiated creations). Surfaces compared:

1. Depth check (`CallCreateDepth = 1024`).
2. Caller balance check vs transfer value.
3. Caller nonce bump & overflow check.
4. New-address derivation (CREATE: `keccak(rlp(sender,nonce))[12:]`, CREATE2: `keccak(0xff ‖ sender ‖ salt ‖ keccak(initcode))[12:]`).
5. **EIP-2929 access-list prewarm** of the new address (must not roll back on failure).
6. **EIP-684 / EIP-7610 collision check** — three conditions: nonce ≠ 0 **OR** code ≠ empty **OR** storage_root ≠ empty.
7. Snapshot + new-account creation.
8. **EIP-158/161** new-contract nonce initialized to 1 (Spurious Dragon).
9. Value transfer caller → new contract.
10. **EIP-6780** mark-created for same-tx SELFDESTRUCT semantics.
11. Initcode execution.
12. **EIP-3541** reject deployed bytecode starting with `0xEF`.
13. **EIP-170** `MAX_CODE_SIZE = 0x6000` (24 576); **EIP-3860** initcode size `0xC000` (49 152).
14. Code-deposit gas (`200 · len(code)`); out-of-gas → revert post-Homestead.

---

## D-class finding: revm/reth missing EIP-7610 storage-root collision check

EIP-7610 ("Revert creation in case of non-empty storage", part of Prague) requires that a CREATE/CREATE2 collision fire when *any* of nonce, code, **or storage_root** is non-empty on the target account. Four clients implement the full three-condition check generically; go-ethereum implements it as a hardcoded mainnet allowlist; revm (and therefore reth) does not implement it at all.

| Client | File:line | Collision check | Scope |
| --- | --- | --- | --- |
| erigon | `execution/vm/evm.go:550-554` | `nonce ≠ 0 ∨ !contractHash.IsEmpty() ∨ hasStorage` | All chains |
| besu | `evm/.../ContractCreationProcessor.java:124` | `nonce ≠ 0 ∨ !code.isEmpty() ∨ !isStorageEmpty()` | All chains |
| nethermind | `Nethermind.State/WorldState.cs:318` | `IsContract ∨ !Nonce.IsZero ∨ !IsStorageEmpty` | All chains |
| ethrex | `crates/vm/levm/src/account.rs:114` | `has_code() ∨ has_nonce() ∨ has_storage` | All chains |
| go-ethereum | `core/vm/eip7610.go:89-98` | Hardcoded allowlist of 28 pre-Spurious-Dragon mainnet addresses | **Mainnet chainID=1 only** |
| **revm / reth** | **`crates/context/src/journal/inner.rs:529`** | **`code_hash ≠ KECCAK_EMPTY ∨ nonce ≠ 0`** | **Storage never checked** |

### go-ethereum implementation note (re-audited 2026-04-22)

The initial audit (2026-04-21) found go-ethereum checking `GetStorageRoot(address)` generically at `core/vm/evm.go:457`. After a `git pull` to HEAD (`6f02965aa`, v1.17.x), this was replaced with a call to `isEIP7610RejectedAccount` defined in `core/vm/eip7610.go`. The new implementation maintains a hardcoded allowlist of the 28 pre-Spurious-Dragon mainnet accounts that have `{nonce=0, code=∅, storage≠∅}`, keyed by chainID. For any chain not in the map (including all devnets and testnets), `isEIP7610RejectedAccount` unconditionally returns false.

Practical consequences:
- On **mainnet** (chainID=1): go-ethereum fires for all 28 allowlisted addresses, matching erigon/besu/nethermind/ethrex for every real-world case.
- On **any other chain**: go-ethereum behaves identically to reth — the storage-root collision check never fires. Erigon, besu, nethermind, and ethrex still fire.
- For **EF state-test fixtures**: the test addresses (`0xaf3ecba2…`, `0xe2b35478…`, `0xec2c6832…`) are not in the allowlist, so go-ethereum now fails these tests — the same outcome as revme/reth.

### Corroborating evidence in the revm/reth trees

- `reth/.github/scripts/hive/expected_failures.yaml` explicitly lists ~50 failing EIP-7610 state-test variants (`test_init_collision_*` across Cancun/Paris/Shanghai/Prague/Osaka) with the comment: *"Requires hash collision on create2 address to target already deployed accounts with storage. ~20-30 such accounts exist from before the state-clear EIP."*
- `revm/bins/revme/src/cmd/blockchaintest.rs:1073-1085` and `revm/bins/revme/src/cmd/statetest/runner.rs:67-73` skip `paris/eip7610_create_collision` fixtures and `RevertInCreateInInit*.json`, `dynamicAccountOverwriteEmpty*.json`, `create2collisionStorage.json`.

### Reachability on canonical mainnet

The 28 pre-Spurious-Dragon accounts that have `storage_root ≠ ∅` while `nonce = 0` and `code = ∅` all live at keccak-derived addresses. Hitting one with CREATE requires a `rlp(sender,nonce)` hash collision; hitting one with CREATE2 requires a `keccak(0xff‖sender‖salt‖initcodehash)` collision. Both are cryptographically infeasible under Keccak-256 preimage resistance. **On canonical mainnet the divergence is unreachable in practice.**

### Reachability off mainnet

- **Genesis pre-allocs.** Any alt-L1, testnet, or devnet whose genesis places `{storage ≠ ∅, nonce = 0, code = ∅}` at an address reachable by CREATE/CREATE2 will fork at first collision — between reth and erigon/besu/nethermind/ethrex. Go-ethereum will also miss the collision on non-mainnet chains.
- **EIP-2935 / EIP-4788 predeploy addresses.** If a custom chain deploys a storage-bearing account at a deterministic address and later re-deploys via CREATE, reth (and go-ethereum on that chain) silently overwrite where erigon/besu/nethermind/ethrex exceptionally halt.
- **Ethereum Foundation state-test fixtures.** The reth/revm test runners skip the relevant corpus. After the go-ethereum allowlist refactor, go-ethereum's `evm statetest` now also fails these fixtures.

This is similar in shape to [item #52](../item52/README.md) (ethrex EIP-161 `!was_empty` deletion gate): a consensus deviation unreachable on canonical mainnet but reachable in test fixtures and custom-chain deployments. **D-class.**

---

## Surface-by-surface analysis

### 1. Depth check

Unanimous: `depth > 1024` → fail.

- geth `evm.go:422`, erigon `evm.go:504`, revm `frame.rs:274`, besu (`MessageFrame` depth pre-check before `start`), nethermind `EvmInstructions.Create.cs` (call-frame depth guarded upstream), ethrex `system.rs:751`.

### 2. Balance & nonce ordering

All six clients follow geth order: `depth → balance → nonce bump → derive address → warm → collision → snapshot → create → nonce=1 → transfer → run`.

**Nonce bump is irreversible** on balance-OK, subsequent failures (collision, OOG, 0xEF reject, MAX_CODE_SIZE) do **not** roll it back. Verified across geth (`evm.go:432`), erigon (`evm.go:527`), revm (`frame.rs:290`, journalled by caller-side bump), besu (implicit via frame setup), nethermind (`EvmInstructions.Create.cs:209`), ethrex (`system.rs:770`).

### 3. Address derivation

All six use the standard formulas:
- CREATE: `keccak(rlp(sender, nonce))[12:]`.
- CREATE2: `keccak(0xff ‖ sender ‖ salt(32) ‖ keccak(initcode))[12:]`.

revm `Address::create` / `Address::create2` (`frame.rs:297-300`), geth `crypto.CreateAddress` / `CreateAddress2` (`evm.go:549,560`), erigon `crypto.CreateAddress` / `CreateAddress2` (via `Create`/`Create2` wrappers), besu (`CreateOperation.java` / `Create2Operation.java`), nethermind `ContractAddress.From` (`EvmInstructions.Create.cs:198-200`), ethrex `create_address` / `create2_address`.

### 4. Access-list prewarm (EIP-2929)

Unanimous: the new address is added to the access list **before** the snapshot/checkpoint that can roll back on collision. On collision, the warm marking survives.

- geth `evm.go:446-450` (explicit comment).
- erigon `evm.go:529-533` (explicit comment).
- revm: `journal.load_account(created_address)` at `frame.rs:308`, then `create_account_checkpoint` takes its checkpoint at `inner.rs:519`. The load-account journal entry precedes the checkpoint, so `checkpoint_revert` on collision does not undo it.
- nethermind `EvmInstructions.Create.cs:203-206` (WarmUp before `TakeSnapshot()` at :215).
- ethrex `system.rs:762` (`add_accessed_address` after early checks, before collision check at :777).
- besu: new-contract address appears in frame warm set via `frame.addCreate(contractAddress)` path in `ContractCreationProcessor.start`.

### 5. Collision check — see D-class finding above

### 6. Spurious Dragon new-contract nonce = 1

Unanimous.

- geth `evm.go:479-481` (`IsEIP158`), erigon `evm.go:573-576` (`IsSpuriousDragon`), revm `inner.rs:541-544` (`is_enabled_in(SPURIOUS_DRAGON)`), besu via `initialContractNonce = 1` in processor constructor, nethermind `_stateProvider.CreateContract` / initial nonce, ethrex account default + EIP-158 gate.

### 7. EIP-6780 mark-created

Unanimous: the new contract is added to a "created-this-tx" set so that SELFDESTRUCT only actually destroys when invoked in the same tx that created the contract.

- geth `StateDB.CreateContract` at `evm.go:477`, erigon `evm.go:573` (via `CreateAccount(address, true)`), revm `mark_created_locally` at `inner.rs:535`, besu `frame.addCreate(contractAddress)` at `ContractCreationProcessor.java:149`, nethermind via `stateForAccessLists` and created-address tracking on the VmState frame, ethrex created-address set on substate.

### 8. Value transfer

Unanimous: caller balance decremented and credited to new contract. All six support value > 0 at depth-0 CREATE tx and at inner CREATE/CREATE2. Overflow on add (recipient balance + value > 2^256-1) returns an error in every client (revm `inner.rs:556-559` `TransferError::OverflowPayment`; geth via `Transfer` implementation).

### 9. Initcode execution

Runs in the new contract's context (`this` = created address). Identical across clients.

### 10. EIP-3541 reject `0xEF`-prefix deployed bytecode (London+)

Unanimous.

- geth `evm.go:527-530` (`IsLondon`).
- revm `frame.rs:548-555` (`is_enabled_in(LONDON)`).
- erigon via post-run validation mirroring geth.
- besu `MaxCodeSizeRule` / `PrefixCodeRule` in `contractValidationRules` list.
- nethermind `DeployCodeValidator`.
- ethrex prefix check after init.

### 11. EIP-170 `MAX_CODE_SIZE = 0x6000`

Unanimous at Prague. At Amsterdam (future fork) geth/erigon/ethrex constants bump to `0x8000`.

- geth `params.MaxCodeSize = 0x6000`, checked at `evm.go:523`.
- revm `eip170::MAX_CODE_SIZE = 0x6000` at `primitives/src/eip170.rs:8`, checked at `frame.rs:559`.
- erigon `params.MaxCodeSize`, checked in `common.go:94-126` `CheckMaxCodeSize`.
- ethrex `constants.rs:30` `MAX_CODE_SIZE = 0x6000`, Amsterdam bump at :33 (`0x8000`).
- besu `MaxCodeSizeRule`.
- nethermind `EvmInstructions.Create.cs` / `DeployCodeValidator` 24576 boundary.

### 12. EIP-3860 `MAX_INITCODE_SIZE = 2 · MAX_CODE_SIZE = 0xC000`

Unanimous at Prague.

- revm `primitives/src/eip3860.rs:9-10` `2 * eip170::MAX_CODE_SIZE`.
- ethrex `constants.rs:36` identical.
- geth/erigon `params.MaxInitCodeSize`.
- besu / nethermind: matched.

Note: the `eip7907.rs:6 MAX_CODE_SIZE = 0xC000` constant in revm (Osaka bump) and `AMSTERDAM_MAX_CODE_SIZE = 0x8000` (ethrex) apply to **future** forks, not Prague.

### 13. Code-deposit gas (`200 · len`)

Unanimous. Post-Homestead, insufficient gas for deposit → revert (geth `evm.go:505`, revm `frame.rs:567-578` HOMESTEAD gate).

---

## Fuzzing vectors

**F1 — EIP-7610 collision on pre-existing storage-only account (primary).**
Genesis pre-alloc: `{addr: 0x…, nonce: 0, code: 0x, storage: {0x1 → 0x1}}`. Tx sends CREATE2 to `addr` via deterministic-deployment-proxy pattern (or CREATE with sender-nonce such that `CreateAddress(sender, nonce) == addr`). **Expected fork:** revm/reth succeeds (overwrites storage); erigon, besu, nethermind, ethrex exceptionally halt with `ContractAddressCollision`; go-ethereum also succeeds (storage check absent on non-mainnet chains). Post-state diverges between reth and erigon/besu/nethermind/ethrex. This is the primary D-class divergence flagged above.

**F2 — EIP-7610 collision with code = empty, nonce = 0, storage ≠ ∅ via SSTORE in initcode that later collides.**
Tx 1: deploy contract that SSTOREs then SELFDESTRUCTs (pre-Cancun, or at a chain where SELFDESTRUCT still zeroes storage). Tx 2 in same block: CREATE2 to the same address. Under Prague-with-EIP-6780 SELFDESTRUCT no longer wipes storage, so the account retains storage even when nonce/code are cleared. **Expected fork:** same shape as F1. The test-fixture name `dynamicAccountOverwriteEmpty` (skipped by revme) matches this shape.

**F3 — Collision with only `storage_root = empty, nonce = 0, code = empty, balance ≠ 0` (non-empty-balance case).**
Balance-only is **not** a collision under any client; all six succeed. Negative-control test to confirm the revm/reth vs others split is specifically storage-bound, not balance-bound. Also confirms EIP-161 "empty account" handling (balance-only is "empty" for creation purposes but "non-empty" for SELFDESTRUCT refund in pre-2929 rules).

**F4 — Nonce-bump irreversibility on collision.**
Tx: `CREATE` at sender `S` where `CreateAddress(S, nonce(S))` pre-exists with code ≠ ∅. All clients should return `ErrContractAddressCollision` **and** leave `nonce(S) = nonce(S) + 1` afterward (not rolled back). Regression test; all six agree per code inspection.

**F5 — Warm-list persistence on CREATE failure.**
Tx: `CREATE` that collides (or runs out of gas in initcode). After the failed CREATE, a subsequent `BALANCE`/`EXTCODEHASH`/`CALL` targeting the would-be-created address must charge the **warm** gas cost (100), not cold (2600). Tests EIP-2929 access-list ordering. All six should agree.

**F6 — EIP-170 deployed-code size at exact 24576 / 24577 boundary.**
Initcode that RETURNs exactly 24576 bytes (success) vs 24577 (fail with `MAX_CODE_SIZE`). All six agree; regression test for constant unification.

**F7 — EIP-3541 `0xEF` prefix.**
Initcode RETURNs `0xEF…`. All six must fail post-London. Regression.

**F8 — EIP-3860 initcode at `0xC000 / 0xC001` boundary at tx-to-nil.**
A transaction with initcode bytes exactly 49152 (success) vs 49153 (intrinsic-gas fail: tx invalid, never enters EVM). All six should agree at Prague. Inner CREATE/CREATE2 likewise check initcode-size limit.

**F9 — Depth-1024 collision interaction.**
At exactly depth 1024, the depth check (rule 1) must fire *before* the collision check. Test: recursive CREATE that reaches depth 1024 targeting a pre-existing storage-only account. All six should return a depth error (with no nonce bump at depth 1024 itself), not a collision error — even for revm/reth whose collision check is incomplete.

**F10 — EIP-7702 delegation designator as code.**
Target address carries a `0xef0100‖address20` delegation designator (EIP-7702). CREATE/CREATE2 to that address: all six must treat `code ≠ empty` and collide. Erigon's `evm.go:537-541` comment explicitly warns "use `GetCodeHash` (not `ResolveCodeHash`) so that an EIP-7702 delegation designator is seen as non-empty code, triggering a collision." Must also hold in revm via `code_hash != KECCAK_EMPTY` (delegation designator has non-empty code_hash). Regression test for 7702/684 interaction.

**F11 — CREATE2 salt byte-order and initcode-hash freshness.**
Initcode = memory slice that the calling contract mutates between `keccak256(initcode)` and actual initcode execution. All six must hash the **pre-mutation** initcode (CREATE2 spec). Revm snapshots `init_code_hash` at `frame.rs:299`. Verify geth/erigon/besu/ethrex/nethermind all capture the hash on the salt/initcode at opcode-entry, not at post-execution.

**F12 — CREATE with nonce overflow.**
Sender nonce at `2^64 − 1` (or the `maxNonce` the client enforces). All six must reject with `NonceUintOverflow` before deriving an address or bumping the nonce. revm `frame.rs:290`, geth `evm.go:429`, erigon `evm.go:523`, ethrex `system.rs:752`.

---

## Live reproduction via in-tree state runners (2026-04-21; table updated 2026-04-22)

Re-used the Ethereum Foundation fixture `GeneralStateTests/stCreate2/create2collisionStorageParis.json` (shipped in `ethrex/tooling/ef_tests/state/vectors/…`) — a CREATE2 whose derived address collides with a pre-existing `{balance=0x0a, nonce=0, code=0x, storage={0x00→0x01}}` account, exactly the F1 shape. Copied it to `item62/fixture/eip7610_collision_renamed.json` so revme's filename-based skip list does not elide it.

The collision target addresses in the fixture (`0xaf3ecba2…`, `0xe2b35478…`, `0xec2c6832…`) are **not** in go-ethereum's `eip7610Accounts` allowlist, so the updated geth now also fails these fixture variants.

| Client | Runner | Invocation | Result on Cancun+Prague (6 variants) |
| --- | --- | --- | --- |
| **revm** | `revme statetest` (v13.0.0, built from this tree) | `revm/target/release/revme statetest item62/fixture/eip7610_collision_renamed.json --json-outcome` | **FAIL** — `"pass": false`, `"evmResult": "Success: Return"` (CREATE2 succeeded, overwriting the pre-existing storage-only account), `stateRoot=0x9e0c81…a610` vs expected `0xd8ab13…de0f` — `StateRootMismatch` |
| **go-ethereum** | `evm statetest` (v1.15.7-unstable, March 2025 snapshot) | `go-ethereum/build/bin/evm statetest …` | PASS — all 6 variants `"pass": true` (used generic `GetStorageRoot` check, since superseded by allowlist in v1.17.x) |
| **go-ethereum** | `evm statetest` (v1.17.x, current HEAD) | `go-ethereum/build/bin/evm statetest …` | **FAIL** — fixture addresses not in allowlist; `isEIP7610RejectedAccount` returns false; same outcome as revme |
| **erigon** | `evm statetest` (v3.5.0-dev) | `erigon/build/bin/evm statetest …` | PASS — all 6 variants `"pass": true`, generic `HasStorage` check fires regardless of chain or address |
| **ethrex (levm)** | `ef_tests-state` (in-tree Rust test runner) | `… all-67eb…d3 --summary --paths --tests GeneralStateTests/stCreate2/create2collisionStorageParis.json --forks Prague,Cancun` | PASS — `2/2 (100.00%)` (Cancun 1/1, Prague 1/1) |
| **ethrex re-run via revm** | same runner, `--revm` | `… --revm` | **FAIL** — six `Post-state root mismatch on REVM runner, line: 636` (`runner/revm_runner.rs:635-638`), `0 passed 1 failed` |

The ethrex tree reproduces the divergence *in-tree*: the same fixture, same host process, same vectors directory — but swapping `levm` → its vendored `revm` backend flips the outcome from 6/6 pass to 0/6 pass, each failure a post-state-root mismatch. This is the cleanest possible proof that the divergence is in the revm collision predicate (`inner.rs:529`), not in test-harness plumbing.

Raw revme JSON outcome for the F1 (data-index 0) case at Cancun:

```
{"stateRoot":"0x9e0c81a717e7c51d5b58a1046e1e926ae30eeb3ee61b6831cbcc03e69d49a610",
 "logsRoot":"0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347",
 "output":"0x","gasUsed":85114,"pass":false,
 "errorMsg":"state root mismatch: got 0x9e0c…a610, expected 0xd8ab…de0f",
 "evmResult":"Success: Return","fork":"CANCUN","test":"create2collisionStorageParis","d":0,"g":0,"v":0}
```

`"evmResult": "Success: Return"` is the smoking gun: revm let the CREATE2 complete. Erigon and ethrex-levm return `ContractAddressCollision` at the same point — their state roots match the fixture because the pre-existing storage-only account is untouched and the CREATE2 caller just loses the gas + nonce bump.

Besu and Nethermind not executed in this session (no pre-built evmtool/nethtest binary in-tree, and the Gradle/.NET bootstrap is out of scope for this verification pass). Code-path evidence for those two clients remains in the table above.

---

## Live kurtosis fork reproduction (2026-04-22)

Reproduced as a **real consensus fork** on a two-client kurtosis devnet (erigon + reth, Prague, 32/32 validator split). Scripts live at [`kurtosis_demo/`](kurtosis_demo/):

- `run.sh` boots the enclave with an F1-shaped genesis: sender `0xa94f5374…` pre-funded, target `0x6295eE1B…` (= `CreateAddress(sender, 0)`) pre-allocated as `{nonce: 0, code: ∅, storage: {1 → 1}}`.
- `trigger.sh` sends a CREATE tx via **reth's** RPC (erigon rejects it at `eth_estimateGas` with `-32000 contract address collision`, proving the check fires there).
- `observe.sh` reads `eth_getCode(target)` and `eth_getStorageAt(target, 1)` on both clients.

Outcome on a working run:

```
erigon  code=0x     storage[1]=0x…01   (CREATE rejected, status=0x0, original storage preserved)
reth    code=0x02   storage[1]=0x…01   (CREATE succeeded, 1-byte contract deployed)
FORK — clients disagree on CREATE result (EIP-7610 storage-root check).
```

The two chains diverge at the block containing the tx — identical block hashes up to block *N−1*, different hashes from block *N* onward. Each client rejects the other's subsequent blocks; the network splits into two halves along the 50/50 validator stake.

---

## Summary

No arithmetic, address-derivation, or gas divergence at Prague. **One D-class consensus deviation** on the EIP-7610 storage-root condition of EIP-684 collision: revm/reth allows CREATE over a pre-existing `{storage ≠ ∅, nonce = 0, code = ∅}` account where erigon, besu, nethermind, and ethrex exceptionally halt.

Go-ethereum's implementation changed between the March 2025 snapshot (generic `GetStorageRoot` check) and the current HEAD (hardcoded allowlist of 28 mainnet addresses, `core/vm/eip7610.go`). On mainnet go-ethereum and all other clients agree. On non-mainnet chains, go-ethereum now also skips the storage check, making it co-divergent with reth against erigon/besu/nethermind/ethrex.

The divergence is **unreachable on canonical mainnet** under Keccak-256 preimage resistance. It is reachable on custom chains via genesis pre-alloc and in the EF state-test corpus (which erigon PASS / revme+reth FAIL). Reproduced live as a consensus fork on a kurtosis devnet — see [`kurtosis_demo/`](kurtosis_demo/). Twelve fuzzing vectors recorded.

## Recheck 2026-05-04

Verified against **revm `bd898624`** / **reth `a60c3ee340`**.

**Status: UNPATCHED in revm/reth.**

CREATE collision check at `revm/crates/context/src/journal/inner.rs:529` still only tests `code_hash != KECCAK_EMPTY || nonce != 0` — no storage-root check:

```rust
if target_acc.info.code_hash != KECCAK_EMPTY || target_acc.info.nonce != 0 {
    self.checkpoint_revert(checkpoint);
    return Err(TransferError::CreateCollision);
}
```

`AccountInfo` has no `storage_root` field, making the EIP-7610 check structurally impossible to implement without a data model change.

**Note on geth**: as of current `go-ethereum` (`efd6cdcff1`, v1.17.2-107) the EIP-7610 check is now a hardcoded allowlist of 28 historical mainnet addresses (`core/vm/eip7610.go`) rather than a generic `GetStorageRoot` call. On non-mainnet chains geth now also skips the check, making geth co-divergent with revm/reth against erigon/besu/nethermind/ethrex on custom chains.
