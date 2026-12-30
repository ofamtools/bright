#!/bin/bash
# check-running.sh: does the daemon run the program that is installed, with its saved data ready?
# It prints {"version": ...}.
bin=~/bin/mabu
[ -x "$bin" ] || bin=~/bin/mab
[ -x "$bin" ] || bin=~/bin/bright
is=$("$bin" version --json 2>/dev/null | jq -r '(.data.version // "") + " " + (.data.commit // "")')
[ -n "${is// /}" ] || { echo "Failed to read installed mabuchii version" >&2; exit 1; }
status=$("$bin" daemon status --json 2>/dev/null || true)
runs=$(printf '%s\n' "$status" | jq -r '(.version // "") + " " + (.commit // "")' 2>/dev/null || true)
[ -n "${runs// /}" ] && [ "$is" = "$runs" ] || { echo "Installed is $is, and the daemon runs ${runs:-nothing}" >&2; exit 1; }

not_ready=$(printf '%s\n' "$status" | jq -r '.dataNotReady // ""' 2>/dev/null || true)
tries=0
last_err=
while [ -n "$not_ready" ] && [ "$tries" -lt 30 ]; do
	sleep 1
	tries=$((tries + 1))
	next_status=$("$bin" daemon status --json 2>/dev/null || true)
	if [ -z "$next_status" ]; then
		last_err="Daemon stopped answering while dataNotReady: $not_ready"
		continue
	fi
	if ! next=$(printf '%s\n' "$next_status" | jq -r '.dataNotReady // ""' 2>/dev/null); then
		last_err="Failed to parse daemon status while dataNotReady: $not_ready"
		continue
	fi
	status=$next_status
	not_ready=$next
	last_err=
done

# Re-check live daemon version before signaling upgrade failure.
if [ -n "$last_err" ] || [ -n "$not_ready" ]; then
	if fresh=$("$bin" daemon status --json 2>/dev/null) && [ -n "$fresh" ]; then
		status=$fresh
		not_ready=$(printf '%s\n' "$status" | jq -r '.dataNotReady // ""' 2>/dev/null || true)
		last_err=
	fi
fi
runs=$(printf '%s\n' "$status" | jq -r '(.version // "") + " " + (.commit // "")' 2>/dev/null || true)
if [ -n "$last_err" ]; then
	echo "$last_err (installed: $is, last seen running: ${runs:-unknown})" >&2
	exit 1
fi
if [ -n "$not_ready" ]; then
	if [ "$is" = "$runs" ]; then
		echo "Daemon already runs installed $runs, but dataNotReady persisted after 30s: $not_ready" >&2
	else
		echo "Daemon dataNotReady after 30s: $not_ready (installed: $is, running: ${runs:-unknown})" >&2
	fi
	exit 1
fi
[ "$is" = "$runs" ] || { echo "Installed is $is, and the daemon runs ${runs:-nothing}" >&2; exit 1; }

jq -n --arg version "${is% *}" '{version: $version}'
