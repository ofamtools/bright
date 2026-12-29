#!/bin/bash
# test.sh FOLDER: the full test of a checkout, once, with the scripts beside this one and not with
# those of the checkout. What failed is kept, for test-again.sh. What passed
# is not tested again.
[ -d "$1" ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
HERE=$(cd "$(dirname "$0")" && pwd)
release_work=${RELEASE_WORK:-$HOME/.cache/bright-release}
logs=$release_work/gate
mkdir -p "$logs" && rm -f "$logs/failed"
files=$(git -C "$1" rev-parse 'HEAD^{tree}') && [ -z "$(git -C "$1" status --porcelain)" ] || { echo "Something in $1 is not committed"; exit 1; }
grep -qxs "$files" "$logs/passed" && { echo "The test passed already, for the same files"; exit 0; }

# Pre-flight disk guard: free stale scratch/cache space under 15 GiB, refuse under 8 GiB.
avail_kb() {
	local p=$1
	while [ -n "$p" ] && [ ! -e "$p" ]; do
		local next=${p%/*}
		[ "$next" != "$p" ] || break
		p=${next:-/}
	done
	df -Pk "${p:-/}" 2>/dev/null | awk 'NR==2 {print $4}'
}
gocache=$(go env GOCACHE 2>/dev/null || true)
min_avail_kb() {
	local min="" p kb
	for p in "${TMPDIR:-/tmp}" "$gocache" "$release_work"; do
		[ -n "$p" ] || continue
		kb=$(avail_kb "$p")
		case "$kb" in
		''|*[!0-9]*) continue ;;
		esac
		if [ -z "$min" ] || [ "$kb" -lt "$min" ]; then
			min=$kb
		fi
	done
	printf '%s' "$min"
}
avail=$(min_avail_kb)
if [ -n "$avail" ] && [ "$avail" -lt 15728640 ]; then
	for tmpbase in /tmp "${TMPDIR%/}"; do
		[ -n "$tmpbase" ] && [ -d "$tmpbase" ] || continue
		find "$tmpbase" -maxdepth 1 -type d -name 'bright-try-*' -mmin +120 -exec rm -rf {} + 2>/dev/null || true
	done
	git -C "$1" worktree prune 2>/dev/null || true
	rm -f "$logs"/*.log "$logs/said"
	if [ -f "$logs/flakes" ] && [ "$(wc -c <"$logs/flakes")" -gt 2097152 ]; then
		tail -n 200 "$logs/flakes" >"$logs/flakes.tmp" && mv "$logs/flakes.tmp" "$logs/flakes"
	fi
	if [ -n "$gocache" ] && [ -d "$gocache" ]; then
		cache_kb=$(du -sk "$gocache" 2>/dev/null | awk '{print $1}')
		if [ -n "$cache_kb" ] && [ "$cache_kb" -gt 10485760 ]; then
			go clean -cache 2>/dev/null || true
		fi
	fi
	avail=$(min_avail_kb)
fi
if [ -n "$avail" ] && [ "$avail" -lt 8388608 ]; then
	avail_gib=$(awk -v kb="$avail" 'BEGIN { printf "%.1f", kb / 1048576 }')
	echo "infra_error: low_disk (${avail_gib} GiB free; need at least 8.0 GiB)"
	exit 75
fi

"$HERE/limit.sh" 3600 "$HERE/../gate.sh" "$1" "$logs" 2>&1 | tee "$logs/said"
status=${PIPESTATUS[0]}
if [ "$status" != 0 ] && grep -qi 'no space left on device' "$logs/said" "$logs/vet.log" "$logs/rest.log" "$logs"/app.?.log 2>/dev/null; then
	echo "infra_error: low_disk (no space left on device during test)"
	exit 75
fi
new=
{
	grep -q '^fmt \[..*\]$' "$logs/said" && echo "fmt"
	grep -q '^vet FAILED' "$logs/said" && echo "vet"
	if [ "$status" != 0 ]; then
		new=$("$HERE/../new-failures.sh" "$logs"/rest.log "$logs"/app.?.log 2>/dev/null | sed '1,/^--- new failures/d')
		# The package of a failed test is in the line after the tests of that package.
		# The awk of macOS takes no value of several lines with -v.
		new=$new awk 'BEGIN { split(ENVIRON["new"], n, "\n"); for (i in n) want[n[i]] = 1 }
			FNR == 1 { k = 0 }
			/^--- FAIL: / && ($3 in want) { t[++k] = $3 }
			/^(FAIL|ok  )\t/ { for (i = 1; i <= k; i++) print "test", $2, t[i]; k = 0 }' "$logs/rest.log"
		grep -hE '^--- FAIL: ' "$logs"/app.?.log 2>/dev/null | awk '{print $3}' | sort -u | grep -xF "$new" | sed 's|^|test ./internal/app |'
		sed -n 's/^PACKAGE \([^ ]*\).*/package \1/p' <<<"$new"
		grep -q '^PANIC in .*app\.' <<<"$new" && echo "package ./internal/app"
	fi
} | sort -u >"$logs/failed"
[ "$status" = 0 ] || [ -s "$logs/failed" ] || echo all >"$logs/failed"

# Targeted flake confirmation: if only 1..3 unit tests failed (no fmt/vet/build/panic), re-run
# them once sequentially inside heavy --alone before triggering out-find. Only when every test ran
# to its end: a part of internal/app that died or was ended by the limit says nothing about the rest.
if [ "$status" = 1 ] && [ -s "$logs/failed" ] && grep -q '^app tests: .* ran$' "$logs/said" &&
	! grep -qE '^(app|dispatch|timing) tests: .*(PART |DID NOT RUN|RAN ONCE TOO OFTEN)' "$logs/said" && ! grep -qv '^test ' "$logs/failed" &&
	! grep -qE '^(panic|fatal error|signal): |^exit status ([2-9]|1[0-9])' "$logs/rest.log" "$logs"/app.?.log 2>/dev/null; then
	targets=$(awk '$1 == "test" { t = $3; sub(/\/.*/, "", t); print $2, t }' "$logs/failed" | sort -u)
	count=$(awk 'NF { c++ } END { print c + 0 }' <<<"$targets")
	if [ "$count" -ge 1 ] && [ "$count" -le 3 ]; then
		export GOWORK=off GOFLAGS=-trimpath
		if "$HERE/limit.sh" 600 ~/bin/heavy --alone bash -c '
			set -e
			cd "$1"
			while read -r pkg tname; do
				[ -n "$pkg" ] || continue
				case "$pkg" in
					./*) dir="$pkg" ;;
					*/cmd/*) dir="./cmd/${pkg##*/cmd/}" ;;
					*/internal/*) dir="./internal/${pkg##*/internal/}" ;;
					*) dir="." ;;
				esac
				[ -d "$dir" ] || exit 1
				esc=$(printf "%s" "$tname" | sed "s/[^A-Za-z0-9_]/\\\\&/g")
				go test -count=1 -run "^${esc}\$" "$dir" </dev/null
			done <<<"$2"
		' _ "$1" "$targets" >"$logs/flake-recheck.log" 2>&1; then
			ts=$(date -u '+%Y-%m-%dT%H:%M:%SZ')
			while read -r pkg tname; do
				[ -n "$pkg" ] || continue
				printf '%s flaky_warning %s %s\n' "$ts" "$pkg" "$tname" >>"$logs/flakes"
			done <<<"$targets"
			echo "flaky_warning: passed on isolated re-check: $(tr '\n' '; ' <<<"$targets")"
			rm -f "$logs/failed"
			echo "$files" >>"$logs/passed"
			exit 0
		fi
		if grep -qi 'no space left on device' "$logs/flake-recheck.log" 2>/dev/null; then
			echo "infra_error: low_disk (no space left on device during flake re-check)"
			exit 75
		fi
	fi
fi

[ ! -s "$logs/failed" ] || { echo "--- what is tried with each branch alone:"; cat "$logs/failed"; exit 1; }
echo "$files" >>"$logs/passed"
