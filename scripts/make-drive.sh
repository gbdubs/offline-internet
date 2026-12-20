#!/bin/bash
# Prepares a drive (or folder) as an Ark library:
#   scripts/make-drive.sh /Volumes/MYDRIVE              # app only; choose content in the UI
#   scripts/make-drive.sh /Volumes/MYDRIVE pocket       # app + download a preset (pocket|standard|complete)
set -euo pipefail
cd "$(dirname "$0")/.."
DEST="${1:?usage: make-drive.sh DEST [preset [ram-gb]]}"
PRESET="${2:-}"

[ -d dist/Ark.app ] || scripts/build-app.sh
[ -d "$DEST" ] || { echo "No such folder: $DEST"; exit 1; }

echo "› Copying Ark.app to $DEST"
rm -rf "$DEST/Ark.app"
cp -R dist/Ark.app "$DEST/"
go run ./cmd/ark version >/dev/null
cat > "$DEST/Start Here.txt" < <(sed -n '/^const StartHere = `/,/^`$/p' internal/clone/clone.go | sed '1d;$d')

if [ -n "$PRESET" ]; then
  echo "› Downloading the '$PRESET' preset (resumable; re-run this command if interrupted)"
  set -- --root "$DEST" --preset "$PRESET" ${3:+--ram-gb "$3"}
  "$DEST/Ark.app/Contents/Resources/ark-server" install "$@"
fi
echo "✓ Done. Double-click $DEST/Ark.app to open it."
