#!/usr/bin/env python3
"""
Item #96 T2.1 — zero-amount withdrawal to fresh address divergence.

A Shanghai block with one withdrawal {address=FRESH_ADDR, amount=0 gwei}.
Expected post-state: empty (no account at FRESH_ADDR).

geth:   AddBalance(A,0) creates obj; Finalise(true) clears it → empty → ACCEPT block
erigon: same pattern → empty → ACCEPT
besu:   getOrCreate(A); incrementBalance(0); clearAccountsThatAreEmpty() → empty → ACCEPT
ethrex: filter(amount > 0) skips → empty → ACCEPT
nethermind: AddToBalanceAndCreateIfNotExists(A,0) → empty account persists
            → stateRoot ≠ empty_trie → block header stateRoot mismatch → REJECT
revme:  harness → likely ACCEPT

Test outcome:
  geth/erigon/besu/ethrex/revme: PASS (accept block, state matches postState={})
  nethermind: FAIL (computes different stateRoot, rejects block as invalid)

This demonstrates the zero-amount withdrawal state-root divergence.
"""

import json, struct

# ---------------------------------------------------------------------------
# Keccak-256 (from items/122/fixture/gen_fixture.py)
# ---------------------------------------------------------------------------
def _rol64(x,n): return ((x<<n)|(x>>(64-n)))&0xFFFFFFFFFFFFFFFF
_RC=[0x0000000000000001,0x0000000000008082,0x800000000000808A,0x8000000080008000,
     0x000000000000808B,0x0000000080000001,0x8000000080008081,0x8000000000008009,
     0x000000000000008A,0x0000000000000088,0x0000000080008009,0x000000008000000A,
     0x000000008000808B,0x800000000000008B,0x8000000000008089,0x8000000000008003,
     0x8000000000008002,0x8000000000000080,0x000000000000800A,0x800000008000000A,
     0x8000000080008081,0x8000000000008080,0x0000000080000001,0x8000000080008008]
_ROT=[[0,36,3,41,18],[1,44,10,45,2],[62,6,43,15,61],[28,55,25,21,56],[27,20,39,8,14]]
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

def h2b(s): return bytes.fromhex(s.removeprefix('0x'))

# ---------------------------------------------------------------------------
# Constants from block_hashes.go
# ---------------------------------------------------------------------------
EMPTY_ROOT           = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE          = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH            = '0x' + '00'*32
ZERO_BLOOM           = '0x' + '00'*256
COINBASE             = '0x0000000000000000000000000000000000000000'
GAS_LIMIT            = 0x43b5fc0

# From items/121/fixture (same Shanghai genesis, empty state)
SHANGHAI_GENESIS_HASH = '0x9f799c168f659555d609894e84c2b1a796553cf6c2d33025a48d3495b91f8ec3'
SHANGHAI_GENESIS_RLP  = '0xf90218f90213a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421c0c0'

WITHDRAWALS_ROOT = '0xbb60cacfb714ac67b2c1d5e3c2c86dd49c9fd2d9ec48b03e0209ba392d874ba9'
BLOCK1_HASH      = '0x5123a047675544d2b63c7c181db6cb9bed021a74139a32fbf5f6dd1579950131'
BLOCK1_RLP       = '0xf90232f90213a09f799c168f659555d609894e84c2b1a796553cf6c2d33025a48d3495b91f8ec3a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000800184043b5fc0800180a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a0bb60cacfb714ac67b2c1d5e3c2c86dd49c9fd2d9ec48b03e0209ba392d874ba9c0c0d9d8808094b94f5374fce5edbc8e2a8697c15331677e6ebf0b80'
FRESH_ADDR       = '0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b'


def build_fixture():
    return {
        'item96_T2_1_zero_amount_withdrawal_fresh_address': {
            '_info': {
                'comment': (
                    'Item #96 T2.1 — zero-amount withdrawal to fresh address.\n'
                    'Shanghai block, no transactions, one withdrawal {address=FRESH_ADDR, amount=0}.\n'
                    'Block stateRoot = empty trie (what geth/erigon/besu/ethrex compute).\n'
                    '\n'
                    'geth:   AddBalance(A,0) creates obj; IntermediateRoot Finalise(true) clears it → ACCEPT\n'
                    'erigon: same → ACCEPT\n'
                    'besu:   getOrCreate(A)+incrementBalance(0); clearAccountsThatAreEmpty() → ACCEPT\n'
                    'ethrex: filter(amount>0) skips → ACCEPT\n'
                    'nethermind: AddToBalanceAndCreateIfNotExists(A,0) persists empty account\n'
                    '            → stateRoot ≠ empty_trie → block rejected as invalid → FAIL\n'
                    '\n'
                    'Divergence: nethermind retains empty account at withdrawal address;\n'
                    'all other clients have no account there.\n'
                    'State-root mismatch → 4-vs-1 split.'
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
                'nonce':           '0x0000000000000000',
                'baseFeePerGas':   '0x07',
                'withdrawalsRoot': EMPTY_ROOT,
                'hash':            SHANGHAI_GENESIS_HASH,
            },
            'genesisRLP': SHANGHAI_GENESIS_RLP,
            # Block 1 is valid — no expectException.
            # Clients that compute the correct empty stateRoot accept it.
            # Nethermind computes a non-empty stateRoot (empty account persists)
            # → block header stateRoot mismatch → nethermind rejects → test FAILS for nethermind.
            'lastblockhash': BLOCK1_HASH,
            'blocks': [{
                'rlp': BLOCK1_RLP,
                'blockHeader': {
                    'parentHash':      SHANGHAI_GENESIS_HASH,
                    'uncleHash':       EMPTY_UNCLE,
                    'coinbase':        COINBASE,
                    'stateRoot':       EMPTY_ROOT,  # ← empty — what majority computes
                    'transactionsTrie': EMPTY_ROOT,
                    'receiptTrie':     EMPTY_ROOT,
                    'bloom':           ZERO_BLOOM,
                    'difficulty':      '0x00',
                    'number':          '0x01',
                    'gasLimit':        hex(GAS_LIMIT),
                    'gasUsed':         '0x00',
                    'timestamp':       '0x01',
                    'extraData':       '0x',
                    'mixHash':         ZERO_HASH,
                    'nonce':           '0x0000000000000000',
                    'baseFeePerGas':   '0x07',
                    'withdrawalsRoot': WITHDRAWALS_ROOT,
                    'hash':            BLOCK1_HASH,
                },
                'transactions': [],
                'uncleHeaders': [],
                'withdrawals': [{
                    'index':          '0x0',
                    'validatorIndex': '0x0',
                    'address':        FRESH_ADDR,
                    'amount':         '0x0',  # ← zero amount: the divergence trigger
                }],
            }],
            'postState': {},  # empty — no account created (majority view)
        }
    }


if __name__ == '__main__':
    print(json.dumps(build_fixture(), indent=2))
