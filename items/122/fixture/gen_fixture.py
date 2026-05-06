#!/usr/bin/env python3
"""
Generate item122 blockchain test fixture: Prague block missing parentBeaconBlockRoot.

The divergence (T2.1):
  - strict clients (geth, erigon, ethrex, reth): reject → expectException fires → PASS
  - permissive clients (besu, nethermind): accept silently → test FAILS

No external dependencies: Keccak-256 implemented from scratch.
"""

import json, struct

# ---------------------------------------------------------------------------
# Keccak-256 (NOT NIST SHA-3 — they differ in padding: 0x01 vs 0x06)
# Uses 2D 5×5 state representation for clarity. Verified against:
#   keccak256(b"")   = 0xc5d24601...
#   keccak256(b"\x80") = 0x56e81f17...  (empty Ethereum MPT root)
# ---------------------------------------------------------------------------

def _keccak256(data: bytes) -> bytes:
    RC = [
        0x0000000000000001, 0x0000000000008082, 0x800000000000808A,
        0x8000000080008000, 0x000000000000808B, 0x0000000080000001,
        0x8000000080008081, 0x8000000000008009, 0x000000000000008A,
        0x0000000000000088, 0x0000000080008009, 0x000000008000000A,
        0x000000008000808B, 0x800000000000008B, 0x8000000000008089,
        0x8000000000008003, 0x8000000000008002, 0x8000000000000080,
        0x000000000000800A, 0x800000008000000A, 0x8000000080008081,
        0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
    ]
    ROT = [
        [0, 36,  3, 41, 18],
        [1, 44, 10, 45,  2],
        [62,  6, 43, 15, 61],
        [28, 55, 25, 21, 56],
        [27, 20, 39,  8, 14],
    ]

    rate = 136  # 1088 bits for Keccak-256
    msg = bytearray(data)
    msg.append(0x01)  # Keccak pad byte (SHA-3 uses 0x06)
    while len(msg) % rate != 0:
        msg.append(0x00)
    msg[-1] ^= 0x80

    def rol64(x, n):
        return ((x << n) | (x >> (64 - n))) & 0xFFFFFFFFFFFFFFFF

    def keccak_f(A):
        for rc in RC:
            # θ
            C = [A[x][0]^A[x][1]^A[x][2]^A[x][3]^A[x][4] for x in range(5)]
            D = [C[(x-1)%5] ^ rol64(C[(x+1)%5], 1) for x in range(5)]
            A = [[A[x][y]^D[x] for y in range(5)] for x in range(5)]
            # ρ + π
            B = [[0]*5 for _ in range(5)]
            for x in range(5):
                for y in range(5):
                    B[y][(2*x+3*y)%5] = rol64(A[x][y], ROT[x][y])
            # χ
            A = [[B[x][y] ^ ((~B[(x+1)%5][y]) & B[(x+2)%5][y]) for y in range(5)] for x in range(5)]
            # ι
            A[0][0] ^= rc
        return A

    # 5×5 state
    A = [[0]*5 for _ in range(5)]

    # absorb
    for block_start in range(0, len(msg), rate):
        block = msg[block_start:block_start+rate]
        idx = 0
        for y in range(5):
            for x in range(5):
                if idx < rate:
                    A[x][y] ^= struct.unpack_from('<Q', block, idx)[0]
                    idx += 8
        A = keccak_f(A)

    # squeeze 32 bytes
    out = b''
    for y in range(5):
        for x in range(5):
            if len(out) < 32:
                out += struct.pack('<Q', A[x][y])
    return out[:32]


def keccak256(data: bytes) -> str:
    return '0x' + _keccak256(data).hex()


# ---------------------------------------------------------------------------
# Minimal RLP encoder
# ---------------------------------------------------------------------------

def _rlp_encode_length(n, offset):
    if n < 56:
        return bytes([offset + n])
    s = n.to_bytes((n.bit_length() + 7) // 8, 'big')
    return bytes([offset + 55 + len(s)]) + s


def rlp_encode(obj) -> bytes:
    if isinstance(obj, bytes):
        if len(obj) == 1 and obj[0] < 0x80:
            return obj
        return _rlp_encode_length(len(obj), 0x80) + obj
    if isinstance(obj, int):
        if obj == 0:
            return b'\x80'
        b = obj.to_bytes((obj.bit_length() + 7) // 8, 'big')
        return rlp_encode(b)
    if isinstance(obj, list):
        encoded = b''.join(rlp_encode(item) for item in obj)
        return _rlp_encode_length(len(encoded), 0xC0) + encoded
    raise TypeError(f"unsupported type: {type(obj)}")


def h2b(hex_str: str) -> bytes:
    """Hex string (with or without 0x) → bytes."""
    return bytes.fromhex(hex_str.removeprefix('0x'))


def header_rlp(fields: list) -> bytes:
    return rlp_encode(fields)


def block_hash(header_bytes: bytes) -> str:
    return keccak256(header_bytes)


# ---------------------------------------------------------------------------
# Well-known constants
# ---------------------------------------------------------------------------

EMPTY_LIST_HASH = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE_HASH = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH = '0x0000000000000000000000000000000000000000000000000000000000000000'
ZERO_ADDR = '0x0000000000000000000000000000000000000000'
ZERO_BLOOM = '0x' + '00' * 256
ZERO_NONCE = '0x0000000000000000'

# ---------------------------------------------------------------------------
# Genesis header (Cancun, empty pre-state)
#
# Cancun header fields (19 items):
#  0  parentHash          32 bytes
#  1  uncleHash           32 bytes  (always EMPTY_UNCLE_HASH for PoS)
#  2  coinbase            20 bytes
#  3  stateRoot           32 bytes  (empty MPT = EMPTY_LIST_HASH)
#  4  transactionsTrie    32 bytes
#  5  receiptTrie         32 bytes
#  6  logsBloom          256 bytes
#  7  difficulty           int      (0 for PoS)
#  8  number               int
#  9  gasLimit             int
# 10  gasUsed              int
# 11  timestamp            int
# 12  extraData            bytes
# 13  mixHash             32 bytes
# 14  nonce                8 bytes
# 15  baseFeePerGas        int      (EIP-1559)
# 16  withdrawalsRoot     32 bytes  (EIP-4895)
# 17  blobGasUsed          int      (EIP-4844)
# 18  excessBlobGas        int      (EIP-4844)
# 19  parentBeaconRoot    32 bytes  (EIP-4788) ← THIS is missing in the invalid block
# ---------------------------------------------------------------------------

GAS_LIMIT   = 0x044aa200   # ~71M, same as sample fixture

def build_genesis_header() -> list:
    return [
        h2b(ZERO_HASH),        # parentHash
        h2b(EMPTY_UNCLE_HASH), # uncleHash
        h2b(ZERO_ADDR),        # coinbase
        h2b(EMPTY_LIST_HASH),  # stateRoot (empty MPT, no pre-alloc)
        h2b(EMPTY_LIST_HASH),  # transactionsTrie (empty)
        h2b(EMPTY_LIST_HASH),  # receiptTrie (empty)
        h2b(ZERO_BLOOM),       # logsBloom
        0,                     # difficulty
        0,                     # number
        GAS_LIMIT,             # gasLimit
        0,                     # gasUsed
        0,                     # timestamp
        b'\x00',               # extraData
        h2b(ZERO_HASH),        # mixHash
        h2b(ZERO_NONCE),       # nonce
        7,                     # baseFeePerGas (7 wei)
        h2b(EMPTY_LIST_HASH),  # withdrawalsRoot (empty)
        0,                     # blobGasUsed
        0,                     # excessBlobGas
        h2b(ZERO_HASH),        # parentBeaconRoot (present in genesis)
    ]


def build_invalid_block_header(parent_hash: str) -> list:
    """
    Prague block missing parentBeaconBlockRoot.

    A Cancun block's RLP header has 20 items (fields 0-19).
    Here we provide only 19 items (fields 0-18), omitting parentBeaconRoot.

    Geth's Header struct uses rlp:"optional" for post-London fields, so the
    decoder successfully parses 19 items and leaves ParentBeaconRoot = nil.
    The consensus validator then fires: "header is missing beaconRoot".

    Erigon and ethrex have analogous checks.
    Besu and nethermind silently accept (permissive). ← divergence
    """
    return [
        h2b(parent_hash),      # parentHash
        h2b(EMPTY_UNCLE_HASH), # uncleHash
        h2b(ZERO_ADDR),        # coinbase
        h2b(EMPTY_LIST_HASH),  # stateRoot (irrelevant, block is rejected by header check)
        h2b(EMPTY_LIST_HASH),  # transactionsTrie
        h2b(EMPTY_LIST_HASH),  # receiptTrie
        h2b(ZERO_BLOOM),       # logsBloom
        0,                     # difficulty
        1,                     # number
        GAS_LIMIT,             # gasLimit
        0,                     # gasUsed
        1,                     # timestamp (must be > genesis to avoid timestamp error before header check)
        b'',                   # extraData (empty)
        h2b(ZERO_HASH),        # mixHash
        h2b(ZERO_NONCE),       # nonce
        7,                     # baseFeePerGas
        h2b(EMPTY_LIST_HASH),  # withdrawalsRoot
        0,                     # blobGasUsed
        0,                     # excessBlobGas
        # parentBeaconRoot INTENTIONALLY OMITTED (field 19)
    ]


def build_full_block_rlp(header_fields: list) -> bytes:
    """Full block = [header, transactions, uncles, withdrawals]"""
    return rlp_encode([
        header_fields,
        [],   # transactions (empty)
        [],   # uncles (empty)
        [],   # withdrawals (empty)
    ])


def header_fields_to_json(fields: list, number: int, hash_str: str) -> dict:
    """Convert header field list to ethrex-compatible JSON block header dict.

    The ethrex blockchain test Header struct requires 'hash' as a non-optional
    field, so it must always be present. parentBeaconBlockRoot is intentionally
    absent here to represent the malformed block (ethrex Header.parent_beacon_block_root
    is Option<H256> so missing JSON field → None, which triggers the validation error).
    """
    def fhex(v):
        if isinstance(v, bytes):
            return '0x' + v.hex()
        return hex(v)
    return {
        "parentHash":       fhex(fields[0]),
        "uncleHash":        fhex(fields[1]),
        "coinbase":         fhex(fields[2]),
        "stateRoot":        fhex(fields[3]),
        "transactionsTrie": fhex(fields[4]),
        "receiptTrie":      fhex(fields[5]),
        "bloom":            '0x' + fields[6].hex(),
        "difficulty":       hex(fields[7]),
        "number":           hex(number),
        "gasLimit":         hex(fields[9]),
        "gasUsed":          hex(fields[10]),
        "timestamp":        hex(fields[11]),
        "extraData":        '0x' + fields[12].hex(),
        "mixHash":          fhex(fields[13]),
        "nonce":            fhex(fields[14]),
        "baseFeePerGas":    hex(fields[15]),
        "withdrawalsRoot":  fhex(fields[16]),
        "blobGasUsed":      hex(fields[17]),
        "excessBlobGas":    hex(fields[18]),
        "hash":             hash_str,
        # parentBeaconBlockRoot intentionally absent → deserialized as None in ethrex
    }


def main():
    # --- genesis ---
    genesis_fields = build_genesis_header()
    genesis_header_rlp = header_rlp(genesis_fields)
    genesis_hash = block_hash(genesis_header_rlp)

    # --- invalid block 1 ---
    invalid_fields = build_invalid_block_header(genesis_hash)
    invalid_rlp = build_full_block_rlp(invalid_fields)
    invalid_rlp_hex = '0x' + invalid_rlp.hex()

    # Compute the block hash (for informational rlp_decoded field only)
    invalid_header_rlp = header_rlp(invalid_fields)
    invalid_hash = block_hash(invalid_header_rlp)

    fixture = {
        "item122_T2_1_cancun_missing_parentBeaconBlockRoot": {
            "_info": {
                "comment": (
                    "Item #122 T2.1 — Cancun block missing parentBeaconBlockRoot.\n"
                    "Strict clients (geth, erigon, ethrex, reth): reject → expectException fires → PASS.\n"
                    "Permissive clients (besu, nethermind): accept silently → FAIL (divergence).\n"
                    "geth:    consensus/beacon/consensus.go:268  'header is missing beaconRoot'\n"
                    "erigon:  protocol/misc/eip4844.go:82        'header is missing parentBeaconBlockRoot'\n"
                    "ethrex:  common/types/block.rs:207          ParentBeaconBlockRootNotPresent\n"
                    "besu:    CancunPreExecutionProcessor.java:126  .ifPresent() → silent skip\n"
                    "nethm.:  BeaconBlockRootHandler.cs:27        canInsertBeaconRoot=false → silent skip"
                ),
                "fixture-format": "blockchain_test",
            },
            "network": "Cancun",
            "sealEngine": "NoProof",
            "pre": {},
            "genesisBlockHeader": {
                "parentHash":            ZERO_HASH,
                "uncleHash":             EMPTY_UNCLE_HASH,
                "coinbase":              ZERO_ADDR,
                "stateRoot":             EMPTY_LIST_HASH,
                "transactionsTrie":      EMPTY_LIST_HASH,
                "receiptTrie":           EMPTY_LIST_HASH,
                "bloom":                 ZERO_BLOOM,
                "difficulty":            "0x00",
                "number":                "0x00",
                "gasLimit":              hex(GAS_LIMIT),
                "gasUsed":               "0x00",
                "timestamp":             "0x00",
                "extraData":             "0x00",
                "mixHash":               ZERO_HASH,
                "nonce":                 ZERO_NONCE,
                "baseFeePerGas":         "0x07",
                "withdrawalsRoot":       EMPTY_LIST_HASH,
                "blobGasUsed":           "0x00",
                "excessBlobGas":         "0x00",
                "parentBeaconBlockRoot": ZERO_HASH,
                "hash":                  genesis_hash,
            },
            "genesisRLP": '0x' + build_full_block_rlp(genesis_fields).hex(),
            "lastblockhash": genesis_hash,
            "blocks": [
                {
                    "rlp": invalid_rlp_hex,
                    "expectException": "BlockException.MISSING_PARENT_BEACON_BLOCK_ROOT",
                    # blockHeader at top level → ethrex deserializes via BlockInner::Block
                    # parent_beacon_block_root absent → None → validate_cancun_header_fields fires
                    # geth/erigon: blockHeader absent (only rlp) → they import from rlp directly
                    # Actually geth/erigon check blockHeader==nil to decide "expected invalid block"
                    # so we need to NOT provide blockHeader for those runners.
                    # Use rlp_decoded wrapper so geth/erigon treat it as invalid,
                    # while ethrex uses the blockHeader inside rlp_decoded.
                    "rlp_decoded": {
                        "blockHeader":  header_fields_to_json(invalid_fields, 1, invalid_hash),
                        "transactions": [],
                        "uncleHeaders": [],
                        "withdrawals":  [],
                    },
                }
            ],
            "postState": {},
        }
    }

    print(json.dumps(fixture, indent=2))


if __name__ == '__main__':
    main()
