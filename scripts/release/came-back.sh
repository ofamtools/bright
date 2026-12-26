#!/bin/bash
# came-back.sh COMMIT EARLIER_COMMIT REASON HANDOFF: 1, with the reason, when this branch came back with the same
# commit, so that nobody has repaired it yet. Else 0. The last three are of its earlier hand-in.
[ $# = 4 ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
if [ "$1" = "$2" ] && [ -n "$3" ]; then
	printf 'This branch came back, and nothing was committed on it since.\n\n%s\n' "$3"
	[ -z "$4" ] || printf '\nThe handoff of that time:\n\n%s\n' "$4"
	exit 1
fi
echo "Nothing to repair before the review"
