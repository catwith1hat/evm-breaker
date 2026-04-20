---
item: 44
title: reth/revm raw bytecode decoding reserves the full `0xef01` prefix family
status: confirmed-forking
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 44. reth/revm raw bytecode decoding reserves the full `0xef01` prefix family

**Status: Confirmed divergence — Theoretical / Custom-prestate only**

While reviewing the Prague sender-bytecode rule, a more specific asymmetry showed up in **reth/revm**.

What the other clients do:
- **go-ethereum** `ParseDelegation`
- **besu** `hasCodeDelegation`
- **ethrex** `code_has_delegation`
- **nethermind** `Eip7702Constants.IsDelegatedCode`

All four use the same predicate:
- bytecode length must be exactly `23`
- prefix must be exactly `0xef0100`

So for those clients, malformed code such as:
- `0xef01` with the wrong version byte,
- `0xef0100` with the wrong length,
- or any other non-23-byte `0xef01...` prefix collision

is just **ordinary contract code**, not a delegation designation.

What reth/revm does differently:
- `revm-bytecode` `Bytecode::new_raw_checked` treats **any raw bytecode starting with `0xef01`** as "must be EIP-7702".
- It then rejects anything that is not exactly:
  - length `23`
  - magic `0xef01`
  - version byte `0x00`

Implications observed in local code:
- `reth` genesis import (`storage/db-common/src/init.rs`) uses `Bytecode::new_raw_checked`, so malformed `0xef01...` bytecode in genesis is rejected outright.
- `reth` RPC/state provider paths and test utilities use `Bytecode::new_raw`, which `expect`s valid bytecode and can therefore panic on malformed `0xef01...` state code.

Why this matters:
- The other four clients would simply treat malformed `0xef01...` as legacy bytecode and continue normally.
- `reth` instead appears to reserve that prefix family at the bytecode-decoder layer.
- If a state can legally contain malformed `0xef01...` code, then transactions touching that account could diverge:
  - sender validation,
  - code loading,
  - genesis/state import,
  - or block execution if such code is already present.

Reachability assessment:
- **Custom prestate / genesis:** reachable.
  - **go-ethereum** genesis import writes `account.Code` straight into state via `statedb.SetCode(addr, account.Code)`.
  - **besu** genesis loading parses `code` as raw bytes and writes it directly with `account.setCode(genesisAccount.code())`.
  - **nethermind** state-test/genesis setup inserts raw bytes through `stateProvider.InsertCode(...)` with no EIP-7702-specific validation.
  - **reth** is the outlier because it decodes alloc bytecode through `Bytecode::new_raw_checked`.
- **Ordinary post-London deployment:** not reachable.
  - EIP-3541 prevents creation of new runtime code that begins with `0xEF`, so malformed `0xef01...` code is not deployable via a normal Prague-era transaction.
- **Existing state on a fixed chain:** only interesting if the account code starts with malformed `0xef01...`, not merely any `0xEF...`.
  - The practical fork shape would be: find a contract already present in state with malformed `0xef01...` runtime code, then send a transaction that forces clients to load or execute that code.
  - geth/Besu/Nethermind/ethrex should treat it as ordinary legacy bytecode.
  - reth/revm should reject it or fail while decoding/loading it as EIP-7702-typed bytecode.

Important caveat:
- On standard post-EIP-3541 chains, *newly deployed* code cannot start with `0xEF`, so this is **not** obviously reachable through an ordinary Prague-era contract creation transaction.
- It may still be reachable via:
  - custom genesis/state setup,
  - pre-existing historical code,
  - or a CTF environment that allows arbitrary initial state.
- There was no London migration step removing pre-existing `0xEF`-prefixed bytecode from state; EIP-3541 only blocked new deployments. So the live-chain version of this lead depends on finding a pre-existing malformed `0xef01...` contract.

**Mainnet Verification:**
A scan of 2,301,834 bytecodes on a mainnet database (via custom MDBX scanner in `item44/`) found **0 candidates**. No legacy bytecode starting with `0xef01` exists on the current mainnet. This is likely due to the rarity of `0xef` as a starting opcode pre-London and the fact that EIP-3541 has since blocked new `0xEF`-prefixed deployments.

**Conclusion:**
This is a **non-exploitable divergence on the live Ethereum mainnet**. However, it remains a valid forking vector for:
- Custom genesis/state setup (e.g., CTFs, private networks).
- Local testing environments where raw state injection is used.
- Any network that had `0xef01` bytecode in state before London-era restrictions.

Local reproducer: `item15/verify_fork/src/bin/eip7702_prefix.rs`
- `cargo run --bin eip7702_prefix` demonstrates the divergence in classification.

## Files

- `scan_mdbx` — compiled mainnet MDBX scanner binary
- `scan_mdbx.py` — Python driver for the scanner
- Reproducer: [`item15/verify_fork/src/bin/eip7702_prefix.rs`](../item15/verify_fork/src/bin/eip7702_prefix.rs)

## Erigon re-audit note

**#44–#45 reth/revm `0xef01` prefix reservation** — reth-specific; erigon's delegation predicate matches the strict `len==23 && prefix==0xef0100` of geth/besu/ethrex/nethermind, so malformed `0xef01...` is treated as ordinary legacy code. Not affected. *(Bullet shared with item #45.)*
