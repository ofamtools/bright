#!/bin/bash
# any-left.sh LIST: 1 when this JSON list is empty.
[ "$(jq -n --argjson list "$1" '$list | length')" != 0 ] || { echo "Each one clashes with another"; exit 1; }
