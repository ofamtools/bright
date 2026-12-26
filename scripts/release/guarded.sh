#!/bin/bash
# guarded.sh [BASE]: which files the branch changes that nobody changes without the owner, as
# {"files": "a, b"}: the locked tests, the list of known failures, and what judges a branch.
set -eo pipefail
base=${1:-origin/main}
locked=$(git ls-tree --name-only "$base" docs/ | grep '^docs/locked-files-.*\.json$' |
	while read -r list; do git show "$base:$list" | jq -r '.lockedFiles[]?.path, (.existingTestsUnchanged | if type == "array" then .[] | strings else empty end)'; done)
git diff --name-only "$base...HEAD" | { grep -xE -e 'docs/locked-files-.*\.json|scripts/.*' -e "$(sed 's/[].[*^$()+?{|\\]/\\&/g' <<<"${locked:-none/}" | paste -sd '|' -)" || true; } |
	jq -Rn '{files: ([inputs] | if . == [] then "none" else join(", ") end)}'
