#!/usr/bin/env bash
# Launch the item62 fork-demo enclave on Kurtosis.
set -euo pipefail

ENCLAVE=${ENCLAVE:-item62-fork}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

kurtosis enclave rm -f "$ENCLAVE" 2>/dev/null || true
kurtosis run --enclave "$ENCLAVE" \
  github.com/ethpandaops/ethereum-package \
  --args-file "$HERE/network_params.yaml"

echo
echo "Enclave '$ENCLAVE' up."
echo "Next: $HERE/trigger.sh   (send the CREATE tx — erigon sees collision, reth does not)"
echo "Then: $HERE/observe.sh   (compare eth_getCode on both ELs — expect divergence)"
