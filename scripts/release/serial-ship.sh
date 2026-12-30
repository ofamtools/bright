#!/bin/bash
# serial-ship.sh QUEUE_ID FOLDER COMMIT TAG NEWS_FILE MERGED_JSON COMMITS_JSON TITLES_JSON TEXTS_JSON:
# Commit changelog news (put-news.sh), build + Developer ID sign (build-and-sign.sh), tag,
# atomically push HEAD:main + TAG, verify signed binary, mark queue entry done, write shipped.json
# for out-install, and tidy worktree. What serial-test.sh or put-news.sh let pass as minor is then
# reported, and an agent begins to repair it for a later release (kick-off-repair.sh).
set -euo pipefail
[ $# -ge 5 ] || { sed -n '2,6s/^# //p' "$0" >&2; exit 2; }
queue_id=$1
folder=$2
commit=$3
tag=$4
news_file=$5
merged_json=${6:-"[]"}
commits_json=${7:-"[]"}
titles_json=${8:-"[]"}
texts_json=${9:-"[]"}

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mab || command -v bright)
run_id=${BRIGHT_RUN_ID:-${MAB_RUN_ID:-}}

if [ -n "${BRIGHT_ARTIFACTS_DIR:-}" ] && [ -f "$BRIGHT_ARTIFACTS_DIR/given-back" ]; then
	jq -cn '{tag: "", program: "", commit: ""}'
	exit 0
fi

put_out=$("$HERE/put-news.sh" "$news_file" "$tag" "$folder" "$commit" "$merged_json" "$commits_json" "$titles_json" "$texts_json")
news_commit=$(printf '%s\n' "$put_out" | jq -rs 'last | .commit // ""')
[ -n "$news_commit" ] && [ "$news_commit" != "null" ] || { echo "put-news.sh did not return a commit" >&2; exit 1; }

build_out=$("$HERE/build-and-sign.sh" "$folder" "$news_commit" "$tag")
program=$(printf '%s\n' "$build_out" | jq -rs 'last | .program // ""')
[ -n "$program" ] && [ -x "$program" ] || { echo "build-and-sign.sh did not produce $program" >&2; exit 1; }

title_msg=$(printf '%s' "$titles_json" | jq -r 'if type == "array" then join("; ") else . end' 2>/dev/null || printf '%s' "$tag")
tag_words=(-m "$tag: ${title_msg:-release}")
if [ -n "${BRIGHT_ARTIFACTS_DIR:-}" ] && [ -s "$BRIGHT_ARTIFACTS_DIR/repair.json" ]; then
	repair_of=$(jq -r '.repairOf // ""' "$BRIGHT_ARTIFACTS_DIR/repair.json")
	[ -z "$repair_of" ] || tag_words+=(-m "Repairs $repair_of")
fi
git -C "$folder" tag -f -a "$tag" "${tag_words[@]}" >&2
git -C "$folder" push --atomic origin HEAD:main "$tag" >&2

"$HERE/check-program.sh" "$tag" >/dev/null

if [ -n "$run_id" ]; then
	"$bin" queue done --branches "$merged_json" --runId "$run_id" >&2 || true
fi
# With the tag and rebased commit on the entry, repair chains and tidy-up.sh cleanup_merged stay exact.
if [ -n "${BRIGHT_ARTIFACTS_DIR:-}" ] && [ -s "$BRIGHT_ARTIFACTS_DIR/entries.json" ]; then
	rebased_commit=$(printf '%s' "$commits_json" | jq -r 'if type == "array" then (.[0] // "") else . end' 2>/dev/null || true)
	jq -r 'if type == "array" then .[] else . end' "$BRIGHT_ARTIFACTS_DIR/entries.json" | while IFS= read -r id; do
		"$bin" record set --kind queue_entry --id "$id" --key releaseTag --value "$tag" >&2 </dev/null || true
		[ -z "$rebased_commit" ] || "$bin" record set --kind queue_entry --id "$id" --key readyCommit --value "$rebased_commit" >&2 </dev/null || true
	done
fi
"$HERE/tidy-up.sh" "$queue_id" >&2 || true

if [ -n "${BRIGHT_ARTIFACTS_DIR:-}" ]; then
	mkdir -p "$BRIGHT_ARTIFACTS_DIR"
	jq -cn --arg tag "$tag" --arg program "$program" --arg scripts "$HERE" \
		'{tag: $tag, program: $program, scripts: $scripts}' >"$BRIGHT_ARTIFACTS_DIR/shipped.json"
fi

# It is out. Nothing that goes wrong with the report or the repair may undo that.
"$HERE/limit.sh" 180 "$HERE/kick-off-repair.sh" "$tag" >&2 || echo "The repair for $tag could not be started, see deferred-repairs.json" >&2

jq -cn --arg tag "$tag" --arg program "$program" --arg commit "$news_commit" \
	'{tag: $tag, program: $program, commit: $commit}'
