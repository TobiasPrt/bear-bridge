#!/bin/sh
# Builds dist/bear-bridge.app and dist/Bear-Bridge.dmg. It needs the Go version
# of go.mod and Xcode or its command line tools, and it opens neither.
#
#   app/build.sh                    for Apple silicon and Intel
#   app/build.sh --native           only for this Mac, which is faster
#   app/build.sh --version 1.2.3    instead of the version in the formula
#   app/build.sh --no-dmg           only the app
#
# The app is signed for this Mac only. To give it to others, sign it again with
# app/sign.sh, pack it with app/pack.sh and let Apple notarize it.
set -eu
cd "$(dirname "$0")/.."

# The program for the private line. To update it, change all three lines. The
# checksums are in the release on GitHub.
cloudflared_version=2026.12.2
cloudflared_arm64=9a01239dc2fbdb1af4b7ea7230db612069ae2e6a2ca4466ee70e18b04b7156e3
cloudflared_amd64=f64432dc7b116f78f70853900cc2bb2fd8bc2d9b38acd704b23dcdce2cacfa97

minimum=15.0 # macOS, as in app/Package.swift and Info.plist; cloudflared needs it
archs="arm64 amd64"
version=$(sed -n 's/.*tag: "v\(.*\)".*/\1/p' Formula/bear-bridge.rb)
dmg=yes
while [ $# -gt 0 ]; do
	case $1 in
	--native) archs=$(go env GOHOSTARCH) ;;
	--version) version=$2; shift ;;
	--no-dmg) dmg=no ;;
	*) sed -n '2,12s/^# \{0,1\}//p' "$0"; exit 2 ;;
	esac
	shift
done
number=$(echo "$version" | sed 's/[-+].*//')
echo "$number" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || { echo "The version must be like 1.2.3, not $version." >&2; exit 2; }

work=app/.build/bundle
bundle=dist/bear-bridge.app
cache=app/.build/cloudflared/$cloudflared_version
rm -rf "$work" "$bundle"
mkdir -p "$work" "$cache" "$bundle/Contents/MacOS" "$bundle/Contents/Helpers" "$bundle/Contents/Resources/Licenses"

apps='' bridges='' tunnels=''
for arch in $archs; do
	swift=$arch
	[ "$arch" = amd64 ] && swift=x86_64
	echo "App for $swift"
	swift build --package-path app --configuration release --product BearBridge --triple "$swift-apple-macosx$minimum"
	cp "$(swift build --package-path app --configuration release --triple "$swift-apple-macosx$minimum" --show-bin-path)/BearBridge" "$work/app-$arch"

	echo "bear-bridge for $arch"
	GOOS=darwin GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=$version" -o "$work/bear-bridge-$arch" ./cmd/bear-bridge

	echo "cloudflared $cloudflared_version for $arch"
	archive=$cache/cloudflared-darwin-$arch.tgz
	eval "sum=\$cloudflared_$arch"
	if ! echo "$sum  $archive" | shasum -a 256 --check --status 2>/dev/null; then
		curl --fail --silent --show-error --location --retry 3 --output "$archive" \
			"https://github.com/cloudflare/cloudflared/releases/download/$cloudflared_version/cloudflared-darwin-$arch.tgz"
		echo "$sum  $archive" | shasum -a 256 --check --status || { rm -f "$archive"; echo "The checksum of cloudflared is wrong." >&2; exit 1; }
	fi
	mkdir -p "$work/$arch"
	tar -xzf "$archive" -C "$work/$arch" cloudflared
	for program in "$work/$arch/cloudflared" "$work/bear-bridge-$arch"; do
		needs=$(vtool -show-build "$program" | awk '$1 == "minos" { print $2 }')
		if [ "$(printf '%s\n%s\n' "$needs" "$minimum" | sort -V | tail -1)" != "$minimum" ]; then
			echo "$program needs macOS $needs, but the app says $minimum. Change it in all three places." >&2
			exit 1
		fi
	done
	apps="$apps $work/app-$arch" bridges="$bridges $work/bear-bridge-$arch" tunnels="$tunnels $work/$arch/cloudflared"
done

# shellcheck disable=SC2086 # several files each
{
	lipo -create $apps -output "$bundle/Contents/MacOS/BearBridge"
	lipo -create $bridges -output "$bundle/Contents/Helpers/bear-bridge"
	lipo -create $tunnels -output "$bundle/Contents/Helpers/cloudflared"
}
chmod 755 "$bundle"/Contents/MacOS/* "$bundle"/Contents/Helpers/*

sed -e "s/VERSION/$version/" -e "s/NUMBER/$number/" app/Resources/Info.plist > "$bundle/Contents/Info.plist"
plutil -lint -s "$bundle/Contents/Info.plist"
printf 'APPL????' > "$bundle/Contents/PkgInfo"
cp -R app/Resources/*.png app/Resources/*.json app/Resources/*.icns app/Resources/en.lproj "$bundle/Contents/Resources/"

# What is inside belongs to others too, and their licences ask for a notice.
licenses=$bundle/Contents/Resources/Licenses
cp LICENSE "$licenses/bear-bridge.txt"
cp app/Resources/cloudflared-license.txt "$licenses/cloudflared $cloudflared_version.txt"
cp "$(go env GOROOT)/LICENSE" "$licenses/Go.txt" 2>/dev/null || cp "$(go env GOROOT)/../LICENSE" "$licenses/Go.txt"
set -- $bridges
go version -m "$1" | awk '$1 == "dep" { print $2 }' | while read -r module; do
	dir=$(go list -m -f '{{.Dir}}' "$module")
	found=no
	for file in "$dir"/LICENSE* "$dir"/COPYING* "$dir"/NOTICE*; do
		[ -f "$file" ] || continue
		found=yes
		cat "$file" >> "$licenses/$(echo "$module" | tr / -).txt"
	done
	[ $found = yes ] || { echo "$module has no licence file." >&2; exit 1; }
done
chmod -R u+w,go+rX "$bundle"

app/sign.sh "$bundle"
echo "Built $bundle, version $version"
[ $dmg = no ] || app/pack.sh "$bundle"
