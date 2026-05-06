#!/usr/bin/env python3
"""
Item #86 — EIP-4788 besu halt-on-revert divergence.

A Cancun block where the EIP-4788 beacon root contract (0x000F3df...)
is deployed with REVERT (0xFD) bytecode. Any Cancun+ block triggers the
4788 system call → contract REVERTS.

Error-handling divergence:
  besu:   RuntimeException propagates → block REJECTED (strict)
  geth:   _, _, _ = evm.Call(...) — error SILENTLY IGNORED → ACCEPT
  erigon: log.Warn(...) — logs and continues → ACCEPT
  nethermind: return value not inspected → ACCEPT
  ethrex: generic_system_contract_levm returns Ok on revert (4788 not in
          PRAGUE_SYSTEM_CONTRACTS) → ACCEPT
  revme:  harness-dependent → likely ACCEPT

Expected results (expectException set):
  besu:       PASS (correctly rejects)
  geth/erigon/nethermind/ethrex/revme: FAIL (accepts when test expects rejection)

→ 1-vs-5 split (besu strict, all others tolerant on 4788 revert).
"""

import json

EMPTY_ROOT  = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH   = '0x' + '00'*32
ZERO_BLOOM  = '0x' + '00'*256
COINBASE    = '0x0000000000000000000000000000000000000000'
GAS_LIMIT   = 0x43b5fc0

BEACON_ROOTS_ADDR  = '0x000f3df6d732807ef1319fb7b8bb8522d0beac02'
REVERT_CODE_HASH   = '0xd03d757462cd3c828bf24d0fbdebc852dae2b8a808805773442109c615167140'

# From genesis_hash.go
STATE_ROOT   = '0x4730803f3afb64e4a1ef69d8704f5266b326d7feb250edf286ddfc9e41ad3c2b'
GENESIS_HASH = '0x3397f8b85a36de28d78526c1649fbed28ec0c057fc95dda65a10f411e6dea347'
GENESIS_RLP  = '0xf9023cf90236a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a04730803f3afb64e4a1ef69d8704f5266b326d7feb250edf286ddfc9e41ad3c2ba056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000c0c0c0'
BLOCK1_HASH  = '0x8e0ae0f22229bc391b31461df946fcb79904f82d590135fbfc7daf4bc19bf1b0'
BLOCK1_RLP   = '0xf9023cf90236a03397f8b85a36de28d78526c1649fbed28ec0c057fc95dda65a10f411e6dea347a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a04730803f3afb64e4a1ef69d8704f5266b326d7feb250edf286ddfc9e41ad3c2ba056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000800184043b5fc0800180a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000c0c0c0'


def build_fixture():
    return {
        'item86_cancun_4788_revert_halt_handling': {
            '_info': {
                'comment': (
                    'Item #86 — EIP-4788 besu halt-on-revert divergence.\n'
                    '\n'
                    f'Pre-state: beacon root contract ({BEACON_ROOTS_ADDR}) has\n'
                    'REVERT (0xFD) bytecode instead of canonical EIP-4788 code.\n'
                    'Block 1: minimal Cancun block triggers the EIP-4788 system call.\n'
                    'Contract reverts → divergent handling:\n'
                    '\n'
                    'STRICT (reject on revert) — test PASSES:\n'
                    '  besu:      RuntimeException propagates → CRASHES test runner\n'
                    '  revme/reth: harness rejects → PASS\n'
                    '\n'
                    'TOLERANT (silently ignore revert) — test FAILS:\n'
                    '  geth:   _, _, _ = evm.Call(...) silently ignores → ACCEPT\n'
                    '  erigon: log.Warn() + continues → ACCEPT\n'
                    '  ethrex: report.result not inspected for 4788 → ACCEPT\n'
                    '\n'
                    'Live results (2026-05-02):\n'
                    '  geth:   FAIL (accepts)\n'
                    '  erigon: FAIL (accepts)\n'
                    '  ethrex: FAIL (accepts)\n'
                    '  revme:  PASS (reth strict)\n'
                    '  besu:   CRASH (RuntimeException unhandled by test runner)\n'
                    '\n'
                    '→ 3-vs-2 split: geth/erigon/ethrex tolerant; besu/reth strict.\n'
                    '  Original audit predicted besu-only strict (1-vs-5); revme/reth\n'
                    '  also turned out strict via reth harness.'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Cancun',
            'sealEngine': 'NoProof',
            'pre': {
                # 4788 contract with REVERT (0xFD) bytecode.
                # nonce=1: deployed contract convention.
                BEACON_ROOTS_ADDR: {
                    'balance': '0x00',
                    'nonce':   '0x01',
                    'code':    '0xfd',   # REVERT opcode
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
                'hash':                  GENESIS_HASH,
            },
            'genesisRLP': GENESIS_RLP,
            'lastblockhash': GENESIS_HASH,
            'blocks': [{
                'rlp': BLOCK1_RLP,
                # expectException: besu PASSES (rejects), others FAIL (accept).
                'expectException': 'BlockException.SYSTEM_CONTRACT_CALL_FAILED',
                'rlp_decoded': {
                    'blockHeader': {
                        'parentHash':            GENESIS_HASH,
                        'uncleHash':             EMPTY_UNCLE,
                        'coinbase':              COINBASE,
                        'stateRoot':             STATE_ROOT,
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
