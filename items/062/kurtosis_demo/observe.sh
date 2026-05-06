#!/usr/bin/env bash
# Compare the target address on erigon vs reth after the trigger tx.
#
# target = 0x6295eE1B... was pre-loaded in genesis with:
#   {nonce: 0, code: empty, storage: {slot 1 → 1}}
#
# After trigger.sh sends a CREATE tx (CreateAddress(sender,0) → target):
#
#   erigon: EIP-7610 collision fires (storage_root ≠ ∅) → CREATE halted
#           eth_getCode(target)          = "0x"    (no code deployed)
#           eth_getStorageAt(target, 1)  = "0x..01" (original storage preserved)
#           tx receipt status            = 0x0
#
#   reth: storage-root check absent in revm → CREATE proceeds
#         eth_getCode(target)          = "0x02"  (1-byte contract deployed)
#         eth_getStorageAt(target, 1)  = "0x..01" (old storage still present)
#         tx receipt status            = 0x1
#
# The eth_getCode result is the primary witness.
set -euo pipefail

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
. "$HERE/lib.sh"

ERIGON_URL=$(rpc_url_for erigon)
RETH_URL=$(rpc_url_for reth)
[[ -n $ERIGON_URL && -n $RETH_URL ]] || { echo "could not find both EL RPC URLs"; exit 1; }

SLOT="0x0000000000000000000000000000000000000000000000000000000000000001"

erigon_code=$(rpc "$ERIGON_URL" eth_getCode      "[\"$TARGET_ADDR\", \"latest\"]" | rpc_result)
erigon_stor=$(rpc "$ERIGON_URL" eth_getStorageAt "[\"$TARGET_ADDR\", \"$SLOT\", \"latest\"]" | rpc_result)
reth_code=$(rpc "$RETH_URL"   eth_getCode        "[\"$TARGET_ADDR\", \"latest\"]" | rpc_result)
reth_stor=$(rpc "$RETH_URL"   eth_getStorageAt   "[\"$TARGET_ADDR\", \"$SLOT\", \"latest\"]" | rpc_result)

printf 'erigon  code=%s  storage[1]=%s\n' "$erigon_code" "$erigon_stor"
printf 'reth    code=%s  storage[1]=%s\n' "$reth_code"   "$reth_stor"

if [[ "$erigon_code" == "$reth_code" ]]; then
  echo "AGREE — fork not (yet) demonstrated. Has the trigger tx landed?"
else
  echo "FORK — clients disagree on CREATE result (EIP-7610 storage-root check)."
fi
