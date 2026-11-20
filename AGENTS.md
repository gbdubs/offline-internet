# Working on Ark

Ark is an offline library for Macs: a Go server with a browser interface, wrapped
in a small macOS app. You are working in a private copy. The running Ark is not
affected until its owner chooses to use this copy.

## Where things are

| Path | What it holds |
|---|---|
| `web/app.js` | The whole interface. Each screen is a function named in `routes`. |
| `web/style.css`, `web/index.html` | Styles and the page shell |
| `web/markdown.js` | Rendering of assistant replies |
| `web/maptools.js` | The map's own layers, quick points and paths, drawing the maps people make, trails overlay, article and place cards, elevation profiles, and GPS |
| `web/mapfiles.js` | Your maps: maps kept like files in folders, and views that choose which show and how |
| `web/mapedit.js` | The map editor: points, lines, tracks, areas and closures, with snapping, dragging and undo |
| `web/maplayers.js` | The map's Layers panel: hide, show or highlight base map groups and Ark's layers; fading; relief, contours and 3D |
| `web/find.js` | Find on page (Ctrl+F or Command-F) |
| `web/resize.js` | Resizable regions: mark an element `data-resize="right"` (or left, top, bottom) with a `data-resize-key`; wrap scrolling lists in `.rz-box` |
| `web/inspect.js` | Copy Element Path: right-click (Option-right-click in a browser or on a map) copies where an element is, for asking for changes |
| `web/links.js` | Links to the web: opened in Ark when an archive has the page (`/api/links/resolve`, `internal/findex/links.go`), otherwise marked and confirmed before leaving |
| `web/speech.js` | Reading aloud (`arkSpeech.readDocument`, `readElement`) and dictation (`arkSpeech.dictateInto`) |
| `web/icons.svg` | The only icons. Use `ic("name")`; never add emoji. |
| `internal/server/` | HTTP routes. They are registered in `server.go`. |
| `internal/findex/` | Name search index |
| `internal/library/` | What is installed, and Ark's saved state |
| `internal/userdata/` | Bookmarks, history, conversations, and the maps people make (`maps.go`) |
| `internal/llm/` | The local AI assistant |
| `internal/rag/` | Passage finding for the assistant: cutting articles and PDFs into passages, the passage index (built here, in the background), and reranking. Wired up in `internal/server/rag.go`. Ready-made indexes are published as Parquet files by `ark passages publish` (`internal/ragjob`, `scripts/publish-passages.sh`) |
| `eval/rag/` | Scenarios with the passages a good search should find, for measuring changes to passage finding; `cmd/ragkit` checks them |
| `internal/speech/` | Reading aloud and dictation: speech models run by sherpa-onnx, or the Mac's own voices |
| `internal/terrain/` | Elevation: the `.dem` format, contour lines, profiles, and building it from downloaded tiles |
| `catalog/` | Sources (`catalog.json`), guides (`guides.json`), crops, and `handbook.json`, which the Help screen and the assistant use to explain Ark |
| `catalog/without-power/` | Without-power articles in Markdown, built into a ZIM by `ark articles` (`internal/articles`) when the app is built |

## Rules

1. Search first (`grep -rn name web internal`), then read only what you need.
   `web/app.js` is large, so never read all of it.
2. Make the smallest change that does the job, and follow nearby code.
3. There is no build step for `web/`, and no outside libraries. Do not add any.
4. Escape anything shown in HTML with `esc()`.
5. Never delete or rewrite library content, `vendor/`, or `.agents/`.
6. Add a test when you change Go behavior.
7. Run `sh scripts/check.sh` before you finish. If it fails, fix the cause.
8. If you can't make it pass after a few tries, stop and say what is failing.
9. If you change what Ark does, update `catalog/handbook.json` so its answers stay true.

## Tasks with their own instructions

Skills in `.agents/skills/` cover changing the interface, adding a server route,
adding a guide, adding a source, and changing search. Read the matching one first.
