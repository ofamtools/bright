#!/bin/bash
# try-signing.sh [PROGRAM]: sign a copy of a program the way a release does, and throw the copy away.
# Nothing is installed or changed. The owner is at the Mac for the first time, because a window may ask.
set -eo pipefail
HERE=$(cd "$(dirname "$0")" && pwd)
folder=$(mktemp -d) && trap 'rm -rf "$folder"' EXIT
cp "${1:-$(command -v mab || command -v bright)}" "$folder/try"
codesign --remove-signature "$folder/try"
"$HERE/sign.sh" "$folder/try"
"$folder/try" version --json | jq -r '"The signed copy runs: " + .message'
echo "Signing works here. The copy is gone."
