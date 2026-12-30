#!/bin/bash
# newest.sh [LEFT]: the newest version that is out and whose program is kept here, as {"tag": ...}. With
# LEFT it is 1 when that one is installed and runs already, or when there is none. Run it in the repo.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
"$HERE/limit.sh" 120 git fetch --quiet --tags origin >&2
programs=${RELEASE_WORK:-$HOME/.cache/bright-release}/programs
bin=~/bin/mabu
[ -x "$bin" ] || bin=~/bin/mab
[ -x "$bin" ] || bin=~/bin/bright
for tag in $(git tag --merged origin/main --sort=-v:refname --list 'v[0-9]*' | head -20); do
	[ -x "$programs/mabu-$tag" ] || [ -x "$programs/mab-$tag" ] || [ -x "$programs/bright-$tag" ] || continue
	if [ -n "$1" ] && [ "$("$bin" version --json | jq -r .data.version)" = "$tag" ] && "$HERE/check-running.sh" >/dev/null 2>&1; then
		echo "$tag is installed and runs already"
		exit 1
	fi
	jq -n --arg tag "$tag" '{tag: $tag}'
	exit 0
done
echo "No program of a version that is out is kept here"
exit 1
