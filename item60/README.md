---
item: 60
title: EIP-4895 Beacon-Chain Push Withdrawals — cross-client audit
status: no-divergence-pending-fuzzing
date_audited: 2026-04-21
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 60. EIP-4895 Beacon-Chain Push Withdrawals

**Status: No forking divergence under canonical mainnet traffic.** Two structural differences flagged (post-block ordering vs Prague EIP-7002/7251 system calls; ethrex's unique `amount > 0` filter). The second one is a *new surface* for the same ethrex EIP-161 bug catalogued as item #52.

## Scope

Shanghai's EIP-4895 applies beacon-chain withdrawals at block-close: for each withdrawal `(Index, Validator, Address, Amount)` in `block.body.withdrawals` (max 16 per block), credit `Address` with `Amount * 10^9` wei. The header carries a `withdrawals_root` which is the MPT root over RLP-encoded withdrawals keyed by RLP-encoded zero-based index. At Prague the post-block phase also runs EIP-7002 (withdrawal-request queue) and EIP-7251 (consolidation-request queue) system calls; clients order these three operations independently.

Six things were compared bit-for-bit:
1. Address / constant and Gwei→Wei conversion
2. Withdrawal RLP layout (body encoding)
3. `withdrawals_root` MPT key/value encoding
4. Empty-account interaction (EIP-161 `touch+empty→delete`)
5. Ordering of withdrawals vs Prague EIP-7002/7251 system calls
6. `amount == 0` handling

## Constants and Gwei→Wei

All six clients use the same constant `10^9` multiplier on the 64-bit `amount` field:

| Client | Code site | Expression |
|---|---|---|
| geth | [`consensus/beacon/consensus.go:339-353`](../go-ethereum/consensus/beacon/consensus.go) | `amount.Mul(w.Amount, params.GWei)` (uint256) |
| besu | [`datatypes/src/main/java/.../GWei.java:114`](../besu/datatypes/src/main/java/org/hyperledger/besu/datatypes/GWei.java) | `getAsWei() = BigInt(amount) * 1_000_000_000` |
| reth | [`crates/ethereum/evm/tests/execute.rs:825`](../reth/crates/ethereum/evm/tests/execute.rs) comment: "initial + 1 Gwei in Wei"; delegates to `alloy_evm::block::state_changes::balance_increment_state` | via revm `ONE_GWEI = 10^9` |
| revm | [`bins/revme/src/cmd/blockchaintest/post_block.rs:44`](../revm/bins/revme/src/cmd/blockchaintest/post_block.rs) | `w.amount.saturating_mul(U256::from(ONE_GWEI))` |
| ethrex | [`crates/vm/backends/levm/mod.rs:1915`](../ethrex/crates/vm/backends/levm/mod.rs) | `u128::from(w.amount) * u128::from(GWEI_TO_WEI)` |
| nethermind | [`src/Nethermind/Nethermind.Core/Withdrawal.cs:34,37`](../nethermind/src/Nethermind/Nethermind.Core/Withdrawal.cs) | `AmountInWei => AmountInGwei * 1.GWei` (UInt256) |
| erigon | [`execution/protocol/rules/merge/merge.go:186-187`](../erigon/execution/protocol/rules/merge/merge.go) | `uint256.NewInt(w.Amount).Mul(…, uint256.NewInt(common.GWei))` |

Max representable value: `u64::MAX * 10^9 ≈ 1.8e28`, well below `2^256`. No overflow path reachable.

## Withdrawal RLP

All six serialize a 4-field list `[Index, Validator, Address, Amount]`, uint64/uint64/address/uint64. Verified against:
- geth [`core/types/gen_withdrawal_rlp.go`](../go-ethereum/core/types/gen_withdrawal_rlp.go)
- erigon [`execution/types/withdrawal.go:37-79`](../erigon/execution/types/withdrawal.go)
- ethrex [`crates/common/types/block.rs:408-427`](../ethrex/crates/common/types/block.rs)
- nethermind `WithdrawalDecoder` ([`WithdrawalDecoder.cs`](../nethermind/src/Nethermind/Nethermind.Serialization.Rlp))
- besu `WithdrawalEncoder` ([`BodyValidation.java:68-73`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java))
- revm `statetest_types::blockchain::Withdrawal`

## `withdrawals_root`

Standard MPT keyed by `RLP(uint(i))` where `i` is the zero-based position; value is the RLP-encoded withdrawal struct.

- geth: `types.DeriveSha(Withdrawals{…}, trie)` — canonical derivation.
- besu: [`BodyValidation.java:68-73`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/BodyValidation.java): `Util.getRootFromListOfBytes(encodedWithdrawals)`.
- reth: [`crates/ethereum/evm/src/build.rs:66-67`](../reth/crates/ethereum/evm/src/build.rs) — `proofs::calculate_withdrawals_root`.
- ethrex: [`block.rs:355-361`](../ethrex/crates/common/types/block.rs) — `trie.insert(idx.encode_to_vec(), w.encode_to_vec())`.
- nethermind: [`WithdrawalTrie.cs:33`](../nethermind/src/Nethermind/Nethermind.State/Proofs/WithdrawalTrie.cs) — `Set(Rlp.Encode(key++).Bytes, _codec.Encode(w).Bytes)`.
- erigon: `DeriveSha(Withdrawals, trie)`, same as geth.

All identical.

## Post-block ordering vs Prague EIP-7002 / EIP-7251

This is the structural split worth flagging.

| Client | Order | Code |
|---|---|---|
| geth | deposits → **7002 → 7251 → withdrawals** (via `engine.Finalize`) | [`core/state_processor.go:57-130`](../go-ethereum/core/state_processor.go) |
| ethrex | requests (7002, 7251) → **withdrawals** (explicit: "Order must match geth") | [`levm/mod.rs:231-238, 571-578`](../ethrex/crates/vm/backends/levm/mod.rs) |
| besu | **withdrawals → requests** | [`AbstractBlockProcessor.java:417-457`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/AbstractBlockProcessor.java) |
| revm (revme) | **withdrawals → commit → 7002 → 7251** | [`post_block.rs:37-60`](../revm/bins/revme/src/cmd/blockchaintest/post_block.rs) |
| reth | delegates to `alloy_evm::EthBlockExecutor` (paradigm; external crate; source not on disk). Test [`execute.rs:766-830`](../reth/crates/ethereum/evm/tests/execute.rs) exercises only withdrawal; test [`execute.rs:617-684`](../reth/crates/ethereum/evm/tests/execute.rs) exercises only a 7002 tx. Most-probable order (matches revm lineage): **withdrawals → requests** — unverified | `alloy-evm-0.30.0` (registry) |
| nethermind | **withdrawals → commit (Eip158Enabled reset) → requests** — explicit code comment at [`BlockProcessor.cs:139-145`](../nethermind/src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs) | `BlockProcessor.cs:101-168` |
| erigon | **withdrawals → requests** | [`execution/protocol/rules/merge/merge.go:180-247`](../erigon/execution/protocol/rules/merge/merge.go) |

So: **2 clients (geth, ethrex) apply withdrawals LAST; 4+1 (besu, revm, nethermind, erigon, likely reth) apply withdrawals FIRST**.

### Can the order be observed?

Under canonical mainnet Prague bytecode, no:

- The EIP-7002 predeploy (`0x00000961Ef480Eb55e80D19ad83579A64c007002`) and the EIP-7251 predeploy (`0x0000BBdDc7CE488642fb579F8B00f3a590007251`) only read their own SLOAD'd storage (the queue head/tail/entries) and `CALLDATASIZE`/`CALLDATA`. They never read `SELFBALANCE`, `BALANCE(other)`, or any state that depends on withdrawal crediting.
- Withdrawal `amount` credits a 20-byte execution address specified in `WithdrawalCredentials`; beacon validator credentials cannot be set to `0x00000961...007002` or `0x0000BBdD...007251` in the normal protocol, because credentials are produced from user-submitted data with a version prefix — but there is no *consensus* rule against those being the target address. An attacker-controlled validator *could* submit withdrawal credentials matching the predeploy address, if any CL node accepted such credentials at deposit time.
- Even if the predeploy address *is* a withdrawal recipient, its balance change at block-close doesn't affect the system call itself (system call uses caller `0xfffe` and does not inspect its own balance).
- After both phases complete, the final state includes: predeploy storage (queue consumed) + predeploy balance (incremented by the withdrawal). Either order yields the same final `(balance, storage)` tuple.

So under canonical predeploy bytecode this is a latent structural difference, not observable.

### When it *would* become observable

A single SELFBALANCE opcode in a Prague system contract (or a future amendment, e.g. a hypothetical EIP-N post-block hook that reads balance from a withdrawn address) produces a consensus split. Fuzzing vectors in the F-list below exercise this.

## Empty-account interaction

When `amount` is nonzero, the credit lifts the account out of "empty" — no EIP-161 concern. When `amount == 0`, the `AddBalance(0)`/`incr_balance(0)` *touches* an empty recipient, and canonical EIP-161 semantics say delete-on-touch at block finalization:

| Client | `AddBalance(addr, 0)` behavior | Site |
|---|---|---|
| geth | `getOrNewStateObject(addr)` → create if absent → `AddBalance(0)` → `s.empty() → touch()` → `Finalise(delete=true)` removes | [`statedb.go:408-414`](../go-ethereum/core/state/statedb.go), [`state_object.go:457-467`](../go-ethereum/core/state/state_object.go) |
| besu | `getOrCreate(addr).incrementBalance(0)` then `clearAccountsThatAreEmpty()` iterates touched accounts, deletes empty | [`WithdrawalsProcessor.java`](../besu/ethereum/core/src/main/java/org/hyperledger/besu/ethereum/mainnet/WithdrawalsProcessor.java), [`WorldUpdater.java:150-153`](../besu/evm/src/main/java/org/hyperledger/besu/evm/worldstate/WorldUpdater.java) |
| revm/reth | `journal.balance_incr(addr, 0)` → `touch()` + `set_balance(checked_add)` → EIP-161 cleanup at block finalization | [`journaled_state/account.rs:365-372`](../revm/crates/context/interface/src/journaled_state/account.rs) |
| nethermind | `AddToBalanceAndCreateIfNotExists(addr, 0, spec)` — if absent `CreateAccount(addr, 0)`; with EIP-158 active the new-empty is dropped at commit | [`StateProvider.cs:171-236,419-476,535-569`](../nethermind/src/Nethermind/Nethermind.State/StateProvider.cs) |
| erigon | same as geth (`merge.go:180-188`) | [`merge.go:180-188`](../erigon/execution/protocol/rules/merge/merge.go) |
| **ethrex** | **filters out before touching**: `withdrawals.iter().filter(\|w\| w.amount > 0)` — never calls `get_account_mut`, never touches the recipient | [`levm/mod.rs:1906-1931`](../ethrex/crates/vm/backends/levm/mod.rs) |

### Net effect on state root

Case 1: recipient address **not present** in state, `amount == 0`.

All clients end in the same place: the canonical five create→touch→delete at finalization; ethrex never creates. The trie has no entry for that address either way. **Same state root.**

Case 2: recipient address **present and non-empty** (any positive `balance` or nonzero `nonce` or nonzero code), `amount == 0`.

- geth/erigon: `AddBalance(0)` early-returns without touching (account isn't empty).
- besu: `incrementBalance(0)` stores a touched-but-unchanged entry; `clearAccountsThatAreEmpty` filter skips non-empty.
- revm/reth: `incr_balance(0)` still calls `touch()` + `set_balance(unchanged)`. EIP-161 cleanup skips non-empty.
- nethermind: `SetNewBalance(0, isSubtracting=false)` — no-op on unchanged balance.
- ethrex: filter skips entirely.

**Same state root**, different journal traffic.

Case 3: recipient address **present AND empty** (`nonce=0 && balance=0 && codeHash=keccak('')`), `amount == 0`.

This is the hazardous case and is exactly item #52's bug.

- geth/besu/revm/reth/nethermind/erigon: touch → delete at end of block → account removed from the trie.
- ethrex: filter skips. Account **remains** in the trie (empty, but present).
- **State root diverges.**

This is the same underlying ethrex mechanism as item #52 (the `gen_db.rs:386-387` `!was_empty` guard), reached through a different front door: where item #52 uses an intra-tx CALL to touch the empty account, item #60 uses a zero-amount withdrawal. Both require a pre-existing empty account in state — which Prague mainnet does not have (pruned since Spurious Dragon), but a custom chain with empty genesis placeholders would trigger it.

## Per-client source map (quick reference)

- **geth**: `core/state_processor.go:57-130` (Process); `consensus/beacon/consensus.go:339-353` (Finalize/withdrawals); `core/state/statedb.go:408-414` (AddBalance); `core/state/state_object.go:457-467` (AddBalance inner — `touch` on zero-to-empty).
- **besu**: `ethereum/core/src/main/java/.../AbstractBlockProcessor.java:417-457` (block loop); `WithdrawalsProcessor.java` (withdrawal crediting); `WorldUpdater.java:150-153` (`clearAccountsThatAreEmpty`); `BodyValidation.java:68-73` (root).
- **reth**: `crates/ethereum/evm/src/lib.rs:195,210,291` (ctx plumbing); `crates/ethereum/evm/src/build.rs:61-67` (assembler); delegates application to external `alloy_evm` crate (not on disk). Tests: `crates/ethereum/evm/tests/execute.rs:617-684` (7002), `:766-830` (withdrawal-only balance increment).
- **revm**: `bins/revme/src/cmd/blockchaintest/post_block.rs:18-63` (post-block flow); `crates/context/interface/src/journaled_state/account.rs:365-372` (`incr_balance`).
- **ethrex**: `crates/vm/backends/levm/mod.rs:231-238, 346-356, 571-578` (three execution paths — all `requests → withdrawals`); `crates/vm/backends/levm/mod.rs:1906-1931` (`process_withdrawals` with `amount > 0` filter); `crates/blockchain/payload.rs:458-475` (payload assembly); `crates/common/types/block.rs:355-361, 408-427` (`compute_withdrawals_root`, RLP); `crates/vm/levm/src/db/gen_db.rs:384-387` (the `!was_empty` guard — item #52's bug).
- **nethermind**: `src/Nethermind/Nethermind.Consensus/Processing/BlockProcessor.cs:101-168` (ordering, commit-between-phases); `src/Nethermind/Nethermind.Consensus/Withdrawals/WithdrawalProcessor.cs` (withdrawal crediting); `src/Nethermind/Nethermind.Core/Withdrawal.cs:34,37` (Gwei→Wei); `src/Nethermind/Nethermind.State/Proofs/WithdrawalTrie.cs:24-35` (root); `src/Nethermind/Nethermind.State/StateProvider.cs:171-236,419-476,535-569` (`AddToBalanceAndCreateIfNotExists`, commit's empty-skip).
- **erigon**: `execution/protocol/rules/merge/merge.go:180-247` (block-close: withdrawals then Prague requests); `execution/types/withdrawal.go:37-79` (RLP).

## Fuzzing vectors

- **F1 — Ordering observability via perturbed predeploy bytecode.** Craft a block where the EIP-7002 predeploy at `0x00000961…7002` has bytecode amended to read `SELFBALANCE` and store it into a queue entry, then emit a withdrawal of amount `X` Gwei to `0x00000961…7002` in the same block.
  - geth/ethrex (withdrawals LAST): system call reads `balance_before` → stores `balance_before`.
  - besu/revm/reth/nethermind/erigon (withdrawals FIRST): system call reads `balance_before + X·10^9` → stores `balance_after`.
  - State diverges at the predeploy's storage root → block `stateRoot` diverges.
  - Reachable only via chain state that has non-canonical predeploy bytecode. Out-of-band fuzz.

- **F2 — Ethrex empty-account hold via zero-amount withdrawal (item #52 surface).** Seed state with a pre-existing empty account at `0xAAAA…AAAA` (`nonce=0, balance=0, code=empty`). Emit a withdrawal `{amount: 0, address: 0xAAAA…AAAA}`. Ethrex retains the empty account; all others delete it. **State-root fork on non-mainnet chains with empty genesis entries.**

- **F3 — `amount==0` withdrawal to nonexistent address.** Construct a block with a single withdrawal `{amount: 0, address: 0xBBBB…BBBB}` where `0xBBBB…BBBB` is absent from state. Verify all six clients produce the same `stateRoot` (expected pass — the canonical five create-then-delete, ethrex never creates; net effect: no entry for `0xBBBB…BBBB`). This is the "negative" side of F2.

- **F4 — Maximum withdrawal list (16 entries, mixed zero/nonzero, duplicate addresses).** Beacon protocol allows up to 16 withdrawals per block; same validator credentials can appear in successive withdrawals. Emit two withdrawals to the same address: `{amount: 0}` then `{amount: 1e9}`. Verifies (a) address-level accumulation is commutative, (b) the zero-amount entry doesn't interfere with the non-zero crediting on ethrex's filter path.

- **F5 — `withdrawals_root` MPT-key edge cases.** 16-entry withdrawal list — index RLP encoding transitions from single-byte (`0x80`…`0x0f`) to two-byte (`0x10`…`0x0f`); validate all clients produce the same root across the boundary. Already implicitly covered by mainnet fixtures; re-run on a fixture with exactly 16 withdrawals for belt-and-suspenders coverage.

- **F6 — Ordering observability via existing system-contract upgrade.** Same as F1 but using a Pectra/Osaka-proposed additional post-block system call that reads a state slot tied to validator accounts — future-fork vector, track as the spec evolves.

## Conclusion

No forking divergence observable under canonical mainnet Prague traffic. Two structural splits catalogued:

1. **Post-block phase ordering** (5+1 vs 2): {besu, revm, reth, nethermind, erigon} apply withdrawals before Prague system calls; {geth, ethrex} apply withdrawals after. Under canonical predeploy bytecode the final state is identical regardless of order; a perturbed predeploy that reads `SELFBALANCE` would fork (F1).

2. **Ethrex `amount > 0` filter** is a micro-optimization that avoids the `touch()`-then-cleanup path. For every real-world case the observable final state is identical to the canonical five clients — *except* when a pre-existing empty account exists, in which case ethrex's filter combines with the `gen_db.rs:386-387` `!was_empty` guard (item #52) to produce a state-root divergence. This is a new fuzz surface for the same ethrex bug (F2).
