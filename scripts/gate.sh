#!/bin/bash
# gate.sh WORKTREE LOGDIR: gofmt, vet and every test once. 8 test programs run beside each other, one
# for each fast core; the two packages that take longest (internal/app and internal/dispatch) are cut
# in parts. Then the tests of timing-tests.txt run one after the other, as they measure the clock:
# they failed at random beside the others, or have a limit of a few milliseconds. See AGENTS.md.
if [ -n "${MABUCHII_PANE_ID:-}" ] && [ "${MABUCHII_FULL_LOCAL_GATE:-0}" != "1" ] && [ "${CI:-}" != "true" ] && [ "${MABUCHII_RELEASE_RUNNER:-0}" != "1" ]; then
	echo "gate.sh: blocked inside an agent pane (MABUCHII_PANE_ID=$MABUCHII_PANE_ID)." >&2
	echo "Do not run the full test suite locally — commit and hand in with: mabu queue add --handoff FILE" >&2
	echo "Override only if explicitly requested by the owner: MABUCHII_FULL_LOCAL_GATE=1" >&2
	exit 1
fi
export HERE=$(cd "$(dirname "$0")" && pwd); cd "$1" || exit 1; mkdir -p "$2"; L=$(cd "$2" && pwd); rm -f "$L"/*.log "$L"/*.status "$L"/*.names; export GOWORK=off GOFLAGS=-trimpath L
MOD=$(awk '$1 == "module" { print $2; exit }' go.mod)
MOD=${MOD:-ofam.dev/mabuchii}
export ALONE=$HERE/timing-tests.txt
# Packages, beside internal/app, with tests of that list: once without those tests, once with only them.
export TIMED=$(awk '$1 != "internal/app" { print "./" $1 }' "$ALONE" | sort -u | while read -r p; do [ ! -d "$p" ] || echo "$p"; done)
export TIMED_TESTS="^($(awk '$1 != "internal/app" { print $2 }' "$ALONE" | paste -sd '|' -))\$"
echo "fmt [$(git ls-files '*.go' | xargs gofmt -l)]"
~/bin/heavy bash -c '
go vet ./... > "$L/vet.log" 2>&1 && echo "vet ok" || { echo "vet FAILED"; cat "$L/vet.log"; }
"$HERE/app-tests.sh" build "$L" && PKG=internal/dispatch "$HERE/app-tests.sh" build "$L" || exit 1
timed=$(go list $TIMED)
go test -v -p=2 $(go list ./... | grep -vxF "$timed" | grep -vE "/internal/(app|dispatch)$") > "$L/rest.log" 2>&1 &
go test -v -p=1 -skip "$TIMED_TESTS" $TIMED > "$L/timed.0.log" 2>&1 &
for i in 0 1 2; do "$HERE/app-tests.sh" part "$L" "$i" 4 > /dev/null & done
for i in 0 1; do ALONE= PKG=internal/dispatch "$HERE/app-tests.sh" part "$L" "$i" 2 > /dev/null & done
wait
"$HERE/app-tests.sh" part "$L" 3 4 > /dev/null
go test -v -p=1 -run "$TIMED_TESTS" $TIMED > "$L/timed.1.log" 2>&1'
# All but internal/app goes into rest.log, with a line for the package after its tests, as go test has it.
# Without the list of internal/dispatch no test began: then no package is named as the one that failed.
[ ! -s "$L/dispatch.names" ] || {
	for i in 0 1; do
		cat "$L/dispatch.$i.log" 2>/dev/null
		s=; read -r s _ 2>/dev/null <"$L/dispatch.$i.status"
		[ "$s" = 0 ] && printf 'ok  \t%s/internal/dispatch\tpart %s\n' "$MOD" "$i" || printf 'exit status %s\nFAIL\t%s/internal/dispatch\tpart %s\n' "${s:-255}" "$MOD" "$i"
	done
	cat "$L"/timed.[01].log 2>/dev/null
} >>"$L/rest.log"
echo "packages ok: $([ -f "$L/rest.log" ] && awk -F'\t' '/^ok  \t/ { ok[$2] } /^FAIL\t/ { bad[$2] } END { for (p in ok) n += !(p in bad); print n + 0 }' "$L/rest.log" || echo 0)"
cat "$L/rest.log" "$L"/app.?.log 2>/dev/null | grep -E '^--- FAIL|^panic|^FAIL.*(build|setup)' | sort
status=0
for p in $TIMED; do # both halves of these packages ended
	[ "$(cat "$L"/timed.[01].log 2>/dev/null | grep -cE "^(ok  |FAIL)	[^	]*${p#.}([	 ]|\$)")" = 2 ] || { echo "timing tests: $p DID NOT RUN OR END"; status=1; }
done
ALONE= PKG=internal/dispatch "$HERE/app-tests.sh" count "$L" 2 || status=1
"$HERE/app-tests.sh" check "$L" 4 "$L/rest.log" || status=1
echo "--- actions without a test (that is no failure):"
[ -f "$L/rest.log" ] && grep -A999 'have no test that names them' "$L/rest.log" | awk 'NR == 1 { sub(/^.*go:[0-9]+: /, ""); print; next } !/^        / { exit } { printf "%s ", $1 } END { print "" }'
exit $status
