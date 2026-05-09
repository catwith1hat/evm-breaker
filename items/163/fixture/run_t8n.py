#!/usr/bin/env python3
"""
items/163 — empirical anchor for the cross-tx EIP-7702 / EIP-8037
"exists pollution" finding fixed in ethrex commit d71b53d68.

Drives geth's `evm t8n` (transition tool) twice on the same fixed
genesis allocation:

  Scenario A (control):
    Block 1 contains only the EIP-7702 SetCode tx (tx_2). Authority X
    is fresh — never been in state. Net authority cost is the full
    PER_EMPTY_ACCOUNT_COST = 25_000 (no refund).

  Scenario B (the bug surface):
    Block 1 contains tx_1 (revert-touch helper invocation that does
    `CALL X 1 wei; REVERT` at top level), then tx_2. Per spec, X is
    NOT in the trie after block 1's start-of-tx-2 (tx_1 reverted),
    so tx_2's net authority cost must again be 25_000 — same as A.

  An ethrex pre-fix (≤ v11.0.0-4-g3aaeae948) would diverge: tx_1's
  reverted touch leaks `exists=true` into the per-tx cache, tx_2's
  EIP-7702 auth processing sees authority X as existing, applies
  REFUND_AUTH_PER_EXISTING_ACCOUNT = 12_500, and tx_2's net cost
  drops by 12_500. The fixed ethrex (v12.0.0-rc.2 / d71b53d68)
  matches the canonical behaviour.

Usage:
    cd items/163/fixture
    python3 run_t8n.py [path-to-geth-evm]   # default: /tmp/geth-evm
"""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

from eth_account import Account
from eth_account.messages import encode_typed_data
import rlp
from eth_utils import keccak, to_bytes, to_canonical_address
from eth_keys import keys

# ---------------------------------------------------------------------------
# Constants — fixed so reruns are reproducible.
# ---------------------------------------------------------------------------
CHAIN_ID = 1
BASE_FEE = 7

SENDER_KEY = bytes.fromhex(
    "850643a0224065ecce3882673c21f56bcf6eef86274cc21cadff15930b59fc8c"
)
SENDER_ACCT = Account.from_key(SENDER_KEY)
SENDER_ADDR = SENDER_ACCT.address.lower()

# Authority X is a fresh address — never in genesis.
AUTHORITY_KEY = bytes.fromhex(
    "0202020202020202020202020202020202020202020202020202020202020202"
)
AUTHORITY_ACCT = Account.from_key(AUTHORITY_KEY)
AUTHORITY_ADDR = AUTHORITY_ACCT.address.lower()

DELEGATION_TARGET = "0x000000000000000000000000000000000000c0de"

HELPER_ADDR = "0x00000000000000000000000000000000000000ff"
# Reads address from calldata[0..32], CALLs it with 1 wei, then top-level
# REVERTs. Matches the helper bytecode in the upstream regression test
# (test/tests/blockchain/eip7702_revert_authority_tests.rs in ethrex).
HELPER_CODE_HEX = (
    "60006000"            # PUSH1 0; PUSH1 0       ret_size, ret_offset
    "60006000"            # PUSH1 0; PUSH1 0       args_size, args_offset
    "6001"                # PUSH1 1                value
    "600035"              # PUSH1 0; CALLDATALOAD  address
    "61ffff"              # PUSH2 0xFFFF           gas
    "f1"                  # CALL
    "50"                  # POP
    "60006000"            # PUSH1 0; PUSH1 0
    "fd"                  # REVERT
)

# Gas burner: expands memory to ~2560 words via MSTORE at offset 0x14000.
# Memory expansion cost ≈ 20480 gas, total tx_2.gasUsed ≈ 66.5k. Refund cap
# (EIP-3529 = gasUsed/5 ≈ 13.3k) then no longer truncates the 12500 auth
# refund — the bug's full delta is observable at the receipt level.
BURNER_ADDR = "0x00000000000000000000000000000000000000aa"
BURNER_CODE_HEX = (
    "6000"                # PUSH1 0       (value pushed first; MSTORE expects [..., value, offset])
    "62014000"            # PUSH3 0x014000 (offset on top)
    "52"                  # MSTORE        (writes 32 bytes at offset; memory expansion to 0x14020 bytes)
    "00"                  # STOP
)

GAS_LIMIT_TX = 200_000

# Block-level env. Matches the Prague header invariants.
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
        "balance": "0x" + (10**20).to_bytes(32, "big").hex().lstrip("0").lower() or "0x00",
        "code": "0x",
        "storage": {},
    },
    HELPER_ADDR: {
        "nonce": "0x01",
        "balance": "0x0f4240",  # 1_000_000 wei so the helper's CALL has funds
        "code": "0x" + HELPER_CODE_HEX,
        "storage": {},
    },
    BURNER_ADDR: {
        "nonce": "0x01",
        "balance": "0x00",
        "code": "0x" + BURNER_CODE_HEX,
        "storage": {},
    },
}


def to_hex(n: int) -> str:
    if n == 0:
        return "0x0"
    return hex(n)


def signed_auth_tuple(chain_id: int, address: str, nonce: int, key: bytes) -> dict:
    """Sign an EIP-7702 authorization tuple (MAGIC || rlp([cid, addr, nonce]))."""
    addr_bytes = to_bytes(hexstr=address)
    payload = b"\x05" + rlp.encode([chain_id, addr_bytes, nonce])
    digest = keccak(payload)

    pk = keys.PrivateKey(key)
    sig = pk.sign_msg_hash(digest)
    return {
        "chainId": to_hex(chain_id),
        "address": address,
        "nonce": to_hex(nonce),
        "yParity": to_hex(sig.v),
        "r": "0x" + sig.r.to_bytes(32, "big").hex(),
        "s": "0x" + sig.s.to_bytes(32, "big").hex(),
    }


def tx_plain_fund(nonce: int, target_addr: str) -> dict:
    """EIP-1559 tx that successfully sends 1 wei to target_addr (no revert).
    Used as the positive control: tx_1 succeeds, X is now present in the
    trie post-tx_1, so tx_2's auth refund legitimately fires."""
    return {
        "type": "0x2",
        "chainId": to_hex(CHAIN_ID),
        "nonce": to_hex(nonce),
        "to": target_addr,
        "gas": to_hex(GAS_LIMIT_TX),
        "gasPrice": None,
        "maxPriorityFeePerGas": "0x0",
        "maxFeePerGas": "0x" + (BASE_FEE * 2).to_bytes(8, "big").hex().lstrip("0"),
        "value": "0x1",
        "input": "0x",
        "accessList": [],
        "secretKey": "0x" + SENDER_KEY.hex(),
        "v": "0x0",
        "r": "0x0",
        "s": "0x0",
    }


def tx_revert_touch(nonce: int, target_addr: str) -> dict:
    """EIP-1559 tx that calls the helper with target_addr in calldata."""
    # Calldata: 12 bytes of zero padding + 20-byte address.
    addr_bytes = to_bytes(hexstr=target_addr)
    assert len(addr_bytes) == 20
    calldata = "0x" + ("00" * 12) + addr_bytes.hex()
    return {
        "type": "0x2",
        "chainId": to_hex(CHAIN_ID),
        "nonce": to_hex(nonce),
        "to": HELPER_ADDR,
        "gas": to_hex(GAS_LIMIT_TX),
        "gasPrice": None,
        "maxPriorityFeePerGas": "0x0",
        "maxFeePerGas": "0x" + (BASE_FEE * 2).to_bytes(8, "big").hex().lstrip("0"),
        "value": "0x0",
        "input": calldata,
        "accessList": [],
        "secretKey": "0x" + SENDER_KEY.hex(),
        "v": "0x0",
        "r": "0x0",
        "s": "0x0",
    }


def tx_eip7702(nonce: int) -> dict:
    """EIP-7702 SetCode tx with one auth tuple authorising X → target."""
    auth = signed_auth_tuple(
        CHAIN_ID, DELEGATION_TARGET, 0, AUTHORITY_KEY
    )
    return {
        "type": "0x4",
        "chainId": to_hex(CHAIN_ID),
        "nonce": to_hex(nonce),
        # Target a gas burner so that tx_2.gasUsed × 1/5 (the EIP-3529 refund
        # cap) exceeds 12500. Otherwise the bug's 12500 refund is truncated
        # by the cap and the gas delta becomes data-dependent rather than
        # the full 12500.
        "to": BURNER_ADDR,
        "gas": to_hex(GAS_LIMIT_TX),
        "gasPrice": None,
        "maxPriorityFeePerGas": "0x0",
        "maxFeePerGas": "0x" + (BASE_FEE * 2).to_bytes(8, "big").hex().lstrip("0"),
        "value": "0x0",
        "input": "0x",
        "accessList": [],
        "authorizationList": [auth],
        "secretKey": "0x" + SENDER_KEY.hex(),
        "v": "0x0",
        "r": "0x0",
        "s": "0x0",
    }


def run_t8n(geth_evm: str, alloc: dict, env: dict, txs: list, fork: str) -> dict:
    """Drive geth's `evm t8n` and return parsed result."""
    with tempfile.TemporaryDirectory() as td:
        td = Path(td)
        (td / "alloc.json").write_text(json.dumps(alloc))
        (td / "env.json").write_text(json.dumps(env))
        (td / "txs.json").write_text(json.dumps(txs))

        cmd = [
            geth_evm,
            "t8n",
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

        result = json.loads((td / "result.json").read_text())
        alloc_post = json.loads((td / "alloc_post.json").read_text())
        return {"result": result, "alloc_post": alloc_post}


def main():
    geth_evm = sys.argv[1] if len(sys.argv) > 1 else "/tmp/geth-evm"
    if not os.path.exists(geth_evm):
        sys.exit(f"geth-evm not found at {geth_evm}; build with: "
                 f"cd vendor/go-ethereum && go build -o /tmp/geth-evm ./cmd/evm")
    fork = "Prague"

    print(f"Sender:    {SENDER_ADDR}")
    print(f"Helper:    {HELPER_ADDR}")
    print(f"Authority: {AUTHORITY_ADDR}  (must be absent from pre-state)")
    assert AUTHORITY_ADDR not in ALLOC, \
        "authority X must not be in the pre-alloc — bug surface requires fresh X"
    print()

    # ── Scenario A: only tx_2 ──────────────────────────────────────
    print("[A] Block contains only tx_2 (EIP-7702). Expected: full 25k auth cost,")
    print("    no refund — authority X is fresh.")
    out_a = run_t8n(geth_evm, ALLOC, ENV, [tx_eip7702(0)], fork)
    receipt_a = out_a["result"]["receipts"][0]
    gas_a = int(receipt_a["cumulativeGasUsed"], 16)
    print(f"    gas_a = {gas_a:>8}  (cumulativeGasUsed of tx_2)")
    refunds_a = int(out_a["result"].get("gasUsed", "0x0"), 16)
    print()

    # ── Scenario B: tx_1 (revert) + tx_2 ──────────────────────────
    print("[B] Block contains tx_1 (revert-touch via helper) followed by tx_2.")
    print("    tx_1 must revert at the top level. tx_2's gas must equal scenario A.")
    out_b = run_t8n(
        geth_evm, ALLOC, ENV,
        [tx_revert_touch(0, AUTHORITY_ADDR), tx_eip7702(1)],
        fork,
    )
    receipts_b = out_b["result"]["receipts"]
    cum_tx1 = int(receipts_b[0]["cumulativeGasUsed"], 16)
    cum_tx2 = int(receipts_b[1]["cumulativeGasUsed"], 16)
    gas_b_tx1 = cum_tx1
    gas_b_tx2 = cum_tx2 - cum_tx1
    tx1_status = receipts_b[0].get("status", "0x1")
    print(f"    tx_1 status = {tx1_status} ({'revert' if tx1_status == '0x0' else 'SUCCESS — unexpected'})")
    print(f"    gas_b_tx1 = {gas_b_tx1:>8}  (revert-touch helper)")
    print(f"    gas_b_tx2 = {gas_b_tx2:>8}  (EIP-7702 SetCode after the revert)")
    print()

    # ── Authority must NOT be in the post-state of scenario A's
    #    block-end alloc.
    auth_in_a_post = AUTHORITY_ADDR in {a.lower() for a in out_a["alloc_post"]}
    auth_in_b_post = AUTHORITY_ADDR in {a.lower() for a in out_b["alloc_post"]}
    print(f"[Post-state] authority X in scenario A post-alloc: {auth_in_a_post}  "
          f"(expected True — tx_2 set its delegation designator)")
    print(f"[Post-state] authority X in scenario B post-alloc: {auth_in_b_post}  "
          f"(expected True — tx_2 set its delegation designator)")
    print()

    # ── Scenario C (positive control): tx_1 succeeds and funds X. ──
    # Now X really IS in the post-tx_1 state, so tx_2's auth refund
    # should legitimately fire. This calibrates the size of the
    # divergence we'd observe if the bug surface in scenario B fired.
    print("[C] positive control: tx_1 funds X (succeeds); tx_2 SEES X exist → refund DOES fire.")
    out_c = run_t8n(
        geth_evm, ALLOC, ENV,
        [tx_plain_fund(0, AUTHORITY_ADDR), tx_eip7702(1)],
        fork,
    )
    receipts_c = out_c["result"]["receipts"]
    cum_c1 = int(receipts_c[0]["cumulativeGasUsed"], 16)
    cum_c2 = int(receipts_c[1]["cumulativeGasUsed"], 16)
    gas_c_tx1 = cum_c1
    gas_c_tx2 = cum_c2 - cum_c1
    print(f"    tx_1 status = {receipts_c[0].get('status')} (expected SUCCESS = 0x1)")
    print(f"    gas_c_tx1 = {gas_c_tx1:>8}  (plain transfer that touches X)")
    print(f"    gas_c_tx2 = {gas_c_tx2:>8}  (EIP-7702; refund fires because X exists)")
    print()

    # ── Cross-scenario equivalence: gas of tx_2 must match between A and B.
    diff_ab = gas_b_tx2 - gas_a
    diff_ac = gas_c_tx2 - gas_a
    print(f"[Cross]  diff_AB = gas_b_tx2 - gas_a = {diff_ab}  (ethrex pre-fix bug surface)")
    print(f"         (canonical: 0; ethrex pre-fix would be -12500 = -REFUND_AUTH_PER_EXISTING_ACCOUNT)")
    print(f"[Cross]  diff_AC = gas_c_tx2 - gas_a = {diff_ac}  (positive control)")
    print(f"         (expected -12500: legitimate refund fires when X really pre-exists)")

    failures = 0
    def check(name, ok):
        nonlocal failures
        if ok:
            print(f"  PASS  {name}")
        else:
            failures += 1
            print(f"  FAIL  {name}")

    check("scenario A executed (tx_2 alone)", out_a["result"]["receipts"])
    check("scenario B tx_1 reverted (status 0x0)", tx1_status == "0x0")
    check(f"gas_b_tx2 == gas_a (both {gas_a}) — bug surface produces ZERO delta on geth",
          gas_b_tx2 == gas_a)
    check("scenario C tx_1 succeeded (status 0x1)", receipts_c[0].get("status") == "0x1")
    check(f"gas_c_tx2 == gas_a - 12500 (got {gas_a - gas_c_tx2}; positive control: refund fires)",
          gas_c_tx2 == gas_a - 12500)
    check("authority X delegated in scenario A post-state", auth_in_a_post)
    check("authority X delegated in scenario B post-state", auth_in_b_post)

    print()
    print(f"Done. Failures: {failures}")
    if failures:
        sys.exit(1)


if __name__ == "__main__":
    main()
