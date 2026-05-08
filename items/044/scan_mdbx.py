#!/usr/bin/env nix-shell
#!nix-shell -p python3 python3Packages.py-mdbx -i python3

import mdbx
import sys

def scan_bytecodes(db_path):
    """
    Scans a Reth MDBX database for malformed 0xef01 bytecode prefixes.
    Reth/revm reserves this prefix family, while other clients treat 
    it as legacy bytecode if it is not exactly 23 bytes long with 
    a 0x00 version byte.
    """
    # Reth uses multiple sub-databases in one MDBX environment
    env = mdbx.Env(db_path, readonly=True, max_dbs=128)
    with env.begin() as txn:
        # Table name in Reth is typically 'Bytecodes'
        try:
            db = txn.open_db(b"Bytecodes")
        except mdbx.Error:
            print("Error: Could not find 'Bytecodes' table. Ensure path points to Reth db folder.")
            return

        cursor = txn.cursor(db)
        
        print(f"Scanning {db_path}...")
        count = 0
        found = 0
        for key, value in cursor:
            count += 1
            # value is the raw bytecode
            if value.startswith(b'\xef\x01'):
                # Valid EIP-7702: length 23 AND version 0x00 (3rd byte)
                is_valid_7702 = len(value) == 23 and value[2] == 0
                
                if not is_valid_7702:
                    found += 1
                    print(f"\n[!] Found Candidate for Divergence!")
                    print(f"Code Hash: 0x{key.hex()}")
                    print(f"Bytecode:  0x{value.hex()}")
                    print(f"Length:    {len(value)}")
        
        print(f"\nScan complete. Checked {count} bytecodes. Found {found} candidates.")

if __name__ == "__main__":
    # Path should point to the folder containing mdbx.dat
    if len(sys.argv) < 2:
        print("Usage: python scan_mdbx.py <path_to_reth_db_folder>")
        print("Example: python scan_mdbx.py ~/.local/share/reth/mainnet/db")
        sys.exit(1)
    
    try:
        scan_bytecodes(sys.argv[1])
    except Exception as e:
        print(f"An error occurred: {e}")
