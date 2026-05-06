# Shared helpers: discover EL RPC URLs from the running enclave, and issue
# JSON-RPC calls without requiring a host-side toolchain.
# Source this file; do not execute it directly.

ENCLAVE=${ENCLAVE:-item45b-fork}
SENDER_ADDR=0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b
SENDER_KEY=0x45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8
WITNESS_ADDR=0x000000000000000000000000000000000000c0de
THRESHOLD_HEX=0x10f1d487   # 284,284,039

# Echo the RPC URL for the EL service matching $1 (substring, e.g. "geth" or "reth").
rpc_url_for() {
  local match=$1
  local svc
  svc=$(kurtosis enclave inspect "$ENCLAVE" 2>/dev/null \
        | awk -v m="el-.*${match}" '$0 ~ m {print $2; exit}')
  [[ -z $svc ]] && return 1
  # `kurtosis service inspect` lists ports as "  rpc: 8545/tcp -> 127.0.0.1:PORT".
  kurtosis service inspect "$ENCLAVE" "$svc" 2>/dev/null \
    | awk '/^ *rpc:/ { for (i=1;i<=NF;i++) if ($i ~ /^127\.0\.0\.1:/) { print "http://"$i; exit } }'
}

# JSON-RPC: rpc <url> <method> <params-as-json-array>
rpc() {
  local url=$1 method=$2 params=${3:-'[]'}
  curl -fsS -H 'content-type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$method\",\"params\":$params}" \
    "$url"
}

# Extract `.result` from an RPC response.
rpc_result() {
  python3 -c 'import sys,json; print(json.load(sys.stdin)["result"])'
}

# Current excess_blob_gas on the latest block at $1 (hex string).
excess_blob_gas() {
  rpc "$1" eth_getBlockByNumber '["latest", false]' \
    | python3 -c 'import sys,json; print(json.load(sys.stdin)["result"]["excessBlobGas"])'
}
