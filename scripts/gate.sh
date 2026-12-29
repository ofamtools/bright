#!/bin/bash
# gate.sh WORKTREE LOGDIR: gofmt, vet and every test; internal/app runs in 2 parts after the rest
# inside heavy --alone so scheduler contention does not starve timing tests. See AGENTS.md.
export HERE=$(cd "$(dirname "$0")" && pwd); cd "$1" || exit 1; mkdir -p "$2"; L=$(cd "$2" && pwd); rm -f "$L"/*.log; export GOWORK=off GOFLAGS=-trimpath L
echo "fmt [$(git ls-files '*.go' | xargs gofmt -l)]"
~/bin/heavy --alone bash -c '
go vet ./... > "$L/vet.log" 2>&1 && echo "vet ok" || { echo "vet FAILED"; cat "$L/vet.log"; }
"$HERE/app-tests.sh" build "$L" || exit 1
go test -v $(go list ./... | grep -v "/internal/app$") > "$L/rest.log" 2>&1
for i in 0 1; do "$HERE/app-tests.sh" part "$L" "$i" 2 > /dev/null & done; wait'
echo "packages ok: $([ -f "$L/rest.log" ] && grep -c '^ok' "$L/rest.log" || echo 0)"
cat "$L/rest.log" "$L"/app.?.log 2>/dev/null | grep -E '^--- FAIL|^panic|^FAIL.*(build|setup)' | sort
"$HERE/app-tests.sh" check "$L" 2 "$L/rest.log"; status=$?
echo "--- actions without a test (that is no failure):"
[ -f "$L/rest.log" ] && grep -A999 'have no test that names them' "$L/rest.log" | awk 'NR == 1 { sub(/^.*go:[0-9]+: /, ""); print; next } !/^        / { exit } { printf "%s ", $1 } END { print "" }'
exit $status
