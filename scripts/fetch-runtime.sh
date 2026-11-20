#!/bin/bash
# Downloads the pinned helper programs and assembles them for Ark.app:
#   <output>/<platform>/kiwix-serve
#   <output>/<platform>/llama/llama-server + only the libraries it loads
#   <output>/<platform>/speech/sherpa-onnx-offline(-tts), for dictation and reading aloud
#   <output>/<platform>/manifest.json
# Archives are cached in .cache/runtime and verified against scripts/runtime.lock.
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:?usage: fetch-runtime.sh OUTPUT_DIR}"
source scripts/runtime.lock

CACHE=.cache/runtime
mkdir -p "$CACHE"
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

fetch() { # url sha256 -> prints the cached path
  local url=$1 sha=$2 file="$CACHE/$(basename "$1")"
  if [ ! -f "$file" ] || [ "$(shasum -a 256 "$file" | cut -d' ' -f1)" != "$sha" ]; then
    curl -fsSL --retry 3 -o "$file.tmp" "$url"
    mv "$file.tmp" "$file"
  fi
  local got
  got=$(shasum -a 256 "$file" | cut -d' ' -f1)
  [ "$got" = "$sha" ] || { echo "Checksum mismatch for $file" >&2; rm -f "$file"; exit 1; }
  echo "$file"
}

min_macos() { vtool -show-build "$1" | awk '/minos/ {print $2; exit}'; }

assemble() { # platform kiwix-arch kiwix-sha llama-arch llama-sha sherpa-arch sherpa-sha
  local platform=$1 dest="$OUT/$1" src="$WORK/$1"
  mkdir -p "$dest/llama" "$dest/speech" "$src/kiwix" "$src/llama"

  tar -xzf "$(fetch "https://download.kiwix.org/release/kiwix-tools/kiwix-tools_macos-$2-$KIWIX_VERSION.tar.gz" "$3")" -C "$src/kiwix" --strip-components=1
  cp "$src/kiwix/kiwix-serve" "$dest/kiwix-serve"

  tar -xzf "$(fetch "https://github.com/ggml-org/llama.cpp/releases/download/$LLAMA_BUILD/llama-$LLAMA_BUILD-bin-macos-$4.tar.gz" "$5")" -C "$src/llama" --strip-components=1
  cp "$src/llama/llama-server" "$dest/llama/"
  cp "$src/llama/LICENSE" "$dest/llama/LICENSE"

  # Copy only the libraries llama-server actually loads, following symlinks
  # (exFAT can't store them).
  local queue=("$dest/llama/llama-server") file lib
  while [ ${#queue[@]} -gt 0 ]; do
    file=${queue[0]}
    queue=("${queue[@]:1}")
    while read -r lib; do
      [ -e "$dest/llama/$lib" ] && continue
      cp -L "$src/llama/$lib" "$dest/llama/$lib"
      chmod 755 "$dest/llama/$lib"
      queue+=("$dest/llama/$lib")
    done < <(otool -L "$file" | awk 'NR>1 && $1 ~ /^@rpath\// {sub("@rpath/","",$1); print $1}')
  done

  # sherpa-onnx's static build: two self-contained programs, no libraries.
  local sherpa="sherpa-onnx-v$SHERPA_VERSION-osx-$6-static"
  tar -xjf "$(fetch "https://github.com/k2-fsa/sherpa-onnx/releases/download/v$SHERPA_VERSION/$sherpa.tar.bz2" "$7")" \
    -C "$dest/speech" --strip-components=2 "$sherpa/bin/sherpa-onnx-offline" "$sherpa/bin/sherpa-onnx-offline-tts"

  cat > "$dest/manifest.json" <<JSON
{"kiwix":"$KIWIX_VERSION","llama":"$LLAMA_BUILD","speech":"$SHERPA_VERSION","kiwixMinMacOS":"$(min_macos "$dest/kiwix-serve")","llamaMinMacOS":"$(min_macos "$dest/llama/llama-server")","speechMinMacOS":"$(min_macos "$dest/speech/sherpa-onnx-offline")"}
JSON
}

rm -rf "$OUT"
mkdir -p "$OUT"
assemble darwin-arm64 arm64  "$KIWIX_ARM64_SHA256" arm64 "$LLAMA_ARM64_SHA256" arm64 "$SHERPA_ARM64_SHA256"
assemble darwin-amd64 x86_64 "$KIWIX_AMD64_SHA256" x64   "$LLAMA_AMD64_SHA256" x64   "$SHERPA_AMD64_SHA256"

mkdir -p "$(dirname "$OUT")/android"
cp "$(fetch "https://download.kiwix.org/release/kiwix-android/kiwix-$KIWIX_ANDROID_VERSION.apk" "$KIWIX_ANDROID_SHA256")" "$(dirname "$OUT")/android/Kiwix-Android.apk"
curl -fsSL --retry 3 -o "$OUT/KIWIX-LICENSE.txt" "https://raw.githubusercontent.com/kiwix/kiwix-tools/$KIWIX_VERSION/COPYING"
curl -fsSL --retry 3 -o "$OUT/SHERPA-ONNX-LICENSE.txt" "https://raw.githubusercontent.com/k2-fsa/sherpa-onnx/v$SHERPA_VERSION/LICENSE"
cat > "$OUT/THIRD-PARTY.txt" <<TXT
Ark includes these unmodified programs, which run as separate processes.

kiwix-serve $KIWIX_VERSION (kiwix-tools), GPL-3.0: see KIWIX-LICENSE.txt
  Binaries: https://download.kiwix.org/release/kiwix-tools/
  Source:   https://github.com/kiwix/kiwix-tools/tree/$KIWIX_VERSION

Kiwix for Android $KIWIX_ANDROID_VERSION, GPL-3.0
  Source:   https://github.com/kiwix/kiwix-android/tree/$KIWIX_ANDROID_VERSION

llama-server, llama.cpp build $LLAMA_BUILD, MIT: see <platform>/llama/LICENSE
  Binaries and source: https://github.com/ggml-org/llama.cpp/releases/tag/$LLAMA_BUILD

sherpa-onnx-offline and sherpa-onnx-offline-tts, sherpa-onnx $SHERPA_VERSION, Apache-2.0: see SHERPA-ONNX-LICENSE.txt
  (includes ONNX Runtime, MIT, and espeak-ng, GPL-3.0)
  Binaries and source: https://github.com/k2-fsa/sherpa-onnx/releases/tag/v$SHERPA_VERSION
TXT
