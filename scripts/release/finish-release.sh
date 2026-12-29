#!/bin/bash
# finish-release.sh QUEUE_ID: finish a release run idempotently:
# 1. Mark any remaining taken entries of this run (or its restart chain) as queue.done.
# 2. If a newer built release is not yet installed and running, start install-a-version.
# 3. Clean up merged worktrees and branches via tidy-up.sh.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 1 ] && [ -n "$1" ] || { sed -n '2,5s/^# //p' "$0" >&2; exit 2; }
queue_id=$1
bin=$(command -v mab || command -v bright)
run_id=${BRIGHT_RUN_ID:-${MAB_RUN_ID:-}}

# 1. Mark any remaining taken entries of this run chain as done (no-op if none).
if [ -n "$run_id" ]; then
	runs_json=$("$bin" record list --kind run --json 2>/dev/null || echo '{}')
	run_ids_json=$(jq -nc --arg start "$run_id" --argjson runs "$runs_json" '
		(($runs.data // []) | map({(.id): (.props.goesOnFrom // "")}) | add // {}) as $prev |
		def walk($cur; $depth):
			if ($cur == "" or $depth >= 12) then []
			else [$cur] + walk(($prev[$cur] // ""); $depth + 1)
			end;
		walk($start; 0) | unique
	' 2>/dev/null || jq -nc --arg id "$run_id" '[$id]')
	entries_json=$("$bin" record list --kind queue_entry --json 2>/dev/null || echo '{}')
	taken_branches=$(jq -c --arg q "$queue_id" --argjson rids "$run_ids_json" \
		'[.data[]? | select(.props.queueId == $q and .props.state == "taken" and (.props.runId as $r | $rids | index($r))) | .props.branch | select(type == "string" and length > 0)] | unique' \
		<<<"$entries_json" 2>/dev/null || echo '[]')
	if [ "$(jq 'length' <<<"$taken_branches" 2>/dev/null || echo 0)" -gt 0 ]; then
		"$bin" queue done --branches "$taken_branches" --runId "$run_id" >&2
	fi
fi

# 2. Start install-a-version if a newer built release is waiting to be installed.
tag=""
if newest_json=$("$HERE/newest.sh" left 2>/dev/null); then
	tag=$(printf '%s\n' "$newest_json" | jq -r '.tag // ""' 2>/dev/null || true)
	if [ -n "$tag" ]; then
		vals=$(jq -nc --arg tag "$tag" '{tag: $tag}')
		"$bin" pipeline run --id install-a-version --values "$vals" --wait=false >&2
	fi
fi

# 3. Tidy up merged branches and stale worktrees (never fails a release).
"$HERE/tidy-up.sh" "$queue_id" >&2 || true

jq -n --arg tag "$tag" '{installedTag: $tag}'
