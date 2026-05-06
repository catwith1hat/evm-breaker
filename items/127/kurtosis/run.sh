#!/usr/bin/env bash
# Launch the item127 fork-demo enclave on Kurtosis.
set -euo pipefail

ENCLAVE=${ENCLAVE:-item127-fork}
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

kurtosis enclave rm -f "$ENCLAVE" 2>/dev/null || true
kurtosis run --enclave "$ENCLAVE" \
  github.com/ethpandaops/ethereum-package \
  --args-file "$HERE/network_params.yaml"

echo ""
echo "Enclave '$ENCLAVE' up. Next steps:"
echo "  1. $HERE/trigger.sh   (submit 0x02-prefix blob tx to ethrex)"
echo "  2. $HERE/observe.sh   (check for fork between ethrex and geth)"
