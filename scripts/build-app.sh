#!/bin/bash
# Builds dist/Ark.app: a universal (Apple Silicon + Intel) macOS app containing
# the Swift window wrapper and the Go server.
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(cat VERSION)}"
PUBLIC_KEY=""
BUILD=build
APP=dist/Ark.app
if [ "${1:-}" = --release-stage ]; then
  # A new staging directory keeps a release independent of local builds.
  PUBLIC_KEY=$(tr -d '[:space:]' < release/public-key.txt)
  [ -n "$PUBLIC_KEY" ] || { echo "Missing Ark update public key" >&2; exit 1; }
  BUILD="${2:?missing staging directory}/build"
  APP="$2/Ark.app"
  [ ! -e "$BUILD" ] && [ ! -e "$APP" ] || { echo "Release stage is not empty" >&2; exit 1; }
  unset SIGN_IDENTITY
else
  rm -rf "$BUILD" "$APP"
fi
mkdir -p "$BUILD" "$APP/Contents/MacOS" "$APP/Contents/Resources"

echo "› Go server (arm64 + amd64)"
LDFLAGS="-s -w -X github.com/gbdubs/offline-internet/internal/server.Version=$VERSION -X github.com/gbdubs/offline-internet/internal/update.PublicKey=$PUBLIC_KEY"
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "$LDFLAGS" -o "$BUILD/ark-arm64" ./cmd/ark
CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "$LDFLAGS" -o "$BUILD/ark-amd64" ./cmd/ark
lipo -create -output "$APP/Contents/Resources/ark-server" "$BUILD/ark-arm64" "$BUILD/ark-amd64"

# The Swift wrapper and Info.plist must support the same macOS versions as
# the Go server. Go 1.26 targets macOS 12 and Go 1.27 targets macOS 13.
APP_MIN_MACOS=$(vtool -show-build "$APP/Contents/Resources/ark-server" |
  awk '$1 == "minos" {print $2; exit}')
[ -n "$APP_MIN_MACOS" ] || { echo "Cannot determine ark-server minimum macOS" >&2; exit 1; }

echo "› Swift wrapper"
if command -v swiftc >/dev/null; then
  # Use the same artwork in the native tab bar and the web interface.
  python3 - "$APP/Contents/Resources" <<'PY'
import sys
import xml.etree.ElementTree as ET

svg = "http://www.w3.org/2000/svg"
ET.register_namespace("", svg)
icons = ET.parse("web/icons.svg")
for name in ("Incognito", "Ark"):
    symbol = icons.find(f"{{{svg}}}symbol[@id='i-{name.lower()}']")
    if symbol is None:
        sys.exit(f"Missing {name} symbol in web/icons.svg")
    icon = ET.Element(f"{{{svg}}}svg", {
        "viewBox": symbol.attrib["viewBox"], "width": "24", "height": "24",
    })
    if name == "Incognito":
        icon.attrib.update({"fill": "none", "stroke": "black", "stroke-width": "1.75",
                            "stroke-linecap": "round", "stroke-linejoin": "round"})
    else:
        icon.set("fill", "white")
    icon.extend(symbol)
    ET.ElementTree(icon).write(f"{sys.argv[1]}/{name}.svg", encoding="utf-8")
PY
  swiftc -O -target arm64-apple-macos${APP_MIN_MACOS} app/macos/main.swift app/macos/tabs.swift -o "$BUILD/Ark-arm64"
  swiftc -O -target x86_64-apple-macos${APP_MIN_MACOS} app/macos/main.swift app/macos/tabs.swift -o "$BUILD/Ark-x86_64"
  # Check the window without showing one: header clicks reach the page, new windows open.
  if [ "$(uname -m)" = arm64 ]; then ARK_UI_SELFTEST=1 "$BUILD/Ark-arm64" || { echo "The app's window self-test failed" >&2; exit 1; }; fi
  lipo -create -output "$APP/Contents/MacOS/Ark" "$BUILD/Ark-arm64" "$BUILD/Ark-x86_64"
else
  # Fallback without Xcode tools: run the server and open the default browser.
  printf '#!/bin/sh\nexec "$(dirname "$0")/../Resources/ark-server" "$@"\n' > "$APP/Contents/MacOS/Ark"
  chmod +x "$APP/Contents/MacOS/Ark"
fi

echo "› Search server, AI and speech runtime (arm64 + amd64)"
scripts/fetch-runtime.sh "$APP/Contents/Resources/runtime"
# pdftext lets the assistant read inside PDF documents (internal/rag).
if command -v swiftc >/dev/null; then
  swiftc -O -target arm64-apple-macos${APP_MIN_MACOS} app/macos/pdftext.swift -o "$APP/Contents/Resources/runtime/darwin-arm64/pdftext"
  swiftc -O -target x86_64-apple-macos${APP_MIN_MACOS} app/macos/pdftext.swift -o "$APP/Contents/Resources/runtime/darwin-amd64/pdftext"
fi
python3 - "$APP/Contents/Resources/runtime" "$APP_MIN_MACOS" <<'PY'
import json, sys
root, app_min = sys.argv[1:]
key = lambda v: [int(x) for x in v.split(".")]
for platform in ("darwin-arm64", "darwin-amd64"):
    m = json.load(open(f"{root}/{platform}/manifest.json"))
    if key(m["kiwixMinMacOS"]) > key(app_min):
        sys.exit(f"{platform}: kiwix-serve needs macOS {m['kiwixMinMacOS']}, but Ark promises {app_min}")
PY
# Sign nested programs first; the app's seal then covers them.
find "$APP/Contents/Resources/runtime" -type f \( -name '*.dylib' -o -name 'kiwix-serve' -o -name 'llama-server' -o -name 'sherpa-onnx-*' -o -name 'pdftext' \) -print0 |
  xargs -0 codesign --force --sign "${SIGN_IDENTITY:--}"
codesign --force --sign "${SIGN_IDENTITY:--}" "$APP/Contents/Resources/ark-server"

echo "› Source and Workshop tools"
scripts/fetch-workshop.sh "$APP/Contents/Resources" "$APP/Contents/Resources/ark-server"
echo "› Places sets (peaks, springs, trailheads and more)"
scripts/fetch-places.sh "$APP/Contents/Resources" "$APP/Contents/Resources/ark-server"
echo "› Ark Puzzles"
python3 scripts/pack-puzzles.py "$APP/Contents/Resources"
echo "› Without-power, construction and pet care articles"
mkdir -p "$APP/Contents/Resources/articles"
for collection in without-power construction pet-care; do
  "$APP/Contents/Resources/ark-server" articles "$collection" "catalog/$collection" "$APP/Contents/Resources/articles/ark_en_$collection.zim"
done

echo "› Dahlia disk explorer (optional)"
source scripts/runtime.lock
DAHLIA_SRC="${DAHLIA_SRC:-$HOME/gbdubs/dahlia-disk}"
if [ "$(uname -m)" = arm64 ] && command -v cargo >/dev/null && git -C "$DAHLIA_SRC" cat-file -e "$DAHLIA_COMMIT^{commit}" 2>/dev/null; then
  DAHLIA_BUILD=$(mktemp -d)
  git clone -q --no-hardlinks "$DAHLIA_SRC" "$DAHLIA_BUILD/src"
  git -C "$DAHLIA_BUILD/src" -c advice.detachedHead=false checkout -q "$DAHLIA_COMMIT"
  bash "$DAHLIA_BUILD/src/scripts/build.sh" >/dev/null
  mkdir -p "$APP/Contents/Resources/tools"
  ditto "$DAHLIA_BUILD/src/build/Dahlia.app" "$APP/Contents/Resources/tools/Dahlia.app"
  printf '\nDahlia disk explorer, commit %s, included by its author.\n' "$DAHLIA_COMMIT" >> "$APP/Contents/Resources/runtime/THIRD-PARTY.txt"
  rm -rf "$DAHLIA_BUILD"
else
  echo "  Skipped: Dahlia source not found at $DAHLIA_SRC (Ark works without it)"
fi

echo "› Icon"
ICONSET="$BUILD/Ark.iconset"
mkdir -p "$ICONSET"
swiftc -O scripts/render-icon.swift -o "$BUILD/render-icon"
for s in 16 32 128 256 512; do
  "$BUILD/render-icon" web/icon.svg "$ICONSET/icon_${s}x${s}.png" "$s" 0.098
  "$BUILD/render-icon" web/icon.svg "$ICONSET/icon_${s}x${s}@2x.png" "$((s*2))" 0.098
done
iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleName</key><string>Ark</string>
  <key>CFBundleDisplayName</key><string>Ark</string>
  <key>CFBundleIdentifier</key><string>software.ark.offline-library</string>
  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleURLName</key><string>software.ark.offline-library.address</string>
    <key>CFBundleTypeRole</key><string>Viewer</string>
    <key>CFBundleURLSchemes</key><array><string>ark</string></array>
  </dict></array>
  <key>CFBundleExecutable</key><string>Ark</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>${VERSION#v}</string>
  <key>CFBundleVersion</key><string>${VERSION#v}</string>
  <key>LSMinimumSystemVersion</key><string>${APP_MIN_MACOS}</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSHumanReadableCopyright</key><string>Ark is free to use, change and share (0BSD). Bundled tools and content keep their own licenses.</string>
  <key>NSMicrophoneUsageDescription</key><string>Ark listens only while you dictate, and turns your speech into text on this Mac. Nothing is sent anywhere.</string>
  <key>NSAppTransportSecurity</key><dict><key>NSAllowsLocalNetworking</key><true/></dict>
</dict></plist>
PLIST

echo "› Ad-hoc signing (Apple Silicon requires a signature)"
codesign --force --deep --sign "${SIGN_IDENTITY:--}" "$APP"

echo "✓ Built $APP ($VERSION)"
du -sh "$APP"
