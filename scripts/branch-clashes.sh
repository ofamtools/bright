#!/bin/bash
# branch-clashes.sh BRANCH...: which branches clash with main and with each other. Merges in
# memory only and changes nothing.
cd "$(dirname "$0")/.." || exit 1; B=("$@")
wt(){ git worktree list --porcelain | awk -v b="refs/heads/$1" '/^worktree/{w=$2} $1=="branch"&&$2==b{print w}'; }
for b in "${B[@]}"; do echo "$b: $(git rev-list --count origin/main..$b) commits, behind $(git rev-list --count $b..origin/main), uncommitted files $(git -C "$(wt $b)" status --short | wc -l | tr -d ' ')"; done
t(){ o=$(git merge-tree --write-tree --name-only $1 $2 2>/dev/null) || echo "CLASH $1 + $2: $(echo "$o" | sed -n '2,/^$/p' | tr '\n' ' ')"; }
echo "== with main"; for b in "${B[@]}"; do t origin/main $b; done
echo "== pairs"; for ((i=0;i<${#B[@]};i++)); do for ((j=i+1;j<${#B[@]};j++)); do t ${B[i]} ${B[j]}; done; done; echo end
