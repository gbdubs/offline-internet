# Third-party software and content

Ark's own code is under the BSD Zero Clause License in `LICENSE`. You can use,
change, sell and share it with no conditions and no attribution.

That license does not cover the separate programs and content Ark carries. Each
keeps its own license, and you must follow those licenses when you share them.

| Included | License | Source |
|---|---|---|
| kiwix-serve | GPL-3.0 | https://github.com/kiwix/kiwix-tools |
| Kiwix for Android | GPL-3.0 | https://github.com/kiwix/kiwix-android |
| llama.cpp server | MIT | https://github.com/ggml-org/llama.cpp |
| sherpa-onnx speech programs, which include ONNX Runtime (MIT) and espeak-ng (GPL-3.0) | Apache-2.0, with GPL-3.0 for espeak-ng | https://github.com/k2-fsa/sherpa-onnx |
| Pi coding agent | MIT | https://github.com/earendil-works/pi |
| Go toolchain | BSD-3-Clause | https://go.dev |
| Dahlia disk explorer, in builds that include it | Included by its author, with no separate license | https://github.com/gbdubs/dahlia-disk |
| Go libraries in `vendor/` | Each library's `LICENSE` file | See `go.mod` |
| parquet-go, which reads downloaded passage indexes | Apache-2.0 | https://github.com/parquet-go/parquet-go |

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

Downloaded archives, books, maps, AI models and voice and dictation models have their own terms, listed
under **About** in Ark.
