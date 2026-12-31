#!/bin/bash
# app-tests.sh: every test of internal/app once, in parts that run beside each other. gate.sh
# runs the parts on one machine, GitHub Actions in a job for each. Go lists the names, so a new
# test, example or fuzz test is in a part by itself.
#   build DIR              the test program and the list of its tests
#   part DIR I N           part I of N, from 0; status 1 if it has a new failure or did not finish
#   count DIR N            1 if a test of all parts together did not run exactly once
#   check DIR N [LOG...]   that, and new failures there or in the output of other tests, if any
# A part leaves app.I.names (all tests, as its program lists them), app.I.log and app.I.status.
# PKG=internal/dispatch does it for that package, with dispatch.I.log. With ALONE=timing-tests.txt
# the tests in that list are the last part, for running it alone, and the others share the rest.
set -o pipefail
if [ -n "${MABUCHII_PANE_ID:-}" ] && [ "${MABUCHII_FULL_LOCAL_GATE:-0}" != "1" ] && [ "${CI:-}" != "true" ] && [ "${MABUCHII_RELEASE_RUNNER:-0}" != "1" ]; then
	echo "app-tests.sh: blocked inside an agent pane (MABUCHII_PANE_ID=$MABUCHII_PANE_ID)." >&2
	echo "Do not run the full internal/app test suite locally — commit and hand in with: mabu queue add --handoff FILE" >&2
	echo "Override only if explicitly requested by the owner: MABUCHII_FULL_LOCAL_GATE=1" >&2
	exit 1
fi
HERE=$(cd "$(dirname "$0")" && pwd)
PKG=${PKG:-internal/app} p=${PKG##*/}
say() { echo "$p tests: $*"; }

# tests_of NAMES N "I...": the tests of these parts of N.
tests_of() {
	awk -v n="$2" -v parts=" $3 " -v alone="$ALONE" -v pkg="$PKG" '
		BEGIN { while (alone != "" && (getline line <alone) > 0) { split(line, f, " "); if (f[1] == pkg) last[f[2]] } }
		$1 in last { if (index(parts, " " (n - 1) " ")) print; next }
		index(parts, " " (k++ % (alone == "" ? n : n - 1)) " ")' "$1"
}

# check_parts DIR N "I...": 1 if a test of these parts did not run exactly once.
check_parts() {
	local dir=$1 n=$2 parts=$3 i status bad=0 first= want ran
	for i in $parts; do
		if ! [ -s "$dir/$p.$i.names" ] || ! [ -f "$dir/$p.$i.log" ]; then say "PART $i of $n IS MISSING"; bad=1; continue; fi
		if ! [ -s "$dir/$p.$i.status" ]; then say "PART $i of $n DID NOT END"; bad=1; continue; fi
		read -r status of <"$dir/$p.$i.status"
		[ "$of" = "$n" ] || { say "PART $i is one of $of, not of $n"; bad=1; }
		# Go ends with 1 when a test failed. Then the log names the test.
		[ "$status" = 0 ] || { [ "$status" = 1 ] && grep -aq '^--- FAIL: ' "$dir/$p.$i.log"; } ||
			{ say "PART $i of $n DIED with status $status"; bad=1; }
		[ -n "$first" ] || first=$i
		cmp -s "$dir/$p.$first.names" "$dir/$p.$i.names" || { say "PART $i lists other tests than part $first"; bad=1; }
	done
	[ -n "$first" ] || return 1
	want=$(tests_of "$dir/$p.$first.names" "$n" "$parts" | sort)
	ran=$(for i in $parts; do cat "$dir/$p.$i.log" 2>/dev/null; done |
		LC_ALL=C sed -nE 's/^--- (PASS|FAIL|SKIP): ([^ ]+) \(.*/\2/p' | sort)
	if [ "$want" != "$ran" ]; then
		bad=1
		diff <(echo "$want") <(echo "$ran") | sed -nE "s/^< /$p tests: DID NOT RUN OR END /p; s/^> /$p tests: RAN ONCE TOO OFTEN /p"
	fi
	say "$(wc -l <"$dir/$p.$first.names" | tr -d ' ') listed, $(echo "$want" | grep -c .) in parts [$parts] of $n, $(echo "$ran" | grep -c .) ran"
	return $bad
}

dir=$2
case $1 in
build)
	mkdir -p "$dir" && rm -f "$dir/$p".[0-9]*.* "$dir/$p.names" &&
		go test -c -trimpath -o "$dir/$p.test" "./$PKG" &&
		(cd "$PKG" && "$dir/$p.test" -test.list .) | grep -E '^(Test|Example|Fuzz)' >"$dir/$p.names"
	;;
part)
	i=$3 n=$4
	[ -s "$dir/$p.names" ] && [ "$i" -lt "$n" ] || { say "build first, then parts 0 to $((n - 1))"; exit 1; }
	rm -f "$dir/$p.$i".*
	cp "$dir/$p.names" "$dir/$p.$i.names"
	re=$(tests_of "$dir/$p.names" "$n" "$i" | paste -sd '|' -)
	# The flags are those of go test. A part that hangs says where after 10 minutes.
	(cd "$PKG" && "$dir/$p.test" -test.paniconexit0 -test.timeout=10m -test.v -test.run "^($re)\$") </dev/null >"$dir/$p.$i.log" 2>&1
	echo "$? $n" >"$dir/$p.$i.status"
	check_parts "$dir" "$n" "$i"
	bad=$?
	"$HERE/new-failures.sh" "$dir/$p.$i.log" && [ "$bad" = 0 ]
	;;
count)
	check_parts "$dir" "$3" "$(seq -s ' ' 0 $(($3 - 1)) | sed 's/ *$//')"
	;;
check)
	"$0" count "$dir" "$3"
	bad=$?
	shift 3
	logs=()
	for f in "$dir/$p".[0-9]*.log; do [ ! -f "$f" ] || logs+=("$f"); done
	[ $(($# + ${#logs[@]})) -gt 0 ] && "$HERE/new-failures.sh" "$@" "${logs[@]}" && [ "$bad" = 0 ]
	;;
*)
	sed -n '2,11p' "$0" | cut -c3-
	exit 2
	;;
esac
