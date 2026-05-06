#!/usr/bin/env python3
"""
Item #99: codeHash=0 EIP-161 empty-account divergence.

Generates a blockchain test where the genesis contains TARGET_ADDR with
codeHash=0x000...000 (injected at the raw trie level via gen_fixture.go).

The test block has one tx: SENDER → CALLER (contract), which executes a
zero-value CALL to TARGET. The CALL "touches" TARGET. At end-of-tx Finalise,
EIP-161 deleteEmptyObjects runs:
  - revm/erigon/besu:  is_empty(TARGET)=true  → TARGET deleted from state
  - geth/nethermind/ethrex: is_empty(TARGET)=false → TARGET retained

The two groups produce different state roots, demonstrating the 3-vs-3 split.

Values from gen_fixture.go (run once from go-ethereum/ dir):
  STATE_ROOT      = 0x4df8c5fa6cef18c3f49806a8c433ffdd9268cf67ad496d1f4667884d340e3f04
  CALLER_CODE     = 0x6000...f1 00
  CALLER_CODE_HASH= 0x9be0e0eb1a6f225bbbcb9e597be80eddc2bada1d0890dd00ccaaa3db1640ccdc
  SIGNED_TX       = 0xf860...
  TX_HASH         = 0x2f1c0d95ad14896652bfba046407eda2f74d68894c8b8c9e46cf2881cdf2e426

No external dependencies — keccak-256 and RLP from items/122/fixture/gen_fixture.py.
"""

import json, struct

# ---------------------------------------------------------------------------
# Keccak-256 (verified: keccak256(b"") = 0xc5d24601...)
# ---------------------------------------------------------------------------

def _rol64(x, n):
    return ((x << n) | (x >> (64 - n))) & 0xFFFFFFFFFFFFFFFF

_RC = [
    0x0000000000000001, 0x0000000000008082, 0x800000000000808A,
    0x8000000080008000, 0x000000000000808B, 0x0000000080000001,
    0x8000000080008081, 0x8000000000008009, 0x000000000000008A,
    0x0000000000000088, 0x0000000080008009, 0x000000008000000A,
    0x000000008000808B, 0x800000000000008B, 0x8000000000008089,
    0x8000000000008003, 0x8000000000008002, 0x8000000000000080,
    0x000000000000800A, 0x800000008000000A, 0x8000000080008081,
    0x8000000000008080, 0x0000000080000001, 0x8000000080008008,
]
_ROT = [
    [0, 36,  3, 41, 18], [1, 44, 10, 45,  2],
    [62,  6, 43, 15, 61], [28, 55, 25, 21, 56],
    [27, 20, 39,  8, 14],
]

def _keccak_f(A):
    for rc in _RC:
        C = [A[x][0]^A[x][1]^A[x][2]^A[x][3]^A[x][4] for x in range(5)]
        D = [C[(x-1)%5] ^ _rol64(C[(x+1)%5], 1) for x in range(5)]
        A = [[A[x][y]^D[x] for y in range(5)] for x in range(5)]
        B = [[0]*5 for _ in range(5)]
        for x in range(5):
            for y in range(5):
                B[y][(2*x+3*y)%5] = _rol64(A[x][y], _ROT[x][y])
        A = [[B[x][y]^((~B[(x+1)%5][y])&B[(x+2)%5][y]) for y in range(5)] for x in range(5)]
        A[0][0] ^= rc
    return A

def keccak256(data: bytes) -> bytes:
    rate, msg = 136, bytearray(data)
    msg.append(0x01)
    while len(msg) % rate: msg.append(0x00)
    msg[-1] ^= 0x80
    A = [[0]*5 for _ in range(5)]
    for start in range(0, len(msg), rate):
        idx = 0
        for y in range(5):
            for x in range(5):
                if idx < rate:
                    A[x][y] ^= struct.unpack_from('<Q', msg, start+idx)[0]
                    idx += 8
        A = _keccak_f(A)
    out = b''
    for y in range(5):
        for x in range(5):
            if len(out) < 32: out += struct.pack('<Q', A[x][y])
    return out[:32]

def keccak256_hex(data: bytes) -> str:
    return '0x' + keccak256(data).hex()

# ---------------------------------------------------------------------------
# RLP encoder
# ---------------------------------------------------------------------------

def _rlp_len(n, offset):
    if n < 56: return bytes([offset + n])
    s = n.to_bytes((n.bit_length()+7)//8, 'big')
    return bytes([offset+55+len(s)]) + s

def rlp(obj) -> bytes:
    if isinstance(obj, bytes):
        if len(obj) == 1 and obj[0] < 0x80: return obj
        return _rlp_len(len(obj), 0x80) + obj
    if isinstance(obj, int):
        if obj == 0: return b'\x80'
        b = obj.to_bytes((obj.bit_length()+7)//8, 'big')
        return rlp(b)
    if isinstance(obj, list):
        enc = b''.join(rlp(i) for i in obj)
        return _rlp_len(len(enc), 0xC0) + enc
    raise TypeError(type(obj))

def h2b(s): return bytes.fromhex(s.removeprefix('0x'))

# ---------------------------------------------------------------------------
# Values from gen_fixture.go
# ---------------------------------------------------------------------------

STATE_ROOT        = '0x4df8c5fa6cef18c3f49806a8c433ffdd9268cf67ad496d1f4667884d340e3f04'
CALLER_CODE       = h2b('6000600060006000600073b94f5374fce5edbc8e2a8697c15331677e6ebf0b620ffffff100')
CALLER_CODE_HASH  = '0x9be0e0eb1a6f225bbbcb9e597be80eddc2bada1d0890dd00ccaaa3db1640ccdc'
SIGNED_TX_RLP     = h2b('f8608001830186a0941000000000000000000000000000000000001000808025a06b7ac9269a78c074396460f9ab03da066ed0e3a6afca47e05bc1bfd6cd09534fa027374406601d25b8d2b82a52d75c19865ae82dd064baec82bb59acdba085fd14')
TX_HASH           = '0x2f1c0d95ad14896652bfba046407eda2f74d68894c8b8c9e46cf2881cdf2e426'

SENDER_ADDR = '0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b'
CALLER_ADDR = '0x1000000000000000000000000000000000001000'
TARGET_ADDR = '0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b'
COINBASE    = '0x2adc25665018aa1fe0e6bc666dac8fc2697ff9ba'

EMPTY_ROOT   = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE  = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
EMPTY_KECCAK = '0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470'
ZERO_HASH    = '0x' + '00' * 32
ZERO_BLOOM   = '0x' + '00' * 256
ZERO_NONCE   = '0x0000000000000042'  # Homestead-era magic nonce

GAS_LIMIT    = 0x2fefd8   # ~3M

# ---------------------------------------------------------------------------
# Build genesis header fields
# SpuriousDragon (EIP-158 active) — minimal Frontier-era header (15 fields).
# difficulty=0x20000 (PoW, sufficient for this test since NoProof).
# ---------------------------------------------------------------------------

def genesis_header_fields():
    return [
        h2b(ZERO_HASH),       # parentHash
        h2b(EMPTY_UNCLE),     # uncleHash
        h2b(COINBASE),        # coinbase
        h2b(STATE_ROOT),      # stateRoot ← custom (codeHash=0 account)
        h2b(EMPTY_ROOT),      # transactionsTrie
        h2b(EMPTY_ROOT),      # receiptTrie
        h2b(ZERO_BLOOM),      # logsBloom
        0x20000,              # difficulty
        0,                    # number
        GAS_LIMIT,            # gasLimit
        0,                    # gasUsed
        0,                    # timestamp
        b'\x00',              # extraData
        h2b(ZERO_HASH),       # mixHash
        h2b(ZERO_NONCE),      # nonce (8 bytes)
    ]

def genesis_header_rlp():
    return rlp(genesis_header_fields())

def genesis_block_rlp():
    return rlp([genesis_header_fields(), [], []])  # header, txs, uncles

def genesis_hash():
    return '0x' + keccak256(genesis_header_rlp()).hex()

# ---------------------------------------------------------------------------
# Build the test block (block 1): contains the signed tx
# We can't compute receipts/stateRoot without running the EVM, so we output
# only the information needed; the `expectException` approach is not used
# here — instead we use postState comparison.
#
# For the divergence to be observable without running full EVM:
# we emit TWO variants of postState and rely on the runners themselves
# to determine which state root they produce.
# ---------------------------------------------------------------------------

def main():
    gen_hash = genesis_hash()

    # Block 1 header: we don't know stateRoot/receiptTrie/txsTrie without EVM.
    # Instead of a full blockchain test (which requires pre-computed roots),
    # we output a t8n-compatible alloc + tx for use with `evm t8n`.
    # The divergence is observable in the t8n output (--output.alloc differs).

    # t8n alloc: represents the pre-state. Caller code is included.
    # TARGET has code="0x" here; the actual codeHash in the state ROOT
    # was injected at trie level. The t8n tool will load it from --input.env
    # and --input.alloc, which means codeHash is derived from code bytes.
    #
    # PROBLEM: t8n also can't represent codeHash=0 via the alloc JSON.
    # Solution: use a PATCH approach — produce the genesis state root from Go,
    # then feed it directly to evm blocktest via genesisRLP.
    # The test runners that import genesisRLP will load the trie that WAS
    # constructed with codeHash=0.

    # Build genesisRLP with the custom stateRoot.
    gen_rlp_hex = '0x' + genesis_block_rlp().hex()
    gen_hdr_rlp_hex = '0x' + genesis_header_rlp().hex()

    # Blockchain test (minimal — no block 1 yet, just genesis setup info)
    # The signed tx is embedded for documentation; block 1 RLP would need
    # the full EVM run to compute stateRoot/txRoot/receiptRoot.
    #
    # We output the fixture setup and note that evm t8n should be used
    # to produce the actual divergence result.

    fixture = {
        "item99_T1_1_codeHash_zero_eip161_clearance": {
            "_info": {
                "comment": (
                    "Item #99 T1.1 — EIP-161 empty-account clearance divergence.\n"
                    "Genesis: TARGET_ADDR has (nonce=0, balance=0, codeHash=0x000...000)\n"
                    "injected at raw trie level (gen_fixture.go).\n"
                    "Block 1 tx: SENDER calls CALLER, which does CALL(TARGET, value=0).\n"
                    "TARGET is 'touched' → EIP-161 Finalise:\n"
                    "  revm/erigon/besu:  is_empty(TARGET)=true  → TARGET deleted\n"
                    "  geth/nethermind/ethrex: is_empty(TARGET)=false → TARGET retained\n"
                    "State roots diverge. 3-vs-3 split."
                ),
                "fixture-format": "blockchain_test",
                "state_root_source": "gen_fixture.go (geth raw trie, codeHash=0 injected directly)",
            },
            "network": "SpuriousDragon",
            "sealEngine": "NoProof",
            "pre": {
                SENDER_ADDR: {
                    "balance":  "0x0de0b6b3a7640000",
                    "nonce":    "0x00",
                    "code":     "0x",
                    "storage":  {},
                },
                CALLER_ADDR: {
                    "balance":  "0x00",
                    "nonce":    "0x01",
                    "code":     "0x" + CALLER_CODE.hex(),
                    "storage":  {},
                },
                # TARGET: JSON says code=0x (keccak("")), but genesisRLP has
                # the trie built with codeHash=0x000...000.
                # Runners that parse genesisRLP from the raw trie will see
                # codeHash=0; runners that re-derive genesis from 'pre' JSON
                # will see codeHash=keccak(""). The genesisRLP field wins.
                TARGET_ADDR: {
                    "balance":  "0x00",
                    "nonce":    "0x00",
                    "code":     "0x",
                    "storage":  {},
                    "_codeHash_in_trie": ZERO_HASH,
                },
            },
            "genesisBlockHeader": {
                "parentHash":      ZERO_HASH,
                "uncleHash":       EMPTY_UNCLE,
                "coinbase":        COINBASE,
                "stateRoot":       STATE_ROOT,
                "transactionsTrie": EMPTY_ROOT,
                "receiptTrie":     EMPTY_ROOT,
                "bloom":           ZERO_BLOOM,
                "difficulty":      "0x20000",
                "number":          "0x00",
                "gasLimit":        hex(GAS_LIMIT),
                "gasUsed":         "0x00",
                "timestamp":       "0x00",
                "extraData":       "0x00",
                "mixHash":         ZERO_HASH,
                "nonce":           ZERO_NONCE,
                "hash":            gen_hash,
            },
            "genesisRLP": gen_rlp_hex,
            "lastblockhash": gen_hash,
            "blocks": [],
            "postState": {},
            "_pending": (
                "Block 1 requires EVM execution to compute stateRoot/txRoot/receiptRoot. "
                "Use `evm t8n` with custom alloc injection (see Makefile in this directory) "
                "to produce the diverging post-states."
            ),
        }
    }

    print(json.dumps(fixture, indent=2))

    import sys
    print(f"Genesis hash: {gen_hash}", file=sys.stderr)
    print(f"Genesis stateRoot: {STATE_ROOT}", file=sys.stderr)
    print(f"CallerCode: 0x{CALLER_CODE.hex()}", file=sys.stderr)
    print(f"SignedTX: 0x{SIGNED_TX_RLP.hex()}", file=sys.stderr)


if __name__ == '__main__':
    main()
