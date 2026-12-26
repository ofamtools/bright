#!/bin/bash
# app-tests.sh: every test of internal/app once, in parts that run beside each other. gate.sh
# runs the parts on one machine, GitHub Actions in a job for each. Go lists the names, so a new
# test, example or fuzz test is in a part by itself.
#   build DIR              the test program and the list of its tests
#   part DIR I N           part I of N, from 0; status 1 if it has a new failure or did not finish
#   check DIR N [LOG...]   all parts together, and the output of other tests, if any
# A part leaves app.I.names (all tests, as its program lists them), app.I.log and app.I.status.
set -o pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
say() { echo "app tests: $*"; }

# check_parts DIR N "I...": 1 if a test of these parts did not run exactly once.
check_parts() {
	local dir=$1 n=$2 parts=$3 i status bad=0 first= want ran
	for i in $parts; do
		if ! [ -s "$dir/app.$i.names" ] || ! [ -f "$dir/app.$i.log" ]; then say "PART $i of $n IS MISSING"; bad=1; continue; fi
		if ! [ -s "$dir/app.$i.status" ]; then say "PART $i of $n DID NOT END"; bad=1; continue; fi
		read -r status of <"$dir/app.$i.status"
		[ "$of" = "$n" ] || { say "PART $i is one of $of, not of $n"; bad=1; }
		# Go ends with 1 when a test failed. Then the log names the test.
		[ "$status" = 0 ] || { [ "$status" = 1 ] && grep -aq '^--- FAIL: ' "$dir/app.$i.log"; } ||
			{ say "PART $i of $n DIED with status $status"; bad=1; }
		[ -n "$first" ] || first=$i
		cmp -s "$dir/app.$first.names" "$dir/app.$i.names" || { say "PART $i lists other tests than part $first"; bad=1; }
	done
	[ -n "$first" ] || return 1
	want=$(awk -v n="$n" -v parts=" $parts " 'index(parts, " " (NR-1)%n " ")' "$dir/app.$first.names" | sort)
	ran=$(for i in $parts; do cat "$dir/app.$i.log" 2>/dev/null; done |
		LC_ALL=C sed -nE 's/^--- (PASS|FAIL|SKIP): ([^ ]+) \(.*/\2/p' | sort)
	if [ "$want" != "$ran" ]; then
		bad=1
		diff <(echo "$want") <(echo "$ran") | sed -nE 's/^< /app tests: DID NOT RUN OR END /p; s/^> /app tests: RAN ONCE TOO OFTEN /p'
	fi
	say "$(wc -l <"$dir/app.$first.names" | tr -d ' ') listed, $(echo "$want" | grep -c .) in parts [$parts] of $n, $(echo "$ran" | grep -c .) ran"
	return $bad
}

dir=$2
case $1 in
build)
	mkdir -p "$dir" && rm -f "$dir"/app.[0-9]*.* "$dir/app.names" &&
		go test -c -trimpath -o "$dir/app.test" ./internal/app &&
		(cd internal/app && "$dir/app.test" -test.list .) | grep -E '^(Test|Example|Fuzz)' >"$dir/app.names"
	;;
part)
	i=$3 n=$4
	[ -s "$dir/app.names" ] && [ "$i" -lt "$n" ] || { say "build first, then parts 0 to $((n - 1))"; exit 1; }
	rm -f "$dir/app.$i".*
	cp "$dir/app.names" "$dir/app.$i.names"
	re=$(awk -v n="$n" -v i="$i" '(NR-1)%n == i' "$dir/app.names" | paste -sd '|' -)
	# The flags are those of go test. A part that hangs says where after 10 minutes.
	(cd internal/app && "$dir/app.test" -test.paniconexit0 -test.timeout=10m -test.v -test.run "^($re)\$") </dev/null >"$dir/app.$i.log" 2>&1
	echo "$? $n" >"$dir/app.$i.status"
	check_parts "$dir" "$n" "$i"
	bad=$?
	"$HERE/new-failures.sh" "$dir/app.$i.log" && [ "$bad" = 0 ]
	;;
check)
	n=$3
	shift 3
	check_parts "$dir" "$n" "$(seq -s ' ' 0 $((n - 1)) | sed 's/ *$//')"
	bad=$?
	logs=()
	for f in "$dir"/app.[0-9]*.log; do [ ! -f "$f" ] || logs+=("$f"); done
	[ $(($# + ${#logs[@]})) -gt 0 ] && "$HERE/new-failures.sh" "$@" "${logs[@]}" && [ "$bad" = 0 ]
	;;
*)
	sed -n '2,8p' "$0" | cut -c3-
	exit 2
	;;
esac
