#!/bin/sh
# Checks a disk image as the Mac of a user does, before it is published:
#
#   app/check.sh dist/Bear-Bridge.dmg
#
# It fails unless the image and the app in it are signed with a Developer ID,
# notarized and complete.
set -eu
image=$1
stop() {
	[ -z "${GITHUB_ACTIONS:-}" ] || printf '::error::'
	echo "$1 Nothing was published."
	exit 1
}
# Where Gatekeeper is off, spctl accepts everything. So its reason counts. The
# name of the owner is in the other lines.
gatekeeper() {
	answer=$(spctl --assess --verbose=2 "$@" 2>&1 || :)
	echo "$answer" | grep -q '^source=Notarized Developer ID$' ||
		stop "macOS would not open $(basename "$image") without a warning: $(echo "$answer" | grep -v '^origin=' | tr '\n' ' ')"
}
hdiutil verify -quiet "$image" || stop "The disk image is damaged."
xcrun stapler validate -q "$image" || stop "Apple's answer is not attached to the disk image."
gatekeeper --type open --context context:primary-signature "$image"

folder=$(mktemp -d)
trap 'hdiutil detach -quiet "$folder/image" 2>/dev/null || :; rm -rf "$folder"' EXIT
mkdir "$folder/image"
hdiutil attach -quiet -readonly -nobrowse -mountpoint "$folder/image" "$image"
app=$folder/image/bear-bridge.app
xcrun stapler validate -q "$app" || stop "Apple's answer is not attached to the app."
codesign --verify --strict --deep "$app" || stop "The signature of the app is broken."
gatekeeper --type execute "$app"
for program in MacOS/BearBridge Helpers/bear-bridge Helpers/cloudflared; do
	for arch in arm64 x86_64; do
		lipo "$app/Contents/$program" -verify_arch $arch || stop "$program does not run on every Mac: $arch is missing."
	done
done
want=$(sed -n 's/.*tag: "v\(.*\)".*/\1/p' "$(dirname "$0")/../Formula/bear-bridge.rb")
has=$(plutil -extract BearBridgeVersion raw "$app/Contents/Info.plist")
[ "$has" = "$want" ] || stop "The app has version $has, but Formula/bear-bridge.rb has $want."
echo "The disk image and the app, version $has, open without a warning."
