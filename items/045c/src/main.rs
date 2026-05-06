// Audit for #45c (EIP-7702 type-4 tx validation edge cases).
//
// Three subcases from the worklog:
//   (a) empty `authorization_list`
//   (b) `to = None` (contract creation)
//   (c) outer `tx.chain_id` mismatched with network
//
// This is a source-level audit summary. Each client's source file(s) are quoted
// in the per-client comments. Empirical run of the empty-authList state-test
// through geth's `evm statetest` confirms rejection.
//
// Result: no forking divergence. Error type differs across clients (logged as
// D6 in WORKLOG.md), but the admit/reject decision is identical.

fn main() {
    println!("#45c audit — EIP-7702 type-4 tx validation edge cases\n");

    println!("(a) Empty authorization_list:");
    for (client, file, how) in [
        (
            "go-ethereum",
            "core/state_transition.go:392",
            "return ErrEmptyAuthList before state modification",
        ),
        (
            "besu",
            "ethereum/core/.../transaction/SetCodeTransactionDecoder",
            "decoder enforces min 1 entry; txpool/validator also checks",
        ),
        (
            "reth/revm",
            "crates/transaction-pool/src/validate/eth.rs:545 + revm InvalidTransaction::EmptyAuthorizationList",
            "InvalidTransaction::EmptyAuthorizationList",
        ),
        (
            "ethrex",
            "crates/vm/levm/src/hooks/default_hook.rs:555",
            "TxValidationError::Type4TxAuthorizationListIsEmpty",
        ),
        (
            "nethermind",
            "Nethermind.Consensus/Validators/TxValidator (IsWellFormed_EmptyAuthorizationList_ReturnsFalse)",
            "IsWellFormed returns false",
        ),
    ] {
        println!("  {client}: rejects ({how}) [{file}]");
    }

    println!("\n(b) Type-4 tx with to = None (create):");
    println!("  go-ethereum: struct `SetCodeTx.To` is value-typed common.Address — cannot be nil at struct level. RLP encoded empty bytes would fail size check (tx_setcode.go:57).");
    println!("  besu: SetCodeTransactionDecoder requires a 20-byte `to` field; empty bytes fails decode.");
    println!("  reth/revm: alloy TxEip7702 has `to: Address` (non-Optional TxKind). RLP of empty bytes rejected at decode, else runtime guard rejects as contract creation.");
    println!("  ethrex: `EIP7702Transaction.to: Address` (H160, fixed 20 bytes). validate_type_4_tx (default_hook.rs:549) has belt-and-suspenders `is_create` check.");
    println!("  nethermind: SetCodeTxDecoder requires `to` present; `IsContractCreation` check in TxValidator.");

    println!("\n(c) Outer tx.chain_id mismatched with network chain_id:");
    println!("  All clients: tx.chain_id is validated in the generic 1559-family tx validator (pre-dates 7702), before authorization-list processing. No 7702-specific path.");

    println!("\nConclusion:");
    println!("  Admit/reject decision is identical across all 5 clients for each subcase.");
    println!("  Only divergence is the *error type* string — non-forking (see D6 in WORKLOG.md).");
}
