# Offline routing on the Mac

Open **Get Content → Offline map coverage**. Drag outward from a center
point to draw a circle, click for a 15 mi radius, or search for a town, US
ZIP code or coordinates and choose **Add region**. Scroll to zoom at the pointer.
Select **Pan** to move the map. The planner shows approximate highways, rivers, lakes and towns
offline. A street map is a separate download for street detail and search.

- Choose **Polygon** and click at least three corners. Click the first
  corner again or choose **Finish**. Drag a corner to adjust it.
- Drawing selects **My regions** for BRouter walking, cycling and trails.
  Select a region to zoom in. Drag a circle’s center to move it, drag its
  edge to resize it or enter a radius in miles. **Show all** fits the whole plan.
  **Set home** adds a 15 mi home circle and keeps independently added regions.
- In **Walking, cycling & trails**, choose a size for **World** (all available
  tiles), **North America**, **Lower 48** (approximate outlines) or **My regions**.
  Click the selected size again to clear it. Installed files stay on the drive.
  For circles, the menu under **My regions** offers **As drawn** or a shared
  **Large radius** or **Small radius** around every circle.
- **More options** includes per-region layers, a routing budget,
  saved plans and the tools below. Local road and address layers appear
  when packs are available. Exclusions skip entire touching tiles of that
  layer across the plan. Shared tiles count once.
- **Offline maps & places** shares selections with Catalog. Select a size
  for full coverage or use **My regions** for circles and polygons. For
  streets, Ark automatically picks the US, North America or World map using
  approximate borders. The full download appears below the estimated size
  in **My regions**. Leave room for both copies while Ark trims the map.
  Ark removes the temporary download when finished. Elevation fetches only
  overlapping tiles. Estimates marked **≈** use the area covered, counting
  overlaps once and subtracting exclusions. Density and tile edges affect
  the actual size. Storage checks still use full source sizes.
- Choose an area independently for **Street maps** (neighborhood streets and
  buildings) and **Major streets** (highways, connecting roads and towns).
  For example, choose **My regions** for Street maps and **United States**
  for Major streets. Installing both together uses one download when the
  source matches. Maps shows them together and searches both indexes.
  Where a detailed tile is missing, Ark uses the corresponding portion of
  a Major streets tile if available. You can update or remove either
  download independently. Major streets keeps tiles through zoom 11 and
  enlarges them at closer zooms. Fewer road names are searchable and routes from these tiles provide overview guidance only.
  The estimate allows about 80 MB for shared assets plus a tenth of the
  remaining map data. Ark needs the full temporary download for either a
  whole or regional Major streets map. Updates keep the selected detail.
- Choose a size on the **US place lists & boundaries** row to select all
  available sets for the United States or My regions. Choose the same size
  again to clear all, or expand the row to pick individual sets.
  Installed and queued data stay as they are.
  Regional copies keep points inside the area and entire overlapping tiles
  and public land units. Exclusions remove points inside and features fully
  enclosed by the exclusion. Updates use the original regions. To change the
  area, remove the collection in Catalog and add it again.
- **Inspect** shows network modes, dates and installation state at a point.
  **Layers and tile boundaries** lists physical routing files.
  A tile rectangle shows extent. Individual roads, addresses and entrances can be missing.
- **Save plan** stores geometry, layers and budget for this browser profile.
  Get Content also saves radii, coverage choices and map collections. Load a
  trip plan from Maps here to combine it with other downloads.
- **Install or update** queues selected collections in Downloads and verifies
  routing tiles before activating them. **Check for updates** fetches the
  BRouter directory. Check the new sizes before installing. BRouter, street
  maps and terrain require internet. The routing publisher receives requests
  for tile names. No stops or search terms are sent to a routing service.
- In **Maps**, choose the path tool on a street map or add stops to the
  overview. **Trip options** selects the network, avoidances and route.
  Drag a route line to add a stop on that leg. Release to recalculate or
  choose **Undo route drag** to remove the new stop.
  **Cover this trip** proposes a corridor with an editable 6.2 mi buffer.
  Undo restores earlier zones. Installing reruns the draft.
- Search for a name, fuel, drinking water, hospital, groceries, charging or
  camping. **Preview** replans through a candidate. **Insert stop** uses that
  route and keeps later stops. **Back** leaves the original trip in place.
  A detour can change the rest of the route. Check access and opening hours.

## What is available

| Source | Physical unit | Uses and limits |
| --- | --- | --- |
| [BRouter segments4](https://brouter.de/brouter/segments4/) | 5° by 5° | Cycling, walking and trails with estimated bends and elevation. No cars. |
| Local OSM roads | Up to 0.1° by 0.1° | Driving, cycling, walking and trails with recorded access and turn rules, names, signs, exits and lane tags. No elevation. |
| Local OSM places | Up to 0.1° by 0.1° | House numbers, mapped entrances, services and other POIs. Independent of roads. |
| Kiwix map ZIM | Existing catalog archive | Street display, search and approximate planning. Long main-road stretches offer overview only. Straight gaps are planning only. |
| Other map layers | Existing catalog items | Visual detail, terrain, public lands and extra place lists remain in Get Content. |

Road rules stay in their network file. There is no stripped-down main-road
download or per-zoom ZIM download. A large radius can cost several full-detail
BRouter files. The overview displays the route on a locator grid without street
detail. Saving tracks on a personal map still requires the street map interface.

The native Go reader implements MicroCache2, divisor 32, lookup version 11
through minor 3. It checks the header, degree indexes, cell CRCs and decodes
every cell before activation. It reads selected cells for routing. Ark uses
its own profiles and a subset of the upstream lookup table, including bike
exceptions to point turn rules. It does not execute BRouter .brf files or
recover complete conditional rules, via ways, road names or lane advice from RD5.
The December directory snapshot has 1,142 files. Four pilot hashes are pinned
in `internal/routing/segments.txt`. Other versions use HTTPS, size, internal
checksums and format validation. CRCs cannot authenticate a publisher.

The reader and lookup subset are covered by the [BRouter MIT notice](internal/routing/BRouter-LICENSE).
Map data is © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright)
under ODbL. Fetch RD5 from the publisher. No separate permission to mirror all
upstream files or their elevation inputs was established. Keep attribution,
check additional source terms and comply with ODbL notice, database access and
share-alike obligations when distributing derivative databases. See [credits](THIRD_PARTY.md).

## Build a regional pack

This is an optional publisher step. Ark itself needs neither Python nor Java.
There is no hosted road-pack service. Use a trusted, single-time-zone extract
and a fresh output directory. For the pilot, the [Geofabrik Colorado extract](https://download.geofabrik.de/north-america/us/colorado.html)
was `colorado-261214.osm.pbf` (390,817,286 bytes, publisher MD5
`d6107a4e89e0ae630f7ac4ca1cf00cf8`). Dated downloads may expire.
Use the actual extract date when rebuilding from newer data.

```sh
mkdir -p .context/tmp
python3 -m venv .context/tmp/venv
.context/tmp/venv/bin/pip install osmium==4.4.0
.context/tmp/venv/bin/python scripts/routing-pack.py .context/tmp/colorado.pbf \
  .context/tmp/packs 2026-12-14 America/Denver 39.5 -106.2 40.2 -104.8
mkdir -p .context/tmp/trial/ark/routing
ln -s "$PWD/.context/tmp/packs" .context/tmp/trial/ark/routing/inbox
go run ./cmd/ark --root "$PWD/.context/tmp/trial" --port 19482 --no-browser
```

Open http://127.0.0.1:19482/#/maps. For the measured pilot choose Denver,
remove the 310.7 mi zone, and enable all three layers on the 93.2 mi zone.
This selects all 196 local files and the four RD5 tiles. A transferred pack
uses the same `ark/routing/inbox` layout with manifest.json and the .gz files.
The date identifies a compatible snapshot. Build neighboring tiles together.
Each gzip stream holds JSON lines, using OSM IDs and integer coordinates in
ten-millionths of a degree. The incoming way carries restrictions. A neighboring
way endpoint becomes usable only with coverage on both sides.

The server checks selected and pending catalog items, installed items, the
chosen preset and free space. The budget applies to active routing files.
Peak is a conservative sum of active, pending and retained file lengths.
It can overcount resumable partial files. Free space already reflects the
inbox, which is separate from installed files. Allow extra space for local
source copies, filesystem overhead and publisher tools. Network chunks resume,
local copies restart. Verified files are switched together by atomic index
replacement. A failed update leaves the previous index active. **Remove data**
and **Clear unused files** require confirmation. Removing a shared tile affects
every plan using it. Routing files live separately from catalog items and
personal maps, outside the standard catalog copy and repair workflow.

## Routing contract and limits

`GET /api/map/route` accepts `book`, `mode` and semicolon-separated `points`
in latitude,longitude order. Use URL encoding. Optional inputs are
`provider=roads|rd5|zim`, `avoid=rough,motorways,tolls`, `departure` (RFC 3339),
`approach` (up to 32 earlier points in order), and `alternatives=1`.
Send all remaining stops, mode, avoidances and approach together on a replan.
Ark loads roads along the approach and the remaining trip. It routes through
the earlier samples to reconstruct turn history. Returned segments and snap
distances cover only the remaining stops.
Visible closures come from the active personal map view. Add `along=fuel`
to get candidates, with `alternative=1` for the alternate path.
`POST /api/map/coverage` with the Ark header and an empty object lists coverage.
Supply `ids`, `selection`, `preset` and byte `budget` for a quote, then
`action=install` for the same selection. Other actions are refresh, remove
and clear. The latter two need `confirm=true`.

The legacy aggregate fields remain available. Each entry in `segments` covers
one pair of stops. A maneuver index points to the vertex starting the outgoing
edge, including index zero after a stop. Arrival belongs to navigation.
Guidance is turns, shape, overview or none. Warnings and provenance are separate.
The continuous solver uses a directed graph, incoming edges and via-way history.
It tries a single road-pack date, then a single compatible RD5 version for
supported modes. A failed snapshot can give way to another complete one.
With a compatible street map, Best available reserves the last five seconds
of the 15 second budget for a ZIM estimate if coverage is missing or detail
limits intervene. After a failed access or connectivity check, a map estimate
is for planning only (guidance none on every leg) and requires no marked
closures. Explicit providers stay fixed. Bicycles, avoidances and approach
history never fall back to drawing data.

- The old ZIM engine infers crossings from drawing lines. No inferred crossing
  or gap is advertised as turn guidance. Base map search and existing place
  lists still work. Explicit searches also scan local shards for names,
  recorded addresses and intersections with a shared node.
- Search is regional, with a 3–10 km margin, 600,000 graph nodes, 1.2 million
  search states and a 15 second request context. Large detours and dense or
  cross-time-zone trips may fail. World wraps and polar geometry are limited.
  The current detour search projects onto the path, shortlists up to 12 places
  within 2 km and recomputes the trip. Only successful network routes with a
  snap within 25 m get added minutes. Distances to other places are straight
  offsets. Overlap penalties yield at most one alternative, below 85% shared
  distance and twice the estimated duration.
- Planned pins can snap up to 600 m away. GPS approach matching keeps its
  45 m driving and 80 m walking or cycling limits. When the closest road is
  disconnected, an off-road pin can move up to 150 m farther within the
  same 600 m limit. Both engines return `snapMeters` in stop order. The
  original pins are preserved. Beyond 15 m, dotted lines and directions
  identify the remaining distance, excluded from route totals.
  Building matches prefer a
  mapped public entrance, then flag a perimeter point as approximate. Neither
  curb side nor the final connection across a median, fence or private lot
  is guaranteed. Access defaults are conservative in some cases and may miss
  local law in others. A simple weekly or overnight window uses local departure
  time, without arrival-time prediction. Unrecognized conditional expressions
  on handled tags exclude the movement. Complex relations, very long via chains,
  lane connectivity, vehicle dimensions and temporary restrictions are incomplete.
  Surface and slope estimates depend on tags and available elevations. There is
  no live traffic or opening-status feed. On a street map, **Navigate** uses the
  selected route for GPS guidance and optional spoken cues. Off-route replans
  keep the provider and remaining stops. Road packs and RD5 also receive up to
  eight recent GPS samples locally to reconstruct the approach.

## Colorado replay, 15 December 2026

| Data | Bytes |
| --- | ---: |
| W105_N35.rd5 | 22,018,899 |
| W105_N40.rd5 | 13,703,026 |
| W110_N35.rd5 | 36,997,446 |
| W110_N40.rd5 | 20,802,476 |
| **Four RD5 files** | **93,521,847** |
| OSM roads and rules | 49,344,629 |
| OSM addresses and places | 8,899,192 |
| **Combined active routing files** | **151,765,668** |

The footprints differ. The four 5° files include neighboring states. The local
packs cover the smaller bounding box above. The total is below 500,000,000 bytes
and the test library's 1,592,645,021 bytes of Pocket headroom. No preset changed.
The general Denver suggestion with the 500 km ring is larger at about 254 MB.
A 50 MB budget and **Suggest a smaller plan around home** yielded 42 MB with
uncovered eastern areas marked.

| Trip | Ark mode | Ark km / min | First / repeat ms | Ark decisions | Valhalla km / min |
| --- | --- | ---: | ---: | ---: | ---: |
| Denver | Car | 2.648 / 3 | 498 / 502 | 8 | 2.975 / 4.7 |
| Denver | RD5 bike | 2.213 / 10 | 200 / 199 | — | 2.881 / 10.3 |
| Boulder | Car | 3.297 / 4 | 186 / 179 | 7 | 3.280 / 3.8 |
| Boulder | RD5 bike | 2.602 / 12 | 72 / 71 | — | 2.839 / 10.0 |
| I-70 | Car | 20.894 / 14 | 159 / 158 | 11 | 20.894 / 14.0 |
| I-70 | RD5 bike | 21.339 / 105 | 25 / 25 | — | 21.297 / 72.4 |
| Denver–Boulder | Car | 43.508 / 30 | 3435 / 3447 | 13 | 43.501 / 29.6 |
| Denver–Boulder | RD5 bike | 45.609 / 191 | 1399 / 1388 | — | 47.568 / 164.2 |

These are single first and repeat calls including alternative search, with
a fresh graph each time. The filesystem cache was warm after verification.
The macOS test process peaked at 658,178,048 bytes resident and 635,683,968
bytes memory footprint. All eight returned one distinct alternative.
Valhalla returned one except on I-70. The mountain cycling estimate differs by
about 33 minutes. Ark adds five seconds per uphill meter and recorded 406 m
of climbing. Denver distances also differ materially. Treat both engines as
comparators, with no ground-truth claim about legality or timing.

The Denver bike search decoded 638 applicable RD5 point rules in its search area.
The replay also found 1200 Bannock Street and the shared road node at 15th
Street and Wynkoop Street. In Chrome with external requests blocked, selecting
the Denver car alternative and previewing a 7-Eleven fuel stop changed the
trip from 1.7 miles and 3 minutes to 2.4 miles and 5 minutes. After insertion,
**Cover this trip** opened a single 10 km buffer. The browser exercise used
the overview. It did not exercise a live USB receiver or a full Kiwix viewer.

Run `sh scripts/check.sh` for the ordinary suite. Synthetic tests in
`internal/routing/routing_test.go` exercise a prohibited car turn with a bike
exception, an only-turn through a via way, bridge separation, disconnected
islands, a closed road, a divided-road fuel detour with a later stop, timeouts,
cancellation, corruption, overlap and space limits. The ZIM-only tests in
`internal/findex/maproute_test.go` use synthetic vector tiles.

For the real replay put the four named files from segments4 in `.context/tmp`
and build the packs as above. Compare SHA-256 with the four entries in
`internal/routing/segments.txt` first. The upstream URLs change in place.
The [pilot test](internal/routing/pilot_test.go) specifies exact endpoints and
exercises mixed, missing, incompatible, BRouter-only and full installations.

```sh
go test -c -o .context/tmp/routing.test ./internal/routing
ARK_ROUTING_PILOT="$PWD/.context/tmp" /usr/bin/time -l .context/tmp/routing.test -test.v -test.run TestPilot
```

For the [Valhalla comparison](https://valhalla.github.io/valhalla/api/route/api-reference/),
install pyvalhalla 3.9.3 in the publisher environment and build the full state.
Use each endpoint pair from the pilot as `a` and `b`.

```sh
.context/tmp/venv/bin/pip install pyvalhalla==3.9.3
mkdir -p .context/tmp/valhalla
cd .context/tmp/valhalla
export PATH="$PWD/../venv/bin:$PATH"
valhalla_build_config --mjolnir-tile-dir "$PWD/tiles" --mjolnir-concurrency 4 > config.json
valhalla_build_tiles -c config.json ../colorado.pbf
```

```python
import valhalla
actor = valhalla.Actor("config.json")
def compare(a, b):
    for mode in ("auto", "bicycle"):
        result = actor.route(dict(locations=[dict(lat=y, lon=x) for y, x in (a, b)],
                                  costing=mode, units="kilometers", alternates=1))
        print(mode, result["trip"]["summary"], len(result.get("alternates", [])))

compare((39.7384658, -104.9902907), (39.7527, -105.0009))
compare((40.015, -105.2705), (39.998, -105.262))
compare((39.7429, -105.5136), (39.706, -105.6975))
compare((39.7527, -105.0009), (40.015, -105.2705))
```
