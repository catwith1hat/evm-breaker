#!/usr/bin/env bash
set -euo pipefail
ENCLAVE=${ENCLAVE:-item62-fork}
kurtosis enclave rm -f "$ENCLAVE"
