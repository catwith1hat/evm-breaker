#!/usr/bin/env bash
# Wrapper: find ethrex RPC URL and run trigger.py.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

ETHREX_URL=$(rpc_url_for ethrex)
[[ -n $ETHREX_URL ]] || { echo "Cannot find ethrex RPC URL"; exit 1; }

echo "ethrex RPC: $ETHREX_URL"
echo "sender:     $SENDER_ADDR"
echo ""

SENDER_KEY="$SENDER_KEY" python3 "$HERE/trigger.py" "$ETHREX_URL"
