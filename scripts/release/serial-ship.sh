#!/bin/bash
# serial-ship.sh QUEUE_ID FOLDER COMMIT TAG NEWS_FILE MERGED_JSON COMMITS_JSON TITLES_JSON TEXTS_JSON:
# Commit changelog news (put-news.sh), build + Developer ID sign (build-and-sign.sh), tag,
# atomically push HEAD:main + TAG, verify signed binary, mark queue entry done, and tidy worktree.
set -euo pipefail
[ $# -ge 5 ] || { sed -n '2,4s/^# //p' "$0" >&2; exit 2; }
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

put_out=$("$HERE/put-news.sh" "$news_file" "$tag" "$folder" "$commit" "$merged_json" "$commits_json" "$titles_json" "$texts_json")
news_commit=$(printf '%s\n' "$put_out" | tail -n 1 | jq -r '.commit')
[ -n "$news_commit" ] && [ "$news_commit" != "null" ] || { echo "put-news.sh did not return a commit" >&2; exit 1; }

build_out=$("$HERE/build-and-sign.sh" "$folder" "$news_commit" "$tag")
program=$(printf '%s\n' "$build_out" | tail -n 1 | jq -r '.program')
[ -x "$program" ] || { echo "build-and-sign.sh did not produce $program" >&2; exit 1; }

title_msg=$(printf '%s' "$titles_json" | jq -r 'if type == "array" then join("; ") else . end' 2>/dev/null || printf '%s' "$tag")
git -C "$folder" tag -f -a "$tag" -m "$tag: ${title_msg:-release}" >&2
git -C "$folder" push --atomic origin HEAD:main "$tag" >&2

"$HERE/check-program.sh" "$tag" >/dev/null

if [ -n "$run_id" ]; then
	"$bin" queue done --branches "$merged_json" --runId "$run_id" >&2 || true
fi
"$HERE/tidy-up.sh" "$queue_id" >&2 || true

jq -n --arg tag "$tag" --arg program "$program" --arg commit "$news_commit" \
	'{tag: $tag, program: $program, commit: $commit}'
