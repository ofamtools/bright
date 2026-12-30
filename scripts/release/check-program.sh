#!/bin/bash
# check-program.sh TAG: is the program of this release whole, signed and of this version? It prints
# {"program": FILE}, or what is wrong with it.
[ -n "$1" ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
programs=${RELEASE_WORK:-$HOME/.cache/bright-release}/programs
program=$programs/mabu-$1
[ -x "$program" ] || program=$programs/mab-$1
[ -x "$program" ] || program=$programs/bright-$1
[ -x "$program" ] || { echo "There is no program $programs/mabu-$1, $programs/mab-$1, or $programs/bright-$1. build.sh and sign.sh make it"; exit 1; }
"$(dirname "$0")/limit.sh" 60 codesign --verify --deep --strict "$program" 2>&1 || exit 1
is=$("$program" version --json | jq -r .data.version)
[ "$is" = "$1" ] || { echo "$program says that it is ${is:-nothing}"; exit 1; }
jq -n --arg program "$program" '{program: $program}'
