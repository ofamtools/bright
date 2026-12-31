#!/bin/bash
# serial-prep.sh ENTRY_IDS_JSON BRANCHES_JSON COMMITS_JSON: prepare a single serial release checkout.
# Always rebases local main onto origin/main, then rebases the feature branch onto main.
# If main or the feature branch worktree is dirty, never overwrites or ignores it: pauses the entry
# and spawns a review/resolve agent (spawn-branch-repair.sh --kind dirty) that resolves safely or
# asks the owner via decision ask. On a rebase conflict, spawns a fresh repair agent to resolve and
# re-queue the branch, then advances to the next ready branch without stalling.
# Prints pure JSON {"folder","scripts","merged","commits","base","commit","tag"}.
set -euo pipefail
[ $# -ge 3 ] || { sed -n '2,8s/^# //p' "$0" >&2; exit 2; }
entry_ids_json=$1
branches_json=$2
commits_json=$3

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mabu || command -v mab || true)
release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}
artifacts_dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
merged_dir="$release_work/merged"
mkdir -p "$release_work"

perl -e 'alarm 120; exec @ARGV' git fetch --quiet origin >&2

entry_id=$(printf '%s' "$entry_ids_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
branch=$(printf '%s' "$branches_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
commit=$(printf '%s' "$commits_json" | jq -r 'if type == "array" then (.[0] // "") else . end')
[ -n "$branch" ] || { echo "no branch taken" >&2; exit 1; }

target="${commit:-$branch}"
git rev-parse --verify "${target}^{commit}" >/dev/null 2>&1 || target="$branch"
git rev-parse --verify "${target}^{commit}" >/dev/null 2>&1 || { echo "commit or branch $target not found" >&2; exit 1; }
orig_commit=$(git rev-parse "${target}^{commit}")

find_branch_wt() {
	git worktree list --porcelain | awk -v ref="refs/heads/$1" '
		/^worktree / { wt = substr($0, 10) }
		$1 == "branch" && $2 == ref { print wt; exit }
	'
}

skip_with_repair() { # KIND REASON [DIR]
	local kind=$1 reason=$2 dir=${3:-}
	if [ -n "$entry_id" ] && [ -n "$bin" ]; then
		# Spawn/dedupe repair first so repairPaneId/told are wired before give_back triggers tellOf,
		# avoiding duplicate notifications to the original pane when a single dirty-tree agent owns main.
		"$HERE/limit.sh" 120 "$HERE/spawn-branch-repair.sh" "$entry_id" "$branch" "$kind" "$reason" "$dir" >&2 || true
		"$bin" queue give_back --id "$entry_id" --reason "$reason" >&2 || true
		if [ -n "$artifacts_dir" ]; then
			mkdir -p "$artifacts_dir"
			printf '%s\n' "$reason" >"$artifacts_dir/given-back"
		fi
	else
		echo "$kind: $reason" >&2
		exit 1
	fi
	jq -cn \
		--arg scripts "$HERE" \
		--arg base "${base:-}" \
		--arg reason "$reason" \
		--arg kind "$kind" \
		'{
			givenBack: true,
			kind: $kind,
			reason: $reason,
			folder: "",
			scripts: $scripts,
			merged: [],
			commits: [],
			base: $base,
			commit: "",
			tag: ""
		}'
	exit 0
}

skip_already_merged() { # REASON
	local reason=$1
	if [ -n "$entry_id" ] && [ -n "$bin" ]; then
		"$bin" queue done --branches "$(jq -cn --arg b "$branch" '[$b]')" --runId "${MABUCHII_RUN_ID:-${MAB_RUN_ID:-}}" >&2 ||
			"$bin" queue close --id "$entry_id" >&2 || true
		if [ -n "$artifacts_dir" ]; then
			mkdir -p "$artifacts_dir"
			printf '%s\n' "$reason" >"$artifacts_dir/given-back"
		fi
	fi
	jq -cn \
		--arg scripts "$HERE" \
		--arg base "${base:-}" \
		--arg reason "$reason" \
		'{
			alreadyMerged: true,
			reason: $reason,
			folder: "",
			scripts: $scripts,
			merged: [],
			commits: [],
			base: $base,
			commit: "",
			tag: ""
		}'
	exit 0
}

# Step 1: Ensure main is clean and rebase local main onto origin/main.
main_wt=$(find_branch_wt "main" || true)
origin_main=$(git rev-parse origin/main)
if [ -n "$main_wt" ] && [ -d "$main_wt" ]; then
	main_dirty=$(git -C "$main_wt" status --porcelain 2>/dev/null || true)
	if [ -n "$main_dirty" ]; then
		preview=$(printf '%s\n' "$main_dirty" | head -n 15)
		skip_with_repair "dirty" "Main checkout ($main_wt) has uncommitted/untracked changes; cannot rebase main onto origin/main cleanly:
$preview" "$main_wt"
	fi
	if ! git -C "$main_wt" rebase --quiet origin/main >&2; then
		clashed=$(git -C "$main_wt" diff --name-only --diff-filter=U | paste -sd ', ' -)
		git -C "$main_wt" rebase --abort >/dev/null 2>&1 || true
		skip_with_repair "conflict" "Rebasing local main onto origin/main conflicted on: ${clashed:-unknown files} in $main_wt." "$main_wt"
	fi
	base=$(git -C "$main_wt" rev-parse HEAD)
else
	if git show-ref --verify --quiet refs/heads/main; then
		if git merge-base --is-ancestor refs/heads/main "$origin_main"; then
			git update-ref refs/heads/main "$origin_main"
			base=$origin_main
		else
			# Rebase unattached local main commits onto origin/main in merged_dir.
			git worktree remove --force "$merged_dir" >/dev/null 2>&1 || rm -rf "$merged_dir"
			git worktree prune >/dev/null 2>&1 || true
			git worktree add --detach --quiet "$merged_dir" refs/heads/main >&2
			if ! git -C "$merged_dir" rebase --quiet "$origin_main" >&2; then
				clashed=$(git -C "$merged_dir" diff --name-only --diff-filter=U | paste -sd ', ' -)
				git -C "$merged_dir" rebase --abort >/dev/null 2>&1 || true
				skip_with_repair "conflict" "Rebasing local main onto origin/main conflicted on: ${clashed:-unknown files}."
			fi
			base=$(git -C "$merged_dir" rev-parse HEAD)
			git update-ref refs/heads/main "$base"
		fi
	else
		git update-ref refs/heads/main "$origin_main"
		base=$origin_main
	fi
fi

# Step 2: Ensure feature branch worktree (if open) is clean before rebasing it onto main.
branch_wt=$(find_branch_wt "$branch" || true)
if [ -n "$branch_wt" ] && [ -d "$branch_wt" ]; then
	branch_dirty=$(git -C "$branch_wt" status --porcelain 2>/dev/null || true)
	if [ -n "$branch_dirty" ]; then
		preview=$(printf '%s\n' "$branch_dirty" | head -n 15)
		skip_with_repair "dirty" "Feature branch $branch worktree ($branch_wt) has uncommitted/untracked changes; cannot rebase onto main cleanly:
$preview" "$branch_wt"
	fi
fi

# If already an ancestor of main, close/mark done without tagging an empty release.
if git merge-base --is-ancestor "$orig_commit" "$base"; then
	skip_already_merged "Branch $branch ($orig_commit) is already merged into main ($base)."
fi

# Step 3: Rebase the feature branch onto main in the isolated release worktree.
git worktree remove --force "$merged_dir" >/dev/null 2>&1 || rm -rf "$merged_dir"
git worktree prune >/dev/null 2>&1 || true
git worktree add --detach --quiet "$merged_dir" "$orig_commit" >&2

if ! git -C "$merged_dir" rebase --quiet "$base" >&2; then
	clashed=$(git -C "$merged_dir" diff --name-only --diff-filter=U | paste -sd ', ' -)
	git -C "$merged_dir" rebase --abort >/dev/null 2>&1 || true
	skip_with_repair "conflict" "Rebase conflict with main on: ${clashed:-unknown files}. Rebase main onto origin/main, then rebase $branch onto main, resolve conflicts, check only critical gates (gofmt, go build ./..., go vet — minor/limit failures ship forward to kick-off-repair.sh), commit, and hand it in again." "${branch_wt:-}"
fi

head_commit=$(git -C "$merged_dir" rev-parse HEAD)
if [ "$head_commit" = "$base" ]; then
	skip_already_merged "All commits of $branch are already applied on main ($base)."
fi

# Update the feature branch ref to the cleanly rebased commit so git history and cleanup_merged agree.
rebased_orig="$orig_commit"
if [ -n "$branch_wt" ] && [ -d "$branch_wt" ]; then
	wt_head=$(git -C "$branch_wt" rev-parse HEAD 2>/dev/null || true)
	if [ "$wt_head" = "$orig_commit" ]; then
		git -C "$branch_wt" reset --hard --quiet "$head_commit" >&2 && rebased_orig="$head_commit" || true
	fi
elif git show-ref --verify --quiet "refs/heads/$branch"; then
	ref_head=$(git rev-parse "refs/heads/$branch" 2>/dev/null || true)
	if [ "$ref_head" = "$orig_commit" ]; then
		git update-ref "refs/heads/$branch" "$head_commit" "$orig_commit" && rebased_orig="$head_commit" || true
	fi
fi

last_tag=$(git tag -l 'v0.3.*' | sort -V | tail -n 1)
next_patch=$(( ${last_tag##*.} + 1 ))
tag="v0.3.${next_patch}"

jq -cn \
	--arg folder "$merged_dir" \
	--arg scripts "$HERE" \
	--arg branch "$branch" \
	--arg commit "$head_commit" \
	--arg origCommit "$rebased_orig" \
	--arg base "$base" \
	--arg tag "$tag" \
	'{
		folder: $folder,
		scripts: $scripts,
		merged: [$branch],
		commits: [$origCommit],
		base: $base,
		commit: $commit,
		tag: $tag
	}'
