// Item #99: full EVM-level reproduction of the codeHash=0 EIP-161 divergence.
//
// Run:
//   cargo run --manifest-path items/099/fixture/Cargo.toml --bin evm_run
//
// Key complication: `InMemoryDB::insert_account_info` normalises code_hash=0
// to KECCAK_EMPTY at line 130-132 of revm/crates/database/src/in_memory_db.rs.
// That masks the divergence. We use a custom wrapper DB that skips that
// normalisation so the raw code_hash=0 is preserved through EVM execution.

use std::{collections::HashMap, convert::Infallible};
use revm::{
    context::{BlockEnv, Context, TxEnv},
    database::InMemoryDB,
    database_interface::Database,
    primitives::{address, hardfork::SpecId, Address, Bytes, StorageKey, TxKind, B256, U256},
    ExecuteEvm, MainBuilder, MainContext,
};
use revm_primitives::KECCAK_EMPTY;
use revm_state::{AccountInfo, Bytecode};

const SENDER:   Address = address!("a94f5374fce5edbc8e2a8697c15331677e6ebf0b");
const CALLER:   Address = address!("1000000000000000000000000000000000001000");
const TARGET:   Address = address!("b94f5374fce5edbc8e2a8697c15331677e6ebf0b");
const COINBASE: Address = address!("2adc25665018aa1fe0e6bc666dac8fc2697ff9ba");

fn caller_code() -> Bytes {
    let mut code = vec![
        0x60, 0x00, 0x60, 0x00, 0x60, 0x00, 0x60, 0x00, // retLen retOff argsLen argsOff
        0x60, 0x00, // value=0
        0x73,       // PUSH20
    ];
    code.extend_from_slice(TARGET.as_slice());
    code.extend_from_slice(&[0x62, 0x0F, 0xFF, 0xFF, 0xF1, 0x00]); // gas CALL STOP
    Bytes::from(code)
}

// ---------------------------------------------------------------------------
// Custom DB: wraps InMemoryDB but allows raw code_hash values (no 0→KECCAK_EMPTY
// normalisation). We store the anomalous account directly in the accounts map.
// ---------------------------------------------------------------------------

struct RawCodeHashDB {
    inner: InMemoryDB,
    overrides: HashMap<Address, AccountInfo>,
}

impl RawCodeHashDB {
    fn new() -> Self {
        Self { inner: InMemoryDB::default(), overrides: HashMap::new() }
    }

    fn insert_raw(&mut self, addr: Address, info: AccountInfo) {
        self.overrides.insert(addr, info);
    }

    fn insert_normal(&mut self, addr: Address, info: AccountInfo) {
        self.inner.insert_account_info(addr, info);
    }
}

impl Database for RawCodeHashDB {
    type Error = Infallible;

    fn basic(&mut self, addr: Address) -> Result<Option<AccountInfo>, Self::Error> {
        if let Some(info) = self.overrides.get(&addr) {
            return Ok(Some(info.clone()));
        }
        self.inner.basic(addr)
    }

    fn code_by_hash(&mut self, hash: B256) -> Result<Bytecode, Self::Error> {
        self.inner.code_by_hash(hash)
    }

    fn storage(&mut self, addr: Address, key: StorageKey) -> Result<U256, Self::Error> {
        self.inner.storage(addr, key)
    }

    fn block_hash(&mut self, number: u64) -> Result<B256, Self::Error> {
        self.inner.block_hash(number)
    }
}

fn main() {
    let mut db = RawCodeHashDB::new();

    // SENDER via normal path (code_hash normalisation is fine for KECCAK_EMPTY)
    db.insert_normal(SENDER, AccountInfo {
        balance: U256::from(1_000_000_000_000_000_000u64),
        nonce: 0,
        code_hash: KECCAK_EMPTY,
        code: None,
        account_id: None,
    });

    // CALLER: store code separately so code_by_hash works
    let code = caller_code();
    let caller_hash = revm_primitives::keccak256(&code);
    db.insert_normal(CALLER, AccountInfo {
        balance: U256::ZERO,
        nonce: 1,
        code_hash: caller_hash,
        code: Some(Bytecode::new_raw(code)),
        account_id: None,
    });

    // TARGET: code_hash = 0x000...000 — stored RAW, bypassing normalisation
    db.insert_raw(TARGET, AccountInfo {
        balance: U256::ZERO,
        nonce: 0,
        code_hash: B256::ZERO,   // ← the item99 anomaly, preserved
        code: None,
        account_id: None,
    });

    // Verify the anomaly is preserved before execution
    let before = db.overrides.get(&TARGET).unwrap();
    println!("=== Pre-execution TARGET ===");
    println!("  code_hash: 0x{}", before.code_hash);
    println!("  is_empty:  {}", before.is_empty());
    println!("  (KECCAK_EMPTY: 0x{KECCAK_EMPTY})");

    // Build EVM
    let block = BlockEnv {
        number: U256::from(1u64),
        beneficiary: COINBASE,
        timestamp: U256::from(1u64),
        gas_limit: 3_000_000u64,
        difficulty: U256::from(0x20000u64),
        ..Default::default()
    };
    let tx = TxEnv {
        caller: SENDER,
        gas_limit: 100_000,
        gas_price: 1u128,
        kind: TxKind::Call(CALLER),
        value: U256::ZERO,
        data: Bytes::new(),
        nonce: 0,
        chain_id: Some(1),
        ..Default::default()
    };

    let ctx = Context::mainnet()
        .with_block(block)
        .with_tx(tx)
        .with_db(db)
        .modify_cfg_chained(|cfg| cfg.spec = SpecId::SPURIOUS_DRAGON);

    let mut evm = ctx.build_mainnet();
    let tx_clone = evm.ctx.tx.clone();
    let result = evm.transact(tx_clone).expect("transact failed");

    println!("\n=== Transaction result ===");
    println!("  success:  {}", result.result.is_success());
    println!("  gas_used: {}", result.result.gas_used());

    println!("\n=== TARGET in post-state (state diff) ===");
    match result.state.get(&TARGET) {
        None => println!("  TARGET: not in state diff"),
        Some(acc) => {
            println!("  code_hash: 0x{}", acc.info.code_hash);
            println!("  balance:   {}", acc.info.balance);
            println!("  nonce:     {}", acc.info.nonce);
            println!("  is_empty (revm predicate): {}", acc.info.is_empty());
            println!("  selfdestructed:            {}", acc.is_selfdestructed());
        }
    }

    println!("\n=== Divergence summary ===");
    match result.state.get(&TARGET) {
        None => println!("  TARGET not touched"),
        Some(acc) => {
            if acc.info.is_empty() {
                println!("  revm: is_empty=TRUE  → EIP-161 deletes TARGET from state");
                println!("  geth: empty  =FALSE  → EIP-161 retains TARGET in state");
                println!("  → post-state roots diverge (3-vs-3 split).");
            } else {
                println!("  is_empty=false (unexpected)");
            }
        }
    }
}
