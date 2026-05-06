#!/usr/bin/env python3
"""
Item #89 T3.1 — second overflow regime state test.

Sets excess_blob_gas = 900_000_000 and executes a BLOBBASEFEE opcode.
Each client computes fake_exponential differently, producing different
BLOBBASEFEE values which are stored in slot 0 of the test contract.

From second_overflow.go:
  geth/besu:   BLOBBASEFEE = 0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d
               (BigInt result truncated to low 256 bits)
  erigon:      ERROR at i=81 (MulOverflow) → tx REVERTS → slot 0 = 0x00
  nethermind:  BLOBBASEFEE = 0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff
               (MaxValue saturation)
  revm:        BLOBBASEFEE = 0xd445cbfc21621cb978e07
               (u128 wrap → garbage)
  ethrex:      ERROR (checked_mul None) → tx REVERTS → slot 0 = 0x00

State test uses network "Prague" and excessBlobGas = 0x35A4E900 (= 900,000,000).
No single "correct" post-state — the test documents the divergence.
"""

import hashlib, json

SENDER  = '0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b'
SENDER_KEY = '0x45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8'
CONTRACT = '0x1000000000000000000000000000000000001000'
EXCESS_BLOB_GAS = 900_000_000  # = 0x35A4E900

# Contract bytecode: BLOBBASEFEE (0x4a) PUSH0 (0x5f) SSTORE (0x55) STOP (0x00)
# Stores BLOBBASEFEE in slot 0.
CONTRACT_CODE = '0x4a5f5500'

# Values from second_overflow.go
GETH_BESU_VALUE    = '0xbf447c231d3966223fc93f907b66ec3bdb431c0cb76e7fcb23c94e228091689d'
NETHERMIND_VALUE   = '0xffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff'
REVM_VALUE         = '0x000000000000000000000000000000000000000000d445cbfc21621cb978e07'
ERIGON_ETHREX_VALUE = '0x0000000000000000000000000000000000000000000000000000000000000000'  # reverts

def sha256_empty():
    return '0x' + hashlib.sha256(b'').hexdigest()

fixture = {
    'item89_T3_1_second_overflow_regime_BLOBBASEFEE': {
        '_info': {
            'comment': (
                'Item #89 T3.1 — second overflow regime in fake_exponential.\n'
                'excess_blob_gas = 900_000_000 (second regime where U256-arithmetic\n'
                'clients diverge from BigInt clients).\n'
                '\n'
                'Contract: BLOBBASEFEE(0x4a) PUSH0(0x5f) SSTORE(0x55) STOP(0x00)\n'
                'Stores BLOBBASEFEE result in slot 0.\n'
                '\n'
                '4-way divergence (from second_overflow.go):\n'
                '  geth/besu:   slot[0] = 0xbf447c...89d (BigInt truncated to 256 bits)\n'
                '  erigon:      slot[0] = 0x0 (MulOverflow at i=81 → tx reverts)\n'
                '  nethermind:  slot[0] = 0xffff...ffff (UInt256.MaxValue saturation)\n'
                '  revm/reth:   slot[0] = 0xd445cbfc...e07 (u128 wrap, same class as #45b)\n'
                '  ethrex:      slot[0] = 0x0 (checked_mul None → tx reverts)\n'
                '\n'
                'Reachability: requires sustained ~3 hours of 9-blob blocks on mainnet\n'
                'to reach 900M excess_blob_gas. Easily constructed in a state test.'
            ),
        },
        'env': {
            'currentCoinbase':    '0x2adc25665018aa1fe0e6bc666dac8fc2697ff9ba',
            'currentGasLimit':    '0x2fefd8',
            'currentNumber':      '0x01',
            'currentTimestamp':   '0x01',
            'currentDifficulty':  '0x020000',
            'currentRandom':      '0x0000000000000000000000000000000000000000000000000000000000020000',
            'currentBaseFee':     '0x0a',
            'currentExcessBlobGas': hex(EXCESS_BLOB_GAS),  # 0x35A4E900
            'currentBeaconRoot': '0x0000000000000000000000000000000000000000000000000000000000000000',
        },
        'pre': {
            SENDER: {
                'balance': '0x100000000000000000',
                'nonce':   '0x00',
                'code':    '0x',
                'storage': {},
            },
            CONTRACT: {
                'balance': '0x00',
                'nonce':   '0x01',
                'code':    CONTRACT_CODE,
                'storage': {},
            },
        },
        'transaction': {
            'nonce':    '0x00',
            'gasPrice': '0x0a',
            'gasLimit': ['0x061a80'],
            'to':       CONTRACT,
            'value':    ['0x00'],
            'data':     ['0x'],
            'secretKey': SENDER_KEY,
        },
        'post': {
            'Prague': [
                {
                    # Hash matches geth (BigInt, correct) and besu.
                    # erigon FAILS: FakeExponential overflow → tx error → different root.
                    # revme  FAILS: u128 wrap → different BLOBBASEFEE stored → different root.
                    # nethermind: UInt256.MaxValue stored → different root (TBD).
                    # ethrex FAILS: checked_mul None → tx error → different root.
                    'hash':    '0x08efac36bc1892bdd06efe7b635d8a4d0edbee4dfc89862d88f437e44f74e933',
                    'logs':    '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347',
                    'indexes': {'data': 0, 'gas': 0, 'value': 0},
                    '_divergence': {
                        'geth':        'PASS  — 0x08efac... (BigInt truncated to 256 bits)',
                        'besu':        'PASS  — 0x08efac... (BigInteger, same as geth)',
                        'revme/reth':  'FAIL  — 0x065a85... (u128 wrap → different slot[0])',
                        'erigon':      'FAIL  — error (FakeExponential overflow at i=81)',
                        'ethrex':      'FAIL  — error (checked_mul None)',
                        'nethermind':  'FAIL  — UInt256.MaxValue stored → different root',
                    },
                }
            ]
        }
    }
}

if __name__ == '__main__':
    print(json.dumps(fixture, indent=2))
    import sys
    print(f'\nexcess_blob_gas hex: {hex(EXCESS_BLOB_GAS)}', file=sys.stderr)
