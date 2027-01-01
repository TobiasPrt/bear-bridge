#!/bin/sh
# Signs the app: app/sign.sh dist/bear-bridge.app ["Developer ID Application: ..."]
#
# Without an identity the signature is good for this Mac only. The hardened
# runtime is on either way, because Apple notarizes nothing without it. The two
# programs inside are signed first: the signature of the app covers theirs.
set -eu
app=$1 identity=${2:--}
time=--timestamp
[ "$identity" = - ] && time=--timestamp=none
id=io.github.tobiasprt.bear-bridge
codesign --force --options runtime $time --sign "$identity" --identifier "$id.cloudflared" "$app/Contents/Helpers/cloudflared"
codesign --force --options runtime $time --sign "$identity" --identifier "$id.program" "$app/Contents/Helpers/bear-bridge"
codesign --force --options runtime $time --sign "$identity" "$app"
codesign --verify --strict --deep "$app"
