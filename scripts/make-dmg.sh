#!/bin/sh
# Packs Bunting.app into a DMG with a link to /Applications, so that users can
# drag the app to install it.
#
# Usage: scripts/make-dmg.sh build/bin/Bunting.app build/bin/Bunting-1.0.0.dmg
set -eu

app="$1"
out="$2"

if [ ! -d "$app" ]; then
  echo "App not found: $app" >&2
  exit 1
fi

stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

# ditto keeps the code signature and extended attributes.
ditto "$app" "$stage/$(basename "$app")"
ln -s /Applications "$stage/Applications"

rm -f "$out"
hdiutil create -volname "Bunting" -srcfolder "$stage" -fs HFS+ -format UDZO -ov "$out" >/dev/null
echo "Created $out"
