#!/usr/bin/env python3
"""
Item #107 — geth empty-code pre-check gap for EIP-7002/7251 system calls.

A Prague block where the 7002 and 7251 system contracts have no code deployed
(empty pre-state). The block's requestsHash = sha256("") = empty requests.

geth (`processRequestsSystemCall`, state_processor.go:313):
  No empty-code pre-check. Calls addr regardless → EVM returns empty bytes
  (no code) → treats as "no requests" → requestsHash = sha256("") matches
  block header → ACCEPT.

erigon (eip7002.go:30-36):
  if codeSize == 0 → "[EIP-7002] Syscall failure: Empty Code" → REJECT.

besu (via SystemCallProcessor):
  Checks code before calling → empty → throws → REJECT.

nethermind (ExecutionRequestProcessor.cs):
  state.HasCode(contractAddress) guard → false → REJECT.

ethrex (generic_system_contract_levm, PRAGUE_SYSTEM_CONTRACTS):
  Empty-code precheck → returns error → REJECT.

Expected test results:
  geth:       FAIL  (accepts block that should be rejected)
  erigon:     PASS  (rejects: empty-code at 7002 contract)
  besu:       PASS  (rejects: system call fails)
  nethermind: PASS  (rejects: HasCode=false)
  ethrex:     PASS  (rejects: empty-code precheck)
  revme:      PASS  (harness rejects)

→ 1-vs-4 split (or 1-vs-5 with reth).

Values from block_hash.go (run from go-ethereum/).
"""

import json

# Constants
EMPTY_ROOT    = '0x56e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421'
EMPTY_UNCLE   = '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347'
ZERO_HASH     = '0x' + '00' * 32
ZERO_BLOOM    = '0x' + '00' * 256
COINBASE      = '0x0000000000000000000000000000000000000000'
GAS_LIMIT     = 0x43b5fc0
REQUESTS_HASH = '0xe3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'  # sha256("")

# From block_hash.go
GENESIS_HASH = '0x13c1868757014c0ba9741ac48f96bbcda6535947b22f76362530423b66c4d605'
GENESIS_RLP  = '0xf9025df90257a00000000000000000000000000000000000000000000000000000000000000000a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000808084043b5fc0808000a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000a0e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855c0c0c0'
BLOCK1_HASH  = '0x4acbb7789406139fa12be4d0c65dfedfca12d721bf99ce592c345c300ff3b65a'
BLOCK1_RLP   = '0xf9025df90257a013c1868757014c0ba9741ac48f96bbcda6535947b22f76362530423b66c4d605a01dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347940000000000000000000000000000000000000000a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b421b9010000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000800184043b5fc0800180a0000000000000000000000000000000000000000000000000000000000000000088000000000000000007a056e81f171bcc55a6ff8345e692c0f86e5b48e01b996cadc001622fb5e363b4218080a00000000000000000000000000000000000000000000000000000000000000000a0e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855c0c0c0'

# System contract addresses (from params/protocol_params.go)
WITHDRAWAL_QUEUE     = '0x00000961ef480eb55e80d19ad83579a64c007002'
CONSOLIDATION_QUEUE  = '0x0000bbddc7ce488642fb579f8b00f3a590007251'


def build_fixture():
    return {
        'item107_prague_empty_system_contracts_empty_code_check': {
            '_info': {
                'comment': (
                    'Item #107 — geth empty-code pre-check gap in processRequestsSystemCall.\n'
                    '\n'
                    'Prague block where the EIP-7002 and EIP-7251 system contracts have no\n'
                    'code (empty pre-state). requestsHash = sha256("") = empty requests.\n'
                    '\n'
                    'geth (state_processor.go:313):  no empty-code pre-check → Call returns\n'
                    '  empty bytes → treats as "no requests" → requestsHash matches → ACCEPT\n'
                    'erigon (eip7002.go:30-36):  if codeSize == 0 → error → REJECT\n'
                    'besu:  SystemCallProcessor empty-code check → REJECT\n'
                    'nethermind:  HasCode(contractAddress) == false → REJECT\n'
                    'ethrex:  PRAGUE_SYSTEM_CONTRACTS empty-code precheck → REJECT\n'
                    '\n'
                    '→ 1-vs-4 split (geth uniquely permissive). Reachability D.\n'
                    '\n'
                    'System contracts not in pre-state:\n'
                    f'  7002 (WithdrawalQueue):    {WITHDRAWAL_QUEUE}\n'
                    f'  7251 (ConsolidationQueue): {CONSOLIDATION_QUEUE}\n'
                    '\n'
                    'NOTE: expectException is set so that strict clients PASS (reject block)\n'
                    'and geth FAILS (accepts block that should be rejected).'
                ),
                'fixture-format': 'blockchain_test',
            },
            'network': 'Prague',
            'sealEngine': 'NoProof',
            # Empty pre-state: system contracts 7002 and 7251 NOT deployed.
            # Any client with an empty-code pre-check will reject the block.
            'pre': {},
            'genesisBlockHeader': {
                'parentHash':            ZERO_HASH,
                'uncleHash':             EMPTY_UNCLE,
                'coinbase':              COINBASE,
                'stateRoot':             EMPTY_ROOT,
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
            'lastblockhash': GENESIS_HASH,
            'blocks': [{
                'rlp': BLOCK1_RLP,
                # expectException: strict clients PASS (reject); geth FAILS (accepts).
                'expectException': 'BlockException.SYSTEM_CONTRACT_EMPTY',
                'rlp_decoded': {
                    'blockHeader': {
                        'parentHash':            GENESIS_HASH,
                        'uncleHash':             EMPTY_UNCLE,
                        'coinbase':              COINBASE,
                        'stateRoot':             EMPTY_ROOT,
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
