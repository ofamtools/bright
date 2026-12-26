#!/bin/bash
# sign.sh PROGRAM: sign it with the Developer ID of this Mac, and check the signature. Only codesign
# touches the keychain. If it asks something, nobody answers here, so it ends after 60 seconds.
set -eo pipefail
[ -f "$1" ] || { sed -n '2,3s/^# //p' "$0"; exit 2; }
HERE=$(cd "$(dirname "$0")" && pwd)
by_us='anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13]' # a Developer ID
if codesign --verify --strict -R="$by_us" "$1" 2>/dev/null; then
	echo "It is signed already"
	exit 0
fi
new=$1.signed
trap 'rm -f "$new"' EXIT
cp "$1" "$new"
"$HERE/limit.sh" 60 codesign --force --options runtime --timestamp --sign "${SIGN_AS:-Developer ID Application}" "$new" 2>&1 ||
	{ echo "codesign did not sign. Status 124 means that it waited for longer than 60 seconds, maybe for a window: $?"; exit 1; }
"$HERE/limit.sh" 60 codesign --verify --deep --strict "$new"
mv -f "$new" "$1"
codesign --display --verbose=2 "$1" 2>&1 | grep -E '^(Authority|TeamIdentifier|Timestamp)=' || true
