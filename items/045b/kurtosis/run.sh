#!/usr/bin/env bash
# Launch the item45b fork-demo enclave on Kurtosis.
set -euo pipefail

ENCLAVE=${ENCLAVE:-item45b-fork}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

kurtosis enclave rm -f "$ENCLAVE" 2>/dev/null || true
kurtosis run --enclave "$ENCLAVE" \
  github.com/ethpandaops/ethereum-package \
  --args-file "$HERE/network_params.yaml"

echo
echo "Enclave '$ENCLAVE' up. Use 'kurtosis enclave inspect $ENCLAVE' to see services."
echo "Next: $HERE/spam-blobs.sh  (pump blobs until excess_blob_gas crosses 284,284,039)"
echo "Then: $HERE/trigger.sh     (send one tx that calls the witness contract)"
echo "Then: $HERE/observe.sh     (read storage on both ELs — expect divergence)"
