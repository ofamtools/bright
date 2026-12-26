#!/bin/bash
# check-running.sh: does the daemon run the program that is installed? It prints {"version": ...}.
is=$(~/bin/bright version --json | jq -r '.data.version + " " + .data.commit')
runs=$(~/bin/bright daemon status --json | jq -r '.version + " " + .commit')
[ -n "$is" ] && [ "$is" = "$runs" ] || { echo "Installed is $is, and the daemon runs $runs"; exit 1; }
jq -n --arg version "${is% *}" '{version: $version}'
