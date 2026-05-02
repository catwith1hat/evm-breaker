#!/usr/bin/env python3
"""
Item #96 T2.1 (corrected) — pre-existing empty account + zero-amount withdrawal.

The REAL divergence: ethrex's filter(amount > 0) skips zero-amount withdrawals
entirely, so a pre-existing empty account is NEVER TOUCHED by the withdrawal.
Other clients touch it, triggering EIP-161 deletion.

Scenario:
  Genesis pre-state: account A = {nonce:0, balance:0, code:0x} (explicitly empty)
  Block 1: withdrawal {A, amount=0}, no transactions.

  geth/erigon: AddBalance(A,0) creates dirty obj; IntermediateRoot Finalise(true)
               sees A.isEmpty → deletes A → stateRoot = empty trie
  besu:        getOrCreate(A) + incrementBalance(0) + clearAccountsThatAreEmpty() → A deleted
  nethermind:  AddToBalance(A,0) → ChangeType.Update; Commit: IsEip158&&IsEmpty → SetState(null) → A deleted
  ethrex:      filter(amount>0) SKIPS A entirely → A never touched → NOT deleted
               → stateRoot = genesis stateRoot (A still in trie)
  revme:       likely same as geth → A deleted

Test (block1.stateRoot = empty trie = majority view):
  geth/erigon/besu/nethermind/revme: compute empty stateRoot → ACCEPT block → PASS
  ethrex: computes genesis stateRoot (A still there) ≠ empty → state root mismatch → REJECT → FAIL

Key distinction vs fresh-address case (which showed no divergence):
  - Fresh address (T2.1 v1): all clients handle the zero-amount withdrawal and end up with
    no account (EIP-161 clears any empty account created by the withdrawal itself)
  - Pre-existing empty account (this test): ethrex NEVER TOUCHES A, so EIP-161
    never fires for A → A remains; other clients touch A → EIP-161 deletes A.
"""

import json

# ---------------------------------------------------------------------------
# Constants from block_hashes_v2.go
# ---------------------------------------------------------------------------
GENESIS_STATE_ROOT = '0x5d1399a956ed1353ce63c85e7dfea14c6687ae86f564da6f8508f39796620264'
GENESIS_HASH       = '0x051866fd4b282648dfc8e01e1ac33ac5d336b82c9505320755d85286f0c26c1f'
GENESIS_RLP        = '0xf90219f90213a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a05d1399a956ed1353ce63c85e7dfea14c6687ae86f564da6f8508f39796620264a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421c0c0c0'
WITHDRAWALS_ROOT   = '0xbb60cacfb714ac67b2c1d5e3c2c86dd49c9fd2d9ec48b03e0209ba392d874ba9'
BLOCK1_HASH        = '0x77552c2d7784aed9e88ab748a7725bd9a4326d76c39c948232ad878fb4e3dd06'
BLOCK1_RLP         = '0xf90232f90213a0051866fd4b282648dfc8e01e1ac33ac5d336b82c9505320755d85286f0c26c1fa01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000800184043b5fc0800180a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a0bb60cacfb714ac67b2c1d5e3c2c86dd49c9fd2d9ec48b03e0209ba392d874ba9c0c0d9d8808094b94f5374fce5edbc8e2a8697c15331677e6ebf0b80'
EMPTY_ADDR         = '0xb94f5374fce5edbc8e2a8697c15331677e6ebf0b'

EMPTY_ROOT  = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH   = '0x' + '00'*32
ZERO_BLOOM  = '0x' + '00'*256
COINBASE    = '0x0000000000000000000000000000000000000000'
GAS_LIMIT   = 0x43b5fc0
EMPTY_KECCAK = '0xc5d2460186f7233c927e7db2dcc703c0e500b653ca82273b7bfad8045d85a470'  # keccak("")


def build_fixture():
    return {
        'item96_T2_1_preexisting_empty_account_zero_withdrawal': {
            '_info': {
                'comment': (
                    'Item #96 T2.1 (corrected) — pre-existing empty account + zero-amount withdrawal.\n'
                    '\n'
                    'Genesis pre-state: account A = {nonce:0, balance:0, code:0x} (empty, but present).\n'
                    'Block 1: zero-amount withdrawal to A ({A, amount=0}).\n'
                    'Block 1 stateRoot = empty trie (what geth/erigon/besu/nethermind compute).\n'
                    '\n'
                    'geth/erigon:  AddBalance(A,0) touches A; Finalise(IsEip158=true): A.isEmpty → deleted → ACCEPT\n'
                    'besu:         getOrCreate+incrementBalance(0)+clearAccountsThatAreEmpty → A deleted → ACCEPT\n'
                    'nethermind:   AddToBalance(A,0) → Touch/Update; Commit: IsEip158&&IsEmpty → SetState(null) → ACCEPT\n'
                    'ethrex:       filter(amount>0) SKIPS A — never touched, never EIP-161 fired → A remains\n'
                    '              → computes genesis stateRoot (A still there) ≠ empty trie → REJECT → FAIL\n'
                    'revme:        likely same as geth → A deleted → ACCEPT\n'
                    '\n'
                    'Note: the fresh-address case (T2.1 v1) showed NO divergence — all clients handle\n'
                    'EIP-161 clearing of newly-created empty accounts. This test targets the case\n'
                    'where A is PRE-EXISTING and ethrex never touches it to trigger EIP-161.'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Shanghai',
            'sealEngine': 'NoProof',
            'pre': {
                EMPTY_ADDR: {
                    'balance': '0x00',
                    'nonce':   '0x00',
                    'code':    '0x',
                    'storage': {},
                },
            },
            'genesisBlockHeader': {
                'parentHash':      ZERO_HASH,
                'uncleHash':       EMPTY_UNCLE,
                'coinbase':        COINBASE,
                'stateRoot':       GENESIS_STATE_ROOT,  # includes empty account A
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
                'hash':            GENESIS_HASH,
            },
            'genesisRLP': GENESIS_RLP,
            # Block 1: valid, no expectException.
            # Majority (geth/erigon/besu/nethermind/revme) compute empty stateRoot → PASS.
            # Ethrex computes stateRoot = GENESIS_STATE_ROOT (A not deleted) → mismatch → FAIL.
            'lastblockhash': BLOCK1_HASH,
            'blocks': [{
                'rlp': BLOCK1_RLP,
                'blockHeader': {
                    'parentHash':      GENESIS_HASH,
                    'uncleHash':       EMPTY_UNCLE,
                    'coinbase':        COINBASE,
                    'stateRoot':       EMPTY_ROOT,    # A deleted — majority view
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
                    'address':        EMPTY_ADDR,
                    'amount':         '0x0',   # zero amount → ethrex skips
                }],
            }],
            'postState': {},  # A deleted in majority's view
        }
    }


if __name__ == '__main__':
    print(json.dumps(build_fixture(), indent=2))
