# item127 demo — shared helpers.
# Source this file; do not execute directly.

ENCLAVE=${ENCLAVE:-item127-fork}
SENDER_ADDR=0xa94f5374fce5edbc8e2a8697c15331677e6ebf0b
SENDER_KEY=0x45a915e4d060149eb4365960e6a7a45f334393093061116b197e3240065ff2d8

rpc_url_for() {
  local match=$1
  local svc
  svc=$(kurtosis enclave inspect "$ENCLAVE" 2>/dev/null \
        | awk -v m="el-.*${match}" '$0 ~ m {print $2; exit}')
  [[ -z $svc ]] && return 1
  kurtosis service inspect "$ENCLAVE" "$svc" 2>/dev/null \
    | awk '/^ *(rpc|ws-rpc):/ { for (i=1;i<=NF;i++) if ($i ~ /^127\.0\.0\.1:/) { print "http://"$i; exit } }'
}

rpc() {
  local url=$1 method=$2 params=${3:-'[]'}
  curl -fsS -H 'content-type: application/json' \
    -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$method\",\"params\":$params}" \
    "$url"
}

rpc_result() {
  python3 -c 'import sys,json; r=json.load(sys.stdin); print(json.dumps(r.get("result","ERROR:"+str(r.get("error","?")))))'
}
