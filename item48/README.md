---
item: 48
title: SELFDESTRUCT (EIP-6780) on prefunded future address — cross-client
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 48. SELFDESTRUCT (EIP-6780) on prefunded future address — cross-client

**Status: Closed — no fork. All 5 clients handle "CREATE at prefunded addr + SELFDESTRUCT in same tx" identically: the balance is transferred to the beneficiary and the created-in-tx account is removed end-of-tx.**

#### Harness (`item48/selfdestruct_prefunded_create.json`)
State test targeting the computed CREATE address `0x6295ee1b4f6dd65047762f924ecd367c17eabf8f` (sender=`0xa94f…bf0b`, nonce=0 → RLP `d694…80`, keccak top-12-stripped; see `item48/src/bin/compute_addr.rs`). Pre-state seeds this address with balance=100 wei, empty code, nonce=0. Sender sends a CREATE tx with initcode `PUSH20 0xbeef…beef; SELFDESTRUCT`. Expected post-state: CREATE target is removed, beneficiary receives 100 wei.

#### Empirical + source-level verification

| Client | Runner | Outcome | Evidence |
|---|---|---|---|
| go-ethereum | `evm statetest --dump` (local build) | Created contract removed; beneficiary balance = 100 wei | Post-state root `0x6dfdd533…a285b` (matches `post.Prague[0].hash` in fixture) |
| besu | Source: `evm/src/main/java/.../operation/SelfDestructOperation.java:124-144` | `wasCreatedInTransaction(originator)` returns true → `willBeDestroyed=true` → `addSelfDestruct(originator)` + `setBalance(0)` after balance transfer | Same logic as geth; no surprise branches |
| nethermind | Source: `Nethermind.Evm/Instructions/EvmInstructions.ControlFlow.cs:229-233,253-271` | `AccessTracker.CreateList.Contains(executingAccount)` is true → `ToBeDestroyed(executingAccount)`, `AddToBalance(inheritor, balance)`, `SubtractFromBalance(executingAccount, balance)` | Identical semantics; `CreateList` tracks by identity, balance-only pre-existence is irrelevant |
| reth/revm | Source: `revm-context-11.0.2/src/journal/inner.rs:495-563` (trait in `revm-context-interface-16.0.0`, reth v2 pins `revm-context 13.0.0`/`revm-interpreter 34.0.0`; semantics stable since 6780 landed) | `acc.is_created_locally()` true after CREATE → marks `selfdestructed_locally`, zeroes balance; beneficiary credited before the zero | Same three-step result; no fork |
| ethrex (LEVM) | Source: `crates/vm/levm/src/opcode_handlers/system.rs:597-611` | `vm.substate.is_account_created(&to)` true → `transfer(to, beneficiary, balance)` + `balance = 0` + `add_selfdestruct(to)` | Identical; empirical run was attempted via `cargo test -p ethrex-test … selfdestructPrefundedCreate`, blocked by rocksdb C++ build failure under nix (`stdlib.h` header missing in gcc-14 toolchain) — not an ethrex bug |

**Conclusion**: uniform behavior. All 5 clients treat "prefunded balance + CREATE at that address" as a non-collision (CREATE collision check examines `nonce > 0 || codeHash != empty`, not balance; see EIP-684), then EIP-6780 deletes because same-tx-created. No divergence.

Not a candidate for a forking CTF tx.

## Files

- `selfdestruct_prefunded_create.json` — EF state test fixture for the prefunded CREATE + SELFDESTRUCT scenario
- `src/bin/compute_addr.rs` — computes the deterministic CREATE address (sender + nonce RLP → keccak)
- `Cargo.toml` / `Cargo.lock` — Rust harness manifest

## Erigon re-audit note

**#39–#40, #48–#49 SELFDESTRUCT EIP-6780** — `instructions.go::opSelfdestruct6780` at ~line 1328. Computes `newContract := IsNewContract(self)`. If `newContract`: `SubBalance(self)` + `AddBalance(beneficiary)` with self-beneficiary guard, then `Selfdestruct(self)`. If not: transfer-only when `self != beneficiary`, no deletion. Same-tx prefunded CREATE + SELFDESTRUCT: `IsNewContract` returns true → balance transferred to beneficiary, account marked for end-of-tx removal. Self-beneficiary variant: balance zeroed (no net self-transfer because same account), marked for removal. Matches geth/besu/nethermind/reth. *(Bullet shared with items #39, #40, #49.)*
