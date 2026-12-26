#!/bin/bash
# is-new.sh COMMIT BASE: 1 when the merge COMMIT has nothing that BASE does not have. Then a release was cut
# off after its push, and nothing has to go out again.
[ $# = 2 ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
[ "$1" != "$2" ] || { echo "All of it is out already"; exit 1; }
