#!/bin/bash
# put-news.sh NEWS TAG FOLDER COMMIT: put the news for TAG into the changelog of FOLDER, compare the
# release with the one before, check both and commit. FOLDER is a checkout at COMMIT, which gets
# nothing else, but Go files that are not formatted are formatted in it: that is no reason to send a
# branch back, to write the news again or to test all again. NEWS is a file with {"summary",
# "changes"}. It prints {"commit": ...}, or what is wrong with the news. Doing it again starts from
# COMMIT.
set -o pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# = 4 ] || { sed -n '2,7s/^# //p' "$0"; exit 2; }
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
# One that gofmt cannot read stays as it is, and the full test says so.
git ls-files -z '*.go' | xargs -0 gofmt -l 2>/dev/null | while IFS= read -r file; do gofmt -w "$file" 2>/dev/null; done
formatted=$(git diff --name-only)

log=$(mktemp) && kept=$(mktemp -d) && trap 'rm -rf "$log" "$kept"' EXIT
put() {
	local all=internal/buildinfo/changelog.json
	{ echo '['; jq --arg v "$tag" --arg d "$(date +%F)" '{version: $v, date: $d, summary, changes}' "$news"; echo ','; tail -n +2 "$all"; } >"$kept/all" &&
		jq -e --arg v "$tag" '.[0].version == $v and ([.[] | select(.version == $v)] | length == 1)' "$kept/all" >/dev/null && cat "$kept/all" >"$all"
}
export GOWORK=off GOFLAGS=-trimpath tag kept own
put || say "The news does not fit into the changelog"
# Consolidate release compare + buildinfo/app news checks (+ attribution check on failure) into ONE heavy call.
"$HERE/limit.sh" 1800 ~/bin/heavy bash -c '
	fits() {
		go test -count=1 ./internal/buildinfo && go test -count=1 -run "TestAbout|Changelog|WhatsNew" ./internal/app
	}
	if ! go run ./cmd/bright release compare --version "$tag" >"$kept/compare.log" 2>&1; then
		if grep -qi "no space left on device" "$kept/compare.log" 2>/dev/null; then
			echo infra_error >"$kept/outcome"
			exit 75
		fi
		if ! go build -o /dev/null ./cmd/bright >"$kept/build.log" 2>&1; then
			git checkout --quiet -- internal/buildinfo/releases.json internal/buildinfo/builtins.json 2>/dev/null || true
			echo build_error >"$kept/outcome"
			exit 0
		fi
		cp $own "$kept/"
		git checkout --quiet -- $own
		if go run ./cmd/bright release compare --version "$tag" >"$kept/compare-without.log" 2>&1; then
			echo compare_news_failed >"$kept/outcome"
			exit 1
		fi
		cp "$kept/changelog.json" internal/buildinfo/changelog.json
		git checkout --quiet -- internal/buildinfo/releases.json internal/buildinfo/builtins.json 2>/dev/null || true
		echo compare_not_news >"$kept/outcome"
		exit 0
	fi
	if ! fits >"$kept/first.log" 2>&1; then
		if grep -qi "no space left on device" "$kept/first.log" 2>/dev/null; then
			echo infra_error >"$kept/outcome"
			exit 75
		fi
		cp $own "$kept/"
		git checkout --quiet -- $own
		if fits >"$kept/without.log" 2>&1; then
			echo news_failed >"$kept/outcome"
			exit 1
		fi
		cp "$kept"/*.json internal/buildinfo/
		echo not_news_fault >"$kept/outcome"
		exit 0
	fi
	echo ok >"$kept/outcome"
' >"$log" 2>&1
rc=$?
outcome=$(cat "$kept/outcome" 2>/dev/null || true)
case "$outcome" in
infra_error)
	echo "infra_error: low_disk during put-news"
	tail -20 "$kept/compare.log" "$kept/first.log" 2>/dev/null
	exit 75
	;;
compare_news_failed)
	echo "release_compare_error: failed with news but passed without news"
	tail -20 "$kept/compare.log" 2>/dev/null
	exit 1
	;;
news_failed)
	grep -vE '^(ok|PASS|FAIL$)' "$kept/first.log" 2>/dev/null | tail -40
	exit 1
	;;
build_error|compare_not_news|not_news_fault)
	echo "put-news: $outcome (not the fault of news; deferring to full test)" >>"$log"
	;;
ok)
	;;
*)
	if [ "$rc" != 0 ]; then
		cat "$log"
		exit "$rc"
	fi
	;;
esac
[ -z "$formatted" ] || git add --pathspec-from-file=- <<<"$formatted" || exit 1
git add $own && git commit --quiet -m "docs(changelog): $tag" ${formatted:+-m "Formatted with gofmt:
$formatted"} >"$log" 2>&1 || { cat "$log"; exit 1; }
keep=${RELEASE_WORK:-$HOME/.cache/bright-release}/news
mkdir -p "$keep" && cp "$news" "$keep/$(git rev-parse "$commit^{tree}").json" # for kept-news.sh
jq -n --arg commit "$(git rev-parse HEAD)" '{commit: $commit}'
