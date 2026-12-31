#!/bin/bash
# preflight-branch.sh BRANCH EARLIER_COMMIT EARLIER_REASON EARLIER_HANDOFF [BASE]:
# Run all branch pre-flight checks in cheapest-first order in the branch worktree:
# 1. Came-back check against live HEAD (so repair commits clear it cleanly).
# 2. Whole-branch check (no open merge, clean tree, non-empty diff vs BASE, no conflict markers).
# 3. Clash check + auto branch.bring_in with mid-turn retry (exit 75 if still busy; exit 1 if marked).
# 4. Speedup C: fast gofmt + targeted go vet + go test on ONLY Go packages modified vs BASE
#    (skipping slow full internal/app suite; running only touched internal/app tests or test-compile).
# 5. Guarded files check -> prints pure JSON {"files": "..."} on stdout.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
[ $# -ge 4 ] && [ $# -le 5 ] || { sed -n '2,9s/^# //p' "$0" >&2; exit 2; }
branch=$1 earlier_commit=$2 earlier_reason=$3 earlier_handoff=$4 base=${5:-origin/main}
bin=$(command -v mabu || command -v mab)

# 1. Came-back check against live HEAD.
head_sha=$(git rev-parse HEAD)
if [ -n "$earlier_commit" ] && [ -n "$earlier_reason" ]; then
	earlier_full=$(git rev-parse --verify --quiet "${earlier_commit}^{commit}" 2>/dev/null || printf '%s' "$earlier_commit")
	if [ "$head_sha" = "$earlier_full" ]; then
		printf 'This branch came back, and nothing was committed on it since.\n\n%s\n' "$earlier_reason" >&2
		[ -z "$earlier_handoff" ] || printf '\nThe handoff of that time:\n\n%s\n' "$earlier_handoff" >&2
		exit 1
	fi
fi

# 2. Whole-branch check (clean tree, no open merge, diff exists, no conflict markers).
if ! whole_out=$("$HERE/whole-branch.sh" "$base" 2>&1); then
	printf '%s\n' "$whole_out" >&2
	exit 1
fi

# 3. Clash check with origin/main; auto-merge via branch.bring_in if clashed (respecting mid-turn panes).
errs=$(mktemp)
log=$(mktemp)
trap 'rm -f "$errs" "$log"' EXIT
branches_json=$(jq -nc --arg b "$branch" '[$b]')
if ! clash_out=$("$bin" branch check_clash --path "$PWD" --branches "$branches_json" --json 2>"$errs"); then
	printf 'infra_error: branch.check_clash failed: %s %s\n' "$clash_out" "$(cat "$errs")" >&2
	exit 75
fi
clash_ans=$(jq -r '.data.answer // ""' <<<"$clash_out" 2>/dev/null || true)
case "$clash_ans" in
clean | clash) ;;
*)
	printf 'infra_error: branch.check_clash gave no answer: %s %s\n' "$clash_out" "$(cat "$errs")" >&2
	exit 75
	;;
esac
if [ "$clash_ans" = "clash" ]; then
	brought=0
	for attempt in 1 2 3 4 5 6; do
		if bring_out=$("$bin" branch bring_in --path "$PWD" --json 2>"$errs"); then
			bring_ans=$(jq -r '.data.answer // ""' <<<"$bring_out" 2>/dev/null || true)
			case "$bring_ans" in
			clean) ;;
			marked)
				jq -r '.message // "Merge conflicts marked; resolve and commit"' <<<"$bring_out" >&2
				exit 1
				;;
			*)
				printf 'infra_error: branch.bring_in gave no answer: %s %s\n' "$bring_out" "$(cat "$errs")" >&2
				exit 75
				;;
			esac
			brought=1
			break
		fi
		if [ "$attempt" -ge 6 ]; then
			printf 'infra_error: branch.bring_in could not run after %d attempts:\n%s\n' "$attempt" "$bring_out$(cat "$errs")" >&2
			exit 75
		fi
		sleep 20
	done
	[ "$brought" = 1 ] || exit 75
	if ! whole_out=$("$HERE/whole-branch.sh" "$base" 2>&1); then
		printf '%s\n' "$whole_out" >&2
		exit 1
	fi
fi

# 4. Speedup C: fast targeted gofmt + go vet + go test on ONLY Go packages modified vs BASE.
all_go_changes=$(git diff --name-only "$base...HEAD" -- '*.go' || true)
go_files=$(printf '%s\n' "$all_go_changes" | while IFS= read -r f; do
	[ -n "$f" ] && [ -f "$f" ] && printf '%s\n' "$f"
done || true)

if [ -n "$all_go_changes" ]; then
	if [ -n "$go_files" ]; then
		unfmt=$(printf '%s\n' "$go_files" | while IFS= read -r f; do gofmt -l "$f"; done)
		if [ -n "$unfmt" ]; then
			printf 'Unformatted Go files (run gofmt -w):\n%s\n' "$unfmt" >&2
			exit 1
		fi
	fi

	pkgs=$(printf '%s\n' "$all_go_changes" | while IFS= read -r f; do
		[ -n "$f" ] || continue
		d=$(dirname "$f")
		[ -d "$d" ] || continue
		# Only include directories that still contain at least one .go file.
		if compgen -G "$d/*.go" >/dev/null 2>&1; then
			[ "$d" = "." ] && echo "." || echo "./$d"
		fi
	done | sort -u || true)

	if [ -n "$pkgs" ]; then
		other_pkgs=$(printf '%s\n' "$pkgs" | grep -vx './internal/app' || true)
		has_app=0
		if printf '%s\n' "$pkgs" | grep -qx './internal/app'; then
			has_app=1
		fi

		known_file="$HERE/../known-failures.txt"
		known_skip=""
		if [ -f "$known_file" ]; then
			kf=$(grep -v '^[[:space:]]*$' "$known_file" | paste -sd '|' - || true)
			[ -z "$kf" ] || known_skip="^(${kf})\$"
		fi

		app_tests=""
		if [ "$has_app" = 1 ] && [ -n "$go_files" ]; then
			raw_app_tests=$(printf '%s\n' "$go_files" | grep '^internal/app/.*_test\.go$' | while IFS= read -r f; do
				sed -n 's/^func \(Test[A-Za-z0-9_]*\)(.*/\1/p' "$f"
			done | sort -u || true)
			if [ -n "$raw_app_tests" ]; then
				if [ -f "$known_file" ]; then
					app_tests=$(printf '%s\n' "$raw_app_tests" | grep -vxF -f "$known_file" | paste -sd '|' - || true)
				else
					app_tests=$(printf '%s\n' "$raw_app_tests" | paste -sd '|' - || true)
				fi
			fi
		fi

		# Strip MABUCHII_*, MAB_*, BRIGHT_*, GIT_* inside the heavy test invocation so tests run in a clean env.
		if ! "$HERE/limit.sh" 300 ~/bin/heavy bash -c '
			set -euo pipefail
			# Names only: the values of the run are in the environment too, and have several lines.
			for v in $(compgen -v MABUCHII_ || true) $(compgen -v MAB_ || true) $(compgen -v BRIGHT_ || true) $(compgen -v GIT_ || true); do
				unset "$v"
			done
			export GOWORK=off GOFLAGS=-trimpath
			pkgs="$1"
			other_pkgs="$2"
			has_app="$3"
			app_tests="$4"
			known_skip="$5"

			# shellcheck disable=SC2086
			go vet $pkgs
			if [ -n "$other_pkgs" ]; then
				if [ -n "$known_skip" ]; then
					# shellcheck disable=SC2086
					go test -count=1 -timeout 120s -skip "$known_skip" $other_pkgs
				else
					# shellcheck disable=SC2086
					go test -count=1 -timeout 120s $other_pkgs
				fi
			fi
			if [ "$has_app" = 1 ]; then
				if [ -n "$app_tests" ]; then
					go test -count=1 -timeout 120s -run "^(${app_tests})\$" ./internal/app
				else
					go test -c -o /dev/null ./internal/app
				fi
			fi
		' _ "$pkgs" "$other_pkgs" "$has_app" "$app_tests" "$known_skip" >"$log" 2>&1; then
			if grep -qi 'no space left on device' "$log" 2>/dev/null; then
				echo "infra_error: low_disk during preflight targeted checks" >&2
				tail -n 20 "$log" >&2
				exit 75
			fi
			echo "Preflight targeted Go checks failed:" >&2
			tail -n 80 "$log" >&2
			exit 1
		fi
	fi
fi

# 5. Guarded files check -> pure JSON output on stdout.
"$HERE/guarded.sh" "$base"
