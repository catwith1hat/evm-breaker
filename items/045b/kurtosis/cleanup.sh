#!/usr/bin/env bash
set -euo pipefail
ENCLAVE=${ENCLAVE:-item45b-fork}
kurtosis enclave rm -f "$ENCLAVE"
