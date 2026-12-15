// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

//go:embed index.html markdown.js coverage.js discovery.js atlas.js atlas.json maptools.js maplayers.js mapfiles.js mapedit.js find.js resize.js links.js inspect.js speech.js app.js style.css icon.svg icons.svg samples
var Files embed.FS
