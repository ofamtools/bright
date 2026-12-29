#!/bin/bash
# tidy-up.sh QUEUE: remove the branches and folders of all that went out. A folder in which somebody
# is, or was a moment ago, stays until the next time. Then the main checkout, where this has to run,
# goes on to the newest main if nothing is in the way. It never fails a release.
[ -n "$1" ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
entries=$(bright record list --kind queue_entry --json 2>/dev/null || echo '{}')
out=$(jq -r --arg q "$1" '.data[]?.props | select(.queueId == $q and .state == "done") | "\(.branch) \(.readyCommit)"' <<<"$entries" |
	sort -u | while read -r branch commit; do ! git show-ref --verify --quiet "refs/heads/$branch" || echo "$branch $commit"; done)
[ -z "$out" ] || "$(dirname "$0")/limit.sh" 300 bright worktree cleanup_merged --path "$PWD" --branches "$(cut -d' ' -f1 <<<"$out" | paste -sd, -)" --commits "$(cut -d' ' -f2 <<<"$out" | paste -sd, -)" || true

# Clean stale/orphaned branch worktrees under ~/.cache/bright-release/branches/ and old /tmp/bright-try-* dirs.
release_work=${RELEASE_WORK:-$HOME/.cache/bright-release}
active_branches=$(jq -r --arg q "$1" '.data[]?.props | select(.queueId == $q and (.state == "getting_ready" or .state == "ready" or .state == "taken" or .state == "waits_for_you")) | .branch // empty' <<<"$entries" | sort -u)
finished_branches=$(jq -r --arg q "$1" '.data[]?.props | select(.queueId == $q and (.state == "done" or .state == "closed")) | .branch // empty' <<<"$entries" | sort -u)
if [ -d "$release_work/branches" ]; then
	for d in "$release_work/branches"/*; do
		[ -d "$d" ] || continue
		if ! git -C "$d" rev-parse --git-dir >/dev/null 2>&1; then
			[ -n "$(find "$d" -maxdepth 0 -mmin +10 2>/dev/null)" ] && rm -rf "$d" 2>/dev/null || true
			continue
		fi
		br=$(git -C "$d" symbolic-ref --short -q HEAD 2>/dev/null || true)
		if [ -n "$br" ]; then
			if ! git show-ref --verify --quiet "refs/heads/$br"; then
				[ -z "$(git -C "$d" status --porcelain 2>/dev/null)" ] && { git worktree remove --force "$d" 2>/dev/null || rm -rf "$d" 2>/dev/null || true; }
			elif grep -qxF "$br" <<<"$finished_branches" && ! grep -qxF "$br" <<<"$active_branches"; then
				[ -z "$(git -C "$d" status --porcelain 2>/dev/null)" ] && git worktree remove "$d" 2>/dev/null || true
			fi
		elif [ -n "$(find "$d" -maxdepth 0 -mmin +120 2>/dev/null)" ] && [ -z "$(git -C "$d" status --porcelain 2>/dev/null)" ]; then
			git worktree remove "$d" 2>/dev/null || true
		fi
	done
fi
for tmpbase in /tmp "${TMPDIR%/}"; do
	[ -n "$tmpbase" ] && [ -d "$tmpbase" ] || continue
	find "$tmpbase" -maxdepth 1 -type d -name 'bright-try-*' -mmin +120 -exec rm -rf {} + 2>/dev/null || true
done
git worktree prune 2>/dev/null || true

[ "$(git symbolic-ref --short -q HEAD)" != main ] || git merge --quiet --ff-only origin/main 2>&1 | tail -2
exit 0
