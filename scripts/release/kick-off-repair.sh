#!/bin/bash
# kick-off-repair.sh TAG: TAG is out, with what deferred-repairs.json of this run says was minor. Report
# it on a page, and have an agent repair it for a later release, on a lane and a branch of its own from
# TAG. When no agent can start, the lane stays as planned and the page says so. Without such a file it
# does nothing, and done twice for a tag nothing more. What an open repair lane has already gets no second
# agent: until that repair is out, each release would start one more for the same failure. Prints {"tag", "lane", "pane", "page"}.
set -euo pipefail
[ $# = 1 ] || { sed -n '2,7s/^# //p' "$0" >&2; exit 2; }
tag=$1
dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
file="$dir/deferred-repairs.json"
[ -n "$dir" ] && [ -s "$file" ] || { echo '{}'; exit 0; }
# started KEY: what an earlier call for this tag did already. note KEY VALUE writes it down at once.
started() { jq -r --arg tag "$tag" --arg key "$1" 'if .started.tag == $tag then .started[$key] // "" else "" end' "$file"; }
note() {
	jq --arg tag "$tag" --arg key "$1" --arg value "$2" '.started = ((if .started.tag == $tag then .started else {tag: $tag} end) + {($key): $value})' "$file" >"$file.tmp" && mv "$file.tmp" "$file"
}
if [ -n "$(started page)" ] && [ -n "$(started lane)$(started already)" ]; then
	jq -c .started "$file"
	exit 0
fi
bin=$(command -v mabu || command -v mab)

prop() { jq -r --arg key "$1" '.[$key] // ""' <<<"$entry"; }
entry='{}'
if [ -s "$dir/entries.json" ]; then
	id=$(jq -r 'if type == "array" then .[0] // "" else . end' "$dir/entries.json")
	entry=$("$bin" record list --kind queue_entry --json 2>/dev/null | jq -c --arg id "$id" '[.data[]? | select(.id == $id) | .props][0] // {}') || entry='{}'
fi
repair='{}'
[ ! -s "$dir/repair.json" ] || repair=$(cat "$dir/repair.json")
root=$(jq -r --arg tag "$tag" '.repairRoot // .repairOf // $tag' <<<"$repair")
attempt=$(jq -r '(.repairAttempt // 0) + 1' <<<"$repair")

# Which open repair has each failure already? Open is a lane that is planned/in-review, or running
# with a live (non-exited, non-archived) pane, and whose branch still exists. A crashed/dead repair
# pane must not suppress future follow-up repair agents.
# The repair that has just gone out itself does not count: it did not do it.
own=$(prop branch)
live_panes=$("$bin" record list --kind pane --json 2>/dev/null |
	jq -c '[.data[]? | select((.props.runStatus // "" | ascii_downcase | IN("exited", "archived")) | not) | .id]') || live_panes='[]'
lanes_json=$("$bin" record list --kind lane --json 2>/dev/null || echo '{"data":[]}')
open='[]'
while IFS=$'\t' read -r lane_id lane_branch; do
	[ -n "$lane_id" ] && [ "$lane_branch" != "$own" ] && [ "$lane_branch" != "repair/$tag" ] && git show-ref --verify --quiet "refs/heads/$lane_branch" || continue
	open=$(jq -c --arg id "$lane_id" '. + [$id]' <<<"$open")
done < <(jq -r --argjson live "$live_panes" '
	.data[]?
	| select((.props.branch // "") | startswith("repair/"))
	| select(
		(.props.laneStatus | IN("planned", "review"))
		or (.props.laneStatus == "running" and ((.props.paneId // "") as $p | $p != "" and ($live | index($p) != null)))
	)
	| [.id, .props.branch] | @tsv' <<<"$lanes_json")
jq -c --argjson open "$open" '[.data[]? | select(.id as $id | $open | index($id)) | {id, title: .props.title, text: "\(.props.title) \(.props.summary // "")"}]' <<<"$lanes_json" >"$dir/open-repairs.json" || echo '[]' >"$dir/open-repairs.json"
jq --slurpfile open "$dir/open-repairs.json" '
	def re_escape: gsub("(?<c>[\\\\.^$|?*+()\\[\\]{}])"; "\\\(.c)");
	.failures |= map(. as $f | . + {repairedOn: ([$open[0][] | select(.text | test("(^|[^A-Za-z0-9_/])" + ($f.name | re_escape) + "($|[^A-Za-z0-9_/])"))][0].title // "")})' "$file" >"$file.tmp" && mv "$file.tmp" "$file"
fresh=$(jq '[.failures[] | select(.repairedOn == "")] | length' "$file")

case $(jq -r .classification "$file") in
limit_crossed) what="a crossed limit" ;;
*) what="a small test that fails" ;;
esac
all_names=$(jq -r '[.failures[].name] | join(", ")' "$file")
names=$(jq -r '[.failures[] | select(.repairedOn == "") | .name] | join(", ")' "$file")
list=$(jq -r '.failures[] | select(.repairedOn == "") | "- \(if .kind == "limit_crossed" then "Limit" else "Test" end) \(.name) at \(.location)\(if .message != "" then ": \(.message)" else "" end)"' "$file")
main=$(git worktree list --porcelain | sed -n '1s/^worktree //p')
branch="repair/$tag"
folder="$(dirname "$main")/.wt-repair-$tag"

prompt="$tag went out with $what. The release was not stopped for it, and you repair it now for a later release.

What failed:
$list

You are in $folder, on the branch $branch, which begins at $tag. Read AGENTS.md first.
- Find the cause and repair that. Do not raise a limit, and do not add a test to known-failures.txt, to get it through. Preserve all AGENTS.md Constitutional Laws, Single-System / Data-From-Behavior / 3-Bucket / opt-out / encapsulation principles, and o-family package ownership (ofam.dev/* / ~/proj/o-*: o-tui, o-term, o-edit, o-agentkit, o-hostkit, o-gitkit, o-mdweb, o-archtest — never duplicate library widgets/input modes, PTY/mux coalescing, edit buffers, CLI hook generators/parsers, termkeys, git/worktree helpers, webauth/TLS, or generic Go AST arch/perf tests inside mabuchii/internal/; implement/tag in ~/proj/o-* first and bump mabuchii/go.mod, and reviewers MUST emit REVISE on any ownership leak).
- Verify only the failing test/limit above plus gofmt, go build ./..., and go vet on touched packages — never run full test suites locally.
- This is repair attempt $attempt for $root.$([ "$attempt" -lt 2 ] || printf '%s' " An earlier repair did not do it: read what it changed (git log $root..$tag) before you begin.")
- The message of your last commit needs this line of its own, and the changelog gets it from the hand-in: Repairs $tag
- Commit, write a handoff that begins with the line \"Repairs $tag\" and says what failed, why, and what you did. Then hand it in:

  mabu queue add --title \"Repairs $tag: WHAT YOU REPAIRED\" --text \"WHAT WAS WRONG AND WHAT IS RIGHT NOW\" --handoff FILE --repairOf \"$tag\" --repairRoot \"$root\" --repairAttempt $attempt

- Do not merge, push main, tag or install. Mabuchii does that."

# A link to something that is gone would make it fail, so the second try goes without them.
links=()
for pair in laneId:parentId taskId:taskId; do
	value=$(prop "${pair%%:*}")
	[ -z "$value" ] || links+=("--${pair##*:}" "$value")
done
lane=$(started lane)
title="Repair for $tag: $names"
summary="Repairs $tag ($what), attempt $attempt for $root, for a later release. Branch $branch. $names"
for with in ${links[@]+links} none; do
	[ -z "$lane" ] && [ "$fresh" -gt 0 ] || break
	more=()
	[ "$with" = none ] || more=("${links[@]}")
	lane=$("$bin" lane create --title "${title:0:200}" --summary "$summary" --laneStatus planned ${more[@]+"${more[@]}"} --json 2>/dev/null | jq -r '.data.id // ""') || lane=""
done
[ -z "$lane" ] || note lane "$lane"
[ -z "$lane" ] || "$bin" record set --kind lane --id "$lane" --key branch --value "$branch" >/dev/null 2>&1 || true

pane=$(started pane)
if [ -n "$lane" ] && [ -z "$pane" ]; then
	if [ ! -d "$folder" ]; then
		if git show-ref --verify --quiet "refs/heads/$branch"; then
			git worktree add --quiet "$folder" "$branch" >&2 || true
		else
			git worktree add --quiet --no-track -b "$branch" "$folder" "$tag" >&2 || true
		fi
	fi
	if [ -d "$folder" ]; then
		pane=$("$bin" lane start_agent --id "$lane" --cwd "$folder" --prompt "$prompt" --json | jq -r '.data.pane.id // ""') || pane=""
		[ -z "$pane" ] || note pane "$pane"
	fi
fi
# Whoever takes the lane later finds what the agent would have got.
[ -n "$pane" ] || [ -z "$lane" ] || "$bin" record set --kind lane --id "$lane" --key summary --value "$summary

$prompt" >/dev/null 2>&1 || true

link() { # LOCATION: a link to the file that it names
	local path="$main/${1%%:*}" url=""
	[ ! -e "$path" ] || url=$("$bin" web url "$path" 2>/dev/null) || url=""
	if [ -n "$url" ]; then printf '[%s](%s)' "$1" "$url"; else printf '%s' "$1"; fi
}
body="**$tag is out.** It went out with $what, which was not a reason to stop it.

## What failed, and where
"
while IFS=$'\037' read -r kind name where step on message; do
	body+="
- **$([ "$kind" = limit_crossed ] && echo "Limit crossed" || echo "Test failed"):** $name
  - **Where:** $(link "$where")
  - **Seen in:** $step"
	[ -z "$on" ] || body+="
  - **Repair:** at work already, on the lane “${on}”"
	[ -z "$message" ] || body+="
  - **It says:** $message"
done < <(jq -r '.failures[] | [.kind, .name, .location, .step, .repairedOn, .message] | map(gsub("[\\n\u001f]"; " ")) | join("\u001f")' "$file")
body+="

## What is done about it
"
if [ "$fresh" -eq 0 ]; then
	body+="
- **Repair:** no new one, because all of it is being repaired already"
else
	body+="
- **Repair:** attempt $attempt for $root, for a later release
- **Branch:** $branch"
fi
if [ "$fresh" -eq 0 ]; then
	:
elif [ -n "$pane" ]; then
	body+="
- **Agent:** at work on the lane “${title}”"
elif [ -n "$lane" ]; then
	body+="
- **Agent:** none could be started. The lane “${title}” is planned and says what to do"
else
	body+="
- **Agent:** none, and no lane could be made. This has to be started by hand"
fi
[ "$fresh" -eq 0 ] || body+="
- **Later:** the commit and the changelog of the repair say “Repairs ${tag}”"

slug="release-report-$(tr . - <<<"$tag")"
page=$("$bin" page create --slug "$slug" --kind markdown --title "$tag went out with $what" --summary "$all_names" --body "$body" --json 2>/dev/null | jq -r '.data.id // ""') || page=""
[ -z "$page" ] || [ -z "$lane" ] || "$bin" lane attach --id "$lane" --ref "page:$page" >/dev/null 2>&1 || true

if [ "$fresh" -eq 0 ]; then
	note already "$all_names"
else
	note branch "$branch"
	note repairRoot "$root"
	note repairAttempt "$attempt"
fi
[ -z "$page" ] || note page "$page"
jq -c .started "$file"
[ -n "$page" ] && { [ -n "$lane" ] || [ "$fresh" -eq 0 ]; } || exit 1
