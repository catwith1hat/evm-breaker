#!/usr/bin/env bash
# driver/get_versions.sh — print the current version tag for each audited client.
#
# Several clients require special handling because their release tags are placed
# on release/hotfix branches or side commits that are not ancestors of main:
#
#   reth, revm, erigon — check for an exact v[0-9]* tag at HEAD; otherwise use
#                the most recent stable v[0-9]* tag by creation date and count
#                commits ahead of its tagged commit.
#   ethrex     — check for an exact v[0-9]* tag at HEAD; otherwise extract the
#                version from the most recent "merge release/vX.Y.Z" or
#                "bump version to X.Y.Z" commit on the current branch and count
#                commits ahead of it.
#   nethermind — canonical version lives in
#                src/Nethermind/Directory.Build.props (VersionPrefix/Suffix).
#
# All other clients (go-ethereum, besu, evm2): git describe --tags --always.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"

version_from_describe() {
    git -C "$1" describe --tags --always 2>/dev/null || echo "unknown"
}

exact_release_tag() {
    local dir="$1"
    local tags
    tags=$(git -C "$dir" tag --points-at HEAD --list 'v[0-9]*' 2>/dev/null || true)
    if [[ -z "$tags" ]]; then
        return 0
    fi
    local stable
    stable=$(printf '%s\n' "$tags" | grep -vE '(-rc|-alpha|-beta)' | head -n 1 || true)
    if [[ -n "$stable" ]]; then
        echo "$stable"
    else
        printf '%s\n' "$tags" | head -n 1
    fi
}

version_from_latest_tag() {
    local dir="$1"
    local exact
    exact=$(exact_release_tag "$dir")
    if [[ -n "$exact" ]]; then
        echo "$exact"
        return
    fi

    # Filter to versioned-release tags (`v[0-9]*`) to skip devnet/throwaway tags
    # like `glamsterdam-devnet0` that would otherwise sort newest by creator date.
    local all_tags latest_tag
    all_tags=$(git -C "$dir" tag --sort=-creatordate --list 'v[0-9]*' 2>/dev/null || true)
    latest_tag=$(printf '%s\n' "$all_tags" | grep -vE '(-rc|-alpha|-beta)' | head -n 1 || true)
    if [[ -z "$latest_tag" ]]; then
        latest_tag=$(printf '%s\n' "$all_tags" | head -n 1 || true)
    fi
    if [[ -z "$latest_tag" ]]; then
        git -C "$dir" rev-parse --short HEAD 2>/dev/null || echo "unknown"
        return
    fi

    local tag_commit head_commit head_short ahead
    tag_commit=$(git -C "$dir" rev-list -1 "$latest_tag" 2>/dev/null || true)
    head_commit=$(git -C "$dir" rev-parse HEAD 2>/dev/null || true)
    head_short=$(git -C "$dir" rev-parse --short HEAD 2>/dev/null || echo "unknown")
    if [[ "$tag_commit" == "$head_commit" ]]; then
        echo "$latest_tag"
        return
    fi

    ahead=$(git -C "$dir" rev-list --count "${tag_commit}..HEAD" 2>/dev/null || echo "0")
    if [[ "$ahead" -eq 0 ]]; then
        # HEAD is strictly behind latest_tag; fall back to git describe.
        version_from_describe "$dir"
    else
        printf "%s-%s-g%s\n" "$latest_tag" "$ahead" "$head_short"
    fi
}

# ── go-ethereum ───────────────────────────────────────────────────────────────
printf "%-18s %s\n" "go-ethereum" "$(version_from_describe "$ROOT/vendor/go-ethereum")"

# ── besu ──────────────────────────────────────────────────────────────────────
printf "%-18s %s\n" "besu" "$(version_from_describe "$ROOT/vendor/besu")"

# ── reth (release tags since v2.9.0 live on release branches off main) ────────
printf "%-18s %s\n" "reth" "$(version_from_latest_tag "$ROOT/vendor/reth")"

# ── evm2 (reth's EVM crate, replacing revm) ───────────────────────────────────
if [[ -d "$ROOT/vendor/evm2" ]]; then
    printf "%-18s %s\n" "evm2" "$(version_from_describe "$ROOT/vendor/evm2")"
fi

# ── revm (v120+ tagged off side release commits, not ancestors of main) ───────
printf "%-18s %s\n" "revm" "$(version_from_latest_tag "$ROOT/vendor/revm")"

# ── erigon (build-time version injection, tags on release branches) ───────────
printf "%-18s %s\n" "erigon" "$(version_from_latest_tag "$ROOT/vendor/erigon")"

# ── nethermind (version in Directory.Build.props) ─────────────────────────────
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

# ── ethrex (release tags on release branches, merged back via release PRs) ────
dir="$ROOT/vendor/ethrex"
exact=$(exact_release_tag "$dir")
if [[ -n "$exact" ]]; then
    printf "%-18s %s\n" "ethrex" "$exact"
else
    bump_line=$(git -C "$dir" log --oneline 2>/dev/null | \
        grep -iE "(bump version to |merge release/)v?[0-9]+\.[0-9]+\.[0-9]+" | head -n 1 || true)
    if [[ -z "$bump_line" ]]; then
        printf "%-18s %s\n" "ethrex" "$(version_from_describe "$dir")"
    else
        bump_hash=$(echo "$bump_line" | cut -d' ' -f1)
        version=$(echo "$bump_line" | grep -oE 'v?[0-9]+\.[0-9]+\.[0-9]+' | head -n 1)
        [[ "$version" != v* ]] && version="v$version"
        ahead=$(git -C "$dir" rev-list --count "${bump_hash}..HEAD" 2>/dev/null || echo "0")
        head_short=$(git -C "$dir" rev-parse --short HEAD)
        if [[ "$ahead" -eq 0 ]]; then
            printf "%-18s %s\n" "ethrex" "$version"
        else
            printf "%-18s %s-%s-g%s\n" "ethrex" "$version" "$ahead" "$head_short"
        fi
    fi
fi
