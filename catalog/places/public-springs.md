# Public springs

This starter collection maps 22 documented spring sites in Colorado, Utah,
Pennsylvania and New York. It includes public outlets and one former public
outlet, Matrimony Spring. Access, flow and water quality can change. Check local
signs and advisories before collecting water.

| Sites | Evidence for access and location |
| --- | --- |
| Ward Spring, Colorado | [Named spring listing](https://trywater.club/listing/ward-spring-ward-co) and [the mapped roadside outlet on Utica Street](https://www.openstreetmap.org/node/1773954140). Ark uses the outlet position. |
| Matrimony Spring, Utah | [Moab Sun News history](https://moabsunnews.com/2022/10/06/moab-history-the-magic-of-matrimony-springs/), [report on the closed outlet](https://www.moabtimes.com/articles/sealed-pipe-at-matrimony-spring-has-been-repeatedly-cut-county-council-learns/) and [mapped location](https://www.openstreetmap.org/node/694810034). |
| Manitou Springs, Colorado | [Visit Colorado Springs walking tour](https://www.visitcos.com/areas/manitou-springs/manitou-mineral-springs/), with mapped positions for [Cheyenne](https://www.openstreetmap.org/node/336182147), [Iron](https://www.openstreetmap.org/node/336180113), [Navajo](https://www.openstreetmap.org/node/336182678), [Seven Minute](https://www.openstreetmap.org/node/336183657), [Shoshone](https://www.openstreetmap.org/node/336181712), [Stratton](https://www.openstreetmap.org/node/346439253), [Twin](https://www.openstreetmap.org/node/336180447) and [Wheeler](https://www.openstreetmap.org/node/336185361). |
| Saratoga Spa State Park, New York | [New York State Parks mineral springs map](https://parks.ny.gov/sites/default/files/SaratogaSpaSpaParkMineralSpringsBrochure.pdf), with mapped positions for [Hayes](https://www.openstreetmap.org/node/6712483848), [Island Spouter](https://www.openstreetmap.org/node/1963985100), [Karista](https://www.openstreetmap.org/node/7814242578), [Orenda](https://www.openstreetmap.org/node/1963985101), [Polaris](https://www.openstreetmap.org/node/6712483847), [the two](https://www.openstreetmap.org/node/1113627996) [State Seal outlets](https://www.openstreetmap.org/node/6712483846) and [Tallulah](https://www.openstreetmap.org/node/10766465859). |
| Beck Springs, Blue Hole, Ore Mines Drill and Summit, Pennsylvania | [Mountain Watershed Association sampling site descriptions and coordinates](https://mtwatershed.com/roadside-springs-sampling/). |

© OpenStreetMap contributors. Ark distributes the compiled database
`places-public-springs.places` under the
[Open Database License 1.0](https://opendatacommons.org/licenses/odbl/1-0/).
See [OpenStreetMap copyright and attribution](https://www.openstreetmap.org/copyright).
The app carries the machine-readable database in Resources/places.

The source records are maintained in `internal/places/publicsprings.go`.
The standard app build packages the set. To rebuild only this set offline, use
`ark places .cache/places .cache/places-raw places-public-springs`.
