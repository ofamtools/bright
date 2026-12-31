#!/bin/bash
# send-back.sh ENTRIES BRANCHES OUTPUT TRIES: take these branches out of a release because the test
# fails with them, and hand each in again, so that a new agent repairs it. ENTRIES are the IDs of
# all entries of the release. All but OUTPUT are JSON lists.
set -eo pipefail
[ $# = 4 ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
bin=$(command -v mabu || command -v mab)
reason=$(printf 'The full test fails with this branch\n%s' "$(tail -n 60 <<<"$3" | cut -c1-400)")
"$bin" record list --kind queue_entry --json |
	jq -c --argjson ids "$1" --argjson branches "$2" '.data[] | select(.id as $i | $ids | index($i)) | select(.props.branch as $b | $branches | index($b)) | select(.props.state == "taken")' |
	while read -r entry; do
		of() { jq -r --arg k "$1" '.props[$k] // "" | if type == "object" then tojson else . end' <<<"$entry"; }
		id=$(jq -r .id <<<"$entry")
		# Whoever handed it in is not asked to repair it too.
		"$bin" record set --kind queue_entry --id "$id" --key told --value "Nobody: a new agent repairs it" >/dev/null </dev/null
		"$bin" queue give_back --id "$id" --reason "$reason" --tries "$4" </dev/null
		values=$(of values)
		[ -n "$values" ] || values="{}"
		"$bin" queue add --queueId "$(of queueId)" --branch "$(of branch)" --path "$(of path)" --title "$(of title)" --text "$(of text)" \
			--handoff "$(of handoff)"$'\n\n'"It went into a release and came back: the full test failed with it." \
			--paneId "$(of paneId)" --laneId "$(of laneId)" --taskId "$(of taskId)" --values "$values" </dev/null
	done
