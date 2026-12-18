# Ark landing page

Open [index.html](index.html) for the lake design. [concepts.html](concepts.html) keeps the original choice of openings and headlines for comparison. Both work from disk. For a local HTTP preview, run `python3 -m http.server 8742 --bind 127.0.0.1 --directory site` from the repository root and visit <http://127.0.0.1:8742/>.

The Wi-Fi switch controls the nine-item sample library and the signal above the cabin. It never changes system settings. The four AI prompts illustrate features of the Mac app. The page runs no model and makes no calls to Ark.

The illustrated books represent a selection from `catalog/catalog.json`. Edit `collections` and `shelves` in `site.js` to change their descriptions and arrangement. Each key matches the name of a WebP cover in `assets/`.

## Before publishing at ark.grady.dev

1. Set `installer` in `site.js` to the verified URL of the published universal Mac disk image. While it is empty, the download buttons explain availability and link to the build instructions and release list.
2. Serve `index.html`, `site.css`, `site.js`, and `assets/` from the host root. Keep this file and `concepts.html` out of the public copy. There is no build step.

The panoramic WebP landscapes, book covers, and SVG illustrations are original to this site. The mark and symbols come from Ark’s `web/icon.svg` and `web/icons.svg`. DM Sans and Newsreader are served locally with their SIL Open Font Licenses in `assets/`.
