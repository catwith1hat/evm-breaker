#!/usr/bin/env python3
"""
Item #108: requestsHash fork-gating blockchain test fixtures.

Two test cases:

T2.1 — Prague block missing requestsHash (expectException):
  Strict clients (erigon, nethermind, ethrex, revme): REJECT → PASS
  Permissive clients (geth, besu): ACCEPT silently → FAIL
  Network: "Prague", block 1 = 20-field header (no requestsHash).

T2.2 — Cancun block with requestsHash = sha256("") (expectException):
  Strict clients (erigon, nethermind): REJECT (unexpected field) → PASS
  Permissive clients (geth, besu, ethrex): ACCEPT → FAIL
    geth:   computes CalcRequestsHash(nil)=sha256(""), matches → accepts
    besu:   skips validation if field absent in requests result → accepts
    ethrex: returns Ok early for pre-Prague in validate_requests_hash → accepts
  Network: "Cancun", block 1 = 21-field header (adds requestsHash=sha256("")).

All values (state roots, genesis hashes, genesis RLPs) from genesis_hashes.go.
Keccak-256 and RLP from items/122/fixture/gen_fixture.py (copy below, no deps).
"""

import hashlib, json, struct

# ---------------------------------------------------------------------------
# Keccak-256
# ---------------------------------------------------------------------------
def _rol64(x, n): return ((x << n) | (x >> (64 - n))) & 0xFFFFFFFFFFFFFFFF
_RC = [0x0000000000000001,0x0000000000008082,0x800000000000808A,0x8000000080008000,
       0x000000000000808B,0x0000000080000001,0x8000000080008081,0x8000000000008009,
       0x000000000000008A,0x0000000000000088,0x0000000080008009,0x000000008000000A,
       0x000000008000808B,0x800000000000008B,0x8000000000008089,0x8000000000008003,
       0x8000000000008002,0x8000000000000080,0x000000000000800A,0x800000008000000A,
       0x8000000080008081,0x8000000000008080,0x0000000080000001,0x8000000080008008]
_ROT = [[0,36,3,41,18],[1,44,10,45,2],[62,6,43,15,61],[28,55,25,21,56],[27,20,39,8,14]]
def _kf(A):
    for rc in _RC:
        C=[A[x][0]^A[x][1]^A[x][2]^A[x][3]^A[x][4] for x in range(5)]
        D=[C[(x-1)%5]^_rol64(C[(x+1)%5],1) for x in range(5)]
        A=[[A[x][y]^D[x] for y in range(5)] for x in range(5)]
        B=[[0]*5 for _ in range(5)]
        for x in range(5):
            for y in range(5): B[y][(2*x+3*y)%5]=_rol64(A[x][y],_ROT[x][y])
        A=[[B[x][y]^((~B[(x+1)%5][y])&B[(x+2)%5][y]) for y in range(5)] for x in range(5)]
        A[0][0]^=rc
    return A
def keccak256(data):
    r,msg=136,bytearray(data); msg.append(0x01)
    while len(msg)%r: msg.append(0x00)
    msg[-1]^=0x80
    A=[[0]*5 for _ in range(5)]
    for s in range(0,len(msg),r):
        idx=0
        for y in range(5):
            for x in range(5):
                if idx<r: A[x][y]^=struct.unpack_from('<Q',msg,s+idx)[0]; idx+=8
        A=_kf(A)
    out=b''
    for y in range(5):
        for x in range(5):
            if len(out)<32: out+=struct.pack('<Q',A[x][y])
    return out[:32]

# ---------------------------------------------------------------------------
# RLP
# ---------------------------------------------------------------------------
def _rlen(n,o):
    if n<56: return bytes([o+n])
    s=n.to_bytes((n.bit_length()+7)//8,'big'); return bytes([o+55+len(s)])+s
def rlp(obj):
    if isinstance(obj,bytes):
        if len(obj)==1 and obj[0]<0x80: return obj
        return _rlen(len(obj),0x80)+obj
    if isinstance(obj,int):
        if obj==0: return b'\x80'
        b=obj.to_bytes((obj.bit_length()+7)//8,'big'); return rlp(b)
    if isinstance(obj,list):
        enc=b''.join(rlp(i) for i in obj); return _rlen(len(enc),0xC0)+enc
    raise TypeError(type(obj))
def h2b(s): return bytes.fromhex(s.removeprefix('0x'))

# ---------------------------------------------------------------------------
# Constants from genesis_hashes.go
# ---------------------------------------------------------------------------
STATE_ROOT       = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'  # empty MPT
PRAGUE_GEN_HASH  = '0x13c1868757014c0ba9741ac48f96bbcda6535947b22f76362530423b66c4d605'
CANCUN_GEN_HASH  = '0x17774da60f5ea919dea5964750f45d44cbc82d3bc94e19c83098fcf7fe5bb5fa'
PRAGUE_GEN_RLP   = '0xf9025cf90257a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000a0e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855c0c0'
CANCUN_GEN_RLP   = '0xf9023bf90236a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000c0c0'

EMPTY_ROOT       = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE      = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH        = '0x' + '00' * 32
ZERO_BLOOM       = '0x' + '00' * 256
ZERO_NONCE       = '0x0000000000000000'
COINBASE         = '0x0000000000000000000000000000000000000000'
GAS_LIMIT        = 0x43b5fc0
# sha256("") = empty requests hash
REQUESTS_HASH    = '0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'

# ---------------------------------------------------------------------------
# Build malformed block 1 headers
# ---------------------------------------------------------------------------

def make_block1_rlp(parent_hash: str, fields: list) -> bytes:
    """Full block RLP: [header, [], [], []]"""
    return rlp([fields, [], [], []])

def block1_hash(fields: list) -> str:
    return '0x' + keccak256(rlp(fields)).hex()

def block1_header_json(fields: list, number: int, hash_str: str) -> dict:
    """For ethrex rlp_decoded.blockHeader — all fields present, hash required."""
    def fhex(v):
        if isinstance(v, bytes): return '0x' + v.hex()
        return hex(v)
    d = {
        'parentHash':      fhex(fields[0]),
        'uncleHash':       fhex(fields[1]),
        'coinbase':        fhex(fields[2]),
        'stateRoot':       fhex(fields[3]),
        'transactionsTrie':fhex(fields[4]),
        'receiptTrie':     fhex(fields[5]),
        'bloom':           '0x' + fields[6].hex(),
        'difficulty':      hex(fields[7]),
        'number':          hex(number),
        'gasLimit':        hex(fields[9]),
        'gasUsed':         hex(fields[10]),
        'timestamp':       hex(fields[11]),
        'extraData':       '0x' + fields[12].hex(),
        'mixHash':         fhex(fields[13]),
        'nonce':           fhex(fields[14]),
        'baseFeePerGas':   hex(fields[15]),
        'withdrawalsRoot': fhex(fields[16]),
        'blobGasUsed':     hex(fields[17]),
        'excessBlobGas':   hex(fields[18]),
        'parentBeaconBlockRoot': fhex(fields[19]),
        'hash':            hash_str,
        # requestsHash: intentionally absent in T2.1, present via extra field in T2.2
    }
    if len(fields) > 20:  # T2.2: requestsHash present
        d['requestsHash'] = fhex(fields[20])
    return d

# T2.1: Prague block (number=1, timestamp=1) with 20 fields (no requestsHash)
# Prague genesis is at timestamp=0; block 1 at timestamp=1 is still Prague.
T21_FIELDS = [
    h2b(PRAGUE_GEN_HASH),    # parentHash  ← updated
    h2b(EMPTY_UNCLE),        # uncleHash
    h2b(COINBASE),           # coinbase
    h2b(STATE_ROOT),         # stateRoot (irrelevant, rejected by header check)
    h2b(EMPTY_ROOT),         # transactionsTrie
    h2b(EMPTY_ROOT),         # receiptTrie
    bytes(256),              # logsBloom
    0,                       # difficulty
    1,                       # number
    GAS_LIMIT,               # gasLimit
    0,                       # gasUsed
    1,                       # timestamp
    b'',                     # extraData
    h2b(ZERO_HASH),          # mixHash
    bytes(8),                # nonce
    7,                       # baseFeePerGas
    h2b(EMPTY_ROOT),         # withdrawalsRoot
    0,                       # blobGasUsed
    0,                       # excessBlobGas
    h2b(ZERO_HASH),          # parentBeaconBlockRoot
    # requestsHash intentionally ABSENT — 20 fields total
]

# T2.2: Cancun block (number=1, timestamp=1) with 21 fields (requestsHash present)
# Cancun genesis is at timestamp=0; block 1 at timestamp=1 is still Cancun.
T22_FIELDS = [
    h2b(CANCUN_GEN_HASH),    # parentHash  ← updated
    h2b(EMPTY_UNCLE),        # uncleHash
    h2b(COINBASE),           # coinbase
    h2b(STATE_ROOT),         # stateRoot
    h2b(EMPTY_ROOT),         # transactionsTrie
    h2b(EMPTY_ROOT),         # receiptTrie
    bytes(256),              # logsBloom
    0,                       # difficulty
    1,                       # number
    GAS_LIMIT,               # gasLimit
    0,                       # gasUsed
    1,                       # timestamp
    b'',                     # extraData
    h2b(ZERO_HASH),          # mixHash
    bytes(8),                # nonce
    7,                       # baseFeePerGas
    h2b(EMPTY_ROOT),         # withdrawalsRoot
    0,                       # blobGasUsed
    0,                       # excessBlobGas
    h2b(ZERO_HASH),          # parentBeaconBlockRoot
    h2b(REQUESTS_HASH),      # requestsHash PRESENT at Cancun — 21 fields total
]

def build_fixture():
    t21_rlp_hex = '0x' + make_block1_rlp(PRAGUE_GEN_HASH, T21_FIELDS).hex()
    t21_hash    = block1_hash(T21_FIELDS)
    t22_rlp_hex = '0x' + make_block1_rlp(CANCUN_GEN_HASH, T22_FIELDS).hex()
    t22_hash    = block1_hash(T22_FIELDS)

    pre_state = {}  # empty — stateRoot = empty MPT, postState: {} is correct

    return {
        # T2.1: Prague block missing requestsHash
        # Strict (erigon, nethermind, ethrex, revme): PASS (reject)
        # Permissive (geth, besu): FAIL (accept)
        'item108_T2_1_prague_missing_requestsHash': {
            '_info': {
                'comment': (
                    'Item #108 T2.1 — Prague block with requestsHash ABSENT.\n'
                    'Block 1 header has 20 fields (all Prague fields except requestsHash).\n'
                    'geth:       ACCEPT (block_validator.go:155 skips if RequestsHash==nil) → FAIL\n'
                    'besu:       ACCEPT (AbstractBlockProcessor.java:465 skips) → FAIL\n'
                    'erigon:     REJECT (merge.go:352 "missing requestsHash") → PASS\n'
                    'nethermind: REJECT (HeaderValidator.cs:115 MissingRequests) → PASS\n'
                    'ethrex:     REJECT (validation.rs:106 unwrap_or(false)) → PASS\n'
                    'revme/reth: REJECT (harness) → PASS\n'
                    '→ 3-vs-2 split (or 4-vs-2 with reth).'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Prague',
            'sealEngine': 'NoProof',
            'pre': pre_state,
            'genesisBlockHeader': {
                'parentHash':            ZERO_HASH,
                'uncleHash':             EMPTY_UNCLE,
                'coinbase':              COINBASE,
                'stateRoot':             STATE_ROOT,
                'transactionsTrie':      EMPTY_ROOT,
                'receiptTrie':           EMPTY_ROOT,
                'bloom':                 ZERO_BLOOM,
                'difficulty':            '0x00',
                'number':                '0x00',
                'gasLimit':              hex(GAS_LIMIT),
                'gasUsed':               '0x00',
                'timestamp':             '0x00',
                'extraData':             '0x00',
                'mixHash':               ZERO_HASH,
                'nonce':                 ZERO_NONCE,
                'baseFeePerGas':         '0x07',
                'withdrawalsRoot':       EMPTY_ROOT,
                'blobGasUsed':           '0x00',
                'excessBlobGas':         '0x00',
                'parentBeaconBlockRoot': ZERO_HASH,
                'requestsHash':          REQUESTS_HASH,
                'hash':                  PRAGUE_GEN_HASH,
            },
            'genesisRLP': PRAGUE_GEN_RLP,
            'lastblockhash': PRAGUE_GEN_HASH,
            'blocks': [{
                'rlp': t21_rlp_hex,
                'expectException': 'BlockException.MISSING_REQUESTS_HASH',
                'rlp_decoded': {
                    'blockHeader': {
                        **block1_header_json(T21_FIELDS, 1, t21_hash),
                        # no requestsHash key → ethrex deserializes as None
                    },
                    'transactions': [],
                    'uncleHeaders': [],
                    'withdrawals': [],
                },
            }],
            'postState': {},
        },

        # T2.2: Cancun block with requestsHash present
        # Strict (erigon, nethermind): PASS (reject)
        # Permissive (geth, besu, ethrex): FAIL (accept)
        'item108_T2_2_cancun_unexpected_requestsHash': {
            '_info': {
                'comment': (
                    'Item #108 T2.2 — Cancun block with requestsHash PRESENT.\n'
                    'Block 1 header has 21 fields (adds requestsHash=sha256("") at Cancun).\n'
                    'geth:       ACCEPT (CalcRequestsHash(nil)=sha256("") matches) → FAIL\n'
                    'besu:       ACCEPT (AbstractBlockProcessor.java:465) → FAIL\n'
                    'ethrex:     ACCEPT (validation.rs:100-101 returns Ok for pre-Prague) → FAIL\n'
                    'erigon:     REJECT (merge.go:355 ErrUnexpectedRequests) → PASS\n'
                    'nethermind: REJECT (HeaderValidator.cs:124 RequestsNotEnabled) → PASS\n'
                    'revme/reth: REJECT (harness) → PASS\n'
                    '→ 2-vs-3 split.'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Cancun',
            'sealEngine': 'NoProof',
            'pre': pre_state,
            'genesisBlockHeader': {
                'parentHash':            ZERO_HASH,
                'uncleHash':             EMPTY_UNCLE,
                'coinbase':              COINBASE,
                'stateRoot':             STATE_ROOT,
                'transactionsTrie':      EMPTY_ROOT,
                'receiptTrie':           EMPTY_ROOT,
                'bloom':                 ZERO_BLOOM,
                'difficulty':            '0x00',
                'number':                '0x00',
                'gasLimit':              hex(GAS_LIMIT),
                'gasUsed':               '0x00',
                'timestamp':             '0x00',
                'extraData':             '0x00',
                'mixHash':               ZERO_HASH,
                'nonce':                 ZERO_NONCE,
                'baseFeePerGas':         '0x07',
                'withdrawalsRoot':       EMPTY_ROOT,
                'blobGasUsed':           '0x00',
                'excessBlobGas':         '0x00',
                'parentBeaconBlockRoot': ZERO_HASH,
                'hash':                  CANCUN_GEN_HASH,
            },
            'genesisRLP': CANCUN_GEN_RLP,
            'lastblockhash': CANCUN_GEN_HASH,
            'blocks': [{
                'rlp': t22_rlp_hex,
                'expectException': 'BlockException.UNEXPECTED_REQUESTS_HASH',
                'rlp_decoded': {
                    'blockHeader': block1_header_json(T22_FIELDS, 1, t22_hash),
                    'transactions': [],
                    'uncleHeaders': [],
                    'withdrawals': [],
                },
            }],
            'postState': {},
        },
    }

if __name__ == '__main__':
    print(json.dumps(build_fixture(), indent=2))
