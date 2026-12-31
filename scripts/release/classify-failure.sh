#!/bin/bash
# classify-failure.sh LOGS STATUS [OUT]: how bad is it that the test failed? LOGS is the folder in which
# test.sh left said, failed and rest.log, STATUS its exit status. Prints one JSON object, and writes it
# to OUT: {"severity": "real" or "minor", "classification", "reason", "failures": [{"kind", "name",
# "package", "location", "message"}]}.
# real stops a release: it does not build, vet or gofmt, it crashed, there is no room on the disk,
# data can be damaged, or a boundary that must hold is broken (critical_gate). minor does not: a test
# failed (minor_test_failure), or only a limit was crossed (limit_crossed). What cannot be told apart is real. The names and words stand in failure-rules.json.
set -euo pipefail
[ $# -ge 2 ] || { sed -n '2,9s/^# //p' "$0" >&2; exit 2; }
logs=$1 status=$2 out=${3:-}
HERE=$(cd "$(dirname "$0")" && pwd)
rules="$HERE/failure-rules.json"
said="$logs/said" failed="$logs/failed"
test_logs=()
for f in "$logs/rest.log" "$logs"/app.?.log; do [ ! -f "$f" ] || test_logs+=("$f"); done

answer() { # SEVERITY CLASSIFICATION REASON [FAILURES]
	local json
	json=$(jq -cn --arg s "$1" --arg c "$2" --arg r "$3" --argjson f "${4:-[]}" '{severity: $s, classification: $c, reason: $r, failures: $f}')
	[ -z "$out" ] || printf '%s\n' "$json" >"$out"
	printf '%s\n' "$json"
	exit 0
}
has() { [ -f "$2" ] && grep -qE "$1" "$2"; }

[ "$status" != 75 ] && ! has '^infra_error' "$said" || answer real infra_error "The machine is the reason, such as no room on the disk"
[ "$status" != 124 ] || answer real timeout "The test took too long and was ended"
! has '^build FAILED' "$said" || answer real build "It does not build"
! has '^vet FAILED' "$said" || answer real vet "go vet complains"
! has '^fmt \[..*\]$' "$said" || answer real fmt "Not formatted with gofmt"
[ -s "$failed" ] || answer real unknown "It failed and does not say where"
! grep -qxE 'all|fmt|vet' "$failed" || answer real unknown "It failed as a whole, not in single tests"
[ ${#test_logs[@]} -gt 0 ] || answer real unknown "There is no output of the tests"

crash=$(grep -hE '^(panic|fatal error): |^\[signal SIG' "${test_logs[@]}" | head -1 || true)
[ -z "$crash" ] || answer real panic "$crash"
! grep -qE '^FAIL[[:space:]].*\[(build|setup) failed\]' "${test_logs[@]}" || answer real build "A test does not build"
! grep -q '^package ' "$failed" || answer real panic "A package ended without saying which test failed: $(sed -n 's/^package //p' "$failed" | paste -sd ' ' -)"
word=$(jq -r '.critical.output | join("|")' "$rules")
data=$(grep -hE "$word" "${test_logs[@]}" | head -1 || true)
[ -z "$data" ] || answer real critical_data "$data"

# What each failed test wrote, as NAME, the FILE:LINE of its first line, and the texts of all lines. With
# -v the lines come before the result of the test, without it after.
lines=$(awk '
	function root(n) { sub(/\/.*/, "", n); return n }
	/^=== (RUN|NAME|CONT) / { now = root($3); next }
	/^[ \t]*--- (FAIL|PASS|SKIP): / { now = root($3); next }
	/^(ok  |FAIL|PASS)/ { now = ""; next }
	now != "" && match($0, /[A-Za-z0-9_.\/-]+_test\.go:[0-9]+: /) {
		text = substr($0, RSTART + RLENGTH); gsub(/\t/, " ", text)
		if (now in where) { texts[now] = texts[now] "; " text; next }
		where[now] = substr($0, RSTART, RLENGTH - 2); texts[now] = text
	}
	END { for (n in where) print n "\t" where[n] "\t" texts[n] }' "${test_logs[@]}")

failures=$(awk '$1 == "test" { print $2 "\t" $3 }' "$failed" | jq -Rcn --arg lines "$lines" --slurpfile rules "$rules" '
	($lines | split("\n") | map(select(. != "") | split("\t") | {key: .[0], value: {where: .[1], text: (.[2:] | join(" ") | .[:400])}}) | from_entries) as $said
	| $rules[0] as $r
	| [inputs | split("\t") | {package: (.[0] | sub("^.*?/(?<p>(internal|cmd)/)"; "\(.p)") | sub("^\\./"; "")), name: .[1]}
		| . as $t | ($said[$t.name] // {}) as $s
		| {kind: (if any($r.critical.tests[]; . as $c | ($t.package | test($c.package)) and ($t.name | test($c.name))) then "critical_data"
				elif any($r.critical.gates[]?; . as $c | ($t.package | test($c.package)) and ($t.name | test($c.name))) then "critical_gate"
				elif any($r.limits[]; . as $l | $t.name | test($l)) then "limit_crossed"
				else "minor_test_failure" end),
			name: $t.name, package: $t.package,
			location: (if $s.where then (if $s.where | contains("/") then $s.where else "\($t.package)/\($s.where)" end) else $t.package end),
			message: ($s.text // "")}]')
[ "$(jq length <<<"$failures")" -gt 0 ] || answer real unknown "No single test is named"
named() { jq -r --arg kind "$1" '[.[] | select(.kind == $kind) | .name] | join(", ")' <<<"$failures"; }
critical=$(named critical_data) gates=$(named critical_gate)
[ -z "$critical" ] || answer real critical_data "Data can be damaged: $critical" "$failures"
[ -z "$gates" ] || answer real critical_gate "A boundary that must hold is broken: $gates" "$failures"
kind=$(jq -r 'if all(.[]; .kind == "limit_crossed") then "limit_crossed" else "minor_test_failure" end' <<<"$failures")
answer minor "$kind" "$(jq -r 'map(.name) | join(", ")' <<<"$failures")" "$failures"
