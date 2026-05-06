#!/usr/bin/env python3
"""
Item #90 — EIP-2935 syscall-revert divergence.

A Prague block where the EIP-2935 history storage contract (0x0000F908...)
has REVERT (0xFD) bytecode. Any Prague block triggers ProcessParentBlockHash
→ system call to the 2935 contract → REVERT.

Client behaviors (from items/090/README.md):
  geth:        _, _, err := evm.Call(...); if err != nil { panic(err) }
               → PANICS → test runner crashes/fails → FAIL (accepts accidentally)
  erigon:      direct state write bypasses EVM → revert irrelevant → ACCEPT → FAIL
  nethermind:  direct state write bypasses EVM → revert irrelevant → ACCEPT → FAIL
  besu:        RuntimeException from SystemCallProcessor → block REJECTED → PASS
  ethrex:      tolerant for 2935 (not in PRAGUE_SYSTEM_CONTRACTS) → ACCEPT → FAIL
  revme/reth:  harness-dependent (may be strict like 4788 case)

expectException set: besu PASSES; others FAIL (accept).
"""

import json

EMPTY_ROOT  = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH   = '0x' + '00'*32
ZERO_BLOOM  = '0x' + '00'*256
COINBASE    = '0x0000000000000000000000000000000000000000'
GAS_LIMIT   = 0x43b5fc0
REQUESTS_HASH = '0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'

HISTORY_STORAGE = '0x0000f90827f1c53a10cb7a02335b175320002935'

# From genesis_hash.go
STATE_ROOT   = '0xa582e14c1817273e8186de49d5fd4994c5e6d671647210a9ca6bb9d23025113e'
GENESIS_HASH = '0xe8936fc6eb3099e3e41d47784cad7356d21e6251ac0a7bc0879cc9ba1694f6f5'
GENESIS_RLP  = '0xf9025df90257a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a0a582e14c1817273e8186de49d5fd4994c5e6d671647210a9ca6bb9d23025113ea056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000a0e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855c0c0c0'
# Scenario B: block1.stateRoot = erigon's expected (after direct write).
# erigon ACCEPTS (direct write succeeds, stateRoot matches),
# geth PANICS (EVM call reverts → panic),
# besu CRASHES (RuntimeException).
ERIGON_STATE_ROOT = '0xe690695be79221e2b678f0ed3a5fbd412c299633bb94518964e7b9bb0673f504'
BLOCK1_HASH  = '0x460e32fbd836c4c1730f7ad2b0d2afc85e560af316562bf1785ec1648339d0bb'
BLOCK1_RLP   = '0xf9025df90257a0e8936fc6eb3099e3e41d47784cad7356d21e6251ac0a7bc0879cc9ba1694f6f5a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a0e690695be79221e2b678f0ed3a5fbd412c299633bb94518964e7b9bb0673f504a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000800184043b5fc0800180a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000a0e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855c0c0c0'


def build_fixture():
    return {
        'item90_prague_2935_revert_syscall': {
            '_info': {
                'comment': (
                    'Item #90 — EIP-2935 syscall-revert divergence.\n'
                    '\n'
                    f'Pre-state: history storage contract ({HISTORY_STORAGE}) has\n'
                    'REVERT (0xFD) bytecode instead of canonical EIP-2935 code.\n'
                    'Block 1: minimal Prague block triggers ProcessParentBlockHash.\n'
                    'Contract reverts → divergent handling:\n'
                    '\n'
                    'geth (state_processor.go:291-293):\n'
                    '  _, _, err := evm.Call(...)\n'
                    '  if err != nil { panic(err) } ← PANICS\n'
                    '  → test runner crashes → FAIL\n'
                    '\n'
                    'SCENARIO B: block1.stateRoot = erigon computed state (after direct write).\n'
                    'This isolates the geth-vs-erigon divergence:\n'
                    '\n'
                    'geth:   panic("stack underflow") ← process CRASHES (exit 2)\n'
                    'erigon: direct write (eip2935.go:StoreBlockHashesEip2935) →\n'
                    '        stateRoot matches → ACCEPT → FAIL\n'
                    'nethermind: direct write → ACCEPT → FAIL\n'
                    'ethrex: behavior to be confirmed (likely ACCEPT → FAIL)\n'
                    'besu:   RuntimeException → block REJECTED → PASS\n'
                    'revme/reth: PASS (harness strict)\n'
                    '\n'
                    'Live results (2026-05-02) with stateRoot = erigon computed:\n'
                    '  erigon:     FAIL (accepts — direct write, stateRoot matches)\n'
                    '  nethermind: CRASH (accepts w/ differences — direct write)\n'
                    '  geth:       CRASH (panic: stack underflow)\n'
                    '  besu:       CRASH (RuntimeException: System call halted)\n'
                    '  revme/reth: PASS (rejects)\n'
                    '  ethrex:     PASS (rejects)\n'
                    '\n'
                    'Key: erigon+nethermind uniquely ACCEPT (EVM bypassed),\n'
                    'while geth+besu CRASH (EVM called → REVERT propagates fatally).'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Prague',
            'sealEngine': 'NoProof',
            'pre': {
                HISTORY_STORAGE: {
                    'balance': '0x00',
                    'nonce':   '0x01',
                    'code':    '0xfd',  # REVERT opcode
                    'storage': {},
                },
            },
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
                'nonce':                 '0x0000000000000000',
                'baseFeePerGas':         '0x07',
                'withdrawalsRoot':       EMPTY_ROOT,
                'blobGasUsed':           '0x00',
                'excessBlobGas':         '0x00',
                'parentBeaconBlockRoot': ZERO_HASH,
                'requestsHash':          REQUESTS_HASH,
                'hash':                  GENESIS_HASH,
            },
            'genesisRLP': GENESIS_RLP,
            'lastblockhash': GENESIS_HASH,  # block 1 expected to fail; genesis is last valid
            'blocks': [{
                'rlp': BLOCK1_RLP,
                'expectException': 'BlockException.SYSTEM_CONTRACT_CALL_FAILED',
                'rlp_decoded': {
                    'blockHeader': {
                        'parentHash':            GENESIS_HASH,
                        'uncleHash':             EMPTY_UNCLE,
                        'coinbase':              COINBASE,
                        'stateRoot':             ERIGON_STATE_ROOT,  # erigon direct-write result
                        'transactionsTrie':      EMPTY_ROOT,
                        'receiptTrie':           EMPTY_ROOT,
                        'bloom':                 ZERO_BLOOM,
                        'difficulty':            '0x00',
                        'number':                '0x01',
                        'gasLimit':              hex(GAS_LIMIT),
                        'gasUsed':               '0x00',
                        'timestamp':             '0x01',
                        'extraData':             '0x',
                        'mixHash':               ZERO_HASH,
                        'nonce':                 '0x0000000000000000',
                        'baseFeePerGas':         '0x07',
                        'withdrawalsRoot':       EMPTY_ROOT,
                        'blobGasUsed':           '0x00',
                        'excessBlobGas':         '0x00',
                        'parentBeaconBlockRoot': ZERO_HASH,
                        'requestsHash':          REQUESTS_HASH,
                        'hash':                  BLOCK1_HASH,
                    },
                    'transactions': [],
                    'uncleHeaders': [],
                    'withdrawals': [],
                },
            }],
            'postState': {},
        }
    }


if __name__ == '__main__':
    print(json.dumps(build_fixture(), indent=2))
