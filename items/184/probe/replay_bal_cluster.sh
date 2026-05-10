#!/usr/bin/env bash
# items/184/probe/replay_bal_cluster.sh — re-audit harness for the
# BAL audit cluster (#160 + #164–#180) plus EIP-8037 items
# (#157, #158, #159, #161, #162).
#
# Replays every probe in the cluster against the current vendor
# pins and reports per-item PASS/FAIL. Designed to be re-run
# whenever vendor pins are updated to a newer bal-devnet-N branch
# tip.
#
# Per #184's playbook: this is step 2 of the re-audit recipe.
# Steps 1 (vendor refresh), 3 (targeted source-path inspection),
# 4 (frontmatter updates), 5 (#160 scoreboard refresh), and 6
# (promote #184 to final) are operator tasks.
#
# Usage:
#   items/184/probe/replay_bal_cluster.sh
#
# Run from any cwd; the script resolves PROJECT_ROOT automatically.

set -uo pipefail  # -e omitted intentionally — we want to keep going on failures

SCRIPT_DIR=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
PROJECT_ROOT=$(cd "$SCRIPT_DIR/../../.." && pwd)
GETH_VENDOR="$PROJECT_ROOT/vendor/go-ethereum"

# Item → probe relpath (relative to PROJECT_ROOT). Order matches
# the audit cluster: EIP-8037 (157, 158, 159, 161, 162) then BAL
# (164–180).
declare -a PROBES=(
    "157|go|items/157/probe/check_eip8037_unwired.go"
    "158|cargo|items/158/probe"
    "159|py-from-vendor|items/159/fixture/probe_floor_gas.py"
    "161|py-from-vendor|items/161/fixture/probe_gas_cap.py"
    "162|py|items/162/probe/check_requests_hash.py"
    "164|go|items/164/probe/check_sload_storage_reads.go"
    "165|go|items/165/probe/check_selfdestruct_bal.go"
    "166|go|items/166/probe/check_coinbase_in_bal.go"
    "167|go|items/167/probe/check_failed_auth_bal.go"
    "168|go|items/168/probe/check_system_address.go"
    "169|go|items/169/probe/check_amount_zero_withdrawal.go"
    "170|go|items/170/probe/check_system_contract_reads.go"
    "171|go|items/171/probe/check_post_exec_index.go"
    "172|py|items/172/probe/check_bal_size_cap.py"
    "173|go|items/173/probe/check_noop_sstore.go"
    "174|go|items/174/probe/check_target_not_in_bal.go"
    "175|py|items/175/probe/check_engine_api_schema.py"
    "176|go|items/176/probe/check_pre_exec_bal.go"
    "177|go|items/177/probe/check_prewarm_not_in_bal.go"
    "178|go|items/178/probe/check_dust_clearing_bal.go"
    "179|go|items/179/probe/check_create2_collision_bal.go"
    "180|go|items/180/probe/check_multi_hop_delegation_bal.go"
)

declare -a RESULTS=()
declare pass=0 fail=0 skip=0

run_probe() {
    local item="$1" kind="$2" path="$3"
    local label="#$item"
    local start_ts=$(date +%s)
    local rc=0

    case "$kind" in
        go)
            (cd "$GETH_VENDOR" && go run "$PROJECT_ROOT/$path") \
                >/tmp/replay_${item}.log 2>&1
            rc=$?
            ;;
        py)
            python3 "$PROJECT_ROOT/$path" >/tmp/replay_${item}.log 2>&1
            rc=$?
            ;;
        py-from-vendor)
            # #159 / #161 fixtures expect cwd at the items/N dir.
            local relparent
            relparent=$(dirname "$PROJECT_ROOT/$path")
            (cd "$relparent" && python3 "$(basename "$path")") \
                >/tmp/replay_${item}.log 2>&1
            rc=$?
            ;;
        cargo)
            (cd "$PROJECT_ROOT/$path" && cargo run --quiet) \
                >/tmp/replay_${item}.log 2>&1
            rc=$?
            ;;
        *)
            echo "  ?  $label  unknown kind: $kind"
            RESULTS+=("$label SKIP unknown kind")
            skip=$((skip+1))
            return
            ;;
    esac

    local end_ts=$(date +%s)
    local elapsed=$((end_ts - start_ts))
    local last_line
    last_line=$(grep -E "Done\." /tmp/replay_${item}.log 2>/dev/null | tail -1)

    if [[ $rc -eq 0 ]]; then
        pass=$((pass+1))
        printf "  PASS  %-6s  %ds  %s\n" "$label" "$elapsed" "$last_line"
        RESULTS+=("$label PASS $last_line")
    else
        fail=$((fail+1))
        printf "  FAIL  %-6s  %ds  rc=%d  %s\n" "$label" "$elapsed" "$rc" "$last_line"
        RESULTS+=("$label FAIL rc=$rc $last_line")
    fi
}

echo "=== BAL audit cluster probe replay ==="
echo "    project root: $PROJECT_ROOT"
echo "    geth vendor:  $GETH_VENDOR"
echo

for entry in "${PROBES[@]}"; do
    IFS='|' read -r item kind path <<< "$entry"
    run_probe "$item" "$kind" "$path"
done

echo
echo "=== Summary ==="
echo "    PASS: $pass"
echo "    FAIL: $fail"
echo "    SKIP: $skip"
echo
echo "Per-probe logs in /tmp/replay_<item>.log."
echo
echo "Re-audit recipe (per #184 playbook):"
echo "  1. Vendor refresh — done before this script."
echo "  2. Probe replay — this script. ✓"
echo "  3. Targeted source-path inspection per item:"
echo "     - reth/crates/database/interface/src/bal.rs::commit()"
echo "       (closes #164, #170 reth half, #176)"
echo "     - reth/crates/evm/evm/src/execute.rs:618"
echo "       (closes #171)"
echo "     - nethermind/.../BlockAccessList.cs:624-629"
echo "       IsFreeStorageReadAccount removal (closes #170 nethermind half)"
echo "  4. Update each closed item's frontmatter."
echo "  5. Refresh #160's scoreboard."
echo "  6. Promote #184 if all closures handled."

exit $fail
