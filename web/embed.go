// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

//go:embed index.html profiles.js documents.js documenteditor.js writing.js grid.js printing.js markdown.js geography.js search.js coverage.js discovery.js atlas.js atlas.json navigation.js maptools.js maplayers.js mapfiles.js mapedit.js find.js resize.js links.js inspect.js speech.js translate.js units.js calculators.js calculatorview.js weatherradio.js radio.js readerzoom.js toolbar.js app.js style.css parts.json parts.js parts.css icon.svg icons.svg samples
var Files embed.FS
