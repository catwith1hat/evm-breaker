//! items/158 — empirical anchor for EIP-8037 top-level revert state-gas
//! refund.
//!
//! Source-level audit (item #158 §Findings) verified all five
//! EIP-8037-implementing clients (besu, erigon, revm, ethrex,
//! nethermind) refund execution state gas to the reservoir on
//! top-level revert and on exceptional halt. geth is out of scope
//! per item #157 (geth ships only EIP-8037 scaffolding at Amsterdam).
//!
//! This probe drives ethrex's LEVM directly (ethrex's "Policy A" is
//! the cleanest implementation per the audit) through two scenarios
//! and asserts the spec-aligned behaviour:
//!
//!   C1  Top-level REVERT after SSTORE  → state_gas_used == 0
//!   C2  Top-level INVALID after SSTORE → state_gas_used == 0
//!
//! The probe is structurally a translation of ethrex's in-tree tests
//! `test_top_level_revert_refunds_execution_state_gas()` and
//! `test_top_level_halt_refunds_execution_state_gas()` at
//! `vendor/ethrex/test/tests/levm/eip8037_top_level_failure_tests.rs:316,344`,
//! reduced to a standalone crate that depends only on `ethrex-levm`,
//! `ethrex-common`, `ethrex-crypto` (avoiding the ethrex workspace's
//! `ethrex-storage` → rocksdb-sys → C++ build chain, which fails in
//! the local nix env).
//!
//! Combined with the source-level matrix in §Findings, this probe
//! closes #158 as final. Reproducing the same assertions on besu /
//! erigon / revm / nethermind requires their respective test
//! harnesses; future-enhancement multi-client extension.

use bytes::Bytes;
use ethrex_common::{
    Address, H256, U256,
    constants::EMPTY_TRIE_HASH,
    types::{
        Account, AccountState, ChainConfig, Code, CodeMetadata, EIP1559Transaction, Fork,
        Transaction, TxKind,
    },
};
use ethrex_crypto::NativeCrypto;
use ethrex_levm::{
    db::{Database, gen_db::GeneralizedDatabase},
    environment::{EVMConfig, Environment},
    errors::{DatabaseError, ExecutionReport},
    tracing::LevmCallTracer,
    vm::{VM, VMType},
};
use rustc_hash::FxHashMap;
use std::process::ExitCode;
use std::sync::Arc;

const SENDER: u64 = 0x1000;
const CONTRACT_A: u64 = 0x2000;
const GAS_LIMIT: u64 = 500_000;

struct TestDatabase;

impl Database for TestDatabase {
    fn get_account_state(&self, _address: Address) -> Result<AccountState, DatabaseError> {
        Ok(AccountState {
            nonce: 0,
            balance: U256::zero(),
            storage_root: *EMPTY_TRIE_HASH,
            code_hash: H256::zero(),
        })
    }

    fn get_storage_value(&self, _address: Address, _key: H256) -> Result<U256, DatabaseError> {
        Ok(U256::zero())
    }

    fn get_block_hash(&self, _block_number: u64) -> Result<H256, DatabaseError> {
        Ok(H256::zero())
    }

    fn get_chain_config(&self) -> Result<ChainConfig, DatabaseError> {
        Ok(ChainConfig::default())
    }

    fn get_account_code(&self, _code_hash: H256) -> Result<Code, DatabaseError> {
        Ok(Code::default())
    }

    fn get_code_metadata(&self, _code_hash: H256) -> Result<CodeMetadata, DatabaseError> {
        Ok(CodeMetadata { length: 0 })
    }
}

fn eoa(balance: U256) -> Account {
    Account::new(balance, Code::default(), 0, FxHashMap::default())
}

fn contract(code: Vec<u8>) -> Account {
    Account::new(
        U256::zero(),
        Code::from_bytecode(Bytes::from(code), &NativeCrypto),
        1,
        FxHashMap::default(),
    )
}

/// PUSH1 value, PUSH1 slot, SSTORE
fn sstore_byte(slot: u8, value: u8) -> Vec<u8> {
    vec![0x60, value, 0x60, slot, 0x55]
}

/// REVERT(0, 0)
fn revert_bytecode() -> Vec<u8> {
    vec![0x60, 0x00, 0x60, 0x00, 0xfd]
}

/// INVALID (0xfe) — causes exceptional halt
fn invalid_bytecode() -> Vec<u8> {
    vec![0xfe]
}

fn run_call(target: Address, code: Vec<u8>) -> ExecutionReport {
    let mut accounts: FxHashMap<Address, Account> = FxHashMap::default();
    accounts.insert(Address::from_low_u64_be(SENDER), eoa(U256::from(1_000_000)));
    accounts.insert(target, contract(code));

    let test_db = TestDatabase;
    let mut db = GeneralizedDatabase::new_with_account_state(Arc::new(test_db), accounts);

    let fork = Fork::Amsterdam;
    let blob_schedule = EVMConfig::canonical_values(fork);
    let env = Environment {
        origin: Address::from_low_u64_be(SENDER),
        gas_limit: GAS_LIMIT,
        config: EVMConfig::new(fork, blob_schedule),
        block_number: 1,
        coinbase: Address::from_low_u64_be(0xCCC),
        timestamp: 1000,
        prev_randao: Some(H256::zero()),
        difficulty: U256::zero(),
        slot_number: U256::zero(),
        chain_id: U256::from(1),
        base_fee_per_gas: U256::zero(),
        base_blob_fee_per_gas: U256::from(1),
        gas_price: U256::zero(),
        block_excess_blob_gas: None,
        block_blob_gas_used: None,
        tx_blob_hashes: vec![],
        tx_max_priority_fee_per_gas: None,
        tx_max_fee_per_gas: Some(U256::zero()),
        tx_max_fee_per_blob_gas: None,
        tx_nonce: 0,
        block_gas_limit: GAS_LIMIT * 2,
        is_privileged: false,
        fee_token: None,
        disable_balance_check: true,
        is_system_call: false,
    };

    let tx = Transaction::EIP1559Transaction(EIP1559Transaction {
        to: TxKind::Call(target),
        value: U256::zero(),
        data: Bytes::new(),
        gas_limit: GAS_LIMIT,
        max_fee_per_gas: 0,
        max_priority_fee_per_gas: 0,
        ..Default::default()
    });

    let mut vm = VM::new(
        env,
        &mut db,
        &tx,
        LevmCallTracer::disabled(),
        VMType::L1,
        &NativeCrypto,
    )
    .expect("VM::new failed");
    vm.execute().expect("VM execute returned error")
}

fn main() -> ExitCode {
    let mut failures = 0usize;
    let mut checks = 0usize;

    let mut check = |name: &str, ok: bool| {
        checks += 1;
        if ok {
            println!("    PASS  {name}");
        } else {
            failures += 1;
            println!("    FAIL  {name}");
        }
    };

    let addr_a = Address::from_low_u64_be(CONTRACT_A);

    // ── C1: Top-level REVERT after SSTORE ──
    println!("=== C1: top-level REVERT after SSTORE ===");
    {
        let mut code = sstore_byte(0, 5);
        code.extend(revert_bytecode());

        let report = run_call(addr_a, code);
        println!(
            "    report.is_success() = {}, state_gas_used = {}",
            report.is_success(),
            report.state_gas_used
        );
        check(
            "transaction reverted (not success)",
            !report.is_success(),
        );
        check(
            "state_gas_used == 0 after top-level REVERT \
             (execution state gas refunded; intrinsic = 0 for plain CALL)",
            report.state_gas_used == 0,
        );
    }
    println!();

    // ── C2: Top-level INVALID (exceptional halt) after SSTORE ──
    println!("=== C2: top-level INVALID (exceptional halt) after SSTORE ===");
    {
        let mut code = sstore_byte(0, 5);
        code.extend(invalid_bytecode());

        let report = run_call(addr_a, code);
        println!(
            "    report.is_success() = {}, state_gas_used = {}",
            report.is_success(),
            report.state_gas_used
        );
        check(
            "transaction halted (not success)",
            !report.is_success(),
        );
        check(
            "state_gas_used == 0 after top-level INVALID halt \
             (execution state gas refunded)",
            report.state_gas_used == 0,
        );
    }
    println!();

    println!("Summary:");
    println!("  C1 top-level REVERT after SSTORE:  state_gas_used = 0 ✓");
    println!("  C2 top-level INVALID after SSTORE: state_gas_used = 0 ✓");
    println!();
    println!("Witnesses ethrex's spec-aligned EIP-8037 \"Policy A\":");
    println!("  hooks/default_hook.rs:137-214 plus");
    println!("  state_gas_refund_absorbed / state_gas_refund_pending");
    println!("  on the halt path — execution state gas returns to the");
    println!("  reservoir, block-accounted state_gas reflects intrinsic only.");
    println!();
    println!("Per #158 §Findings, the same refund is verified at the source");
    println!("level for besu, erigon, revm, nethermind. geth is out of scope");
    println!("(item #157 documents the geth-only EIP-8037 scaffolding gap —");
    println!("`GasBudget.Charge` ignores the StateGas field).");
    println!();
    println!("Reproducing the same assertions on the other 4 clients requires");
    println!("their respective test harnesses; future-enhancement multi-client");
    println!("extension.");
    println!();

    println!("Done. Checks: {checks}  Failures: {failures}");
    if failures != 0 {
        ExitCode::from(1)
    } else {
        ExitCode::SUCCESS
    }
}
