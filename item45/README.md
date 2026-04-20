---
item: 45
title: Transaction validation differences — sender-bytecode allowance with malformed `0xef01...` code
status: confirmed-forking
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 45. Transaction validation differences — sender-bytecode allowance with malformed `0xef01...` code

**Status: Investigated; divergence confirmed but requires CTF-harness state injection**

Broad surface area for state-dependent transaction validity: any check between "tx arrives" and "first opcode executes" is a potential fork vector. The strongest sub-lead — **sender-bytecode allowance when sender's code starts with `0xef01...` but is not a valid 23-byte delegation designator** — was investigated end-to-end.

**Predicate comparison (per-client sender-validation logic):**

All four non-reth clients use the **strict** predicate `len(code) == 23 AND code[0:3] == 0xef0100` to decide "is this a delegation designator?":

- **go-ethereum** (`core/types/tx_setcode.go:37-41`, `core/state_transition.go:321-327`):
  ```go
  func ParseDelegation(b []byte) (common.Address, bool) {
      if len(b) != 23 || !bytes.HasPrefix(b, DelegationPrefix) { return common.Address{}, false }
      return common.BytesToAddress(b[len(DelegationPrefix):]), true
  }
  // preCheck:
  if len(code) > 0 && !delegated { return ErrSenderNoEOA }
  ```
- **besu** (`evm/.../worldstate/CodeDelegationHelper.java:56-60`, `MainnetTransactionValidator.java:340-342`):
  ```java
  public static boolean hasCodeDelegation(final Bytes code) {
      return code != null && code.size() == 23
          && code.slice(0, 3).equals(CODE_DELEGATION_PREFIX);  // 0xef0100
  }
  // canSendTransaction:
  return codeHash.equals(Hash.EMPTY) || hasCodeDelegation(sender.getCode());
  ```
- **ethrex** (`crates/vm/levm/src/utils.rs:180-186`, `hooks/default_hook.rs:562-567`):
  ```rust
  pub fn code_has_delegation(code: &Bytes) -> Result<bool, VMError> {
      if code.len() == EIP7702_DELEGATED_CODE_LEN { // 23
          return Ok(code.get(..3).unwrap() == &SET_CODE_DELEGATION_BYTES); // [0xef,0x01,0x00]
      }
      Ok(false)
  }
  pub fn validate_sender(sender: Address, code: &Bytes) -> Result<(), VMError> {
      if !code.is_empty() && !code_has_delegation(code)? { return Err(SenderNotEOA(sender)); }
      Ok(())
  }
  ```
- **nethermind** (`Nethermind.Core/Eip7702Constants.cs:18-20`, `TransactionProcessor.ValidateSender`):
  ```csharp
  public static bool IsDelegatedCode(ReadOnlySpan<byte> code) =>
      code.Length == 23 && DelegationHeader.SequenceEqual(code[..3]);  // 0xef0100
  ```

Because the predicate tests **length + full 3-byte prefix**, these four clients classify *any* malformed `0xef01...` bytecode — wrong version byte, wrong length, or both — as **ordinary legacy contract code**, and reject the transaction with a "sender has code" error. They all agree with each other on this.

**reth/revm is different.** reth delegates the check to `Bytecode::is_eip7702()` (from `revm-bytecode`), which key-switches on how the bytecode was *decoded*, not on a post-hoc prefix test. Decoding happens at **state-insertion time**:

- **genesis import** (`reth/crates/storage/db-common/src/init.rs:313`) uses `Bytecode::new_raw_checked`, which *returns an error* for any `0xef01…` that isn't exactly `len==23` and version `0x00`.
- **EF blockchain-test runner** (`reth/testing/ef-tests/src/cases/blockchain_test.rs:217`) uses the same `insert_genesis_state` → `Bytecode::new_raw_checked` path. So EF tests that try to prestate a sender with malformed `0xef01...` code **fail to load on reth** entirely.
- **runtime state stages** and other storage paths use `Bytecode::new_raw`, which **panics** on malformed `0xef01…`.

Experimental confirmation: `item15/verify_fork/src/bin/eip7702_prefix.rs` compiles against the pinned `revm-bytecode = "9.0.0"` and exercises both constructors for five malformed variants. For every malformed case:
- `new_raw_checked` returns `Err("Unsupported Eip7702 version.")` or `Err("Eip7702 is not 23 bytes long")`.
- `new_raw` **panics** with `Expect correct bytecode: Eip7702(UnsupportedVersion | InvalidLength)` (from `revm-bytecode-9.0.0/src/bytecode/mod.rs:153`).

Only the valid `0xef0100 || addr20` case decodes as `Bytecode::Eip7702` on reth — identical to the predicate on the other four clients.

**Fork shape**

Given a prestate where the sender account holds malformed `0xef01aa…` runtime code (e.g. wrong version byte, right length):

| Client | Behavior at state load | Behavior on tx from that sender |
|---|---|---|
| go-ethereum | State accepted as-is | Tx rejected: `ErrSenderNoEOA` |
| besu | State accepted as-is | Tx rejected: `TX_SENDER_NOT_AUTHORIZED` |
| ethrex | State accepted as-is | Tx rejected: `SenderNotEOA` |
| nethermind | State accepted as-is | Tx rejected: `SenderNotEOA` |
| reth | **State rejected at load time** (`new_raw_checked` returns Err; ef-test fails with `DatabaseError::Other`) | (unreachable) |

So the observable divergence is:
- **Other four**: post-tx world state = prestate (tx rejected, no state change).
- **reth**: state can't be loaded → the client refuses to run the test or block at all.

**Reachability assessment**

Confirmed reachable only if the harness can inject raw malformed `0xef01…` sender code into prestate. In standard live-network execution this is **not** reachable because:
- EIP-3541 blocks new deployment of any `0xEF`-prefixed runtime code.
- A mainnet MDBX scan (see [item44/README.md](../item44/README.md)) found 0 candidates with `0xef01` prefix in live bytecode.

For a CTF state-test harness the reachability depends on how the evaluator injects initial state. If it uses each client's EF-style state-test runner directly, and reth's runner routes through `insert_genesis_state`, then reth refuses the test while the other four accept it and reject the tx consistently — this is still a divergent observable outcome (pass vs crash/refuse), though not a divergent post-state in the strict EVM-consensus sense.

Local reproducer: `item15/verify_fork/src/bin/eip7702_prefix.rs` — `cargo run --release --bin eip7702_prefix` prints the classification of each `0xef01…` variant by both `new_raw_checked` and `new_raw`.

## Erigon re-audit note

**#44–#45 reth/revm `0xef01` prefix reservation** — reth-specific; erigon's delegation predicate matches the strict `len==23 && prefix==0xef0100` of geth/besu/ethrex/nethermind, so malformed `0xef01...` is treated as ordinary legacy code. Not affected. *(Bullet shared with [item44/README.md](../item44/README.md).)*
