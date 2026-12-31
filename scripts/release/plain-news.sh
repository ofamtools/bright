#!/bin/bash
# plain-news.sh TITLES TEXTS >FILE: the news made from the titles and texts of what was handed in, for
# when no written entry passed the check. Both are JSON lists. When the release repairs an earlier one,
# as repair.json of the run or a title says, the news have it as "repairOf" and in the summary.
set -eo pipefail
[ $# = 2 ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
known='{}'
artifacts_dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
[ -z "$artifacts_dir" ] || [ ! -s "$artifacts_dir/repair.json" ] || known=$(cat "$artifacts_dir/repair.json")
jq -n --argjson titles "$1" --argjson texts "$2" --argjson known "$known" '
	def line: gsub("\\s+"; " ") | gsub("\\bg [1-9]\\b"; "the page") | .[:200];
	(first(($known.repairOf // empty), ($titles[] | capture("\\brepairs:?\\s+(?<tag>v\\d+\\.\\d+\\.\\d+)\\b"; "i").tag)) // null) as $of
	| ($titles | map(line) | join(", ")) as $summary
	| {summary: (if $of and ($summary | ascii_downcase | contains("repairs \($of)") | not) then "Repairs \($of): \($summary)" else $summary end),
	 changes: [range($titles | length) as $i | {text: ($titles[$i] | line),
		look: ((($texts[$i] // "") | line) as $t | if $t == "" then "Nothing new on the screen was described" else $t end)}]}
	| if $of then . + {repairOf: $of} else . end'
