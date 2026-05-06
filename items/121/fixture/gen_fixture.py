#!/usr/bin/env python3
"""
Item #121: withdrawalsRoot fork-gating blockchain test fixtures.

T2.1 — Shanghai block missing withdrawalsRoot (expectException):
  Strict clients (geth, erigon, besu, nethermind, revme/reth): PASS (reject)
  Permissive client (ethrex): FAIL (accepts — (None,None) arm in validate_block_body)
  Network: "Shanghai", block 1 = 16-field header (no withdrawalsRoot).

T2.2 — pre-Shanghai (London) block WITH withdrawalsRoot present (expectException):
  Strict clients (geth, erigon, besu, nethermind): PASS (reject)
  Permissive clients (ethrex, revm/reth — partial): FAIL or partial
  Network: "London", block 1 = 17-field header (adds withdrawalsRoot).

Values from genesis_hashes.go (run from go-ethereum/).
Keccak-256 and RLP from items/122/fixture/gen_fixture.py (inline below).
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
EMPTY_ROOT       = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE      = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH        = '0x' + '00' * 32
ZERO_BLOOM       = '0x' + '00' * 256
ZERO_NONCE       = '0x0000000000000000'
COINBASE         = '0x0000000000000000000000000000000000000000'
GAS_LIMIT        = 0x43b5fc0

# Shanghai genesis (17 fields: standard 15 + baseFeePerGas + withdrawalsRoot)
SHANGHAI_GEN_HASH = '0x9f799c168f659555d609894e84c2b1a796553cf6c2d33025a48d3495b91f8ec3'
SHANGHAI_GEN_RLP  = '0xf90218f90213a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421c0c0'

# London genesis (16 fields: standard 15 + baseFeePerGas, NO withdrawalsRoot)
LONDON_GEN_HASH   = '0xa8ca293c8d6abb56c60982683e4313d94b67a12c1fc1fb884032458a9f1563a5'
LONDON_GEN_RLP    = '0xf901faf901f5a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000830200008084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000004207c0c0'

# ---------------------------------------------------------------------------
# Build block 1 headers
# ---------------------------------------------------------------------------

def block_hash(fields): return '0x' + keccak256(rlp(fields)).hex()
def block_rlp(fields, include_withdrawals=True):
    """Full block RLP. Set include_withdrawals=False for 3-element block
    (no withdrawals list) to trigger ethrex's (None,None) arm."""
    elems = [fields, [], []]  # header, txns, uncles
    if include_withdrawals:
        elems.append([])      # empty withdrawals list → decoded as Some([])
    return '0x' + rlp(elems).hex()

def header_json(fields, number, hash_str):
    """ethrex-compatible blockHeader JSON (requires 'hash' field)."""
    def fhex(v):
        if isinstance(v, bytes): return '0x' + v.hex()
        return hex(v)
    d = {
        'parentHash':       fhex(fields[0]),
        'uncleHash':        fhex(fields[1]),
        'coinbase':         fhex(fields[2]),
        'stateRoot':        fhex(fields[3]),
        'transactionsTrie': fhex(fields[4]),
        'receiptTrie':      fhex(fields[5]),
        'bloom':            '0x' + fields[6].hex(),
        'difficulty':       hex(fields[7]),
        'number':           hex(number),
        'gasLimit':         hex(fields[9]),
        'gasUsed':          hex(fields[10]),
        'timestamp':        hex(fields[11]),
        'extraData':        '0x' + fields[12].hex(),
        'mixHash':          fhex(fields[13]),
        'nonce':            fhex(fields[14]),
        'baseFeePerGas':    hex(fields[15]),
        'hash':             hash_str,
        # withdrawalsRoot intentionally absent in T2.1
    }
    if len(fields) > 16:  # T2.2: withdrawalsRoot present
        d['withdrawalsRoot'] = fhex(fields[16])
    return d

# T2.1: Shanghai block (number=1) with 16 fields — withdrawalsRoot ABSENT
T21_FIELDS = [
    h2b(SHANGHAI_GEN_HASH), # parentHash
    h2b(EMPTY_UNCLE),       # uncleHash
    h2b(COINBASE),          # coinbase
    h2b(EMPTY_ROOT),        # stateRoot (irrelevant, rejected by header check)
    h2b(EMPTY_ROOT),        # transactionsTrie
    h2b(EMPTY_ROOT),        # receiptTrie
    bytes(256),             # logsBloom
    0,                      # difficulty (PoS)
    1,                      # number
    GAS_LIMIT,              # gasLimit
    0,                      # gasUsed
    1,                      # timestamp
    b'',                    # extraData
    h2b(ZERO_HASH),         # mixHash
    bytes(8),               # nonce
    7,                      # baseFeePerGas
    # withdrawalsRoot INTENTIONALLY ABSENT — 16 fields total
]

# T2.2: London block (number=1) with 17 fields — withdrawalsRoot PRESENT at London
T22_FIELDS = [
    h2b(LONDON_GEN_HASH),   # parentHash
    h2b(EMPTY_UNCLE),       # uncleHash
    h2b(COINBASE),          # coinbase
    h2b(EMPTY_ROOT),        # stateRoot
    h2b(EMPTY_ROOT),        # transactionsTrie
    h2b(EMPTY_ROOT),        # receiptTrie
    bytes(256),             # logsBloom
    0x20000,                # difficulty (PoW, NoProof)
    1,                      # number
    GAS_LIMIT,              # gasLimit
    0,                      # gasUsed
    1,                      # timestamp
    b'',                    # extraData
    h2b(ZERO_HASH),         # mixHash
    bytes.fromhex('0000000000000042'), # nonce (PoW-style)
    7,                      # baseFeePerGas
    h2b(EMPTY_ROOT),        # withdrawalsRoot PRESENT at London — unexpected
]

def build_fixture():
    t21_hash = block_hash(T21_FIELDS)
    # 3-element block (no withdrawals list): triggers ethrex's (None,None) arm.
    # Header: 16 fields (no withdrawalsRoot → None).
    # Body: no withdrawals field → None.
    # Match: (None,None) → ethrex passes; geth/erigon/besu/nethermind reject (wrong structure for Shanghai).
    t21_rlp  = block_rlp(T21_FIELDS, include_withdrawals=False)
    t22_hash = block_hash(T22_FIELDS)
    t22_rlp  = block_rlp(T22_FIELDS, include_withdrawals=False)  # pre-Shanghai, no withdrawals expected

    return {
        # T2.1: Shanghai block missing withdrawalsRoot
        # Strict (geth, erigon, besu, nethermind, revme/reth): PASS (reject)
        # Permissive (ethrex): FAIL (accepts — (None,None) arm in validate_block_body)
        'item121_T2_1_shanghai_missing_withdrawalsRoot': {
            '_info': {
                'comment': (
                    'Item #121 T2.1 — Shanghai block with withdrawalsRoot ABSENT.\n'
                    'Block 1 header has 16 fields (baseFeePerGas only, no withdrawalsRoot).\n'
                    'geth:       PASS — rejects via consensus/beacon/consensus.go:248-250\n'
                    '            "missing withdrawalsHash"\n'
                    'erigon:     PASS — rejects via merge.go:330-332\n'
                    'besu:       PASS — rejects via AllowedWithdrawals.validateWithdrawals\n'
                    'nethermind: PASS — rejects via BlockValidator MissingWithdrawals\n'
                    'revme/reth: PASS — rejects via harness\n'
                    'ethrex:     FAIL — accepts via (None,None) arm of validate_block_body\n'
                    '            block.rs:729 passes without checking Shanghai requires field\n'
                    '→ 5-vs-1 split.'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Shanghai',
            'sealEngine': 'NoProof',
            'pre': {},
            'genesisBlockHeader': {
                'parentHash':      ZERO_HASH,
                'uncleHash':       EMPTY_UNCLE,
                'coinbase':        COINBASE,
                'stateRoot':       EMPTY_ROOT,
                'transactionsTrie': EMPTY_ROOT,
                'receiptTrie':     EMPTY_ROOT,
                'bloom':           ZERO_BLOOM,
                'difficulty':      '0x00',
                'number':          '0x00',
                'gasLimit':        hex(GAS_LIMIT),
                'gasUsed':         '0x00',
                'timestamp':       '0x00',
                'extraData':       '0x00',
                'mixHash':         ZERO_HASH,
                'nonce':           ZERO_NONCE,
                'baseFeePerGas':   '0x07',
                'withdrawalsRoot': EMPTY_ROOT,
                'hash':            SHANGHAI_GEN_HASH,
            },
            'genesisRLP': SHANGHAI_GEN_RLP,
            'lastblockhash': SHANGHAI_GEN_HASH,
            'blocks': [{
                'rlp': t21_rlp,
                'expectException': 'BlockException.MISSING_WITHDRAWALS_ROOT',
                'rlp_decoded': {
                    'blockHeader': header_json(T21_FIELDS, 1, t21_hash),
                    'transactions': [],
                    'uncleHeaders': [],
                    # null → ethrex deserializes as None → (None,None) arm in validate_block_body
                    'withdrawals': None,
                },
            }],
            'postState': {},
        },

        # T2.2: London block with withdrawalsRoot present (shouldn't exist pre-Shanghai)
        # Strict (geth, erigon, besu, nethermind): PASS (reject)
        # Permissive (ethrex): FAIL (accept — no pre-Shanghai disallow check)
        'item121_T2_2_london_unexpected_withdrawalsRoot': {
            '_info': {
                'comment': (
                    'Item #121 T2.2 — London block with withdrawalsRoot PRESENT.\n'
                    'Block 1 header has 17 fields (adds withdrawalsRoot at London).\n'
                    'geth:       PASS — rejects via consensus/beacon/consensus.go:251-253\n'
                    '            "invalid withdrawalsHash: have ..., expected nil"\n'
                    'erigon:     PASS — rejects via ErrUnexpectedWithdrawals (merge.go:335-337)\n'
                    'besu:       PASS — rejects via ProhibitedWithdrawals.validateWithdrawals\n'
                    'nethermind: PASS — rejects via BlockValidator WithdrawalsNotEnabled\n'
                    'ethrex:     FAIL — accepts (no pre-Shanghai disallow check)\n'
                    '→ 4-vs-1 split (revme/reth behavior not confirmed for T2.2).'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'London',
            'sealEngine': 'NoProof',
            'pre': {},
            'genesisBlockHeader': {
                'parentHash':      ZERO_HASH,
                'uncleHash':       EMPTY_UNCLE,
                'coinbase':        COINBASE,
                'stateRoot':       EMPTY_ROOT,
                'transactionsTrie': EMPTY_ROOT,
                'receiptTrie':     EMPTY_ROOT,
                'bloom':           ZERO_BLOOM,
                'difficulty':      '0x20000',
                'number':          '0x00',
                'gasLimit':        hex(GAS_LIMIT),
                'gasUsed':         '0x00',
                'timestamp':       '0x00',
                'extraData':       '0x00',
                'mixHash':         ZERO_HASH,
                'nonce':           '0x0000000000000042',
                'baseFeePerGas':   '0x07',
                'hash':            LONDON_GEN_HASH,
            },
            'genesisRLP': LONDON_GEN_RLP,
            'lastblockhash': LONDON_GEN_HASH,
            'blocks': [{
                'rlp': t22_rlp,
                'expectException': 'BlockException.UNEXPECTED_WITHDRAWALS_ROOT',
                'rlp_decoded': {
                    'blockHeader': header_json(T22_FIELDS, 1, t22_hash),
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
