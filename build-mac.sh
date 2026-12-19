#!/bin/sh
# Baut dist/rawflow.app und dist/rawflow-<Version>-macos.zip – nur auf einem Mac:
# Das Fenster (Wails) braucht cgo und WebKit, das geht nicht von Windows aus.
# Auf GitHub läuft das in .github/workflows/macos.yml. Lokal braucht es Go und
# die Xcode-Kommandozeilentools (xcode-select --install).
#
# Die App ist für Apple Silicon und Intel (Universal) und nur ad hoc signiert:
# Ohne Apple-Entwicklerkonto blockt macOS sie beim ersten Start; einmal
# Systemeinstellungen → Datenschutz & Sicherheit → "Dennoch öffnen", dann bis zum nächsten Update nicht mehr.
set -eu
cd "$(dirname "$0")"

# Die Version steht nur in winres/winres.json (wie für Windows).
version=$(sed -n 's/.*"ProductVersion": *"\([^"]*\)".*/\1/p' winres/winres.json | head -n 1)
[ -n "$version" ] || { echo "Version in winres/winres.json nicht gefunden" >&2; exit 1; }

app=dist/rawflow.app
zip=dist/rawflow-$version-macos.zip
rm -rf "$app" "$zip" dist/rawflow.iconset
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"

echo "-> rawflow $version: Programm (arm64 + amd64)"
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=12.0 # wie LSMinimumSystemVersion in macos/Info.plist (Go braucht seit 1.25 macOS 12)
# Das Fenster nutzt UTType; das Framework hängt sonst nur "wails build" an.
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
# Icon aus winres/icon.png (256 px) – das größte, das es gibt.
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
# ditto statt zip: behält die Struktur und Rechte der App.
ditto -c -k --keepParent "$app" "$zip"
