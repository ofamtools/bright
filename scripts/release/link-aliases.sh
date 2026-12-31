#!/bin/bash
# link-aliases.sh [DIR]: ensure compatibility symlinks point to the primary binary in DIR
# (default ~/bin). When mabu is installed, links mab and mabuchii -> mabu.
# Before the first mabu install, gracefully falls back to linking mabuchii -> mab.
# Atomic via temp symlink + mv so callers never see a missing link.
set -eo pipefail
dir=${1:-$HOME/bin}
if [ -x "$dir/mabu" ]; then
	target=mabu
	aliases=(mab mabuchii)
elif [ -x "$dir/mab" ]; then
	target=mab
	aliases=(mabuchii)
else
	echo "No installed $dir/mabu or $dir/mab to link" >&2
	exit 1
fi
for alias in "${aliases[@]}"; do
	tmp="$dir/.$alias.link.$$"
	ln -sfn "$target" "$tmp"
	mv -f "$tmp" "$dir/$alias"
done
if [ "$target" = "mabu" ]; then
	jq -n --arg bin "$dir/mabu" '{bin: $bin, aliases: ["mab", "mabuchii"]}'
else
	jq -n --arg bin "$dir/mab" '{bin: $bin, aliases: ["mabuchii"]}'
fi
