#!/usr/bin/env bash
# Drive blob pressure via ethpandaops/spamoor until excess_blob_gas crosses
# 284,284,039 (item45b threshold). Uses 1 sidecar per tx, default 20 gwei
# blobfee cap. Works until excess≈114M; above that run spam-blobs-phase2.sh.
#
# Runs spamoor as a docker sidecar against geth's RPC. Kills it when the
# threshold is crossed (or on script exit).
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

GETH_URL=$(rpc_url_for geth) || { echo "no geth RPC"; exit 1; }
RETH_URL=$(rpc_url_for reth) || { echo "no reth RPC"; exit 1; }
echo "geth RPC: $GETH_URL"
echo "reth RPC: $RETH_URL"

SENDER_RAW=${SENDER_KEY#0x}

# Use default blobfee (20 gwei). At excess≈114M blob_base_fee crosses 20 gwei
# and blobs stop landing; spam-blobs-phase2.sh takes over from there.
# 1 sidecar per tx × 10 wallets × throughput 10 → up to 9 blobs/block (max cap),
# growing excess by 8*131072 = 1,048,576/block → 271 blocks ≈ 18 min to 284M.
TIPFEE_WEI=1000000000                       # 1 gwei
BASEFEE_WEI=1000000000000                   # 1 µETH (1e12 wei)
REFILL_WEI=1000000000000000000000000000000  # 1e30 wei per child wallet
REFILL_BAL_WEI=100000000000000000000000000000  # refill when <1e29 wei

SPAMMER=spamoor-$$
docker run -d --rm --name "$SPAMMER" --network host \
  ethpandaops/spamoor:latest \
  blobs \
    --privkey "$SENDER_RAW" \
    --rpchost "$GETH_URL" \
    --sidecars 1 \
    --throughput 10 \
    --max-pending 30 \
    --max-wallets 10 \
    --slot-duration 4s \
    --tipfee-wei  "$TIPFEE_WEI" \
    --basefee-wei "$BASEFEE_WEI" \
    --refill-amount-wei "$REFILL_WEI" \
    --refill-balance-wei "$REFILL_BAL_WEI" \
    --refill-interval 20 \
    >/dev/null

trap 'docker rm -f "$SPAMMER" >/dev/null 2>&1 || true' EXIT

i=0
while :; do
  excess_hex=$(excess_blob_gas "$GETH_URL" 2>/dev/null || echo 0x0)
  excess_dec=$((excess_hex))
  bn=$(rpc "$GETH_URL" eth_blockNumber | rpc_result)
  printf '[t=%4ds block=%6d] excess_blob_gas=%s (%d / 284,284,039, %.1f%%)\n' \
    $((i*6)) $((bn)) "$excess_hex" "$excess_dec" "$(python3 -c "print($excess_dec/284284039*100)")"
  if (( excess_dec >= 284284039 )); then
    echo "threshold crossed."
    break
  fi
  i=$((i+1))
  sleep 6
done
