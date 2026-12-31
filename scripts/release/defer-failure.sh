#!/bin/bash
# defer-failure.sh CLASSIFICATION_FILE STEP: write a minor failure (what classify-failure.sh said) to
# deferred-repairs.json of this run, beside what stands there already. The release goes on, and
# kick-off-repair.sh reads it when the tag is known.
set -euo pipefail
artifacts_dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
[ $# = 2 ] && [ -n "$artifacts_dir" ] || { sed -n '2,4s/^# //p' "$0" >&2; exit 2; }
file="$artifacts_dir/deferred-repairs.json"
mkdir -p "$artifacts_dir"
[ -s "$file" ] || echo '{}' >"$file"
jq --arg step "$2" --arg at "$(date -u +%FT%TZ)" --slurpfile new "$1" '
	((.failures // []) + ($new[0].failures | map(. + {step: $step})) | unique_by([.package, .name])) as $all
	| {classification: (if all($all[]; .kind == "limit_crossed") then "limit_crossed" else "minor_test_failure" end),
		at: (.at // $at), failures: $all,
		repair: "After the release is out an agent gets a lane and a branch of its own, repairs this there, and hands it in for a later release"}' \
	"$file" >"$file.tmp" && mv "$file.tmp" "$file"
echo "It is minor, so the release goes on: $(jq -r '[.failures[].name] | join(", ")' "$file")"
