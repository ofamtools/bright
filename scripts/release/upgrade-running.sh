#!/bin/bash
# upgrade-running.sh: ensure mab/mabuchii/bright symlinks point to ~/bin/mabu (falling back to
# ~/bin/mab before the first mabu install), upgrade the daemon in place if it is not yet running
# the installed version, verify it answers with ready data, and print pure JSON {"version": ...}
# on stdout.
set -euo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)

if [ -x "$HOME/bin/mabu" ] || [ -x "$HOME/bin/mab" ]; then
	"$HERE/link-aliases.sh" "$HOME/bin" >/dev/null
fi

if out=$("$HERE/check-running.sh" 2>/dev/null); then
	printf '%s\n' "$out"
	exit 0
fi

bin="$HOME/bin/mabu"
[ -x "$bin" ] || bin="$HOME/bin/mab"
[ -x "$bin" ] || bin="$HOME/bin/bright"
"$bin" daemon upgrade --force >&2 || true

"$HERE/check-running.sh"
