#!/usr/bin/env python3
"""
items/161 — empirical anchor for EIP-8037's reinterpretation of the
EIP-7825 transaction-gas-limit cap at Amsterdam.

The source-level audit (item #161) found that on Amsterdam, geth's
`core/state_transition.go:392-394` skips the EIP-7825 admission check:

    if !isAmsterdam && isOsaka { check tx.gas_limit > MaxTxGas }

That is, the gas-limit cap fires on Osaka (rejects tx with
`gas_limit > 2^24 = 16,777,216`) but is **disabled entirely** on
Amsterdam (any gas_limit accepted).

This probe drives `geth-evm t8n` with four test cases that span the
boundary, confirming the divergent geth behaviour.

| # | gas_limit | fork      | expected outcome |
|---|-----------|-----------|------------------|
| C1| 2^24      | Osaka     | accepted (right at cap)
| C2| 2^24 + 1  | Osaka     | rejected (EIP-7825 fires)
| C3| 2^24 + 1  | Amsterdam | accepted (geth's skip-the-check)
| C4| 2^25      | Amsterdam | accepted (geth's skip-the-check)

C2 vs C3 is the empirical witness: same exact tx, two adjacent forks,
opposite outcomes — confirming geth's source-level deviation from the
EIP-8037 spec intent (per #161, the EIP-8037 reinterpretation should
move the cap to runtime regular-gas, not eliminate it).

Per the source-level finding for ethrex (`validation.rs:150` disables
the cap entirely on Amsterdam), an analogous test against ethrex on
the same fork would yield the same C3 outcome. Single-client probe
on geth is sufficient to witness one of the two flagged splits.

Usage:

    python3 items/161/fixture/probe_gas_cap.py [path-to-geth-evm]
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

MAX_TX_GAS = 1 << 24  # 16,777,216 — EIP-7825 cap
SENDER_BALANCE_HEX = "0x" + (10 ** 28).to_bytes(32, "big").hex().lstrip("0")

ENV = {
    "currentCoinbase": "0x" + "00" * 19 + "01",
    "currentGasLimit": "0xfffffffffff",   # > 2^25 so the block gas limit isn't the binding constraint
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


def build_alloc() -> dict:
    return {
        SENDER_ADDR: {
            "nonce": "0x00",
            "balance": SENDER_BALANCE_HEX,
            "code": "0x",
            "storage": {},
        },
    }


def to_hex(n: int) -> str:
    return "0x0" if n == 0 else hex(n)


def make_tx(gas_limit: int) -> dict:
    return {
        "type": "0x2",
        "chainId": to_hex(CHAIN_ID),
        "nonce": "0x0",
        "to": "0x" + "00" * 19 + "ff",   # EOA, no code
        "gas": to_hex(gas_limit),
        "gasPrice": None,
        "maxPriorityFeePerGas": "0x0",
        "maxFeePerGas": "0x" + (BASE_FEE * 2).to_bytes(8, "big").hex().lstrip("0"),
        "value": "0x0",
        "input": "0x",
        "accessList": [],
        "secretKey": "0x" + SENDER_KEY.hex(),
        "v": "0x0",
        "r": "0x0",
        "s": "0x0",
    }


def run_t8n(geth_evm: str, tx: dict, fork: str) -> tuple[bool, str, str]:
    """Returns (accepted, error_message, raw_result_json)."""
    with tempfile.TemporaryDirectory() as td:
        td = Path(td)
        (td / "alloc.json").write_text(json.dumps(build_alloc()))
        (td / "env.json").write_text(json.dumps(ENV))
        (td / "txs.json").write_text(json.dumps([tx]))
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
        result_path = td / "result.json"
        if not result_path.exists():
            return False, proc.stderr.strip() or proc.stdout.strip(), ""
        result = json.loads(result_path.read_text())
        receipts = result.get("receipts") or []
        rejected = result.get("rejected") or []
        # geth's t8n reports tx-level rejections in the "rejected" array
        # (each entry has {"index": i, "error": "..."}).
        if rejected:
            err = rejected[0].get("error", "")
            return False, err, json.dumps(result)
        if receipts:
            return True, "", json.dumps(result)
        return False, "no receipt and no rejection — unexpected", json.dumps(result)


def main():
    geth_evm = sys.argv[1] if len(sys.argv) > 1 else "/tmp/geth-evm"
    if not os.path.exists(geth_evm):
        sys.exit(f"geth-evm not found at {geth_evm}; build with: "
                 f"cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm")

    cases = [
        ("C1: gas_limit = 2^24 on Osaka (right at cap)",     MAX_TX_GAS,      "Osaka",     True),
        ("C2: gas_limit = 2^24 + 1 on Osaka (just over cap)", MAX_TX_GAS + 1, "Osaka",     False),
        ("C3: gas_limit = 2^24 + 1 on Amsterdam (geth skip)", MAX_TX_GAS + 1, "Amsterdam", True),
        ("C4: gas_limit = 2^25 on Amsterdam (geth skip)",     MAX_TX_GAS * 2, "Amsterdam", True),
    ]

    print("=== EIP-8037 cap probe — geth on Osaka vs. Amsterdam ===")
    failures = 0
    for label, gas_limit, fork, expect_accept in cases:
        tx = make_tx(gas_limit)
        accepted, err, _ = run_t8n(geth_evm, tx, fork)
        if accepted == expect_accept:
            status = "PASS"
        else:
            status = "FAIL"
            failures += 1
        outcome = "accepted" if accepted else f"rejected ({err})"
        expected = "accepted" if expect_accept else "rejected"
        print(f"  {status}  {label}")
        print(f"        observed: {outcome}")
        print(f"        expected: {expected}")
        print()

    # Summary
    print(f"Witness check: C2 (Osaka, just-over-cap) rejected vs. C3 (Amsterdam, "
          f"same gas_limit) accepted is the empirical evidence that geth's "
          f"Amsterdam path skips the EIP-7825 admission check, per the "
          f"source-level finding at vendor/go-ethereum/core/state_transition.go:392-394.")
    print()
    print(f"Done. Failures: {failures}")
    sys.exit(0 if failures == 0 else 1)


if __name__ == "__main__":
    main()
