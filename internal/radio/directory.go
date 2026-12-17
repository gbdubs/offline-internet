// Package radio provides the bundled offline station and channel listings.
package radio

import (
	_ "embed"
	"encoding/json"
)

//go:embed stations.json
var Stations json.RawMessage

//go:embed repeaters.json
var Repeaters json.RawMessage

//go:embed sources.json
var Sources json.RawMessage

//go:embed formats.json
var Formats json.RawMessage
