#!/bin/bash
# Packs Ark's source and the pinned Workshop tools into Ark.app:
#   Resources/workshop/ark-source.tar.zst     this repository, with its Go libraries
#   Resources/workshop/go-darwin-arm64.tar.zst
#   Resources/workshop/pi-darwin-arm64.tar.zst
set -euo pipefail
cd "$(dirname "$0")/.."
RES="${1:?usage: fetch-workshop.sh RESOURCES_DIR ARK_BINARY}"; ARK="${2:?usage: fetch-workshop.sh RESOURCES_DIR ARK_BINARY}"
source scripts/runtime.lock; source scripts/build-cache.sh
CACHE=$CACHE_ROOT/runtime; OUT="$RES/workshop"; mkdir -p "$CACHE" "$OUT"
WORK=$(mktemp -d); trap 'rm -rf "$WORK"' EXIT
fetch() {
  local url=$1 sha=$2 file="$CACHE/$(basename "$1")"
  if [ ! -f "$file" ] || [ "$(shasum -a 256 "$file" | cut -d' ' -f1)" != "$sha" ]; then curl -fsSL --retry 3 -o "$file.$$.tmp" "$url"; mv "$file.$$.tmp" "$file"; fi
  [ "$(shasum -a 256 "$file" | cut -d' ' -f1)" = "$sha" ] || { echo "Checksum mismatch for $file" >&2; rm -f "$file"; exit 1; }
  echo "$file"
}

mkdir "$WORK/source"
{ git ls-files -co --exclude-standard 2>/dev/null || true; } | while IFS= read -r f; do
  if [ -f "$f" ]; then mkdir -p "$WORK/source/$(dirname "$f")"; cp -p "$f" "$WORK/source/$f"; fi
done
(cd "$WORK/source" && go mod vendor)
"$ARK" pack "$WORK/source" "$OUT/ark-source.tar.zst"

mkdir "$WORK/go"
tar -xzf "$(fetch "https://go.dev/dl/go$GO_VERSION.darwin-arm64.tar.gz" "$GO_ARM64_SHA256")" -C "$WORK/go"
G="$WORK/go/go"
rm -rf "$G"/{api,doc,misc,test,src/cmd,lib/wasm} "$G"/*.md
find "$G/src" -name '*_test.go' -delete; find "$G/src" -type d -name testdata -prune -exec rm -rf {} +
"$ARK" pack "$WORK/go" "$OUT/go-darwin-arm64.tar.zst"

mkdir "$WORK/pi"
tar -xzf "$(fetch "https://github.com/earendil-works/pi/releases/download/v$PI_VERSION/pi-darwin-arm64.tar.gz" "$PI_ARM64_SHA256")" -C "$WORK/pi"
"$ARK" pack "$WORK/pi" "$OUT/pi-darwin-arm64.tar.zst"

cp LICENSE THIRD_PARTY.md "$RES/"
cat >> "$RES/runtime/THIRD-PARTY.txt" <<TXT

Workshop tools, unpacked only when used:
Pi coding agent $PI_VERSION, MIT: https://github.com/earendil-works/pi
Go $GO_VERSION, BSD-3-Clause: https://go.dev
TXT
