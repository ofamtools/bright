#!/bin/bash
# prep-branch.sh BRANCH SCRIPTS_DIR: resolve (or create) the branch worktree folder and print
# {"folder": SCRIPTS_DIR, "path": WORKTREE_PATH}. Run it in the repo.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0" >&2; exit 2; }
branch=$1 scripts_dir=$2
folder_json=$("$HERE/folder.sh" "$branch")
path=$(printf '%s\n' "$folder_json" | jq -r '.path // ""')
[ -n "$path" ] && [ -d "$path" ] || { echo "Failed to resolve worktree path for $branch" >&2; exit 1; }
jq -n --arg folder "$scripts_dir" --arg path "$path" '{folder: $folder, path: $path}'
