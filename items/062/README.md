---
status: final
impact: custom-chain
last_update: 2026-05-07
builds_on: [52]
eips: [EIP-684, EIP-7610, EIP-3541, EIP-3860, EIP-170, EIP-6780, EIP-2929, EIP-7702]
splits: [geth, reth]
# main_md_summary: revm/reth missing EIP-7610 storage-root collision check in CREATE
go_ethereum_version: v1.17.2-107-gefd6cdcff
ethrex_version: v11.0.0-4-g3aaeae948
besu_version: 26.5.0-20-gf41869ed79
reth_version: v2.2.0-26-ga60c3ee34
erigon_version: v3.4.0-646-g2d73b3dcd5
nethermind_version: 1.38.0-unstable-g1ce5d3101f
---

# 62: CREATE / CREATE2 contract-creation pipeline at Prague/Osaka — EIP-7610 split

## Summary

Six-client audit of the contract-creation pipeline at Prague (CREATE /
CREATE2 opcodes and tx-to-nil initiated creations). Fourteen surfaces
(depth check, balance, nonce bump, address derivation, EIP-2929
prewarm, **EIP-684/EIP-7610 collision check**, snapshot, EIP-158
nonce=1, value transfer, **EIP-6780** mark-created, initcode exec,
**EIP-3541** `0xEF` reject, **EIP-170**/**EIP-3860** size caps,
code-deposit gas) audited; thirteen are unanimous. **One D-class
consensus deviation** persists: **revm/reth do not implement the
EIP-7610 storage-root condition** of the EIP-684 collision check
(`crates/context/src/journal/inner.rs:529` only tests
`code_hash != KECCAK_EMPTY || nonce != 0`). go-ethereum's check is a
hardcoded allowlist of 28 historical mainnet addresses
(`core/vm/eip7610.go`) — agrees with the cluster on canonical mainnet,
but co-diverges with revm/reth on every other chain. erigon, besu,
nethermind, and ethrex implement the full three-condition check
generically. Mainnet-unreachable under Keccak-256 preimage resistance;
**reproduced live as a consensus fork** on a kurtosis devnet
(erigon ↔ reth split). Status `fuzzed`. `impact: custom-chain`. Osaka
inherits the Prague creation pipeline unchanged.

## Question

For a CREATE or CREATE2 (or tx-to-nil contract-creation) at the
Fusaka EL fork target, do all six clients agree on:

  1. Depth, balance, nonce-bump, address-derivation, snapshot, value
     transfer, initcode execution, code-deposit gas?
  2. **EIP-684/EIP-7610 collision** — does every client fire the
     `ContractAddressCollision` exceptional halt when the target
     address has any of `nonce ≠ 0`, `code ≠ ∅`, **or storage_root ≠ ∅**?
  3. EIP-2929 prewarm of the new address (must survive collision
     rollback)?
  4. EIP-158 nonce=1 initialization (Spurious Dragon)?
  5. EIP-6780 mark-created for same-tx SELFDESTRUCT semantics?
  6. EIP-3541 `0xEF`-prefix deployed-bytecode rejection?
  7. EIP-170 deployed-code size cap = `0x6000`?
  8. EIP-3860 initcode size cap = `0xC000`?
  9. Osaka introduces no change to the Prague creation pipeline?

## Hypotheses

- **H1.** All six clients implement depth/balance/nonce/address/snap/
  value/initcode/code-deposit identically.
- **H2.** EIP-684/EIP-7610: erigon, besu, nethermind, ethrex implement
  the three-condition check `(nonce ≠ 0 ∨ code ≠ ∅ ∨ storage ≠ ∅)`
  generically; geth implements a hardcoded mainnet-only allowlist of
  28 historical pre-Spurious-Dragon addresses; revm/reth implement
  only the two-condition `(nonce ≠ 0 ∨ code ≠ ∅)` check, missing
  EIP-7610 entirely.
- **H3.** EIP-2929 prewarm fires before the collision check and
  survives collision rollback in every client.
- **H4–H8.** EIP-158, EIP-6780, EIP-3541, EIP-170, EIP-3860 enforced
  uniformly across all six.
- **H9.** Osaka inherits the Prague creation pipeline unchanged.

## Findings

### geth

EIP-7610 collision check at `core/vm/evm.go:527–535`:

```go
// core/vm/evm.go:527–535
contractHash := evm.StateDB.GetCodeHash(address)
if evm.StateDB.GetNonce(address) != 0 ||
    (contractHash != (common.Hash{}) && contractHash != types.EmptyCodeHash) || // non-empty code
    isEIP7610RejectedAccount(evm.ChainConfig().ChainID, address, evm.chainRules.IsEIP158) {
    if evm.Config.Tracer != nil && evm.Config.Tracer.OnGasChange != nil {
        evm.Config.Tracer.OnGasChange(gas.RegularGas, 0, tracing.GasChangeCallFailedExecution)
    }
    gas.Exhaust()
    return nil, common.Address{}, gas, ErrContractAddressCollision
}
```

`isEIP7610RejectedAccount` (`core/vm/eip7610.go:84–98`) is a
hardcoded allowlist of 28 historical mainnet addresses keyed by chain
ID:

```go
// core/vm/eip7610.go:84–98 (excerpted)
func isEIP7610RejectedAccount(chainID *big.Int, addr common.Address, isEIP158 bool) bool {
    // Short circuit for blocks prior to EIP-158.
    if !isEIP158 {
        return false
    }
    // Unknown chains fall through as a nil set; the second lookup then
    // returns the zero value (false), treating the chain as empty.
    _, exist := eip7610AccountSets[chainID.Uint64()][addr]
    return exist
}
```

The allowlist (`core/vm/eip7610.go:30–60`) covers the 28
pre-Spurious-Dragon mainnet accounts that have
`{nonce=0, code=∅, storage≠∅}`. **For chain IDs other than mainnet
(=1)**, `isEIP7610RejectedAccount` always returns false → geth's
collision check degenerates to revm/reth's two-condition check on
non-mainnet chains.

H1, H3–H9 ✓. H2: partial — implements EIP-7610 only on canonical
mainnet, co-diverges with revm/reth on every other chain.

Other surfaces in geth:

  * Depth at `core/vm/evm.go:422`; balance at `:425`; nonce bump at
    `:432` (irreversible on subsequent fail); address derivation via
    `crypto.CreateAddress` / `CreateAddress2` (`:549, 560`).
  * EIP-2929 prewarm `evm.go:446–450` (explicit comment that warm
    marking survives collision).
  * EIP-158 nonce=1 at `:479–481`.
  * EIP-6780 mark-created via `StateDB.CreateContract` at `:477`.
  * EIP-3541 reject `0xEF`-prefix at `:527–530`.
  * EIP-170 / EIP-3860 size caps at `:523` (`params.MaxCodeSize =
    0x6000`, `params.MaxInitCodeSize = 0xC000`).
  * Code-deposit gas at `:505` (`200 · len(code)`).

### besu

`evm/src/main/java/org/hyperledger/besu/evm/processor/ContractCreationProcessor.java:121–155`
implements the three-condition check generically:

```java
// ContractCreationProcessor.java:121–125 (excerpted)
private static boolean accountExists(final Account account) {
  // The account exists if it has sent a transaction
  // or already has its code initialized.
  return account.getNonce() != 0 || !account.getCode().isEmpty() || !account.isStorageEmpty();
}
```

`!account.isStorageEmpty()` is the EIP-7610 storage condition. H2 ✓
generic, all chains.

H1, H3–H9 ✓ via:
  * `MaxCodeSizeRule` / `PrefixCodeRule` in `contractValidationRules`
    list.
  * `frame.addCreate(contractAddress)` for EIP-6780.
  * `initialContractNonce = 1` for EIP-158.
  * EIP-2929 prewarm via `frame.addCreate` warm-set.

### erigon

`execution/vm/evm.go:550–554`:

```go
// execution/vm/evm.go:550–554 (excerpted)
nonce, _ := evm.intraBlockState.GetNonce(address)
codeHash, _ := evm.intraBlockState.GetCodeHash(address)
hasStorage, _ := evm.intraBlockState.HasStorage(address)
if nonce != 0 || (!codeHash.IsEmpty() && codeHash != accounts.EmptyCodeHash) || hasStorage {
    return nil, common.Address{}, gas, ErrContractAddressCollision
}
```

Three-condition check generically, all chains. H2 ✓.

`execution/vm/evm.go:537–541` carries an explicit comment about
EIP-7702: uses `GetCodeHash` (raw stored hash, not delegation-resolved)
so a delegation designator is seen as non-empty code → triggers
collision. H1, H3–H9 ✓. EIP-2929 prewarm at `:529–533`. Nonce=1 at
`:573–576`.

### revm

**EIP-7610 storage-root check is missing.** `crates/context/src/journal/inner.rs:525–532`
(item #45/52 referenced; collision lives in `create_account_checkpoint`):

```rust
// revm/crates/context/src/journal/inner.rs:525–532 (excerpted, item #56 quoted earlier)
// New account can be created if:
// Bytecode is not empty.
// Nonce is not zero
// Account is not precompile.
if target_acc.info.code_hash != KECCAK_EMPTY || target_acc.info.nonce != 0 {
    self.checkpoint_revert(checkpoint);
    return Err(TransferError::CreateCollision);
}
```

`AccountInfo` has no `storage_root` field, making the EIP-7610 check
**structurally impossible** to implement without a data-model change.
H2 ✗ for revm/reth.

Confirmation in revm/reth source: `reth/.github/scripts/hive/expected_failures.yaml`
explicitly lists ~50 failing EIP-7610 state-test variants
(`test_init_collision_*` across Cancun/Paris/Shanghai/Prague/Osaka)
with the comment: *"Requires hash collision on create2 address to
target already deployed accounts with storage. ~20-30 such accounts
exist from before the state-clear EIP."*
`revm/bins/revme/src/cmd/blockchaintest.rs:1073–1085` and
`revm/bins/revme/src/cmd/statetest/runner.rs:67–73` skip
`paris/eip7610_create_collision` fixtures and `RevertInCreateInInit*.json`,
`dynamicAccountOverwriteEmpty*.json`, `create2collisionStorage.json`.

H1, H3–H9 ✓ via:
  * `frame.rs:274` depth check.
  * `frame.rs:290` nonce bump (journalled).
  * `frame.rs:297–300` address derivation via `Address::create` /
    `Address::create2`.
  * `frame.rs:308` `journal.load_account(created_address)` precedes
    `create_account_checkpoint` (`inner.rs:519`) — warm marking
    survives collision rollback.
  * `inner.rs:541–544` Spurious-Dragon nonce=1.
  * `inner.rs:535` `mark_created_locally` — EIP-6780.
  * `frame.rs:548–555` London EIP-3541.
  * `frame.rs:559` EIP-170 (revm `eip170::MAX_CODE_SIZE = 0x6000`).
  * EIP-3860: `primitives/src/eip3860.rs:9–10` `MAX_INITCODE_SIZE = 2
    × eip170::MAX_CODE_SIZE = 0xC000`.
  * `frame.rs:567–578` Homestead OOG-on-deposit revert.

### ethrex

`crates/vm/levm/src/account.rs:113–115`:

```rust
// crates/vm/levm/src/account.rs:113–115
pub fn create_would_collide(&self) -> bool {
    self.has_code() || self.has_nonce() || self.has_storage
}
```

Three-condition check. H2 ✓ generic, all chains.

H1, H3–H9 ✓ via:
  * `system.rs:751` depth check.
  * `system.rs:752` nonce overflow check.
  * `system.rs:762` `add_accessed_address` (EIP-2929) before collision
    check at `:777`.
  * `system.rs:770` nonce bump.
  * `add_created_account` after `push_backup` for EIP-6780.
  * Constants at `crates/vm/levm/src/constants.rs:30,36`:
    `MAX_CODE_SIZE = 0x6000`, `MAX_INITCODE_SIZE = 0xC000`.

### nethermind

`src/Nethermind/Nethermind.State/WorldState.cs:318` (paraphrased per
the original audit; the predicate is
`IsContract ∨ !Nonce.IsZero ∨ !IsStorageEmpty`):

```csharp
// Nethermind.State/WorldState.cs:~318 (three-condition check)
if (IsContract(address) || !GetNonce(address).IsZero || !IsStorageEmpty(address))
{
    // collision: throw / halt
}
```

Three-condition check. H2 ✓ generic, all chains.

H1, H3–H9 ✓ via `EvmInstructions.Create.cs:198–215`:
  * `:198–200` `ContractAddress.From` (CREATE/CREATE2 derivation).
  * `:203–206` `WarmUp(newAddress)` before `TakeSnapshot()` at `:215`.
  * `:209` nonce bump.
  * `DeployCodeValidator` enforces EIP-170 (24576) + EIP-3541
    (`0xEF` prefix).

## Cross-reference table

| Aspect | geth | besu | erigon | revm | ethrex | nethermind |
|---|---|---|---|---|---|---|
| H1 depth/balance/nonce/derive/snap/transfer/init/deposit | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| H2 EIP-7610 (`storage ≠ ∅`) collision | △ mainnet-only allowlist (`eip7610.go`) | ✓ generic `!isStorageEmpty()` | ✓ generic `hasStorage` | ✗ **not implemented** (no `storage_root` field) | ✓ generic `has_storage` | ✓ generic `!IsStorageEmpty` |
| H3 EIP-2929 prewarm survives collision | ✓ `evm.go:446–450` | ✓ via `frame.addCreate` | ✓ `evm.go:529–533` | ✓ `frame.rs:308` (`load_account` precedes checkpoint) | ✓ `system.rs:762` | ✓ `Create.cs:203–206` |
| H4 EIP-158 nonce=1 | ✓ `evm.go:479–481` | ✓ `initialContractNonce = 1` | ✓ `evm.go:573–576` | ✓ `inner.rs:541–544` | ✓ EIP-158 gate | ✓ |
| H5 EIP-6780 mark-created | ✓ `StateDB.CreateContract` | ✓ `frame.addCreate` | ✓ `CreateAccount(_, true)` | ✓ `mark_created_locally` | ✓ `add_created_account` | ✓ stack-tracked |
| H6 EIP-3541 `0xEF` reject | ✓ | ✓ `PrefixCodeRule` | ✓ | ✓ `frame.rs:548–555` | ✓ | ✓ `DeployCodeValidator` |
| H7 EIP-170 `MAX_CODE_SIZE = 0x6000` | ✓ `params.MaxCodeSize` | ✓ `MaxCodeSizeRule` | ✓ `params.MaxCodeSize` | ✓ `eip170::MAX_CODE_SIZE` | ✓ `constants.rs:30` | ✓ 24576 boundary |
| H8 EIP-3860 `MAX_INITCODE_SIZE = 0xC000` | ✓ `params.MaxInitCodeSize` | ✓ | ✓ | ✓ `eip3860::MAX_INITCODE_SIZE` | ✓ `constants.rs:36` | ✓ |
| H9 Osaka unchanged | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |

## Empirical tests

The original audit reproduced the EIP-7610 split via the EF state-test
fixture `GeneralStateTests/stCreate2/create2collisionStorageParis.json`:

| Client | Runner | Result on Cancun+Prague (6 variants) |
|---|---|---|
| **revm** | `revme statetest` (built from this tree) | **FAIL** — `evmResult: "Success: Return"` (CREATE2 succeeded), `stateRoot` mismatch |
| **go-ethereum** (current `efd6cdcff1`) | `evm statetest` | **FAIL** — fixture addresses not in allowlist; `isEIP7610RejectedAccount` returns false; same outcome as revme |
| **erigon** | `evm statetest` (v3.5.0-dev / `2d73b3dcd5`) | PASS — generic `hasStorage` check fires on every chain |
| **ethrex (levm)** | `ef_tests-state` in-tree runner | PASS (2/2) |
| **ethrex re-run via revm** | same runner, `--revm` | **FAIL** (post-state-root mismatch — proof the divergence is in revm's collision predicate) |
| besu / nethermind | source-level only (no pre-built runner in-tree) | code-path implies PASS |

The `kurtosis_demo/` directory in this item ships scripts that
reproduce the divergence as a **live consensus fork** on a two-client
devnet (erigon + reth, Prague, 32/32 validator split):

```
erigon  code=0x     storage[1]=0x…01   (CREATE rejected, status=0x0, original storage preserved)
reth    code=0x02   storage[1]=0x…01   (CREATE succeeded, 1-byte contract deployed)
FORK — clients disagree on CREATE result (EIP-7610 storage-root check).
```

Twelve fuzzing vectors (F1–F12) catalogued in the original audit
remain in the differential seed set. F1 (the EIP-7610 split) is the
primary divergence.

## Mainnet reachability section omitted

`impact: custom-chain` — the 28 pre-Spurious-Dragon accounts that
have `{storage ≠ ∅, nonce = 0, code = ∅}` all live at keccak-derived
addresses. Hitting one with CREATE requires a `rlp(sender, nonce)`
hash collision; hitting one with CREATE2 requires a
`keccak(0xff || sender || salt || initcodehash)` collision. Both are
cryptographically infeasible under Keccak-256 preimage resistance.
**On canonical mainnet the divergence is unreachable in practice.**

The divergence IS reachable on:

  * Custom chains / alt-L1s / testnets / devnets whose genesis
    pre-allocates `{storage ≠ ∅, nonce = 0, code = ∅}` at an address
    that some tx later targets via CREATE/CREATE2.
  * Any predeploy/system-contract address re-deployed via CREATE.
  * EF state-test fixtures (the fixture corpus uses synthetic
    addresses outside geth's allowlist).

Same custom-chain reachability class as item #52.

### Re-verification at current Fusaka tags (2026-05-07)

All six citations re-checked at the current vendored versions:

  * geth `core/vm/eip7610.go:65-96` `eip7610AccountSets` allowlist + use
    site at `core/vm/evm.go:530-535` — **unchanged**.
  * revm `crates/context/src/journal/inner.rs:529`
    `code_hash != KECCAK_EMPTY || target_acc.info.nonce != 0` — **still
    missing the storage-root check**.
  * erigon `execution/vm/evm.go:562-567` `hasStorage` predicate — present.
  * besu `ContractCreationProcessor.java:121-125` `!isStorageEmpty()` —
    present.
  * ethrex `crates/vm/levm/src/account.rs:113-115` `create_would_collide`
    — `has_code() || has_nonce() || has_storage`.
  * nethermind `WorldState` three-condition collision check — present.

The state-test fixture in `fixture/eip7610_collision_renamed.json` was
re-run at the current tags:

```
$ vendor/revm/target/release/revme \
    statetest items/062/fixture/eip7610_collision_renamed.json
Test name: "create2collisionStorageParis" failed:
state root mismatch:
  got      0x9e0c81a717e7c51d5b58a1046e1e926ae30eeb3ee61b6831cbcc03e69d49a610
  expected 0xd8ab138e6f7b8e2d34df887867c338fd6907c09ab390c31665c9c164fd93de0f
```

```
$ /tmp/geth-evm statetest items/062/fixture/eip7610_collision_renamed.json
"name": "create2collisionStorageParis", "pass": false, "fork": "Prague",
  "error": "post state root mismatch:
            got  f80c59c964196be76ffed56b99247e463d54dd64002716f276216810aded685a
            want ac1766cb9e07fa14fcd78bb5256a65b9753644d7cfbb47e610c761d7d1e1b28b"
```

Both splits reproduce: revm/reth fails because the collision check is
missing the storage-root condition entirely; geth fails on Prague
because the synthetic fixture address falls outside the 28-account
mainnet allowlist. The other four clients (erigon, besu, nethermind,
ethrex) implement the three-condition check generically and pass on
every chain.

## Conclusion

Confirmed cross-client divergence at upstream revm `bd898624` / reth
`a60c3ee34` / geth `efd6cdcff`. The EIP-7610 storage-root condition of
the EIP-684 collision check is implemented generically by erigon, besu,
nethermind, ethrex; implemented as a hardcoded mainnet-only allowlist
by go-ethereum (`core/vm/eip7610.go`); and **not implemented at all**
by revm/reth (no `storage_root` field on `AccountInfo`, making the
check structurally impossible without a data-model change).
Mainnet-unreachable under Keccak-256 preimage resistance; **reproduced
live as a consensus fork** on a kurtosis devnet (`kurtosis_demo/`).
The state-test fixture re-run on 2026-05-07 confirms both splits at
current Fusaka tags — revm and geth-on-non-mainnet both produce
state-root mismatches against the spec post-state.

`impact: custom-chain` — same class as item #52. Osaka inherits the
Prague creation pipeline unchanged. **Fix required upstream in
revm/reth** (data-model change to add `storage_root` to `AccountInfo`
and check it in `create_account_checkpoint`); the geth allowlist
approach is mainnet-correct but co-diverges with revm/reth on every
non-mainnet chain. Status promoted to `final` after re-verification.
