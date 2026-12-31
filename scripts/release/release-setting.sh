#!/bin/bash
# release-setting.sh ID DEFAULT: the value of a setting of Mabuchii. DEFAULT when Mabuchii does not know it, or
# cannot be asked.
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0" >&2; exit 2; }
bin=$(command -v mabu || command -v mab) || { printf '%s\n' "$2"; exit 0; }
value=$("$bin" record list --kind setting --json 2>/dev/null |
	jq -r --arg id "$1" '.data[]? | select(.id == $id) | .props.value | select(. != null) | tostring' 2>/dev/null | head -1)
printf '%s\n' "${value:-$2}"
