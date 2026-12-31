#!/bin/bash
# spawn-branch-repair.sh ENTRY_ID BRANCH KIND REASON [DIR]:
# Spawn a fresh repair agent on BRANCH when a release hits a rebase conflict, dirty worktree,
# or serious failure (build, vet, fmt, crash, critical data), so the branch moves forward and
# gets released instead of sitting orphaned in Given back.
# KIND is one of: conflict | dirty | failure.
# Controlled by setting queue.auto_spawn_branch_repair (default true).
# Deduplicates against any active repair lane/pane for the same branch, AND for KIND=dirty
# deduplicates by dirty folder (and open decisions on that folder) so a dirty main checkout
# never spawns multiple agents or asks the owner the same question twice.
# Prints JSON {"lane", "pane", "kind", "branch", "skipped"}.
set -euo pipefail
[ $# -ge 4 ] || { sed -n '2,10s/^# //p' "$0" >&2; exit 2; }
entry_id=$1
branch=$2
kind=$3
reason=$4
hint_dir=${5:-}

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mabu || command -v mab || true)
[ -n "$bin" ] || { jq -cn --arg b "$branch" --arg k "$kind" '{lane: "", pane: "", kind: $k, branch: $b, skipped: "no_cli"}'; exit 0; }

if [ "$("$HERE/release-setting.sh" queue.auto_spawn_branch_repair true)" != "true" ]; then
	jq -cn --arg b "$branch" --arg k "$kind" '{lane: "", pane: "", kind: $k, branch: $b, skipped: "disabled"}'; exit 0
fi

entry='{}'
if [ -n "$entry_id" ]; then
	entry=$("$bin" record list --kind queue_entry --json 2>/dev/null |
		jq -c --arg id "$entry_id" '[.data[]? | select(.id == $id) | .props][0] // {}') || entry='{}'
fi
prop() { jq -r --arg key "$1" '.[$key] // ""' <<<"$entry"; }

main_wt=$(git worktree list --porcelain | sed -n '1s/^worktree //p')
find_branch_wt() {
	git worktree list --porcelain | awk -v ref="refs/heads/$1" '
		/^worktree / { wt = substr($0, 10) }
		$1 == "branch" && $2 == ref { print wt; exit }
	'
}

folder=""
if [ -n "$hint_dir" ] && [ -d "$hint_dir" ]; then
	folder=$hint_dir
else
	folder=$(find_branch_wt "$branch" || true)
fi
if [ -z "$folder" ] && [ -n "$branch" ]; then
	safe=$(printf '%s' "$branch" | tr '/: ' '---' | tr -cd 'A-Za-z0-9._-')
	folder="$(dirname "$main_wt")/.wt-repair-${safe}"
	if [ ! -d "$folder" ] && git show-ref --verify --quiet "refs/heads/$branch"; then
		git worktree add --quiet "$folder" "$branch" >&2 || true
	fi
fi
[ -d "$folder" ] || folder="$main_wt"

# Check actively working panes so we never double-spawn while a repair agent is already working,
# without letting an idle or exited pane from an earlier attempt suppress a new repair agent.
active_panes=$("$bin" record list --kind pane --json 2>/dev/null |
	jq -c '[.data[]? | select((.props.runStatus // "" | ascii_downcase | IN("running", "working", "thinking", "needs_input", "starting"))) | .id]') || active_panes='[]'

link_existing() { # LANE PANE NOTE
	local l=$1 p=$2 note=$3
	if [ -n "$entry_id" ]; then
		[ -z "$l" ] || "$bin" record set --kind queue_entry --id "$entry_id" --key repairLaneId --value "$l" >/dev/null 2>&1 || true
		[ -z "$p" ] || "$bin" record set --kind queue_entry --id "$entry_id" --key repairPaneId --value "$p" >/dev/null 2>&1 || true
		[ -z "$p" ] || "$bin" record set --kind queue_entry --id "$entry_id" --key paneId --value "$p" >/dev/null 2>&1 || true
		[ -z "$note" ] || "$bin" record set --kind queue_entry --id "$entry_id" --key told --value "$note" >/dev/null 2>&1 || true
	fi
}

existing_pane=$(prop repairPaneId)
if [ -n "$existing_pane" ] && jq -e --arg p "$existing_pane" 'index($p) != null' <<<"$active_panes" >/dev/null 2>&1; then
	jq -cn --arg l "$(prop repairLaneId)" --arg p "$existing_pane" --arg b "$branch" --arg k "$kind" \
		'{lane: $l, pane: $p, kind: $k, branch: $b, skipped: "already_running"}'
	exit 0
fi

lanes_json=$("$bin" record list --kind lane --json 2>/dev/null || echo '{"data":[]}')

# For dirty worktrees (especially main), deduplicate by DIRTY FOLDER across all branches
# and check for an already-open decision so the owner is never asked the same question twice.
if [ "$kind" = "dirty" ]; then
	folder_match=$(jq -c --arg dir "$folder" --argjson active "$active_panes" '
		[.data[]? | select(.props.laneStatus | IN("planned", "running", "review"))
			| select((.props.title // "") | test("^Resolve dirty"))
			| select((.props.summary // "") | contains($dir))
			| select((.props.paneId // "") as $p | $p != "" and ($active | index($p) != null))
			| {id, pane: (.props.paneId // "")}][0] // empty' <<<"$lanes_json" 2>/dev/null || true)
	if [ -n "$folder_match" ]; then
		dlane=$(jq -r '.id // ""' <<<"$folder_match")
		dpane=$(jq -r '.pane // ""' <<<"$folder_match")
		link_existing "$dlane" "$dpane" "Waiting on existing dirty-tree review agent $dpane (lane $dlane) for $folder"
		jq -cn --arg l "$dlane" --arg p "$dpane" --arg b "$branch" --arg k "$kind" \
			'{lane: $l, pane: $p, kind: $k, branch: $b, skipped: "dirty_folder_already_claimed"}'
		exit 0
	fi
	open_deci=$("$bin" record list --kind decision --json 2>/dev/null |
		jq -r --arg dir "$folder" --arg base "$(basename "$folder")" '
			[.data[]? | select((.props.status // "open") == "open")
				| select(((.props.title // "") + "\n" + (.props.details // "")) | (contains($dir) or test("untracked|dirty"; "i")))
				| .id][0] // ""') || open_deci=""
	if [ -n "$open_deci" ]; then
		link_existing "" "" "Waiting on open owner decision $open_deci for dirty folder $folder"
		jq -cn --arg d "$open_deci" --arg b "$branch" --arg k "$kind" \
			'{lane: "", pane: "", decision: $d, kind: $k, branch: $b, skipped: "open_dirty_decision"}'
		exit 0
	fi
fi

open_match=$(jq -c --arg b "$branch" --argjson active "$active_panes" '
	[.data[]? | select(.props.laneStatus | IN("planned", "running", "review"))
		| select((.props.branch // "") == $b)
		| select((.props.title // "") | test("^(Repair|Resolve dirty)"))
		| select((.props.paneId // "") as $p | $p != "" and ($active | index($p) != null))
		| {id, pane: (.props.paneId // "")}][0] // empty' <<<"$lanes_json" 2>/dev/null || true)
if [ -n "$open_match" ]; then
	open_lane=$(jq -r '.id // ""' <<<"$open_match")
	open_pane=$(jq -r '.pane // ""' <<<"$open_match")
	link_existing "$open_lane" "$open_pane" "Waiting on active repair agent $open_pane (lane $open_lane) for $branch"
	jq -cn --arg l "$open_lane" --arg p "$open_pane" --arg b "$branch" --arg k "$kind" \
		'{lane: $l, pane: $p, kind: $k, branch: $b, skipped: "open_repair_lane"}'
	exit 0
fi

entry_title=$(prop title)
entry_text=$(prop text)
orig_title=${entry_title:-$branch}

case "$kind" in
dirty)
	if [ "$folder" = "$main_wt" ]; then
		lane_title="Resolve dirty main checkout ($folder)"
		lane_summary="Review uncommitted/untracked files in $folder blocking releases; auto-resolve if clear, or ask the owner once via decision ask, then re-queue all blocked branches."
	else
		lane_title="Resolve dirty tree blocking release of ${branch:-main}"
		lane_summary="Review uncommitted/untracked files in $folder blocking release of $branch; auto-resolve if clear, or ask the owner via decision ask."
	fi
	prompt="Release of \`$branch\` ($orig_title) paused because a git checkout is dirty and cannot be rebased safely.

## Details
- **Dirty folder:** $folder
- **Branch queued for release:** $branch
- **Why it paused:**
$reason

## Instructions
1. Read \`AGENTS.md\` first.
2. Inspect \`git -C "$folder" status --short\` and \`git -C "$folder" diff\` to see every modified and untracked file.
3. Check \`mabu coordination check\`, \`mabu pane list\`, and \`mabu record list --kind decision --json\` FIRST:
   - **Never ask a duplicate decision** if an open decision already exists for these dirty files.
   - Determine who created the dirty files (an active agent pane, an abandoned session, or the owner).
4. **If you can clearly and safely auto-resolve** (for example: stray build/temp artifacts, or work that unambiguously belongs on \`$branch\` with no active conflicting agent):
   - Clean up or commit the files cleanly, preserving AGENTS.md Constitutional Laws and o-family package ownership (\`ofam.dev/*\` / \`~/proj/o-*\`: \`o-tui\`, \`o-term\`, \`o-edit\`, \`o-agentkit\`, \`o-hostkit\`, \`o-gitkit\`, \`o-mdweb\`, \`o-archtest\` — never duplicate library capabilities in \`mabuchii/internal/\`).
   - Rebase \`main\` onto \`origin/main\`, then rebase \`$branch\` onto \`main\`.
   - Check **only critical gates** (Mabuchii forward-moving release policy): run \`gofmt\`, \`go build ./...\`, and \`go vet\` on touched packages — **never** run huge package test suites such as \`./internal/app\` or \`./internal/dispatch\`.
   - **If nothing critical is broken, hand in immediately:** even if a minor test or \`limit_crossed\` ratchet/debt failure exists, hand \`$branch\` (and any other unmerged \`given_back\` branches that were blocked solely by this dirty \`main\` checkout) back into the release queue via \`mabu queue add --handoff FILE\`. Mabuchii's post-release \`kick-off-repair.sh\` automatically spawns a follow-up \`repair/<tag>\` agent afterward for any minor test or \`limit_crossed\` failures.
5. **If you are NOT sure** (unknown author, owner-edited files, or ambiguous uncommitted work):
   - **DO NOT discard, stash, or overwrite the files.**
   - Reach out to the owner ONCE via \`mabu decision ask\` with the list of dirty files, a brief diff summary, and concrete choices (move to a new branch & re-queue blocked releases / commit / stash / keep untouched and pause).
   - Once the owner answers, execute their choice AND re-queue all blocked branches that failed on this dirty checkout.
6. Never merge into main, push main, tag, sign, or install yourself — Mabuchii handles that."
	;;
conflict)
	lane_title="Repair rebase conflict & release $branch"
	lane_summary="Rebase main onto origin/main, rebase $branch onto main, resolve conflicts, and re-queue for release."
	prompt="Branch \`$branch\` ($orig_title) hit a rebase conflict while moving through the release queue. You have been spawned to repair it and move it forward to release.

## Conflict Details
$reason

## Instructions
1. Work in \`$folder\` on branch \`$branch\`. Read \`AGENTS.md\` first.
2. Fetch \`origin\`, ensure \`main\` is clean and rebased onto \`origin/main\`, then rebase \`$branch\` onto \`main\`.
   - If \`main\` or \`$branch\` has unexpected dirty files whose owner is unclear, do NOT discard them — investigate and ask the owner via \`mabu decision ask\`.
3. Resolve every conflict cleanly, preserving upstream changes from \`main\`, the intent of \`$branch\`, and all AGENTS.md Constitutional Laws, Single-System / Data-From-Behavior / 3-Bucket / opt-out / encapsulation principles, and o-family package ownership (\`ofam.dev/*\` / \`~/proj/o-*\`: \`o-tui\`, \`o-term\`, \`o-edit\`, \`o-agentkit\`, \`o-hostkit\`, \`o-gitkit\`, \`o-mdweb\`, \`o-archtest\` — never duplicate library widgets/input modes, PTY/mux coalescing, edit buffers, CLI hook generators/parsers, \`termkeys\`, git/worktree helpers, \`webauth\`/TLS, or generic Go AST arch/perf tests inside \`mabuchii/internal/\`; implement/tag in \`~/proj/o-*\` first and bump \`mabuchii/go.mod\`, and flag any ownership leak with \`REVISE\`).
4. Check **only critical gates** (Mabuchii forward-moving release policy):
   - Run \`gofmt\`, \`go build ./...\`, and \`go vet\` on touched packages.
   - If Conflict Details names a specific critical failure, verify ONLY that exact test/gate.
   - **Never** run huge package test suites such as \`./internal/app\` or \`./internal/dispatch\` for a rebase conflict.
5. **If nothing critical is broken, commit and hand in immediately:** once build, vet, fmt, crash, race/lock/data-integrity, and Store/mux/frame gates are clean — even if a minor test or \`limit_crossed\` ratchet/debt failure exists — commit cleanly (zero untracked files in the worktree), write a short handoff file outside the repo (e.g. \`/tmp/handoff-repair-${entry_id:-branch}.md\`), and immediately hand \`$branch\` back into the queue so the release ships forward right away:
   \`mabu queue add --title \"$orig_title\" --text \"${entry_text:-$orig_title}\" --handoff /tmp/handoff-repair-${entry_id:-branch}.md\`
   Mabuchii's post-release \`kick-off-repair.sh\` automatically spawns a follow-up \`repair/<tag>\` agent afterward for any minor test or \`limit_crossed\` failures.
6. Do not merge into main, push main, tag, sign, or install yourself — Mabuchii does that."
	;;
*)
	lane_title="Repair release blocker & release $branch"
	lane_summary="Fix serious release failure on $branch, rebase onto main, and re-queue for release."
	prompt="Branch \`$branch\` ($orig_title) hit a serious release failure and could not ship. You have been spawned to repair it and move it forward to release.

## Failure Details
$reason

## Instructions
1. Work in \`$folder\` on branch \`$branch\`. Read \`AGENTS.md\` first.
2. Fetch \`origin\`, ensure \`main\` is clean and rebased onto \`origin/main\`, then rebase \`$branch\` onto \`main\`.
3. Find and fix the root cause of the critical failure reported in Failure Details (build, vet, fmt, crash, race/lock/data-integrity, or Store/mux/frame gate). Never raise limits or add tests to \`known-failures.txt\`, and preserve all AGENTS.md Constitutional Laws, Single-System / Data-From-Behavior / 3-Bucket / opt-out / encapsulation principles, and o-family package ownership (\`ofam.dev/*\` / \`~/proj/o-*\`: \`o-tui\`, \`o-term\`, \`o-edit\`, \`o-agentkit\`, \`o-hostkit\`, \`o-gitkit\`, \`o-mdweb\`, \`o-archtest\` — never duplicate library widgets/input modes, PTY/mux coalescing, edit buffers, CLI hook generators/parsers, \`termkeys\`, git/worktree helpers, \`webauth\`/TLS, or generic Go AST arch/perf tests inside \`mabuchii/internal/\`; implement/tag in \`~/proj/o-*\` first and bump \`mabuchii/go.mod\`, and flag any ownership leak with \`REVISE\`).
4. Check **only critical gates** (Mabuchii forward-moving release policy):
   - Run \`gofmt\`, \`go build ./...\`, and \`go vet\` on touched packages, plus ONLY the specific critical failure reported in Failure Details.
   - **Never** run huge unrelated package test suites such as \`./internal/app\` or \`./internal/dispatch\`.
5. **If nothing critical is broken, commit and hand in immediately:** once build, vet, fmt, crash, race/lock/data-integrity, and Store/mux/frame gates are clean — even if a minor test or \`limit_crossed\` ratchet/debt failure exists — commit cleanly (zero untracked files in the worktree), write a short handoff file outside the repo (e.g. \`/tmp/handoff-repair-${entry_id:-branch}.md\`), and immediately hand \`$branch\` back into the queue so the release ships forward right away:
   \`mabu queue add --title \"$orig_title\" --text \"${entry_text:-$orig_title}\" --handoff /tmp/handoff-repair-${entry_id:-branch}.md\`
   Mabuchii's post-release \`kick-off-repair.sh\` automatically spawns a follow-up \`repair/<tag>\` agent afterward for any minor test or \`limit_crossed\` failures.
6. Do not merge into main, push main, tag, sign, or install yourself — Mabuchii does that."
	;;
esac

links=()
for pair in laneId:parentId taskId:taskId; do
	value=$(prop "${pair%%:*}")
	[ -z "$value" ] || links+=("--${pair##*:}" "$value")
done

lane=""
for with in ${links[@]+links} none; do
	[ -z "$lane" ] || break
	more=()
	[ "$with" = none ] || more=("${links[@]}")
	lane=$("$bin" lane create --title "${lane_title:0:200}" --summary "$lane_summary" --laneStatus planned ${more[@]+"${more[@]}"} --json 2>/dev/null | jq -r '.data.id // ""') || lane=""
done
[ -z "$lane" ] || "$bin" record set --kind lane --id "$lane" --key branch --value "$branch" >/dev/null 2>&1 || true

pane=""
if [ -n "$lane" ] && [ -d "$folder" ]; then
	pane=$("$bin" lane start_agent --id "$lane" --cwd "$folder" --prompt "$prompt" --json 2>/dev/null | jq -r '.data.pane.id // ""') || pane=""
fi

if [ -n "$entry_id" ]; then
	[ -z "$lane" ] || "$bin" record set --kind queue_entry --id "$entry_id" --key repairLaneId --value "$lane" >/dev/null 2>&1 || true
	if [ -n "$pane" ]; then
		"$bin" record set --kind queue_entry --id "$entry_id" --key repairPaneId --value "$pane" >/dev/null 2>&1 || true
		"$bin" record set --kind queue_entry --id "$entry_id" --key paneId --value "$pane" >/dev/null 2>&1 || true
		"$bin" record set --kind queue_entry --id "$entry_id" --key told --value "Spawned repair agent $pane on lane $lane" >/dev/null 2>&1 || true
	fi
fi

jq -cn --arg l "$lane" --arg p "$pane" --arg k "$kind" --arg b "$branch" \
	'{lane: $l, pane: $p, kind: $k, branch: $b, skipped: ""}'
