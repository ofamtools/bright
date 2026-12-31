#!/bin/bash
# test.sh FOLDER: targeted local gate for a checkout (owner rule 2026-12-29:
# run targeted tests only locally — changed packages + internal/archtest — and
# leave the full test suite to GitHub Actions). What failed is kept for
# test-again.sh, and how bad it is in classification.json (classify-failure.sh);
# what passed is not tested again. Set MABUCHII_FULL_LOCAL_GATE=1
# to run the legacy full gate.sh locally.
[ -d "$1" ] || { sed -n '2,7s/^# //p' "$0"; exit 2; }
HERE=$(cd "$(dirname "$0")" && pwd)
release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}
logs=$release_work/gate
mkdir -p "$logs" && rm -f "$logs/failed" "$logs/classification.json"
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
		find "$tmpbase" -maxdepth 1 -type d \( -name 'mabuchii-try-*' -o -name 'bright-try-*' \) -mmin +120 -exec rm -rf {} + 2>/dev/null || true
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

if [ "${MABUCHII_FULL_LOCAL_GATE:-0}" = "1" ]; then
	"$HERE/limit.sh" 3600 "$HERE/../gate.sh" "$1" "$logs" 2>&1 | tee "$logs/said"
	status=${PIPESTATUS[0]}
else
	# Targeted local gate: gofmt + build + vet + go test on changed packages + internal/archtest only.
	# Full test suite runs on GitHub Actions after push.
	rm -f "$logs"/*.log "$logs/said"
	base=$(git -C "$1" merge-base origin/main HEAD 2>/dev/null || git -C "$1" rev-parse HEAD~1 2>/dev/null || git -C "$1" rev-parse HEAD)
	changed=$(git -C "$1" diff --name-only "$base"..HEAD 2>/dev/null || true)
	go_files=$(printf '%s\n' "$changed" | grep '\.go$' || true)
	pkgs=""
	while IFS= read -r f; do
		[ -n "$f" ] || continue
		case "$f" in
		cmd/*|internal/*)
			dir="./$(dirname "$f")"
			if [ -d "$1/$dir" ] && ls "$1/$dir"/*.go >/dev/null 2>&1; then
				pkgs="$pkgs"$'\n'"$dir"
			fi
			;;
		*.go)
			pkgs="$pkgs"$'\n'"."
			;;
		esac
	done <<<"$changed"
	if printf '%s\n' "$changed" | grep -qE '^(cmd|internal)/.*\.(go|json)$|^go\.(mod|sum)$'; then
		pkgs="$pkgs"$'\n'"./internal/archtest"
	fi
	# What a frame draws comes from these, so internal/app looks at every page then (see below).
	if printf '%s\n' "$changed" | grep -qE '^internal/(app|page|store|daemon|mux|pipeline)/.*\.(go|json)$'; then
		pkgs="$pkgs"$'\n'"./internal/app"
	fi
	pkgs=$(printf '%s\n' "$pkgs" | awk 'NF' | sort -u)

	export GOWORK=off GOFLAGS=-trimpath
	{
		fmt_bad=""
		if [ -n "$go_files" ]; then
			fmt_bad=$(cd "$1" && while IFS= read -r f; do [ -f "$f" ] && gofmt -l "$f"; done <<<"$go_files")
		fi
		echo "fmt [$fmt_bad]"
		if [ -n "$fmt_bad" ]; then
			exit 1
		fi
		echo "targeted packages: $(printf '%s' "$pkgs" | tr '\n' ' ')"
		"$HERE/limit.sh" 900 ~/bin/heavy bash -c '
			set -o pipefail
			cd "$1" || exit 1
			L="$2"
			PKGS="$3"
			CHANGED="$4"
			go build ./... >"$L/build.log" 2>&1 && echo "build ok" || { echo "build FAILED"; cat "$L/build.log"; exit 1; }
			if [ -n "$PKGS" ]; then
				go vet $PKGS >"$L/vet.log" 2>&1 && echo "vet ok" || { echo "vet FAILED"; cat "$L/vet.log"; exit 1; }
				# Split giant monolith packages (internal/app, internal/dispatch) to only Test* functions
				# in changed *_test.go files locally — GitHub Actions runs the full suite after push.
				# TestFramesReadNoTables runs always: no page that reads or waits in a frame goes out.
				SMALL_PKGS=$(printf "%s\n" "$PKGS" | grep -vE "^\./internal/(app|dispatch)$" || true)
				: >"$L/rest.log"
				rc=0
				if [ -n "$SMALL_PKGS" ]; then
					go test -v -count=1 -p=2 $SMALL_PKGS >>"$L/rest.log" 2>&1 || rc=$?
				fi
				for big in ./internal/app ./internal/dispatch; do
					printf "%s\n" "$PKGS" | grep -qx "$big" || continue
					tfiles=$(printf "%s\n" "$CHANGED" | grep "^${big#./}/.*_test\.go$" || true)
					always=
					[ "$big" != ./internal/app ] || always=TestFramesReadNoTables
					if [ -n "$tfiles$always" ]; then
						tnames=$({ echo "$always"; for tf in $tfiles; do [ -f "$tf" ] && sed -n "s/^func \(Test[A-Za-z0-9_]*\)(.*/\1/p" "$tf"; done; } | sed "/^$/d" | sort -u | paste -sd "|" -)
						if [ -n "$tnames" ]; then
							go test -v -count=1 -run "^(${tnames})$" "$big" >>"$L/rest.log" 2>&1 || rc=$?
						else
							go test -c -o /dev/null "$big" >>"$L/rest.log" 2>&1 || rc=$?
						fi
					else
						go test -c -o /dev/null "$big" >>"$L/rest.log" 2>&1 || rc=$?
					fi
				done
				grep -E "^(ok  |FAIL|--- FAIL:|panic:)" "$L/rest.log" | tail -n 80
				exit $rc
			else
				echo "vet ok"
				echo "no Go packages changed; skipping targeted go test"
				: >"$L/rest.log"
			fi
		' _ "$1" "$logs" "$pkgs" "$changed"
	} 2>&1 | tee "$logs/said"
	status=${PIPESTATUS[0]}
fi

if [ "$status" != 0 ] && grep -qi 'no space left on device' "$logs/said" "$logs/build.log" "$logs/vet.log" "$logs/rest.log" "$logs"/app.?.log 2>/dev/null; then
	echo "infra_error: low_disk (no space left on device during test)"
	exit 75
fi

new=
{
	grep -q '^fmt \[..*\]$' "$logs/said" && echo "fmt"
	grep -q '^vet FAILED' "$logs/said" && echo "vet"
	grep -q '^build FAILED' "$logs/said" && echo "all"
	if [ "$status" != 0 ]; then
		new=$("$HERE/../new-failures.sh" "$logs"/rest.log "$logs"/app.?.log 2>/dev/null | sed '1,/^--- new failures/d')
		if [ -n "$new" ]; then
			new=$new awk 'BEGIN { split(ENVIRON["new"], n, "\n"); for (i in n) want[n[i]] = 1 }
				FNR == 1 { k = 0 }
				/^--- FAIL: / && ($3 in want) { t[++k] = $3 }
				/^(FAIL|ok  )\t/ { for (i = 1; i <= k; i++) print "test", $2, t[i]; k = 0 }' "$logs/rest.log"
			grep -hE '^--- FAIL: ' "$logs"/app.?.log 2>/dev/null | awk '{print $3}' | sort -u | grep -xF "$new" | sed 's|^|test ./internal/app |'
			sed -n 's/^PACKAGE \([^ ]*\).*/package \1/p' <<<"$new"
			grep -q '^PANIC in .*app\.' <<<"$new" && echo "package ./internal/app"
		fi
	fi
} | sort -u >"$logs/failed"

# If every failure was already in scripts/known-failures.txt, treat as passing.
if [ "$status" != 0 ] && [ ! -s "$logs/failed" ] && [ -f "$logs/rest.log" ] && ! grep -qE '^(build FAILED|vet FAILED|fmt \[..*\])$' "$logs/said"; then
	if [ -z "$new" ] && grep -q '^FAIL	' "$logs/rest.log"; then
		echo "all failures are in known-failures.txt; passing targeted gate"
		status=0
	fi
fi
[ "$status" = 0 ] || [ -s "$logs/failed" ] || echo all >"$logs/failed"

[ ! -s "$logs/failed" ] || { echo "--- what is tried with each branch alone:"; cat "$logs/failed"
	echo "--- how bad it is:"; "$HERE/classify-failure.sh" "$logs" "$status" "$logs/classification.json"; exit 1; }
echo "$files" >>"$logs/passed"
