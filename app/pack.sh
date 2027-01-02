#!/bin/sh
# Packs the app: app/pack.sh dist/bear-bridge.app. The result is Bear-Bridge.dmg
# next to it, with a link to the Applications folder. The look of its window is
# ready in app/disk-image, so nothing here has to ask Finder.
set -eu
app=$1
look=$(dirname "$0")/disk-image
image=$(dirname "$app")/Bear-Bridge.dmg
folder=$(mktemp -d)
trap 'rm -rf "$folder"' EXIT
cp -R "$app" "$folder/"
ln -s /Applications "$folder/Applications"
mkdir "$folder/.background"
cp "$look/background.tiff" "$folder/.background/"
cp "$look/DS_Store" "$folder/.DS_Store"
rm -f "$image"
hdiutil create -quiet -volname "Bear Bridge" -srcfolder "$folder" -fs HFS+ -format UDZO "$image"
hdiutil verify -quiet "$image"
echo "Packed $image"
