#!/bin/sh
# Signs the app or the disk image:
#
#   app/sign.sh dist/bear-bridge.app      for this Mac only
#   KEYCHAIN=<file> app/sign.sh <file>    with the certificate from app/certificate.sh
#
# The hardened runtime is on either way, because Apple notarizes nothing without
# it. The two programs inside the app are signed first: the signature of the app
# covers theirs.
set -eu
target=$1
if [ -n "${KEYCHAIN:-}" ]; then
	identity=$(security find-identity -p codesigning "$KEYCHAIN" | awk '/"Developer ID Application: / { print $2; exit }')
	[ -n "$identity" ] || { echo "There is no certificate in $KEYCHAIN." >&2; exit 1; }
	set -- --sign "$identity" --keychain "$KEYCHAIN" --timestamp
else
	set -- --sign - --timestamp=none
fi
case $target in
*.dmg)
	codesign --force "$@" "$target"
	codesign --verify --strict "$target"
	;;
*)
	id=io.github.tobiasprt.bear-bridge
	codesign --force --options runtime "$@" --identifier "$id.cloudflared" "$target/Contents/Helpers/cloudflared"
	codesign --force --options runtime "$@" --identifier "$id.program" "$target/Contents/Helpers/bear-bridge"
	codesign --force --options runtime "$@" "$target"
	codesign --verify --strict --deep "$target"
	;;
esac
