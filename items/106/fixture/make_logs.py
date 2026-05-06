#!/usr/bin/env python3
"""
Construct canonical and malformed EIP-6110 deposit log data (576 bytes each).

Canonical ABI layout:
  [0:160]   5 × 32-byte offset words: {160, 256, 320, 384, 512}
  [160:192] pubkey length = 48
  [192:256] pubkey (48 bytes) + 16 bytes padding
  [256:288] credentials length = 32
  [288:320] credentials (32 bytes)
  [320:352] amount length = 8
  [352:384] amount (8 bytes LE) + 24 bytes padding
  [384:416] signature length = 96
  [416:512] signature (96 bytes)
  [512:544] index length = 8
  [544:576] index (8 bytes LE) + 24 bytes padding

T2.1 malformed: only bytes 0–31 changed (pubkey_offset = 192 instead of 160).
Everything else identical → data is at canonical positions, offsets are wrong.
"""

def u256(n: int) -> bytes:
    return n.to_bytes(32, 'big')

def build_log(pubkey_offset_override: int | None = None) -> bytes:
    PUBKEY       = bytes([0x01] * 48)
    CREDENTIALS  = bytes([0x02] * 32)
    AMOUNT_LE    = (32_000_000_000).to_bytes(8, 'little')  # 32 ETH in Gwei, LE
    SIGNATURE    = bytes([0x03] * 96)
    INDEX_LE     = (7).to_bytes(8, 'little')              # deposit index 7, LE

    pubkey_off   = pubkey_offset_override if pubkey_offset_override is not None else 160
    creds_off    = 256
    amount_off   = 320
    sig_off      = 384
    index_off    = 512

    log = (
        u256(pubkey_off)   +   # [0:32]   pubkey offset
        u256(creds_off)    +   # [32:64]  credentials offset
        u256(amount_off)   +   # [64:96]  amount offset
        u256(sig_off)      +   # [96:128] signature offset
        u256(index_off)    +   # [128:160] index offset
        u256(48)           +   # [160:192] pubkey length
        PUBKEY             +   # [192:240] pubkey data
        bytes(16)          +   # [240:256] pubkey padding
        u256(32)           +   # [256:288] credentials length
        CREDENTIALS        +   # [288:320] credentials data
        u256(8)            +   # [320:352] amount length
        AMOUNT_LE          +   # [352:360] amount data (LE)
        bytes(24)          +   # [360:384] amount padding
        u256(96)           +   # [384:416] signature length
        SIGNATURE          +   # [416:512] signature data
        u256(8)            +   # [512:544] index length
        INDEX_LE           +   # [544:552] index data (LE)
        bytes(24)              # [552:576] index padding
    )
    assert len(log) == 576, f"log length {len(log)}"
    return log

if __name__ == '__main__':
    import sys

    canonical = build_log()
    malformed = build_log(pubkey_offset_override=192)  # T2.1: offset 192 ≠ 160

    print("canonical (hex):", canonical.hex())
    print()
    print("malformed (hex):", malformed.hex())
    print()
    print("Difference (bytes 0-31 only):")
    print(f"  canonical offset[0] = {int.from_bytes(canonical[0:32],'big')}")
    print(f"  malformed offset[0] = {int.from_bytes(malformed[0:32],'big')}")
    print()
    print("Expected deposit_request_data (192 bytes):")
    PUBKEY      = bytes([0x01] * 48)
    CREDENTIALS = bytes([0x02] * 32)
    AMOUNT_LE   = (32_000_000_000).to_bytes(8, 'little')
    SIGNATURE   = bytes([0x03] * 96)
    INDEX_LE    = (7).to_bytes(8, 'little')
    expected = PUBKEY + CREDENTIALS + AMOUNT_LE + SIGNATURE + INDEX_LE
    assert len(expected) == 192
    print(expected.hex())
    print()
    print("What geth reads from the malformed log (blind extraction at b=192):")
    geth_pubkey = malformed[192:240]
    print(f"  pubkey: {geth_pubkey.hex()} (== PUBKEY: {geth_pubkey == PUBKEY})")
    print()
    print("Divergence:")
    print("  geth:   ACCEPTS malformed log (no offset check), extracts correct data")
    print("  erigon/besu/ethrex: REJECT (offset[0]=192 ≠ expected 160)")

    # Write to files for use in Go/Rust tests
    with open('canonical_log.bin', 'wb') as f: f.write(canonical)
    with open('malformed_log.bin', 'wb') as f: f.write(malformed)
    print("\nWrote canonical_log.bin and malformed_log.bin")
