# item62 demo — shared constants and JSON-RPC helpers.
# Reference client: erigon (generic HasStorage check, fires on any chain).
# Source this file; do not execute it directly.

ENCLAVE=${ENCLAVE:-item62-fork}
SENDER_ADDR=0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b
SENDER_KEY=0x45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8
# CreateAddress(SENDER_ADDR, nonce=0) — pre-loaded in genesis with storage only.
TARGET_ADDR=0x6295eE1B4F6dD65047762F924Ecd367c17eaBf8f
# Initcode: PUSH1 0x02; PUSH1 0x00; MSTORE8; PUSH1 0x01; PUSH1 0x00; RETURN
# Deploys a 1-byte contract (bytecode = 0x02). Observable via eth_getCode.
INITCODE=600260005360016000f3

# Echo the RPC URL for the EL service matching $1 (e.g. "erigon" or "reth").
# Handles both reth ("rpc:") and erigon ("ws-rpc:") port labels — both serve
# HTTP JSON-RPC on 8545, but the port-name prefix differs between clients.
rpc_url_for() {
  local match=$1
  local svc
  svc=$(kurtosis enclave inspect "$ENCLAVE" 2>/dev/null \
        | awk -v m="el-.*${match}" '$0 ~ m {print $2; exit}')
  [[ -z $svc ]] && return 1
  kurtosis service inspect "$ENCLAVE" "$svc" 2>/dev/null \
    | awk '/^ *(rpc|ws-rpc):/ { for (i=1;i<=NF;i++) if ($i ~ /^127\.0\.0\.1:/) { print "http://"$i; exit } }'
}

# JSON-RPC: rpc <url> <method> <params-as-json-array>
rpc() {
  local url=$1 method=$2 params=${3:-'[]'}
  curl -fsS -H 'content-type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$method\",\"params\":$params}" \
    "$url"
}

# Extract .result from an RPC response.
rpc_result() {
  python3 -c 'import sys,json; print(json.load(sys.stdin)["result"])'
}
