#!/usr/bin/env bash
set -euo pipefail
ENCLAVE=${ENCLAVE:-item127-fork}
kurtosis enclave rm -f "$ENCLAVE"
