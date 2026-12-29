#!/bin/bash
# serial-prep.sh BRANCHES_JSON COMMITS_JSON: prepare a single serial release checkout off origin/main.
# Fetches origin/main, extracts scripts/release, merges the 1 taken branch into
# ~/.cache/bright-release/merged (failing immediately on clash), computes the next v0.3.X tag,
# and prints pure JSON {"folder","scripts","merged","commits","base","commit","tag"}.
set -euo pipefail
[ $# -ge 2 ] || { sed -n '2,5s/^# //p' "$0" >&2; exit 2; }
branches_json=$1
commits_json=$2

HERE=$(cd "$(dirname "$0")" && pwd)
release_work=${RELEASE_WORK:-$HOME/.cache/bright-release}
merged_dir="$release_work/merged"
mkdir -p "$release_work"

perl -e 'alarm 120; exec @ARGV' git fetch --quiet origin >&2

branch=$(printf '%s' "$branches_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
commit=$(printf '%s' "$commits_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
[ -n "$branch" ] || { echo "no branch taken" >&2; exit 1; }

target="${commit:-$branch}"
git rev-parse --verify "${target}^{commit}" >/dev/null 2>&1 || target="$branch"
git rev-parse --verify "${target}^{commit}" >/dev/null 2>&1 || { echo "commit or branch $target not found" >&2; exit 1; }

base=$(git rev-parse origin/main)
git worktree remove --force "$merged_dir" >/dev/null 2>&1 || rm -rf "$merged_dir"
git worktree prune >/dev/null 2>&1 || true
git worktree add --detach --quiet "$merged_dir" "$base" >&2

if ! git -C "$merged_dir" merge --no-ff --no-edit "$target" >&2; then
	clashed=$(git -C "$merged_dir" diff --name-only --diff-filter=U | paste -sd ', ' -)
	git -C "$merged_dir" merge --abort >/dev/null 2>&1 || true
	echo "clash: $branch conflicts with origin/main on: ${clashed:-unknown files}" >&2
	exit 1
fi

head_commit=$(git -C "$merged_dir" rev-parse HEAD)
last_tag=$(git tag -l 'v0.3.*' | sort -V | tail -n 1)
next_patch=$(( ${last_tag##*.} + 1 ))
tag="v0.3.${next_patch}"

jq -n \
	--arg folder "$merged_dir" \
	--arg scripts "$HERE" \
	--arg branch "$branch" \
	--arg commit "$head_commit" \
	--arg origCommit "${commit:-$head_commit}" \
	--arg base "$base" \
	--arg tag "$tag" \
	'{
		folder: $folder,
		scripts: $scripts,
		merged: [$branch],
		commits: [$origCommit],
		base: $base,
		commit: $commit,
		tag: $tag
	}'
