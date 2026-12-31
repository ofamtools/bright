#!/bin/bash
# kept-news.sh FOLDER FILE [BRANCHES_JSON] [COMMITS_JSON] [HINTS_FILE]:
# 0 when news for FOLDER are already cached (either exact merged tree in news/<tree>.json or all
# branch commit SHAs in news-parts/<sha>.json), writing them to FILE. Else 1 (and if some branch
# fragments are cached and HINTS_FILE is set, writes those fragments to HINTS_FILE for reuse).
set -euo pipefail
[ $# -ge 2 ] && [ $# -le 5 ] || { sed -n '2,5s/^# //p' "$0" >&2; exit 2; }
folder=$1 out_file=$2 branches_json=${3:-} commits_json=${4:-} hints_file=${5:-}
release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}

# 1. Exact merged-tree hit.
tree=$(git -C "$folder" rev-parse 'HEAD^{tree}')
kept="$release_work/news/$tree.json"
if [ -s "$kept" ]; then
	cp "$kept" "$out_file"
	echo "Written already, for the same files"
	exit 0
fi

# 2. Speedup B: per-branch fragment cache keyed by branch commit SHA.
parts_dir="$release_work/news-parts"
if [ -n "$branches_json" ] && [ -n "$commits_json" ] && [ -d "$parts_dir" ]; then
	n=$(jq 'if type == "array" then length else 0 end' <<<"$branches_json" 2>/dev/null || echo 0)
	if [ "$n" -gt 0 ]; then
		tmp_hits=$(mktemp)
		trap 'rm -f "$tmp_hits" "$tmp_hits.next"' EXIT
		printf '[]' >"$tmp_hits"
		missing_json='[]'
		hit_count=0
		i=0
		while [ "$i" -lt "$n" ]; do
			b=$(jq -r --argjson i "$i" '.[$i] // ""' <<<"$branches_json")
			c=$(jq -r --argjson i "$i" '.[$i] // ""' <<<"$commits_json")
			part_file="$parts_dir/$c.json"
			if [ -n "$c" ] && [ -s "$part_file" ] && jq -e 'type == "object" and (.changes | type == "array" and length > 0)' "$part_file" >/dev/null 2>&1; then
				jq --arg b "$b" --arg c "$c" --slurpfile p "$part_file" \
					'. + [($p[0] + {branch: $b, commit: $c})]' "$tmp_hits" >"$tmp_hits.next" && mv "$tmp_hits.next" "$tmp_hits"
				hit_count=$((hit_count + 1))
			else
				missing_json=$(jq -nc --argjson m "$missing_json" --arg b "$b" --arg c "$c" '$m + [{branch: $b, commit: $c}]')
			fi
			i=$((i + 1))
		done

		if [ "$hit_count" -eq "$n" ]; then
			jq '{
				summary: ([.[] | ((.summary // "") | if . != "" then . else (.changes[0].text // "") end) | select(. != "")] | join(", ") | .[:200]),
				changes: [.[] | .branch as $b | .changes[] | if .branch then . else . + {branch: $b} end]
			}' "$tmp_hits" >"$out_file"
			if [ -n "$hints_file" ]; then
				rm -f "$hints_file"
			fi
			echo "Assembled from cached news fragments for all $n branches"
			exit 0
		fi

		if [ "$hit_count" -gt 0 ] && [ -n "$hints_file" ]; then
			jq --argjson missing "$missing_json" '{cached: ., missingBranches: $missing}' "$tmp_hits" >"$hints_file"
			echo "Cached news fragments found for $hit_count of $n branches; writing remaining branches"
			exit 1
		fi
	fi
fi

if [ -n "$hints_file" ]; then
	rm -f "$hints_file"
fi
echo "Nobody has written them yet"
exit 1
