# Offline audit

On the Mac, turn on **More → Offline mode** to keep Ark offline even on a
connected computer. It applies to every profile on this library and persists
across restarts. Only the host Mac can change it. Other windows refresh their
controls within a few seconds. Turn it off to restore the previous automatic
update preferences. Resume paused downloads in **Downloads**.

## What changes

| Area | Behavior |
|---|---|
| Startup and catalog | Ark no longer contacts Kiwix to test connectivity. The catalog and full Kiwix listing work from saved data. The browser's network status is only a hint for download controls. |
| Downloads and updates | Offline mode cancels current internet transfers, stops queued downloads, blocks retries and suppresses automatic checks. The server enforces the setting independently of the buttons. Care hides update controls, including the combined check for connected drives. |
| Local content | Get Content can still add included collections if the runtime is present. Search, reading, installed models, local indexing, verification, copying, repair from included files or a second Ark, and phone access over cable remain available. |
| Maps and radio | Existing maps, local routing packs, USB GPS and manual coordinates remain usable. Downloading BRouter tiles, refreshing their listing and requesting browser location are disabled in offline mode. |
| Ask and Workshop | Ark skips ready-made passage index downloads in offline mode. Local indexing still depends on installed models, selection and disk space. Ark accepts inline photos for the assistant and prevents launching Pi with internet enabled in offline mode. |
| Reader | Ark looks for local copies of web links first. Offline mode offers copying the address or searching instead of opening a website. The Mac wrapper also checks before handing links or popups to other apps. |

In both modes, Ark restricts automatic page loads to local resources. This
covers images, scripts, styles, fonts, embedded frames and script requests.
The reader labels missing remote media where possible. Kiwix redirects stay
local. No installed archive, PDF or game files were edited.

## Findings from the 64 GB library, December 2026

**17 of 65 ZIM archives** contained explicit external asset references in
the pages checked. The scan covered 82,196 of 2,940,247 HTML entries and
682 stylesheets. It checked every HTML page in 29 archives and a reproducible
sample of 2,000 pages in each larger archive. All 164 pages in the three
bundled collections (Construction, Pet care and Without power) were checked
and had no such references.

| Source | What can be missing |
|---|---|
| Bicycles Stack Exchange | YouTube embeds, including one in the question about charging one e-bike from another |
| DevDocs for Docker, HTML and nginx | Docker diagrams, YouTube embeds and a live MDN example hosted on GitHub Pages |
| DevDocs for C, C++, CSS, JavaScript, Kotlin, NumPy, pandas, Python, React, Rust, SQLite and TypeScript | Diagrams and illustrations hosted by the original documentation sites, including animated steps in the React tic-tac-toe tutorial |
| CDC Travelers’ Health | Medscape video posters |

**PDFs.** A separate Core Graphics check of 35 standalone PDFs (14,969
pages) counted 3,502 URI annotations and 51 jumps to other documents.
Those destinations can be unavailable offline. The check found one local
open action and no automatic network actions in the document, page and
annotation actions inspected. It did not cover PDFs nested inside archives.

**PaperGames.** The catalog-pinned package matched its SHA-256. Its chess
page included Lichess play, and pages referenced three scripts excluded
during installation. Ark hides the online controls and omits those script
references when serving the collection. The sandbox keeps play local.

## Verification and remaining gaps

- Chrome and WebKit tests recorded and blocked nonlocal HTTP(S) requests.
  None reached the interception handler during the tested flows, including
  switching modes, browsing the catalog, search, maps, radio, updates,
  downloads, the React tutorial, the Bicycles page and PaperGames chess.
  Browser policy messages for blocked remote assets are expected.
- Broader checks showed readable text alongside missing archive-local files
  on MedlinePlus, Ready.gov and CDC pages. Some are analytics, others are
  scripts, a stylesheet or an icon. Wikipedia's home page, CDC and Low-tech
  Magazine also logged script errors. Site-specific interactions may fail.
  A Wikipedia article and the Gutenberg book list loaded. In WebKit the
  Knots archive's database could stall. **Browse these documents in Ark**
  uses Ark's own index once built. A native Mac web view opened a linked PDF.
- An isolated test library added and opened Without power and Pet care with
  offline mode enabled. Server tests cover persistence, phone permissions,
  rejected operations, queued jobs, cancellation of a live transfer from a
  local test server, and continued access to local APIs.
- The tests did not exercise every page, script or feature. Blocking a request
  cannot supply absent content. Browser request interception does not measure
  all operating system traffic. Separate apps, browser-managed PDF viewers,
  previously opened Terminal sessions and standalone publishing or source
  generation tools are outside the switch's control.

## Check another library

Run from the repository root, replacing the drive path as needed.

```sh
go run scripts/audit-offline.go /Volumes/Ark/ark/content/zim/*.zim /Volumes/Ark/Ark.app/Contents/Resources/articles/*.zim
```

The scanner reads files locally. It lists counts by archive, attribute and
host on standard output, and one example path per finding on standard error.
Use `-pages 0` before the paths for all HTML entries. Large archives can take
substantial time and memory. It checks literal asset URLs in HTML and CSS,
including inline styles and responsive images. It skips ordinary hyperlinks,
does not execute scripts and does not verify that every local reference exists.
Open representative pages in the reader to check dynamic content and local
files, especially after changing a collection.
