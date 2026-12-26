// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

// LocalAssets keeps automatic loads on this Ark, even when online. Maps
// use blob workers, Gutenberg embeds data scripts, Learn runs code in
// srcdoc, and Workshop previews use their own loopback port. Explicit links are handled separately by links.js.
const LocalAssets = "default-src 'self' data: blob:; connect-src 'self' blob: data:; script-src 'self' 'unsafe-inline' 'unsafe-eval' blob: data:; style-src 'self' 'unsafe-inline'; frame-src 'self' blob: data: http://127.0.0.1:*; form-action 'self'; base-uri 'self'"

//go:embed index.html profiles.js ideas.js documents.js documenteditor.js writing.js grid.js printing.js markdown.js geography.js search.js coverage.js discovery.js atlas.js atlas.json navigation.js maptools.js maplayers.js mapfiles.js mapedit.js find.js resize.js links.js inspect.js annotations.js speech.js translate.js units.js calculators.js calculatorview.js weatherradio.js radio.js readerzoom.js address.js toolbar.js app.js style.css parts.js parts.css icon.svg icons.svg samples
//go:embed collection-visits.js presets.js us-zips.json atlas-detail.json hometiles.js home
var Files embed.FS
