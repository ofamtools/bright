#!/bin/bash
# new-failures.sh LOG...: what failed in the output of go test, split by known-failures.txt.
# Exit status 1 if anything is new. gate.sh and GitHub Actions both use it.
set -o pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
# A package can also fail without a failed test: it does not build, panics or runs out of time.
failed=$(awk '
	FNR == 1 { tests = 0 }
	/^--- FAIL: / { print $3; tests++ }
	/^(panic|fatal error): / { print "PANIC in " FILENAME ": " $0 }
	/^FAIL\t/ { if (!tests || /\[(build|setup) failed\]/) print "PACKAGE " $2 " " $3 " " $4; tests = 0 }
	/^ok  \t/ { tests = 0 }' "$@" | sort -u) || exit 1
echo "--- known failures (in known-failures.txt):"
grep -xFf "$HERE/known-failures.txt" <<<"$failed"
echo "--- new failures (not in known-failures.txt):"
! grep -vxFf "$HERE/known-failures.txt" <<<"$failed" | grep .
