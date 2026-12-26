#!/bin/bash
# newest.sh: the newest version that is out and whose program is kept here, as {"tag": ...}. Run it
# in the repo.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
"$HERE/limit.sh" 120 git fetch --quiet --tags origin >&2
for tag in $(git tag --merged origin/main --sort=-v:refname --list 'v[0-9]*' | head -20); do
	[ -x "${RELEASE_WORK:-$HOME/.cache/bright-release}/programs/bright-$tag" ] || continue
	jq -n --arg tag "$tag" '{tag: $tag}'
	exit 0
done
echo "No program of a version that is out is kept here"
exit 1
