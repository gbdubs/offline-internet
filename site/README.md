# Ark landing page

Open [index.html](index.html) for the coastal design. [concepts.html](concepts.html) lets you compare four openings and seven headlines on desktop and phone. Both work from disk. For a local HTTP preview, run `python3 -m http.server 8742 --bind 127.0.0.1 --directory site` from the repository root and visit <http://127.0.0.1:8742/>.

The default is D7, “The best of the internet, offline.” The lake is available at `?design=lake`. Switching between the lake and the coast keeps the selected headline. Try `?headline=web` for “The web you love, offline.” or `?headline=library` for “Your own offline library.”

The three illustrated examples open searches for Yosemite, novels, and power outages. Visitors can also type in Search or open Library to see all nine samples. Each AI prompt lights up a different constellation. These examples run entirely in the page, with no model or calls to Ark.

The illustrated books represent a selection from `catalog/catalog.json`. Edit `collections`, `tools`, and `shelves` in `site.js` to change their descriptions and arrangement. A book uses `assets/<key>.webp` and an application uses `assets/app-<key>.svg`.

## Publishing to GitHub Pages

GitHub Pages serves the root of the `gh-pages` branch at <https://ark.grady.dev/>. GitHub redirects <https://gbdubs.github.io/offline-internet/> there. The DNS record is a CNAME from `ark` to `gbdubs.github.io`.

To publish an update, copy `index.html`, `site.css`, `site.js`, `assets/`, `CNAME`, and `.nojekyll` to the root of `gh-pages` and push that branch. Keep this file and `concepts.html` out of the public copy. There is no build step.

When a Mac release is available, set `installer` in `site.js` to the verified URL of the Apple silicon disk image and republish. While it is empty, the download buttons explain availability and link to the build instructions and release list.

The panoramic WebP landscapes, book covers, and SVG illustrations are original to this site. The mark and symbols come from Ark’s `web/icon.svg` and `web/icons.svg`. DM Sans and Newsreader are served locally with their SIL Open Font Licenses in `assets/`.
