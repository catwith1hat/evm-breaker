---
item: 45c
title: Chain-ID mismatch and type-4 tx validation ordering
status: no-divergence
date_audited: original (reconfirmed 2026-04-20 via Erigon re-audit)
clients: [go-ethereum, besu, reth, ethrex, nethermind, erigon]
---

# 45c. Chain-ID mismatch and type-4 tx validation ordering

**Status: Closed — no fork. Admit/reject decision is identical across all 5 clients for every sub-case. Only error-type string differs (logged as D6).**

#### Source-level audit (see `src/main.rs`)
- **Empty `authorization_list`** — universally rejected:
  - geth: `core/state_transition.go:392` → `ErrEmptyAuthList`.
  - besu: `SetCodeTransactionDecoder` enforces ≥1 entry at decode; validator also checks.
  - reth/revm: `crates/transaction-pool/src/validate/eth.rs:545` (`authorization_list().is_none_or(|l| l.is_empty())`) + `revm InvalidTransaction::EmptyAuthorizationList`.
  - ethrex: `crates/vm/levm/src/hooks/default_hook.rs:555` → `TxValidationError::Type4TxAuthorizationListIsEmpty`.
  - nethermind: `TxValidator.IsWellFormed` fails (test `IsWellFormed_EmptyAuthorizationList_ReturnsFalse`).
  - Empirical: `empty_authlist_type4.json` run through geth `evm statetest` — pass (expected exception `TR_EmptyAuthorizationList`).
- **Type-4 tx with `to = None` (CREATE)** — universally rejected at the decoder layer:
  - geth `SetCodeTx.To` is value-typed `common.Address` (not `*common.Address`); RLP decode into a fixed 20-byte slot fails on empty bytes (`tx_setcode.go:57`).
  - ethrex `EIP7702Transaction.to: Address` (H160); same structural constraint. Belt-and-suspenders `validate_type_4_tx` has an `is_create` guard at `default_hook.rs:549`.
  - reth/revm alloy `TxEip7702.to: Address` (non-Optional `TxKind`). RLP-level rejection before validator runs.
  - besu/nethermind decoders require a 20-byte `to` field.
- **Outer `tx.chain_id` mismatch** — standard 1559-family validation, pre-dates 7702, identical across clients. Not 7702-specific.

The hypothesis "one client decodes-then-executes empty-list type-4 tx as a type-2 tx" is falsified on all 5 clients.

## Files

- `empty_authlist_type4.json` — EF state test fixture for empty-authorization-list type-4 tx
- `src/main.rs` — source-level audit harness
- `Cargo.toml` / `Cargo.lock` — Rust harness manifest

## Erigon re-audit note

**#45c Type-4 validation (chain-ID/empty-list)** — erigon's type-4 RLP decoder in `execution/types/set_code_tx.go` enforces non-empty auth list and fixed 20-byte `to`. Matches all other clients.
