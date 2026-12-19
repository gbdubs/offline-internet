#!/bin/bash
# Distills public map data into places sets and copies them into the app.
#   scripts/fetch-places.sh RESOURCES_DIR ARK_BINARY
# Downloads are cached in .cache/places-raw for a month (or under
# $ARK_BUILD_CACHE, see scripts/build-cache.sh). If a source can't be reached,
# the last good set is kept, so builds still work offline.
set -uo pipefail
cd "$(dirname "$0")/.."
RES="${1:?usage: fetch-places.sh RESOURCES_DIR ARK_BINARY}"; ARK="${2:?usage: fetch-places.sh RESOURCES_DIR ARK_BINARY}"
source scripts/build-cache.sh
OUT=$CACHE_ROOT/places
mkdir -p "$OUT" "$CACHE_ROOT/places-raw" "$RES/places"
# Ship a complete drinking-water snapshot on a first build without internet.
if [ ! -f "$OUT/places-drinking-water.places" ]; then
  cp catalog/places/places-drinking-water.places "$OUT/"
fi
"$ARK" places "$OUT" "$CACHE_ROOT/places-raw" || echo "  Some places sets couldn't be refreshed; using the last good copies." >&2
# Public land outlines: the downloads are large, so they are kept in their own cache.
mkdir -p "$CACHE_ROOT/lands-raw"
"$ARK" lands "$OUT/places-lands.lands" "$CACHE_ROOT/lands-raw" || echo "  Public land outlines couldn't be refreshed; using the last good copy." >&2
shopt -s nullglob
sets=("$OUT"/*.places "$OUT"/*.lands)
if [ ${#sets[@]} -eq 0 ]; then
  echo "  No places sets available (Ark works without them)" >&2
  exit 0
fi
cp "${sets[@]}" "$RES/places/"
cp catalog/places/{drinking-water,public-springs}.md "$RES/places/"
cat >> "$RES/runtime/THIRD-PARTY.txt" <<TXT

Places sets: USGS Geographic Names Information System, USDA Forest Service, Bureau of
Land Management and Recreation.gov (public domain); OpenStreetMap (ODbL, © OpenStreetMap
contributors); OpenBeta (CC0); All the Places (CC0, https://alltheplaces.xyz); HRSA health
center sites and USDA SNAP retailers (public domain).
US drinking-water locations: © OpenStreetMap contributors, ODbL 1.0.
https://www.openstreetmap.org/copyright
The ODbL database is available in Resources/places/places-drinking-water.places.
Public springs: includes data © OpenStreetMap contributors, ODbL 1.0.
See Resources/places/public-springs.md for attribution and sources. The ODbL
database is available in Resources/places/places-public-springs.places.
Public land outlines: USGS Protected Areas Database of the United States (PAD-US 4.1) and
the National Wilderness Preservation System boundaries from Wilderness Connect (public domain).
TXT
