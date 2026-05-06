#!/usr/bin/env python3
"""
Item #87 — MODEXP mod_len=0 fixture.

Probe: MODEXP with base_len=32, exp_len=32, mod_len=0.
Spec: output is empty bytes (length = mod_len = 0).

All six clients with verifiable source code return empty bytes for this input.
The open question is whether besu-native JNI (LibArithmetic.modexp_precompiled)
and revm's aurora_engine_modexp library return Ok(empty) or Err on empty modulus —
the former produces a clean empty output; the latter halts the precompile call
and reverts the transaction.

This fixture runs the MODEXP precompile (address 0x05) and stores the RETURNDATASIZE
in slot 0. Expected for all clients with correct handling: slot[0] = 0 (empty output).
If a client returns Err from the precompile, the CALL to 0x05 succeeds but returns
empty anyway (failed precompile call returns success with empty data in EVM spec), so
slot[0] = 0 either way for Err path too. Alternative: check for OOG or revert.

State test with a contract that:
  1. CALLs MODEXP precompile (0x05) with mod_len=0 input
  2. Stores RETURNDATASIZE in slot 0 (should be 0)
  3. Stores the success/fail flag in slot 1 (1 = success, 0 = precompile failed)
"""

import hashlib, json

SENDER  = '0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b'
SENDER_KEY = '0x45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8'
CONTRACT = '0x1000000000000000000000000000000000001000'

# MODEXP input: base_len=32, exp_len=32, mod_len=0, base=nonzero, exp=1
MODEXP_INPUT = (
    '0' * 64 +  # base_len = 0 (32 bytes)
    '00000000000000000000000000000000000000000000000000000000' + '00000020' +  # 32
    '00000000000000000000000000000000000000000000000000000000' + '00000020' +  # 32
    '00000000000000000000000000000000000000000000000000000000' + '00000000' +  # mod_len=0
    '0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20' +  # base
    '0000000000000000000000000000000000000000000000000000000000000001'   # exp=1
)

# Contract bytecode (assembled manually):
# Purpose: CALL 0x05 (MODEXP) with mod_len=0 input, store RETURNDATASIZE and success flag.
#
# Bytecode plan:
#   PUSH calldata to memory
#   CALL 0x05 with that calldata
#   RETURNDATASIZE → SSTORE slot 0  (should be 0 for mod_len=0)
#   success → SSTORE slot 1         (1 = call succeeded, 0 = failed)
#   STOP
#
# Simplified: use a minimal contract that just calls MODEXP and stores returndatasize.
# Bytecode: PUSH1 0 DUP1 DUP1 DUP1   (retSize=0, retOff=0, argsSize=0, argsOff=0)
# ... then set argsSize and push calldata to memory first.
#
# Actually use a simpler approach: store the calldata in memory using CALLDATACOPY,
# then CALL 0x05 with it.
# This contract expects the calldata to contain the MODEXP input.
#
# Bytecode (calling convention: tx sends MODEXP input as calldata to this contract):
# CALLDATASIZE PUSH1 0 PUSH1 0 CALLDATACOPY  -- copy all calldata to memory[0:]
# PUSH1 0   -- retSize=0
# PUSH1 0   -- retOff=0
# CALLDATASIZE  -- argsSize
# PUSH1 0   -- argsOff
# PUSH1 0   -- value=0
# PUSH1 0x05  -- MODEXP address
# PUSH4 0x00FFFFFF  -- gas
# CALL
# RETURNDATASIZE  -- size of output (should be 0 for mod_len=0)
# PUSH1 0   -- slot 0
# SSTORE    -- store RETURNDATASIZE in slot 0
# PUSH1 1   -- slot 1
# SSTORE    -- store CALL success in slot 1
# STOP
CONTRACT_CODE = (
    '36'       # CALLDATASIZE
    '60 00'    # PUSH1 0
    '60 00'    # PUSH1 0
    '37'       # CALLDATACOPY
    '60 00'    # PUSH1 0 (retSize)
    '60 00'    # PUSH1 0 (retOff)
    '36'       # CALLDATASIZE (argsSize)
    '60 00'    # PUSH1 0 (argsOff)
    '60 00'    # PUSH1 0 (value)
    '60 05'    # PUSH1 0x05 (MODEXP)
    '63 00 FF FF FF'  # PUSH4 gas
    'F1'       # CALL
    '3D'       # RETURNDATASIZE
    '60 00'    # PUSH1 0
    '55'       # SSTORE (slot 0 = RETURNDATASIZE)
    '60 01'    # PUSH1 1
    '55'       # SSTORE (slot 1 = CALL success/fail)
    '00'       # STOP
).replace(' ', '')

# Transaction calldata = the MODEXP input
CALLDATA = '0x' + (
    '00000000000000000000000000000000000000000000000000000000' + '00000020' +  # base_len=32
    '00000000000000000000000000000000000000000000000000000000' + '00000020' +  # exp_len=32
    '00000000000000000000000000000000000000000000000000000000' + '00000000' +  # mod_len=0
    '0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20' +  # base (32 bytes)
    '0000000000000000000000000000000000000000000000000000000000000001'   # exp=1 (32 bytes)
)

fixture = {
    'item87_modexp_mod_len_zero_T1': {
        '_info': {
            'comment': (
                'Item #87 T1: MODEXP with mod_len=0, base_len=32, exp_len=32.\n'
                'Spec: output = empty bytes (length = mod_len = 0).\n'
                '\n'
                'Expected: all clients return slot[0]=0 (RETURNDATASIZE=0), slot[1]=1 (CALL success).\n'
                '\n'
                'Divergence risk (besu-native + revm-aurora-engine):\n'
                '  If LibArithmetic.modexp_precompiled or aurora_engine_modexp returns Err\n'
                '  on empty modulus, the CALL to 0x05 returns success=0 (failure) → slot[1]=0.\n'
                '  All verified-source clients (geth/erigon/nethermind/ethrex/besu-default)\n'
                '  return Ok(empty) → slot[1]=1.\n'
                '\n'
                'If slot[1]=1 and slot[0]=0 for all clients: no divergence.\n'
                'If any client shows slot[1]=0: precompile Err → divergence confirmed.'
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
            'currentExcessBlobGas': '0x00',
            'currentBeaconRoot':  '0x0000000000000000000000000000000000000000000000000000000000000000',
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
                'code':    '0x' + CONTRACT_CODE,
                'storage': {},
            },
        },
        'transaction': {
            'nonce':    '0x00',
            'gasPrice': '0x0a',
            'gasLimit': ['0x061a80'],
            'to':       CONTRACT,
            'value':    ['0x00'],
            'data':     [CALLDATA],
            'secretKey': SENDER_KEY,
        },
        'post': {
            'Prague': [
                {
                    # Expected: slot[0]=0 (RETURNDATASIZE=0), slot[1]=1 (CALL success).
                    # hash filled after first run.
                    'hash':    '0x71d5e9c9f2ac852fd9082d708ff21cbf6bc175b980fe0babd85a592b43e709a5',
                    'logs':    '0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347',
                    'indexes': {'data': 0, 'gas': 0, 'value': 0},
                }
            ]
        }
    }
}

if __name__ == '__main__':
    print(json.dumps(fixture, indent=2))
    import sys
    print(f'\nCALLDATA length: {len(CALLDATA)//2 - 1} bytes', file=sys.stderr)
    print(f'CONTRACT_CODE: 0x{CONTRACT_CODE}', file=sys.stderr)
