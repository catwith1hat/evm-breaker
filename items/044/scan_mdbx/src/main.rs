use reth_libmdbx::{Environment, Geometry};
use std::env;
use std::path::Path;

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let args: Vec<String> = env::args().collect();
    if args.len() < 2 {
        eprintln!("Usage: scan_mdbx <path_to_reth_db_folder>");
        std::process::exit(1);
    }

    let db_path = Path::new(&args[1]);
    
    let env = Environment::builder()
        .set_max_dbs(128)
        .set_geometry(Geometry {
            size: Some(0..1_000_000_000_000), // Up to 1TB
            ..Default::default()
        })
        .open(db_path)?;

    let tx = env.begin_ro_txn()?;
    let db = tx.open_db(Some("Bytecodes"))?;
    
    let mut cursor = tx.cursor(db.dbi())?;
    let mut count = 0;
    let mut found = 0;

    println!("Scanning Bytecodes table in {:?}...", db_path);

    for result in cursor.iter::<Vec<u8>, Vec<u8>>() {
        let (key, value) = result?;
        count += 1;

        if value.starts_with(&[0xef, 0x01]) {
            // Valid EIP-7702: length 23 AND version 0x00 (3rd byte)
            let is_valid_7702 = value.len() == 23 && value.get(2) == Some(&0x00);

            if !is_valid_7702 {
                found += 1;
                println!("\n[!] Found Candidate for Divergence!");
                println!("Code Hash: 0x{}", hex::encode(&key));
                println!("Bytecode:  0x{}", hex::encode(&value));
                println!("Length:    {}", value.len());
            }
        }
    }

    println!("\nScan complete. Checked {} bytecodes. Found {} candidates.", count, found);

    Ok(())
}
