#!/usr/bin/env python3
"""
Phase-2 blob spammer. Pre-loads KZG setup ONCE (2.7s), computes commitment/proof
ONCE, then sends blob txs with only secp256k1 re-signing per slot (~1ms/tx).

Strategy:
  - Use ckzg directly for pre-computation
  - Monkey-patch eth-account's setup loader to use cached setup
  - Call sign_transaction(tx, blobs=BLOBS) — now fast because setup is cached

Env: RPC_URL, PRIV_KEY, CHAIN_ID (default 3151908), SIDECARS (default 6),
     THRESHOLD (default 284284039)
"""
import os, sys, time, hashlib
import requests
import ckzg
from eth_account import Account

RPC_URL   = os.environ.get("RPC_URL",   "http://127.0.0.1:8545")
PRIV_KEY  = os.environ.get("PRIV_KEY",  "45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8")
CHAIN_ID  = int(os.environ.get("CHAIN_ID",  "3151908"))
SIDECARS  = int(os.environ.get("SIDECARS",  "6"))
THRESHOLD = int(os.environ.get("THRESHOLD", "284284039"))

BLOB = b"\x00" * 131072

def rpc(method, params=None):
    r = requests.post(RPC_URL,
        json={"jsonrpc":"2.0","id":1,"method":method,"params":params or []},
        timeout=10)
    r.raise_for_status()
    res = r.json()
    if "error" in res:
        raise RuntimeError(res["error"])
    return res["result"]

def fake_exponential(factor, numerator, denominator):
    i, output, accum = 1, 0, factor * denominator
    while accum > 0:
        output += accum
        accum = accum * numerator // (denominator * i)
        i += 1
    return output // denominator

# ── Pre-load KZG setup ONCE (2.7s) ───────────────────────────────────────────
SETUP_PATH = (
    "/usr/local/lib/python3.12/site-packages/"
    "eth_account/typed_transactions/blob_transactions/kzg_trusted_setup.txt"
)
print("Loading KZG setup...", flush=True)
t0 = time.time()
_kzg_setup = ckzg.load_trusted_setup(SETUP_PATH, 0)
print(f"  done in {time.time()-t0:.2f}s", flush=True)

# Pre-compute commitment/proof for the all-zero blob (instant with cached setup).
_commitment = ckzg.blob_to_kzg_commitment(BLOB, _kzg_setup)
_proof      = ckzg.compute_blob_kzg_proof(BLOB, _commitment, _kzg_setup)
print(f"  commitment={_commitment.hex()[:20]}...", flush=True)

# Monkey-patch eth-account's setup loader so it returns our cached setup
# instead of re-loading the 2.7s file on every sign_transaction call.
try:
    import eth_account.typed_transactions.base as _base
    _base.load_trusted_setup = lambda *a, **kw: _kzg_setup
    print("  patched eth-account setup loader (base.py)", flush=True)
except Exception as e:
    print(f"  patch failed ({e}), will be slower", flush=True)

BLOBS = [BLOB] * SIDECARS

account = Account.from_key(PRIV_KEY)
print(f"sender={account.address} sidecars={SIDECARS}", flush=True)

# ── Warm up: time one sign_transaction call ───────────────────────────────────
print("Timing sign_transaction warm-up...", flush=True)
_warmup_block = rpc("eth_getBlockByNumber", ["latest", False])
_warmup_tx = {
    "type": "0x3", "chainId": CHAIN_ID, "nonce": 0,
    "maxFeePerGas": 10**12, "maxPriorityFeePerGas": 10**9,
    "gas": 21000, "to": account.address, "value": 0,
    "data": b"", "accessList": [], "maxFeePerBlobGas": 10**9,
}
t1 = time.time()
_warmup_signed = account.sign_transaction(_warmup_tx, blobs=BLOBS)
print(f"  sign_transaction took {time.time()-t1:.2f}s", flush=True)

# ── Main loop ─────────────────────────────────────────────────────────────────
while True:
    try:
        block    = rpc("eth_getBlockByNumber", ["latest", False])
        excess   = int(block["excessBlobGas"], 16)
        base_fee = int(block["baseFeePerGas"], 16)
        bn       = int(block["number"], 16)
        bbf      = fake_exponential(1, excess, 5_007_716)
        max_blob_fee = max(bbf * 4, 10**9)

        pct = excess / THRESHOLD * 100
        print(f"block={bn} excess={excess} ({pct:.1f}%) bbf={bbf} cap={max_blob_fee}", flush=True)

        if excess >= THRESHOLD:
            print("Threshold crossed!", flush=True)
            sys.exit(0)

        nonce = int(rpc("eth_getTransactionCount", [account.address, "pending"]), 16)

        tx = {
            "type":                 "0x3",
            "chainId":              CHAIN_ID,
            "nonce":                nonce,
            "maxFeePerGas":         max(base_fee * 2, 10**12),
            "maxPriorityFeePerGas": 10**9,
            "gas":                  21000,
            "to":                   account.address,
            "value":                0,
            "data":                 b"",
            "accessList":           [],
            "maxFeePerBlobGas":     max_blob_fee,
        }

        t_sign = time.time()
        signed = account.sign_transaction(tx, blobs=BLOBS)
        raw    = getattr(signed, "rawTransaction", None) or signed.raw_transaction
        print(f"  signed in {time.time()-t_sign:.2f}s", flush=True)

        tx_hash = rpc("eth_sendRawTransaction", ["0x" + raw.hex()])
        print(f"  sent {tx_hash}", flush=True)

    except Exception as e:
        print(f"  error: {e}", flush=True)

    time.sleep(4)
