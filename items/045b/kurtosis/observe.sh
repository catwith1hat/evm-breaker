#!/usr/bin/env bash
# Read storage slot 0 of the witness contract on both EL clients.
# Expected after the trigger tx lands at excess_blob_gas >= 284,284,039:
#
#   geth: 0x00000000000000000000000003bbda7948f00dc18b8f7c   (4.51e24, BigInt truth)
#   reth: 0x000000000000000000000000001d8c0441779f6484bb28a  (2.23e24, u128 wrap)
#
# If both clients still agree, either the trigger tx hasn't landed yet,
# or excess_blob_gas hasn't crossed the threshold yet — re-check.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

GETH_URL=$(rpc_url_for geth)
RETH_URL=$(rpc_url_for reth)
[[ -n $GETH_URL && -n $RETH_URL ]] || { echo "could not find both EL RPC URLs"; exit 1; }

geth_val=$(rpc "$GETH_URL" eth_getStorageAt "[\"$WITNESS_ADDR\", \"0x0\", \"latest\"]" | rpc_result)
reth_val=$(rpc "$RETH_URL" eth_getStorageAt "[\"$WITNESS_ADDR\", \"0x0\", \"latest\"]" | rpc_result)
geth_excess=$(excess_blob_gas "$GETH_URL")
reth_excess=$(excess_blob_gas "$RETH_URL")

printf 'geth  excess_blob_gas=%s  storage[0]=%s\n' "$geth_excess" "$geth_val"
printf 'reth  excess_blob_gas=%s  storage[0]=%s\n' "$reth_excess" "$reth_val"

if [[ "$geth_val" == "$reth_val" ]]; then
  echo "AGREE — fork not (yet) demonstrated."
else
  echo "FORK — clients disagree on BLOBBASEFEE."
fi
