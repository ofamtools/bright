#!/bin/bash
# tidy-up.sh QUEUE: remove the branches and folders of all that went out. A folder in which somebody
# is, or was a moment ago, stays until the next time. Then the main checkout, where this has to run,
# goes on to the newest main if nothing is in the way. It never fails a release.
[ -n "$1" ] || { sed -n '2,4s/^# //p' "$0"; exit 2; }
bin=$(command -v mabu || command -v mab)
entries=$("$bin" record list --kind queue_entry --json 2>/dev/null || echo '{}')
out=$(jq -r --arg q "$1" '.data[]?.props | select(.queueId == $q and .state == "done" and (.branch // "") != "" and (.readyCommit // "") != "") | "\(.branch) \(.readyCommit)"' <<<"$entries" |
	sort -u | while read -r branch commit; do ! git show-ref --verify --quiet "refs/heads/$branch" || echo "$branch $commit"; done)
[ -z "$out" ] || "$(dirname "$0")/limit.sh" 300 "$bin" worktree cleanup_merged --path "$PWD" --branches "$(cut -d' ' -f1 <<<"$out" | paste -sd, -)" --commits "$(cut -d' ' -f2 <<<"$out" | paste -sd, -)" || true

# Clean stale/orphaned branch worktrees under ~/.cache/mabuchii-release/branches/ and old /tmp/mabuchii-try-* dirs.
release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}
# A branch is finished when its newest entry is, and none of its entries is still on its way.
finished_branches=$(jq -r --arg q "$1" '[.data[]? | select(.props.queueId == $q and .props.branch)] | group_by(.props.branch)[]
	| select((max_by(.createdAt).props.state | IN("done", "closed")) and all(.[]; .props.state | IN("getting_ready", "ready", "taken", "waits_for_you") | not))
	| .[0].props.branch' <<<"$entries")
here=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null || true)
# is_clean FOLDER: git could look, and found nothing that is not committed.
is_clean() { local st; st=$(git -C "$1" status --porcelain 2>/dev/null) && [ -z "$st" ]; }
if [ -n "$here" ] && [ -d "$release_work/branches" ]; then
	for d in "$release_work/branches"/*; do
		[ -d "$d" ] || continue
		if ! git -C "$d" rev-parse --git-dir >/dev/null 2>&1; then
			rmdir "$d" 2>/dev/null || true # git cannot say what is in it, so only an empty one goes
			continue
		fi
		# A folder of another repo, or one that only lies inside of a checkout, is not ours to remove.
		[ "$(git -C "$d" rev-parse --path-format=absolute --git-common-dir 2>/dev/null)" = "$here" ] &&
			[ "$(git -C "$d" rev-parse --show-prefix 2>/dev/null)" = "" ] || continue
		br=$(git -C "$d" symbolic-ref --short -q HEAD 2>/dev/null || true)
		if [ -n "$br" ]; then
			if ! git show-ref --verify --quiet "refs/heads/$br"; then
				is_clean "$d" && git worktree remove "$d" 2>/dev/null || true
			elif grep -qxF "$br" <<<"$finished_branches"; then
				is_clean "$d" && git worktree remove "$d" 2>/dev/null || true
			fi
		elif [ -n "$(find "$d" -maxdepth 0 -mmin +120 2>/dev/null)" ] && is_clean "$d"; then
			git worktree remove "$d" 2>/dev/null || true
		fi
	done
fi
for tmpbase in /tmp "${TMPDIR%/}"; do
	[ -n "$tmpbase" ] && [ -d "$tmpbase" ] || continue
	find "$tmpbase" -maxdepth 1 -type d \( -name 'mabuchii-try-*' -o -name 'bright-try-*' \) -mmin +120 -exec rm -rf {} + 2>/dev/null || true
done
git worktree prune 2>/dev/null || true

if [ "$(git symbolic-ref --short -q HEAD)" = main ] && [ -z "$(git status --porcelain 2>/dev/null)" ]; then
	git fetch --quiet origin 2>/dev/null || true
	git rebase --quiet origin/main 2>&1 | tail -2 || git rebase --abort >/dev/null 2>&1 || true
fi
exit 0
