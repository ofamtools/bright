#!/bin/bash
# check-running.sh: does the daemon run the program that is installed, with its saved data ready?
# It prints {"version": ...}.
is=$(~/bin/bright version --json | jq -r '.data.version + " " + .data.commit')
status=$(~/bin/bright daemon status --json)
runs=$(printf '%s\n' "$status" | jq -r '.version + " " + .commit')
[ -n "$is" ] && [ "$is" = "$runs" ] || { echo "Installed is $is, and the daemon runs $runs" >&2; exit 1; }

not_ready=$(printf '%s\n' "$status" | jq -r '.dataNotReady // ""')
tries=0
while [ -n "$not_ready" ] && [ "$tries" -lt 8 ]; do
	sleep 1
	tries=$((tries + 1))
	status=$(~/bin/bright daemon status --json) || { echo "Daemon stopped answering while dataNotReady: $not_ready" >&2; exit 1; }
	next=$(printf '%s\n' "$status" | jq -r '.dataNotReady // ""') || { echo "Failed to parse daemon status while dataNotReady: $not_ready" >&2; exit 1; }
	not_ready=$next
done
if [ -n "$not_ready" ]; then
	echo "Daemon dataNotReady: $not_ready" >&2
	exit 1
fi
runs=$(printf '%s\n' "$status" | jq -r '.version + " " + .commit')
[ "$is" = "$runs" ] || { echo "Installed is $is, and the daemon runs $runs" >&2; exit 1; }

jq -n --arg version "${is% *}" '{version: $version}'
