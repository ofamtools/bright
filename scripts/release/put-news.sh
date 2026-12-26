#!/bin/bash
# put-news.sh NEWS TAG FOLDER COMMIT: put the news for TAG into the changelog of FOLDER, compare the
# release with the one before, check both and commit. FOLDER is a checkout at COMMIT, which gets
# nothing else. NEWS is a file with {"summary", "changes"}. It prints {"commit": ...}, or what is
# wrong with the news. Doing it again starts from COMMIT.
set -o pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 4 ] || { sed -n '2,5s/^# //p' "$0"; exit 2; }
news=$1 tag=$2 folder=$3 commit=$4
say() { echo "$*"; exit 1; }
[ -s "$news" ] || say "There is no news in $news"
wrong=$(jq -r '
	def text: type == "string" and test("\\S");
	if type != "object" then "it has to be one object with summary and changes" else
	(if .summary | text then empty else "summary is missing" end),
	(if (.changes | type) == "array" and (.changes | length) > 0 then
		(.changes | to_entries[] | .key as $n | .value
		| if type != "object" then "change \($n + 1) has to be an object"
		  elif .text | text | not then "change \($n + 1) has no text"
		  elif (.steps // [] | type) != "array" or any(.steps // [] | .[]; (type != "object") or (.does | text | not)) then "change \($n + 1): each step needs does"
		  elif (.steps // []) == [] and (.look | text | not) then "change \($n + 1) says neither which keys to press (steps) nor what to look at (look)"
		  else empty end)
	 else "changes has to be a list with at least one change" end) end' "$news" 2>&1) || say "The news cannot be read: $wrong"
[ -z "$wrong" ] || say "$wrong"

cd "$folder" || exit 1
own="internal/buildinfo/changelog.json internal/buildinfo/releases.json internal/buildinfo/builtins.json"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "$commit")" ] ||
	{ [ "$(git rev-parse HEAD^)" = "$(git rev-parse "$commit")" ] && git log -1 --format=%s | grep -q '^docs(changelog): '; } ||
	say "$folder is not at $commit"
git reset --quiet --hard "$commit" || exit 1

log=$(mktemp) && kept=$(mktemp -d) && trap 'rm -rf "$log" "$kept"' EXIT
put() {
	local all=internal/buildinfo/changelog.json
	{ echo '['; jq --arg v "$tag" --arg d "$(date +%F)" '{version: $v, date: $d, summary, changes}' "$news"; echo ','; tail -n +2 "$all"; } >"$kept/all" &&
		jq -e --arg v "$tag" '.[0].version == $v and ([.[] | select(.version == $v)] | length == 1)' "$kept/all" >/dev/null && cat "$kept/all" >"$all"
}
export GOWORK=off GOFLAGS=-trimpath tag
fits() {
	"$HERE/limit.sh" 1800 ~/bin/heavy bash -c 'go test -count=1 ./internal/buildinfo && go test -count=1 -run "TestAbout|Changelog|WhatsNew" ./internal/app' >"$log" 2>&1
}
put || say "The news does not fit into the changelog"
if "$HERE/limit.sh" 1800 ~/bin/heavy go run ./cmd/bright release compare --version "$tag" >"$log" 2>&1; then
	if ! fits; then
		cp "$log" "$kept/first"; cp $own "$kept/"
		git checkout --quiet -- $own
		if fits; then # without the news it passes
			grep -vE '^(ok|PASS|FAIL$)' "$kept/first" | tail -40
			exit 1
		fi
		cp "$kept"/*.json internal/buildinfo/ # not the fault of the news: the full test says whose it is
	fi
elif go build -o /dev/null ./cmd/bright 2>/dev/null; then
	tail -20 "$log"
	exit 1
fi
git add $own && git commit --quiet -m "docs(changelog): $tag" >"$log" 2>&1 || { cat "$log"; exit 1; }
keep=${RELEASE_WORK:-$HOME/.cache/bright-release}/news
mkdir -p "$keep" && cp "$news" "$keep/$(git rev-parse "$commit^{tree}").json" # for kept-news.sh
jq -n --arg commit "$(git rev-parse HEAD)" '{commit: $commit}'
