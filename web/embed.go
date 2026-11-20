// Package web holds the browser UI, embedded into the binary.
package web

import "embed"

//go:embed index.html markdown.js maptools.js maplayers.js find.js resize.js links.js inspect.js app.js style.css icon.svg icons.svg
var Files embed.FS
