#!/bin/bash
# put-news.sh NEWS TAG FOLDER COMMIT [BRANCHES_JSON COMMITS_JSON TITLES_JSON TEXTS_JSON]:
# Put the news for TAG into the changelog of FOLDER, compare the release with the one before, check
# both and commit. FOLDER is a checkout at COMMIT. NEWS is a file with {"summary", "changes"}.
# When TITLES_JSON and TEXTS_JSON are provided and validation fails on a 2nd attempt in the same
# run, automatically falls back to plain-news.sh. Caches both exact merged-tree news and per-branch
# commit fragments (Speedup B) under $HOME/.cache/mabuchii-release/news-parts/.
# The full test ran before this, and nothing tests after it. So what fails here and is not the fault
# of the news ends the release (75), with nothing committed: neither other news nor a push helps. Only a
# minor failure (classify-failure.sh) does not: it is repaired in a later release, see defer-failure.sh.
# A release that repairs an earlier one has "repairOf" in the changelog, and "Repairs TAG" in the commit.
# Prints pure JSON {"commit": ...} on stdout.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# -eq 4 ] || [ $# -eq 6 ] || [ $# -eq 8 ] || { sed -n '2,12s/^# //p' "$0" >&2; exit 2; }
news=$1 tag=$2 folder=$3 commit=$4
branches_json=${5:-} commits_json=${6:-} titles_json=${7:-} texts_json=${8:-}

log=$(mktemp)
kept=$(mktemp -d)
trap 'rm -rf "$log" "$kept"' EXIT

# Track attempts per merged tree within this run so a 2nd failure falls back cleanly to plain-news.sh.
tree_sha=$(git -C "$folder" rev-parse "${commit}^{tree}" 2>/dev/null || printf '%s' "$commit")
attempt=1
attempt_file=""
artifacts_dir=${MABUCHII_ARTIFACTS_DIR:-${MAB_ARTIFACTS_DIR:-}}
if [ -n "$artifacts_dir" ] && [ -d "$artifacts_dir" ]; then
	attempt_file="$artifacts_dir/news-attempts-$tree_sha"
	if [ -f "$attempt_file" ]; then
		prev=$(cat "$attempt_file" 2>/dev/null || echo 0)
		case "$prev" in ''|*[!0-9]*) prev=0 ;; esac
		attempt=$((prev + 1))
	fi
	printf '%s\n' "$attempt" >"$attempt_file"
fi

# The release that this one repairs: what the run knows, or what the news say.
repair_of=""
[ -z "$artifacts_dir" ] || [ ! -s "$artifacts_dir/repair.json" ] ||
	repair_of=$(jq -r '.repairOf // ""' "$artifacts_dir/repair.json")
[ -n "$repair_of" ] || repair_of=$(jq -r '.repairOf? // ""' "$news" 2>/dev/null || true)

# goes_on_all_the_same: the tests of the news fail without the news too. Is that minor, and do the news
# add nothing to it? Then it is written down, the news are put back, and the release goes on.
goes_on_all_the_same() {
	[ -n "$artifacts_dir" ] && [ "$("$HERE/release-setting.sh" queue.forward_moving_release true)" = true ] || return 1
	local gate="$kept/gate" names='/^--- FAIL: / { print $3 }' known="$HERE/../known-failures.txt"
	mkdir -p "$gate"
	[ -z "$(comm -23 <(awk "$names" "$kept/first.log" | sort -u) <(awk "$names" "$kept/without.log" | sort -u))" ] || return 1
	cp "$kept/without.log" "$gate/rest.log"
	: >"$gate/said"
	awk '/^--- FAIL: / { t[++k] = $3 }
		/^(FAIL|ok  )\t/ { if ($1 == "FAIL" && !k) print "package", $2; for (i = 1; i <= k; i++) print "test", $2, t[i]; k = 0 }' "$gate/rest.log" >"$gate/failed"
	[ "$("$HERE/classify-failure.sh" "$gate" 1 "$gate/classification.json" | jq -r .severity)" = minor ] || return 1
	# What is known to fail needs no repair of its own.
	jq --rawfile known "$known" '($known | split("\n")) as $k | .failures |= map(select(.name as $n | $k | index($n) | not))' \
		"$gate/classification.json" >"$gate/new.json"
	if [ "$(jq '.failures | length' "$gate/new.json")" -gt 0 ]; then
		"$HERE/defer-failure.sh" "$gate/new.json" "Tests of the news" >&2
	fi
	local f
	for f in $own; do cp "$kept/own/${f##*/}" "$f" || return 1; done
}

validate_news() {
	local file=$1
	[ -s "$file" ] || { echo "There is no news in $file"; return 1; }
	local wrong
	if ! wrong=$(jq -r '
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
		 else "changes has to be a list with at least one change" end) end' "$file" 2>&1); then
		echo "The news cannot be read: $wrong"
		return 1
	fi
	if [ -n "$wrong" ]; then
		echo "$wrong"
		return 1
	fi
	return 0
}

cd "$folder"
own="internal/buildinfo/changelog.json internal/buildinfo/releases.json internal/buildinfo/builtins.json"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "$commit")" ] ||
	{ [ "$(git rev-parse HEAD^)" = "$(git rev-parse "$commit")" ] && git log -1 --format=%s | grep -q '^docs(changelog): '; } ||
	{ echo "$folder is not at $commit" >&2; exit 1; }

apply_and_check() {
	local file=$1
	git reset --quiet --hard "$commit" || return 1
	# One that gofmt cannot read stays as it is.
	git ls-files -z '*.go' | xargs -0 gofmt -l 2>/dev/null | while IFS= read -r gf; do gofmt -w "$gf" 2>/dev/null || true; done
	formatted=$(git diff --name-only)

	local all=internal/buildinfo/changelog.json
	if ! { echo '['; jq --arg v "$tag" --arg d "$(date +%F)" --arg of "$repair_of" '{version: $v, date: $d}
		+ (if $of == "" then {summary} else {repairOf: $of, summary: (.summary as $s | if $s | ascii_downcase | contains("repairs \($of)") then $s else "Repairs \($of): \($s)" end)} end)
		+ {changes: (.changes | map(del(.branch)))}' "$file"; echo ','; tail -n +2 "$all"; } >"$kept/all" ||
		! jq -e --arg v "$tag" '.[0].version == $v and ([.[] | select(.version == $v)] | length == 1)' "$kept/all" >/dev/null; then
		echo "The news does not fit into the changelog" >&2
		return 1
	fi
	cat "$kept/all" >"$all"

	rm -f "$kept/outcome" "$kept/compare.log" "$kept/first.log" "$kept/without.log" "$kept/compare-without.log" "$kept/build.log"
	export GOWORK=off GOFLAGS=-trimpath tag kept own
	local rc=0
	# As in the full test, nothing of Mabuchii is in the environment: a failure here ends the release.
	"$HERE/limit.sh" 1800 ~/bin/heavy bash -c '
		for v in $(compgen -v MABUCHII_ || true) $(compgen -v MAB_ || true) $(compgen -v BRIGHT_ || true) $(compgen -v GIT_ || true); do
			unset "$v"
		done
		fits() {
			local bad=0
			go test -count=1 ./internal/buildinfo || bad=1
			go test -count=1 -run "TestAbout|Changelog|WhatsNew" ./internal/app || bad=1
			return $bad
		}
		if ! go run ./cmd/mabu release compare --version "$tag" >"$kept/compare.log" 2>&1; then
			if grep -qi "no space left on device" "$kept/compare.log" 2>/dev/null; then
				echo infra_error >"$kept/outcome"
				exit 75
			fi
			if ! go build -o /dev/null ./cmd/mabu >"$kept/build.log" 2>&1; then
				echo build_error >"$kept/outcome"
				exit 75
			fi
			git checkout --quiet -- $own
			if go run ./cmd/mabu release compare --version "$tag" >"$kept/compare-without.log" 2>&1; then
				echo compare_news_failed >"$kept/outcome"
				exit 1
			fi
			echo compare_not_news >"$kept/outcome"
			exit 75
		fi
		if ! fits >"$kept/first.log" 2>&1; then
			if grep -qi "no space left on device" "$kept/first.log" 2>/dev/null; then
				echo infra_error >"$kept/outcome"
				exit 75
			fi
			mkdir -p "$kept/own" && cp $own "$kept/own/"
			git checkout --quiet -- $own
			if fits >"$kept/without.log" 2>&1; then
				echo news_failed >"$kept/outcome"
				exit 1
			fi
			echo not_news_fault >"$kept/outcome"
			exit 75
		fi
		echo ok >"$kept/outcome"
	' >"$log" 2>&1 || rc=$?
	local outcome
	outcome=$(cat "$kept/outcome" 2>/dev/null || true)
	case "$outcome" in
	infra_error)
		echo "infra_error: low_disk during put-news" >&2
		tail -20 "$kept/compare.log" "$kept/first.log" 2>/dev/null >&2
		return 75
		;;
	compare_news_failed)
		echo "release_compare_error: failed with news but passed without news" >&2
		tail -20 "$kept/compare.log" 2>/dev/null >&2
		return 1
		;;
	news_failed)
		grep -vE '^(ok|PASS|FAIL$)' "$kept/first.log" 2>/dev/null | tail -40 >&2
		return 1
		;;
	# The last line is what the run shows as the reason.
	build_error)
		tail -40 "$kept/build.log" >&2
		echo "put-news: build_error: the program does not build, whatever the news say" >&2
		return 75
		;;
	compare_not_news)
		tail -40 "$kept/compare.log" >&2
		echo "put-news: compare_not_news: release compare fails without the news too" >&2
		return 75
		;;
	not_news_fault)
		if goes_on_all_the_same; then
			return 0
		fi
		grep -vE '^(ok|PASS|FAIL$)' "$kept/first.log" | tail -40 >&2
		echo "put-news: not_news_fault: the tests of the news fail without them too" >&2
		return 75
		;;
	ok)
		return 0
		;;
	*)
		cat "$log" >&2
		[ "$rc" != 0 ] || rc=1
		return "$rc"
		;;
	esac
}

formatted=""
use_news="$news"
err_msg=""
rc=0
if ! err_msg=$(validate_news "$use_news"); then
	rc=1
	printf '%s\n' "$err_msg" >&2
else
	rc=0
	apply_and_check "$use_news" || rc=$?
fi

if [ "$rc" -eq 75 ]; then
	exit 75
fi

# Automatic plain-news fallback on 2nd failure in the same run (when titles/texts were supplied).
if [ "$rc" -ne 0 ] && [ "$attempt" -ge 2 ] && [ -n "$titles_json" ] && [ -n "$texts_json" ]; then
	echo "put-news: falling back to plain-news.sh after attempt $attempt failed" >&2
	"$HERE/plain-news.sh" "$titles_json" "$texts_json" >"$kept/plain.json"
	use_news="$kept/plain.json"
	if ! err_msg=$(validate_news "$use_news"); then
		printf '%s\n' "$err_msg" >&2
		exit 1
	fi
	rc=0
	apply_and_check "$use_news" || rc=$?
	[ "$rc" -eq 0 ] || exit "$rc"
elif [ "$rc" -ne 0 ]; then
	exit "$rc"
fi

[ -z "$formatted" ] || git add --pathspec-from-file=- <<<"$formatted"
git add $own
said=(-m "docs(changelog): $tag")
[ -z "$repair_of" ] || said+=(-m "Repairs $repair_of")
[ -z "$formatted" ] || said+=(-m "Formatted with gofmt:
$formatted")
git commit --quiet "${said[@]}" >"$log" 2>&1 || { cat "$log" >&2; exit 1; }

release_work=${RELEASE_WORK:-$HOME/.cache/mabuchii-release}
keep="$release_work/news"
mkdir -p "$keep"
cp "$use_news" "$keep/$(git rev-parse "$commit^{tree}").json"

# Speedup B: cache per-branch news fragments keyed by branch commit SHA.
if [ -n "$branches_json" ] && [ -n "$commits_json" ]; then
	parts_dir="$release_work/news-parts"
	mkdir -p "$parts_dir"
	n=$(jq 'if type == "array" then length else 0 end' <<<"$branches_json" 2>/dev/null || echo 0)
	if [ "$n" -eq 1 ]; then
		b=$(jq -r '.[0] // ""' <<<"$branches_json")
		c=$(jq -r '.[0] // ""' <<<"$commits_json")
		if [ -n "$c" ]; then
			jq --arg b "$b" --arg c "$c" '{branch: $b, commit: $c, summary, changes}' "$use_news" >"$parts_dir/$c.json.tmp" &&
				mv -f "$parts_dir/$c.json.tmp" "$parts_dir/$c.json"
		fi
	elif [ "$n" -gt 1 ]; then
		i=0
		while [ "$i" -lt "$n" ]; do
			b=$(jq -r --argjson i "$i" '.[$i] // ""' <<<"$branches_json")
			c=$(jq -r --argjson i "$i" '.[$i] // ""' <<<"$commits_json")
			if [ -n "$b" ] && [ -n "$c" ]; then
				branch_changes=$(jq --arg b "$b" '[.changes[] | select(.branch == $b)]' "$use_news" 2>/dev/null || echo '[]')
				if [ "$(jq 'length' <<<"$branch_changes" 2>/dev/null || echo 0)" -gt 0 ]; then
					jq -n --arg b "$b" --arg c "$c" --argjson ch "$branch_changes" \
						'{branch: $b, commit: $c, summary: ($ch[0].text // ""), changes: $ch}' >"$parts_dir/$c.json.tmp" &&
						mv -f "$parts_dir/$c.json.tmp" "$parts_dir/$c.json"
				fi
			fi
			i=$((i + 1))
		done
	fi
	{ ls -t "$parts_dir"/*.json 2>/dev/null || true; } | tail -n +201 | while IFS= read -r old; do rm -f "$old"; done
fi

[ -z "$attempt_file" ] || rm -f "$attempt_file"
jq -n --arg commit "$(git rev-parse HEAD)" '{commit: $commit}'
