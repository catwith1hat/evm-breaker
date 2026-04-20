use revm_bytecode::Bytecode;
use revm_primitives::Bytes;

const DELEGATION_PREFIX: [u8; 3] = [0xef, 0x01, 0x00];
const DELEGATION_LEN: usize = 23;

fn exact_delegation_predicate(code: &[u8]) -> bool {
    code.len() == DELEGATION_LEN && code.starts_with(&DELEGATION_PREFIX)
}

fn describe_case(name: &str, code: Vec<u8>) {
    let hex_code = hex::encode(&code);
    let exact = exact_delegation_predicate(&code);
    let checked = Bytecode::new_raw_checked(Bytes::from(code.clone()));

    println!("{name}");
    println!("  code: 0x{hex_code}");
    println!("  exact 23-byte delegation predicate: {exact}");
    match checked {
        Ok(bytecode) => {
            println!(
                "  revm new_raw_checked: OK ({})",
                if bytecode.is_eip7702() {
                    "classified as EIP-7702"
                } else {
                    "classified as legacy"
                }
            );
        }
        Err(err) => {
            println!("  revm new_raw_checked: ERR ({err})");
        }
    }

    let raw_result = std::panic::catch_unwind(|| Bytecode::new_raw(Bytes::from(code)));
    match raw_result {
        Ok(bytecode) => {
            println!(
                "  revm new_raw:         OK ({})",
                if bytecode.is_eip7702() {
                    "classified as EIP-7702"
                } else {
                    "classified as legacy"
                }
            );
        }
        Err(_) => {
            println!("  revm new_raw:         PANIC");
        }
    }
    println!();
}

fn main() {
    println!("EIP-7702 malformed 0xef01 prefix checker\n");

    let valid = [DELEGATION_PREFIX.as_slice(), &[0x11; 20]].concat();
    let wrong_version = [[0xef, 0x01, 0x01].as_slice(), &[0x22; 20]].concat();
    let short_prefix = [[0xef, 0x01, 0x00].as_slice(), &[0x33; 19]].concat();
    let long_prefix = [[0xef, 0x01, 0x00].as_slice(), &[0x44; 21]].concat();
    let arbitrary_ef01 = [[0xef, 0x01, 0x7f, 0x60, 0x00, 0x56].as_slice()].concat();

    describe_case("valid delegation", valid);
    describe_case("wrong version but 23 bytes", wrong_version);
    describe_case("right prefix, short length", short_prefix);
    describe_case("right prefix, long length", long_prefix);
    describe_case("arbitrary ef01-prefixed legacy-looking bytes", arbitrary_ef01);
}
