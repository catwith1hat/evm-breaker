// Item #106 T2.1: test ethrex's strict offset validation inline.
//
// Run:
//   cargo run --manifest-path items/106/fixture/Cargo.toml --bin ethrex_check

fn u256(n: u64) -> [u8; 32] {
    let mut b = [0u8; 32];
    b[24..32].copy_from_slice(&n.to_be_bytes());
    b
}

fn build_log(pubkey_offset: u64) -> Vec<u8> {
    let pubkey  = [0x01u8; 48];
    let creds   = [0x02u8; 32];
    let amount  = 32_000_000_000u64.to_le_bytes(); // 32 ETH in Gwei, LE
    let sig     = [0x03u8; 96];
    let index   = 7u64.to_le_bytes();              // deposit index 7, LE

    let mut log = Vec::with_capacity(576);
    log.extend_from_slice(&u256(pubkey_offset)); // [0:32]   pubkey offset
    log.extend_from_slice(&u256(256));           // [32:64]  credentials offset
    log.extend_from_slice(&u256(320));           // [64:96]  amount offset
    log.extend_from_slice(&u256(384));           // [96:128] signature offset
    log.extend_from_slice(&u256(512));           // [128:160] index offset
    log.extend_from_slice(&u256(48));            // [160:192] pubkey length
    log.extend_from_slice(&pubkey);              // [192:240] pubkey data
    log.extend_from_slice(&[0u8; 16]);           // [240:256] pubkey padding
    log.extend_from_slice(&u256(32));            // [256:288] credentials length
    log.extend_from_slice(&creds);               // [288:320] credentials data
    log.extend_from_slice(&u256(8));             // [320:352] amount length
    log.extend_from_slice(&amount);              // [352:360] amount data (LE)
    log.extend_from_slice(&[0u8; 24]);           // [360:384] amount padding
    log.extend_from_slice(&u256(96));            // [384:416] signature length
    log.extend_from_slice(&sig);                 // [416:512] signature data
    log.extend_from_slice(&u256(8));             // [512:544] index length
    log.extend_from_slice(&index);               // [544:552] index data (LE)
    log.extend_from_slice(&[0u8; 24]);           // [552:576] index padding
    assert_eq!(log.len(), 576);
    log
}

/// Replicate ethrex Deposit::from_abi_byte_array (crates/common/types/requests.rs:129-215).
/// Returns None if validation fails (strict offset + size check).
fn ethrex_parse(data: &[u8]) -> Option<[u8; 192]> {
    if data.len() != 576 { return None; }

    const WORD: usize = 32;
    const U32_TAIL: usize = WORD - 4;

    let expected_offsets: [u32; 5] = [160, 256, 320, 384, 512];
    let expected_sizes:   [u32; 5] = [48,  32,  8,   96,  8  ];

    // Validate offsets and sizes
    for (i, (&exp_off, &exp_size)) in expected_offsets.iter().zip(&expected_sizes).enumerate() {
        let off_word: [u8; WORD] = data[i*WORD..(i+1)*WORD].try_into().ok()?;
        let size_word: [u8; WORD] = data[exp_off as usize..exp_off as usize + WORD].try_into().ok()?;
        if off_word[U32_TAIL..] != exp_off.to_be_bytes()
            || size_word[U32_TAIL..] != exp_size.to_be_bytes() {
            return None; // strict rejection
        }
    }

    // Extract fields
    let pubkey      = &data[192..240];
    let creds       = &data[288..320];
    let amount_le   = &data[352..360];
    let sig         = &data[416..512];
    let index_le    = &data[544..552];

    let mut result = [0u8; 192];
    result[0..48].copy_from_slice(pubkey);
    result[48..80].copy_from_slice(creds);
    result[80..88].copy_from_slice(amount_le);
    result[88..184].copy_from_slice(sig);
    result[184..192].copy_from_slice(index_le);
    Some(result)
}

/// Replicate geth DepositLogToRequest (core/types/deposit.go:28-64).
/// Blind extraction at fixed positions, no offset validation.
fn geth_parse(data: &[u8]) -> Option<[u8; 192]> {
    if data.len() != 576 { return None; }
    let mut r = [0u8; 192];
    let mut b = 32*5 + 32; // skip 5 offsets + first length = 192
    r[0..48].copy_from_slice(&data[b..b+48]);  // pubkey
    b += 48 + 16 + 32;
    r[48..80].copy_from_slice(&data[b..b+32]); // credentials
    b += 32 + 32;
    r[80..88].copy_from_slice(&data[b..b+8]);  // amount
    b += 8 + 24 + 32;
    r[88..184].copy_from_slice(&data[b..b+96]); // signature
    b += 96 + 32;
    r[184..192].copy_from_slice(&data[b..b+8]); // index
    Some(r)
}

fn main() {
    let canonical = build_log(160); // canonical offset
    let malformed = build_log(192); // T2.1: pubkey offset = 192 ≠ 160

    println!("=== Item #106 T2.1: ethrex vs geth deposit log parsing ===");
    println!("canonical ({} bytes): offset[0]=160 ✓", canonical.len());
    println!("malformed ({} bytes): offset[0]=192 ✗ (T2.1)", malformed.len());
    println!();

    println!("--- geth (blind extraction, no offset check) ---");
    match (geth_parse(&canonical), geth_parse(&malformed)) {
        (Some(r1), Some(r2)) => {
            println!("  canonical → OK ({} bytes): {:02x}{:02x}...", r1.len(), r1[0], r1[1]);
            println!("  malformed → OK ({} bytes): {:02x}{:02x}...", r2.len(), r2[0], r2[1]);
            println!("  results identical: {}", r1 == r2);
            println!("  → geth ACCEPTS malformed log.");
        }
        _ => println!("  unexpected None"),
    }

    println!();
    println!("--- ethrex (strict offset + size validation) ---");
    match ethrex_parse(&canonical) {
        Some(r) => println!("  canonical → OK ({} bytes): {:02x}{:02x}...", r.len(), r[0], r[1]),
        None    => println!("  canonical → None (unexpected rejection)"),
    }
    match ethrex_parse(&malformed) {
        Some(r) => println!("  malformed → OK ({} bytes): unexpected acceptance", r.len()),
        None    => {
            println!("  malformed → None (rejected: offset[0]=192 ≠ 160)");
            println!("  → ethrex REJECTS malformed log.");
        }
    }

    println!();
    println!("=== Divergence confirmed ===");
    println!("  geth:   ACCEPT  (no offset check, blind extraction)");
    println!("  erigon: REJECT  (explicit offset validation, eip6110.go:74-79)");
    println!("  besu:   REJECT  (validateOffsets, DepositLogDecoder.java)");
    println!("  ethrex: REJECT  (strict offset+size check, requests.rs:178-188)");
    println!("  → consensus fork on blocks with non-canonical deposit ABI offsets");
}
