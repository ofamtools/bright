#!/bin/bash
# build-and-sign.sh FOLDER COMMIT TAG: build the release binary via build.sh and Developer ID sign
# it via sign.sh in one step, printing pure JSON {"program": FILE} on stdout.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 3 ] || { sed -n '2,3s/^# //p' "$0" >&2; exit 2; }

build_json=$("$HERE/build.sh" "$1" "$2" "$3")
program=$(printf '%s\n' "$build_json" | jq -r '.program // ""')
[ -n "$program" ] && [ -x "$program" ] || { echo "build.sh did not produce an executable program: $build_json" >&2; exit 1; }

"$HERE/sign.sh" "$program" >&2
jq -n --arg program "$program" '{program: $program}'
