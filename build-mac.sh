#!/bin/sh
# Builds dist/rawflow.app and dist/rawflow-<Version>-macos.zip – only on a Mac:
# The window (Wails) needs cgo and WebKit, which can't be done from Windows.
# On GitHub this runs in .github/workflows/macos.yml. Locally it needs Go and
# the Xcode command line tools (xcode-select --install).
#
# The app is for Apple Silicon and Intel (universal) and only ad hoc signed:
# Without an Apple developer account, macOS blocks it on first launch; once
# System Settings → Privacy & Security → "Open Anyway", then not again until the next update.
set -eu
cd "$(dirname "$0")"

# The version lives only in winres/winres.json (as for Windows).
version=$(sed -n 's/.*"ProductVersion": *"\([^"]*\)".*/\1/p' winres/winres.json | head -n 1)
[ -n "$version" ] || { echo "Version in winres/winres.json nicht gefunden" >&2; exit 1; }

app=dist/rawflow.app
zip=dist/rawflow-$version-macos.zip
rm -rf "$app" "$zip" dist/rawflow.iconset
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

echo "-> rawflow $version: Programm (arm64 + amd64)"
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0 # like LSMinimumSystemVersion in macos/Info.plist (Go needs macOS 12 since 1.25)
# The window uses UTType; otherwise only "wails build" links the framework.
export CGO_LDFLAGS="-framework UniformTypeIdentifiers"
for arch in arm64 amd64; do
  GOARCH=$arch go build -tags production -trimpath -ldflags "-s -w -X main.version=$version" -o "dist/rawflow-$arch" .
done
lipo -create -output "$app/Contents/MacOS/rawflow" dist/rawflow-arm64 dist/rawflow-amd64
rm dist/rawflow-arm64 dist/rawflow-amd64

echo "-> Info.plist, Texte, Icon"
sed "s/VERSION/$version/g" macos/Info.plist > "$app/Contents/Info.plist"
plutil -lint "$app/Contents/Info.plist"
cp -R macos/de.lproj "$app/Contents/Resources/"
plutil -lint "$app/Contents/Resources/de.lproj/InfoPlist.strings"
# Icon from winres/icon.png (256 px) – the largest there is.
set_dir=dist/rawflow.iconset
mkdir -p "$set_dir"
for s in 16 32 128 256; do
  sips -z $s $s winres/icon.png --out "$set_dir/icon_${s}x${s}.png" >/dev/null
done
for s in 16 32 128; do
  d=$((s * 2))
  sips -z $d $d winres/icon.png --out "$set_dir/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$set_dir" -o "$app/Contents/Resources/rawflow.icns"
rm -rf "$set_dir"

echo "-> Signatur (ad hoc)"
codesign --force --deep --sign - "$app"
codesign --verify --deep --strict "$app"

echo "-> $zip"
# ditto instead of zip: keeps the app's structure and permissions.
ditto -c -k --keepParent "$app" "$zip"
