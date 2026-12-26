#!/bin/bash
# plain-news.sh TITLES TEXTS >FILE: the news made from the titles and texts of what was handed in, for
# when no written entry passed the check. Both are JSON lists.
set -eo pipefail
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
jq -n --argjson titles "$1" --argjson texts "$2" '
	def line: gsub("\\s+"; " ") | gsub("\\bg [1-9]\\b"; "the page") | .[:200];
	{summary: ($titles | map(line) | join(", ")),
	 changes: [range($titles | length) as $i | {text: ($titles[$i] | line),
		look: ((($texts[$i] // "") | line) as $t | if $t == "" then "Nothing new on the screen was described" else $t end)}]}'
