#!/bin/bash
# link-aliases.sh [DIR]: ensure mabuchii and bright compatibility symlinks point to mab in DIR
# (default ~/bin). Atomic via temp symlink + mv so callers never see a missing link.
set -eo pipefail
dir=${1:-$HOME/bin}
[ -x "$dir/mab" ] || { echo "No installed $dir/mab to link" >&2; exit 1; }
for alias in mabuchii bright; do
	tmp="$dir/.$alias.link.$$"
	ln -sfn mab "$tmp"
	mv -f "$tmp" "$dir/$alias"
done
jq -n --arg bin "$dir/mab" '{bin: $bin, aliases: ["mabuchii", "bright"]}'
