#!/bin/bash
# whole-branch.sh [BASE]: 1, with the reason, when the folder has something that is not committed, a
# merge that is not finished, or a mark of a clash in a file that the branch changes against BASE.
base=${1:-origin/main}
bad=0
open=$(git status --porcelain) || exit 1
[ ! -e "$(git rev-parse --git-path MERGE_HEAD)" ] || { echo "A merge is open. Finish it with a commit."; bad=1; }
[ -z "$open" ] || { echo "Not committed in $PWD:"; echo "$open" | head -20; bad=1; }
marks=$(git diff -z --name-only --diff-filter=d "$base...HEAD" | xargs -0 git grep -lE '^(<{7}|>{7}) ' HEAD -- 2>/dev/null)
[ -z "$(git diff --name-only "$base...HEAD")" ] && { echo "The branch has nothing that $base does not have"; exit 1; }
[ -z "$marks" ] || { echo "Marks of a clash are left in:"; echo "$marks"; bad=1; }
[ $bad = 0 ] && echo "All of it is committed"
exit $bad
