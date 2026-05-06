#!/usr/bin/env bash
# Send the collision CREATE tx via reth's RPC.
#
# The tx is a contract-creation (to: nil) from the prefunded sender.
# CreateAddress(sender, 0) resolves to TARGET_ADDR, which the genesis
# pre-loaded with {nonce:0, code:∅, storage:{1→1}}.
#
# Initcode 0x600260005360016000f3 deploys a 1-byte contract (0x02).
#
# Why reth, not erigon: erigon correctly rejects the tx at eth_estimateGas
# with "contract address collision", so the tx never enters the mempool.
# Reth has no such check, so it accepts the tx. When a reth validator
# proposes a block containing this tx, the block gets gossipped to erigon,
# and the two clients compute different post-state roots — the fork.
#
# --gas-limit 100000 skips gas estimation; --async skips receipt wait
# (receipts will differ between clients anyway — observe.sh is the witness).
#
# Expected outcomes after the tx lands in a reth-built block:
#   erigon: rejects the ExecutionPayload (state root mismatch) OR re-executes
#           with tx status=0x0 → target code stays "0x"
#   reth:   includes tx with status=0x1 → target code becomes "0x02"
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

RETH_URL=$(rpc_url_for reth)
[[ -n $RETH_URL ]] || { echo "no reth RPC found"; exit 1; }

echo "sender : $SENDER_ADDR"
echo "target : $TARGET_ADDR  (cast compute-address --nonce 0 sender)"
echo "genesis storage[1] = 0x01 at target (nonce=0, code=empty)"
echo "sending via reth RPC: $RETH_URL"
echo

docker run --rm --network host \
  -e PRIV="$SENDER_KEY" -e URL="$RETH_URL" -e CODE="$INITCODE" \
  ghcr.io/foundry-rs/foundry \
  "cast send --rpc-url \$URL --private-key \$PRIV --gas-limit 100000 --async --create \$CODE"
