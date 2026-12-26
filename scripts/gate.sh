#!/bin/bash
# gate.sh WORKTREE LOGDIR: gofmt, vet and every test, in about a minute; internal/app runs in 4
# parts at once. The orchestrator runs it, on the branch with all finished features. See AGENTS.md.
HERE=$(cd "$(dirname "$0")" && pwd); cd "$1" || exit 1; L=$2; mkdir -p $L; rm -f $L/*.log; export GOWORK=off GOFLAGS=-trimpath L
echo "fmt [$(git ls-files '*.go' | xargs gofmt -l)]"
~/bin/heavy bash -c '
go vet ./... > $L/vet.log 2>&1 && echo "vet ok" || { echo "vet FAILED"; cat $L/vet.log; }
go test -c -o $L/app.test ./internal/app || exit 1
go test $(go list ./... | grep -v "/internal/app$") > $L/rest.log 2>&1 &
cd internal/app; $L/app.test -test.list . | grep -E "^(Test|Example|Fuzz)" > $L/names
for i in 0 1 2 3; do re=$(awk "NR%4==$i" $L/names | paste -sd "|" -); $L/app.test -test.run "^($re)\$" -test.v > $L/app$i.log 2>&1 & done; wait'
echo "packages ok: $(grep -c '^ok' $L/rest.log)  app tests listed: $(wc -l < $L/names) ran: $(cat $L/app?.log | grep -cE '^--- (PASS|FAIL|SKIP)')"
cat $L/rest.log $L/app?.log | grep -E '^--- FAIL|^panic|^FAIL.*(build|setup)' | sort
echo "--- new failures (not in known-failures.txt):"
cat $L/rest.log $L/app?.log | grep -oE 'FAIL: Test[A-Za-z]+' | sed 's/FAIL: //' | sort -u | grep -vxFf "$HERE/known-failures.txt" || true
