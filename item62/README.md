# Item #62 — CREATE / CREATE2 contract creation at Prague

**Status:** divergence-found-pending-fuzzing — audited 2026-04-21.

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

Prague mandates (EIP-7610, "Revert creation in case of non-empty storage") that a CREATE/CREATE2 collision must fire when *any* of nonce, code, **or storage_root** is non-empty on the target account. Five clients implement the three-condition check; revm (and therefore reth) checks **only two** — nonce and code-hash.

| Client | File:line | Collision check |
| --- | --- | --- |
| go-ethereum | `core/vm/evm.go:458-464` | `GetNonce ≠ 0 ∨ contractHash ∉ {∅, EmptyCodeHash} ∨ storageRoot ∉ {∅, EmptyRootHash}` |
| erigon | `execution/vm/evm.go:554` | `nonce ≠ 0 ∨ !contractHash.IsEmpty() ∨ hasStorage` |
| besu | `evm/.../ContractCreationProcessor.java:121-125` | `nonce ≠ 0 ∨ !code.isEmpty() ∨ !isStorageEmpty()` |
| nethermind | `Nethermind.State/WorldState.cs:313-319` | `IsContract ∨ !Nonce.IsZero ∨ !IsStorageEmpty` |
| ethrex | `crates/vm/levm/src/account.rs:113-115` | `has_code() ∨ has_nonce() ∨ has_storage` |
| **revm / reth** | **`crates/context/src/journal/inner.rs:529`** | **`code_hash ≠ KECCAK_EMPTY ∨ nonce ≠ 0`** (storage **not checked**) |

Corroborating evidence inside the revm/reth trees:

- `reth/.github/scripts/hive/expected_failures.yaml:26-100` explicitly lists ~50 failing EIP-7610 state-test variants (`test_init_collision_*` `non-empty-balance` cases across Cancun/Paris/Shanghai/Prague/Osaka) with a comment acknowledging the gap: *"Requires hash collision on create2 address to target already deployed accounts with storage. ~20-30 such accounts exist from before the state-clear EIP."*
- `revm/bins/revme/src/cmd/blockchaintest.rs:1073-1085` and `revm/bins/revme/src/cmd/statetest/runner.rs:67-73` skip `paris/eip7610_create_collision` fixtures and `RevertInCreateInInit*.json`, `dynamicAccountOverwriteEmpty*.json`, `create2collisionStorage.json`.

### Reachability on canonical mainnet

The ~25–28 pre-Spurious-Dragon accounts that have `storage_root ≠ ∅` while `nonce = 0` and `code = ∅` all live at *contract addresses* (keccak-derived). Hitting one with CREATE requires a `rlp(sender,nonce)` hash collision; hitting one with CREATE2 requires a `keccak(0xff‖sender‖salt‖initcodehash)` collision. Both are cryptographically infeasible under SHA-3-256 preimage resistance. **On canonical mainnet the divergence is unreachable in practice.**

### Reachability off mainnet

- **Genesis pre-allocs.** Any alt-L1, testnet, or devnet whose genesis places `{storage ≠ ∅, nonce = 0, code = ∅}` at an address then reachable by CREATE/CREATE2 (e.g. deterministic-deployment-proxy style keccak-derived addresses) will fork at first collision.
- **EIP-2935 / EIP-4788 etc. predeploy addresses.** If a custom chain defines a predeploy at a sender-nonce-1 style address with non-empty storage but chooses to redeploy it via CREATE, revm/reth will silently overwrite where the other five clients exceptionally-halt.
- **Ethereum Foundation state-test fixtures.** The reth/revm test runners already acknowledge the gap by skipping the relevant Hive/state-test corpus.

This is similar in shape to [item #52](../item52/README.md) (ethrex EIP-161 `!was_empty` deletion gate): a consensus deviation unreachable on canonical mainnet but reachable in test fixtures and custom-chain genesis. **D-class.**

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
Genesis pre-alloc: `{addr: 0x…, nonce: 0, code: 0x, storage: {0x1 → 0x1}}`. Tx sends CREATE2 to `addr` via deterministic-deployment-proxy pattern (or CREATE with sender-nonce such that `CreateAddress(sender, nonce) == addr`). **Expected fork:** revm/reth succeeds (overwrites storage), the other five exceptionally halt with `ContractAddressCollision`. Post-state diverges on deployed code, nonce, and storage slots. This is the primary D-class divergence flagged above.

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

## Summary

No arithmetic, address-derivation, or gas divergence at Prague. **One D-class consensus deviation** on the EIP-7610 storage-root condition of EIP-684 collision: revm/reth allows CREATE over a pre-existing `{storage ≠ ∅, nonce = 0, code = ∅}` account where geth/erigon/besu/ethrex/nethermind halt. Unreachable on canonical mainnet under keccak preimage resistance; reachable on custom chains, test fixtures, and any network whose genesis places storage at keccak-derived addresses. Twelve fuzzing vectors recorded.
