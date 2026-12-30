#!/bin/bash
# repair-of.sh ENTRY_IDS_JSON: what the entries of a queue repair, as {"repairOf", "repairRoot",
# "repairAttempt"} of the one that was tried most often. {} when none is a repair, or nobody can say it.
[ $# = 1 ] || { sed -n '2,3s/^# //p' "$0" >&2; exit 2; }
bin=$(command -v mab || command -v bright) || { echo '{}'; exit 0; }
found=$("$bin" record list --kind queue_entry --json 2>/dev/null | jq -c --argjson ids "$1" '
	($ids | if type == "array" then . else [.] end) as $ids
	| [.data[]? | select(.id as $id | $ids | index($id)) | .props | select((.repairOf // "") != "")
		| {repairOf, repairRoot: (.repairRoot // .repairOf), repairAttempt: (.repairAttempt // 1)}]
	| max_by(.repairAttempt) // {}' 2>/dev/null) || found=
printf '%s\n' "${found:-{\}}"
