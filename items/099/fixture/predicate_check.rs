// Item #99: reproduce the codeHash=0 empty-predicate divergence in revm.
//
// Run from the revm workspace root:
//   cargo run --manifest-path ../../items/099/fixture/Cargo.toml
//
// Expected output:
//   revm AccountInfo::is_empty() with code_hash=0x000...000 : true   ← EMPTY
//   revm AccountInfo::is_empty() with code_hash=keccak("")  : true   ← EMPTY (canonical)
//   revm AccountInfo::is_empty() with code_hash=0xdeadbeef  : false  ← control (non-empty)
//
// geth (core/state/state_object.go:empty()) returns FALSE for code_hash=0.
// This 3-vs-3 split (revm/erigon/besu vs geth/nethermind/ethrex) is the finding.

use revm_state::AccountInfo;
use revm_primitives::{B256, U256, KECCAK_EMPTY};

fn main() {
    // Case 1: codeHash = 0x000...000 (the anomaly — cannot arise from normal execution)
    let zero_hash = AccountInfo {
        balance:   U256::ZERO,
        nonce:     0,
        code_hash: B256::ZERO,
        code:      None,
        account_id: None,
    };

    // Case 2: codeHash = keccak("") (canonical empty-code hash)
    let keccak_empty = AccountInfo {
        balance:   U256::ZERO,
        nonce:     0,
        code_hash: KECCAK_EMPTY,
        code:      None,
        account_id: None,
    };

    // Case 3: non-zero code_hash (control — should NOT be empty)
    let nonzero = AccountInfo {
        balance:   U256::ZERO,
        nonce:     0,
        code_hash: B256::from([0xde; 32]),
        code:      None,
        account_id: None,
    };

    println!("revm AccountInfo::is_empty():");
    println!("  code_hash=0x{:064x} → {}", B256::ZERO, zero_hash.is_empty());
    println!("  code_hash=0x{}  → {}", KECCAK_EMPTY, keccak_empty.is_empty());
    println!("  code_hash=0x{:064x} → {}", B256::from([0xde; 32]), nonzero.is_empty());

    println!();
    println!("Divergence: geth `stateObject.empty()` returns FALSE for code_hash=0x000...000");
    println!("because it uses bytes.Equal(codeHash, EmptyCodeHash.Bytes()) — strict keccak match.");
    println!("revm uses `is_empty_code_hash() || code_hash.is_zero()` — accepts zero.");

    assert!(zero_hash.is_empty(), "revm: codeHash=0 MUST be empty per item99");
    println!("\nAssertion passed: revm treats codeHash=0 as empty.");
}
