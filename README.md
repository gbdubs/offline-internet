# Ark — an offline internet on a drive

Ark puts the most useful parts of the internet on a USB stick or SSD so you can
still look things up, find your way, treat an injury or fix a generator when
the network is down. Plug the drive into a Mac and double-click **Ark.app**; no
installation, no internet.

- **Search** across Wikipedia, medical references, survival guides, repair
  manuals, Project Gutenberg books, classic poetry and novels, textbooks and Stack Exchange, all offline.
- **Listen** to public-domain music: early popular songs, jazz and blues, and classical favourites.
- **Ask** questions about your library. An AI model on the Mac reads relevant
  articles and answers with citations. You can also ask about an attached photo.
- **Maps**: street-level OpenStreetMap maps with place search.
- **Choose content** by mixing and matching sources or starting from a preset
  sized for the drive. Ark shows what fits.
- **Copy to another drive**: plug in a second drive and Ark copies itself and
  whatever subset fits, so you can make a 64 GB copy for a friend from your
  1 TB library.
- **Saved**: browser-style history, bookmarks that remember your place, and past
  Ask conversations, kept on your Ark and never included in copies for others.

On the Mac, choose **More → Offline mode** to stop internet transfers and
block update checks and outside links even when connected. The setting stays
with this library. Some archives omit images, videos or linked pages. See
[the offline audit](OFFLINE.md) for examples, scope and how to check a drive.

## Presets

The command-line presets have these estimated sizes after trimming maps, before search indexes.

| Preset | Fits | Size | Highlights |
|---|---|---|---|
| **Pocket** | 64 GB USB stick | ~52–56 GB | Wikipedia top 1M articles (text), major roads in North America, WikiMed + MedlinePlus + field medicine, survival & water guides, homesteading manuals, repair Q&A, energy & canning manuals, OpenStax, Gemma 4 (12B or 26B MoE) and Passage finder |
| **Standard** | 256 GB | ~199 GB | Major roads in North America, all of Wikipedia (text), Wiktionary, Wikivoyage, full medical shelf, iFixit, Gutenberg science/technology/agriculture/military/literature shelves, LibreTexts, OpenStax, Q&A, two models for Ask |
| **Complete** | 1 TB | ~863 GB | Wikipedia with images, major roads in North America, the complete English Gutenberg library (~75k books), Survivor Library, Stack Overflow, all textbooks, CrashCourse videos, four models for Ask |

Everything in a preset can be added or removed individually, and the **full
Kiwix library** (3,600+ archives in many languages) is searchable from the app.
Sizes change as sources update. The command-line installer trims the map first to free temporary space.

Pocket uses Gemma 4 12B on Macs with 16–24 GB of RAM. Above 24 GB it
uses Gemma 4 26B MoE when the preset budget allows. With the current catalog,
the larger model leaves out iFixit, Ready.gov, Low-tech Magazine and Appropedia.
When preparing a drive for another Mac, pass its memory to `ark presets` and
`ark install` with `--ram-gb 16`, for example. Both default to the host Mac’s RAM.

On first opening **Get Content** with an empty library, choose a **Color**
for your profile, buttons, links and highlights. Pick a swatch or choose
**Custom**. You can change the color later in **More → Profiles**.

In **Storage**, choose where to store your downloads.
Use the current Ark or set up a copy on a removable drive such
as an external SSD, then open that copy to download directly to the drive.

In **Preset**, adjust the storage target to preview Ark’s suggested collections.
Choose **Use this preset** to start with those collections or **Skip preset** to
pick your own. Ark counts installed and queued content and search indexes
and aims to leave 10% of the target for your own picks. At 64 GB, Ark
recommends Gemma 4 26B MoE if every selected Mac has more than 24 GB of
RAM and the weights fit. Otherwise it recommends Gemma 4 12B when compatible.
Ark favors full articles, medical references, repair guides and textbooks.
On a tight drive the full map download can require a smaller Wikipedia edition.

In **Maps**, click a size in **Offline maps & places** to choose coverage
for each row. Click it again to clear it. For local coverage, choose
**Select custom regions to download**. Look up a town or US ZIP code offline
or draw on the map, then check **Street maps** under **My regions**.
An unchanged preset suggests local detail around the places you enter.
Major streets alone omit neighborhood streets and buildings. Ark counts
overlapping files once. Use **Collections** to edit the other selections.

In **AI model**, choose which Macs will run the assistant. Ark checks this
Mac automatically. For other Macs, check **Apple menu → About This Mac**
and enter the lowest amount of memory you find. Confirm that those Macs
meet the macOS requirement. Ark considers the least memory across those Macs
and the space left in your storage target. You can also **Skip AI** and add
a model later in **Get Content**.

Check the full selection in **Review** before starting the download.

## Landed and Floating

An Ark is always in one of two modes:

- **Floating**: running from an external drive. Good for carrying and sharing,
  but most USB drives slow down search and model loading.
- **Landed**: on the computer's own disk (`~/Ark`). This is how Ark is meant to
  be used. It runs at full speed, needs no drive, and leaves you with your own
  backup.

A floating Ark prompts you to **Land this Ark**, which works like Get Content:

- Each source is marked new, partly copied, landed, or newer on the drive, and
  Ark suggests a set that fits while keeping 20 GB free: unfinished copies,
  essentials, one model suited to the computer, then whatever else fits.
- Sources land one at a time and can be paused, resumed or retried. Each counts
  as landed once it's complete, and files are checksummed while copying.
- When space is short, Ark offers old versions, replaced sources and unfinished
  copies for deletion. Nothing is deleted until you confirm it.

The drive is never changed. **Copy to Drive** goes the other way, launching a
new floating copy to pass on.

Builds also include the [Dahlia](https://github.com/gbdubs/dahlia-disk) disk
explorer when its source is available (`DAHLIA_SRC`); it helps find large files
on Apple Silicon Macs running macOS 14 or newer.

## Search

The search box answers from a small **name index** as you type, then adds full-text
results when they arrive. The index covers article titles, alternate names, section
headings, place names, street names, document titles, guides and Ark's own pages. Each archive gets
its own disposable index under `ark/index`, about 0.5% of the archive's size, built in
the background from the archive itself. Names come first; headings and street names are
added when no downloads are running, and can be turned off in Care & Updates.

Streets come from the map's detailed tiles. Each distinct street name is stored once with
the towns it occurs near, so `main st denver` finds the right one and opens the map there.

Search forgives typos according to word length (none under 4 letters or in codes such
as `N95`, one up to 7 letters, two beyond), leaves real rare words alone, handles words
typed apart or together, and tries curated synonyms from `catalog/synonyms.json`.

Results can be sorted and filtered by kind and source with the controls, or by typing:

| Type | To |
|---|---|
| `"first aid"` | match an exact phrase |
| `bleeding -nose` | leave out a word |
| `tourn*` | match a word beginning |
| `=mercury` | match this word only |
| `title:compass` | look only in names |
| `in:medical -in:gutenberg` | choose sources or categories |
| `type:pdf -type:place` | choose kinds of result |
| `sort:az` | sort by `best`, `az`, `za`, `source`, `newest` or `longest` |
| `scope:names` | search names only (fastest), or `scope:text` for full text only |
| `match:exact` | turn off typo and synonym matching |

Results are limited to English by default. Translations are detected from page addresses
such as `Page/es` and `/ko/`, the script of the title, and the page's most common words,
and can be shown with the language menu or `lang:all`.

**Related** on any article lists the pages that link to it, what it links to, the same topic
in other collections and pages that mention it. **Browse source** lists a whole collection
in title order.

## Maps

The **Maps** screen opens as a full map with a floating search bar (`/` opens it, `Esc`
hides it). Results appear in a panel only after a search, as numbered, color-coded pins
matched to a list. `geo:` links in Wikipedia, Wikivoyage and assistant replies open here,
on the smallest installed map that covers the spot.

Base map search (`internal/findex/mapsearch.go`) works from three thin sources: street names and
towns read from the map's tiles, and coordinates read from encyclopedia articles. It:

- reduces addresses to what the map can answer, setting aside house and unit numbers, ZIP
  codes and country names, and uses states as a filter
- understands road abbreviations (`Ln`, `Blvd`), directions, numbered streets (`42 St`,
  `Fifth`), route numbers, crossings (`Hollywood & Vine`), shorthand (`MLK`, `NYC`),
  coordinates and typos
- tries each way of dividing the words into street and town, and scores every position, so
  the rarest words count most: `MLK JR Tallahassee` finds the one in Tallahassee
- includes articles with coordinates as landmarks, such as `Brandeis University`
- loosens the search step by step, then offers other maps and the rest of the library

Trails, peaks, parks, lakes, trailheads, campsites, shelters and water sources from the
map's tiles are indexed too, and long-distance trails are found by their route names. A
search such as `water` or `campsites near Estes Park` reads the nearby tiles directly, so it
also finds unnamed water sources and toilets.

**Drawing and routes** (`web/maptools.js`, `internal/findex/maproute.go`): markers and paths
are saved in folders under My maps and exported or imported as GPX. Drawing tiles alone give
estimates with inferred crossings and no turn restrictions. **Get Content → Offline map coverage**
combines street maps, terrain and place lists with BRouter walking, trail and cycling
networks and local OSM road and address packs. Compare the size of regional downloads,
shared radii around multiple points or custom areas as you edit. Trip options compares routes and finds stops along
the way. See [offline routing](ROUTING.md) for installation, limitations and the Colorado pilot.

**Public lands** (`internal/lands`): outlines of public lands from PAD-US 4.1 (USGS, which
gathers federal, state, tribal and local managers' boundaries; parcels of 40 acres or more) and
the National Wilderness Preservation System. `ark lands OUTPUT CACHE_DIR` downloads them by
batch (cached for a month, so an interrupted build resumes), names each kind, drops pieces under
0.05 km², and keeps each outline at three levels of detail (as served, about 50 m; 150 m; 600 m)
as small steps between points, all zstd-compressed. The server opens the file once, keeps
outlines encoded until a view needs them, and serves `/api/lands/view` (GeoJSON, by zoom) and
`/api/lands/at` (the areas at a point, innermost first). Names are indexed like places sets.

**Layers** (`web/maplayers.js`): the Layers panel hides, shows or highlights each group of the
base map's features (by OpenMapTiles source layer and road class: highways, rail, water,
buildings…) and each of Ark's own layers, narrows some to chosen kinds, and fades the base map.
Hiding adds a class filter to the style's own layers; highlighting draws the group again in a
bright color below the labels. Choices are kept in `localStorage` and applied again whenever the
viewer reloads its style.

**Elevation** (`internal/terrain`): the Terrain Tiles on AWS Open Data (USGS 3DEP and NED, SRTM
and others) are downloaded when the source is added, not shipped: about 19,000 tiles at zoom 10
(zoom 9 in Alaska), averaged down to zoom 5, kept as whole meters predicted from their neighbors,
varint-coded and zstd-compressed one tile at a time behind an index (`.dem`, about 630 MB for the
US, built in about six minutes with about 200 MB of memory). `ark terrain OUTPUT.dem us` (or `box
WEST SOUTH EAST NORTH ZOOM`) builds one by hand. The server draws contour lines for a view by
marching squares (`/api/terrain/contours`), re-encodes tiles for MapLibre's shaded relief and 3D
terrain (`/api/terrain/tiles/{z}/{x}/{y}`), and answers heights (`/api/terrain/at`) and path
profiles with climb and descent (`POST /api/terrain/profile`).

**Ark addresses** (`web/address.js`) use the screen name as the host, as in `ark://settings`,
`ark://help?p=addresses` and `ark://search?q=drinking+water`. The path identifies content in
the receiving library. For example, `ark://read/garden/A/Pear#Care` opens an entry in the
installed release of the garden archive and `ark://file/docs/First%20Aid.pdf?page=7` opens a
local PDF. Query parameters use `URLSearchParams` encoding. Only destination parameters listed
in `web/address.js` travel with a page. Private files and conversations require the matching
profile. An address may contain search terms, coordinates or file names.

To handle links on another platform, register the `ark` scheme and open a new Ark shell at
the local server root with the fragment `#/open?uri=` followed by `encodeURIComponent(uri)`
for the entire incoming address, including its fragment. Keep the original escapes intact
before encoding. The shell validates and replaces that fragment using the same code as
paste into search. The platform chooses the server and profile. See `app/macos/main.swift`
for startup and running-app handling.

**Links to the web** (`internal/findex/links.go`, `web/links.js`): each installed archive says which
web addresses it holds copies of, from its name and its Source metadata: Wikimedia projects by
language (`en.wikipedia.org/wiki/Title`, mobile and `index.php?title=` forms too), Stack Exchange
sites by question number, Project Gutenberg by ebook number (from a one-time index of entry
names), and archived websites by host and path. `POST /api/links/resolve` answers a page's links in
one request, largest archive first, following redirects and keeping anchors; OpenStreetMap,
Google Maps and Wikipedia coordinate links become places on Ark's maps. In the interface, links
Ark can serve open in the reader, the rest get an arrow and ask before leaving, and hovering any
link shows where it goes.

**Articles on maps** (`internal/findex/maparticles.go`): articles with coordinates, such as
Wikipedia's towns and landmarks, are kept per index in two grids of map tiles (zoom 10 with every
article, zoom 6 with the most linked few), so a view lists the most significant article in each
patch of about 50 pixels without reading them all. Clicking a dot, a places-set point or a name the
map itself draws opens a card with the article's lead and picture; `/api/map/about` finds the
article for a clicked name near where it is, or for a chain of stores, by its title.

**Places sets** (`internal/places`, `scripts/fetch-places.sh`): named points the map doesn't label,
distilled from public data when Ark is built and shipped inside the app, so installing one
needs no internet. Each is a compressed list of name, position and type, indexed like the
map's own names and drawn over it. Sources: USGS GNIS (peaks, ridges, valleys, canyons, passes,
basins, springs, waterfalls, lakes, streams), Forest Service trails, recreation sites,
recreation opportunities and motor-vehicle-use routes, BLM trails and mountain-bike trails,
Recreation.gov facilities (all public domain), OpenStreetMap hot springs, huts, trailheads,
climbing areas, mountain-bike routes and public restrooms (ODbL), and OpenBeta climbing areas
(CC0). The stores set comes from All the Places (CC0), which collects chains' own store finders:
a chain with at least 25 US stores keeps its name, smaller ones become their kind ("Coffee",
"Convenience store"), and about 30 kinds are kept, from gas and groceries to hardware, pharmacies,
clinics and libraries. A finder that broke in the latest weekly run is read from an earlier one,
fetching only that file, and a few large chains it lacks come from OpenStreetMap. Sets are stored
grouped by name, with positions as small steps along a space-filling curve, so 660,000 stores take
about 3 MB. The health set joins HRSA's community health center sites (public domain;
fixed sites only, leaving out schools, mobile vans, prisons and domestic violence shelters) with
OpenStreetMap hospitals (listed as emergency rooms when tagged so), urgent care, clinics and
pharmacies. The grocery set takes every store currently authorized for SNAP from the USDA
(public domain), by store type, with branch numbers stripped, plus OpenStreetMap supermarkets,
greengrocers and farm shops. Run `ark places OUTPUT_DIR CACHE_DIR [set ...]` to rebuild them; raw downloads are
cached for a month.

**Without-power articles** (`catalog/without-power/`, `internal/articles`): about 120 short
articles on getting by in a power outage, one Markdown file each, with the public sources each
draws on. `ark articles SOURCE_DIR OUTPUT.zim` checks them (sections, links between articles,
sources, supported Markdown) and writes a ZIM archive with an index page, which the app build
ships inside Ark.app. Installing it is a copy, and from then on Kiwix serves it and Ark indexes it
like any other collection; because it has no Kiwix full-text index, the assistant searches it
through Ark's own index.
The ZIM writer (`internal/zim/writer.go`) is small: version 6.1, every
entry in the C namespace, a front-article listing, zstd clusters and an MD5 checksum.

**Construction guides and FAQs** (`catalog/construction/`) uses the same builder.
Run `ark articles construction catalog/construction ark_en_construction.zim`.
The app build names each collection explicitly. The original two-argument form still
builds Without Power. A fenced `text` block preserves a drawing, and a pipe table
with outer pipes and a row of `---` cells makes a cut list. Both use plain text.
FAQ titles are searchable through Ark’s name index. The six original designs have
been checked on paper only and need field testing.

**Pet care for dogs and cats** (`catalog/pet-care/`) is an optional, printable
collection in Health & Medicine. Run
`ark articles pet-care catalog/pet-care ark_en_pet-care.zim` to build it alone.
The first aid, poisoning and feeding guides cite their references and have
not been reviewed by a veterinarian.

**Classic poetry, novels and word books** (`catalog/shelves.json`, `internal/shelf`): hand-picked lists of
Project Gutenberg ebook numbers. A catalog source with `"shelf"` is built on the Mac when it is
added: each book's HTML edition is fetched from a Gutenberg mirror, its pictures are stripped and
the books are written with the same ZIM writer into one text-only archive (about 18 MB of poetry,
47 MB of novels, 2 MB of thesauruses and rhyming dictionaries), with a main page by period and an index by author.

**Moby Thesaurus** (`internal/moby`): a source with `"moby": true` is built on the Mac when it is added.
Software engineer Grady Ward compiled the public-domain Moby Thesaurus II. Grady Berry Ward develops Ark.
Ark downloads `mthesaur.txt` from Project Gutenberg's `files.zip` for ebook 3202. The file has one line per
headword followed by its synonyms. Ark writes one page per headword, with each word that has its own page
linked, into a ZIM of about 15 MB. The pages that aren't words start with an underscore (`_index`, `_letter-a`)
so no word can share their paths.

**Music** (`music` category, `music()` and `player` in `web/app.js`): public-domain recordings are
ordinary pinned files saved as `Artist - Title (Year).mp3`. The Music screen groups them by
collection, and one audio element plays them from a bar that stays at the bottom of the window
across screens, remembers its place, and registers with the browser's Media Session API.

**GPS** (`internal/gps`): a USB GPS receiver that sends NMEA sentences, which covers nearly all of
them, is found among the Mac's serial devices and read while the map asks for it. The map
shows the position and accuracy, can follow it, and can record a track.

## Workshop

Every Ark carries its complete source, so anyone can change it offline. **Workshop**
makes a private copy; the Ark in use is never edited.

- **Vim**, which comes with macOS, is the editor. It opens in Terminal with syntax
  highlighting, a file list and reminders of the basic keys.
- **Pi** is the included coding agent. It opens in Terminal and can use your installed
  models, or online ones if you allow internet access.
- **Go** is included so server changes can be built without a network.
- **Preview interface** shows changes to `web/` immediately. A preview can read your
  library but can't change it or your saved data.
- **Build and run** starts the modified Ark against a temporary library made of links.
- Checkpoints record each stage, show what changed, and restore any earlier state.

Pi, builds and checks run inside a macOS sandbox. They can write only to the project
and their own working folders, can't read most of your home folder or other drives,
and can reach only this Mac unless you allow internet access for Pi. The tools unpack
on first use to `~/Library/Application Support/Ark/workshop`. These are Apple Silicon
builds. `AGENTS.md` and `.agents/skills/` tell coding agents how to work on Ark, and
`sh scripts/check.sh` runs every check.

## Help

**Help** explains Ark from `catalog/handbook.json`. The same pages appear in search, and
the assistant answers questions about Ark from them, without searching the library.
Keep them accurate when Ark changes.

## Learn

**Learn** turns the library into a teacher. Guided paths for first aid, cybersecurity,
power systems, water, foraging, agriculture, programming, wildlife, navigation, radio
and shelter walk through what to understand, what to read, what to try, and how to
know you're ready to move on, using whatever is installed.
Three animal husbandry paths cover planning for livestock, keeping laying hens
and caring for rabbits. Every preset includes the poultry and rabbit manuals.
Name any other subject and Ark builds a reading list from overview to depth
using its search index. Paths live in `catalog/guides.json`.

The agriculture path includes an offline planner. Give it a date, frost dates or
a rough zone (or a frost-free, rain-fed climate, in either hemisphere) plus your
space, water, sun, frost protection, seed supply and priority, and it suggests
what to plant now, what to start indoors, what's coming up, and a year ahead.
Crop timing lives in `catalog/crops.json`.

## Icons

Interface icons are original SVGs in `web/icons.svg`, on a 24-unit grid with a
1.75 outline, round joins and color inherited from text. Use `ic("name")`, in
sizes `xs` (14), `sm` (16), default (20) or `lg` (24). Tests reject missing icons
and emoji in the interface.

## Download Manager

**Downloads** shows the queue in order, network speed, the rate data actually
reaches the drive, which of the two is the bottleneck, and a projected finish for
the whole queue and each item. Drive speed comes from the device's own counters,
so data still buffered in memory isn't counted as written. Projections simulate
the queue, including two downloads at a time and the checksum pass after each.

## Versions and updates

Every artifact has an identity Ark can compare:

| Artifact | Version | Updates from |
|---|---|---|
| Kiwix archives (Wikipedia, maps, books) | release in the file name, e.g. `2026-11a` | Kiwix catalog, or another Ark |
| Pinned files (models, PDFs) | `sha-…` of their checksums | curated catalog, or another Ark |
| Curated catalog | signed release | release manifest |
| Ark.app with its runtime | `VERSION` | signed release |
| Library format | `schema` in `state.json` | upgraded on save; newer formats are left untouched |

With offline mode off, **Care & Updates** checks the internet and connected Arks. A drive with
newer content can update a computer with no network. New content is verified
before it replaces the old version, so an interrupted update changes nothing.
From the command line: `ark update --root DIR [--yes]` and `ark check --root DIR [--full]`.

For a signed macOS release, follow [the deployment Mac setup](docs/releases.md)
once. From a clean checkout of the current `master`, run:

```sh
scripts/release.py "$(cat VERSION)"
```

This publishes a Developer ID signed and notarized disk image, its checksum,
the update ZIP and catalog, and an Ed25519-signed manifest to GitHub.
Installed copies need public access to those assets to update. Ark verifies the
manifest signature, checksum and app code signature before installing. Local
builds use ad hoc signing by default and leave app updates disabled.

## Built to survive failures

- State is written atomically, with a backup. If both copies are damaged, the
  contents are rebuilt from the files on disk.
- Copies and landings commit one item at a time and checkpoint only flushed
  data, so an unplugged drive loses at most the last few hundred megabytes.
- Downloads resume, and damaged pieces are fetched again rather than the whole
  archive.
- A quick check runs at every start. **Check every file** reads everything using
  recorded checksums and each ZIM's built-in checksum. **Repair** copies from
  another connected Ark first, then the internet.
- One bad archive can't take search down: Ark finds it and serves the rest.
- Ark notices unclean shutdowns, disconnected drives, read-only drives and
  duplicate launches, and can eject a drive safely.

`scripts/fault-test.sh LIBRARY` proves this by corrupting files and force-detaching
a temporary exFAT disk during real copies.

## Using a drive

1. If you have a release disk image, open it and drag **Ark.app** to the drive.
   Double-click **Ark.app** on the drive. If macOS can't verify the developer,
   check where the app came from before opening it.
2. On an empty drive, go to **Get Content**, add places or skip that step,
   pick a preset or individual items, and click **Download**. Downloads use several mirrors in parallel,
   survive network drops, resume after restarts, and are checksum-verified.
3. Use the installed library offline. Land the Ark for the best speed. On
   an app-only stick, landing first means downloads go straight to your computer.

**FAT32 drives** can hold collections larger than 4 GiB without reformatting.
On a writable FAT32 volume larger than 4 GiB, Ark for Mac creates and mounts
`Ark Library.sparsebundle` beside `Ark.app`. The image grows in small files on
the USB drive. Keep the whole bundle together. Use Eject in Ark and wait for
the drive to disappear from Finder before unplugging it. After an unexpected
disconnect, reconnect the drive and reopen Ark.

If there is an existing `ark` folder, Ark copies it into the image and keeps
the original as a backup. Allow space for the copy plus at least 512 MiB
for filesystem metadata (about 1 GiB on a 1 TiB drive). If there
is too little space, Ark keeps using the plain folder with FAT32's file limit.
Reopen Ark after removing collections to reclaim space. On exFAT and APFS
the library stays in a plain folder. Opening a sparse bundle requires macOS.

## Building

Requires Go 1.26+ and Xcode command-line tools (for the Swift window wrapper).
The first build needs internet: it downloads the helper programs pinned and
checksummed in `scripts/runtime.lock` and caches them in `.cache/runtime`.
For map places and public land outlines, builds prefer the existing
`/Volumes/euclid/ark-build-cache` directory and fall back to `.cache`.
They reuse validated sets in `places/` for 30 days, refreshing only missing,
invalid or older sets from cached sources or the network. If a refresh fails,
a readable older set can still ship.

Set `ARK_BUILD_CACHE` to share all build downloads between checkouts
(for example `export ARK_BUILD_CACHE=/Volumes/MYDRIVE/ark-build-cache`).
Set it to an empty string to use the checkout's `.cache` for builds.
If the selected drive isn't attached, the build uses `.cache`.

```sh
scripts/build-app.sh                       # → dist/Ark.app (Apple Silicon)
scripts/make-drive.sh /Volumes/USB         # copy the app to a drive; choose content in the UI
scripts/make-drive.sh /Volumes/USB pocket  # …or also download a preset from the command line
scripts/make-drive.sh /Volumes/USB pocket 16  # prepare Pocket for a 16 GB Mac

go run ./cmd/ark --root /tmp/ark           # develop against a scratch library (opens the browser)
go run ./cmd/ark presets                   # print preset sizes
go run ./cmd/ark snapshot                  # refresh the bundled Kiwix catalog snapshot
go test ./...
```

### Sharing library downloads

The app and `ark install` also reuse source downloads across libraries.
The default cache is `/Volumes/euclid/ark-build-cache/downloads`, or
`$ARK_BUILD_CACHE/downloads` when configured. The parent directory must
exist. Set `ARK_DOWNLOAD_CACHE` to another trusted directory to override
this, or set it to an empty string to disable it. An absent or unwritable
cache doesn't prevent downloads.

Pinned files live at `sha256/<first two hex digits>/<sha256>` inside the
cache. To seed a model, copy each matching file to its digest path. Ark
verifies the bytes before using them. Sources without published hashes
use a URL and revision key with a local integrity check. Unversioned
inputs such as Gutenberg books and terrain tiles expire after seven days. When a major streets map has a cached, checksummed source, select Street
maps under My regions to build local detail directly from it, even offline.
Keep the cache connected while Ark verifies and trims the source. Cached downloads can
reveal which books or areas were requested. Use a trusted drive with enough
space. The cache has no automatic size limit and can be cleared between
installs without affecting installed libraries. Catalog and update checks
still use the network and Ark's offline setting still applies.

### Sharing passage indexes

With Passage finder installed, Ark looks in `passages/` inside the download
cache before fetching or building a ZIM's passage index. It copies verified
parts into the library and shares new parts as they finish. The library
remains usable without the cache. The key includes the archive and model
digests, index format, splitting and embedding settings, and PDF support.
The cache can reveal article paths. It excludes standalone documents and
doesn't store extracted text in the shared index.

To prepare the cache offline, run the following with a trusted library
and its installed Passage finder. This reads the library without changing
its settings or local indexes.

```sh
go run ./cmd/ark passages cache -root "$HOME/Ark" -downloads
```

Use `-also DIR` to include another Ark library. The optional `-downloads`
flag includes pinned ZIMs matching the bundled Kiwix catalog. The job
imports compatible existing indexes first. Use `-seed-only` to stop there.
It then prioritizes medical and survival collections, word references,
and Wikipedia. Add `-until` with an RFC3339 timestamp including the time
zone, or interrupt with Ctrl-C. Rerun to resume from saved parts. Keep the
drive connected during the run. Logs report progress by archive.

## How it works

```
/Volumes/USB/
├── Ark.app/                    Swift window, ark-server (Go), and runtime/:
│                               kiwix-serve + llama-server for Apple Silicon
├── Start Here.txt
└── ark/
    ├── state.json              what's installed (and each file's SHA-256)
    ├── content/zim/            Kiwix archives (Wikipedia, maps, Gutenberg, …)
    ├── content/models/         GGUF language models
    ├── content/docs/           PDFs
    └── user/                   history, bookmarks and conversations
```

- **Nothing is assumed to be installed.** `Ark.app` carries the search server
  and AI runtime, using only libraries that ship with macOS. Ark runs only on
  Apple Silicon Macs: its AI and speech models need Apple Silicon. The 0.3.0
  release needs macOS 13 or newer. The assistant needs macOS 13.3 or newer and
  says so on older systems.
- **Content** is mostly [Kiwix](https://kiwix.org) ZIM files: compressed,
  self-contained website archives with built-in full-text indexes. The Go
  server runs `kiwix-serve` over all installed archives and proxies it under
  `/kiwix/`.
- **Search** queries kiwix-serve across every archive (grouped by language)
  and adds title/Spotlight matches for PDFs.
- **The assistant** runs `llama-server` (llama.cpp, Metal-accelerated) with an
  open-weight model and a small tool loop: `search_library` → `read_article`
  → answer with `[n]` citations. The assistant models (Qwen 3.5, 3.6, 3.8
  and 4, Gemma 4 and Inkling 2 Mini) support photos and use Apache-2.0.
  Ark loads the model on demand and unloads it after 20 minutes of inactivity.
- **Downloads** use Kiwix's metalink mirror lists: 8 MB chunks spread over
  the fastest mirrors, endgame racing of stragglers, a state file for resume,
  and SHA-256 verification.
- **Clone** copies the app, helper binaries and selected items; it skips files
  already present (so an interrupted copy just continues) and writes the
  destination's `state.json`. Symlinks are avoided everywhere because exFAT
  can't store them.
- **Local access** uses the loopback interface on the Mac running Ark.
  POSTs require a custom header, and hosts are checked against DNS rebinding.

### Curating the catalog

`catalog/catalog.json` is the curated list: categories, items, and presets.
An item has one or more sources:

```jsonc
{ "kiwix": "wikipedia_en_all", "flavour": "nopic" }            // newest version resolved at download time
{ "url": "https://…/file.pdf", "name": "…", "size": 123, "sha256": "…" }
{ "github": "ggml-org/llama.cpp", "asset": "^llama-b\\d+-bin-macos-arm64\\.tar\\.gz$", "platform": "darwin-arm64" }
{ "dirlist": "https://download.kiwix.org/release/kiwix-tools/", "asset": "…" }
```

Items can be mutually exclusive (`group`), supersede others (`covers`, e.g.
the full Gutenberg library covers the per-subject shelves), and be flagged
`noRedistribute` (Clone warns). `go test ./catalog` checks every Kiwix
reference exists and every preset fits its budget. A drive can carry its own
`ark/catalog.json` to override the built-in one.

## Content licensing

`Ark.app` includes unmodified `kiwix-serve` (GPL-3.0) and llama.cpp (MIT); see
`Contents/Resources/runtime/THIRD-PARTY.txt`. Anyone distributing builds must
meet the GPL's source-code obligations for `kiwix-serve`.

Every bundled source is public domain or under a license that allows free
redistribution (CC BY-SA, CC BY-NC-SA, ODbL, Apache-2.0, US Government works,
and so on). Licenses are shown per item in the app. Hesperian's *Where There Is No
Doctor* was deliberately left out: its terms require permission for digital
redistribution.

## Roadmap

- Regional vector maps (Protomaps extracts by state) and offline routing
- Full-text extraction of PDFs for the assistant
- Build custom ZIMs from any website (zimit) or document folder from the UI
- Windows and Linux launchers (the Go server already cross-compiles)

## License

Ark's own code is released under the [BSD Zero Clause License](LICENSE): use, change,
sell and share it however you like, with no conditions and no attribution required.
Bundled programs and downloaded content keep their own licenses, listed in
[THIRD_PARTY.md](THIRD_PARTY.md) and under **About**.
