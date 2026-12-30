#!/bin/bash
# serial-prep.sh ENTRY_IDS_JSON BRANCHES_JSON COMMITS_JSON: prepare a single serial release checkout
# off origin/main. Fetches origin/main, merges the 1 taken branch into ~/.cache/bright-release/merged,
# and prints pure JSON {"answer","folder","scripts","merged","commits","base","commit","tag"}.
# On merge conflict, immediately gives the entry back with forward-moving instructions and returns
# answer="clashed" so the queue advances to the next ready branch without stalling.
set -euo pipefail
[ $# -ge 3 ] || { sed -n '2,6s/^# //p' "$0" >&2; exit 2; }
entry_ids_json=$1
branches_json=$2
commits_json=$3

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mab || command -v bright)
release_work=${RELEASE_WORK:-$HOME/.cache/bright-release}
merged_dir="$release_work/merged"
mkdir -p "$release_work"

perl -e 'alarm 120; exec @ARGV' git fetch --quiet origin >&2

entry_id=$(printf '%s' "$entry_ids_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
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
	reason="Merge conflict with origin/main on: ${clashed:-unknown files}. Fetch origin/main, merge or rebase $branch forward onto current origin/main, reconcile upstream changes, verify targeted tests, commit, and hand it in again."
	if [ -n "$entry_id" ] && [ -n "$bin" ]; then
		"$bin" queue give_back --id "$entry_id" --reason "$reason" >&2
		if [ -n "${BRIGHT_ARTIFACTS_DIR:-}" ]; then
			mkdir -p "$BRIGHT_ARTIFACTS_DIR"
			printf '%s\n' "$reason" >"$BRIGHT_ARTIFACTS_DIR/given-back"
		fi
	else
		echo "clash: $reason" >&2
		exit 1
	fi
	jq -cn \
		--arg scripts "$HERE" \
		--arg base "$base" \
		--arg reason "$reason" \
		'{
			givenBack: true,
			reason: $reason,
			folder: "",
			scripts: $scripts,
			merged: [],
			commits: [],
			base: $base,
			commit: "",
			tag: ""
		}'
	exit 0
fi

head_commit=$(git -C "$merged_dir" rev-parse HEAD)
last_tag=$(git tag -l 'v0.3.*' | sort -V | tail -n 1)
next_patch=$(( ${last_tag##*.} + 1 ))
tag="v0.3.${next_patch}"

jq -cn \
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
