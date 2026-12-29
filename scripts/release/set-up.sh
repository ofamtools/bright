#!/bin/bash
# set-up.sh: read and hash-sync the pipelines and the queue from pipelines.json, and say where
# this repo is. Hand-edited records stay untouched; unmodified records update in place. Run anywhere in the repo.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
cd "$HERE"
root=$(git worktree list --porcelain | sed -n '1s/^worktree //p')
bright pipeline read_file --path "$HERE/pipelines.json" --sync
repo=$(bright record list --kind repo --json | jq -r --arg path "$root" '.data[]? | select(.props.path == $path).id' | head -1)
[ -n "$repo" ] || { bright repo sync --path "$root" >/dev/null; repo=$(bright record list --kind repo --json | jq -r --arg path "$root" '.data[]? | select(.props.path == $path).id' | head -1); }
[ -n "$repo" ] || { echo "Bright does not know the repo $root"; exit 1; }
fill() { # KIND ID KEY VALUE, if it is empty
	[ -n "$(bright record list --kind "$1" --json | jq -r --arg id "$2" --arg key "$3" '.data[] | select(.id == $id).props[$key] // ""')" ] ||
		bright record set --kind "$1" --id "$2" --key "$3" --value "$4"
}
for id in $(jq -r '.pipelines[].id' pipelines.json); do fill pipeline "$id" cwd "$root"; done
for id in $(jq -r '.queues[].id' pipelines.json); do fill queue "$id" repoId "$repo"; done
