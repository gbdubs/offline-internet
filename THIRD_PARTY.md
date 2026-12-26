# Third-party software and content

Ark's own code is under the BSD Zero Clause License in `LICENSE`. You can use,
change, sell and share it with no conditions and no attribution.

That license does not cover the separate programs and content Ark carries. Each
keeps its own license, and you must follow those licenses when you share them.

| Included | License | Source |
|---|---|---|
| kiwix-serve | GPL-3.0 | https://github.com/kiwix/kiwix-tools |
| llama.cpp server | MIT | https://github.com/ggml-org/llama.cpp |
| sherpa-onnx speech programs, which include ONNX Runtime (MIT) and espeak-ng (GPL-3.0) | Apache-2.0, with GPL-3.0 for espeak-ng | https://github.com/k2-fsa/sherpa-onnx |
| Pi coding agent | MIT | https://github.com/earendil-works/pi |
| Go toolchain | BSD-3-Clause | https://go.dev |
| Dahlia disk explorer, in builds that include it | Included by its author, with no separate license | https://github.com/gbdubs/dahlia-disk |
| Go libraries in `vendor/` | Each library's `LICENSE` file | See `go.mod` |
| parquet-go, which reads downloaded passage indexes | Apache-2.0 | https://github.com/parquet-go/parquet-go |
| Newsreader font used on Home | [SIL OFL 1.1](web/home/newsreader-OFL.txt) | https://github.com/productiontype/Newsreader |

Places sets come from the USGS Geographic Names Information System, the USDA Forest
Service, the Bureau of Land Management and Recreation.gov (public domain), OpenStreetMap
(ODbL, © OpenStreetMap contributors), OpenBeta (CC0) and All the Places (CC0,
https://alltheplaces.xyz).

Health center sites come from HRSA (public domain), and grocery stores from the USDA SNAP
Retailer Locator (public domain).

Public land outlines come from the USGS Protected Areas Database of the United States (PAD-US
4.1) and the National Wilderness Preservation System boundaries published by Wilderness
Connect (public domain).

NOAA Weather Radio station and SAME code data is from the National Weather Service
(public domain). See [the directory's sources and refresh instructions](internal/weatherradio/README.md).

Elevation is downloaded, when that source is added, from the Terrain Tiles on AWS Open Data
(https://registry.opendata.aws/terrain-tiles/), which combine the USGS 3D Elevation Program and
National Elevation Dataset (public domain), NASA SRTM (public domain) and other open elevation
data credited at https://github.com/tilezen/joerd/blob/master/docs/attribution.md.

Dictation samples in `web/samples/` are recordings from LibriSpeech (CC BY 4.0, V. Panayotov
et al.), read by LibriVox volunteers from public-domain books. The voice samples there were
made by Ark with the voice models listed in its catalog.

The without-power articles in `catalog/without-power/` were written for Ark, with AI help,
from the public sources each one lists, and are released under the same license as Ark.

The plans, text and diagrams in `catalog/construction/` are original work for Ark,
drafted with AI assistance and released under Ark’s 0BSD license. The source links
in each article credit technical and safety references. No third-party illustrations,
plans or source documents are bundled with this collection.

The guides in `catalog/pet-care/` are original Ark text drafted with AI assistance
and released under Ark’s 0BSD license. Each guide links to its references.
The collection does not include copies of the source documents.

Downloaded archives, books, maps, AI models and voice and dictation models have their own terms, listed
under **About** in Ark.

The [BRouter](https://github.com/abrensch/brouter) segments4 reader and lookup subset
in `internal/routing` adapt BRouter code and data under the
[MIT license](internal/routing/BRouter-LICENSE), © 2019 BRouter contributors.
The directory snapshot comes from https://brouter.de/brouter/segments4/.
Ark downloads selected segments directly from the publisher.

Routing networks and address packs use © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright),
under the [Open Database License](https://opendatacommons.org/licenses/odbl/1-0/).
The pilot uses [Geofabrik](https://download.geofabrik.de/) extracts. See [ROUTING.md](ROUTING.md)
before distributing derivative databases.

The overview in `web/atlas.json` uses simplified [Natural Earth](https://www.naturalearthdata.com/)
land and administrative lines (1:110m) and populated places (1:50m), public domain.
The region picker adds public-domain Natural Earth roads and populated places
(1:10m), rivers and lakes (1:50m) in `web/atlas-detail.json`. Lines are simplified
to 0.012 degrees and stored as SVG paths in thousandths of a degree. US town
labels use the approximate ZIP centers below.

The offline ZIP and town lookup in `web/us-zips.json` uses the
[GeoNames US postal code file](https://download.geonames.org/export/zip/US.zip)
from [GeoNames](https://www.geonames.org/), licensed under
[CC BY 4.0](https://creativecommons.org/licenses/by/4.0/). Rows for US states
and DC retain the ZIP, town, state abbreviation and approximate coordinates,
sorted by ZIP. Military mail and Marshall Islands entries are omitted.
