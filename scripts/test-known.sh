#!/bin/bash
# test-known.sh ARGS...: go test -v ARGS, which fails only for failures that known-failures.txt
# does not name.
HERE=$(cd "$(dirname "$0")" && pwd); log=$(mktemp); trap 'rm -f "$log"' EXIT
go test -v "$@" 2>&1 | tee "$log"
status=${PIPESTATUS[0]}
"$HERE/new-failures.sh" "$log" || exit 1
[ "$status" = 0 ] || grep -q '^--- FAIL: ' "$log" || exit "$status"
