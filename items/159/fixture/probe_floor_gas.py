#!/usr/bin/env python3
"""
items/159 — empirical anchor for EIP-7976 + EIP-7981 transaction floor
gas at Amsterdam.

Source-level audit (item #159) found that all six clients converge on
64 gas/byte calldata floor and 64 gas/byte access-list floor under
EIP-7976 + EIP-7981. This probe runs the geth-evm t8n harness against
constructed transactions and verifies that the observed gasUsed
matches the EIP-7976 formula.

The same fixture format can be re-run against revme blockchaintest /
nethtest / besu / erigon evm tools to extend the cross-client
empirical, but a single-client t8n run on geth (which carries the
canonical EIP-7976 implementation per #11/#93) is the minimum
empirical anchor for promoting the item to `final`.

Formula tested:

    intrinsic_floor = 21_000
                    + tokens_calldata    * 16
                    + tokens_access_list * 16

    where tokens_calldata    = 4 × len(calldata_bytes)        (EIP-7976)
          tokens_access_list = 4 × (20 × num_addresses
                                  + 32 × num_storage_keys)    (EIP-7981)

Effective rate per byte: 4 × 16 = **64 gas/byte**, regardless of
zero/non-zero (this is the EIP-7976 change vs EIP-7623's 4/16-token
distinction).

Floor is applied as a LOWER BOUND on gas charged: the actual
`gasUsed` for a tx whose body is empty equals the floor.

Usage:

    cd items/159/fixture
    python3 probe_floor_gas.py [path-to-geth-evm]   # default: /tmp/geth-evm

Exit code 0 iff every observation matches the predicted floor.
"""

from __future__ import annotations

import json
import os
import subprocess
import sys
import tempfile
from pathlib import Path

CHAIN_ID = 1
BASE_FEE = 7

SENDER_KEY = bytes.fromhex(
    "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"
)
SENDER_ADDR = "0x65d08a056c17ae13370565b04cf77d2afa1cb9fa"

ENV = {
    "currentCoinbase": "0x" + "00" * 19 + "01",
    "currentGasLimit": "30000000",
    "currentNumber": "1",
    "currentTimestamp": "1700000000",
    "currentRandom": "0x" + "00" * 32,
    "currentDifficulty": "0",
    "blockHashes": {"0": "0x" + "00" * 32},
    "ommers": [],
    "currentBaseFee": str(BASE_FEE),
    "parentUncleHash": "0x1dcc4de8dec75d7aab85b567b6ccd41ad312451b948a7413f0a142fd40d49347",
    "withdrawals": [],
    "parentBeaconBlockRoot": "0x" + "00" * 32,
    "parentExcessBlobGas": "0",
    "parentBlobGasUsed": "0",
    "currentExcessBlobGas": "0",
}

ALLOC = {
    SENDER_ADDR: {
        "nonce": "0x00",
        "balance": "0x" + (10**20).to_bytes(32, "big").hex().lstrip("0"),
        "code": "0x",
        "storage": {},
    },
}


def to_hex(n: int) -> str:
    return "0x0" if n == 0 else hex(n)


def predict_gas(
    calldata_zero: int,
    calldata_nonzero: int,
    access_addrs: int,
    access_keys: int,
) -> int:
    """Predicted gas charged at Amsterdam = max(intrinsic, floor).

    Per `vendor/go-ethereum/core/state_transition.go:100-186` (which is
    the canonical EIP-7976 / EIP-7981 implementation per item #159's
    source-level audit):

      intrinsic = 21000
                + zero_bytes      * 4              # TxDataZeroGas
                + nonzero_bytes   * 16             # TxDataNonZeroGasEIP2028
                + addrs           * 2400           # EIP-2930 per-addr
                + keys            * 1900           # EIP-2930 per-key
                + addrs           * 1280           # EIP-7981 add-on (20*4*16)
                + keys            * 2048           # EIP-7981 add-on (32*4*16)

      floor     = 21000
                + (calldata_bytes + 20*addrs + 32*keys) * 4 * 16   # 64 gas/byte

      charged   = max(intrinsic, floor)
    """
    intrinsic = (21_000
                 + calldata_zero * 4
                 + calldata_nonzero * 16
                 + access_addrs * 2400
                 + access_keys * 1900
                 + access_addrs * 1280
                 + access_keys * 2048)
    tokens_calldata = (calldata_zero + calldata_nonzero) * 4
    tokens_access = (access_addrs * 20 + access_keys * 32) * 4
    floor = 21_000 + (tokens_calldata + tokens_access) * 16
    return max(intrinsic, floor)


def make_tx(nonce: int, calldata_hex: str, access_list: list) -> dict:
    return {
        "type": "0x2",
        "chainId": to_hex(CHAIN_ID),
        "nonce": to_hex(nonce),
        "to": "0x" + "00" * 19 + "ff",   # arbitrary EOA (no code)
        "gas": "0x4c4b40",                # 5_000_000 — well above any floor
        "gasPrice": None,
        "maxPriorityFeePerGas": "0x0",
        "maxFeePerGas": "0x" + (BASE_FEE * 2).to_bytes(8, "big").hex().lstrip("0"),
        "value": "0x0",
        "input": calldata_hex,
        "accessList": access_list,
        "secretKey": "0x" + SENDER_KEY.hex(),
        "v": "0x0",
        "r": "0x0",
        "s": "0x0",
    }


def run_t8n(geth_evm: str, txs: list, fork: str) -> dict:
    with tempfile.TemporaryDirectory() as td:
        td = Path(td)
        (td / "alloc.json").write_text(json.dumps(ALLOC))
        (td / "env.json").write_text(json.dumps(ENV))
        (td / "txs.json").write_text(json.dumps(txs))
        cmd = [
            geth_evm, "t8n",
            "--input.alloc", str(td / "alloc.json"),
            "--input.env", str(td / "env.json"),
            "--input.txs", str(td / "txs.json"),
            "--output.basedir", str(td),
            "--output.alloc", "alloc_post.json",
            "--output.result", "result.json",
            "--state.fork", fork,
            "--state.chainid", str(CHAIN_ID),
        ]
        proc = subprocess.run(cmd, capture_output=True, text=True)
        if proc.returncode != 0:
            sys.stderr.write(proc.stdout)
            sys.stderr.write(proc.stderr)
            raise RuntimeError(f"t8n failed: rc={proc.returncode}")
        return json.loads((td / "result.json").read_text())


def main():
    geth_evm = sys.argv[1] if len(sys.argv) > 1 else "/tmp/geth-evm"
    if not os.path.exists(geth_evm):
        sys.exit(f"geth-evm not found at {geth_evm}; build with: "
                 f"cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm")

    cases = [
        # (label, calldata_bytes, access_addrs, access_keys)
        ("F1: empty body, no calldata, no access list", 0, 0, 0),
        ("F2: 100 zero bytes calldata", 100, 0, 0),
        ("F3: 100 nonzero bytes calldata (must equal F2 under EIP-7976)", 100, 0, 0),
        ("F4: 1000 zero bytes calldata", 1000, 0, 0),
        ("F5: access list (3 addresses, 5 storage keys)", 0, 3, 5),
        ("F6: combined — 256 calldata + 1 addr + 2 keys", 256, 1, 2),
    ]

    fork = "Amsterdam"
    print(f"=== EIP-7976 + EIP-7981 floor probe (fork={fork}) ===")
    failures = 0
    for _, (label, calldata_bytes, addrs, keys) in enumerate(cases):
        nonce = 0   # each t8n call is independent; alloc snapshot has nonce=0
        if "nonzero" in label.lower():
            calldata_hex = "0x" + ("01" * calldata_bytes)
        else:
            calldata_hex = "0x" + ("00" * calldata_bytes)

        access_list = []
        if addrs > 0 or keys > 0:
            keys_per_addr = (keys + addrs - 1) // addrs if addrs else 0
            remaining_keys = keys
            for i in range(addrs):
                k = min(keys_per_addr, remaining_keys)
                access_list.append({
                    "address": "0x" + f"{0x1000 + i:040x}",
                    "storageKeys": [
                        "0x" + f"{0x1 + j:064x}" for j in range(k)
                    ],
                })
                remaining_keys -= k
            actual_addrs = addrs
            actual_keys = keys - remaining_keys
        else:
            actual_addrs, actual_keys = 0, 0

        tx = make_tx(nonce, calldata_hex, access_list)
        try:
            result = run_t8n(geth_evm, [tx], fork)
        except RuntimeError as e:
            print(f"  FAIL  {label}: t8n error: {e}")
            failures += 1
            continue

        receipt = result["receipts"][0]
        observed = int(receipt["cumulativeGasUsed"], 16)
        if "nonzero" in label.lower():
            predicted = predict_gas(0, calldata_bytes, actual_addrs, actual_keys)
        else:
            predicted = predict_gas(calldata_bytes, 0, actual_addrs, actual_keys)

        match = observed == predicted
        status = "PASS" if match else "FAIL"
        if not match:
            failures += 1
        print(f"  {status}  {label}")
        print(f"        observed gasUsed = {observed}")
        print(f"        predicted floor  = {predicted}")
        print(f"        delta            = {observed - predicted}")

    # Negative control: same probe on Cancun (pre-EIP-7976) should
    # produce a different observed value (10 gas/zero byte +
    # 40 gas/non-zero byte).
    print()
    print(f"=== EIP-7623 negative control (fork=Cancun) ===")
    label = "100 zero bytes calldata under Cancun"
    calldata_hex = "0x" + ("00" * 100)
    tx = make_tx(0, calldata_hex, [])
    try:
        result = run_t8n(geth_evm, [tx], "Cancun")
        receipt = result["receipts"][0]
        observed_cancun = int(receipt["cumulativeGasUsed"], 16)
        # Cancun: EIP-7623 hadn't activated; calldata cost = 4 gas/zero byte.
        # Floor = 21000 + 100*4 = 21400.
        expected_cancun = 21_000 + 100 * 4
        match = observed_cancun == expected_cancun
        status = "PASS" if match else "FAIL"
        if not match:
            failures += 1
        print(f"  {status}  {label}")
        print(f"        observed gasUsed (Cancun) = {observed_cancun}")
        print(f"        expected (4 gas/zero byte) = {expected_cancun}")
    except RuntimeError as e:
        print(f"  FAIL  {label}: t8n error: {e}")
        failures += 1

    print()
    print(f"Done. Failures: {failures}")
    sys.exit(0 if failures == 0 else 1)


if __name__ == "__main__":
    main()
