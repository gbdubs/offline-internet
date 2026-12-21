#!/bin/bash
# Distills public map data into places sets and copies them into the app.
#   scripts/fetch-places.sh RESOURCES_DIR ARK_BINARY
# Reuse finished places and lands for a month before refreshing raw sources.
set -euo pipefail
cd "$(dirname "$0")/.."
RES="${1:?usage: fetch-places.sh RESOURCES_DIR ARK_BINARY}"; ARK="${2:?usage: fetch-places.sh RESOURCES_DIR ARK_BINARY}"
# Prefer the existing shared cache. An explicit override (even empty) wins.
if [ -z "${ARK_BUILD_CACHE+x}" ] && [ -d /Volumes/euclid/ark-build-cache ]; then
  ARK_BUILD_CACHE=/Volumes/euclid/ark-build-cache
fi
source scripts/build-cache.sh
OUT=$CACHE_ROOT/places
mkdir -p "$OUT" "$RES/places"
# Ship a complete drinking-water snapshot on a first build without internet.
if [ ! -f "$OUT/places-drinking-water.places" ]; then
  cp catalog/places/places-drinking-water.places "$OUT/"
fi
"$ARK" build-places "$CACHE_ROOT" "$RES/places"
# A damaged cache entry must not displace the checked-in snapshot.
if [ ! -f "$RES/places/places-drinking-water.places" ]; then
  cp catalog/places/places-drinking-water.places "$RES/places/"
fi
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
