#!/bin/bash
# folder.sh BRANCH: the folder that has this branch, as {"path": ...}. Run it in the repo. When no
# folder has it, one is made for it.
set -eo pipefail
branch=$1
[ -n "$branch" ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
git show-ref --verify --quiet "refs/heads/$branch" || { echo "There is no branch $branch here"; exit 1; }
of() { git worktree list --porcelain | awk -v b="branch refs/heads/$branch" '/^worktree /{p = substr($0, 10)} $0 == b {print p; exit}'; }
path=$(of)
if [ ! -d "$path" ]; then
	git worktree prune
	path=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}/branches/${branch//\//-}
	mkdir -p "$(dirname "$path")"
	git worktree add --quiet "$path" "$branch" >&2 || exit 1
fi
jq -n --arg path "$path" '{path: $path}'
