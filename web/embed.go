// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

//go:embed index.html profiles.js manuals.js grid.js printing.js markdown.js navigation.js maptools.js maplayers.js mapfiles.js mapedit.js find.js resize.js links.js inspect.js speech.js units.js calculators.js calculatorview.js weatherradio.js app.js style.css icon.svg icons.svg samples
var Files embed.FS
