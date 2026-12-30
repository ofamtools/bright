#!/bin/bash
# build.sh FOLDER COMMIT TAG: build the program of a release from a checkout that is at COMMIT, and
# print {"program": FILE}. The programs of the last 10 releases are kept.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 3 ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
programs=${RELEASE_WORK:-$HOME/.cache/bright-release}/programs
program=$programs/mabu-$3
cd "$1"
[ "$(git rev-parse HEAD)" = "$2" ] && [ -z "$(git status --porcelain)" ] || { echo "$1 is not at $2, or something in it is not committed"; exit 1; }
mkdir -p "$programs"
if [ -x "$program" ] && "$program" version --json | jq -e --arg v "$3" --arg c "$(git rev-parse --short HEAD)" '.data | .version == $v and .commit == $c' >/dev/null; then
	jq -n --arg program "$program" '{program: $program}' # it was built already
	exit 0
fi
log=$(mktemp) && trap 'rm -f "$log" "$program.new"' EXIT
mod=$(awk '$1 == "module" { print $2; exit }' go.mod)
at="${mod:-bright}/internal/buildinfo"
pkg=./cmd/mabu
[ -d "$pkg" ] || pkg=./cmd/mab
[ -d "$pkg" ] || pkg=./cmd/bright
GOWORK=off GOFLAGS=-trimpath "$HERE/limit.sh" 1800 ~/bin/heavy go build -o "$program.new" \
	-ldflags "-s -w -X $at.Version=$3 -X $at.Commit=$(git rev-parse --short HEAD) -X $at.BuildDate=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
	"$pkg" >"$log" 2>&1 || { tail -40 "$log"; exit 1; }
mv -f "$program.new" "$program"
{ ls -t "$programs"/mabu-v* "$programs"/mab-v* "$programs"/bright-v* 2>/dev/null || true; } | tail -n +11 | while read -r old; do rm -f "$old"; done
jq -n --arg program "$program" '{program: $program}'
