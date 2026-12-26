#!/bin/bash
# test.sh FOLDER: the full test of a checkout, once, with the scripts beside this one and not with
# those of the checkout. What failed is kept, for test-again.sh. What passed
# is not tested again.
[ -d "$1" ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
HERE=$(cd "$(dirname "$0")" && pwd)
logs=${RELEASE_WORK:-$HOME/.cache/bright-release}/gate
mkdir -p "$logs" && rm -f "$logs/failed"
files=$(git -C "$1" rev-parse 'HEAD^{tree}') && [ -z "$(git -C "$1" status --porcelain)" ] || { echo "Something in $1 is not committed"; exit 1; }
grep -qxs "$files" "$logs/passed" && { echo "The test passed already, for the same files"; exit 0; }
"$HERE/limit.sh" 3600 "$HERE/../gate.sh" "$1" "$logs" 2>&1 | tee "$logs/said"
status=${PIPESTATUS[0]}
{
	grep -q '^fmt \[..*\]$' "$logs/said" && echo "fmt"
	grep -q '^vet FAILED' "$logs/said" && echo "vet"
	if [ "$status" != 0 ]; then
		new=$("$HERE/../new-failures.sh" "$logs"/rest.log "$logs"/app.?.log 2>/dev/null | sed '1,/^--- new failures/d')
		# The package of a failed test is in the line after the tests of that package.
		awk -v new="$new" 'BEGIN { split(new, n, "\n"); for (i in n) want[n[i]] = 1 }
			FNR == 1 { k = 0 }
			/^--- FAIL: / && ($3 in want) { t[++k] = $3 }
			/^(FAIL|ok  )\t/ { for (i = 1; i <= k; i++) print "test", $2, t[i]; k = 0 }' "$logs/rest.log"
		grep -hE '^--- FAIL: ' "$logs"/app.?.log 2>/dev/null | awk '{print $3}' | sort -u | grep -xF "$new" | sed 's|^|test ./internal/app |'
		sed -n 's/^PACKAGE \([^ ]*\).*/package \1/p' <<<"$new"
		grep -q '^PANIC in .*app\.' <<<"$new" && echo "package ./internal/app"
	fi
} | sort -u >"$logs/failed"
[ "$status" = 0 ] || [ -s "$logs/failed" ] || echo all >"$logs/failed"
[ ! -s "$logs/failed" ] || { echo "--- what is tried with each branch alone:"; cat "$logs/failed"; exit 1; }
echo "$files" >>"$logs/passed"
