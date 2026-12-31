#!/bin/bash
# set-up.sh: read the pipelines and the queue from pipelines.json, and say where this repo is. Run it
# anywhere in the repo, again after the file changed: then what nobody edited in Mabuchii follows the
# file. What was edited there stays, and is named.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE"
root=$(git worktree list --porcelain | sed -n '1s/^worktree //p')
bin=$(command -v mabu || command -v mab)
"$bin" pipeline read_file --path "$HERE/pipelines.json" --sync
repo=$("$bin" record list --kind repo --json | jq -r --arg path "$root" '.data[]? | select(.props.path == $path).id' | head -1)
[ -n "$repo" ] || { "$bin" repo sync --path "$root" >/dev/null; repo=$("$bin" record list --kind repo --json | jq -r --arg path "$root" '.data[]? | select(.props.path == $path).id' | head -1); }
[ -n "$repo" ] || { echo "Mabuchii does not know the repo $root"; exit 1; }
fill() { # KIND ID KEY VALUE, if it is empty
	[ -n "$("$bin" record list --kind "$1" --json | jq -r --arg id "$2" --arg key "$3" '.data[] | select(.id == $id).props[$key] // ""')" ] ||
		"$bin" record set --kind "$1" --id "$2" --key "$3" --value "$4"
}
for id in $(jq -r '.pipelines[].id' pipelines.json); do fill pipeline "$id" cwd "$root"; done
for id in $(jq -r '.queues[].id' pipelines.json); do fill queue "$id" repoId "$repo"; done
