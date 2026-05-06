#!/usr/bin/env bash
# Send the witness tx: a regular EOA call to 0x...c0de which executes
# BLOBBASEFEE; PUSH0; SSTORE; STOP. Each EL writes its own BLOBBASEFEE
# value into storage slot 0 — at excess_blob_gas >= 284,284,039 those
# values diverge.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

GETH_URL=$(rpc_url_for geth)
[[ -n $GETH_URL ]] || { echo "no geth RPC found"; exit 1; }

excess=$(excess_blob_gas "$GETH_URL")
echo "excess_blob_gas at send time: $excess"

docker run --rm --network host -e PRIV="$SENDER_KEY" -e URL="$GETH_URL" \
  ghcr.io/foundry-rs/foundry \
  "cast send --rpc-url \$URL --private-key \$PRIV $WITNESS_ADDR"
