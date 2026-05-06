#!/usr/bin/env bash
# driver/get_versions.sh — print the current version tag for each audited client.
#
# Three clients require special handling because their release tags are placed
# on hotfix/release branches that are not ancestors of main:
#
#   ethrex     — extract version from the most recent "bump version" commit
#                on the current branch; count commits ahead of it.
#   erigon     — version is injected at build time via ldflags (no static
#                constant); use the most recent tag by creation date and count
#                commits ahead of its tagged commit.
#   nethermind — canonical version lives in
#                src/Nethermind/Directory.Build.props (VersionPrefix/Suffix).
#
# All other clients: git describe --tags --always (works correctly).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

version_from_describe() {
    git -C "$1" describe --tags --always 2>/dev/null || echo "unknown"
}

# ── go-ethereum ───────────────────────────────────────────────────────────────
printf "%-18s %s\n" "go-ethereum" "$(version_from_describe "$ROOT/vendor/go-ethereum")"

# ── besu ──────────────────────────────────────────────────────────────────────
printf "%-18s %s\n" "besu" "$(version_from_describe "$ROOT/vendor/besu")"

# ── reth ──────────────────────────────────────────────────────────────────────
printf "%-18s %s\n" "reth" "$(version_from_describe "$ROOT/vendor/reth")"

# ── revm ──────────────────────────────────────────────────────────────────────
printf "%-18s %s\n" "revm" "$(version_from_describe "$ROOT/vendor/revm")"

# ── erigon (special: build-time version injection, tags not on main) ──────────
# Filter to versioned-release tags (`v[0-9]*`) to skip devnet/throwaway tags
# like `glamsterdam-devnet0` that get added between audits and would otherwise
# become the "latest" by creator-date.
dir="$ROOT/vendor/erigon"
latest_tag=$(git -C "$dir" tag --sort=-creatordate --list 'v[0-9]*' 2>/dev/null | head -1)
if [[ -z "$latest_tag" ]]; then
    printf "%-18s %s\n" "erigon" "$(git -C "$dir" rev-parse --short HEAD)"
else
    tag_commit=$(git -C "$dir" rev-list -1 "$latest_tag" 2>/dev/null)
    ahead=$(git -C "$dir" rev-list "${tag_commit}..HEAD" 2>/dev/null | wc -l | tr -d ' ')
    head_short=$(git -C "$dir" rev-parse --short HEAD)
    if [[ "$ahead" -eq 0 ]]; then
        printf "%-18s %s\n" "erigon" "$latest_tag"
    else
        printf "%-18s %s-%s-g%s\n" "erigon" "$latest_tag" "$ahead" "$head_short"
    fi
fi

# ── nethermind (special: version in Directory.Build.props) ───────────────────
dir="$ROOT/vendor/nethermind"
props="$dir/src/Nethermind/Directory.Build.props"
if [[ -f "$props" ]]; then
    prefix=$(grep -oPm1 '(?<=<VersionPrefix>)[^<]+' "$props" 2>/dev/null || echo "")
    suffix=$(grep -oPm1 '(?<=<VersionSuffix>)[^<]+' "$props" 2>/dev/null || echo "")
    head_short=$(git -C "$dir" rev-parse --short HEAD)
    if [[ -n "$suffix" ]]; then
        printf "%-18s %s-%s-g%s\n" "nethermind" "$prefix" "$suffix" "$head_short"
    else
        printf "%-18s %s-g%s\n" "nethermind" "$prefix" "$head_short"
    fi
else
    printf "%-18s %s\n" "nethermind" "$(version_from_describe "$dir")"
fi

# ── ethrex (special: release tags on hotfix branches, not on main) ────────────
dir="$ROOT/vendor/ethrex"
bump_line=$(git -C "$dir" log --oneline 2>/dev/null | \
    grep -iE "bump version to v?[0-9]+\.[0-9]+\.[0-9]+" | head -1)
if [[ -z "$bump_line" ]]; then
    printf "%-18s %s\n" "ethrex" "$(version_from_describe "$dir")"
else
    bump_hash=$(echo "$bump_line" | cut -d' ' -f1)
    version=$(echo "$bump_line" | grep -oE 'v?[0-9]+\.[0-9]+\.[0-9]+' | head -1)
    [[ "$version" != v* ]] && version="v$version"
    ahead=$(git -C "$dir" rev-list "${bump_hash}..HEAD" 2>/dev/null | wc -l | tr -d ' ')
    head_short=$(git -C "$dir" rev-parse --short HEAD)
    if [[ "$ahead" -eq 0 ]]; then
        printf "%-18s %s\n" "ethrex" "$version"
    else
        printf "%-18s %s-%s-g%s\n" "ethrex" "$version" "$ahead" "$head_short"
    fi
fi
