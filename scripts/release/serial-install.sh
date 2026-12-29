#!/bin/bash
# serial-install.sh TAG PROGRAM: atomically install ~/bin/mab, link mabuchii/bright aliases,
# upgrade the daemon in place (preserving all panes), and update the newest-version page.
set -euo pipefail
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0" >&2; exit 2; }
tag=$1
program=$2

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mab || command -v bright)

"$HERE/check-program.sh" "$tag" >/dev/null
"$bin" file replace --path "$HOME/bin/mab" --with "$program" >&2
"$HERE/link-aliases.sh" "$HOME/bin" >/dev/null

ver_json=$("$HERE/upgrade-running.sh")
ver=$(printf '%s\n' "$ver_json" | tail -n 1 | jq -r '.version // ""')
[ -n "$ver" ] || ver="$tag"

"$bin" page create \
	--slug newest-version \
	--title "$ver is installed: g U" \
	--summary "g U loads it into this window" \
	--markdown "# $ver is installed

The daemon runs it already. Your windows still have the version they began with.

- **g U** loads the new one into a window. Your panes keep running.
- What is new stands on the What's new page.
- The program from before is beside the new one: \`~/bin/mab.old\`." >&2 || true

jq -n --arg version "$ver" '{version: $version}'
