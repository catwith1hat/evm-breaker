#!/usr/bin/env bash
# driver/get_versions.sh — print the current version tag for each audited client.
#
# Most clients: git describe --tags (lightweight tags included).
#
# ethrex special case: ethrex release tags (v10.0.0 etc.) are placed on
# hotfix branches that diverge from main before being published, so they
# are never ancestors of origin/main and git describe walks back to a
# stale v4.x tag.  Instead we extract the version from the most recent
# "bump version" commit on the current branch and count commits ahead of it.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# ── generic clients ──────────────────────────────────────────────────────────
for client in go-ethereum besu erigon nethermind reth revm; do
    dir="$ROOT/$client"
    tag=$(git -C "$dir" describe --tags --always 2>/dev/null || echo "unknown")
    printf "%-18s %s\n" "$client" "$tag"
done

# ── ethrex (special case) ────────────────────────────────────────────────────
dir="$ROOT/ethrex"

# Find the most recent commit whose subject line contains a version bump.
bump_line=$(git -C "$dir" log --oneline | grep -iE "bump version to v?[0-9]+\.[0-9]+\.[0-9]+" | head -1)

if [[ -z "$bump_line" ]]; then
    # Fallback: git describe --tags
    tag=$(git -C "$dir" describe --tags --always 2>/dev/null || echo "unknown")
    printf "%-18s %s\n" "ethrex" "$tag"
else
    bump_hash=$(echo "$bump_line" | cut -d' ' -f1)
    version=$(echo "$bump_line" | grep -oE 'v?[0-9]+\.[0-9]+\.[0-9]+' | head -1)
    [[ "$version" != v* ]] && version="v$version"

    ahead=$(git -C "$dir" rev-list "${bump_hash}..HEAD" | wc -l | tr -d ' ')
    head_short=$(git -C "$dir" rev-parse --short HEAD)

    if [[ "$ahead" -eq 0 ]]; then
        printf "%-18s %s\n" "ethrex" "$version"
    else
        printf "%-18s %s-%s-g%s\n" "ethrex" "$version" "$ahead" "$head_short"
    fi
fi
