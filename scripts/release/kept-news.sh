#!/bin/bash
# kept-news.sh FOLDER FILE: 0 when the news for exactly what FOLDER has were written before, as after
# a restart. Then they are in FILE. Else 1. put-news.sh keeps them.
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
kept=${RELEASE_WORK:-$HOME/.cache/bright-release}/news/$(git -C "$1" rev-parse 'HEAD^{tree}').json
[ -s "$kept" ] && cp "$kept" "$2" && echo "Written already, for the same files" && exit 0
echo "Nobody has written them yet"
exit 1
