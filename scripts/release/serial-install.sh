#!/bin/bash
# serial-install.sh TAG PROGRAM: atomically install ~/bin/mab, link mabuchii/bright aliases,
# queue the standalone update-what-runs pipeline (runs=alone) to upgrade the daemon cleanly once
# this release run finishes, and update the newest-version page.
set -euo pipefail
[ $# = 2 ] || { sed -n '2,4s/^# //p' "$0" >&2; exit 2; }
tag=$1
program=$2

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mab || command -v bright)

"$HERE/check-program.sh" "$tag" >/dev/null
"$bin" file replace --path "$HOME/bin/mab" --with "$program" >&2
"$HERE/link-aliases.sh" "$HOME/bin" >/dev/null

"$bin" page create \
	--slug newest-version \
	--title "$tag is installed: g U" \
	--summary "g U loads it into this window" \
	--markdown "# $tag is installed

The binary is installed and the daemon is upgrading in place. Your windows still have the version they began with.

- **g U** loads the new one into a window. Your panes keep running.
- What is new stands on the What's new page.
- The program from before is beside the new one: \`~/bin/mab.old\`." >&2 || true

# Queue daemon upgrade as its own runs=alone pipeline so we never cut off the active release run.
"$bin" pipeline run --id update-what-runs --wait=false >&2 || true

jq -cn --arg version "$tag" '{version: $version}'
