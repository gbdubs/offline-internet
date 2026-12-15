# US drinking water

The checked-in December 2026 snapshot contains 34,613 points in 188,800 bytes. OpenStreetMap
snapshots were taken on 2026-12-15 from 15:07 to 15:15 UTC via the
[VK Overpass instance](https://maps.mail.ru/osm/tools/overpass/api/interpreter).
The regional queries cover the 50 states and DC. Coverage depends on local
mapping. The site data and coverage dates describe the map, and current
access, water quality and availability can change.

© OpenStreetMap contributors. The derived database
`places-drinking-water.places` is distributed under the
[Open Database License 1.0](https://opendatacommons.org/licenses/odbl/1-0/).
Keep the attribution and license notice when redistributing the database.
When publicly using a derivative database or a work produced from it, offer
recipients the derivative database or the changes required to reproduce it
under the ODbL. The file alongside this notice is the machine-readable
database. See [OpenStreetMap copyright and attribution](https://www.openstreetmap.org/copyright).

The source queries include nodes, ways and relations with
[`amenity=drinking_water`](https://wiki.openstreetmap.org/wiki/Tag:amenity%3Ddrinking_water)
or `drinking_water=yes`. Ways and relations use their reported centers.
The build excludes explicitly nonpotable and restricted points, and keeps
unknown access separate. Each detailed point carries its OSM snapshot date.

Build or refresh this set from the repository root with a built Ark binary.

```sh
ark places .cache/places .cache/places-raw places-drinking-water
ARK_REFRESH_DRINKING_WATER=1 ark places .cache/places .cache/places-raw places-drinking-water
```

The first command reuses validated regional responses for up to 30 days.
The second requests fresh responses while retaining previous counts for
comparison. Inspect the reported regions if a refresh fails. Ark keeps the
previous file if a region fails, a response is incomplete, or raw or
filtered counts change substantially. A build from a fresh checkout starts
with the bundled snapshot in this directory.

| Region | Raw OSM objects |
| --- | ---: |
| Southwest | 4,725 |
| Pacific Northwest | 6,938 |
| South Central | 2,926 |
| North Central | 5,505 |
| Southeast | 4,196 |
| Midwest and Mid-Atlantic | 5,014 |
| Main Alaska extract | 123 |
| Hawaii | 171 |
| Northern Rockies | 2,073 |
| Southern New England and Atlantic coast | 3,502 |
| Northern Great Lakes | 281 |
| Northern New England | 365 |
| Aleutians on the eastern-longitude side of the antimeridian | 0 |

SHA-256 of the checked-in snapshot is
`9c43769b0a7ca658c19ce9ab36e29566b94ee1af019a1fe887c9ac3bfe634f92`.
