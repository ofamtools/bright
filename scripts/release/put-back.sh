#!/bin/bash
# put-back.sh ANSWER CLASHED_JSON CLASHES_JSON: return any clashed branches from out-merge to the
# queue for the next release. Exits 0 when ANSWER is "merged" so the release continues; exits 1 when
# ANSWER is "nothing_new" or "none" so the pipeline routes cleanly to out-finish.
set -euo pipefail
[ $# = 3 ] || { sed -n '2,4s/^# //p' "$0" >&2; exit 2; }
answer=$1 clashed=$2 clashes=$3
bin=$(command -v mabu || command -v mab)
run_id=${MABUCHII_RUN_ID:-${MAB_RUN_ID:-}}

clashed_count=$(jq 'if type == "array" then length else 0 end' <<<"$clashed" 2>/dev/null || echo 0)
if [ "$clashed_count" -gt 0 ]; then
	if ! "$bin" queue put_back --branches "$clashed" --runId "$run_id" --reason "It was left out of this release: $clashes" >&2; then
		echo "infra_error: queue.put_back failed" >&2
		exit 75
	fi
fi

if [ "$answer" = "merged" ]; then
	echo "Put back $clashed_count clashed branches; proceeding with release"
	exit 0
fi
echo "Nothing to release ($answer); put back $clashed_count clashed branches"
exit 1
