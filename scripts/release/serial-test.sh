#!/bin/bash
# serial-test.sh ENTRY_IDS_JSON BRANCHES_JSON FOLDER: run targeted local release tests (test.sh)
# inside a clean MABUCHII_/MAB_-free subshell. A real problem gives the entry back with the failing
# summary and forward-moving instructions, so that the queue advances to the next ready branch. A minor
# one (classify-failure.sh) does not hold the release up: it is written to deferred-repairs.json, and
# serial-ship.sh reports it and starts a repair for a later release. The setting
# queue.forward_moving_release turns that off. Infra errors (exit 75) still fail the run.
set -euo pipefail
[ $# -ge 3 ] || { sed -n '2,8s/^# //p' "$0" >&2; exit 2; }
entry_ids_json=$1
branches_json=$2
folder=$3

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mabu || command -v mab)
release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}
artifacts_dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
logs="$release_work/gate"

entry_id=$(printf '%s' "$entry_ids_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
branch=$(printf '%s' "$branches_json" | jq -r 'if type == "array" then (.[0] // "") else . end')

if [ -n "$artifacts_dir" ] && [ -f "$artifacts_dir/given-back" ]; then
	jq -cn '{skipped: true}'
	exit 0
fi

# What later steps need to know of the entry: which it is, and which release it repairs.
if [ -n "$artifacts_dir" ]; then
	mkdir -p "$artifacts_dir"
	rm -f "$artifacts_dir/deferred-repairs.json"
	printf '%s\n' "$entry_ids_json" >"$artifacts_dir/entries.json"
	"$HERE/repair-of.sh" "$entry_ids_json" >"$artifacts_dir/repair.json"
fi

rc=0
(
	for v in $(compgen -v MABUCHII_ || true) $(compgen -v MAB_ || true) $(compgen -v BRIGHT_ || true); do
		unset "$v"
	done
	"$HERE/test.sh" "$folder"
) >&2 || rc=$?

if [ "$rc" -eq 0 ]; then
	jq -cn '{passed: true}'
	exit 0
fi

# Exit 75 = infrastructure failure (e.g. low disk); do not blame or give back the branch.
if [ "$rc" -eq 75 ]; then
	exit 75
fi

# test.sh writes no classification when it could not begin. That is real, as is all that is unclear.
class_file="$logs/classification.json"
severity=real classification=unknown
if [ -s "$class_file" ]; then
	severity=$(jq -r '.severity // "real"' "$class_file")
	classification=$(jq -r '.classification // "unknown"' "$class_file")
fi
if [ "$severity" = minor ] && [ -n "$artifacts_dir" ] &&
	[ "$("$HERE/release-setting.sh" queue.forward_moving_release true)" = true ]; then
	"$HERE/defer-failure.sh" "$class_file" "Targeted tests of the release" >&2
	jq -c '{passed: false, goesOn: true, classification, failed: [.failures[].name]}' "$artifacts_dir/deferred-repairs.json"
	exit 0
fi

failed_list=""
if [ -s "$logs/failed" ]; then
	failed_list=$(head -n 20 "$logs/failed" | paste -sd '; ' -)
fi
tail_out=""
if [ -s "$logs/said" ]; then
	tail_out=$(tail -n 25 "$logs/said")
fi
reason="Targeted release gate failed after merging ${branch:-branch} with origin/main ($classification): ${failed_list:-check gate logs}."
if [ -n "$tail_out" ]; then
	reason="${reason}

${tail_out}"
fi
reason="${reason}

Fetch origin/main, rebase main onto origin/main, rebase ${branch:-your branch} onto main, fix the critical failure (check only critical gates: gofmt, go build ./..., go vet, and the specific critical gate above — minor test or limit_crossed failures ship forward to kick-off-repair.sh), commit, and hand it in again."

if [ -n "$entry_id" ] && [ -n "$bin" ]; then
	# Spawn/dedupe repair first so repairPaneId/told are wired before give_back triggers tellOf,
	# avoiding waking the original pane alongside the fresh repair agent.
	"$HERE/limit.sh" 120 "$HERE/spawn-branch-repair.sh" "$entry_id" "$branch" "failure" "$reason" >&2 || true
	"$bin" queue give_back --id "$entry_id" --reason "$reason" >&2
	if [ -n "$artifacts_dir" ]; then
		mkdir -p "$artifacts_dir"
		printf '%s\n' "$reason" >"$artifacts_dir/given-back"
	fi
	jq -cn --arg reason "$reason" '{givenBack: true, reason: $reason}'
	exit 0
fi

echo "$reason" >&2
exit "$rc"
