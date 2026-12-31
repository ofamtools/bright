#!/bin/bash
# test-again.sh: only what failed in the last test.sh, in the folder you are in. That takes seconds.
HERE=$(cd "$(dirname "$0")" && pwd)
failed=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}/gate/failed
[ -s "$failed" ] || { echo "The last test failed nowhere"; exit 0; }
! grep -qx all "$failed" || exec "$HERE/../gate.sh" "$PWD" "$(mktemp -d)"
export GOWORK=off GOFLAGS=-trimpath failed
exec "$HERE/limit.sh" 1500 ~/bin/heavy bash -c '
bad=0
! grep -qx fmt $failed || { list=$(git ls-files "*.go" | xargs gofmt -l); [ -z "$list" ] || { echo "gofmt: $list"; bad=1; }; }
! grep -qx vet $failed || go vet ./... || bad=1
folder() { echo "./internal/${1##*/internal/}"; }
for p in $(awk "\$1 == \"package\" {print \$2}" $failed); do
	case $p in */cmd/*) dir=./cmd/${p##*/cmd/} ;; *) dir=$(folder $p) ;; esac
	[ ! -d "$dir" ] || go test -count=1 $dir || bad=1
done
for p in $(awk "\$1 == \"test\" {print \$2}" $failed | sort -u); do
	case $p in */cmd/*) dir=./cmd/${p##*/cmd/} ;; *) dir=$(folder $p) ;; esac
	names=$(awk -v p=$p "\$1 == \"test\" && \$2 == p {print \$3}" $failed | paste -sd "|" -)
	[ ! -d "$dir" ] || go test -count=1 -run "^($names)\$" $dir || bad=1
done
exit $bad'
