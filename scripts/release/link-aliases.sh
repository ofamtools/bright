#!/bin/bash
# link-aliases.sh [DIR]: ensure compatibility symlinks point to the primary binary in DIR
# (default ~/bin). When mabu is installed, links mab, mabuchii, and bright -> mabu.
# Before the first mabu install, gracefully falls back to linking mabuchii and bright -> mab.
# Atomic via temp symlink + mv so callers never see a missing link.
set -eo pipefail
dir=${1:-$HOME/bin}
if [ -x "$dir/mabu" ]; then
	target=mabu
	aliases=(mab mabuchii bright)
elif [ -x "$dir/mab" ]; then
	target=mab
	aliases=(mabuchii bright)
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
	jq -n --arg bin "$dir/mabu" '{bin: $bin, aliases: ["mab", "mabuchii", "bright"]}'
else
	jq -n --arg bin "$dir/mab" '{bin: $bin, aliases: ["mabuchii", "bright"]}'
fi
