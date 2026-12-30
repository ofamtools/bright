#!/bin/bash
# serial-install.sh TAG PROGRAM: atomically install ~/bin/mabu, link mab/mabuchii/bright aliases,
# queue the standalone update-what-runs pipeline (runs=alone) to upgrade the daemon cleanly once
# this release run finishes, and update the newest-version page.
# Refuses to overwrite an unreleased -local build unless MAB_ALLOW_OVERWRITE_LOCAL=1.
set -euo pipefail
[ $# = 2 ] || { sed -n '2,5s/^# //p' "$0" >&2; exit 2; }
tag=$1
program=$2

HERE=$(cd "$(dirname "$0")" && pwd)
bin=$(command -v mabu || command -v mab || command -v bright)

"$HERE/check-program.sh" "$tag" >/dev/null

# Guard: never silently overwrite an unreleased local build (-local / -dev / dirty) whose
# commit is not already an ancestor of the incoming release tag.
installed_bin="$HOME/bin/mabu"
[ -x "$installed_bin" ] || installed_bin="$HOME/bin/mab"
if [ "${MAB_ALLOW_OVERWRITE_LOCAL:-0}" != "1" ] && [ -x "$installed_bin" ]; then
	cur_json=$("$installed_bin" version --json 2>/dev/null || true)
	cur_ver=$(printf '%s\n' "$cur_json" | jq -r '.data.version // ""' 2>/dev/null || true)
	cur_commit=$(printf '%s\n' "$cur_json" | jq -r '.data.commit // ""' 2>/dev/null || true)
	case "$cur_ver" in
	*-local*|*-dev*|*dirty*)
		already_merged=0
		if [ -n "$cur_commit" ] && git rev-parse --git-dir >/dev/null 2>&1; then
			if git merge-base --is-ancestor "$cur_commit" "$tag" 2>/dev/null; then
				already_merged=1
			fi
		fi
		if [ "$already_merged" = "0" ]; then
			reason="Protected local build $cur_ver (${cur_commit:-unknown}) from being overwritten by $tag"
			"$bin" queue hold --id bright-goes-out --on true >&2 || true
			"$bin" record set --kind queue --id bright-goes-out \
				--prop "blockReason=$reason" \
				--prop "blockedTag=$tag" \
				--prop "blockedProgram=$program" \
				--prop "blockedCommit=$cur_commit" >&2 || true
			echo "BLOCKED: $reason. Approve overwrite or release local commits from the Mabuchii UI." >&2
			exit 1
		fi
		;;
	esac
fi

# Preserve pre-cutover ~/bin/mab as ~/bin/mabu.old on the very first install to ~/bin/mabu.
if [ ! -e "$HOME/bin/mabu" ] && [ -f "$HOME/bin/mab" ] && [ ! -L "$HOME/bin/mab" ] && [ ! -e "$HOME/bin/mabu.old" ]; then
	cp -p "$HOME/bin/mab" "$HOME/bin/mabu.old" 2>/dev/null || true
fi

"$bin" file replace --path "$HOME/bin/mabu" --with "$program" >&2
"$HERE/link-aliases.sh" "$HOME/bin" >/dev/null

# Clear any prior local-overwrite release blocker once install succeeds.
"$bin" record set --kind queue --id bright-goes-out \
	--prop "blockReason=" \
	--prop "blockedTag=" \
	--prop "blockedProgram=" \
	--prop "blockedCommit=" >&2 || true

"$bin" page create \
	--slug newest-version \
	--title "$tag is installed: g U" \
	--summary "g U loads it into this window" \
	--markdown "# $tag is installed

The binary is installed and the daemon is upgrading in place. Your windows still have the version they began with.

- **g U** loads the new one into a window. Your panes keep running.
- What is new stands on the What's new page.
- The program from before is beside the new one: \`~/bin/mabu.old\`." >&2 || true

# Queue daemon upgrade as its own runs=alone pipeline so we never cut off the active release run.
"$bin" pipeline run --id update-what-runs --wait=false >&2 || true

jq -cn --arg version "$tag" '{version: $version}'
