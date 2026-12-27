#!/bin/bash
# tidy-up.sh QUEUE: remove the branches and folders of all that went out. A folder in which somebody
# is, or was a moment ago, stays until the next time. Then the main checkout, where this has to run,
# goes on to the newest main if nothing is in the way. If something is, Bright asks the owner about
# it. It never fails a release.
[ -n "$1" ] || { sed -n '2,5s/^# //p' "$0"; exit 2; }
out=$(bright record list --kind queue_entry --json | jq -r --arg q "$1" '.data[]?.props | select(.queueId == $q and .state == "done") | "\(.branch) \(.readyCommit)"' |
	sort -u | while read -r branch commit; do ! git show-ref --verify --quiet "refs/heads/$branch" || echo "$branch $commit"; done)
[ -z "$out" ] || "$(dirname "$0")/limit.sh" 300 bright worktree cleanup_merged --path "$PWD" --branches "$(cut -d' ' -f1 <<<"$out" | paste -sd, -)" --commits "$(cut -d' ' -f2 <<<"$out" | paste -sd, -)" || true
"$(dirname "$0")/limit.sh" 300 bright repo move_on --path "$PWD" 2>&1 || echo "The main folder was not moved on"
exit 0
