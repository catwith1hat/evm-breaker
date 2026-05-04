#!/usr/bin/env bash
# Observe the fork: compare latest block between ethrex and geth.
#
# If ethrex proposed a block containing the 0x02-prefix blob tx,
# geth would have rejected it → the two clients are on different chains.
#
# Evidence:
#   - Different block hashes at the same block number (if fork visible)
#   - OR: ethrex head > geth head (geth stalled on reject)
#   - The tx appears in ethrex chain, absent from geth chain.

set -euo pipefail
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

ETHREX_URL=$(rpc_url_for ethrex)
GETH_URL=$(rpc_url_for geth)

[[ -n $ETHREX_URL && -n $GETH_URL ]] || {
  echo "Could not find both EL RPC URLs. Is the enclave running?"
  exit 1
}

echo "=== Block heights ==="
ethrex_block=$(rpc "$ETHREX_URL" eth_blockNumber '[]' | rpc_result)
geth_block=$(rpc "$GETH_URL" eth_blockNumber '[]' | rpc_result)
ethrex_n=$((ethrex_block))
geth_n=$((geth_block))
printf "  ethrex: block %d (%s)\n" "$ethrex_n" "$ethrex_block"
printf "  geth:   block %d (%s)\n" "$geth_n" "$geth_block"

# Compare hashes at the lower of the two heights
cmp_n=$(( ethrex_n < geth_n ? ethrex_n : geth_n ))
cmp_hex=$(printf '0x%x' $cmp_n)
echo ""
echo "=== Block hashes at block $cmp_n ==="
ethrex_hash=$(rpc "$ETHREX_URL" eth_getBlockByNumber "[\"$cmp_hex\",false]" | \
  python3 -c 'import sys,json; b=json.load(sys.stdin)["result"]; print(b["hash"] if b else "null")')
geth_hash=$(rpc "$GETH_URL" eth_getBlockByNumber "[\"$cmp_hex\",false]" | \
  python3 -c 'import sys,json; b=json.load(sys.stdin)["result"]; print(b["hash"] if b else "null")')
printf "  ethrex: %s\n" "$ethrex_hash"
printf "  geth:   %s\n" "$geth_hash"

echo ""
if [[ "$ethrex_hash" != "$geth_hash" ]]; then
  echo "FORK CONFIRMED — clients disagree on block $cmp_n."
  echo "ethrex accepted a block containing the 0x02-prefix blob tx;"
  echo "geth rejected it and is on a different chain."
else
  echo "No fork observed at block $cmp_n (hashes match)."
  echo "The trigger tx may not have been proposed yet — wait and retry."
fi

echo ""
echo "=== Checking ethrex mempool for pending blob txs ==="
rpc "$ETHREX_URL" txpool_content '[]' | \
  python3 -c '
import sys, json
data = json.load(sys.stdin).get("result", {})
pending = data.get("pending", {})
count = sum(len(v) for v in pending.values())
print(f"  pending txs in ethrex mempool: {count}")
' 2>/dev/null || echo "  (txpool_content not available)"
